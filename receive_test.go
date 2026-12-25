package main

// Sending with a code: over this server's own address, through a Connect server and
// directly; cut off, paused, stopped and turned off; and what a code doesn't allow.

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"burrow/internal/broker"
	"burrow/internal/broker/brokertest"
	"burrow/internal/channel"
	"burrow/internal/receive"
	"burrow/internal/send"
)

// things makes a folder with all sorts of files to send.
func things(t *testing.T, small int, large ...int) string {
	t.Helper()
	d := filepath.Join(t.TempDir(), "Trip")
	put := func(rel string, n int) {
		p := filepath.Join(d, rel)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		b := make([]byte, n)
		_, _ = rand.Read(b)
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for i := range small {
		put(fmt.Sprintf("notes/%d/n%d.txt", i%7, i), i%3000)
	}
	for i, n := range large {
		put(fmt.Sprintf("video %d.mov", i), n)
	}
	return d
}

func sameTree(t *testing.T, want, got string) {
	t.Helper()
	n := 0
	err := filepath.WalkDir(want, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		n++
		rel, _ := filepath.Rel(want, p)
		a, _ := os.ReadFile(p)
		b, err := os.ReadFile(filepath.Join(got, rel))
		if err != nil || !bytes.Equal(a, b) {
			t.Fatalf("%s: %v, %d and %d bytes", rel, err, len(a), len(b))
		}
		x, _ := os.Stat(p)
		y, _ := os.Stat(filepath.Join(got, rel))
		if x.ModTime().UnixMilli() != y.ModTime().UnixMilli() {
			t.Fatalf("%s: times differ", rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	m := 0
	_ = filepath.WalkDir(got, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			m++
		}
		return nil
	})
	if n != m {
		t.Fatalf("%d files became %d", n, m)
	}
}

func parse(t *testing.T, s string) receive.Code {
	t.Helper()
	c, err := receive.ParseCode(s)
	if err != nil {
		t.Fatal(s, err)
	}
	return c
}

func sendAll(t *testing.T, code receive.Code, paths ...string) (*send.Sender, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	s := send.New(code, paths, "Bo\x07b")
	err := s.Run(ctx)
	return s, err
}

type views struct{ Receives []receiveView }

func (v views) one(t *testing.T, id string) (receiveView, transfer) {
	t.Helper()
	for _, r := range v.Receives {
		if r.ID == id {
			if len(r.Transfers) == 0 {
				return r, transfer{}
			}
			return r, r.Transfers[0]
		}
	}
	t.Fatal("not listed")
	return receiveView{}, transfer{}
}

// ownServer is a Burrow without an account, reached at its own address.
func ownServer(t *testing.T) (*tenv, string, func(in map[string]any) Share, func() views) {
	e := setup(t)
	te := startTLS(t, e.app.publicRoutes(), t.TempDir(), false)
	base := te.url
	e.app.st.set("public_url", base)
	dir := filepath.Join(e.app.cfg.DataDir, "DOCS", "in")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return e, dir, func(in map[string]any) Share {
			m := map[string]any{"mode": "receive", "path": "DOCS/in"}
			for k, v := range in {
				m[k] = v
			}
			var s Share
			_ = json.Unmarshal(e.do("POST", "/api/shares", m, 200), &s)
			return s
		}, func() (v views) {
			_ = json.Unmarshal(e.do("GET", "/api/receives", nil, 200), &v)
			return
		}
}

func TestReceiveOnOwnServer(t *testing.T) {
	e, dir, make1, list := ownServer(t)
	sh := make1(map[string]any{"label": "Movies"})
	code := parse(t, sh.Code)
	if c := parse(t, sh.URL); c.Handle() != code.Handle() || c.Server != code.Server || code.Server == "" || sh.Reach != "address" {
		t.Fatal(sh.Code, sh.URL, sh.Reach)
	}
	src := things(t, 300, 9<<20, 2<<20, 2<<20+1, 0)
	if err := os.MkdirAll(filepath.Join(dir, "Trip"), 0o755); err != nil { // the name is taken
		t.Fatal(err)
	}
	s, err := sendAll(t, code, src)
	if p := s.Progress(); err != nil || p.FilesDone != 304 || p.FailedCount != 0 || p.BytesDone != p.Bytes || p.To != "Movies" {
		t.Fatalf("%v %+v", err, p)
	}
	sameTree(t, src, filepath.Join(dir, "Trip (2)"))
	r, tr := list().one(t, sh.ID)
	if tr.State != "done" || tr.Who != "Bo b" || tr.FilesDone != 304 || tr.BytesDone != s.Progress().Bytes || len(tr.Saved) != 1 || tr.Saved[0] != "Trip (2)" || r.Received != 304 {
		t.Fatalf("%+v %+v", r, tr)
	}

	// the same again is only looked at, and one new file goes next to the others
	if err := os.WriteFile(filepath.Join(src, "late.txt"), []byte("late"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err = sendAll(t, code, src)
	if p := s.Progress(); err != nil || p.Before != p.Bytes-4 {
		t.Fatalf("%v %+v", err, p)
	}
	sameTree(t, src, filepath.Join(dir, "Trip (2)"))
	if v, _ := list().one(t, sh.ID); len(v.Transfers) != 1 {
		t.Fatal("the same transfer is listed twice")
	}

	// what was thrown away comes again when it is sent again
	if err := os.RemoveAll(filepath.Join(dir, "Trip (2)")); err != nil {
		t.Fatal(err)
	}
	if s, err = sendAll(t, code, src); err != nil || s.Progress().Before != 0 {
		t.Fatalf("%v %+v", err, s.Progress())
	}

	// turned off
	e.do("PATCH", "/api/shares/"+sh.ID, map[string]any{"revoked": true}, 200)
	var fa *send.Fatal
	if _, err = sendAll(t, code, src); !errors.As(err, &fa) || !strings.Contains(err.Error(), "turned off") {
		t.Fatal(err)
	}
	e.do("DELETE", "/api/shares/"+sh.ID, nil, 200)
	if _, err = sendAll(t, code, src); !errors.As(err, &fa) {
		t.Fatal(err)
	}
	// a code with the right server and another secret
	if _, err = sendAll(t, receive.Code{Secret: receive.NewSecret(), Server: code.Server}, src); !errors.As(err, &fa) {
		t.Fatal(err)
	}
}

func TestReceiveLimits(t *testing.T) {
	_, dir, make1, list := ownServer(t)
	sh := make1(map[string]any{"max_bytes": 5 << 20})
	src := things(t, 10, 6<<20)
	_, err := sendAll(t, parse(t, sh.Code), src)
	var fa *send.Fatal
	if !errors.As(err, &fa) || !strings.Contains(err.Error(), "as much as it may") {
		t.Fatal(err)
	}
	if _, tr := list().one(t, sh.ID); tr.State != "left" {
		t.Fatalf("%+v", tr)
	}
	if _, err := os.Stat(filepath.Join(dir, "Trip", "video 0.mov")); err == nil {
		t.Fatal("over the limit and there")
	}
}

// raw makes requests the sending program wouldn't.
type raw struct {
	t    *testing.T
	base string
	s    *channel.Session
	n    uint64
	as   string // its transfer
}

func dialRaw(t *testing.T, c receive.Code) *raw {
	t.Helper()
	x := &raw{t: t, base: c.Server + "/send/" + c.Handle()}
	s, code, err := channel.Hello(c.ID(), c.Key(), func(b []byte) (int, []byte, error) { return x.post("/hello", b) })
	if err != nil || code != 200 {
		t.Fatal(code, err)
	}
	x.s = s
	x.start(send16())
	return x
}

func send16() string { b := make([]byte, 8); _, _ = rand.Read(b); return fmt.Sprintf("%x", b) }

// start says who is sending, which has to come first.
func (x *raw) start(as string) {
	x.t.Helper()
	x.as = as
	if code, out := x.json("beat", receive.BeatIn{Who: "raw", State: receive.Sending}); code != 200 {
		x.t.Fatal(code, out)
	}
}

func (x *raw) json(what string, in any) (int, string) {
	x.t.Helper()
	b, _ := json.Marshal(in)
	return x.do("POST", what, b)
}

func (x *raw) post(path string, b []byte) (int, []byte, error) {
	resp, err := insecure.Post(x.base+path, "", bytes.NewReader(b))
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	return resp.StatusCode, out, err
}

func (x *raw) do(method, what string, body []byte) (int, string) {
	x.t.Helper()
	if x.as != "" {
		what += map[bool]string{true: "&t=", false: "?t="}[strings.Contains(what, "?")] + x.as
	}
	var code int
	var out []byte
	var err error
	for range 5 { // an answer to a request that isn't read to its end can get lost
		x.n++
		var b bytes.Buffer
		_ = x.s.Request(&b, x.n, map[string]any{"m": method, "u": "/api/" + what, "l": len(body)}, func(w io.Writer) error { _, err := w.Write(body); return err })
		if code, out, err = x.post("/x", b.Bytes()); err == nil {
			break
		}
	}
	if err != nil || code != 200 {
		return code, string(out)
	}
	c, _, rd, err := x.s.Reply(bytes.NewReader(out), x.n)
	if err != nil {
		x.t.Fatal(err)
	}
	o, _ := io.ReadAll(rd)
	return c, string(o)
}

func (x *raw) pack(name, body string) (int, string) {
	h, _ := json.Marshal(receive.PackHead{File: receive.File{Path: name, Size: int64(len(body)), Mtime: 1}, Sum: sha(body)})
	var b bytes.Buffer
	_ = channel.WriteFrame(&b, h)
	b.WriteString(body)
	return x.do("POST", "pack", b.Bytes())
}

func TestReceiveOnlyAdds(t *testing.T) {
	e, dir, make1, _ := ownServer(t)
	sh := make1(nil)
	c := parse(t, sh.Code)
	x := dialRaw(t, c)
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"../out.txt", "/etc/x", "a/../../out.txt", "", ".", "a//b", "..", "x/./y"} {
		if code, out := x.pack(p, "x"); code != 200 || !strings.Contains(out, `"err"`) {
			t.Errorf("%q: %d %s", p, code, out)
		}
	}
	if code, out := x.pack("a.txt", "theirs"); code != 200 || strings.Contains(out, "err") {
		t.Fatal(code, out)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(b) != "mine" {
		t.Fatal("overwritten")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a (2).txt")); string(b) != "theirs" {
		t.Fatal("not there")
	}
	// a link inside the folder leads nowhere
	out := t.TempDir()
	if err := os.Symlink(out, filepath.Join(dir, "exit")); err == nil {
		x.pack("exit/f.txt", "x")
		if es, _ := os.ReadDir(out); len(es) > 0 {
			t.Fatal("followed a link out of the folder")
		}
	}
	// nothing to read or list, with the session or without
	for _, m := range []string{"GET ls?path=", "GET raw?path=DOCS/in/a.txt", "GET shares", "GET beat", "DELETE put", "GET receives"} {
		method, what, _ := strings.Cut(m, " ")
		if code, _ := x.do(method, what, nil); code != 404 {
			t.Errorf("%s: %d", m, code)
		}
	}
	h, _ := json.Marshal(receive.PackHead{File: receive.File{Path: "b.txt", Size: 1, Mtime: 1}, Sum: sha("other")})
	var bad bytes.Buffer
	_ = channel.WriteFrame(&bad, h)
	bad.WriteString("x")
	if code, _ := x.do("POST", "pack", bad.Bytes()); code != 422 {
		t.Error("damaged:", code)
	}
	req := func(page string) int {
		r, _ := http.NewRequest("POST", x.base+"/check", strings.NewReader(`{"files":[]}`))
		r.Header.Set("X-Burrow-Code", page)
		resp, err := insecure.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if a, b := req(c.PageKey()), req("x"); a != 200 || b != 401 {
		t.Error("page:", a, b)
	}
	// another code's session doesn't open this one
	x.base = parse(t, make1(nil).URL).Server + "/send/" + parse(t, make1(nil).URL).Handle()
	if code, _ := x.do("POST", "check", []byte(`{"files":[]}`)); code != 401 {
		t.Error("session of another code:", code)
	}
	if resp, err := insecure.Get(c.Server + "/s/" + sh.ID); err != nil || resp.StatusCode != 404 {
		t.Error("a page for a code")
	}
	_ = e
}

var insecure = &http.Client{Transport: pinnedAny(), Timeout: 20 * time.Second}

// bumpy is a line that breaks after some bytes, again and again.
func bumpy(t *testing.T, to string, every int64) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				d, err := net.Dial("tcp", to)
				if err != nil {
					c.Close()
					return
				}
				go func() { _, _ = io.Copy(c, d); c.Close() }()
				_, _ = io.CopyN(d, c, every)
				c.Close()
				d.Close()
			}()
		}
	}()
	return ln.Addr().String()
}

func TestReceiveOnABadLine(t *testing.T) {
	e, dir, make1, list := ownServer(t)
	sh := make1(nil)
	u, _ := url.Parse(e.app.st.get("public_url"))
	code := parse(t, sh.Code)
	code.Server = "https://" + bumpy(t, u.Host, 7<<20)
	src := things(t, 500, 40<<20, 5<<20)
	s, err := sendAll(t, code, src)
	if p := s.Progress(); err != nil || p.FailedCount != 0 || p.FilesDone != 502 || p.BytesDone != p.Bytes {
		t.Fatalf("%v %+v", err, p)
	}
	sameTree(t, src, filepath.Join(dir, "Trip"))
	if _, tr := list().one(t, sh.ID); tr.State != "done" {
		t.Fatalf("%+v", tr)
	}
	left, _ := filepath.Glob(filepath.Join(dir, ".*"))
	if len(left) > 0 {
		t.Fatal(left)
	}
}

func TestReceivePauseStopChange(t *testing.T) {
	e, dir, make1, list := ownServer(t)
	sh := make1(nil)
	src := things(t, 0, 60<<20, 20<<20)
	s := send.New(parse(t, sh.Code), []string{src}, "Ann")
	s.Pause(true)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	time.Sleep(300 * time.Millisecond)
	if p := s.Progress(); p.BytesDone != 0 {
		t.Fatalf("%+v", p)
	}
	s.Pause(false)
	var tr transfer
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s: %+v %+v", what, tr, s.Progress())
			}
		}
	}
	act := func(a string, want int) {
		t.Helper()
		e.do("POST", "/api/receives/"+sh.ID+"/transfers/"+tr.ID, map[string]string{"action": a}, want)
	}
	until("listed", func() bool { _, tr = list().one(t, sh.ID); return tr.ID != "" })
	act("pause", 200)
	if s.Progress().Phase != send.Done { // it may have been faster
		until("paused there", func() bool { p := s.Progress(); return p.Paused == "there" || p.Phase == send.Done })
	}
	act("resume", 200)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	sameTree(t, src, filepath.Join(dir, "Trip"))
	act("stop", 200)
	src2 := filepath.Join(src, "more.txt")
	if err := os.WriteFile(src2, []byte("more"), 0o644); err != nil {
		t.Fatal(err)
	}
	var fa *send.Fatal
	if _, err := sendAll(t, parse(t, sh.Code), src); !errors.As(err, &fa) || !strings.Contains(err.Error(), "stopped") {
		t.Fatal(err)
	}
	if _, tr = list().one(t, sh.ID); tr.State != "stopped" {
		t.Fatalf("%+v", tr)
	}
	act("forget", 200)
	act("forget", 404)
}

// A file that is written to while it is being sent arrives as one version, not a mix.
func TestReceiveChangingFile(t *testing.T) {
	_, dir, make1, _ := ownServer(t)
	src := filepath.Join(t.TempDir(), "disk.img")
	n := 48 << 20
	if err := os.WriteFile(src, bytes.Repeat([]byte("a"), n), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	_ = os.Chtimes(src, old, old)
	var once sync.WaitGroup
	once.Add(1)
	s := send.New(parse(t, make1(nil).Code), []string{src}, "Ann")
	go func() {
		defer once.Done()
		for s.Progress().BytesDone == 0 && s.Progress().Phase != send.Done {
			time.Sleep(time.Millisecond)
		}
		_ = os.WriteFile(src, bytes.Repeat([]byte("b"), n+5), 0o644)
	}()
	if err := s.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	once.Wait()
	b, err := os.ReadFile(filepath.Join(dir, "disk.img"))
	if err != nil {
		t.Fatal(err)
	}
	if a := bytes.Count(b, []byte("a")); a != 0 && a != len(b) {
		t.Fatalf("a mix: %d of %d", a, len(b))
	}
}

func TestReceiveThroughConnect(t *testing.T) {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	for _, punched := range []bool{false, true} {
		t.Run(map[bool]string{false: "relayed", true: "direct"}[punched], func(t *testing.T) {
			srv := brokertest.NewTest(t, func(c *broker.Config) {
				if punched {
					c.STUN = []string{pc.LocalAddr().String()}
				}
			})
			if punched {
				go srv.ServeSTUN(t.Context(), pc)
			}
			pc1 := newDevice(t, srv, "PC", "windows", false)
			pc1.signIn(srv, "ann@example.test")
			pc1.ready()
			in := pc1.write("Inbox/hello.txt", "x")
			pc1.do("POST", "/api/app/folders", map[string]string{"path": filepath.Dir(in)}, 200, nil)
			until := func(what string, ok func() bool) {
				t.Helper()
				for end := time.Now().Add(20 * time.Second); !ok(); time.Sleep(50 * time.Millisecond) {
					if time.Now().After(end) {
						t.Fatal(what)
					}
				}
			}
			until("tunnel", func() bool { return pc1.n.a.acct.isTunneled() })
			nas := newDevice(t, srv, "NAS", "nas", false)
			nas.approveOn(srv, pc1, "ann@example.test")
			nas.ready()
			var sh Share
			until("a folder", func() bool {
				code, b, _ := nas.req("POST", "/api/peer/"+pc1.id()+"/api/shares", map[string]any{"mode": "receive", "path": "Inbox"})
				_ = json.Unmarshal(b, &sh)
				return code == 200
			})
			if sh.Reach != "connect" {
				t.Fatalf("%+v", sh)
			}
			code := parse(t, sh.Code)
			if code.Server != srv.URL {
				t.Fatal(code.Server)
			}
			src := things(t, 200, 30<<20)
			s := send.New(code, []string{src}, "Bob")
			if punched { // long enough to find the way
				s.Pause(true)
				go func() { time.Sleep(3 * time.Second); s.Pause(false) }()
			}
			err := s.Run(t.Context())
			if p := s.Progress(); err != nil || p.FilesDone != 201 || p.Link != map[bool]string{false: send.Relay, true: send.Direct}[punched] && !(punched && p.Link == send.Home) {
				t.Fatalf("%v %+v", err, p)
			}
			sameTree(t, src, filepath.Join(filepath.Dir(in), "Trip"))
			var v views
			nas.do("GET", "/api/peer/"+pc1.id()+"/api/receives", nil, 200, &v)
			if _, tr := v.one(t, sh.ID); tr.State != "done" || tr.Who != "Bob" {
				t.Fatalf("%+v", tr)
			}
			// the Connect server has seen a handle and sealed bytes; anything else it refuses
			for p, want := range map[string]int{"/send/" + code.Handle() + "/check": 404, "/send/" + strings.Repeat("0", 32) + "/hello": 404, "/send/" + code.Handle() + "/x": 400} {
				if resp, err := http.Post(srv.URL+p, "", strings.NewReader("{}")); err != nil || resp.StatusCode != want {
					t.Error(p, err, resp.StatusCode)
				}
			}
			resp, err := http.Get(srv.URL + "/send/" + code.Handle())
			b, _ := io.ReadAll(resp.Body)
			if err != nil || resp.StatusCode != 200 || !strings.Contains(string(b), "."+brokertest.LinksDomain+"/send") {
				t.Fatal(err, string(b))
			}
			// turned off: the device itself says so, also after the server forgot everything
			pc1.do("PATCH", "/api/peer/this/api/shares/"+sh.ID, map[string]any{"revoked": true}, 200, nil)
			var fa *send.Fatal
			if _, err = sendAll(t, code, src); !errors.As(err, &fa) || !strings.Contains(err.Error(), "turned off") {
				t.Fatal(err)
			}
		})
	}
}

func (c *acct) isTunneled() bool { c.mu.Lock(); defer c.mu.Unlock(); return c.tunneled }

func pinnedAny() *http.Transport {
	return &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}
}

func TestAppSendsAndReceives(t *testing.T) {
	srv := brokertest.NewTest(t)
	a, b := newDevice(t, srv, "Desk", "mac", true), newDevice(t, srv, "Laptop", "windows", true)
	a.signIn(srv, "ann@example.test")
	a.ready()
	a.do("POST", "/api/app/folders", map[string]string{"path": filepath.Dir(a.write("In/x", "x"))}, 200, nil)
	for end := time.Now().Add(20 * time.Second); !a.n.a.acct.isTunneled(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("no tunnel")
		}
	}
	var sh Share
	a.do("POST", "/api/peer/this/api/shares", map[string]any{"mode": "receive", "path": "In"}, 200, &sh)
	src := things(t, 30, 3<<20)

	// b isn't on any account; anyone with the app can send
	b.do("POST", "/api/app/sends", map[string]any{"code": "BS-1", "paths": []string{src}}, 400, nil)
	b.do("POST", "/api/app/sends", map[string]any{"code": sh.Code, "paths": []string{}}, 400, nil)
	b.do("POST", "/api/app/sends", map[string]any{"code": sh.Code, "paths": []string{"x"}}, 400, nil)
	b.do("POST", "/api/app/sends", map[string]any{"code": sh.Code, "paths": []string{src + "x"}}, 400, nil)
	var v sendView
	b.do("POST", "/api/app/sends", map[string]any{"code": sh.URL, "paths": []string{src}}, 200, &v)
	if v.Names[0] != "Trip" || v.Who != "Laptop" {
		t.Fatalf("%+v", v)
	}
	ended := func() sendView {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			var l struct{ Sends []sendView }
			if b.do("GET", "/api/app/sends", nil, 200, &l); len(l.Sends) == 1 && l.Sends[0].Ended > 0 {
				return l.Sends[0]
			}
			if time.Now().After(end) {
				t.Fatalf("%+v", l)
			}
		}
	}
	if x := ended(); x.Phase != send.Done || x.FilesDone != 31 || x.Error != "" {
		t.Fatalf("%+v", x)
	}
	sameTree(t, src, filepath.Join(a.dir, "In", "Trip"))
	if kept := b.n.a.st.get("sends"); strings.Contains(kept, "BS-") || !strings.Contains(kept, "Trip") {
		t.Fatal("the code is kept: " + kept)
	}
	b.do("POST", "/api/app/sends/"+v.ID, map[string]string{"action": "retry"}, 409, nil)
	var l struct {
		Receives []struct {
			Device string
			receiveView
		}
		Missing []string
	}
	a.do("GET", "/api/app/receives", nil, 200, &l)
	if len(l.Receives) != 1 || l.Receives[0].Device != a.id() || l.Receives[0].Transfers[0].State != "done" || l.Receives[0].Transfers[0].Who != "Laptop" {
		t.Fatalf("%+v", l)
	}
	a.do("POST", "/api/app/show", map[string]string{"receive": "nope"}, 404, nil)

	// what wasn't finished goes on after a restart
	if err := os.WriteFile(filepath.Join(src, "new"), []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	b.s.sends.mu.Lock()
	b.s.sends.all[0].Ended, b.s.sends.all[0].Code = 0, sh.Code // it is forgotten when all is sent
	b.s.saveSendsLocked()
	b.s.sends.mu.Unlock()
	b.s.sends.all, b.s.sends.seen = nil, false
	b.s.goOn()
	if x := ended(); x.Phase != send.Done || x.FilesDone != 32 {
		t.Fatalf("%+v", x)
	}
	b.do("POST", "/api/app/sends/"+v.ID, map[string]string{"action": "pause"}, 409, nil)
	b.do("POST", "/api/app/sends/"+v.ID, map[string]string{"action": "forget"}, 200, nil)
	b.do("POST", "/api/app/sends/"+v.ID, map[string]string{"action": "forget"}, 404, nil)

	var br struct{ Files []struct{ Name, Path string } }
	b.do("GET", "/api/app/browse?files=1&path="+url.QueryEscape(src), nil, 200, &br)
	if len(br.Files) != 2 || br.Files[0].Name != "new" {
		t.Fatalf("%+v", br)
	}
	b.s.stopSends()
}
