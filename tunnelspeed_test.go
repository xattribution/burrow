package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// delayed leads to addr with rtt added to each round trip. Nothing is lost and the line
// has no limit, so what shows is how much each kind of tunnel waits for the other end.
func delayed(t testing.TB, addr string, rtt time.Duration) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	type piece struct {
		at time.Time
		b  []byte
	}
	half := func(to, from net.Conn) {
		q := make(chan piece, 1<<12)
		go func() {
			defer close(q)
			for {
				b := make([]byte, 64<<10)
				n, err := from.Read(b)
				if n > 0 {
					q <- piece{time.Now().Add(rtt / 2), b[:n]}
				}
				if err != nil {
					return
				}
			}
		}()
		for p := range q {
			time.Sleep(time.Until(p.at))
			if _, err := to.Write(p.b); err != nil {
				break
			}
		}
		to.Close()
		from.Close()
		for range q {
		}
	}
	go func() {
		for {
			a, err := ln.Accept()
			if err != nil {
				return
			}
			b, err := net.Dial("tcp", addr)
			if err != nil {
				a.Close()
				continue
			}
			go half(a, b)
			go half(b, a)
		}
	}()
	return ln.Addr().String()
}

// TestTunnelSpeed compares the two kinds of tunnel. It proves nothing by itself:
//
//	BURROW_SPEED=1 go test -run TunnelSpeed -v .
func TestTunnelSpeed(t *testing.T) {
	if os.Getenv("BURROW_SPEED") == "" {
		t.Skip("set BURROW_SPEED=1")
	}
	throughCloudflare.Store(true)
	defer throughCloudflare.Store(false)
	h := newHostEnv(t, "Music")
	h.user("ben", true, "Music")
	b := h.browser("203.0.113.9").login(netURL, "ben")
	hc := &http.Client{Jar: b.c.Jar, Transport: h.direct.Load()} // the browser is beside the server
	origin := ""
	{ // where h.direct really goes
		c, err := h.direct.Load().DialContext(context.Background(), "tcp", "nas.test:443")
		if err != nil {
			t.Fatal(err)
		}
		origin = c.RemoteAddr().String()
		c.Close()
	}
	const size, small, times = 64 << 20, 40, 5
	data := bytes.Repeat([]byte("0123456789abcdef"), size/16)
	mbit := func(d time.Duration) float64 { return float64(size) * 8 / d.Seconds() / 1e6 }
	for _, rtt := range []time.Duration{0, 80 * time.Millisecond} {
		for i, kind := range []string{"the old tunnel, straight", "WebSocket, straight", "WebSocket, through the stand-in"} {
			d := h.pc(fmt.Sprintf("PC %d %d", rtt.Milliseconds(), i), false)
			if err := os.WriteFile(filepath.Join(d.dir, "Docs", "big.bin"), data, 0o644); err != nil {
				t.Fatal(err)
			}
			to, pins := origin, h.a.certPins()
			if i == 2 {
				to, pins = h.cf.addr, []string{h.cf.pin}
			}
			to = delayed(t, to, rtt)
			var tr http.RoundTripper = &http.Transport{TLSClientConfig: pinned(pins), DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "tcp", to)
			}}
			if i == 0 {
				tr, _ = plainWay(tr)
			}
			d.goBy(tr)
			at := netURL + "/api/peer/" + b.addBySignin(netURL, d)
			wantUp := func(req *http.Request) *http.Response {
				req.Header.Set("X-Burrow", "1")
				res, err := hc.Do(req)
				if err != nil || res.StatusCode != 200 {
					t.Fatal(res, err)
				}
				return res
			}
			if err := soon(func() error {
				if g := b.send("GET", at+"/api/ls?path=", nil); g.code != 200 {
					return fmt.Errorf("%d", g.code)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			var down, up, ask []time.Duration
			for range times {
				began := time.Now()
				req, _ := http.NewRequest("GET", at+"/api/raw?path=Docs/big.bin", nil)
				res := wantUp(req)
				if n, err := io.Copy(io.Discard, res.Body); n != size || err != nil {
					t.Fatal(n, err)
				}
				res.Body.Close()
				down = append(down, time.Since(began))

				var u struct{ ID string }
				b.want(200, "POST", at+"/api/uploads", map[string]any{"dir": "Docs", "name": "up.bin", "size": size}).into(t, &u)
				began = time.Now()
				req, _ = http.NewRequest("PUT", at+"/api/uploads/"+u.ID+"?offset=0", bytes.NewReader(data))
				wantUp(req).Body.Close()
				up = append(up, time.Since(began))
				b.send("DELETE", at+"/api/uploads/"+u.ID, nil)
			}
			for range small {
				began := time.Now()
				req, _ := http.NewRequest("GET", at+"/api/ls?path=Docs", nil)
				res := wantUp(req)
				_, _ = io.Copy(io.Discard, res.Body)
				res.Body.Close()
				ask = append(ask, time.Since(began))
			}
			for _, x := range [][]time.Duration{down, up, ask} {
				slices.Sort(x)
			}
			t.Logf("%3d ms, %-32s from the device %5.0f Mbit/s, to the device %5.0f Mbit/s, a folder %v", rtt.Milliseconds(), kind, mbit(down[times/2]), mbit(up[times/2]), ask[small/2].Round(100*time.Microsecond))
			d.n.a.acct.stop()
		}
	}
}
