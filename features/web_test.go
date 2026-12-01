package features_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/cucumber/godog"
)

// webState is what a scenario accumulates about the web app it runs.
type webState struct {
	cmd     *exec.Cmd
	logs    bytes.Buffer
	baseURL string
	// cacheDir holds the analysis cache, outside the work folder.
	cacheDir string

	// The options of the next items added to the queue.
	suffix   string
	replace  bool
	maxWidth int

	// The source as it was before it was queued.
	srcSize int64
	srcHash [sha256.Size]byte

	ids      []int
	items    []webItem
	percents []int
	paused   bool
	analysis analysisState
	// proposal is the analysis' proposal for the scenario's video, if any.
	proposal *candidate
	// audioProposals are its proposals to remove audio tracks from it, by
	// audio choice.
	audioProposals map[string]*candidate

	browse       browseResult
	browseStatus int
	browseError  string
}

// webItem and browseResult mirror the JSON the web app sends.
type webItem struct {
	ID      int    `json:"id"`
	Path    string `json:"path"`
	Status  string `json:"status"`
	Percent int    `json:"percent"`
	Message string `json:"message"`
	Output  string `json:"output"`
}

type browseResult struct {
	Path string `json:"path"`
	Dirs []struct {
		Name string `json:"name"`
		Path string `json:"path"`
	} `json:"dirs"`
	Videos []struct {
		Name string `json:"name"`
		Path string `json:"path"`
		Size int64  `json:"size"`
	} `json:"videos"`
}

// finished are the statuses an item no longer leaves.
var finished = []string{"done", "kept", "failed", "stopped"}

// queueTimeout bounds how long a scenario waits for its items to finish.
const queueTimeout = 3 * time.Minute

func (w *webState) stop() {
	if w.cmd != nil && w.cmd.Process != nil {
		w.cmd.Process.Kill()
		w.cmd.Wait()
	}
	if w.cacheDir != "" {
		os.RemoveAll(w.cacheDir)
	}
}

func choseToReplaceTheOriginal(ctx context.Context) error {
	stateFrom(ctx).web.replace = true
	return nil
}

func choseToAddTheSuffix(ctx context.Context, suffix string) error {
	stateFrom(ctx).web.suffix = suffix
	return nil
}

func theWebAppServesTheWorkFolder(ctx context.Context) error {
	st := stateFrom(ctx)
	if webBinaryPath == "" {
		return errors.New("the vidtool-web binary is not built (./cmd/vidtool-web does not compile)")
	}

	addr, err := freeAddress()
	if err != nil {
		return err
	}
	w := &st.web
	if w.cacheDir, err = os.MkdirTemp("", "vidtool-cache-"); err != nil {
		return err
	}
	return w.start(st, addr)
}

// start runs the web app on addr, keeping what it remembers in w.cacheDir,
// and waits until it answers.
func (w *webState) start(st *scenarioState, addr string) error {
	w.cmd = exec.Command(webBinaryPath, "--dir", st.workDir, "--addr", addr,
		"--cache", filepath.Join(w.cacheDir, "analysis.json"),
		"--history", filepath.Join(w.cacheDir, "history.json"))
	w.cmd.Env = programEnv(st.env)
	w.cmd.Stdout, w.cmd.Stderr = &w.logs, &w.logs
	if err := w.cmd.Start(); err != nil {
		return err
	}
	w.baseURL = "http://" + addr

	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if resp, err := http.Get(w.baseURL + "/"); err == nil {
			resp.Body.Close()
			return nil
		}
		if w.cmd.ProcessState != nil {
			break
		}
	}
	return fmt.Errorf("the web app did not start on %s:\n%s", addr, w.logs.String())
}

// freeAddress finds a local port nothing listens on.
func freeAddress() (string, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	defer l.Close()
	return l.Addr().String(), nil
}

func theUserAddsTheVideoToTheQueueInTheWebApp(ctx context.Context) error {
	st := stateFrom(ctx)

	data, err := os.ReadFile(st.input)
	if err != nil {
		return err
	}
	st.web.srcSize, st.web.srcHash = int64(len(data)), sha256.Sum256(data)
	return queue(ctx, st.input)
}

func theUserAddsThePathToTheQueueInTheWebApp(ctx context.Context, path string) error {
	return queue(ctx, path)
}

// queue adds paths to the web app's queue with the scenario's options, and
// waits until they are finished.
func queue(ctx context.Context, paths ...string) error {
	if err := add(ctx, paths...); err != nil {
		return err
	}
	return stateFrom(ctx).web.waitUntilFinished()
}

func theUserAddsTheVideoToTheQueueInTheWebAppWithoutWaiting(ctx context.Context) error {
	return add(ctx, stateFrom(ctx).input)
}

// add puts paths in the web app's queue with the scenario's options.
func add(ctx context.Context, paths ...string) error {
	st := stateFrom(ctx)
	w := &st.web

	body, err := json.Marshal(map[string]any{
		"paths":    paths,
		"height":   st.height,
		"maxWidth": w.maxWidth,
		"compress": st.compress,
		"cq":       st.cq,
		"audio":    st.audio,
		"suffix":   w.suffix,
		"replace":  w.replace,
	})
	if err != nil {
		return err
	}
	resp, err := http.Post(w.baseURL+"/api/queue", "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("POST /api/queue: %s", resp.Status)
	}
	var added struct {
		Items []webItem `json:"items"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&added); err != nil {
		return fmt.Errorf("decoding the queued items: %w", err)
	}
	for _, it := range added.Items {
		w.ids = append(w.ids, it.ID)
	}
	return nil
}

// control presses the queue's pause, play or stop button.
func control(ctx context.Context, action string) error {
	w := &stateFrom(ctx).web
	resp, err := http.Post(w.baseURL+"/api/"+action, "application/json", nil)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("POST /api/%s: %s", action, resp.Status)
	}
	return nil
}

func theUserPausesTheQueueInTheWebApp(ctx context.Context) error {
	return control(ctx, "pause")
}

func theUserResumesTheQueueInTheWebApp(ctx context.Context) error {
	if err := control(ctx, "play"); err != nil {
		return err
	}
	return stateFrom(ctx).web.waitUntilFinished()
}

func theUserStopsTheQueueInTheWebApp(ctx context.Context) error {
	if err := control(ctx, "stop"); err != nil {
		return err
	}
	return stateFrom(ctx).web.waitUntilFinished()
}

// pauseCheck is how long a paused queue must hold its videos.
const pauseCheck = 2 * time.Second

func theVideoShouldStayQueuedWhileTheQueueIsPaused(ctx context.Context) error {
	w := &stateFrom(ctx).web
	for end := time.Now().Add(pauseCheck); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		if err := w.readSnapshot(); err != nil {
			return err
		}
		if !w.paused {
			return errors.New("expected the queue to be paused")
		}
		it, err := w.onlyItem()
		if err != nil {
			return err
		}
		if it.Status != "queued" {
			return fmt.Errorf("expected the video to stay queued while paused, it is %q", it.Status)
		}
	}
	return nil
}

func theQueueShouldNotBePaused(ctx context.Context) error {
	w := &stateFrom(ctx).web
	if err := w.readSnapshot(); err != nil {
		return err
	}
	if w.paused {
		return errors.New("expected the queue not to be paused")
	}
	return nil
}

// readSnapshot reads the queue once.
func (w *webState) readSnapshot() error {
	return w.follow(func() bool { return true })
}

// waitUntilFinished follows the queue's events until the scenario's items are
// finished, noting the percentages they go through.
func (w *webState) waitUntilFinished() error {
	return w.follow(func() bool {
		if len(w.items) != len(w.ids) {
			return false
		}
		for _, it := range w.items {
			if !slices.Contains(finished, it.Status) {
				return false
			}
		}
		return true
	})
}

// follow reads the queue's events into w until enough returns true.
func (w *webState) follow(enough func() bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), queueTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, w.baseURL+"/api/events", nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(nil, 1<<20)
	for scanner.Scan() {
		data, ok := strings.CutPrefix(scanner.Text(), "data: ")
		if !ok {
			continue
		}
		var snapshot struct {
			Items    []webItem     `json:"items"`
			Paused   bool          `json:"paused"`
			Analysis analysisState `json:"analysis"`
		}
		if err := json.Unmarshal([]byte(data), &snapshot); err != nil {
			return fmt.Errorf("decoding an event: %w", err)
		}

		w.paused = snapshot.Paused
		w.analysis = snapshot.Analysis
		w.items = w.items[:0]
		for _, it := range snapshot.Items {
			if !slices.Contains(w.ids, it.ID) {
				continue
			}
			w.items = append(w.items, it)
			if it.Status == "running" && (len(w.percents) == 0 || w.percents[len(w.percents)-1] != it.Percent) {
				w.percents = append(w.percents, it.Percent)
			}
		}
		if enough() {
			return nil
		}
	}
	return fmt.Errorf("the queue did not finish (%v); last items: %+v\nweb app logs:\n%s",
		scanner.Err(), w.items, w.logs.String())
}

// onlyItem is the single item the scenario queued.
func (w *webState) onlyItem() (webItem, error) {
	if len(w.items) != 1 {
		return webItem{}, fmt.Errorf("expected one item in the queue, got %+v", w.items)
	}
	return w.items[0], nil
}

func theWebAppShouldShowThePercentageOfTheVideo(ctx context.Context) error {
	w := &stateFrom(ctx).web
	it, err := w.onlyItem()
	if err != nil {
		return err
	}
	if len(w.percents) < 2 {
		return fmt.Errorf("expected the percentage to progress through several values, got %v", w.percents)
	}
	if it.Percent != 100 {
		return fmt.Errorf("expected the finished item at 100%%, got %d%%", it.Percent)
	}
	return nil
}

func theQueueShouldShowTheVideoAs(status string) func(context.Context) error {
	return func(ctx context.Context) error {
		it, err := stateFrom(ctx).web.onlyItem()
		if err != nil {
			return err
		}
		if it.Status != status {
			return fmt.Errorf("expected the item to be %q, got %q (%s)", status, it.Status, it.Message)
		}
		stateFrom(ctx).output = it.Output
		return nil
	}
}

func theOriginalVideoShouldBeReplacedByAVideoPixelsHigh(ctx context.Context, height int) error {
	st := stateFrom(ctx)

	info, err := os.Stat(st.input)
	if err != nil {
		return fmt.Errorf("the original is gone: %w", err)
	}
	if info.Size() >= st.web.srcSize {
		return fmt.Errorf("expected a smaller file in place of the original (%d bytes), got %d bytes", st.web.srcSize, info.Size())
	}
	_, got, err := probeVideo(st.input)
	if err != nil {
		return err
	}
	if got != height {
		return fmt.Errorf("expected the replaced video to be %d pixels high, got %d", height, got)
	}
	return nil
}

func theOriginalVideoShouldBeUnchanged(ctx context.Context) error {
	st := stateFrom(ctx)
	data, err := os.ReadFile(st.input)
	if err != nil {
		return fmt.Errorf("the original is gone: %w", err)
	}
	if sha256.Sum256(data) != st.web.srcHash {
		return errors.New("the original video was modified")
	}
	return nil
}

func theWorkFolderShouldOnlyContainTheOriginalVideo(ctx context.Context) error {
	st := stateFrom(ctx)
	entries, err := os.ReadDir(st.workDir)
	if err != nil {
		return err
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if want := filepath.Base(st.input); len(names) != 1 || names[0] != want {
		return fmt.Errorf("expected the work folder to only contain %s, got %v", want, names)
	}
	return nil
}

func theUserOpensTheWebApp(ctx context.Context) error {
	return browse(ctx, "")
}

func theUserOpensTheFolderInTheWebApp(ctx context.Context, path string) error {
	return browse(ctx, path)
}

func browse(ctx context.Context, path string) error {
	w := &stateFrom(ctx).web
	resp, err := http.Get(w.baseURL + "/api/browse?path=" + url.QueryEscape(path))
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	w.browseStatus = resp.StatusCode
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error string `json:"error"`
		}
		json.NewDecoder(resp.Body).Decode(&e)
		w.browseError = e.Error
		return nil
	}
	w.browse = browseResult{}
	return json.NewDecoder(resp.Body).Decode(&w.browse)
}

func theUserSearchesInTheWebApp(ctx context.Context, query string) error {
	w := &stateFrom(ctx).web
	resp, err := http.Get(w.baseURL + "/api/search?q=" + url.QueryEscape(query))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET /api/search: %s", resp.Status)
	}
	w.browse = browseResult{}
	return json.NewDecoder(resp.Body).Decode(&w.browse)
}

func theWebAppShouldFindTheFolder(ctx context.Context, name string) error {
	st := stateFrom(ctx)
	for _, d := range st.web.browse.Dirs {
		if d.Name == name {
			if d.Path != filepath.Dir(st.input) {
				return fmt.Errorf("expected the folder %q at %s, got %s", name, filepath.Dir(st.input), d.Path)
			}
			return nil
		}
	}
	return fmt.Errorf("expected the search to find the folder %q, got %+v", name, st.web.browse.Dirs)
}

func theWebAppShouldListTheFolder(ctx context.Context, name string) error {
	st := stateFrom(ctx)
	b := st.web.browse
	for _, d := range b.Dirs {
		if d.Name == name {
			if want := filepath.Join(st.workDir, name); d.Path != want {
				return fmt.Errorf("expected the folder %q to have the full path %s, got %s", name, want, d.Path)
			}
			return nil
		}
	}
	return fmt.Errorf("expected the folder %q in %s, got %+v", name, b.Path, b.Dirs)
}

func theWebAppShouldListTheVideoWithItsFullPath(ctx context.Context, name string) error {
	st := stateFrom(ctx)
	b := st.web.browse
	for _, v := range b.Videos {
		if v.Name == name {
			if v.Path != st.input {
				return fmt.Errorf("expected the video %q to have the full path %s, got %s", name, st.input, v.Path)
			}
			return nil
		}
	}
	return fmt.Errorf("expected the video %q in %s, got %+v", name, b.Path, b.Videos)
}

func theWebAppShouldRefuseItBecauseItIsOutsideTheServedFolder(ctx context.Context) error {
	w := &stateFrom(ctx).web
	if w.browseStatus == http.StatusOK {
		return fmt.Errorf("expected the web app to refuse the folder, it listed %s", w.browse.Path)
	}
	if !strings.Contains(w.browseError, "outside the served folder") {
		return fmt.Errorf("expected the refusal to say the folder is outside the served folder, got %d %q",
			w.browseStatus, w.browseError)
	}
	return nil
}

func theQueueShouldShowThePathAsFailedBecauseItIsOutsideTheServedFolder(ctx context.Context) error {
	it, err := stateFrom(ctx).web.onlyItem()
	if err != nil {
		return err
	}
	if it.Status != "failed" || !strings.Contains(it.Message, "outside the served folder") {
		return fmt.Errorf("expected the item to fail as outside the served folder, got %q (%s)", it.Status, it.Message)
	}
	return nil
}

func initializeWebSteps(sc *godog.ScenarioContext) {
	sc.Given(`^chose to replace the original$`, choseToReplaceTheOriginal)
	sc.Given(`^chose to add the suffix "([^"]*)"$`, choseToAddTheSuffix)
	sc.Given(`^the web app serves the work folder$`, theWebAppServesTheWorkFolder)
	sc.When(`^the user adds the video to the queue in the web app$`, theUserAddsTheVideoToTheQueueInTheWebApp)
	sc.When(`^the user adds the path "([^"]*)" to the queue in the web app$`, theUserAddsThePathToTheQueueInTheWebApp)
	sc.When(`^the user adds the video to the queue in the web app without waiting$`, theUserAddsTheVideoToTheQueueInTheWebAppWithoutWaiting)
	sc.When(`^the user pauses the queue in the web app$`, theUserPausesTheQueueInTheWebApp)
	sc.When(`^the user resumes the queue in the web app$`, theUserResumesTheQueueInTheWebApp)
	sc.When(`^the user stops the queue in the web app$`, theUserStopsTheQueueInTheWebApp)
	sc.When(`^the user opens the web app$`, theUserOpensTheWebApp)
	sc.When(`^the user opens the folder "([^"]*)" in the web app$`, theUserOpensTheFolderInTheWebApp)
	sc.Then(`^the web app should show the percentage of the video$`, theWebAppShouldShowThePercentageOfTheVideo)
	sc.Then(`^the queue should show the video as done$`, theQueueShouldShowTheVideoAs("done"))
	sc.Then(`^the queue should show that the original was kept$`, theQueueShouldShowTheVideoAs("kept"))
	sc.Then(`^the queue should show the video as stopped$`, theQueueShouldShowTheVideoAs("stopped"))
	sc.Then(`^the video should stay queued while the queue is paused$`, theVideoShouldStayQueuedWhileTheQueueIsPaused)
	sc.Then(`^the queue should not be paused$`, theQueueShouldNotBePaused)
	sc.Then(`^the original video should be replaced by a video (\d+) pixels high$`, theOriginalVideoShouldBeReplacedByAVideoPixelsHigh)
	sc.Then(`^the original video should be unchanged$`, theOriginalVideoShouldBeUnchanged)
	sc.Then(`^the work folder should only contain the original video$`, theWorkFolderShouldOnlyContainTheOriginalVideo)
	sc.When(`^the user searches "([^"]*)" in the web app$`, theUserSearchesInTheWebApp)
	sc.Then(`^the web app should list the folder "([^"]*)"$`, theWebAppShouldListTheFolder)
	sc.Then(`^the web app should find the folder "([^"]*)"$`, theWebAppShouldFindTheFolder)
	sc.Then(`^the web app should find the video "([^"]*)" with its full path$`, theWebAppShouldListTheVideoWithItsFullPath)
	sc.Then(`^the web app should list the video "([^"]*)" with its full path$`, theWebAppShouldListTheVideoWithItsFullPath)
	sc.Then(`^the web app should refuse it because it is outside the served folder$`, theWebAppShouldRefuseItBecauseItIsOutsideTheServedFolder)
	sc.Then(`^the queue should show the path as failed because it is outside the served folder$`, theQueueShouldShowThePathAsFailedBecauseItIsOutsideTheServedFolder)
}
