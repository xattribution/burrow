package broker

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

// Sign-in with Google and Apple: the authorization code flow, and checking the ID
// token that comes back. The person's identity is (issuer, subject). The email is
// only shown: it can change hands, and the same address at two providers can be
// two people.

// who is a person as the provider vouches for them.
type who struct {
	Iss, Sub, Provider, Email string
	hash                      string // of the password, for a login
	auth                      int64  // when they last proved it to the provider, 0 if it didn't say
}

const (
	oidcLeeway = 2 * time.Minute
	keysFresh  = time.Hour
	keysStale  = 24 * time.Hour // how long old keys do if the provider can't be reached
	keysRetry  = time.Minute
)

type provider struct {
	Provider
	http *http.Client
	now  func() time.Time

	mu      sync.Mutex
	keys    map[string]crypto.PublicKey
	fetched time.Time
	tried   time.Time
}

func (p *provider) authURL(redirect, state, nonce, challenge string) string {
	q := url.Values{
		"response_type": {"code"}, "client_id": {p.ClientID}, "redirect_uri": {redirect},
		"scope": {p.Scope}, "state": {state}, "nonce": {nonce},
	}
	if p.PKCE {
		q.Set("code_challenge", challenge)
		q.Set("code_challenge_method", "S256")
	}
	if p.FormPost {
		q.Set("response_mode", "form_post")
	} else {
		q.Set("prompt", "select_account")
	}
	return p.AuthURL + "?" + q.Encode()
}

var errClient = errors.New("the provider doesn't know this client or its secret")

// exchange trades the code for an ID token and checks it.
func (p *provider) exchange(ctx context.Context, code, redirect, verifier, nonce string) (*who, error) {
	secret := p.ClientSecret
	if p.AppleKey != nil {
		var err error
		if secret, err = p.appleSecret(); err != nil {
			return nil, err
		}
	}
	form := url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {redirect},
		"client_id": {p.ClientID}, "client_secret": {secret},
	}
	if p.PKCE {
		form.Set("code_verifier", verifier)
	}
	req, err := http.NewRequestWithContext(ctx, "POST", p.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	res, err := p.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var out struct {
		IDToken string `json:"id_token"`
		Error   string `json:"error"`
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if json.Unmarshal(b, &out) == nil && out.Error == "invalid_client" {
		return nil, fmt.Errorf("%s: %w", p.ID, errClient)
	}
	if err := json.Unmarshal(b, &out); err != nil || res.StatusCode != 200 || out.IDToken == "" {
		return nil, fmt.Errorf("%s answered %d %.60q to the code", p.ID, res.StatusCode, out.Error)
	}
	c, err := p.verify(ctx, out.IDToken)
	if err != nil {
		return nil, err
	}
	if nonce == "" || subtle.ConstantTimeCompare([]byte(c.Nonce), []byte(nonce)) != 1 {
		return nil, errors.New("the ID token answers a different sign-in")
	}
	if c.Sub == "" || len(c.Sub) > 255 {
		return nil, errors.New("the ID token has no subject")
	}
	w := &who{Iss: p.Issuer, Sub: c.Sub, Provider: p.ID}
	if at, ok := c.AuthTime.(float64); ok && at > 0 && at < 1e12 {
		w.auth = int64(at)
	}
	if c.EmailVerified == true || c.EmailVerified == "true" { // Apple has sent both
		w.Email = c.Email
	}
	return w, nil
}

type claims struct {
	Iss           string          `json:"iss"`
	Sub           string          `json:"sub"`
	Aud           json.RawMessage `json:"aud"`
	Azp           string          `json:"azp"`
	Exp           float64         `json:"exp"`
	Iat           float64         `json:"iat"`
	Nonce         string          `json:"nonce"`
	AuthTime      any             `json:"auth_time"`
	Email         string          `json:"email"`
	EmailVerified any             `json:"email_verified"`
	Events        string          `json:"events"` // Apple's notifications
}

// verify checks a token's signature, issuer, audience and times.
func (p *provider) verify(ctx context.Context, token string) (*claims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, errors.New("not a signed token")
	}
	var raw [3][]byte
	for i, s := range parts {
		var err error
		if raw[i], err = base64.RawURLEncoding.DecodeString(s); err != nil {
			return nil, errors.New("not a signed token")
		}
	}
	var head struct {
		Alg  string   `json:"alg"`
		Kid  string   `json:"kid"`
		Crit []string `json:"crit"`
	}
	if err := json.Unmarshal(raw[0], &head); err != nil {
		return nil, errors.New("not a signed token")
	}
	if !slices.Contains(p.Algs, head.Alg) || len(head.Crit) > 0 {
		return nil, fmt.Errorf("signature algorithm %.20q isn't accepted", head.Alg)
	}
	key, err := p.key(ctx, head.Kid)
	if err != nil {
		return nil, err
	}
	if !checkSig(head.Alg, key, []byte(parts[0]+"."+parts[1]), raw[2]) {
		return nil, errors.New("the token's signature is wrong")
	}
	var c claims
	if err := json.Unmarshal(raw[1], &c); err != nil {
		return nil, errors.New("the token is unreadable")
	}
	if c.Iss != p.Issuer && !slices.Contains(p.Issuers, c.Iss) {
		return nil, errors.New("the token is from another issuer")
	}
	var aud []string
	if json.Unmarshal(c.Aud, &aud) != nil {
		var one string
		if json.Unmarshal(c.Aud, &one) != nil {
			return nil, errors.New("the token has no audience")
		}
		aud = []string{one}
	}
	if !slices.Contains(aud, p.ClientID) || (len(aud) > 1 && c.Azp != p.ClientID) {
		return nil, errors.New("the token is for another app")
	}
	now := p.now()
	if c.Exp <= 0 || now.After(time.Unix(int64(c.Exp), 0).Add(oidcLeeway)) {
		return nil, errors.New("the token has expired")
	}
	if now.Add(oidcLeeway).Before(time.Unix(int64(c.Iat), 0)) {
		return nil, errors.New("the token is from the future")
	}
	return &c, nil
}

// checkSig ties each algorithm to its own kind of key, so a token can't pick a
// weaker reading of the same key.
func checkSig(alg string, key crypto.PublicKey, msg, sig []byte) bool {
	h := sha256.Sum256(msg)
	switch alg {
	case "RS256":
		k, ok := key.(*rsa.PublicKey)
		return ok && rsa.VerifyPKCS1v15(k, crypto.SHA256, h[:], sig) == nil
	case "ES256":
		k, ok := key.(*ecdsa.PublicKey)
		return ok && len(sig) == 64 && ecdsa.Verify(k, h[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:]))
	}
	return false
}

// key finds a signing key. An unknown one means the provider rotated its keys, so
// they are fetched again, at most once a minute whatever people send.
func (p *provider) key(ctx context.Context, kid string) (crypto.PublicKey, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	k, ok := p.keys[kid]
	age := now.Sub(p.fetched)
	if ok && age < keysFresh {
		return k, nil
	}
	if now.Sub(p.tried) >= keysRetry {
		p.tried = now
		keys, err := p.fetchKeys(ctx)
		if err == nil {
			p.keys, p.fetched = keys, now
			if k, ok = keys[kid]; ok {
				return k, nil
			}
			return nil, errors.New("the token is signed with an unknown key")
		}
		if !ok || age > keysStale {
			return nil, fmt.Errorf("couldn't get %s's keys: %w", p.ID, err)
		}
	}
	if ok && age < keysStale {
		return k, nil
	}
	return nil, errors.New("the token is signed with an unknown key")
}

func (p *provider) fetchKeys(ctx context.Context) (map[string]crypto.PublicKey, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", p.JWKSURL, nil)
	if err != nil {
		return nil, err
	}
	res, err := p.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("status %d", res.StatusCode)
	}
	var set struct {
		Keys []struct{ Kty, Kid, Use, Alg, N, E, Crv, X, Y string } `json:"keys"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&set); err != nil {
		return nil, err
	}
	out := map[string]crypto.PublicKey{}
	b64 := base64.RawURLEncoding.DecodeString
	for _, k := range set.Keys {
		if k.Use != "" && k.Use != "sig" {
			continue
		}
		switch k.Kty {
		case "RSA":
			n, err1 := b64(k.N)
			e, err2 := b64(k.E)
			if err1 != nil || err2 != nil || len(n) < 256 || len(e) == 0 || len(e) > 4 {
				continue
			}
			out[k.Kid] = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
		case "EC":
			x, err1 := b64(k.X)
			y, err2 := b64(k.Y)
			if k.Crv != "P-256" || err1 != nil || err2 != nil || len(x) != 32 || len(y) != 32 {
				continue
			}
			pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), append(append([]byte{4}, x...), y...))
			if err != nil {
				continue
			}
			out[k.Kid] = pub
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no usable keys")
	}
	return out, nil
}

// appleSecret makes the token Apple takes as a client secret. It lives five
// minutes, so there is nothing long-lived to renew or leak.
func (p *provider) appleSecret() (string, error) {
	enc := func(v any) string {
		b, _ := json.Marshal(v)
		return base64.RawURLEncoding.EncodeToString(b)
	}
	now := p.now()
	msg := enc(map[string]string{"alg": "ES256", "kid": p.AppleKeyID}) + "." + enc(map[string]any{
		"iss": p.AppleTeam, "iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix(), "aud": p.Issuer, "sub": p.ClientID,
	})
	h := sha256.Sum256([]byte(msg))
	r, s, err := ecdsa.Sign(rand.Reader, p.AppleKey, h[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return msg + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

// ParseAppleKey reads the .p8 file Apple gives out for a sign-in key.
func ParseAppleKey(b []byte) (*ecdsa.PrivateKey, error) {
	bad := errors.New("that isn't the .p8 key file Apple gives out")
	block, _ := pem.Decode(b)
	if block == nil {
		return nil, bad
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, bad
	}
	ec, ok := k.(*ecdsa.PrivateKey)
	if !ok || ec.Curve != elliptic.P256() {
		return nil, bad
	}
	return ec, nil
}

// s256 is the PKCE challenge of a verifier (RFC 7636).
func s256(verifier string) string {
	h := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(h[:])
}
