package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"burrow/internal/product"
)

// A small Model Context Protocol server over Streamable HTTP (JSON responses only).
// Clients authenticate with an API token: Authorization: Bearer <token>. Every tool
// acts as the user who made the token, narrowed by the token's scope (tokens.go):
// tools/list offers only the tools the scope turns on, and marks the "ask" ones so
// Claude Code asks the user before every call.

type rpcReq struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResp struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcErr         `json:"error,omitempty"`
}

type rpcErr struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type mcpTool struct {
	Name        string         `json:"name"`
	Title       string         `json:"title,omitempty"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Annotations map[string]any `json:"annotations,omitempty"`
	Meta        map[string]any `json:"_meta,omitempty"`
	group       string         // what the tool needs from the account: groupRead, groupShare, ...
}

func obj(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
func num(desc string) map[string]any { return map[string]any{"type": "number", "description": desc} }

var (
	readOnly    = map[string]any{"readOnlyHint": true}
	destructive = map[string]any{"destructiveHint": true}
)

var aiExpiresIn = num("Hours until the link stops working, e.g. 720 for 30 days. Left out or 0: " + slot("life") + ". -1: never, only if the person asked for that.")

var mcpTools = []mcpTool{
	{Name: "search_files", group: groupRead, Annotations: readOnly,
		Description: "Search the person's files by file or folder name. Every word must appear somewhere in the path (substring match, case-insensitive). Prefix a word with - to exclude it. Supports ext:pdf and type:video inside the query.",
		InputSchema: obj(map[string]any{
			"query":          str("Words to match in the path, e.g. 'taxes 2024 -draft' or 'ext:stl bracket'"),
			"type":           map[string]any{"type": "string", "enum": []string{"image", "video", "audio", "doc", "archive", "code", "3d", "folder", "other"}},
			"folder":         str("Only search inside this library path, e.g. 'Documents/Taxes'"),
			"modified_after": str("ISO date (YYYY-MM-DD); only items modified on or after it"),
			"min_size_mb":    num("Minimum size in MB"),
			"sort":           map[string]any{"type": "string", "enum": []string{"relevance", "newest", "oldest", "largest", "name"}},
			"limit":          num("Max results (default 50, max 500)"),
		})},
	{Name: "list_directory", group: groupRead, Annotations: readOnly,
		Description: "List a folder. An empty path shows the top folders.",
		InputSchema: obj(map[string]any{"path": str("Library path, e.g. 'Projects/website'")})},
	{Name: "file_info", group: groupRead, Annotations: readOnly,
		Description: "Details for one file or folder, including any share links that point at it.",
		InputSchema: obj(map[string]any{"path": str("Library path")}, "path")},
	{Name: "read_text_file", group: groupRead, Annotations: readOnly,
		Description: "Read the start of a text file (code, notes, csv, logs). Pictures, PDFs and other binary files are refused.",
		InputSchema: obj(map[string]any{"path": str("Library path"), "max_kb": num("How much to read in KB (default 64, max 512)")}, "path")},
	{Name: "recent_changes", group: groupRead, Annotations: readOnly,
		Description: "Files added, modified or deleted in the folders you can read, newest first." + when("list_devices", " Only for this device."),
		InputSchema: obj(map[string]any{
			"hours":  num("Look back this many hours (default 24)"),
			"folder": str("Only changes inside this library path"),
			"kind":   map[string]any{"type": "string", "enum": []string{"added", "modified", "deleted"}},
			"limit":  num("Max results (default 100)"),
		})},
	{Name: "create_share_link", group: groupShare,
		Description: "Create a public share link for one file or folder, for a person who is to get it. It opens the original." + when("list_devices", " Only for what is on this device.") + " Returns the URL, a QR code URL and `expires`: tell the person when it ends. How long an existing link lasts can't be changed here. The person can do that in " + slot("app") + when("revoke_share_link", ", or you make a new link and turn off the old one with revoke_share_link") + ". Ask the user before sharing anything sensitive.",
		InputSchema: obj(map[string]any{
			"path":          str("Library path to share"),
			"expires_hours": aiExpiresIn,
			"password":      str("Optional password the recipient must enter"),
			"max_downloads": num("Optional download limit"),
			"note":          str("Optional note shown to the recipient"),
			"label":         str("Optional label for your own list of links"),
		}, "path")},
	{Name: "create_file_drop", group: groupAdmin, Title: "let a person upload files",
		Description: "Create an upload-only link so a person can send files to the owner without seeing anything here." + when("dropoff", " It has nothing to do with the drop-off between AIs."),
		InputSchema: obj(map[string]any{
			"label":         str("Name for the drop; also the folder name uploads land in"),
			"expires_hours": aiExpiresIn,
			"password":      str("Optional password"),
			"note":          str("Optional note shown on the upload page"),
		}, "label")},
	{Name: "create_shared_folder", group: groupShare,
		Description: "Make one web link to several files or folders from different places" + when("add_to_shared_folder", ". You can add to it later with add_to_shared_folder; the link and password stay the same") + ". It makes no folder on the disk." + when("list_devices", " Only for what is on this device.") + when("create_share_link", " For a single file or folder use create_share_link."),
		InputSchema: obj(map[string]any{
			"label":         str("Name shown to the recipient"),
			"paths":         map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Library paths to include"},
			"expires_hours": aiExpiresIn,
			"password":      str("Optional password"),
			"note":          str("Optional note shown to the recipient"),
			"allow_uploads": map[string]any{"type": "boolean", "description": "Let recipients add files too"},
		}, "label")},
	{Name: "add_to_shared_folder", group: groupShare,
		Description: "Add library files or folders to an existing shared folder. Recipients see them immediately on the same link.",
		InputSchema: obj(map[string]any{"id": str("Shared folder id (the part after /s/)"), "paths": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}}, "id", "paths")},
	{Name: "remove_from_shared_folder", group: groupShare,
		Description: "Remove a library path from a shared folder. Nothing on disk is deleted.",
		InputSchema: obj(map[string]any{"id": str("Shared folder id"), "path": str("Library path to remove")}, "id", "path")},
	{Name: "list_share_links", group: groupRead, Annotations: readOnly,
		Description: "List web links to the person's files with their state (active, expired, revoked, used-up, missing), when they end and download counts. Only the people in `only_for` can open a link; without it, anyone who has the link can." + when("!create_share_link", " You can't change how long a link lasts. The person can, in "+slot("app")+".") + when("admin", " Links of other users are listed too: see `owner`.") + when("dropoff", " What is in the drop-off isn't here."),
		InputSchema: obj(map[string]any{"active_only": map[string]any{"type": "boolean"}, "path": str("Only links for this library path")})},
	{Name: "revoke_share_link", group: groupShare,
		Description: "Turn off a web link to the person's files immediately." + when("end_share", " For something in the drop-off, whose ID begins with sh-, use "+callName("end_share")+"."),
		InputSchema: obj(map[string]any{"id": str("Share id (the part after /s/)")}, "id")},
	{Name: "create_folder", group: groupEdit,
		Description: "Create a folder, where you may change files.",
		InputSchema: obj(map[string]any{
			"path":    str("Library path of the new folder, e.g. 'Projects/website/assets'"),
			"parents": map[string]any{"type": "boolean", "description": "Also create missing folders on the way"},
		}, "path")},
	{Name: "write_text_file", group: groupEdit,
		Description: "Create a text file (notes, code, csv). Text only: pictures, PDFs and other binary files can't be saved with it. Replacing an existing file needs overwrite: true; the old version then goes to Recently deleted for 30 days.",
		InputSchema: obj(map[string]any{
			"path":      str("Library path of the file, e.g. 'Documents/notes/todo.md'"),
			"text":      str("The whole content of the file"),
			"overwrite": map[string]any{"type": "boolean", "description": "Replace the file if it exists"},
		}, "path", "text")},
	{Name: "move_item", group: groupEdit,
		Description: "Move or rename a file or folder. Never replaces anything at the destination." + when("list_devices", " Both paths are on the same device.") + " Links, favorites and folder access follow it.",
		InputSchema: obj(map[string]any{"from": str("Library path to move"), "to": str("New library path, including the name")}, "from", "to")},
	{Name: "delete_item", group: groupEdit, Annotations: destructive,
		Description: "Move one file, or a folder with everything in it, to Recently deleted, where the person can restore it for 30 days, in " + slot("app") + ". If you chose yourself what to delete, such as 'the old ones', show the person the list first.",
		InputSchema: obj(map[string]any{"path": str("Library path to delete")}, "path")},
	{Name: "index_status", group: groupRead, Annotations: readOnly,
		Description: "How many files and folders are indexed, total size, and whether a scan is running (totals for admins only).",
		InputSchema: obj(map[string]any{})},
}

func (a *App) handleMCP(w http.ResponseWriter, r *http.Request) {
	u, ta := a.tokenUser(r)
	if u == nil {
		w.Header().Set("WWW-Authenticate", `Bearer realm="burrow"`)
		httpErr(w, http.StatusUnauthorized, "API token required (create one in Settings)")
		return
	}
	r = withAuth(r, authInfo{user: u, viaAPI: true, tokenID: ta.id, scope: &ta.scope, drop: a.ai.keyConn(u, ta.id, &ta.scope, a.clientIP(r))})
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		httpErr(w, http.StatusMethodNotAllowed, "POST JSON-RPC messages to this endpoint")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if tooBig := (*http.MaxBytesError)(nil); errors.As(err, &tooBig) {
		httpErr(w, http.StatusRequestEntityTooLarge, "too much for one request: 1 MB at most")
		return
	}
	if err != nil {
		httpErr(w, 400, "bad body")
		return
	}
	body = []byte(strings.TrimSpace(string(body)))
	if len(body) > 0 && body[0] == '[' {
		var reqs []rpcReq
		if err := json.Unmarshal(body, &reqs); err != nil {
			writeRPC(w, rpcResp{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcErr{-32700, "parse error"}})
			return
		}
		if len(reqs) > 10 {
			writeRPC(w, rpcResp{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcErr{-32600, "batches are limited to 10 messages"}})
			return
		}
		var out []rpcResp
		for _, q := range reqs {
			if resp, ok := a.mcpDispatch(r, q); ok {
				out = append(out, resp)
			}
		}
		if len(out) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
		return
	}
	var q rpcReq
	if err := json.Unmarshal(body, &q); err != nil {
		writeRPC(w, rpcResp{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcErr{-32700, "parse error"}})
		return
	}
	resp, ok := a.mcpDispatch(r, q)
	if !ok {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	writeRPC(w, resp)
}

var errKeyRate = errors.New("600 calls a minute at most with this key; wait a minute")

func (a *App) keyRate(token int64) bool {
	return a.limiter.take(fmt.Sprintf("ai-key:%d", token), 600, time.Minute)
}

func writeRPC(w http.ResponseWriter, resp rpcResp) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

// mcpDispatch handles one message; ok=false for notifications (no response).
func (a *App) mcpDispatch(r *http.Request, q rpcReq) (rpcResp, bool) {
	if len(q.ID) == 0 {
		return rpcResp{}, false
	}
	resp := rpcResp{JSONRPC: "2.0", ID: q.ID}
	switch q.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(q.Params, &p)
		pv := p.ProtocolVersion
		if pv == "" {
			pv = "2025-06-18"
		}
		name := "burrow"
		if a.cfg.App || a.ai != nil {
			name = product.ID
		}
		can := map[string]any{"tools": map[string]any{"listChanged": false}}
		if authOf(r).scope.Hub {
			can["experimental"] = map[string]any{"agents": map[string]any{"version": 1}} // aihub.go
		}
		resp.Result = map[string]any{
			"protocolVersion": pv,
			"capabilities":    can,
			"serverInfo":      map[string]any{"name": name, "version": version},
			"instructions":    a.about(r),
		}
	case "ping":
		resp.Result = map[string]any{}
	case "tools/list":
		var p struct {
			Meta map[string]json.RawMessage `json:"_meta"`
		}
		_ = json.Unmarshal(q.Params, &p)
		by, err := hubAgent(p.Meta)
		resp.Result = map[string]any{"tools": a.offered(r, err == nil && by.id != "")}
	case "agents/sync":
		if !authOf(r).scope.Hub {
			resp.Error = &rpcErr{-32601, "method not found: " + q.Method}
			break
		}
		resp.Result, resp.Error = a.hubSync(r, q.Params)
	case "tools/call":
		var p struct {
			Name      string                     `json:"name"`
			Arguments map[string]any             `json:"arguments"`
			Meta      map[string]json.RawMessage `json:"_meta"`
		}
		if err := json.Unmarshal(q.Params, &p); err != nil {
			resp.Error = &rpcErr{-32602, "invalid params"}
			break
		}
		no := func(err error) {
			resp.Result = map[string]any{"content": []any{map[string]any{"type": "text", "text": "Error: " + a.aiError(r, p.Name, p.Arguments, err)}}, "isError": true}
		}
		who, drop := "", authOf(r).drop
		if authOf(r).scope.Hub {
			by, err := hubCaller(r, p.Meta, p.Arguments)
			if who = by.name; err == nil && who != "" && drop != nil {
				if drop, err = a.ai.named(drop, by); err == nil {
					in := authOf(r)
					in.drop = drop
					r = withAuth(r, in)
				}
			}
			if err != nil {
				no(err)
				break
			}
			if who != "" && drop != nil && drop.agent.State != "on" {
				no(errors.New("this agent is turned off, or waits until it is allowed in " + a.aiPlace() + ". Tell the person"))
				break
			}
		}
		if first, ok := dropFirst[p.Name]; ok && first != aiFilesTool.Name {
			switch {
			case drop == nil && a.ai == nil:
				resp.Error = &rpcErr{-32602, "unknown tool: " + aiText(p.Name, 60, false)}
			case drop == nil:
				no(errors.New("you have no drop-off here. The person can allow it in " + a.aiPlace() + ". Tell them, and don't look for another way"))
			case drop.token != 0 && drop.id < 0 && !a.keyRate(drop.token):
				no(errKeyRate)
			default:
				resp.Result = a.ai.call(r.Context(), drop, a.aiHas(r), p.Name, p.Arguments)
			}
			break
		} else if ok {
			p.Name = first
		}
		out, err := a.mcpCall(r, p.Name, p.Arguments)
		a.logTokenUse(authOf(r).tokenID, who, p.Name, p.Arguments, err == nil)
		if err != nil {
			no(err)
			break
		}
		var meta map[string]any
		if p.Name == aiFilesTool.Name { // its answer names tools
			if m, ok := out.(map[string]any); ok && drop != nil {
				meta = a.ai.hubLeft(drop, m)
			}
			var said any
			if json.Unmarshal([]byte(spell(jsonString(out), drop != nil)), &said) == nil {
				out = said
			}
		}
		b, _ := json.MarshalIndent(out, "", " ")
		res := map[string]any{"content": []any{map[string]any{"type": "text", "text": string(b)}}, "structuredContent": wrapStructured(out)}
		if meta != nil {
			res["_meta"] = meta
		}
		resp.Result = res
	default:
		resp.Error = &rpcErr{-32601, "method not found: " + q.Method}
	}
	return resp, true
}

// structuredContent must be a JSON object.
func wrapStructured(v any) any {
	b, _ := json.Marshal(v)
	if len(b) > 0 && b[0] == '{' {
		return v
	}
	return map[string]any{"result": v}
}

func argS(m map[string]any, k string) string {
	if v, ok := m[k].(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

// argF reads a number argument; anything that isn't a finite number counts as 0.
func argF(m map[string]any, k string) float64 {
	var f float64
	switch v := m[k].(type) {
	case float64:
		f = v
	case string:
		_, _ = fmt.Sscanf(v, "%g", &f)
	}
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	return f
}

type mcpEntry struct {
	Path     string `json:"path"`
	Type     string `json:"type"`
	Size     string `json:"size,omitempty"`
	Modified string `json:"modified"`
	Shared   int    `json:"active_links,omitempty"`
}

func toMCP(es []Entry) []mcpEntry {
	out := make([]mcpEntry, 0, len(es))
	for _, e := range es {
		t := e.Kind
		if t == "" {
			t = "file"
		}
		m := mcpEntry{Path: e.Path, Type: t, Modified: time.Unix(e.Mtime, 0).Format("2006-01-02 15:04"), Shared: e.Shared}
		if !e.IsDir {
			m.Size = humanSize(e.Size)
		}
		out = append(out, m)
	}
	return out
}

func (a *App) mcpCall(r *http.Request, name string, args map[string]any) (any, error) {
	if args == nil {
		args = map[string]any{}
	}
	u := userOf(r)
	if name == devicesTool.Name {
		out, _, err := a.callOnDevice(r, name, args)
		return out, err
	}
	var tool *mcpTool
	tools := a.tools()
	for i := range tools {
		if tools[i].Name == name {
			tool = &tools[i]
		}
	}
	switch {
	case tool == nil:
		return nil, fmt.Errorf("unknown tool %q", name)
	case tool.group == groupAdmin && !u.Admin:
		return nil, errAdminsOnly
	case authOf(r).scope.mode(u, *tool) == toolOff:
		return nil, fmt.Errorf("you aren't allowed to use %s. The person can allow it in %s. Tell them, and don't look for another way", callName(name), a.aiPlace())
	}
	if name == aiFilesTool.Name {
		return a.shareFromLibrary(r, u, args)
	}
	if out, handled, err := a.callOnDevice(r, name, args); handled {
		return out, err
	}
	switch name {
	case "search_files":
		sq := SearchQuery{Q: argS(args, "query"), Kind: argS(args, "type"), Root: argS(args, "folder"), Sort: argS(args, "sort"), Limit: int(argF(args, "limit"))}
		if sq.Limit <= 0 {
			sq.Limit = 50
		}
		if sq.Limit > 500 {
			sq.Limit = 500
		}
		if d := argS(args, "modified_after"); d != "" {
			t, err := time.ParseInLocation("2006-01-02", d, time.Local)
			if err != nil {
				return nil, fmt.Errorf("modified_after must be YYYY-MM-DD")
			}
			sq.After = t.Unix()
		}
		if mb := argF(args, "min_size_mb"); mb > 0 {
			sq.MinSize = int64(mb * 1024 * 1024)
		}
		res, err := a.search(u, sq)
		if err != nil {
			return nil, err
		}
		return a.hintEmpty(r, name, sq.Root, len(res.Entries), map[string]any{"total_matches": res.Total, "returned": len(res.Entries), "results": toMCP(res.Entries)}), nil

	case "list_directory":
		es, err := a.listDir(u, argS(args, "path"))
		if err != nil {
			return nil, err
		}
		return map[string]any{"path": cleanRel(argS(args, "path")), "entries": toMCP(es)}, nil

	case "file_info":
		abs, rel, err := a.resolve(argS(args, "path"))
		if err == nil && !u.canReach(rel, permRead) {
			err = errNotAllowed
		}
		if err != nil {
			return nil, err
		}
		info, err := os.Stat(abs)
		if err != nil {
			return nil, err
		}
		e := entryFromInfo(rel, info)
		shares, _ := a.listShares(r, u, rel, false)
		out := map[string]any{"entry": toMCP([]Entry{e})[0], "bytes": e.Size, "share_links": shares, "you_can_share": u.can(rel, permShare)}
		if e.IsDir {
			var n, sz int64
			cond, cargs := u.scope("path", permRead)
			_ = a.st.db.QueryRow(`SELECT count(*), coalesce(sum(size),0) FROM files WHERE path >= ? AND path < ? AND `+cond, append([]any{rel + "/", rel + "0"}, cargs...)...).Scan(&n, &sz)
			out["indexed_items_inside"] = n
			out["total_size"] = humanSize(sz)
		}
		return out, nil

	case "read_text_file":
		abs, _, err := a.resolveFor(u, argS(args, "path"), permRead)
		if err != nil {
			return nil, err
		}
		kb := argF(args, "max_kb")
		if kb <= 0 {
			kb = 64
		}
		if kb > 512 {
			kb = 512
		}
		if st, err := os.Stat(abs); err == nil && st.IsDir() {
			return nil, fmt.Errorf("that is a folder")
		}
		f, err := a.openNoFollow(abs)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil {
			return nil, err
		}
		buf := make([]byte, int(kb*1024))
		n, _ := io.ReadFull(f, buf)
		buf = buf[:n]
		if strings.ContainsRune(string(buf[:min(n, 8000)]), 0) {
			return nil, errAIBinary
		}
		return map[string]any{"size": st.Size(), "truncated": int64(n) < st.Size(), "text": asText(buf, int64(n) < st.Size())}, nil

	case "recent_changes":
		h := argF(args, "hours")
		if h <= 0 {
			h = 24
		}
		lim := int(argF(args, "limit"))
		if lim <= 0 {
			lim = 100
		}
		cs, err := a.changes(u, now()-int64(h*3600), argS(args, "folder"), argS(args, "kind"), lim)
		if err != nil {
			return nil, err
		}
		type c struct {
			When, Kind, Path, Size string
		}
		out := []c{}
		for _, x := range cs {
			s := ""
			if !x.IsDir && x.Kind != "deleted" {
				s = humanSize(x.Size)
			}
			out = append(out, c{time.Unix(x.TS, 0).Format("2006-01-02 15:04"), x.Kind, x.Path, s})
		}
		return a.hintEmpty(r, name, argS(args, "folder"), len(out), map[string]any{"changes": out}), nil

	case "create_share_link":
		in := ShareInput{Path: argS(args, "path"), Mode: "link", Password: argS(args, "password"), Note: argS(args, "note"), Label: argS(args, "label"), ExpiresHours: argF(args, "expires_hours"), MaxDownloads: int64(argF(args, "max_downloads")), People: argPeople(args)}
		s, err := a.createShare(r, u, in)
		if err != nil {
			return nil, err
		}
		return shareSummary(s), nil

	case "create_file_drop":
		in := ShareInput{Mode: "drop", Label: argS(args, "label"), Password: argS(args, "password"), Note: argS(args, "note"), ExpiresHours: argF(args, "expires_hours"), People: argPeople(args)}
		s, err := a.createShare(r, u, in)
		if err != nil {
			return nil, err
		}
		return shareSummary(s), nil

	case "create_shared_folder":
		up, _ := args["allow_uploads"].(bool)
		in := ShareInput{Mode: "collection", Label: argS(args, "label"), Password: argS(args, "password"), Note: argS(args, "note"), ExpiresHours: argF(args, "expires_hours"), AllowUpload: up, Items: argList(args, "paths"), People: argPeople(args)}
		s, err := a.createShare(r, u, in)
		if err != nil {
			return nil, err
		}
		return shareSummary(s), nil

	case "add_to_shared_folder", "remove_from_shared_folder":
		s, err := a.ownedShare(u, linkID(args))
		if err != nil || s.Mode != "collection" {
			return nil, errors.New("no shared folder with that id" + when("list_share_links", ". list_share_links shows them, with mode collection"))
		}
		if name == "add_to_shared_folder" {
			owner := a.shareOwner(s)
			if owner == nil {
				return nil, fmt.Errorf("this link's owner is no longer active")
			}
			if err := a.addItems(owner, s.ID, argList(args, "paths"), u); err != nil {
				return nil, err
			}
		} else {
			_, _ = a.st.exec(`DELETE FROM share_items WHERE share_id=? AND path=?`, s.ID, cleanRel(argS(args, "path")))
		}
		items, err := a.itemPaths(s.ID)
		return map[string]any{"id": s.ID, "items": items}, err

	case "list_share_links":
		active, _ := args["active_only"].(bool)
		ss, err := a.listShares(r, u, argS(args, "path"), active)
		if err != nil {
			return nil, err
		}
		out := []map[string]any{}
		for _, s := range ss {
			out = append(out, shareSummary(s))
		}
		return a.hintEmpty(r, name, argS(args, "path"), len(out), map[string]any{"links": out}), nil

	case "revoke_share_link":
		t := true
		if err := a.patchShare(u, linkID(args), SharePatch{Revoked: &t}); err != nil {
			if a.aiHas(r).it["end_share"] && strings.HasPrefix(argS(args, "id"), "sh-") {
				return nil, errors.New("no share with that id. IDs that begin with sh- are for " + callName("end_share"))
			}
			return nil, errors.New("no share with that id" + when("list_share_links", ". list_share_links shows them"))
		}
		return map[string]any{"revoked": linkID(args)}, nil

	case "create_folder":
		parents, _ := args["parents"].(bool)
		e, err := a.mkdir(u, argS(args, "path"), parents)
		if err != nil {
			return nil, err
		}
		return toMCP([]Entry{e})[0], nil

	case "write_text_file":
		text, _ := args["text"].(string)
		overwrite, _ := args["overwrite"].(bool)
		return a.writeText(u, argS(args, "path"), text, overwrite)

	case "move_item":
		to, err := a.move(u, argS(args, "from"), argS(args, "to"))
		if err != nil {
			return nil, err
		}
		return map[string]any{"moved": cleanRel(argS(args, "from")), "to": to}, nil

	case "delete_item":
		_, rel, err := a.trash(u, argS(args, "path"), nil, nil)
		if err != nil {
			return nil, err
		}
		return map[string]any{"deleted": rel, "restore": "Recently deleted, for 30 days"}, nil

	case "index_status":
		s := a.idx.Status()
		if !u.Admin {
			return map[string]any{"scanning": s.Scanning, "last_scan": time.Unix(s.LastEnd, 0).Format(time.RFC3339)}, nil
		}
		return map[string]any{"files": s.Files, "folders": s.Dirs, "total_size": humanSize(s.Bytes), "scanning": s.Scanning, "last_scan": time.Unix(s.LastEnd, 0).Format(time.RFC3339), "live_updates": s.Watching, "note": s.WatchNote}, nil
	}
	return nil, fmt.Errorf("unknown tool %q", name)
}

// linkID is the ID of a link to files, also from its whole address.
func linkID(args map[string]any) string {
	id := argS(args, "id")
	if _, after, ok := strings.Cut(id, "/s/"); ok {
		id, _, _ = strings.Cut(after, "/")
	}
	return id
}

func argList(m map[string]any, k string) []string {
	var out []string
	if l, ok := m[k].([]any); ok {
		for _, v := range l {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
	}
	return out
}

// argPeople is the list of people a link is for, nil when none was asked for. One that can't
// be read is empty, which is refused: it must not become a link for anyone.
func argPeople(m map[string]any) []string {
	if m["people"] == nil {
		return nil
	}
	l, ok := m["people"].([]any)
	out := argList(m, "people")
	if !ok || len(out) == 0 || len(out) != len(l) {
		return []string{}
	}
	return out
}

func shareSummary(s Share) map[string]any {
	m := map[string]any{"id": s.ID, "url": s.URL, "qr_png": s.URL + "/qr.png", "path": s.Path, "mode": s.Mode, "state": s.State, "downloads": s.DL, "password": s.HasPW}
	if s.Expires > 0 {
		m["expires"] = time.Unix(s.Expires, 0).Format("2006-01-02 15:04")
	} else {
		m["expires"] = "never"
	}
	if s.MaxDL > 0 {
		m["max_downloads"] = s.MaxDL
	}
	if s.Label != "" {
		m["label"] = s.Label
	}
	if s.Limited {
		m["only_for"] = s.People
	}
	if s.Owner != "" { // for an admin, who sees those of others too
		m["owner"] = s.Owner
	}
	if s.Device != "" { // else its path would pass for one of this server
		m["on_device"] = s.Device
	}
	if s.Mode == "receive" { // its picture is only the owner's to show
		delete(m, "qr_png")
	}
	if s.Mode == "collection" {
		m["items"] = s.Items
		m["recipients_can_upload"] = s.AllowUp
	}
	return m
}

// asText is what an AI gets to read of b. If b was cut off, so may its last character
// be. Bytes that aren't UTF-8 (an older Windows file) show as \uFFFD, so that what's
// around them isn't lost and it's plain that something is there.
func asText(b []byte, cut bool) string {
	for i := 1; cut && i <= min(len(b), utf8.UTFMax-1); i++ {
		if c := b[len(b)-i]; utf8.RuneStart(c) {
			if !utf8.FullRune(b[len(b)-i:]) {
				b = b[:len(b)-i]
			}
			break
		}
	}
	return strings.ToValidUTF8(string(b), "\uFFFD")
}
