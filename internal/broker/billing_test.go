package broker_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"burrow/internal/broker"
	"burrow/internal/broker/brokertest"
)

// fakeStripe answers the few calls the server makes.
type fakeStripe struct {
	*httptest.Server
	mu    sync.Mutex
	subs  map[string]map[string]any
	last  url.Values // the last checkout
	calls []string
	down  bool
}

func newStripe(t *testing.T) *fakeStripe {
	f := &fakeStripe{subs: map[string]map[string]any{}}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.down || r.Header.Get("Authorization") != "Bearer sk_test" {
			w.WriteHeader(500)
			return
		}
		_ = r.ParseForm()
		f.calls = append(f.calls, r.Method+" "+r.URL.Path)
		out := any(map[string]any{})
		id := strings.TrimPrefix(r.URL.Path, "/v1/subscriptions/")
		switch {
		case r.URL.Path == "/v1/customers":
			out = map[string]any{"id": "cus_1"}
		case r.URL.Path == "/v1/checkout/sessions":
			f.last = r.PostForm
			out = map[string]any{"id": "cs_1", "url": "https://checkout.stripe.com/c/1"}
		case r.URL.Path == "/v1/billing_portal/sessions":
			out = map[string]any{"url": "https://billing.stripe.com/p/1"}
		case r.URL.Path == "/v1/subscriptions":
			list := []any{}
			for _, s := range f.subs {
				if s["status"] != "canceled" {
					list = append(list, s)
				}
			}
			out = map[string]any{"data": list}
		case f.subs[id] != nil:
			if r.Method == "DELETE" {
				f.subs[id]["status"] = "canceled"
			}
			out = f.subs[id]
		case strings.HasSuffix(r.URL.Path, "/expire"):
		default:
			w.WriteHeader(404)
			out = map[string]any{"error": map[string]string{"code": "resource_missing"}}
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeStripe) sub(id, status string, end int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.subs[id] = map[string]any{"id": id, "status": status, "customer": "cus_1", "items": map[string]any{"data": []any{map[string]any{"current_period_end": end}}}}
}

func (f *fakeStripe) config(c *broker.Config) {
	c.Stripe = &broker.Stripe{Key: "sk_test", WebhookSecret: "whsec", PriceMonthly: "price_m", PriceYearly: "price_y", API: f.URL}
}

func webhook(t *testing.T, s *brokertest.Server, id, typ, sub string, age time.Duration, secret string) reply {
	t.Helper()
	body := fmt.Sprintf(`{"id":%q,"type":%q,"data":{"object":{"id":%q}}}`, id, typ, sub)
	ts := fmt.Sprint(time.Now().Add(-age).Unix())
	h := hmac.New(sha256.New, []byte(secret))
	h.Write([]byte(ts + "." + body))
	req, _ := http.NewRequest("POST", s.URL+"/v1/stripe/webhook", strings.NewReader(body))
	req.Header.Set("Stripe-Signature", "t="+ts+",v1=00,v1="+hex.EncodeToString(h.Sum(nil))+",v0=1")
	return do(t, req)
}

type planOf struct {
	State string
	Until int64
}

func plan(t *testing.T, d *dev) planOf {
	t.Helper()
	var me struct{ Plan planOf }
	d.call("GET", "/v1/me", nil).into(t, &me)
	return me.Plan
}

func TestBilling(t *testing.T) {
	f := newStripe(t)
	s := brokertest.NewTest(t, f.config)
	d, _ := first(t, s, "ann@example.test")
	if p := plan(t, d); p.State != "trial" || p.Until < time.Now().Add(29*24*time.Hour).Unix() {
		t.Fatalf("%+v", p)
	}
	d.call("POST", "/v1/billing/portal", nil).want(t, 409, "no_plan")
	var u struct{ URL string }
	d.call("POST", "/v1/billing/checkout", map[string]string{"interval": "year"}).into(t, &u)
	if u.URL != "https://checkout.stripe.com/c/1" || f.last.Get("line_items[0][price]") != "price_y" || f.last.Get("client_reference_id") != d.acct ||
		f.last.Get("subscription_data[trial_end]") == "" || f.last.Get("customer") != "cus_1" {
		t.Fatal(u, f.last)
	}
	n := len(f.calls)
	d.call("POST", "/v1/billing/checkout", map[string]string{"interval": "year"}).into(t, &u)
	if len(f.calls) != n {
		t.Fatal("a second click opened a second checkout")
	}

	end := time.Now().Add(30 * 24 * time.Hour).Unix()
	f.sub("sub_1", "active", end)
	webhook(t, s, "evt_0", "customer.subscription.created", "sub_1", 0, "wrong").want(t, 400, "bad_signature")
	webhook(t, s, "evt_0", "customer.subscription.created", "sub_1", time.Hour, "whsec").want(t, 400, "bad_signature")
	if p := plan(t, d); p.State != "trial" {
		t.Fatal("a forged webhook changed the plan")
	}
	ev, _ := d.events()
	f.mu.Lock()
	f.down = true
	f.mu.Unlock()
	if r := webhook(t, s, "evt_1", "customer.subscription.created", "sub_1", 0, "whsec"); r.status < 500 {
		t.Fatal("Stripe won't send this again", r.status)
	}
	f.mu.Lock()
	f.down = false
	f.mu.Unlock()
	if r := webhook(t, s, "evt_1", "customer.subscription.created", "sub_1", 0, "whsec"); r.status != 200 {
		t.Fatalf("%s", r.body)
	}
	expect(t, ev, "plan")
	if p := plan(t, d); p.State != "active" || p.Until != end {
		t.Fatalf("%+v", p)
	}
	d.call("POST", "/v1/billing/checkout", nil).want(t, 409, "has_plan")
	n = len(f.calls)
	webhook(t, s, "evt_1", "customer.subscription.created", "sub_1", 0, "whsec")
	if len(f.calls) != n {
		t.Fatal("the same event was handled twice")
	}

	// the free month is long over, and a payment fails
	sqlExec(t, s, `UPDATE accounts SET trial_end=1000`)
	f.sub("sub_1", "past_due", end)
	webhook(t, s, "evt_2", "customer.subscription.updated", "sub_1", 0, "whsec")
	p := plan(t, d)
	if p.State != "past_due" || p.Until < time.Now().Add(6*24*time.Hour).Unix() || p.Until > time.Now().Add(8*24*time.Hour).Unix() {
		t.Fatalf("%+v", p)
	}
	webhook(t, s, "evt_3", "customer.subscription.updated", "sub_1", 0, "whsec") // another reminder doesn't restart the week
	if again := plan(t, d); again != p {
		t.Fatalf("%+v", again)
	}

	// traffic runs until the plan ends, and home use goes on after it
	_, roots := brokertest.Cert(t, host(t, d))
	sess, rep := d.dialTunnel()
	if rep.status != 101 {
		t.Fatalf("%s", rep.body)
	}
	serve(sess, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "ok") }), nil)
	relay := func() reply {
		req, _ := http.NewRequest("POST", s.URL+"/r/"+d.ID()+"/api/d", nil)
		d.SignRequest(req, nil, true)
		return do(t, req)
	}
	if r := relay(); r.status != 200 {
		t.Fatalf("%s", r.body)
	}
	f.sub("sub_1", "canceled", end)
	webhook(t, s, "evt_4", "customer.subscription.deleted", "sub_1", 0, "whsec")
	expect(t, ev, "plan")
	select {
	case <-sess.CloseChan():
	case <-time.After(5 * time.Second):
		t.Fatal("the tunnel outlived the plan")
	}
	relay().want(t, 402, "plan_ended")
	_, rep = d.dialTunnel()
	rep.want(t, 402, "plan_ended")
	if c, err := visitor(s, host(t, d), tlsRoots(roots)); err == nil {
		c.Close()
		t.Fatal("a share hostname outlived the plan")
	}
	if r := d.call("GET", "/v1/devices", nil); r.status != 200 {
		t.Fatalf("%s", r.body)
	}
	nas := d.add("nas", false, "ann@example.test")
	expect(t, ev, "roster")
	if r := nas.call("PUT", "/v1/presence", map[string]any{"epoch": 1, "sealed": []byte("x")}); r.status != 200 {
		t.Fatalf("%s", r.body)
	}
	expect(t, ev, "presence")

	// an account with a bill isn't deleted until the bill stops
	f.sub("sub_2", "active", end)
	webhook(t, s, "evt_5", "customer.subscription.created", "sub_2", 0, "whsec")
	d.signIn("ann@example.test")
	f.mu.Lock()
	f.down = true
	f.mu.Unlock()
	d.call("DELETE", "/v1/account", nil).want(t, 502, "billing_down")
	f.mu.Lock()
	f.down = false
	f.mu.Unlock()
	if r := d.call("DELETE", "/v1/account", nil); r.status != 200 {
		t.Fatalf("%s", r.body)
	}
	if f.subs["sub_2"]["status"] != "canceled" {
		t.Fatal("still paying for an account that is gone")
	}
	d.call("GET", "/v1/roster", nil).want(t, 401, "unknown_device")
}

func TestTrialEnds(t *testing.T) {
	f := newStripe(t)
	s := brokertest.NewTest(t, f.config)
	d, _ := first(t, s, "ann@example.test")
	sqlExec(t, s, `UPDATE accounts SET trial_end=?`, time.Now().Unix()-5)
	if p := plan(t, d); p.State != "ended" {
		t.Fatalf("%+v", p)
	}
	_, rep := d.dialTunnel()
	rep.want(t, 402, "plan_ended")
}

func TestSelfHostedHasNoBilling(t *testing.T) {
	s := brokertest.NewTest(t)
	d, _ := first(t, s, "ann@example.test")
	d.call("POST", "/v1/billing/checkout", nil).want(t, 404, "no_billing")
	d.call("POST", "/v1/billing/portal", nil).want(t, 404, "no_billing")
	req, _ := http.NewRequest("POST", s.URL+"/v1/stripe/webhook", strings.NewReader("{}"))
	do(t, req).want(t, 404, "not_found")
}

func TestAccountPage(t *testing.T) {
	f := newStripe(t)
	s := brokertest.NewTest(t, f.config)
	b := brokertest.Browser()
	get := func(path string) (int, string, string) {
		res, err := b.Get(s.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		p, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(p), res.Header.Get("Location")
	}
	post := func(path string, v url.Values) (int, string, string) {
		res, err := b.PostForm(s.URL+path, v)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		p, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(p), res.Header.Get("Location")
	}
	if c, _, _ := get("/signin/dev?as=ann@example.test"); c != 404 {
		t.Fatal("the website made an account", c)
	}
	d, _ := first(t, s, "ann@example.test")
	if c, _, to := get("/signin/dev?as=ann@example.test"); c != 303 || to != "/account" {
		t.Fatal(c, to)
	}
	c, page, _ := get("/account")
	if c != 200 || !strings.Contains(page, "ann@example.test") || !strings.Contains(page, "Windows PC") {
		t.Fatal(c, page)
	}
	csrf := between(page, `name="csrf" value="`, `"`)
	if c, _, _ := post("/account/delete", url.Values{"confirm": {"ann@example.test"}}); c != 403 {
		t.Fatal("deleted without the form's token", c)
	}
	if c, _, to := post("/account/checkout", url.Values{"csrf": {csrf}, "period": {"month"}}); c != 303 || to != "https://checkout.stripe.com/c/1" {
		t.Fatal(c, to)
	}
	if c, _, to := post("/account/portal", url.Values{"csrf": {csrf}}); c != 303 || to != "https://billing.stripe.com/p/1" {
		t.Fatal(c, to)
	}
	if c, _, _ := post("/account/delete", url.Values{"csrf": {csrf}, "confirm": {"bob@example.test"}}); c != 400 {
		t.Fatal(c)
	}
	sqlExec(t, s, `UPDATE web_sessions SET created=created-700`)
	if c, _, _ := post("/account/delete", url.Values{"csrf": {csrf}, "confirm": {"ann@example.test"}}); c != 403 {
		t.Fatal("an old sign-in deleted the account", c)
	}
	sqlExec(t, s, `UPDATE web_sessions SET created=created+700`)
	if c, p, _ := post("/account/delete", url.Values{"csrf": {csrf}, "confirm": {" Ann@example.test "}}); c != 200 {
		t.Fatal(c, p)
	}
	d.call("GET", "/v1/roster", nil).want(t, 401, "unknown_device")
	if _, page, _ := get("/account"); strings.Contains(page, "ann@example.test") {
		t.Fatal("still signed in")
	}
}
