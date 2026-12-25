package main

// A Burrow that is its own Connect server, as it runs in the container: the LAN port and
// the public port with TLS, browsers that sign in with a password, and whole devices that
// come in through the public port only.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"burrow/internal/account"
	"burrow/internal/broker/brokertest"

	"golang.org/x/crypto/bcrypt"
)

const (
	netURL   = "https://nas.test"   // the Connect server
	shareURL = "https://share.test" // the public address, any other name on the public port
	homeURL  = "https://home.test"  // the LAN port
	goodPass = "correct horse battery"
)

type hostEnv struct {
	t    *testing.T
	cfg  Config
	a    *App
	now  atomic.Pointer[http.Transport] // to all three names; a new one at each start
	tr   http.RoundTripper              // the same for whoever stays through a restart
	stop func()
	home string // where the LAN port really is

	cf     *cloudflare                    // in front of the public port, see throughCloudflare
	direct atomic.Pointer[http.Transport] // past it
}

func newHostEnv(t *testing.T, folders ...string) *hostEnv {
	t.Helper()
	t.Setenv("BURROW_SERVE_CONNECT", netURL)
	dir := t.TempDir()
	h := &hostEnv{t: t, cfg: Config{Addr: "home", PublicAddr: "public", StateDir: filepath.Join(dir, "state"), DataDir: filepath.Join(dir, "data"), DropDir: filepath.Join(dir, "drop"), ScanInterval: time.Hour, TrustedProxies: []string{"127.0.0.1"}}}
	h.tr = roundTrip(func(r *http.Request) (*http.Response, error) { return h.now.Load().RoundTrip(r) })
	for _, d := range []string{h.cfg.StateDir, h.cfg.DropDir, h.cfg.DataDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range folders {
		h.write(f+"/in "+f+".txt", "from "+f)
	}
	h.start()
	h.a.st.set("setup_done", "1")
	h.a.st.set("public_url", shareURL)
	h.a.saveRoots(folders)
	h.a.idx.fullScan()
	t.Cleanup(func() { h.stop() })
	return h
}

func (h *hostEnv) write(rel, body string) {
	p := filepath.Join(h.cfg.DataDir, rel)
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		h.t.Fatal(err)
	}
}

// start is main() without the signals.
func (h *hostEnv) start() {
	h.t.Helper()
	st, err := openStore(filepath.Join(h.cfg.StateDir, "burrow.db"))
	if err != nil {
		h.t.Fatal(err)
	}
	a, err := newApp(h.cfg, st)
	if err != nil {
		h.t.Fatal(err)
	}
	if a.certs, err = newCertSource(h.cfg); err != nil {
		h.t.Fatal(err)
	}
	a.tlsCfg = tlsConfig(a.certs, false)
	ctx, cancel := context.WithCancel(context.Background())
	if err := a.serveOrJoin(ctx); err != nil {
		h.t.Fatal(err)
	}
	h.a = a
	serve := func(hd http.Handler) (string, *http.Server) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			h.t.Fatal(err)
		}
		hs := &http.Server{Handler: hd, ErrorLog: quietLog}
		go func() { _ = serveTLSOnly(hs, ln, a.tlsCfg) }()
		return ln.Addr().String(), hs
	}
	home, hs1 := serve(a.routes())
	h.home = home
	public, hs2 := serve(a.host.front(a.publicRoutes()))
	way := func(public string, pins ...string) *http.Transport {
		return &http.Transport{TLSClientConfig: pinned(append(pins, a.certPins()...)), DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
			to := public
			if strings.HasPrefix(addr, "home.test:") {
				to = home
			}
			return (&net.Dialer{}).DialContext(ctx, "tcp", to)
		}}
	}
	tr := way(public)
	h.direct.Store(tr)
	if throughCloudflare.Load() {
		cf := newCloudflare(h.t, public, filepath.Join(h.cfg.StateDir, "tls", "burrow.crt"), "nas.test", "share.test")
		h.cf, tr = cf, way(cf.addr, cf.pin)
		tr.ForceAttemptHTTP2 = true
	}
	h.now.Store(tr)
	var once sync.Once
	h.stop = func() {
		once.Do(func() {
			a.host.stop()
			a.acct.stop()
			cancel()
			hs1.Close()
			hs2.Close()
			if throughCloudflare.Load() {
				h.cf.close()
			}
			tr.CloseIdleConnections()
			h.direct.Load().CloseIdleConnections()
			st.db.Close()
		})
	}
}

func (h *hostEnv) restart() {
	h.stop()
	h.start()
}

func (h *hostEnv) user(name string, admin bool, folders ...string) *User {
	h.t.Helper()
	hash, _ := bcrypt.GenerateFromPassword([]byte(goodPass), bcrypt.MinCost)
	res, err := h.a.st.exec(`INSERT INTO users(username,pw_hash,admin,created) VALUES(?,?,?,?)`, name, string(hash), admin, now())
	if err != nil {
		h.t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	var gs []Grant
	for _, f := range folders {
		gs = append(gs, Grant{Path: f, Read: true, Write: true, Share: true})
	}
	if err := h.a.saveGrants(id, gs); err != nil {
		h.t.Fatal(err)
	}
	h.a.host.follow(context.Background(), id)
	return h.a.activeUser(id)
}

func (h *hostEnv) acct(u *User) *acct {
	h.t.Helper()
	c := h.a.acctOf(u.ID)
	if !c.on() {
		h.t.Fatalf("%s has no account", u.Name)
	}
	return c
}

// browser is a person's browser, at the address ip.
type browser struct {
	h  *hostEnv
	c  *http.Client
	ip string
}

func (h *hostEnv) browser(ip string) *browser {
	jar, _ := cookiejar.New(nil)
	return &browser{h, &http.Client{Jar: jar, Transport: h.tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, ip}
}

type got struct {
	code int
	body string
	h    http.Header
}

func (g got) to() string { return g.h.Get("Location") }

func (g got) into(t *testing.T, v any) {
	t.Helper()
	if g.code != 200 || json.Unmarshal([]byte(g.body), v) != nil {
		t.Fatalf("%d: %s", g.code, g.body)
	}
}

func (b *browser) send(method, u string, body any, hdr ...string) got {
	b.h.t.Helper()
	var rd io.Reader
	form := false
	switch v := body.(type) {
	case nil:
	case []byte:
		rd = bytes.NewReader(v)
	case url.Values:
		rd, form = strings.NewReader(v.Encode()), true
	default:
		j, _ := json.Marshal(v)
		rd = bytes.NewReader(j)
	}
	r, err := http.NewRequest(method, u, rd)
	if err != nil {
		b.h.t.Fatal(err)
	}
	r.Header.Set("X-Forwarded-For", b.ip)
	if form {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else {
		r.Header.Set("X-Burrow", "1")
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		r.Header.Set(hdr[i], hdr[i+1])
	}
	resp, err := b.c.Do(r)
	if err != nil {
		b.h.t.Fatal(method, u, err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return got{resp.StatusCode, string(out), resp.Header}
}

func (b *browser) want(code int, method, u string, body any) got {
	b.h.t.Helper()
	g := b.send(method, u, body)
	if g.code != code {
		b.h.t.Fatalf("%s %s: got %d, want %d: %s", method, u, g.code, code, g.body)
	}
	return g
}

func (b *browser) try(base, name, pass, code string) got {
	b.h.t.Helper()
	return b.send("POST", base+"/api/login", map[string]string{"user": name, "password": pass, "code": code})
}

func (b *browser) login(base, name string) *browser {
	b.h.t.Helper()
	if g := b.try(base, name, goodPass, ""); g.code != 200 {
		b.h.t.Fatalf("%s can't sign in: %d %s", name, g.code, g.body)
	}
	return b
}

// old makes the browser's session one from a while ago.
func (b *browser) old() {
	_, _ = b.h.a.st.exec(`UPDATE sessions SET created=?`, now()-3600)
}

var csrfField = regexp.MustCompile(`name="csrf" value="([^"]+)"`)

// allow goes from the address an app opened to the page that sends the browser back to
// it, for a browser that is signed in.
func (b *browser) allow(u string) string {
	b.h.t.Helper()
	g := b.want(303, "GET", u, nil)
	if !strings.HasPrefix(g.to(), "/consent?id=") {
		b.h.t.Fatal("sent to", g.to())
	}
	page := b.want(200, "GET", netURL+g.to(), nil)
	m := csrfField.FindStringSubmatch(page.body)
	if m == nil {
		b.h.t.Fatal("no form:", page.body)
	}
	return b.want(303, "POST", netURL+g.to(), url.Values{"csrf": {html.UnescapeString(m[1])}}).to()
}

// pc is a whole device whose app knows this server's address. lan: it is at home, and so
// reaches the others there.
func (h *hostEnv) pc(name string, lan bool) *device {
	h.t.Helper()
	d := newDevice(h.t, &brokertest.Server{URL: netURL}, name, "windows", lan)
	d.write("Docs/plan.txt", "the plan of "+name)
	d.do("POST", "/api/app/folders", map[string]string{"path": filepath.Join(d.dir, "Docs")}, 200, nil)
	c := d.n.a.acct
	c.mu.Lock()
	s, f := &swap{}, rt(h.tr.RoundTrip) // see goBy
	s.f.Store(&f)
	c.tr, c.hc.Transport = s, s
	c.mu.Unlock()
	return d
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// withoutAdd is the address an app opens that can't be let in right away.
func withoutAdd(u string) string {
	at, q, _ := strings.Cut(u, "?")
	v, _ := url.ParseQuery(q)
	v.Del("add")
	return at + "?" + v.Encode()
}

func (d *device) startSignin() string {
	d.t.Helper()
	var out struct{ URL string }
	d.do("POST", "/api/app/signin", nil, 200, &out)
	return out.URL
}

type webState struct {
	appState
	Folders *[]any
}

func (b *browser) devices(base string) webState {
	b.h.t.Helper()
	var s webState
	b.want(200, "GET", base+"/api/app/state", nil).into(b.h.t, &s)
	return s
}

func (b *browser) until(base, what string, ok func(webState) bool) webState {
	b.h.t.Helper()
	var s webState
	if err := soon(func() error {
		if s = b.devices(base); !ok(s) {
			return errors.New(what)
		}
		return nil
	}); err != nil {
		b.h.t.Fatalf("still waiting for: %v\n%+v", err, s)
	}
	return s
}

// addBySignin signs d in and lets it in with digits, all in the browser b, as an app does that
// can't be let in right away.
func (b *browser) addBySignin(base string, d *device) string {
	b.h.t.Helper()
	d.follow(b.allow(withoutAdd(d.startSignin())))
	j := b.until(base, "a request to join", func(s webState) bool { return len(s.Joins) == 1 }).Joins[0]
	b.want(200, "POST", base+"/api/app/joins/"+j.ID+"/open", map[string]any{})
	digits := d.until("the digits", func(s appState) bool { return s.Approve.Code != "" }).Approve.Code
	b.want(200, "POST", base+"/api/app/joins/"+j.ID+"/approve", map[string]string{"code": digits})
	d.until("the question", func(s appState) bool { return s.Approve.Ask == "confirm" })
	d.do("POST", "/api/app/approval", map[string]string{"answer": "yes"}, 200, nil)
	return d.ready().Device.ID
}

// Signing in and one button on the page: nobody has to approve the device again.
func TestAddThisDevice(t *testing.T) {
	h := newHostEnv(t)
	h.user("ann", true)
	b := h.browser("203.0.113.5").login(netURL, "ann")
	pc := h.pc("Study PC", false)
	pc.follow(b.allow(pc.startSignin()))
	pc.ready()
	if s := b.until(netURL, "the PC in the list", func(s webState) bool { return len(s.Devices) == 2 }); len(s.Joins) != 0 {
		t.Errorf("asked again: %+v", s.Joins)
	}

	// a browser that was signed in some day signs in again first, and goes on from there
	_, _ = h.a.st.exec(`UPDATE sessions SET created=created-3600, expires=expires-3600`)
	other := h.pc("Laptop", false)
	u := other.startSignin()
	g := b.want(303, "GET", u, nil)
	if !strings.HasPrefix(g.to(), "/?next=") || !strings.Contains(g.to(), "again%3D1") {
		t.Fatal("an old session is enough: ", g.to())
	}
	b.login(netURL, "ann")
	other.follow(b.allow(u))
	id := other.ready().Device.ID

	// taken off again, it can't come back with the same key
	b.want(200, "DELETE", netURL+"/api/app/devices/"+id, nil)
	other.until("removed", func(s appState) bool { return s.Phase == phaseRemoved })
}

// A wrong address is said in the app; the browser stays closed.
func TestNoServerNoBrowser(t *testing.T) {
	h := newHostEnv(t)
	pc := h.pc("PC", false)
	c := pc.n.a.acct
	none := rt(func(*http.Request) (*http.Response, error) { return nil, errors.New("no such host") })
	c.tr.(*swap).f.Store(&none)
	var out struct{ Error, URL string }
	pc.do("POST", "/api/app/signin", map[string]string{"provider": "google"}, 400, &out)
	if out.URL != "" || !strings.HasPrefix(out.Error, "No server found at net.test.") && !strings.HasPrefix(out.Error, "No server found at "+strings.TrimPrefix(netURL, "https://")) {
		t.Error(out)
	}
	if s := pc.state(); s.Phase != phaseWelcome {
		t.Error("it waits for a browser: ", s.Phase)
	}
}

// The server's word that a device is on the list counts only for a server someone chose, and
// only when a NAS on that list signed for it.
func TestNotAdmitted(t *testing.T) {
	nas, me, pc := account.NewIdentity(), account.NewIdentity(), account.NewIdentity()
	list := func(kind string) *account.Roster {
		r, _, err := account.Start("acct", nas, kind)
		if err == nil {
			r, _, err = r.Add(nas, me.Public, "windows", true)
		}
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	f := &signinFlow{me: me, srv: "https://nas.test", rd: redeemed{Added: true}}
	if !f.admitted(list("nas")) {
		t.Error("refused what its NAS added")
	}
	if f.admitted(list("windows")) {
		t.Error("added by something that isn't a NAS")
	}
	for what, g := range map[string]*signinFlow{
		"the app's own server": {me: me, srv: buildServer(), rd: redeemed{Added: true}},
		"nothing said":         {me: me, srv: "https://nas.test"},
		"another device":       {me: pc, srv: "https://nas.test", rd: redeemed{Added: true}},
	} {
		if g.admitted(list("nas")) {
			t.Error("taken: ", what)
		}
	}
}

func (b *browser) addByCode(base string, d *device) string {
	b.h.t.Helper()
	var inv struct{ Code string }
	b.want(200, "POST", base+"/api/app/invites", map[string]any{"hours": 1}).into(b.h.t, &inv)
	d.do("POST", "/api/app/join", map[string]string{"code": inv.Code}, 200, nil)
	return d.ready().Device.ID
}

func lsNames(t *testing.T, g got) string {
	t.Helper()
	var ls struct{ Entries []Entry }
	g.into(t, &ls)
	var out []string
	for _, e := range ls.Entries {
		out = append(out, e.Name)
	}
	slices.Sort(out)
	return strings.Join(out, ",")
}

// ---- the public port ----

func TestFrontRoutes(t *testing.T) {
	h := newHostEnv(t, "Music")
	h.user("ben", true)
	b := h.browser("203.0.113.9").login(netURL, "ben")
	home := h.browser("192.168.5.7").login(homeURL, "ben")
	var s Share
	home.want(200, "POST", homeURL+"/api/shares", map[string]any{"path": "Music/in Music.txt"}).into(t, &s)
	if s.URL != shareURL+"/s/"+s.ID {
		t.Fatal("a new link:", s.URL)
	}

	// the Connect server's name
	var conf struct {
		Name      string
		Providers []string
		SelfHost  bool `json:"self_hosted"`
	}
	b.want(200, "GET", netURL+"/v1/config", nil).into(t, &conf)
	if conf.Name != "Netspline" || !slices.Equal(conf.Providers, []string{"password"}) || !conf.SelfHost {
		t.Fatalf("%+v", conf)
	}
	for u, to := range map[string]string{"/signin": "/", "/account": "/?view=settings", "/s/" + s.ID: s.URL, "/s/" + s.ID + "/dl?p=x%2Fy": s.URL + "/dl?p=x%2Fy"} {
		if g := b.send("GET", netURL+u, nil); g.to() != to || g.code != 303 && g.code != 307 {
			t.Errorf("%s: %d to %q, want %q", u, g.code, g.to(), to)
		}
	}
	if g := b.send("POST", netURL+"/s/"+s.ID+"/auth", nil); g.code != 307 {
		t.Error("a form:", g.code)
	}
	for u, has := range map[string]string{"/": `<div id="app">`, "/healthz": "ok", "/device": "code", "/assets/app.js": "hosting", "/api/ls?path=": "Music", "/api/search?q=music": "in Music.txt", "/site/site.css": "{"} {
		if g := b.send("GET", netURL+u, nil); g.code != 200 || !strings.Contains(g.body, has) {
			t.Errorf("%s: %d %.80s", u, g.code, g.body)
		}
	}
	for _, u := range []string{"/privacy", "/terms", "/setup", "/reset", "/l", "/llms.txt", "/mcp", "/nothing"} {
		if g := b.send("GET", netURL+u, nil); g.code != 404 {
			t.Errorf("%s: %d", u, g.code)
		}
	}
	// /r/ goes to the broker, whatever comes after it
	for _, u := range []string{"/r/x/api/state", "/r/../api/state", "/r/%2e%2e/api/state", "/v1/../api/state", "/r//api/ls"} {
		if g := b.send("GET", netURL+u, nil); g.code == 200 {
			t.Errorf("%s: %s", u, g.body)
		}
	}
	// spelled another way it is the same name
	req, _ := http.NewRequest("GET", netURL+"/v1/config", nil)
	req.Host = "NAS.test:443"
	if r, err := h.tr.RoundTrip(req); err != nil || r.StatusCode != 200 {
		t.Error("NAS.test:443", r, err)
	}

	// every other name is what it was without a Connect server
	was := httptest.NewServer(h.a.publicRoutes())
	defer was.Close()
	for _, u := range []string{"/", "/api/state", "/api/login", "/api/ls?path=", "/api/app/state", "/api/peer/x/api/ls", "/v1/config", "/v1/events", "/r/x/api/d", "/signin", "/signin?device=x", "/consent", "/device", "/site/site.css", "/account", "/mcp", "/healthz", "/assets/app.js", "/assets/connect.js", "/assets/share.css", "/favicon.svg", "/s/" + s.ID, "/s/nope"} {
		for _, m := range []string{"GET", "POST"} {
			g := b.send(m, shareURL+u, nil)
			req, _ := http.NewRequest(m, was.URL+u, nil)
			r, err := http.DefaultTransport.RoundTrip(req)
			if err != nil {
				t.Fatal(err)
			}
			r.Body.Close()
			if g.code != r.StatusCode || g.h.Get("Content-Type") != r.Header.Get("Content-Type") || g.to() != r.Header.Get("Location") {
				t.Errorf("%s %s under another name: %d, was %d", m, u, g.code, r.StatusCode)
			}
		}
	}
	// and the LAN port has the calls, but not the server
	if home.want(200, "GET", homeURL+"/api/app/state", nil); home.send("GET", homeURL+"/v1/config", nil).code != 404 {
		t.Error("the server answers on the LAN port")
	}

	// a token made for home doesn't work from the internet, unless the whole API is there anyway
	var tok struct{ Token string }
	home.want(200, "POST", homeURL+"/api/tokens", map[string]any{"name": "script"}).into(t, &tok)
	script := h.browser("203.0.113.10")
	with := func(base, p string) int {
		return script.send("GET", base+p, nil, "Authorization", "Bearer "+tok.Token).code
	}
	if with(homeURL, "/api/ls?path=") != 200 || with(netURL, "/api/ls?path=") != 401 || with(shareURL, "/api/ls?path=") != 404 {
		t.Error("tokens:", with(homeURL, "/api/ls?path="), with(netURL, "/api/ls?path="))
	}
	mcp := func() int {
		return script.send("POST", netURL+"/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "ping"}, "Authorization", "Bearer "+tok.Token).code
	}
	if c := mcp(); c != 404 {
		t.Error("MCP:", c)
	}
	home.want(200, "PUT", homeURL+"/api/settings", map[string]any{"public_mcp": true})
	if mcp() != 200 || with(netURL, "/api/ls?path=") != 401 {
		t.Error("with public MCP:", mcp())
	}
	home.want(200, "PUT", homeURL+"/api/settings", map[string]any{"public_ui": true, "public_mcp": false})
	if with(netURL, "/api/ls?path=") != 200 || with(shareURL, "/api/ls?path=") != 200 {
		t.Error("with the public web UI")
	}
	home.want(200, "PUT", homeURL+"/api/settings", map[string]any{"public_ui": false})

	// links live on this name when there is no other
	for _, pub := range []string{"", netURL} {
		home.want(200, "PUT", homeURL+"/api/settings", map[string]any{"public_url": pub})
		home.want(200, "POST", homeURL+"/api/shares", map[string]any{"path": "Music"}).into(t, &s)
		if s.URL != netURL+"/s/"+s.ID || b.send("GET", s.URL, nil).code != 200 {
			t.Error("links on the one name:", s.URL)
		}
	}

	// the admin network list covers this name and the sign-in on it
	far := h.browser("198.51.100.1")
	ask := h.pc("PC", false).startSignin()
	h.a.st.set("admin_cidrs", "192.168.5.0/24, 203.0.113.0/24")
	far.want(403, "GET", netURL+"/", nil)
	far.want(403, "GET", netURL+"/api/app/state", nil)
	if g := far.want(303, "GET", ask, nil); !strings.HasPrefix(g.to(), "/?next=") {
		t.Error("from another network:", g.to())
	}
	// also with a session someone took along
	u, _ := url.Parse(netURL)
	far.c.Jar.SetCookies(u, b.c.Jar.Cookies(u))
	if g := far.want(303, "GET", ask, nil); !strings.HasPrefix(g.to(), "/?next=") {
		t.Error("with a session, from another network:", g.to())
	}
	if g := b.want(303, "GET", ask, nil); !strings.HasPrefix(g.to(), "/consent?") {
		t.Error("from this one:", g.to())
	}
}

// ---- signing in ----

func TestSigninFromOutside(t *testing.T) {
	h := newHostEnv(t, "Music")
	h.user("ben", true)
	b := h.browser("203.0.113.9").login(netURL, "ben")
	for i := range 45 { // a street full of strangers
		h.browser(fmt.Sprintf("198.51.100.%d", i)).try(netURL, "Ben", "wrong password", "")
	}
	if g := h.browser("198.51.100.200").try(netURL, "ben", goodPass, ""); g.code != 429 {
		t.Fatal("strangers aren't limited:", g.code)
	}
	if g := b.try(netURL, "BEN", goodPass, ""); g.code != 200 {
		t.Fatal("his own browser is locked out:", g.code, g.body)
	}
	if g := h.browser("192.168.5.7").try(homeURL, "ben", goodPass, ""); g.code != 200 {
		t.Fatal("locked out at home:", g.code, g.body)
	}
	// that browser has limits too, and is only known as him
	h.user("anna", false)
	for range 8 {
		if g := b.try(netURL, "ben", "wrong password", ""); g.code != 401 {
			t.Fatal(g.code)
		}
	}
	if g := b.try(netURL, "ben", goodPass, ""); g.code != 429 {
		t.Fatal("no limit for a known browser:", g.code)
	}
	x := h.browser("198.51.100.1").login(netURL, "anna")
	if g := x.try(netURL, "ben", goodPass, ""); g.code != 429 {
		t.Fatal("known as someone else:", g.code)
	}

	// cookies: a neighbor under the same domain can plant one of its own names only
	cookies := func(b *browser, base string) map[string]string {
		u, _ := url.Parse(base)
		out := map[string]string{}
		for _, c := range b.c.Jar.Cookies(u) {
			out[c.Name] = c.Value
		}
		return out
	}
	home := h.browser("192.168.5.7").login(homeURL, "ben")
	sess := cookies(home, homeURL)["burrow_session"]
	if sess == "" || cookies(b, netURL)["__Host-burrow_login"] == "" || cookies(b, netURL)["burrow_session"] != "" {
		t.Fatal(cookies(home, homeURL), cookies(b, netURL))
	}
	planted := h.browser("203.0.113.50")
	if g := planted.send("GET", netURL+"/api/ls?path=", nil, "Cookie", "burrow_session="+sess); g.code != 401 {
		t.Fatal("a planted session is taken:", g.code)
	}
	if g := planted.send("GET", homeURL+"/api/ls?path=", nil, "Cookie", "burrow_session="+sess); g.code != 200 {
		t.Fatal("the session doesn't work at home any more:", g.code)
	}
	home.want(200, "POST", homeURL+"/api/logout", nil)
	home.want(401, "GET", homeURL+"/api/ls?path=", nil)
	anna := x
	anna.want(200, "POST", netURL+"/api/logout", nil)
	anna.want(401, "GET", netURL+"/api/ls?path=", nil)
	anna.login(netURL, "anna")

	// a write without the header a cross-site form can't send
	req, _ := http.NewRequest("POST", netURL+"/api/app/invites", strings.NewReader("{}"))
	if r, err := b.c.Do(req); err != nil || r.StatusCode != 403 {
		t.Fatal(r, err)
	}

	// a session from a while ago needs the password for what outlasts it
	b.old()
	type refusal struct{ Error, Code string }
	ask := func(body map[string]any) (int, refusal) {
		g := b.send("POST", netURL+"/api/app/invites", body)
		var r refusal
		_ = json.Unmarshal([]byte(g.body), &r)
		return g.code, r
	}
	if code, r := ask(map[string]any{"hours": 1}); code != 403 || r.Code != "password" {
		t.Fatal("no password asked:", code, r)
	}
	if g := b.send("POST", netURL+"/api/app/joins/x/approve", map[string]string{"code": "123456"}); g.code != 403 || !strings.Contains(g.body, `"password"`) {
		t.Fatal("approving:", g.code, g.body)
	}
	if code, r := ask(map[string]any{"hours": 1, "password": "no"}); code != 403 || r.Code != "password" || !strings.Contains(r.Error, "wrong") {
		t.Fatal(code, r)
	}
	if code, r := ask(map[string]any{"hours": 1, "password": goodPass}); code != 200 {
		t.Fatal(code, r)
	}
	if code, _ := ask(map[string]any{"hours": 1}); code != 200 {
		t.Fatal("asked again right after:", code)
	}
	b.old()
	for range 8 {
		ask(map[string]any{"password": "no"})
	}
	if code, _ := ask(map[string]any{"password": goodPass}); code != 429 {
		t.Fatal("no limit:", code)
	}
}

func TestLoginWithoutHosting(t *testing.T) {
	e := setup(t)
	for range 30 {
		e.app.limiter.take("login-user:admin", 30, time.Hour)
	}
	if b := e.do("POST", "/api/login", map[string]string{"user": "admin", "password": "longenough1"}, 429); !strings.Contains(string(b), "wait an hour") {
		t.Fatal(string(b))
	}
	u, _ := url.Parse(e.srv.URL)
	for _, c := range e.c.Jar.Cookies(u) {
		if c.Name != sessionCookie {
			t.Fatal("a new cookie:", c.Name)
		}
	}
	if b := e.do("GET", "/api/state", nil, 200); strings.Contains(string(b), "connect") {
		t.Fatal(string(b))
	}
	for _, p := range []string{"/api/app/state", "/api/peer/x/api/ls", "/api/app/events"} {
		e.do("GET", p, nil, 404)
	}
}

func TestHostedSignIn(t *testing.T) {
	h := newHostEnv(t, "Music")
	ben := h.user("ben", true)
	h.user("anna", false, "Music")
	raw := []byte("12345678901234567890")
	_, _ = h.a.st.exec(`UPDATE users SET totp_secret=?, totp_recovery=? WHERE id=?`, b32.EncodeToString(raw), `["`+sha("aaaaabbbbb")+`"]`, ben.ID)
	step := uint64(time.Now().Unix() / 30)
	d := h.pc("PC", false)
	ask := withoutAdd(d.startSignin())

	b := h.browser("203.0.113.9")
	g := b.want(303, "GET", ask, nil)
	next, err := url.Parse(g.to())
	if err != nil || next.Path != "/" || !strings.HasPrefix(next.Query().Get("next"), "/signin?") {
		t.Fatal("sent to", g.to())
	}
	if g := b.try(netURL, "ben", goodPass, ""); g.code != 401 || !strings.Contains(g.body, `"need_code":true`) {
		t.Fatal(g.code, g.body)
	}
	if g := b.try(netURL, "ben", goodPass, "000000"); g.code != 401 {
		t.Fatal("a wrong code:", g.code)
	}
	b.want(303, "GET", ask, nil) // still nobody
	code := totpCode(raw, step)
	if g := b.try(netURL, "ben", goodPass, code); g.code != 200 {
		t.Fatal(g.code, g.body)
	}
	if g := h.browser("203.0.113.8").try(netURL, "ben", goodPass, code); g.code != 401 {
		t.Fatal("the same code twice:", g.code)
	}
	if g := h.browser("203.0.113.8").try(netURL, "ben", goodPass, "aaaaa-bbbbb"); g.code != 200 {
		t.Fatal("a recovery code:", g.code)
	}
	if g := h.browser("203.0.113.8").try(netURL, "ben", goodPass, "aaaaa-bbbbb"); g.code != 401 {
		t.Fatal("a recovery code twice:", g.code)
	}

	// back at what the app asked for, now with someone signed in
	at := netURL + next.Query().Get("next")
	page := b.want(200, "GET", netURL+b.want(303, "GET", at, nil).to(), nil).body
	if !strings.Contains(page, "ben") || !strings.Contains(page, "again=1") {
		t.Fatal("the question doesn't say who:", page)
	}
	if g := b.want(303, "GET", at+"&again=1", nil); !strings.Contains(g.to(), "again%3D1") {
		t.Fatal("another person:", g.to())
	}
	d.follow(b.allow(at))
	if s := d.until("waiting", func(s appState) bool { return s.Approve.Waiting == waitDevice }); s.Account.Email != "ben" || s.Approve.At != netURL+"/?view=devices" {
		t.Fatalf("%+v %+v", s.Account, s.Approve)
	}
	// a page somewhere else isn't shown
	f := &signinFlow{srv: netURL, rd: redeemed{ApproveAt: netURL + ".evil.test/"}}
	if at := f.approvePage(); at != "" {
		t.Fatal(at)
	}
}

// ---- devices ----

func TestHostedApproval(t *testing.T) {
	h := newHostEnv(t, "Music")
	ben := h.user("ben", true)
	b := h.browser("203.0.113.9").login(netURL, "ben")
	s := b.devices(netURL)
	if len(s.Devices) != 1 || !s.Devices[0].This || !s.Devices[0].Manager || s.Devices[0].Name != "NAS" || s.Devices[0].Kind != "nas" || s.Folders != nil {
		t.Fatalf("the NAS isn't the first: %+v", s)
	}
	nas := s.Devices[0].ID
	laptop, tower := h.pc("Laptop", false), h.pc("Tower", true)
	id := b.addBySignin(netURL, laptop)
	id2 := b.addByCode(netURL, tower)
	st := b.until(netURL, "both on", func(s webState) bool {
		n := 0
		for _, d := range s.Devices {
			if d.Online && d.Folders > 0 {
				n++
			}
		}
		return n == 3
	})
	if len(st.Devices) != 3 || len(st.Joins) != 0 {
		t.Fatalf("%+v", st)
	}
	// it can't be taken off, by the page or by another manager
	if g := b.send("DELETE", netURL+"/api/app/devices/"+nas, nil); g.code != 403 || !strings.Contains(g.body, "stays on it") {
		t.Fatal(g.code, g.body)
	}
	if code, body, _ := laptop.req("DELETE", "/api/app/devices/"+nas, nil); code != 403 {
		t.Fatal(code, string(body))
	}
	// nor by a list that only another device vouches for
	r, me, _ := laptop.n.a.acct.ready()
	bad, _, err := r.Remove(me, nas)
	if err != nil {
		t.Fatal(err)
	}
	c := h.acct(ben)
	if err := c.takeIn(len(r.Entries), bad.Entries[len(r.Entries):]); err != nil || !c.on() {
		t.Fatal("the NAS took itself off:", err)
	}
	// the name everyone sees
	b.want(200, "PATCH", netURL+"/api/app/device", map[string]string{"name": "Vault"})
	b.want(400, "PATCH", netURL+"/api/app/device", map[string]string{"name": "a/b"})
	laptop.until("the new name", func(s appState) bool {
		return slices.ContainsFunc(s.Devices, func(d struct {
			ID, Name, Kind, Link  string
			This, Online, Manager bool
			Folders               int
		}) bool {
			return d.ID == nas && d.Name == "Vault"
		})
	})
	b.want(200, "DELETE", netURL+"/api/app/devices/"+id, nil)
	laptop.until("removed", func(s appState) bool { return s.Phase == phaseRemoved })
	if s := b.devices(netURL); len(s.Devices) != 2 || s.Devices[1].ID != id2 {
		t.Fatalf("%+v", s.Devices)
	}
	// paired phones and account devices each have their own list, and stay in it
	if _, err := lists(tower.n.a.acct, nas); err != nil {
		t.Fatal(err)
	}
	var row string
	if h.a.st.db.QueryRow(`SELECT id FROM devices WHERE acct=?`, id2).Scan(&row) != nil {
		t.Fatal("it isn't connected")
	}
	b.want(404, "DELETE", netURL+"/api/devices/"+row, nil)
	b.want(404, "PATCH", netURL+"/api/devices/"+row, map[string]string{"name": "x"})
}

func TestHostedFiles(t *testing.T) {
	h := newHostEnv(t, "Music")
	ben := h.user("ben", true)
	b := h.browser("203.0.113.9").login(netURL, "ben")
	for _, lan := range []bool{true, false} {
		d := h.pc(map[bool]string{true: "Tower", false: "Laptop"}[lan], lan)
		id := b.addByCode(netURL, d)
		at := netURL + "/api/peer/" + id
		if err := soon(func() error { // its note has its addresses; before that the relay is the only way, for a minute
			c := h.acct(ben)
			c.mu.Lock()
			defer c.mu.Unlock()
			if x := c.devices[id]; x == nil || len(x.P.LAN) == 0 {
				return errors.New("no note from the device")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if err := soon(func() error {
			if g := b.send("GET", at+"/api/ls?path=", nil); g.code != 200 || lsNames(t, g) != "Docs" {
				return errors.New(g.body)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if l := b.until(netURL, "a link", func(s webState) bool {
			return slices.ContainsFunc(s.Devices, func(x struct {
				ID, Name, Kind, Link  string
				This, Online, Manager bool
				Folders               int
			}) bool {
				return x.ID == id && x.Link == map[bool]string{true: linkHome, false: linkRelay}[lan]
			})
		}); len(l.Devices) == 0 {
			t.Fatal()
		}
		g := b.send("GET", at+"/api/raw?path=Docs%2Fplan.txt", nil, "Range", "bytes=4-7")
		if g.code != 206 || g.body != "plan" || !strings.HasPrefix(g.h.Get("Content-Security-Policy"), "sandbox") {
			t.Fatal(g.code, g.body, g.h)
		}
		if g := b.want(200, "GET", at+"/api/search?q=plan", nil); lsNames(t, g) != "plan.txt" {
			t.Fatal(g.body)
		}
		// up in pieces, renamed, put in the trash and back
		big := bytes.Repeat([]byte("0123456789abcdef"), 1<<16)
		var up struct{ ID string }
		b.want(200, "POST", at+"/api/uploads", map[string]any{"dir": "Docs", "name": "big.bin", "size": len(big)}).into(t, &up)
		for off := 0; off < len(big); off += len(big) / 2 {
			b.want(200, "PUT", fmt.Sprintf("%s/api/uploads/%s?offset=%d", at, up.ID, off), big[off:off+len(big)/2])
		}
		b.want(200, "POST", at+"/api/uploads/"+up.ID+"/finish", map[string]any{})
		if got, _ := os.ReadFile(filepath.Join(d.dir, "Docs", "big.bin")); !bytes.Equal(got, big) {
			t.Fatal("the upload arrived wrong:", len(got))
		}
		if g := b.want(200, "GET", at+"/api/raw?path=Docs%2Fbig.bin", nil); g.body != string(big) {
			t.Fatal("and came back wrong:", len(g.body))
		}
		// and a folder, the way the page sends one
		var l sendReply
		b.want(200, "POST", at+"/api/send/list?dir=Docs", map[string]any{"files": 1, "bytes": len(big), "last": true, "items": []sendItem{{Path: "Trip/one.bin", Size: int64(len(big)), Mtime: 1.6e12}}}).into(t, &l)
		b.want(200, "PUT", fmt.Sprintf("%s/api/send/piece?dir=Docs&f=%s&b=0&at=0&sum=%s", at, l.Items[0].ID, sumOf(big)), big)
		if got, _ := os.ReadFile(filepath.Join(d.dir, "Docs", "Trip", "one.bin")); !bytes.Equal(got, big) {
			t.Fatal("the folder arrived wrong:", len(got))
		}
		b.want(200, "POST", at+"/api/fs/mkdir", map[string]string{"path": "Docs/New"})
		b.want(200, "POST", at+"/api/fs/move", map[string]any{"from": "Docs/big.bin", "to": "Docs/New/small.bin"})
		b.want(200, "POST", at+"/api/fs/delete", map[string]any{"paths": []string{"Docs/plan.txt"}})
		if _, err := os.Stat(filepath.Join(d.dir, "Docs", "plan.txt")); err == nil {
			t.Fatal("not deleted")
		}
		var bin []struct{ ID any }
		if b.want(200, "GET", at+"/api/trash", nil).into(t, &bin); len(bin) != 1 {
			t.Fatal(bin)
		}
		b.want(200, "POST", fmt.Sprintf("%s/api/trash/%v/restore", at, bin[0].ID), map[string]any{})
		if got, _ := os.ReadFile(filepath.Join(d.dir, "Docs", "plan.txt")); !strings.HasPrefix(string(got), "the plan") {
			t.Fatal("not restored")
		}
		// only files and links to them
		for _, p := range []string{"/api/remotes", "/api/device/me", "/api/device/link-token", "/api/settings", "/api/favorites", "/api/uploads/../settings", "/api/uploads/..%2fsettings", "/api/fs/other", "/api/ls/x", "/api//settings", "/api/sync/list"} {
			for _, m := range []string{"GET", "POST"} {
				if g := b.send(m, at+p, nil); g.code != 404 && g.code/100 != 3 {
					t.Errorf("%s %s on the PC: %d", m, p, g.code)
				}
			}
		}
		// and the PC sees the NAS
		nas := b.devices(netURL).Devices[0].ID
		var ls struct{ Entries []Entry }
		d.do("GET", "/api/peer/"+nas+"/api/ls?path=Music", nil, 200, &ls)
		if len(ls.Entries) == 0 || ls.Entries[0].Name != "in Music.txt" {
			t.Fatal(ls)
		}
		if code, body, _ := d.req("GET", "/api/peer/"+nas+"/api/raw?path=Music%2Fin%20Music.txt", nil); code != 200 || string(body) != "from Music" {
			t.Fatal(code, string(body))
		}
		for _, id := range []string{nas, "this"} { // the app asks this server the same way as the others
			if g := b.want(200, "GET", netURL+"/api/peer/"+id+"/api/ls?path=Music", nil); lsNames(t, g) != "in Music.txt" {
				t.Fatal(g.body)
			}
			b.want(404, "GET", netURL+"/api/peer/"+id+"/api/device/me", nil)
			b.want(404, "GET", netURL+"/api/peer/"+id+"/api/settings", nil)
		}
		if !lan { // off: it says so
			d.n.a.acct.stop()
			if err := soon(func() error {
				if g := b.send("GET", at+"/api/ls?path=", nil); g.code != 503 {
					return fmt.Errorf("%d %s", g.code, g.body)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestHostedUsersApart(t *testing.T) {
	h := newHostEnv(t, "Music", "Private")
	h.user("ben", true)
	h.user("anna", false, "Music")
	b, a := h.browser("203.0.113.9").login(netURL, "ben"), h.browser("203.0.113.8").login(netURL, "anna")
	bens, annas := h.pc("Ben's PC", false), h.pc("Anna's PC", false)
	bid, aid := b.addByCode(netURL, bens), a.addByCode(netURL, annas)
	bnas, anas := b.devices(netURL).Devices[0].ID, a.devices(netURL).Devices[0].ID
	if bnas == anas {
		t.Fatal("one key for both accounts")
	}
	if s := a.devices(netURL); len(s.Devices) != 2 || s.Devices[1].ID != aid || s.Devices[0].Folders != 1 {
		t.Fatalf("Anna sees %+v", s.Devices)
	}
	for _, base := range []string{netURL, homeURL} {
		if base == homeURL {
			a.login(homeURL, "anna")
		}
		for _, id := range []string{bid, bnas} {
			a.want(404, "GET", base+"/api/peer/"+id+"/api/ls?path=", nil)
			if g := a.send("DELETE", base+"/api/app/devices/"+id, nil); g.code/100 != 4 {
				t.Fatal("Anna removes Ben's device:", g.code)
			}
		}
	}
	var ls struct{ Entries []Entry }
	annas.do("GET", "/api/peer/"+anas+"/api/ls?path=", nil, 200, &ls)
	if len(ls.Entries) != 1 || ls.Entries[0].Name != "Music" {
		t.Fatal("Anna's PC sees", ls.Entries)
	}
	if code, _, _ := annas.req("GET", "/api/peer/"+anas+"/api/ls?path=Private", nil); code == 200 {
		t.Fatal("Anna's PC opens Ben's folder")
	}
	if code, _, _ := annas.req("GET", "/api/peer/"+bnas+"/api/ls?path=", nil); code != 404 {
		t.Fatal(code)
	}
	a.want(403, "PATCH", netURL+"/api/app/device", map[string]string{"name": "Mine"})

	// a request to join shows to one person only, and nobody else can answer it
	third := h.pc("Another PC", false)
	third.follow(b.allow(withoutAdd(third.startSignin())))
	j := b.until(netURL, "a request", func(s webState) bool { return len(s.Joins) == 1 }).Joins[0].ID
	if s := a.devices(netURL); len(s.Joins) != 0 {
		t.Fatal("Anna sees Ben's request")
	}
	for _, x := range [][2]string{{"POST", "/open"}, {"POST", "/approve"}, {"DELETE", ""}} {
		if g := a.send(x[0], netURL+"/api/app/joins/"+j+x[1], map[string]string{"code": "123456"}); g.code/100 != 4 && x[0] != "DELETE" {
			t.Fatal("Anna answers Ben's request:", x, g.code)
		}
	}
	if s := b.devices(netURL); len(s.Joins) != 1 {
		t.Fatal("Anna turned Ben's request down")
	}
	// a token of hers doesn't reach his
	a.want(400, "POST", netURL+"/api/tokens", map[string]any{"scope": map[string]any{"tools": map[string]string{"list_directory": "on"}, "devices": map[string][]string{bid: {"Docs"}}}})

	a.want(200, "DELETE", netURL+"/api/app/devices/"+aid, nil)
	bens.do("GET", "/api/peer/"+bnas+"/api/ls?path=", nil, 200, &ls)
	b.want(200, "GET", netURL+"/api/peer/"+bid+"/api/ls?path=", nil)
}

// ---- users come and go ----

func TestHostedUserLifecycle(t *testing.T) {
	h := newHostEnv(t, "Music", "Private")
	h.user("ben", true)
	b := h.browser("203.0.113.9").login(netURL, "ben")
	var anna User
	b.want(200, "POST", netURL+"/api/users", map[string]any{"username": "anna", "password": goodPass, "grants": []Grant{{Path: "Music", Read: true}}}).into(t, &anna)
	path := fmt.Sprintf("%s/api/users/%d", netURL, anna.ID)
	a := h.browser("203.0.113.8").login(netURL, "anna")
	d := h.pc("Anna's PC", false)
	a.addByCode(netURL, d)
	nas := a.devices(netURL).Devices[0].ID
	see := func(want string) error {
		return soon(func() error {
			got, err := lists(d.n.a.acct, nas)
			if err == nil && got != want {
				err = errors.New(got)
			}
			return err
		})
	}
	if err := see("Music"); err != nil {
		t.Fatal(err)
	}

	// what she may open changes at once
	b.want(200, "PATCH", path, map[string]any{"grants": []Grant{{Path: "Music", Read: true}, {Path: "Private", Read: true}}})
	if err := see("Music,Private"); err != nil {
		t.Fatal(err)
	}

	// off: nothing she has open goes on
	events, err := http.NewRequest("GET", netURL+"/api/app/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	stream, err := a.c.Do(events)
	if err != nil || stream.StatusCode != 200 {
		t.Fatal(stream, err)
	}
	ended := make(chan struct{})
	go func() { _, _ = io.Copy(io.Discard, stream.Body); close(ended) }()
	b.want(200, "PATCH", path, map[string]any{"disabled": true})
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("her event stream is still open")
	}
	if got, err := lists(d.n.a.acct, nas); err == nil {
		t.Fatal("her PC still sees", got)
	}
	a.want(401, "GET", netURL+"/api/app/state", nil)
	if h.a.acctOf(anna.ID) != nil {
		t.Fatal("her account is still on")
	}
	b.want(200, "PATCH", path, map[string]any{"disabled": false})
	if err := see("Music,Private"); err != nil {
		t.Fatal("back on:", err)
	}

	// her own new password leaves the devices alone, and says so
	a.login(netURL, "anna")
	if g := a.want(200, "POST", netURL+"/api/password", map[string]string{"current": goodPass, "new": goodPass + "!"}); !strings.Contains(g.body, "stay signed in") {
		t.Fatal(g.body)
	}
	if len(a.devices(netURL).Devices) != 2 {
		t.Fatal("the PC is gone")
	}

	// an admin's reset is how one gets rid of a thief
	gone := func(what string, reset func()) {
		t.Helper()
		var inv struct{ Code string }
		a.want(200, "POST", netURL+"/api/app/invites", map[string]any{"hours": 1}).into(t, &inv)
		waits := h.pc("A thief's PC", false)
		waits.follow(a.allow(withoutAdd(waits.startSignin())))
		waits.until("waiting", func(s appState) bool { return s.Approve.Waiting == waitDevice })
		reset()
		d.until(what+": removed", func(s appState) bool { return s.Phase == phaseRemoved })
		if got, err := lists(d.n.a.acct, nas); err == nil {
			t.Fatal(what, "it still sees", got)
		}
		waits.until(what+": sent away", func(s appState) bool { return s.Phase != phaseApprove })
		if code, body, _ := h.pc("Another PC", false).req("POST", "/api/app/join", map[string]string{"code": inv.Code}); code == 200 {
			t.Fatal(what, "the old join code still works:", string(body))
		}
		a.want(401, "GET", netURL+"/api/ls?path=", nil)
		a.login(netURL, "anna")
		if s := a.devices(netURL); len(s.Devices) != 1 || !s.Devices[0].This || len(s.Joins) != 0 {
			t.Fatalf("%s: %+v", what, s)
		}
	}
	gone("a reset by an admin", func() { b.want(200, "PATCH", path, map[string]any{"password": goodPass}) })
	d.do("POST", "/api/app/signout", nil, 200, nil)
	a.addByCode(netURL, d)
	gone("a reset by the command", func() { // main() does this beside the running server
		if !h.a.markExpel(anna.ID) {
			t.Fatal("no mark")
		}
		h.a.dropSessions(anna.ID)
	})

	// also when the NAS was alone on the account, with nothing to take off it
	var inv struct{ Code string }
	a.want(200, "POST", netURL+"/api/app/invites", map[string]any{"hours": 1}).into(t, &inv)
	b.want(200, "PATCH", path, map[string]any{"password": goodPass})
	if code, body, _ := h.pc("Another PC", false).req("POST", "/api/app/join", map[string]string{"code": inv.Code}); code == 200 {
		t.Fatal("the old join code still works:", string(body))
	}
	a.login(netURL, "anna")

	// deleted: the account goes, and the same name begins with an empty one
	d.do("POST", "/api/app/signout", nil, 200, nil)
	a.addByCode(netURL, d)
	dir := h.a.host.userDir(personID(&anna))
	b.want(200, "DELETE", path, nil)
	if _, err := os.Stat(dir); err == nil {
		t.Fatal("her keys are still there")
	}
	if _, _, ok := d.n.a.acct.ready(); ok {
		if got, err := lists(d.n.a.acct, nas); err == nil {
			t.Fatal("her PC still sees", got)
		}
	}
	b.want(200, "POST", netURL+"/api/users", map[string]any{"username": "anna", "password": goodPass})
	if s := h.browser("203.0.113.7").login(netURL, "anna").devices(netURL); len(s.Devices) != 1 {
		t.Fatalf("the new anna has %+v", s.Devices)
	}
}

func TestPersonNotReused(t *testing.T) {
	h := newHostEnv(t, "Music")
	h.user("ben", true)
	db, older := filepath.Join(h.cfg.StateDir, "burrow.db"), filepath.Join(t.TempDir(), "older.db")
	if _, err := h.a.st.db.Exec(`VACUUM INTO ?`, older); err != nil {
		t.Fatal(err)
	}
	anna := h.user("anna", false)
	a := h.browser("203.0.113.8").login(netURL, "anna")
	a.addByCode(netURL, h.pc("Anna's PC", false))
	h.stop()
	for _, f := range []string{"-wal", "-shm"} {
		_ = os.Remove(db + f)
	}
	if err := os.Rename(older, db); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1100 * time.Millisecond) // nobody puts a backup back in the same second
	h.start()
	eve := h.user("eve", false)
	if eve.ID != anna.ID {
		t.Fatal("this test needs the number to come back:", eve.ID, anna.ID)
	}
	if s := h.browser("203.0.113.7").login(netURL, "eve").devices(netURL); len(s.Devices) != 1 {
		t.Fatalf("eve has anna's devices: %+v", s.Devices)
	}
	if _, err := os.Stat(h.a.host.userDir(personID(anna))); err == nil {
		t.Fatal("the account of someone who isn't there any more was kept")
	}
}

func TestHostedRestart(t *testing.T) {
	h := newHostEnv(t, "Music")
	ben := h.user("ben", true)
	b := h.browser("203.0.113.9").login(netURL, "ben")
	d := h.pc("PC", false)
	id := b.addByCode(netURL, d)
	was := h.acct(ben).myID()
	works := func(nas string) error {
		return soon(func() error {
			if got, err := lists(d.n.a.acct, nas); err != nil || got != "Music" {
				return fmt.Errorf("%q %v", got, err)
			}
			if g := b.send("GET", netURL+"/api/peer/"+id+"/api/ls?path=", nil); g.code != 200 {
				return errors.New(g.body)
			}
			return nil
		})
	}
	h.restart()
	if h.acct(ben).myID() != was {
		t.Fatal("another key after a restart")
	}
	if err := works(was); err != nil {
		t.Fatal(err)
	}

	// stopped between making the key and saving the list
	dir := h.a.host.userDir(personID(ben))
	h.stop()
	if err := os.WriteFile(filepath.Join(dir, "account.json"), []byte(`{"name":"NAS"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	h.start()
	if h.acct(ben).myID() != was || len(b.devices(netURL).Devices) != 2 {
		t.Fatal("it didn't go on with the key it had")
	}

	// the server's database is gone: everyone begins again
	h.stop()
	for _, f := range []string{"", "-wal", "-shm"} {
		_ = os.Remove(filepath.Join(h.cfg.StateDir, "connect", "connect.db"+f))
	}
	h.start()
	if h.acct(ben).myID() == was || len(b.devices(netURL).Devices) != 1 {
		t.Fatal("not a new list")
	}
	d.do("POST", "/api/app/signout", nil, 200, nil)
	id = b.addByCode(netURL, d)
	if err := works(h.acct(ben).myID()); err != nil {
		t.Fatal(err)
	}

	// both databases in a backup
	to := filepath.Join(t.TempDir(), "x.db")
	if f, err := backupConnect(h.cfg.StateDir, to); err != nil || f != strings.TrimSuffix(to, ".db")+".connect.db" {
		t.Fatal(f, err)
	}
}

// The line in the container's settings changes from one of the two names to the other.
// Devices notice nothing, new ones sign in at either, and each name still serves what it should.
func TestServerMoves(t *testing.T) { testServerMoves(t) }

func testServerMoves(t *testing.T) {
	h := newHostEnv(t, "Music")
	ben := h.user("ben", true)
	b := h.browser("203.0.113.9").login(netURL, "ben")
	d := h.pc("PC", false)
	id := b.addBySignin(netURL, d)
	nas := h.acct(ben).myID()
	var s Share
	b.want(200, "POST", netURL+"/api/shares", map[string]any{"path": "Music/in Music.txt"}).into(t, &s)

	works := func(at string) *browser {
		t.Helper()
		if h.acct(ben).myID() != nas {
			t.Fatal("another key")
		}
		web := h.browser("203.0.113.9").login(at, "ben")
		if err := soon(func() error {
			if got, err := lists(d.n.a.acct, nas); err != nil || got != "Music" {
				return fmt.Errorf("the PC sees %q %v", got, err)
			}
			if g := web.send("GET", at+"/api/peer/"+id+"/api/raw?path=Docs%2Fplan.txt", nil); g.body != "the plan of PC" {
				return errors.New(g.body)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if g := h.browser("198.51.100.7").want(200, "GET", s.URL+"/raw", nil); g.body != "from Music" {
			t.Fatal(g.body)
		}
		return web
	}
	works(netURL)

	// from a version that kept no names, straight to the other one
	h.a.st.exec(`DELETE FROM settings WHERE k='connect_names'`)
	h.stop()
	t.Setenv("BURROW_SERVE_CONNECT", shareURL)
	h.start()
	web := works(shareURL)
	x := h.browser("198.51.100.8")
	for _, u := range []string{"/", "/api/state", "/mcp", "/consent?id=x", "/api/app/state", "/account", "/v1/../api/state"} {
		if g := x.send("GET", netURL+u, nil); g.code == 200 && !strings.HasPrefix(u, "/v1/") || strings.Contains(g.body, "signed_in") {
			t.Errorf("the old name serves %s: %d %.80s", u, g.code, g.body)
		}
	}
	if g := x.send("POST", netURL+"/api/login", map[string]string{"user": "ben", "password": goodPass}); g.code != 404 {
		t.Error("the old name takes passwords:", g.code)
	}
	if g := x.send("GET", netURL+"/signin?device=a&state=b", nil); g.to() != shareURL+"/signin?device=a&state=b" {
		t.Error("to", g.code, g.to())
	}
	// an app that still has the old address signs in: the browser ends up at the new one
	old := h.pc("Laptop", false)
	g := x.want(307, "GET", old.startSignin(), nil)
	step := web.want(303, "GET", g.to(), nil)
	page := web.want(200, "GET", shareURL+step.to(), nil)
	m := csrfField.FindStringSubmatch(page.body)
	old.follow(web.want(303, "POST", shareURL+step.to(), url.Values{"csrf": {html.UnescapeString(m[1])}}).to())
	web.want(200, "DELETE", shareURL+"/api/app/devices/"+old.ready().Device.ID, nil)
	for _, p := range []string{"google", "apple", "password"} { // chosen in the app already
		if g := x.send("GET", netURL+"/signin/"+p+"?device=a&state=b", nil); g.to() != shareURL+"/signin/"+p+"?device=a&state=b" {
			t.Error(p, "leads to", g.code, g.to())
		}
	}

	// a name it never had is no way in
	req, _ := http.NewRequest("GET", shareURL+"/v1/config", nil)
	req.Host = "third.test"
	if !throughCloudflare.Load() {
		if r, err := h.tr.RoundTrip(req); err != nil || r.StatusCode != 404 {
			t.Error("third.test", r, err)
		}
	}

	h.stop()
	t.Setenv("BURROW_SERVE_CONNECT", netURL)
	h.start()
	works(netURL)
	if g := h.browser("198.51.100.7").want(404, "GET", shareURL+"/", nil); strings.Contains(g.body, "app") {
		t.Error(g.body)
	}
}

func TestHostedSetup(t *testing.T) {
	h := newHostEnv(t)
	h.a.st.set("setup_done", "")
	b := h.browser("203.0.113.9")
	b.want(403, "POST", netURL+"/api/setup", map[string]any{"user": "ben", "password": goodPass, "key": "guess"})
	var st struct {
		SetupDone bool `json:"setup_done"`
		Connect   map[string]any
	}
	b.want(200, "GET", netURL+"/api/state", nil).into(t, &st)
	if st.SetupDone || st.Connect["name"] != "Netspline" || st.Connect["downloads"] != nil {
		t.Fatalf("%+v", st)
	}
	b.want(200, "POST", netURL+"/api/setup", map[string]any{"user": "ben", "password": goodPass, "key": h.a.currentSetupKey()})
	if s := b.devices(netURL); len(s.Devices) != 1 || !s.Devices[0].This {
		t.Fatalf("%+v", s)
	}
}

func TestHostingFailsSoft(t *testing.T) {
	h := newHostEnv(t, "Music")
	h.user("ben", true)
	home := h.browser("192.168.5.7").login(homeURL, "ben")
	var s Share
	home.want(200, "POST", homeURL+"/api/shares", map[string]any{"path": "Music/in Music.txt"}).into(t, &s)
	db := filepath.Join(h.cfg.StateDir, "connect", "connect.db")
	check := func(what, says string) {
		t.Helper()
		h.start()
		defer h.stop()
		var st struct{ Connect map[string]any }
		home.want(200, "GET", homeURL+"/api/state", nil).into(t, &st)
		if msg, _ := st.Connect["error"].(string); !strings.Contains(msg, says) || st.Connect["name"] != nil {
			t.Errorf("%s: Settings says %v", what, st.Connect)
		}
		h.browser("192.168.5.8").want(200, "GET", homeURL+"/api/state", nil).into(t, &st)
		home.want(200, "GET", homeURL+"/api/ls?path=Music", nil)
		home.want(404, "GET", homeURL+"/api/app/state", nil)
		if g := home.send("GET", s.URL+"/raw", nil); g.code != 200 || g.body != "from Music" {
			t.Errorf("%s: the link gives %d", what, g.code)
		}
		if what == "bad address" {
			return
		}
		for _, p := range []string{"/", "/v1/config", "/api/state", "/s/" + s.ID} {
			if g := home.send("GET", netURL+p, nil); g.code != 503 || !strings.Contains(g.body, "Connect didn't start") {
				t.Errorf("%s: %s gives %d %s", what, p, g.code, g.body)
			}
		}
		// where there is one name for everything, links keep working on it
		h.a.st.set("public_url", netURL)
		if g := home.send("GET", netURL+"/s/"+s.ID+"/raw", nil); g.code != 200 {
			t.Errorf("%s: a link on the only name gives %d", what, g.code)
		}
		home.want(503, "GET", netURL+"/", nil)
		home.want(503, "GET", netURL+"/v1/config", nil)
		h.a.st.set("public_url", shareURL)
	}
	h.stop()
	// A request that was still running closes the database a moment later, and would write
	// over the damage done to it below.
	for i := 0; ; i++ {
		if _, err := os.Stat(db + "-wal"); err != nil {
			break
		}
		if i == 500 {
			t.Fatal("the database is still open")
		}
		time.Sleep(10 * time.Millisecond)
	}

	t.Setenv("BURROW_SERVE_CONNECT", "ftp://what is this")
	check("bad address", "must look like")
	t.Setenv("BURROW_SERVE_CONNECT", "http://nas.test")
	check("no TLS", "must look like")
	t.Setenv("BURROW_SERVE_CONNECT", netURL)
	h.cfg.PublicAddr = ""
	check("no public port", "public port")
	h.cfg.PublicAddr = "public"
	good, _ := os.ReadFile(db)
	if err := os.WriteFile(db, []byte(strings.Repeat("not a database ", 1000)), 0o600); err != nil {
		t.Fatal(err)
	}
	check("a damaged database", "")
	_ = os.WriteFile(db, good, 0o600)
	t.Setenv("BURROW_JOIN", "BJ-nonsense")
	check("told to join", "BURROW_JOIN")
	t.Setenv("BURROW_JOIN", "")
	other := account.NewIdentity()
	r, _, err := account.Start("abc", other, "nas")
	if err != nil {
		t.Fatal(err)
	}
	saved, _ := json.Marshal(acctSaved{Server: "https://else.test", Account: "abc", Entries: r.Entries})
	_ = os.WriteFile(filepath.Join(h.cfg.StateDir, "account.json"), saved, 0o600)
	_ = os.WriteFile(filepath.Join(h.cfg.StateDir, "device.key"), other.Seed(), 0o600)
	check("joined elsewhere", "else.test")

	// what is left of an account it signed out of doesn't count
	_ = os.Remove(filepath.Join(h.cfg.StateDir, "device.key"))
	h.start()
	home.want(200, "GET", homeURL+"/api/app/state", nil)
}

func TestOldPairedPhone(t *testing.T) {
	h := newHostEnv(t, "Music")
	ben := h.user("ben", true)
	home := h.browser("192.168.5.7").login(homeURL, "ben")
	var pair struct{ Link string }
	home.want(200, "POST", homeURL+"/api/devices/pair", map[string]any{}).into(t, &pair)
	phone, code, err := pairWith(t, &http.Client{Transport: h.tr}, homeURL, pair.Link, "Fold")
	if err != nil || code != 200 {
		t.Fatal(code, err)
	}
	fields := func() string {
		var out []string
		for k := range phone.info {
			out = append(out, k)
		}
		slices.Sort(out)
		return strings.Join(out, " ")
	}
	check := func(what string, bases ...string) {
		t.Helper()
		for _, base := range bases {
			phone.base, phone.c = base, &http.Client{Transport: h.tr}
			if c := phone.hello(); c != 200 {
				t.Fatalf("%s, %s: %d", what, base, c)
			}
			if got := fields(); got != "admin device_id device_name lan pins public tether ttl user version" {
				t.Errorf("%s: it is told %s", what, got)
			}
			if r := phone.do("GET", "/api/raw?path=Music%2Fin%20Music.txt", nil, nil); r.status != 200 || string(r.body) != "from Music" {
				t.Errorf("%s, %s: %+v", what, base, r)
			}
		}
	}
	check("hosting", homeURL, shareURL, netURL)
	if s := home.devices(homeURL); len(s.Devices) != 1 {
		t.Error("the phone is on the account's list")
	}
	home.want(200, "PATCH", homeURL+"/api/devices/"+fmt.Sprint(phone.info["device_id"]), map[string]string{"name": "My phone"})
	h.stop()
	t.Setenv("BURROW_SERVE_CONNECT", "")
	h.start()
	check("without the line", homeURL, shareURL)
	h.stop()
	t.Setenv("BURROW_SERVE_CONNECT", netURL)
	h.start()
	check("with it again", homeURL, shareURL, netURL)
	h.a.revokeDevices(ben.ID)
	if c := phone.hello(); c != 401 {
		t.Fatal("removed:", c)
	}
}

// ---- tokens in older versions ----

func TestNoneHereOldReader(t *testing.T) {
	h := newHostEnv(t, "Music")
	ben := h.user("ben", true)
	b := h.browser("203.0.113.9").login(netURL, "ben")
	id := b.addByCode(netURL, h.pc("PC", false))
	var tok struct {
		Token string
		Scope TokenScope
	}
	b.want(200, "POST", netURL+"/api/tokens", map[string]any{"scope": map[string]any{"tools": map[string]string{"list_directory": "on"}, "api": true, "none_here": true, "devices": map[string][]string{id: {"Docs"}}}}).into(t, &tok)
	if len(tok.Scope.Folders) != 0 || !tok.Scope.NoneHere {
		t.Fatalf("%+v", tok.Scope)
	}
	var stored string
	_ = h.a.st.db.QueryRow(`SELECT scope FROM tokens`).Scan(&stored)
	var old struct { // what a released version knows of a scope
		Tools   map[string]string
		Folders []string
		API     bool
	}
	if err := json.Unmarshal([]byte(stored), &old); err != nil || len(old.Folders) != 1 {
		t.Fatal(stored, err)
	}
	u := h.a.narrow(h.a.activeUser(ben.ID), TokenScope{Tools: old.Tools, Folders: old.Folders, API: old.API})
	if u.canReach("Music", permRead) || u.can("Music/in Music.txt", permRead) || u.canReach("", permRead) {
		t.Fatal("an older version lets it read the library")
	}
	if err := h.a.validName(noFolder); err == nil {
		t.Fatal("a folder could have that name")
	}
	var list []tokenView
	b.want(200, "GET", netURL+"/api/tokens", nil).into(t, &list)
	if len(list) != 1 || len(list[0].Scope.Folders) != 0 || !list[0].Scope.NoneHere {
		t.Fatalf("%+v", list)
	}
}
