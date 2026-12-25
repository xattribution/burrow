package drive_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// A program that gets signals while it waits asks again. What it changed must not be
// answered with "exists already" or "doesn't exist" then.
func TestChangesSurviveSignals(t *testing.T) {
	x := mount(t)
	x.fs.Before(func(context.Context, string, string, int64) error { time.Sleep(15 * time.Millisecond); return nil })
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pid, tid, stop := os.Getpid(), unix.Gettid(), make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(3 * time.Millisecond):
				_ = unix.Tgkill(pid, tid, unix.SIGURG)
			}
		}
	}()
	docs := filepath.Join(x.path, "PC", "Docs")
	for i := range 8 {
		a, b := filepath.Join(docs, fmt.Sprint("a", i)), filepath.Join(docs, fmt.Sprint("b", i))
		must(t, os.Mkdir(a, 0o755))
		must(t, os.Rename(a, b))
		must(t, os.Remove(b))
		f, err := os.OpenFile(a, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		must(t, err)
		must(t, f.Close())
		must(t, os.Remove(a))
	}
}
