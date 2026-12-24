package broker_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"burrow/internal/broker"
	"burrow/internal/broker/brokertest"
)

func TestSendToACode(t *testing.T) {
	s := brokertest.NewTest(t, func(c *broker.Config) { c.Limits.VisitorConns = 2; c.Limits.MonthlyRelay = 1 << 40 })
	d, _ := first(t, s, "ann@example.test")
	bob, _ := first(t, s, "bob@example.test")
	h1, h2 := strings.Repeat("a1", 16), strings.Repeat("b2", 16)
	tell := func(by *dev, hs ...string) reply {
		return by.call("PUT", "/v1/receives", map[string]any{"handles": hs})
	}
	post := func(path, body string) (reply, http.Header) {
		t.Helper()
		res, err := http.Post(s.URL+path, "", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return reply{res.StatusCode, b}, res.Header
	}
	nobody := func(h string) {
		t.Helper()
		r, _ := post("/send/"+h+"/x", "hi")
		r.want(t, 404, "nobody")
	}
	tell(d, h1).want(t, 409, "no_tunnel")
	nobody(h1)

	hold := make(chan struct{})
	busy := make(chan struct{}, 8)
	device := func(name string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			if string(b) == "wait" {
				busy <- struct{}{}
				<-hold
			}
			w.Header().Set("Set-Cookie", "a=b")
			w.Header().Set("X-Burrow-Code-State", "expired")
			_, _ = io.WriteString(w, name+" "+r.URL.Path+" "+r.Header.Get("Cookie")+string(b))
		})
	}
	sess, _ := d.dialTunnel()
	serve(sess, device("ann"), nil)
	tell(d, h1).want(t, 200, "")
	r, hd := post("/send/"+h1+"/x", "hi")
	if string(r.body) != "ann /send/"+h1+"/x hi" || hd.Get("X-Burrow-Relay") != "1" || hd.Get("X-Burrow-Code-State") != "expired" || hd.Get("Set-Cookie") != "" || hd.Get("Content-Security-Policy") == "" {
		t.Fatal(string(r.body), hd)
	}
	var me struct{ Relay struct{ Used int64 } }
	if d.call("GET", "/v1/me", nil).into(t, &me); me.Relay.Used == 0 {
		t.Fatal("it isn't counted")
	}
	for _, p := range []string{"/check", "/put", "/pack", "/..%2f..%2fapi%2fd"} {
		if r, _ := post("/send/"+h1+p, "hi"); r.status != 404 {
			t.Error(p, r.status)
		}
	}
	nobody(h2)

	// someone who has seen the handle can't have it lead to them
	bs, _ := bob.dialTunnel()
	serve(bs, device("bob"), nil)
	tell(bob, h1, h2).want(t, 200, "")
	if r, _ := post("/send/"+h1+"/x", ""); !strings.HasPrefix(string(r.body), "ann") {
		t.Fatal(string(r.body))
	}
	tell(bob, "zz").want(t, 404, "not_found")
	tell(bob, make([]string, 201)...).want(t, 400, "too_many")

	// one address has only so many places
	done := make(chan struct{}, 2)
	for range 2 {
		go func() { _, _ = http.Post(s.URL+"/send/"+h1+"/x", "", strings.NewReader("wait")); done <- struct{}{} }()
		<-busy
	}
	if r, _ := post("/send/"+h1+"/x", ""); r.status != 429 {
		t.Fatal(r.status)
	}
	close(hold)
	<-done
	<-done

	// it keeps leading there over a new tunnel, and ends with it
	sess2, _ := d.dialTunnel()
	serve(sess2, device("ann again"), nil)
	eventually(t, "the new tunnel", func() bool {
		r, _ := post("/send/"+h1+"/x", "")
		return strings.HasPrefix(string(r.body), "ann again")
	})
	tell(d).want(t, 200, "")
	nobody(h1)
	tell(d, h1).want(t, 200, "")
	_ = sess2.Close()
	eventually(t, "it is gone", func() bool { r, _ := post("/send/"+h1+"/x", ""); return r.status == 404 })
}

// A code leads to the device that named it first, also while that one is off: others who
// have the code can work out its handle.
func TestCodeKeepsItsDevice(t *testing.T) {
	s := brokertest.NewTest(t)
	ann, _ := first(t, s, "ann@example.test")
	bob, _ := first(t, s, "bob@example.test")
	h := strings.Repeat("a1", 16)
	tell := func(by *dev) {
		t.Helper()
		by.call("PUT", "/v1/receives", map[string]any{"handles": []string{h}}).want(t, 200, "")
	}
	post := func() string {
		res, err := http.Post(s.URL+"/send/"+h+"/x", "", strings.NewReader("hi"))
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return string(b)
	}
	say := func(name string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, name) })
	}
	as, _ := ann.dialTunnel()
	serve(as, say("ann"), nil)
	bs, _ := bob.dialTunnel()
	serve(bs, say("bob"), nil)
	tell(ann)
	_ = as.Close()
	eventually(t, "ann is off", func() bool { return strings.Contains(post(), "nobody") })
	tell(bob)
	if got := post(); !strings.Contains(got, "nobody") {
		t.Fatal("it leads to someone else: " + got)
	}
	as, _ = ann.dialTunnel()
	serve(as, say("ann"), nil)
	tell(ann)
	if got := post(); got != "ann" {
		t.Fatal(got)
	}
}

// What the device won't take isn't passed on, and doesn't use up the account's traffic.
func TestSendRefusedIsCheap(t *testing.T) {
	s := brokertest.NewTest(t, func(c *broker.Config) { c.Limits.MonthlyRelay = 1 << 40 })
	d, _ := first(t, s, "ann@example.test")
	h := strings.Repeat("a1", 16)
	good, bad := strings.Repeat("1", 16), strings.Repeat("0", 16)
	ended := false
	asked := 0
	sess, _ := d.dialTunnel()
	serve(sess, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		if ended {
			w.Header().Set("X-Burrow-Code-State", "revoked")
			w.WriteHeader(410)
			return
		}
		if r.Header.Get("X-Burrow-Session") == strings.Repeat("31", 16) {
			n, _ := io.Copy(io.Discard, r.Body)
			_, _ = io.WriteString(w, strings.Repeat("ok", int(min(n>>20, 1))))
			return
		}
		w.WriteHeader(401)
	}), nil)
	tell := func() { d.call("PUT", "/v1/receives", map[string]any{"handles": []string{h}}).want(t, 200, "") }
	tell()
	post := func(session string) (int, string) {
		t.Helper()
		size := 4 << 20
		if session != good || ended { // small enough for the server to read what it refuses, so the answer always gets here
			size = 200 << 10
		}
		res, err := http.Post(s.URL+"/send/"+h+"/x", "", strings.NewReader("\x01"+session+strings.Repeat("x", size)))
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b) + res.Header.Get("X-Burrow-Code-State")
	}
	used := func() int64 {
		var me struct{ Relay struct{ Used int64 } }
		d.call("GET", "/v1/me", nil).into(t, &me)
		return me.Relay.Used
	}
	for range 20 {
		if code, _ := post(bad); code != 401 {
			t.Fatal(code)
		}
	}
	if n := used(); n == 0 || n > 40<<10 {
		t.Fatal("20 refused requests cost", n)
	}
	if code, b := post(good); code != 200 || b != "ok" {
		t.Fatal(code, b)
	}
	if n := used(); n < 3<<20 { // the last bit may not be counted yet
		t.Fatal("what goes through has to count", n)
	}
	ended = true
	was := asked
	for range 20 {
		if code, b := post(good); code != 410 || !strings.HasSuffix(b, "revoked") {
			t.Fatal(code, b)
		}
	}
	if asked != was+1 {
		t.Fatal("the device was asked", asked-was, "times about a code that ended")
	}
	if res, err := http.Get(s.URL + "/send/" + h); err != nil || res.StatusCode != 410 || res.Header.Get("X-Burrow-Code-State") != "revoked" {
		t.Fatal(err, res.StatusCode)
	}
	ended = false
	tell() // turned on again
	if code, _ := post(good); code != 200 {
		t.Fatal(code)
	}
	slow := false
	for range 200 {
		code, _ := post(bad)
		slow = slow || code == 429
	}
	if !slow {
		t.Fatal("no end to refused requests")
	}
}
