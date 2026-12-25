//go:build applib

package main

// The library as the app on a phone uses it: calls without a port, the key outside the
// files, signing in with a link, sending, and being put to sleep.
//   go test -tags applib -run TestLib .

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"burrow/internal/broker/brokertest"
)

type phone struct {
	t    *testing.T
	e    *embedded
	in   libConfig
	seed []byte // what the Keychain has
	keys bool   // the Keychain takes it
	next atomic.Int64
	mu   sync.Mutex
	got  map[int64]*phoneAnswer
}

type phoneAnswer struct {
	status int
	head   map[string]string
	body   bytes.Buffer
	saved  int64
	broke  string
	done   chan struct{}
	first  chan struct{}
}

func (p *phone) say(id int64, what int32, b []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	a := p.got[id]
	switch what {
	case saidHead:
		var h struct {
			Status  int
			Headers map[string]string
		}
		_ = json.Unmarshal(b, &h)
		a.status, a.head = h.Status, h.Headers
		close(a.first)
	case saidBytes:
		a.body.Write(b)
	case saidSaved:
		_ = json.Unmarshal(b, &a.saved)
	case saidBroke:
		a.broke = string(b)
		close(a.done)
	case saidEnd:
		close(a.done)
	}
}

func (p *phone) start() {
	p.t.Helper()
	keys := &appKey{seed: p.seed, put: func(b []byte) bool { p.seed = bytes.Clone(b); return p.keys }}
	e, err := startLib(p.in, keys, p.say)
	if err != nil {
		p.t.Fatal(err)
	}
	p.e = e
}

func (p *phone) call(c libCall) (int64, *phoneAnswer) {
	a := &phoneAnswer{done: make(chan struct{}), first: make(chan struct{})}
	id := p.next.Add(1)
	p.mu.Lock()
	p.got[id] = a
	p.mu.Unlock()
	p.e.call(id, c)
	return id, a
}

func (p *phone) do(method, path string, in any, want int, out any) *phoneAnswer {
	p.t.Helper()
	var b []byte
	if in != nil {
		b, _ = json.Marshal(in)
	}
	_, a := p.call(libCall{Method: method, Path: path, Body: b})
	select {
	case <-a.done:
	case <-time.After(20 * time.Second):
		p.t.Fatalf("%s %s: no answer", method, path)
	}
	if a.status != want || a.broke != "" {
		p.t.Fatalf("%s %s: got %d want %d: %s%s", method, path, a.status, want, a.body.String(), a.broke)
	}
	if out != nil {
		if err := json.Unmarshal(a.body.Bytes(), out); err != nil {
			p.t.Fatal(err)
		}
	}
	return a
}

func (p *phone) until(what string, ok func(appState) bool) (s appState) {
	p.t.Helper()
	for end := time.Now().Add(25 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		s = appState{}
		if p.do("GET", "/api/app/state", nil, 200, &s); ok(s) {
			return s
		}
	}
	p.t.Fatalf("still waiting for: %s\n%+v", what, s)
	return
}

func TestLibOnAPhone(t *testing.T) {
	srv := brokertest.NewTest(t)
	const who = "ann@example.test"
	pc := newDevice(t, srv, "Study PC", "windows", true)
	pc.write("Photos/2026/beach.txt", "sand and sea")
	pc.signIn(srv, who)
	pc.ready()
	pc.do("POST", "/api/app/folders", map[string]string{"path": filepath.Join(pc.dir, "Photos")}, 200, nil)

	dir := t.TempDir()
	p := &phone{t: t, keys: true, got: map[int64]*phoneAnswer{}, in: libConfig{State: filepath.Join(dir, "state"), Outbox: filepath.Join(dir, "outbox"), Kind: "ios", Name: "Ann's iPhone", Server: srv.URL}}
	was := connectURL
	t.Cleanup(func() { connectURL = was; p.e.close() })
	p.start()
	if s := p.until("a name", func(appState) bool { return true }); s.Device.Name != "Ann's iPhone" || s.Phase != phaseWelcome {
		t.Fatalf("%+v", s)
	}

	// signing in: a key the Keychain refuses, a link that isn't ours, then the real one
	p.keys = false
	p.do("POST", "/api/app/signin", nil, 400, nil)
	p.keys = true
	var out struct{ URL string }
	p.do("POST", "/api/app/signin", nil, 200, &out)
	back := srv.SignIn(out.URL, who)
	if !strings.HasPrefix(back, "netspline://signin?") {
		t.Fatal(back)
	}
	p.do("POST", "/api/app/signin/back", map[string]string{"url": "netspline://signin?code=abc&state=wrong"}, 400, nil)
	p.do("POST", "/api/app/signin/back", map[string]string{"url": back}, 200, nil)
	p.do("POST", "/api/app/signin/back", map[string]string{"url": back}, 400, nil) // once
	j := pc.until("a request to approve", func(s appState) bool { return len(s.Joins) == 1 }).Joins[0]
	if j.Kind != "ios" {
		t.Fatal(j.Kind)
	}
	pc.do("POST", "/api/app/joins/"+j.ID+"/open", nil, 200, nil)
	digits := p.until("the digits", func(s appState) bool { return s.Approve.Code != "" }).Approve.Code
	pc.do("POST", "/api/app/joins/"+j.ID+"/approve", map[string]string{"code": digits}, 200, nil)
	p.until("the question", func(s appState) bool { return s.Approve.Ask == "confirm" })
	p.do("POST", "/api/app/approval", map[string]string{"answer": "yes"}, 200, nil)
	ready := func(s appState) bool { return s.Phase == phaseReady && s.Online && len(s.Devices) == 2 }
	p.until("being on the account", ready)
	if _, err := os.Stat(filepath.Join(p.in.State, "device.key")); err == nil || len(p.seed) == 0 {
		t.Fatal("the key is in a file, or nowhere")
	}

	// files
	id := pc.id()
	var ls struct{ Entries []Entry }
	p.do("GET", "/api/peer/"+id+"/api/ls?path=Photos%2F2026", nil, 200, &ls)
	if len(ls.Entries) != 1 || ls.Entries[0].Name != "beach.txt" {
		t.Fatalf("%+v", ls)
	}
	if a := p.do("GET", "/api/peer/"+id+"/api/raw?path=Photos%2F2026%2Fbeach.txt", nil, 200, nil); a.body.String() != "sand and sea" {
		t.Fatal(a.body.String())
	}
	into := filepath.Join(dir, "beach.txt")
	_, a := p.call(libCall{Method: "GET", Path: "/api/peer/" + id + "/api/raw?path=Photos%2F2026%2Fbeach.txt", Into: into})
	<-a.done
	if b, _ := os.ReadFile(into); string(b) != "sand and sea" || a.saved != 12 || a.body.Len() != 0 {
		t.Fatalf("%q %+v", b, a)
	}

	// events come at once and end when the app wants them to
	ev, a := p.call(libCall{Method: "GET", Path: "/api/app/events"})
	<-a.first
	p.e.mu.Lock()
	p.e.calls[ev]()
	p.e.mu.Unlock()
	<-a.done
	if !strings.HasPrefix(a.body.String(), "event: state") {
		t.Fatalf("%q", a.body.String())
	}

	// asleep and back: a call right after waking doesn't say the other device is off
	p.e.s.c.rest()
	pc.until("the phone is away", func(s appState) bool { return !hasOn(p.e.s.c.myID())(s) })
	p.e.wake()
	p.do("GET", "/api/peer/"+id+"/api/ls?path=Photos", nil, 200, nil)

	// sending: goes on after the app was ended in the middle, and takes away its own copy
	_ = os.MkdirAll(filepath.Join(p.in.Outbox, "a1"), 0o700)
	want := bigFile(t, filepath.Join(p.in.Outbox, "a1", "clip.mov"), 40<<20)
	var job struct{ ID string }
	p.do("POST", "/api/app/copy", map[string]any{"from": copyPlace{fromApp, "a1/clip.mov"}, "to": copyPlace{id, "Photos/2026/clip.mov"}}, 200, &job)
	p.e.close()
	p.start()
	p.until("being on the account again", ready)
	for end := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(p.in.Outbox, "a1", "clip.mov")); os.IsNotExist(err) {
			break
		}
		if time.Now().After(end) {
			t.Fatal("not sent")
		}
	}
	sameFile(t, filepath.Join(pc.dir, "Photos/2026/clip.mov"), want)
	old := time.Now().Add(-60 * 24 * time.Hour)
	_ = os.WriteFile(filepath.Join(p.in.Outbox, "stale"), nil, 0o600)
	_ = os.WriteFile(filepath.Join(p.in.Outbox, "new"), nil, 0o600)
	_ = os.Chtimes(filepath.Join(p.in.Outbox, "stale"), old, old)
	p.e.sweep(p.in.Outbox)
	if des, _ := os.ReadDir(p.in.Outbox); len(des) != 1 || des[0].Name() != "new" {
		t.Fatal("the outbox holds", des)
	}
	p.do("POST", "/api/app/copy", map[string]any{"from": copyPlace{fromApp, "../state/account.json"}, "to": copyPlace{id, "Photos/x"}}, 404, nil)

	// signing out takes the key along
	p.do("POST", "/api/app/signout", nil, 200, nil)
	if len(p.seed) != 0 {
		t.Fatal("the key is still in the Keychain")
	}
}
