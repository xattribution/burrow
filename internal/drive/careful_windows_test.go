package drive_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"burrow/internal/drive"
	"burrow/internal/drive/cloudfiles"
)

func (x *mounted) state(p string) cloudfiles.State {
	x.t.Helper()
	st, err := cloudfiles.GetState(x.at(p))
	must(x.t, err)
	return st
}

// TestStopKeepingInside: what isn't to be kept any more in a kept folder isn't kept again,
// not when something new comes and not after a restart.
func TestStopKeepingInside(t *testing.T) {
	defer drive.Hurry()()
	x := mount(t)
	for _, p := range []string{"PC", "PC/Docs", "PC/Docs/Sub"} {
		x.list(p)
	}
	x.mark("PC", "+p")
	x.comes("PC/Docs/Sub/deep.txt", "deep")
	x.mark("PC/Docs/Sub", "-p")
	x.mark("PC/Docs/b.txt", "-p")
	time.Sleep(time.Second)
	x.puts("PC/Docs/new.txt", "new")
	x.comes("PC/Docs/new.txt", "new")
	x.user.stop()
	must(t, x.m.Close(bg))
	_, err := x.m.Mount(bg, x.fs, x.opt)
	must(t, err)
	x.user = newUser(t, x.path)
	x.puts("PC/Docs/newer.txt", "newer")
	x.comes("PC/Docs/newer.txt", "newer")
	time.Sleep(2 * time.Second)
	for _, p := range []string{"PC/Docs/Sub", "PC/Docs/Sub/deep.txt", "PC/Docs/b.txt"} {
		if x.state(p).Pinned {
			t.Errorf("%s is kept again", p)
		}
	}
	if !x.state("PC/Docs/newer.txt").Pinned {
		t.Error("a new file isn't kept")
	}
}

// TestFreePartOfAFile: the space of a file that is only partly here is given back too.
func TestFreePartOfAFile(t *testing.T) {
	defer drive.Hurry()()
	x := mount(t)
	x.list("PC")
	x.list("PC/Docs")
	x.puts("PC/Docs/film.bin", strings.Repeat("0123456789abcdef", 40<<16)) // 40 MB
	eventually(t, 10*time.Second, "it is listed", func() bool { return strings.Contains(x.list("PC/Docs"), "film.bin") })
	x.do(order{Op: "range", Path: "PC/Docs/film.bin", N: 100})
	time.Sleep(time.Second)
	t.Logf("all of it is here: %v; it takes %d bytes", x.here("PC/Docs/film.bin"), cloudfiles.Takes(x.at("PC/Docs/film.bin")))
	x.mark("PC/Docs/film.bin", "+u")
	x.goes("PC/Docs/film.bin")

	x.fs.Before(func(_ context.Context, op, _ string, _ int64) error {
		if op == "read" {
			time.Sleep(200 * time.Millisecond)
		}
		return nil
	})
	x.mark("PC/Docs/film.bin", "+p")
	eventually(t, 20*time.Second, "it is on its way", func() bool { return cloudfiles.Takes(x.at("PC/Docs/film.bin")) > 0 })
	x.mark("PC/Docs/film.bin", "+u")
	x.goes("PC/Docs/film.bin")
}

// TestKeepWhatFits: a file that is too big doesn't keep the others away, those on their way
// count, and a kept file stays as it was as long as there is no room for its newer version.
func TestKeepWhatFits(t *testing.T) {
	defer drive.Hurry()()
	var free atomic.Int64
	free.Store(1<<30 + 6000)
	defer drive.DiskFree(free.Load)()
	x := mount(t)
	x.list("PC")
	x.list("PC/Docs")
	x.puts("PC/Docs/0 big.bin", strings.Repeat("b", 9000))
	small := []string{"PC/Docs/1.txt", "PC/Docs/2.txt", "PC/Docs/3.txt", "PC/Docs/4.txt", "PC/Docs/5.txt", "PC/Docs/6.txt", "PC/Docs/7.txt"}
	for _, p := range small {
		x.puts(p, "small")
	}
	x.puts("PC/Docs/y.bin", strings.Repeat("y", 5000))
	x.puts("PC/Docs/z.bin", strings.Repeat("z", 5000)) // there is room for one of them
	eventually(t, 10*time.Second, "all are listed", func() bool { return strings.Contains(x.list("PC/Docs"), "z.bin") })
	var now, most atomic.Int64
	x.fs.Before(func(_ context.Context, op, p string, _ int64) error {
		if op == "read" && (strings.HasSuffix(p, "y.bin") || strings.HasSuffix(p, "z.bin")) {
			most.Store(max(most.Load(), now.Add(1)))
			time.Sleep(time.Second)
			now.Add(-1)
		}
		return nil
	})
	x.mark("PC/Docs", "+p")
	for _, p := range small {
		x.comes(p, "small")
	}
	x.comes("PC/Docs/a.txt", "hello")
	x.comes("PC/Docs/b.txt", "bee")
	x.comes("PC/Docs/y.bin", strings.Repeat("y", 5000))
	x.comes("PC/Docs/z.bin", strings.Repeat("z", 5000))
	if most.Load() != 1 {
		t.Errorf("%d came at once, and there is room for one", most.Load())
	}
	if x.here("PC/Docs/0 big.bin") {
		t.Error("the big one is here")
	}
	free.Store(1000)
	x.puts("PC/Docs/a.txt", strings.Repeat("a newer hello ", 10))
	x.puts("PC/Docs/b.txt", "be")
	x.comes("PC/Docs/b.txt", "be") // that takes no more than there was
	if !x.here("PC/Docs/a.txt") {
		t.Error("the old one went, and the new one has no room")
	}
}

// TestKeptFileThatKeepsChanging isn't fetched again each time.
func TestKeptFileThatKeepsChanging(t *testing.T) {
	x := mount(t)
	x.list("PC")
	x.list("PC/Docs")
	x.mark("PC/Docs/a.txt", "+p")
	x.comes("PC/Docs/a.txt", "hello")
	x.puts("PC/Docs/a.txt", "the first change")
	eventually(t, 20*time.Second, "the first change is here", func() bool {
		fi, err := os.Stat(x.at("PC/Docs/a.txt"))
		return err == nil && fi.Size() == 16 && x.here("PC/Docs/a.txt")
	})
	var reads atomic.Int64
	x.fs.Before(func(_ context.Context, op, _ string, _ int64) error {
		if op == "read" {
			reads.Add(1)
		}
		return nil
	})
	for i := range 5 {
		x.puts("PC/Docs/a.txt", strings.Repeat("again ", i+3))
		time.Sleep(time.Second)
	}
	if n := reads.Load(); n != 0 || !x.here("PC/Docs/a.txt") {
		t.Errorf("fetched %d times in five seconds", n)
	}
}

// TestEarlierDamageIsRepaired: files that a version before this one left without their
// size, one freed since then and one that came back with zeros.
func TestEarlierDamageIsRepaired(t *testing.T) {
	x := mount(t)
	x.list("PC")
	x.list("PC/Docs")
	const text = "hello, but a good deal longer"
	names := []string{"PC/Docs/a.txt", "PC/Docs/b.txt"}
	for _, p := range names {
		x.do(order{Op: "read", Path: p})
		x.do(order{Op: "write", Path: p, Text: text})
		x.arrives(p, text)
	}
	x.settled()
	time.Sleep(1500 * time.Millisecond)
	was := map[string][]byte{}
	for _, p := range names {
		var id map[string]any
		must(t, json.Unmarshal(x.state(p).Identity, &id))
		delete(id, "f")
		was[p], _ = json.Marshal(id)
	}
	fi, err := os.Stat(x.at(names[1]))
	must(t, err)
	// a.txt is freed, and b.txt has zeros where it grew, with the time it had
	must(t, cloudfiles.Dehydrate(x.at(names[0]), func(int64, int64, cloudfiles.State) bool { return true }))
	x.user.stop()
	must(t, x.m.Close(bg))
	must(t, os.WriteFile(x.at(names[1]), []byte(text[:5]+strings.Repeat("\x00", len(text)-5)), 0o600))
	must(t, os.Chtimes(x.at(names[1]), fi.ModTime(), fi.ModTime()))
	for _, p := range names {
		must(t, cloudfiles.UpdatePlaceholder(x.at(p), cloudfiles.Placeholder{Identity: was[p]}, cloudfiles.UpdateOptions{KeepMetadata: true, MarkInSync: true}))
	}
	must(t, os.Remove(filepath.Join(x.opt.Dir, "fitted")))
	_, err = x.m.Mount(bg, x.fs, x.opt)
	must(t, err)
	x.user = newUser(t, x.path)
	eventually(t, 20*time.Second, "both were put right", func() bool {
		for _, p := range names {
			if st, err := cloudfiles.GetState(x.at(p)); err != nil || !strings.Contains(string(st.Identity), `"f":true`) {
				return false
			}
		}
		return true
	})
	for _, p := range names {
		if got := x.do(order{Op: "read", Path: p}).Text; got != text {
			t.Errorf("%s came back as %q", p, got)
		}
		x.owns(p, text)
	}
}

// TestGrownFileWithFewRights: a file the person can change, but not the rights of, is
// right after its space was freed too.
func TestGrownFileWithFewRights(t *testing.T) {
	x := mount(t)
	x.list("PC")
	x.list("PC/Docs")
	x.do(order{Op: "read", Path: "PC/Docs/a.txt"})
	who := os.Getenv("USERNAME")
	for _, a := range [][]string{{"/inheritance:r", "/grant:r", who + ":(M)"}, {"/setowner", "*S-1-5-18"}} {
		if out, err := exec.Command("icacls", append([]string{x.at("PC/Docs/a.txt")}, a...)...).CombinedOutput(); err != nil {
			t.Skipf("icacls: %v %s", err, out)
		}
	}
	text := strings.Repeat("much longer than it was ", 1000)
	x.do(order{Op: "write", Path: "PC/Docs/a.txt", Text: text})
	x.arrives("PC/Docs/a.txt", text)
	x.settled()
	time.Sleep(1500 * time.Millisecond)
	must(t, cloudfiles.Dehydrate(x.at("PC/Docs/a.txt"), nil))
	if got := x.do(order{Op: "read", Path: "PC/Docs/a.txt"}).Text; got != text {
		t.Errorf("%d bytes came back, %d of them zeros", len(got), strings.Count(got, "\x00"))
	}
}

// TestRenameFolderAfterSaving: what was saved in it a moment before arrives under its new
// name.
func TestRenameFolderAfterSaving(t *testing.T) {
	x := mount(t)
	for _, p := range []string{"PC", "PC/Docs", "PC/Docs/Sub"} {
		x.list(p)
	}
	x.do(order{Op: "read", Path: "PC/Docs/Sub/deep.txt"})
	for i, wait := range []time.Duration{0, 1500 * time.Millisecond} { // before it is noticed, and before it is sent
		from, to := []string{"PC/Docs/Sub", "PC/Docs/New"}[i], []string{"PC/Docs/New", "PC/Docs/Newer"}[i]
		text := "saved " + to
		x.do(order{Op: "write", Path: from + "/deep.txt", Text: text})
		time.Sleep(wait)
		x.do(order{Op: "rename", Path: from, To: to})
		x.arrives(to+"/deep.txt", text)
		x.settled()
	}
}

// TestOwnerChangesCase: only upper and lower case of a name change.
func TestOwnerChangesCase(t *testing.T) {
	x := mount(t)
	x.list("PC")
	x.list("PC/Docs")
	x.fs.Before(func(_ context.Context, _, p string, _ int64) error {
		if strings.HasSuffix(p, "a.txt") { // as on a system where that is another file
			return drive.ErrNotExist
		}
		return nil
	})
	must(t, os.Rename(x.own("PC/Docs/a.txt"), x.own("PC/Docs/A.txt")))
	x.fs.Changed("PC/Docs")
	time.Sleep(2 * time.Second)
	if r := x.within(30*time.Second, order{Op: "read", Path: "PC/Docs/a.txt"}); r.Err != "" || r.Text != "hello" {
		t.Errorf("it opens as %q: %s", r.Text, r.Err)
	}
	x.do(order{Op: "write", Path: "PC/Docs/a.txt", Text: "edited here"})
	x.arrives("PC/Docs/A.txt", "edited here")
	x.settled()
}

// TestRefusedFolderIsLeftAlone: a new folder its device doesn't take isn't asked for again
// for every file in it.
func TestRefusedFolderIsLeftAlone(t *testing.T) {
	x := mount(t)
	x.list("PC")
	x.list("PC/Docs")
	var asked atomic.Int64
	x.fs.Before(func(_ context.Context, op, _ string, _ int64) error {
		if op == "mkdir" {
			asked.Add(1)
			return drive.ErrReadOnly
		}
		return nil
	})
	x.do(order{Op: "mkdir", Path: "PC/Docs/@eaDir"})
	for _, n := range []string{"1", "2", "3", "4", "5", "6"} {
		x.do(order{Op: "write", Path: "PC/Docs/@eaDir/" + n, Text: n})
	}
	time.Sleep(10 * time.Second)
	if n := asked.Load(); n != 1 {
		t.Errorf("asked %d times in ten seconds", n)
	}
	// once it may, all of it goes
	x.fs.Before(nil)
	x.fs.SetOnline("PC", false)
	x.fs.SetOnline("PC", true)
	x.arrives("PC/Docs/@eaDir/6", "6")
}
