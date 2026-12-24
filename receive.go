package main

// Receive files: a code with which someone without an account sends into one folder,
// however much it is. internal/receive has the format of the code and the requests;
// cmd/burrow-send is the program that makes them, the app does the same (sending.go),
// and the page behind the link can make them from a browser.
//
// Whoever has the code can add files and learn whether files they already have
// arrived. They can't list, read, change or overwrite anything: a name that is taken
// gets a number, and a folder they send never merges into one that was there before.
//
// The program's requests come through the same end-to-end encrypted channel as a
// phone's (devchan.go), with the key from the code. They get here in three ways: to
// this device's own address, through the Connect server, or through a connection
// punched between the two routers (receive_live.go).
//
// Files wait under a hidden name in the folder itself and are renamed into place once
// complete. Before each rename its target is written down: after a crash, a hidden
// file that is gone and a target that is there mean the rename happened.

import (
	"bufio"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"burrow/internal/product"
	"burrow/internal/receive"
	"burrow/internal/sendpage"
)

const receiveSchema = `
CREATE TABLE IF NOT EXISTS receives (share_id TEXT PRIMARY KEY, handle TEXT NOT NULL UNIQUE, secret BLOB NOT NULL, max_bytes INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS receive_transfers (
  share_id TEXT NOT NULL,
  id TEXT NOT NULL,
  who TEXT NOT NULL,
  state TEXT NOT NULL,
  hold TEXT NOT NULL DEFAULT '',
  files INTEGER NOT NULL,
  bytes INTEGER NOT NULL,
  files_done INTEGER NOT NULL,
  bytes_done INTEGER NOT NULL,
  failed INTEGER NOT NULL,
  started INTEGER NOT NULL,
  updated INTEGER NOT NULL,
  saved TEXT NOT NULL DEFAULT '[]',
  PRIMARY KEY(share_id, id)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS receive_tops (share_id TEXT NOT NULL, name TEXT NOT NULL, actual TEXT NOT NULL, PRIMARY KEY(share_id, name)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS receive_files (
  id INTEGER PRIMARY KEY,
  share_id TEXT NOT NULL,
  path TEXT NOT NULL,
  size INTEGER NOT NULL,
  mtime INTEGER NOT NULL,
  target TEXT NOT NULL DEFAULT '',
  done INTEGER NOT NULL DEFAULT 0,
  updated INTEGER NOT NULL,
  UNIQUE(share_id, path, size, mtime)
);
CREATE TABLE IF NOT EXISTS receive_units (file INTEGER NOT NULL, n INTEGER NOT NULL, PRIMARY KEY(file, n)) WITHOUT ROWID;
`

const (
	receivePrefix  = "receive:" // sessions of a code, among the devices' sessions
	receiveCommit  = 32 << 20   // how much of a large file may be lost when the server is killed
	receiveGroup   = 64         // small files flushed to disk and written down together
	receiveDepth   = 64
	receivePathMax = 4096
)

var (
	errLinkFull  = errors.New("this code has taken as much as it may")
	errRxDamaged = errors.New("a piece arrived damaged")
	errRxEnded   = errors.New("this code was turned off")
	errRxPaused  = errors.New("paused")
	errRxDone    = errors.New("the file is there already")
	errRxStopped = errors.New("this transfer was stopped")
)

// receiveStats is what a code shows its owner.
type receiveStats struct {
	Code          string `json:"code,omitempty"`
	Reach         string `json:"reach,omitempty"`     // see App.reach
	MaxBytes      int64  `json:"max_bytes,omitempty"` // how much may come in, 0 for no limit
	Received      int    `json:"received,omitempty"`  // files that arrived
	ReceivedBytes int64  `json:"received_bytes,omitempty"`
}

// rxState is what is being written right now.
type rxState struct {
	mu   sync.Mutex
	busy map[string]*rxBody // hidden names of small files, and the request that sends each
	open map[int64]*rxFile  // large files
	tops sync.Mutex         // one new folder at a time
	fill sync.Mutex         // counts against the size limits
	live liveState          // receive_live.go
}

type rxFile struct {
	refs int
	mu   sync.RWMutex // read: writing a unit; write: putting the file in place
	done bool
}

// claim takes a small file for the request by. A request that has been silent for a while
// is most likely one the sender gave up on, so it has to make room.
func (x *rxState) claim(k string, by *rxBody) bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	if o := x.busy[k]; o != nil {
		if o.silent() > 5*time.Second {
			o.stop()
		}
		return false
	}
	if x.busy == nil {
		x.busy = map[string]*rxBody{}
	}
	x.busy[k] = by
	return true
}

// rxBody reads what a sender sends, and gives up when nothing comes for a minute.
type rxBody struct {
	io.ReadCloser
	rc   *http.ResponseController
	last atomic.Int64
	gone atomic.Bool
}

func (b *rxBody) Read(p []byte) (int, error) {
	_ = b.rc.SetReadDeadline(time.Now().Add(time.Minute))
	if b.gone.Load() { // after setting the deadline, so stop is never undone
		return 0, io.ErrUnexpectedEOF
	}
	n, err := b.ReadCloser.Read(p)
	b.last.Store(time.Now().UnixNano())
	if err == io.EOF {
		_ = b.rc.SetReadDeadline(time.Time{})
	}
	return n, err
}

func (b *rxBody) silent() time.Duration { return time.Duration(time.Now().UnixNano() - b.last.Load()) }

func (b *rxBody) stop() {
	b.gone.Store(true)
	_ = b.rc.SetReadDeadline(time.Unix(1, 0))
}

func (x *rxState) release(k string) {
	x.mu.Lock()
	delete(x.busy, k)
	x.mu.Unlock()
}

func (x *rxState) file(id int64) (*rxFile, func()) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.open == nil {
		x.open = map[int64]*rxFile{}
	}
	f := x.open[id]
	if f == nil {
		f = &rxFile{}
		x.open[id] = f
	}
	f.refs++
	return f, func() {
		x.mu.Lock()
		defer x.mu.Unlock()
		if f.refs--; f.refs == 0 {
			delete(x.open, id)
		}
	}
}

// ---- the link ----

// canReceive: may u let others add files to rel? Adding is a change, and letting
// someone else do it is sharing.
func canReceive(u *User, rel string) bool { return u.can(rel, permWrite) && u.can(rel, permShare) }

func (a *App) newReceive(u *User, dir string) (string, error) {
	if _, _, remote := a.remoteOf(dir); remote {
		return "", errRemoteNoLinks
	}
	_, rel, err := a.writableDir(u, dir)
	if err != nil {
		return "", fmt.Errorf("can't receive files in %q: %w", dir, err)
	}
	if !canReceive(u, rel) {
		return "", fmt.Errorf("can't receive files in %q: %w", dir, errNoWrite)
	}
	return rel, nil
}

func (a *App) saveReceive(id string, maxBytes int64) error {
	c := receive.Code{Secret: receive.NewSecret()}
	_, err := a.st.exec(`INSERT INTO receives(share_id,handle,secret,max_bytes) VALUES(?,?,?,?)`, id, c.Handle(), c.Secret, max(maxBytes, 0))
	if err == nil {
		a.acct.announce()
	}
	return err
}

// codeServer is the address in a code made here: the Connect server of the account,
// which knows the way to this device wherever it is, else base, where this server is
// reached itself.
func (a *App) codeServer(base string) string {
	if _, _, ok := a.acct.ready(); ok {
		if srv := a.acct.server(); srv != "" {
			return srv
		}
	}
	return base
}

// fillReceive adds what a list of links shows about this one: the code, and how much
// has come in.
func (a *App) fillReceive(s *Share, base string) {
	c := receive.Code{Server: a.codeServer(base)}
	_ = a.st.db.QueryRow(`SELECT secret,max_bytes FROM receives WHERE share_id=?`, s.ID).Scan(&c.Secret, &s.MaxBytes)
	s.URL, s.Code, s.Reach = c.Link(), c.For(buildServer()), a.reach()
	_ = a.st.db.QueryRow(`SELECT count(*), coalesce(sum(size),0) FROM receive_files WHERE share_id=? AND done=1`, s.ID).Scan(&s.Received, &s.ReceivedBytes)
	var part int64
	_ = a.st.db.QueryRow(`SELECT count(*) FROM receive_units u JOIN receive_files f ON f.id=u.file WHERE f.share_id=?`, s.ID).Scan(&part)
	s.ReceivedBytes += part * receive.Unit
}

// dropReceive forgets a link and removes what it left unfinished.
func (a *App) dropReceive(s Share) {
	if abs, _, err := a.resolve(s.Path); err == nil {
		removeRxParts(abs, s.ID, time.Now().Add(time.Hour), nil)
	}
	_, _ = a.st.exec(`DELETE FROM receive_units WHERE file IN (SELECT id FROM receive_files WHERE share_id=?)`, s.ID)
	a.rx.live.forget(s.ID, "")
	for _, t := range []string{"receive_files", "receive_tops", "receive_transfers", "receives"} {
		_, _ = a.st.exec(`DELETE FROM `+t+` WHERE share_id=?`, s.ID)
	}
	a.acct.announce()
}

func removeRxParts(dir, share string, before time.Time, keep map[string]bool) {
	d, err := os.Open(dir)
	if err != nil {
		return
	}
	defer d.Close()
	for {
		names, err := d.Readdirnames(1000)
		for _, n := range names {
			if !strings.HasPrefix(n, partPrefix+"rx-"+share+"-") || keep[n] {
				continue
			}
			if fi, err := os.Lstat(filepath.Join(dir, n)); err == nil && fi.Mode().IsRegular() && fi.ModTime().Before(before) {
				_ = os.Remove(filepath.Join(dir, n))
			}
		}
		if err != nil {
			return
		}
	}
}

// cleanReceives removes files that were begun and left alone for a week.
func (a *App) cleanReceives() {
	rows, err := a.st.db.Query(`SELECT share_id FROM receives`)
	if err != nil {
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		_ = rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	cut := time.Now().Add(-uploadKeep)
	for _, id := range ids {
		s, err := a.getShare(id)
		if err != nil {
			continue
		}
		_, _ = a.st.exec(`DELETE FROM receive_units WHERE file IN (SELECT id FROM receive_files WHERE share_id=? AND done=0 AND updated<?)`, id, cut.Unix())
		_, _ = a.st.exec(`DELETE FROM receive_files WHERE share_id=? AND done=0 AND updated<?`, id, cut.Unix())
		keep := map[string]bool{}
		rows, err := a.st.db.Query(`SELECT path,size,mtime FROM receive_files WHERE share_id=? AND done=0`, id)
		if err != nil {
			continue
		}
		for rows.Next() {
			var f receive.File
			_ = rows.Scan(&f.Path, &f.Size, &f.Mtime)
			keep[rxPart(id, f)] = true
		}
		rows.Close()
		if abs, _, err := a.resolve(s.Path); err == nil {
			removeRxParts(abs, id, cut, keep)
		}
	}
}

// ---- requests ----

// sendRoutes are what a sender calls, on every port and through the Connect server.
func (a *App) sendRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /send/{handle}", a.handleSend)
	mux.HandleFunc("POST /send/{handle}/{action}", a.handleSend)
	mux.HandleFunc("PUT /send/{handle}/{action}", a.handleSend)
}

// sendPage is the page behind a code's link.
func (a *App) sendPage() sendpage.Page {
	return sendpage.Page{Name: product.Name, Here: true, Dir: env("BURROW_SEND_PROGRAMS", "")}
}

func (a *App) handleSend(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", shareNoStore)
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	enumKey := enumKeyPrefix + limitIP(a.clientIP(r))
	if !a.limiter.take(enumKey, enumLimit, guessWindow) {
		httpErr(w, 429, "too many tries; wait 15 minutes")
		return
	}
	var id string
	rx := &rxLink{a: a, t: r.URL.Query().Get("t")}
	var c receive.Code
	err := a.st.db.QueryRow(`SELECT share_id,secret,max_bytes FROM receives WHERE handle=?`, r.PathValue("handle")).Scan(&id, &c.Secret, &rx.max)
	if err == nil {
		rx.s, err = a.getShare(id)
	}
	if err != nil {
		httpErr(w, 404, "nobody receives files with this code")
		return
	}
	a.limiter.refund(enumKey) // only misses count
	rx.u = a.shareOwner(rx.s)
	if st := a.shareStateFor(&rx.s, rx.u); st != "active" {
		w.Header().Set(receive.StateHeader, st)
		httpErr(w, 410, "this code doesn't work any more")
		return
	}
	rx.body = &rxBody{ReadCloser: r.Body, rc: http.NewResponseController(w)}
	rx.body.last.Store(time.Now().UnixNano())
	r.Body = rx.body
	switch action := r.PathValue("action"); action {
	case "": // the page asks where it can send from: here
		out := map[string]any{"online": true, "page": ""}
		if hmacEqual(r.Header.Get("X-Burrow-Code"), c.PageKey()) { // it has the whole code, so it may know what the program is told
			out["name"], out["note"], out["left"], out["ends"] = rx.s.Label, rx.s.Note, rx.left(), rx.s.Expires
		}
		writeJSON(w, out)
	case "hello":
		a.receiveHello(w, r, rx, c)
	case "x":
		a.tunnel(w, r, func(ds *devSession) (int, string) {
			if !strings.HasPrefix(ds.deviceID, receivePrefix+id+" ") {
				return 401, "session"
			}
			return 0, ""
		}, func(w http.ResponseWriter, r *http.Request, _ *devSession) {
			rx.t = r.URL.Query().Get("t")
			rx.serve(w, r, strings.TrimPrefix(r.URL.Path, "/api/"))
		}, func(string) bool { return true })
	default: // from the page
		if !hmacEqual(r.Header.Get("X-Burrow-Code"), c.PageKey()) {
			httpErr(w, 401, "wrong code")
			return
		}
		rx.serve(w, r, action)
	}
}

func (a *App) receiveHello(w http.ResponseWriter, r *http.Request, rx *rxLink, c receive.Code) {
	ip := limitIP(a.clientIP(r))
	ipKey := "hello:" + ip
	if !a.limiter.take(ipKey, helloLimit, 15*time.Minute) {
		httpErr(w, 429, "too many attempts; wait 15 minutes")
		return
	}
	req, ok := chBody(w, r, 4<<10)
	if !ok {
		return
	}
	key := c.Key()
	if len(req) != chHelloLen || !hmac32Equal(chMac(chKey(key, "burrow-v1 hello auth"), req[:len(req)-chMAC]), req[len(req)-chMAC:]) {
		httpErr(w, 401, "wrong code")
		return
	}
	a.limiter.refund(ipKey)
	reply, err := a.openSession(receivePrefix+rx.s.ID+" "+ip, rx.u.ID, key, req, func() any {
		in := receive.Info{Name: rx.s.Label, Note: rx.s.Note, Left: rx.left(), Ends: rx.s.Expires}
		in.Direct, in.Pins, in.Stun = a.directAddrs(), a.certPins(), a.acct.stunServers()
		return in
	})
	if err != nil {
		httpErr(w, 400, "bad request")
		return
	}
	a.logShare(r, rx.s.ID, "view", "sending program")
	chReply(w, reply)
}

// rxLink is a link while it answers one request.
type rxLink struct {
	a       *App
	s       Share
	t       string // the transfer, or "" from a sender that names none
	u       *User
	body    *rxBody
	max     int64
	abs     string // its folder
	folders map[string]string
}

func (x *rxLink) serve(w http.ResponseWriter, r *http.Request, what string) {
	abs, _, err := x.a.writableDir(x.u, x.s.Path)
	if err != nil {
		httpErr(w, 503, "the folder these files go to can't be reached right now")
		return
	}
	x.abs, x.folders = abs, map[string]string{}
	var out any
	if err := x.may(); err != nil && what != "beat" {
		x.refuse(w, err)
		return
	}
	switch r.Method + " " + what {
	case "POST beat":
		out, err = x.beat(r)
	case "POST punch":
		out, err = x.punch(r)
	case "POST check":
		out, err = x.check(w, r)
	case "POST open":
		out, err = x.open(w, r)
	case "PUT put":
		out, err = x.put(w, r)
	case "POST pack":
		out, err = x.pack(w, r)
	default:
		httpErr(w, 404, "not found")
		return
	}
	if err == nil {
		writeJSON(w, out)
		return
	}
	x.refuse(w, err)
}

func (x *rxLink) refuse(w http.ResponseWriter, err error) {
	var big *http.MaxBytesError
	switch {
	case errors.Is(err, errRxPaused):
		httpErr(w, 423, err.Error())
	case errors.Is(err, errRxStopped), errors.Is(err, errRxEnded):
		httpErr(w, 410, err.Error())
	case errors.Is(err, errRxBusy):
		httpErr(w, 429, err.Error())
	case errors.Is(err, errLinkFull):
		httpErr(w, 413, err.Error())
	case errors.Is(err, errNoSpace), diskFull(err):
		httpErr(w, 507, errNoSpace.Error())
	case errors.Is(err, errRxDamaged):
		httpErr(w, 422, err.Error())
	case errors.Is(err, errChFrame), errors.Is(err, errChAuth), errors.Is(err, errBadName), errors.As(err, &big):
		httpErr(w, 400, err.Error())
	case errors.Is(err, fs.ErrNotExist):
		httpErr(w, 409, "that file has to be opened again")
	default:
		httpErr(w, 500, "could not write the file")
	}
}

func (x *rxLink) used() int64 {
	var n int64
	_ = x.a.st.db.QueryRow(`SELECT coalesce(sum(size),0) FROM receive_files WHERE share_id=?`, x.s.ID).Scan(&n)
	return n
}

// left is how many bytes the code still takes, -1 for no limit.
func (x *rxLink) left() int64 {
	if x.max <= 0 {
		return -1
	}
	return max(x.max-x.used(), 0)
}

// rxPart is the hidden name of a file that isn't complete yet.
func rxPart(share string, f receive.File) string {
	h := sha256.Sum256(fmt.Appendf(nil, "%d %d %s", f.Size, f.Mtime, f.Path))
	return partPrefix + "rx-" + share + "-" + hex.EncodeToString(h[:12])
}

func (x *rxLink) part(f receive.File) string { return filepath.Join(x.abs, rxPart(x.s.ID, f)) }

// names turns the sender's path into names this server can have.
func (x *rxLink) names(f receive.File) ([]string, error) {
	if len(f.Path) > receivePathMax || f.Size < 0 {
		return nil, errBadName
	}
	segs := strings.Split(f.Path, "/")
	if len(segs) > receiveDepth {
		return nil, errors.New("there are too many folders inside each other")
	}
	for i, n := range segs {
		if n == "" || n == "." || n == ".." {
			return nil, errBadName
		}
		if len(n) > 255 {
			return nil, errors.New("its name is too long")
		}
		err := x.a.validName(n)
		if errors.Is(err, errReserved) {
			n = "_" + n
			err = x.a.validName(n)
		}
		if errors.Is(err, errBadName) { // a name from another system
			n = strings.Map(func(r rune) rune {
				if r < 32 || r == 127 || strings.ContainsRune(`/\:*?"<>|`, r) {
					return '_'
				}
				return r
			}, n)
			n = strings.TrimRight(n, ". ")
			if err = x.a.validName(n); errors.Is(err, errBadName) {
				n = "_" + n
				err = x.a.validName(n)
			}
		}
		if errors.Is(err, errHiddenName) {
			return nil, errors.New("this server doesn't keep files with that name")
		}
		if err != nil {
			return nil, err
		}
		segs[i] = n
	}
	return segs, nil
}

// folder makes sure the folder for a file is there and returns it relative to the
// link's folder ("" for the folder itself). The first name on the way belongs to this
// link: if something else had it before, the link's gets a number.
func (x *rxLink) folder(segs []string) (string, error) {
	if len(segs) == 1 {
		return "", nil
	}
	want := strings.Join(segs[:len(segs)-1], "/")
	if got, ok := x.folders[want]; ok {
		return got, nil
	}
	top, err := x.top(segs[0])
	if err != nil {
		return "", err
	}
	rel := path.Join(append([]string{top}, segs[1:len(segs)-1]...)...)
	abs := filepath.Join(x.abs, filepath.FromSlash(rel))
	if err := os.MkdirAll(abs, 0o775); err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	if base, err := filepath.EvalSymlinks(x.abs); err != nil || real != filepath.Join(base, filepath.FromSlash(rel)) {
		return "", errNotAllowed // someone put a link there
	}
	x.folders[want] = rel
	return rel, nil
}

func (x *rxLink) top(name string) (string, error) {
	x.a.rx.tops.Lock()
	defer x.a.rx.tops.Unlock()
	var actual string
	if x.a.st.db.QueryRow(`SELECT actual FROM receive_tops WHERE share_id=? AND name=?`, x.s.ID, name).Scan(&actual) == nil {
		if fi, err := os.Lstat(filepath.Join(x.abs, actual)); err == nil && fi.IsDir() {
			return actual, nil
		}
	}
	for i := 1; i < 1000; i++ {
		actual = name
		if i > 1 {
			actual = fmt.Sprintf("%s (%d)", name, i)
		}
		if !x.u.can(x.s.Path+"/"+actual, permWrite) {
			continue
		}
		err := os.Mkdir(filepath.Join(x.abs, actual), 0o775)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		x.a.idx.Touch(x.s.Path)
		_, err = x.a.st.exec(`INSERT OR REPLACE INTO receive_tops(share_id,name,actual) VALUES(?,?,?)`, x.s.ID, name, actual)
		return actual, err
	}
	return "", errExists
}

type rxRow struct {
	id     int64
	target string
	done   bool
}

func (x *rxLink) row(f receive.File) (r rxRow, ok bool) {
	ok = x.a.st.db.QueryRow(`SELECT id,target,done FROM receive_files WHERE share_id=? AND path=? AND size=? AND mtime=?`, x.s.ID, f.Path, f.Size, f.Mtime).
		Scan(&r.id, &r.target, &r.done) == nil
	if ok && !r.done && r.target != "" { // stopped between writing the target down and saying it is done
		if _, err := os.Lstat(x.part(f)); errors.Is(err, fs.ErrNotExist) {
			if fi, err := os.Lstat(filepath.Join(x.abs, filepath.FromSlash(r.target))); err == nil && fi.Mode().IsRegular() && fi.Size() == f.Size {
				r.done = x.finished([]int64{r.id}) == nil
			}
		}
	}
	return
}

func (x *rxLink) finished(ids []int64) error {
	return x.a.st.tx(func(tx *sql.Tx) error {
		for _, id := range ids {
			if _, err := tx.Exec(`UPDATE receive_files SET done=1, updated=? WHERE id=?`, now(), id); err != nil {
				return err
			}
			if _, err := tx.Exec(`DELETE FROM receive_units WHERE file=?`, id); err != nil {
				return err
			}
		}
		return nil
	})
}

func (x *rxLink) check(w http.ResponseWriter, r *http.Request) (any, error) {
	var in receive.CheckIn
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20)).Decode(&in) != nil || len(in.Files) > receive.MaxCheck {
		return nil, errChFrame
	}
	out := receive.CheckOut{Files: make([]receive.Status, len(in.Files))}
	for i, f := range in.Files {
		st := &out.Files[i]
		if _, err := x.names(f); err != nil {
			st.Err = err.Error()
			continue
		}
		row, ok := x.row(f)
		if !ok {
			continue
		}
		if st.Done = row.done; !st.Done && f.Size > receive.Unit {
			st.Got = min(int64(rangesLen(x.have(row.id)))*receive.Unit, f.Size)
		}
	}
	return out, nil
}

func rangesLen(rs [][2]int64) (n int64) {
	for _, r := range rs {
		n += r[1] - r[0]
	}
	return
}

// have lists the units of a file that are on disk.
func (x *rxLink) have(id int64) [][2]int64 {
	out := [][2]int64{}
	rows, err := x.a.st.db.Query(`SELECT n FROM receive_units WHERE file=? ORDER BY n`, id)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var n int64
		_ = rows.Scan(&n)
		if l := len(out); l > 0 && out[l-1][1] == n {
			out[l-1][1]++
		} else {
			out = append(out, [2]int64{n, n + 1})
		}
	}
	return out
}

// room checks that this much more fits the link's own limit. The caller holds rx.fill until they are recorded.
func (x *rxLink) room(size int64) error {
	if x.max > 0 && x.used()+size > x.max {
		return errLinkFull
	}
	return nil
}

// open begins or goes on with files larger than one unit.
func (x *rxLink) open(w http.ResponseWriter, r *http.Request) (any, error) {
	var in receive.CheckIn
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20)).Decode(&in) != nil || len(in.Files) > receive.MaxCheck {
		return nil, errChFrame
	}
	out := receive.OpenOut{Files: make([]receive.Opened, len(in.Files))}
	for i, f := range in.Files {
		if f.Size <= receive.Unit {
			return nil, errChFrame
		}
		if _, err := x.names(f); err != nil {
			out.Files[i].Err = err.Error()
			continue
		}
		if err := x.openOne(&out.Files[i], f, r); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (x *rxLink) openOne(out *receive.Opened, f receive.File, r *http.Request) error {
	x.a.rx.fill.Lock()
	defer x.a.rx.fill.Unlock()
	row, ok := x.row(f)
	if ok && row.done {
		out.Done = true
		return nil
	}
	if !ok {
		// an earlier version of the same file won't be finished any more
		if err := x.replaced(f); err != nil {
			return err
		}
		if err := x.room(f.Size); err != nil {
			return err
		}
		res, err := x.a.st.exec(`INSERT INTO receive_files(share_id,path,size,mtime,updated) VALUES(?,?,?,?,?)`, x.s.ID, f.Path, f.Size, f.Mtime, now())
		if err != nil {
			return err
		}
		row.id, _ = res.LastInsertId()
	}
	p, err := os.OpenFile(x.part(f), os.O_WRONLY|os.O_CREATE|oNoFollow, 0o664)
	if err != nil {
		return err
	}
	fi, err := p.Stat()
	p.Close()
	if err != nil {
		return err
	}
	if fi.Size() == 0 { // new, or someone removed it
		if _, err := x.a.st.exec(`DELETE FROM receive_units WHERE file=?`, row.id); err != nil {
			return err
		}
	}
	out.ID, out.Have = row.id, x.have(row.id)
	out.Got = min(rangesLen(out.Have)*receive.Unit, f.Size)
	if err := x.a.checkSpaceAt(x.abs, f.Size-out.Got); err != nil {
		return err
	}
	if rangesLen(out.Have) == f.Units() { // complete, and stopped before it was put in place
		st, release := x.a.rx.file(row.id)
		defer release()
		st.mu.Lock()
		defer st.mu.Unlock()
		out.Done = true
		if row, _ = x.row(f); row.done {
			return nil
		}
		return x.place(row.id, f, r)
	}
	return nil
}

// replaced drops unfinished files at the same path with another size or time.
func (x *rxLink) replaced(f receive.File) error {
	rows, err := x.a.st.db.Query(`SELECT id,size,mtime FROM receive_files WHERE share_id=? AND path=? AND done=0`, x.s.ID, f.Path)
	if err != nil {
		return err
	}
	var ids []int64
	var old []receive.File
	for rows.Next() {
		o := receive.File{Path: f.Path}
		var id int64
		_ = rows.Scan(&id, &o.Size, &o.Mtime)
		ids, old = append(ids, id), append(old, o)
	}
	rows.Close()
	for i, id := range ids {
		_ = os.Remove(x.part(old[i]))
		if _, err := x.a.st.exec(`DELETE FROM receive_units WHERE file=?`, id); err != nil {
			return err
		}
		if _, err := x.a.st.exec(`DELETE FROM receive_files WHERE id=?`, id); err != nil {
			return err
		}
	}
	return nil
}

var rxBufs = sync.Pool{New: func() any { b := make([]byte, receive.Unit); return &b }}

// put writes units of a large file. What arrived whole before the connection was cut
// counts.
func (x *rxLink) put(w http.ResponseWriter, r *http.Request) (any, error) {
	id, _ := strconv.ParseInt(r.URL.Query().Get("f"), 10, 64)
	n, err := strconv.ParseInt(r.URL.Query().Get("n"), 10, 64)
	if err != nil || n < 0 {
		return nil, errChFrame
	}
	st, release := x.a.rx.file(id)
	defer release()
	var f receive.File
	var done bool
	if err := x.a.st.db.QueryRow(`SELECT path,size,mtime,done FROM receive_files WHERE id=? AND share_id=?`, id, x.s.ID).Scan(&f.Path, &f.Size, &f.Mtime, &done); err != nil {
		return nil, fs.ErrNotExist
	}
	if done {
		return receive.PutOut{Done: true}, nil
	}
	// Opened for each piece and not kept: Windows doesn't rename a file someone has open,
	// and a request whose sender is gone may wait here for a minute.
	with := func(do func(p *os.File) error) error {
		st.mu.RLock()
		defer st.mu.RUnlock()
		if st.done {
			return errRxDone
		}
		p, err := os.OpenFile(x.part(f), os.O_WRONLY|oNoFollow, 0)
		if err != nil {
			return err
		}
		return errors.Join(do(p), p.Close())
	}
	if err := x.a.checkSpaceAt(x.abs, 0); err != nil {
		return nil, err
	}
	bp := rxBufs.Get().(*[]byte)
	defer rxBufs.Put(bp)
	body := http.MaxBytesReader(w, r.Body, receive.MaxBody+4096)
	var fresh []int64
	commit := func() error {
		if len(fresh) == 0 {
			return nil
		}
		if err := with((*os.File).Sync); err != nil {
			return err
		}
		err := x.a.st.tx(func(tx *sql.Tx) error {
			for _, n := range fresh {
				if _, err := tx.Exec(`INSERT OR IGNORE INTO receive_units(file,n) SELECT id,? FROM receive_files WHERE id=? AND done=0`, n, id); err != nil {
					return err
				}
			}
			_, err := tx.Exec(`UPDATE receive_files SET updated=? WHERE id=?`, now(), id)
			return err
		})
		fresh = fresh[:0]
		return err
	}
	fail := error(nil)
	for ; n < f.Units(); n++ {
		var sum [32]byte
		if _, err := io.ReadFull(body, sum[:]); err != nil {
			if err != io.EOF {
				fail = err
			}
			break
		}
		b := (*bp)[:min(receive.Unit, f.Size-n*receive.Unit)]
		if _, fail = io.ReadFull(body, b); fail != nil {
			break
		}
		if fail = x.may(); fail != nil { // turned off while this request was on its way
			break
		}
		if sha256.Sum256(b) != sum {
			fail = errRxDamaged
			break
		}
		fail = with(func(p *os.File) error { _, err := p.WriteAt(b, n*receive.Unit); return err })
		if fail != nil {
			break
		}
		if fresh = append(fresh, n); len(fresh)*receive.Unit >= receiveCommit {
			if fail = commit(); fail != nil {
				break
			}
		}
	}
	if err := commit(); fail == nil || errors.Is(err, errRxDone) {
		fail = err
	}
	if errors.Is(fail, errRxDone) {
		return receive.PutOut{Done: true}, nil
	}
	if fail != nil {
		return nil, fail
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.done {
		return receive.PutOut{Done: true}, nil
	}
	var have int64
	if err := x.a.st.db.QueryRow(`SELECT count(*) FROM receive_units WHERE file=?`, id).Scan(&have); err != nil || have < f.Units() {
		return receive.PutOut{}, err
	}
	if err := x.place(id, f, r); err != nil {
		return nil, err
	}
	st.done = true
	return receive.PutOut{Done: true}, nil
}

// place gives a complete large file its name.
func (x *rxLink) place(id int64, f receive.File, r *http.Request) error {
	fi, err := os.Lstat(x.part(f))
	if err != nil {
		return err
	}
	if fi.Size() != f.Size { // can't be: every unit was written
		_, _ = x.a.st.exec(`DELETE FROM receive_units WHERE file=?`, id)
		return fs.ErrNotExist
	}
	t := time.UnixMilli(f.Mtime)
	_ = os.Chtimes(x.part(f), t, t)
	done, errs := x.placeAll([]receive.File{f}, []int64{id})
	if errs[0] != nil {
		return errs[0]
	}
	x.a.logShare(r, x.s.ID, "upload", fmt.Sprintf("%s (%s)", f.Path, humanSize(f.Size)))
	return x.finished(done)
}

// placeAll renames complete files to names nothing else has, and returns the ids of
// those that worked.
func (x *rxLink) placeAll(fsm []receive.File, ids []int64) (done []int64, errs []error) {
	errs = make([]error, len(fsm))
	dirs, names := make([]string, len(fsm)), make([]string, len(fsm))
	target := func(i, try int) string {
		n := names[i]
		if try > 1 {
			ext := path.Ext(n)
			n = fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(n, ext), try, ext)
		}
		return path.Join(dirs[i], n)
	}
	abs := func(rel string) string { return filepath.Join(x.abs, filepath.FromSlash(rel)) }
	tries := make([]int, len(fsm))
	next := func(i int) bool { // the first name that looks free
		for tries[i]++; tries[i] < 10000; tries[i]++ {
			if _, err := os.Lstat(abs(target(i, tries[i]))); errors.Is(err, fs.ErrNotExist) {
				return true
			}
		}
		errs[i] = errExists
		return false
	}
	for i, f := range fsm {
		segs, err := x.names(f)
		if err == nil {
			dirs[i], err = x.folder(segs)
		}
		if errs[i] = err; err == nil {
			names[i] = segs[len(segs)-1]
			next(i)
		}
	}
	const note = `UPDATE receive_files SET target=? WHERE id=?`
	err := x.a.st.tx(func(tx *sql.Tx) error {
		for i := range fsm {
			if errs[i] == nil {
				if _, err := tx.Exec(note, target(i, tries[i]), ids[i]); err != nil {
					return err
				}
			}
		}
		return nil
	})
	touched, tops := map[string]bool{}, map[string]bool{}
	for i, f := range fsm {
		if err != nil && errs[i] == nil {
			errs[i] = err
		}
		for errs[i] == nil {
			errs[i] = renameNoReplace(x.part(f), abs(target(i, tries[i])))
			if !errors.Is(errs[i], errExists) {
				break
			}
			if errs[i] = nil; next(i) {
				_, errs[i] = x.a.st.exec(note, target(i, tries[i]), ids[i])
			}
		}
		if errs[i] == nil {
			done = append(done, ids[i])
			touched[path.Join(x.s.Path, dirs[i])] = true
			top, _, _ := strings.Cut(target(i, tries[i]), "/")
			tops[top] = true
		}
	}
	x.a.rx.live.saved(x, tops)
	for d := range touched {
		x.a.idx.Touch(d)
	}
	return done, errs
}

// pack takes small files, one after another. They are written as they come, flushed
// and put in place in groups; those that arrived before the connection was cut count.
func (x *rxLink) pack(w http.ResponseWriter, r *http.Request) (any, error) {
	if err := x.a.checkSpaceAt(x.abs, max(r.ContentLength, 0)); err != nil {
		return nil, err
	}
	body := bufio.NewReaderSize(http.MaxBytesReader(w, r.Body, 2*receive.MaxBody), 64<<10)
	out := receive.PackOut{Files: []receive.PackResult{}}
	g := &rxGroup{x: x, out: &out}
	defer g.release()
	var files, bytes int64
	defer func() {
		if files > 0 {
			x.a.logShare(r, x.s.ID, "upload", fmt.Sprintf("%d small files (%s)", files, humanSize(bytes)))
		}
	}()
	flush := func() error {
		n, b, err := g.commit()
		files, bytes = files+n, bytes+b
		return err
	}
	for {
		hb, err := readFrame(body)
		if errors.Is(err, io.EOF) {
			return out, flush()
		}
		var h receive.PackHead
		if err == nil && (json.Unmarshal(hb, &h) != nil || h.Size > receive.Unit || h.Size < 0) {
			err = errChFrame
		}
		if err == nil {
			err = g.add(h, body)
		}
		if err == nil && len(g.files) >= receiveGroup {
			if err = flush(); err == nil {
				err = x.may()
			}
		}
		if err != nil {
			_ = flush()
			return nil, err
		}
	}
}

// rxGroup is the small files that are written but not yet in place.
type rxGroup struct {
	x      *rxLink
	out    *receive.PackOut
	files  []receive.File
	open   []*os.File
	at     []int // their place in out
	claims []string
}

func (g *rxGroup) release() {
	for _, f := range g.open {
		f.Close()
	}
	for _, k := range g.claims {
		g.x.a.rx.release(k)
	}
	g.files, g.open, g.at, g.claims = nil, nil, nil, nil
}

func (g *rxGroup) add(h receive.PackHead, body io.Reader) error {
	i := len(g.out.Files)
	g.out.Files = append(g.out.Files, receive.PackResult{})
	bp := rxBufs.Get().(*[]byte)
	defer rxBufs.Put(bp)
	b := (*bp)[:h.Size]
	if _, err := io.ReadFull(body, b); err != nil {
		return errChTruncated
	}
	if h.Sum == receive.Skip {
		return nil
	}
	if sum := sha256.Sum256(b); hex.EncodeToString(sum[:]) != h.Sum {
		return errRxDamaged
	}
	res := &g.out.Files[i]
	if _, err := g.x.names(h.File); err != nil {
		res.Err = err.Error()
		return nil
	}
	name := rxPart(g.x.s.ID, h.File)
	if !g.x.a.rx.claim(name, g.x.body) {
		res.Again = true
		return nil
	}
	g.claims = append(g.claims, name)
	if row, ok := g.x.row(h.File); ok && row.done {
		return nil
	}
	f, err := os.OpenFile(filepath.Join(g.x.abs, name), os.O_WRONLY|os.O_CREATE|os.O_TRUNC|oNoFollow, 0o664)
	if err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		_ = os.Remove(f.Name())
		return err
	}
	g.files, g.open, g.at = append(g.files, h.File), append(g.open, f), append(g.at, i)
	t := time.UnixMilli(h.Mtime)
	_ = os.Chtimes(f.Name(), t, t)
	return nil
}

func (g *rxGroup) commit() (files, bytes int64, err error) {
	defer g.release()
	if len(g.files) == 0 {
		return 0, 0, nil
	}
	// all at once, so the disk can write them in one go
	errc := make(chan error, len(g.open))
	for _, f := range g.open {
		go func() { errc <- f.Sync() }()
	}
	for range g.open {
		if e := <-errc; e != nil {
			err = e
		}
	}
	if err != nil {
		return 0, 0, err
	}
	for i, f := range g.open {
		if e := f.Close(); e != nil {
			err = e
		}
		bytes += g.files[i].Size
	}
	g.open = nil
	if err != nil {
		return 0, 0, err
	}
	x := g.x
	x.a.rx.fill.Lock()
	ids := make([]int64, len(g.files))
	if err = x.room(bytes); err == nil {
		err = x.a.st.tx(func(tx *sql.Tx) error {
			for i, f := range g.files {
				if err := tx.QueryRow(`INSERT INTO receive_files(share_id,path,size,mtime,updated) VALUES(?,?,?,?,?)
					ON CONFLICT(share_id,path,size,mtime) DO UPDATE SET updated=excluded.updated RETURNING id`, x.s.ID, f.Path, f.Size, f.Mtime, now()).Scan(&ids[i]); err != nil {
					return err
				}
			}
			return nil
		})
	}
	x.a.rx.fill.Unlock()
	if err != nil {
		if errors.Is(err, errLinkFull) {
			for _, f := range g.files {
				_ = os.Remove(x.part(f))
			}
		}
		return 0, 0, err
	}
	done, errs := x.placeAll(g.files, ids)
	for i, e := range errs {
		if e != nil {
			g.out.Files[g.at[i]].Err = "this server couldn't save it"
		}
	}
	return int64(len(done)), bytes, x.finished(done)
}
