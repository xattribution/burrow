package account

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"filippo.io/edwards25519"
)

const acct = "acct1"

func must[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func TestSealing(t *testing.T) {
	a, b := NewIdentity(), NewIdentity()
	s := must[[]byte](t)(a.SealTo([]byte("hi"), []byte("ctx")))
	if p, err := a.Open(s, []byte("ctx")); err != nil || string(p) != "hi" {
		t.Fatal(p, err)
	}
	if _, err := b.Open(s, []byte("ctx")); err == nil {
		t.Fatal("someone else opened it")
	}
	if _, err := a.Open(s, []byte("other")); err == nil {
		t.Fatal("context not bound")
	}
	for _, i := range []int{0, 1090, len(s) - 1} {
		c := bytes.Clone(s)
		c[i] ^= 1
		if _, err := a.Open(c, []byte("ctx")); err == nil {
			t.Fatalf("byte %d changed and it still opened", i)
		}
	}
	again := must[*Identity](t)(IdentityFromSeed(a.Seed()))
	if again.ID() != a.ID() {
		t.Fatal("a seed must always give the same identity")
	}
}

func TestCodes(t *testing.T) {
	seed := Random(SeedLen)
	c := EncodeCode(RecoveryPrefix, seed)
	loose := strings.ToLower(strings.ReplaceAll(c, "-", " "))
	loose = strings.NewReplacer("0", "o", "1", "l").Replace(loose)
	if got, err := DecodeCode(RecoveryPrefix, loose); err != nil || !bytes.Equal(got, seed) {
		t.Fatal("a code typed loosely should work", err)
	}
	if _, err := DecodeCode(JoinPrefix, c); err == nil {
		t.Fatal("a recovery code isn't a join code")
	}
	typo := []byte(c)
	if typo[8]++; typo[8] > 'Z' || typo[8] == '9'+1 {
		typo[8] = '2'
	}
	if string(typo) != c {
		if _, err := DecodeCode(RecoveryPrefix, string(typo)); err == nil {
			t.Fatal("typo accepted")
		}
	}
}

func TestRosterLife(t *testing.T) {
	pc, phone, nas := NewIdentity(), NewIdentity(), NewIdentity()
	r, rec, err := Start(acct, pc, "windows")
	if err != nil {
		t.Fatal(err)
	}
	r2, _, err := r.Add(pc, phone.Public, "android", true)
	if err != nil {
		t.Fatal(err)
	}
	r3, _, inv, err := r2.NewInvite(phone, false, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := r3.Add(inv, nas.Public, "nas", true); err == nil {
		t.Fatal("a join code made a manager without permission")
	}
	r4, _, err := r3.Add(inv, nas.Public, "nas", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := r4.Add(inv, NewIdentity().Public, "nas", false); err == nil {
		t.Fatal("a join code worked twice")
	}
	if _, _, err := r4.Add(nas, NewIdentity().Public, "linux", false); err == nil {
		t.Fatal("a device that isn't a manager added another")
	}
	if _, _, err := r4.Remove(nas, pc.ID()); err == nil {
		t.Fatal("a device that isn't a manager removed another")
	}
	// all three share the key
	k := must[[]byte](t)(r4.Key(pc, 0))
	for _, d := range []*Identity{phone, nas, rec} {
		if !bytes.Equal(k, must[[]byte](t)(r4.Key(d, 0))) {
			t.Fatal("keys differ")
		}
	}
	// a verified copy says the same
	v := must[*Roster](t)(Verify(acct, r4.Entries))
	if _, h := v.Head(); h != r4.head || len(v.Devices) != 3 {
		t.Fatal("verify disagrees")
	}

	r5, _, err := r4.Remove(pc, phone.ID())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r5.Key(phone, 0); err == nil {
		t.Fatal("the removed phone still has the account key")
	}
	if bytes.Equal(k, must[[]byte](t)(r5.Key(nas, 0))) {
		t.Fatal("the account key didn't change")
	}
	if _, _, err := r5.Add(phone, NewIdentity().Public, "mac", true); err == nil {
		t.Fatal("a removed phone signed something")
	}
	if _, _, err := r5.Add(pc, phone.Public, "android", true); err == nil {
		t.Fatal("a removed identity came back")
	}
	// lost everything: the recovery code adds a new device and removes the rest
	mac := NewIdentity()
	r6, _, err := r5.Add(rec, mac.Public, "mac", true)
	if err != nil {
		t.Fatal(err)
	}
	r7, _, err := r6.Remove(mac, pc.ID(), nas.ID())
	if err != nil || len(r7.Devices) != 1 {
		t.Fatal(err)
	}
	r8, _, rec2, err := r7.NewRecovery(mac)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := r8.Add(rec, NewIdentity().Public, "mac", true); err == nil {
		t.Fatal("the old recovery code still works")
	}
	if _, _, err := r8.Add(rec2, NewIdentity().Public, "mac", true); err != nil {
		t.Fatal(err)
	}
	// a device can take itself off
	if _, _, err := r4.Remove(nas, nas.ID()); err != nil {
		t.Fatal(err)
	}
}

func TestRosterRefusesTampering(t *testing.T) {
	pc, phone := NewIdentity(), NewIdentity()
	r, _, _ := Start(acct, pc, "windows")
	r2, _, _ := r.Add(pc, phone.Public, "android", true)
	evil := NewIdentity()
	other, _, _ := Start(acct, evil, "linux")

	if _, err := Verify("acct2", r2.Entries); err == nil {
		t.Fatal("another account's list accepted")
	}
	if _, err := r2.Update(r.Entries); !errors.Is(err, ErrRollback) {
		t.Fatal("rollback accepted", err)
	}
	evil2, _, _ := other.Add(evil, phone.Public, "android", true)
	if _, err := r2.Update(evil2.Entries); !errors.Is(err, ErrRollback) {
		t.Fatal("a swapped list was accepted", err)
	}
	// the server signs a device in with its own key
	raw, _ := json.Marshal(body{V: 1, Account: acct, Seq: 3, Prev: r2.head, TS: 1 << 40, Op: OpAdd, By: evil.ID(), Device: &Member{Public: evil.Public, Kind: "linux"}, Epoch: 1, Keys: map[string][]byte{evil.ID(): {1}}})
	if _, err := r2.Extend([]Entry{{Body: raw, Sig: evil.SignMsg(signLabel, raw)}}); err == nil {
		t.Fatal("the server added a device")
	}
	// ... or claims a manager did
	raw = bytes.Replace(raw, []byte(`"by":"`+evil.ID()), []byte(`"by":"`+pc.ID()), 1)
	if _, err := r2.Extend([]Entry{{Body: raw, Sig: evil.SignMsg(signLabel, raw)}}); err == nil {
		t.Fatal("forged signature accepted")
	}
	// a list of the server's own making, for someone who holds only a join code
	_, _, inv, _ := r2.NewInvite(pc, false, time.Hour)
	fake := body{V: 1, Account: acct, Seq: 2, Prev: other.head, TS: 1 << 40, Op: OpInvite, By: evil.ID(), Epoch: 1, Invite: &Invite{Public: inv.Public, Expires: 2}, Keys: map[string][]byte{inv.ID(): {1}}}
	for _, proof := range [][]byte{nil, inv.SignMsg(anchorLabel, anchorMsg(acct, pc.ID(), 3, r2.head))} { // the real proof names the real first device
		fake.Proof = proof
		raw, _ = json.Marshal(fake)
		if _, err := other.Extend([]Entry{{Body: raw, Sig: evil.SignMsg(signLabel, raw)}}); err == nil {
			t.Fatal("a made-up list took over a join code")
		}
	}
	// unknown fields are a rule we don't know
	raw = []byte(strings.Replace(string(r.Entries[0].Body), `{"v":1`, `{"new":1,"v":1`, 1))
	if _, err := Verify(acct, []Entry{{Body: raw, Sig: pc.SignMsg(signLabel, raw)}}); err == nil {
		t.Fatal("unknown field accepted")
	}
	// a remove that keeps the new key from someone
	b := body{V: 1, Account: acct, Seq: 3, Prev: r2.head, TS: 1 << 40, Op: OpRemove, By: pc.ID(), Targets: []string{phone.ID()}, Epoch: 2, Keys: map[string][]byte{pc.ID(): {1}}}
	raw, _ = json.Marshal(b)
	if _, err := r2.Extend([]Entry{{Body: raw, Sig: pc.SignMsg(signLabel, raw)}}); err == nil {
		t.Fatal("a remove without everyone's key was accepted")
	}
	if len(r2.Devices) != 2 || len(r2.Entries) != 2 {
		t.Fatal("a refused entry changed the roster")
	}
}

func TestApprovalDigits(t *testing.T) {
	pc, phone, evil := NewIdentity(), NewIdentity(), NewIdentity()
	r, _, _ := Start(acct, pc, "windows")
	rN, rM := Random(NonceN), Random(NonceN)
	c := Commit(phone.Public, rN)
	if !CheckCommit(c, phone.Public, rN) || CheckCommit(c, evil.Public, rN) || CheckCommit(c, phone.Public, rM) {
		t.Fatal("commitment")
	}
	a := SAS(acct, r.Root(), phone.Public, rN, rM)
	if !SameSAS(a, SAS(acct, r.Root(), phone.Public, rN, rM)) || SameSAS("", "") {
		t.Fatal("digits")
	}
	same := 0
	for range 200 {
		if SameSAS(a, SAS(acct, r.Root(), evil.Public, Random(NonceN), rM)) {
			same++
		}
	}
	if same > 1 {
		t.Fatal("digits don't depend on the keys")
	}
}

func TestSignedRequests(t *testing.T) {
	d, other := NewIdentity(), NewIdentity()
	req := httptest.NewRequest("POST", "https://connect.example/v1/roster?x=1", nil)
	d.SignRequest(req, []byte("body"), false)
	h, err := ParseAuth(req)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Check(d.Public, req, []byte("body"), false); err != nil {
		t.Fatal(err)
	}
	if h.Check(other.Public, req, []byte("body"), false) == nil || h.Check(d.Public, req, []byte("bodY"), false) == nil || h.Check(d.Public, req, []byte("body"), true) == nil {
		t.Fatal("wrong key, body or mode accepted")
	}
	req.URL.RawQuery = "x=2"
	if h.Check(d.Public, req, []byte("body"), false) == nil {
		t.Fatal("changed query accepted")
	}
}

// FuzzRoster: nothing a server sends may crash a device.
func FuzzRoster(f *testing.F) {
	pc := NewIdentity()
	r, _, _ := Start(acct, pc, "windows")
	f.Add(r.Entries[0].Body, r.Entries[0].Sig)
	f.Fuzz(func(t *testing.T, b, s []byte) {
		_, _ = Verify(acct, []Entry{{b, s}})
		_, _ = r.Extend([]Entry{{b, s}})
		_, _ = r.Extend([]Entry{{b, pc.SignMsg(signLabel, b)}})
	})
}

// What a removed device may still know must be worth nothing.
func TestRemovedDeviceKnowsNothingUseful(t *testing.T) {
	pc, laptop, nas := NewIdentity(), NewIdentity(), NewIdentity()
	r1, _, _ := Start(acct, pc, "windows")
	r2, _, _ := r1.Add(pc, laptop.Public, "mac", true)
	// the thief makes a new recovery code before the laptop is removed
	r3, _, thiefs, err := r2.NewRecovery(laptop)
	if err != nil {
		t.Fatal(err)
	}
	r4, _, err := r3.Remove(pc, laptop.ID())
	if err != nil {
		t.Fatal(err)
	}
	if r4.HasRecovery() {
		t.Fatal("the removed device's recovery key still counts")
	}
	if _, _, err := r4.Add(thiefs, NewIdentity().Public, "mac", true); err == nil {
		t.Fatal("the thief came back with their recovery code")
	}
	if _, err := Verify(acct, r4.Entries); err != nil {
		t.Fatal(err)
	}
	// a code made after the removal, copied by the removed laptop onto a list without it
	r5, inviteEntry, inv, err := r4.NewInvite(pc, false, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	var b body
	_ = json.Unmarshal(inviteEntry.Body, &b)
	key, _ := r3.Key(laptop, 0)
	s, _ := inv.SealTo(key, keyCtx(acct, r3.Epoch))
	if _, _, err := r3.sign(laptop, body{Op: OpInvite, TS: b.TS, Invite: b.Invite, Proof: b.Proof, Epoch: r3.Epoch, Keys: map[string][]byte{inv.ID(): s}}); err == nil {
		t.Fatal("a join code's proof was good for another list")
	}
	// an expired code, dated back by its holder
	exp := b.Invite.Expires
	r6, _, err := r5.sign(pc, body{Op: OpInvite, TS: exp + 10, Invite: func() *Invite { i := NewIdentity(); return &Invite{Public: i.Public, Expires: exp + 20} }(), Epoch: r5.Epoch})
	if err == nil {
		t.Fatal("an invite without keys was accepted", r6)
	}
	r7, _, rec, err := r5.NewRecovery(pc)
	if err != nil || !r7.HasRecovery() || r7.RecoveryBy() != pc.ID() {
		t.Fatal(err)
	}
	_ = rec
	r7.ts = exp + 5 // something was signed after it ended
	k, _ := r7.Key(inv, 0)
	ks, _ := nas.SealTo(k, keyCtx(acct, r7.Epoch))
	if _, _, err := r7.sign(inv, body{Op: OpAdd, TS: exp, Device: &Member{Public: nas.Public, Kind: "nas"}, Epoch: r7.Epoch, Keys: map[string][]byte{nas.ID(): ks}}); err == nil {
		t.Fatal("an expired code worked with an old date")
	}
	if got := r5.Expired(time.Unix(exp+1, 0)); len(got) != 1 {
		t.Fatal(got)
	}
	r8, _, err := r5.Void(pc, inv.ID())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := r8.Add(inv, nas.Public, "nas", false); err == nil {
		t.Fatal("a canceled code worked")
	}
}

// Entries other languages would refuse are refused here too.
func TestEntriesAreWrittenOneWay(t *testing.T) {
	pc := NewIdentity()
	r, _, _ := Start(acct, pc, "windows")
	_, e, err := r.Add(pc, NewIdentity().Public, "mac", true)
	if err != nil {
		t.Fatal(err)
	}
	try := func(b string) error {
		_, err := r.Extend([]Entry{{Body: []byte(b), Sig: pc.SignMsg(signLabel, []byte(b))}})
		return err
	}
	good := string(e.Body)
	if err := try(good); err != nil {
		t.Fatal(err)
	}
	i := strings.Index(good, `"sign":"`) + len(`"sign":"`)
	for what, b := range map[string]string{
		"a name twice":           strings.Replace(good, `"seq":2`, `"seq":9,"seq":2`, 1),
		"a name inside twice":    strings.Replace(good, `"kind":"mac"`, `"kind":"nas","kind":"mac"`, 1),
		"other capitals":         strings.Replace(good, `"manager"`, `"Manager"`, 1),
		"a line break in base64": good[:i] + `\n` + good[i:],
		"an empty extra":         strings.Replace(good, `"op":"add"`, `"op":"add","targets":[]`, 1),
		"something after it":     good + "{}",
		"a space":                strings.Replace(good, `"op":"add"`, `"op": "add"`, 1),
		"another order":          strings.Replace(good, `"v":1,"account":"`+acct+`"`, `"account":"`+acct+`","v":1`, 1),
		"an escape":              strings.Replace(good, `"op":"add"`, `"op":"\u0061dd"`, 1),
		"half a surrogate":       strings.Replace(good, `"op":"add"`, `"op":"add","targets":["\ud800"]`, 1),
		"broken UTF-8":           strings.Replace(good, `"op":"add"`, "\"op\":\"add\",\"targets\":[\"\xff\"]", 1),
		"a part it doesn't use":  strings.Replace(good, `,"epoch"`, `,"targets":["`+pc.ID()+`"],"epoch"`, 1),
	} {
		if b == good {
			t.Fatal("nothing changed: ", what)
		}
		if try(b) == nil {
			t.Error("accepted: ", what)
		}
	}
}

// The last manager signs out while a NAS stays: the recovery code is the only way back.
func TestCodeOutlivesTheLastManager(t *testing.T) {
	pc, phone, nas, back := NewIdentity(), NewIdentity(), NewIdentity(), NewIdentity()
	r, _, _ := Start(acct, pc, "windows")
	x, _, err := r.Add(pc, nas.Public, "nas", false)
	if err != nil {
		t.Fatal(err)
	}
	r, _, rec, err := x.NewRecovery(pc)
	if err != nil {
		t.Fatal(err)
	}
	one, _, err := r.Remove(pc, pc.ID())
	if err != nil || !one.HasCode() || one.HasManager() {
		t.Fatal("the code ended with the last manager", err)
	}
	two, _, err := one.Add(rec, back.Public, "windows", true)
	if err != nil {
		t.Fatal(err)
	}
	// with a manager back, the next removal ends the code of a device that is gone
	three, _, err := two.Remove(back, nas.ID())
	if err != nil || three.HasRecovery() {
		t.Fatal("the old code still counts", err)
	}
	// while another manager stays, it ends at once
	r, _, _ = r.Add(pc, phone.Public, "android", true)
	if four, _, err := r.Remove(pc, pc.ID()); err != nil || four.HasRecovery() {
		t.Fatal("a device that is gone kept its code", err)
	}
	// and the only device can sign itself off
	r, _, _ = Start(acct, pc, "windows")
	if five, _, err := r.Remove(pc, pc.ID()); err != nil || len(five.Devices) != 0 {
		t.Fatal(err)
	}
}

// One key, one role.
func TestKeysHaveOneRole(t *testing.T) {
	pc, two := NewIdentity(), NewIdentity()
	r, first, _ := Start(acct, pc, "windows")
	r, _, inv, _ := r.NewInvite(pc, true, time.Hour)
	r, _, rec, _ := r.NewRecovery(pc)
	used, _, err := r.Add(inv, two.Public, "mac", true)
	if err != nil {
		t.Fatal(err)
	}
	for what, k := range map[string]*Identity{"an open join code": inv, "the recovery key": rec, "a replaced recovery key": first} {
		if _, _, err := r.Add(pc, k.Public, "mac", true); err == nil {
			t.Error("became a device: ", what)
		}
	}
	if _, _, err := used.Add(pc, inv.Public, "mac", true); err == nil {
		t.Error("a used join code became a device")
	}
	for what, k := range map[string]*Identity{"a device": two, "a used join code": inv, "itself": rec} {
		key, _ := used.Key(pc, 0)
		s, _ := k.SealTo(key, keyCtx(acct, used.Epoch))
		_, h := used.Head()
		b := body{Op: OpRecover, Recover: &k.Public, Epoch: used.Epoch, Keys: map[string][]byte{k.ID(): s},
			Proof: k.SignMsg(anchorLabel, anchorMsg(acct, pc.ID(), len(used.Entries)+1, h))}
		if _, _, err := used.sign(pc, b); err == nil {
			t.Error("became the recovery key: ", what)
		}
	}
}

// Keys and signatures other libraries judge differently are refused outright.
func TestOddKeys(t *testing.T) {
	pc, dev := NewIdentity(), NewIdentity()
	r, _, _ := Start(acct, pc, "windows")
	hx := func(s string) []byte { b, _ := hex.DecodeString(s); return b }
	order8 := hx("c7176a703d4dd84fba3c0b760d10670f2a2053fa2c39ccc64ec7fd7792ac037a")
	pt, _ := new(edwards25519.Point).SetBytes(dev.Sign)
	tor, err := new(edwards25519.Point).SetBytes(order8)
	if err != nil {
		t.Fatal(err)
	}
	for what, k := range map[string][]byte{
		"neutral":           append([]byte{1}, make([]byte, 31)...),
		"zero":              make([]byte, 32),
		"order 8":           order8,
		"a mix":             pt.Add(pt, tor).Bytes(),
		"neutral, unusual":  hx("eeffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff7f"),
		"not on the curve":  append([]byte{2}, make([]byte, 31)...),
		"neutral, negative": append(append([]byte{1}, make([]byte, 30)...), 0x80),
	} {
		p := dev.Public
		p.Sign = k
		if p.Valid() == nil {
			t.Error("signing key accepted: ", what)
		}
		if _, _, err := r.Add(pc, p, "mac", true); err == nil {
			t.Error("device added: ", what)
		}
	}
	p := dev.Public
	p.X = make([]byte, 32)
	if p.Valid() == nil {
		t.Error("a key that gives everyone the same secret was accepted")
	}
	if dev.Valid() != nil {
		t.Error("an honest key was refused")
	}
	// anyone can sign for the neutral key
	msg := signed(signLabel, []byte("x"))
	sig := append(append([]byte{1}, make([]byte, 31)...), make([]byte, 32)...)
	neutral := append([]byte{1}, make([]byte, 31)...)
	if !ed25519.Verify(neutral, msg, sig) {
		t.Fatal("this test's signature doesn't show the problem")
	}
	if (Public{Sign: neutral}).Verify(signLabel, []byte("x"), sig) {
		t.Error("a signature by nobody was accepted")
	}
}
