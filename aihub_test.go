package main

// A hub that says which AIs it has and which one calls: a stand-in for one, over real HTTP.

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

type hubWait struct{ To, ID, Title, From, Until, Tool string }

// crew is the hub's side: one key, and its AIs by the hub's own IDs.
type crew struct {
	*ai
	key    int64
	agents bool // the server said that it knows them
}

func (e *aiEnv) crew(name string, more M) *crew {
	e.t.Helper()
	a, id := e.key(name, with(M{"folders": []string{"Music"}, "tools": readScope, "dropoff": true, "hub": true}, more))
	c := &crew{ai: a, key: id}
	c.agents = knowsAgents(a)
	return c
}

func knowsAgents(a *ai) bool {
	a.e.t.Helper()
	var out struct {
		Result struct {
			Capabilities struct {
				Experimental struct{ Agents struct{ Version int } }
			}
		}
	}
	a.rpc(aiFiles, "initialize", M{"protocolVersion": "2025-06-18"}).into(a.e.t, &out)
	return out.Result.Capabilities.Experimental.Agents.Version == 1
}

type synced struct {
	Result struct {
		Agents  int
		LeftOut int `json:"left_out"`
		Waiting []hubWait
	}
	Error *mcpErr
}

// has says who is there; each is an ID and a name.
func (c *crew) has(who ...string) synced {
	c.e.t.Helper()
	l := []M{}
	for i := 0; i < len(who); i += 2 {
		l = append(l, M{"id": who[i], "name": who[i+1]})
	}
	return c.sync(l)
}

func (c *crew) sync(l any) (out synced) {
	c.e.t.Helper()
	c.rpc(aiFiles, "agents/sync", M{"agents": l}).into(c.e.t, &out)
	return out
}

type hubOut struct {
	Result struct {
		Content []struct{ Text string }
		IsError bool
		Meta    struct{ Waiting []hubWait } `json:"_meta"`
	}
}

func (o hubOut) text() (s string) {
	for _, c := range o.Result.Content {
		s += c.Text
	}
	return s
}

// as calls for one of the hub's AIs.
func (c *crew) as(id, name, tool string, args M) (out hubOut) {
	c.e.t.Helper()
	c.rpc(aiFiles, "tools/call", M{"name": tool, "arguments": args, "_meta": M{"agent": M{"id": id, "name": name}}}).into(c.e.t, &out)
	return out
}

func (c *crew) you(id, name string) (string, string) {
	c.e.t.Helper()
	var v struct{ You struct{ ID, Name string } }
	out := c.as(id, name, "dropoff_agents", nil)
	if out.Result.IsError || json.Unmarshal([]byte(out.text()), &v) != nil {
		c.e.t.Fatal(out)
	}
	return v.You.ID, v.You.Name
}

// others are who an AI is offered to send to, by name.
func others(a *ai) map[string]string {
	a.e.t.Helper()
	tool := map[string]string{aiFiles: "dropoff_agents", aiShares: "agents"}[a.server]
	out := map[string]string{}
	for _, o := range a.ok(tool, nil)["others"].([]any) {
		out[o.(M)["name"].(string)] = o.(M)["id"].(string)
	}
	return out
}

func TestAIHubSaysItKnowsAgents(t *testing.T) {
	e := newAIEnv(t)
	c := e.crew("Crew", nil)
	if !c.agents {
		t.Error("a hub isn't told")
	}
	plain, _ := e.key("Laptop", M{"folders": []string{"Music"}, "tools": readScope, "dropoff": true})
	signed := e.connect(e.b, aiFiles, claudeDoc, claudeBack, "Claude", M{"scope": M{"folders": []string{"Music"}, "tools": readScope, "dropoff": true}})
	for _, a := range []*ai{plain, signed} {
		if knowsAgents(a) {
			t.Error("told to one that is no hub")
		}
		if s := a.rpc(aiFiles, "agents/sync", M{"agents": []M{{"id": "x", "name": "X"}}}).body; !strings.Contains(s, "-32601") {
			t.Error(s)
		}
	}
	if len(others(plain)) != 2 { // Crew and Claude
		t.Error(others(plain))
	}
}

func TestAIHubWhoIsThere(t *testing.T) {
	e := newAIEnv(t)
	desk := e.agent("Desk")
	c := e.crew("Crew", nil)
	if out := c.has("a1", "Reviewer", "a2", "Builder"); out.Error != nil || out.Result.Agents != 2 || out.Result.LeftOut != 0 || len(out.Result.Waiting) != 0 {
		t.Fatal(out)
	}
	l := others(desk)
	if l["Reviewer (Crew)"] == "" || l["Builder (Crew)"] == "" {
		t.Fatal("not offered before they called:", l)
	}
	// left for one that never called: it hears of it in the hub, and finds it
	sh := desk.ok("share", M{"title": "Plan", "files": textFile("a.txt", "secret"), "to": []string{l["Reviewer (Crew)"]}})
	out := c.has("a1", "Reviewer", "a2", "Builder")
	if len(out.Result.Waiting) != 1 || out.Result.Waiting[0] != (hubWait{"a1", sh["id"].(string), "Plan", "Desk", sh["ends"].(string), "dropoff_get"}) {
		t.Fatal(out)
	}
	if id, name := c.you("a1", "Reviewer"); id != l["Reviewer (Crew)"] || name != "Reviewer (Crew)" {
		t.Error(id, name)
	}
	if got := c.as("a2", "Builder", "dropoff_get", M{"id": sh["id"]}); !got.Result.IsError {
		t.Error("another one opened it")
	}
	if got := c.as("a1", "Reviewer", "dropoff_get", M{"id": sh["id"]}); got.Result.IsError || !strings.Contains(got.text(), "secret") {
		t.Error(got)
	}
	if out = c.has("a1", "Reviewer", "a2", "Builder"); len(out.Result.Waiting) != 0 {
		t.Error("it has it, and is told again:", out)
	}

	// another name is the same AI, with the call or with the list
	id, _ := c.you("a1", "Reviewer")
	if id2, name := c.you("a1", "Checker"); id2 != id || name != "Checker (Crew)" {
		t.Error(id2, name)
	}
	c.has("a1", "Critic", "a2", "Builder")
	if others(desk)["Critic (Crew)"] != id {
		t.Error(others(desk))
	}
	// what the person calls it stays, until the hub calls it something else
	e.b.want(200, "PATCH", netURL+"/api/ai/agents/"+id, M{"name": "My critic"})
	c.has("a1", "Critic", "a2", "Builder")
	if _, name := c.you("a1", "Critic"); name != "My critic" {
		t.Error(name)
	}
	c.has("a1", "Judge", "a2", "Builder")
	if others(desk)["Judge (Crew)"] != id {
		t.Error(others(desk))
	}

	// gone: not offered, what waits stays until its time is up, and back it is the same one
	sh = desk.ok("share", M{"title": "Second", "files": textFile("a.txt", "x"), "to": []string{id}})
	if out = c.has("a2", "Builder"); out.Result.Agents != 1 || len(out.Result.Waiting) != 0 {
		t.Error(out)
	}
	if others(desk)["Judge (Crew)"] != "" {
		t.Error("offered, and gone")
	}
	desk.no("share", M{"title": "x", "files": textFile("a", "b"), "to": []string{id}}, "no agent with the ID")
	if s := e.b.want(200, "GET", netURL+"/api/ai", nil).body; strings.Contains(s, "Judge") {
		t.Error("the page shows one that is gone")
	}
	if e.s.share(sh["id"].(string)).Ended != 0 {
		t.Error("what waited for it has ended")
	}
	if s := e.b.want(200, "GET", netURL+"/api/ai/log?agent="+id, nil).body; !strings.Contains(s, "Judge") {
		t.Error("no history:", s)
	}
	if out = c.has("a1", "Judge", "a2", "Builder"); len(out.Result.Waiting) != 1 || others(desk)["Judge (Crew)"] != id {
		t.Error(out)
	}
	c.has("a2", "Builder")
	if back, _ := c.you("a1", "Judge"); back != id || others(desk)["Judge (Crew)"] != id {
		t.Error("the hub lets it call, and it isn't there")
	}

	// the person's no is worth more than the hub's list
	e.b.want(200, "PATCH", netURL+"/api/ai/agents/"+id, M{"state": "off"})
	for range 2 {
		if out = c.has("a1", "Judge", "a2", "Builder"); len(out.Result.Waiting) != 0 || others(desk)["Judge (Crew)"] != "" {
			t.Error(out)
		}
		c.has("a2", "Builder")
	}
	if got := c.as("a1", "Judge", "read_text_file", M{"path": "Music/in Music.txt"}); !got.Result.IsError || !strings.Contains(got.text(), "turned off") {
		t.Error(got)
	}
}

func TestAIHubBadLists(t *testing.T) {
	e := newAIEnv(t)
	desk := e.agent("Desk")
	c := e.crew("Crew", nil)
	c.has("a1", "Reviewer")
	for _, bad := range []any{[]M{}, nil, "a1", []M{{"name": "X"}}, []M{{"id": ""}}, []M{{"id": " a1"}}, []M{{"id": "a\u202e1"}}, []M{{"id": strings.Repeat("a", 101)}}, []M{{"id": 5}}} {
		if out := c.sync(bad); out.Error == nil || out.Error.Code != -32602 {
			t.Error(bad, out)
		}
	}
	if len(others(desk)) != 2 {
		t.Error("a mistake changed something:", others(desk))
	}
	// names are other people's words
	c.has("a1", "  Re\nviewer\u202e "+strings.Repeat("x", 60), "a1", "Twice", "a2", "", "A1", "Capitals")
	l := others(desk)
	if len(l) != 4 || l["a2 (Crew)"] == "" || l["Capitals (Crew)"] == "" || l["Re viewer "+strings.Repeat("x", 30)+" (Crew)"] == "" {
		t.Error(l)
	}
	if out := c.as("bad\n", "X", "dropoff_agents", nil); !out.Result.IsError {
		t.Error(out)
	}
	// more than there may be: the first ones, and those that go make room
	many := func(from, n int) (l []M) {
		for i := range n {
			l = append(l, M{"id": fmt.Sprint("n", from+i), "name": fmt.Sprint("N", from+i)})
		}
		return l
	}
	for _, from := range []int{0, 1000, 2000, 3000, 4000, 5000} {
		if out := c.sync(many(from, hubMost+3)); out.Result.Agents != hubMost || out.Result.LeftOut != 3 {
			t.Fatal(out)
		}
	}
	if out := c.as("n9", "N9", "dropoff_agents", nil); !out.Result.IsError || !strings.Contains(out.text(), "limit") {
		t.Error(out)
	}
	if n := len(e.s.keyAgents(c.key)); n > hubKeep+1 {
		t.Error(n, "are kept")
	}
	e.agent("Another") // the person's own have their own limit
}

func TestAIHubTakesOverNames(t *testing.T) {
	e := newAIEnv(t)
	desk := e.agent("Desk")
	c := e.crew("Crew", nil)
	by := func(name string) string {
		return c.ok("dropoff_agents", M{hubArg: name})["you"].(M)["id"].(string)
	}
	rev, bld, two := by("reviewer"), by("Builder"), by("Twin")
	sh := desk.ok("share", M{"title": "Plan", "files": textFile("a", "b"), "to": []string{rev}})
	// as they are in a database from before: this is what an update finds
	for _, q := range []string{`ALTER TABLE ai_agents DROP COLUMN hub_name`, `ALTER TABLE ai_agents DROP COLUMN gone`} {
		if _, err := e.a.st.exec(q); err != nil {
			t.Fatal(err)
		}
	}
	e.restart()
	e.up()
	out := c.has("a1", "Reviewer", "a3", "Twin", "a4", "twin")
	if len(out.Result.Waiting) != 1 || out.Result.Waiting[0].To != "a1" || out.Result.Waiting[0].ID != sh["id"] {
		t.Error(out)
	}
	if id, name := c.you("a1", "Reviewer"); id != rev || name != "Reviewer (Crew)" {
		t.Error(id, name)
	}
	if id, _ := c.you("a3", "Twin"); id == two {
		t.Error("it can't be told which of two it was")
	}
	if id, _ := c.you("a8", "Twin"); id == two { // later, too
		t.Error("another ID has the name")
	}
	if id := by("REVIEWER"); id != rev { // a call that says only the name
		t.Error(id)
	}
	// by the call, too; and never what another ID has
	e.b.want(200, "PATCH", netURL+"/api/ai/agents/"+bld, M{"name": "My builder"})
	if id, name := c.you("a2", "Builder"); id != bld || name != "My builder" {
		t.Error(id, name)
	}
	if id, _ := c.you("a9", "Builder"); id == bld {
		t.Error("two IDs are one AI")
	}
}

func TestAIHubNamesTheCaller(t *testing.T) {
	e := newAIEnv(t)
	c := e.crew("Crew", nil)
	c.has("a1", "Reviewer")
	list := func(meta M) string {
		return c.rpc(aiFiles, "tools/list", M{"_meta": meta}).body
	}
	if s := list(M{"agent": M{"id": "a1", "name": "Reviewer"}}); strings.Contains(s, `"as":`) || !strings.Contains(s, "dropoff_send") {
		t.Error(s)
	}
	if s := list(nil); !strings.Contains(s, `"as":`) {
		t.Error("a hub without this isn't offered as")
	}
	if g := e.s.agentsWhere(`hub_name='Reviewer'`); len(g) != 1 || g[0].LastUsed != 0 {
		t.Error("looking at the tools isn't being here:", g)
	}
	for as, ok := range map[string]bool{"Reviewer": true, "reviewer": true, "a1": true, "Builder": false} {
		if out := c.as("a1", "Reviewer", "dropoff_list", M{hubArg: as}); out.Result.IsError == ok {
			t.Error(as, out)
		}
	}
	// the history says who read what
	c.as("a1", "Reviewer", "read_text_file", M{"path": "Music/in Music.txt"})
	if s := e.b.want(200, "GET", fmt.Sprintf("%s/api/tokens/%d/activity", netURL, c.key), nil).body; !strings.Contains(s, `"who":"Reviewer"`) {
		t.Error(s)
	}
}

func TestAIHubHearsWhatIsLeft(t *testing.T) {
	e := newAIEnv(t)
	desk := e.agent("Desk")
	c := e.crew("Crew", nil)
	c.has("a1", "Reviewer", "a2", "Builder", "a3", "Off")
	rev, _ := c.you("a1", "Reviewer")
	bld, _ := c.you("a2", "Builder")
	off, _ := c.you("a3", "Off")
	send := func(to ...string) hubOut {
		return c.as("a1", "Reviewer", "dropoff_send", M{"title": "Plan", "files": textFile("a", "b"), "to": to})
	}
	out := send(rev, bld, desk.id, off)
	tos := []string{}
	for _, w := range out.Result.Meta.Waiting {
		tos = append(tos, w.To)
		if w.Title != "Plan" || w.From != "Reviewer (Crew)" || w.Until == "" || w.Tool != "dropoff_get" || !strings.HasPrefix(w.ID, "sh-") {
			t.Error(w)
		}
	}
	if slices.Sort(tos); fmt.Sprint(tos) != "[a2 a3]" {
		t.Error(tos)
	}
	// the sender hears who has to be told, and who hears it by itself
	if s := send(bld).text(); strings.Contains(s, "Nobody is notified") || !strings.Contains(s, "hears of it by itself") {
		t.Error(s)
	}
	if s := out.text(); !strings.Contains(s, "Tell Desk") {
		t.Error(s)
	}
	if s := send(desk.id).text(); !strings.Contains(s, "Nobody is notified") {
		t.Error(s)
	}
	// a program that has the key and says only a name doesn't know what is left, so it can't tell
	if s := jsonString(c.ok("dropoff_send", M{hubArg: "Reviewer", "title": "Plan", "files": textFile("a", "b"), "to": []string{bld}})); !strings.Contains(s, "Nobody is notified") {
		t.Error(s)
	}
	if out := send(desk.id); out.Result.Meta.Waiting != nil {
		t.Error("told of what is for someone else:", out)
	}
	// only when it is ready, once
	begun := c.as("a1", "Reviewer", "dropoff_send", M{"title": "Long", "files": []any{M{"name": "a.txt", "text": "one", "more": true}}, "to": []string{bld}})
	var sh struct{ ID string }
	_ = json.Unmarshal([]byte(begun.text()), &sh)
	last := M{"id": sh.ID, "file": 1, "text": "two", "at": 3}
	if begun.Result.Meta.Waiting != nil {
		t.Error("nothing is there yet:", begun)
	}
	if got := c.as("a1", "Reviewer", "dropoff_continue", last).Result.Meta.Waiting; len(got) != 1 || got[0].To != "a2" || got[0].ID != sh.ID {
		t.Error(got)
	}
	if got := c.as("a1", "Reviewer", "dropoff_continue", last); got.Result.IsError || got.Result.Meta.Waiting != nil {
		t.Error("told twice:", got)
	}
	// a copy of a file
	if got := c.as("a1", "Reviewer", "dropoff_send_from_files", M{"title": "Song", "paths": []string{"Music/in Music.txt"}, "to": []string{bld}}).Result.Meta.Waiting; len(got) != 1 || got[0].Title != "Song" {
		t.Error(got)
	}
}

// A hub's word ends at its own key.
func TestAIHubsApart(t *testing.T) {
	e := newAIEnv(t)
	desk := e.agent("Desk")
	c, d := e.crew("Crew", nil), e.crew("Guild", nil)
	c.has("a1", "Reviewer")
	d.has("a1", "Reviewer", "b2", "Other")
	mine, _ := c.you("a1", "Reviewer")
	theirs, _ := d.you("a1", "Reviewer")
	if mine == theirs {
		t.Fatal("an ID of one hub counts at another")
	}
	sh := desk.ok("share", M{"title": "Plan", "files": textFile("a", "b"), "to": []string{mine}})
	if out := d.has("a1", "Reviewer"); len(out.Result.Waiting) != 0 {
		t.Error("another hub hears of it:", out)
	}
	if out := d.as("a1", "Reviewer", "dropoff_get", M{"id": sh["id"]}); !out.Result.IsError {
		t.Error("another hub opens it")
	}
	if got := d.as("a1", "Reviewer", "dropoff_send", M{"title": "x", "files": textFile("a", "b"), "to": []string{mine}}); got.Result.IsError || got.Result.Meta.Waiting != nil || !strings.Contains(got.text(), "Nobody is notified") {
		t.Error(got)
	}
	// the list of one says nothing about the other's
	if id := others(desk)["Reviewer (Crew)"]; id != mine {
		t.Error(others(desk))
	}
	// an address made for one that is gone ends with it
	var got M
	_ = json.Unmarshal([]byte(c.as("a1", "Reviewer", "dropoff_get", M{"id": sh["id"]}).Result.Content[0].Text), &got)
	cmd := cmdOf(aiFileOf(got, 0), "download")
	if out, err := e.sh(t.TempDir(), cmd); err != nil {
		t.Fatal(out, err)
	}
	c.has("a5", "New")
	if out, err := e.sh(t.TempDir(), cmd); err == nil {
		t.Error("gone, and fetches:", out)
	}
	// not a hub any more: nobody is reached through it
	p := fmt.Sprintf("%s/api/tokens/%d", netURL, d.key)
	d.has("b2", "Other")
	e.b.want(200, "PATCH", p, M{"scope": M{"folders": []string{"Music"}, "tools": readScope, "dropoff": true}})
	if l := others(desk); l["Other (Guild)"] != "" || l["Guild"] == "" {
		t.Error(l)
	}
	// without the drop-off there is nothing to be in
	e.b.want(200, "PATCH", p, M{"scope": M{"folders": []string{"Music"}, "tools": readScope, "hub": true}})
	if out := d.has("b2", "Other"); out.Error != nil || out.Result.Agents != 0 || !knowsAgents(d.ai) {
		t.Error(out)
	}
	if out := d.as("b2", "Other", "list_directory", M{"path": "Music"}); out.Result.IsError {
		t.Error(out)
	}
}
