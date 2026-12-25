package main

// Google and Apple in front of a Burrow that is its own Connect server, with a stand-in for
// both, and the attacks on it.

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"burrow/internal/broker"
	"burrow/internal/broker/brokertest"
)

type withEnv struct {
	*hostEnv
	i *brokertest.Issuer
}

func newWithEnv(t *testing.T) *withEnv {
	i := standInIssuer(t)
	t.Setenv("BURROW_CONNECT_GOOGLE_CLIENT_ID", "gclient")
	t.Setenv("BURROW_CONNECT_GOOGLE_CLIENT_SECRET", "secret")
	key := filepath.Join(t.TempDir(), "apple.p8")
	if err := os.WriteFile(key, []byte(appleKeyFile()), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BURROW_CONNECT_APPLE_SERVICES_ID", "aclient")
	t.Setenv("BURROW_CONNECT_APPLE_TEAM_ID", "TEAM")
	t.Setenv("BURROW_CONNECT_APPLE_KEY_ID", "KEY")
	t.Setenv("BURROW_CONNECT_APPLE_KEY_FILE", key)
	return &withEnv{newHostEnv(t, "Music"), i}
}

func standInIssuer(t *testing.T) *brokertest.Issuer {
	i := brokertest.NewIssuer(t)
	googleSignin = func(id, secret string) broker.Provider { return i.At(broker.Google(id, secret)) }
	appleSignin = func(id, team, kid string, k *ecdsa.PrivateKey) broker.Provider {
		return i.At(broker.Apple(id, team, kid, k))
	}
	t.Cleanup(func() { googleSignin, appleSignin = broker.Google, broker.Apple })
	return i
}

func appleKeyFile() string {
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, _ := x509.MarshalPKCS8PrivateKey(k)
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

// begin asks for the provider's address.
func (b *browser) begin(provider, what string, more ...string) got {
	b.h.t.Helper()
	in := map[string]string{"provider": provider, "for": what}
	for i := 0; i+1 < len(more); i += 2 {
		in[more[i]] = more[i+1]
	}
	return b.send("POST", netURL+"/api/signin/start", in)
}

func (b *browser) url(g got) string {
	b.h.t.Helper()
	var out struct{ URL string }
	g.into(b.h.t, &out)
	return out.URL
}

// back is the provider sending the browser here again.
func (b *browser) back(provider string, to string, q url.Values) got {
	b.h.t.Helper()
	if want := netURL + "/signin/" + provider + "/callback"; to != want {
		b.h.t.Fatal("the redirect address is", to)
	}
	if provider == "apple" {
		return b.send("POST", to, q, "Origin", "https://appleid.apple.com")
	}
	return b.send("GET", to+"?"+q.Encode(), nil)
}

func (e *withEnv) through(b *browser, provider, what, sub string, claims map[string]any, more ...string) got {
	e.t.Helper()
	to, q := e.i.Say(provider, b.url(b.begin(provider, what, more...)), sub, claims)
	return b.back(provider, to, q)
}

type outState struct {
	SignedIn bool   `json:"signed_in"`
	User     string `json:"user"`
	Connect  struct {
		Signin struct {
			Providers []providerRef
			Note      string
			CodeFor   string `json:"code_for"`
		}
	}
}

func (b *browser) state() (s outState) {
	b.h.t.Helper()
	b.want(200, "GET", netURL+"/api/state", nil).into(b.h.t, &s)
	return s
}

func (b *browser) isIn(name string) {
	b.h.t.Helper()
	if s := b.state(); s.User != name {
		b.h.t.Fatalf("signed in as %q, want %q: %+v", s.User, name, s)
	}
}

func (b *browser) refused(g got, says string) {
	b.h.t.Helper()
	s := b.state()
	if g.code != 303 || s.SignedIn || !strings.Contains(s.Connect.Signin.Note, says) {
		b.h.t.Fatalf("%d to %s: %+v, want %q", g.code, g.to(), s, says)
	}
}

type mineState struct {
	Linked   []linked
	Password bool
	Note     string
}

func (b *browser) mine() (s mineState) {
	b.h.t.Helper()
	b.want(200, "GET", netURL+"/api/signin", nil).into(b.h.t, &s)
	return s
}

func (e *withEnv) link(b *browser, provider, sub string) {
	e.t.Helper()
	if g := e.through(b, provider, "link", sub, nil); g.code != 303 || g.to() != "/?view=settings" {
		e.t.Fatal(g.code, g.to())
	}
	if m := b.mine(); !slices.ContainsFunc(m.Linked, func(l linked) bool { return l.ID == provider && l.On && l.Email == sub+"@example.test" }) {
		e.t.Fatalf("not linked: %+v", m)
	}
}

var justNow = func() map[string]any { return map[string]any{"auth_time": time.Now().Unix()} }

func (e *withEnv) twoFactor(u *User) []byte {
	raw := []byte("12345678901234567890")
	_, _ = e.a.st.exec(`UPDATE users SET totp_secret=?, totp_last=0, totp_recovery=? WHERE id=?`, b32.EncodeToString(raw), `["`+sha("aaaaabbbbb")+`","`+sha("cccccddddd")+`","`+sha("eeeeefffff")+`"]`, u.ID)
	return raw
}

func TestHostedGoogleAndApple(t *testing.T) {
	e := newWithEnv(t)
	e.user("ben", true)
	b := e.browser("203.0.113.9").login(netURL, "ben")
	var conf struct{ Providers []string }
	b.want(200, "GET", netURL+"/v1/config", nil).into(t, &conf)
	if !slices.Equal(conf.Providers, []string{"google", "apple", "password"}) {
		t.Fatal(conf)
	}

	for n, p := range []string{"google", "apple"} {
		x := e.browser(fmt.Sprintf("203.0.113.%d", 20+n))
		x.refused(e.through(x, p, "login", "ben", nil), "Ask whoever runs this server")
		e.link(b, p, "ben-"+p)
		if g := e.through(x, p, "login", "ben-"+p, nil); g.to() != "/" {
			t.Fatal(g.code, g.to())
		}
		x.isIn("ben")
		// only the exact host may set these, and only Apple's goes along with another site's form
		u, _ := url.Parse(netURL)
		for _, c := range x.c.Jar.Cookies(u) {
			if !strings.HasPrefix(c.Name, "__Host-") {
				t.Error("a cookie others can plant:", c.Name)
			}
		}
		for _, c := range (&http.Response{Header: x.begin(p, "login").h}).Cookies() {
			if want := map[string]http.SameSite{"google": http.SameSiteLaxMode, "apple": http.SameSiteNoneMode}[p]; c.SameSite != want || !c.HttpOnly || !c.Secure || c.MaxAge > 600 {
				t.Errorf("%s: %+v", p, c)
			}
		}
	}
	// at home the provider couldn't send anyone back
	home := e.browser("192.168.5.7").login(homeURL, "ben")
	if g := home.send("POST", homeURL+"/api/signin/start", map[string]string{"provider": "google", "for": "login"}); g.code != 400 || !strings.Contains(g.body, netURL) {
		t.Fatal(g.code, g.body)
	}
	if g := home.send("GET", homeURL+"/api/state", nil); strings.Contains(g.body, "providers") {
		t.Fatal("offered at home:", g.body)
	}
	for _, base := range []string{homeURL, shareURL} {
		home.want(404, "GET", base+"/signin/google/callback?state=x&code=y", nil)
		home.want(404, "GET", base+"/signin/google?device=x", nil)
	}
	// "canceled" says nothing and changes nothing
	x := e.browser("203.0.113.30")
	to, q := e.i.Say("google", x.url(x.begin("google", "login")), "ben-google", nil)
	x.refused(x.back("google", to, url.Values{"error": {"access_denied"}, "state": q["state"]}), "")
	// changed address, same person
	if g := e.through(x, "google", "login", "ben-google", map[string]any{"email": "new@example.test"}); g.to() != "/" {
		t.Fatal(g.to())
	}
	if m := x.mine(); !slices.ContainsFunc(m.Linked, func(l linked) bool { return l.Email == "new@example.test" }) {
		t.Fatalf("%+v", m)
	}
}

func TestHostedGoogleForADevice(t *testing.T) {
	e := newWithEnv(t)
	e.user("ben", true)
	e.link(e.browser("203.0.113.9").login(netURL, "ben"), "google", "ben-g")
	d := e.pc("PC", false)
	ask := strings.Replace(withoutAdd(d.startSignin()), "/signin?", "/signin/google?", 1) // the app's own button
	x := e.browser("203.0.113.10")
	to, q := e.i.Say("google", x.want(303, "GET", ask, nil).to(), "ben-g", nil)
	g := x.back("google", to, q)
	if !strings.HasPrefix(g.to(), "/signin?") {
		t.Fatal(g.to())
	}
	d.follow(x.allow(netURL + g.to()))
	if s := d.until("waiting", func(s appState) bool { return s.Approve.Waiting == waitDevice }); s.Account.Email != "ben" {
		t.Fatalf("%+v", s.Account)
	}
	// Google's word alone doesn't let the device in: a borrowed browser is signed in there too
	j := x.until(netURL, "a request", func(s webState) bool { return len(s.Joins) == 1 }).Joins[0]
	if g := x.send("POST", netURL+"/api/app/joins/"+j.ID+"/approve", map[string]string{"code": "123456"}); g.code != 403 || !strings.Contains(g.body, `"code":"password"`) {
		t.Fatal("no password asked:", g.code, g.body)
	}
	// someone is signed in: nothing to ask Google, and "another username" does ask
	if g := x.want(303, "GET", netURL+x.want(303, "GET", ask, nil).to(), nil); !strings.HasPrefix(g.to(), "/consent?") {
		t.Fatal(g.to())
	}
	if g := x.want(303, "GET", ask+"&again=1", nil); !strings.HasPrefix(g.to(), e.i.URL) {
		t.Fatal(g.to())
	}
	// someone unknown on the way to a device sees the sentence, not the consent page
	y := e.browser("203.0.113.11")
	to, q = e.i.Say("google", y.want(303, "GET", ask, nil).to(), "eve", nil)
	g = y.back("google", to, q)
	y.refused(g, "isn't linked")
	if !strings.HasPrefix(g.to(), "/?again=1&next=%2Fsignin") {
		t.Fatal(g.to())
	}
	// and nobody is sent anywhere else afterwards
	for _, next := range []string{"https://evil.test", "//evil.test", "/\\evil.test", "/signin.evil", "/api/logout", "javascript:alert(1)", "/signin\n?"} {
		if g := e.through(y, "google", "login", "ben-g", nil, "next", next); g.to() != "/" {
			t.Errorf("%q leads to %q", next, g.to())
		}
	}
}

// Google and one button: the owner's choice. What a sign-in asks here is still asked, and a
// browser that was left signed in here isn't enough.
func TestHostedGoogleAddsADevice(t *testing.T) {
	e := newWithEnv(t)
	e.user("ben", true)
	e.link(e.browser("203.0.113.9").login(netURL, "ben"), "google", "ben-g")
	d := e.pc("PC", false)
	ask := strings.Replace(d.startSignin(), "/signin?", "/signin/google?", 1)
	x := e.browser("203.0.113.10")
	to, q := e.i.Say("google", x.want(303, "GET", ask, nil).to(), "ben-g", nil)
	d.follow(x.allow(netURL + x.back("google", to, q).to()))
	d.ready()
	if s := x.until(netURL, "the PC in the list", func(s webState) bool { return len(s.Devices) == 2 }); len(s.Joins) != 0 {
		t.Errorf("asked again: %+v", s.Joins)
	}
	_, _ = e.a.st.exec(`UPDATE sessions SET created=created-3600, expires=expires-3600`)
	for _, u := range []string{ask, strings.Replace(ask, "/signin/google?", "/signin?", 1)} {
		if g := x.want(303, "GET", u, nil); strings.HasPrefix(g.to(), "/consent") {
			t.Error("an old session is enough: ", g.to())
		}
	}
}

func TestHostedGoogleAttacks(t *testing.T) {
	e := newWithEnv(t)
	e.user("ben", true)
	e.user("eve", false)
	ben := e.browser("203.0.113.9").login(netURL, "ben")
	eve := e.browser("198.51.100.9").login(netURL, "eve")
	e.link(ben, "google", "ben-g")

	// a matching address is nobody
	x := e.browser("198.51.100.1")
	x.refused(e.through(x, "google", "login", "stranger", map[string]any{"email": "ben-g@example.test"}), "isn't linked")
	x.refused(e.through(x, "google", "login", "stranger2", map[string]any{"email": "ben"}), "isn't linked")
	if n := e.a.userCount(); n != 2 {
		t.Fatal("a user was made:", n)
	}
	// the same subject at the other provider is somebody else
	x.refused(e.through(x, "apple", "login", "ben-g", nil), "isn't linked")

	// tokens
	for what, claims := range map[string]map[string]any{
		"another app": {"aud": "other"}, "several apps": {"aud": []string{"gclient", "other"}}, "another issuer": {"iss": "https://evil.test"},
		"Apple's token": {"iss": e.i.URL + "/apple"}, "another nonce": {"nonce": "x"}, "no nonce": {"nonce": nil},
		"expired": {"exp": time.Now().Add(-time.Hour).Unix()}, "no subject": {"sub": ""},
	} {
		x := e.browser("198.51.100.2")
		if g := e.through(x, "google", "login", "ben-g", claims); x.state().SignedIn {
			t.Error(what, "is taken:", g.to())
		}
	}

	// an answer in another browser: signing ben in as eve, or linking eve's Google to ben
	for _, what := range []string{"login", "link"} {
		to, q := e.i.Say("google", eve.url(eve.begin("google", what)), "eve-g", nil)
		if g := ben.back("google", to, q); g.code != 303 {
			t.Fatal(g.code)
		}
		ben.isIn("ben")
		if m := ben.mine(); len(m.Linked) != 1 || m.Linked[0].Email != "ben-g@example.test" || !strings.Contains(m.Note, "another browser") {
			t.Fatalf("%s: %+v", what, m)
		}
		if g := eve.back("google", to, q); eve.mine().Linked != nil && len(eve.mine().Linked) > 0 {
			t.Fatal(what, "still worked after that:", g.to())
		}
	}
	// also when ben's browser has a sign-in of its own under way
	ben.begin("google", "login")
	to, q := e.i.Say("google", eve.url(eve.begin("google", "link")), "eve-g", nil)
	ben.back("google", to, q)
	if m := ben.mine(); len(m.Linked) != 1 {
		t.Fatalf("%+v", m)
	}

	// twice, and with a code from another flow
	x = e.browser("198.51.100.3")
	to, q = e.i.Say("google", x.url(x.begin("google", "login")), "ben-g", nil)
	x.back("google", to, q)
	x.isIn("ben")
	x.want(200, "POST", netURL+"/api/logout", nil)
	x.refused(x.back("google", to, q), "took too long")
	_, stolen := e.i.Say("google", ben.url(ben.begin("google", "login")), "ben-g", nil)
	_, own := e.i.Say("google", x.url(x.begin("google", "login")), "eve-g", nil)
	x.refused(x.back("google", to, url.Values{"code": stolen["code"], "state": own["state"]}), "didn't work") // PKCE
	// the answer at the other provider's address, and the wrong way
	to, q = e.i.Say("google", x.url(x.begin("google", "login")), "ben-g", nil)
	x.refused(x.send("POST", netURL+"/signin/apple/callback", q), "took too long")
	x.want(400, "POST", to, q)
	to, q = e.i.Say("apple", x.url(x.begin("apple", "login")), "ben-g", nil)
	x.want(400, "GET", to+"?"+q.Encode(), nil)
	x.refused(x.send("POST", to+"?"+q.Encode(), url.Values{}), "took too long") // values in the address of a form
	if x.state().SignedIn {
		t.Fatal("signed in")
	}

	// another site can't start anything
	for _, p := range []string{"/api/signin/start", "/api/signin/code", "/api/signin/invited"} {
		req, _ := http.NewRequest("POST", netURL+p, strings.NewReader(`{"provider":"google","for":"link"}`))
		if r, err := ben.c.Do(req); err != nil || r.StatusCode != 403 {
			t.Fatal(p, r, err)
		}
	}
	x.want(401, "GET", netURL+"/api/signin", nil)
	if g := x.begin("google", "link"); g.code != 401 {
		t.Fatal(g.code)
	}

	// one identity, one user; one of a kind per user
	g := e.through(eve, "google", "link", "ben-g", nil)
	if m := eve.mine(); len(m.Linked) != 0 || !strings.Contains(m.Note, "another username") {
		t.Fatalf("%s %+v", g.to(), m)
	}
	e.through(ben, "google", "link", "ben-other", nil)
	if m := ben.mine(); len(m.Linked) != 1 || !strings.Contains(m.Note, "Unlink it first") {
		t.Fatalf("%+v", m)
	}

	// linking: the password when the session is old, and a session that ended meanwhile
	to, q = e.i.Say("google", eve.url(eve.begin("google", "link")), "eve-g", nil)
	eve.want(200, "POST", netURL+"/api/logout", nil)
	eve.refused(eve.back("google", to, q), "signed out")
	eve.login(netURL, "eve").old()
	if g := eve.begin("google", "link"); g.code != 403 || !strings.Contains(g.body, `"code":"password"`) {
		t.Fatal(g.code, g.body)
	}
	if g := eve.send("DELETE", netURL+"/api/signin/linked/google", nil); g.code != 403 {
		t.Fatal(g.code)
	}
	for _, p := range [][2]string{{"GET", "/api/signin/providers"}, {"DELETE", "/api/signin/providers/google"}, {"POST", "/api/users/1/invite"}} {
		if g := eve.send(p[0], netURL+p[1], map[string]string{}); g.code != 403 || !strings.Contains(g.body, "admins only") {
			t.Fatal(p, g.code, g.body)
		}
	}
	// flows run out per address
	z := e.browser("198.51.100.77")
	last := 0
	for range 61 {
		last = z.begin("google", "login").code
	}
	if last != 429 {
		t.Fatal("no limit:", last)
	}
}

func TestHostedGoogleTwoFactor(t *testing.T) {
	e := newWithEnv(t)
	u := e.user("ben", true)
	b := e.browser("203.0.113.9").login(netURL, "ben")
	e.link(b, "google", "ben-g")
	e.twoFactor(u)

	x := e.browser("203.0.113.10")
	half := func(x *browser) {
		t.Helper()
		e.through(x, "google", "login", "ben-g", justNow())
		if s := x.state(); s.SignedIn || s.Connect.Signin.CodeFor != "ben" {
			t.Fatalf("%+v", s)
		}
		x.want(401, "GET", netURL+"/api/ls?path=", nil)
	}
	enter := func(x *browser, code string) got {
		return x.send("POST", netURL+"/api/signin/code", map[string]string{"code": code})
	}
	half(x)
	if g := enter(x, "000000"); g.code != 401 {
		t.Fatal(g.code)
	}
	if g := enter(e.browser("203.0.113.11"), "aaaaa-bbbbb"); g.code != 410 {
		t.Fatal("in another browser:", g.code)
	}
	if g := enter(x, "aaaaa-bbbbb"); g.code != 200 {
		t.Fatal(g.code, g.body)
	}
	x.isIn("ben")
	x.want(200, "POST", netURL+"/api/app/invites", map[string]any{"hours": 1}) // the code was entered just now
	if g := enter(x, "cccccddddd"); g.code != 410 {
		t.Fatal("twice:", g.code)
	}

	// what a reset changes ends a sign-in that waits for its code
	y := e.browser("203.0.113.12")
	half(y)
	if err := e.a.setPassword(u.ID, "another password"); err != nil {
		t.Fatal(err)
	}
	if g := enter(y, "cccccddddd"); g.code != 410 {
		t.Fatal(g.code)
	}
	y = e.browser("203.0.113.13")
	y.refused(e.through(y, "google", "login", "ben-g", nil), "isn't linked") // as after a reset under an older version
	_, _ = e.a.st.exec(`UPDATE users SET pw_hash=? WHERE id=?`, u.pwHash, u.ID)

	// trusting Google for it takes a code, and ends with that secret
	trust := func(on bool, code string) got {
		return b.send("PATCH", netURL+"/api/signin/linked/google", map[string]any{"trusted": on, "code": code})
	}
	if g := trust(true, ""); g.code != 401 {
		t.Fatal(g.code)
	}
	if g := trust(true, "cccccddddd"); g.code != 200 || !b.mine().Linked[0].Trusted {
		t.Fatal(g.code, g.body)
	}
	e.through(y, "google", "login", "ben-g", nil)
	y.isIn("ben")
	_, _ = e.a.st.exec(`UPDATE users SET totp_secret=? WHERE id=?`, b32.EncodeToString([]byte("09876543210987654321")), u.ID)
	y.want(200, "POST", netURL+"/api/logout", nil)
	half(y)
	if b.mine().Linked[0].Trusted {
		t.Fatal("trusted with another secret")
	}

	// guesses run out, and the password's way isn't affected at home
	for range 10 {
		enter(y, "111111")
	}
	if g := enter(y, "111111"); g.code != 429 {
		t.Fatal("no limit:", g.code)
	}
}

func TestHostedInvitation(t *testing.T) {
	e := newWithEnv(t)
	e.user("ben", true)
	b := e.browser("203.0.113.9").login(netURL, "ben")
	type made struct {
		User
		Invitation invitation
	}
	invite := func(name string, admin bool) (made, string) {
		t.Helper()
		var m made
		b.want(200, "POST", netURL+"/api/users", map[string]any{"username": name, "admin": admin, "invite": true, "grants": []Grant{{Path: "Music", Read: true}}}).into(t, &m)
		tok, ok := strings.CutPrefix(m.Invitation.URL, netURL+"/#invite=")
		if !ok {
			t.Fatal(m.Invitation.URL)
		}
		return m, tok
	}
	anna, tok := invite("anna", true)
	path := fmt.Sprintf("%s/api/users/%d", netURL, anna.ID)

	// she can't manage anything yet, so ben stays
	me := e.a.activeUser(1)
	if !e.a.lastAdmin(me) {
		t.Fatal("ben could go and leave nobody")
	}
	for _, pass := range []string{"", "x", goodPass} {
		if g := e.browser("198.51.100.4").try(netURL, "anna", pass, ""); g.code != 401 {
			t.Fatal(g.code)
		}
	}
	x := e.browser("198.51.100.5")
	if g := x.begin("google", "invite", "invite", "guess"); g.code != 410 {
		t.Fatal(g.code)
	}
	x.want(410, "POST", netURL+"/api/signin/invited", map[string]string{"invite": ""})

	a := e.browser("203.0.113.20")
	if g := a.want(200, "POST", netURL+"/api/signin/invited", map[string]string{"invite": tok}); !strings.Contains(g.body, "anna") {
		t.Fatal(g.body)
	}
	// a second one ends the first
	var again invitation
	b.want(200, "POST", path+"/invite", map[string]any{}).into(t, &again)
	a.want(410, "POST", netURL+"/api/signin/invited", map[string]string{"invite": tok})
	_, tok, _ = strings.Cut(again.URL, "#invite=")
	// two people with the same link: one gets it
	xto, xq := e.i.Say("google", x.url(x.begin("google", "invite", "invite", tok)), "eve", nil)
	if g := e.through(a, "google", "invite", "anna-g", nil, "invite", tok); g.to() != "/" {
		t.Fatal(g.to())
	}
	a.isIn("anna")
	x.refused(x.back("google", xto, xq), "used already")
	if g := a.want(200, "GET", netURL+"/api/ls?path=", nil); lsNames(t, g) != "Music" {
		t.Fatal(g.body)
	}
	b.want(409, "POST", path+"/invite", map[string]any{})
	if e.a.lastAdmin(me) {
		t.Fatal("anna counts now")
	}

	// her only way in stays
	a.want(409, "DELETE", netURL+"/api/signin/linked/google", nil)
	if g := a.want(200, "POST", netURL+"/api/app/invites", map[string]any{"hours": 1}); g.code != 200 {
		t.Fatal(g.body)
	}
	// Google again in place of the password
	a.old()
	needs := func(need string) {
		t.Helper()
		if g := a.send("POST", netURL+"/api/app/invites", map[string]any{"hours": 1, "password": "x"}); g.code != 403 || !strings.Contains(g.body, `"need":"`+need+`"`) {
			t.Fatal(g.code, g.body)
		}
	}
	needs("google")
	if u := a.url(a.begin("google", "confirm")); !strings.Contains(u, "max_age=0") || !strings.Contains(u, "auth_time") {
		t.Fatal(u)
	}
	for what, claims := range map[string]map[string]any{"nothing": nil, "an hour ago": {"auth_time": time.Now().Add(-time.Hour).Unix()}, "the future": {"auth_time": time.Now().Add(time.Hour).Unix()}, "words": {"auth_time": "now"}} {
		e.through(a, "google", "confirm", "anna-g", claims, "next", "/?view=devices")
		if !strings.Contains(a.mine().Note, "didn't confirm") {
			t.Fatalf("%s: %+v", what, a.mine())
		}
		needs("google")
	}
	e.through(a, "google", "confirm", "someone-else", justNow())
	needs("google")
	if g := e.through(a, "google", "confirm", "anna-g", justNow(), "next", "/?view=devices"); g.to() != "/?view=devices" {
		t.Fatal(g.to())
	}
	a.want(200, "POST", netURL+"/api/app/invites", map[string]any{"hours": 1})
	if g := b.begin("google", "confirm"); g.code != 400 {
		t.Fatal("instead of a password there is:", g.code)
	}
	// with an authenticator app, its code
	a.old()
	e.twoFactor(&anna.User)
	needs("code")
	a.want(200, "POST", netURL+"/api/app/confirm", map[string]string{"password": "aaaaa-bbbbb"})
	a.want(200, "POST", netURL+"/api/2fa/disable", map[string]string{"code": "cccccddddd"})

	// a first password, and then she may unlink; whoever came in with Google is out
	other := e.browser("203.0.113.21")
	e.through(other, "google", "login", "anna-g", nil)
	other.isIn("anna")
	other.want(403, "POST", netURL+"/api/password", map[string]string{"new": "a password of anna's"})
	a.want(200, "POST", netURL+"/api/password", map[string]string{"new": goodPass})
	e.through(other, "google", "login", "anna-g", nil) // still linked
	other.isIn("anna")
	a.want(200, "DELETE", netURL+"/api/signin/linked/google", nil)
	a.isIn("anna")
	if other.state().SignedIn {
		t.Fatal("the other browser is still in")
	}
	e.browser("203.0.113.22").login(netURL, "anna")

	// turned off, reset, deleted
	b.login(netURL, "ben")
	e.link(a, "google", "anna-g")
	b.want(200, "PATCH", path, map[string]any{"disabled": true})
	other.refused(e.through(other, "google", "login", "anna-g", nil), "isn't linked")
	b.want(200, "PATCH", path, map[string]any{"disabled": false})
	e.through(other, "google", "login", "anna-g", nil)
	other.isIn("anna")
	b.want(200, "PATCH", path, map[string]any{"password": goodPass})
	other.refused(e.through(other, "google", "login", "anna-g", nil), "isn't linked")
	e.link(a.login(netURL, "anna"), "google", "anna-g")
	b.want(200, "DELETE", path, nil)
	other.refused(e.through(other, "google", "login", "anna-g", nil), "isn't linked")
	e.link(b, "google", "anna-g") // free again

	// an invitation ends with its user, and with a password
	carl, tok := invite("carl", false)
	b.want(200, "PATCH", fmt.Sprintf("%s/api/users/%d", netURL, carl.ID), map[string]any{"password": goodPass})
	x.want(410, "POST", netURL+"/api/signin/invited", map[string]string{"invite": tok})
	dora, tok := invite("dora", false)
	xto, xq = e.i.Say("google", x.url(x.begin("google", "invite", "invite", tok)), "eve", nil)
	b.want(200, "DELETE", fmt.Sprintf("%s/api/users/%d", netURL, dora.ID), nil)
	x.refused(x.back("google", xto, xq), "used already")
	fay, tok := invite("fay", false)
	_, _ = e.a.st.exec(`UPDATE invitations SET expires=? WHERE user_id=?`, now()-1, fay.ID)
	x.want(410, "POST", netURL+"/api/signin/invited", map[string]string{"invite": tok})
}

// An older version doesn't know the new tables. It can reset a password, delete a user and
// change the authenticator, and none of that may leave a way in.
// Someone who has only Google connects an AI, on the page that asks. Google stands in for
// their password there, for them and nobody else, and the page's address survives the way.
func TestGoogleOnlyConnectsAnAI(t *testing.T) {
	e := newWithEnv(t)
	e.user("ben", true)
	ben := e.browser("203.0.113.9").login(netURL, "ben")
	e.link(ben, "google", "ben-g")
	var m struct{ Invitation invitation }
	ben.want(200, "POST", netURL+"/api/users", map[string]any{"username": "anna", "invite": true, "grants": []Grant{{Path: "Music", Read: true}}}).into(t, &m)
	_, tok, _ := strings.Cut(m.Invitation.URL, "#invite=")
	a := e.browser("203.0.113.20")
	e.through(a, "google", "invite", "anna-g", nil, "invite", tok)
	a.isIn("anna")

	ai := &aiEnv{hostEnv: e.hostEnv, t: t, docs: map[string]string{claudeDoc: `{"client_id":"` + claudeDoc + `","client_name":"Claude","redirect_uris":["` + claudeBack + `"],"token_endpoint_auth_method":"none"}`}, b: a}
	ai.up()
	id := ai.asks(a, ai.authorizeURL(aiShares, claudeDoc, claudeBack))
	page, answer := "/?connect="+id, func(want int) got {
		t.Helper()
		return a.want(want, "POST", netURL+"/api/ai/asks/"+id, M{"allow": true})
	}
	a.old()
	needs := func() {
		t.Helper()
		if g := answer(403); !strings.Contains(g.body, `"need":"google"`) {
			t.Fatal(g.body)
		}
		a.isIn("anna")
	}
	needs()
	e.through(a, "google", "confirm", "ben-g", justNow(), "next", page) // someone else's, who has an account here
	needs()
	e.through(a, "google", "confirm", "anna-g", nil, "next", page) // only signed in to Google in this browser
	needs()
	// what Google said to ben's browser is nothing to anna's
	x := e.browser("203.0.113.66")
	to, q := e.i.Say("google", a.url(a.begin("google", "confirm", "next", page)), "anna-g", justNow())
	x.back("google", to, q)
	needs()
	if g := e.through(a, "google", "confirm", "anna-g", justNow(), "next", page); g.to() != page {
		t.Fatal(g.to())
	}
	if g := answer(200); !strings.Contains(g.body, claudeBack+"?code=") {
		t.Fatal(g.body)
	}
	if n := len(e.a.ai.agents(1)); n != 0 {
		t.Error("ben got it")
	}
}

func TestHostedGoogleOlderVersion(t *testing.T) {
	e := newWithEnv(t)
	e.user("ben", true)
	anna, carl := e.user("anna", false), e.user("carl", false)
	for _, u := range []*User{anna, carl} {
		e.link(e.browser("203.0.113.9").login(netURL, u.Name), "google", u.Name+"-g")
	}
	e.stop()
	st, err := openStore(filepath.Join(e.cfg.StateDir, "burrow.db"))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = st.exec(`UPDATE users SET pw_hash='$2a$04$reset' WHERE id=?`, anna.ID)
	_, _ = st.exec(`DELETE FROM users WHERE id=?`, carl.ID)
	st.db.Close()
	e.start()
	x := e.browser("203.0.113.10")
	x.refused(e.through(x, "google", "login", "anna-g", nil), "isn't linked")
	x.refused(e.through(x, "google", "login", "carl-g", nil), "isn't linked")
	b := e.browser("203.0.113.11").login(netURL, "ben")
	e.link(b, "google", "anna-g") // theirs no longer
	b.want(200, "DELETE", netURL+"/api/signin/linked/google", nil)
	e.link(b, "google", "carl-g")
}

func TestHostedProviderSettings(t *testing.T) {
	i := standInIssuer(t)
	e := &withEnv{newHostEnv(t, "Music"), i}
	e.user("ben", true)
	b := e.browser("203.0.113.9").login(netURL, "ben")
	if g := b.send("GET", netURL+"/api/state", nil); strings.Contains(g.body, `"signin"`) {
		t.Fatal(g.body)
	}
	if g := b.begin("google", "login"); g.code != 404 {
		t.Fatal(g.code)
	}
	b.want(400, "POST", netURL+"/api/users", map[string]any{"username": "anna", "invite": true})
	put := func(code int, id string, body map[string]string) got {
		t.Helper()
		return b.want(code, "PUT", netURL+"/api/signin/providers/"+id, body)
	}
	put(404, "evil", map[string]string{"client_id": "x"})
	put(400, "google", map[string]string{"client_id": "gclient"})
	put(400, "apple", map[string]string{"client_id": "a", "team_id": "T", "key_id": "K", "key": "not a key"})
	b.old()
	put(403, "google", map[string]string{"client_id": "gclient", "secret": "secret"})
	b.want(200, "POST", netURL+"/api/app/confirm", map[string]string{"password": goodPass})
	key := appleKeyFile()
	put(200, "apple", map[string]string{"client_id": "aclient", "team_id": "TEAM", "key_id": "KEY", "key": key})
	g := put(200, "google", map[string]string{"client_id": "gclient", "secret": "secret"})
	var ps []providerView
	g.into(t, &ps)
	if !ps[0].On || !ps[0].Secret || ps[0].From != "settings" || ps[0].Redirect != netURL+"/signin/google/callback" || strings.Contains(g.body, `"secret"`) || strings.Contains(g.body, "PRIVATE") {
		t.Fatal(g.body)
	}
	put(200, "google", map[string]string{"client_id": "gclient"}) // the secret stays
	for _, k := range []string{"google", "apple"} {
		if v := e.a.st.get(confKey(k)); v == "" || strings.Contains(v, "secret") || strings.Contains(v, "client") {
			t.Fatal("saved as it is:", v)
		}
	}
	e.restart()
	e.link(b, "google", "ben-g")
	e.link(b, "apple", "ben-a")

	// nobody loses their only way in
	_, _ = e.a.st.exec(`UPDATE users SET pw_hash='' WHERE id=1`)
	_, _ = e.a.st.exec(`UPDATE identities SET pw=?`, sha(""))
	b.want(200, "DELETE", netURL+"/api/signin/providers/apple", nil)
	if g := b.want(409, "DELETE", netURL+"/api/signin/providers/google", nil); !strings.Contains(g.body, "ben has no other way") {
		t.Fatal(g.body)
	}
	b.want(409, "DELETE", netURL+"/api/signin/linked/google", nil) // Apple is off, so it doesn't count

	// the container's lines come first, and a mistake in them doesn't stop anything
	t.Setenv("BURROW_CONNECT_GOOGLE_CLIENT_ID", "from-env")
	e.restart()
	ps = nil
	b.want(200, "GET", netURL+"/api/signin/providers", nil).into(t, &ps)
	if ps[0].On || ps[0].From != "env" || !strings.Contains(ps[0].Error, "client secret") {
		t.Fatalf("%+v", ps[0])
	}
	put(400, "google", map[string]string{"client_id": "gclient", "secret": "secret"})
	f := filepath.Join(t.TempDir(), "s")
	_ = os.WriteFile(f, []byte("secret\n"), 0o600)
	t.Setenv("BURROW_CONNECT_GOOGLE_CLIENT_SECRET_FILE", f)
	e.restart()
	x := e.browser("203.0.113.10")
	e.through(x, "google", "login", "ben-g", nil)
	x.isIn("ben")
}

// Without a Connect server there is nothing new to see or to call.
func TestNoGoogleWithoutHosting(t *testing.T) {
	e := setup(t)
	for _, p := range []string{"/api/signin", "/api/signin/providers", "/signin/google", "/signin/google/callback"} {
		e.do("GET", p, nil, 404)
	}
	e.do("POST", "/api/signin/start", map[string]string{"provider": "google", "for": "login"}, 404)
	var n int
	_ = e.app.st.db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE name IN ('identities','invitations')`).Scan(&n)
	b, _ := json.Marshal(User{})
	if n != 0 || strings.Contains(string(b), "ways") || strings.Contains(string(b), "invited") {
		t.Fatal(n, string(b))
	}
}

func TestHostedGoogleThroughCloudflare(t *testing.T) {
	throughCloudflare.Store(true)
	defer throughCloudflare.Store(false)
	t.Run("Device", TestHostedGoogleForADevice)
	t.Run("Providers", TestHostedGoogleAndApple)
}
