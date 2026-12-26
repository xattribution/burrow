package main

// Attacks on the ways in and on links for certain people, found by trying them.

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"
)

// A borrowed browser is signed in to Google too. It mustn't be enough to put the second step
// on another phone, which would also lock the owner out.
func TestBorrowedBrowserSetsUpNoAuthenticator(t *testing.T) {
	e := newWithEnv(t)
	ben := e.user("ben", true)
	e.user("ann", false, "Music")
	b := e.browser("203.0.113.9").login(netURL, "ben")
	e.link(e.browser("203.0.113.10").login(netURL, "ann"), "google", "ann-g")
	e.twoFactor(ben)
	b.want(200, "PUT", netURL+"/api/signin/rules", map[string]any{"required": true})

	x := e.browser("198.51.100.1")
	e.through(x, "google", "login", "ann-g", nil) // Google doesn't say when they signed in there
	if g := x.want(200, "GET", netURL+"/api/state", nil); !strings.Contains(g.body, `"setup_password":true`) {
		t.Fatal("the page doesn't know to ask:", g.body)
	}
	var st struct{ Secret string }
	x.want(200, "POST", netURL+"/api/2fa/start", map[string]string{}).into(t, &st)
	raw, _ := b32.DecodeString(st.Secret)
	code := totpCode(raw, uint64(time.Now().Unix()/30))
	x.want(401, "POST", netURL+"/api/2fa/enable", map[string]string{"code": code})
	x.want(401, "POST", netURL+"/api/2fa/enable", map[string]string{"code": code, "password": "a wrong guess"})
	if u, _ := e.a.userByName("ann"); u.TwoFA {
		t.Fatal("the second step is on a stranger's phone")
	}
	x.want(200, "POST", netURL+"/api/2fa/enable", map[string]string{"code": code, "password": goodPass})
	x.isIn("ann")

	// who showed Google who they are just now isn't asked, and neither is who has no password
	_, _ = e.a.st.exec(`UPDATE users SET totp_secret='' WHERE username='ann'`)
	y := e.browser("203.0.113.11")
	e.through(y, "google", "login", "ann-g", justNow())
	y.enroll(netURL)
	_, _ = e.a.st.exec(`UPDATE users SET totp_secret='', pw_hash='' WHERE username='ann'`)
	_, _ = e.a.st.exec(`UPDATE identities SET pw=?`, sha(""))
	z := e.browser("203.0.113.12")
	e.through(z, "google", "login", "ann-g", nil)
	z.enroll(netURL)
}

// Whoever has no password depends on Google's way in, so nobody may be able to fill it up.
func TestCrowdKeepsNobodyOut(t *testing.T) {
	e := newWithEnv(t)
	ben := e.user("ben", true)
	b := e.browser("203.0.113.9").login(netURL, "ben")
	e.link(b, "google", "ben-g")
	e.twoFactor(ben)
	crowd := e.browser("198.51.100.1")
	for range flowsMax + 10 {
		if g := crowd.send("GET", netURL+"/signin/google/callback?state=x&code=y", nil); g.code != 303 {
			t.Fatal(g.code)
		}
	}
	s := e.a.with
	s.mu.Lock()
	for i := range flowsMax {
		s.flows[fmt.Sprint("crowd", i)] = &signinFlowWith{way: s.ways["google"], expires: time.Now().Add(flowTTL)}
	}
	s.mu.Unlock()
	x := e.browser("203.0.113.12")
	e.through(x, "google", "login", "ben-g", nil)
	if s := x.state(); s.Connect.Signin.CodeFor != "ben" {
		t.Fatalf("not asked for the code: %+v", s)
	}
	x.want(200, "POST", netURL+"/api/signin/code", map[string]string{"code": "aaaaabbbbb"})
	x.isIn("ben")
	if s.mu.Lock(); len(s.flows) > flowsMax || len(s.halts) > flowsMax {
		t.Error("they grow without end:", len(s.flows), len(s.halts))
	}
	s.mu.Unlock()
}

// Strangers can ask for someone's link, but not until the person can't.
func TestForgotLimitsAreApart(t *testing.T) {
	e := newWithEnv(t)
	ben := e.user("ben", true)
	b := e.browser("203.0.113.9").login(netURL, "ben")
	s := newMailServer(t, "tls", "PLAIN")
	b.want(200, "PUT", netURL+"/api/mail", s.conf())
	_, _ = e.a.st.exec(`INSERT INTO recovery_emails VALUES(?,'ben@x.test',?,1)`, ben.ID, sha(ben.pwHash))
	b.want(200, "POST", netURL+"/api/logout", nil)
	ask := func(x *browser, name string) int {
		return x.send("POST", netURL+"/api/signin/forgot", map[string]string{"user": name}).code
	}
	for i := range 70 { // made-up names, from everywhere
		if c := ask(e.browser(fmt.Sprintf("198.51.%d.1", i)), fmt.Sprint("nobody", i)); c != 200 {
			t.Fatal(i, c)
		}
	}
	last := 0
	for i := range 6 {
		last = ask(e.browser(fmt.Sprintf("198.52.%d.1", i)), "ben")
	}
	if last != 429 {
		t.Fatal("no limit for strangers:", last)
	}
	s.next(5)
	if c := ask(b, "ben"); c != 200 {
		t.Fatal("ben's own browser is kept out:", c)
	}
	s.next(6)
}

func TestProviderMistakeLocksNobodyOut(t *testing.T) {
	i := standInIssuer(t)
	e := &withEnv{newHostEnv(t, "Music"), i}
	e.user("ben", true)
	b := e.browser("203.0.113.9").login(netURL, "ben")
	put := func(code int, id string, body map[string]string) got {
		t.Helper()
		return b.want(code, "PUT", netURL+"/api/signin/providers/"+id, body)
	}
	put(200, "google", map[string]string{"client_id": "gclient", "secret": "secret"})
	key := appleKeyFile()
	put(200, "apple", map[string]string{"client_id": "aclient", "team_id": "TEAM", "key_id": "KEY", "key": key})
	if g := put(400, "google", map[string]string{"client_id": "gclient", "secret": "secrte"}); !strings.Contains(g.body, "doesn't accept") {
		t.Fatal(g.body)
	}
	e.link(b, "google", "ben-g") // the one from before still works
	b.want(200, "DELETE", netURL+"/api/signin/linked/google", nil)
	e.link(b, "apple", "ben-a")
	put(200, "apple", map[string]string{"client_id": "aclient", "team_id": "OTHER", "key_id": "KEY"})
	put(200, "apple", map[string]string{"client_id": "aclient", "team_id": "TEAM", "key_id": "KEY"})
	e.through(b, "apple", "no-password", "ben-a", justNow())
	if g := put(409, "apple", map[string]string{"client_id": "aclient", "team_id": "OTHER", "key_id": "KEY"}); !strings.Contains(g.body, "ben couldn't sign in") {
		t.Fatal(g.body)
	}
	put(200, "apple", map[string]string{"client_id": "aclient", "team_id": "TEAM", "key_id": "KEY2", "key": appleKeyFile()})
}

// An older version shows a limited link as one with a password. Whatever is done to that
// there, the list counts again afterwards.
func TestLinkPeopleAfterAnOlderVersion(t *testing.T) {
	e, ben := newPeopleEnv(t)
	in := map[string]any{"path": "Music/Wedding", "people": []string{"ann@example.test"}}
	s, gone := ben.share(in), ben.share(in)
	for _, h := range []string{"", "$2a$10$another"} {
		_, _ = e.a.st.exec(`UPDATE shares SET pw_hash=? WHERE id=?`, h, s.ID)
		_, _ = e.a.st.exec(`UPDATE shares SET pw_hash='', created=created+900 WHERE id=?`, gone.ID) // a new one at the same address
		_, _ = e.a.st.exec(`UPDATE share_people SET added=added-1 WHERE share_id=?`, s.ID)          // written a moment before the link
		e.restart()
		x := e.browser("203.0.113.30")
		if g := x.want(401, "GET", shareURL+"/s/"+s.ID, nil); !strings.Contains(g.body, "certain people") {
			t.Fatal(g.body)
		}
		x.want(200, "GET", shareURL+"/s/"+gone.ID, nil)
		if v := e.a.strs(`SELECT pw_hash FROM shares WHERE id=?`, s.ID)[0]; v != peopleMark+h {
			t.Fatal(v)
		}
		if p := e.a.people(s.ID); len(p) != 1 {
			t.Fatal(p)
		}
	}
}

func TestLongListOfPeople(t *testing.T) {
	in := []string{}
	for i := range 120000 {
		in = append(in, fmt.Sprintf("%x@b", i))
	}
	began := time.Now()
	if _, err := cleanPeople(in); err == nil || time.Since(began) > time.Second {
		t.Fatal(err, time.Since(began))
	}
	if l, err := cleanPeople(append(in[:50], " 1@B ", "")); err != nil || len(l) != 50 {
		t.Fatal(len(l), err)
	}
}

// The name visitors' links go through for Google opens nothing of a link that is for anyone.
func TestServerNameOpensNoOtherLinks(t *testing.T) {
	e, ben := newPeopleEnv(t)
	x := e.browser("203.0.113.30")
	b := "?b=" + sha("x")
	for _, in := range []map[string]any{
		{"path": "Music/Wedding"}, {"path": "Music/Wedding", "password": "red boat"}, {"mode": "drop", "label": "Wedding"},
		{"mode": "collection", "label": "Wedding", "items": []string{"Music/Wedding"}},
	} {
		s := ben.share(in)
		for _, p := range []string{"", "c.txt", "Music/Wedding"} {
			g := x.send("GET", netURL+"/s/"+s.ID+"/with-google"+b+"&p="+url.QueryEscape(p), nil)
			if g.code != 303 || g.to() != "/s/"+s.ID || strings.Contains(g.body, "Wedding") || strings.Contains(g.body, "private line") {
				t.Errorf("%v %q: %d %s", in, p, g.code, g.body)
			}
		}
	}
}

// Without a password Google confirms changes, so the authenticator can go. Where Google
// doesn't work any more its code is all that can, and turning it off would leave nothing.
func TestLastProofStays(t *testing.T) {
	e := newWithEnv(t)
	ben := e.user("ben", true)
	b := e.browser("203.0.113.9").login(netURL, "ben")
	e.link(b, "google", "ben-g")
	e.twoFactor(ben)
	e.through(b, "google", "no-password", "ben-g", nil)
	if b.mine().Password {
		t.Fatal("the password is still there")
	}
	google := e.a.with.ways["google"].Outside
	e.a.with.ways["google"].Outside = nil // broken, or taken out of the container's settings
	b.want(409, "POST", netURL+"/api/2fa/disable", map[string]string{"code": "aaaaabbbbb"})
	b.old()
	if q := b.asked("password", "POST", "/api/password", map[string]string{"new": goodPass}); strings.Join(q.Ways, " ") != "code" {
		t.Fatalf("%+v", q)
	}
	b.proves(200, "password", "cccccddddd")
	b.want(200, "POST", netURL+"/api/password", map[string]string{"new": goodPass})
	b.want(200, "POST", netURL+"/api/2fa/disable", map[string]string{"password": goodPass, "code": "aaaaabbbbb"})

	// with one that works there is no need
	e.a.with.ways["google"].Outside = google
	e.through(b, "google", "no-password", "ben-g", nil)
	ben, _ = e.a.userByName("ben")
	e.twoFactor(ben)
	b.want(200, "POST", netURL+"/api/2fa/disable", map[string]string{"code": "aaaaabbbbb"})
}

// A slip in the address stays in the field to be corrected, as text and nothing else.
func TestMistypedAddressStays(t *testing.T) {
	e, ben := newPeopleEnv(t)
	s := newMailServer(t, "tls", "PLAIN")
	ben.want(200, "PUT", netURL+"/api/mail", s.conf())
	l := ben.share(map[string]any{"path": "Music/Wedding", "people": []string{"ann@example.test"}})
	g := e.browser("203.0.113.30").want(400, "POST", shareURL+"/s/"+l.ID+"/code", url.Values{"email": {`ann@@example.test"><b>`}})
	if !strings.Contains(g.body, `value="ann@@example.test&#34;&gt;&lt;b&gt;"`) {
		t.Fatal(g.body)
	}
}
