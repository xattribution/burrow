package drive_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// mountHome is in the home folder, where the real drive is: macOS treats volumes
// under the temporary folder differently.
func mountHome(t *testing.T) string {
	h, err := os.UserHomeDir()
	must(t, err)
	home, err := os.MkdirTemp(h, "burrow drive test ")
	must(t, err)
	t.Cleanup(func() {
		if leftBehind(filepath.Join(home, "Burrow")) == "" { // never delete through a live mount
			_ = os.RemoveAll(home)
		}
	})
	return home
}

func leftBehind(path string) string {
	out, err := exec.Command("/sbin/mount").Output()
	if err != nil {
		return err.Error()
	}
	for _, l := range strings.Split(string(out), "\n") {
		if strings.Contains(l, " on "+path+" ") {
			return l
		}
	}
	return ""
}

func diagnose(t *testing.T, _ string) {
	for _, c := range [][]string{{"sw_vers"}, {"/sbin/mount"}, {"nfsstat", "-m"}, {"nfsstat", "-c"}, {"sh", "-c", "log show --last 2m --style compact --predicate 'process == \"kernel\" AND eventMessage CONTAINS[c] \"nfs\"' | tail -40"}} {
		out, err := exec.Command(c[0], c[1:]...).CombinedOutput()
		t.Logf("%s: %v\n%s", strings.Join(c, " "), err, out)
	}
}
