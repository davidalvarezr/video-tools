package pipeline

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/davidalvarezr/video-tools/internal/ffmpeg"
)

// writableSubtitles are, for each extension whose container is picky about
// subtitles, the subtitle codecs ffmpeg can copy into it. Other containers,
// such as Matroska, take any subtitle.
var writableSubtitles = map[string]map[string]bool{
	".mp4": {"mov_text": true, "dvd_subtitle": true},
	".m4v": {"mov_text": true},
	".mov": {"mov_text": true},
}

// outputExt is the extension of the output: the input's, unless the input
// holds subtitles that ffmpeg cannot write in that container. Some MP4 files
// carry Blu-ray (PGS) subtitles, which ffmpeg reads but refuses to write in
// MP4; the output is then a Matroska file, which keeps every track, and why
// says so.
func outputExt(input string, subtitles []ffmpeg.Subtitle) (ext, why string) {
	ext = filepath.Ext(input)
	writable, picky := writableSubtitles[strings.ToLower(ext)]
	if !picky {
		return ext, ""
	}
	var refused []string
	for _, s := range subtitles {
		if !writable[s.Codec] {
			refused = append(refused, s.Codec)
		}
	}
	if len(refused) == 0 {
		return ext, ""
	}
	return ".mkv", fmt.Sprintf("written as .mkv: its %s subtitles can't be written in %s, MKV keeps them",
		strings.Join(unique(refused), ", "), ext)
}

func unique(s []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, v := range s {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}
