package main

// Burrow Connect, this device's side: signing in, the account's device list, and
// staying in touch with the Connect server (docs/CONNECT.md).
//
// Nothing here runs, listens or connects until someone signs this device in to an
// account (or gives it a join code). Without one, Burrow is what it always was.
//
// The Connect server is treated as a messenger that may lie. What it says about
// who belongs to the account counts only when the signatures check out.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"burrow/internal/account"
	"burrow/internal/product"
)

// connectURL is the Connect server a build signs in to; set with -ldflags, or
// BURROW_CONNECT_URL when running it. serverLocked has the whole order.
var connectURL = ""

const (
	phaseWelcome = "welcome"
	phaseSignin  = "signin"
	phaseApprove = "approve"
	phaseCheck   = "check" // recovered: on the list, but the person hasn't looked at it yet
	phaseReady   = "ready"
	phaseRemoved = "removed"
)

// acctSaved is what survives a restart, in <state>/account.json (0600). The device
// key sits next to it in device.key.
type acctSaved struct {
	Server   string          `json:"server"`
	Account  string          `json:"account"`
	Email    string          `json:"email"`
	Provider string          `json:"provider"`
	Name     string          `json:"name"` // this device's
	Entries  []account.Entry `json:"entries"`
	Recovery bool            `json:"recovery_saved"`
	Removed  bool            `json:"removed"`
	Owner    int64           `json:"owner"` // the local user account devices act as
	Drive    bool            `json:"drive"`
	// JoinBy is the invite this device's key was last used with: trying the same code
	// again must not look like a second device.
	JoinBy string            `json:"join_by,omitempty"`
	Names  map[string]string `json:"names,omitempty"` // last known names of the other devices
	Left   []*left           `json:"left,omitempty"`
	Check  bool              `json:"check,omitempty"` // phaseCheck, across a restart
	// NewCode: the recovery code was used here, so it is time for another.
	NewCode     bool   `json:"new_code,omitempty"`
	CodeNotice  string `json:"code_notice,omitempty"`
	LinksNotice string `json:"links_notice,omitempty"`
	// Chosen is the server the person typed in to sign in to, and Offers how one signs in
	// there. It outlives accounts; Server is the one of the account this device is on.
	Chosen string   `json:"chosen_server,omitempty"`
	Offers []string `json:"chosen_offers,omitempty"`
}

// left is a list this device has done with, although one of its former keys may still be
// on it and no other device could take it off: signed out while offline, or began and
// never heard back. The key is kept for one thing, taking itself off (see tellLeft).
type left struct {
	Server  string `json:"server"`
	Account string `json:"account"`
	Seed    []byte `json:"seed"`
	// The last entry seen, so the server can't have it sign on top of an older list. 0
	// for a list that only this key may have begun: there is nothing to go back to.
	Seq  int    `json:"seq,omitempty"`
	Head string `json:"head,omitempty"`

	busy bool // the sign-in that began the list still runs
}

type plan struct {
	State string `json:"state"`
	Until int64  `json:"until"`
}

type presence struct {
	Name    string   `json:"name"`
	Model   string   `json:"model,omitempty"`
	Version string   `json:"version"`
	LAN     []string `json:"lan,omitempty"`
	Public  string   `json:"public,omitempty"`
	Pins    []string `json:"pins"`
	Tether  string   `json:"tether,omitempty"`
	Host    string   `json:"host,omitempty"`
	Folders int      `json:"folders"`
	Files   int64    `json:"files"`
	Free    int64    `json:"free,omitempty"` // of the disks its folders are on, roughly
	Total   int64    `json:"total,omitempty"`
}

type acctDevice struct {
	ID         string   `json:"id"`
	Kind       string   `json:"kind"`
	Online     bool     `json:"online"`
	LastSeen   int64    `json:"last_seen"`
	Epoch      int      `json:"epoch"`
	Sealed     []byte   `json:"sealed"`
	Cloudflare bool     `json:"cloudflare"` // its connection to the server leads through it
	P          presence `json:"-"`
}

type joinReq struct {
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

type approving struct {
	device account.Public
	kind   string
	digits string
	tries  int
	opened time.Time
}

// acct is this Burrow's membership of an account.
// meReply is /v1/me: what the server says about the account and this device.
type meReply struct {
	Plan  plan `json:"plan"`
	Relay struct {
		Used  int64 `json:"used"`
		Limit int64 `json:"limit"`
	} `json:"relay"`
	Host       string `json:"host"`
	Cloudflare bool   `json:"cloudflare"` // this device's requests to the server lead through it
}

type acct struct {
	a    *App
	dir  string
	me   *account.Identity
	kind string // what this device is: windows, mac, linux, nas
	keys keyStore
	port string // of the LAN listener, for the addresses others are given

	// One of App.hosted: the user it belongs to, and the way to the server in this process.
	uid    int64 // 0: not hosted
	srvURL string
	tr     http.RoundTripper
	life   context.Context // until retire
	end    context.CancelFunc
	copies jobSet         // to and from the user's other devices
	work   sync.WaitGroup // of copies

	mu        sync.Mutex
	s         acctSaved
	roster    *account.Roster
	phase     string
	online    bool
	me2       meReply
	devices   map[string]*acctDevice
	joins     []joinReq
	approvals map[string]*approving
	signin    *signinFlow
	asked     asked
	alert     string          // something about the device list is wrong
	forks     map[string]bool // devices whose list contradicts this one's
	cancel    context.CancelFunc
	subs      map[chan struct{}]bool
	peers     map[string]*peer
	poke      chan struct{} // publish presence now
	relisten  chan struct{} // look for the server now, see hurry
	retunnel  chan struct{} // the server is there again
	hurried   time.Time
	retired   bool       // see retire
	held      bool       // a password reset is still to be carried out here: see hosting.expel
	stuck     string     // why the list can't change any more, for the person
	plainTo   string     // the server whose tunnel only opens without a WebSocket
	stun      []string   // the Connect server's, for direct connections of senders
	told      string     // how announce went last
	telling   sync.Mutex // one announce at a time
	tunneled  bool

	leftMu   sync.Mutex         // one tellLeft at a time
	leftStop context.CancelFunc // of leftSoon

	wayMu    sync.Mutex // one way in or out at a time; never taken by a flow, which may be waited for
	rosterMu sync.Mutex // one roster change or refresh at a time
	hc       *http.Client

	shareTLSOverride func() *tls.Config // tests: a certificate without Let's Encrypt
}

func (a *App) acctPort() string {
	if _, p, err := net.SplitHostPort(a.cfg.Addr); err == nil {
		return p
	}
	return ""
}

func newAcct(a *App, kind string) (*acct, error) {
	return loadAcct(&acct{a: a, dir: a.cfg.StateDir, kind: kind})
}

// loadAcct fills in the rest of c from what its folder holds.
func loadAcct(c *acct) (*acct, error) {
	c.port, c.phase, c.poke = c.a.acctPort(), phaseWelcome, make(chan struct{}, 1)
	c.relisten, c.retunnel = make(chan struct{}, 1), make(chan struct{}, 1)
	c.devices, c.approvals, c.subs = map[string]*acctDevice{}, map[string]*approving{}, map[chan struct{}]bool{}
	c.peers, c.forks = map[string]*peer{}, map[string]bool{}
	if c.life == nil {
		c.life, c.end = context.WithCancel(context.Background())
	}
	if c.keys = c.a.cfg.Keys; c.keys == nil || c.uid != 0 {
		c.keys = keyFile(filepath.Join(c.dir, "device.key"))
	}
	c.hc = &http.Client{Timeout: 30 * time.Second, Transport: serverTransport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if c.tr != nil {
		c.hc.Transport = c.tr
	}
	if b, err := os.ReadFile(filepath.Join(c.dir, "account.json")); err == nil {
		if err := json.Unmarshal(b, &c.s); err != nil {
			return nil, fmt.Errorf("account.json is damaged: %w", err)
		}
	}
	if seed, err := c.keys.load(); err == nil {
		if c.me, err = account.IdentityFromSeed(seed); err != nil {
			return nil, fmt.Errorf("device.key is damaged: %w", err)
		}
	}
	if c.s.Name == "" {
		if c.s.Name = c.a.cfg.Name; c.s.Name == "" {
			c.s.Name = hostName()
		}
	}
	switch {
	case c.s.Removed:
		c.phase = phaseRemoved
	case c.s.Account != "" && c.me != nil && len(c.s.Entries) > 0:
		r, err := account.Verify(c.s.Account, c.s.Entries)
		if err != nil {
			return nil, err
		}
		if r.Has(c.me.ID()) {
			if c.roster, c.phase = r, phaseReady; c.s.Check {
				c.phase = phaseCheck
			}
			c.dropAcctDevices(r, false) // in case it stopped halfway through a removal
		}
	}
	return c, nil
}

func hostName() string {
	h, _ := os.Hostname()
	h, _, _ = strings.Cut(h, ".")
	if h == "" {
		h = "This device"
	}
	return h
}

func platformKind() string {
	switch runtime.GOOS {
	case "windows":
		return "windows"
	case "darwin":
		return "mac"
	}
	return "linux"
}

// ---- saving ----

// keyStore holds the key that is this device on the account's list.
type keyStore interface {
	load() ([]byte, error)
	save(seed []byte) error
	drop()
}

type keyFile string

func (f keyFile) load() ([]byte, error)  { return os.ReadFile(string(f)) }
func (f keyFile) save(seed []byte) error { return writePrivate(string(f), seed) }
func (f keyFile) drop()                  { _ = os.Remove(string(f)) }

// writePrivate replaces a file in one step, readable by this user only.
func writePrivate(p string, b []byte) error {
	tmp := p + ".new"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

var errSave = errors.New("the settings couldn't be saved; the disk may be full")

// save runs with mu held.
func (c *acct) save() error {
	if c.retired {
		return nil
	}
	if c.roster != nil {
		c.s.Entries = c.roster.Entries
	}
	b, _ := json.Marshal(c.s)
	if err := writePrivate(filepath.Join(c.dir, "account.json"), b); err != nil {
		log.Printf("account: could not save: %v", err)
		return errSave
	}
	return nil
}

// newKey gives this device a fresh identity: a removed one can't come back. invite is
// the join code it is for, if any.
func (c *acct) newKey(invite string) error {
	id := account.NewIdentity()
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.keys.save(id.Seed()); err != nil {
		return err
	}
	c.me, c.s.JoinBy = id, invite
	return c.save()
}

// changed tells the UI to look again.
func (c *acct) changed() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for ch := range c.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// onLocked: this device is on an account's list.
func (c *acct) onLocked() bool {
	return (c.phase == phaseReady || c.phase == phaseCheck) && c.roster != nil
}

func (c *acct) on() bool {
	_, _, ok := c.listed()
	return ok
}

// listed returns the verified list when this device is on one. Whatever deals with
// other devices uses ready instead.
func (c *acct) listed() (*account.Roster, *account.Identity, bool) {
	if c == nil {
		return nil, nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.onLocked() {
		return nil, nil, false
	}
	return c.roster, c.me, true
}

// ready returns the verified list when this device works with the others on it. After a
// recovery it doesn't until the person has looked at the list: the server may have left
// out a removal made after the code (docs/CONNECT.md section 3).
func (c *acct) ready() (*account.Roster, *account.Identity, bool) {
	if c == nil {
		return nil, nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.phase != phaseReady || c.roster == nil || c.held {
		return nil, nil, false
	}
	return c.roster, c.me, true
}

// ---- talking to the Connect server ----

type connectErr struct {
	Status int
	Code   string `json:"code"`
	Msg    string `json:"error"`
}

func (e *connectErr) Error() string {
	if e.Msg != "" {
		return e.Msg
	}
	return fmt.Sprintf("%s answered with error %d", product.Connect, e.Status)
}

func isCode(err error, code string) bool {
	var ce *connectErr
	return errors.As(err, &ce) && ce.Code == code
}

func isStatus(err error, status int) bool {
	var ce *connectErr
	return errors.As(err, &ce) && ce.Status == status
}

var errConnectDown = errors.New("can't reach " + product.Connect + "; check the internet connection")

// call sends a signed request to this account's server. in and out may be nil.
// call asks the server of the account this device is on.
func (c *acct) call(ctx context.Context, by *account.Identity, method, path string, in, out any) error {
	srv := c.serverFor(by)
	if srv == "" {
		return account.ErrNotIn
	}
	return c.callOn(ctx, srv, by, method, path, in, out)
}

func (c *acct) callOn(ctx context.Context, srv string, by *account.Identity, method, path string, in, out any) error {
	if srv == "" {
		return errNoServer
	}
	var body []byte
	if in != nil {
		body, _ = json.Marshal(in)
	}
	req, err := http.NewRequestWithContext(ctx, method, srv+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if by != nil {
		by.SignRequest(req, body, false)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errConnectDown
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return errConnectDown
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		ce := &connectErr{Status: resp.StatusCode}
		_ = json.Unmarshal(b, ce)
		return ce
	}
	if resp.StatusCode == http.StatusAccepted {
		return &connectErr{Status: 202, Code: "waiting"}
	}
	if out != nil {
		return json.Unmarshal(b, out)
	}
	return nil
}

type rosterReply struct {
	Account string          `json:"account"`
	Entries []account.Entry `json:"entries"`
}

// refresh fetches new entries and accepts them only if they continue the list this
// device already has.
func (c *acct) refresh(ctx context.Context) error {
	c.rosterMu.Lock()
	defer c.rosterMu.Unlock()
	return c.refreshLocked(ctx)
}

func (c *acct) refreshLocked(ctx context.Context) error {
	r, me, ok := c.listed()
	if !ok {
		return account.ErrNotIn
	}
	seq, _ := r.Head()
	var rep rosterReply
	if err := c.call(ctx, me, "GET", fmt.Sprintf("/v1/roster?after=%d", seq), nil, &rep); err != nil {
		if isCode(err, "unknown_device") || isStatus(err, 401) {
			// The server doesn't know this device. Only a signed entry can remove it, so
			// say so and keep working at home.
			c.setAlert(product.Connect + " no longer recognizes this device. If you deleted the account or started it over, sign out here and sign in again.")
		}
		return err
	}
	if len(rep.Entries) == 0 {
		return nil
	}
	n, err := r.Extend(rep.Entries)
	if err != nil {
		c.setAlert(product.Connect + " sent a device list that doesn't check out. This device keeps using the last good one.")
		log.Printf("account: refused a device list from the server: %v", err)
		return err
	}
	c.adopt(n)
	return nil
}

const alertStartedOver = "This account was started over on another device, so this device no longer belongs to it. Sign out here, then sign in again."

// whyRefused finds out why the server turned this device away: it was removed (a
// signed entry says so), or the account has a new list that this one isn't on. The
// server's word alone removes nothing; the device keeps its keys and says what it saw.
func (c *acct) whyRefused(ctx context.Context) {
	if c.refresh(ctx) != nil {
		return
	}
	r, me, ok := c.listed()
	if !ok {
		return
	}
	var rep rosterReply
	if c.call(ctx, me, "GET", wholeList, nil, &rep) != nil {
		return
	}
	if _, err := r.Update(rep.Entries); errors.Is(err, account.ErrRollback) {
		c.setAlert(alertStartedOver)
	}
}

func (c *acct) noticeLinks(s string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	if c.s.LinksNotice != s {
		c.s.LinksNotice = s
		_ = c.save()
	}
	c.mu.Unlock()
	c.changed()
}

func (c *acct) setAlert(s string) {
	c.mu.Lock()
	was := c.alert
	c.alert = s
	c.mu.Unlock()
	if was != s {
		c.changed()
	}
}

// adopt makes n the list in use, and cuts off whoever is no longer on it.
func (c *acct) adopt(n *account.Roster) {
	c.mu.Lock()
	if c.retired {
		c.mu.Unlock()
		return
	}
	epochChanged := c.roster == nil || c.roster.Epoch != n.Epoch
	if c.roster != nil && c.roster.Recovery.ID() != n.Recovery.ID() {
		had := c.s.Recovery || c.roster.HasCode()
		c.s.Recovery, c.s.CodeNotice = false, "" // the code someone wrote down no longer works
		switch {
		case n.HasRecovery() && c.me != nil && n.RecoveryBy() != c.me.ID():
			c.s.CodeNotice = "The recovery code was replaced on " + c.nameLocked(n.RecoveryBy()) + ". If that wasn't you, remove that device now."
			c.s.NewCode = false
		case !n.HasRecovery() && had && c.me != nil && n.Devices[c.me.ID()].Manager:
			c.s.CodeNotice = "Your recovery code stopped working, because the device that made it was removed. Make a new one in Settings."
		case !n.HasRecovery() && had:
			c.s.CodeNotice = "Your recovery code stopped working, because the device that made it was removed. Make a new one on a computer or phone."
		}
	}
	c.roster = n
	gone := c.me != nil && !n.Has(c.me.ID())
	if gone {
		c.phase = phaseRemoved
		c.s.Removed, c.s.Check = true, false
		c.online = false
	}
	alone := c.phase == phaseCheck && len(n.Devices) == 1 && c.checkedLocked() == nil // nothing left to look at
	for id := range c.forks {
		if !n.Has(id) {
			delete(c.forks, id)
		}
	}
	for id := range c.peers {
		if !n.Has(id) || gone {
			c.peers[id].close()
			delete(c.peers, id)
		}
	}
	_ = c.save()
	cancel := c.cancel
	c.mu.Unlock()
	c.dropAcctDevices(n, gone)
	if gone {
		log.Print("account: this device was removed from the account")
		if cancel != nil {
			cancel()
		}
	} else if alone {
		c.start()
	} else if epochChanged {
		c.publishSoon()
	}
	c.changed()
}

// nameLocked is what to call a device in a message; mu is held.
func (c *acct) nameLocked(id string) string {
	if d := c.devices[id]; d != nil && d.P.Name != "" {
		return d.P.Name
	}
	if n := c.s.Names[id]; n != "" {
		return n
	}
	return "another device"
}

// dropAcctDevices ends the access of account devices that are no longer listed. It
// takes turns with enrollments, so none can slip in behind it.
func (c *acct) dropAcctDevices(r *account.Roster, all bool) {
	a := c.a
	enrollMu.Lock()
	defer enrollMu.Unlock()
	q, args := `SELECT id,acct FROM devices WHERE acct<>''`, []any{}
	if c.uid != 0 { // the other users' devices are on lists of their own
		q, args = q+` AND user_id=?`, append(args, c.uid)
	}
	rows, err := a.st.db.Query(q, args...)
	if err != nil {
		return
	}
	var drop, gone []string
	for rows.Next() {
		var id, dev string
		if rows.Scan(&id, &dev) == nil && (all || !r.Has(dev)) {
			drop, gone = append(drop, id), append(gone, dev)
		}
	}
	rows.Close()
	if !all && len(gone) > 0 {
		n := 0
		for _, dev := range gone {
			var links int
			_ = a.st.db.QueryRow(`SELECT count(*) FROM shares WHERE by_acct=? AND revoked=0 AND (expires=0 OR expires>?)`, dev, now()).Scan(&links)
			n += links
		}
		if n > 0 {
			a.acctOf(c.uid).noticeLinks("A device you removed had made links that still work. Look through Links and turn off the ones you don't want.")
		}
	}
	for _, id := range drop {
		_, _ = a.st.exec(`DELETE FROM devices WHERE id=?`, id)
		a.dropDeviceSessions(id, 0)
	}
	if len(drop) > 0 {
		go a.tether.reconcile()
	}
}

// change signs an entry with make and appends it. If another device was first, it
// takes in that entry and tries again on top.
func (c *acct) change(ctx context.Context, make func(*account.Roster, *account.Identity) (*account.Roster, account.Entry, error)) error {
	c.rosterMu.Lock()
	defer c.rosterMu.Unlock()
	tries := 5
	if c.uid != 0 { // it must win against a device that keeps changing the list, which gets 30 changes in at once
		tries = 50
	}
	for try := 0; ; try++ {
		if err := c.refreshLocked(ctx); err != nil {
			return err
		}
		r, me, ok := c.listed()
		if !ok {
			return account.ErrNotIn
		}
		n, e, err := make(r, me)
		if err != nil {
			return err
		}
		err = c.call(ctx, me, "POST", "/v1/roster", map[string]any{"account": r.Account, "entry": e}, nil)
		if isCode(err, "behind") && try < tries {
			continue
		}
		if errors.Is(err, errConnectDown) { // maybe only the answer got lost
			if seq, hash := n.Head(); c.landed(ctx, seq, hash) {
				return nil
			}
		}
		if err != nil {
			return err
		}
		c.adopt(n)
		return nil
	}
}

// landed looks for an entry this device sent without hearing back.
func (c *acct) landed(ctx context.Context, seq int, hash string) bool {
	for try := 0; try < 3; try++ {
		if c.refreshLocked(ctx) == nil {
			c.mu.Lock()
			r := c.roster // also when the entry was this device's own removal
			c.mu.Unlock()
			return r != nil && r.Contains(seq, hash)
		}
		if !sleep(ctx, time.Second) {
			break
		}
	}
	return false
}

// ---- becoming part of an account ----

var (
	errOnAccount = errors.New("this device is already on an account")
	errStopped   = errors.New("signing in was canceled")
)

// signinFlow is one sign-in, from the browser to the device list. It keeps the key it
// began with: other ways in replace the device's key, and a flow that read it again
// half way would go on as another device.
type signinFlow struct {
	URL      string
	UserCode string
	Err      string
	declined bool // Err is about the approval, not the sign-in
	verifier string
	state    string
	redirect string
	taken    bool // signedIn has its answer

	me  *account.Identity
	srv string
	rd  redeemed
	by  string // the recovery key this device may have been added with

	// The rest is what the approval shows and waits for, under acct.mu.
	cancel  context.CancelFunc
	done    chan struct{} // closed when the approval has ended
	waiting string        // for what: see the constants
	digits  string
	note    string
	ask     string      // what the person has to answer: "", "confirm" or "again"
	answers chan string // yes, no or again
	shown   bool        // the digits were up, so the other device may have added this key
}

const (
	waitConnect = "connect" // for the Connect server
	waitDevice  = "device"  // for another device to approve this one
	waitCode    = "code"    // no device left on the account can: it takes the recovery code
)

// way is how this device got onto a list.
type way struct {
	me              *account.Identity
	srv             string
	email, provider string
	check           bool        // the person has to look at the other devices first
	flow            *signinFlow // nil with a join code
}

func (f *signinFlow) way(check bool) way {
	return way{f.me, f.srv, f.rd.Email, f.rd.Provider, check, f}
}

// enter saves a verified list that has this device on it and goes to work.
func (c *acct) enter(r *account.Roster, w way) error {
	owner := c.uid
	if owner == 0 {
		var err error
		if owner, err = c.a.acctOwner(); err != nil {
			return err
		}
	}
	c.mu.Lock()
	if c.onLocked() {
		c.mu.Unlock()
		return errOnAccount
	}
	if w.flow != nil && c.signin != w.flow {
		c.mu.Unlock()
		return errStopped
	}
	if err := c.keys.save(w.me.Seed()); err != nil {
		c.mu.Unlock()
		return errSave
	}
	was, had := c.s, c.roster
	c.roster = r
	c.s.Account, c.s.Email, c.s.Provider, c.s.Owner, c.s.Removed = r.Account, w.email, w.provider, owner, false
	c.s.Server = w.srv
	c.s.JoinBy, c.s.CodeNotice, c.s.LinksNotice, c.s.Recovery = "", "", "", false
	c.s.Left = without(c.s.Left, w.me) // it did hear back after all
	c.s.Check, c.s.NewCode = w.check && len(r.Devices) > 1, w.check
	if err := c.save(); err != nil {
		c.s, c.roster = was, had
		c.mu.Unlock()
		return err
	}
	c.me, c.signin, c.alert, c.forks = w.me, nil, "", map[string]bool{}
	c.me2, c.devices, c.joins = meReply{}, map[string]*acctDevice{}, nil // of the account before, maybe on another server
	if c.phase = phaseReady; c.s.Check {
		c.phase = phaseCheck
	}
	c.mu.Unlock()
	log.Printf("account: this device joined an account with %d device(s)", len(r.Devices))
	c.start()
	c.changed()
	return nil
}

// allMine ends the check after a recovery: the person says every device in ids is
// theirs. ids is what they were shown, so one that got on the list meanwhile isn't
// waved through.
func (c *acct) allMine(ids []string) error {
	c.mu.Lock()
	if c.phase != phaseCheck {
		c.mu.Unlock()
		return errors.New("there is nothing to check right now")
	}
	var others []string
	for _, id := range c.roster.IDs() {
		if id != c.me.ID() {
			others = append(others, id)
		}
	}
	slices.Sort(ids)
	if !slices.Equal(ids, others) {
		c.mu.Unlock()
		return errListChanged
	}
	err := c.checkedLocked()
	c.mu.Unlock()
	if err != nil {
		return err
	}
	c.start()
	c.changed()
	return nil
}

func (c *acct) checkedLocked() error {
	c.s.Check = false
	if err := c.save(); err != nil {
		c.s.Check = true
		return err
	}
	c.phase = phaseReady
	return nil
}

// acctOwner is the local user the account's devices act as: the first admin, made
// here if Burrow was never set up (its password is random; nobody needs it).
func (a *App) acctOwner() (int64, error) {
	var id int64
	if a.st.db.QueryRow(`SELECT id FROM users WHERE admin=1 AND disabled=0 ORDER BY id LIMIT 1`).Scan(&id) == nil {
		return id, nil
	}
	a.setupMu.Lock()
	defer a.setupMu.Unlock()
	u, err := a.createUser("owner", randToken(24), true)
	if err != nil {
		return 0, err
	}
	if a.st.get("default_expiry_hours") == "" {
		a.st.set("default_expiry_hours", "168")
	}
	a.st.set("setup_done", "1")
	return u.ID, nil
}

type redeemed struct {
	Account  string `json:"account"`
	Email    string `json:"email"`
	Provider string `json:"provider"`
	Devices  int    `json:"devices"`
	// ApproveAt is a page of a server that is a NAS itself, where this device can be let in.
	ApproveAt string `json:"approve_at"`
	Added     bool   `json:"added"` // that NAS put this device on the list already
}

// admitted: the server is a NAS on this account and let this device in. Its word is enough
// for a server the person chose: it has the account's files anyway. For the app's own server,
// which is nobody's NAS, another device has to say so (askApproval).
func (f *signinFlow) admitted(r *account.Roster) bool {
	id := f.me.ID()
	if !f.rd.Added || f.srv == buildServer() || !r.Has(id) {
		return false
	}
	for by, m := range r.Devices {
		if m.Kind == "nas" && r.AddedBy(id, by) {
			_, err := r.Key(f.me, 0)
			return err == nil
		}
	}
	return false
}

// approvePage is ApproveAt, if it is on the server the person signed in to.
func (f *signinFlow) approvePage() string {
	if !strings.HasPrefix(f.rd.ApproveAt, f.srv+"/") {
		return ""
	}
	return f.rd.ApproveAt
}

// fetchList gets a whole list from srv and checks it. It is nil when there is none yet.
func (c *acct) fetchList(ctx context.Context, srv string, by *account.Identity, path, acctID string) (*account.Roster, error) {
	var rep rosterReply
	if err := c.callOn(ctx, srv, by, "GET", path, nil, &rep); err != nil || len(rep.Entries) == 0 {
		return nil, err
	}
	return account.Verify(acctID, rep.Entries)
}

const wholeList = "/v1/roster?after=0"

// begunBy reports whether this list is just the entry with which device id began it.
// With more on it, it would be a list that lived on, and could be an old one.
func begunBy(r *account.Roster, id string) bool {
	return len(r.Entries) == 1 && r.Has(id)
}

// without is l minus what is about me's key.
func without(l []*left, me *account.Identity) []*left {
	seed := me.Seed()
	return slices.DeleteFunc(slices.Clone(l), func(x *left) bool { return bytes.Equal(x.Seed, seed) })
}

// tellLeft takes this device's former keys off the lists nobody else could take them off,
// on one account of srv ("" for all). Without it, the next sign-in would wait for a device
// that no longer exists, and keep starting over from working for a day.
func (c *acct) tellLeft(ctx context.Context, srv, acctID string) error {
	for !c.leftMu.TryLock() { // a canceled sign-in doesn't wait for a slow server
		if !sleep(ctx, 50*time.Millisecond) {
			return ctx.Err()
		}
	}
	defer c.leftMu.Unlock()
	c.mu.Lock()
	var todo []*left
	for _, l := range c.s.Left {
		if !l.busy && (acctID == "" || l.Account == acctID && l.Server == srv) {
			todo = append(todo, l)
		}
	}
	c.mu.Unlock()
	var bad error
	for _, l := range todo {
		me, err := account.IdentityFromSeed(l.Seed)
		if err == nil {
			err = c.takeOff(ctx, l, me)
		}
		if err != nil {
			if bad == nil || passing(err) {
				bad = err
			}
			continue
		}
		c.mu.Lock()
		c.s.Left = slices.DeleteFunc(slices.Clone(c.s.Left), func(x *left) bool { return x == l })
		_ = c.save()
		c.mu.Unlock()
		c.changed()
	}
	return bad
}

func (c *acct) takeOff(ctx context.Context, l *left, me *account.Identity) error {
	for try := 0; ; try++ {
		r, err := c.fetchList(ctx, l.Server, me, wholeList, l.Account)
		if isStatus(err, 401) || err == nil && (r == nil || !r.Has(me.ID())) {
			return nil // the server knows nothing of it, or has it off the list
		}
		if err != nil {
			return err
		}
		if l.Seq > 0 && !r.Contains(l.Seq, l.Head) {
			return account.ErrRollback
		}
		_, e, err := r.Remove(me, me.ID())
		if err != nil {
			return err
		}
		err = c.callOn(ctx, l.Server, me, "POST", "/v1/roster", map[string]any{"account": l.Account, "entry": e}, nil)
		if !isCode(err, "behind") || try >= 5 {
			return err
		}
	}
}

// release ends f's claim on the list it may have begun, once nothing of f runs any more.
func (c *acct) release(f *signinFlow) {
	seed := f.me.Seed()
	c.mu.Lock()
	for _, l := range c.s.Left {
		if bytes.Equal(l.Seed, seed) {
			l.busy = false
		}
	}
	c.mu.Unlock()
	c.leftSoon()
}

// leftSoon keeps trying tellLeft in the background until there is nothing left to tell.
func (c *acct) leftSoon() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.leavingLocked() {
		return
	}
	if c.leftStop != nil {
		c.leftStop()
	}
	ctx, cancel := context.WithCancel(context.Background())
	c.leftStop = cancel
	go func() {
		defer cancel()
		wait := time.Second
		for sleep(ctx, jitter(wait)) {
			err := c.tellLeft(ctx, "", "")
			if wait = min(wait*2, time.Minute); err != nil && !passing(err) && ctx.Err() == nil {
				log.Printf("account: could not take a former key of this device off its list: %v", err)
				wait = time.Hour
			}
			c.mu.Lock()
			more := c.leavingLocked()
			c.mu.Unlock()
			if !more {
				return
			}
		}
	}()
}

// leavingLocked: the Connect server still has to hear that this device left a list.
func (c *acct) leavingLocked() bool {
	return slices.ContainsFunc(c.s.Left, func(l *left) bool { return !l.busy })
}

// startSignin begins signing in through the system browser and returns the address
// to open there. The browser comes back to a one-time page on this machine.
func (c *acct) startSignin(provider string) (string, error) {
	if srv := c.server(); srv != "" && !c.on() { // said here, not by an error page in the browser
		if _, err := c.askServer(context.Background(), srv); err != nil {
			return "", err
		}
	}
	c.wayMu.Lock()
	defer c.wayMu.Unlock()
	if c.on() {
		return "", errOnAccount
	}
	srv := c.server()
	if srv == "" {
		return "", errNoServer
	}
	if f := c.dropFlow(); f != nil {
		c.halt(f)
		c.release(f)
	}
	if err := c.newKey(""); err != nil {
		return "", errors.New("could not save this device's key: " + err.Error())
	}
	back, ln := c.a.cfg.Back, net.Listener(nil)
	if back == "" {
		var err error
		if ln, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
			return "", err
		}
		back = "http://" + ln.Addr().String() + "/signed-in"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	f := &signinFlow{verifier: randToken(32), state: randToken(16), redirect: back, cancel: cancel, srv: srv}
	c.mu.Lock()
	f.me = c.me
	c.mu.Unlock()
	ch := sha256.Sum256([]byte(f.verifier))
	q := url.Values{"device": {f.me.ID()}, "challenge": {base64.RawURLEncoding.EncodeToString(ch[:])}, "redirect": {f.redirect}, "state": {f.state}, "kind": {c.kind}}
	if srv != buildServer() { // see admitted
		q.Set("add", "1")
	}
	f.URL = srv + "/signin"
	if slices.Contains(signinWays, provider) {
		f.URL += "/" + provider // already chosen in the app
	}
	f.URL += "?" + q.Encode()
	c.mu.Lock()
	c.signin, c.phase = f, phaseSignin
	c.mu.Unlock()
	if ln == nil {
		go func() {
			if <-ctx.Done(); errors.Is(ctx.Err(), context.DeadlineExceeded) {
				c.failSignin(f, "Signing in took too long. Try again.", false)
			}
		}()
		c.changed()
		return f.URL, nil
	}
	var once sync.Once
	hs := &http.Server{ReadHeaderTimeout: 10 * time.Second, ErrorLog: quietLog}
	hs.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/signed-in" || r.Host != ln.Addr().String() || !hmacEqual(r.URL.Query().Get("state"), f.state) {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
		msg := "You can close this tab and go back to " + product.Name + "."
		if r.URL.Query().Get("error") != "" {
			msg = "Signing in was canceled. You can close this tab."
		}
		_, _ = io.WriteString(w, `<!doctype html><meta name="viewport" content="width=device-width"><title>`+product.Name+`</title><style>:root{color-scheme:light dark}body{font:17px/1.5 "Nunito Sans",system-ui,sans-serif;display:grid;place-items:center;min-height:100vh;margin:0;background:light-dark(#eef0f4,#16181c);color:light-dark(#23272f,#e6e8ec)}p{max-width:20em;margin:24px;padding:36px 32px;border-radius:24px;background:light-dark(#fff,#212429);text-align:center}</style><p>`+msg)
		once.Do(func() {
			go func() {
				defer cancel()
				code := r.URL.Query().Get("code")
				if code == "" {
					c.failSignin(f, "", false)
					return
				}
				c.redeem(code, f)
			}()
		})
	})
	go func() { _ = hs.Serve(ln) }()
	go func() {
		<-ctx.Done()
		time.Sleep(time.Second) // let the page finish loading
		_ = hs.Close()
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			c.failSignin(f, "Signing in took too long. Try again.", false)
		}
	}()
	c.changed()
	return f.URL, nil
}

// signedIn takes the link the system's sign-in sheet came back with.
func (c *acct) signedIn(link string) error {
	u, err := url.Parse(link)
	if err != nil {
		return errors.New("that isn't an answer to signing in")
	}
	q := u.Query()
	c.mu.Lock()
	f := c.signin
	if f == nil || c.phase != phaseSignin || f.Err != "" || f.taken || !strings.HasPrefix(link, f.redirect+"?") || !hmacEqual(q.Get("state"), f.state) {
		c.mu.Unlock()
		return errors.New("that isn't an answer to signing in")
	}
	f.taken = true
	stop := f.cancel
	c.mu.Unlock()
	stop()
	if q.Get("code") == "" {
		c.failSignin(f, "", false)
		return nil
	}
	go c.redeem(q.Get("code"), f)
	return nil
}

// idleLocked is the phase of a device that isn't on an account and does nothing about it.
func (c *acct) idleLocked() string {
	if c.s.Removed {
		return phaseRemoved
	}
	return phaseWelcome
}

// dropFlow ends the sign-in that is under way and returns it.
func (c *acct) dropFlow() *signinFlow {
	c.mu.Lock()
	f := c.signin
	c.signin = nil
	if f != nil && !c.onLocked() {
		c.phase = c.idleLocked()
	}
	var cancel context.CancelFunc
	if f != nil {
		cancel = f.cancel
	}
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return f
}

func (c *acct) cancelSignin() {
	c.wayMu.Lock()
	defer c.wayMu.Unlock()
	f := c.dropFlow()
	c.changed()
	if f == nil {
		return
	}
	go func() {
		c.halt(f)
		c.release(f)
	}()
}

// halt ends f's approval and waits until it has.
func (c *acct) halt(f *signinFlow) {
	c.mu.Lock()
	cancel, done := f.cancel, f.done
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}

// failSignin ends f with a reason to show, or without one if the person canceled.
func (c *acct) failSignin(f *signinFlow, msg string, declined bool) {
	c.mu.Lock()
	if c.signin == f {
		if c.phase = c.idleLocked(); msg != "" {
			f.Err, f.declined, c.phase = msg, declined, phaseSignin
			f.URL, f.digits, f.note, f.ask = "", "", "", ""
		} else {
			c.signin = nil
		}
	}
	c.mu.Unlock()
	c.release(f)
	c.changed()
}

func (c *acct) redeem(code string, f *signinFlow) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := c.callOn(ctx, f.srv, f.me, "POST", "/v1/signin/redeem", map[string]any{"code": code, "verifier": f.verifier, "device": f.me.Public, "kind": c.kind}, &f.rd); err != nil {
		c.failSignin(f, err.Error(), false)
		return
	}
	c.run(f)
}

var approvalWait = 12 * time.Hour

// run starts f's wait to get on the list: the server knows who this is, now the device
// list decides.
func (c *acct) run(f *signinFlow) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.signin != f {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), approvalWait)
	f.cancel, f.done = cancel, make(chan struct{})
	f.waiting, f.digits, f.note, f.ask, f.answers, f.shown = waitConnect, "", "", "", make(chan string, 1), false
	c.phase = phaseApprove
	go func(done chan struct{}) {
		defer close(done)
		defer cancel()
		c.changed()
		c.getOn(ctx, f)
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			c.mu.Lock()
			msg := "No device approved this one in time. Sign in again."
			if f.shown { // one may have
				msg = "This took too long. " + lookThere
			}
			c.mu.Unlock()
			c.failSignin(f, msg, true)
		}
	}(f.done)
}

// getOn waits until this device is on the account's list, or the person has to do
// something else about it.
func (c *acct) getOn(ctx context.Context, f *signinFlow) {
	id := f.me.ID()
	for ctx.Err() == nil {
		// this device may be the one it would wait for, under the key it signed out with
		if err := c.tellLeft(ctx, f.srv, f.rd.Account); passing(err) {
			c.waitFor(f, waitConnect, sentence(err))
			sleep(ctx, 3*time.Second)
			continue
		}
		r, err := c.fetchList(ctx, f.srv, f.me, wholeList, f.rd.Account)
		switch {
		case err != nil:
		case r == nil || len(r.Devices) == 0: // the account's first device, or the first again
			if r, err = c.beginList(ctx, f, r != nil); err == nil {
				err = c.enter(r, f.way(false))
			}
		case begunBy(r, id): // the answer to an earlier start got lost
			err = c.enter(r, f.way(false))
		case f.by != "" && r.Has(id) && r.AddedBy(id, f.by): // the same with the recovery code
			err = c.enter(r, f.way(true))
		case f.admitted(r):
			err = c.enter(r, f.way(false))
		case !r.HasManager():
			c.waitFor(f, waitCode, "")
			sleep(ctx, 15*time.Second) // someone may use the code on another device
			continue
		default:
			c.waitFor(f, waitDevice, "")
			if c.askApproval(ctx, f) {
				return
			}
			continue
		}
		switch {
		case err == nil:
			return
		case isCode(err, "behind"), isCode(err, "still_used"): // another device was first
			sleep(ctx, time.Second)
		case passing(err):
			c.waitFor(f, waitConnect, sentence(err))
			sleep(ctx, 3*time.Second)
		case ctx.Err() == nil:
			c.failSignin(f, sentence(err), false)
			return
		}
	}
}

// passing reports whether err may be gone in a moment.
func passing(err error) bool {
	var ce *connectErr
	return errors.Is(err, errConnectDown) || errors.As(err, &ce) && (ce.Status == 429 || ce.Status >= 500)
}

func (c *acct) waitFor(f *signinFlow, what, note string) {
	c.mu.Lock()
	same := f.waiting == what && f.note == note && f.digits == ""
	f.waiting, f.note, f.digits = what, note, ""
	c.mu.Unlock()
	if !same {
		c.changed()
	}
}

// beginList starts the account's device list with this device; empty says there is one
// without any device left on it.
func (c *acct) beginList(ctx context.Context, f *signinFlow, empty bool) (*account.Roster, error) {
	// the person gets a recovery code from newRecovery, when they are ready to write it down
	r, _, err := account.Start(f.rd.Account, f.me, c.kind)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	if c.signin != f {
		c.mu.Unlock()
		return nil, errStopped
	}
	c.s.Left = append(without(c.s.Left, f.me), &left{Server: f.srv, Account: f.rd.Account, Seed: f.me.Seed(), busy: true})
	err = c.save()
	c.mu.Unlock()
	if err != nil {
		return nil, err
	}
	path, in := "/v1/roster", map[string]any{"account": f.rd.Account, "entry": r.Entries[0]}
	if empty {
		path, in = "/v1/roster/reset", map[string]any{"entry": r.Entries[0]}
	}
	return r, c.callOn(ctx, f.srv, f.me, "POST", path, in, nil)
}

const lookThere = "Look at Devices on your other device first. If this device is already listed there, remove it. Then sign in again here."

// askApproval runs one attempt of the six-digit approval (internal/account/join.go).
// It reports whether to stop trying.
//
// Once this device has revealed its nonce the attempt is used up, whatever happens
// next: the server knows the digits then, and could make this device try until they
// suit it. So only the person starts another one. And only the person's word that the
// other device accepted these same digits makes this device use the list: the server
// could show it one of its own.
//
// Once the digits were up, the other device may have put this key on the list. If the
// person takes it off there, that key is spent, so the next try is a new sign-in.
func (c *acct) askApproval(ctx context.Context, f *signinFlow) bool {
	nonce := account.Random(account.NonceN)
	var j joinReq
	if err := c.callOn(ctx, f.srv, f.me, "POST", "/v1/joins", map[string]any{"commit": account.Commit(f.me.Public, nonce)}, &j); err != nil {
		switch {
		case ctx.Err() != nil:
			return true
		case isCode(err, "already_on_list"):
			c.failSignin(f, "This device is on your account's list already, but not from this sign-in. "+lookThere, true)
			return true
		case isStatus(err, 403):
			c.failSignin(f, sentence(err), true)
			return true
		}
		c.setNote(f, sentence(err))
		sleep(ctx, 10*time.Second)
		return ctx.Err() != nil
	}
	defer func() {
		dctx, dc := context.WithTimeout(context.Background(), 5*time.Second)
		defer dc()
		_ = c.callOn(dctx, f.srv, f.me, "DELETE", "/v1/joins/"+j.ID, nil, nil)
	}()
	c.setNote(f, "")
	var seen *account.Roster // the list the digits were made from
	for sleep(ctx, 1500*time.Millisecond) {
		if seen != nil {
			if n := c.approvedList(ctx, f, seen); n != nil {
				return c.confirm(ctx, f, n)
			}
		}
		var cur joinReq
		if err := c.callOn(ctx, f.srv, f.me, "GET", "/v1/joins/"+j.ID, nil, &cur); err != nil {
			if !isStatus(err, 404) && !isStatus(err, 403) && !isCode(err, "unknown_device") { // the last: signed out over there
				continue
			}
			if seen == nil { // nobody opened it in time; asking again gives nothing away
				return false
			}
			if n := c.approvedList(ctx, f, seen); n != nil {
				return c.confirm(ctx, f, n)
			}
			if ctx.Err() == nil {
				c.failSignin(f, "The other device said no, or the time ran out. "+lookThere, true)
			}
			return true
		}
		if len(cur.Challenge) != account.NonceN || seen != nil {
			continue
		}
		r, err := c.fetchList(ctx, f.srv, f.me, wholeList, f.rd.Account)
		if errors.Is(err, account.ErrRoster) {
			return !c.again(ctx, f, product.Connect+" sent a device list that doesn't check out.")
		}
		if err != nil || r == nil {
			continue
		}
		seen = r
		_, head := r.Head()
		digits := account.SAS(f.rd.Account, head, f.me.Public, nonce, cur.Challenge)
		if err := c.callOn(ctx, f.srv, f.me, "POST", "/v1/joins/"+j.ID+"/reveal", map[string]any{"nonce": nonce}, nil); err != nil {
			// nobody saw the digits, so nobody can have approved them
			return !c.again(ctx, f, "The connection broke off. Nothing was approved.")
		}
		c.mu.Lock()
		f.digits, f.note, f.shown = digits, "", true
		c.mu.Unlock()
		c.changed()
	}
	return true
}

func (c *acct) setNote(f *signinFlow, msg string) {
	c.mu.Lock()
	f.digits, f.note = "", msg
	c.mu.Unlock()
	c.changed()
}

// await shows the person a question and waits for one of the answers it takes.
func (c *acct) await(ctx context.Context, f *signinFlow, ask, msg string, take ...string) string {
	c.mu.Lock()
	f.ask, f.note = ask, msg
	c.mu.Unlock()
	c.changed()
	defer func() {
		c.mu.Lock()
		f.ask = ""
		c.mu.Unlock()
		c.changed()
	}()
	for {
		select {
		case <-ctx.Done():
			return ""
		case a := <-f.answers:
			if slices.Contains(take, a) {
				return a
			}
		}
	}
}

// again reports whether the person wants another attempt.
func (c *acct) again(ctx context.Context, f *signinFlow, why string) bool {
	return c.await(ctx, f, "again", why, "again") == "again"
}

// confirm asks whether the other device accepted these digits, and only then uses the
// list. It reports whether to stop trying.
func (c *acct) confirm(ctx context.Context, f *signinFlow, n *account.Roster) bool {
	if c.await(ctx, f, "confirm", "", "yes", "no") != "yes" {
		if ctx.Err() == nil {
			// this key may be on a list by now, a false one or the real one: never use it again
			c.failSignin(f, "Then this device wasn't approved, or was shown a device list that isn't yours. It isn't using it. "+lookThere+" Another network or a join code can help.", true)
		}
		return true
	}
	for {
		err := c.enter(n, f.way(false))
		if err == nil || errors.Is(err, errStopped) || errors.Is(err, errOnAccount) || !c.again(ctx, f, sentence(err)) {
			return true
		}
	}
}

// answer passes on what the person tapped.
func (c *acct) answer(a string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	f := c.signin
	if f == nil || c.phase != phaseApprove || !(f.ask == "confirm" && (a == "yes" || a == "no") || f.ask == "again" && a == "again") {
		return errors.New("there is nothing to answer right now")
	}
	select {
	case f.answers <- a:
	default:
	}
	return nil
}

// approvedList is the account's list once it has this device on it, if it continues
// exactly the list the digits were made from.
func (c *acct) approvedList(ctx context.Context, f *signinFlow, seen *account.Roster) *account.Roster {
	var rep rosterReply
	if c.callOn(ctx, f.srv, f.me, "GET", wholeList, nil, &rep) != nil {
		return nil
	}
	r, err := seen.Update(rep.Entries)
	if err != nil || !r.Has(f.me.ID()) {
		return nil
	}
	if _, err := r.Key(f.me, 0); err != nil {
		return nil
	}
	return r
}

func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

// joinCode is what a person copies: BJ-...@account, with #server when it isn't the build's,
// whatever this device was told to use: the other device knows nothing of that.
func (c *acct) joinCode(seed []byte, acctID string) string {
	s := account.EncodeCode(account.JoinPrefix, seed) + "@" + acctID
	if srv := c.server(); srv != buildServer() {
		s += "#" + strings.TrimPrefix(srv, "https://")
	}
	return s
}

// join uses a join code: no sign-in and no approval, since a device of the account
// already gave this code permission to add one device.
func (c *acct) join(ctx context.Context, code string) error {
	code = strings.TrimSpace(code)
	rest, server, hasServer := strings.Cut(code, "#")
	key, acctID, ok := strings.Cut(rest, "@")
	seed, err := account.DecodeCode(account.JoinPrefix, key)
	if !ok || err != nil || acctID == "" {
		return account.ErrCode
	}
	inv, err := account.IdentityFromSeed(seed)
	if err != nil {
		return err
	}
	srv := buildServer() // what a code without a server means, also when another one was chosen here
	if hasServer {
		if srv, ok = serverURL(server); !ok {
			return account.ErrCode
		}
	} else if srv == "" {
		srv = c.server()
	}

	c.wayMu.Lock()
	defer c.wayMu.Unlock()
	if c.on() {
		return errOnAccount
	}
	c.mu.Lock()
	var me *account.Identity
	if c.s.JoinBy == inv.ID() { // tried before with this code: maybe it worked and only the answer was lost
		me = c.me
	}
	f := c.signin
	c.mu.Unlock()
	var r *account.Roster
	if me != nil {
		r = c.listedOn(ctx, srv, me, acctID, inv)
	}
	list := "/v1/invite?account=" + url.QueryEscape(acctID)
	if r == nil { // look before giving up the sign-in that may be under way
		if l, err := c.fetchList(ctx, srv, inv, list, acctID); err != nil {
			return err
		} else if l == nil {
			return errUsedCode
		} else if _, open := l.Invites[inv.ID()]; !open {
			return errUsedCode
		}
	}
	if f != nil {
		c.halt(f)
		if c.on() { // it got there first
			return errOnAccount
		}
		c.dropFlow()
		c.release(f)
		defer c.changed()
	}
	if me == nil {
		if err := c.newKey(inv.ID()); err != nil {
			return err
		}
		c.mu.Lock()
		me = c.me
		c.mu.Unlock()
	}
	if r == nil {
		if r, err = c.addSelf(ctx, srv, me, inv, inv, acctID, list); err != nil {
			return err
		}
	}
	return c.enter(r, way{me: me, srv: srv})
}

var errUsedCode = errors.New("that code was already used, has expired, or belongs to another account")

// addSelf signs me onto the list with by, an invite or the recovery key. asker is who
// the server gives the list to.
func (c *acct) addSelf(ctx context.Context, srv string, me, by, asker *account.Identity, acctID, listURL string) (*account.Roster, error) {
	for try := 0; ; try++ {
		r, err := c.fetchList(ctx, srv, asker, listURL, acctID)
		if err != nil {
			return nil, err
		}
		if r == nil {
			return nil, errUsedCode
		}
		if r.Has(me.ID()) && r.AddedBy(me.ID(), by.ID()) { // an earlier try worked
			return r, nil
		}
		if r.Has(me.ID()) { // approved just now
			return nil, errors.New("this device is on your account's list already")
		}
		inv, invited := r.Invites[by.ID()]
		if !invited && r.Recovery.ID() != by.ID() {
			return nil, errUsedCode
		}
		n, e, err := r.Add(by, me.Public, c.kind, !invited || (inv.Manager && c.kind != "nas"))
		if err != nil {
			return nil, err
		}
		err = c.callOn(ctx, srv, me, "POST", "/v1/roster", map[string]any{"account": acctID, "entry": e}, nil)
		if isCode(err, "behind") && try < 5 {
			continue
		}
		if errors.Is(err, errConnectDown) {
			if r := c.listedOn(ctx, srv, me, acctID, by); r != nil {
				return r, nil
			}
		}
		return n, err
	}
}

// listedOn fetches the list and returns it if me got on it through by, whose proof
// shows the list is the real one.
func (c *acct) listedOn(ctx context.Context, srv string, me *account.Identity, acctID string, by *account.Identity) *account.Roster {
	r, err := c.fetchList(ctx, srv, me, wholeList, acctID)
	if err != nil || r == nil || !r.Has(me.ID()) || !r.AddedBy(me.ID(), by.ID()) {
		return nil
	}
	return r
}

// approving is the sign-in that waits to get on the list.
func (c *acct) approving() *signinFlow {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.phase != phaseApprove {
		return nil
	}
	return c.signin
}

// instead tries another way in for a device that signed in and waits for approval. The
// wait ends first, so the two can't both change things, and goes on if try fails.
func (c *acct) instead(f *signinFlow, check bool, try func() (*account.Roster, error)) error {
	c.halt(f)
	if c.on() {
		return errOnAccount
	}
	r, err := try()
	if err == nil {
		err = c.enter(r, f.way(check))
	}
	if err == nil {
		return nil
	}
	c.mu.Lock()
	shown := f.shown
	c.mu.Unlock()
	if shown { // see askApproval
		c.failSignin(f, strings.TrimSuffix(sentence(err), ".")+". "+lookThere, true)
	} else {
		c.run(f)
	}
	return err
}

// recover adds this signed-in device with the recovery code.
func (c *acct) recover(ctx context.Context, code string) error {
	seed, err := account.DecodeCode(account.RecoveryPrefix, code)
	if err != nil {
		return err
	}
	rec, err := account.IdentityFromSeed(seed)
	if err != nil {
		return err
	}
	c.wayMu.Lock()
	defer c.wayMu.Unlock()
	f := c.approving()
	if f == nil {
		return errors.New("sign in first, then use the recovery code")
	}
	r, err := c.fetchList(ctx, f.srv, f.me, wholeList, f.rd.Account)
	if err != nil {
		return err
	}
	// before giving up the approval that is waiting
	if r == nil || !(r.HasRecovery() && r.Recovery.ID() == rec.ID()) && !r.AddedBy(f.me.ID(), rec.ID()) {
		return errors.New("that isn't this account's current recovery code")
	}
	return c.instead(f, true, func() (*account.Roster, error) {
		f.by = rec.ID() // nothing else of f runs now
		return c.addSelf(ctx, f.srv, f.me, rec, f.me, f.rd.Account, wholeList)
	})
}

// startOver replaces the account's device list with a new one that has only this
// device. Files are untouched, since none were ever stored; the other devices stop
// and need to be signed in again.
func (c *acct) startOver(ctx context.Context) error {
	c.wayMu.Lock()
	defer c.wayMu.Unlock()
	f := c.approving()
	if f == nil {
		return errors.New("sign in first")
	}
	return c.instead(f, false, func() (*account.Roster, error) { return c.beginList(ctx, f, true) })
}

// lastManager reports whether nobody could approve a new device once id is gone.
func lastManager(r *account.Roster, id string) bool {
	return len(r.Devices) > 1 && r.Devices[id].Manager && !othersManage(r, id)
}

func othersManage(r *account.Roster, id string) bool {
	for other, m := range r.Devices {
		if other != id && m.Manager {
			return true
		}
	}
	return false
}

var errLastManager = errors.New("no other device on this account can approve new ones; after signing out here, only the recovery code gets you back in")

// mayLeave refuses when the devices that stay can't let anyone back in, unless the
// person knows.
func (c *acct) mayLeave(knowing bool) error {
	if r, me, ok := c.listed(); ok && !knowing && lastManager(r, me.ID()) {
		return errLastManager
	}
	return nil
}

// leave takes this device off the account and forgets it, also when the server can't be
// reached. Then another device can remove it from the list, or if none could, this one
// keeps its key until it has done so itself.
func (c *acct) leave(ctx context.Context, knowing bool) error {
	c.wayMu.Lock()
	defer c.wayMu.Unlock()
	if f := c.dropFlow(); f != nil {
		c.halt(f)
		c.release(f)
	}
	var err error
	var keep *left
	if c.on() {
		srv := c.server() // the account's; not to be asked for once this device is off it
		if err := c.mayLeave(knowing); err != nil {
			return err
		}
		err = c.change(ctx, func(r *account.Roster, i *account.Identity) (*account.Roster, account.Entry, error) {
			if !knowing && lastManager(r, i.ID()) { // another one left a moment ago
				return nil, account.Entry{}, errLastManager
			}
			return r.Remove(i, i.ID())
		})
		if errors.Is(err, errLastManager) {
			return err
		}
		if r, me, ok := c.listed(); !ok {
			err = nil // removed meanwhile
		} else if err != nil && !othersManage(r, me.ID()) {
			if !isStatus(err, 401) { // else the server has no such device any more
				keep = &left{Server: srv, Account: r.Account, Seed: me.Seed()}
				keep.Seq, keep.Head = r.Head()
			}
			err = nil
		}
	}
	c.mu.Lock()
	if c.cancel != nil {
		c.cancel()
		c.cancel = nil
	}
	for id, p := range c.peers {
		p.close()
		delete(c.peers, id)
	}
	c.s = acctSaved{Name: c.s.Name, Left: c.s.Left, Chosen: c.s.Chosen, Offers: c.s.Offers}
	if keep != nil {
		c.s.Left = append(slices.Clone(c.s.Left), keep)
	}
	c.me, c.roster, c.phase, c.alert, c.online = nil, nil, phaseWelcome, "", false
	c.devices, c.joins, c.forks = map[string]*acctDevice{}, nil, map[string]bool{}
	if len(c.s.Left) > 0 || c.s.Chosen != "" {
		_ = c.save()
	} else {
		_ = os.Remove(filepath.Join(c.dir, "account.json"))
	}
	c.keys.drop()
	c.mu.Unlock()
	c.copies.endAll()
	c.leftSoon()
	c.dropAcctDevices(nil, true)
	c.changed()
	return err
}

// ---- approving others ----

// openJoin starts approving a new device: it answers with this device's challenge,
// which makes the digits appear over there, and waits for the other side's half.
func (c *acct) openJoin(ctx context.Context, id string) error {
	r, me, ok := c.ready()
	if !ok || !r.Devices[me.ID()].Manager {
		return account.ErrManager
	}
	var j joinReq
	if err := c.call(ctx, me, "GET", "/v1/joins/"+id, nil, &j); err != nil {
		return err
	}
	if j.Device.Valid() != nil || len(j.Commit) != sha256.Size || len(j.Challenge) != 0 || len(j.Reveal) != 0 {
		return errors.New("that request can't be used; start again on the new device")
	}
	if err := c.refresh(ctx); err != nil { // both sides must look at the same list
		return err
	}
	if r, me, ok = c.ready(); !ok {
		return account.ErrNotIn
	}
	_, head := r.Head()
	mine := account.Random(account.NonceN)
	if err := c.call(ctx, me, "POST", "/v1/joins/"+id+"/challenge", map[string]any{"nonce": mine}, nil); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	for sleep(ctx, 400*time.Millisecond) {
		var cur joinReq
		if err := c.call(ctx, me, "GET", "/v1/joins/"+id, nil, &cur); err != nil {
			return err
		}
		if len(cur.Reveal) == 0 {
			continue
		}
		// everything but the nonce comes from the first look: nothing may change after the challenge
		if !account.CheckCommit(j.Commit, j.Device, cur.Reveal) {
			_ = c.call(ctx, me, "DELETE", "/v1/joins/"+id, nil, nil)
			return errors.New("the new device's answer doesn't match its request, so it wasn't approved")
		}
		c.mu.Lock()
		c.approvals[id] = &approving{device: j.Device, kind: j.Kind, digits: account.SAS(r.Account, head, j.Device, cur.Reveal, mine), opened: time.Now()}
		c.mu.Unlock()
		return nil
	}
	return errors.New("the new device didn't answer; check that " + product.Name + " is open there")
}

var errListChanged = errors.New("the list of devices just changed; look at it again")

var errApproved = errors.New("this device approved it already")

var errDigits = errors.New("those digits don't match the ones on the new device")

func (c *acct) approve(ctx context.Context, id, digits string) error {
	if err := c.working(); err != nil {
		return err
	}
	digits = strings.Map(func(r rune) rune {
		if r < '0' || r > '9' {
			return -1
		}
		return r
	}, digits)
	c.mu.Lock()
	p := c.approvals[id]
	if p != nil && time.Since(p.opened) > 5*time.Minute {
		delete(c.approvals, id)
		p = nil
	}
	if p != nil && !account.SameSAS(digits, p.digits) {
		p.tries++
		if p.tries >= 3 {
			delete(c.approvals, id)
		}
		c.mu.Unlock()
		if p.tries >= 3 {
			_ = c.deny(ctx, id)
			return errors.New("those digits don't match either, so the request was turned down; start again on the new device")
		}
		return errDigits
	}
	c.mu.Unlock()
	if p == nil {
		return errors.New("that request is gone; start again on the new device")
	}
	err := c.change(ctx, func(r *account.Roster, me *account.Identity) (*account.Roster, account.Entry, error) {
		if id := p.device.ID(); r.Has(id) && r.AddedBy(id, me.ID()) {
			return nil, account.Entry{}, errApproved // an earlier try arrived, only the answer didn't
		}
		return r.Add(me, p.device, p.kind, p.kind != "nas")
	})
	if err != nil && !errors.Is(err, errApproved) {
		return err // the same digits can be sent again
	}
	c.mu.Lock()
	delete(c.approvals, id)
	c.mu.Unlock()
	c.refreshSoon()
	return nil
}

func (c *acct) deny(ctx context.Context, id string) error {
	_, me, ok := c.ready()
	if !ok {
		return account.ErrNotIn
	}
	c.mu.Lock()
	delete(c.approvals, id)
	c.mu.Unlock()
	err := c.call(ctx, me, "DELETE", "/v1/joins/"+id, nil, nil)
	c.loadJoins(ctx)
	return err
}

// working refuses what has to wait until the list was looked at (phaseCheck).
func (c *acct) working() error {
	if _, _, ok := c.ready(); ok {
		return nil
	}
	if c.on() {
		return errors.New("check the devices on your account first")
	}
	return account.ErrNotIn
}

func (c *acct) invite(ctx context.Context, ttl time.Duration) (string, int64, error) {
	if err := c.working(); err != nil {
		return "", 0, err
	}
	var inv *account.Identity
	var exp int64
	err := c.change(ctx, func(r *account.Roster, me *account.Identity) (*account.Roster, account.Entry, error) {
		n, e, i, err := r.NewInvite(me, true, ttl) // a NAS never becomes a manager, whatever the code allows
		if err == nil {
			inv, exp = i, n.Invites[i.ID()].Expires
		}
		return n, e, err
	})
	if err != nil {
		return "", 0, err
	}
	r, _, _ := c.ready()
	return c.joinCode(inv.Seed(), r.Account), exp, nil
}

func (c *acct) removeDevice(ctx context.Context, id string) error {
	return c.change(ctx, func(r *account.Roster, me *account.Identity) (*account.Roster, account.Entry, error) {
		if !r.Devices[me.ID()].Manager {
			return nil, account.Entry{}, account.ErrManager
		}
		return r.Remove(me, id)
	})
}

func (c *acct) newRecovery(ctx context.Context) (string, error) {
	if err := c.working(); err != nil {
		return "", err
	}
	c.mu.Lock()
	c.s.Recovery = false // from here on the old code may be dead, whatever answer arrives
	_ = c.save()
	c.mu.Unlock()
	var rec *account.Identity
	err := c.change(ctx, func(r *account.Roster, me *account.Identity) (*account.Roster, account.Entry, error) {
		n, e, i, err := r.NewRecovery(me)
		rec = i
		return n, e, err
	})
	if err != nil {
		return "", err
	}
	return account.EncodeCode(account.RecoveryPrefix, rec.Seed()), nil
}

// newCodeLocked says why this device should make a recovery code although there may be
// one: it was "used" to get back in, or its maker is "gone" from the list.
func (c *acct) newCodeLocked() string {
	switch r := c.roster; {
	case !r.Devices[c.me.ID()].Manager:
		return ""
	case c.s.NewCode:
		return "used"
	case r.HasCode() && !r.Has(r.RecoveryBy()):
		return "gone"
	}
	return ""
}

// alertLocked is what is wrong with the device list, if anything.
func (c *acct) alertLocked() string {
	if c.stuck != "" {
		return c.stuck
	}
	if c.alert != "" {
		return c.alert
	}
	for _, id := range slices.Sorted(maps.Keys(c.forks)) {
		return sentence(errors.New(c.nameLocked(id))) + " has a different device list than this one, so the two no longer connect. Remove devices you don't recognize, or sign out and in again."
	}
	return ""
}

// setFork notes whether a device's list contradicts this one's.
func (c *acct) setFork(id string, forked bool) {
	c.mu.Lock()
	was := c.forks[id]
	if forked {
		c.forks[id] = true
	} else {
		delete(c.forks, id)
	}
	c.mu.Unlock()
	if was != forked {
		c.changed()
	}
}

// ---- staying in touch ----

// start runs the background work until the device leaves the account.
func (c *acct) start() {
	c.mu.Lock()
	if c.retired {
		c.mu.Unlock()
		return
	}
	if c.cancel != nil {
		c.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	c.cancel, c.online = cancel, false
	working := c.phase == phaseReady
	c.mu.Unlock()
	go c.eventLoop(ctx)
	c.watchNetwork(ctx)
	if working { // else only hear what happens to the list
		if hasFiles(c.kind) {
			go c.tunnelLoop(ctx)
		}
		go c.presenceLoop(ctx)
	}
}

func (c *acct) stop() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cancel != nil {
		c.cancel()
		c.cancel = nil
	}
	if c.leftStop != nil {
		c.leftStop()
	}
	if c.signin != nil && c.signin.cancel != nil {
		c.signin.cancel()
	}
}

func (c *acct) refreshSoon() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		c.catchUp(ctx, "")
	}()
}

// catchUp fetches what an event says changed ("" for everything).
func (c *acct) catchUp(ctx context.Context, what string) {
	_, me, ok := c.listed()
	if !ok {
		return
	}
	if what == "" || what == "roster" {
		_ = c.refresh(ctx)
	}
	if what == "" || what == "plan" {
		c.mu.Lock()
		m := c.me2
		c.mu.Unlock()
		if err := c.call(ctx, me, "GET", "/v1/me", nil, &m); err == nil {
			c.mu.Lock()
			hostChanged := c.me == me && m.Host != c.me2.Host
			if c.me == me {
				c.me2 = m
			}
			c.mu.Unlock()
			if hostChanged {
				c.publishSoon()
			}
		}
	}
	if what == "" || what == "presence" || what == "roster" {
		c.loadDevices(ctx)
	}
	if what == "" || what == "joins" {
		c.loadJoins(ctx)
	}
	if what == "" {
		c.voidExpired(ctx)
	}
	c.changed()
}

// voidExpired cancels join codes whose time is up (see Roster.Expired).
func (c *acct) voidExpired(ctx context.Context) {
	r, me, ok := c.ready()
	if !ok || !r.Devices[me.ID()].Manager || len(r.Expired(time.Now().Add(-time.Minute))) == 0 {
		return
	}
	_ = c.change(ctx, func(r *account.Roster, me *account.Identity) (*account.Roster, account.Entry, error) {
		ids := r.Expired(time.Now().Add(-time.Minute))
		if len(ids) == 0 {
			return nil, account.Entry{}, errors.New("another device did it")
		}
		return r.Void(me, ids...)
	})
}

func (c *acct) loadDevices(ctx context.Context) {
	r, me, ok := c.listed()
	if !ok {
		return
	}
	var ds []*acctDevice
	if c.call(ctx, me, "GET", "/v1/devices", nil, &ds) != nil {
		return
	}
	got := map[string]*acctDevice{}
	for _, d := range ds {
		if !r.Has(d.ID) {
			continue
		}
		// only notes sealed with the current key: a removed device knows the older ones
		if k, err := r.Key(me, 0); err == nil && d.Epoch == r.Epoch && len(d.Sealed) > 0 {
			_ = account.OpenJSON(k, d.Sealed, "presence "+d.ID, &d.P)
		}
		got[d.ID] = d
	}
	c.mu.Lock()
	names := map[string]string{} // kept for devices that haven't sent a new note yet
	for id, d := range got {
		if d.P.Name == "" {
			if old := c.devices[id]; old != nil && old.P.Name != "" {
				d.P = old.P
			} else {
				d.P.Name = c.s.Names[id]
			}
		}
		if d.P.Name != "" {
			names[id] = d.P.Name
		}
	}
	c.devices = got
	if !maps.Equal(names, c.s.Names) {
		c.s.Names = names
		_ = c.save()
	}
	c.mu.Unlock()
	if _, _, ok := c.ready(); !ok || c.uid != 0 { // hosting names no relays, so there is no direct path to allow
		return
	}
	addrs := map[string]string{}
	for id, d := range got {
		if id != me.ID() {
			addrs[id] = d.P.Tether
		}
	}
	c.a.tether.trustAccount(addrs)
}

func (c *acct) loadJoins(ctx context.Context) {
	r, me, ok := c.ready()
	if !ok || !r.Devices[me.ID()].Manager {
		return
	}
	var js []joinReq
	if c.call(ctx, me, "GET", "/v1/joins", nil, &js) == nil {
		c.mu.Lock()
		c.joins = js
		c.mu.Unlock()
	}
}

// serverTransport is for the calls to the Connect server. They share one connection, and
// one that died without a word (the line was cut, the computer slept) is noticed: else
// every call would go on to wait on it, for as long as a quarter of an hour.
var serverTransport http.RoundTripper = func() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DialContext = openLines.dial(&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 15 * time.Second})
	t.HTTP2 = &http.HTTP2Config{SendPingTimeout: 15 * time.Second, PingTimeout: 10 * time.Second}
	return t
}()

// eventLoop listens for changes. While it is connected, "online" is true.
func (c *acct) eventLoop(ctx context.Context) {
	wait := time.Second
	for ctx.Err() == nil {
		began := time.Now()
		err := c.listen(ctx)
		c.mu.Lock()
		if ctx.Err() != nil { // whoever ended this loop has said so, and the next one may be connected already
			c.mu.Unlock()
			return
		}
		c.online = false
		c.mu.Unlock()
		c.changed()
		if err != nil && time.Since(began) < time.Minute {
			wait = min(wait*2, time.Minute)
		} else {
			wait = time.Second
		}
		if !sleepOr(ctx, jitter(wait), c.relisten) {
			return
		}
	}
}

// sleepOr is sleep, cut short by now.
func sleepOr(ctx context.Context, d time.Duration, now <-chan struct{}) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
	case <-now:
	}
	return true
}

func poke(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

// hurry is called when someone needs the server and it wasn't reachable: a line that is
// back after minutes is noticed within seconds then, and not at the next look.
func (c *acct) hurry() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.online || time.Since(c.hurried) < 5*time.Second {
		return
	}
	c.hurried = time.Now()
	poke(c.relisten)
}

// rest is called before the system suspends the app: nothing is expected of this device
// until wake, and the server knows at once that it is away.
func (c *acct) rest() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cancel != nil {
		c.cancel()
		c.cancel = nil
	}
}

// wake is called when the app is back. Connections from before may be dead without a word,
// and the device may be on another network by now, so every way is looked for afresh.
func (c *acct) wake() {
	c.mu.Lock()
	on := c.onLocked()
	for _, p := range c.peers {
		p.afresh()
	}
	c.mu.Unlock()
	c.hc.CloseIdleConnections()
	relayClient.CloseIdleConnections()
	if on {
		c.start()
	}
	c.changed()
}

func jitter(d time.Duration) time.Duration {
	var b [1]byte
	_, _ = rand.Read(b[:])
	return d/2 + d*time.Duration(b[0])/255
}

func (c *acct) listen(ctx context.Context) error {
	_, me, ok := c.listed()
	if !ok {
		return account.ErrNotIn
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	srv := c.serverFor(me)
	if srv == "" {
		return account.ErrNotIn
	}
	req, err := http.NewRequestWithContext(ctx, "GET", srv+"/v1/events", nil)
	if err != nil {
		return err
	}
	me.SignRequest(req, nil, false)
	hc := *c.hc
	hc.Timeout = 0
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		if resp.StatusCode == 401 || resp.StatusCode == 403 {
			c.whyRefused(ctx)
		}
		return fmt.Errorf("events: status %d", resp.StatusCode)
	}
	c.mu.Lock()
	if ctx.Err() != nil {
		c.mu.Unlock()
		return ctx.Err()
	}
	c.online, c.alert = true, ""
	c.mu.Unlock()
	poke(c.retunnel)
	var cfg struct {
		Relays []string `json:"relays"`
		Stun   []string `json:"stun"`
	}
	if _, _, ok := c.ready(); ok && c.call(ctx, nil, "GET", "/v1/config", nil, &cfg) == nil {
		c.mu.Lock()
		c.stun = cfg.Stun[:min(len(cfg.Stun), 4)]
		c.mu.Unlock()
		go c.a.tether.setRelays(cfg.Relays)
	}
	c.catchUp(ctx, "")
	quiet := time.AfterFunc(70*time.Second, cancel) // three missed keepalives: the connection is dead
	defer quiet.Stop()
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		quiet.Reset(70 * time.Second)
		if ev, ok := strings.CutPrefix(sc.Text(), "event:"); ok {
			c.catchUp(ctx, strings.TrimSpace(ev))
		}
	}
	return sc.Err()
}

func (c *acct) publishSoon() { poke(c.poke) }

func (c *acct) presenceLoop(ctx context.Context) {
	last := ""
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		if c.learns() {
			go func() {
				if c.a.checkHomes(ctx) {
					for _, c := range c.a.accts() {
						c.publishSoon()
					}
				}
			}()
		}
		if p := c.myPresence(); p != nil {
			b, _ := json.Marshal(p)
			r, me, ok := c.ready()
			key := ""
			if ok {
				key = fmt.Sprint(r.Epoch, string(b))
			}
			if ok && key != last {
				if k, err := r.Key(me, 0); err == nil {
					pctx, cancel := context.WithTimeout(ctx, 30*time.Second)
					if c.call(pctx, me, "PUT", "/v1/presence", map[string]any{"epoch": r.Epoch, "sealed": account.SealWith(k, b, "presence "+me.ID())}, nil) == nil {
						last = key
					}
					cancel()
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-c.poke:
		}
	}
}

func (c *acct) myPresence() *presence {
	if _, _, ok := c.ready(); !ok {
		return nil
	}
	c.mu.Lock()
	name, host := c.s.Name, c.me2.Host
	c.mu.Unlock()
	st := c.a.idx.Status()
	files := st.Files
	if files > 1000 { // a rounded count is enough, and doesn't republish on every new file
		files = files / 1000 * 1000
	}
	roots := c.a.idx.enabledRoots()
	if c.uid != 0 { // no more than this user can find out on the NAS itself
		u := c.a.activeUser(c.uid)
		roots = slices.DeleteFunc(roots, func(r string) bool { return u == nil || !u.canReach(r, permRead) })
		if u == nil || !u.Admin {
			files = 0
		}
	}
	free, total := c.a.disks()
	if step := total / 100; step > 0 { // a hundredth is enough, and doesn't republish all the time
		free = free / step * step
	}
	if c.uid != 0 && files == 0 {
		free, total = 0, 0
	}
	return &presence{Name: name, Model: runtime.GOOS + "/" + runtime.GOARCH, Version: version, LAN: c.lanAddrs(), Pins: c.a.certPins(),
		Tether: c.a.tether.address(), Host: host, Folders: len(roots), Files: files, Free: free, Total: total}
}

var _, cgnat, _ = net.ParseCIDR("100.64.0.0/10") // VPNs such as Tailscale

// ownNetwork: this is a container with a network of its own, which has nothing but
// eth0 and the like. With --network host it sees the machine's real interfaces.
func ownNetwork() bool {
	if _, err := os.Stat("/.dockerenv"); err != nil {
		return false
	}
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if i.Flags&net.FlagLoopback == 0 && !strings.HasPrefix(i.Name, "eth") {
			return false
		}
	}
	return true
}

// ---- links on this device's share hostname ----

// linkURL is the address of a share link, as people get it.
func (a *App) linkURL(r *http.Request, id string) string { return a.linkOn(a.baseURL(r), id) }

// linkOn: a link on this device's share hostname goes through the Connect server's
// /l page, which can say "that computer is asleep". What follows the # stays in the
// visitor's browser.
func (a *App) linkOn(base, id string) string {
	if h := a.acct.shareHost(); h != "" && base == "https://"+h {
		return a.acct.server() + "/l#" + h + "/" + id
	}
	return base + "/s/" + id
}

func (c *acct) shareHost() string {
	if _, _, ok := c.ready(); !ok {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.me2.Host
}
