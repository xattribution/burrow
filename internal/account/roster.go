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
	Recovery Public
	Epoch    int
	head     string
	anchor   string // id of the first device
	keys     map[int]map[string][]byte
	removed  map[string]bool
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
// account, and which first device its list starts from. Someone holding only a code
// has never seen the real list, and the server knows the code's public key, so it
// could show them a list of its own making. It can't make this signature.
func anchorMsg(account, first string) []byte { return []byte(account + " " + first) }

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

// apply checks one entry against everything before it. Nothing changes on error
// except in a roster the caller throws away.
func (r *Roster) apply(e Entry) error {
	seq := len(r.Entries) + 1
	if seq > MaxEntries || len(e.Body) > MaxEntrySize {
		return bad(seq, "too large")
	}
	var b body
	dec := json.NewDecoder(bytes.NewReader(e.Body))
	dec.DisallowUnknownFields() // a rule this version doesn't know can't be skipped silently
	if err := dec.Decode(&b); err != nil || dec.More() {
		return bad(seq, "unreadable")
	}
	if b.V != 1 || b.Account != r.Account || b.Seq != seq || b.Prev != r.head {
		return bad(seq, "doesn't follow the one before")
	}
	if b.Device != nil && (b.Device.Valid() != nil || !validKind(b.Device.Kind)) {
		return bad(seq, "bad device")
	}

	// who signed it, and may they do this
	var signer Public
	var isManager, viaInvite, viaRecovery bool
	if b.Op == OpStart {
		if seq != 1 || b.Device == nil || b.By != b.Device.ID() || !b.Device.Manager || b.Recover == nil || b.Recover.Valid() != nil || b.Epoch != 1 ||
			!b.Recover.Verify(anchorLabel, anchorMsg(r.Account, b.By), b.Proof) {
			return bad(seq, "bad start")
		}
		signer = b.Device.Public
	} else if m, ok := r.Devices[b.By]; ok {
		signer, isManager = m.Public, m.Manager
	} else if inv, ok := r.Invites[b.By]; ok {
		signer, viaInvite = inv.Public, true
	} else if seq > 1 && b.By == r.Recovery.ID() {
		signer, viaRecovery = r.Recovery, true
	} else {
		return bad(seq, "signed by nobody on the list")
	}
	if !signer.Verify(signLabel, e.Body, e.Sig) {
		return bad(seq, "bad signature")
	}

	newKeys := func() error { // the entry must carry the account key for everyone who stays
		if len(b.Keys) != len(r.Devices)+1 {
			return bad(seq, "account key not shared with everyone")
		}
		for id := range r.Devices {
			if len(b.Keys[id]) == 0 {
				return bad(seq, "account key not shared with everyone")
			}
		}
		if len(b.Keys[r.Recovery.ID()]) == 0 {
			return bad(seq, "account key not shared with everyone")
		}
		r.keys[b.Epoch] = b.Keys
		r.Epoch = b.Epoch
		return nil
	}

	switch b.Op {
	case OpStart:
		r.anchor = b.By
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
		if r.Has(id) || r.removed[id] || len(r.Devices) >= MaxDevices {
			return bad(seq, "device can't be added")
		}
		switch {
		case viaInvite:
			inv := r.Invites[b.By]
			if b.TS > inv.Expires || (b.Device.Manager && !inv.Manager) {
				return bad(seq, "join code expired or not allowed")
			}
			delete(r.Invites, b.By) // one device each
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
		if _, dup := r.Invites[id]; dup || r.Has(id) || r.removed[id] || b.Invite.Expires > b.TS+int64(InviteMax/time.Second) || len(b.Keys[id]) == 0 || len(b.Keys) != 1 ||
			!b.Invite.Verify(anchorLabel, anchorMsg(r.Account, r.anchor), b.Proof) {
			return bad(seq, "bad invite")
		}
		r.Invites[id] = *b.Invite
		r.keys[r.Epoch][id] = b.Keys[id]
	case OpRemove:
		self := len(b.Targets) == 1 && b.Targets[0] == b.By && !viaInvite
		if !(isManager || viaRecovery || self) || len(b.Targets) == 0 || b.Epoch != r.Epoch+1 {
			return bad(seq, "bad remove")
		}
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
		if err := newKeys(); err != nil {
			return err
		}
	case OpRecover:
		if !isManager || b.Recover == nil || b.Recover.Valid() != nil || b.Epoch != r.Epoch || len(b.Keys) != 1 || len(b.Keys[b.Recover.ID()]) == 0 ||
			!b.Recover.Verify(anchorLabel, anchorMsg(r.Account, r.anchor), b.Proof) {
			return bad(seq, "bad recovery key")
		}
		r.Recovery = *b.Recover
		r.keys[r.Epoch][b.Recover.ID()] = b.Keys[b.Recover.ID()]
	default:
		return bad(seq, "unknown kind")
	}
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

func (r *Roster) sign(i *Identity, b body) (*Roster, Entry, error) {
	b.V, b.Account, b.Seq, b.Prev, b.By = 1, r.Account, len(r.Entries)+1, r.head, i.ID()
	if b.TS == 0 {
		b.TS = time.Now().Unix()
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
		Proof: rec.SignMsg(anchorLabel, anchorMsg(account, first.ID())), Epoch: 1, Keys: map[string][]byte{}}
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
	ts := time.Now().Unix()
	n, e, err := r.sign(by, body{Op: OpInvite, TS: ts, Invite: &Invite{Public: inv.Public, Manager: manager, Expires: ts + int64(min(ttl, InviteMax)/time.Second)},
		Proof: inv.SignMsg(anchorLabel, anchorMsg(r.Account, r.anchor)), Epoch: r.Epoch, Keys: map[string][]byte{inv.ID(): s}})
	return n, e, inv, err
}

// Remove takes devices off the list and gives everyone who stays a new account key.
func (r *Roster) Remove(by *Identity, ids ...string) (*Roster, Entry, error) {
	key := Random(KeyLen)
	b := body{Op: OpRemove, Targets: ids, Epoch: r.Epoch + 1, Keys: map[string][]byte{}}
	to := map[string]Public{r.Recovery.ID(): r.Recovery}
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
	n, e, err := r.sign(by, body{Op: OpRecover, Recover: &rec.Public, Proof: rec.SignMsg(anchorLabel, anchorMsg(r.Account, r.anchor)), Epoch: r.Epoch, Keys: map[string][]byte{rec.ID(): s}})
	return n, e, rec, err
}
