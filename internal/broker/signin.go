package broker

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"burrow/internal/account"
	"burrow/internal/broker/site"
	"burrow/internal/product"
)

// Signing in, in four steps:
//
//  1. An app opens /signin in the browser, naming its device and a PKCE challenge
//     (or a person types a code from a screen without a browser at /device).
//  2. Google or Apple says who the person is.
//  3. A page here names the device and asks. Without that click, a link someone
//     else made could connect their device to your account while you look on.
//  4. The app gets a one-time code and trades it, signed with the device's key.
//
// All of it is held in memory: it lives for minutes, and a restart only means
// starting again.

const (
	flowTTL    = 10 * time.Minute
	codeTTL    = 2 * time.Minute
	flowMax    = 20000
	pollEvery  = 5
	userLetter = "BCDFGHJKLMNPQRSTVWXZ" // no vowels: no words, and nothing that looks like a digit
)

// ask is what a sign-in is for.
type ask struct {
	Device    string // id; "" when signing in on the web only
	Kind      string // "" if the app didn't say
	Challenge string
	Redirect  string // exact, checked
	State     string
	UserCode  string // set instead of Redirect for a screen without a browser
	Add       bool   // the app can be put on the list by the server's own device (Config.People)
}

type flow struct {
	ask
	provider, nonce, verifier string
	runs                      bool   // the person runs this server
	browser                   string // the cookie of the browser that started
	apple                     string // the same for Apple's cross-site POST
	who                       *who   // set once the provider answered
	next                      string // where the website goes on, instead of the account page
	expires                   time.Time
}

type grant struct {
	who       *who
	device    string
	kind      string
	challenge string
	add       bool
	expires   time.Time
}

// userCode is a waiting screen without a browser.
type userCode struct {
	id      string
	pub     account.Public
	kind    string
	ip      string
	expires time.Time
	who     *who // set when the person said yes
	denied  bool
}

type flows struct {
	mu       sync.Mutex
	started  map[string]*flow  // by the state sent to the provider
	consents map[string]*flow  // waiting for the click
	grants   map[string]*grant // by code
	codes    map[string]*userCode
	swept    time.Time
}

func (f *flows) sweep(now time.Time) {
	if f.started == nil {
		f.started, f.consents, f.grants, f.codes = map[string]*flow{}, map[string]*flow{}, map[string]*grant{}, map[string]*userCode{}
	}
	if now.Sub(f.swept) < 10*time.Second && len(f.started)+len(f.consents)+len(f.codes) < flowMax {
		return
	}
	f.swept = now
	for k, v := range f.started {
		if now.After(v.expires) {
			delete(f.started, k)
		}
	}
	for k, v := range f.consents {
		if now.After(v.expires) {
			delete(f.consents, k)
		}
	}
	for k, v := range f.grants {
		if now.After(v.expires) {
			delete(f.grants, k)
		}
	}
	for k, v := range f.codes {
		if now.After(v.expires) {
			delete(f.codes, k)
		}
	}
}

func (f *flows) full() bool { return len(f.started)+len(f.consents)+len(f.codes) >= flowMax }

// deviceKeys finds the keys of a device that polls, which doesn't repeat them.
func (f *flows) deviceKeys(id string, now time.Time) *account.Public {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.codes {
		if c.id == id && now.Before(c.expires) {
			p := c.pub
			return &p
		}
	}
	return nil
}

var (
	errExpired = fail(410, "expired", "This sign-in has expired. Start again from the app.")
	errBusy    = fail(503, "busy", "The server is busy. Try again in a minute.")
	errBadLink = fail(400, "bad_link", "This sign-in link isn't complete. Start again from the app.")
)

func validKind(k string) bool {
	switch k {
	case "windows", "mac", "linux", "nas", "android", "ios", "web":
		return true
	}
	return false
}

// checkRedirect allows a program on this same computer and the phone app, exactly.
func checkRedirect(s string) bool {
	if s == product.Links+"signin" || s == "burrow://signin" { // the second is the Burrow edition of the phone app
		return true
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.User != nil || u.Opaque != "" ||
		u.Fragment != "" || u.RawQuery != "" || !strings.HasPrefix(u.Path, "/") || strings.ContainsAny(s, "\\#?") {
		return false
	}
	port, err := strconv.Atoi(u.Port())
	// written any other way it could mean something else to a browser
	return err == nil && port > 0 && port < 65536 && strings.HasPrefix(s, "http://127.0.0.1:"+strconv.Itoa(port)+"/")
}

func (s *Server) parseAsk(q url.Values) (ask, error) {
	if c := q.Get("user_code"); c != "" {
		id := normalCode(c)
		s.flows.mu.Lock()
		defer s.flows.mu.Unlock()
		s.flows.sweep(s.now())
		u := s.flows.codes[id]
		if u == nil || u.who != nil || u.denied || s.now().After(u.expires) {
			return ask{}, errExpired
		}
		return ask{Device: u.id, Kind: u.kind, UserCode: id}, nil
	}
	if q.Get("device") == "" && q.Get("redirect") == "" {
		return ask{}, nil // only the website
	}
	a := ask{Device: q.Get("device"), Kind: q.Get("kind"), Challenge: q.Get("challenge"), Redirect: q.Get("redirect"), State: q.Get("state"), Add: q.Get("add") == "1" && s.cfg.People != nil}
	id, err := hex.DecodeString(a.Device)
	ch, cerr := base64.RawURLEncoding.DecodeString(a.Challenge)
	if err != nil || len(id) != account.IDLen || strings.ToLower(a.Device) != a.Device || cerr != nil || len(ch) != 32 ||
		!checkRedirect(a.Redirect) || len(a.State) < 8 || len(a.State) > 512 || (a.Kind != "" && !validKind(a.Kind)) {
		return ask{}, errBadLink
	}
	return a, nil
}

func (s *Server) signinRate(r *http.Request) error {
	if !s.signinLimit.allow(ipBucket(clientIP(r))) {
		return errSlow
	}
	return nil
}

// ---- cookies ----

func (s *Server) cookieName(n string) string {
	if s.url.Scheme == "https" {
		return "__Host-burrow_" + n // only this exact host can set it, so no other site can plant one
	}
	return "burrow_" + n
}

func (s *Server) setCookie(w http.ResponseWriter, name, value string, age time.Duration, site http.SameSite) {
	c := &http.Cookie{Name: s.cookieName(name), Value: value, Path: "/", HttpOnly: true, Secure: s.url.Scheme == "https", SameSite: site, MaxAge: int(age / time.Second)}
	if age <= 0 {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

func (s *Server) cookie(r *http.Request, name string) string {
	c, err := r.Cookie(s.cookieName(name))
	if err != nil || len(c.Value) < 20 || len(c.Value) > 100 {
		return ""
	}
	return c.Value
}

// browser names this browser while it signs in, so a sign-in started in one can't
// be finished in another.
func (s *Server) browser(w http.ResponseWriter, r *http.Request) string {
	v := s.cookie(r, "browser")
	if v == "" {
		v = randToken(24)
	}
	s.setCookie(w, "browser", v, time.Hour, http.SameSiteLaxMode)
	return v
}

func same(a, b string) bool { return a != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

// checkForm refuses a form this server didn't put in this browser.
func (s *Server) checkForm(r *http.Request, secret string) error {
	if r.ParseForm() != nil {
		return errBad
	}
	if o := r.Header.Get("Origin"); o != "" && o != "null" && o != s.at(r, s.cfg.URL) && !s.cfg.Dev {
		return fail(403, "bad_form", "That form came from another website.")
	}
	if secret == "" || !same(r.PostForm.Get("csrf"), s.mac("form", secret)) {
		return fail(403, "bad_form", "This page is out of date. Go back, reload it and try again.")
	}
	return nil
}

// ---- pages ----

func (s *Server) signinPage(w http.ResponseWriter, r *http.Request) error {
	a, err := s.parseAsk(r.URL.Query())
	if err != nil {
		return err
	}
	return s.renderSignin(w, r, a, r.URL.RawQuery, "")
}

func (s *Server) renderSignin(w http.ResponseWriter, r *http.Request, a ask, query, msg string) error {
	if s.cfg.People != nil {
		return s.hostSignin(w, r, a, query)
	}
	if len(s.cfg.Providers) == 0 && !s.cfg.Passwords && msg == "" { // only the developer sign-in: nothing to choose
		return seeOther(w, withQuery("/signin/dev", query))
	}
	first, err := s.firstLaunch()
	if err != nil {
		return err
	}
	if first && s.onlyPasswords() {
		return seeOther(w, withQuery("/setup", query))
	}
	d := site.SignIn{Site: s.cfg.Site, DeviceKind: a.Kind, Error: msg}
	for _, p := range s.cfg.Providers {
		d.Providers = append(d.Providers, site.Provider{ID: p.ID, URL: withQuery("/signin/"+p.ID, query)})
	}
	if first {
		d.Setup = withQuery("/setup", query)
	} else if s.cfg.Passwords {
		d.Password, d.CSRF = withQuery("/signin/password", query), s.mac("form", s.browser(w, r))
	}
	status := 200
	if msg != "" {
		status = 400
	}
	return s.render(w, status, "signin.html", d)
}

func (s *Server) callbackURL(provider string) string {
	return s.cfg.URL + "/signin/" + provider + "/callback"
}

// signinStart sends the browser to the provider.
func (s *Server) signinStart(w http.ResponseWriter, r *http.Request) error {
	if err := s.signinRate(r); err != nil {
		return err
	}
	id := r.PathValue("provider")
	if id == byPassword && s.cfg.Passwords {
		a, err := s.parseAsk(r.URL.Query())
		if err != nil {
			return err
		}
		return s.passwordPage(w, r, a, "", "", 200)
	}
	p := s.providers[id]
	dev := id == "dev" && s.cfg.Dev
	if p == nil && !dev {
		if id == "google" || id == "apple" || id == byPassword { // chosen in the app, but not set up on this server
			w.Header().Set("Location", "/signin?"+r.URL.RawQuery)
			w.WriteHeader(http.StatusSeeOther)
			return nil
		}
		return errNotFound
	}
	a, err := s.parseAsk(r.URL.Query())
	if err != nil {
		return err
	}
	f := &flow{ask: a, provider: id, nonce: randToken(24), verifier: randToken(32), browser: s.browser(w, r), expires: s.now().Add(flowTTL)}
	if dev {
		if !loopbackIP(clientIP(r)) {
			return errNotFound
		}
		as := r.URL.Query().Get("as")
		if as == "" {
			as = "you@localhost"
		}
		f.who = &who{Iss: "dev", Sub: as, Provider: "dev", Email: as}
		return s.vouched(w, r, f)
	}
	if p.FormPost {
		// Apple's answer is a POST from their site, which carries no ordinary cookie
		f.apple = randToken(24)
		s.setCookie(w, "apple", f.apple, flowTTL, http.SameSiteNoneMode)
	}
	state := randToken(24)
	s.flows.mu.Lock()
	s.flows.sweep(s.now())
	if s.flows.full() {
		s.flows.mu.Unlock()
		return errBusy
	}
	s.flows.started[state] = f
	s.flows.mu.Unlock()
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, p.authURL(s.callbackURL(id), state, f.nonce, s256(f.verifier)), http.StatusSeeOther)
	return nil
}

func loopbackIP(ip string) bool { return loopbackName(ip) }

func (s *Server) signinCallback(w http.ResponseWriter, r *http.Request) error {
	p := s.providers[r.PathValue("provider")]
	if p == nil {
		return errNotFound
	}
	if err := s.signinRate(r); err != nil {
		return err
	}
	if p.FormPost != (r.Method == "POST") {
		return errBad
	}
	if r.ParseForm() != nil {
		return errBad
	}
	q := r.Form
	state := q.Get("state")
	s.flows.mu.Lock()
	f := s.flows.started[state]
	delete(s.flows.started, state) // once, whatever comes of it
	s.flows.mu.Unlock()
	if f == nil || f.provider != p.ID || s.now().After(f.expires) {
		return errExpired
	}
	// the answer has to arrive in the browser that asked
	if p.FormPost {
		if !same(s.cookie(r, "apple"), f.apple) {
			return errExpired
		}
		s.setCookie(w, "apple", "", 0, http.SameSiteNoneMode)
	} else if !same(s.cookie(r, "browser"), f.browser) {
		return errExpired
	}
	if q.Get("error") != "" || q.Get("code") == "" {
		if f.Redirect == "" {
			return fail(400, "canceled", "Signing in was canceled. You can close this page.")
		}
		http.Redirect(w, r, back(f.ask, url.Values{"error": {"access_denied"}}), http.StatusSeeOther)
		return nil
	}
	who, err := p.exchange(r.Context(), q.Get("code"), s.callbackURL(p.ID), f.verifier, f.nonce)
	if err != nil {
		s.cfg.Logf("sign-in with %s: %v", p.ID, err)
		return fail(502, "failed", "Signing in didn't work. Start again, and if it keeps failing, tell the person who runs this server.")
	}
	f.who = who
	return s.vouched(w, r, f)
}

// vouched goes on once it is known who the person is.
func (s *Server) vouched(w http.ResponseWriter, r *http.Request, f *flow) error {
	w.Header().Set("Cache-Control", "no-store")
	if f.Device == "" {
		return s.webSignin(w, r, f)
	}
	id := randToken(24)
	s.flows.mu.Lock()
	s.flows.sweep(s.now())
	if s.flows.full() {
		s.flows.mu.Unlock()
		return errBusy
	}
	f.expires = s.now().Add(flowTTL)
	s.flows.consents[id] = f
	s.flows.mu.Unlock()
	http.Redirect(w, r, "/consent?id="+id, http.StatusSeeOther)
	return nil
}

// consent finds the sign-in this browser is being asked about.
func (s *Server) consent(r *http.Request, take bool) (string, *flow, error) {
	id := r.URL.Query().Get("id")
	s.flows.mu.Lock()
	defer s.flows.mu.Unlock()
	f := s.flows.consents[id]
	if f == nil || s.now().After(f.expires) || !same(s.cookie(r, "browser"), f.browser) {
		return "", nil, errExpired
	}
	if take {
		delete(s.flows.consents, id)
	}
	return id, f, nil
}

func (s *Server) consentPage(w http.ResponseWriter, r *http.Request) error {
	id, f, err := s.consent(r, false)
	if err != nil {
		return err
	}
	email := f.who.Email
	if email == "" {
		email = "Your account"
	}
	again := ""
	if s.cfg.People != nil {
		q := f.ask.query()
		q.Set("again", "1")
		again = withQuery("/signin", q.Encode())
	}
	return s.render(w, 200, "consent.html", site.Consent{
		Site: s.cfg.Site, DeviceKind: f.Kind, Email: email, Again: again, Add: f.Add, Runs: f.runs,
		CSRF:   s.mac("form", f.browser+id),
		Action: "/consent?id=" + id, Cancel: template.URL("/consent/cancel?id=" + id),
	})
}

func (s *Server) consentPost(w http.ResponseWriter, r *http.Request) error {
	id, f, err := s.consent(r, false)
	if err != nil {
		return err
	}
	if err := s.checkForm(r, f.browser+id); err != nil {
		return err
	}
	if _, f, err = s.consent(r, true); err != nil { // clicked twice: the first counts
		return err
	}
	now := s.now()
	if f.UserCode != "" {
		s.flows.mu.Lock()
		u := s.flows.codes[f.UserCode]
		ok := u != nil && u.id == f.Device && u.who == nil && !u.denied && now.Before(u.expires)
		if ok {
			u.who = f.who
			u.expires = now.Add(codeTTL)
		}
		s.flows.mu.Unlock()
		if !ok {
			return errExpired
		}
		return s.render(w, 200, "message.html", site.Message{Site: s.cfg.Site, Title: "Signed in", Body: "The device continues by itself in a few seconds. You can close this page."})
	}
	code := randToken(32)
	s.flows.mu.Lock()
	s.flows.grants[code] = &grant{who: f.who, device: f.Device, kind: f.Kind, challenge: f.Challenge, add: f.Add, expires: now.Add(codeTTL)}
	s.flows.mu.Unlock()
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Location", back(f.ask, url.Values{"code": {code}}))
	w.WriteHeader(http.StatusSeeOther)
	return nil
}

func (s *Server) consentCancel(w http.ResponseWriter, r *http.Request) error {
	_, f, err := s.consent(r, true)
	if err != nil {
		return err
	}
	if f.UserCode != "" {
		s.flows.mu.Lock()
		if u := s.flows.codes[f.UserCode]; u != nil && u.who == nil {
			u.denied = true
		}
		s.flows.mu.Unlock()
		return s.render(w, 200, "message.html", site.Message{Site: s.cfg.Site, Title: "Canceled", Body: "The device was not signed in. You can close this page."})
	}
	w.Header().Set("Location", back(f.ask, url.Values{"error": {"access_denied"}}))
	w.WriteHeader(http.StatusSeeOther)
	return nil
}

// back is where the app is waiting. Redirect was checked and has no query of its own.
func back(a ask, q url.Values) string {
	q.Set("state", a.State)
	return a.Redirect + "?" + q.Encode()
}

// ---- screens without a browser ----

func normalCode(c string) string {
	return strings.Map(func(r rune) rune {
		if strings.ContainsRune(userLetter, r) {
			return r
		}
		return -1
	}, strings.ToUpper(c))
}

func (s *Server) devicePage(w http.ResponseWriter, r *http.Request) error {
	return s.renderDevice(w, r, 200, "", "")
}

func (s *Server) renderDevice(w http.ResponseWriter, r *http.Request, status int, code, msg string) error {
	return s.render(w, status, "device.html", site.Device{Site: s.cfg.Site, CSRF: s.mac("form", s.browser(w, r)), Code: code, Error: msg})
}

func (s *Server) devicePost(w http.ResponseWriter, r *http.Request) error {
	if err := s.signinRate(r); err != nil { // before looking at the code: this is what stops guessing
		return err
	}
	if err := s.checkForm(r, s.cookie(r, "browser")); err != nil {
		return err
	}
	typed := r.PostForm.Get("user_code")
	if len(typed) > 40 {
		return errBad
	}
	q := url.Values{"user_code": {normalCode(typed)}}
	if _, err := s.parseAsk(q); err != nil || q.Get("user_code") == "" {
		return s.renderDevice(w, r, 400, typed, "That code isn't right or has expired. Check the device's screen and try again.")
	}
	w.Header().Set("Location", "/signin?"+q.Encode())
	w.WriteHeader(http.StatusSeeOther)
	return nil
}

func (s *Server) deviceSignin(c *call) error {
	var in struct {
		Device account.Public `json:"device"`
		Kind   string         `json:"kind"`
	}
	if c.read(&in) != nil || !validKind(in.Kind) || in.Device.ID() != c.id {
		return errBad
	}
	if err := s.signinRate(c.r); err != nil {
		return err
	}
	now := s.now()
	code := randFrom(userLetter, 8)
	u := &userCode{id: c.id, pub: in.Device, kind: in.Kind, ip: c.ip(), expires: now.Add(flowTTL)}
	s.flows.mu.Lock()
	s.flows.sweep(now)
	for k, v := range s.flows.codes { // one at a time per device
		if v.id == c.id {
			delete(s.flows.codes, k)
		}
	}
	full := s.flows.full()
	if !full {
		s.flows.codes[code] = u
	}
	s.flows.mu.Unlock()
	if full {
		return errBusy
	}
	return c.json(map[string]any{"user_code": code[:4] + "-" + code[4:], "verify_url": s.at(c.r, s.cfg.URL+"/device"), "poll_seconds": pollEvery, "expires": u.expires.Unix()})
}

func (s *Server) devicePoll(c *call) error {
	var in struct {
		UserCode string `json:"user_code"`
	}
	if c.read(&in) != nil {
		return errBad
	}
	id := normalCode(in.UserCode)
	s.flows.mu.Lock()
	u := s.flows.codes[id]
	if u == nil || u.id != c.id || s.now().After(u.expires) {
		s.flows.mu.Unlock()
		return fail(410, "expired", "The code has expired. Get a new one.")
	}
	if !u.denied && u.who == nil {
		s.flows.mu.Unlock()
		writeJSON(c.w, 202, map[string]string{"status": "waiting"})
		return nil
	}
	delete(s.flows.codes, id)
	s.flows.mu.Unlock()
	if u.denied {
		return fail(403, "denied", "Signing in was canceled.")
	}
	return s.bind(c, u.who, u.pub, u.kind, false) // someone else could have asked for the code, so a device approves
}

// ---- binding the device to the account ----

func (s *Server) redeem(c *call) error {
	var in struct {
		Code     string         `json:"code"`
		Verifier string         `json:"verifier"`
		Device   account.Public `json:"device"`
		Kind     string         `json:"kind"`
	}
	if c.read(&in) != nil || !validKind(in.Kind) {
		return errBad
	}
	if err := s.signinRate(c.r); err != nil {
		return err
	}
	s.flows.mu.Lock()
	g := s.flows.grants[in.Code]
	delete(s.flows.grants, in.Code) // a code that leaked is spent by the first try, right or wrong
	s.flows.mu.Unlock()
	if g == nil || s.now().After(g.expires) || g.device != c.id || !same(s256(in.Verifier), g.challenge) {
		return fail(400, "bad_code", "That sign-in has expired or was already used. Start again.")
	}
	if g.kind != "" && g.kind != in.Kind {
		return fail(400, "bad_kind", "This isn't the kind of device that was approved.")
	}
	return s.bind(c, g.who, in.Device, in.Kind, g.add)
}

// bind; add: the person said on this server's page that the device is theirs, and the browser
// went back to that same device. The program around this server is on the list and has
// everything on it, so it lets the device in and nobody has to approve it once more.
func (s *Server) bind(c *call, w *who, pub account.Public, kind string, add bool) error {
	a, r, err := s.enroll(w, pub, kind)
	if err != nil {
		return err
	}
	name, provider, _, err := s.shown(a)
	if err != nil {
		return err
	}
	n := 0
	if r != nil {
		n = len(r.Devices)
	}
	out := map[string]any{"account": a.ID, "email": name, "provider": provider, "devices": n}
	if n > 0 && s.cfg.ApproveAt != "" {
		out["approve_at"] = s.at(c.r, s.cfg.ApproveAt)
	}
	if add && n > 0 && w.Iss == issHost {
		if err := s.cfg.People.Admit(c.r.Context(), w.Sub, pub, kind); err != nil {
			s.cfg.Logf("a new device has to be approved by hand: %v", err)
		} else {
			out["added"] = true
		}
	}
	return c.json(out)
}

// enroll puts a device on the account of whoever signed in, which it makes if there is
// none yet. The list comes back too, nil before its first entry.
func (s *Server) enroll(w *who, pub account.Public, kind string) (*acct, *account.Roster, error) {
	now := s.unix()
	a, err := s.whose(w)
	if err != nil {
		return nil, nil, err
	}
	if a == nil {
		// Two devices of a new account may get here at once: the second finds the first's.
		if _, err := s.st.exec(`INSERT INTO accounts(id,iss,sub,provider,email,created,trial_end) VALUES(?,?,?,?,?,?,?) ON CONFLICT(iss,sub) DO NOTHING`,
			hex.EncodeToString(account.Random(10)), w.Iss, w.Sub, w.Provider, w.Email, now, now+int64(s.cfg.Trial/time.Second)); err != nil {
			return nil, nil, err
		}
		if a, err = s.st.acctWhere(`iss=? AND sub=?`, w.Iss, w.Sub); err != nil {
			return nil, nil, err
		}
		if a == nil {
			return nil, nil, errBusy
		}
	}
	mu := s.lock(a.ID)
	mu.Lock()
	defer mu.Unlock()
	if _, err := s.whose(w); err != nil { // the password may have changed while waiting for the lock
		return nil, nil, err
	}
	r, err := s.roster(a.ID)
	if err != nil {
		return nil, nil, err
	}
	if r != nil && r.Removed(pub.ID()) {
		return nil, nil, fail(409, "new_identity", "This device was removed from the account. It has to join again as a new device.")
	}
	if d, err := s.st.device(pub.ID()); err != nil {
		return nil, nil, err
	} else if d != nil && d.Account != a.ID {
		if err := s.leaves(d); err != nil {
			return nil, nil, err
		}
	}
	err = s.st.tx(func(t *sqlTx) error {
		if w.Email != "" && w.Iss == a.Iss { // not a login someone added to their Google account
			if _, err := t.Exec(`UPDATE accounts SET email=? WHERE id=?`, w.Email, a.ID); err != nil {
				return err
			}
			a.Email = w.Email
		}
		return s.putDevice(t, a.ID, pub, kind, now)
	})
	if err != nil {
		return nil, nil, err
	}
	return a, r, nil
}

// appleNotify takes Apple's word that someone stopped using Apple to sign in here.
// Nothing is deleted: their devices don't depend on Apple once they are on the
// list. The browser sessions end.
func (s *Server) appleNotify(w http.ResponseWriter, r *http.Request) error {
	p := s.providers["apple"]
	if p == nil {
		return errNotFound
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return errBad
	}
	var in struct {
		Payload string `json:"payload"`
	}
	if parse(body, &in) != nil {
		return errBad
	}
	c, err := p.verify(r.Context(), in.Payload)
	if err != nil {
		return fail(400, "bad_signature", "The notification isn't from Apple.")
	}
	var ev struct{ Type, Sub string }
	if json.Unmarshal([]byte(c.Events), &ev) != nil {
		return errBad
	}
	if ev.Type == "consent-revoked" || ev.Type == "account-delete" || ev.Type == "account-deleted" {
		if _, err := s.st.exec(`DELETE FROM web_sessions WHERE account IN (SELECT id FROM accounts WHERE iss=? AND sub=?)`, p.Issuer, ev.Sub); err != nil {
			return err
		}
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
	return nil
}

// ---- the account page ----

const webSessionTTL = 12 * time.Hour

func (s *Server) webSignin(w http.ResponseWriter, r *http.Request, f *flow) error {
	a, err := s.whose(f.who)
	if err != nil {
		return err
	}
	if a == nil {
		return fail(404, "no_account", "You don't have a "+s.cfg.Site.Name+" account yet. Install the app and sign in there first.")
	}
	mu := s.lock(a.ID)
	mu.Lock()
	defer mu.Unlock()
	if _, err := s.whose(f.who); err != nil { // the password may have changed while waiting for the lock
		return err
	}
	id := randToken(32)
	now := s.unix()
	if _, err := s.st.exec(`INSERT INTO web_sessions(hash,account,created,expires) VALUES(?,?,?,?)`, sha(id), a.ID, now, now+int64(webSessionTTL/time.Second)); err != nil {
		return err
	}
	s.setCookie(w, "session", id, webSessionTTL, http.SameSiteLaxMode)
	to := f.next
	if to == "" {
		to = "/account"
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
	return nil
}

type webSession struct {
	id      string
	acct    *acct
	created int64
}

func (s *Server) webSession(r *http.Request) (*webSession, error) {
	id := s.cookie(r, "session")
	if id == "" {
		return nil, nil
	}
	ws := &webSession{id: id}
	var acctID string
	err := s.st.db.QueryRow(`SELECT account,created FROM web_sessions WHERE hash=? AND expires>?`, sha(id), s.unix()).Scan(&acctID, &ws.created)
	if errors.Is(err, errNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if ws.acct, err = s.st.account(acctID); err != nil || ws.acct == nil {
		return nil, err
	}
	return ws, nil
}

func (ws *webSession) recent(now int64) bool {
	return now-ws.created <= int64(recentSignin/time.Second)
}

func (s *Server) accountPage(w http.ResponseWriter, r *http.Request) error {
	ws, err := s.webSession(r)
	if err != nil {
		return err
	}
	if ws == nil {
		return s.renderSignin(w, r, ask{}, "", "")
	}
	notice := ""
	if r.URL.Query().Get("paid") == "1" {
		notice = "Thank you. Your plan can take a minute to show here."
		if s.plan(ws.acct).State == "active" {
			notice = "Your plan is active."
		}
	}
	switch r.URL.Query().Get("done") {
	case "setup":
		notice = "Your login is ready. Now open " + s.cfg.Site.Name + " on a device, choose Use my own server, type " + s.url.Host + " and sign in."
	case "login":
		notice = "Your username is ready. From now on you can sign in with it too."
	case "password":
		notice = "Your password is changed. Other browsers are signed out, and your devices stay connected."
	}
	return s.renderAccount(w, 200, ws, notice, "")
}

func (s *Server) renderAccount(w http.ResponseWriter, status int, ws *webSession, notice, msg string) error {
	a := ws.acct
	ro, err := s.roster(a.ID)
	if err != nil {
		return err
	}
	devs, err := s.deviceInfos(ro)
	if err != nil {
		return err
	}
	m, err := s.meter(a.ID)
	if err != nil {
		return err
	}
	name, provider, l, err := s.shown(a)
	if err != nil {
		return err
	}
	p := s.plan(a)
	d := site.Account{
		Site: s.cfg.Site, Email: name, Provider: provider, Plan: site.Plan{State: p.State, Until: time.Unix(p.Until, 0)},
		RelayUsed: m.used(), RelayLimit: s.cfg.Limits.MonthlyRelay, CSRF: s.mac("form", ws.id),
		Billing: s.cfg.Stripe != nil, Customer: a.Customer != "", Recent: ws.recent(s.unix()),
		ReauthURL: "/signin/" + provider, Notice: notice, Error: msg,
	}
	if l != nil {
		if d.Username = l.Name; provider != byPassword {
			d.ReauthURL = "/signin" // two ways to choose from
		}
	}
	for _, i := range devs {
		x := site.AccountDevice{Kind: i.Kind, Online: i.Online}
		if i.LastSeen > 0 {
			x.LastSeen = time.Unix(i.LastSeen, 0)
		}
		d.Devices = append(d.Devices, x)
	}
	return s.render(w, status, "account.html", d)
}

func (s *Server) accountPost(w http.ResponseWriter, r *http.Request) error {
	ws, err := s.webSession(r)
	if err != nil {
		return err
	}
	if ws == nil {
		return s.renderSignin(w, r, ask{}, "", "You were signed out. Sign in and try again.")
	}
	if err := s.checkForm(r, ws.id); err != nil {
		return err
	}
	to := "/account"
	switch r.PathValue("action") {
	case "checkout":
		to, err = s.checkout(r.Context(), ws.acct.ID, r.PostForm.Get("period"))
	case "portal":
		to, err = s.portal(r.Context(), ws.acct.ID)
	case "signout":
		_, err = s.st.exec(`DELETE FROM web_sessions WHERE hash=?`, sha(ws.id))
		s.setCookie(w, "session", "", 0, http.SameSiteLaxMode)
		to = "/"
	case "password":
		if err = s.accountPassword(r, ws); err == nil {
			to = "/account?done=password"
		}
	case "login":
		if err = s.accountLogin(r, ws); err == nil {
			to = "/account?done=login"
		}
	case "delete":
		name, provider, _, serr := s.shown(ws.acct)
		what := "email address"
		if provider == byPassword {
			what = "username"
		}
		if serr != nil {
			err = serr
		} else if !ws.recent(s.unix()) {
			err = errAgain
		} else if name != "" && !strings.EqualFold(strings.TrimSpace(r.PostForm.Get("confirm")), name) {
			err = fail(400, "confirm", "That isn't this account's "+what+". Nothing was deleted.")
		} else if err = s.deleteAccount(r.Context(), ws.acct.ID); err == nil {
			s.setCookie(w, "session", "", 0, http.SameSiteLaxMode)
			return s.render(w, 200, "message.html", site.Message{Site: s.cfg.Site, Title: "Account deleted", Body: "Your account is gone from this server. The files on your devices weren't touched."})
		}
	default:
		return errNotFound
	}
	if err != nil {
		f := s.asFault(err)
		return s.renderAccount(w, f.Status, ws, "", f.Msg)
	}
	w.Header().Set("Location", to)
	w.WriteHeader(http.StatusSeeOther)
	return nil
}

func (s *Server) deviceDeleteAccount(c *call) error {
	if s.cfg.People != nil {
		return fail(403, "admin_only", "An admin deletes this user on the NAS.")
	}
	if !s.recent(c.dev) {
		return errAgain
	}
	// signing in is not enough: someone could be talked into signing in a stranger's device
	list, err := s.roster(c.dev.Account)
	if err != nil {
		return err
	}
	if list != nil && !list.Has(c.id) {
		return fail(403, "not_on_list", "Delete the account on the website, or from a device that is on it.")
	}
	if err := s.deleteAccount(c.r.Context(), c.dev.Account); err != nil {
		return err
	}
	return c.json(map[string]bool{"ok": true})
}

// deleteAccount stops the payments first: an account must not go while its bill stays.
func (s *Server) deleteAccount(ctx context.Context, id string) error {
	mu := s.lock(id)
	mu.Lock()
	defer mu.Unlock()
	a, err := s.st.account(id)
	if err != nil {
		return err
	}
	if a == nil {
		return errNotFound
	}
	if err := s.endBilling(ctx, a); err != nil {
		s.cfg.Logf("billing: %v", err)
		return fail(502, "billing_down", "Your subscription couldn't be canceled, so nothing was deleted. Try again in a minute.")
	}
	if _, err := s.st.exec(`DELETE FROM accounts WHERE id=?`, id); err != nil { // everything else hangs off it
		return err
	}
	s.rosters.put(id, nil)
	s.metersMu.Lock()
	delete(s.meters, id)
	s.metersMu.Unlock()
	s.endAll(id)
	if err := s.LogSetup(); err != nil { // the last login may be gone with it
		s.cfg.Logf("setup key: %v", err)
	}
	return nil
}

// endAll ends everything an account's devices have open.
func (s *Server) endAll(acct string) {
	for _, t := range s.tunnels.all() {
		if t.account == acct {
			s.tunnels.remove(t)
			t.close()
		}
	}
	s.relays.end("", acct)
	s.hub.closeDevice(acct, "")
}
