package drive

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

type quietFS struct {
	FS
	lists int
}

func (f *quietFS) List(context.Context, string) ([]Info, error) {
	f.lists++
	return []Info{{Name: "a", Size: 1, Mtime: 1000}}, nil
}
func (f *quietFS) Online(string) (bool, time.Time)       { return true, time.Now() }
func (f *quietFS) Changes(context.Context) <-chan string { return nil }

// TestListingsLeaveMemory: what nobody looks at is only in the database, and a change that
// was told once is still known after a restart.
func TestListingsLeaveMemory(t *testing.T) {
	f, opt := &quietFS{}, Options{Dir: filepath.Join(t.TempDir(), "d")}
	d, err := newDrive(f, opt, hooks{})
	if err != nil {
		t.Fatal(err)
	}
	ask := func(p string) { // the way a program does
		t.Helper()
		if err := d.dir(context.Background(), p); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 3 * fewListings {
		ask(fmt.Sprintf("PC/Docs/%d", i))
	}
	d.persist()
	d.remoteChange("PC/Docs/7")
	if r := d.refresh("PC/Docs/7"); r != nil {
		<-r.done
	}
	d.mu.Lock()
	d.known("PC/Docs/8").stale, d.known("PC/Docs/8").dirty = true, true
	d.mu.Unlock()
	d.persist()
	if d.forgetUnused(0) {
		t.Error("there is still something to look at again")
	}
	if n := len(d.dirs); n > 1 { // the one that is out of date
		t.Errorf("%d listings are still in memory", n)
	}
	if d.outdated("PC/Docs/9") || !d.outdated("PC/Docs/8") {
		t.Error("it doesn't know any more which one is out of date")
	}
	d.close()

	if d, err = newDrive(f, opt, hooks{}); err != nil {
		t.Fatal(err)
	}
	defer d.close()
	if d.outdated("PC/Docs/9") || !d.outdated("PC/Docs/8") {
		t.Error("after a restart it doesn't know which one is out of date")
	}
	d.remoteChange("PC") // everything of it may be different
	if !d.outdated("PC/Docs/9") || !d.outdated("PC/Docs/200") {
		t.Error("a listing that is only in the database counts as good")
	}
	f.lists = 0
	ask("PC/Docs/200")
	if f.lists != 1 || d.outdated("PC/Docs/200") {
		t.Errorf("asked %d times", f.lists)
	}
}

// TestBlocksGiveMemoryBack: what was read a moment ago is dropped when reading stops.
func TestBlocksGiveMemoryBack(t *testing.T) {
	c, err := openBlocks(t.TempDir(), 1)
	if err != nil {
		t.Fatal(err)
	}
	k := blockKey{fileKey("a", Version{1, 1}), 0}
	c.put(k, []byte("x"))
	if c.get(k) == nil || c.size() != 0 {
		t.Fatal("a cache in memory keeps nothing, or writes to the disk")
	}
	c.rest()
	if c.get(k) != nil {
		t.Error("it is still there")
	}
}
