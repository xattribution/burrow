package broker

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"time"
)

// Outside is sign-in with one provider for the program around this server, which keeps
// track of the flows itself: state, nonce, verifier and the browser they began in.
type Outside struct{ p *provider }

// Identity is a person as a provider vouches for them. (Issuer, Subject) is who they are;
// Email is only for show, and empty when the provider didn't check it.
type Identity struct {
	Issuer, Subject, Email string
	AuthTime               int64 // when they last proved it to the provider, 0 if it didn't say
}

func NewOutside(p Provider, client *http.Client) (*Outside, error) {
	if p.ClientID == "" || p.Issuer == "" || p.AuthURL == "" || p.TokenURL == "" || p.JWKSURL == "" || len(p.Algs) == 0 || p.ClientSecret == "" && p.AppleKey == nil {
		return nil, errors.New("not all of the values are there")
	}
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	c := *client // secrets go to the address they were meant for or nowhere
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Outside{&provider{Provider: p, http: &c, now: time.Now}}, nil
}

func (o *Outside) Issuer() string { return o.p.Issuer }

// FormPost: the answer comes as a POST from the provider's site, not as a link.
func (o *Outside) FormPost() bool { return o.p.FormPost }

// URL is where the browser goes. fresh asks the provider to have the person prove
// themselves again. Whether it did is only in Identity.AuthTime.
func (o *Outside) URL(redirect, state, nonce, verifier string, fresh bool) string {
	u := o.p.authURL(redirect, state, nonce, s256(verifier))
	if o.p.ID != "google" { // Apple says when without being asked
		return u
	}
	q := url.Values{"claims": {`{"id_token":{"auth_time":{"essential":true}}}`}}
	if fresh {
		q.Set("max_age", "0")
	}
	return u + "&" + q.Encode()
}

// Refused asks the provider about a code that doesn't exist. True when it says that it
// doesn't know the client or its secret. Any other answer, or none, leaves it open.
func (o *Outside) Refused(ctx context.Context, redirect string) bool {
	_, err := o.p.exchange(ctx, "check", redirect, "check", "check")
	return errors.Is(err, errClient)
}

func (o *Outside) Exchange(ctx context.Context, code, redirect, verifier, nonce string) (*Identity, error) {
	w, err := o.p.exchange(ctx, code, redirect, verifier, nonce)
	if err != nil {
		return nil, err
	}
	return &Identity{w.Iss, w.Sub, w.Email, w.auth}, nil
}
