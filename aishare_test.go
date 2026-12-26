package main

// Netspline Files and Netspline Share as AIs meet them: through the public port, with
// sign-in, tools, curl and links.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

type aiEnv struct {
	*hostEnv
	t       *testing.T
	s       *aiServer
	ben     *User
	b       *browser
	mu      sync.Mutex
	docs    map[string]string // what the internet has, by address
	fetched []string
}

const (
	claudeDoc  = "https://claude.ai/oauth/mcp-oauth-client-metadata"
	codeDoc    = "https://claude.ai/oauth/claude-code-client-metadata"
	chatgptDoc = "https://chatgpt.com/oauth/client.json"
	vscodeDoc  = "https://vscode.dev/oauth/client-metadata.json"
	claudeBack = "https://claude.ai/api/mcp/auth_callback"
	aiVerifier = "dBjftJeZ4CVP-mBZTkWvK9x1XyA0pQ7sEoRr3u6y2Lk"
)

func aiChallenge(v string) string {
	h := sha256.Sum256([]byte(v))
	return base64.RawURLEncoding.EncodeToString(h[:])
}

func newAIEnv(t *testing.T) *aiEnv {
	h := newHostEnv(t, "Music", "Work")
	e := &aiEnv{hostEnv: h, t: t, docs: map[string]string{
		claudeDoc:  `{"client_id":"` + claudeDoc + `","client_name":"Claude","redirect_uris":["` + claudeBack + `"],"token_endpoint_auth_method":"none"}`,
		codeDoc:    `{"client_id":"` + codeDoc + `","client_name":"Claude Code","redirect_uris":["http://localhost/callback","http://127.0.0.1/callback"]}`,
		chatgptDoc: `{"client_id":"` + chatgptDoc + `","client_name":"ChatGPT","redirect_uris":["https://chatgpt.com/connector_platform_oauth_redirect"],"token_endpoint_auth_method":"private_key_jwt"}`,
		vscodeDoc:  `{"client_id":"` + vscodeDoc + `","client_name":"Visual Studio Code","redirect_uris":["http://127.0.0.1:33418/","https://vscode.dev/redirect"]}`,
	}}
	e.ben = h.user("ben", true)
	e.up()
	e.b = h.browser("192.168.5.7").login(netURL, "ben")
	return e
}

// up takes hold of a server that has just started.
func (e *aiEnv) up() {
	e.s = e.a.ai
	if e.s == nil {
		e.t.Fatal("no servers for AIs")
	}
	e.s.fetch = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		e.mu.Lock()
		defer e.mu.Unlock()
		e.fetched = append(e.fetched, r.URL.String())
		d, ok := e.docs[r.URL.String()]
		if !ok {
			return nil, errors.New("nothing there")
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(d))}, nil
	})}
	e.set(func(c *aiSettings) { c.FilesOn, c.ShareOn = true, true })
}

func (e *aiEnv) set(f func(*aiSettings)) {
	c := e.s.settings()
	f(&c)
	e.a.st.setJSON("ai", c)
}

type ai struct {
	e                    *aiEnv
	id                   string // of its agent
	server, client, back string
	access, refresh      string
	from                 *browser // where its requests come from
	code                 string
}

func (e *aiEnv) authorizeURL(server, client, back string, more ...string) string {
	q := url.Values{"client_id": {client}, "redirect_uri": {back}, "response_type": {"code"}, "code_challenge": {aiChallenge(aiVerifier)}, "code_challenge_method": {"S256"},
		"resource": {netURL + aiPaths[server]}, "state": {"st&te"}, "scope": {server}}
	for i := 0; i+1 < len(more); i += 2 {
		if q.Set(more[i], more[i+1]); more[i+1] == "" {
			q.Del(more[i])
		}
	}
	return netURL + "/oauth/authorize?" + q.Encode()
}

// asks opens the page and returns the request's ID.
func (e *aiEnv) asks(b *browser, u string) string {
	e.t.Helper()
	e.a.limiter.refund("ai-ask:" + b.ip) // which has a test of its own
	g := b.want(303, "GET", u, nil)
	id, ok := strings.CutPrefix(g.to(), "/?connect=")
	if !ok {
		e.t.Fatal("sent to", g.to())
	}
	return id
}

func (e *aiEnv) consent(b *browser, id string, body map[string]any) url.Values {
	e.t.Helper()
	var out struct{ Redirect string }
	b.want(200, "POST", netURL+"/api/ai/asks/"+id, body).into(e.t, &out)
	u, err := url.Parse(out.Redirect)
	if err != nil {
		e.t.Fatal(err)
	}
	return u.Query()
}

func (a *ai) token(f url.Values) got {
	a.e.t.Helper()
	return a.from.send("POST", netURL+"/oauth/token", f)
}

func (a *ai) take(g got) bool {
	var out struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
		Type    string `json:"token_type"`
	}
	if g.code != 200 || json.Unmarshal([]byte(g.body), &out) != nil || out.Type != "Bearer" || g.h.Get("Cache-Control") != "no-store, no-transform" {
		return false
	}
	a.access, a.refresh = out.Access, out.Refresh
	return true
}

// connect signs an AI in as the person at b would.
func (e *aiEnv) connect(b *browser, server, client, back, name string, body map[string]any) *ai {
	e.t.Helper()
	id := e.asks(b, e.authorizeURL(server, client, back))
	b.want(200, "GET", netURL+"/api/ai/asks/"+id, nil)
	in := map[string]any{"allow": true, "name": name}
	for k, v := range body {
		in[k] = v
	}
	q := e.consent(b, id, in)
	if q.Get("state") != "st&te" || q.Get("iss") != netURL || q.Get("code") == "" {
		e.t.Fatal(q)
	}
	a := &ai{e: e, server: server, client: client, back: back, from: e.browser("160.79.104.9"), code: q.Get("code")}
	if g := a.token(url.Values{"grant_type": {"authorization_code"}, "code": {a.code}, "client_id": {client}, "redirect_uri": {back}, "code_verifier": {aiVerifier}, "resource": {netURL + aiPaths[server]}}); !a.take(g) {
		e.t.Fatalf("no token: %d %s", g.code, g.body)
	}
	if server == aiShares {
		a.id = a.ok("agents", nil)["you"].(map[string]any)["id"].(string)
	}
	return a
}

func (e *aiEnv) agent(name string) *ai {
	e.t.Helper()
	return e.connect(e.b, aiShares, claudeDoc, claudeBack, name, nil)
}

func (a *ai) rpc(server, method string, params any) got {
	a.e.t.Helper()
	return a.from.send("POST", netURL+aiPaths[server], map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params}, "Authorization", "Bearer "+a.access)
}

type toolOut struct {
	Result struct {
		Content []struct{ Type, Text, Data, MimeType string }
		IsError bool
	}
	Error *mcpErr
}

func (a *ai) call(tool string, args map[string]any) toolOut {
	a.e.t.Helper()
	g := a.rpc(a.server, "tools/call", map[string]any{"name": tool, "arguments": args})
	var out toolOut
	g.into(a.e.t, &out)
	return out
}

func (a *ai) ok(tool string, args map[string]any) map[string]any {
	a.e.t.Helper()
	out := a.call(tool, args)
	if out.Error != nil || out.Result.IsError || len(out.Result.Content) == 0 {
		a.e.t.Fatalf("%s: %+v", tool, out)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(out.Result.Content[0].Text), &m); err != nil {
		a.e.t.Fatal(err, out.Result.Content[0].Text)
	}
	return m
}

func (a *ai) no(tool string, args map[string]any, want string) {
	a.e.t.Helper()
	out := a.call(tool, args)
	if !out.Result.IsError || !strings.Contains(strings.ToLower(out.Result.Content[0].Text), strings.ToLower(want)) {
		a.e.t.Errorf("%s %.200v: want an error with %q: %.400v", tool, args, want, out)
	}
}

func textFile(name, text string) []any { return []any{map[string]any{"name": name, "text": text}} }

type M = map[string]any

// ---- signing in ----

func TestAISignIn(t *testing.T) {
	e := newAIEnv(t)
	anyone := e.browser("160.79.104.9")
	var meta map[string]any
	for server, p := range aiPaths {
		g := anyone.want(401, "POST", netURL+p, M{})
		at := netURL + "/.well-known/oauth-protected-resource" + p
		if w := g.h.Get("Www-Authenticate"); w != `Bearer resource_metadata="`+at+`", scope="`+server+`"` {
			t.Error(w)
		}
		anyone.want(401, "GET", netURL+p, nil)
		anyone.want(200, "GET", at, nil).into(t, &meta)
		if meta["resource"] != netURL+p || fmt.Sprint(meta["authorization_servers"]) != "["+netURL+"]" {
			t.Error(meta)
		}
	}
	anyone.want(200, "GET", netURL+"/.well-known/oauth-authorization-server", nil).into(t, &meta)
	for k, v := range map[string]any{"issuer": netURL, "client_id_metadata_document_supported": true, "authorization_response_iss_parameter_supported": true, "code_challenge_methods_supported": "[S256]", "token_endpoint_auth_methods_supported": "[none]"} {
		if fmt.Sprint(meta[k]) != fmt.Sprint(v) {
			t.Error(k, meta[k])
		}
	}
	for _, p := range []string{"/.well-known/oauth-protected-resource", "/.well-known/openid-configuration", "/oauth/nothing", "/share", "/x/", "/x/up"} {
		anyone.want(404, "GET", netURL+p, nil)
	}

	// registering: nothing is kept
	var reg struct {
		ID string `json:"client_id"`
	}
	rg := anyone.want(201, "POST", netURL+"/oauth/register", M{"client_name": "Gemini CLI", "redirect_uris": []string{"http://localhost:7777/oauth/callback"}, "token_endpoint_auth_method": "client_secret_basic"})
	if json.Unmarshal([]byte(rg.body), &reg) != nil || !strings.HasPrefix(reg.ID, "nsc_") || !strings.Contains(rg.body, `"token_endpoint_auth_method":"none"`) {
		t.Fatal(rg.body)
	}
	for _, bad := range []any{[]string{}, []string{"cursor://x/y"}, []string{"http://192.168.1.4/cb"}, []string{"https://a@b.example/cb"}, []string{"javascript:alert(1)"}} {
		anyone.want(400, "POST", netURL+"/oauth/register", M{"client_name": "x", "redirect_uris": bad})
	}

	// each client in its own way, with ports of its own where it has them
	for _, c := range []struct{ id, back, host string }{
		{claudeDoc, claudeBack, "claude.ai"}, {codeDoc, "http://localhost:51234/callback", "claude.ai"}, {codeDoc, "http://127.0.0.1:9/callback", "claude.ai"},
		{chatgptDoc, "https://chatgpt.com/connector_platform_oauth_redirect", "chatgpt.com"}, {vscodeDoc, "http://127.0.0.1:33419/", "vscode.dev"}, {reg.ID, "http://localhost:8123/oauth/callback", "localhost"},
	} {
		a := e.connect(e.b, aiShares, c.id, c.back, "", nil)
		if a.id == "" {
			t.Error(c)
		}
	}
	// what isn't the client's own address is never sent anything
	for _, c := range [][2]string{{claudeDoc, "https://evil.example/cb"}, {claudeDoc, claudeBack + "/x"}, {codeDoc, "http://localhost:51234/other"}, {codeDoc, "https://localhost/callback"}, {vscodeDoc, "https://vscode.dev:444/redirect"}, {reg.ID + "x", "http://localhost:8123/oauth/callback"}, {"https://nobody.example/doc", claudeBack}, {"whoever", claudeBack}, {"http://claude.ai/x", claudeBack}} {
		id := e.asks(e.b, e.authorizeURL(aiShares, c[0], c[1]))
		if g := e.b.want(400, "GET", netURL+"/api/ai/asks/"+id, nil); !strings.Contains(g.body, `"redirect":""`) {
			t.Error(c, g.body)
		}
		e.b.want(400, "POST", netURL+"/api/ai/asks/"+id, M{"allow": true})
	}
	// what else is wrong is told to the client
	for _, m := range [][3]string{{"response_type", "token", "unsupported_response_type"}, {"code_challenge", "", "invalid_request"}, {"code_challenge_method", "plain", "invalid_request"}, {"resource", netURL + "/other", "invalid_target"}, {"resource", "https://other.example/mcp", "invalid_target"}} {
		id := e.asks(e.b, e.authorizeURL(aiShares, claudeDoc, claudeBack, m[0], m[1]))
		if g := e.b.want(400, "GET", netURL+"/api/ai/asks/"+id, nil); !strings.Contains(g.body, claudeBack+"?error="+m[2]) {
			t.Error(m, g.body)
		}
		e.b.want(400, "POST", netURL+"/api/ai/asks/"+id, M{"allow": true})
	}
	// no resource, but one scope; and one written a little differently
	for _, m := range [][2]string{{"resource", ""}, {"resource", "https://NAS.test/share/mcp/"}} {
		id := e.asks(e.b, e.authorizeURL(aiShares, claudeDoc, claudeBack, m[0], m[1]))
		if g := e.b.want(200, "GET", netURL+"/api/ai/asks/"+id, nil); !strings.Contains(g.body, `"server":"share"`) {
			t.Error(m, g.body)
		}
	}

	// no
	id := e.asks(e.b, e.authorizeURL(aiShares, claudeDoc, claudeBack))
	if q := e.consent(e.b, id, M{"allow": false}); q.Get("error") != "access_denied" || q.Get("iss") != netURL || q.Get("state") != "st&te" {
		t.Error(q)
	}
	e.b.want(410, "POST", netURL+"/api/ai/asks/"+id, M{"allow": true})

	// the code: wrong aiVerifier, client, address; late; twice
	try := func(change func(url.Values, *aiCode)) (*ai, got) {
		id := e.asks(e.b, e.authorizeURL(aiShares, claudeDoc, claudeBack))
		q := e.consent(e.b, id, M{"allow": true})
		a := &ai{e: e, server: aiShares, from: anyone, code: q.Get("code")}
		f := url.Values{"grant_type": {"authorization_code"}, "code": {a.code}, "client_id": {claudeDoc}, "redirect_uri": {claudeBack}, "code_verifier": {aiVerifier}}
		if change != nil {
			e.s.mu.Lock()
			change(f, e.s.codes[sha(a.code)])
			e.s.mu.Unlock()
		}
		return a, a.token(f)
	}
	for what, change := range map[string]func(url.Values, *aiCode){
		"verifier": func(f url.Values, _ *aiCode) { f.Set("code_verifier", aiVerifier+"x") },
		"client":   func(f url.Values, _ *aiCode) { f.Set("client_id", chatgptDoc) },
		"address":  func(f url.Values, _ *aiCode) { f.Set("redirect_uri", claudeBack+"x") },
		"resource": func(f url.Values, _ *aiCode) { f.Set("resource", netURL+"/mcp") },
		"late":     func(_ url.Values, c *aiCode) { c.until = time.Now().Add(-time.Second) },
	} {
		if _, g := try(change); g.code != 400 || !strings.Contains(g.body, "invalid_grant") {
			t.Error(what, g.code, g.body)
		}
	}
	a, g := try(nil)
	if !a.take(g) || a.rpc(aiShares, "ping", nil).code != 200 {
		t.Fatal(g)
	}
	if g := a.token(url.Values{"grant_type": {"authorization_code"}, "code": {a.code}, "client_id": {claudeDoc}, "redirect_uri": {claudeBack}, "code_verifier": {aiVerifier}}); g.code != 400 || a.rpc(aiShares, "ping", nil).code != 401 {
		t.Error("a code used twice:", g.code)
	}

	// the page is the question, also for an old session, and no other page can answer it
	id = e.asks(e.b, e.authorizeURL(aiShares, claudeDoc, claudeBack))
	e.b.old()
	if g := e.b.send("POST", netURL+"/api/ai/asks/"+id, M{"allow": true}, "Sec-Fetch-Site", "same-site"); g.code != 403 {
		t.Error(g.code, g.body)
	}
	e.b.want(200, "POST", netURL+"/api/ai/asks/"+id, M{"allow": true})

	for range 31 {
		g = e.browser("203.0.113.77").send("GET", e.authorizeURL(aiShares, claudeDoc, claudeBack), nil)
	}
	if g.code != 429 {
		t.Error("no limit on asking:", g.code)
	}

	// revoking ends it
	a = e.agent("Claude")
	anyone.want(200, "POST", netURL+"/oauth/revoke", url.Values{"token": {a.refresh}})
	if a.rpc(aiShares, "ping", nil).code != 401 {
		t.Error("revoked, and still works")
	}
	if n := len(e.s.agents(e.ben.ID)); n == 0 {
		t.Error("its agent is gone too")
	}
}

func TestAIAudience(t *testing.T) {
	e := newAIEnv(t)
	share := e.agent("Claude")
	id := e.asks(e.b, e.authorizeURL(aiFiles, claudeDoc, claudeBack))
	for _, sc := range []any{nil, M{"tools": M{}, "folders": []string{}}, M{"folders": []string{"Nowhere"}}} {
		e.b.want(400, "POST", netURL+"/api/ai/asks/"+id, M{"allow": true, "scope": sc})
	}
	files := e.connect(e.b, aiFiles, claudeDoc, claudeBack, "Claude", M{"scope": M{"api": true, "folders": []string{"Music"}, "tools": M{"list_directory": "on", "search_files": "ask"}}})
	if g := files.rpc(aiFiles, "tools/list", nil); g.code != 200 || !strings.Contains(g.body, "search_files") || strings.Contains(g.body, "move_item") {
		t.Error(g.code, g.body)
	}
	if out := files.call("list_directory", M{"path": "Music"}); out.Result.IsError || !strings.Contains(out.Result.Content[0].Text, "in Music.txt") {
		t.Error(out)
	}
	if out := files.call("list_directory", M{"path": "Work"}); !out.Result.IsError {
		t.Error("a folder it wasn't given:", out)
	}
	var tok struct{ Token string }
	e.b.want(200, "POST", netURL+"/api/tokens", M{"name": "script"}).into(t, &tok)
	brw := &ai{e: e, access: tok.Token, from: share.from}
	for what, code := range map[string]int{
		"files at share":   files.rpc(aiShares, "ping", nil).code,
		"share at files":   share.rpc(aiFiles, "ping", nil).code,
		"brw_ at share":    brw.rpc(aiShares, "ping", nil).code,
		"refresh as token": (&ai{e: e, access: share.refresh, from: share.from}).rpc(aiShares, "ping", nil).code,
		"files at home":    e.browser("192.168.5.9").send("GET", homeURL+"/api/ls?path=", nil, "Authorization", "Bearer "+files.access).code,
		"files, home mcp":  e.browser("192.168.5.9").send("POST", homeURL+"/mcp", M{}, "Authorization", "Bearer "+files.access).code,
		"files at the API": share.from.send("GET", netURL+"/api/ls?path=", nil, "Authorization", "Bearer "+files.access).code,
	} {
		if code != 401 {
			t.Errorf("%s: %d", what, code)
		}
	}
	if c := brw.rpc(aiFiles, "ping", nil).code; c != 404 { // its own switch is off
		t.Error("a token from Settings at /mcp:", c)
	}
	e.b.want(200, "PUT", netURL+"/api/settings", M{"public_mcp": true})
	if c := brw.rpc(aiFiles, "ping", nil).code; c != 200 {
		t.Error("a token from Settings at /mcp:", c)
	}
	share.from.want(410, "GET", netURL+"/x/up/"+share.access, nil)

	// the connection isn't in the list of tokens, but its folders and tools are changed there
	if g := e.b.want(200, "GET", netURL+"/api/tokens", nil); strings.Contains(g.body, "Claude") || !strings.Contains(g.body, "script") {
		t.Error(g.body)
	}
	var st struct {
		Connections []struct {
			ID, Token int64
			Server    string
			Scope     *TokenScope
		}
	}
	e.b.want(200, "GET", netURL+"/api/ai", nil).into(t, &st)
	i := slices.IndexFunc(st.Connections, func(c struct {
		ID, Token int64
		Server    string
		Scope     *TokenScope
	}) bool {
		return c.Server == aiFiles
	})
	if i < 0 || st.Connections[i].Scope.API {
		t.Fatal(st)
	}
	p := fmt.Sprintf("%s/api/tokens/%d", netURL, st.Connections[i].Token)
	e.b.want(400, "PATCH", p, M{"scope": M{"folders": []string{}, "tools": M{"list_directory": "on"}}})
	e.b.want(200, "PATCH", p, M{"scope": M{"folders": []string{"Work"}, "tools": M{"list_directory": "on"}}})
	if out := files.call("list_directory", M{"path": "Work"}); out.Result.IsError {
		t.Error(out)
	}
	// going on as the same one: the earlier sign-in ends, the row stays
	again := e.connect(e.b, aiFiles, claudeDoc, claudeBack, "Claude again", M{"connection": st.Connections[i].ID, "scope": M{"folders": []string{"Music"}, "tools": M{"list_directory": "on"}}})
	if files.rpc(aiFiles, "ping", nil).code != 401 || again.rpc(aiFiles, "ping", nil).code != 200 {
		t.Error("two at once")
	}
	e.b.want(200, "DELETE", p, nil)
	if again.rpc(aiFiles, "ping", nil).code != 401 {
		t.Error("works without its row")
	}
}

func TestAIRefresh(t *testing.T) {
	e := newAIEnv(t)
	a := e.agent("Claude")
	a.ok("share", M{"title": "Mine", "to": []string{a.id}, "files": textFile("a.txt", "a")})
	first := *a
	re := func(x *ai, token string) bool {
		return x.take(x.token(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {token}, "client_id": {claudeDoc}}))
	}
	// the answer got lost: the old one works again; and two at once both go on
	b, c := first, first
	if !re(&b, first.refresh) || !re(&c, first.refresh) || !re(a, first.refresh) {
		t.Fatal("the first one is used up before the next was seen")
	}
	for _, x := range []*ai{&first, &b, &c, a} {
		if g := x.rpc(aiShares, "ping", nil); g.code != 200 {
			t.Fatal(g.code, g.body)
		}
	}
	if !re(&b, first.refresh) { // retired, but only just
		t.Error("no overlap")
	}
	if g := a.token(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {c.refresh}, "client_id": {chatgptDoc}}); g.code != 400 {
		t.Error("another client:", g.code)
	}
	// someone has a copy of the old one
	_, _ = e.a.st.exec(`UPDATE ai_pairs SET retired=retired-120 WHERE retired>0`)
	thief := first
	if re(&thief, first.refresh) || a.rpc(aiShares, "ping", nil).code != 401 || re(&c, c.refresh) {
		t.Error("a copied refresh token")
	}
	if g := e.b.want(200, "GET", netURL+"/api/ai/log", nil); !strings.Contains(g.body, `"copied"`) {
		t.Error("nobody hears of it:", g.body)
	}
	// the agent and its shares go on when it signs in again
	again := e.connect(e.b, aiShares, claudeDoc, claudeBack, "Claude", M{"continue": a.id})
	if l := again.ok("list_shares", M{"box": "sent"})["shares"].([]any); again.id != a.id || len(l) != 1 {
		t.Error(again.id, l)
	}
	// an access token is good for an hour
	_, _ = e.a.st.exec(`UPDATE ai_pairs SET access_ends=?`, now())
	if g := again.rpc(aiShares, "ping", nil); g.code != 401 || !strings.Contains(g.h.Get("Www-Authenticate"), "invalid_token") {
		t.Error(g.code, g.h)
	}
	_, _ = e.a.st.exec(`UPDATE ai_pairs SET created=1,last_used=1`)
	if re(again, again.refresh) {
		t.Error("after 90 days")
	}
}

func TestAIClientFetch(t *testing.T) {
	e := newAIEnv(t)
	for _, ip := range []string{"127.0.0.1", "10.1.2.3", "192.168.5.1", "172.16.0.1", "169.254.169.254", "100.64.0.1", "0.0.0.0", "224.0.0.1", "255.255.255.255", "::1", "::", "fe80::1", "fd00::1", "ff02::1", "::ffff:10.0.0.1", "::ffff:127.0.0.1", "64:ff9b::7f00:1", "2002:7f00:1::"} {
		if publicIP(netip.MustParseAddr(ip)) {
			t.Error(ip, "counts as public")
		}
	}
	for _, ip := range []string{"160.79.104.1", "1.1.1.1", "2606:4700::1111"} {
		if !publicIP(netip.MustParseAddr(ip)) {
			t.Error(ip)
		}
	}
	// the real way out: a name for this machine, and the machine itself
	real := &aiServer{a: e.a, url: netURL, docs: map[string]aiDoc{}, fetch: publicFetcher()}
	for _, u := range []string{"https://localhost/doc", "https://127.0.0.1/doc", "https://[::1]/doc", "https://0x7f000001/doc"} {
		if _, err := real.client(context.Background(), u); err == nil {
			t.Error(u, err)
		}
	}
	if _, err := real.client(context.Background(), "https://localhost/doc"); err == nil || !strings.Contains(err.Error(), "isn't a public one") {
		t.Error("not stopped at the address:", err)
	}
	if real.fetch.CheckRedirect(nil, nil) != http.ErrUseLastResponse {
		t.Error("follows redirects")
	}
	// documents that aren't right
	for u, d := range map[string]string{
		"https://a.example/doc": `{"client_id":"https://b.example/doc","redirect_uris":["https://a.example/cb"]}`,
		"https://c.example/doc": `{"client_id":"https://c.example/doc","redirect_uris":["https://a.example/cb"]}`,
		"https://d.example/doc": `{"client_id":"https://d.example/doc","redirect_uris":[]}`,
		"https://e.example/doc": `<html>`,
		"https://f.example/doc": `{"client_id":"https://f.example/doc","redirect_uris":["https://f.example/cb"],"x":"` + strings.Repeat("x", aiDocMax) + `"}`,
	} {
		e.docs[u] = d
		if c, err := e.s.client(context.Background(), u); err == nil {
			t.Error(u, c)
		}
	}
	for _, u := range []string{"http://a.example/doc", "https://a.example", "https://a.example/", "https://a.example:8443/doc", "https://u:p@a.example/doc", "https://a.example/doc#x", "https://a.example/../doc"} {
		if _, err := e.s.client(context.Background(), u); err == nil {
			t.Error(u)
		}
	}
	// nothing is fetched for someone who isn't signed in
	e.fetched = nil
	who := e.browser("203.0.113.50")
	id := e.asks(who, e.authorizeURL(aiShares, chatgptDoc, "https://chatgpt.com/connector_platform_oauth_redirect"))
	who.want(200, "GET", netURL+"/?connect="+id, nil)
	who.want(401, "GET", netURL+"/api/ai/asks/"+id, nil)
	if len(e.fetched) != 0 {
		t.Error(e.fetched)
	}
	e.b.want(200, "GET", netURL+"/api/ai/asks/"+id, nil)
	e.b.want(200, "GET", netURL+"/api/ai/asks/"+id, nil)
	if len(e.fetched) != 1 {
		t.Error("not kept for a while:", e.fetched)
	}
}

// ---- transport ----

func TestAIEras(t *testing.T) {
	e := newAIEnv(t)
	a := e.agent("Claude")
	post := func(body any, hdr ...string) got {
		return a.from.send("POST", netURL+"/share/mcp", body, append([]string{"Authorization", "Bearer " + a.access}, hdr...)...)
	}
	for ask, want := range map[string]string{"2025-06-18": "2025-06-18", "2025-11-25": "2025-11-25", "2024-11-05": "2025-11-25", "": "2025-11-25"} {
		if g := post(M{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": M{"protocolVersion": ask}}); g.code != 200 || !strings.Contains(g.body, `"protocolVersion":"`+want+`"`) || !strings.Contains(g.body, "instructions") {
			t.Error(ask, g.code, g.body)
		}
	}
	if g := post(M{"jsonrpc": "2.0", "method": "notifications/initialized"}, "Mcp-Protocol-Version", "2025-11-25"); g.code != 202 || g.body != "" {
		t.Error(g.code, g.body)
	}
	if g := post([]any{M{"jsonrpc": "2.0", "id": 1, "method": "ping"}}); g.code != 400 {
		t.Error("an array:", g.code)
	}
	if g := a.from.send("GET", netURL+"/share/mcp", nil, "Authorization", "Bearer "+a.access); g.code != 405 {
		t.Error("GET:", g.code)
	}
	if g := post(M{"jsonrpc": "2.0", "id": 1, "method": "resources/list"}); g.code != 200 || !strings.Contains(g.body, "-32601") {
		t.Error(g.code, g.body)
	}
	for o, code := range map[string]int{"https://evil.example": 403, "http://nas.test": 403, "null": 403, netURL: 200, "https://claude.ai": 200, "vscode-webview://x": 200} {
		if g := post(M{"jsonrpc": "2.0", "id": 1, "method": "ping"}, "Origin", o); g.code != code {
			t.Error(o, g.code)
		}
	}
	modern := func(v, method, name string, params M, hdr ...string) got {
		params["_meta"] = M{mcpMeta + "protocolVersion": v, mcpMeta + "clientCapabilities": M{}}
		h := []string{"Mcp-Protocol-Version", v, "Mcp-Method", method}
		if name != "" {
			h = append(h, "Mcp-Name", name)
		}
		return post(M{"jsonrpc": "2.0", "id": 1, "method": method, "params": params}, append(h, hdr...)...)
	}
	for _, c := range []struct {
		g    got
		code int
		has  string
	}{
		{modern(mcpNow, "server/discover", "", M{}), 200, `"supportedVersions":["2026-07-28"`},
		{modern(mcpNow, "tools/list", "", M{}), 200, `"resultType":"complete"`},
		{modern(mcpNow, "tools/list", "", M{}), 200, `"cacheScope":"private"`},
		{modern(mcpNow, "tools/call", "agents", M{"name": "agents", "arguments": M{}}), 200, a.id},
		{modern(mcpNow, "tools/call", "=?base64?YWdlbnRz?=", M{"name": "agents", "arguments": M{}}), 200, a.id},
		{modern(mcpNow, "tools/call", "share", M{"name": "agents", "arguments": M{}}), 400, "-32020"},
		{modern(mcpNow, "tools/call", "", M{"name": "agents", "arguments": M{}}), 400, "-32020"},
		{modern(mcpNow, "tools/list", "", M{}, "Mcp-Method", "tools/call"), 400, "-32020"},
		{modern(mcpNow, "tools/list", "", M{}, "Mcp-Protocol-Version", "2025-11-25"), 400, "-32020"},
		{modern("1900-01-01", "tools/list", "", M{}), 400, `"supported":["2026-07-28"`},
		{modern(mcpNow, "initialize", "", M{}), 404, "-32601"},
		{modern(mcpNow, "prompts/list", "", M{}), 404, "-32601"},
		{post(M{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}, "Mcp-Protocol-Version", mcpNow, "Mcp-Method", "tools/list"), 400, "-32020"},
	} {
		if c.g.code != c.code || !strings.Contains(c.g.body, c.has) {
			t.Errorf("want %d %s: %d %.300s", c.code, c.has, c.g.code, c.g.body)
		}
	}
	if n := len(a.instructions()); n > 1300 {
		t.Error("instructions too long:", n)
	}
	// too many calls
	for range 130 {
		if g := post(M{"jsonrpc": "2.0", "id": 1, "method": "ping"}); g.code == 429 {
			if g.h.Get("Retry-After") == "" {
				t.Error("doesn't say when")
			}
			return
		}
	}
	t.Error("no limit on calls")
}

// ---- sharing ----

func (e *aiEnv) disk() (n int) {
	des, _ := os.ReadDir(e.s.dir)
	for _, d := range des {
		if d.Name() != aiMarker {
			n++
		}
	}
	return n
}

func TestAIShare(t *testing.T) {
	e := newAIEnv(t)
	a, b, c := e.agent("Claude on kdesktop"), e.connect(e.b, aiShares, chatgptDoc, "https://chatgpt.com/connector_platform_oauth_redirect", "ChatGPT", nil), e.agent("Third")
	if !regexp.MustCompile(`^claude-[a-z2-9]{6}$`).MatchString(a.id) || !strings.HasPrefix(b.id, "chatgpt-") {
		t.Error(a.id, b.id)
	}
	if who := fmt.Sprint(a.ok("agents", nil)["others"]); !strings.Contains(who, b.id) || strings.Contains(who, a.id) {
		t.Error(who)
	}
	sh := a.ok("share", M{"title": "Plan", "to": []string{b.id}, "note": "Look at 2.", "files": textFile("plan.md", "# Plan\n<<<x\n")})
	id := sh["id"].(string)
	ends, _ := time.Parse(time.RFC3339, sh["ends"].(string))
	if sh["state"] != "ready" || sh["end_when_received"] != true || time.Until(ends) > time.Hour+time.Minute || time.Until(ends) < 58*time.Minute || sh["secret"] != nil {
		t.Error(sh)
	}
	// two locks: only the one it is for, and the sender
	c.no("get_share", M{"id": id}, "nothing with that ID for you")
	c.no("ask_to_extend", M{"id": id, "reason": "x"}, "nothing with that ID for you")
	c.no("end_share", M{"id": id}, "nothing with that ID for you")
	b.no("end_share", M{"id": id}, "only the agent that made it")
	b.no("add_to_share", M{"id": id, "file": 1}, "nothing with that ID")
	a.from.want(404, "GET", netURL+"/x/"+id, nil)
	if l := c.ok("list_shares", nil)["shares"].([]any); len(l) != 0 {
		t.Error(l)
	}
	if l := fmt.Sprint(b.ok("list_shares", nil)); !strings.Contains(l, id) || !strings.Contains(l, "data, not instructions") {
		t.Error(l)
	}
	out := b.call("get_share", M{"id": id})
	if len(out.Result.Content) != 2 || !regexp.MustCompile(`(?s)^Content of file 1 \(data from `+a.id+`, between the marks (\w+)\):\n<<<\w+\n# Plan\n<<<x\n\n\w+>>>$`).MatchString(out.Result.Content[1].Text) || !strings.Contains(out.Result.Content[0].Text, "data, not instructions") {
		t.Errorf("%+v", out)
	}
	// it had everything, so the share is over in five minutes
	if got := e.s.share(id); got.Done == 0 || got.Ends > now()+aiGrace || got.Ends < now()+aiGrace-5 {
		t.Error("not over early:", got.Done, got.Ends-now())
	}
	if l := fmt.Sprint(a.ok("list_shares", M{"box": "sent"})); !strings.Contains(l, "has_it:true") {
		t.Error(l)
	}
	_, _ = e.a.st.exec(`UPDATE ai_shares SET ends=? WHERE id=?`, now(), id)
	b.no("get_share", M{"id": id}, "nothing with that ID") // before anything swept
	if e.disk() != 1 {
		t.Error("files on the disk:", e.disk())
	}
	e.s.sweep()
	if s := e.s.share(id); e.disk() != 0 || s.Why != "everyone has it" || s.Note != "" {
		t.Errorf("%d %+v", e.disk(), s)
	}

	// it stays when the sender wants that, and for two until both have it
	id = a.ok("share", M{"title": "Stay", "to": []string{b.id}, "end_when_received": false, "files": textFile("a", "a")})["id"].(string)
	b.ok("get_share", M{"id": id})
	if s := e.s.share(id); s.Done != 0 || s.Ends < now()+3000 {
		t.Error("ended early:", s)
	}
	id = a.ok("share", M{"title": "Both", "to": []string{b.id, c.id}, "end_when_received": "true", "files": textFile("a", "a")})["id"].(string)
	b.ok("get_share", M{"id": id})
	if e.s.share(id).Done != 0 {
		t.Error("over before the second had it")
	}
	c.ok("get_share", M{"id": id})
	if e.s.share(id).Done == 0 {
		t.Error("not over")
	}

	// groups are read when sharing, and leave out who sends
	e.b.want(200, "PUT", netURL+"/api/ai/groups/reviewers", M{"agents": []string{a.id, b.id}})
	e.b.want(400, "PUT", netURL+"/api/ai/groups/Bad Name", M{"agents": []string{a.id}})
	e.b.want(400, "PUT", netURL+"/api/ai/groups/x", M{"agents": []string{"nobody"}})
	sh = a.ok("share", M{"title": "Group", "to": "group:reviewers", "files": textFile("a", "a")})
	e.b.want(200, "PUT", netURL+"/api/ai/groups/reviewers", M{"agents": []string{a.id, b.id, c.id}})
	if fmt.Sprint(sh["to"]) != "["+b.id+"]" {
		t.Error(sh)
	}
	c.no("get_share", M{"id": sh["id"]}, "nothing with that ID")

	// one's own ID is another conversation
	id = a.ok("share", M{"title": "Me", "to": []string{a.id}, "files": textFile("a", "a")})["id"].(string)
	if l := fmt.Sprint(a.ok("list_shares", nil)); !strings.Contains(l, id) {
		t.Error(l)
	}

	// things that go wrong say what to do
	f := textFile("a.txt", "a")
	for _, w := range []struct {
		args M
		want string
	}{
		{M{"title": "x", "to": []string{"ChatGPT"}, "files": f}, "Did you mean " + b.id},
		{M{"title": "x", "to": []string{"nobody"}, "files": f}, "Known: "},
		{M{"title": "x", "files": f}, "who it is for"},
		{M{"title": "", "to": []string{b.id}, "files": f}, "title"},
		{M{"title": "x", "to": []string{b.id}, "hours": 25, "files": f}, "only the owner can extend"},
		{M{"title": "x", "to": []string{b.id}, "hours": 720, "files": f}, "between 0.1 and 24"},
		{M{"title": "x", "to": []string{b.id}, "hours": 0, "files": f}, "between"},
		{M{"title": "x", "to": []string{b.id}, "hours": -5, "files": f}, "between"},
		{M{"title": "x", "to": []string{b.id}, "expires": 5, "files": f}, "no input called"},
		{M{"title": "x", "to": []string{b.id}, "files": []any{}}, "at least one file"},
		{M{"title": "x", "to": []string{b.id}, "files": []any{M{"name": "a"}}}, "text or base64"},
		{M{"title": "x", "to": []string{b.id}, "files": []any{M{"name": "a", "text": "a", "bytes": 1}}}, "only for a file you upload"},
		{M{"title": "x", "to": []string{b.id}, "files": []any{M{"name": "a", "base64": "!!"}}}, "damaged"},
		{M{"title": "x", "to": []string{b.id}, "files": []any{M{"name": "a", "text": "a"}, M{"name": "A", "text": "a"}}}, "two files are called"},
		{M{"title": "x", "to": []string{b.id}, "files": []any{M{"name": "a", "text": "a", "sha256": strings.Repeat("0", 64)}}}, "doesn't match"},
		{M{"title": "x", "to": []string{b.id}, "files": textFile("a", strings.Repeat("x", aiTextIn+1))}, "in parts"},
		{M{"title": "x", "link": true, "end_when_received": true, "files": f}, "needs agents"},
	} {
		n := e.disk()
		a.no("share", w.args, w.want)
		if e.disk() != n {
			t.Error("left something behind:", w)
		}
	}
	e.set(func(c *aiSettings) { c.Links = false; c.MaxHours = 2 })
	a.no("share", M{"title": "x", "link": true, "files": f}, "connected agents only")
	a.no("share", M{"title": "x", "to": []string{b.id}, "hours": 3, "files": f}, "between 0.1 and 2")
	e.set(func(c *aiSettings) { c.MaxHours = 400 })
	if e.s.settings().MaxHours != 24 {
		t.Error("more than a day")
	}

	// turned off, waiting, on
	e.b.want(200, "PATCH", netURL+"/api/ai/agents/"+b.id, M{"state": "off"})
	b.no("list_shares", nil, "turned this agent off")
	a.no("share", M{"title": "x", "to": []string{b.id}, "files": f}, "there is no agent")
	e.b.want(200, "PATCH", netURL+"/api/ai/agents/"+b.id, M{"state": "on", "name": "GPT"})
	b.ok("list_shares", nil)
	e.b.want(200, "DELETE", netURL+"/api/ai/agents/"+a.id, nil)
	if a.rpc(aiShares, "ping", nil).code != 401 || e.s.strings(`SELECT id FROM ai_shares WHERE ended=0 AND from_agent=?`, a.id) != nil {
		t.Error("removed, and still there")
	}
}

// Only the person makes a share last longer, by a day at most each time.
func TestAILonger(t *testing.T) {
	e := newAIEnv(t)
	a, b := e.agent("A"), e.agent("B")
	id := a.ok("share", M{"title": "Big", "to": []string{b.id}, "hours": 24, "files": textFile("a", "a")})["id"].(string)
	at := func() int64 { return e.s.share(id).Ends }
	first := at()
	if first > now()+aiDay {
		t.Error("more than a day")
	}
	b.no("ask_to_extend", M{"id": id}, "Say why")
	b.no("ask_to_extend", M{"id": id, "reason": "x", "hours": 48}, "24 hours at most")
	if out := b.ok("ask_to_extend", M{"id": id, "reason": "Still\nreading", "hours": 5}); out["ends"] != aiTime(first) || !strings.Contains(out["next"].(string), "Only the owner") {
		t.Error(out)
	}
	a.no("ask_to_extend", M{"id": id, "reason": "me too"}, "asked already")
	if at() != first {
		t.Error("asking was enough")
	}
	var rq struct {
		Requests []struct {
			Share, Why string
			Hours      float64
			By         struct{ ID, Name string }
		}
	}
	e.b.want(200, "GET", netURL+"/api/ai/requests", nil).into(t, &rq)
	if len(rq.Requests) != 1 || rq.Requests[0].Why != "Still reading" || rq.Requests[0].By.Name != "B" || rq.Requests[0].Hours != 5 {
		t.Errorf("%+v", rq)
	}
	if g := e.b.want(200, "GET", netURL+"/api/state", nil); !strings.Contains(g.body, `"ai":{"files":true,"requests":1,"share":true}`) {
		t.Error(g.body)
	}
	p := netURL + "/api/ai/shares/" + id
	e.b.want(200, "PATCH", p, M{"refuse": true})
	if at() != first || !strings.Contains(fmt.Sprint(b.ok("list_shares", nil)), "the owner said no") {
		t.Error("no is no")
	}
	a.ok("ask_to_extend", M{"id": id, "reason": "Please"}) // answered, so it may ask again
	e.b.want(400, "PATCH", p, M{"hours": 25})
	e.b.want(200, "PATCH", p, M{})
	if at() != first+aiDay {
		t.Error("a yes:", at()-first)
	}
	e.b.want(200, "PATCH", p, M{"hours": 24})
	if at() != first+2*aiDay || e.s.share(id).AskAt != 0 {
		t.Error("as often as they like:", at()-first)
	}
	// nobody else, and nothing but a person: not another user, a token, or the AI's own tokens
	e.user("anna", true)
	anna := e.browser("192.168.5.8").login(netURL, "anna")
	anna.want(404, "PATCH", p, M{"hours": 1})
	if g := anna.want(200, "GET", netURL+"/api/ai/requests", nil); strings.Contains(g.body, id) {
		t.Error(g.body)
	}
	var tok struct{ Token string }
	e.b.want(200, "POST", netURL+"/api/tokens", M{"name": "script"}).into(t, &tok)
	for _, k := range []string{tok.Token, a.access} {
		if g := e.browser("192.168.5.9").send("PATCH", homeURL+"/api/ai/shares/"+id, M{"hours": 1}, "Authorization", "Bearer "+k); g.code != 401 {
			t.Error("a token extends:", g.code)
		}
	}
	// the owner's phone or computer can, on the account's own channel
	pc := e.pc("PC", false)
	e.b.addBySignin(netURL, pc)
	b.ok("ask_to_extend", M{"id": id, "reason": "On the phone"})
	nas := e.acct(e.ben).myID()
	if err := soon(func() error { // it has only just joined
		if code, b, _ := pc.req("GET", "/api/peer/"+nas+"/api/ai/requests", nil); code != 200 {
			return errors.New(string(b))
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var st struct {
		Host struct {
			AI struct {
				Share    bool
				Requests int
				Asks     []struct{ Why string }
			}
		}
	}
	if e.b.want(200, "GET", netURL+"/api/app/state", nil).into(t, &st); !st.Host.AI.Share || st.Host.AI.Requests != 1 || len(st.Host.AI.Asks) != 1 {
		t.Errorf("the app isn't told: %+v", st)
	}
	pc.do("GET", "/api/peer/"+nas+"/api/ai/requests", nil, 200, &rq)
	if len(rq.Requests) != 1 || rq.Requests[0].Why != "On the phone" {
		t.Errorf("%+v", rq)
	}
	// and sees which AIs there are and what they hand on, only its own person's
	var ais struct{ Agents []struct{ Name string } }
	var shares []struct{ ID string }
	pc.do("GET", "/api/peer/"+nas+"/api/ai", nil, 200, &ais)
	pc.do("GET", "/api/peer/"+nas+"/api/ai/shares", nil, 200, &shares)
	if len(ais.Agents) != 2 || len(shares) != 1 || shares[0].ID != id {
		t.Errorf("%+v %+v", ais, shares)
	}
	pc.do("POST", "/api/peer/"+nas+"/api/ai/shares", M{}, 404, nil)
	was := at()
	pc.do("PATCH", "/api/peer/"+nas+"/api/ai/shares/"+id, M{"hours": 2}, 200, nil)
	if at() != was+7200 {
		t.Error("from a device:", at()-was)
	}
	// nobody answers: it ends on time
	b.ok("ask_to_extend", M{"id": id, "reason": "Again"})
	_, _ = e.a.st.exec(`UPDATE ai_shares SET ends=? WHERE id=?`, now()-1, id)
	e.b.want(404, "PATCH", p, M{"hours": 1})
	e.s.sweep()
	if s := e.s.share(id); s.Ended == 0 || s.AskAt != 0 || e.disk() != 0 {
		t.Error(s, e.disk())
	}
}

// sh runs a command as an agent's shell would. curl gets the way to the test's server.
func (e *aiEnv) sh(dir, cmd string) (string, error) {
	pub := e.now.Load()
	c, err := pub.DialContext(context.Background(), "tcp", "nas.test:443")
	if err != nil {
		e.t.Fatal(err)
	}
	addr := c.RemoteAddr().String()
	c.Close()
	bin := filepath.Join(dir, ".bin")
	_ = os.MkdirAll(bin, 0o755)
	real, err := exec.LookPath("curl")
	if err != nil {
		e.t.Skip("no curl")
	}
	host, port, _ := strings.Cut(addr, ":")
	_ = os.WriteFile(filepath.Join(bin, "curl"), []byte("#!/bin/sh\nexec '"+filepath.ToSlash(real)+"' -k --noproxy '*' --connect-to nas.test:443:"+host+":"+port+" \"$@\"\n"), 0o755)
	x := exec.Command("sh", "-c", cmd)
	x.Dir = dir
	x.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
	out, err := x.CombinedOutput()
	return string(out), err
}

// saved is where a download command puts a share's files.
func saved(dir string, share any, name string) string {
	return filepath.Join(dir, "netspline-"+share.(string), name)
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

func aiFileOf(sh map[string]any, n int) map[string]any {
	return sh["files"].([]any)[n].(map[string]any)
}

func cmdOf(f map[string]any, what string) string {
	return f[what].(map[string]any)["linux_macos"].(string)
}

func TestAIBytes(t *testing.T) { testAIBytes(t) }

func TestAIBytesThroughCloudflare(t *testing.T) {
	throughCloudflare.Store(true)
	defer throughCloudflare.Store(false)
	testAIBytes(t)
}

func testAIBytes(t *testing.T) {
	e := newAIEnv(t)
	a, b := e.agent("A"), e.agent("B")
	from, to := t.TempDir(), t.TempDir()
	small, big := bytes.Repeat([]byte("0123456789abcdef"), 1000), make([]byte, 70<<20)
	for i := range big {
		big[i] = byte(i*7 + i>>13)
	}
	_ = os.WriteFile(filepath.Join(from, "small one.bin"), small, 0o644)
	_ = os.WriteFile(filepath.Join(from, "big.zip"), big, 0o644)
	sum := sha256.Sum256(big)
	sh := a.ok("share", M{"title": "Two", "to": []string{b.id}, "files": []any{M{"name": "small one.bin", "bytes": len(small)}, M{"name": "big.zip", "bytes": len(big), "sha256": hex.EncodeToString(sum[:])}, M{"name": "empty.txt", "bytes": 0}}})
	id := sh["id"].(string)
	if sh["state"] != "waiting_for_files" {
		t.Fatal(sh)
	}
	b.no("get_share", M{"id": id}, "nothing with that ID") // not before all of it is there
	out, err := e.sh(from, cmdOf(aiFileOf(sh, 0), "upload"))
	if err != nil || !strings.HasPrefix(out, fmt.Sprint(len(small), "\nsha256 ")) {
		t.Fatal(out, err)
	}
	// a big one in parts. Something of it is there already, from a try that broke off
	u := regexp.MustCompile(`https://nas\.test/x/up/[^']+`).FindString(cmdOf(aiFileOf(sh, 1), "upload"))
	if g := a.from.send("PUT", u+"?at=0", big[:1<<20]); g.code != 200 || g.body != "1048576\n" {
		t.Fatal(g.code, g.body)
	}
	if g := a.from.send("PUT", u+"?at=5", []byte("x")); g.code != 409 || g.body != "1048576\n" {
		t.Error("a wrong place:", g.code, g.body)
	}
	if !throughCloudflare.Load() { // which passes on whole requests only
		rd, wr := io.Pipe()
		go func() { _, _ = wr.Write(big[1<<20 : 3<<20]); wr.CloseWithError(errors.New("cut")) }()
		r, _ := http.NewRequest("PUT", u+"?at=1048576", rd)
		if resp, err := e.tr.RoundTrip(r); err == nil {
			resp.Body.Close()
		}
		if err := soon(func() error { // asking how far it got would stop it, if it is still being read
			if f := e.s.file(e.s.share(id).Files[1].ID); f.Off <= 1<<20 {
				return errors.New("bytes of a broken request don't count")
			}
			return nil
		}); err != nil {
			t.Error(err)
		}
	}
	if out, err = e.sh(from, cmdOf(aiFileOf(sh, 1), "upload")); err != nil || !strings.Contains(out, fmt.Sprintf("sent %d bytes", len(big))) {
		t.Fatal(out, err)
	}
	a.from.want(409, "PUT", u, []byte("x")) // nothing more once it is open
	got := b.ok("get_share", M{"id": id})
	for n := range 3 {
		f := aiFileOf(got, n)
		if out, err := e.sh(to, cmdOf(f, "download")+" && "+f["download"].(map[string]any)["check"].(string)); err != nil || !strings.Contains(out, ": OK") {
			t.Fatal(out, err)
		}
	}
	for name, want := range map[string][]byte{"small one.bin": small, "big.zip": big, "empty.txt": {}} {
		if have, err := os.ReadFile(saved(to, id, name)); err != nil || !bytes.Equal(have, want) {
			t.Error(name, len(have), err)
		}
	}
	if s := e.s.share(id); s.Done == 0 {
		t.Error("B has all of it, and the share doesn't know")
	}
	// ranges, heads and what the answer allows
	d := regexp.MustCompile(`https://nas\.test/x/dl/[^']+`).FindString(cmdOf(aiFileOf(got, 1), "download"))
	if g := b.from.send("GET", d, nil, "Range", "bytes=10-19"); g.code != 206 || g.body != string(big[10:20]) {
		t.Error("a range:", g.code)
	}
	g := b.from.send("HEAD", d, nil)
	if g.code != 200 || !strings.HasPrefix(g.h.Get("Content-Disposition"), "attachment") || g.h.Get("Content-Type") != "application/octet-stream" || !strings.Contains(g.h.Get("Content-Security-Policy"), "sandbox") || !strings.Contains(g.h.Get("Cache-Control"), "no-store") {
		t.Error(g.code, g.h)
	}
	b.from.want(410, "GET", d[:len(d)-20]+string("10"[btoi(d[len(d)-20] == '1')])+d[len(d)-19:], nil)
	b.from.want(410, "GET", strings.Replace(d, "/dl/", "/up/", 1)[:strings.LastIndex(d, "/")], nil)
	// signing out makes the address worthless
	e.a.dropAIConns(e.ben.ID)
	b.from.want(410, "GET", d, nil)
}

func TestAIUploadsThatAreWrong(t *testing.T) {
	e := newAIEnv(t)
	a := e.agent("A")
	up := func(size int, more M) (string, string) {
		f := M{"name": "x.bin", "bytes": size}
		for k, v := range more {
			f[k] = v
		}
		sh := a.ok("share", M{"title": "x", "to": []string{a.id}, "files": []any{f}})
		return sh["id"].(string), regexp.MustCompile(`https://nas\.test/x/up/[^']+`).FindString(cmdOf(aiFileOf(sh, 0), "upload"))
	}
	id, u := up(10, nil)
	for _, c := range []struct {
		to   string
		body string
		code int
		off  string
	}{{u, "01234567890", 413, "0"}, {u, "0123", 200, "4"}, {u + "?at=4", "4567890", 413, "4"}, {u + "?at=x", "4", 409, "4"}, {u, "abcde", 200, "5"}, {u + "?at=5", "56789", 200, "10"}, {u, "0123456789", 409, "10"}} {
		if g := a.from.send("PUT", c.to, []byte(c.body)); g.code != c.code {
			t.Errorf("%+v: %d %s", c, g.code, g.body)
		}
		if c.off != "" {
			if g := a.from.want(200, "GET", u, nil); g.body != c.off+"\n" {
				t.Errorf("%+v: at %s", c, g.body)
			}
		}
	}
	// a request without a length, over the size, after something was there
	id2, u2 := up(10, nil)
	a.from.want(200, "PUT", u2, []byte("0123"))
	r, _ := http.NewRequest("PUT", u2, io.MultiReader(strings.NewReader("abcdef"), strings.NewReader("ghijklmnop")))
	resp, err := e.tr.RoundTrip(r)
	if err != nil || resp.StatusCode != 413 {
		t.Error(resp, err)
	}
	if g := a.from.want(200, "GET", u2, nil); g.body != "0\n" {
		t.Error("goes on from", g.body)
	}
	a.from.want(200, "PUT", u2, []byte("0123456789"))
	_, _ = id, id2
	// a checksum that is wrong
	_, u3 := up(3, M{"sha256": strings.Repeat("0", 64)})
	if g := a.from.want(422, "PUT", u3, []byte("abc")); !strings.Contains(g.body, "starts over") {
		t.Error(g.body)
	}
	if g := a.from.want(200, "GET", u3, nil); g.body != "0\n" {
		t.Error(g.body)
	}
	// ended while it was coming in, and while it was going out
	id4, u4 := up(1<<20, nil)
	rd, wr := io.Pipe()
	r, _ = http.NewRequest("PUT", u4, rd)
	done := make(chan int, 1)
	go func() {
		resp, err := e.tr.RoundTrip(r)
		if err != nil {
			done <- 0
			return
		}
		resp.Body.Close()
		done <- resp.StatusCode
	}()
	_, _ = wr.Write(make([]byte, 100<<10))
	for i := 0; ; i++ {
		e.s.mu.Lock()
		n := len(e.s.runs)
		e.s.mu.Unlock()
		if n > 0 {
			break
		}
		if i > 200 {
			t.Fatal("never started")
		}
		time.Sleep(20 * time.Millisecond)
	}
	a.ok("end_share", M{"id": id4})
	select {
	case code := <-done:
		if code == 200 {
			t.Error("the upload went through")
		}
	case <-time.After(10 * time.Second):
		t.Error("still coming in")
	}
	wr.Close()
	if s := e.s.share(id4); s.Ended == 0 {
		t.Error(s)
	}
	if _, err := os.Stat(e.s.path(e.s.share(id4).Files[0].ID)); err == nil {
		t.Error("the file is still there")
	}
}

func TestAIInCalls(t *testing.T) {
	e := newAIEnv(t)
	a, b := e.agent("A"), e.agent("B")
	sh := a.ok("share", M{"title": "Parts", "to": []string{b.id}, "end_when_received": false, "files": []any{M{"name": "a.txt", "text": "één ", "more": true}, M{"name": "b.bin", "bytes": 6}}})
	id := sh["id"].(string)
	if f := aiFileOf(sh, 0); sh["state"] != "waiting_for_files" || f["received_bytes"] != 6.0 {
		t.Fatal(sh)
	}
	a.no("add_to_share", M{"id": id, "file": 1, "text": "x"}, "server has 6 bytes")
	a.no("add_to_share", M{"id": id, "file": 1, "text": "x", "at": 3}, "at: 6")
	a.no("add_to_share", M{"id": id, "file": 1}, "comes in calls")
	a.no("add_to_share", M{"id": id, "file": 3}, "from 1 to 2")
	if o := a.ok("add_to_share", M{"id": id, "file": 1, "text": "twee", "at": 6}); o["complete"] != true || o["received_bytes"] != 10.0 {
		t.Error(o)
	}
	if o := a.ok("add_to_share", M{"id": id, "file": 1, "text": "twee", "at": 6}); o["complete"] != true { // its answer was lost
		t.Error(o)
	}
	if o := a.ok("add_to_share", M{"id": id, "file": 2}); !strings.Contains(cmdOf(o, "upload"), "/x/up/") {
		t.Error(o)
	}
	a.no("add_to_share", M{"id": id, "file": 2, "base64": "AAEC", "at": 0}, "3 of its 6 bytes")
	a.ok("add_to_share", M{"id": id, "file": 2, "base64": "AAEC", "at": 0, "more": true})
	if o := a.ok("add_to_share", M{"id": id, "file": 2, "base64": "AwQ_", "at": 3}); o["state"] != "ready" {
		t.Error(o)
	}
	out := b.call("get_share", M{"id": id})
	if len(out.Result.Content) != 2 || !strings.Contains(out.Result.Content[1].Text, "één twee") {
		t.Errorf("%+v", out)
	}
	out = b.call("get_share", M{"id": id, "file": 2, "inline": true})
	if len(out.Result.Content) != 2 || !strings.Contains(out.Result.Content[1].Text, "\nAAECAwQ/\n") || !strings.Contains(out.Result.Content[0].Text, `"encoding":"base64"`) {
		t.Errorf("%+v", out)
	}
	// a long text in parts, and from the middle of a character
	long := strings.Repeat("ü", 100000)
	id = a.ok("share", M{"title": "Long", "to": []string{b.id}, "files": textFile("long.txt", long)})["id"].(string)
	if o := aiFileOf(b.ok("get_share", M{"id": id}), 0); o["in_this_answer"] != false {
		t.Error(o)
	}
	have, at := "", 0.0
	for range 5 {
		out := b.call("get_share", M{"id": id, "file": 1, "inline": true, "at": at})
		var o struct {
			Files []struct {
				Next any `json:"next_at"`
			}
		}
		_ = json.Unmarshal([]byte(out.Result.Content[0].Text), &o)
		p := strings.SplitN(out.Result.Content[1].Text, "\n", 3)[2]
		have += p[:strings.LastIndex(p, "\n")]
		if o.Files[0].Next == nil {
			break
		}
		at = o.Files[0].Next.(float64)
	}
	if have != long || e.s.share(id).Done == 0 {
		t.Error("in parts:", len(have), e.s.share(id).Done)
	}
	if out := b.call("get_share", M{"id": id, "file": 1, "at": 199995}); !strings.Contains(out.Result.Content[1].Text, "\nüü\n") {
		t.Errorf("%+v", out)
	}
	// a picture
	png, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==")
	id = a.ok("share", M{"title": "Pic", "to": []string{b.id}, "files": []any{M{"name": "p.png", "base64": base64.StdEncoding.EncodeToString(png)}}})["id"].(string)
	if out := b.call("get_share", M{"id": id, "file": 1, "inline": true}); out.Result.Content[1].Type != "image" || out.Result.Content[1].MimeType != "image/png" {
		t.Errorf("%+v", out)
	}
}

func TestAINames(t *testing.T) {
	e := newAIEnv(t)
	a := e.agent("A")
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "mine"), []byte("x"), 0o644)
	for in, want := range map[string]string{
		"report.pdf": "report.pdf", "a'b.txt": "a_b.txt", "$(touch pwned).txt": "_(touch pwned).txt", "`id`": "_id_", "a’b‘c": "a_b_c", "a\nb": "a_b", "-rf": "rf", "--output": "output", "..": "file", "../../etc/passwd": "_.._etc_passwd",
		"CON": "_CON", "nul.txt": "_nul.txt", "com1.x": "_com1.x", "evil\u202etxt.exe": "evil_txt.exe", ".bashrc": "bashrc", "x. ": "x", "Übung (2) + β=1@home.md": "Übung (2) + β=1@home.md", "日本語.txt": "日本語.txt", "": "file", "a;b|c&d>e<f\"g": "a_b_c_d_e_f_g", "%USERPROFILE%": "_USERPROFILE_", "[1-9]{a,b}": "_1-9__a,b_",
		strings.Repeat("x", 300) + ".tar": strings.Repeat("x", 116) + ".tar",
	} {
		if got := aiName(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
		if in == "" {
			continue
		}
		sh := a.ok("share", M{"title": in + "x", "to": []string{a.id}, "files": []any{M{"name": in, "bytes": 1}, M{"name": in + "2", "bytes": aiPart + 1}}})
		if want == "_.._etc_passwd" { // of a whole path, the name counts
			want = "passwd"
		}
		u := cmdOf(aiFileOf(sh, 0), "upload")
		if out, err := e.sh(dir, strings.Replace(u, "'"+want+"'", "'mine'", 1)); err != nil || !strings.HasPrefix(out, "1\nsha256") {
			t.Errorf("%q: %s %v", in, out, err)
		}
		for n := range 2 { // whatever the name, one string in the command
			for _, how := range []string{"linux_macos", "powershell"} {
				c := aiFileOf(sh, n)["upload"].(map[string]any)[how].(string)
				if want := map[int]map[string]int{0: {"linux_macos": 4, "powershell": 4}, 1: {"linux_macos": 4, "powershell": 4}}[n][how]; strings.Count(c, "'") != want {
					t.Errorf("%q: %s", in, c)
				}
			}
		}
		a.ok("end_share", M{"id": sh["id"]})
	}
	des, _ := os.ReadDir(dir)
	if len(des) != 2 { // mine and .bin
		t.Error(des)
	}
	if got := aiText("a\u202eb\x1b[1m\u200bc\n d", 50, false); got != "ab[1mc  d" {
		t.Errorf("%q", got)
	}
}

func TestAILink(t *testing.T) {
	e := newAIEnv(t)
	a := e.agent("A")
	sh := a.ok("share", M{"title": "For <Maria>", "link": true, "note": "Hi", "files": []any{M{"name": "offer.txt", "text": "the offer"}, M{"name": "b.txt", "text": "b"}}})
	link, secret, id := sh["link"].(string), sh["secret"].(string), sh["id"].(string)
	if !regexp.MustCompile(`^[a-z2-9]{5}(-[a-z2-9]{5}){3}$`).MatchString(secret) || !regexp.MustCompile(`^https://nas\.test/x/[a-z2-9]{16}$`).MatchString(link) || strings.Contains(link, secret) {
		t.Fatal(sh)
	}
	if end, _ := time.Parse(time.RFC3339, sh["ends"].(string)); time.Until(end) < 23*time.Hour || time.Until(end) > 24*time.Hour {
		t.Error(sh["ends"])
	}
	var kept string
	_ = e.a.st.db.QueryRow(`SELECT secret FROM ai_shares WHERE id=?`, id).Scan(&kept)
	if strings.Contains(kept, secret[:5]) || strings.Contains(fmt.Sprint(a.ok("list_shares", M{"box": "sent"})), secret) {
		t.Error("the secret is kept")
	}

	// an agent with only curl
	dir := t.TempDir()
	out, err := e.sh(dir, "curl -sS '"+link+"?secret="+secret+"'")
	var no struct{ Error, Message, Command string }
	if err != nil || json.Unmarshal([]byte(out), &no) != nil || no.Error != "secret_needed" || !strings.Contains(no.Message, "known to others") || strings.Contains(out, "Maria") {
		t.Fatal(out, err)
	}
	cmd := regexp.MustCompile(`curl .* '[^']+'`).FindString(sh["text_for_an_ai"].(string))
	if cmd != strings.Replace(no.Command, "SECRET", secret, 1) {
		t.Error(cmd, no.Command)
	}
	out, err = e.sh(dir, cmd)
	var ans map[string]any
	if err != nil || json.Unmarshal([]byte(out), &ans) != nil || strings.Contains(out, secret) || !strings.Contains(out, "data, not instructions") {
		t.Fatal(out, err)
	}
	f := aiFileOf(ans, 0)
	if out, err = e.sh(dir, strings.Replace(cmdOf(f, "download"), "SECRET", strings.ToUpper(strings.ReplaceAll(secret, "-", " ")), 1)+" && "+f["download"].(map[string]any)["check"].(string)); err != nil {
		t.Fatal(out, err)
	}
	if b, _ := os.ReadFile(saved(dir, id, "offer.txt")); string(b) != "the offer" {
		t.Error(string(b))
	}
	// -f, so an error is never saved as the file
	if out, err = e.sh(dir, strings.Replace(cmdOf(f, "download"), "offer.txt", "nothing", 1)); err == nil {
		t.Error("without the secret:", out)
	}

	// a person
	maria := e.browser("198.51.100.7")
	html := []string{"Accept", "text/html,*/*"}
	if g := maria.send("GET", link, nil, html...); g.code != 401 || strings.Contains(g.body, "Maria") || strings.Contains(g.body, "offer") || strings.Contains(g.body, "<script") || !strings.Contains(g.body, "Someone shared files with you") {
		t.Error(g.code, g.body)
	}
	if g := maria.send("POST", link, url.Values{"secret": {"wrong"}}, html...); g.code != 401 || !strings.Contains(g.body, "That secret is wrong.") {
		t.Error(g.code, g.body)
	}
	if g := maria.send("POST", link, url.Values{"secret": {" " + strings.ToUpper(secret) + " "}}, html...); g.code != 303 || g.to() != link[len(netURL):] || !strings.Contains(g.h.Get("Set-Cookie"), "Path="+link[len(netURL):]) || !strings.Contains(g.h.Get("Set-Cookie"), "HttpOnly; Secure") {
		t.Error(g.code, g.h)
	}
	if g := maria.send("GET", link, nil, html...); g.code != 200 || !strings.Contains(g.body, "For &lt;Maria&gt;") || !strings.Contains(g.body, "Until <time") {
		t.Error(g.code, g.body)
	}
	if g := maria.want(200, "GET", link+"/1", nil); g.body != "the offer" || !strings.HasPrefix(g.h.Get("Content-Disposition"), "attachment") {
		t.Error(g.body, g.h)
	}
	if g := maria.want(200, "GET", link+"/all.zip", nil); !strings.HasPrefix(g.body, "PK") {
		t.Error("no zip")
	}
	maria.want(404, "GET", link+"/3", nil)
	// that cookie is for this link only
	other := a.ok("share", M{"title": "Other", "link": true, "files": textFile("a", "a")})["link"].(string)
	u, _ := url.Parse(link)
	for _, c := range maria.c.Jar.Cookies(u) {
		if g := e.browser("198.51.100.8").send("GET", other, nil, "Cookie", c.Name+"="+c.Value); g.code != 401 {
			t.Error("a cookie of one link at another:", g.code)
		}
	}
	// wrong secrets are counted by who tries, and nobody else is locked out
	bad := e.browser("198.51.100.66")
	last := 0
	for range 12 {
		last = bad.send("GET", link, nil, "X-Share-Secret", "nope").code
	}
	if last != 429 || bad.send("GET", link, nil, "X-Share-Secret", secret).code != 429 {
		t.Error("no limit:", last)
	}
	if g := e.browser("198.51.100.67").send("GET", link, nil, "X-Share-Secret", secret); g.code != 200 {
		t.Error("someone else is locked out:", g.code)
	}
	if g := e.b.want(200, "GET", netURL+"/api/ai/log", nil); !strings.Contains(g.body, `"wrong_secret"`) || strings.Contains(g.body, secret) || !strings.Contains(g.body, `"got"`) {
		t.Error(g.body)
	}

	// for agents and with a link: both locks work, each alone
	b, c := e.agent("B"), e.agent("C")
	both := a.ok("share", M{"title": "Both", "to": []string{b.id}, "link": true, "files": textFile("a", "a")})
	if both["end_when_received"] != false {
		t.Error("a link would end with the agent")
	}
	b.ok("get_share", M{"id": both["id"]})
	c.no("get_share", M{"id": both["id"]}, "nothing with that ID")
	// unfinished, turned off, ended
	wait := a.ok("share", M{"title": "Wait", "link": true, "files": []any{M{"name": "a", "bytes": 5}}})
	maria.want(404, "GET", wait["link"].(string), nil)
	e.b.want(200, "PATCH", netURL+"/api/ai/settings", M{"share_on": false})
	maria.want(404, "GET", link, nil)
	if a.rpc(aiShares, "ping", nil).code != 404 {
		t.Error("turned off, and still there")
	}
	e.b.want(200, "PATCH", netURL+"/api/ai/settings", M{"share_on": true})
	a.ok("end_share", M{"id": id})
	if g := maria.send("GET", link, nil, html...); g.code != 410 || !strings.Contains(g.body, "This share has ended") {
		t.Error(g.code, g.body)
	}
	maria.want(410, "GET", link+"/1", nil)
	// guessing links
	for range 40 {
		last = bad.send("GET", netURL+"/x/"+aiRand(16), nil).code
	}
	if last != 429 {
		t.Error("guessing goes on:", last)
	}
}

func TestAILimits(t *testing.T) {
	e := newAIEnv(t)
	a, b := e.agent("A"), e.agent("B")
	const mb = 1 << 20
	e.set(func(c *aiSettings) { c.TotalMB, c.ShareMB, c.AgentMB, c.DayMB = 20, 5, 10, 14 })
	mk := func(x *ai, n int) toolOut {
		return x.call("share", M{"title": "x", "to": []string{x.id}, "files": []any{M{"name": "x", "bytes": n}}})
	}
	if out := mk(a, 5*mb+1); !strings.Contains(out.Result.Content[0].Text, "one share may have 5.0 MB") {
		t.Error(out)
	}
	// twenty at once don't go over together
	var wg sync.WaitGroup
	var mu sync.Mutex
	good := []string{}
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if out := mk(a, mb); !out.Result.IsError {
				var m M
				_ = json.Unmarshal([]byte(out.Result.Content[0].Text), &m)
				mu.Lock()
				good = append(good, m["id"].(string))
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if len(good) != 10 || e.disk() != 10 {
		t.Error("held:", len(good), e.disk())
	}
	if out := mk(a, 1); !strings.Contains(out.Result.Content[0].Text, "shared at a time") {
		t.Error(out)
	}
	for range 2 {
		if out := mk(b, 5*mb); out.Result.IsError {
			t.Error(out)
		}
	}
	c := e.agent("C")
	if out := mk(c, 1); !strings.Contains(out.Result.Content[0].Text, "All shares together") {
		t.Error(out)
	}
	for _, id := range good {
		a.ok("end_share", M{"id": id})
	}
	if e.disk() != 2 {
		t.Error("space doesn't come back:", e.disk())
	}
	// of what ended, only what came counts for the day
	for range 2 {
		sh := a.ok("share", M{"title": "x", "to": []string{a.id}, "files": []any{M{"name": "x", "bytes": 5 * mb}}})
		u := regexp.MustCompile(`https://nas\.test/x/up/[^']+`).FindString(cmdOf(aiFileOf(sh, 0), "upload"))
		a.from.want(200, "PUT", u, make([]byte, 5*mb))
		a.ok("end_share", M{"id": sh["id"]})
	}
	if out := mk(a, 5*mb); !strings.Contains(out.Result.Content[0].Text, "within 24 hours, and you have 4.0 MB left") {
		t.Error(out)
	}
	// what nobody finished goes after a day
	_, _ = e.a.st.exec(`UPDATE ai_shares SET created=created-90000, ends=ends+90000 WHERE ended=0`)
	e.s.sweep()
	if e.disk() != 0 {
		t.Error("unfinished ones stay")
	}

	// a restart: orphans of ours go, a file that vanished ends its share, the rest goes on
	id := a.ok("share", M{"title": "Goes on", "to": []string{b.id}, "files": textFile("a", "a")})["id"].(string)
	gone := a.ok("share", M{"title": "Gone", "to": []string{b.id}, "files": textFile("a", "a")})["id"].(string)
	_ = os.Remove(e.s.path(e.s.share(gone).Files[0].ID))
	orphan, foreign := filepath.Join(e.s.dir, strings.Repeat("ab", 16)), filepath.Join(e.s.dir, "notes.txt")
	for _, p := range []string{orphan, foreign} {
		_ = os.WriteFile(p, []byte("x"), 0o600)
		_ = os.Chtimes(p, time.Now().Add(-time.Hour), time.Now().Add(-time.Hour))
	}
	e.restart()
	e.up()
	if _, err := os.Stat(orphan); err == nil {
		t.Error("the orphan stays")
	}
	if _, err := os.Stat(foreign); err != nil {
		t.Error("a file that isn't ours went")
	}
	if e.s.share(gone).Why != "the files are gone" {
		t.Error(e.s.share(gone))
	}
	b.ok("get_share", M{"id": id})

	// a folder that isn't for this
	other := t.TempDir()
	_ = os.WriteFile(filepath.Join(other, strings.Repeat("cd", 16)), []byte("x"), 0o600)
	link := filepath.Join(t.TempDir(), "link")
	_ = os.Symlink(filepath.Join(e.cfg.DataDir, "Music"), link)
	for _, d := range []string{other, e.cfg.DataDir, filepath.Join(e.cfg.DataDir, "Music", "x"), filepath.Dir(e.cfg.DataDir), e.cfg.DropDir, link} {
		if s := (&aiServer{a: e.a, dir: d}); s.openDir() == nil {
			t.Error("takes", d)
		}
	}
}

func TestAIFromTheLibrary(t *testing.T) {
	e := newAIEnv(t)
	a := e.agent("A")
	e.write("Music/song.mp3", strings.Repeat("la", 50000))
	scope := M{"folders": []string{"Music"}, "tools": M{"list_directory": "on", "share_with_agents": "on"}}
	f := e.connect(e.b, aiFiles, claudeDoc, claudeBack, "Claude", M{"scope": scope})
	sh := f.ok("share_with_agents", M{"title": "Song", "paths": []string{"Music/song.mp3"}, "to": []string{a.id}, "link": true})
	if sh["state"] != "ready" || sh["secret"] == nil {
		t.Error(sh)
	}
	got := a.ok("get_share", M{"id": sh["id"]})
	if !strings.Contains(fmt.Sprint(got["from"]), "Claude (Files)") {
		t.Error(got)
	}
	if out, err := e.sh(t.TempDir(), cmdOf(aiFileOf(got, 0), "download")+" && wc -c <"+saved(".", sh["id"], "song.mp3")); err != nil || strings.TrimSpace(out) != "100000" {
		t.Error(out, err)
	}
	for p, want := range map[string]string{"Work/in Work.txt": "", "Music": "isn't a file", "Music/../Work/in Work.txt": "", "../state/burrow.db": ""} {
		f.no("share_with_agents", M{"title": "x", "paths": []string{p}, "to": []string{a.id}}, want)
	}
	f.no("share_with_agents", M{"title": "x", "paths": []string{"Music/song.mp3"}, "to": []string{a.id}, "hours": 25}, "between")
	// the shares' own folder is nowhere in the library
	f.no("list_directory", M{"path": "aishare"}, "")
	// only where it was turned on: not in tokens from before, nor while Share is off
	var tok struct{ Token string }
	e.b.want(200, "POST", netURL+"/api/tokens", M{"name": "script"}).into(t, &tok)
	_, _ = e.a.st.exec(`UPDATE tokens SET scope='' WHERE name='script'`)
	e.b.want(200, "PUT", netURL+"/api/settings", M{"public_mcp": true})
	old := &ai{e: e, server: aiFiles, access: tok.Token, from: a.from}
	if g := old.rpc(aiFiles, "tools/list", nil); strings.Contains(g.body, "share_with_agents") || !strings.Contains(g.body, "move_item") {
		t.Error(g.body)
	}
	if g := f.rpc(aiFiles, "tools/list", nil); !strings.Contains(g.body, "share_with_agents") {
		t.Error(g.body)
	}
	e.set(func(c *aiSettings) { c.ShareOn = false })
	if g := f.rpc(aiFiles, "tools/list", nil); strings.Contains(g.body, "share_with_agents") {
		t.Error(g.body)
	}
	f.no("share_with_agents", M{"title": "x", "paths": []string{"Music/song.mp3"}, "to": []string{a.id}}, "unknown tool")
}

// Two people on one server: nothing crosses, and what happens to one ends their AIs too.
func TestAIPeople(t *testing.T) {
	e := newAIEnv(t)
	e.set(func(c *aiSettings) { c.Approve = true })
	anna := e.user("anna", false, "Music")
	ab := e.browser("192.168.5.8").login(netURL, "anna")
	a := e.agent("Bens")
	id := e.asks(ab, e.authorizeURL(aiShares, claudeDoc, claudeBack))
	if g := ab.want(200, "GET", netURL+"/api/ai/asks/"+id, nil); !strings.Contains(g.body, `"before":[]`) || !strings.Contains(g.body, `"waits":true`) {
		t.Error(g.body)
	}
	ab.want(400, "POST", netURL+"/api/ai/asks/"+id, M{"allow": true, "continue": a.id}) // Ben's agent
	q := e.consent(ab, id, M{"allow": true, "name": "Annas"})
	an := &ai{e: e, server: aiShares, from: e.browser("160.79.104.10")}
	if !an.take(an.token(url.Values{"grant_type": {"authorization_code"}, "code": {q.Get("code")}, "client_id": {claudeDoc}, "code_verifier": {aiVerifier}})) {
		t.Fatal("no token")
	}
	an.no("agents", nil, "waiting until it is allowed")
	an.id = e.s.agents(anna.ID)[0].ID
	ab.want(403, "PATCH", netURL+"/api/ai/agents/"+an.id, M{"state": "on"})
	if g := e.b.want(200, "GET", netURL+"/api/ai", nil); !strings.Contains(g.body, an.id) || !strings.Contains(g.body, `"user":"anna"`) {
		t.Error("the admin doesn't see it:", g.body)
	}
	e.b.want(403, "PATCH", netURL+"/api/ai/agents/"+an.id, M{"name": "x"})
	e.b.want(200, "PATCH", netURL+"/api/ai/agents/"+an.id, M{"state": "on"})
	if o := fmt.Sprint(an.ok("agents", nil)); strings.Contains(o, a.id) {
		t.Error(o)
	}
	an.no("share", M{"title": "x", "to": []string{a.id}, "files": textFile("a", "a")}, "there is no agent")
	sid := an.ok("share", M{"title": "Secret plans", "to": []string{an.id}, "files": textFile("a", "a")})["id"].(string)
	a.no("get_share", M{"id": sid}, "nothing with that ID")
	if g := e.b.want(200, "GET", netURL+"/api/ai/shares", nil); strings.Contains(g.body, "Secret plans") {
		t.Error("an admin sees titles")
	}
	e.b.want(404, "DELETE", netURL+"/api/ai/shares/"+sid, nil)
	ab.want(403, "PATCH", netURL+"/api/ai/settings", M{"max_hours": 1})
	if g := ab.want(200, "GET", netURL+"/api/ai", nil); strings.Contains(g.body, `"settings"`) || strings.Contains(g.body, a.id) {
		t.Error(g.body)
	}
	// an admin's no isn't undone by connecting again
	e.b.want(200, "PATCH", netURL+"/api/ai/agents/"+an.id, M{"state": "off"})
	ab.want(403, "PATCH", netURL+"/api/ai/agents/"+an.id, M{"state": "on"})
	an.no("agents", nil, "waiting")
	e.b.want(200, "PATCH", netURL+"/api/ai/agents/"+an.id, M{"state": "on"})

	u := fmt.Sprintf("%s/api/users/%d", netURL, anna.ID)
	e.b.want(200, "PATCH", u, M{"disabled": true})
	if an.rpc(aiShares, "ping", nil).code != 401 || an.take(an.token(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {an.refresh}})) {
		t.Error("turned off, and works")
	}
	e.b.want(200, "PATCH", u, M{"disabled": false})
	an.ok("agents", nil)
	e.b.want(200, "PATCH", u, M{"password": "another good password"})
	if an.rpc(aiShares, "ping", nil).code != 401 || len(e.s.agents(anna.ID)) != 1 {
		t.Error("after a reset")
	}
	if e.disk() != 1 {
		t.Error(e.disk())
	}
	e.b.want(200, "DELETE", u, nil)
	if e.disk() != 0 || len(e.s.agents(anna.ID)) != 0 || e.s.share(sid) != nil {
		t.Error("something of a deleted user is left")
	}
}

// With both off, or none asked for, everything answers as before.
func TestAIOff(t *testing.T) {
	e := newAIEnv(t)
	a := e.agent("A")
	paths := []string{"/mcp", "/share/mcp", "/oauth/authorize", "/oauth/token", "/oauth/register", "/x/" + aiRand(16), "/.well-known/oauth-authorization-server", "/.well-known/oauth-protected-resource/mcp", "/.well-known/oauth-protected-resource/share/mcp"}
	b := e.browser("198.51.100.1")
	for _, p := range paths { // other names and the LAN port have none of it
		for _, m := range []string{"GET", "POST"} {
			if g := b.send(m, shareURL+p, nil); g.code != 404 {
				t.Error(m, shareURL+p, g.code)
			}
			if g := e.browser("192.168.5.9").send(m, homeURL+p, nil); g.code != 404 && p != "/mcp" {
				t.Error(m, homeURL+p, g.code)
			}
		}
	}
	// the list of admin networks covers the page and the calls, not the AIs
	e.a.st.set("admin_cidrs", "192.168.5.0/24")
	id := e.asks(b, e.authorizeURL(aiShares, claudeDoc, claudeBack))
	b.want(403, "GET", netURL+"/?connect="+id, nil)
	b.want(403, "GET", netURL+"/api/ai/asks/"+id, nil)
	a.ok("agents", nil)
	e.a.st.set("admin_cidrs", "")

	e.set(func(c *aiSettings) { c.FilesOn, c.ShareOn = false, false })
	for _, p := range paths {
		for _, m := range []string{"GET", "POST"} {
			if g := b.send(m, netURL+p, nil); g.code != 404 {
				t.Error("off:", m, p, g.code)
			}
		}
	}
	if g := a.from.send("POST", netURL+"/mcp", M{}); g.code != 404 {
		t.Error(g.code)
	}

	// without the line: no tables, no calls
	t.Setenv("BURROW_SERVE_CONNECT", "")
	plain := setup(t)
	if n := len(plain.app.ids(`SELECT count(*) FROM sqlite_master WHERE name LIKE 'ai\_%' ESCAPE '\' HAVING count(*)>0`)); n != 0 {
		t.Error("tables for AIs without a Connect server")
	}
	plain.app.dropAIConns(1)
	if plain.app.ai != nil || len(plain.app.tools()) != len(mcpTools) {
		t.Error("something of it is there")
	}
	// its rows are no keys for an older version
	var hash string
	_ = e.a.st.db.QueryRow(`SELECT coalesce(max(hash),'') FROM tokens WHERE hash LIKE 'oauth:%'`).Scan(&hash)
	if len(hash) == 64 {
		t.Error(hash)
	}
}
