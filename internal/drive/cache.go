package drive

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

const (
	firstByte  = 10 * time.Second // a read that got nothing
	stallLimit = 20 * time.Second // a read that got something, then nothing more
	opLimit    = 15 * time.Second // mkdir, rename, remove
)

// Options say how a drive is set up.
type Options struct {
	// Dir holds the cache and the outbox. It must be private to this user and must
	// not be a folder the system cleans up by itself: edits that wait for a device
	// to come back live here.
	Dir string
	// DeviceName is this device's name, for "report (from Laptop).docx" when a file
	// changed in two places.
	DeviceName string
	// CacheLimit is how many bytes of read files to keep on the disk. 0 is 5 GB, and
	// none on Windows, which keeps opened files itself.
	CacheLimit int64
	// Path is where the drive appears. Empty is a folder with the product's name in the home folder.
	Path string
	// Icon is a file with the icon to show, where the system wants one (Windows).
	Icon string
	// Log gets a line about what went wrong. It can be nil.
	Log func(format string, args ...any)
}

// Drive is the cache and the outbox on top of an FS.
type Drive struct {
	fs     FS
	opt    Options
	db     *sql.DB
	blocks *blockCache
	log    func(string, ...any)
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	wake   chan struct{}
	dirty  chan struct{} // a listing isn't in the database yet
	hooks  hooks
	paths  keyLock

	mu        sync.Mutex
	closed    bool
	dirs      map[string]*listing
	gens      map[string]int // see touch
	count     int
	floor     int
	refreshes map[string]*refreshing
	items     map[string]*item // the outbox, by path
	files     map[*File]struct{}
	junk      map[string]*junkFile
	fetches   map[blockKey]*fetch
	ahead     chan struct{} // limits read-ahead
}

// hooks are how a drive tells its adapter what happened. Any can be nil.
type hooks struct {
	changed func(dir string)                     // the content of a folder is different now
	back    func(device string)                  // it can be reached again, or not any more; its files are the same
	sent    func(it Outgoing, as string, i Info) // an edit arrived, maybe under another name
	failed  func(it Outgoing)                    // an edit can't be sent
	ready   func(source string) error            // an edit outside the outbox can be read now
}

func newDrive(f FS, opt Options, h hooks) (*Drive, error) {
	if opt.Dir == "" {
		return nil, errors.New("the drive needs a folder for its cache")
	}
	if opt.CacheLimit == 0 {
		opt.CacheLimit = 5 << 30
		if runtime.GOOS == "windows" {
			opt.CacheLimit = 1 // in memory only: Windows itself keeps what was opened
		}
	}
	if opt.DeviceName == "" {
		opt.DeviceName, _ = os.Hostname()
	}
	if err := os.MkdirAll(opt.Dir, 0o700); err != nil {
		return nil, fmt.Errorf("the drive's cache folder can't be used: %w", err)
	}
	d := &Drive{
		fs: f, opt: opt, hooks: h, log: opt.Log, wake: make(chan struct{}, 1), dirty: make(chan struct{}, 1),
		dirs: map[string]*listing{}, gens: map[string]int{}, refreshes: map[string]*refreshing{}, items: map[string]*item{},
		files: map[*File]struct{}{}, junk: map[string]*junkFile{}, fetches: map[blockKey]*fetch{}, ahead: make(chan struct{}, 6),
	}
	if d.log == nil {
		d.log = func(string, ...any) {}
	}
	var err error
	if d.db, err = openMeta(filepath.Join(opt.Dir, "folders.db")); err != nil {
		return nil, fmt.Errorf("the drive's cache can't be opened: %w", err)
	}
	if d.blocks, err = openBlocks(filepath.Join(opt.Dir, "blocks"), opt.CacheLimit); err == nil {
		err = d.loadOutbox()
	}
	if err != nil {
		d.db.Close()
		return nil, fmt.Errorf("the drive's cache can't be opened: %w", err)
	}
	d.ctx, d.cancel = context.WithCancel(context.Background())
	return d, nil
}

// start begins the work behind the scenes, once the adapter is ready for hooks.
func (d *Drive) start() {
	d.wg.Add(3)
	go d.watch(d.fs.Changes(d.ctx)) // listening before anyone can list, so no change falls in between
	go d.sendLoop()
	go func() {
		defer d.wg.Done()
		rest := time.Duration(-1)
		for !wait(d.ctx.Done(), d.dirty, rest) {
			if wait(d.ctx.Done(), nil, 2*time.Second) { // more is likely to follow
				return
			}
			d.persist()
			if rest = -1; d.forgetUnused(listingRest) {
				rest = listingRest
			}
		}
	}()
	d.refresh("")
}

// close stops everything. What wasn't sent stays in the outbox for the next time.
func (d *Drive) close() {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return
	}
	d.closed = true
	d.mu.Unlock()
	d.cancel()
	done := make(chan struct{})
	go func() { d.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		d.log("drive: closed while a request was still running")
	}
	d.parkDrafts()
	d.persist()
	d.blocks.rest()
	d.db.Close()
}

func (d *Drive) changed(dir string) {
	if d.hooks.changed != nil {
		d.hooks.changed(dir)
	}
}

// limited runs a call to another device and stops waiting for it when it shows no
// sign of life: first until the first Progress, stall after that. A device that
// goes offline ends the wait at once.
func limited[T any](d *Drive, ctx context.Context, path string, first, stall time.Duration, f func(context.Context) (T, error)) (T, error) {
	var zero T
	if !d.online(path) {
		return zero, ErrOffline
	}
	var last atomic.Int64
	ctx, cancel := context.WithCancel(context.WithValue(ctx, progressKey{}, &last))
	defer cancel()
	type result struct {
		v   T
		err error
	}
	ch := make(chan result, 1)
	start := time.Now()
	go func() {
		v, err := f(ctx)
		ch <- result{v, err}
	}()
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case r := <-ch:
			if r.err != nil && !d.online(path) {
				return zero, Offline(r.err) // whatever the call says, this is why
			}
			if errors.Is(r.err, context.DeadlineExceeded) {
				r.err = ErrTimeout
			}
			return r.v, r.err
		case <-ctx.Done():
			return zero, ctx.Err()
		case <-tick.C:
			if !d.online(path) {
				return zero, ErrOffline
			}
			since, limit := start, first
			if n := last.Load(); n != 0 {
				since, limit = time.Unix(0, n), stall
			}
			if time.Since(since) > limit {
				return zero, ErrTimeout
			}
		}
	}
}

// ---------- looking ----------

// stat finds a file or folder, with what waits in the outbox on top.
func (d *Drive) stat(ctx context.Context, p string) (Info, error) {
	if p == "" {
		return Info{Dir: true}, nil
	}
	if !goodPath(p) {
		return Info{}, ErrNotExist
	}
	if junkPath(p) {
		return d.junkStat(p)
	}
	dir, name := split(p)
	d.mu.Lock()
	if it := d.items[p]; it != nil {
		i := it.info()
		d.mu.Unlock()
		return i, nil
	}
	d.mu.Unlock()
	if err := d.dir(ctx, dir); err != nil {
		return Info{}, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if it := d.items[p]; it != nil {
		return it.info(), nil
	}
	if l := d.known(dir); l != nil {
		if i, ok := l.entries[name]; ok {
			return i, nil
		}
	}
	return Info{}, ErrNotExist
}

func (d *Drive) list(ctx context.Context, p string) ([]Info, error) {
	if junkPath(p) || !goodPath(p) {
		return nil, ErrNotExist
	}
	if err := d.dir(ctx, p); err != nil {
		return nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	l := d.known(p)
	if l == nil {
		return nil, ErrNotExist
	}
	out := make([]Info, 0, len(l.entries))
	for n, i := range l.entries {
		if d.items[join(p, n)] == nil {
			out = append(out, i)
		}
	}
	for q, it := range d.items {
		if dir, _ := split(q); dir == p {
			out = append(out, it.info())
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// readOnly reports whether p can't be written because of itself or a folder above.
// d.mu is held.
func (d *Drive) readOnly(p string) bool {
	for q := p; q != ""; {
		dir, name := split(q)
		if l := d.known(dir); l != nil && l.entries[name].ReadOnly {
			return true
		}
		q = dir
	}
	return false
}

// mayChange checks what every change needs: a path below a shared folder, a name
// that works everywhere, a folder that can be written.
func (d *Drive) mayChange(p string) error {
	if depth(p) <= 2 {
		return ErrFixed
	}
	if !goodPath(p) {
		return ErrName
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return ErrClosed
	}
	if d.readOnly(p) {
		return ErrReadOnly
	}
	return nil
}

// ---------- changing ----------

func (d *Drive) mkdir(ctx context.Context, p string) error {
	if junkPath(p) {
		return ErrFixed
	}
	if err := d.mayChange(p); err != nil {
		return err
	}
	if _, err := d.stat(ctx, p); err == nil {
		return ErrExist
	} else if !errors.Is(err, ErrNotExist) {
		return err
	}
	i, err := limited(d, ctx, p, opLimit, opLimit, func(ctx context.Context) (Info, error) { return d.fs.Mkdir(ctx, p) })
	dir, name := split(p)
	if err != nil {
		d.suspect(dir)
		return err
	}
	i.Name, i.Dir, i.Size = name, true, 0
	d.mu.Lock()
	d.edit(dir, func(m map[string]Info) { m[name] = i })
	if d.known(p) == nil {
		d.dirs[p] = &listing{at: time.Now(), entries: map[string]Info{}, dirty: true, used: time.Now()}
		poke(d.dirty)
	}
	d.mu.Unlock()
	d.changed(dir)
	return nil
}

// suspect marks a folder as out of date after an owner refused something.
func (d *Drive) suspect(dir string) {
	d.mu.Lock()
	if l := d.known(dir); l != nil {
		l.stale = true
	}
	d.mu.Unlock()
}

// remove puts a file or an empty folder in the owner's trash.
func (d *Drive) remove(ctx context.Context, p string, wantDir bool) error {
	if junkPath(p) {
		return d.junkRemove(p)
	}
	if err := d.mayChange(p); err != nil {
		return err
	}
	i, err := d.stat(ctx, p)
	switch {
	case err != nil:
		return err
	case wantDir && !i.Dir:
		return ErrNotDir
	case !wantDir && i.Dir:
		return ErrIsDir
	}
	if i.Dir {
		return d.removeDir(ctx, p)
	}
	it := d.hold(p)
	if it != nil && it.Base == nil {
		d.discard(it) // never left this computer
		dir, _ := split(p)
		d.changed(dir)
		return nil
	}
	if err := d.removeRemote(ctx, p); err != nil {
		if it != nil && !errors.Is(err, ErrNotExist) {
			d.release(it)
			return err
		} else if it == nil {
			return err
		}
	}
	if it != nil {
		d.discard(it)
	}
	return nil
}

// removeDir removes a folder that is empty. The whole folder goes to the trash in
// one call, so this asks the owner first: a listing from a minute ago isn't enough
// to say that nothing is in it.
func (d *Drive) removeDir(ctx context.Context, p string) error {
	list, err := limited(d, ctx, p, opLimit, opLimit, func(ctx context.Context) ([]Info, error) { return d.fs.List(ctx, p) })
	if err != nil {
		return err
	}
	d.mu.Lock()
	d.applyLocked(p, list)
	full := len(d.known(p).entries) > 0
	for q := range d.items {
		full = full || under(q, p)
	}
	d.mu.Unlock()
	if full {
		return ErrNotEmpty
	}
	return d.removeRemote(ctx, p)
}

func (d *Drive) removeRemote(ctx context.Context, p string) error {
	_, err := limited(d, ctx, p, opLimit, opLimit, func(ctx context.Context) (struct{}, error) { return struct{}{}, d.fs.Remove(ctx, p) })
	dir, name := split(p)
	if err != nil && !errors.Is(err, ErrNotExist) {
		d.suspect(dir)
		return err
	}
	d.mu.Lock()
	d.edit(dir, func(m map[string]Info) {
		if i, ok := m[name]; ok && !i.Dir {
			go d.blocks.drop(fileKey(p, i.Version()))
		}
		delete(m, name)
	})
	d.forgetTree(p)
	d.mu.Unlock()
	d.changed(dir)
	return err
}

// rename moves a file or folder, and like the operating system's rename it replaces
// a file at the new path unless keep is set. The replaced file goes to the owner's
// trash.
func (d *Drive) rename(ctx context.Context, from, to string, keep bool) error {
	if junkPath(from) || junkPath(to) {
		return d.junkRename(from, to)
	}
	if from == to {
		_, err := d.stat(ctx, from)
		return err
	}
	for _, p := range []string{from, to} {
		if err := d.mayChange(p); err != nil {
			return err
		}
	}
	if deviceOf(from) != deviceOf(to) {
		return ErrCrossDevice
	}
	if under(to, from) {
		return ErrName
	}
	src, err := d.stat(ctx, from)
	if err != nil {
		return err
	}
	dst, err := d.stat(ctx, to)
	there := err == nil
	if err != nil && !errors.Is(err, ErrNotExist) {
		return err
	}
	switch {
	case there && keep:
		return ErrExist
	case there && src.Dir && !dst.Dir:
		return ErrNotDir
	case there && !src.Dir && dst.Dir:
		return ErrIsDir
	}

	held := []*item{}
	defer func() {
		for _, it := range held {
			d.release(it)
		}
	}()
	var it, over *item
	if !src.Dir {
		if it = d.hold(from); it != nil {
			held = append(held, it)
		}
		if over = d.hold(to); over != nil {
			held = append(held, over)
		}
	}
	// What the owner has at the new path right now, as far as is known here. After
	// hold, because an upload may just have finished.
	fromDir, fromName := split(from)
	toDir, toName := split(to)
	d.mu.Lock()
	var base *Version
	if l := d.known(toDir); l != nil {
		if i, ok := l.entries[toName]; ok && !i.Dir {
			v := i.Version()
			base = &v
		}
	}
	if over != nil && over.Base != nil {
		base = over.Base
	}
	d.mu.Unlock()

	if it != nil && it.Base == nil {
		// A new file that wasn't sent yet, moved over the old one: the way most
		// programs save. The owner gets one replacement, not three changes.
		if over != nil {
			d.discard(over)
		}
		d.moveItem(it, to, base)
		d.changed(fromDir)
		d.changed(toDir)
		return nil
	}
	if there {
		if dst.Dir {
			if err := d.removeDir(ctx, to); err != nil {
				return err
			}
		} else if over == nil || over.Base != nil {
			if err := d.removeRemote(ctx, to); err != nil && !errors.Is(err, ErrNotExist) {
				return err
			}
		}
	}
	_, err = limited(d, ctx, from, opLimit, opLimit, func(ctx context.Context) (struct{}, error) { return struct{}{}, d.fs.Rename(ctx, from, to) })
	if err != nil {
		d.suspect(fromDir)
		d.suspect(toDir)
		return err
	}
	if over != nil {
		d.discard(over)
	}
	d.mu.Lock()
	moved := src
	d.edit(fromDir, func(m map[string]Info) {
		if i, ok := m[fromName]; ok {
			moved = i
		}
		delete(m, fromName)
	})
	moved.Name = toName
	d.edit(toDir, func(m map[string]Info) { m[toName] = moved })
	if src.Dir {
		d.moveTree(from, to)
	}
	for f := range d.files {
		if under(f.path, from) {
			f.path = to + f.path[len(from):]
		}
	}
	var inside []*item
	for q, o := range d.items {
		if o != it && under(q, from) {
			inside = append(inside, o)
		}
	}
	d.mu.Unlock()
	if it != nil {
		d.moveItem(it, to, it.Base)
	}
	for _, o := range inside { // edits waiting in the folder that moved
		if o = d.hold(o.Path); o != nil {
			d.moveItem(o, to+o.Path[len(from):], o.Base)
			d.release(o)
		}
	}
	d.changed(fromDir)
	d.changed(toDir)
	return nil
}
