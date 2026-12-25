package main

// What must not happen when several files, or several people, meet under one code, and
// what someone who has a code may not do with it.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"burrow/internal/channel"
	"burrow/internal/direct"
	"burrow/internal/receive"
	"burrow/internal/send"
)

func fill(t *testing.T, p string, b byte, n int) string {
	t.Helper()
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, bytes.Repeat([]byte{b}, n), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// wholes reads the files in dir, each of which must have one byte all over, and returns
// how many there are of each byte and size.
func wholes(t *testing.T, dir string) map[string]int {
	t.Helper()
	out := map[string]int{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if strings.HasPrefix(d.Name(), ".burrow") || len(b) == 0 || bytes.Count(b, b[:1]) != len(b) {
			t.Errorf("%s is unfinished or a mix", p)
			return nil
		}
		out[fmt.Sprintf("%c%d", b[0], len(b))]++
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestReceiveSameNameFromOneSender(t *testing.T) {
	_, dir, make1, _ := ownServer(t)
	d, n := t.TempDir(), 12<<20
	paths := []string{fill(t, filepath.Join(d, "card1/video.mov"), 'a', n), fill(t, filepath.Join(d, "card2/video.mov"), 'b', n+1),
		fill(t, filepath.Join(d, "x/1/DCIM/a.jpg"), 'c', 100), fill(t, filepath.Join(d, "x/2/DCIM/a.jpg"), 'd', 101)}
	paths[2], paths[3] = filepath.Dir(paths[2]), filepath.Dir(paths[3])
	code := parse(t, make1(nil).Code)
	for range 2 { // the second time nothing is sent
		s, err := sendAll(t, code, append(paths, paths[0])...)
		if p := s.Progress(); err != nil || p.FilesDone != 4 || p.Files != 4 || p.FailedCount != 0 || p.BytesDone != p.Bytes {
			t.Fatalf("%v %+v", err, p)
		}
	}
	got := wholes(t, dir)
	if len(got) != 4 || got[fmt.Sprint("a", n)] != 1 || got[fmt.Sprint("b", n+1)] != 1 || got["c100"] != 1 || got["d101"] != 1 {
		t.Fatal(got)
	}
}

func TestReceiveSameNameFromTwoSenders(t *testing.T) {
	_, dir, make1, _ := ownServer(t)
	code := parse(t, make1(nil).Code)
	n := 60 << 20
	var wg sync.WaitGroup
	for i := range 3 {
		p := fill(t, filepath.Join(t.TempDir(), "video.mov"), byte('a'+i), n+i/2) // two of them have the same size too
		same := time.Now().Add(-time.Hour).Truncate(time.Hour)
		_ = os.Chtimes(p, same, same)
		wg.Add(1)
		go func() {
			defer wg.Done()
			if s, err := sendAll(t, code, p); err != nil || s.Progress().FilesDone != 1 {
				t.Errorf("%v %+v", err, s.Progress())
			}
		}()
	}
	wg.Wait()
	if got := wholes(t, dir); len(got) != 3 {
		t.Fatal(got)
	}
}

func (x *raw) open(f receive.File) receive.Opened {
	x.t.Helper()
	code, out := x.json("open", receive.CheckIn{Files: []receive.File{f}})
	var v receive.OpenOut
	if json.Unmarshal([]byte(out), &v); code != 200 || len(v.Files) != 1 {
		x.t.Fatal(code, out)
	}
	return v.Files[0]
}

func (x *raw) put(id int64, key string, n int, b byte) (int, string) {
	u := bytes.Repeat([]byte{b}, receive.Unit)
	h, _ := hexBytes(sha(string(u)))
	return x.do("PUT", fmt.Sprintf("put?f=%d&k=%s&n=%d", id, key, n), append(h, u...))
}

func hexBytes(s string) (b []byte, err error) { _, err = fmt.Sscanf(s, "%x", &b); return }

func TestReceiveOneSenderCantTouchAnothersFile(t *testing.T) {
	_, dir, make1, _ := ownServer(t)
	c := parse(t, make1(nil).Code)
	a, b := dialRaw(t, c), dialRaw(t, c)
	f := receive.File{Path: "video.mov", Size: 3 * receive.Unit, Mtime: 5, Key: "a"}
	o := a.open(f)
	if code, out := a.put(o.ID, "a", 0, 'a'); code != 200 {
		t.Fatal(code, out)
	}
	for _, g := range []receive.File{{Path: f.Path, Size: f.Size + 1, Mtime: 6, Key: "b"}, {Path: f.Path, Size: f.Size, Mtime: 5, Key: "b"}, {Path: f.Path, Size: f.Size, Mtime: 5}} {
		if v := b.open(g); v.ID == o.ID || v.Got != 0 {
			t.Fatalf("%+v", v)
		}
	}
	if code, _ := b.put(o.ID, "b", 1, 'B'); code != 409 {
		t.Fatal("wrote into someone else's file:", code)
	}
	if v := a.open(f); v.Got != receive.Unit || v.ID != o.ID {
		t.Fatalf("someone else's file cost progress: %+v", v)
	}
	a.put(o.ID, "a", 1, 'a')
	if code, out := a.put(o.ID, "a", 2, 'a'); code != 200 || !strings.Contains(out, "true") {
		t.Fatal(code, out)
	}
	if g, _ := os.ReadFile(filepath.Join(dir, "video.mov")); bytes.Count(g, []byte("a")) != 3*receive.Unit {
		t.Fatal("not one piece")
	}
	// a new version of one's own file takes the place of the old one, whose id is over
	f = receive.File{Path: "x", Size: 2 * receive.Unit, Mtime: 1, Key: "a"}
	old := a.open(f)
	f.Mtime = 2
	if v := a.open(f); v.ID <= old.ID {
		t.Fatal("an id was used again")
	}
	if code, _ := a.put(old.ID, "a", 0, 'a'); code != 409 {
		t.Fatal(code)
	}
}

// The sender asks at the end instead of believing its own count.
func TestReceiveSenderLooksAtTheEnd(t *testing.T) {
	e, dir, make1, _ := ownServer(t)
	d := t.TempDir()
	first := fill(t, filepath.Join(d, "a.txt"), 'a', 1000)
	code := parse(t, make1(nil).Code)
	if _, err := sendAll(t, code, first); err != nil {
		t.Fatal(err)
	}
	e.app.st.exec(`UPDATE receive_transfers SET state='sending'`) // so the next one doesn't count as new
	second := fill(t, filepath.Join(d, "b.mov"), 'b', 80<<20)
	s := send.New(code, []string{first, second}, "Ann")
	var once sync.Once
	stop := make(chan struct{})
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(time.Millisecond):
				if p := s.Progress(); p.Phase == send.Sending {
					once.Do(func() { // the disk came back from a backup
						e.app.st.exec(`DELETE FROM receive_files WHERE path='a.txt'`)
						_ = os.Remove(filepath.Join(dir, "a.txt"))
					})
				}
			}
		}
	}()
	err := s.Run(t.Context())
	close(stop)
	if p := s.Progress(); err != nil || p.FilesDone != 2 || p.BytesDone != p.Bytes {
		t.Fatalf("%v %+v", err, p)
	}
	if got := wholes(t, dir); len(got) != 2 {
		t.Fatal(got)
	}
}

func TestReceiveLimitCantBeTurnedOff(t *testing.T) {
	_, dir, make1, _ := ownServer(t)
	sh := make1(map[string]any{"max_bytes": 5 << 20})
	c := parse(t, sh.Code)
	x := dialRaw(t, c)
	x.pack("one", "1")
	for _, n := range []int64{math.MaxInt64, math.MaxInt64 - 5, 1 << 62, 1 << 51} {
		if _, out := x.json("open", receive.CheckIn{Files: []receive.File{{Path: "huge", Size: n, Mtime: 1}}}); !strings.Contains(out, "too large") {
			t.Error(n, out)
		}
	}
	if code, out := x.json("open", receive.CheckIn{Files: []receive.File{{Path: "huge", Size: 1 << 50, Mtime: 1}}}); code != 413 {
		t.Error(code, out)
	}
	var fa *send.Fatal
	if _, err := sendAll(t, c, things(t, 0, 2<<20, 2<<20, 2<<20, 2<<20)); !errors.As(err, &fa) {
		t.Fatal(err)
	}
	if err := soon(func() error { // a refused one is there for a moment, under a hidden name
		var n, hidden int64
		_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if fi, err := d.Info(); err == nil && !d.IsDir() {
				if strings.HasPrefix(d.Name(), partPrefix) {
					hidden += fi.Size()
				} else {
					n += fi.Size()
				}
			}
			return nil
		})
		if n > 5<<20 {
			t.Fatal(n, "bytes came in")
		}
		if n+hidden > 5<<20 {
			return fmt.Errorf("%d bytes are left of what was refused", hidden)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// without a limit of its own there is still the disk, and nothing is written down
	y := dialRaw(t, parse(t, make1(nil).Code))
	if code, out := y.json("open", receive.CheckIn{Files: []receive.File{{Path: "huge", Size: 1 << 50, Mtime: 1}}}); code != 507 {
		t.Error(code, out)
	}
}

func TestReceiveLimitCountsEmptyFiles(t *testing.T) {
	e, dir, make1, _ := ownServer(t)
	sh := make1(map[string]any{"max_bytes": 1 << 20})
	x := dialRaw(t, parse(t, sh.Code))
	var b bytes.Buffer
	for i := range 2000 {
		h, _ := json.Marshal(receive.PackHead{File: receive.File{Path: fmt.Sprintf("d/%d", i), Mtime: 1}, Sum: sha("")})
		_ = channel.WriteFrame(&b, h)
	}
	if code, _ := x.do("POST", "pack", b.Bytes()); code != 413 {
		t.Fatal(code)
	}
	if es, _ := os.ReadDir(filepath.Join(dir, "d")); len(es) == 0 || len(es) > 256 {
		t.Fatal(len(es))
	}
	// the counts follow what is there
	var files, used, rows int64
	count := func() {
		_ = e.app.st.db.QueryRow(`SELECT files,used,(SELECT count(*) FROM receive_files WHERE share_id=r.share_id) FROM receives r WHERE share_id=?`, sh.ID).Scan(&files, &used, &rows)
	}
	if count(); files != rows || used != rows*4096 || rows == 0 {
		t.Fatal(files, used, rows)
	}
	e.app.st.exec(`DELETE FROM receive_files WHERE share_id=? AND path<>'d/1'`, sh.ID)
	if count(); files != 1 || used != 4096 {
		t.Fatal(files, used, rows)
	}
}

// Someone else who has the code, and gets asked in the place of the device, knows the key
// but can't sign.
func TestReceiveCodeKnowsItsDevice(t *testing.T) {
	_, _, make1, _ := ownServer(t)
	c := parse(t, make1(nil).Code)
	m, dir, make2, _ := ownServer(t)
	sh := make2(nil)
	if _, err := m.app.st.exec(`UPDATE receives SET secret=?, handle=? WHERE share_id=?`, c.Secret, c.Handle(), sh.ID); err != nil {
		t.Fatal(err)
	}
	c.Server = parse(t, sh.Code).Server
	var fa *send.Fatal
	if _, err := sendAll(t, c, things(t, 3)); !errors.As(err, &fa) || !strings.Contains(err.Error(), "isn't the device") {
		t.Fatal(err)
	}
	if es, _ := os.ReadDir(dir); len(es) > 0 {
		t.Fatal("it got files")
	}
}

func TestReceiveNamesAndMarks(t *testing.T) {
	var mu sync.Mutex
	marked := map[string]bool{}
	was := markStranger
	markStranger = func(p string) {
		mu.Lock()
		defer mu.Unlock()
		if fi, err := os.Stat(p); err == nil && strings.HasPrefix(filepath.Base(p), ".burrow") { // before it has its name
			marked[fmt.Sprint(fi.Size())] = true
		}
	}
	defer func() { markStranger = was }()
	_, dir, make1, _ := ownServer(t)
	c := parse(t, make1(nil).Code)
	if _, err := sendAll(t, c, things(t, 0, 7, 3<<20)); err != nil {
		t.Fatal(err)
	}
	if !marked["7"] || !marked[fmt.Sprint(3<<20)] {
		t.Fatal("not marked as from someone else:", marked)
	}
	x := dialRaw(t, c)
	for n, want := range map[string]string{"photo\u202egnp.exe": "photo_gnp.exe", ".bashrc": "_.bashrc", ".ssh/authorized_keys": "_.ssh/authorized_keys", "web/.htaccess": "web/.htaccess",
		"Autorun.inf": "_Autorun.inf", "a/desktop.ini": "a/_desktop.ini", "bad\xffname": "bad_name"} {
		if code, out := x.pack(n, "x"); code != 200 || strings.Contains(out, "err") {
			t.Error(n, code, out)
		}
		if _, err := os.Lstat(filepath.Join(dir, want)); err != nil {
			t.Error(n, err)
		}
	}
}

func TestReceiveNothingComesInUnseen(t *testing.T) {
	e, dir, make1, list := ownServer(t)
	sh := make1(nil)
	x := dialRaw(t, parse(t, sh.Code))
	x.pack("first", "x")
	id := x.as
	e.do("POST", "/api/receives/"+sh.ID+"/transfers/"+id, map[string]string{"action": "stop"}, 200)
	for as, want := range map[string]int{id: 410, "": 428, "zz": 428, "0123456789abcdef": 428} {
		x.as = as
		if code, _ := x.pack("more"+as, "x"); code != want {
			t.Errorf("%q: %d", as, code)
		}
		if code, _ := x.json("open", receive.CheckIn{}); code != want {
			t.Errorf("%q: %d", as, code)
		}
	}
	x.start("0123456789abcdef")
	x.pack("second", "x")
	if r, _ := list().one(t, sh.ID); len(r.Transfers) != 2 {
		t.Fatal("not shown")
	}
	if es, _ := os.ReadDir(dir); len(es) != 2 {
		t.Fatal(es)
	}
}

// The content changes and the time is put back, as VeraCrypt does.
func TestReceiveChangedUnderTheSameTime(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the test needs a time Windows changes later")
	}
	for _, how := range []string{"all", "part", "touched"} {
		t.Run(how, func(t *testing.T) {
			_, dir, make1, _ := ownServer(t)
			n := 120 << 20
			src := fill(t, filepath.Join(t.TempDir(), "vault.hc"), 'a', n)
			old := time.Now().Add(-time.Hour)
			_ = os.Chtimes(src, old, old)
			code := parse(t, make1(nil).Code)
			s := send.New(code, []string{src}, "Ann")
			change := func() {
				for s.Progress().BytesDone < 20<<20 {
					time.Sleep(time.Millisecond)
				}
				s.Pause(true)
				time.Sleep(300 * time.Millisecond)
				if how != "touched" {
					f, err := os.OpenFile(src, os.O_WRONLY, 0)
					if err != nil {
						t.Error(err)
						return
					}
					for i := range map[string]int{"all": n >> 20, "part": 30}[how] {
						_, _ = f.WriteAt(bytes.Repeat([]byte("b"), 1<<20), int64(i)<<20)
					}
					f.Close()
				}
				_ = os.Chmod(src, 0o600)
				_ = os.Chtimes(src, old, old)
			}
			if how == "part" { // between two tries
				go func() { change(); s.Stop() }()
				if err := s.Run(t.Context()); !errors.Is(err, send.ErrStopped) {
					t.Fatal(err)
				}
				s = send.New(code, []string{src}, "Ann")
			} else {
				go func() { change(); s.Pause(false) }()
			}
			err := s.Run(t.Context())
			if p := s.Progress(); err != nil || p.FilesDone != 1 || p.BytesDone != int64(n) {
				t.Fatalf("%v %+v", err, p)
			}
			want, _ := os.ReadFile(src)
			if got, err := os.ReadFile(filepath.Join(dir, "vault.hc")); err != nil || !bytes.Equal(got, want) {
				t.Fatal("a mix of old and new", err, bytes.Count(got, []byte("a")), bytes.Count(got, []byte("b")))
			}
		})
	}
}

// Units from before the file was touched only count again once they are proved.
func TestReceiveTouchedUnitsAreProved(t *testing.T) {
	_, dir, make1, _ := ownServer(t)
	x := dialRaw(t, parse(t, make1(nil).Code))
	f := receive.File{Path: "v", Size: 3 * receive.Unit, Mtime: 5, Key: "a", State: "1"}
	o := x.open(f)
	x.put(o.ID, "a", 0, 'a')
	x.put(o.ID, "a", 1, 'a')
	f.State = "2"
	o2 := x.open(f)
	if o2.ID == o.ID || o2.Got != 0 || len(o2.Have) != 0 || !slices.Equal(o2.Unsure, [][2]int64{{0, 2}}) {
		t.Fatalf("%+v", o2)
	}
	if code, _ := x.put(o.ID, "a", 2, 'a'); code != 409 {
		t.Fatal("a request from before counted:", code)
	}
	sum := func(c byte) []byte { b, _ := hexBytes(sha(strings.Repeat(string(c), receive.Unit))); return b }
	code, out := x.json("prove", receive.ProveIn{ID: o2.ID, Key: "a", Sums: [][]byte{sum('a'), sum('b')}})
	if code != 200 || !strings.Contains(out, `"have":[[0,1]]`) {
		t.Fatal(code, out)
	}
	if code, _ := x.json("prove", receive.ProveIn{ID: o2.ID, Key: "b", Sums: [][]byte{sum('a')}}); code != 409 {
		t.Fatal(code)
	}
	x.put(o2.ID, "a", 1, 'b')
	if code, out := x.put(o2.ID, "a", 2, 'a'); code != 200 || !strings.Contains(out, "true") {
		t.Fatal(code, out)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "v")); len(b) != 3*receive.Unit || b[0] != 'a' || b[receive.Unit] != 'b' {
		t.Fatal("wrong content")
	}
}

func TestReceivePunchTargets(t *testing.T) {
	in := []string{"127.0.0.1:80", "[::1]:80", "8.8.8.8:9", "8.8.8.8:9", "[::ffff:8.8.8.8]:9", "10.254.253.252:53", "100.100.1.1:5", "[fd12::1]:5", "224.0.0.1:5", "0.0.0.0:5", "255.255.255.255:5", "[2001:db8::1]:7", "x", "8.8.8.8:0"}
	if got, want := direct.Askable(in), []string{"8.8.8.8:9", "[2001:db8::1]:7"}; !slices.Equal(got, want) {
		t.Fatal(got)
	}
	_, _, make1, _ := ownServer(t)
	x := dialRaw(t, parse(t, make1(nil).Code))
	busy := 0
	for range 30 {
		if code, _ := x.json("punch", receive.PunchIn{Token: direct.NewToken(), Addrs: []string{"127.0.0.1:9"}}); code == 429 {
			busy++
		}
	}
	if busy < 10 {
		t.Fatal("no end to it:", 30-busy)
	}
}

func TestReceiveNoPartsStay(t *testing.T) {
	e, dir, make1, _ := ownServer(t)
	sh := make1(nil)
	x := dialRaw(t, parse(t, sh.Code))
	parts := func() int { m, _ := filepath.Glob(filepath.Join(dir, ".burrow*")); return len(m) }
	x.pack("p/q", "x")
	if code, out := x.pack("p/q/r", "yy"); code != 200 || !strings.Contains(out, "err") || parts() != 0 {
		t.Fatal("what can't be put in place stays behind:", code, out, parts())
	}
	far := time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)
	x.open(receive.File{Path: "old", Size: 5 << 20, Mtime: far.UnixMilli()})
	x.open(receive.File{Path: "new", Size: 5 << 20, Mtime: 1})
	names, _ := filepath.Glob(filepath.Join(dir, ".burrow*"))
	for _, n := range names { // whatever the file's own time says
		_ = os.Chtimes(n, far, far)
	}
	e.app.st.exec(`UPDATE receive_files SET updated=1 WHERE path='old'`)
	e.app.cleanReceives()
	if parts() != 1 {
		t.Fatal(parts(), "parts are left")
	}
	e.do("DELETE", "/api/shares/"+sh.ID, nil, 200)
	if parts() != 0 {
		t.Fatal("deleting the code leaves parts")
	}
}
