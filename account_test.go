package main

// Whole devices against a real Connect server, in one process: signing in, being
// approved, reaching each other, share links from outside, and being removed.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"burrow/internal/account"
	"burrow/internal/broker"
	"burrow/internal/broker/brokertest"
	"burrow/internal/drive"
)

// device is a whole Burrow with its app window open.
type device struct {
	t     *testing.T
	n     *node
	s     *appServer
	base  string
	c     *http.Client
	dir   string // holds the folders it shares
	roots *x509.CertPool
}

func newDevice(t *testing.T, srv *brokertest.Server, name, kind string, lan bool) *device {
	t.Helper()
	t.Setenv("BURROW_CONNECT_URL", srv.URL)
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	cfg := Config{Addr: "127.0.0.1:0", StateDir: state, DataDir: filepath.Join(state, "library"), DropDir: filepath.Join(state, "drop"), ScanInterval: time.Hour, Watch: true}
	for _, d := range []string{cfg.DataDir, cfg.DropDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	n, err := startNode(ctx, cfg, kind, true)
	if err != nil {
		t.Fatal(err)
	}
	if lan { // loopback stands in for the home network
		n.a.st.set("lan_url", "https://"+n.a.cfg.Addr)
	} else {
		n.a.st.set("lan_url", "https://127.0.0.1:1") // nobody answers: like being away from home
	}
	d := &device{t: t, n: n, dir: filepath.Join(dir, "files")}
	cert := func() *tls.Config {
		var once sync.Once
		var crt tls.Certificate
		return &tls.Config{NextProtos: []string{"http/1.1"}, GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			once.Do(func() { crt, d.roots = brokertest.Cert(t, n.a.acct.shareHost()) })
			return &crt, nil
		}}
	}
	n.a.acct.shareTLSOverride = cert
	n.a.acct.s.Name = name
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	d.s = &appServer{a: n.a, c: n.a.acct, secret: "k-" + name, host: ln.Addr().String()}
	hs := &http.Server{Handler: d.s.routes()}
	go func() { _ = hs.Serve(ln) }()
	d.base = "http://" + d.s.host
	jar, _ := cookiejar.New(nil)
	d.c = &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if r, err := d.c.Get(d.s.openURL("")); err != nil || r.StatusCode != 303 {
		t.Fatal("open", r, err)
	}
	t.Cleanup(func() { hs.Close(); cancel(); n.close() })
	return d
}

func (d *device) write(rel, body string) string {
	p := filepath.Join(d.dir, rel)
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		d.t.Fatal(err)
	}
	return p
}

func (d *device) req(method, path string, body any) (int, []byte, http.Header) {
	d.t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case []byte:
		rd = bytes.NewReader(b)
	default:
		j, _ := json.Marshal(b)
		rd = bytes.NewReader(j)
	}
	r, _ := http.NewRequest(method, d.base+path, rd)
	r.Header.Set("X-Burrow", "1")
	resp, err := d.c.Do(r)
	if err != nil {
		d.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b, resp.Header
}

func (d *device) do(method, path string, body any, want int, out any) {
	d.t.Helper()
	code, b, _ := d.req(method, path, body)
	if code != want {
		d.t.Fatalf("%s %s: got %d want %d: %s", method, path, code, want, b)
	}
	if out != nil {
		if err := json.Unmarshal(b, out); err != nil {
			d.t.Fatalf("%s %s: %v in %s", method, path, err, b)
		}
	}
}

type appState struct {
	Phase, Alert string
	Online       bool
	Leaving      bool
	Device       struct{ ID, Name string }
	Alerts       []struct{ About, Text string }
	Approve      struct{ Code, Error, Ask, Waiting, At string }
	Signin       struct {
		Error    string
		Declined bool
	}
	Account struct {
		Email          string
		Provider       string
		Manager        bool
		LastManager    bool   `json:"last_manager"`
		NewCode        string `json:"new_code"`
		RecoveryExists bool   `json:"recovery_exists"`
	}
	Devices []struct {
		ID, Name, Kind, Link  string
		This, Online, Manager bool
		Folders               int
	}
	Joins   []struct{ ID, Kind string }
	Folders []sharedFolder
}

func (d *device) state() appState {
	d.t.Helper()
	var s appState
	d.do("GET", "/api/app/state", nil, 200, &s)
	return s
}

func (d *device) until(what string, ok func(appState) bool) appState {
	d.t.Helper()
	end := time.Now().Add(25 * time.Second)
	for {
		s := d.state()
		if ok(s) {
			return s
		}
		if time.Now().After(end) {
			b, _ := json.MarshalIndent(s, "", " ")
			d.t.Fatalf("%s: still waiting for: %s\n%s", d.n.a.acct.s.Name, what, b)
		}
		time.Sleep(60 * time.Millisecond)
	}
}

func (d *device) id() string { return d.state().Device.ID }

// signIn plays the person in the browser.
func (d *device) signIn(srv *brokertest.Server, email string) {
	d.t.Helper()
	var out struct{ URL string }
	d.do("POST", "/api/app/signin", nil, 200, &out)
	d.follow(srv.SignIn(out.URL, email))
}

func (d *device) follow(back string) {
	d.t.Helper()
	r, err := http.Get(back)
	if err != nil {
		d.t.Fatal(err)
	}
	r.Body.Close()
}

// A server with usernames and passwords, from the first launch to a device on the account.
func TestAccountWithAPassword(t *testing.T) {
	srv := brokertest.NewTest(t, brokertest.Passwords)
	srv.AddLogin("Ann", "correct horse battery")
	pc := newDevice(t, srv, "PC", "windows", true)
	builtFor(t, "")
	pc.use(srv.URL, 200)
	if s := pc.server(); !s.Own || !slices.Equal(s.Providers, []string{"password"}) {
		t.Fatalf("%+v", s)
	}
	var out struct{ URL string }
	pc.do("POST", "/api/app/signin", map[string]string{"provider": "password"}, 200, &out)
	if !strings.HasPrefix(out.URL, srv.URL+"/signin/password?") {
		t.Fatal(out.URL)
	}
	pc.follow(srv.SignInAs(out.URL, "ann", "correct horse battery"))
	if a := pc.ready().Account; a.Email != "Ann" || a.Provider != "password" {
		t.Fatalf("%+v", a)
	}
}

func (d *device) ready() appState {
	d.t.Helper()
	return d.until("ready and online", func(s appState) bool { return s.Phase == phaseReady && s.Online })
}

// approveOn signs d in and approves it on by, typing the digits d shows.
func (d *device) approveOn(srv *brokertest.Server, by *device, email string) {
	d.t.Helper()
	d.signIn(srv, email)
	j := by.until("a request to approve", func(s appState) bool { return len(s.Joins) == 1 }).Joins[0]
	if d.state().Approve.Code != "" {
		d.t.Fatal("digits shown before anyone opened the request")
	}
	by.do("POST", "/api/app/joins/"+j.ID+"/open", nil, 200, nil)
	digits := d.until("the digits", func(s appState) bool { return len(s.Approve.Code) == 6 }).Approve.Code
	wrong := "000000"
	if digits == wrong {
		wrong = "000001"
	}
	by.do("POST", "/api/app/joins/"+j.ID+"/approve", map[string]string{"code": wrong}, 400, nil)
	by.do("POST", "/api/app/joins/"+j.ID+"/approve", map[string]string{"code": digits[:3] + " " + digits[3:]}, 200, nil)
	if s := d.until("the question", func(s appState) bool { return s.Approve.Ask == "confirm" }); s.Approve.Code != digits {
		d.t.Fatalf("asked about %q, but %q was typed", s.Approve.Code, digits)
	}
	if s := d.state(); s.Phase != phaseApprove || len(s.Devices) != 0 {
		d.t.Fatalf("on the list before the person said so: %+v", s)
	}
	d.do("POST", "/api/app/approval", map[string]string{"answer": "yes"}, 200, nil)
	d.ready()
	// each hears a moment later that the other one is on; before that it counts as asleep
	d.until("the approving device is on", hasOn(by.id()))
	by.until("the new device is on", hasOn(d.id()))
}

func hasOn(id string) func(appState) bool {
	return func(s appState) bool {
		for _, d := range s.Devices {
			if d.ID == id {
				return d.Online
			}
		}
		return false
	}
}

func TestAccountEndToEnd(t *testing.T) {
	srv := brokertest.NewTest(t)
	const who = "ann@example.test"

	pc := newDevice(t, srv, "Study PC", "windows", true)
	pc.write("Photos/2026/beach.txt", "sand and sea")
	big := make([]byte, 9<<20+123)
	r := rand.NewChaCha8([32]byte{1})
	_, _ = r.Read(big)
	pc.write("Photos/movie.bin", string(big))
	pc.write("Private/diary.txt", "secret")
	pc.signIn(srv, who)
	if s := pc.ready(); !s.Account.Manager || s.Account.Email != who || len(s.Devices) != 1 {
		t.Fatalf("first device: %+v", s)
	}
	pc.do("POST", "/api/app/folders", map[string]string{"path": filepath.Join(pc.dir, "Photos")}, 200, nil)
	// the same folder, one inside it, one around it, and the keys
	pc.do("POST", "/api/app/folders", map[string]string{"path": filepath.Join(pc.dir, "Photos")}, 400, nil)
	pc.do("POST", "/api/app/folders", map[string]string{"path": filepath.Join(pc.dir, "Photos", "2026")}, 400, nil)
	pc.do("POST", "/api/app/folders", map[string]string{"path": pc.dir}, 400, nil)
	pc.do("POST", "/api/app/folders", map[string]string{"path": pc.n.a.cfg.StateDir}, 400, nil)
	pc.do("POST", "/api/app/folders", map[string]string{"path": filepath.Dir(pc.n.a.cfg.StateDir)}, 400, nil)

	// a second computer, away from home: everything goes through the relay
	laptop := newDevice(t, srv, "Laptop", "mac", false)
	laptop.approveOn(srv, pc, who)

	// a NAS with a join code, no browser and no approval
	var inv struct{ Code, QR string }
	pc.do("POST", "/api/app/invites", map[string]int{"hours": 1}, 200, &inv)
	nas := newDevice(t, srv, "Attic", "nas", true)
	nas.write("Media/song.txt", "la la")
	nas.do("POST", "/api/app/join", map[string]string{"code": inv.Code}, 200, nil)
	if s := nas.ready(); s.Account.Manager {
		t.Fatal("a NAS became a manager")
	}
	nas.do("POST", "/api/app/folders", map[string]string{"path": filepath.Join(nas.dir, "Media")}, 200, nil)
	thief := newDevice(t, srv, "Thief", "linux", true)
	thief.do("POST", "/api/app/join", map[string]string{"code": inv.Code}, 404, nil)

	all := func(s appState) bool {
		n := 0
		for _, d := range s.Devices {
			if d.Online && !strings.Contains(d.Name, "computer") {
				n++
			}
		}
		return n == 3
	}
	pcID, nasID := pc.id(), nas.id()
	// pc was told the home address of the NAS, but the laptop reaches pc by relay only if its home address is unknown
	pc.until("three devices", all)
	laptop.until("three devices", all)
	laptop.n.a.acct.mu.Lock()
	for _, d := range laptop.n.a.acct.devices {
		d.P.LAN = nil // away from home
	}
	laptop.n.a.acct.mu.Unlock()

	var ls struct {
		Entries []Entry
	}
	laptop.do("GET", "/api/peer/"+pcID+"/api/ls?path=", nil, 200, &ls)
	if got := names(ls.Entries); strings.Join(got, ",") != "Photos" {
		t.Fatalf("shared folders: %v", got)
	}
	if code, b, _ := laptop.req("GET", "/api/peer/"+pcID+"/api/raw?path=Photos/2026/beach.txt", nil); code != 200 || string(b) != "sand and sea" {
		t.Fatal("read through the relay", code, string(b))
	}
	if l := linkTo(laptop, pcID); l != linkRelay {
		t.Fatalf("laptop reached pc by %q, want the relay", l)
	}
	pc.do("GET", "/api/peer/"+nasID+"/api/ls?path=Media", nil, 200, &ls)
	if l := linkTo(pc, nasID); l != linkHome {
		t.Fatalf("pc reached the NAS by %q, want home", l)
	}
	for _, p := range []string{"Private/diary.txt", "../Private/diary.txt", "Photos/../../Private/diary.txt", "Photos/%2e%2e/%2e%2e/state/device.key"} {
		if code, b, _ := laptop.req("GET", "/api/peer/"+pcID+"/api/raw?path="+p, nil); code == 200 {
			t.Fatalf("%s was readable: %s", p, b)
		}
	}
	// a big file whole and in part
	if _, b, _ := laptop.req("GET", "/api/peer/"+pcID+"/api/raw?path=Photos/movie.bin", nil); sha256.Sum256(b) != sha256.Sum256(big) {
		t.Fatalf("big file damaged: %d bytes", len(b))
	}
	rq, _ := http.NewRequest("GET", laptop.base+"/api/peer/"+pcID+"/api/raw?path=Photos/movie.bin", nil)
	rq.Header.Set("Range", "bytes=5000000-5000099")
	rs, err := laptop.c.Do(rq)
	if err != nil {
		t.Fatal(err)
	}
	part, _ := io.ReadAll(rs.Body)
	rs.Body.Close()
	if rs.StatusCode != 206 || !bytes.Equal(part, big[5000000:5000100]) {
		t.Fatal("range", rs.StatusCode, len(part))
	}
	// what another device sends is content, never part of the app
	pc.write("Photos/evil.html", "<script>alert(1)</script>")
	if _, _, h := laptop.req("GET", "/api/peer/"+pcID+"/api/raw?path=Photos/evil.html", nil); !strings.Contains(h.Get("Content-Security-Policy"), "sandbox") {
		t.Fatal("a page from another device could run in the app")
	}

	// search over all of them
	var found struct {
		Results []foundEntry
		Missing []string
	}
	deadline := time.Now().Add(10 * time.Second)
	for len(found.Results) < 2 && time.Now().Before(deadline) {
		laptop.do("GET", "/api/app/search?q=txt", nil, 200, &found)
		time.Sleep(50 * time.Millisecond)
	}
	if len(found.Results) != 2 || len(found.Missing) != 0 {
		t.Fatalf("search: %+v", found)
	}

	// the drive's view of it, writes included
	testDriveFS(t, driveFS{laptop.n.a.acct}, pc)

	// a link for someone without Burrow: TLS from the visitor to the device
	var sh Share
	laptop.do("POST", "/api/peer/"+pcID+"/api/shares", map[string]any{"path": "Photos/2026/beach.txt"}, 200, &sh)
	host := pc.n.a.acct.shareHost()
	if want := srv.URL + "/l#" + host + "/" + sh.ID; sh.URL != want || !strings.HasSuffix(host, "."+brokertest.LinksDomain) {
		t.Fatalf("link %q, want %q", sh.URL, want)
	}
	visitor := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pc.roots},
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", srv.TLSAddr)
		}}}
	if conn, err := tls.Dial("tcp", srv.TLSAddr, &tls.Config{ServerName: host, InsecureSkipVerify: true}); err != nil { // makes the device's certificate
		t.Fatal(err)
	} else {
		conn.Close()
	}
	visitor.Transport.(*http.Transport).TLSClientConfig.RootCAs = pc.roots
	code, b := publicGet(t, visitor, "https://"+host+"/s/"+sh.ID+"/raw")
	if code != 200 || string(b) != "sand and sea" {
		t.Fatalf("visitor got %d %s", code, b)
	}
	for _, p := range []string{"/", "/api/state", "/api/app/state", "/api/ls?path=", "/mcp", "/api/peer/this/api/ls?path="} {
		if code, _ := publicGet(t, visitor, "https://"+host+p); code != 404 {
			t.Fatalf("a visitor gets %d for %s", code, p)
		}
	}

	// what the Connect server stored and sent says nothing about names or files
	db, _ := os.ReadFile(srv.DBPath)
	wal, _ := os.ReadFile(srv.DBPath + "-wal")
	for _, secret := range []string{"Study PC", "Attic", "Photos", "beach", "sand and sea", sh.ID, "127.0.0.1:"} {
		if bytes.Contains(db, []byte(secret)) || bytes.Contains(wal, []byte(secret)) {
			t.Errorf("the Connect server's database holds %q", secret)
		}
	}

	// removing the laptop ends its access at once, sessions included
	laptopID := laptop.id()
	pe, err := laptop.n.a.acct.peer(nasID)
	if err != nil {
		t.Fatal(err)
	}
	if err := pe.json(context.Background(), "GET", "/api/ls?path=", nil, nil); err != nil {
		t.Fatal(err)
	}
	pc.do("DELETE", "/api/app/devices/"+laptopID, nil, 200, nil)
	nas.until("the laptop gone", func(s appState) bool { return len(s.Devices) == 2 })
	if err := pe.json(context.Background(), "GET", "/api/ls?path=", nil, nil); err == nil {
		t.Fatal("a removed device still reads files")
	}
	laptop.until("removed", func(s appState) bool { return s.Phase == phaseRemoved })
	nas.do("DELETE", "/api/app/devices/"+pcID, nil, 403, nil) // not a manager

	// a stopped folder takes its links with it
	pc.do("DELETE", "/api/app/folders/Photos", nil, 200, nil)
	if code, _ := publicGet(t, visitor, "https://"+host+"/s/"+sh.ID+"/raw"); code == 200 {
		t.Fatal("the link outlived its folder")
	}
	if _, err := os.Stat(filepath.Join(pc.dir, "Photos", "movie.bin")); err != nil {
		t.Fatal("stopping sharing touched the files", err)
	}
}

func linkTo(d *device, id string) string {
	for _, x := range d.state().Devices {
		if x.ID == id {
			return x.Link
		}
	}
	return ""
}

func testDriveFS(t *testing.T, f driveFS, owner *device) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	must := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("drive: %s: %v", what, err)
		}
	}
	top, err := f.List(ctx, "")
	must("top", err)
	if len(top) != 2 || top[0].Name != "Attic" || top[1].Name != "Study PC" {
		t.Fatalf("drive top: %+v", top)
	}
	mt := time.UnixMilli(1700000000123)
	in, err := f.Create(ctx, "Study PC/Photos/note.txt", strings.NewReader("one"), 3, mt)
	must("create", err)
	if in.Size != 3 || in.Mtime != mt.UnixMilli() {
		t.Fatalf("create: %+v", in)
	}
	if _, err := f.Create(ctx, "Study PC/Photos/note.txt", strings.NewReader("two"), 3, mt); err != drive.ErrExist {
		t.Fatal("create over a file:", err)
	}
	st, err := f.Stat(ctx, "Study PC/Photos/note.txt")
	must("stat", err)
	if st.Version() != in.Version() {
		t.Fatalf("stat says %+v, create said %+v", st, in)
	}
	in2, err := f.Replace(ctx, "Study PC/Photos/note.txt", strings.NewReader("three"), 5, mt.Add(time.Hour), in.Version())
	must("replace", err)
	if _, err := f.Replace(ctx, "Study PC/Photos/note.txt", strings.NewReader("four"), 4, mt, in.Version()); err != drive.ErrChanged {
		t.Fatal("replacing a version that is gone:", err)
	}
	b := make([]byte, 100)
	n, err := f.ReadAt(ctx, "Study PC/Photos/note.txt", in2.Version(), b, 1)
	must("read", err)
	if string(b[:n]) != "hree" {
		t.Fatalf("read %q", b[:n])
	}
	if _, err := f.ReadAt(ctx, "Study PC/Photos/note.txt", in.Version(), b, 0); err != drive.ErrChanged {
		t.Fatal("reading an old version:", err)
	}
	_, err = f.Mkdir(ctx, "Study PC/Photos/New folder")
	must("mkdir", err)
	must("rename", f.Rename(ctx, "Study PC/Photos/note.txt", "Study PC/Photos/New folder/n.txt"))
	if err := f.Rename(ctx, "Study PC/Photos/New folder/n.txt", "Attic/Media/n.txt"); err != drive.ErrCrossDevice {
		t.Fatal("rename across devices:", err)
	}
	if got, err := os.ReadFile(filepath.Join(owner.dir, "Photos/New folder/n.txt")); err != nil || string(got) != "three" {
		t.Fatal("on the owner's disk:", string(got), err)
	}
	must("remove", f.Remove(ctx, "Study PC/Photos/New folder"))
	if _, err := f.Stat(ctx, "Study PC/Photos/New folder"); err != drive.ErrNotExist {
		t.Fatal("stat of a removed folder:", err)
	}
	if _, err := f.List(ctx, "Study PC/Photos/nope"); err != drive.ErrNotExist {
		t.Fatal("list of nothing:", err)
	}
	if _, err := f.List(ctx, "Nobody/x"); err != drive.ErrNotExist {
		t.Fatal("list of an unknown device:", err)
	}
}

// Losing every device: the recovery code gets back in, and starting over works
// without it. Neither touches a file.
func TestRecoveryAndStartingOver(t *testing.T) {
	srv := brokertest.NewTest(t, func(c *broker.Config) { c.Quiet = -1 })
	const who = "bo@example.test"
	old := newDevice(t, srv, "Old PC", "windows", true)
	old.signIn(srv, who)
	old.ready()
	var rec struct{ Code string }
	old.do("POST", "/api/app/recovery", nil, 200, &rec)
	old.n.a.acct.stop() // stolen

	fresh := newDevice(t, srv, "New PC", "linux", true)
	fresh.signIn(srv, who)
	fresh.until("asked for approval", func(s appState) bool { return s.Phase == phaseApprove })
	fresh.do("POST", "/api/app/recover", map[string]string{"code": account.EncodeCode(account.RecoveryPrefix, account.Random(32))}, 400, nil)
	if s := fresh.state(); s.Phase != phaseApprove || s.Approve.Ask != "" {
		t.Fatalf("a wrong recovery code ended the approval: %+v", s)
	}
	fresh.do("POST", "/api/app/recover", map[string]string{"code": strings.ToLower(rec.Code)}, 200, nil)
	s := fresh.until("asked about the other devices", func(s appState) bool { return s.Phase == phaseCheck })
	if len(s.Devices) != 2 || !s.Account.Manager {
		t.Fatalf("after recovery: %+v", s)
	}
	for _, d := range s.Devices {
		if !d.This {
			fresh.do("DELETE", "/api/app/devices/"+d.ID, nil, 200, nil)
		}
	}
	if s := fresh.ready(); s.Account.NewCode == "" { // with nobody left to look at, it goes to work
		t.Fatalf("no new recovery code is offered: %+v", s)
	}

	third := newDevice(t, srv, "Third", "mac", true)
	third.signIn(srv, who)
	third.until("asked for approval", func(s appState) bool { return s.Phase == phaseApprove })
	third.do("POST", "/api/app/startover", nil, 200, nil)
	if s := third.ready(); len(s.Devices) != 1 {
		t.Fatalf("after starting over: %+v", s)
	}
	fresh.until("told it no longer belongs", func(s appState) bool { return s.Alert != "" })
	if fresh.state().Phase != phaseReady { // the server can't sign it out by itself
		t.Fatal("the server's word alone removed a device")
	}
}

func TestSignOutAndBack(t *testing.T) {
	srv := brokertest.NewTest(t)
	a := newDevice(t, srv, "A", "windows", true)
	a.signIn(srv, "cy@example.test")
	a.ready()
	b := newDevice(t, srv, "B", "linux", true)
	b.approveOn(srv, a, "cy@example.test")
	first := b.id()
	b.do("POST", "/api/app/signout", nil, 200, nil)
	if s := b.state(); s.Phase != phaseWelcome || s.Device.ID != "" {
		t.Fatalf("after signing out: %+v", s)
	}
	if _, err := os.Stat(filepath.Join(b.n.a.cfg.StateDir, "device.key")); err == nil {
		t.Fatal("the key stayed behind")
	}
	a.until("B gone", func(s appState) bool { return len(s.Devices) == 1 })
	b.approveOn(srv, a, "cy@example.test")
	if b.id() == first {
		t.Fatal("came back with the old key")
	}
}

func TestEnrollmentRefusals(t *testing.T) {
	srv := brokertest.NewTest(t)
	a := newDevice(t, srv, "A", "windows", true)
	a.signIn(srv, "di@example.test")
	a.ready()
	b := newDevice(t, srv, "B", "linux", true)
	b.approveOn(srv, a, "di@example.test")
	ra, ma, _ := a.n.a.acct.ready()
	_, mb, _ := b.n.a.acct.ready()
	hc := directClient(a.n.a.certPins())
	var last []byte
	post := func(path string, body []byte) (int, []byte, error) {
		last = body
		return postBin(hc, "https://"+a.n.a.cfg.Addr+path, body)
	}
	if _, _, _, code, err := enrollWith(mb, ma.ID(), ra.Devices[ma.ID()].Public, post); code != 200 || err != nil {
		t.Fatal(code, err)
	}
	if code, _, _ := post("/api/d/enroll", last); code != 409 {
		t.Fatal("a recorded enrollment was accepted again:", code)
	}
	if _, _, _, code, _ := enrollWith(account.NewIdentity(), ma.ID(), ma.Public, post); code != 401 {
		t.Fatal("a stranger enrolled:", code)
	}
	// someone else answers in a's place
	if _, _, _, _, err := enrollWith(mb, ma.ID(), account.NewIdentity().Public, func(path string, body []byte) (int, []byte, error) {
		time.Sleep(2 * time.Millisecond)
		return post(path, body)
	}); err != errChAuth {
		t.Fatal("an impostor's answer was accepted:", err)
	}
	last[len(last)-70] ^= 1
	if code, _, _ := post("/api/d/enroll", last); code != 401 {
		t.Fatal("a changed enrollment was accepted:", code)
	}
}

// The app's own address: only its window may use it.
func TestAppAddressIsPrivate(t *testing.T) {
	srv := brokertest.NewTest(t)
	d := newDevice(t, srv, "A", "linux", true)
	try := func(host, path string, cookies bool) int {
		r, _ := http.NewRequest("GET", d.base+path, nil)
		r.Host = host
		c := http.DefaultClient
		if cookies {
			c = d.c
		}
		resp, err := c.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if c := try(d.s.host, "/api/app/state", false); c != 401 {
		t.Fatal("state without a session:", c)
	}
	if c := try("evil.example", "/api/app/state", true); c != 404 {
		t.Fatal("another host name (DNS rebinding):", c)
	}
	if c := try(d.s.host, "/open?k=wrong", false); c != 403 {
		t.Fatal("wrong secret:", c)
	}
	r, _ := http.NewRequest("POST", d.base+"/api/app/signout", nil) // no X-Burrow: a form on another site
	resp, err := d.c.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Fatal("cross-site request:", resp.StatusCode)
	}
}

func TestVisitorAddresses(t *testing.T) {
	for from, want := range map[string]string{"203.0.113.9": "203.0.113.9", "127.0.0.1": tetherPeerIP, "192.168.1.2": tetherPeerIP, "::1": tetherPeerIP, "junk": tetherPeerIP, "2001:db8::1": "2001:db8::1", "100.64.1.1": tetherPeerIP} {
		if got := visitorAddr("tls", from); got != want {
			t.Errorf("%s: %s", from, got)
		}
	}
	if visitorAddr("api", "203.0.113.9") != tetherPeerIP {
		t.Error("a device's id isn't an address")
	}
}

// A NAS container: one environment variable, no browser. Folders mounted later are
// shared after a restart.
func TestAccountJoinOnStart(t *testing.T) {
	srv := brokertest.NewTest(t)
	pc := newDevice(t, srv, "PC", "windows", true)
	pc.signIn(srv, "gil@example.test")
	pc.ready()
	var inv struct{ Code string }
	pc.do("POST", "/api/app/invites", map[string]int{"hours": 1}, 200, &inv)
	t.Setenv("BURROW_JOIN", inv.Code)
	t.Setenv("BURROW_NAME", "Attic")
	dir := t.TempDir()
	cfg := Config{Addr: "127.0.0.1:0", StateDir: filepath.Join(dir, "state"), DataDir: filepath.Join(dir, "data"), DropDir: filepath.Join(dir, "drop"), ScanInterval: time.Hour}
	for _, d := range []string{cfg.StateDir, filepath.Join(cfg.DataDir, "Media"), filepath.Join(cfg.DataDir, "Backups")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	start := func() (*App, func()) {
		st, err := openStore(filepath.Join(cfg.StateDir, "burrow.db"))
		if err != nil {
			t.Fatal(err)
		}
		a, err := newApp(cfg, st)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		if err := a.joinOnStart(ctx); err != nil {
			t.Fatal(err)
		}
		return a, func() { cancel(); a.acct.stop(); st.db.Close() }
	}
	a, stop := start()
	pc.until("the NAS and its two folders", func(s appState) bool {
		for _, d := range s.Devices {
			if d.Name == "Attic" && d.Kind == "nas" && d.Folders == 2 {
				return true
			}
		}
		return false
	})
	if !a.setupDone() {
		t.Fatal("first-launch setup is still open")
	}
	stop()
	if err := os.MkdirAll(filepath.Join(cfg.DataDir, "Films"), 0o755); err != nil {
		t.Fatal(err)
	}
	a, stop = start() // the code is still set, and used up
	defer stop()
	if n := len(a.idx.enabledRoots()); n != 3 {
		t.Fatalf("%d folders shared after the restart, want 3", n)
	}
	if _, _, ok := a.acct.ready(); !ok {
		t.Fatal("no longer on the account")
	}
}

// One key, several devices: read-only on the others, only in the chosen folders.
func TestAccountAIKeyAcrossDevices(t *testing.T) {
	srv := brokertest.NewTest(t)
	pc := newDevice(t, srv, "PC", "windows", true)
	pc.write("Notes/todo.txt", "buy milk")
	pc.signIn(srv, "hal@example.test")
	pc.ready()
	pc.do("POST", "/api/app/folders", map[string]string{"path": filepath.Join(pc.dir, "Notes")}, 200, nil)
	nas := newDevice(t, srv, "Attic", "linux", true)
	nas.write("Docs/house/deed.txt", "the deed")
	nas.write("Docs/empty.txt", "")
	nas.write("Secret/todo-secret.txt", "hidden")
	nas.approveOn(srv, pc, "hal@example.test")
	for _, f := range []string{"Docs", "Secret"} {
		nas.do("POST", "/api/app/folders", map[string]string{"path": filepath.Join(nas.dir, f)}, 200, nil)
	}
	nasID := nas.id()
	pc.until("the NAS", func(s appState) bool { return len(s.Devices) == 2 && linkTo(pc, nasID) != "offline" })

	var tools []struct{ Name, Group string }
	pc.do("GET", "/api/tokens/tools", nil, 200, &tools)
	on := map[string]string{}
	for _, x := range tools {
		if x.Group == "read" || x.Group == "edit" {
			on[x.Name] = "on"
		}
	}
	scope := func(folders ...string) map[string]any {
		return map[string]any{"tools": on, "folders": []string{"Notes"}, "devices": map[string][]string{nasID: folders}}
	}
	pc.do("POST", "/api/tokens", map[string]any{"name": "x", "scope": scope()}, 400, nil) // no "everything" on another device
	pc.do("POST", "/api/tokens", map[string]any{"name": "x", "scope": scope("")}, 400, nil)
	var key struct {
		Token   string
		Expires int64
	}
	pc.do("POST", "/api/tokens", map[string]any{"name": "Claude", "scope": scope("Docs"), "expires_hours": 24}, 200, &key)
	if key.Expires <= now() {
		t.Fatal("the key doesn't end")
	}
	call := func(tool string, args map[string]any) (string, bool) {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": tool, "arguments": args}})
		r, _ := http.NewRequest("POST", pc.base+"/mcp", bytes.NewReader(b))
		r.Header.Set("Authorization", "Bearer "+key.Token)
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return resp.Status, false
		}
		var out struct {
			Result struct {
				IsError bool
				Content []struct{ Text string }
			}
		}
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return out.Result.Content[0].Text, !out.Result.IsError
	}
	wants := func(tool string, args map[string]any, has string) {
		t.Helper()
		if s, ok := call(tool, args); !ok || !strings.Contains(s, has) {
			t.Fatalf("%s %v: %v %s", tool, args, ok, s)
		}
	}
	refused := func(tool string, args map[string]any) {
		t.Helper()
		if s, ok := call(tool, args); ok {
			t.Fatalf("%s %v was allowed: %s", tool, args, s)
		}
	}
	wants("list_devices", nil, "Attic")
	wants("read_text_file", map[string]any{"path": "Notes/todo.txt"}, "buy milk")
	wants("read_text_file", map[string]any{"device": "attic", "path": "Docs/house/deed.txt"}, "the deed")
	wants("read_text_file", map[string]any{"device": "Attic", "path": "Docs/empty.txt"}, `"size": 0`)
	wants("list_directory", map[string]any{"device": "Attic"}, "Docs")
	wants("file_info", map[string]any{"device": "Attic", "path": "Docs/house"}, "house")
	if s, _ := call("list_directory", map[string]any{"device": "Attic"}); strings.Contains(s, "Secret") {
		t.Fatal("the key sees a folder it wasn't given")
	}
	for _, p := range []string{"Secret/todo-secret.txt", "Docs/../Secret/todo-secret.txt", "/Secret/todo-secret.txt", "docs/house/deed.txt", "Docsx", ""} {
		refused("read_text_file", map[string]any{"device": "Attic", "path": p})
	}
	refused("search_files", map[string]any{"device": "Attic", "query": "todo", "folder": "Secret"})
	refused("read_text_file", map[string]any{"device": "Nobody", "path": "Docs/house/deed.txt"})
	deadline := time.Now().Add(10 * time.Second)
	for {
		s, _ := call("search_files", map[string]any{"device": "all", "query": "txt"})
		if strings.Contains(s, "secret") {
			t.Fatal("search shows a folder the key wasn't given: ", s)
		}
		if strings.Contains(s, "deed.txt") && strings.Contains(s, "todo.txt") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("search: ", s)
		}
		time.Sleep(100 * time.Millisecond)
	}
	// changing files stays on the device the key was made on
	refused("write_text_file", map[string]any{"device": "Attic", "path": "Docs/new.txt", "text": "x"})
	if _, err := os.Stat(filepath.Join(nas.dir, "Docs", "new.txt")); err == nil {
		t.Fatal("an AI wrote on another device")
	}
	var log []struct {
		Tool, Device, Path string
		OK                 bool
	}
	var keys []struct{ ID int64 }
	pc.do("GET", "/api/tokens", nil, 200, &keys)
	pc.do("GET", fmt.Sprintf("/api/tokens/%d/activity?limit=500", keys[0].ID), nil, 200, &log)
	seen := false
	for _, e := range log {
		seen = seen || (e.Tool == "read_text_file" && e.Device == "attic" && e.Path == "Docs/house/deed.txt" && e.OK)
	}
	if !seen {
		t.Fatalf("activity: %+v", log)
	}
	// a key for the other device alone sees nothing here
	first := key.Token
	only := scope("Docs")
	only["folders"], only["none_here"] = []string{}, true
	pc.do("POST", "/api/tokens", map[string]any{"name": "Only the NAS", "scope": only}, 200, &key)
	wants("read_text_file", map[string]any{"device": "Attic", "path": "Docs/house/deed.txt"}, "the deed")
	refused("read_text_file", map[string]any{"path": "Notes/todo.txt"})
	refused("list_directory", map[string]any{"path": "Notes"})
	for _, tool := range []string{"search_files", "list_directory", "recent_changes"} {
		if s, _ := call(tool, map[string]any{"query": "todo", "path": ""}); strings.Contains(s, "Notes") {
			t.Fatalf("%s shows this device's files: %s", tool, s)
		}
	}
	key.Token = first
	// it ends by itself, and at once when turned off
	_, _ = pc.n.a.st.exec(`UPDATE tokens SET expires=?`, now()-1)
	refused("list_devices", nil)
}

// Each edition shows its own icon, also to people who open a link.
func TestAppAndServerIcons(t *testing.T) {
	icon := func(app bool) string {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/favicon.svg", nil)
		r.SetPathValue("file", "favicon.svg")
		(&App{cfg: Config{App: app}}).handleAsset(w, r)
		return w.Body.String()
	}
	want, _ := webFS.ReadFile("web/app/icon.svg")
	if icon(true) != string(want) || icon(false) == string(want) || !strings.Contains(icon(false), "<svg") {
		t.Fatal("wrong icon")
	}
}

// A link asked for through the Connect server, on one without a domain for links, still
// has an address of the device itself and not the placeholder the server puts in.
func TestLinkAddressThroughConnect(t *testing.T) {
	d := newDevice(t, brokertest.NewTest(t), "PC", "windows", true)
	r := httptest.NewRequest("POST", "/api/shares", nil)
	r.Host = "burrow"
	if u := d.n.a.linkURL(r, "abc"); u != "https://"+d.n.a.cfg.Addr+"/s/abc" {
		t.Fatalf("link: %s", u)
	}
}

// A phone keeps no line open that others could come in on, and has nothing for them. It is
// on or off, and nobody is told that it can be reached.
func TestAPhoneIsOnAndOffersNothing(t *testing.T) {
	srv := brokertest.NewTest(t)
	pc := newDevice(t, srv, "PC", "windows", true)
	pc.signIn(srv, "ida@example.test")
	pc.ready()
	ph := newDevice(t, srv, "Fold", "android", true)
	ph.approveOn(srv, pc, "ida@example.test")
	pc.until("the phone, on", func(s appState) bool {
		for _, d := range s.Devices {
			if d.ID == ph.id() && d.Online {
				return linkTo(pc, d.ID) == "on"
			}
		}
		return false
	})
}
