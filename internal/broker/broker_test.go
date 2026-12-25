package broker_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"burrow/internal/account"
	"burrow/internal/broker"
	"burrow/internal/broker/brokertest"
)

func TestSignInAndDeviceList(t *testing.T) {
	s := brokertest.NewTest(t)
	pc := newDev(t, s, "windows")
	got := pc.signIn("ann@example.test")
	if got.Devices != 0 || got.Email != "ann@example.test" || got.Provider != "dev" || got.Account == "" {
		t.Fatalf("%+v", got)
	}
	// signed in, but on no list: it may look and ask, nothing more
	var ro struct{ Entries []account.Entry }
	pc.call("GET", "/v1/roster?after=0", nil).into(t, &ro)
	if len(ro.Entries) != 0 {
		t.Fatal("a new account has a list")
	}
	for _, p := range []string{"/v1/me", "/v1/devices", "/v1/joins", "/v1/events"} {
		pc.call("GET", p, nil).want(t, 403, "not_on_list")
	}

	r, _, _ := account.Start(pc.acct, pc.Identity, "windows")
	pc.r = r
	if rep := pc.post(r.Entries[0]); rep.status != 200 {
		t.Fatalf("%s", rep.body)
	}
	var me struct {
		Account, Email, Host string
		Plan                 struct{ State string }
		Relay                struct{ Used, Limit int64 }
	}
	pc.call("GET", "/v1/me", nil).into(t, &me)
	if me.Plan.State != "self_hosted" || !strings.HasSuffix(me.Host, "."+brokertest.LinksDomain) || me.Account != pc.acct {
		t.Fatalf("%+v", me)
	}

	nas := pc.add("nas", false, "ann@example.test")
	nas.call("GET", "/v1/joins", nil).want(t, 403, "not_manager")
	key, _ := nas.r.Key(nas.Identity, 0)
	sealed := account.SealWith(key, []byte(`{"name":"Attic"}`), "presence")
	if rep := nas.call("PUT", "/v1/presence", map[string]any{"epoch": 1, "sealed": sealed}); rep.status != 200 {
		t.Fatalf("%s", rep.body)
	}
	var list []struct {
		ID, Kind string
		Online   bool
		LastSeen int64 `json:"last_seen"`
		Epoch    int
		Sealed   []byte
	}
	pc.call("GET", "/v1/devices", nil).into(t, &list)
	if len(list) != 2 {
		t.Fatalf("%+v", list)
	}
	for _, d := range list {
		if d.ID == nas.ID() && (d.Kind != "nas" || !bytes.Equal(d.Sealed, sealed) || d.LastSeen == 0 || d.Online) {
			t.Fatalf("%+v", d)
		}
	}

	// the same person on another computer; and somebody else
	if again := newDev(t, s, "mac").signIn("ann@example.test"); again.Account != pc.acct || again.Devices != 2 {
		t.Fatalf("%+v", again)
	}
	if bob := newDev(t, s, "mac").signIn("bob@example.test"); bob.Account == pc.acct {
		t.Fatal("two people share an account")
	}

	// removed: it can still learn why, and nothing else
	pc.remove(nas.ID())
	nas.call("GET", "/v1/me", nil).want(t, 403, "removed")
	nas.call("POST", "/v1/joins", map[string]any{"commit": make([]byte, 32)}).want(t, 403, "removed")
	nas.call("GET", "/v1/roster?after=2", nil).into(t, &ro)
	if len(ro.Entries) != 1 {
		t.Fatal("the removed device can't see that it was removed")
	}
	nas.redeem(nas.code("ann@example.test")).want(t, 409, "new_identity")
	pc.call("PUT", "/v1/presence", map[string]any{"epoch": 1, "sealed": sealed}).want(t, 409, "behind")
}

func TestCodesAreForOneDevice(t *testing.T) {
	s := brokertest.NewTest(t)
	a, thief := newDev(t, s, "windows"), newDev(t, s, "windows")
	code := a.code("ann@example.test")
	thief.redeem(code).want(t, 400, "bad_code")
	a.redeem(code).want(t, 400, "bad_code") // the thief's try spent it

	code = a.code("ann@example.test")
	a.call("POST", "/v1/signin/redeem", map[string]any{"code": code, "verifier": "wrong", "device": a.Public, "kind": "windows"}).want(t, 400, "bad_code")
	code = a.code("ann@example.test")
	a.call("POST", "/v1/signin/redeem", map[string]any{"code": code, "verifier": verifier, "device": a.Public, "kind": "nas"}).want(t, 400, "bad_kind")
	code = a.code("ann@example.test")
	if rep := a.redeem(code); rep.status != 200 {
		t.Fatalf("%s", rep.body)
	}
	a.redeem(code).want(t, 400, "bad_code")
	// keys that aren't the signer's
	code = a.code("ann@example.test")
	a.call("POST", "/v1/signin/redeem", map[string]any{"code": code, "verifier": verifier, "device": thief.Public, "kind": "windows"}).want(t, 401, "bad_signature")
}

func TestSigninLinks(t *testing.T) {
	s := brokertest.NewTest(t)
	d := newDev(t, s, "windows")
	b := brokertest.Browser()
	open := func(change func(url.Values)) int {
		u, _ := url.Parse(d.signinURL())
		q := u.Query()
		change(q)
		res, err := b.Get(s.URL + "/signin?" + q.Encode())
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	if c := open(func(url.Values) {}); c != 303 {
		t.Fatal(c)
	}
	for _, app := range []string{"netspline://signin", "burrow://signin"} { // the phone app, in both editions
		if c := open(func(q url.Values) { q.Set("redirect", app) }); c != 303 {
			t.Fatal(app, c)
		}
	}
	for _, bad := range []string{
		"https://evil.test/", "http://127.0.0.1.evil.test:80/", "http://127.0.0.1@evil.test:80/", "http://127.0.0.1:80@evil.test/",
		"http://127.0.0.1/", "http://127.0.0.1:0/", "http://127.0.0.1:99999/", "http://localhost:5000/", "http://127.0.0.1:5000", "http://127.0.0.1:5000/?x=1",
		"http://127.0.0.1:5000/#x", "http://127.0.0.1:5000\\@evil.test/", "burrow://signin/x", "burrow://other", "netspline://signin/x", "netspline://other", "javascript:alert(1)", "//evil.test/", "",
		"http://127.1:5000/", "http://127.0.0.1:05000/",
	} {
		if c := open(func(q url.Values) { q.Set("redirect", bad) }); c != 400 {
			t.Errorf("redirect %q: %d", bad, c)
		}
	}
	for _, k := range []string{"device", "challenge", "state"} {
		if c := open(func(q url.Values) { q.Del(k) }); c != 400 {
			t.Errorf("without %s: %d", k, c)
		}
	}
	if c := open(func(q url.Values) { q.Set("kind", "<b>") }); c != 400 {
		t.Error("any kind goes")
	}
}

// Both editions of the phone app get a code back at their own address, and it works.
func TestSigninEndsInTheApp(t *testing.T) {
	s := brokertest.NewTest(t)
	for _, app := range []string{"netspline://signin", "burrow://signin"} {
		d := newDev(t, s, "android")
		link := strings.Replace(d.signinURL(), url.QueryEscape("http://127.0.0.1:5123/done"), url.QueryEscape(app), 1)
		to, err := url.Parse(s.SignIn(link, "ann@example.test"))
		if err != nil || !strings.HasPrefix(to.String(), app+"?") || to.Query().Get("state") != "state-1234" {
			t.Fatalf("%s: sent to %s, %v", app, to, err)
		}
		if rep := d.redeem(to.Query().Get("code")); rep.status != 200 {
			t.Errorf("%s: %d %s", app, rep.status, rep.body)
		}
	}
}

func TestConsentNeedsTheClick(t *testing.T) {
	s := brokertest.NewTest(t)
	d := newDev(t, s, "nas")
	b := brokertest.Browser()
	res, err := b.Get(strings.Replace(d.signinURL(), "/signin?", "/signin/dev?as=ann@example.test&", 1))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	consent := s.URL + res.Header.Get("Location")

	get := func(c *http.Client, u string) (int, string) {
		res, err := c.Get(u)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	if c, _ := get(brokertest.Browser(), consent); c != 410 {
		t.Fatal("another browser can finish this sign-in", c)
	}
	if c, page := get(b, consent); c != 200 || !strings.Contains(page, "NAS") || !strings.Contains(page, "ann@example.test") {
		t.Fatal("the page doesn't say what it is about", page)
	}
	for _, csrf := range []string{"", "x"} {
		res, err = b.PostForm(consent, url.Values{"csrf": {csrf}})
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 403 {
			t.Fatal("a form without the token worked", res.StatusCode)
		}
	}
	// Cancel tells the app, and the sign-in is over
	res, err = b.Get(strings.Replace(consent, "/consent?", "/consent/cancel?", 1))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if to := res.Header.Get("Location"); !strings.Contains(to, "error=access_denied") || strings.Contains(to, "code=") {
		t.Fatal(to)
	}
	if c, _ := get(b, consent); c != 410 {
		t.Fatal("a canceled sign-in went on", c)
	}
}

func TestDeviceSignin(t *testing.T) {
	s := brokertest.NewTest(t)
	nas := newDev(t, s, "nas")
	var c struct {
		UserCode  string `json:"user_code"`
		VerifyURL string `json:"verify_url"`
		Poll      int    `json:"poll_seconds"`
		Expires   int64
	}
	nas.call("POST", "/v1/signin/device", map[string]any{"device": nas.Public, "kind": "nas"}).into(t, &c)
	if len(c.UserCode) != 9 || c.VerifyURL != s.URL+"/device" || c.Poll < 1 || c.Expires <= time.Now().Unix() {
		t.Fatalf("%+v", c)
	}
	poll := func(d *dev) reply {
		return d.call("POST", "/v1/signin/device/poll", map[string]string{"user_code": c.UserCode})
	}
	if r := poll(nas); r.status != 202 {
		t.Fatal(r.status, string(r.body))
	}
	other := newDev(t, s, "nas")
	if r := poll(other); r.status == 202 || r.status == 200 {
		t.Fatal("another device polls this code")
	}
	other.call("POST", "/v1/signin/device", map[string]any{"device": other.Public, "kind": "nas"}).into(t, &struct{}{})
	poll(other).want(t, 410, "expired")

	s.ApproveCode(" "+strings.ToLower(strings.Replace(c.UserCode, "-", " ", 1)), "ann@example.test")
	var r redeemed
	poll(nas).into(t, &r)
	if r.Email != "ann@example.test" || r.Account == "" {
		t.Fatalf("%+v", r)
	}
	if poll(nas).status == 200 {
		t.Fatal("a code worked twice")
	}
}

func TestRequestSignatures(t *testing.T) {
	s := brokertest.NewTest(t, func(c *broker.Config) { c.Limits.DeviceBurst, c.Limits.DeviceRate = 30, 0.001 })
	d, _ := first(t, s, "ann@example.test")
	sign := func() *http.Request {
		req, _ := http.NewRequest("GET", s.URL+"/v1/devices", nil)
		d.SignRequest(req, nil, false)
		return req
	}
	if r := do(t, sign()); r.status != 200 {
		t.Fatalf("%s", r.body)
	}
	req := sign()
	if r := do(t, req); r.status != 200 {
		t.Fatalf("%s", r.body)
	}
	replay, _ := http.NewRequest("GET", s.URL+"/v1/devices", nil)
	replay.Header = req.Header.Clone()
	do(t, replay).want(t, 401, "replayed")

	req = sign()
	req.URL.Path = "/v1/me"
	do(t, req).want(t, 401, "bad_signature")
	req = sign()
	req.Method = "DELETE"
	req.URL.Path = "/v1/account"
	do(t, req).want(t, 401, "bad_signature")
	req, _ = http.NewRequest("GET", s.URL+"/v1/devices", nil)
	do(t, req).want(t, 401, "bad_signature")
	// meant for another server
	req, _ = http.NewRequest("GET", s.URL+"/v1/devices", nil)
	req.Host = "other.test"
	d.SignRequest(req, nil, false)
	do(t, req).want(t, 421, "wrong_host")
	// a body other than the signed one
	body := []byte(`{"epoch":1,"sealed":"QUJD"}`)
	req, _ = http.NewRequest("PUT", s.URL+"/v1/presence", bytes.NewReader(body))
	d.SignRequest(req, []byte(`{"epoch":2,"sealed":"QUJD"}`), false)
	do(t, req).want(t, 401, "bad_signature")
	req, _ = http.NewRequest("PUT", s.URL+"/v1/presence", bytes.NewReader(body))
	d.SignRequest(req, nil, true) // "stream" is only for the relay
	do(t, req).want(t, 401, "bad_signature")
	// an old one
	req = sign()
	f := strings.Fields(req.Header.Get("Authorization"))
	f[2] = fmt.Sprint(time.Now().Add(-10 * time.Minute).Unix())
	req.Header.Set("Authorization", strings.Join(f, " "))
	do(t, req).want(t, 401, "clock")
	// someone who isn't signed in
	newDev(t, s, "mac").call("GET", "/v1/devices", nil).want(t, 401, "unknown_device")
	// too large
	d.call("PUT", "/v1/presence", map[string]any{"epoch": 1, "sealed": make([]byte, 100<<10)}).want(t, 413, "too_large")

	last := reply{}
	for range 40 {
		if last = d.call("GET", "/v1/devices", nil); last.status != 200 {
			break
		}
	}
	last.want(t, 429, "slow_down")
}

func TestAddressLimit(t *testing.T) {
	s := brokertest.NewTest(t, func(c *broker.Config) { c.Limits.IPBurst, c.Limits.IPRate = 10, 0.001 })
	n := 0
	for range 20 {
		req, _ := http.NewRequest("GET", s.URL+"/v1/config", nil)
		req.Header.Set("X-Forwarded-For", fmt.Sprintf("203.0.113.%d", n)) // no proxy is trusted, so this buys nothing
		if do(t, req).status == 200 {
			n++
		}
	}
	if n != 10 {
		t.Fatalf("%d got through", n)
	}
}

func TestRosterRace(t *testing.T) {
	s := brokertest.NewTest(t)
	d, _ := first(t, s, "ann@example.test")
	phone := d.add("android", true, "ann@example.test")
	phone.acct = d.acct
	// both sign an invite on top of the same list, at the same time, many times over
	for range 5 {
		type try struct {
			by  *dev
			r   *account.Roster
			rep reply
		}
		tries := make([]try, 8)
		var wg sync.WaitGroup
		for i := range tries {
			by := d
			if i%2 == 1 {
				by = phone
			}
			r, e, _, err := d.r.NewInvite(by.Identity, false, time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			tries[i] = try{by: by, r: r}
			wg.Add(1)
			go func() {
				defer wg.Done()
				tries[i].rep = by.post(e)
			}()
		}
		wg.Wait()
		won := 0
		for _, x := range tries {
			if x.rep.status == 200 {
				won++
				d.r = x.r
			} else {
				x.rep.want(t, 409, "behind")
			}
		}
		if won != 1 {
			t.Fatalf("%d entries took the same place", won)
		}
	}
	var ro struct{ Entries []account.Entry }
	d.call("GET", "/v1/roster", nil).into(t, &ro)
	v, err := account.Verify(d.acct, ro.Entries)
	if err != nil {
		t.Fatal(err)
	}
	if _, h := v.Head(); func() string { _, x := d.r.Head(); return x }() != h {
		t.Fatal("the stored list isn't the winners' list")
	}
}

func TestRosterRefuses(t *testing.T) {
	s := brokertest.NewTest(t)
	d, _ := first(t, s, "ann@example.test")
	nas := d.add("nas", false, "ann@example.test")
	bob, _ := first(t, s, "bob@example.test")

	// someone else's list
	_, e, _, _ := bob.r.NewInvite(bob.Identity, false, time.Hour)
	bob.call("POST", "/v1/roster", map[string]any{"account": d.acct, "entry": e}).want(t, 403, "other_account")
	// a damaged one
	_, e, _, _ = d.r.NewInvite(d.Identity, false, time.Hour)
	bent := e
	bent.Sig = append([]byte{e.Sig[0] ^ 1}, e.Sig[1:]...)
	d.post(bent).want(t, 400, "bad_entry")
	// a manager's entry sent by a device that isn't one
	nas.acct = d.acct
	nas.post(e).want(t, 403, "not_yours")
	// a device that never signed in here
	stranger := newDev(t, s, "mac")
	_, e, _ = d.r.Add(d.Identity, stranger.Public, "mac", true)
	d.post(e).want(t, 409, "not_signed_in")
	d.post(account.Entry{Body: []byte("{}"), Sig: []byte("x")}).want(t, 400, "clock")
	// bob's device, which is on bob's list
	_, e, _ = d.r.Add(d.Identity, bob.Public, "mac", true)
	d.post(e).want(t, 409, "not_signed_in")
	bob.redeem(bob.code("ann@example.test")).want(t, 409, "other_account")
	// a second start
	r, _, _ := account.Start(d.acct, d.Identity, "windows")
	d.post(r.Entries[0]).want(t, 409, "behind")
}

func TestJoins(t *testing.T) {
	s := brokertest.NewTest(t)
	m, _ := first(t, s, "ann@example.test")
	n := newDev(t, s, "mac")
	n.signIn("ann@example.test")
	bob, _ := first(t, s, "bob@example.test")
	ev, _ := m.events()

	rN, rM := account.Random(account.NonceN), account.Random(account.NonceN)
	var j struct {
		ID      string
		Expires int64
	}
	n.call("POST", "/v1/joins", map[string]any{"commit": account.Commit(n.Public, rN)}).into(t, &j)
	expect(t, ev, "joins")
	path := "/v1/joins/" + j.ID
	nonce := func(b []byte) map[string]any { return map[string]any{"nonce": b} }

	// the order is the protection: no answer before the question
	n.call("POST", path+"/reveal", nonce(rN)).want(t, 409, "no_challenge")
	n.call("POST", path+"/challenge", nonce(rM)).want(t, 403, "not_on_list")
	bob.call("POST", path+"/challenge", nonce(rM)).want(t, 404, "no_join")
	bob.call("GET", path, nil).want(t, 404, "no_join")
	bob.call("DELETE", path, nil).want(t, 404, "no_join")

	type info struct {
		ID, Kind, IP              string
		Device                    account.Public
		Commit, Challenge, Reveal []byte
	}
	var all []info
	m.call("GET", "/v1/joins", nil).into(t, &all)
	if len(all) != 1 || all[0].Kind != "mac" || all[0].Device.ID() != n.ID() || all[0].IP != "127.0.0.1" || all[0].Challenge != nil {
		t.Fatalf("%+v", all)
	}
	if r := m.call("POST", path+"/challenge", nonce(rM)); r.status != 200 {
		t.Fatalf("%s", r.body)
	}
	m.call("POST", path+"/challenge", nonce(account.Random(32))).want(t, 409, "already_opened")
	n.call("POST", path+"/reveal", nonce(account.Random(32))).want(t, 400, "bad_reveal")
	m.call("POST", path+"/reveal", nonce(rN)).want(t, 403, "not_yours")
	if r := n.call("POST", path+"/reveal", nonce(rN)); r.status != 200 {
		t.Fatalf("%s", r.body)
	}
	n.call("POST", path+"/reveal", nonce(rN)).want(t, 409, "already_revealed")

	var one info
	m.call("GET", path, nil).into(t, &one)
	if !account.CheckCommit(one.Commit, one.Device, one.Reveal) {
		t.Fatal("the commitment doesn't check")
	}
	var mine info
	n.call("GET", path, nil).into(t, &mine)
	if account.SAS(m.acct, m.r.Root(), one.Device, one.Reveal, rM) != account.SAS(m.acct, m.r.Root(), n.Public, rN, mine.Challenge) {
		t.Fatal("the digits differ")
	}
	r, e, _ := m.r.Add(m.Identity, one.Device, one.Kind, true)
	if rep := m.post(e); rep.status != 200 {
		t.Fatalf("%s", rep.body)
	}
	m.r = r
	expect(t, ev, "roster")
	m.call("GET", "/v1/joins", nil).into(t, &all)
	if len(all) != 0 {
		t.Fatal("an approved device still waits")
	}
	if rep := n.call("GET", "/v1/devices", nil); rep.status != 200 {
		t.Fatalf("%s", rep.body)
	}

	// deny
	x := newDev(t, s, "linux")
	x.signIn("ann@example.test")
	x.call("POST", "/v1/joins", map[string]any{"commit": account.Commit(x.Public, rN)}).into(t, &j)
	if r := m.call("DELETE", "/v1/joins/"+j.ID, nil); r.status != 200 {
		t.Fatalf("%s", r.body)
	}
	x.call("GET", "/v1/joins/"+j.ID, nil).want(t, 404, "no_join")
	// time runs out
	x.call("POST", "/v1/joins", map[string]any{"commit": account.Commit(x.Public, rN)}).into(t, &j)
	sqlExec(t, s, `UPDATE joins SET expires=1`)
	m.call("POST", "/v1/joins/"+j.ID+"/challenge", nonce(rM)).want(t, 404, "no_join")
}

func TestInviteAndRecovery(t *testing.T) {
	s := brokertest.NewTest(t)
	d, rec := first(t, s, "ann@example.test")
	r, e, inv, _ := d.r.NewInvite(d.Identity, false, time.Hour)
	d.post(e)
	d.r = r

	// a NAS that knows the code and nothing else
	var got struct {
		Account string
		Entries []account.Entry
	}
	callAs(t, s, account.NewIdentity(), "GET", "/v1/invite?account="+d.acct, nil).want(t, 404, "bad_invite")
	callAs(t, s, inv, "GET", "/v1/invite?account=nobody", nil).want(t, 404, "bad_invite")
	callAs(t, s, inv, "GET", "/v1/invite?account="+d.acct, nil).into(t, &got)
	theirs, err := account.Verify(got.Account, got.Entries)
	if err != nil {
		t.Fatal(err)
	}
	nas := newDev(t, s, "nas")
	nas.acct = d.acct
	joined, e, err := theirs.Add(inv, nas.Public, "nas", false)
	if err != nil {
		t.Fatal(err)
	}
	// only the device itself may bring it
	thief := newDev(t, s, "nas")
	thief.acct = d.acct
	thief.post(e).want(t, 401, "unknown_device")
	if rep := nas.post(e); rep.status != 200 {
		t.Fatalf("%s", rep.body)
	}
	d.r = joined
	if rep := nas.call("GET", "/v1/devices", nil); rep.status != 200 {
		t.Fatalf("%s", rep.body)
	}
	// not a sign-in: it can't delete the account
	nas.call("DELETE", "/v1/account", nil).want(t, 403, "signin_again")
	callAs(t, s, inv, "GET", "/v1/invite?account="+d.acct, nil).want(t, 404, "bad_invite")

	// everything lost but the recovery code: sign in, then add oneself
	mac := newDev(t, s, "mac")
	mac.signIn("ann@example.test")
	_, e, err = joined.Add(rec, mac.Public, "mac", true)
	if err != nil {
		t.Fatal(err)
	}
	if rep := mac.post(e); rep.status != 200 {
		t.Fatalf("%s", rep.body)
	}
	if rep := mac.call("GET", "/v1/joins", nil); rep.status != 200 {
		t.Fatalf("%s", rep.body)
	}
}

// Being talked into signing in a stranger's device must cost nothing but that device.
func TestSigninAloneCantDestroy(t *testing.T) {
	s := brokertest.NewTest(t)
	first(t, s, "ann@example.test")
	n := newDev(t, s, "mac")
	n.signIn("ann@example.test")
	r, _, _ := account.Start(n.acct, n.Identity, "mac")
	n.call("POST", "/v1/roster/reset", map[string]any{"entry": r.Entries[0]}).want(t, 409, "still_used")
	n.call("DELETE", "/v1/account", nil).want(t, 403, "not_on_list")
}

// Who is still on the list matters for starting over only if they could approve someone.
func TestStartOverWithoutManagers(t *testing.T) {
	s := brokertest.NewTest(t)
	d, _ := first(t, s, "ann@example.test")
	nas := d.add("nas", false, "ann@example.test")
	nas.events()
	n := newDev(t, s, "mac")
	n.signIn("ann@example.test")
	r, _, _ := account.Start(n.acct, n.Identity, "mac")
	reset := func() reply { return n.call("POST", "/v1/roster/reset", map[string]any{"entry": r.Entries[0]}) }
	reset().want(t, 409, "still_used")
	asked := n.call("POST", "/v1/joins", map[string]any{"commit": make([]byte, 32)})
	var j struct{ ID string }
	if json.Unmarshal(asked.body, &j) != nil || j.ID == "" {
		t.Fatalf("no request: %s", asked.body)
	}
	d.remove(d.ID())
	n.call("GET", "/v1/joins/"+j.ID, nil).want(t, 404, "no_join") // nobody is left to answer it
	n.call("POST", "/v1/joins", map[string]any{"commit": make([]byte, 32)}).want(t, 409, "no_manager")
	if rep := reset(); rep.status != 200 {
		t.Fatalf("a NAS stands in the way: %s", rep.body)
	}
	// the only device takes itself off; the next one begins again at once
	n.r = r
	n.remove(n.ID())
	d = newDev(t, s, "windows")
	d.signIn("ann@example.test")
	r, _, _ = account.Start(d.acct, d.Identity, "windows")
	d.call("POST", "/v1/joins", map[string]any{"commit": make([]byte, 32)}).want(t, 409, "no_devices")
	if rep := d.call("POST", "/v1/roster/reset", map[string]any{"entry": r.Entries[0]}); rep.status != 200 {
		t.Fatalf("%s", rep.body)
	}
}

func TestReset(t *testing.T) {
	s := brokertest.NewTest(t, func(c *broker.Config) { c.Quiet = -1 })
	old, _ := first(t, s, "ann@example.test")
	ev, _ := old.events()
	n := newDev(t, s, "mac")
	n.signIn("ann@example.test")
	r, _, _ := account.Start(n.acct, n.Identity, "mac")
	other, _, _ := account.Start(n.acct, account.NewIdentity(), "mac")
	n.call("POST", "/v1/roster/reset", map[string]any{"entry": other.Entries[0]}).want(t, 400, "bad_entry")
	sqlExec(t, s, `UPDATE devices SET signed_in=signed_in-700 WHERE id=?`, n.ID())
	n.call("POST", "/v1/roster/reset", map[string]any{"entry": r.Entries[0]}).want(t, 403, "signin_again")
	n.signIn("ann@example.test")
	if rep := n.call("POST", "/v1/roster/reset", map[string]any{"entry": r.Entries[0]}); rep.status != 200 {
		t.Fatalf("%s", rep.body)
	}
	expect(t, ev, "roster")
	for range ev { // and then its stream is closed
	}
	old.call("GET", "/v1/devices", nil).want(t, 403, "removed")
	var ro struct{ Entries []account.Entry }
	old.call("GET", "/v1/roster?after=0", nil).into(t, &ro)
	if _, err := old.r.Update(ro.Entries); err == nil {
		t.Fatal("the old device takes the new list for a longer version of its own")
	}
	if rep := n.call("GET", "/v1/devices", nil); rep.status != 200 {
		t.Fatalf("%s", rep.body)
	}
}

func TestPresenceEvents(t *testing.T) {
	s := brokertest.NewTest(t)
	d, _ := first(t, s, "ann@example.test")
	nas := d.add("nas", false, "ann@example.test")
	ev, _ := d.events()
	online := func() bool {
		var l []struct {
			ID     string
			Online bool
		}
		d.call("GET", "/v1/devices", nil).into(t, &l)
		for _, x := range l {
			if x.ID == nas.ID() {
				return x.Online
			}
		}
		return false
	}
	if online() {
		t.Fatal("online before it ever connected")
	}
	expect(t, ev, "presence") // its own
	_, stop := nas.events()
	expect(t, ev, "presence")
	if !online() {
		t.Fatal("not online")
	}
	stop()
	expect(t, ev, "presence")
	eventually(t, "offline", func() bool { return !online() })
	sess, _ := nas.dialTunnel()
	expect(t, ev, "presence")
	if !online() {
		t.Fatal("not online with a tunnel")
	}
	sess.Close()
	eventually(t, "offline", func() bool { return !online() })
}

func TestTunnelAndRelay(t *testing.T) {
	s := brokertest.NewTest(t)
	d, _ := first(t, s, "ann@example.test")
	nas := d.add("nas", false, "ann@example.test")
	bob, _ := first(t, s, "bob@example.test")

	send := func(by *dev, path string, body io.Reader) *http.Response {
		req, _ := http.NewRequest("POST", s.URL+path, body)
		by.SignRequest(req, nil, true)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { res.Body.Close() })
		return res
	}
	get := func(by *dev, path string) reply {
		res := send(by, path, strings.NewReader("x"))
		b, _ := io.ReadAll(res.Body)
		return reply{res.StatusCode, b}
	}
	to := "/r/" + nas.ID() + "/api/d"
	get(d, to).want(t, 503, "offline")

	var seen sync.Map
	firstLine := make(chan struct{})
	h := http.NewServeMux()
	h.HandleFunc("/api/d", func(w http.ResponseWriter, r *http.Request) {
		seen.Store("from", r.RemoteAddr)
		seen.Store("auth", r.Header.Get("Authorization")+r.Header.Get("Cookie"))
		w.Header().Set("Set-Cookie", "burrow_session=evil")
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.Copy(w, r.Body)
	})
	h.HandleFunc("/api/d/slow", func(w http.ResponseWriter, r *http.Request) {
		_ = http.NewResponseController(w).EnableFullDuplex()
		b := make([]byte, 5)
		_, _ = io.ReadFull(r.Body, b)
		fmt.Fprintf(w, "got %s\n", b)
		_ = http.NewResponseController(w).Flush()
		_, _ = io.Copy(io.Discard, r.Body)
		fmt.Fprint(w, "end")
	})
	h.HandleFunc("/api/d/hang", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body) // Go notices a hangup only after the body
		w.WriteHeader(200)
		_ = http.NewResponseController(w).Flush()
		close(firstLine)
		<-r.Context().Done()
		seen.Store("hung up", true)
	})
	h.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { seen.Store("outside", r.URL.Path) })
	sess, rep := nas.dialTunnel()
	if rep.status != 101 {
		t.Fatalf("%s", rep.body)
	}
	serve(sess, h, nil)

	// 20 MB there and back, unharmed
	big := make([]byte, 20<<20)
	_, _ = rand.Read(big)
	res := send(d, to, bytes.NewReader(big))
	sum := sha256.New()
	if n, err := io.Copy(sum, res.Body); err != nil || n != int64(len(big)) || !bytes.Equal(sum.Sum(nil), func() []byte { h := sha256.Sum256(big); return h[:] }()) {
		t.Fatal("damaged on the way", n, err)
	}
	if from, _ := seen.Load("from"); from != d.ID() {
		t.Fatalf("the device was told %v asks", from)
	}
	if a, _ := seen.Load("auth"); a != "" {
		t.Fatal("the signature was passed on")
	}
	if res.Header.Get("Set-Cookie") != "" || !strings.Contains(res.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("a device can act as the server's website: %v", res.Header)
	}

	// an answer that starts while the question is still being sent
	pr, pw := io.Pipe()
	go func() { _, _ = pw.Write([]byte("hello")) }()
	res = send(d, to+"/slow", pr)
	line := make([]byte, 10)
	if _, err := io.ReadFull(res.Body, line); err != nil || string(line) != "got hello\n" {
		t.Fatal(string(line), err)
	}
	pw.Close()
	if rest, err := io.ReadAll(res.Body); err != nil || string(rest) != "end" {
		t.Fatal(string(rest), err)
	}

	// who and what may not
	get(bob, to).want(t, 404, "no_device")
	pending := newDev(t, s, "mac")
	pending.signIn("ann@example.test")
	get(pending, to).want(t, 403, "not_on_list")
	req, _ := http.NewRequest("POST", s.URL+to, strings.NewReader("x"))
	do(t, req).want(t, 401, "bad_signature")
	for _, p := range []string{"/api/files", "/", "/api/dx", "/api", "/api/d%2f..%2fx", "/api/d/%2e%2e/files"} {
		if r := get(d, "/r/"+nas.ID()+p); r.status == 200 {
			t.Errorf("%s got through", p)
		}
	}
	if p, ok := seen.Load("outside"); ok {
		t.Fatalf("%v reached the device", p)
	}

	// counted
	eventually(t, "bytes counted", func() bool {
		var me struct{ Relay struct{ Used int64 } }
		d.call("GET", "/v1/me", nil).into(t, &me)
		return me.Relay.Used >= 40<<20 && me.Relay.Used < 45<<20
	})

	// a second tunnel replaces the first
	sess2, _ := nas.dialTunnel()
	serve(sess2, h, nil)
	select {
	case <-sess.CloseChan():
	case <-time.After(5 * time.Second):
		t.Fatal("the first tunnel stayed open")
	}
	if r := get(d, to); r.status != 200 {
		t.Fatalf("%d %s", r.status, r.body)
	}

	// removing a device cuts what it is in the middle of
	phone := d.add("android", true, "ann@example.test")
	res = send(phone, to+"/hang", strings.NewReader("x"))
	<-firstLine
	d.remove(phone.ID())
	done := make(chan struct{})
	go func() { _, _ = io.ReadAll(res.Body); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a removed device's request went on")
	}
	eventually(t, "the far end noticing", func() bool { _, ok := seen.Load("hung up"); return ok })
	d.remove(nas.ID())
	select {
	case <-sess2.CloseChan():
	case <-time.After(5 * time.Second):
		t.Fatal("a removed device's tunnel stayed open")
	}
	if _, rep := nas.dialTunnel(); rep.code() != "removed" {
		t.Fatalf("%s", rep.body)
	}
}

func TestRelayOverTLSAndHTTP2(t *testing.T) {
	s := brokertest.NewTest(t)
	d, _ := first(t, s, "ann@example.test")
	sess, _ := d.dialTunnel()
	serve(sess, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.Copy(w, r.Body) }), nil)
	hc := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: s.Roots}, ForceAttemptHTTP2: true}}
	defer hc.CloseIdleConnections()
	req, _ := http.NewRequest("POST", s.TLSURL+"/r/"+d.ID()+"/api/d", strings.NewReader("hi"))
	d.SignRequest(req, nil, true)
	res, err := hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if b, _ := io.ReadAll(res.Body); string(b) != "hi" || res.ProtoMajor != 2 {
		t.Fatal(string(b), res.Proto, res.StatusCode)
	}
}

func TestShareHostnames(t *testing.T) {
	s := brokertest.NewTest(t)
	d, _ := first(t, s, "ann@example.test")
	name := host(t, d)
	cert, roots := brokertest.Cert(t, name) // only this test and the "device" have it
	sess, _ := d.dialTunnel()
	conf := &tls.Config{Certificates: []tls.Certificate{cert}}
	serve(sess, nil, func(c net.Conn) {
		tc := tls.Server(c, conf)
		defer tc.Close()
		_, _ = io.Copy(tc, tc)
	})
	echo := func(c *tls.Conn) {
		t.Helper()
		defer c.Close()
		msg := make([]byte, 3<<20)
		_, _ = rand.Read(msg)
		go func() { _, _ = c.Write(msg); _ = c.CloseWrite() }()
		got, err := io.ReadAll(c)
		if err != nil || !bytes.Equal(got, msg) {
			t.Fatal("damaged on the way", len(got), err)
		}
	}
	c, err := visitor(s, name, &tls.Config{RootCAs: roots})
	if err != nil {
		t.Fatal(err)
	}
	if !c.ConnectionState().PeerCertificates[0].Equal(cert.Leaf) {
		t.Fatal("someone else's certificate")
	}
	echo(c)

	// a post-quantum hello trickling in, a few bytes per packet
	raw, err := net.Dial("tcp", s.TLSAddr)
	if err != nil {
		t.Fatal(err)
	}
	c = tls.Client(drip{raw}, &tls.Config{RootCAs: roots, ServerName: strings.ToUpper(name), CurvePreferences: []tls.CurveID{tls.X25519MLKEM768}})
	if err := c.Handshake(); err != nil {
		t.Fatal(err)
	}
	echo(c)

	for _, n := range []string{"nobody." + brokertest.LinksDomain, "example.com", brokertest.LinksDomain} {
		if c, err := visitor(s, n, &tls.Config{InsecureSkipVerify: true}); err == nil {
			c.Close()
			t.Errorf("%s answered", n)
		}
	}
	// the server's own site on the same port
	hc := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: s.Roots}}}
	defer hc.CloseIdleConnections()
	res, err := hc.Get(s.TLSURL + "/v1/config")
	if err != nil || res.StatusCode != 200 {
		t.Fatal(err, res)
	}
	res.Body.Close()

	status := func(h string) (int, bool) {
		req, _ := http.NewRequest("GET", s.URL+"/l/status?host="+h, nil)
		r := do(t, req)
		var v struct{ Online bool }
		_ = json.Unmarshal(r.body, &v)
		return r.status, v.Online
	}
	if c, on := status(name); c != 200 || !on {
		t.Fatal(c, on)
	}
	if c, _ := status("nobody." + brokertest.LinksDomain); c != 404 {
		t.Fatal(c)
	}
	// the owner turns a hostname off
	if err := broker.BlockHost(s.DBPath, name, true); err != nil {
		t.Fatal(err)
	}
	if c, err := visitor(s, name, &tls.Config{RootCAs: roots}); err == nil {
		c.Close()
		t.Fatal("a blocked hostname answers")
	}
	if err := broker.BlockHost(s.DBPath, name, false); err != nil {
		t.Fatal(err)
	}
	sess.Close()
	eventually(t, "offline", func() bool { _, on := status(name); return !on })
	if c, err := visitor(s, name, &tls.Config{RootCAs: roots}); err == nil {
		c.Close()
		t.Fatal("answered without the device")
	}
}

type drip struct{ net.Conn }

func (d drip) Write(b []byte) (int, error) {
	if len(b) > 5000 { // past the handshake
		return d.Conn.Write(b)
	}
	for i := 0; i < len(b); i += 200 {
		if _, err := d.Conn.Write(b[i:min(i+200, len(b))]); err != nil {
			return i, err
		}
		time.Sleep(time.Millisecond)
	}
	return len(b), nil
}

func TestSlowsOverTheLimit(t *testing.T) {
	s := brokertest.NewTest(t, func(c *broker.Config) { c.Limits.MonthlyRelay, c.Limits.SlowRate = 1<<20, 1<<20 })
	d, _ := first(t, s, "ann@example.test")
	sess, _ := d.dialTunnel()
	serve(sess, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		_, _ = w.Write(make([]byte, 1<<20))
	}), nil)
	fetch := func() time.Duration {
		began := time.Now()
		req, _ := http.NewRequest("POST", s.URL+"/r/"+d.ID()+"/api/d", nil)
		d.SignRequest(req, nil, true)
		if r := do(t, req); r.status != 200 || len(r.body) != 1<<20 {
			t.Fatal(r.status, len(r.body))
		}
		return time.Since(began)
	}
	quick := fetch()
	slow := fetch()
	if quick > 700*time.Millisecond || slow < 800*time.Millisecond || slow > 4*time.Second {
		t.Fatalf("1 MB took %v within the limit and %v over it", quick, slow)
	}
}

func TestStreamLimit(t *testing.T) {
	s := brokertest.NewTest(t, func(c *broker.Config) { c.Limits.APIStreams = 2 })
	d, _ := first(t, s, "ann@example.test")
	sess, _ := d.dialTunnel()
	free := make(chan struct{})
	serve(sess, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		_ = http.NewResponseController(w).Flush()
		<-free
	}), nil)
	ask := func() *http.Response {
		req, _ := http.NewRequest("POST", s.URL+"/r/"+d.ID()+"/api/d", nil)
		d.SignRequest(req, nil, true)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	a, b, c := ask(), ask(), ask()
	if a.StatusCode != 200 || b.StatusCode != 200 || c.StatusCode != 503 {
		t.Fatal(a.StatusCode, b.StatusCode, c.StatusCode)
	}
	close(free)
	for _, r := range []*http.Response{a, b, c} {
		_, _ = io.Copy(io.Discard, r.Body)
		r.Body.Close()
	}
	eventually(t, "places freed", func() bool { r := ask(); r.Body.Close(); return r.StatusCode == 200 })
}

func TestDeleteAccount(t *testing.T) {
	s := brokertest.NewTest(t)
	d, _ := first(t, s, "ann@example.test")
	nas := d.add("nas", false, "ann@example.test")
	bob, _ := first(t, s, "bob@example.test")
	sess, _ := nas.dialTunnel()
	ev, _ := d.events()
	sqlExec(t, s, `UPDATE devices SET signed_in=signed_in-700 WHERE id=?`, d.ID())
	d.call("DELETE", "/v1/account", nil).want(t, 403, "signin_again")
	d.signIn("ann@example.test")
	if r := d.call("DELETE", "/v1/account", nil); r.status != 200 {
		t.Fatalf("%s", r.body)
	}
	for range ev {
	}
	<-sess.CloseChan()
	d.call("GET", "/v1/roster", nil).want(t, 401, "unknown_device")
	nas.call("GET", "/v1/roster", nil).want(t, 401, "unknown_device")
	raw, err := os.ReadFile(s.DBPath + "-wal")
	if err != nil || len(raw) == 0 {
		t.Log("no write-ahead log to look at")
	}
	copied := filepath.Join(t.TempDir(), "copy.db")
	if err := broker.Backup(s.DBPath, copied); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(copied)
	if bytes.Contains(b, []byte("ann@example.test")) || bytes.Contains(b, []byte(d.acct)) || bytes.Contains(b, []byte(nas.ID())) {
		t.Fatal("something of the account is left")
	}
	if !bytes.Contains(b, []byte("bob@example.test")) {
		t.Fatal("the backup is missing someone")
	}
	if r := bob.call("GET", "/v1/me", nil); r.status != 200 {
		t.Fatalf("%s", r.body)
	}
	if again := newDev(t, s, "mac").signIn("ann@example.test"); again.Account == d.acct || again.Devices != 0 {
		t.Fatalf("%+v", again)
	}
}

func TestRestartKeepsEverything(t *testing.T) {
	path := filepath.Join(t.TempDir(), "connect.db")
	var d *dev
	t.Run("before", func(t *testing.T) {
		s := brokertest.NewTest(t, func(c *broker.Config) { c.DBPath = path })
		d, _ = first(t, s, "ann@example.test")
		sess, _ := d.dialTunnel()
		serve(sess, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(make([]byte, 5000)) }), nil)
		req, _ := http.NewRequest("POST", s.URL+"/r/"+d.ID()+"/api/d", nil)
		d.SignRequest(req, nil, true)
		do(t, req)
	})
	s := brokertest.NewTest(t, func(c *broker.Config) { c.DBPath = path })
	d.s, d.t = s, t
	var me struct{ Relay struct{ Used int64 } }
	d.call("GET", "/v1/me", nil).into(t, &me)
	if me.Relay.Used < 5000 {
		t.Fatalf("%d bytes remembered", me.Relay.Used)
	}
	d.add("nas", false, "ann@example.test")
}

func TestBackupAndRestore(t *testing.T) {
	dir := t.TempDir()
	path, saved := filepath.Join(dir, "connect.db"), filepath.Join(dir, "saved.db")
	var ann, bob *dev
	t.Run("before", func(t *testing.T) {
		s := brokertest.NewTest(t, func(c *broker.Config) { c.DBPath = path })
		ann, _ = first(t, s, "ann@example.test")
		if err := broker.Backup(path, saved); err != nil { // while it runs
			t.Fatal(err)
		}
		bob, _ = first(t, s, "bob@example.test")
	})
	if err := broker.Restore(path, strings.NewReader("not a database, but quite long so that it isn't empty either")); err == nil {
		t.Fatal("restored nonsense")
	}
	f, err := os.Open(saved)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := broker.Restore(path, f); err != nil {
		t.Fatal(err)
	}
	s := brokertest.NewTest(t, func(c *broker.Config) { c.DBPath = path })
	ann.s, bob.s = s, s
	if r := ann.call("GET", "/v1/me", nil); r.status != 200 {
		t.Fatalf("%s", r.body)
	}
	bob.call("GET", "/v1/me", nil).want(t, 401, "unknown_device")
	if _, err := os.Stat(path + ".before-restore"); err != nil {
		t.Fatal(err)
	}
}

func TestConfigRefuses(t *testing.T) {
	for name, c := range map[string]broker.Config{
		"dev in public":        {URL: "https://connect.example.com", Dev: true},
		"plain http in public": {URL: "http://connect.example.com", Providers: []broker.Provider{broker.Google("a", "b")}},
		"no sign-in":           {URL: "https://connect.example.com"},
		"links on own domain":  {URL: "https://connect.example.com", LinksDomain: "example.com", Providers: []broker.Provider{broker.Google("a", "b")}},
		"no secret":            {URL: "https://connect.example.com", Providers: []broker.Provider{broker.Google("a", "")}},
		"passwords and Stripe": {URL: "https://connect.example.com", Passwords: true, Stripe: &broker.Stripe{Key: "k", WebhookSecret: "w", PriceMonthly: "m", PriceYearly: "y"}},
		"half of Stripe":       {URL: "https://connect.example.com", Providers: []broker.Provider{broker.Google("a", "b")}, Stripe: &broker.Stripe{Key: "k"}},
	} {
		c.DBPath = filepath.Join(t.TempDir(), "x.db")
		if s, err := broker.New(c); err == nil {
			s.Close()
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestServeEndsWithItsContext(t *testing.T) {
	s := brokertest.NewTest(t)
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.ServePlain(ctx, ln) }()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("still running")
	}
}
