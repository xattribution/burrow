package main

// Who asks to connect. An AI's program names itself in one of two ways (MCP authorization,
// revision 2026-07-28): by the address of a document about it, which this server fetches,
// or by registering first. A registration is kept nowhere: the client's ID is what it said,
// signed, so nobody can fill the database with them.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"burrow/internal/product"
)

type aiClient struct {
	ID        string
	Name      string // what it calls itself
	Host      string // for the page: whose it is. Checked only if Checked
	Checked   bool   // the name belongs to the document's host
	Local     bool   // the answer goes to a program on the person's own computer
	Redirects []string
	key       string // by which it is recognized the next time
}

// at is the client as the page shows it: by the one address this answer goes to, not by
// whatever else it lists. A name nobody checked only counts together with that address.
func (c *aiClient) at(to string) *aiClient {
	one := *c
	one.Local, _ = redirectOK(to)
	if !c.Checked {
		if one.Host = urlHost(to); one.Local {
			one.Host = "localhost"
		}
		one.key = regKey(c.Name, one.Host)
	}
	return &one
}

func regKey(name, host string) string { return "name:" + name + "|" + host }

type aiDoc struct {
	c     *aiClient
	until time.Time
}

const aiDocMax = 64 << 10

// notPublic are the networks no document is fetched from, beyond what netip knows.
var notPublic = func() (out []netip.Prefix) {
	for _, p := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "64:ff9b::/96", "64:ff9b:1::/48", "100::/64", "2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20", "5f00::/16"} {
		out = append(out, netip.MustParsePrefix(p))
	}
	return out
}()

// publicIP: an address on the internet that isn't this machine's own.
func publicIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return false
	}
	for _, n := range notPublic {
		if n.Contains(ip) {
			return false
		}
	}
	own, _ := net.InterfaceAddrs()
	for _, a := range own {
		if n, ok := a.(*net.IPNet); ok {
			if o, ok := netip.AddrFromSlice(n.IP); ok && o.Unmap() == ip {
				return false
			}
		}
	}
	return true
}

var errNotPublic = errors.New("that address isn't on the internet")

// publicFetcher only reaches public addresses, whatever a name turns out to mean: the check
// is on the address that is really dialed. It follows no redirects and uses no proxy.
func publicFetcher() *http.Client {
	d := &net.Dialer{Timeout: 5 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil || ap.Port() != 443 || !publicIP(ap.Addr()) {
			return errNotPublic
		}
		return nil
	}}
	return &http.Client{
		Timeout:       5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport:     &http.Transport{DialContext: d.DialContext, DisableKeepAlives: true, ForceAttemptHTTP2: true, MaxResponseHeaderBytes: 16 << 10},
	}
}

// client finds out who id is. It may fetch, so it is only for people who are signed in.
func (s *aiServer) client(ctx context.Context, id string) (*aiClient, error) {
	if strings.HasPrefix(id, "nsc_") {
		return s.registered(id)
	}
	u, err := url.Parse(id)
	if err != nil || len(id) > 1000 || u.Scheme != "https" || !plainHost(u) || u.Port() != "" || u.User != nil || strings.Contains(id, "#") || len(u.Path) < 2 || strings.Contains(u.Path, "/.") {
		return nil, errors.New("this program doesn't say who it is in a way " + product.Name + " understands")
	}
	s.mu.Lock()
	d, ok := s.docs[id]
	s.mu.Unlock()
	if ok && time.Now().Before(d.until) {
		return d.c, nil
	}
	c, keep, err := s.fetchClient(ctx, id, u.Host)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, v := range s.docs {
		if time.Now().After(v.until) || len(s.docs) >= 100 && k != id {
			delete(s.docs, k)
		}
	}
	s.docs[id] = aiDoc{c, time.Now().Add(keep)}
	return c, nil
}

var maxAge = regexp.MustCompile(`(?:^|[\s,])max-age=(\d{1,9})`)

func (s *aiServer) fetchClient(ctx context.Context, id, host string) (*aiClient, time.Duration, error) {
	unknown := func(why string) error {
		return fmt.Errorf(product.Name+" couldn't check who %s is (%s). Does this server reach the internet?", host, why)
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, id, nil)
	if err != nil {
		return nil, 0, unknown("bad address")
	}
	r.Header.Set("Accept", "application/json")
	r.Header.Set("User-Agent", product.Name)
	resp, err := s.fetch.Do(r)
	if errors.Is(err, errNotPublic) {
		return nil, 0, unknown("its address isn't a public one")
	} else if err != nil {
		return nil, 0, unknown("no answer")
	}
	defer resp.Body.Close()
	ct, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if resp.StatusCode != 200 || ct != "application/json" && !strings.HasSuffix(ct, "+json") {
		return nil, 0, unknown("no document there")
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, aiDocMax+1))
	var doc struct {
		ID        string   `json:"client_id"`
		Name      string   `json:"client_name"`
		Redirects []string `json:"redirect_uris"`
	}
	if err != nil || len(b) > aiDocMax || json.Unmarshal(b, &doc) != nil || doc.ID != id {
		return nil, 0, unknown("its document isn't right")
	}
	c := &aiClient{ID: id, Name: aiText(doc.Name, 60, false), Host: strings.ToLower(host), Checked: true, key: id}
	for _, u := range doc.Redirects {
		if local, err := redirectOK(u); err == nil && (local || urlHost(u) == strings.ToLower(host)) {
			c.Redirects = append(c.Redirects, u)
		}
	}
	if len(c.Redirects) == 0 {
		return nil, 0, unknown("its document isn't right")
	}
	if c.Name == "" {
		c.Name = host
	}
	keep := 5 * time.Minute
	if m := maxAge.FindStringSubmatch(strings.ToLower(resp.Header.Get("Cache-Control"))); m != nil {
		n, _ := strconv.Atoi(m[1])
		keep = min(max(keep, time.Duration(n)*time.Second), 24*time.Hour)
	}
	return c, keep, nil
}

func urlHost(s string) string {
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Host)
}

var hostLetters = regexp.MustCompile(`^[A-Za-z0-9.-]+$`)

// plainHost: only letters a person can tell apart. What is written another way, by itself or
// behind percent signs, could look like a site they trust.
func plainHost(u *url.URL) bool {
	return hostLetters.MatchString(u.Hostname()) || u.Hostname() == "::1"
}

// redirectOK: where a browser may be sent with a code is https, or a program on the
// person's own computer.
func redirectOK(s string) (local bool, err error) {
	u, err := url.Parse(s)
	if err != nil || len(s) > 500 || !plainHost(u) || u.User != nil || strings.ContainsAny(s, "#\\ \t\r\n") {
		return false, errors.New("bad redirect address")
	}
	h := u.Hostname()
	local = u.Scheme == "http" && (h == "localhost" || h == "127.0.0.1" || h == "::1")
	if !local && u.Scheme != "https" {
		return false, errors.New("redirect addresses are https, or http on localhost")
	}
	return local, nil
}

// allows compares exactly, except that on the person's own computer the port doesn't count.
func (c *aiClient) allows(to string) bool {
	local, err := redirectOK(to)
	if err != nil {
		return false
	}
	anyPort := func(s string) string {
		u, _ := url.Parse(s)
		if h := u.Hostname(); strings.Contains(h, ":") {
			u.Host = "[" + h + "]"
		} else {
			u.Host = h
		}
		return u.String()
	}
	for _, r := range c.Redirects {
		if r == to {
			return true
		}
		if l, err := redirectOK(r); local && err == nil && l && anyPort(r) == anyPort(to) {
			return true
		}
	}
	return false
}

// ---- registering ----

type aiReg struct {
	Name      string   `json:"n"`
	Redirects []string `json:"r"`
}

func (s *aiServer) registered(id string) (*aiClient, error) {
	bad := errors.New("this program's registration isn't from this server. Remove the connection there and add it again")
	body, sig, _ := strings.Cut(strings.TrimPrefix(id, "nsc_"), ".")
	if !hmacEqual(sig, s.a.sign("ai client|"+body)) {
		return nil, bad
	}
	b, err := base64.RawURLEncoding.DecodeString(body)
	var g aiReg
	if err != nil || json.Unmarshal(b, &g) != nil || len(g.Redirects) == 0 {
		return nil, bad
	}
	return &aiClient{ID: id, Name: g.Name, Redirects: g.Redirects}, nil
}

func (s *aiServer) register(w http.ResponseWriter, r *http.Request) {
	if !s.a.limiter.take("ai-register:"+limitIP(s.a.clientIP(r)), 60, time.Hour) {
		oauthErr(w, 429, "temporarily_unavailable", "too many registrations; wait an hour")
		return
	}
	var in struct {
		Name      string   `json:"client_name"`
		Redirects []string `json:"redirect_uris"`
	}
	if json.NewDecoder(io.LimitReader(r.Body, aiDocMax)).Decode(&in) != nil {
		oauthErr(w, 400, "invalid_client_metadata", "send JSON")
		return
	}
	g := aiReg{Name: aiText(in.Name, 60, false), Redirects: in.Redirects}
	if g.Name == "" {
		g.Name = "An AI"
	}
	if len(g.Redirects) == 0 || len(g.Redirects) > 5 {
		oauthErr(w, 400, "invalid_redirect_uri", "give one to five redirect addresses")
		return
	}
	for _, u := range g.Redirects {
		if _, err := redirectOK(u); err != nil {
			oauthErr(w, 400, "invalid_redirect_uri", err.Error())
			return
		}
	}
	b, _ := json.Marshal(g)
	if len(b) > 2048 {
		oauthErr(w, 400, "invalid_client_metadata", "that is too long")
		return
	}
	body := base64.RawURLEncoding.EncodeToString(b)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = jsonEncode(w, map[string]any{
		"client_id": "nsc_" + body + "." + s.a.sign("ai client|"+body), "client_id_issued_at": now(), "client_name": g.Name, "redirect_uris": g.Redirects,
		"token_endpoint_auth_method": "none", "grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"},
	})
}
