package main

// Links to other devices and AIs with keys, together.

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
)

// withKey gives ben an AI that may do everything there is, in every folder here, also on
// the REST API.
func (e *farEnv) withKey() (*ai, func(method, path string, body any) got) {
	e.t.Helper()
	x := &aiEnv{hostEnv: e.hostEnv, t: e.t, s: e.a.ai, b: e.b}
	x.set(func(c *aiSettings) { c.FilesOn, c.ShareOn, c.Links = true, true, true })
	all := M{}
	for _, t := range mcpTools {
		all[t.Name] = "on"
	}
	k, _ := x.key("Everything", M{"folders": []string{}, "tools": all, "api": true, "dropoff": true})
	home := e.browser("192.168.5.9") // keys count on the REST API only there
	return k, func(method, path string, body any) got {
		return home.send(method, homeURL+path, body, "Authorization", "Bearer "+k.access)
	}
}

// An AI learns nothing of a link to another device, by any tool or call: not its address,
// which opens it, nor what is in it or that there is one. And it can't change or end it.
func TestLinkToAnotherDeviceIsNoAIs(t *testing.T) {
	e := newFarEnv(t)
	k, rest := e.withKey()
	e.pc.write("Docs/Trip/zebra.txt", "striped")
	stats := func() (v struct {
		Active int `json:"active_shares"`
	}) {
		rest("GET", "/api/stats", nil).into(t, &v)
		return
	}
	near := e.b.link(200, map[string]any{"path": "Music/in Music.txt"})
	e.v.want(200, "GET", shareURL+"/s/"+near.ID, nil)
	before := stats()
	s := e.b.link(200, map[string]any{"device": e.id, "path": "Docs/Trip", "keep": true})
	was := e.b.link(200, map[string]any{"device": e.id, "path": "Docs/Trip"})
	e.whole(e.b, s.ID)
	for _, l := range []Share{s, was} {
		e.v.want(200, "GET", shareURL+"/s/"+l.ID, nil)
		e.v.want(200, "GET", shareURL+"/s/"+l.ID+"/dl?p=zebra.txt", nil)
	}
	e.b.want(200, "DELETE", netURL+"/api/shares/"+was.ID, nil) // what was opened stays in the log
	e.a.idx.fullScan()

	if n := stats(); n != before {
		t.Errorf("it can count them: %+v, then %+v", before, n)
	}
	says := map[string]string{}
	for tool, args := range map[string]M{"list_share_links": {}, "search_files": {"query": "zebra"}, "recent_changes": {"hours": 1000}, "index_status": {}, "list_directory": {"path": ""}, "dropoff_list": {}, "file_info": {"path": "Music/in Music.txt"}} {
		says[tool] = fmt.Sprint(k.call(tool, args))
	}
	for _, p := range []string{"/api/shares", "/api/shares?device=" + e.id + "&path=Docs/Trip", "/api/events", "/api/stats", "/api/status", "/api/settings", "/api/changes?since=0", "/api/search?q=zebra", "/api/ls?path=", "/api/favorites", "/api/jobs", "/api/trash", "/api/receives", "/api/shares/people", "/api/info?path=Music"} {
		says[p] = rest("GET", p, nil).body
	}
	for from, said := range says {
		for _, w := range []string{s.ID, was.ID, "zebra", e.id, "Docs/Trip"} {
			if strings.Contains(said, w) && !(from == "/api/search?q=zebra" && w == "zebra") {
				t.Errorf("%s says %q: %.600s", from, w, said)
			}
		}
	}
	if !strings.Contains(says["/api/events"], near.ID) {
		t.Error("it doesn't see who opened a link here:", says["/api/events"])
	}

	for _, p := range []string{farPath(e.id, "Docs/Trip/zebra.txt"), quickPrefix + s.ID + "/Trip/zebra.txt", e.a.keptRoot() + "/" + s.ID + "/Trip/zebra.txt", "../state/kept/" + s.ID + "/Trip/zebra.txt"} {
		for tool, arg := range map[string]string{"read_text_file": "path", "file_info": "path", "list_directory": "path", "delete_item": "path", "create_share_link": "path"} {
			k.no(tool, M{arg: p}, "")
		}
		k.no("write_text_file", M{"path": p, "text": "x", "overwrite": true}, "")
		k.no("dropoff_send_from_files", M{"title": "x", "paths": []string{p}, "link": true}, "")
		k.no("move_item", M{"from": "Music/in Music.txt", "to": p + "x"}, "")
		if g := rest("GET", "/api/raw?path="+url.QueryEscape(p), nil); g.code < 400 {
			t.Error(p, g.code, g.body)
		}
	}
	k.no("revoke_share_link", M{"id": s.ID}, "no share")
	k.no("add_to_shared_folder", M{"id": s.ID, "path": "Music/in Music.txt"}, "")
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"PATCH", "", M{"revoked": true}}, {"DELETE", "", nil}, {"GET", "/events", nil}, {"GET", "/qr.png", nil}, {"GET", "/items", nil}, {"GET", "/sends", nil},
	} {
		if g := rest(c.method, "/api/shares/"+s.ID+c.path, c.body); g.code != 404 {
			t.Error(c, g.code, g.body)
		}
	}
	if g := rest("POST", "/api/shares", M{"device": e.id, "path": "Docs"}); g.code < 400 {
		t.Error("it made one:", g.body)
	}
	if l := e.b.links()[s.ID]; l.State != "active" || !l.Keep {
		t.Errorf("%+v", l)
	}
}

// What a phone sends for its link comes from the phone, not from an AI with the same person.
func TestLinkToAPhoneTakesNothingFromAIs(t *testing.T) {
	e := newFarEnv(t)
	k, rest := e.withKey()
	var s Share
	e.pc.do("POST", "/api/peer/"+e.nas()+"/api/shares", map[string]any{"device": e.id, "path": "Pictures/Lake", "push": true, "dir": true}, 200, &s)
	dir := quickPrefix + s.ID + "/Lake"
	k.no("create_folder", M{"path": dir + "/day"}, "")
	if g := rest("POST", "/api/fs/mkdir", M{"path": dir + "/day"}); g.code < 400 {
		t.Error("a folder:", g.body)
	}
	var up struct{ ID string }
	if g := rest("POST", "/api/uploads", M{"dir": dir, "name": "x.txt", "size": 1}); g.code < 400 {
		t.Error("a file:", g.body)
		g.into(t, &up)
		rest("PUT", "/api/uploads/"+up.ID+"?offset=0", []byte("x"))
		rest("POST", "/api/uploads/"+up.ID+"/finish", M{})
	}
	if g := e.v.send("GET", shareURL+"/s/"+s.ID, nil); g.code == 200 {
		t.Error("the link shows it:", g.body)
	}
	e.pc.do("POST", "/api/peer/"+e.nas()+"/api/fs/mkdir", map[string]any{"path": dir + "/day"}, 200, nil)
}
