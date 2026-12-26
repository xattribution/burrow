package main

// API tokens and what each one may do. A token acts as the user who made it,
// narrowed by its scope: which MCP tools it offers (and whether the client must ask
// before each call), which folders it reaches, and whether scripts may use it on
// the REST API too. The narrowing is applied to the user itself (User.lim, and no
// admin powers without the admin tools), so every check that guards the web UI
// guards a token as well, on MCP and on the API.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
)

// How a scope offers a tool. A tool missing from a scope is off, so tools added in
// later versions stay off for existing tokens until someone turns them on.
const (
	toolOff = "off" // not offered
	toolAsk = "ask" // offered; MCP clients that support it ask the user before every call
	toolOn  = "on"  // offered; the client's own permission settings decide
)

// What a tool needs from the account.
const (
	groupRead  = "read"
	groupShare = "share"
	groupEdit  = "edit"
	groupAdmin = "admin" // admin accounts only
)

// askMeta marks a tool so Claude Code asks before every call, in every permission
// mode, with no "don't ask again".
var askMeta = map[string]any{"anthropic/requiresUserInteraction": true}

type TokenScope struct {
	Tools   map[string]string `json:"tools"`   // tool name: off, ask or on
	Folders []string          `json:"folders"` // empty: every folder the account can see
	// Change are the folders in which it may change files, when that isn't all of them:
	// null is every folder it has, an empty list is none.
	Change []string `json:"change"`
	API    bool     `json:"api"` // also accepted by the REST API
	// Access gives the REST API read, share or edit without offering any MCP tool:
	// for tokens one Burrow uses to reach another. Only Burrow itself sets it.
	Access []string `json:"access,omitempty"`
	// Devices are other devices of the account an AI may read through this one, with
	// the folders on each (aidevices.go).
	Devices map[string][]string `json:"devices,omitempty"`
	// DeviceChange are the folders on those in which it may change files. The device has
	// the last word (aichange.go).
	DeviceChange map[string][]string `json:"device_change,omitempty"`
	// NoneHere: no folder on this device (an empty Folders means all of them).
	NoneHere bool `json:"none_here,omitempty"`
	// DropOff: it may leave files for other AIs and fetch what they left (aidrop.go).
	DropOff bool `json:"dropoff,omitempty"`
	// Hub: several AIs share this key, and each call may say which one it comes from.
	Hub bool `json:"hub,omitempty"`
	// Held is only in the database: the tools that change files, of a key that may do so in
	// some folders. A version that doesn't know Change would allow them everywhere.
	Held map[string]string `json:"held,omitempty"`
}

// fullScope offers every tool, asking before each call, in every folder, on the API
// too: the default for a new token, and what tokens made before scopes existed get.
func fullScope() TokenScope {
	sc := TokenScope{Tools: map[string]string{}, Folders: []string{}, API: true}
	for _, t := range mcpTools {
		sc.Tools[t.Name] = toolAsk
	}
	return sc
}

func parseScope(s string) TokenScope {
	if s == "" {
		return fullScope()
	}
	var sc TokenScope
	if json.Unmarshal([]byte(s), &sc) != nil {
		sc = TokenScope{} // unreadable: the token can do nothing
	}
	if sc.Tools == nil {
		sc.Tools = map[string]string{}
	}
	if sc.Folders == nil || sc.NoneHere {
		sc.Folders = []string{}
	}
	for n, m := range sc.Held {
		sc.Tools[n] = m
	}
	sc.Held = nil
	return sc
}

// noFolder stands in the database for no folder at all. Versions that don't know NoneHere
// would read an empty list as every folder. Nothing can have this name (validName).
const noFolder = ".burrow-none"

// stored is the scope as it is kept in the database.
func (sc TokenScope) stored() string {
	if sc.NoneHere {
		sc.Folders = []string{noFolder}
	}
	if sc.Change != nil {
		tools := map[string]string{}
		sc.Held = map[string]string{}
		for n, m := range sc.Tools {
			if editTools[n] {
				sc.Held[n] = m
			} else {
				tools[n] = m
			}
		}
		sc.Tools = tools
	}
	b, _ := json.Marshal(sc)
	return string(b)
}

// mode is how the scope offers t to u, a user already narrowed by this scope.
func (sc TokenScope) mode(u *User, t mcpTool) string {
	if t.group == groupAdmin && !u.Admin {
		return toolOff
	}
	if sc.NoneHere && !deviceArgTools[t.Name] && !(editTools[t.Name] && len(sc.DeviceChange) > 0) {
		return toolOff // about this device alone, where it has nothing
	}
	if m := sc.Tools[t.Name]; m == toolAsk || m == toolOn {
		return m
	}
	return toolOff
}

// editTools are the ones that change files.
var editTools = func() map[string]bool {
	out := map[string]bool{}
	for _, t := range mcpTools {
		if t.group == groupEdit {
			out[t.Name] = true
		}
	}
	return out
}()

// groups reports which kinds of tool the scope turns on. Copying to the drop-off is no
// more than reading: it asks for itself whether the person may share the file.
func (sc TokenScope) groups() map[string]bool {
	on := map[string]bool{}
	for _, t := range mcpTools {
		if m := sc.Tools[t.Name]; m == toolAsk || m == toolOn {
			on[t.group] = true
		}
	}
	if m := sc.Tools[aiFilesTool.Name]; m == toolAsk || m == toolOn {
		on[groupRead] = true
	}
	if sc.API {
		for _, g := range sc.Access {
			if g == groupRead || g == groupShare || g == groupEdit {
				on[g] = true
			}
		}
	}
	return on
}

// tokenLimit narrows what a user can do through one token. A nil limit allows everything.
type tokenLimit struct {
	folders            []string // empty: everywhere the user can go
	change             []string // where it may change something; nil: everywhere in folders
	read, share, write bool
}

func (l *tokenLimit) allows(p perm) bool {
	if l == nil {
		return true
	}
	switch p {
	case permWrite:
		return l.write
	case permShare:
		return l.share
	}
	return l.read
}

// folderList are the folders in which p is allowed; none means everywhere.
func (l *tokenLimit) folderList(p perm) []string {
	if l == nil {
		return nil
	}
	if p == permWrite && l.change != nil {
		return l.change
	}
	return l.folders
}

// covers reports whether rel is inside one of the token's folders for p.
func (l *tokenLimit) covers(rel string, p perm) bool {
	fs := l.folderList(p)
	return len(fs) == 0 || inFolders(fs, rel)
}

// foldersCond is an SQL condition on col true inside the token's folders for p ("" if unlimited).
func (l *tokenLimit) foldersCond(col string, p perm) (string, []any) {
	fs := l.folderList(p)
	if len(fs) == 0 {
		return "", nil
	}
	var ors []string
	var args []any
	for _, f := range fs {
		c, a := insidePath(col, f)
		ors = append(ors, c)
		args = append(args, a...)
	}
	return "(" + strings.Join(ors, " OR ") + ")", args
}

// narrow returns u as a token with scope sc sees them.
func (a *App) narrow(u *User, sc TokenScope) *User {
	g := sc.groups()
	n := *u
	if sc.NoneHere { // it reaches only other devices: here it is nobody
		n.Admin, n.Grants, n.lim = false, nil, &tokenLimit{}
		return &n
	}
	if u.Admin && !g[groupAdmin] {
		// no admin powers: act as someone who may view, edit and share every library
		n.Admin = false
		n.Grants = nil
		for _, root := range append(a.idx.enabledRoots(), a.remoteNames()...) {
			n.Grants = append(n.Grants, Grant{Path: root, Read: true, Write: true, Share: true})
		}
	}
	n.lim = &tokenLimit{folders: sc.Folders, change: sc.Change, read: len(g) > 0, share: g[groupShare], write: g[groupEdit] && (sc.Change == nil || len(sc.Change) > 0)}
	return &n
}

// shareInScope: may a folder-limited token see and manage link s? Only when
// everything the link opens lies inside the token's folders.
func (a *App) shareInScope(u *User, s Share) bool {
	if u.lim == nil {
		return true
	}
	if s.Device != "" {
		return false // it opens what is on another device, and folders here say nothing about that
	}
	if len(u.lim.folders) == 0 {
		return u.lim.read // all folders, or with NoneHere none at all
	}
	switch s.Mode {
	case "link", "receive":
		return u.lim.covers(s.Path, permRead)
	case "collection":
		items, err := a.itemPaths(s.ID)
		if err != nil {
			return false
		}
		for _, p := range items {
			if !u.lim.covers(p, permRead) {
				return false
			}
		}
		return true
	}
	return false // a drop opens no library folder
}

// cleanScope checks a scope sent by u's browser and normalizes its folders.
func (a *App) cleanScope(u *User, in TokenScope) (TokenScope, error) {
	out := TokenScope{Tools: map[string]string{}, Folders: []string{}, API: in.API, DropOff: in.DropOff, Hub: in.Hub}
	if in.DropOff && a.ai == nil {
		return out, errors.New("this device has no drop-off")
	}
	known := map[string]bool{aiFilesTool.Name: a.ai != nil} // also while Share is off
	for _, t := range mcpTools {
		known[t.Name] = true
	}
	for name, m := range in.Tools {
		switch {
		case !known[name]:
			return out, fmt.Errorf("there is no tool called %q", name)
		case m == toolAsk || m == toolOn:
			out.Tools[name] = m
		case m != toolOff && m != "":
			return out, errors.New("each tool is off, ask or on")
		}
	}
	clean := func(in []string) ([]string, error) {
		fs := []string{}
		if len(in) > 100 {
			return nil, errors.New("100 folders at most")
		}
		for _, f := range in {
			if strings.TrimSpace(f) == "" {
				continue
			}
			_, rel, err := a.resolve(f)
			if err != nil || rel == "" || !u.canReach(rel, permRead) {
				return nil, fmt.Errorf("%q isn't a folder you can see", f)
			}
			if !slices.Contains(fs, rel) {
				fs = append(fs, rel)
			}
		}
		return fs, nil
	}
	fs, err := clean(in.Folders)
	if err != nil {
		return out, err
	}
	out.Folders = fs
	if in.Change != nil {
		if out.Change, err = clean(in.Change); err != nil {
			return out, err
		}
		for _, f := range out.Change {
			if in.NoneHere || len(out.Folders) > 0 && !inFolders(out.Folders, f) {
				return out, fmt.Errorf("it can't change %q without reading it", f)
			}
		}
	}
	if out.Devices, err = a.cleanDevices(u, in.Devices); err != nil {
		return out, err
	}
	for id, fs := range in.DeviceChange {
		for _, f := range fs {
			if f = cleanRel(f); f == "" || !inFolders(out.Devices[id], f) {
				return out, fmt.Errorf("it can't change %q without reading it", f)
			}
			if out.DeviceChange == nil {
				out.DeviceChange = map[string][]string{}
			}
			out.DeviceChange[id] = append(out.DeviceChange[id], f)
		}
	}
	if out.NoneHere = in.NoneHere; out.NoneHere && (len(out.Folders) > 0 || len(out.Devices) == 0 && !out.DropOff) {
		return out, errors.New("choose at least one folder")
	}
	if out.NoneHere && len(out.Devices) == 0 { // the drop-off alone
		out.Tools, out.API = map[string]string{}, false
	}
	// both together: a file it can read can be handed over without a detour
	if _, said := in.Tools[aiFilesTool.Name]; out.DropOff && !out.NoneHere && !said {
		out.Tools[aiFilesTool.Name] = toolOn
	}
	return out, nil
}

// leaves takes copies from the files along when the drop-off is turned off: they go there
// too. A key that has them as a tool by itself, from before the two were one, keeps them.
func (sc TokenScope) leaves(was string) {
	if was != "" && parseScope(was).DropOff && !sc.DropOff {
		delete(sc.Tools, aiFilesTool.Name)
	}
}

// ---- token API (browser sessions only: a token can't change tokens) ----

type tokenView struct {
	ID       int64      `json:"id"`
	Name     string     `json:"name"`
	Created  int64      `json:"created"`
	LastUsed int64      `json:"last_used"`
	LastIP   string     `json:"last_ip"`
	Scope    TokenScope `json:"scope"`
	Expires  int64      `json:"expires"`         // 0: never
	Agent    string     `json:"agent,omitempty"` // what it is in the drop-off
}

func (a *App) apiTokens(w http.ResponseWriter, r *http.Request) {
	rows, err := a.st.db.Query(`SELECT id,name,created,last_used,last_ip,scope,expires FROM tokens WHERE user_id=? AND hash NOT LIKE 'oauth:%' ORDER BY id DESC`, userOf(r).ID)
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	defer rows.Close()
	out := []tokenView{}
	for rows.Next() {
		var t tokenView
		var sc string
		_ = rows.Scan(&t.ID, &t.Name, &t.Created, &t.LastUsed, &t.LastIP, &sc, &t.Expires)
		t.Scope = parseScope(sc)
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	rows.Close()
	for i := range out {
		if out[i].Scope.DropOff && a.ai != nil {
			if g := a.ai.keyAgent(out[i].ID); g != nil {
				out[i].Agent = g.ID
			}
		}
	}
	writeJSON(w, out)
}

// apiTokenTools lists the MCP tools a token of this account can offer, for the settings page.
func (a *App) apiTokenTools(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	type tool struct {
		Name        string `json:"name"`
		Group       string `json:"group"`
		Description string `json:"description"`
	}
	out := []tool{}
	h := a.aiAll()
	for _, t := range a.tools() {
		if t.group != groupAdmin || u.Admin {
			out = append(out, tool{t.Name, t.group, h.words(t.Description)})
		}
	}
	writeJSON(w, out)
}

func (a *App) apiNewToken(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	var in struct {
		Name    string
		Scope   *TokenScope
		Expires float64 `json:"expires_hours"` // 0: never
	}
	if err := readJSON(r, &in); err != nil && !errors.Is(err, io.EOF) { // half read, it could be a wider one than was asked for
		httpErr(w, 400, "bad request")
		return
	}
	exp := int64(0)
	if in.Expires > 0 {
		exp = now() + int64(min(in.Expires, 24*366*10)*3600)
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = "token"
	}
	sc := fullScope()
	if in.Scope != nil {
		var err error
		if sc, err = a.cleanScope(u, *in.Scope); err != nil {
			httpErr(w, 400, err.Error())
			return
		}
	}
	if !a.okay(w, r, "Make this key?", "Whoever has it can do what you chose here, until it ends or you turn it off.") { // it works on after the session has ended
		return
	}
	tok := "brw_" + randToken(24)
	res, err := a.st.exec(`INSERT INTO tokens(name,hash,created,user_id,scope,expires) VALUES(?,?,?,?,?,?)`, trunc(name, 80), sha(tok), now(), u.ID, sc.stored(), exp)
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	if sc.DropOff {
		id, _ := res.LastInsertId()
		if err := a.ai.dropSwitch(u, id, name, true, a.clientIP(r)); err != nil {
			_, _ = a.st.exec(`DELETE FROM tokens WHERE id=?`, id)
			httpErr(w, 400, sentence(err)+".")
			return
		}
	}
	out := map[string]any{"token": tok, "name": name, "mcp_url": a.baseURL(r) + "/mcp", "scope": sc, "expires": exp}
	if (a.st.get("public_url") != "" || a.host.on()) && !a.publicMCP.Load() && !a.publicUI.Load() {
		out["closed"] = true // that address takes no keys until an admin lets them in from outside
	}
	writeJSON(w, out)
}

func (a *App) apiPatchToken(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	var in struct {
		Name  *string
		Scope *TokenScope
	}
	if err := readJSON(r, &in); err != nil {
		httpErr(w, 400, "bad request")
		return
	}
	var id int64
	var signedIn bool // an AI that connected itself (aioauth.go)
	var was string
	if err := a.st.db.QueryRow(`SELECT id,hash LIKE 'oauth:%',scope FROM tokens WHERE id=? AND user_id=?`, r.PathValue("id"), u.ID).Scan(&id, &signedIn, &was); err != nil {
		httpErr(w, 404, "no such token")
		return
	}
	var sc TokenScope
	if in.Scope != nil {
		var err error
		if sc, err = a.cleanScope(u, *in.Scope); err != nil {
			httpErr(w, 400, err.Error())
			return
		}
		sc.leaves(was)
		if signedIn {
			if sc.API, sc.Hub = false, false; len(sc.Folders) == 0 && !sc.NoneHere { // which would mean all of them
				httpErr(w, 400, sentence(errNoFolder)+".")
				return
			}
		}
		if !a.okay(w, r, "Change what this AI can do?", "It counts from its next request.") {
			return
		}
	}
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" {
			httpErr(w, 400, "give the token a name")
			return
		}
		_, _ = a.st.exec(`UPDATE tokens SET name=? WHERE id=?`, trunc(name, 80), id)
		if a.ai != nil {
			a.ai.rename(id, a.ai.agentOf(id), name)
		}
	}
	if in.Scope != nil {
		if a.ai != nil {
			var name string
			_ = a.st.db.QueryRow(`SELECT name FROM tokens WHERE id=?`, id).Scan(&name)
			if err := a.ai.dropSwitch(u, id, name, sc.DropOff, a.clientIP(r)); err != nil {
				httpErr(w, 400, sentence(err)+".")
				return
			}
		}
		_, _ = a.st.exec(`UPDATE tokens SET scope=? WHERE id=?`, sc.stored(), id)
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func (a *App) apiDelToken(w http.ResponseWriter, r *http.Request) {
	_, _ = a.st.exec(`DELETE FROM tokens WHERE id=? AND user_id=?`, r.PathValue("id"), userOf(r).ID)
	_, _ = a.st.exec(`DELETE FROM token_events WHERE token_id NOT IN (SELECT id FROM tokens)`)
	a.ai.tokenGone()
	writeJSON(w, map[string]bool{"ok": true})
}

// dropTokenFolder takes a folder that is no longer shared out of every key. A key left
// with nothing is deleted: an empty list would mean every folder.
func (a *App) dropTokenFolder(name string) {
	rows, err := a.st.db.Query(`SELECT id,scope FROM tokens`)
	if err != nil {
		return
	}
	scopes := map[int64]TokenScope{}
	for rows.Next() {
		var id int64
		var sc string
		if rows.Scan(&id, &sc) == nil && sc != "" {
			scopes[id] = parseScope(sc)
		}
	}
	rows.Close()
	for id, sc := range scopes {
		gone := func(f string) bool { return inFolders([]string{name}, f) }
		keep := slices.DeleteFunc(slices.Clone(sc.Folders), gone)
		changes := len(sc.Change)
		if sc.Change != nil {
			sc.Change = slices.DeleteFunc(append([]string{}, sc.Change...), gone)
		}
		if len(keep) == len(sc.Folders) && len(sc.Change) == changes {
			continue
		}
		had := len(sc.Folders)
		sc.Folders = keep
		if had > 0 && len(keep) == 0 {
			if len(sc.Devices) == 0 && !sc.DropOff {
				_, _ = a.st.exec(`DELETE FROM tokens WHERE id=?`, id)
				continue
			}
			sc.NoneHere = true
		}
		_, _ = a.st.exec(`UPDATE tokens SET scope=? WHERE id=?`, sc.stored(), id)
	}
}
