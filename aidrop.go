package main

// Files and the drop-off behind one address. An AI is added once, and its row in tokens says
// which of the two it may use. For the drop-off it is an agent like any other: one that
// signed in has it through its connection, one with a key through the key. Several AIs that
// share a key, because a hub passes their calls on, can each say who they are and are agents
// of their own then, below the key and marked with its name.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"burrow/internal/product"
)

// What a hub says about the AI a call comes from: in the call's _meta, in a header, or in an
// input every tool then has, for a hub that passes on nothing else.
const (
	hubMeta   = product.ID + "/agent"
	hubHeader = product.Name + "-Agent"
	hubArg    = "as"
	hubMost   = 30 // agents of one key
)

// ---- one tool, two names ----

// dropNames are what the drop-off's tools are called next to the files. /share/mcp has them
// alone and keeps their first names, for who uses it already.
var dropNames = map[string]string{
	"agents": "dropoff_agents", "share": "dropoff_send", "add_to_share": "dropoff_continue", "list_shares": "dropoff_list", "get_share": "dropoff_get",
	"ask_to_extend": "dropoff_ask_for_time", "end_share": "dropoff_end", "share_with_agents": "dropoff_send_from_files",
}

var dropFirst = func() map[string]string {
	out := map[string]string{}
	for a, b := range dropNames {
		out[b] = a
	}
	return out
}()

// call marks the name of a tool in a text for a model, so that spell can put in the one the
// reader knows. Nothing from outside has these signs in it: aiText and aiName take them out.
func callName(tool string) string { return "\ue000" + tool + "\ue001" }

var calledName = regexp.MustCompile("\ue000([a-z_]+)\ue001")

func spell(text string, both bool) string {
	return calledName.ReplaceAllStringFunc(text, func(m string) string {
		n := strings.Trim(m, "\ue000\ue001")
		if both && dropNames[n] != "" {
			return dropNames[n]
		}
		return n
	})
}

// filesKind is the group a tool of Files is shown under.
func filesKind(t mcpTool) string {
	if t.group == groupShare || t.group == groupAdmin || t.Name == "list_share_links" {
		return "Links"
	}
	return "Files"
}

func (t mcpTool) labeled() mcpTool {
	k := filesKind(t)
	if t.Title == "" {
		t.Title = strings.ReplaceAll(t.Name, "_", " ")
	}
	t.Title, t.Description = k+": "+t.Title, k+": "+t.Description
	return t
}

// offered is what tools/list says to r's sender.
func (a *App) offered(r *http.Request) []mcpTool {
	u, sc, drop, h := userOf(r), authOf(r).scope, authOf(r).drop, a.aiHas(r)
	as := "Your own name, the same in every call"
	if drop != nil {
		as += ": what was left for you is only found under it"
	}
	as += ". Leave it out only if the program you run in already says who you are."
	tools := []mcpTool{}
	add := func(t mcpTool, mode string) {
		if t = h.fit(t); sc.Hub {
			t = withArg(t, hubArg, str(as))
		}
		switch mode {
		case toolAsk:
			t.Meta = askMeta
			fallthrough
		case toolOn:
			tools = append(tools, t)
		}
	}
	if len(sc.Devices) > 0 {
		add(devicesTool.labeled(), toolOn)
	}
	for _, t := range a.tools() {
		mode := sc.mode(u, t)
		if t.Name != aiFilesTool.Name {
			if deviceArgTools[t.Name] && len(sc.Devices) > 0 || editTools[t.Name] && len(sc.DeviceChange) > 0 {
				t = withDevice(t)
			}
			t = t.labeled()
		}
		add(t, mode)
	}
	if drop != nil {
		for _, t := range aiTools {
			add(t, toolOn)
		}
	}
	return tools
}

// aiPlace is where the person changes what an AI may do.
func (a *App) aiPlace() string {
	switch {
	case a.ai != nil:
		return product.Name + ", under AIs"
	case a.cfg.App:
		return product.Name + ", under AI access"
	}
	return "Settings > MCP and API tokens"
}

// ---- who it is ----

// keyPart is what stands in place of a client for an agent with a key: nothing that signs in
// can have it, because those are web addresses or begin with "name:".
func keyPart(token int64) string { return fmt.Sprintf("key:%d", token) }

// keyOf is the key an agent has, or 0; named, that the hub said its name.
func keyOf(client string) (token int64, named bool) {
	rest, ok := strings.CutPrefix(client, "key:")
	if !ok {
		return 0, false
	}
	n, _, named := strings.Cut(rest, "/")
	_, _ = fmt.Sscan(n, &token)
	return token, named
}

func (s *aiServer) keyAgents(token int64) []aiAgent {
	return s.agentsWhere(`client=?1 OR substr(client,1,length(?1)+1)=?1||'/'`, keyPart(token))
}

func (s *aiServer) keyAgent(token int64) *aiAgent {
	if l := s.agentsWhere(`client=?`, keyPart(token)); len(l) > 0 {
		return &l[0]
	}
	return nil
}

// kin are the agents whose limits count together: with a key, all that share it.
func (s *aiServer) kin(agent string) string {
	ids := []string{}
	if agent != "" {
		ids = append(ids, agent)
	}
	if g := s.agent(agent); g != nil {
		if tok, _ := keyOf(g.Client); tok != 0 {
			for _, k := range s.keyAgents(tok) {
				if k.ID != agent {
					ids = append(ids, k.ID)
				}
			}
		}
	}
	b, _ := json.Marshal(ids)
	return string(b)
}

// reachable are the agents of a person that others can send to now.
func (s *aiServer) reachable(uid int64) []aiAgent {
	all := s.agents(uid)
	keys := map[int64]bool{}
	if rows, err := s.a.st.db.Query(`SELECT id,scope FROM tokens WHERE user_id=? AND (expires=0 OR expires>?)`, uid, now()); err == nil {
		for rows.Next() {
			var id int64
			var sc string
			if rows.Scan(&id, &sc) == nil && sc != "" && parseScope(sc).DropOff {
				keys[id] = true
			}
		}
		rows.Close()
	}
	base := map[int64]bool{}
	for _, g := range all {
		if tok, named := keyOf(g.Client); tok != 0 && !named {
			base[tok] = g.State == "on"
		}
	}
	return slices.DeleteFunc(all, func(g aiAgent) bool {
		tok, _ := keyOf(g.Client)
		return g.State != "on" || tok != 0 && !(keys[tok] && base[tok])
	})
}

// newAgent adds an agent of u's.
func (s *aiServer) newAgent(u *User, name, called, client, ip string) (*aiAgent, error) {
	if len(s.agents(u.ID)) >= aiMaxAgents {
		return nil, fmt.Errorf("you have %d agents, which is the limit. Remove one first", aiMaxAgents)
	}
	word := aiWord.FindString(strings.ToLower(called))
	if word == "" || word == "an" {
		word = "agent"
	}
	state, kind := "on", "connected"
	if s.settings().Approve && !u.Admin {
		state, kind = "waiting", "waiting"
	}
	g := &aiAgent{ID: trunc(word, 12) + "-" + aiRand(6), Name: name, State: state, Client: client, Created: now(), user: u.ID}
	if _, err := s.a.st.exec(`INSERT INTO ai_agents(id,user_id,name,state,client,created) VALUES(?,?,?,?,?,?)`, g.ID, u.ID, g.Name, g.State, g.Client, g.Created); err != nil {
		return nil, errors.New("couldn't add the agent; try again")
	}
	s.log(u.ID, g.ID, kind, "", g.Name, 0, ip)
	return g, nil
}

// dropSwitch brings the agent of a row in tokens in line with what its scope says now.
func (s *aiServer) dropSwitch(u *User, token int64, name string, on bool, ip string) error {
	name = aiText(name, 60, false)
	var conn int64
	var agent string
	_ = s.a.st.db.QueryRow(`SELECT id,agent_id FROM ai_conns WHERE token_id=? AND user_id=?`, token, u.ID).Scan(&conn, &agent)
	var g *aiAgent
	if conn != 0 {
		g = s.agent(agent)
	} else {
		g = s.keyAgent(token)
	}
	switch {
	case g == nil && !on:
		return nil
	case g == nil:
		client, called := keyPart(token), name
		if conn != 0 {
			_ = s.a.st.db.QueryRow(`SELECT client,client_name FROM ai_conns WHERE id=?`, conn).Scan(&client, &called)
		}
		var err error
		if g, err = s.newAgent(u, name, called, client, ip); err != nil {
			return err
		}
		if conn != 0 {
			_, _ = s.a.st.exec(`UPDATE ai_conns SET agent_id=? WHERE id=?`, g.ID, conn)
		}
	case on && g.State == "off":
		_, _ = s.a.st.exec(`UPDATE ai_agents SET state='on' WHERE id=?`, g.ID)
		s.log(u.ID, g.ID, "allowed", "", g.Name, 0, ip)
	case !on && g.State == "on":
		_, _ = s.a.st.exec(`UPDATE ai_agents SET state='off' WHERE id=?`, g.ID)
		s.log(u.ID, g.ID, "turned_off", "", g.Name, 0, ip)
		s.cutAgent(*g)
	}
	s.changed(u.ID)
	return nil
}

// cutAgent stops what an agent has open, and those a hub named under it.
func (s *aiServer) cutAgent(g aiAgent) {
	ids := []string{g.ID}
	if tok, named := keyOf(g.Client); tok != 0 && !named {
		for _, k := range s.keyAgents(tok) {
			ids = append(ids, k.ID)
		}
	}
	s.cut(func(r *aiRun) bool { return slices.Contains(ids, r.agent) })
}

// rename gives an AI its name everywhere: its row in tokens, its agent and those under it.
func (s *aiServer) rename(token int64, g *aiAgent, name string) {
	if token != 0 {
		_, _ = s.a.st.exec(`UPDATE tokens SET name=? WHERE id=?`, trunc(name, 80), token)
	}
	if g == nil {
		return
	}
	_, _ = s.a.st.exec(`UPDATE ai_agents SET name=? WHERE id=?`, aiText(name, 60, false), g.ID)
	if tok, named := keyOf(g.Client); tok != 0 && !named {
		for _, k := range s.keyAgents(tok) {
			if n, ok := strings.CutSuffix(k.Name, hubMark(g.Name)); ok && k.ID != g.ID {
				_, _ = s.a.st.exec(`UPDATE ai_agents SET name=? WHERE id=?`, n+hubMark(aiText(name, 60, false)), k.ID)
			}
		}
	}
}

// agentOf is the agent of a row in tokens.
func (s *aiServer) agentOf(token int64) *aiAgent {
	var id string
	if s.a.st.db.QueryRow(`SELECT agent_id FROM ai_conns WHERE token_id=?`, token).Scan(&id) == nil {
		return s.agent(id)
	}
	return s.keyAgent(token)
}

// tokenGone ends the agents of keys that aren't there any more.
func (s *aiServer) tokenGone() {
	if s == nil {
		return
	}
	for _, g := range s.agentsWhere(`client LIKE 'key:%'`) {
		var n int
		tok, _ := keyOf(g.Client)
		if s.a.st.db.QueryRow(`SELECT count(*) FROM tokens WHERE id=?`, tok).Scan(&n) == nil && n == 0 {
			s.dropAgent(g.ID)
			s.changed(g.user)
		}
	}
}

// ---- with a key ----

// keyConn is what a key has of the drop-off: nil when that is nothing.
func (s *aiServer) keyConn(u *User, token int64, sc *TokenScope, ip string) *aiConn {
	if s == nil || !sc.DropOff || !s.settings().ShareOn {
		return nil
	}
	g := s.keyAgent(token)
	if g == nil || g.user != u.ID {
		return nil
	}
	return s.seen(&aiConn{server: aiFiles, user: u, agent: g, token: token, scope: *sc, ip: ip, id: -g.row})
}

// seen notes that an agent was here, once a minute at most.
func (s *aiServer) seen(c *aiConn) *aiConn {
	if g := c.agent; g != nil && now()-g.LastUsed >= 60 {
		_, _ = s.a.st.exec(`UPDATE ai_agents SET last_used=?, last_ip=? WHERE id=?`, now(), c.ip, g.ID)
	}
	return c
}

// connOfKey is keyConn for an address that was given to an agent with a key.
func (s *aiServer) connOfKey(row int64) *aiConn {
	l := s.agentsWhere(`rowid=?`, row)
	if len(l) == 0 {
		return nil
	}
	g := l[0]
	tok, named := keyOf(g.Client)
	var sc string
	u := s.a.activeUser(g.user)
	if u == nil || s.a.st.db.QueryRow(`SELECT scope FROM tokens WHERE id=? AND user_id=? AND (expires=0 OR expires>?)`, tok, g.user, now()).Scan(&sc) != nil || sc == "" {
		return nil
	}
	if b := s.keyAgent(tok); named && (b == nil || b.State != "on") {
		return nil
	}
	c := &aiConn{id: -row, server: aiFiles, user: u, agent: &g, token: tok, scope: parseScope(sc)}
	if !c.scope.DropOff {
		return nil
	}
	return c
}

// hubMark ends the name of an agent a hub speaks for, so that it can't pass for another.
func hubMark(hub string) string { return " (" + hub + ")" }

// named is the agent a hub says a call comes from. It has what the key has and no more.
func (s *aiServer) named(c *aiConn, who string) (*aiConn, error) {
	if c.agent.State != "on" { // the answer is the same as without a name
		return c, nil
	}
	client := keyPart(c.token) + "/" + strings.ToLower(who)
	s.grant.Lock() // two first calls at once are one agent
	defer s.grant.Unlock()
	l := s.agentsWhere(`client=?`, client)
	if len(l) == 0 {
		if n := len(s.keyAgents(c.token)) - 1; n >= hubMost {
			return nil, fmt.Errorf("%d AIs use this key already, which is the limit. The person can remove one in %s", n, s.a.aiPlace())
		}
		full, err := s.a.loadUser(c.user.ID)
		if err != nil {
			return nil, err
		}
		g, err := s.newAgent(full, who+hubMark(c.agent.Name), who, client, c.ip)
		if err != nil {
			return nil, err
		}
		if g.State == "waiting" { // an admin allowed the key
			_, _ = s.a.st.exec(`UPDATE ai_agents SET state='on' WHERE id=?`, g.ID)
		}
		if l = s.agentsWhere(`id=?`, g.ID); len(l) == 0 {
			return nil, errors.New("couldn't add the agent; try again")
		}
		s.changed(full.ID)
	}
	n := *c
	n.agent, n.id = &l[0], -l[0].row
	return s.seen(&n), nil
}

// hubName is the AI a call says it comes from, "" when it doesn't say. The program's word
// counts for more than the model's, and they can't differ.
func hubName(r *http.Request, meta map[string]json.RawMessage, args map[string]any) (string, error) {
	var in, by string
	_ = json.Unmarshal(meta[hubMeta], &by)
	if by == "" {
		by = r.Header.Get(hubHeader)
	}
	in, _ = args[hubArg].(string)
	delete(args, hubArg)
	tidy := func(n string) string { return strings.Join(strings.Fields(aiText(n, 40, false)), " ") }
	if by, in = tidy(by), tidy(in); by != "" && in != "" && !strings.EqualFold(by, in) {
		return "", fmt.Errorf("the program says that you are %q, so you can't go by %q. Leave %q out", by, in, hubArg)
	}
	if by == "" {
		by = in
	}
	return by, nil
}
