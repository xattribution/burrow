package main

// The app in the browser. With BURROW_SERVE_CONNECT the pages people see here are the
// ones of the app on their computers (web/app), and these are the answers it needs beyond
// what the program on a computer gives it: docs/CONNECT.md section 7 and web/test/_API.md.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"burrow/internal/broker"
	"burrow/internal/direct"
	"burrow/internal/receive"
)

// showsApp: the browser gets the app and not Burrow's own page.
func (a *App) showsApp() bool { return a.hosted != nil && a.host.on() }

// ---- state ----

// saidTo has the pages of the user uid look again.
func (a *App) saidTo(uid int64) { a.acctOf(uid).said() }

type folderCount struct {
	at           time.Time
	files, bytes int64
}

// disks is the room on the disks that hold the shared folders, each counted once.
func (a *App) disks() (free, total int64) {
	a.diskMu.Lock()
	defer a.diskMu.Unlock()
	if time.Since(a.diskAt) < 30*time.Second {
		return a.diskFree, a.diskTotal
	}
	seen := map[[2]int64]bool{}
	for _, name := range a.idx.enabledRoots() {
		f, t, err := roomOn(a.idx.abs(name))
		k := [2]int64{int64(f >> 24), int64(t)}
		if err != nil || seen[k] {
			continue
		}
		seen[k] = true
		free, total = free+int64(f), total+int64(t)
	}
	a.diskAt, a.diskFree, a.diskTotal = time.Now(), free, total
	return
}

// countIn is how much u may read in a shared folder. Counting a large one takes a while
// and the pages ask every few seconds, so an answer is good for a minute.
func (a *App) countIn(u *User, root string) (files, bytes int64) {
	if a.st.get("initial_scan_done") != "1" {
		return 0, 0 // not all of it was seen yet, and half a number is a wrong one
	}
	key := fmt.Sprintf("%d %s", u.ID, root)
	if v, ok := a.counts.Load(key); ok && time.Since(v.(folderCount).at) < time.Minute {
		return v.(folderCount).files, v.(folderCount).bytes
	}
	cond, args := u.scope("path", permRead)
	_ = a.st.db.QueryRow(`SELECT count(*), coalesce(sum(size),0) FROM files WHERE is_dir=0 AND path >= ? AND path < ? AND `+cond, append([]any{root + "/", root + "0"}, args...)...).Scan(&files, &bytes)
	a.counts.Store(key, folderCount{time.Now(), files, bytes})
	return
}

// hostState adds to the state what only a server that shows the app knows.
func (s *appServer) hostState(u *User, out map[string]any, devices []map[string]any) {
	a := s.a
	for _, d := range devices {
		if free, total := a.disks(); d["this"] == true && total > 0 && (s.c.uid == 0 || u.Admin) {
			d["free"], d["total"] = free, total
		}
	}
	if s.c.uid == 0 {
		return
	}
	fs := []sharedFolder{}
	for _, name := range a.idx.enabledRoots() {
		if !u.canReach(name, permRead) {
			continue
		}
		f := sharedFolder{Name: name}
		abs := a.idx.abs(name)
		if fi, err := os.Stat(abs); err == nil && fi.IsDir() {
			f.OK = true
		}
		if u.Admin {
			f.Path = abs
		}
		f.Files, f.Bytes = a.countIn(u, name)
		fs = append(fs, f)
	}
	slices.SortFunc(fs, func(x, y sharedFolder) int { return strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name)) })
	var favs int // how much room they need, before they are read
	_ = a.st.db.QueryRow(`SELECT count(*) FROM favs WHERE user_id=?`, u.ID).Scan(&favs)
	host := map[string]any{"favorites": favs, "user": u.Name, "admin": u.Admin, "link_hours": a.currentSettings(u).DefaultExpiryHours, "folders": fs, "ways": a.with.on()}
	if a.ai != nil {
		ai := a.ai.state(u) // which of the two servers is on, and how much waits for this person
		ai["asks"], ai["agents"] = a.ai.requests(u.ID), a.ai.waiting(u)
		host["ai"] = ai
	}
	if a.tail != nil && u.Admin {
		host["tailscale"] = true // there is a page for it
		if e := a.tail.ends(); e != nil {
			host["tailscale_ends"] = e
		}
	}
	out["host"] = host
	out["moving"] = s.moving(u)
}

// moving is how many transfers of this person run right now.
func (s *appServer) moving(u *User) (n int) {
	for _, j := range s.c.copies.snapshot(u, "") {
		if j.Ended == 0 {
			n++
		}
	}
	a, mine := s.a, map[string]bool{}
	for _, id := range a.strs(`SELECT id FROM shares WHERE mode IN ('receive','drop') AND (owner_id=? OR ?)`, u.ID, u.Admin) {
		mine[id] = true
	}
	a.rx.live.mu.Lock()
	for k, t := range a.rx.live.m {
		if share, _, _ := strings.Cut(k, "/"); mine[share] && slices.Contains([]string{"looking", "sending", "waiting", "paused"}, t.shown().State) {
			n++
		}
	}
	a.rx.live.mu.Unlock()
	for _, scope := range a.strs(`SELECT scope FROM sends WHERE done=0 AND files>0 AND updated>? AND scope LIKE 's/%' AND note NOT LIKE '%"ended":true%'`, now()-60) {
		if mine[strings.TrimPrefix(scope, "s/")] {
			n++
		}
	}
	return n
}

func (a *App) strs(q string, args ...any) (out []string) {
	rows, err := a.st.db.Query(q, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	for rows.Next() {
		var s string
		if rows.Scan(&s) == nil {
			out = append(out, s)
		}
	}
	return out
}

// dropViews are the file drops as the app shows links that take files, with what is
// arriving through each. Their senders use the page only, so nobody can pause them here.
func (a *App) dropViews(r *http.Request) ([]receiveView, error) {
	all, err := a.sharesOf(r, userOf(r), "", false, `s.mode='drop'`)
	if err != nil {
		return nil, err
	}
	out := []receiveView{}
	for _, s := range all {
		sends, err := a.shareSends(s.ID)
		if err != nil {
			return nil, err
		}
		v := receiveView{Share: s, Transfers: []transfer{}}
		for _, x := range sends {
			t := transfer{ID: x.id, Started: x.Created, Updated: x.Updated, Saved: []string{}}
			t.State, t.Files, t.Bytes, t.FilesDone, t.BytesDone, t.Failed, t.Speed = x.State, int(x.Files), x.Bytes, int(x.GotFiles), x.GotBytes, int(x.Skipped), x.Rate
			switch {
			case x.State == "stopped" && x.Ended:
				t.State = "left"
				t.Failed = int(max(x.Files-x.GotFiles, 0))
			case x.State == "stopped" && now()-x.Updated < int64(uploadKeep/time.Second):
				t.State = "waiting"
			}
			if t.State != "sending" {
				t.Speed = 0
			} else if t.Speed > 0 {
				t.Left = max(t.Bytes-t.BytesDone, 0)/t.Speed + 1
			}
			// the names they have here, which is another one when theirs was taken
			from := 1
			if s.Sort == "day" {
				from = len("2006-01-02/") + 1
			}
			t.Saved = append(t.Saved, a.strs(`SELECT DISTINCT substr(n,1,instr(n||'/','/')-1) FROM (SELECT substr(saved,?) n FROM send_files WHERE send=? AND done=1) LIMIT ?`, from, x.id, rxNames)...)
			v.Received += int(x.GotFiles)
			v.ReceivedBytes += x.GotBytes
			v.Transfers = append(v.Transfers, t)
		}
		ts, err := a.transfersOf(s.ID) // with the sending program
		if err != nil {
			return nil, err
		}
		for _, t := range ts {
			v.Received += t.FilesDone
			v.ReceivedBytes += t.BytesDone
		}
		v.Transfers = append(v.Transfers, ts...)
		out = append(out, v)
	}
	return out, nil
}

// ---- settings only this server has ----

type hostSettings struct {
	Google     string `json:"google"` // the address linked, "Linked" when it isn't known, or ""
	Apple      string `json:"apple"`
	Stun       string `json:"stun,omitempty"` // own, helper or off; admins
	StunHelper string `json:"stun_helper,omitempty"`
	StunOK     bool   `json:"stun_ok,omitempty"`
	StunNote   string `json:"stun_note,omitempty"`

	Tailscale *tailView `json:"tailscale,omitempty"` // admins, where the build has it
}

func (a *App) linkedAs(u *User) (google, apple string) {
	for _, l := range a.linksOf(u) {
		as := l.Email
		if as == "" {
			as = "Linked"
		}
		to := &apple
		if l.ID == "google" {
			to = &google
		}
		if *to != "" {
			as = *to + ", " + as
		}
		*to = as
	}
	return
}

func (a *App) hostSettingsOf(u *User) *hostSettings {
	if !a.showsApp() {
		return nil
	}
	out := &hostSettings{}
	out.Google, out.Apple = a.linkedAs(u)
	if u.Admin {
		out.Stun, out.StunHelper = a.host.stun.how()
		out.StunOK, out.StunNote = a.host.stun.works()
		out.Tailscale = a.tail.view(nil)
	}
	return out
}

// ---- finding a direct way ----

// stunner is the part of the Connect server that tells a device how its connection looks
// from outside: this server's own UDP port, a helper elsewhere that the admin named, or
// nothing.
type stunner struct {
	a     *App
	mu    sync.Mutex
	stop0 context.CancelFunc
	port  string // where the own one listens, "" when it doesn't
	seen  time.Time
	err   string // of the helper, or of the port
	ok    bool   // the helper answered
}

func newStunner(a *App) *stunner { return &stunner{a: a} }

const stunPort = ":3478"

func (s *stunner) how() (how, helper string) {
	how, helper = s.a.st.get("stun"), s.a.st.get("stun_helper")
	if helper == "" {
		helper = env("BURROW_CONNECT_STUN", "")
	}
	if how == "" {
		how = "own"
		if env("BURROW_CONNECT_STUN_ADDR", "") == "off" {
			how = "off"
		}
		if helper != "" {
			how = "helper"
		}
	}
	return
}

func stunHelpers(s string) []string {
	return strings.FieldsFunc(s, func(c rune) bool { return c == ',' || c == ' ' })
}

func (a *App) checkStun(how, helper *string) error {
	if how != nil && !slices.Contains([]string{"own", "helper", "off"}, *how) {
		return errors.New("choose own, helper or off")
	}
	if helper != nil {
		for _, x := range stunHelpers(*helper) {
			if h, p, err := net.SplitHostPort(x); err != nil || h == "" || atoiDef(p, 0) < 1 || atoiDef(p, 0) > 65535 {
				return errors.New("type the helper as a name and a port, like stun.example.com:3478")
			}
		}
	}
	return nil
}

func (a *App) setStun(how, helper *string) {
	if !a.showsApp() || how == nil && helper == nil {
		return
	}
	if helper != nil {
		a.st.set("stun_helper", strings.TrimSpace(*helper))
	}
	if how != nil {
		a.st.set("stun", *how)
	}
	a.host.stun.apply()
}

// apply opens or closes the port as the settings say. Everything works without it, only
// through this server and not directly.
func (s *stunner) apply() {
	s.stop()
	how, _ := s.how()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.err, s.ok = "", false
	if how != "own" {
		return
	}
	at := env("BURROW_CONNECT_STUN_ADDR", stunPort)
	c, err := net.ListenPacket("udp", at)
	if err != nil {
		log.Printf("connect: UDP %s can't be used, so no device is told how to connect directly: %v", at, err)
		s.err = "The port " + strings.TrimPrefix(at, ":") + " can't be used here."
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.stop0 = cancel
	_, s.port, _ = net.SplitHostPort(c.LocalAddr().String())
	go func() { _ = broker.ServeSTUN(ctx, c, s.asked) }()
}

func (s *stunner) stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stop0 != nil {
		s.stop0()
	}
	s.stop0, s.port = nil, ""
}

// asked notes a question that can only have come from outside: the proof that the port is
// open there.
func (s *stunner) asked(from netip.Addr) {
	if from.IsPrivate() || from.IsLoopback() || from.IsLinkLocalUnicast() || !from.IsGlobalUnicast() || slices.Contains(direct.HostAddrs(), from) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seen = time.Now()
}

// servers is what devices and senders are told to ask.
func (s *stunner) servers() []string {
	how, helper := s.how()
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case how == "helper":
		return stunHelpers(helper)
	case how == "own" && s.port != "" && !s.a.tail.only(s.a.host.url): // the machine in Tailscale has no such port
		host, _, err := net.SplitHostPort(s.a.host.host)
		if err != nil {
			host = s.a.host.host
		}
		return []string{net.JoinHostPort(host, s.port)}
	}
	return nil
}

func (s *stunner) works() (bool, string) {
	how, _ := s.how()
	s.mu.Lock()
	defer s.mu.Unlock()
	if how == "own" {
		return time.Since(s.seen) < 30*24*time.Hour, s.err
	}
	return s.ok, s.err
}

// stunServers is who tells a socket of this Burrow its public address.
func (a *App) stunServers() []string {
	if a.hosted == nil {
		return a.acct.stunServers()
	}
	if !a.host.on() {
		return nil
	}
	return a.host.stun.servers()
}

// apiStunCheck asks the helper once. Whether the own port is open to the outside only
// someone outside can find out, so that answer is what was seen so far.
func (a *App) apiStunCheck(w http.ResponseWriter, r *http.Request) {
	s := a.host.stun
	if how, _ := s.how(); how == "helper" {
		ok := false
		sock, err := direct.Open(false)
		if err == nil {
			_, ok = sock.Addrs(r.Context(), s.servers())
			sock.Close()
		}
		s.mu.Lock()
		if s.ok, s.err = ok, ""; !ok {
			s.err = "It didn't answer."
		}
		s.mu.Unlock()
	}
	ok, note := s.works()
	writeJSON(w, map[string]any{"stun_ok": ok, "stun_note": note})
}

// ---- another folder for a link that takes files ----

// badFolder is why files can't go where someone wants them.
type badFolder struct{ error }

func (b badFolder) Unwrap() error { return b.error }

// redirectShare sends what comes from now on to another folder. A file that is halfway
// goes along and carries on; one on another disk starts over there. What arrived stays,
// unless move says otherwise.
func (a *App) redirectShare(u *User, s Share, to string, move bool) error {
	rel, err := a.newReceive(u, to)
	if err == nil && s.OwnerID != u.ID { // links work with their owner's rights
		if o := a.shareOwner(s); o == nil {
			err = errNoWrite
		} else {
			_, err = a.newReceive(o, to)
		}
	}
	if err != nil {
		return badFolder{err}
	}
	if s.InLibrary && rel == s.Path {
		if move {
			a.moveArrived(u, s, rel)
		}
		return nil
	}
	abs, _, err := a.resolve(rel)
	if err != nil {
		return badFolder{err}
	}
	if s.Mode == "drop" {
		return a.redirectDrop(u, s, rel, abs, move)
	}
	old, _, olderr := a.resolve(s.Path)
	a.rx.fill.Lock() // nothing is opened meanwhile
	defer a.rx.fill.Unlock()
	if _, err := a.st.exec(`UPDATE shares SET path=? WHERE id=?`, rel, s.ID); err != nil {
		return err
	}
	_, _ = a.st.exec(`DELETE FROM receive_tops WHERE share_id=?`, s.ID)
	if olderr != nil { // it is gone, and what was in it too
		return nil
	}
	_, _ = a.st.exec(`UPDATE receive_files SET dir=? WHERE share_id=? AND done=1 AND dir=''`, s.Path, s.ID)
	x := &rxLink{a: a, s: s, abs: old}
	parts, ids := x.unfinished()
	for i, name := range parts {
		st, release := a.rx.file(ids[i])
		st.mu.Lock()
		if os.Rename(filepath.Join(old, name), filepath.Join(abs, name)) != nil {
			_ = os.Remove(filepath.Join(old, name))
			_, _ = a.st.exec(`DELETE FROM receive_units WHERE file=?`, ids[i])
		}
		st.mu.Unlock()
		release()
	}
	if move {
		a.moveArrived(u, s, rel)
	}
	return nil
}

func (a *App) redirectDrop(u *User, s Share, rel, abs string, move bool) error {
	old, scope := a.uploadDir(s), "s/"+s.ID
	if _, err := a.st.exec(`UPDATE shares SET path=?, in_library=1 WHERE id=?`, rel, s.ID); err != nil {
		return err
	}
	removeRxParts(old, s.ID, func(string, time.Time) bool { return true }) // the sending program starts those again
	_, _ = a.st.exec(`DELETE FROM receive_units WHERE file IN (SELECT id FROM receive_files WHERE share_id=? AND done=0)`, s.ID)
	_, _ = a.st.exec(`DELETE FROM receive_tops WHERE share_id=?`, s.ID)
	_, _ = a.st.exec(`UPDATE receive_files SET dir=? WHERE share_id=? AND done=1 AND dir=''`, s.Path, s.ID)
	was := s.Path
	if !s.InLibrary {
		was = old
	}
	_, _ = a.st.exec(`UPDATE send_files SET dir=? WHERE scope=? AND done=1 AND dir=''`, was, scope)
	_, _ = a.st.exec(`UPDATE sends SET root=? WHERE scope=?`, abs, scope)
	d := &sendDest{root: old}
	for _, id := range a.strs(`SELECT id FROM send_files WHERE scope=? AND done=0 AND got>0`, scope) {
		if os.Rename(d.part(id), filepath.Join(abs, partName(id))) != nil {
			a.resetSendFile(d, id)
		}
	}
	if move {
		a.moveArrived(u, s, rel)
	}
	return nil
}

// arrivedIn is the folder dir, which is a path in the library, or on the disk for what came
// to a drop folder outside of it.
func (a *App) arrivedIn(dir string) string {
	if filepath.IsAbs(dir) {
		return dir
	}
	abs, _, err := a.resolve(dir)
	if err != nil {
		return filepath.Join(a.cfg.StateDir, "gone")
	}
	return abs
}

// moveArrived brings along what a link has brought into the folders it led to before, never
// over something that is there.
func (a *App) moveArrived(u *User, s Share, to string) {
	table, name, key, id := "receive_files", "target", "share_id", s.ID
	if s.Mode == "drop" {
		table, name, key, id = "send_files", "saved", "scope", "s/"+s.ID
	}
	for _, dir := range a.strs(`SELECT DISTINCT dir FROM `+table+` WHERE `+key+`=? AND done=1 AND dir<>''`, id) {
		if filepath.IsAbs(dir) {
			continue // not a place one can move from here
		}
		tops := map[string]bool{}
		for _, p := range a.strs(`SELECT `+name+` FROM `+table+` WHERE `+key+`=? AND done=1 AND dir=?`, id, dir) {
			top, _, _ := strings.Cut(p, "/")
			if top == "" || tops[top] {
				continue
			}
			tops[top] = true
			if _, _, err := a.moveJob(u, path.Join(dir, top), path.Join(to, top)); err == nil {
				_, _ = a.st.exec(`UPDATE `+table+` SET dir='' WHERE `+key+`=? AND done=1 AND dir=? AND (`+name+`=? OR (`+name+`>=? AND `+name+`<?))`, id, dir, top, top+"/", top+"0")
			}
		}
	}
}

// unfinished lists the hidden names of this link's large files that are halfway. Small ones
// belong to the request that brings them.
func (x *rxLink) unfinished() (names []string, ids []int64) {
	rows, err := x.a.st.db.Query(`SELECT id,path,key,size,mtime FROM receive_files WHERE share_id=? AND done=0 AND size>?`, x.s.ID, receive.Unit)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var f receive.File
		var id int64
		if rows.Scan(&id, &f.Path, &f.Key, &f.Size, &f.Mtime) == nil {
			names, ids = append(names, rxPart(x.s.ID, f)), append(ids, id)
		}
	}
	return
}
