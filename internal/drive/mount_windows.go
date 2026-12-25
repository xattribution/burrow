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
	wake chan struct{}

	mu    sync.Mutex
	known map[string]cloudEntry // by lower-case local path
	quiet map[string]time.Time  // paths we change ourselves, until when
	still map[string]time.Time  // folders a program is changing right now, until when
	jobs  map[string]cloudJob
	marks *marks // nil when Explorer shows none
}

// cloudEntry is what stands behind a local name.
type cloudEntry struct {
	real string // the name on its device
	ver  Version
}

type cloudJob struct {
	kind, path string
	due        time.Time
}

const (
	jobLook    = "look"    // a local path that changed
	jobRefresh = "refresh" // a remote folder that changed
	jobScan    = "scan"    // a remote folder and everything in it that is known here
)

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
}

// edited reports whether the file at hand isn't what its owner has.
func edited(fi os.FileInfo, st cloudfiles.State) bool {
	if !st.Placeholder || !st.InSync {
		return true
	}
	id, ok := parseID(st.Identity)
	return ok && (fi.Size() != id.HereSize || fi.ModTime().UnixMilli() != id.HereMtime)
}

func newCloud() *cloudAdapter {
	return &cloudAdapter{wake: make(chan struct{}, 1), known: map[string]cloudEntry{}, quiet: map[string]time.Time{}, still: map[string]time.Time{}, jobs: map[string]cloudJob{}}
}

func (a *cloudAdapter) available() error {
	if err := cloudfiles.Supported(); err != nil {
		return errors.New("the drive needs Windows 10 version 1709 or later")
	}
	return nil
}

func (a *cloudAdapter) hooks() hooks {
	return hooks{sent: a.sent, ready: a.ready, changed: func(p string) {
		if depth(p) <= 1 {
			a.job(jobScan, p, 0)
		} else {
			a.job(jobRefresh, p, 100*time.Millisecond)
		}
	}}
}

func (a *cloudAdapter) flush() {
	// Files saved in the last second aren't in the outbox yet.
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		a.mu.Lock()
		waiting := false
		for _, j := range a.jobs {
			waiting = waiting || j.kind == jobLook && time.Until(j.due) < 2*time.Second
		}
		a.mu.Unlock()
		if !waiting {
			return
		}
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
	r := cloudfiles.SyncRoot{ID: a.id, Path: path, DisplayName: product.Name, Icon: icon, Version: "1", AutoDehydrate: true, Mark: product.Name}
	a.marks = newMarks(d, path)
	if err := cloudfiles.Register(r); err != nil {
		a.marks = nil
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
	a.wg.Add(2)
	go func() {
		defer a.wg.Done()
		for a.ctx.Err() == nil {
			err := cloudfiles.WatchTree(a.ctx, path, func(p string) { a.job(jobLook, p, time.Second) })
			if a.ctx.Err() != nil {
				return
			}
			d.log("drive: the watch on the folder stopped: %v", err)
			if _, serr := os.Stat(path); serr != nil {
				lost(serr)
				return
			}
			time.Sleep(time.Second)
			a.job(jobScan, "", 0)
		}
	}()
	go a.work()
	if a.marks != nil {
		a.wg.Add(1)
		go func() {
			defer a.wg.Done()
			a.marks.run(a.ctx)
		}()
	}
	a.job(jobScan, "", 0) // what changed while Burrow wasn't running
	return nil
}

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
	stay, err := cloudfiles.Release(a.root, junkName, edited)
	if err != nil {
		a.d.log("drive: %v", err)
	}
	a.unregister()
	if len(stay) == 0 {
		if err = os.Remove(a.root); err == nil || errors.Is(err, os.ErrNotExist) {
			_ = os.Remove(a.marker())
			a.marks.forget()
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

func low(p string) string { return strings.ToLower(p) }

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
		a.mu.Lock()
		e, ok := a.known[low(cur)]
		a.mu.Unlock()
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

func (a *cloudAdapter) remember(local string, e cloudEntry) {
	a.mu.Lock()
	a.known[low(local)] = e
	a.mu.Unlock()
}

func (a *cloudAdapter) forget(local string) {
	l := low(local)
	a.mu.Lock()
	for p := range a.known {
		if p == l || strings.HasPrefix(p, l+`\`) {
			delete(a.known, p)
		}
	}
	a.mu.Unlock()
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
	b, _ := json.Marshal(cloudID{Real: i.Name, Local: local, Version: i.Version(), HereSize: here.Size, HereMtime: here.Mtime})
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
	a.marks.folder(req.Path) // once Windows has them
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
	p := a.remoteOf(req.Path)
	// Exactly the version the placeholder stands for, and from its device: an edit
	// of this file that waits to be sent is the very file Windows is filling.
	f := &File{d: a.d, path: p, ver: id.Version}
	if length > blockSize {
		a.d.readAhead(p, id.Version, off/blockSize, (length+blockSize-1)/blockSize)
	}
	buf := make([]byte, blockSize)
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
			return cloudfiles.Hydrate(p)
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
	a.mu.Lock()
	from, to := low(source), low(req.Path)
	next := map[string]cloudEntry{}
	for p, e := range a.known {
		if p == from || strings.HasPrefix(p, from+`\`) {
			next[to+p[len(from):]] = e
			delete(a.known, p)
		}
	}
	for p, e := range next {
		a.known[p] = e
	}
	a.mu.Unlock()
	defer a.pause(source, 0)
	if !a.inRoot(req.Path) {
		a.forget(req.Path)
		if !strings.Contains(to, `\$recycle.bin\`) {
			_ = cloudfiles.Revert(req.Path) // an ordinary file from now on
		}
		return
	}
	defer a.pause(req.Path, 0)
	if dir {
		a.marks.moved(source, req.Path)
	}
	name := filepath.Base(req.Path)
	a.mu.Lock()
	e := a.known[to]
	e.real = name
	a.known[to] = e
	a.mu.Unlock()
	if st, err := cloudfiles.GetState(req.Path); err == nil && st.Placeholder {
		p := cloudfiles.Placeholder{Name: name, Dir: dir}
		if id, ok := parseID(st.Identity); ok {
			p.Identity = identity(name, Info{Name: name, Dir: dir, Size: id.Size, Mtime: id.Mtime}, Version{id.HereSize, id.HereMtime})
		} else {
			p.Identity = identity(name, Info{Name: name, Dir: dir, Size: e.ver.Size, Mtime: e.ver.Mtime}, e.ver)
		}
		if err := cloudfiles.UpdatePlaceholder(req.Path, p, cloudfiles.UpdateOptions{KeepMetadata: true, MarkInSync: st.InSync}); err != nil {
			a.d.log("drive: %v", err)
		}
	}
	a.job(jobLook, req.Path, 500*time.Millisecond)
}

// ---------- the worker ----------

func (a *cloudAdapter) job(kind, path string, in time.Duration) {
	key := kind + ":" + low(path)
	due := time.Now().Add(in)
	a.mu.Lock()
	if j, ok := a.jobs[key]; kind == jobLook || !ok || due.Before(j.due) {
		a.jobs[key] = cloudJob{kind, path, due}
	}
	a.mu.Unlock()
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

func (a *cloudAdapter) work() {
	defer a.wg.Done()
	t := time.NewTicker(100 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-a.ctx.Done():
			return
		case <-t.C:
		case <-a.wake:
		}
		for a.ctx.Err() == nil {
			a.mu.Lock()
			var key string
			var j cloudJob
			for k, x := range a.jobs {
				if time.Now().After(x.due) && (key == "" || x.due.Before(j.due)) {
					key, j = k, x
				}
			}
			delete(a.jobs, key)
			a.mu.Unlock()
			if key == "" {
				break
			}
			switch j.kind {
			case jobLook:
				a.look(j.path)
			case jobRefresh:
				a.refreshFolder(j.path)
			case jobScan:
				if l := a.localOf(j.path); l != "" {
					a.scan(l, j.path)
				}
			}
		}
	}
}

// scan goes through what Windows has listed so far, without listing more.
func (a *cloudAdapter) scan(local, p string) {
	if a.ctx.Err() != nil {
		return
	}
	st, err := cloudfiles.GetState(local)
	if err != nil || st.Partial {
		return
	}
	a.refreshFolder(p)
	es, err := os.ReadDir(local)
	if err != nil {
		return
	}
	for _, e := range es {
		q := filepath.Join(local, e.Name())
		st, err := cloudfiles.GetState(q)
		if err != nil {
			continue
		}
		if e.IsDir() && st.Placeholder {
			a.scan(q, a.remoteOf(q))
		} else if fi, err := e.Info(); e.IsDir() || err == nil && edited(fi, st) {
			a.look(q)
		}
	}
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
			}
			return
		}
		a.newFolder(local, p, fi)
		return
	}
	if edited(fi, st) {
		if !a.parentSent(local) {
			a.job(jobLook, local, 3*time.Second)
			return
		}
		if err := a.d.sendFile(p, local, func() *Version { return a.replaces(local, p) }); err != nil {
			a.d.log("drive: %v", err)
			a.job(jobLook, local, 5*time.Second)
		}
		return
	}
	switch {
	case st.Pinned && st.Partial: // "Always keep on this device"
		a.wg.Add(1)
		go func() {
			defer a.wg.Done()
			if err := cloudfiles.Hydrate(local); err != nil && a.ctx.Err() == nil {
				a.job(jobLook, local, time.Minute)
			}
		}()
	case st.Unpinned && !st.Partial && fi.Size() > 0: // "Free up space"
		_ = cloudfiles.Dehydrate(local)
	}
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
	a.mu.Lock()
	e, ok := a.known[low(local)]
	a.mu.Unlock()
	if ok {
		dir, name := split(p)
		for _, i := range a.snapshot(dir) {
			if i.Name == name && !i.Dir && i.Version() == e.ver {
				return &e.ver
			}
		}
	}
	return nil
}

// parentSent makes sure the folders above a new file are on its device first.
func (a *cloudAdapter) parentSent(local string) bool {
	dir := filepath.Dir(local)
	if low(dir) == low(a.root) {
		return true
	}
	st, err := cloudfiles.GetState(dir)
	if err != nil {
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
		return false
	}
	a.newFolder(dir, p, fi)
	st, err = cloudfiles.GetState(dir)
	return err == nil && st.Placeholder
}

func (a *cloudAdapter) newFolder(local, p string, fi os.FileInfo) {
	if depth(p) > 2 {
		if !a.parentSent(local) {
			a.job(jobLook, local, 3*time.Second)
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
			if !isAny(err, ErrOffline, ErrTimeout) {
				a.d.log("drive: a new folder can't be sent: %v", err)
				a.job(jobLook, local, time.Minute)
			} else {
				a.job(jobLook, local, 3*time.Second)
			}
			return
		}
		name := filepath.Base(local)
		_, real := split(p)
		i := Info{Name: real, Dir: true, Mtime: fi.ModTime().UnixMilli()}
		if err := cloudfiles.Convert(local, identity(name, i, i.Version()), true, false); err != nil {
			a.d.log("drive: %v", err)
			a.job(jobLook, local, 5*time.Second)
			return
		}
		a.remember(local, cloudEntry{real, i.Version()})
		a.marks.one(local)
		a.job(jobRefresh, p, 0)
	}
	// Files put in it before it was noticed.
	es, _ := os.ReadDir(local)
	for _, e := range es {
		a.job(jobLook, filepath.Join(local, e.Name()), 0)
	}
}

// refreshFolder makes a local folder show what its owner has. It never touches a
// file that was made or changed here and not sent yet.
func (a *cloudAdapter) refreshFolder(p string) {
	local := a.localOf(p)
	if local == "" {
		return
	}
	st, err := cloudfiles.GetState(local)
	if err != nil || st.Partial || !st.Placeholder && p != "" {
		return // not listed yet: Windows will ask
	}
	if a.paused(local) {
		a.job(jobRefresh, p, 300*time.Millisecond)
		return
	}
	if err := a.d.dir(a.ctx, p); err != nil {
		return // a device that is away keeps its names
	}
	es, err := os.ReadDir(local)
	if err != nil {
		return
	}
	have := make(map[string]os.DirEntry, len(es))
	for _, e := range es {
		have[low(e.Name())] = e
	}
	for w, i := range winNames(a.snapshot(p)) {
		q := local + `\` + w
		h := have[low(w)]
		delete(have, low(w))
		if h != nil {
			a.mu.Lock()
			e, ok := a.known[low(q)]
			a.mu.Unlock()
			if ok && h.IsDir() == i.Dir && (i.Dir || e.ver == i.Version()) {
				continue
			}
			st, err := cloudfiles.GetState(q)
			fi, ferr := h.Info()
			if err != nil || ferr != nil || !st.Placeholder || !h.IsDir() && edited(fi, st) {
				a.job(jobLook, q, 0)
				continue
			}
			if h.IsDir() == i.Dir {
				id, _ := parseID(st.Identity)
				if !i.Dir && id.Version != i.Version() {
					err := cloudfiles.UpdatePlaceholder(q, placeholder(w, i), cloudfiles.UpdateOptions{Dehydrate: true, MarkInSync: true})
					if err != nil { // open in a program; again when it is done
						a.d.log("drive: %v", err)
						a.job(jobRefresh, p, 3*time.Second)
						continue
					}
					if st.Pinned {
						a.job(jobLook, q, 0)
					}
				}
				a.remember(q, cloudEntry{i.Name, i.Version()})
				continue
			}
			if !a.removeLocal(q, h.IsDir()) {
				continue
			}
		}
		if err := cloudfiles.CreatePlaceholder(local, placeholder(w, i)); err != nil {
			if !isAny(err, windows.ERROR_ALREADY_EXISTS, windows.ERROR_FILE_EXISTS) {
				a.d.log("drive: %v", err)
				a.job(jobRefresh, p, 5*time.Second)
			}
			continue
		}
		a.remember(q, cloudEntry{i.Name, i.Version()})
		a.marks.one(q)
	}
	for _, h := range have {
		if junkName(h.Name()) {
			continue
		}
		q := local + `\` + h.Name()
		st, err := cloudfiles.GetState(q)
		fi, ferr := h.Info()
		if err == nil && ferr == nil && st.Placeholder && (h.IsDir() || !edited(fi, st)) {
			if !a.removeLocal(q, h.IsDir()) {
				a.job(jobRefresh, p, 5*time.Second)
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
			es, _ := os.ReadDir(q)
			for _, e := range es {
				r := filepath.Join(q, e.Name())
				st, err := cloudfiles.GetState(r)
				fi, ferr := e.Info()
				if err == nil && ferr == nil && (st.Placeholder && (e.IsDir() || !edited(fi, st)) || junkName(e.Name())) {
					all = a.removeLocal(r, e.IsDir()) && all
				} else {
					all = false
				}
			}
		}
	}
	if !all {
		return false
	}
	_ = os.Chmod(q, 0o600) // Windows doesn't delete a read-only file
	if err := a.silently(q, func() error { return os.Remove(q) }); err != nil && !errors.Is(err, os.ErrNotExist) {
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
		if err := cloudfiles.Hydrate(local); err != nil {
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
		if err := a.silently(local, func() error { return os.Rename(local, to) }); err != nil {
			a.d.log("drive: %v", err)
			a.job(jobLook, local, 5*time.Second)
			return
		}
		a.forget(local)
		local = to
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
	same := fi.Size() == o.Size && fi.ModTime().UnixMilli() == o.Mtime
	id := identity(name, i, Version{o.Size, o.Mtime})
	if st.Placeholder {
		err = cloudfiles.UpdatePlaceholder(local, cloudfiles.Placeholder{Name: name, Identity: id}, cloudfiles.UpdateOptions{KeepMetadata: true, MarkInSync: same})
	} else {
		err = cloudfiles.Convert(local, id, same, false)
	}
	if err != nil {
		a.d.log("drive: %v", err)
	}
	a.remember(local, cloudEntry{i.Name, i.Version()})
	a.marks.one(local)
	a.job(jobLook, local, time.Second) // it may have changed again just now
}
