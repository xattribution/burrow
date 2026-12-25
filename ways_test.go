package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"burrow/internal/broker/brokertest"
)

type named struct {
	net.Conn
	from, to string
}

func (n named) LocalAddr() net.Addr {
	return net.TCPAddrFromAddrPort(netip.AddrPortFrom(netip.MustParseAddr(n.from), 5))
}
func (n named) RemoteAddr() net.Addr {
	return net.TCPAddrFromAddrPort(netip.AddrPortFrom(netip.MustParseAddr(n.to), 443))
}

func TestKindOfWay(t *testing.T) {
	for _, c := range [][3]string{
		{"192.168.1.5", "192.168.1.10", linkHome},
		{"10.0.0.5", "10.0.9.10", linkHome},
		{"fd12:3456::5", "fd12:3456::10", linkHome},
		{"100.101.1.2", "100.64.0.2", linkTailscale},
		{"100.101.1.2", "192.168.1.10", linkTailscale}, // a subnet router: it looks like home and isn't
		{"fd7a:115c:a1e0::5", "fd7a:115c:a1e0::9", linkTailscale},
		{"192.168.1.5", "203.0.113.7", linkDirect},
		{"192.168.1.5", "2001:db8::7", linkDirect},
		{"100.80.1.2", "203.0.113.7", linkDirect}, // a mobile network that gives out such addresses
	} {
		if k := kindOf(named{nil, c[0], c[1]}); k != c[2] {
			t.Errorf("%s to %s: %s, want %s", c[0], c[1], k, c[2])
		}
	}
}

// knocking answers TLS on an address after a while.
func knocking(t *testing.T, addr string, wait time.Duration, cert tls.Certificate) string {
	t.Helper()
	ln, err := net.Listen("tcp", net.JoinHostPort(addr, "0"))
	if err != nil {
		t.Skip("can't listen on ", addr, ": ", err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				time.Sleep(wait)
				_ = tls.Server(c, &tls.Config{Certificates: []tls.Certificate{cert}}).Handshake()
				_, _ = io.Copy(io.Discard, c)
				c.Close()
			}()
		}
	}()
	return "https://" + ln.Addr().String()
}

func pinOf(c tls.Certificate) string {
	sum := sha256.Sum256(c.Certificate[0])
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func TestKnockWithoutTheDevice(t *testing.T) {
	mine, _ := brokertest.Cert(t, "mine")
	other, _ := brokertest.Cert(t, "other")
	pins := []string{pinOf(mine)}
	ctx := context.Background()
	slow, wrong := knocking(t, "127.0.0.1", 300*time.Millisecond, mine), knocking(t, "127.0.0.1", 0, other)
	if a, ok := knock(ctx, []string{wrong, "http://127.0.0.1:1", "https://127.0.0.1:1", "::", slow}, pins); !ok || a.addr != slow || a.kind != linkHome {
		t.Fatal(a, ok)
	}
	if a, ok := knock(ctx, []string{wrong}, pins); ok {
		t.Fatal("another machine was taken for it: ", a)
	}
	began := time.Now()
	if _, ok := knock(ctx, []string{"https://127.0.0.1:1"}, pins); ok || time.Since(began) > time.Second {
		t.Fatal("waited although nobody can answer: ", ok, time.Since(began))
	}
}

func TestSlowerWaysLose(t *testing.T) {
	ms := func(d int, rate float64, n int) measure {
		return measure{rtt: time.Duration(d) * time.Millisecond, rate: rate * 1e6, n: n}
	}
	for _, c := range []struct {
		name   string
		a, b   measure
		times  float64
		loaded bool
		want   bool
	}{
		{"nothing known", measure{}, measure{}, 1.5, false, false},
		{"only one known", ms(20, 5, 9), measure{}, 1.5, false, false},
		{"far nearer", ms(40, 0, 0), ms(200, 0, 0), 1.5, false, true},
		{"a little nearer", ms(40, 0, 0), ms(50, 0, 0), 1.5, false, false},
		{"milliseconds don't matter", ms(1, 0, 0), ms(10, 0, 0), 1.5, false, false},
		{"nearer, but a transfer is in the way", ms(40, 0, 0), ms(200, 0, 0), 1.5, true, false},
		{"farther and much faster", ms(80, 8, 9), ms(30, .5, 9), 1.5, false, true},
		{"nearer and much slower", ms(10, .5, 9), ms(80, 8, 9), 1.5, false, false},
		{"one look isn't enough", ms(80, 8, 1), ms(80, .5, 9), 1.5, true, false},
	} {
		if got := beats(c.a, c.b, c.times, c.loaded); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
		if c.want && beats(c.b, c.a, 1.2, c.loaded) {
			t.Errorf("%s: it would go back at once", c.name)
		}
	}
}

// A video that is paused, or a slow program, says nothing about the way.
func TestSlowReaderIsNoSlowWay(t *testing.T) {
	rt := newRoute(linkVPN, "", "", nil)
	f := &flow{r: rt, stop: func() {}}
	b := make([]byte, 2*bigBody)
	in := flowReader{bytes.NewReader(b), f, false} // answers at once
	f.waits(true)
	_, _ = in.Read(b)
	if _, big := rt.load(); big != 1 {
		t.Fatal(big)
	}
	time.Sleep(600 * time.Millisecond)
	if !rt.held() {
		t.Fatal("the reader took its time and the way was blamed")
	}
	if rt.held() {
		t.Fatal("counted twice")
	}
	slow, w := io.Pipe()
	go func() { time.Sleep(600 * time.Millisecond); w.Close() }()
	_, _ = flowReader{slow, f, false}.Read(b)
	if rt.held() {
		t.Fatal("the way was slow and the reader was blamed")
	}
	slow, w = io.Pipe()
	go func() { time.Sleep(600 * time.Millisecond); w.Close() }()
	_, _ = flowReader{slow, f, true}.Read(b)
	if !rt.held() {
		t.Fatal("what is sent came slowly and the way was blamed")
	}
	f.done()
	if busy, big := rt.load(); busy != -1 || big != 0 {
		t.Fatal(busy, big)
	}
}

// The server can be quick to reach and still refuse, for example when the month is used up.
func TestNoChangeToAWayThatRefuses(t *testing.T) {
	pc, laptop, _ := twoDevices(t, 0)
	c := laptop.n.a.acct
	p, err := c.peer(pc.id())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	rt, _, err := p.session(ctx)
	if err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	pins := c.devices[p.id].P.Pins
	c.devices[p.id].P.LAN = nil
	c.mu.Unlock()
	vpn := newRoute(linkVPN, "", rt.base, directClient(pins))
	set := func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.route, p.measures = vpn, map[string]*measure{linkVPN: {rtt: time.Second, rate: 1e5, n: 9, at: time.Now()}, linkRelay: {rtt: time.Millisecond, rate: 1e7, n: 9, at: time.Now()}}
	}
	far, err := p.relayed()
	if err != nil {
		t.Fatal(err)
	}
	set()
	if to := p.better(ctx, vpn); to == nil || to.kind != linkRelay {
		t.Fatal("the quicker way wasn't taken: ", to)
	}
	was := relayClient.Transport
	defer func() { relayClient.Transport = was }()
	relayClient.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.String(), far.base) {
			return &http.Response{StatusCode: 402, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"error":"used up","code":"plan_ended"}`)), Request: r}, nil
		}
		return was.RoundTrip(r)
	})
	set()
	if to := p.better(ctx, vpn); to != nil {
		t.Fatal("changed to ", to.kind)
	}
}

func TestAVPNThatFoundAStraightWay(t *testing.T) {
	m := &measure{rate: 4e5, n: 9, at: time.Now()}
	m.pinged(180 * time.Millisecond)
	m.pinged(150 * time.Millisecond)
	if m.fresh(); !m.known() {
		t.Fatal("forgotten for nothing")
	}
	if m.pinged(12 * time.Millisecond); m.known() {
		t.Fatal("still taken for the slow one")
	}
	// also when nobody asked while it was slow: connecting to it had said how far it is
	m = &measure{}
	m.connected(180 * time.Millisecond)
	m.rate, m.n, m.at = 4e5, 9, time.Now()
	m.connected(12 * time.Millisecond)
	if m.pinged(12 * time.Millisecond); m.known() {
		t.Fatal("taken for the slow one, as nobody had asked before")
	}
	if m.rate, m.n = 4e5, 9; !m.known() {
		t.Fatal(m)
	}
	if m.pinged(12 * time.Millisecond); !m.known() {
		t.Fatal("forgotten again and again")
	}
	m = &measure{rate: 4e5, n: 9, at: time.Now().Add(-retryOther - time.Second)}
	if m.fresh(); m.known() {
		t.Fatal("never asked again")
	}
}

func TestSpanOf(t *testing.T) {
	if a, b, n, err := spanOf("bytes 5-9/20"); a != 5 || b != 10 || n != 20 || err != nil {
		t.Fatal(a, b, n, err)
	}
	for _, s := range []string{"", "bytes", "bytes */20", "bytes 5-9", "bytes 5-9/*", "5"} {
		if _, _, _, err := spanOf(s); err == nil {
			t.Error(s)
		}
	}
}

// A file goes on over the next way when one breaks in the middle, and the way that no
// longer leads anywhere is noticed although nothing says so.
func TestFileGoesOnAnotherWay(t *testing.T) {
	pc, laptop, line := twoDevices(t, 0)
	big := strings.Repeat("0123456789abcdef", 1<<20)
	pc.write("Docs/big.bin", big)
	p, err := laptop.n.a.acct.peer(pc.id())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	resp, err := p.get(ctx, "/api/raw?path=Docs/big.bin", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if p.link() != linkHome {
		t.Fatal(p.link())
	}
	head := make([]byte, 1<<20)
	if _, err := io.ReadFull(resp.Body, head); err != nil {
		t.Fatal(err)
	}
	line.ln.Close()
	p.mu.Lock()
	rt := p.route
	p.mu.Unlock()
	p.cut(rt)
	rest, err := io.ReadAll(resp.Body)
	if err != nil || string(head)+string(rest) != big {
		t.Fatal("damaged: ", len(head)+len(rest), err)
	}
	if p.link() != linkRelay {
		t.Fatal(p.link())
	}
	// changed over there meanwhile: not a mixture of both
	resp, err = p.get(ctx, "/api/raw?path=Docs/big.bin", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if _, err := io.ReadFull(resp.Body, head); err != nil {
		t.Fatal(err)
	}
	pc.write("Docs/big.bin", big+"more")
	p.mu.Lock()
	rt = p.route
	p.mu.Unlock()
	p.cut(rt)
	if _, err = io.ReadAll(resp.Body); !errors.Is(err, errCopyChanged) {
		t.Fatal(err)
	}
}

func TestScreenFindsTheWay(t *testing.T) {
	pc, laptop, _ := twoDevices(t, 0)
	id := pc.id()
	laptop.until("the way to the PC", func(appState) bool { return linkTo(laptop, id) == linkHome })
	p, _ := laptop.n.a.acct.peer(id)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.sess != nil {
		t.Fatal("it set up a session although nobody opened anything")
	}
}

func TestHomeAddressesOfAServer(t *testing.T) {
	h := newHostNAS(t, "Music")
	ben := h.user("ben", true)
	c := h.load(ben)
	c.port = "" // only what is learned; the machine this runs on has addresses of its own
	visit := func(host string, hdr ...string) {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "https://"+host+"/", nil)
		for i := 0; i+1 < len(hdr); i += 2 {
			r.Header.Set(hdr[i], hdr[i+1])
		}
		h.a.newSession(w, r, ben.ID)
		r.AddCookie(w.Result().Cookies()[0])
		if h.a.sessionUser(r) == nil {
			t.Fatal("not signed in")
		}
	}
	at := func(us ...string) {
		t.Helper()
		if got := c.lanAddrs(); !slices.Equal(got, us) {
			t.Fatalf("%q, want %q", got, us)
		}
	}
	visit("100.101.102.103:47823")
	visit("192.168.5.10:47823")
	visit("[fd12:3456::10]:47823")
	// what a proxy was asked for isn't an address of this server
	visit("192.168.5.99", "X-Forwarded-For", "203.0.113.5")
	visit("192.168.5.98", "Cf-Ray", "8f1")
	visit("203.0.113.9:47823")
	at("https://192.168.5.10:47823", "https://[fd12:3456::10]:47823", "https://100.101.102.103:47823")

	// the admin's own go first, and the one version 0.1.1 knows is the first of them
	us, err := parseHomeURLs("10.0.0.2:47823\n\n https://nas.home:47823 \n10.0.0.2:47823")
	if err != nil {
		t.Fatal(err)
	}
	h.a.setHomeURLs(us)
	if v := h.a.st.get("lan_url"); v != "https://10.0.0.2:47823" {
		t.Fatal(v)
	}
	at("https://10.0.0.2:47823", "https://nas.home:47823", "https://192.168.5.10:47823", "https://[fd12:3456::10]:47823", "https://100.101.102.103:47823")
	if _, err := parseHomeURLs("http://10.0.0.2"); err == nil {
		t.Fatal("taken without https")
	}
	h.a.setHomeURLs(nil)
	at("https://192.168.5.10:47823", "https://[fd12:3456::10]:47823", "https://100.101.102.103:47823")
}

// A learned address is offered only as long as this server is what answers there.
func TestLearnedAddressesAreChecked(t *testing.T) {
	h := newHostNAS(t, "Music")
	cert, _ := brokertest.Cert(t, "me")
	other, _ := brokertest.Cert(t, "other")
	h.a.certs = &certSource{cert: &cert, checked: time.Now().Add(time.Hour)}
	up := knocking(t, "127.0.0.1", 0, cert)
	wrong := knocking(t, "127.0.0.1", 0, other)
	gone := "https://127.0.0.1:1"
	h.a.saveHomes([]homeSeen{{URL: up, Used: now()}, {URL: wrong, Used: now()}, {URL: gone, Used: now()}, {URL: "https://127.0.0.1:2", Used: now(), OK: now()}, {URL: "https://127.0.0.1:3", Used: now() - 40*86400}})
	check := func() bool {
		h.a.home.mu.Lock()
		h.a.home.checked = time.Time{}
		h.a.home.mu.Unlock()
		return h.a.checkHomes(context.Background())
	}
	if !check() {
		t.Fatal("nothing changed")
	}
	// one that never could be asked from here stays; one that did answer gets a second chance
	want := []string{up, gone, "https://127.0.0.1:2"}
	if got := h.a.homesFound(); !slices.Equal(got, want) {
		t.Fatal(got)
	}
	if !check() {
		t.Fatal("the one that went away is still offered")
	}
	if got := h.a.homesFound(); !slices.Equal(got, want[:2]) {
		t.Fatal(got)
	}
	if h.a.checkHomes(context.Background()) {
		t.Fatal("asked again at once")
	}
}

func TestBrowserWay(t *testing.T) {
	a := &App{}
	for _, c := range []struct{ host, hdr, want string }{
		{"192.168.5.10:47823", "", linkHome}, {"100.64.1.2:47823", "", linkTailscale}, {"netspline.example.com", "", linkRelay},
		{"192.168.5.10", "Cf-Ray", linkRelay}, {"192.168.5.10", "X-Forwarded-For", linkRelay}, {"203.0.113.9:47823", "", linkDirect},
		{"truenas.local:47823", "", linkHome}, {"nas:47823", "", linkHome}, {"nas.tail1234.ts.net", "", linkTailscale}, {"nas.local", "X-Forwarded-For", linkRelay},
	} {
		r := httptest.NewRequest(http.MethodGet, "https://"+c.host+"/", nil)
		if c.hdr != "" {
			r.Header.Set(c.hdr, "1")
		}
		if got := a.browserWay(r); got != c.want {
			t.Errorf("%s %s: %s, want %s", c.host, c.hdr, got, c.want)
		}
	}
}

// An app that is told of a new network by the system says so, and every way is looked for at
// once: also when the address stayed the same, and with nothing asking all the time.
func TestNetworkMoved(t *testing.T) {
	d := newDevice(t, brokertest.NewTest(t), "Phone", "ios", true)
	c := d.s.c
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	networkWatched()
	t.Cleanup(func() { roaming.Lock(); roaming.told = false; roaming.Unlock() })
	select { // what an earlier start left
	case <-c.relisten:
	default:
	}
	c.watchNetwork(ctx)
	networkMoved()
	select {
	case <-c.relisten:
	case <-time.After(5 * time.Second):
		t.Fatal("nobody looked for another way")
	}
	select {
	case <-c.relisten:
		t.Fatal("looked again without a change")
	case <-time.After(3 * time.Second):
	}
}
