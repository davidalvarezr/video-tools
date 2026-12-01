package features_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/cucumber/godog"
)

// audioTrack is a row of an audio tracks table.
type audioTrack struct {
	Language string
	Codec    string
	Channels int
}

func (a audioTrack) String() string {
	return fmt.Sprintf("%s %s %dch", a.Language, a.Codec, a.Channels)
}

func audioTracksOf(table *godog.Table) ([]audioTrack, error) {
	var tracks []audioTrack
	for _, row := range table.Rows[1:] {
		cell := func(i int) string { return row.Cells[i].Value }
		channels, err := strconv.Atoi(cell(2))
		if err != nil {
			return nil, fmt.Errorf("channels %q: %w", cell(2), err)
		}
		tracks = append(tracks, audioTrack{Language: cell(0), Codec: cell(1), Channels: channels})
	}
	return tracks, nil
}

var channelLayouts = map[int]string{1: "mono", 2: "stereo", 6: "5.1"}

func theUserHasAVideoMadeFromWithTheAudioTracks(ctx context.Context, name, fixture string, table *godog.Table) error {
	src := filepath.Join(testdataDir(), fixture)
	if _, err := os.Stat(src); err != nil {
		return fmt.Errorf("%w: fixture %q is missing", godog.ErrSkip, fixture)
	}
	tracks, err := audioTracksOf(table)
	if err != nil {
		return err
	}
	st := stateFrom(ctx)
	st.input = filepath.Join(st.workDir, name)

	args := []string{"-v", "error", "-i", src}
	for _, t := range tracks {
		args = append(args, "-f", "lavfi", "-i",
			fmt.Sprintf("sine=frequency=440:sample_rate=48000,aformat=channel_layouts=%s", channelLayouts[t.Channels]))
	}
	args = append(args, "-map", "0:v:0")
	for i := range tracks {
		args = append(args, "-map", strconv.Itoa(i+1)+":a")
	}
	args = append(args, "-c:v", "copy")
	for i, t := range tracks {
		codec := t.Codec
		if codec == "dts" {
			codec = "dca"
		}
		args = append(args, "-c:a:"+strconv.Itoa(i), codec, "-metadata:s:a:"+strconv.Itoa(i), "language="+t.Language)
	}
	// The tracks last as long as the video, like a film's. The DTS encoder
	// is marked experimental.
	args = append(args, "-shortest", "-strict", "-2", st.input)
	if out, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
		return fmt.Errorf("making %s: %w: %s", name, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func choseToKeepOnlyTheFrenchAndEnglishDTSAudio(ctx context.Context) error {
	st := stateFrom(ctx)
	st.audio = "fr-en-dts"
	st.args = append(st.args, "--audio", "fr-en-dts")
	return nil
}

func probeAudio(path string) ([]audioTrack, error) {
	out, err := exec.Command("ffprobe", "-v", "error", "-select_streams", "a",
		"-show_entries", "stream=codec_name,channels:stream_tags=language", "-of", "json", path).Output()
	if err != nil {
		return nil, fmt.Errorf("ffprobe %s: %w", path, err)
	}
	var probe struct {
		Streams []struct {
			CodecName string            `json:"codec_name"`
			Channels  int               `json:"channels"`
			Tags      map[string]string `json:"tags"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(out, &probe); err != nil {
		return nil, err
	}
	var tracks []audioTrack
	for _, s := range probe.Streams {
		tracks = append(tracks, audioTrack{Language: s.Tags["language"], Codec: s.CodecName, Channels: s.Channels})
	}
	return tracks, nil
}

func theOutputVideoShouldHaveTheAudioTracks(ctx context.Context, table *godog.Table) error {
	st := stateFrom(ctx)
	if err := st.runErr; err != nil {
		return fmt.Errorf("the program failed: %w\nstdout:\n%s\nstderr:\n%s", err, st.stdout, st.stderr)
	}
	output := st.output
	if output == "" {
		output = filepath.Join(st.workDir, strings.TrimSuffix(filepath.Base(st.input), filepath.Ext(st.input))+
			"_"+strconv.Itoa(st.height)+filepath.Ext(st.input))
	}
	want, err := audioTracksOf(table)
	if err != nil {
		return err
	}
	got, err := probeAudio(output)
	if err != nil {
		return err
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		return fmt.Errorf("expected the audio tracks %v, got %v\nstdout:\n%s", want, got, st.stdout)
	}
	return nil
}

func choseToKeepTheMainLanguages(ctx context.Context) error {
	st := stateFrom(ctx)
	st.audio = "main"
	st.args = append(st.args, "--audio", "main")
	return nil
}

func initializeAudioSteps(sc *godog.ScenarioContext) {
	sc.Given(`^chose to keep the main languages$`, choseToKeepTheMainLanguages)
	sc.Given(`^the user has a video "([^"]*)" made from "([^"]*)" with the audio tracks:$`, theUserHasAVideoMadeFromWithTheAudioTracks)
	sc.Given(`^chose to keep only the French and English DTS audio$`, choseToKeepOnlyTheFrenchAndEnglishDTSAudio)
	sc.Then(`^the output video should have the audio tracks:$`, theOutputVideoShouldHaveTheAudioTracks)
}
