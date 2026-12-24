package main

import (
	"net"
	"net/http"
	"testing"
)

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
