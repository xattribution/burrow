package main

// Copying between a NAS and the devices on a person's account, in the browser.

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func (b *browser) copyTo(code int, fromDev, from, toDev, to string) string {
	b.h.t.Helper()
	g := b.want(code, "POST", netURL+"/api/app/copy", map[string]any{"from": map[string]string{"device": fromDev, "path": from}, "to": map[string]string{"device": toDev, "path": to}})
	if code != 200 {
		return g.body
	}
	var out struct{ ID string }
	g.into(b.h.t, &out)
	return out.ID
}

func (b *browser) copies() (js []job) {
	b.h.t.Helper()
	b.want(200, "GET", netURL+"/api/app/copy", nil).into(b.h.t, &js)
	return js
}

// copied waits for a copy to come to the state want and returns it.
func (b *browser) copied(id, want string) job {
	b.h.t.Helper()
	var last job
	for end := time.Now().Add(60 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		for _, j := range b.copies() {
			if j.ID == id {
				last = j
			}
		}
		if last.State == want {
			return last
		}
		if last.Ended > 0 {
			break
		}
	}
	b.h.t.Fatalf("not %s: %+v", want, last)
	return last
}

// halfway waits until a part has been copied.
func (c *acct) halfway(t *testing.T, id string) {
	t.Helper()
	u := &User{ID: c.uid}
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
		js := c.copies.snapshot(u, id)
		if len(js) == 1 && js[0].Done > 0 && js[0].State == "copying" {
			return
		}
		if len(js) == 1 && js[0].Ended > 0 {
			t.Fatalf("over before it was halfway: %+v", js[0])
		}
	}
	t.Fatal("nothing was copied")
}

func sameFile(t *testing.T, got string, want []byte) {
	t.Helper()
	b, err := os.ReadFile(got)
	if err != nil || sha256.Sum256(b) != sha256.Sum256(want) {
		t.Fatalf("%s arrived wrong: %d of %d bytes, %v", got, len(b), len(want), err)
	}
}

// nothingLeft: no unfinished file lies around in dir.
func nothingLeft(t *testing.T, dir string) {
	t.Helper()
	if err := soon(func() error {
		var parts []string
		_ = filepath.WalkDir(dir, func(p string, _ os.DirEntry, _ error) error {
			if strings.HasPrefix(filepath.Base(p), partPrefix) {
				parts = append(parts, p)
			}
			return nil
		})
		if len(parts) > 0 {
			return fmt.Errorf("left behind: %v", parts)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func bigFile(t *testing.T, p string, size int) []byte {
	t.Helper()
	b := make([]byte, size)
	_, _ = rand.New(rand.NewSource(int64(size))).Read(b)
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return b
}

func (b *browser) reaches(id string) {
	b.h.t.Helper()
	if err := soon(func() error {
		if g := b.send("GET", netURL+"/api/peer/"+id+"/api/ls?path=", nil); g.code != 200 {
			return errors.New(g.body)
		}
		return nil
	}); err != nil {
		b.h.t.Fatal(err)
	}
}

func TestHostedCopy(t *testing.T) {
	h := newHostEnv(t, "Music", "Private")
	ben := h.user("ben", true)
	h.user("anna", false, "Music")
	b, anna := h.browser("203.0.113.9").login(netURL, "ben"), h.browser("203.0.113.8").login(netURL, "anna")
	d, d2 := h.pc("Tower", false), h.pc("Laptop", true)
	pc, pc2 := b.addByCode(netURL, d), b.addByCode(netURL, d2)
	b.reaches(pc)
	b.reaches(pc2)
	nas, docs, docs2 := h.cfg.DataDir, filepath.Join(d.dir, "Docs"), filepath.Join(d2.dir, "Docs")
	old := time.UnixMilli(1700000000123)

	// a file each way, with its date
	id := b.copyTo(200, "", "Music/in Music.txt", pc, "Docs/song.txt")
	if j := b.copied(id, "done"); j.Files != 1 || j.FilesDone != 1 || j.Total != 10 || j.Done != 10 || j.ToDevice != pc || j.FromDevice != "" || j.Skipped != 0 {
		t.Fatalf("%+v", j)
	}
	sameFile(t, filepath.Join(docs, "song.txt"), []byte("from Music"))
	_ = os.Chtimes(filepath.Join(docs, "plan.txt"), old, old)
	b.copied(b.copyTo(200, pc, "Docs/plan.txt", "", "Music/plan.txt"), "done")
	sameFile(t, filepath.Join(nas, "Music/plan.txt"), []byte("the plan of Tower"))
	if fi, _ := os.Stat(filepath.Join(nas, "Music/plan.txt")); fi.ModTime().UnixMilli() != old.UnixMilli() {
		t.Fatal("another date:", fi.ModTime())
	}
	if g := b.want(200, "GET", netURL+"/api/search?q=plan", nil); lsNames(t, g) != "plan.txt" {
		t.Fatal("the copy isn't found:", g.body)
	}

	// a whole shared folder, with folders, an empty one and an empty file, to the NAS, on to
	// the other PC and from one PC to the other
	for i := range 40 {
		d.write(fmt.Sprintf("Docs/Trip/day %d/note.txt", i%7), "day")
		d.write(fmt.Sprintf("Docs/Trip/day %d/%d ü #&?.txt", i%7, i), strings.Repeat("x", i))
	}
	_ = os.Mkdir(filepath.Join(docs, "Trip", "empty"), 0o755)
	tree := func(dir string) (out string) {
		_ = filepath.WalkDir(dir, func(p string, e os.DirEntry, _ error) error {
			rel, _ := filepath.Rel(dir, p)
			c, _ := os.ReadFile(p)
			out += rel + "=" + string(c) + "\n"
			return nil
		})
		return out
	}
	if j := b.copied(b.copyTo(200, pc, "Docs", "", "Music/Tower"), "done"); j.Files != 49 || j.FilesDone != 49 || j.Done != j.Total {
		t.Fatalf("%+v", j)
	}
	b.copied(b.copyTo(200, "", "Music/Tower/Trip", pc2, "Docs/Trip"), "done")
	b.copied(b.copyTo(200, pc, "Docs/Trip", pc2, "Docs/Direct"), "done")
	for _, got := range []string{filepath.Join(nas, "Music/Tower/Trip"), filepath.Join(docs2, "Trip"), filepath.Join(docs2, "Direct")} {
		if tree(got) != tree(filepath.Join(docs, "Trip")) {
			t.Fatalf("%s is different:\n%s", got, tree(got))
		}
	}

	// a taken name, and places there are none
	before := len(b.copies())
	for _, x := range [][4]string{{"", "Music/in Music.txt", pc, "Docs/plan.txt"}, {pc, "Docs/plan.txt", "", "Music/in Music.txt"}, {pc, "Docs/Trip", "", "Music/Tower"},
		{"", "Music", pc, "Docs/TRIP"}, {pc, "Docs/plan.txt", pc, "Docs/plan.txt"}} {
		if s := b.copyTo(409, x[0], x[1], x[2], x[3]); !strings.Contains(s, "already there") {
			t.Fatal(s)
		}
	}
	b.copyTo(400, pc, "Docs/Trip", pc, "Docs/Trip/inside")
	b.copyTo(400, "", "Music", "", "Music/again")
	b.copyTo(404, pc, "Docs/no.txt", "", "Music/no.txt")
	b.copyTo(404, "", "Music/no.txt", pc, "Docs/no.txt")
	b.copyTo(404, "", "../state/burrow.db", pc, "Docs/x.db")
	b.copyTo(404, pc, "../state/burrow.db", "", "Music/x.db")
	b.copyTo(404, "", "Music/in Music.txt", strings.Repeat("ab", 16), "Docs/x")
	b.copyTo(404, "", "Music/in Music.txt", "../../v1/me", "Docs/x")
	b.copyTo(400, "", "Music/in Music.txt", pc, "loose.txt")
	b.copyTo(400, "", "Music/in Music.txt", "", "loose.txt")
	b.copyTo(400, pc, "Docs/plan.txt", "", "Music/.burrow-x")
	if n := len(b.copies()); n != before {
		t.Fatal("a refused copy is on the list")
	}

	// the rest arrives when one file can't
	d.write("Docs/Odd/good.txt", "good")
	d.write("Docs/Odd/kept/kept out", "x")
	h.a.st.set("excludes", "kept")
	h.a.idx.reloadSettings()
	if j := b.copied(b.copyTo(200, pc, "Docs/Odd", "", "Music/Odd"), "done"); j.FilesDone != 1 || j.Skipped != 1 || len(j.Problems) != 1 || j.Problems[0].Path != "kept" {
		t.Fatalf("%+v", j)
	}

	// only the person's own, and what they may do on the NAS
	if js := anna.copies(); len(js) != 0 {
		t.Fatal("Anna sees Ben's copies:", js)
	}
	annas := h.pc("Anna's PC", false)
	apc := anna.addByCode(netURL, annas)
	anna.reaches(apc)
	anna.copyTo(404, "", "Private/in Private.txt", apc, "Docs/x.txt")
	anna.copyTo(404, "", "Music/in Music.txt", pc, "Docs/x.txt")
	anna.copyTo(404, pc, "Docs/plan.txt", "", "Music/x.txt")
	anna.copyTo(404, apc, "Docs/plan.txt", "", "Private/x.txt")
	if g := anna.send("DELETE", netURL+"/api/app/copy/"+id, nil); g.code != 404 {
		t.Fatal("Anna ends Ben's copy:", g.code)
	}
	_ = h.a.saveGrants(h.acct(ben).uid+1, []Grant{{Path: "Music", Read: true}, {Path: "Music/Tower/Trip/day 1"}})
	anna.copyTo(403, apc, "Docs/plan.txt", "", "Music/x.txt")
	if j := anna.copied(anna.copyTo(200, "", "Music/Tower/Trip", apc, "Docs/Trip"), "done"); j.Problems != nil {
		t.Fatalf("%+v", j)
	}
	if _, err := os.Stat(filepath.Join(annas.dir, "Docs/Trip/day 2/note.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(annas.dir, "Docs/Trip/day 1")); err == nil {
		t.Fatal("Anna got a folder she can't open")
	}
	h.browser("203.0.113.7").want(401, "GET", netURL+"/api/app/copy", nil)
	if g := b.send("POST", netURL+"/api/app/copy", map[string]any{}, "X-Burrow", ""); g.code != 403 {
		t.Fatal("from another site:", g.code)
	}
	var js []job
	if b.want(200, "GET", netURL+"/api/jobs", nil).into(t, &js); len(js) != 0 {
		t.Fatal("tokens and phones see these copies:", js)
	}
	b.want(200, "DELETE", netURL+"/api/app/copy/"+id, nil)
	if len(b.copies()) != before {
		t.Fatal("still on the list")
	}
}

// A device that is gone for a while in the middle of a file.
func TestHostedCopyGoesOn(t *testing.T) {
	h := newHostEnv(t, "Music")
	ben := h.user("ben", true)
	b := h.browser("203.0.113.9").login(netURL, "ben")
	d, d2 := h.pc("Tower", false), h.pc("Laptop", false)
	pc, pc2 := b.addByCode(netURL, d), b.addByCode(netURL, d2)
	b.reaches(pc)
	b.reaches(pc2)
	c, docs := h.acct(ben), filepath.Join(d.dir, "Docs")
	want := bigFile(t, filepath.Join(h.cfg.DataDir, "Music", "film.bin"), 48<<20)
	from := bigFile(t, filepath.Join(docs, "own.bin"), 48<<20+77)

	away := func(id string, x *device) {
		t.Helper()
		c.halfway(t, id)
		x.n.a.acct.stop()
		if j := b.copied(id, "waiting"); j.Away == "" || j.Done == 0 || j.Done == j.Total {
			t.Fatalf("%+v", j)
		}
		x.n.a.acct.start()
	}
	id := b.copyTo(200, "", "Music/film.bin", pc, "Docs/film.bin")
	away(id, d)
	if j := b.copied(id, "done"); j.Done != int64(len(want)) || j.Away != "" {
		t.Fatalf("%+v", j)
	}
	sameFile(t, filepath.Join(docs, "film.bin"), want)
	id = b.copyTo(200, pc, "Docs/own.bin", "", "Music/own.bin")
	away(id, d)
	if j := b.copied(id, "done"); j.Done != int64(len(from)) {
		t.Fatalf("%+v", j)
	}
	sameFile(t, filepath.Join(h.cfg.DataDir, "Music", "own.bin"), from)
	id = b.copyTo(200, pc, "Docs/own.bin", pc2, "Docs/own.bin")
	away(id, d2)
	b.copied(id, "done")
	sameFile(t, filepath.Join(d2.dir, "Docs", "own.bin"), from)

	// canceled: nothing half done stays, also while a device is away
	id = b.copyTo(200, "", "Music/film.bin", pc, "Docs/second.bin")
	c.halfway(t, id)
	b.want(200, "DELETE", netURL+"/api/app/copy/"+id, nil)
	b.copied(id, "canceled")
	id = b.copyTo(200, pc, "Docs/own.bin", "", "Music/second.bin")
	c.halfway(t, id)
	d.n.a.acct.stop()
	b.copied(id, "waiting")
	b.want(200, "DELETE", netURL+"/api/app/copy/"+id, nil)
	b.copied(id, "canceled")
	d.n.a.acct.start()
	b.reaches(pc)
	nothingLeft(t, h.cfg.DataDir)
	nothingLeft(t, d.dir)
	for _, p := range []string{filepath.Join(docs, "second.bin"), filepath.Join(h.cfg.DataDir, "Music", "second.bin")} {
		if _, err := os.Stat(p); err == nil {
			t.Fatal("half a file is there:", p)
		}
	}

	// changed in the meantime: never half of one and half of the other
	id = b.copyTo(200, pc, "Docs/own.bin", "", "Music/changed.bin")
	c.halfway(t, id)
	d.n.a.acct.stop()
	b.copied(id, "waiting")
	other := bytes.Repeat([]byte("new"), 1000)
	if err := os.WriteFile(filepath.Join(docs, "own.bin"), other, 0o644); err != nil {
		t.Fatal(err)
	}
	d.n.a.acct.start()
	if j := b.copied(id, "done"); j.Total != 3000 || j.Done != 3000 {
		t.Fatalf("%+v", j)
	}
	sameFile(t, filepath.Join(h.cfg.DataDir, "Music", "changed.bin"), other)

	// taken off the account, and gone for too long
	id = b.copyTo(200, "", "Music/film.bin", pc, "Docs/third.bin")
	c.halfway(t, id)
	b.want(200, "DELETE", netURL+"/api/app/devices/"+pc, nil)
	if j := b.copied(id, "failed"); !strings.Contains(j.Error, "Tower isn't on your account") {
		t.Fatalf("%+v", j)
	}
	was := copyPatience
	copyPatience = time.Second
	defer func() { copyPatience = was }()
	id = b.copyTo(200, "", "Music/film.bin", pc2, "Docs/third.bin")
	c.halfway(t, id)
	d2.n.a.acct.stop()
	if j := b.copied(id, "failed"); !strings.Contains(j.Error, "Laptop was away") {
		t.Fatalf("%+v", j)
	}
}

// The same folder to the same place once more: what is there stays and only the rest goes.
func TestHostedCopyFillsAFolder(t *testing.T) {
	h := newHostEnv(t, "Music")
	h.user("ben", true)
	b := h.browser("203.0.113.9").login(netURL, "ben")
	x := h.pc("Tower", false)
	pc := b.addByCode(netURL, x)
	b.reaches(pc)
	docs, music := filepath.Join(x.dir, "Docs"), filepath.Join(h.cfg.DataDir, "Music")
	for i := range 60 {
		x.write(fmt.Sprintf("Docs/Trip/a/%d.txt", i), strings.Repeat("x", i))
	}
	x.write("Docs/Trip/b.txt", "b")
	more := func(code int, from, to copyPlace, on bool) string {
		return b.want(code, "POST", netURL+"/api/app/copy", map[string]any{"from": map[string]string{"device": from.Device, "path": from.Path}, "to": map[string]string{"device": to.Device, "path": to.Path}, "more": on}).body
	}
	id := func(s string) string {
		var o struct{ ID string }
		_ = json.Unmarshal([]byte(s), &o)
		return o.ID
	}
	there, here := copyPlace{pc, "Docs/Trip"}, copyPlace{"", "Music/Trip"}
	b.copied(id(more(200, there, here, false)), "done")
	for _, way := range [][2]copyPlace{{there, here}, {here, there}} {
		to := music
		if way[0] == here {
			to = docs
		}
		_ = os.RemoveAll(filepath.Join(to, "Trip", "b.txt"))
		_ = os.RemoveAll(filepath.Join(to, "Trip", "a", "7.txt"))
		for i := range 55 { // others have these names now; more in a row than end a copy
			if i != 7 {
				if err := os.WriteFile(filepath.Join(to, "Trip", "a", fmt.Sprintf("%d.txt", i)), []byte(strings.Repeat("other ", 20)+way[0].Path), 0o644); err != nil {
					t.Fatal(err)
				}
			}
		}
		if s := more(409, way[0], way[1], false); !strings.Contains(s, `"folder":true`) || !strings.Contains(s, "already there") {
			t.Fatal(s)
		}
		j := b.copied(id(more(200, way[0], way[1], true)), "done")
		if j.Files != 61 || j.FilesDone != 7 || j.Skipped != 54 || !strings.Contains(j.Problems[0].Error, "already there") {
			t.Fatalf("%+v", j)
		}
		if readFile(t, filepath.Join(to, "Trip/b.txt")) != "b" || readFile(t, filepath.Join(to, "Trip/a/7.txt")) != "xxxxxxx" || readFile(t, filepath.Join(to, "Trip/a/9.txt")) != strings.Repeat("other ", 20)+way[0].Path {
			t.Fatal("wrong in", to)
		}
	}
	// a file is never taken for a folder
	x.write("Docs/one", "1")
	h.write("Music/one/two.txt", "2")
	if s := more(409, copyPlace{pc, "Docs/one"}, copyPlace{"", "Music/one"}, true); strings.Contains(s, "folder\":") {
		t.Fatal(s)
	}
}

// A file the disk over there can't read is named, and the rest arrives.
func TestHostedCopyUnreadableFile(t *testing.T) {
	h := newHostEnv(t, "Music")
	h.user("ben", true)
	b := h.browser("203.0.113.9").login(netURL, "ben")
	x := h.pc("Tower", false)
	docs := filepath.Join(x.dir, "Docs")
	x.write("Docs/Trip/a.txt", "a")
	x.write("Docs/Trip/bad.txt", strings.Repeat("b", 1000))
	bigFile(t, filepath.Join(docs, "Trip/bad.bin"), copyPiece+1000)
	x.write("Docs/Trip/sub/c.txt", "c")
	big := bigFile(t, filepath.Join(docs, "Trip/sub/good.bin"), copyPiece+2000)
	x.write("Docs/Trip/z.txt", "z")
	var mended atomic.Bool
	inner := x.n.a.devMux
	x.n.a.devMux = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/raw") && strings.Contains(r.URL.Query().Get("path"), "/bad.") && !mended.Load() {
			var from int
			_, _ = fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-", &from)
			w = &halfRead{w, max(600-from, 0)}
		}
		inner.ServeHTTP(w, r)
	})
	pc := b.addByCode(netURL, x)
	b.reaches(pc)
	j := b.copied(b.copyTo(200, pc, "Docs/Trip", "", "Music/Trip"), "done")
	if j.Files != 6 || j.FilesDone != 4 || j.Skipped != 2 || len(j.Problems) != 2 {
		t.Fatalf("%+v", j)
	}
	for _, p := range j.Problems {
		if !strings.HasPrefix(p.Path, "bad.") || !strings.Contains(p.Error, "can't read") {
			t.Fatalf("%+v", p)
		}
	}
	got := filepath.Join(h.cfg.DataDir, "Music/Trip")
	sameFile(t, filepath.Join(got, "sub/good.bin"), big)
	sameFile(t, filepath.Join(got, "z.txt"), []byte("z"))
	for _, n := range []string{"bad.txt", "bad.bin"} {
		if _, err := os.Stat(filepath.Join(got, n)); err == nil {
			t.Fatal(n, "is there as if it had arrived")
		}
	}
	nothingLeft(t, got)
	mended.Store(true)
	var o struct{ ID string }
	b.want(200, "POST", netURL+"/api/app/copy", map[string]any{"from": copyPlace{pc, "Docs/Trip"}, "to": copyPlace{"", "Music/Trip"}, "more": true}).into(t, &o)
	b.copied(o.ID, "done")
	sameFile(t, filepath.Join(got, "bad.txt"), []byte(strings.Repeat("b", 1000)))
}

// halfRead is a file whose disk fails at one spot, once the answer has begun.
type halfRead struct {
	http.ResponseWriter
	left int
}

func (w *halfRead) Write(p []byte) (int, error) {
	n := min(len(p), w.left)
	w.left -= n
	if n < len(p) {
		_, _ = w.ResponseWriter.Write(p[:n])
		return n, errors.New("input/output error")
	}
	return w.ResponseWriter.Write(p)
}

func TestHostedCopyNeedsRoom(t *testing.T) {
	h := newHostEnv(t, "Music")
	h.user("ben", true)
	b := h.browser("203.0.113.9").login(netURL, "ben")
	x := h.pc("Tower", false)
	pc := b.addByCode(netURL, x)
	b.reaches(pc)
	for i := range 3 {
		x.write(fmt.Sprintf("Docs/Trip/%d.bin", i), strings.Repeat("x", 1<<20))
	}
	old := freeSpace
	defer func() { freeSpace = old }()
	freeSpace = func(string) (uint64, uint64, error) { return 1<<30 + 2<<20, 10 << 30, nil }
	if j := b.copied(b.copyTo(200, pc, "Docs/Trip", "", "Music/Trip"), "failed"); !strings.Contains(j.Error, "space") {
		t.Fatalf("%+v", j)
	}
	if _, err := os.Stat(filepath.Join(h.cfg.DataDir, "Music", "Trip")); err == nil {
		t.Fatal("it began")
	}
}

// A computer's own app may send any file on it. The people of a server may not.
func TestHostedCopyStaysInTheFolders(t *testing.T) {
	h := newHostEnv(t, "Music")
	h.user("ben", true)
	b := h.browser("203.0.113.9").login(netURL, "ben")
	d := h.pc("Tower", false)
	pc := b.addByCode(netURL, d)
	b.reaches(pc)
	secret := filepath.Join(h.cfg.StateDir, "burrow.db")
	b.copyTo(404, fromApp, secret, pc, "Docs/x.db")
	b.copyTo(404, fromApp, secret, "", "Music/x.db")
	b.copyTo(404, "", "Music/in Music.txt", fromApp, filepath.Join(h.cfg.StateDir, "x"))
}
