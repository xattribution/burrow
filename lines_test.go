package main

import (
	"bufio"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"burrow/internal/ws"
)

// Requests over a line are answered like others, and only for the link it was opened for.
func TestLines(t *testing.T) {
	e := setup(t)
	te := startTLS(t, e.app.publicRoutes(), t.TempDir(), false)
	var open, locked Share
	_ = json.Unmarshal(e.do("POST", "/api/shares", map[string]any{"mode": "drop", "label": "In"}, 200), &open)
	_ = json.Unmarshal(e.do("POST", "/api/shares", map[string]any{"mode": "drop", "label": "Shut", "password": "hunter22"}, 200), &locked)
	host := strings.TrimPrefix(te.url, "https://")
	dial := func(path, origin string) (*ws.Conn, int) {
		t.Helper()
		c, err := tls.Dial("tcp", host, &tls.Config{InsecureSkipVerify: true, NextProtos: []string{"http/1.1"}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		_ = c.SetDeadline(time.Now().Add(10 * time.Second))
		r, _ := http.NewRequest("GET", te.url+path, nil)
		ws.Offer(r)
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		_ = r.Write(c)
		br := bufio.NewReader(c)
		resp, err := http.ReadResponse(br, r)
		if err != nil {
			t.Fatal(err)
		}
		return ws.New(lineConn{c, br}, true), resp.StatusCode
	}
	ask := func(c *ws.Conn, h lineAsk, body string) (lineAnswer, error) {
		h.Length = int64(len(body))
		b, _ := json.Marshal(h)
		_, _ = c.Write(binary.BigEndian.AppendUint32(nil, uint32(len(b))))
		_, _ = c.Write(append(b, body...))
		var n [4]byte
		if _, err := io.ReadFull(c, n[:]); err != nil {
			return lineAnswer{}, err
		}
		b = make([]byte, binary.BigEndian.Uint32(n[:]))
		_, err := io.ReadFull(c, b)
		var a lineAnswer
		_ = json.Unmarshal(b, &a)
		return a, err
	}
	at := "/s/" + open.ID + "/send-line"
	for _, o := range []string{"", "https://evil.example", "null"} {
		if _, code := dial(at, o); code != 403 {
			t.Fatal(o, code)
		}
	}
	c, code := dial(at, te.url)
	if code != 101 {
		t.Fatal(code)
	}
	body := "hello"
	a, err := ask(c, lineAsk{Method: "POST", Action: "list"}, fmt.Sprintf(`{"files":1,"bytes":5,"items":[{"p":"a.txt","s":5,"m":1500000000000}],"last":true}`))
	var l struct{ Items []struct{ ID string } }
	if _ = json.Unmarshal(a.Data, &l); err != nil || a.Status != 200 || len(l.Items) != 1 {
		t.Fatal(err, a.Status, string(a.Data))
	}
	if a, err = ask(c, lineAsk{Method: "PUT", Action: "piece", Query: "f=" + l.Items[0].ID + "&b=9&at=0&sum=" + sha(body)}, strings.Repeat("x", 3<<20)); err != nil || a.Status != 400 {
		t.Fatal("a body nobody wants is skipped:", err, a.Status)
	}
	if a, err = ask(c, lineAsk{Method: "PUT", Action: "piece", Query: "f=" + l.Items[0].ID + "&b=0&at=0&sum=" + sha(body)}, body); err != nil || a.Status != 200 || !strings.Contains(string(a.Data), `"done":true`) {
		t.Fatal(err, a.Status, string(a.Data))
	}
	if a, err = ask(c, lineAsk{Method: "GET", Action: "nothing"}, ""); err != nil || a.Status != 404 || a.Data != nil && string(a.Data) != "null" {
		t.Fatal(err, a.Status, string(a.Data))
	}
	e.do("PATCH", "/api/shares/"+open.ID, map[string]any{"revoked": true}, 200)
	if a, err = ask(c, lineAsk{Method: "POST", Action: "check"}, "{}"); err != nil || a.Status != 410 {
		t.Fatal("turned off meanwhile:", err, a.Status)
	}
	if _, err = ask(c, lineAsk{Method: "GET", Action: "../" + locked.ID}, ""); err == nil {
		t.Fatal("it led elsewhere")
	}
	// without the password no line: the page has it by then
	if _, code := dial("/s/"+locked.ID+"/send-line", te.url); code != 401 {
		t.Fatal(code)
	}
	// a code's requests carry it themselves
	if c, code = dial("/send/line/"+strings.Repeat("ab", 16), te.url); code != 101 {
		t.Fatal(code)
	}
	if a, err = ask(c, lineAsk{Method: "POST", Action: "check", Code: "x"}, "{}"); err != nil || a.Status != 404 {
		t.Fatal(err, a.Status)
	}
}
