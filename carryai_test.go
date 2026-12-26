package main

// Links to other devices and AIs with keys, together.

import (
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
