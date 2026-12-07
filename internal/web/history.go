package web

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// fingerprintChunk is how much of a file Fingerprint reads at each of its
// three places.
const fingerprintChunk = 1 << 20

// Fingerprint identifies a file by its content, whatever its name or folder:
// the SHA-256 of its size and of 1 MiB at its start, middle and end. It reads
// at most 3 MiB, which matters for big videos on a NAS; two different videos
// of the same size don't share those 3 MiB.
func Fingerprint(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}

	h := sha256.New()
	binary.Write(h, binary.BigEndian, info.Size())
	if info.Size() <= 3*fingerprintChunk {
		if _, err := io.Copy(h, f); err != nil {
			return "", err
		}
	} else {
		for _, at := range []int64{0, info.Size()/2 - fingerprintChunk/2, info.Size() - fingerprintChunk} {
			if _, err := io.Copy(h, io.NewSectionReader(f, at, fingerprintChunk)); err != nil {
				return "", err
			}
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// HistoryEntry is a video the queue encoded: done, or kept when replacing
// was refused because the result was not smaller.
type HistoryEntry struct {
	ID       int       `json:"id"`
	Date     time.Time `json:"date"`
	Source   string    `json:"source"`
	Output   string    `json:"output,omitempty"`
	Status   string    `json:"status"`
	Settings string    `json:"settings"`
	Message  string    `json:"message,omitempty"`
	// The sizes in bytes; OutputSize is the result's, even when it was not kept.
	SourceSize int64 `json:"sourceSize"`
	OutputSize int64 `json:"outputSize"`
	// The fingerprints recognise the files after a rename. An output that
	// replaced its source has the source's name (with its own extension, see
	// pipeline.Job.ReplacedPath) but not its fingerprint.
	SourceFingerprint string `json:"sourceFingerprint"`
	OutputFingerprint string `json:"outputFingerprint,omitempty"`
	// AudioOnly is set when only audio tracks were removed: the video is
	// still worth compressing.
	AudioOnly bool `json:"audioOnly,omitempty"`
}

type historyFile struct {
	LastID  int            `json:"lastID"`
	Entries []HistoryEntry `json:"entries"`
}

// History remembers the encoded videos on disk.
type History struct {
	path string

	mu   sync.Mutex
	file historyFile
}

// OpenHistory reads the history at path; a missing or unreadable file starts
// an empty one.
func OpenHistory(path string) *History {
	h := &History{path: path}
	if data, err := os.ReadFile(path); err == nil {
		json.Unmarshal(data, &h.file)
	}
	return h
}

// Add records e, numbering and dating it.
func (h *History) Add(e HistoryEntry) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.file.LastID++
	e.ID = h.file.LastID
	if e.Date.IsZero() {
		e.Date = time.Now()
	}
	h.file.Entries = append(h.file.Entries, e)
	return writeJSONFile(h.path, h.file)
}

// Entries returns the history, newest first.
func (h *History) Entries() []HistoryEntry {
	h.mu.Lock()
	defer h.mu.Unlock()
	entries := slices.Clone(h.file.Entries)
	slices.Reverse(entries)
	if entries == nil {
		entries = []HistoryEntry{}
	}
	return entries
}

// Forget removes the entry with id, and reports whether there was one.
func (h *History) Forget(id int) (bool, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	i := slices.IndexFunc(h.file.Entries, func(e HistoryEntry) bool { return e.ID == id })
	if i < 0 {
		return false, nil
	}
	h.file.Entries = slices.Delete(h.file.Entries, i, i+1)
	return true, writeJSONFile(h.path, h.file)
}

// Encoded returns the latest entry whose video was encoded, and whose source
// or output has the fingerprint fp. Entries that only removed audio tracks
// don't count.
func (h *History) Encoded(fp string) (HistoryEntry, bool) {
	if fp == "" {
		return HistoryEntry{}, false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, e := range slices.Backward(h.file.Entries) {
		if !e.AudioOnly && (e.SourceFingerprint == fp || e.OutputFingerprint == fp) {
			return e, true
		}
	}
	return HistoryEntry{}, false
}

// Processed reports whether the file with the fingerprint fp is the source of
// an entry, whatever was done to it: it already went through the queue.
func (h *History) Processed(fp string) bool {
	if fp == "" {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.ContainsFunc(h.file.Entries, func(e HistoryEntry) bool { return e.SourceFingerprint == fp })
}

// EncodedFile reports whether the file at path, of size bytes, is the source
// of an entry: it finds a video known only by its path and size.
func (h *History) EncodedFile(path string, size int64) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.ContainsFunc(h.file.Entries, func(e HistoryEntry) bool {
		return !e.AudioOnly && e.Source == path && e.SourceSize == size
	})
}

// writeJSONFile writes v to path atomically, creating its folder.
func writeJSONFile(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
