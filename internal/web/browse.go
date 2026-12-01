package web

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// errOutside is returned for paths that leave the served folder.
var errOutside = errors.New("outside the served folder")

// systemFolders are created by NAS software (Synology here) and never hold
// the user's videos.
var systemFolders = []string{"@eaDir", "#recycle", "#snapshot"}

// videoExtensions are the files the browser lists.
var videoExtensions = []string{".mp4", ".mkv", ".mov", ".avi", ".m4v", ".webm"}

// Listing is the content of one folder, with full paths.
type Listing struct {
	Path string `json:"path"`
	// Parent is empty at the root of the served folder.
	Parent string  `json:"parent"`
	Dirs   []Entry `json:"dirs"`
	Videos []Entry `json:"videos"`
	// Truncated is set when a search found more than it returns.
	Truncated bool `json:"truncated,omitempty"`
}

// Entry is a folder or a video in a Listing.
type Entry struct {
	Name string `json:"name"`
	Path string `json:"path"`
	// Size is in bytes, for videos only.
	Size int64 `json:"size,omitempty"`
}

// rootDir makes dir absolute and resolves its symlinks, so that the paths
// resolved under it can be compared with it.
func rootDir(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}

// resolve turns a path from the page into an absolute path under root,
// following symlinks. Relative paths are relative to root; an empty path is
// root itself.
func resolve(root, path string) (string, error) {
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}
	path = filepath.Clean(path)
	// Checked before and after following symlinks: before, so that a missing
	// path outside root is reported as outside rather than as missing.
	if !inside(root, path) {
		return "", fmt.Errorf("%s is %w", path, errOutside)
	}
	real, err := filepath.EvalSymlinks(path)
	if errors.Is(err, fs.ErrNotExist) {
		// Say outside rather than missing when a parent links out of root.
		if parent, err := existingParent(path); err == nil && !inside(root, parent) {
			return "", fmt.Errorf("%s is %w", path, errOutside)
		}
		return "", fmt.Errorf("%s does not exist", path)
	}
	if err != nil {
		return "", err
	}
	if !inside(root, real) {
		return "", fmt.Errorf("%s is %w", path, errOutside)
	}
	return real, nil
}

// existingParent resolves the symlinks of the closest folder above path that
// exists.
func existingParent(path string) (string, error) {
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		real, err := filepath.EvalSymlinks(dir)
		if !errors.Is(err, fs.ErrNotExist) || dir == filepath.Dir(dir) {
			return real, err
		}
	}
}

func inside(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// List reads the folders and videos of the folder at path, skipping hidden
// entries and NAS system folders.
func List(root, path string) (Listing, error) {
	dir, err := resolve(root, path)
	if err != nil {
		return Listing{}, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return Listing{}, err
	}

	listing := Listing{Path: dir, Dirs: []Entry{}, Videos: []Entry{}}
	if dir != root {
		listing.Parent = filepath.Dir(dir)
	}
	for _, e := range entries {
		if skipped(e.Name()) {
			continue
		}
		full := filepath.Join(dir, e.Name())
		// Stat follows symlinks, so a link to a folder is listed as one.
		info, err := os.Stat(full)
		if err != nil {
			continue
		}
		switch {
		case info.IsDir():
			listing.Dirs = append(listing.Dirs, Entry{Name: e.Name(), Path: full})
		case isVideo(e.Name()):
			listing.Videos = append(listing.Videos, Entry{Name: e.Name(), Path: full, Size: info.Size()})
		}
	}
	return listing, nil
}

func isVideo(name string) bool {
	return slices.Contains(videoExtensions, strings.ToLower(filepath.Ext(name)))
}

// skipped reports the hidden entries and NAS system folders, which are never
// listed.
func skipped(name string) bool {
	return strings.HasPrefix(name, ".") || slices.Contains(systemFolders, name)
}

// Search finds the folders and videos under the folder at path whose name
// contains every word of query, ignoring case and accents. It returns at most
// limit entries, in path order. Symlinks are not followed.
func Search(ctx context.Context, root, path, query string, limit int) (Listing, error) {
	words := strings.Fields(fold(query))
	if len(words) == 0 {
		return Listing{}, errors.New("the search is empty")
	}
	dir, err := resolve(root, path)
	if err != nil {
		return Listing{}, err
	}

	found := Listing{Path: dir, Dirs: []Entry{}, Videos: []Entry{}}
	err = filepath.WalkDir(dir, func(full string, d fs.DirEntry, err error) error {
		if ctxErr := ctx.Err(); ctxErr != nil {
			// The page sent a newer search.
			return ctxErr
		}
		if full == dir {
			return err
		}
		if err != nil || skipped(d.Name()) {
			// Unreadable or hidden: leave it out, keep searching.
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !matches(fold(d.Name()), words) {
			return nil
		}
		if len(found.Dirs)+len(found.Videos) == limit {
			found.Truncated = true
			return fs.SkipAll
		}
		switch {
		case d.IsDir():
			found.Dirs = append(found.Dirs, Entry{Name: d.Name(), Path: full})
		case d.Type().IsRegular() && isVideo(d.Name()):
			info, err := d.Info()
			if err != nil {
				return nil
			}
			found.Videos = append(found.Videos, Entry{Name: d.Name(), Path: full, Size: info.Size()})
		}
		return nil
	})
	return found, err
}

func matches(name string, words []string) bool {
	for _, w := range words {
		if !strings.Contains(name, w) {
			return false
		}
	}
	return true
}

// fold lowercases s and strips its accents: "Château" -> "chateau".
func fold(s string) string {
	stripped, _, err := transform.String(transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC), s)
	if err != nil {
		stripped = s
	}
	return strings.ToLower(stripped)
}
