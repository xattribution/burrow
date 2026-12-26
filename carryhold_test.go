package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// watchRaw counts what the device is asked for with GET, by how much it is asked to send.
func (e *farEnv) watchRaw(d *device) *atomic.Int64 {
	most, was := &atomic.Int64{}, d.n.a.devMux
	d.n.a.devMux = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/link/raw" && r.Method == "GET" {
			c := &counting{ResponseWriter: w}
			was.ServeHTTP(c, r)
			for n := c.n.Load(); n > most.Load(); {
				most.Store(n)
			}
			return
		}
		was.ServeHTTP(w, r)
	})
	e.t.Cleanup(func() { d.n.a.devMux = was })
	return most
}

type counting struct {
	http.ResponseWriter
	n atomic.Int64
}

func (c *counting) Unwrap() http.ResponseWriter { return c.ResponseWriter }
func (c *counting) Write(b []byte) (int, error) {
	c.n.Add(int64(len(b)))
	return c.ResponseWriter.Write(b)
}

// No header a visitor sends gets a file in one go, or a part that isn't there.
func TestLinkPiecesWhateverIsAsked(t *testing.T) {
	e := newFarEnv(t)
	film := bigFile(t, filepath.Join(e.pc.dir, "Docs", "film.mp4"), 3<<20)
	at := shareURL + "/s/" + e.b.link(200, map[string]any{"device": e.id, "path": "Docs/film.mp4"}).ID + "/raw"
	most := e.watchRaw(e.pc)
	fi, _ := os.Stat(filepath.Join(e.pc.dir, "Docs", "film.mp4"))
	for _, hdr := range [][]string{
		{"Range", "bytes=0-9223372036854775807"},
		{"Range", "bytes=5-9223372036854775806"},
		{"Range", "bytes=9223372036854775800-"},
		{"Range", "0-5"},
		{"Range", "bytes=-3000000"},
		{"Range", "bytes=-9223372036854775807"},
		{"If-Range", "Sat, 01 Jan 2000 00:00:00 GMT"},
		{"Range", "bytes=9-", "If-Range", "Sat, 01 Jan 2000 00:00:00 GMT"},
		{"Range", "bytes=9-", "If-Range", fi.ModTime().UTC().Format(http.TimeFormat)},
	} {
		most.Store(0)
		g := e.v.send("GET", at, nil, hdr...)
		w, r := httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil)
		for i := 0; i < len(hdr); i += 2 {
			r.Header.Set(hdr[i], hdr[i+1])
		}
		http.ServeContent(w, r, "film.mp4", fi.ModTime(), strings.NewReader(string(film)))
		if g.code != w.Code || g.code < 300 && g.body != w.Body.String() || g.h.Get("Content-Range") != w.Header().Get("Content-Range") {
			t.Errorf("%q: %d %q %d bytes, not %d %q %d", hdr, g.code, g.h.Get("Content-Range"), len(g.body), w.Code, w.Header().Get("Content-Range"), w.Body.Len())
		}
		if n := most.Load(); n > 2*firstPiece {
			t.Errorf("%q: the device sent %d bytes at once", hdr, n)
		}
	}
}

// Visitors who open a page and don't read it don't keep others from theirs.
func TestLinkPagesNobodyReads(t *testing.T) {
	e := newFarEnv(t)
	for i := range 3000 {
		e.pc.write(fmt.Sprintf("Docs/many/%s %d.txt", strings.Repeat("long name ", 18), i), "")
	}
	e.pc.write("Docs/one.txt", "one")
	at := shareURL + "/s/" + e.b.link(200, map[string]any{"device": e.id, "path": "Docs"}).ID
	was := visitAsk
	visitAsk = 3 * time.Second
	t.Cleanup(func() { visitAsk = was })
	tr := e.now.Load().Clone()
	dial := tr.DialContext
	tr.DialContext = func(ctx context.Context, n, a string) (net.Conn, error) {
		c, err := dial(ctx, n, a)
		if err == nil {
			_ = c.(*net.TCPConn).SetReadBuffer(4 << 10)
		}
		return c, err
	}
	tr.DisableKeepAlives, tr.ReadBufferSize = true, 4<<10
	ctx, leave := context.WithCancel(context.Background())
	defer leave()
	for range visitPages {
		r, _ := http.NewRequestWithContext(ctx, "GET", at+"?p=many", nil)
		r.Header.Set("X-Forwarded-For", "203.0.113.50")
		res, err := tr.RoundTrip(r)
		if err != nil || res.StatusCode != 200 {
			t.Fatal(err, res)
		}
		defer res.Body.Close()
	}
	if g := e.v.send("GET", at+"?p=one.txt", nil); g.code != 200 {
		t.Error("someone else's page:", g.code)
	}
}

// A link that is turned off, or whose device is removed, stops what is on its way too.
func TestLinkTurnedOffInTheMiddle(t *testing.T) {
	was := visitCheck
	visitCheck = 50 * time.Millisecond
	t.Cleanup(func() { visitCheck = was })
	e := newFarEnv(t)
	e.pc.write("Docs/Trip/a.txt", "a")
	bigFile(t, filepath.Join(e.pc.dir, "Docs", "Trip", "film.mp4"), 64<<20)
	for _, what := range []string{"/dl?p=film.mp4", "/zip"} {
		s := e.b.link(200, map[string]any{"device": e.id, "path": "Docs/Trip", "max_downloads": 1})
		res, err := e.v.c.Get(shareURL + "/s/" + s.ID + what)
		if err != nil || res.StatusCode != 200 {
			t.Fatal(err, res)
		}
		buf := make([]byte, 64<<10)
		read := func(n int) (got int, err error) {
			for got < n && err == nil {
				var m int
				m, err = res.Body.Read(buf)
				got += m
			}
			return
		}
		if _, err := read(1 << 20); err != nil {
			t.Fatal(what, err)
		}
		time.Sleep(100 * time.Millisecond)
		if _, err := read(1 << 20); err != nil {
			t.Errorf("%s: the limit is reached with this one, and it stopped: %v", what, err)
		}
		e.b.want(200, "PATCH", netURL+"/api/shares/"+s.ID, map[string]any{"revoked": true})
		time.Sleep(100 * time.Millisecond)
		if n, err := read(64 << 20); err == nil || err == io.EOF || n > 48<<20 {
			t.Errorf("%s: went on for %d bytes after the link was turned off: %v", what, n, err)
		}
		res.Body.Close()
	}
}

// What isn't shared any more isn't given out of the copy either, whatever is opened first.
func TestLinksCopyAsksFirst(t *testing.T) {
	was := lookEvery
	lookEvery = 300 * time.Millisecond
	t.Cleanup(func() { lookEvery = was })
	e := newFarEnv(t)
	s := e.b.link(200, map[string]any{"device": e.id, "path": "Docs", "keep": true})
	e.whole(e.b, s.ID)
	at := shareURL + "/s/" + s.ID
	if g := e.v.want(200, "GET", at+"/dl?p=plan.txt", nil); g.body != "the plan of Tower" {
		t.Error(g.body)
	}
	// one file of it is gone, and the next to ask for it doesn't get it either
	e.pc.write("Docs/other.txt", "other")
	_ = os.Remove(filepath.Join(e.pc.dir, "Docs", "plan.txt"))
	time.Sleep(400 * time.Millisecond)
	for range 2 {
		if g := e.v.send("GET", at+"/dl?p=plan.txt", nil); g.code == 200 {
			t.Error("a file that is gone opens:", g.body)
		}
	}
	e.pc.write("Docs/plan.txt", "the plan of Tower")
	if err := soon(func() error {
		if g := e.v.send("GET", at+"/dl?p=plan.txt", nil); g.code != 200 {
			return fmt.Errorf("%d", g.code)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(400 * time.Millisecond)
	e.v.want(200, "GET", at, nil) // it is brought up to date
	e.whole(e.b, s.ID)

	e.pc.do("DELETE", "/api/app/folders/Docs", nil, 200, nil)
	time.Sleep(400 * time.Millisecond)
	for range 2 {
		if g := e.v.send("GET", at+"/dl?p=plan.txt", nil); g.code != 404 {
			t.Error("the copy opens:", g.code, g.body)
		}
	}
}

// Ending one copy touches nothing of a link whose name only looks like it.
func TestLinksCopyIsItsOwn(t *testing.T) {
	e := newFarEnv(t)
	nas := "/api/peer/" + e.nas()
	push := func(slug string, code int) string {
		e.pc.do("POST", nas+"/api/shares", map[string]any{"device": e.id, "path": "Pictures/Lake", "push": true, "dir": true, "slug": slug}, code, nil)
		return quickPrefix + slug + "/Lake"
	}
	begin := func(dir string) string {
		var st struct{ ID string }
		e.pc.do("POST", nas+"/api/uploads", map[string]any{"dir": dir, "name": "b.jpg", "size": 7}, 200, &st)
		return st.ID
	}
	push("trip_1", 200)
	up := begin(push("tripX1", 200))
	e.b.want(200, "DELETE", netURL+"/api/shares/trip_1", nil)
	if code, b, _ := e.pc.req("PUT", nas+"/api/uploads/"+up+"?offset=0", []byte("another")); code != 200 {
		t.Error("the other link's file is gone:", code, string(b))
	}
	// on a disk that doesn't tell them apart, these would have one folder
	push("TRIPx1", 400)
	e.b.link(200, map[string]any{"path": "Music", "slug": "TRIPx1"}) // it has none

	// what an earlier link of that name left behind isn't in the new one
	left := filepath.Join(e.a.keptRoot(), "again1", "Lake")
	if err := os.MkdirAll(left, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(left, "old.jpg"), []byte("someone's"), 0o644)
	push("again1", 200)
	if g := e.v.send("GET", shareURL+"/s/again1/raw?p=old.jpg", nil); g.code == 200 {
		t.Error("the new link shows", g.body)
	}
}

// Half a copy shows what is there, but isn't handed out as all of it.
func TestLinkHalfACopyIsNoZip(t *testing.T) {
	e := newFarEnv(t)
	e.pc.write("Docs/a.txt", "a")
	bigFile(t, filepath.Join(e.pc.dir, "Docs", "film.mp4"), 200<<20)
	s := e.b.link(200, map[string]any{"device": e.id, "path": "Docs", "keep": true})
	if err := soon(func() error {
		_, err := os.Stat(filepath.Join(e.a.keptRoot(), s.ID, "Docs", "a.txt"))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	e.off(e.pc, e.b, e.id, false)
	if s, _ := e.a.getShare(s.ID); s.whole {
		t.Skip("it was too fast")
	}
	at := shareURL + "/s/" + s.ID
	e.v.want(200, "GET", at+"/raw?p=a.txt", nil)
	e.v.want(503, "GET", at+"/zip", nil)
}

// A file asked for as a folder isn't something to wait for.
func TestLinkWrongKind(t *testing.T) {
	e := newFarEnv(t)
	e.pc.write("Docs/day/a.txt", "a")
	at := shareURL + "/s/" + e.b.link(200, map[string]any{"device": e.id, "path": "Docs"}).ID
	e.v.want(400, "GET", at+"/raw?p=day", nil)
	e.v.want(400, "GET", at+"/zip?p=plan.txt", nil)
	e.v.want(400, "GET", at+"/dl", nil)
	e.v.want(200, "GET", at, nil)
}

// Two reasons to begin a copy at the same moment make one.
func TestLinkCopiesOnce(t *testing.T) {
	e := newFarEnv(t)
	bigFile(t, filepath.Join(e.pc.dir, "Docs", "film.mp4"), 20<<20)
	s := e.b.link(200, map[string]any{"device": e.id, "path": "Docs"})
	_, _ = e.a.st.exec(`UPDATE shares SET keep=1 WHERE id=?`, s.ID)
	s, _ = e.a.getShare(s.ID)
	done := make(chan error)
	for range 6 {
		go func() { done <- e.a.keep(s) }()
	}
	for range 6 {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	n := 0
	for _, j := range e.a.acctOf(1).copies.snapshot(&User{ID: 1}, "") {
		if j.ToDevice == forLink {
			n++
		}
	}
	if n != 1 {
		t.Error(n, "copies")
	}
	e.whole(e.b, s.ID)
}
