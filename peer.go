package main

// Reaching another device of the account: the client end of the device channel, and
// the choice of path. On the same network it goes straight there; otherwise through
// tethersys when both have it, otherwise through the Connect relay. Whichever path
// it is, the channel inside is the same and nobody on the way can read it.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"burrow/internal/account"
	"burrow/internal/channel"
)

const (
	linkHome   = "home"
	linkDirect = "direct"
	linkRelay  = "relay"

	lanDial      = 1500 * time.Millisecond
	upgradeEvery = time.Minute // while relayed, how often to look for a shorter path
)

var (
	errPeerOffline = errors.New("that device is asleep, off or not connected")
	errPeerGone    = errors.New("that device isn't on this account")
	errFork        = errors.New("that device has a different device list; one of the two was shown a false one")
)

// peerRoute is one way to a device.
type peerRoute struct {
	kind string
	base string // https://host:port, or the relay's https://server/r/<id>
	hc   *http.Client
}

type peerSession struct {
	sid, key []byte
	mu       sync.Mutex
	msg      uint64
	expires  time.Time
}

func (s *peerSession) channel() *channel.Session { return &channel.Session{ID: s.sid, Key: s.key} }

func (s *peerSession) next() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.msg++
	return s.msg
}

type peer struct {
	c  *acct
	id string

	setup sync.Mutex // one handshake at a time
	mu    sync.Mutex
	devID []byte
	dk    []byte
	sess  *peerSession
	route *peerRoute
	since time.Time // when route was chosen
	upgr  bool
	dead  bool
	oldUp atomic.Bool // see upWire.old

	even      sync.Mutex // one exchange of lists at a time; requests wait for it
	theirs    int        // length of the other device's list when it differs from ours, else 0
	theirHead string
}

func (c *acct) peer(id string) (*peer, error) {
	r, me, ok := c.ready()
	if !ok || !r.Has(id) || id == me.ID() {
		return nil, errPeerGone
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	p := c.peers[id]
	if p == nil {
		p = &peer{c: c, id: id}
		c.peers[id] = p
	}
	return p, nil
}

func (p *peer) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.dead, p.sess, p.dk = true, nil, nil
	if p.route != nil {
		p.route.hc.CloseIdleConnections()
		p.route = nil
	}
}

func (p *peer) link() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.route == nil {
		return ""
	}
	return p.route.kind
}

// pinned accepts exactly the certificates whose SHA-256 the device published in its
// sealed note.
func pinned(pins []string) *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS13, InsecureSkipVerify: true, VerifyConnection: func(cs tls.ConnectionState) error { // #nosec: replaced by the pin
		if len(cs.PeerCertificates) > 0 {
			sum := sha256.Sum256(cs.PeerCertificates[0].Raw)
			if slices.Contains(pins, base64.RawURLEncoding.EncodeToString(sum[:])) {
				return nil
			}
		}
		return errors.New("not the device we're looking for")
	}}
}

func directClient(pins []string) *http.Client {
	d := &net.Dialer{Timeout: lanDial, KeepAlive: 15 * time.Second}
	return &http.Client{Transport: &http.Transport{DialContext: d.DialContext, TLSClientConfig: pinned(pins), TLSHandshakeTimeout: 3 * time.Second,
		MaxIdleConnsPerHost: 32, IdleConnTimeout: 90 * time.Second, ResponseHeaderTimeout: 2 * time.Minute, WriteBufferSize: 64 << 10, ReadBufferSize: 64 << 10}}
}

// knock connects to every address at once and returns the first that shows the
// device's own certificate. Nothing is sent, so trying a home address on someone
// else's network gives nothing away.
func knock(ctx context.Context, addrs, pins []string) string {
	ctx, cancel := context.WithTimeout(ctx, lanDial)
	defer cancel()
	got := make(chan string, len(addrs))
	n := 0
	for _, a := range addrs {
		u, err := url.Parse(a)
		if err != nil || u.Scheme != "https" || u.Host == "" {
			continue
		}
		host := u.Host
		if u.Port() == "" {
			host = net.JoinHostPort(u.Hostname(), "443")
		}
		n++
		go func() {
			d := tls.Dialer{Config: pinned(pins)}
			conn, err := d.DialContext(ctx, "tcp", host)
			if err != nil {
				got <- ""
				return
			}
			conn.Close()
			got <- "https://" + host
		}()
	}
	for range n {
		if a := <-got; a != "" {
			return a
		}
	}
	return ""
}

// find picks a path. deviceless answers (nobody home, relay says offline) are errors.
func (p *peer) find(ctx context.Context) (*peerRoute, error) {
	c := p.c
	c.mu.Lock()
	d := c.devices[p.id]
	var pr presence
	known := d != nil
	if known {
		pr = d.P
	}
	online, serverUp := known && d.Online, c.online
	c.mu.Unlock()
	if len(pr.LAN) > 0 && len(pr.Pins) > 0 {
		if base := knock(ctx, pr.LAN, pr.Pins); base != "" {
			return &peerRoute{linkHome, base, directClient(pr.Pins)}, nil
		}
	}
	if pr.Tether != "" && len(pr.Pins) > 0 {
		if base := c.a.tether.forward(ctx, pr.Tether); base != "" {
			if b := knock(ctx, []string{base}, pr.Pins); b != "" {
				return &peerRoute{linkDirect, b, directClient(pr.Pins)}, nil
			}
		}
	}
	if serverUp && !online {
		return nil, errPeerOffline
	}
	if !serverUp {
		c.hurry()
		return nil, errPeerOffline
	}
	srv := c.serverFor(nil)
	if srv == "" {
		return nil, errPeerGone
	}
	hc := relayClient
	if c.tr != nil {
		hc = &http.Client{CheckRedirect: relayClient.CheckRedirect, Transport: c.tr}
	}
	return &peerRoute{linkRelay, srv + "/r/" + p.id, hc}, nil
}

var relayClient = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, DialContext: (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 15 * time.Second}).DialContext, TLSNextProto: map[string]func(string, *tls.Conn) http.RoundTripper{}, // one request per connection at a time: full speed, no shared window
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13}, MaxIdleConnsPerHost: 32, IdleConnTimeout: 90 * time.Second, ResponseHeaderTimeout: 2 * time.Minute,
		TLSHandshakeTimeout: 10 * time.Second, WriteBufferSize: 64 << 10, ReadBufferSize: 64 << 10},
}

// post sends bytes to one of the channel's endpoints along route.
func (p *peer) post(ctx context.Context, rt *peerRoute, path string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, "POST", rt.base+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	if rt.kind == linkRelay {
		_, me, ok := p.c.ready()
		if !ok {
			return nil, errPeerGone
		}
		me.SignRequest(req, nil, true)
	}
	return rt.hc.Do(req)
}

func (p *peer) postBytes(ctx context.Context, rt *peerRoute) func(string, []byte) (int, []byte, error) {
	return func(path string, body []byte) (int, []byte, error) {
		resp, err := p.post(ctx, rt, path, bytes.NewReader(body))
		if err != nil {
			return 0, nil, err
		}
		defer resp.Body.Close()
		b, err := readAllLimited(resp.Body, 1<<20)
		return resp.StatusCode, b, err
	}
}

// session returns a route and a session, making what is missing.
func (p *peer) session(ctx context.Context) (*peerRoute, *peerSession, error) {
	p.setup.Lock()
	defer p.setup.Unlock()
	p.mu.Lock()
	rt, s, dk, devID, dead := p.route, p.sess, p.dk, p.devID, p.dead
	p.mu.Unlock()
	if dead {
		return nil, nil, errPeerGone
	}
	if rt != nil && s != nil && time.Now().Before(s.expires) {
		p.maybeUpgrade(rt)
		return rt, s, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if rt == nil {
		var err error
		if rt, err = p.find(ctx); err != nil {
			return nil, nil, err
		}
		p.mu.Lock()
		p.route, p.since = rt, time.Now()
		p.mu.Unlock()
		defer p.c.changed()
	}
	for try := 0; ; try++ {
		if dk == nil {
			r, me, ok := p.c.ready()
			m, listed := account.Member{}, false
			if ok {
				m, listed = r.Devices[p.id]
			}
			if !listed {
				return nil, nil, errPeerGone
			}
			var info peerInfo
			var code int
			var err error
			devID, dk, info, code, err = enrollWith(me, p.id, m.Public, p.postBytes(ctx, rt))
			if err != nil || code != 200 {
				return nil, nil, p.broke(rt, err, code)
			}
			if err := p.compare(ctx, info); err != nil {
				return nil, nil, err
			}
			p.mu.Lock()
			p.dk, p.devID = dk, devID
			p.mu.Unlock()
		}
		s, info, code, err := hello(devID, dk, p.postBytes(ctx, rt))
		if code == 401 && try == 0 { // it forgot us: set the key up again
			dk = nil
			continue
		}
		if err != nil || code != 200 {
			return nil, nil, p.broke(rt, err, code)
		}
		if err := p.compare(ctx, info); err != nil {
			return nil, nil, err
		}
		p.mu.Lock()
		p.sess = s
		p.mu.Unlock()
		return rt, s, nil
	}
}

// offlineBy is errPeerOffline to people, and keeps the reason for the log.
func offlineBy(why error) error { return &peerOffline{why} }

type peerOffline struct{ why error }

func (e *peerOffline) Error() string        { return errPeerOffline.Error() }
func (e *peerOffline) Is(target error) bool { return target == errPeerOffline }

func (p *peer) failed(err error, code int) error {
	p.mu.Lock()
	rt := p.route
	p.mu.Unlock()
	return p.broke(rt, err, code)
}

// broke forgets the route, so the next try looks for a new one. Of several requests
// that break together only the first does: by the second there may be a new one.
func (p *peer) broke(rt *peerRoute, err error, code int) error {
	p.mu.Lock()
	if p.route == rt {
		p.route, p.sess = nil, nil
	}
	p.mu.Unlock()
	p.c.changed()
	switch {
	case errors.Is(err, errChAuth):
		return errors.New("what answered isn't that device, so nothing was sent")
	case err != nil:
		return offlineBy(err)
	case code == 401 || code == 403 || code == 404:
		return errPeerGone
	case code == 402:
		return errors.New("your plan has ended: devices still reach each other on the same network")
	case code == 429:
		return errors.New("too many attempts; wait a few minutes")
	case code >= 500:
		return offlineBy(fmt.Errorf("it answered %d", code))
	}
	return fmt.Errorf("that device answered with error %d", code)
}

// compare checks that the other device was shown the same list as this one. If one of
// the two has more of it, the next request brings the other up to date first.
func (p *peer) compare(ctx context.Context, info peerInfo) error {
	r, _, ok := p.c.ready()
	seq, head := info.Roster.Seq, info.Roster.Head
	if !ok || seq < 1 {
		return nil
	}
	n, _ := r.Head()
	if seq > n {
		_ = p.c.refresh(ctx)
		if r, _, ok = p.c.ready(); !ok || !r.Has(p.id) {
			return errPeerGone
		}
		n, _ = r.Head()
	}
	if seq <= n && !r.Contains(seq, head) {
		return p.forked()
	}
	if seq <= n {
		p.c.setFork(p.id, false)
	}
	p.mu.Lock()
	p.theirs = 0
	if seq != n {
		p.theirs, p.theirHead = seq, head
	}
	p.mu.Unlock()
	return nil
}

// forked: the two lists contradict each other. Without its session every request
// begins by comparing them again, so none gets through until they agree.
func (p *peer) forked() error {
	p.mu.Lock()
	p.sess = nil
	p.mu.Unlock()
	p.c.setFork(p.id, true)
	return errFork
}

// evenOut exchanges what one of the two lists is missing, over the channel itself.
// While the other one is ahead nothing else goes through: what is missing here may be a
// removal. Trouble on the way there is only that, and the next request tries again.
func (p *peer) evenOut(ctx context.Context) error {
	p.even.Lock()
	defer p.even.Unlock()
	p.mu.Lock()
	seq, head := p.theirs, p.theirHead
	p.mu.Unlock()
	if seq == 0 {
		return nil
	}
	r, _, ok := p.c.ready()
	if !ok {
		return errPeerGone
	}
	n, _ := r.Head()
	if seq > n {
		var got struct{ Entries []account.Entry }
		err := p.jsonAs(ctx, false, "GET", "/api/device/roster?after="+strconv.Itoa(n), nil, &got)
		var es *errStatus
		switch {
		case errors.As(err, &es) && es.Status < 500 && es.Status != 429:
			return errPeerGone // it doesn't list this device
		case err != nil && ctx.Err() != nil:
			return ctx.Err()
		case errors.Is(err, errFork), errors.Is(err, errPeerGone):
			return err
		case err != nil:
			return errPeerOffline
		}
		err = p.c.takeIn(n, got.Entries)
		if r, _, ok = p.c.ready(); !ok || !r.Has(p.id) {
			return errPeerGone
		}
		if err != nil {
			return p.forked()
		}
		n, _ = r.Head()
	}
	if !r.Contains(seq, head) {
		return p.forked()
	}
	p.c.setFork(p.id, false)
	if seq < n { // a courtesy to them; nothing here depends on it
		cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if err := p.jsonAs(cctx, false, "POST", "/api/device/roster", map[string]any{"after": seq, "entries": r.Entries[seq:]}, nil); err != nil {
			var es *errStatus
			if !errors.As(err, &es) || es.Status >= 500 {
				return nil // didn't arrive: the next request tells them
			}
		}
	}
	p.mu.Lock()
	if p.theirs == seq { // unless a new session has seen a longer one by now
		p.theirs = 0
	}
	p.mu.Unlock()
	return nil
}

// maybeUpgrade looks for a shorter path now and then while relayed.
func (p *peer) maybeUpgrade(rt *peerRoute) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if rt.kind == linkHome || p.upgr || time.Since(p.since) < upgradeEvery {
		return
	}
	p.upgr = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		better, err := p.find(ctx)
		p.mu.Lock()
		p.upgr, p.since = false, time.Now()
		if err == nil && !p.dead && p.route == rt && better.kind != rt.kind {
			p.route = better // the session goes on: it doesn't depend on the path
		}
		p.mu.Unlock()
		p.c.changed()
	}()
}

func hello(devID, dk []byte, post func(string, []byte) (int, []byte, error)) (*peerSession, peerInfo, int, error) {
	var info peerInfo
	s, code, err := channel.Hello(devID, dk, func(b []byte) (int, []byte, error) { return post("/api/d/hello", b) })
	if s == nil {
		return nil, info, code, err
	}
	_ = json.Unmarshal(s.Payload, &info)
	// our own clock, a little early: the server says when, but clocks differ
	return &peerSession{sid: s.ID, key: s.Key, expires: time.Now().Add(devSessionTTL - 5*time.Minute)}, info, code, nil
}

// peerResp is a reply from a device.
type peerResp struct {
	Status int
	Header map[string]string
	Body   io.ReadCloser
}

type errStatus struct {
	Status int
	Msg    string
}

func (e *errStatus) Error() string { return e.Msg }

// do sends one request (one of deviceRoutes) and returns the reply as it streams
// in. A body can be sent only once, so a request that has one isn't repeated after
// it started; those without are tried again on a fresh path or session.
func (p *peer) do(ctx context.Context, method, uri string, hdr map[string]string, body io.Reader, length int64) (*peerResp, error) {
	return p.doAs(ctx, true, method, uri, hdr, body, length)
}

// doAs is do; even is false for the requests that exchange the lists themselves.
func (p *peer) doAs(ctx context.Context, even bool, method, uri string, hdr map[string]string, body io.Reader, length int64) (*peerResp, error) {
	for try := 0; ; try++ {
		rt, s, err := p.session(ctx)
		if err == nil && even {
			err = p.evenOut(ctx)
		}
		if err != nil {
			return nil, err
		}
		no := s.next()
		sent := &countReader{r: body}
		var write func(io.Writer) error
		if body != nil {
			write = func(w io.Writer) error { _, err := io.Copy(w, sent); return err }
		}
		pr, pw := io.Pipe()
		go func() {
			_ = pw.CloseWithError(s.channel().Request(pw, no, innerReq{Method: method, URL: uri, Header: hdr, Length: &length}, write))
		}()
		resp, err := p.post(ctx, rt, "/api/d", pr)
		again := try < 2 && (body == nil || sent.count() == 0) && ctx.Err() == nil
		if err != nil {
			_ = pr.CloseWithError(err)
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			e := p.broke(rt, err, 0)
			if again {
				continue
			}
			return nil, e
		}
		if resp.StatusCode != 200 {
			b, _ := readAllLimited(resp.Body, 4096)
			resp.Body.Close()
			_ = pr.CloseWithError(io.ErrClosedPipe)
			if resp.StatusCode == http.StatusTooManyRequests && rt.kind == linkRelay { // the server's: the device and the session are fine
				if (body == nil || rewind(body, sent)) && sleep(ctx, time.Second+rand.N(2*time.Second)) {
					try--
					continue
				}
				return nil, errRelaySlow
			}
			if resp.StatusCode == 401 && strings.Contains(string(b), "session") {
				p.mu.Lock()
				if p.sess == s {
					p.sess = nil
				}
				p.mu.Unlock()
				if again {
					continue
				}
			}
			e := p.broke(rt, nil, resp.StatusCode)
			if again && resp.StatusCode >= 500 {
				continue
			}
			return nil, e
		}
		status, header, inner, err := s.channel().Reply(resp.Body, no)
		if err != nil {
			resp.Body.Close()
			return nil, p.broke(rt, err, 0)
		}
		return &peerResp{Status: status, Header: header, Body: readCloser{inner, resp.Body}}, nil
	}
}

var errRelaySlow = errors.New("the server gets too many requests right now")

// rewind makes a body that was partly read whole again, if it can be.
func rewind(body io.Reader, sent *countReader) bool {
	if sent.count() == 0 {
		return true
	}
	s, ok := body.(io.Seeker)
	if ok {
		_, err := s.Seek(0, io.SeekStart)
		ok = err == nil
	}
	return ok
}

type readCloser struct {
	io.Reader
	io.Closer
}

type countReader struct {
	r  io.Reader
	mu sync.Mutex
	n  int64
}

func (c *countReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.mu.Lock()
	c.n += int64(n)
	c.mu.Unlock()
	return n, err
}

func (c *countReader) count() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n
}

// json sends a request with a JSON body and reads a JSON reply.
func (p *peer) json(ctx context.Context, method, uri string, in, out any) error {
	return p.jsonAs(ctx, true, method, uri, in, out)
}

func (p *peer) jsonAs(ctx context.Context, even bool, method, uri string, in, out any) error {
	var body io.Reader
	var n int64
	hdr := map[string]string{}
	if in != nil {
		b, _ := json.Marshal(in)
		body, n = bytes.NewReader(b), int64(len(b))
		hdr["Content-Type"] = "application/json"
	}
	resp, err := p.doAs(ctx, even, method, uri, hdr, body, n)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, err := readAllLimited(resp.Body, 64<<20)
	if err != nil {
		return errPeerOffline
	}
	if resp.Status < 200 || resp.Status > 299 {
		var e struct{ Error, Code string }
		_ = json.Unmarshal(b, &e)
		if resp.Status == http.StatusServiceUnavailable && e.Code == stillSaving && sleep(ctx, time.Second) {
			return p.jsonAs(ctx, even, method, uri, in, out)
		}
		return &errStatus{resp.Status, e.Error}
	}
	if out != nil {
		return json.Unmarshal(b, out)
	}
	return nil
}

func isPeerID(s string) bool {
	b, err := hex.DecodeString(s)
	return err == nil && len(b) == account.IDLen
}
