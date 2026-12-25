package product

import (
	"os"
	"regexp"
	"testing"
)

// The desktop shell is a module of its own and the web app is static, so each has the
// name once more. They must agree, or the app and its window look for different folders.
func TestSameNameEverywhere(t *testing.T) {
	for _, c := range []struct{ file, pattern, want string }{
		{"../../desktop/main.go", `appName\s+= "([^"]*)"`, Name},
		{"../../desktop/main.go", `scheme\s+= "([^"]*)"`, Links},
		{"../../web/app/index.html", `<title>([^<]*)</title>`, Name},
	} {
		b, err := os.ReadFile(c.file)
		if err != nil {
			t.Fatal(err)
		}
		m := regexp.MustCompile(c.pattern).FindSubmatch(b)
		if m == nil || string(m[1]) != c.want {
			t.Errorf("%s: %q, want %q", c.file, m, c.want)
		}
	}
	if !regexp.MustCompile(`^[a-z]+$`).MatchString(ID) {
		t.Errorf("%q can't be a link scheme and a package name", ID)
	}
}
