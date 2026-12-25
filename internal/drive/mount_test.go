package drive_test

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"burrow/internal/drive"
	"burrow/internal/drive/localfs"
)

// The drive as other programs see it: really mounted, and used from a second process
// that knows nothing of Burrow. The second process matters on Windows, which treats
// the drive's own process as the one that keeps the files in sync, and it keeps a
// hanging system call from hanging the test.

const childEnv = "BURROW_DRIVE_TEST_CHILD"

func TestMain(m *testing.M) {
	if os.Getenv(childEnv) != "" {
		child()
		return
	}
	os.Exit(m.Run())
}

type order struct {
	Op, Path, To, Text string
	Off                int64
	N                  int
}

type reply struct {
	Err   string
	Text  string
	Names []string
	Size  int64
	Ms    int64
}

func child() {
	var held *os.File
	do := func(o order) (r reply, err error) {
		switch o.Op {
		case "list":
			es, err := os.ReadDir(o.Path)
			for _, e := range es {
				r.Names = append(r.Names, e.Name())
			}
			sort.Strings(r.Names)
			return r, err
		case "read":
			b, err := os.ReadFile(o.Path)
			r.Text, r.Size = string(b), int64(len(b))
			return r, err
		case "hash":
			f, err := os.Open(o.Path)
			if err != nil {
				return r, err
			}
			defer f.Close()
			h := sha256.New()
			r.Size, err = io.Copy(h, f)
			r.Text = hex.EncodeToString(h.Sum(nil))
			return r, err
		case "range":
			f, err := os.Open(o.Path)
			if err != nil {
				return r, err
			}
			defer f.Close()
			b := make([]byte, o.N)
			n, err := f.ReadAt(b, o.Off)
			r.Text, r.Size = hex.EncodeToString(b[:n]), int64(n)
			return r, err
		case "write":
			return r, os.WriteFile(o.Path, []byte(o.Text), 0o644)
		case "create": // like a copy: a new file only, in pieces, with a time of its own
			f, err := os.OpenFile(o.Path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
			if err != nil {
				return r, err
			}
			b := make([]byte, 1<<20)
			rnd := rand.New(rand.NewSource(o.Off))
			h := sha256.New()
			for left := o.N; left > 0 && err == nil; left -= len(b) {
				b = b[:min(len(b), left)]
				rnd.Read(b)
				h.Write(b)
				_, err = f.Write(b)
			}
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			t := time.UnixMilli(1_600_000_000_000)
			if err == nil {
				err = os.Chtimes(o.Path, t, t)
			}
			r.Text = hex.EncodeToString(h.Sum(nil))
			return r, err
		case "patch":
			f, err := os.OpenFile(o.Path, os.O_RDWR, 0)
			if err != nil {
				return r, err
			}
			_, err = f.WriteAt([]byte(o.Text), o.Off)
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			return r, err
		case "append":
			f, err := os.OpenFile(o.Path, os.O_WRONLY|os.O_APPEND, 0)
			if err != nil {
				return r, err
			}
			_, err = f.WriteString(o.Text)
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			return r, err
		case "rename":
			return r, os.Rename(o.Path, o.To)
		case "remove":
			return r, os.Remove(o.Path)
		case "mkdir":
			return r, os.Mkdir(o.Path, 0o755)
		case "stat":
			fi, err := os.Stat(o.Path)
			if err == nil {
				r.Size, r.Text = fi.Size(), fmt.Sprint(fi.ModTime().UnixMilli())
			}
			return r, err
		case "hold":
			if held, err = os.Open(o.Path); err != nil {
				return r, err
			}
			_, err = io.ReadFull(held, make([]byte, 4096))
			return r, err
		case "rest":
			r.Size, err = io.Copy(io.Discard, held)
			held.Close()
			return r, err
		}
		return r, errors.New("unknown order " + o.Op)
	}
	in, out := json.NewDecoder(bufio.NewReader(os.Stdin)), json.NewEncoder(os.Stdout)
	for {
		var o order
		if in.Decode(&o) != nil {
			return
		}
		start := time.Now()
		r, err := do(o)
		if err != nil {
			r.Err = err.Error()
		}
		r.Ms = time.Since(start).Milliseconds()
		_ = out.Encode(r)
	}
}

// user is the second process.
type user struct {
	t    *testing.T
	root string
	cmd  *exec.Cmd
	in   *json.Encoder
	out  chan reply
	mu   sync.Mutex
}

func newUser(t *testing.T, root string) *user {
	t.Helper()
	u := &user{t: t, root: root}
	u.spawn()
	t.Cleanup(u.stop)
	return u
}

func (u *user) spawn() {
	u.cmd = exec.Command(os.Args[0])
	u.cmd.Env = append(os.Environ(), childEnv+"=1")
	u.cmd.Stderr = os.Stderr
	in, err := u.cmd.StdinPipe()
	must(u.t, err)
	out, err := u.cmd.StdoutPipe()
	must(u.t, err)
	must(u.t, u.cmd.Start())
	u.in = json.NewEncoder(in)
	ch := make(chan reply)
	u.out = ch
	go func() {
		dec := json.NewDecoder(bufio.NewReader(out))
		for {
			var r reply
			if dec.Decode(&r) != nil {
				close(ch)
				return
			}
			ch <- r
		}
	}()
}

func (u *user) stop() {
	if u.cmd != nil {
		_ = u.cmd.Process.Kill()
		done := make(chan struct{})
		go func(c *exec.Cmd) { _ = c.Wait(); close(done) }(u.cmd)
		select {
		case <-done:
		case <-time.After(3 * time.Second): // stuck in a system call
		}
		u.cmd = nil
	}
}

func (u *user) at(p string) string { return filepath.Join(u.root, filepath.FromSlash(p)) }

func (u *user) within(limit time.Duration, o order) reply {
	u.t.Helper()
	u.mu.Lock()
	defer u.mu.Unlock()
	o.Path = u.at(o.Path)
	if o.To != "" {
		o.To = u.at(o.To)
	}
	must(u.t, u.in.Encode(o))
	select {
	case r, ok := <-u.out:
		if !ok {
			u.t.Fatalf("%s %s: the helper process ended", o.Op, o.Path)
		}
		return r
	case <-time.After(limit):
		u.stop()
		u.t.Fatalf("%s %s: still hanging after %s", o.Op, o.Path, limit)
	}
	panic("unreachable")
}

func (u *user) do(o order) reply {
	u.t.Helper()
	r := u.within(60*time.Second, o)
	if r.Err != "" {
		u.t.Fatalf("%s %s: %s (after %d ms)", o.Op, o.Path, r.Err, r.Ms)
	}
	return r
}

func (u *user) list(p string) string {
	u.t.Helper()
	return strings.Join(u.do(order{Op: "list", Path: p}).Names, " ")
}

// TestEditsSurviveTurningOff: an edit that waits for its device is still there after
// the drive was turned off and on.
func TestEditsSurviveTurningOff(t *testing.T) {
	x := mount(t)
	x.list("PC/Docs")
	x.do(order{Op: "read", Path: "PC/Docs/a.txt"})
	x.fs.SetOnline("PC", false)
	x.do(order{Op: "write", Path: "PC/Docs/a.txt", Text: "edited offline"})
	x.do(order{Op: "write", Path: "PC/Docs/new.txt", Text: "made offline"})
	eventually(t, 15*time.Second, "both are in the outbox", func() bool { return x.m.Status().Pending == 2 })
	x.user.stop()
	err := x.m.Unmount(bg)
	kept, _ := os.ReadFile(filepath.Join(x.path, "PC", "Docs", "new.txt"))
	if runtime.GOOS == "windows" { // the folder is the outbox there
		if err == nil || string(kept) != "made offline" {
			t.Fatalf("turned off with %v; the file holds %q", err, kept)
		}
	} else if err != nil {
		t.Fatal(err)
	}
	if s := x.m.Status(); s.Pending != 2 {
		t.Errorf("status after turning off: %+v", s)
	}
	_, err = x.m.Mount(bg, x.fs, x.opt)
	must(t, err)
	x.fs.SetOnline("PC", true)
	x.arrives("PC/Docs/a.txt", "edited offline")
	x.arrives("PC/Docs/new.txt", "made offline")
	x.settled()
}

type mounted struct {
	*user
	t     *testing.T
	owner string
	fs    *localfs.FS
	m     drive.Mounter
	path  string
	opt   drive.Options
}

func fill(t *testing.T, file string, size int, seed int64) string {
	t.Helper()
	b := make([]byte, size)
	rand.New(rand.NewSource(seed)).Read(b)
	must(t, os.WriteFile(file, b, 0o644))
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func mount(t *testing.T) *mounted { t.Helper(); return mountWith(t, nil) }

func mountWith(t *testing.T, change func(*drive.Options)) *mounted {
	t.Helper()
	m := drive.NewMounter()
	if err := m.Available(); err != nil {
		if os.Getenv("BURROW_REQUIRE_DRIVE") != "" {
			t.Fatal(err)
		}
		t.Skip(err)
	}
	x := &mounted{t: t, owner: t.TempDir(), m: m}
	for _, p := range []string{"PC/Docs/Sub", "PC/Photos", "PC/Never listed", "NAS/Films"} {
		must(t, os.MkdirAll(x.own(p), 0o755))
	}
	for p, s := range map[string]string{"PC/Docs/a.txt": "hello", "PC/Docs/b.txt": "bee", "PC/Docs/Sub/deep.txt": "deep", "PC/Docs/Ünï cödé 日本.txt": "unicode"} {
		must(t, os.WriteFile(x.own(p), []byte(s), 0o644))
	}
	var err error
	x.fs, err = localfs.New(x.owner)
	must(t, err)
	home := mountHome(t)
	x.opt = drive.Options{Dir: filepath.Join(home, "state"), Path: filepath.Join(home, "Burrow"), DeviceName: "Laptop", Log: logger(t)}
	if change != nil {
		change(&x.opt)
	}
	start := time.Now()
	x.path, err = m.Mount(bg, x.fs, x.opt)
	if err != nil {
		t.Fatalf("mount: %v", err)
	}
	t.Logf("mounted at %s in %s", x.path, time.Since(start))
	t.Cleanup(func() {
		x.user.stop()
		x.fs.Before(nil)
		for _, d := range []string{"PC", "NAS"} {
			x.fs.SetOnline(d, true)
		}
		ctx, cancel := context.WithTimeout(bg, 30*time.Second)
		defer cancel()
		if err := m.Unmount(ctx); err != nil {
			t.Errorf("unmount: %v", err)
		}
		x.fs.Close()
		if t.Failed() {
			diagnose(t, home)
		}
	})
	x.user = newUser(t, x.path)
	return x
}

func (x *mounted) own(p string) string { return filepath.Join(x.owner, filepath.FromSlash(p)) }

func (x *mounted) arrives(p, want string) {
	x.t.Helper()
	var got string
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		b, err := os.ReadFile(x.own(p))
		if got = string(b); err == nil && got == want {
			return
		}
	}
	x.t.Fatalf("%s didn't reach its owner: it has %.60q, want %.60q\noutbox: %+v\nowner's folder: %q", p, got, want, x.m.Outbox(), dirNames(filepath.Dir(x.own(p))))
}

func dirNames(p string) []string {
	es, _ := os.ReadDir(p)
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	return out
}

func (x *mounted) settled() {
	x.t.Helper()
	eventually(x.t, 20*time.Second, "everything is sent", func() bool { s := x.m.Status(); return s.Pending == 0 && s.Failed == 0 })
}

func TestMount(t *testing.T) {
	x := mount(t)
	step := func(name string, f func(t *testing.T)) {
		t.Helper()
		if t.Failed() {
			return // later steps build on the earlier ones
		}
		t.Run(name, func(t *testing.T) {
			x.t, x.user.t = t, t
			f(t)
		})
		x.t, x.user.t = t, t
	}

	step("list", func(t *testing.T) {
		if got := x.list(""); got != "NAS PC" {
			t.Fatalf("devices: %q", got)
		}
		if got := x.list("PC"); got != "Docs Never listed Photos" {
			t.Fatalf("shared folders: %q", got)
		}
		if got := x.list("PC/Docs"); got != "Sub a.txt b.txt Ünï cödé 日本.txt" {
			t.Fatalf("files: %q", got)
		}
		if got := x.list("PC/Photos"); got != "" {
			t.Fatalf("an empty folder: %q", got)
		}
	})
	step("read", func(t *testing.T) {
		if got := x.do(order{Op: "read", Path: "PC/Docs/a.txt"}).Text; got != "hello" {
			t.Fatalf("%q", got)
		}
		if got := x.do(order{Op: "read", Path: "PC/Docs/Ünï cödé 日本.txt"}).Text; got != "unicode" {
			t.Fatalf("%q", got)
		}
		if got := x.do(order{Op: "read", Path: "PC/Docs/Sub/deep.txt"}).Text; got != "deep" { // a folder that wasn't listed yet
			t.Fatalf("%q", got)
		}
		if r := x.within(20*time.Second, order{Op: "read", Path: "PC/Docs/missing.txt"}); r.Err == "" {
			t.Fatal("a missing file could be read")
		}
	})
	step("read ranges", func(t *testing.T) {
		fill(t, x.own("PC/Photos/r.bin"), 9<<20+123, 3)
		x.fs.Changed("PC/Photos")
		all, _ := os.ReadFile(x.own("PC/Photos/r.bin"))
		eventually(t, 10*time.Second, "the new file is there", func() bool { return x.list("PC/Photos") == "r.bin" })
		for _, off := range []int64{8 << 20, 4095, 5<<20 + 1, 0, 9 << 20} {
			n := 100
			r := x.do(order{Op: "range", Path: "PC/Photos/r.bin", Off: off, N: n})
			if want := hex.EncodeToString(all[off : off+int64(n)]); r.Text != want {
				t.Fatalf("at %d: %s, want %s", off, r.Text, want)
			}
		}
	})
	step("write", func(t *testing.T) {
		x.do(order{Op: "write", Path: "PC/Docs/new.txt", Text: "fresh"})
		if got := x.do(order{Op: "read", Path: "PC/Docs/new.txt"}).Text; got != "fresh" {
			t.Fatalf("read back %q", got)
		}
		x.arrives("PC/Docs/new.txt", "fresh")
		x.do(order{Op: "write", Path: "PC/Docs/empty.txt"})
		x.arrives("PC/Docs/empty.txt", "")
		r := x.do(order{Op: "create", Path: "PC/Docs/copied.bin", N: 5<<20 + 11, Off: 9})
		eventually(t, 15*time.Second, "the copy arrived with its time", func() bool {
			b, err := os.ReadFile(x.own("PC/Docs/copied.bin"))
			fi, serr := os.Stat(x.own("PC/Docs/copied.bin"))
			s := sha256.Sum256(b)
			return err == nil && serr == nil && hex.EncodeToString(s[:]) == r.Text && fi.ModTime().UnixMilli() == 1_600_000_000_000
		})
		x.settled()
	})
	step("edit", func(t *testing.T) {
		x.do(order{Op: "write", Path: "PC/Docs/a.txt", Text: "changed text"})
		x.arrives("PC/Docs/a.txt", "changed text")
		x.settled()
		x.do(order{Op: "append", Path: "PC/Docs/a.txt", Text: " and more"})
		x.arrives("PC/Docs/a.txt", "changed text and more")
		x.settled()
		x.do(order{Op: "patch", Path: "PC/Docs/a.txt", Text: "CHANGED", Off: 0})
		x.arrives("PC/Docs/a.txt", "CHANGED text and more")
		if got := x.do(order{Op: "read", Path: "PC/Docs/a.txt"}).Text; got != "CHANGED text and more" {
			t.Fatalf("read back %q", got)
		}
		x.settled()
	})
	step("edits in a row", func(t *testing.T) {
		// Each save lands somewhere in the sending of the one before.
		want := ""
		x.do(order{Op: "write", Path: "PC/Docs/log.txt"})
		for i := range 12 {
			line := fmt.Sprintf("line %d\n", i)
			x.do(order{Op: "append", Path: "PC/Docs/log.txt", Text: line})
			want += line
			time.Sleep(time.Duration(i%6) * 260 * time.Millisecond)
		}
		x.arrives("PC/Docs/log.txt", want)
		x.settled()
		if got := x.list("PC/Docs"); strings.Contains(got, "(from") {
			t.Fatalf("our own edits were taken for someone else's: %q", got)
		}
	})
	step("save by rename", func(t *testing.T) {
		x.do(order{Op: "write", Path: "PC/Docs/b.txt.tmp", Text: "bee two"})
		x.do(order{Op: "rename", Path: "PC/Docs/b.txt.tmp", To: "PC/Docs/b.txt"})
		if got := x.do(order{Op: "read", Path: "PC/Docs/b.txt"}).Text; got != "bee two" {
			t.Fatalf("right after: %q", got)
		}
		x.arrives("PC/Docs/b.txt", "bee two")
		x.settled()
		eventually(t, 10*time.Second, "the temporary file is gone on the owner", func() bool {
			_, err := os.Stat(x.own("PC/Docs/b.txt.tmp"))
			return errors.Is(err, os.ErrNotExist)
		})
	})
	step("rename and folders", func(t *testing.T) {
		x.do(order{Op: "rename", Path: "PC/Docs/new.txt", To: "PC/Docs/Sub/moved.txt"})
		x.arrives("PC/Docs/Sub/moved.txt", "fresh")
		x.do(order{Op: "mkdir", Path: "PC/Docs/Folder"})
		x.do(order{Op: "write", Path: "PC/Docs/Folder/in.txt", Text: "in"})
		x.arrives("PC/Docs/Folder/in.txt", "in")
		x.settled()
		x.do(order{Op: "rename", Path: "PC/Docs/Folder", To: "PC/Docs/Renamed"})
		x.arrives("PC/Docs/Renamed/in.txt", "in")
		if got := x.list("PC/Docs/Renamed"); got != "in.txt" {
			t.Fatalf("the renamed folder: %q", got)
		}
	})
	step("delete", func(t *testing.T) {
		x.do(order{Op: "remove", Path: "PC/Docs/Renamed/in.txt"})
		x.do(order{Op: "remove", Path: "PC/Docs/Renamed"})
		eventually(t, 10*time.Second, "it is gone on the owner", func() bool {
			_, err := os.Stat(x.own("PC/Docs/Renamed"))
			return errors.Is(err, os.ErrNotExist)
		})
		if m, _ := filepath.Glob(filepath.Join(x.owner, localfs.Trash, "*-in.txt")); len(m) != 1 {
			t.Fatalf("in the owner's trash: %q", m)
		}
		if got := x.list("PC/Docs"); strings.Contains(got, "Renamed") {
			t.Fatalf("still listed: %q", got)
		}
	})
	step("changes from the other side", func(t *testing.T) {
		must(t, os.WriteFile(x.own("PC/Docs/from there.txt"), []byte("one"), 0o644))
		x.fs.Changed("PC/Docs")
		eventually(t, 10*time.Second, "the new file is there", func() bool { return strings.Contains(x.list("PC/Docs"), "from there.txt") })
		if got := x.do(order{Op: "read", Path: "PC/Docs/from there.txt"}).Text; got != "one" {
			t.Fatalf("%q", got)
		}
		must(t, os.WriteFile(x.own("PC/Docs/from there.txt"), []byte("another text"), 0o644))
		x.fs.Changed("PC/Docs")
		eventually(t, 10*time.Second, "the new content is there", func() bool {
			return x.within(20*time.Second, order{Op: "read", Path: "PC/Docs/from there.txt"}).Text == "another text"
		})
		must(t, os.Remove(x.own("PC/Docs/from there.txt")))
		x.fs.Changed("PC/Docs")
		eventually(t, 10*time.Second, "the removed file is gone", func() bool { return !strings.Contains(x.list("PC/Docs"), "from there.txt") })
	})
	step("top levels are fixed", func(t *testing.T) {
		for _, o := range []order{
			{Op: "rename", Path: "PC/Photos", To: "PC/Pictures"}, {Op: "remove", Path: "NAS/Films"}, {Op: "remove", Path: "NAS"}, {Op: "rename", Path: "PC", To: "My PC"},
		} {
			if r := x.within(20*time.Second, o); r.Err == "" {
				t.Errorf("%s %s worked", o.Op, o.Path)
			}
		}
		if runtime.GOOS != "windows" { // Windows makes the folder first and asks nobody; it is never sent
			if r := x.within(20*time.Second, order{Op: "mkdir", Path: "PC/New share"}); r.Err == "" {
				t.Error("a shared folder could be made")
			}
		}
		for _, p := range []string{"PC/Photos", "NAS/Films"} {
			if _, err := os.Stat(x.own(p)); err != nil {
				t.Error(err)
			}
		}
	})
	step("large file", func(t *testing.T) {
		want := fill(t, x.own("NAS/Films/large.bin"), 200<<20, 4)
		x.fs.Changed("NAS/Films")
		eventually(t, 10*time.Second, "it is listed", func() bool { return x.list("NAS/Films") == "large.bin" })
		r := x.within(120*time.Second, order{Op: "hash", Path: "NAS/Films/large.bin"})
		if r.Err != "" || r.Text != want || r.Size != 200<<20 {
			t.Fatalf("%d bytes, hash %s, want %s, error %q", r.Size, r.Text, want, r.Err)
		}
		t.Logf("200 MB in %d ms", r.Ms)
		if r.Ms > 40_000 { // the other device is this computer: anything near this is the drive's own doing
			t.Fatalf("200 MB took %d ms", r.Ms)
		}
	})
	step("device goes away while reading", func(t *testing.T) {
		fill(t, x.own("PC/Photos/film.bin"), 64<<20, 5)
		x.fs.Changed("PC/Photos")
		eventually(t, 10*time.Second, "it is listed", func() bool { return strings.Contains(x.list("PC/Photos"), "film.bin") })
		x.fs.Before(func(ctx context.Context, op, p string, off int64) error {
			if op == "read" && strings.HasSuffix(p, "film.bin") && off >= 24<<20 {
				<-ctx.Done() // silent, like a device that lost its network
				return ctx.Err()
			}
			return nil
		})
		x.do(order{Op: "hold", Path: "PC/Photos/film.bin"})
		time.AfterFunc(time.Second, func() { x.fs.SetOnline("PC", false) })
		r := x.within(30*time.Second, order{Op: "rest"})
		if r.Err == "" || r.Size >= 64<<20 {
			t.Fatalf("%d bytes were read from a device that is gone", r.Size)
		}
		t.Logf("after %d ms and %d bytes: %s", r.Ms, r.Size, r.Err)
		x.fs.Before(nil)

		start := time.Now()
		if got := x.list("PC/Docs"); !strings.Contains(got, "a.txt") {
			t.Fatalf("names are gone while the device is away: %q", got)
		}
		if r := x.within(20*time.Second, order{Op: "stat", Path: "PC/Photos/film.bin"}); r.Err != "" || r.Size != 64<<20 {
			t.Fatalf("size while the device is away: %d, %s", r.Size, r.Err)
		}
		if got := x.list("NAS/Films"); got != "large.bin" {
			t.Fatalf("another device: %q", got)
		}
		if took := time.Since(start); took > 5*time.Second {
			t.Fatalf("names took %s", took)
		}
		if r := x.within(20*time.Second, order{Op: "remove", Path: "PC/Docs/a.txt"}); r.Err == "" {
			t.Fatal("a file on a device that is away could be deleted")
		}
	})
	step("edits wait for the device", func(t *testing.T) {
		x.do(order{Op: "write", Path: "PC/Docs/waiting.txt", Text: "written offline"})
		eventually(t, 10*time.Second, "it is in the outbox", func() bool { return x.m.Status().Pending == 1 })
		if got := x.do(order{Op: "read", Path: "PC/Docs/waiting.txt"}).Text; got != "written offline" {
			t.Fatalf("read back %q", got)
		}
		x.fs.SetOnline("PC", true)
		x.arrives("PC/Docs/waiting.txt", "written offline")
		x.settled()
	})
	step("changed in two places", func(t *testing.T) {
		if got := x.do(order{Op: "read", Path: "PC/Docs/a.txt"}).Text; got != "CHANGED text and more" {
			t.Fatalf("before: %q", got)
		}
		x.fs.SetOnline("PC", false)
		x.do(order{Op: "write", Path: "PC/Docs/a.txt", Text: "from here"})
		must(t, os.WriteFile(x.own("PC/Docs/a.txt"), []byte("from there, longer"), 0o644))
		eventually(t, 10*time.Second, "it is in the outbox", func() bool { return x.m.Status().Pending == 1 })
		x.fs.SetOnline("PC", true)
		x.arrives("PC/Docs/a (from Laptop).txt", "from here")
		x.arrives("PC/Docs/a.txt", "from there, longer")
		eventually(t, 10*time.Second, "both are in the drive", func() bool {
			return x.within(20*time.Second, order{Op: "read", Path: "PC/Docs/a.txt"}).Text == "from there, longer" &&
				x.within(20*time.Second, order{Op: "read", Path: "PC/Docs/a (from Laptop).txt"}).Text == "from here"
		})
	})
	step("unmount", func(t *testing.T) {
		x.settled()
		x.user.stop()
		ctx, cancel := context.WithTimeout(bg, 60*time.Second)
		defer cancel()
		must(t, x.m.Unmount(ctx))
		if s := x.m.Status(); s.On || s.Path != "" {
			t.Fatalf("%+v", s)
		}
		if _, err := os.Lstat(x.path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s is still there (%v): %q", x.path, err, dirNames(x.path))
		}
		if s := leftBehind(x.path); s != "" {
			t.Errorf("left behind: %s", s)
		}
		if got := dirNames(x.own("PC/Docs")); !strings.Contains(strings.Join(got, " "), "waiting.txt") {
			t.Errorf("turning the drive off changed the owner's folder: %q", got)
		}
		// and it can be turned on again
		p, err := x.m.Mount(bg, x.fs, x.opt)
		must(t, err)
		x.user.t, x.user.root = t, p
		x.user.spawn()
		if got := x.list(""); got != "NAS PC" {
			t.Fatalf("the second time: %q", got)
		}
	})
}
