package main

// "Use my own server": what is kept, for how long, and what each other part does then.

import (
	"bytes"
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"burrow/internal/account"
	"burrow/internal/broker/brokertest"
)

// builtFor makes this a build with its own server, with nothing set in the environment.
// Devices are made before, since newDevice sets that.
func builtFor(t *testing.T, srv string) {
	t.Helper()
	was := connectURL
	connectURL = srv
	t.Cleanup(func() { connectURL = was })
	t.Setenv("BURROW_CONNECT_URL", "")
}

type serverState struct {
	Address, Error string
	Own, Default   bool
	Providers      []string
}

func (d *device) server() serverState {
	d.t.Helper()
	var s struct{ Server serverState }
	d.do("GET", "/api/app/state", nil, 200, &s)
	return s.Server
}

func (d *device) use(address string, want int) string {
	d.t.Helper()
	code, b, _ := d.req("PUT", "/api/app/server", map[string]string{"address": address})
	if code != want {
		d.t.Fatalf("use %q: got %d want %d: %s", address, code, want, b)
	}
	return string(b)
}

func shown(srv string) string { return strings.TrimPrefix(srv, "https://") }

func (d *device) signinHost() string {
	d.t.Helper()
	var out struct{ URL string }
	d.do("POST", "/api/app/signin", map[string]string{"provider": "google"}, 200, &out)
	d.do("DELETE", "/api/app/signin", nil, 200, nil)
	return hostOf(out.URL)
}

// The same cases as serverUrl in the phone app.
func TestServerURL(t *testing.T) {
	for in, want := range map[string]string{
		"connect.example.com": "https://connect.example.com", " Connect.Example.com/ ": "https://connect.example.com",
		"a.test:443": "https://a.test", "a.test:8443": "https://a.test:8443", "https://a.test:8443/": "https://a.test:8443",
		"http://127.0.0.1:47834": "http://127.0.0.1:47834", "http://localhost:80": "http://localhost", "http://[::1]:1": "http://[::1]:1", "192.168.1.5:47833": "https://192.168.1.5:47833",
		"http://evil.test": "", "http://192.168.1.5": "", "http://127.0.0.1.evil.test": "", "ftp://x": "", "a b": "", "a.test/path": "", "me@a.test": "", "https://a.test@b.test": "",
		"a.test?x": "", "a.test#x": "", "a.test\n": "https://a.test", "a.\ntest": "", "a.test:": "", "a.test:123456": "", "a.test:0": "", "a.test:65536": "", "a.test:0443": "https://a.test", "a.test:08443": "https://a.test:8443",
		"HTTPS://A.test": "https://a.test", "HTTP://LocalHost:1": "http://localhost:1", "a.test.": "", "a..test": "", ".a.test": "", "..": "", "b\u00fccher.test": "", "a\uff0etest": "", "[FE80::1]:8443": "https://[fe80::1]:8443", "[fe80::1%25eth0]": "", "fe80::1": "",
		"me:pw@a.test": "", "https://a.test//": "https://a.test", "https://https://a.test": "", "a.test:443:443": "", "https://": "", "": "", "javascript:alert(1)": "", "a.test\\@b": "",
	} {
		if got, ok := serverURL(in); got != want || ok != (want != "") {
			t.Errorf("%q: got %q, %v", in, got, ok)
		}
	}
}

func TestOwnServerOrder(t *testing.T) {
	home, mine, other := brokertest.NewTest(t), brokertest.NewTest(t), brokertest.NewTest(t)
	d := newDevice(t, home, "PC", "windows", true)
	builtFor(t, home.URL)
	if s := d.server(); s.Address != home.URL || s.Own || !s.Default || s.Providers != nil {
		t.Fatalf("the build's server: %+v", s)
	}
	t.Setenv("BURROW_CONNECT_URL", other.URL)
	if s := d.server(); s.Address != other.URL || !s.Own {
		t.Fatalf("the environment comes before the build: %+v", s)
	}
	// it is asked by itself how people sign in there
	end := time.Now().Add(10 * time.Second)
	for !slices.Equal(d.server().Providers, []string{"dev"}) {
		if time.Now().After(end) {
			t.Fatalf("%+v", d.server())
		}
		time.Sleep(20 * time.Millisecond)
	}
	d.use(mine.URL+"/", 200)
	if s := d.server(); s.Address != mine.URL || !s.Own || !slices.Equal(s.Providers, []string{"dev"}) {
		t.Fatalf("the person comes before the environment: %+v", s)
	}
	if h := d.signinHost(); h != hostOf(mine.URL) { // canceled again
		t.Fatal("signed in at", h)
	}
	var st struct{ Account struct{ URL string } }
	if d.do("GET", "/api/app/state", nil, 200, &st); st.Account.URL != mine.URL+"/account" {
		t.Fatal("links lead to", st.Account.URL)
	}

	// it survives a restart
	again, err := newAcct(d.n.a, "windows")
	if err != nil || again.server() != mine.URL || !slices.Equal(again.s.Offers, []string{"dev"}) {
		t.Fatal("after a restart:", err, again.server(), again.s.Offers)
	}

	d.signIn(mine, "ann@example.test")
	d.ready()
	d.use(other.URL, 400) // not while on an account
	d.do("DELETE", "/api/app/server", nil, 400, nil)
	if s := d.server(); s.Address != mine.URL || !s.Own {
		t.Fatalf("on the account: %+v", s)
	}
	d.do("POST", "/api/app/signout", nil, 200, nil)
	if s := d.server(); s.Address != mine.URL {
		t.Fatalf("after signing out: %+v", s)
	}
	if again, err := newAcct(d.n.a, "windows"); err != nil || again.server() != mine.URL {
		t.Fatal("after signing out and a restart:", err, again.server())
	}

	// back to the build's own, although the environment names another
	d.do("DELETE", "/api/app/server", nil, 200, nil)
	if s := d.server(); s.Address != home.URL || s.Own {
		t.Fatalf("back: %+v", s)
	}
	t.Setenv("BURROW_CONNECT_URL", "")
	d.use(mine.URL, 200)
	d.use(home.URL, 200) // typing the build's own is the same as going back
	if s := d.server(); s.Address != home.URL || s.Own || d.n.a.acct.s.Chosen != "" {
		t.Fatalf("the build's own, typed: %+v", s)
	}
}

func TestNoServer(t *testing.T) {
	mine := brokertest.NewTest(t)
	d := newDevice(t, mine, "PC", "windows", true)
	builtFor(t, "")
	if s := d.server(); s.Address != "" || s.Own || s.Default {
		t.Fatalf("%+v", s)
	}
	if code, b, _ := d.req("POST", "/api/app/signin", nil); code != 400 || !strings.Contains(string(b), "Use my own server") {
		t.Fatal(code, string(b))
	}
	d.do("DELETE", "/api/app/server", nil, 400, nil)
	d.use(mine.URL, 200)
	d.signIn(mine, "ann@example.test")
	d.ready()
}

// A code says where its account is, whatever server was chosen on either device.
func TestJoinCodesAndOwnServer(t *testing.T) {
	home, mine := brokertest.NewTest(t), brokertest.NewTest(t)
	a, b := newDevice(t, home, "A", "windows", true), newDevice(t, home, "B", "mac", true)
	builtFor(t, home.URL)
	var inv struct{ Code string }
	a.use(mine.URL, 200)
	a.signIn(mine, "ann@example.test")
	a.ready()
	a.do("POST", "/api/app/invites", map[string]int{"hours": 1}, 200, &inv)
	if !strings.HasSuffix(inv.Code, "#"+shown(mine.URL)) {
		t.Fatal("the chosen server isn't in the code:", inv.Code)
	}
	b.do("POST", "/api/app/join", map[string]string{"code": inv.Code}, 200, nil)
	b.ready()
	if s := b.server(); s.Address != mine.URL || !s.Own {
		t.Fatalf("on the account: %+v", s)
	}
	b.do("POST", "/api/app/signout", nil, 200, nil)
	if s := b.server(); s.Address != home.URL {
		t.Fatalf("a code changed the choice: %+v", s)
	}

	c := newDevice(t, home, "C", "windows", true)
	t.Setenv("BURROW_CONNECT_URL", "")
	c.signIn(home, "ann@example.test")
	c.ready()
	c.do("POST", "/api/app/invites", map[string]int{"hours": 1}, 200, &inv)
	if strings.Contains(inv.Code, "#") {
		t.Fatal(inv.Code)
	}
	b.use(mine.URL, 200)
	b.do("POST", "/api/app/join", map[string]string{"code": inv.Code}, 200, nil) // means the build's own
	b.ready()
	b.do("POST", "/api/app/signout", nil, 200, nil)
	if s := b.server(); s.Address != mine.URL {
		t.Fatalf("a code changed the choice: %+v", s)
	}
	for _, bad := range []string{"#http://evil.test", "#evil.test/path", "#a@b"} {
		b.do("POST", "/api/app/join", map[string]string{"code": inv.Code + bad}, 400, nil)
	}
}

// A device taken off its account goes back to the choice, not to the account's server.
func TestRemovedDeviceUsesTheChoice(t *testing.T) {
	home, mine := brokertest.NewTest(t), brokertest.NewTest(t)
	a, b := newDevice(t, mine, "A", "windows", true), newDevice(t, mine, "B", "mac", true)
	builtFor(t, home.URL)
	a.use(mine.URL, 200)
	a.signIn(mine, "ann@example.test")
	a.ready()
	var inv struct{ Code string }
	a.do("POST", "/api/app/invites", map[string]int{"hours": 1}, 200, &inv)
	b.do("POST", "/api/app/join", map[string]string{"code": inv.Code}, 200, nil)
	b.ready()
	a.do("DELETE", "/api/app/devices/"+b.id(), nil, 200, nil)
	b.until("it is removed", func(s appState) bool { return s.Phase == phaseRemoved })
	if s := b.server(); s.Address != home.URL {
		t.Fatalf("%+v", s)
	}
	b.use(mine.URL, 200)
	if s := b.state(); s.Phase != phaseRemoved || b.server().Address != mine.URL {
		t.Fatalf("%+v", s)
	}
}

// The key of a list left while offline is only ever used on that list's server.
func TestLeftKeysStayWithTheirServer(t *testing.T) {
	mine, other := brokertest.NewTest(t), brokertest.NewTest(t)
	d := newDevice(t, mine, "PC", "windows", true)
	builtFor(t, "")
	var busy atomic.Bool
	d.through(func(r *http.Request) (*http.Response, error) {
		if busy.Load() && r.Method == "POST" && r.URL.Path == "/v1/roster" {
			return answer(503, map[string]string{"error": "Busy."})
		}
		return http.DefaultTransport.RoundTrip(r)
	})
	d.use(mine.URL, 200)
	d.signIn(mine, "ann@example.test")
	d.ready()
	busy.Store(true)
	d.do("POST", "/api/app/signout", nil, 200, nil)
	d.use(other.URL, 200)
	c := d.n.a.acct
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.s.Left) != 1 || c.s.Left[0].Server != mine.URL || c.serverLocked() != other.URL {
		t.Fatalf("%+v, now on %s", c.s.Left, c.serverLocked())
	}
}

func TestServerIsAskedFirst(t *testing.T) {
	mine := brokertest.NewTest(t)
	d := newDevice(t, mine, "PC", "windows", true)
	builtFor(t, "")
	var asked atomic.Int32
	serve := func(h http.HandlerFunc) *httptest.Server {
		s := httptest.NewServer(h)
		t.Cleanup(s.Close)
		return s
	}
	good := `{"name":"X","version":"1","providers":["google","myspace"],"self_hosted":true}`
	sends := func(code int, body string) string {
		return serve(func(w http.ResponseWriter, r *http.Request) {
			if asked.Add(1); r.URL.Path != "/v1/config" || r.Header.Get("Authorization") != "" {
				t.Errorf("asked for %s with %q", r.URL.Path, r.Header.Get("Authorization"))
			}
			w.WriteHeader(code)
			_, _ = io.WriteString(w, body)
		}).URL
	}
	target := serve(func(w http.ResponseWriter, r *http.Request) {
		t.Error("a redirect was followed")
		_, _ = io.WriteString(w, good)
	})
	off := httptest.NewServer(nil)
	off.Close()
	const cant, else_ = "No server found at ", ", something else answers there"
	for _, x := range []struct{ name, url, want string }{
		{"off", off.URL, cant},
		{"a proxy whose server is off", sends(502, "bad gateway"), cant},
		{"a web page", sends(200, "<!doctype html><title>NAS</title>"), else_},
		{"not found", sends(404, good), else_},
		{"other JSON", sends(200, `{"name":"X","version":"1"}`), else_},
		{"no end", sends(200, good+strings.Repeat(" ", 70<<10)), else_},
		{"a redirect", serve(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL+"/v1/config", 302) }).URL, else_},
		{"not the web", talks(t, "SSH-2.0-OpenSSH_9.6\r\n"), else_},
		{"not the web, asked with https", strings.Replace(talks(t, "SSH-2.0-OpenSSH_9.6\r\n"), "http://", "", 1), else_},
		{"hangs up", talks(t, ""), cant},
		{"http on an https port", strings.Replace(sends(200, good), "http://", "", 1), else_},
		{"a certificate nobody vouches for", shown(mine.TLSURL), "The certificate of "},
	} {
		if msg := d.use(x.url, 400); !strings.Contains(msg, x.want) {
			t.Errorf("%s: %s", x.name, msg)
		}
	}
	n := asked.Load()
	for _, bad := range []string{"", "a.test/x", "http://a.test", "ftp://a.test"} {
		d.use(bad, 400)
	}
	if s := d.server(); s.Address != "" || asked.Load() != n {
		t.Fatalf("kept %+v after %d questions", s, asked.Load())
	}
	d.use(sends(200, good), 200)
	if s := d.server(); !slices.Equal(s.Providers, []string{"google"}) {
		t.Fatalf("%+v", s)
	}
	// with a certificate this computer trusts, https is implied
	d.n.a.acct.hc = &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: mine.Roots}}}
	d.use(shown(mine.TLSURL), 200)
	if s := d.server(); s.Address != shown(mine.TLSURL) || d.n.a.acct.server() != mine.TLSURL {
		t.Fatalf("%+v", s)
	}
}

func TestServerChoiceWaitsForTheSignIn(t *testing.T) {
	mine, other := brokertest.NewTest(t), brokertest.NewTest(t)
	d := newDevice(t, mine, "PC", "windows", true)
	builtFor(t, "")
	d.use(mine.URL, 200)
	d.do("POST", "/api/app/signin", nil, 200, nil)
	d.use(other.URL, 400)
	c := d.n.a.acct
	c.mu.Lock()
	f := c.signin
	c.mu.Unlock()
	if f == nil || c.server() != mine.URL {
		t.Fatal("the sign-in was disturbed")
	}
	c.failSignin(f, "It broke.", false)
	d.use(other.URL, 200) // that one is over
	if s := d.state(); s.Phase != phaseWelcome || d.server().Address != other.URL {
		t.Fatalf("%+v", s)
	}
	// given up while the server was slow to answer
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := c.useServer(ctx, mine.URL); err == nil || c.server() != other.URL {
		t.Fatal("a canceled choice was kept", err)
	}
}

// Another page on this computer, or another user of it, can't point the app elsewhere.
func TestServerChoiceIsPrivate(t *testing.T) {
	mine := brokertest.NewTest(t)
	d := newDevice(t, mine, "PC", "windows", true)
	builtFor(t, "")
	for _, method := range []string{"PUT", "DELETE"} {
		for _, session := range []bool{true, false} {
			r, _ := http.NewRequest(method, d.base+"/api/app/server", bytes.NewReader([]byte(`{"address":"`+mine.URL+`"}`)))
			c := &http.Client{}
			if session {
				c.Jar = d.c.Jar // but not the header a page elsewhere can't send
			} else {
				r.Header.Set("X-Burrow", "1")
			}
			resp, err := c.Do(r)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != 401 && resp.StatusCode != 403 {
				t.Errorf("%s, session %v: %d", method, session, resp.StatusCode)
			}
		}
	}
	if s := d.server(); s.Address != "" {
		t.Fatalf("%+v", s)
	}
}

// A recovery code belongs to the account being signed in to, on the server that is on.
func TestRecoveryOnOwnServer(t *testing.T) {
	home, mine := brokertest.NewTest(t), brokertest.NewTest(t)
	a, b := newDevice(t, home, "A", "windows", true), newDevice(t, home, "B", "mac", true)
	builtFor(t, home.URL)
	a.use(mine.URL, 200)
	a.signIn(mine, "ann@example.test")
	a.ready()
	var rec struct{ Code string }
	a.do("POST", "/api/app/recovery", nil, 200, &rec)
	b.use(mine.URL, 200)
	b.signIn(mine, "ann@example.test")
	b.until("it waits for approval", func(s appState) bool { return s.Approve.Waiting == waitDevice })
	b.do("POST", "/api/app/recover", map[string]string{"code": rec.Code}, 200, nil)
	b.until("the check", func(s appState) bool { return s.Phase == phaseCheck })
	u, _ := url.Parse(b.server().Address)
	if u == nil || u.Host != hostOf(mine.URL) {
		t.Fatal(b.server())
	}
	if _, err := os.Stat(filepath.Join(b.n.a.cfg.StateDir, "account.json")); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(rec.Code, account.RecoveryPrefix) {
		t.Fatal(rec.Code)
	}
}

// talks is the address of something that isn't a web server: it says this and hangs up.
func talks(t *testing.T, say string) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_, _ = c.Read(make([]byte, 4096))
			_, _ = io.WriteString(c, say)
			_ = c.Close()
		}
	}()
	return "http://" + ln.Addr().String()
}

// Work that was under way for an account must not turn up, signed, at the server chosen after it.
func TestOldAccountStaysOffTheNewServer(t *testing.T) {
	mine, other := brokertest.NewTest(t), brokertest.NewTest(t)
	d := newDevice(t, mine, "PC", "windows", true)
	builtFor(t, "")
	d.use(mine.URL, 200)
	d.signIn(mine, "ann@example.test")
	d.ready()
	c := d.n.a.acct
	_, old, _ := c.listed()
	d.do("POST", "/api/app/signout", nil, 200, nil)
	d.use(other.URL, 200)
	d.through(func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.Header.Get("Authorization"), old.ID()) {
			t.Errorf("%s %s with the old key", r.Method, r.URL)
		}
		return http.DefaultTransport.RoundTrip(r)
	})
	if err := c.call(context.Background(), old, "GET", "/v1/me", nil, nil); err != account.ErrNotIn {
		t.Error("off any account:", err)
	}
	d.signIn(other, "ann@example.test")
	d.ready()
	if err := c.call(context.Background(), old, "GET", "/v1/me", nil, nil); err != account.ErrNotIn {
		t.Error("on the next one:", err)
	}
}

// What one server said about its account isn't shown, or used for links, on the next.
func TestNextAccountStartsClean(t *testing.T) {
	mine, other := brokertest.NewTest(t), brokertest.NewTest(t)
	d := newDevice(t, mine, "PC", "windows", true)
	builtFor(t, "")
	d.use(mine.URL, 200)
	d.signIn(mine, "ann@example.test")
	d.ready()
	d.do("POST", "/api/app/signout", nil, 200, nil)
	c := d.n.a.acct
	c.mu.Lock()
	c.me2.Host = "abc.links.test"
	c.joins = []joinReq{{ID: "old"}}
	c.mu.Unlock()
	d.use(other.URL, 200)
	d.through(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/v1/me" || r.URL.Path == "/v1/joins" {
			return answer(503, map[string]string{"error": "Busy."})
		}
		return http.DefaultTransport.RoundTrip(r)
	})
	d.signIn(other, "ann@example.test")
	if s := d.ready(); c.shareHost() != "" || len(s.Joins) != 0 {
		t.Fatalf("host %q, joins %+v", c.shareHost(), s.Joins)
	}
}

// A server that moved keeps its accounts. A key left at its old address, where nothing
// answers any more, doesn't hold up signing in at the new one.
func TestKeyLeftElsewhereHoldsNothingUp(t *testing.T) {
	mine := brokertest.NewTest(t)
	a, b := newDevice(t, mine, "A", "windows", true), newDevice(t, mine, "B", "mac", true)
	a.signIn(mine, "ann@example.test")
	a.ready()
	r, _, _ := a.n.a.acct.listed()
	gone := httptest.NewServer(nil)
	gone.Close()
	c := b.n.a.acct
	c.mu.Lock()
	c.s.Left = []*left{{Server: gone.URL, Account: r.Account, Seed: account.NewIdentity().Seed()}}
	c.mu.Unlock()
	b.signIn(mine, "ann@example.test")
	b.until("it waits for approval", func(s appState) bool { return s.Approve.Waiting == waitDevice })
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.s.Left) != 1 {
		t.Fatal("the key was given up")
	}
}

// A code for a third server ends a sign-in elsewhere, and the choice stays as it was.
func TestJoinCodeForAThirdServer(t *testing.T) {
	home, mine, third := brokertest.NewTest(t), brokertest.NewTest(t), brokertest.NewTest(t)
	a, b, x := newDevice(t, third, "A", "windows", true), newDevice(t, home, "B", "mac", true), newDevice(t, mine, "X", "windows", true)
	builtFor(t, home.URL)
	a.use(third.URL, 200)
	a.signIn(third, "ann@example.test")
	a.ready()
	x.use(mine.URL, 200)
	x.signIn(mine, "ann@example.test")
	x.ready()
	b.use(mine.URL, 200)
	b.signIn(mine, "ann@example.test")
	b.until("it waits for approval", func(s appState) bool { return s.Approve.Waiting == waitDevice })
	b.use(third.URL, 400)
	b.do("DELETE", "/api/app/server", nil, 400, nil)
	var inv struct{ Code string }
	a.do("POST", "/api/app/invites", map[string]int{"hours": 1}, 200, &inv)
	b.do("POST", "/api/app/join", map[string]string{"code": inv.Code}, 200, nil)
	b.ready()
	if s := b.server(); s.Address != third.URL || !s.Own {
		t.Fatalf("on the account: %+v", s)
	}
	if again, err := newAcct(b.n.a, "mac"); err != nil || again.server() != third.URL {
		t.Fatal("after a restart:", err, again.server())
	}
	b.do("POST", "/api/app/signout", nil, 200, nil)
	if s := b.server(); s.Address != mine.URL {
		t.Fatalf("after it: %+v", s)
	}
}
