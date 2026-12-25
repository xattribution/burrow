package broker_test

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"math/big"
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

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// issuer is a stand-in for Google and Apple.
type issuer struct {
	*httptest.Server
	t       *testing.T
	mu      sync.Mutex
	kid     string
	key     *rsa.PrivateKey
	apple   *ecdsa.PublicKey // checks the client secret when set
	ask     url.Values       // the last sign-in
	fetches int
	// what a test changes
	claims func(map[string]any)
	head   func(map[string]any)
	sign   func(msg string) []byte
}

func newIssuer(t *testing.T) *issuer {
	i := &issuer{t: t, kid: "k1"}
	i.key, _ = rsa.GenerateKey(rand.Reader, 2048)
	mux := http.NewServeMux()
	mux.HandleFunc("/keys", func(w http.ResponseWriter, r *http.Request) {
		i.mu.Lock()
		defer i.mu.Unlock()
		i.fetches++
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "use": "sig", "alg": "RS256", "kid": i.kid,
			"n": b64(i.key.N.Bytes()), "e": b64(big.NewInt(int64(i.key.E)).Bytes()),
		}}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		i.mu.Lock()
		defer i.mu.Unlock()
		_ = r.ParseForm()
		f := r.PostForm
		h := sha256.Sum256([]byte(f.Get("code_verifier")))
		ok := f.Get("code") == "good" && f.Get("redirect_uri") == i.ask.Get("redirect_uri") && f.Get("client_id") == "client" &&
			f.Get("grant_type") == "authorization_code"
		if i.apple != nil {
			ok = ok && i.appleSecret(f.Get("client_secret"))
		} else {
			ok = ok && f.Get("client_secret") == "secret" && b64(h[:]) == i.ask.Get("code_challenge")
		}
		if !ok {
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"id_token": i.token()})
	})
	i.Server = httptest.NewServer(mux)
	t.Cleanup(i.Close)
	return i
}

func (i *issuer) appleSecret(s string) bool {
	p := strings.Split(s, ".")
	if len(p) != 3 {
		return false
	}
	sig, _ := base64.RawURLEncoding.DecodeString(p[2])
	raw, _ := base64.RawURLEncoding.DecodeString(p[1])
	var c struct {
		Iss, Aud, Sub string
		Iat, Exp      int64
	}
	_ = json.Unmarshal(raw, &c)
	h := sha256.Sum256([]byte(p[0] + "." + p[1]))
	return len(sig) == 64 && ecdsa.Verify(i.apple, h[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) &&
		c.Iss == "TEAM" && c.Sub == "client" && c.Aud == i.URL && c.Exp-c.Iat <= 600 && c.Exp > time.Now().Unix()
}

func (i *issuer) token() string {
	c := map[string]any{
		"iss": i.URL, "sub": "person-1", "aud": "client", "nonce": i.ask.Get("nonce"), "email": "ann@example.test", "email_verified": true,
		"iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix(),
	}
	h := map[string]any{"alg": "RS256", "kid": i.kid}
	if i.claims != nil {
		i.claims(c)
	}
	if i.head != nil {
		i.head(h)
	}
	hb, _ := json.Marshal(h)
	cb, _ := json.Marshal(c)
	msg := b64(hb) + "." + b64(cb)
	if i.sign != nil {
		return msg + "." + b64(i.sign(msg))
	}
	return msg + "." + b64(i.rs256(i.key, msg))
}

func (i *issuer) rs256(k *rsa.PrivateKey, msg string) []byte {
	d := sha256.Sum256([]byte(msg))
	s, _ := rsa.SignPKCS1v15(rand.Reader, k, crypto.SHA256, d[:])
	return s
}

func (i *issuer) google() broker.Provider {
	return broker.Provider{ID: "google", Issuer: i.URL, AuthURL: i.URL + "/auth", TokenURL: i.URL + "/token", JWKSURL: i.URL + "/keys",
		ClientID: "client", ClientSecret: "secret", Scope: "openid email", Algs: []string{"RS256"}, PKCE: true}
}

// signIn goes from the app's address to the callback, and returns the callback's answer.
func (i *issuer) signIn(s *brokertest.Server, d *dev, b *http.Client, change func(url.Values)) *http.Response {
	i.t.Helper()
	res, err := b.Get(strings.Replace(d.signinURL(), "/signin?", "/signin/google?", 1))
	if err != nil {
		i.t.Fatal(err)
	}
	res.Body.Close()
	to, _ := url.Parse(res.Header.Get("Location"))
	if res.StatusCode != 303 || !strings.HasPrefix(to.String(), i.URL+"/auth?") {
		i.t.Fatal(res.StatusCode, to)
	}
	i.mu.Lock()
	i.ask = to.Query()
	i.mu.Unlock()
	q := url.Values{"code": {"good"}, "state": {to.Query().Get("state")}}
	if change != nil {
		change(q)
	}
	res, err = b.Get(s.URL + "/signin/google/callback?" + q.Encode())
	if err != nil {
		i.t.Fatal(err)
	}
	res.Body.Close()
	return res
}

func consented(res *http.Response) bool {
	return res.StatusCode == 303 && strings.HasPrefix(res.Header.Get("Location"), "/consent?")
}

func TestGoogleSignIn(t *testing.T) {
	i := newIssuer(t)
	s := brokertest.NewTest(t, func(c *broker.Config) { c.Providers = []broker.Provider{i.google()} })
	d := newDev(t, s, "windows")
	good := func() bool { return consented(i.signIn(s, d, brokertest.Browser(), nil)) }
	if !good() {
		t.Fatal("a proper sign-in failed")
	}
	if i.ask.Get("code_challenge_method") != "S256" || i.ask.Get("scope") != "openid email" || i.ask.Get("redirect_uri") != s.URL+"/signin/google/callback" {
		t.Fatal(i.ask)
	}

	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	set := func(k string, v any) func() {
		return func() { i.claims = func(c map[string]any) { c[k] = v } }
	}
	for name, tamper := range map[string]func(){
		"another issuer":  set("iss", "https://evil.test"),
		"another app":     set("aud", "someone-else"),
		"several apps":    set("aud", []string{"client", "someone-else"}),
		"no audience":     set("aud", nil),
		"expired":         set("exp", time.Now().Add(-time.Hour).Unix()),
		"never expires":   set("exp", nil),
		"from the future": set("iat", time.Now().Add(time.Hour).Unix()),
		"another nonce":   set("nonce", "x"),
		"no nonce":        set("nonce", ""),
		"nobody":          set("sub", ""),
		"another key":     func() { i.sign = func(m string) []byte { return i.rs256(other, m) } },
		"no signature":    func() { i.sign = func(string) []byte { return nil } },
		"alg none": func() {
			i.head = func(h map[string]any) { h["alg"] = "none" }
			i.sign = func(string) []byte { return nil }
		},
		"unknown kid":        func() { i.head = func(h map[string]any) { h["kid"] = "zzz" } },
		"critical extension": func() { i.head = func(h map[string]any) { h["crit"] = []string{"x"} } },
		"the public key as an HMAC secret": func() {
			i.head = func(h map[string]any) { h["alg"] = "HS256" }
			i.sign = func(m string) []byte {
				h := hmac.New(sha256.New, i.key.N.Bytes())
				h.Write([]byte(m))
				return h.Sum(nil)
			}
		},
	} {
		i.claims, i.head, i.sign = nil, nil, nil
		tamper()
		if res := i.signIn(s, d, brokertest.Browser(), nil); consented(res) || res.StatusCode < 400 {
			t.Errorf("%s: %d %s", name, res.StatusCode, res.Header.Get("Location"))
		}
	}
	i.claims, i.head, i.sign = nil, nil, nil
	set("aud", []string{"client"})()
	if !good() {
		t.Error("an audience list with one name failed")
	}
	i.claims = nil

	if consented(i.signIn(s, d, brokertest.Browser(), func(q url.Values) { q.Set("state", "x") })) {
		t.Error("any state goes")
	}
	if consented(i.signIn(s, d, brokertest.Browser(), func(q url.Values) { q.Set("code", "bad") })) {
		t.Error("a code the provider refused goes")
	}
	// the answer arrives in someone else's browser: they would be signed in to my account
	if consented(i.signIn(s, d, brokertest.Browser(), func(q url.Values) {
		res, _ := brokertest.Browser().Get(s.URL + "/signin/google/callback?" + q.Encode())
		res.Body.Close()
		if consented(res) {
			t.Error("another browser finished the sign-in")
		}
	})) {
		t.Error("a state worked after it was used")
	}
	// the person pressed cancel at Google
	res := i.signIn(s, d, brokertest.Browser(), func(q url.Values) { q.Del("code"); q.Set("error", "access_denied") })
	if to := res.Header.Get("Location"); !strings.HasPrefix(to, "http://127.0.0.1:5123/done?") || !strings.Contains(to, "error=access_denied") {
		t.Error(to)
	}
}

func TestKeyRotation(t *testing.T) {
	i := newIssuer(t)
	now := time.Now()
	var mu sync.Mutex
	clock := func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	s := brokertest.NewTest(t, func(c *broker.Config) { c.Providers = []broker.Provider{i.google()}; c.Now = clock })
	d := newDev(t, s, "windows")
	try := func() bool { return consented(i.signIn(s, d, brokertest.Browser(), nil)) }
	if !try() || !try() || i.fetches != 1 {
		t.Fatal("keys aren't cached", i.fetches)
	}
	i.mu.Lock()
	i.key, _ = rsa.GenerateKey(rand.Reader, 2048)
	i.kid = "k2"
	i.mu.Unlock()
	if try() || try() || i.fetches != 1 {
		t.Fatal("made to fetch keys again and again", i.fetches)
	}
	mu.Lock()
	now = now.Add(61 * time.Second)
	mu.Unlock()
	if !try() || i.fetches != 2 {
		t.Fatal("the new key wasn't picked up", i.fetches)
	}
}

func TestNoLinkingByEmail(t *testing.T) {
	i := newIssuer(t)
	s := brokertest.NewTest(t, func(c *broker.Config) { c.Providers = []broker.Provider{i.google()} })
	// the same address through another provider is another account
	d1 := newDev(t, s, "mac")
	a1 := d1.signIn("ann@example.test")
	// the consent page, by hand
	in := func(d *dev) redeemed {
		b := brokertest.Browser()
		res := i.signIn(s, d, b, nil)
		if !consented(res) {
			t.Fatal(res.StatusCode)
		}
		u, _ := url.Parse(agree(t, s, b, res.Header.Get("Location")))
		var r redeemed
		d.redeem(u.Query().Get("code")).into(t, &r)
		return r
	}
	a2 := in(newDev(t, s, "mac"))
	if a2.Account == a1.Account || a2.Email != "ann@example.test" || a2.Provider != "google" {
		t.Fatalf("%+v %+v", a1, a2)
	}
	// a changed address is still the same person, and an unverified one isn't shown
	i.claims = func(c map[string]any) { c["email"] = "new@example.test" }
	if a3 := in(newDev(t, s, "mac")); a3.Account != a2.Account || a3.Email != "new@example.test" {
		t.Fatalf("%+v", a3)
	}
	i.claims = func(c map[string]any) {
		c["email"] = "boss@example.test"
		c["email_verified"] = false
		c["sub"] = "person-2"
	}
	if a4 := in(newDev(t, s, "mac")); a4.Account == a2.Account || a4.Email != "" {
		t.Fatalf("%+v", a4)
	}
}

func agree(t *testing.T, s *brokertest.Server, b *http.Client, to string) string {
	t.Helper()
	res, err := b.Get(s.URL + to)
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(res.Body)
	res.Body.Close()
	res, err = b.PostForm(s.URL+to, url.Values{"csrf": {between(string(page), `name="csrf" value="`, `"`)}})
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res.Header.Get("Location")
}

func between(s, a, b string) string {
	_, s, _ = strings.Cut(s, a)
	s, _, _ = strings.Cut(s, b)
	return s
}

func TestAppleSignIn(t *testing.T) {
	i := newIssuer(t)
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	i.apple = &key.PublicKey
	p := broker.Apple("client", "TEAM", "KEY", key)
	p.Issuer, p.AuthURL, p.TokenURL, p.JWKSURL = i.URL, i.URL+"/auth", i.URL+"/token", i.URL+"/keys"
	s := brokertest.NewTest(t, func(c *broker.Config) { c.Providers = []broker.Provider{p} })
	d := newDev(t, s, "mac")
	b := brokertest.Browser()
	res, err := b.Get(strings.Replace(d.signinURL(), "/signin?", "/signin/apple?", 1))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	none := false
	for _, c := range res.Cookies() {
		if strings.HasSuffix(c.Name, "apple") {
			none = c.SameSite == http.SameSiteNoneMode && c.HttpOnly && c.MaxAge > 0 && c.MaxAge <= 600
		}
	}
	if !none {
		t.Fatal("the browser won't send the cookie with Apple's answer")
	}
	to, _ := url.Parse(res.Header.Get("Location"))
	i.ask = to.Query()
	if i.ask.Get("response_mode") != "form_post" {
		t.Fatal(i.ask)
	}
	form := url.Values{"code": {"good"}, "state": {i.ask.Get("state")}}
	if res, _ = b.Get(s.URL + "/signin/apple/callback?" + form.Encode()); consented(res) {
		t.Fatal("Apple's answer was taken from a link")
	}
	if res, err = b.PostForm(s.URL+"/signin/apple/callback", form); err != nil || !consented(res) {
		t.Fatal(err, res.StatusCode)
	}

	// Apple's notifications
	note := func(token string) int {
		b, _ := json.Marshal(map[string]string{"payload": token})
		req, _ := http.NewRequest("POST", s.URL+"/signin/apple/notify", strings.NewReader(string(b)))
		return do(t, req).status
	}
	i.claims = func(c map[string]any) { c["events"] = `{"type":"consent-revoked","sub":"person-1"}` }
	if c := note(i.token()); c != 200 {
		t.Fatal(c)
	}
	i.claims = func(c map[string]any) { c["aud"] = "x"; c["events"] = `{"type":"consent-revoked","sub":"person-1"}` }
	if c := note(i.token()); c != 400 {
		t.Fatal(c)
	}
}
