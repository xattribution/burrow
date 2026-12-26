package main

// Copying between this NAS and a person's other devices, or between two of those, for the
// web UI. It runs here, as a job of that person's account, so nobody else sees it and it
// ends with the account. When this Burrow restarts, it goes on where it was. On this NAS the person's folder access counts, read again while
// it runs; another device decides for itself what this one may do there.
//
// A device that goes away is waited for. Reading goes on at the byte where it stopped, and
// what was sent waits on the other device as an unfinished upload. Nothing is replaced, and
// a file that can't be copied is named and left out without stopping the others.

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	copiesAtOnce = 3 // per account, not counting those that wait for a device
	copiesOpen   = 50
	copyPiece    = 4 << 20 // what a cut connection costs at most
	copySmall    = 12      // files up to that size under way at once: most of their time is spent waiting for answers
	copyRowMax   = 50      // failures in a row that end a copy: something is wrong with more than one file
	copyProblems = 20      // how many are kept to be shown
)

var (
	copyStall    = time.Minute // a device that went to sleep in the middle doesn't say so
	copyPatience = uploadKeep  // as long as the part over there is kept

	errCopyChanged = errors.New("it was changed while it was being copied")
	errCopyUnread  = errors.New("the device can't read that file to its end")
	errCopyPlace   = errors.New("choose a folder to copy into")
	errCopyInside  = errors.New("a folder can't be copied into itself")
)

// stopCopy is an error that ends the whole copy, not just one file.
type stopCopy struct{ error }

func (s stopCopy) Unwrap() error { return s.error }

func endsCopy(err error) bool {
	var st stopCopy
	var es *errStatus
	return errors.As(err, &st) || errors.Is(err, errNoSpace) || errors.As(err, &es) && es.Status == http.StatusInsufficientStorage
}

type copyPlace struct{ Device, Path string } // Device is "" for this NAS

// copySide is one end of a copy. Each call checks for itself that it's allowed.
type copySide interface {
	stat(ctx context.Context, rel string) (fs.FileInfo, error)
	list(ctx context.Context, rel string) ([]fs.FileInfo, error)
	// open reads the version fi describes from the byte off on, or fails.
	open(ctx context.Context, rel string, fi fs.FileInfo, off int64) (io.ReadCloser, error)
	// room: may something called name be made in dir, and is the name free?
	room(ctx context.Context, dir, name string) error
	mkdir(ctx context.Context, rel string) error
	put(ctx context.Context, rel string, src *upSource, fi fs.FileInfo) error
}

func sameVersion(a, b fs.FileInfo) bool {
	return a.Size() == b.Size() && a.ModTime().Unix() == b.ModTime().Unix()
}

// ---------- this NAS ----------

type nasSide struct {
	a   *App
	uid int64
	mu  sync.Mutex
	u   *User
	at  time.Time
}

// can asks the person's access as it is now: a copy can run for hours.
func (s *nasSide) can(ask func(*User) bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Since(s.at) > time.Second {
		s.u, s.at = s.a.activeUser(s.uid), time.Now()
	}
	return s.u != nil && ask(s.u)
}

func (s *nasSide) sees(rel string, dir bool) bool {
	return s.can(func(u *User) bool { return u.can(rel, permRead) || dir && u.canReach(rel, permRead) })
}

func (s *nasSide) stat(_ context.Context, rel string) (fs.FileInfo, error) {
	fi, err := s.a.sideOf(rel).stat(rel)
	if err != nil {
		return nil, err
	}
	if !s.sees(rel, fi.IsDir()) || !fi.IsDir() && !fi.Mode().IsRegular() {
		return nil, errNotAllowed
	}
	return fi, nil
}

func (s *nasSide) list(_ context.Context, rel string) ([]fs.FileInfo, error) {
	if !s.sees(rel, true) {
		return nil, errNotAllowed
	}
	all, err := s.a.sideOf(rel).list(rel)
	out := all[:0]
	for _, fi := range all {
		if s.a.validName(fi.Name()) == nil && s.sees(rel+"/"+fi.Name(), fi.IsDir()) {
			out = append(out, fi)
		}
	}
	return out, err
}

func (s *nasSide) open(ctx context.Context, rel string, fi fs.FileInfo, off int64) (io.ReadCloser, error) {
	if !s.sees(rel, false) {
		return nil, errNotAllowed
	}
	rc, err := openAt(s.a.sideOf(rel), rel, off)
	if err != nil {
		return nil, err
	}
	return &steady{rc, ctx, func() error {
		if is, err := s.stat(ctx, rel); err != nil || !sameVersion(is, fi) {
			return errCopyChanged
		}
		return nil
	}}, nil
}

// steady doesn't let a file end well that is another one by then.
type steady struct {
	io.ReadCloser
	ctx  context.Context
	same func() error
}

func (r *steady) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.ReadCloser.Read(b)
	if err == io.EOF {
		if e := r.same(); e != nil {
			err = e
		}
	}
	return n, err
}

func (s *nasSide) mayMake(rel string) error {
	if err := s.a.validName(path.Base(rel)); err != nil {
		return err
	}
	if !s.can(func(u *User) bool { return u.can(rel, permWrite) }) {
		return errNoWrite
	}
	return nil
}

func (s *nasSide) room(_ context.Context, dir, name string) error {
	if dir == "" {
		return errCopyPlace
	}
	to := dir + "/" + name
	if !s.sees(dir, true) {
		return errNotAllowed
	}
	if err := s.mayMake(to); err != nil {
		return err
	}
	d := s.a.sideOf(dir)
	if _, local := d.(localSide); local {
		var err error
		s.can(func(u *User) bool { _, _, err = s.a.writableDir(u, dir); return err == nil })
		if err != nil {
			return err
		}
	} else if fi, err := d.stat(dir); err != nil || !fi.IsDir() {
		return errNotAllowed
	}
	if _, err := d.stat(to); err == nil {
		return errExists
	}
	return nil
}

func (s *nasSide) mkdir(_ context.Context, rel string) error {
	if err := s.mayMake(rel); err != nil {
		return err
	}
	return taken(s.a.sideOf(rel).mkdir(rel))
}

func (s *nasSide) put(ctx context.Context, rel string, src *upSource, fi fs.FileInfo) error {
	if err := s.mayMake(rel); err != nil {
		return err
	}
	return taken(s.a.sideOf(rel).put(ctx, rel, src, fi.ModTime()))
}

func taken(err error) error {
	if errors.Is(err, fs.ErrExist) {
		return errExists
	}
	return err
}

// ---------- a file the app was given ----------

// fromApp as the device of a copy: From is a file or folder on this computer that need not
// be in a shared one, like what is dropped on the window. A path that isn't absolute is in
// the folder where the app on a phone puts what is to be sent.
const fromApp = "file"

type fileSide struct{ dir string }

func (s fileSide) at(p string) (string, error) {
	switch {
	case filepath.IsAbs(p):
		return filepath.Clean(p), nil
	case s.dir != "" && filepath.IsLocal(p):
		return filepath.Join(s.dir, p), nil
	}
	return "", errNotAllowed
}

func (s fileSide) stat(_ context.Context, p string) (fs.FileInfo, error) {
	at, err := s.at(p)
	if err != nil {
		return nil, err
	}
	fi, err := os.Lstat(at)
	if err == nil && !fi.IsDir() && !fi.Mode().IsRegular() {
		return nil, errNotAllowed
	}
	return fi, err
}

func (s fileSide) list(_ context.Context, p string) (out []fs.FileInfo, err error) {
	at, err := s.at(p)
	if err != nil {
		return nil, err
	}
	des, err := os.ReadDir(at)
	for _, d := range des {
		if fi, err := d.Info(); err == nil && (fi.IsDir() || fi.Mode().IsRegular()) && d.Name() != ".DS_Store" {
			out = append(out, fi)
		}
	}
	return out, err
}

func (s fileSide) open(ctx context.Context, p string, fi fs.FileInfo, off int64) (io.ReadCloser, error) {
	at, err := s.at(p)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(at)
	if err != nil {
		return nil, err
	}
	if _, err := f.Seek(off, io.SeekStart); err != nil {
		f.Close()
		return nil, err
	}
	return &steady{f, ctx, func() error {
		if is, err := s.stat(ctx, p); err != nil || !sameVersion(is, fi) {
			return errCopyChanged
		}
		return nil
	}}, nil
}

// done takes away what the app had put there only to be sent.
func (s fileSide) done(p string) {
	if at, err := s.at(p); err == nil && !filepath.IsAbs(p) && filepath.Clean(p) != "." {
		_ = os.RemoveAll(at)
		if box := filepath.Dir(at); box != filepath.Clean(s.dir) {
			_ = os.Remove(box) // if nothing else is in it
		}
	}
}

func (s fileSide) room(context.Context, string, string) error { return errNotAllowed }
func (s fileSide) mkdir(context.Context, string) error        { return errNotAllowed }
func (s fileSide) put(context.Context, string, *upSource, fs.FileInfo) error {
	return errNotAllowed
}

// ---------- another device ----------

type peerSide struct {
	c    *acct
	id   string
	name string
	kind string
	link string       // reads only what a link to this path lets a visitor see
	once bool         // don't wait: someone is waiting for the answer
	away func(string) // told while the device is waited for, and with "" when it's back
}

func (c *acct) peerSide(id string) (*peerSide, error) {
	r, _, ok := c.ready()
	if !ok || !r.Has(id) {
		return nil, errPeerGone
	}
	s := &peerSide{c: c, id: id, kind: r.Devices[id].Kind, once: true}
	c.mu.Lock()
	defer c.mu.Unlock()
	if d := c.devices[id]; d != nil {
		s.name = d.P.Name
	}
	if s.name == "" {
		s.name = "the other device"
	}
	return s, nil
}

// lost: the device wasn't reached or stopped answering, which says nothing about the file.
func lost(ctx context.Context, err error) bool {
	var es *errStatus
	var st stopCopy
	return err != nil && ctx.Err() == nil && !errors.As(err, &es) && !errors.As(err, &st) && !errors.Is(err, errCopyChanged) && !errors.Is(err, errCopyUnread) && !errors.Is(err, errFork)
}

// await returns when the device answers again. tries counts how often in a row that
// didn't help.
func (s *peerSide) await(ctx context.Context, err error, tries int) error {
	if s.once {
		return err
	}
	if tries >= 8 {
		return stopCopy{fmt.Errorf("the connection to %s keeps breaking off", s.name)}
	}
	defer s.away("")
	start := time.Now()
	for wait := 500 * time.Millisecond; ; wait = min(2*wait, 5*time.Second) {
		if !sleep(ctx, wait) {
			return ctx.Err()
		}
		if r, _, ok := s.c.ready(); ok && !r.Has(s.id) {
			return stopCopy{fmt.Errorf("%s isn't on your account any more", s.name)}
		}
		pe, err := s.c.peer(s.id)
		if err == nil {
			pctx, cancel := context.WithTimeout(ctx, 20*time.Second)
			err = pe.json(pctx, "GET", "/api/jobs", nil, nil)
			cancel()
		}
		var es *errStatus
		switch {
		case err == nil || errors.As(err, &es):
			return nil
		case errors.Is(err, errFork):
			return stopCopy{err}
		case time.Since(start) > copyPatience:
			return stopCopy{fmt.Errorf("%s was away for too long", s.name)}
		}
		s.away(s.id)
	}
}

// ask sends one request, again if need be. again says it was sent more than once, so the
// device may have done it before.
func (s *peerSide) ask(ctx context.Context, method, uri string, in, out any) (again bool, err error) {
	for try := 0; ; try++ {
		pe, err := s.c.peer(s.id)
		if err == nil {
			limit := 3 * time.Minute
			if strings.HasPrefix(uri, "/api/uploads") {
				limit = askLimit(uri)
			}
			actx, cancel := context.WithTimeout(ctx, limit)
			err = pe.json(actx, method, uri, in, out)
			cancel()
		}
		if !lost(ctx, err) {
			return try > 0, err
		}
		if err = s.await(ctx, err, try); err != nil {
			return try > 0, err
		}
	}
}

func answered(err error, code int) bool {
	var es *errStatus
	return errors.As(err, &es) && es.Status == code
}

type peerFile struct{ remoteInfo }

func (f peerFile) ModTime() time.Time { return time.UnixMilli(infoOf(f.e).Mtime) }

func (s *peerSide) stat(ctx context.Context, rel string) (fs.FileInfo, error) {
	var in struct{ Entry Entry }
	uri := "/api/info?path=" + url.QueryEscape(rel)
	if s.link != "" {
		uri = s.linkURI("page", rel)
	}
	if _, err := s.ask(ctx, "GET", uri, nil, &in); err != nil {
		return nil, err
	}
	in.Entry.Size = max(in.Entry.Size, 0)
	return peerFile{remoteInfo{in.Entry}}, nil
}

func (s *peerSide) ls(ctx context.Context, rel string) (es []Entry, canWrite bool, err error) {
	var ls struct {
		Entries  []Entry
		CanWrite bool `json:"can_write"`
	}
	uri := "/api/ls?path=" + url.QueryEscape(rel)
	if s.link != "" {
		uri = s.linkURI("page", rel)
	}
	_, err = s.ask(ctx, "GET", uri, nil, &ls)
	return ls.Entries, ls.CanWrite, err
}

func (s *peerSide) linkURI(what, rel string) string {
	return linkURI(what, s.link, strings.TrimPrefix(strings.TrimPrefix(rel, s.link), "/"))
}

func (s *peerSide) list(ctx context.Context, rel string) ([]fs.FileInfo, error) {
	if len(rel) > 8000 { // no real folder is this deep
		return nil, errBadName
	}
	es, _, err := s.ls(ctx, rel)
	out := make([]fs.FileInfo, 0, len(es))
	for _, e := range es {
		if e.Name != "" && e.Name != "." && e.Name != ".." && !strings.ContainsAny(e.Name, "/\x00") && e.Size >= 0 {
			out = append(out, peerFile{remoteInfo{e}})
		}
	}
	return out, err
}

func (s *peerSide) room(ctx context.Context, dir, name string) error {
	if dir == "" {
		return errCopyPlace
	}
	es, canWrite, err := s.ls(ctx, dir)
	if err != nil {
		return err
	}
	if !canWrite {
		return errNoWrite
	}
	for _, e := range es {
		// there "Photos" and "photos" are one folder, and a large file would hear of it last
		if e.Name == name || (s.kind == "windows" || s.kind == "mac") && strings.EqualFold(e.Name, name) {
			return errExists
		}
	}
	return nil
}

func (s *peerSide) mkdir(ctx context.Context, rel string) error {
	again, err := s.ask(ctx, "POST", "/api/fs/mkdir", map[string]any{"path": rel}, nil)
	if again && answered(err, http.StatusConflict) { // made the first time, and only the answer was lost
		if fi, serr := s.stat(ctx, rel); serr == nil && fi.IsDir() {
			return nil
		}
	}
	return err
}

func (s *peerSide) open(ctx context.Context, rel string, fi fs.FileInfo, off int64) (io.ReadCloser, error) {
	return &peerReader{ctx: ctx, s: s, rel: rel, fi: fi, off: off}, nil
}

// peerReader reads a file on another device and connects again whenever it has to.
type peerReader struct {
	ctx   context.Context
	s     *peerSide
	rel   string
	fi    fs.FileInfo
	off   int64
	tries int
	short int // answers in a row that ended too early

	body   io.ReadCloser
	cancel context.CancelFunc
	watch  *time.Timer
}

func (r *peerReader) Read(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	for {
		left := r.fi.Size() - r.off
		if left <= 0 {
			return 0, io.EOF
		}
		var err error
		if r.body == nil {
			err = r.connect()
		} else {
			var n int
			n, err = r.body.Read(b[:min(int64(len(b)), left)])
			r.watch.Reset(copyStall)
			if n > 0 {
				r.off += int64(n)
				r.tries, r.short = 0, 0
				return n, nil
			}
			// A line that broke says so. This is the device having no more to give: its disk
			// can't read on, or the file got shorter, which the next answer tells.
			if err == io.EOF {
				if r.short++; r.short > 2 {
					err = errCopyUnread
				}
			}
		}
		if err == nil {
			continue
		}
		_ = r.Close()
		if r.ctx.Err() != nil {
			return 0, r.ctx.Err()
		}
		if !lost(r.ctx, err) {
			return 0, err
		}
		if err = r.s.await(r.ctx, err, r.tries); err != nil {
			return 0, err
		}
		r.tries++
	}
}

func (r *peerReader) connect() error {
	pe, err := r.s.c.peer(r.s.id)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(r.ctx)
	r.cancel, r.watch = cancel, time.AfterFunc(copyStall, cancel)
	uri := "/api/raw?path=" + url.QueryEscape(r.rel)
	if r.s.link != "" {
		uri = r.s.linkURI("raw", r.rel)
	}
	resp, err := pe.get(ctx, uri, map[string]string{"Range": fmt.Sprintf("bytes=%d-", r.off)})
	if err != nil {
		return err
	}
	r.body = resp.Body
	switch resp.Status {
	case http.StatusPartialContent:
	case http.StatusRequestedRangeNotSatisfiable:
		return errCopyChanged
	default:
		return replyErr(resp)
	}
	span, total, _ := strings.Cut(resp.Header["Content-Range"], "/")
	size, err := strconv.ParseInt(total, 10, 64)
	t, terr := http.ParseTime(resp.Header["Last-Modified"])
	if err != nil || size != r.fi.Size() || terr != nil || t.Unix() != r.fi.ModTime().Unix() || !strings.HasPrefix(span, fmt.Sprintf("bytes %d-", r.off)) {
		return errCopyChanged
	}
	return nil
}

func (r *peerReader) Close() error {
	if r.cancel != nil {
		r.watch.Stop()
		r.cancel()
	}
	if r.body != nil {
		_ = r.body.Close()
	}
	r.body, r.cancel = nil, nil
	return nil
}

func replyErr(resp *peerResp) error {
	b, _ := readAllLimited(resp.Body, 4096)
	var e struct{ Error string }
	_ = json.Unmarshal(b, &e)
	if e.Error == "" {
		e.Error = fmt.Sprintf("the device answered with error %d", resp.Status)
	}
	return &errStatus{resp.Status, e.Error}
}

// put sends r, which mark says where to begin, if anywhere.
func (s *peerSide) put(ctx context.Context, rel string, src *upSource, fi fs.FileInfo) (err error) {
	defer func() {
		if id := src.mark.ID; err != nil && id != "" && !putOff(ctx) { // if it can't be told now, the device clears it away after a week
			go func() {
				dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
				defer cancel()
				if pe, err := s.c.peer(s.id); err == nil {
					_ = pe.json(dctx, "DELETE", "/api/uploads/"+url.PathEscape(id), nil, nil)
				}
			}()
			src.forget()
		}
	}()
	_, err = sendUp(ctx, peerWire{s}, src, upTo{Dir: path.Dir(rel), Name: path.Base(rel), Conflict: "fail", ExpectSize: -1, ExpectMtime: -1})
	if errors.Is(err, errUploadGone) || answered(err, http.StatusConflict) { // in place already, and only the answer was lost?
		if is, serr := s.stat(ctx, rel); serr == nil && !is.IsDir() && sameVersion(is, fi) {
			return nil
		}
	}
	return err
}

type peerWire struct{ s *peerSide }

func (w peerWire) ask(ctx context.Context, method, uri string, in, out any) error {
	_, err := w.s.ask(ctx, method, uri, in, out)
	return err
}

func (w peerWire) put(ctx context.Context, uri string, body io.Reader, n int64, out any) error {
	return w.s.c.sendPiece(ctx, w.s.id, uri, body, n, out)
}

func (w peerWire) old() *atomic.Bool { return w.s.c.oldUploads(w.s.id) }

// oldUploads remembers of a device that it doesn't take files in one request.
func (c *acct) oldUploads(id string) *atomic.Bool {
	if pe, err := c.peer(id); err == nil {
		return &pe.oldUp
	}
	return new(atomic.Bool)
}

func (w peerWire) again(ctx context.Context, err error, try int) error {
	if !lost(ctx, err) {
		return err
	}
	return w.s.await(ctx, err, try)
}

// sendPiece sends one piece of a file to the device id, and gives up once nothing moves.
func (c *acct) sendPiece(ctx context.Context, id, uri string, piece io.Reader, n int64, out any) error {
	pe, err := c.peer(id)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	watch := time.AfterFunc(copyStall, cancel)
	defer watch.Stop()
	body := &progressReader{r: piece, add: func(int) { watch.Reset(copyStall) }}
	resp, err := pe.do(ctx, "PUT", uri, nil, body, n)
	if err != nil {
		if errors.Is(err, context.Canceled) { // by watch, or the caller sees it for itself
			err = errPeerOffline
		}
		return err
	}
	defer resp.Body.Close()
	if resp.Status != http.StatusOK {
		return replyErr(resp)
	}
	if out == nil {
		return nil
	}
	b, err := readAllLimited(resp.Body, 64<<10)
	if err != nil {
		return errPeerOffline
	}
	return json.Unmarshal(b, out)
}

// ---------- the copy ----------

// errCopyEnded is why a copy stops that isn't to go on later.
var (
	errCopyEnded  = errors.New("canceled")
	errCopyPaused = errors.New("paused") // it goes on when the person says so
)

// putOff: ctx ended because this Burrow stops, or the account does for now. The copy goes
// on from where it is at the next start.
func putOff(ctx context.Context) bool {
	return ctx.Err() != nil && !errors.Is(context.Cause(ctx), errCopyEnded)
}

const copiesSchema = `
CREATE TABLE IF NOT EXISTS copies (
  id TEXT PRIMARY KEY,
  user_id INTEGER NOT NULL,
  me TEXT NOT NULL,
  from_dev TEXT NOT NULL,
  from_path TEXT NOT NULL,
  to_dev TEXT NOT NULL,
  to_path TEXT NOT NULL,
  started INTEGER NOT NULL,
  file TEXT NOT NULL DEFAULT '',
  mark TEXT NOT NULL DEFAULT ''
);
`

type copyRun struct {
	c        *acct
	j        *job
	ctx      context.Context
	src, dst copySide
	small    chan struct{} // for each small file under way
	mu       sync.Mutex
	row      int    // failures since the last file that arrived
	room     string // the folder here in which there is room for all of it, see heldSpace

	// of a copy that goes on, after a restart or with a folder that is there already
	resumed bool
	last    string // the file it was at
	mark    upMark
}

// goOnCopies takes up the copies that were under way when this Burrow stopped.
func (c *acct) goOnCopies() {
	_, _ = c.a.st.exec(`DELETE FROM copies WHERE user_id=? AND me<>?`, c.person(), c.myID())
	rows, err := c.a.st.db.Query(`SELECT id,from_dev,from_path,to_dev,to_path,started,file,mark,paused FROM copies WHERE user_id=? ORDER BY started`, c.person())
	if err != nil {
		return
	}
	var rs []*copyRun
	for rows.Next() {
		j, mark := &job{State: "queued", userID: c.person()}, ""
		r := &copyRun{c: c, j: j, resumed: true}
		if rows.Scan(&j.ID, &j.FromDevice, &j.From, &j.ToDevice, &j.To, &j.Started, &r.last, &mark, &j.held) == nil {
			_ = json.Unmarshal([]byte(mark), &r.mark)
			rs = append(rs, r)
		}
	}
	rows.Close()
	for _, r := range rs {
		if r.j.held {
			r.j.State, r.j.cancel = "paused", func() {}
			c.copies.add(r.j)
			continue
		}
		if r.goOn() != nil { // a device that isn't on the account any more
			r.forget()
			continue
		}
		c.copies.add(r.j)
		r.start(nil)
	}
}

func (r *copyRun) goOn() (err error) {
	r.begin()
	if r.src, err = r.c.copySide(copyPlace{r.j.FromDevice, r.j.From}, r.away); err == nil {
		r.dst, err = r.c.copySide(copyPlace{r.j.ToDevice, r.j.To}, r.away)
	}
	r.forLink()
	return err
}

// forLink lets the two sides of a copy for a link know of each other.
func (r *copyRun) forLink() {
	k, ok := r.dst.(*keptSide)
	if p, far := r.src.(*peerSide); ok && far {
		p.link, k.from = r.j.From, p
		k.had = func(n int64) { r.set(func(j *job) { j.Done += n }) }
	}
}

// pauseCopy stops a copy so that it can go on from there.
func (c *acct) pauseCopy(id string) error {
	js := &c.copies
	js.mu.Lock()
	defer js.mu.Unlock()
	j := js.m[id]
	if j == nil || j.Ended > 0 {
		return errCopyOver
	}
	if !j.held {
		_, _ = c.a.st.exec(`UPDATE copies SET paused=1 WHERE id=?`, id)
		j.held = true
		j.pause()
	}
	return nil
}

func (c *acct) resumeCopy(id string) error {
	js := &c.copies
	js.mu.Lock()
	j := js.m[id]
	if j == nil || j.Ended > 0 {
		js.mu.Unlock()
		return errCopyOver
	}
	if !j.held {
		js.mu.Unlock()
		return nil
	}
	if j.State != "paused" { // it is still putting down what it had in hand
		js.mu.Unlock()
		return errCopyBusy
	}
	r, mark := &copyRun{c: c, j: j, resumed: true}, ""
	if c.a.st.db.QueryRow(`SELECT file,mark FROM copies WHERE id=?`, id).Scan(&r.last, &mark) != nil {
		js.mu.Unlock()
		return errCopyOver
	}
	_ = json.Unmarshal([]byte(mark), &r.mark)
	if err := r.goOn(); err != nil {
		js.mu.Unlock()
		return err
	}
	_, _ = c.a.st.exec(`UPDATE copies SET paused=0 WHERE id=?`, id)
	j.held, j.State, j.Done, j.FilesDone, j.Problems, j.marks = false, "queued", 0, 0, nil, nil
	js.mu.Unlock()
	r.start(nil)
	return nil
}

var (
	errCopyOver = errors.New("that copy isn't there any more")
	errCopyBusy = errors.New("it is just stopping; try again in a moment")
)

func (r *copyRun) begin() {
	ctx, stop := context.WithCancelCause(r.c.life)
	r.ctx, r.j.cancel, r.j.pause = ctx, func() { stop(errCopyEnded) }, func() { stop(errCopyPaused) }
	r.small = make(chan struct{}, copySmall)
}

func (r *copyRun) start(top fs.FileInfo) {
	for _, s := range []copySide{r.src, r.dst} {
		if p, ok := s.(*peerSide); ok {
			p.once = false
		}
	}
	r.c.work.Add(1)
	go func() {
		defer r.c.work.Done()
		r.run(top)
	}()
}

func (r *copyRun) forget() {
	_, _ = r.c.a.st.exec(`DELETE FROM copies WHERE id=?`, r.j.ID)
}

func (c *acct) copySide(p copyPlace, away func(string)) (copySide, error) {
	if p.Device == fromApp {
		if !c.a.cfg.App || c.uid != 0 { // a server's users have their own folders and nothing else on it
			return nil, errNotAllowed
		}
		return fileSide{c.a.cfg.SendDir}, nil
	}
	if p.Device == forLink {
		k, err := c.a.keptSide(p.Path)
		if err != nil || k.s.OwnerID != c.person() {
			return nil, cmp.Or(err, errNotAllowed)
		}
		return k, nil
	}
	if p.Device == "" {
		return &nasSide{a: c.a, uid: c.person()}, nil
	}
	s, err := c.peerSide(p.Device)
	if err != nil {
		return nil, err
	}
	s.away = away
	return s, nil
}

// startCopy checks what can be checked at once and leaves the rest to a job. to is the new
// file or folder itself. With more, a folder that is there already gets what it lacks;
// nothing in it is replaced.
func (c *acct) startCopy(ctx context.Context, from, to copyPlace, more bool) (string, error) {
	for _, p := range []*copyPlace{&from, &to} {
		if p.Device == fromApp {
			continue
		}
		if p.Path = cleanRel(p.Path); p.Device == "this" || p.Device == c.myID() {
			p.Device = ""
		}
	}
	if from.Path == "" {
		return "", errNotAllowed
	}
	if from.Device == to.Device && strings.HasPrefix(to.Path+"/", from.Path+"/") {
		if to.Path == from.Path {
			return "", errExists
		}
		return "", errCopyInside
	}
	j := &job{ID: randSlug(12), From: from.Path, FromDevice: from.Device, To: to.Path, ToDevice: to.Device, State: "queued", Started: now(), userID: c.person()}
	r := &copyRun{c: c, j: j}
	r.begin()
	fi, err := func() (fi fs.FileInfo, err error) {
		if r.src, err = c.copySide(from, r.away); err != nil {
			return
		}
		if r.dst, err = c.copySide(to, r.away); err != nil {
			return
		}
		r.forLink()
		if fi, err = r.src.stat(ctx, from.Path); err != nil {
			return
		}
		dir, name := path.Split(to.Path)
		err = r.dst.room(ctx, strings.TrimSuffix(dir, "/"), name)
		if errors.Is(err, errExists) && fi.IsDir() {
			if is, serr := r.dst.stat(ctx, to.Path); serr == nil && is.IsDir() {
				if err = error(folderThere{errExists}); more {
					r.resumed, err = true, nil
				}
			}
		}
		return fi, err
	}()
	if err == nil && !c.copies.addUpTo(j, copiesOpen) {
		err = errors.New("too many copies are under way; let some finish first")
	}
	if err != nil {
		j.cancel()
		return "", err
	}
	_, _ = c.a.st.exec(`INSERT INTO copies(id,user_id,me,from_dev,from_path,to_dev,to_path,started) VALUES(?,?,?,?,?,?,?,?)`, j.ID, c.person(), c.myID(), from.Device, from.Path, to.Device, to.Path, j.Started)
	c.changed() // the other pages this person has open ask for the list then
	r.start(fi)
	return j.ID, nil
}

// folderThere is errExists when both are folders, so that one can go on with the other.
type folderThere struct{ error }

func (f folderThere) Unwrap() error { return f.error }

func (r *copyRun) set(fn func(*job)) { r.c.copies.update(r.j, fn) }

func (r *copyRun) away(id string) {
	r.set(func(j *job) {
		if j.Away = id; id != "" {
			j.State = "waiting"
		} else if j.State == "waiting" {
			j.State = "copying"
			if j.Files == 0 {
				j.State = "counting"
			}
		}
	})
}

func (r *copyRun) run(top fs.FileInfo) {
	defer r.c.changed()
	defer r.j.cancel()
	for !r.c.copies.begin(r.j, copiesAtOnce) {
		if !sleep(r.ctx, 300*time.Millisecond) {
			break
		}
	}
	var files int
	var total int64
	var err error
	if top == nil {
		top, err = r.src.stat(r.ctx, r.j.From)
	}
	if err == nil {
		files, total, err = r.count(r.j.From, top)
	}
	if err == nil {
		r.set(func(j *job) { j.State, j.Files, j.Total = "copying", files, total })
		var have fs.FileInfo
		if r.resumed {
			have, _ = r.dst.stat(r.ctx, r.j.To)
		}
		if err = r.hold(total, have); err == nil {
			err = r.tree(r.j.From, r.j.To, top, have)
		}
		r.c.a.copying.Delete(r)
	}
	if r.j.ToDevice == forLink {
		defer r.keptEnded(err)
	}
	if !putOff(r.ctx) {
		r.forget()
		if s, mine := r.src.(fileSide); mine && err == nil && len(r.j.Problems) == 0 {
			s.done(r.j.From)
		}
	}
	if r.j.ToDevice == "" {
		r.c.a.refreshAfterCopy(r.j.To)
	}
	if errors.Is(context.Cause(r.ctx), errCopyPaused) {
		r.set(func(j *job) { j.State, j.Away = "paused", "" })
		return
	}
	r.set(func(j *job) {
		j.State, j.Away, j.Ended = "done", "", now()
		j.Skipped = max(j.Files-j.FilesDone, len(j.Problems))
		switch {
		case r.ctx.Err() != nil:
			j.State = "canceled"
		case err != nil:
			j.State, j.Error = "failed", sentence(err)+"."
		case len(j.Problems) > 0 && j.FilesDone == 0:
			j.State, j.Error = "failed", j.Problems[0].Error
		}
	})
}

// hold sees to it that there is room here for all of it, and keeps that room.
func (r *copyRun) hold(total int64, have fs.FileInfo) error {
	if r.j.ToDevice != "" {
		return nil // the device looks at each file
	}
	if _, _, far := r.c.a.remoteOf(r.j.To); far {
		return nil
	}
	dir, _, err := r.c.a.resolve(path.Dir(r.j.To))
	if err != nil {
		return nil // making the folder will say why
	}
	if have == nil { // else some of it is there, and nobody knows yet how much
		if err := r.c.a.checkSpaceAt(dir, total+r.c.a.heldSpace(dir, "")); err != nil {
			return err
		}
	}
	r.room = dir
	r.c.a.copying.Store(r, true)
	return nil
}

func (r *copyRun) left() (n int64) {
	r.set(func(j *job) { n = max(j.Total-j.Done, 0) })
	return n
}

// count walks the source first, so that progress means something. A folder that can't be
// read is reported when its turn comes.
func (r *copyRun) count(rel string, fi fs.FileInfo) (files int, total int64, err error) {
	if err := r.ctx.Err(); err != nil {
		return 0, 0, err
	}
	if !fi.IsDir() {
		return 1, fi.Size(), nil
	}
	kids, err := r.src.list(r.ctx, rel)
	if err != nil {
		if endsCopy(err) {
			return 0, 0, err
		}
		return 0, 0, nil
	}
	for _, k := range kids {
		n, size, err := r.count(rel+"/"+k.Name(), k)
		if err != nil {
			return 0, 0, err
		}
		files, total = files+n, total+size
	}
	return files, total, nil
}

// tree copies one file or folder. Only what ends the whole copy is returned. have is what
// a copy that was stopped has already put there, or nil.
func (r *copyRun) tree(from, to string, fi, have fs.FileInfo) error {
	if err := r.ctx.Err(); err != nil {
		return err
	}
	if !fi.IsDir() && have != nil && !have.IsDir() && sameVersion(have, fi) {
		r.set(func(j *job) { j.Done += fi.Size(); j.FilesDone++ })
		return nil
	}
	if !fi.IsDir() {
		err := error(errExists)
		if have == nil {
			err = r.file(from, to, fi)
		}
		if err != nil {
			r.set(func(j *job) { j.Total -= fi.Size() })
			return r.problem(from, err)
		}
		r.mu.Lock()
		r.row = 0
		r.mu.Unlock()
		r.set(func(j *job) { j.FilesDone++ })
		return nil
	}
	there := map[string]fs.FileInfo{}
	if have != nil && !have.IsDir() {
		return r.problem(from, errExists)
	}
	if have != nil {
		ks, err := r.dst.list(r.ctx, to)
		if err != nil {
			return r.problem(from, err)
		}
		for _, k := range ks {
			there[k.Name()] = k
		}
	} else if err := r.dst.mkdir(r.ctx, to); err != nil {
		return r.problem(from, err)
	}
	kids, err := r.src.list(r.ctx, from)
	if err != nil {
		return r.problem(from, err)
	}
	var wg sync.WaitGroup
	defer wg.Wait()
	ends := make(chan error, len(kids))
	for _, k := range kids {
		one := func() error { return r.tree(from+"/"+k.Name(), to+"/"+k.Name(), k, there[k.Name()]) }
		if k.IsDir() || k.Size() > copyPiece {
			err = one()
		} else {
			r.small <- struct{}{}
			wg.Add(1)
			go func() {
				defer func() { <-r.small; wg.Done() }()
				ends <- one()
			}()
		}
		for err == nil && len(ends) > 0 {
			err = <-ends
		}
		if err != nil {
			return err
		}
	}
	wg.Wait()
	for err == nil && len(ends) > 0 {
		err = <-ends
	}
	return err
}

func (r *copyRun) problem(rel string, err error) error {
	if r.ctx.Err() != nil || endsCopy(err) {
		return err
	}
	r.set(func(j *job) {
		if len(j.Problems) < copyProblems {
			j.Problems = append(j.Problems, copyProblem{strings.TrimPrefix(strings.TrimPrefix(rel, j.From), "/"), sentence(err) + "."})
		}
	})
	if errors.Is(err, errExists) {
		return nil // says nothing about the next one
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.row++; r.row >= copyRowMax {
		return fmt.Errorf("one file after another couldn't be copied: %w", err)
	}
	return nil
}

// file copies one file. One that changed since it was listed is copied as it is now, and
// one whose upload is gone is sent again.
func (r *copyRun) file(from, to string, fi fs.FileInfo) error {
	size := fi.Size() // as counted
	for try := 0; ; try++ {
		var n int64
		err := r.fileOnce(from, to, fi, func(m int) {
			n += int64(m)
			r.set(func(j *job) { j.Done += int64(m); j.mark() })
		})
		if err == nil {
			r.set(func(j *job) { j.Total += fi.Size() - size })
			return nil
		}
		r.set(func(j *job) { j.Done -= n })
		if try == 2 || !errors.Is(err, errCopyChanged) && !errors.Is(err, errUploadGone) && !errors.Is(err, errDamaged) {
			return err
		}
		is, serr := r.src.stat(r.ctx, from)
		if serr != nil {
			return serr
		}
		if is.IsDir() {
			return errCopyChanged
		}
		fi = is
	}
}

func (r *copyRun) fileOnce(from, to string, fi fs.FileInfo, add func(int)) error {
	ctx, cancel := context.WithCancel(r.ctx)
	defer cancel()
	rd := &rereader{add: add, open: func(off int64) (io.ReadCloser, error) {
		octx, stop := context.WithCancel(ctx)
		rc, err := r.src.open(octx, from, fi, off)
		if err != nil {
			stop()
			return nil, err
		}
		if _, far := r.dst.(*peerSide); far && fi.Size() > copyPiece {
			ahead, wait := readAhead(octx, rc) // the next piece is read while one is sent
			return closer{ahead, func() { stop(); wait(); _ = rc.Close() }}, nil
		}
		return closer{rc, func() { stop(); _ = rc.Close() }}, nil
	}}
	defer rd.Close()
	src := &upSource{mark: upMark{Size: fi.Size(), Mtime: fi.ModTime().UnixMilli()}, open: rd.from}
	if fi.Size() > copyPiece { // the others are soon sent again
		if m := r.mark; r.last == from && m.ID != "" && m.Size == src.mark.Size && m.Mtime == src.mark.Mtime {
			src.mark = m
		}
		r.last, r.mark = "", upMark{}
		src.keep = func(m upMark) {
			b, _ := json.Marshal(m)
			_, _ = r.c.a.st.exec(`UPDATE copies SET file=?, mark=? WHERE id=?`, from, string(b), r.j.ID)
		}
	}
	return r.dst.put(ctx, to, src, fi)
}

type closer struct {
	io.Reader
	close func()
}

func (c closer) Close() error { c.close(); return nil }

type ahead struct {
	ch  chan []byte
	b   []byte
	err error // set before ch is closed
}

func readAhead(ctx context.Context, r io.Reader) (io.Reader, func()) {
	a := &ahead{ch: make(chan []byte, 7)}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer close(a.ch)
		for a.err == nil {
			b, n := make([]byte, copyPiece/4), 0
			for n < len(b) && a.err == nil {
				var m int
				m, a.err = r.Read(b[n:])
				n += m
			}
			select {
			case a.ch <- b[:n]:
			case <-ctx.Done():
				a.err = ctx.Err()
			}
		}
	}()
	return a, func() { <-done }
}

func (a *ahead) Read(b []byte) (int, error) {
	for len(a.b) == 0 {
		next, ok := <-a.ch
		if !ok {
			return 0, a.err
		}
		a.b = next
	}
	n := copy(b, a.b)
	a.b = a.b[n:]
	return n, nil
}

// ---------- its calls ----------

func (s *appServer) copy(w http.ResponseWriter, r *http.Request) {
	var in struct {
		From, To copyPlace
		More     bool
	}
	if readJSON(r, &in) != nil {
		httpErr(w, 400, "bad request")
		return
	}
	if in.From.Device == forLink || in.To.Device == forLink { // that is the link's own business
		httpErr(w, 404, "That device isn't on this account.")
		return
	}
	id, err := s.c.startCopy(r.Context(), in.From, in.To, in.More)
	if err == nil {
		writeJSON(w, map[string]string{"id": id})
		return
	}
	var there folderThere
	if errors.As(err, &there) { // the page asks whether to go on with it
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_ = jsonEncode(w, map[string]any{"error": sentence(err) + ".", "folder": true})
		return
	}
	var es *errStatus
	code := errCode(err)
	switch {
	case errors.As(err, &es):
		if code = es.Status; code == http.StatusUnauthorized { // the page takes that as signed out here
			code = http.StatusForbidden
		}
	case errors.Is(err, errNotAllowed), errors.Is(err, fs.ErrNotExist):
		code, err = http.StatusNotFound, errors.New("that file or folder isn't there any more, or you can't open it")
	case errors.Is(err, errNoWrite), errors.Is(err, errReadOnly):
		code = http.StatusForbidden
	case errors.Is(err, errExists):
		code = http.StatusConflict
	}
	httpErr(w, code, sentence(err)+".")
}

func (s *appServer) copies(w http.ResponseWriter, r *http.Request) {
	js := s.c.copies.snapshot(userOf(r), "")
	for i := range js {
		j := &js[i]
		j.Speed = j.lately()
		if j.Ended > 0 || j.State == "paused" {
			continue
		}
		for _, id := range []string{j.FromDevice, j.ToDevice} {
			if id == "" {
				continue
			}
			if p, err := s.c.peer(id); err == nil { // the longer way of the two counts
				if l := p.link(); linkRank(l) > linkRank(j.Link) {
					j.Link = l
				}
			}
		}
	}
	writeJSON(w, js)
}

// holdCopy: {"action": "pause" or "resume"}.
func (s *appServer) holdCopy(w http.ResponseWriter, r *http.Request) {
	var in struct{ Action string }
	_ = readJSON(r, &in)
	var err error
	switch in.Action {
	case "pause":
		err = s.c.pauseCopy(r.PathValue("id"))
	case "resume":
		err = s.c.resumeCopy(r.PathValue("id"))
	default:
		httpErr(w, 400, "bad request")
		return
	}
	if err != nil {
		code := http.StatusNotFound
		if errors.Is(err, errCopyBusy) {
			code = http.StatusConflict
		}
		httpErr(w, code, sentence(err)+".")
		return
	}
	s.c.changed()
	ok(w)
}

// endCopy cancels a copy, or takes one that has ended off the list.
func (s *appServer) endCopy(w http.ResponseWriter, r *http.Request) {
	s.c.dropPaused(r.PathValue("id"))
	if !s.c.copies.end(r.PathValue("id")) {
		httpErr(w, 404, "That copy isn't there any more.")
		return
	}
	ok(w)
}

// dropPaused ends a copy that is paused, which has nothing running that could.
func (c *acct) dropPaused(id string) {
	js := &c.copies
	js.mu.Lock()
	defer js.mu.Unlock()
	if j := js.m[id]; j != nil && j.State == "paused" {
		j.State, j.Ended, j.held, j.cancel = "canceled", now(), false, func() {}
		_, _ = c.a.st.exec(`DELETE FROM copies WHERE id=?`, id)
	}
}
