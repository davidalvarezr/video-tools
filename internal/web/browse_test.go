package web

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// tree makes a served folder with a video, a subfolder, a hidden file, a
// Synology system folder, and a
// symlink that points outside it.
func tree(t *testing.T) (root, outside string) {
	t.Helper()
	base := t.TempDir()
	root, outside = filepath.Join(base, "videos"), filepath.Join(base, "secret")
	for _, dir := range []string{filepath.Join(root, "Trip"), filepath.Join(root, "@eaDir"), outside} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"clip.MP4", "notes.txt", ".hidden.mp4", "Trip/beach.mkv"} {
		if err := os.WriteFile(filepath.Join(root, f), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}
	root, err := rootDir(root)
	if err != nil {
		t.Fatal(err)
	}
	return root, outside
}

func TestResolveRefusesPathsOutsideTheRoot(t *testing.T) {
	root, outside := tree(t)
	for _, path := range []string{"..", "../secret", "Trip/../../secret", "/etc", outside, "escape", "escape/x.mp4"} {
		if _, err := resolve(root, path); !errors.Is(err, errOutside) {
			t.Errorf("resolve(%q) = %v, want an outside error", path, err)
		}
	}
}

func TestResolveAcceptsPathsUnderTheRoot(t *testing.T) {
	root, _ := tree(t)
	tests := map[string]string{
		"":                                      root,
		"Trip":                                  filepath.Join(root, "Trip"),
		filepath.Join(root, "Trip/../clip.MP4"): filepath.Join(root, "clip.MP4"),
	}
	for path, want := range tests {
		got, err := resolve(root, path)
		if err != nil || got != want {
			t.Errorf("resolve(%q) = %q, %v, want %q", path, got, err, want)
		}
	}
}

func TestList(t *testing.T) {
	root, _ := tree(t)
	listing, err := List(root, "")
	if err != nil {
		t.Fatal(err)
	}
	if listing.Path != root || listing.Parent != "" {
		t.Errorf("root listing at %q with parent %q", listing.Path, listing.Parent)
	}
	// The symlink is listed; opening it is refused by resolve.
	if got := names(listing.Dirs); got != "Trip escape" {
		t.Errorf("dirs = %q, want %q", got, "Trip escape")
	}
	if got := names(listing.Videos); got != "clip.MP4" {
		t.Errorf("videos = %q, want only clip.MP4", got)
	}

	sub, err := List(root, "Trip")
	if err != nil {
		t.Fatal(err)
	}
	if sub.Parent != root || names(sub.Videos) != "beach.mkv" {
		t.Errorf("Trip listing = %+v", sub)
	}
}

func names(entries []Entry) string {
	var s string
	for i, e := range entries {
		if i > 0 {
			s += " "
		}
		s += e.Name
	}
	return s
}

func TestSearch(t *testing.T) {
	root, _ := tree(t)
	for _, f := range []string{"Movies/Le Château de verre (2021)/film.mkv", "Movies/@eaDir/Chateau.mp4", "Movies/.cache/chateau.mp4"} {
		path := filepath.Join(root, f)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	tests := []struct {
		query, dirs, videos string
	}{
		{"CHATEAU", "Le Château de verre (2021)", ""}, // case and accents; hidden and system folders skipped
		{"château 2021", "Le Château de verre (2021)", ""},
		{"2021 film", "", ""}, // every word must be in the same name
		{"film", "", "film.mkv"},
		{"beach", "", "beach.mkv"},
		{"notes", "", ""}, // not a video
	}
	for _, tt := range tests {
		found, err := Search(context.Background(), root, "", tt.query, 10)
		if err != nil {
			t.Fatalf("Search(%q): %v", tt.query, err)
		}
		if names(found.Dirs) != tt.dirs || names(found.Videos) != tt.videos {
			t.Errorf("Search(%q) = dirs %q, videos %q; want %q, %q",
				tt.query, names(found.Dirs), names(found.Videos), tt.dirs, tt.videos)
		}
	}

	if found, _ := Search(context.Background(), root, "", "i", 2); !found.Truncated || len(found.Dirs)+len(found.Videos) != 2 {
		t.Errorf("Search with a limit of 2 = %+v, want 2 entries and truncated", found)
	}
	if _, err := Search(context.Background(), root, "..", "x", 10); !errors.Is(err, errOutside) {
		t.Errorf("Search outside the root = %v, want an outside error", err)
	}
	if _, err := Search(context.Background(), root, "", "  ", 10); err == nil {
		t.Error("an empty search succeeded")
	}
}
