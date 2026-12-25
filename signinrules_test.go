package main

// Several accounts for one user, an authenticator app for everyone, passwords turned off,
// and the way back by mail.

import (
	"database/sql"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

func (b *browser) linkedKey(email string) string {
	b.h.t.Helper()
	for _, l := range b.mine().Linked {
		if l.Email == email {
			return l.Key
		}
	}
	b.h.t.Fatal("not linked: " + email)
	return ""
}

func TestSeveralAccounts(t *testing.T) {
	e := newWithEnv(t)
	ben := e.user("ben", true)
	e.user("eve", false)
	b := e.browser("203.0.113.9").login(netURL, "ben")
	if u, _ := url.Parse(b.url(b.begin("google", "link"))); u.Query().Get("prompt") != "select_account" {
		t.Fatal("Google wouldn't ask which account:", u)
	}
	for _, s := range []string{"ben-1", "ben-2", "ben-3"} {
		e.link(b, "google", s)
	}
	e.link(b, "apple", "ben-a")
	for _, s := range []string{"ben-1", "ben-2", "ben-3"} {
		x := e.browser("203.0.113.20")
		e.through(x, "google", "login", s, nil)
		x.isIn("ben")
	}
	if e.link(b, "google", "ben-2"); len(b.mine().Linked) != 4 {
		t.Fatal("the same one twice")
	}
	eve := e.browser("203.0.113.8").login(netURL, "eve")
	for _, s := range []string{"ben-1", "ben-3"} {
		e.through(eve, "google", "link", s, nil)
		if m := eve.mine(); len(m.Linked) != 0 || !strings.Contains(m.Note, "another username") {
			t.Fatalf("%+v", m)
		}
	}
	// one is trusted and taken off without the others
	e.twoFactor(ben)
	key := b.linkedKey("ben-2@example.test")
	if g := b.want(404, "PATCH", netURL+"/api/signin/linked/google", map[string]any{"trusted": true, "code": "aaaaabbbbb"}); !strings.Contains(g.body, "isn't linked") {
		t.Fatal("which one:", g.body)
	}
	b.want(404, "DELETE", netURL+"/api/signin/linked/google", nil)
	eve.want(404, "DELETE", netURL+"/api/signin/linked/"+key, nil)
	eve.want(404, "PATCH", netURL+"/api/signin/linked/"+key, map[string]any{"trusted": false})
	b.want(200, "PATCH", netURL+"/api/signin/linked/"+key, map[string]any{"trusted": true, "code": "aaaaabbbbb"})
	for s, in := range map[string]bool{"ben-1": false, "ben-2": true, "ben-3": false} {
		x := e.browser("203.0.113.21")
		if e.through(x, "google", "login", s, nil); x.state().SignedIn != in {
			t.Fatal(s, "is in:", !in)
		}
	}
	b.want(200, "DELETE", netURL+"/api/signin/linked/"+key, nil)
	x := e.browser("203.0.113.22")
	x.refused(e.through(x, "google", "login", "ben-2", nil), "isn't linked")
	if e.through(x, "google", "login", "ben-1", nil); x.state().Connect.Signin.CodeFor != "ben" {
		t.Fatal("ben-1 is gone too")
	}
	if len(b.mine().Linked) != 3 {
		t.Fatal(b.mine())
	}
	e.link(eve, "google", "ben-2") // free now
	for i := range linksMax - 3 {
		e.link(b, "google", "more-"+string(rune('a'+i)))
	}
	e.through(b, "google", "link", "one-more", nil)
	if m := b.mine(); len(m.Linked) != linksMax || !strings.Contains(m.Note, "too many") {
		t.Fatalf("%d %s", len(m.Linked), m.Note)
	}
}

// The table of the version before, as it left it.
const identitiesBefore = `
CREATE TABLE IF NOT EXISTS identities (
  iss TEXT NOT NULL,
  sub TEXT NOT NULL,
  user_id INTEGER NOT NULL,
  provider TEXT NOT NULL,
  email TEXT NOT NULL DEFAULT '',
  pw TEXT NOT NULL,
  trusted TEXT NOT NULL DEFAULT '',
  created INTEGER NOT NULL,
  used INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY(iss, sub),
  UNIQUE(user_id, provider)
);`

func TestIdentitiesFromBefore(t *testing.T) {
	e := newWithEnv(t)
	u := e.user("ben", true)
	b := e.browser("203.0.113.9").login(netURL, "ben")
	e.link(b, "google", "ben-1")
	e.link(b, "apple", "ben-a")
	e.twoFactor(u)
	b.want(200, "PATCH", netURL+"/api/signin/linked/google", map[string]any{"trusted": true, "code": "aaaaabbbbb"})
	rows := func() (out []string) {
		return e.a.strs(`SELECT iss||'|'||sub||'|'||user_id||'|'||provider||'|'||email||'|'||pw||'|'||trusted||'|'||created||'|'||used FROM identities ORDER BY iss,sub`)
	}
	was := rows()
	if err := e.a.st.tx(func(tx *sql.Tx) error {
		_, err := tx.Exec(`ALTER TABLE identities RENAME TO x; ` + identitiesBefore + ` INSERT INTO identities SELECT * FROM x; DROP TABLE x; ALTER TABLE sessions DROP COLUMN way; DROP TABLE recovery_emails; DROP TABLE resets`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		e.restart()
		if now := rows(); len(was) != 2 || !slices.Equal(now, was) {
			t.Fatalf("%v\n%v", was, now)
		}
		if n := e.a.strs(`SELECT name FROM sqlite_master WHERE name LIKE 'identities%' ORDER BY name`); !slices.Equal(n, []string{"identities", "identities_user"}) {
			t.Fatal(n)
		}
		b.isIn("ben")
	}
	e.link(b, "google", "ben-2")
	x := e.browser("203.0.113.10")
	e.through(x, "google", "login", "ben-1", nil) // still enough by itself
	x.isIn("ben")
}

type signinAt struct {
	SetupFor string `json:"setup_for"`
	Note     string
	Forgot   bool
}

func (b *browser) door(base string) (in bool, s signinAt) {
	b.h.t.Helper()
	var v struct {
		SignedIn bool `json:"signed_in"`
		Connect  struct{ Signin signinAt }
	}
	b.want(200, "GET", base+"/api/state", nil).into(b.h.t, &v)
	return v.SignedIn, v.Connect.Signin
}

// enroll sets up an authenticator app at the door and returns the recovery codes.
func (b *browser) enroll(base string) []string {
	b.h.t.Helper()
	var st struct{ Secret string }
	b.want(200, "POST", base+"/api/2fa/start", map[string]string{}).into(b.h.t, &st)
	raw, _ := b32.DecodeString(st.Secret)
	b.want(400, "POST", base+"/api/2fa/enable", map[string]string{"code": "12"})
	var out struct {
		Codes []string `json:"recovery_codes"`
	}
	b.want(200, "POST", base+"/api/2fa/enable", map[string]string{"code": totpCode(raw, uint64(time.Now().Unix()/30))}).into(b.h.t, &out)
	return out.Codes
}

func TestAuthenticatorForEveryone(t *testing.T) {
	e := newWithEnv(t)
	ben := e.user("ben", true)
	e.user("ann", false, "Music")
	e.user("cat", false, "Music")
	b := e.browser("203.0.113.9").login(netURL, "ben")
	ann := e.browser("203.0.113.10").login(netURL, "ann")
	home := e.browser("192.168.5.7").login(homeURL, "ann")
	e.link(ann, "google", "ann-g")
	rules := func(code int, v map[string]any) got {
		t.Helper()
		return b.want(code, "PUT", netURL+"/api/signin/rules", v)
	}
	ann.want(403, "PUT", netURL+"/api/signin/rules", map[string]any{"required": false})
	if g := rules(409, map[string]any{"required": true}); !strings.Contains(g.body, "your own") {
		t.Fatal(g.body)
	}
	e.twoFactor(ben)
	b.old()
	rules(403, map[string]any{"required": true})
	b.want(200, "POST", netURL+"/api/app/confirm", map[string]string{"password": goodPass})
	rules(200, map[string]any{"required": true})
	b.isIn("ben")
	b.want(409, "POST", netURL+"/api/2fa/disable", map[string]string{"password": goodPass, "code": "aaaaabbbbb"})

	// sessions from before open nothing, wherever they are, also not the page for a device
	// or an AI
	shut := func(x *browser, base string) {
		t.Helper()
		for _, p := range [][2]string{{"GET", "/api/ls?path=Music"}, {"GET", "/api/raw?path=Music/in%20Music.txt"}, {"GET", "/api/app/state"}, {"GET", "/api/app/events"}, {"GET", "/api/signin"}, {"POST", "/api/password"}, {"POST", "/api/tokens"}, {"POST", "/api/devices/pair"}, {"POST", "/api/app/confirm"}, {"POST", "/api/app/invites"}, {"GET", "/api/settings"}, {"POST", "/api/2fa/disable"}, {"PUT", "/api/signin/recovery"}, {"POST", "/api/signin/recovery/code"}} {
			if g := x.send(p[0], base+p[1], map[string]string{}); g.code != 401 {
				t.Errorf("%v: %d %s", p, g.code, g.body)
			}
		}
	}
	shut(ann, netURL)
	shut(home, homeURL)
	if g := ann.begin("google", "link"); g.code != 401 {
		t.Fatal(g.code)
	}
	if g := ann.want(303, "GET", e.pc("PC", false).startSignin(), nil); strings.HasPrefix(g.to(), "/consent") {
		t.Fatal("a device gets in:", g.to())
	}
	ann.old()
	if _, err := e.a.st.exec(`UPDATE sessions SET expires=expires-3600`); err != nil {
		t.Fatal(err)
	}
	if in, s := ann.door(netURL); in || s.SetupFor != "" || !strings.Contains(s.Note, "authenticator") {
		t.Fatalf("an old session sets one up: %+v", s)
	}
	ann.want(401, "POST", netURL+"/api/2fa/start", map[string]string{})

	// someone else who knows the password waits for ann to set it up
	thief := e.browser("198.51.100.1").login(netURL, "ann")
	for _, x := range []struct {
		b    *browser
		base string
	}{{home, homeURL}} {
		x.b.login(x.base, "ann")
		if in, s := x.b.door(x.base); in || s.SetupFor != "ann" {
			t.Fatalf("%+v", s)
		}
		shut(x.b, x.base)
		codes := x.b.enroll(x.base)
		x.b.want(200, "GET", x.base+"/api/ls?path=Music", nil)
		if len(codes) != 10 {
			t.Fatal(codes)
		}
		if in, _ := thief.door(netURL); in || thief.send("GET", netURL+"/api/ls?path=Music", nil).code != 401 {
			t.Fatal("the other session is in without a code")
		}
		if g := ann.try(netURL, "ann", goodPass, ""); g.code != 401 || !strings.Contains(g.body, "need_code") {
			t.Fatal(g.code, g.body)
		}
		if g := ann.try(netURL, "ann", goodPass, codes[0]); g.code != 200 {
			t.Fatal(g.code, g.body)
		}
		ann.isIn("ann")
	}

	// Google doesn't count, trusted or not
	key := ann.linkedKey("ann-g@example.test")
	ann.want(409, "PATCH", netURL+"/api/signin/linked/"+key, map[string]any{"trusted": true, "code": "x"})
	u, _ := e.a.userByName("ann")
	_, _ = e.a.st.exec(`UPDATE identities SET trusted=? WHERE user_id=?`, u.trustMark(), u.ID)
	x := e.browser("203.0.113.12")
	if e.through(x, "google", "login", "ann-g", nil); x.state().SignedIn || x.state().Connect.Signin.CodeFor != "ann" {
		t.Fatal("Google counted")
	}
	cat := e.browser("203.0.113.13").login(netURL, "cat")
	cat.enroll(netURL)
	e.link(cat, "google", "cat-g")
	b.want(200, "POST", netURL+"/api/app/confirm", map[string]string{"password": goodPass})
	b.want(200, "PATCH", netURL+"/api/users/"+cat.id(), map[string]any{"reset_2fa": true})
	shut(cat, netURL)
	y := e.browser("203.0.113.14")
	e.through(y, "google", "login", "cat-g", nil)
	if in, s := y.door(netURL); in || s.SetupFor != "cat" {
		t.Fatalf("%+v", s)
	}
	// and then it does: for the one who came with it, not for one with a password
	rules(200, map[string]any{"counts": true})
	y.isIn("cat")
	shut(cat, netURL)
	x = e.browser("203.0.113.15")
	e.through(x, "google", "login", "ann-g", nil) // trusted, as chosen before
	x.isIn("ann")
	y.want(200, "POST", netURL+"/api/password", map[string]string{"current": goodPass, "new": goodPass + "2"})
	y.isIn("cat") // still the one who came with Google
	rules(200, map[string]any{"counts": false})
	if in, _ := y.door(netURL); in {
		t.Fatal("still in")
	}
	rules(200, map[string]any{"required": false})
	y.isIn("cat")
}

func (b *browser) id() string {
	b.h.t.Helper()
	u, _ := url.Parse(netURL)
	for _, c := range b.c.Jar.Cookies(u) {
		if c.Name == "__Host-burrow_login" {
			return b.h.a.strs(`SELECT user_id FROM sessions WHERE id=?`, sha(c.Value))[0]
		}
	}
	b.h.t.Fatal("no session")
	return ""
}

func TestPasswordOff(t *testing.T) {
	e := newWithEnv(t)
	e.user("ben", true)
	e.user("ann", false, "Music")
	b := e.browser("203.0.113.9").login(netURL, "ben")
	ann := e.browser("203.0.113.10").login(netURL, "ann")
	other := e.browser("203.0.113.11").login(netURL, "ann")
	if g := ann.begin("google", "no-password"); g.code != 409 {
		t.Fatal("without an account:", g.code)
	}
	e.link(ann, "google", "ann-g")
	e.link(b, "google", "ben-g")
	ann.old()
	if g := ann.begin("google", "no-password"); g.code != 403 || !strings.Contains(g.body, `"code":"password"`) {
		t.Fatal(g.code, g.body)
	}
	ann.want(200, "POST", netURL+"/api/app/confirm", map[string]string{"password": goodPass})
	stays := func(what, says string) {
		t.Helper()
		if m := ann.mine(); !m.Password || !strings.Contains(m.Note, says) {
			t.Fatalf("%s: %+v", what, m)
		}
	}
	for what, claims := range map[string]map[string]any{"not said": nil, "an hour ago": {"auth_time": time.Now().Add(-time.Hour).Unix()}} {
		e.through(ann, "google", "no-password", "ann-g", claims)
		stays(what, "didn't confirm")
	}
	e.through(ann, "google", "no-password", "ben-g", justNow())
	stays("someone else's", "isn't the Google account")
	e.through(ann, "google", "no-password", "nobody", justNow())
	stays("nobody's", "isn't the Google account")
	to, q := e.i.Say("google", ann.url(ann.begin("google", "no-password")), "ann-g", justNow())
	if other.back("google", to, q); !other.mine().Password {
		t.Fatal("in another browser")
	}
	if g := ann.begin("google", "no-passwords"); g.code != 403 {
		t.Fatal("not an admin:", g.code)
	}

	// a password is wrong now wherever it is taken, in the same words and as slowly
	wrong := e.browser("198.51.100.3").try(netURL, "ann", "wrong wrong", "")
	if g := e.through(ann, "google", "no-password", "ann-g", justNow()); g.to() != settingsPage || ann.mine().Password {
		t.Fatal(g.to(), ann.mine())
	}
	if other.state().SignedIn {
		t.Fatal("the other browser stays in")
	}
	for i, base := range []string{netURL, homeURL} {
		x := e.browser([]string{"203.0.113.12", "192.168.5.7"}[i])
		start := time.Now()
		g := x.try(base, "ann", goodPass, "")
		if g.code != wrong.code || g.body != wrong.body {
			t.Fatalf("%s: %d %s, a wrong one: %d %s", base, g.code, g.body, wrong.code, wrong.body)
		}
		took := time.Since(start)
		start = time.Now()
		x.try(base, "nobody", goodPass, "")
		if d := time.Since(start); took > 4*d || d > 4*took {
			t.Errorf("%s: %v, and %v for nobody", base, took, d)
		}
	}
	ann.old()
	for _, p := range [][2]string{{"/api/app/invites", `{"password":"` + goodPass + `"}`}, {"/api/app/confirm", `{"password":"` + goodPass + `"}`}, {"/api/devices/pair", `{}`}, {"/api/password", `{"current":"` + goodPass + `","new":"another password"}`}} {
		if g := ann.send("POST", netURL+p[0], []byte(p[1])); g.code != 403 || !strings.Contains(g.body, `"need":"google"`) {
			t.Fatal(p, g.code, g.body)
		}
	}
	e.through(ann, "google", "confirm", "ann-g", justNow())
	ann.want(200, "POST", netURL+"/api/app/invites", map[string]any{"hours": 1})

	// it stays that way in, and Google stays on, as long as ann depends on them
	if g := ann.want(409, "DELETE", netURL+"/api/signin/linked/"+ann.linkedKey("ann-g@example.test"), nil); !strings.Contains(g.body, "only way") {
		t.Fatal(g.body)
	}
	if who := e.a.onlyWith("google"); who != "ann" {
		t.Fatal(who)
	}
	e.link(ann, "google", "ann-2")
	ann.want(200, "DELETE", netURL+"/api/signin/linked/"+ann.linkedKey("ann-g@example.test"), nil)
	e.restart()
	x := e.browser("203.0.113.14")
	e.through(x, "google", "login", "ann-2", nil)
	x.isIn("ann")
	// and back
	ann.want(200, "POST", netURL+"/api/password", map[string]string{"new": goodPass})
	e.browser("203.0.113.15").login(netURL, "ann")
	e.through(x, "google", "login", "ann-2", nil)
	x.isIn("ann")

	// an authenticator app stands in where Google says nothing
	u, _ := e.a.userByName("ann")
	e.twoFactor(u)
	if e.through(ann, "google", "no-password", "ann-2", nil); ann.mine().Password {
		t.Fatalf("%+v", ann.mine())
	}
}

func TestPasswordsOffForEveryone(t *testing.T) {
	e := newWithEnv(t)
	ben := e.user("ben", true)
	e.user("ann", false, "Music")
	off := e.user("off", false)
	_, _ = e.a.st.exec(`UPDATE users SET disabled=1 WHERE id=?`, off.ID)
	b := e.browser("203.0.113.9").login(netURL, "ben")
	ann := e.browser("203.0.113.10").login(netURL, "ann")
	e.link(b, "google", "ben-g")
	if g := b.begin("google", "no-passwords"); g.code != 409 || !strings.Contains(g.body, "ann has no") {
		t.Fatal(g.code, g.body)
	}
	b.want(400, "PUT", netURL+"/api/signin/rules", map[string]any{"passwords": false})
	e.link(ann, "apple", "ann-a")
	// ann unlinks while ben is at Google
	to, q := e.i.Say("google", b.url(b.begin("google", "no-passwords")), "ben-g", justNow())
	ann.want(200, "DELETE", netURL+"/api/signin/linked/apple", nil)
	b.back("google", to, q)
	if m := b.mine(); !m.Password || !strings.Contains(m.Note, "ann has no") {
		t.Fatalf("%+v", m)
	}
	e.link(ann, "apple", "ann-a")
	e.through(b, "google", "no-passwords", "ben-g", nil)
	if m := b.mine(); !m.Password || !strings.Contains(m.Note, "didn't confirm") {
		t.Fatalf("%+v", m)
	}
	e.through(b, "google", "no-passwords", "ben-g", justNow())
	if b.mine().Password || !e.a.passwordsOff() || len(e.a.strs(`SELECT id FROM users WHERE pw_hash<>''`)) != 0 {
		t.Fatalf("%+v", b.mine())
	}
	ann.isIn("ann")
	for _, n := range []string{"ben", "ann"} {
		if g := e.browser("192.168.5.7").try(homeURL, n, goodPass, ""); g.code != 401 {
			t.Fatal(n, g.code)
		}
	}
	x := e.browser("203.0.113.12")
	e.through(x, "apple", "login", "ann-a", nil)
	x.isIn("ann")
	// nobody gets a password any more
	ann.want(409, "POST", netURL+"/api/password", map[string]string{"new": goodPass})
	b.want(409, "POST", netURL+"/api/users", map[string]any{"username": "dan", "password": goodPass})
	b.want(200, "POST", netURL+"/api/users", map[string]any{"username": "dan", "invite": true})
	path := netURL + "/api/users/" + ann.id()
	b.want(409, "PATCH", path, map[string]any{"password": goodPass})
	// ann lost her Apple account: a new invitation ends everything from before
	var inv invitation
	b.want(200, "POST", path+"/invite", map[string]any{}).into(t, &inv)
	if ann.state().SignedIn || x.state().SignedIn {
		t.Fatal("still in")
	}
	x.refused(e.through(x, "apple", "login", "ann-a", nil), "isn't linked")
	_, tok, _ := strings.Cut(inv.URL, "#invite=")
	e.through(x, "google", "invite", "ann-new", nil, "invite", tok)
	x.isIn("ann")
	b.want(409, "POST", netURL+"/api/users/1/invite", map[string]any{})
	// back on: each sets one again
	b.want(200, "PUT", netURL+"/api/signin/rules", map[string]any{"passwords": true})
	b.want(200, "POST", netURL+"/api/password", map[string]string{"new": goodPass})
	e.browser("203.0.113.13").login(netURL, "ben")
	_ = ben
}

func TestRecoveryEmail(t *testing.T) {
	e := newWithEnv(t)
	ben := e.user("ben", true)
	e.user("ann", false, "Music")
	b := e.browser("203.0.113.9").login(netURL, "ben")
	ann := e.browser("203.0.113.10").login(netURL, "ann")
	if _, s := e.browser("203.0.113.11").door(netURL); s.Forgot {
		t.Fatal("offered without mail")
	}
	ann.want(409, "PUT", netURL+"/api/signin/recovery", map[string]string{"email": "ann@old.test"})
	e.browser("203.0.113.11").want(404, "POST", netURL+"/api/signin/forgot", map[string]string{"user": "ann"})
	s := newMailServer(t, "tls", "PLAIN")
	b.want(200, "PUT", netURL+"/api/mail", s.conf())

	recovery := func() string {
		t.Helper()
		var v struct{ Recovery string }
		ann.want(200, "GET", netURL+"/api/signin", nil).into(t, &v)
		return v.Recovery
	}
	set := func(to string) {
		t.Helper()
		ann.want(200, "PUT", netURL+"/api/signin/recovery", map[string]string{"email": to})
		m := s.next(s.count())
		if m.to != "<"+to+">" {
			t.Fatal(m.to)
		}
		ann.want(200, "POST", netURL+"/api/signin/recovery/code", map[string]string{"code": sixDigits.FindString(m.body)})
		if recovery() != to {
			t.Fatal(recovery())
		}
	}
	ann.want(400, "PUT", netURL+"/api/signin/recovery", map[string]string{"email": "ann@old.test\r\nBcc: x@y.test"})
	ann.want(200, "PUT", netURL+"/api/signin/recovery", map[string]string{"email": "ann@old.test"})
	ann.want(400, "POST", netURL+"/api/signin/recovery/code", map[string]string{"code": "12"})
	b.want(400, "POST", netURL+"/api/signin/recovery/code", map[string]string{"code": sixDigits.FindString(s.next(1).body)}) // ann's
	if recovery() != "" {
		t.Fatal("before the code")
	}
	set("ann@old.test")
	ann.old()
	ann.want(403, "PUT", netURL+"/api/signin/recovery", map[string]string{"email": "ann@new.test"})
	ann.want(403, "DELETE", netURL+"/api/signin/recovery", nil)
	ann.want(200, "POST", netURL+"/api/app/confirm", map[string]string{"password": goodPass})
	set("ann@new.test")
	if m := s.next(4); m.to != "<ann@old.test>" || !strings.Contains(m.body, "no longer the recovery email of ann") {
		t.Fatalf("%+v", m)
	}

	// the same for everyone, and only ann gets something
	n := s.count()
	x := e.browser("203.0.113.12")
	if _, s := x.door(netURL); !s.Forgot {
		t.Fatal("not offered")
	}
	was := x.want(200, "POST", netURL+"/api/signin/forgot", map[string]string{"user": "ben"}).body // has no address
	for _, who := range []string{"nobody", "", "Ann "} {
		if g := x.want(200, "POST", netURL+"/api/signin/forgot", map[string]string{"user": who}); g.body != was {
			t.Fatal(g.body)
		}
	}
	token := func(m mailGot) string {
		t.Helper()
		_, tok, ok := strings.Cut(m.body, netURL+"/#reset=")
		if !ok || m.to != "<ann@new.test>" {
			t.Fatalf("%+v", m)
		}
		return strings.Fields(tok)[0]
	}
	tok := token(s.next(n + 1))
	if s.count() != n+1 {
		t.Fatal(s.count() - n)
	}
	if v := e.a.strs(`SELECT hash FROM resets`); len(v) != 1 || v[0] != sha(tok) {
		t.Fatal("stored as it is:", v)
	}
	use := func(code int, tok, pass, second string) got {
		t.Helper()
		return x.want(code, "POST", netURL+"/api/signin/reset", map[string]any{"token": tok, "password": pass, "code": second, "go": true})
	}
	if g := x.want(200, "POST", netURL+"/api/signin/reset", map[string]string{"token": tok}); g.body != `{"code":false,"password":true,"username":"ann"}`+"\n" {
		t.Fatal(g.body)
	}
	use(400, tok, "short", "")
	use(410, "guess", "another password", "")
	use(200, tok, "another password", "")
	x.isIn("ann")
	if ann.state().SignedIn {
		t.Fatal("the other session goes on")
	}
	use(410, tok, "yet another one", "")
	if g := ann.try(netURL, "ann", "another password", ""); g.code != 200 || recovery() != "ann@new.test" {
		t.Fatal(g.code, recovery())
	}
	ask := func() string {
		t.Helper()
		n := s.count()
		go e.a.mailReset("ann")
		return token(s.next(n + 1))
	}

	// a newer link ends the one before; time, a new password and a new address end it too
	tok, again := ask(), ask()
	use(410, tok, "another password", "")
	_, _ = e.a.st.exec(`UPDATE resets SET expires=?`, now()-1)
	use(410, again, "another password", "")
	tok = ask()
	ann.want(200, "POST", netURL+"/api/password", map[string]string{"current": "another password", "new": goodPass})
	use(410, tok, "another password", "")

	// the code is still asked for
	u, _ := e.a.userByName("ann")
	e.twoFactor(u)
	tok = ask()
	x.want(200, "POST", netURL+"/api/logout", nil)
	use(401, tok, "another password", "")
	use(401, tok, "another password", "000000")
	if x.state().SignedIn {
		t.Fatal("in without the code")
	}
	use(200, tok, "another password", "aaaaa-bbbbb")
	x.isIn("ann")

	// with the password off it opens one sign-in, good for linking another account
	e.link(x, "google", "ann-g")
	e.through(x, "google", "no-password", "ann-g", justNow())
	tok = ask()
	y := e.browser("203.0.113.13")
	if g := y.want(200, "POST", netURL+"/api/signin/reset", map[string]string{"token": tok}); !strings.Contains(g.body, `"password":false`) {
		t.Fatal(g.body)
	}
	y.want(401, "POST", netURL+"/api/signin/reset", map[string]any{"token": tok, "go": true})
	y.want(200, "POST", netURL+"/api/signin/reset", map[string]any{"token": tok, "code": "cccccddddd", "go": true, "password": "a sneaky password"})
	y.isIn("ann")
	if y.mine().Password {
		t.Fatal("it set a password")
	}
	e.link(y, "google", "ann-2")

	// an admin's reset ends the address, also one by an older version, which doesn't know it
	b.want(200, "POST", netURL+"/api/app/confirm", map[string]string{"password": goodPass})
	b.want(200, "PATCH", netURL+"/api/users/"+y.id(), map[string]any{"password": goodPass})
	if u, _ = e.a.userByName("ann"); e.a.recoveryOf(u) != "" {
		t.Fatal(e.a.recoveryOf(u))
	}
	_, _ = e.a.st.exec(`INSERT INTO recovery_emails VALUES(?,'ann@x.test',?,1)`, u.ID, sha("older"))
	if e.a.recoveryOf(u) != "" {
		t.Fatal("tied to nothing")
	}

	// limits, for each name and address
	z := e.browser("203.0.113.99")
	last := 0
	for range 6 {
		last = z.send("POST", netURL+"/api/signin/forgot", map[string]string{"user": "nobody2"}).code
	}
	if last != 429 {
		t.Fatal("no limit for a name:", last)
	}
	for i := range 6 {
		last = z.send("POST", netURL+"/api/signin/forgot", map[string]string{"user": "n" + string(rune('a'+i))}).code
	}
	if last != 429 {
		t.Fatal("no limit for an address:", last)
	}
	_ = ben
}

// reset-password in the container is the way back when nothing else is left.
func TestResetInTheContainer(t *testing.T) {
	e := newWithEnv(t)
	e.user("ben", true)
	b := e.browser("203.0.113.9").login(netURL, "ben")
	e.link(b, "google", "ben-g")
	e.through(b, "google", "no-passwords", "ben-g", justNow())
	e.stop()
	out := runMain(t, e.cfg, "reset-password", "ben")
	_, pass, ok := strings.Cut(out, "Temporary password for ben: ")
	if !ok {
		t.Fatal(out)
	}
	e.start()
	if e.a.passwordsOff() {
		t.Fatal("still off")
	}
	if g := b.try(homeURL, "ben", strings.Fields(pass)[0], ""); g.code != 200 {
		t.Fatal(g.code, g.body)
	}
}

// runMain is the program with these arguments, in a process of its own.
func runMain(t *testing.T, c Config, args ...string) string {
	t.Helper()
	x := exec.Command(os.Args[0], "-test.run=^TestAsProgram$")
	x.Env = append(os.Environ(), "BURROW_TEST_ARGS="+strings.Join(args, " "), "BURROW_STATE="+c.StateDir, "BURROW_DATA="+c.DataDir, "BURROW_DROP="+c.DropDir)
	out, err := x.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %v\n%s", args, err, out)
	}
	return string(out)
}

func TestAsProgram(t *testing.T) {
	args := os.Getenv("BURROW_TEST_ARGS")
	if args == "" {
		t.Skip("for runMain")
	}
	os.Args = append([]string{"burrow"}, strings.Fields(args)...)
	main()
}
