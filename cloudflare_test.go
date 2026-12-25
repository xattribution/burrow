package main

// A stand-in for a Cloudflare tunnel, as strict as the documentation lets the real one be:
// Cloudflare's edge and the cloudflared beside the server in one. What it doesn't pass on,
// or changes, the hosted tests then have to live without.
//
//   - it ends TLS itself, takes HTTP/2, and goes on to the origin with HTTP/1.1 over TLS,
//     checking Burrow's own certificate as caPool and originServerName do
//   - two names lead to one port, any other to nothing
//   - no request over 100 MB (413), and bodies are held back until they are whole
//   - an answer has to begin within 100 seconds (524); nothing may be idle for that long
//   - Upgrade only for a WebSocket, whose frames are read, checked and cut anew
//   - answers wait for 64 KB unless they are event streams
//   - what may be kept is kept, and text is compressed unless no-transform forbids it

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"burrow/internal/broker/brokertest"
	"burrow/internal/ws"
)

const cfMaxBody = 100_000_000

type cloudflare struct {
	t      testing.TB
	names  []string
	origin *http.Transport
	addr   string
	pin    string
	limit  time.Duration // for an answer to begin, and for silence
	ip     string        // the visitor's, when the connection says only 127.0.0.1

	look atomic.Pointer[string] // words to look for in everything that passes
	saw  atomic.Int64

	mu    sync.Mutex
	kept  map[string]*http.Response // bodies in keptB
	keptB map[string][]byte

	sockets, tunnels, frames, biggest, streams atomic.Int64 // WebSockets now and ever, frames, the biggest body, event streams ever
	srv                                        *http.Server
}

// newCloudflare leads names to the origin, whose certificate is in certFile.
func newCloudflare(t testing.TB, origin, certFile string, names ...string) *cloudflare {
	t.Helper()
	own, err := os.ReadFile(certFile)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(own)
	cert, _ := brokertest.Cert(t, names...)
	sum := sha256.Sum256(cert.Certificate[0])
	cf := &cloudflare{t: t, names: names, limit: 100 * time.Second, pin: base64.RawURLEncoding.EncodeToString(sum[:]),
		kept: map[string]*http.Response{}, keptB: map[string][]byte{}}
	cf.origin = &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: "burrow"}, DisableCompression: true, // originServerName
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", origin)
		},
		TLSNextProto: map[string]func(string, *tls.Conn) http.RoundTripper{}}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	cf.addr = ln.Addr().String()
	cf.srv = &http.Server{Handler: http.HandlerFunc(cf.serve), TLSConfig: &tls.Config{Certificates: []tls.Certificate{cert}}, ErrorLog: quietLog}
	go func() { _ = cf.srv.ServeTLS(ln, "", "") }()
	return cf
}

func (cf *cloudflare) close() {
	cf.srv.Close()
	cf.origin.CloseIdleConnections()
}

func (cf *cloudflare) read(b []byte) {
	if w := cf.look.Load(); w != nil && bytes.Contains(b, []byte(*w)) {
		cf.saw.Add(1)
	}
}

type eyes struct {
	io.ReadCloser
	cf *cloudflare
}

func (e eyes) Read(p []byte) (int, error) {
	n, err := e.ReadCloser.Read(p)
	e.cf.read(p[:n])
	return n, err
}

// the endings Cloudflare keeps copies of when an answer doesn't say anything
var cfKept = " .css .js .jpg .jpeg .png .gif .webp .svg .pdf .zip .mp4 .mp3 .bin .exe .apk .dmg .iso .csv .doc .docx .xls .xlsx .ico .woff2 "

func (cf *cloudflare) serve(w http.ResponseWriter, r *http.Request) {
	host := webHost(r.Host)
	known := false
	for _, n := range cf.names {
		known = known || n == host
	}
	if !known {
		http.Error(w, "error 1016", 530)
		return
	}
	if r.ContentLength > cfMaxBody {
		http.Error(w, "<html>413 Request Entity Too Large</html>", 413)
		return
	}
	socket := strings.EqualFold(r.Header.Get("Upgrade"), "websocket")
	out := r.Clone(r.Context())
	out.URL.Scheme, out.URL.Host, out.RequestURI, out.Trailer = "https", host, "", nil
	if socket {
		if _, ok := ws.Offered(r); !ok {
			http.Error(w, "bad handshake", 400)
			return
		}
		out.Body, out.ContentLength = nil, 0
	} else {
		for _, k := range []string{"Connection", "Upgrade", "Keep-Alive", "Te", "Trailer", "Proxy-Connection"} {
			out.Header.Del(k)
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, cfMaxBody+1))
		if err != nil {
			return
		}
		if len(body) > cfMaxBody {
			http.Error(w, "<html>413 Request Entity Too Large</html>", 413)
			return
		}
		cf.read(body)
		out.Body, out.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))
		if len(body) == 0 {
			out.Body = http.NoBody
		}
		for n := int64(len(body)); ; {
			if was := cf.biggest.Load(); was >= n || cf.biggest.CompareAndSwap(was, n) {
				break
			}
		}
	}
	peer, _, _ := net.SplitHostPort(r.RemoteAddr)
	if cf.ip != "" {
		peer = cf.ip
	}
	xff := peer
	if had := strings.Join(r.Header.Values("X-Forwarded-For"), ", "); had != "" {
		xff = had + ", " + peer
	}
	for k, v := range map[string]string{"X-Forwarded-For": xff, "Cf-Connecting-Ip": peer, "X-Forwarded-Proto": "https", "Cf-Ray": "230b030023ae2822-SJC",
		"Cf-Visitor": `{"scheme":"https"}`, "Cdn-Loop": "cloudflare", "Accept-Encoding": "br, gzip"} {
		out.Header.Set(k, v)
	}
	if !socket && r.Method == "GET" && cf.fromKept(w, host+r.URL.RequestURI()) {
		return
	}
	ctx, cancel := context.WithCancelCause(r.Context())
	defer cancel(nil)
	late := time.AfterFunc(cf.limit, func() { cancel(errLate) })
	resp, err := cf.origin.RoundTrip(out.WithContext(ctx))
	if !late.Stop() || err != nil {
		if resp != nil {
			resp.Body.Close()
		}
		code := 502
		if context.Cause(ctx) == errLate {
			code = 524
		}
		http.Error(w, fmt.Sprintf("<html>error %d</html>", code), code)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusSwitchingProtocols {
		cf.socket(w, r, resp)
		return
	}
	resp.Body = eyes{resp.Body, cf}
	cf.answer(w, r, resp, host)
}

var errLate = errors.New("no answer in time")

func (cf *cloudflare) fromKept(w http.ResponseWriter, key string) bool {
	cf.mu.Lock()
	resp, body := cf.kept[key], cf.keptB[key]
	cf.mu.Unlock()
	if resp == nil {
		return false
	}
	for k, v := range resp.Header {
		w.Header()[k] = v
	}
	w.Header().Set("Cf-Cache-Status", "HIT")
	_, _ = w.Write(body)
	return true
}

func (cf *cloudflare) answer(w http.ResponseWriter, r *http.Request, resp *http.Response, host string) {
	cc, p := strings.ToLower(resp.Header.Get("Cache-Control")), r.URL.Path
	forbids := strings.Contains(cc, "private") || strings.Contains(cc, "no-store") || strings.Contains(cc, "no-cache")
	open := strings.HasPrefix(p, "/assets/") || strings.HasPrefix(p, "/site/") || strings.HasPrefix(p, "/help") || p == "/favicon.svg"
	if !forbids && !open {
		cf.t.Errorf("%s %s%s may be kept by Cloudflare: %d, Cache-Control %q", r.Method, host, p, resp.StatusCode, cc)
	}
	if !open && !strings.Contains(cc, "no-transform") {
		cf.t.Errorf("%s %s%s may be changed by Cloudflare: %d, Cache-Control %q", r.Method, host, p, resp.StatusCode, cc)
	}
	keep := r.Method == "GET" && resp.StatusCode == 200 && !forbids && resp.Header.Get("Set-Cookie") == "" &&
		(strings.Contains(cc, "public") || cc == "" && strings.Contains(cfKept, " "+strings.ToLower(path.Ext(p))+" "))
	h := w.Header()
	for k, v := range resp.Header {
		h[k] = v
	}
	h.Del("Connection")
	h.Del("Trailer")
	h.Set("Cf-Ray", "230b030023ae2822-SJC")
	ct := resp.Header.Get("Content-Type")
	events := strings.HasPrefix(ct, "text/event-stream")
	var to io.Writer = w
	text := strings.HasPrefix(ct, "text/") || strings.HasPrefix(ct, "application/json") || strings.Contains(ct, "javascript")
	if text && !events && !strings.Contains(cc, "no-transform") && resp.StatusCode == 200 && resp.Header.Get("Content-Encoding") == "" && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		h.Del("Content-Length")
		h.Set("Content-Encoding", "gzip")
		h.Set("Vary", "Accept-Encoding")
		gz := gzip.NewWriter(w)
		defer gz.Close()
		to, keep = gz, false
	}
	w.WriteHeader(resp.StatusCode)
	silent := time.AfterFunc(cf.limit, func() { resp.Body.Close() })
	defer silent.Stop()
	if events {
		cf.streams.Add(1)
		buf := make([]byte, 4096)
		_ = http.NewResponseController(w).Flush()
		for {
			n, err := resp.Body.Read(buf)
			silent.Reset(cf.limit)
			if n > 0 {
				if _, werr := to.Write(buf[:n]); werr != nil {
					return
				}
				_ = http.NewResponseController(w).Flush()
			}
			if err != nil {
				return
			}
		}
	}
	var all bytes.Buffer
	var from io.Reader = touch{resp.Body, silent, cf.limit}
	if keep {
		from = io.TeeReader(from, &all)
	}
	bw := bufio.NewWriterSize(to, 64<<10)
	_, err := io.Copy(bw, from)
	if bw.Flush() != nil || err != nil {
		if err != nil {
			panic(http.ErrAbortHandler) // the visitor must see that it broke off
		}
		return
	}
	if keep {
		cf.mu.Lock()
		cf.kept[host+r.URL.RequestURI()], cf.keptB[host+r.URL.RequestURI()] = resp, all.Bytes()
		cf.mu.Unlock()
	}
}

type touch struct {
	r io.Reader
	t *time.Timer
	d time.Duration
}

func (t touch) Read(p []byte) (int, error) {
	n, err := t.r.Read(p)
	t.t.Reset(t.d)
	return n, err
}

// socket joins the two halves of a WebSocket, frame by frame.
func (cf *cloudflare) socket(w http.ResponseWriter, r *http.Request, resp *http.Response) {
	if !ws.Answered(resp.Header, r.Header.Get("Sec-WebSocket-Key")) {
		cf.t.Error("the origin's 101 isn't one for a WebSocket:", resp.Header)
		http.Error(w, "bad handshake", 502)
		return
	}
	conn, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		cf.t.Error(err)
		return
	}
	origin := resp.Body.(io.ReadWriteCloser)
	cf.sockets.Add(1)
	cf.tunnels.Add(1)
	defer cf.sockets.Add(-1)
	defer conn.Close()
	defer origin.Close()
	if _, err := io.WriteString(conn, ws.Switch(r.Header.Get("Sec-WebSocket-Key"))+"\x89\x02cf"); err != nil { // and a ping of its own
		return
	}
	silent := time.AfterFunc(cf.limit, func() { conn.Close(); origin.Close() })
	defer silent.Stop()
	done := make(chan error, 2)
	go func() { done <- cf.frame(origin, rw.Reader, true, silent) }()
	go func() { done <- cf.frame(conn, bufio.NewReaderSize(origin, 64<<10), false, silent) }()
	if err := <-done; errors.Is(err, errBadFrame) {
		cf.t.Error(err)
	}
}

var errBadFrame = errors.New("not a WebSocket frame")

// frame passes frames on, and cuts big ones in two as anyone in between may.
func (cf *cloudflare) frame(to io.Writer, from *bufio.Reader, masked bool, silent *time.Timer) error {
	bad := func(why string, h []byte) error {
		return fmt.Errorf("%w: %s, from the device %v: % x", errBadFrame, why, masked, h)
	}
	open := false // in a message of several frames
	for {
		h := make([]byte, 2, 14)
		if _, err := io.ReadFull(from, h); err != nil {
			return err
		}
		silent.Reset(cf.limit)
		fin, op := h[0]&0x80 != 0, h[0]&0x0f
		if h[0]&0x70 != 0 || (h[1]&0x80 != 0) != masked {
			return bad("a reserved bit, or the mask", h)
		}
		n := uint64(h[1] & 0x7f)
		if more := map[uint64]int{126: 2, 127: 8}[n]; more > 0 {
			h = h[:2+more]
			if _, err := io.ReadFull(from, h[2:]); err != nil {
				return err
			}
			long := make([]byte, 8)
			copy(long[8-more:], h[2:])
			if n = binary.BigEndian.Uint64(long); n < 126 || more == 8 && n <= 0xffff || n > 1<<20 {
				return bad("its length", h)
			}
		}
		switch op {
		case 0:
			if !open {
				return bad("goes on with nothing", h)
			}
			open = !fin
		case 2:
			if open {
				return bad("begins inside another message", h)
			}
			open = !fin
		case 8, 9, 10:
			if !fin || n > 125 {
				return bad("a control frame", h)
			}
		default:
			return bad("its kind", h)
		}
		var mask [4]byte
		if masked {
			if _, err := io.ReadFull(from, mask[:]); err != nil {
				return err
			}
		}
		b := make([]byte, n)
		if _, err := io.ReadFull(from, b); err != nil {
			return err
		}
		cf.frames.Add(1)
		if cf.look.Load() != nil {
			plain := bytes.Clone(b)
			for i := range plain {
				plain[i] ^= mask[i&3] // no mask is four zeros
			}
			cf.read(plain)
		}
		var out []byte
		put := func(first byte, b []byte, at int) {
			var bit byte
			if masked {
				bit = 0x80
			}
			switch {
			case len(b) < 126:
				out = append(out, first, bit|byte(len(b)))
			case len(b) <= 0xffff:
				out = binary.BigEndian.AppendUint16(append(out, first, bit|126), uint16(len(b)))
			default:
				out = binary.BigEndian.AppendUint64(append(out, first, bit|127), uint64(len(b)))
			}
			if masked {
				out = append(out, mask[at&3], mask[(at+1)&3], mask[(at+2)&3], mask[(at+3)&3])
			}
			out = append(out, b...)
		}
		if half := len(b) / 3; op < 8 && half > 1000 {
			put(op, b[:half], 0)
			put(h[0]&0x80, b[half:], half)
		} else {
			put(h[0], b, 0)
		}
		if _, err := to.Write(out); err != nil {
			return err
		}
		if op == 8 {
			return nil
		}
	}
}

// ---- the hosted tests through it ----

// throughCloudflare makes hostEnv put the stand-in in front of the public port.
var throughCloudflare atomic.Bool

func TestHostedThroughCloudflare(t *testing.T) {
	throughCloudflare.Store(true)
	defer throughCloudflare.Store(false)
	for _, x := range []struct {
		name string
		f    func(*testing.T)
	}{{"FrontRoutes", TestFrontRoutes}, {"SigninFromOutside", TestSigninFromOutside}, {"SignIn", TestHostedSignIn}, {"Approval", TestHostedApproval},
		{"Files", TestHostedFiles}, {"UsersApart", TestHostedUsersApart}, {"Restart", TestHostedRestart}, {"OldPairedPhone", TestOldPairedPhone},
		{"ResetCutsOff", TestHostedResetCutsOffAtOnce}, {"ServerMoves", testServerMoves}} {
		t.Run(x.name, x.f)
	}
}

// plainWay is a device whose way to the server passes no WebSocket.
func plainWay(tr http.RoundTripper) (http.RoundTripper, *atomic.Int64) {
	var refused atomic.Int64
	return roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Upgrade") == "websocket" {
			refused.Add(1)
			return &http.Response{StatusCode: 400, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("no"))}, nil
		}
		return tr.RoundTrip(r)
	}), &refused
}

// goBy sends a device of h.pc another way from now on, while it works.
func (d *device) goBy(tr http.RoundTripper) {
	f := rt(tr.RoundTrip)
	d.n.a.acct.tr.(*swap).f.Store(&f)
}

// One device behind each kind of tunnel, and what the edge must never do to their files.
func TestBothTunnelsAtOnce(t *testing.T) {
	throughCloudflare.Store(true)
	defer throughCloudflare.Store(false)
	h := newHostEnv(t, "Music")
	h.user("ben", true, "Music")
	b := h.browser("203.0.113.9").login(netURL, "ben")
	web, plain := h.pc("Web PC", false), h.pc("Plain PC", false)
	direct, refused := plainWay(roundTrip(func(r *http.Request) (*http.Response, error) { return h.direct.Load().RoundTrip(r) }))
	plain.goBy(direct)
	b.addBySignin(netURL, web)
	b.addBySignin(netURL, plain)
	for _, x := range []struct {
		from, to *device
		want     string
	}{{web, plain, "Docs"}, {plain, web, "Docs"}} {
		wantLists(t, x.from.n.a.acct, x.to.id(), x.want)
	}
	if n := h.cf.sockets.Load(); n != 1 {
		t.Fatal("WebSockets through Cloudflare:", n)
	}
	if refused.Load() == 0 || plain.n.a.acct.plainTo != netURL || web.n.a.acct.plainTo != "" {
		t.Fatal("what worked isn't remembered:", refused.Load(), plain.n.a.acct.plainTo, web.n.a.acct.plainTo)
	}
	// a file bigger than one request may be, both ways, and a part of it
	big := bytes.Repeat([]byte("0123456789abcdef"), 110<<20/16)
	if err := os.WriteFile(filepath.Join(web.dir, "Docs", "big.txt"), big, 0o644); err != nil {
		t.Fatal(err)
	}
	var names []string
	for n := range (driveFS{plain.n.a.acct}).deviceDirs() {
		names = append(names, n)
	}
	if _, err := (driveFS{plain.n.a.acct}).Create(context.Background(), "Web PC/Docs/from plain.txt", bytes.NewReader(big), int64(len(big)), time.Now()); err != nil {
		t.Fatal(names, err)
	}
	if got, _ := os.ReadFile(filepath.Join(web.dir, "Docs", "from plain.txt")); !bytes.Equal(got, big) {
		t.Fatal("arrived wrong:", len(got))
	}
	g := b.send("GET", netURL+"/api/peer/"+web.id()+"/api/raw?path=Docs/big.txt", nil)
	if g.code != 200 || g.body != string(big) {
		t.Fatal("the download:", g.code, len(g.body))
	}
	if g := b.send("GET", netURL+"/api/peer/"+web.id()+"/api/raw?path=Docs/big.txt", nil, "Range", "bytes=16-31"); g.code != 206 || g.body != "0123456789abcdef" {
		t.Fatal("a part:", g.code, len(g.body))
	}
	if g := b.send("PUT", netURL+"/api/uploads/x?offset=0", big); g.code != 413 {
		t.Fatal("over 100 MB:", g.code)
	}
	if n := h.cf.biggest.Load(); n > 64<<20 {
		t.Fatal("a request with", n)
	}

	// what Cloudflare can read: nothing between devices, everything a browser opens
	word := "nobody else's business"
	plain.write("Docs/secret.txt", strings.Repeat(word+" ", 1<<16))
	h.cf.look.Store(&word)
	for _, d := range [][2]*device{{web, plain}, {plain, web}} {
		at := "/api/peer/" + d[1].id() + "/api/"
		if d[1] == web {
			web.write("Docs/secret.txt", strings.Repeat(word+" ", 1<<16))
		}
		if code, body, _ := d[0].req("GET", at+"raw?path=Docs/secret.txt", nil); code != 200 || !strings.Contains(string(body), word) {
			t.Fatal(code, len(body))
		}
	}
	if h.cf.saw.Load() != 0 {
		t.Fatal("Cloudflare reads what one device sends another")
	}
	if b.want(200, "GET", netURL+"/api/peer/"+plain.id()+"/api/raw?path=Docs/secret.txt", nil); h.cf.saw.Load() == 0 {
		t.Fatal("the stand-in can't see")
	}
	h.cf.look.Store(nil)

	// after a break the way that worked is tried first
	was := refused.Load()
	h.restart()
	wantLists(t, web.n.a.acct, plain.id(), "Docs")
	wantLists(t, plain.n.a.acct, web.id(), "Docs")
	if refused.Load() != was {
		t.Fatal("tried the WebSocket again")
	}
}

// The owner moves the server from one proxy to another while the app runs: whichever kind
// of tunnel passes there is found at once, and only looked for once.
func TestTunnelFollowsTheProxy(t *testing.T) {
	h := newHostEnv(t, "Music")
	h.user("ben", true, "Music")
	d := h.pc("PC", false)
	h.browser("").login(netURL, "ben").addBySignin(netURL, d)
	var mu sync.Mutex
	var tried []string
	passes := "all"
	type mine struct{}
	d.goBy(roundTrip(func(r *http.Request) (*http.Response, error) {
		up := r.Header.Get("Upgrade")
		if r.Context().Value(mine{}) == nil {
			if up != "" { // the app's own tunnels would end these, and learn a way of their own
				return nil, &net.OpError{Op: "dial", Err: errors.New("connection refused")}
			}
			return h.tr.RoundTrip(r)
		}
		mu.Lock()
		tried = append(tried, up)
		ok, dead := passes == "all" || passes == up, passes == "nobody there"
		mu.Unlock()
		if dead {
			return nil, &net.OpError{Op: "dial", Err: errors.New("connection refused")}
		}
		if !ok {
			return &http.Response{StatusCode: 502, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("<html>"))}, nil
		}
		return h.tr.RoundTrip(r)
	}))
	const web, plain = "websocket", "burrow-tunnel/1"
	c := d.n.a.acct
	c.mu.Lock()
	c.plainTo = ""
	c.mu.Unlock()
	for i, x := range []struct {
		passes string
		want   []string
	}{{"all", []string{web}}, {plain, []string{web, plain}}, {plain, []string{plain}}, {"nobody there", []string{plain}}, {"all", []string{plain}},
		{web, []string{plain, web}}, {web, []string{web}}, {"nothing", []string{web, plain}}, {"all", []string{web}}} {
		mu.Lock()
		passes, tried = x.passes, nil
		mu.Unlock()
		mux, err := c.openMux(context.WithValue(context.Background(), mine{}, true))
		if err == nil {
			mux.Close()
		}
		mu.Lock()
		if (err == nil) != (x.passes == "all" || x.passes == web || x.passes == plain) || !slices.Equal(tried, x.want) {
			t.Errorf("step %d, %s passes: tried %v, %v", i, x.passes, tried, err)
		}
		mu.Unlock()
	}
}

// A page on another site can open a WebSocket here, and the browser may send its cookies
// along. Only a device's signature opens anything, and that a page can't send.
func TestNoTunnelForAPage(t *testing.T) {
	h := newHostEnv(t, "Music")
	ben := h.user("ben", true, "Music")
	b := h.browser("203.0.113.9").login(netURL, "ben")
	id := myID(h.acct(ben))
	for _, path := range []string{"/v1/tunnel", "/v1/events", "/r/" + id + "/api/d"} {
		for _, origin := range []string{"https://evil.test", netURL} {
			g := b.send("GET", netURL+path, nil, "Origin", origin, "Connection", "Upgrade", "Upgrade", "websocket", "Sec-WebSocket-Version", "13",
				"Sec-WebSocket-Key", ws.Key(), "Sec-WebSocket-Protocol", "Burrow "+id)
			if g.code != 401 {
				t.Error(path, origin, g.code, g.body)
			}
		}
	}
}

// The browser waits at Cloudflare for a device that waits for a slow disk. Only the
// browser's request says so: the server reaches the device without Cloudflare.
func TestSlowAnswerOfAnotherDevice(t *testing.T) {
	throughCloudflare.Store(true)
	defer throughCloudflare.Store(false)
	h := newHostEnv(t, "Music")
	h.user("ben", true, "Music")
	b := h.browser("203.0.113.9").login(netURL, "ben")
	d := h.pc("PC", false)
	b.addBySignin(netURL, d)
	if err := soon(func() error {
		if !d.n.a.acct.isTunneled() {
			return errors.New("no tunnel yet") // without one the short wait below is already over on the way there
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	at := netURL + "/api/peer/" + d.id() + "/api/uploads"
	var up struct{ ID string }
	b.want(200, "POST", at, map[string]any{"dir": "Docs", "name": "a.txt", "size": 3}).into(t, &up)
	b.want(200, "PUT", at+"/"+up.ID+"?offset=0", []byte("abc"))
	defer func(d time.Duration) { answerWithin = d }(answerWithin)
	answerWithin = 100 * time.Millisecond
	time.AfterFunc(time.Second, d.n.a.uploadLock(up.ID))
	if g := b.send("POST", at+"/"+up.ID+"/finish", map[string]any{}); g.code != 503 || !strings.Contains(g.body, stillSaving) {
		t.Fatal("not told in time:", g.code, g.body)
	}
	if err := soon(func() error {
		if g := b.send("POST", at+"/"+up.ID+"/finish", map[string]any{}); g.code != 200 {
			return errors.New(g.body)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(d.dir, "Docs", "a.txt")); string(got) != "abc" {
		t.Fatalf("%q", got)
	}
}

// Every kind of answer with something private in it. The stand-in itself complains about
// one that could be kept or changed.
func TestNothingPrivateStaysAtCloudflare(t *testing.T) {
	throughCloudflare.Store(true)
	defer throughCloudflare.Store(false)
	h := newHostEnv(t, "Music")
	h.cf.ip = "198.51.100.7"
	var pic bytes.Buffer
	if err := png.Encode(&pic, image.NewGray(image.Rect(0, 0, 9, 9))); err != nil {
		t.Fatal(err)
	}
	h.write("Music/cover.png", pic.String())
	h.write("Music/note.txt", strings.Repeat("mail ben@example.test ", 200))
	h.a.idx.fullScan()
	h.user("ben", true, "Music")
	b := h.browser("10.0.0.1").login(netURL, "ben") // what the visitor says about its address counts for nothing
	home := h.browser("192.168.1.3").login(homeURL, "ben")
	home.want(200, "PUT", homeURL+"/api/settings", map[string]any{"public_mcp": true})

	share := func(in map[string]any) string {
		var s Share
		b.want(200, "POST", netURL+"/api/shares", in).into(t, &s)
		return s.ID
	}
	file, folder, drop := share(map[string]any{"path": "Music/note.txt"}), share(map[string]any{"path": "Music"}), share(map[string]any{"mode": "drop", "label": "in"})
	stranger := h.browser("")
	for _, u := range []string{
		netURL + "/", netURL + "/api/state", netURL + "/api/ls?path=Music", netURL + "/api/raw?path=Music/note.txt", netURL + "/api/raw?path=Music/cover.png&dl=1",
		netURL + "/api/thumb?path=Music/cover.png", netURL + "/api/thumb?path=Music/nope.png", netURL + "/api/zip?path=Music", netURL + "/api/app/state",
		netURL + "/api/shares/" + file + "/qr.png", netURL + "/v1/config", netURL + "/signin", netURL + "/nope.png", netURL + "/mcp",
		shareURL + "/s/" + file, shareURL + "/s/" + folder, shareURL + "/s/" + drop, shareURL + "/s/nope", shareURL + "/nope.zip", shareURL + "/mcp",
		shareURL + "/s/" + file + "/raw", shareURL + "/s/" + file + "/dl", shareURL + "/s/" + file + "/view", shareURL + "/s/" + folder + "/raw?p=cover.png", shareURL + "/s/" + folder + "/thumb?p=cover.png", shareURL + "/s/" + folder + "/zip",
		netURL + "/assets/app.js", netURL + "/help",
	} {
		who := b
		if strings.HasPrefix(u, shareURL) {
			who = stranger
		}
		for range 2 { // the second could come from what was kept
			g := who.send("GET", u, nil, "Accept-Encoding", "identity")
			t.Log(g.code, g.h.Get("Cache-Control"), g.h.Get("Cf-Cache-Status"), u)
		}
	}
	if g := b.send("GET", netURL+"/api/raw?path=Music/note.txt", nil, "Accept-Encoding", "gzip"); g.h.Get("Content-Encoding") != "" || g.h.Get("Content-Length") != "4400" {
		t.Fatal("changed on the way:", g.h)
	}
	var ev []struct{ IP string }
	b.want(200, "GET", netURL+"/api/shares/"+file+"/events", nil).into(t, &ev)
	if len(ev) == 0 || ev[0].IP != "198.51.100.7" {
		t.Fatal("the visitor's address:", ev)
	}
	if !strings.Contains(h.browser("").send("GET", homeURL+"/healthz", nil).body, "ok") {
		t.Fatal("the way at home")
	}
}

// What the edge cuts off after 100 seconds. It takes its time, so it runs only when asked for.
func TestQuietTunnelThroughCloudflare(t *testing.T) {
	if os.Getenv("BURROW_SLOW_TESTS") == "" {
		t.Skip("set BURROW_SLOW_TESTS=1; it takes four minutes")
	}
	throughCloudflare.Store(true)
	defer throughCloudflare.Store(false)
	h := newHostEnv(t, "Music")
	ben := h.user("ben", true, "Music")
	b := h.browser("203.0.113.9").login(netURL, "ben")
	d := h.pc("PC", false)
	b.addBySignin(netURL, d)
	wantLists(t, d.n.a.acct, myID(h.acct(ben)), "Music")
	time.Sleep(5 * time.Second)
	was, streams := h.cf.tunnels.Load(), h.cf.streams.Load()
	time.Sleep(230 * time.Second)
	if n, s := h.cf.tunnels.Load(), h.cf.streams.Load(); n != was || s != streams || h.cf.sockets.Load() != 1 {
		t.Fatalf("opened again: %d tunnels after %d, %d event streams after %d", n, was, s, streams)
	}
	wantLists(t, h.acct(ben), d.id(), "Docs")
}
