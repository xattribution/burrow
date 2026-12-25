package main

// This server as a machine of its own in its owner's Tailscale network, for whoever turns it
// on (Settings, Tailscale; docs/CONNECT.md). It runs in this process and without rights: no
// network interface, nothing on the machine changes. Two doors open there and nowhere else:
//
//   - 443 is the server under its Tailscale name, with Tailscale's certificate, for browsers
//     and as the address an app signs in at. Nobody is signed in by being in the network.
//   - tailPort is what the public port has, with this server's own certificate, which is the
//     one its owner's devices insist on.
//
// Until then there is no process, no traffic and no file. tailnet_tsnet.go has Tailscale's
// side of it, in builds with the tag "tailscale", which the container image is.

import (
	"context"
	"crypto/tls"
	"errors"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	"burrow/internal/edge"
	"burrow/internal/product"
)

const (
	tailPort = "47824"

	tailMachines = "https://login.tailscale.com/admin/machines"
	tailDNS      = "https://login.tailscale.com/admin/dns"
)

// Shorter in tests.
var (
	tailSlow     = 20 * time.Second // no answer for so long is worth a word
	tailPatience = 15 * time.Minute // for the person at Tailscale's page
	tailTwins    = 5 * time.Minute  // between looks for the machine's own Tailscale
	logoutWait   = 15 * time.Second
)

// tailLook is how things are at Tailscale's side.
type tailLook struct {
	State   string // Tailscale's own words: NeedsLogin, NeedsMachineAuth, Starting, Running...
	Login   string // the page to sign in at
	Name    string // netspline.tail1234.ts.net
	HTTPS   bool   // it gives out certificates for that name
	IP      netip.Addr
	Expires int64
	Cut     bool // no connection to Tailscale itself; the network goes on without
}

type tailNode interface {
	Look(ctx context.Context) (tailLook, error)
	Changed() <-chan struct{}
	Trouble() string // the last thing Tailscale said was wrong
	Listen(port string) (net.Listener, error)
	Cert(ctx context.Context, name string) error // gets or renews it
	GetCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error)
	Logout(ctx context.Context) error
	Close()
}

// startTailNode is nil in builds without Tailscale.
var startTailNode func(dir, name, key string) (tailNode, error)

// tailView is what an admin sees.
type tailView struct {
	State   string `json:"state"`             // off, starting, signin, approve, https, cert, on, lost
	Joined  bool   `json:"joined"`            // it has a key, so it can be turned on again without signing in
	Address string `json:"address,omitempty"` // https://netspline.tail1234.ts.net
	Page    string `json:"page,omitempty"`    // where to go on at Tailscale
	Until   int64  `json:"until,omitempty"`   // when it has to be signed in again
	Here    bool   `json:"here,omitempty"`    // this very page was opened there
	Note    string `json:"note,omitempty"`
}

type tailnet struct {
	a *App

	do sync.Mutex // one change at a time

	mu     sync.Mutex
	run    *tailRun
	joined bool
	name   string // the last one it had
	now    tailView
	ip     netip.Addr
	twin   bool // this machine has a Tailscale of its own that leads here
	note   string
}

// tailRun is one time it is on.
type tailRun struct {
	node    tailNode
	ctx     context.Context
	stop    context.CancelFunc
	done    chan struct{}
	began   time.Time
	asked   time.Time // when someone chose Connect, zero for a start by itself
	servers []*http.Server
	open    bool // the doors are

	certFor   string
	certBusy  bool
	certErr   string
	certAgain time.Time
	lostSince time.Time
}

// newTailnet is nil where there is no Tailscale in the build.
func newTailnet(a *App) *tailnet {
	if startTailNode == nil {
		return nil
	}
	t := &tailnet{a: a, name: a.st.get("tailscale_name")}
	_, err := os.Stat(t.dir())
	t.joined = t.name != "" && err == nil
	t.now.State = "off"
	return t
}

func (t *tailnet) dir() string { return filepath.Join(t.a.cfg.StateDir, "tailscale") }

func tailKey() string { return env("BURROW_TAILSCALE_KEY", "") }

// resume turns it on if it was, or if the container's settings have a key and nobody turned
// it off since. It returns at once.
func (t *tailnet) resume() {
	if t == nil {
		return
	}
	if on := t.a.st.get("tailscale"); on == "1" || on == "" && tailKey() != "" {
		go func() {
			t.do.Lock()
			defer t.do.Unlock()
			if err := t.start(false); err != nil {
				log.Printf("tailscale: %v", err)
			}
		}()
	}
}

// start runs with do held. asked: a person waits for it.
func (t *tailnet) start(asked bool) error {
	t.mu.Lock()
	on := t.run != nil
	t.mu.Unlock()
	if on || t.a.host.isClosed() {
		return nil
	}
	n, err := startTailNode(t.dir(), t.hostname(), tailKey())
	if err != nil {
		t.mu.Lock()
		t.note = "Tailscale didn't start: " + hideKey(err.Error())
		t.mu.Unlock()
		return errors.New(hideKey(err.Error()))
	}
	r := &tailRun{node: n, done: make(chan struct{}), began: time.Now()}
	if asked {
		r.asked = r.began
	}
	r.ctx, r.stop = context.WithCancel(context.Background())
	t.mu.Lock()
	t.run, t.note, t.now = r, "", tailView{State: "starting"}
	t.mu.Unlock()
	go t.follow(r)
	return nil
}

// halt runs with do held. Afterwards nothing of it is left in memory.
func (t *tailnet) halt() {
	t.mu.Lock()
	r := t.run
	t.run, t.ip, t.twin, t.now = nil, netip.Addr{}, false, tailView{State: "off"}
	t.mu.Unlock()
	if r == nil {
		return
	}
	r.stop()
	<-r.done
	for _, s := range r.servers {
		_ = s.Close()
	}
	r.node.Close()
	t.told()
	go debug.FreeOSMemory()
}

// stop is for the end of the program.
func (t *tailnet) stop() {
	if t == nil {
		return
	}
	t.do.Lock()
	defer t.do.Unlock()
	t.halt()
}

// told: what the other devices are told has changed.
func (t *tailnet) told() {
	for _, c := range t.a.accts() {
		c.publishSoon()
	}
}

func (t *tailnet) follow(r *tailRun) {
	defer close(r.done)
	var twins time.Time
	for r.ctx.Err() == nil {
		ctx, cancel := context.WithTimeout(r.ctx, 10*time.Second)
		l, err := r.node.Look(ctx)
		cancel()
		if err == nil {
			t.take(r, l)
		}
		t.mu.Lock()
		settled := t.now.State == "on" || t.now.State == "lost"
		joined := t.joined
		t.mu.Unlock()
		if !r.asked.IsZero() && time.Since(r.asked) > tailPatience { // nobody came back from Tailscale's page
			if !joined {
				go t.cancel()
				return
			}
			r.asked = time.Time{}
		}
		if settled && time.Since(twins) > tailTwins {
			twins = time.Now()
			t.lookForTwin(r.ctx)
		}
		wait := time.Second
		if settled {
			wait = 30 * time.Second
		}
		select {
		case <-r.ctx.Done():
		case <-r.node.Changed():
		case <-time.After(wait):
		}
	}
}

// take makes of l what an admin sees, and opens the doors when it is time.
func (t *tailnet) take(r *tailRun, l tailLook) {
	v := tailView{State: "starting"}
	t.mu.Lock()
	joined := t.joined
	t.mu.Unlock()
	switch l.State {
	case "Running":
		r.lostSince = time.Time{}
		r.asked = time.Time{}
		v = t.connected(r, l)
	case "NeedsMachineAuth":
		v.State, v.Page = "approve", tailMachines
	case "NeedsLogin":
		if r.lostSince.IsZero() { // it says so for a moment at every start
			r.lostSince = time.Now()
		}
		switch {
		case joined && r.asked.IsZero():
			if l.Login != "" || time.Since(r.lostSince) > 5*time.Second {
				v.State = "lost"
			}
		case l.Login != "":
			v.State, v.Page = "signin", l.Login
		case r.node.Trouble() != "":
			v.Note = "Tailscale refused this server: " + hideKey(r.node.Trouble())
		}
	default:
		r.lostSince = time.Time{}
	}
	if v.State == "starting" && v.Note == "" && time.Since(r.began) > tailSlow {
		v.Note = "Tailscale doesn't answer. This server keeps trying."
	}

	ip := netip.Addr{}
	if l.State == "Running" && r.open {
		ip = l.IP
	}
	t.mu.Lock()
	if t.run != r {
		t.mu.Unlock()
		return
	}
	news := t.ip != ip
	if t.now.State != v.State {
		log.Printf("tailscale: %s", strings.TrimSpace(v.State+" "+v.Address))
	}
	t.now, t.ip = v, ip
	t.mu.Unlock()
	if news {
		t.told()
	}
}

// connected: it is in the network.
func (t *tailnet) connected(r *tailRun, l tailLook) tailView {
	v := tailView{Until: l.Expires}
	t.mu.Lock()
	first, renamed := !t.joined, t.name != l.Name
	t.joined, t.name = true, l.Name
	t.mu.Unlock()
	if first {
		t.a.st.set("tailscale", "1")
	}
	if first || renamed {
		t.a.st.set("tailscale_name", l.Name)
	}
	if !r.open {
		if err := t.openDoors(r); err != nil {
			log.Printf("tailscale: %v", err)
			v.State, v.Note = "starting", "Tailscale: "+err.Error()
			return v
		}
	}
	if l.Cut {
		v.Note = "Tailscale itself can't be reached right now. Devices that are connected stay connected."
	}
	if !l.HTTPS {
		r.certFor = ""
		v.State, v.Page = "https", tailDNS
		return v
	}
	t.fetchCert(r, l.Name)
	t.mu.Lock()
	ready, bad := r.certFor == l.Name && !r.certBusy, r.certErr
	t.mu.Unlock()
	switch {
	case ready && bad == "":
		v.State, v.Address = "on", "https://"+l.Name
	case bad != "":
		v.State, v.Note = "cert", "Tailscale has no certificate for this server yet: "+bad
	default:
		v.State = "cert"
	}
	return v
}

// fetchCert gets the certificate before anyone needs it, and renews it in time: Tailscale
// only does either when someone connects, who then waits half a minute.
func (t *tailnet) fetchCert(r *tailRun, name string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if r.certBusy || r.certFor == name && time.Now().Before(r.certAgain) {
		return
	}
	again := r.certFor == name && r.certErr == "" // it has one that works
	r.certBusy, r.certAgain = !again, time.Now().Add(time.Hour)
	r.certFor = name
	go func() {
		ctx, cancel := context.WithTimeout(r.ctx, 5*time.Minute)
		defer cancel()
		err := r.node.Cert(ctx, name)
		t.mu.Lock()
		r.certBusy = false
		switch {
		case err == nil:
			r.certErr, r.certAgain = "", time.Now().Add(12*time.Hour)
		case r.ctx.Err() == nil:
			log.Printf("tailscale: certificate: %v", err)
			if !again { // Let's Encrypt stops answering someone who asks too often
				r.certErr, r.certAgain = trunc(err.Error(), 200), time.Now().Add(10*time.Minute)
			}
		}
		t.mu.Unlock()
	}()
}

func (t *tailnet) openDoors(r *tailRun) error {
	a := t.a
	web := a.tlsCfg.Clone()
	web.GetCertificate = r.node.GetCertificate
	for _, d := range []struct {
		port string
		h    http.Handler
		cfg  *tls.Config
	}{
		{tailPort, t.mark(a.publicRoutes()), a.tlsCfg},
		{"443", t.mark(a.host.tailFront()), web},
		{"80", http.HandlerFunc(t.toHTTPS), nil},
	} {
		ln, err := r.node.Listen(d.port)
		if err != nil {
			for _, s := range r.servers {
				_ = s.Close()
			}
			r.servers = nil
			return err
		}
		s := &http.Server{Handler: d.h, ReadHeaderTimeout: 15 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 64 << 10, ErrorLog: quietLog, HTTP2: uploadWindow}
		r.servers = append(r.servers, s)
		go func() {
			if d.cfg == nil {
				_ = s.Serve(ln)
			} else {
				_ = serveTLSOnly(s, ln, a.moreLines(d.cfg))
			}
		}()
	}
	r.open = true
	return nil
}

// toHTTPS answers whoever typed the name alone.
func (t *tailnet) toHTTPS(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Connection", "close")
	w.Header().Set("Cache-Control", "no-store")
	n := t.host()
	if n == "" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Location", "https://"+n+r.URL.RequestURI())
	w.WriteHeader(http.StatusPermanentRedirect)
}

type tailKeyCtx struct{}

func viaTailnet(r *http.Request) bool {
	v, _ := r.Context().Value(tailKeyCtx{}).(bool)
	return v
}

// mark: who asks is who has the address in the Tailscale network. There is no proxy in
// between, so whatever else a request says about that is made up.
func (t *tailnet) mark(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for k := range r.Header {
			if k == "Forwarded" || k == "X-Real-Ip" || strings.HasPrefix(k, "X-Forwarded-") || strings.HasPrefix(k, "Cf-") || strings.HasPrefix(k, "Tailscale-") {
				delete(r.Header, k)
			}
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), tailKeyCtx{}, true)))
	})
}

// tailFront is this server under its Tailscale name: the same as under the Connect server's.
func (h *hosting) tailFront() http.Handler {
	ours := h.ours()
	return edge.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if webHost(r.Host) != h.a.tail.host() {
			http.Error(w, "this server has another name", http.StatusMisdirectedRequest)
			return
		}
		ours.ServeHTTP(w, r)
	}))
}

// ---- what the rest of the server asks ----

// host is the name while it is on, else "".
func (t *tailnet) host() string {
	if t == nil {
		return ""
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.ip.IsValid() {
		return ""
	}
	return t.name
}

func (t *tailnet) hosts() []string {
	if n := t.host(); n != "" {
		return []string{n}
	}
	return nil
}

// address is the one for the owner's other devices, or "". It is a number because names
// need a setting of Tailscale's.
func (t *tailnet) address() string {
	if t == nil {
		return ""
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.ip.IsValid() || t.twin {
		return ""
	}
	return "https://" + net.JoinHostPort(t.ip.String(), tailPort)
}

// lookForTwin: Tailscale on the machine itself leads here too, and is quicker than this one
// inside the program. Two ways of one kind would be left to chance.
func (t *tailnet) lookForTwin(ctx context.Context) {
	twin := false
	for _, u := range append(t.a.homeURLs(), t.a.homesFound()...) {
		if ip, ok := hostIP(hostOf(u)); ok && inTailnet(ip) && whoAnswers(ctx, u, t.a.certPins()) == "me" {
			twin = true
			break
		}
	}
	t.mu.Lock()
	news := t.run != nil && t.twin != twin
	if news {
		t.twin = twin
	}
	t.mu.Unlock()
	if news {
		t.told()
	}
}

// only: u opens for nobody outside the owner's Tailscale network.
func (t *tailnet) only(u string) bool {
	if t == nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	p, err := url.Parse(u)
	return err == nil && t.name != "" && webHost(p.Host) == t.name
}

// hostname is what it asks to be called. Tailscale adds a number if that is taken.
func (t *tailnet) hostname() string {
	if first, rest, ok := strings.Cut(t.a.host.host, "."); ok && strings.HasSuffix(rest, ".ts.net") {
		return first
	}
	n := t.a.host.name()
	if n == "NAS" {
		return product.ID
	}
	n = strings.Trim(strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			return r
		case r >= 'A' && r <= 'Z':
			return r + 'a' - 'A'
		}
		return '-'
	}, trunc(n, 60)), "-")
	if n == "" {
		return product.ID
	}
	return n
}

func hideKey(s string) string {
	if k := tailKey(); k != "" {
		s = strings.ReplaceAll(s, k, "the key")
	}
	return s
}

// ---- for admins ----

func (t *tailnet) view(r *http.Request) *tailView {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	v := t.now
	v.Joined = t.joined
	if v.Note == "" {
		v.Note = t.note
	}
	name, own := t.name, t.a.host.host
	t.mu.Unlock()
	if v.Note == "" && v.State == "on" && strings.HasSuffix(own, ".ts.net") && own != name {
		v.Note = "BURROW_SERVE_CONNECT in the container's settings says " + own + ". Change it to https://" + name + "."
	}
	v.Here = r != nil && viaTailnet(r)
	return &v
}

func (t *tailnet) cancel() {
	t.do.Lock()
	defer t.do.Unlock()
	t.mu.Lock()
	joined, r := t.joined, t.run
	t.mu.Unlock()
	if joined && r != nil { // it only wasn't signed in again
		t.halt()
		_ = t.start(false)
		return
	}
	if joined {
		return
	}
	t.halt()
	_ = os.RemoveAll(t.dir())
}

func (t *tailnet) off() {
	t.do.Lock()
	defer t.do.Unlock()
	t.a.st.set("tailscale", "0")
	t.halt()
	t.mu.Lock()
	joined := t.joined
	t.note = ""
	t.mu.Unlock()
	if !joined {
		_ = os.RemoveAll(t.dir())
	}
}

// connect turns it on, or signs it in again, and waits a little for the page to do that at.
func (t *tailnet) connect(ctx context.Context) error {
	t.do.Lock()
	t.mu.Lock()
	r, joined := t.run, t.joined
	if r != nil && t.now.State == "lost" { // follow reads asked: a new run is simpler than sharing it
		r = nil
	}
	t.mu.Unlock()
	if r == nil {
		t.halt()
		if joined {
			t.a.st.set("tailscale", "1")
		}
		if err := t.start(true); err != nil {
			t.do.Unlock()
			return err
		}
	}
	t.do.Unlock()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end) && ctx.Err() == nil; {
		if v := t.view(nil); v.State != "starting" || v.Note != "" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	return nil
}

// remove takes the server out of the network and deletes its key.
func (t *tailnet) remove() {
	t.do.Lock()
	defer t.do.Unlock()
	t.a.st.set("tailscale", "0")
	t.mu.Lock()
	r, name, lost := t.run, t.name, t.now.State == "lost"
	t.mu.Unlock()
	note := ""
	if !lost {
		if r == nil {
			_ = t.start(false)
			t.mu.Lock()
			r = t.run
			t.mu.Unlock()
		}
		if err := t.logout(r); err != nil {
			log.Printf("tailscale: signing out: %v", err)
			note = "Tailscale didn't answer, so " + name + " is still on its list. Delete it there."
		}
	}
	t.halt()
	_ = os.RemoveAll(t.dir())
	t.a.st.set("tailscale_name", "")
	t.mu.Lock()
	t.joined, t.name, t.note = false, "", note
	if note != "" {
		t.now.Page = tailMachines
	}
	t.mu.Unlock()
}

func (t *tailnet) logout(r *tailRun) error {
	if r == nil {
		return errors.New("it isn't running")
	}
	ctx, cancel := context.WithTimeout(r.ctx, logoutWait)
	defer cancel()
	for {
		l, err := r.node.Look(ctx)
		if err != nil {
			return err
		}
		if l.State == "Running" && !l.Cut {
			return r.node.Logout(ctx)
		}
		if l.State == "NeedsLogin" && l.Login != "" { // it is off the list already
			return nil
		}
		if !sleep(ctx, 200*time.Millisecond) {
			return ctx.Err()
		}
	}
}

func (a *App) tailRoutes(m *http.ServeMux) {
	if a.tail == nil {
		return
	}
	m.HandleFunc("GET /api/app/tailscale", a.requireAdminSession(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, a.tail.view(r))
	}))
	m.HandleFunc("POST /api/app/tailscale", a.requireAdminSession(a.apiTail))
}

// apiTail: {do: connect, cancel, off or remove}.
func (a *App) apiTail(w http.ResponseWriter, r *http.Request) {
	var in struct{ Do string }
	if readJSON(r, &in) != nil || !slices.Contains([]string{"connect", "cancel", "off", "remove"}, in.Do) {
		httpErr(w, 400, "bad request")
		return
	}
	t := a.tail
	switch in.Do {
	case "connect":
		if !a.sure(w, r) { // it puts this server into someone's network
			return
		}
		if err := t.connect(r.Context()); err != nil {
			httpErr(w, 500, "Tailscale didn't start: "+err.Error())
			return
		}
	case "cancel":
		t.cancel()
	default:
		do := t.off
		if in.Do == "remove" {
			do = t.remove
		}
		if viaTailnet(r) { // this answer goes the way that ends
			v := tailView{State: "off", Joined: in.Do == "off"}
			writeJSON(w, v)
			go func() { time.Sleep(time.Second); do() }()
			return
		}
		do()
	}
	writeJSON(w, t.view(r))
}
