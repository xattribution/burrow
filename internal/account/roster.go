package account

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"time"
)

// The roster is an account's device list: an append-only chain of signed entries.
// Each names the hash of the one before, so entries can't be dropped, reordered or
// swapped, and a device that has seen entry n only accepts longer versions of the
// same chain (Extend). Any device flagged Manager can add and remove devices. A NAS
// or an AI's machine normally isn't one.
//
// The account key is a random key all current devices share, for what the Connect
// server stores but shouldn't read: device names and addresses. Removing a device
// replaces it (a new epoch), sealed to each device that stays.

type Op string

const (
	OpStart   Op = "start"   // first device; signs itself in and names the recovery key
	OpAdd     Op = "add"     // a manager, an invite or the recovery key adds Device
	OpRemove  Op = "remove"  // a manager (or the device itself) removes Targets; new account key
	OpInvite  Op = "invite"  // a manager allows whoever holds a join code to add one device
	OpRecover Op = "recover" // a manager replaces the recovery key
	OpVoid    Op = "void"    // a manager cancels the invites in Targets (used by nobody, or expired)
)

const (
	MaxDevices   = 100
	MaxEntries   = 5000
	MaxEntrySize = 256 << 10
	InviteMax    = 7 * 24 * time.Hour
	signLabel    = "roster"
	keyContext   = "account key"
)

type Member struct {
	Public
	Kind    string `json:"kind"` // windows, mac, linux, nas, android, ios, web
	Manager bool   `json:"manager"`
}

type Invite struct {
	Public
	Manager bool  `json:"manager"` // may the device it adds be a manager
	Expires int64 `json:"expires"`
}

type body struct {
	V       int               `json:"v"`
	Account string            `json:"account"`
	Seq     int               `json:"seq"`
	Prev    string            `json:"prev"`
	TS      int64             `json:"ts"`
	Op      Op                `json:"op"`
	By      string            `json:"by"`
	Device  *Member           `json:"device,omitempty"`
	Targets []string          `json:"targets,omitempty"`
	Invite  *Invite           `json:"invite,omitempty"`
	Recover *Public           `json:"recovery,omitempty"`
	Proof   []byte            `json:"proof,omitempty"` // made with the new invite's or recovery key: see anchorMsg
	Epoch   int               `json:"epoch,omitempty"`
	Keys    map[string][]byte `json:"keys,omitempty"` // the account key of Epoch, sealed to each id
}

// Entry is a roster entry as stored and sent: the exact bytes that were signed.
type Entry struct {
	Body []byte `json:"body"`
	Sig  []byte `json:"sig"`
}

func (e Entry) Hash() string {
	h := sha256.New()
	h.Write([]byte("burrow-account-v1 entry\x00"))
	h.Write(e.Body)
	h.Write(e.Sig)
	return hex.EncodeToString(h.Sum(nil))
}

// Roster is a verified chain. Build one only with Verify, Extend or Start.
type Roster struct {
	Account  string
	Entries  []Entry
	Devices  map[string]Member
	Invites  map[string]Invite // open ones
	Recovery Public            // empty: there is none (it ended with its maker)
	Epoch    int
	head     string
	anchor   string // id of the first device
	ts       int64  // of the last entry
	recBy    string // the device that made the recovery key
	recShown bool   // it was made for the person to write down, not just to start the list
	keys     map[int]map[string][]byte
	removed  map[string]bool // ids that had a role and lost it: devices, used and ended codes
}

var (
	ErrRoster   = errors.New("the device list doesn't check out")
	ErrRollback = errors.New("the server sent a different or older device list than this device has seen")
	ErrNotIn    = errors.New("this device isn't on the account's device list")
	ErrManager  = errors.New("this device isn't allowed to manage devices")
)

func bad(seq int, why string) error { return fmt.Errorf("%w: entry %d: %s", ErrRoster, seq, why) }

func (r *Roster) Head() (seq int, hash string) { return len(r.Entries), r.head }

// Root names the chain by its first entry. Every device of an account agrees on it.
func (r *Roster) Root() string {
	if len(r.Entries) == 0 {
		return ""
	}
	return r.Entries[0].Hash()
}

// HasRecovery: there is a recovery key. RecoveryBy is the device that made it.
func (r *Roster) HasRecovery() bool  { return len(r.Recovery.Sign) > 0 }
func (r *Roster) RecoveryBy() string { return r.recBy }

// HasCode: someone was given a recovery code for this list. (The key a list starts with
// is never shown to anyone.)
func (r *Roster) HasCode() bool { return r.HasRecovery() && r.recShown }

// Contains reports whether entry seq of the list has this hash.
func (r *Roster) Contains(seq int, hash string) bool {
	return seq >= 1 && seq <= len(r.Entries) && r.Entries[seq-1].Hash() == hash
}

// HasManager: some device can approve, invite and remove others.
func (r *Roster) HasManager() bool {
	for _, m := range r.Devices {
		if m.Manager {
			return true
		}
	}
	return false
}

func (r *Roster) Has(id string) bool     { _, ok := r.Devices[id]; return ok }
func (r *Roster) Removed(id string) bool { return r.removed[id] }

func (r *Roster) IDs() []string {
	out := make([]string, 0, len(r.Devices))
	for id := range r.Devices {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// anchorMsg is what a recovery key and an invite sign when they are made: which
// account, and the exact place on its list. Someone holding only a code has never
// seen the real list, and the server knows the code's public key, so it could show
// them a list of its own making, or (with a removed device's help) one that leaves
// out that device's removal. It can't make this signature for another place.
func anchorMsg(account, first string, seq int, prev string) []byte {
	return fmt.Appendf(nil, "%s %s %d %s", account, first, seq, prev)
}

const anchorLabel = "anchor"

// Verify checks a whole chain from its first entry.
func Verify(account string, entries []Entry) (*Roster, error) {
	r := &Roster{Account: account, Devices: map[string]Member{}, Invites: map[string]Invite{}, keys: map[int]map[string][]byte{}, removed: map[string]bool{}}
	if len(entries) == 0 {
		return nil, bad(0, "empty")
	}
	for _, e := range entries {
		if err := r.apply(e); err != nil {
			return nil, err
		}
	}
	return r, nil
}

// Extend verifies more entries on top of r and returns the longer roster. r is unchanged.
func (r *Roster) Extend(more []Entry) (*Roster, error) {
	n := r.clone()
	for _, e := range more {
		if err := n.apply(e); err != nil {
			return nil, err
		}
	}
	return n, nil
}

// Update takes a full chain from the server and accepts it only as a continuation
// of r: the server can't roll a device list back or swap in another one.
func (r *Roster) Update(all []Entry) (*Roster, error) {
	if len(all) < len(r.Entries) {
		return nil, ErrRollback
	}
	for i, e := range r.Entries {
		if e.Hash() != all[i].Hash() {
			return nil, ErrRollback
		}
	}
	return r.Extend(all[len(r.Entries):])
}

func (r *Roster) clone() *Roster {
	n := *r
	n.Entries = slices.Clone(r.Entries)
	n.Devices, n.Invites, n.removed, n.keys = map[string]Member{}, map[string]Invite{}, map[string]bool{}, map[int]map[string][]byte{}
	for k, v := range r.Devices {
		n.Devices[k] = v
	}
	for k, v := range r.Invites {
		n.Invites[k] = v
	}
	for k, v := range r.removed {
		n.removed[k] = v
	}
	for ep, m := range r.keys {
		c := map[string][]byte{}
		for k, v := range m {
			c[k] = v
		}
		n.keys[ep] = c
	}
	return &n
}

// An entry has exactly one spelling: what json.Marshal makes of body, with only ids,
// hex, base64 and known words as text, so nothing ever needs escaping. Readers differ
// (Go's takes "TS" for "ts", broken Unicode, the last of two equal names, base64 with
// line breaks), and one entry that computers accept and phones refuse would split an
// account: phones could never read a removal that comes after it. Comparing bytes
// leaves nothing to interpret.
func read(raw []byte) (b body, ok bool) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields() // a rule this version doesn't know can't be skipped silently
	if dec.Decode(&b) != nil {
		return b, false
	}
	again, err := json.Marshal(b)
	return b, err == nil && bytes.Equal(raw, again) && b.words()
}

// words reports whether every text in b is an id, a hash or a known word.
func (b body) words() bool {
	if !accountID(b.Account) || b.Prev != "" && !isHex(b.Prev, 64) || !isHex(b.By, 2*IDLen) {
		return false
	}
	for _, t := range b.Targets {
		if !isHex(t, 2*IDLen) {
			return false
		}
	}
	for id := range b.Keys {
		if !isHex(id, 2*IDLen) {
			return false
		}
	}
	return b.Device == nil || validKind(b.Device.Kind)
}

func accountID(s string) bool {
	if len(s) < 1 || len(s) > 128 {
		return false
	}
	for _, c := range []byte(s) {
		if !(c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func isHex(s string, n int) bool {
	if len(s) != n {
		return false
	}
	for _, c := range []byte(s) {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// only reports whether b has just the parts its op uses. What an op ignores, nobody
// checks, and that is where two versions start to disagree.
func (b body) only() bool {
	device, targets, invite, recovery, proof, keys := b.Device != nil, len(b.Targets) > 0, b.Invite != nil, b.Recover != nil, len(b.Proof) > 0, len(b.Keys) > 0
	switch b.Op {
	case OpStart:
		return device && !targets && !invite && recovery && proof && keys
	case OpAdd:
		return device && !targets && !invite && !recovery && !proof && keys
	case OpRemove:
		return !device && targets && !invite && !recovery && !proof // keys: maybe nobody stays
	case OpInvite:
		return !device && !targets && invite && !recovery && proof && keys
	case OpRecover:
		return !device && !targets && !invite && recovery && proof && keys
	case OpVoid:
		return !device && targets && !invite && !recovery && !proof && !keys
	}
	return false
}

// fresh reports whether id was never on this list in any role. One key in two roles
// would be counted once by some and twice by others.
func (r *Roster) fresh(id string) bool {
	_, invited := r.Invites[id]
	return !r.Has(id) && !invited && !r.removed[id] && !(r.HasRecovery() && r.Recovery.ID() == id)
}

// recoveryStays reports whether the recovery key outlives the removal of ids. Whoever
// has a removed device may know the code it made, so that code ends with it, unless no
// manager is left: then the code is the only way back in, and nobody who could be
// protected from it remains.
func (r *Roster) recoveryStays(ids []string) bool {
	if !r.HasRecovery() {
		return false
	}
	for id, m := range r.Devices {
		if m.Manager && !slices.Contains(ids, id) {
			return r.Has(r.recBy) && !slices.Contains(ids, r.recBy)
		}
	}
	return true
}

// apply checks one entry against everything before it. Nothing changes on error
// except in a roster the caller throws away.
func (r *Roster) apply(e Entry) error {
	seq := len(r.Entries) + 1
	if seq > MaxEntries || len(e.Body) > MaxEntrySize {
		return bad(seq, "too large")
	}
	b, ok := read(e.Body)
	if !ok {
		return bad(seq, "unreadable")
	}
	if b.V != 1 || b.Account != r.Account || b.Seq != seq || b.Prev != r.head {
		return bad(seq, "doesn't follow the one before")
	}
	if b.TS < r.ts { // so an expired join code can't be used by dating the entry back
		return bad(seq, "dated before the one it follows")
	}
	if b.Epoch < 1 || !b.only() {
		return bad(seq, "not what this kind of entry says")
	}
	if b.Device != nil && b.Device.Valid() != nil {
		return bad(seq, "bad device")
	}

	// who signed it, and may they do this
	var signer Public
	var isManager, viaInvite, viaRecovery bool
	if b.Op == OpStart {
		if seq != 1 || b.Device == nil || b.By != b.Device.ID() || !b.Device.Manager || b.Recover == nil || b.Recover.ID() == b.By || b.Recover.Valid() != nil || b.Epoch != 1 ||
			!b.Recover.Verify(anchorLabel, anchorMsg(r.Account, b.By, 1, ""), b.Proof) {
			return bad(seq, "bad start")
		}
		signer = b.Device.Public
	} else if m, ok := r.Devices[b.By]; ok {
		signer, isManager = m.Public, m.Manager
	} else if inv, ok := r.Invites[b.By]; ok {
		signer, viaInvite = inv.Public, true
	} else if r.HasRecovery() && b.By == r.Recovery.ID() {
		signer, viaRecovery = r.Recovery, true
	} else {
		return bad(seq, "signed by nobody on the list")
	}
	if !signer.Verify(signLabel, e.Body, e.Sig) {
		return bad(seq, "bad signature")
	}

	newKeys := func() error { // the entry must carry the account key for everyone who stays
		want := len(r.Devices)
		if r.HasRecovery() {
			want++
		}
		if len(b.Keys) != want {
			return bad(seq, "account key not shared with everyone")
		}
		for id := range r.Devices {
			if len(b.Keys[id]) == 0 {
				return bad(seq, "account key not shared with everyone")
			}
		}
		if r.HasRecovery() && len(b.Keys[r.Recovery.ID()]) == 0 {
			return bad(seq, "account key not shared with everyone")
		}
		r.keys[b.Epoch] = b.Keys
		r.Epoch = b.Epoch
		return nil
	}

	switch b.Op {
	case OpStart:
		r.anchor, r.recBy = b.By, b.By
		r.Recovery = *b.Recover
		r.Devices[b.By] = *b.Device
		if err := newKeys(); err != nil {
			return err
		}
	case OpAdd:
		if b.Device == nil || b.Epoch != r.Epoch {
			return bad(seq, "bad add")
		}
		id := b.Device.ID()
		if !r.fresh(id) || len(r.Devices) >= MaxDevices {
			return bad(seq, "device can't be added")
		}
		switch {
		case viaInvite:
			inv := r.Invites[b.By]
			if b.TS > inv.Expires || (b.Device.Manager && !inv.Manager) {
				return bad(seq, "join code expired or not allowed")
			}
			delete(r.Invites, b.By) // one device each
			r.removed[b.By] = true
		case viaRecovery, isManager:
		default:
			return bad(seq, "not a manager")
		}
		if len(b.Keys) != 1 || len(b.Keys[id]) == 0 {
			return bad(seq, "account key missing")
		}
		r.Devices[id] = *b.Device
		r.keys[r.Epoch][id] = b.Keys[id]
	case OpInvite:
		if !isManager || b.Invite == nil || b.Invite.Valid() != nil || b.Epoch != r.Epoch {
			return bad(seq, "bad invite")
		}
		id := b.Invite.ID()
		if !r.fresh(id) || b.Invite.Expires > b.TS+int64(InviteMax/time.Second) || len(b.Keys[id]) == 0 || len(b.Keys) != 1 ||
			!b.Invite.Verify(anchorLabel, anchorMsg(r.Account, r.anchor, seq, b.Prev), b.Proof) {
			return bad(seq, "bad invite")
		}
		r.Invites[id] = *b.Invite
		r.keys[r.Epoch][id] = b.Keys[id]
	case OpRemove:
		self := len(b.Targets) == 1 && b.Targets[0] == b.By && !viaInvite
		if !(isManager || viaRecovery || self) || len(b.Targets) == 0 || b.Epoch != r.Epoch+1 {
			return bad(seq, "bad remove")
		}
		stays := r.recoveryStays(b.Targets)
		for _, t := range b.Targets {
			if !r.Has(t) {
				return bad(seq, "no such device")
			}
			delete(r.Devices, t)
			r.removed[t] = true
		}
		for id := range r.Invites { // the removed device may know open join codes
			delete(r.Invites, id)
			r.removed[id] = true
		}
		if r.HasRecovery() && !stays {
			r.removed[r.Recovery.ID()] = true
			r.Recovery, r.recBy = Public{}, ""
		}
		if err := newKeys(); err != nil {
			return err
		}
	case OpRecover:
		if !isManager || b.Recover == nil || b.Recover.Valid() != nil || !r.fresh(b.Recover.ID()) || b.Epoch != r.Epoch || len(b.Keys) != 1 || len(b.Keys[b.Recover.ID()]) == 0 ||
			!b.Recover.Verify(anchorLabel, anchorMsg(r.Account, r.anchor, seq, b.Prev), b.Proof) {
			return bad(seq, "bad recovery key")
		}
		if r.HasRecovery() {
			r.removed[r.Recovery.ID()] = true
		}
		r.recBy, r.recShown = b.By, true
		r.Recovery = *b.Recover
		r.keys[r.Epoch][b.Recover.ID()] = b.Keys[b.Recover.ID()]
	case OpVoid:
		if !isManager || len(b.Targets) == 0 || b.Epoch != r.Epoch {
			return bad(seq, "bad cancellation")
		}
		for _, t := range b.Targets {
			if _, ok := r.Invites[t]; !ok {
				return bad(seq, "no such join code")
			}
			delete(r.Invites, t)
			r.removed[t] = true
		}
	default:
		return bad(seq, "unknown kind")
	}
	r.ts = b.TS
	r.Entries = append(r.Entries, e)
	r.head = e.Hash()
	return nil
}

func validKind(k string) bool {
	switch k {
	case "windows", "mac", "linux", "nas", "android", "ios", "web":
		return true
	}
	return false
}

func keyCtx(account string, epoch int) []byte {
	return fmt.Appendf(nil, "%s %s %d", keyContext, account, epoch)
}

// Key opens the account key of an epoch (0: the current one) as a member, invite or recovery key.
func (r *Roster) Key(i *Identity, epoch int) ([]byte, error) {
	if epoch == 0 {
		epoch = r.Epoch
	}
	s := r.keys[epoch][i.ID()]
	if len(s) == 0 {
		return nil, ErrNotIn
	}
	k, err := i.Open(s, keyCtx(r.Account, epoch))
	if err != nil || len(k) != KeyLen {
		return nil, ErrOpen
	}
	return k, nil
}

// ---- making entries ----

// stamp is now, or the last entry's time if that device's clock was ahead.
func (r *Roster) stamp() int64 { return max(time.Now().Unix(), r.ts) }

func (r *Roster) sign(i *Identity, b body) (*Roster, Entry, error) {
	b.V, b.Account, b.Seq, b.Prev, b.By = 1, r.Account, len(r.Entries)+1, r.head, i.ID()
	if b.TS == 0 {
		b.TS = r.stamp()
	}
	raw, err := json.Marshal(b)
	if err != nil {
		return nil, Entry{}, err
	}
	e := Entry{Body: raw, Sig: i.SignMsg(signLabel, raw)}
	n, err := r.Extend([]Entry{e})
	return n, e, err
}

// Start begins an account with its first device and returns the recovery identity,
// whose seed becomes the recovery code.
func Start(account string, first *Identity, kind string) (*Roster, *Identity, error) {
	rec := NewIdentity()
	key := Random(KeyLen)
	r := &Roster{Account: account, Devices: map[string]Member{}, Invites: map[string]Invite{}, keys: map[int]map[string][]byte{}, removed: map[string]bool{}}
	b := body{Op: OpStart, Device: &Member{Public: first.Public, Kind: kind, Manager: true}, Recover: &rec.Public,
		Proof: rec.SignMsg(anchorLabel, anchorMsg(account, first.ID(), 1, "")), Epoch: 1, Keys: map[string][]byte{}}
	for _, p := range []Public{first.Public, rec.Public} {
		s, err := p.SealTo(key, keyCtx(account, 1))
		if err != nil {
			return nil, nil, err
		}
		b.Keys[p.ID()] = s
	}
	n, _, err := r.sign(first, b)
	return n, rec, err
}

// Add signs dev onto the list. by is a manager, an invite's identity or the recovery identity.
func (r *Roster) Add(by *Identity, dev Public, kind string, manager bool) (*Roster, Entry, error) {
	if err := dev.Valid(); err != nil {
		return nil, Entry{}, err
	}
	key, err := r.Key(by, 0)
	if err != nil {
		return nil, Entry{}, err
	}
	s, err := dev.SealTo(key, keyCtx(r.Account, r.Epoch))
	if err != nil {
		return nil, Entry{}, err
	}
	return r.sign(by, body{Op: OpAdd, Device: &Member{Public: dev, Kind: kind, Manager: manager}, Epoch: r.Epoch, Keys: map[string][]byte{dev.ID(): s}})
}

// NewInvite makes a join code that adds one device without anyone approving it again.
func (r *Roster) NewInvite(by *Identity, manager bool, ttl time.Duration) (*Roster, Entry, *Identity, error) {
	if m, ok := r.Devices[by.ID()]; !ok || !m.Manager {
		return nil, Entry{}, nil, ErrManager
	}
	key, err := r.Key(by, 0)
	if err != nil {
		return nil, Entry{}, nil, err
	}
	inv := NewIdentity()
	s, err := inv.SealTo(key, keyCtx(r.Account, r.Epoch))
	if err != nil {
		return nil, Entry{}, nil, err
	}
	ts := r.stamp()
	n, e, err := r.sign(by, body{Op: OpInvite, TS: ts, Invite: &Invite{Public: inv.Public, Manager: manager, Expires: ts + int64(min(ttl, InviteMax)/time.Second)},
		Proof: inv.SignMsg(anchorLabel, anchorMsg(r.Account, r.anchor, len(r.Entries)+1, r.head)), Epoch: r.Epoch, Keys: map[string][]byte{inv.ID(): s}})
	return n, e, inv, err
}

// Remove takes devices off the list and gives everyone who stays a new account key.
func (r *Roster) Remove(by *Identity, ids ...string) (*Roster, Entry, error) {
	key := Random(KeyLen)
	b := body{Op: OpRemove, Targets: ids, Epoch: r.Epoch + 1, Keys: map[string][]byte{}}
	to := map[string]Public{}
	if r.recoveryStays(ids) {
		to[r.Recovery.ID()] = r.Recovery
	}
	for id, m := range r.Devices {
		if !slices.Contains(ids, id) {
			to[id] = m.Public
		}
	}
	for id, p := range to {
		s, err := p.SealTo(key, keyCtx(r.Account, b.Epoch))
		if err != nil {
			return nil, Entry{}, err
		}
		b.Keys[id] = s
	}
	return r.sign(by, b)
}

// NewRecovery replaces the recovery key; the old code stops working.
func (r *Roster) NewRecovery(by *Identity) (*Roster, Entry, *Identity, error) {
	key, err := r.Key(by, 0)
	if err != nil {
		return nil, Entry{}, nil, err
	}
	rec := NewIdentity()
	s, err := rec.SealTo(key, keyCtx(r.Account, r.Epoch))
	if err != nil {
		return nil, Entry{}, nil, err
	}
	n, e, err := r.sign(by, body{Op: OpRecover, Recover: &rec.Public, Proof: rec.SignMsg(anchorLabel, anchorMsg(r.Account, r.anchor, len(r.Entries)+1, r.head)), Epoch: r.Epoch, Keys: map[string][]byte{rec.ID(): s}})
	return n, e, rec, err
}

// Void cancels open join codes.
func (r *Roster) Void(by *Identity, ids ...string) (*Roster, Entry, error) {
	return r.sign(by, body{Op: OpVoid, Targets: ids, Epoch: r.Epoch})
}

// Expired are open join codes whose time has passed at now. Their holders could still
// try them with a dishonest server's help, so a manager voids them.
func (r *Roster) Expired(now time.Time) []string {
	var out []string
	for id, i := range r.Invites {
		if now.Unix() > i.Expires {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}

// AddedBy reports whether the entry that put device id on the list was signed by by.
func (r *Roster) AddedBy(id, by string) bool {
	for _, e := range r.Entries {
		var b body
		if json.Unmarshal(e.Body, &b) == nil && b.Op == OpAdd && b.Device != nil && b.Device.ID() == id {
			return b.By == by
		}
	}
	return false
}
