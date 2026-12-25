package brokertest

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"burrow/internal/broker"
)

// Issuer is a stand-in for Google and Apple. Like them it gives a code once, only for the
// redirect address, the client and the PKCE challenge the browser came with.
type Issuer struct {
	*httptest.Server
	t     testing.TB
	key   *rsa.PrivateKey
	mu    sync.Mutex
	codes map[string]given
	n     int
}

type given struct {
	ask    url.Values
	claims map[string]any
}

func NewIssuer(t testing.TB) *Issuer {
	i := &Issuer{t: t, codes: map[string]given{}}
	i.key, _ = rsa.GenerateKey(rand.Reader, 2048)
	enc := base64.RawURLEncoding.EncodeToString
	mux := http.NewServeMux()
	mux.HandleFunc("GET /keys", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "use": "sig", "alg": "RS256", "kid": "k1", "n": enc(i.key.N.Bytes()), "e": enc(big.NewInt(int64(i.key.E)).Bytes()),
		}}})
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		f := r.PostForm
		if f.Get("client_id") == "gclient" && f.Get("client_secret") != "secret" {
			w.WriteHeader(401)
			_, _ = w.Write([]byte(`{"error":"invalid_client"}`))
			return
		}
		i.mu.Lock()
		g, ok := i.codes[f.Get("code")]
		delete(i.codes, f.Get("code"))
		i.mu.Unlock()
		if ch := g.ask.Get("code_challenge"); ch != "" {
			h := sha256.Sum256([]byte(f.Get("code_verifier")))
			ok = ok && enc(h[:]) == ch && f.Get("client_secret") == "secret"
		}
		if !ok || f.Get("grant_type") != "authorization_code" || f.Get("redirect_uri") != g.ask.Get("redirect_uri") || f.Get("client_id") != g.ask.Get("client_id") {
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
			return
		}
		head, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": "k1"})
		body, _ := json.Marshal(g.claims)
		msg := enc(head) + "." + enc(body)
		h := sha256.Sum256([]byte(msg))
		sig, _ := rsa.SignPKCS1v15(rand.Reader, i.key, crypto.SHA256, h[:])
		_ = json.NewEncoder(w).Encode(map[string]string{"id_token": msg + "." + enc(sig)})
	})
	i.Server = httptest.NewServer(mux)
	t.Cleanup(i.Close)
	return i
}

// At points a provider's addresses here. Client is any ID; the secret is "secret".
func (i *Issuer) At(p broker.Provider) broker.Provider {
	p.Issuer, p.Issuers = i.URL+"/"+p.ID, nil
	p.AuthURL, p.TokenURL, p.JWKSURL = i.URL+"/auth", i.URL+"/token", i.URL+"/keys"
	return p
}

// Say is what the person's visit to the address the browser was sent to ends in: the
// values that go back to the redirect address. claims change or add to the usual ones; nil
// takes one away.
func (i *Issuer) Say(provider, authURL, sub string, claims map[string]any) (redirect string, back url.Values) {
	i.t.Helper()
	u, err := url.Parse(authURL)
	if err != nil || u.Path != "/auth" {
		i.t.Fatalf("not an address to sign in at: %q", authURL)
	}
	q := u.Query()
	c := map[string]any{
		"iss": i.URL + "/" + provider, "sub": sub, "aud": q.Get("client_id"), "nonce": q.Get("nonce"),
		"email": sub + "@example.test", "email_verified": true, "iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix(),
	}
	for k, v := range claims {
		if c[k] = v; v == nil {
			delete(c, k)
		}
	}
	i.mu.Lock()
	i.n++
	code := base64.RawURLEncoding.EncodeToString(big.NewInt(int64(1000 + i.n)).Bytes())
	i.codes[code] = given{q, c}
	i.mu.Unlock()
	return q.Get("redirect_uri"), url.Values{"code": {code}, "state": {q.Get("state")}}
}
