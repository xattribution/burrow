package broker

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"sync"
	"time"

	"burrow/internal/account"
	"burrow/internal/edge"
)

// The device list as the server sees it: it stores entries, checks each against the
// chain, and uses the result to decide who may call what. Devices check everything
// again themselves.

// rosterCache keeps verified lists, so a request doesn't verify a whole chain.
type rosterCache struct {
	mu sync.Mutex
	m  map[string]*account.Roster
	n  int // entries held in all
	// gen counts changes. A list read from the database is only kept if nothing
	// changed meanwhile, so an old one can't be cached over a newer one.
	gen int
}

const rosterCacheEntries = 50000

func (c *rosterCache) get(id string) (*account.Roster, int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.m[id], c.gen
}

func (c *rosterCache) fill(id string, r *account.Roster, gen int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gen == gen {
		c.set(id, r)
	}
}

// put records a change. r is nil when the account is gone.
func (c *rosterCache) put(id string, r *account.Roster) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gen++
	c.set(id, r)
}

func (c *rosterCache) set(id string, r *account.Roster) {
	if old := c.m[id]; old != nil {
		c.n -= len(old.Entries)
		delete(c.m, id)
	}
	if r == nil {
		return
	}
	if c.m == nil {
		c.m = map[string]*account.Roster{}
	}
	c.m[id] = r
	c.n += len(r.Entries)
	for k, v := range c.m { // any other will do: it is only a cache
		if c.n <= rosterCacheEntries {
			break
		}
		if k != id {
			c.n -= len(v.Entries)
			delete(c.m, k)
		}
	}
}

// roster returns an account's verified list, or nil before its first entry.
func (s *Server) roster(id string) (*account.Roster, error) {
	r, gen := s.rosters.get(id)
	if r != nil {
		return r, nil
	}
	es, err := s.st.entries(id)
	if err != nil || len(es) == 0 {
		return nil, err
	}
	if r, err = account.Verify(id, es); err != nil {
		return nil, err
	}
	s.rosters.fill(id, r, gen)
	return r, nil
}

type rosterReply struct {
	Account string          `json:"account"`
	Entries []account.Entry `json:"entries"`
}

func (s *Server) getRoster(c *call) error {
	after := 0
	if q := c.r.URL.Query().Get("after"); q != "" {
		if json.Unmarshal([]byte(q), &after) != nil || after < 0 {
			return errBad
		}
	}
	return c.json(reply(c.dev.Account, c.roster, after))
}

func reply(id string, r *account.Roster, after int) rosterReply {
	out := rosterReply{Account: id, Entries: []account.Entry{}}
	if r != nil && after < len(r.Entries) {
		out.Entries = r.Entries[after:]
	}
	return out
}

// getInvite gives the list to whoever holds a join code, so their device can sign itself on.
func (s *Server) getInvite(w http.ResponseWriter, r *http.Request) error {
	gone := fail(404, "bad_invite", "That join code was already used, has expired or belongs to another server.")
	h, err := s.header(r)
	if err != nil {
		return err
	}
	id := r.URL.Query().Get("account")
	ro, err := s.roster(id)
	if err != nil {
		return err
	}
	if ro == nil {
		return gone
	}
	if err := s.active(id, h.ID); err != nil {
		return err
	}
	inv, ok := ro.Invites[h.ID]
	if !ok || inv.Expires < s.unix() {
		return gone
	}
	if err := s.checkSigned(h, inv.Public, r, nil, false); err != nil {
		return err
	}
	writeJSON(w, 200, reply(id, ro, 0))
	return nil
}

// facts is the part of an entry the server acts on. account.Extend checks all of it.
type facts struct {
	Seq     int             `json:"seq"`
	Prev    string          `json:"prev"`
	TS      int64           `json:"ts"`
	Op      account.Op      `json:"op"`
	By      string          `json:"by"`
	Device  *account.Member `json:"device"`
	Targets []string        `json:"targets"`
}

const entrySkew = 5 * time.Minute

var errClock = fail(400, "clock", "This device's clock is wrong. Set the time and try again.")

var errBehind = fail(409, "behind", "Another device changed the device list first.")

func (s *Server) postRoster(w http.ResponseWriter, r *http.Request) error {
	h, err := s.header(r)
	if err != nil {
		return err
	}
	body, err := readBody(w, r, entryBody)
	if err != nil {
		return err
	}
	var in struct {
		Account string        `json:"account"`
		Entry   account.Entry `json:"entry"`
	}
	var f facts
	if parse(body, &in) != nil || parse(in.Entry.Body, &f) != nil {
		return errBad
	}

	dev, err := s.st.device(h.ID)
	if err != nil {
		return err
	}
	var pub account.Public
	introduces := f.Op == account.OpAdd && f.Device != nil && f.Device.ID() == h.ID
	switch {
	case dev != nil:
		pub = dev.Public
	case introduces && f.Device.Valid() == nil:
		pub = f.Device.Public
	default:
		return fail(401, "unknown_device", "This device isn't signed in.")
	}
	if err := s.checkSigned(h, pub, r, body, false); err != nil {
		return err
	}
	if !s.deviceLimit.allow(h.ID) {
		return errSlow
	}
	// The time decides whether a join code still works, so the server doesn't let
	// anyone write a convenient one.
	if d := s.unix() - f.TS; d > int64(entrySkew/time.Second) || -d > int64(entrySkew/time.Second) {
		return errClock
	}

	mu := s.lock(in.Account)
	mu.Lock()
	defer mu.Unlock()
	cur, err := s.roster(in.Account)
	if err != nil {
		return err
	}
	viaInvite := false
	if introduces && cur != nil {
		_, viaInvite = cur.Invites[f.By]
	}
	// Someone holding a join code needs no sign-in: the entry is signed by the code.
	// Everyone else acts on the account they signed in to.
	if !viaInvite && (dev == nil || dev.Account != in.Account) {
		return fail(403, "other_account", "This device isn't signed in to that account.")
	}
	if err := s.active(in.Account, h.ID); err != nil {
		return err
	}
	own := ""
	if s.cfg.People != nil {
		if own, err = s.hostDevice(in.Account); err != nil {
			return err
		}
		if cur == nil && h.ID != own { // it would be a list without the one device that can always let others in
			return fail(503, "not_ready", "The NAS is still setting up this account. Try again in a minute.")
		}
		if f.Op == account.OpRemove && slices.Contains(f.Targets, own) {
			return errOwnDevice
		}
	}
	on := cur != nil && cur.Has(h.ID)
	if !on && !introduces && !(f.Op == account.OpStart && f.By == h.ID) {
		return errPending
	}
	if on && f.By != h.ID {
		return fail(403, "not_yours", "A device can only send changes it signed itself.")
	}
	if dev != nil && dev.Account == in.Account && dev.Removed > 0 {
		return errRemoved
	}
	if viaInvite && dev != nil && dev.Account != in.Account {
		if err := s.leaves(dev); err != nil {
			return err
		}
	}

	seq := 0
	if cur != nil {
		seq, _ = cur.Head()
	}
	if f.Seq <= seq {
		return errBehind
	}
	var next *account.Roster
	if cur == nil {
		next, err = account.Verify(in.Account, []account.Entry{in.Entry})
	} else {
		if _, head := cur.Head(); f.Prev != head {
			return errBehind
		}
		limit := in.Account
		if h.ID == own { // a device that keeps changing the list mustn't keep the NAS from removing it
			limit = "own " + limit
		}
		if !s.rosterLimit.allow(limit) {
			return errSlow
		}
		next, err = cur.Extend([]account.Entry{in.Entry})
	}
	if err != nil {
		return fail(400, "bad_entry", "The change to the device list was refused: "+err.Error())
	}
	if err := s.fits(next, h.ID == own); err != nil {
		return err
	}

	if f.Op == account.OpAdd {
		id := f.Device.ID()
		d, err := s.st.device(id)
		if err != nil {
			return err
		}
		if !viaInvite && (d == nil || d.Account != in.Account) {
			return fail(409, "not_signed_in", "That device hasn't signed in to this account.")
		}
	}
	err = s.st.tx(func(t *sqlTx) error {
		if _, err := t.Exec(`INSERT INTO entries(account,seq,body,sig) VALUES(?,?,?,?)`, in.Account, seq+1, in.Entry.Body, in.Entry.Sig); err != nil {
			return err
		}
		switch f.Op {
		case account.OpAdd:
			return s.putDevice(t, in.Account, f.Device.Public, f.Device.Kind, 0)
		case account.OpRemove:
			if err := s.removed(t, in.Account, f.Targets); err != nil {
				return err
			}
			if !next.HasManager() { // nobody is left to answer: whoever asks finds out at once
				if _, err := t.Exec(`DELETE FROM joins WHERE account=?`, in.Account); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.rosters.put(in.Account, next)
	for _, id := range f.Targets {
		s.cutOff(in.Account, id)
	}
	s.hub.fire(in.Account, "roster")
	writeJSON(w, 200, map[string]int{"seq": seq + 1})
	return nil
}

// fits refuses a list that has grown too long. With People the program's own device can go
// on a while longer, so it can always take off whoever filled the list.
func (s *Server) fits(r *account.Roster, own bool) error {
	entries, bytes, msg := account.MaxEntries, s.cfg.Limits.RosterBytes, "This account's device list has grown too long. Start over with a new one."
	if s.cfg.People != nil {
		msg = "This account's device list has grown too long. An admin can begin a new one by resetting the password on the NAS."
		if !own {
			entries, bytes = entries*9/10, bytes*3/4
		}
	}
	for _, e := range r.Entries {
		bytes -= int64(len(e.Body) + len(e.Sig))
	}
	if bytes < 0 || len(r.Entries) > entries {
		return fail(413, "roster_full", msg)
	}
	return nil
}

// leaves refuses to move a device that is still on another account's list.
func (s *Server) leaves(d *device) error {
	r, err := s.roster(d.Account)
	if err != nil {
		return err
	}
	if r != nil && r.Has(d.ID) {
		return fail(409, "other_account", "This device is still on another account. Sign it out there first.")
	}
	return nil
}

// removed notes that devices are no longer on the account's list.
func (s *Server) removed(t *sqlTx, acct string, ids []string) error {
	for _, id := range ids {
		if _, err := t.Exec(`UPDATE devices SET removed=?, sealed=NULL, epoch=0 WHERE id=? AND account=?`, s.unix(), id, acct); err != nil {
			return err
		}
		if _, err := t.Exec(`DELETE FROM joins WHERE device=?`, id); err != nil {
			return err
		}
	}
	return nil
}

// putDevice stores a device under an account. signedIn is 0 when it came by join code.
func (s *Server) putDevice(t *sqlTx, acct string, pub account.Public, kind string, signedIn int64) error {
	b, _ := json.Marshal(pub)
	host := randFrom("abcdefghijklmnopqrstuvwxyz234567", 16)
	if s.cfg.LinksDomain != "" {
		host += "." + s.cfg.LinksDomain
	}
	now := s.unix()
	_, err := t.Exec(`INSERT INTO devices(id,account,kind,public,created,signed_in,last_seen,host) VALUES(?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET kind=excluded.kind, signed_in=max(signed_in*(account=excluded.account),excluded.signed_in),
		host=CASE WHEN account=excluded.account THEN host ELSE excluded.host END,
		sealed=CASE WHEN account=excluded.account THEN sealed END, account=excluded.account, removed=0`,
		pub.ID(), acct, kind, string(b), now, signedIn, now, host)
	return err
}

// cutOff ends what a removed device has open.
func (s *Server) cutOff(acct, id string) {
	s.tunnels.close(id)
	s.relays.end(id, acct)
	s.hub.closeDevice(acct, id)
}

func (s *Server) resetRoster(c *call) error {
	if s.cfg.People != nil { // it is always there to approve, also after it was off for a while
		return fail(409, "still_used", "Approve this device on your NAS.")
	}
	if !s.recent(c.dev) {
		return errAgain
	}
	var in struct {
		Entry account.Entry `json:"entry"`
	}
	var f facts
	if c.read(&in) != nil || parse(in.Entry.Body, &f) != nil {
		return errBad
	}
	id := c.dev.Account
	next, err := account.Verify(id, []account.Entry{in.Entry})
	if err != nil {
		return fail(400, "bad_entry", "The new device list was refused: "+err.Error())
	}
	if f.By != c.id {
		return fail(400, "bad_entry", "The new device list has to start with this device.")
	}
	mu := s.lock(id)
	mu.Lock()
	defer mu.Unlock()
	now := s.unix()
	devs, err := s.st.devices(id)
	if err != nil {
		return err
	}
	if devs[c.id] == nil {
		return fail(401, "unknown_device", "This device isn't signed in.")
	}
	// Starting over is for someone who lost every device that could let them in. While one
	// is still around, a sign-in alone (which a person can be tricked into) must not cut it
	// off. A NAS can't approve anyone, so it doesn't stand in the way.
	if old, err := s.roster(id); err != nil {
		return err
	} else if old != nil && !old.Has(c.id) {
		for other, d := range devs {
			if s.cfg.Quiet > 0 && old.Devices[other].Manager && (s.online(other) || s.lastSeen(d) > now-int64(s.cfg.Quiet/time.Second)) {
				return fail(409, "still_used", "Another computer or phone on this account was on in the last day. Approve this device there. If you no longer have it, delete the account on the website and sign up again; no files are lost.")
			}
		}
	}
	err = s.st.tx(func(t *sqlTx) error {
		for _, q := range []struct {
			sql  string
			args []any
		}{
			{`DELETE FROM entries WHERE account=?`, []any{id}},
			{`DELETE FROM joins WHERE account=?`, []any{id}},
			{`INSERT INTO entries(account,seq,body,sig) VALUES(?,1,?,?)`, []any{id, in.Entry.Body, in.Entry.Sig}},
			{`UPDATE devices SET sealed=NULL, epoch=0 WHERE account=?`, []any{id}},
			{`UPDATE devices SET removed=? WHERE account=? AND id<>? AND removed=0`, []any{now, id, c.id}},
		} {
			if _, err := t.Exec(q.sql, q.args...); err != nil {
				return err
			}
		}
		return s.putDevice(t, id, f.Device.Public, f.Device.Kind, 0)
	})
	if err != nil {
		return err
	}
	s.rosters.put(id, next)
	s.hub.fire(id, "roster")
	for other := range devs {
		if other != c.id {
			s.cutOff(id, other)
		}
	}
	return c.json(map[string]int{"seq": 1})
}

const recentSignin = 10 * time.Minute

func (s *Server) recent(d *device) bool {
	return d.SignedIn > 0 && s.unix()-d.SignedIn <= int64(recentSignin/time.Second)
}

// ---- joins ----

const joinTTL = 10 * time.Minute

type joinInfo struct {
	ID        string         `json:"id"`
	Device    account.Public `json:"device"`
	Kind      string         `json:"kind"`
	Commit    []byte         `json:"commit"`
	Created   int64          `json:"created"`
	Expires   int64          `json:"expires"`
	IP        string         `json:"ip"`
	Challenge []byte         `json:"challenge"`
	Reveal    []byte         `json:"reveal"`
}

const joinQuery = `SELECT j.id,d.public,d.kind,j.hash,j.created,j.expires,j.ip,j.challenge,j.reveal FROM joins j JOIN devices d ON d.id=j.device WHERE `

func (s *Server) joins(where string, args ...any) ([]joinInfo, error) {
	rows, err := s.st.db.Query(joinQuery+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []joinInfo{}
	for rows.Next() {
		var j joinInfo
		var pub string
		if err := rows.Scan(&j.ID, &pub, &j.Kind, &j.Commit, &j.Created, &j.Expires, &j.IP, &j.Challenge, &j.Reveal); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(pub), &j.Device); err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

func (s *Server) postJoin(c *call) error {
	var in struct {
		Commit []byte `json:"commit"`
	}
	if c.read(&in) != nil || len(in.Commit) != 32 {
		return errBad
	}
	if c.roster == nil || len(c.roster.Devices) == 0 {
		return fail(409, "no_devices", "This account has no devices yet, so there is nobody to approve this one.")
	}
	if !c.roster.HasManager() {
		return fail(409, "no_manager", "None of the devices on this account can approve another one. Use the recovery code, or start over.")
	}
	if c.roster.Has(c.id) {
		return fail(409, "already_on_list", "This device is already on the account.")
	}
	if !s.joinLimit.allow(c.id) || !s.joinLimit.allow("account "+c.dev.Account) {
		return errSlow
	}
	now := s.unix()
	id := randToken(16)
	exp := now + int64(joinTTL/time.Second)
	err := s.st.tx(func(t *sqlTx) error {
		// asking again replaces the earlier request, and with it any half-done exchange
		if _, err := t.Exec(`DELETE FROM joins WHERE device=? OR expires<?`, c.id, now); err != nil {
			return err
		}
		_, err := t.Exec(`INSERT INTO joins(id,account,device,hash,created,expires,ip) VALUES(?,?,?,?,?,?,?)`, id, c.dev.Account, c.id, in.Commit, now, exp, c.ip())
		return err
	})
	if err != nil {
		return err
	}
	s.hub.fire(c.dev.Account, "joins")
	return c.json(map[string]any{"id": id, "expires": exp})
}

func (s *Server) getJoins(c *call) error {
	all, err := s.joins(`j.account=? AND j.expires>? ORDER BY j.created`, c.dev.Account, s.unix())
	if err != nil {
		return err
	}
	out := []joinInfo{}
	for _, j := range all {
		if !c.roster.Has(j.Device.ID()) { // already approved
			out = append(out, j)
		}
	}
	return c.json(out)
}

// join finds one the caller may see: its own, or any on the account for a manager.
func (s *Server) join(c *call) (*joinInfo, error) {
	js, err := s.joins(`j.id=? AND j.account=? AND j.expires>?`, c.r.PathValue("id"), c.dev.Account, s.unix())
	if err != nil {
		return nil, err
	}
	if len(js) == 0 || (js[0].Device.ID() != c.id && c.require(manager) != nil) {
		return nil, fail(404, "no_join", "That request to join has expired or was withdrawn.")
	}
	return &js[0], nil
}

func (s *Server) getJoin(c *call) error {
	j, err := s.join(c)
	if err != nil {
		return err
	}
	return c.json(j)
}

func readNonce(c *call) ([]byte, error) {
	var in struct {
		Nonce []byte `json:"nonce"`
	}
	if c.read(&in) != nil || len(in.Nonce) != account.NonceN {
		return nil, errBad
	}
	return in.Nonce, nil
}

func (s *Server) challengeJoin(c *call) error {
	n, err := readNonce(c)
	if err != nil {
		return err
	}
	if _, err := s.join(c); err != nil {
		return err
	}
	// one statement decides, so two devices opening the request can't both win
	done, err := s.st.exec(`UPDATE joins SET challenge=? WHERE id=? AND account=? AND challenge IS NULL`, n, c.r.PathValue("id"), c.dev.Account)
	if err != nil {
		return err
	}
	if done == 0 {
		return fail(409, "already_opened", "Another device is already approving this one.")
	}
	s.hub.fire(c.dev.Account, "joins")
	return s.getJoin(c)
}

func (s *Server) revealJoin(c *call) error {
	n, err := readNonce(c)
	if err != nil {
		return err
	}
	j, err := s.join(c)
	if err != nil {
		return err
	}
	if j.Device.ID() != c.id {
		return fail(403, "not_yours", "Only the device that asked can answer.")
	}
	if j.Challenge == nil {
		return fail(409, "no_challenge", "No device has opened this request yet.")
	}
	if !account.CheckCommit(j.Commit, j.Device, n) {
		return fail(400, "bad_reveal", "The answer doesn't match what this device committed to.")
	}
	done, err := s.st.exec(`UPDATE joins SET reveal=? WHERE id=? AND challenge IS NOT NULL AND reveal IS NULL`, n, j.ID)
	if err != nil {
		return err
	}
	if done == 0 {
		return fail(409, "already_revealed", "This request was already answered.")
	}
	s.hub.fire(c.dev.Account, "joins")
	return s.getJoin(c)
}

func (s *Server) deleteJoin(c *call) error {
	j, err := s.join(c)
	if err != nil {
		return err
	}
	if _, err := s.st.exec(`DELETE FROM joins WHERE id=?`, j.ID); err != nil {
		return err
	}
	s.hub.fire(c.dev.Account, "joins")
	return c.json(map[string]bool{"ok": true})
}

// ---- account, devices, presence ----

type planInfo struct {
	State string `json:"state"`
	Until int64  `json:"until"`
}

func (s *Server) getMe(c *call) error {
	a, err := s.st.account(c.dev.Account)
	if err != nil || a == nil {
		return errors.Join(err, errNoAccount(a))
	}
	name, provider, _, err := s.shown(a)
	if err != nil {
		return err
	}
	m, err := s.meter(a.ID)
	if err != nil {
		return err
	}
	host := c.dev.Host
	if s.cfg.LinksDomain == "" || c.dev.Blocked > 0 {
		host = ""
	}
	return c.json(map[string]any{
		"account": a.ID, "email": name, "provider": provider, "plan": s.plan(a),
		"relay": map[string]int64{"used": m.used(), "limit": s.cfg.Limits.MonthlyRelay}, "host": host, "cloudflare": edge.Behind(c.r),
	})
}

func errNoAccount(a *acct) error {
	if a == nil {
		return fail(401, "unknown_device", "This device isn't signed in.")
	}
	return nil
}

type deviceInfo struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"`
	Online     bool   `json:"online"`
	LastSeen   int64  `json:"last_seen"`
	Epoch      int    `json:"epoch"`
	Sealed     []byte `json:"sealed"`
	Cloudflare bool   `json:"cloudflare,omitempty"` // its tunnel leads through it
}

func (s *Server) online(id string) bool { return s.tunnels.get(id) != nil || s.hub.has(id) }

func (s *Server) lastSeen(d *device) int64 {
	s.seenMu.Lock()
	defer s.seenMu.Unlock()
	return max(d.LastSeen, s.seen[d.ID])
}

func (s *Server) deviceInfos(r *account.Roster) ([]deviceInfo, error) {
	out := []deviceInfo{}
	if r == nil {
		return out, nil
	}
	devs, err := s.st.devices(r.Account)
	if err != nil {
		return nil, err
	}
	for _, id := range r.IDs() {
		d := devs[id]
		if d == nil {
			continue
		}
		i := deviceInfo{ID: id, Kind: r.Devices[id].Kind, Online: s.online(id), LastSeen: s.lastSeen(d), Epoch: d.Epoch, Sealed: d.Sealed}
		if i.Online {
			i.LastSeen = s.unix()
		}
		if t := s.tunnels.get(id); t != nil {
			i.Cloudflare = t.cloudflare
		}
		out = append(out, i)
	}
	return out, nil
}

func (s *Server) getDevices(c *call) error {
	out, err := s.deviceInfos(c.roster)
	if err != nil {
		return err
	}
	return c.json(out)
}

func (s *Server) putPresence(c *call) error {
	var in struct {
		Epoch  int    `json:"epoch"`
		Sealed []byte `json:"sealed"`
	}
	if c.read(&in) != nil || in.Epoch < 1 || len(in.Sealed) == 0 {
		return errBad
	}
	if len(in.Sealed) > 16<<10 {
		return fail(413, "too_large", "That is too large.")
	}
	if in.Epoch != c.roster.Epoch {
		return fail(409, "behind", "The account key was replaced. Get the device list and try again.")
	}
	// the condition keeps a device removed a moment ago from writing after its removal
	if _, err := s.st.exec(`UPDATE devices SET epoch=?, sealed=? WHERE id=? AND removed=0`, in.Epoch, in.Sealed, c.id); err != nil {
		return err
	}
	s.hub.fire(c.dev.Account, "presence")
	return c.json(map[string]bool{"ok": true})
}
