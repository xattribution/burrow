//go:build unix

package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A pipe in the library opens only when something writes to it, so opening one would
// hold the request for good.
func TestPipesAreNotFiles(t *testing.T) {
	e := setup(t)
	_, call := e.mcpClient(nil)
	for _, n := range []string{"pipe.txt", "pipe.jpg"} {
		if err := syscall.Mkfifo(filepath.Join(e.data, "PROJECTS/lamp", n), 0o644); err != nil {
			t.Skip(err)
		}
	}
	s := e.share(map[string]any{"path": "PROJECTS/lamp"})
	done := make(chan string)
	c := &http.Client{Timeout: 5 * time.Second, Jar: e.c.Jar}
	go func() {
		defer close(done)
		for _, u := range []string{"/api/raw?path=PROJECTS/lamp/pipe.txt", "/api/thumb?path=PROJECTS/lamp/pipe.jpg", "/s/" + s.ID + "/raw?p=pipe.txt", "/s/" + s.ID + "/thumb?p=pipe.jpg"} {
			r, err := c.Get(e.srv.URL + u)
			if err != nil {
				done <- u + ": " + err.Error()
				continue
			}
			r.Body.Close()
			if r.StatusCode != 404 {
				done <- fmt.Sprint(u, ": ", r.StatusCode)
			}
		}
		if txt := resultText(call("tools/call", toolCall("read_text_file", map[string]any{"path": "PROJECTS/lamp/pipe.txt"}))); !strings.HasPrefix(txt, "Error") {
			done <- "read_text_file: " + txt
		}
	}()
	// let whatever hangs go, so the server can close
	t.Cleanup(func() {
		for _, n := range []string{"pipe.txt", "pipe.jpg"} {
			if f, err := os.OpenFile(filepath.Join(e.data, "PROJECTS/lamp", n), os.O_RDWR|syscall.O_NONBLOCK, 0); err == nil {
				time.Sleep(50 * time.Millisecond)
				f.Close()
			}
		}
	})
	for end := time.After(25 * time.Second); ; {
		select {
		case msg, ok := <-done:
			if !ok {
				return
			}
			t.Error(msg)
		case <-end:
			t.Fatal("a tool still waits for the pipe")
		}
	}
}

// fakeBridge runs sh in place of burrow-tether.
func fakeBridge(t *testing.T, e *tenv, sh string) *tether {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "bridge")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"+sh), 0o755); err != nil {
		t.Fatal(err)
	}
	certs, err := newCertSource(e.app.cfg)
	if err != nil {
		t.Fatal(err)
	}
	e.app.certs, e.app.tlsCfg = certs, tlsConfig(certs, false)
	e.app.tether.bin = bin
	t.Cleanup(e.app.tether.stop)
	return e.app.tether
}

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 100 {
		if ok() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal(what)
}

func TestTetherOffAndOnAgain(t *testing.T) {
	e := setup(t)
	mark := filepath.Join(t.TempDir(), "n")
	// it says its number, and takes a second to go
	tt := fakeBridge(t, e, `echo x >> `+mark+`; echo "{\"ready\":true,\"id\":\"b$(wc -l < `+mark+` | tr -d ' ')\"}"; cat > /dev/null; sleep 1`)
	tt.set(true)
	until(t, "the first didn't start", func() bool { return tt.running() == "b1" })
	tt.set(false)
	tt.set(true)
	until(t, "the second didn't start", func() bool { return tt.running() == "b2" })
	time.Sleep(1500 * time.Millisecond)
	if id := tt.running(); id != "b2" {
		t.Fatalf("the first one ended and took the second along: %q", id)
	}
}

func TestTetherStartsOverAfterATooLongAnswer(t *testing.T) {
	e := setup(t)
	mark := filepath.Join(t.TempDir(), "n")
	tt := fakeBridge(t, e, `echo x >> `+mark+`; n=$(wc -l < `+mark+` | tr -d ' '); echo "{\"ready\":true,\"id\":\"b$n\"}"; [ $n = 1 ] && head -c 3000000 /dev/zero | tr '\0' x; cat > /dev/null`)
	tt.set(true)
	until(t, "the bridge is stuck", func() bool { return tt.running() == "b2" })
}

func TestTetherListenerTriesAgain(t *testing.T) {
	e := setup(t)
	tt := fakeBridge(t, e, "exit 0")
	cfg := e.app.tlsCfg
	e.app.tlsCfg = nil
	if _, err := tt.listener(); err == nil {
		t.Fatal("listened without a certificate")
	}
	e.app.tlsCfg = cfg
	if _, err := tt.listener(); err != nil {
		t.Fatalf("one failure is kept for good: %v", err)
	}
}

// Everything through the bridge has one address. Someone's failed tries there must not
// keep the other phones out.
func TestFailedHellosThroughTheBridge(t *testing.T) {
	e := setup(t)
	d, lost := pairedDevice(t, e, "Phone"), pairedDevice(t, e, "Lost phone")
	srv := httptest.NewServer(e.app.tetherRoutes())
	defer srv.Close()
	d.base, lost.base = srv.URL, srv.URL
	lost.dk = make([]byte, 32)
	for range helloLimit {
		if c := lost.hello(); c != 401 {
			t.Fatal(c)
		}
	}
	if c := lost.hello(); c != 429 {
		t.Fatalf("no end to its tries: %d", c)
	}
	if c := d.hello(); c != 200 {
		t.Fatalf("the other phone is kept out too: %d", c)
	}
	// without a bridge the address counts, whichever device it says it is
	d.base, lost.base = e.srv.URL, e.srv.URL
	for range helloLimit {
		lost.hello()
	}
	if c := d.hello(); c != 429 {
		t.Fatalf("from one address: %d", c)
	}
}

// Whoever hasn't shown a key yet can't keep a request open for good.
func TestSilentDevicesAreCutOff(t *testing.T) {
	was := chWait
	chWait = 300 * time.Millisecond
	t.Cleanup(func() { chWait = was })
	e := setup(t)
	for _, p := range []string{"/api/d/pair", "/api/d/hello", "/api/d"} {
		c, err := net.Dial("tcp", strings.TrimPrefix(e.srv.URL, "http://"))
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(c, "POST %s HTTP/1.1\r\nHost: burrow\r\nContent-Length: 900\r\n\r\n\x01", p)
		_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
		if b, err := io.ReadAll(c); err != nil {
			t.Errorf("%s waits on: %v %s", p, err, b)
		}
		c.Close()
	}
	// a device that did may take its time with a file
	d := pairedDevice(t, e, "Phone")
	file := make([]byte, 200<<10)
	var up struct{ ID string }
	_ = json.Unmarshal(e.do("POST", "/api/uploads", map[string]any{"dir": "DOCS", "name": "slow.bin", "size": len(file)}, 200), &up)
	raw := d.seal("PUT", "/api/uploads/"+up.ID+"?offset=0", nil, file)
	pr, pw := io.Pipe()
	pause := 3 * chWait
	go func() {
		_, _ = pw.Write(raw[:len(raw)/2])
		time.Sleep(pause)
		_, _ = pw.Write(raw[len(raw)/2:])
		pw.Close()
	}()
	r, err := http.Post(d.base+"/api/d", "application/octet-stream", pr)
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if b := e.do("GET", "/api/uploads/"+up.ID, nil, 200); r.StatusCode != 200 || !strings.Contains(string(b), fmt.Sprintf(`"offset":%d`, len(file))) {
		t.Fatalf("a slow upload: %d %s", r.StatusCode, b)
	}
}

// A NAS that takes the connection and says nothing: whoever looks there hears so.
func TestSilentRemoteIsGivenUpOn(t *testing.T) {
	was := remoteDialWait
	remoteDialWait = 300 * time.Millisecond
	t.Cleanup(func() { remoteDialWait = was })
	stop := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-stop }))
	defer srv.Close()
	defer close(stop)
	got := make(chan error, 1)
	go func() {
		_, err := remoteConfig{Kind: "burrow", URL: srv.URL}.dial()
		got <- err
	}()
	select {
	case err := <-got:
		if err == nil {
			t.Fatal("connected")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("it waits for good, and everyone else with it")
	}
	if tr := pinnedClient("").Transport.(*http.Transport); tr.ResponseHeaderTimeout == 0 {
		t.Fatal("no limit on later requests")
	}
}

// A certificate that is replaced, like one renewed every two months: a phone that only
// comes through the bridge must know the next one before it is there.
func TestTetherPhonesSurviveANewCertificate(t *testing.T) {
	e := setup(t)
	dir := t.TempDir()
	crt, key := filepath.Join(dir, "a.crt"), filepath.Join(dir, "a.key")
	if err := writeSelfSigned(crt, key); err != nil {
		t.Fatal(err)
	}
	e.app.cfg.TLSCert, e.app.cfg.TLSKey = crt, key
	tt := fakeBridge(t, e, "exit 0") // e.app.certs is the one in the settings
	addr, err := tt.listener()
	if err != nil {
		t.Fatal(err)
	}
	shown := func() string {
		c := http.Client{Transport: &http.Transport{TLSClientConfig: pinned(e.app.certPins()), DisableKeepAlives: true}}
		r, err := c.Get("https://" + addr + "/favicon.svg")
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		return certPin(r.TLS.PeerCertificates[0].Raw)
	}
	// before there was one in the settings, phones got the pin of Burrow's own
	set := e.app.certs
	e.app.cfg.TLSCert = ""
	if own, err := newCertSource(Config{StateDir: e.app.cfg.StateDir}); err != nil {
		t.Fatal(err)
	} else {
		e.app.certs = own
	}
	before, own := e.app.certPins(), shown()
	e.app.cfg.TLSCert, e.app.certs = crt, set
	if now := shown(); len(before) != 1 || now != before[0] || now != own {
		t.Fatalf("a phone from then knows %v and meets %s", before, now)
	}
	e.app.st.set("tether_pin", "")

	old, first := e.app.certPins(), shown()
	if first != old[0] {
		t.Fatal("phones from before this version only know the certificate in the settings")
	}
	if err := writeSelfSigned(crt, key); err != nil {
		t.Fatal(err)
	}
	e.app.certs.checked = time.Time{}
	if now := shown(); now == first || !strings.Contains(strings.Join(old, " "), now) {
		t.Fatalf("the phone knows %v and meets %s", old, now)
	}
	if _, err := base64.RawURLEncoding.DecodeString(e.app.certPins()[0]); err != nil || e.app.certPins()[0] == first {
		t.Fatal("the new certificate isn't announced")
	}
}
