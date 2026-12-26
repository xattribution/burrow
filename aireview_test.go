package main

// What an AI tries that has some of a person's folders, and wants more.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"burrow/internal/broker/brokertest"
)

// An AI that has folders on other devices only sees nothing here, the person's links included.
func TestAINoneHereSeesNoLinks(t *testing.T) {
	e := newAIEnv(t)
	var link struct{ ID string }
	e.b.want(200, "POST", netURL+"/api/shares", M{"path": "Work/in Work.txt", "mode": "link"}).into(t, &link)
	all := M{}
	for _, x := range mcpTools {
		all[x.Name] = "on"
	}
	k, id := e.key("Away", M{"folders": []string{"Music"}, "tools": all, "api": true})
	sc := TokenScope{Tools: map[string]string{}, NoneHere: true, API: true, Devices: map[string][]string{"far": {"Docs"}}}
	for n := range all {
		sc.Tools[n] = toolOn
	}
	_, _ = e.a.st.exec(`UPDATE tokens SET scope=? WHERE id=?`, sc.stored(), id)
	k.no("list_share_links", nil, "aren't allowed to use")
	k.no("create_shared_folder", M{"label": "x", "allow_uploads": true}, "aren't allowed to use")
	k.no("revoke_share_link", M{"id": link.ID}, "")
	k.no("add_to_shared_folder", M{"id": link.ID, "paths": []string{"Music"}}, "")
	k.no("list_directory", M{"path": "Work"}, "")
	if g := e.browser("192.168.5.9").send("GET", homeURL+"/api/shares", nil, "Authorization", "Bearer "+k.access); strings.Contains(g.body, link.ID) {
		t.Error("the API lists the person's links:", g.body)
	}
}

// Turning the drop-off off takes the copies from the files along: they go to the same place.
func TestAIDropOffIsOff(t *testing.T) {
	e := newAIEnv(t)
	desk := e.agent("Desk")
	scope := M{"folders": []string{"Music"}, "tools": readScope, "dropoff": true}
	a := e.connect(e.b, aiFiles, claudeDoc, claudeBack, "Claude", M{"scope": scope})
	send := M{"title": "Song", "paths": []string{"Music/in Music.txt"}, "to": []string{desk.id}}
	a.ok("dropoff_send_from_files", send)
	tok := e.a.ids(`SELECT token_id FROM ai_conns WHERE agent_id=?`, me(a))[0]
	var had struct{ Connections []struct{ Scope TokenScope } }
	e.b.want(200, "GET", netURL+"/api/ai", nil).into(t, &had)
	tools := M{} // what a page sends back: everything as it was, but for the switch
	for _, c := range had.Connections {
		for n, m := range c.Scope.Tools {
			tools[n] = m
		}
	}
	e.b.want(200, "PATCH", fmt.Sprintf("%s/api/tokens/%d", netURL, tok), M{"scope": M{"folders": []string{"Music"}, "tools": tools}})
	for n := range a.tools() {
		if n == "share_with_agents" || strings.HasPrefix(n, "dropoff_") {
			t.Error("still offered:", n)
		}
	}
	a.no("dropoff_send_from_files", send, "")
	a.no("share_with_agents", send, "")

	// one from before, which has the copies as a tool by itself, keeps them
	k, id := e.key("Older", M{"folders": []string{"Music"}, "tools": with(readScope, M{"share_with_agents": "on"})})
	k.ok("share_with_agents", send)
	if s := k.instructions(); strings.Contains(s, "You have no drop-off") || !strings.Contains(s, "share_with_agents") {
		t.Error("it reads that it can't do what it can:", s)
	}
	e.b.want(200, "PATCH", fmt.Sprintf("%s/api/tokens/%d", netURL, id), M{"scope": M{"folders": []string{"Music"}, "tools": with(readScope, M{"share_with_agents": "on"})}})
	k.ok("share_with_agents", send)
}

// Every way around the folders there is a name for.
func TestAIStaysInItsFolder(t *testing.T) {
	e := newAIEnv(t)
	e.write("Work/mine/deep/a.txt", "a")
	e.write("Work/mine-not/b.txt", "TOP")
	e.write("Work/theirs/b.txt", "TOP")
	if err := os.Symlink(filepath.Join(e.cfg.DataDir, "Work/theirs"), filepath.Join(e.cfg.DataDir, "Work/mine/link")); err != nil {
		t.Skip(err)
	}
	all := M{}
	for _, x := range mcpTools {
		all[x.Name] = "on"
	}
	k, _ := e.key("Claude", M{"folders": []string{"Work/mine"}, "tools": all, "api": true, "dropoff": true})
	k.ok("read_text_file", M{"path": "Work/mine/deep/a.txt"})
	for _, p := range []string{"Work/theirs/b.txt", "Work", "Work/mine-not/b.txt", "Work/mine/../theirs/b.txt", `Work\mine\..\theirs\b.txt`, `Work/mine/..\theirs/b.txt`, "/Work/theirs/b.txt", "Work/mine/link/b.txt", "Work/mine/%2e%2e/theirs/b.txt",
		"WORK/theirs/b.txt", "Work/Mine/../theirs/b.txt", "Work/mine/./.././theirs/b.txt", "Work//theirs//b.txt", "../" + filepath.Base(e.cfg.DataDir) + "/Work/theirs/b.txt", e.cfg.DataDir + "/Work/theirs/b.txt", "Work/mine\x00/../theirs/b.txt"} {
		for _, tool := range []string{"read_text_file", "file_info", "delete_item", "create_share_link"} {
			if out := k.call(tool, M{"path": p}); !out.Result.IsError && !(tool == "file_info" && p == "Work") {
				t.Error(tool, p, out.Result.Content)
			}
		}
		k.no("write_text_file", M{"path": p, "text": "x", "overwrite": true}, "")
		k.no("move_item", M{"from": "Work/mine/deep/a.txt", "to": p + "x"}, "")
		k.no("move_item", M{"from": p, "to": "Work/mine/got"}, "")
		k.no("dropoff_send_from_files", M{"title": "x", "paths": []string{p}, "link": true}, "")
	}
	for tool, args := range map[string]M{"search_files": {"query": "b.txt"}, "recent_changes": {"hours": 1000}, "list_directory": {"path": "Work"}} {
		if s := fmt.Sprint(k.call(tool, args)); strings.Contains(s, "theirs") || strings.Contains(s, "mine-not") {
			t.Error(tool, s)
		}
	}
	// the API with the same key, at home: from outside no key counts there
	home := e.browser("192.168.5.9")
	for _, p := range []string{"Work/theirs/b.txt", "Work/mine/../theirs/b.txt", `Work\theirs\b.txt`, "Work/mine/link/b.txt"} {
		if g := home.send("GET", homeURL+"/api/raw?path="+strings.ReplaceAll(p, " ", "%20"), nil, "Authorization", "Bearer "+k.access); g.code == 200 || strings.Contains(g.body, "TOP") {
			t.Error(p, g.code)
		}
	}
	// its own rights, and what only a person answers
	for _, c := range [][2]string{{"GET", "/api/tokens"}, {"POST", "/api/tokens"}, {"PATCH", "/api/tokens/1"}, {"PATCH", "/api/ai/settings"}, {"GET", "/api/ai"}, {"PUT", "/api/signin/asking"}, {"POST", "/api/app/confirm"}, {"PUT", "/api/app/ai-change"}, {"PUT", "/api/settings"}} {
		if g := home.send(c[0], homeURL+c[1], M{"name": "x"}, "Authorization", "Bearer "+k.access); g.code < 400 {
			t.Error(c, g.code, g.body)
		}
	}
}

// A folder that isn't shared any more is out of the list of those to change as well, also for
// a key that reads everything: another one with its name isn't the same.
func TestAIFolderGoneFromChange(t *testing.T) {
	e := newAIEnv(t)
	tools := with(readScope, M{"write_text_file": "on"})
	_, all := e.key("All", M{"folders": []string{}, "change": []string{"Work", "Music"}, "tools": tools})
	e.a.dropTokenFolder("Work")
	var raw string
	_ = e.a.st.db.QueryRow(`SELECT scope FROM tokens WHERE id=?`, all).Scan(&raw)
	if sc := parseScope(raw); len(sc.Change) != 1 || sc.Change[0] != "Music" {
		t.Error(raw)
	}
}

// Whoever has too many agents is told so on the page, and nothing is left behind.
func TestAITooManyAgents(t *testing.T) {
	e := newAIEnv(t)
	for i := range aiMaxAgents {
		_, _ = e.a.st.exec(`INSERT INTO ai_agents(id,user_id,name,state,client,created) VALUES(?,?,?,'on','name:x',1)`, fmt.Sprint("x-", i), e.ben.ID, "x")
	}
	scope := M{"folders": []string{"Music"}, "tools": readScope, "dropoff": true}
	id := e.asks(e.b, e.authorizeURL(aiFiles, claudeDoc, claudeBack))
	if g := e.b.want(400, "POST", netURL+"/api/ai/asks/"+id, M{"allow": true, "scope": scope}); !strings.Contains(g.body, "the limit") {
		t.Error(g.body)
	}
	delete(scope, "dropoff")
	e.b.want(200, "POST", netURL+"/api/ai/asks/"+id, M{"allow": true, "scope": scope})
}

// The address that comes with a key answers keys only once an admin lets them in from outside.
// Until then the page has to say so.
func TestAIKeyWhereItWorks(t *testing.T) {
	e := newAIEnv(t)
	made := func() (out struct {
		Token  string
		MCP    string `json:"mcp_url"`
		Closed bool
	}) {
		e.b.want(200, "POST", netURL+"/api/tokens", M{"name": "x", "scope": M{"folders": []string{"Music"}, "tools": readScope}}).into(t, &out)
		return
	}
	pings := func(key string) int {
		return e.browser("160.79.104.9").send("POST", netURL+"/mcp", M{"jsonrpc": "2.0", "id": 1, "method": "ping"}, "Authorization", "Bearer "+key).code
	}
	k := made()
	if works := pings(k.Token) == 200; works == k.Closed {
		t.Errorf("it works: %v, the page says that it is closed: %v", works, k.Closed)
	}
	e.b.want(200, "PUT", netURL+"/api/settings", M{"public_mcp": true})
	if again := made(); again.Closed || pings(again.Token) != 200 || pings(k.Token) != 200 {
		t.Error(again.Closed, pings(k.Token))
	}
}

// Another device is asked by its own ID, so a name that changes or is taken over by another
// one leads nowhere new; and nothing in a path does.
func TestAIOtherDevicePaths(t *testing.T) {
	srv := brokertest.NewTest(t)
	pc := newDevice(t, srv, "PC", "windows", true)
	pc.write("Notes/todo.txt", "buy milk")
	pc.signIn(srv, "hal@example.test")
	pc.ready()
	nas := newDevice(t, srv, "Attic", "linux", true)
	nas.write("Docs/mine/a.txt", "first")
	nas.write("Docs/theirs/b.txt", "TOP")
	nas.approveOn(srv, pc, "hal@example.test")
	nas.do("POST", "/api/app/folders", map[string]string{"path": filepath.Join(nas.dir, "Docs")}, 200, nil)
	if err := os.Symlink(filepath.Join(nas.dir, "Docs/theirs"), filepath.Join(nas.dir, "Docs/mine/link")); err != nil {
		t.Skip(err)
	}
	far := nas.id()
	pc.until("the NAS", func(s appState) bool { return len(s.Devices) == 2 && linkTo(pc, far) != "offline" })
	nas.do("PUT", "/api/app/ai-change", M{"allowed": true}, 200, nil)
	var key struct{ Token string }
	pc.do("POST", "/api/tokens", M{"name": "Claude", "scope": M{"tools": with(readScope, M{"write_text_file": "on", "file_info": "on", "delete_item": "on"}), "folders": []string{}, "none_here": true, "devices": M{far: []string{"Docs/mine"}}, "device_change": M{far: []string{"Docs/mine"}}}}, 200, &key)
	call := func(tool string, args M) toolOut {
		t.Helper()
		return mcpAt(t, pc.base, key.Token, tool, args)
	}
	if out := call("read_text_file", M{"device": "Attic", "path": "Docs/mine/a.txt"}); out.Result.IsError {
		t.Fatal(out)
	}
	for _, p := range []string{"Docs/theirs/b.txt", `Docs\mine\..\theirs\b.txt`, "Docs/mine/../theirs/b.txt", "Docs/mine/link/b.txt", "Docs/mine/%2e%2e/theirs/b.txt", "Docs/mine/a.txt?path=Docs/theirs/b.txt", "Docs/mine/a.txt&path=Docs/theirs/b.txt", "docs/mine/a.txt", "Docs/Mine/a.txt"} {
		for _, tool := range []string{"read_text_file", "file_info", "write_text_file", "delete_item", "list_directory"} {
			if out := call(tool, M{"device": "Attic", "path": p, "text": "x", "overwrite": true}); !out.Result.IsError || strings.Contains(fmt.Sprint(out), "TOP") {
				t.Error(tool, p, out.Result.Content)
			}
		}
	}
	if out := call("search_files", M{"device": "Attic", "query": "b.txt", "folder": "Docs/mine/../theirs"}); !out.Result.IsError {
		t.Error(out)
	}
	// two of the same name have two names here, and the key goes by neither
	nas.do("PATCH", "/api/app/device", M{"name": "PC"}, 200, nil)
	pc.until("its new name", func(s appState) bool { return strings.Contains(fmt.Sprint(call("list_devices", nil)), "PC") })
	if out := call("read_text_file", M{"device": "Attic", "path": "Docs/mine/a.txt"}); !out.Result.IsError {
		t.Error("by a name nobody has:", out)
	}
	if out := call("read_text_file", M{"device": "PC", "path": "Docs/mine/a.txt"}); out.Result.IsError {
		t.Error(out)
	}
}

func mcpAt(t *testing.T, base, key, tool string, args M) (out toolOut) {
	t.Helper()
	b, _ := json.Marshal(M{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": M{"name": tool, "arguments": args}})
	r, _ := http.NewRequest("POST", base+"/mcp", strings.NewReader(string(b)))
	r.Header.Set("Authorization", "Bearer "+key)
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if json.NewDecoder(resp.Body).Decode(&out) != nil || len(out.Result.Content) == 0 {
		t.Fatal(tool, resp.Status)
	}
	return out
}
