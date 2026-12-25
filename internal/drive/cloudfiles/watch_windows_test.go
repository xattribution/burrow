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
		done <- WatchTree(ctx, dir, nil, func(string) {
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

// TestWatchBegins: what is saved from the moment it says so is told.
func TestWatchBegins(t *testing.T) {
	for range 20 {
		dir := t.TempDir()
		ctx, cancel := context.WithCancel(context.Background())
		on, seen, done := make(chan struct{}), make(chan string, 9), make(chan error, 1)
		go func() {
			done <- WatchTree(ctx, dir, func() { close(on) }, func(p string) {
				select {
				case seen <- p:
				default:
				}
			})
		}()
		<-on
		if err := os.WriteFile(filepath.Join(dir, "a"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		select {
		case <-seen:
		case <-time.After(5 * time.Second):
			t.Error("not told")
		}
		cancel()
		<-done
	}
}
