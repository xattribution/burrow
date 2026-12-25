package drive_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"burrow/internal/drive"
	"burrow/internal/drive/cloudfiles"
	"burrow/internal/drive/localfs"

	"golang.org/x/sys/windows"
)

// mark does what Explorer does for "Always keep on this device" and "Free up space": it
// marks an item and what is listed below it, from another process, and nothing more.
func (x *mounted) mark(p, how string) {
	x.t.Helper()
	other := map[string]string{"+p": "-u", "+u": "-p", "-p": "-u"}[how]
	full := x.at(p)
	args := [][]string{{how, other, full}}
	if fi, err := os.Stat(full); err == nil && fi.IsDir() {
		args = append(args, []string{how, other, full + `\*`, "/s", "/d"})
	}
	for _, a := range args {
		if out, err := exec.Command("attrib", a...).CombinedOutput(); err != nil {
			x.t.Fatalf("attrib %v: %v %s", a, err, out)
		}
	}
}

func (x *mounted) here(p string) bool {
	st, err := cloudfiles.GetState(x.at(p))
	return err == nil && !st.Partial
}

func (x *mounted) comes(p, want string) {
	x.t.Helper()
	// an older version stays here until the newer one is
	eventually(x.t, 30*time.Second, fmt.Sprintf("%s is on this disk with %.40q", p, want), func() bool {
		if !x.here(p) {
			return false
		}
		return x.do(order{Op: "read", Path: p}).Text == want
	})
}

func (x *mounted) goes(p string) {
	x.t.Helper()
	var st cloudfiles.State
	var size uint32
	name, err := windows.UTF16PtrFromString(x.at(p))
	must(x.t, err)
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		r, _, _ := compressedSize.Call(uintptr(unsafe.Pointer(name)), 0)
		size = uint32(r)
		if st, err = cloudfiles.GetState(x.at(p)); err == nil && st.Partial && st.InSync && size == 0 {
			return
		}
	}
	st.Identity = nil
	x.t.Fatalf("%s still takes %d bytes of this disk: %+v", p, size, st)
}

// what a file really takes of the disk; the count in its state is wrong after an edit
var compressedSize = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetCompressedFileSizeW")

func (x *mounted) owns(p, text string) {
	x.t.Helper()
	if b, err := os.ReadFile(x.own(p)); err != nil || string(b) != text {
		x.t.Fatalf("its owner has %q in %s, want %q (%v)", b, p, text, err)
	}
}

func (x *mounted) puts(p, text string) {
	x.t.Helper()
	must(x.t, os.MkdirAll(filepath.Dir(x.own(p)), 0o755))
	must(x.t, os.WriteFile(x.own(p), []byte(text), 0o644))
	x.fs.Changed(filepath.ToSlash(filepath.Dir(p)))
}

func TestAlwaysKeep(t *testing.T) {
	defer drive.Hurry()()
	x := mount(t)
	x.list("PC")
	x.list("PC/Docs")
	x.mark("PC/Docs", "+p")
	x.comes("PC/Docs/a.txt", "hello")
	x.comes("PC/Docs/Ünï cödé 日本.txt", "unicode")
	x.comes("PC/Docs/Sub/deep.txt", "deep") // nobody opened that folder
	if x.here("PC/Never listed") {
		t.Error("a folder that wasn't chosen was listed")
	}

	// later: a new file, a new folder, a newer version
	x.puts("PC/Docs/later.txt", "came later")
	x.comes("PC/Docs/later.txt", "came later")
	x.puts("PC/Docs/New/in it.txt", "in a new folder")
	x.fs.Changed("PC/Docs")
	x.comes("PC/Docs/New/in it.txt", "in a new folder")
	x.puts("PC/Docs/a.txt", "a newer hello")
	eventually(t, 30*time.Second, "the newer version is here by itself", func() bool {
		fi, err := os.Stat(x.at("PC/Docs/a.txt"))
		return err == nil && fi.Size() == int64(len("a newer hello")) && x.here("PC/Docs/a.txt")
	})
	x.comes("PC/Docs/a.txt", "a newer hello")

	// one that is made here is kept too, and freeing one leaves the others alone
	x.do(order{Op: "write", Path: "PC/Docs/mine.txt", Text: "mine"})
	x.arrives("PC/Docs/mine.txt", "mine")
	x.settled()
	eventually(t, 20*time.Second, "a file made here is kept", func() bool {
		st, err := cloudfiles.GetState(x.at("PC/Docs/mine.txt"))
		return err == nil && st.Pinned && !st.Partial
	})
	x.mark("PC/Docs/b.txt", "+u")
	x.goes("PC/Docs/b.txt")
	x.puts("PC/Docs/more.txt", "more")
	x.comes("PC/Docs/more.txt", "more")
	if x.here("PC/Docs/b.txt") {
		t.Error("the freed file came back by itself")
	}

	// a device that is away, and a restart in between
	x.fs.SetOnline("PC", false)
	must(t, os.WriteFile(x.own("PC/Docs/while away.txt"), []byte("while away"), 0o644))
	x.fs.SetOnline("PC", true)
	x.comes("PC/Docs/while away.txt", "while away")
	x.user.stop()
	must(t, x.m.Close(bg))
	must(t, os.WriteFile(x.own("PC/Docs/while off.txt"), []byte("while off"), 0o644))
	_, err := x.m.Mount(bg, x.fs, x.opt)
	must(t, err)
	x.user = newUser(t, x.path)
	x.fs.Changed("PC/Docs")
	x.comes("PC/Docs/while off.txt", "while off")

	// not any more
	x.mark("PC/Docs", "-p")
	time.Sleep(time.Second)
	x.puts("PC/Docs/too late.txt", "too late")
	eventually(t, 10*time.Second, "its name is there", func() bool { return strings.Contains(x.list("PC/Docs"), "too late.txt") })
	time.Sleep(2 * time.Second)
	if x.here("PC/Docs/too late.txt") {
		t.Error("it still brings files here")
	}
}

func TestKeepWholeDrive(t *testing.T) {
	x := mount(t)
	x.list("")
	x.mark("", "+p")
	x.comes("PC/Docs/Sub/deep.txt", "deep")
	must(t, os.MkdirAll(x.own("Attic/Box"), 0o755))
	must(t, os.WriteFile(x.own("Attic/Box/new.txt"), []byte("a new device"), 0o644))
	x.fs.Changed("")
	x.comes("Attic/Box/new.txt", "a new device")
	x.mark("", "+u")
	for _, p := range []string{"PC/Docs/a.txt", "PC/Docs/Sub/deep.txt", "Attic/Box/new.txt"} {
		x.goes(p)
	}
	x.owns("PC/Docs/a.txt", "hello")
	x.owns("Attic/Box/new.txt", "a new device")
}

func TestFreeUpSpace(t *testing.T) {
	defer drive.Hurry()()
	x := mount(t)
	x.list("PC")
	x.list("PC/Docs")
	big := fill(t, x.own("PC/Docs/big.bin"), 9<<20+5, 1)
	x.fs.Changed("PC/Docs")
	eventually(t, 10*time.Second, "it is listed", func() bool { return strings.Contains(x.list("PC/Docs"), "big.bin") })
	for _, p := range []string{"a.txt", "b.txt", "big.bin"} {
		x.do(order{Op: "hash", Path: "PC/Docs/" + p})
	}
	x.do(order{Op: "range", Path: "PC/Docs/Sub/deep.txt", N: 2})

	// One is open in a program, and one can't be sent: they stay.
	x.do(order{Op: "hold", Path: "PC/Docs/big.bin"})
	x.fs.Before(func(_ context.Context, op, _ string, _ int64) error {
		if op == "create" || op == "replace" {
			return drive.ErrTimeout
		}
		return nil
	})
	x.do(order{Op: "write", Path: "PC/Docs/b.txt", Text: "not sent yet"})
	x.do(order{Op: "write", Path: "PC/Docs/new.txt", Text: "not sent either"})
	x.mark("PC/Docs", "+u")
	x.goes("PC/Docs/a.txt")
	x.goes("PC/Docs/Sub/deep.txt")
	time.Sleep(2 * time.Second)
	if !x.here("PC/Docs/big.bin") {
		t.Error("a file that is open was freed")
	}
	if got := x.do(order{Op: "read", Path: "PC/Docs/b.txt"}).Text; got != "not sent yet" {
		t.Fatalf("the edit is %q now", got)
	}
	x.owns("PC/Docs/a.txt", "hello")

	// Then they are sent and closed, and go as well.
	x.fs.Before(nil)
	x.arrives("PC/Docs/b.txt", "not sent yet")
	x.arrives("PC/Docs/new.txt", "not sent either")
	x.do(order{Op: "rest"})
	x.goes("PC/Docs/b.txt")
	x.goes("PC/Docs/big.bin")
	x.owns("PC/Docs/b.txt", "not sent yet")
	if got := x.do(order{Op: "read", Path: "PC/Docs/b.txt"}).Text; got != "not sent yet" {
		t.Fatalf("the edited file came back as %q", got)
	}

	// Whoever opens one again has it, and it stays.
	if got := x.do(order{Op: "hash", Path: "PC/Docs/big.bin"}).Text; got != big {
		t.Fatalf("the freed file has another content: %s", got)
	}
	time.Sleep(3 * time.Second)
	if !x.here("PC/Docs/big.bin") {
		t.Error("a file that was opened again was freed again")
	}
}

// TestFreedAfterEdit: a file that was made longer or shorter here is the same file after
// its space was freed, by us or by Windows itself.
func TestFreedAfterEdit(t *testing.T) {
	x := mount(t)
	x.list("PC")
	x.list("PC/Docs")
	long, short := strings.Repeat("much longer than it was ", 40000), "x"
	x.do(order{Op: "read", Path: "PC/Docs/a.txt"})
	x.do(order{Op: "read", Path: "PC/Docs/b.txt"})
	for p, text := range map[string]string{"a.txt": long, "b.txt": short, "new.txt": long, "Sub/deep.txt": long + "!"} {
		x.do(order{Op: "write", Path: "PC/Docs/" + p, Text: text})
	}
	x.do(order{Op: "hold", Path: "PC/Docs/a.txt"}) // a reader doesn't get in the way of that
	check := func(p, text string, free func()) {
		t.Helper()
		x.arrives(p, text)
		x.settled()
		time.Sleep(1500 * time.Millisecond)
		free()
		x.goes(p)
		if got := x.do(order{Op: "read", Path: p}).Text; got != text {
			t.Fatalf("%s: %d bytes came back, %d of them zeros; it had %d", p, len(got), strings.Count(got, "\x00"), len(text))
		}
	}
	windowsFrees := func(p string) func() {
		return func() { must(t, cloudfiles.Dehydrate(x.at(p), nil)) }
	}
	check("PC/Docs/b.txt", short, func() { x.mark("PC/Docs/b.txt", "+u") })
	check("PC/Docs/new.txt", long, func() { x.mark("PC/Docs/new.txt", "+u") })
	check("PC/Docs/Sub/deep.txt", long+"!", windowsFrees("PC/Docs/Sub/deep.txt"))
	x.do(order{Op: "rest"})
	check("PC/Docs/a.txt", long, windowsFrees("PC/Docs/a.txt"))
	x.do(order{Op: "append", Path: "PC/Docs/a.txt", Text: " and more"})
	check("PC/Docs/a.txt", long+" and more", windowsFrees("PC/Docs/a.txt"))
	if fi, err := os.Stat(x.at("PC/Docs/a.txt")); err != nil || fi.ModTime().UnixMilli() != func() int64 { o, _ := os.Stat(x.own("PC/Docs/a.txt")); return o.ModTime().UnixMilli() }() {
		t.Errorf("its time changed: %v %v", fi.ModTime(), err)
	}
}

// TestEarlierEditsAreRepaired: a version before this one didn't tell Windows the new size
// of an edited file. The first start puts that right before anything can free it.
func TestEarlierEditsAreRepaired(t *testing.T) {
	x := mount(t)
	x.list("PC")
	x.list("PC/Docs")
	x.do(order{Op: "read", Path: "PC/Docs/a.txt"})
	const text = "hello, but a good deal longer"
	x.do(order{Op: "write", Path: "PC/Docs/a.txt", Text: text})
	x.arrives("PC/Docs/a.txt", text)
	x.settled()
	time.Sleep(1500 * time.Millisecond)
	st, err := cloudfiles.GetState(x.at("PC/Docs/a.txt"))
	must(t, err)
	var id map[string]any
	must(t, json.Unmarshal(st.Identity, &id))
	delete(id, "f")
	b, _ := json.Marshal(id)
	must(t, cloudfiles.UpdatePlaceholder(x.at("PC/Docs/a.txt"), cloudfiles.Placeholder{Size: 5, Identity: b}, cloudfiles.UpdateOptions{KeepMetadata: true, MarkInSync: true}))
	x.user.stop()
	must(t, x.m.Close(bg))
	must(t, os.Remove(filepath.Join(x.opt.Dir, "fitted")))
	_, err = x.m.Mount(bg, x.fs, x.opt)
	must(t, err)
	x.user = newUser(t, x.path)
	eventually(t, 20*time.Second, "it was put right", func() bool {
		st, err := cloudfiles.GetState(x.at("PC/Docs/a.txt"))
		_, ferr := os.Stat(filepath.Join(x.opt.Dir, "fitted"))
		return err == nil && ferr == nil && strings.Contains(string(st.Identity), `"f":true`)
	})
	must(t, cloudfiles.Dehydrate(x.at("PC/Docs/a.txt"), nil))
	if got := x.do(order{Op: "read", Path: "PC/Docs/a.txt"}).Text; got != text {
		t.Errorf("it came back as %q", got)
	}
	x.owns("PC/Docs/a.txt", text)
}

// TestEarlierIconGoes: a version before this one put an icon of ours on every file and
// folder. The first start takes it away, and nothing else.
func TestEarlierIconGoes(t *testing.T) {
	x := mount(t)
	for _, p := range []string{"", "PC", "PC/Docs"} {
		x.list(p)
	}
	x.do(order{Op: "read", Path: "PC/Docs/a.txt"})
	all := []string{"PC", "PC/Docs", "PC/Docs/Sub", "PC/Docs/a.txt", "PC/Docs/b.txt"}
	was := map[string]string{}
	about := func(p string) string {
		fi, err := os.Lstat(x.at(p))
		must(t, err)
		st, err := cloudfiles.GetState(x.at(p))
		must(t, err)
		return fmt.Sprint(fi.ModTime().UnixNano(), fi.Mode(), st)
	}
	const stream = ":${3D0CE612-FDEE-43f7-8ACA-957BEC0CCBA0}.Metadata" // where Windows keeps it
	for _, p := range all {
		fi, err := os.Lstat(x.at(p))
		must(t, err)
		must(t, os.WriteFile(x.at(p)+stream, []byte("an icon"), 0o600))
		must(t, os.Chtimes(x.at(p), fi.ModTime(), fi.ModTime()))
	}
	time.Sleep(2 * time.Second) // writing that looks like an edit
	x.settled()
	must(t, os.Chmod(x.at("PC/Docs/b.txt"), 0o400))
	eventually(t, 20*time.Second, "all is quiet", func() bool {
		for _, p := range all {
			if st, err := cloudfiles.GetState(x.at(p)); err != nil || !st.InSync {
				return false
			}
		}
		return true
	})
	time.Sleep(1500 * time.Millisecond)
	for _, p := range all {
		was[p] = about(p)
	}
	x.user.stop()
	must(t, x.m.Close(bg))
	for _, f := range []string{"marks.json", "mark.ico"} {
		must(t, os.WriteFile(filepath.Join(x.opt.Dir, f), []byte("{}"), 0o600))
	}
	_, err := x.m.Mount(bg, x.fs, x.opt)
	must(t, err)
	x.user = newUser(t, x.path)
	eventually(t, 20*time.Second, "its files are gone", func() bool {
		_, a := os.Stat(filepath.Join(x.opt.Dir, "marks.json"))
		_, b := os.Stat(filepath.Join(x.opt.Dir, "mark.ico"))
		return os.IsNotExist(a) && os.IsNotExist(b)
	})
	for _, p := range all {
		if _, err := os.ReadFile(x.at(p) + stream); err == nil {
			t.Errorf("%s still has the icon", p)
		}
		if is := about(p); is != was[p] {
			t.Errorf("%s was changed:\n%s\n%s", p, was[p], is)
		}
	}
	must(t, os.Chmod(x.at("PC/Docs/b.txt"), 0o600))
	time.Sleep(2 * time.Second)
	x.settled()
	x.owns("PC/Docs/a.txt", "hello")
}

// TestKeepOnFullDisk: it waits, says so once, and goes on.
func TestKeepOnFullDisk(t *testing.T) {
	defer drive.Hurry()()
	var free atomic.Int64
	free.Store(1 << 20)
	defer drive.DiskFree(free.Load)()
	var said atomic.Int64
	x := mountWith(t, func(o *drive.Options) {
		log := o.Log
		o.Log = func(f string, a ...any) {
			if strings.Contains(f, "almost full") {
				said.Add(1)
			}
			log(f, a...)
		}
	})
	x.list("PC")
	x.list("PC/Docs")
	x.mark("PC/Docs", "+p")
	time.Sleep(10 * time.Second)
	if x.here("PC/Docs/a.txt") || said.Load() != 1 {
		t.Errorf("a full disk: here %v, said %d times", x.here("PC/Docs/a.txt"), said.Load())
	}
	free.Store(1 << 40)
	x.comes("PC/Docs/a.txt", "hello")
	x.comes("PC/Docs/Sub/deep.txt", "deep")
}

// TestNothingIsLost: both sides change the same kept file at the same moment, over and
// over. Whatever a person saved is somewhere on the owner's side: under its name, next to
// it, or in the trash.
func TestNothingIsLost(t *testing.T) {
	x := mount(t)
	x.list("PC")
	x.list("PC/Docs")
	x.mark("PC/Docs", "+p")
	x.comes("PC/Docs/a.txt", "hello")
	for i := range 12 {
		mine, theirs := fmt.Sprintf("mine %d %s", i, strings.Repeat("m", i)), fmt.Sprintf("theirs %d %s", i, strings.Repeat("t", 40+i))
		old, _ := os.ReadFile(x.own("PC/Docs/a.txt"))
		_ = os.WriteFile(x.own(fmt.Sprintf("PC/Photos/kept %d", i)), old, 0o644) // the owner's own change is no loss
		x.puts("PC/Docs/a.txt", theirs)
		time.Sleep(time.Duration(i*37) * time.Millisecond)
		for end := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
			if r := x.within(20*time.Second, order{Op: "write", Path: "PC/Docs/a.txt", Text: mine}); r.Err == "" {
				break
			} else if time.Now().After(end) {
				t.Fatalf("it can't be saved: %s", r.Err)
			}
		}
		if i%3 == 0 {
			x.mark("PC/Docs/a.txt", "+u")
		}
		eventually(t, 20*time.Second, fmt.Sprintf("round %d: both are on the owner's side", i), func() bool {
			found := map[string]bool{}
			_ = filepath.WalkDir(x.owner, func(p string, e fs.DirEntry, err error) error {
				if err == nil && !e.IsDir() {
					b, _ := os.ReadFile(p)
					found[string(b)] = true
				}
				return nil
			})
			return found[mine] && found[theirs]
		})
		x.settled()
	}
}

// TestKilledWhileKeeping: the process ends in the middle, without a word. The next one
// goes on.
func TestKilledWhileKeeping(t *testing.T) {
	x := mount(t)
	const n = 400
	for i := range n {
		must(t, os.WriteFile(x.own(fmt.Sprintf("PC/Photos/%03d.txt", i)), []byte(fmt.Sprint("photo ", i)), 0o644))
	}
	x.list("PC")
	x.list("PC/Photos")
	x.user.stop()
	must(t, x.m.Close(bg))

	cmd := exec.Command(os.Args[0], "-test.run", "^TestHelperKeeps$")
	cmd.Env = append(os.Environ(), "BURROW_KEEP_OWNER="+x.owner, "BURROW_KEEP_STATE="+x.opt.Dir, "BURROW_KEEP_PATH="+x.path)
	must(t, cmd.Start())
	count := func() (here int) {
		es, _ := cloudfiles.ReadDir(x.at("PC/Photos"))
		for _, e := range es {
			if !e.Partial {
				here++
			}
		}
		return here
	}
	for end := time.Now().Add(20 * time.Second); count() < 20 && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	t.Logf("killed with %d of %d here", count(), n)
	_, err := x.m.Mount(bg, x.fs, x.opt)
	must(t, err)
	x.user = newUser(t, x.path)
	eventually(t, 60*time.Second, "all are here", func() bool { return count() == n })
	for _, i := range []int{0, 21, n - 1} {
		if got := x.do(order{Op: "read", Path: fmt.Sprintf("PC/Photos/%03d.txt", i)}).Text; got != fmt.Sprint("photo ", i) {
			t.Errorf("%d holds %q", i, got)
		}
	}
	if left := x.m.Status(); left.Pending+left.Failed != 0 {
		t.Errorf("something is to be sent: %+v", left)
	}
}

// TestHelperKeeps is the process that gets killed.
func TestHelperKeeps(t *testing.T) {
	owner := os.Getenv("BURROW_KEEP_OWNER")
	if owner == "" {
		t.Skip("only for TestKilledWhileKeeping")
	}
	f, err := localfs.New(owner)
	must(t, err)
	f.Before(func(_ context.Context, op, _ string, _ int64) error {
		if op == "read" {
			time.Sleep(20 * time.Millisecond)
		}
		return nil
	})
	path, err := drive.NewMounter().Mount(bg, f, drive.Options{Dir: os.Getenv("BURROW_KEEP_STATE"), Path: os.Getenv("BURROW_KEEP_PATH")})
	must(t, err)
	(&mounted{user: &user{t: t, root: path}, t: t}).mark("PC/Photos", "+p")
	time.Sleep(time.Minute)
}

// ---------- limits ----------

type load struct {
	cpu              time.Duration
	private          int64
	threads, handles uint32
}

func measure(t *testing.T) (l load) {
	t.Helper()
	self := windows.CurrentProcess()
	var a, b, k, u windows.Filetime
	must(t, windows.GetProcessTimes(self, &a, &b, &k, &u))
	l.cpu = time.Duration((uint64(k.HighDateTime)<<32|uint64(k.LowDateTime))+(uint64(u.HighDateTime)<<32|uint64(u.LowDateTime))) * 100
	mem := struct {
		size, faults uint32
		_            [8]uintptr
		private      uintptr
	}{}
	mem.size = uint32(unsafe.Sizeof(mem))
	k32 := windows.NewLazySystemDLL("kernel32.dll")
	k32.NewProc("K32GetProcessMemoryInfo").Call(uintptr(self), uintptr(unsafe.Pointer(&mem)), uintptr(mem.size))
	l.private = int64(mem.private)
	k32.NewProc("GetProcessHandleCount").Call(uintptr(self), uintptr(unsafe.Pointer(&l.handles)))
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	must(t, err)
	defer windows.CloseHandle(snap)
	e := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err := windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		if e.ProcessID == windows.GetCurrentProcessId() {
			l.threads = e.Threads
		}
	}
	return l
}

// TestKeepingIsLean: thousands of files come down without thousands of threads, and with
// nothing to do the drive does nothing.
func TestKeepingIsLean(t *testing.T) {
	x := mount(t)
	const n = 2000
	for i := range n {
		must(t, os.WriteFile(x.own(fmt.Sprintf("PC/Photos/%04d.txt", i)), []byte("small"), 0o644))
	}
	x.list("PC")
	x.list("PC/Photos")
	time.Sleep(2 * time.Second)
	before, top := measure(t), load{}
	x.mark("PC/Photos", "+p")
	eventually(t, 120*time.Second, "all are here", func() bool {
		l := measure(t)
		top.threads, top.private, top.handles = max(top.threads, l.threads), max(top.private, l.private), max(top.handles, l.handles)
		es, _ := cloudfiles.ReadDir(x.at("PC/Photos"))
		for _, e := range es {
			if e.Partial {
				return false
			}
		}
		return len(es) == n
	})
	after := measure(t)
	t.Logf("%d files: %v of CPU, at most %d threads, %d handles, %d MB (before: %d, %d, %d MB)", n, after.cpu-before.cpu, top.threads, top.handles, top.private>>20, before.threads, before.handles, before.private>>20)
	if top.threads > before.threads+40 || top.handles > before.handles+200 || top.private > before.private+100<<20 {
		t.Error("that is too much")
	}
	time.Sleep(5 * time.Second)
	a := measure(t)
	time.Sleep(20 * time.Second)
	b := measure(t)
	t.Logf("nothing to do for 20 s: %v of CPU, %d MB", b.cpu-a.cpu, b.private>>20)
	if b.cpu-a.cpu > 200*time.Millisecond {
		t.Error("it isn't quiet")
	}
}
