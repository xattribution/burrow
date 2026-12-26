//go:build tailscale

package main

// The server in a Tailscale network, against Tailscale's own test control server: no
// account, no internet. go test -tags tailscale,ts_omit_debug,ts_omit_peerapiserver -run Tailnet .

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"burrow/internal/broker/brokertest"

	"tailscale.com/derp/derpserver"
	"tailscale.com/net/netns"
	"tailscale.com/net/stun/stuntest"
	"tailscale.com/tailcfg"
	"tailscale.com/tsnet"
	"tailscale.com/tstest/integration/testcontrol"
	"tailscale.com/types/key"
	"tailscale.com/types/logger"
	"tailscale.com/types/nettype"
)

const tailName = "netspline.tail1234.ts.net"

// tailWorld is a Tailscale network with nobody in it yet.
type tailWorld struct {
	t    *testing.T
	c    *testcontrol.Server
	http *httptest.Server
	down bool // guarded by mu
	mu   sync.Mutex
	ca   *x509.CertPool
}

func newTailWorld(t *testing.T) *tailWorld {
	t.Helper()
	netns.SetEnabled(false) // loopback only
	d := derpserver.New(key.NewNode(), logger.Discard)
	relay := httptest.NewUnstartedServer(derpserver.Handler(d))
	relay.Config.ErrorLog = quietLog
	relay.Config.TLSNextProto = map[string]func(*http.Server, *tls.Conn, http.Handler){}
	relay.StartTLS()
	stun, stopStun := stuntest.ServeWithPacketListener(t, nettype.Std{})
	w := &tailWorld{t: t}
	w.c = &testcontrol.Server{
		RequireAuth: true, AllNodesSameUser: true, MagicDNSDomain: "tail1234.ts.net", Logf: logger.Discard, DNSConfig: &tailcfg.DNSConfig{Proxied: true},
		DERPMap: &tailcfg.DERPMap{Regions: map[tailcfg.DERPRegionID]*tailcfg.DERPRegion{1: {RegionID: 1, RegionCode: "test", Nodes: []*tailcfg.DERPNode{{
			Name: "t1", RegionID: 1, HostName: "127.0.0.1", IPv4: "127.0.0.1", IPv6: "none", STUNPort: stun.Port, STUNTestIP: "127.0.0.1",
			DERPPort: relay.Listener.Addr().(*net.TCPAddr).Port, InsecureForTests: true}}}}},
	}
	w.http = httptest.NewUnstartedServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		w.mu.Lock()
		down := w.down
		w.mu.Unlock()
		if down {
			panic(http.ErrAbortHandler)
		}
		w.c.ServeHTTP(rw, r)
	}))
	w.c.HTTPTestServer = w.http
	w.http.Config.ErrorLog = quietLog
	w.http.Start()
	t.Setenv("TS_CONTROL_URL", w.http.URL)
	t.Setenv("TS_PANIC_IF_HIT_MAIN_CONTROL", "1")
	for _, k := range []string{"HTTPS_PROXY", "HTTP_PROXY", "https_proxy", "http_proxy", "ALL_PROXY", "all_proxy"} {
		t.Setenv(k, "")
	}
	crt, ca := brokertest.Cert(t, tailName, "other.tail1234.ts.net")
	w.ca = ca
	tailCertFor = func(name string) (*tls.Certificate, error) { return &crt, nil }
	t.Cleanup(func() {
		tailCertFor = nil
		w.http.CloseClientConnections()
		w.http.Close()
		relay.CloseClientConnections()
		relay.Close()
		d.Close()
		stopStun()
	})
	return w
}

func (w *tailWorld) cut(on bool) {
	w.mu.Lock()
	w.down = on
	w.mu.Unlock()
	if on {
		w.http.CloseClientConnections()
	}
}

// node is what the control server knows of the machine called name, the last one of them.
func (w *tailWorld) node(name string) (last *tailcfg.Node) {
	for _, n := range w.c.AllNodes() {
		if n.Hostinfo.Hostname() == name && (last == nil || n.ID > last.ID) {
			last = n
		}
	}
	return last
}

// forget is an admin deleting the machine: control knows nothing of it any more, and hangs
// up on it.
func (w *tailWorld) forget(n *tailcfg.Node) {
	v := reflect.ValueOf(w.c).Elem()
	mu := (*sync.Mutex)(unsafe.Pointer(v.FieldByName("mu").UnsafeAddr()))
	nodes := *(*map[key.NodePublic]*tailcfg.Node)(unsafe.Pointer(v.FieldByName("nodes").UnsafeAddr()))
	let := *(*map[key.NodePublic]struct{})(unsafe.Pointer(v.FieldByName("nodeKeyAuthed").UnsafeAddr()))
	updates := v.FieldByName("updates")
	updates = reflect.NewAt(updates.Type(), unsafe.Pointer(updates.UnsafeAddr())).Elem()
	mu.Lock()
	defer mu.Unlock()
	for k, o := range nodes {
		if o.ID == n.ID {
			delete(nodes, k)
			delete(let, k)
			if line := updates.MapIndex(reflect.ValueOf(n.ID)); line.IsValid() {
				line.Close()
				updates.SetMapIndex(reflect.ValueOf(n.ID), reflect.Value{})
			}
		}
	}
}

// expire: while a machine is signed in again, control has it under both keys.
func (w *tailWorld) expire(n *tailcfg.Node, at time.Time) {
	for _, o := range w.c.AllNodes() {
		if o.ID == n.ID {
			o.KeyExpiry = at
			w.c.UpdateNode(o)
		}
	}
	w.c.SetExpireAllNodes(false) // changes nothing, and tells the machine itself
}

// visitor is another machine of the network.
func (w *tailWorld) visitor(name string) *tsnet.Server {
	w.t.Helper()
	s := &tsnet.Server{Dir: w.t.TempDir(), Hostname: name, UserLogf: func(string, ...any) {}}
	if err := s.Start(); err != nil {
		w.t.Fatal(err)
	}
	w.t.Cleanup(func() { s.Close() })
	lc, _ := s.LocalClient()
	if err := soon(func() error {
		st, err := lc.StatusWithoutPeers(context.Background())
		if err == nil && st.AuthURL != "" {
			w.c.CompleteAuth(st.AuthURL)
		}
		if err == nil && st.BackendState != "Running" {
			err = fmt.Errorf("%s is %s", name, st.BackendState)
		}
		return err
	}); err != nil {
		w.t.Fatal(err)
	}
	return s
}

// over sends a browser's requests for the Tailscale name through s, and checks the
// certificate like a browser. pins: for the port with this server's own.
func (w *tailWorld) over(h *hostEnv, s *tsnet.Server, b *browser) *browser {
	tail := &http.Transport{DialContext: s.Dial, TLSClientConfig: &tls.Config{RootCAs: w.ca}, ForceAttemptHTTP2: true}
	own := &http.Transport{DialContext: s.Dial, TLSClientConfig: pinned(h.a.certPins())}
	w.t.Cleanup(tail.CloseIdleConnections)
	w.t.Cleanup(own.CloseIdleConnections)
	b.c.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		switch {
		case strings.HasSuffix(r.URL.Hostname(), ".ts.net"):
			return tail.RoundTrip(r)
		case strings.HasPrefix(r.URL.Host, "100."):
			return own.RoundTrip(r)
		}
		return h.tr.RoundTrip(r)
	})
	return b
}

func (b *browser) tail(do string) (v tailView) {
	b.h.t.Helper()
	b.want(200, "POST", homeURL+"/api/app/tailscale", map[string]string{"do": do}).into(b.h.t, &v)
	return v
}

func (b *browser) tailUntil(state string) (v tailView) {
	b.h.t.Helper()
	if err := soon(func() error {
		v = tailView{}
		b.want(200, "GET", homeURL+"/api/app/tailscale", nil).into(b.h.t, &v)
		if v.State != state {
			return fmt.Errorf("it is %+v, not %s", v, state)
		}
		return nil
	}); err != nil {
		b.h.t.Fatal(err)
	}
	return v
}

// joined is a server that an admin has connected.
func (w *tailWorld) joined(h *hostEnv) *browser {
	w.t.Helper()
	b := h.browser("192.168.5.7").login(homeURL, "ann")
	v := b.tail("connect")
	if v.State != "signin" || !strings.HasPrefix(v.Page, w.http.URL+"/auth/") {
		w.t.Fatalf("Connect gave %+v", v)
	}
	if !w.c.CompleteAuth(v.Page) {
		w.t.Fatal("that isn't the page to sign in at: ", v.Page)
	}
	b.tailUntil("on")
	return b
}

func TestTailnet(t *testing.T) {
	w := newTailWorld(t)
	h := newHostEnv(t, "Music")
	h.user("ann", true)
	h.user("ben", false, "Music")

	// left off: no folder, no address, nothing under its name
	b := h.browser("192.168.5.7").login(homeURL, "ann")
	if v := b.tailUntil("off"); v.Joined || v.Note != "" {
		t.Fatalf("%+v", v)
	}
	if _, err := os.Stat(h.a.tail.dir()); !os.IsNotExist(err) || len(w.c.AllNodes()) > 0 {
		t.Fatal("it did something before it was asked", err)
	}
	ben := h.browser("192.168.5.8").login(homeURL, "ben")
	ben.want(403, "GET", homeURL+"/api/app/tailscale", nil)
	ben.want(403, "POST", homeURL+"/api/app/tailscale", map[string]string{"do": "connect"})
	b.old() // it says first what will happen
	if g := b.want(403, "POST", homeURL+"/api/app/tailscale", map[string]string{"do": "connect"}); !strings.Contains(g.body, `"code":"ok"`) {
		t.Fatal(g.body)
	}

	b = w.joined(h)
	v := b.tailUntil("on")
	if v.Address != "https://"+tailName || !v.Joined || v.Here || v.Note != "" {
		t.Fatalf("%+v", v)
	}
	// only this program's user reads the key, and it is in no backup and no answer
	_ = filepath.WalkDir(h.a.tail.dir(), func(p string, d fs.DirEntry, err error) error {
		fi, _ := d.Info()
		if fi != nil && fi.Mode().Perm()&0o077 != 0 && p != h.a.tail.dir() && !strings.HasSuffix(p, ".crt") {
			t.Errorf("%s is %v", p, fi.Mode())
		}
		return nil
	})
	if fi, _ := os.Stat(h.a.tail.dir()); fi.Mode().Perm() != 0o700 {
		t.Error("the folder is", fi.Mode())
	}
	if n := w.node("netspline"); n == nil || n.Hostinfo.IngressEnabled() || n.Hostinfo.WireIngress() || n.Hostinfo.RoutableIPs().Len() > 0 {
		t.Fatalf("it offers more than itself: %+v", n)
	}

	// the page
	phone := w.visitor("phone")
	at := "https://" + tailName
	x := w.over(h, phone, h.browser("203.0.113.9")) // the header it sends is made up
	if g := x.want(200, "GET", at+"/", nil); !strings.Contains(g.body, "<html") {
		t.Fatal(g.body)
	}
	x.want(401, "GET", at+"/api/app/state", nil) // being in the network is no sign-in
	x.login(at, "ann")
	var st struct {
		Host struct {
			Way       string
			Tailscale bool
		}
	}
	x.want(200, "GET", at+"/api/app/state", nil).into(t, &st)
	if st.Host.Way != linkTailscale || !st.Host.Tailscale {
		t.Fatal("the page says it came", st.Host.Way)
	}
	var ip string
	_ = h.a.st.db.QueryRow(`SELECT ip FROM sessions ORDER BY rowid DESC LIMIT 1`).Scan(&ip)
	if !strings.HasPrefix(ip, "100.") && !strings.HasPrefix(ip, "fd7a:") {
		t.Fatal("it was signed in from", ip)
	}
	var here tailView
	x.want(200, "GET", at+"/api/app/tailscale", nil).into(t, &here)
	if !here.Here {
		t.Fatalf("%+v", here)
	}
	for _, c := range x.c.Jar.Cookies(mustURL(at)) {
		if !strings.HasPrefix(c.Name, "__Host-") {
			t.Error("a cookie other sites could plant:", c.Name)
		}
	}
	x.want(200, "GET", at+"/v1/config", nil)
	// the server has no other name there, and doesn't have this one on the public port
	r2, _ := http.NewRequest("GET", netURL+"/v1/config", nil)
	r2.Host = tailName
	if resp, err := h.browser("203.0.113.9").c.Do(r2); err != nil || resp.StatusCode != 404 {
		t.Fatal(resp, err)
	}
	r, _ := http.NewRequest("GET", at+"/", nil)
	r.Host = "nas.test"
	if resp, err := x.c.Do(r); err != nil || resp.StatusCode != 421 {
		t.Fatal(resp, err)
	}
	addr := h.a.tail.address()
	x.want(404, "GET", addr+"/", nil) // the other door has what the public port has
	x.want(200, "GET", addr+"/favicon.svg", nil)
	// typed without https
	hc := http.Client{Transport: &http.Transport{DialContext: phone.Dial}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if r, err := hc.Get("http://" + tailName + "/help?x=1"); err != nil || r.StatusCode != 308 || r.Header.Get("Location") != at+"/help?x=1" {
		t.Fatal(r, err)
	}
	// Tailscale's own small server, which would answer everyone in the network, isn't in this build
	for _, s := range w.node("netspline").Hostinfo.Services().All() {
		if s.Proto == tailcfg.PeerAPI4 || s.Proto == tailcfg.PeerAPI6 {
			t.Error("another door:", s.Proto, s.Port)
		}
	}
	if b := unnamed(t, phone, "GET / HTTP/1.0\r\n\r\n"); !strings.Contains(b, " 421 ") {
		t.Error("without a name it answers", b)
	}
	// a port nobody opened
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	if c, err := phone.Dial(ctx, "tcp", tailName+":47823"); err == nil {
		c.Close()
		t.Fatal("the port for the home network is open there")
	}
	cancel()

	// off, and out of memory
	before := runtime.NumGoroutine()
	if v := b.tail("off"); v.State != "off" || !v.Joined || v.Address != "" {
		t.Fatalf("%+v", v)
	}
	if err := soon(func() error {
		if n := runtime.NumGoroutine(); n > before-30 {
			return fmt.Errorf("%d goroutines, %d before", n, before)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	h.restart()
	b = h.browser("192.168.5.7").login(homeURL, "ann")
	time.Sleep(200 * time.Millisecond)
	b.tailUntil("off")

	// on again without signing in, and by itself after a restart
	b.tail("connect")
	b.tailUntil("on")
	h.restart()
	b = h.browser("192.168.5.7").login(homeURL, "ann")
	b.tailUntil("on")
	if n := len(w.c.AllNodes()); n != 2 {
		t.Fatal(n, "machines")
	}

	if v := b.tail("remove"); v.State != "off" || v.Joined || v.Note != "" {
		t.Fatalf("%+v", v)
	}
	if _, err := os.Stat(h.a.tail.dir()); !os.IsNotExist(err) {
		t.Fatal("the key is still there", err)
	}
}

// unnamed is what the port for browsers answers to q as it stands.
func unnamed(t *testing.T, s *tsnet.Server, q string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c, err := s.Dial(ctx, "tcp", tailName+":443")
	if err != nil {
		t.Fatal(err)
	}
	tc := tls.Client(c, &tls.Config{InsecureSkipVerify: true, ServerName: tailName})
	defer tc.Close()
	_ = tc.SetDeadline(time.Now().Add(20 * time.Second))
	_, _ = io.WriteString(tc, q)
	b, _ := io.ReadAll(tc)
	return string(b)
}

func mustURL(s string) *url.URL { u, _ := url.Parse(s); return u }

// Google knows one address of a server. Signing in at the Tailscale name comes back to it.
func TestTailnetGoogle(t *testing.T) {
	w := newTailWorld(t)
	e := newWithEnv(t)
	e.user("ann", true)
	w.joined(e.hostEnv)
	e.link(e.browser("192.168.5.9").login(netURL, "ann"), "google", "g-ann")

	at := "https://" + tailName
	x := w.over(e.hostEnv, w.visitor("phone"), e.browser("203.0.113.9"))
	for _, p := range []string{"google", "apple"} {
		if p == "apple" {
			e.link(e.browser("192.168.5.9").login(netURL, "ann"), "apple", "a-ann")
			x = w.over(e.hostEnv, w.visitor("phone2"), e.browser("203.0.113.9"))
		}
		g := x.want(200, "POST", at+"/api/signin/start", map[string]string{"provider": p, "for": "login"})
		to, q := e.i.Say(p, x.url(g), map[string]string{"google": "g-ann", "apple": "a-ann"}[p], nil)
		g = x.back(p, to, q)
		want := at + "/signin/" + p + "/callback"
		if g.code != 307 || !strings.HasPrefix(g.to(), want) {
			t.Fatal(g.code, g.to())
		}
		if p == "google" {
			g = x.send("GET", g.to(), nil)
		} else {
			g = x.send("POST", g.to(), q, "Origin", "null")
		}
		if g.code != 303 || g.to() != "/" {
			t.Fatal(g.code, g.to(), g.body)
		}
		var s outState
		x.want(200, "GET", at+"/api/state", nil).into(t, &s)
		if s.User != "ann" {
			t.Fatalf("signed in as %q", s.User)
		}
	}
	// begun there and stolen on the way: the browser it is brought to began nothing
	g := x.want(200, "POST", at+"/api/signin/start", map[string]string{"provider": "google", "for": "login"})
	to, q := e.i.Say("google", x.url(g), "g-ann", nil)
	thief := w.over(e.hostEnv, w.visitor("thief"), e.browser("203.0.113.66"))
	g = thief.send("GET", thief.back("google", to, q).to(), nil)
	var s outState
	thief.want(200, "GET", at+"/api/state", nil).into(t, &s)
	if s.SignedIn {
		t.Fatal("a stolen sign-in worked", g.code)
	}
}

// An AI in the network connects at the address it was given.
func TestTailnetAI(t *testing.T) {
	w := newTailWorld(t)
	h := newHostEnv(t, "Music")
	h.user("ann", true)
	w.joined(h)
	h.a.st.setJSON("ai", aiSettings{FilesOn: true, ShareOn: true})
	at := "https://" + tailName
	x := w.over(h, w.visitor("laptop"), h.browser("203.0.113.9"))
	for base, y := range map[string]*browser{at: x, netURL: h.browser("203.0.113.9")} {
		g := y.want(401, "POST", base+"/mcp", map[string]any{})
		meta := base + "/.well-known/oauth-protected-resource/mcp"
		if !strings.Contains(g.h.Get("Www-Authenticate"), `"`+meta+`"`) {
			t.Fatal(g.h.Get("Www-Authenticate"))
		}
		var m struct {
			Resource string
			Servers  []string `json:"authorization_servers"`
			Issuer   string
			Token    string `json:"token_endpoint"`
		}
		y.want(200, "GET", meta, nil).into(t, &m)
		y.want(200, "GET", base+"/.well-known/oauth-authorization-server", nil).into(t, &m)
		if m.Resource != base+"/mcp" || m.Servers[0] != base || m.Issuer != base || m.Token != base+"/oauth/token" {
			t.Fatalf("%s: %+v", base, m)
		}
		if h.a.ai.audience(base+"/mcp") != aiFiles {
			t.Fatal(base, "isn't an address of the server")
		}
	}
	for _, bad := range []string{"https:///mcp", "http://" + tailName + "/mcp", "https://evil.tail1234.ts.net/mcp"} {
		if h.a.ai.audience(bad) != "" {
			t.Fatal(bad)
		}
	}
}

// Links on the Tailscale name are for the owner's own machines, and say so.
func TestTailnetLinks(t *testing.T) {
	w := newTailWorld(t)
	h := newHostEnv(t, "Music")
	h.user("ann", true)
	b := w.joined(h)
	x := w.over(h, w.visitor("phone"), h.browser("203.0.113.9")).login("https://"+tailName, "ann")
	link := func(b *browser, base string) (s Share) {
		t.Helper()
		b.want(200, "POST", base+"/api/shares", map[string]any{"path": "Music/in Music.txt", "mode": "link", "expires_hours": 24}).into(t, &s)
		return s
	}
	// with an address for everyone, that is what links have, wherever they are made
	if s := link(x, "https://"+tailName); s.Tailnet || !strings.HasPrefix(s.URL, shareURL) {
		t.Fatalf("%+v", s)
	}
	b.want(200, "PUT", homeURL+"/api/settings", map[string]any{"public_url": "https://" + tailName})
	s := link(b, homeURL)
	if !s.Tailnet || !strings.HasPrefix(s.URL, "https://"+tailName+"/s/") {
		t.Fatalf("%+v", s)
	}
	var list []Share
	b.want(200, "GET", homeURL+"/api/shares", nil).into(t, &list)
	if !slices.ContainsFunc(list, func(x Share) bool { return x.ID == s.ID && x.Tailnet }) {
		t.Fatal("the list doesn't say it")
	}
	if g := w.over(h, w.visitor("guest"), h.browser("203.0.113.9")).send("GET", s.URL, nil); g.code != 200 { // and no redirect to itself
		t.Fatal(g.code, g.to())
	}
}

func TestTailnetTrouble(t *testing.T) {
	w := newTailWorld(t)
	was := []time.Duration{tailSlow, tailPatience}
	tailSlow = 2 * time.Second
	t.Cleanup(func() { tailSlow, tailPatience = was[0], was[1] })
	h := newHostEnv(t, "Music")
	h.user("ann", true)

	// nobody comes back from Tailscale's page
	b := h.browser("192.168.5.7").login(homeURL, "ann")
	tailPatience = 3 * time.Second
	b.tail("connect")
	b.tailUntil("off")
	if err := soon(func() error {
		if _, err := os.Stat(h.a.tail.dir()); !os.IsNotExist(err) {
			return fmt.Errorf("a key nobody needs: %v", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	tailPatience = was[1]
	b.tail("connect") // or thinks better of it
	if v := b.tail("cancel"); v.State != "off" || v.Joined {
		t.Fatalf("%+v", v)
	}
	b = w.joined(h)

	// its sign-in ran out, and an admin there gave it more time
	n := w.node("netspline")
	soonOver := time.Now().Add(48 * time.Hour).Truncate(time.Second)
	w.expire(n, soonOver)
	if err := soon(func() error {
		if v := b.tailUntil("on"); v.Until != soonOver.Unix() {
			return fmt.Errorf("until %d", v.Until)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	w.expire(n, time.Now().Add(-time.Minute))
	b.tailUntil("lost")
	if a := h.a.tail.address(); a != "" {
		t.Fatal("devices are still sent to", a)
	}
	w.expire(n, time.Time{})
	b.tailUntil("on")
	// and one who signs it in again
	w.expire(w.node("netspline"), time.Now().Add(-time.Minute))
	b.tailUntil("lost")
	v := b.tail("connect")
	if v.State != "signin" || v.Page == "" {
		t.Fatalf("%+v", v)
	}
	w.expire(w.node("netspline"), time.Time{})
	w.c.CompleteAuth(v.Page)
	b.tailUntil("on")

	// no internet, then a start without any: the rest is there at once
	w.cut(true)
	h.stop()
	began := time.Now()
	h.start()
	if took := time.Since(began); took > 5*time.Second {
		t.Fatal("the start took", took)
	}
	b = h.browser("192.168.5.7").login(homeURL, "ann")
	if err := soon(func() error {
		if v := h.a.tail.view(nil); v.Note == "" {
			return fmt.Errorf("it doesn't say what is wrong: %+v", v)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	t.Logf("without internet: %+v", *h.a.tail.view(nil))
	w.cut(false)
	b.tailUntil("on")

	// deleted from the network by its admin while it was off, and while it ran
	b.tail("off")
	w.forget(w.node("netspline"))
	v = b.tail("connect")
	if v.State != "signin" {
		t.Fatalf("%+v", v)
	}
	w.c.CompleteAuth(v.Page)
	b.tailUntil("on")
	h.stop()
	w.forget(w.node("netspline"))
	h.start()
	b = h.browser("192.168.5.7").login(homeURL, "ann")
	b.tailUntil("lost")
	w.c.CompleteAuth(b.tail("connect").Page)
	b.tailUntil("on")
	w.forget(w.node("netspline"))
	b.tailUntil("lost")

	// out of the network with nobody to tell
	v = b.tail("connect")
	w.c.CompleteAuth(v.Page)
	b.tailUntil("on")
	w.cut(true)
	b.tail("off")
	logoutWait = 2 * time.Second
	t.Cleanup(func() { logoutWait = 15 * time.Second })
	if v = b.tail("remove"); v.Joined || !strings.Contains(v.Note, tailName) || v.Page == "" {
		t.Fatalf("%+v", v)
	}
}

// Tailscale signs a machine out after a while: it is said right away, again as it comes
// near, and never once that is turned off there.
func TestTailnetEnds(t *testing.T) {
	tailMailAgain = 0
	t.Cleanup(func() { tailMailAgain = time.Hour })
	w := newTailWorld(t)
	h := newHostEnv(t, "Music")
	ann := h.user("ann", true)
	h.user("ben", false, "Music")
	b := w.joined(h)
	n, page := w.node("netspline"), tailMachines+"/"+h.a.tail.ip.String()
	_, _ = h.a.st.exec(`INSERT INTO recovery_emails VALUES(?,'ann@x.test',?,1)`, ann.ID, sha(ann.pwHash))
	mails := newMailServer(t, "tls", "PLAIN")
	b.want(200, "PUT", homeURL+"/api/mail", mails.conf())

	type notice struct {
		Host struct {
			Ends *tailEnds `json:"tailscale_ends"`
		}
	}
	until := func(at time.Time, near bool, level int) (v tailView) {
		t.Helper()
		at = at.Truncate(time.Second)
		w.expire(n, at)
		want := int64(0)
		if !at.IsZero() {
			want = at.Unix()
		}
		if err := soon(func() error {
			if v = b.tailUntil("on"); v.Until != want {
				return fmt.Errorf("until %d, want %d", v.Until, want)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		var s notice
		b.want(200, "GET", homeURL+"/api/app/state", nil).into(t, &s)
		if e := s.Host.Ends; (e != nil) != near || near && (e.Level != level || e.Until != want || e.Machine != page || !slices.Contains(e.Ways, "nas.test")) {
			t.Fatalf("%v: %+v", at, e)
		}
		return v
	}
	day := 24 * time.Hour
	if v := until(time.Now().Add(180*day), false, 0); v.Machine != page || !strings.HasPrefix(v.Opens, "After that it opens at nas.test") || strings.Contains(v.Opens, "ts.net") {
		t.Fatalf("%+v", v)
	}
	if v := until(time.Time{}, false, 0); v.Machine != "" || v.Opens != "" {
		t.Fatalf("turned off, and still %+v", v)
	}
	until(time.Now().Add(29*day), true, 30)
	if m := mails.next(1); m.to != "<ann@x.test>" || !strings.Contains(m.head.Get("Subject"), tailName) || !strings.Contains(m.body, page) || !strings.Contains(m.body, "nas.test") {
		t.Fatalf("%+v", m)
	}
	until(time.Now().Add(6*day), true, 7)
	mails.next(2)
	until(time.Now().Add(5*day), true, 7)
	mails.next(3) // another date
	var s notice
	h.browser("192.168.5.8").login(homeURL, "ben").want(200, "GET", homeURL+"/api/app/state", nil).into(t, &s)
	if s.Host.Ends != nil {
		t.Fatal("someone who can do nothing about it is told")
	}
	for range 5 { // looks again
		w.c.SetExpireAllNodes(false)
		time.Sleep(100 * time.Millisecond)
	}
	if mails.count() != 3 { // once for each
		t.Fatal(mails.count(), "mails")
	}

	w.expire(n, time.Now().Add(-time.Minute))
	if v := b.tailUntil("lost"); v.Ended == 0 || !strings.HasPrefix(v.Opens, "It still opens at nas.test") || v.Machine != "" {
		t.Fatalf("%+v", v)
	}
	if m := mails.next(4); !strings.Contains(m.head.Get("Subject"), "signed "+tailName+" out") || !strings.Contains(m.body, "still opens at nas.test") {
		t.Fatalf("%+v", m)
	}
	var e notice
	b.want(200, "GET", homeURL+"/api/app/state", nil).into(t, &e)
	if e.Host.Ends == nil || e.Host.Ends.Level != 0 {
		t.Fatalf("%+v", e.Host.Ends)
	}
}

func TestTailnetSwitches(t *testing.T) {
	w := newTailWorld(t)
	w.c.DNSConfig = &tailcfg.DNSConfig{} // no names, so no certificates
	h := newHostEnv(t, "Music")
	h.user("ann", true)
	b := h.browser("192.168.5.7").login(homeURL, "ann")
	w.c.CompleteAuth(b.tail("connect").Page)
	if v := b.tailUntil("https"); v.Page != tailDNS || v.Address != "" {
		t.Fatalf("%+v", v)
	}
	if h.a.tail.address() == "" {
		t.Fatal("devices don't need names")
	}
	h.stop() // the control server has no lock for this
	w.c.DNSConfig = &tailcfg.DNSConfig{Proxied: true}
	good := tailCertFor
	tailCertFor = func(string) (*tls.Certificate, error) { return nil, fmt.Errorf("acme: too many of them") }
	h.start()
	b = h.browser("192.168.5.7").login(homeURL, "ann")
	if err := soon(func() error {
		if v := b.tailUntil("cert"); !strings.Contains(v.Note, "too many of them") {
			return fmt.Errorf("%+v", v)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	h.stop()
	tailCertFor = good
	h.start()
}

func TestTailnetKey(t *testing.T) {
	w := newTailWorld(t)
	w.c.RequireAuth, w.c.RequireAuthKey = false, "tskey-auth-good"
	t.Setenv("BURROW_TAILSCALE_KEY", "tskey-auth-wrong")
	h := newHostEnv(t, "Music")
	h.user("ann", true)
	b := h.browser("192.168.5.7").login(homeURL, "ann")
	if err := soon(func() error {
		var v tailView
		b.want(200, "GET", homeURL+"/api/app/tailscale", nil).into(t, &v)
		if !strings.Contains(v.Note, "refused") || strings.Contains(v.Note, "tskey") {
			return fmt.Errorf("%+v", v)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	h.stop()
	t.Setenv("BURROW_TAILSCALE_KEY", "tskey-auth-good")
	h.start()
	b = h.browser("192.168.5.7").login(homeURL, "ann")
	b.tailUntil("on")
	b.tail("off") // what a person chose counts more than the key
	h.restart()
	b = h.browser("192.168.5.7").login(homeURL, "ann")
	time.Sleep(300 * time.Millisecond)
	b.tailUntil("off")
}

// A server whose only name is the one in the Tailscale network.
func TestTailnetOnlyName(t *testing.T) {
	w := newTailWorld(t)
	h := newHostEnv(t, "Music")
	h.stop()
	t.Setenv("BURROW_SERVE_CONNECT", "https://"+tailName)
	h.start()
	h.a.st.set("public_url", "")
	h.user("ann", true)
	b := w.joined(h)
	if v := b.tailUntil("on"); v.Note != "" {
		t.Fatalf("%+v", v)
	}
	var s Share
	b.want(200, "POST", homeURL+"/api/shares", map[string]any{"path": "Music/in Music.txt", "mode": "link", "expires_hours": 24}).into(t, &s)
	if !s.Tailnet || !strings.HasPrefix(s.URL, "https://"+tailName) {
		t.Fatalf("%+v", s)
	}
	h.stop()
	t.Setenv("BURROW_SERVE_CONNECT", "https://netspline.tail9999.ts.net")
	h.start()
	b = h.browser("192.168.5.7").login(homeURL, "ann")
	if v := b.tailUntil("on"); !strings.Contains(v.Note, "https://"+tailName) {
		t.Fatalf("%+v", v)
	}
}

// spied keeps what the test control server doesn't: the keys given, and who signed out.
type spied struct {
	tailNode
	out *atomic.Int32
}

func (n spied) Logout(ctx context.Context) error {
	err := n.tailNode.Logout(ctx)
	if err == nil {
		n.out.Add(1)
	}
	return err
}

func spyOnTailnet(t *testing.T) (key *atomic.Value, out *atomic.Int32) {
	real := startTailNode
	key, out = new(atomic.Value), new(atomic.Int32)
	startTailNode = func(dir, name, k string) (tailNode, error) {
		key.Store(k)
		n, err := real(dir, name, k)
		if err != nil {
			return nil, err
		}
		return spied{n, out}, nil
	}
	t.Cleanup(func() { startTailNode = real })
	return key, out
}

// Whoever has to approve the machine may be asleep. The server waits, also across a restart.
func TestTailnetApproval(t *testing.T) {
	w := newTailWorld(t)
	w.c.RequireMachineAuth = true
	_, out := spyOnTailnet(t)
	was := tailPatience
	tailPatience = 2 * time.Second
	t.Cleanup(func() { tailPatience = was })
	h := newHostEnv(t, "Music")
	h.user("ann", true)
	b := h.browser("192.168.5.7").login(homeURL, "ann")
	w.c.CompleteAuth(b.tail("connect").Page)
	b.tailUntil("approve")
	time.Sleep(2 * tailPatience)
	if v := b.tailUntil("approve"); v.Page != tailMachines {
		t.Fatalf("%+v", v)
	}
	h.restart()
	b = h.browser("192.168.5.7").login(homeURL, "ann")
	b.tailUntil("approve")
	n := w.node("netspline")
	n.MachineAuthorized = true
	w.c.UpdateNode(n)
	w.expire(n, time.Time{})
	b.tailUntil("on")
	b.tail("remove")
	if out.Load() != 1 {
		t.Fatal("Tailscale wasn't told")
	}

	// Cancel instead: it goes off Tailscale's list, and stays off after a restart
	w.c.CompleteAuth(b.tail("connect").Page)
	b.tailUntil("approve")
	if v := b.tail("cancel"); v.State != "off" || v.Joined {
		t.Fatalf("%+v", v)
	}
	if out.Load() != 2 {
		t.Fatal("it is still waiting there")
	}
	h.restart()
	if _, err := os.Stat(h.a.tail.dir()); !os.IsNotExist(err) || h.a.st.get("tailscale") == "1" {
		t.Fatal("it asks again by itself", err)
	}
}

// A key that ran out is still in the container's settings. Connect opens Tailscale's page.
func TestTailnetOldKey(t *testing.T) {
	w := newTailWorld(t)
	t.Setenv("BURROW_TAILSCALE_KEY", "tskey-auth-old")
	w.c.RequireAuthKey = "tskey-auth-good"
	key, _ := spyOnTailnet(t)
	h := newHostEnv(t, "Music")
	h.user("ann", true)
	b := h.browser("192.168.5.7").login(homeURL, "ann")
	if v := b.tailUntil("refused"); !strings.Contains(v.Note, "refused") || strings.Contains(v.Note, "tskey") {
		t.Fatalf("%+v", v)
	}
	if key.Load() != "tskey-auth-old" {
		t.Fatal("it didn't use the key")
	}
	w.c.RequireAuthKey = "" // it refuses who has no key, too, which Tailscale doesn't
	if v := b.tail("connect"); v.State != "signin" || v.Page == "" || key.Load() != "" {
		t.Fatalf("%+v", v)
	}
	b.tail("cancel") // what a person chose counts more than the key
	if h.a.st.get("tailscale") != "0" {
		t.Fatal("it tries again at the next start")
	}
}

// Its owner gives it another name at Tailscale. The old one leads nowhere from then on.
func TestTailnetRenamed(t *testing.T) {
	w := newTailWorld(t)
	w.c.DNSConfig.CertDomains = []string{"other.tail1234.ts.net"}
	h := newHostEnv(t, "Music")
	h.user("ann", true)
	b := w.joined(h)
	b.want(200, "PUT", homeURL+"/api/settings", map[string]any{"public_url": "https://" + tailName})
	n := w.node("netspline")
	n.Name = "other.tail1234.ts.net."
	w.c.UpdateNode(n)
	w.expire(n, time.Time{})
	if err := soon(func() error {
		if v := b.tailUntil("on"); v.Address != "https://other.tail1234.ts.net" {
			return fmt.Errorf("%+v", v)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	x := w.over(h, w.visitor("phone"), h.browser("203.0.113.9"))
	x.want(200, "GET", "https://other.tail1234.ts.net/v1/config", nil)
	var s Share
	b.want(200, "POST", homeURL+"/api/shares", map[string]any{"path": "Music/in Music.txt", "mode": "link", "expires_hours": 24}).into(t, &s)
	if !s.Tailnet || !strings.HasPrefix(s.URL, "https://other.tail1234.ts.net/s/") {
		t.Fatalf("links go to a name that is gone: %+v", s)
	}
}

// Two servers with one state folder would be one machine twice, and take the network from
// each other. The second waits until the first is gone, as when a container is replaced.
func TestTailnetTwice(t *testing.T) {
	w := newTailWorld(t)
	was := tailRetry
	tailRetry = 100 * time.Millisecond
	t.Cleanup(func() { tailRetry = was })
	h := newHostEnv(t, "Music")
	h.user("ann", true)
	b := w.joined(h)
	if n, err := startTailNode(h.a.tail.dir(), "netspline", ""); err == nil {
		n.Close()
		t.Fatal("it started twice with one key")
	}
	b.tailUntil("on")
	h.stop()
	other, err := startTailNode(h.a.tail.dir(), "netspline", "")
	if err != nil {
		t.Fatal(err)
	}
	h.start()
	b = h.browser("192.168.5.7").login(homeURL, "ann")
	if err := soon(func() error {
		if v := b.tailUntil("off"); !strings.Contains(v.Note, "another server") {
			return fmt.Errorf("%+v", v)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	other.Close()
	b.tailUntil("on")
}

// slowNode comes into the network at the very moment someone turns it off.
type slowNode struct {
	asked, go_ chan struct{}
	once       sync.Once
}

func (n *slowNode) Look(context.Context) (tailLook, error) {
	n.once.Do(func() { close(n.asked) })
	<-n.go_
	return tailLook{State: "Running", Name: tailName, IP: netip.MustParseAddr("100.64.0.9")}, nil
}
func (n *slowNode) Changed() <-chan struct{}            { return nil }
func (n *slowNode) Trouble() string                     { return "" }
func (n *slowNode) Listen(string) (net.Listener, error) { return net.Listen("tcp", "127.0.0.1:0") }
func (n *slowNode) Cert(context.Context, string) error  { return nil }
func (n *slowNode) GetCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	return nil, io.EOF
}
func (n *slowNode) Logout(context.Context) error { return nil }
func (n *slowNode) Close()                       {}

func TestTailnetOffWhileItJoins(t *testing.T) {
	real := startTailNode
	t.Cleanup(func() { startTailNode = real })
	for _, do := range []string{"off", "cancel"} {
		n := &slowNode{asked: make(chan struct{}), go_: make(chan struct{})}
		startTailNode = func(dir, _, _ string) (tailNode, error) { return n, os.MkdirAll(dir, 0o700) }
		h := newHostEnv(t, "Music")
		tl := h.a.tail
		tl.do.Lock()
		_ = tl.start(true)
		tl.do.Unlock()
		<-n.asked
		done := make(chan struct{})
		go func() { defer close(done); map[string]func(){"off": tl.off, "cancel": tl.cancel}[do]() }()
		if err := soon(func() error {
			if s := tl.view(nil).State; s != "off" {
				return errors.New(s)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		close(n.go_)
		<-done
		if h.a.st.get("tailscale") == "1" {
			t.Error(do, "didn't last: it is on again after a restart")
		}
		if _, err := os.Stat(tl.dir()); tl.view(nil).Joined != (err == nil) {
			t.Error(do, "threw the key away and says it has one:", err)
		}
	}
}

// Whole devices: one signs in at the Tailscale name, one that is away takes the Tailscale
// address by itself. They need an address like 100.64.0.1 to be real, so this runs in a
// network namespace of its own.
func TestTailnetDevice(t *testing.T) {
	if os.Getenv("BURROW_TEST_TAILNS") == "" {
		if runtime.GOOS != "linux" || os.Getuid() != 0 {
			t.Skip("needs root")
		}
		cmd := exec.Command(os.Args[0], "-test.run=^TestTailnetDevice$", "-test.v", "-test.timeout=5m")
		cmd.Env = append(os.Environ(), "BURROW_TEST_TAILNS=1", "HTTPS_PROXY=", "HTTP_PROXY=", "https_proxy=", "http_proxy=", "ALL_PROXY=", "all_proxy=")
		cmd.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWNET}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}
	sh := func(args ...string) {
		if out, err := exec.Command(args[0], args[1:]...).CombinedOutput(); err != nil {
			t.Fatal(args, err, string(out))
		}
	}
	sh("ip", "link", "set", "lo", "up")
	w := newTailWorld(t)
	h := newHostEnv(t, "Music")
	h.user("ann", true)
	b := w.joined(h)
	laptop := w.visitor("laptop")

	// what Tailscale on that computer does: the address leads into the network
	at, _ := url.Parse(h.a.tail.address())
	sh("ip", "addr", "add", at.Hostname()+"/32", "dev", "lo")
	ln, err := net.Listen("tcp", at.Host)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var mu sync.Mutex
	carried := 0
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				far, err := laptop.Dial(context.Background(), "tcp", at.Host)
				if err != nil {
					return
				}
				defer far.Close()
				mu.Lock()
				carried++
				mu.Unlock()
				go func() { _, _ = io.Copy(far, c); far.Close() }()
				_, _ = io.Copy(c, far)
			}()
		}
	}()

	pc := h.pc("PC", false)
	b2 := h.browser("192.168.5.7").login(netURL, "ann")
	b2.addBySignin(netURL, pc)
	nas := pc.until("the NAS is there", func(s appState) bool { return len(s.Devices) == 2 }).Devices
	id := ""
	for _, d := range nas {
		if !d.This {
			id = d.ID
		}
	}
	read := func() string {
		t.Helper()
		var body []byte
		if err := soon(func() error {
			code, b, _ := pc.req("GET", "/api/peer/"+id+"/api/raw?path="+url.QueryEscape("Music/in Music.txt"), nil)
			if body = b; code != 200 {
				return fmt.Errorf("%d %s", code, b)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return string(body)
	}
	link := func() (l string) {
		for _, d := range pc.state().Devices {
			if d.ID == id {
				l = d.Link
			}
		}
		return l
	}
	if s := read(); s != "from Music" {
		t.Fatal(s)
	}
	if l := link(); l != linkTailscale {
		t.Fatal("it is reached by", l)
	}
	mu.Lock()
	n := carried
	mu.Unlock()
	if n == 0 {
		t.Fatal("nothing went through the network")
	}
	// with Tailscale on the NAS itself as well, only that one is given out
	sh("ip", "addr", "add", "100.100.1.1/32", "dev", "lo")
	own, err := net.Listen("tcp", "100.100.1.1:47823")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := own.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				far, err := net.Dial("tcp", h.home)
				if err != nil {
					return
				}
				defer far.Close()
				go func() { _, _ = io.Copy(far, c); far.Close() }()
				_, _ = io.Copy(c, far)
			}()
		}
	}()
	h.a.setHomeURLs([]string{"https://100.100.1.1:47823"})
	lan := func() []string { return h.a.accts()[0].lanAddrs() }
	h.a.tail.lookForTwin(context.Background())
	if l := lan(); slices.Contains(l, "https://"+at.Host) || !slices.Contains(l, "https://100.100.1.1:47823") {
		t.Fatal(l)
	}
	own.Close()
	h.a.tail.lookForTwin(context.Background())
	if l := lan(); !slices.Contains(l, "https://"+at.Host) {
		t.Fatal(l)
	}
	h.a.setHomeURLs(nil)

	// turned off in the middle: the device goes another way by itself
	b.tail("off")
	if s := read(); s != "from Music" {
		t.Fatal(s)
	}
	if l := link(); l != linkRelay {
		t.Fatal("it is reached by", l)
	}
}
