package main

// Which Connect server this device signs in to: the build's own, or one the person
// typed in ("Use my own server"). A server gets no trust by being chosen; what it can and
// can't do is the same for every server (docs/CONNECT.md section 3).

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"burrow/internal/account"
	"burrow/internal/product"
)

var serverRE = regexp.MustCompile(`^(https?)://([a-z0-9-]+(?:\.[a-z0-9-]+)*|\[[0-9a-f:]+\])(?::([0-9]{1,5}))?$`)

// serverURL reads a Connect server's address as a person or a join code gives it. Plain
// http is only for this machine. It is the same rule as serverUrl in the phone app
// (Identity.kt).
func serverURL(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	m := serverRE.FindStringSubmatch(strings.ToLower(strings.TrimRight(s, "/")))
	if m == nil {
		return "", false
	}
	scheme, host := m[1], m[2]
	if scheme == "http" && host != "127.0.0.1" && host != "localhost" && host != "[::1]" {
		return "", false
	}
	usual := 443
	if scheme == "http" {
		usual = 80
	}
	port := usual
	if m[3] != "" {
		port, _ = strconv.Atoi(m[3])
	}
	switch {
	case port < 1 || port > 65535:
		return "", false
	case port == usual: // it isn't part of the Host a signature covers
		return scheme + "://" + host, true
	}
	return scheme + "://" + host + ":" + strconv.Itoa(port), true
}

// setServer tidies an address from a build or the environment. Those may name a server
// serverURL refuses, like a plain http one inside a container network.
func setServer(s string) string {
	if u, ok := serverURL(s); ok {
		return u
	}
	return strings.TrimRight(s, "/")
}

// buildServer is the server this build signs in to by itself, or "".
func buildServer() string { return setServer(connectURL) }

var errNoServer = errors.New("this copy of the app has no server yet. Choose Use my own server, or set BURROW_CONNECT_URL for a container")

func (c *acct) server() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.serverLocked()
}

// serverLocked: the one in this process when hosting, else the account's server while on
// an account, else the one the person chose, else the environment's, else the build's.
func (c *acct) serverLocked() string {
	switch {
	case c.srvURL != "":
		return c.srvURL
	case c.onLocked() && c.s.Server != "":
		return c.s.Server
	case c.s.Chosen != "":
		return c.s.Chosen
	}
	return setServer(env("BURROW_CONNECT_URL", connectURL))
}

// serverFor is the account's server while this device is on it as me, else "". Work for an
// account can outlast it, and must not go to the server that is on by then.
func (c *acct) serverFor(me *account.Identity) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.onLocked() || me != nil && me != c.me {
		return ""
	}
	return c.serverLocked()
}

// useServer keeps the server a person typed, once it has answered like one.
func (c *acct) useServer(ctx context.Context, address string) error {
	if c.on() {
		return errOnAccount
	}
	srv, ok := serverURL(address)
	if !ok {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(address)), "http://") {
			return errors.New("http:// only works for a server on this computer. Use https:// instead")
		}
		return errors.New("type only the server's name, like connect.example.com")
	}
	offers, err := c.askServer(ctx, srv)
	if err != nil {
		return err
	}
	return c.keepServer(ctx, srv, offers)
}

// useDefault goes back to the build's own server.
func (c *acct) useDefault(ctx context.Context) error {
	if buildServer() == "" {
		return errors.New("this copy of the app has no server of its own")
	}
	return c.keepServer(ctx, buildServer(), nil)
}

func (c *acct) keepServer(ctx context.Context, srv string, offers []string) error {
	c.wayMu.Lock()
	defer c.wayMu.Unlock()
	if ctx.Err() != nil { // the person gave up waiting
		return ctx.Err()
	}
	if c.on() {
		return errOnAccount
	}
	c.mu.Lock()
	f := c.signin
	if f != nil && f.Err == "" {
		c.mu.Unlock()
		return errors.New("cancel signing in first, then change the server")
	}
	was := c.s
	c.s.Chosen, c.s.Offers = "", nil
	if srv != buildServer() || c.serverLocked() != srv { // BURROW_CONNECT_URL may name another
		c.s.Chosen, c.s.Offers = srv, offers
	}
	if err := c.save(); err != nil {
		c.s = was
		c.mu.Unlock()
		return err
	}
	c.asked = asked{}
	c.mu.Unlock()
	if f != nil { // a sign-in that failed, still on show
		c.dropFlow()
		c.halt(f)
		c.release(f)
	}
	c.changed()
	return nil
}

// The ways to sign in that the app has a button for.
var signinWays = []string{"google", "apple", "password", "dev"}

const askTimeout = 8 * time.Second

// askServer asks srv whether it is a Connect server, and which ways to sign in it has.
// Its errors say what to do.
func (c *acct) askServer(ctx context.Context, srv string) ([]string, error) {
	host := hostOf(srv)
	away := fmt.Errorf("no server found at %s. Check the address, and that the server is running", host)
	other := fmt.Errorf("no %s server found at %s, something else answers there. Check the address", product.Name, host)
	within, cancel := context.WithTimeout(ctx, askTimeout)
	defer cancel()
	var answered atomic.Bool
	trace := &httptrace.ClientTrace{GotFirstResponseByte: func() { answered.Store(true) }}
	req, err := http.NewRequestWithContext(httptrace.WithClientTrace(within, trace), "GET", srv+"/v1/config", nil)
	if err != nil {
		return nil, away
	}
	// Nothing else the app asks a server follows a redirect, so one that sends this on
	// couldn't be used.
	hc := &http.Client{Transport: c.hc.Transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := hc.Do(req)
	if err != nil {
		var cert *tls.CertificateVerificationError
		var notTLS tls.RecordHeaderError
		switch {
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case errors.As(err, &cert):
			return nil, fmt.Errorf("the certificate of %s isn't trusted on this computer. Give the server a trusted one, for example from Let's Encrypt", host)
		case within.Err() != nil:
			return nil, away
		case errors.Is(err, http.ErrSchemeMismatch), errors.As(err, &notTLS), answered.Load(): // not the web at all
			return nil, other
		}
		return nil, away
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 { // also a proxy whose server is off
		return nil, away
	}
	const most = 64 << 10
	b, err := io.ReadAll(io.LimitReader(resp.Body, most+1))
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, away
	}
	var v struct {
		Name       string   `json:"name"`
		Providers  []string `json:"providers"`
		SelfHosted *bool    `json:"self_hosted"`
	}
	if resp.StatusCode != 200 || len(b) > most || json.Unmarshal(b, &v) != nil || v.Name == "" || v.Providers == nil || v.SelfHosted == nil {
		return nil, other
	}
	offers := []string{}
	for _, w := range signinWays {
		if slices.Contains(v.Providers, w) {
			offers = append(offers, w)
		}
	}
	return offers, nil
}

// asked is what a server that isn't the build's last said about signing in.
type asked struct {
	srv    string
	offers []string // nil: not known
	err    string
	at     time.Time
	busy   bool
}

// serverStateLocked is the server as the first screen and Settings show it. While this
// device isn't on an account it also asks that server, now and then, how people sign in;
// the build's own keeps its buttons without that.
func (c *acct) serverStateLocked() map[string]any {
	srv := c.serverLocked()
	own := srv != "" && srv != buildServer()
	out := map[string]any{"address": strings.TrimPrefix(srv, "https://"), "own": own, "default": buildServer() != "", "providers": nil, "error": "", "help": ""}
	if srv != "" {
		out["help"] = srv + "/help" // the wiki is on the server, not in the app
	}
	if !own || c.onLocked() {
		return out
	}
	if c.asked.srv != srv {
		c.asked = asked{srv: srv}
		if srv == c.s.Chosen {
			c.asked.offers = c.s.Offers
		}
	}
	a := &c.asked
	wait := time.Minute
	if a.err != "" {
		wait = 5 * time.Second
	}
	if !a.busy && time.Since(a.at) > wait {
		a.busy = true
		go c.askAgain(srv)
	}
	if out["error"] = a.err; a.offers != nil {
		out["providers"], out["error"] = a.offers, "" // the sign-in itself says what is wrong now
	}
	return out
}

func (c *acct) askAgain(srv string) {
	offers, err := c.askServer(context.Background(), srv)
	c.mu.Lock()
	a := &c.asked
	if a.srv != srv {
		c.mu.Unlock()
		return
	}
	hadErr, had := a.err, a.offers
	a.busy, a.at, a.err = false, time.Now(), ""
	if err != nil {
		a.err = sentence(err)
	} else {
		a.offers = offers
	}
	news := a.err != hadErr || (a.offers == nil) != (had == nil) || !slices.Equal(a.offers, had)
	if err == nil && srv == c.s.Chosen && !slices.Equal(offers, c.s.Offers) {
		c.s.Offers = offers
		_ = c.save()
	}
	c.mu.Unlock()
	if news {
		c.changed()
	}
}
