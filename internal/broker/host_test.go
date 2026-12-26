package broker_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"html"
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

// users is the program around the server. A browser says who it is with a cookie.
type users struct {
	mu    sync.Mutex
	off   map[string]bool
	looks int // if set, the person looked at is turned off after so many more looks
}

var names = map[string]string{"1.100": "ann", "2.200": "ben"}

func (u *users) Browser(r *http.Request) (*broker.Person, error) {
	c, err := r.Cookie("login")
	if err != nil {
		return nil, nil
	}
	return &broker.Person{ID: c.Value, Name: names[c.Value]}, nil
}

func (u *users) Admit(context.Context, string, account.Public, string) error {
	return errors.New("not here")
}

func (u *users) Active(id string) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	on := names[id] != "" && !u.off[id]
	if u.looks > 0 {
		if u.looks--; u.looks == 0 {
			u.off[id] = true
		}
	}
	return on
}

func (u *users) set(id string, on bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.off[id] = !on
}

func hosted(t *testing.T, opts ...func(*broker.Config)) (*brokertest.Server, *users) {
	t.Helper()
	u := &users{off: map[string]bool{}}
	return brokertest.NewTest(t, append([]func(*broker.Config){func(c *broker.Config) {
		c.Dev, c.People, c.LoginPage, c.ApproveAt = false, u, "/", "https://nas.test"
	}}, opts...)...), u
}

func ann() broker.Person { return broker.Person{ID: "1.100", Name: "ann"} }
func ben() broker.Person { return broker.Person{ID: "2.200", Name: "ben"} }

// nasOf makes the NAS the first device on a person's account.
func nasOf(t *testing.T, s *brokertest.Server, p broker.Person) *dev {
	t.Helper()
	d := newDev(t, s, "nas")
	var err error
	if d.acct, err = s.HostDevice(p, d.Public, d.kind); err != nil {
		t.Fatal(err)
	}
	d.start()
	return d
}

// as is a browser that p is signed in to.
func as(t *testing.T, s *brokertest.Server, p broker.Person) *tab {
	b := newTab(t, s)
	b.login(p)
	return b
}

func (b *tab) login(p broker.Person) {
	u, _ := url.Parse(b.s.URL)
	b.Jar.SetCookies(u, []*http.Cookie{{Name: "login", Value: p.ID}})
}

func path(d *dev) string { return strings.TrimPrefix(d.signinURL(), d.s.URL) }

// agree says yes on the consent page the browser was sent to.
func (b *tab) agree(to string) answer {
	b.t.Helper()
	if !strings.HasPrefix(to, "/consent?id=") {
		b.t.Fatalf("sent to %q, not the consent page", to)
	}
	return b.send(to, to)
}

func (b *tab) codeFor(d *dev) string {
	b.t.Helper()
	u, err := url.Parse(b.agree(b.get(path(d)).to).to)
	if err != nil || u.Query().Get("code") == "" {
		b.t.Fatalf("no code in %v", u)
	}
	return u.Query().Get("code")
}

type hostRedeemed struct {
	redeemed
	ApproveAt string `json:"approve_at"`
}

func (d *dev) signInHosted(p broker.Person) hostRedeemed {
	d.t.Helper()
	var r hostRedeemed
	d.redeem(as(d.t.(*testing.T), d.s, p).codeFor(d)).into(d.t, &r)
	d.acct = r.Account
	return r
}

// letIn signs another device in and lets the NAS put it on the list.
func (d *dev) letIn(kind string, manager bool, p broker.Person) *dev {
	d.t.Helper()
	n := newDev(d.t, d.s, kind)
	n.signInHosted(p)
	r, e, err := d.r.Add(d.Identity, n.Public, kind, manager)
	if err != nil {
		d.t.Fatal(err)
	}
	d.post(e).into(d.t, &struct{ Seq int }{})
	d.r, n.r = r, r
	return n
}

func TestHostConfig(t *testing.T) {
	ok := broker.Config{URL: "https://nas.test", People: &users{}}
	if err := ok.Validate(); err != nil {
		t.Error(err)
	}
	for name, change := range map[string]func(*broker.Config){
		"passwords": func(c *broker.Config) { c.Passwords = true },
		"providers": func(c *broker.Config) { c.Providers = []broker.Provider{broker.Google("id", "secret")} },
		"dev":       func(c *broker.Config) { c.URL, c.Dev = "http://127.0.0.1:1", true },
		"stripe":    func(c *broker.Config) { c.Stripe = &broker.Stripe{} },
	} {
		c := ok
		change(&c)
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "another program's users") {
			t.Errorf("%s together with People: %v", name, err)
		}
	}
	// a server for the public can't be told to pass its users' files on in the clear
	open := broker.Config{URL: "https://nas.test", Providers: []broker.Provider{broker.Google("id", "secret")}, CarriesLinks: true}
	if err := open.Validate(); err == nil || !strings.Contains(err.Error(), "it sees the files") {
		t.Error("links to devices on a public server:", err)
	}
	ok.CarriesLinks = true
	if err := ok.Validate(); err != nil {
		t.Error(err)
	}
	plain := brokertest.NewTest(t)
	if _, err := plain.HostDevice(ann(), account.NewIdentity().Public, "nas"); err == nil {
		t.Error("a server without People took a host's device")
	}
}

func TestHostSignIn(t *testing.T) {
	s, _ := hosted(t)
	nas := nasOf(t, s, ann())
	pc := newDev(t, s, "windows")

	var conf struct{ Providers []string }
	callAs(t, s, pc.Identity, "GET", "/v1/config", nil).into(t, &conf)
	if len(conf.Providers) != 1 || conf.Providers[0] != "password" {
		t.Errorf("providers %v", conf.Providers)
	}

	// nobody is signed in: to the login page, with the way back
	b := newTab(t, s)
	at := path(pc)
	b.get(at).want(t, 303, "/?next="+url.QueryEscape(at))
	// apps may open a provider's page directly
	for _, p := range []string{"google", "apple", "password"} {
		to := b.get(strings.Replace(at, "/signin?", "/signin/"+p+"?", 1))
		to.want(t, 303, at)
		b.get(to.to).want(t, 303, "/?next=")
	}
	// a broken link says so before anyone types a password
	b.get("/signin?device=x&redirect=http://evil.test").want(t, 400, "Start again from the app")

	// back from there, signed in
	b.login(ann())
	consent := b.get(at)
	page := b.get(consent.to)
	page.want(t, 200, ">ann<")
	page.want(t, 200, "This server is a NAS. Whoever runs it can reach the folders you share on this device.")
	if strings.Contains(page.page, `href="/privacy"`) || strings.Contains(page.page, "/account") {
		t.Error("the page links to pages that aren't there")
	}
	// the question belongs to this browser
	other := as(t, s, ann())
	other.get(at)
	other.get(consent.to).want(t, 410, "expired")

	// someone else: to the login page although ann is signed in, and back as ben
	again := html.UnescapeString(between(page.page, `<p class="act"><a href="`, `"`))
	to := b.get(again)
	next, err := url.Parse(to.to)
	if err != nil || to.status != 303 || next.Path != "/" {
		t.Fatalf("again went to %d %s", to.status, to.to)
	}
	back, _ := url.Parse(next.Query().Get("next"))
	q := back.Query()
	if back.Path != "/signin" || q.Get("again") != "1" {
		t.Fatalf("next is %s", back)
	}
	q.Del("again")
	if want, _ := url.Parse(at); q.Encode() != want.Query().Encode() {
		t.Errorf("the way back lost something: %s", q.Encode())
	}
	b.login(ben())
	b.get(b.get("/signin?"+q.Encode()).to).want(t, 200, ">ben<")

	// the whole way
	r := pc.signInHosted(ann())
	if r.Account != nas.acct || r.Email != "ann" || r.Provider != "password" || r.Devices != 1 || r.ApproveAt != "https://nas.test" {
		t.Errorf("redeemed %+v", r)
	}
	// a server that isn't inside another program doesn't mention it
	alone := newDev(t, brokertest.NewTest(t), "windows")
	if rep := alone.redeem(alone.code("ann@example.test")); rep.status != 200 || strings.Contains(string(rep.body), "approve_at") {
		t.Errorf("%d %s", rep.status, rep.body)
	}
}

// The website is the program's own. Nothing here may make a session or a login.
func TestHostHasNoWebsite(t *testing.T) {
	s, _ := hosted(t)
	nasOf(t, s, ann())
	b := as(t, s, ann())
	for _, p := range []string{"/signin", "/account", "/signin?again=1"} {
		if a := b.get(p); a.status != 303 || a.to != "/" {
			t.Errorf("%s: %d %s", p, a.status, a.to)
		}
	}
	for _, p := range []string{"/setup", "/reset", "/signin/dev"} {
		if a := b.get(p); a.status != 404 {
			t.Errorf("%s: %d", p, a.status)
		}
	}
	if a := b.done(b.PostForm(s.URL+"/signin/password", url.Values{"username": {"ann"}, "password": {"x"}})); a.status != 404 {
		t.Errorf("password form: %d", a.status)
	}
	u, _ := url.Parse(s.URL)
	for _, c := range b.Jar.Cookies(u) {
		if strings.HasSuffix(c.Name, "session") {
			t.Error("a session was made")
		}
	}
}

func TestHostTypedCode(t *testing.T) {
	s, _ := hosted(t)
	nas := nasOf(t, s, ann())
	d := newDev(t, s, "linux")
	var got struct {
		UserCode string `json:"user_code"`
	}
	d.call("POST", "/v1/signin/device", map[string]any{"device": d.Public, "kind": d.kind}).into(t, &got)
	b := newTab(t, s)
	to := b.send("/device", "/device", "user_code", got.UserCode)
	to.want(t, 303, "/signin?user_code=")
	b.get(to.to).want(t, 303, "/?next="+url.QueryEscape(to.to))
	b.login(ann())
	consent := b.get(to.to).to
	b.get(consent).want(t, 200, "again=1&amp;user_code=")
	b.agree(consent).want(t, 200, "Signed in")
	var r hostRedeemed
	d.call("POST", "/v1/signin/device/poll", map[string]string{"user_code": got.UserCode}).into(t, &r)
	if r.Account != nas.acct || r.ApproveAt == "" {
		t.Errorf("%+v", r)
	}
}

func TestHostDevice(t *testing.T) {
	db := filepath.Join(t.TempDir(), "connect.db")
	s, u := hosted(t, func(c *broker.Config) { c.DBPath = db })
	id := account.NewIdentity()
	acct, err := s.HostDevice(ann(), id.Public, "nas")
	if err != nil {
		t.Fatal(err)
	}

	// until the NAS has started the list nobody else can, or it would be left out
	early := newDev(t, s, "windows")
	if r := early.signInHosted(ann()); r.Account != acct || r.Devices != 0 || r.ApproveAt != "" {
		t.Errorf("before the list: %+v", r)
	}
	r, _, _ := account.Start(acct, early.Identity, early.kind)
	early.post(r.Entries[0]).want(t, 503, "not_ready")

	nas := &dev{Identity: id, t: t, s: s, kind: "nas", acct: acct}
	nas.start()
	if again, err := s.HostDevice(ann(), id.Public, "nas"); err != nil || again != acct {
		t.Errorf("the second time: %q %v", again, err)
	}
	if other, err := s.HostDevice(ben(), account.NewIdentity().Public, "nas"); err != nil || other == acct {
		t.Errorf("ben got %q %v", other, err)
	}
	if _, err := s.HostDevice(ben(), id.Public, "nas"); err == nil {
		t.Error("ann's NAS key was taken over to ben's account")
	}
	if _, err := s.HostDevice(ann(), account.Public{}, "nas"); err == nil {
		t.Error("a device without keys was taken")
	}
	if _, err := s.HostDevice(ann(), account.NewIdentity().Public, "toaster"); err == nil {
		t.Error("an unknown kind was taken")
	}
	u.set("2.200", false)
	if _, err := s.HostDevice(ben(), account.NewIdentity().Public, "nas"); err == nil {
		t.Error("someone turned off got a device")
	}

	// it stays on the list, also when another server process has the database
	pc := nas.letIn("windows", true, ann())
	s2, _ := hosted(t, func(c *broker.Config) { c.DBPath = db })
	for _, at := range []*brokertest.Server{s, s2} {
		pc.s = at
		_, e, err := pc.r.Remove(pc.Identity, nas.ID())
		if err != nil {
			t.Fatal(err)
		}
		pc.post(e).want(t, 403, "own_device")
	}
	pc.s = s
	phone := nas.letIn("android", true, ann())
	pc.r = nas.r
	_, e, _ := pc.r.Remove(pc.Identity, phone.ID(), nas.ID())
	pc.post(e).want(t, 403, "own_device")
	pc.remove(phone.ID()) // any other can go
	phone.call("GET", "/v1/me", nil).want(t, 403, "removed")
}

// A sign-in alone never replaces the list, however long the NAS was off.
func TestHostListStays(t *testing.T) {
	s, _ := hosted(t, func(c *broker.Config) { c.Quiet = -1 }) // which lets it happen anywhere else
	nas := nasOf(t, s, ann())
	pc := newDev(t, s, "windows")
	pc.signInHosted(ann())
	sqlExec(t, s, `UPDATE devices SET last_seen=0`)
	r, _, _ := account.Start(pc.acct, pc.Identity, pc.kind)
	pc.call("POST", "/v1/roster/reset", map[string]any{"entry": r.Entries[0]}).want(t, 409, "still_used")
	pc.call("DELETE", "/v1/account", nil).want(t, 403, "admin_only")
	nas.call("DELETE", "/v1/account", nil).want(t, 403, "admin_only")
	nas.call("GET", "/v1/me", nil).into(t, &struct{}{})
}

func TestHostTurnedOff(t *testing.T) {
	s, u := hosted(t)
	nas, bens := nasOf(t, s, ann()), nasOf(t, s, ben())
	pc := nas.letIn("windows", true, ann())
	r, e, inv, err := nas.r.NewInvite(nas.Identity, true, 10*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	nas.post(e).into(t, &struct{ Seq int }{})
	nas.r, pc.r = r, r

	sess, _ := pc.dialTunnel()
	started := make(chan struct{}, 1)
	serve(sess, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		_ = http.NewResponseController(w).Flush()
		started <- struct{}{}
		<-r.Context().Done()
	}), nil)
	ev, _ := pc.events()
	benSess, _ := bens.dialTunnel()
	benEv, _ := bens.events()
	req, _ := http.NewRequest("GET", s.URL+"/r/"+pc.ID()+"/api/d/hello", nil)
	nas.SignRequest(req, nil, true)
	relayed, err := http.DefaultClient.Do(req)
	if err != nil || relayed.StatusCode != 200 {
		t.Fatal(err, relayed)
	}
	defer relayed.Body.Close()
	<-started
	b := as(t, s, ann())
	late := newDev(t, s, "mac")
	consent := b.get(path(late)).to // under way when it happens
	code := b.codeFor(late)

	u.set("1.100", false)
	s.Suspend("1.100")
	ended := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, relayed.Body)
		for range ev {
		}
		<-sess.CloseChan()
		close(ended)
	}()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("something of a person who was turned off is still open")
	}
	for _, c := range [][2]string{{"GET", "/v1/me"}, {"GET", "/v1/roster"}, {"GET", "/v1/events"}, {"GET", "/v1/tunnel"}, {"POST", "/v1/joins"}} {
		pc.call(c[0], c[1], nil).want(t, 403, "turned_off")
	}
	req, _ = http.NewRequest("GET", s.URL+"/r/"+nas.ID()+"/api/d/hello", nil)
	pc.SignRequest(req, nil, true)
	do(t, req).want(t, 403, "turned_off")
	_, e, _ = pc.r.Remove(pc.Identity, pc.ID())
	pc.post(e).want(t, 403, "turned_off")
	callAs(t, s, inv, "GET", "/v1/invite?account="+nas.acct, nil).want(t, 403, "turned_off")
	joiner := newDev(t, s, "linux")
	joiner.acct = nas.acct
	_, e, err = r.Add(inv, joiner.Public, joiner.kind, false)
	if err != nil {
		t.Fatal(err)
	}
	joiner.post(e).want(t, 403, "turned_off")
	late.redeem(code).want(t, 410, "expired")
	b.agree(consent) // the click still works, but what it gives doesn't

	// nobody else notices, and turning it on again brings everything back
	bens.call("GET", "/v1/me", nil).into(t, &struct{}{})
	select {
	case <-benSess.CloseChan():
		t.Error("ben's tunnel was closed too")
	case _, ok := <-benEv:
		if !ok {
			t.Error("ben's events ended too")
		}
	default:
	}
	u.set("1.100", true)
	pc.call("GET", "/v1/me", nil).into(t, &struct{}{})
	joiner.post(e).into(t, &struct{ Seq int }{})
	s.Suspend("9.900") // nobody: nothing to do
}

// Turned off between the check and the stream, when Suspend found nothing to end yet.
func TestHostTurnedOffMeanwhile(t *testing.T) {
	s, u := hosted(t)
	nas := nasOf(t, s, ann())
	pc := nas.letIn("windows", true, ann())
	sess, _ := pc.dialTunnel()
	serve(sess, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("the request went through") }), nil)
	meanwhile := func() {
		u.mu.Lock()
		defer u.mu.Unlock()
		u.off["1.100"], u.looks = false, 1
	}
	// The server looks at the person once more after it opened the tunnel. It closes streams a
	// device opens, and only after that look.
	st, err := sess.Open()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadAll(st); err != nil {
		t.Fatal(err)
	}
	meanwhile()
	nas.call("GET", "/v1/events", nil).want(t, 403, "turned_off")
	meanwhile()
	req, _ := http.NewRequest("GET", s.URL+"/r/"+pc.ID()+"/api/d/hello", nil)
	nas.SignRequest(req, nil, true)
	do(t, req).want(t, 403, "turned_off")
	meanwhile()
	late, _ := nas.dialTunnel()
	select {
	case <-late.CloseChan():
	case <-time.After(5 * time.Second):
		t.Error("the tunnel stayed open")
	}
}

func TestHostDeletePerson(t *testing.T) {
	s, u := hosted(t)
	nas, bens := nasOf(t, s, ann()), nasOf(t, s, ben())
	pc := nas.letIn("windows", true, ann())
	sess, _ := pc.dialTunnel()
	u.set("1.100", false)
	for range 2 { // the second time there is nothing left, which is fine
		if err := s.DeletePerson("1.100"); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case <-sess.CloseChan():
	case <-time.After(5 * time.Second):
		t.Fatal("the tunnel is still open")
	}
	pc.call("GET", "/v1/me", nil).want(t, 401, "unknown_device")
	bens.call("GET", "/v1/me", nil).into(t, &struct{}{})
	// were the same id ever turned on again, it would find an empty account
	u.set("1.100", true)
	if fresh := nasOf(t, s, ann()); fresh.acct == nas.acct {
		t.Error("the old account came back")
	}
}

// What one person's devices and browser do never touches another's account.
func TestHostUsersApart(t *testing.T) {
	s, _ := hosted(t)
	nas, bens := nasOf(t, s, ann()), nasOf(t, s, ben())
	pc := newDev(t, s, "windows")
	if r := pc.signInHosted(ben()); r.Account != bens.acct || r.Email != "ben" {
		t.Errorf("%+v", r)
	}
	pc.acct = nas.acct
	_, e, _ := nas.r.Add(nas.Identity, pc.Public, pc.kind, true)
	nas.post(e).want(t, 409, "not_signed_in")
	callAs(t, s, bens.Identity, "POST", "/v1/roster", map[string]any{"account": nas.acct, "entry": e}).want(t, 403, "other_account")
	b, _ := json.Marshal(map[string]string{})
	req, _ := http.NewRequest("GET", s.URL+"/r/"+nas.ID()+"/api/d/hello", bytes.NewReader(b))
	bens.SignRequest(req, nil, true)
	do(t, req).want(t, 404, "no_device")
}

// After a password reset, what was begun with the old one leads nowhere.
func TestHostForgetSignins(t *testing.T) {
	s, _ := hosted(t)
	nas := nasOf(t, s, ann())
	bens := nasOf(t, s, ben())
	pc := nas.letIn("windows", true, ann())
	waiting, half, bensPC := newDev(t, s, "mac"), newDev(t, s, "linux"), newDev(t, s, "linux")
	waiting.signInHosted(ann())
	waiting.call("POST", "/v1/joins", map[string]any{"commit": make([]byte, 32)}).into(t, &struct{ ID string }{})
	bensPC.signInHosted(ben())
	b := as(t, s, ann())
	consent := b.get(path(half)).to
	code := b.codeFor(half)

	if err := s.ForgetSignins("1.100"); err != nil {
		t.Fatal(err)
	}
	waiting.call("GET", "/v1/roster", nil).want(t, 401, "unknown_device")
	var js []struct{ ID string }
	if nas.call("GET", "/v1/joins", nil).into(t, &js); len(js) != 0 {
		t.Error("it still asks to join")
	}
	half.redeem(code).want(t, 400, "bad_code")
	if a := b.get(consent); a.status != 410 {
		t.Error("the page is still good:", a.status)
	}
	pc.call("GET", "/v1/me", nil).into(t, &struct{}{})
	bensPC.call("GET", "/v1/roster", nil).into(t, &struct{}{})
	bens.call("GET", "/v1/me", nil).into(t, &struct{}{})
	waiting.signInHosted(ann()) // signing in again works
	if err := s.ForgetSignins("9.900"); err != nil {
		t.Error(err)
	}
}

// Until a reset is carried out, only the program's own device can do anything.
func TestHostHold(t *testing.T) {
	s, _ := hosted(t)
	nas, bens := nasOf(t, s, ann()), nasOf(t, s, ben())
	pc := nas.letIn("windows", true, ann())
	r, e, inv, err := nas.r.NewInvite(nas.Identity, true, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	nas.post(e).into(t, &struct{ Seq int }{})
	nas.r = r
	events, stop := pc.events()
	sess, _ := pc.dialTunnel()

	s.Hold("1.100", true)
	late := time.AfterFunc(5*time.Second, func() { t.Error("its event stream is still open"); stop() })
	for range events { // until it ends
	}
	late.Stop()
	select {
	case <-sess.CloseChan():
	case <-time.After(5 * time.Second):
		t.Fatal("its tunnel is still open")
	}
	pc.call("GET", "/v1/roster", nil).want(t, 403, "signed_out")
	pc.call("GET", "/v1/events", nil).want(t, 403, "signed_out")
	_, e, _, _ = r.NewInvite(pc.Identity, true, time.Hour)
	pc.post(e).want(t, 403, "signed_out")
	callAs(t, s, inv, "GET", "/v1/invite?account="+nas.acct, nil).want(t, 403, "signed_out")
	third := newDev(t, s, "mac")
	third.acct = nas.acct
	_, e, _ = r.Add(inv, third.Public, third.kind, true)
	third.post(e).want(t, 403, "signed_out")
	bens.call("GET", "/v1/me", nil).into(t, &struct{}{})
	nas.remove(pc.ID())

	s.Hold("1.100", false)
	pc.call("GET", "/v1/me", nil).want(t, 403, "removed")
	nas.letIn("linux", true, ann()).call("GET", "/v1/me", nil).into(t, &struct{}{})
}

// A device that keeps changing the list can't keep the NAS from removing it.
func TestHostRoomForItsOwn(t *testing.T) {
	invite := func(d *dev, r *account.Roster) reply {
		n, e, _, err := r.NewInvite(d.Identity, true, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		rep := d.post(e)
		if rep.status == 200 {
			*r = *n
		}
		return rep
	}
	t.Run("often", func(t *testing.T) {
		s, _ := hosted(t, func(c *broker.Config) { c.Limits.RosterPerMinute = 3 })
		nas := nasOf(t, s, ann())
		pc := nas.letIn("windows", true, ann())
		for range 3 {
			invite(pc, nas.r).into(t, &struct{ Seq int }{})
		}
		invite(pc, nas.r).want(t, 429, "slow_down")
		nas.remove(pc.ID())
	})
	t.Run("long", func(t *testing.T) {
		s, _ := hosted(t, func(c *broker.Config) { c.Limits.RosterBytes = 60 << 10 })
		nas := nasOf(t, s, ann())
		pc := nas.letIn("windows", true, ann())
		for range 60 {
			if rep := invite(pc, nas.r); rep.status != 200 {
				rep.want(t, 413, "roster_full")
				nas.remove(pc.ID())
				return
			}
		}
		t.Fatal("no limit")
	})
}

// The program's own device copies folders of thousands of files: only others are slowed.
func TestHostRelaysFreely(t *testing.T) {
	s, _ := hosted(t, func(c *broker.Config) { c.Limits.RelayRate, c.Limits.RelayBurst = 0.001, 3 })
	nas := nasOf(t, s, ann())
	pc := nas.letIn("windows", true, ann())
	ask := func(from, to *dev) reply {
		req, _ := http.NewRequest("GET", s.URL+"/r/"+to.ID()+"/api/d/hello", nil)
		from.SignRequest(req, nil, true)
		return do(t, req)
	}
	for range 10 {
		ask(nas, pc).want(t, 503, "offline")
	}
	for range 3 {
		ask(pc, nas).want(t, 503, "offline")
	}
	ask(pc, nas).want(t, 429, "slow_down")
}

// An older database was put back, and the program's own device has the rest of the list.
func TestHostCatchUp(t *testing.T) {
	s, _ := hosted(t)
	nas, bens := nasOf(t, s, ann()), nasOf(t, s, ben())
	gone := nas.letIn("windows", true, ann())
	late := newDev(t, s, "mac")
	late.acct = nas.acct
	step := func(r *account.Roster, _ account.Entry, err error) *account.Roster {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	r := step(nas.r.Add(nas.Identity, late.Public, "mac", true))
	r = step(r.Remove(nas.Identity, gone.ID()))

	for what, bad := range map[string]*account.Roster{
		"a list without the NAS":  step(r.Remove(late.Identity, nas.ID())),
		"another person's device": step(r.Add(nas.Identity, bens.Public, "nas", false)),
	} {
		if s.CatchUp(nas.acct, bad.Entries) == nil {
			t.Error("taken:", what)
		}
	}
	other := step(nas.r.Remove(nas.Identity, gone.ID()))
	if err := s.CatchUp(nas.acct, r.Entries); err != nil {
		t.Fatal(err)
	}
	if s.CatchUp(nas.acct, step(step(other.Add(nas.Identity, newDev(t, s, "mac").Public, "mac", true)).Add(nas.Identity, newDev(t, s, "mac").Public, "mac", true)).Entries) == nil {
		t.Error("taken: a list that contradicts this one")
	}
	if err := s.CatchUp(nas.acct, nas.r.Entries); err != nil { // nothing new in it
		t.Error(err)
	}
	gone.call("GET", "/v1/me", nil).want(t, 403, "removed")
	late.call("GET", "/v1/me", nil).into(t, &struct{}{})
	bens.call("GET", "/v1/me", nil).into(t, &struct{}{})
	late.r = r
	late.remove(late.ID())
}
