package look

import (
	"bytes"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

func TestSameTypefaceAsTheApp(t *testing.T) {
	names, _ := filepath.Glob("*.woff2")
	if len(names) != 2 {
		t.Fatal(names)
	}
	for _, n := range names {
		a, _ := files.ReadFile(n)
		b, err := os.ReadFile("../../web/app/" + n)
		if err != nil || !bytes.Equal(a, b) {
			t.Errorf("%s differs from the app's; copy it over", n)
		}
		if w := httptest.NewRecorder(); !Font(w, "x/"+n) || w.Header().Get("Content-Type") != "font/woff2" || !bytes.Contains(CSS, []byte("url("+n+")")) {
			t.Errorf("%s isn't served or not used", n)
		}
	}
	if Font(httptest.NewRecorder(), "page.css") || Font(httptest.NewRecorder(), "../look.go") {
		t.Error("served something that isn't a typeface")
	}
}

// Colors live in tokens.css, and nothing explains itself over a page.
func TestOnlyTokens(t *testing.T) {
	if m := regexp.MustCompile(`(?m)^(?:[^@\n]*[^-\w])?(#[0-9a-fA-F]{3,8}|rgba?\([^)]*\))[;, ]`).FindString(string(CSS)); m != "" {
		t.Errorf("a color of its own: %q", m)
	}
	if m := regexp.MustCompile(`border-(left|inline-start):\s*[2-9]px|\.tip\b|tooltip`).Find(CSS); m != nil {
		t.Errorf("%q", m)
	}
}
