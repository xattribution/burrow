package cloudfiles

import (
	"strings"
	"testing"
)

func TestAsRoot(t *testing.T) {
	const root = `C:\Users\runneradmin\Drive`
	for in, want := range map[string]string{
		`C:\Users\runneradmin\Drive`:                   root,
		`c:\users\RunnerAdmin\drive\Study PC\Docs`:     root + `\Study PC\Docs`,
		`C:\Users\RUNNER~1\Drive\Study PC\Docs`:        root + `\Study PC\Docs`,
		`C:\Users\RUNNER~1\Drive`:                      root,
		`C:\Users\RUNNER~1\Drive\a~1.txt`:              root + `\a~1.txt`,
		`C:\Users\RUNNER~1\Drives\x`:                   `C:\Users\RUNNER~1\Drives\x`,
		`C:\Users\runneradmin\Drives\x`:                `C:\Users\runneradmin\Drives\x`,
		`C:\Users\RUNNER~1`:                            `C:\Users\RUNNER~1`,
		`C:\$Recycle.Bin\S-1-5-21\$R1.txt`:             `C:\$Recycle.Bin\S-1-5-21\$R1.txt`,
		`\\?\Volume{ab}\Users\runneradmin\Drive\Other`: `\\?\Volume{ab}\Users\runneradmin\Drive\Other`,
		``: ``,
	} {
		if got := asRoot(in, root, func(p string) string {
			if strings.Count(p, `\`) > strings.Count(root, `\`) {
				t.Error("looked too deep: ", p)
			}
			return strings.Replace(p, "RUNNER~1", "runneradmin", 1)
		}); got != want {
			t.Errorf("%s: %s", in, got)
		}
	}
}
