package broker_test

import (
	"bytes"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"burrow/internal/broker/brokertest"
	"burrow/internal/ws"
)

// Everything about tunnels once more, over WebSockets.
func TestTunnelsOverWebSocket(t *testing.T) {
	webTunnels.Store(true)
	defer webTunnels.Store(false)
	t.Run("relay", TestTunnelAndRelay)
	t.Run("http2", TestRelayOverTLSAndHTTP2)
	t.Run("shares", TestShareHostnames)
}

func TestTunnelNeedsAnUpgrade(t *testing.T) {
	s := brokertest.NewTest(t)
	d, _ := first(t, s, "ann@example.test")
	for name, change := range map[string]func(http.Header){
		"nothing":          func(h http.Header) { clear(h) },
		"a version before": func(h http.Header) { h.Set("Sec-WebSocket-Version", "8") },
		"a short key":      func(h http.Header) { h.Set("Sec-WebSocket-Key", "c2hvcnQ=") },
		"no connection":    func(h http.Header) { h.Del("Connection") },
	} {
		req, _ := http.NewRequest("GET", s.URL+"/v1/tunnel", nil)
		ws.Offer(req)
		change(req.Header)
		d.SignRequest(req, nil, false)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 426 || !ws.Has(res.Header, "Upgrade", "websocket") || !ws.Has(res.Header, "Upgrade", "burrow-tunnel/1") {
			t.Error(name, res.StatusCode, res.Header)
		}
	}
}

// A device that breaks the protocol, floods or hangs up halfway loses its tunnel and
// leaves nothing behind.
func TestWebSocketAbuse(t *testing.T) {
	s := brokertest.NewTest(t)
	d, _ := first(t, s, "ann@example.test")
	open := func() net.Conn {
		conn, err := net.Dial("tcp", strings.TrimPrefix(s.URL, "http://"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close() })
		req, _ := http.NewRequest("GET", s.URL+"/v1/tunnel", nil)
		ws.Offer(req)
		d.SignRequest(req, nil, false)
		if err := req.Write(conn); err != nil {
			t.Fatal(err)
		}
		head := make([]byte, 0, 512)
		for one := make([]byte, 1); !bytes.HasSuffix(head, []byte("\r\n\r\n")); head = append(head, one...) {
			if _, err := io.ReadFull(conn, one); err != nil {
				t.Fatal(err)
			}
		}
		if !bytes.HasPrefix(head, []byte("HTTP/1.1 101 ")) {
			t.Fatalf("%s", head)
		}
		return conn
	}
	settled := func(name string, most int) {
		t.Helper()
		http.DefaultClient.CloseIdleConnections()
		for end := time.Now().Add(5 * time.Second); runtime.NumGoroutine() > most; time.Sleep(20 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal(name, "left goroutines behind:", runtime.NumGoroutine(), "of", most)
			}
		}
	}
	http.DefaultClient.CloseIdleConnections()
	time.Sleep(100 * time.Millisecond)
	idle := runtime.NumGoroutine() + 2

	for name, b := range map[string][]byte{
		"unmasked":               {0x82, 1, 'a'},
		"text":                   {0x81, 0x81, 0, 0, 0, 0, 'a'},
		"endless length":         {0x82, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff},
		"a piece of nothing":     {0x80, 0x80, 0, 0, 0, 0},
		"no yamux inside":        append([]byte{0x82, 0x90, 0, 0, 0, 0}, bytes.Repeat([]byte{0xee}, 16)...),
		"the largest legal size": append([]byte{0x82, 0xff, 0x7f, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0, 0, 0, 0}, bytes.Repeat([]byte{0xee}, 16)...),
		"a close":                {0x88, 0x80, 0, 0, 0, 0},
	} {
		conn := open()
		_, _ = conn.Write(b)
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		if _, err := io.Copy(io.Discard, conn); errors.Is(err, os.ErrDeadlineExceeded) {
			t.Error(name, "keeps its tunnel")
		}
		conn.Close()
		settled(name, idle)
	}

	half := open()
	_, _ = half.Write([]byte{0x82, 0xfe, 1}) // not even a whole head
	_ = half.(*net.TCPConn).CloseWrite()
	_ = half.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.Copy(io.Discard, half); errors.Is(err, os.ErrDeadlineExceeded) {
		t.Error("half closed, and still open")
	}
	half.Close()
	settled("half closed", idle)

	// pings without end from someone who reads no answer
	flood := open()
	pings := bytes.Repeat(append([]byte{0x89, 0xfd, 0, 0, 0, 0}, make([]byte, 125)...), 500)
	_ = flood.SetWriteDeadline(time.Now().Add(time.Second))
	for {
		if _, err := flood.Write(pings); err != nil {
			break
		}
	}
	if n := runtime.NumGoroutine(); n > idle+12 {
		t.Error("goroutines in a flood:", n, "of", idle)
	}
	flood.Close()
	settled("a flood", idle)
}

// Who asks from where is not the other device's business, whichever header says it.
func TestRelayHidesTheAddress(t *testing.T) {
	s := brokertest.NewTest(t)
	d, _ := first(t, s, "ann@example.test")
	nas := d.add("nas", false, "ann@example.test")
	sess, rep := nas.dialTunnel()
	if rep.status != 101 {
		t.Fatalf("%s", rep.body)
	}
	got := make(chan http.Header, 1)
	serve(sess, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got <- r.Header }), nil)
	req, _ := http.NewRequest("POST", s.URL+"/r/"+nas.ID()+"/api/d", strings.NewReader("x"))
	for _, k := range []string{"X-Forwarded-For", "X-Real-Ip", "Cf-Connecting-Ip", "Cf-Connecting-Ipv6", "Cf-Pseudo-Ipv4", "Cf-Ipcountry", "True-Client-Ip"} {
		req.Header.Set(k, "198.51.100.7")
	}
	req.Header.Set("Cf-Ray", "1")
	d.SignRequest(req, nil, true)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	h := <-got
	for k, v := range h {
		if strings.Contains(strings.Join(v, " "), "198.51.100.7") {
			t.Error("told the device", k)
		}
	}
	if h.Get("Cf-Ray") == "" { // the device answers in time only if it knows
		t.Error("the device can't tell that Cloudflare waits")
	}
}
