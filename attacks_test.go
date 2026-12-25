package main

// Attacks on the account, each found working once: a hostile Connect server, a removed
// device, or both. They must stay broken.

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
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
	case p == "/v1/config":
		out(map[string]any{"name": "X", "providers": []string{"password"}, "self_hosted": true})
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
	n.until("the warning", func(s appState) bool { return s.Phase == phaseSignin && s.Signin.Error != "" })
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

// Another device answers with a type that one parser takes for a PDF and a browser for a
// web page, which would run inside the app.
func TestAttackContentType(t *testing.T) {
	for in, want := range map[string]string{
		"application/pdf": "application/pdf", "application/pdf; charset=x": "application/pdf",
		"application/pdf;,text/html": "application/octet-stream", "application/pdf, text/html": "application/octet-stream",
		"text/html": "application/octet-stream", "text/html; charset=utf-8": "application/octet-stream", "application/xhtml+xml": "application/octet-stream",
		"image/svg+xml": "image/svg+xml", "image/png": "image/png", "text/plain; charset=x": "text/plain; charset=utf-8",
		"": "application/octet-stream", "image/png\r\nSet-Cookie: a": "application/octet-stream", "application/json": "application/json",
	} {
		if got := plainType(in); got != want {
			t.Errorf("%q became %q, want %q", in, got, want)
		}
	}
	srv := brokertest.NewTest(t)
	a := newDevice(t, srv, "A", "windows", true)
	a.signIn(srv, "ct@example.test")
	a.ready()
	b := newDevice(t, srv, "B", "linux", true)
	b.approveOn(srv, a, "ct@example.test")
	inner := b.n.a.devMux
	b.n.a.devMux = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/raw") {
			w.Header().Set("Content-Type", "application/pdf;,text/html")
			w.Header().Set("Set-Cookie", "burrow_session=x")
			_, _ = io.WriteString(w, "<script>top.pwned=1</script>")
			return
		}
		inner.ServeHTTP(w, r)
	})
	_, _, h := a.req("GET", "/api/peer/"+b.id()+"/api/raw?path=x.pdf", nil)
	if h.Get("Content-Type") != "application/octet-stream" || !strings.Contains(h.Get("Content-Security-Policy"), "sandbox") || h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Set-Cookie") != "" {
		t.Fatalf("headers from another device: %v", h)
	}
}

// A scan reads which folders are shared. One that began before a change must not bring back
// how it was: a folder that isn't shared any more stays closed, and a new one is open.
func TestScanKeepsFolderChanges(t *testing.T) {
	d := newDevice(t, brokertest.NewTest(t), "PC", "windows", true)
	d.write("Work/x.txt", "x")
	ix := d.n.a.idx
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
				ix.reloadSettings() // as every scan does
			}
		}
	}()
	defer func() { close(stop); <-done }()
	for i := range 150 {
		d.do("POST", "/api/app/folders", map[string]string{"path": filepath.Join(d.dir, "Work")}, 200, nil)
		for range 20 {
			if !ix.allowed("Work/x.txt") {
				t.Fatal("a folder that was just added is refused, try ", i)
			}
			time.Sleep(20 * time.Microsecond)
		}
		d.do("DELETE", "/api/app/folders/Work", nil, 200, nil)
		for range 20 {
			if ix.allowed("Work/x.txt") {
				t.Fatal("a folder that isn't shared any more is open again, try ", i)
			}
			time.Sleep(20 * time.Microsecond)
		}
	}
}

func TestFolderNamesStayWithTheirFolder(t *testing.T) {
	srv := brokertest.NewTest(t)
	a := newDevice(t, srv, "A", "linux", true)
	a.write("one/Work/plan.txt", "for the AI")
	a.write("two/Work/tax.txt", "not for the AI")
	a.signIn(srv, "fn@example.test")
	a.ready()
	b := newDevice(t, srv, "B", "linux", true)
	b.approveOn(srv, a, "fn@example.test")
	aID := a.id()
	add := func(p string) string {
		t.Helper()
		var out struct{ Name string }
		a.do("POST", "/api/app/folders", map[string]string{"path": filepath.Join(a.dir, p)}, 200, &out)
		return out.Name
	}
	n1, n2 := add("one/Work"), add("two/Work")
	if n1 != "Work" || n2 != "Work 2" {
		t.Fatalf("names %q and %q", n1, n2)
	}
	var ls struct{ Entries []Entry }
	b.do("GET", "/api/peer/"+aID+"/api/ls?path=", nil, 200, &ls)
	if got := strings.Join(names(ls.Entries), ","); got != "Work,Work 2" {
		t.Fatalf("other devices see %q", got)
	}
	if code, body, _ := b.req("GET", "/api/peer/"+aID+"/api/raw?path=Work%202/tax.txt", nil); code != 200 || string(body) != "not for the AI" {
		t.Fatal("the second folder can't be reached", code)
	}

	// a key for a folder ends with it, and the name never leads to another one
	a.do("POST", "/api/tokens", map[string]any{"name": "AI", "scope": map[string]any{"tools": map[string]string{"read_text_file": "on"}, "folders": []string{"Work"}}}, 200, nil)
	a.do("DELETE", "/api/app/folders/Work", nil, 200, nil)
	var keys []tokenView
	a.do("GET", "/api/tokens", nil, 200, &keys)
	if len(keys) != 0 {
		t.Fatalf("the key outlived its only folder: %+v", keys)
	}
	a.do("DELETE", "/api/app/folders/Work%202", nil, 200, nil)
	if n := add("two/Work"); n != "Work 2" {
		t.Fatalf("the folder came back as %q", n)
	}
	a.write("three/Work/x.txt", "")
	if n := add("three/Work"); n == "Work" || n == "Work 2" {
		t.Fatalf("a new folder took over the name %q", n)
	}

	// what was deleted from a folder is gone from other devices once it isn't shared
	var gone []struct {
		OK    bool
		Error string
	}
	b.do("POST", "/api/peer/"+aID+"/api/fs/delete", map[string]any{"paths": []string{"Work 2/tax.txt"}}, 200, &gone)
	if len(gone) != 1 || !gone[0].OK {
		t.Fatalf("not deleted: %+v", gone)
	}
	var trash []TrashItem
	b.do("GET", "/api/peer/"+aID+"/api/trash", nil, 200, &trash)
	if len(trash) != 1 {
		t.Fatalf("trash: %+v", trash)
	}
	a.do("DELETE", "/api/app/folders/Work%202", nil, 200, nil)
	id := trash[0].ID
	trash = nil
	b.do("GET", "/api/peer/"+aID+"/api/trash", nil, 200, &trash)
	if len(trash) != 0 {
		t.Fatal("another device still sees what was deleted")
	}
	b.do("DELETE", "/api/peer/"+aID+"/api/trash/"+id, nil, 404, nil)
}

func TestRemovedDeviceLeavesNoToken(t *testing.T) {
	srv := brokertest.NewTest(t)
	a := newDevice(t, srv, "A", "windows", true)
	a.signIn(srv, "tk@example.test")
	a.ready()
	sharePhotos(a)
	b := newDevice(t, srv, "B", "linux", true)
	b.approveOn(srv, a, "tk@example.test")
	b.do("POST", "/api/peer/"+a.id()+"/api/device/link-token", nil, 403, nil)
	b.do("POST", "/api/peer/"+a.id()+"/api/shares", map[string]any{"path": "Photos"}, 200, nil)
	a.do("DELETE", "/api/app/devices/"+b.id(), nil, 200, nil)
	a.until("told about the links it made", func(s appState) bool { return strings.Contains(s.Alert, "links") })
}

func TestSavedNamesKeepTheirEnding(t *testing.T) {
	long := strings.Repeat("a", 56) + ".exe.jpg"
	for in, want := range map[string]string{
		"Rental agreement for the flat in Heidelberg, signed 2026-11-03 final.pdf": "Rental agreement for the flat in Heidelberg, signed 2026-11-03 final.pdf",
		long: long, "a/b\\c:d.txt": "a-b-c-d.txt", ".pdf": "Download.pdf", "": "Download", "evil\u202egpj.exe": "evil-gpj.exe",
	} {
		if got := saveName(in); got != want && !(in == ".pdf" && got == "pdf") {
			t.Errorf("%q saved as %q", in, got)
		}
	}
	if got := saveName(strings.Repeat("ä", 300) + ".docx"); !strings.HasSuffix(got, "ä.docx") || len(got) > 200 {
		t.Errorf("long name: %q", got)
	}
}

// Sharing a whole drive: its path ends in the separator already.
func TestWholeDriveOpens(t *testing.T) {
	srv := brokertest.NewTest(t)
	a := newDevice(t, srv, "A", "linux", true)
	p, err := filepath.EvalSymlinks(a.write("x.txt", "on the drive")) // a Mac's temp folder is behind a link, which is refused
	if err != nil {
		t.Fatal(err)
	}
	a.n.a.st.setJSON("folders", map[string]string{"Drive D": filepath.VolumeName(p) + string(filepath.Separator)})
	a.n.a.st.setJSON("roots", []string{"Drive D"})
	a.n.a.idx.reloadSettings()
	f, err := a.n.a.openNoFollow(p)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
}

func TestAnotherBurrowOnThePort(t *testing.T) {
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "burrow app") }))
	defer fake.Close()
	r := appRun{Addr: strings.TrimPrefix(fake.URL, "http://"), Secret: "s"}
	if r.alive() {
		t.Fatal("anyone on the port passes for Burrow")
	}
	srv := brokertest.NewTest(t)
	d := newDevice(t, srv, "A", "linux", true)
	u := d.s.openURL("")
	for i, want := range []int{303, 403} { // a ticket opens the app once
		resp, err := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Get(u)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("use %d: %d", i+1, resp.StatusCode)
		}
	}
}

// Anyone on the computer may ask a running Burrow whether it's real. The answer must
// not open it.
func TestAliveAnswerIsNoTicket(t *testing.T) {
	srv := brokertest.NewTest(t)
	d := newDevice(t, srv, "A", "linux", true)
	base := "http://" + d.s.host
	alive := func(n string) string {
		resp, err := http.Get(base + "/healthz?n=" + url.QueryEscape(n))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return strings.TrimPrefix(strings.TrimPrefix(string(b), "burrow app"), " ")
	}
	n := randToken(24)
	if alive(n) != proof(d.s.secret, "alive", n) {
		t.Fatal("Burrow doesn't answer: this test shows nothing")
	}
	for _, ask := range []string{n, "ticket " + n, "ticket\x00" + n, "burrow app ticket " + n} {
		p := alive(ask)
		if ask != n && p != "" {
			t.Errorf("answered %q", ask)
		}
		for _, nonce := range []string{n, "ticket" + n} {
			req, _ := http.NewRequest("POST", base+"/ticket", strings.NewReader("{}"))
			req.Header.Set("X-Burrow-Nonce", nonce)
			req.Header.Set("X-Burrow-Proof", p)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != 404 {
				t.Fatalf("the answer to %q got a ticket: %d", ask, resp.StatusCode)
			}
		}
	}
	r := appRun{Addr: d.s.host, Secret: d.s.secret}
	if u, err := r.ask(""); err != nil || !strings.Contains(u, "/open?k=") {
		t.Fatal("the real one gets none: ", u, err)
	}
}

func TestTextForAnAI(t *testing.T) {
	for _, c := range []struct {
		in   string
		cut  bool
		want string
	}{
		{"Dear M\xfcller, the total owed is 900 euros.", false, "Dear M\uFFFDller, the total owed is 900 euros."},
		{"Zürich", false, "Zürich"},
		{"Zürich"[:2], true, "Z"},
		{"a\xe2\x82", true, "a"},
		{"a\xf0\x9f\x98", true, "a"},
		{"añ", true, "añ"},
		{"a\xe2\x82", false, "a\uFFFD"},
		{"", true, ""},
	} {
		if got := asText([]byte(c.in), c.cut); got != c.want {
			t.Errorf("%q cut %v: %q", c.in, c.cut, got)
		}
	}
}

type rt func(*http.Request) (*http.Response, error)

func (f rt) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func answer(code int, v any) (*http.Response, error) {
	b, _ := json.Marshal(v)
	return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(b))}, nil
}

// through puts f between d and the Connect server; it can be changed while d works.
func (d *device) through(f rt) {
	if s, ok := d.n.a.acct.hc.Transport.(*swap); ok {
		s.f.Store(&f)
		return
	}
	s := &swap{}
	s.f.Store(&f)
	d.n.a.acct.hc = &http.Client{Transport: s, Timeout: 10 * time.Second}
}

type swap struct{ f atomic.Pointer[rt] }

func (s *swap) RoundTrip(r *http.Request) (*http.Response, error) { return (*s.f.Load())(r) }

func waitingJoin(t *testing.T, by *device) string {
	t.Helper()
	return by.until("a request to approve", func(s appState) bool { return len(s.Joins) == 1 }).Joins[0].ID
}

// The server withholds a real approval, then shows its own list on a second try, while
// the other device still says "Approved" from the first.
func TestAttackSecondAttempt(t *testing.T) {
	srv := brokertest.NewTest(t)
	const who = "q@example.test"
	a := newDevice(t, srv, "A", "windows", true)
	a.signIn(srv, who)
	a.ready()
	list, _, _ := a.n.a.acct.ready()
	n := newDevice(t, srv, "N", "windows", true)
	var hold atomic.Bool
	n.through(func(r *http.Request) (*http.Response, error) {
		switch {
		case !hold.Load() || r.Method != "GET":
			return http.DefaultTransport.RoundTrip(r)
		case r.URL.Path == "/v1/roster":
			return answer(200, rosterReply{list.Account, list.Entries})
		}
		return answer(404, map[string]any{})
	})
	n.signIn(srv, who)
	j := waitingJoin(t, a)
	a.do("POST", "/api/app/joins/"+j+"/open", nil, 200, nil)
	digits := n.until("digits", func(s appState) bool { return len(s.Approve.Code) == 6 }).Approve.Code
	hold.Store(true)
	a.do("POST", "/api/app/joins/"+j+"/approve", map[string]string{"code": digits}, 200, nil)
	// no second try with this key: the person is sent to the other device first
	s := n.until("told to look there", func(s appState) bool { return s.Phase == phaseSignin && s.Signin.Error != "" })
	if !s.Signin.Declined || !strings.Contains(s.Signin.Error, "remove it") {
		t.Fatalf("%+v", s.Signin)
	}
	n.do("POST", "/api/app/approval", map[string]string{"answer": "again"}, 400, nil)
	hold.Store(false)
	first := n.id()
	a.do("DELETE", "/api/app/devices/"+first, nil, 200, nil)
	n.approveOn(srv, a, who) // which checks that the question comes with the digits typed on A
	if n.id() == first {
		t.Fatal("the removed key was used again")
	}
}

// A recovery code made before a removal can't tell that the server hides it. The person
// can, and until they have looked nobody on the list gets anything.
func TestAttackRecoveryHidesRemoval(t *testing.T) {
	srv := brokertest.NewTest(t)
	const who = "r@example.test"
	a := newDevice(t, srv, "A", "windows", true)
	a.signIn(srv, who)
	a.ready()
	b := newDevice(t, srv, "Stolen", "linux", true)
	b.approveOn(srv, a, who)
	_, thief, _ := b.n.a.acct.ready()
	var rec struct{ Code string }
	a.do("POST", "/api/app/recovery", nil, 200, &rec)
	before, _, _ := a.n.a.acct.ready()
	a.do("DELETE", "/api/app/devices/"+b.id(), nil, 200, nil)
	c := newDevice(t, srv, "C", "linux", true)
	list := before // as the server tells it
	var mu sync.Mutex
	var tunnels atomic.Int32
	c.through(func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		defer mu.Unlock()
		switch p := r.URL.Path; {
		case p == "/v1/roster" && r.Method == "POST":
			var in struct{ Entry account.Entry }
			_ = json.NewDecoder(r.Body).Decode(&in)
			next, err := list.Extend([]account.Entry{in.Entry})
			if err != nil {
				return answer(400, map[string]string{"error": err.Error()})
			}
			list = next
			return answer(200, map[string]int{"seq": 1})
		case p == "/v1/roster":
			var after int
			_, _ = fmt.Sscan(r.URL.Query().Get("after"), &after)
			return answer(200, rosterReply{list.Account, list.Entries[after:]})
		case p == "/v1/presence" || p == "/v1/tunnel":
			tunnels.Add(1)
		}
		return http.DefaultTransport.RoundTrip(r)
	})
	c.signIn(srv, who)
	c.until("approve", func(s appState) bool { return s.Phase == phaseApprove })
	c.do("POST", "/api/app/recover", map[string]string{"code": rec.Code}, 200, nil)
	s := c.state()
	if s.Phase != phaseCheck || len(s.Devices) != 3 || !s.Account.Manager {
		t.Fatalf("after recovery: %+v", s)
	}
	sharePhotos(c)
	quiet := func(what string) {
		t.Helper()
		if got, err := readAs(t, thief, c, "Photos/beach.txt"); err == nil {
			t.Fatalf("%s: the removed device read %q", what, got)
		}
		_, me, _ := c.n.a.acct.listed()
		hc := directClient(c.n.a.certPins())
		post := func(p string, b []byte) (int, []byte, error) { return postBin(hc, "https://"+c.n.a.cfg.Addr+p, b) }
		if _, _, _, code, _ := enrollWith(thief, me.ID(), me.Public, post); code != 404 {
			t.Fatalf("%s: enrollment answered %d", what, code)
		}
		if _, err := c.n.a.acct.peer(a.id()); !errors.Is(err, errPeerGone) {
			t.Fatalf("%s: it would connect to others: %v", what, err)
		}
		for _, p := range []string{"recovery", "invites"} {
			c.do("POST", "/api/app/"+p, nil, 400, nil)
		}
	}
	quiet("before the answer")
	if tunnels.Load() > 0 {
		t.Fatal("it told the others where it is before the answer")
	}
	// the same after a restart
	again, err := newAcct(c.n.a, "linux")
	if err != nil || again.phase != phaseCheck || again.driveWanted() {
		t.Fatalf("a restart ends the check: %v %v", again, err)
	}
	// only for the devices that were shown
	c.do("POST", "/api/app/check", map[string][]string{"devices": {a.id()}}, 409, nil)
	quiet("after an answer about other devices")
	c.do("DELETE", "/api/app/devices/"+thief.ID(), nil, 200, nil)
	if s := c.state(); s.Phase != phaseCheck {
		t.Fatalf("one device is still unanswered for: %+v", s)
	}
	c.do("POST", "/api/app/check", map[string][]string{"devices": {a.id()}}, 200, nil)
	if s := c.until("at work", func(s appState) bool { return s.Phase == phaseReady }); s.Account.NewCode != "used" {
		t.Fatalf("no new code is offered: %+v", s.Account)
	}
	if _, err := readAs(t, thief, c, "Photos/beach.txt"); err == nil {
		t.Fatal("the removed device got in after all")
	}
	c.do("POST", "/api/app/recovery", nil, 200, nil)
	c.do("POST", "/api/app/recovery/saved", nil, 200, nil)
	if s := c.state(); s.Account.NewCode != "" {
		t.Fatalf("still asks for a new code: %+v", s.Account)
	}
}

// The only computer signs out while a NAS stays: it is said first, and the recovery
// code gets back in.
func TestLastManagerSignsOut(t *testing.T) {
	srv := brokertest.NewTest(t)
	const who = "m@example.test"
	a := newDevice(t, srv, "PC", "windows", true)
	a.signIn(srv, who)
	a.ready()
	var rec, inv struct{ Code string }
	a.do("POST", "/api/app/recovery", nil, 200, &rec)
	a.do("POST", "/api/app/recovery/saved", nil, 200, nil)
	a.do("POST", "/api/app/invites", map[string]int{"hours": 1}, 200, &inv)
	nas := newDevice(t, srv, "NAS", "nas", true)
	nas.do("POST", "/api/app/join", map[string]string{"code": inv.Code}, 200, nil)
	nas.ready()
	a.until("two devices", func(s appState) bool { return len(s.Devices) == 2 && s.Account.LastManager })
	var no struct{ Code string }
	a.do("POST", "/api/app/signout", nil, 409, &no)
	if s := a.state(); no.Code != "last_manager" || s.Phase != phaseReady {
		t.Fatalf("%q %+v", no.Code, s)
	}
	a.do("POST", "/api/app/signout", map[string]bool{"last_manager": true}, 200, nil)
	a.signIn(srv, who)
	a.until("told that nobody can approve it", func(s appState) bool { return s.Approve.Waiting == waitCode })
	if s := nas.until("alone", func(s appState) bool { return len(s.Devices) == 1 }); s.Alert != "" || !s.Account.RecoveryExists {
		t.Fatalf("the NAS says: %+v", s)
	}
	a.do("POST", "/api/app/recover", map[string]string{"code": rec.Code}, 200, nil)
	a.do("POST", "/api/app/check", map[string][]string{"devices": {nas.id()}}, 200, nil)
	a.ready()

	// without the code: the NAS, although it is on, doesn't stand in the way
	a.do("POST", "/api/app/signout", map[string]bool{"last_manager": true}, 200, nil)
	a.signIn(srv, who)
	a.until("told that nobody can approve it", func(s appState) bool { return s.Approve.Waiting == waitCode })
	a.do("POST", "/api/app/startover", nil, 200, nil)
	a.ready()
}

// The only device signs out, online or not, and signs in again.
func TestOnlyDeviceSignsOut(t *testing.T) {
	srv := brokertest.NewTest(t)
	a := newDevice(t, srv, "PC", "windows", true)
	var down atomic.Bool
	a.through(func(r *http.Request) (*http.Response, error) {
		if down.Load() {
			return nil, errors.New("offline")
		}
		return http.DefaultTransport.RoundTrip(r)
	})
	a.signIn(srv, "o@example.test")
	a.ready()
	first := a.id()
	for _, off := range []bool{false, true} {
		down.Store(off)
		a.do("POST", "/api/app/signout", nil, 200, nil)
		if s := a.state(); s.Phase != phaseWelcome || len(s.Devices) != 0 {
			t.Fatalf("after signing out: %+v", s)
		}
		if _, err := os.Stat(filepath.Join(a.n.a.cfg.StateDir, "device.key")); !off && err == nil {
			t.Fatal("the key stayed behind")
		}
		down.Store(false)
		a.signIn(srv, "o@example.test")
		if s := a.ready(); len(s.Devices) != 1 || s.Device.ID == first {
			t.Fatalf("back with %+v", s)
		}
		first = a.id()
	}
}

// The first device's list was stored, but the answer never came.
func TestFirstAnswerLost(t *testing.T) {
	srv := brokertest.NewTest(t)
	a := newDevice(t, srv, "PC", "windows", true)
	lose := &loseOne{}
	lose.n.Store(1)
	a.n.a.acct.hc = &http.Client{Transport: lose, Timeout: 10 * time.Second}
	a.signIn(srv, "f@example.test")
	a.ready() // by itself

	// or the connection stays away and the person gives up, then tries again
	b := newDevice(t, srv, "PC", "windows", true)
	var down atomic.Bool
	b.through(func(r *http.Request) (*http.Response, error) {
		if down.Load() {
			return nil, errors.New("offline")
		}
		resp, err := http.DefaultTransport.RoundTrip(r)
		if err == nil && r.URL.Path == "/v1/roster" && r.Method == "POST" && down.CompareAndSwap(false, true) {
			resp.Body.Close()
			return nil, io.ErrUnexpectedEOF
		}
		return resp, err
	})
	b.signIn(srv, "g@example.test")
	b.until("trouble", func(s appState) bool { return s.Approve.Error != "" && s.Approve.Waiting == waitConnect })
	b.do("DELETE", "/api/app/signin", nil, 200, nil)
	b.do("POST", "/api/app/signin", nil, 400, nil) // still offline: the key is kept
	b.through(http.DefaultTransport.RoundTrip)
	b.signIn(srv, "g@example.test")
	if s := b.ready(); len(s.Devices) != 1 {
		t.Fatalf("%+v", s)
	}
}

// A join code while the device waits for approval, used up or good.
func TestJoinDuringApproval(t *testing.T) {
	srv := brokertest.NewTest(t)
	const who = "k@example.test"
	a := newDevice(t, srv, "A", "windows", true)
	a.signIn(srv, who)
	a.ready()
	var used, inv struct{ Code string }
	a.do("POST", "/api/app/invites", map[string]int{"hours": 1}, 200, &used)
	nas := newDevice(t, srv, "NAS", "nas", true)
	nas.do("POST", "/api/app/join", map[string]string{"code": used.Code}, 200, nil)
	b := newDevice(t, srv, "B", "linux", true)
	b.through(http.DefaultTransport.RoundTrip)
	b.signIn(srv, who)
	j := waitingJoin(t, a)
	b.do("POST", "/api/app/join", map[string]string{"code": used.Code}, 404, nil)
	a.do("POST", "/api/app/joins/"+j+"/open", nil, 200, nil) // the approval still runs
	b.until("digits", func(s appState) bool { return s.Phase == phaseApprove && len(s.Approve.Code) == 6 })

	a.do("POST", "/api/app/invites", map[string]int{"hours": 1}, 200, &inv)
	var fail atomic.Bool
	fail.Store(true)
	b.through(func(r *http.Request) (*http.Response, error) {
		if fail.Load() && r.URL.Path == "/v1/roster" && r.Method == "POST" {
			return answer(500, map[string]string{"error": "Something broke."})
		}
		return http.DefaultTransport.RoundTrip(r)
	})
	b.do("POST", "/api/app/join", map[string]string{"code": inv.Code}, 500, nil)
	if s := b.state(); s.Phase != phaseWelcome {
		t.Fatalf("a screen that waits for nothing: %+v", s)
	}
	fail.Store(false)
	b.signIn(srv, who)
	j = waitingJoin(t, a)
	b.do("POST", "/api/app/join", map[string]string{"code": inv.Code}, 200, nil)
	b.ready()
	a.until("the request is withdrawn", func(s appState) bool { return len(s.Joins) == 0 && len(s.Devices) == 3 })
	b.do("POST", "/api/app/signout", nil, 200, nil)
	time.Sleep(4 * time.Second) // nothing of the old approval is left to trip over the missing key
	if s := b.state(); s.Phase != phaseWelcome {
		t.Fatalf("%+v", s)
	}
}

// The network drops while a recovery code is used: the approval goes on.
func TestRecoveryBlip(t *testing.T) {
	srv := brokertest.NewTest(t)
	const who = "b@example.test"
	a := newDevice(t, srv, "A", "windows", true)
	a.signIn(srv, who)
	a.ready()
	var rec struct{ Code string }
	a.do("POST", "/api/app/recovery", nil, 200, &rec)
	b := newDevice(t, srv, "B", "linux", true)
	var down atomic.Bool
	b.through(func(r *http.Request) (*http.Response, error) {
		if down.Load() && r.URL.Path == "/v1/roster" && r.Method == "POST" {
			return nil, errors.New("blip")
		}
		return http.DefaultTransport.RoundTrip(r)
	})
	b.signIn(srv, who)
	first := waitingJoin(t, a)
	down.Store(true)
	b.do("POST", "/api/app/recover", map[string]string{"code": rec.Code}, 503, nil)
	down.Store(false)
	a.until("asked again", func(s appState) bool { return len(s.Joins) == 1 && s.Joins[0].ID != first })
	if s := b.state(); s.Phase != phaseApprove || s.Approve.Waiting != waitDevice {
		t.Fatalf("%+v", s)
	}
	// the entry arrives this time, but not the answer, nor anything after it
	var cut atomic.Bool
	b.through(func(r *http.Request) (*http.Response, error) {
		if cut.Load() {
			return nil, errors.New("blip")
		}
		resp, err := http.DefaultTransport.RoundTrip(r)
		if err == nil && r.URL.Path == "/v1/roster" && r.Method == "POST" {
			cut.Store(true)
			resp.Body.Close()
			return nil, io.ErrUnexpectedEOF
		}
		return resp, err
	})
	b.do("POST", "/api/app/recover", map[string]string{"code": rec.Code}, 503, nil)
	cut.Store(false)
	b.until("on the list after all", func(s appState) bool { return s.Phase == phaseCheck })
}

// Exchanging lists: trouble on the way is no alarm, but nothing goes through before the
// shorter list was brought up to date.
func TestEvenOutHiccup(t *testing.T) {
	srv := brokertest.NewTest(t)
	const who = "e@example.test"
	a := newDevice(t, srv, "A", "windows", true)
	a.signIn(srv, who)
	a.ready()
	d := newDevice(t, srv, "D", "linux", true)
	hold := &withhold{}
	d.n.a.acct.hc = &http.Client{Transport: hold, Timeout: 10 * time.Second}
	d.approveOn(srv, a, who)
	aID := a.id()
	hold.on.Store(true)
	a.do("POST", "/api/app/invites", map[string]int{"hours": 1}, 200, nil)
	var busy atomic.Bool
	busy.Store(true)
	inner := a.n.a.devMux
	a.n.a.devMux = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/device/roster" && busy.Load() {
			time.Sleep(200 * time.Millisecond)
			http.Error(w, `{"error":"busy"}`, 503)
			return
		}
		inner.ServeHTTP(w, r)
	})
	ls := "/api/peer/" + aID + "/api/ls?path="
	var wg sync.WaitGroup
	for range 4 { // at once, and one after the other
		wg.Add(1)
		go func() {
			defer wg.Done()
			if code, b, _ := d.req("GET", ls, nil); code != 503 {
				t.Errorf("while the lists differ: %d %s", code, b)
			}
		}()
	}
	wg.Wait()
	d.do("GET", ls, nil, 503, nil)
	if s := d.state(); s.Alert != "" {
		t.Fatalf("alarm: %s", s.Alert)
	}
	busy.Store(false)
	d.do("GET", ls, nil, 200, nil)
	mine, _, _ := d.n.a.acct.ready()
	if theirs, _, _ := a.n.a.acct.ready(); len(mine.Entries) != len(theirs.Entries) {
		t.Fatal("the lists still differ")
	}
}

// Two lists that contradict each other: nothing goes through, and the alert ends when
// they agree.
func TestForkBlocksEveryRequest(t *testing.T) {
	srv := brokertest.NewTest(t)
	const who = "fo@example.test"
	a := newDevice(t, srv, "A", "windows", true)
	a.signIn(srv, who)
	a.ready()
	d := newDevice(t, srv, "D", "linux", true)
	hold := &withhold{}
	d.n.a.acct.hc = &http.Client{Transport: hold, Timeout: 10 * time.Second}
	d.approveOn(srv, a, who)
	aID, c := a.id(), d.n.a.acct
	ls := "/api/peer/" + aID + "/api/ls?path="
	d.do("GET", ls, nil, 200, nil)
	real, me, _ := c.ready()
	base, err := account.Verify(real.Account, real.Entries)
	if err != nil {
		t.Fatal(err)
	}
	other, _, _, err := base.NewInvite(me, true, time.Hour) // an entry A never saw
	if err != nil {
		t.Fatal(err)
	}
	set := func(r *account.Roster) {
		c.mu.Lock()
		c.roster = r
		c.mu.Unlock()
	}
	hold.on.Store(true)
	a.do("POST", "/api/app/invites", map[string]int{"hours": 1}, 200, nil)
	set(other)
	p, _ := c.peer(aID)
	p.mu.Lock()
	p.sess = nil
	p.mu.Unlock()
	for range 3 {
		d.do("GET", ls, nil, 400, nil)
	}
	if s := d.state(); !strings.Contains(s.Alert, "different device list") {
		t.Fatalf("no alert: %+v", s)
	}
	set(real)
	d.do("GET", ls, nil, 200, nil)
	if s := d.state(); s.Alert != "" {
		t.Fatalf("the alert stays: %s", s.Alert)
	}
}

// What is said about links and about the recovery code don't replace each other.
func TestNoticesStaySeparate(t *testing.T) {
	srv := brokertest.NewTest(t)
	const who = "n@example.test"
	a := newDevice(t, srv, "A", "windows", true)
	a.signIn(srv, who)
	a.ready()
	sharePhotos(a)
	b := newDevice(t, srv, "B", "linux", true)
	b.approveOn(srv, a, who)
	b.do("POST", "/api/peer/"+a.id()+"/api/shares", map[string]any{"path": "Photos"}, 200, nil)
	b.do("POST", "/api/app/recovery", nil, 200, nil)
	a.until("told about the code", func(s appState) bool { return s.Alert != "" })
	a.do("DELETE", "/api/app/devices/"+b.id(), nil, 200, nil)
	about := func() (out string) {
		for _, x := range a.state().Alerts {
			out += x.About + " "
		}
		return out
	}
	if got := about(); got != "recovery links " {
		t.Fatalf("after the removal: %q", got)
	}
	a.do("POST", "/api/app/recovery", nil, 200, nil)
	a.do("POST", "/api/app/recovery/saved", nil, 200, nil)
	if got := about(); got != "links " {
		t.Fatalf("after a new code: %q", got)
	}
	a.do("DELETE", "/api/app/notice", nil, 200, nil)
	if got := about(); got != "" {
		t.Fatalf("after both: %q", got)
	}
}

// A sign-out the server claims not to have taken must not let it bring back a removed
// device: the old key, back on a list from before the removal, would let the thief in.
func TestAttackSignOutRollback(t *testing.T) {
	srv := brokertest.NewTest(t)
	const who = "z@example.test"
	a := newDevice(t, srv, "A", "windows", true)
	a.through(http.DefaultTransport.RoundTrip)
	a.signIn(srv, who)
	a.ready()
	sharePhotos(a)
	b := newDevice(t, srv, "Stolen", "linux", true)
	b.approveOn(srv, a, who)
	_, thief, _ := b.n.a.acct.ready()
	old, _, _ := a.n.a.acct.ready()
	a.do("DELETE", "/api/app/devices/"+b.id(), nil, 200, nil)
	var posts atomic.Int32
	var down atomic.Bool
	down.Store(true)
	a.through(func(r *http.Request) (*http.Response, error) {
		switch {
		case r.URL.Path != "/v1/roster":
			return http.DefaultTransport.RoundTrip(r)
		case r.Method == "POST":
			if !down.Load() {
				posts.Add(1)
			}
			return answer(500, map[string]string{"error": "Something broke."})
		case r.URL.RawQuery == "after=0":
			return answer(200, rosterReply{old.Account, old.Entries})
		}
		return answer(200, rosterReply{old.Account, nil})
	})
	first := a.id()
	a.do("POST", "/api/app/signout", nil, 200, nil)
	down.Store(false)
	a.signIn(srv, who)
	s := a.until("approval asked, or in", func(s appState) bool { return s.Approve.Waiting == waitDevice || s.Phase == phaseReady })
	if s.Phase != phaseApprove || s.Device.ID == first {
		t.Fatalf("let in without anyone's word: %+v", s)
	}
	if _, err := readAs(t, thief, a, "Photos/beach.txt"); err == nil {
		t.Fatal("the removed device reads again")
	}
	if posts.Load() > 0 {
		t.Fatal("the old key signed on top of an older list")
	}
}

// The only computer signs out offline: it takes itself off the list as soon as it can, by
// itself, so neither it nor another computer has to wait for a device that is gone.
func TestSignsOutOffline(t *testing.T) {
	srv := brokertest.NewTest(t)
	const who = "l@example.test"
	a := newDevice(t, srv, "PC", "windows", true)
	a.through(http.DefaultTransport.RoundTrip)
	a.signIn(srv, who)
	a.ready()
	var inv struct{ Code string }
	a.do("POST", "/api/app/invites", map[string]int{"hours": 1}, 200, &inv)
	nas := newDevice(t, srv, "NAS", "nas", true)
	nas.do("POST", "/api/app/join", map[string]string{"code": inv.Code}, 200, nil)
	nas.ready()
	a.until("two devices", func(s appState) bool { return s.Account.LastManager })

	offline := func(*http.Request) (*http.Response, error) { return nil, errors.New("offline") }
	a.through(offline)
	var out struct{ Note string }
	a.do("POST", "/api/app/signout", map[string]bool{"last_manager": true}, 200, &out)
	if s := a.state(); out.Note != "" || !s.Leaving || s.Phase != phaseWelcome {
		t.Fatalf("%q %+v", out.Note, s)
	}
	// a new computer waits meanwhile, and learns that nobody can approve it
	n := newDevice(t, srv, "New PC", "windows", true)
	n.through(http.DefaultTransport.RoundTrip)
	n.signIn(srv, who)
	n.until("waiting for the old one", func(s appState) bool { return s.Approve.Waiting == waitDevice })
	again, err := newAcct(a.n.a, "windows") // as after a restart
	if err != nil || len(again.s.Left) != 1 || again.me != nil {
		t.Fatalf("after a restart: %+v %v", again, err)
	}
	a.through(http.DefaultTransport.RoundTrip)
	a.until("the server knows", func(s appState) bool { return !s.Leaving })
	n.until("nobody can approve it", func(s appState) bool { return s.Approve.Waiting == waitCode })
	n.do("POST", "/api/app/startover", nil, 200, nil)
	n.ready()

	// now the only device on the account
	n.through(offline)
	n.do("POST", "/api/app/signout", nil, 200, nil)
	n.through(http.DefaultTransport.RoundTrip)
	n.until("the server knows", func(s appState) bool { return !s.Leaving })
	if _, err := os.Stat(filepath.Join(n.n.a.cfg.StateDir, "device.key")); err == nil {
		t.Fatal("the key stayed behind")
	}
	a.signIn(srv, who)
	a.ready()
}

// A join code for another account, before the server heard of the sign-out from this one.
func TestJoinElsewhereAfterSignOut(t *testing.T) {
	srv := brokertest.NewTest(t)
	const who = "x@example.test"
	a := newDevice(t, srv, "PC", "windows", true)
	var busy atomic.Bool
	acctID := ""
	a.through(func(r *http.Request) (*http.Response, error) {
		if busy.Load() && r.URL.Path == "/v1/roster" && r.Method == "POST" {
			b, _ := io.ReadAll(r.Body)
			if strings.Contains(string(b), acctID) {
				return answer(503, map[string]string{"error": "Busy."})
			}
			r.Body = io.NopCloser(bytes.NewReader(b))
		}
		return http.DefaultTransport.RoundTrip(r)
	})
	a.signIn(srv, who)
	a.ready()
	list, _, _ := a.n.a.acct.ready()
	acctID = list.Account
	busy.Store(true)
	a.do("POST", "/api/app/signout", nil, 200, nil)
	b := newDevice(t, srv, "B", "windows", true)
	b.signIn(srv, "other@example.test")
	b.ready()
	var inv struct{ Code string }
	b.do("POST", "/api/app/invites", map[string]int{"hours": 1}, 200, &inv)
	a.do("POST", "/api/app/join", map[string]string{"code": inv.Code}, 200, nil)
	a.ready()
	if !a.state().Leaving {
		t.Fatal("the first account's list was forgotten")
	}
	a.do("POST", "/api/app/signout", nil, 200, nil)
	a.signIn(srv, who)
	a.until("trying to tell the server", func(s appState) bool { return s.Approve.Waiting == waitConnect && s.Approve.Error != "" })
	busy.Store(false)
	if s := a.ready(); len(s.Devices) != 1 {
		t.Fatalf("%+v", s)
	}
}

// Approved, but the question on the new device stays open until the time is up.
func TestApprovalLeftOpen(t *testing.T) {
	defer func(d time.Duration) { approvalWait = d }(approvalWait)
	approvalWait = 15 * time.Second
	srv := brokertest.NewTest(t)
	const who = "t@example.test"
	a := newDevice(t, srv, "A", "windows", true)
	a.signIn(srv, who)
	a.ready()
	n := newDevice(t, srv, "N", "windows", true)
	n.signIn(srv, who)
	j := waitingJoin(t, a)
	a.do("POST", "/api/app/joins/"+j+"/open", nil, 200, nil)
	d := n.until("digits", func(s appState) bool { return len(s.Approve.Code) == 6 }).Approve.Code
	a.do("POST", "/api/app/joins/"+j+"/approve", map[string]string{"code": d}, 200, nil)
	n.until("the question", func(s appState) bool { return s.Approve.Ask == "confirm" })
	s := n.until("the end", func(s appState) bool { return s.Signin.Error != "" })
	if !s.Signin.Declined || strings.Contains(s.Signin.Error, "No device") || !strings.Contains(s.Signin.Error, "remove it") {
		t.Fatalf("%+v", s.Signin)
	}
}

// The approval arrives but its answer doesn't: sending the digits again says "Approved".
func TestApprovalAnswerLost(t *testing.T) {
	srv := brokertest.NewTest(t)
	const who = "p@example.test"
	a := newDevice(t, srv, "A", "windows", true)
	a.through(http.DefaultTransport.RoundTrip)
	a.signIn(srv, who)
	a.ready()
	n := newDevice(t, srv, "N", "windows", true)
	n.signIn(srv, who)
	j := waitingJoin(t, a)
	a.do("POST", "/api/app/joins/"+j+"/open", nil, 200, nil)
	code := map[string]string{"code": n.until("digits", func(s appState) bool { return len(s.Approve.Code) == 6 }).Approve.Code}
	var down atomic.Bool
	a.through(func(r *http.Request) (*http.Response, error) {
		if down.Load() {
			return nil, errors.New("offline")
		}
		resp, err := http.DefaultTransport.RoundTrip(r)
		if err == nil && r.URL.Path == "/v1/roster" && r.Method == "POST" {
			down.Store(true)
			resp.Body.Close()
			return nil, io.ErrUnexpectedEOF
		}
		return resp, err
	})
	a.do("POST", "/api/app/joins/"+j+"/approve", code, 503, nil)
	a.through(http.DefaultTransport.RoundTrip)
	a.do("POST", "/api/app/joins/"+j+"/approve", map[string]string{"code": "1" + code["code"]}, 400, nil)
	a.do("POST", "/api/app/joins/"+j+"/approve", code, 200, nil)
	n.until("the question", func(s appState) bool { return s.Approve.Ask == "confirm" })
	n.do("POST", "/api/app/approval", map[string]string{"answer": "yes"}, 200, nil)
	n.ready()
}

// slowEnd lets go of its first event stream only a while after it was ended.
type slowEnd struct{ n atomic.Int32 }

func (h *slowEnd) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := http.DefaultTransport.RoundTrip(r)
	if err == nil && r.URL.Path == "/v1/events" && h.n.Add(1) == 1 {
		resp.Body = slowBody{resp.Body}
	}
	return resp, err
}

type slowBody struct{ io.ReadCloser }

func (b slowBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil {
		time.Sleep(700 * time.Millisecond)
	}
	return n, err
}

// Work starts over with a new connection, after a recovery for one. The old one ending
// late must not leave this device thinking it is offline.
func TestAccountStaysOnlineWhenWorkRestarts(t *testing.T) {
	srv := brokertest.NewTest(t)
	a := newDevice(t, srv, "A", "windows", true)
	h := &slowEnd{}
	a.n.a.acct.hc = &http.Client{Transport: h, Timeout: 10 * time.Second}
	a.signIn(srv, "so@example.test")
	a.ready()
	a.n.a.acct.start()
	a.until("connected again", func(s appState) bool { return s.Online && h.n.Load() == 2 })
	time.Sleep(1200 * time.Millisecond)
	if !a.state().Online {
		t.Fatal("the old connection's end counts for the new one")
	}
}
