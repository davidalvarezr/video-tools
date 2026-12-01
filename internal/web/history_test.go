package web

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestFingerprintFollowsTheContent(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	fingerprint := func(path string) string {
		t.Helper()
		fp, err := Fingerprint(path)
		if err != nil {
			t.Fatal(err)
		}
		return fp
	}
	// Bigger than three chunks, so only parts of it are read.
	big := bytes.Repeat([]byte("0123456789abcdef"), 5*fingerprintChunk/16)
	original := fingerprint(write("film.mkv", big))

	if got := fingerprint(write("renamed.mkv", big)); got != original {
		t.Error("the same content under another name has another fingerprint")
	}
	for name, change := range map[string]func([]byte){
		"start":  func(b []byte) { b[10] ^= 1 },
		"middle": func(b []byte) { b[len(b)/2] ^= 1 },
		"end":    func(b []byte) { b[len(b)-10] ^= 1 },
	} {
		changed := bytes.Clone(big)
		change(changed)
		if fingerprint(write(name+".mkv", changed)) == original {
			t.Errorf("a change at the %s was missed", name)
		}
	}
	if fingerprint(write("longer.mkv", append(bytes.Clone(big), 'x'))) == original {
		t.Error("a change of size was missed")
	}
	if fingerprint(write("small-a.mkv", []byte("a"))) == fingerprint(write("small-b.mkv", []byte("b"))) {
		t.Error("two small files share a fingerprint")
	}
}

func TestHistoryIsKeptOnDisk(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vidtool", "history.json")
	h := OpenHistory(path)
	h.Add(HistoryEntry{Source: "/v/a.mkv", Status: statusDone, SourceFingerprint: "fa", OutputFingerprint: "oa"})
	h.Add(HistoryEntry{Source: "/v/b.mkv", Status: statusKept, SourceFingerprint: "fb"})

	h = OpenHistory(path)
	entries := h.Entries()
	if len(entries) != 2 || entries[0].Source != "/v/b.mkv" || entries[0].Date.IsZero() {
		t.Fatalf("reopened history = %+v, want b then a, dated", entries)
	}
	for _, fp := range []string{"fa", "oa", "fb"} {
		if _, ok := h.Encoded(fp); !ok {
			t.Errorf("fingerprint %s not found", fp)
		}
	}
	if _, ok := h.Encoded(""); ok {
		t.Error("an empty fingerprint matched")
	}

	if found, err := h.Forget(entries[0].ID); !found || err != nil {
		t.Fatalf("Forget = %v, %v", found, err)
	}
	if _, ok := OpenHistory(path).Encoded("fb"); ok {
		t.Error("a forgotten video is still in the history")
	}
	if found, _ := h.Forget(999); found {
		t.Error("forgot an entry that does not exist")
	}
	// A new entry does not reuse the number of a forgotten one.
	h.Add(HistoryEntry{Source: "/v/c.mkv"})
	if e := h.Entries()[0]; e.ID != 3 {
		t.Errorf("new entry has id %d, want 3", e.ID)
	}
}
