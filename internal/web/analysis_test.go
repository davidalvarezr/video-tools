package web

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/davidalvarezr/video-tools/internal/pipeline"
)

// fakeAnalyzer serves a folder of three videos with an analysis that waits
// for each file to be released, so the tests control its pace.
type fakeAnalyzer struct {
	*Analyzer
	root    string
	history *History
	release chan struct{}

	mu       sync.Mutex
	analysed []string
}

func newFakeAnalyzer(t *testing.T) *fakeAnalyzer {
	t.Helper()
	root, err := rootDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.mkv", "b.mkv", "sub/c.mp4", "notes.txt"} {
		path := filepath.Join(root, name)
		os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	f := &fakeAnalyzer{root: root, release: make(chan struct{}), history: OpenHistory(filepath.Join(t.TempDir(), "history.json"))}
	f.Analyzer = NewAnalyzer(ctx, root, filepath.Join(t.TempDir(), "cache.json"), f.history, func() {})
	f.analyse = func(ctx context.Context, path string) (result, error) {
		select {
		case <-ctx.Done():
			return result{}, ctx.Err()
		case <-f.release:
		}
		f.mu.Lock()
		f.analysed = append(f.analysed, filepath.Base(path))
		f.mu.Unlock()
		if filepath.Base(path) == "b.mkv" {
			return result{Reason: "already efficient (hevc)"}, nil
		}
		return result{Candidate: &Candidate{Path: path, Saving: int64(len(path))}}, nil
	}
	// Only a.mkv has audio tracks to remove.
	f.analyseAudio = func(ctx context.Context, path string) (map[string]result, error) {
		found := map[string]result{}
		for _, choice := range pipeline.AudioChoices {
			found[choice] = result{Reason: "no audio track to remove"}
			if filepath.Base(path) == "a.mkv" {
				found[choice] = result{Candidate: &Candidate{Path: path, Saving: 1}}
			}
		}
		return found, nil
	}
	return f
}

func (f *fakeAnalyzer) analysedCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.analysed)
}

func (f *fakeAnalyzer) wait(t *testing.T, what string, cond func(AnalysisState) bool) AnalysisState {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if s := f.Snapshot(); cond(s) {
			return s
		}
	}
	t.Fatalf("timed out waiting for %s; state %+v", what, f.Snapshot())
	return AnalysisState{}
}

func TestAnalysisRunsOnlyWhenAsked(t *testing.T) {
	f := newFakeAnalyzer(t)
	time.Sleep(50 * time.Millisecond)
	if s := f.Snapshot(); s.Running || s.Run != 0 || f.analysedCount() != 0 {
		t.Fatalf("an analysis started by itself: %+v", s)
	}
}

func TestAnalysisPauseResumeAndCache(t *testing.T) {
	f := newFakeAnalyzer(t)
	run, err := f.Play("")
	if err != nil {
		t.Fatal(err)
	}
	f.wait(t, "the files to be listed", func(s AnalysisState) bool { return s.Total == 3 })

	f.release <- struct{}{}
	f.wait(t, "the first file", func(s AnalysisState) bool { return s.Checked == 1 })

	f.Pause()
	// The file in progress may finish; the next one must not start.
	select {
	case f.release <- struct{}{}:
	case <-time.After(100 * time.Millisecond):
	}
	time.Sleep(100 * time.Millisecond)
	held := f.Snapshot().Checked
	select {
	case f.release <- struct{}{}:
		t.Fatal("a file was analysed while paused")
	case <-time.After(200 * time.Millisecond):
	}
	if s := f.Snapshot(); !s.Running || !s.Paused || s.Checked != held {
		t.Fatalf("paused analysis moved: %+v", s)
	}

	if again, _ := f.Play(""); again != run {
		t.Fatalf("resuming started run %d, want run %d to go on", again, run)
	}
	for f.Snapshot().Running {
		select {
		case f.release <- struct{}{}:
		case <-time.After(50 * time.Millisecond):
		}
	}
	s := f.Snapshot()
	if s.Checked != 3 || len(s.Candidates) != 2 {
		t.Fatalf("finished with %+v, want 3 checked and 2 candidates", s)
	}

	// A second run reuses the results: no file is analysed again.
	before := f.analysedCount()
	f.Play("")
	s = f.wait(t, "the second run", func(s AnalysisState) bool { return s.Run == run+1 && !s.Running })
	if f.analysedCount() != before || len(s.Candidates) != 2 || !s.Candidates[0].Cached {
		t.Fatalf("the second run analysed again or lost results: %+v", s)
	}
	if known, _, _ := f.Known("sub"); len(known) != 1 || filepath.Base(known[0].Path) != "c.mp4" {
		t.Errorf("Known(sub) = %+v, want only c.mp4", known)
	}
	if r, ok := f.File(filepath.Join(f.root, "b.mkv")); !ok || r.Reason != "already efficient (hevc)" {
		t.Errorf("File(b.mkv) = %+v, %v", r, ok)
	}

	// A changed file is analysed again.
	if err := os.WriteFile(filepath.Join(f.root, "a.mkv"), []byte("a longer content"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.Play("")
	f.wait(t, "the third run to reach a.mkv", func(s AnalysisState) bool { return s.Run == run+2 && s.Current != "" })
	f.release <- struct{}{}
	f.wait(t, "the third run", func(s AnalysisState) bool { return s.Run == run+2 && !s.Running })
	if f.analysedCount() != before+1 {
		t.Errorf("a changed file was not analysed again: %d analyses, want %d", f.analysedCount(), before+1)
	}
}

func TestAnalysisStop(t *testing.T) {
	f := newFakeAnalyzer(t)
	f.Play("")
	f.release <- struct{}{}
	f.wait(t, "the first file", func(s AnalysisState) bool { return s.Checked == 1 })
	f.Pause()

	f.Stop()
	s := f.Snapshot()
	if s.Running || s.Paused || len(s.Candidates) != 1 {
		t.Fatalf("after Stop: %+v, want idle with the candidate found so far", s)
	}
	select {
	case f.release <- struct{}{}:
		t.Fatal("the analysis went on after Stop")
	case <-time.After(200 * time.Millisecond):
	}
}

func TestAnalysisOfAnotherFolderReplacesTheRunningOne(t *testing.T) {
	f := newFakeAnalyzer(t)
	first, _ := f.Play("")
	f.wait(t, "the first run to start a file", func(s AnalysisState) bool { return s.Current != "" })
	second, err := f.Play("sub")
	if err != nil {
		t.Fatal(err)
	}
	if second == first {
		t.Fatal("analysing another folder did not start a new run")
	}
	f.release <- struct{}{}
	s := f.wait(t, "the second run", func(s AnalysisState) bool { return !s.Running })
	if s.Path != filepath.Join(f.root, "sub") || s.Checked != 1 {
		t.Errorf("second run = %+v", s)
	}
	if _, err := f.Play(".."); err == nil {
		t.Error("analysing outside the served folder succeeded")
	}
}

func TestAnalysisSkipsTheVideosInTheHistory(t *testing.T) {
	f := newFakeAnalyzer(t)
	a := filepath.Join(f.root, "a.mkv")
	fp, err := Fingerprint(a)
	if err != nil {
		t.Fatal(err)
	}
	// Replacing was refused: the original is unchanged, and must not be
	// proposed again.
	f.history.Add(HistoryEntry{Source: a, Status: statusKept, SourceFingerprint: fp})

	run, _ := f.Play("")
	for f.Snapshot().Running {
		select {
		case f.release <- struct{}{}:
		case <-time.After(50 * time.Millisecond):
		}
	}
	s := f.Snapshot()
	if f.analysedCount() != 2 || len(s.Candidates) != 1 || filepath.Base(s.Candidates[0].Path) != "c.mp4" {
		t.Fatalf("analysed %v, candidates %+v; want only b and c analysed, c proposed", f.analysed, s.Candidates)
	}
	if r, ok := f.File(a); !ok || !strings.Contains(r.Reason, "already encoded") {
		t.Errorf("File(a.mkv) = %+v, %v", r, ok)
	}

	// Once forgotten, it is analysed and proposed again.
	f.history.Forget(f.history.Entries()[0].ID)
	f.Play("")
	f.wait(t, "a.mkv to be analysed", func(s AnalysisState) bool { return s.Run == run+1 && s.Current == a })
	f.release <- struct{}{}
	s = f.wait(t, "the second run", func(s AnalysisState) bool { return s.Run == run+1 && !s.Running })
	if len(s.Candidates) != 2 {
		t.Errorf("after forgetting, candidates = %+v, want a and c", s.Candidates)
	}

	// A candidate encoded since it was found leaves the list and the known ones.
	c := filepath.Join(f.root, "sub", "c.mp4")
	fp, _ = Fingerprint(c)
	f.history.Add(HistoryEntry{Source: c, Status: statusDone, SourceFingerprint: fp})
	if s := f.Snapshot(); len(s.Candidates) != 1 || s.Candidates[0].Path != a {
		t.Errorf("after encoding c, candidates = %+v, want only a", s.Candidates)
	}
	if known, _, _ := f.Known(""); len(known) != 1 || known[0].Path != a {
		t.Errorf("after encoding c, known = %+v, want only a", known)
	}
}

func TestKnownHidesEncodedVideosCachedWithoutAFingerprint(t *testing.T) {
	f := newFakeAnalyzer(t)
	run, _ := f.Play("")
	for f.Snapshot().Running {
		select {
		case f.release <- struct{}{}:
		case <-time.After(50 * time.Millisecond):
		}
	}
	if s := f.Snapshot(); s.Run != run || len(s.Candidates) != 2 {
		t.Fatalf("candidates = %+v, want a and c", s.Candidates)
	}
	// A cache written before fingerprints existed.
	f.Analyzer.mu.Lock()
	for p, entry := range f.cache.Files {
		entry.Fingerprint = ""
		f.cache.Files[p] = entry
	}
	f.Analyzer.mu.Unlock()

	// c was encoded and replaced: its file is now another one, but its
	// cached result is still the original's.
	c := filepath.Join(f.root, "sub", "c.mp4")
	f.history.Add(HistoryEntry{Source: c, Output: c, Status: statusDone, SourceSize: int64(len("sub/c.mp4")), SourceFingerprint: "original"})
	a := filepath.Join(f.root, "a.mkv")
	if known, _, _ := f.Known(""); len(known) != 1 || known[0].Path != a {
		t.Errorf("known = %+v, want only a", known)
	}
	if s := f.Snapshot(); len(s.Candidates) != 1 || s.Candidates[0].Path != a {
		t.Errorf("candidates = %+v, want only a", s.Candidates)
	}
}

func TestAudioCandidatesIgnoreCompressionButNotTheQueue(t *testing.T) {
	f := newFakeAnalyzer(t)
	a := filepath.Join(f.root, "a.mkv")
	fp, _ := Fingerprint(a)
	// a.mkv is the result of an earlier encode: not worth compressing again,
	// but its audio tracks are still all there.
	f.history.Add(HistoryEntry{Source: "/elsewhere.mkv", Output: a, Status: statusDone, SourceFingerprint: "original", OutputFingerprint: fp})
	run, _ := f.Play("")
	for f.Snapshot().Running {
		select {
		case f.release <- struct{}{}:
		case <-time.After(50 * time.Millisecond):
		}
	}
	s := f.Snapshot()
	fr := s.Audio[pipeline.AudioFrEnDTS]
	if s.Run != run || len(s.Candidates) != 1 || len(fr) != 1 || fr[0].Path != a {
		t.Fatalf("candidates = %+v, audio = %+v; want c to compress, and a's audio", s.Candidates, s.Audio)
	}

	// Once its audio tracks are removed, it leaves the audio list, and an
	// audio-only entry does not count as encoded.
	f.history.Add(HistoryEntry{Source: a, Output: a, Status: statusDone, SourceFingerprint: fp, OutputFingerprint: "new", AudioOnly: true})
	if s := f.Snapshot(); len(s.Audio[pipeline.AudioFrEnDTS]) != 0 {
		t.Errorf("after removing a's audio, audio = %+v, want none", s.Audio)
	}
	if _, audio, _ := f.Known(""); len(audio[pipeline.AudioFrEnDTS]) != 0 {
		t.Errorf("after removing a's audio, known audio = %+v, want none", audio)
	}
	if _, ok := f.history.Encoded("new"); ok {
		t.Error("an audio-only entry counts as encoded")
	}
}

func TestANewRunStartsWithWhatIsKnown(t *testing.T) {
	f := newFakeAnalyzer(t)
	run, _ := f.Play("")
	for f.Snapshot().Running {
		select {
		case f.release <- struct{}{}:
		case <-time.After(50 * time.Millisecond):
		}
	}
	if s := f.Snapshot(); s.Run != run || len(s.Candidates) != 2 {
		t.Fatalf("candidates = %+v, want a and c", s.Candidates)
	}

	// a changed, so the next run analyses it again, first; meanwhile both
	// candidates stay listed.
	a := filepath.Join(f.root, "a.mkv")
	if err := os.WriteFile(a, []byte("a longer content"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.Play("")
	s := f.wait(t, "a.mkv to be analysed", func(s AnalysisState) bool { return s.Run == run+1 && s.Current == a })
	if len(s.Candidates) != 2 || len(s.Audio[pipeline.AudioFrEnDTS]) != 1 {
		t.Errorf("while checking again, candidates = %+v, audio = %+v; want a and c, and a's audio", s.Candidates, s.Audio)
	}
	f.release <- struct{}{}
	s = f.wait(t, "the second run", func(s AnalysisState) bool { return s.Run == run+1 && !s.Running })
	if len(s.Candidates) != 2 || len(s.Audio[pipeline.AudioFrEnDTS]) != 1 {
		t.Errorf("after the second run, candidates = %+v, audio = %+v; want each video once", s.Candidates, s.Audio)
	}
}
