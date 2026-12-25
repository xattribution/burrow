package main

// The whole of what is sent: folders with nothing in them, room for all of it, and going
// on from another computer or browser.

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"burrow/internal/send"
)

func otherComputer(t *testing.T) {
	d := t.TempDir()
	for _, k := range []string{"XDG_CONFIG_HOME", "HOME", "AppData"} {
		t.Setenv(k, d)
	}
}

func TestReceiveEmptyFolders(t *testing.T) {
	_, dir, make1, _ := ownServer(t)
	src := things(t, 3)
	for _, d := range []string{"nothing/here", "none"} {
		if err := os.MkdirAll(filepath.Join(src, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	only := filepath.Join(t.TempDir(), "Only a folder")
	if err := os.Mkdir(only, 0o755); err != nil {
		t.Fatal(err)
	}
	code := parse(t, make1(nil).Code)
	for range 2 {
		if s, err := sendAll(t, code, src, only); err != nil || s.Progress().FailedCount != 0 {
			t.Fatalf("%v %+v", err, s.Progress())
		}
	}
	sameTree(t, src, filepath.Join(dir, "Trip"))
	for _, d := range []string{"Trip/nothing/here", "Trip/none", "Only a folder"} {
		if fi, err := os.Stat(filepath.Join(dir, d)); err != nil || !fi.IsDir() {
			t.Fatal(d, err)
		}
	}
	if l, _ := os.ReadDir(dir); len(l) != 2 {
		t.Fatal(l)
	}
}

// Another computer, or this one after its settings were lost, or the folder has moved:
// what is there isn't sent again and nothing is there twice.
func TestReceiveGoesOnFromElsewhere(t *testing.T) {
	_, dir, make1, _ := ownServer(t)
	code := parse(t, make1(nil).Code)
	src := things(t, 40, 30<<20, 5<<20)
	otherComputer(t)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	s := send.New(code, []string{src}, "Bob")
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	for s.Progress().BytesDone < 8<<20 && ctx.Err() == nil {
		time.Sleep(time.Millisecond)
	}
	s.Stop()
	if err := <-done; err != nil && !errors.Is(err, send.ErrStopped) {
		t.Fatal(err)
	}
	otherComputer(t)
	moved := filepath.Join(t.TempDir(), "Trip")
	if err := os.Rename(src, moved); err != nil {
		t.Fatal(err)
	}
	if s, err := sendAll(t, code, moved); err != nil || s.Progress().FailedCount != 0 {
		t.Fatalf("%v %+v", err, s.Progress())
	}
	otherComputer(t)
	again, err := sendAll(t, code, moved)
	if p := again.Progress(); err != nil || p.Before != p.Bytes || p.FilesDone != 42 {
		t.Fatalf("all of it was there: %v %+v", err, p)
	}
	sameTree(t, moved, filepath.Join(dir, "Trip"))
	if l, _ := os.ReadDir(dir); len(l) != 1 {
		t.Fatal(l)
	}
	// the same name, size and time, and something else inside
	fi, _ := os.Stat(filepath.Join(moved, "video 1.mov"))
	b := make([]byte, fi.Size())
	_, _ = rand.Read(b)
	if err := errors.Join(os.WriteFile(filepath.Join(moved, "video 1.mov"), b, 0o644), os.Chtimes(filepath.Join(moved, "video 1.mov"), fi.ModTime(), fi.ModTime())); err != nil {
		t.Fatal(err)
	}
	otherComputer(t)
	if s, err := sendAll(t, code, moved); err != nil || s.Progress().Before != s.Progress().Bytes-fi.Size() {
		t.Fatalf("%v %+v", err, s.Progress())
	}
	if _, err := os.Stat(filepath.Join(dir, "Trip", "video 1 (2).mov")); err != nil {
		t.Fatal(err)
	}
}

// There has to be room for all of it before the first byte. It waits for that, and what
// is on its way holds its room against everything else that comes in.
func TestReceiveRoomForAll(t *testing.T) {
	e, dir, make1, list := ownServer(t)
	old := freeSpace
	defer func() { freeSpace = old }()
	var free atomic.Uint64
	free.Store(1<<30 + 30<<20)
	freeSpace = func(string) (uint64, uint64, error) { return free.Load(), 10 << 30, nil }
	sh := make1(nil)
	src := things(t, 5, 20<<20, 20<<20) // each fits, both don't
	s := send.New(parse(t, sh.Code), []string{src}, "Bob")
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	for s.Progress().Waiting == "" && ctx.Err() == nil {
		time.Sleep(5 * time.Millisecond)
	}
	if p := s.Progress(); p.BytesDone != 0 || p.Phase != send.Sending {
		t.Fatalf("%+v", p)
	}
	if l, _ := os.ReadDir(dir); len(l) != 0 {
		t.Fatal(l)
	}
	s.Pause(true) // so that it stays under way
	free.Store(1<<30 + 45<<20)
	s.Pause(false)
	held := func() int64 { return e.app.heldSpace(dir, "") }
	for held() == 0 && s.Progress().Phase == send.Sending {
		time.Sleep(time.Millisecond)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	sameTree(t, src, filepath.Join(dir, "Trip"))
	if n := held(); n != 0 {
		t.Fatal(n, "still held")
	}
	if _, tr := list().one(t, sh.ID); tr.State != "done" {
		t.Fatalf("%+v", tr)
	}
	// and an upload that began holds what it still needs
	up := map[string]any{"dir": "DOCS", "name": "a.bin", "size": 30 << 20}
	e.do("POST", "/api/uploads", up, 200)
	up["name"] = "b.bin"
	e.do("POST", "/api/uploads", up, 507)
}

// Many uploads that begin at the same moment, each adding up what the others need.
func TestManyUploadsBeginAtOnce(t *testing.T) {
	e := setup(t)
	if err := os.MkdirAll(filepath.Join(e.app.cfg.DataDir, "DOCS", "a", "b"), 0o755); err != nil {
		t.Fatal(err)
	}
	done := make(chan int, 64)
	for i := range cap(done) {
		go func() {
			b := e.do("POST", "/api/uploads", map[string]any{"dir": "DOCS/a/b", "name": fmt.Sprintf("%d.bin", i), "size": 2 << 20}, 200)
			done <- len(b)
		}()
	}
	for range cap(done) {
		select {
		case <-done:
		case <-time.After(20 * time.Second):
			t.Fatal("they wait for each other")
		}
	}
	if n := e.app.heldSpace(filepath.Join(e.app.cfg.DataDir, "DOCS"), ""); n != int64(cap(done))*2<<20 {
		t.Fatal(n, "held")
	}
}
