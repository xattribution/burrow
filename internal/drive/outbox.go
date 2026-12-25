package drive

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// The outbox: what was written here and isn't on its owner yet. Each edit is a data
// file with a small JSON file next to it, so it outlives a crash, a restart and a
// damaged cache. An edit leaves the outbox when the owner has it, or when the
// person throws it away.

const (
	settle     = time.Second // programs save in several steps; send the result
	sendAtOnce = 3
	tinyAtOnce = 16 // of these most of the time is spent waiting for answers
	tinySize   = 1 << 20
	maxBackoff = 5 * time.Minute
	fullRetry  = 10 * time.Minute
	awayCheck  = 5 * time.Second
	seedLimit  = 64 << 20
)

const (
	stDraft  = "draft"  // a program is writing it
	stQueued = "queued" // done, on its way
	stFailed = "failed" // needs the person
)

type item struct {
	ID     string   `json:"id"`
	Path   string   `json:"path"`
	Base   *Version `json:"base,omitempty"`   // the version it replaces; nil is a new file
	Tried  *Version `json:"tried,omitempty"`  // what was sent without hearing back
	Source string   `json:"source,omitempty"` // the data, when it isn't in the outbox itself
	Size   int64    `json:"size"`
	Mtime  int64    `json:"mtime"`
	Change int64    `json:"change,omitempty"` // of Source, when it was last read: see changeTime
	State  string   `json:"state"`
	Error  string   `json:"error,omitempty"`
	Since  int64    `json:"since"`
	Synced bool     `json:"synced,omitempty"` // the data is on the disk for certain

	Note json.RawMessage `json:"note,omitempty"` // of the FS, on how far this content was sent

	// the rest is guarded by Drive.mu
	data    string // path of the data file
	file    *os.File
	writers int
	held    int // someone works on it: don't send
	gone    bool
	sending bool // someone in send has it; first it is made safe on this disk
	moving  bool // it is really on its way
	cancel  context.CancelFunc
	done    chan struct{} // closed when sending ends
	sent    int64
	due     time.Time
	tries   int
	again   bool // failed, but worth trying again at due
}

func (it *item) info() Info {
	_, n := split(it.Path)
	return Info{Name: n, Size: it.Size, Mtime: it.Mtime}
}

func (it *item) version() Version { return Version{it.Size, it.Mtime} }

// Outgoing is an edit that its owner doesn't have yet.
type Outgoing struct {
	ID    string `json:"id"`
	Path  string `json:"path"`
	Size  int64  `json:"size"`
	Mtime int64  `json:"mtime"` // milliseconds since 1970
	Sent  int64  `json:"sent"`
	State string `json:"state"` // writing, waiting, sending or failed
	Error string `json:"error,omitempty"`
	File  string `json:"file"` // the data on this computer
	Since int64  `json:"since"`

	change int64 // of File, when it was read
}

func (it *item) public() Outgoing {
	o := Outgoing{ID: it.ID, Path: it.Path, Size: it.Size, Mtime: it.Mtime, Sent: it.sent, Error: it.Error, File: it.data, Since: it.Since, change: it.Change}
	switch {
	case it.State == stFailed:
		o.State = "failed"
	case it.State == stDraft:
		o.State = "writing"
	case it.moving:
		o.State = "sending"
	default:
		o.State = "waiting"
	}
	return o
}

func (d *Drive) outboxDir() string { return filepath.Join(d.opt.Dir, "outbox") }

func (d *Drive) loadOutbox() error {
	dir := d.outboxDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	es, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	owned := map[string]bool{}
	var all []*item
	for _, e := range es {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		it := &item{}
		if err != nil || json.Unmarshal(b, it) != nil || it.ID != id || it.Path == "" {
			continue // its data is found below
		}
		it.data = filepath.Join(dir, id+".data")
		if it.Source != "" {
			it.data = it.Source
		}
		fi, err := os.Stat(it.data)
		if err != nil {
			if it.Source != "" || errors.Is(err, os.ErrNotExist) {
				_ = os.Remove(filepath.Join(dir, e.Name()))
				continue
			}
			return err
		}
		owned[id] = true
		switch {
		case it.Source != "":
		case it.State == stDraft:
			it.State, it.Size = stFailed, fi.Size()
			it.Error = "The app stopped while this file was being written, so it may be incomplete"
		case fi.Size() != it.Size:
			it.State, it.Size = stFailed, fi.Size()
			it.Error = "This computer stopped before the file was stored, so it may be incomplete"
		}
		all = append(all, it)
	}
	for _, e := range es { // data whose description is lost is still someone's work
		id, ok := strings.CutSuffix(e.Name(), ".data")
		if !ok || owned[id] {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		if fi.Size() == 0 {
			_ = os.Remove(filepath.Join(dir, e.Name()))
			continue
		}
		all = append(all, &item{ID: id, Path: "Recovered/Recovered/" + id, Size: fi.Size(), Mtime: fi.ModTime().UnixMilli(), State: stFailed,
			Error: "The app lost track of where this file belongs", Since: fi.ModTime().UnixMilli(), data: filepath.Join(dir, e.Name())})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Since < all[j].Since })
	for _, it := range all {
		for n := 2; d.items[it.Path] != nil; n++ { // can't happen, but a file must not vanish if it does
			it.Path = numbered(it.Path, n)
		}
		d.items[it.Path] = it
	}
	return nil
}

func (d *Drive) sidecar(it *item) string { return filepath.Join(d.outboxDir(), it.ID+".json") }

// save writes the item's description. d.mu is held.
func (d *Drive) save(it *item, sync bool) {
	b, err := json.Marshal(it)
	if err == nil {
		err = writeFile(d.sidecar(it), b, sync)
	}
	if err != nil {
		d.log("drive: the outbox couldn't be written: %v", err)
	}
}

func writeFile(name string, b []byte, sync bool) error {
	f, err := os.CreateTemp(filepath.Dir(name), "tmp-")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil && sync {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), name)
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}

// newItem makes an empty draft at p. d.mu is held.
func (d *Drive) newItem(p string, base *Version) (*item, error) {
	var r [8]byte
	_, _ = rand.Read(r[:])
	now := time.Now().UnixMilli()
	it := &item{ID: fmt.Sprintf("%d-%s", now, hex.EncodeToString(r[:])), Path: p, Base: base, Mtime: now, State: stDraft, Since: now}
	it.data = filepath.Join(d.outboxDir(), it.ID+".data")
	f, err := os.OpenFile(it.data, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if isNoSpace(err) {
			return nil, ErrNoSpace
		}
		return nil, err
	}
	it.file = f
	return it, nil
}

// hold stops an edit at p from being sent and returns it, or nil if there is none:
// also when it was sent just now. The caller must release or discard it.
func (d *Drive) hold(p string) *item {
	for {
		d.mu.Lock()
		it := d.items[p]
		if it == nil {
			d.mu.Unlock()
			return nil
		}
		if !it.sending {
			it.held++
			d.mu.Unlock()
			return it
		}
		done := it.done
		it.cancel()
		d.mu.Unlock()
		<-done
	}
}

func (d *Drive) release(it *item) {
	d.mu.Lock()
	it.held--
	d.mu.Unlock()
	d.kick()
}

// discard forgets an edit and its data.
func (d *Drive) discard(it *item) {
	d.mu.Lock()
	d.dropLocked(it)
	d.mu.Unlock()
}

func (d *Drive) dropLocked(it *item) {
	if it.gone {
		return
	}
	it.gone = true
	d.unsent(it)
	if d.items[it.Path] == it {
		delete(d.items, it.Path)
	}
	_ = os.Remove(d.sidecar(it))
	if it.Source == "" {
		d.removeCopy(it.data)
	}
}

// removeCopy deletes a copy that isn't needed anymore. Windows doesn't delete a file that
// someone still reads, so then it is tried until they are done. What is left when the drive
// closes goes at the next start (loadOutbox).
func (d *Drive) removeCopy(file string) {
	if err := os.Remove(file); err == nil || errors.Is(err, fs.ErrNotExist) {
		return
	}
	go func() {
		for wait := 50 * time.Millisecond; ; wait = min(2*wait, time.Minute) {
			select {
			case <-d.ctx.Done():
				return
			case <-time.After(wait):
			}
			if err := os.Remove(file); err == nil || errors.Is(err, fs.ErrNotExist) {
				return
			}
		}
	}()
}

// unsent forgets how far an edit was sent, because its content changes. d.mu is held.
func (d *Drive) unsent(it *item) {
	note, p := it.Note, it.Path
	it.Note = nil
	f, ok := d.fs.(Forgetter)
	if note == nil || !ok || d.ctx.Err() != nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(d.ctx, opLimit)
		defer cancel()
		if d.online(p) {
			f.Forget(ctx, p, note)
		}
	}()
}

// moveItem gives an edit another path. It is held by the caller.
func (d *Drive) moveItem(it *item, to string, base *Version) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if it.gone {
		return
	}
	if d.items[it.Path] == it {
		delete(d.items, it.Path)
	}
	if deviceOf(to) != deviceOf(it.Path) {
		d.unsent(it)
	}
	for f := range d.files {
		if f.path == it.Path {
			f.path = to
		}
	}
	it.Path, it.Base, it.Tried = to, base, nil
	if it.State == stFailed {
		it.State, it.Error, it.tries = stQueued, "", 0
	}
	it.due = time.Now().Add(settle)
	d.items[to] = it
	d.save(it, it.Synced)
	d.kick()
}

// queue sends a draft on its way once its last writer is done. d.mu is held.
func (d *Drive) queue(it *item) {
	if it.gone {
		return
	}
	d.unsent(it)
	it.State, it.Error, it.tries, it.again, it.Synced = stQueued, "", 0, false, false
	it.due = time.Now().Add(settle)
	d.save(it, false)
	d.kick()
}

// parkDrafts runs at the end: files that are still open are recorded as they are.
func (d *Drive) parkDrafts() {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, it := range d.items {
		if it.file != nil {
			_ = it.file.Sync()
			d.save(it, true)
		}
	}
}

func (d *Drive) kick() {
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

func (d *Drive) sendLoop() {
	defer d.wg.Done()
	pause := time.Duration(0)
	for !wait(d.ctx.Done(), d.wake, pause) {
		d.mu.Lock()
		busy := 0
		pause = -1 // until something is due; what ends or changes wakes this up
		later := func(in time.Duration) {
			if pause < 0 || in < pause {
				pause = max(in, 0)
			}
		}
		var ready []*item
		for _, it := range d.items {
			switch {
			case it.sending:
				busy++
			case it.held > 0 || it.State == stDraft || it.State == stFailed && !it.again:
			case time.Now().Before(it.due):
				later(time.Until(it.due))
			case it.Synced && !d.online(it.Path):
				later(awayCheck) // asking also hurries the connection along
			default:
				ready = append(ready, it)
			}
		}
		sort.Slice(ready, func(i, j int) bool { return ready[i].Since < ready[j].Since })
		for _, it := range ready {
			if busy >= tinyAtOnce {
				break
			}
			if busy >= sendAtOnce && it.Size > tinySize {
				continue
			}
			busy++
			ctx, cancel := context.WithCancel(d.ctx)
			it.sending, it.cancel, it.done, it.sent = true, cancel, make(chan struct{}), 0
			d.wg.Add(1)
			go func() {
				defer d.wg.Done()
				defer cancel()
				d.send(ctx, it)
				d.kick()
			}()
		}
		d.mu.Unlock()
	}
}

// send takes one edit to its owner.
func (d *Drive) send(ctx context.Context, it *item) {
	as, info, err := d.deliver(ctx, it)
	if err == nil && as != "" {
		d.seed(it, as, info)
	}
	dir, name := split(it.Path)

	d.mu.Lock()
	defer close(it.done)
	defer func() { // runs with d.mu free
		d.mu.Lock()
		it.sending, it.moving = false, false
		d.mu.Unlock()
	}()
	if err == nil && as == "" { // only made safe; the device is away
		d.mu.Unlock()
		return
	}
	if err == nil {
		_, asName := split(as)
		info.Name, info.Dir = asName, false
		d.edit(dir, func(m map[string]Info) { m[asName] = info })
		if l := d.known(dir); l != nil && as != it.Path {
			l.stale = true
		}
		out := it.public()
		d.mu.Unlock()
		if as != it.Path {
			d.log("drive: %s changed in two places; the version from here was saved as %s", name, asName)
		}
		if d.hooks.sent != nil {
			// Before the edit leaves the outbox: whoever holds it waits for this, and so
			// sees the file as its owner now has it.
			d.hooks.sent(out, as, info)
		}
		d.discard(it)
		d.changed(dir)
		return
	}
	if ctx.Err() != nil { // someone is changing it again, or the drive is closing
		d.mu.Unlock()
		return
	}
	it.Error = err.Error()
	it.tries++
	it.again = true
	switch {
	case errors.Is(err, errSourceGone):
		d.dropLocked(it)
		d.mu.Unlock()
		d.changed(dir)
		return
	case errors.Is(err, ErrOffline):
		it.tries, it.due = 0, time.Now().Add(settle)
	case errors.Is(err, errSourceMoving):
		it.due = time.Now().Add(min(time.Minute, settle<<min(it.tries, 6)))
	case errors.Is(err, ErrNoSpace):
		it.State, it.due = stFailed, time.Now().Add(fullRetry)
		it.Error = "The disk of that device is full. The app tries again every few minutes"
	case isAny(err, ErrReadOnly, ErrFixed, ErrName, ErrNotDir):
		it.State, it.again = stFailed, false
	case errors.Is(err, ErrNotExist):
		it.State, it.again = stFailed, false
		it.Error = "The folder this file belongs in is gone"
	default:
		it.due = time.Now().Add(min(maxBackoff, time.Second<<min(it.tries, 9)))
	}
	d.save(it, true)
	failed, out := it.State == stFailed, it.public()
	d.mu.Unlock()
	if failed {
		d.log("drive: a file couldn't be sent: %s", out.Error)
		if d.hooks.failed != nil {
			d.hooks.failed(out)
		}
	}
}

var (
	errSourceGone   = errors.New("the file isn't here any more")
	errSourceMoving = errors.New("the file is still being written")
)

// deliver stores the edit on its owner and returns the path it got. An empty path
// without an error means the owner is away and the edit is only safe here.
func (d *Drive) deliver(ctx context.Context, it *item) (string, Info, error) {
	if it.Source != "" {
		if _, err := os.Lstat(it.Source); errors.Is(err, os.ErrNotExist) {
			return "", Info{}, errSourceGone
		}
		if depth(it.Path) <= 2 {
			return "", Info{}, ErrFixed
		}
		if d.hooks.ready != nil {
			if err := d.hooks.ready(it.Source); err != nil {
				return "", Info{}, err
			}
		}
	}
	change := int64(0)
	if it.Source != "" {
		change = changeTime(it.data)
	}
	f, err := os.Open(it.data)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", Info{}, errSourceGone
		}
		return "", Info{}, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", Info{}, err
	}
	d.mu.Lock()
	changed := false // since it was last sent, though its size and time may be the same
	if it.Source != "" {
		if changed = it.Change != change; changed {
			d.unsent(it)
		}
		it.Size, it.Mtime, it.Change = fi.Size(), fi.ModTime().UnixMilli(), change
	}
	size, mtime, synced := it.Size, it.Mtime, it.Synced
	d.mu.Unlock()
	if fi.Size() != size {
		return "", Info{}, errors.New("the file in the outbox is damaged")
	}
	if !synced {
		if it.Source == "" {
			w, err := os.OpenFile(it.data, os.O_RDWR, 0)
			if err != nil {
				return "", Info{}, err
			}
			err = w.Sync()
			w.Close()
			if err != nil {
				return "", Info{}, err
			}
		}
		d.mu.Lock()
		it.Synced = true
		d.save(it, true)
		d.mu.Unlock()
	}
	if !d.online(it.Path) {
		return "", Info{}, nil
	}

	store := func(p string, base *Version) (Info, error) {
		v := Version{size, mtime}
		d.mu.Lock()
		it.Tried, it.sent, it.moving = &v, 0, true
		d.save(it, false)
		d.mu.Unlock()
		type result struct {
			i   Info
			err error
		}
		real := make(chan result, 1)
		r := &sendReader{d: d, it: it, f: f, size: size}
		if it.Source != "" {
			r.check = func() error {
				now, err := os.Stat(it.data)
				if err != nil || now.Size() != size || now.ModTime().UnixMilli() != mtime {
					return errSourceMoving
				}
				if changeTime(it.data) != change {
					d.mu.Lock()
					touched := it.tries >= 3 // something does all the time, and its size and time say it is the same
					if touched {
						it.Change = 0
					}
					d.mu.Unlock()
					if !touched {
						return errSourceMoving
					}
				}
				if d.hooks.ready != nil {
					return d.hooks.ready(it.Source)
				}
				return nil
			}
		}
		i, err := limited(d, ctx, p, time.Minute, 3*time.Minute, func(ctx context.Context) (Info, error) {
			r.ctx = ctx
			var i Info
			var err error
			if base != nil {
				i, err = d.fs.Replace(ctx, p, r, size, time.UnixMilli(mtime), *base)
			} else {
				i, err = d.fs.Create(ctx, p, r, size, time.UnixMilli(mtime))
			}
			real <- result{i, err}
			return i, err
		})
		if err != nil {
			// The call was given up, but it may still get there. Find out, or the
			// next try takes our own file for someone else's.
			select {
			case o := <-real:
				i, err = o.i, o.err
				if err != nil && !d.online(p) {
					err = ErrOffline
				}
			case <-time.After(5 * time.Second):
			}
		}
		if err == nil {
			d.mu.Lock()
			it.Note = nil // it is there; nothing is left to be forgotten
			d.mu.Unlock()
			if i.Version() == (Version{}) {
				i.Size, i.Mtime = size, mtime
			}
		}
		return i, err
	}
	look := func(p string) (Info, error) {
		return limited(d, ctx, p, opLimit, opLimit, func(ctx context.Context) (Info, error) { return d.fs.Stat(ctx, p) })
	}

	d.mu.Lock()
	base, tried := it.Base, it.Tried
	d.mu.Unlock()
	mine := Version{size, mtime}
	for try := 0; try < 4; try++ {
		i, err := store(it.Path, base)
		if err == nil {
			return it.Path, i, nil
		}
		if !isAny(err, ErrExist, ErrChanged, ErrIsDir) && !(errors.Is(err, ErrNotExist) && base != nil) {
			return "", Info{}, err
		}
		cur, serr := look(it.Path)
		switch {
		case errors.Is(serr, ErrNotExist):
			base = nil // deleted there: the edit brings the file back
			continue
		case serr != nil:
			return "", Info{}, serr
		case !cur.Dir && cur.Version() == mine && !(changed && tried != nil):
			return it.Path, cur, nil // an earlier try got there
		case !cur.Dir && tried != nil && cur.Version() == *tried:
			v := *tried // an earlier state of this same edit
			base, tried = &v, nil
			continue
		}
		break
	}
	// Someone else changed it: both versions stay.
	dir, name := split(it.Path)
	for n := 1; n < 100; n++ {
		p := join(dir, fromName(name, d.opt.DeviceName, n))
		i, err := store(p, nil)
		if errors.Is(err, ErrExist) {
			if cur, serr := look(p); serr == nil && cur.Version() == mine {
				return p, cur, nil
			}
			continue
		}
		return p, i, err
	}
	return "", Info{}, ErrExist
}

// fromName is "report (from Laptop).docx".
func fromName(name, device string, n int) string {
	device = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`/\:*?"<>|`, r) {
			return '-'
		}
		return r
	}, device)
	if device == "" {
		device = "another device"
	}
	tag := " (from " + device + ")"
	if n > 1 {
		tag = fmt.Sprintf(" (from %s %d)", device, n)
	}
	return tagged(name, tag)
}

func numbered(p string, n int) string {
	dir, name := split(p)
	return join(dir, tagged(name, fmt.Sprintf(" (%d)", n)))
}

func tagged(name, tag string) string {
	ext := path.Ext(name)
	stem := name[:len(name)-len(ext)]
	if stem == "" || len(ext) > 20 {
		stem, ext = name, ""
	}
	for len(stem)+len(tag)+len(ext) > 255 && len(stem) > 1 {
		r := []rune(stem)
		stem = string(r[:len(r)-1])
	}
	return stem + tag + ext
}

// sendReader reads an edit for its owner and keeps count. It is a Source.
type sendReader struct {
	d         *Drive
	it        *item
	ctx       context.Context
	f         io.ReaderAt
	off, size int64
	check     func() error // before the last byte is handed out
}

func (r *sendReader) Read(p []byte) (int, error) {
	n, err := r.read(p)
	if err != nil && err != io.EOF && r.ctx.Err() == nil {
		err = &sourceError{err}
	}
	return n, err
}

func (r *sendReader) read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	Progress(r.ctx)
	left := r.size - r.off
	if left == 0 {
		if r.check != nil {
			if err := r.check(); err != nil {
				return 0, err
			}
		}
		return 0, io.EOF
	}
	if int64(len(p)) > left {
		p = p[:left]
	}
	n, err := r.f.ReadAt(p, r.off)
	if int64(n) == left && r.check != nil {
		// An owner that knows the size may never ask for the end.
		if cerr := r.check(); cerr != nil {
			return 0, cerr
		}
	}
	r.off += int64(n)
	if err == io.EOF && r.off < r.size {
		err = io.ErrUnexpectedEOF
	} else if err == io.EOF {
		err = nil
	}
	r.count()
	return n, err
}

func (r *sendReader) count() {
	r.d.mu.Lock()
	if r.ctx.Err() == nil {
		r.it.sent = r.off
	}
	r.d.mu.Unlock()
}

func (r *sendReader) Seek(off int64, whence int) (int64, error) {
	switch whence {
	case io.SeekCurrent:
		off += r.off
	case io.SeekEnd:
		off += r.size
	}
	if off < 0 || off > r.size {
		return 0, errors.New("outside of the file")
	}
	r.off = off
	r.count()
	return off, nil
}

func (r *sendReader) Note() []byte {
	r.d.mu.Lock()
	defer r.d.mu.Unlock()
	return r.it.Note
}

func (r *sendReader) Keep(note []byte) {
	r.d.mu.Lock()
	defer r.d.mu.Unlock()
	if r.ctx.Err() != nil || r.it.gone { // given up, and the content may be another one by now
		return
	}
	r.it.Note = note
	r.d.save(r.it, false)
}

// seed puts what was just sent in the block cache: it is often opened again.
func (d *Drive) seed(it *item, as string, i Info) {
	if it.Source != "" || i.Size != it.Size || i.Size > seedLimit || i.Size > d.opt.CacheLimit/4 {
		return
	}
	f, err := os.Open(it.data)
	if err != nil {
		return
	}
	defer f.Close()
	key := fileKey(as, i.Version())
	for idx := int64(0); idx*blockSize < i.Size; idx++ {
		b := make([]byte, min(blockSize, i.Size-idx*blockSize))
		if _, err := io.ReadFull(f, b); err != nil {
			return
		}
		d.blocks.put(blockKey{key, idx}, b)
	}
}

// onItsWay reports whether source, as it is, waits to be sent to p.
func (d *Drive) onItsWay(p, source string, v Version) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	it := d.items[p]
	return it != nil && it.Source == source && it.State == stQueued && it.version() == v
}

// sendFile queues a file that already lies on this computer: on Windows the folder
// itself holds the edits. base says what the file replaces; it is asked once nothing
// at p is on its way any more.
func (d *Drive) sendFile(p, source string, base func() *Version) error {
	fi, err := os.Stat(source)
	if err != nil {
		return err
	}
	if d.onItsWay(p, source, Version{fi.Size(), fi.ModTime().UnixMilli()}) {
		return nil
	}
	if it := d.hold(p); it != nil {
		defer d.release(it)
		if it.Source == source {
			d.mu.Lock()
			defer d.mu.Unlock()
			it.Size, it.Mtime = fi.Size(), fi.ModTime().UnixMilli()
			d.queue(it)
			return nil
		}
		d.discard(it)
	}
	replaces := base()
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return ErrClosed
	}
	it, err := d.newItem(p, replaces)
	if err != nil {
		return err
	}
	it.file.Close()
	d.removeCopy(it.data)
	it.file, it.data, it.Source = nil, source, source
	it.Size, it.Mtime = fi.Size(), fi.ModTime().UnixMilli()
	d.items[p] = it
	d.queue(it)
	return nil
}

// ---------- for the person ----------

// outgoing lists the outbox, oldest first.
func (d *Drive) outgoing() []Outgoing {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := []Outgoing{}
	for _, it := range d.items {
		out = append(out, it.public())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Since < out[j].Since })
	return out
}

func (d *Drive) byID(id string) *item {
	d.mu.Lock()
	var p string
	for q, it := range d.items {
		if it.ID == id {
			p = q
		}
	}
	d.mu.Unlock()
	if p == "" {
		return nil
	}
	if it := d.hold(p); it != nil {
		if it.ID == id {
			return it
		}
		d.release(it)
	}
	return nil
}

func (d *Drive) retry(id string) error {
	it := d.byID(id)
	if it == nil {
		return ErrNotExist
	}
	d.mu.Lock()
	if it.writers == 0 {
		it.State, it.Error, it.tries, it.due = stQueued, "", 0, time.Now()
		d.save(it, true)
	}
	d.mu.Unlock()
	d.release(it)
	return nil
}

// saveTo copies an edit to a file on this computer and takes it out of the outbox.
func (d *Drive) saveTo(id, file string) error {
	it := d.byID(id)
	if it == nil {
		return ErrNotExist
	}
	defer d.release(it)
	d.mu.Lock()
	writing, mtime := it.writers > 0, it.Mtime
	d.mu.Unlock()
	if writing {
		return errSourceMoving
	}
	src, err := os.Open(it.data)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, src)
	if err == nil {
		err = dst.Sync()
	}
	if cerr := dst.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(file)
		return err
	}
	t := time.UnixMilli(mtime)
	_ = os.Chtimes(file, t, t)
	d.discard(it)
	dir, _ := split(it.Path)
	d.changed(dir)
	return nil
}

func (d *Drive) throwAway(id string) error {
	it := d.byID(id)
	if it == nil {
		return ErrNotExist
	}
	d.discard(it)
	d.release(it)
	dir, _ := split(it.Path)
	d.changed(dir)
	return nil
}

// drain waits until everything that can be sent now was sent, or ctx ends.
func (d *Drive) drain(ctx context.Context) {
	for {
		busy := false
		d.mu.Lock()
		for _, it := range d.items {
			busy = busy || it.sending || it.State == stQueued && d.online(it.Path) && it.tries < 2
		}
		d.mu.Unlock()
		if !busy {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(50 * time.Millisecond):
		}
	}
}
