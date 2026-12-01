package features_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/cucumber/godog"
)

// historyEntry mirrors an entry of the web app's history.
type historyEntry struct {
	ID         int    `json:"id"`
	Source     string `json:"source"`
	Output     string `json:"output"`
	Status     string `json:"status"`
	SourceSize int64  `json:"sourceSize"`
	OutputSize int64  `json:"outputSize"`
}

func (w *webState) history() ([]historyEntry, error) {
	resp, err := http.Get(w.baseURL + "/api/history")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET /api/history: %s", resp.Status)
	}
	var body struct {
		Entries []historyEntry `json:"entries"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, fmt.Errorf("decoding the history: %w", err)
	}
	return body.Entries, nil
}

// onlyHistoryEntry is the single entry the scenario's encode left.
func (w *webState) onlyHistoryEntry() (historyEntry, error) {
	entries, err := w.history()
	if err != nil {
		return historyEntry{}, err
	}
	if len(entries) != 1 {
		return historyEntry{}, fmt.Errorf("expected one entry in the history, got %+v", entries)
	}
	return entries[0], nil
}

func theWebAppIsRestarted(ctx context.Context) error {
	st := stateFrom(ctx)
	w := &st.web
	w.cmd.Process.Kill()
	w.cmd.Wait()
	return w.start(st, strings.TrimPrefix(w.baseURL, "http://"))
}

func theHistoryShouldListTheVideoAsWithItsSizesBeforeAndAfter(ctx context.Context, status string) error {
	st := stateFrom(ctx)
	e, err := st.web.onlyHistoryEntry()
	if err != nil {
		return err
	}
	if e.Source != st.input || e.Status != status {
		return fmt.Errorf("expected %s to be %q in the history, got %+v", st.input, status, e)
	}
	if e.SourceSize != st.web.srcSize {
		return fmt.Errorf("expected the size before to be %d bytes, got %d", st.web.srcSize, e.SourceSize)
	}
	if e.OutputSize <= 0 {
		return fmt.Errorf("expected the size after, got %+v", e)
	}
	if status == "done" {
		info, err := os.Stat(e.Output)
		if err != nil {
			return fmt.Errorf("the output in the history: %w", err)
		}
		if info.Size() != e.OutputSize {
			return fmt.Errorf("expected the size after to be %d bytes, got %d", info.Size(), e.OutputSize)
		}
	}
	return nil
}

func theUserRenamesTheVideoTo(ctx context.Context, name string) error {
	st := stateFrom(ctx)
	renamed := filepath.Join(filepath.Dir(st.input), name)
	if err := os.Rename(st.input, renamed); err != nil {
		return err
	}
	st.input = renamed
	return nil
}

func theUserForgetsTheVideoInTheHistory(ctx context.Context) error {
	w := &stateFrom(ctx).web
	e, err := w.onlyHistoryEntry()
	if err != nil {
		return err
	}
	return postJSON(w.baseURL+"/api/history/forget", map[string]int{"id": e.ID}, nil)
}

func initializeHistorySteps(sc *godog.ScenarioContext) {
	sc.When(`^the web app is restarted$`, theWebAppIsRestarted)
	sc.When(`^the user renames the video to "([^"]*)"$`, theUserRenamesTheVideoTo)
	sc.When(`^the user forgets the video in the history$`, theUserForgetsTheVideoInTheHistory)
	sc.Then(`^the history should list the video as "([^"]*)" with its sizes before and after$`, theHistoryShouldListTheVideoAsWithItsSizesBeforeAndAfter)
}
