package main

// Lines: requests that bring files, over a WebSocket. A proxy that speaks HTTP/2 puts all
// requests of a page on one connection, and there one lost packet holds up everything: at
// 80 ms and 1% loss that is 0.2 MB/s. A WebSocket always gets a connection of its own, so
// a page that finds itself behind such a proxy opens several (Lines in web/send.js).
//
// On a line one request follows the other. Each is a JSON head after its length in four
// bytes, then the body; the answer is a head too. The requests are those the page makes
// without lines, and are checked and answered by the same handlers.

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"burrow/internal/ws"
)

const (
	lineIdle = 2 * time.Minute
	lineHead = 16 << 10
)

type lineAsk struct {
	Method string `json:"m"`
	Action string `json:"a"`
	Query  string `json:"q"`
	Code   string `json:"c"` // X-Burrow-Code, which a browser can't put on a WebSocket
	Length int64  `json:"n"`
}

type lineAnswer struct {
	Status int             `json:"s"`
	Data   json.RawMessage `json:"d"` // null for what isn't JSON
}

// lineConn is a connection of which the server has read a little already.
type lineConn struct {
	net.Conn
	r io.Reader
}

func (c lineConn) Read(p []byte) (int, error) { return c.r.Read(p) }

// lineReply is where a handler writes its answer. The connection's deadline is the line's.
type lineReply struct {
	slowAnswer
	conn *ws.Conn
}

func (l *lineReply) SetReadDeadline(t time.Time) error { return l.conn.SetReadDeadline(t) }

// serveLine answers the requests on a line with serve, which gets each with its action.
func (a *App) serveLine(w http.ResponseWriter, r *http.Request, serve func(http.ResponseWriter, *http.Request, string)) {
	key, ok := ws.Offered(r)
	if !ok {
		w.Header().Set("Upgrade", "websocket")
		httpErr(w, http.StatusUpgradeRequired, "this address only opens lines")
		return
	}
	// a browser opens a WebSocket to any server for any page, with this server's cookies
	if o, err := url.Parse(r.Header.Get("Origin")); err != nil || !strings.EqualFold(o.Hostname(), (&url.URL{Host: r.Host}).Hostname()) { // some proxies leave out the port
		httpErr(w, http.StatusForbidden, "not from another page")
		return
	}
	raw, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		httpErr(w, http.StatusUpgradeRequired, "this address only opens lines, over HTTP/1.1")
		return
	}
	defer raw.Close()
	_ = raw.SetDeadline(time.Time{})
	if _, err := io.WriteString(raw, ws.Switch(key)); err != nil {
		return
	}
	conn := ws.New(lineConn{raw, rw.Reader}, false)
	head := http.Header{}
	maps.Copy(head, r.Header)
	for _, k := range []string{"Connection", "Upgrade", "Sec-Websocket-Key", "Sec-Websocket-Version", "Sec-Websocket-Extensions"} {
		head.Del(k)
	}
	for {
		_ = conn.SetReadDeadline(time.Now().Add(lineIdle))
		var ask lineAsk
		if !readLine(conn, &ask) || ask.Length < 0 || ask.Length > 1<<30 || strings.ContainsAny(ask.Action, "/?#") || ask.Action == "line" {
			return
		}
		one := r.Clone(r.Context())
		one.Method, one.Header, one.ContentLength = ask.Method, head.Clone(), ask.Length
		if ask.Code != "" {
			one.Header.Set("X-Burrow-Code", ask.Code)
		}
		one.URL.RawQuery = ask.Query
		body := &io.LimitedReader{R: conn, N: ask.Length}
		one.Body = io.NopCloser(body)
		out := &lineReply{slowAnswer{code: 200, h: http.Header{}}, conn}
		serve(out, one, ask.Action)
		// what the handler didn't want
		_ = conn.SetReadDeadline(time.Now().Add(lineIdle))
		if _, err := io.Copy(io.Discard, body); err != nil || body.N > 0 {
			return
		}
		ans := lineAnswer{Status: out.code}
		if b := bytes.TrimSpace(out.body.Bytes()); json.Valid(b) {
			ans.Data = b
		}
		b, _ := json.Marshal(ans)
		_ = conn.SetWriteDeadline(time.Now().Add(lineIdle))
		if _, err := conn.Write(append(binary.BigEndian.AppendUint32(nil, uint32(len(b))), b...)); err != nil {
			return
		}
		if out.code == http.StatusUnauthorized { // the next line comes with the cookie of the new password
			return
		}
	}
}

func readLine(r io.Reader, v any) bool {
	var n [4]byte
	if _, err := io.ReadFull(r, n[:]); err != nil {
		return false
	}
	b := make([]byte, min(binary.BigEndian.Uint32(n[:]), lineHead+1))
	if len(b) > lineHead {
		return false
	}
	_, err := io.ReadFull(r, b)
	return err == nil && json.Unmarshal(b, v) == nil
}
