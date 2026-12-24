package main

// Burrow Connect, this device's side: signing in, the account's device list, and
// staying in touch with the Connect server (docs/CONNECT.md).
//
// Nothing here runs, listens or connects until someone signs this Burrow in to an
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
)

// connectURL is the Connect server a build signs in to; set with -ldflags, or
// BURROW_CONNECT_URL when running it.
var connectURL = ""

const (
	phaseWelcome = "welcome"
	phaseSignin  = "signin"
	phaseApprove = "approve"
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
	Notice string            `json:"notice,omitempty"`
	About  string            `json:"about,omitempty"` // what Notice is about: recovery or links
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
}

type acctDevice struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"`
	Online   bool     `json:"online"`
	LastSeen int64    `json:"last_seen"`
	Epoch    int      `json:"epoch"`
	Sealed   []byte   `json:"sealed"`
	P        presence `json:"-"`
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
type acct struct {
	a    *App
	dir  string
	me   *account.Identity
	kind string // what this device is: windows, mac, linux, nas
	port string // of the LAN listener, for the addresses others are given

	mu     sync.Mutex
	s      acctSaved
	roster *account.Roster
	phase  string
	online bool
	me2    struct { // from /v1/me
		Plan  plan `json:"plan"`
		Relay struct {
			Used  int64 `json:"used"`
			Limit int64 `json:"limit"`
		} `json:"relay"`
		Host string `json:"host"`
	}
	devices   map[string]*acctDevice
	joins     []joinReq
	approvals map[string]*approving
	signin    *signinFlow
	digits    string // shown on this device while it waits to be approved
	digitsErr string
	ask       string      // what the person has to answer: "", "confirm" or "again"
	answers   chan string // yes, no or again
	alert     string      // something about the device list is wrong
	cancel    context.CancelFunc
	subs      map[chan struct{}]bool
	peers     map[string]*peer
	poke      chan struct{} // publish presence now

	rosterMu sync.Mutex // one roster change or refresh at a time
	hc       *http.Client

	shareTLSOverride func() *tls.Config // tests: a certificate without Let's Encrypt
}

type signinFlow struct {
	URL      string
	UserCode string
	Err      string
	verifier string
	state    string
	redirect string
	cancel   context.CancelFunc
}

func (a *App) acctPort() string {
	if _, p, err := net.SplitHostPort(a.cfg.Addr); err == nil {
		return p
	}
	return ""
}

func newAcct(a *App, kind string) (*acct, error) {
	c := &acct{a: a, dir: a.cfg.StateDir, kind: kind, port: a.acctPort(), phase: phaseWelcome,
		devices: map[string]*acctDevice{}, approvals: map[string]*approving{}, subs: map[chan struct{}]bool{}, peers: map[string]*peer{},
		poke: make(chan struct{}, 1),
		hc:   &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	if b, err := os.ReadFile(filepath.Join(c.dir, "account.json")); err == nil {
		if err := json.Unmarshal(b, &c.s); err != nil {
			return nil, fmt.Errorf("account.json is damaged: %w", err)
		}
	}
	if seed, err := os.ReadFile(filepath.Join(c.dir, "device.key")); err == nil {
		if c.me, err = account.IdentityFromSeed(seed); err != nil {
			return nil, fmt.Errorf("device.key is damaged: %w", err)
		}
	}
	if c.s.Name == "" {
		c.s.Name = hostName()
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
			c.roster, c.phase = r, phaseReady
			a.dropAcctDevices(r, false) // in case it stopped halfway through a removal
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

// save runs with mu held.
func (c *acct) save() error {
	if c.roster != nil {
		c.s.Entries = c.roster.Entries
	}
	b, _ := json.Marshal(c.s)
	if err := writePrivate(filepath.Join(c.dir, "account.json"), b); err != nil {
		log.Printf("account: could not save: %v", err)
		return errors.New("Burrow couldn't save its settings; the disk may be full")
	}
	return nil
}

// newKey gives this device a fresh identity: a removed one can't come back.
func (c *acct) newKey() error {
	id := account.NewIdentity()
	if err := writePrivate(filepath.Join(c.dir, "device.key"), id.Seed()); err != nil {
		return err
	}
	c.mu.Lock()
	c.me = id
	c.mu.Unlock()
	return nil
}

func (c *acct) server() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.serverLocked()
}

func (c *acct) serverLocked() string {
	if c.s.Server != "" {
		return c.s.Server
	}
	return strings.TrimRight(env("BURROW_CONNECT_URL", connectURL), "/")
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

func (c *acct) setPhase(p string) {
	c.mu.Lock()
	c.phase = p
	c.mu.Unlock()
	c.changed()
}

// ready returns the verified list when this device is on an account.
func (c *acct) ready() (*account.Roster, *account.Identity, bool) {
	if c == nil {
		return nil, nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.phase != phaseReady || c.roster == nil {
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
	return fmt.Sprintf("Burrow Connect answered with error %d", e.Status)
}

func isCode(err error, code string) bool {
	var ce *connectErr
	return errors.As(err, &ce) && ce.Code == code
}

func isStatus(err error, status int) bool {
	var ce *connectErr
	return errors.As(err, &ce) && ce.Status == status
}

var errConnectDown = errors.New("can't reach Burrow Connect; check the internet connection")

// call sends a signed request. in and out may be nil.
func (c *acct) call(ctx context.Context, by *account.Identity, method, path string, in, out any) error {
	srv := c.server()
	if srv == "" {
		return errors.New("this copy of Burrow has no Connect server set (BURROW_CONNECT_URL)")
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
	r, me, ok := c.ready()
	if !ok {
		return account.ErrNotIn
	}
	seq, _ := r.Head()
	var rep rosterReply
	if err := c.call(ctx, me, "GET", fmt.Sprintf("/v1/roster?after=%d", seq), nil, &rep); err != nil {
		if isCode(err, "unknown_device") || isStatus(err, 401) {
			// The server doesn't know this device. Only a signed entry can remove it, so
			// say so and keep working at home.
			c.setAlert("Burrow Connect no longer recognizes this device. If you deleted the account or started it over, sign out here and sign in again.")
		}
		return err
	}
	if len(rep.Entries) == 0 {
		return nil
	}
	n, err := r.Extend(rep.Entries)
	if err != nil {
		c.setAlert("Burrow Connect sent a device list that doesn't check out. This device keeps using the last good one.")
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
	r, me, ok := c.ready()
	if !ok {
		return
	}
	var rep rosterReply
	if c.call(ctx, me, "GET", "/v1/roster?after=0", nil, &rep) != nil {
		return
	}
	if _, err := r.Update(rep.Entries); errors.Is(err, account.ErrRollback) {
		c.setAlert(alertStartedOver)
	}
}

func (c *acct) addNotice(s string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	if !strings.Contains(c.s.Notice, s) {
		c.s.Notice = strings.TrimSpace(c.s.Notice + " " + s)
		if c.s.About == "" {
			c.s.About = "links"
		}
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
	epochChanged := c.roster == nil || c.roster.Epoch != n.Epoch
	if c.roster != nil && c.roster.Recovery.ID() != n.Recovery.ID() {
		had := c.s.Recovery || c.roster.HasCode()
		c.s.Recovery, c.s.About = false, "recovery" // the code someone wrote down no longer works
		switch {
		case n.HasRecovery() && c.me != nil && n.RecoveryBy() != c.me.ID():
			c.s.Notice = "The recovery code was replaced on " + c.nameLocked(n.RecoveryBy()) + ". If that wasn't you, remove that device now."
		case !n.HasRecovery() && had:
			c.s.Notice = "Your recovery code stopped working, because the device that made it was removed. Make a new one in Settings."
		default:
			c.s.Notice, c.s.About = "", ""
		}
	}
	c.roster = n
	gone := c.me != nil && !n.Has(c.me.ID())
	if gone {
		c.phase = phaseRemoved
		c.s.Removed = true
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
	c.a.dropAcctDevices(n, gone)
	if gone {
		log.Print("account: this device was removed from the account")
		if cancel != nil {
			cancel()
		}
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
func (a *App) dropAcctDevices(r *account.Roster, all bool) {
	enrollMu.Lock()
	defer enrollMu.Unlock()
	rows, err := a.st.db.Query(`SELECT id,acct FROM devices WHERE acct<>''`)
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
			var c int
			_ = a.st.db.QueryRow(`SELECT count(*) FROM shares WHERE by_acct=? AND revoked=0 AND (expires=0 OR expires>?)`, dev, now()).Scan(&c)
			n += c
		}
		if n > 0 {
			a.acct.addNotice("A device you removed had made links that still work. Look through Links and turn off the ones you don't want.")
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
	for try := 0; ; try++ {
		if err := c.refreshLocked(ctx); err != nil {
			return err
		}
		r, me, ok := c.ready()
		if !ok {
			return account.ErrNotIn
		}
		n, e, err := make(r, me)
		if err != nil {
			return err
		}
		err = c.call(ctx, me, "POST", "/v1/roster", map[string]any{"account": r.Account, "entry": e}, nil)
		if isCode(err, "behind") && try < 5 {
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
			r, _, ok := c.ready()
			return ok && r.Contains(seq, hash)
		}
		if !sleep(ctx, time.Second) {
			break
		}
	}
	return false
}

// ---- becoming part of an account ----

// enter saves a verified list that has this device on it and goes to work.
func (c *acct) enter(r *account.Roster, email, provider, server string) error {
	owner, err := c.a.acctOwner()
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.roster = r
	c.s.Account, c.s.Email, c.s.Provider, c.s.Owner, c.s.Removed = r.Account, email, provider, owner, false
	c.s.Server = server
	c.s.JoinBy, c.s.Notice, c.s.Recovery = "", "", false
	if err := c.save(); err != nil {
		c.roster = nil
		c.mu.Unlock()
		return err
	}
	c.phase, c.alert, c.digits, c.digitsErr, c.ask, c.signin = phaseReady, "", "", "", "", nil
	c.mu.Unlock()
	log.Printf("account: this device joined an account with %d device(s)", len(r.Devices))
	c.start()
	c.changed()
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
}

// startSignin begins signing in through the system browser and returns the address
// to open there. The browser comes back to a one-time page on this machine.
func (c *acct) startSignin(provider string) (string, error) {
	srv := c.server()
	if srv == "" {
		return "", errors.New("this copy of Burrow has no Connect server set (BURROW_CONNECT_URL)")
	}
	if _, _, ok := c.ready(); ok {
		return "", errOnAccount
	}
	c.cancelSignin()
	if err := c.newKey(); err != nil {
		return "", errors.New("could not save this device's key: " + err.Error())
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	f := &signinFlow{verifier: randToken(32), state: randToken(16), redirect: "http://" + ln.Addr().String() + "/signed-in", cancel: cancel}
	ch := sha256.Sum256([]byte(f.verifier))
	q := url.Values{"device": {c.me.ID()}, "challenge": {base64.RawURLEncoding.EncodeToString(ch[:])}, "redirect": {f.redirect}, "state": {f.state}, "kind": {c.kind}}
	f.URL = srv + "/signin"
	if provider == "google" || provider == "apple" {
		f.URL += "/" + provider // already chosen in the app
	}
	f.URL += "?" + q.Encode()
	c.mu.Lock()
	c.signin, c.phase = f, phaseSignin
	c.mu.Unlock()
	var once sync.Once
	hs := &http.Server{ReadHeaderTimeout: 10 * time.Second, ErrorLog: quietLog}
	hs.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/signed-in" || r.Host != ln.Addr().String() || !hmacEqual(r.URL.Query().Get("state"), f.state) {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
		msg := "You can close this tab and go back to Burrow."
		if r.URL.Query().Get("error") != "" {
			msg = "Signing in was canceled. You can close this tab."
		}
		_, _ = io.WriteString(w, `<!doctype html><meta name="viewport" content="width=device-width"><title>Burrow</title><style>:root{color-scheme:light dark}body{font:17px/1.5 system-ui;display:grid;place-items:center;min-height:90vh;margin:0 24px;text-align:center}</style><p>`+msg)
		once.Do(func() {
			go func() {
				defer cancel()
				code := r.URL.Query().Get("code")
				if code == "" {
					c.failSignin(f, "")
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
			c.failSignin(f, "Signing in took too long. Try again.")
		}
	}()
	c.changed()
	return f.URL, nil
}

var errOnAccount = errors.New("this device is already on an account")

func (c *acct) cancelSignin() {
	c.mu.Lock()
	if c.phase == phaseReady {
		c.mu.Unlock()
		return
	}
	f := c.signin
	c.signin = nil
	if c.phase == phaseSignin || c.phase == phaseApprove {
		c.phase = phaseWelcome
	}
	c.digits, c.digitsErr, c.ask = "", "", ""
	c.mu.Unlock()
	if f != nil {
		f.cancel()
	}
	c.changed()
}

func (c *acct) failSignin(f *signinFlow, msg string) {
	c.mu.Lock()
	if c.signin == f {
		if c.phase = phaseWelcome; msg != "" {
			f.Err, c.phase = msg, phaseSignin
			f.URL = ""
		} else {
			c.signin = nil
		}
	}
	c.mu.Unlock()
	c.changed()
}

func (c *acct) redeem(code string, f *signinFlow) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	var out redeemed
	err := c.call(ctx, c.me, "POST", "/v1/signin/redeem", map[string]any{"code": code, "verifier": f.verifier, "device": c.me.Public, "kind": c.kind}, &out)
	if err != nil {
		c.failSignin(f, err.Error())
		return
	}
	c.signedIn(out)
}

// signedIn: the server knows who this is. Now the device list decides.
func (c *acct) signedIn(rd redeemed) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Hour)
	c.mu.Lock()
	c.s.Email, c.s.Provider = rd.Email, rd.Provider
	c.phase, c.digits, c.digitsErr, c.ask = phaseApprove, "", "", ""
	c.answers = make(chan string, 1)
	if c.signin == nil {
		c.signin = &signinFlow{}
	}
	c.signin.cancel = cancel
	srv := c.serverLocked()
	c.mu.Unlock()
	defer cancel()
	c.changed()

	var rep rosterReply
	if err := c.call(ctx, c.me, "GET", "/v1/roster?after=0", nil, &rep); err != nil {
		c.approveErr(err.Error())
		return
	}
	if len(rep.Entries) == 0 { // the account's first device
		r, rec, err := account.Start(rd.Account, c.me, c.kind)
		if err == nil {
			err = c.call(ctx, c.me, "POST", "/v1/roster", map[string]any{"account": rd.Account, "entry": r.Entries[0]}, nil)
		}
		if err == nil {
			_ = rec // the person gets a recovery code from newRecovery, when they are ready to write it down
			err = c.enter(r, rd.Email, rd.Provider, srv)
		}
		if err != nil {
			c.approveErr(err.Error())
		}
		return
	}
	for ctx.Err() == nil {
		if done := c.askApproval(ctx, rd, srv); done {
			return
		}
	}
}

func (c *acct) approveErr(msg string) {
	c.mu.Lock()
	c.digits, c.digitsErr = "", msg
	c.mu.Unlock()
	c.changed()
}

// askApproval runs one attempt of the six-digit approval (internal/account/join.go).
// It reports whether to stop trying.
//
// Once this device has revealed its nonce the attempt is used up, whatever happens
// next: the server knows the digits then, and could make this device try until they
// suit it. So only the person starts another one. And only the person's word that the
// other device said yes makes this device use the list: the server could show it one
// of its own.
func (c *acct) askApproval(ctx context.Context, rd redeemed, srv string) bool {
	nonce := account.Random(account.NonceN)
	var j joinReq
	if err := c.call(ctx, c.me, "POST", "/v1/joins", map[string]any{"commit": account.Commit(c.me.Public, nonce)}, &j); err != nil {
		if ctx.Err() == nil {
			c.approveErr(err.Error())
			sleep(ctx, 10*time.Second)
		}
		return ctx.Err() != nil
	}
	defer func() {
		dctx, dc := context.WithTimeout(context.Background(), 5*time.Second)
		defer dc()
		_ = c.call(dctx, c.me, "DELETE", "/v1/joins/"+j.ID, nil, nil)
	}()
	c.approveErr("")
	var seen *account.Roster // the list the digits were made from
	for sleep(ctx, 1500*time.Millisecond) {
		if seen != nil {
			if n := c.approvedList(ctx, rd, seen); n != nil {
				return c.confirm(ctx, n, rd, srv)
			}
		}
		var cur joinReq
		if err := c.call(ctx, c.me, "GET", "/v1/joins/"+j.ID, nil, &cur); err != nil {
			if !isStatus(err, 404) {
				continue
			}
			if seen == nil { // nobody opened it in time; asking again gives nothing away
				return false
			}
			if n := c.approvedList(ctx, rd, seen); n != nil {
				return c.confirm(ctx, n, rd, srv)
			}
			return !c.again(ctx, "The other device said no, or the time ran out.")
		}
		if len(cur.Challenge) != account.NonceN || seen != nil {
			continue
		}
		var rep rosterReply
		if c.call(ctx, c.me, "GET", "/v1/roster?after=0", nil, &rep) != nil {
			continue
		}
		r, err := account.Verify(rd.Account, rep.Entries)
		if err != nil {
			return !c.again(ctx, "Burrow Connect sent a device list that doesn't check out.")
		}
		seen = r
		_, head := r.Head()
		digits := account.SAS(rd.Account, head, c.me.Public, nonce, cur.Challenge)
		if err := c.call(ctx, c.me, "POST", "/v1/joins/"+j.ID+"/reveal", map[string]any{"nonce": nonce}, nil); err != nil {
			return !c.again(ctx, "The connection broke off. Nothing was approved.")
		}
		c.mu.Lock()
		c.digits, c.digitsErr = digits, ""
		c.mu.Unlock()
		c.changed()
	}
	return true
}

// await shows the person a question and waits for one of the answers it takes.
func (c *acct) await(ctx context.Context, ask, msg string, take ...string) string {
	c.mu.Lock()
	c.ask, c.digitsErr = ask, msg
	if ask == "again" {
		c.digits = ""
	}
	ch := c.answers
	c.mu.Unlock()
	c.changed()
	defer func() {
		c.mu.Lock()
		c.ask = ""
		c.mu.Unlock()
		c.changed()
	}()
	for {
		select {
		case <-ctx.Done():
			return ""
		case a := <-ch:
			if slices.Contains(take, a) {
				return a
			}
		}
	}
}

// again reports whether the person wants another attempt.
func (c *acct) again(ctx context.Context, why string) bool {
	return c.await(ctx, "again", why, "again") == "again"
}

// confirm asks whether the other device said yes, and only then uses the list. It
// reports whether to stop trying.
func (c *acct) confirm(ctx context.Context, n *account.Roster, rd redeemed, srv string) bool {
	if c.await(ctx, "confirm", "", "yes", "no") != "yes" {
		if ctx.Err() != nil {
			return true
		}
		// this key may be on a list by now, a false one or the real one: never use it again
		c.mu.Lock()
		c.signin = &signinFlow{Err: "Then this device wasn't approved, or was shown a device list that isn't yours, so it isn't using it. Look at Devices on your other device and remove anything you don't recognize. Then try again on another network, or use a join code."}
		c.phase, c.digits, c.digitsErr = phaseSignin, "", ""
		c.mu.Unlock()
		c.changed()
		return true
	}
	if err := c.enter(n, rd.Email, rd.Provider, srv); err != nil {
		return !c.again(ctx, sentence(err))
	}
	return true
}

// answer passes on what the person tapped.
func (c *acct) answer(a string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	ok := (c.ask == "confirm" && (a == "yes" || a == "no")) || (c.ask == "again" && a == "again")
	if !ok || c.phase != phaseApprove {
		return errors.New("there is nothing to answer right now")
	}
	select {
	case c.answers <- a:
	default:
	}
	return nil
}

// approvedList is the account's list once it has this device on it, if it continues
// exactly the list the digits were made from.
func (c *acct) approvedList(ctx context.Context, rd redeemed, seen *account.Roster) *account.Roster {
	var rep rosterReply
	if c.call(ctx, c.me, "GET", "/v1/roster?after=0", nil, &rep) != nil {
		return nil
	}
	r, err := seen.Update(rep.Entries)
	if err != nil || r.Account != rd.Account || !r.Has(c.me.ID()) {
		return nil
	}
	if _, err := r.Key(c.me, 0); err != nil {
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

// joinCode is what a person copies: BJ-...@account, with #server when it isn't the default.
func (c *acct) joinCode(seed []byte, acctID string) string {
	s := account.EncodeCode(account.JoinPrefix, seed) + "@" + acctID
	if srv := c.server(); srv != strings.TrimRight(connectURL, "/") {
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
	if hasServer {
		if !strings.Contains(server, "://") {
			server = "https://" + server
		}
		u, err := url.Parse(server)
		if err != nil || u.Host == "" || (u.Scheme != "https" && !isLoopbackHost(u.Hostname())) {
			return account.ErrCode
		}
		c.mu.Lock()
		if c.phase == phaseReady {
			c.mu.Unlock()
			return errors.New("this device is already on an account")
		}
		c.s.Server = u.Scheme + "://" + u.Host
		c.mu.Unlock()
	}
	return c.addSelf(ctx, inv, acctID, "/v1/invite?account="+url.QueryEscape(acctID), "", "")
}

func isLoopbackHost(h string) bool {
	ip := net.ParseIP(h)
	return h == "localhost" || (ip != nil && ip.IsLoopback())
}

// addSelf signs this device onto the list with an invite or the recovery key.
func (c *acct) addSelf(ctx context.Context, by *account.Identity, acctID, listURL, email, provider string) error {
	if _, _, ok := c.ready(); ok {
		return errOnAccount
	}
	asker := by
	if strings.HasPrefix(listURL, "/v1/roster") {
		asker = c.me // signed in, so the server knows this device
	} else {
		c.mu.Lock()
		same := c.me != nil && c.s.JoinBy == by.ID()
		c.mu.Unlock()
		if same { // tried before with this code: maybe it worked and only the answer was lost
			if r := c.listedOn(ctx, acctID, by); r != nil {
				return c.enter(r, email, provider, c.server())
			}
		} else {
			if err := c.newKey(); err != nil {
				return err
			}
			c.mu.Lock()
			c.s.JoinBy = by.ID()
			err := c.save()
			c.mu.Unlock()
			if err != nil {
				return err
			}
		}
	}
	for try := 0; ; try++ {
		var rep rosterReply
		if err := c.call(ctx, asker, "GET", listURL, nil, &rep); err != nil {
			return err
		}
		r, err := account.Verify(acctID, rep.Entries)
		if err != nil {
			return err
		}
		inv, invited := r.Invites[by.ID()]
		if !invited && r.Recovery.ID() != by.ID() {
			return errors.New("that code was already used, has expired, or belongs to another account")
		}
		n, e, err := r.Add(by, c.me.Public, c.kind, !invited || (inv.Manager && c.kind != "nas"))
		if err != nil {
			return err
		}
		err = c.call(ctx, c.me, "POST", "/v1/roster", map[string]any{"account": acctID, "entry": e}, nil)
		if isCode(err, "behind") && try < 5 {
			continue
		}
		if errors.Is(err, errConnectDown) {
			if r := c.listedOn(ctx, acctID, by); r != nil {
				n, err = r, nil
			}
		}
		if err != nil {
			return err
		}
		return c.enter(n, email, provider, c.server())
	}
}

// listedOn fetches the list and returns it if this device got on it through by, whose
// proof shows the list is the real one.
func (c *acct) listedOn(ctx context.Context, acctID string, by *account.Identity) *account.Roster {
	var rep rosterReply
	if c.call(ctx, c.me, "GET", "/v1/roster?after=0", nil, &rep) != nil {
		return nil
	}
	r, err := account.Verify(acctID, rep.Entries)
	if err != nil || !r.Has(c.me.ID()) || !r.AddedBy(c.me.ID(), by.ID()) {
		return nil
	}
	return r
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
	c.mu.Lock()
	phase, email, provider := c.phase, c.s.Email, c.s.Provider
	c.mu.Unlock()
	if phase != phaseApprove {
		return errors.New("sign in first, then use the recovery code")
	}
	var rep rosterReply
	if err := c.call(ctx, c.me, "GET", "/v1/roster?after=0", nil, &rep); err != nil {
		return err
	}
	if r, err := account.Verify(rep.Account, rep.Entries); err != nil {
		return err
	} else if !r.HasRecovery() || r.Recovery.ID() != rec.ID() { // before giving up the approval that is waiting
		return errors.New("that isn't this account's current recovery code")
	}
	c.stopFlow()
	return c.addSelf(ctx, rec, rep.Account, "/v1/roster?after=0", email, provider)
}

// startOver replaces the account's device list with a new one that has only this
// device. Files are untouched, since none were ever stored; the other devices stop
// and need to be signed in again.
func (c *acct) startOver(ctx context.Context) error {
	c.mu.Lock()
	phase, email, provider, me := c.phase, c.s.Email, c.s.Provider, c.me
	c.mu.Unlock()
	if phase != phaseApprove {
		return errors.New("sign in first")
	}
	var rep rosterReply
	if err := c.call(ctx, me, "GET", "/v1/roster?after=0", nil, &rep); err != nil {
		return err
	}
	r, _, err := account.Start(rep.Account, me, c.kind)
	if err != nil {
		return err
	}
	if err := c.call(ctx, me, "POST", "/v1/roster/reset", map[string]any{"entry": r.Entries[0]}, nil); err != nil {
		return err
	}
	c.stopFlow()
	return c.enter(r, email, provider, c.server())
}

func (c *acct) stopFlow() {
	c.mu.Lock()
	f := c.signin
	c.mu.Unlock()
	if f != nil && f.cancel != nil {
		f.cancel()
	}
}

// leave takes this device off the account and forgets it. If the server can't be
// reached the device still forgets; another device can remove it from the list.
func (c *acct) leave(ctx context.Context) error {
	var err error
	if _, me, ok := c.ready(); ok {
		err = c.change(ctx, func(r *account.Roster, i *account.Identity) (*account.Roster, account.Entry, error) {
			if len(r.Devices) == 1 {
				return nil, account.Entry{}, errLastDevice
			}
			return r.Remove(i, me.ID())
		})
		if errors.Is(err, errLastDevice) {
			err = nil // nobody left to tell; signing in again starts from the recovery code or a new list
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
	name := c.s.Name
	c.s = acctSaved{Name: name}
	c.roster, c.me, c.phase, c.alert, c.online = nil, nil, phaseWelcome, "", false
	c.devices, c.joins = map[string]*acctDevice{}, nil
	_ = os.Remove(filepath.Join(c.dir, "account.json"))
	_ = os.Remove(filepath.Join(c.dir, "device.key"))
	c.mu.Unlock()
	c.a.dropAcctDevices(nil, true)
	c.changed()
	return err
}

var errLastDevice = errors.New("last device")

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
	return errors.New("the new device didn't answer; check that Burrow is open there")
}

var errDigits = errors.New("those digits don't match the ones on the new device")

func (c *acct) approve(ctx context.Context, id, digits string) error {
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
	delete(c.approvals, id)
	c.mu.Unlock()
	if p == nil {
		return errors.New("that request is gone; start again on the new device")
	}
	err := c.change(ctx, func(r *account.Roster, me *account.Identity) (*account.Roster, account.Entry, error) {
		return r.Add(me, p.device, p.kind, p.kind != "nas")
	})
	if err != nil {
		return err
	}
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

func (c *acct) invite(ctx context.Context, ttl time.Duration) (string, int64, error) {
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

// ---- staying in touch ----

// start runs the background work until the device leaves the account.
func (c *acct) start() {
	c.mu.Lock()
	if c.cancel != nil {
		c.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	c.cancel = cancel
	c.mu.Unlock()
	go c.eventLoop(ctx)
	go c.tunnelLoop(ctx)
	go c.presenceLoop(ctx)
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
	_, me, ok := c.ready()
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
			hostChanged := m.Host != c.me2.Host
			c.me2 = m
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
	r, me, ok := c.ready()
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

// eventLoop listens for changes. While it is connected, "online" is true.
func (c *acct) eventLoop(ctx context.Context) {
	wait := time.Second
	for ctx.Err() == nil {
		began := time.Now()
		err := c.listen(ctx)
		c.mu.Lock()
		c.online = false
		c.mu.Unlock()
		c.changed()
		if ctx.Err() != nil {
			return
		}
		if err != nil && time.Since(began) < time.Minute {
			wait = min(wait*2, time.Minute)
		} else {
			wait = time.Second
		}
		if !sleep(ctx, jitter(wait)) {
			return
		}
	}
}

func jitter(d time.Duration) time.Duration {
	var b [1]byte
	_, _ = rand.Read(b[:])
	return d/2 + d*time.Duration(b[0])/255
}

func (c *acct) listen(ctx context.Context) error {
	_, me, ok := c.ready()
	if !ok {
		return account.ErrNotIn
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", c.server()+"/v1/events", nil)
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
	c.online, c.alert = true, ""
	c.mu.Unlock()
	var cfg struct {
		Relays []string `json:"relays"`
	}
	if c.call(ctx, nil, "GET", "/v1/config", nil, &cfg) == nil {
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

func (c *acct) publishSoon() {
	select {
	case c.poke <- struct{}{}:
	default:
	}
}

func (c *acct) presenceLoop(ctx context.Context) {
	last := ""
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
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
	return &presence{Name: name, Model: runtime.GOOS + "/" + runtime.GOARCH, Version: version, LAN: c.lanAddrs(), Pins: c.a.certPins(),
		Tether: c.a.tether.address(), Host: host, Folders: len(c.a.idx.enabledRoots()), Files: files}
}

// lanAddrs are the addresses this device has on its own networks.
func (c *acct) lanAddrs() []string {
	if v := c.a.st.get("lan_url"); v != "" {
		return []string{v}
	}
	if c.port == "" || ownNetwork() {
		return nil // a container's own address means nothing outside it; set BURROW_LAN_URL
	}
	var out []string
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 || strings.HasPrefix(i.Name, "docker") || strings.HasPrefix(i.Name, "br-") || strings.HasPrefix(i.Name, "veth") {
			continue
		}
		as, _ := i.Addrs()
		for _, x := range as {
			if n, ok := x.(*net.IPNet); ok && n.IP.To4() != nil && (n.IP.IsPrivate() || cgnat.Contains(n.IP)) {
				out = append(out, "https://"+net.JoinHostPort(n.IP.String(), c.port))
			}
		}
	}
	slices.Sort(out)
	if len(out) > 8 {
		out = out[:8]
	}
	return out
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
