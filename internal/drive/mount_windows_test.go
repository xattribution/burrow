package drive_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"burrow/internal/drive/cloudfiles"
)

// mountHome is in the user's folder: the Cloud Files API wants an NTFS disk and a
// folder that isn't under the temporary one.
func mountHome(t *testing.T) string {
	t.Setenv("BURROW_DRIVE_TRACE", "1") // CI logs are all there is to go by
	h, err := os.UserHomeDir()
	must(t, err)
	home, err := os.MkdirTemp(h, "burrow drive test ")
	must(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	return home
}

const rootKey = `HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Explorer\SyncRootManager`

func leftBehind(path string) string {
	out, _ := exec.Command("reg", "query", rootKey, "/s").CombinedOutput()
	for _, l := range strings.Split(string(out), "\n") {
		if strings.Contains(strings.ToLower(l), strings.ToLower(path)) {
			return strings.TrimSpace(l)
		}
	}
	return ""
}

func diagnose(t *testing.T, home string) {
	for _, c := range [][]string{
		{"cmd", "/c", "ver"},
		{"reg", "query", rootKey, "/s"},
		{"fltmc", "instances", "-f", "cldflt"},
		{"sc", "query", "cldflt"},
		{"cmd", "/c", "dir", "/s", "/a", home},
	} {
		out, err := exec.Command(c[0], c[1:]...).CombinedOutput()
		t.Logf("%s: %v\n%s", strings.Join(c, " "), err, out)
	}
}

// TestNavigationPane checks the entry Explorer reads.
func TestNavigationPane(t *testing.T) {
	x := mount(t)
	if leftBehind(x.path) == "" {
		out, err := exec.Command("reg", "query", rootKey, "/s").CombinedOutput()
		t.Fatalf("no registration for %s: %v\n%s", x.path, err, out)
	}
	icon := filepath.Join(x.opt.Dir, "drive.ico")
	if out, _ := exec.Command("reg", "query", rootKey, "/s", "/v", "IconResource").CombinedOutput(); !strings.Contains(strings.ToLower(string(out)), strings.ToLower(icon+",0")) {
		t.Errorf("not our icon in the sidebar: %s", out)
	}
	if _, err := os.Stat(icon); err != nil {
		t.Error(err)
	}
}

// statusMark asks the shell, from another process, for what our icon in the Status column
// is made of. The answer holds the text a person sees and the icon, or nothing.
func statusMark(t *testing.T, paths ...string) []string {
	t.Helper()
	cmd := exec.Command("powershell", "-NoProfile", "-Command", `
$sh = New-Object -ComObject Shell.Application
$out = foreach ($p in ($env:MARK_PATHS | ConvertFrom-Json)) {
  $v = $sh.Namespace((Split-Path $p)).ParseName((Split-Path $p -Leaf)).ExtendedProperty('System.StorageProviderCustomStates')
  # texts of two bytes a character, some starting at an odd place
  if ($v) { (0, 1 | ForEach-Object { [Text.Encoding]::Unicode.GetString($v, $_, $v.Length - $_) -replace '[^\x20-\x7e]+', ' ' }) -join ' ' } else { '' }
}
[Console]::Out.Write((ConvertTo-Json @($out) -Compress))`)
	b, _ := json.Marshal(paths)
	cmd.Env = append(os.Environ(), "MARK_PATHS="+string(b))
	out, err := cmd.Output()
	var got []string
	if err != nil || json.Unmarshal(out, &got) != nil || len(got) != len(paths) {
		t.Fatalf("the shell didn't answer: %v\n%s", err, out)
	}
	return got
}

// TestStatusIcon checks our icon in Explorer's Status column, and that putting it there
// is all that happens to a file.
func TestStatusIcon(t *testing.T) {
	x := mount(t)
	icon := filepath.Join(x.opt.Dir, "mark.ico") + ",0"
	const many = 300
	must(t, os.Mkdir(x.own("PC/Photos/Many"), 0o755))
	for i := range many {
		must(t, os.WriteFile(x.own(fmt.Sprintf("PC/Photos/Many/%04d.txt", i)), []byte("content"), 0o644))
	}
	var reads atomic.Int64
	x.fs.Before(func(_ context.Context, op, path string, _ int64) error {
		if strings.HasPrefix(op, "read") {
			reads.Add(1)
		}
		return nil
	})
	at := func(p string) string { return filepath.Join(x.path, filepath.FromSlash(p)) }
	marked := func(device string, ps ...string) {
		t.Helper()
		var full []string
		for _, p := range ps {
			full = append(full, at(p))
		}
		var got []string
		eventually(t, 60*time.Second, fmt.Sprintf("%q have the icon", ps), func() bool {
			got = statusMark(t, full...)
			for _, g := range got {
				if !strings.Contains(g, icon) {
					return false
				}
			}
			return true
		})
		for i, g := range got {
			if !strings.Contains(strings.ReplaceAll(g, icon, ""), " "+device+" ") {
				t.Errorf("%s doesn't say %q: %q", ps[i], device, g)
			}
		}
	}
	same := func(p string, size int64) {
		t.Helper()
		st, err := cloudfiles.GetState(at(p))
		if err != nil || !st.Placeholder || !st.InSync || !st.Partial || st.OnDisk != 0 {
			t.Errorf("%s was changed: %+v %v", p, st, err)
		}
		mine, err := os.Stat(at(p))
		must(t, err)
		theirs, err := os.Stat(x.own(p))
		must(t, err)
		if mine.Size() != size || mine.ModTime().UnixMilli() != theirs.ModTime().UnixMilli() {
			t.Errorf("%s: %d bytes from %v, its owner has %v", p, mine.Size(), mine.ModTime(), theirs.ModTime())
		}
	}

	x.list("")
	x.list("PC")
	x.list("PC/Docs")
	x.list("PC/Photos")
	r := x.do(order{Op: "list", Path: "PC/Photos/Many"})
	t.Logf("%d files listed in %d ms", len(r.Names), r.Ms)
	start := time.Now()
	marked("PC", "PC", "PC/Docs", "PC/Docs/Sub", "PC/Docs/a.txt", "PC/Photos/Many")
	marked("NAS", "NAS")
	last := fmt.Sprintf("PC/Photos/Many/%04d.txt", many-1)
	marked("PC", "PC/Photos/Many/0000.txt", last)
	t.Logf("all have it after %s", time.Since(start))
	same("PC/Docs/a.txt", 5)
	same(last, 7)

	// new here, new there, and a read-only file
	x.do(order{Op: "write", Path: "PC/Docs/made here.txt", Text: "fresh"})
	x.arrives("PC/Docs/made here.txt", "fresh")
	must(t, os.WriteFile(x.own("PC/Docs/made there.txt"), []byte("other"), 0o644))
	x.fs.Changed("PC/Docs")
	marked("PC", "PC/Docs/made here.txt", "PC/Docs/made there.txt")
	x.settled()

	// Marking isn't an edit, and nothing was fetched for it.
	time.Sleep(2 * time.Second)
	if n := reads.Load(); n != 0 {
		t.Errorf("%d reads from the owner", n)
	}
	if s := x.m.Status(); s.Pending != 0 || s.Failed != 0 {
		t.Errorf("status: %+v", s)
	}

	// Nothing is left to do at the next start.
	b, err := os.ReadFile(filepath.Join(x.opt.Dir, "marks.json"))
	if err != nil || strings.Contains(string(b), "folders") || strings.Contains(string(b), `"all"`) {
		t.Errorf("left to do: %s %v", b, err)
	}
}

// TestMarkReadOnly checks the one kind of file Windows doesn't let anyone mark as it is.
func TestMarkReadOnly(t *testing.T) {
	x := mount(t)
	x.list("PC/Docs")
	p := filepath.Join(x.path, "PC", "Docs", "b.txt")
	eventually(t, 60*time.Second, "it has the icon", func() bool { return statusMark(t, p)[0] != "" })
	must(t, os.Chmod(p, 0o400))
	k, err := cloudfiles.NewMarker("Read-only text", `C:\Windows\System32\imageres.dll,-1043`)
	must(t, err)
	must(t, k.Set(p, false))
	if got := statusMark(t, p)[0]; !strings.Contains(got, "Read-only text") {
		t.Errorf("the mark is %q", got)
	}
	if fi, err := os.Stat(p); err != nil || fi.Mode()&0o200 != 0 {
		t.Errorf("not read-only any more: %v %v", fi.Mode(), err)
	}
	if st, err := cloudfiles.GetState(p); err != nil || !st.InSync || !st.Partial {
		t.Errorf("%+v %v", st, err)
	}
	must(t, os.Chmod(p, 0o600))
}
