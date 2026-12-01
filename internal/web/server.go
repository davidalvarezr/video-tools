// Package web serves the vidtool web app: a page to browse the videos of a
// folder, queue encodes and follow their progress.
package web

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
)

//go:embed static
var static embed.FS

type server struct {
	root     string
	queue    *Queue
	analyzer *Analyzer
	history  *History
}

// New serves the web app for the videos under dir, keeping the analysis
// results at cachePath and the encoded videos at historyPath. The encodes
// stop when ctx is done.
func New(ctx context.Context, dir, cachePath, historyPath string) (http.Handler, string, error) {
	root, err := rootDir(dir)
	if err != nil {
		return nil, "", fmt.Errorf("the folder to serve: %w", err)
	}
	history := OpenHistory(historyPath)
	q := NewQueue(ctx, root, history)
	s := &server{root: root, queue: q, history: history, analyzer: NewAnalyzer(ctx, root, cachePath, history, q.changed)}

	files, err := fs.Sub(static, "static")
	if err != nil {
		return nil, "", err
	}
	mux := http.NewServeMux()
	mux.Handle("GET /", noCache(http.FileServerFS(files)))
	mux.HandleFunc("GET /api/browse", s.browse)
	mux.HandleFunc("GET /api/search", s.search)
	mux.HandleFunc("POST /api/queue", s.add)
	mux.HandleFunc("GET /api/events", s.events)
	mux.HandleFunc("POST /api/pause", s.control(s.queue.Pause))
	mux.HandleFunc("POST /api/play", s.control(s.queue.Play))
	mux.HandleFunc("POST /api/stop", s.control(s.queue.Stop))
	mux.HandleFunc("POST /api/analysis/play", s.analysisPlay)
	mux.HandleFunc("POST /api/analysis/pause", s.analysisControl(s.analyzer.Pause))
	mux.HandleFunc("POST /api/analysis/stop", s.analysisControl(s.analyzer.Stop))
	mux.HandleFunc("GET /api/analysis/known", s.analysisKnown)
	mux.HandleFunc("GET /api/analysis/file", s.analysisFile)
	mux.HandleFunc("GET /api/history", s.historyList)
	mux.HandleFunc("POST /api/history/forget", s.historyForget)
	return mux, root, nil
}

// noCache makes browsers fetch the page again on each load: the embedded files
// have no modification time to revalidate against, so without it a browser
// may keep showing the page of an older build.
func noCache(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		h.ServeHTTP(w, r)
	})
}

// control serves the queue's pause, play and stop buttons.
func (s *server) control(action func()) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		action()
		writeJSON(w, http.StatusOK, map[string]bool{"paused": s.queue.Paused()})
	}
}

func (s *server) analysisPlay(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request: " + err.Error()})
		return
	}
	run, err := s.analyzer.Play(req.Path)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"run": run})
}

func (s *server) analysisControl(action func()) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		action()
		writeJSON(w, http.StatusOK, s.analyzer.Snapshot())
	}
}

func (s *server) analysisKnown(w http.ResponseWriter, r *http.Request) {
	compress, audio, err := s.analyzer.Known(r.URL.Query().Get("path"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"candidates": compress, "audio": audio})
}

func (s *server) analysisFile(w http.ResponseWriter, r *http.Request) {
	found, ok := s.analyzer.File(r.URL.Query().Get("path"))
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "this video has not been analysed"})
		return
	}
	writeJSON(w, http.StatusOK, found)
}

func (s *server) historyList(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"entries": s.history.Entries()})
}

func (s *server) historyForget(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID int `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request: " + err.Error()})
		return
	}
	found, err := s.history.Forget(req.ID)
	switch {
	case err != nil:
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "saving the history: " + err.Error()})
	case !found:
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such entry in the history"})
	default:
		// The analysis may list the forgotten video again.
		s.queue.changed()
		writeJSON(w, http.StatusOK, map[string]any{"entries": s.history.Entries()})
	}
}

// searchLimit keeps the result list readable; the page asks to refine the
// search beyond it.
const searchLimit = 200

func (s *server) browse(w http.ResponseWriter, r *http.Request) {
	listing, err := List(s.root, r.URL.Query().Get("path"))
	writeListing(w, listing, err)
}

func (s *server) search(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	found, err := Search(r.Context(), s.root, q.Get("path"), q.Get("q"), searchLimit)
	writeListing(w, found, err)
}

func writeListing(w http.ResponseWriter, listing Listing, err error) {
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, listing)
}

func writeError(w http.ResponseWriter, err error) {
	status := http.StatusBadRequest
	if errors.Is(err, errOutside) {
		status = http.StatusForbidden
	}
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func (s *server) add(w http.ResponseWriter, r *http.Request) {
	var req Request
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request: " + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": s.queue.Add(req)})
}

// events streams the whole queue as Server-Sent Events: once on connection,
// then after each change. A page that reloads gets the current state at once.
func (s *server) events(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming is not supported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")

	changes, cancel := s.queue.Subscribe()
	defer cancel()
	for {
		data, err := json.Marshal(map[string]any{
			"items":    s.queue.Snapshot(),
			"paused":   s.queue.Paused(),
			"analysis": s.analyzer.Snapshot(),
		})
		if err != nil {
			return
		}
		if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
			return
		}
		flusher.Flush()

		select {
		case <-r.Context().Done():
			return
		case <-changes:
		}
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
