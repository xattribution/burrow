//go:build amd64 || arm64

package drive

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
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
// What is new in a pinned folder gets pinned. What was there before keeps the mark the
// person gave it, or none.

type pins struct {
	a     *cloudAdapter
	marks *visits // folders whose marks are to be looked at
	downs *visits // folders with files to bring here

	mu     sync.Mutex
	opened map[string]bool      // freed files a program is reading
	partly map[string]bool      // freed files that still take some of this disk
	silent map[string]time.Time // when a device last didn't answer
	newer  map[string]*newer    // kept files that changed on their owner
	coming int64                // the size of the files on their way
	full   time.Time            // no file fits on this disk; try again then
	said   bool
}

// newer spaces out the versions of a kept file, since one that changes all day would be
// fetched all day.
type newer struct {
	gave int64         // the size of the version that went for the one to come
	rest time.Duration // between two
	next time.Time     // when another may come
	hold time.Time     // when to fetch the one it has now
}

const everything = "*" // for visits.add: all in the folder is new

const (
	pinsAtOnce = 4
	keepFree   = 1 << 30 // what is left of this disk for everything else
	retryMost  = 10 * time.Minute
)

var retryFirst = 15 * time.Second

func newPins(a *cloudAdapter) *pins {
	return &pins{a: a, marks: newVisits(), downs: newVisits(), opened: map[string]bool{}, partly: map[string]bool{}, silent: map[string]time.Time{}, newer: map[string]*newer{}}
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
		v.note(everything)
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
		isNew := st.Pinned && !e.Pinned && !e.Unpinned && (v.names[everything] || v.names[low(e.Name)])
		if isNew {
			if err := cloudfiles.SetPin(p, cloudfiles.PinPinned, false); err != nil {
				left = err
				continue
			}
			e.Pinned = true
		}
		switch {
		case e.Dir && isNew:
			k.marks.add(p, 0, false, everything)
		case e.Dir && e.Pinned && e.Partial:
			k.marks.add(p, 0, false)
		case !e.Dir && e.InSync && e.Unpinned && (!e.Partial || k.isPartly(p)) && e.Size > 0:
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

// bring fetches what is pinned in one folder, a few files at a time, small ones first. When
// its device doesn't answer, other folders get their turn.
func (k *pins) bring(ctx context.Context, v *visit) error {
	st, err := cloudfiles.GetState(v.dir)
	if err != nil || st.Partial {
		return nil // there are only folders in the drive's own
	}
	es, err := cloudfiles.ReadDir(v.dir)
	if err != nil {
		return err
	}
	var mu sync.Mutex
	late := maps.Clone(v.late) // these didn't come the last time, so they don't hold up the others
	slices.SortStableFunc(es, func(x, y cloudfiles.Entry) int {
		if a, b := late[x.Name], late[y.Name]; a != b {
			if a {
				return 1
			}
			return -1
		}
		return cmp.Compare(x.Size, y.Size)
	})
	device, began := deviceOf(k.a.remoteOf(v.dir)), time.Now()
	files := make(chan cloudfiles.Entry)
	fails := make(chan error, pinsAtOnce)
	for range pinsAtOnce {
		go func() {
			var left error
			for e := range files {
				err := k.fetch(ctx, v.dir+`\`+e.Name, e.Size)
				if err == nil {
					continue
				}
				mu.Lock()
				if v.late == nil {
					v.late = map[string]bool{}
				}
				v.late[e.Name] = true
				mu.Unlock()
				if left == nil || errors.Is(left, ErrOffline) {
					left = err
				}
			}
			fails <- left
		}()
	}
	quiet := false
	for _, e := range es {
		if quiet = k.quietSince(device, began); quiet || ctx.Err() != nil {
			break
		}
		if !e.Dir && e.Placeholder && e.InSync && e.Pinned && e.Partial {
			files <- e
		}
	}
	close(files)
	for range pinsAtOnce {
		if ferr := <-fails; ferr != nil {
			err = ferr
		}
	}
	if quiet {
		err = ErrTimeout
	}
	if err == nil {
		k.mu.Lock()
		k.said = false
		k.mu.Unlock()
	}
	cloudfiles.Redraw(v.dir)
	return err
}

// fetch brings one file here, unless the person changes their mind meanwhile.
func (k *pins) fetch(ctx context.Context, p string, size int64) error {
	if !k.a.d.online(k.a.remoteOf(p)) {
		return ErrOffline
	}
	if in := k.holds(p); in > 0 {
		k.downs.add(filepath.Dir(p), in, false)
		return nil
	}
	done, err := k.fits(p, size)
	if err != nil {
		return err
	}
	defer done()
	wanted := func(st cloudfiles.State) bool { return ctx.Err() == nil && st.Pinned }
	if st, err := cloudfiles.GetState(p); err != nil || !wanted(st) || !st.Partial {
		return nil
	}
	err = cloudfiles.Hydrate(p, wanted)
	if err == nil {
		cloudfiles.Redraw(p)
		k.mu.Lock()
		k.full = time.Time{}
		if n := k.newer[low(p)]; n != nil {
			n.gave = 0
		}
		k.mu.Unlock()
		return nil
	}
	st, serr := cloudfiles.GetState(p)
	switch {
	case serr == nil && st.Unpinned && st.Partial:
		k.notePartly(p) // what has come of it goes again
		k.marks.add(filepath.Dir(p), time.Second, false)
		return nil
	case serr != nil || !wanted(st) || !st.Partial:
		return nil
	case !k.a.d.online(k.a.remoteOf(p)):
		return ErrOffline
	case isNoSpace(err):
		k.mu.Lock()
		defer k.mu.Unlock()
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
	if err == nil || isAny(err, cloudfiles.ErrNotAsExpected, windows.ERROR_FILE_NOT_FOUND) {
		k.mu.Lock()
		delete(k.partly, low(p))
		k.mu.Unlock()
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

// notePartly remembers a freed file of which something is still here: a download that was
// stopped, or a program that read a part.
func (k *pins) notePartly(p string) {
	k.mu.Lock()
	k.partly[low(p)] = true
	k.mu.Unlock()
}

func (k *pins) isPartly(p string) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.partly[low(p)]
}

func (k *pins) noAnswer(device string) {
	k.mu.Lock()
	k.silent[device] = time.Now()
	k.mu.Unlock()
}

func (k *pins) quietSince(device string, t time.Time) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.silent[device].After(t)
}

// mayRenew is asked before the content of a kept file goes for a newer version. It says how
// long that has to wait.
func (k *pins) mayRenew(p string, old, size int64) time.Duration {
	if free, err := diskFree(k.a.root); err == nil && size > old && free < size-old+keepFree {
		return retryMost
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if n := k.newer[low(p)]; n != nil {
		return time.Until(n.next)
	}
	return 0
}

// renewed is told when it went. partial: it hadn't come in full.
func (k *pins) renewed(p string, old int64, partial bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	now := time.Now()
	maps.DeleteFunc(k.newer, func(_ string, n *newer) bool { return n.gave == 0 && now.After(n.next.Add(10*n.rest)) })
	n := k.newer[low(p)]
	if n == nil {
		n = &newer{rest: 2 * retryFirst}
		k.newer[low(p)] = n
	}
	n.rest = min(2*n.rest, retryMost)
	if n.hold = now; n.next.After(now) {
		n.hold = n.next
	}
	n.next = n.hold.Add(n.rest)
	if !partial {
		n.gave = old
	}
}

func (k *pins) holds(p string) time.Duration {
	k.mu.Lock()
	defer k.mu.Unlock()
	if n := k.newer[low(p)]; n != nil {
		return time.Until(n.hold)
	}
	return 0
}

// fits keeps this disk from running full, which would hurt more than a file that has to
// wait. done is for when the file is here.
func (k *pins) fits(p string, size int64) (done func(), err error) {
	free, ferr := diskFree(k.a.root)
	k.mu.Lock()
	defer k.mu.Unlock()
	need := size + keepFree
	if n := k.newer[low(p)]; n != nil && size <= n.gave { // it had that room a moment ago
		need = size
	}
	switch {
	case need > size && time.Now().Before(k.full):
		return nil, ErrNoSpace
	case ferr != nil || free-k.coming >= need:
	case free < keepFree:
		return nil, k.isFull()
	default: // smaller ones may fit
		if free < need && !k.said {
			k.said = true
			k.a.d.log("drive: a file to keep needs %d MB, and %d MB of this disk are free. It comes when there is room", size>>20, free>>20)
		}
		return nil, fmt.Errorf("%s: %w", filepath.VolumeName(k.a.root), ErrNoSpace)
	}
	k.coming += size
	return func() {
		k.mu.Lock()
		k.coming -= size
		k.mu.Unlock()
	}, nil
}

var diskFree = func(dir string) (int64, error) { // tests have a full disk
	var free uint64
	p, err := windows.UTF16PtrFromString(dir)
	if err == nil {
		err = windows.GetDiskFreeSpaceEx(p, &free, nil, nil)
	}
	return int64(free), err
}

// isFull has everything wait. k.mu is held.
func (k *pins) isFull() error {
	k.full = time.Now().Add(min(retryMost, 40*retryFirst))
	said := k.said
	k.said = true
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
	isNew bool            // only of interest if it is pinned
	names map[string]bool // what is new in it, in lower case
	late  map[string]bool // files that didn't come
}

func (v *visit) note(names ...string) {
	if v.names == nil {
		v.names = map[string]bool{}
	}
	for _, n := range names {
		v.names[low(n)] = true
	}
}

func newVisits() *visits { return &visits{wake: make(chan struct{}, 1), todo: map[string]*visit{}} }

func (q *visits) add(dir string, in time.Duration, isNew bool, names ...string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	due := time.Now().Add(in)
	v := q.todo[low(dir)]
	if v == nil {
		v = &visit{dir: dir, due: due, isNew: isNew}
		q.todo[low(dir)] = v
	} else {
		v.isNew = v.isNew && isNew
		if due.Before(v.due) {
			v.due = due
		}
	}
	v.note(names...)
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
			o.fails, o.late = v.fails, v.late
			for n := range v.names {
				o.note(n)
			}
		}
		q.mu.Unlock()
	}
}
