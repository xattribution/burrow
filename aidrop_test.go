package main

// One connection for the files and the drop-off, keys that have both, several AIs behind one
// key, and folders in which an AI may only read.

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"burrow/internal/broker/brokertest"
)

func (a *ai) tools() map[string]mcpTool {
	a.e.t.Helper()
	var out struct{ Result struct{ Tools []mcpTool } }
	a.rpc(a.server, "tools/list", M{}).into(a.e.t, &out)
	l := map[string]mcpTool{}
	for _, t := range out.Result.Tools {
		l[t.Name] = t
	}
	return l
}

func (a *ai) instructions() string {
	a.e.t.Helper()
	var out struct{ Result struct{ Instructions string } }
	a.rpc(a.server, "initialize", M{"protocolVersion": "2025-06-18"}).into(a.e.t, &out)
	return out.Result.Instructions
}

// key makes a key and comes in with it from outside.
func (e *aiEnv) key(name string, scope M) (*ai, int64) {
	e.t.Helper()
	e.b.want(200, "PUT", netURL+"/api/settings", M{"public_mcp": true})
	var tok struct{ Token string }
	e.b.want(200, "POST", netURL+"/api/tokens", M{"name": name, "scope": scope}).into(e.t, &tok)
	var id int64
	_ = e.a.st.db.QueryRow(`SELECT id FROM tokens WHERE hash=?`, sha(tok.Token)).Scan(&id)
	return &ai{e: e, server: aiFiles, access: tok.Token, from: e.browser("160.79.104.9")}, id
}

func me(a *ai) string {
	a.e.t.Helper()
	return a.ok("dropoff_agents", nil)["you"].(M)["id"].(string)
}

var readScope = M{"search_files": "on", "list_directory": "on", "read_text_file": "on"}

func with(m M, more M) M {
	out := M{}
	for k, v := range m {
		out[k] = v
	}
	for k, v := range more {
		out[k] = v
	}
	return out
}

func TestAIBothAtOnce(t *testing.T) {
	e := newAIEnv(t)
	old := e.agent("Older") // at /share/mcp, as before
	scope := M{"folders": []string{"Music"}, "tools": readScope, "dropoff": true}
	a := e.connect(e.b, aiFiles, claudeDoc, claudeBack, "Claude", M{"scope": scope})
	l := a.tools()
	for _, n := range []string{"search_files", "read_text_file", "dropoff_agents", "dropoff_send", "dropoff_get", "dropoff_send_from_files"} {
		if l[n].Name == "" {
			t.Error(n, "isn't offered")
		}
	}
	for _, n := range []string{"share", "get_share", "agents", "share_with_agents", "delete_item", "create_share_link"} {
		if l[n].Name != "" {
			t.Error(n, "is offered")
		}
	}
	id := me(a)

	// in both directions with one that was connected before, in the words each knows
	sent := a.ok("dropoff_send", M{"title": "Plan", "files": textFile("plan.md", "one"), "to": []string{old.id}})
	if s := fmt.Sprint(sent); strings.Contains(s, "\ue000") || strings.Contains(s, "list_shares") {
		t.Error(s)
	}
	old.ok("get_share", M{"id": sent["id"]})
	back := old.ok("share", M{"title": "Answer", "files": textFile("a.md", "two"), "to": []string{id}})
	if got := a.ok("dropoff_get", M{"id": back["id"]}); got["title"] != "Answer" {
		t.Error(got)
	}
	a.no("dropoff_get", M{"id": "sh-nothing"}, "dropoff_list shows")
	old.no("get_share", M{"id": "sh-nothing"}, "list_shares shows")
	copied := a.ok("dropoff_send_from_files", M{"title": "Song", "paths": []string{"Music/in Music.txt"}, "to": []string{old.id}})
	if got := old.ok("get_share", M{"id": copied["id"]}); got["from"].(M)["id"] != id {
		t.Error("a copy from the files is its agent's:", got["from"])
	}
	a.no("dropoff_send_from_files", M{"title": "x", "paths": []string{"Work/in Work.txt"}, "to": []string{old.id}}, "")

	// each ability by itself, on the same connection, which goes on
	var tok int64
	_ = e.a.st.db.QueryRow(`SELECT token_id FROM ai_conns WHERE agent_id=?`, id).Scan(&tok)
	p := fmt.Sprintf("%s/api/tokens/%d", netURL, tok)
	e.b.want(200, "PATCH", p, M{"scope": with(scope, M{"dropoff": false})})
	a.no("dropoff_list", nil, "no drop-off here")
	if a.tools()["dropoff_list"].Name != "" || !strings.Contains(a.instructions(), "You have no drop-off here") {
		t.Error("it still reads that it has the drop-off")
	}
	old.no("share", M{"title": "x", "files": textFile("a", "b"), "to": []string{id}}, "no agent with the ID")
	e.b.want(200, "PATCH", p, M{"scope": M{"folders": []string{}, "none_here": true, "tools": readScope, "dropoff": true}})
	if me(a) != id {
		t.Error("another agent than before")
	}
	a.no("read_text_file", M{"path": "Music/in Music.txt"}, "aren't allowed to use")
	if s := a.instructions(); !strings.Contains(s, "no access to the person's files") || a.tools()["search_files"].Name != "" {
		t.Error(s)
	}
	e.b.want(400, "PATCH", p, M{"scope": M{"folders": []string{}, "none_here": true, "tools": readScope}}) // neither

	// what the server has turned off
	e.b.want(200, "PATCH", p, M{"scope": scope})
	e.set(func(c *aiSettings) { c.FilesOn = false })
	if l := a.tools(); l["search_files"].Name != "" || l["dropoff_send"].Name == "" {
		t.Error(l)
	}
	e.set(func(c *aiSettings) { c.FilesOn, c.ShareOn = true, false })
	if l := a.tools(); l["search_files"].Name == "" || l["dropoff_send"].Name != "" {
		t.Error(l)
	}
	e.set(func(c *aiSettings) { c.ShareOn = true })

	// removing the agent removes the AI, its folders too
	e.b.want(200, "DELETE", netURL+"/api/ai/agents/"+id, nil)
	if a.rpc(aiFiles, "ping", nil).code != 401 {
		t.Error("removed, and still signed in")
	}
}

// Someone with the two connections from before adds the one address and goes on as the agent
// they had. It keeps its ID, and what was on its way to it.
func TestAIOneInsteadOfTwo(t *testing.T) {
	e := newAIEnv(t)
	other := e.connect(e.b, aiShares, codeDoc, "http://localhost:9/callback", "Desk", nil)
	old := e.agent("Claude")
	sent := other.ok("share", M{"title": "Plan", "files": textFile("plan.md", "one"), "to": []string{old.id}})
	id := e.asks(e.b, e.authorizeURL(aiFiles, claudeDoc, claudeBack))
	var page struct {
		Files, Dropoff bool
		Before         []aiBefore
	}
	e.b.want(200, "GET", netURL+"/api/ai/asks/"+id, nil).into(t, &page)
	if !page.Files || !page.Dropoff || len(page.Before) != 1 || page.Before[0].Agent != old.id || page.Before[0].ID != 0 {
		t.Fatal(page)
	}
	scope := M{"folders": []string{"Music"}, "tools": readScope, "dropoff": true}
	e.b.want(400, "POST", netURL+"/api/ai/asks/"+id, M{"allow": true, "continue": other.id, "scope": scope}) // another program's
	a := e.connect(e.b, aiFiles, claudeDoc, claudeBack, "Claude", M{"continue": old.id, "scope": scope})
	if me(a) != old.id || old.rpc(aiShares, "ping", nil).code != 401 {
		t.Error("it should be the same agent, signed in once")
	}
	a.ok("dropoff_get", M{"id": sent["id"]})
	// the sign-in ends: the agent waits, and the same program can go on as it
	e.b.want(200, "DELETE", fmt.Sprintf("%s/api/ai/connections/%d", netURL, e.a.ids(`SELECT id FROM ai_conns WHERE agent_id=?`, old.id)[0]), nil)
	if again := e.connect(e.b, aiFiles, claudeDoc, claudeBack, "Claude", M{"continue": old.id, "scope": scope}); me(again) != old.id {
		t.Error("another agent")
	}
}

// A device's own word on AIs is asked for through the server, given only on the device, and
// nobody but an AI's own call changes files this way.
func TestAIChangeSwitch(t *testing.T) {
	e := newAIEnv(t)
	at := netURL + "/api/peer/this" + aiChangePath
	says := func() string { return e.b.want(200, "GET", at, nil).body }
	if s := says(); !strings.Contains(s, "false") {
		t.Error(s)
	}
	e.b.want(404, "POST", at, M{"tool": "delete_item", "args": M{"path": "Music/in Music.txt"}, "folders": []string{"Music"}})
	e.b.old()
	e.b.want(403, "PUT", netURL+"/api/app/ai-change", M{"allowed": true}) // it lasts longer than an old session
	e.b.want(200, "POST", netURL+"/api/app/confirm", M{"password": goodPass})
	e.b.want(200, "PUT", netURL+"/api/app/ai-change", M{"allowed": true})
	if s := says(); !strings.Contains(s, "true") {
		t.Error(s)
	}
	k, _ := e.key("script", M{"folders": []string{"Music"}, "tools": readScope, "api": true})
	if g := k.from.send("PUT", netURL+"/api/app/ai-change", M{"allowed": true}, "Authorization", "Bearer "+k.access); g.code < 400 {
		t.Error("a key turned it on:", g.code)
	}
}

func TestAIFoldersToChange(t *testing.T) {
	e := newAIEnv(t)
	e.write("Work/mine/a.txt", "a")
	e.write("Work/theirs/b.txt", "b")
	tools := with(readScope, M{"write_text_file": "on", "move_item": "on", "delete_item": "on", "create_folder": "on"})
	scope := M{"folders": []string{"Work", "Music"}, "change": []string{"Work/mine"}, "tools": tools}
	e.b.want(400, "POST", netURL+"/api/tokens", M{"name": "x", "scope": with(scope, M{"folders": []string{"Music"}})}) // changing without reading
	a, id := e.key("Claude", scope)
	a.ok("write_text_file", M{"path": "Work/mine/new.txt", "text": "x"})
	a.ok("read_text_file", M{"path": "Work/theirs/b.txt"})
	for _, c := range []struct {
		tool string
		args M
	}{{"write_text_file", M{"path": "Work/theirs/new.txt", "text": "x"}}, {"write_text_file", M{"path": "Work/mine/../theirs/new.txt", "text": "x"}}, {"write_text_file", M{"path": "Work/minex.txt", "text": "x"}},
		{"delete_item", M{"path": "Work/theirs/b.txt"}}, {"move_item", M{"from": "Work/mine/a.txt", "to": "Work/theirs/a.txt"}}, {"move_item", M{"from": "Work/theirs/b.txt", "to": "Work/mine/b.txt"}},
		{"create_folder", M{"path": "Music/new"}}, {"move_item", M{"from": "Work/theirs", "to": "Work/mine/theirs"}}} {
		a.no(c.tool, c.args, "")
	}
	if s := a.instructions(); !strings.Contains(s, "in these folders only: 'Work/mine'") {
		t.Error(s)
	}
	// a version that doesn't know this finds no tool to change anything with
	var kept struct{ Tools M }
	var raw string
	_ = e.a.st.db.QueryRow(`SELECT scope FROM tokens WHERE id=?`, id).Scan(&raw)
	if _ = json.Unmarshal([]byte(raw), &kept); kept.Tools["search_files"] != "on" || kept.Tools["delete_item"] != nil {
		t.Error(raw)
	}
	// none at all
	e.b.want(200, "PATCH", fmt.Sprintf("%s/api/tokens/%d", netURL, id), M{"scope": with(scope, M{"change": []string{}})})
	a.no("write_text_file", M{"path": "Work/mine/more.txt", "text": "x"}, "")
	// without the list it is as before: everywhere it can read
	e.b.want(200, "PATCH", fmt.Sprintf("%s/api/tokens/%d", netURL, id), M{"scope": M{"folders": []string{"Work"}, "tools": tools}})
	a.ok("write_text_file", M{"path": "Work/theirs/new.txt", "text": "x"})
}

func TestAIKeyForBoth(t *testing.T) {
	e := newAIEnv(t)
	other := e.agent("Desk")
	a, tok := e.key("Laptop", M{"folders": []string{"Music"}, "tools": readScope, "dropoff": true})
	id := me(a)
	if !strings.HasPrefix(id, "laptop-") {
		t.Error(id)
	}
	// a file by command, both ways: its addresses are the key's
	sh := a.ok("dropoff_send", M{"title": "Data", "files": []any{M{"name": "d.bin", "bytes": 5}}, "to": []string{other.id}})
	dir := t.TempDir()
	if out, err := e.sh(dir, "printf hello > d.bin && "+cmdOf(aiFileOf(sh, 0), "upload")); err != nil {
		t.Fatal(out, err)
	}
	other.ok("get_share", M{"id": sh["id"]})
	back := other.ok("share", M{"title": "Back", "files": []any{M{"name": "b.bin", "base64": "AAEC"}}, "to": []string{id}})
	get := cmdOf(aiFileOf(a.ok("dropoff_get", M{"id": back["id"]}), 0), "download")
	if out, err := e.sh(dir, get); err != nil {
		t.Fatal(out, err)
	}
	// at the other address and at the API it is worth what it was
	if a.rpc(aiShares, "ping", nil).code != 401 {
		t.Error("a key at /share/mcp")
	}
	// the name is one name
	e.b.want(200, "PATCH", fmt.Sprintf("%s/api/tokens/%d", netURL, tok), M{"name": "Bench"})
	if g := e.s.agent(id); g.Name != "Bench" {
		t.Error(g.Name)
	}
	e.b.want(200, "PATCH", netURL+"/api/ai/agents/"+id, M{"name": "Workbench"})
	if g := e.b.want(200, "GET", netURL+"/api/tokens", nil); !strings.Contains(g.body, `"Workbench"`) || !strings.Contains(g.body, id) {
		t.Error(g.body)
	}
	// ended keys are nobody to send to, and their addresses end with them
	_, _ = e.a.st.exec(`UPDATE tokens SET expires=? WHERE id=?`, now()-1, tok)
	if s := fmt.Sprint(other.ok("agents", nil)); strings.Contains(s, id) {
		t.Error(s)
	}
	if out, err := e.sh(dir, get); err == nil {
		t.Error("a download with a key that has ended:", out)
	}
	e.b.want(200, "DELETE", fmt.Sprintf("%s/api/tokens/%d", netURL, tok), nil)
	if e.s.agent(id) != nil {
		t.Error("its agent outlives the key")
	}
	// the switch for all of it
	e.b.want(400, "POST", netURL+"/api/tokens", M{"name": "x", "scope": M{"folders": []string{}, "none_here": true, "tools": M{}}})
}

// hub calls as the program behind a key does, for one of its AIs.
func (a *ai) hub(tool string, args, meta M, head ...string) toolOut {
	a.e.t.Helper()
	g := a.from.send("POST", netURL+"/mcp", M{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": M{"name": tool, "arguments": args, "_meta": meta}}, append(head, "Authorization", "Bearer "+a.access)...)
	var out toolOut
	g.into(a.e.t, &out)
	return out
}

func TestAIHub(t *testing.T) {
	e := newAIEnv(t)
	claude := e.agent("Claude")
	scope := M{"folders": []string{"Music"}, "tools": readScope, "dropoff": true, "hub": true}
	h, tok := e.key("Crew", scope)
	base := me(h) // without a name it is the key itself
	who := func(out toolOut) (id, name string) {
		t.Helper()
		var v struct{ You struct{ ID, Name string } }
		if out.Result.IsError || json.Unmarshal([]byte(out.Result.Content[0].Text), &v) != nil {
			t.Fatal(out)
		}
		return v.You.ID, v.You.Name
	}
	id1, n1 := who(h.hub("dropoff_agents", nil, M{hubMeta: "Reviewer"}))
	id2, _ := who(h.hub("dropoff_agents", nil, nil, hubHeader, "Builder"))
	id3, _ := who(h.hub("dropoff_agents", M{hubArg: " reviewer "}, nil))
	if id1 == base || id1 != id3 || id2 == id1 || n1 != "Reviewer (Crew)" {
		t.Error(base, id1, id2, id3, n1)
	}
	// nobody passes for another: not for one that signed in, nor for one beside it
	id4, n4 := who(h.hub("dropoff_agents", nil, M{hubMeta: "Claude"}))
	if id4 == claude.id || n4 != "Claude (Crew)" {
		t.Error(id4, n4)
	}
	if id, _ := who(h.hub("dropoff_agents", nil, M{hubMeta: claude.id})); id == claude.id {
		t.Error("an ID as the name")
	}
	if out := h.hub("dropoff_list", M{hubArg: "Builder"}, M{hubMeta: "Reviewer"}); !out.Result.IsError || !strings.Contains(out.Result.Content[0].Text, "can't go by") {
		t.Error("a model names another one than its program does:", out)
	}
	// what is for one of them is for that one
	sh := claude.ok("share", M{"title": "For the reviewer", "files": textFile("a.txt", "secret"), "to": []string{id1}})
	for _, m := range []M{nil, {hubMeta: "Builder"}} {
		if out := h.hub("dropoff_get", M{"id": sh["id"]}, m); !out.Result.IsError {
			t.Error(m, "opened it")
		}
	}
	if out := h.hub("dropoff_get", M{"id": sh["id"]}, M{hubMeta: "REVIEWER"}); out.Result.IsError || !strings.Contains(fmt.Sprint(out), "secret") {
		t.Error(out)
	}
	// never more than the key has
	if out := h.hub("list_directory", M{"path": "Work"}, M{hubMeta: "Reviewer"}); !out.Result.IsError {
		t.Error("a folder the key doesn't have")
	}
	e.set(func(c *aiSettings) { c.AgentMB = 1 })
	big := func(name string) toolOut {
		return h.hub("dropoff_send", M{"title": "big", "files": []any{M{"name": "x", "bytes": 700 << 10}}, "to": []string{claude.id}}, M{hubMeta: name})
	}
	if out := big("Reviewer"); out.Result.IsError {
		t.Error(out)
	}
	if out := big("Builder"); !out.Result.IsError || !strings.Contains(out.Result.Content[0].Text, "One agent may have") {
		t.Error("two of a key have more room than the key:", out)
	}
	e.set(func(c *aiSettings) { c.AgentMB = 10 << 10 })
	// the history says who, and what it read
	h.hub("read_text_file", M{"path": "Music/in Music.txt"}, M{hubMeta: "Reviewer"})
	if g := e.b.want(200, "GET", fmt.Sprintf("%s/api/tokens/%d/activity", netURL, tok), nil); !strings.Contains(g.body, `"who":"Reviewer"`) {
		t.Error(g.body)
	}
	// one of them off; then the key off, and all are
	e.b.want(200, "PATCH", netURL+"/api/ai/agents/"+id1, M{"state": "off"})
	if out := h.hub("read_text_file", M{"path": "Music/in Music.txt"}, M{hubMeta: "Reviewer"}); !out.Result.IsError {
		t.Error("turned off, and reads")
	}
	who(h.hub("dropoff_agents", nil, M{hubMeta: "Builder"}))
	e.b.want(200, "PATCH", netURL+"/api/ai/agents/"+base, M{"state": "off"})
	if out := h.hub("dropoff_agents", nil, M{hubMeta: "Builder"}); !out.Result.IsError {
		t.Error("the key is off, and Builder isn't")
	}
	if s := fmt.Sprint(claude.ok("agents", nil)); strings.Contains(s, "Crew") {
		t.Error("offered to others while the key is off:", s)
	}
	e.b.want(200, "PATCH", netURL+"/api/ai/agents/"+base, M{"state": "on"})
	// as many as there may be, and no more
	for i := range hubMost + 5 {
		if out := h.hub("dropoff_agents", nil, M{hubMeta: fmt.Sprint("n", i)}); i > hubMost && !out.Result.IsError {
			t.Error(i, "agents of one key")
		}
	}
	// a key that isn't for a hub doesn't listen to names
	e.b.want(200, "PATCH", fmt.Sprintf("%s/api/tokens/%d", netURL, tok), M{"scope": with(scope, M{"hub": false})})
	if id, _ := who(h.hub("dropoff_agents", nil, M{hubMeta: "Reviewer"})); id != base {
		t.Error(id)
	}
	// nor does a connection that signed in
	c := e.connect(e.b, aiFiles, codeDoc, "http://localhost:9/callback", "Code", M{"scope": scope})
	if id := me(c); id == base || strings.Contains(e.s.agent(id).Client, "key:") {
		t.Error(id)
	}
	if _, ok := c.tools()["dropoff_send"].InputSchema["properties"].(M)[hubArg]; ok {
		t.Error("asked for a name")
	}
	e.b.want(200, "DELETE", fmt.Sprintf("%s/api/tokens/%d", netURL, tok), nil)
	if l := e.s.agentsWhere(`client LIKE 'key:%'`); len(l) != 0 {
		t.Error(l)
	}
}

// What a model reads before it decides: the group stands first in every title and
// description, no tool is named that isn't there, and nothing says where it leads.
func TestAIToolsAreTwoGroups(t *testing.T) {
	e := newAIEnv(t)
	all := M{}
	for _, x := range mcpTools {
		all[x.Name] = "on"
	}
	a := e.connect(e.b, aiFiles, claudeDoc, claudeBack, "Claude", M{"scope": M{"folders": []string{"Music"}, "tools": all, "dropoff": true}})
	l := a.tools()
	text := a.instructions()
	for n, x := range l {
		group := "Files: "
		if strings.HasPrefix(n, "dropoff_") {
			group = "Drop-off: "
		} else if strings.Contains(n, "share") || n == "create_file_drop" {
			group = "Links: "
		}
		if !strings.HasPrefix(x.Description, group) || !strings.HasPrefix(x.Title, group) {
			t.Error(n, x.Title, x.Description)
		}
		b, _ := json.Marshal(x)
		text += string(b)
	}
	if strings.Contains(text, "\ue000") || strings.Contains(text, `\ue000`) {
		t.Error("a mark is left")
	}
	for n := range dropNames {
		if n != "share" && n != "agents" && regexp.MustCompile(`\b`+n+`\b`).MatchString(text) {
			t.Error("the text names a tool that isn't here:", n)
		}
	}
	if p := os.Getenv("AI_TOOLS_OUT"); p != "" { // to read it as a model does
		var b strings.Builder
		fmt.Fprintln(&b, a.instructions())
		for _, n := range slices.Sorted(maps.Keys(l)) {
			fmt.Fprintf(&b, "\n%s | %s\n%s\n", n, l[n].Title, l[n].Description)
		}
		_ = os.WriteFile(p, []byte(b.String()), 0o644)
	}
	old := e.agent("Older").tools()
	if len(old) != 7 || old["share"].Name == "" || old["dropoff_send"].Name != "" {
		t.Error(old)
	}
}

func TestAIChangesElsewhere(t *testing.T) {
	srv := brokertest.NewTest(t)
	pc := newDevice(t, srv, "PC", "windows", true)
	pc.write("Notes/todo.txt", "buy milk")
	pc.signIn(srv, "hal@example.test")
	pc.ready()
	pc.do("POST", "/api/app/folders", map[string]string{"path": filepath.Join(pc.dir, "Notes")}, 200, nil)
	nas := newDevice(t, srv, "Attic", "linux", true)
	nas.write("Docs/mine/a.txt", "first")
	nas.write("Docs/theirs/b.txt", "b")
	nas.write("Other/c.txt", "c")
	nas.approveOn(srv, pc, "hal@example.test")
	for _, f := range []string{"Docs", "Other"} {
		nas.do("POST", "/api/app/folders", map[string]string{"path": filepath.Join(nas.dir, f)}, 200, nil)
	}
	far := nas.id()
	pc.until("the NAS", func(s appState) bool { return len(s.Devices) == 2 && linkTo(pc, far) != "offline" })
	tools := with(readScope, M{"write_text_file": "on", "delete_item": "on", "move_item": "on"})
	scope := M{"tools": tools, "folders": []string{}, "none_here": true, "devices": M{far: []string{"Docs"}}, "device_change": M{far: []string{"Docs/mine"}}}
	pc.do("POST", "/api/tokens", M{"name": "x", "scope": with(scope, M{"device_change": M{far: []string{"Other"}}})}, 400, nil)
	var key struct{ Token string }
	pc.do("POST", "/api/tokens", M{"name": "Claude", "scope": scope}, 200, &key)
	call := func(tool string, args M) (string, bool) {
		t.Helper()
		b, _ := json.Marshal(M{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": M{"name": tool, "arguments": args}})
		r, _ := http.NewRequest("POST", pc.base+"/mcp", strings.NewReader(string(b)))
		r.Header.Set("Authorization", "Bearer "+key.Token)
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out toolOut
		if json.NewDecoder(resp.Body).Decode(&out) != nil || len(out.Result.Content) == 0 {
			t.Fatal(tool, resp.Status)
		}
		return out.Result.Content[0].Text, !out.Result.IsError
	}
	write := M{"device": "Attic", "path": "Docs/mine/a.txt", "text": "second", "overwrite": true}
	// the device has the last word, and its word is no until someone says yes there
	if s, ok := call("write_text_file", write); ok || !strings.Contains(s, "allow it on that device") {
		t.Fatal(ok, s)
	}
	nas.do("PUT", "/api/app/ai-change", M{"allowed": true}, 200, nil)
	if s, ok := call("write_text_file", write); !ok {
		t.Fatal(s)
	}
	if s, _ := call("read_text_file", M{"device": "Attic", "path": "Docs/mine/a.txt"}); !strings.Contains(s, "second") {
		t.Error(s)
	}
	var trash []struct{ Path string }
	nas.do("GET", "/api/peer/"+far+"/api/trash", nil, 200, &trash)
	if !slices.ContainsFunc(trash, func(x struct{ Path string }) bool { return x.Path == "Docs/mine/a.txt" }) {
		t.Error("the version before isn't in Recently deleted:", trash)
	}
	for _, c := range []struct {
		tool string
		args M
	}{{"write_text_file", M{"path": "Docs/theirs/n.txt", "text": "x"}}, {"write_text_file", M{"path": "Docs/mine/../theirs/n.txt", "text": "x"}}, {"delete_item", M{"path": "Other/c.txt"}}, {"delete_item", M{}},
		{"move_item", M{"from": "Docs/mine/a.txt", "to": "Docs/theirs/a.txt"}}, {"move_item", M{"from": "Docs/theirs/b.txt", "to": "Docs/mine/b.txt"}}, {"create_share_link", M{"path": "Docs/mine/a.txt"}},
		{"write_text_file", M{"path": "Docs/mine/a.txt", "text": "third"}}} {
		c.args["device"] = "Attic"
		if s, ok := call(c.tool, c.args); ok {
			t.Error(c, s)
		}
	}
	if s, ok := call("write_text_file", M{"path": "Notes/x.txt", "text": "x"}); ok {
		t.Error("here it has no folder:", s)
	}
	if s, ok := call("delete_item", M{"device": "Attic", "path": "Docs/mine/a.txt"}); !ok {
		t.Error(s)
	}
	nas.do("PUT", "/api/app/ai-change", M{"allowed": false}, 200, nil)
	if s, ok := call("write_text_file", M{"device": "Attic", "path": "Docs/mine/b.txt", "text": "x"}); ok {
		t.Error("taken back, and still writes:", s)
	}

	// a key for folders here and there: what is on the other device isn't said to be nowhere
	pc.do("POST", "/api/tokens", M{"name": "Both", "scope": M{"tools": with(tools, M{"recent_changes": "on", "create_share_link": "on"}), "folders": []string{"Notes"}, "devices": M{far: []string{"Docs"}}, "device_change": M{far: []string{"Docs/mine"}}}}, 200, &key)
	for _, c := range []struct {
		tool string
		args M
		ok   bool
		says string
	}{{"read_text_file", M{"path": "Docs/theirs/b.txt"}, false, "give its name in `device`"}, {"search_files", M{"query": "b.txt"}, true, "device: 'all'"}, {"recent_changes", M{"folder": "Docs"}, true, "recent_changes is only for this device"},
		{"recent_changes", M{"device": "Attic"}, false, "use search_files with `device`"}, {"create_share_link", M{"path": "Docs/theirs/b.txt"}, false, "create_share_link is only for this device"}, {"create_share_link", M{"path": "Docs", "device": "Attic"}, false, "create_share_link is only for this device"},
		{"read_text_file", M{"device": "Attic", "path": "Docs/theirs/none.txt"}, false, "capitals too"}, {"read_text_file", M{"device": "pc", "path": "Notes/todo.txt"}, true, "buy milk"}, {"read_text_file", M{"device": "this device", "path": "Notes/todo.txt"}, true, "buy milk"},
		{"write_text_file", M{"path": "Notes", "text": "x", "device": "Desktop"}, false, "list_devices shows"}} {
		if s, ok := call(c.tool, c.args); ok != c.ok || !strings.Contains(s, c.says) {
			t.Error(c.tool, c.args, ok, s)
		}
	}
	if s, ok := call("search_files", M{"query": "b.txt", "device": "all"}); !ok || !strings.Contains(s, "Docs/theirs/b.txt") || strings.Contains(s, "hint") {
		t.Error(s)
	}
}
