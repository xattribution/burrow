//go:build amd64 || arm64

package drive

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"burrow/internal/drive/cloudfiles"
	"burrow/internal/product"

	"golang.org/x/sys/windows"
)

// Windows: the Cloud Files API, the way OneDrive does it. The drive is a real folder
// whose files are placeholders: Windows keeps their names and sizes and asks for the
// bytes when a program reads them. So here the folder itself is the outbox: what a
// program writes lies in it as a normal file until its owner has it.
//
// Three things run side by side: Windows' questions and announcements (the Provider
// methods), a watch on the folder that finds new and changed files (look), and what
// other devices change (refreshFolder). The last two share one worker.

// NewMounter returns this system's way to show a drive.
func NewMounter() Mounter { return &mounter{make: func() adapter { return newCloud() }} }

type cloudAdapter struct {
	seqMu sync.Mutex
	seq   map[string]*sequence // by path: who reads from front to back
	cloudfiles.NopProvider
	d    *Drive
	root string
	id   string
	conn *cloudfiles.Conn
	ctx  context.Context
	stop context.CancelFunc
	wg   sync.WaitGroup
	jobs *jobQueue
	pins *pins
	tree sync.Mutex // one goroutine at a time changes the folder
	// Left by earlier versions, and put right at the first start. Under tree.
	old  bool // files here may not fit, see cloudID
	icon bool // files may have an icon of ours in the Status column
	bad  int  // files that were in use; the next start looks again

	mu    sync.Mutex
	known map[string]map[string]cloudEntry // by lower-case local folder and name
	quiet map[string]time.Time             // paths we change ourselves, until when
	still map[string]time.Time             // folders a program is changing right now, until when
	waits map[string]*waiting              // jobs that couldn't be done, by kind and path
	unfit map[string]unfit                 // files their owner has, but Windows couldn't be told
}

// waiting is a job that is tried again later and later, or when a device is back.
type waiting struct {
	kind, path string
	due        time.Time
	tries      int
}

type unfit struct {
	id     cloudID
	change int64
}

// cloudEntry is what stands behind a local name.
type cloudEntry struct {
	real string // the name on its device
	ver  Version
}

// cloudID is stored in each placeholder and comes back with every question.
//
//go:embed drive.ico
var driveIcon []byte

type cloudID struct {
	Real  string `json:"n"`
	Local string `json:"l"`
	Version
	// The file on this disk when it was last the same as that version. Windows' own
	// mark for that can't be trusted alone: a program may save again in the moment
	// between sending a file and marking it.
	HereSize  int64 `json:"hs"`
	HereMtime int64 `json:"hm"`
	// Windows knows the size of that version. It only knows what it was told: a file that
	// grew here, was sent, and had its space freed came back with nothing but zeros where
	// it had grown. Without this mark it has to be told before that can happen.
	Fits bool `json:"f,omitempty"`
}

// edited reports whether the file at hand isn't what its owner has.
func edited(size, mtime int64, st cloudfiles.State) bool {
	if !st.Placeholder || !st.InSync {
		return true
	}
	id, ok := parseID(st.Identity)
	return ok && (size != id.HereSize || mtime != id.HereMtime)
}

func editedInfo(fi os.FileInfo, st cloudfiles.State) bool {
	return edited(fi.Size(), fi.ModTime().UnixMilli(), st)
}

// untouched is asked with the file to itself, right before it is replaced or deleted.
func untouched(size, mtime int64, st cloudfiles.State) bool { return !edited(size, mtime, st) }

func newCloud() *cloudAdapter {
	a := &cloudAdapter{jobs: newJobQueue(), known: map[string]map[string]cloudEntry{}, quiet: map[string]time.Time{}, still: map[string]time.Time{}, waits: map[string]*waiting{}, unfit: map[string]unfit{}}
	a.pins = newPins(a)
	return a
}

func (a *cloudAdapter) available() error {
	if err := cloudfiles.Supported(); err != nil {
		return errors.New("the drive needs Windows 10 version 1709 or later")
	}
	return nil
}

func (a *cloudAdapter) hooks() hooks {
	return hooks{sent: a.sent, ready: a.ready, back: a.back, changed: func(p string) {
		if depth(p) <= 1 {
			a.job(jobScan, p, 0)
			a.back(p)
		} else {
			a.job(jobRefresh, p, 100*time.Millisecond)
		}
	}}
}

// back is told when a device may be there again: what waits for it goes on.
func (a *cloudAdapter) back(string) {
	a.pins.marks.again()
	a.pins.downs.again()
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, w := range a.waits {
		w.due = time.Now()
		a.job(w.kind, w.path, 0)
	}
}

// later puts a job in again that couldn't be done, and reports whether that is new.
func (a *cloudAdapter) later(kind, path string, first, most time.Duration) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	key := kind + ":" + low(path)
	w := a.waits[key]
	if w == nil {
		w = &waiting{kind: kind, path: path}
		a.waits[key] = w
	}
	in := min(most, first<<min(w.tries, 12))
	w.due = time.Now().Add(in)
	w.tries++
	a.job(kind, path, in)
	return w.tries == 1
}

// waitsFor is how long until a job is tried again.
func (a *cloudAdapter) waitsFor(kind, path string) time.Duration {
	a.mu.Lock()
	defer a.mu.Unlock()
	if w := a.waits[kind+":"+low(path)]; w != nil {
		return time.Until(w.due)
	}
	return 0
}

// done forgets that a job had to wait.
func (a *cloudAdapter) done(kind, path string) {
	a.mu.Lock()
	delete(a.waits, kind+":"+low(path))
	a.mu.Unlock()
}

func (a *cloudAdapter) flush() {
	// Files saved in the last second aren't in the outbox yet.
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end) && a.jobs.soon(); time.Sleep(50 * time.Millisecond) {
	}
}

func (a *cloudAdapter) marker() string { return filepath.Join(a.d.opt.Dir, "drive-folder") }

func (a *cloudAdapter) attach(ctx context.Context, d *Drive, path string, lost func(error)) error {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return fmt.Errorf("the folder for the drive can't be made: %w", err)
	}
	path = cloudfiles.LongName(path)
	a.d, a.root = d, path
	if kind, err := cloudfiles.FileSystem(path); err == nil && kind != "NTFS" {
		return fmt.Errorf("the drive needs a disk formatted as NTFS, and %s is on %s", path, kind)
	}
	sid, err := cloudfiles.UserSID()
	if err != nil {
		return fmt.Errorf("the drive can't be set up: %w", err)
	}
	h := sha256.Sum256([]byte(strings.ToLower(path)))
	if a.id, err = cloudfiles.RootID(product.Name, sid, hex.EncodeToString(h[:6])); err != nil {
		return err
	}
	// A folder with files in it is only ours if we said so ourselves the last time.
	mine, _ := os.ReadFile(a.marker())
	if string(mine) != path {
		es, err := os.ReadDir(path)
		if err != nil {
			return fmt.Errorf("the folder for the drive can't be used: %w", err)
		}
		if len(es) > 0 {
			return fmt.Errorf("there are already files in %s. Move or rename that folder, then turn the drive on again", path)
		}
		if err := writeFile(a.marker(), []byte(path), true); err != nil {
			return err
		}
	}
	icon := d.opt.Icon
	if icon == "" { // without one Windows shows a cloud there, like another company's
		icon = filepath.Join(d.opt.Dir, "drive.ico")
		if err := writeFile(icon, driveIcon, false); err != nil {
			icon = ""
		}
	}
	if icon != "" && !strings.Contains(filepath.Base(icon), ",") {
		icon += ",0"
	}
	r := cloudfiles.SyncRoot{ID: a.id, Path: path, DisplayName: product.Name, Icon: icon, Version: "1", AutoDehydrate: true}
	if err := cloudfiles.Register(r); err != nil {
		d.log("drive: Explorer didn't take the drive, so it is only a folder: %v", err)
		if lerr := cloudfiles.RegisterLowLevel(r); lerr != nil {
			return fmt.Errorf("Windows didn't take the drive: %w", errors.Join(err, lerr))
		}
	}
	a.ctx, a.stop = context.WithCancel(context.Background())
	trace := os.Getenv("BURROW_DRIVE_TRACE") != ""
	a.conn, err = cloudfiles.Connect(path, a, cloudfiles.ConnectOptions{Block: 1 << 20, Log: func(event string, kv ...any) {
		if trace || strings.HasSuffix(event, "_failed") || strings.HasSuffix(event, "_refused") || event == "panic" {
			d.log("drive: cloud files: %s %v", event, kv)
		}
	}})
	if err != nil {
		a.stop()
		a.unregister()
		return fmt.Errorf("the drive can't be shown: %w", err)
	}
	if b, err := os.ReadFile(a.pinning()); err == nil { // it ended in the middle of renew
		if a.inRoot(string(b)) {
			_ = cloudfiles.SetPin(string(b), cloudfiles.PinPinned, false)
		}
		_ = os.Remove(a.pinning())
	}
	_, err = os.Stat(a.fitted())
	a.old = err != nil
	_, err = os.Stat(filepath.Join(d.opt.Dir, "marks.json"))
	a.icon = err == nil
	a.wg.Add(4)
	go func() { defer a.wg.Done(); a.pins.marks.run(a.ctx, d.log, a.pins.tend) }()
	go func() { defer a.wg.Done(); a.pins.downs.run(a.ctx, d.log, a.pins.bring) }()
	watched := make(chan struct{})
	go func() {
		defer a.wg.Done()
		var once sync.Once
		for a.ctx.Err() == nil {
			on := false
			err := cloudfiles.WatchTree(a.ctx, path, func() {
				on = true
				a.job(jobScan, "", 0) // what changed while nobody watched
				once.Do(func() { close(watched) })
			}, func(p string) { a.job(jobLook, p, time.Second) })
			if a.ctx.Err() != nil {
				return
			}
			d.log("drive: the watch on the folder stopped: %v", err)
			if _, serr := os.Stat(path); serr != nil {
				lost(serr)
				return
			}
			if !on { // then this is all there is
				a.job(jobScan, "", 0)
			}
			time.Sleep(time.Second)
		}
	}()
	go a.work()
	// From here on people save files in it, and each of those has to be noticed.
	select {
	case <-watched:
	case <-time.After(10 * time.Second):
		d.log("drive: the watch on the folder takes long to begin")
	case <-ctx.Done():
	}
	return nil
}

// fitted is there once every file in the drive is known to fit, see cloudID.
func (a *cloudAdapter) fitted() string { return filepath.Join(a.d.opt.Dir, "fitted") }

// pinning names the file whose pin is off for a moment, see renew.
func (a *cloudAdapter) pinning() string { return filepath.Join(a.d.opt.Dir, "pinning") }

func (a *cloudAdapter) unregister() {
	if err := cloudfiles.Unregister(a.id); err != nil {
		a.d.log("drive: %v", err)
	}
	_ = cloudfiles.UnregisterLowLevel(a.root) // only there if Register had failed
}

func (a *cloudAdapter) detach(ctx context.Context, keep bool) error {
	a.stop()
	if err := a.conn.Close(); err != nil { // also ends what is on its way
		a.d.log("drive: %v", err)
	}
	a.wg.Wait()
	if keep {
		return nil
	}
	stay, err := cloudfiles.Release(a.root, junkName, editedInfo)
	if err != nil {
		a.d.log("drive: %v", err)
	}
	a.unregister()
	if len(stay) == 0 {
		if err = os.Remove(a.root); err == nil || errors.Is(err, os.ErrNotExist) {
			_ = os.Remove(a.marker())
			return nil
		}
		return fmt.Errorf("%w: %v", errLeftBehind, err)
	}
	// The marker stays with them: the next time the drive is on, they are sent.
	files := "files that weren't sent yet are"
	if len(stay) == 1 {
		files = "file that wasn't sent yet is"
	}
	return fmt.Errorf("%w: %d %s still in %s", errLeftBehind, len(stay), files, a.root)
}

// ---------- names ----------

func (a *cloudAdapter) inRoot(p string) bool {
	return low(p) == low(a.root) || strings.HasPrefix(low(p), low(a.root)+`\`)
}

// remoteOf is the path on its device behind a local path.
func (a *cloudAdapter) remoteOf(local string) string {
	if len(local) <= len(a.root) {
		return ""
	}
	out, cur := "", a.root
	for _, part := range strings.Split(strings.Trim(local[len(a.root):], `\`), `\`) {
		cur += `\` + part
		e, ok := a.entry(cur)
		if !ok {
			e.real = part
			if st, err := cloudfiles.GetState(cur); err == nil && st.Placeholder {
				if id, ok := parseID(st.Identity); ok && strings.EqualFold(id.Local, part) {
					e = cloudEntry{id.Real, id.Version}
					a.remember(cur, e)
				}
			}
		}
		out = join(out, e.real)
	}
	return out
}

func (a *cloudAdapter) entry(local string) (cloudEntry, bool) {
	dir, name := filepath.Split(low(local))
	a.mu.Lock()
	defer a.mu.Unlock()
	e, ok := a.known[dir][name]
	return e, ok
}

func (a *cloudAdapter) remember(local string, e cloudEntry) {
	dir, name := filepath.Split(low(local))
	a.mu.Lock()
	if a.known[dir] == nil {
		a.known[dir] = map[string]cloudEntry{}
	}
	a.known[dir][name] = e
	a.mu.Unlock()
}

func (a *cloudAdapter) forget(local string) { a.moveKnown(local, "") }

// moveKnown gives what is known of a path and all below it another place, or none.
func (a *cloudAdapter) moveKnown(from, to string) {
	from, to = low(from), low(to)
	dir, name := filepath.Split(from)
	a.mu.Lock()
	defer a.mu.Unlock()
	if e, ok := a.known[dir][name]; ok {
		if delete(a.known[dir], name); len(a.known[dir]) == 0 {
			delete(a.known, dir)
		}
		if to != "" {
			dir, name := filepath.Split(to)
			if a.known[dir] == nil {
				a.known[dir] = map[string]cloudEntry{}
			}
			a.known[dir][name] = e
		}
	}
	next := map[string]map[string]cloudEntry{}
	for d, names := range a.known {
		if strings.HasPrefix(d, from+`\`) {
			delete(a.known, d)
			if to != "" {
				next[to+d[len(from):]] = names
			}
		}
	}
	maps.Copy(a.known, next)
}

// localOf is the other direction. It is empty for a folder that isn't known here.
func (a *cloudAdapter) localOf(p string) string {
	out := a.root
	if p == "" {
		return out
	}
	dir := ""
	for _, part := range strings.Split(p, "/") {
		found := ""
		for w, i := range winNames(a.snapshot(dir)) {
			if i.Name == part {
				found = w
				break
			}
		}
		if found == "" {
			return ""
		}
		out, dir = out+`\`+found, join(dir, part)
	}
	return out
}

// snapshot is what is known of a remote folder, without edits on their way.
func (a *cloudAdapter) snapshot(p string) []Info {
	a.d.mu.Lock()
	defer a.d.mu.Unlock()
	l := a.d.known(p)
	if l == nil {
		return nil
	}
	out := make([]Info, 0, len(l.entries))
	for _, i := range l.entries {
		out = append(out, i)
	}
	return out
}

func parseID(b []byte) (id cloudID, ok bool) {
	return id, json.Unmarshal(b, &id) == nil && id.Real != ""
}

func identity(local string, i Info, here Version) []byte {
	b, _ := json.Marshal(cloudID{Real: i.Name, Local: local, Version: i.Version(), HereSize: here.Size, HereMtime: here.Mtime, Fits: true})
	return b
}

func placeholder(local string, i Info) cloudfiles.Placeholder {
	return cloudfiles.Placeholder{Name: local, Dir: i.Dir, Size: i.Size, Modified: i.ModTime(), Identity: identity(local, i, i.Version()), ReadOnly: i.ReadOnly && !i.Dir}
}

// ---------- our own changes, and others' ----------

// silently marks a path we are about to change, so that Windows telling us about it
// doesn't change it on its device too.
func (a *cloudAdapter) silently(p string, f func() error) error {
	a.mu.Lock()
	if len(a.quiet) > 100 {
		maps.DeleteFunc(a.quiet, func(_ string, t time.Time) bool { return time.Now().After(t) })
	}
	a.quiet[low(p)] = time.Now().Add(time.Minute)
	a.mu.Unlock()
	err := f()
	a.mu.Lock()
	a.quiet[low(p)] = time.Now().Add(2 * time.Second) // the announcement may come late
	a.mu.Unlock()
	return err
}

func (a *cloudAdapter) ours(p string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	t, ok := a.quiet[low(p)]
	if ok && time.Now().After(t) {
		delete(a.quiet, low(p))
		return false
	}
	return ok
}

// pause keeps the worker away from a folder while a program renames or deletes in
// it: the owner already has the change and the disk doesn't yet.
func (a *cloudAdapter) pause(p string, d time.Duration) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if d == 0 {
		delete(a.still, low(filepath.Dir(p)))
		return
	}
	if len(a.still) > 100 {
		maps.DeleteFunc(a.still, func(_ string, t time.Time) bool { return time.Now().After(t) })
	}
	a.still[low(filepath.Dir(p))] = time.Now().Add(d)
}

func (a *cloudAdapter) paused(dir string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return time.Now().Before(a.still[low(dir)])
}

// ---------- Windows asks ----------

func cloudErr(err error) error {
	switch {
	case err == nil:
		return nil
	case isAny(err, ErrOffline, ErrTimeout):
		return &cloudfiles.StatusError{Status: cloudfiles.StatusNetworkUnavailable, Err: err}
	case errors.Is(err, context.Canceled):
		return &cloudfiles.StatusError{Status: cloudfiles.StatusRequestAborted, Err: err}
	case isAny(err, ErrReadOnly, ErrFixed):
		return &cloudfiles.StatusError{Status: cloudfiles.StatusAccessDenied, Err: err}
	}
	return err
}

func (a *cloudAdapter) FetchPlaceholders(ctx context.Context, req *cloudfiles.Request) ([]cloudfiles.Placeholder, error) {
	p := a.remoteOf(req.Path)
	if err := a.d.dir(ctx, p); err != nil {
		a.d.log("drive: %q can't be listed (online: %v): %s", p, a.d.online(p), Why(err))
		return nil, cloudErr(err)
	}
	var out []cloudfiles.Placeholder
	for w, i := range winNames(a.snapshot(p)) {
		a.remember(req.Path+`\`+w, cloudEntry{i.Name, i.Version()})
		out = append(out, placeholder(w, i))
	}
	a.pins.marks.add(req.Path, time.Second, true, everything)
	return out, nil
}

// Widen sends whole blocks, since those are what is fetched from the other device,
// and more and more ahead of a program that reads a file from front to back.
func (a *cloudAdapter) Widen(req *cloudfiles.Request, off, length int64) int64 {
	a.seqMu.Lock()
	defer a.seqMu.Unlock()
	if a.seq == nil || len(a.seq) > 1000 {
		a.seq = map[string]*sequence{}
	}
	s := a.seq[req.Path]
	if s == nil {
		s = &sequence{}
		a.seq[req.Path] = s
	}
	return s.widen(off, length)
}

func (a *cloudAdapter) FetchData(ctx context.Context, req *cloudfiles.Request, off, length int64, w *cloudfiles.DataWriter) error {
	id, ok := parseID(req.Identity)
	if !ok {
		return errors.New("a placeholder without an identity")
	}
	a.pins.opening(req.Path)
	p := a.remoteOf(req.Path)
	// Exactly the version the placeholder stands for, and from its device: an edit
	// of this file that waits to be sent is the very file Windows is filling.
	f := &File{d: a.d, path: p, ver: id.Version}
	if length > blockSize {
		a.d.readAhead(p, id.Version, off/blockSize, (length+blockSize-1)/blockSize)
	}
	buf := make([]byte, min(length, blockSize))
	for left := length; left > 0; {
		n, err := f.readRemote(ctx, p, buf[:min(left, blockSize)], off)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return werr
			}
			off += int64(n)
			left -= int64(n)
		}
		if err != nil && !(isEOF(err) && left == 0) {
			if isAny(err, ErrOffline, ErrTimeout) {
				a.pins.noAnswer(deviceOf(p))
			}
			if isAny(err, ErrChanged, ErrNotExist) || isEOF(err) {
				dir, _ := split(p)
				a.d.suspect(dir)
				a.d.refresh(dir) // the placeholder is put right behind this
			}
			return cloudErr(err)
		}
	}
	return nil
}

func (a *cloudAdapter) Delete(ctx context.Context, req *cloudfiles.Request, info cloudfiles.DeleteInfo) error {
	if info.Undelete || a.ours(req.Path) || len(req.Identity) == 0 && a.inRoot(req.Path) && low(req.Path) != low(a.root) {
		return nil // the last: a file that was never sent
	}
	a.pause(req.Path, 5*time.Second)
	err := a.d.remove(ctx, a.remoteOf(req.Path), info.Dir)
	if err != nil && !errors.Is(err, ErrNotExist) {
		a.pause(req.Path, 0)
		return err
	}
	return nil
}

func (a *cloudAdapter) Deleted(req *cloudfiles.Request, _ cloudfiles.DeleteInfo) {
	a.forget(req.Path)
	a.pause(req.Path, 0)
}

func (a *cloudAdapter) Rename(ctx context.Context, req *cloudfiles.Request, info cloudfiles.RenameInfo) error {
	if a.ours(req.Path) || !info.SourceInScope || len(req.Identity) == 0 {
		return nil // the last: a file that was never sent
	}
	from := a.remoteOf(req.Path)
	if depth(from) <= 2 {
		return ErrFixed
	}
	a.pause(req.Path, 5*time.Second)
	err := func() error {
		if !info.TargetInScope {
			// Out of the drive. Into the Recycle Bin is a delete, and the file is in its
			// owner's trash too. Anywhere else the person wants the bytes, so they have to
			// be here first.
			if !strings.Contains(low(info.Target), `\$recycle.bin\`) {
				if err := a.allHere(req.Path, info.Dir); err != nil {
					return err
				}
			}
			err := a.d.mayChange(from)
			if err == nil {
				if it := a.d.hold(from); it != nil {
					a.d.discard(it)
				}
				err = a.d.removeRemote(ctx, from)
			}
			if errors.Is(err, ErrNotExist) {
				return nil
			}
			return err
		}
		a.pause(info.Target, 5*time.Second)
		dir, name := filepath.Split(info.Target)
		return a.d.rename(ctx, from, join(a.remoteOf(strings.TrimRight(dir, `\`)), name), false)
	}()
	if err != nil {
		a.pause(req.Path, 0)
		a.pause(info.Target, 0)
	}
	return err
}

// allHere makes sure every byte of a file is on this disk. A folder is only checked:
// bringing one here could take longer than Windows waits for an answer.
func (a *cloudAdapter) allHere(p string, dir bool) error {
	st, err := cloudfiles.GetState(p)
	if err != nil {
		return err
	}
	if !dir {
		if st.Partial {
			return cloudfiles.Hydrate(p, nil)
		}
		return nil
	}
	if st.Partial {
		return errors.New("the folder isn't on this computer yet")
	}
	es, err := os.ReadDir(p)
	if err != nil {
		return err
	}
	for _, e := range es {
		q := filepath.Join(p, e.Name())
		if e.IsDir() {
			err = a.allHere(q, true)
		} else if st, serr := cloudfiles.GetState(q); serr != nil || st.Partial {
			err = errors.New("the folder has files that aren't on this computer yet")
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (a *cloudAdapter) Renamed(req *cloudfiles.Request, source string, dir bool) {
	if a.ours(source) {
		return // sent has seen to it
	}
	a.moveKnown(source, req.Path)
	defer a.pause(source, 0)
	if !a.inRoot(req.Path) {
		a.forget(req.Path)
		if !strings.Contains(low(req.Path), `\$recycle.bin\`) {
			_ = cloudfiles.Revert(req.Path) // an ordinary file from now on
		}
		return
	}
	defer a.pause(req.Path, 0)
	name := filepath.Base(req.Path)
	e, _ := a.entry(req.Path)
	e.real = name
	a.remember(req.Path, e)
	if st, err := cloudfiles.GetState(req.Path); err == nil && st.Placeholder {
		p := cloudfiles.Placeholder{Name: name, Dir: dir}
		if id, ok := parseID(st.Identity); ok {
			id.Real, id.Local = name, name
			p.Identity, _ = json.Marshal(id)
		} else {
			p.Identity = identity(name, Info{Name: name, Dir: dir, Size: e.ver.Size, Mtime: e.ver.Mtime}, e.ver)
		}
		if err := cloudfiles.UpdatePlaceholder(req.Path, p, cloudfiles.UpdateOptions{KeepMetadata: true, MarkInSync: st.InSync}); err != nil {
			a.d.log("drive: %v", err)
		}
	}
	a.job(jobLook, req.Path, 500*time.Millisecond)
	if dir { // what was saved in it just before is in another place now
		a.job(jobScan, a.remoteOf(req.Path), 500*time.Millisecond)
	}
	a.pins.marks.add(filepath.Dir(req.Path), time.Second, true, name) // moved into a pinned folder
}

// ---------- the worker ----------

func (a *cloudAdapter) job(kind, path string, in time.Duration) {
	a.jobs.add(kind, path, filepath.Dir(path), in)
}

func (a *cloudAdapter) work() {
	defer a.wg.Done()
	for a.ctx.Err() == nil {
		j, pause := a.jobs.next()
		if j == nil {
			wait(a.ctx.Done(), a.jobs.wake, pause)
			continue
		}
		a.tree.Lock()
		switch j.kind {
		case jobLook:
			a.look(j.path)
		case jobFolder:
			a.inspect(j.path, nil)
		case jobRefresh:
			if l := a.localOf(j.path); l != "" {
				a.refreshFolder(l, j.path)
			}
		case jobScan:
			if l := a.localOf(j.path); l != "" {
				a.scan(l, j.path)
			}
			if j.path == "" && (a.old || a.icon) && a.ctx.Err() == nil {
				if a.bad == 0 {
					_ = writeFile(a.fitted(), nil, true)
					_ = os.Remove(filepath.Join(a.d.opt.Dir, "mark.ico"))
					_ = os.Remove(filepath.Join(a.d.opt.Dir, "marks.json"))
				}
				a.old, a.icon = false, false
			}
		}
		a.tree.Unlock()
	}
}

// scan goes through what Windows has listed so far, without listing more. It asks only
// for the folders that may have changed.
func (a *cloudAdapter) scan(local, p string) {
	if a.ctx.Err() != nil {
		return
	}
	st, err := cloudfiles.GetState(local)
	if err != nil || st.Partial && p != "" {
		return
	}
	a.refreshFolder(local, p)
	a.inspect(local, func(q string) { a.scan(q, a.remoteOf(q)) })
}

// readDir lists a folder Windows has listed. The drive's own folder counts as never listed
// after each start, and then only what is known to be in it can be asked for.
func (a *cloudAdapter) readDir(dir string) ([]cloudfiles.Entry, error) {
	if low(dir) == low(a.root) {
		if st, err := cloudfiles.GetState(dir); err != nil || st.Partial {
			var out []cloudfiles.Entry
			for w := range winNames(a.snapshot("")) {
				if st, err := cloudfiles.GetState(dir + `\` + w); err == nil {
					out = append(out, cloudfiles.Entry{Name: w, Dir: true, State: st})
				}
			}
			return out, err
		}
	}
	return cloudfiles.ReadDir(dir)
}

// inspect finds what is to be done for the files in a folder, by what Windows says of
// them in one go. inside is called for each folder in it.
func (a *cloudAdapter) inspect(dir string, inside func(string)) {
	es, err := a.readDir(dir)
	if err != nil {
		return
	}
	marked := false
	for _, e := range es {
		if junkName(e.Name) {
			continue
		}
		q := dir + `\` + e.Name
		if a.icon && e.Placeholder {
			if err := a.dropIcon(q, e.Dir); err != nil {
				a.bad++
				a.d.log("drive: %v", err)
			}
		}
		if inside == nil && !e.Dir && e.Unpinned && e.Partial && cloudfiles.Takes(q) > 0 { // much was marked just now
			a.pins.notePartly(q)
			marked = true
		}
		marked = marked || e.Placeholder && (e.Pinned && e.Partial || e.Unpinned && !e.Partial && !e.Dir)
		switch {
		case !e.Placeholder || !e.InSync:
			a.look(q)
		case !e.Dir && (!e.Partial || a.old):
			// Windows' mark alone isn't enough for a file that is here, see edited. The
			// version its owner has is.
			if k, ok := a.entry(q); a.old || !ok || k.ver != (Version{e.Size, e.Mtime}) {
				a.look(q)
			}
		}
		if e.Dir && e.Placeholder && inside != nil {
			inside(q)
		}
	}
	if marked {
		a.pins.marks.add(dir, 0, false)
	}
}

// dropIcon takes the icon away that an earlier version put next to Windows' own.
func (a *cloudAdapter) dropIcon(p string, dir bool) error {
	if fi, err := os.Lstat(p); err == nil && !dir && fi.Mode()&0o200 == 0 { // Windows refuses a read-only file
		_ = os.Chmod(p, 0o600)
		defer os.Chmod(p, 0o400)
	}
	return cloudfiles.DropProperties(p)
}

// look decides what a change on this disk means.
func (a *cloudAdapter) look(local string) {
	if low(local) == low(a.root) {
		a.job(jobScan, "", 0)
		return
	}
	for q := local; low(q) != low(a.root) && a.inRoot(q); q = filepath.Dir(q) {
		if junkName(filepath.Base(q)) {
			return
		}
	}
	fi, err := os.Lstat(local)
	if errors.Is(err, os.ErrNotExist) {
		a.done(jobLook, local)
		return
	}
	if err != nil {
		a.job(jobLook, local, 2*time.Second)
		return
	}
	if a.paused(filepath.Dir(local)) {
		a.job(jobLook, local, 500*time.Millisecond)
		return
	}
	st, err := cloudfiles.GetState(local)
	if err != nil {
		a.job(jobLook, local, 2*time.Second)
		return
	}
	p := a.remoteOf(local)
	if fi.IsDir() {
		if st.Placeholder {
			if !st.InSync {
				_ = cloudfiles.SetInSync(local, true)
				cloudfiles.Redraw(local)
			}
			if st.Pinned {
				a.pins.marks.add(local, 300*time.Millisecond, false)
			}
			return
		}
		a.newFolder(local, p, fi)
		return
	}
	id, ok := parseID(st.Identity)
	fits, change := !ok || id.Fits, int64(0)
	a.mu.Lock()
	u, sent := a.unfit[low(local)]
	if sent = sent && st.Placeholder && u.id.HereSize == fi.Size() && u.id.HereMtime == fi.ModTime().UnixMilli(); !sent {
		delete(a.unfit, low(local))
	}
	a.mu.Unlock()
	if sent {
		id, change, fits = u.id, u.change, false
	} else if editedInfo(fi, st) {
		if !a.parentSent(local) {
			return // newFolder comes back to it
		}
		if err := a.d.sendFile(p, local, func() *Version { return a.replaces(local, p) }); err != nil {
			a.d.log("drive: %v", err)
			a.job(jobLook, local, 5*time.Second)
		}
		return
	}
	if !fits {
		// Zeros at the end may be where it grew, from the time before Windows knew the size.
		// Its owner has it, and there is no other way to tell.
		again := !sent && (st.Partial || endsInZero(local, fi.Size()))
		var err error
		switch {
		case !again:
			err = a.fit(local, id, fi, change)
		case !st.Partial && !a.d.online(p):
			err = ErrOffline
		default:
			err = a.renew(local, cloudfiles.Placeholder{Size: fi.Size(), Identity: id.fits(fi)}, cloudfiles.UpdateOptions{OnlySize: true, If: untouched}, st.Pinned)
		}
		if err != nil {
			most := time.Minute
			if errors.Is(err, ErrOffline) {
				most = retryMost
			}
			a.bad++
			a.later(jobLook, local, time.Minute, most)
			return
		}
		a.done(jobLook, local)
		a.mu.Lock()
		delete(a.unfit, low(local))
		a.mu.Unlock()
		st.Partial = again
	}
	if st.Unpinned && st.Partial && cloudfiles.Takes(local) > 0 {
		a.pins.notePartly(local)
	}
	if st.Pinned && st.Partial || st.Unpinned && (!st.Partial || a.pins.isPartly(local)) {
		a.pins.marks.add(filepath.Dir(local), 300*time.Millisecond, false)
	}
}

// fits is id for the file as it is here, once Windows knows its size.
func (id cloudID) fits(fi os.FileInfo) []byte {
	id.HereSize, id.HereMtime, id.Fits = fi.Size(), fi.ModTime().UnixMilli(), true
	b, _ := json.Marshal(id)
	return b
}

// fit tells Windows that a file here is what id says, with the size it has. No program may
// be writing it: Windows gives the file the size it is told. change is when it was changed
// last, if that is known: see changeTime.
func (a *cloudAdapter) fit(local string, id cloudID, fi os.FileInfo, change int64) error {
	return cloudfiles.UpdatePlaceholder(local, cloudfiles.Placeholder{Size: fi.Size(), Identity: id.fits(fi)}, cloudfiles.UpdateOptions{
		OnlySize: true, MarkInSync: true, Readers: true,
		If: func(size, mtime int64, st cloudfiles.State) bool {
			return size == fi.Size() && mtime == fi.ModTime().UnixMilli() && (change == 0 || st.Change == change)
		},
	})
}

// renew has Windows take p for a file and let go of what is here of it, if o.If agrees.
// It doesn't let go of a pinned file, so the pin is off meanwhile.
func (a *cloudAdapter) renew(local string, p cloudfiles.Placeholder, o cloudfiles.UpdateOptions, pinned bool) error {
	o.Dehydrate, o.MarkInSync = true, true
	if !pinned {
		return cloudfiles.UpdatePlaceholder(local, p, o)
	}
	_ = writeFile(a.pinning(), []byte(local), false)
	_ = cloudfiles.SetPin(local, cloudfiles.PinUnspecified, false)
	err := cloudfiles.UpdatePlaceholder(local, p, o)
	_ = cloudfiles.SetPin(local, cloudfiles.PinPinned, false)
	_ = os.Remove(a.pinning())
	return err
}

func endsInZero(file string, size int64) bool {
	f, err := os.Open(file)
	if err != nil {
		return true
	}
	defer f.Close()
	b := []byte{1}
	_, err = f.ReadAt(b, size-1)
	return size > 0 && (err != nil || b[0] == 0)
}

// replaces is the version an edited file stands in for, or nil for a new file.
func (a *cloudAdapter) replaces(local, p string) *Version {
	st, err := cloudfiles.GetState(local)
	if err == nil && st.Placeholder {
		if id, ok := parseID(st.Identity); ok {
			return &id.Version
		}
	}
	// Saved by moving a new file over the old one: it replaces the version that was
	// seen here last, if the owner still has that.
	if e, ok := a.entry(local); ok {
		dir, name := split(p)
		for _, i := range a.snapshot(dir) {
			if i.Name == name && !i.Dir && i.Version() == e.ver {
				return &e.ver
			}
		}
	}
	return nil
}

// parentSent makes sure the folders above a new file are on its device first. If they
// aren't, newFolder tries again and then looks at what is in them.
func (a *cloudAdapter) parentSent(local string) bool {
	dir := filepath.Dir(local)
	if low(dir) == low(a.root) {
		return true
	}
	st, err := cloudfiles.GetState(dir)
	if err != nil {
		a.job(jobLook, local, 3*time.Second)
		return false
	}
	p := a.remoteOf(dir)
	if st.Placeholder || depth(p) <= 2 {
		return true
	}
	if !a.parentSent(dir) {
		return false
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		a.job(jobLook, local, 3*time.Second)
		return false
	}
	a.newFolder(dir, p, fi)
	st, err = cloudfiles.GetState(dir)
	return err == nil && st.Placeholder
}

func (a *cloudAdapter) newFolder(local, p string, fi os.FileInfo) {
	if depth(p) > 2 {
		if in := a.waitsFor(jobLook, local); in > 0 { // every file in it asks
			a.job(jobLook, local, in)
			return
		}
		if !a.parentSent(local) {
			return
		}
		err := a.d.mkdir(a.ctx, p)
		if errors.Is(err, ErrExist) {
			var i Info
			if i, err = a.d.stat(a.ctx, p); err == nil && !i.Dir {
				err = ErrNotDir
			}
		}
		if err != nil {
			if isAny(err, ErrOffline, ErrTimeout) {
				a.later(jobLook, local, 3*time.Second, 5*time.Minute)
			} else if a.later(jobLook, local, time.Minute, time.Hour) {
				a.d.log("drive: a new folder can't be sent: %v", err)
			}
			return
		}
		name := filepath.Base(local)
		_, real := split(p)
		i := Info{Name: real, Dir: true, Mtime: fi.ModTime().UnixMilli()}
		if err := cloudfiles.Convert(local, identity(name, i, i.Version()), true, false); err != nil {
			if a.later(jobLook, local, 5*time.Second, time.Minute) {
				a.d.log("drive: %v", err)
			}
			return
		}
		a.done(jobLook, local)
		a.remember(local, cloudEntry{real, i.Version()})
		a.job(jobRefresh, p, 0)
	}
	// Files put in it before it was noticed.
	es, _ := os.ReadDir(local)
	for _, e := range es {
		a.job(jobLook, filepath.Join(local, e.Name()), 0)
	}
}

// fill lists a folder that nobody opened yet, because it is pinned.
func (a *cloudAdapter) fill(local string) error {
	a.tree.Lock()
	defer a.tree.Unlock()
	p := a.remoteOf(local)
	if !a.d.online(p) {
		return ErrOffline
	}
	if err := a.d.dir(a.ctx, p); err != nil {
		return err
	}
	// From here on Windows takes the folder for listed. If this stops halfway, the next
	// start finds what is missing, as for any other folder.
	err := cloudfiles.UpdatePlaceholder(local, cloudfiles.Placeholder{Dir: true}, cloudfiles.UpdateOptions{KeepMetadata: true, MarkInSync: true, Populated: true})
	if err != nil {
		return err
	}
	a.refreshFolder(local, p)
	return nil
}

// refreshFolder makes a local folder show what its owner has. It never touches a
// file that was made or changed here and not sent yet.
func (a *cloudAdapter) refreshFolder(local, p string) {
	st, err := cloudfiles.GetState(local)
	if err != nil || p != "" && (st.Partial || !st.Placeholder) {
		a.done(jobRefresh, p)
		return // not listed yet: Windows will ask
	}
	if a.paused(local) {
		a.job(jobRefresh, p, 300*time.Millisecond)
		return
	}
	if a.d.outdated(p) {
		if err := a.d.dir(a.ctx, p); err != nil {
			return // a device that is away keeps its names
		}
	}
	es, err := a.readDir(local)
	if err != nil {
		return
	}
	have := make(map[string]cloudfiles.Entry, len(es))
	for _, e := range es {
		have[low(e.Name)] = e
	}
	marks := false
	var made []string
	again := time.Duration(0) // it isn't as it should be yet; try again, at most so far apart
	defer func() {
		if marks {
			a.pins.marks.add(local, 0, false, made...)
		}
		if again > 0 {
			a.later(jobRefresh, p, 3*time.Second, again)
		} else {
			a.done(jobRefresh, p)
		}
	}()
	for w, i := range winNames(a.snapshot(p)) {
		q := local + `\` + w
		h, there := have[low(w)]
		delete(have, low(w))
		if there {
			e, ok := a.entry(q)
			if ok && e.real != i.Name { // only upper and lower case differ
				a.remember(q, cloudEntry{i.Name, e.ver})
			} else if ok && h.Dir == i.Dir && (i.Dir || e.ver == i.Version()) {
				continue
			}
			if !ok && i.Name == w && h.Placeholder && h.Dir == i.Dir && (i.Dir || h.InSync && i.Version() == Version{h.Size, h.Mtime}) {
				a.remember(q, cloudEntry{i.Name, i.Version()}) // after a restart
				continue
			}
			st, err := cloudfiles.GetState(q)
			if err != nil || !st.Placeholder || !h.Dir && edited(h.Size, h.Mtime, st) {
				a.job(jobLook, q, 0)
				continue
			}
			if h.Dir == i.Dir {
				id, _ := parseID(st.Identity)
				if !i.Dir && id.Version != i.Version() {
					if st.Pinned && !st.Partial { // what is here is good until the new one can come
						if !a.d.online(p) {
							again = max(again, retryMost)
							continue
						}
						if in := a.pins.mayRenew(q, h.Size, i.Size); in > 0 {
							a.job(jobRefresh, p, in)
							continue
						}
					}
					err := a.renew(q, placeholder(w, i), cloudfiles.UpdateOptions{If: untouched}, st.Pinned)
					if errors.Is(err, cloudfiles.ErrNotAsExpected) { // saved this very moment
						a.job(jobLook, q, 0)
						continue
					}
					if err != nil { // open in a program; again when it is done
						if !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
							a.d.log("drive: %v", err)
						}
						again = max(again, time.Minute)
						continue
					}
					if st.Pinned {
						a.pins.renewed(q, h.Size, st.Partial)
						marks = true
					}
				} else if id.Real != "" && id.Real != i.Name {
					id.Real = i.Name
					b, _ := json.Marshal(id)
					if err := cloudfiles.UpdatePlaceholder(q, cloudfiles.Placeholder{Dir: h.Dir, Identity: b}, cloudfiles.UpdateOptions{KeepMetadata: true, MarkInSync: st.InSync}); err != nil {
						a.d.log("drive: %v", err)
					}
				}
				a.remember(q, cloudEntry{i.Name, i.Version()})
				continue
			}
			if !a.removeLocal(q, h.Dir) {
				continue
			}
		}
		if err := cloudfiles.CreatePlaceholder(local, placeholder(w, i)); err != nil {
			if !isAny(err, windows.ERROR_ALREADY_EXISTS, windows.ERROR_FILE_EXISTS) {
				a.d.log("drive: %v", err)
				again = max(again, time.Minute)
			}
			continue
		}
		a.remember(q, cloudEntry{i.Name, i.Version()})
		if st.Pinned { // right away, since after a restart nobody knows any more that it was new
			_ = cloudfiles.SetPin(q, cloudfiles.PinPinned, false)
			made, marks = append(made, w), true
		}
	}
	for _, h := range have {
		if junkName(h.Name) {
			continue
		}
		q := local + `\` + h.Name
		if !h.Placeholder && a.d.onItsWay(join(p, h.Name), q, Version{h.Size, h.Mtime}) {
			continue
		}
		st, err := cloudfiles.GetState(q)
		if err == nil && st.Placeholder && (h.Dir || !edited(h.Size, h.Mtime, st)) {
			if !a.removeLocal(q, h.Dir) {
				again = max(again, time.Minute)
			}
		} else {
			a.job(jobLook, q, 0)
		}
	}
}

// removeLocal takes away what its owner doesn't have any more, and reports whether
// all of it went. Files that were never sent stay.
func (a *cloudAdapter) removeLocal(q string, dir bool) bool {
	all := true
	if dir {
		if st, err := cloudfiles.GetState(q); err == nil && !st.Partial {
			es, _ := cloudfiles.ReadDir(q)
			for _, e := range es {
				if !e.Placeholder && !junkName(e.Name) || !a.removeLocal(q+`\`+e.Name, e.Dir) {
					all = false
				}
			}
		}
		if !all {
			return false
		}
	}
	_ = os.Chmod(q, 0o600) // Windows doesn't delete a read-only file
	err := a.silently(q, func() error {
		if dir || junkName(filepath.Base(q)) {
			return os.Remove(q) // a folder only goes when it is empty
		}
		return cloudfiles.Remove(q, untouched)
	})
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false
	}
	a.forget(q)
	return true
}

// ---------- the outbox ----------

// ready is asked before an edit is read: all of it has to be here, and no program
// may still be writing it. Windows doesn't move a file's time while it is open, so
// the time alone wouldn't tell.
func (a *cloudAdapter) ready(local string) error {
	if st, err := cloudfiles.GetState(local); err == nil && st.Placeholder && st.Partial {
		if err := cloudfiles.Hydrate(local, nil); err != nil {
			return err
		}
	}
	p, err := windows.UTF16PtrFromString(local)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		if errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
			return errSourceMoving
		}
		return err
	}
	return windows.CloseHandle(h)
}

// sent turns a file its owner now has into a placeholder that is here in full.
func (a *cloudAdapter) sent(o Outgoing, as string, i Info) {
	local := o.File
	if as != o.Path {
		// Changed in two places. This version got another name there, so it gets it
		// here too, and the owner's version takes its place.
		to := filepath.Join(filepath.Dir(local), winName(i.Name))
		same := changeTime(local) == o.change
		if err := a.silently(local, func() error { return os.Rename(local, to) }); err != nil {
			a.d.log("drive: %v", err)
			a.job(jobLook, local, 5*time.Second)
			return
		}
		a.forget(local)
		local = to
		if same {
			o.change = changeTime(local) // the new name counts as one
		}
	}
	name := filepath.Base(local)
	st, err := cloudfiles.GetState(local)
	if err != nil {
		return // gone again already
	}
	fi, err := os.Lstat(local)
	if err != nil {
		return
	}
	same := fi.Size() == o.Size && fi.ModTime().UnixMilli() == o.Mtime && (o.change == 0 || changeTime(local) == o.change)
	id := identity(name, i, Version{o.Size, o.Mtime})
	if st.Placeholder {
		now, _ := parseID(id)
		err = cloudfiles.ErrNotAsExpected
		if same {
			err = a.fit(local, now, fi, o.change)
		}
		if err != nil {
			// It stays out of sync: Windows may free what is in sync, and it doesn't know the
			// size. A program that is at it again has it sent once more. Anything else must
			// not send the same file over and over: look only tries this again.
			now.Fits = false
			if !isAny(err, cloudfiles.ErrNotAsExpected, windows.ERROR_SHARING_VIOLATION) {
				a.d.log("drive: %v", err)
				a.mu.Lock()
				a.unfit[low(local)] = unfit{now, o.change}
				a.mu.Unlock()
			}
			id, _ = json.Marshal(now)
			err = cloudfiles.UpdatePlaceholder(local, cloudfiles.Placeholder{Name: name, Identity: id}, cloudfiles.UpdateOptions{KeepMetadata: true, ClearInSync: true})
		}
	} else {
		err = cloudfiles.Convert(local, id, same, false)
	}
	if err != nil {
		a.d.log("drive: %v", err)
	}
	cloudfiles.Redraw(local)
	a.remember(local, cloudEntry{i.Name, i.Version()})
	a.pins.marks.add(filepath.Dir(local), time.Second, true, name)
	a.job(jobLook, local, time.Second) // it may have changed again just now
}
