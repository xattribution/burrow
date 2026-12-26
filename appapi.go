package main

// The consumer app's API and its loopback listener (docs/CONNECT.md section 7).
//
// The app is a window onto this Burrow: it opens http://127.0.0.1:<port>/ with a
// session made from a secret only this computer's user can read. Files on other
// devices are reached with the same calls as local ones, under /api/peer/<device>/.

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"burrow/internal/account"
	"burrow/internal/drive"
	"burrow/internal/edge"
	"burrow/internal/product"
)

const appCSP = "default-src 'self'; img-src 'self' data: blob:; media-src 'self' blob:; script-src 'self'; style-src 'self' 'unsafe-inline'; frame-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'"

// driveCtl is the OS drive, when this build and system have one.
type driveCtl interface {
	Status() driveStatus
	Set(on bool) error
	Stop()
	Outbox() []drive.Outgoing
	Settle(id, action, dir string) error
}

type driveStatus struct {
	Available bool   `json:"available"`
	On        bool   `json:"on"`
	Path      string `json:"path"`
	Error     string `json:"error"`
	Pending   int    `json:"pending"`
	Failed    int    `json:"failed"`
}

type appServer struct {
	a      *App
	c      *acct
	secret string // proves to another start of Burrow that this is it; in the state folder, readable by this user only
	tmu    sync.Mutex
	ticket map[string]time.Time // each opens one session, once
	host   string               // 127.0.0.1:port; any other Host is refused, against DNS rebinding
	drive  driveCtl
	open   func(url string) // the system browser
	shell  *shellLink       // the desktop shell, when it started this Burrow
	saves  saves
	sends  sends
	quit   atomic.Bool // the app is ending
}

func (s *appServer) routes() http.Handler {
	a := s.a
	m := http.NewServeMux()
	m.HandleFunc("GET /open", s.handleOpen)
	m.HandleFunc("GET /healthz", s.handleAlive)
	m.HandleFunc("POST /ticket", s.handleTicket)
	m.HandleFunc("GET /{$}", s.page)
	m.HandleFunc("/mcp", a.handleMCP) // for AI apps on this computer; it takes a key, not the session
	m.HandleFunc("GET /app/{file...}", s.asset)
	m.HandleFunc("GET /favicon.svg", func(w http.ResponseWriter, r *http.Request) {
		r.SetPathValue("file", "favicon.svg")
		a.handleAsset(w, r)
	})
	adm := a.requireAdminSession
	for pat, h := range map[string]http.HandlerFunc{
		"GET /api/app/state":               s.state,
		"GET /api/app/ai-change":           a.apiAIChanges,
		"PUT /api/app/ai-change":           a.apiAIChanges,
		"GET /api/app/events":              s.events,
		"POST /api/app/signin":             s.signin,
		"POST /api/app/signin/back":        s.signedIn,
		"DELETE /api/app/signin":           func(w http.ResponseWriter, r *http.Request) { s.c.cancelSignin(); ok(w) },
		"PUT /api/app/server":              s.useServer,
		"DELETE /api/app/server":           func(w http.ResponseWriter, r *http.Request) { s.reply(w, s.c.useDefault(r.Context())) },
		"POST /api/app/join":               s.join,
		"POST /api/app/recover":            s.recover,
		"POST /api/app/startover":          func(w http.ResponseWriter, r *http.Request) { s.reply(w, s.c.startOver(r.Context())) },
		"POST /api/app/approval":           s.approval,
		"POST /api/app/joins/{id}/open":    func(w http.ResponseWriter, r *http.Request) { s.reply(w, s.c.openJoin(r.Context(), r.PathValue("id"))) },
		"POST /api/app/joins/{id}/approve": s.approve,
		"DELETE /api/app/joins/{id}":       func(w http.ResponseWriter, r *http.Request) { s.reply(w, s.c.deny(r.Context(), r.PathValue("id"))) },
		"POST /api/app/invites":            s.invite,
		"PATCH /api/app/device":            s.rename,
		"DELETE /api/app/devices/{id}": func(w http.ResponseWriter, r *http.Request) {
			s.reply(w, s.c.removeDevice(r.Context(), r.PathValue("id")))
		},
		"POST /api/app/recovery":       s.recovery,
		"POST /api/app/recovery/saved": s.recoverySaved,
		"POST /api/app/check":          s.check,
		"DELETE /api/app/notice": func(w http.ResponseWriter, r *http.Request) { // read; only the one about links can be put away
			s.c.mu.Lock()
			s.c.s.LinksNotice = ""
			_ = s.c.save()
			s.c.mu.Unlock()
			s.c.changed()
			ok(w)
		},
		"GET /api/app/browse":              s.browse,
		"POST /api/app/folders":            s.addFolder,
		"DELETE /api/app/folders/{name}":   s.removeFolder,
		"POST /api/app/drive":              s.setDrive,
		"GET /api/app/drive/outbox":        s.outbox,
		"POST /api/app/drive/outbox/{id}":  s.settle,
		"GET /api/app/autostart":           s.autostart,
		"POST /api/app/autostart":          s.autostart,
		"POST /api/app/open":               s.openLink,
		"POST /api/app/save":               s.save,
		"POST /api/app/show":               s.show,
		"GET /api/app/search":              s.search,
		"GET /api/app/receives":            s.receives,
		"GET /api/app/sends":               s.listSends,
		"POST /api/app/sends":              s.startSend,
		"POST /api/app/sends/{id}":         s.changeSend,
		"POST /api/app/copy":               s.copy,
		"GET /api/app/copy":                s.copies,
		"POST /api/app/copy/{id}":          s.holdCopy,
		"DELETE /api/app/copy/{id}":        s.endCopy,
		"POST /api/app/signout":            func(w http.ResponseWriter, r *http.Request) { s.signout(w, r) },
		"/api/peer/{device}/api/{rest...}": s.peerProxy,
		"GET /api/tokens":                  a.apiTokens,
		"POST /api/tokens":                 a.apiNewToken,
		"DELETE /api/tokens/{id}":          a.apiDelToken,
		"PATCH /api/tokens/{id}":           a.apiPatchToken,
		"GET /api/tokens/{id}/activity":    a.apiTokenActivity,
		"GET /api/tokens/tools":            a.apiTokenTools,
	} {
		m.HandleFunc(pat, adm(h))
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != s.host {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		m.ServeHTTP(w, r)
	})
}

func ok(w http.ResponseWriter) { writeJSON(w, map[string]bool{"ok": true}) }

func (s *appServer) reply(w http.ResponseWriter, err error) {
	if err == nil {
		ok(w)
		return
	}
	httpErr(w, errCode(err), sentence(err))
}

func errCode(err error) int {
	var ce *connectErr
	switch {
	case errors.As(err, &ce):
		if ce.Status == 401 { // the app's own 401 means "open the app again"
			return http.StatusForbidden
		}
		return ce.Status
	case errors.Is(err, errPeerOffline), errors.Is(err, errConnectDown):
		return http.StatusServiceUnavailable
	case errors.Is(err, errPeerGone):
		return http.StatusNotFound
	case errors.Is(err, errListChanged):
		return http.StatusConflict
	case errors.Is(err, account.ErrManager):
		return http.StatusForbidden
	}
	return http.StatusBadRequest
}

// sentence makes an error read like one: a capital at the start.
func sentence(err error) string {
	m := err.Error()
	if m == "" {
		return "Something went wrong"
	}
	return strings.ToUpper(m[:1]) + m[1:]
}

// newTicket opens the app once, soon. The address with it ends up on a browser's
// command line, where every user of the computer can read it.
func (s *appServer) newTicket() string {
	t := randToken(24)
	s.tmu.Lock()
	defer s.tmu.Unlock()
	if s.ticket == nil {
		s.ticket = map[string]time.Time{}
	}
	for k, end := range s.ticket {
		if time.Now().After(end) {
			delete(s.ticket, k)
		}
	}
	s.ticket[t] = time.Now().Add(time.Minute)
	return t
}

func (s *appServer) openURL(where string) string {
	u := "http://" + s.host + "/open?k=" + s.newTicket()
	if where != "" {
		u += "&go=" + url.QueryEscape(where)
	}
	return u
}

// handleOpen turns a ticket into a session.
func (s *appServer) handleOpen(w http.ResponseWriter, r *http.Request) {
	k := r.URL.Query().Get("k")
	s.tmu.Lock()
	end, ok := s.ticket[k]
	delete(s.ticket, k)
	s.tmu.Unlock()
	if !ok || time.Now().After(end) {
		if s.a.sessionUser(r) != nil { // the page was reloaded
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		http.Error(w, "Open "+product.Name+" from its icon to sign in here.", http.StatusForbidden)
		return
	}
	uid, err := s.a.acctOwner()
	if err != nil {
		http.Error(w, product.Name+" couldn't open its settings.", 500)
		return
	}
	s.a.newSessionMode(w, r, uid, http.SameSiteStrictMode)
	to := "/"
	if v := r.URL.Query().Get("go"); v != "" { // a place in the app, never another site
		to = "/#" + url.PathEscape(v)
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// proof answers a challenge with the secret, without saying it. use keeps an answer
// given for one thing from being good for another: anyone may ask for "alive", and
// "ticket" opens the app.
func proof(secret, use, nonce string) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte("burrow app\x00" + use + "\x00" + nonce))
	return hex.EncodeToString(m.Sum(nil))
}

// aNonce reports whether n looks like what randToken makes.
func aNonce(n string) bool {
	return len(n) >= 20 && len(n) < 100 && strings.Trim(n, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_") == ""
}

// handleAlive shows another start of Burrow that this one is real.
func (s *appServer) handleAlive(w http.ResponseWriter, r *http.Request) {
	_, _ = io.WriteString(w, "burrow app")
	if n := r.URL.Query().Get("n"); aNonce(n) {
		_, _ = io.WriteString(w, " "+proof(s.secret, "alive", n))
	}
}

// handleTicket gives another start of Burrow a ticket. It checked who we are first.
func (s *appServer) handleTicket(w http.ResponseWriter, r *http.Request) {
	n := r.Header.Get("X-Burrow-Nonce")
	if !aNonce(n) || !hmacEqual(r.Header.Get("X-Burrow-Proof"), proof(s.secret, "ticket", n)) {
		http.NotFound(w, r)
		return
	}
	var in struct{ Go string }
	_ = readJSON(r, &in)
	writeJSON(w, map[string]string{"url": s.openURL(in.Go)})
}

func (s *appServer) page(w http.ResponseWriter, r *http.Request) {
	if s.a.sessionUser(r) == nil {
		http.Error(w, "Open "+product.Name+" from its icon to sign in here.", http.StatusForbidden)
		return
	}
	w.Header().Set("Content-Security-Policy", appCSP)
	s.file(w, r, "index.html")
}

func (s *appServer) asset(w http.ResponseWriter, r *http.Request) {
	f := path.Clean("/" + r.PathValue("file"))[1:]
	if strings.HasPrefix(f, "test/") || strings.HasSuffix(f, ".html") {
		http.NotFound(w, r)
		return
	}
	s.file(w, r, f)
}

func (s *appServer) file(w http.ResponseWriter, r *http.Request, f string) {
	at := "web/app/" + f
	if f == "send.js" { // the same one that share pages use
		at = "web/send.js"
	}
	b, small, err := packed(at)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if ct := mime.TypeByExtension(filepath.Ext(f)); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.Header().Set("Cache-Control", "no-cache")
	if small != nil {
		w.Header().Set("Vary", "Accept-Encoding")
		if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			w.Header().Set("Content-Encoding", "gzip")
			b = small
		}
	}
	http.ServeContent(w, r, "", startTime, bytes.NewReader(b))
}

var packs sync.Map // of the app's files: the bytes, and the same compressed

// packed is a file of the app, and for text a small one for the way over a slow line. The
// page names every module, so the browser asks for all of them at once and not for each
// only when another one mentions it.
func packed(at string) (b, small []byte, err error) {
	if v, ok := packs.Load(at); ok {
		p := v.([2][]byte)
		return p[0], p[1], nil
	}
	if b, err = fs.ReadFile(webFS, at); err != nil {
		return nil, nil, err
	}
	if at == "web/app/index.html" {
		names, _ := fs.Glob(webFS, "web/app/*.js")
		var links strings.Builder
		for _, n := range names {
			if n = path.Base(n); n != "main.js" && n != "theme.js" {
				links.WriteString(`<link rel="modulepreload" href="/app/` + n + "\">\n")
			}
		}
		b = bytes.Replace(b, []byte("<script type=\"module\""), []byte(links.String()+"<script type=\"module\""), 1)
	}
	if slices.Contains([]string{".js", ".css", ".html", ".svg"}, path.Ext(at)) {
		var out bytes.Buffer
		z, _ := gzip.NewWriterLevel(&out, gzip.BestCompression)
		_, _ = z.Write(b)
		_ = z.Close()
		small = out.Bytes()
	}
	packs.Store(at, [2][]byte{b, small})
	return b, small, nil
}

// ---- state ----

func (s *appServer) state(w http.ResponseWriter, r *http.Request) {
	c := s.c
	c.glance()
	c.mu.Lock()
	roster, me, listed := c.roster, c.me, c.onLocked()
	out := map[string]any{"version": version, "platform": c.kind, "online": c.online, "phase": c.phase, "alert": "", "alert_about": "", "leaving": c.leavingLocked(), "server": c.serverStateLocked()}
	alerts := []map[string]string{}
	for _, x := range [][2]string{{"list", c.alertLocked()}, {"recovery", c.s.CodeNotice}, {"links", c.s.LinksNotice}} {
		if x[1] != "" {
			alerts = append(alerts, map[string]string{"about": x[0], "text": x[1]})
		}
	}
	if out["alerts"] = alerts; len(alerts) > 0 {
		out["alert"], out["alert_about"] = alerts[0]["text"], alerts[0]["about"]
	}
	dev := map[string]any{"name": c.s.Name, "kind": c.kind, "id": ""}
	if c.me != nil {
		dev["id"] = c.me.ID()
	}
	out["device"] = dev
	email := c.s.Email
	f := c.signin
	if f != nil {
		out["signin"] = map[string]any{"url": f.URL, "user_code": f.UserCode, "error": f.Err, "declined": f.declined}
	}
	if f == nil || c.phase != phaseApprove {
		f = &signinFlow{}
	} else {
		email = f.rd.Email
	}
	out["approve"] = map[string]any{"code": f.digits, "opened": f.digits != "", "error": f.note, "ask": f.ask, "waiting": f.waiting, "at": f.approvePage()}
	acc := map[string]any{"email": email, "provider": c.s.Provider, "plan": c.me2.Plan, "relay": c.me2.Relay, "recovery_saved": c.s.Recovery, "manager": false, "last_manager": false, "new_code": "", "url": ""}
	if srv := c.serverLocked(); srv != "" {
		acc["url"] = srv + "/account"
	}
	devices := []map[string]any{}
	if listed {
		acc["recovery_exists"], acc["last_manager"], acc["new_code"] = roster.HasCode(), lastManager(roster, me.ID()), c.newCodeLocked()
		acc["manager"] = roster.Devices[me.ID()].Manager
		for id, m := range roster.Devices {
			d := map[string]any{"id": id, "kind": m.Kind, "manager": m.Manager, "this": id == me.ID(), "online": false, "link": "offline", "name": "", "last_seen": 0, "folders": 0}
			if x := c.devices[id]; x != nil {
				d["name"], d["online"], d["last_seen"], d["folders"] = x.P.Name, x.Online, x.LastSeen, x.P.Folders
				if x.P.Total > 0 {
					d["free"], d["total"] = x.P.Free, x.P.Total
				}
				if x.Online {
					d["link"] = "ready" // reachable, nothing opened yet
					if !hasFiles(m.Kind) {
						d["link"] = "on" // there is nothing to open on it, so nobody looks for a way to it
					}
				}
			}
			if id == me.ID() {
				d["name"], d["online"], d["link"], d["last_seen"] = c.s.Name, true, "this", now()
			} else if p := c.peers[id]; p != nil {
				if l := p.link(); l == linkRelay && d["online"] == true || l != "" && l != linkRelay {
					d["online"], d["link"] = true, l
				}
			}
			if x := c.devices[id]; d["link"] == linkRelay && x != nil && (x.Cloudflare || c.me2.Cloudflare) {
				d["cloudflare"] = true
			}
			if d["name"] == "" {
				d["name"] = kindName(m.Kind)
			}
			devices = append(devices, d)
		}
	}
	joins := []map[string]any{}
	for _, j := range c.joins {
		joins = append(joins, map[string]any{"id": j.ID, "kind": j.Kind, "created": j.Created, "ip": j.IP})
	}
	c.mu.Unlock()
	if u := userOf(r); u != nil {
		s.hostState(u, out, devices)
		if h, ok := out["host"].(map[string]any); ok {
			h["way"], h["cloudflare"] = s.a.browserWay(r), edge.Behind(r)
		}
	}
	sort.Slice(devices, func(i, j int) bool {
		a, b := devices[i], devices[j]
		if a["this"] != b["this"] {
			return a["this"].(bool)
		}
		return strings.ToLower(a["name"].(string)) < strings.ToLower(b["name"].(string))
	})
	out["shell"], out["saves"] = s.shell != nil, s.saves.list()
	out["account"], out["devices"], out["joins"] = acc, devices, joins
	if c.uid == 0 { // it lists every folder and where it is, also to someone who may not see them
		out["folders"] = s.folders()
	}
	if s.drive != nil {
		out["drive"] = s.drive.Status()
	} else {
		out["drive"] = driveStatus{}
	}
	writeJSON(w, out)
}

func kindName(k string) string {
	switch k {
	case "windows":
		return "Windows PC"
	case "mac":
		return "Mac"
	case "linux":
		return "Linux computer"
	case "nas":
		return "NAS"
	case "android":
		return "Android phone"
	case "ios":
		return "iPhone or iPad"
	}
	return "Device"
}

type sharedFolder struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	OK    bool   `json:"ok"`
	Files int64  `json:"files"`
	Bytes int64  `json:"bytes"`
}

func (s *appServer) folders() []sharedFolder {
	out := []sharedFolder{}
	for _, name := range s.a.idx.enabledRoots() {
		f := sharedFolder{Name: name, Path: s.a.idx.abs(name)}
		if fi, err := os.Stat(f.Path); err == nil && fi.IsDir() {
			f.OK = true
		}
		_ = s.a.st.db.QueryRow(`SELECT count(*), coalesce(sum(size),0) FROM files WHERE is_dir=0 AND path >= ? AND path < ?`, name+"/", name+"0").Scan(&f.Files, &f.Bytes)
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

func (s *appServer) events(w http.ResponseWriter, r *http.Request) {
	ch := make(chan struct{}, 1)
	s.c.mu.Lock()
	s.c.subs[ch] = true
	s.c.mu.Unlock()
	defer func() {
		s.c.mu.Lock()
		delete(s.c.subs, ch)
		s.c.mu.Unlock()
	}()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	rc := http.NewResponseController(w)
	_, _ = io.WriteString(w, "event: state\ndata: {}\n\n")
	_ = rc.Flush()
	t := time.NewTicker(20 * time.Second)
	defer t.Stop()
	for {
		msg := ": still here\n\n"
		select {
		case <-r.Context().Done():
			return
		case <-ch:
			msg = "event: state\ndata: {}\n\n"
		case <-t.C:
		}
		if _, err := io.WriteString(w, msg); err != nil || rc.Flush() != nil {
			return
		}
	}
}

// ---- account ----

func (s *appServer) signin(w http.ResponseWriter, r *http.Request) {
	var in struct{ Provider string }
	_ = readJSON(r, &in)
	u, err := s.c.startSignin(in.Provider)
	if err != nil {
		s.reply(w, err)
		return
	}
	if s.open != nil {
		s.open(u)
	}
	writeJSON(w, map[string]string{"url": u})
}

func (s *appServer) signedIn(w http.ResponseWriter, r *http.Request) {
	var in struct{ URL string }
	if readJSON(r, &in) != nil {
		httpErr(w, 400, "bad request")
		return
	}
	s.reply(w, s.c.signedIn(in.URL))
}

func (s *appServer) useServer(w http.ResponseWriter, r *http.Request) {
	var in struct{ Address string }
	if readJSON(r, &in) != nil {
		httpErr(w, 400, "bad request")
		return
	}
	s.reply(w, s.c.useServer(r.Context(), in.Address))
}

type codeIn struct{ Code string }

func (s *appServer) join(w http.ResponseWriter, r *http.Request) {
	var in codeIn
	if readJSON(r, &in) != nil {
		httpErr(w, 400, "bad request")
		return
	}
	s.reply(w, s.c.join(r.Context(), in.Code))
}

func (s *appServer) recover(w http.ResponseWriter, r *http.Request) {
	var in codeIn
	if readJSON(r, &in) != nil {
		httpErr(w, 400, "bad request")
		return
	}
	s.reply(w, s.c.recover(r.Context(), in.Code))
}

func (s *appServer) approve(w http.ResponseWriter, r *http.Request) {
	var in codeIn
	if readJSON(r, &in) != nil {
		httpErr(w, 400, "bad request")
		return
	}
	s.reply(w, s.c.approve(r.Context(), r.PathValue("id"), in.Code))
}

// approval is what the person answers on a new device: did the other one say yes, or
// should this one ask again.
func (s *appServer) approval(w http.ResponseWriter, r *http.Request) {
	var in struct{ Answer string }
	if readJSON(r, &in) != nil {
		httpErr(w, 400, "bad request")
		return
	}
	s.reply(w, s.c.answer(in.Answer))
}

// check is the person's word that the devices they were shown after a recovery are all
// theirs.
func (s *appServer) check(w http.ResponseWriter, r *http.Request) {
	var in struct{ Devices []string }
	if readJSON(r, &in) != nil {
		httpErr(w, 400, "bad request")
		return
	}
	err := s.c.allMine(in.Devices)
	if err == nil && s.drive != nil && s.c.driveWanted() {
		go func() { _ = s.drive.Set(true); s.c.changed() }()
	}
	s.reply(w, err)
}

func (s *appServer) invite(w http.ResponseWriter, r *http.Request) {
	var in struct{ Hours int }
	_ = readJSON(r, &in)
	s.newInvite(w, r, in.Hours)
}

func (s *appServer) newInvite(w http.ResponseWriter, r *http.Request, hours int) {
	code, exp, err := s.c.invite(r.Context(), time.Duration(min(max(hours, 1), 168))*time.Hour)
	if err != nil {
		s.reply(w, err)
		return
	}
	png, err := qrPNG(product.Links+"join?code="+url.QueryEscape(code), 480)
	if err != nil {
		httpErr(w, 500, "could not draw the QR code")
		return
	}
	writeJSON(w, map[string]any{"code": code, "expires": exp, "qr": "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)})
}

func deviceName(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 60 || strings.ContainsAny(s, "/\\<>:\"|?*\x00\r\n") || strings.HasPrefix(s, ".") {
		return "", errors.New(`Pick a name of up to 60 characters without / \ : * ? " < > |`)
	}
	return s, nil
}

func (s *appServer) rename(w http.ResponseWriter, r *http.Request) {
	var in struct{ Name string }
	_ = readJSON(r, &in)
	name, err := deviceName(in.Name)
	if err != nil {
		httpErr(w, 400, err.Error())
		return
	}
	s.c.mu.Lock()
	s.c.s.Name = name
	_ = s.c.save()
	s.c.mu.Unlock()
	s.c.publishSoon()
	s.c.changed()
	ok(w)
}

func (s *appServer) recovery(w http.ResponseWriter, r *http.Request) {
	code, err := s.c.newRecovery(r.Context())
	if err != nil {
		s.reply(w, err)
		return
	}
	writeJSON(w, map[string]string{"code": code})
}

func (s *appServer) recoverySaved(w http.ResponseWriter, r *http.Request) {
	s.c.mu.Lock()
	s.c.s.Recovery, s.c.s.NewCode, s.c.s.CodeNotice = true, false, ""
	_ = s.c.save()
	s.c.mu.Unlock()
	s.c.changed()
	ok(w)
}

func (s *appServer) signout(w http.ResponseWriter, r *http.Request) {
	var in struct {
		LastManager bool `json:"last_manager"` // the person knows nobody else can let them back in
	}
	_ = readJSON(r, &in)
	err := s.c.mayLeave(in.LastManager)
	if err == nil {
		drive := s.drive != nil && s.drive.Status().On
		if drive {
			_ = s.drive.Set(false)
		}
		if err = s.c.leave(r.Context(), in.LastManager); drive && errors.Is(err, errLastManager) {
			_ = s.drive.Set(true)
		}
	}
	if errors.Is(err, errLastManager) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_ = jsonEncode(w, map[string]string{"error": sentence(err), "code": "last_manager"})
		return
	}
	if err != nil { // it left either way, and another device can remove it
		writeJSON(w, map[string]any{"ok": true, "note": "This device is signed out, but " + product.Connect + " couldn't be told. Remove it from the list on another device."})
		return
	}
	ok(w)
}

func (s *appServer) setDrive(w http.ResponseWriter, r *http.Request) {
	var in struct{ On bool }
	if readJSON(r, &in) != nil {
		httpErr(w, 400, "bad request")
		return
	}
	if s.drive == nil {
		httpErr(w, 400, "This device can't show the drive")
		return
	}
	if err := s.c.working(); in.On && err != nil {
		s.reply(w, err)
		return
	}
	err := s.drive.Set(in.On)
	s.c.mu.Lock()
	s.c.s.Drive = in.On && err == nil
	_ = s.c.save()
	s.c.mu.Unlock()
	s.c.changed()
	s.reply(w, err)
}

// outbox lists edits made in the drive that their devices don't have yet.
func (s *appServer) outbox(w http.ResponseWriter, r *http.Request) {
	out := []drive.Outgoing{}
	if s.drive != nil {
		out = append(out, s.drive.Outbox()...)
	}
	writeJSON(w, out)
}

// settle does what the person chose for one that can't be sent: try again, save a copy
// to Downloads, or throw it away.
func (s *appServer) settle(w http.ResponseWriter, r *http.Request) {
	var in struct{ Action string }
	if readJSON(r, &in) != nil || s.drive == nil {
		httpErr(w, 400, "bad request")
		return
	}
	dir := ""
	if in.Action == "save" {
		var err error
		if dir, err = downloadsDir(); err != nil {
			httpErr(w, 500, product.Name+" can't open your Downloads folder")
			return
		}
	}
	err := s.drive.Settle(r.PathValue("id"), in.Action, dir)
	s.c.changed()
	s.reply(w, err)
}

// ---- folders on this device ----

type place struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

func (s *appServer) browse(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("path")
	home, _ := os.UserHomeDir()
	if p == "" {
		p = home
	}
	if !filepath.IsAbs(p) {
		httpErr(w, 400, "Not a folder")
		return
	}
	p = filepath.Clean(p)
	des, err := os.ReadDir(p)
	if err != nil {
		msg := "That folder can't be opened"
		if errors.Is(err, fs.ErrPermission) && runtime.GOOS == "darwin" {
			msg = "macOS keeps this folder private. Allow " + product.Name + " under System Settings, Privacy & Security, Files and Folders"
		}
		httpErr(w, 400, msg)
		return
	}
	dirs := []place{}
	type file struct {
		place
		Size int64 `json:"size"`
	}
	files := []file{} // only when choosing what to send
	for _, d := range des {
		if strings.HasPrefix(d.Name(), ".") || s.a.idx.excluded(d.Name()) || hiddenDir(d) {
			continue
		}
		if !d.IsDir() {
			if fi, err := d.Info(); err == nil && fi.Mode().IsRegular() && r.URL.Query().Get("files") == "1" {
				files = append(files, file{place{d.Name(), filepath.Join(p, d.Name())}, fi.Size()})
			}
			continue
		}
		dirs = append(dirs, place{d.Name(), filepath.Join(p, d.Name())})
	}
	sort.Slice(dirs, func(i, j int) bool { return strings.ToLower(dirs[i].Name) < strings.ToLower(dirs[j].Name) })
	parent := filepath.Dir(p)
	if parent == p {
		parent = ""
	}
	out := map[string]any{"path": p, "parent": parent, "places": places(home), "dirs": dirs}
	if r.URL.Query().Get("files") == "1" {
		sort.Slice(files, func(i, j int) bool { return strings.ToLower(files[i].Name) < strings.ToLower(files[j].Name) })
		out["files"] = files
	}
	writeJSON(w, out)
}

// places are the folders people usually mean, then the drives.
func places(home string) []place {
	out := []place{}
	add := func(name, p string) {
		if fi, err := os.Stat(p); err == nil && fi.IsDir() {
			out = append(out, place{name, p})
		}
	}
	for _, n := range []string{"Desktop", "Documents", "Downloads", "Pictures", "Music", "Videos", "Movies"} {
		add(n, filepath.Join(home, n))
	}
	switch runtime.GOOS {
	case "windows":
		for d := 'C'; d <= 'Z'; d++ {
			add("Drive "+string(d), string(d)+`:\`)
		}
	case "darwin":
		if des, err := os.ReadDir("/Volumes"); err == nil {
			for _, d := range des {
				add(d.Name(), "/Volumes/"+d.Name())
			}
		}
	default:
		for _, base := range []string{"/media", "/run/media", "/mnt"} {
			if des, err := os.ReadDir(base); err == nil {
				for _, d := range des {
					add(d.Name(), filepath.Join(base, d.Name()))
				}
			}
		}
	}
	return out
}

var folderMu sync.Mutex

func (s *appServer) addFolder(w http.ResponseWriter, r *http.Request) {
	var in struct{ Path, Name string }
	if readJSON(r, &in) != nil {
		httpErr(w, 400, "bad request")
		return
	}
	name, err := s.a.shareFolder(in.Path, in.Name)
	if err != nil {
		s.reply(w, err)
		return
	}
	s.c.publishSoon()
	s.c.changed()
	writeJSON(w, map[string]string{"name": name})
}

// shareFolder makes a folder anywhere on this computer a library of its own.
func (a *App) shareFolder(p, name string) (string, error) {
	if !filepath.IsAbs(p) {
		return "", errors.New("choose a folder")
	}
	real, err := filepath.EvalSymlinks(filepath.Clean(p))
	if err != nil {
		return "", errors.New("that folder isn't there any more")
	}
	if fi, err := os.Stat(real); err != nil || !fi.IsDir() {
		return "", errors.New("that isn't a folder")
	}
	if _, err := os.ReadDir(real); err != nil {
		return "", errors.New(product.Name + " isn't allowed to open that folder")
	}
	inside := func(p, dir string) bool {
		r, err := filepath.Rel(dir, p)
		return err == nil && r != ".." && !strings.HasPrefix(r, ".."+string(os.PathSeparator))
	}
	if state, err := filepath.EvalSymlinks(a.cfg.StateDir); err == nil && (inside(state, real) || inside(real, state)) {
		return "", errors.New("that folder holds " + product.Name + "'s own keys, so it can't be shared; choose a folder inside it, such as Documents")
	}
	if home, err := os.UserHomeDir(); err == nil {
		if d := filepath.Join(home, product.Name); inside(real, d) || inside(d, real) { // the drive: it would share everyone's files back to them
			if _, err := os.Stat(d); err == nil {
				return "", errors.New("that folder holds the " + product.Name + " drive, so it can't be shared; choose a folder inside it, such as Documents")
			}
		}
	}
	if runtime.GOOS != "windows" && filepath.Dir(real) == real {
		return "", errors.New("choose a folder, not the whole disk")
	}
	folderMu.Lock()
	defer folderMu.Unlock()
	mapped := map[string]string{}
	a.st.getJSON("folders", &mapped)
	for n, dir := range mapped {
		switch {
		case inside(real, dir):
			return "", errors.New("that folder is already shared as part of " + n)
		case inside(dir, real):
			return "", errors.New("part of that folder is already shared as " + n + "; stop sharing that one first")
		}
	}
	if name = strings.TrimSpace(name); name == "" {
		if name = filepath.Base(real); filepath.Dir(real) == real { // a whole drive
			name = "Drive " + strings.TrimRight(filepath.VolumeName(real), `:\`)
		}
	}
	if a.validName(name) != nil {
		return "", errors.New("that name can't be used for a shared folder")
	}
	taken := map[string]bool{}
	for _, ri := range a.availableRoots() {
		taken[strings.ToLower(ri.Name)] = true
	}
	for _, n := range a.remoteNames() {
		taken[strings.ToLower(n)] = true
	}
	// A name stays with its folder for good: keys, links and the trash of a folder that
	// was shared before must never lead to another one.
	was := map[string]string{}
	a.st.getJSON("folder_names", &was)
	owned := func(n string) bool {
		for old, dir := range was {
			if strings.EqualFold(old, n) && dir != real {
				return true
			}
		}
		return false
	}
	base := name
	for i := 2; taken[strings.ToLower(name)] || owned(name); i++ {
		name = base + " " + strconv.Itoa(i)
	}
	was[name] = real
	a.st.setJSON("folder_names", was)
	mapped[name] = real
	a.st.setJSON("folders", mapped)
	var roots []string
	a.st.getJSON("roots", &roots)
	a.st.setJSON("roots", append(roots, name))
	a.idx.reloadSettings()
	a.idx.Rescan()
	return name, nil
}

// removeFolder stops sharing. The files stay where they are; links into the folder stop.
func (s *appServer) removeFolder(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	folderMu.Lock()
	defer folderMu.Unlock()
	a := s.a
	mapped := map[string]string{}
	a.st.getJSON("folders", &mapped)
	var roots, keep []string
	a.st.getJSON("roots", &roots)
	found := false
	for _, x := range roots {
		if x == name {
			found = true
			continue
		}
		keep = append(keep, x)
	}
	if !found {
		httpErr(w, 404, "That folder isn't shared")
		return
	}
	if keep == nil {
		keep = []string{}
	}
	delete(mapped, name)
	a.st.setJSON("folders", mapped)
	a.st.setJSON("roots", keep)
	// another folder may take this name later: nothing that pointed here may point there
	_, _ = a.st.exec(`UPDATE shares SET revoked=1 WHERE mode IN ('link','receive') AND (path=? OR (path >= ? AND path < ?))`, name, name+"/", name+"0")
	_, _ = a.st.exec(`DELETE FROM share_items WHERE path=? OR (path >= ? AND path < ?)`, name, name+"/", name+"0")
	_, _ = a.st.exec(`DELETE FROM favs WHERE path=? OR (path >= ? AND path < ?)`, name, name+"/", name+"0")
	a.dropTokenFolder(name)
	a.idx.reloadSettings()
	a.idx.Rescan()
	s.c.publishSoon()
	s.c.changed()
	ok(w)
}

// ---- files on any device ----

// peerHeaders are the reply headers of another device that are passed on. Anything
// about cookies, framing or script policy is decided here instead.
var peerHeaders = []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges", "Content-Disposition", "Etag", "Last-Modified", "Cache-Control"}

func (s *appServer) peerProxy(w http.ResponseWriter, r *http.Request) {
	dev := r.PathValue("device")
	uri := "/api/" + strings.TrimPrefix(r.URL.EscapedPath(), "/api/peer/"+dev+"/api/")
	if r.URL.RawQuery != "" {
		uri += "?" + r.URL.RawQuery
	}
	_, me, on := s.c.ready()
	if dev == "this" || (on && dev == me.ID()) {
		u, err := url.ParseRequestURI(uri)
		if err != nil {
			httpErr(w, 400, "bad request")
			return
		}
		r2 := r.Clone(r.Context())
		r2.URL, r2.RequestURI = u, uri
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		s.a.devMux.ServeHTTP(w, r2)
		return
	}
	p, err := s.c.peer(dev)
	if err != nil {
		s.reply(w, err)
		return
	}
	hdr := map[string]string{}
	for _, k := range innerHeaders {
		if v := r.Header.Get(k); v != "" {
			hdr[k] = v
		}
	}
	var body io.Reader
	if r.ContentLength != 0 {
		body = r.Body
	}
	var resp *peerResp
	if r.Method == http.MethodGet && body == nil {
		resp, err = p.get(r.Context(), uri, hdr)
	} else {
		resp, err = p.do(r.Context(), r.Method, uri, hdr, body, r.ContentLength)
	}
	if err != nil {
		if r.Context().Err() == nil {
			s.reply(w, err)
		}
		return
	}
	defer resp.Body.Close()
	h := w.Header()
	for _, k := range peerHeaders {
		if v := resp.Header[k]; v != "" {
			h.Set(k, v)
		}
	}
	// A file from another device is content, never part of the app. Its type is rewritten
	// from a list, not passed on: "application/pdf;,text/html" is a PDF to one parser
	// and a web page to a browser.
	h.Set("Content-Type", plainType(h.Get("Content-Type")))
	if h.Get("Content-Type") == "application/pdf" { // browsers' PDF viewers don't work in a sandbox
		h.Set("Content-Security-Policy", "default-src 'none'; object-src 'self'; style-src 'unsafe-inline'; frame-ancestors 'self'")
	} else {
		h.Set("Content-Security-Policy", "sandbox; default-src 'none'; img-src 'self' data:; media-src 'self'; style-src 'unsafe-inline'")
	}
	h.Set("X-Frame-Options", "SAMEORIGIN")                      // a PDF is shown inside the app
	if resp.Status == http.StatusUnauthorized && s.c.uid != 0 { // the page takes a 401 as signed out here
		resp.Status = http.StatusForbidden
	}
	w.WriteHeader(resp.Status)
	if r.Method == http.MethodHead {
		return
	}
	bp := copyBufs.Get().(*[]byte)
	defer copyBufs.Put(bp)
	if _, err := io.CopyBuffer(onlyWriter{w}, resp.Body, *bp); err != nil {
		panic(http.ErrAbortHandler) // cut the connection, so half a file isn't taken for all of it
	}
}

// plainType is the one spelling of a content type a browser can't misread, or
// application/octet-stream for anything that isn't shown as it is.
func plainType(s string) string {
	ct, _, err := mime.ParseMediaType(s)
	if err != nil || strings.ContainsAny(s, ",\r\n") {
		return "application/octet-stream"
	}
	switch kind, sub, _ := strings.Cut(ct, "/"); {
	case ct == "application/json" || ct == "application/pdf" || ct == "application/zip":
		return ct
	case ct == "text/plain":
		return "text/plain; charset=utf-8"
	case (kind == "image" || kind == "video" || kind == "audio") && !strings.ContainsAny(sub, " ;,") && len(sub) < 40:
		return ct // the sandbox takes the scripts out of an SVG
	}
	return "application/octet-stream"
}

type onlyWriter struct{ io.Writer }

type foundEntry struct {
	Device string `json:"device"`
	Entry
}

// search asks every reachable device at once and doesn't wait long for any.
func (s *appServer) search(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if err := checkQuery(q.Get("q")); err != nil {
		httpErr(w, 400, sentence(err))
		return
	}
	roster, me, on := s.c.ready()
	out := struct {
		Results []foundEntry `json:"results"`
		Missing []string     `json:"missing"`
	}{[]foundEntry{}, []string{}}
	self := "this"
	if on {
		self = me.ID()
	}
	res, err := s.a.search(userOf(r), SearchQuery{Q: q.Get("q"), Kind: q.Get("kind"), Limit: 100})
	if err != nil {
		httpErr(w, 400, sentence(err))
		return
	}
	for _, e := range res.Entries {
		out.Results = append(out.Results, foundEntry{self, e})
	}
	if on {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		var mu sync.Mutex
		var wg sync.WaitGroup
		for _, id := range roster.IDs() {
			if id == me.ID() || !hasFiles(roster.Devices[id].Kind) {
				continue
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				var got SearchResult
				p, err := s.c.peer(id)
				if err == nil {
					err = p.json(ctx, "GET", "/api/search?limit=100&kind="+url.QueryEscape(q.Get("kind"))+"&q="+url.QueryEscape(q.Get("q")), nil, &got)
				}
				mu.Lock()
				defer mu.Unlock()
				if err != nil {
					out.Missing = append(out.Missing, id)
					return
				}
				for _, e := range got.Entries {
					out.Results = append(out.Results, foundEntry{id, e})
				}
			}()
		}
		wg.Wait()
	}
	sort.Strings(out.Missing)
	writeJSON(w, out)
}

// hasFiles: phones open files but don't serve any yet.
func hasFiles(kind string) bool { return kind != "android" && kind != "ios" && kind != "web" }

// openBrowser shows url in the person's own browser.
func openBrowser(u string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", u)
	case "darwin":
		cmd = exec.Command("open", u)
	default:
		cmd = exec.Command("xdg-open", u)
	}
	if err := cmd.Start(); err != nil {
		log.Printf("could not open a browser: %v", err)
		return
	}
	go func() { _ = cmd.Wait() }()
}

func listenLoopback(port string) (net.Listener, error) {
	if ln, err := net.Listen("tcp", "127.0.0.1:"+port); err == nil {
		return ln, nil
	}
	return net.Listen("tcp", "127.0.0.1:0")
}
