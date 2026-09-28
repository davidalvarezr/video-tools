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
	"testing"

	"github.com/cucumber/godog"
)

// binaryPath is the vidtool binary built once for the whole suite.
var binaryPath string

// buildDir holds the binary; it is removed once all scenarios have run.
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
	env     map[string]string
	output  string
	stdout  string
	stderr  string
	runErr  error
}

type stateKey struct{}

func stateFrom(ctx context.Context) *scenarioState {
	return ctx.Value(stateKey{}).(*scenarioState)
}

func theUserChoseAVideo(ctx context.Context, name string) error {
	st := stateFrom(ctx)

	fixture := filepath.Join(testdataDir(), name)
	if _, err := os.Stat(fixture); err != nil {
		return fmt.Errorf("%w: fixture %q is missing - drop a real video at %s to run this scenario",
			godog.ErrSkip, name, fixture)
	}

	// Work in a temp dir so the generated video never lands in the repo.
	st.input = filepath.Join(st.workDir, name)
	if err := copyFile(fixture, st.input); err != nil {
		return fmt.Errorf("copying fixture into the work dir: %w", err)
	}
	return nil
}

func setTheHeightTo(ctx context.Context, height int) error {
	stateFrom(ctx).height = height
	return nil
}

func setTheEnvironmentVariableTo(ctx context.Context, name, value string) error {
	stateFrom(ctx).env[name] = value
	return nil
}

func theUserRunsTheProgram(ctx context.Context) error {
	st := stateFrom(ctx)

	cmd := exec.Command(binaryPath, "--height", strconv.Itoa(st.height), st.input)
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
	if height != st.height {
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

func InitializeTestSuite(sc *godog.TestSuiteContext) {
	sc.BeforeSuite(func() {
		dir, err := os.MkdirTemp("", "vidtool-build-")
		if err != nil {
			panic(err)
		}
		buildDir = dir
		binaryPath = filepath.Join(dir, "vidtool")

		build := exec.Command("go", "build", "-o", binaryPath, "./cmd/vidtool")
		build.Dir = ".."
		if out, err := build.CombinedOutput(); err != nil {
			// Leave the path empty so every scenario fails with this message.
			binaryPath = ""
			fmt.Printf("building ./cmd/vidtool failed: %v\n%s\n", err, out)
		}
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
			os.RemoveAll(st.workDir)
		}
		return ctx, nil
	})

	sc.Given(`^the user chose a video "([^"]*)"$`, theUserChoseAVideo)
	sc.Given(`^set the height to (\d+)$`, setTheHeightTo)
	sc.Given(`^set the environment variable "([^"]*)" to "([^"]*)"$`, setTheEnvironmentVariableTo)
	sc.When(`^the user runs the program$`, theUserRunsTheProgram)
	sc.Then(`^the program should show the percentage of the task$`, theProgramShouldShowThePercentageOfTheTask)
	sc.Then(`^the program should generate a video file "([^"]*)"$`, theProgramShouldGenerateAVideoFile)
	sc.Then(`^the output video should use the same codec as the source$`, theOutputVideoShouldUseTheSameCodecAsTheSource)
	sc.Then(`^the output video should be encoded with a CRF of (\d+(?:\.\d+)?)$`, theOutputVideoShouldBeEncodedWithACRFOf)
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
