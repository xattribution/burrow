package drive_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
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
