package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// A folder that can't be read isn't an empty one: a phone would delete its own copies.
func TestSyncListNamesWhatItCouldntRead(t *testing.T) {
	e := setup(t)
	dir := filepath.Join(e.data, "PROJECTS/lamp/locked")
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a"), 0o644)
	if err := os.Chmod(dir, 0); err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	if _, err := os.ReadDir(dir); err == nil {
		t.Skip("this user can read everything")
	}
	var l struct {
		Entries []syncEntry
		Unread  []string
	}
	_ = json.Unmarshal(e.do("GET", "/api/sync/list?path=PROJECTS", nil, 200), &l)
	if !slices.Equal(l.Unread, []string{"lamp/locked"}) || !slices.ContainsFunc(l.Entries, func(s syncEntry) bool { return s.Path == "lamp/locked" }) {
		t.Fatalf("%+v", l)
	}
	_ = os.Chmod(dir, 0o755)
	l.Unread = nil
	if b := e.do("GET", "/api/sync/list?path=PROJECTS", nil, 200); json.Unmarshal(b, &l) != nil || len(l.Unread) != 0 {
		t.Fatalf("%s", b)
	}
}

// The part of a finished copy has its original's age for a moment, before it has its name.
func TestFinishedCopyIsNoLeftover(t *testing.T) {
	e := setup(t)
	name := partName("cp-done")
	p := filepath.Join(e.data, "PROJECTS/lamp", name)
	_ = os.WriteFile(p, []byte("whole"), 0o644)
	old := time.Now().AddDate(-10, 0, 0)
	_ = os.Chtimes(p, old, old)
	naming.Store(name, true)
	e.app.idx.fullScan()
	if _, err := os.Stat(p); err != nil {
		t.Fatal("a copy that was just finished is gone")
	}
	naming.Delete(name)
	e.app.idx.fullScan()
	if _, err := os.Stat(p); err == nil {
		t.Fatal("left behind")
	}
}

// Opening a link to anyone and giving it a password is one change: without the password
// it mustn't be open.
func TestLinkOpensToAnyoneOnlyWithItsPassword(t *testing.T) {
	e, ben := newPeopleEnv(t)
	s := ben.share(map[string]any{"path": "Music/Wedding", "people": []string{"ann@example.test"}})
	closed := func() {
		t.Helper()
		got, _ := e.a.getShare(s.ID)
		if !got.Limited || !slices.Equal(e.a.people(s.ID), []string{"ann@example.test"}) {
			t.Fatalf("anyone can open it: %+v", got)
		}
	}
	at := netURL + "/api/shares/" + s.ID
	ben.want(400, "PATCH", at, map[string]any{"anyone": true, "password": strings.Repeat("x", 80)})
	closed()
	_, _ = e.a.st.exec(`CREATE TRIGGER no BEFORE UPDATE OF label ON shares BEGIN SELECT RAISE(ABORT,'disk I/O error'); END`)
	ben.want(500, "PATCH", at, map[string]any{"anyone": true, "password": "secret", "label": "x"})
	closed()
	_, _ = e.a.st.exec(`DROP TRIGGER no`)
	ben.want(200, "PATCH", at, map[string]any{"anyone": true, "password": "secret"})
	if got, _ := e.a.getShare(s.ID); got.Limited || !got.HasPW {
		t.Fatalf("%+v", got)
	}
}

// Two links asked for under one name at once: the one that loses leaves the other's list alone.
func TestLinkThatLosesItsNameKeepsOffTheList(t *testing.T) {
	e, ben := newPeopleEnv(t)
	_, _ = e.a.st.exec(`CREATE TRIGGER no BEFORE INSERT ON shares BEGIN SELECT RAISE(ABORT,'UNIQUE constraint failed'); END`)
	if _, err := e.a.st.exec(`INSERT INTO share_people(share_id,email,added) VALUES('our-music','ann@example.test',1)`); err != nil {
		t.Fatal(err)
	}
	g := ben.send("POST", netURL+"/api/shares", map[string]any{"path": "Music", "slug": "our-music", "people": []string{"eve@example.test"}})
	if g.code == http.StatusOK {
		t.Fatal(g.body)
	}
	if p := e.a.people("our-music"); !slices.Equal(p, []string{"ann@example.test"}) {
		t.Fatalf("the other link opens for %v now", p)
	}
}
