package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"burrow/internal/product"
	"burrow/internal/receive"
	"burrow/internal/send"
	"burrow/internal/send/term"
	"burrow/internal/sendpage"
)

//go:embed window.html
var windowHTML []byte

//go:embed window.js
var windowJS []byte

// ui is what the window shows and what its buttons do. The page asks for view all the
// time and only ever says what was pressed: paths come from the system's own dialogs and
// from what is dropped, never from the page.
type ui struct {
	home string                  // the server of codes that name none
	pick func(dir bool) []string // the system's dialog
	quit func()

	mu    sync.Mutex
	code  *receive.Code
	who   string
	paths []string
	last  *send.Last // a transfer that didn't end, on offer
	s     *send.Sender
	over  chan struct{} // closed once s has ended
	ask   bool          // the window was closed while something is sent
}

func newUI(home string, args []string) *ui {
	u := &ui{home: home, who: term.UserName()}
	for _, a := range args {
		if c, err := receive.ParseCode(a); err == nil && u.code == nil {
			u.code = &c
		} else if _, err := os.Stat(a); err == nil { // files dropped on the program's icon
			u.addLocked(a)
		}
	}
	if u.code == nil {
		if c, ok := receive.InName(filepath.Base(os.Args[0])); ok {
			u.code = &c
		}
	}
	if l, ok := send.Recall(); ok {
		u.last = &l
	}
	return u
}

func (u *ui) add(paths ...string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.s == nil {
		u.addLocked(paths...)
	}
}

func (u *ui) addLocked(paths ...string) {
	for _, p := range paths {
		if a, err := filepath.Abs(p); err == nil && p != "" && !slices.Contains(u.paths, a) {
			u.paths = append(u.paths, a)
		}
	}
}

type picked struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Dir  bool   `json:"dir"`
}

type view struct {
	Product string   `json:"product"`
	Code    string   `json:"code"`
	Who     string   `json:"who"`
	Picks   []picked `json:"picks"`
	Last    string   `json:"last"` // what didn't finish the last time
	Ask     bool     `json:"ask"`
	Run     *running `json:"run"`
}

type running struct {
	send.Progress
	Title  string `json:"title"`
	Detail string `json:"detail"`
	Count  string `json:"count"`
	Way    string `json:"way"`
	Ended  bool   `json:"ended"`
}

func (u *ui) view() view {
	u.mu.Lock()
	defer u.mu.Unlock()
	v := view{Product: product.Name, Who: u.who, Ask: u.ask, Picks: []picked{}}
	if u.code != nil {
		v.Code = u.code.For(u.home)
	}
	if u.last != nil {
		v.Last = term.What(u.last.Paths)
	}
	for _, p := range u.paths {
		fi, err := os.Stat(p)
		v.Picks = append(v.Picks, picked{filepath.Base(p), p, err == nil && fi.IsDir()})
	}
	if u.s != nil {
		p := u.s.Progress()
		if p.Failed == nil {
			p.Failed = []send.Failure{}
		}
		v.Run = &running{Progress: p, Title: p.Title(), Detail: p.Detail(), Count: p.Count(), Way: p.Way(), Ended: p.Phase == send.Done || p.Phase == send.Stopped}
	}
	return v
}

// start begins, or goes on after a stop.
func (u *ui) start() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.running() {
		return ""
	}
	if u.code == nil {
		return "Paste the code or link you were given."
	}
	if len(u.paths) == 0 {
		return "Choose the files or folders to send."
	}
	c := *u.code
	if c.Server == "" {
		if c.Server = u.home; c.Server == "" {
			return "This code doesn't say which server it is for. Paste the link instead."
		}
	}
	u.last = nil
	s, over := send.New(c, u.paths, u.who), make(chan struct{})
	u.s, u.over = s, over
	_ = send.Remember(send.Last{Code: c.String(), Who: u.who, Paths: s.Paths()})
	go func() {
		defer close(over)
		if s.Run(context.Background()) == nil {
			send.Forget()
		}
	}()
	return ""
}

func (u *ui) running() bool {
	if u.s == nil {
		return false
	}
	select {
	case <-u.over:
		return false
	default:
		return true
	}
}

// closing reports whether the window may close. While something is sent it asks first.
func (u *ui) closing() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.ask = u.running()
	return !u.ask
}

// stop ends what is being sent and waits until the other side was told, but not for long.
func (u *ui) stop() {
	u.mu.Lock()
	s, over := u.s, u.over
	u.mu.Unlock()
	if s == nil {
		return
	}
	s.Stop()
	select {
	case <-over:
	case <-time.After(4 * time.Second):
	}
}

func (u *ui) routes() http.Handler {
	mux := http.NewServeMux()
	file := func(kind string, b []byte) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", kind+"; charset=utf-8")
			_, _ = w.Write(b)
		}
	}
	mux.HandleFunc("GET /{$}", file("text/html", windowHTML))
	mux.HandleFunc("GET /window.js", file("text/javascript", windowJS))
	mux.HandleFunc("GET /send/page/{file}", sendpage.Asset)
	reply := func(w http.ResponseWriter, problem string) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(map[string]any{"problem": problem, "view": u.view()})
	}
	mux.HandleFunc("GET /view", func(w http.ResponseWriter, r *http.Request) { reply(w, "") })
	// what was typed is in the address: not every system's window hands on a body
	mux.HandleFunc("POST /do/{what}", func(w http.ResponseWriter, r *http.Request) {
		reply(w, u.do(r.PathValue("what"), r.URL.Query().Get("v")))
	})
	return mux
}

func (u *ui) do(what, v string) string {
	switch what {
	case "files", "folder":
		u.add(u.pick(what == "folder")...) // without the lock: the dialog stays open for as long as it likes
		return ""
	case "start":
		return u.start()
	case "stop":
		u.stop()
		return ""
	case "leave":
		u.stop()
		u.quit()
		return ""
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	switch what {
	case "code":
		if v = strings.TrimSpace(v); v == "" {
			u.code = nil
			return ""
		}
		c, err := receive.ParseCode(v)
		if err != nil {
			return "That isn't the whole code. Copy it again, from BS- to the end, or copy the link."
		}
		u.code = &c
	case "who":
		if v = strings.TrimSpace(v); v != "" {
			u.who = v
		}
	case "drop":
		if i, err := strconv.Atoi(v); err == nil && i >= 0 && i < len(u.paths) {
			u.paths = slices.Delete(u.paths, i, i+1)
		}
	case "last": // take up what didn't finish
		if u.last != nil {
			if c, err := receive.ParseCode(u.last.Code); err == nil {
				u.code, u.paths, u.who, u.last = &c, u.last.Paths, u.last.Who, nil
			}
		}
	case "forget":
		send.Forget()
		u.last = nil
	case "pause", "resume":
		if u.s != nil {
			u.s.Pause(what == "pause")
		}
	case "stay":
		u.ask = false
	case "more": // back to the start, for the same person
		if !u.running() {
			if u.s != nil && u.s.Progress().Phase == send.Done {
				u.paths = nil
			}
			u.s = nil
		}
	}
	return ""
}
