package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

type question struct {
	Error, Code, OK, Title, Text, Need string
	Ways                               []string
	Wrong                              bool
}

// asked is the question a call gets instead of an answer.
func (b *browser) asked(code, method, path string, body any, hdr ...string) (q question) {
	b.h.t.Helper()
	g := b.send(method, netURL+path, body, hdr...)
	if _ = json.Unmarshal([]byte(g.body), &q); g.code != 403 || q.Code != code || q.Error == "" {
		b.h.t.Fatalf("%s %s: %d %s, want the question %q", method, path, g.code, g.body, code)
	}
	return q
}

func (b *browser) proves(code int, what, said string) got {
	b.h.t.Helper()
	return b.want(code, "POST", netURL+"/api/app/confirm", map[string]string{what: said})
}

func (b *browser) asksWith(way, pin string) got {
	b.h.t.Helper()
	return b.send("PUT", netURL+"/api/signin/asking", map[string]string{"way": way, "pin": pin})
}

// An OK is for one call, once, from a page of this server.
func TestAskingOK(t *testing.T) {
	h := newHostEnv(t, "Music")
	h.user("ben", true)
	h.user("ann", true)
	b := h.browser("203.0.113.9").login(netURL, "ben")
	ann := h.browser("203.0.113.10").login(netURL, "ann")
	var key struct{ Token string }
	b.want(200, "POST", netURL+"/api/tokens", map[string]any{"name": "a"}).into(t, &key)
	keys := func() int { return len(h.a.ids(`SELECT id FROM tokens`)) }
	b.old()

	one, two := map[string]any{"name": "one"}, map[string]any{"name": "two"}
	q := b.asked("ok", "POST", "/api/tokens", one)
	if q.Title == "" || q.Text == "" || q.OK == "" || len(q.Ways) > 0 {
		t.Fatalf("%+v", q)
	}
	if g := b.send("POST", netURL+"/api/tokens", one, okHeader, q.OK); g.code != 200 {
		t.Fatal(g.code, g.body)
	}
	b.asked("ok", "POST", "/api/tokens", one, okHeader, q.OK) // it was used
	b.asked("ok", "POST", "/api/tokens", one)                 // and says nothing about the next one

	ok := func() string { return b.asked("ok", "POST", "/api/tokens", one).OK }
	b.asked("ok", "POST", "/api/tokens", two, okHeader, ok())
	b.asked("ok", "POST", "/api/tokens?x=1", one, okHeader, ok())
	b.asked("ok", "POST", "/api/devices/pair", one, okHeader, ok())
	ann.asked("ok", "POST", "/api/tokens", one, okHeader, ok())
	tok := ok()
	b.asked("ok", "POST", "/api/tokens", two, okHeader, tok) // a try for something else uses it up
	b.asked("ok", "POST", "/api/tokens", one, okHeader, tok)
	tok = ok()
	h.a.okays.mu.Lock()
	for k, v := range h.a.okays.m {
		v.until = v.until.Add(-okayFor)
		h.a.okays.m[k] = v
	}
	h.a.okays.mu.Unlock()
	b.asked("ok", "POST", "/api/tokens", one, okHeader, tok)
	// it is not proof of who sits there
	b.asked("password", "POST", "/api/users", map[string]any{"username": "eve", "password": goodPass}, okHeader, ok())
	if keys() != 2 {
		t.Fatal(keys(), "keys")
	}

	// other pages, and AIs with a key
	for _, hdr := range [][]string{{"Sec-Fetch-Site", "same-site"}, {"Sec-Fetch-Site", "cross-site"}, {"Sec-Fetch-Site", "none"}, {"Origin", "https://evil.example.com"}, {"Origin", "null"}, {"X-Burrow", ""}} {
		if g := b.send("POST", netURL+"/api/tokens", one, append(hdr, okHeader, ok())...); g.code != 403 || strings.Contains(g.body, `"ok"`) {
			t.Error(hdr, g.code, g.body)
		}
	}
	for _, hdr := range [][]string{{"Sec-Fetch-Site", "same-origin"}, {"Origin", netURL}} {
		if g := b.send("POST", netURL+"/api/tokens", one, append(hdr, okHeader, ok())...); g.code != 200 {
			t.Error(hdr, g.code, g.body)
		}
	}
	ai := h.browser("203.0.113.66")
	for _, p := range []string{"/api/tokens", "/api/app/confirm", "/api/users", "/api/devices/pair"} {
		if g := ai.send("POST", netURL+p, one, "Authorization", "Bearer "+key.Token, okHeader, ok()); g.code != 401 {
			t.Error("a key at", p, g.code, g.body)
		}
	}
	if keys() != 4 {
		t.Error(keys(), "keys")
	}
}

// What could lock someone out is asked in the way they chose.
func TestAskingWays(t *testing.T) {
	h := newHostEnv(t, "Music")
	ben := h.user("ben", true)
	b := h.browser("203.0.113.9").login(netURL, "ben")
	eve := func(n int) map[string]any {
		return map[string]any{"username": fmt.Sprint("eve", n), "password": goodPass, "admin": true}
	}
	ways := func(want string) question {
		t.Helper()
		q := b.asked("password", "POST", "/api/users", eve(0))
		if strings.Join(q.Ways, " ") != want {
			t.Fatalf("%+v, want %s", q, want)
		}
		return q
	}
	b.old()
	if q := ways("password"); q.Title != "Add eve0 as an admin?" || q.Need != "" {
		t.Fatalf("%+v", q)
	}

	// a PIN: the way until now is asked for it once
	if g := b.asksWith("pin", "12a4"); g.code != 400 {
		t.Fatal(g.code, g.body)
	}
	if g := b.asksWith("pin", "2580"); g.code != 403 {
		t.Fatal(g.code, g.body)
	}
	ways("password")
	b.proves(200, "password", goodPass)
	for _, p := range []string{"", "123", "123456789", "12 4"} {
		if g := b.asksWith("pin", p); g.code != 400 {
			t.Fatal(p, g.code)
		}
	}
	if g := b.asksWith("pin", "2580"); g.code != 200 || !strings.Contains(g.body, `"asking":{"way":"pin"`) || strings.Contains(g.body, "2580") {
		t.Fatal(g.code, g.body)
	}
	var kept string
	_ = h.a.st.db.QueryRow(`SELECT pin FROM asking WHERE user_id=?`, ben.ID).Scan(&kept)
	if !strings.HasPrefix(kept, "$2") {
		t.Fatal("it is kept as", kept)
	}
	b.old()
	if q := ways("pin password"); q.Need != "pin" {
		t.Fatalf("%+v", q)
	}
	b.proves(200, "pin", "2580")
	b.want(200, "POST", netURL+"/api/users", eve(1))

	// it signs nobody in, and opens nothing without a session
	x := h.browser("203.0.113.77")
	if g := x.try(netURL, "ben", "2580", ""); g.code != 401 {
		t.Fatal(g.code)
	}
	x.proves(401, "pin", "2580")

	// a few tries, many at once are no more, and then another way
	b.old()
	got := make(chan got)
	for i := range 12 {
		go func() {
			got <- b.send("POST", netURL+"/api/app/confirm", map[string]string{"pin": fmt.Sprint(1000 + i)})
		}()
	}
	for range 12 {
		if g := <-got; g.code != 403 {
			t.Error(g.code, g.body)
		}
	}
	ways("password")
	b.proves(403, "pin", "2580")
	b.proves(200, "password", goodPass)
	b.old()
	ways("pin password")
	b.proves(200, "pin", "2580")

	// OK only, which is asked for with the PIN once and then holds for one call each
	b.old()
	if g := b.asksWith("ok", ""); g.code != 403 || !strings.Contains(g.body, `"need":"pin"`) || !strings.Contains(g.body, "lock you out") {
		t.Fatal(g.code, g.body)
	}
	b.proves(200, "pin", "2580")
	if g := b.asksWith("ok", ""); g.code != 200 {
		t.Fatal(g.code, g.body)
	}
	b.old()
	q := b.asked("ok", "POST", "/api/users", eve(2))
	b.asked("ok", "POST", "/api/users", eve(3), okHeader, q.OK)
	q = b.asked("ok", "POST", "/api/users", eve(2))
	if g := b.send("POST", netURL+"/api/users", eve(2), okHeader, q.OK); g.code != 200 {
		t.Fatal(g.code, g.body)
	}
	b.asked("ok", "POST", "/api/users", eve(3))
	b.asked("ok", "PUT", "/api/signin/asking", map[string]string{"way": "password"})

	// one's own new password keeps the choice, someone else's reset ends it
	b.want(200, "POST", netURL+"/api/password", map[string]string{"current": goodPass, "new": goodPass + "2"})
	if u, _ := h.a.loadUser(ben.ID); h.a.asksBy(u) != "ok" {
		t.Fatal(h.a.asksBy(u))
	}
	c := h.browser("203.0.113.12").login(netURL, "eve1")
	c.want(200, "PATCH", fmt.Sprintf("%s/api/users/%d", netURL, ben.ID), map[string]any{"password": goodPass})
	if u, _ := h.a.loadUser(ben.ID); h.a.asksBy(u) != "password" {
		t.Fatal(h.a.asksBy(u))
	}
}

// The authenticator goes on and off in the way someone chose, without their password.
func TestAskingAuthenticator(t *testing.T) {
	h := newHostEnv(t, "Music")
	h.user("ben", true)
	b := h.browser("203.0.113.9").login(netURL, "ben")
	if g := b.asksWith("pin", "2580"); g.code != 200 {
		t.Fatal(g.body)
	}
	if g := b.asksWith("code", ""); g.code != 409 {
		t.Fatal("without an app:", g.code)
	}
	b.want(200, "POST", netURL+"/api/2fa/start", nil)
	b.old()
	b.asked("password", "POST", "/api/2fa/enable", map[string]string{"code": "123456"})
	b.want(401, "POST", netURL+"/api/2fa/enable", map[string]string{"code": "123456", "password": "a wrong one"})
	b.proves(200, "pin", "2580")
	b.want(400, "POST", netURL+"/api/2fa/enable", map[string]string{"code": "123"}) // only the code is wrong now
	(&withEnv{hostEnv: h}).twoFactor(mustLoad(t, h.a, "ben"))
	b.old()
	b.asked("password", "POST", "/api/2fa/disable", map[string]string{"code": "aaaaabbbbb"})
	b.proves(200, "code", "cccccddddd")
	b.want(200, "POST", netURL+"/api/2fa/disable", map[string]string{"code": "aaaaabbbbb"})
}

func mustLoad(t *testing.T, a *App, name string) *User {
	t.Helper()
	u, err := a.userByName(name)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// An admin may want more of people who aren't admins, and never less than they chose.
func TestAskingLeast(t *testing.T) {
	h := newHostEnv(t, "Music")
	h.user("ben", true)
	h.user("ann", false, "Music")
	b := h.browser("203.0.113.9").login(netURL, "ben")
	ann := h.browser("203.0.113.10").login(netURL, "ann")
	by := func(want string) {
		t.Helper()
		if got := h.a.asksBy(mustLoad(t, h.a, "ann")); got != want {
			t.Fatalf("ann is asked by %q, want %q", got, want)
		}
	}
	least := func(v string) {
		t.Helper()
		b.want(200, "PUT", netURL+"/api/signin/rules", map[string]any{"asking": v})
	}
	ann.want(403, "PUT", netURL+"/api/signin/rules", map[string]any{"asking": ""})
	b.want(400, "PUT", netURL+"/api/signin/rules", map[string]any{"asking": "ok"})
	if g := ann.asksWith("ok", ""); g.code != 200 {
		t.Fatal(g.body)
	}
	by("ok")
	least("pin")
	by("password")
	if g := ann.asksWith("ok", ""); g.code != 409 {
		t.Fatal(g.code)
	}
	if g := ann.asksWith("pin", "2580"); g.code != 200 {
		t.Fatal(g.body)
	}
	by("pin")
	least("proof")
	by("password")
	ann.old()
	ann.asked("password", "DELETE", "/api/signin/recovery", nil)
	ann.proves(403, "pin", "2580")
	ann.proves(200, "password", goodPass)
	b.proves(200, "password", goodPass)
	least("") // back to what she chose, not to less
	by("pin")
	b.login(netURL, "ben")
	if g := b.asksWith("ok", ""); g.code != 200 { // admins could change the rule anyway
		t.Fatal(g.body)
	}
}

// Google in one click, in a window of its own.
func TestAskingGoogle(t *testing.T) {
	e := newWithEnv(t)
	e.user("ben", true)
	b := e.browser("203.0.113.9").login(netURL, "ben")
	e.link(b, "google", "ben-g")
	user := map[string]any{"username": "eve", "password": goodPass}
	b.old()
	if q := b.asked("password", "POST", "/api/users", user); q.Need != "google" || strings.Join(q.Ways, " ") != "google password" {
		t.Fatalf("%+v", q)
	}
	pop := func(sub string) got {
		t.Helper()
		var out struct{ URL string }
		b.want(200, "POST", netURL+"/api/signin/start", map[string]any{"provider": "google", "for": "confirm", "popup": true}).into(t, &out)
		if strings.Contains(out.URL, "max_age") || !strings.Contains(out.URL, "prompt=select_account") {
			t.Fatal(out.URL)
		}
		to, q := e.i.Say("google", out.URL, sub, nil)
		return b.back("google", to, q)
	}
	if g := pop("someone-else"); g.code != 200 || !strings.Contains(g.body, "isn&#39;t the Google account") {
		t.Fatal(g.code, g.body)
	}
	b.asked("password", "POST", "/api/app/confirm", map[string]string{})
	if g := pop("ben-g"); g.code != 200 || !strings.Contains(g.body, "<h1>Confirmed</h1>") || g.h.Get("Set-Cookie") != "" {
		t.Fatal(g.code, g.body)
	}
	b.proves(200, "", "") // what the page that waits asks
	b.want(200, "POST", netURL+"/api/users", user)

	// Google can't send anyone back to the address at home, so there it is the password
	home := e.browser("192.168.5.7").login(homeURL, "ben")
	home.old()
	if g := home.want(http.StatusForbidden, "POST", homeURL+"/api/users", map[string]any{"username": "dan", "password": goodPass}); !strings.Contains(g.body, `"ways":["password"]`) {
		t.Fatal(g.body)
	}
	// what someone chose comes first
	b.proves(200, "password", goodPass)
	if g := b.asksWith("password", ""); g.code != 200 {
		t.Fatal(g.body)
	}
	b.old()
	if q := b.asked("password", "POST", "/api/users", user); q.Need != "" || q.Ways[0] != "password" {
		t.Fatalf("%+v", q)
	}
}
