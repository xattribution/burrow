package main

// The outgoing connection to the Connect server, through which other devices and
// share-link visitors reach this one from outside (docs/CONNECT.md section 6).

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"burrow/internal/account"
	"burrow/internal/product"
	"burrow/internal/ws"

	"github.com/hashicorp/yamux"
	"golang.org/x/crypto/acme"
	"golang.org/x/crypto/acme/autocert"
)

type connectKey struct{}

type tunnelUserKey struct{}

// viaConnect: the request came through the Connect server.
func viaConnect(r *http.Request) bool {
	v, _ := r.Context().Value(connectKey{}).(bool)
	return v
}

func (c *acct) unpoke() {
	select {
	case <-c.retunnel:
	default:
	}
}

func (c *acct) tunnelLoop(ctx context.Context) {
	wait := time.Second
	for ctx.Err() == nil {
		began := time.Now()
		c.unpoke() // said before this try
		err := c.tunnel(ctx)
		if ctx.Err() != nil {
			return
		}
		if time.Since(began) > time.Minute {
			wait = time.Second
		} else {
			wait = min(wait*2, time.Minute)
		}
		if isStatus(err, 402) || isCode(err, "plan_ended") {
			wait = 10 * time.Minute // still reachable at home; look again now and then
		}
		if !sleepOr(ctx, jitter(wait), c.retunnel) {
			return
		}
	}
}

// openMux opens the tunnel: over a WebSocket, which also passes proxies like Cloudflare's,
// or the first apps' way, which servers from before the WebSocket know. What worked last
// for this server goes first.
func (c *acct) openMux(ctx context.Context) (*yamux.Session, error) {
	_, me, ok := c.ready()
	if !ok {
		return nil, errPeerGone
	}
	srv := c.serverFor(me)
	if srv == "" {
		return nil, errPeerGone
	}
	if c.srvURL != "" { // in this process, so there is no proxy to please
		return c.dialMux(ctx, me, srv, false)
	}
	c.mu.Lock()
	web := c.plainTo != srv
	c.mu.Unlock()
	mux, err := c.dialMux(ctx, me, srv, web)
	if err == nil || ctx.Err() != nil || !otherWayMayWork(err) {
		return mux, err
	}
	mux, err2 := c.dialMux(ctx, me, srv, !web)
	if err2 != nil {
		if !otherWayMayWork(err2) { // the server's own word, like that the plan has ended
			err = err2
		}
		return nil, err
	}
	c.mu.Lock()
	if c.plainTo = ""; web {
		c.plainTo = srv
	}
	c.mu.Unlock()
	return mux, nil
}

// otherWayMayWork is false when nobody was reached, or the Connect server itself refused.
func otherWayMayWork(err error) bool {
	var ce *connectErr
	if errors.As(err, &ce) {
		return ce.Code == "" || ce.Status == http.StatusUpgradeRequired
	}
	var op *net.OpError
	return !errors.As(err, &op) || op.Op != "dial"
}

// dialMux opens the tunnel one way and makes sure that bytes really pass.
func (c *acct) dialMux(ctx context.Context, me *account.Identity, srv string, web bool) (*yamux.Session, error) {
	conn, err := c.dialUpgrade(ctx, me, srv, web)
	if err != nil {
		return nil, err
	}
	mux, err := yamux.Server(conn, tunnelConfig())
	if err != nil {
		conn.Close()
		return nil, err
	}
	pong := make(chan error, 1)
	go func() { _, err := mux.Ping(); pong <- err }()
	t := time.NewTimer(10 * time.Second)
	defer t.Stop()
	select {
	case err = <-pong:
	case <-t.C:
		err = errors.New("nothing comes through the tunnel")
	case <-ctx.Done():
		err = ctx.Err()
	}
	if err != nil {
		mux.Close()
		return nil, err
	}
	return mux, nil
}

// dialUpgrade makes the signed request that turns into a raw connection.
func (c *acct) dialUpgrade(ctx context.Context, me *account.Identity, srv string, web bool) (net.Conn, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", srv+"/v1/tunnel", nil)
	if err != nil {
		return nil, err
	}
	key, patience := "", 20*time.Second
	if web {
		key, patience = ws.Offer(req), 10*time.Second // there is another way to try
	} else {
		req.Header.Set("Connection", "Upgrade")
		req.Header.Set("Upgrade", "burrow-tunnel/1")
	}
	me.SignRequest(req, nil, false)
	hc := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, Transport: &http.Transport{
		Proxy: http.ProxyFromEnvironment, DialContext: openLines.dial(&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 15 * time.Second}), TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13}, TLSNextProto: map[string]func(string, *tls.Conn) http.RoundTripper{},
		TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: patience, IdleConnTimeout: time.Second}} // after a refusal nobody uses it again
	if c.tr != nil {
		hc.Transport = c.tr
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		b, _ := readAllLimited(resp.Body, 4096)
		resp.Body.Close()
		ce := &connectErr{Status: resp.StatusCode}
		_ = json.Unmarshal(b, ce)
		return nil, ce
	}
	rw, ok := resp.Body.(io.ReadWriteCloser)
	if !ok {
		resp.Body.Close()
		return nil, errors.New("the connection can't be upgraded")
	}
	if !web {
		return &rwConn{ReadWriteCloser: rw}, nil
	}
	if !ws.Answered(resp.Header, key) {
		rw.Close()
		return nil, errors.New("a proxy in between doesn't pass the WebSocket on")
	}
	return ws.New(&rwConn{ReadWriteCloser: rw}, true), nil
}

// rwConn is a net.Conn over an upgraded HTTP connection. yamux sets no deadlines on it
// that matter: it has its own keepalive.
type rwConn struct{ io.ReadWriteCloser }

func (*rwConn) LocalAddr() net.Addr              { return &net.TCPAddr{} }
func (*rwConn) RemoteAddr() net.Addr             { return &net.TCPAddr{} }
func (*rwConn) SetDeadline(time.Time) error      { return nil }
func (*rwConn) SetReadDeadline(time.Time) error  { return nil }
func (*rwConn) SetWriteDeadline(time.Time) error { return nil }

func tunnelConfig() *yamux.Config {
	y := yamux.DefaultConfig()
	y.MaxStreamWindowSize = 4 << 20 // a long, fat path shouldn't wait on window updates
	y.KeepAliveInterval = 20 * time.Second
	y.ConnectionWriteTimeout = 20 * time.Second
	y.LogOutput = io.Discard
	return y
}

func (c *acct) tunnel(ctx context.Context) error {
	dctx, cancel := context.WithCancel(ctx) // canceling the request closes the connection
	defer cancel()
	mux, err := c.openMux(dctx)
	if err != nil {
		return err
	}
	defer c.unpoke() // what was said while this one worked is no reason to hurry
	defer mux.Close()
	go func() {
		<-dctx.Done()
		_ = mux.Close()
	}()
	api, tlsIn := newChanLn(), newChanLn()
	defer api.Close()
	defer tlsIn.Close()

	// other devices and senders with a code: the channel's endpoints and nothing else
	am := http.NewServeMux()
	c.a.channelRoutes(am)
	c.a.sendRoutes(am)
	mark := func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for _, k := range []string{"X-Forwarded-For", "X-Forwarded-Proto", "X-Forwarded-Host", "X-Real-IP", "Forwarded"} {
				r.Header.Del(k)
			}
			ctx := context.WithValue(r.Context(), connectKey{}, true)
			h.ServeHTTP(w, r.WithContext(context.WithValue(ctx, tunnelUserKey{}, c.uid)))
		})
	}
	as := &http.Server{Handler: mark(am), ReadHeaderTimeout: 15 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 64 << 10, ErrorLog: quietLog}
	go func() { _ = as.Serve(api) }()
	defer as.Close()

	// visitors with a link: TLS ends here
	if tc := c.shareTLS(); tc != nil {
		vs := &http.Server{Handler: mark(c.visitorRoutes()), ReadHeaderTimeout: 15 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 64 << 10, ErrorLog: quietLog}
		go func() { _ = vs.Serve(tls.NewListener(tlsIn, c.a.moreLines(tc))) }()
		defer vs.Close()
	}
	log.Print("account: reachable from outside through " + product.Connect)
	c.setTunneled(true)
	c.hurry()
	defer c.setTunneled(false)
	go c.announce()
	for {
		st, err := mux.Accept()
		if err != nil {
			return err
		}
		go routeStream(st, api, tlsIn)
	}
}

func (c *acct) setTunneled(on bool) {
	c.mu.Lock()
	c.tunneled = on
	c.mu.Unlock()
}

// routeStream reads a stream's first line and hands it to the right server.
func routeStream(st net.Conn, api, tlsIn *chanLn) {
	_ = st.SetReadDeadline(time.Now().Add(10 * time.Second))
	br := bufio.NewReaderSize(st, 4096)
	line, err := br.ReadSlice('\n')
	var h struct{ Kind, From string }
	if err != nil || json.Unmarshal(line, &h) != nil {
		st.Close()
		return
	}
	_ = st.SetReadDeadline(time.Time{})
	rest, _ := br.Peek(br.Buffered())
	rest = bytes.Clone(rest)
	c := &streamConn{Conn: st, r: io.MultiReader(bytes.NewReader(rest), st), from: visitorAddr(h.Kind, h.From)}
	switch h.Kind {
	case "api", "send":
		api.put(c)
	case "tls":
		tlsIn.put(c)
	default:
		st.Close()
	}
}

// visitorAddr is the address a request is counted and logged under. The Connect
// server reports it, so it may never look local or like a trusted proxy.
func visitorAddr(kind, from string) string {
	ip := net.ParseIP(from)
	if kind == "api" || ip == nil || !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || cgnat.Contains(ip) {
		return tetherPeerIP
	}
	return ip.String()
}

type streamConn struct {
	net.Conn
	r    io.Reader
	from string
}

func (c *streamConn) Read(p []byte) (int, error) { return c.r.Read(p) }
func (c *streamConn) RemoteAddr() net.Addr       { return addrString(net.JoinHostPort(c.from, "0")) }

type addrString string

func (addrString) Network() string  { return "tcp" }
func (a addrString) String() string { return string(a) }

// chanLn is a net.Listener fed by hand.
type chanLn struct {
	ch   chan net.Conn
	done chan struct{}
	once sync.Once
}

func newChanLn() *chanLn { return &chanLn{ch: make(chan net.Conn), done: make(chan struct{})} }

func (l *chanLn) put(c net.Conn) {
	select {
	case l.ch <- c:
	case <-l.done:
		c.Close()
	}
}

func (l *chanLn) Accept() (net.Conn, error) {
	select {
	case c := <-l.ch:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *chanLn) Close() error   { l.once.Do(func() { close(l.done) }); return nil }
func (l *chanLn) Addr() net.Addr { return addrString("connect") }

// ---- share links from outside ----

// shareTLS is the certificate side of this device's share hostname. The key is made
// and kept here; Let's Encrypt checks the name over the same path visitors use.
func (c *acct) shareTLS() *tls.Config {
	if c.shareTLSOverride != nil {
		return c.shareTLSOverride()
	}
	m := &autocert.Manager{Prompt: autocert.AcceptTOS, Cache: autocert.DirCache(filepath.Join(c.dir, "share-cert")),
		HostPolicy: func(_ context.Context, name string) error {
			if h := c.shareHost(); h == "" || !strings.EqualFold(name, h) {
				return fmt.Errorf("not this device's name")
			}
			return nil
		}}
	if u := env("BURROW_ACME_URL", ""); u != "" {
		m.Client = &acme.Client{DirectoryURL: u}
	}
	return &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: m.GetCertificate, NextProtos: []string{"h2", "http/1.1", acme.ALPNProto}}
}

// visitorRoutes is what a share hostname serves: what the public port does, and MCP
// once the person has made a key for an AI.
func (c *acct) visitorRoutes() http.Handler {
	pub, full := c.a.publicRoutes(), c.a.routes()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/mcp" {
			var n int
			if c.a.st.db.QueryRow(`SELECT count(*) FROM tokens`).Scan(&n) == nil && n > 0 {
				full.ServeHTTP(w, r)
				return
			}
		}
		pub.ServeHTTP(w, r)
	})
}

func hostOf(u string) string {
	p, err := url.Parse(u)
	if err != nil {
		return ""
	}
	return p.Host
}
