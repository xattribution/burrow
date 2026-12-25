package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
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

func sumOf(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

type sendReply struct {
	Send   string
	Items  []sendAnswer
	Dirs   map[string]string
	Files  json.RawMessage
	At     int64
	OK     bool
	Done   bool
	Saved  string
	Blocks [][3]int64
	Error  string
	Got    int64 `json:"got_files"`
}

// send makes one request of a send; with base /s/<id>/send- as a visitor, else signed in.
func (e *tenv) send(method, u string, body []byte, want int) sendReply {
	e.t.Helper()
	req, _ := http.NewRequest(method, e.srv.URL+u, bytes.NewReader(body))
	c := http.DefaultClient
	if strings.HasPrefix(u, "/api/") {
		c = e.c
		req.Header.Set("X-Burrow", "1")
	}
	resp, err := c.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != want {
		e.t.Fatalf("%s %s: %d (want %d) %s", method, u, resp.StatusCode, want, b)
	}
	var d sendReply
	_ = json.Unmarshal(b, &d)
	return d
}

func (e *tenv) sendList(base, q string, files map[string][]byte, order ...string) sendReply {
	e.t.Helper()
	var items []sendItem
	var n int
	for _, p := range order {
		items = append(items, sendItem{Path: p, Size: int64(len(files[p])), Mtime: 1.6e12})
		n += len(files[p])
	}
	b, _ := json.Marshal(map[string]any{"items": items, "files": len(items), "bytes": n, "last": true, "who": "me"})
	return e.send("POST", base+"list"+q, b, 200)
}

func bundleOf(ids []string, bodies ...[]byte) []byte {
	var head [][2]string
	for i, id := range ids {
		head = append(head, [2]string{id, sumOf(bodies[i])})
	}
	b, _ := json.Marshal(head)
	return append(append(b, '\n'), bytes.Join(bodies, nil)...)
}

func TestSendBlocks(t *testing.T) {
	e := setup(t)
	s := e.dropLink(map[string]any{"mode": "drop", "label": "In"})
	base, dir := "/s/"+s.ID+"/send-", filepath.Join(e.drop, "In")
	big := bytes.Repeat([]byte("0123456789abcdef"), (sendBlock+100000)/16)
	files := map[string][]byte{"F/big.bin": big, "F/small.txt": []byte("small"), "F/empty": nil}
	l := e.sendList(base, "", files, "F/big.bin", "F/small.txt", "F/empty")
	id := l.Items[0].ID
	piece := func(b, at int, body []byte, sum string, want int) sendReply {
		return e.send("PUT", fmt.Sprintf("%spiece?f=%s&b=%d&at=%d&sum=%s", base, id, b, at, sum), body, want)
	}
	first, second := big[:sendBlock], big[sendBlock:]

	// blocks in any order, and one that arrives damaged doesn't count
	if d := piece(1, 0, second, sumOf(second), 200); !d.OK || d.Done {
		t.Fatalf("second block: %+v", d)
	}
	bad := bytes.Clone(first)
	bad[5]++
	if d := piece(0, 0, bad, sumOf(first), 422); d.At != 0 {
		t.Fatalf("damaged: %+v", d)
	}
	// a connection that hangs keeps its bytes and is ended by the next request
	c := e.cutOff(fmt.Sprintf("%spiece?f=%s&b=0&at=0&sum=%s", base, id, sumOf(first)), len(first), first[:300000])
	defer c.Close()
	time.Sleep(300 * time.Millisecond)
	began := time.Now()
	if d := e.send("GET", base+"state?f="+id+"&b=0", nil, 200); d.At != 300000 || d.OK {
		t.Fatalf("after the break: %+v", d)
	}
	if time.Since(began) > 5*time.Second {
		t.Fatal("waited for the dead connection")
	}
	if d := piece(0, 7, first[7:], sumOf(first), 409); d.At != 300000 {
		t.Fatalf("wrong offset: %+v", d)
	}
	if _, err := os.Stat(filepath.Join(dir, "F")); err == nil {
		t.Fatal("visible before it was complete")
	}
	if d := piece(0, 300000, first[300000:], sumOf(first), 200); !d.Done {
		t.Fatalf("last bytes: %+v", d)
	}
	if readFile(t, filepath.Join(dir, "F", "big.bin")) != string(big) {
		t.Fatal("the file arrived damaged")
	}
	if fi, _ := os.Stat(filepath.Join(dir, "F", "big.bin")); fi.ModTime().UnixMilli() != 1.6e12 {
		t.Fatal("the date is lost")
	}

	// a bundle that breaks off keeps the files that arrived whole
	b := bundleOf([]string{l.Items[2].ID, l.Items[1].ID}, nil, []byte("small"))
	c2, err := net.Dial("tcp", strings.TrimPrefix(e.srv.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(c2, "POST %sbundle HTTP/1.1\r\nHost: x\r\nContent-Length: %d\r\n\r\n%s", base, len(b), b[:len(b)-2])
	time.Sleep(200 * time.Millisecond)
	_ = c2.Close()
	time.Sleep(300 * time.Millisecond)
	l = e.sendList(base, "", files, "F/big.bin", "F/small.txt", "F/empty")
	if !l.Items[0].Done || l.Items[1].Done || !l.Items[2].Done {
		t.Fatalf("after the broken bundle: %+v", l.Items)
	}
	wrong := bytes.Replace(bundleOf([]string{l.Items[1].ID}, []byte("small")), []byte("\nsmall"), []byte("\nSMALL"), 1)
	if d := e.send("POST", base+"bundle", wrong, 200); !strings.Contains(string(d.Files), "damaged") {
		t.Fatalf("damaged in a bundle: %s", d.Files)
	}
	e.send("POST", base+"bundle", bundleOf([]string{l.Items[1].ID}, []byte("small")), 200)
	check := func() sendReply {
		return e.send("POST", base+"check", []byte(`{"send":"`+l.Send+`"}`), 200)
	}
	if d := check(); d.Got != 3 {
		t.Fatalf("check: %+v", d)
	}
	var n int
	_ = e.app.st.db.QueryRow(`SELECT count(*) FROM share_events WHERE share_id=? AND kind='upload'`, s.ID).Scan(&n)
	if n != 3 {
		t.Fatalf("%d events", n)
	}
	other := e.dropLink(map[string]any{"mode": "drop", "label": "Other"})
	e.send("GET", "/s/"+other.ID+"/send-state?f="+id, nil, 404)
}

func TestSendStaysInside(t *testing.T) {
	e := setup(t)
	s := e.dropLink(map[string]any{"mode": "drop", "label": "In"})
	base, dir := "/s/"+s.ID+"/send-", filepath.Join(e.drop, "In")
	out := t.TempDir()
	_ = os.MkdirAll(dir, 0o755)
	linked := os.Symlink(out, filepath.Join(dir, "link")) == nil
	files := map[string][]byte{"../a": []byte("x"), "a/../../b": []byte("x"), "/abs": []byte("x"), "link/c": []byte("x"), "x/.burrow-part-up-1": []byte("x"), "x/a:b\\c": []byte("x"), "ok": []byte("x")}
	l := e.sendList(base, "", files, "../a", "a/../../b", "/abs", "link/c", "x/.burrow-part-up-1", "x/a:b\\c", "ok")
	var ids []string
	var bodies [][]byte
	for i, it := range l.Items {
		if i < 3 && it.Error == "" {
			t.Fatalf("taken: %+v", it)
		}
		if it.ID != "" {
			ids, bodies = append(ids, it.ID), append(bodies, []byte("x"))
		}
	}
	e.send("POST", base+"bundle", bundleOf(ids, bodies...), 200)
	if des, _ := os.ReadDir(out); linked && len(des) != 0 {
		t.Fatal("a file left the folder through a link")
	}
	if des, _ := os.ReadDir(e.drop); len(des) != 1 {
		t.Fatalf("something landed next to the folder: %v", des)
	}
	for _, p := range []string{"ok", "x/burrow-part-up-1"} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(p))); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSendSpaceIsHeld(t *testing.T) {
	e := setup(t)
	old := freeSpace
	defer func() { freeSpace = old }()
	freeSpace = func(string) (uint64, uint64, error) { return 100 << 30, 1 << 40, nil }
	list := func(label string, gb int64, want int) {
		s := e.dropLink(map[string]any{"mode": "drop", "label": label})
		b, _ := json.Marshal(map[string]any{"items": []sendItem{{Path: "a", Size: gb << 30}}, "files": 1, "bytes": gb << 30, "last": true})
		e.send("POST", "/s/"+s.ID+"/send-list", b, want)
	}
	list("one", 60, 200)
	list("two", 60, 507) // it would fit, if the first weren't on its way
	list("three", 95, 507)
}

func TestSendIntoLibrary(t *testing.T) {
	e := setup(t)
	files := map[string][]byte{"New/sub/a.txt": []byte("aaa"), "notes.txt": []byte("other"), ".burrow-x/b": []byte("b")}
	l := e.sendList("/api/send/", "?dir=DOCS", files, "New/sub/a.txt", "notes.txt", ".burrow-x/b")
	if l.Items[2].Error == "" {
		t.Fatal("a reserved name was taken")
	}
	e.send("POST", "/api/send/bundle?dir=DOCS", bundleOf([]string{l.Items[0].ID, l.Items[1].ID}, []byte("aaa"), []byte("other")), 200)
	if readFile(t, filepath.Join(e.data, "DOCS/New/sub/a.txt")) != "aaa" || readFile(t, filepath.Join(e.data, "DOCS/notes.txt")) != "hello notes" || readFile(t, filepath.Join(e.data, "DOCS/notes (2).txt")) != "other" {
		t.Fatal("not where it belongs")
	}
	// again: nothing to do
	l = e.sendList("/api/send/", "?dir=DOCS", files, "New/sub/a.txt", "notes.txt")
	if !l.Items[0].Done || !l.Items[1].Done {
		t.Fatalf("again: %+v", l.Items)
	}
	_ = os.Remove(filepath.Join(e.data, "DOCS/New/sub/a.txt"))
	if l = e.sendList("/api/send/", "?dir=DOCS", files, "New/sub/a.txt", "notes.txt"); l.Items[0].Done || !l.Items[1].Done {
		t.Fatalf("one was deleted since: %+v", l.Items)
	}
	e.send("POST", "/api/send/list?dir=PRIVATE", []byte(`{}`), 404)
}

func TestSendsPurged(t *testing.T) {
	e := setup(t)
	s := e.dropLink(map[string]any{"mode": "drop", "label": "In"})
	base := "/s/" + s.ID + "/send-"
	body := []byte(strings.Repeat("x", 2000))
	l := e.sendList(base, "", map[string][]byte{"a": body}, "a")
	e.send("PUT", base+"piece?f="+l.Items[0].ID+"&b=0&at=0&sum="+sumOf(body), body[:1000], 200)
	part := filepath.Join(e.drop, "In", partName(l.Items[0].ID))
	e.app.purgeSends()
	if _, err := os.Stat(part); err != nil {
		t.Fatal("let go of too early")
	}
	_, _ = e.app.st.exec(`UPDATE sends SET updated=?`, time.Now().Add(-8*24*time.Hour).Unix())
	e.app.purgeSends()
	if _, err := os.Stat(part); err == nil {
		t.Fatal("still there after a week")
	}
	if l = e.sendList(base, "", map[string][]byte{"a": body}, "a"); l.Items[0].Got != 0 {
		t.Fatalf("%+v", l.Items)
	}
}

// A power cut in the middle of small files leaves them half written. In a folder of the
// library nobody would ever see them.
func TestSendLeftovers(t *testing.T) {
	e := setup(t)
	e.sendList("/api/send/", "?dir=DOCS", map[string][]byte{"a": []byte("x")}, "a")
	dir := filepath.Join(e.data, "DOCS")
	for n, stays := range map[string]bool{partPrefix + "123": false, partPrefix + "456": true, partName("up"): true, "notes 2.txt": true} {
		p := filepath.Join(dir, n)
		_ = os.WriteFile(p, []byte("x"), 0o644)
		if n != partPrefix+"456" { // from a moment ago
			was := time.Now().Add(-48 * time.Hour)
			_ = os.Chtimes(p, was, was)
		}
		e.app.cleanPartials()
		if _, err := os.Stat(p); (err == nil) != stays {
			t.Error(n, err)
		}
	}
}
