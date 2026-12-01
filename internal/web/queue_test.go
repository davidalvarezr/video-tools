package web

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// TestQueuePauseAndStopARunningEncode freezes an encode mid-way, then stops
// it, and checks that only the original is left.
func TestQueuePauseAndStopARunningEncode(t *testing.T) {
	if testing.Short() {
		t.Skip("encodes a generated video")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "long.mp4")
	// A minute of 720p: long enough to still be encoding when it is stopped.
	gen := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=1280x720:rate=30:duration=60",
		"-c:v", "libx264", "-preset", "ultrafast", src)
	if out, err := gen.CombinedOutput(); err != nil {
		t.Fatalf("generating the video: %v\n%s", err, out)
	}
	before, err := os.Stat(src)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	q := NewQueue(ctx, dir, OpenHistory(filepath.Join(t.TempDir(), "history.json")))
	q.Add(Request{Paths: []string{src, src}, Height: 360})

	item := func(i int) Item { return q.Snapshot()[i] }
	waitUntil(t, "the first video to make progress", func() bool { return item(0).Percent > 0 })

	q.Pause()
	time.Sleep(500 * time.Millisecond)
	frozen := item(0).Percent
	time.Sleep(time.Second)
	if got := item(0); got.Status != statusRunning || got.Percent != frozen {
		t.Fatalf("paused at %d%%, the item is now %s at %d%%", frozen, got.Status, got.Percent)
	}

	q.Stop()
	waitUntil(t, "the first video to stop", func() bool { return item(0).Status == statusStopped })
	if got := item(1).Status; got != statusStopped {
		t.Errorf("the waiting video is %s, want stopped", got)
	}
	if q.Paused() {
		t.Error("the queue is still paused after Stop")
	}

	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("expected only the original to be left, got %v", entries)
	}
	if after, err := os.Stat(src); err != nil || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		t.Errorf("the original changed: %v", err)
	}
}

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}
