package features_test

import (
	"context"
	"fmt"
	"os/exec"
	"strings"

	"github.com/cucumber/godog"
)

// videoHash is the MD5 of the packets of the video stream of path: the same
// for a stream copied as it is.
func videoHash(path string) (string, error) {
	out, err := exec.Command("ffmpeg", "-v", "error", "-i", path, "-map", "0:v:0", "-c", "copy", "-f", "md5", "-").Output()
	if err != nil {
		return "", fmt.Errorf("hashing the video of %s: %w", path, err)
	}
	return strings.TrimSpace(string(out)), nil
}

func theOutputVideoShouldHaveTheSameVideoStreamAsTheSource(ctx context.Context) error {
	st := stateFrom(ctx)
	src, err := videoHash(st.input)
	if err != nil {
		return err
	}
	out, err := videoHash(st.output)
	if err != nil {
		return err
	}
	if src != out {
		return fmt.Errorf("expected the video stream to be copied as it is, its hash went from %s to %s", src, out)
	}
	return nil
}

func theProgramShouldFailSaying(ctx context.Context, message string) error {
	st := stateFrom(ctx)
	if st.runErr == nil {
		return fmt.Errorf("expected the program to fail, it succeeded:\n%s", st.stdout)
	}
	if !strings.Contains(st.stderr, message) {
		return fmt.Errorf("expected the program to say %q, it said:\n%s", message, st.stderr)
	}
	return nil
}

// audioChoices are the audio choices by the name the scenarios give them;
// none is French and English.
var audioChoices = map[string]string{"": "fr-en-dts", "the main languages": "main"}

func theWebAppShouldProposeToRemoveAudioTracksFromTheVideoKeeping(ctx context.Context, language, kept string) error {
	w := &stateFrom(ctx).web
	c := w.audioProposals[audioChoices[language]]
	if c == nil {
		return fmt.Errorf("expected the video to be proposed to remove audio tracks (%s), the proposals are %+v",
			audioChoices[language], w.analysis.Audio)
	}
	if !strings.Contains(c.AudioTracks, "keeps "+kept+";") {
		return fmt.Errorf("expected the proposal to keep %s, it says %q", kept, c.AudioTracks)
	}
	if c.Estimate >= c.Size {
		return fmt.Errorf("expected the proposal to save space, %d -> %d bytes", c.Size, c.Estimate)
	}
	return nil
}

func theWebAppShouldNotProposeToRemoveAudioTracksFromTheVideo(ctx context.Context) error {
	w := &stateFrom(ctx).web
	if len(w.analysis.Audio["fr-en-dts"]) != 0 {
		return fmt.Errorf("expected no proposal to remove audio tracks, got %+v", w.analysis.Audio)
	}
	return nil
}

func theUserQueuesTheVideoProposedToRemoveAudioTracks(ctx context.Context) error {
	st := stateFrom(ctx)
	c := st.web.audioProposals["fr-en-dts"]
	if c == nil {
		return fmt.Errorf("expected the video to be proposed to remove audio tracks, the proposals are %+v", st.web.analysis.Audio)
	}
	st.height, st.compress, st.cq, st.audio = c.Request.Height, c.Request.Compress, c.Request.CQ, c.Request.Audio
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

func initializeRemoveAudioSteps(sc *godog.ScenarioContext) {
	sc.When(`^the user queues the video proposed to remove audio tracks$`, theUserQueuesTheVideoProposedToRemoveAudioTracks)
	sc.Then(`^the output video should have the same video stream as the source$`, theOutputVideoShouldHaveTheSameVideoStreamAsTheSource)
	sc.Then(`^the program should fail saying "([^"]*)"$`, theProgramShouldFailSaying)
	sc.Then(`^the web app should propose to remove audio tracks from the video(?: for (the main languages))?, keeping "([^"]*)"$`, theWebAppShouldProposeToRemoveAudioTracksFromTheVideoKeeping)
	sc.Then(`^the web app should not propose to remove audio tracks from the video$`, theWebAppShouldNotProposeToRemoveAudioTracksFromTheVideo)
}
