package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type dropReply struct {
	ID, Name, Error string
	Offset, Size    int64
	Done            bool
}

// anon talks to a share link as a visitor without an account.
func (e *tenv) anon(method, path string, body []byte, want int) dropReply {
	e.t.Helper()
	req, _ := http.NewRequest(method, e.srv.URL+path, bytes.NewReader(body))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != want {
		e.t.Fatalf("%s %s: %d (want %d) %s", method, path, resp.StatusCode, want, b)
	}
	var d dropReply
	_ = json.Unmarshal(b, &d)
	return d
}

func (e *tenv) dropLink(in map[string]any) Share {
	e.t.Helper()
	var s Share
	_ = json.Unmarshal(e.do("POST", "/api/shares", in, 200), &s)
	return s
}

// cutOff sends the start of a chunk, then keeps the connection open and silent.
func (e *tenv) cutOff(path string, declared int, sent []byte) net.Conn {
	e.t.Helper()
	c, err := net.Dial("tcp", strings.TrimPrefix(e.srv.URL, "http://"))
	if err != nil {
		e.t.Fatal(err)
	}
	fmt.Fprintf(c, "PUT %s HTTP/1.1\r\nHost: x\r\nContent-Length: %d\r\n\r\n", path, declared)
	_, _ = c.Write(sent)
	return c
}

func TestDropUploadResumes(t *testing.T) {
	e := setup(t)
	s := e.dropLink(map[string]any{"mode": "drop", "label": "In"})
	body := bytes.Repeat([]byte("0123456789abcdef"), 40000)
	base := "/s/" + s.ID + "/upload"
	start := func(name string, size int, want int) dropReply {
		return e.anon("POST", base+"-start", []byte(fmt.Sprintf(`{"name":%q,"size":%d}`, name, size)), want)
	}
	part := func(id string, off int64) string { return fmt.Sprintf("%s-part?u=%s&offset=%d", base, id, off) }

	up := start("../../movie.mkv", len(body), 200)
	if up.Done || up.Offset != 0 || up.ID == "" {
		t.Fatalf("start: %+v", up)
	}
	if d := e.anon("PUT", part(up.ID, 0), body[:100000], 200); d.Offset != 100000 || d.Done {
		t.Fatalf("first chunk: %+v", d)
	}
	if d := e.anon("PUT", part(up.ID, 5), body[5:], 409); d.Offset != 100000 {
		t.Fatalf("wrong offset: %+v", d)
	}

	// the phone loses its network mid-chunk and the old connection just hangs: asking
	// for the state ends it at once, and what had arrived counts
	c := e.cutOff(part(up.ID, 100000), 300000, body[100000:250000])
	defer c.Close()
	time.Sleep(300 * time.Millisecond)
	began := time.Now()
	d := e.anon("GET", base+"-state?u="+up.ID, nil, 200)
	if d.Offset != 250000 {
		t.Fatalf("after the break: %+v", d)
	}
	if time.Since(began) > 5*time.Second {
		t.Fatal("waited for the dead connection")
	}
	// a connection that closes keeps its bytes too
	c = e.cutOff(part(up.ID, 250000), 300000, body[250000:260000])
	time.Sleep(200 * time.Millisecond)
	c.Close()
	time.Sleep(200 * time.Millisecond)
	if d = e.anon("GET", base+"-state?u="+up.ID, nil, 200); d.Offset != 260000 {
		t.Fatalf("after the close: %+v", d)
	}

	// unfinished files show nowhere, and another link can't touch them
	if _, err := os.Stat(filepath.Join(e.drop, "In", "movie.mkv")); err == nil {
		t.Fatal("visible before it was complete")
	}
	other := e.dropLink(map[string]any{"mode": "drop", "label": "Other"})
	e.anon("GET", "/s/"+other.ID+"/upload-state?u="+up.ID, nil, 404)
	e.anon("PUT", "/s/"+other.ID+"/upload-part?u="+up.ID+"&offset=260000", body[260000:], 404)

	if d = e.anon("PUT", part(up.ID, 260000), body[260000:], 200); !d.Done || d.Name != "movie.mkv" {
		t.Fatalf("finish: %+v", d)
	}
	if got := readFile(t, filepath.Join(e.drop, "In", "movie.mkv")); got != string(body) {
		t.Fatal("the file arrived damaged")
	}
	// a page that missed the last answer hears that the file is there; nothing is doubled
	if d = e.anon("GET", base+"-state?u="+up.ID, nil, 200); !d.Done {
		t.Fatalf("done state: %+v", d)
	}
	if d = e.anon("PUT", part(up.ID, 0), body, 200); !d.Done {
		t.Fatalf("late chunk: %+v", d)
	}
	// the same name again never replaces, and an empty file is done right away
	up = start("movie.mkv", 3, 200)
	if d = e.anon("PUT", part(up.ID, 0), []byte("abcdef"), 200); d.Name != "movie (2).mkv" || readFile(t, filepath.Join(e.drop, "In", d.Name)) != "abc" {
		t.Fatalf("second copy: %+v", d)
	}
	if d = start("empty.txt", 0, 200); !d.Done {
		t.Fatalf("empty file: %+v", d)
	}
	var events int
	_ = e.app.st.db.QueryRow(`SELECT count(*) FROM share_events WHERE share_id=? AND kind='upload'`, s.ID).Scan(&events)
	if events != 3 {
		t.Fatalf("%d upload events", events)
	}
	start("x", -1, 400)
	e.anon("GET", base+"-start", nil, 405)
	e.anon("POST", base+"-other", nil, 404)
}

func TestDropUploadRules(t *testing.T) {
	e := setup(t)
	s := e.dropLink(map[string]any{"mode": "drop", "label": "In"})
	huge := []byte(fmt.Sprintf(`{"name":"huge.img","size":%d}`, int64(3)<<40))
	old := freeSpace
	defer func() { freeSpace = old }()
	freeSpace = func(string) (uint64, uint64, error) { return 10 << 40, 20 << 40, nil }

	// no limit unless an admin sets one
	if _, page := publicGet(t, http.DefaultClient, e.srv.URL+"/s/"+s.ID); !strings.Contains(string(page), "Any size.") {
		t.Fatal("the page still names a limit")
	}
	up := e.anon("POST", "/s/"+s.ID+"/upload-start", huge, 200)
	e.do("PUT", "/api/settings", map[string]any{"max_upload_mb": 5}, 200)
	e.anon("POST", "/s/"+s.ID+"/upload-start", huge, 413)
	if _, page := publicGet(t, http.DefaultClient, e.srv.URL+"/s/"+s.ID); !strings.Contains(string(page), "Up to 5") {
		t.Fatal("the page doesn't name the limit")
	}
	e.do("PUT", "/api/settings", map[string]any{"max_upload_mb": 0}, 200)

	// a file that can't fit is refused before a byte is sent, and a filling disk stops one underway
	freeSpace = func(string) (uint64, uint64, error) { return 2 << 40, 20 << 40, nil }
	e.anon("POST", "/s/"+s.ID+"/upload-start", huge, 507)
	freeSpace = func(string) (uint64, uint64, error) { return 1 << 30, 20 << 40, nil }
	e.anon("PUT", "/s/"+s.ID+"/upload-part?u="+up.ID+"&offset=0", []byte("abc"), 507)
	freeSpace = old

	// behind a password, and only where the link takes files
	pw := e.dropLink(map[string]any{"mode": "drop", "label": "Locked", "password": "hunter22"})
	e.anon("POST", "/s/"+pw.ID+"/upload-start", []byte(`{"name":"a","size":1}`), 401)
	closed := e.dropLink(map[string]any{"mode": "collection", "label": "Look only"})
	e.anon("POST", "/s/"+closed.ID+"/upload-start", []byte(`{"name":"a","size":1}`), 404)
	open := e.dropLink(map[string]any{"mode": "collection", "label": "Ours", "allow_upload": true})
	up2 := e.anon("POST", "/s/"+open.ID+"/upload-start", []byte(`{"name":"a.txt","size":2}`), 200)
	if d := e.anon("PUT", "/s/"+open.ID+"/upload-part?u="+up2.ID+"&offset=0", []byte("hi"), 200); !d.Done {
		t.Fatalf("shared folder: %+v", d)
	}

	// a part that vanished means starting again, not a wrong file
	parts, _ := filepath.Glob(filepath.Join(e.drop, "In", partName("*")))
	if len(parts) != 1 {
		t.Fatalf("parts: %v", parts)
	}
	_ = os.Remove(parts[0])
	e.anon("PUT", "/s/"+s.ID+"/upload-part?u="+up.ID+"&offset=0", []byte("abc"), 404)
	e.anon("GET", "/s/"+s.ID+"/upload-state?u="+up.ID, nil, 404)

	// two days alone is fine; after a week and a day the leftovers go
	up = e.anon("POST", "/s/"+s.ID+"/upload-start", []byte(`{"name":"b","size":9}`), 200)
	part := filepath.Join(e.drop, "In", partName(up.ID))
	age := func(d time.Duration) {
		at := time.Now().Add(-d)
		_ = os.Chtimes(part, at, at)
		_, _ = e.app.st.exec(`UPDATE drop_uploads SET updated=? WHERE id=?`, at.Unix(), up.ID)
		e.app.cleanPartials()
		e.app.purgeDropUps()
	}
	age(48 * time.Hour)
	e.anon("GET", "/s/"+s.ID+"/upload-state?u="+up.ID, nil, 200)
	age(9 * 24 * time.Hour)
	e.anon("GET", "/s/"+s.ID+"/upload-state?u="+up.ID, nil, 404)
	if _, err := os.Stat(part); err == nil {
		t.Fatal("the leftover is still there")
	}
}

// The 20 GB that used to be stored with any link default goes away once; a limit
// chosen after that is kept, even the same number.
func TestOldUploadLimitForgotten(t *testing.T) {
	p := filepath.Join(t.TempDir(), "burrow.db")
	open := func() *Store {
		st, err := openStore(p)
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	st := open()
	_, _ = st.db.Exec(`DELETE FROM settings WHERE k='upload_limit_optional'`)
	st.set("max_upload_mb", "20480")
	st.db.Close()
	st = open()
	if got := st.get("max_upload_mb"); got != "" {
		t.Fatalf("still limited to %s", got)
	}
	st.set("max_upload_mb", "20480")
	st.db.Close()
	st = open()
	defer st.db.Close()
	if got := st.get("max_upload_mb"); got != "20480" {
		t.Fatalf("the chosen limit was lost: %q", got)
	}
}
