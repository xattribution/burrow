package broker_test

import (
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"burrow/internal/account"
	"burrow/internal/broker"
	"burrow/internal/broker/brokertest"
)

const annsPassword = "correct horse battery"

// tab is a browser on the website.
type tab struct {
	t *testing.T
	s *brokertest.Server
	*http.Client
}

type answer struct {
	status   int
	page, to string
}

func newTab(t *testing.T, s *brokertest.Server) *tab { return &tab{t, s, brokertest.Browser()} }

func (b *tab) done(res *http.Response, err error) answer {
	b.t.Helper()
	if err != nil {
		b.t.Fatal(err)
	}
	defer res.Body.Close()
	p, _ := io.ReadAll(res.Body)
	return answer{res.StatusCode, string(p), res.Header.Get("Location")}
}

func (b *tab) get(path string) answer { b.t.Helper(); return b.done(b.Get(b.s.URL + path)) }

// send opens page and posts a form to path with the token found there.
func (b *tab) send(page, path string, kv ...string) answer {
	b.t.Helper()
	v := url.Values{"csrf": {between(b.get(page).page, `name="csrf" value="`, `"`)}}
	for i := 0; i < len(kv); i += 2 {
		v.Set(kv[i], kv[i+1])
	}
	return b.done(b.PostForm(b.s.URL+path, v))
}

func (b *tab) signIn(name, password string) answer {
	b.t.Helper()
	return b.send("/signin", "/signin/password", "username", name, "password", password)
}

// signInFrom signs in from another address, on a server that believes X-Forwarded-For.
func (b *tab) signInFrom(ip, name, password string) answer {
	b.t.Helper()
	return b.sendFrom(ip, "/signin", "/signin/password", "username", name, "password", password)
}

func (b *tab) sendFrom(ip, page, path string, kv ...string) answer {
	b.t.Helper()
	v := url.Values{"csrf": {between(b.get(page).page, `name="csrf" value="`, `"`)}}
	for i := 0; i < len(kv); i += 2 {
		v.Set(kv[i], kv[i+1])
	}
	req, _ := http.NewRequest("POST", b.s.URL+path, strings.NewReader(v.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Forwarded-For", ip)
	return b.done(b.Do(req))
}

func (a answer) want(t *testing.T, status int, text string) {
	t.Helper()
	if a.status != status || !strings.Contains(a.page+a.to, text) {
		t.Fatalf("got %d %s %s, want %d with %q", a.status, a.to, a.page, status, text)
	}
}

func invite(t *testing.T, s *brokertest.Server) string {
	t.Helper()
	k, _, err := broker.Invite(s.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// signInAs signs the device in with a username and password.
func (d *dev) signInAs(name, password string) redeemed {
	d.t.Helper()
	u, _ := url.Parse(d.s.SignInAs(d.signinURL(), name, password))
	var r redeemed
	d.redeem(u.Query().Get("code")).into(d.t, &r)
	d.acct = r.Account
	return r
}

// start makes the device the first on its account's list.
func (d *dev) start() {
	d.t.Helper()
	r, _, err := account.Start(d.acct, d.Identity, d.kind)
	if err != nil {
		d.t.Fatal(err)
	}
	d.post(r.Entries[0]).into(d.t, &struct{ Seq int }{})
	d.r = r
}

func TestFirstLaunch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "connect.db")
	var mu sync.Mutex
	log := ""
	conf := func(c *broker.Config) {
		brokertest.Passwords(c)
		c.DBPath = path
		c.Logf = func(f string, a ...any) { mu.Lock(); log += fmt.Sprintf(f, a...) + "\n"; mu.Unlock() }
	}
	logged := func(s *brokertest.Server) string {
		mu.Lock()
		log = ""
		mu.Unlock()
		if err := s.LogSetup(); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		defer mu.Unlock()
		return log
	}
	var key string
	t.Run("before", func(t *testing.T) {
		s := brokertest.NewTest(t, conf)
		key = invite(t, s)
		if l := logged(s); !strings.Contains(l, s.URL+"/setup#"+key) || !strings.Contains(l, "Setup key: "+key) {
			t.Fatal(l)
		}
	})
	s := brokertest.NewTest(t, conf)
	if again := invite(t, s); again != key {
		t.Fatal("a restart changed the setup key")
	}
	b := newTab(t, s)
	for _, p := range []string{"/", "/signin", "/account", "/signin/password"} {
		if a := b.get(p); a.status != 303 || a.to != "/setup" {
			t.Errorf("%s led to %d %s", p, a.status, a.to)
		}
	}
	d := newDev(t, s, "windows")
	q := strings.TrimPrefix(d.signinURL(), s.URL+"/signin?")
	b.get("/signin/password?"+q).want(t, 303, "/setup?"+q)

	set := func(b *tab, kv ...string) answer { return b.send("/setup", "/setup?"+q, kv...) }
	set(b, "key", "BBBB-BBBB-BBBB-BBBB", "username", "ann", "password", annsPassword).want(t, 400, "key isn&#39;t right")
	set(b, "key", "", "username", "ann", "password", annsPassword).want(t, 400, "key isn&#39;t right")
	for _, n := range []string{"a", "ann smith", "änn", "ann/x", strings.Repeat("a", 65), ""} {
		set(b, "key", key, "username", n, "password", annsPassword).want(t, 400, "2 to 64")
	}
	set(b, "key", key, "username", "ann", "password", "nine char").want(t, 400, "at least 10")
	set(b, "key", key, "username", "ann", "password", strings.Repeat("é", 37)).want(t, 400, "too long")
	if a := b.done(b.PostForm(s.URL+"/setup", url.Values{"key": {key}, "username": {"ann"}, "password": {annsPassword}})); a.status != 403 {
		t.Fatal("no form token needed", a.status)
	}
	if a := set(b, "key", key, "username", "ann", "password", "nine char"); !strings.Contains(a.page, key) || strings.Contains(a.page, "nine char") {
		t.Fatal("the key has to be typed again, or the page shows the password")
	}

	// two at once: one of them gets it, and typing it sloppily is fine
	var wg sync.WaitGroup
	got := make([]answer, 4)
	for i := range got {
		wg.Go(func() {
			got[i] = set(newTab(t, s), "key", " "+strings.ToLower(strings.ReplaceAll(key, "-", " ")), "username", fmt.Sprint("Ann.", i), "password", annsPassword)
		})
	}
	wg.Wait()
	name := ""
	for i, a := range got {
		if a.status == 303 && strings.HasPrefix(a.to, "/consent?") && name == "" {
			name = fmt.Sprint("Ann.", i)
		} else if a.status == 303 {
			t.Fatal("the setup key worked twice")
		}
	}
	if name == "" {
		t.Fatal(got)
	}
	if l := logged(s); l != "" {
		t.Fatal("still says first launch", l)
	}
	b.get("/").want(t, 200, "Connect your devices")
	set(b, "key", key, "username", "bob", "password", annsPassword).want(t, 400, "already used")

	// the last account takes its login with it, and the key is a new one
	a := newTab(t, s)
	a.signIn(name, annsPassword).want(t, 303, "/account")
	mu.Lock()
	log = ""
	mu.Unlock()
	a.send("/account", "/account/delete", "confirm", strings.ToUpper(name)).want(t, 200, "Account deleted")
	mu.Lock()
	l := log
	mu.Unlock()
	if !strings.Contains(l, "/setup#") || strings.Contains(l, key) {
		t.Fatal(l)
	}
	b.get("/signin").want(t, 303, "/setup")
	set(b, "key", key, "username", "bob", "password", annsPassword).want(t, 400, "already used")
	set(b, "key", invite(t, s), "username", "bob", "password", annsPassword).want(t, 303, "/consent?")
}

func TestPasswordSignIn(t *testing.T) {
	s := brokertest.NewTest(t, brokertest.Passwords)
	if to := s.AddLogin("Ann.B", annsPassword); to != "/account?done=setup" {
		t.Fatal(to)
	}
	var c struct {
		Providers  []string
		SelfHosted bool `json:"self_hosted"`
	}
	req, _ := http.NewRequest("GET", s.URL+"/v1/config", nil)
	do(t, req).into(t, &c)
	if fmt.Sprint(c.Providers) != "[password]" || !c.SelfHosted {
		t.Fatalf("%+v", c)
	}

	d := newDev(t, s, "windows")
	if r := d.signInAs(" ann.b", annsPassword); r.Email != "Ann.B" || r.Provider != "password" || r.Devices != 0 {
		t.Fatalf("%+v", r)
	}
	d.start()
	var me struct{ Email, Provider string }
	d.call("GET", "/v1/me", nil).into(t, &me)
	if me.Email != "Ann.B" || me.Provider != "password" {
		t.Fatalf("%+v", me)
	}

	// a screen without a browser
	n := newDev(t, s, "nas")
	var u struct {
		UserCode string `json:"user_code"`
	}
	n.call("POST", "/v1/signin/device", map[string]any{"device": n.Public, "kind": "nas"}).into(t, &u)
	b := newTab(t, s)
	to := b.send("/device", "/device", "user_code", u.UserCode)
	if to.status != 303 {
		t.Fatal(to)
	}
	s.SignInAs(s.URL+to.to, "ann.b", annsPassword)
	var r redeemed
	n.call("POST", "/v1/signin/device/poll", map[string]any{"user_code": u.UserCode}).into(t, &r)
	if r.Account != d.acct || r.Devices != 1 {
		t.Fatalf("%+v", r)
	}

	// an unknown name, a wrong password and one that only begins right all get the same answer
	page := func(name, pw string) string {
		a := newTab(t, s).signIn(name, pw)
		if a.status != 400 || strings.Contains(a.page, pw) {
			t.Fatal(a.status)
		}
		return strings.ReplaceAll(strings.ReplaceAll(a.page, between(a.page, `name="csrf" value="`, `"`), ""), name, "")
	}
	if page("ann.b", "wrong password") != page("nobody", "wrong password") || page("ann.b", annsPassword+strings.Repeat("x", 72)) != page("no/body", annsPassword) {
		t.Fatal("the answer tells which usernames exist")
	}
	long := strings.Repeat("p", 72)
	s.AddLogin("long", long)
	if a := newTab(t, s).signIn("long", long); a.status != 303 {
		t.Fatal(a.status)
	}
	if a := newTab(t, s).signIn("long", long+"p"); a.status != 400 {
		t.Fatal("the end of a long password isn't looked at")
	}

	// the forms belong to this browser and this site
	b = newTab(t, s)
	v := url.Values{"username": {"ann.b"}, "password": {annsPassword}}
	b.done(b.PostForm(s.URL+"/signin/password", v)).want(t, 403, "out of date")
	v.Set("csrf", between(newTab(t, s).get("/signin").page, `name="csrf" value="`, `"`))
	b.get("/signin")
	b.done(b.PostForm(s.URL+"/signin/password", v)).want(t, 403, "out of date")
	v.Set("csrf", between(b.get("/signin").page, `name="csrf" value="`, `"`))
	post, _ := http.NewRequest("POST", s.URL+"/signin/password", strings.NewReader(v.Encode()))
	post.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	post.Header.Set("Origin", "https://evil.example")
	b.done(b.Do(post)).want(t, 403, "another website")
}

func TestUnknownNameTakesAsLong(t *testing.T) {
	s := brokertest.NewTest(t, brokertest.Passwords, func(c *broker.Config) { c.PasswordCost = 0 }) // as it really runs
	s.AddLogin("ann", annsPassword)
	db, err := sql.Open("sqlite", "file:"+s.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var hash string
	if err := db.QueryRow(`SELECT hash FROM logins`).Scan(&hash); err != nil || !strings.HasPrefix(hash, "$2a$12$") {
		t.Fatal(hash, err)
	}
	// In turns, so a machine that gets busy in the middle slows both.
	took := func(names ...string) []time.Duration {
		tabs, least := []*tab{}, []time.Duration{}
		for range names {
			tabs, least = append(tabs, newTab(t, s)), append(least, time.Hour)
		}
		for range 4 {
			for i, name := range names {
				at := time.Now()
				tabs[i].signIn(name, "wrong password")
				least[i] = min(least[i], time.Since(at))
			}
		}
		return least
	}
	for _, n := range []string{"nobody", "no/body"} {
		if l := took("ann", n); l[1] < l[0]/2 || l[0] < l[1]/2 {
			t.Errorf("%s: %v, a real one %v", n, l[1], l[0])
		}
	}
}

func TestMoreLogins(t *testing.T) {
	s := brokertest.NewTest(t, brokertest.Passwords)
	s.AddLogin("ann", annsPassword)
	b := newTab(t, s)
	b.get("/setup").want(t, 200, "Make your login")
	key := invite(t, s)
	b.send("/setup", "/setup", "key", key, "username", "ANN", "password", annsPassword).want(t, 400, "taken")
	b.send("/reset", "/reset", "key", key).want(t, 400, "key isn&#39;t right") // for something else
	b.send("/setup", "/setup", "key", key, "username", "bob", "password", annsPassword).want(t, 303, "/account?done=setup")
	b.get("/account?done=setup").want(t, 200, "Your login is ready")
	b.send("/setup", "/setup", "key", key, "username", "cat", "password", annsPassword).want(t, 400, "already used")
	key = invite(t, s)
	sqlExec(t, s, `UPDATE login_keys SET expires=expires-86400`)
	b.send("/setup", "/setup", "key", key, "username", "cat", "password", annsPassword).want(t, 400, "expired")

	ann, bob := newDev(t, s, "windows"), newDev(t, s, "mac")
	if a, b := ann.signInAs("ann", annsPassword), bob.signInAs("bob", annsPassword); a.Account == b.Account {
		t.Fatal("two people on one account")
	}
}

func TestResetPassword(t *testing.T) {
	s := brokertest.NewTest(t, brokertest.Passwords)
	s.AddLogin("Ann", annsPassword)
	s.AddLogin("bob", annsPassword)
	if _, _, err := broker.ResetPassword(s.DBPath, "nobody"); err == nil {
		t.Fatal("a key for nobody")
	}
	old, _, _ := broker.ResetPassword(s.DBPath, "ann")
	key, name, err := broker.ResetPassword(s.DBPath, "ann")
	if err != nil || name != "Ann" {
		t.Fatal(name, err)
	}
	in := newTab(t, s)
	in.signIn("ann", annsPassword).want(t, 303, "/account") // the old one works until then

	b := newTab(t, s)
	b.send("/reset", "/reset", "key", old).want(t, 400, "key isn&#39;t right")
	b.send("/setup", "/setup", "key", key, "username", "cat", "password", annsPassword).want(t, 400, "key isn&#39;t right")
	b.send("/reset", "/reset", "key", key).want(t, 200, `value="Ann" readonly autocomplete="username"`)
	b.send("/reset", "/reset", "key", key, "password", "short").want(t, 400, "at least 10")
	b.send("/reset", "/reset", "key", key, "password", "another password").want(t, 303, "/account?done=password")
	b.get("/account").want(t, 200, "Ann")
	b.send("/reset", "/reset", "key", key, "password", "a third password").want(t, 400, "already used")
	in.get("/account").want(t, 200, "Forgot your password?") // signed out
	newTab(t, s).signIn("ann", annsPassword).want(t, 400, "isn&#39;t right")
	newTab(t, s).signIn("ann", "another password").want(t, 303, "/account")
	newTab(t, s).signIn("bob", annsPassword).want(t, 303, "/account")

	key, _, _ = broker.ResetPassword(s.DBPath, "ann")
	sqlExec(t, s, `UPDATE login_keys SET expires=expires-86400`)
	b.send("/reset", "/reset", "key", key).want(t, 400, "expired")
}

func TestChangePassword(t *testing.T) {
	s := brokertest.NewTest(t, brokertest.Passwords)
	s.AddLogin("ann", annsPassword)
	d := newDev(t, s, "windows")
	d.signInAs("ann", annsPassword)
	d.start()
	// what someone who knows the password could have under way
	waiting, late := newDev(t, s, "linux"), newDev(t, s, "linux")
	waiting.signInAs("ann", annsPassword)
	u, _ := url.Parse(s.SignInAs(late.signinURL(), "ann", annsPassword))
	thief := newTab(t, s)
	thief.signIn("ann", annsPassword)
	half := newTab(t, s)
	open := half.send("/signin", "/signin/password?"+strings.TrimPrefix(late.signinURL(), s.URL+"/signin?"), "username", "ann", "password", annsPassword)
	open.want(t, 303, "/consent?")

	b := newTab(t, s)
	b.signIn("ann", annsPassword)
	b.get("/account").want(t, 200, `autocomplete="current-password"`)
	b.send("/account", "/account/password", "current", "wrong password", "password", "another password").want(t, 400, "current password isn&#39;t right")
	b.send("/account", "/account/password", "current", annsPassword, "password", "short").want(t, 400, "at least 10")
	b.send("/account", "/account/password", "current", annsPassword, "password", "another password").want(t, 303, "/account?done=password")

	b.get("/account?done=password").want(t, 200, "Your password is changed")
	thief.get("/account").want(t, 200, "Forgot your password?")
	if r := d.call("GET", "/v1/me", nil); r.status != 200 {
		t.Fatalf("the device was signed out: %s", r.body)
	}
	waiting.call("GET", "/v1/roster", nil).want(t, 401, "unknown_device")
	late.redeem(u.Query().Get("code")).want(t, 410, "expired")
	page := half.get(open.to).page
	back := half.done(half.PostForm(s.URL+open.to, url.Values{"csrf": {between(page, `name="csrf" value="`, `"`)}}))
	u, _ = url.Parse(back.to)
	late.redeem(u.Query().Get("code")).want(t, 410, "expired")
}

// What a stolen password reaches, as docs/CONNECT.md says it.
func TestStolenPassword(t *testing.T) {
	s := brokertest.NewTest(t, brokertest.Passwords)
	s.AddLogin("ann", annsPassword)
	d := newDev(t, s, "windows")
	d.signInAs("ann", annsPassword)
	d.start()
	x := newDev(t, s, "linux")
	x.signInAs("ann", annsPassword)
	for _, p := range []string{"/v1/me", "/v1/devices", "/v1/joins", "/v1/tunnel"} {
		x.call("GET", p, nil).want(t, 403, "not_on_list")
	}
	x.call("DELETE", "/v1/account", nil).want(t, 403, "not_on_list")
	r, _, _ := account.Start(x.acct, x.Identity, x.kind)
	x.call("POST", "/v1/roster/reset", map[string]any{"entry": r.Entries[0]}).want(t, 409, "still_used")
	sqlExec(t, s, `UPDATE devices SET signed_in=signed_in-700 WHERE id=?`, x.ID())
	x.call("POST", "/v1/roster/reset", map[string]any{"entry": r.Entries[0]}).want(t, 403, "signin_again")
}

func TestGuessing(t *testing.T) {
	real := func(c *broker.Config) {
		brokertest.Passwords(c)
		d := broker.DefaultLimits()
		c.Limits.PasswordRate, c.Limits.PasswordBurst, c.Limits.NameRate, c.Limits.NameBurst = 1e-9, d.PasswordBurst, 1e-9, d.NameBurst
		c.Proxies = mustPrefixes(t, "127.0.0.1/32")
	}
	s := brokertest.NewTest(t, real)
	s.AddLogin("ann", annsPassword)
	home := newTab(t, s)
	for range 12 { // the right one costs nothing
		home.signInFrom("192.0.2.1", "ann", annsPassword).want(t, 303, "/account")
	}
	bad := newTab(t, s)
	for range 10 {
		bad.signInFrom("198.51.100.1", "ann", "wrong password").want(t, 400, "isn&#39;t right")
	}
	bad.signInFrom("198.51.100.1", "ann", annsPassword).want(t, 429, "Too many tries")
	// one address can't keep ann out, wherever she is
	newTab(t, s).signInFrom("192.0.2.2", "ann", annsPassword).want(t, 303, "/account")
	for i := range 3 {
		for range 10 {
			bad.signInFrom(fmt.Sprint("198.51.100.", 10+i), "Ann", "wrong password")
		}
	}
	// a flood from many can, but not in a browser that was hers before
	newTab(t, s).signInFrom("192.0.2.2", "ann", annsPassword).want(t, 429, "Too many tries")
	home.signInFrom("198.51.100.1", "ann", annsPassword).want(t, 303, "/account")
	for range 10 { // which isn't a way to guess without end
		home.signInFrom("192.0.2.1", "ann", "wrong password").want(t, 400, "isn&#39;t right")
	}
	home.signInFrom("192.0.2.1", "ann", annsPassword).want(t, 429, "Too many tries")
}

// Each check of a password takes processor time, so also the right one is counted.
func TestRightPasswordsOverAndOver(t *testing.T) {
	s := brokertest.NewTest(t, brokertest.Passwords, func(c *broker.Config) {
		c.Limits.HashRate, c.Limits.HashBurst = 1e-9, broker.DefaultLimits().HashBurst
		c.Proxies = mustPrefixes(t, "127.0.0.1/32")
	})
	s.AddLogin("ann", annsPassword)
	s.AddLogin("bob", annsPassword)
	home := newTab(t, s)
	home.signInFrom("192.0.2.1", "ann", annsPassword).want(t, 303, "/account")
	const flood = "198.51.100.1"
	for range 20 { // each in a browser of its own
		newTab(t, s).signInFrom(flood, "bob", annsPassword).want(t, 303, "/account")
	}
	newTab(t, s).signInFrom(flood, "bob", annsPassword).want(t, 429, "Too many tries")
	newTab(t, s).signInFrom("192.0.2.2", "ann", annsPassword).want(t, 303, "/account")
	// neither a new login nor a new password is a way around it, and the key still works after
	key := invite(t, s)
	newTab(t, s).sendFrom(flood, "/setup", "/setup", "key", key, "username", "cem", "password", annsPassword).want(t, 429, "Too many tries")
	newTab(t, s).sendFrom("192.0.2.3", "/setup", "/setup", "key", key, "username", "cem", "password", annsPassword).want(t, 303, "/account")
	key, _, err := broker.ResetPassword(s.DBPath, "bob")
	if err != nil {
		t.Fatal(err)
	}
	newTab(t, s).sendFrom(flood, "/reset", "/reset", "key", key, "password", annsPassword).want(t, 429, "Too many tries")
	// ann's own browser gets in even at that address, though not without end
	for range 20 {
		home.signInFrom(flood, "ann", annsPassword).want(t, 303, "/account")
	}
	home.signInFrom(flood, "ann", annsPassword).want(t, 429, "Too many tries")
	home.signInFrom("192.0.2.1", "ann", annsPassword).want(t, 303, "/account")
}

func TestGuessingKeys(t *testing.T) {
	s := brokertest.NewTest(t, brokertest.Passwords, func(c *broker.Config) { c.Limits.PasswordRate, c.Limits.PasswordBurst = 1e-9, 5 })
	b := newTab(t, s)
	for range 5 {
		b.send("/setup", "/setup", "key", "BBBB-BBBB-BBBB-BBBB").want(t, 400, "key isn&#39;t right")
	}
	b.send("/setup", "/setup", "key", invite(t, s), "username", "ann", "password", annsPassword).want(t, 429, "Too many tries")
	b.send("/reset", "/reset", "key", "BBBB-BBBB-BBBB-BBBB").want(t, 429, "Too many tries")
}

// From Google to a password without losing the account or its devices.
func TestLoginNextToGoogle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "connect.db")
	i := newIssuer(t)
	d := &dev{}
	t.Run("with Google", func(t *testing.T) {
		s := brokertest.NewTest(t, brokertest.Passwords, func(c *broker.Config) { c.DBPath, c.Providers = path, []broker.Provider{i.google()} })
		b := newTab(t, s)
		b.get("/").want(t, 200, "Connect your devices")
		b.get("/signin").want(t, 200, "Make the first username")
		*d = *newDev(t, s, "windows")
		res := i.signIn(s, d, b.Client, nil)
		page := b.get(res.Header.Get("Location"))
		u, _ := url.Parse(b.done(b.PostForm(s.URL+res.Header.Get("Location"), url.Values{"csrf": {between(page.page, `name="csrf" value="`, `"`)}})).to)
		var r redeemed
		d.redeem(u.Query().Get("code")).into(t, &r)
		d.acct = r.Account
		d.start()

		web := func(b *tab) {
			to, _ := url.Parse(b.get("/signin/google").to)
			i.mu.Lock()
			i.ask = to.Query()
			i.mu.Unlock()
			b.get("/signin/google/callback?code=good&state="+to.Query().Get("state")).want(t, 303, "/account")
		}
		web(b)
		b.get("/account").want(t, 200, "Add username")
		sqlExec(t, s, `UPDATE web_sessions SET created=created-700`)
		b.get("/account").want(t, 200, "Sign in again to add one")
		b.send("/account", "/account/login", "username", "ann", "password", annsPassword).want(t, 403, "Sign in again")
		web(b)
		b.send("/account", "/account/login", "username", "ann", "password", "short").want(t, 400, "at least 10")
		b.send("/account", "/account/login", "username", "ann", "password", annsPassword).want(t, 303, "/account?done=login")
		b.send("/account", "/account/login", "username", "ann2", "password", annsPassword).want(t, 409, "already has")
		b.get("/account").want(t, 200, "Signs in with Google or as ann")

		// both ways on one page, and the email stays when the other way is used
		b = newTab(t, s)
		if p := b.get("/signin").page; !strings.Contains(p, "Continue with Google") || !strings.Contains(p, `autocomplete="current-password"`) || !strings.Contains(p, `class="or"`) {
			t.Fatal(p)
		}
		b.get("/signin/password").want(t, 200, "Other ways to sign in")
		n := newDev(t, s, "mac")
		if r := n.signInAs("ann", annsPassword); r.Account != d.acct || r.Devices != 1 || r.Email != "ann@example.test" {
			t.Fatalf("%+v", r)
		}
	})
	s := brokertest.NewTest(t, brokertest.Passwords, func(c *broker.Config) { c.DBPath = path })
	d.s, d.t = s, t
	var me struct{ Email, Provider string }
	d.call("GET", "/v1/me", nil).into(t, &me)
	if me.Email != "ann" || me.Provider != "password" {
		t.Fatalf("%+v", me)
	}
	b := newTab(t, s)
	b.signIn("ann", annsPassword).want(t, 303, "/account")
	b.get("/account").want(t, 200, "Signed in with a password")
	b.send("/account", "/account/delete", "confirm", "ann@example.test").want(t, 400, "username")
	b.send("/account", "/account/delete", "confirm", "ann").want(t, 200, "Account deleted")
	b.get("/signin").want(t, 303, "/setup")
}

func TestPasswordsOff(t *testing.T) {
	path := filepath.Join(t.TempDir(), "connect.db")
	t.Run("on", func(t *testing.T) {
		brokertest.NewTest(t, brokertest.Passwords, func(c *broker.Config) { c.DBPath = path }).AddLogin("ann", annsPassword)
	})
	s := brokertest.NewTest(t, func(c *broker.Config) { c.DBPath = path })
	b := newTab(t, s)
	b.get("/setup").want(t, 404, "")
	b.get("/reset").want(t, 404, "")
	b.get("/device")
	b.send("/device", "/signin/password", "username", "ann", "password", annsPassword).want(t, 404, "")
}

func TestOldDatabaseGainsLogins(t *testing.T) {
	path := filepath.Join(t.TempDir(), "connect.db")
	d := &dev{}
	t.Run("before", func(t *testing.T) {
		s := brokertest.NewTest(t, func(c *broker.Config) { c.DBPath = path })
		d, _ = first(t, s, "ann@example.test")
		sqlExec(t, s, `DROP TABLE login_keys`)
		sqlExec(t, s, `DROP TABLE logins`)
	})
	s := brokertest.NewTest(t, brokertest.Passwords, func(c *broker.Config) { c.DBPath = path })
	s.AddLogin("ann", annsPassword)
	d.s, d.t = s, t
	if r := d.call("GET", "/v1/me", nil); r.status != 200 {
		t.Fatalf("%s", r.body)
	}
}

// Someone who made a login but took a month to install the app still has it.
func TestUnusedLoginStays(t *testing.T) {
	path := filepath.Join(t.TempDir(), "connect.db")
	conf := func(c *broker.Config) { c.DBPath = path }
	t.Run("before", func(t *testing.T) {
		s := brokertest.NewTest(t, brokertest.Passwords, conf)
		s.AddLogin("ann", annsPassword)
		sqlExec(t, s, `UPDATE accounts SET created=created-90*86400`)
	})
	s := brokertest.NewTest(t, brokertest.Passwords, conf)
	time.Sleep(200 * time.Millisecond) // the housekeeping at the start
	newTab(t, s).signIn("ann", annsPassword).want(t, 303, "/account")
}

func TestNothingPrivateInTheLog(t *testing.T) {
	var mu sync.Mutex
	log := ""
	s := brokertest.NewTest(t, brokertest.Passwords, func(c *broker.Config) {
		c.Logf = func(f string, a ...any) { mu.Lock(); log += fmt.Sprintf(f, a...) + "\n"; mu.Unlock() }
	})
	s.AddLogin("annabel", annsPassword)
	b := newTab(t, s)
	b.signIn("annabel", "wrong password")
	b.signIn("annabel", annsPassword)
	b.send("/account", "/account/password", "current", "wrong password", "password", "another password")
	sqlExec(t, s, `DROP TABLE logins`) // and when the server itself fails
	if a := b.done(b.PostForm(s.URL+"/signin/password", url.Values{"csrf": {"x"}, "username": {"annabel"}, "password": {annsPassword}})); strings.Contains(a.page, "annabel") {
		t.Fatal(a.page)
	}
	b.get("/signin")
	mu.Lock()
	defer mu.Unlock()
	if log == "" || strings.Contains(log, "annabel") || strings.Contains(log, annsPassword) {
		t.Fatalf("log: %q", log)
	}
}
