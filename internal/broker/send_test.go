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
