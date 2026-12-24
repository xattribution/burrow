package sendpage

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPageAndPrograms(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{base + ".exe", base + "-Linux-x86_64", "secret.txt"} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte("program "+f), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mux := http.NewServeMux()
	Page{Name: "Any<Name>", Dir: dir}.Routes(mux)
	get := func(p string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", p, nil))
		return w
	}
	w := get("/send")
	if b := w.Body.String(); w.Code != 200 || !strings.Contains(b, base+".exe") || !strings.Contains(b, "Any&lt;Name&gt;") || strings.Contains(b, "secret") || strings.Contains(b, ".dmg") || strings.Contains(b, "data-here") {
		t.Fatal(w.Code, b)
	}
	if !strings.Contains(w.Header().Get("Content-Security-Policy"), "default-src 'none'") {
		t.Error("no policy")
	}
	w = get("/send/get/" + base + ".exe")
	if w.Code != 200 || w.Body.String() != "program "+base+".exe" || w.Header().Get("Content-Disposition") != "" { // it would undo the name the page gives, with the code
		t.Error(w.Code, w.Header())
	}
	for _, p := range []string{"/send/get/secret.txt", "/send/get/..%2Fsecret.txt", "/send/get/" + base + ".dmg", "/send/page/page.html", "/send/page/sendpage.go"} {
		if w := get(p); w.Code != 404 {
			t.Error(p, w.Code)
		}
	}
	for _, p := range []string{"page.js", "send.css", "tokens.css", "icon.svg"} {
		if w := get("/send/page/" + p); w.Code != 200 {
			t.Error(p, w.Code)
		}
	}
	mux = http.NewServeMux()
	Page{Name: "x", Here: true}.Routes(mux)
	if b := get("/send").Body.String(); !strings.Contains(b, "data-here") || strings.Contains(b, "<data") {
		t.Error(b)
	}
}

func TestSameAsTheApp(t *testing.T) {
	for ours, theirs := range map[string]string{"tokens.css": "../../web/app/tokens.css", "icon.svg": "../../web/app/icon.svg"} {
		a, _ := files.ReadFile(ours)
		b, err := os.ReadFile(theirs)
		if err != nil || !bytes.Equal(a, b) {
			t.Errorf("%s differs from %s; copy it over", ours, theirs)
		}
	}
}
