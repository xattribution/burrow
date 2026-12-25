package main

// Large files over a line that breaks: uploads, the drive, connected Burrows and copies
// between devices go on where they stopped, also after a restart of either side.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"burrow/internal/broker"
	"burrow/internal/broker/brokertest"
	"burrow/internal/drive"
)

// badLine is a way to addr whose connections break off after a random number of bytes:
// some close, others just go silent, like a phone that changed networks.
type badLine struct {
	ln   net.Listener
	addr string
	up   atomic.Int64 // bytes that went to addr
	cuts atomic.Int64
	mean atomic.Int64 // bytes until a break, on average; 0 never breaks
	off  atomic.Bool
	rate atomic.Int64 // bytes a second on each connection; 0 is as fast as it goes

	mu    sync.Mutex
	conns map[net.Conn]bool
	rnd   *rand.Rand
}

func newBadLine(t *testing.T, addr string, mean int64) *badLine {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l := &badLine{ln: ln, addr: addr, conns: map[net.Conn]bool{}, rnd: rand.New(rand.NewSource(7))}
	l.mean.Store(mean)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go l.carry(c)
		}
	}()
	t.Cleanup(func() { ln.Close(); l.cut() })
	return l
}

// cut breaks everything that is open.
func (l *badLine) cut() {
	l.mu.Lock()
	defer l.mu.Unlock()
	for c := range l.conns {
		c.Close()
	}
}

func (l *badLine) carry(c net.Conn) {
	if l.off.Load() {
		c.Close()
		return
	}
	d, err := net.Dial("tcp", l.addr)
	if err != nil {
		c.Close()
		return
	}
	l.mu.Lock()
	l.conns[c], l.conns[d] = true, true
	left, silent := int64(1<<62), l.rnd.Intn(4) == 0
	if m := l.mean.Load(); m > 0 {
		left = l.rnd.Int63n(2 * m)
	}
	l.mu.Unlock()
	go func() { _, _ = io.Copy(c, d); c.Close() }()
	b := make([]byte, 32<<10)
	for {
		n, err := c.Read(b)
		if left -= int64(n); left < 0 {
			l.cuts.Add(1)
			if silent { // neither side hears of it
				time.Sleep(20 * time.Second)
			}
			break
		}
		l.up.Add(int64(n))
		if r := l.rate.Load(); r > 0 {
			time.Sleep(time.Duration(n) * time.Second / time.Duration(r))
		}
		if _, werr := d.Write(b[:n]); err != nil || werr != nil {
			break
		}
	}
	c.Close()
	d.Close()
	l.mu.Lock()
	delete(l.conns, c)
	delete(l.conns, d)
	l.mu.Unlock()
}

func shortStall(t *testing.T, d time.Duration) {
	was := copyStall
	copyStall = d
	t.Cleanup(func() { copyStall = was })
}

func TestUploadKeepsWhatArrived(t *testing.T) {
	e := setup(t)
	body := bytes.Repeat([]byte("0123456789abcdef"), 40000)
	var up struct {
		ID     string
		Offset int64
	}
	begin := func(name string, more map[string]any) string {
		in := map[string]any{"dir": "PROJECTS/lamp", "name": name, "size": len(body), "mtime": 1700000000123}
		for k, v := range more {
			in[k] = v
		}
		_ = json.Unmarshal(e.do("POST", "/api/uploads", in, 200), &up)
		return "/api/uploads/" + up.ID
	}
	offset := func(at string) int64 {
		_ = json.Unmarshal(e.do("GET", at, nil, 200), &up)
		return up.Offset
	}
	cutOff := func(at string, off, declared int, sent []byte) net.Conn {
		c, err := net.Dial("tcp", strings.TrimPrefix(e.srv.URL, "http://"))
		if err != nil {
			t.Fatal(err)
		}
		u, _ := url.Parse(e.srv.URL)
		cookie := ""
		for _, k := range e.c.Jar.Cookies(u) {
			cookie += k.Name + "=" + k.Value + "; "
		}
		fmt.Fprintf(c, "PUT %s?offset=%d HTTP/1.1\r\nHost: %s\r\nX-Burrow: 1\r\nCookie: %s\r\nContent-Length: %d\r\n\r\n", at, off, u.Host, cookie, declared)
		_, _ = c.Write(sent)
		time.Sleep(200 * time.Millisecond)
		return c
	}

	// silent in the middle of a piece: asking ends that connection, and its bytes count
	at := begin("a.bin", nil)
	began := time.Now()
	c := cutOff(at, 0, 300000, body[:150000])
	defer c.Close()
	if o := offset(at); o != 150000 || time.Since(began) > 5*time.Second {
		t.Fatalf("%d bytes counted after %s", o, time.Since(began))
	}
	// a newer connection takes over without asking, and is told where to go on
	c = cutOff(at, 150000, 300000, body[150000:250000])
	defer c.Close()
	if code, b := e.put(at+"?offset=150000", body[150000:]); code != 409 || !strings.Contains(string(b), `"offset":250000`) {
		t.Fatalf("%d %s", code, b)
	}
	// a server that stops writes down what it has
	c = cutOff(at, 250000, 300000, body[250000:260000])
	defer c.Close()
	e.app.stopUploads()
	if o := offset(at); o != 260000 {
		t.Fatal(o)
	}
	if code, b := e.put(at+"?offset=260000", body[260000:]); code != 200 {
		t.Fatalf("%d %s", code, b)
	}
	fin := map[string]any{"sha256": sum256(body)}
	first := e.do("POST", at+"/finish", fin, 200)
	if readFile(t, filepath.Join(e.data, "PROJECTS/lamp/a.bin")) != string(body) || !strings.Contains(string(first), sum256(body)) {
		t.Fatal("arrived damaged")
	}
	// the answer was lost: it is given again, and nothing is stored twice
	if again := e.do("POST", at+"/finish", fin, 200); !bytes.Equal(first, again) {
		t.Fatalf("%s then %s", first, again)
	}
	e.do("POST", at+"/finish", map[string]any{"sha256": sum256([]byte("x"))}, 422)
	if o := offset(at); o != int64(len(body)) {
		t.Fatal(o)
	}

	// stopped between putting the file in place and writing that down
	at = begin("b.bin", map[string]any{"conflict": "fail"})
	e.put(at+"?offset=0", body)
	dir := filepath.Join(e.data, "PROJECTS/lamp")
	if err := os.Rename(filepath.Join(dir, partName(up.ID)), filepath.Join(dir, "b.bin")); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(filepath.Join(dir, "b.bin"), time.Now(), time.UnixMilli(1700000000123))
	e.do("POST", at+"/finish", fin, 200)

	// a name that is taken costs nothing: the same bytes go in under another one
	at = begin("b.bin", map[string]any{"conflict": "fail"})
	e.put(at+"?offset=0", body)
	e.do("POST", at+"/finish", fin, 409)
	e.do("POST", at+"/finish", map[string]any{"name": "../c.bin", "conflict": "fail"}, 400)
	e.do("POST", at+"/finish", map[string]any{"name": "c.bin", "conflict": "fail"}, 200)
	if readFile(t, filepath.Join(dir, "c.bin")) != string(body) {
		t.Fatal("arrived damaged")
	}

	// a disk without room for the rest says so before it is full, and keeps what is there
	at = begin("d.bin", nil)
	e.put(at+"?offset=0", body[:1000])
	old := freeSpace
	freeSpace = func(string) (uint64, uint64, error) { return 1<<30 + 1000, 10 << 30, nil }
	code, _ := e.put(at+"?offset=1000", body[1000:])
	freeSpace = old
	if code != 507 || offset(at) != 1000 {
		t.Fatal(code, offset(at))
	}
	e.do("DELETE", at, nil, 200)

	// uploads nobody began don't use up the places
	for range uploadsOpenMax {
		begin("e.bin", nil)
	}
	e.do("POST", "/api/uploads", map[string]any{"dir": "PROJECTS/lamp", "name": "f", "size": 1}, 429)
	_, _ = e.app.st.exec(`UPDATE uploads SET updated=updated-7200`)
	begin("f", nil)
	nothingLeft2(t, dir, 1)
}

func nothingLeft2(t *testing.T, dir string, want int) {
	t.Helper()
	if m, _ := filepath.Glob(filepath.Join(dir, partPrefix+"*")); len(m) != want {
		t.Fatalf("%d unfinished files, not %d", len(m), want)
	}
}

// bigSource writes a file of size bytes that no two places of are alike, and its hash.
// bigSource writes a file of random bytes. On Windows another program puts it in its place:
// Windows doesn't fill the drive for the program that provides it, which is this one.
func bigSource(t *testing.T, p string, size int64) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		to := p
		p = filepath.Join(t.TempDir(), filepath.Base(to))
		defer func() {
			if out, err := exec.Command("cmd", "/c", "copy", "/y", p, filepath.FromSlash(to)).CombinedOutput(); err != nil {
				t.Fatal(string(out), err)
			}
			_ = os.Remove(p)
		}()
	}
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.New()
	if _, err := io.CopyN(io.MultiWriter(f, h), rand.New(rand.NewSource(size)), size); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func hashOf(p string) string {
	f, err := os.Open(p)
	if err != nil {
		return err.Error()
	}
	defer f.Close()
	h := sha256.New()
	_, _ = io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil))
}

// restart stops a device and starts it again from its folder. When it is off in between,
// while runs.
func (d *device) restart(while func()) {
	d.t.Helper()
	was := d.n
	was.close()
	if while != nil {
		while()
	}
	ctx, cancel := context.WithCancel(context.Background())
	n, err := startNode(ctx, was.a.cfg, was.a.acct.kind, true)
	if err != nil {
		d.t.Fatal(err)
	}
	d.n, d.s.a, d.s.c = n, n.a, n.a.acct
	d.t.Cleanup(func() { cancel(); n.close() })
}

// twoDevices are a laptop and a PC that shares Docs, reached over a line that breaks.
func twoDevices(t *testing.T, mean int64) (pc, laptop *device, line *badLine) {
	t.Helper()
	srv := brokertest.NewTest(t)
	const who = "ann@example.test"
	pc = newDevice(t, srv, "Study PC", "windows", true)
	line = newBadLine(t, pc.n.a.cfg.Addr, mean)
	pc.n.a.st.set("lan_url", "https://"+line.ln.Addr().String())
	pc.write("Docs/plan.txt", "the plan")
	pc.signIn(srv, who)
	pc.ready()
	pc.do("POST", "/api/app/folders", map[string]string{"path": filepath.Join(pc.dir, "Docs")}, 200, nil)
	laptop = newDevice(t, srv, "Laptop", "mac", false)
	laptop.approveOn(srv, pc, who)
	laptop.until("the PC", func(s appState) bool {
		for _, d := range s.Devices {
			if d.Name == "Study PC" && d.Online {
				return true
			}
		}
		return false
	})
	return pc, laptop, line
}

// theDrive mounts laptop's drive for real.
type theDrive struct {
	t    *testing.T
	m    drive.Mounter
	path string
	opt  drive.Options
}

func driveOf(t *testing.T, laptop *device) *theDrive {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Setenv("BURROW_DRIVE_TRACE", "1") // CI logs are all there is to go by
	}
	d := &theDrive{t: t, opt: drive.Options{Dir: filepath.Join(filepath.Dir(laptop.dir), "drive"), DeviceName: "Laptop", Path: filepath.Join(t.TempDir(), "Drive"), Log: t.Logf}}
	d.on(laptop)
	t.Cleanup(func() { d.off() })
	d.listed()
	return d
}

// listed waits until the other device's folder is there. Only at first: later a file is on
// its way, and could be over before anyone looks.
func (d *theDrive) listed() {
	d.t.Helper()
	docs := filepath.Join(d.path, "Study PC", "Docs")
	if err := soon(func() error {
		if runtime.GOOS == "windows" { // see bigSource
			out, err := exec.Command("cmd", "/c", "dir", "/b", docs).CombinedOutput()
			if err == nil && !strings.Contains(string(out), "plan.txt") {
				err = errors.New("it is empty")
			}
			d.t.Logf("dir, %s: %s %v", time.Now().Format("05.000"), bytes.TrimSpace(out), err)
			return err
		}
		_, err := os.ReadDir(docs)
		return err
	}); err != nil {
		d.t.Fatal("the other device's folder isn't in the drive: ", err)
	}
}

func (d *theDrive) on(laptop *device) {
	d.t.Helper()
	d.m = drive.NewMounter()
	if err := d.m.Available(); err != nil {
		d.t.Skip("no drive here: ", err)
	}
	p, err := d.m.Mount(context.Background(), driveFS{laptop.n.a.acct}, d.opt)
	if err != nil {
		d.t.Skip("the drive can't be mounted here: ", err)
	}
	d.path = p
}

func (d *theDrive) off() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := d.m.Close(ctx); err != nil {
		d.t.Log(err)
	}
}

// sent waits until n bytes of the file in the outbox are over there.
func (d *theDrive) sent(n int64) {
	d.t.Helper()
	began := time.Now()
	defer func() {
		d.t.Logf("%s: %d MB over there after %s", began.Format("05.000"), n>>20, time.Since(began).Round(time.Millisecond))
	}()
	if runtime.GOOS == "windows" { // a file is there first, and the drive notices it a moment later
		_ = soon(func() error {
			if len(d.m.Outbox()) == 0 {
				return errors.New("not noticed yet")
			}
			return nil
		})
	}
	if err := soon(func() error {
		o := d.m.Outbox()
		if len(o) == 0 {
			return nil
		}
		if o[0].Sent < n {
			return fmt.Errorf("only %d of %d: %+v", o[0].Sent, n, o[0])
		}
		return nil
	}); err != nil {
		d.t.Fatal(err)
	}
	if len(d.m.Outbox()) == 0 {
		d.t.Fatal("over before it was so far")
	}
}

func (d *theDrive) empty(limit time.Duration) {
	d.t.Helper()
	for end := time.Now().Add(limit); len(d.m.Outbox()) > 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			d.t.Fatalf("not sent after %s: %+v", limit, d.m.Outbox())
		}
	}
}

func bigSize(def int64) int64 {
	if mb, _ := strconv.ParseInt(os.Getenv("BURROW_TEST_BIG_MB"), 10, 64); mb > 0 {
		return mb << 20
	}
	return def
}

func TestDriveSendGoesOn(t *testing.T) {
	shortStall(t, 2*time.Second)
	pc, laptop, line := twoDevices(t, 20<<20)
	d := driveOf(t, laptop)
	line.rate.Store(40 << 20)
	size := bigSize(200 << 20)
	docs := filepath.Join(pc.dir, "Docs")
	began := time.Now()
	sum := bigSource(t, filepath.Join(d.path, "Study PC/Docs/film.mov"), size)

	d.sent(size / 8)
	pc.restart(func() { time.Sleep(500 * time.Millisecond) }) // the receiver
	d.sent(size / 4)
	d.off()                  // the sender
	line.rate.Store(1 << 20) // the drive sends from when it is on, and a Mac takes long to show it
	laptop.restart(nil)
	d.on(laptop)
	line.rate.Store(40 << 20)
	d.sent(size * 3 / 8)
	line.off.Store(true) // the way at home is gone: by relay, then back
	line.cut()
	time.Sleep(2 * time.Second)
	line.off.Store(false)
	d.empty(5 * time.Minute)

	if got := hashOf(filepath.Join(docs, "film.mov")); got != sum {
		t.Fatal("arrived damaged: ", got)
	}
	nothingLeft(t, docs)
	if m, _ := filepath.Glob(filepath.Join(docs, "*film*")); len(m) != 1 {
		t.Fatal("more than one: ", m)
	}
	t.Logf("%d MB in %s, %d broken connections, %d MB over the line that breaks", size>>20, time.Since(began).Round(100*time.Millisecond), line.cuts.Load(), line.up.Load()>>20)
	if up := line.up.Load(); up > size+size/2 {
		t.Fatalf("%d MB sent for a file of %d MB", up>>20, size>>20)
	}
}

// The other device's disk is full for real in the middle of a file.
func TestDriveSendToAFullDisk(t *testing.T) {
	pc, laptop, _ := twoDevices(t, 0)
	docs := filepath.Join(pc.dir, "Docs")
	if err := exec.Command("mount", "-t", "tmpfs", "-o", "size=24m", "tmpfs", docs).Run(); err != nil {
		t.Skip("needs root to mount a small disk")
	}
	t.Cleanup(func() { _ = exec.Command("umount", "-l", docs).Run() })
	old := freeSpace
	freeSpace = func(string) (uint64, uint64, error) { return 10 << 40, 20 << 40, nil } // it fills up unforeseen
	t.Cleanup(func() { freeSpace = old })
	d := driveOf(t, laptop)
	sum := bigSource(t, filepath.Join(d.path, "Study PC/Docs/film.mov"), 60<<20)
	var o []drive.Outgoing
	if err := soon(func() error {
		if o = d.m.Outbox(); len(o) != 1 || o[0].State != "failed" {
			return fmt.Errorf("%+v", o)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(o[0].Error, "full") || hashOf(o[0].File) != sum {
		t.Fatalf("the file isn't kept: %+v", o[0])
	}
	if _, err := os.Stat(filepath.Join(docs, "film.mov")); err == nil {
		t.Fatal("a part of it poses as the file")
	}
	var off int64
	_ = pc.n.a.st.db.QueryRow(`SELECT off FROM uploads`).Scan(&off)
	if off < 16<<20 {
		t.Fatalf("only %d bytes were kept", off)
	}
	if err := exec.Command("mount", "-o", "remount,size=100m", docs).Run(); err != nil {
		t.Fatal(err)
	}
	if err := d.m.Retry(o[0].ID); err != nil {
		t.Fatal(err)
	}
	d.empty(time.Minute)
	if got := hashOf(filepath.Join(docs, "film.mov")); got != sum {
		t.Fatal("arrived damaged: ", got)
	}
	nothingLeft(t, docs)
}

// A conflict that shows only at the end doesn't send a large file again, and what is
// thrown away leaves nothing over there.
func TestDriveSendConflict(t *testing.T) {
	pc, laptop, line := twoDevices(t, 0)
	d := driveOf(t, laptop)
	docs := filepath.Join(pc.dir, "Docs")
	const size = 48 << 20
	sum := bigSource(t, filepath.Join(d.path, "Study PC/Docs/film.mov"), size)
	line.rate.Store(40 << 20)
	d.sent(1)
	pc.write("Docs/film.mov", "someone else's")
	d.empty(time.Minute)
	if hashOf(filepath.Join(docs, "film (from Laptop).mov")) != sum || readFile(t, filepath.Join(docs, "film.mov")) != "someone else's" {
		t.Fatal("not both are there")
	}
	if up := line.up.Load(); up > size*5/4 {
		t.Fatalf("%d MB sent", up>>20)
	}
	line.mean.Store(8 << 20)
	line.cut()
	bigSource(t, filepath.Join(d.path, "Study PC/Docs/second.mov"), size)
	d.sent(1)
	line.mean.Store(0)
	for _, o := range d.m.Outbox() {
		if err := d.m.Discard(o.ID); err != nil {
			t.Fatal(err)
		}
	}
	nothingLeft(t, docs)
}

// The browser is on this NAS; the NAS restarts in the middle of a copy, each way.
func TestHostedCopyOutlivesARestart(t *testing.T) {
	shortStall(t, 2*time.Second)
	h := newHostEnv(t, "Music")
	ben := h.user("ben", true)
	b := h.browser("203.0.113.9").login(netURL, "ben")
	x, x2 := h.pc("Tower", false), h.pc("Laptop", false)
	pc, pc2 := b.addByCode(netURL, x), b.addByCode(netURL, x2)
	b.reaches(pc)
	b.reaches(pc2)
	music, docs := filepath.Join(h.cfg.DataDir, "Music"), filepath.Join(x.dir, "Docs")
	size := bigSize(96 << 20)
	_ = os.MkdirAll(filepath.Join(music, "Trip", "empty"), 0o755)
	for i := range 30 {
		h.write(fmt.Sprintf("Music/Trip/a/%d.txt", i), strings.Repeat("x", i))
	}
	sum := bigSource(t, filepath.Join(music, "Trip", "film.bin"), size)
	h.write("Music/Trip/z/last.txt", "last")

	restart := func(id string) int64 {
		t.Helper()
		c := h.acct(ben)
		var j job
		if err := soon(func() error {
			if js := c.copies.snapshot(&User{ID: c.uid}, id); len(js) == 1 {
				j = js[0]
			}
			if j.Done < size/3 {
				return fmt.Errorf("%+v", j)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if j.Ended > 0 {
			t.Fatalf("over already: %+v", j)
		}
		h.restart()
		var off int64
		var mark string
		_ = h.a.st.db.QueryRow(`SELECT mark FROM copies WHERE id=?`, id).Scan(&mark)
		var m upMark
		_ = json.Unmarshal([]byte(mark), &m)
		if off = m.Off; off < size/8 {
			t.Fatalf("only %d MB would be kept", off>>20)
		}
		return off
	}
	for _, way := range [][4]string{{"", "Music/Trip", pc, "Docs/Trip"}, {pc, "Docs/Trip", "", "Music/Back"}, {pc, "Docs/Trip", pc2, "Docs/Trip"}} {
		for _, d := range []string{way[0], way[2]} {
			if d != "" {
				b.reaches(d) // it was just restarted
			}
		}
		id := b.copyTo(200, way[0], way[1], way[2], way[3])
		kept := restart(id)
		j := b.copied(id, "done")
		if j.Files != 32 || j.FilesDone != 32 || j.Skipped != 0 || j.Done != j.Total {
			t.Fatalf("%+v", j)
		}
		t.Logf("%q to %q: %d of %d MB were there after the restart", way[0], way[2], kept>>20, size>>20)
		var n int
		if _ = h.a.st.db.QueryRow(`SELECT count(*) FROM copies`).Scan(&n); n != 0 {
			t.Fatal("still written down")
		}
	}
	for _, dir := range []string{filepath.Join(docs, "Trip"), filepath.Join(music, "Back"), filepath.Join(x2.dir, "Docs", "Trip")} {
		if hashOf(filepath.Join(dir, "film.bin")) != sum || readFile(t, filepath.Join(dir, "z/last.txt")) != "last" || len(readFile(t, filepath.Join(dir, "a/29.txt"))) != 29 {
			t.Fatal("arrived wrong in ", dir)
		}
		if _, err := os.Stat(filepath.Join(dir, "empty")); err != nil {
			t.Fatal(err)
		}
		nothingLeft(t, dir)
	}
}

// Another Burrow that is connected here, over a line that breaks, each way.
func TestRemoteBurrowOverABadLine(t *testing.T) {
	shortStall(t, 2*time.Second)
	b := setupOn(t, true)
	var tok struct{ Token string }
	_ = json.Unmarshal(b.do("POST", "/api/tokens", map[string]any{"name": "from home"}, 200), &tok)
	sum := sha256.Sum256(b.srv.Certificate().Raw)
	line := newBadLine(t, b.srv.Listener.Addr().String(), 0)
	e := setup(t)
	e.do("POST", "/api/remotes", map[string]any{"name": "Office", "kind": "burrow", "url": "https://" + line.ln.Addr().String(), "token": tok.Token, "folder": "PROJECTS", "pin": hex.EncodeToString(sum[:])}, 200)
	line.mean.Store(20 << 20)
	line.cut()
	size := bigSize(96 << 20)
	want := bigSource(t, filepath.Join(e.data, "PROJECTS/film.bin"), size)
	wait := func(id string) {
		t.Helper()
		if err := soon(func() error {
			var j job
			_ = json.Unmarshal(e.do("GET", "/api/jobs/"+id, nil, 200), &j)
			if j.State == "failed" {
				t.Fatalf("%+v", j)
			}
			if j.State != "done" {
				return errors.New(j.State)
			}
			if j.Done != j.Total {
				t.Fatalf("%+v", j)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	code, out := e.moveTo("PROJECTS/film.bin", "Office/film.bin")
	if code != 202 {
		t.Fatal(code, out)
	}
	wait(out["job"])
	if hashOf(filepath.Join(b.data, "PROJECTS/film.bin")) != want {
		t.Fatal("arrived damaged")
	}
	cuts := line.cuts.Load()
	if up := line.up.Load(); cuts == 0 || up > size+size/2 {
		t.Fatalf("%d breaks, %d MB sent", cuts, up>>20)
	}
	t.Logf("%d MB there: %d breaks, %d MB sent", size>>20, cuts, line.up.Load()>>20)
	if code, out = e.moveTo("Office/film.bin", "PROJECTS/back.bin"); code != 202 {
		t.Fatal(code, out)
	}
	line.cut()
	wait(out["job"])
	if hashOf(filepath.Join(e.data, "PROJECTS/back.bin")) != want {
		t.Fatal("came back damaged")
	}

	// what can't be finished leaves nothing over there
	old := freeSpace
	var asked atomic.Int64
	freeSpace = func(dir string) (uint64, uint64, error) {
		if strings.HasPrefix(dir, b.data) && asked.Add(1) > 3 {
			return 1 << 30, 10 << 30, nil
		}
		return 10 << 40, 20 << 40, nil
	}
	if code, out = e.moveTo("PROJECTS/back.bin", "Office/full.bin"); code != 202 {
		t.Fatal(code, out)
	}
	if err := soon(func() error {
		var j job
		if _ = json.Unmarshal(e.do("GET", "/api/jobs/"+out["job"], nil, 200), &j); j.State != "failed" {
			return errors.New(j.State)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	freeSpace = old
	nothingLeft(t, b.data)
	if hashOf(filepath.Join(e.data, "PROJECTS/back.bin")) != want {
		t.Fatal("the original is gone")
	}

	// an upload in the browser to it: the last step is asked for again, over there it goes on
	var up struct{ ID string }
	body := bytes.Repeat([]byte("0123456789abcdef"), 1<<20)
	_ = json.Unmarshal(e.do("POST", "/api/uploads", map[string]any{"dir": "Office", "name": "up.bin", "size": len(body)}, 200), &up)
	e.put("/api/uploads/"+up.ID+"?offset=0", body)
	fin := e.do("POST", "/api/uploads/"+up.ID+"/finish", map[string]any{}, 200)
	if again := e.do("POST", "/api/uploads/"+up.ID+"/finish", map[string]any{}, 200); !bytes.Equal(fin, again) {
		t.Fatalf("%s then %s", fin, again)
	}
	if readFile(t, filepath.Join(b.data, "PROJECTS/up.bin")) != string(body) {
		t.Fatal("arrived damaged")
	}
	nothingLeft(t, b.data)
	nothingLeft(t, e.data)
}

// A proxy that takes no large requests makes the pieces smaller.
func TestPiecesFitTheProxy(t *testing.T) {
	b := setup(t)
	const most = 1 << 20
	var refused atomic.Int64
	px := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength > most {
			refused.Add(1)
			http.Error(w, "too large", http.StatusRequestEntityTooLarge)
			return
		}
		req, _ := http.NewRequest(r.Method, b.srv.URL+r.URL.RequestURI(), r.Body)
		req.Header, req.ContentLength = r.Header, r.ContentLength
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			http.Error(w, "away", http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	})}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = px.Serve(ln) }()
	defer px.Close()
	var tok struct{ Token string }
	_ = json.Unmarshal(b.do("POST", "/api/tokens", map[string]any{"name": "x"}, 200), &tok)
	fs := &burrowFS{base: "http://" + ln.Addr().String(), token: tok.Token, folder: "PROJECTS", hc: &http.Client{}}
	body := make([]byte, 9<<20+5)
	_, _ = rand.New(rand.NewSource(1)).Read(body)
	if err := fs.Put("lamp/large.bin", bytes.NewReader(body), int64(len(body)), time.UnixMilli(1700000000123)); err != nil {
		t.Fatal(err)
	}
	if n := refused.Load(); n == 0 || n > 4 || readFile(t, filepath.Join(b.data, "PROJECTS/lamp/large.bin")) != string(body) {
		t.Fatal("refused ", n)
	}
	if err := fs.Put("lamp/large.bin", bytes.NewReader(body), int64(len(body)), time.Now()); !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
}

// A small file in one request does what the three do, with the same checks.
func TestUploadWhole(t *testing.T) {
	e := setup(t)
	put := func(name, body, sum string, more url.Values, want int) upDone {
		t.Helper()
		q := url.Values{"dir": {"DOCS"}, "name": {name}, "size": {fmt.Sprint(len(body))}, "mtime": {"1500000000000"}, "sha256": {sum}, "conflict": {"fail"}, "expect_size": {"-1"}, "expect_mtime": {"-1"}}
		for k, v := range more {
			q[k] = v
		}
		code, b := e.put("/api/uploads?"+q.Encode(), []byte(body))
		if code != want {
			t.Fatal(name, code, string(b))
		}
		var d upDone
		_ = json.Unmarshal(b, &d)
		return d
	}
	docs := filepath.Join(e.app.cfg.DataDir, "DOCS")
	for _, body := range []string{"hello", ""} {
		n := fmt.Sprintf("n%d.txt", len(body))
		if d := put(n, body, sha(body), nil, 200); d.Name != n || d.SHA256 != sha(body) || d.Mtime != 1500000000000 {
			t.Fatalf("%+v", d)
		}
		if readFile(t, filepath.Join(docs, n)) != body {
			t.Fatal("arrived wrong")
		}
	}
	put("n5.txt", "other", sha("other"), nil, 409)
	if d := put("n5.txt", "other", sha("other"), url.Values{"conflict": {"rename"}}, 200); d.Name != "n5 (2).txt" {
		t.Fatalf("%+v", d)
	}
	put("bad.txt", "other", sha("hello"), nil, 422)
	put("bad.txt", "other", "", nil, 400)
	put("../bad.txt", "other", sha("other"), nil, 400)
	put("bad.txt", "other", sha("other"), url.Values{"size": {"6"}}, 400)
	put("bad.txt", "other", sha("other"), url.Values{"dir": {"NOPE"}}, 404)
	if _, err := os.Stat(filepath.Join(docs, "bad.txt")); err == nil {
		t.Fatal("it is there")
	}
	nothingLeft(t, docs)
	var n int
	if _ = e.app.st.db.QueryRow(`SELECT count(*) FROM uploads WHERE done=''`).Scan(&n); n != 0 {
		t.Fatal(n, "still under way")
	}
}

// More requests than the Connect server takes from one device: they wait, and nobody
// throws away the session all of them share.
func TestSmallFilesThroughABusyServer(t *testing.T) {
	srv := brokertest.NewTest(t, func(c *broker.Config) { c.Limits.RelayRate, c.Limits.RelayBurst = 40, 60 })
	a := newDevice(t, srv, "A", "windows", false)
	a.write("Docs/a.txt", "a")
	a.do("POST", "/api/app/folders", map[string]string{"path": filepath.Join(a.dir, "Docs")}, 200, nil)
	a.signIn(srv, "ann@example.test")
	a.ready()
	b := newDevice(t, srv, "B", "linux", false)
	b.approveOn(srv, a, "ann@example.test")
	c, id := b.n.a.acct, a.id()
	pe, err := c.peer(id)
	if err != nil {
		t.Fatal(err)
	}
	if err := pe.json(t.Context(), "GET", "/api/jobs", nil, nil); err != nil {
		t.Fatal(err)
	}
	pe.mu.Lock()
	was := pe.sess
	pe.mu.Unlock()
	var wg sync.WaitGroup
	next := make(chan int, 200)
	for i := range 200 {
		next <- i
	}
	close(next)
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				body := strings.Repeat("x", i)
				src := &upSource{mark: upMark{Size: int64(i), Mtime: 1500000000000}, open: func(off int64) (io.Reader, error) { return strings.NewReader(body[off:]), nil }}
				if _, err := sendUp(t.Context(), driveWire{c, id}, src, upTo{Dir: "Docs", Name: fmt.Sprintf("%d.txt", i), Conflict: "fail", ExpectSize: -1, ExpectMtime: -1}); err != nil {
					t.Error(i, err)
				}
			}
		}()
	}
	wg.Wait()
	for i := range 200 {
		if len(readFile(t, filepath.Join(a.dir, "Docs", fmt.Sprintf("%d.txt", i)))) != i {
			t.Fatal(i, "arrived wrong")
		}
	}
	pe.mu.Lock()
	defer pe.mu.Unlock()
	if pe.sess != was {
		t.Fatal("the session was thrown away")
	}
}

// The server was away for long, so the next look would be in a minute or more. Who needs
// it cuts that short, but not again and again.
func TestHurry(t *testing.T) {
	c := &acct{relisten: make(chan struct{}, 1), devices: map[string]*acctDevice{}, peers: map[string]*peer{}}
	began := time.Now()
	go func() { time.Sleep(50 * time.Millisecond); driveFS{c}.Online("Laptop/Docs/a.txt") }()
	if !sleepOr(t.Context(), time.Minute, c.relisten) || time.Since(began) > 10*time.Second {
		t.Fatal("it slept on")
	}
	c.hurry()
	c.mu.Lock()
	c.online, c.hurried = true, time.Time{}
	c.mu.Unlock()
	c.hurry()
	select {
	case <-c.relisten:
		t.Fatal("too soon, or it is there")
	default:
	}
}

// A connection to the server that died without a word: the next call has to notice, and
// not wait on it with all others.
func TestServerConnectionDiesSilently(t *testing.T) {
	was := serverTransport
	defer func() { serverTransport = was }()
	tr := was.(*http.Transport).Clone()
	if tr.HTTP2.SendPingTimeout == 0 || tr.HTTP2.PingTimeout == 0 {
		t.Fatal("nobody would notice")
	}
	tr.HTTP2 = &http.HTTP2Config{SendPingTimeout: 300 * time.Millisecond, PingTimeout: 300 * time.Millisecond}
	serverTransport = tr
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, r.Proto) }))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()
	tr.TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var dead atomic.Bool
	n := atomic.Int32{}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			first := n.Add(1) == 1
			up, err := net.Dial("tcp", srv.Listener.Addr().String())
			if err != nil {
				return
			}
			pass := func(to, from net.Conn) {
				b := make([]byte, 4096)
				for {
					k, err := from.Read(b)
					if err != nil {
						return
					}
					if !first || !dead.Load() { // else it is swallowed
						_, _ = to.Write(b[:k])
					}
				}
			}
			go pass(up, c)
			go pass(c, up)
		}
	}()
	hc := &http.Client{Transport: serverTransport, Timeout: 3 * time.Second}
	get := func() (string, error) {
		resp, err := hc.Get("https://" + ln.Addr().String())
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		return string(b), err
	}
	if s, err := get(); err != nil || s != "HTTP/2.0" {
		t.Fatal(s, err)
	}
	dead.Store(true)
	for end := time.Now().Add(8 * time.Second); ; {
		if _, err := get(); err == nil {
			break
		} else if time.Now().After(end) {
			t.Fatal(err)
		}
	}
	if n.Load() < 2 {
		t.Fatal("it never tried another connection")
	}
}
