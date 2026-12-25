package drive_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"burrow/internal/drive"
	"burrow/internal/drive/localfs"
)

// partial takes a few bytes at a time and breaks off, keeping what it got by a note.
type partial struct {
	*localfs.FS
	mu     sync.Mutex
	parts  map[string]string // by id
	forgot []string
	begun  int
	step   int // bytes taken per call; 0 takes nothing
}

type note struct {
	ID  string
	Off int
}

func (f *partial) Create(c context.Context, p string, r io.Reader, n int64, m time.Time) (drive.Info, error) {
	s := r.(drive.Source)
	f.mu.Lock()
	defer f.mu.Unlock()
	var at note
	if json.Unmarshal(s.Note(), &at) != nil {
		f.begun++
		at.ID = string(rune('A' + f.begun - 1))
	}
	if len(f.parts[at.ID]) != at.Off {
		return drive.Info{}, errors.New("the note and the part don't fit")
	}
	if _, err := s.Seek(int64(at.Off), io.SeekStart); err != nil {
		return drive.Info{}, err
	}
	b := make([]byte, min(f.step, int(n)-at.Off))
	if _, err := io.ReadFull(s, b); err != nil {
		return drive.Info{}, err
	}
	f.parts[at.ID] += string(b)
	at.Off += len(b)
	j, _ := json.Marshal(at)
	s.Keep(j)
	if at.Off < int(n) {
		return drive.Info{}, drive.ErrOffline
	}
	return f.FS.Create(c, p, strings.NewReader(f.parts[at.ID]), n, m)
}

func (f *partial) Forget(_ context.Context, _ string, b []byte) {
	var at note
	_ = json.Unmarshal(b, &at)
	f.mu.Lock()
	f.forgot = append(f.forgot, at.ID)
	f.mu.Unlock()
}

func (f *partial) state() (parts int, begun int, forgot string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, p := range f.parts {
		parts += len(p)
	}
	return parts, f.begun, strings.Join(f.forgot, "")
}

func (f *partial) take(n int) {
	f.mu.Lock()
	f.step = n
	f.mu.Unlock()
}

func TestSendingGoesOnWhereItStopped(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	f := &partial{FS: w.fs, parts: map[string]string{}, step: 4}
	start := func() {
		t.Helper()
		d, err := drive.NewDrive(f, w.opt)
		must(t, err)
		w.d = d
	}
	w.d.CloseNow()
	start()
	w.write("PC/Docs/long.txt", "one and two and three")
	eventually(t, 10*time.Second, "a part is there", func() bool { n, _, _ := f.state(); return n >= 8 })
	w.d.CloseNow() // the app is updated
	start()
	w.arrives("PC/Docs/long.txt", "one and two and three")
	if n, begun, forgot := f.state(); n != 21 || begun != 1 || forgot != "" {
		t.Fatalf("%d bytes taken, begun %d times, forgot %q", n, begun, forgot)
	}

	// another content never goes on where the old one was, whatever its date says
	f.take(0)
	w.write("PC/Docs/new.txt", "the first text")
	at := time.UnixMilli(1700000000000)
	w.d.SetTime("PC/Docs/new.txt", at)
	f.take(4)
	eventually(t, 10*time.Second, "a part of it is there", func() bool { n, _, _ := f.state(); return n > 21 })
	f.take(0)
	w.write("PC/Docs/new.txt", "another string")
	w.d.SetTime("PC/Docs/new.txt", at)
	f.take(4)
	w.arrives("PC/Docs/new.txt", "another string")
	if _, begun, forgot := f.state(); begun != 3 || forgot != "B" {
		t.Fatalf("begun %d times, forgot %q", begun, forgot)
	}

	// thrown away: the owner hears of it
	f.take(0)
	w.write("PC/Docs/gone.txt", "not wanted after all")
	eventually(t, 10*time.Second, "it was begun", func() bool { _, n, _ := f.state(); return n == 4 })
	must(t, w.d.SaveTo(w.d.Outgoing()[0].ID, filepath.Join(t.TempDir(), "kept.txt")))
	eventually(t, 5*time.Second, "forgotten", func() bool { _, _, s := f.state(); return s == "BD" })
	eventually(t, 10*time.Second, "nothing is left in the outbox", func() bool { // Windows: once it isn't read anymore
		m, _ := filepath.Glob(filepath.Join(w.opt.Dir, "outbox", "*"))
		return len(m) == 0
	})
	_, err := os.Stat(w.path("PC/Docs/gone.txt"))
	if !os.IsNotExist(err) {
		t.Fatal(err)
	}
}
