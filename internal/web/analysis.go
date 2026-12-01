package web

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/davidalvarezr/video-tools/internal/ffmpeg"
	"github.com/davidalvarezr/video-tools/internal/pipeline"
)

// analysisVersion changes whenever the rules or settings behind a result
// change, so that cached results made with the old ones are dropped.
const analysisVersion = 1

// Candidate is a video worth compressing, or worth removing audio tracks
// from, with the settings that do it.
type Candidate struct {
	Path string `json:"path"`
	Name string `json:"name"`
	// Size and Estimate are in bytes; Saving is Size - Estimate.
	Size     int64   `json:"size"`
	Estimate int64   `json:"estimate"`
	Saving   int64   `json:"saving"`
	Seconds  float64 `json:"seconds"`
	Width    int     `json:"width"`
	Height   int     `json:"height"`
	Codec    string  `json:"codec"`
	HDR      bool    `json:"hdr"`
	// Kind is "4K" or "1080p" for a video worth compressing.
	Kind     string  `json:"kind,omitempty"`
	Settings string  `json:"settings"`
	Request  Request `json:"request"`
	// AudioTracks says which audio tracks are kept and dropped, for a video
	// worth removing audio tracks from.
	AudioTracks string `json:"audioTracks,omitempty"`
	// Cached is set when the result comes from an earlier analysis.
	Cached bool `json:"cached"`
}

// result is what the analysis of one file found.
type result struct {
	Candidate *Candidate `json:"candidate,omitempty"`
	// Reason says why a video is not a candidate.
	Reason string `json:"reason,omitempty"`
}

type cacheEntry struct {
	Size    int64 `json:"size"`
	ModTime int64 `json:"modTime"`
	// Fingerprint finds the file in the history, even renamed.
	Fingerprint string `json:"fingerprint,omitempty"`
	// Result is nil when the file was skipped before being analysed, because
	// the history had it.
	Result *result `json:"result,omitempty"`
	// Audio is what removing audio tracks would save, by audio choice; nil
	// until checked.
	Audio map[string]result `json:"audioChoices,omitempty"`
}

type cacheFile struct {
	Version int                   `json:"version"`
	Files   map[string]cacheEntry `json:"files"`
}

// AnalysisState is what the page shows of the analysis.
type AnalysisState struct {
	// Run counts the analyses started, so a client can tell them apart.
	Run     int    `json:"run"`
	Running bool   `json:"running"`
	Paused  bool   `json:"paused"`
	Path    string `json:"path"`
	// Total is 0 while the folder is still being listed.
	Checked    int         `json:"checked"`
	Total      int         `json:"total"`
	Current    string      `json:"current"`
	Failed     int         `json:"failed"`
	Candidates []Candidate `json:"candidates"`
	// Audio are the videos worth removing audio tracks from, by audio choice.
	Audio map[string][]Candidate `json:"audio"`
}

// Analyzer looks for the videos worth compressing in a folder, one file at a
// time, and for the videos worth removing audio tracks from. It only runs
// when asked to, and remembers its results on disk. The videos in the history
// are not proposed again.
type Analyzer struct {
	ctx       context.Context
	root      string
	cachePath string
	history   *History
	notify    func()
	// analyse examines one file, and analyseAudio its audio tracks; tests
	// replace them.
	analyse      func(ctx context.Context, path string) (result, error)
	analyseAudio func(ctx context.Context, path string) (map[string]result, error)

	mu     sync.Mutex
	state  AnalysisState
	cache  cacheFile
	cancel context.CancelFunc

	pauser ffmpeg.Pauser
	resume chan struct{}
}

// NewAnalyzer analyses the videos under root, caching its results at
// cachePath and skipping the videos in history. notify is called after each
// change.
func NewAnalyzer(ctx context.Context, root, cachePath string, history *History, notify func()) *Analyzer {
	a := &Analyzer{
		ctx:       ctx,
		root:      root,
		cachePath: cachePath,
		history:   history,
		notify:    notify,
		state:     AnalysisState{Candidates: []Candidate{}, Audio: audioLists()},
		resume:    make(chan struct{}, 1),
	}
	a.analyse = a.analyseFile
	a.analyseAudio = analyseAudioFile
	a.loadCache()
	return a
}

func (a *Analyzer) loadCache() {
	a.cache = cacheFile{Version: analysisVersion, Files: map[string]cacheEntry{}}
	data, err := os.ReadFile(a.cachePath)
	if err != nil {
		return
	}
	var c cacheFile
	if json.Unmarshal(data, &c) == nil && c.Version == analysisVersion && c.Files != nil {
		a.cache = c
	}
}

// store caches entry for path and saves the cache; a failure to save only
// costs a new analysis later, so it is not reported.
func (a *Analyzer) store(path string, entry cacheEntry) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cache.Files[path] = entry
	writeJSONFile(a.cachePath, a.cache)
}

// Snapshot copies the state. Candidates queued since they were found are
// left out.
func (a *Analyzer) Snapshot() AnalysisState {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.state
	s.Candidates = slices.DeleteFunc(slices.Clone(s.Candidates), func(c Candidate) bool {
		return a.encoded(c.Path, a.cache.Files[c.Path])
	})
	s.Audio = audioLists()
	for choice, found := range a.state.Audio {
		s.Audio[choice] = slices.DeleteFunc(slices.Clone(found), func(c Candidate) bool {
			return a.history.Processed(a.cache.Files[c.Path].Fingerprint)
		})
	}
	return s
}

// audioLists are empty lists of videos worth removing audio tracks from, one
// per audio choice.
func audioLists() map[string][]Candidate {
	lists := map[string][]Candidate{}
	for _, choice := range pipeline.AudioChoices {
		lists[choice] = []Candidate{}
	}
	return lists
}

// Play starts analysing the folder at path, or resumes the paused analysis
// of it. It returns the run number. A running analysis of another folder is
// cancelled.
func (a *Analyzer) Play(path string) (int, error) {
	dir, err := resolve(a.root, path)
	if err != nil {
		return 0, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	defer a.notify()

	if a.state.Running && a.state.Path == dir {
		if a.state.Paused {
			a.state.Paused = false
			a.pauser.Resume()
			select {
			case a.resume <- struct{}{}:
			default:
			}
		}
		return a.state.Run, nil
	}
	a.stopLocked()

	ctx, cancel := context.WithCancel(a.ctx)
	a.cancel = cancel
	// The lists start with what is known, so they don't empty while the
	// folder is checked again; each video checked replaces its own entry.
	compress, audio := a.knownLocked(dir)
	a.state = AnalysisState{Run: a.state.Run + 1, Running: true, Path: dir, Candidates: compress, Audio: audio}
	go a.run(ctx, a.state.Run, dir)
	return a.state.Run, nil
}

// Pause freezes the analysis: the sample being encoded, and the next files.
func (a *Analyzer) Pause() {
	a.mu.Lock()
	if a.state.Running && !a.state.Paused {
		a.state.Paused = true
		a.pauser.Pause()
	}
	a.mu.Unlock()
	a.notify()
}

// Stop cancels the analysis. Its candidates stay listed, and the files it
// finished stay cached.
func (a *Analyzer) Stop() {
	a.mu.Lock()
	a.stopLocked()
	a.mu.Unlock()
	a.notify()
}

func (a *Analyzer) stopLocked() {
	if a.cancel != nil {
		a.cancel()
		a.cancel = nil
	}
	a.state.Running, a.state.Paused, a.state.Current = false, false, ""
	a.pauser.Resume()
}

// update changes the state of run, unless another run has replaced it or it
// was stopped.
func (a *Analyzer) update(ctx context.Context, run int, change func(*AnalysisState)) {
	a.mu.Lock()
	if ctx.Err() == nil && a.state.Run == run {
		change(&a.state)
	}
	a.mu.Unlock()
	a.notify()
}

func (a *Analyzer) run(ctx context.Context, run int, dir string) {
	defer a.update(ctx, run, func(s *AnalysisState) { s.Running, s.Paused, s.Current = false, false, "" })

	files, err := listVideos(ctx, dir)
	if err != nil {
		return
	}
	a.update(ctx, run, func(s *AnalysisState) { s.Total = len(files) })

	for _, path := range files {
		if err := a.waitWhilePaused(ctx); err != nil {
			return
		}
		a.update(ctx, run, func(s *AnalysisState) { s.Current = path })

		r, audio, err := a.cachedOrAnalyse(ctx, path)
		if ctx.Err() != nil {
			return
		}
		a.update(ctx, run, func(s *AnalysisState) {
			s.Checked++
			if err != nil {
				s.Failed++
				return
			}
			s.Candidates = withoutPath(s.Candidates, path)
			for choice := range s.Audio {
				s.Audio[choice] = withoutPath(s.Audio[choice], path)
			}
			if r.Candidate != nil {
				s.Candidates = append(s.Candidates, *r.Candidate)
				sortCandidates(s.Candidates)
			}
			for choice, r := range audio {
				if r.Candidate != nil {
					s.Audio[choice] = append(s.Audio[choice], *r.Candidate)
					sortCandidates(s.Audio[choice])
				}
			}
		})
	}
}

// withoutPath removes the candidate for path from found.
func withoutPath(found []Candidate, path string) []Candidate {
	return slices.DeleteFunc(found, func(c Candidate) bool { return c.Path == path })
}

// sortCandidates puts the biggest savings first.
func sortCandidates(c []Candidate) {
	slices.SortStableFunc(c, func(x, y Candidate) int {
		return cmp.Or(cmp.Compare(y.Saving, x.Saving), cmp.Compare(x.Path, y.Path))
	})
}

func (a *Analyzer) waitWhilePaused(ctx context.Context) error {
	for {
		a.mu.Lock()
		paused := a.state.Paused
		a.mu.Unlock()
		if !paused {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-a.resume:
		}
	}
}

// cachedOrAnalyse returns the cached results of path when the file has not
// changed since, and otherwise analyses it and caches the results: whether
// it is worth compressing, and worth removing audio tracks from with each
// audio choice. A video in
// the history is not analysed for compressing. Errors are not cached: on a
// NAS, they are often temporary.
func (a *Analyzer) cachedOrAnalyse(ctx context.Context, path string) (compress result, audio map[string]result, err error) {
	info, err := os.Stat(path)
	if err != nil {
		return result{}, nil, err
	}
	a.mu.Lock()
	entry, ok := a.cache.Files[path]
	a.mu.Unlock()
	if !ok || entry.Size != info.Size() || entry.ModTime != info.ModTime().UnixNano() {
		entry = cacheEntry{Size: info.Size(), ModTime: info.ModTime().UnixNano()}
	}
	if entry.Fingerprint == "" {
		if entry.Fingerprint, err = Fingerprint(path); err != nil {
			return result{}, nil, err
		}
		a.store(path, entry)
	}

	if len(entry.Audio) != len(pipeline.AudioChoices) {
		if entry.Audio, err = a.analyseAudio(ctx, path); err != nil {
			return result{}, nil, err
		}
		a.store(path, entry)
	}
	audio = map[string]result{}
	processed := a.history.Processed(entry.Fingerprint)
	for choice, r := range entry.Audio {
		if !processed {
			audio[choice] = cached(r)
		}
	}

	if e, encoded := a.history.Encoded(entry.Fingerprint); encoded {
		return result{Reason: alreadyEncoded(e)}, audio, nil
	}
	if entry.Result != nil {
		return cached(*entry.Result), audio, nil
	}
	// Stop may have come while the file was fingerprinted.
	if err := ctx.Err(); err != nil {
		return result{}, nil, err
	}
	r, err := a.analyse(ctx, path)
	if err != nil {
		return result{}, nil, err
	}
	entry.Result = &r
	a.store(path, entry)
	return r, audio, nil
}

// cached marks the candidate of r, if any, as remembered.
func cached(r result) result {
	if r.Candidate != nil {
		c := *r.Candidate
		c.Cached = true
		r.Candidate = &c
	}
	return r
}

// alreadyEncoded says why a video in the history is not proposed.
func alreadyEncoded(e HistoryEntry) string {
	what := "into " + e.Output
	if e.Status == statusKept {
		what = "but the original was kept, the result was not smaller"
	}
	return fmt.Sprintf("already encoded on %s (%s), %s; forget it in the history to propose it again",
		e.Date.Format("2 Jan 2006"), e.Settings, what)
}

// analyseFile probes path and, when it is a 4K video or a 1080p one in an
// older codec, estimates its size with the suggested settings.
func (a *Analyzer) analyseFile(ctx context.Context, path string) (result, error) {
	info, err := ffmpeg.Probe(ctx, path)
	if err != nil {
		return result{}, err
	}
	opts, kind, ok, reason := pipeline.Suggest(info)
	if !ok {
		return result{Reason: reason}, nil
	}

	est, err := pipeline.EstimateSize(ctx, path, opts, &a.pauser)
	if errors.Is(err, pipeline.ErrOutputExists) {
		return result{Reason: "already compressed: " + err.Error()}, nil
	}
	if err != nil {
		return result{}, err
	}
	if est.Output >= est.Source {
		return result{Reason: fmt.Sprintf("would not be smaller: about %s, the video is %s",
			megabytes(est.Output), megabytes(est.Source))}, nil
	}

	return result{Candidate: &Candidate{
		Path:     path,
		Name:     filepath.Base(path),
		Size:     est.Source,
		Estimate: est.Output,
		Saving:   est.Source - est.Output,
		Seconds:  info.Duration.Seconds(),
		Width:    info.Width,
		Height:   info.Height,
		Codec:    info.Codec,
		HDR:      info.HDR(),
		Kind:     kind,
		Settings: describe(opts, false),
		Request:  Request{Height: opts.Height, MaxWidth: opts.MaxWidth, Compress: opts.Compress, CQ: opts.CQ},
	}}, nil
}

// analyseAudioFile proposes, for each audio choice, to remove the audio
// tracks of path that the choice drops, copying the video.
func analyseAudioFile(ctx context.Context, path string) (map[string]result, error) {
	probe, err := ffmpeg.Probe(ctx, path)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	found := map[string]result{}
	for _, choice := range pipeline.AudioChoices {
		if found[choice], err = audioResult(path, probe, info.Size(), choice); err != nil {
			return nil, err
		}
	}
	return found, nil
}

// audioResult is what removing the audio tracks that choice drops from the
// video at path, probed as probe, would save.
func audioResult(path string, probe ffmpeg.Info, size int64, choice string) (result, error) {
	opts := pipeline.Options{Audio: choice}
	job, err := pipeline.AudioJob(path, probe, opts)
	switch {
	case errors.Is(err, pipeline.ErrNoAudioToRemove):
		return result{Reason: pipeline.ErrNoAudioToRemove.Error()}, nil
	case errors.Is(err, pipeline.ErrOutputExists):
		return result{Reason: "audio already removed: " + err.Error()}, nil
	case err != nil:
		return result{}, err
	}
	saving := job.AudioSaving()
	return result{Candidate: &Candidate{
		Path:        path,
		Name:        filepath.Base(path),
		Size:        size,
		Estimate:    size - saving,
		Saving:      saving,
		Seconds:     job.Source.Duration.Seconds(),
		Width:       job.Source.Width,
		Height:      job.Source.Height,
		Codec:       job.Source.Codec,
		HDR:         job.Source.HDR(),
		Settings:    describe(opts, false),
		Request:     Request{Audio: opts.Audio},
		AudioTracks: job.AudioSummary(),
	}}, nil
}

// listVideos finds the videos under dir, in path order, skipping hidden
// entries and NAS system folders. Symlinks are not followed.
func listVideos(ctx context.Context, dir string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if path == dir {
			return err
		}
		if err != nil || skipped(d.Name()) {
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() && isVideo(d.Name()) {
			files = append(files, path)
		}
		return nil
	})
	return files, err
}

// encoded reports whether the video cached as entry at path is in the
// history. An entry cached before fingerprints existed is found by its path
// and size instead.
func (a *Analyzer) encoded(path string, entry cacheEntry) bool {
	if _, ok := a.history.Encoded(entry.Fingerprint); ok {
		return true
	}
	return a.history.EncodedFile(path, entry.Size)
}

// Known returns the cached candidates under the folder at path, without
// analysing anything: the videos worth compressing, and the ones worth
// removing audio tracks from.
func (a *Analyzer) Known(path string) (compress []Candidate, audio map[string][]Candidate, err error) {
	dir, err := resolve(a.root, path)
	if err != nil {
		return nil, nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	compress, audio = a.knownLocked(dir)
	return compress, audio, nil
}

// knownLocked is Known for the folder dir, with a.mu held.
func (a *Analyzer) knownLocked(dir string) (compress []Candidate, audio map[string][]Candidate) {
	compress, audio = []Candidate{}, audioLists()
	for p, entry := range a.cache.Files {
		if !inside(dir, p) {
			continue
		}
		if entry.Result != nil && entry.Result.Candidate != nil && !a.encoded(p, entry) {
			compress = append(compress, *cached(*entry.Result).Candidate)
		}
		if a.history.Processed(entry.Fingerprint) {
			continue
		}
		for choice, r := range entry.Audio {
			if r.Candidate != nil {
				audio[choice] = append(audio[choice], *cached(r).Candidate)
			}
		}
	}
	sortCandidates(compress)
	for _, found := range audio {
		sortCandidates(found)
	}
	return compress, audio
}

// File returns what the analysis found about the video at path.
func (a *Analyzer) File(path string) (result, bool) {
	full, err := resolve(a.root, path)
	if err != nil {
		return result{}, false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	entry, ok := a.cache.Files[full]
	if !ok {
		return result{}, false
	}
	if e, encoded := a.history.Encoded(entry.Fingerprint); encoded {
		return result{Reason: alreadyEncoded(e)}, true
	}
	if entry.Result == nil {
		return result{}, false
	}
	return *entry.Result, true
}
