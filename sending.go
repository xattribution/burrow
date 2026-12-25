package main

// Send files: what the small sending program does (internal/send), from the app. The
// list outlasts a restart, and what wasn't finished goes on by itself.

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"burrow/internal/receive"
	"burrow/internal/send"
)

const sendsKept = 50

type outgoing struct {
	ID     string   `json:"id"`
	Code   string   `json:"code"`
	Paths  []string `json:"paths"`
	Who    string   `json:"who"`
	Began  int64    `json:"began"`
	Ended  int64    `json:"ended,omitempty"`
	Paused bool     `json:"paused,omitempty"`
	// Last is how it stood when it ended, for the list after a restart.
	Last  *send.Progress `json:"last,omitempty"`
	Error string         `json:"error,omitempty"`

	s *send.Sender // while it runs
}

type sends struct {
	mu   sync.Mutex
	all  []*outgoing
	seen bool // read from the database
	wg   sync.WaitGroup
}

// sendView is one transfer as the API shows it.
type sendView struct {
	ID    string   `json:"id"`
	Names []string `json:"names"` // of what was picked, the first few
	Count int      `json:"count"` // how many things were picked
	Who   string   `json:"who"`
	Began int64    `json:"began"`
	Ended int64    `json:"ended"`
	send.Progress
	Left  int64  `json:"left"` // seconds
	Error string `json:"error"`
}

func (o *outgoing) view() sendView {
	v := sendView{ID: o.ID, Count: len(o.Paths), Who: o.Who, Began: o.Began, Ended: o.Ended, Error: o.Error, Names: []string{}}
	for _, p := range o.Paths[:min(len(o.Paths), 5)] {
		v.Names = append(v.Names, filepath.Base(p))
	}
	if o.s != nil {
		v.Progress = o.s.Progress()
		v.Left = int64(v.Progress.Left / time.Second)
	} else if o.Last != nil {
		v.Progress = *o.Last
	}
	if v.Failed == nil {
		v.Failed = []send.Failure{}
	}
	return v
}

func (s *appServer) loadSendsLocked() {
	if !s.sends.seen {
		s.sends.seen = true
		s.a.st.getJSON("sends", &s.sends.all)
	}
}

func (s *appServer) saveSendsLocked() { s.a.st.setJSON("sends", s.sends.all) }

// goOn starts what wasn't finished when the app ended.
func (s *appServer) goOn() {
	s.sends.mu.Lock()
	defer s.sends.mu.Unlock()
	s.loadSendsLocked()
	for _, o := range s.sends.all {
		if o.Ended == 0 {
			s.runLocked(o)
		}
	}
}

func (s *appServer) runLocked(o *outgoing) {
	c, err := receive.ParseCode(o.Code)
	if err != nil {
		o.Ended, o.Error = now(), sentence(err)
		return
	}
	o.Ended, o.Error, o.Last = 0, "", nil
	o.s = send.New(c, o.Paths, o.Who)
	o.s.Pause(o.Paused)
	run := o.s
	s.sends.wg.Add(1)
	go func() {
		defer s.sends.wg.Done()
		err := run.Run(context.Background())
		s.sends.mu.Lock()
		p := run.Progress()
		o.s, o.Last = nil, &p
		if s.quit.Load() { // the app ends, not the transfer
			o.Last = nil
		} else {
			o.Ended = now()
			if err != nil && !errors.Is(err, send.ErrStopped) {
				o.Error = err.Error()
			}
			if err == nil && p.FailedCount == 0 {
				o.Code = "" // it opens a folder of someone else's, and has done what it was for
			}
			s.saveSendsLocked()
		}
		s.sends.mu.Unlock()
		s.c.changed()
	}()
}

// stopSends ends the transfers for now, when the app does.
func (s *appServer) stopSends() {
	s.quit.Store(true)
	s.sends.mu.Lock()
	for _, o := range s.sends.all {
		if o.s != nil {
			o.s.Stop()
		}
	}
	s.sends.mu.Unlock()
	s.sends.wg.Wait()
}

func (s *appServer) listSends(w http.ResponseWriter, r *http.Request) {
	s.sends.mu.Lock()
	s.loadSendsLocked()
	out := []sendView{}
	for _, o := range slices.Backward(s.sends.all) {
		out = append(out, o.view())
	}
	s.sends.mu.Unlock()
	writeJSON(w, map[string]any{"sends": out})
}

func (s *appServer) startSend(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Code, Who string
		Paths     []string
	}
	if readJSON(r, &in) != nil {
		httpErr(w, 400, "bad request")
		return
	}
	c, err := receive.ParseCode(in.Code)
	if err != nil {
		httpErr(w, 400, sentence(err))
		return
	}
	if c.Server == "" { // a code without a server means the one the app came with, whatever was chosen here
		if c.Server = buildServer(); c.Server == "" {
			httpErr(w, 400, "This code doesn't say which server it is for. Ask for the link instead")
			return
		}
	}
	if len(in.Paths) == 0 {
		httpErr(w, 400, "Choose files or folders to send")
		return
	}
	for i, p := range in.Paths {
		if !filepath.IsAbs(p) {
			httpErr(w, 400, "Choose files or folders to send")
			return
		}
		in.Paths[i] = filepath.Clean(p)
		if _, err := os.Stat(p); err != nil {
			httpErr(w, 400, filepath.Base(p)+" can't be opened")
			return
		}
	}
	o := &outgoing{ID: randSlug(12), Code: c.String(), Paths: in.Paths, Who: trunc(strings.TrimSpace(in.Who), 60), Began: now()}
	if o.Who == "" {
		s.c.mu.Lock()
		o.Who = s.c.s.Name
		s.c.mu.Unlock()
	}
	s.sends.mu.Lock()
	defer s.sends.mu.Unlock()
	s.loadSendsLocked()
	for _, x := range s.sends.all {
		if x.Ended == 0 && x.Code == o.Code && slices.Equal(x.Paths, o.Paths) {
			httpErr(w, 409, "These files are being sent already")
			return
		}
	}
	for i := 0; len(s.sends.all) >= sendsKept && i < len(s.sends.all); { // the oldest that ended
		if s.sends.all[i].Ended != 0 {
			s.sends.all = slices.Delete(s.sends.all, i, i+1)
			continue
		}
		i++
	}
	s.sends.all = append(s.sends.all, o)
	s.runLocked(o)
	s.saveSendsLocked()
	writeJSON(w, o.view())
}

func (s *appServer) changeSend(w http.ResponseWriter, r *http.Request) {
	var in struct{ Action string }
	if readJSON(r, &in) != nil {
		httpErr(w, 400, "bad request")
		return
	}
	s.sends.mu.Lock()
	defer s.sends.mu.Unlock()
	s.loadSendsLocked()
	i := slices.IndexFunc(s.sends.all, func(o *outgoing) bool { return o.ID == r.PathValue("id") })
	if i < 0 {
		httpErr(w, 404, "That isn't here any more")
		return
	}
	o := s.sends.all[i]
	switch {
	case (in.Action == "pause" || in.Action == "resume") && o.s != nil:
		o.Paused = in.Action == "pause"
		o.s.Pause(o.Paused)
	case in.Action == "stop" && o.s != nil:
		o.s.Stop()
	case in.Action == "retry" && o.s == nil && o.Code != "": // goes on where it stopped
		o.Paused = false
		s.runLocked(o)
	case in.Action == "forget" && o.s == nil:
		s.sends.all = slices.Delete(s.sends.all, i, i+1)
	default:
		httpErr(w, 409, "That can't be done now")
		return
	}
	s.saveSendsLocked()
	writeJSON(w, o.view())
}

// receives is /api/receives of all the account's devices that can be reached.
func (s *appServer) receives(w http.ResponseWriter, r *http.Request) { s.listReceives(w, r, false) }

// hostReceives is the same for the app in the browser: with the file drops, and with here=1
// without asking the other devices.
func (s *appServer) hostReceives(w http.ResponseWriter, r *http.Request) { s.listReceives(w, r, true) }

func (s *appServer) listReceives(w http.ResponseWriter, r *http.Request, host bool) {
	type entry struct {
		Device string `json:"device"`
		receiveView
	}
	out := struct {
		Receives []entry  `json:"receives"`
		Missing  []string `json:"missing"`
	}{[]entry{}, []string{}}
	self := "this"
	roster, me, on := s.c.ready()
	if on {
		self = me.ID()
	}
	here, err := s.a.receiveList(r)
	if err != nil {
		httpErr(w, 500, sentence(err))
		return
	}
	if host {
		drops, err := s.a.dropViews(r)
		if err != nil {
			httpErr(w, 500, sentence(err))
			return
		}
		here = append(here, drops...)
	}
	for _, v := range here {
		out.Receives = append(out.Receives, entry{self, v})
	}
	if on && !(host && r.URL.Query().Get("here") == "1") {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		var mu sync.Mutex
		var wg sync.WaitGroup
		for _, id := range roster.IDs() {
			if id == me.ID() || !hasFiles(roster.Devices[id].Kind) {
				continue
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				var got struct{ Receives []receiveView }
				p, err := s.c.peer(id)
				if err == nil {
					err = p.json(ctx, "GET", "/api/receives", nil, &got)
				}
				mu.Lock()
				defer mu.Unlock()
				if err != nil {
					out.Missing = append(out.Missing, id)
				}
				for _, v := range got.Receives {
					out.Receives = append(out.Receives, entry{id, v})
				}
			}()
		}
		wg.Wait()
	}
	sort.Strings(out.Missing)
	sort.SliceStable(out.Receives, func(i, j int) bool { return out.Receives[i].Created > out.Receives[j].Created })
	writeJSON(w, out)
}
