package main

// A hub: one program with one key, and several AIs behind it. It says which one a call comes
// from. One that knows agents (it reads so in what initialize answers) also says who there
// is, by IDs of its own, with agents/sync, and hears what waits for them, so that it can tell
// them. docs/CONNECT.md section 9 and the wiki's page ai-hub have the protocol. What a hub
// says counts below its own key and nowhere else.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"burrow/internal/product"
)

// Where a hub says who calls: in the call's _meta by ID and name; by name alone there, in a
// header, or in an input every tool then has, for a hub that passes on nothing else.
const (
	hubByID   = "agent"
	hubMeta   = product.ID + "/agent"
	hubHeader = product.Name + "-Agent"
	hubArg    = "as"
	hubMost   = 60          // agents of one key
	hubKeep   = 4 * hubMost // with those that are gone, which come back as who they were
	hubWaits  = 200         // told in one answer
	hubByIDAt = " "         // begins an ID in place of a name in ai_agents.client: no name begins with it
)

// hubAI is an AI as its hub speaks of it. Without id it is only known by name.
type hubAI struct{ id, name string }

func (h hubAI) client(token int64) string {
	if h.id == "" {
		return keyPart(token) + "/" + strings.ToLower(h.name)
	}
	return keyPart(token) + "/" + hubByIDAt + h.id
}

// hubID is the ID a hub knows an agent by, or "".
func hubID(client string) string {
	if _, named := keyOf(client); !named {
		return ""
	}
	_, rest, _ := strings.Cut(client, "/")
	id, ok := strings.CutPrefix(rest, hubByIDAt)
	if !ok {
		return ""
	}
	return id
}

// hubMark ends the name of an agent a hub speaks for, so that it can't pass for another.
func hubMark(hub string) string { return " (" + hub + ")" }

// ---- what a hub says ----

func hubTidy(name string) string { return strings.Join(strings.Fields(aiText(name, 40, false)), " ") }

func hubSaid(id, name string) (hubAI, error) {
	if id == "" || aiText(id, 100, false) != id {
		return hubAI{}, errors.New("an AI's id has 1 to 100 characters that can be seen, and no space at either end")
	}
	if name = hubTidy(name); name == "" {
		name = hubTidy(id)
	}
	return hubAI{id, name}, nil
}

// hubAgent is who calls, by the hub's ID. What isn't an object is something else's.
func hubAgent(meta map[string]json.RawMessage) (hubAI, error) {
	raw := strings.TrimSpace(string(meta[hubByID]))
	if !strings.HasPrefix(raw, "{") {
		return hubAI{}, nil
	}
	var in struct{ ID, Name string }
	if json.Unmarshal([]byte(raw), &in) != nil {
		in.ID = ""
	}
	return hubSaid(in.ID, in.Name)
}

// hubCaller is the AI a call says it comes from, with no name when it doesn't say. The
// program's word counts for more than the model's, and they can't differ.
func hubCaller(r *http.Request, meta map[string]json.RawMessage, args map[string]any) (hubAI, error) {
	as := argS(args, hubArg)
	delete(args, hubArg)
	by, err := hubAgent(meta)
	if err != nil {
		return hubAI{}, err
	}
	if by.id == "" {
		var said string
		_ = json.Unmarshal(meta[hubMeta], &said)
		if said == "" {
			said = r.Header.Get(hubHeader)
		}
		by.name = hubTidy(said)
	}
	in := hubTidy(as)
	if by.name == "" {
		return hubAI{name: in}, nil
	}
	if in != "" && !strings.EqualFold(by.name, in) && as != by.id {
		return hubAI{}, fmt.Errorf("the program says that you are %q, so you can't go by %q. Leave %q out", by.name, in, hubArg)
	}
	return by, nil
}

// ---- who it is here ----

func (s *aiServer) hubAgents(token int64) []aiAgent {
	return slices.DeleteFunc(s.keyAgents(token), func(g aiAgent) bool { _, named := keyOf(g.Client); return !named })
}

// hubFind is by among the agents of its key. One that was known by name is taken over by the
// ID that comes with this name, unless another ID has the name too: then nobody can tell who
// it was, and what waits for it isn't given to the wrong one.
func (s *aiServer) hubFind(all []aiAgent, token int64, by hubAI) *aiAgent {
	var byName *aiAgent
	var same []*aiAgent // by ID, with this name
	for i := range all {
		g := &all[i]
		switch id := hubID(g.Client); {
		case id == "" && g.Client == (hubAI{name: by.name}).client(token):
			byName = g
		case id != "" && id == by.id:
			return g
		case id != "" && strings.EqualFold(g.hubName, by.name):
			same = append(same, g)
		}
	}
	if by.id == "" { // a call that says no more than the name
		if same = slices.DeleteFunc(same, func(g *aiAgent) bool { return g.gone > 0 }); len(same) == 1 {
			return same[0]
		}
		return byName
	}
	if byName == nil || len(same) > 0 {
		return nil
	}
	byName.Client = by.client(token)
	_, _ = s.a.st.exec(`UPDATE ai_agents SET client=? WHERE id=?`, byName.Client, byName.ID)
	return byName
}

// hubSet brings an agent in line with what its hub says of it now. The person's own name for
// it stays until the hub has another one than before; their no stays in any case.
func (s *aiServer) hubSet(g *aiAgent, by hubAI, hub, ip string) (changed bool) {
	if g.gone > 0 {
		g.gone, changed = 0, true
		_, _ = s.a.st.exec(`UPDATE ai_agents SET gone=0 WHERE id=?`, g.ID)
		s.log(g.user, g.ID, "back", "", g.Name, 0, ip)
	}
	if by.id == "" || by.name == g.hubName {
		return changed
	}
	was, name := g.Name, by.name+hubMark(hub)
	if g.hubName != "" || strings.EqualFold(g.Name, name) {
		g.Name = name
	}
	g.hubName = by.name
	_, _ = s.a.st.exec(`UPDATE ai_agents SET name=?, hub_name=? WHERE id=?`, g.Name, g.hubName, g.ID)
	if g.Name != was {
		s.log(g.user, g.ID, "renamed", "", g.Name, 0, ip)
	}
	return true
}

func (s *aiServer) hubAdd(c *aiConn, by hubAI, kind string) (*aiAgent, error) {
	// no waiting for an admin: one allowed the key
	g, err := s.addAgent(c.user, by.name+hubMark(c.agent.Name), by.name, by.client(c.token), "on", kind, c.ip)
	if err == nil && by.id != "" {
		g.hubName = by.name
		_, err = s.a.st.exec(`UPDATE ai_agents SET hub_name=? WHERE id=?`, g.hubName, g.ID)
	}
	return g, err
}

// named is the agent a hub says a call comes from. It has what the key has and no more.
func (s *aiServer) named(c *aiConn, by hubAI) (*aiConn, error) {
	if c.agent.State != "on" { // the answer is the same as without a name
		return c, nil
	}
	s.grant.Lock() // two first calls at once are one agent
	defer s.grant.Unlock()
	all := s.hubAgents(c.token)
	g := s.hubFind(all, c.token, by)
	if g == nil || g.gone > 0 {
		n := 0
		for _, x := range all {
			if x.gone == 0 {
				n++
			}
		}
		if n >= hubMost {
			return nil, fmt.Errorf("%d AIs use this key already, which is the limit. The person can remove one in %s", n, s.a.aiPlace())
		}
	}
	changed := g == nil
	if g == nil {
		made, err := s.hubAdd(c, by, "connected")
		if err != nil {
			return nil, err
		}
		if g = s.agent(made.ID); g == nil { // with its row
			return nil, errors.New("couldn't add the agent; try again")
		}
		s.hubPrune(c.token)
	} else {
		changed = s.hubSet(g, by, c.agent.Name, c.ip)
	}
	if changed {
		s.changed(c.user.ID)
	}
	n := *c
	n.agent, n.id, n.hears = g, -g.row, by.id != ""
	return s.seen(&n), nil
}

// hubPrune keeps a hub that has other IDs each time from filling the table. One the person
// turned off isn't forgotten: it would come back turned on.
func (s *aiServer) hubPrune(token int64) {
	all := s.hubAgents(token)
	over := len(all) - hubKeep
	slices.SortFunc(all, func(a, b aiAgent) int { return int(a.gone - b.gone) })
	for _, g := range all {
		if over > 0 && g.gone > 0 && g.State == "on" {
			s.dropAgent(g.ID)
			over--
		}
	}
}

// ---- agents/sync ----

// hubSync takes the full list of the AIs that may use the hub's key, and says what waits for
// them.
func (a *App) hubSync(r *http.Request, params json.RawMessage) (any, *rpcErr) {
	var p struct {
		Agents []struct{ ID, Name string }
	}
	if json.Unmarshal(params, &p) != nil {
		return nil, &rpcErr{-32602, "agents is a list of {\"id\", \"name\"}"}
	}
	if len(p.Agents) == 0 {
		return nil, &rpcErr{-32602, "the list is empty, which is taken for a mistake. Nothing was changed"}
	}
	var list []hubAI
	seen := map[string]bool{}
	for i, x := range p.Agents {
		by, err := hubSaid(x.ID, x.Name)
		if err != nil {
			return nil, &rpcErr{-32602, fmt.Sprintf("agents[%d]: %v. Nothing was changed", i, err)}
		}
		if !seen[by.id] {
			seen[by.id] = true
			list = append(list, by)
		}
	}
	out := map[string]any{"agents": 0, "waiting": []hubWaiting{}}
	c := authOf(r).drop
	if c == nil || c.agent.State != "on" {
		return out, nil
	}
	if !a.keyRate(c.token) {
		return nil, &rpcErr{-32000, errKeyRate.Error()}
	}
	if more := len(list) - hubMost; more > 0 {
		list, out["left_out"] = list[:hubMost], more
	}
	if err := a.ai.hubList(c, list); err != nil {
		return nil, &rpcErr{-32603, err.Error()}
	}
	out["agents"], out["waiting"] = len(list), a.ai.hubWaiting(c.token, "")
	return out, nil
}

func (s *aiServer) hubList(c *aiConn, list []hubAI) error {
	s.grant.Lock()
	defer s.grant.Unlock()
	names := map[string]int{}
	for _, by := range list {
		names[strings.ToLower(by.name)]++
	}
	all := s.hubAgents(c.token)
	here := map[string]bool{}
	changed := false
	var fresh []hubAI
	for _, by := range list {
		look := by
		if names[strings.ToLower(by.name)] > 1 {
			look.name = "" // two of one name: neither takes it over
		}
		g := s.hubFind(all, c.token, look)
		if g == nil {
			fresh = append(fresh, by)
			continue
		}
		here[g.ID] = true
		changed = s.hubSet(g, by, c.agent.Name, c.ip) || changed
	}
	for _, g := range all {
		if !here[g.ID] && g.gone == 0 {
			_, _ = s.a.st.exec(`UPDATE ai_agents SET gone=? WHERE id=?`, now(), g.ID)
			s.log(g.user, g.ID, "gone", "", g.Name, 0, c.ip)
			s.cutAgent(g)
			changed = true
		}
	}
	for _, by := range fresh {
		if _, err := s.hubAdd(c, by, "added"); err != nil {
			return err
		}
		changed = true
	}
	if changed {
		s.hubPrune(c.token)
		s.changed(c.user.ID)
	}
	return nil
}

// ---- what waits ----

// hubWaiting is something left for an AI of a hub. The words in it are someone else's.
type hubWaiting struct {
	To    string `json:"to"` // the hub's ID
	ID    string `json:"id"`
	Title string `json:"title"`
	From  string `json:"from"`
	Until string `json:"until"`
	Tool  string `json:"tool"` // that gets it, called with the id
}

// hubWaiting is what the AIs of a key haven't fetched yet, all of it or of one share. What
// one left for itself it knows.
func (s *aiServer) hubWaiting(token int64, share string) []hubWaiting {
	out := []hubWaiting{}
	rows, err := s.a.st.db.Query(`SELECT a.client,s.id,s.title,s.from_name,s.ends FROM ai_share_to t JOIN ai_shares s ON s.id=t.share_id JOIN ai_agents a ON a.id=t.agent_id
		WHERE substr(a.client,1,length(?1))=?1 AND a.user_id=s.user_id AND a.state='on' AND a.gone=0 AND t.got=0 AND s.ended=0 AND s.ready>0 AND s.ends>?2 AND s.from_agent<>a.id AND (?3='' OR s.id=?3)
		ORDER BY s.ready DESC, s.id, a.id LIMIT ?4`, keyPart(token)+"/"+hubByIDAt, now(), share, hubWaits)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var w hubWaiting
		var client string
		var ends int64
		if rows.Scan(&client, &w.ID, &w.Title, &w.From, &ends) == nil {
			w.To, w.Title, w.From, w.Until = hubID(client), aiText(w.Title, 100, false), aiText(w.From, 100, false), aiTime(ends)
			w.Tool = dropNames["get_share"] // a key is for /mcp, where the tools are called this
			out = append(out, w)
		}
	}
	return out
}

// hubLeft is the _meta of an answer about something that was just left: what the hub can tell
// its AIs of. out is that answer.
func (s *aiServer) hubLeft(c *aiConn, out map[string]any) map[string]any {
	id, _ := out["id"].(string)
	if c.token == 0 || !c.scope.Hub || id == "" {
		return nil
	}
	if l := s.hubWaiting(c.token, id); len(l) > 0 {
		return map[string]any{"waiting": l}
	}
	return nil
}

// hubTells says whom the sender of sh, c, has to tell about it: not those whose hub does. A
// call that says only a name comes from a program that hears nothing of it.
func (s *aiServer) hubTells(c *aiConn, sh *aiShare, words string) string {
	told := 0
	var rest []string
	for _, t := range sh.To {
		g := s.agent(t.Agent)
		if g == nil || t.Agent == sh.Agent {
			continue
		}
		if tok, _ := keyOf(g.Client); c != nil && c.hears && tok == c.token && hubID(g.Client) != "" {
			told++
		} else {
			rest = append(rest, g.Name)
		}
	}
	switch {
	case told == 0:
		return "Nobody is notified. Tell the receiver: " + words
	case len(rest) == 0:
		return "The receiver hears of it by itself, from the program you run in."
	}
	return "Those that run in the same program as you hear of it by themselves. Tell " + aiAnd(rest) + ": " + words
}
