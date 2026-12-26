package main

// An AI that changes files on another of the person's devices. The device it is connected to
// checks the folders first and then asks the other one, which has the last word: it allows
// this only after the person turned it on there, does the work with its own rules (what goes
// is in Recently deleted, nothing is replaced without the old version going there), and never
// outside the folders named. A version that doesn't know this has no such address and
// changes nothing.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
)

const aiChangePath = "/api/ai-change"

var errAIChange = errors.New("AIs may not change files on this device. The person can allow it on the device itself")

func aiChangeKey(uid int64) string { return fmt.Sprintf("ai_change:%d", uid) }

func (a *App) aiChanges(uid int64) bool { return a.st.get(aiChangeKey(uid)) == "1" }

// apiAIChanges is the person's own switch, on the device's own pages.
func (a *App) apiAIChanges(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	if r.Method == http.MethodPut {
		var in struct{ Allowed bool }
		if readJSON(r, &in) != nil {
			httpErr(w, 400, "bad request")
			return
		}
		if in.Allowed && !a.okay(w, r, "Let AIs change files on this device?", "Only in the folders you allow each one. What they replace or delete goes to Recently deleted.") {
			return
		}
		a.st.set(aiChangeKey(u.ID), map[bool]string{true: "1"}[in.Allowed])
	}
	writeJSON(w, map[string]bool{"allowed": a.aiChanges(u.ID)})
}

// apiAIChange is what another device of the account asks: whether an AI may, and to do it.
func (a *App) apiAIChange(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	if r.Method == http.MethodGet {
		writeJSON(w, map[string]bool{"allowed": a.aiChanges(u.ID)})
		return
	}
	var in struct {
		Tool    string
		Args    map[string]any
		Folders []string
	}
	if r.Method != http.MethodPost || readJSON(r, &in) != nil || !editTools[in.Tool] {
		httpErr(w, 400, "bad request")
		return
	}
	if !a.aiChanges(u.ID) {
		httpErr(w, 403, errAIChange.Error())
		return
	}
	sc := TokenScope{Tools: map[string]string{in.Tool: toolOn}, Folders: []string{}}
	for _, f := range in.Folders {
		if _, rel, err := a.resolve(f); err == nil && rel != "" {
			sc.Folders = append(sc.Folders, rel)
		}
	}
	if len(sc.Folders) == 0 { // which would mean all of them
		httpErr(w, 404, "not found")
		return
	}
	sc.Change = sc.Folders
	who := authOf(r)
	who.user, who.scope, who.drop = a.narrow(u, sc), &sc, nil
	out, err := a.mcpCall(withAuth(r, who), in.Tool, in.Args)
	if err != nil {
		writeErr(w, noPath(err))
		return
	}
	writeJSON(w, out)
}

// changeOn asks the device d to do what an AI wants to do there.
func changeOn(ctx context.Context, c *acct, d aiDevice, name string, args map[string]any) (any, error) {
	if len(d.change) == 0 {
		return nil, fmt.Errorf("you can only read on %s", d.name)
	}
	for _, k := range []string{"path", "from", "to"} {
		if p := cleanRel(argS(args, k)); argHas(args, k) && !inFolders(d.change, p) {
			return nil, fmt.Errorf("you can't change that folder on %s. list_devices shows the ones you can", d.name)
		}
	}
	p, err := c.peer(d.id)
	if err != nil {
		return nil, err
	}
	far := map[string]any{}
	for k, v := range args {
		if k != "device" {
			far[k] = v
		}
	}
	var out json.RawMessage
	err = p.json(ctx, "POST", aiChangePath, map[string]any{"tool": name, "args": far, "folders": d.change}, &out)
	var es *errStatus
	switch {
	case errors.As(err, &es) && es.Status == 404 && es.Msg != "not found":
		return nil, fmt.Errorf("%s has an older version that doesn't let AIs change files. The person can update it", d.name)
	case errors.As(err, &es) && es.Status == 403 && es.Msg == errAIChange.Error():
		return nil, fmt.Errorf("%s doesn't let AIs change files. The person can allow it on that device, on its page about AIs", d.name)
	case errors.As(err, &es) && es.Msg != "":
		return nil, errors.New(es.Msg)
	case err != nil:
		return nil, fmt.Errorf("%w. Look whether it was done before you try again", err)
	}
	return out, nil
}
