package drive_test

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"burrow/internal/drive"
	"burrow/internal/product"
)

func mountHome(t *testing.T) string {
	home := filepath.Join(t.TempDir(), "home folder")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "data"))
	must(t, os.MkdirAll(filepath.Join(home, "config", "gtk-3.0"), 0o700))
	must(t, os.MkdirAll(filepath.Join(home, "data"), 0o700))
	must(t, os.WriteFile(filepath.Join(home, "config", "gtk-3.0", "bookmarks"), []byte("file:///srv/music Music\n"), 0o600))
	must(t, os.WriteFile(filepath.Join(home, "data", "user-places.xbel"), []byte(places), 0o600))
	return home
}

const places = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE xbel>
<xbel xmlns:bookmark="http://www.freedesktop.org/standards/desktop-bookmarks">
 <bookmark href="file:///srv/music">
  <title>Music</title>
 </bookmark>
</xbel>
`

func leftBehind(path string) string {
	if b, _ := os.ReadFile("/proc/self/mountinfo"); strings.Contains(string(b), " "+strings.ReplaceAll(path, " ", `\040`)+" ") {
		return "a mount"
	}
	home := filepath.Dir(path)
	if b, _ := os.ReadFile(filepath.Join(home, "config", "gtk-3.0", "bookmarks")); string(b) != "file:///srv/music Music\n" {
		return "a GTK bookmark: " + string(b)
	}
	if b, _ := os.ReadFile(filepath.Join(home, "data", "user-places.xbel")); string(b) != places {
		return "a KDE bookmark: " + string(b)
	}
	return ""
}

func diagnose(t *testing.T, _ string) {
	b, _ := exec.Command("sh", "-c", "grep fuse /proc/self/mountinfo; dmesg 2>/dev/null | tail -5").CombinedOutput()
	t.Logf("%s", b)
}

func TestBookmarks(t *testing.T) {
	x := mount(t)
	home := filepath.Dir(x.path)
	gtk, _ := os.ReadFile(filepath.Join(home, "config", "gtk-3.0", "bookmarks"))
	if want := "file:///srv/music Music\nfile://" + strings.ReplaceAll(x.path, " ", "%20") + " " + product.Name + "\n"; string(gtk) != want {
		t.Errorf("GTK: %q, want %q", gtk, want)
	}
	kde, _ := os.ReadFile(filepath.Join(home, "data", "user-places.xbel"))
	if strings.Count(string(kde), "<title>"+product.Name+"</title>") != 1 || !strings.HasSuffix(string(kde), "</xbel>\n") {
		t.Errorf("KDE: %s", kde)
	}
}

// A crash leaves a dead mount that fails every access. The next start clears it.
func TestMountAfterCrash(t *testing.T) {
	x := mount(t)
	pid := x.crashable(t)
	if _, err := os.ReadDir(pid); err == nil {
		t.Fatal("the crashed mount still answers")
	}
	m := drive.NewMounter()
	opt := x.opt
	opt.Dir, opt.Path = filepath.Join(filepath.Dir(x.path), "state2"), pid
	p, err := m.Mount(bg, x.fs, opt)
	must(t, err)
	defer m.Unmount(bg)
	x.user.root = p
	if got := x.list(""); got != "NAS PC" {
		t.Fatalf("%q", got)
	}
}

// crashable mounts from a process that is then killed.
func (x *mounted) crashable(t *testing.T) string {
	home := filepath.Dir(x.path)
	at := filepath.Join(home, "Crashed")
	bin := filepath.Join(home, "drive-test")
	out, err := exec.Command("go", "build", "-o", bin, "burrow/cmd/burrow-drive-test").CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	src := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(src, "Old", "Share"), 0o755))
	c := exec.Command(bin, "-from", src, "-at", at, "-cache", filepath.Join(home, "state2"))
	in, err := c.StdinPipe()
	must(t, err)
	defer in.Close()
	said, err := c.StderrPipe()
	must(t, err)
	must(t, c.Start())
	// It says so once it is done mounting. Until then it uses its own drive, and Linux can't
	// end a program that waits for itself.
	for l := bufio.NewScanner(said); l.Scan(); {
		if strings.Contains(l.Text(), "the drive is at") {
			break
		}
	}
	eventually(t, 15e9, "it is mounted", func() bool { return len(dirNames(at)) == 1 })
	must(t, c.Process.Kill())
	_ = c.Wait()
	return at
}
