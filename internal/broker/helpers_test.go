package broker_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"burrow/internal/account"
	"burrow/internal/broker/brokertest"
	"burrow/internal/ws"

	"github.com/hashicorp/yamux"
)

// dev is a device as the contract describes one.
type dev struct {
	*account.Identity
	t    testing.TB
	s    *brokertest.Server
	kind string
	acct string
	r    *account.Roster
}

type reply struct {
	status int
	body   []byte
}

func (r reply) code() string {
	var e struct{ Code string }
	_ = json.Unmarshal(r.body, &e)
	return e.Code
}

func (r reply) into(t testing.TB, v any) {
	t.Helper()
	if r.status != 200 {
		t.Fatalf("status %d: %s", r.status, r.body)
	}
	if err := json.Unmarshal(r.body, v); err != nil {
		t.Fatalf("%v: %s", err, r.body)
	}
}

func (r reply) want(t testing.TB, status int, code string) {
	t.Helper()
	if r.status != status || r.code() != code {
		t.Fatalf("got %d %s, want %d %q", r.status, r.body, status, code)
	}
}

func newDev(t testing.TB, s *brokertest.Server, kind string) *dev {
	return &dev{Identity: account.NewIdentity(), t: t, s: s, kind: kind}
}

func (d *dev) call(method, path string, body any) reply {
	return callAs(d.t, d.s, d.Identity, method, path, body)
}

func callAs(t testing.TB, s *brokertest.Server, id *account.Identity, method, path string, body any) reply {
	t.Helper()
	var b []byte
	if body != nil {
		b, _ = json.Marshal(body)
	}
	req, err := http.NewRequest(method, s.URL+path, bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	id.SignRequest(req, b, false)
	return do(t, req)
}

func do(t testing.TB, req *http.Request) reply {
	t.Helper()
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	out, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return reply{res.StatusCode, out}
}

const verifier = "a-verifier-that-is-long-enough-for-pkce-0123456789"

func (d *dev) signinURL() string {
	h := sha256.Sum256([]byte(verifier))
	return d.s.URL + "/signin?" + url.Values{
		"device": {d.ID()}, "challenge": {base64.RawURLEncoding.EncodeToString(h[:])},
		"redirect": {"http://127.0.0.1:5123/done"}, "state": {"state-1234"}, "kind": {d.kind},
	}.Encode()
}

func (d *dev) code(email string) string {
	d.t.Helper()
	u, err := url.Parse(d.s.SignIn(d.signinURL(), email))
	if err != nil {
		d.t.Fatal(err)
	}
	if !strings.HasPrefix(u.String(), "http://127.0.0.1:5123/done?") || u.Query().Get("state") != "state-1234" || u.Query().Get("code") == "" {
		d.t.Fatalf("sent to %s", u)
	}
	return u.Query().Get("code")
}

type redeemed struct {
	Account, Email, Provider string
	Devices                  int
}

func (d *dev) redeem(code string) reply {
	return d.call("POST", "/v1/signin/redeem", map[string]any{"code": code, "verifier": verifier, "device": d.Public, "kind": d.kind})
}

func (d *dev) signIn(email string) redeemed {
	d.t.Helper()
	var r redeemed
	d.redeem(d.code(email)).into(d.t, &r)
	d.acct = r.Account
	return r
}

func (d *dev) post(e account.Entry) reply {
	d.t.Helper()
	return d.call("POST", "/v1/roster", map[string]any{"account": d.acct, "entry": e})
}

// first signs in and starts the account's device list.
func first(t testing.TB, s *brokertest.Server, email string) (*dev, *account.Identity) {
	t.Helper()
	d := newDev(t, s, "windows")
	d.signIn(email)
	r, rec, err := account.Start(d.acct, d.Identity, d.kind)
	if err != nil {
		t.Fatal(err)
	}
	var ok struct{ Seq int }
	d.post(r.Entries[0]).into(t, &ok)
	d.r = r
	return d, rec
}

// add signs another device in and lets it onto the list.
func (d *dev) add(kind string, manager bool, email string) *dev {
	d.t.Helper()
	n := newDev(d.t, d.s, kind)
	n.signIn(email)
	r, e, err := d.r.Add(d.Identity, n.Public, kind, manager)
	if err != nil {
		d.t.Fatal(err)
	}
	if rep := d.post(e); rep.status != 200 {
		d.t.Fatalf("add: %d %s", rep.status, rep.body)
	}
	d.r, n.r = r, r
	return n
}

func (d *dev) remove(ids ...string) {
	d.t.Helper()
	r, e, err := d.r.Remove(d.Identity, ids...)
	if err != nil {
		d.t.Fatal(err)
	}
	if rep := d.post(e); rep.status != 200 {
		d.t.Fatalf("remove: %d %s", rep.status, rep.body)
	}
	d.r = r
}

// webTunnels: over a WebSocket instead of the way of the first apps.
var webTunnels atomic.Bool

// dialTunnel opens the tunnel and returns the device's end of it.
func (d *dev) dialTunnel() (*yamux.Session, reply) {
	d.t.Helper()
	web := webTunnels.Load()
	conn, err := net.Dial("tcp", strings.TrimPrefix(d.s.URL, "http://"))
	if err != nil {
		d.t.Fatal(err)
	}
	req, _ := http.NewRequest("GET", d.s.URL+"/v1/tunnel", nil)
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "burrow-tunnel/1")
	var key string
	if web {
		key = ws.Offer(req)
	}
	d.SignRequest(req, nil, false)
	if err := req.Write(conn); err != nil {
		d.t.Fatal(err)
	}
	br := bufio.NewReader(conn)
	res, err := http.ReadResponse(br, req)
	if err != nil {
		d.t.Fatal(err)
	}
	if res.StatusCode != 101 {
		b, _ := io.ReadAll(res.Body)
		conn.Close()
		return nil, reply{res.StatusCode, b}
	}
	cfg := yamux.DefaultConfig()
	cfg.LogOutput = io.Discard
	var line net.Conn = pre{conn, br}
	if web {
		if !ws.Answered(res.Header, key) {
			d.t.Fatal("not a WebSocket:", res.Header)
		}
		line = ws.New(line, true)
	}
	sess, err := yamux.Server(line, cfg)
	if err != nil {
		d.t.Fatal(err)
	}
	d.t.Cleanup(func() { sess.Close() })
	return sess, reply{status: 101}
}

type pre struct {
	net.Conn
	r io.Reader
}

func (p pre) Read(b []byte) (int, error) { return p.r.Read(b) }

type header struct{ Kind, From string }

// serve answers streams: "api" and "send" ones with h, "tls" ones with links.
func serve(sess *yamux.Session, h http.Handler, links func(net.Conn)) {
	api := &chanLn{ch: make(chan net.Conn), done: make(chan struct{}), addr: sess.Addr()}
	srv := &http.Server{Handler: h}
	go func() { _ = srv.Serve(api) }()
	go func() {
		defer srv.Close()
		for {
			st, err := sess.Accept()
			if err != nil {
				return
			}
			go func() {
				br := bufio.NewReader(st)
				line, err := br.ReadBytes('\n')
				var hd header
				if err != nil || json.Unmarshal(line, &hd) != nil {
					st.Close()
					return
				}
				c := net.Conn(pre{st, br})
				if hd.Kind == "tls" && links != nil {
					links(c)
				} else if hd.Kind == "api" || hd.Kind == "send" {
					select {
					case api.ch <- fromConn{c, hd.From}:
					case <-api.done:
					}
				} else {
					st.Close()
				}
			}()
		}
	}()
}

type fromConn struct {
	net.Conn
	from string
}

func (c fromConn) RemoteAddr() net.Addr { return fromAddr(c.from) }

type fromAddr string

func (fromAddr) Network() string  { return "burrow" }
func (a fromAddr) String() string { return string(a) }

type chanLn struct {
	ch   chan net.Conn
	done chan struct{}
	once sync.Once
	addr net.Addr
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
func (l *chanLn) Addr() net.Addr { return l.addr }

// events opens the event stream and returns the events that arrive.
func (d *dev) events() (<-chan string, context.CancelFunc) {
	d.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, "GET", d.s.URL+"/v1/events", nil)
	d.SignRequest(req, nil, false)
	res, err := http.DefaultClient.Do(req)
	if err != nil || res.StatusCode != 200 {
		cancel()
		d.t.Fatal(err, res)
	}
	ch := make(chan string, 100)
	go func() {
		defer close(ch)
		defer res.Body.Close()
		sc := bufio.NewScanner(res.Body)
		for sc.Scan() {
			if e, ok := strings.CutPrefix(sc.Text(), "event: "); ok {
				ch <- e
			}
		}
	}()
	d.t.Cleanup(cancel)
	return ch, cancel
}

func expect(t testing.TB, ch <-chan string, want string) {
	t.Helper()
	after := time.After(5 * time.Second)
	for {
		select {
		case e, ok := <-ch:
			if !ok {
				t.Fatalf("the stream ended while waiting for %q", want)
			}
			if e == want {
				return
			}
		case <-after:
			t.Fatalf("no %q event", want)
		}
	}
}

func eventually(t testing.TB, what string, f func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if f() {
			return
		}
	}
	t.Fatalf("never happened: %s", what)
}

// sqlExec changes the database behind the server's back, for what only time brings.
func sqlExec(t testing.TB, s *brokertest.Server, q string, args ...any) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+s.DBPath+"?_pragma=busy_timeout(10000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatal(err)
	}
}

func mustPrefixes(t testing.TB, nets ...string) (out []netip.Prefix) {
	t.Helper()
	for _, n := range nets {
		p, err := netip.ParsePrefix(n)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, p)
	}
	return out
}

func host(t testing.TB, d *dev) string {
	t.Helper()
	var me struct{ Host string }
	d.call("GET", "/v1/me", nil).into(t, &me)
	return me.Host
}

func visitor(s *brokertest.Server, name string, conf *tls.Config) (*tls.Conn, error) {
	conf = conf.Clone()
	conf.ServerName = name
	return tls.DialWithDialer(&net.Dialer{Timeout: 5 * time.Second}, "tcp", s.TLSAddr, conf)
}

func tlsRoots(p *x509.CertPool) *tls.Config { return &tls.Config{RootCAs: p} }
