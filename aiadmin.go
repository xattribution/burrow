package main

// What the owner's pages ask about AIs (web/test/_API.md has the shapes),
// and the consent page. All of it is for a person signed in to a browser. Phones and
// computers of the account can also read and answer requests for more time; a token can't.

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

func (a *App) aiRoutes(m *http.ServeMux) {
	s := a.ai
	if s == nil {
		return
	}
	ses := a.requireSession
	m.HandleFunc("GET /api/ai", ses(s.apiState))
	m.HandleFunc("PATCH /api/ai/settings", a.requireAdminSession(s.apiSettings))
	m.HandleFunc("GET /api/ai/asks/{id}", ses(s.apiAsk))
	m.HandleFunc("POST /api/ai/asks/{id}", ses(s.apiAnswerAsk))
	m.HandleFunc("PATCH /api/ai/agents/{id}", ses(s.apiPatchAgent))
	m.HandleFunc("DELETE /api/ai/agents/{id}", ses(s.apiDeleteAgent))
	m.HandleFunc("DELETE /api/ai/connections/{id}", ses(s.apiDeleteConn))
	m.HandleFunc("PUT /api/ai/groups/{name}", ses(s.apiPutGroup))
	m.HandleFunc("DELETE /api/ai/groups/{name}", ses(s.apiDeleteGroup))
	m.HandleFunc("GET /api/ai/shares", ses(s.apiShares))
	m.HandleFunc("PATCH /api/ai/shares/{id}", ses(s.apiPatchShare))
	m.HandleFunc("DELETE /api/ai/shares/{id}", ses(s.apiEndShare))
	m.HandleFunc("GET /api/ai/requests", ses(s.apiRequests))
	m.HandleFunc("GET /api/ai/log", ses(s.apiLog))
}

// aiForDevices is the part a paired or account device may call. Devices get their routes
// before anyone knows whether this Burrow hosts, so it says no itself.
func (a *App) aiForDevices(method string, f func(*aiServer, http.ResponseWriter, *http.Request)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if a.ai == nil || r.Method != method {
			http.NotFound(w, r)
			return
		}
		f(a.ai, w, r)
	}
}

// state is the "ai" part of connect in /api/state, for a count at the menu.
func (s *aiServer) state(u *User) map[string]any {
	set := s.settings()
	n := 0
	_ = s.a.st.db.QueryRow(`SELECT count(*) FROM ai_shares WHERE user_id=? AND ask_at>0 AND ended=0 AND ends>?`, u.ID, now()).Scan(&n)
	if u.Admin {
		var w int
		_ = s.a.st.db.QueryRow(`SELECT count(*) FROM ai_agents WHERE state='waiting'`).Scan(&w)
		n += w
	}
	return map[string]any{"files": set.FilesOn, "share": set.ShareOn, "requests": n}
}

// waiting are the agents an admin can let in.
func (s *aiServer) waiting(u *User) []map[string]string {
	out := []map[string]string{}
	if !u.Admin {
		return out
	}
	for _, g := range s.agentsWhere(`state='waiting'`) {
		v := map[string]string{"id": g.ID, "name": g.Name}
		if o, err := s.a.loadUser(g.user); err == nil && g.user != u.ID {
			v["user"] = o.Name
		}
		out = append(out, v)
	}
	return out
}

type aiAgentView struct {
	aiAgent
	User      string `json:"user,omitempty"` // for an admin, someone else's
	Sent      int64  `json:"sent"`           // bytes, as far as the log goes back
	Got       int64  `json:"got"`
	Held      int64  `json:"held"` // what its shares take now
	Connected bool   `json:"connected"`
	Token     int64  `json:"token,omitempty"` // it has this key
	Named     bool   `json:"named,omitempty"` // the program with the key says that this is one of its AIs
}

func (s *aiServer) view(g aiAgent) aiAgentView {
	v := aiAgentView{aiAgent: g}
	_ = s.a.st.db.QueryRow(`SELECT coalesce(sum(CASE WHEN kind='ready' THEN bytes END),0), coalesce(sum(CASE WHEN kind='got' THEN bytes END),0) FROM ai_events WHERE user_id=? AND agent_id=?`, g.user, g.ID).Scan(&v.Sent, &v.Got)
	v.Held, _, _, _ = aiHolds(s.a.st.db, g.user, `["`+g.ID+`"]`, 0)
	v.Token, v.Named = keyOf(g.Client)
	_ = s.a.st.db.QueryRow(`SELECT count(*)>0 FROM ai_conns WHERE agent_id=?`, g.ID).Scan(&v.Connected)
	return v
}

func (s *aiServer) apiState(w http.ResponseWriter, r *http.Request) {
	u, set := userOf(r), s.settings()
	agents, others := []aiAgentView{}, []aiAgentView{}
	for _, g := range s.agents(u.ID) {
		if g.gone == 0 {
			agents = append(agents, s.view(g))
		}
	}
	type conn struct {
		ID       int64       `json:"id"`
		Server   string      `json:"server"`
		Client   string      `json:"client"`
		Host     string      `json:"host"`
		Agent    string      `json:"agent,omitempty"`
		Token    int64       `json:"token,omitempty"` // PATCH /api/tokens/{token}: name, folders and tools
		Name     string      `json:"name"`
		Scope    *TokenScope `json:"scope,omitempty"`
		Created  int64       `json:"created"`
		LastUsed int64       `json:"last_used"`
	}
	conns := []conn{}
	rows, err := s.a.st.db.Query(`SELECT c.id,c.server,c.client_name,c.client_host,c.agent_id,c.token_id,coalesce(t.name,g.name,''),coalesce(t.scope,''),c.created,coalesce(t.last_used,g.last_used,0)
		FROM ai_conns c LEFT JOIN tokens t ON t.id=c.token_id LEFT JOIN ai_agents g ON g.id=c.agent_id WHERE c.user_id=? AND (c.server='share' OR t.id IS NOT NULL) ORDER BY c.id DESC`, u.ID)
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	for rows.Next() {
		var c conn
		var sc string
		_ = rows.Scan(&c.ID, &c.Server, &c.Client, &c.Host, &c.Agent, &c.Token, &c.Name, &sc, &c.Created, &c.LastUsed)
		if sc != "" {
			scope := parseScope(sc)
			c.Scope = &scope
		}
		conns = append(conns, c)
	}
	rows.Close()
	_, _, used, _ := aiHolds(s.a.st.db, 0, "[]", -1)
	out := map[string]any{
		"address": s.url + aiPaths[aiFiles],
		"servers": map[string]any{
			aiFiles:  map[string]any{"on": set.FilesOn, "address": s.url + aiPaths[aiFiles]},
			aiShares: map[string]any{"on": set.ShareOn, "address": s.url + aiPaths[aiShares], "problem": s.bad},
		},
		"max_hours": set.MaxHours, "used": map[string]int64{"bytes": used, "of": set.TotalMB << 20},
		"agents": agents, "connections": conns, "groups": s.groupList(u.ID), "requests": s.requests(u.ID),
	}
	if u.Admin {
		out["settings"] = set
		for _, g := range s.agentsWhere(`user_id<>? AND gone=0`, u.ID) {
			v := s.view(g)
			v.LastIP = ""
			if o, err := s.a.loadUser(g.user); err == nil {
				v.User = o.Name
			}
			others = append(others, v)
		}
		out["others"] = others
	}
	writeJSON(w, out)
}

func (s *aiServer) apiSettings(w http.ResponseWriter, r *http.Request) {
	was := s.settings()
	set := was
	if readJSON(r, &set) != nil {
		httpErr(w, 400, "bad request")
		return
	}
	most := int64(1 << 40)
	if _, total, err := freeSpace(s.dir); err == nil {
		most = int64(total >> 20)
	}
	switch {
	case set.ShareOn && !was.ShareOn && s.bad != "":
		httpErr(w, 400, s.bad)
		return
	case set.MaxHours < 1 || set.MaxHours > aiMostHours:
		httpErr(w, 400, fmt.Sprintf("The longest time is 1 to %g hours. You can extend a share yourself.", aiMostHours))
		return
	case set.TotalMB < 1<<10 || set.TotalMB > max(most, 1<<10):
		httpErr(w, 400, "Space for all shares is 1 GB at least, and no more than the disk has.")
		return
	case set.ShareMB < 1 || set.ShareMB > set.TotalMB || set.AgentMB < 1 || set.AgentMB > set.TotalMB || set.DayMB < 1:
		httpErr(w, 400, "One share and one agent can't have more space than all shares together.")
		return
	}
	title, text := "", ""
	switch { // the page changes one at a time
	case set.Links && !was.Links:
		title, text = "Let AIs make links?", "Whoever has such a link can open what is behind it, without signing in."
	case set.FilesOn && !was.FilesOn:
		title, text = "Let AIs open files here?", "Each one opens only the folders someone allows it."
	case set.ShareOn && !was.ShareOn:
		title, text = "Turn on the drop-off?", "AIs leave files there for each other or for you, and see nothing of your folders."
	}
	if title != "" && !s.a.okay(w, r, title, text) {
		return
	}
	s.a.st.setJSON("ai", set)
	s.cut(func(r *aiRun) bool { return !set.ShareOn || r.link && !set.Links })
	s.changed(userOf(r).ID)
	writeJSON(w, set)
}

func (s *aiServer) apiPatchAgent(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	var in struct {
		Name, State *string
		EndShares   bool `json:"end_shares"`
	}
	if readJSON(r, &in) != nil {
		httpErr(w, 400, "bad request")
		return
	}
	g := s.agent(r.PathValue("id"))
	if g == nil || g.user != u.ID && !u.Admin {
		httpErr(w, 404, "There is no such agent.")
		return
	}
	theirs := g.user != u.ID
	if theirs && (in.Name != nil || in.EndShares) {
		httpErr(w, 403, "Only its owner can do that.")
		return
	}
	if in.Name != nil {
		name := aiText(*in.Name, 60, false)
		if name == "" {
			httpErr(w, 400, "Give the agent a name.")
			return
		}
		var token int64 // of the same AI
		if tok, named := keyOf(g.Client); !named {
			token = tok
		}
		if token == 0 {
			_ = s.a.st.db.QueryRow(`SELECT token_id FROM ai_conns WHERE agent_id=?`, g.ID).Scan(&token)
		}
		s.rename(token, g, name)
		s.log(g.user, g.ID, "renamed", "", name, 0, s.a.clientIP(r))
	}
	if in.State != nil && *in.State != g.State {
		switch to := *in.State; {
		case to == "on" && g.State == "waiting" && !u.Admin:
			httpErr(w, 403, "An admin has to allow this agent.")
			return
		case to == "on":
			_, _ = s.a.st.exec(`UPDATE ai_agents SET state='on' WHERE id=?`, g.ID)
			s.log(g.user, g.ID, "allowed", "", g.Name, 0, "")
		case to == "off" && theirs: // so that connecting again doesn't undo it
			_, _ = s.a.st.exec(`UPDATE ai_agents SET state='waiting' WHERE id=?`, g.ID)
		case to == "off" && g.State == "on":
			_, _ = s.a.st.exec(`UPDATE ai_agents SET state='off' WHERE id=?`, g.ID)
		case to == "off": // one that waits is as good as off
		default:
			httpErr(w, 400, "The state is on or off.")
			return
		}
		if *in.State == "off" {
			s.cutAgent(*g)
			s.log(g.user, g.ID, "turned_off", "", g.Name, 0, "")
		}
		s.changed(g.user)
	}
	if in.EndShares {
		s.endAll("by its owner", `from_agent=?`, g.ID)
	}
	v := s.view(*s.agent(g.ID))
	if theirs {
		v.LastIP = ""
	}
	writeJSON(w, v)
}

func (s *aiServer) apiDeleteAgent(w http.ResponseWriter, r *http.Request) {
	g := s.agent(r.PathValue("id"))
	if g == nil || g.user != userOf(r).ID {
		httpErr(w, 404, "There is no such agent.")
		return
	}
	s.dropAgent(g.ID)
	s.log(g.user, g.ID, "removed", "", g.Name, 0, s.a.clientIP(r))
	writeJSON(w, map[string]bool{"ok": true})
}

func (s *aiServer) apiDeleteConn(w http.ResponseWriter, r *http.Request) {
	ids := s.a.ids(`SELECT id FROM ai_conns WHERE id=? AND user_id=?`, r.PathValue("id"), userOf(r).ID)
	if len(ids) == 0 {
		httpErr(w, 404, "There is no such connection.")
		return
	}
	var name, agent string
	_ = s.a.st.db.QueryRow(`SELECT client_name,agent_id FROM ai_conns WHERE id=?`, ids[0]).Scan(&name, &agent)
	s.endConn(ids[0])
	if agent != "" && r.URL.Query().Get("end_shares") == "1" {
		s.endAll("by its owner", `from_agent=?`, agent)
	}
	s.log(userOf(r).ID, agent, "disconnected", "", name, 0, s.a.clientIP(r))
	writeJSON(w, map[string]bool{"ok": true})
}

// ---- groups ----

type aiGroup struct {
	Name   string   `json:"name"`
	Agents []string `json:"agents"`
}

func (s *aiServer) groupList(uid int64) []aiGroup {
	out := []aiGroup{}
	rows, err := s.a.st.db.Query(`SELECT name,agent_id FROM ai_groups WHERE user_id=? ORDER BY name,agent_id`, uid)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var g, id string
		_ = rows.Scan(&g, &id)
		if n := len(out); n == 0 || out[n-1].Name != g {
			out = append(out, aiGroup{Name: g})
		}
		out[len(out)-1].Agents = append(out[len(out)-1].Agents, id)
	}
	return out
}

var aiGroupName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,29}$`)

func (s *aiServer) apiPutGroup(w http.ResponseWriter, r *http.Request) {
	u, name := userOf(r), r.PathValue("name")
	var in struct{ Agents []string }
	if readJSON(r, &in) != nil {
		httpErr(w, 400, "bad request")
		return
	}
	if !aiGroupName.MatchString(name) {
		httpErr(w, 400, "A group's name has small letters, digits and dashes, 30 at most.")
		return
	}
	if len(in.Agents) == 0 || len(in.Agents) > aiMaxAgents {
		httpErr(w, 400, fmt.Sprintf("Choose at least one agent, and %d at most.", aiMaxAgents))
		return
	}
	for _, id := range in.Agents {
		if g := s.agent(id); g == nil || g.user != u.ID {
			httpErr(w, 400, "One of these agents isn't there any more.")
			return
		}
	}
	if l := s.groupList(u.ID); len(l) >= 50 && !s.hasGroup(l, name) {
		httpErr(w, 400, "50 groups at most.")
		return
	}
	_, _ = s.a.st.exec(`DELETE FROM ai_groups WHERE user_id=? AND name=?`, u.ID, name)
	for _, id := range in.Agents {
		if _, err := s.a.st.exec(`INSERT OR IGNORE INTO ai_groups(user_id,name,agent_id) VALUES(?,?,?)`, u.ID, name, id); err != nil {
			httpErr(w, 500, err.Error())
			return
		}
	}
	writeJSON(w, s.groupList(u.ID))
}

func (s *aiServer) hasGroup(l []aiGroup, name string) bool {
	for _, g := range l {
		if g.Name == name {
			return true
		}
	}
	return false
}

func (s *aiServer) apiDeleteGroup(w http.ResponseWriter, r *http.Request) {
	_, _ = s.a.st.exec(`DELETE FROM ai_groups WHERE user_id=? AND name=?`, userOf(r).ID, r.PathValue("name"))
	writeJSON(w, s.groupList(userOf(r).ID))
}

// ---- shares, requests, log ----

func (s *aiServer) shareView(sh *aiShare) map[string]any {
	files, to := []map[string]any{}, []map[string]any{}
	for _, f := range sh.Files {
		files = append(files, map[string]any{"n": f.N, "name": f.Name, "bytes": max(f.Size, f.Off), "received": f.Off, "complete": f.SHA != ""})
	}
	for _, t := range sh.To {
		to = append(to, map[string]any{"id": t.Agent, "name": t.Name, "got": t.Got})
	}
	out := map[string]any{"id": sh.ID, "title": sh.Title, "note": sh.Note, "from": map[string]string{"id": sh.Agent, "name": sh.From}, "to": to, "files": files, "bytes": sh.bytes(),
		"link": sh.Link != "", "state": sh.state(), "created": sh.Created, "ends": sh.Ends, "ended": sh.Ended, "why": sh.Why, "end_when_received": sh.Once}
	if sh.AskAt > 0 {
		out["request"] = s.requestView(sh)
	}
	return out
}

func (s *aiServer) requestView(sh *aiShare) map[string]any {
	name := ""
	if g := s.agent(sh.AskBy); g != nil {
		name = g.Name
	}
	return map[string]any{"share": sh.ID, "title": sh.Title, "bytes": sh.bytes(), "from": map[string]string{"id": sh.Agent, "name": sh.From}, "by": map[string]string{"id": sh.AskBy, "name": name},
		"why": sh.AskWhy, "hours": sh.AskHours, "asked": sh.AskAt, "ends": sh.Ends}
}

func (s *aiServer) requests(uid int64) []map[string]any {
	out := []map[string]any{}
	l, _ := s.shares(`user_id=? AND ask_at>0 AND ended=0 AND ends>? ORDER BY ends`, uid, now())
	for _, sh := range l {
		out = append(out, s.requestView(sh))
	}
	return out
}

func (s *aiServer) apiRequests(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{"max_hours": s.settings().MaxHours, "requests": s.requests(userOf(r).ID)})
}

func (s *aiServer) apiShares(w http.ResponseWriter, r *http.Request) {
	l, err := s.shares(`user_id=? ORDER BY ended>0, created DESC, id LIMIT 300`, userOf(r).ID)
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	out := []map[string]any{}
	for _, sh := range l {
		out = append(out, s.shareView(sh))
	}
	writeJSON(w, out)
}

// mine is the share a request names, if it is this person's. It answers for itself otherwise.
func (s *aiServer) mine(w http.ResponseWriter, r *http.Request) *aiShare {
	sh := s.share(r.PathValue("id"))
	if sh == nil || sh.User != userOf(r).ID || !sh.live() {
		httpErr(w, 404, "This share has ended.")
		return nil
	}
	return sh
}

// apiPatchShare is where a share gets longer, and the only place: {"hours": 24} adds to its
// end, {"refuse": true} says no to a request.
func (s *aiServer) apiPatchShare(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Hours  float64
		Refuse bool
	}
	if readJSON(r, &in) != nil {
		httpErr(w, 400, "bad request")
		return
	}
	sh := s.mine(w, r)
	if sh == nil {
		return
	}
	ip := s.a.clientIP(r)
	if in.Refuse {
		s.refuse(sh, ip)
	} else if err := s.extend(sh, in.Hours, ip); err != nil {
		httpErr(w, 400, sentence(err)+".")
		return
	}
	if sh = s.share(sh.ID); sh == nil {
		httpErr(w, 404, "This share has ended.")
		return
	}
	writeJSON(w, s.shareView(sh))
}

func (s *aiServer) apiEndShare(w http.ResponseWriter, r *http.Request) {
	if sh := s.mine(w, r); sh != nil {
		s.end(sh.ID, "by its owner")
		writeJSON(w, map[string]bool{"ok": true})
	}
}

func (s *aiServer) apiLog(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	before, err := strconv.ParseInt(q.Get("before"), 10, 64)
	if err != nil {
		before = 1 << 62
	}
	rows, err := s.a.st.db.Query(`SELECT e.id,e.ts,e.agent_id,coalesce(g.name,t.name,''),e.kind,e.share_id,e.detail,e.bytes,e.ip FROM ai_events e LEFT JOIN ai_agents g ON g.id=e.agent_id LEFT JOIN tokens t ON e.agent_id='files:'||t.id
		WHERE e.user_id=? AND e.id<? AND (?3='' OR e.agent_id=?3) ORDER BY e.id DESC LIMIT 100`, userOf(r).ID, before, q.Get("agent"))
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	defer rows.Close()
	type event struct {
		ID     int64  `json:"id"`
		TS     int64  `json:"ts"`
		Agent  string `json:"agent"`
		Name   string `json:"name"`
		Kind   string `json:"kind"`
		Share  string `json:"share"`
		Detail string `json:"detail"`
		Bytes  int64  `json:"bytes"`
		IP     string `json:"ip"`
	}
	out := []event{}
	for rows.Next() {
		var e event
		_ = rows.Scan(&e.ID, &e.TS, &e.Agent, &e.Name, &e.Kind, &e.Share, &e.Detail, &e.Bytes, &e.IP)
		out = append(out, e)
	}
	writeJSON(w, out)
}

// ---- the consent page ----

// consentPage is a page of its own, so it works whatever the web UI looks like. It has no
// facts in it: they come from /api/ai/asks/{id}, for whoever is signed in.
func (s *aiServer) consentPage(w http.ResponseWriter, r *http.Request) {
	if !s.a.adminAllowed(r) {
		http.Error(w, "not available from this network", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodGet || !aiAskID.MatchString(r.URL.Query().Get("connect")) {
		http.NotFound(w, r)
		return
	}
	b, err := webFS.ReadFile("web/aiconsent.html")
	if err != nil {
		http.Error(w, errors.New("missing UI").Error(), 500)
		return
	}
	nonce := randToken(16)
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Content-Security-Policy", "default-src 'none'; connect-src 'self'; img-src 'self' data:; font-src 'self'; style-src 'self' 'nonce-"+nonce+"'; script-src 'nonce-"+nonce+"'; form-action 'none'; frame-ancestors 'none'; base-uri 'none'")
	_, _ = w.Write([]byte(strings.ReplaceAll(string(b), "NONCE", nonce)))
}
