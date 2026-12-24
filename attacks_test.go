package main

// Attacks on the account, each found working once: a hostile Connect server, a removed
// device, or both. They must stay broken.

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"burrow/internal/account"
	"burrow/internal/broker/brokertest"
)

// readAs: identity me reads a file from d over the LAN with the normal client protocol.
func readAs(t *testing.T, me *account.Identity, d *device, path string) (string, error) {
	t.Helper()
	_, mine, ok := d.n.a.acct.ready()
	if !ok {
		return "", fmt.Errorf("target not ready")
	}
	hc := directClient(d.n.a.certPins())
	post := func(p string, b []byte) (int, []byte, error) { return postBin(hc, "https://"+d.n.a.cfg.Addr+p, b) }
	devID, dk, _, code, err := enrollWith(me, mine.ID(), mine.Public, post)
	if err != nil || code != 200 {
		return "", fmt.Errorf("enroll %d %v", code, err)
	}
	return readWith(devID, dk, post, path)
}

func readWith(devID, dk []byte, post func(string, []byte) (int, []byte, error), path string) (string, error) {
	s, _, code, err := hello(devID, dk, post)
	if err != nil || code != 200 {
		return "", fmt.Errorf("hello %d %v", code, err)
	}
	head := make([]byte, 1+chIDLen+8)
	head[0] = chVersion
	copy(head[1:], s.sid)
	binary.BigEndian.PutUint64(head[1+chIDLen:], s.next())
	no := string(head[1+chIDLen:])
	var buf bytes.Buffer
	buf.Write(head)
	sw := newSegWriter(&buf, chExpand(s.key, "burrow-v1 c2s "+no), head, nil)
	h, _ := json.Marshal(innerReq{Method: "GET", URL: "/api/raw?path=" + url.QueryEscape(path)})
	_ = writeFrame(sw, h)
	_ = sw.Close()
	code, b, err := post("/api/d", buf.Bytes())
	if err != nil || code != 200 {
		return "", fmt.Errorf("tunnel %d %v", code, err)
	}
	sr := newSegReader(bytes.NewReader(b[1:]), chExpand(s.key, "burrow-v1 s2c "+no), head, nil)
	hd, err := readFrame(sr)
	if err != nil {
		return "", err
	}
	out, err := io.ReadAll(sr)
	if !strings.Contains(string(hd), `"s":200`) {
		return "", fmt.Errorf("status %s", hd)
	}
	return string(out), err
}

func sharePhotos(d *device) {
	d.write("Photos/beach.txt", "private sand")
	d.do("POST", "/api/app/folders", map[string]string{"path": filepath.Join(d.dir, "Photos")}, 200, nil)
}

// evil is a hostile Connect server for one signing-in device.
type evil struct {
	mu        sync.Mutex
	dev       account.Public
	commit    []byte
	challenge []byte
	reveal    []byte
	joins     int
	entries   func(e *evil) []account.Entry
	onReveal  func(e *evil) int
}

func (e *evil) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	defer e.mu.Unlock()
	b, _ := io.ReadAll(r.Body)
	p := r.URL.Path
	out := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	switch {
	case p == "/v1/signin/redeem":
		var in struct{ Device account.Public }
		_ = json.Unmarshal(b, &in)
		e.dev = in.Device
		out(map[string]any{"account": "acct1", "email": "v@example.test", "provider": "google", "devices": 1})
	case p == "/v1/roster" || p == "/v1/invite":
		if r.Method == "POST" {
			out(map[string]int{"seq": 1})
			return
		}
		var after int
		fmt.Sscan(r.URL.Query().Get("after"), &after)
		es := e.entries(e)
		if after > len(es) {
			after = len(es)
		}
		out(rosterReply{"acct1", es[after:]})
	case p == "/v1/joins" && r.Method == "POST":
		var in struct{ Commit []byte }
		_ = json.Unmarshal(b, &in)
		e.commit, e.reveal = in.Commit, nil
		e.joins++
		out(map[string]any{"id": "j"})
	case strings.HasSuffix(p, "/reveal"):
		var in struct{ Nonce []byte }
		_ = json.Unmarshal(b, &in)
		e.reveal = in.Nonce
		code := 200
		if e.onReveal != nil {
			code = e.onReveal(e)
		}
		w.WriteHeader(code)
		out(map[string]any{})
	case strings.HasPrefix(p, "/v1/joins/"):
		out(map[string]any{"id": "j", "challenge": e.challenge})
	default:
		http.Error(w, "{}", 404)
	}
}

func evilSignIn(t *testing.T, e *evil, name string) *device {
	hs := httptest.NewServer(e)
	t.Cleanup(hs.Close)
	n := newDevice(t, &brokertest.Server{URL: hs.URL}, name, "windows", true)
	var out struct{ URL string }
	n.do("POST", "/api/app/signin", nil, 200, &out)
	u, _ := url.Parse(out.URL)
	r, err := http.Get(u.Query().Get("redirect") + "?code=x&state=" + u.Query().Get("state"))
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	return n
}

// The server puts a new device on a list of its own. The digits can't match anywhere,
// so the person never says yes, and until then the device uses no list.
func TestAttackFalseList(t *testing.T) {
	x := account.NewIdentity() // the server's own "device"
	ro, _, err := account.Start("acct1", x, "mac")
	if err != nil {
		t.Fatal(err)
	}
	e := &evil{challenge: account.Random(32)}
	e.entries = func(e *evil) []account.Entry {
		if e.reveal != nil && !ro.Has(e.dev.ID()) {
			if ro, _, err = ro.Add(x, e.dev, "windows", true); err != nil {
				t.Error(err)
			}
		}
		return ro.Entries
	}
	n := evilSignIn(t, e, "Victim")
	n.until("the question", func(s appState) bool { return s.Approve.Ask == "confirm" })
	sharePhotos(n)
	if s := n.state(); s.Phase == phaseReady || len(s.Devices) > 0 {
		t.Fatalf("it uses the server's list: %+v", s)
	}
	if got, err := readAs(t, x, n, "Photos/beach.txt"); err == nil {
		t.Fatalf("the server's device read %q", got)
	}
	n.do("POST", "/api/app/approval", map[string]string{"answer": "no"}, 200, nil)
	n.until("the warning", func(s appState) bool { return s.Approve.Ask == "again" && s.Approve.Error != "" })
}

// The server breaks off attempts until the digits suit it. Each one needs the person.
func TestAttackGrinding(t *testing.T) {
	ro, _, _ := account.Start("acct1", account.NewIdentity(), "mac")
	e := &evil{challenge: account.Random(32), entries: func(*evil) []account.Entry { return ro.Entries }}
	reveals := 0
	e.onReveal = func(*evil) int { reveals++; return 500 }
	n := evilSignIn(t, e, "Victim")
	n.until("told about it", func(s appState) bool { return s.Approve.Ask == "again" && s.Approve.Error != "" })
	time.Sleep(4 * time.Second)
	e.mu.Lock()
	defer e.mu.Unlock()
	if reveals != 1 {
		t.Fatalf("%d attempts without the person", reveals)
	}
}

func TestAttackRecoverySwap(t *testing.T) {
	srv := brokertest.NewTest(t)
	const who = "z6@example.test"
	a := newDevice(t, srv, "A", "windows", true)
	a.signIn(srv, who)
	a.ready()
	a.do("POST", "/api/app/recovery", nil, 200, nil)
	a.do("POST", "/api/app/recovery/saved", nil, 200, nil)
	b := newDevice(t, srv, "Laptop", "linux", true)
	b.approveOn(srv, a, who)
	a.until("the laptop's name", func(s appState) bool { return len(s.Devices) == 2 && s.Devices[1].Name == "Laptop" })
	var theirs struct{ Code string }
	b.do("POST", "/api/app/recovery", nil, 200, &theirs) // a thief on the stolen laptop
	a.until("told who replaced the code", func(s appState) bool { return strings.Contains(s.Alert, "Laptop") })
	a.do("DELETE", "/api/app/devices/"+b.id(), nil, 200, nil)
	c := newDevice(t, srv, "C", "linux", true)
	c.signIn(srv, who)
	c.until("approve", func(s appState) bool { return s.Phase == phaseApprove })
	c.do("POST", "/api/app/recover", map[string]string{"code": theirs.Code}, 400, nil)
}

// The server keeps a removal from one device. The next device it talks to tells it.
func TestAttackWithheldRemoval(t *testing.T) {
	srv := brokertest.NewTest(t)
	const who = "z7@example.test"
	a := newDevice(t, srv, "A", "windows", true)
	a.signIn(srv, who)
	a.ready()
	b := newDevice(t, srv, "B", "linux", true)
	b.approveOn(srv, a, who)
	d := newDevice(t, srv, "D", "linux", true)
	hold := &withhold{}
	d.n.a.acct.hc = &http.Client{Transport: hold, Timeout: 10 * time.Second}
	d.approveOn(srv, a, who)
	aID, bID := a.id(), b.id()
	d.until("three devices", func(s appState) bool { return len(s.Devices) == 3 })
	// from here on the server tells D nothing new about the list
	hold.on.Store(true)
	a.do("DELETE", "/api/app/devices/"+bID, nil, 200, nil)
	time.Sleep(time.Second)
	if r, _, _ := d.n.a.acct.ready(); !r.Has(bID) {
		t.Fatal("the test doesn't withhold anything")
	}
	d.do("GET", "/api/peer/"+aID+"/api/ls?path=", nil, 200, nil)
	if r, _, _ := d.n.a.acct.ready(); r.Has(bID) {
		t.Fatal("D still trusts the removed device after talking to A")
	}
}

type withhold struct{ on atomic.Bool }

func (h *withhold) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := http.DefaultTransport.RoundTrip(r)
	if err == nil && h.on.Load() && r.URL.Path == "/v1/roster" && r.Method == "GET" {
		resp.Body.Close()
		resp.StatusCode = 200
		resp.Body = io.NopCloser(strings.NewReader(`{"entries":[]}`))
	}
	return resp, err
}

// An answer lost on the way back must not leave the two sides believing different things.
func TestLostAnswers(t *testing.T) {
	srv := brokertest.NewTest(t)
	a := newDevice(t, srv, "A", "windows", true)
	lose := &loseOne{}
	a.n.a.acct.hc = &http.Client{Transport: lose, Timeout: 10 * time.Second}
	a.signIn(srv, "lo@example.test")
	a.ready()
	lose.n.Store(1)
	var rec, inv struct{ Code string }
	a.do("POST", "/api/app/recovery", nil, 200, &rec)
	r, _, _ := a.n.a.acct.ready()
	seed, _ := account.DecodeCode(account.RecoveryPrefix, rec.Code)
	id, _ := account.IdentityFromSeed(seed)
	if r.Recovery.ID() != id.ID() {
		t.Fatal("the code shown isn't the account's")
	}
	a.do("POST", "/api/app/invites", map[string]int{"hours": 1}, 200, &inv)
	nas := newDevice(t, srv, "NAS", "nas", true)
	lose2 := &loseOne{}
	nas.n.a.acct.hc = &http.Client{Transport: lose2, Timeout: 10 * time.Second}
	lose2.n.Store(1)
	nas.do("POST", "/api/app/join", map[string]string{"code": inv.Code}, 200, nil)
	a.until("one NAS", func(s appState) bool { return len(s.Devices) == 2 })
}

type loseOne struct{ n atomic.Int32 }

func (l *loseOne) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := http.DefaultTransport.RoundTrip(r)
	if err == nil && r.URL.Path == "/v1/roster" && r.Method == "POST" && l.n.Add(-1) == 0 {
		resp.Body.Close()
		return nil, io.ErrUnexpectedEOF
	}
	return resp, err
}

func TestDeviceLiesAboutItsList(t *testing.T) {
	srv := brokertest.NewTest(t)
	a := newDevice(t, srv, "A", "windows", true)
	a.signIn(srv, "ly@example.test")
	a.ready()
	p := &peer{c: a.n.a.acct}
	for _, seq := range []int{-1 << 40, -1, 0} {
		var in peerInfo
		in.Roster.Seq = seq
		_ = p.compare(t.Context(), in) // must not crash
	}
	a.do("POST", "/api/app/signin", nil, 400, nil) // would replace the key of a device on an account
}

func TestAttackEnrollHeldOpen(t *testing.T) {
	srv := brokertest.NewTest(t)
	const who = "z4@example.test"
	a := newDevice(t, srv, "A", "windows", true)
	a.signIn(srv, who)
	a.ready()
	sharePhotos(a)
	b := newDevice(t, srv, "B", "linux", true)
	b.approveOn(srv, a, who)
	_, mb, _ := b.n.a.acct.ready()
	_, ma, _ := a.n.a.acct.ready()
	hc := directClient(a.n.a.certPins())
	pr, pw := io.Pipe()
	type rep struct {
		code int
		b    []byte
		err  error
	}
	done := make(chan rep, 1)
	go func() {
		r, _ := http.NewRequest("POST", "https://"+a.n.a.cfg.Addr+"/api/d/enroll", pr)
		resp, err := hc.Do(r)
		if err != nil {
			done <- rep{0, nil, err}
			return
		}
		defer resp.Body.Close()
		x, _ := io.ReadAll(resp.Body)
		done <- rep{resp.StatusCode, x, nil}
	}()
	_, _ = pw.Write([]byte{chVersion}) // a removed device's parked request
	time.Sleep(300 * time.Millisecond)
	a.do("DELETE", "/api/app/devices/"+b.id(), nil, 200, nil)
	b.until("removed", func(s appState) bool { return s.Phase == phaseRemoved })
	if _, err := readAs(t, mb, a, "Photos/beach.txt"); err == nil {
		t.Fatal("control: removed device could enroll normally")
	} else {
		t.Log("control, fresh enrollment after removal:", err)
	}
	_, _, _, code, _ := enrollWith(mb, ma.ID(), ma.Public, func(_ string, body []byte) (int, []byte, error) {
		_, _ = pw.Write(body[1:])
		pw.Close()
		r := <-done
		return r.code, r.b, r.err
	})
	if code == 200 {
		t.Fatal("an enrollment begun before the removal was finished after it")
	}
}
