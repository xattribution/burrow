//go:build amd64 || arm64

package cloudfiles

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestWatchEnds: also when it is told to while it hands out what changed.
func TestWatchEnds(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- WatchTree(ctx, dir, func(string) {
			cancel()
			time.Sleep(200 * time.Millisecond) // the cancel finds nothing to end
		})
	}()
	time.Sleep(500 * time.Millisecond)
	if err := os.WriteFile(filepath.Join(dir, "a"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Error("it still watches")
	}
}
