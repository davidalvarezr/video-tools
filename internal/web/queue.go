package web

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/davidalvarezr/video-tools/internal/ffmpeg"
	"github.com/davidalvarezr/video-tools/internal/pipeline"
)

// Request asks for the same encode of several videos.
type Request struct {
	Paths    []string `json:"paths"`
	Height   int      `json:"height"`
	MaxWidth int      `json:"maxWidth"`
	Compress string   `json:"compress"`
	CQ       int      `json:"cq"`
	Suffix   string   `json:"suffix"`
	// Audio is pipeline.Options.Audio: "" keeps every audio track.
	Audio string `json:"audio"`
	// Replace moves the result over the source when it is smaller.
	Replace bool `json:"replace"`
}

// Item statuses. An item is queued, then running, then finishes as done,
// kept (replacing was refused because the result was not smaller), failed,
// or stopped by the user.
const (
	statusQueued  = "queued"
	statusRunning = "running"
	statusDone    = "done"
	statusKept    = "kept"
	statusFailed  = "failed"
	statusStopped = "stopped"
)

// Item is one video in the queue.
type Item struct {
	ID       int    `json:"id"`
	Path     string `json:"path"`
	Settings string `json:"settings"`
	Status   string `json:"status"`
	Percent  int    `json:"percent"`
	Message  string `json:"message"`
	Output   string `json:"output"`
	// Replace says the original is deleted when the new file is smaller.
	Replace bool `json:"replace"`

	opts pipeline.Options
}

// Queue runs its items one after the other: they all share the one GPU, and
// ffmpeg already uses every CPU core.
type Queue struct {
	ctx     context.Context
	root    string
	history *History

	mu        sync.Mutex
	items     []*Item
	lastID    int
	listeners map[chan struct{}]struct{}
	// paused holds the queue: no item starts, and the running one is frozen.
	paused bool
	// cancel stops the running item; nil when none runs.
	cancel context.CancelFunc

	pauser ffmpeg.Pauser
	wake   chan struct{}
}

// NewQueue starts a queue for the videos under root, recording the encoded
// ones in history; it stops when ctx is done.
func NewQueue(ctx context.Context, root string, history *History) *Queue {
	q := &Queue{
		ctx:       ctx,
		root:      root,
		history:   history,
		listeners: map[chan struct{}]struct{}{},
		wake:      make(chan struct{}, 1),
	}
	go q.work()
	return q
}

// Add queues the videos of r and returns the new items. A path that can't be
// encoded is added as failed, so the page shows why.
func (q *Queue) Add(r Request) []Item {
	opts := pipeline.Options{Height: r.Height, MaxWidth: r.MaxWidth, Compress: r.Compress, CQ: r.CQ, Suffix: r.Suffix, Audio: r.Audio}
	if r.Replace {
		// The result takes the source's name, so a suffix would be lost anyway.
		opts.Suffix = ""
	}
	settings := describe(opts, r.Replace)

	q.mu.Lock()
	added := make([]Item, 0, len(r.Paths))
	for _, path := range r.Paths {
		q.lastID++
		it := &Item{ID: q.lastID, Path: path, Settings: settings, Status: statusQueued, opts: opts, Replace: r.Replace}
		if full, err := resolveVideo(q.root, path); err != nil {
			it.Status, it.Message = statusFailed, err.Error()
		} else {
			it.Path = full
		}
		q.items = append(q.items, it)
		added = append(added, *it)
	}
	q.mu.Unlock()

	q.changed()
	q.wakeUp()
	return added
}

func (q *Queue) wakeUp() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

// Pause freezes the running item where it is, and holds the queued ones.
func (q *Queue) Pause() {
	q.mu.Lock()
	q.paused = true
	q.pauser.Pause()
	q.mu.Unlock()
	q.changed()
}

// Play resumes the running item and the queue.
func (q *Queue) Play() {
	q.mu.Lock()
	q.paused = false
	q.pauser.Resume()
	q.mu.Unlock()
	q.changed()
	q.wakeUp()
}

// Stop cancels the running item and every queued one. The queue is then idle
// and not paused: videos added later start normally.
func (q *Queue) Stop() {
	q.mu.Lock()
	for _, it := range q.items {
		if it.Status == statusQueued {
			it.Status, it.Message = statusStopped, "stopped before it started"
		}
	}
	if q.cancel != nil {
		q.cancel()
	}
	q.paused = false
	// The killed process needs no resuming; this only clears the pause.
	q.pauser.Resume()
	q.mu.Unlock()
	q.changed()
}

// Paused reports whether the queue is paused.
func (q *Queue) Paused() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.paused
}

// resolveVideo checks that path is a file under root.
func resolveVideo(root, path string) (string, error) {
	full, err := resolve(root, path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(full)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a file", full)
	}
	return full, nil
}

// audioLabels name the audio choices in the queue list.
var audioLabels = map[string]string{
	pipeline.AudioFrEnDTS: "FR/EN DTS audio",
	pipeline.AudioMain:    "FR/EN/JA DTS audio",
}

// describe sums up the options for the queue list, e.g. "720p · H.265 GPU cq 26".
func describe(opts pipeline.Options, replace bool) string {
	var parts []string
	switch {
	case opts.MaxWidth != 0:
		parts = append(parts, fmt.Sprintf("fit %d×%d", opts.MaxWidth, opts.Height))
	case opts.Height != 0:
		parts = append(parts, fmt.Sprintf("%dp", opts.Height))
	}
	if opts.Height == 0 && opts.Compress == "" {
		parts = append(parts, "video copied")
	}
	if opts.Compress == "gpu" {
		gpu := "H.265 GPU"
		if opts.CQ != 0 {
			gpu += fmt.Sprintf(" cq %d", opts.CQ)
		}
		parts = append(parts, gpu)
	}
	if label, ok := audioLabels[opts.Audio]; ok {
		parts = append(parts, label)
	}
	if opts.Suffix != "" {
		parts = append(parts, "suffix "+opts.Suffix)
	}
	if replace {
		parts = append(parts, "replace if smaller")
	}
	return strings.Join(parts, " · ")
}

// Snapshot copies the items, oldest first.
func (q *Queue) Snapshot() []Item {
	q.mu.Lock()
	defer q.mu.Unlock()
	items := make([]Item, len(q.items))
	for i, it := range q.items {
		items[i] = *it
	}
	return items
}

// Subscribe returns a channel that receives a value after each change, until
// cancel is called. Changes that happen while a value is pending are merged.
func (q *Queue) Subscribe() (changes <-chan struct{}, cancel func()) {
	ch := make(chan struct{}, 1)
	q.mu.Lock()
	q.listeners[ch] = struct{}{}
	q.mu.Unlock()
	return ch, func() {
		q.mu.Lock()
		delete(q.listeners, ch)
		q.mu.Unlock()
	}
}

func (q *Queue) changed() {
	q.mu.Lock()
	defer q.mu.Unlock()
	for ch := range q.listeners {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// update changes an item under the lock and tells the listeners.
func (q *Queue) update(it *Item, change func(*Item)) {
	q.mu.Lock()
	change(it)
	q.mu.Unlock()
	q.changed()
}

func (q *Queue) work() {
	for {
		select {
		case <-q.ctx.Done():
			return
		case <-q.wake:
		}
		for it, ctx := q.next(); it != nil; it, ctx = q.next() {
			q.run(ctx, it)
		}
	}
}

// next marks the oldest queued item as running and returns it, with the
// context that Stop cancels. It returns nil while the queue is paused.
func (q *Queue) next() (*Item, context.Context) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.paused {
		return nil, nil
	}
	for _, it := range q.items {
		if it.Status == statusQueued {
			it.Status = statusRunning
			// Set under the same lock as the status, so a Stop can't miss it.
			ctx, cancel := context.WithCancel(q.ctx)
			q.cancel = cancel
			return it, ctx
		}
	}
	return nil, nil
}

func (q *Queue) run(ctx context.Context, it *Item) {
	defer func() {
		q.mu.Lock()
		q.cancel()
		q.cancel = nil
		q.mu.Unlock()
	}()
	q.changed()
	fail := func(err error) {
		q.update(it, func(it *Item) {
			if ctx.Err() != nil {
				it.Status, it.Message = statusStopped, "stopped; the partial file was deleted"
			} else {
				it.Status, it.Message = statusFailed, err.Error()
			}
		})
	}

	job, err := pipeline.Prepare(ctx, it.Path, it.opts)
	if err != nil {
		fail(err)
		return
	}
	// Taken now: replacing the source changes it.
	fingerprint, err := Fingerprint(it.Path)
	if err != nil {
		fail(err)
		return
	}
	job.Pauser = &q.pauser
	q.update(it, func(it *Item) { it.Output = job.Output })

	err = job.Run(ctx, func(pct int) {
		q.update(it, func(it *Item) { it.Percent = pct })
	})
	if err != nil {
		// ffmpeg leaves a partial file; the output did not exist before.
		os.Remove(job.Output)
		fail(err)
		return
	}

	src, out, err := job.Growth()
	if err != nil {
		fail(err)
		return
	}
	status, output, message := statusDone, job.Output, ""
	if !it.Replace {
		if job.Compresses() && out > src {
			message = fmt.Sprintf("bigger than the source (%s vs %s); try a higher cq, e.g. %d",
				megabytes(out), megabytes(src), job.SmallerCQ())
		}
	} else {
		replaced, err := job.ReplaceSource()
		if err != nil {
			fail(err)
			return
		}
		if replaced {
			output = job.ReplacedPath()
			message = fmt.Sprintf("replaced the original (%s -> %s)", megabytes(src), megabytes(out))
		} else {
			status, output = statusKept, ""
			message = fmt.Sprintf("kept the original: the new file (%s) was not smaller than the original (%s)",
				megabytes(out), megabytes(src))
		}
	}

	if job.NewContainer != "" {
		message = strings.TrimSuffix(job.NewContainer+"; "+message, "; ")
	}
	if job.NotResized != "" {
		message = strings.TrimSuffix(job.NotResized+"; "+message, "; ")
	}

	entry := HistoryEntry{
		Source: it.Path, Output: output, Status: status, Settings: it.Settings, Message: message,
		SourceSize: src, OutputSize: out, SourceFingerprint: fingerprint, AudioOnly: job.CopiesVideo(),
	}
	// Recorded before the item finishes, so the page sees both at once.
	if err := q.remember(entry); err != nil {
		if message != "" {
			message += "; "
		}
		message += "not saved in the history: " + err.Error()
	}
	q.update(it, func(it *Item) { it.Status, it.Output, it.Message = status, output, message })
}

// remember adds a finished encode to the history.
func (q *Queue) remember(e HistoryEntry) error {
	if e.Output != "" {
		fp, err := Fingerprint(e.Output)
		if err != nil {
			return err
		}
		e.OutputFingerprint = fp
	}
	return q.history.Add(e)
}

func megabytes(n int64) string {
	return fmt.Sprintf("%.1f MB", float64(n)/1e6)
}
