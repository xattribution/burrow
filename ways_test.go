package main

import (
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
