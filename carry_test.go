package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// farEnv is a server with ben (an admin) and anna, each with a computer.
type farEnv struct {
	*hostEnv
	b, anna, v *browser // v is a stranger
	pc, hers   *device
	id, herID  string
}

func newFarEnv(t *testing.T) *farEnv {
	h := newHostEnv(t, "Music")
	h.user("ben", true)
	h.user("anna", false, "Music")
	e := &farEnv{hostEnv: h, v: h.browser("203.0.113.77")}
	e.b, e.anna = h.browser("203.0.113.9").login(netURL, "ben"), h.browser("203.0.113.8").login(netURL, "anna")
	e.pc, e.hers = h.pc("Tower", false), h.pc("Laptop", false)
	e.id, e.herID = e.b.addByCode(netURL, e.pc), e.anna.addByCode(netURL, e.hers)
	e.b.reaches(e.id)
	e.anna.reaches(e.herID)
	return e
}

func (b *browser) link(code int, in map[string]any) (s Share) {
	b.h.t.Helper()
	g := b.want(code, "POST", netURL+"/api/shares", in)
	if code == 200 {
		g.into(b.h.t, &s)
	}
	return
}

func (b *browser) links() map[string]Share {
	b.h.t.Helper()
	var all []Share
	b.want(200, "GET", netURL+"/api/shares", nil).into(b.h.t, &all)
	m := map[string]Share{}
	for _, s := range all {
		m[s.ID] = s
	}
	return m
}

// off turns the device off for the server, and back on again.
func (e *farEnv) off(d *device, b *browser, id string, on bool) {
	e.t.Helper()
	if on {
		d.n.a.acct.start()
		b.reaches(id)
		return
	}
	d.n.a.acct.stop()
	b.until(netURL, "it is off", func(s webState) bool {
		for _, x := range s.Devices {
			if x.ID == id {
				return !x.Online
			}
		}
		return false
	})
}

func TestLinkToAnotherDevice(t *testing.T) {
	e := newFarEnv(t)
	odd := "a b #&?.txt"
	if runtime.GOOS == "windows" { // it has no ? in names
		odd = "a b #&%3F.txt"
	}
	e.pc.write("Docs/Trip/day/"+odd, "one")
	film := bigFile(t, filepath.Join(e.pc.dir, "Docs", "Trip", "film.mp4"), 3<<20)
	var pic bytes.Buffer
	_ = png.Encode(&pic, image.NewRGBA(image.Rect(0, 0, 900, 600)))
	e.pc.write("Docs/Trip/pic.png", pic.String())

	s := e.b.link(200, map[string]any{"device": e.id, "path": "Docs/Trip", "note": "Enjoy", "expires_hours": 24})
	if s.URL != shareURL+"/s/"+s.ID || s.Device != e.id || s.Path != "Docs/Trip" || !s.IsDir || s.Label != "Trip" || s.State != "active" || s.Waiting {
		t.Fatalf("%+v", s)
	}
	at := shareURL + "/s/" + s.ID
	pg := e.v.want(200, "GET", at, nil).body
	for _, w := range []string{"<h1>Trip</h1>", "film.mp4", "Enjoy", "?p=day", "thumb?p=pic.png"} {
		if !strings.Contains(pg, w) {
			t.Errorf("no %q in\n%s", w, pg)
		}
	}
	for _, w := range []string{"Tower", e.id, "Docs"} {
		if strings.Contains(pg, w) {
			t.Errorf("a stranger reads %q", w)
		}
	}
	if g := e.v.want(200, "GET", at+"?p=film.mp4", nil).body; !strings.Contains(g, "<video") || !strings.Contains(g, `id="next"`) {
		t.Error("no film page:", g)
	}

	// all of it, a part, and what the headers say
	g := e.v.want(200, "GET", at+"/dl?p=film.mp4", nil)
	if g.body != string(film) || !strings.Contains(g.h.Get("Content-Disposition"), "film.mp4") || g.h.Get("Content-Type") != "video/mp4" || g.h.Get("Accept-Ranges") != "bytes" {
		t.Error("the download:", len(g.body), g.h)
	}
	g = e.v.send("GET", at+"/raw?p=film.mp4", nil, "Range", "bytes=1000000-1000099")
	if g.code != 206 || g.body != string(film[1000000:1000100]) || g.h.Get("Content-Range") != fmt.Sprintf("bytes 1000000-1000099/%d", len(film)) {
		t.Error("a part:", g.code, len(g.body), g.h)
	}
	if g := e.v.send("GET", at+"/raw?p=film.mp4", nil, "Range", "bytes=0-0,5-9"); g.code != 200 || len(g.body) != len(film) {
		t.Error("two parts:", g.code, len(g.body))
	}
	if g := e.v.send("GET", at+"/raw?p=film.mp4", nil, "Range", "bytes=99999999-"); g.code != 416 {
		t.Error("past the end:", g.code)
	}
	if g := e.v.want(200, "HEAD", at+"/dl?p=film.mp4", nil); g.body != "" || g.h.Get("Content-Length") != fmt.Sprint(len(film)) {
		t.Error("head:", g.h)
	}
	if g := e.v.want(200, "GET", at+"/raw?p="+url.QueryEscape("day/"+odd), nil); g.body != "one" {
		t.Error(g.body)
	}
	if g := e.v.want(200, "GET", at+"/thumb?p=pic.png", nil); g.h.Get("Content-Type") != "image/jpeg" || len(g.body) < 100 {
		t.Error("no thumbnail", g.h)
	}
	g = e.v.want(200, "GET", at+"/zip", nil)
	z, err := zip.NewReader(strings.NewReader(g.body), int64(len(g.body)))
	if err != nil || len(z.File) != 3 || !strings.Contains(g.h.Get("Content-Disposition"), "Trip.zip") {
		t.Error("the zip:", err, g.h)
	}
	if l := e.b.links()[s.ID]; l.DL != 3 { // a request for only the head counts too, as on any link
		t.Error("downloads:", l.DL)
	}
	var ev []ShareEvent
	e.b.want(200, "GET", netURL+"/api/shares/"+s.ID+"/events", nil).into(t, &ev)
	if len(ev) != 4 {
		t.Errorf("visits: %+v", ev)
	}

	// in pieces, whatever the size and the part that is asked for
	pe, err := e.a.acctOf(1).peer(e.id)
	if err != nil {
		t.Fatal(err)
	}
	for _, size := range []int{0, 1, firstPiece - 1, firstPiece, firstPiece + 1, 3*firstPiece + 5} {
		data := film[:size]
		e.pc.write("Docs/Trip/sized.bin", string(data))
		for _, rng := range []string{"", "bytes=0-", "bytes=0-0", "bytes=5-", fmt.Sprintf("bytes=%d-%d", firstPiece-1, 2*firstPiece), "bytes=-7", fmt.Sprintf("bytes=1-%d", 10*firstPiece), "bytes=x"} {
			g := e.v.send("GET", at+"/raw?p=sized.bin", nil, "Range", rng)
			w := httptest.NewRecorder()
			r := httptest.NewRequest("GET", "/", nil)
			r.Header.Set("Range", rng)
			fi, _ := os.Stat(filepath.Join(e.pc.dir, "Docs/Trip/sized.bin"))
			http.ServeContent(w, r, "sized.bin", fi.ModTime(), bytes.NewReader(data))
			if g.code != w.Code || g.code < 300 && g.body != w.Body.String() || g.h.Get("Content-Range") != w.Header().Get("Content-Range") {
				t.Errorf("%d bytes, %q: %d %q %d bytes, not %d %q %d", size, rng, g.code, g.h.Get("Content-Range"), len(g.body), w.Code, w.Header().Get("Content-Range"), w.Body.Len())
			}
		}
	}
	lm := e.v.want(200, "HEAD", at+"/raw?p=sized.bin", nil).h.Get("Last-Modified")
	if g := e.v.send("GET", at+"/raw?p=sized.bin", nil, "If-Modified-Since", lm); g.code != 304 || g.body != "" {
		t.Error("not modified:", g.code)
	}
	if g := e.v.send("GET", at+"/raw?p=sized.bin", nil, "Range", "bytes=9-", "If-Range", "Sat, 01 Jan 2000 00:00:00 GMT"); g.code != 200 || len(g.body) != 3*firstPiece+5 {
		t.Error("another version:", g.code, len(g.body))
	}
	// one that changes on the way breaks off instead of ending as a mix
	resp, err := pe.getPieces(context.Background(), linkURI("raw", "Docs/Trip", "film.mp4"), map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	e.pc.write("Docs/Trip/film.mp4", string(film[1:])+"x")
	later := time.Now().Add(time.Hour)
	_ = os.Chtimes(filepath.Join(e.pc.dir, "Docs/Trip/film.mp4"), later, later)
	if b, err := io.ReadAll(resp.Body); err == nil || len(b) >= len(film) {
		t.Error("a mix of two versions", len(b), err)
	}

	// one file
	one := e.b.link(200, map[string]any{"device": e.id, "path": "Docs/plan.txt", "password": "red boat", "max_downloads": 1})
	e.v.want(401, "GET", shareURL+"/s/"+one.ID+"/dl", nil)
	e.v.send("POST", shareURL+"/s/"+one.ID+"/auth", url.Values{"password": {"red boat"}})
	if g := e.v.want(200, "GET", shareURL+"/s/"+one.ID+"/dl", nil); g.body != "the plan of Tower" {
		t.Error(g.body)
	}
	w := e.browser("203.0.113.78")
	w.want(410, "GET", shareURL+"/s/"+one.ID, nil)

	// the device it is made on gets the same address, and its own list doesn't have it
	var own Share
	e.pc.do("POST", "/api/peer/"+e.nas()+"/api/shares", map[string]any{"device": e.id, "path": "Docs/plan.txt"}, 200, &own)
	if g := e.v.want(200, "GET", own.URL+"/raw", nil); g.body != "the plan of Tower" {
		t.Error(g.body)
	}
	var can struct{ Devices bool }
	e.pc.do("GET", "/api/peer/"+e.nas()+"/api/shares/people", nil, 200, &can)
	if !can.Devices {
		t.Error("the server doesn't say that it can")
	}

	// changed and off
	e.b.want(200, "PATCH", netURL+"/api/shares/"+s.ID, map[string]any{"revoked": true})
	e.v.want(410, "GET", at, nil)
	e.v.want(410, "GET", at+"/raw?p=film.mp4", nil)
}

func (e *farEnv) nas() string { return e.b.devices(netURL).Devices[0].ID }

// Ways to reach something else with a link.
func TestLinkToAnotherDeviceOpensNothingElse(t *testing.T) {
	e := newFarEnv(t)
	e.pc.write("Docs/Trip/in.txt", "in")
	e.pc.write("Docs/Trips.txt", "beside")
	e.write("Docs/Trip/in.txt", "of the server") // the same path there, not shared
	if err := os.Symlink(filepath.Join(e.pc.dir, "Docs", "plan.txt"), filepath.Join(e.pc.dir, "Docs", "Trip", "way out.txt")); err != nil {
		t.Skip(err)
	}
	s := e.b.link(200, map[string]any{"device": e.id, "path": "Docs/Trip"})
	at := shareURL + "/s/" + s.ID
	for _, p := range []string{"../plan.txt", "..", "/../plan.txt", `..\plan.txt`, "in.txt/../../plan.txt", "way out.txt", "s.txt", "%2e%2e/plan.txt", "../Trips.txt", "nope", "&path=Docs/plan.txt", "x&path=Docs"} {
		for _, what := range []string{"", "/raw", "/dl", "/zip", "/thumb"} {
			g := e.v.send("GET", at+what+"?p="+url.QueryEscape(p), nil)
			if strings.Contains(g.body, "the plan") || strings.Contains(g.body, "beside") || strings.Contains(g.body, "plan.txt") {
				t.Errorf("%s %q got out: %d %s", what, p, g.code, g.body)
			}
		}
	}
	// a second question in the address isn't passed on
	if g := e.v.send("GET", at+"/raw?p=in.txt&path=Docs/plan.txt", nil); g.body != "in" {
		t.Error(g.code, g.body)
	}
	for _, a := range []string{"/page", "/hash", "/tree", "/upload", "/send-line"} {
		e.v.want(404, "GET", at+a, nil)
	}

	// who can make one
	for _, in := range []map[string]any{
		{"device": e.herID, "path": "Docs"}, // someone else's computer, also for an admin
		{"device": e.id, "path": ""},
		{"device": e.id, "path": "Docs/../../etc"},
		{"device": e.id, "path": "Elsewhere"},
		{"device": e.id, "path": "Docs/Trip/way out.txt"},
		{"device": "../" + e.id, "path": "Docs"},
		{"device": forLink, "path": s.ID},
		{"device": e.id, "path": "Docs", "mode": "drop"},
		{"device": e.id, "path": "Docs", "mode": "collection", "label": "x"},
		{"device": e.id, "path": "Docs/Trip", "push": true, "dir": true}, // only for the device itself
	} {
		e.b.link(400, in)
	}
	e.anna.link(400, map[string]any{"device": e.id, "path": "Docs"})
	e.anna.want(404, "PATCH", netURL+"/api/shares/"+s.ID, map[string]any{"keep": true})
	e.b.want(404, "POST", netURL+"/api/app/copy", map[string]any{"from": copyPlace{e.id, "Docs"}, "to": copyPlace{forLink, s.ID + "/x"}})
	if _, on := e.b.links()[s.ID]; !on {
		t.Fatal("no link")
	}
	if len(e.anna.links()) != 0 {
		t.Error("anna sees it")
	}

	// the path of the other device isn't one of the server
	e.a.saveRoots([]string{"Music", "Docs"})
	e.a.idx.fullScan()
	var ls struct{ Entries []Entry }
	e.b.want(200, "GET", netURL+"/api/ls?path=Docs", nil).into(t, &ls)
	if len(ls.Entries) != 1 || ls.Entries[0].Shared != 0 {
		t.Errorf("marked as shared here: %+v", ls)
	}
	e.b.want(200, "POST", netURL+"/api/fs/move", map[string]any{"from": "Docs/Trip", "to": "Docs/Moved"})
	if g := e.v.want(200, "GET", at+"/raw?p=in.txt", nil); g.body != "in" {
		t.Error(g.body)
	}
	b := e.a.activeUser(1)
	for name, folders := range map[string][]string{"a folder": {"Docs"}, "every folder": {}} {
		k := e.a.narrow(b, TokenScope{Folders: folders, Tools: map[string]string{"create_share_link": "on"}})
		if s, _ := e.a.getShare(s.ID); e.a.shareInScope(k, s) {
			t.Errorf("a key for %s here sees it", name)
		}
		if _, err := e.a.createShare(httptest.NewRequest("POST", "/", nil), k, ShareInput{Mode: "link", Device: e.id, Path: "Docs"}); !errors.Is(err, errNotAllowed) {
			t.Errorf("a key for %s here makes one: %v", name, err)
		}
	}
	// an older version, which knows only paths of its own, opens nothing
	var raw string
	_ = e.a.st.db.QueryRow(`SELECT path FROM shares WHERE id=?`, s.ID).Scan(&raw)
	if _, _, err := e.a.resolve(raw); err == nil {
		t.Error("the path leads somewhere here")
	}

	// a page can't be made of what a device says
	page := "<img src=x>.html"
	if runtime.GOOS == "windows" { // it has no < in names
		page = "&lt;img src=x&gt;.html"
	}
	e.pc.write("Docs/Trip/"+page, "<script>alert(1)</script>")
	if g := e.v.want(200, "GET", at+"/raw?p="+url.QueryEscape(page), nil); !strings.HasPrefix(g.h.Get("Content-Type"), "text/plain") || !strings.Contains(g.h.Get("Content-Security-Policy"), "sandbox") {
		t.Error(g.h)
	}

	// the device has the last word
	e.pc.do("DELETE", "/api/app/folders/Docs", nil, 200, nil)
	e.v.want(404, "GET", at, nil)
	e.v.want(404, "GET", at+"/raw?p=in.txt", nil)
	if l := e.b.links()[s.ID]; l.State != "missing" {
		t.Errorf("%+v", l)
	}
	e.pc.do("POST", "/api/app/folders", map[string]string{"path": filepath.Join(e.pc.dir, "Docs")}, 200, nil)
	e.v.want(200, "GET", at, nil)
	if l := e.b.links()[s.ID]; l.State != "active" {
		t.Errorf("%+v", l)
	}
	// and a removed one has none
	e.b.want(200, "DELETE", netURL+"/api/app/devices/"+e.id, nil)
	e.v.want(410, "GET", at, nil)
	if l := e.b.links()[s.ID]; l.State != "unavailable" {
		t.Errorf("%+v", l)
	}
}

func TestLinkWaitsForItsDevice(t *testing.T) {
	e := newFarEnv(t)
	s := e.b.link(200, map[string]any{"device": e.id, "path": "Docs"})
	at := shareURL + "/s/" + s.ID
	e.off(e.pc, e.b, e.id, false)
	start := time.Now()
	g := e.v.want(503, "GET", at, nil)
	if !strings.Contains(g.body, "isn't available right now") || strings.Contains(g.body, "Tower") || g.h.Get("Retry-After") == "" || strings.Count(g.body, "<h1") != 1 {
		t.Error(g.h, g.body)
	}
	e.v.want(503, "GET", at+"/dl?p=plan.txt", nil)
	e.v.want(503, "GET", at+"/thumb?p=plan.txt", nil)
	if d := time.Since(start); d > 3*time.Second {
		t.Error("that took", d)
	}
	if l := e.b.links()[s.ID]; !l.Waiting || l.State != "active" {
		t.Errorf("%+v", l)
	}
	if got, _ := e.a.getShare(s.ID); shareSummary(got)["on_device"] != e.id {
		t.Error("an AI takes the path for one of this server")
	}
	e.b.link(503, map[string]any{"device": e.id, "path": "Docs"})
	e.b.want(200, "PATCH", netURL+"/api/shares/"+s.ID, map[string]any{"label": "Plans"}) // that needs no device
	e.off(e.pc, e.b, e.id, true)
	if err := soon(func() error {
		if g := e.v.send("GET", at, nil); g.code != 200 || !strings.Contains(g.body, "Plans") {
			return errors.New(g.body)
		}
		return nil
	}); err != nil {
		t.Error(err)
	}
	if l := e.b.links()[s.ID]; l.Waiting {
		t.Errorf("%+v", l)
	}
}

func (e *farEnv) whole(b *browser, id string) {
	e.t.Helper()
	if err := soon(func() error {
		if s, err := e.a.getShare(id); err != nil || !s.whole {
			return fmt.Errorf("%v %+v", err, b.links()[id])
		}
		return nil
	}); err != nil {
		e.t.Fatal(err)
	}
}

func TestLinkKeepsACopy(t *testing.T) {
	was := lookEvery
	lookEvery = 0
	t.Cleanup(func() { lookEvery = was })
	e := newFarEnv(t)
	e.pc.write("Docs/Trip/old.txt", "old")
	film := bigFile(t, filepath.Join(e.pc.dir, "Docs", "Trip", "film.mp4"), 5<<20)
	backup := filepath.Join(e.cfg.DataDir, "Music", "Backup", "film.mp4")
	if err := os.MkdirAll(filepath.Dir(backup), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(backup, film, 0o644); err != nil {
		t.Fatal(err)
	}
	e.a.idx.fullScan()
	e.pc.write("Docs/Trip/day/note.txt", "one")
	s := e.b.link(200, map[string]any{"device": e.id, "path": "Docs/Trip", "keep": true})
	if !s.Keep || s.Copy == "" {
		t.Errorf("%+v", s)
	}
	e.whole(e.b, s.ID)
	kept := filepath.Join(e.a.keptRoot(), s.ID, "Trip")
	sameFile(t, filepath.Join(kept, "day", "note.txt"), []byte("one"))
	if _, err := os.Stat(filepath.Join(kept, "film.mp4")); err == nil {
		t.Error("the film was there already, and came again")
	}
	at := shareURL + "/s/" + s.ID
	same := func(what string) {
		t.Helper()
		if g := e.v.want(200, "GET", at, nil); !strings.Contains(g.body, "film.mp4") || !strings.Contains(g.body, "?p=day") {
			t.Error(what, g.body)
		}
		if g := e.v.want(200, "GET", at+"/dl?p=film.mp4", nil); g.body != string(film) {
			t.Error(what, "another film", len(g.body))
		}
		if g := e.v.want(200, "GET", at+"/raw?p=day/note.txt", nil); g.body != "one" {
			t.Error(what, g.body)
		}
		g := e.v.want(200, "GET", at+"/zip", nil)
		if z, err := zip.NewReader(strings.NewReader(g.body), int64(len(g.body))); err != nil || len(z.File) != 3 {
			t.Error(what, "zip", err)
		}
	}
	e.off(e.pc, e.b, e.id, false)
	same("off:")
	if l := e.b.links()[s.ID]; l.Waiting || l.Copy != "" {
		t.Errorf("%+v", l)
	}
	for _, p := range []string{"../../x", "..", ".burrow-part-x"} {
		e.v.want(503, "GET", at+"/raw?p="+url.QueryEscape("day/"+p+"/zz"), nil)
	}
	e.off(e.pc, e.b, e.id, true)

	// what changes there changes here at the next visit
	e.pc.write("Docs/Trip/new.txt", "new")
	e.pc.write("Docs/Trip/day/note.txt", "changed")
	_ = os.Remove(filepath.Join(e.pc.dir, "Docs", "Trip", "old.txt"))
	if err := soon(func() error {
		e.v.want(200, "GET", at, nil)
		n, _ := os.ReadFile(filepath.Join(kept, "day", "note.txt"))
		_, err1 := os.Stat(filepath.Join(kept, "new.txt"))
		_, err2 := os.Stat(filepath.Join(kept, "old.txt"))
		if string(n) != "changed" || err1 != nil || err2 == nil {
			return fmt.Errorf("%s %v %v", n, err1, err2)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// the backup goes: the file is fetched
	_ = os.Remove(backup)
	if g := e.v.want(200, "GET", at+"/dl?p=film.mp4", nil); g.body != string(film) {
		t.Error("without the backup:", len(g.body))
	}
	if err := soon(func() error {
		e.v.want(200, "GET", at, nil)
		_, err := os.Stat(filepath.Join(kept, "film.mp4"))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// not shared any more: the copy isn't shown either
	e.pc.do("DELETE", "/api/app/folders/Docs", nil, 200, nil)
	if err := soon(func() error {
		if g := e.v.send("GET", at, nil); g.code != 404 {
			return fmt.Errorf("%d", g.code)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	e.off(e.pc, e.b, e.id, false)
	if g := e.v.send("GET", at+"/raw?p=new.txt", nil); g.code == 200 {
		t.Error("the copy still opens")
	}
	e.b.want(200, "DELETE", netURL+"/api/shares/"+s.ID, nil)
	if _, err := os.Stat(filepath.Dir(kept)); err == nil {
		t.Error("the copy is still there")
	}
}

func TestLinksCopyGoesWithIt(t *testing.T) {
	e := newFarEnv(t)
	e.write("Music/plan.txt", "the plan of Tower")
	e.a.idx.fullScan()
	s := e.b.link(200, map[string]any{"device": e.id, "path": "Docs/plan.txt", "keep": true})
	two := e.b.link(200, map[string]any{"device": e.id, "path": "Docs/plan.txt"})
	e.b.want(200, "PATCH", netURL+"/api/shares/"+two.ID, map[string]any{"keep": true})
	e.whole(e.b, s.ID)
	e.whole(e.b, two.ID)
	if n := len(e.a.strs(`SELECT share_id FROM kept`)); n != 2 {
		t.Error("the library's file isn't used", n)
	}
	e.b.want(200, "PATCH", netURL+"/api/shares/"+two.ID, map[string]any{"keep": false})
	e.b.want(200, "PATCH", netURL+"/api/shares/"+s.ID, map[string]any{"revoked": true})
	e.a.sweepKept()
	if n := len(e.a.strs(`SELECT share_id FROM kept`)); n != 0 {
		t.Error("left:", n)
	}
	sameFile(t, e.lib("Music/plan.txt"), []byte("the plan of Tower"))
	e.b.want(200, "PATCH", netURL+"/api/shares/"+s.ID, map[string]any{"revoked": false})
	e.whole(e.b, s.ID)
	e.off(e.pc, e.b, e.id, false)
	if g := e.v.want(200, "GET", shareURL+"/s/"+s.ID, nil); !strings.Contains(g.body, "<h1>plan.txt</h1>") {
		t.Error(g.body)
	}
	e.v.want(503, "GET", shareURL+"/s/"+two.ID, nil)
}

// A copy goes on where it was when the device goes away and when the server restarts.
func TestLinksCopyGoesOn(t *testing.T) {
	e := newFarEnv(t)
	film := bigFile(t, filepath.Join(e.pc.dir, "Docs", "film.mp4"), 40<<20)
	s := e.b.link(200, map[string]any{"device": e.id, "path": "Docs/film.mp4", "keep": true})
	e.a.acctOf(1).halfwayTo(t, s.ID)
	e.restart()
	e.b.login(netURL, "ben")
	e.b.reaches(e.id)
	e.whole(e.b, s.ID)
	sameFile(t, filepath.Join(e.a.keptRoot(), s.ID, "film.mp4"), film)
	e.off(e.pc, e.b, e.id, false)
	if g := e.v.want(200, "GET", shareURL+"/s/"+s.ID+"/dl", nil); g.body != string(film) {
		t.Error(len(g.body))
	}
}

func (c *acct) halfwayTo(t *testing.T, link string) {
	t.Helper()
	if err := soon(func() error {
		if j := c.keeping(link); j == nil || j.Done == 0 {
			return errors.New("not begun")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// A phone offers nothing to others: it makes the link and sends what it leads to.
func TestLinkToAPhone(t *testing.T) {
	e := newFarEnv(t)
	e.write("Music/Camera/a.jpg", "a picture")
	e.a.idx.fullScan()
	nas := "/api/peer/" + e.nas()
	var s Share
	e.pc.do("POST", nas+"/api/shares", map[string]any{"device": e.id, "path": "Pictures/Lake", "push": true, "dir": true, "expires_hours": -1}, 200, &s)
	if !s.Pushed || !s.Keep || s.Waiting || s.Expires != 0 || s.Label != "Lake" {
		t.Fatalf("%+v", s)
	}
	at := shareURL + "/s/" + s.ID
	if g := e.v.want(503, "GET", at, nil); !strings.Contains(g.body, "isn't available right now") {
		t.Error(g.body)
	}
	dir := quickPrefix + s.ID + "/Lake"
	sum := func(b string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(b))) }
	var out struct{ Have, Sum bool }
	ask := func(name, body, sha string) {
		e.pc.do("POST", nas+"/api/shares/"+s.ID+"/have", map[string]any{"dir": dir, "name": name, "size": len(body), "mtime": 1700000000123, "sha256": sha}, 200, &out)
	}
	if ask("a.jpg", "a picture", ""); !out.Sum || out.Have {
		t.Errorf("%+v", out)
	}
	if ask("a.jpg", "a picture", sum("a picture")); !out.Have {
		t.Errorf("%+v", out)
	}
	if ask("b.jpg", "another picture", ""); out.Sum || out.Have {
		t.Errorf("%+v", out)
	}
	for _, d := range []string{dir + "/../../x", quickPrefix + s.ID, quickPrefix + s.ID + "/Other", quickPrefix + s.ID + "/Lakes", quickPrefix + "nobody/Lake", dir + "/" + partPrefix + "x"} {
		if code, b, _ := e.pc.req("POST", nas+"/api/uploads", map[string]any{"dir": d, "name": "x", "size": 1}); code == 200 {
			t.Errorf("%s: %s", d, b)
		}
	}
	e.pc.do("POST", nas+"/api/fs/mkdir", map[string]any{"path": dir + "/day"}, 200, nil)
	if code, _, _ := e.pc.req("POST", nas+"/api/fs/mkdir", map[string]any{"path": quickPrefix + s.ID + "/Other"}); code == 200 {
		t.Error("a folder beside the link's")
	}
	var st struct{ ID string }
	e.pc.do("POST", nas+"/api/uploads", map[string]any{"dir": dir + "/day", "name": "b.jpg", "size": 7, "mtime": 1700000000123, "conflict": "skip"}, 200, &st)
	if code, b, _ := e.pc.req("PUT", nas+"/api/uploads/"+st.ID+"?offset=0", []byte("another")); code != 200 {
		t.Fatal(code, string(b))
	}
	e.pc.do("POST", nas+"/api/uploads/"+st.ID+"/finish", map[string]any{}, 200, nil)
	if g := e.v.want(200, "GET", at, nil); !strings.Contains(g.body, "a.jpg") || !strings.Contains(g.body, "?p=day") || strings.Contains(g.body, "Tower") {
		t.Error(g.body)
	}
	if g := e.v.want(200, "GET", at+"/raw?p=a.jpg", nil); g.body != "a picture" {
		t.Error(g.body)
	}
	dir += "/day"
	if ask("b.jpg", "another", ""); !out.Have { // asked again after a break
		t.Errorf("%+v", out)
	}
	if g := e.v.want(200, "GET", at+"/raw?p=day/b.jpg", nil); g.body != "another" {
		t.Error(g.body)
	}
	e.b.want(200, "PATCH", netURL+"/api/shares/"+s.ID, map[string]any{"revoked": true})
	e.a.sweepKept()
	e.b.want(200, "PATCH", netURL+"/api/shares/"+s.ID, map[string]any{"revoked": false})
	if l := e.b.links()[s.ID]; l.State != "missing" {
		t.Errorf("%+v", l)
	}
	e.v.want(404, "GET", at, nil)
	sameFile(t, e.lib("Music/Camera/a.jpg"), []byte("a picture"))
}

func TestVisitorsHaveLimits(t *testing.T) {
	var v visitors
	var done []func()
	for i := range visitDevice {
		f, ok := v.take("d", fmt.Sprint(i/visitAddress), 1)
		if !ok {
			t.Fatal(i)
		}
		done = append(done, f)
	}
	if _, ok := v.take("d", "x", 1); ok {
		t.Error("more than one device's share")
	}
	if _, ok := v.take("e", "0", 1); ok {
		t.Error("more than one visitor's share")
	}
	for _, f := range done {
		f()
	}
	if len(v.files) != 0 {
		t.Error(v.files)
	}
}

// How a link to another device compares with one to the server's own file, and what 50
// visitors who hardly take anything cost. Both ends run in this process, so the memory is
// that of the visitors, the server and the device together.
func TestLinkToAnotherDeviceSpeed(t *testing.T) {
	if os.Getenv("BURROW_SPEED") == "" {
		t.Skip("set BURROW_SPEED=1")
	}
	e := newFarEnv(t)
	near := e.hostEnv.pc("Near", true)
	nearID := e.b.addByCode(netURL, near)
	e.b.reaches(nearID)
	const size = 256 << 20
	data := bytes.Repeat([]byte("0123456789abcdef"), size/16)
	e.write("Music/big.bin", string(data))
	for _, d := range []*device{e.pc, near} {
		d.write("Docs/big.bin", string(data))
	}
	get := func(u, ip, rng string) *http.Response {
		r, _ := http.NewRequest("GET", u, nil)
		r.Header.Set("X-Forwarded-For", ip)
		if rng != "" {
			r.Header.Set("Range", rng)
		}
		res, err := e.v.c.Do(r)
		if err != nil || res.StatusCode > 299 {
			t.Fatal(err, res)
		}
		return res
	}
	mem := func() float64 {
		runtime.GC()
		debug.FreeOSMemory()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return float64(m.HeapInuse+m.StackInuse) / (1 << 20)
	}
	{
		at := shareURL + "/s/" + e.b.link(200, map[string]any{"device": e.id, "path": "Docs/big.bin"}).ID + "/raw"
		tr := e.now.Load().Clone()
		dial := tr.DialContext
		tr.DialContext = func(ctx context.Context, n, a string) (net.Conn, error) {
			c, err := dial(ctx, n, a)
			if err == nil {
				_ = c.(*net.TCPConn).SetReadBuffer(8 << 10) // else the loopback takes megabytes for them
			}
			return c, err
		}
		tr.DisableKeepAlives = true
		before, lines := mem(), runtime.NumGoroutine()
		ctx, leave := context.WithCancel(context.Background())
		var took atomic.Int64
		for i := range 50 {
			r, _ := http.NewRequestWithContext(ctx, "GET", at, nil)
			r.Header.Set("X-Forwarded-For", fmt.Sprintf("203.0.113.%d", 100+i))
			res, err := tr.RoundTrip(r)
			if err != nil || res.StatusCode != 200 {
				t.Fatal(i, err)
			}
			go func() { // 200 KB a second
				defer res.Body.Close()
				for b := make([]byte, 20<<10); ; time.Sleep(100 * time.Millisecond) {
					n, err := io.ReadFull(res.Body, b)
					if took.Add(int64(n)); err != nil {
						return
					}
				}
			}()
		}
		time.Sleep(20 * time.Second)
		during := mem()
		t.Logf("50 slow visitors, %d KB/s each: %.1f MB more, %d goroutines more", took.Load()/50/20/1000, during-before, runtime.NumGoroutine()-lines)
		leave()
		time.Sleep(3 * time.Second)
		t.Logf("after they left: %.1f MB more, %d goroutines more; counted %v", mem()-before, runtime.NumGoroutine()-lines, e.a.visits.files)
	}
	for _, x := range []struct {
		what string
		in   map[string]any
	}{{"the server's own file", map[string]any{"path": "Music/big.bin"}}, {"on a device at home", map[string]any{"device": nearID, "path": "Docs/big.bin"}}, {"on a device through the relay", map[string]any{"device": e.id, "path": "Docs/big.bin"}}} {
		at := shareURL + "/s/" + e.b.link(200, x.in).ID + "/raw"
		var first, all time.Duration
		for range 20 {
			start := time.Now()
			res := get(at, "203.0.113.50", "bytes=100000-100099")
			_, _ = res.Body.Read(make([]byte, 1))
			first += time.Since(start)
			res.Body.Close()
		}
		for range 3 {
			start := time.Now()
			res := get(at, "203.0.113.50", "")
			n, err := io.Copy(io.Discard, res.Body)
			res.Body.Close()
			if n != size || err != nil {
				t.Fatal(n, err)
			}
			all += time.Since(start)
		}
		t.Logf("%-30s first byte %6.2f ms, %5.0f MB/s", x.what, float64(first.Microseconds())/20e3, 3*float64(size)/1e6/all.Seconds())
	}
}
