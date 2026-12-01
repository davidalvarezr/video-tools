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

func initializeRemoveAudioSteps(sc *godog.ScenarioContext) {
	sc.Then(`^the output video should have the same video stream as the source$`, theOutputVideoShouldHaveTheSameVideoStreamAsTheSource)
	sc.Then(`^the program should fail saying "([^"]*)"$`, theProgramShouldFailSaying)
}
