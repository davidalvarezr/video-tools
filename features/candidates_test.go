package features_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/cucumber/godog"
)

// candidate mirrors a proposal of the web app's analysis.
type candidate struct {
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	Estimate int64  `json:"estimate"`
	HDR      bool   `json:"hdr"`
	Cached   bool   `json:"cached"`
	// AudioTracks says which audio tracks a proposal to remove audio keeps.
	AudioTracks string `json:"audioTracks"`
	Request     struct {
		Height   int    `json:"height"`
		MaxWidth int    `json:"maxWidth"`
		Compress string `json:"compress"`
		CQ       int    `json:"cq"`
		Audio    string `json:"audio"`
	} `json:"request"`
}

type analysisState struct {
	Run        int         `json:"run"`
	Running    bool        `json:"running"`
	Checked    int         `json:"checked"`
	Candidates []candidate `json:"candidates"`
	// Audio are the videos worth removing audio tracks from, by audio choice.
	Audio map[string][]candidate `json:"audio"`
}

// madeFrom are the ffmpeg arguments that turn a sample into each kind of
// video the scenarios need. The HDR ones are tagged as HDR10 (PQ, BT.2020)
// with mastering metadata, like a real HDR film.
var madeFrom = map[string][]string{
	"low bitrate": {"-c:v", "libx264", "-preset", "veryfast", "-crf", "34"},
	"4K":          {"-vf", "scale=3840:2160", "-c:v", "libx264", "-preset", "ultrafast", "-crf", "18"},
	"wide 4K":     {"-vf", "scale=3840:1600", "-c:v", "libx264", "-preset", "ultrafast", "-crf", "18"},
	"4K HDR10":    append([]string{"-vf", "scale=3840:2160," + hdr10Tags}, hdr10x265("12")...),
	"HDR10":       append([]string{"-vf", hdr10Tags}, hdr10x265("18")...),
}

// hdr10Tags retags the sample's frames as HDR10: once a filter runs, ffmpeg
// keeps the frames' own (SDR) tags over the encoder's color options.
const hdr10Tags = "setparams=color_primaries=bt2020:color_trc=smpte2084:colorspace=bt2020nc"

func hdr10x265(crf string) []string {
	return []string{
		"-c:v", "libx265", "-preset", "ultrafast", "-crf", crf, "-pix_fmt", "yuv420p10le",
		"-color_primaries", "bt2020", "-color_trc", "smpte2084", "-colorspace", "bt2020nc",
		"-x265-params", "log-level=error:hdr10=1:colorprim=bt2020:transfer=smpte2084:colormatrix=bt2020nc:" +
			"master-display=G(13250,34500)B(7500,3000)R(34000,16000)WP(15635,16450)L(10000000,1):max-cll=1000,400",
	}
}

func theUserHasAVideoMadeFrom(ctx context.Context, kind, name, fixture string) error {
	args, ok := madeFrom[kind]
	if !ok {
		return fmt.Errorf("no recipe for a %q video", kind)
	}
	src := filepath.Join(testdataDir(), fixture)
	if _, err := os.Stat(src); err != nil {
		return fmt.Errorf("%w: fixture %q is missing", godog.ErrSkip, fixture)
	}

	st := stateFrom(ctx)
	st.input = filepath.Join(st.workDir, name)
	full := append([]string{"-v", "error", "-i", src, "-map", "0:v:0", "-map", "0:a?"}, args...)
	full = append(full, "-c:a", "copy", st.input)
	if out, err := exec.Command("ffmpeg", full...).CombinedOutput(); err != nil {
		return fmt.Errorf("making the %s video: %w: %s", kind, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func theUserAnalysesTheWorkFolderInTheWebApp(ctx context.Context) error {
	if err := nvencAvailable(); err != nil {
		return fmt.Errorf("%w: no NVENC-capable GPU: %v", godog.ErrSkip, err)
	}
	st := stateFrom(ctx)
	w := &st.web

	var started struct {
		Run int `json:"run"`
	}
	if err := postJSON(w.baseURL+"/api/analysis/play", map[string]string{"path": st.workDir}, &started); err != nil {
		return err
	}
	err := w.follow(func() bool { return w.analysis.Run == started.Run && !w.analysis.Running })
	if err != nil {
		return err
	}
	w.proposal = nil
	for i, c := range w.analysis.Candidates {
		if c.Path == st.input {
			w.proposal = &w.analysis.Candidates[i]
		}
	}
	w.audioProposals = map[string]*candidate{}
	for choice, found := range w.analysis.Audio {
		for i, c := range found {
			if c.Path == st.input {
				w.audioProposals[choice] = &found[i]
			}
		}
	}
	return nil
}

func postJSON(url string, body, into any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	resp, err := http.Post(url, "application/json", bytes.NewReader(data))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("POST %s: %s", url, resp.Status)
	}
	if into == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(into)
}

func (w *webState) proposed() (*candidate, error) {
	if w.proposal == nil {
		return nil, fmt.Errorf("expected the video to be proposed, the proposals are %+v", w.analysis.Candidates)
	}
	return w.proposal, nil
}

func theWebAppShouldProposeTheVideoToCompressItOnTheGPUAtCQ(ctx context.Context, cq int) error {
	return expectProposal(ctx, 0, 0, cq)
}

func theWebAppShouldProposeTheVideoToFitItInAndCompressItOnTheGPUAtCQ(ctx context.Context, width, height, cq int) error {
	return expectProposal(ctx, width, height, cq)
}

func expectProposal(ctx context.Context, width, height, cq int) error {
	c, err := stateFrom(ctx).web.proposed()
	if err != nil {
		return err
	}
	r := c.Request
	if r.Compress != "gpu" || r.CQ != cq || r.MaxWidth != width || r.Height != height {
		return fmt.Errorf("expected a proposal to fit in %dx%d on the GPU at cq %d, got %+v", width, height, cq, r)
	}
	if c.Estimate <= 0 || c.Estimate >= c.Size {
		return fmt.Errorf("expected an estimate smaller than the video (%d bytes), got %d", c.Size, c.Estimate)
	}
	return nil
}

func theWebAppShouldNotProposeTheVideoBecause(ctx context.Context, reason string) error {
	st := stateFrom(ctx)
	if st.web.proposal != nil {
		return fmt.Errorf("expected the video not to be proposed, it is: %+v", *st.web.proposal)
	}
	resp, err := http.Get(st.web.baseURL + "/api/analysis/file?path=" + url.QueryEscape(st.input))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var result struct {
		Reason string `json:"reason"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return fmt.Errorf("reading why the video was not proposed (%s): %w", resp.Status, err)
	}
	if !strings.Contains(result.Reason, reason) {
		return fmt.Errorf("expected the video not to be proposed because %q, the reason is %q", reason, result.Reason)
	}
	return nil
}

func theProposalShouldBeFlaggedHDR(ctx context.Context) error {
	c, err := stateFrom(ctx).web.proposed()
	if err != nil {
		return err
	}
	if !c.HDR {
		return errors.New("expected the proposal to be flagged HDR")
	}
	return nil
}

func theProposalShouldComeFromWhatTheWebAppRemembered(ctx context.Context) error {
	c, err := stateFrom(ctx).web.proposed()
	if err != nil {
		return err
	}
	if !c.Cached {
		return errors.New("expected the second analysis to reuse the first one's result")
	}
	return nil
}

func theUserQueuesTheProposedVideoWithItsSuggestedSettings(ctx context.Context) error {
	st := stateFrom(ctx)
	c, err := st.web.proposed()
	if err != nil {
		return err
	}
	st.height, st.compress, st.cq, st.web.maxWidth = c.Request.Height, c.Request.Compress, c.Request.CQ, c.Request.MaxWidth
	if err := queue(ctx, c.Path); err != nil {
		return err
	}
	it, err := st.web.onlyItem()
	if err != nil {
		return err
	}
	st.output = it.Output
	return nil
}

func theSizeOfTheResultShouldBeWithinOfTheEstimate(ctx context.Context, percent int) error {
	st := stateFrom(ctx)
	c, err := st.web.proposed()
	if err != nil {
		return err
	}
	info, err := os.Stat(st.output)
	if err != nil {
		return err
	}
	if off := math.Abs(float64(info.Size()-c.Estimate)) / float64(info.Size()) * 100; off > float64(percent) {
		return fmt.Errorf("the result is %d bytes, the estimate was %d bytes: %.0f%% off", info.Size(), c.Estimate, off)
	}
	return nil
}

func theOutputVideoShouldBeByPixels(ctx context.Context, width, height int) error {
	st := stateFrom(ctx)
	s, err := probeStream(st.output)
	if err != nil {
		return err
	}
	if s.Width != width || s.Height != height {
		return fmt.Errorf("expected the output to be %dx%d, got %dx%d", width, height, s.Width, s.Height)
	}
	return nil
}

func theOutputVideoShouldKeepHDR10In10Bits(ctx context.Context) error {
	st := stateFrom(ctx)
	s, err := probeStream(st.output)
	if err != nil {
		return err
	}
	if s.Profile != "Main 10" || !strings.Contains(s.PixFmt, "10") ||
		s.ColorTransfer != "smpte2084" || s.ColorPrimaries != "bt2020" {
		return fmt.Errorf("expected a 10-bit HDR10 output (Main 10, PQ, BT.2020), got %+v", s)
	}
	return nil
}

type videoStream struct {
	Width          int    `json:"width"`
	Height         int    `json:"height"`
	Profile        string `json:"profile"`
	PixFmt         string `json:"pix_fmt"`
	ColorTransfer  string `json:"color_transfer"`
	ColorPrimaries string `json:"color_primaries"`
}

func probeStream(path string) (videoStream, error) {
	out, err := exec.Command("ffprobe", "-v", "error", "-select_streams", "v:0",
		"-show_entries", "stream=width,height,profile,pix_fmt,color_transfer,color_primaries",
		"-of", "json", path).Output()
	if err != nil {
		return videoStream{}, fmt.Errorf("ffprobe on %s: %w", path, err)
	}
	var probe struct {
		Streams []videoStream `json:"streams"`
	}
	if err := json.Unmarshal(out, &probe); err != nil {
		return videoStream{}, err
	}
	if len(probe.Streams) == 0 {
		return videoStream{}, fmt.Errorf("%s has no video stream", path)
	}
	return probe.Streams[0], nil
}

func theUserOpensTheListOfVideosWorthCompressingInTheWebApp(ctx context.Context) error {
	st := stateFrom(ctx)
	resp, err := http.Get(st.web.baseURL + "/api/analysis/known?path=" + url.QueryEscape(st.workDir))
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET /api/analysis/known: %s", resp.Status)
	}
	return st.web.readSnapshot()
}

func noAnalysisShouldBeRunning(ctx context.Context) error {
	a := stateFrom(ctx).web.analysis
	if a.Running || a.Checked != 0 || a.Run != 0 {
		return fmt.Errorf("expected no analysis to have started, got %+v", a)
	}
	return nil
}

func initializeCandidateSteps(sc *godog.ScenarioContext) {
	sc.Given(`^the user has a "([^"]*)" video "([^"]*)" made from "([^"]*)"$`, theUserHasAVideoMadeFrom)
	sc.When(`^the user analyses the work folder in the web app$`, theUserAnalysesTheWorkFolderInTheWebApp)
	sc.When(`^the user queues the proposed video with its suggested settings$`, theUserQueuesTheProposedVideoWithItsSuggestedSettings)
	sc.When(`^the user opens the list of videos worth compressing in the web app$`, theUserOpensTheListOfVideosWorthCompressingInTheWebApp)
	sc.Then(`^the web app should propose the video to compress it on the GPU at cq (\d+)$`, theWebAppShouldProposeTheVideoToCompressItOnTheGPUAtCQ)
	sc.Then(`^the web app should propose the video to fit it in (\d+)x(\d+) and compress it on the GPU at cq (\d+)$`, theWebAppShouldProposeTheVideoToFitItInAndCompressItOnTheGPUAtCQ)
	sc.Then(`^the web app should not propose the video because "([^"]*)"$`, theWebAppShouldNotProposeTheVideoBecause)
	sc.Then(`^the proposal should be flagged HDR$`, theProposalShouldBeFlaggedHDR)
	sc.Then(`^the proposal should come from what the web app remembered$`, theProposalShouldComeFromWhatTheWebAppRemembered)
	sc.Then(`^the size of the result should be within (\d+)% of the estimate$`, theSizeOfTheResultShouldBeWithinOfTheEstimate)
	sc.Then(`^the output video should be (\d+) by (\d+) pixels$`, theOutputVideoShouldBeByPixels)
	sc.Then(`^the output video should keep HDR10 in 10 bits$`, theOutputVideoShouldKeepHDR10In10Bits)
	sc.Then(`^no analysis should be running$`, noAnalysisShouldBeRunning)
}
