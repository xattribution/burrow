package main

// What the app in the browser asks a server for: another folder for a link while files
// come in through it, sorting, limits, and a copy that is paused.

import (
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"fmt"
	"io"
	"mime/multipart"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func (h *hostEnv) lib(p string) string { return filepath.Join(h.cfg.DataDir, filepath.FromSlash(p)) }

func randBytes(n int) []byte { b := make([]byte, n); _, _ = rand.Read(b); return b }

func TestAppInTheBrowser(t *testing.T) {
	h := newHostEnv(t, "Music", "Photos")
	h.user("ben", true)
	h.user("ann", false, "Photos")
	b, a := h.browser("203.0.113.9").login(netURL, "ben"), h.browser("203.0.113.10").login(netURL, "ann")
	if g := b.want(200, "GET", netURL+"/", nil); !strings.Contains(g.body, "/app/main.js") {
		t.Fatal(g.body)
	}
	for f, code := range map[string]int{"main.js": 200, "send.js": 200, "tokens.css": 200, "index.html": 404, "test/_mock.mjs": 404, "..%2fapp.js": 404} {
		if g := b.send("GET", netURL+"/app/"+f, nil); g.code != code && g.code/100 != 3 {
			t.Errorf("%s: %d", f, g.code)
		}
	}
	type st struct {
		Host struct {
			User    string
			Admin   bool
			Folders []sharedFolder
		}
		Folders []sharedFolder
	}
	var x, y st
	b.want(200, "GET", netURL+"/api/app/state", nil).into(t, &x)
	a.want(200, "GET", netURL+"/api/app/state", nil).into(t, &y)
	if len(x.Host.Folders) != 2 || x.Host.Folders[0].Files != 1 || x.Host.Folders[0].Path == "" || !x.Host.Admin {
		t.Fatal(x)
	}
	if len(y.Host.Folders) != 1 || y.Host.Folders[0].Name != "Photos" || y.Host.Folders[0].Path != "" || y.Host.Admin || y.Folders != nil {
		t.Fatal(y) // no more than she may see, and not where it is
	}
	if g := a.want(200, "GET", netURL+"/api/settings", nil); strings.Contains(g.body, "stun") {
		t.Fatal(g.body)
	}
	b.want(400, "PUT", netURL+"/api/settings", map[string]any{"stun_helper": "http://x"})
	b.want(200, "PUT", netURL+"/api/settings", map[string]any{"stun": "helper", "stun_helper": "stun.example.com:3478"})
	if g := b.want(200, "GET", netURL+"/v1/config", nil); !strings.Contains(g.body, `"stun":["stun.example.com:3478"]`) {
		t.Fatal(g.body)
	}
	b.want(200, "PUT", netURL+"/api/settings", map[string]any{"stun": "off"})
	if g := b.want(200, "GET", netURL+"/v1/config", nil); !strings.Contains(g.body, `"stun":[]`) {
		t.Fatal(g.body)
	}
	a.want(403, "POST", netURL+"/api/app/stun", map[string]any{})
}

// The folder of a link changes while a large file is halfway: it goes on in the new one.
func TestLinkGetsAnotherFolder(t *testing.T) {
	h := newHostEnv(t, "Music", "Photos")
	h.user("ben", true)
	h.user("ann", false, "Photos")
	b, a := h.browser("203.0.113.9").login(netURL, "ben"), h.browser("203.0.113.10").login(netURL, "ann")
	var s Share
	a.want(403, "POST", netURL+"/api/shares", map[string]any{"mode": "drop", "label": "x"}) // below /drop is for admins
	a.want(400, "POST", netURL+"/api/shares", map[string]any{"mode": "drop", "path": "Music", "password": "p"})
	b.want(400, "POST", netURL+"/api/shares", map[string]any{"mode": "drop", "path": "Music", "sort": "sender"})
	b.want(200, "POST", netURL+"/api/shares", map[string]any{"mode": "drop", "path": "Music", "max_bytes": 30 << 20}).into(t, &s)
	if s.Path != "Music" || s.Label != "Music" || s.Outside {
		t.Fatal(s)
	}
	big := randBytes(sendBlock + 100000)
	v := h.browser("203.0.113.77")
	at := shareURL + "/s/" + s.ID + "/send-"
	var l sendReply
	list := func(size int, name string) sendReply {
		var l sendReply
		v.want(200, "POST", at+"list", map[string]any{"files": 1, "bytes": size, "last": true, "items": []sendItem{{Path: name, Size: int64(size), Mtime: 1.6e12}}}).into(t, &l)
		return l
	}
	l = list(len(big), "clip.mov")
	piece := func(n int, body []byte) {
		v.want(200, "PUT", fmt.Sprintf("%spiece?f=%s&b=%d&at=0&sum=%s", at, l.Items[0].ID, n, sumOf(body)), body)
	}
	piece(0, big[:sendBlock])

	a.want(404, "PATCH", netURL+"/api/shares/"+s.ID, map[string]any{"path": "Photos"})
	for _, p := range []string{"", "Nowhere", "Music/in Music.txt"} {
		if g := b.send("PATCH", netURL+"/api/shares/"+s.ID, map[string]any{"path": p}); g.code != 400 {
			t.Errorf("%q: %d %s", p, g.code, g.body)
		}
	}
	b.want(200, "PATCH", netURL+"/api/shares/"+s.ID, map[string]any{"path": "Photos"}).into(t, &s)
	if s.Path != "Photos" {
		t.Fatal(s)
	}
	piece(1, big[sendBlock:])
	if got, _ := os.ReadFile(h.lib("Photos/clip.mov")); !bytes.Equal(got, big) {
		t.Fatal("it didn't go on in the new folder:", len(got))
	}
	nothingLeft2(t, h.lib("Music"), 0)

	// once more: what arrived counts where it is, and comes along when asked
	b.want(200, "PATCH", netURL+"/api/shares/"+s.ID, map[string]any{"path": "Music"})
	if l := list(len(big), "clip.mov"); !l.Items[0].Done {
		t.Fatal("it would come twice", l)
	}
	b.want(200, "PATCH", netURL+"/api/shares/"+s.ID, map[string]any{"path": "Music", "move": true})
	if err := soon(func() error { _, err := os.Stat(h.lib("Music/clip.mov")); return err }); err != nil {
		t.Fatal(err)
	}
	if l := list(len(big), "clip.mov"); !l.Items[0].Done {
		t.Fatal("it would come twice", l)
	}
	// a name that is taken gets a number, and that is the name the app is told
	h.write("Music/note.txt", "mine")
	l = list(5, "note.txt")
	piece(0, []byte("yours"))
	var vs struct {
		Receives []struct{ Transfers []struct{ Saved []string } }
	}
	b.want(200, "GET", netURL+"/api/app/receives?here=1", nil).into(t, &vs)
	if got := fmt.Sprint(vs); !strings.Contains(got, "[note (2).txt]") {
		t.Fatal(got)
	}
	if g := v.send("POST", at+"list", map[string]any{"files": 1, "bytes": 25 << 20, "last": true, "items": []sendItem{{Path: "more.mov", Size: 25 << 20, Mtime: 1.6e12}}}); g.code != 400 || !strings.Contains(g.body, "30.0 MB in all") {
		t.Fatal(g.code, g.body)
	}
	// deleting the link leaves the folder alone
	b.want(200, "DELETE", netURL+"/api/shares/"+s.ID+"?purge=1", nil)
	if _, err := os.Stat(h.lib("Music/clip.mov")); err != nil {
		t.Fatal("the folder went with the link")
	}
}

func TestCodeGetsAnotherFolder(t *testing.T) {
	h := newHostEnv(t, "Music", "Photos")
	h.user("ben", true)
	b := h.browser("203.0.113.9").login(netURL, "ben")
	var s Share
	b.want(400, "POST", netURL+"/api/shares", map[string]any{"mode": "receive", "path": "Music", "password": "x"})
	b.want(200, "POST", netURL+"/api/shares", map[string]any{"mode": "receive", "path": "Music", "sort": "day"}).into(t, &s)
	otherComputer(t)
	x := &rxLink{a: h.a, s: s, u: h.a.activeUser(1), t: send16(), abs: h.lib("Music"), folders: map[string]string{}}
	day := time.Now().Format("2006-01-02")
	if d, err := x.folder([]string{"a.txt"}); err != nil || d != day {
		t.Fatal(d, err)
	}
	if d, err := x.folder([]string{"Trip", "b", "a.txt"}); err != nil || d != day+"/Trip/b" {
		t.Fatal(d, err)
	}
	h.write("Music/"+day+"/Other/there.txt", "mine")
	if d, err := x.folder([]string{"Other", "a.txt"}); err != nil || d != day+"/Other (2)" {
		t.Fatal("it went into a folder that isn't the sender's:", d, err)
	}
	b.want(200, "PATCH", netURL+"/api/shares/"+s.ID, map[string]any{"path": "Photos", "sort": ""})
	if err := x.moved(); err != nil || x.s.Path != "Photos" || x.abs != h.lib("Photos") {
		t.Fatal(err, x.s.Path, x.abs)
	}
	var v views
	b.want(200, "GET", netURL+"/api/app/receives?here=1", nil).into(t, &v)
	if len(v.Receives) != 1 || v.Receives[0].Path != "Photos" || v.Receives[0].Sort != "" {
		t.Fatal(v)
	}
}

func TestHostedCopyPaused(t *testing.T) {
	h := newHostEnv(t, "Music")
	ben := h.user("ben", true)
	b := h.browser("203.0.113.9").login(netURL, "ben")
	d := h.pc("Tower", true)
	id := b.addByCode(netURL, d)
	data := randBytes(40 << 20)
	if err := os.WriteFile(filepath.Join(d.dir, "Docs", "long.bin"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	var j struct{ ID string }
	if err := soon(func() error {
		g := b.send("POST", netURL+"/api/app/copy", map[string]any{"from": map[string]string{"device": id, "path": "Docs/long.bin"}, "to": map[string]string{"path": "Music/long.bin"}})
		if g.code != 200 {
			return fmt.Errorf("%d %s", g.code, g.body)
		}
		g.into(t, &j)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	b.want(200, "POST", netURL+"/api/app/copy/"+j.ID, map[string]string{"action": "pause"})
	state := func() job {
		js := h.acct(ben).copies.snapshot(ben, j.ID)
		if len(js) == 0 {
			return job{}
		}
		return js[0]
	}
	if err := soon(func() error {
		if s := state().State; s != "paused" {
			return fmt.Errorf("it is %s", s)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(h.lib("Music/long.bin")); err == nil {
		t.Fatal("it went on")
	}
	h.restart()
	b = h.browser("203.0.113.9").login(netURL, "ben")
	if s := state().State; s != "paused" {
		t.Fatal("after a restart it is ", s)
	}
	b.want(404, "POST", netURL+"/api/app/copy/nope", map[string]string{"action": "resume"})
	b.want(200, "POST", netURL+"/api/app/copy/"+j.ID, map[string]string{"action": "resume"})
	if err := soon(func() error {
		if s := state(); s.State != "done" {
			return fmt.Errorf("%s %s", s.State, s.Error)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(h.lib("Music/long.bin")); !bytes.Equal(got, data) {
		t.Fatal("it arrived wrong")
	}
}

// Over a slow line the app comes compressed, and the page names all of it at once.
func TestTheAppComesSmall(t *testing.T) {
	h := newHostEnv(t, "Photos")
	h.user("ben", true)
	b := h.browser("203.0.113.9").login(netURL, "ben")
	page := b.want(200, "GET", netURL+"/", nil).body
	for _, f := range []string{"util.js", "files.js", "server.js"} {
		if !strings.Contains(page, `<link rel="modulepreload" href="/app/`+f+`">`) {
			t.Errorf("the page doesn't ask for %s", f)
		}
	}
	plain, small := b.want(200, "GET", netURL+"/app/util.js", nil), b.send("GET", netURL+"/app/util.js", nil, "Accept-Encoding", "gzip")
	if plain.h.Get("Content-Encoding") != "" || small.h.Get("Content-Encoding") != "gzip" || small.h.Get("Vary") != "Accept-Encoding" {
		t.Fatal(plain.h, small.h)
	}
	z, err := gzip.NewReader(strings.NewReader(small.body))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := io.ReadAll(z); err != nil || string(got) != plain.body || len(small.body)*2 > len(got) {
		t.Fatalf("%v: %d bytes, %d compressed", err, len(got), len(small.body))
	}
}

// A folder that is shown for the first time was there before: nothing in it is new.
func TestAFolderNewlyShownIsNoNews(t *testing.T) {
	h := newHostEnv(t, "Music", "Photos")
	h.user("ben", true)
	b := h.browser("203.0.113.9").login(netURL, "ben")
	b.want(200, "PUT", netURL+"/api/settings", map[string]any{"roots": []string{"Photos"}})
	h.a.idx.fullScan()
	if err := os.WriteFile(h.lib("Photos/new.txt"), []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	b.want(200, "PUT", netURL+"/api/settings", map[string]any{"roots": []string{"Music", "Photos"}})
	h.a.idx.fullScan()
	if g := b.want(200, "GET", netURL+"/api/changes?kind=added", nil).body; !strings.Contains(g, "Photos/new.txt") || strings.Contains(g, "Music/") {
		t.Fatal(g)
	}
}

func TestSizesReadAsInTheApp(t *testing.T) {
	for n, want := range map[int64]string{0: "0 bytes", 1: "1 byte", 999: "999 bytes", 1000: "1 KB", 105472: "103 KB", 5 << 20: "5.0 MB", 200 << 20: "200 MB", 1023 << 20: "1.0 GB"} {
		if got := sizeWords(n); got != want {
			t.Errorf("%d: %s, not %s", n, got, want)
		}
	}
}

// A stranger's upload link can lead into a shared folder, so no name from there may hide what
// a file is or make a computer that opens the folder do something. Three ways lead in.
func TestNamesFromStrangers(t *testing.T) {
	h := newHostEnv(t, "Music")
	h.user("ben", true)
	b := h.browser("203.0.113.9").login(netURL, "ben")
	x := h.browser("198.51.100.7")
	var s Share
	b.want(200, "POST", netURL+"/api/shares", map[string]any{"mode": "drop", "path": "Music"}).into(t, &s)

	names := []string{"in/photo\u202egpj.exe", "in/Desktop.ini", "autorun.inf", "fine Übung.txt"}
	var items []sendItem
	for _, n := range names {
		items = append(items, sendItem{Path: n, Size: 1, Mtime: 1.6e12})
	}
	var l sendReply
	x.want(200, "POST", s.URL+"/send-list", map[string]any{"items": items, "files": len(items), "bytes": len(items), "last": true, "who": "me"}).into(t, &l)
	var ids []string
	var bodies [][]byte
	for _, it := range l.Items {
		ids, bodies = append(ids, it.ID), append(bodies, []byte("x"))
	}
	x.want(200, "POST", s.URL+"/send-bundle", bundleOf(ids, bodies...))
	x.want(200, "POST", s.URL+"/upload-start", map[string]any{"name": "a\u2067b.exe", "size": 0})
	var form bytes.Buffer
	mw := multipart.NewWriter(&form)
	w, _ := mw.CreateFormFile("files", "c\u202ed.exe")
	_, _ = w.Write([]byte("x"))
	mw.Close()
	if g := x.send("POST", s.URL+"/upload", form.Bytes(), "Content-Type", mw.FormDataContentType()); g.code != 200 {
		t.Fatal(g.code, g.body)
	}
	for _, n := range []string{"in/photo_gpj.exe", "in/_Desktop.ini", "_autorun.inf", "fine Übung.txt", "a_b.exe", "c_d.exe"} {
		if _, err := os.Stat(filepath.Join(h.cfg.DataDir, "Music", n)); err != nil {
			t.Error(err)
		}
	}
}
