package main

// Signing an AI in: OAuth 2.1 as the MCP specification of 2026-07-28 asks for it. /mcp has
// all an AI can be given, the files and the drop-off. /share/mcp has the drop-off alone and
// stays for who was connected there. A token is for one address and worth nothing at the
// other, nor at the API. People sign in on Netspline's own
// page; then the consent page (web/aiconsent.html) shows who asks and for what.

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"burrow/internal/product"
)

const (
	aiFiles  = "files"
	aiShares = "share"

	aiAccess   = 3600
	aiUnused   = 90 * aiDay
	aiOverlap  = 60 // an exchanged refresh token still works for this long
	aiAskLasts = 10 * time.Minute
	aiAsksMax  = 200
)

var aiBodyIn = time.Minute // a request's body, except an upload; tests shorten it

var aiPaths = map[string]string{aiFiles: "/mcp", aiShares: "/share/mcp"}

func (c aiSettings) on(server string) bool {
	return server == aiFiles && (c.FilesOn || c.ShareOn) || server == aiShares && c.ShareOn
}

// serves says whether a request on the Connect name is for this part. The answer to what is
// turned off comes from here too. A token made in Settings keeps its own way to /mcp.
func (s *aiServer) serves(r *http.Request) bool {
	if s == nil {
		return false
	}
	p := r.URL.Path
	if p == aiPaths[aiFiles] {
		return s.settings().on(aiFiles) && !strings.HasPrefix(bearer(r), "brw_")
	}
	return p == aiPaths[aiShares] || strings.HasPrefix(p, "/oauth/") || strings.HasPrefix(p, "/x/") || strings.HasPrefix(p, "/.well-known/oauth-") ||
		p == "/" && r.URL.Query().Has("connect")
}

func bearer(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if len(h) < 7 || !strings.EqualFold(h[:7], "Bearer ") {
		return ""
	}
	return strings.TrimSpace(h[7:])
}

func (s *aiServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	baseHeaders(w, r)
	w.Header().Set("Cache-Control", "no-store, no-transform")
	set, p := s.settings(), r.URL.Path
	if r.ContentLength != 0 {
		// Not taken back here: what is left of a body is read after the answer. Uploads set
		// their own with every read, serveMCP ends it when it has the message.
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(aiBodyIn))
	}
	if strings.HasPrefix(p, "/x/") {
		if !set.ShareOn {
			http.NotFound(w, r)
			return
		}
		s.serveBytes(w, r)
		return
	}
	either := set.FilesOn || set.ShareOn
	switch {
	case p == "/" && either:
		s.consentPage(w, r)
	case p == aiPaths[aiFiles] && either:
		s.serveMCP(w, r, aiFiles)
	case p == aiPaths[aiShares] && set.ShareOn:
		s.serveMCP(w, r, aiShares)
	case p == "/.well-known/oauth-protected-resource"+aiPaths[aiFiles] && either && r.Method == http.MethodGet:
		s.resourceMeta(w, r, aiFiles)
	case p == "/.well-known/oauth-protected-resource"+aiPaths[aiShares] && set.ShareOn && r.Method == http.MethodGet:
		s.resourceMeta(w, r, aiShares)
	case p == "/.well-known/oauth-authorization-server" && either && r.Method == http.MethodGet:
		_ = s.metaJSON(w, map[string]any{
			"issuer":                                         s.at(r),
			"authorization_endpoint":                         s.at(r) + "/oauth/authorize",
			"token_endpoint":                                 s.at(r) + "/oauth/token",
			"registration_endpoint":                          s.at(r) + "/oauth/register",
			"revocation_endpoint":                            s.at(r) + "/oauth/revoke",
			"scopes_supported":                               []string{aiFiles, aiShares, "offline_access"},
			"response_types_supported":                       []string{"code"},
			"response_modes_supported":                       []string{"query"},
			"grant_types_supported":                          []string{"authorization_code", "refresh_token"},
			"token_endpoint_auth_methods_supported":          []string{"none"},
			"revocation_endpoint_auth_methods_supported":     []string{"none"},
			"code_challenge_methods_supported":               []string{"S256"},
			"client_id_metadata_document_supported":          true,
			"authorization_response_iss_parameter_supported": true,
		})
	case p == "/oauth/authorize" && either && r.Method == http.MethodGet:
		s.authorize(w, r)
	case p == "/oauth/token" && either && r.Method == http.MethodPost:
		s.token(w, r)
	case p == "/oauth/register" && either && r.Method == http.MethodPost:
		s.register(w, r)
	case p == "/oauth/revoke" && either && r.Method == http.MethodPost:
		s.revoke(w, r)
	default:
		http.NotFound(w, r)
	}
}

// at is this server's address as r's sender knows it. A client compares it with the one it
// asked at.
func (s *aiServer) at(r *http.Request) string {
	if viaTailnet(r) {
		return "https://" + webHost(r.Host)
	}
	return s.url
}

func (s *aiServer) metaJSON(w http.ResponseWriter, v any) error {
	w.Header().Set("Content-Type", "application/json")
	return jsonEncode(w, v)
}

func (s *aiServer) resourceMeta(w http.ResponseWriter, r *http.Request, server string) {
	at := s.at(r)
	_ = s.metaJSON(w, map[string]any{
		"resource": at + aiPaths[server], "authorization_servers": []string{at}, "scopes_supported": []string{server},
		"bearer_methods_supported": []string{"header"}, "resource_name": aiTitle(server),
	})
}

func aiTitle(server string) string {
	if server == aiShares {
		return product.Name + " drop-off"
	}
	return product.Name
}

func oauthErr(w http.ResponseWriter, code int, kind, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = jsonEncode(w, map[string]string{"error": kind, "error_description": msg})
}

// ---- asking ----

// aiAsk is a request to connect that waits for its person. Nothing in it was looked at when
// it came: fetching a client's document for just anyone would let them use this server to
// call addresses.
type aiAsk struct {
	q     url.Values
	until time.Time
	net   string // who sent it
	seen  bool   // someone signed in has opened it
	at    string // the address of this server it came to

	server string
	client *aiClient
}

var aiAskID = regexp.MustCompile(`^[a-z0-9]{24}$`)

func (s *aiServer) authorize(w http.ResponseWriter, r *http.Request) {
	from := aiNet(s.a.clientIP(r))
	if !s.a.limiter.take("ai-ask:"+from, 30, 15*time.Minute) {
		http.Error(w, "Too many tries. Wait 15 minutes.", http.StatusTooManyRequests)
		return
	}
	if len(r.URL.RawQuery) > 8<<10 {
		http.Error(w, "That address is too long.", http.StatusBadRequest)
		return
	}
	id := aiRand(24)
	s.mu.Lock()
	for k, a := range s.asks {
		if time.Now().After(a.until) {
			delete(s.asks, k)
		}
	}
	full := len(s.asks) >= aiAsksMax && !s.dropAsk()
	if !full {
		s.asks[id] = &aiAsk{q: r.URL.Query(), until: time.Now().Add(aiAskLasts), net: from, at: s.at(r)}
	}
	s.mu.Unlock()
	if full {
		http.Error(w, "Too many programs ask to connect right now. Try again in ten minutes.", http.StatusServiceUnavailable)
		return
	}
	http.Redirect(w, r, "/?connect="+id, http.StatusSeeOther)
}

// aiNet is limitIP, wider: one customer often has a whole /48 of IPv6 addresses.
func aiNet(ip string) string {
	if p, err := netip.ParseAddr(ip); err == nil && p.Is6() && !p.Is4In6() {
		n, _ := p.Prefix(48)
		return n.String()
	}
	return limitIP(ip)
}

// dropAsk makes room when too many wait: the oldest from whoever sent the most goes, so
// strangers can't keep the owner out. What someone signed in has opened stays.
func (s *aiServer) dropAsk() bool {
	n := map[string]int{}
	for _, k := range s.asks {
		if !k.seen {
			n[k.net]++
		}
	}
	old := ""
	for id, k := range s.asks {
		if o := s.asks[old]; !k.seen && (o == nil || n[k.net] > n[o.net] || n[k.net] == n[o.net] && k.until.Before(o.until)) {
			old = id
		}
	}
	delete(s.asks, old)
	return old != ""
}

var errAskGone = errors.New("this request is over. Start again in the program that asked")

func (s *aiServer) askOf(id string) (*aiAsk, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := s.asks[id]
	if k == nil || time.Now().After(k.until) {
		return nil, errAskGone
	}
	k.seen = true
	return k, nil
}

// back is the client's address with an answer in it.
func (s *aiServer) back(k *aiAsk, more url.Values) string {
	u, _ := url.Parse(k.q.Get("redirect_uri"))
	q := u.Query()
	for n, v := range more {
		q[n] = v
	}
	if st := k.q.Get("state"); st != "" {
		q.Set("state", st)
	}
	q.Set("iss", k.at)
	u.RawQuery = q.Encode()
	return u.String()
}

// check looks at a request. to: the client can be told what is wrong with it there. Without
// it the client or its address is what is wrong, and nobody is sent anywhere.
func (s *aiServer) check(r *http.Request, k *aiAsk) (to string, err error) {
	if k.client == nil {
		c, err := s.client(r.Context(), k.q.Get("client_id"))
		if err != nil {
			return "", err
		}
		if !c.allows(k.q.Get("redirect_uri")) {
			return "", fmt.Errorf("%s asked to be answered at an address that isn't its own, so this was stopped", c.Name)
		}
		s.mu.Lock()
		k.client = c.at(k.q.Get("redirect_uri"))
		s.mu.Unlock()
	}
	bad := func(kind, msg string) (string, error) {
		return s.back(k, url.Values{"error": {kind}, "error_description": {msg}}), errors.New(msg)
	}
	for _, one := range []string{"client_id", "redirect_uri", "response_type", "code_challenge", "code_challenge_method", "resource", "state"} {
		if len(k.q[one]) > 1 {
			return bad("invalid_request", one+" is there twice")
		}
	}
	if k.q.Get("response_type") != "code" {
		return bad("unsupported_response_type", "response_type has to be code")
	}
	if !regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`).MatchString(k.q.Get("code_challenge")) || k.q.Get("code_challenge_method") != "S256" {
		return bad("invalid_request", "PKCE with S256 is required")
	}
	server := s.audience(k.q.Get("resource"))
	if k.q.Get("resource") == "" {
		scopes := strings.Fields(k.q.Get("scope"))
		if slices.Contains(scopes, aiFiles) {
			server = aiFiles
		} else if slices.Contains(scopes, aiShares) {
			server = aiShares
		}
	}
	if server == "" || !s.settings().on(server) {
		return bad("invalid_target", "resource has to be an address of this server for AIs")
	}
	s.mu.Lock()
	k.server = server
	s.mu.Unlock()
	return "", nil
}

// audience is the server an address means, or "". Capitals in the host and a slash at the
// end are forgiven.
func (s *aiServer) audience(resource string) string {
	u, err := url.Parse(resource)
	if err != nil || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return ""
	}
	for server, p := range aiPaths {
		if (strings.ToLower(u.Scheme)+"://"+webHost(u.Host) == s.url || u.Scheme == "https" && u.Host != "" && webHost(u.Host) == s.a.tail.host()) && strings.TrimSuffix(u.Path, "/") == p {
			return server
		}
	}
	return ""
}

type aiBefore struct {
	ID       int64       `json:"id"` // of the connection at /mcp
	Agent    string      `json:"agent,omitempty"`
	Name     string      `json:"name"`
	State    string      `json:"state,omitempty"`
	LastUsed int64       `json:"last_used"`
	Scope    *TokenScope `json:"scope,omitempty"`
}

// before are the agents, or the connections to Files, this client has here already.
func (s *aiServer) before(uid int64, server, key string) []aiBefore {
	out := []aiBefore{}
	if server == aiShares {
		for _, g := range s.agents(uid) {
			if g.Client == key {
				out = append(out, aiBefore{Agent: g.ID, Name: g.Name, State: g.State, LastUsed: g.LastUsed})
			}
		}
		return out
	}
	mine := map[string]bool{}
	rows, err := s.a.st.db.Query(`SELECT c.id,c.agent_id,t.name,t.last_used,t.scope FROM ai_conns c JOIN tokens t ON t.id=c.token_id WHERE c.user_id=? AND c.server='files' AND c.client=? ORDER BY max(t.last_used,c.created) DESC, c.id DESC`, uid, key)
	if err != nil {
		return out
	}
	for rows.Next() {
		var b aiBefore
		var sc string
		if rows.Scan(&b.ID, &b.Agent, &b.Name, &b.LastUsed, &sc) == nil {
			scope := parseScope(sc)
			b.Scope, mine[b.Agent] = &scope, true
			out = append(out, b)
		}
	}
	rows.Close()
	// agents of the drop-off alone, or whose connection ended, can go on here with their ID
	for _, g := range s.agents(uid) {
		if g.Client == key && !mine[g.ID] {
			out = append(out, aiBefore{Agent: g.ID, Name: g.Name, State: g.State, LastUsed: g.LastUsed})
		}
	}
	return out
}

// apiAsk is what the consent page shows.
func (s *aiServer) apiAsk(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	k, err := s.askOf(r.PathValue("id"))
	if err != nil {
		httpErr(w, 410, sentence(err)+".")
		return
	}
	if to, err := s.check(r, k); err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(400)
		_ = jsonEncode(w, map[string]string{"error": sentence(err) + ".", "redirect": to})
		return
	}
	set := s.settings()
	writeJSON(w, map[string]any{
		"files": k.server == aiFiles && set.FilesOn, "dropoff": set.ShareOn, "max_hours": set.MaxHours, "space": set.TotalMB << 20,
		"server": k.server, "server_name": aiTitle(k.server), "user": u.Name,
		"client":   map[string]any{"name": k.client.Name, "host": k.client.Host, "checked": k.client.Checked, "local": k.client.Local, "back_to": urlHost(k.q.Get("redirect_uri"))},
		"before":   s.before(u.ID, k.server, k.client.key),
		"waits":    set.ShareOn && set.Approve && !u.Admin,
		"share_on": set.ShareOn,
	})
}

// apiAnswerAsk is Connect or Cancel. Connecting is an everyday thing (asking.go), and this
// page asks for it.
func (s *aiServer) apiAnswerAsk(w http.ResponseWriter, r *http.Request) {
	u, id := userOf(r), r.PathValue("id")
	var in struct {
		Allow    bool
		Name     string
		Continue string // an agent
		Conn     int64  `json:"connection"` // or a connection at /mcp
		Scope    *TokenScope
	}
	if readJSON(r, &in) != nil {
		httpErr(w, 400, "bad request")
		return
	}
	k, err := s.askOf(id)
	if err == nil {
		var to string
		if to, err = s.check(r, k); err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(400)
			_ = jsonEncode(w, map[string]string{"error": sentence(err) + ".", "redirect": to})
			return
		}
	} else {
		httpErr(w, 410, sentence(err)+".")
		return
	}
	done := func() bool { // one answer
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.asks[id] != k {
			return false
		}
		delete(s.asks, id)
		return true
	}
	if !in.Allow {
		if done() {
			s.log(u.ID, "", "declined", "", aiTitle(k.server)+", "+k.client.Name, 0, s.a.clientIP(r))
		}
		writeJSON(w, map[string]string{"redirect": s.back(k, url.Values{"error": {"access_denied"}, "error_description": {"The owner said no."}})})
		return
	}
	c := &aiCode{user: u.ID, pass: u.pwHash, server: k.server, client: k.client, redirect: k.q.Get("redirect_uri"), challenge: k.q.Get("code_challenge"), name: aiText(in.Name, 60, false)}
	if c.name == "" {
		c.name = k.client.Name
	}
	var conns int
	_ = s.a.st.db.QueryRow(`SELECT count(*) FROM ai_conns WHERE user_id=?`, u.ID).Scan(&conns)
	before := s.before(u.ID, k.server, k.client.key)
	if k.server == aiShares {
		if in.Continue != "" {
			if !slices.ContainsFunc(before, func(b aiBefore) bool { return b.Agent == in.Continue }) {
				httpErr(w, 400, "That agent isn't there any more.")
				return
			}
			c.agent = in.Continue
		} else if s.full(u.ID) {
			httpErr(w, 400, fmt.Sprintf("You have %d agents, which is the limit. Remove one first.", aiMaxAgents))
			return
		}
	} else {
		if in.Conn != 0 && !slices.ContainsFunc(before, func(b aiBefore) bool { return b.ID == in.Conn }) {
			httpErr(w, 400, "That connection isn't there any more.")
			return
		}
		c.conn = in.Conn
		if in.Continue != "" && in.Conn == 0 {
			if !slices.ContainsFunc(before, func(b aiBefore) bool { return b.ID == 0 && b.Agent == in.Continue }) {
				httpErr(w, 400, "That agent isn't there any more.")
				return
			}
			c.agent = in.Continue
		}
		if in.Scope == nil {
			httpErr(w, 400, errNoFolder.Error())
			return
		}
		sc, err := s.a.cleanScope(u, *in.Scope)
		if set := s.settings(); err == nil && (sc.DropOff && !set.ShareOn || !set.FilesOn && !(sc.NoneHere && len(sc.Devices) == 0)) {
			err = errors.New("that is turned off on this server. Load the page again")
		}
		if err == nil && len(sc.Folders) == 0 && !sc.NoneHere { // which would mean all of them
			err = errNoFolder
		}
		if err != nil {
			httpErr(w, 400, sentence(err)+".")
			return
		}
		sc.API, sc.Hub = false, false
		c.scope = sc
		goesOn := c.agent != "" || slices.ContainsFunc(before, func(b aiBefore) bool { return b.ID != 0 && b.ID == in.Conn && b.Agent != "" })
		if sc.DropOff && !goesOn && s.full(u.ID) {
			httpErr(w, 400, fmt.Sprintf("You have %d agents, which is the limit. Remove one first.", aiMaxAgents))
			return
		}
	}
	if conns >= aiMaxConns && c.agent == "" && c.conn == 0 {
		httpErr(w, 400, fmt.Sprintf("You have %d connections, which is the limit. Remove one first.", aiMaxConns))
		return
	}
	if !s.a.fromHere(w, r) { // the page is the question, and it is answered once
		return
	}
	if !done() {
		httpErr(w, 410, sentence(errAskGone)+".")
		return
	}
	code := "nsk_" + randToken(32)
	c.until = time.Now().Add(time.Minute)
	s.mu.Lock()
	s.codes[sha(code)] = c
	s.mu.Unlock()
	writeJSON(w, map[string]string{"redirect": s.back(k, url.Values{"code": {code}})})
}

var errNoFolder = errors.New("choose at least one folder")

// ---- codes and tokens ----

// aiCode carries what the person decided to the client's next call. The connection is made
// there, so a client that never comes leaves nothing behind.
type aiCode struct {
	user                int64
	pass                string // the hash then: a new password ends this too
	server              string
	client              *aiClient
	redirect, challenge string
	name, agent         string // the agent to go on as, or ""
	conn                int64  // the same for Files
	scope               TokenScope
	until               time.Time
	used                bool
	made                int64 // the connection that came of it
}

func (s *aiServer) dropCodes() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, c := range s.codes {
		if time.Since(c.until) > 10*time.Minute { // kept for a while to notice a second use
			delete(s.codes, k)
		}
	}
}

func (s *aiServer) token(w http.ResponseWriter, r *http.Request) {
	ip := s.a.clientIP(r)
	if !s.a.limiter.take("ai-token:"+limitIP(ip), 120, time.Minute) {
		w.Header().Set("Retry-After", "60")
		oauthErr(w, 429, "temporarily_unavailable", "too many requests; wait a minute")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	if err := r.ParseForm(); err != nil {
		oauthErr(w, 400, "invalid_request", "send a form")
		return
	}
	f := r.PostForm
	var conn int64
	var parent int64
	var err error
	s.grant.Lock() // two that ask at once see what the other did
	defer s.grant.Unlock()
	switch f.Get("grant_type") {
	case "authorization_code":
		conn, err = s.redeem(f, ip)
	case "refresh_token":
		conn, parent, err = s.refresh(f, ip)
	default:
		oauthErr(w, 400, "unsupported_grant_type", "authorization_code or refresh_token")
		return
	}
	if err != nil {
		oauthErr(w, 400, "invalid_grant", err.Error())
		return
	}
	access, refresh := "nsa_"+randToken(32), "nsr_"+randToken(32)
	var server string
	res, err := s.a.st.exec(`INSERT INTO ai_pairs(conn_id,parent,access,refresh,access_ends,created) SELECT id,?,?,?,?,? FROM ai_conns WHERE id=?`, parent, sha(access), sha(refresh), now()+aiAccess, now(), conn)
	if err == nil {
		if n, _ := res.RowsAffected(); n == 0 {
			err = errors.New("ended")
		} else {
			err = s.a.st.db.QueryRow(`SELECT server FROM ai_conns WHERE id=?`, conn).Scan(&server)
		}
	}
	if err != nil {
		oauthErr(w, 400, "invalid_grant", "this connection has ended")
		return
	}
	w.Header().Set("Pragma", "no-cache")
	_ = s.metaJSON(w, map[string]any{"access_token": access, "token_type": "Bearer", "expires_in": aiAccess, "refresh_token": refresh, "scope": s.granted(conn, server)})
}

// granted is what a connection may use, in the words of OAuth.
func (s *aiServer) granted(conn int64, server string) string {
	c := s.connByID(conn)
	if c == nil || server != aiFiles || !c.scope.DropOff {
		return server
	}
	if c.scope.NoneHere && len(c.scope.Devices) == 0 {
		return aiShares
	}
	return aiFiles + " " + aiShares
}

// redeem makes the connection a person agreed to.
func (s *aiServer) redeem(f url.Values, ip string) (int64, error) {
	no := errors.New("this code is wrong, used or too old")
	s.mu.Lock()
	c := s.codes[sha(f.Get("code"))]
	again := c != nil && c.used
	if c != nil {
		c.used = true
	}
	s.mu.Unlock()
	if c == nil {
		return 0, no
	}
	if again { // someone has a copy
		s.mu.Lock()
		made := c.made
		s.mu.Unlock()
		if made != 0 {
			s.log(c.user, c.agent, "copied", "", c.client.Name, 0, ip)
			s.endConn(made)
		}
		return 0, no
	}
	sum := sha256.Sum256([]byte(f.Get("code_verifier")))
	res := f.Get("resource")
	if time.Now().After(c.until) || f.Get("client_id") != c.client.ID || f.Has("redirect_uri") && f.Get("redirect_uri") != c.redirect ||
		!hmacEqual(base64.RawURLEncoding.EncodeToString(sum[:]), c.challenge) || res != "" && s.audience(res) != c.server || !s.settings().on(c.server) {
		return 0, no
	}
	u := s.a.activeUser(c.user)
	if u == nil || u.pwHash != c.pass {
		return 0, no
	}
	id, err := s.connect(u, c, ip)
	if err != nil {
		return 0, err
	}
	s.mu.Lock()
	c.made = id
	s.mu.Unlock()
	return id, nil
}

var aiWord = regexp.MustCompile(`[a-z]+`)

func (s *aiServer) connect(u *User, c *aiCode, ip string) (int64, error) {
	t := now()
	if c.server == aiFiles {
		return s.connectFiles(u, c, ip)
	}
	kind := "connected"
	if c.agent != "" {
		g := s.agent(c.agent)
		if g == nil || g.user != u.ID {
			return 0, errors.New("that agent was removed")
		}
		for _, old := range s.a.ids(`SELECT id FROM ai_conns WHERE agent_id=?`, c.agent) {
			s.endConn(old)
		}
		// an admin's no isn't undone by connecting again: that state is "waiting"
		_, _ = s.a.st.exec(`UPDATE ai_agents SET name=?, state=CASE state WHEN 'off' THEN 'on' ELSE state END WHERE id=?`, c.name, c.agent)
	} else {
		g, err := s.newAgent(u, c.name, c.client.Name, c.client.key, ip)
		if err != nil {
			return 0, err
		}
		c.agent, kind = g.ID, ""
	}
	res, err := s.a.st.exec(`INSERT INTO ai_conns(user_id,server,client,client_name,client_host,agent_id,created) VALUES(?,?,?,?,?,?,?)`, u.ID, c.server, c.client.key, c.client.Name, c.client.Host, c.agent, t)
	if err != nil {
		return 0, errors.New("couldn't connect; try again")
	}
	if kind != "" {
		s.log(u.ID, c.agent, kind, "", c.name, 0, ip)
	}
	s.changed(u.ID)
	return res.LastInsertId()
}

// connectFiles gives a connection at /mcp its row among the tokens, so folder limits, tools
// and activity work as for any other. For the drop-off it is an agent as well. Its hash is one
// no key has, here or under an older version.
func (s *aiServer) connectFiles(u *User, c *aiCode, ip string) (int64, error) {
	fail := errors.New("couldn't connect; try again")
	var tok int64
	if c.conn != 0 {
		var was string
		if s.a.st.db.QueryRow(`SELECT c.token_id,c.agent_id,t.scope FROM ai_conns c JOIN tokens t ON t.id=c.token_id WHERE c.id=? AND c.user_id=?`, c.conn, u.ID).Scan(&tok, &c.agent, &was) != nil {
			return 0, errors.New("that connection was removed")
		}
		c.scope.leaves(was)
		if _, err := s.a.st.exec(`UPDATE tokens SET name=?, scope=? WHERE id=? AND user_id=?`, c.name, c.scope.stored(), tok, u.ID); err != nil {
			return 0, fail
		}
		_, _ = s.a.st.exec(`DELETE FROM ai_conns WHERE id=?`, c.conn) // not endConn: the row in tokens goes on
		_, _ = s.a.st.exec(`DELETE FROM ai_pairs WHERE conn_id=?`, c.conn)
	} else {
		if c.agent != "" { // it goes on here with its ID, and its sign-in at the other address ends
			if g := s.agent(c.agent); g == nil || g.user != u.ID {
				return 0, errors.New("that agent was removed")
			}
			for _, old := range s.a.ids(`SELECT id FROM ai_conns WHERE agent_id=?`, c.agent) {
				s.endConn(old)
			}
		}
		res, err := s.a.st.exec(`INSERT INTO tokens(name,hash,created,user_id,scope,expires) VALUES(?,?,?,?,?,0)`, c.name, "oauth:"+randToken(24), now(), u.ID, c.scope.stored())
		if err != nil {
			return 0, fail
		}
		tok, _ = res.LastInsertId()
	}
	res, err := s.a.st.exec(`INSERT INTO ai_conns(user_id,server,client,client_name,client_host,agent_id,token_id,created) VALUES(?,?,?,?,?,?,?,?)`, u.ID, c.server, c.client.key, c.client.Name, c.client.Host, c.agent, tok, now())
	if err != nil {
		return 0, fail
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fail
	}
	if err := s.dropSwitch(u, tok, c.name, c.scope.DropOff, ip); err != nil { // others came first; nobody has its tokens yet
		s.endConn(id)
		return 0, err
	}
	s.rename(0, s.agentOf(tok), c.name)
	s.log(u.ID, fmt.Sprintf("files:%d", tok), "connected", "", c.name, 0, ip)
	s.changed(u.ID)
	return id, nil
}

// refresh finds the connection of a refresh token. A pair is retired when the next one is
// first used, not before: an answer can get lost, and two of a client's servers can ask at
// once. After that and a minute more, only a copy can still be using it. An older successor
// that this token already had by then is retired too: either it got lost, or it is in the
// hands of someone who keeps quiet, and shows itself now by using it.
func (s *aiServer) refresh(f url.Values, ip string) (conn, pair int64, err error) {
	no := errors.New("this refresh token is wrong or too old. Sign in again")
	var uid, retired, parent, used int64
	var client, server, name, agent string
	if s.a.st.db.QueryRow(`SELECT p.id,p.parent,p.retired,max(p.last_used,p.created),c.id,c.user_id,c.client,c.server,c.client_name,c.agent_id FROM ai_pairs p JOIN ai_conns c ON c.id=p.conn_id WHERE p.refresh=?`,
		sha(f.Get("refresh_token"))).Scan(&pair, &parent, &retired, &used, &conn, &uid, &client, &server, &name, &agent) != nil {
		return 0, 0, no
	}
	if id := f.Get("client_id"); id != "" && id != client {
		if c, err := s.registered(id); err != nil || !slices.ContainsFunc(c.Redirects, func(to string) bool { return c.at(to).key == client }) {
			return 0, 0, no
		}
	}
	if res := f.Get("resource"); res != "" && s.audience(res) != server {
		return 0, 0, no
	}
	if s.a.activeUser(uid) == nil || !s.settings().on(server) {
		return 0, 0, no
	}
	if retired > 0 && now()-retired > aiOverlap {
		s.log(uid, agent, "copied", "", name, 0, ip)
		s.endConn(conn)
		s.changed(uid)
		return 0, 0, no
	}
	if now()-used > aiUnused {
		s.endConn(conn)
		return 0, 0, no
	}
	s.retire(parent)
	_, _ = s.a.st.exec(`WITH RECURSIVE k(id) AS (SELECT id FROM ai_pairs WHERE parent=?1 AND created<?2 UNION ALL SELECT p.id FROM ai_pairs p JOIN k ON p.parent=k.id)
		UPDATE ai_pairs SET retired=?2, access_ends=min(access_ends,?2) WHERE id IN k`, pair, now()-aiOverlap-1)
	return conn, pair, nil
}

func (s *aiServer) retire(pair int64) {
	if pair != 0 {
		_, _ = s.a.st.exec(`UPDATE ai_pairs SET retired=? WHERE id=? AND retired=0`, now(), pair)
	}
}

func (s *aiServer) revoke(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	if r.ParseForm() == nil {
		h := sha(r.PostForm.Get("token"))
		for _, id := range s.a.ids(`SELECT conn_id FROM ai_pairs WHERE access=?1 OR refresh=?1`, h) {
			s.endConn(id)
		}
	}
	w.WriteHeader(http.StatusOK) // also for one nobody knows (RFC 7009)
}

// endConn ends a sign-in. The agent stays with what it shared, and goes on if the same AI
// connects again. Its folders are gone for good, and what it shared from them.
func (s *aiServer) endConn(id int64) {
	var tok int64
	_ = s.a.st.db.QueryRow(`SELECT token_id FROM ai_conns WHERE id=?`, id).Scan(&tok)
	_, _ = s.a.st.exec(`DELETE FROM ai_conns WHERE id=?`, id)
	_, _ = s.a.st.exec(`DELETE FROM ai_pairs WHERE conn_id=?`, id)
	if tok != 0 {
		_, _ = s.a.st.exec(`DELETE FROM tokens WHERE id=? AND hash LIKE 'oauth:%'`, tok)
		_, _ = s.a.st.exec(`DELETE FROM token_events WHERE token_id=?`, tok)
		s.endAll("its connection was removed", `from_token=?`, tok)
	}
	s.cut(func(r *aiRun) bool { return r.conn == id })
}

// dropAIConns ends all sign-ins of a user's AIs after a password reset, as it ends their
// tokens. It also works for the command line, and where there never were any.
func (a *App) dropAIConns(uid int64) {
	_, _ = a.st.exec(`DELETE FROM ai_pairs WHERE conn_id IN (SELECT id FROM ai_conns WHERE user_id=?)`, uid)
	_, _ = a.st.exec(`DELETE FROM ai_conns WHERE user_id=?`, uid)
	if a.ai != nil {
		a.ai.off(uid, false)
	}
}

// ---- every request ----

type aiConn struct {
	id     int64
	server string
	user   *User
	agent  *aiAgent // for the drop-off
	token  int64    // the row in tokens, with the folders; not for one at /share/mcp
	scope  TokenScope
	ip     string
	hears  bool // its hub tells its AIs what is left for them (aihub.go)
}

// conn is who a request comes from, or nil for a 401.
func (s *aiServer) conn(r *http.Request, server string) *aiConn {
	tok := bearer(r)
	if !strings.HasPrefix(tok, "nsa_") {
		return nil
	}
	var pair, parent, used, id int64
	if s.a.st.db.QueryRow(`SELECT p.id,p.parent,p.last_used,p.conn_id FROM ai_pairs p JOIN ai_conns c ON c.id=p.conn_id WHERE p.access=? AND p.access_ends>? AND c.server=?`, sha(tok), now(), server).Scan(&pair, &parent, &used, &id) != nil {
		return nil
	}
	c := s.connByID(id)
	if c == nil {
		return nil
	}
	c.ip = s.a.clientIP(r)
	if used == 0 {
		s.retire(parent)
	}
	if now()-used >= 60 {
		_, _ = s.a.st.exec(`UPDATE ai_pairs SET last_used=? WHERE id=?`, now(), pair)
		if s.seen(c); c.token != 0 {
			_, _ = s.a.st.exec(`UPDATE tokens SET last_used=?, last_ip=? WHERE id=?`, now(), c.ip, c.token)
		}
	}
	return c
}

// connByID is a connection as long as it, its user and what it stands for are there.
func (s *aiServer) connByID(id int64) *aiConn {
	c := &aiConn{id: id}
	var uid int64
	var agent string
	if s.a.st.db.QueryRow(`SELECT user_id,server,agent_id,token_id FROM ai_conns WHERE id=?`, id).Scan(&uid, &c.server, &agent, &c.token) != nil {
		return nil
	}
	if c.user = s.a.activeUser(uid); c.user == nil {
		return nil
	}
	if c.server == aiShares {
		if c.agent = s.agent(agent); c.agent == nil || c.agent.user != uid {
			return nil
		}
		return c
	}
	var sc string
	if s.a.st.db.QueryRow(`SELECT scope FROM tokens WHERE id=? AND user_id=?`, c.token, uid).Scan(&sc) != nil || sc == "" {
		return nil
	}
	if c.scope = parseScope(sc); c.scope.DropOff && agent != "" {
		if c.agent = s.agent(agent); c.agent != nil && c.agent.user != uid {
			c.agent = nil
		}
	}
	return c
}

func jsonString(v any) string {
	var b strings.Builder
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false) // commands have < and & in them, and a model reads this as it is
	_ = e.Encode(v)
	return strings.TrimSpace(b.String())
}
