package main

// Links to what is on another device of the account, on a server of one's own (docs/CONNECT.md
// section 11). The visitor talks to this server only. It asks the device for the bytes while
// it is asked for them itself, and stores nothing. The device checks each request against
// what it shares right now, with the code of its own links.

import (
	"bytes"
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
	"time"

	"burrow/internal/account"
)

// A link to another device has "@<device>/" before its path. No folder here is called that,
// so nothing that looks links up by path takes it for one of this server's, and an older
// version opens it for nobody.
const farMark = "@"

func farPath(dev, p string) string { return farMark + dev + "/" + p }

// farOf splits what farPath made. dev is "" for a path on this server.
func farOf(p string) (dev, rel string) {
	if at, rest, ok := strings.Cut(p, "/"); ok && strings.HasPrefix(at, farMark) && isPeerID(at[1:]) {
		return at[1:], rest
	}
	return "", p
}

// farSQL is the same question about a row of shares.
var farSQL = fmt.Sprintf(`(substr(path,1,1)='%s' AND instr(path,'/')=%d)`, farMark, 2*account.IDLen+2)

const (
	visitAll     = 128 // files on their way to visitors at once
	visitDevice  = 64  // of one device: as many again are left for its owner
	visitAddress = 12  // to one address
	visitPages   = 16  // pages and thumbnails asked of one device at once; more wait
)

var (
	visitAsk   = 15 * time.Second // for the start of an answer
	visitStall = 2 * time.Minute  // a visitor who takes nothing for this long is let go
	visitCheck = 5 * time.Second  // how often a link is looked at while something is on its way

	errOldDevice = errors.New("that device has an older version. Update it first")
	errNoCarry   = errors.New("links to other devices need a server of your own")
	errWrongKind = errors.New("use zip for folders")
	errNotShared = errors.New("it isn't in a folder that device shares, or can't be shared by you")
)

// visitors counts what is under way for them.
type visitors struct {
	mu    sync.Mutex
	files map[string]int
	pages map[string]chan struct{}
	seen  map[string]time.Time // when a link's copy was last compared
	keeps sync.Map             // links whose copy is being begun
}

// take counts one more, as n where it costs more than others: a zip can't come in pieces.
func (v *visitors) take(dev, addr string, n int) (func(), bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.files == nil {
		v.files = map[string]int{}
	}
	addr = "from " + addr
	if v.files[""]+n > visitAll || v.files[dev]+n > visitDevice || v.files[addr]+n > visitAddress {
		return nil, false
	}
	keys := []string{"", dev, addr}
	for _, k := range keys {
		v.files[k] += n
	}
	return func() {
		v.mu.Lock()
		defer v.mu.Unlock()
		for _, k := range keys {
			if v.files[k] -= n; v.files[k] <= 0 {
				delete(v.files, k)
			}
		}
	}, true
}

// turn waits for one of the places for short answers.
func (v *visitors) turn(ctx context.Context, dev string) (func(), bool) {
	v.mu.Lock()
	if v.pages == nil {
		v.pages = map[string]chan struct{}{}
	}
	ch := v.pages[dev]
	if ch == nil {
		ch = make(chan struct{}, visitPages)
		v.pages[dev] = ch
	}
	v.mu.Unlock()
	select {
	case ch <- struct{}{}:
		return sync.OnceFunc(func() { <-ch }), true
	case <-ctx.Done():
		return nil, false
	}
}

// carries: links here can lead to other devices.
func (a *App) carries() bool { return a.showsApp() && a.host.srv.CarriesLinks() }

// ---- on the device ----

// linkPage is what a visitor's page needs to know of a file or folder in a link.
type linkPage struct {
	Entry   Entry   `json:"entry"`
	Entries []Entry `json:"entries"` // in the folder, or beside the file
}

// linkHas looks at sub inside the link s. The entries of the folder around a file are only
// read with beside.
func (a *App) linkHas(s Share, owner *User, abs, rel string, info fs.FileInfo, sub string, beside bool) (p linkPage) {
	sub = cleanRel(sub)
	in := strings.TrimPrefix(strings.TrimPrefix(rel, s.Path), "/")
	if in == "" {
		in = info.Name()
	}
	p.Entry = entryFromInfo(in, info)
	if info.IsDir() {
		p.Entries = a.entriesFor(owner, abs, rel, sub)
		sortEntries(p.Entries)
	} else if sub != "" && beside {
		p.Entries = a.entriesFor(owner, filepath.Dir(abs), path.Dir(rel), cleanRel(path.Dir(sub)))
	}
	return p
}

// apiLink answers the account's server for a visitor of a link to path here.
func (a *App) apiLink(w http.ResponseWriter, r *http.Request) {
	u, q := userOf(r), r.URL.Query()
	gone := func() {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_ = jsonEncode(w, map[string]string{"error": sentence(errNotShared) + ".", "code": "gone"})
	}
	s := Share{Path: cleanRel(q.Get("path")), Mode: "link"}
	root, _, err := a.resolve(s.Path)
	if err != nil || s.Path == "" {
		gone()
		return
	}
	info, err := os.Stat(root)
	if err != nil {
		gone()
		return
	}
	s.IsDir = info.IsDir()
	abs, rel, err := a.shareTarget(s, u, q.Get("p"))
	if err == nil {
		info, err = os.Stat(abs)
	}
	if err != nil || !info.IsDir() && !info.Mode().IsRegular() {
		gone()
		return
	}
	switch what := r.PathValue("what"); {
	case what == "page":
		writeJSON(w, a.linkHas(s, u, abs, rel, info, q.Get("p"), true))
	case what == "raw" && !info.IsDir():
		a.serveFile(w, r, abs, info, false)
	case what == "thumb":
		a.serveThumb(w, r, abs, info)
	case what == "zip" && info.IsDir():
		a.streamZipMany(w, info.Name(), []zipSource{{Abs: abs, Name: info.Name(), Lib: rel}}, zipAllow(u, permShare))
	case what == "raw" || what == "zip":
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = jsonEncode(w, map[string]string{"error": sentence(errWrongKind) + ".", "code": "kind"})
	default:
		http.NotFound(w, r)
	}
}

// ---- making one ----

// newFar checks a link to another device before it is made and asks the device about it.
func (a *App) newFar(r *http.Request, u *User, in *ShareInput) error {
	c := a.acctOf(u.ID)
	if in.Device == "this" || c != nil && in.Device == c.myID() && in.Device != "" {
		in.Device = ""
		return nil
	}
	in.Path = cleanRel(in.Path)
	switch {
	case !a.carries():
		return errNoCarry
	case u.lim != nil: // a key's folders are this server's
		return errNotAllowed
	case in.Mode != "link" || in.Path == "":
		return errNotShared
	case c == nil:
		return errPeerGone
	}
	if rs, _, ok := c.ready(); !ok || !rs.Has(in.Device) {
		return errPeerGone
	}
	if in.Push {
		return a.newPushed(r, in)
	}
	ctx, cancel := context.WithTimeout(r.Context(), visitAsk)
	defer cancel()
	pg, err := c.askLink(ctx, in.Device, in.Path, "")
	if err != nil {
		return err
	}
	in.Dir = pg.Entry.IsDir
	return nil
}

func linkURI(what, root, sub string) string {
	u := "/api/link/" + what + "?path=" + url.QueryEscape(root)
	if sub != "" {
		u += "&p=" + url.QueryEscape(sub)
	}
	return u
}

// askLink asks a device what is at sub in a link to root there. errNotShared: it says no.
func (c *acct) askLink(ctx context.Context, dev, root, sub string) (pg linkPage, err error) {
	p, err := c.peer(dev)
	if err != nil {
		return pg, err
	}
	if !p.isOn() {
		return pg, errPeerOffline
	}
	resp, err := p.do(ctx, "GET", linkURI("page", root, sub), nil, nil, 0)
	if err != nil {
		return pg, err
	}
	defer resp.Body.Close()
	if resp.Status != http.StatusOK {
		return pg, farNo(resp)
	}
	b, err := readAllLimited(resp.Body, 64<<20)
	if err != nil {
		return pg, err
	}
	if err := json.Unmarshal(b, &pg); err != nil {
		return pg, err
	}
	// names and numbers are taken, what follows from them is worked out here
	clean := func(e Entry, rel string) Entry {
		e.Size, e.Name = max(e.Size, 0), path.Base(rel)
		return entryFromInfo(rel, peerFile{remoteInfo{e}})
	}
	dir := cleanRel(sub)
	if !pg.Entry.IsDir {
		dir = cleanRel(path.Dir(dir))
	}
	out := pg.Entries[:0]
	for _, e := range pg.Entries {
		if e.Name != "" && e.Name != "." && e.Name != ".." && !strings.ContainsAny(e.Name, "/\x00") {
			out = append(out, clean(e, strings.TrimPrefix(dir+"/"+e.Name, "/")))
		}
	}
	at := cleanRel(sub)
	if at == "" {
		at = path.Base(root)
	}
	pg.Entry, pg.Entries = clean(pg.Entry, at), out
	return pg, nil
}

// farNo is what an answer other than the thing itself means.
func farNo(resp *peerResp) error {
	b, _ := readAllLimited(resp.Body, 4096)
	var e struct{ Code string }
	switch _ = json.Unmarshal(b, &e); {
	case resp.Status == http.StatusNotFound && e.Code == "gone":
		return errNotShared
	case resp.Status == http.StatusNotFound:
		return errOldDevice
	case e.Code == "kind":
		return errWrongKind
	}
	return errPeerOffline
}

// isOn: the device is reached, or the server says that it could be.
func (p *peer) isOn() bool {
	if rs, _, ok := p.c.ready(); !ok || rs.Devices[p.id].Kind == "android" || rs.Devices[p.id].Kind == "ios" { // online, and answers nobody
		return false
	}
	_, online, _ := p.heard()
	return online || p.near()
}

// ---- for the owner ----

// fillFar adds what the list of links says of one that leads to another device.
func (a *App) fillFar(s *Share) {
	if s.Device == "" || s.State != "active" {
		return
	}
	if s.gone {
		s.State = "missing"
		a.lookAgain(*s)
		return
	}
	if s.Keep && !s.whole {
		s.Copy, s.CopyError = a.copyState(*s)
	}
	if s.whole || s.Pushed {
		return
	}
	if p, err := a.acctOf(s.OwnerID).peer(s.Device); err == nil {
		s.Waiting = !p.isOn()
	}
}

// setGone notes what the device said last, so that it also counts while it is off.
func (a *App) setGone(s *Share, gone bool) {
	if s.gone == gone {
		return
	}
	s.gone = gone
	_, _ = a.st.exec(`UPDATE shares SET gone=? WHERE id=?`, gone, s.ID)
	a.saidTo(s.OwnerID)
}

// ---- a visit ----

func (a *App) handleFar(w http.ResponseWriter, r *http.Request, s Share, owner *User, action string) {
	switch action {
	case "", "dl", "raw", "thumb", "zip":
	default:
		http.NotFound(w, r)
		return
	}
	sub := cleanRel(r.URL.Query().Get("p"))
	if s.whole && !s.gone && !a.stillShared(r.Context(), s, sub) {
		a.renderShare(w, http.StatusNotFound, sharePage{S: s, Title: s.Label, State: "missing"})
		return
	}
	if action == "" {
		a.lookAgain(s)
	}
	if s.whole && !s.gone && a.serveKept(w, r, s, action, sub) {
		return
	}
	err := errPeerOffline
	if !s.Pushed {
		err = a.passOn(w, r, &s, action, sub)
	} else if s.gone {
		err = errNotShared
	}
	switch {
	case err == nil || r.Context().Err() != nil:
	case errors.Is(err, errNotShared):
		a.renderShare(w, http.StatusNotFound, sharePage{S: s, Title: s.Label, State: "missing"})
	case errors.Is(err, errWrongKind):
		httpErr(w, 400, errWrongKind.Error())
	case action != "zip" && !s.gone && !s.whole && s.Keep && a.serveKept(w, r, s, action, sub): // half a copy is better than none
	case action == "thumb":
		http.Error(w, "not available right now", http.StatusServiceUnavailable)
	default: // the reason is for the owner, not for visitors
		w.Header().Set("Retry-After", "15")
		a.renderShare(w, http.StatusServiceUnavailable, sharePage{S: s, Title: s.Label, Sub: sub, State: "away"})
	}
}

// passOn answers with what the device sends. An error means that nothing was written yet.
func (a *App) passOn(w http.ResponseWriter, r *http.Request, s *Share, action, sub string) error {
	c := a.acctOf(s.OwnerID)
	p, err := c.peer(s.Device)
	if err != nil {
		return err
	}
	if !p.isOn() {
		return errPeerOffline
	}
	what := func(err error) error { // about the link itself only the answer for all of it says something
		if sub == "" && (err == nil || errors.Is(err, errNotShared)) {
			a.setGone(s, err != nil)
		}
		return err
	}
	n, broke, done := 0, false, func() {}
	if action == "" || action == "thumb" {
		tctx, cancel := context.WithTimeout(r.Context(), visitAsk)
		defer cancel()
		var ok bool
		if done, ok = a.visits.turn(tctx, s.Device); !ok {
			return errPeerOffline
		}
		if action == "" {
			pg, err := c.askLink(tctx, s.Device, s.Path, sub)
			done() // whoever reads slowly takes no one else's turn
			if what(err) != nil {
				return err
			}
			if sub == "" && r.Method != http.MethodHead { // the page that waits asks with HEAD
				a.logShare(r, s.ID, "view", "")
			}
			a.renderShare(w, http.StatusOK, a.pageOf(*s, sub, pg))
			return nil
		}
		defer done()
	} else {
		n = 1
		if action == "zip" {
			n = 4
		}
		free, ok := a.visits.take(s.Device, limitIP(a.clientIP(r)), n)
		if !ok {
			return errPeerOffline
		}
		defer func() {
			if broke && n > 1 { // it leaves up to 4 MB here for as long as the tunnel keeps a closed stream
				time.AfterFunc(30*time.Second, free)
			} else {
				free()
			}
		}()
	}

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	late := time.AfterFunc(visitAsk, cancel)
	defer late.Stop()
	hdr := map[string]string{}
	for _, k := range []string{"Range", "If-Range", "If-None-Match", "If-Modified-Since"} {
		if v := r.Header.Get(k); v != "" && action != "zip" {
			hdr[k] = v
		}
	}
	if strings.Contains(hdr["Range"], ",") { // several parts come in a wrapping of their own; all of it is an answer too
		delete(hdr, "Range")
	}
	from := map[string]string{"dl": "raw", "raw": "raw", "thumb": "thumb", "zip": "zip"}[action]
	var resp *peerResp
	if r.Method == http.MethodHead {
		resp, err = p.do(ctx, http.MethodHead, linkURI(from, s.Path, sub), hdr, nil, 0)
	} else if from == "raw" {
		resp, err = p.getPieces(ctx, linkURI(from, s.Path, sub), hdr)
	} else {
		resp, err = p.get(ctx, linkURI(from, s.Path, sub), hdr)
	}
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch resp.Status {
	case http.StatusOK, http.StatusPartialContent, http.StatusNotModified, http.StatusRequestedRangeNotSatisfiable:
	default:
		return what(farNo(resp))
	}
	if action == "thumb" && r.Method != http.MethodHead && resp.Status == http.StatusOK {
		b, err := readAllLimited(resp.Body, 4<<20)
		if err != nil {
			return errPeerOffline
		}
		done()
		resp.Header["Content-Length"], resp.Body = strconv.Itoa(len(b)), io.NopCloser(bytes.NewReader(b))
	}
	if what(nil); !late.Stop() {
		return errPeerOffline
	}
	h, name := w.Header(), path.Base(s.Path)
	if sub != "" {
		name = path.Base(sub)
	}
	take := func(keys ...string) {
		for _, k := range keys {
			if v := resp.Header[k]; v != "" {
				h.Set(k, v)
			}
		}
	}
	switch action {
	case "zip":
		if !a.countDownload(*s) {
			a.renderShare(w, http.StatusGone, sharePage{S: *s, State: "used-up", Title: s.Label})
			return nil
		}
		a.logShare(r, s.ID, "zip", sub)
		zipHeaders(w, name)
	case "thumb":
		take("Content-Length", "Etag", "Last-Modified")
		h.Set("Content-Type", "image/jpeg")
		h.Set("Cache-Control", "private, max-age=86400")
	default:
		if resp.Status != http.StatusNotModified && !a.gateDownload(w, r, *s, sub, action == "dl") {
			return nil
		}
		take("Content-Length", "Content-Range", "Accept-Ranges", "Etag", "Last-Modified")
		fileHeaders(w, name, action == "dl")
	}
	w.WriteHeader(resp.Status)
	if r.Method == http.MethodHead || resp.Status == http.StatusNotModified {
		return nil
	}
	if err := pour(w, resp.Body, cancel, func() bool { return a.stillOpen(s.ID) }); err != nil {
		broke = true
		panic(http.ErrAbortHandler) // cut off, so that the browser doesn't take a part for the whole
	}
	return nil
}

// stillOpen: what is on its way for a link may go on. That it ran out or reached its limit
// since doesn't matter, as with any link; that it was turned off or its device removed does.
func (a *App) stillOpen(id string) bool {
	s, err := a.getShare(id)
	if err != nil {
		return false
	}
	st := a.shareState(&s)
	return st != "revoked" && st != "unavailable"
}

var pourBufs = sync.Pool{New: func() any { b := make([]byte, 64<<10); return &b }}

// pour copies body to a visitor as fast as they take it. Neither side holds the other up for
// good: stop is called when nothing comes for a minute, and the connection of a visitor who
// takes nothing ends after visitStall. All of it ends when the link isn't open any more.
func pour(w http.ResponseWriter, body io.Reader, stop func(), open func() bool) error {
	rc := http.NewResponseController(w)
	defer func() { _ = rc.SetWriteDeadline(time.Time{}) }()
	bp := pourBufs.Get().(*[]byte)
	defer pourBufs.Put(bp)
	watch := time.AfterFunc(copyStall, stop)
	defer watch.Stop()
	looked := time.Now()
	for {
		n, err := body.Read(*bp)
		watch.Stop()
		if n > 0 {
			if time.Since(looked) > visitCheck {
				if looked = time.Now(); !open() {
					return errLinkEnded
				}
			}
			_ = rc.SetWriteDeadline(time.Now().Add(visitStall))
			if _, werr := w.Write((*bp)[:n]); werr != nil {
				return werr
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		watch.Reset(copyStall)
	}
}
