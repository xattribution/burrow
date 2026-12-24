package account

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Devices sign every request to the Connect server with their own key. There is no
// token to steal or leak in a log.
//
//	Authorization: Burrow <device id> <unix time> <nonce> <base64url signature>
//
// The signature covers method, host, path with query, time, nonce and the body's
// SHA-256 (or "stream" for bodies that aren't buffered, which carry their own
// encryption).

const (
	authScheme = "Burrow "
	AuthSkew   = 2 * time.Minute
	streamBody = "stream"
)

var ErrAuth = errors.New("request signature missing or wrong")

func authMsg(method, host, uri, ts, nonce, body string) []byte {
	return []byte(strings.Join([]string{method, strings.ToLower(host), uri, ts, nonce, body}, "\n"))
}

func bodyHash(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// SignRequest signs r. body is what will be sent; stream marks an unbuffered body.
func (i *Identity) SignRequest(r *http.Request, body []byte, stream bool) {
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	nonce := hex.EncodeToString(Random(12))
	bh := bodyHash(body)
	if stream {
		bh = streamBody
	}
	host := r.Host
	if host == "" {
		host = r.URL.Host
	}
	sig := i.SignMsg("request", authMsg(r.Method, host, r.URL.RequestURI(), ts, nonce, bh))
	r.Header.Set("Authorization", authScheme+strings.Join([]string{i.ID(), ts, nonce, base64.RawURLEncoding.EncodeToString(sig)}, " "))
}

// AuthHeader is a parsed Authorization header.
type AuthHeader struct {
	ID, TS, Nonce string
	Sig           []byte
}

func ParseAuth(r *http.Request) (AuthHeader, error) {
	s, ok := strings.CutPrefix(r.Header.Get("Authorization"), authScheme)
	f := strings.Fields(s)
	if !ok || len(f) != 4 || validID(f[0]) != nil || len(f[2]) != 24 {
		return AuthHeader{}, ErrAuth
	}
	sig, err := base64.RawURLEncoding.DecodeString(f[3])
	ts, terr := strconv.ParseInt(f[1], 10, 64)
	if err != nil || terr != nil {
		return AuthHeader{}, ErrAuth
	}
	if d := time.Since(time.Unix(ts, 0)); d > AuthSkew || d < -AuthSkew {
		return AuthHeader{}, fmt.Errorf("%w: this device's clock is off", ErrAuth)
	}
	return AuthHeader{ID: f[0], TS: f[1], Nonce: f[2], Sig: sig}, nil
}

// Check verifies the signature with the sender's keys. The caller must also refuse
// a nonce it has seen from this device within AuthSkew on either side.
func (h AuthHeader) Check(p Public, r *http.Request, body []byte, stream bool) error {
	bh := bodyHash(body)
	if stream {
		bh = streamBody
	}
	if p.ID() != h.ID || !p.Verify("request", authMsg(r.Method, r.Host, r.URL.RequestURI(), h.TS, h.Nonce, bh), h.Sig) {
		return ErrAuth
	}
	return nil
}
