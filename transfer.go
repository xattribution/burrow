package main

// Copies between libraries. A move inside one library (or one connected NAS) is a
// rename. A move between two of them, or between two mounts of this NAS, is a
// copy followed by a delete into the trash, run in the background as a job the
// web UI and the phone follow. Nothing is replaced on the way: something already
// at the destination stops the move before it starts.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type job struct {
	ID        string `json:"id"`
	From      string `json:"from"`
	To        string `json:"to"`
	Move      bool   `json:"move"`
	State     string `json:"state"` // counting, copying, cleaning, done, failed
	Total     int64  `json:"total"`
	Done      int64  `json:"done"`
	Files     int    `json:"files"`
	FilesDone int    `json:"files_done"`
	Skipped   int    `json:"skipped,omitempty"` // files the user may not read, left behind
	Error     string `json:"error,omitempty"`
	Started   int64  `json:"started"`
	Ended     int64  `json:"ended,omitempty"`
	userID    int64

	// only on copies between devices (peerside.go), which have a list of their own
	FromDevice string        `json:"from_device,omitempty"` // empty: this NAS
	ToDevice   string        `json:"to_device,omitempty"`
	Away       string        `json:"away,omitempty"` // the device it waits for
	Problems   []copyProblem `json:"problems,omitempty"`
	Speed      int64         `json:"speed,omitempty"` // bytes a second, lately
	Link       string        `json:"link,omitempty"`  // how the slowest of its devices is reached
	held       bool          // someone pressed Pause
	marks      []copyMark
	cancel     func()
	pause      func()
}

// copyMark is how much had been copied at some time, for the speed.
type copyMark struct {
	at   time.Time
	done int64
}

func (j *job) mark() {
	t := time.Now()
	if n := len(j.marks); n > 0 && t.Sub(j.marks[n-1].at) < 250*time.Millisecond && j.Done < j.Total {
		return
	}
	j.marks = append(j.marks, copyMark{t, j.Done})
	for len(j.marks) > 2 && t.Sub(j.marks[0].at) > 15*time.Second {
		j.marks = j.marks[1:]
	}
}

// lately is the speed over the last quarter of a minute.
func (j *job) lately() int64 {
	if j.State != "copying" || len(j.marks) < 2 {
		return 0
	}
	a := j.marks[0]
	s := time.Since(a.at).Seconds()
	if s < 1 {
		return 0
	}
	return int64(float64(max(j.Done-a.done, 0)) / s)
}

// copyProblem is a file or folder that was left out. Path starts below the copied folder.
type copyProblem struct {
	Path  string `json:"path"`
	Error string `json:"error"`
}

type jobSet struct {
	mu  sync.Mutex
	m   map[string]*job
	sem chan struct{}
}

func (js *jobSet) add(j *job) {
	js.mu.Lock()
	defer js.mu.Unlock()
	if js.m == nil {
		js.m = map[string]*job{}
		js.sem = make(chan struct{}, 3)
	}
	// finished jobs are kept an hour so a page that reloads can still show them
	for id, o := range js.m {
		if o.Ended > 0 && o.Ended < now()-3600 {
			delete(js.m, id)
		}
	}
	js.m[j.ID] = j
}

// addUpTo is add, unless limit jobs are under way.
func (js *jobSet) addUpTo(j *job, limit int) bool {
	js.mu.Lock()
	n := 0
	for _, o := range js.m {
		if o.Ended == 0 {
			n++
		}
	}
	js.mu.Unlock()
	if n >= limit {
		return false
	}
	js.add(j)
	return true
}

// begin lets j start when fewer than most others are at work.
func (js *jobSet) begin(j *job, most int) bool {
	js.mu.Lock()
	defer js.mu.Unlock()
	n := 0
	for _, o := range js.m {
		if o.State == "counting" || o.State == "copying" {
			n++
		}
	}
	if n >= most {
		return false
	}
	j.State = "counting"
	return true
}

// end cancels a job under way, or forgets one that has ended.
func (js *jobSet) end(id string) bool {
	js.mu.Lock()
	defer js.mu.Unlock()
	j := js.m[id]
	if j == nil {
		return false
	}
	if j.Ended > 0 {
		delete(js.m, id)
	} else {
		j.cancel()
	}
	return true
}

// endAll cancels everything under way.
func (js *jobSet) endAll() {
	js.mu.Lock()
	defer js.mu.Unlock()
	for _, j := range js.m {
		if j.Ended == 0 {
			j.cancel()
		}
	}
}

func (js *jobSet) update(j *job, fn func(*job)) {
	js.mu.Lock()
	fn(j)
	js.mu.Unlock()
}

func (js *jobSet) snapshot(u *User, id string) []job {
	js.mu.Lock()
	defer js.mu.Unlock()
	out := []job{}
	for _, j := range js.m {
		if (j.userID == u.ID || u.Admin) && (id == "" || j.ID == id) {
			c := *j
			c.marks = append([]copyMark(nil), j.marks...)
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, k int) bool { return out[i].Started > out[k].Started })
	return out
}

func (a *App) apiJobs(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, a.jobs.snapshot(userOf(r), ""))
}

func (a *App) apiJob(w http.ResponseWriter, r *http.Request) {
	js := a.jobs.snapshot(userOf(r), r.PathValue("id"))
	if len(js) == 0 {
		httpErr(w, 404, "no such job")
		return
	}
	writeJSON(w, js[0])
}

// ---------- either kind of library ----------

// side is a library seen by the copy: this NAS or a connected one. Paths are
// library paths; each call checks what it needs about the path itself.
type side interface {
	stat(rel string) (fs.FileInfo, error)
	list(rel string) ([]fs.FileInfo, error)
	open(rel string) (io.ReadCloser, error)
	// put makes a new file of src, never over anything. It goes on where src.mark says.
	put(ctx context.Context, rel string, src *upSource, mtime time.Time) error
	mkdir(rel string) error
}

func (a *App) sideOf(rel string) side {
	if l, _, ok := a.remoteOf(rel); ok {
		return remoteSide{a, l}
	}
	return localSide{a}
}

type localSide struct{ a *App }

func (s localSide) stat(rel string) (fs.FileInfo, error) {
	abs, _, err := s.a.resolve(rel)
	if err != nil {
		return nil, err
	}
	return os.Lstat(abs)
}

func (s localSide) list(rel string) ([]fs.FileInfo, error) {
	abs, _, err := s.a.resolve(rel)
	if err != nil {
		return nil, err
	}
	des, err := os.ReadDir(abs)
	if err != nil {
		return nil, err
	}
	out := []fs.FileInfo{}
	for _, d := range des {
		if d.Type()&os.ModeSymlink != 0 {
			continue
		}
		if fi, err := d.Info(); err == nil && (fi.IsDir() || fi.Mode().IsRegular()) {
			out = append(out, fi)
		}
	}
	return out, nil
}

func (s localSide) open(rel string) (io.ReadCloser, error) {
	abs, _, err := s.a.resolve(rel)
	if err != nil {
		return nil, err
	}
	return s.a.openNoFollow(abs)
}

// put writes under a hidden name, flushes it and renames it in, never over anything.
func (s localSide) put(ctx context.Context, rel string, src *upSource, mtime time.Time) error {
	dir, name := path.Split(rel)
	dabs, _, err := s.a.resolve(strings.TrimSuffix(dir, "/"))
	if err != nil {
		return err
	}
	var f *os.File
	if src.mark.ID != "" { // begun before a restart
		if f, err = openPart(dabs, src.mark.ID); err == nil {
			if fi, serr := f.Stat(); serr != nil || fi.Size() < src.mark.Off || f.Truncate(src.mark.Off) != nil {
				f.Close()
				_ = os.Remove(filepath.Join(dabs, partName(src.mark.ID)))
				f = nil
			}
		}
		if f == nil {
			src.forget()
		}
	}
	if err := s.a.checkSpaceAt(dabs, src.mark.Size-src.mark.Off); err != nil {
		if f != nil {
			f.Close()
			_ = os.Remove(filepath.Join(dabs, partName(src.mark.ID)))
		}
		return err
	}
	if f == nil {
		src.mark.ID = "cp-" + randSlug(12)
		if f, err = os.OpenFile(filepath.Join(dabs, partName(src.mark.ID)), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o664); err != nil {
			return errors.New("could not write into " + strings.TrimSuffix(dir, "/"))
		}
	}
	tmp := filepath.Join(dabs, partName(src.mark.ID))
	defer func() {
		f.Close()
		if err != nil && !putOff(ctx) {
			_ = os.Remove(tmp)
		}
	}()
	if err = src.arrived(src.mark.Off); err != nil {
		return err
	}
	src.save()
	if _, err = f.Seek(src.mark.Off, io.SeekStart); err != nil {
		return err
	}
	synced, at := src.mark.Off, time.Now()
	for first := true; first || src.mark.Off < src.mark.Size; first = false {
		var b []byte
		if b, err = src.next(copyPiece); err == nil {
			if _, err = f.Write(b); err == nil {
				err = src.arrived(src.mark.Off + int64(len(b)))
			}
		}
		if diskFull(err) {
			err = errNoSpace
		}
		if last := src.mark.Off == src.mark.Size; err == nil && !last && src.mark.Off-synced < 64<<20 && time.Since(at) < 10*time.Second {
			continue
		}
		// what is written down as arrived is on the disk
		if serr := f.Sync(); serr == nil {
			src.save()
		} else if err == nil {
			err = serr
		}
		if err != nil {
			return err
		}
		synced, at = src.mark.Off, time.Now()
	}
	if err = f.Close(); err != nil {
		return err
	}
	naming.Store(partName(src.mark.ID), true)
	defer naming.Delete(partName(src.mark.ID))
	_ = os.Chtimes(tmp, mtime, mtime)
	err = renameNoReplace(tmp, filepath.Join(dabs, name))
	return err
}

func (s localSide) mkdir(rel string) error {
	dir, name := path.Split(rel)
	dabs, _, err := s.a.resolve(strings.TrimSuffix(dir, "/"))
	if err != nil {
		return err
	}
	return os.Mkdir(filepath.Join(dabs, name), 0o775)
}

type remoteSide struct {
	a *App
	l *remoteLib
}

func (s remoteSide) inner(rel string) (string, error) {
	_, inner, _ := s.a.remoteOf(rel)
	if !s.a.remotePathOK(inner) {
		return "", errNotAllowed
	}
	return inner, nil
}

func (s remoteSide) stat(rel string) (fi fs.FileInfo, err error) {
	in, err := s.inner(rel)
	if err != nil {
		return nil, err
	}
	err = s.l.do(func(c remoteFS) error { fi, err = c.Stat(in); return err })
	return fi, err
}

func (s remoteSide) list(rel string) (out []fs.FileInfo, err error) {
	in, err := s.inner(rel)
	if err != nil {
		return nil, err
	}
	err = s.l.do(func(c remoteFS) error { out, err = c.ReadDir(in); return err })
	return out, err
}

func (s remoteSide) open(rel string) (rc io.ReadCloser, err error) {
	in, err := s.inner(rel)
	if err != nil {
		return nil, err
	}
	err = s.l.do(func(c remoteFS) error { rc, _, err = c.Open(in); return err })
	return rc, err
}

func (s remoteSide) put(ctx context.Context, rel string, src *upSource, mtime time.Time) error {
	in, err := s.inner(rel)
	if err != nil {
		return err
	}
	if err = s.l.put(ctx, in, src, mtime, 30*time.Minute); err != nil && !putOff(ctx) {
		s.l.forget(src)
	}
	return err
}

func (s remoteSide) mkdir(rel string) error {
	in, err := s.inner(rel)
	if err != nil {
		return err
	}
	return s.l.do(func(c remoteFS) error { return c.Mkdir(in) })
}

// ---------- moves ----------

// moveJob moves fromP to toP. It returns the new path, and a job id when the
// move runs in the background (between libraries or mounts).
func (a *App) moveJob(u *User, fromP, toP string) (string, string, error) {
	fl, _, fromRemote := a.remoteOf(fromP)
	tl, _, toRemote := a.remoteOf(toP)
	if fromRemote && toRemote && fl == tl {
		to, err := a.remoteRename(u, fl, fromP, toP)
		return to, "", err
	}
	if !fromRemote && !toRemote {
		to, err := a.moveLocal(u, fromP, toP)
		if !errors.Is(err, errCrossMount) {
			return to, "", err
		}
	}
	return a.startCopy(u, fromP, toP, true)
}

// startCopy checks everything that can be checked up front, then copies (and for
// a move, trashes the original) in the background.
func (a *App) startCopy(u *User, fromP, toP string, move bool) (string, string, error) {
	from, to := cleanRel(fromP), cleanRel(toP)
	if !strings.Contains(from, "/") {
		return "", "", errLibRoot
	}
	if to == from || strings.HasPrefix(to+"/", from+"/") {
		return "", "", errors.New("a folder can't be moved into itself")
	}
	src, dst := a.sideOf(from), a.sideOf(to)
	if !u.canReach(from, permRead) {
		return "", "", errNotAllowed
	}
	fi, err := src.stat(from)
	if err != nil {
		return "", "", errNotAllowed
	}
	if move {
		if !u.can(from, permWrite) {
			return "", "", errNoWrite
		}
		if fi.IsDir() && !u.canWriteTree(from) {
			return "", "", errHasLocked
		}
		if _, ok := src.(localSide); ok {
			if _, _, _, err := a.existingWritable(u, from); err != nil {
				return "", "", err
			}
		}
	} else if !fi.IsDir() && !u.can(from, permRead) {
		return "", "", errNotAllowed
	}
	dir, name := path.Split(to)
	dir = strings.TrimSuffix(dir, "/")
	if err := a.validName(name); err != nil {
		return "", "", err
	}
	if !u.canReach(dir, permRead) {
		return "", "", errNotAllowed
	}
	if !u.can(to, permWrite) {
		return "", "", errNoWrite
	}
	if _, ok := dst.(localSide); ok {
		if _, _, err := a.writableDir(u, dir); err != nil {
			return "", "", err
		}
	} else if dfi, err := dst.stat(dir); err != nil || !dfi.IsDir() {
		return "", "", errNotAllowed
	}
	if _, err := dst.stat(to); err == nil {
		return "", "", errExists
	}
	j := &job{ID: randSlug(12), From: from, To: to, Move: move, State: "counting", Started: now(), userID: u.ID}
	a.jobs.add(j)
	go a.runCopy(u, j, src, dst, fi)
	return to, j.ID, nil
}

func (a *App) runCopy(u *User, j *job, src, dst side, top fs.FileInfo) {
	a.jobs.sem <- struct{}{}
	defer func() { <-a.jobs.sem }()
	fail := func(err error) {
		a.jobs.update(j, func(j *job) { j.State, j.Error, j.Ended = "failed", err.Error(), now() })
	}
	// count first, so progress means something
	var total int64
	var files int
	var count func(rel string, fi fs.FileInfo)
	count = func(rel string, fi fs.FileInfo) {
		if !fi.IsDir() {
			if u.can(rel, permRead) {
				total += fi.Size()
				files++
			}
			return
		}
		kids, _ := src.list(rel)
		for _, k := range kids {
			if a.validName(k.Name()) == nil && u.canReach(rel+"/"+k.Name(), permRead) {
				count(rel+"/"+k.Name(), k)
			}
		}
	}
	count(j.From, top)
	a.jobs.update(j, func(j *job) { j.State, j.Total, j.Files = "copying", total, files })

	var copyTree func(from, to string, fi fs.FileInfo) error
	copyTree = func(from, to string, fi fs.FileInfo) error {
		if fi.IsDir() {
			if err := dst.mkdir(to); err != nil && !errors.Is(err, fs.ErrExist) {
				return fmt.Errorf("couldn't make the folder %s: %w", to, err)
			}
			kids, err := src.list(from)
			if err != nil {
				return fmt.Errorf("couldn't read %s: %w", from, err)
			}
			for _, k := range kids {
				kf, kt := from+"/"+k.Name(), to+"/"+k.Name()
				if a.validName(k.Name()) != nil || !u.canReach(kf, permRead) {
					continue
				}
				if !u.can(kt, permWrite) {
					return fmt.Errorf("%w: %s", errNoWrite, kt)
				}
				if err := copyTree(kf, kt, k); err != nil {
					return err
				}
			}
			return nil
		}
		if !u.can(from, permRead) {
			a.jobs.update(j, func(j *job) { j.Skipped++ })
			return nil
		}
		rd := &rereader{open: func(off int64) (io.ReadCloser, error) { return openAt(src, from, off) },
			add: func(n int) { a.jobs.update(j, func(j *job) { j.Done += int64(n) }) }}
		defer rd.Close()
		err := dst.put(context.Background(), to, &upSource{mark: upMark{Size: fi.Size(), Mtime: fi.ModTime().UnixMilli()}, open: rd.from}, fi.ModTime())
		if err != nil {
			return fmt.Errorf("couldn't copy %s: %w", path.Base(from), err)
		}
		a.jobs.update(j, func(j *job) { j.FilesDone++ })
		return nil
	}
	err := copyTree(j.From, j.To, top)
	a.refreshAfterCopy(j.To)
	if err != nil {
		fail(err)
		return
	}
	if j.Move {
		skipped := 0
		a.jobs.update(j, func(j *job) { j.State = "cleaning"; skipped = j.Skipped })
		if skipped > 0 {
			// something stayed behind, so the original can't go
			fail(fmt.Errorf("copied, but %d file(s) you can't read were left where they were", skipped))
			return
		}
		if _, _, err := a.trash(u, j.From, nil, nil); err != nil {
			fail(fmt.Errorf("copied, but the original couldn't be deleted: %w", err))
			return
		}
		a.refreshAfterCopy(j.From)
	}
	a.jobs.update(j, func(j *job) { j.State, j.Ended = "done", now() })
}

func (a *App) refreshAfterCopy(rel string) {
	if _, _, ok := a.remoteOf(rel); !ok {
		a.idx.Refresh(path.Dir(rel), rel)
	}
}

type progressReader struct {
	r   io.Reader
	add func(int)
}

// Seek is for sending the same piece again.
func (p *progressReader) Seek(off int64, whence int) (int64, error) { return seekIn(p.r, off, whence) }

func seekIn(r io.Reader, off int64, whence int) (int64, error) {
	if s, ok := r.(io.Seeker); ok {
		return s.Seek(off, whence)
	}
	return 0, errors.ErrUnsupported
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	if n > 0 {
		p.add(n)
	}
	return n, err
}

func openAt(s side, rel string, off int64) (io.ReadCloser, error) {
	rc, err := s.open(rel)
	if err != nil || off == 0 {
		return rc, err
	}
	sk, ok := rc.(io.Seeker)
	if ok {
		_, err = sk.Seek(off, io.SeekStart)
	}
	if !ok || err != nil {
		rc.Close()
		return nil, fmt.Errorf("couldn't read %s from the middle", path.Base(rel))
	}
	return rc, nil
}

// rereader opens a file again wherever a copy has to go on, and counts each byte once.
type rereader struct {
	open func(off int64) (io.ReadCloser, error)
	add  func(int)
	rc   io.ReadCloser
	at   int64
}

func (r *rereader) from(off int64) (io.Reader, error) {
	r.Close()
	rc, err := r.open(off)
	if err != nil {
		return nil, err
	}
	r.add(int(off - r.at))
	r.rc, r.at = rc, off
	return r, nil
}

func (r *rereader) Read(b []byte) (int, error) {
	n, err := r.rc.Read(b)
	if n > 0 {
		r.at += int64(n)
		r.add(n)
	}
	return n, err
}

func (r *rereader) Close() {
	if r.rc != nil {
		_ = r.rc.Close()
		r.rc = nil
	}
}
