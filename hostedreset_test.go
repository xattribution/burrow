package main

// What someone who had a person's password, a signed-in browser or a device can still do
// after that ended, on a Burrow that is its own Connect server.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"burrow/internal/account"
)

func (h *hostEnv) resetURL(u *User) string { return fmt.Sprintf("%s/api/users/%d", netURL, u.ID) }

// flood keeps changing the list from d until it is turned away for good.
func flood(ctx context.Context, d *device) {
	c := d.n.a.acct
	r, me, _ := c.ready()
	for ctx.Err() == nil {
		n, e, _, err := r.NewInvite(me, true, time.Hour)
		if err != nil {
			return
		}
		err = c.callOn(ctx, netURL, me, "POST", "/v1/roster", map[string]any{"account": r.Account, "entry": e}, nil)
		if err == nil {
			r = n
			continue
		}
		if isCode(err, "behind") {
			if l, err := c.fetchList(ctx, netURL, me, wholeList, r.Account); err == nil && l != nil {
				r = l
			}
		}
		sleep(ctx, 20*time.Millisecond)
	}
}

func TestHostedResetBeatsFlood(t *testing.T) {
	h := newHostEnv(t, "Music")
	h.user("ben", true)
	b := h.browser("203.0.113.9").login(netURL, "ben")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	for i, how := range []string{"by hand", "reset"} {
		name := []string{"anna", "eve"}[i]
		anna := h.user(name, false, "Music")
		a := h.browser("203.0.113.8").login(netURL, name)
		nas := a.devices(netURL).Devices[0].ID
		thief := h.pc("Thief", false)
		id := a.addByCode(netURL, thief)
		if err := soon(func() error { _, err := lists(thief.n.a.acct, nas); return err }); err != nil {
			t.Fatal(err)
		}
		go flood(ctx, thief)
		if err := soon(func() error { // it has used up its changes, and takes each new one
			if r, _, _ := h.acct(anna).ready(); len(r.Invites) < 20 {
				return errors.New("no flood")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if how == "by hand" {
			a.want(200, "DELETE", netURL+"/api/app/devices/"+id, nil)
		} else {
			b.want(200, "PATCH", h.resetURL(anna), map[string]any{"password": "a brand new password"})
		}
		if got, err := lists(thief.n.a.acct, nas); err == nil {
			t.Fatal(how, "it still sees", got)
		}
		if r, _, ok := h.acct(anna).ready(); !ok || r.Has(id) || len(r.Invites) > 0 {
			t.Fatal(how, "it is still on the list")
		}
	}
}

// A list someone filled takes no more changes from them, and a reset begins a new one.
func TestHostedResetFullList(t *testing.T) {
	was8MB := crowdedBytes
	crowdedBytes = 1 << 20                      // to be quick
	t.Cleanup(func() { crowdedBytes = was8MB }) // after the server has stopped
	h := newHostEnv(t, "Music")
	ben := h.user("ben", true)
	b := h.browser("203.0.113.9").login(netURL, "ben")
	id := b.addByCode(netURL, h.pc("Thief", false))
	c := h.acct(ben)
	if err := c.refresh(t.Context()); err != nil { // the new device's entry
		t.Fatal(err)
	}
	r, me, _ := c.ready()
	was := r.Account
	// long entries by hand: only their number of bytes matters
	for n := 0; n < crowdedBytes; {
		var e account.Entry
		var err error
		_, e, inv, err := r.NewInvite(me, true, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		var body struct {
			V       int               `json:"v"`
			Account string            `json:"account"`
			Seq     int               `json:"seq"`
			Prev    string            `json:"prev"`
			TS      int64             `json:"ts"`
			Op      string            `json:"op"`
			By      string            `json:"by"`
			Invite  *account.Invite   `json:"invite"`
			Proof   []byte            `json:"proof"`
			Epoch   int               `json:"epoch"`
			Keys    map[string][]byte `json:"keys"`
		}
		_ = json.Unmarshal(e.Body, &body)
		body.Keys[inv.ID()] = make([]byte, 180<<10)
		raw, _ := json.Marshal(body)
		e = account.Entry{Body: raw, Sig: me.SignMsg("roster", raw)}
		if r, err = r.Extend([]account.Entry{e}); err != nil {
			t.Fatal(err)
		}
		n += len(raw)
	}
	if err := h.a.host.srv.CatchUp(was, r.Entries); err != nil {
		t.Fatal(err)
	}
	h.a.markExpel(ben.ID)
	if err := soon(func() error {
		r, _, ok := h.a.acctOf(ben.ID).ready()
		if !ok || r.Account == was || r.Has(id) || len(r.Entries) != 1 {
			return errors.New("not a new list")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	b.addByCode(netURL, h.pc("PC", false))
}

// While the list can't be changed, the devices are cut off all the same.
func TestHostedResetCutsOffAtOnce(t *testing.T) {
	h := newHostEnv(t, "Music")
	h.a.st.set("lan_url", "https://"+h.home)
	ben := h.user("ben", true)
	b := h.browser("203.0.113.9").login(netURL, "ben")
	thief, other := h.pc("Thief", true), h.pc("Laptop", false)
	b.addByCode(netURL, thief)
	oid := b.addByCode(netURL, other)
	nas := b.devices(netURL).Devices[0].ID
	c := h.acct(ben)
	for _, id := range []string{nas, oid} {
		if err := soon(func() error { _, err := lists(thief.n.a.acct, id); return err }); err != nil {
			t.Fatal(err)
		}
	}
	if err := soon(func() error { // without the server in between
		tc := thief.n.a.acct
		p, err := tc.peer(nas)
		if err != nil || p.link() == linkHome {
			return err
		}
		tc.mu.Lock()
		delete(tc.peers, nas) // look for the way again
		tc.mu.Unlock()
		_, _ = lists(tc, nas)
		return errors.New("not connected at home")
	}); err != nil {
		t.Fatal(err)
	}
	h.a.host.srv.Hold(personID(ben), true)
	c.hold(true)
	// over its connection at home, by setting up again, and through the relay to another device
	for _, id := range []string{nas, oid} {
		if got, err := lists(thief.n.a.acct, id); err == nil {
			t.Fatal("it still sees", got)
		}
	}
	_, me, _ := thief.n.a.acct.ready()
	for _, p := range []string{"/v1/roster?after=0", "/v1/devices", "/v1/joins"} {
		if err := thief.n.a.acct.callOn(context.Background(), netURL, me, "GET", p, nil, nil); !isCode(err, "signed_out") {
			t.Fatal(p, err)
		}
	}
	h.a.host.srv.Hold(personID(ben), false)
	c.hold(false)
	if err := soon(func() error { _, err := lists(thief.n.a.acct, nas); return err }); err != nil {
		t.Fatal("not let go:", err)
	}
}

func TestHostedOlderDatabase(t *testing.T) {
	h := newHostEnv(t, "Music")
	ben := h.user("ben", true)
	b := h.browser("203.0.113.9").login(netURL, "ben")
	gone, pc := h.pc("Old PC", false), h.pc("PC", false)
	gid := b.addByCode(netURL, gone)
	b.addByCode(netURL, pc)
	nas := b.devices(netURL).Devices[0].ID
	sees := func(d *device) error {
		return soon(func() error { _, err := lists(d.n.a.acct, nas); return err })
	}
	if err := errors.Join(sees(gone), sees(pc)); err != nil {
		t.Fatal(err)
	}
	backup, err := backupConnect(h.cfg.StateDir, filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	snap := filepath.Join(t.TempDir(), "snap")
	h.stop()
	if out, err := exec.Command("cp", "-a", h.cfg.StateDir, snap).CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
	h.start()
	b.want(200, "DELETE", netURL+"/api/app/devices/"+gid, nil)
	late := b.addByCode(netURL, h.pc("Late PC", false)) // the older one doesn't know it

	check := func(what string) {
		t.Helper()
		if err := sees(pc); err != nil {
			t.Fatal(what, err)
		}
		r, _, ok := h.acct(ben).ready()
		if !ok || r.Has(gid) || !r.Has(late) {
			t.Fatal(what, "not the newer list")
		}
		if got, err := lists(gone.n.a.acct, nas); err == nil {
			t.Fatal(what, "the removed PC sees", got)
		}
		if s := b.devices(netURL); len(s.Devices) != 3 || s.Alert != "" {
			t.Fatalf("%s %+v", what, s)
		}
		b.want(200, "POST", netURL+"/api/app/invites", map[string]any{"hours": 1})
	}

	// only the server's file is an older one: the NAS has the rest
	h.stop()
	db := filepath.Join(h.cfg.StateDir, "connect", "connect.db")
	for _, f := range []string{"-wal", "-shm"} {
		_ = os.Remove(db + f)
	}
	old, _ := os.ReadFile(backup)
	if err := os.WriteFile(db, old, 0o600); err != nil {
		t.Fatal(err)
	}
	h.start()
	check("older connect.db:")
	if err := soon(func() error { // the PC takes the code's entry in, so it has more than the snapshot
		r, _, _ := pc.n.a.acct.ready()
		if l, _, _ := h.acct(ben).ready(); len(r.Entries) != len(l.Entries) {
			return errors.New("the PC is behind")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// the whole folder is: the other devices have the rest
	h.stop()
	_ = os.RemoveAll(h.cfg.StateDir)
	if out, err := exec.Command("cp", "-a", snap, h.cfg.StateDir).CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
	h.start()
	b.login(netURL, "ben")
	check("older state folder:")
}

// The NAS's own keys for a person are gone. A reset still gets rid of the devices.
func TestHostedResetWithoutKeys(t *testing.T) {
	h := newHostEnv(t, "Music")
	ben := h.user("ben", true)
	b := h.browser("203.0.113.9").login(netURL, "ben")
	d := h.pc("PC", false)
	b.addByCode(netURL, d)
	h.stop()
	_ = os.RemoveAll(h.a.host.userDir(personID(ben)))
	h.start()
	if h.a.acctOf(ben.ID).on() {
		t.Fatal("this test needs the account to be stuck")
	}
	h.a.markExpel(ben.ID)
	if err := soon(func() error {
		if !h.a.acctOf(ben.ID).on() || h.a.st.get(expelKey(ben.ID)) != "" {
			return errors.New("still stuck")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if s := b.devices(netURL); len(s.Devices) != 1 {
		t.Fatalf("%+v", s.Devices)
	}
}

// What gives access for longer than a session lasts is asked for once more: everyday things
// with an OK, the rest with the password.
func TestHostedOldSessionAsks(t *testing.T) {
	h := newHostEnv(t, "Music")
	ben := h.user("ben", true)
	anna, carl := h.user("anna", false, "Music"), h.user("carl", false)
	b := h.browser("203.0.113.9").login(netURL, "ben")
	var tok struct{ ID int64 }
	b.want(200, "POST", netURL+"/api/tokens", map[string]any{"name": "a"})
	_ = h.a.st.db.QueryRow(`SELECT id FROM tokens`).Scan(&tok.ID)
	calls := []struct {
		method, path string
		body         any
		asks         string
	}{
		{"POST", "/api/users", map[string]any{"username": "eve", "password": goodPass, "admin": true}, "password"},
		{"PATCH", fmt.Sprintf("/api/users/%d", anna.ID), map[string]any{"password": "attacker password"}, "password"},
		{"PATCH", fmt.Sprintf("/api/users/%d", anna.ID), map[string]any{"admin": true}, "password"},
		{"DELETE", fmt.Sprintf("/api/users/%d", carl.ID), nil, "password"},
		{"POST", "/api/tokens", map[string]any{"name": "x"}, "ok"},
		{"PATCH", fmt.Sprintf("/api/tokens/%d", tok.ID), map[string]any{"scope": map[string]any{"tools": map[string]string{"list_directory": "on"}}}, "ok"},
		{"POST", "/api/devices/pair", map[string]any{}, "ok"},
		{"PUT", "/api/settings", map[string]any{"public_mcp": true}, "ok"},
		{"PUT", "/api/settings", map[string]any{"public_ui": true}, "password"},
	}
	b.old()
	for _, c := range calls {
		if g := b.send(c.method, netURL+c.path, c.body); g.code != 403 || !strings.Contains(g.body, `"code":"`+c.asks+`"`) {
			t.Errorf("%s %s: %d %s", c.method, c.path, g.code, g.body)
		}
	}
	if h.a.adminCount() != 1 || h.a.userCount() != 3 || h.a.publicMCP.Load() || h.a.publicUI.Load() {
		t.Error("something was changed all the same")
	}
	b.want(200, "PUT", netURL+"/api/settings", map[string]any{"public_mcp": false, "public_url": shareURL}) // nothing is opened by these
	if g := b.want(403, "POST", netURL+"/api/app/confirm", map[string]any{"password": "no"}); !strings.Contains(g.body, "wrong") {
		t.Error(g.body)
	}
	b.want(200, "POST", netURL+"/api/app/confirm", map[string]any{"password": goodPass})
	for _, c := range calls {
		b.want(200, c.method, netURL+c.path, c.body)
	}
	// one's own password and second factor have a place that asks for the current ones
	for _, body := range []map[string]any{{"password": "attacker password"}, {"reset_2fa": true}} {
		b.want(400, "PATCH", h.resetURL(ben), body)
	}
	b.want(200, "PATCH", h.resetURL(ben), map[string]any{"admin": true, "disabled": false})
}

func TestHostedKnownBrowsers(t *testing.T) {
	h := newHostEnv(t, "Music")
	ben := h.user("ben", true)
	cookie := func(b *browser) string {
		u, _ := url.Parse(netURL)
		for _, c := range b.c.Jar.Cookies(u) {
			if c.Name == "__Host-burrow_known" {
				return c.Value
			}
		}
		return ""
	}
	b := h.browser("203.0.113.9").login(netURL, "ben")
	was := cookie(b)
	if b.login(netURL, "ben"); was == "" || cookie(b) != was {
		t.Fatal("each sign-in makes another one:", was, cookie(b))
	}
	var known []*browser
	for range 12 {
		known = append(known, h.browser("198.51.100.1").login(netURL, "ben"))
	}
	count := func(pass, code string, each int) (tried int) {
		for _, b := range known {
			for range each {
				if b.try(netURL, "ben", pass, code).code == 401 {
					tried++
				}
			}
		}
		return tried
	}
	if n := count("nope nope nope", "", 6); n != 60 { // of 72
		t.Fatal("wrong passwords by browsers that are known:", n)
	}
	h.a.limiter = newLimiter()
	raw := []byte("12345678901234567890")
	_, _ = h.a.st.exec(`UPDATE users SET totp_secret=? WHERE id=?`, b32.EncodeToString(raw), ben.ID)
	// two-factor sign-in is new, so all of them are strangers again, from one address
	if n := count(goodPass, "000000", 2); n != 10 {
		t.Fatal("codes by browsers from before two-factor sign-in:", n)
	}
	for i, b := range known { // known with it too
		b.want(401, "POST", netURL+"/api/login", map[string]string{"user": "ben", "password": "no", "code": ""})
		_, _ = h.a.st.exec(`UPDATE users SET totp_last=0 WHERE id=?`, ben.ID)
		h.a.limiter = newLimiter()
		if g := b.try(netURL, "ben", goodPass, totpCode(raw, uint64(time.Now().Unix()/30))); g.code != 200 {
			t.Fatal(i, g.code, g.body)
		}
	}
	h.a.limiter = newLimiter()
	if n := count(goodPass, "000000", 3); n != 20 {
		t.Fatal("codes by browsers that are known:", n)
	}
	// a new password, too
	h.a.limiter = newLimiter()
	if err := h.a.setPassword(ben.ID, "a brand new password"); err != nil {
		t.Fatal(err)
	}
	if n := count("nope nope nope", "", 1); n != 8 { // what one new address gets
		t.Fatal("passwords by browsers from before the new one:", n)
	}

	// the browser that changes it stays known
	h.a.limiter = newLimiter()
	_, _ = h.a.st.exec(`UPDATE users SET totp_secret='' WHERE id=?`, ben.ID)
	if g := b.try(netURL, "ben", "a brand new password", ""); g.code != 200 {
		t.Fatal(g.body)
	}
	b.want(200, "POST", netURL+"/api/password", map[string]string{"current": "a brand new password", "new": goodPass})
	req, _ := http.NewRequest("GET", netURL+"/", nil)
	req.AddCookie(&http.Cookie{Name: "burrow_known", Value: cookie(b)})
	if h.a.knownBrowser(req, "ben") == "" {
		t.Fatal("his own browser is a stranger after he changed his password in it")
	}
}

func TestHostedPairingEndsWithReset(t *testing.T) {
	h := newHostEnv(t, "Music")
	h.user("ben", true)
	anna := h.user("anna", false, "Music")
	b, a := h.browser("203.0.113.9").login(netURL, "ben"), h.browser("198.51.100.1").login(netURL, "anna")
	c := &http.Client{Transport: h.tr}
	pair := func() string {
		var out struct{ Link string }
		a.want(200, "POST", netURL+"/api/devices/pair", map[string]any{}).into(t, &out)
		return out.Link
	}
	if _, code, err := pairWith(t, c, netURL, pair(), "Phone"); err != nil || code != 200 {
		t.Fatal(code, err)
	}
	link := pair()
	b.want(200, "PATCH", h.resetURL(anna), map[string]any{"password": goodPass}) // the same one again
	if _, code, err := pairWith(t, c, netURL, link, "Thief"); err != nil || code != 403 {
		t.Fatal("a code from before the reset:", code, err)
	}
	a.login(netURL, "anna")
	if _, code, err := pairWith(t, c, netURL, pair(), "Phone"); err != nil || code != 200 {
		t.Fatal(code, err)
	}
}

// Everyone at home comes in through the proxy too, when they use the Connect name.
func TestHostedStrangersDontLockHome(t *testing.T) {
	h := newHostEnv(t, "Music")
	h.user("ben", true)
	for i := range 32 {
		h.browser(fmt.Sprintf("198.51.100.%d", i)).try(netURL, "ben", "wrong password", "")
	}
	if g := h.browser("203.0.113.9").try(netURL, "ben", goodPass, ""); g.code != 429 || !strings.Contains(g.body, "address at home") {
		t.Fatal(g.code, g.body)
	}
	if g := h.browser("192.168.5.7").try(netURL, "ben", goodPass, ""); g.code != 200 {
		t.Fatal("locked out at home:", g.code, g.body)
	}
	// behind a proxy that gives everyone a home address, the LAN port still has its own
	for i := range 32 {
		h.browser(fmt.Sprintf("172.17.0.%d", i+1)).try(netURL, "ben", "wrong password", "")
	}
	if g := h.browser("172.17.0.99").try(netURL, "ben", goodPass, ""); g.code != 429 {
		t.Fatal("home addresses have no limit:", g.code)
	}
	if g := h.browser("192.168.5.8").try(homeURL, "ben", goodPass, ""); g.code != 200 {
		t.Fatal("locked out on the LAN port:", g.code, g.body)
	}
}

// A device on the list gives the NAS an entry from the year 2200. Every later one would
// have to be dated after it, and the server takes none like that: nobody could be removed.
func TestHostedListFromTheFuture(t *testing.T) {
	h := newHostEnv(t, "Music")
	ben := h.user("ben", true)
	b := h.browser("203.0.113.9").login(netURL, "ben")
	thief := h.pc("Thief", false)
	id := b.addByCode(netURL, thief)
	tc := thief.n.a.acct
	nas := b.devices(netURL).Devices[0].ID
	if err := soon(func() error { _, err := lists(tc, nas); return err }); err != nil {
		t.Fatal(err)
	}
	r, me, _ := tc.ready()
	_, e, _, err := r.NewInvite(me, true, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]json.RawMessage
	_ = json.Unmarshal(e.Body, &body)
	raw := []byte(strings.Replace(string(e.Body), `"ts":`+string(body["ts"]), `"ts":7258118400`, 1))
	e = account.Entry{Body: raw, Sig: me.SignMsg("roster", raw)}
	if _, err := r.Extend([]account.Entry{e}); err != nil {
		t.Fatal("this test needs an entry the list itself allows:", err)
	}
	p, err := tc.peer(nas)
	if err != nil {
		t.Fatal(err)
	}
	seq, _ := r.Head()
	if err := p.jsonAs(context.Background(), false, "POST", "/api/device/roster", map[string]any{"after": seq, "entries": []account.Entry{e}}, nil); err == nil {
		t.Error("the NAS took it")
	}
	b.want(200, "DELETE", netURL+"/api/app/devices/"+id, nil)
	if r, _, ok := h.acct(ben).ready(); !ok || r.Has(id) {
		t.Fatal("it is still on the list")
	}
}

// Stopped while an account begins again, after its old keys were deleted. The devices of
// the account before leave no rows behind: an older version would let those in.
func TestHostedStoppedBeginningAgain(t *testing.T) {
	h := newHostEnv(t, "Music")
	ben := h.user("ben", true)
	b := h.browser("203.0.113.9").login(netURL, "ben")
	d := h.pc("PC", false)
	b.addByCode(netURL, d)
	nas := b.devices(netURL).Devices[0].ID
	rows := func() (n int) {
		_ = h.a.st.db.QueryRow(`SELECT count(*) FROM devices WHERE acct<>''`).Scan(&n)
		return n
	}
	if err := soon(func() error { _, err := lists(d.n.a.acct, nas); return err }); err != nil || rows() != 1 {
		t.Fatal(err, rows())
	}
	srv, dir := h.a.host.srv, h.a.host.userDir(personID(ben))
	if err := srv.DeletePerson(personID(ben)); err != nil {
		t.Fatal(err)
	}
	h.stop()
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	h.start()
	if s := b.devices(netURL); len(s.Devices) != 1 || rows() != 0 {
		t.Fatalf("%d rows, %+v", rows(), s.Devices)
	}
	if got, err := lists(d.n.a.acct, nas); err == nil {
		t.Fatal("the old device sees", got)
	}
}
