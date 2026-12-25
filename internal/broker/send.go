package broker

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"time"

	"burrow/internal/edge"
	"burrow/internal/receive"
)

// Sending to a device without an account: someone has a code the owner of the device
// gave them (internal/receive). Of the code the server only knows a handle, which the
// device tells it while it is connected, and it passes on what is sealed between the two
// ends. The traffic is the receiving account's, with its monthly limit, and takes the
// places visitors of share links have, so nobody gets to use the server for free.

const (
	maxHandles  = 200
	codesKept   = 2000           // per device
	codeKeep    = 90 * 24 * 3600 // seconds after a device last named one
	sessionHead = 1 + 16 + 8     // of a sealed request: version, session, number
	sendRefused = 120            // requests one address may have refused in a row, for one code
)

func isHandle(h string) bool {
	if len(h) != 32 {
		return false
	}
	for _, c := range h {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func (s *Server) putReceives(c *call) error {
	var in struct{ Handles []string }
	if err := c.read(&in); err != nil {
		return err
	}
	if len(in.Handles) > maxHandles {
		return fail(400, "too_many", "Those are too many codes.")
	}
	for _, h := range in.Handles {
		if !isHandle(h) {
			return errNotFound
		}
	}
	if s.tunnels.get(c.id) == nil {
		return errNoTunnel
	}
	mine, err := s.st.claimCodes(c.id, c.dev.Account, in.Handles, s.unix())
	if err != nil {
		return err
	}
	s.tunnels.mu.Lock()
	defer s.tunnels.mu.Unlock()
	t := s.tunnels.m[c.id]
	if t == nil {
		return errNoTunnel
	}
	s.tunnels.lead(t, mine)
	return c.json(map[string]bool{"ok": true})
}

var errNoTunnel = fail(409, "no_tunnel", "This device isn't connected.")

// claimCodes remembers handles as the device's and returns those that are. One that
// another account's device named first stays that one's, whether it is connected or not:
// everyone who was given a code can work out its handle.
func (s *store) claimCodes(device, account string, handles []string, now int64) (mine []string, err error) {
	err = s.tx(func(tx *sql.Tx) error {
		for _, h := range handles {
			r, err := tx.Exec(`INSERT INTO codes(handle,device,seen) VALUES(?,?,?) ON CONFLICT(handle) DO UPDATE SET device=excluded.device, seen=excluded.seen
				WHERE device=excluded.device OR seen<? OR device IN (SELECT id FROM devices WHERE account=?)`, h, device, now, now-codeKeep, account)
			if err != nil {
				return err
			}
			if n, _ := r.RowsAffected(); n > 0 {
				mine = append(mine, h)
			}
		}
		_, err := tx.Exec(`DELETE FROM codes WHERE device=? AND handle NOT IN (SELECT handle FROM codes WHERE device=? ORDER BY seen DESC LIMIT ?)`, device, device, codesKept)
		return err
	})
	return
}

var errNobody = fail(404, "nobody", "Nobody is receiving with this code right now. The other computer is off, asleep or offline, or the code was turned off.")

// receiver is the tunnel a code leads to, and why the code ended if the device said so.
func (s *Server) receiver(handle string) (t *tunnel, ended string) {
	s.tunnels.mu.Lock()
	defer s.tunnels.mu.Unlock()
	if t = s.tunnels.codes[handle]; t != nil {
		ended = t.ended[handle]
	}
	return
}

// hasEnded remembers the device's answer until it names its codes again, so that whoever
// still tries can't use up the account's traffic with a code that was turned off.
func (s *Server) hasEnded(t *tunnel, handle, state string) {
	if state != "expired" && state != "revoked" { // a folder that is missing may come back
		return
	}
	s.tunnels.mu.Lock()
	defer s.tunnels.mu.Unlock()
	if t.ended == nil {
		t.ended = map[string]string{}
	}
	t.ended[handle] = state
}

func (s *Server) codeEnded(w http.ResponseWriter, state string) {
	w.Header().Set(receive.StateHeader, state)
	w.Header().Set(receive.RelayHeader, "1")
	s.writeErr(w, fail(410, "ended", "This code doesn't work any more."))
}

// sendStatus tells the page behind a link whether the device is there, and where a
// browser can send to it: on the device's share hostname, if it has one.
func (s *Server) sendStatus(w http.ResponseWriter, r *http.Request) error {
	t, ended := s.receiver(r.PathValue("handle"))
	if t == nil {
		return errNobody
	}
	if ended != "" {
		s.codeEnded(w, ended)
		return nil
	}
	page := ""
	if s.cfg.LinksDomain != "" {
		if d, err := s.st.deviceWhere(`id=? AND removed=0 AND blocked=0`, t.device); err != nil {
			return err
		} else if d != nil && d.Host != "" {
			page = "https://" + d.Host + "/send"
		}
	}
	writeJSON(w, 200, map[string]any{"online": true, "page": page})
	return nil
}

func (s *Server) sendTo(w http.ResponseWriter, r *http.Request) error {
	h, action := r.PathValue("handle"), r.PathValue("action")
	if action != "hello" && action != "x" { // nothing else is sealed
		return errNotFound
	}
	t, ended := s.receiver(h)
	if t == nil {
		return errNobody
	}
	if ended != "" {
		s.codeEnded(w, ended)
		return nil
	}
	if ok, err := s.planOpen(t.account); err != nil {
		return err
	} else if !ok {
		return errNobody
	}
	ip := clientIP(r)
	key := ipBucket(ip)
	if !s.visitors.take(key, s.cfg.Limits.VisitorConns) {
		return errSlow
	}
	defer s.visitors.drop(key)
	// what the device refuses costs its account traffic too, so there is an end to that
	tries, good := key+" "+h, false
	if !s.sendLimit.allow(tries) {
		return errSlow
	}
	defer func() {
		if good {
			s.sendLimit.giveBack(tries)
		}
	}()

	rc := http.NewResponseController(w)
	_ = rc.EnableFullDuplex()
	_ = rc.SetWriteDeadline(time.Time{})
	_ = rc.SetReadDeadline(time.Now().Add(30 * time.Second))
	body, session := r.Body, ""
	if action == "hello" {
		if r.ContentLength > receive.HelloMax {
			return errBad
		}
		body = http.MaxBytesReader(w, body, receive.HelloMax)
	} else {
		var head [sessionHead]byte
		n, err := io.ReadFull(body, head[:])
		if err == nil {
			session = hex.EncodeToString(head[1:17])
		} else if err != io.EOF && err != io.ErrUnexpectedEOF {
			return errBad
		}
		body = struct {
			io.Reader
			io.Closer
		}{io.MultiReader(bytes.NewReader(head[:n]), body), body}
	}
	_ = rc.SetReadDeadline(time.Time{})
	release, ok := s.takeStream(t, &t.links, s.cfg.Limits.LinkStreams)
	if !ok {
		return fail(503, "busy", "That device is busy. Try again in a moment.")
	}
	defer release()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	in := r.Clone(ctx)
	in.Header = http.Header{"Content-Type": {"application/octet-stream"}} // no more than that is needed
	if r.Body != http.NoBody {
		in.Body = &idleBody{ReadCloser: io.NopCloser(body), rc: rc} // left open for Linger
	}
	p := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL = &url.URL{Scheme: "http", Host: net.JoinHostPort(ip, "80"), Path: "/send/" + h + "/" + action}
			pr.Out.Host = "burrow"
			if session != "" { // nothing of the body goes there until the device knows the session
				pr.Out.Header.Set(receive.SessionHeader, session)
				pr.Out.Header.Set("Expect", "100-continue")
			}
		},
		Transport: t.sends, FlushInterval: -1, ErrorLog: log.New(io.Discard, "", 0),
		ModifyResponse: func(res *http.Response) error {
			good = res.StatusCode == 200
			state := res.Header.Get(receive.StateHeader)
			if res.StatusCode == 410 {
				s.hasEnded(t, h, state)
			}
			res.Header = http.Header{"Content-Type": {"application/octet-stream"}, "Cache-Control": {"no-store"}, receive.RelayHeader: {"1"}}
			if state != "" {
				res.Header.Set(receive.StateHeader, state)
			}
			for k := range w.Header() { // the server's own security headers stand
				res.Header.Del(k)
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			s.writeErr(w, fail(502, "unreachable", "The connection to that device broke."))
		},
	}
	p.ServeHTTP(&idleWriter{ResponseWriter: w, rc: rc}, in)
	edge.Linger(w, body)
	return nil
}
