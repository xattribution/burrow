package send

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"burrow/internal/channel"
	"burrow/internal/direct"
	"burrow/internal/receive"
)

const (
	stallAfter = 30 * time.Second // nothing went out for this long: the connection is dead
	replyAfter = 4 * time.Minute  // a proxy may hold a request back until it has all of it
	knockFor   = 3 * time.Second
	lookAgain  = 5 * time.Minute // for a direct way, while there is none
)

// Links: how the files get there.
const (
	Home   = "home"   // on the same network
	Direct = "direct" // from this computer to theirs, over the internet
	Relay  = "relay"  // through the Connect server
)

// Fatal ends the whole transfer: trying again won't help until someone does something.
type Fatal struct{ Msg string }

func (e *Fatal) Error() string { return e.Msg }

// refused is an answer from the other end itself about one request.
type refused struct {
	Code int
	Msg  string
}

func (e *refused) Error() string { return e.Msg }

// httpError is an answer from something on the way, or a server that is just starting.
type httpError struct{ code int }

func (e *httpError) Error() string { return fmt.Sprintf("the server answered with error %d", e.code) }

var (
	errTooBig  = errors.New("a proxy in front of the server doesn't let requests this large through")
	errSession = errors.New("the session ended")
	errNobody  = errors.New("nobody receives with this code right now")
	errPaused  = errors.New("paused by the other side")
)

// way is one way to the device.
type way struct {
	kind string
	base string // up to and with the handle
	hc   *http.Client
	end  func()
}

func (w *way) close() {
	w.hc.CloseIdleConnections()
	if w.end != nil {
		w.end()
	}
}

// client makes requests to one device through the encrypted channel. The server's
// certificate isn't checked because it wouldn't add anything: only a device that has
// the key from the code can take part in the channel, and everything goes inside that.
type client struct {
	code  receive.Code
	conns int
	first *way        // through the server in the code, which works from anywhere
	relay atomic.Bool // that is a Connect server, which passes everything on
	cur   atomic.Pointer[way]
	lost  chan struct{} // the shortcut stopped working

	setup sync.Mutex
	sess  *channel.Session
	ends  time.Time // our clock
	msg   atomic.Uint64
	info  receive.Info
}

func transport(conns int, conf *tls.Config, dial func(ctx context.Context, network, addr string) (net.Conn, error)) *http.Transport {
	return &http.Transport{DialContext: dial, TLSClientConfig: conf,
		TLSNextProto: map[string]func(string, *tls.Conn) http.RoundTripper{}, // a connection for each stream: HTTP/2 would put all of them on one
		MaxIdleConns: conns, MaxIdleConnsPerHost: conns, IdleConnTimeout: 90 * time.Second, TLSHandshakeTimeout: 15 * time.Second,
		WriteBufferSize: 128 << 10, ReadBufferSize: 16 << 10}
}

func httpClient(t *http.Transport) *http.Client {
	return &http.Client{Transport: t, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func newClient(code receive.Code, conns int) *client {
	d := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 15 * time.Second}
	t := transport(conns, &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: true}, d.DialContext) // #nosec: see above
	t.Proxy = http.ProxyFromEnvironment
	c := &client{code: code, conns: conns, lost: make(chan struct{}, 1)}
	kind := Direct
	if u, err := url.Parse(code.Server); err == nil {
		if ip, err := netip.ParseAddr(u.Hostname()); err == nil && (ip.IsPrivate() || ip.IsLoopback()) {
			kind = Home
		}
	}
	c.first = &way{kind: kind, base: code.Server + receive.Path + "/" + code.Handle(), hc: httpClient(t)}
	c.cur.Store(c.first)
	return c
}

func (c *client) link() string {
	w := c.cur.Load()
	if w == c.first && c.relay.Load() {
		return Relay
	}
	return w.kind
}

func (c *client) close() {
	c.cur.Load().close()
	c.first.close()
}

var errStranger = &Fatal{"What answered isn't the device this code is for, so nothing was sent."}

var codeStates = map[string]string{
	"expired":     "This code has ended. Ask for a new one.",
	"revoked":     "This code was turned off. Ask for a new one.",
	"missing":     "The folder these files go to isn't there any more. Ask the person who gave you the code.",
	"unavailable": "This code doesn't work any more. Ask for a new one.",
}

// try sends one request. The body is written by write; a connection on which nothing
// moves any more is noticed and given up.
func (c *client) try(ctx context.Context, w *way, path string, length int64, write func(w io.Writer) error) (*http.Response, error) {
	outer := ctx
	ctx, cancel := context.WithCancel(ctx)
	watch := time.AfterFunc(stallAfter, cancel)
	pr, pw := io.Pipe()
	wrote := make(chan struct{})
	defer func() { <-wrote }() // what it counted is final once this returns
	defer pr.CloseWithError(io.ErrClosedPipe)
	go func() {
		defer close(wrote)
		err := write(writerFunc(func(p []byte) (int, error) {
			n, err := pw.Write(p)
			watch.Reset(stallAfter)
			return n, err
		}))
		watch.Reset(replyAfter)
		_ = pw.CloseWithError(err)
	}()
	fail := func(err error) (*http.Response, error) {
		watch.Stop()
		cancel()
		if outer.Err() == nil {
			c.broke(w)
		}
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", w.base+path, pr)
	if err != nil {
		return fail(err)
	}
	req.ContentLength = length
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("User-Agent", "burrow-send")
	resp, err := w.hc.Do(req)
	if err != nil {
		return fail(err)
	}
	resp.Body = &closer{resp.Body, func() { watch.Stop(); cancel() }}
	if resp.StatusCode == 200 {
		return resp, nil
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	switch st := resp.Header.Get(receive.StateHeader); {
	case st != "":
		if m := codeStates[st]; m != "" {
			return nil, &Fatal{m}
		}
		return nil, &Fatal{codeStates["unavailable"]}
	case resp.StatusCode == 401 && bytes.Contains(b, []byte("session")):
		return nil, errSession
	case resp.StatusCode == 401:
		return nil, &Fatal{"The code is wrong. Copy the whole code or link again."}
	case resp.StatusCode == 404 && bytes.Contains(b, []byte(`"nobody"`)):
		return nil, errNobody
	case resp.StatusCode == 404 && w == c.first:
		return nil, &Fatal{"This code doesn't work any more, or the address in it is wrong. Ask for a new one."}
	case resp.StatusCode == 413:
		return nil, errTooBig
	}
	return nil, &httpError{resp.StatusCode}
}

type writerFunc func(p []byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

type closer struct {
	io.ReadCloser
	then func()
}

func (c *closer) Close() error { c.then(); return c.ReadCloser.Close() }

// ---- shortcuts ----

// broke goes back to the way that always works when a shortcut stopped working.
func (c *client) broke(w *way) {
	if w != c.first && c.cur.CompareAndSwap(w, c.first) {
		w.close()
		select {
		case c.lost <- struct{}{}:
		default:
		}
	}
}

// shorten looks for a more direct way while the files already go through the server, and
// again when it is lost or there was none. It runs as long as the transfer.
func (c *client) shorten(ctx context.Context) {
	wait := 20 * time.Second // the first tries may just have met a busy line
	for ctx.Err() == nil {
		if w := c.find(ctx); w != nil {
			c.cur.Store(w)
			select {
			case <-c.lost: // from here at once: a laptop that moved is on another network now
				wait = 5 * time.Second
				continue
			case <-ctx.Done():
				return
			}
		}
		select {
		case <-time.After(wait):
			wait = min(wait*2, lookAgain)
		case <-ctx.Done():
		}
	}
}

func (c *client) find(ctx context.Context) *way {
	c.setup.Lock()
	in := c.info
	c.setup.Unlock()
	if w := c.knock(ctx, in.Direct, in.Pins); w != nil {
		return w
	}
	if !c.relay.Load() || len(in.Stun) == 0 { // it goes straight there already, or nobody can help
		return nil
	}
	return c.punch(ctx, in.Stun)
}

// knock tries the device's own addresses, all at once. What answers has to show the
// device's certificate, so nothing is said to anyone else who has that address here.
func (c *client) knock(ctx context.Context, addrs, pins []string) *way {
	if len(pins) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, knockFor)
	defer cancel()
	conf := &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: true, VerifyConnection: func(cs tls.ConnectionState) error { // #nosec: replaced by the pin
		if len(cs.PeerCertificates) > 0 && slices.Contains(pins, direct.Pin(cs.PeerCertificates[0].Raw)) {
			return nil
		}
		return errors.New("not the device we're looking for")
	}}
	got := make(chan string, len(addrs))
	n := 0
	for _, a := range addrs {
		u, err := url.Parse(a)
		if err != nil || u.Scheme != "https" || u.Host == "" || a == c.code.Server {
			continue
		}
		host := u.Host
		if u.Port() == "" {
			host = net.JoinHostPort(u.Hostname(), "443")
		}
		n++
		go func() {
			d := tls.Dialer{Config: conf}
			conn, err := d.DialContext(ctx, "tcp", host)
			if err != nil {
				got <- ""
				return
			}
			conn.Close()
			got <- host
		}()
	}
	for range n {
		if host := <-got; host != "" {
			d := &net.Dialer{Timeout: knockFor, KeepAlive: 10 * time.Second}
			return &way{kind: kindOf(host), base: "https://" + host + receive.Path + "/" + c.code.Handle(), hc: httpClient(transport(c.conns, conf, d.DialContext))}
		}
	}
	return nil
}

func kindOf(host string) string {
	if a, err := netip.ParseAddrPort(host); err == nil {
		if ip := a.Addr().Unmap(); ip.Is6() && !ip.IsPrivate() && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() {
			return Direct
		}
	}
	return Home
}

func (c *client) punch(ctx context.Context, stun []string) *way {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	s, err := direct.Open(false)
	if err != nil {
		return nil
	}
	w := func() *way {
		addrs, ok := s.Addrs(ctx, stun)
		if !ok {
			return nil
		}
		in := receive.PunchIn{Token: direct.NewToken(), Addrs: addrs}
		var out receive.PunchOut
		if c.json(ctx, "punch", in, &out) != nil {
			return nil
		}
		at, err := s.Punch(ctx, in.Token, out.Addrs)
		if err != nil {
			return nil
		}
		dial := func(ctx context.Context, _, _ string) (net.Conn, error) { return s.Dial(ctx, at, in.Token, out.Pin) }
		conn, err := dial(ctx, "", "") // packets of this size and the certificate get through too
		if err != nil {
			return nil
		}
		conn.Close()
		kind := Direct
		if a, err := netip.ParseAddrPort(at); err == nil && a.Addr().Is4() && a.Addr().IsPrivate() {
			kind = Home
		}
		return &way{kind: kind, base: "http://direct" + receive.Path + "/" + c.code.Handle(), hc: httpClient(transport(c.conns, nil, dial)), end: func() {
			time.AfterFunc(5*time.Second, s.Close) // requests that are ending
		}}
	}()
	if w == nil {
		s.Close()
	}
	return w
}

// ---- the channel ----

func (c *client) session(ctx context.Context) (*channel.Session, error) {
	c.setup.Lock()
	defer c.setup.Unlock()
	if c.sess != nil && time.Now().Before(c.ends) {
		return c.sess, nil
	}
	w := c.cur.Load()
	s, _, err := channel.Hello(c.code.ID(), c.code.Key(), func(b []byte) (int, []byte, error) {
		resp, err := c.try(ctx, w, "/hello", int64(len(b)), func(w io.Writer) error { _, err := w.Write(b); return err })
		if err != nil {
			return 0, nil, err
		}
		defer resp.Body.Close()
		if w == c.first {
			c.relay.Store(resp.Header.Get(receive.RelayHeader) != "")
		}
		out, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return 200, out, err
	})
	if errors.Is(err, channel.ErrAuth) || errors.Is(err, channel.ErrFrame) {
		return nil, errStranger
	}
	if err != nil {
		return nil, err
	}
	var in receive.Info
	if err := json.Unmarshal(s.Payload, &in); err != nil {
		return nil, err
	}
	if !in.Proved(c.code, s.Transcript) {
		return nil, errStranger
	}
	c.info = in
	c.sess, c.ends = s, time.Now().Add(50*time.Minute) // it lasts an hour
	return s, nil
}

func (c *client) forget(s *channel.Session) {
	c.setup.Lock()
	defer c.setup.Unlock()
	if c.sess == s {
		c.sess = nil
	}
}

type innerReq struct {
	Method string `json:"m"`
	URL    string `json:"u"`
	Length int64  `json:"l"`
}

// do sends a request to the device's own handlers and reads the JSON reply into out.
func (c *client) do(ctx context.Context, method, what string, length int64, write func(io.Writer) error, out any) error {
	s, err := c.session(ctx)
	if err != nil {
		return err
	}
	h := innerReq{method, "/api/" + what, length}
	n := c.msg.Add(1)
	total, err := channel.RequestLen(h, length)
	if err != nil {
		return err
	}
	resp, err := c.try(ctx, c.cur.Load(), "/x", total, func(w io.Writer) error { return s.Request(w, n, h, write) })
	if errors.Is(err, errSession) {
		c.forget(s)
	}
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	code, _, body, err := s.Reply(resp.Body, n)
	if err != nil {
		return err
	}
	b, err := io.ReadAll(io.LimitReader(body, 64<<20))
	if err != nil {
		return err
	}
	switch code {
	case 200:
		return json.Unmarshal(b, out)
	case 410:
		return &Fatal{"The other side stopped this. Ask them before you send again."}
	case 423:
		return errPaused
	}
	var e struct{ Error string }
	_ = json.Unmarshal(b, &e)
	return &refused{code, e.Error}
}

func (c *client) json(ctx context.Context, what string, in, out any) error {
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	write := func(w io.Writer) error { _, err := w.Write(b); return err }
	if err = c.do(ctx, "POST", what, int64(len(b)), write, out); errors.Is(err, errSession) {
		err = c.do(ctx, "POST", what, int64(len(b)), write, out)
	}
	return err
}
