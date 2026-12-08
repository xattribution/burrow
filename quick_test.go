package main

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

// The phone's share menu: a link that holds files sent for it, works for anyone
// with it, always ends, and takes its files with it.
func TestQuickLink(t *testing.T) {
	e := setup(t)
	var s Share
	_ = json.Unmarshal(e.do("POST", "/api/shares", map[string]any{"quick": true, "label": "Screenshot", "expires_hours": 10000}, 200), &s)
	if !s.Quick || s.Mode != "collection" || s.State != "active" {
		t.Fatalf("made: %+v", s)
	}
	if left := s.Expires - now(); left > quickMaxHours*3600 || left < quickMaxHours*3600-60 {
		t.Fatalf("a quick link must end within a week, ends in %ds", left)
	}

	// sent through the same resumable uploads the app uses; twice gives two files
	out := e.upload(quickPrefix+s.ID, "shot.png", []byte("png-bytes"), 4, nil, 200)
	if out["path"] != quickPrefix+s.ID+"/shot.png" {
		t.Fatalf("finish: %v", out)
	}
	if out := e.upload(quickPrefix+s.ID, "shot.png", []byte("second"), 100, map[string]any{"conflict": "overwrite"}, 200); out["name"] != "shot (2).png" {
		t.Fatalf("second copy: %v", out)
	}
	dir := filepath.Join(e.app.quickRoot(), s.ID)
	if _, err := os.Stat(filepath.Join(dir, "shot.png")); err != nil {
		t.Fatal("the file isn't kept with the link")
	}
	if _, err := os.Stat(e.drop); err == nil {
		t.Fatal("a quick link wrote into the drop folder")
	}

	// anyone with the link downloads it, as often as they like
	for range 3 {
		r, err := http.Get(e.srv.URL + "/s/" + s.ID + "/dl?p=shot.png")
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(r.Body)
		r.Body.Close()
		if r.StatusCode != 200 || string(b) != "png-bytes" {
			t.Fatalf("download: %d %q", r.StatusCode, b)
		}
	}

	// only quick links take uploads this way, and only while they work
	var other Share
	_ = json.Unmarshal(e.do("POST", "/api/shares", map[string]any{"mode": "collection", "label": "Trip"}, 200), &other)
	e.do("POST", "/api/uploads", map[string]any{"dir": quickPrefix + other.ID, "name": "x.txt", "size": 1}, 404)
	e.do("POST", "/api/uploads", map[string]any{"dir": quickPrefix + "../../state", "name": "x.txt", "size": 1}, 404)
	e.do("POST", "/api/uploads", map[string]any{"dir": quickPrefix + s.ID, "name": "../x.txt", "size": 1}, 400)
	e.do("PATCH", "/api/shares/"+s.ID, map[string]any{"expires_hours": -1}, 200)
	s, _ = e.app.getShare(s.ID)
	if s.Expires == 0 {
		t.Fatal("a quick link was made to never end")
	}
	_, _ = e.app.st.exec(`UPDATE shares SET expires=? WHERE id=?`, now()-1, s.ID)
	e.do("POST", "/api/uploads", map[string]any{"dir": quickPrefix + s.ID, "name": "late.txt", "size": 1}, 400)

	// once ended, the hourly sweep removes the link and its files; others stay
	e.app.removeEndedQuick()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("the files outlived the link")
	}
	if _, err := e.app.getShare(s.ID); err == nil {
		t.Fatal("the link outlived its end")
	}
	if _, err := e.app.getShare(other.ID); err != nil {
		t.Fatal("the sweep removed an ordinary shared folder")
	}

	// deleting one by hand takes its files too
	var q2 Share
	_ = json.Unmarshal(e.do("POST", "/api/shares", map[string]any{"quick": true}, 200), &q2)
	e.upload(quickPrefix+q2.ID, "note.txt", []byte("hi"), 10, nil, 200)
	e.do("DELETE", "/api/shares/"+q2.ID, nil, 200)
	if _, err := os.Stat(filepath.Join(e.app.quickRoot(), q2.ID)); !os.IsNotExist(err) {
		t.Fatal("deleting the link left its files")
	}
}
