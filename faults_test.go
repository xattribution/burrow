package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
)

// Faults an audit found, each pinned by what a person or an attacker would have met.

func (e *tenv) share(body map[string]any) (s Share) {
	e.t.Helper()
	_ = json.Unmarshal(e.do("POST", "/api/shares", body, 200), &s)
	return s
}

func visitorOf() *http.Client { jar, _ := cookiejar.New(nil); return &http.Client{Jar: jar} }

func TestCraftedPhotoHeader(t *testing.T) {
	for size := 0; size < 40; size++ {
		for _, order := range []string{"II", "MM"} {
			b := []byte{0xFF, 0xD8, 0xFF, 0xE1, 0, 0}
			binary.BigEndian.PutUint16(b[4:], uint16(size))
			b = append(append(b, "Exif\x00\x00"+order...), bytes.Repeat([]byte{0xFF}, 60)...)
			exifOrientation(b)
		}
	}
}

// A lost phone is removed: what it could have made for itself ends with it.
func TestRemovedPhoneTakesItsKeysAlong(t *testing.T) {
	for name, remove := range map[string]func(e *tenv, d *devClient, id string){
		"in the web UI":   func(e *tenv, _ *devClient, id string) { e.do("DELETE", "/api/devices/"+id, nil, 200) },
		"on the phone":    func(_ *tenv, d *devClient, _ string) { d.do("DELETE", "/api/device/me", nil, nil) },
		"all of a user's": func(e *tenv, _ *devClient, _ string) { e.app.revokeDevices(1) },
	} {
		t.Run(name, func(t *testing.T) {
			e := setup(t)
			d, other := pairedDevice(t, e, "Phone"), pairedDevice(t, e, "Tablet")
			mint := func(d *devClient) string {
				var out struct{ Token string }
				if r := d.do("POST", "/api/device/link-token", nil, nil); r.status != 200 || json.Unmarshal(r.body, &out) != nil {
					t.Fatalf("link token: %+v", r)
				}
				return out.Token
			}
			tok, others := mint(d), mint(other)
			var own struct{ Token string }
			_ = json.Unmarshal(e.do("POST", "/api/tokens", map[string]any{"name": "mine"}, 200), &own)
			remove(e, d, d.info["device_id"].(string))
			if c, _ := e.bearer(tok, "GET", "/api/ls?path=DOCS", nil); c != 401 {
				t.Fatalf("the removed phone's token: %d", c)
			}
			if c, _ := e.bearer(others, "GET", "/api/ls?path=DOCS", nil); c != 200 && name != "all of a user's" {
				t.Fatalf("another phone's token: %d", c)
			}
			if c, _ := e.bearer(own.Token, "GET", "/api/ls?path=DOCS", nil); c != 200 {
				t.Fatalf("a token made in Settings: %d", c)
			}
		})
	}
}

func TestUnreadableItemsStayOutOfScope(t *testing.T) {
	e := setup(t)
	s := e.share(map[string]any{"mode": "collection", "label": "Mix", "items": []string{"DOCS/notes.txt"}})
	u, _ := e.app.loadUser(1)
	lim := *u
	lim.lim = &tokenLimit{folders: []string{"DOCS"}}
	if !e.app.shareInScope(&lim, s) {
		t.Fatal("a folder inside the scope")
	}
	_, _ = e.app.st.exec(`ALTER TABLE share_items RENAME TO gone`)
	if e.app.shareInScope(&lim, s) {
		t.Fatal("what can't be read counted as inside the token's folders")
	}
}

// A disk that isn't there right now keeps its place in the library.
func TestSavingFoldersKeepsAMissingDisk(t *testing.T) {
	e := setup(t)
	away := filepath.Join(filepath.Dir(e.data), "away")
	if err := os.Rename(filepath.Join(e.data, "PROJECTS"), away); err != nil {
		t.Fatal(err)
	}
	var st struct{ Roots []rootInfo }
	_ = json.Unmarshal(e.do("GET", "/api/settings", nil, 200), &st)
	on := []string{}
	for _, r := range st.Roots {
		if r.Enabled {
			on = append(on, r.Name)
		}
	}
	if len(on) != 2 {
		t.Fatalf("folders in Settings: %+v", st.Roots)
	}
	e.do("PUT", "/api/settings", map[string]any{"roots": on}, 200)
	if err := os.Rename(away, filepath.Join(e.data, "PROJECTS")); err != nil {
		t.Fatal(err)
	}
	e.do("GET", "/api/raw?path=PROJECTS/lamp/shade.stl", nil, 200)
	e.do("PUT", "/api/settings", map[string]any{"roots": []string{"DOCS"}}, 200) // turned off by hand
	e.do("GET", "/api/raw?path=PROJECTS/lamp/shade.stl", nil, 404)
}

func TestReusedLinkNameStartsWithoutHistory(t *testing.T) {
	e := setup(t)
	e.mkUser("bob", false, bobGrants...)
	bob := e.as("bob", "longenough-bob")
	s := e.share(map[string]any{"path": "PROJECTS/lamp/shade.stl", "slug": "summer-trip"})
	publicGet(t, http.DefaultClient, e.srv.URL+"/s/"+s.ID+"/dl")
	_, _ = e.app.st.exec(`UPDATE share_events SET ts=ts-60`)
	e.do("DELETE", "/api/shares/"+s.ID, nil, 200)
	bob.share(map[string]any{"path": "DOCS/notes.txt", "slug": "summer-trip"})
	for _, u := range []string{"/api/shares/summer-trip/events", "/api/events"} {
		if b := bob.do("GET", u, nil, 200); strings.Contains(string(b), "summer-trip") || strings.Contains(string(b), "download") {
			t.Fatalf("%s shows the visitors of someone else's link: %s", u, b)
		}
	}
	publicGet(t, http.DefaultClient, e.srv.URL+"/s/summer-trip/dl")
	for _, u := range []string{"/api/shares/summer-trip/events", "/api/events"} {
		if b := bob.do("GET", u, nil, 200); !strings.Contains(string(b), "download") {
			t.Fatalf("%s: %s", u, b)
		}
	}
	if b := e.do("GET", "/api/events", nil, 200); strings.Count(string(b), `"download"`) != 2 {
		t.Fatalf("an admin sees both: %s", b)
	}
}

func TestSyncPollOnAQuietLibrary(t *testing.T) {
	e := setup(t)
	poll := func(since any) (out struct {
		Changed bool
		Cursor  int64
	}) {
		t.Helper()
		_ = json.Unmarshal(e.do("GET", "/api/sync/changed?path=DOCS&since="+jsonOf(since), nil, 200), &out)
		return out
	}
	first := poll(0)
	if next := poll(first.Cursor); next.Changed {
		t.Fatalf("nothing changed, yet a phone is told to go through its folder: %+v then %+v", first, next)
	}
	e.upload("DOCS", "new.txt", []byte("new"), 10, nil, 200)
	now := poll(first.Cursor)
	if !now.Changed || poll(now.Cursor).Changed {
		t.Fatalf("after an upload: %+v", now)
	}
	// half a year without a change must not start the numbers over
	_, _ = e.app.st.exec(`UPDATE changes SET ts=1`)
	e.app.idx.fullScan()
	if later := poll(now.Cursor); later.Changed || later.Cursor != now.Cursor {
		t.Fatalf("after pruning: %+v, had %+v", later, now)
	}
	// a database put back from a backup knows less than the phone
	if !poll(now.Cursor + 100).Changed {
		t.Fatal("a position from the future counts as up to date")
	}
}

func jsonOf(v any) string { b, _ := json.Marshal(v); return string(b) }

func TestLostWatchEventsStartAScan(t *testing.T) {
	e := setup(t)
	ix := e.app.idx
	ix.w = &fsnotify.Watcher{Events: make(chan fsnotify.Event), Errors: make(chan error)}
	for len(ix.kick) > 0 {
		<-ix.kick
	}
	go ix.watchLoop(t.Context())
	ix.w.Errors <- fsnotify.ErrEventOverflow
	select {
	case <-ix.kick:
	case <-time.After(5 * time.Second):
		t.Fatal("events were lost and nothing looks for what they said")
	}
}

func TestWatcherStartsWhileFoldersAreRead(t *testing.T) { // for -race
	e := setup(t)
	e.app.cfg.Watch, e.app.idx.cfg.Watch = true, true
	go e.app.idx.run(t.Context())
	for range 20 {
		e.app.idx.addWatch(filepath.Join(e.data, "DOCS"))
		time.Sleep(time.Millisecond)
	}
}

// A shared folder that couldn't be made whole isn't left there half, open and with the name.
func TestFailedLinkLeavesNothing(t *testing.T) {
	e := setup(t)
	_, _ = e.app.st.exec(`CREATE TRIGGER no BEFORE INSERT ON share_items WHEN new.path LIKE '%stl' BEGIN SELECT RAISE(ABORT,'disk I/O error'); END`)
	in := map[string]any{"mode": "collection", "label": "Mix", "slug": "our-things", "items": []string{"DOCS/notes.txt", "PROJECTS/lamp/shade.stl"}}
	e.do("POST", "/api/shares", in, 400)
	if c, _ := publicGet(t, http.DefaultClient, e.srv.URL+"/s/our-things"); c != 404 {
		t.Fatalf("half a shared folder is open: %d", c)
	}
	_, _ = e.app.st.exec(`DROP TRIGGER no`)
	e.share(in)
}

func TestLinkChangeThatFailsSaysSo(t *testing.T) {
	e := setup(t)
	s := e.share(map[string]any{"path": "DOCS/notes.txt", "label": "Before"})
	_, _ = e.app.st.exec(`CREATE TRIGGER no BEFORE UPDATE OF revoked ON shares BEGIN SELECT RAISE(ABORT,'disk I/O error'); END`)
	if b := e.do("PATCH", "/api/shares/"+s.ID, map[string]any{"label": "After", "revoked": true}, 0); !strings.Contains(string(b), "error") {
		t.Fatalf("the link is still open, and the answer was %s", b)
	}
	if b := string(e.do("PATCH", "/api/shares/"+s.ID, map[string]any{"password": strings.Repeat("x", 80)}, 400)); !strings.Contains(b, "72 characters") {
		t.Fatal(b)
	}
	if got, _ := e.app.getShare(s.ID); got.Label != "Before" {
		t.Fatal("half of the change was kept")
	}
}

func TestLinkEdits(t *testing.T) {
	e := setup(t)
	s := e.share(map[string]any{"path": "DOCS/notes.txt", "max_downloads": 1})
	dl := func() int { return rangeGet(t, visitorOf(), e.srv.URL+"/s/"+s.ID+"/dl", "") }
	if a, b := dl(), dl(); a != 200 || b != 410 {
		t.Fatal(a, b)
	}
	patch := func(in map[string]any) Share {
		e.do("PATCH", "/api/shares/"+s.ID, in, 200)
		got, _ := e.app.getShare(s.ID)
		return got
	}
	patch(map[string]any{"reset_count": true, "max_downloads": 5})
	if c := dl(); c != 200 {
		t.Fatal(c)
	}
	if got, _ := e.app.getShare(s.ID); got.DL != 1 || got.MaxDL != 5 {
		t.Fatalf("%+v", got)
	}
	was := patch(map[string]any{"expires_hours": 24}).Expires
	if got := patch(map[string]any{"expires_hours": 0}); got.Expires != was || dl() != 200 {
		t.Fatalf("0 hours ended the link: %d, was %d", got.Expires, was)
	}
	if got := patch(map[string]any{"expires_hours": -1}); got.Expires != 0 || dl() != 200 {
		t.Fatalf("never: %+v", got)
	}
}

func TestDownloadLimitPerFileOfAFolder(t *testing.T) {
	e := setup(t)
	s := e.share(map[string]any{"path": "PROJECTS/lamp", "max_downloads": 2})
	c := visitorOf()
	for i, p := range []string{"shade.stl", "sub/inner.txt", "shade.stl", "sub/inner.txt", "shade.stl"} {
		if code := rangeGet(t, c, e.srv.URL+"/s/"+s.ID+"/raw?p="+p, ""); code != 200 {
			t.Fatalf("%d %s: %d", i, p, code)
		}
	}
	if got, _ := e.app.getShare(s.ID); got.DL != 2 {
		t.Fatalf("two files counted %d times", got.DL)
	}
	if code := rangeGet(t, visitorOf(), e.srv.URL+"/s/"+s.ID+"/raw?p=shade.stl", ""); code != 410 {
		t.Fatalf("someone else after the limit: %d", code)
	}
}

// Many files of one link must not grow the cookie header past what a proxy takes (8 KB).
func TestResumeCookiesStayFew(t *testing.T) {
	e := setup(t)
	for i := range 90 {
		_ = os.WriteFile(filepath.Join(e.data, "PROJECTS/lamp", "f"+itoa(int64(i))), []byte("x"), 0o644)
	}
	s := e.share(map[string]any{"path": "PROJECTS/lamp", "max_downloads": 1000})
	c := visitorOf()
	at := e.srv.URL + "/s/" + s.ID + "/raw"
	for i := range 90 {
		if code := rangeGet(t, c, at+"?p=f"+itoa(int64(i)), ""); code != 200 {
			t.Fatal(i, code)
		}
	}
	u, _ := url.Parse(at)
	n := 0
	for _, k := range c.Jar.Cookies(u) {
		n += len(k.Name) + len(k.Value) + 3
	}
	if n > 6000 {
		t.Fatalf("%d bytes of cookies", n)
	}
	rangeGet(t, c, at+"?p=f89", "")
	if got, _ := e.app.getShare(s.ID); got.DL != 90 {
		t.Fatalf("counted %d", got.DL)
	}
}

func TestLinkPasswordAndWhereItLeads(t *testing.T) {
	e := setup(t)
	s := e.share(map[string]any{"path": "PROJECTS/lamp", "password": "open sesame"})
	at := e.srv.URL + "/s/" + s.ID
	c := visitorOf()
	// in an address it would end up in a proxy's log
	r, err := c.Post(at+"/auth?password=open+sesame", "application/x-www-form-urlencoded", nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != 401 {
		t.Fatalf("password in the address: %d", r.StatusCode)
	}
	code, page := publicGet(t, c, at+"?p=sub/inner.txt")
	if code != 401 || !strings.Contains(string(page), `name="p" value="sub/inner.txt"`) {
		t.Fatalf("the page forgets which file was asked for: %d %s", code, page)
	}
	r, err = c.PostForm(at+"/auth", url.Values{"password": {"wrong"}, "p": {"sub/inner.txt"}})
	if err != nil {
		t.Fatal(err)
	}
	b := new(bytes.Buffer)
	_, _ = b.ReadFrom(r.Body)
	r.Body.Close()
	if !strings.Contains(b.String(), `name="p" value="sub/inner.txt"`) {
		t.Fatal("a wrong password loses the file")
	}
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	r, err = c.PostForm(at+"/auth", url.Values{"password": {"open sesame"}, "p": {"sub/inner.txt"}})
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if to := r.Header.Get("Location"); to != "/s/"+s.ID+"?p=sub%2Finner.txt" {
		t.Fatalf("led to %q", to)
	}
}

func TestErrorsDontShowWhereTheLibraryIs(t *testing.T) {
	e := setup(t)
	_, call := e.mcpClient(nil)
	_ = os.Remove(filepath.Join(e.data, "DOCS/notes.txt")) // the index still knows it
	_ = os.RemoveAll(filepath.Join(e.data, "PROJECTS/lamp"))
	for tool, p := range map[string]string{"file_info": "DOCS/notes.txt", "read_text_file": "DOCS/notes.txt", "list_directory": "PROJECTS/lamp", "create_share_link": "DOCS/notes.txt"} {
		if txt := resultText(call("tools/call", toolCall(tool, map[string]any{"path": p}))); !strings.HasPrefix(txt, "Error") || strings.Contains(txt, e.data) {
			t.Errorf("%s: %s", tool, txt)
		}
	}
	if b := e.do("POST", "/api/shares", map[string]any{"path": "DOCS/notes.txt"}, 0); strings.Contains(string(b), e.data) {
		t.Errorf("sharing: %s", b)
	}
}

func TestBrokenTokenRequestMakesNone(t *testing.T) {
	e := setup(t)
	req, _ := http.NewRequest("POST", e.srv.URL+"/api/tokens", strings.NewReader(`{"name":"narrow","scope":{"folders":"DOCS"}}`))
	req.Header.Set("X-Burrow", "1")
	r, err := e.c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if b := e.do("GET", "/api/tokens", nil, 200); r.StatusCode != 400 || strings.TrimSpace(string(b)) != "[]" {
		t.Fatalf("%d, and now there is %s", r.StatusCode, b)
	}
	e.do("POST", "/api/tokens", nil, 200) // nothing said: the usual one
}

func TestOversizedMCPRequestSaysSo(t *testing.T) {
	e := setup(t)
	tok, _ := e.mcpClient(nil)
	c, b := e.bearer(tok, "POST", "/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "ping", "params": strings.Repeat("x", 1<<20)})
	if c != 413 {
		t.Fatalf("%d %s", c, b)
	}
}

func TestSignInsAreLogged(t *testing.T) {
	e := setup(t)
	var out bytes.Buffer
	log.SetOutput(&out)
	defer log.SetOutput(os.Stderr)
	e.do("POST", "/api/login", map[string]any{"user": "admin", "password": "nope"}, 401)
	e.do("POST", "/api/login", map[string]any{"user": "my secret password", "password": ""}, 401)
	e.do("POST", "/api/login", map[string]any{"user": "admin", "password": "longenough1"}, 200)
	got := out.String()
	if !strings.Contains(got, "sign-in failed for admin from 127.0.0.1") || !strings.Contains(got, "sign-in failed for an unknown user from 127.0.0.1") || !strings.Contains(got, "sign-in: admin from 127.0.0.1") {
		t.Errorf("log: %s", got)
	}
	if strings.Contains(got, "secret") {
		t.Error("what was typed as the username can be a password")
	}
}

func TestClosedConnectionStaysClosed(t *testing.T) {
	l := &remoteLib{Name: "Office", cfg: remoteConfig{Kind: "burrow", URL: "http://127.0.0.1:1"}}
	dials := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { dials++; writeJSON(w, map[string]any{}) }))
	defer srv.Close()
	l.cfg.URL = srv.URL
	err := l.do(func(remoteFS) error {
		l.close() // the connection was edited meanwhile
		return errors.New("line broke")
	})
	if !errors.Is(err, errRemoteDown) || l.conn != nil || dials != 1 {
		t.Fatalf("%v, dialed %d times, still connected: %v", err, dials, l.conn != nil)
	}
}

func TestLeftoversInTheLibrary(t *testing.T) {
	e := setup(t)
	dir := filepath.Join(e.data, "PROJECTS/lamp")
	at := func(name string, days int) string {
		p := filepath.Join(dir, name)
		_ = os.WriteFile(p, []byte("half"), 0o644)
		old := time.Now().AddDate(0, 0, -days)
		_ = os.Chtimes(p, old, old)
		return p
	}
	gone := []string{at(partPrefix+"text-abc", 2), at(partName("cp-abc"), 9)}
	stay := []string{at(partPrefix+"text-new", 0), at(partName("cp-new"), 3), at(partName("someupload"), 9), at("mine.txt", 900)}
	e.app.idx.fullScan()
	for _, p := range gone {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("%s was left behind for good", filepath.Base(p))
		}
	}
	for _, p := range stay {
		if _, err := os.Stat(p); err != nil {
			t.Error(err)
		}
	}
}

func TestBackupRoundTrip(t *testing.T) {
	e := setup(t)
	s := e.share(map[string]any{"path": "DOCS/notes.txt"})
	e.mkUser("bob", false, Grant{Path: "DOCS", Read: true})
	dest := filepath.Join(t.TempDir(), "backup.db")
	if err := backupStore(e.app.st, dest); err != nil {
		t.Fatal(err)
	}
	st, err := openStore(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer st.db.Close()
	app, err := newApp(e.app.cfg, st)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(app.routes())
	defer srv.Close()
	e2 := *e
	e2.srv, e2.app = srv, app
	e2.as("admin", "longenough1")
	e2.as("bob", "longenough-bob")
	if c, b := publicGet(t, http.DefaultClient, srv.URL+"/s/"+s.ID+"/raw"); c != 200 || string(b) != "hello notes" {
		t.Fatalf("the link: %d %s", c, b)
	}
	if st.get("secret") != e.app.st.get("secret") {
		t.Fatal("the signing key is another one")
	}
}

func TestRevokedGrantStopsAnUpload(t *testing.T) {
	e := setup(t)
	u := e.mkUser("ed", false, Grant{Path: "PROJECTS/lamp", Read: true, Write: true})
	ed := e.as("ed", "longenough-ed")
	var up struct{ ID string }
	_ = json.Unmarshal(ed.do("POST", "/api/uploads", map[string]any{"dir": "PROJECTS/lamp", "name": "x.bin", "size": 10}, 200), &up)
	if c, b := ed.put("/api/uploads/"+up.ID+"?offset=0", []byte("12345")); c != 200 {
		t.Fatalf("%d %s", c, b)
	}
	e.do("PATCH", "/api/users/"+itoa(u.ID), map[string]any{"grants": []Grant{{Path: "PROJECTS/lamp", Read: true}}}, 200)
	if c, b := ed.put("/api/uploads/"+up.ID+"?offset=5", []byte("67890")); c != 403 {
		t.Fatalf("%d %s", c, b)
	}
	ed.do("POST", "/api/uploads/"+up.ID+"/finish", map[string]any{}, 0)
	if _, err := os.Stat(filepath.Join(e.data, "PROJECTS/lamp/x.bin")); !os.IsNotExist(err) {
		t.Fatal("it arrived")
	}
}

func TestTokenAccessCantBeSet(t *testing.T) {
	e := setup(t)
	forged := map[string]any{"api": true, "access": []string{"read", "share", "edit"}, "tools": map[string]string{}}
	var tok struct{ Token string }
	_ = json.Unmarshal(e.do("POST", "/api/tokens", map[string]any{"name": "forged", "scope": forged}, 200), &tok)
	check := func() {
		t.Helper()
		if c, _ := e.bearer(tok.Token, "GET", "/api/raw?path=DOCS/notes.txt", nil); c == 200 {
			t.Error("it reads")
		}
		if c, _ := e.bearer(tok.Token, "POST", "/api/fs/mkdir", map[string]any{"path": "DOCS/x"}); c == 200 {
			t.Error("it edits")
		}
		if c, _ := e.bearer(tok.Token, "POST", "/api/shares", map[string]any{"path": "DOCS/notes.txt"}); c == 200 {
			t.Error("it shares")
		}
	}
	check()
	var toks []tokenView
	_ = json.Unmarshal(e.do("GET", "/api/tokens", nil, 200), &toks)
	e.do("PATCH", "/api/tokens/"+itoa(toks[0].ID), map[string]any{"scope": forged}, 200)
	check()
}

func TestEditToolsKeepToTheirFolders(t *testing.T) {
	e := setup(t)
	all := map[string]string{}
	for _, tl := range mcpTools {
		if tl.group != groupAdmin {
			all[tl.Name] = "on"
		}
	}
	_, call := e.mcpClient(map[string]any{"tools": all, "folders": []string{"PROJECTS/lamp"}})
	run := func(tool string, args map[string]any) bool {
		return call("tools/call", toolCall(tool, args))["isError"] != true
	}
	if !run("write_text_file", map[string]any{"path": "PROJECTS/lamp/ok.txt", "text": "x"}) {
		t.Fatal("inside its folder")
	}
	for tool, args := range map[string]map[string]any{
		"write_text_file": {"path": "DOCS/evil.txt", "text": "x"},
		"create_folder":   {"path": "DOCS/made"},
		"move_item":       {"from": "PROJECTS/lamp/shade.stl", "to": "DOCS/shade.stl"},
		"delete_item":     {"path": "DOCS/notes.txt"},
	} {
		if run(tool, args) {
			t.Errorf("%s went outside", tool)
		}
	}
	for _, p := range []string{"PROJECTS/lamp/shade.stl", "DOCS/notes.txt"} {
		if _, err := os.Stat(filepath.Join(e.data, p)); err != nil {
			t.Error(err)
		}
	}
	if m, _ := filepath.Glob(filepath.Join(e.data, "DOCS/*")); len(m) != 4 {
		t.Error(m)
	}
}

func TestSharePageShowsWhatItCan(t *testing.T) {
	e := setup(t)
	for _, n := range []string{"trip.heic", "trip.jpg"} {
		_ = os.WriteFile(filepath.Join(e.data, "PROJECTS/lamp", n), []byte("x"), 0o644)
	}
	s := e.share(map[string]any{"path": "PROJECTS/lamp"})
	for _, app := range []bool{false, true} { // Burrow's page, and the consumer edition's
		e.app.cfg.App = app
		_, b := publicGet(t, http.DefaultClient, e.srv.URL+"/s/"+s.ID)
		if page := string(b); !strings.Contains(page, "thumb?p=trip.jpg") || strings.Contains(page, "thumb?p=trip.heic") {
			t.Errorf("a picture there is no small version of is asked for all the same (app: %v)", app)
		}
		if _, b = publicGet(t, http.DefaultClient, e.srv.URL+"/s/"+s.ID+"?p=sub/inner.txt"); !strings.Contains(string(b), `data-text="/s/`+s.ID+`/raw?p=sub`) {
			t.Errorf("nothing of a text file is shown (app: %v)", app)
		}
	}
}

// Browsers keep the page's files for a while; after an update the new page mustn't run the old ones.
func TestPagesNameTheVersionOfTheirFiles(t *testing.T) {
	e := setup(t)
	s := e.share(map[string]any{"path": "PROJECTS/lamp"})
	for _, u := range []string{"/", "/s/" + s.ID} {
		_, b := publicGet(t, http.DefaultClient, e.srv.URL+u)
		n := 0
		for _, x := range strings.Split(string(b), `"`) {
			if strings.HasPrefix(x, "/assets/") {
				if n++; !strings.Contains(x, "?v="+assetVersion()) {
					t.Errorf("%s: %s", u, x)
				}
			}
		}
		if n < 3 {
			t.Errorf("%s loads %d files", u, n)
		}
	}
}
