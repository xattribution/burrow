package main

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"burrow/internal/receive"
)

func TestWindow(t *testing.T) {
	home := t.TempDir()
	for _, k := range []string{"HOME", "XDG_CONFIG_HOME", "AppData"} { // where an unfinished transfer is remembered
		t.Setenv(k, home)
	}
	f := filepath.Join(home, "a.txt")
	if err := os.WriteFile(f, []byte("hi"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := receive.Code{Secret: receive.NewSecret(), Server: "http://127.0.0.1:9"} // nobody answers there
	quit := false
	u := newUI("", []string{f})
	u.pick, u.quit = func(dir bool) []string { return []string{f, home} }, func() { quit = true }
	h := u.routes()
	do := func(what, v string) (string, view) {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("POST", "/do/"+what+"?v="+url.QueryEscape(v), nil))
		var out struct {
			Problem string
			View    view
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(what, err, w.Body)
		}
		return out.Problem, out.View
	}
	if p, _ := do("start", ""); !strings.Contains(p, "code") {
		t.Error("started without a code:", p)
	}
	if p, v := do("code", "BS-1234"); p == "" || v.Code != "" {
		t.Error("took half a code")
	}
	if p, v := do("code", "it is "+c.Link()+" thanks"); p != "" || !strings.HasPrefix(v.Code, "BS-") {
		t.Error(p, v)
	}
	if _, v := do("files", ""); len(v.Picks) != 2 || v.Picks[0].Dir || !v.Picks[1].Dir { // the one from the start isn't there twice
		t.Errorf("%+v", v.Picks)
	}
	do("drop", "1")
	do("drop", "7")
	if p, v := do("start", ""); p != "" || v.Run == nil || v.Run.Ended {
		t.Fatal(p, v)
	}
	u.add(home)
	if _, v := do("pause", ""); len(v.Picks) != 1 {
		t.Error("something was added while sending")
	}
	do("resume", "")
	if u.closing() || !u.view().Ask {
		t.Error("closed without asking")
	}
	if _, v := do("stay", ""); v.Ask {
		t.Error("still asking")
	}
	if v := newUI("", nil).view(); v.Last != "a.txt" {
		t.Error("the next start doesn't offer to go on:", v.Last)
	}
	began := time.Now()
	do("leave", "")
	if !quit || time.Since(began) > 6*time.Second || !u.closing() {
		t.Error("didn't stop")
	}
	n := newUI("", nil)
	n.do("last", "")
	if v := n.view(); len(v.Picks) != 1 || v.Code == "" {
		t.Errorf("%+v", v)
	}
	n.do("forget", "")
	if v := newUI("", nil).view(); v.Last != "" {
		t.Error("not forgotten")
	}
}
