package main

// One AI key for folders on several devices. The device that made the key answers the
// AI and asks the others, so the limits are checked here, before anything is asked:
// each other device is listed in the key's scope with the folders it may read there.
// Changing files there is for the folders in DeviceChange, and only if that device allows it
// (aichange.go).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"
)

const tokenEventSchema = `
CREATE TABLE IF NOT EXISTS token_events (
  id INTEGER PRIMARY KEY,
  token_id INTEGER NOT NULL,
  ts INTEGER NOT NULL,
  tool TEXT NOT NULL,
  device TEXT NOT NULL DEFAULT '',
  path TEXT NOT NULL DEFAULT '',
  ok INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS token_events_token ON token_events(token_id, id);
`

const tokenEventsKeep = 2000 // per key

var devicesTool = mcpTool{Name: "list_devices", group: groupRead, Annotations: readOnly,
	Description: "The person's other devices you can read, with their folders and whether each is on right now. `you_may_change` are the ones in which you can change files too. Pass a device's name as `device` to the tools that take it.",
	InputSchema: obj(map[string]any{})}

var deviceArgTools = map[string]bool{"search_files": true, "list_directory": true, "file_info": true, "read_text_file": true}

// withDevice adds the device argument to a tool's description, for keys that reach
// other devices. The shared definition isn't touched.
func withDevice(t mcpTool) mcpTool {
	if editTools[t.Name] {
		return withArg(t, "device", str("Name of another device from list_devices, to do this there. Leave it out for this one."))
	}
	if !deviceArgTools[t.Name] {
		return t
	}
	if t.Name == "search_files" {
		return withArg(t, "device", str("Name of another device from list_devices, or 'all' for every device. Leave it out for this one."))
	}
	return withArg(t, "device", str("Name of another device from list_devices. Leave it out for this one."))
}

func withArg(t mcpTool, name string, arg map[string]any) mcpTool {
	props := map[string]any{name: arg}
	in := map[string]any{}
	for k, v := range t.InputSchema {
		in[k] = v
	}
	old, _ := t.InputSchema["properties"].(map[string]any)
	for k, v := range old {
		props[k] = v
	}
	in["properties"] = props
	t.InputSchema = in
	return t
}

// cleanDevices checks the other devices of a scope sent by u's app.
func (a *App) cleanDevices(u *User, in map[string][]string) (map[string][]string, error) {
	if len(in) == 0 {
		return nil, nil
	}
	roster, me, ok := a.acctOf(u.ID).ready()
	if !ok {
		return nil, errors.New("this device isn't on an account")
	}
	out := map[string][]string{}
	for id, folders := range in {
		if id == me.ID() || !roster.Has(id) || !hasFiles(roster.Devices[id].Kind) {
			return nil, errors.New("one of those devices isn't on the account any more")
		}
		for _, f := range folders {
			f = cleanRel(f)
			if f == "" || len(f) > 4096 { // "everything" isn't offered: folders shared later would be included unasked
				return nil, errors.New("choose the folders on each device")
			}
			out[id] = append(out[id], f)
		}
		if len(out[id]) == 0 || len(out[id]) > 100 {
			return nil, errors.New("choose the folders on each device, 100 at most")
		}
	}
	return out, nil
}

type aiDevice struct {
	id, name string
	folders  []string
	change   []string
	online   bool
}

// devicesOf are the other devices a scope of u's reaches that are still on the account.
func (a *App) devicesOf(u *User, sc *TokenScope) []aiDevice {
	if sc == nil || len(sc.Devices) == 0 {
		return nil
	}
	c := a.acctOf(u.ID)
	roster, _, ok := c.ready()
	if !ok {
		return nil
	}
	names := map[string]string{} // the same unique names the drive shows
	for n, id := range (driveFS{c}).deviceDirs() {
		names[id] = n
	}
	var out []aiDevice
	for id, folders := range sc.Devices {
		if !roster.Has(id) || names[id] == "" {
			continue
		}
		on, _ := (driveFS{c}).Online(names[id])
		out = append(out, aiDevice{id, names[id], folders, sc.DeviceChange[id], on})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out
}

func inFolders(folders []string, rel string) bool {
	for _, f := range folders {
		if rel == f || strings.HasPrefix(rel, f+"/") {
			return true
		}
	}
	return false
}

// callOnDevice runs a read tool on another device. handled is false when the call is
// for this one.
func (a *App) callOnDevice(r *http.Request, name string, args map[string]any) (out any, handled bool, err error) {
	sc := authOf(r).scope
	want := argS(args, "device")
	devs, c := a.devicesOf(userOf(r), sc), a.acctOf(userOf(r).ID)
	if name == devicesTool.Name {
		if len(sc.Devices) == 0 {
			return nil, true, fmt.Errorf("unknown tool %q", name)
		}
		list := []map[string]any{}
		for _, d := range devs {
			o := map[string]any{"device": d.name, "folders": d.folders, "on": d.online}
			if len(d.change) > 0 {
				o["you_may_change"] = d.change
			}
			list = append(list, o)
		}
		return map[string]any{"devices": list}, true, nil
	}
	here := strings.EqualFold(want, "this device") || strings.EqualFold(want, a.aiHere(userOf(r))) // as search_files calls it, and by its name
	if want == "" || here && !slices.ContainsFunc(devs, func(d aiDevice) bool { return strings.EqualFold(d.name, want) }) {
		return nil, false, nil
	}
	if len(sc.Devices) == 0 {
		if name == "search_files" && strings.EqualFold(want, "all") {
			return nil, false, nil
		}
		return nil, true, fmt.Errorf("you see only this device, not one called %q. Leave `device` out to use this one", want)
	}
	changes := editTools[name] && len(sc.DeviceChange) > 0
	if !deviceArgTools[name] && !changes {
		switch {
		case editTools[name]:
			return nil, true, errors.New("on other devices you can only read")
		case name == "recent_changes":
			return nil, true, errors.New("recent_changes is only for this device" + when("search_files", ". For another one use search_files with `device`, modified_after and sort: 'newest'"))
		}
		return nil, true, fmt.Errorf("%s is only for this device", name)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if name == "search_files" && strings.EqualFold(want, "all") {
		out, err := a.searchAll(ctx, r, c, devs, args)
		return out, true, err
	}
	for _, d := range devs {
		if strings.EqualFold(d.name, want) {
			if changes {
				out, err := changeOn(ctx, c, d, name, args)
				return out, true, err
			}
			out, err := readOn(ctx, c, d, name, args)
			return out, true, err
		}
	}
	return nil, true, fmt.Errorf("this key can't read a device called %q; list_devices shows the ones it can", want)
}

func (a *App) searchAll(ctx context.Context, r *http.Request, c *acct, devs []aiDevice, args map[string]any) (any, error) {
	here := map[string]any{}
	for k, v := range args {
		if k != "device" {
			here[k] = v
		}
	}
	res, err := a.mcpCall(r, "search_files", here)
	if err != nil {
		return nil, err
	}
	if m, ok := res.(map[string]any); ok { // the others are asked too
		delete(m, "hint")
	}
	type answer struct {
		name string
		out  any
		err  error
	}
	ch := make(chan answer, len(devs))
	for _, d := range devs {
		go func() {
			out, err := readOn(ctx, c, d, "search_files", args)
			ch <- answer{d.name, out, err}
		}()
	}
	all := map[string]any{"this device": res}
	for range devs {
		x := <-ch
		if x.err != nil {
			all[x.name] = map[string]any{"error": x.err.Error()}
		} else {
			all[x.name] = x.out
		}
	}
	return all, nil
}

func readOn(ctx context.Context, c *acct, d aiDevice, name string, args map[string]any) (any, error) {
	p, err := c.peer(d.id)
	if err != nil {
		return nil, err
	}
	say := func(err error) error {
		var es *errStatus
		if errors.As(err, &es) && es.Msg != "" {
			return errors.New(es.Msg)
		}
		return err
	}
	rel := cleanRel(argS(args, "path"))
	if name != "search_files" && !(name == "list_directory" && rel == "") && !inFolders(d.folders, rel) {
		return nil, errNotAllowed
	}
	q := url.QueryEscape
	switch name {
	case "list_directory":
		if rel == "" {
			es := []mcpEntry{}
			for _, f := range d.folders {
				es = append(es, mcpEntry{Path: f, Type: "folder"})
			}
			return map[string]any{"path": "", "entries": es}, nil
		}
		var ls struct{ Entries []Entry }
		if err := p.json(ctx, "GET", "/api/ls?path="+q(rel), nil, &ls); err != nil {
			return nil, say(err)
		}
		return map[string]any{"path": rel, "entries": toMCP(ls.Entries)}, nil

	case "file_info":
		var in struct{ Entry Entry }
		if err := p.json(ctx, "GET", "/api/info?path="+q(rel), nil, &in); err != nil {
			return nil, say(err)
		}
		return map[string]any{"entry": toMCP([]Entry{in.Entry})[0], "bytes": in.Entry.Size}, nil

	case "read_text_file":
		kb := argF(args, "max_kb")
		if kb <= 0 {
			kb = 64
		}
		most := int64(min(kb, 512) * 1024)
		resp, err := p.do(ctx, "GET", "/api/raw?path="+q(rel), map[string]string{"Range": fmt.Sprintf("bytes=0-%d", most-1)}, nil, 0)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		size := int64(0)
		switch resp.Status {
		case http.StatusPartialContent:
			_, t, _ := strings.Cut(resp.Header["Content-Range"], "/")
			_ = json.Unmarshal([]byte(t), &size)
		case http.StatusOK, http.StatusRequestedRangeNotSatisfiable: // an empty file has no ranges
		case http.StatusNotFound, http.StatusForbidden:
			return nil, errNotAllowed
		default:
			return nil, errors.New("that file can't be opened")
		}
		if resp.Status == http.StatusRequestedRangeNotSatisfiable {
			return map[string]any{"size": 0, "truncated": false, "text": ""}, nil
		}
		buf, err := io.ReadAll(io.LimitReader(resp.Body, most))
		if err != nil {
			return nil, errPeerOffline
		}
		size = max(size, int64(len(buf)))
		if strings.ContainsRune(string(buf[:min(len(buf), 8000)]), 0) {
			return nil, errAIBinary
		}
		got := int64(len(buf))
		text := asText(buf, got < size)
		return map[string]any{"size": size, "truncated": got < size, "text": text}, nil

	case "search_files":
		limit := int(argF(args, "limit"))
		if limit <= 0 {
			limit = 50
		}
		limit = min(limit, 500)
		vals := url.Values{"q": {argS(args, "query")}, "kind": {argS(args, "type")}, "sort": {argS(args, "sort")}, "limit": {fmt.Sprint(limit)}}
		if dt := argS(args, "modified_after"); dt != "" {
			t, err := time.ParseInLocation("2006-01-02", dt, time.Local)
			if err != nil {
				return nil, errors.New("modified_after must be YYYY-MM-DD")
			}
			vals.Set("after", fmt.Sprint(t.Unix()))
		}
		if mb := argF(args, "min_size_mb"); mb > 0 {
			vals.Set("min", fmt.Sprint(int64(mb*1024*1024)))
		}
		roots := d.folders
		if f := cleanRel(argS(args, "folder")); f != "" {
			if !inFolders(d.folders, f) {
				return nil, errNotAllowed
			}
			roots = []string{f}
		}
		found, total := []Entry{}, 0
		for _, root := range roots {
			vals.Set("root", root)
			var res SearchResult
			if err := p.json(ctx, "GET", "/api/search?"+vals.Encode(), nil, &res); err != nil {
				return nil, say(err)
			}
			for _, e := range res.Entries {
				if inFolders(roots, e.Path) && len(found) < limit { // the other device was asked nicely; this decides
					found = append(found, e)
				}
			}
			total += res.Total
		}
		return map[string]any{"total_matches": total, "returned": len(found), "results": toMCP(found)}, nil
	}
	return nil, fmt.Errorf("unknown tool %q", name)
}

// ---- what a key did ----

func (a *App) logTokenUse(id int64, who, tool string, args map[string]any, ok bool) {
	p := ""
	for _, k := range []string{"path", "from", "folder", "query", "label", "id"} {
		if p = argS(args, k); p != "" {
			break
		}
	}
	_, _ = a.st.exec(`INSERT INTO token_events(token_id,ts,who,tool,device,path,ok) VALUES(?,?,?,?,?,?,?)`, id, now(), who, trunc(tool, 60), trunc(argS(args, "device"), 80), trunc(p, 500), ok)
	_, _ = a.st.exec(`DELETE FROM token_events WHERE token_id=? AND id <= (SELECT id FROM token_events WHERE token_id=? ORDER BY id DESC LIMIT 1 OFFSET ?)`, id, id, tokenEventsKeep)
}

func (a *App) apiTokenActivity(w http.ResponseWriter, r *http.Request) {
	var id int64
	if a.st.db.QueryRow(`SELECT id FROM tokens WHERE id=? AND user_id=?`, r.PathValue("id"), userOf(r).ID).Scan(&id) != nil {
		httpErr(w, 404, "no such token")
		return
	}
	rows, err := a.st.db.Query(`SELECT ts,who,tool,device,path,ok FROM token_events WHERE token_id=? ORDER BY id DESC LIMIT ?`, id, max(1, min(atoiDef(r.URL.Query().Get("limit"), 100), 1000)))
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	defer rows.Close()
	type ev struct {
		TS     int64  `json:"ts"`
		Who    string `json:"who,omitempty"` // the AI a hub named
		Tool   string `json:"tool"`
		Device string `json:"device,omitempty"`
		Path   string `json:"path"`
		OK     bool   `json:"ok"`
	}
	out := []ev{}
	for rows.Next() {
		var e ev
		if rows.Scan(&e.TS, &e.Who, &e.Tool, &e.Device, &e.Path, &e.OK) == nil {
			out = append(out, e)
		}
	}
	writeJSON(w, out)
}
