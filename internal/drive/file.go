package drive

import (
	"context"
	"errors"
	"io"
	"os"
	"sync"
	"time"
)

// File is an open file: the owner's version through the block cache, or an edit in
// the outbox.
type File struct {
	d     *Drive
	write bool
	junk  *junkFile

	// guarded by Drive.mu
	path   string
	it     *item // set once this handle has written
	closed bool

	mu     sync.Mutex
	ver    Version
	served bool // some of ver was handed out
	spool  *os.File
	spoolD string // which data file spool is
	next   int64  // where a sequential read goes on
	window int64  // blocks to read ahead
}

func isEOF(err error) bool { return errors.Is(err, io.EOF) }

type fetch struct {
	done chan struct{}
	data []byte
	err  error
}

// open opens a file with the flags of os.OpenFile.
func (d *Drive) open(ctx context.Context, p string, flag int) (*File, error) {
	write := flag&(os.O_WRONLY|os.O_RDWR) != 0
	if junkPath(p) {
		return d.junkOpen(p, flag)
	}
	i, err := d.stat(ctx, p)
	exists := err == nil
	switch {
	case exists && i.Dir:
		return nil, ErrIsDir
	case exists && flag&os.O_CREATE != 0 && flag&os.O_EXCL != 0:
		return nil, ErrExist
	case err != nil && (flag&os.O_CREATE == 0 || !errors.Is(err, ErrNotExist)):
		return nil, err
	}
	if write || !exists {
		if err := d.mayChange(p); err != nil {
			return nil, err
		}
	}
	if exists {
		i = d.fresh(ctx, p, i)
	}
	f := &File{d: d, write: write, path: p, ver: i.Version()}
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return nil, ErrClosed
	}
	d.files[f] = struct{}{}
	d.mu.Unlock()
	if !exists || write && flag&os.O_TRUNC != 0 {
		if err := f.edit(ctx, false, flag&os.O_EXCL != 0); err != nil {
			f.Close()
			return nil, err
		}
		if !exists {
			d.changed(dirOf(p))
		}
	}
	return f, nil
}

// fresh asks the owner about a file that is about to be read, if what is known is
// a while old. It doesn't wait long: the old answer is better than none.
func (d *Drive) fresh(ctx context.Context, p string, i Info) Info {
	dir, name := split(p)
	d.mu.Lock()
	l := d.known(dir)
	skip := d.items[p] != nil || l == nil || time.Since(l.at) < refreshAge && !l.stale
	gen := d.gens[dir]
	d.mu.Unlock()
	if skip || !d.online(p) {
		return i
	}
	now, err := limited(d, ctx, p, 1500*time.Millisecond, 1500*time.Millisecond, func(ctx context.Context) (Info, error) { return d.fs.Stat(ctx, p) })
	if err != nil || now.Dir || now.Version() == i.Version() {
		return i
	}
	now.Name = name
	d.mu.Lock()
	if d.gens[dir] == gen {
		d.edit(dir, func(m map[string]Info) { m[name] = now })
	}
	d.mu.Unlock()
	return now
}

// Path is where the file is now: it follows a rename.
func (f *File) Path() string {
	f.d.mu.Lock()
	defer f.d.mu.Unlock()
	return f.path
}

// Size is the size as this handle sees it.
func (f *File) Size() int64 {
	if f.junk != nil {
		return f.junk.info().Size
	}
	f.d.mu.Lock()
	it := f.current()
	if it != nil {
		defer f.d.mu.Unlock()
		return it.Size
	}
	f.d.mu.Unlock()
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ver.Size
}

// current is the edit this handle reads from, if there is one. d.mu is held.
func (f *File) current() *item {
	if f.it != nil {
		return f.it
	}
	return f.d.items[f.path]
}

// ReadAt reads like io.ReaderAt: io.EOF comes with the last bytes or after them.
func (f *File) ReadAt(ctx context.Context, p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, ErrName
	}
	if f.junk != nil {
		return f.junk.readAt(p, off)
	}
	d := f.d
	d.mu.Lock()
	it := f.current()
	data := ""
	var file *os.File
	if it != nil {
		data, file = it.data, it.file
	}
	path := f.path
	d.mu.Unlock()

	f.mu.Lock()
	if it != nil && file == nil && f.spoolD != data {
		if f.spool != nil {
			f.spool.Close()
			f.spool = nil
		}
		s, err := os.Open(data)
		if err == nil {
			f.spool, f.spoolD = s, data
		} else if !errors.Is(err, os.ErrNotExist) {
			f.mu.Unlock()
			return 0, err
		}
	}
	if file == nil {
		file = f.spool
	}
	f.mu.Unlock()
	if file != nil {
		n, err := file.ReadAt(p, off)
		if errors.Is(err, os.ErrClosed) { // its writer finished just now
			return f.ReadAt(ctx, p, off)
		}
		return n, err
	}
	n, err := f.readRemote(ctx, path, p, off)
	if errors.Is(err, ErrChanged) {
		d.suspect(dirOf(path))
		f.mu.Lock()
		retry := !f.served
		f.mu.Unlock()
		if retry { // nothing was read of the old version: go on with the new one
			i, serr := limited(d, ctx, path, firstByte, firstByte, func(ctx context.Context) (Info, error) { return d.fs.Stat(ctx, path) })
			if serr != nil {
				return 0, serr
			}
			f.mu.Lock()
			f.ver = i.Version()
			f.mu.Unlock()
			n, err = f.readRemote(ctx, path, p, off)
		}
	}
	return n, err
}

func dirOf(p string) string { d, _ := split(p); return d }

func (f *File) readRemote(ctx context.Context, path string, p []byte, off int64) (int, error) {
	f.mu.Lock()
	ver := f.ver
	near := off >= f.next-2<<20 && off <= f.next+2<<20 // the kernel's reads arrive a little out of order
	if near && f.next > 0 {
		f.window = min(max(2*f.window, 2), 32)
	} else {
		f.window = 0 // the first read, or one that jumps: programs often want only that
	}
	f.next = off + int64(len(p))
	window := f.window
	f.mu.Unlock()

	if off >= ver.Size {
		return 0, io.EOF
	}
	n := 0
	for n < len(p) && off+int64(n) < ver.Size {
		at := off + int64(n)
		b, err := f.d.block(ctx, path, ver, at/blockSize)
		if err != nil {
			return n, err
		}
		n += copy(p[n:], b[at%blockSize:])
	}
	f.mu.Lock()
	f.served = true
	f.mu.Unlock()
	if window > 0 {
		f.d.readAhead(path, ver, (off+int64(n)-1)/blockSize+1, window)
	}
	if off+int64(n) >= ver.Size {
		return n, io.EOF
	}
	return n, nil
}

// block returns one block of a file, from the cache or its owner.
func (d *Drive) block(ctx context.Context, path string, v Version, idx int64) ([]byte, error) {
	k := blockKey{fileKey(path, v), idx}
	for {
		if b := d.blocks.get(k); b != nil {
			return b, nil
		}
		d.mu.Lock()
		c := d.fetches[k]
		if c == nil {
			d.mu.Unlock()
			if !d.online(path) {
				return nil, ErrOffline
			}
			c = d.fetch(path, v, idx, 1)
			if c == nil {
				continue
			}
		} else {
			d.mu.Unlock()
		}
		select {
		case <-c.done:
			return c.data, c.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// fetch starts reading n blocks from idx on and returns the first. It is nil when
// someone else is already reading that one.
func (d *Drive) fetch(path string, v Version, idx, n int64) *fetch {
	key := fileKey(path, v)
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		c := &fetch{done: make(chan struct{}), err: ErrClosed}
		close(c.done)
		return c
	}
	var run []*fetch
	for i := idx; i < idx+n && i*blockSize < v.Size; i++ {
		k := blockKey{key, i}
		if d.fetches[k] != nil || i > idx && d.blocks.has(k) {
			break
		}
		c := &fetch{done: make(chan struct{})}
		d.fetches[k] = c
		run = append(run, c)
	}
	if len(run) == 0 {
		return nil
	}
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		off := idx * blockSize
		buf := make([]byte, min(int64(len(run))*blockSize, v.Size-off))
		got := 0 // bytes that arrived
		var err error
		for i, c := range run {
			end := min((i+1)*blockSize, len(buf))
			for got < end && err == nil {
				var b []byte
				b, err = d.readOnce(path, v, off+int64(got), len(buf)-got, got == 0)
				got += copy(buf[got:], b)
			}
			k := blockKey{key, idx + int64(i)}
			if got >= end {
				start := i * blockSize
				c.data = buf[start:end:end]
				d.blocks.put(k, c.data)
			} else {
				c.err = err
			}
			d.mu.Lock()
			delete(d.fetches, k)
			d.mu.Unlock()
			close(c.done)
		}
	}()
	return run[0]
}

// readOnce is one question to the owner. The buffer is its own: a call that was
// given up may still write to it.
func (d *Drive) readOnce(path string, v Version, off int64, n int, first bool) ([]byte, error) {
	limit := stallLimit
	if first {
		limit = firstByte
	}
	b, err := limited(d, d.ctx, path, limit, stallLimit, func(ctx context.Context) ([]byte, error) {
		b := make([]byte, n)
		n, err := d.fs.ReadAt(ctx, path, v, b, off)
		if n > 0 {
			return b[:n], nil
		}
		return nil, err
	})
	if err == nil && len(b) == 0 || errors.Is(err, io.EOF) {
		return nil, ErrChanged // shorter than it said
	}
	return b, err
}

// readAhead fetches the blocks a sequential reader needs next.
func (d *Drive) readAhead(path string, v Version, idx, window int64) {
	key := fileKey(path, v)
	const run = 8
	for i := idx; i < idx+window && i*blockSize < v.Size; {
		k := blockKey{key, i}
		d.mu.Lock()
		busy := d.fetches[k] != nil
		d.mu.Unlock()
		if busy || d.blocks.has(k) {
			i++
			continue
		}
		select {
		case d.ahead <- struct{}{}:
		default:
			return // enough on the way
		}
		c := d.fetch(path, v, i, run)
		if c == nil {
			<-d.ahead
			i++
			continue
		}
		go func() { <-c.done; <-d.ahead }()
		i += run
	}
}

// ---------- writing ----------

type keyLock struct {
	mu sync.Mutex
	m  map[string]*keyEntry
}

type keyEntry struct {
	mu sync.Mutex
	n  int
}

func (l *keyLock) lock(k string) func() {
	l.mu.Lock()
	if l.m == nil {
		l.m = map[string]*keyEntry{}
	}
	e := l.m[k]
	if e == nil {
		e = &keyEntry{}
		l.m[k] = e
	}
	e.n++
	l.mu.Unlock()
	e.mu.Lock()
	return func() {
		e.mu.Unlock()
		l.mu.Lock()
		if e.n--; e.n == 0 {
			delete(l.m, k)
		}
		l.mu.Unlock()
	}
}

// edit makes the file one that can be written: a copy in the outbox. With keep the
// copy starts with the present content, which has to be here in full before the
// first change; without, it starts empty.
func (f *File) edit(ctx context.Context, keep, excl bool) error {
	d := f.d
	path := f.Path()
	defer d.paths.lock(path)()
	d.mu.Lock()
	if it := f.it; it != nil {
		d.mu.Unlock()
		return nil
	}
	d.mu.Unlock()

	if it := d.hold(path); it != nil { // an edit that is still here: go on with it
		err := func() error {
			d.mu.Lock()
			defer d.mu.Unlock()
			if excl {
				return ErrExist
			}
			if it.file == nil {
				file, err := os.OpenFile(it.data, os.O_RDWR, 0)
				if err != nil {
					return err
				}
				it.file = file
			}
			if !keep {
				if err := it.file.Truncate(0); err != nil {
					return err
				}
				it.Size, it.Mtime = 0, time.Now().UnixMilli()
			}
			sent := it.Note != nil // then this has to be on the disk before the first change is
			d.unsent(it)
			it.State, it.Error, it.Synced = stDraft, "", false
			it.writers++
			f.it = it
			d.save(it, sent)
			return nil
		}()
		if err != nil {
			d.release(it)
		}
		return err
	}

	var base *Version
	i, err := d.stat(ctx, path)
	if err == nil {
		v := i.Version()
		base = &v
	} else if !errors.Is(err, ErrNotExist) {
		return err
	}
	d.mu.Lock()
	it, err := d.newItem(path, base)
	d.mu.Unlock()
	if err != nil {
		return err
	}
	fail := func(err error) error {
		it.file.Close()
		_ = os.Remove(it.data)
		if isNoSpace(err) {
			return ErrNoSpace
		}
		return err
	}
	if keep && base != nil && base.Size > 0 {
		f.mu.Lock()
		f.ver = *base
		f.mu.Unlock()
		buf := make([]byte, blockSize)
		for off := int64(0); off < base.Size; {
			n, err := f.readRemote(ctx, path, buf, off)
			if n > 0 {
				if _, werr := it.file.WriteAt(buf[:n], off); werr != nil {
					return fail(werr)
				}
				off += int64(n)
			}
			if err != nil && !(errors.Is(err, io.EOF) && off == base.Size) {
				return fail(err)
			}
		}
		it.Size, it.Mtime = base.Size, base.Mtime
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return fail(ErrClosed)
	}
	it.Path = f.path
	if d.items[it.Path] != nil {
		return fail(ErrChanged) // a rename put another edit here meanwhile
	}
	d.items[it.Path] = it
	it.held, it.writers = 1, 1
	f.it = it
	d.save(it, false)
	return nil
}

func (f *File) WriteAt(ctx context.Context, p []byte, off int64) (int, error) {
	if !f.write {
		return 0, ErrReadOnly
	}
	if off < 0 {
		return 0, ErrName
	}
	if f.junk != nil {
		return f.junk.writeAt(p, off)
	}
	if err := f.edit(ctx, true, false); err != nil {
		return 0, err
	}
	f.d.mu.Lock()
	it := f.it
	file := it.file
	f.d.mu.Unlock()
	n, err := file.WriteAt(p, off)
	f.d.mu.Lock()
	it.Size = max(it.Size, off+int64(n))
	it.Mtime = time.Now().UnixMilli()
	f.d.mu.Unlock()
	if isNoSpace(err) {
		err = ErrNoSpace
	}
	return n, err
}

func (f *File) Truncate(ctx context.Context, size int64) error {
	if !f.write {
		return ErrReadOnly
	}
	if size < 0 {
		return ErrName
	}
	if f.junk != nil {
		return f.junk.truncate(size)
	}
	if size == f.Size() {
		return nil
	}
	if err := f.edit(ctx, size > 0, false); err != nil {
		return err
	}
	f.d.mu.Lock()
	defer f.d.mu.Unlock()
	err := f.it.file.Truncate(size)
	if err == nil {
		f.it.Size, f.it.Mtime = size, time.Now().UnixMilli()
	} else if isNoSpace(err) {
		err = ErrNoSpace
	}
	return err
}

// Sync makes what was written safe on this computer.
func (f *File) Sync() error {
	f.d.mu.Lock()
	var file *os.File
	if f.it != nil {
		file = f.it.file
	}
	f.d.mu.Unlock()
	if file == nil {
		return nil
	}
	return file.Sync()
}

// Close ends the handle. The last writer's Close sends the edit on its way.
func (f *File) Close() error {
	if f.junk != nil {
		return nil
	}
	d := f.d
	d.mu.Lock()
	if f.closed {
		d.mu.Unlock()
		return nil
	}
	f.closed = true
	delete(d.files, f)
	it := f.it
	var err error
	dir := ""
	if it != nil {
		it.held--
		if it.writers--; it.writers == 0 {
			err = it.file.Close()
			it.file = nil
			if !it.gone && !d.closed { // else it was parked as it is
				d.queue(it)
			}
		}
		dir, _ = split(it.Path)
	}
	d.mu.Unlock()
	f.mu.Lock()
	if f.spool != nil {
		f.spool.Close()
	}
	f.mu.Unlock()
	if it != nil {
		d.kick()
		d.changed(dir)
	}
	return err
}

// setTime sets the modification time of an edit that is still here. A file that is
// already with its owner keeps the time it has there.
func (d *Drive) setTime(p string, t time.Time) {
	it := d.hold(p)
	if it == nil {
		return
	}
	d.mu.Lock()
	if it.Source == "" {
		it.Mtime = t.UnixMilli()
		d.save(it, it.Synced)
	}
	d.mu.Unlock()
	d.release(it)
}

// truncate changes the length of a file that isn't open.
func (d *Drive) truncate(ctx context.Context, p string, size int64) error {
	flag := os.O_WRONLY
	if size == 0 {
		flag |= os.O_TRUNC
	}
	f, err := d.open(ctx, p, flag)
	if err != nil {
		return err
	}
	err = f.Truncate(ctx, size)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// ---------- junk ----------

// junkFile is a file like .DS_Store: it lives in memory until the drive is turned
// off, so programs that insist on writing it are happy.
type junkFile struct {
	name string
	mu   sync.Mutex
	data []byte
	mod  time.Time
}

const (
	junkMax   = 4 << 20
	junkCount = 2000
)

func (j *junkFile) info() Info {
	j.mu.Lock()
	defer j.mu.Unlock()
	return Info{Name: j.name, Size: int64(len(j.data)), Mtime: j.mod.UnixMilli()}
}

func (j *junkFile) readAt(p []byte, off int64) (int, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if off >= int64(len(j.data)) {
		return 0, io.EOF
	}
	n := copy(p, j.data[off:])
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

func (j *junkFile) truncate(size int64) error {
	if size > junkMax {
		return ErrNoSpace
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if size <= int64(len(j.data)) {
		j.data = j.data[:size:size]
	} else {
		j.data = append(j.data, make([]byte, size-int64(len(j.data)))...)
	}
	j.mod = time.Now()
	return nil
}

func (j *junkFile) writeAt(p []byte, off int64) (int, error) {
	end := off + int64(len(p))
	if end > junkMax {
		return 0, ErrNoSpace
	}
	if j.info().Size < end {
		if err := j.truncate(end); err != nil {
			return 0, err
		}
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	copy(j.data[off:], p)
	j.mod = time.Now()
	return len(p), nil
}

func (d *Drive) junkOpen(p string, flag int) (*File, error) {
	dir, name := split(p)
	if junkPath(dir) {
		return nil, ErrNotExist
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	j := d.junk[p]
	switch {
	case j == nil && flag&os.O_CREATE == 0:
		return nil, ErrNotExist
	case j != nil && flag&os.O_CREATE != 0 && flag&os.O_EXCL != 0:
		return nil, ErrExist
	case j == nil:
		if len(d.junk) >= junkCount {
			for q := range d.junk { // any one will do
				delete(d.junk, q)
				break
			}
		}
		j = &junkFile{name: name, mod: time.Now()}
		d.junk[p] = j
	case flag&os.O_TRUNC != 0:
		_ = j.truncate(0)
	}
	return &File{d: d, junk: j, path: p, write: flag&(os.O_WRONLY|os.O_RDWR) != 0}, nil
}

func (d *Drive) junkStat(p string) (Info, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if j := d.junk[p]; j != nil {
		return j.info(), nil
	}
	return Info{}, ErrNotExist
}

func (d *Drive) junkRemove(p string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.junk[p] == nil {
		return ErrNotExist
	}
	delete(d.junk, p)
	return nil
}

// junkRename moves junk to junk. Between junk and a real name there is nothing
// sensible to do, and doing it wrong could lose a file.
func (d *Drive) junkRename(from, to string) error {
	if !junkPath(from) || !junkPath(to) {
		return ErrName
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	j := d.junk[from]
	if j == nil {
		return ErrNotExist
	}
	delete(d.junk, from)
	_, name := split(to)
	j.mu.Lock()
	j.name = name
	j.mu.Unlock()
	d.junk[to] = j
	return nil
}
