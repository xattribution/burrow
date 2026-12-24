package main

// The finished image, started from the settings people paste into their NAS, behind a proxy
// with a certificate. ci/container-test.sh starts both and runs this.

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
)

func TestContainer(t *testing.T) {
	key := os.Getenv("BURROW_TEST_CONTAINER")
	if key == "" {
		t.Skip("run ci/container-test.sh")
	}
	ca, err := os.ReadFile(os.Getenv("BURROW_TEST_CA"))
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		t.Fatal("no certificate of the proxy")
	}
	to := func(addr string, conf *tls.Config) *http.Transport {
		return &http.Transport{TLSClientConfig: conf, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", addr)
		}}
	}
	home := to("127.0.0.1:47823", &tls.Config{InsecureSkipVerify: true}) // its own certificate, accepted once at home
	proxy := to("127.0.0.1:47843", &tls.Config{RootCAs: pool})
	h := &hostEnv{t: t, tr: roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "home.test" {
			return home.RoundTrip(r)
		}
		return proxy.RoundTrip(r)
	})}
	if err := soon(func() error { // the proxy has only started
		r, err := http.NewRequest("GET", netURL+"/healthz", nil)
		if err != nil {
			return err
		}
		resp, err := h.tr.RoundTrip(r)
		if err == nil {
			resp.Body.Close()
		}
		return err
	}); err != nil {
		t.Fatal("the proxy doesn't answer:", err)
	}

	h.browser("192.168.5.7").want(200, "POST", homeURL+"/api/setup", map[string]any{"user": "ben", "password": goodPass, "public_url": shareURL, "roots": []string{"Music"}, "key": key})
	web := h.browser("203.0.113.9").login(netURL, "ben")
	pc := h.pc("Office PC", false)
	id := web.addBySignin(netURL, pc)

	if g := web.want(200, "GET", netURL+"/api/peer/"+id+"/api/raw?path=Docs%2Fplan.txt", nil); g.body != "the plan of Office PC" {
		t.Fatal("the PC's file:", g.body)
	}
	nas := web.devices(netURL).Devices[0].ID
	if code, body, _ := pc.req("GET", "/api/peer/"+nas+"/api/raw?path=Music%2Fsong.txt", nil); code != 200 || strings.TrimSpace(string(body)) != "la la" {
		t.Fatal("the NAS's file:", code, string(body))
	}

	// a link opens under its own name, which still has no web UI
	var s Share
	web.want(200, "POST", netURL+"/api/shares", map[string]any{"path": "Music/song.txt"}).into(t, &s)
	x := h.browser("198.51.100.7")
	if g := x.want(200, "GET", s.URL+"/raw", nil); !strings.HasPrefix(s.URL, shareURL+"/s/") || strings.TrimSpace(g.body) != "la la" {
		t.Fatal(s.URL, g.body)
	}
	x.want(404, "GET", shareURL+"/api/state", nil)
}
