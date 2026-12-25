package broker

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"burrow/internal/edge"
	"burrow/internal/ws"

	"github.com/hashicorp/yamux"
)

// Tunnels: each device keeps one connection to the server open, and the server
// opens streams on it for the account's other devices and for visitors of the
// device's share hostname. In yamux terms the server is the client side, because
// it opens the streams. The connection is a WebSocket, which every proxy that passes on
// any kind of upgrade knows, or the plain one of the first apps.

const tunnelProto = "burrow-tunnel/1"

type tunnel struct {
	device, account string
	sess            *yamux.Session
	cloudflare      bool // it leads through Cloudflare
	api, links      atomic.Int32
	m               *meter
	tr, sends       *http.Transport // for other devices, and for senders with a code
	closeOnce       sync.Once
	handles         []string          // of codes for sending to this device; tunnels.mu guards these two
	ended           map[string]string // those of them that ended, and why
}

func (t *tunnel) close() {
	t.closeOnce.Do(func() {
		_ = t.sess.Close()
		t.tr.CloseIdleConnections()
	})
}

type tunnels struct {
	mu     sync.Mutex
	m      map[string]*tunnel // by device
	codes  map[string]*tunnel // by handle
	closed bool
	total  counts // streams per account
}

func (t *tunnels) get(device string) *tunnel {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.m[device]
}

func (t *tunnels) put(n *tunnel) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return false
	}
	if t.m == nil {
		t.m = map[string]*tunnel{}
	}
	if old := t.m[n.device]; old != nil {
		t.lead(n, old.handles) // until the device says them again
		go old.close()
	}
	t.m[n.device] = n
	return true
}

// lead makes the handles hs, and no others, lead to n. One that leads to another device
// already stays there: whoever has only seen a handle can't take it over.
func (t *tunnels) lead(n *tunnel, hs []string) {
	if t.codes == nil {
		t.codes = map[string]*tunnel{}
	}
	for _, h := range n.handles {
		if t.codes[h] == n {
			delete(t.codes, h)
		}
	}
	n.handles, n.ended = nil, nil
	for _, h := range hs {
		if o := t.codes[h]; o == nil || o.device == n.device {
			t.codes[h] = n
			n.handles = append(n.handles, h)
		}
	}
}

func (t *tunnels) remove(n *tunnel) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.lead(n, nil)
	if t.m[n.device] == n {
		delete(t.m, n.device)
	}
}

func (t *tunnels) close(device string) {
	if n := t.get(device); n != nil {
		t.remove(n)
		n.close()
	}
}

func (t *tunnels) all() []*tunnel {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]*tunnel, 0, len(t.m))
	for _, n := range t.m {
		out = append(out, n)
	}
	return out
}

func (t *tunnels) closeAll() {
	t.mu.Lock()
	t.closed = true
	t.mu.Unlock()
	for _, n := range t.all() {
		n.close()
	}
}

// buffered keeps what the HTTP server read past the request.
type buffered struct {
	net.Conn
	r io.Reader
}

func (b buffered) Read(p []byte) (int, error) { return b.r.Read(p) }

// gated holds the tunnel's own bytes back until the answer to the request is out, so
// the tunnel can be in use from the moment the device sees that answer.
type gated struct {
	net.Conn
	ready chan struct{}
}

func (g gated) Write(p []byte) (int, error) {
	<-g.ready
	return g.Conn.Write(p)
}

func (s *Server) openTunnel(c *call) error {
	key, web := ws.Offered(c.r)
	if !web && (!ws.Has(c.r.Header, "Connection", "upgrade") || !ws.Has(c.r.Header, "Upgrade", tunnelProto) || c.r.ProtoMajor != 1) {
		c.w.Header().Set("Upgrade", "websocket, "+tunnelProto)
		c.w.Header().Set("Sec-WebSocket-Version", "13")
		return fail(426, "upgrade", "This address only opens tunnels, over HTTP/1.1.")
	}
	if ok, err := s.planOpen(c.dev.Account); err != nil {
		return err
	} else if !ok {
		return errPlanEnded
	}
	m, err := s.meter(c.dev.Account)
	if err != nil {
		return err
	}
	conn, rw, err := http.NewResponseController(c.w).Hijack()
	if err != nil {
		return err
	}
	_ = conn.SetDeadline(time.Time{})
	cfg := yamux.DefaultConfig()
	// What may be under way at once caps one download on a long line: at 80 ms, 1 MB is
	// 50 Mbit/s. It is also what a slow reader makes the server hold, so the public service,
	// with many people, stays at that.
	cfg.MaxStreamWindowSize = 1 << 20
	if s.cfg.Stripe == nil {
		cfg.MaxStreamWindowSize = 4 << 20
	}
	cfg.KeepAliveInterval = 25 * time.Second
	cfg.ConnectionWriteTimeout = 30 * time.Second // a slow line is not a dead one
	cfg.StreamOpenTimeout = 30 * time.Second
	cfg.StreamCloseTimeout = 30 * time.Second
	cfg.LogOutput = io.Discard
	ready := make(chan struct{})
	answer := "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: " + tunnelProto + "\r\n\r\n"
	var line net.Conn = gated{buffered{conn, rw.Reader}, ready}
	if web {
		answer, line = ws.Switch(key), ws.New(line, false)
	}
	sess, err := yamux.Client(line, cfg)
	if err != nil {
		conn.Close()
		return nil
	}
	t := &tunnel{device: c.id, account: c.dev.Account, sess: sess, m: m, cloudflare: edge.Behind(c.r)}
	t.tr = &http.Transport{
		DisableCompression: true, DisableKeepAlives: true,
		ResponseHeaderTimeout: 2 * time.Minute, ExpectContinueTimeout: time.Second,
		DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
			from, _, _ := strings.Cut(addr, ".")
			return t.open("api", from)
		},
	}
	t.sends = t.tr.Clone()
	t.sends.ExpectContinueTimeout = 2 * time.Minute // see sendTo
	t.sends.DialContext = func(ctx context.Context, _, addr string) (net.Conn, error) {
		from, _, _ := net.SplitHostPort(addr)
		return t.open("send", from)
	}
	was := s.online(c.id)
	if !s.tunnels.put(t) {
		close(ready)
		t.close()
		return nil
	}
	_ = conn.SetWriteDeadline(time.Now().Add(15 * time.Second))
	_, err = io.WriteString(conn, answer)
	_ = conn.SetWriteDeadline(time.Time{})
	if err != nil {
		conn.Close()
	}
	close(ready)
	defer func() {
		s.tunnels.remove(t)
		t.close()
		s.touch(t.device)
		if !s.online(t.device) {
			s.hub.fire(t.account, "presence")
		}
	}()
	// removed or unpaid between the check and now: whoever closes tunnels has already
	// been, so look again
	if s.stillOn(t.account, t.device) != nil {
		return nil
	}
	if !was {
		s.hub.fire(t.account, "presence")
	}
	for { // a device never opens streams; refuse any that come, and notice the end
		st, err := sess.Accept()
		if err != nil {
			return nil
		}
		st.Close()
	}
}

// open starts a stream to the device and says what it is for.
func (t *tunnel) open(kind, from string) (net.Conn, error) {
	st, err := t.sess.Open()
	if err != nil {
		return nil, err
	}
	b, _ := json.Marshal(map[string]string{"kind": kind, "from": from})
	_ = st.SetWriteDeadline(time.Now().Add(15 * time.Second))
	if _, err := st.Write(append(b, '\n')); err != nil {
		st.Close()
		return nil, err
	}
	_ = st.SetWriteDeadline(time.Time{})
	return &metered{Conn: st, m: t.m, quit: t.sess.CloseChan()}, nil
}

// metered counts a stream's bytes and makes it wait when the account is over its limit.
type metered struct {
	net.Conn
	m    *meter
	quit <-chan struct{}
}

func (c *metered) Read(p []byte) (int, error) {
	if len(p) > 32<<10 && c.m.slowed() {
		p = p[:32<<10] // waits stay short, and streams take turns
	}
	n, err := c.Conn.Read(p)
	c.wait(n)
	return n, err
}

func (c *metered) Write(p []byte) (int, error) {
	done := 0
	for len(p) > 0 {
		part := p[:min(len(p), 32<<10)]
		n, err := c.Conn.Write(part)
		done += n
		c.wait(n)
		if err != nil {
			return done, err
		}
		p = p[n:]
	}
	return done, nil
}

func (c *metered) wait(n int) {
	if n == 0 {
		return
	}
	if d := c.m.add(int64(n)); d > 0 {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-t.C:
		case <-c.quit:
		}
	}
}

func (s *Server) meter(acct string) (*meter, error) {
	s.metersMu.Lock()
	defer s.metersMu.Unlock()
	if m := s.meters[acct]; m != nil {
		return m, nil
	}
	mo := month(s.now())
	var used int64
	if err := s.st.db.QueryRow(`SELECT coalesce(sum(bytes),0) FROM usage WHERE account=? AND month=?`, acct, mo).Scan(&used); err != nil {
		return nil, err
	}
	m := &meter{month: mo, saved: used, limit: s.cfg.Limits.MonthlyRelay, rate: s.cfg.Limits.SlowRate, now: s.cfg.Now}
	s.meters[acct] = m
	return m, nil
}

// takeStream holds one of the device's and the account's places for a stream.
func (s *Server) takeStream(t *tunnel, n *atomic.Int32, limit int) (release func(), ok bool) {
	if n.Add(1) > int32(limit) {
		n.Add(-1)
		return nil, false
	}
	if !s.tunnels.total.take(t.account, s.cfg.Limits.AccountStreams) {
		n.Add(-1)
		return nil, false
	}
	return func() {
		n.Add(-1)
		s.tunnels.total.drop(t.account)
	}, true
}

const relayIdle = 5 * time.Minute

// relays holds the requests being relayed, so a removed device's are cut off too.
type relays struct {
	mu sync.Mutex
	m  map[*context.CancelFunc][2]string // device, account
}

func (r *relays) add(device, acct string, cancel *context.CancelFunc) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.m == nil {
		r.m = map[*context.CancelFunc][2]string{}
	}
	r.m[cancel] = [2]string{device, acct}
}

func (r *relays) remove(cancel *context.CancelFunc) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.m, cancel)
}

// end cancels what a device, or with "" a whole account, has under way.
func (r *relays) end(device, acct string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for c, who := range r.m {
		if who[1] == acct && (device == "" || who[0] == device) {
			(*c)()
		}
	}
}

// relay passes a request for the phone channel to another device of the same
// account. The bodies are encrypted between the two devices, so there is nothing
// to see and nothing is written down.
func (s *Server) relay(w http.ResponseWriter, r *http.Request) error {
	target := r.PathValue("device")
	rest := strings.TrimPrefix(r.URL.Path, "/r/"+target)
	// RawPath is only set for odd escapes, which could read differently at the far end
	if r.URL.RawPath != "" || (rest != "/api/d" && !strings.HasPrefix(rest, "/api/d/")) {
		return errNotFound
	}
	h, err := s.header(r)
	if err != nil {
		return err
	}
	c := &call{w: w, r: r, id: h.ID}
	if err := s.identify(c, h, true); err != nil {
		return err
	}
	if !s.relayLimit.allow(c.id) && !s.isHost(c.dev) {
		return errSlow
	}
	if err := c.require(listed); err != nil {
		return err
	}
	if !c.roster.Has(target) {
		return fail(404, "no_device", "There is no such device on this account.")
	}
	if ok, err := s.planOpen(c.dev.Account); err != nil {
		return err
	} else if !ok {
		return errPlanEnded
	}
	t := s.tunnels.get(target)
	if t == nil || t.account != c.dev.Account {
		return fail(503, "offline", "That device is offline.")
	}
	release, ok := s.takeStream(t, &t.api, s.cfg.Limits.APIStreams)
	if !ok {
		return fail(503, "busy", "That device is busy. Try again in a moment.")
	}
	defer release()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	s.relays.add(c.id, t.account, &cancel)
	defer s.relays.remove(&cancel)
	// removed while this was being checked: cutOff didn't see it, so look again
	if err := s.stillOn(t.account, c.id); err != nil {
		return err
	}

	// Neither side is hurried, but a connection where nothing moves is dropped.
	rc := http.NewResponseController(w)
	_ = rc.EnableFullDuplex() // answers may start before the upload ends; HTTP/2 always can
	_ = rc.SetReadDeadline(time.Time{})
	_ = rc.SetWriteDeadline(time.Time{})
	in := r.Clone(ctx)
	for _, k := range []string{"Authorization", "Cookie", "Upgrade", "Expect", "X-Forwarded-For", "X-Forwarded-Proto", "X-Forwarded-Host", "X-Real-Ip", "Forwarded",
		"Cf-Connecting-Ip", "Cf-Connecting-Ipv6", "Cf-Pseudo-Ipv4", "Cf-Ipcountry", "True-Client-Ip"} {
		in.Header.Del(k)
	}
	if in.Body != nil && in.Body != http.NoBody {
		in.Body = &idleBody{ReadCloser: io.NopCloser(in.Body), rc: rc} // left open for Linger
	}
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	p := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme, pr.Out.URL.Host = "http", c.id+".burrow"
			pr.Out.URL.Path, pr.Out.URL.RawPath = rest, ""
			pr.Out.Host = "burrow"
		},
		Transport: t.tr, FlushInterval: -1, ErrorLog: log.New(io.Discard, "", 0),
		ModifyResponse: func(res *http.Response) error {
			// this is the server's own origin: nothing a device sends may act as one of its pages
			res.Header.Del("Set-Cookie")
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
	edge.Linger(w, r.Body)
	return nil
}

// idleBody and idleWriter move the deadline forward whenever bytes move.
type idleBody struct {
	io.ReadCloser
	rc   *http.ResponseController
	mu   sync.Mutex
	done bool
}

// deadline does nothing once the body has ended or was closed. The transport may still
// read when the request is over, and the controller of one that is over panics (HTTP/2).
func (b *idleBody) deadline(t time.Time, last bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.done {
		_ = b.rc.SetReadDeadline(t)
		b.done = last
	}
}

func (b *idleBody) Read(p []byte) (int, error) {
	b.deadline(time.Now().Add(relayIdle), false)
	n, err := b.ReadCloser.Read(p)
	if err != nil {
		b.deadline(time.Time{}, true) // the server keeps reading to notice a hangup; that has no deadline
	}
	return n, err
}

func (b *idleBody) Close() error {
	b.mu.Lock()
	b.done = true
	b.mu.Unlock()
	return b.ReadCloser.Close()
}

type idleWriter struct {
	http.ResponseWriter
	rc *http.ResponseController
}

func (w *idleWriter) Write(p []byte) (int, error) {
	_ = w.rc.SetWriteDeadline(time.Now().Add(relayIdle))
	return w.ResponseWriter.Write(p)
}

func (w *idleWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// linkStatus tells the page behind a share link whether the device is there.
func (s *Server) linkStatus(w http.ResponseWriter, r *http.Request) error {
	d, err := s.byHost(r.URL.Query().Get("host"))
	if err != nil {
		return err
	}
	if d == nil {
		return fail(404, "no_host", "No device has that address.")
	}
	open, err := s.planOpen(d.Account)
	if err != nil {
		return err
	}
	on := open && s.tunnels.get(d.ID) != nil
	seen := s.lastSeen(d)
	if on {
		seen = s.unix()
	}
	writeJSON(w, 200, map[string]any{"online": on, "last_seen": seen, "kind": d.Kind})
	return nil
}

// byHost finds the device behind a share hostname, if it is still on its account.
func (s *Server) byHost(host string) (*device, error) {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if s.cfg.LinksDomain == "" || !strings.HasSuffix(host, "."+s.cfg.LinksDomain) || len(host) > 253 {
		return nil, nil
	}
	d, err := s.st.deviceWhere(`host=? AND removed=0 AND blocked=0`, host)
	if err != nil || d == nil {
		return nil, err
	}
	r, err := s.roster(d.Account)
	if err != nil || r == nil || !r.Has(d.ID) {
		return nil, err
	}
	return d, nil
}

// passthrough joins a visitor to the device behind host. TLS is between those two.
func (s *Server) passthrough(visitor net.Conn, hello []byte, host string) {
	defer visitor.Close()
	d, err := s.byHost(host)
	if err != nil || d == nil {
		return
	}
	if ok, err := s.planOpen(d.Account); err != nil || !ok {
		return
	}
	t := s.tunnels.get(d.ID)
	if t == nil {
		return
	}
	ip := connIP(visitor)
	key := ipBucket(ip)
	if !s.visitors.take(key, s.cfg.Limits.VisitorConns) {
		return
	}
	defer s.visitors.drop(key)
	release, ok := s.takeStream(t, &t.links, s.cfg.Limits.LinkStreams)
	if !ok {
		return
	}
	defer release()
	st, err := t.open("tls", ip)
	if err != nil {
		return
	}
	defer st.Close()
	_ = st.SetWriteDeadline(time.Now().Add(15 * time.Second))
	if _, err := st.Write(hello); err != nil {
		return
	}
	join(visitor, st, relayIdle)
}

// join copies both ways until both are done, or nothing has moved for idle.
func join(a, b net.Conn, idle time.Duration) {
	var last atomic.Int64
	last.Store(time.Now().UnixNano())
	cp := func(dst, src net.Conn) {
		buf := make([]byte, 32<<10)
		for {
			_ = src.SetReadDeadline(time.Now().Add(idle))
			n, err := src.Read(buf)
			if n > 0 {
				last.Store(time.Now().UnixNano())
				_ = dst.SetWriteDeadline(time.Now().Add(idle))
				if _, werr := dst.Write(buf[:n]); werr != nil {
					break
				}
				last.Store(time.Now().UnixNano())
			}
			if err != nil {
				var ne net.Error
				if errors.As(err, &ne) && ne.Timeout() && time.Since(time.Unix(0, last.Load())) < idle {
					continue // the other direction is busy
				}
				if errors.Is(err, io.EOF) { // done sending, maybe still listening
					if h, ok := dst.(interface{ CloseWrite() error }); ok {
						_ = h.CloseWrite()
						return
					}
				}
				break
			}
		}
		a.Close()
		b.Close()
	}
	done := make(chan struct{}, 2)
	go func() { cp(b, a); done <- struct{}{} }()
	go func() { cp(a, b); done <- struct{}{} }()
	<-done
	select { // half closed: the rest gets a minute, which no TLS client needs
	case <-done:
	case <-time.After(time.Minute):
		a.Close()
		b.Close()
		<-done
	}
}

// CloseWrite: closing a yamux stream only ends this side of it.
func (c *metered) CloseWrite() error { return c.Conn.Close() }

// Close also ends a read that is waiting: yamux alone would leave it waiting for the
// other side, and with it a relayed request that was meant to be cut off.
func (c *metered) Close() error {
	err := c.Conn.Close()
	_ = c.Conn.SetReadDeadline(time.Unix(1, 0))
	return err
}

func connIP(c net.Conn) string {
	host, _, err := net.SplitHostPort(c.RemoteAddr().String())
	if err != nil {
		return ""
	}
	return host
}
