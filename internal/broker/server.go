package broker

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"burrow/internal/account"
	"burrow/internal/broker/site"
	"burrow/internal/edge"
	"burrow/internal/help"
	"burrow/internal/sendpage"
)

// Server is a running Connect server. Make one with New.
type Server struct {
	cfg       Config
	url       *url.URL
	hosts     []string
	st        *store
	key       []byte // signs anti-forgery tokens
	providers map[string]*provider
	handler   http.Handler

	locks   [64]sync.Mutex // by account, for anything that changes its device list
	rosters rosterCache
	held    held
	flows   flows
	hub     hub
	tunnels tunnels
	relays  relays
	nonces  nonces

	ipLimit, signinLimit, deviceLimit, relayLimit *buckets
	joinLimit, rosterLimit, sendLimit             *buckets
	passwordLimit, nameLimit                      *buckets // wrong tries, by address or browser and by username
	hashLimit                                     *buckets // password hashes, right or wrong, by address
	hashers                                       counts   // places in hashing, by address
	hashing                                       *slots   // so guessing can't take all of the processor
	noLogin                                       string   // a hash to compare when there is no such username, so the answer takes as long
	visitors                                      counts
	conns                                         counts

	metersMu sync.Mutex
	meters   map[string]*meter

	stripeMu sync.Mutex // webhook events, one at a time

	seenMu sync.Mutex
	seen   map[string]int64 // last_seen per device, written in batches
	plans  map[string]string

	ctx  context.Context
	stop context.CancelFunc
	busy atomic.Int64 // requests under way
	wg   sync.WaitGroup
	once sync.Once
}

// New opens the database and starts the housekeeping. Close stops it.
func New(cfg Config) (*Server, error) {
	u, err := cfg.check()
	if err != nil {
		return nil, err
	}
	st, err := openStore(cfg.DBPath)
	if err != nil {
		return nil, err
	}
	key, err := st.secret()
	if err != nil {
		st.db.Close()
		return nil, err
	}
	l := cfg.Limits
	s := &Server{
		cfg: cfg, url: u, st: st, key: key, hosts: []string{strings.ToLower(u.Host)},
		providers:     map[string]*provider{},
		ipLimit:       newBuckets(l.IPRate, l.IPBurst),
		signinLimit:   newBuckets(l.SigninRate, l.SigninBurst),
		deviceLimit:   newBuckets(l.DeviceRate, l.DeviceBurst),
		relayLimit:    newBuckets(l.RelayRate, l.RelayBurst),
		joinLimit:     newBuckets(l.JoinsPerHour/3600, l.JoinsPerHour),
		rosterLimit:   newBuckets(l.RosterPerMinute/60, l.RosterPerMinute),
		passwordLimit: newBuckets(l.PasswordRate, l.PasswordBurst),
		nameLimit:     newBuckets(l.NameRate, l.NameBurst),
		hashLimit:     newBuckets(l.HashRate, l.HashBurst),
		sendLimit:     newBuckets(0.5, sendRefused),
		hashing:       newSlots(2, 16),
		meters:        map[string]*meter{}, seen: map[string]int64{}, plans: map[string]string{},
	}
	for _, h := range cfg.Hosts {
		s.hosts = append(s.hosts, strings.ToLower(h))
	}
	for _, p := range cfg.Providers {
		s.providers[p.ID] = &provider{Provider: p, http: cfg.Client, now: cfg.Now}
	}
	if cfg.Passwords {
		if s.noLogin, err = s.bcrypt(randToken(32)); err != nil {
			st.db.Close()
			return nil, err
		}
	}
	s.ctx, s.stop = context.WithCancel(context.Background())
	s.handler = s.routes()
	s.wg.Add(1)
	go s.housekeeping()
	return s, nil
}

// Close ends every tunnel and event stream, writes what is only in memory and
// closes the database.
func (s *Server) Close() error {
	var err error
	s.once.Do(func() {
		s.stop()
		s.hub.closeAll()
		s.tunnels.closeAll()
		s.wg.Wait()
		// Requests that are under way still use the database. One that ends after it was closed
		// would leave its changes in a file next to it, or put them in place much later.
		for end := time.Now().Add(3 * time.Second); s.busy.Load() > 0 && time.Now().Before(end); {
			time.Sleep(5 * time.Millisecond)
		}
		s.flush()
		err = CloseDB(s.st.db)
	})
	return err
}

// CloseDB closes a database and waits for the connections someone was still using. SQLite
// writes the last changes when a connection ends, and by then another file may be in the
// database's place: a backup that was put back would be damaged by it.
func CloseDB(db *sql.DB) error {
	err := db.Close()
	for end := time.Now().Add(5 * time.Second); db.Stats().OpenConnections > 0 && time.Now().Before(end); {
		time.Sleep(2 * time.Millisecond)
	}
	return err
}

func (s *Server) now() time.Time { return s.cfg.Now() }
func (s *Server) unix() int64    { return s.cfg.Now().Unix() }

func (s *Server) lock(acct string) *sync.Mutex {
	h := sha256.Sum256([]byte(acct))
	return &s.locks[h[0]%64]
}

func (s *Server) housekeeping() {
	defer s.wg.Done()
	t := time.NewTicker(20 * time.Second)
	defer t.Stop()
	for n := 0; ; n++ {
		if n%180 == 0 { // at start and hourly
			s.tidy()
			s.refreshSubscriptions()
		}
		select {
		case <-s.ctx.Done():
			return
		case <-t.C:
		}
		s.flush()
		s.checkPlans()
	}
}

// flush writes relay counts and last-seen times. They are batched because they
// change all the time and losing twenty seconds of them in a crash costs nothing.
func (s *Server) flush() {
	type use struct {
		m     *meter
		id    string
		month string
		n     int64
	}
	var uses []use
	s.metersMu.Lock()
	for id, m := range s.meters {
		if mo, n := m.take(); n > 0 {
			uses = append(uses, use{m, id, mo, n})
		}
	}
	s.metersMu.Unlock()
	s.seenMu.Lock()
	seen := s.seen
	s.seen = map[string]int64{}
	s.seenMu.Unlock()
	if len(uses)+len(seen) == 0 {
		return
	}
	err := s.st.tx(func(t *sqlTx) error {
		for _, u := range uses {
			// the account may be gone by now
			if _, err := t.Exec(`INSERT INTO usage(account,month,bytes) SELECT id,?,? FROM accounts WHERE id=? ON CONFLICT(account,month) DO UPDATE SET bytes=bytes+excluded.bytes`, u.month, u.n, u.id); err != nil {
				return err
			}
		}
		for id, ts := range seen {
			if _, err := t.Exec(`UPDATE devices SET last_seen=max(last_seen,?) WHERE id=?`, ts, id); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		s.cfg.Logf("couldn't save relay counts: %v", err)
		for _, u := range uses {
			u.m.giveBack(u.month, u.n)
		}
	}
}

// tidy deletes what has no use anymore.
func (s *Server) tidy() {
	now := s.unix()
	const day = 24 * 3600
	for _, q := range []struct {
		sql string
		arg any
	}{
		{`DELETE FROM joins WHERE expires<?`, now},
		{`DELETE FROM web_sessions WHERE expires<?`, now},
		{`DELETE FROM login_keys WHERE expires<?`, now},
		{`DELETE FROM stripe_events WHERE ts<?`, now - 60*day},
		{`DELETE FROM usage WHERE month<?`, month(time.Unix(now-400*day, 0))},
		// removed devices, and ones that signed in but were never let in
		{`DELETE FROM devices WHERE removed>0 AND removed<?`, now - 30*day},
	} {
		if _, err := s.st.exec(q.sql, q.arg); err != nil {
			s.cfg.Logf("housekeeping: %v", err)
		}
	}
	s.dropPending(now - 30*day)
	// accounts that never got a device, never paid and have no login of their own
	if _, err := s.st.exec(`DELETE FROM accounts WHERE created<? AND customer='' AND NOT EXISTS (SELECT 1 FROM devices WHERE account=accounts.id) AND NOT EXISTS (SELECT 1 FROM entries WHERE account=accounts.id) AND NOT EXISTS (SELECT 1 FROM logins WHERE account=accounts.id)`, now-30*day); err != nil {
		s.cfg.Logf("housekeeping: %v", err)
	}
}

// dropPending forgets devices that signed in before cutoff and never made it onto a list.
func (s *Server) dropPending(cutoff int64) {
	rows, err := s.st.db.Query(`SELECT id,account FROM devices WHERE removed=0 AND signed_in<? AND last_seen<?`, cutoff, cutoff)
	if err != nil {
		return
	}
	var old [][2]string
	for rows.Next() {
		var d [2]string
		if rows.Scan(&d[0], &d[1]) == nil {
			old = append(old, d)
		}
	}
	rows.Close()
	for _, d := range old {
		mu := s.lock(d[1])
		mu.Lock()
		if r, err := s.roster(d[1]); err == nil && (r == nil || !r.Has(d[0])) {
			_, _ = s.st.exec(`DELETE FROM devices WHERE id=? AND signed_in<?`, d[0], cutoff)
		}
		mu.Unlock()
	}
}

// ---- errors ----

// fault is an error a person or program gets to see.
type fault struct {
	Status int    `json:"-"`
	Msg    string `json:"error"`
	Code   string `json:"code"`
}

func (f *fault) Error() string { return f.Msg }

func fail(status int, code, msg string) error { return &fault{status, msg, code} }

var (
	errSlow      = &fault{429, "Too many requests. Wait a moment and try again.", "slow_down"}
	errNotFound  = &fault{404, "There is nothing here.", "not_found"}
	errPending   = &fault{403, "This device isn't on the account's device list yet.", "not_on_list"}
	errRemoved   = &fault{403, "This device was removed from the account.", "removed"}
	errManager   = &fault{403, "This device isn't allowed to manage devices.", "not_manager"}
	errAgain     = &fault{403, "Sign in again to do this.", "signin_again"}
	errPlanEnded = &fault{402, "The plan has ended. Devices still reach each other on the same network.", "plan_ended"}
	errBad       = &fault{400, "The request is incomplete or malformed.", "bad_request"}
)

func (s *Server) asFault(err error) *fault {
	var f *fault
	if errors.As(err, &f) {
		return f
	}
	s.cfg.Logf("internal error: %v", err)
	return &fault{500, "Something went wrong on the server. Try again in a minute.", "internal"}
}

func (s *Server) writeErr(w http.ResponseWriter, err error) {
	f := s.asFault(err)
	if f.Status == 429 {
		w.Header().Set("Retry-After", "10")
	}
	writeJSON(w, f.Status, f)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	h := w.Header()
	h.Set("Content-Type", "application/json")
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// ---- routes ----

const (
	smallBody = 64 << 10
	entryBody = 1 << 20 // an entry is at most 256 KB, and is written as base64 twice
)

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	open := func(pattern string, f func(http.ResponseWriter, *http.Request) error) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			r.Body = http.MaxBytesReader(w, r.Body, smallBody)
			if err := f(w, r); err != nil {
				s.writeErr(w, err)
			}
		})
	}
	page := func(pattern string, f func(http.ResponseWriter, *http.Request) error) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			r.Body = http.MaxBytesReader(w, r.Body, smallBody)
			if err := f(w, r); err != nil {
				s.pageErr(w, err)
			}
		})
	}
	signed := func(pattern string, need level, f func(*call) error) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			c, err := s.authenticate(w, r, need, smallBody)
			if err == nil {
				err = f(c)
			}
			if err != nil {
				s.writeErr(w, err)
			}
		})
	}

	open("GET /healthz", func(w http.ResponseWriter, r *http.Request) error {
		if err := s.st.db.PingContext(r.Context()); err != nil {
			return err
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
		return nil
	})
	open("GET /v1/config", s.getConfig)

	signed("POST /v1/signin/redeem", unknown, s.redeem)
	signed("POST /v1/signin/device", unknown, s.deviceSignin)
	signed("POST /v1/signin/device/poll", unknown, s.devicePoll)

	signed("GET /v1/roster", known, s.getRoster)
	open("POST /v1/roster", s.postRoster) // may come from a device the entry itself introduces
	open("GET /v1/invite", s.getInvite)
	signed("POST /v1/roster/reset", pending, s.resetRoster)

	signed("GET /v1/me", listed, s.getMe)
	signed("GET /v1/devices", listed, s.getDevices)
	signed("PUT /v1/presence", listed, s.putPresence)
	signed("GET /v1/events", listed, s.getEvents)

	signed("POST /v1/joins", pending, s.postJoin)
	signed("GET /v1/joins", manager, s.getJoins)
	signed("GET /v1/joins/{id}", pending, s.getJoin)
	signed("POST /v1/joins/{id}/challenge", manager, s.challengeJoin)
	signed("POST /v1/joins/{id}/reveal", pending, s.revealJoin)
	signed("DELETE /v1/joins/{id}", pending, s.deleteJoin)

	signed("GET /v1/tunnel", listed, s.openTunnel)
	mux.HandleFunc("/r/{device}/", func(w http.ResponseWriter, r *http.Request) {
		if err := s.relay(w, r); err != nil {
			s.writeErr(w, err)
		}
	})

	signed("PUT /v1/receives", listed, s.putReceives)
	open("GET /send/{handle}", s.sendStatus)
	sendpage.Page{Name: s.cfg.Site.Name, Dir: s.cfg.Programs}.Routes(mux)
	mux.HandleFunc("POST /send/{handle}/{action}", func(w http.ResponseWriter, r *http.Request) {
		if err := s.sendTo(w, r); err != nil {
			s.writeErr(w, err)
		}
	})

	signed("POST /v1/billing/checkout", listed, s.deviceCheckout)
	signed("POST /v1/billing/portal", listed, s.devicePortal)
	signed("DELETE /v1/account", pending, s.deviceDeleteAccount)
	if s.cfg.Stripe != nil {
		mux.HandleFunc("POST /v1/stripe/webhook", func(w http.ResponseWriter, r *http.Request) {
			r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
			if err := s.stripeWebhook(w, r); err != nil {
				s.writeErr(w, err)
			}
		})
	}

	page("GET /{$}", s.landingPage)
	for _, p := range []string{"privacy", "terms", "security"} {
		page("GET /"+p, s.staticPage(p+".html"))
	}
	page("GET /l", s.staticPage("link.html"))
	open("GET /l/status", s.linkStatus)
	mux.Handle("GET /site/", site.Static())
	wiki := help.Handler(help.Options{App: s.cfg.Site.Name, Nav: []help.Link{{Text: "Start", URL: "/"}, {Text: "Account", URL: "/account"}}})
	mux.Handle("GET /help", wiki)
	mux.Handle("GET /help/", wiki)
	page("GET /llms.txt", func(w http.ResponseWriter, r *http.Request) error { return site.RenderLLMs(w, s.cfg.Site) })
	page("GET /signin", s.signinPage)
	page("POST /signin/password", s.passwordPost)
	page("GET /setup", s.setupPage)
	page("POST /setup", s.setupPost)
	page("GET /reset", s.resetPage)
	page("POST /reset", s.resetPost)
	page("GET /signin/{provider}", s.signinStart)
	page("GET /signin/{provider}/callback", s.signinCallback)
	page("POST /signin/{provider}/callback", s.signinCallback)
	page("GET /consent", s.consentPage)
	page("POST /consent", s.consentPost)
	page("GET /consent/cancel", s.consentCancel)
	page("GET /device", s.devicePage)
	page("POST /device", s.devicePost)
	page("GET /account", s.accountPage)
	page("POST /account/{action}", s.accountPost)
	open("POST /signin/apple/notify", s.appleNotify)

	page("/", func(w http.ResponseWriter, r *http.Request) error {
		if strings.HasPrefix(r.URL.Path, "/v1/") {
			s.writeErr(w, errNotFound)
			return nil
		}
		return errNotFound
	})
	return s.outer(mux)
}

// Handler serves everything but share hostnames, which need Serve.
func (s *Server) Handler() http.Handler { return s.handler }

type ctxKey int

const ipKey ctxKey = 1

func clientIP(r *http.Request) string {
	ip, _ := r.Context().Value(ipKey).(string)
	return ip
}

func (s *Server) outer(next http.Handler) http.Handler {
	return edge.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.busy.Add(1)
		defer s.busy.Add(-1)
		if s.ctx.Err() != nil { // Close waits for those that were let in before
			http.Error(w, "stopping", http.StatusServiceUnavailable)
			return
		}
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		if s.url.Scheme == "https" {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		ip := s.remoteIP(r)
		relayed := strings.HasPrefix(r.URL.Path, "/r/") // has its own limit, per device, once it is signed for
		if !relayed && r.URL.Path != "/healthz" && !s.ipLimit.allow(ipBucket(ip)) {
			s.writeErr(w, errSlow)
			return
		}
		defer func() {
			if v := recover(); v != nil {
				if v != http.ErrAbortHandler { // which only means "hang up"
					s.cfg.Logf("bug: %v\n%s", v, debug.Stack())
				}
				panic(http.ErrAbortHandler)
			}
		}()
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ipKey, ip)))
	}))
}

// remoteIP believes X-Forwarded-For only from a proxy the owner named, and then
// takes the last address no such proxy added.
func (s *Server) remoteIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	trusted := func(a string) bool {
		ip, err := netip.ParseAddr(a)
		return err == nil && slices.ContainsFunc(s.cfg.Proxies, func(p netip.Prefix) bool { return p.Contains(ip.Unmap()) })
	}
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(hops) - 1; i >= 0 && trusted(host); i-- {
		h := strings.TrimSpace(hops[i])
		if _, err := netip.ParseAddr(h); err != nil {
			break
		}
		host = h
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.Unmap().WithZone("").String()
	}
	return host
}

// tailnet6 is where Tailscale gives each machine one address, all of them in one /64.
var tailnet6 = netip.MustParsePrefix("fd7a:115c:a1e0::/48")

// ipBucket groups an IPv6 network, since one customer has all of a /64.
func ipBucket(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil || a.Is4() || tailnet6.Contains(a) {
		return ip
	}
	p, _ := a.Prefix(64)
	return p.String()
}

// ---- signed requests ----

type level int

const (
	unknown level = iota // the request carries its own keys
	known                // signed in, even if removed since: it may learn that it was
	pending              // signed in, on the list or waiting
	listed
	manager
)

type call struct {
	w      http.ResponseWriter
	r      *http.Request
	id     string
	dev    *device
	roster *account.Roster // nil before the first entry
	body   []byte
}

func (c *call) ip() string { return clientIP(c.r) }

func (c *call) json(v any) error {
	writeJSON(c.w, 200, v)
	return nil
}

func (c *call) read(v any) error { return parse(c.body, v) }

func parse(b []byte, v any) error {
	if err := json.Unmarshal(b, v); err != nil {
		return errBad
	}
	return nil
}

func readBody(w http.ResponseWriter, r *http.Request, limit int64) ([]byte, error) {
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	var big *http.MaxBytesError
	if errors.As(err, &big) {
		return nil, fail(413, "too_large", "That is too large.")
	}
	if err != nil {
		return nil, errBad
	}
	return b, nil
}

// alsoAt: r came to one of the names that come and go.
func (s *Server) alsoAt(r *http.Request) bool {
	return s.cfg.HostsNow != nil && slices.Contains(s.cfg.HostsNow(), strings.TrimSuffix(strings.ToLower(r.Host), ":443"))
}

// at is an address of this server's as r's sender reaches it.
func (s *Server) at(r *http.Request, address string) string {
	if rest, ok := strings.CutPrefix(address, s.cfg.URL); ok && s.alsoAt(r) {
		return "https://" + strings.TrimSuffix(strings.ToLower(r.Host), ":443") + rest
	}
	return address
}

// header checks what can be checked before knowing whose key it is.
func (s *Server) header(r *http.Request) (account.AuthHeader, error) {
	h, err := account.ParseAuth(r)
	if err != nil {
		if err != account.ErrAuth { // the only other reason
			return h, fail(401, "clock", "This device's clock is wrong. Set the time and try again.")
		}
		return h, fail(401, "bad_signature", "The request isn't signed.")
	}
	// a signature names the server it was meant for
	if !slices.Contains(s.hosts, strings.ToLower(r.Host)) && !s.alsoAt(r) {
		return h, fail(421, "wrong_host", "This request was meant for another server.")
	}
	return h, nil
}

func (s *Server) checkSigned(h account.AuthHeader, p account.Public, r *http.Request, body []byte, stream bool) error {
	if h.Check(p, r, body, stream) != nil {
		return fail(401, "bad_signature", "The request's signature is wrong.")
	}
	// a signature is accepted for AuthSkew on either side of its time. Only checked
	// requests are remembered, so nobody else can fill this up.
	if !s.nonces.fresh(h.ID+h.Nonce, time.Now(), 2*account.AuthSkew+time.Second) {
		return fail(401, "replayed", "This request was already made.")
	}
	return nil
}

func (s *Server) authenticate(w http.ResponseWriter, r *http.Request, need level, limit int64) (*call, error) {
	h, err := s.header(r)
	if err != nil {
		return nil, err
	}
	c := &call{w: w, r: r, id: h.ID}
	if c.body, err = readBody(w, r, limit); err != nil {
		return nil, err
	}
	if need == unknown {
		var b struct {
			Device account.Public `json:"device"`
		}
		_ = json.Unmarshal(c.body, &b)
		pub := b.Device
		if len(pub.Sign) == 0 { // polling doesn't repeat the keys
			if d := s.flows.deviceKeys(h.ID, s.now()); d != nil {
				pub = *d
			}
		}
		if pub.Valid() != nil {
			return nil, fail(400, "bad_device", "The request has no valid device keys.")
		}
		if err := s.checkSigned(h, pub, r, c.body, false); err != nil {
			return nil, err
		}
		if !s.deviceLimit.allow(h.ID) {
			return nil, errSlow
		}
		return c, nil
	}
	if err := s.identify(c, h, false); err != nil {
		return nil, err
	}
	if !s.deviceLimit.allow(h.ID) {
		return nil, errSlow
	}
	return c, c.require(need)
}

// identify finds the signing device and checks its signature.
func (s *Server) identify(c *call, h account.AuthHeader, stream bool) error {
	d, err := s.st.device(h.ID)
	if err != nil {
		return err
	}
	if d == nil {
		return fail(401, "unknown_device", "This device isn't signed in.")
	}
	if err := s.checkSigned(h, d.Public, c.r, c.body, stream); err != nil {
		return err
	}
	if err := s.active(d.Account, d.ID); err != nil {
		return err
	}
	c.dev = d
	s.touch(d.ID)
	c.roster, err = s.roster(d.Account)
	return err
}

// stillOn looks again, for a stream that was just registered. Whoever cuts off a removed
// or turned off device may have looked just before.
func (s *Server) stillOn(acct, id string) error {
	if r, err := s.roster(acct); err != nil || r == nil || !r.Has(id) {
		return errRemoved
	}
	return s.active(acct, id)
}

func (c *call) require(need level) error {
	on := c.roster != nil && c.roster.Has(c.id)
	switch {
	case need == known:
		return nil
	case c.dev.Removed > 0 && !on:
		return errRemoved
	case need >= listed && !on:
		return errPending
	case need == manager && !c.roster.Devices[c.id].Manager:
		return errManager
	}
	return nil
}

func (s *Server) touch(id string) {
	s.seenMu.Lock()
	s.seen[id] = s.unix()
	s.seenMu.Unlock()
}

func (s *Server) getConfig(w http.ResponseWriter, r *http.Request) error {
	writeJSON(w, 200, map[string]any{
		"name": s.cfg.Site.Name, "version": s.cfg.Version, "links_domain": s.cfg.LinksDomain,
		"providers": s.providerIDs(), "self_hosted": s.cfg.Stripe == nil, "relays": append([]string{}, s.cfg.Relays...), "stun": s.stunServers(),
	})
	return nil
}

func (s *Server) providerIDs() []string {
	ids := []string{}
	for _, p := range s.cfg.Providers {
		ids = append(ids, p.ID)
	}
	if s.cfg.People != nil && s.cfg.Ways != nil {
		ids = append(ids, s.cfg.Ways()...)
	}
	if s.cfg.Passwords || s.cfg.People != nil {
		ids = append(ids, byPassword)
	}
	if s.cfg.Dev {
		ids = append(ids, "dev")
	}
	return ids
}

// mac signs small values the browser carries, separated by purpose.
func (s *Server) mac(purpose, v string) string {
	h := hmac.New(sha256.New, s.key)
	h.Write([]byte(purpose + "\x00" + v))
	return hex.EncodeToString(h.Sum(nil))
}

// ---- pages ----

// landingPage of a server nobody can sign in to yet is the page that changes that.
func (s *Server) landingPage(w http.ResponseWriter, r *http.Request) error {
	if s.onlyPasswords() {
		if first, err := s.firstLaunch(); err != nil {
			return err
		} else if first {
			return seeOther(w, "/setup")
		}
	}
	return s.render(w, 200, "landing.html", s.cfg.Site)
}

func (s *Server) staticPage(name string) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error { return s.render(w, 200, name, s.cfg.Site) }
}

func (s *Server) render(w http.ResponseWriter, status int, name string, data any) error {
	// Render has answered already if it fails, so this is only for the log
	if err := site.Render(w, status, name, data); err != nil {
		s.cfg.Logf("page %s: %v", name, err)
	}
	return nil
}

func (s *Server) pageErr(w http.ResponseWriter, err error) {
	f := s.asFault(err)
	title := "That didn't work"
	switch f.Code {
	case "not_found":
		title = "Page not found"
	case "no_account":
		title = "No account yet"
	case "expired":
		title = "Start again"
	}
	_ = s.render(w, f.Status, "message.html", site.Message{Site: s.cfg.Site, Title: title, Body: f.Msg})
}

// ---- listening ----

func (s *Server) httpServer(h http.Handler) *http.Server {
	return &http.Server{
		Handler: h, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute,
		// streams lift these for themselves
		ReadTimeout: time.Minute, WriteTimeout: time.Minute,
		MaxHeaderBytes: 32 << 10, ErrorLog: log.New(io.Discard, "", 0),
		BaseContext: func(net.Listener) context.Context { return s.ctx },
	}
}

// ServePlain serves the API and pages as plain HTTP on ln, for a reverse proxy that
// does TLS, until ctx ends. Share hostnames can't work this way.
func (s *Server) ServePlain(ctx context.Context, ln net.Listener) error {
	return s.run(ctx, s.httpServer(s.handler), ln)
}

// Serve is the whole server on one TLS port, until ctx ends. Connections for the
// server's own name use conf's certificate. Connections for a share hostname go to
// that device untouched, whatever is inside.
func (s *Server) Serve(ctx context.Context, ln net.Listener, conf *tls.Config) error {
	own := &sniListener{Listener: ln, s: s, ch: make(chan net.Conn), done: make(chan struct{})}
	go own.acceptLoop()
	return s.run(ctx, s.httpServer(s.handler), tls.NewListener(own, conf))
}

func (s *Server) run(ctx context.Context, srv *http.Server, ln net.Listener) error {
	defer ln.Close()
	if s.cfg.Dev && !loopbackName(hostOf(ln.Addr())) {
		return errors.New("the developer sign-in has no password, so the server must listen on 127.0.0.1")
	}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	case <-s.ctx.Done():
	}
	// event streams and relays don't finish by themselves; short requests get to
	s.hub.closeAll()
	c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if srv.Shutdown(c) != nil {
		srv.Close()
	}
	return nil
}

func hostOf(a net.Addr) string {
	h, _, _ := net.SplitHostPort(a.String())
	return h
}

func (s *Server) stunServers() []string {
	if s.cfg.STUNNow != nil {
		return append([]string{}, s.cfg.STUNNow()...)
	}
	return append([]string{}, s.cfg.STUN...)
}
