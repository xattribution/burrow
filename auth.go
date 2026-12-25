package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"log"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const sessionCookie = "burrow_session"
const sessionTTL = 30 * 24 * time.Hour

// loginCookie is the session's cookie for the name r was sent to. On the Connect server's
// name it is one only that exact name can set: any other site under the same domain could
// plant a session of its own, and the next device to sign in would join that account.
func loginCookie(r *http.Request) string {
	if onConnectName(r) {
		return "__Host-burrow_login" // the broker's own cookies are __Host-burrow_session and _browser
	}
	return sessionCookie
}

// clientIP trusts X-Forwarded-For only when the direct peer is a trusted proxy.
func (a *App) clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if !a.trusted(host) {
		a.noteUntrustedProxy(host, r)
		return host
	}
	if xf := r.Header.Get("X-Forwarded-For"); xf != "" {
		parts := strings.Split(xf, ",")
		// walk right-to-left past our own proxies; a malformed entry voids the header
		for i := len(parts) - 1; i >= 0; i-- {
			ip := net.ParseIP(strings.TrimSpace(parts[i]))
			if ip == nil {
				return host
			}
			if !a.trusted(ip.String()) || i == 0 {
				return ip.String()
			}
		}
	}
	if ip := net.ParseIP(strings.TrimSpace(r.Header.Get("X-Real-IP"))); ip != nil {
		return ip.String()
	}
	return host
}

// noteUntrustedProxy logs, once per address, a proxy that sends forwarded headers
// without being trusted: Burrow then sees every visitor as that proxy, so rate
// limits are shared and logs show the proxy instead of visitors.
func (a *App) noteUntrustedProxy(peer string, r *http.Request) {
	if r.Header.Get("X-Forwarded-For") == "" && r.Header.Get("X-Real-IP") == "" {
		return
	}
	if ip := net.ParseIP(peer); ip == nil || !(ip.IsPrivate() || ip.IsLoopback() || cgnat.Contains(ip)) {
		return // a public address sending these headers is a client, not our proxy
	}
	a.noteMu.Lock()
	defer a.noteMu.Unlock()
	if a.noted == nil {
		a.noted = map[string]bool{}
	}
	if a.noted[peer] || len(a.noted) > 100 {
		return
	}
	a.noted[peer] = true
	log.Printf("requests from %s carry X-Forwarded-For, but %s isn't in BURROW_TRUSTED_PROXIES. If it is your reverse proxy, add it so Burrow sees visitors' real addresses (rate limits and logs use them).", peer, peer)
}

// unnamedProxies are the addresses noteUntrustedProxy has seen since the start, and the
// line for the container's settings that would name them, for an admin's Settings.
func (a *App) unnamedProxies() *unnamedProxies {
	a.noteMu.Lock()
	defer a.noteMu.Unlock()
	if len(a.noted) == 0 {
		return nil
	}
	out := &unnamedProxies{Addresses: slices.Sorted(maps.Keys(a.noted))}
	line := slices.DeleteFunc(slices.Clone(a.cfg.TrustedProxies), func(c string) bool { return c == "127.0.0.1/32" || c == "::1/128" })
	out.Line = "BURROW_TRUSTED_PROXIES: " + strings.Join(append(line, out.Addresses...), ",")
	return out
}

type unnamedProxies struct {
	Addresses []string `json:"addresses"`
	Line      string   `json:"line"`
}

func (a *App) trusted(ip string) bool {
	p := net.ParseIP(ip)
	if p == nil {
		return false
	}
	for _, n := range a.proxyNets {
		if n.Contains(p) {
			return true
		}
	}
	return false
}

// isHTTPS decides the cookie Secure flag per request, so logging in over plain
// http on the LAN works while the public https hostname still gets Secure cookies.
func (a *App) isHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	return a.trusted(host) && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

// ---- rate limiting for guesses (passwords, codes, link ids) ----

// limiter counts attempts per key in a sliding window. take records an attempt
// and checks the limit in one step, before the guess is evaluated, so parallel
// requests can't all slip in under the limit; a successful attempt is refunded.
type limiter struct {
	mu   sync.Mutex
	hits map[string][]time.Time
}

func newLimiter() *limiter { return &limiter{hits: map[string][]time.Time{}} }

// take records an attempt for key and reports whether it is within max per window.
// An attempt over the limit is not recorded, so waiting out the window always works.
func (l *limiter) take(key string, max int, window time.Duration) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	cut := now.Add(-window)
	h := l.hits[key]
	i := 0
	for ; i < len(h) && h[i].Before(cut); i++ {
	}
	h = h[i:]
	if len(l.hits) > 50000 { // sweep stale keys under heavy spraying
		for k, v := range l.hits {
			if len(v) == 0 || v[len(v)-1].Before(cut) {
				delete(l.hits, k)
			}
		}
	}
	if len(h) >= max {
		l.hits[key] = h
		return false
	}
	l.hits[key] = append(h, now)
	return true
}

// refund removes the most recent attempt (it succeeded, so it shouldn't count).
func (l *limiter) refund(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if h := l.hits[key]; len(h) > 0 {
		if h = h[:len(h)-1]; len(h) == 0 {
			delete(l.hits, key)
		} else {
			l.hits[key] = h
		}
	}
}

// limitIP is the rate-limit identity of a client address: the address itself, or
// its /64 for IPv6, since one IPv6 user can cycle through a whole /64.
func limitIP(ip string) string {
	p := net.ParseIP(ip)
	if p == nil {
		return ip
	}
	if x, _ := netip.AddrFromSlice(p); p.To4() == nil && !tailnet6.Contains(x) { // there each machine has one, all in one /64
		return p.Mask(net.CIDRMask(64, 128)).String() + "/64"
	}
	return p.String()
}

// ---- accounts and sessions ----

// setupDone also needs a user, so a database whose accounts were all removed by hand
// goes back to first-launch setup instead of locking everyone out.
func (a *App) setupDone() bool { return a.st.get("setup_done") == "1" && a.userCount() > 0 }

func (a *App) newSession(w http.ResponseWriter, r *http.Request, uid int64) {
	a.newSessionMode(w, r, uid, http.SameSiteLaxMode)
}

func (a *App) newSessionMode(w http.ResponseWriter, r *http.Request, uid int64, mode http.SameSite) {
	a.newSessionFrom(w, r, uid, mode, now())
}

// newSessionFrom takes when the person last proved who they are, which passwordAgain asks.
func (a *App) newSessionFrom(w http.ResponseWriter, r *http.Request, uid int64, mode http.SameSite, created int64) {
	tok := randToken(32)
	exp := time.Now().Add(sessionTTL)
	_, _ = a.st.exec(`INSERT INTO sessions(id,created,expires,ip,ua,user_id) VALUES(?,?,?,?,?,?)`, sha(tok), created, exp.Unix(), a.clientIP(r), trunc(r.UserAgent(), 200), uid)
	_, _ = a.st.exec(`DELETE FROM sessions WHERE expires < ?`, now())
	http.SetCookie(w, &http.Cookie{Name: loginCookie(r), Value: tok, Path: "/", Expires: exp, HttpOnly: true, Secure: a.isHTTPS(r), SameSite: mode})
}

func (a *App) endSession(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(loginCookie(r)); err == nil {
		_, _ = a.st.exec(`DELETE FROM sessions WHERE id=?`, sha(c.Value))
	}
	http.SetCookie(w, &http.Cookie{Name: loginCookie(r), Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: a.isHTTPS(r), SameSite: http.SameSiteLaxMode})
}

// signedInJustNow: this browser's session began within the last minutes, whatever way. That
// Google or Apple says when they last asked the person doesn't matter here.
func (a *App) signedInJustNow(r *http.Request) bool {
	c, err := r.Cookie(loginCookie(r))
	if err != nil {
		return false
	}
	var exp int64
	_ = a.st.db.QueryRow(`SELECT expires FROM sessions WHERE id=?`, sha(c.Value)).Scan(&exp)
	return exp-int64(sessionTTL/time.Second) > now()-int64(freshSession/time.Second)
}

func (a *App) sessionUser(r *http.Request) *User {
	c, err := r.Cookie(loginCookie(r))
	if err != nil || c.Value == "" {
		return nil
	}
	var exp, uid int64
	if err := a.st.db.QueryRow(`SELECT expires,user_id FROM sessions WHERE id=?`, sha(c.Value)).Scan(&exp, &uid); err != nil || exp <= now() {
		return nil
	}
	u := a.activeUser(uid)
	if u != nil && u.Admin {
		a.noteLAN(r)
	}
	return u
}

// ---- signing in where the internet can reach it (only when hosting, connecthost.go) ----

const knownTTL = 365 * 24 * time.Hour

func knownCookie(r *http.Request) string {
	if onConnectName(r) {
		return "__Host-burrow_known"
	}
	return "burrow_known"
}

// knownSig goes with the password and the two-factor secret: whoever signed in with ones
// that were changed since is a stranger again.
func (a *App) knownSig(u *User, id string) string {
	return a.sign("known browser|" + strconv.FormatInt(u.ID, 10) + "|" + sha(u.pwHash+"|"+u.totp) + "|" + id)
}

// knownBrowser is the name of a browser that signed in as this user before, or "".
func (a *App) knownBrowser(r *http.Request, name string) string {
	c, err := r.Cookie(knownCookie(r))
	if err != nil {
		return ""
	}
	id, sig, ok := strings.Cut(c.Value, ".")
	if u, err := a.userByName(name); !ok || err != nil || id == "" || !hmacEqual(sig, a.knownSig(u, id)) {
		return ""
	}
	return id
}

// rememberBrowser makes r's browser one that is known as this user (when hosting).
func (a *App) rememberBrowser(w http.ResponseWriter, r *http.Request, uid int64) {
	if a.hosted == nil {
		return
	}
	u, err := a.loadUser(uid) // as they are now, after a change
	if err != nil {
		return
	}
	id := a.knownBrowser(r, u.Name)
	if id == "" {
		id = randToken(12)
	}
	http.SetCookie(w, &http.Cookie{Name: knownCookie(r), Value: id + "." + a.knownSig(u, id), Path: "/", MaxAge: int(knownTTL / time.Second), HttpOnly: true, Secure: a.isHTTPS(r), SameSite: http.SameSiteLaxMode})
}

// loginLimit is what tries to sign in count under, and how many a username and its codes
// get: per hour and per 15 minutes.
type loginLimit struct {
	ip, user, code string
	users, codes   int
}

// loginLimits: strangers on the internet can use up only their own tries. The home network
// has others, and so do browsers that signed in before: each its own, and all of a user's
// together no more than a few times that, because anyone who once knew the password can
// have made many. A home address that comes through the proxy counts apart from the LAN
// port: with some proxies every visitor seems to have one.
func (a *App) loginLimits(r *http.Request, name string) loginLimit {
	name = strings.ToLower(trunc(strings.TrimSpace(name), 64))
	ip := a.clientIP(r)
	l := loginLimit{limitIP(ip), name, "", 30, 10}
	if a.hosted == nil {
		return l
	}
	if id := a.knownBrowser(r, name); id != "" {
		return loginLimit{"browser " + id, name + " known", " known", 60, 20}
	}
	from := " at home"
	if publicListener(r) {
		from = " outside"
		if p := net.ParseIP(ip); p != nil && p.IsPrivate() && ip != peerOf(r) {
			from = " at home, by the proxy"
		}
	}
	return loginLimit{l.ip + from, name + from, from, 30, 10}
}

// hashTurn waits for a turn to check a password, which keeps a processor busy for a
// quarter of a second. There are two at a time, and one of them is never for strangers on
// the internet. done is nil when it took too long.
func (a *App) hashTurn(r *http.Request, name string) (done func()) {
	if a.hosted == nil {
		return func() {}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	turns := []chan struct{}{a.hashing}
	if publicListener(r) && a.knownBrowser(r, name) == "" {
		turns = []chan struct{}{a.hashStrangers, a.hashing}
	}
	for i, t := range turns {
		select {
		case t <- struct{}{}:
		case <-ctx.Done():
			for _, t := range turns[:i] {
				<-t
			}
			return nil
		}
	}
	return func() {
		for _, t := range turns {
			<-t
		}
	}
}

const (
	freshSession = 10 * time.Minute
	errBusy      = "too many people are signing in right now; try again in a moment"
)

// passwordAgain guards what outlives a browser's session, like letting a device in: when
// the person signed in a while ago, the request has to carry their password. It answers
// for itself when it says no. Never 401, which the page takes as signed out.
func (a *App) passwordAgain(w http.ResponseWriter, r *http.Request, pass string) bool {
	u := userOf(r)
	c, err := r.Cookie(loginCookie(r))
	if err != nil {
		httpErr(w, 403, "sign in again to do this")
		return false
	}
	var created int64
	_ = a.st.db.QueryRow(`SELECT created FROM sessions WHERE id=? AND user_id=?`, sha(c.Value), u.ID).Scan(&created)
	if now()-created <= int64(freshSession/time.Second) {
		return true
	}
	// Someone without a password shows the authenticator's code, or signs in again with Google
	// or Apple.
	need, ask, wrong := "", "Enter your password to go on. You signed in a while ago.", "That password is wrong."
	if u.pwHash == "" && a.with != nil {
		if u.TwoFA {
			need, ask, wrong = "code", "Enter the code from your authenticator app to go on. You signed in a while ago.", "That code is wrong or was already used."
		} else if ways := a.waysIn(u, ""); len(ways) > 0 {
			need, pass = ways[0], ""
			ask = "Sign in with " + providerName[need] + " again to go on. You signed in a while ago."
		}
	}
	refuse := func(msg string) bool {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusForbidden)
		out := map[string]string{"error": msg, "code": "password"}
		if need != "" {
			out["need"] = need
		}
		_ = jsonEncode(w, out)
		return false
	}
	if pass == "" {
		return refuse(ask)
	}
	key := "pw:" + strconv.FormatInt(u.ID, 10) // the same tries as for changing the password
	if !a.limiter.take(key, 8, 15*time.Minute) {
		httpErr(w, 429, "Too many attempts. Wait 15 minutes.")
		return false
	}
	ok := false
	if need == "code" {
		ok = a.checkSecondFactor(u, pass)
	} else {
		done := a.hashTurn(r, u.Name)
		if done == nil {
			a.limiter.refund(key)
			httpErr(w, 503, sentence(errors.New(errBusy)))
			return false
		}
		_, ok = a.checkPassword(u.Name, pass)
		done()
	}
	if !ok {
		return refuse(wrong)
	}
	a.limiter.refund(key)
	_, _ = a.st.exec(`UPDATE sessions SET created=? WHERE id=?`, now(), sha(c.Value)) // the next one doesn't ask
	return true
}

// sure is passwordAgain for calls that have no place for a password. The page asks for it,
// sends it to /api/app/confirm and then makes the call again. Without a Connect server
// there is nothing to ask.
func (a *App) sure(w http.ResponseWriter, r *http.Request) bool {
	return a.hosted == nil || a.passwordAgain(w, r, "")
}

func (a *App) apiConfirm(w http.ResponseWriter, r *http.Request) {
	var in struct{ Password string }
	if readJSON(r, &in) != nil {
		httpErr(w, 400, "bad request")
	} else if a.passwordAgain(w, r, in.Password) {
		writeJSON(w, map[string]bool{"ok": true})
	}
}

// tokenAuth is a bearer token that checked out.
type tokenAuth struct {
	id    int64
	scope TokenScope
}

// tokenUser checks a bearer token (MCP clients, scripts) and returns its user,
// narrowed to what the token's scope allows.
func (a *App) tokenUser(r *http.Request) (*User, *tokenAuth) {
	tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || strings.TrimSpace(tok) == "" {
		return nil, nil
	}
	var id, uid, last int64
	var lastIP, scope string
	if err := a.st.db.QueryRow(`SELECT id,user_id,coalesce(last_used,0),last_ip,scope FROM tokens WHERE hash=? AND (expires=0 OR expires>?)`, sha(strings.TrimSpace(tok)), now()).Scan(&id, &uid, &last, &lastIP, &scope); err != nil {
		return nil, nil
	}
	u := a.activeUser(uid)
	if u == nil {
		return nil, nil
	}
	// Record use at most once a minute: clients like MCP and the phone app make many
	// requests, and a database write on each one would serialize them for nothing.
	if ip := a.clientIP(r); now()-last >= 60 || ip != lastIP {
		_, _ = a.st.exec(`UPDATE tokens SET last_used=?, last_ip=? WHERE id=?`, now(), ip, id)
	}
	ta := &tokenAuth{id: id, scope: parseScope(scope)}
	return a.narrow(u, ta.scope), ta
}

// apiTokenUser is tokenUser for the REST API: tokens made for MCP only don't count.
func (a *App) apiTokenUser(r *http.Request) (*User, *tokenAuth) {
	if u, ta := a.tokenUser(r); u != nil && ta.scope.API {
		return u, ta
	}
	return nil, nil
}

// requireUser guards the normal API for any signed-in user or token. Cookie-authenticated
// requests that change state must carry X-Burrow: 1, which a cross-site form cannot send.
func (a *App) requireUser(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if u, ta := a.tokenUser(r); u != nil {
			if !ta.scope.API {
				httpErr(w, http.StatusForbidden, "this token is for MCP only (Settings > MCP and API tokens)")
				return
			}
			next(w, withAuth(r, authInfo{user: u, viaAPI: true, tokenID: ta.id}))
			return
		}
		u := a.sessionUser(r)
		if u == nil {
			httpErr(w, http.StatusUnauthorized, "sign in required")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get("X-Burrow") != "1" {
			httpErr(w, http.StatusForbidden, "missing X-Burrow header")
			return
		}
		next(w, withAuth(r, authInfo{user: u}))
	}
}

// requireSession is for account-level changes (password, 2FA, tokens, devices):
// a token alone can't do these, so a leaked token can't lock you out or mint more tokens.
func (a *App) requireSession(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u := a.sessionUser(r)
		if u == nil {
			httpErr(w, http.StatusUnauthorized, "sign in required")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get("X-Burrow") != "1" {
			httpErr(w, http.StatusForbidden, "missing X-Burrow header")
			return
		}
		next(w, withAuth(r, authInfo{user: u}))
	}
}

// requireAdmin: admin-only actions that an admin's API token may also do (rescan).
func (a *App) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return a.requireUser(func(w http.ResponseWriter, r *http.Request) {
		if !userOf(r).Admin {
			httpErr(w, http.StatusForbidden, "admins only")
			return
		}
		next(w, r)
	})
}

// requireAdminSession: server settings and user management, browser session of an admin only.
func (a *App) requireAdminSession(next http.HandlerFunc) http.HandlerFunc {
	return a.requireSession(func(w http.ResponseWriter, r *http.Request) {
		if !userOf(r).Admin {
			httpErr(w, http.StatusForbidden, "admins only")
			return
		}
		next(w, r)
	})
}

// sign makes a short HMAC used for share-password cookies.
func (a *App) sign(msg string) string {
	m := hmac.New(sha256.New, []byte(a.st.get("secret")))
	m.Write([]byte(msg))
	return hex.EncodeToString(m.Sum(nil))[:32]
}

func hmacEqual(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

func trunc(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
