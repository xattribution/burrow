package drive_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"burrow/internal/drive"
	"burrow/internal/drive/localfs"
)

var bg = context.Background()

type world struct {
	t     *testing.T
	owner string // the folder the "devices" live in
	fs    *localfs.FS
	opt   drive.Options
	d     *drive.Drive
}

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{t: t, owner: t.TempDir()}
	for _, p := range []string{"PC/Docs/Sub", "PC/Photos", "NAS/Films"} {
		must(t, os.MkdirAll(filepath.Join(w.owner, p), 0o755))
	}
	w.put("PC/Docs/a.txt", "hello")
	w.put("PC/Docs/b.txt", "bee")
	w.put("PC/Docs/Sub/deep.txt", "deep")
	var err error
	w.fs, err = localfs.New(w.owner)
	must(t, err)
	w.opt = drive.Options{Dir: t.TempDir(), DeviceName: "Laptop", CacheLimit: 64 << 20, Log: logger(t)}
	w.start()
	t.Cleanup(func() { w.d.CloseNow(); w.fs.Close() })
	return w
}

// logger logs to a test, and to nobody once the test is over.
func logger(t *testing.T) func(string, ...any) {
	var mu sync.Mutex
	over := false
	t.Cleanup(func() { mu.Lock(); over = true; mu.Unlock() })
	return func(f string, a ...any) {
		mu.Lock()
		defer mu.Unlock()
		if !over {
			t.Logf(time.Now().Format("15:04:05.000 ")+f, a...)
		}
	}
}

func (w *world) start() {
	w.t.Helper()
	d, err := drive.NewDrive(w.fs, w.opt)
	must(w.t, err)
	w.d = d
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (w *world) path(p string) string { return filepath.Join(w.owner, filepath.FromSlash(p)) }
func (w *world) put(p, s string)      { w.t.Helper(); must(w.t, os.WriteFile(w.path(p), []byte(s), 0o644)) }

func (w *world) has(p string) (string, bool) {
	b, err := os.ReadFile(w.path(p))
	return string(b), err == nil
}

func (w *world) names(p string) string {
	w.t.Helper()
	l, err := w.d.List(bg, p)
	must(w.t, err)
	var n []string
	for _, i := range l {
		n = append(n, i.Name)
	}
	return strings.Join(n, " ")
}

func (w *world) read(p string) (string, error) {
	f, err := w.d.Open(bg, p, os.O_RDONLY)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b := make([]byte, f.Size())
	n, err := f.ReadAt(bg, b, 0)
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return string(b[:n]), err
}

func (w *world) write(p, s string) {
	w.t.Helper()
	f, err := w.d.Open(bg, p, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	must(w.t, err)
	_, err = f.WriteAt(bg, []byte(s), 0)
	must(w.t, err)
	must(w.t, f.Close())
}

func eventually(t *testing.T, limit time.Duration, what string, f func() bool) {
	t.Helper()
	for end := time.Now().Add(limit); !f(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("after %s, still not: %s", limit, what)
		}
	}
}

func (w *world) arrives(p, want string) {
	w.t.Helper()
	eventually(w.t, 6*time.Second, p+" holds "+want, func() bool { s, ok := w.has(p); return ok && s == want })
}

func (w *world) trashed(name string) bool {
	m, _ := filepath.Glob(filepath.Join(w.owner, localfs.Trash, "*-"+name))
	return len(m) > 0
}

func TestListReadWrite(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	if got := w.names(""); got != "NAS PC" {
		t.Fatalf("top: %q", got)
	}
	if got := w.names("PC/Docs"); got != "Sub a.txt b.txt" {
		t.Fatalf("folder: %q", got)
	}
	if s, err := w.read("PC/Docs/a.txt"); err != nil || s != "hello" {
		t.Fatalf("read %q, %v", s, err)
	}
	w.write("PC/Docs/new.txt", "fresh")
	if s, err := w.read("PC/Docs/new.txt"); err != nil || s != "fresh" { // at once, before it is sent
		t.Fatalf("read back %q, %v", s, err)
	}
	if got := w.names("PC/Docs"); got != "Sub a.txt b.txt new.txt" {
		t.Fatalf("with an edit on its way: %q", got)
	}
	w.arrives("PC/Docs/new.txt", "fresh")
	w.write("PC/Docs/a.txt", "changed")
	w.arrives("PC/Docs/a.txt", "changed")
	if !w.trashed("a.txt") {
		t.Fatal("the old version isn't in the owner's trash")
	}
	eventually(t, 3*time.Second, "the outbox is empty", func() bool { return len(w.d.Outgoing()) == 0 })
	if s, err := w.read("PC/Docs/a.txt"); err != nil || s != "changed" {
		t.Fatalf("after sending %q, %v", s, err)
	}
}

func TestEditInPlaceKeepsTheRest(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	big := make([]byte, 1<<20+77)
	rand.New(rand.NewSource(1)).Read(big)
	w.put("PC/Docs/big.bin", string(big))
	f, err := w.d.Open(bg, "PC/Docs/big.bin", os.O_RDWR)
	must(t, err)
	_, err = f.WriteAt(bg, []byte("XYZ"), 600_000)
	must(t, err)
	must(t, f.Truncate(bg, 1<<20))
	must(t, f.Close())
	copy(big[600_000:], "XYZ")
	w.arrives("PC/Docs/big.bin", string(big[:1<<20]))
}

func TestOfflineIsNotDeleted(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.names("PC/Docs")
	w.names("PC/Docs/Sub")
	if _, err := w.read("PC/Docs/a.txt"); err != nil {
		t.Fatal(err)
	}
	w.fs.SetOnline("PC", false)
	for range 2 {
		start := time.Now()
		if got := w.names("PC/Docs"); got != "Sub a.txt b.txt" {
			t.Fatalf("names while offline: %q", got)
		}
		if s, err := w.read("PC/Docs/a.txt"); err != nil || s != "hello" {
			t.Fatalf("a file read before: %q, %v", s, err)
		}
		if _, err := w.read("PC/Docs/b.txt"); !errors.Is(err, drive.ErrOffline) {
			t.Fatalf("a file never read: %v", err)
		}
		if _, err := w.d.List(bg, "PC/Photos"); !errors.Is(err, drive.ErrOffline) {
			t.Fatalf("a folder never listed: %v", err)
		}
		if err := w.d.Remove(bg, "PC/Docs/a.txt", false); !errors.Is(err, drive.ErrOffline) {
			t.Fatalf("remove: %v", err)
		}
		if took := time.Since(start); took > time.Second {
			t.Fatalf("offline answers took %s", took)
		}
		w.d.CloseNow() // and the same after a restart
		w.start()
	}
}

func TestDeviceGoesAwayMidRead(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.put("PC/Docs/film.mp4", strings.Repeat("x", 3<<20))
	w.names("PC/Docs")
	w.fs.Before(func(ctx context.Context, op, p string, off int64) error {
		if op == "read" && off > 0 {
			<-ctx.Done() // silent, like a device that was unplugged
			return ctx.Err()
		}
		return nil
	})
	f, err := w.d.Open(bg, "PC/Docs/film.mp4", os.O_RDONLY)
	must(t, err)
	defer f.Close()
	b := make([]byte, 1000)
	_, err = f.ReadAt(bg, b, 0)
	must(t, err)
	time.AfterFunc(300*time.Millisecond, func() { w.fs.SetOnline("PC", false) })
	start := time.Now()
	_, err = f.ReadAt(bg, b, 2<<20)
	if !errors.Is(err, drive.ErrOffline) || time.Since(start) > 2*time.Second {
		t.Fatalf("%v after %s", err, time.Since(start))
	}
}

func TestSilentDeviceTimesOut(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.names("PC")
	w.names("PC/Docs")
	w.fs.Before(func(ctx context.Context, op, p string, off int64) error {
		if op == "read" || op == "list" {
			select {} // doesn't even listen to ctx
		}
		return nil
	})
	start := time.Now()
	if _, err := w.d.List(bg, "PC/Photos"); !errors.Is(err, drive.ErrTimeout) || time.Since(start) > 4*time.Second {
		t.Fatalf("list: %v after %s", err, time.Since(start))
	}
	start = time.Now()
	if _, err := w.read("PC/Docs/b.txt"); !errors.Is(err, drive.ErrTimeout) || time.Since(start) > 12*time.Second {
		t.Fatalf("read: %v after %s", err, time.Since(start))
	}
}

func TestSaveByRename(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	var creates atomic.Int32
	w.fs.Before(func(_ context.Context, op, p string, _ int64) error {
		if op == "create" || op == "rename" || op == "remove" {
			creates.Add(1)
		}
		return nil
	})
	w.write("PC/Docs/.a.txt.tmp", "saved")
	must(t, w.d.Rename(bg, "PC/Docs/.a.txt.tmp", "PC/Docs/a.txt"))
	if s, _ := w.read("PC/Docs/a.txt"); s != "saved" {
		t.Fatalf("right after: %q", s)
	}
	w.arrives("PC/Docs/a.txt", "saved")
	if creates.Load() != 0 {
		t.Fatal("the owner saw the temporary file; it should get one replacement")
	}
	if !w.trashed("a.txt") {
		t.Fatal("the old version isn't in the owner's trash")
	}
}

func TestConflictKeepsBoth(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.names("PC/Docs")
	w.fs.SetOnline("PC", false)
	w.write("PC/Docs/a.txt", "from here")
	w.write("PC/Docs/b.txt", "bee two")
	w.put("PC/Docs/a.txt", "from there, longer")
	time.Sleep(1500 * time.Millisecond)
	if o := w.d.Outgoing(); len(o) != 2 || o[0].State != "waiting" {
		t.Fatalf("outbox: %+v", o)
	}
	w.d.CloseNow() // edits outlive a restart
	w.start()
	if s, _ := w.read("PC/Docs/a.txt"); s != "from here" {
		t.Fatalf("while waiting: %q", s)
	}
	w.fs.SetOnline("PC", true)
	w.arrives("PC/Docs/a (from Laptop).txt", "from here")
	w.arrives("PC/Docs/b.txt", "bee two")
	if s, _ := w.has("PC/Docs/a.txt"); s != "from there, longer" {
		t.Fatalf("the other version is gone: %q", s)
	}
	eventually(t, 3*time.Second, "both names listed", func() bool { return w.names("PC/Docs") == "Sub a (from Laptop).txt a.txt b.txt" })
}

func TestLostAnswerIsNotAConflict(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.names("PC/Docs")
	lossy := &losesAnswers{FS: w.fs}
	w.d.CloseNow()
	d, err := drive.NewDrive(lossy, w.opt)
	must(t, err)
	w.d = d
	w.write("PC/Docs/a.txt", "one")
	w.write("PC/Docs/c.txt", "two")
	eventually(t, 15*time.Second, "the outbox is empty", func() bool { return len(w.d.Outgoing()) == 0 })
	es, _ := os.ReadDir(w.path("PC/Docs"))
	var names []string
	for _, e := range es {
		names = append(names, e.Name())
	}
	if !slices.Equal(names, []string{"Sub", "a.txt", "b.txt", "c.txt"}) {
		t.Fatalf("the owner has %q", names)
	}
	w.arrives("PC/Docs/a.txt", "one")
}

// losesAnswers stores the first try of everything, then says it failed.
type losesAnswers struct {
	*localfs.FS
	mu   sync.Mutex
	seen map[string]bool
}

func (l *losesAnswers) lose(p string, i drive.Info, err error) (drive.Info, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err == nil && !l.seen[p] {
		if l.seen == nil {
			l.seen = map[string]bool{}
		}
		l.seen[p] = true
		return drive.Info{}, errors.New("connection reset")
	}
	return i, err
}

func (l *losesAnswers) Create(c context.Context, p string, r io.Reader, n int64, m time.Time) (drive.Info, error) {
	i, err := l.FS.Create(c, p, r, n, m)
	return l.lose(p, i, err)
}

func (l *losesAnswers) Replace(c context.Context, p string, r io.Reader, n int64, m time.Time, v drive.Version) (drive.Info, error) {
	i, err := l.FS.Replace(c, p, r, n, m, v)
	return l.lose(p, i, err)
}

func TestFailedEditsAreKept(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.names("PC/Docs/Sub")
	w.fs.Before(func(_ context.Context, op, p string, _ int64) error {
		if op == "create" && strings.HasSuffix(p, "full.txt") {
			return drive.ErrNoSpace
		}
		return nil
	})
	w.write("PC/Docs/full.txt", "a lot")
	must(t, os.RemoveAll(w.path("PC/Docs/Sub")))
	w.write("PC/Docs/Sub/orphan.txt", "alone")
	eventually(t, 5*time.Second, "both failed", func() bool {
		o := w.d.Outgoing()
		return len(o) == 2 && o[0].State == "failed" && o[1].State == "failed"
	})
	for _, o := range w.d.Outgoing() {
		if o.Error == "" {
			t.Fatal("a failed edit doesn't say why")
		}
		if strings.HasSuffix(o.Path, "orphan.txt") {
			to := filepath.Join(t.TempDir(), "saved.txt")
			must(t, w.d.SaveTo(o.ID, to))
			if b, _ := os.ReadFile(to); string(b) != "alone" {
				t.Fatalf("saved %q", b)
			}
		}
	}
	w.fs.Before(nil)
	must(t, w.d.Retry(w.d.Outgoing()[0].ID))
	w.arrives("PC/Docs/full.txt", "a lot")
}

func TestCrashWhileWriting(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	f, err := w.d.Open(bg, "PC/Docs/half.txt", os.O_WRONLY|os.O_CREATE)
	must(t, err)
	_, err = f.WriteAt(bg, []byte("half"), 0)
	must(t, err)
	w.d.CloseNow() // with the file still open
	w.start()
	o := w.d.Outgoing()
	if len(o) != 1 || o[0].State != "failed" || !strings.Contains(o[0].Error, "incomplete") {
		t.Fatalf("outbox: %+v", o)
	}
	time.Sleep(1200 * time.Millisecond)
	if _, ok := w.has("PC/Docs/half.txt"); ok {
		t.Fatal("half a file was sent")
	}
	f.Close()
}

// On Windows the edits are files of the folder itself.
func TestFilesSentFromWhereTheyAre(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	src := filepath.Join(t.TempDir(), "a.txt")
	must(t, os.WriteFile(src, []byte("version two"), 0o600))
	i, err := w.d.Stat(bg, "PC/Docs/a.txt")
	must(t, err)
	v := i.Version()
	must(t, w.d.SendFile("PC/Docs/a.txt", src, &v))
	w.arrives("PC/Docs/a.txt", "version two")
	eventually(t, 3*time.Second, "the outbox is empty", func() bool { return len(w.d.Outgoing()) == 0 })
	if b, _ := os.ReadFile(src); string(b) != "version two" {
		t.Fatal("the file itself was touched")
	}
	// one that changes while it is sent never arrives half and half
	var once sync.Once
	w.fs.Before(func(_ context.Context, op, p string, _ int64) (err error) {
		if op == "create" {
			once.Do(func() { err = os.WriteFile(src, []byte("version three"), 0o600) })
			return err
		}
		return nil
	})
	must(t, w.d.SendFile("PC/Docs/new.txt", src, nil))
	w.arrives("PC/Docs/new.txt", "version three")
	must(t, w.d.SendFile("PC/loose.txt", src, nil)) // no shared folder: it stays and says so
	eventually(t, 5*time.Second, "it failed", func() bool { o := w.d.Outgoing(); return len(o) == 1 && o[0].State == "failed" && o[0].Error != "" })
}

// halfway calls then once, when half of a new file was read.
type halfway struct {
	*localfs.FS
	then func()
	once sync.Once
}

func (h *halfway) Create(ctx context.Context, p string, r io.Reader, size int64, at time.Time) (drive.Info, error) {
	half := io.LimitReader(r, size/2)
	return h.FS.Create(ctx, p, io.MultiReader(half, readerFunc(func(b []byte) (int, error) { h.once.Do(h.then); return r.Read(b) })), size, at)
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(b []byte) (int, error) { return f(b) }

// TestRewrittenInPlace: some programs change a file and put its time back. It neither
// arrives half and half nor passes for the one that was sent before.
func TestRewrittenInPlace(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.names("PC/Docs")
	src := filepath.Join(t.TempDir(), "source")
	one, two := strings.Repeat("A", 1<<20), strings.Repeat("B", 1<<20)
	at := time.Now().Add(-time.Hour).Truncate(time.Second)
	put := func(s string) {
		f, err := os.OpenFile(src, os.O_WRONLY|os.O_CREATE, 0o600)
		must(t, err)
		_, err = f.WriteString(s)
		must(t, err)
		must(t, f.Close())
		must(t, os.Chtimes(src, at, at))
	}
	put(one)
	w.d.CloseNow()
	var err error
	w.d, err = drive.NewDrive(&halfway{FS: w.fs, then: func() { put(two) }}, w.opt)
	must(t, err)
	must(t, w.d.SendFile("PC/Docs/song.mp3", src, nil))
	eventually(t, 10*time.Second, "the outbox is empty", func() bool { return len(w.d.Outgoing()) == 0 })
	if got, _ := w.has("PC/Docs/song.mp3"); got != two {
		t.Fatalf("it arrived with %d of the old and %d of the new", strings.Count(got, "A"), strings.Count(got, "B"))
	}

	// the owner has it, only the answer was lost, and then it is changed like that
	put(one)
	var lost atomic.Bool
	lost.Store(true)
	w.fs.Before(func(_ context.Context, op, p string, _ int64) error {
		if op == "stat" && lost.Load() && strings.HasSuffix(p, "two.mp3") {
			return drive.ErrTimeout
		}
		return nil
	})
	must(t, os.WriteFile(w.path("PC/Docs/two.mp3"), []byte(one), 0o600)) // where the first try got to
	must(t, os.Chtimes(w.path("PC/Docs/two.mp3"), at, at))
	must(t, w.d.SendFile("PC/Docs/two.mp3", src, nil))
	eventually(t, 10*time.Second, "one try failed", func() bool { o := w.d.Outgoing(); return len(o) == 1 && o[0].Error != "" })
	put(two)
	lost.Store(false)
	eventually(t, 10*time.Second, "the outbox is empty", func() bool { return len(w.d.Outgoing()) == 0 })
	if got, _ := w.has("PC/Docs/two.mp3"); got != two {
		t.Fatal("the change is lost")
	}
}

// TestTouchedAllTheTime: a program that only touches a file each time it is read doesn't keep
// it from its owner for good.
func TestTouchedAllTheTime(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	src := filepath.Join(t.TempDir(), "source")
	must(t, os.WriteFile(src, []byte("the same"), 0o600))
	mode := os.FileMode(0o600)
	w.fs.Before(func(_ context.Context, op, _ string, _ int64) error {
		if op == "create" {
			time.Sleep(20 * time.Millisecond)
			mode ^= 0o040
			return os.Chmod(src, mode)
		}
		return nil
	})
	must(t, w.d.SendFile("PC/Docs/touched.txt", src, nil))
	eventually(t, 30*time.Second, "it arrived", func() bool { got, _ := w.has("PC/Docs/touched.txt"); return got == "the same" })
	eventually(t, 5*time.Second, "the outbox is empty", func() bool { return len(w.d.Outgoing()) == 0 })
}

func TestFixedLevelsAndJunk(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	calls := map[string]bool{}
	var mu sync.Mutex
	w.fs.Before(func(_ context.Context, op, p string, _ int64) error {
		mu.Lock()
		calls[op+" "+p] = true
		mu.Unlock()
		return nil
	})
	w.names("PC")
	for name, err := range map[string]error{
		"mkdir device": w.d.Mkdir(bg, "New"), "mkdir share": w.d.Mkdir(bg, "PC/New"),
		"rename device": w.d.Rename(bg, "PC", "PC2"), "rename share": w.d.Rename(bg, "PC/Docs", "PC/Docs2"),
		"remove share": w.d.Remove(bg, "PC/Photos", true),
	} {
		if !errors.Is(err, drive.ErrFixed) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, p := range []string{".DS_Store", "PC/Docs/.DS_Store", "PC/Docs/._a.txt", "PC/Docs/desktop.ini"} {
		if _, err := w.d.Stat(bg, p); !errors.Is(err, drive.ErrNotExist) {
			t.Fatalf("%s: %v", p, err)
		}
		w.write(p, "junk")
		if s, err := w.read(p); err != nil || s != "junk" {
			t.Fatalf("%s: %q, %v", p, s, err)
		}
	}
	if got := w.names("PC/Docs"); got != "Sub a.txt b.txt" {
		t.Fatalf("junk is listed: %q", got)
	}
	time.Sleep(1300 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	for c := range calls {
		if strings.Contains(c, "DS_Store") || strings.Contains(c, "._a") || strings.Contains(c, "desktop.ini") {
			t.Errorf("the owner was asked: %s", c)
		}
	}
}

func TestRenameAndRemove(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.names("PC/Docs/Sub")
	must(t, w.d.Rename(bg, "PC/Docs/Sub", "PC/Docs/Moved"))
	if s, err := w.read("PC/Docs/Moved/deep.txt"); err != nil || s != "deep" {
		t.Fatalf("%q, %v", s, err)
	}
	if _, err := w.d.Stat(bg, "PC/Docs/Sub"); !errors.Is(err, drive.ErrNotExist) {
		t.Fatalf("the old name: %v", err)
	}
	if err := w.d.Remove(bg, "PC/Docs/Moved", true); !errors.Is(err, drive.ErrNotEmpty) {
		t.Fatalf("a full folder: %v", err)
	}
	if err := w.d.Rename(bg, "PC/Docs/a.txt", "NAS/Films/a.txt"); !errors.Is(err, drive.ErrCrossDevice) {
		t.Fatalf("across devices: %v", err)
	}
	// A folder that looks empty here but got a file on its device a moment ago.
	must(t, w.d.Mkdir(bg, "PC/Docs/Empty"))
	w.names("PC/Docs/Empty")
	w.put("PC/Docs/Empty/precious.txt", "x")
	if err := w.d.Remove(bg, "PC/Docs/Empty", true); !errors.Is(err, drive.ErrNotEmpty) {
		t.Fatalf("a folder that filled up: %v", err)
	}
	must(t, w.d.Remove(bg, "PC/Docs/Moved/deep.txt", false))
	must(t, w.d.Remove(bg, "PC/Docs/Moved", true))
	if _, err := os.Stat(w.path("PC/Docs/Moved")); err == nil {
		t.Fatal("still there")
	}
	// an edit follows its folder
	w.fs.SetOnline("PC", true)
	must(t, w.d.Mkdir(bg, "PC/Docs/One"))
	w.write("PC/Docs/One/note.txt", "note")
	must(t, w.d.Rename(bg, "PC/Docs/One", "PC/Docs/Two"))
	w.arrives("PC/Docs/Two/note.txt", "note")
}

func TestChangesShow(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.names("PC/Docs")
	w.put("PC/Docs/c.txt", "sea")
	w.fs.Changed("PC/Docs")
	eventually(t, 2*time.Second, "the new file is listed", func() bool { return w.names("PC/Docs") == "Sub a.txt b.txt c.txt" })
	if _, err := w.read("PC/Docs/a.txt"); err != nil {
		t.Fatal(err)
	}
	w.put("PC/Docs/a.txt", "another text")
	w.fs.Changed("PC/Docs")
	eventually(t, 2*time.Second, "the new content is read", func() bool { s, _ := w.read("PC/Docs/a.txt"); return s == "another text" })
	must(t, os.Remove(w.path("PC/Docs/b.txt")))
	w.fs.Changed("PC/Docs")
	eventually(t, 2*time.Second, "the removed file is gone", func() bool { return w.names("PC/Docs") == "Sub a.txt c.txt" })
	// a file that changed without a word: the reader gets the new one, never a mix
	f, err := w.d.Open(bg, "PC/Docs/c.txt", os.O_RDONLY)
	must(t, err)
	defer f.Close()
	w.put("PC/Docs/c.txt", "ocean")
	b := make([]byte, 5)
	if _, err := f.ReadAt(bg, b, 0); err != nil && !errors.Is(err, io.EOF) || string(b) != "ocean" {
		t.Fatalf("%q, %v", b, err)
	}
}

func TestBlockCache(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.d.CloseNow()
	w.opt.CacheLimit = 3 << 20
	w.start()
	big := make([]byte, 5<<20)
	rand.New(rand.NewSource(2)).Read(big)
	w.put("PC/Docs/big.bin", string(big))
	for range 2 {
		f, err := w.d.Open(bg, "PC/Docs/big.bin", os.O_RDONLY)
		must(t, err)
		got, err := io.ReadAll(io.NewSectionReader(readerAt{f}, 0, f.Size()))
		must(t, err)
		if !bytes.Equal(got, big) {
			t.Fatal("wrong bytes")
		}
		f.Close()
	}
	if n := drive.BlocksOnDisk(w.opt.Dir); n == 0 || n > 6 {
		t.Fatalf("%d blocks on disk, the limit allows 5", n)
	}
	// a damaged block is read again, not handed out
	w.d.CloseNow()
	m, _ := filepath.Glob(filepath.Join(w.opt.Dir, "blocks", "*", "*", "*"))
	for _, p := range m {
		fi, _ := os.Stat(p)
		must(t, os.WriteFile(p, make([]byte, fi.Size()), 0o600))
	}
	w.start()
	if s, err := w.read("PC/Docs/big.bin"); err != nil || s != string(big) {
		t.Fatalf("after damage: %v", err)
	}
}

type readerAt struct{ f *drive.File }

func (r readerAt) ReadAt(p []byte, off int64) (int, error) { return r.f.ReadAt(bg, p, off) }

func TestDamagedCacheIsRebuilt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.fs.SetOnline("PC", true)
	w.names("PC/Docs")
	w.fs.SetOnline("PC", false)
	w.write("PC/Docs/kept.txt", "kept")
	w.d.CloseNow()
	must(t, os.WriteFile(filepath.Join(w.opt.Dir, "folders.db"), []byte(strings.Repeat("garbage ", 4000)), 0o600))
	w.start()
	if o := w.d.Outgoing(); len(o) != 1 {
		t.Fatalf("the outbox went with the cache: %+v", o)
	}
	w.fs.SetOnline("PC", true)
	w.arrives("PC/Docs/kept.txt", "kept")
	if _, err := drive.NewDrive(w.fs, w.opt); err == nil || !strings.Contains(err.Error(), "already running") {
		t.Fatalf("two drives on one cache: %v", err)
	}
}

func TestFromName(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"report.docx": "report (from My-PC).docx", "Makefile": "Makefile (from My-PC)", ".env": ".env (from My-PC)",
	} {
		if got := drive.FromName(in, "My/PC", 1); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
	if got := drive.FromName(strings.Repeat("ü", 126)+".txt", "PC", 2); len(got) > 255 || !strings.HasSuffix(got, " (from PC 2).txt") {
		t.Errorf("%d bytes: %q", len(got), got)
	}
}

func TestManyWritersAndReaders(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Go(func() {
			r := rand.New(rand.NewSource(int64(g)))
			for n := range 25 {
				p := "PC/Docs/f" + string(rune('a'+r.Intn(5)))
				switch r.Intn(5) {
				case 0, 1:
					f, err := w.d.Open(bg, p, os.O_RDWR|os.O_CREATE)
					if err == nil {
						_, _ = f.WriteAt(bg, []byte{byte(n)}, int64(r.Intn(100)))
						f.Close()
					}
				case 2:
					_, _ = w.read(p)
				case 3:
					_ = w.d.Rename(bg, p, "PC/Docs/f"+string(rune('a'+r.Intn(5))))
				case 4:
					_ = w.d.Remove(bg, p, false)
				}
				time.Sleep(time.Duration(r.Intn(60)) * time.Millisecond)
			}
		})
	}
	wg.Wait()
	ctx, cancel := context.WithTimeout(bg, 20*time.Second)
	defer cancel()
	w.d.Drain(ctx)
	if o := w.d.Outgoing(); len(o) != 0 {
		t.Fatalf("left in the outbox: %+v", o)
	}
	for _, n := range strings.Fields(w.names("PC/Docs")) {
		if !strings.HasPrefix(n, "f") {
			continue
		}
		here, err := w.read("PC/Docs/" + n)
		there, _ := w.has("PC/Docs/" + n)
		if err != nil || here != there {
			t.Errorf("%s: %q here, %q there, %v", n, here, there, err)
		}
	}
}

// A slow device isn't a silent one: a read may take longer than the limit as long as
// bytes keep coming.
func TestSlowDeviceIsPatientlyRead(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.names("PC/Docs")
	w.fs.Before(func(ctx context.Context, op, p string, off int64) error {
		for i := 0; op == "read" && i < 12; i++ {
			drive.Progress(ctx)
			time.Sleep(time.Second)
		}
		return ctx.Err()
	})
	if s, err := w.read("PC/Docs/b.txt"); err != nil || s != "bee" {
		t.Fatalf("%q, %v", s, err)
	}
}

// late answers a listing with how the folder was before something was done in it.
type late struct {
	*localfs.FS
	mu   sync.Mutex
	then func()
}

func (f *late) List(c context.Context, p string) ([]drive.Info, error) {
	l, err := f.FS.List(c, p)
	f.mu.Lock()
	then := f.then
	f.mu.Unlock()
	if p == "PC/Docs" && then != nil {
		then()
	}
	return l, err
}

// A folder that is worked in while it is read again: what was just made stays.
func TestOldAnswersNeverHideWhatWasMade(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.d.CloseNow()
	f := &late{FS: w.fs}
	d, err := drive.NewDrive(f, w.opt)
	must(t, err)
	w.d = d
	_, err = d.List(bg, "PC/Docs")
	must(t, err)
	made := make(chan string, 8)
	n := 0
	f.mu.Lock()
	f.then = func() {
		if n < 8 {
			p := "PC/Docs/new" + string(rune('0'+n))
			n++
			if err := d.Mkdir(bg, p); err != nil {
				t.Error(err)
			}
			made <- p
		}
	}
	f.mu.Unlock()
	w.put("PC/Docs/from the owner.txt", "x")
	var there []string
	for end := time.Now().Add(20 * time.Second); len(there) < 8 || !d.Holds("PC/Docs/from the owner.txt"); time.Sleep(200 * time.Microsecond) {
		if time.Now().After(end) {
			t.Fatal("it never got to the end: ", there)
		}
		select {
		case p := <-made:
			there = append(there, p)
		default:
		}
		for _, p := range there {
			if !d.Holds(p) {
				t.Fatal(p, " is gone after ", len(there))
			}
		}
		if len(there) < 8 {
			go d.List(bg, "PC/Docs")
		}
	}
}
