package features_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/cucumber/godog"
)

// binaryPath is the vidtool binary built once for the whole suite.
var binaryPath string

// webBinaryPath is the vidtool-web binary, built in the same folder.
var webBinaryPath string

// buildDir holds the binaries; it is removed once all scenarios have run.
var buildDir string

// testdataDir holds the fixtures the user supplies locally; it is gitignored.
func testdataDir() string {
	abs, err := filepath.Abs(filepath.Join("..", "testdata"))
	if err != nil {
		panic(err)
	}
	return abs
}

// scenarioState carries what one scenario accumulates from step to step.
type scenarioState struct {
	workDir string
	input   string
	height  int
	args    []string
	env     map[string]string
	output  string
	stdout  string
	stderr  string
	runErr  error

	// The same choices as args, for the web app.
	compress string
	cq       int
	audio    string
	web      webState
}

type stateKey struct{}

func stateFrom(ctx context.Context) *scenarioState {
	return ctx.Value(stateKey{}).(*scenarioState)
}

func theUserChoseAVideo(ctx context.Context, name string) error {
	return theUserChoseAVideoInTheFolder(ctx, name, "")
}

func theUserChoseAVideoInTheFolder(ctx context.Context, name, folder string) error {
	st := stateFrom(ctx)

	fixture := filepath.Join(testdataDir(), name)
	if _, err := os.Stat(fixture); err != nil {
		return fmt.Errorf("%w: fixture %q is missing - drop a real video at %s to run this scenario",
			godog.ErrSkip, name, fixture)
	}

	// Work in a temp dir so the generated video never lands in the repo.
	dir := filepath.Join(st.workDir, folder)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	st.input = filepath.Join(dir, name)
	if err := copyFile(fixture, st.input); err != nil {
		return fmt.Errorf("copying fixture into the work dir: %w", err)
	}
	return nil
}

// subtitleCues is a short SubRip file, muxed into the scenario's copy of the
// source so that no fixture with subtitles is needed.
const subtitleCues = `1
00:00:00,000 --> 00:00:02,000
Hello
`

func theVideoHasASubtitleTrack(ctx context.Context) error {
	st := stateFrom(ctx)

	srt := filepath.Join(st.workDir, "cues.srt")
	if err := os.WriteFile(srt, []byte(subtitleCues), 0o644); err != nil {
		return err
	}
	// MP4 only holds text subtitles as mov_text; Matroska takes SubRip as is.
	codec := "srt"
	if ext := strings.ToLower(filepath.Ext(st.input)); ext == ".mp4" || ext == ".mov" {
		codec = "mov_text"
	}

	withSubs := filepath.Join(st.workDir, "with-subtitles"+filepath.Ext(st.input))
	out, err := exec.Command("ffmpeg", "-v", "error", "-i", st.input, "-i", srt,
		"-map", "0", "-map", "1", "-c", "copy", "-c:s", codec,
		"-metadata:s:s:0", "language=fre", withSubs).CombinedOutput()
	if err != nil {
		return fmt.Errorf("adding a subtitle track: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return os.Rename(withSubs, st.input)
}

func setTheHeightTo(ctx context.Context, height int) error {
	st := stateFrom(ctx)
	st.height = height
	st.args = append(st.args, "--height", strconv.Itoa(height))
	return nil
}

func choseToCompressItWithTheGPU(ctx context.Context) error {
	if err := nvencAvailable(); err != nil {
		return fmt.Errorf("%w: no NVENC-capable GPU: %v", godog.ErrSkip, err)
	}
	st := stateFrom(ctx)
	st.compress = "gpu"
	st.args = append(st.args, "--compress", "gpu")
	return nil
}

func setTheConstantQualityTo(ctx context.Context, cq int) error {
	st := stateFrom(ctx)
	st.cq = cq
	st.args = append(st.args, "--cq", strconv.Itoa(cq))
	return nil
}

var (
	nvencOnce sync.Once
	nvencErr  error
)

// nvencAvailable encodes a few frames with hevc_nvenc, once: ffmpeg may list
// the encoder even when no usable GPU or driver is present.
func nvencAvailable() error {
	nvencOnce.Do(func() {
		out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "color=size=256x256:duration=0.1",
			"-c:v", "hevc_nvenc", "-f", "null", "-").CombinedOutput()
		if err != nil {
			nvencErr = fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
		}
	})
	return nvencErr
}

func setTheEnvironmentVariableTo(ctx context.Context, name, value string) error {
	stateFrom(ctx).env[name] = value
	return nil
}

func theUserRunsTheProgram(ctx context.Context) error {
	st := stateFrom(ctx)

	cmd := exec.Command(binaryPath, append(st.args, st.input)...)
	cmd.Dir = st.workDir
	cmd.Env = programEnv(st.env)
	stdout, stderr, err := runCapturing(cmd)
	st.stdout, st.stderr, st.runErr = stdout, stderr, err
	return nil
}

var percentPattern = regexp.MustCompile(`(\d+(?:\.\d+)?)\s*%`)

func theProgramShouldShowThePercentageOfTheTask(ctx context.Context) error {
	st := stateFrom(ctx)
	if err := st.runErr; err != nil {
		return fmt.Errorf("the program failed: %w\nstdout:\n%s\nstderr:\n%s", err, st.stdout, st.stderr)
	}

	matches := percentPattern.FindAllStringSubmatch(st.stdout, -1)
	if len(matches) == 0 {
		return fmt.Errorf("no percentage found in the output:\n%s", st.stdout)
	}

	seen := map[string]bool{}
	for _, m := range matches {
		seen[m[1]] = true
	}
	if len(seen) < 2 {
		return fmt.Errorf("expected the percentage to progress through several values, got only %v", keys(seen))
	}

	last := matches[len(matches)-1][1]
	if last != "100" && last != "100.0" {
		return fmt.Errorf("expected the last reported percentage to be 100, got %q", last)
	}
	return nil
}

func theProgramShouldGenerateAVideoFile(ctx context.Context, name string) error {
	st := stateFrom(ctx)
	if err := st.runErr; err != nil {
		return fmt.Errorf("the program failed: %w\nstdout:\n%s\nstderr:\n%s", err, st.stdout, st.stderr)
	}

	out := filepath.Join(st.workDir, name)
	info, err := os.Stat(out)
	if err != nil {
		return fmt.Errorf("expected %q to exist: %w\nstdout:\n%s\nstderr:\n%s", name, err, st.stdout, st.stderr)
	}
	if info.Size() == 0 {
		return fmt.Errorf("%q was created but is empty", name)
	}

	_, height, err := probeVideo(out)
	if err != nil {
		return err
	}
	if st.height != 0 && height != st.height {
		return fmt.Errorf("expected %q to be %d pixels high, got %d", name, st.height, height)
	}
	st.output = out
	return nil
}

func theOutputVideoShouldUseTheSameCodecAsTheSource(ctx context.Context) error {
	st := stateFrom(ctx)

	srcCodec, _, err := probeVideo(st.input)
	if err != nil {
		return err
	}
	outCodec, _, err := probeVideo(st.output)
	if err != nil {
		return err
	}
	if outCodec != srcCodec {
		return fmt.Errorf("expected the output to keep the source codec %q, got %q", srcCodec, outCodec)
	}
	return nil
}

func theOutputVideoShouldBeEncodedInH265ByTheGPU(ctx context.Context) error {
	st := stateFrom(ctx)

	codec, _, err := probeVideo(st.output)
	if err != nil {
		return err
	}
	if codec != "hevc" {
		return fmt.Errorf("expected the output to be encoded in H.265 (hevc), got %q", codec)
	}

	// ffmpeg tags the stream with the encoder it used, e.g. "Lavc62.28.102 hevc_nvenc".
	out, err := exec.Command("ffprobe", "-v", "error", "-select_streams", "v:0",
		"-show_entries", "stream_tags=encoder", "-of", "default=noprint_wrappers=1:nokey=1", st.output).Output()
	if err != nil {
		return fmt.Errorf("ffprobe on %s: %w", st.output, err)
	}
	if encoder := strings.TrimSpace(string(out)); !strings.Contains(encoder, "hevc_nvenc") {
		return fmt.Errorf("expected the output to be encoded by hevc_nvenc, the encoder tag is %q", encoder)
	}
	return nil
}

func theOutputVideoShouldKeepTheHeightOfTheSource(ctx context.Context) error {
	st := stateFrom(ctx)

	_, srcHeight, err := probeVideo(st.input)
	if err != nil {
		return err
	}
	_, outHeight, err := probeVideo(st.output)
	if err != nil {
		return err
	}
	if outHeight != srcHeight {
		return fmt.Errorf("expected the output to keep the source height %d, got %d", srcHeight, outHeight)
	}
	return nil
}

func theOutputVideoShouldKeepTheSubtitleTracksOfTheSource(ctx context.Context) error {
	st := stateFrom(ctx)

	src, err := probeSubtitles(st.input)
	if err != nil {
		return err
	}
	if len(src) == 0 {
		return fmt.Errorf("the source %s has no subtitle track", filepath.Base(st.input))
	}
	out, err := probeSubtitles(st.output)
	if err != nil {
		return err
	}
	if strings.Join(out, ", ") != strings.Join(src, ", ") {
		return fmt.Errorf("expected the output to keep the subtitle tracks %v, got %v", src, out)
	}
	return nil
}

func theOutputVideoShouldBeSmallerThanTheSource(ctx context.Context) error {
	src, out, err := sizes(stateFrom(ctx))
	if err != nil {
		return err
	}
	if out >= src {
		return fmt.Errorf("expected the output (%d bytes) to be smaller than the source (%d bytes)", out, src)
	}
	return nil
}

func theOutputVideoShouldBeBiggerThanTheSource(ctx context.Context) error {
	src, out, err := sizes(stateFrom(ctx))
	if err != nil {
		return err
	}
	if out <= src {
		return fmt.Errorf("expected the output (%d bytes) to be bigger than the source (%d bytes)", out, src)
	}
	return nil
}

func sizes(st *scenarioState) (src, out int64, err error) {
	srcInfo, err := os.Stat(st.input)
	if err != nil {
		return 0, 0, err
	}
	outInfo, err := os.Stat(st.output)
	if err != nil {
		return 0, 0, err
	}
	return srcInfo.Size(), outInfo.Size(), nil
}

func theProgramShouldWarnThatTheOutputIsBiggerThanTheSource(ctx context.Context) error {
	st := stateFrom(ctx)
	if !strings.Contains(st.stderr, "bigger than the source") {
		return fmt.Errorf("expected a warning that the output is bigger than the source on stderr, got:\n%s", st.stderr)
	}
	return nil
}

func theProgramShouldSayThatTheVideoIsNotResized(ctx context.Context) error {
	st := stateFrom(ctx)
	if err := st.runErr; err != nil {
		return fmt.Errorf("the program failed: %w\nstdout:\n%s\nstderr:\n%s", err, st.stdout, st.stderr)
	}
	if !strings.Contains(st.stdout, "not resized") {
		return fmt.Errorf("expected the program to say that the video is not resized, got:\n%s", st.stdout)
	}
	return nil
}

var cqAdvicePattern = regexp.MustCompile(`--cq (\d+)`)

func theProgramShouldAdviseACQHigherThan(ctx context.Context, current int) error {
	st := stateFrom(ctx)
	m := cqAdvicePattern.FindStringSubmatch(st.stderr)
	if m == nil {
		return fmt.Errorf("expected the program to advise a --cq value on stderr, got:\n%s", st.stderr)
	}
	advised, _ := strconv.Atoi(m[1])
	if advised <= current {
		return fmt.Errorf("expected an advised --cq higher than %d, got %d", current, advised)
	}
	return nil
}

func theOutputVideoShouldBeEncodedWithACRFOf(ctx context.Context, want float64) error {
	st := stateFrom(ctx)

	got, found, err := readCRF(st.output)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("no CRF found in the encoder settings of %s", filepath.Base(st.output))
	}
	if got != want {
		return fmt.Errorf("expected the output to be encoded with a CRF of %g, got %g", want, got)
	}
	return nil
}

var crfPattern = regexp.MustCompile(`crf=(\d+(?:\.\d+)?)`)

// readCRF finds the CRF that x264/x265 record in their encoder settings,
// which they embed in the bitstream as plain text.
func readCRF(path string) (crf float64, found bool, err error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, false, err
	}
	m := crfPattern.FindSubmatch(data)
	if m == nil {
		return 0, false, nil
	}
	crf, err = strconv.ParseFloat(string(m[1]), 64)
	return crf, err == nil, err
}

// programEnv is the test's environment without the VIDTOOL_ variables, so a
// developer's own settings don't leak into the scenarios, plus the ones the
// scenario set.
func programEnv(set map[string]string) []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "VIDTOOL_") {
			env = append(env, kv)
		}
	}
	for k, v := range set {
		env = append(env, k+"="+v)
	}
	return env
}

// probeVideo reports the codec and height of the first video stream.
func probeVideo(path string) (codec string, height int, err error) {
	out, err := exec.Command("ffprobe", "-v", "error",
		"-select_streams", "v:0",
		"-show_entries", "stream=codec_name,height",
		"-of", "json", path).Output()
	if err != nil {
		return "", 0, fmt.Errorf("ffprobe on %s: %w", path, err)
	}

	var probe struct {
		Streams []struct {
			CodecName string `json:"codec_name"`
			Height    int    `json:"height"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(out, &probe); err != nil {
		return "", 0, fmt.Errorf("decoding ffprobe output: %w", err)
	}
	if len(probe.Streams) == 0 {
		return "", 0, fmt.Errorf("%s has no video stream", path)
	}
	return probe.Streams[0].CodecName, probe.Streams[0].Height, nil
}

// probeSubtitles describes each subtitle track as "codec/language".
func probeSubtitles(path string) ([]string, error) {
	out, err := exec.Command("ffprobe", "-v", "error",
		"-select_streams", "s",
		"-show_entries", "stream=codec_name:stream_tags=language",
		"-of", "json", path).Output()
	if err != nil {
		return nil, fmt.Errorf("ffprobe on %s: %w", path, err)
	}

	var probe struct {
		Streams []struct {
			CodecName string `json:"codec_name"`
			Tags      struct {
				Language string `json:"language"`
			} `json:"tags"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(out, &probe); err != nil {
		return nil, fmt.Errorf("decoding ffprobe output: %w", err)
	}
	tracks := make([]string, 0, len(probe.Streams))
	for _, s := range probe.Streams {
		tracks = append(tracks, s.CodecName+"/"+s.Tags.Language)
	}
	return tracks, nil
}

func runCapturing(cmd *exec.Cmd) (stdout, stderr string, err error) {
	var outBuf, errBuf writerString
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err = cmd.Run()
	return outBuf.String(), errBuf.String(), err
}

// writerString is a minimal io.Writer that accumulates output as a string.
type writerString struct{ b []byte }

func (w *writerString) Write(p []byte) (int, error) {
	w.b = append(w.b, p...)
	return len(p), nil
}

func (w *writerString) String() string { return string(w.b) }

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()

	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	return out.Close()
}

func keys(m map[string]bool) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	return ks
}

// buildBinary builds ./cmd/<name> into dir. On failure it returns an empty
// path, so the scenarios that need it fail with the printed message.
func buildBinary(dir, name string) string {
	path := filepath.Join(dir, name)
	build := exec.Command("go", "build", "-o", path, "./cmd/"+name)
	build.Dir = ".."
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Printf("building ./cmd/%s failed: %v\n%s\n", name, err, out)
		return ""
	}
	return path
}

func InitializeTestSuite(sc *godog.TestSuiteContext) {
	sc.BeforeSuite(func() {
		dir, err := os.MkdirTemp("", "vidtool-build-")
		if err != nil {
			panic(err)
		}
		buildDir = dir
		binaryPath = buildBinary(dir, "vidtool")
		webBinaryPath = buildBinary(dir, "vidtool-web")
	})

	sc.AfterSuite(func() {
		if buildDir != "" {
			os.RemoveAll(buildDir)
		}
	})
}

func InitializeScenario(sc *godog.ScenarioContext) {
	sc.Before(func(ctx context.Context, _ *godog.Scenario) (context.Context, error) {
		if binaryPath == "" {
			return ctx, fmt.Errorf("the vidtool binary is not built yet (./cmd/vidtool does not compile)")
		}
		dir, err := os.MkdirTemp("", "vidtool-run-")
		if err != nil {
			return ctx, err
		}
		return context.WithValue(ctx, stateKey{}, &scenarioState{workDir: dir, env: map[string]string{}}), nil
	})

	sc.After(func(ctx context.Context, _ *godog.Scenario, _ error) (context.Context, error) {
		if st, ok := ctx.Value(stateKey{}).(*scenarioState); ok {
			st.web.stop()
			os.RemoveAll(st.workDir)
		}
		return ctx, nil
	})

	sc.Given(`^the user chose a video "([^"]*)"$`, theUserChoseAVideo)
	sc.Given(`^the user chose a video "([^"]*)" in the folder "([^"]*)"$`, theUserChoseAVideoInTheFolder)
	sc.Given(`^the video has a subtitle track$`, theVideoHasASubtitleTrack)
	sc.Given(`^set the height to (\d+)$`, setTheHeightTo)
	sc.Given(`^chose to compress it with the GPU$`, choseToCompressItWithTheGPU)
	sc.Given(`^set the constant quality to (\d+)$`, setTheConstantQualityTo)
	sc.Given(`^set the environment variable "([^"]*)" to "([^"]*)"$`, setTheEnvironmentVariableTo)
	sc.When(`^the user runs the program$`, theUserRunsTheProgram)
	sc.Then(`^the program should show the percentage of the task$`, theProgramShouldShowThePercentageOfTheTask)
	sc.Then(`^the program should generate a video file "([^"]*)"$`, theProgramShouldGenerateAVideoFile)
	sc.Then(`^the output video should use the same codec as the source$`, theOutputVideoShouldUseTheSameCodecAsTheSource)
	sc.Then(`^the output video should be encoded in H\.265 by the GPU$`, theOutputVideoShouldBeEncodedInH265ByTheGPU)
	sc.Then(`^the output video should keep the height of the source$`, theOutputVideoShouldKeepTheHeightOfTheSource)
	sc.Then(`^the output video should keep the subtitle tracks of the source$`, theOutputVideoShouldKeepTheSubtitleTracksOfTheSource)
	sc.Then(`^the output video should be smaller than the source$`, theOutputVideoShouldBeSmallerThanTheSource)
	sc.Then(`^the output video should be bigger than the source$`, theOutputVideoShouldBeBiggerThanTheSource)
	sc.Then(`^the program should warn that the output is bigger than the source$`, theProgramShouldWarnThatTheOutputIsBiggerThanTheSource)
	sc.Then(`^the program should say that the video is not resized$`, theProgramShouldSayThatTheVideoIsNotResized)
	sc.Then(`^the program should advise a --cq higher than (\d+)$`, theProgramShouldAdviseACQHigherThan)
	sc.Then(`^the output video should be encoded with a CRF of (\d+(?:\.\d+)?)$`, theOutputVideoShouldBeEncodedWithACRFOf)
	initializeWebSteps(sc)
	initializeCandidateSteps(sc)
	initializeAudioSteps(sc)
	initializeRemoveAudioSteps(sc)
	initializeHistorySteps(sc)
}

func TestFeatures(t *testing.T) {
	suite := godog.TestSuite{
		Name:                 "video-tools",
		TestSuiteInitializer: InitializeTestSuite,
		ScenarioInitializer:  InitializeScenario,
		Options: &godog.Options{
			Format:   "pretty",
			Paths:    []string{"."},
			Strict:   true,
			TestingT: t,
		},
	}
	if suite.Run() != 0 {
		t.Fatal("non-zero status returned, failed to run feature tests")
	}
}
