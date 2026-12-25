package main

import (
	"crypto/tls"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// A sender keeps its several connections for as long as it sends, also past ten minutes.
func TestLinesLastWhileSending(t *testing.T) {
	a := &App{tlsCfg: &tls.Config{NextProtos: []string{"h2", "http/1.1"}}}
	a.moreLines(a.tlsCfg)
	send := func(proto int) (closes bool, since time.Duration) {
		r, w := httptest.NewRequest("POST", "/", nil), httptest.NewRecorder()
		r.ProtoMajor, r.TLS, r.RemoteAddr = proto, &tls.ConnectionState{}, "198.51.100.7:4000"
		a.splitLines(w, r)
		at, ok := a.lines.Load("198.51.100.7")
		if !ok {
			return w.Header().Get("Connection") == "close", -1
		}
		return w.Header().Get("Connection") == "close", time.Since(at.(time.Time))
	}
	if c, since := send(1); c || since != -1 {
		t.Fatal("one that had several already:", c, since)
	}
	if c, since := send(2); !c || since < 0 {
		t.Fatal("over HTTP/2:", c, since)
	}
	a.lines.Store("198.51.100.7", time.Now().Add(-9*time.Minute))
	if c, since := send(1); c || since > time.Minute {
		t.Fatal("while sending:", c, since)
	}
}

// The home and the public port start at the same moment with one certificate; the race
// detector watches.
func TestTwoPortsOneCertificate(t *testing.T) {
	certs, err := newCertSource(Config{StateDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	a := &App{certs: certs, tlsCfg: tlsConfig(certs, false)}
	start := make(chan struct{})
	for range 16 { // two are seldom close enough
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		hs := &http.Server{Handler: http.NotFoundHandler(), ErrorLog: quietLog}
		t.Cleanup(func() { _ = hs.Close() })
		go func() { <-start; _ = serveTLSOnly(hs, ln, a.tlsCfg) }()
		c := &http.Client{Transport: &http.Transport{TLSClientConfig: pinned(a.certPins()), ForceAttemptHTTP2: true}}
		t.Cleanup(c.CloseIdleConnections)
		defer func(addr string) {
			resp, err := c.Get("https://" + addr + "/")
			if err != nil {
				t.Error(err)
				return
			}
			resp.Body.Close()
			if resp.ProtoMajor != 2 {
				t.Errorf("HTTP/%d", resp.ProtoMajor)
			}
		}(ln.Addr().String())
	}
	close(start)
}
