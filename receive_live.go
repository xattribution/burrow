package main

// What is coming in right now, for the person who receives: who sends what, how far it
// is, and Pause and Stop. Also the two shortcuts for it: this device's own addresses,
// and a connection punched between the two routers (internal/direct).

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"burrow/internal/awake"
	"burrow/internal/direct"
	"burrow/internal/receive"
)

const (
	rxQuiet     = 15 * time.Second // without a word from the sender it counts as away
	rxTransfers = 200              // remembered per code
	rxNames     = 50               // of what arrived, to show in the folder
	directIdle  = 10 * time.Minute
	directTTL   = 6 * time.Hour // how long one sender may make connections; after that it asks again
	stopped     = "stop"
	paused      = "pause"
)

// transfer is one sender and what they picked, as the API shows it.
type transfer struct {
	ID string `json:"id"`
	receive.BeatIn
	Left    int64    `json:"left"`           // seconds, 0 while it can't be told
	Link    string   `json:"link,omitempty"` // home, direct or relay: how it comes in
	Started int64    `json:"started"`        // unix
	Updated int64    `json:"updated"`        // when the sender last said something
	Saved   []string `json:"saved"`          // names in the code's folder, the first few
	hold    string   // the owner's Pause or Stop
	room    string   // the folder in which the disk has room for all of it, see heldSpace
	seen    time.Time
	wrote   time.Time
}

func (t *transfer) moving() bool {
	return t.hold == "" && (t.State == receive.Looking || t.State == receive.Sending) && time.Since(t.seen) < rxQuiet
}

// shown is the transfer with the state a person sees: looking, sending, waiting (the
// sender is away), paused, stopped (by the owner), left (the sender gave up) or done.
func (t transfer) shown() transfer {
	was := t.State
	switch {
	case was == receive.Done:
	case t.hold == stopped:
		t.State = "stopped"
	case t.hold == paused:
		t.State = "paused"
	case was == receive.Stopped:
		t.State = "left"
	case !t.moving():
		t.State = "waiting"
	}
	if t.State != receive.Sending && t.State != receive.Looking {
		t.Speed = 0
		t.Link = ""
	} else if t.Speed > 0 {
		t.Left = max(t.Bytes-t.BytesDone, 0)/t.Speed + 1
	}
	t.Saved = slices.Clone(t.Saved)
	return t
}

type liveState struct {
	mu    sync.Mutex
	m     map[string]*transfer // by share and id
	watch bool

	sockMu sync.Mutex
	sock   *direct.Socket
}

func liveKey(share, id string) string { return share + "/" + id }

func (l *liveState) forget(share, id string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for k := range l.m {
		if k == liveKey(share, id) || id == "" && strings.HasPrefix(k, share+"/") {
			delete(l.m, k)
		}
	}
}

// saved remembers what a transfer put into the folder.
func (l *liveState) saved(x *rxLink, names map[string]bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if t := l.m[liveKey(x.s.ID, x.t)]; t != nil {
		for n := range names {
			if len(t.Saved) < rxNames && !slices.Contains(t.Saved, n) {
				t.Saved = append(t.Saved, n)
			}
		}
	}
}

const transferCols = `id,who,state,hold,files,bytes,files_done,bytes_done,failed,started,updated,saved`

func scanTransfer(row interface{ Scan(...any) error }) (*transfer, error) {
	t := &transfer{Saved: []string{}}
	var saved string
	err := row.Scan(&t.ID, &t.Who, &t.State, &t.hold, &t.Files, &t.Bytes, &t.FilesDone, &t.BytesDone, &t.Failed, &t.Started, &t.Updated, &saved)
	if err == nil {
		_ = json.Unmarshal([]byte(saved), &t.Saved)
		t.seen = time.Unix(t.Updated, 0)
	}
	return t, err
}

func (a *App) saveTransfer(share string, t transfer) {
	b, _ := json.Marshal(t.Saved)
	_, _ = a.st.exec(`INSERT OR REPLACE INTO receive_transfers(share_id,`+transferCols+`) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		share, t.ID, t.Who, t.State, t.hold, t.Files, t.Bytes, t.FilesDone, t.BytesDone, t.Failed, t.Started, t.Updated, string(b))
}

// transfer finds one in memory or the database. The caller holds live.mu.
func (a *App) transfer(share, id string) *transfer {
	k := liveKey(share, id)
	if t := a.rx.live.m[k]; t != nil {
		return t
	}
	t, err := scanTransfer(a.st.db.QueryRow(`SELECT `+transferCols+` FROM receive_transfers WHERE share_id=? AND id=?`, share, id))
	if err != nil {
		return nil
	}
	if a.rx.live.m == nil {
		a.rx.live.m = map[string]*transfer{}
	}
	a.rx.live.m[k] = t
	return t
}

// may says whether the sender can go on: the code still works, and the owner stopped
// or paused nothing. It is asked again all the time while something comes in.
func (x *rxLink) may() error {
	var revoked bool
	var expires int64
	if err := x.a.st.db.QueryRow(`SELECT revoked,expires FROM shares WHERE id=?`, x.s.ID).Scan(&revoked, &expires); err != nil || revoked || expires > 0 && now() >= expires {
		return errRxEnded
	}
	if !validTransfer(x.t) {
		if x.writes {
			return errRxWho
		}
		return nil
	}
	x.a.rx.live.mu.Lock()
	defer x.a.rx.live.mu.Unlock()
	switch t := x.a.transfer(x.s.ID, x.t); {
	case t == nil && x.writes: // everything that comes in is shown to the owner
		return errRxWho
	case t == nil:
	case t.hold == paused:
		return errRxPaused
	case t.hold == stopped:
		return errRxStopped
	}
	return nil
}

func validTransfer(id string) bool {
	return len(id) == 16 && strings.Trim(id, "0123456789abcdef") == ""
}

func (x *rxLink) beat(r *http.Request) (any, error) {
	var in receive.BeatIn
	if readJSON(r, &in) != nil || !validTransfer(x.t) || in.Files < 0 || in.Bytes < 0 || in.Speed < 0 ||
		!slices.Contains([]string{receive.Looking, receive.Sending, receive.Done, receive.Stopped}, in.State) {
		return nil, errChFrame
	}
	in.Who = trunc(strings.TrimSpace(strings.Map(func(c rune) rune {
		if c < 32 || c == 127 {
			return ' '
		}
		return c
	}, in.Who)), 60)
	l := &x.a.rx.live
	l.mu.Lock()
	t := x.a.transfer(x.s.ID, x.t)
	anew := in.State == receive.Looking && (t == nil || t.State == receive.Done)
	if t == nil {
		var n int
		_ = x.a.st.db.QueryRow(`SELECT count(*) FROM receive_transfers WHERE share_id=?`, x.s.ID).Scan(&n)
		if n >= rxTransfers {
			_, _ = x.a.st.exec(`DELETE FROM receive_transfers WHERE share_id=? AND id=(SELECT id FROM receive_transfers WHERE share_id=? ORDER BY updated LIMIT 1)`, x.s.ID, x.s.ID)
		}
		t = &transfer{ID: x.t, Started: now(), Saved: []string{}}
		if l.m == nil {
			l.m = map[string]*transfer{}
		}
		l.m[liveKey(x.s.ID, x.t)] = t
	}
	was := t.shown().State
	t.BeatIn, t.Link, t.Updated, t.seen = in, linkOf(r), now(), time.Now()
	is := t.shown().State
	var keep *transfer
	if is != was || time.Since(t.wrote) > 30*time.Second {
		t.wrote = time.Now()
		c := *t
		c.Saved = slices.Clone(t.Saved)
		keep = &c
	}
	hold, fits := t.hold, t.room != "" || in.State != receive.Sending
	if !l.watch && t.moving() {
		l.watch = true
		go x.a.watchReceives()
	}
	l.mu.Unlock()
	if keep != nil {
		x.a.saveTransfer(x.s.ID, *keep)
	}
	if is != was {
		x.a.saidTo(x.s.OwnerID)
	}
	if anew {
		x.lookAgain()
	}
	if hold == stopped {
		return nil, errRxStopped
	}
	if !fits && hold == "" {
		if err := x.a.checkSpaceAt(x.abs, max(in.Bytes-in.BytesDone, 0)+x.a.heldSpace(x.abs, "")); err != nil {
			return nil, err
		}
		l.mu.Lock()
		t.room = x.abs
		l.mu.Unlock()
	}
	return receive.BeatOut{Paused: hold == paused}, nil
}

// lookAgain forgets files that arrived and aren't there any more, so that they can be sent
// again. Not while a transfer is unfinished: then the person who receives is putting
// away what is there already, and it shouldn't come a second time.
func (x *rxLink) lookAgain() {
	var open int
	if x.a.st.db.QueryRow(`SELECT count(*) FROM receive_transfers WHERE share_id=? AND id<>? AND state<>? AND updated>?`, x.s.ID, x.t, receive.Done, now()-int64(uploadKeep/time.Second)).Scan(&open) != nil || open > 0 {
		return
	}
	abs, _, err := x.a.writableDir(x.u, x.s.Path)
	if err != nil {
		return
	}
	rows, err := x.a.st.db.Query(`SELECT id,target,dir FROM receive_files WHERE share_id=? AND done=1`, x.s.ID)
	if err != nil {
		return
	}
	var gone []int64
	for rows.Next() {
		var id int64
		var target, dir string
		_ = rows.Scan(&id, &target, &dir)
		if dir != "" {
			dir = x.a.arrivedIn(dir)
		} else {
			dir = abs
		}
		if _, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(target))); errors.Is(err, fs.ErrNotExist) {
			gone = append(gone, id)
		}
	}
	rows.Close()
	_ = x.a.st.tx(func(tx *sql.Tx) error {
		for _, id := range gone {
			if _, err := tx.Exec(`DELETE FROM receive_files WHERE id=?`, id); err != nil {
				return err
			}
		}
		return nil
	})
}

// watchReceives keeps this computer awake while something comes in.
func (a *App) watchReceives() {
	defer awake.Keep("Files are coming in")()
	l := &a.rx.live
	for {
		time.Sleep(5 * time.Second)
		l.mu.Lock()
		moving := false
		for _, t := range l.m {
			moving = moving || t.moving() || t.hold == "" && time.Since(t.seen) < time.Minute && t.State != receive.Done && t.State != receive.Stopped
		}
		if !moving {
			l.watch = false
			l.mu.Unlock()
			for _, c := range append(a.accts(), a.acct) { // someone went away
				c.said()
			}
			return
		}
		l.mu.Unlock()
	}
}

type directKey struct{}

// linkOf says how a request got here.
func linkOf(r *http.Request) string {
	if viaConnect(r) {
		return linkRelay
	}
	if v, _ := r.Context().Value(directKey{}).(bool); v {
		return linkDirect
	}
	if ip := net.ParseIP(peerOf(r)); ip != nil && (ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast()) && r.Header.Get("X-Forwarded-For") == "" {
		return linkHome
	}
	return linkDirect
}

// ---- shortcuts ----

// directAddrs are the addresses of this device itself, for a sender on the same
// network, or one that can reach it over IPv6.
func (a *App) directAddrs() []string {
	if a.acct == nil {
		if v := a.st.get("lan_url"); v != "" {
			return []string{v}
		}
		return nil
	}
	out := a.acct.lanAddrs()
	if a.st.get("lan_url") == "" && a.acct.port != "" && !ownNetwork() {
		for _, ip := range direct.HostAddrs() {
			if ip.Is6() && !ip.IsPrivate() && len(out) < 10 {
				out = append(out, "https://"+netip.AddrPortFrom(ip, uint16(atoiDef(a.acct.port, 0))).String())
			}
		}
	}
	return out
}

func (c *acct) stunServers() []string {
	if _, _, ok := c.ready(); !ok {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.stun)
}

// directSocket is the one socket all senders come in through, while there are any.
func (a *App) directSocket() (*direct.Socket, error) {
	l := &a.rx.live
	l.sockMu.Lock()
	defer l.sockMu.Unlock()
	if l.sock != nil {
		return l.sock, nil
	}
	s, err := direct.Open(true)
	if err != nil {
		return nil, err
	}
	l.sock = s
	mux := http.NewServeMux()
	a.sendRoutes(mux)
	srv := &http.Server{ReadHeaderTimeout: 15 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 64 << 10, ErrorLog: quietLog,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for _, k := range []string{"X-Forwarded-For", "X-Forwarded-Proto", "X-Forwarded-Host", "X-Real-IP", "Forwarded"} {
				r.Header.Del(k)
			}
			mux.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), directKey{}, true)))
		})}
	go func() { _ = srv.Serve(s.Listener()) }()
	go func() {
		for s.Idle() < directIdle {
			time.Sleep(time.Minute)
		}
		l.sockMu.Lock()
		l.sock = nil
		l.sockMu.Unlock()
		_ = srv.Close()
	}()
	return s, nil
}

func (l *liveState) closeSocket() {
	l.sockMu.Lock()
	defer l.sockMu.Unlock()
	if l.sock != nil {
		l.sock.Close()
	}
}

func (x *rxLink) punch(r *http.Request) (any, error) {
	var in receive.PunchIn
	if readJSON(r, &in) != nil || len(in.Addrs) == 0 {
		return nil, errChFrame
	}
	if !x.a.limiter.take("punch:"+x.s.ID, 20, 15*time.Minute) {
		return nil, errRxBusy
	}
	stun := x.a.stunServers()
	s, err := x.a.directSocket()
	if err != nil {
		return nil, err
	}
	addrs, ok := s.Addrs(r.Context(), stun)
	if !ok && len(addrs) == 0 {
		return nil, errRxBusy
	}
	if err := s.Expect(in.Token, direct.Askable(in.Addrs), directTTL); err != nil {
		return nil, errChFrame
	}
	return receive.PunchOut{Addrs: addrs, Pin: s.Pin()}, nil
}

var errRxBusy = errors.New("not now")

// ---- the owner's side ----

type receiveView struct {
	Share
	Transfers []transfer `json:"transfers"`
}

// apiReceives lists the codes made on this device, newest first, with what came in.
// The phone app also asks for the upload links of the older kind (drops=1).
func (a *App) apiReceives(w http.ResponseWriter, r *http.Request) {
	out, err := a.receiveList(r)
	if err == nil && r.URL.Query().Has("drops") {
		var drops []receiveView
		drops, err = a.dropViews(r)
		out = append(out, drops...)
	}
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	writeJSON(w, map[string]any{"receives": out})
}

func (a *App) receiveList(r *http.Request) ([]receiveView, error) {
	all, err := a.sharesOf(r, userOf(r), "", false, `s.mode='receive'`)
	if err != nil {
		return nil, err
	}
	out := []receiveView{}
	for _, s := range all {
		ts, err := a.transfersOf(s.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, receiveView{Share: s, Transfers: ts})
	}
	return out, nil
}

func (a *App) transfersOf(share string) ([]transfer, error) {
	rows, err := a.st.db.Query(`SELECT `+transferCols+` FROM receive_transfers WHERE share_id=? ORDER BY started DESC, id`, share)
	if err != nil {
		return nil, err
	}
	var ts []*transfer
	for rows.Next() {
		if t, err := scanTransfer(rows); err == nil {
			ts = append(ts, t)
		}
	}
	rows.Close()
	a.rx.live.mu.Lock()
	defer a.rx.live.mu.Unlock()
	out := []transfer{}
	for _, t := range ts {
		if l := a.rx.live.m[liveKey(share, t.ID)]; l != nil {
			t = l
		}
		out = append(out, t.shown())
	}
	return out, nil
}

// apiTransfer: pause, resume, stop or forget one.
func (a *App) apiTransfer(w http.ResponseWriter, r *http.Request) {
	var in struct{ Action string }
	if readJSON(r, &in) != nil {
		httpErr(w, 400, "bad request")
		return
	}
	s, err := a.ownedShare(userOf(r), r.PathValue("id"))
	if err != nil || s.Mode != "receive" && s.Mode != "drop" {
		httpErr(w, 404, "share not found")
		return
	}
	a.rx.live.mu.Lock()
	t := a.transfer(s.ID, r.PathValue("t"))
	if t == nil {
		a.rx.live.mu.Unlock()
		httpErr(w, 404, "that transfer isn't here any more")
		return
	}
	forget := false
	switch in.Action {
	case "pause":
		if t.hold == "" {
			t.hold = paused
		}
	case "resume":
		t.hold = ""
	case "stop":
		t.hold = stopped
	case "forget":
		if forget = !t.moving(); !forget {
			a.rx.live.mu.Unlock()
			httpErr(w, 409, "it is still going on; stop it first")
			return
		}
		delete(a.rx.live.m, liveKey(s.ID, t.ID))
	default:
		a.rx.live.mu.Unlock()
		httpErr(w, 400, "bad request")
		return
	}
	c, view := *t, t.shown()
	a.rx.live.mu.Unlock()
	if forget {
		_, _ = a.st.exec(`DELETE FROM receive_transfers WHERE share_id=? AND id=?`, s.ID, c.ID)
	} else {
		a.saveTransfer(s.ID, c)
	}
	a.acct.said()
	writeJSON(w, view)
}

// said is changed for a device that may not have an account.
func (c *acct) said() {
	if c != nil {
		c.changed()
	}
}

// ---- telling the Connect server which codes lead here ----

const maxHandles = 200

// announce tells the Connect server the handles of this device's codes, so it knows
// where to send whoever has one. It leads there only while this device is connected, but
// remembers whose they are. Codes that ended are told too: the device answers for them,
// and says why.
func (c *acct) announce() {
	if c == nil {
		return
	}
	c.telling.Lock() // what is told last is how it is
	defer c.telling.Unlock()
	_, me, ok := c.ready()
	if !ok {
		return
	}
	hs := []string{}
	rows, err := c.a.st.db.Query(`SELECT handle FROM receives r JOIN shares s ON s.id=r.share_id ORDER BY s.created DESC LIMIT ?`, maxHandles)
	if err != nil {
		return
	}
	for rows.Next() {
		var h string
		_ = rows.Scan(&h)
		hs = append(hs, h)
	}
	rows.Close()
	c.mu.Lock()
	was := c.told
	c.mu.Unlock()
	if len(hs) == 0 && was == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	err = c.call(ctx, me, "PUT", "/v1/receives", map[string]any{"handles": hs}, nil)
	told := "connect"
	if isStatus(err, 404) || isStatus(err, 405) {
		told = "old" // a Connect server from before there were codes
	} else if err != nil {
		told = "offline"
	}
	c.mu.Lock()
	c.told = told
	c.mu.Unlock()
}

// reach says how a sender gets to this device: connect (from anywhere), address (at this
// server's own address, as in the code), offline or old (the Connect server doesn't
// lead here right now, or is too old for it).
func (a *App) reach() string {
	if _, _, ok := a.acct.ready(); !ok || a.acct.server() == "" {
		return "address"
	}
	a.acct.mu.Lock()
	defer a.acct.mu.Unlock()
	if a.acct.told == "" || !a.acct.tunneled {
		return "offline"
	}
	return a.acct.told
}
