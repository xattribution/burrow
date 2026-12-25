package drive

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"sync"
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

// TestListingsAfterCrash: what was sent a moment ago isn't missing after a crash, because
// the older listing doesn't count until the newer one is written.
func TestListingsAfterCrash(t *testing.T) {
	d, err := newDrive(&quietFS{}, Options{Dir: filepath.Join(t.TempDir(), "d")}, hooks{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.close()
	if err := d.dir(context.Background(), "PC/Docs"); err != nil {
		t.Fatal(err)
	}
	counts := func() bool {
		at := int64(0)
		if err := d.db.QueryRow(`SELECT at FROM dirs WHERE path='PC/Docs'`).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at != 0
	}
	d.persist()
	if !counts() {
		t.Fatal("a listing that was written doesn't count")
	}
	d.mu.Lock()
	d.edit("PC/Docs", func(m map[string]Info) { m["sent"] = Info{Name: "sent", Size: 1, Mtime: 1} })
	d.mu.Unlock()
	if counts() {
		t.Error("after a crash now, the older listing would be believed")
	}
	d.persist()
	if !counts() {
		t.Error("the newer listing doesn't count")
	}
}

type awayFS struct {
	quietFS
	off bool
}

func (f *awayFS) Online(string) (bool, time.Time) { return !f.off, time.Now() }

// TestOldListingsLeaveMemory: also those that are out of date, while their device is away.
func TestOldListingsLeaveMemory(t *testing.T) {
	f := &awayFS{}
	d, err := newDrive(f, Options{Dir: filepath.Join(t.TempDir(), "d")}, hooks{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.close()
	for i := range 2 * fewListings {
		if err := d.dir(context.Background(), fmt.Sprintf("PC/Docs/%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	d.persist()
	f.off = true
	d.remoteChange("PC")
	for i := range 2 * fewListings {
		if !d.outdated(fmt.Sprintf("PC/Docs/%d", i)) {
			t.Fatal("it counts as good")
		}
	}
	if d.forgetUnused(0) {
		t.Errorf("%d listings stay in memory", len(d.dirs))
	}
	if !d.outdated("PC/Docs/7") {
		t.Error("it doesn't know any more that it is out of date")
	}
}

type sharesFS struct {
	quietFS
	mu     sync.Mutex
	shares []string
	ch     chan string
}

func (f *sharesFS) List(_ context.Context, p string) (out []Info, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if p == "PC" {
		for _, n := range f.shares {
			out = append(out, Info{Name: n, Dir: true})
		}
	}
	return out, nil
}
func (f *sharesFS) Changes(context.Context) <-chan string { return f.ch }

// TestSharesComeAndGo: the log of changes doesn't say which folders are shared, so the
// device is asked when it comes online and when something changed in one nobody knew.
func TestSharesComeAndGo(t *testing.T) {
	f := &sharesFS{shares: []string{"Docs"}, ch: make(chan string)}
	d, err := newDrive(f, Options{Dir: filepath.Join(t.TempDir(), "d")}, hooks{})
	if err != nil {
		t.Fatal(err)
	}
	d.start()
	defer d.close()
	if err := d.dir(context.Background(), "PC"); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		shares []string
		say    string
	}{{[]string{"Docs", "Films"}, "PC/Films"}, {[]string{"Films", "Music"}, "PC/"}} {
		f.mu.Lock()
		f.shares = c.shares
		f.mu.Unlock()
		f.ch <- c.say
		names := map[string]Info{}
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			d.mu.Lock()
			names = maps.Clone(d.known("PC").entries)
			d.mu.Unlock()
			if len(names) == 2 && names[c.shares[0]].Dir && names[c.shares[1]].Dir {
				break
			}
		}
		if len(names) != 2 || !names[c.shares[0]].Dir || !names[c.shares[1]].Dir {
			t.Errorf("after %q it knows %v", c.say, names)
		}
	}
}
