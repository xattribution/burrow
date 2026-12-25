package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"burrow/internal/receive"
)

// What visitors see on a server that runs the consumer edition: whole pages in every state,
// with nothing left of Burrow's own look and nothing that explains itself on hover.
func TestVisitorsSeeTheApp(t *testing.T) {
	h := newHostEnv(t, "Photos")
	h.user("ben", true)
	for _, n := range []string{"Lake/a.jpg", "Lake/b.jpg", "Lake/c.txt", "Lake/sub/d.zip", "Empty/x/y.txt"} {
		p := h.lib("Photos/" + n)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("hello"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, v := h.browser("203.0.113.9").login(netURL, "ben"), h.browser("203.0.113.77")
	link := func(in map[string]any) (s Share) {
		b.want(200, "POST", netURL+"/api/shares", in).into(t, &s)
		return
	}
	page := func(code int, at string, want ...string) string {
		t.Helper()
		g := v.want(code, "GET", shareURL+at, nil)
		if !strings.Contains(g.body, "</html>") || !strings.Contains(g.body, "/assets/page.css") || strings.Count(g.body, "<h1") != 1 {
			t.Errorf("%s: not a whole page:\n%s", at, g.body)
		}
		if m := regexp.MustCompile(`share\.css|base\.css|<[^>]*\stitle=|ZgotmplZ|Burrow`).FindString(g.body); m != "" && !strings.Contains(g.body, `<iframe`) {
			t.Errorf("%s: %q", at, m)
		}
		for _, w := range want {
			if !strings.Contains(g.body, w) {
				t.Errorf("%s: no %q in\n%s", at, w, g.body)
			}
		}
		return g.body
	}
	s := link(map[string]any{"path": "Photos/Lake", "note": "Pick some."})
	at := "/s/" + s.ID
	page(200, at, "1 folder, 3 files", "Pick some.", at+"/zip", at+"?p=a.jpg", at+"/dl?p=c.txt", at+"/zip?p=sub")
	page(200, at+"?p=b.jpg", `id="prev" href="`+at+`?p=a.jpg"`, `id="next" href="`+at+`?p=c.txt"`, at+"/raw?p=b.jpg")
	if g := page(200, at+"?p=a.jpg"); strings.Contains(g, `id="prev"`) {
		t.Error("something before the first")
	}
	page(200, at+"?p=c.txt", `data-text="`+at+`/raw?p=c.txt"`)
	page(200, at+"?p=sub/d.zip", "<h1>d.zip</h1>")
	page(200, at+"?p=sub", "<h1>sub</h1>", "1 file, 5 B")
	page(404, at+"?p=nope", "Ask the person who sent it")
	page(404, "/s/nope")
	one := link(map[string]any{"path": "Photos/Lake/sub/d.zip"})
	page(200, "/s/"+one.ID, "<h1>d.zip</h1>", "/s/"+one.ID+"/dl")
	page(200, "/s/"+link(map[string]any{"path": "Photos/Lake/a.jpg"}).ID, "<h1>a.jpg</h1>", "<img")
	page(401, "/s/"+link(map[string]any{"path": "Photos/Lake", "password": "red boat"}).ID, `type="password"`)
	page(200, "/s/"+link(map[string]any{"mode": "drop", "path": "Photos", "label": "From Greta"}).ID, "<h1>From Greta</h1>", `id="drop"`)
	box := link(map[string]any{"mode": "collection", "label": "Box", "allow_upload": true})
	b.want(200, "POST", netURL+"/api/shares/"+box.ID+"/items", map[string]any{"paths": []string{"Photos/Lake/a.jpg", "Photos/Lake/b.jpg", "Photos/Lake/sub"}})
	page(200, "/s/"+box.ID, "1 folder, 2 files", "Add files")
	page(200, "/s/"+box.ID+"?p=a.jpg", `id="next" href="/s/`+box.ID+`?p=b.jpg"`)
	page(200, "/s/"+box.ID+"?p=sub/d.zip", "<h1>d.zip</h1>")
	b.want(200, "PATCH", netURL+"/api/shares/"+s.ID, map[string]any{"revoked": true})
	page(410, at, "turned off")
	if g := v.want(200, "GET", shareURL+"/assets/page.css", nil); !strings.Contains(g.body, "--folder:") || !strings.Contains(g.body, ".sheet") {
		t.Error("no styles")
	}
	v.want(200, "GET", shareURL+"/assets/nunito-sans-latin-wght-normal.woff2", nil)
}

// A link that takes files gives the sending program a code when someone has a lot to send.
func TestProgramForAnUploadLink(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "netspline-send.exe"), []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BURROW_SEND_PROGRAMS", dir)
	h := newHostEnv(t, "Music")
	h.user("ben", true)
	b, v := h.browser("203.0.113.9").login(netURL, "ben"), h.browser("203.0.113.77")
	var s Share
	b.want(200, "POST", netURL+"/api/shares", map[string]any{"mode": "drop", "path": "Music", "password": "red boat"}).into(t, &s)
	at := shareURL + "/s/" + s.ID
	v.want(401, "POST", at+"/send-program", nil)
	login := func(pw string) { v.send("POST", at+"/auth", url.Values{"password": {pw}}) }
	login("red boat")
	ask := func() receive.Code {
		var out struct{ URL string }
		v.want(200, "POST", at+"/send-program", nil).into(t, &out)
		c, err := receive.ParseCode(out.URL)
		if err != nil {
			t.Fatal(out, err)
		}
		return c
	}
	c := ask()
	if ask().Handle() != c.Handle() {
		t.Error("another code each time")
	}
	v.want(200, "GET", shareURL+"/send/"+c.Handle(), nil)
	// a new password ends it, and so does turning the link off
	b.want(200, "PATCH", netURL+"/api/shares/"+s.ID, map[string]any{"password": "blue boat"})
	v.want(404, "GET", shareURL+"/send/"+c.Handle(), nil)
	v.want(401, "POST", at+"/send-program", nil)
	login("blue boat")
	c = ask()
	b.want(200, "PATCH", netURL+"/api/shares/"+s.ID, map[string]any{"revoked": true})
	v.want(410, "GET", shareURL+"/send/"+c.Handle(), nil)
	b.want(200, "PATCH", netURL+"/api/shares/"+s.ID, map[string]any{"revoked": false, "max_bytes": 5000})
	v.want(404, "GET", shareURL+"/send/"+c.Handle(), nil)
	v.want(404, "POST", at+"/send-program", nil) // the program wouldn't know what the page has used of it
}

func TestTheProgramSendsIntoAnUploadLink(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "netspline-send.exe"), []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BURROW_SEND_PROGRAMS", dir)
	e, into, _, _ := ownServer(t)
	e.app.cfg.App = true
	var s Share
	_ = json.Unmarshal(e.do("POST", "/api/shares", map[string]any{"mode": "drop", "path": "DOCS/in"}, 200), &s)
	ask := func(want int) (out struct{ URL string }) {
		res, err := http.Post(e.srv.URL+"/s/"+s.ID+"/send-program", "", nil)
		if err != nil || res.StatusCode != want {
			b, _ := io.ReadAll(res.Body)
			t.Fatal(err, res.StatusCode, string(b))
		}
		defer res.Body.Close()
		_ = json.NewDecoder(res.Body).Decode(&out)
		return
	}
	src := things(t, 20, 3<<20)
	if _, err := sendAll(t, parse(t, ask(200).URL), src); err != nil {
		t.Fatal(err)
	}
	top := filepath.Join(into, filepath.Base(src))
	sameTree(t, src, top)
	r := httptest.NewRequest("GET", "/", nil)
	u, err := e.app.userByName("admin")
	if err != nil {
		t.Fatal(err)
	}
	vs, err := e.app.dropViews(withAuth(r, authInfo{user: u}))
	if err != nil || len(vs) != 1 || vs[0].Received != 21 || len(vs[0].Transfers) != 1 || vs[0].Transfers[0].State != "done" {
		t.Fatalf("%v %+v", err, vs)
	}
}
