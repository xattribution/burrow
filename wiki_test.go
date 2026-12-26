package main

import (
	"os/exec"
	"strings"
	"testing"
)

// The apps are built with -tags nowiki. It is some 10 MB, which only a server has use for.
func TestAppsCarryNoWiki(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "-tags", "nowiki", ".").CombinedOutput()
	if err != nil {
		t.Skip("no go here: ", err)
	}
	if strings.Contains(string(out), "burrow/internal/help") {
		t.Error("something brings the wiki into the apps")
	}
}
