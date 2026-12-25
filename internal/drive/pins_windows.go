//go:build amd64 || arm64

package drive

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"burrow/internal/drive/cloudfiles"

	"golang.org/x/sys/windows"
)

// "Always keep on this device" and "Free up space" in Explorer's menu. Explorer only sets
// a mark on what it was chosen for and on what is listed below it: pinned, or unpinned.
// The rest is done here. The marks on the disk are all there is to remember, so this goes
// on where it was after a restart, and it does nothing while there is nothing to do.
//
// What has no mark in a pinned folder is new there and gets pinned. What the person freed
// in it keeps its own mark, and stays away.

type pins struct {
	a     *cloudAdapter
	marks *visits // folders whose marks are to be looked at
	downs *visits // folders with files to bring here

	mu     sync.Mutex
	opened map[string]bool // freed files a program is reading
	full   time.Time       // no file fits on this disk; try again then
	said   bool
}

const (
	pinsAtOnce = 4
	keepFree   = 1 << 30 // what is left of this disk for everything else
	retryMost  = 10 * time.Minute
)

var retryFirst = 15 * time.Second

func newPins(a *cloudAdapter) *pins {
	return &pins{a: a, marks: newVisits(), downs: newVisits(), opened: map[string]bool{}}
}

// tend goes through one folder: what the marks in it ask for, except for downloads.
func (k *pins) tend(ctx context.Context, v *visit) error {
	dir := v.dir
	st, err := cloudfiles.GetState(dir)
	if err != nil || v.isNew && !st.Pinned {
		return nil // gone
	}
	if st.Partial && low(dir) != low(k.a.root) {
		if !st.Pinned {
			return nil // nothing in it is here
		}
		if err := k.a.fill(dir); err != nil {
			return err
		}
	}
	es, err := k.a.readDir(dir)
	if err != nil {
		return err
	}
	var left error
	for _, e := range es {
		if ctx.Err() != nil {
			return nil
		}
		if !e.Placeholder || junkName(e.Name) {
			continue // one that isn't sent yet gets here again when it is
		}
		p := dir + `\` + e.Name
		isNew := st.Pinned && !e.Pinned && !e.Unpinned
		if isNew {
			if err := cloudfiles.SetPin(p, cloudfiles.PinPinned, false); err != nil {
				left = err
				continue
			}
			e.Pinned = true
		}
		switch {
		case e.Dir && e.Pinned && (isNew || e.Partial):
			k.marks.add(p, 0, false)
		case !e.Dir && e.InSync && e.Unpinned && !e.Partial && e.Size > 0:
			if err := k.free(p); err != nil {
				left = err
			}
		case !e.Dir && e.InSync && e.Pinned && e.Partial:
			k.downs.add(dir, 0, false)
		}
	}
	cloudfiles.Redraw(dir)
	return left
}

// bring fetches what is pinned in one folder, a few files at a time.
func (k *pins) bring(ctx context.Context, v *visit) error {
	st, err := cloudfiles.GetState(v.dir)
	if err != nil || st.Partial {
		return nil // there are only folders in the drive's own
	}
	es, err := cloudfiles.ReadDir(v.dir)
	if err != nil {
		return err
	}
	files := make(chan cloudfiles.Entry)
	fails := make(chan error, pinsAtOnce)
	for range pinsAtOnce {
		go func() {
			var left error
			for e := range files {
				if err := k.fetch(ctx, v.dir+`\`+e.Name, e.Size); err != nil && (left == nil || errors.Is(left, ErrOffline)) {
					left = err
				}
			}
			fails <- left
		}()
	}
	for _, e := range es {
		if !e.Dir && e.Placeholder && e.InSync && e.Pinned && e.Partial && ctx.Err() == nil {
			files <- e
		}
	}
	close(files)
	for range pinsAtOnce {
		if ferr := <-fails; ferr != nil {
			err = ferr
		}
	}
	cloudfiles.Redraw(v.dir)
	return err
}

// fetch brings one file here, unless the person changes their mind meanwhile.
func (k *pins) fetch(ctx context.Context, p string, size int64) error {
	if !k.a.d.online(k.a.remoteOf(p)) {
		return ErrOffline
	}
	if err := k.fits(size); err != nil {
		return err
	}
	wanted := func(st cloudfiles.State) bool { return ctx.Err() == nil && st.Pinned }
	if st, err := cloudfiles.GetState(p); err != nil || !wanted(st) || !st.Partial {
		return nil
	}
	err := cloudfiles.Hydrate(p, wanted)
	if err == nil {
		cloudfiles.Redraw(p)
		k.mu.Lock()
		k.full, k.said = time.Time{}, false
		k.mu.Unlock()
		return nil
	}
	st, serr := cloudfiles.GetState(p)
	switch {
	case serr != nil || !wanted(st) || !st.Partial:
		return nil
	case !k.a.d.online(k.a.remoteOf(p)):
		return ErrOffline
	case isNoSpace(err):
		return k.isFull()
	}
	return err
}

// free gives the space of one file back. One that isn't sent yet or that a program has
// open stays.
func (k *pins) free(p string) error {
	k.mu.Lock()
	reading := k.opened[low(p)]
	delete(k.opened, low(p))
	k.mu.Unlock()
	if reading { // it was freed before, and now the person opened it
		return cloudfiles.SetPin(p, cloudfiles.PinUnspecified, false)
	}
	err := cloudfiles.Dehydrate(p, func(size, mtime int64, st cloudfiles.State) bool {
		id, ok := parseID(st.Identity)
		if ok && !id.Fits {
			k.a.job(jobLook, p, 0) // see there
			return false
		}
		return st.Unpinned && !edited(size, mtime, st)
	})
	if err == nil {
		cloudfiles.Redraw(p)
	}
	if isAny(err, cloudfiles.ErrNotAsExpected, windows.ERROR_FILE_NOT_FOUND) {
		return nil // it is sent first, and then this comes again
	}
	return err
}

// opening is told when Windows fetches a file, for whatever reason.
func (k *pins) opening(p string) {
	if st, err := cloudfiles.GetState(p); err != nil || !st.Unpinned {
		return
	}
	k.mu.Lock()
	if len(k.opened) > 1000 {
		clear(k.opened)
	}
	k.opened[low(p)] = true
	k.mu.Unlock()
}

// fits keeps this disk from running full, which would hurt more than a file that has to
// wait.
func (k *pins) fits(size int64) error {
	k.mu.Lock()
	until := k.full
	k.mu.Unlock()
	if time.Now().Before(until) {
		return ErrNoSpace
	}
	if free, err := diskFree(k.a.root); err == nil && free < size+keepFree {
		return k.isFull()
	}
	return nil
}

var diskFree = func(dir string) (int64, error) { // tests have a full disk
	var free uint64
	p, err := windows.UTF16PtrFromString(dir)
	if err == nil {
		err = windows.GetDiskFreeSpaceEx(p, &free, nil, nil)
	}
	return int64(free), err
}

func (k *pins) isFull() error {
	k.mu.Lock()
	k.full = time.Now().Add(min(retryMost, 40*retryFirst))
	said := k.said
	k.said = true
	k.mu.Unlock()
	if !said {
		k.a.d.log("drive: this disk is almost full, so not everything to keep is here. It goes on when there is room")
	}
	return fmt.Errorf("%s: %w", filepath.VolumeName(k.a.root), ErrNoSpace)
}

// ---------- folders to go through ----------

type visits struct {
	wake chan struct{}
	mu   sync.Mutex
	todo map[string]*visit // by lower-case path
}

type visit struct {
	dir   string
	due   time.Time
	fails int
	isNew bool // only of interest if it is pinned
}

func newVisits() *visits { return &visits{wake: make(chan struct{}, 1), todo: map[string]*visit{}} }

func (q *visits) add(dir string, in time.Duration, isNew bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	due := time.Now().Add(in)
	if v := q.todo[low(dir)]; v == nil {
		q.todo[low(dir)] = &visit{dir: dir, due: due, isNew: isNew}
	} else {
		v.isNew = v.isNew && isNew
		if due.Before(v.due) {
			v.due = due
		}
	}
	poke(q.wake)
}

// again is for when something changed that the ones that failed may have waited for.
func (q *visits) again() {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, v := range q.todo {
		if v.fails > 0 {
			v.due = time.Now()
		}
	}
	poke(q.wake)
}

func (q *visits) next() (v *visit, pause time.Duration) {
	q.mu.Lock()
	defer q.mu.Unlock()
	pause = -1
	for key, v := range q.todo {
		d := time.Until(v.due)
		if d <= 0 {
			delete(q.todo, key)
			return v, 0
		}
		if pause < 0 || d < pause {
			pause = d
		}
	}
	return nil, pause
}

// run gives f one folder after the other, and again later if there was an error.
func (q *visits) run(ctx context.Context, log func(string, ...any), f func(context.Context, *visit) error) {
	for ctx.Err() == nil {
		v, pause := q.next()
		if v == nil {
			wait(ctx.Done(), q.wake, pause)
			continue
		}
		err := f(ctx, v)
		if err == nil || ctx.Err() != nil {
			continue
		}
		v.fails++
		v.due = time.Now().Add(min(retryMost, retryFirst<<min(v.fails, 6)))
		if v.fails == 1 && !isAny(err, ErrOffline, ErrTimeout, ErrNoSpace, windows.ERROR_SHARING_VIOLATION) {
			log("drive: something to keep or to free has to wait: %v", err)
		}
		q.mu.Lock()
		if o := q.todo[low(v.dir)]; o == nil {
			q.todo[low(v.dir)] = v
		} else {
			o.fails = v.fails
		}
		q.mu.Unlock()
	}
}
