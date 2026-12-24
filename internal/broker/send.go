package broker

import (
	"context"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"time"
)

// Sending to a device without an account: someone has a code the owner of the device
// gave them (internal/receive). Of the code the server only knows a handle, which the
// device tells it while it is connected, and it passes on what is sealed between the two
// ends. The traffic is the receiving account's, with its monthly limit, and takes the
// places visitors of share links have, so nobody gets to use the server for free.

const maxHandles = 200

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
	s.tunnels.mu.Lock()
	defer s.tunnels.mu.Unlock()
	t := s.tunnels.m[c.id]
	if t == nil {
		return fail(409, "no_tunnel", "This device isn't connected.")
	}
	s.tunnels.lead(t, in.Handles)
	return c.json(map[string]bool{"ok": true})
}

var errNobody = fail(404, "nobody", "Nobody is receiving with this code right now. The other computer is off, asleep or offline, or the code was turned off.")

func (s *Server) receiver(handle string) *tunnel {
	s.tunnels.mu.Lock()
	defer s.tunnels.mu.Unlock()
	return s.tunnels.codes[handle]
}

// sendStatus tells the page behind a link whether the device is there, and where a
// browser can send to it: on the device's share hostname, if it has one.
func (s *Server) sendStatus(w http.ResponseWriter, r *http.Request) error {
	t := s.receiver(r.PathValue("handle"))
	if t == nil {
		return errNobody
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
	t := s.receiver(h)
	if t == nil {
		return errNobody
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
	release, ok := s.takeStream(t, &t.links, s.cfg.Limits.LinkStreams)
	if !ok {
		return fail(503, "busy", "That device is busy. Try again in a moment.")
	}
	defer release()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	rc := http.NewResponseController(w)
	_ = rc.EnableFullDuplex()
	_ = rc.SetReadDeadline(time.Time{})
	_ = rc.SetWriteDeadline(time.Time{})
	in := r.Clone(ctx)
	in.Header = http.Header{"Content-Type": {"application/octet-stream"}} // no more than that is needed
	if in.Body != nil && in.Body != http.NoBody {
		in.Body = &idleBody{ReadCloser: in.Body, rc: rc}
	}
	p := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL = &url.URL{Scheme: "http", Host: net.JoinHostPort(ip, "80"), Path: "/send/" + h + "/" + action}
			pr.Out.Host = "burrow"
		},
		Transport: t.sends, FlushInterval: -1, ErrorLog: log.New(io.Discard, "", 0),
		ModifyResponse: func(res *http.Response) error {
			state := res.Header.Get("X-Burrow-Code-State")
			res.Header = http.Header{"Content-Type": {"application/octet-stream"}, "Cache-Control": {"no-store"}, "X-Burrow-Relay": {"1"}}
			if state != "" {
				res.Header.Set("X-Burrow-Code-State", state)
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
	return nil
}
