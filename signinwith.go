package main

// Signing in with Google or Apple, when this Burrow is its own Connect server. It works
// under that server's name only, because the providers send people back to one address.
//
// A Google or Apple identity belongs to one user, who can have several. The person links it
// while signed in, or takes an admin's invitation with it. An email address never decides
// who signs in: it can change hands, and it isn't always checked. Someone unknown gets no
// account. (A link for certain people does go by the address, see sharepeople.go.)
//
// What a provider says counts like the password alone. A user with two-factor sign-in is
// still asked for the code, unless they chose otherwise, and what outlives a session still
// asks for the password: a borrowed browser is often signed in to Google too.

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"burrow/internal/broker"
)

// pw and trusted tie a row to the password and the two-factor secret of the time it was
// written. An older version, which doesn't know this table, can change both: a reset there
// has to end these ways in too.
const identityColumns = ` (
  iss TEXT NOT NULL,
  sub TEXT NOT NULL,
  user_id INTEGER NOT NULL,
  provider TEXT NOT NULL,
  email TEXT NOT NULL DEFAULT '',
  pw TEXT NOT NULL,
  trusted TEXT NOT NULL DEFAULT '',
  created INTEGER NOT NULL,
  used INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY(iss, sub)
);
`

const signinSchema = `
CREATE TABLE IF NOT EXISTS identities` + identityColumns + `
CREATE INDEX IF NOT EXISTS identities_user ON identities(user_id);
CREATE TABLE IF NOT EXISTS invitations (hash TEXT PRIMARY KEY, user_id INTEGER NOT NULL UNIQUE, expires INTEGER NOT NULL);
`

const (
	flowTTL   = 10 * time.Minute
	inviteTTL = 7 * 24 * time.Hour
	flowsMax  = 5000
	linksMax  = 20 // of one user
)

var (
	providerIDs  = []string{"google", "apple"}
	providerName = map[string]string{"google": "Google", "apple": "Apple"}
	// variables, so tests can put a stand-in here
	googleSignin = broker.Google
	appleSignin  = broker.Apple
)

// signinWith is nil unless this Burrow runs the Connect server.
type signinWith struct {
	mu    sync.Mutex
	ways  map[string]*providerWay
	flows map[string]*signinFlowWith // by the state sent to the provider
	halts map[string]*halted         // by the browser's cookie

	tickets map[string]ticket // sharepeople.go
}

// providerConf is what an admin gets from Google or Apple.
type providerConf struct {
	ClientID string `json:"client_id"`
	Secret   string `json:"secret,omitempty"`
	TeamID   string `json:"team_id,omitempty"`
	KeyID    string `json:"key_id,omitempty"`
	Key      string `json:"key,omitempty"`
}

type providerWay struct {
	id, from string // from: env, settings, or "" when it isn't set up
	conf     providerConf
	*broker.Outside
	err string
}

type signinFlowWith struct {
	what                           string // login, link, confirm, invite, no-password, no-passwords; or done has it
	way                            *providerWay
	nonce, verifier, browser, next string
	uid                            int64
	session, invite                string // hashes
	at                             string // the Tailscale name it began under, if it did
	expires                        time.Time

	// for a flow that isn't about a user: who came back, or why nobody did ("" when they
	// changed their mind)
	done func(http.ResponseWriter, *http.Request, *broker.Identity)
	stop func(http.ResponseWriter, *http.Request, string)
	tag  string // the state begins with it
}

// halted is a sign-in that stopped on the way: at the authenticator code, or for good.
type halted struct {
	note     string
	uid      int64 // who has to enter a code; 0: nobody
	sig      string
	iss, sub string
	next     string
	expires  time.Time
}

func (a *App) startSigninWith() error {
	if err := manyIdentities(a.st); err != nil {
		return err
	}
	if _, err := a.st.db.Exec(signinSchema + recoverySchema); err != nil {
		return err
	}
	if err := startSharePeople(a.st); err != nil {
		return err
	}
	_, _ = a.st.exec(`ALTER TABLE sessions ADD COLUMN way TEXT NOT NULL DEFAULT ''`) // "duplicate column" means already applied
	for _, t := range []string{"recovery_emails", "resets"} {
		_, _ = a.st.exec(`DELETE FROM ` + t + ` WHERE user_id NOT IN (SELECT id FROM users)`)
	}
	// those of users an older version deleted, so the identity can be linked again
	_, _ = a.st.exec(`DELETE FROM identities WHERE user_id NOT IN (SELECT id FROM users)`)
	_, _ = a.st.exec(`DELETE FROM invitations WHERE expires<? OR user_id NOT IN (SELECT id FROM users)`, now())
	s := &signinWith{ways: map[string]*providerWay{}, flows: map[string]*signinFlowWith{}, halts: map[string]*halted{}, tickets: map[string]ticket{}}
	for _, id := range providerIDs {
		w := a.readWay(id)
		if w.err != "" {
			log.Printf("connect: sign-in with %s is off: %s", providerName[id], w.err)
		}
		s.ways[id] = w
	}
	a.with, a.mail = s, newMailer(a)
	return nil
}

// manyIdentities rebuilds the table of a version that allowed one account of each kind for
// a user. That version goes on working with the new one.
func manyIdentities(st *Store) error {
	var made string
	if err := st.db.QueryRow(`SELECT sql FROM sqlite_master WHERE type='table' AND name='identities'`).Scan(&made); err != nil || !strings.Contains(made, "UNIQUE(user_id, provider)") {
		return nil
	}
	return st.tx(func(tx *sql.Tx) error {
		const columns = `iss,sub,user_id,provider,email,pw,trusted,created,used`
		for _, q := range []string{`CREATE TABLE identities_new` + identityColumns, `INSERT INTO identities_new(` + columns + `) SELECT ` + columns + ` FROM identities`,
			`DROP TABLE identities`, `ALTER TABLE identities_new RENAME TO identities`} {
			if _, err := tx.Exec(q); err != nil {
				return fmt.Errorf("the linked accounts: %w", err)
			}
		}
		return nil
	})
}

// ---- the providers ----

func (c providerConf) empty() bool { return c == providerConf{} }

// confFromEnv reads the lines the separate Connect server uses too.
func confFromEnv(id string) (c providerConf, err error) {
	get := func(k string) string { return env("BURROW_CONNECT_"+k, "") }
	file := func(k string) string {
		f := get(k)
		if f == "" {
			return ""
		}
		b, rerr := os.ReadFile(f)
		if rerr != nil {
			err = fmt.Errorf("BURROW_CONNECT_%s: %w", k, rerr)
		}
		return strings.TrimSpace(string(b))
	}
	if id == "google" {
		c.ClientID, c.Secret = get("GOOGLE_CLIENT_ID"), get("GOOGLE_CLIENT_SECRET")
		if s := file("GOOGLE_CLIENT_SECRET_FILE"); s != "" {
			c.Secret = s
		}
		return c, err
	}
	c.ClientID, c.TeamID, c.KeyID = get("APPLE_SERVICES_ID"), get("APPLE_TEAM_ID"), get("APPLE_KEY_ID")
	c.Key = file("APPLE_KEY_FILE")
	return c, err
}

func confKey(id string) string { return "signin " + id }

func (a *App) readWay(id string) *providerWay {
	w := &providerWay{id: id}
	c, err := confFromEnv(id)
	if err != nil || !c.empty() {
		w.from = "env"
	} else if v := a.st.get(confKey(id)); v != "" {
		w.from = "settings"
		var b []byte
		if b, err = base64.StdEncoding.DecodeString(v); err == nil {
			b, err = a.unseal(b)
		}
		if err == nil {
			err = json.Unmarshal(b, &c)
		}
		if err != nil {
			err = errors.New("what was saved can't be read any more. Enter it again")
		}
	} else {
		return w
	}
	w.conf = c
	if err == nil {
		w.Outside, err = c.open(id)
	}
	if err != nil {
		w.err = sentence(err) + "."
	}
	return w
}

func (c providerConf) open(id string) (*broker.Outside, error) {
	if id == "google" {
		if c.ClientID == "" || c.Secret == "" {
			return nil, errors.New("Google needs both the client ID and the client secret")
		}
		return broker.NewOutside(googleSignin(c.ClientID, c.Secret), nil)
	}
	if c.ClientID == "" || c.TeamID == "" || c.KeyID == "" || c.Key == "" {
		return nil, errors.New("Apple needs the services ID, the team ID, the key ID and the key")
	}
	key, err := broker.ParseAppleKey([]byte(c.Key))
	if err != nil {
		return nil, err
	}
	return broker.NewOutside(appleSignin(c.ClientID, c.TeamID, c.KeyID, key), nil)
}

// way is a provider that is set up, or nil.
func (s *signinWith) way(id string) *providerWay {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if w := s.ways[id]; w != nil && w.Outside != nil {
		return w
	}
	return nil
}

// on lists the providers that are set up.
func (s *signinWith) on() []string {
	out := []string{}
	for _, id := range providerIDs {
		if s.way(id) != nil {
			out = append(out, id)
		}
	}
	return out
}

type providerRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func refs(ids []string) []providerRef {
	out := []providerRef{}
	for _, id := range ids {
		out = append(out, providerRef{id, providerName[id]})
	}
	return out
}

func (a *App) redirectFor(id string) string { return a.host.url + "/signin/" + id + "/callback" }

type providerView struct {
	providerRef
	On       bool   `json:"on"`
	From     string `json:"from"`
	Redirect string `json:"redirect"`
	ClientID string `json:"client_id"`
	TeamID   string `json:"team_id,omitempty"`
	KeyID    string `json:"key_id,omitempty"`
	Secret   bool   `json:"has_secret"`
	Error    string `json:"error,omitempty"`
}

func (a *App) apiProviders(w http.ResponseWriter, r *http.Request) {
	a.with.mu.Lock()
	defer a.with.mu.Unlock()
	out := []providerView{}
	for _, id := range providerIDs {
		p := a.with.ways[id]
		out = append(out, providerView{providerRef{id, providerName[id]}, p.Outside != nil, p.from, a.redirectFor(id),
			p.conf.ClientID, p.conf.TeamID, p.conf.KeyID, p.conf.Secret != "" || p.conf.Key != "", p.err})
	}
	writeJSON(w, out)
}

func (a *App) apiSetProvider(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var in providerConf
	if providerName[id] == "" {
		httpErr(w, 404, "not found")
		return
	}
	var out *broker.Outside
	del := r.Method == http.MethodDelete
	if !del && readJSON(r, &in) != nil {
		httpErr(w, 400, "bad request")
		return
	}
	a.adminMu.Lock() // with unlinking: together they could take someone's last way in
	defer a.adminMu.Unlock()
	a.with.mu.Lock()
	was := a.with.ways[id]
	a.with.mu.Unlock()
	if was.from == "env" {
		httpErr(w, 400, "This comes from the container's settings. Change it there.")
		return
	}
	if del {
		if who := a.onlyWith(id); who != "" {
			httpErr(w, 409, fmt.Sprintf("%s has no other way to sign in than %s. Set a password for them first.", who, providerName[id]))
			return
		}
	} else {
		for _, f := range []*string{&in.ClientID, &in.Secret, &in.TeamID, &in.KeyID, &in.Key} {
			*f = strings.TrimSpace(*f)
		}
		if in.Secret == "" { // never shown, so the page can't send it back
			in.Secret = was.conf.Secret
		}
		if in.Key == "" {
			in.Key = was.conf.Key
		}
		if id == "google" {
			in.TeamID, in.KeyID, in.Key = "", "", ""
		} else {
			in.Secret = ""
		}
		var err error
		if out, err = in.open(id); err != nil {
			httpErr(w, 400, sentence(err)+".")
			return
		}
		if id == "apple" && was.Outside != nil && in.TeamID != was.conf.TeamID { // Apple names people by the team
			if who := a.onlyWith(id); who != "" {
				httpErr(w, 409, fmt.Sprintf("With another team ID %s couldn't sign in any more. Set a password for them first.", who))
				return
			}
		}
	}
	if !a.sure(w, r) {
		return
	}
	if out != nil { // a typing mistake here would lock out everyone without a password
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		no := out.Refused(ctx, a.redirectFor(id))
		cancel()
		if no {
			httpErr(w, 400, providerName[id]+" doesn't accept that client ID with that secret.")
			return
		}
	}
	if del {
		_, _ = a.st.exec(`DELETE FROM settings WHERE k=?`, confKey(id))
	} else {
		b, _ := json.Marshal(in)
		sealed, err := a.seal(b)
		if err != nil {
			httpErr(w, 500, err.Error())
			return
		}
		a.st.set(confKey(id), base64.StdEncoding.EncodeToString(sealed))
	}
	now := a.readWay(id)
	a.with.mu.Lock()
	a.with.ways[id] = now
	a.with.mu.Unlock()
	a.apiProviders(w, r)
}

// ---- who is linked ----

type linked struct {
	providerRef
	Key     string `json:"key"` // which one of them, for the calls about it
	Email   string `json:"email"`
	Created int64  `json:"created"`
	Used    int64  `json:"used"`
	Trusted bool   `json:"trusted"` // it counts for the authenticator code too
	On      bool   `json:"on"`      // the provider is set up

	iss, sub string
}

func (u *User) trustMark() string { return sha("trusted|" + u.totp) }

func (a *App) linksOf(u *User) []linked {
	out := []linked{}
	if a.with == nil {
		return out
	}
	rows, err := a.st.db.Query(`SELECT provider,email,created,used,trusted,iss,sub FROM identities WHERE user_id=? AND pw=? ORDER BY provider DESC,created,sub`, u.ID, sha(u.pwHash))
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var l linked
		var t string
		if rows.Scan(&l.ID, &l.Email, &l.Created, &l.Used, &t, &l.iss, &l.sub) == nil {
			l.Key = sha(l.iss + "\x00" + l.sub)[:16]
			l.Name, l.Trusted, l.On = providerName[l.ID], a.trusts(u, t), a.with.way(l.ID) != nil
			out = append(out, l)
		}
	}
	return out
}

// linkedTo is the user an identity belongs to, or nil.
func (a *App) linkedTo(iss, sub string) (u *User, trusted bool) {
	var uid int64
	var pw, t string
	if a.st.db.QueryRow(`SELECT user_id,pw,trusted FROM identities WHERE iss=? AND sub=?`, iss, sub).Scan(&uid, &pw, &t) != nil {
		return nil, false
	}
	if u = a.activeUser(uid); u == nil || pw != sha(u.pwHash) {
		return nil, false
	}
	return u, a.trusts(u, t)
}

// linkOf is u's linked account that id means: its key, or the provider when u has one of
// those, which is what a page from before several were possible asks for.
func (a *App) linkOf(u *User, id string) (one linked, ok bool) {
	for _, l := range a.linksOf(u) {
		if l.Key == id {
			return l, true
		}
		if l.ID == id {
			if ok {
				return linked{}, false
			}
			one, ok = l, true
		}
	}
	return
}

// waysIn: what u can sign in with now, not counting but, a provider or one linked account.
func (a *App) waysIn(u *User, but string) []string {
	out := []string{}
	if u.pwHash != "" {
		out = append(out, "password")
	}
	return append(out, a.linkedWays(u, but)...)
}

func (a *App) linkedWays(u *User, but string) (out []string) {
	for _, l := range a.linksOf(u) {
		if l.On && l.ID != but && l.Key != but && !slices.Contains(out, l.ID) {
			out = append(out, l.ID)
		}
	}
	return
}

// onlyWith names an active user who couldn't sign in any more without a provider.
func (a *App) onlyWith(id string) string {
	for _, uid := range a.ids(`SELECT id FROM users WHERE disabled=0 AND pw_hash=''`) {
		if u := a.activeUser(uid); u != nil && len(a.waysIn(u, "")) > 0 && len(a.waysIn(u, id)) == 0 {
			return u.Name
		}
	}
	return ""
}

// lastAdmin: without u nobody could manage this server. Someone who was invited and hasn't
// signed in yet doesn't count.
func (a *App) lastAdmin(u *User) bool {
	if !u.Admin || u.Disabled {
		return false
	}
	if a.with == nil {
		return a.adminCount() <= 1
	}
	for _, id := range a.ids(`SELECT id FROM users WHERE admin=1 AND disabled=0`) {
		if o := a.activeUser(id); o != nil && o.ID != u.ID && len(a.waysIn(o, "")) > 0 {
			return false
		}
	}
	return true
}

// dropLinks ends every way in but the password, for a reset and for a deleted user. The
// tables aren't there where this never was a Connect server.
func (a *App) dropLinks(uid int64) {
	_, _ = a.st.exec(`DELETE FROM identities WHERE user_id=?`, uid)
	_, _ = a.st.exec(`DELETE FROM invitations WHERE user_id=?`, uid)
	_, _ = a.st.exec(`DELETE FROM recovery_emails WHERE user_id=?`, uid)
	_, _ = a.st.exec(`DELETE FROM resets WHERE user_id=?`, uid)
}

// keepLinks carries a user's links over to a password they changed themselves.
func (a *App) keepLinks(uid int64, was string) {
	if a.with == nil {
		return
	}
	if u, err := a.loadUser(uid); err == nil {
		_, _ = a.st.exec(`UPDATE identities SET pw=? WHERE user_id=? AND pw=?`, sha(u.pwHash), uid, sha(was))
		_, _ = a.st.exec(`UPDATE recovery_emails SET pw=? WHERE user_id=? AND pw=?`, sha(u.pwHash), uid, sha(was))
	}
}

var (
	errTaken   = errors.New("taken")
	errTooMany = errors.New("too many")
	errTooLate = errors.New("too late")
)

// link gives an identity to a user, if allowed still holds, in one step with the check.
func (a *App) link(uid int64, id *broker.Identity, provider string, allowed func(*sql.Tx, *User) error) error {
	a.st.wmu.Lock()
	defer a.st.wmu.Unlock()
	tx, err := a.st.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	u := &User{ID: uid}
	if tx.QueryRow(`SELECT pw_hash FROM users WHERE id=? AND disabled=0`, uid).Scan(&u.pwHash) != nil {
		return errTooLate
	}
	if err := allowed(tx, u); err != nil {
		return err
	}
	// rows that a password reset under an older version has ended
	if _, err := tx.Exec(`DELETE FROM identities WHERE user_id=? AND pw<>?`, uid, sha(u.pwHash)); err != nil {
		return err
	}
	var owner int64
	var pw, now0 string
	err = tx.QueryRow(`SELECT i.user_id,i.pw,coalesce(u.pw_hash,'gone') FROM identities i LEFT JOIN users u ON u.id=i.user_id WHERE i.iss=? AND i.sub=?`, id.Issuer, id.Subject).Scan(&owner, &pw, &now0)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return err
	case owner != uid && pw == sha(now0):
		return errTaken
	case owner == uid: // again: only the address can be another one
		if _, err := tx.Exec(`UPDATE identities SET email=? WHERE iss=? AND sub=?`, trunc(id.Email, 254), id.Issuer, id.Subject); err != nil {
			return err
		}
		return tx.Commit()
	default:
		if _, err := tx.Exec(`DELETE FROM identities WHERE iss=? AND sub=?`, id.Issuer, id.Subject); err != nil {
			return err
		}
	}
	var n int
	if err := tx.QueryRow(`SELECT count(*) FROM identities WHERE user_id=?`, uid).Scan(&n); err != nil {
		return err
	}
	if n >= linksMax {
		return errTooMany
	}
	if _, err := tx.Exec(`INSERT INTO identities(iss,sub,user_id,provider,email,pw,created) VALUES(?,?,?,?,?,?,?)`, id.Issuer, id.Subject, uid, provider, trunc(id.Email, 254), sha(u.pwHash), now()); err != nil {
		return err
	}
	return tx.Commit()
}

// ---- the way to the provider and back ----

// nextOK: only this server's own pages, and never something a browser reads as another host.
var nextOK = regexp.MustCompile(`^/((signin|device)?(\?|$))`)

func flowCookie(provider string) string { return "__Host-burrow_with_" + provider }

const (
	haltCookie   = "__Host-burrow_halted"
	settingsPage = "/?view=settings"
)

func setShort(w http.ResponseWriter, name, value string, mode http.SameSite) {
	c := &http.Cookie{Name: name, Value: value, Path: "/", HttpOnly: true, Secure: true, SameSite: mode, MaxAge: int(flowTTL / time.Second)}
	if value == "" {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

func (s *signinWith) sweep() {
	t := time.Now()
	for k, f := range s.flows {
		if t.After(f.expires) {
			delete(s.flows, k)
		}
	}
	for k, h := range s.halts {
		if t.After(h.expires) {
			delete(s.halts, k)
		}
	}
	for k, x := range s.tickets {
		if t.After(x.expires) {
			delete(s.tickets, k)
		}
	}
}

// room makes place for one more by dropping what ends first. Anyone can fill these maps, and
// nobody may be kept from signing in by that.
func room[T any](m map[string]T, ends func(T) time.Time) {
	if len(m) < flowsMax {
		return
	}
	first := ""
	for k, v := range m {
		if first == "" || ends(v).Before(ends(m[first])) {
			first = k
		}
	}
	delete(m, first)
}

// begin keeps a flow and says where the browser goes. It answers for itself when it
// returns "".
func (a *App) begin(w http.ResponseWriter, r *http.Request, f *signinFlowWith) string {
	key := "with:" + limitIP(a.clientIP(r))
	if !a.limiter.take(key, 60, 15*time.Minute) {
		httpErr(w, 429, "Too many attempts. Wait 15 minutes.")
		return ""
	}
	f.nonce, f.verifier, f.browser, f.expires = randToken(24), randToken(32), randToken(24), time.Now().Add(flowTTL)
	if c, err := r.Cookie(flowCookie(f.way.id)); err == nil && len(c.Value) == len(f.browser) {
		f.browser = c.Value // another tab may be on its way too
	}
	state := f.tag + randToken(24)
	s := a.with
	s.mu.Lock()
	s.sweep()
	room(s.flows, func(f *signinFlowWith) time.Time { return f.expires })
	s.flows[state] = f
	if c, err := r.Cookie(haltCookie); err == nil {
		delete(s.halts, c.Value)
	}
	s.mu.Unlock()
	mode := http.SameSiteLaxMode
	if f.way.FormPost() { // Apple's answer is a POST from its own site
		mode = http.SameSiteNoneMode
	}
	setShort(w, flowCookie(f.way.id), f.browser, mode)
	if viaTailnet(r) {
		f.at = webHost(r.Host)
	}
	return f.way.URL(a.redirectFor(f.way.id), state, f.nonce, f.verifier, f.fresh())
}

// fresh: the provider has to have the person prove who they are again.
func (f *signinFlowWith) fresh() bool {
	return f.what == "confirm" || strings.HasPrefix(f.what, "no-")
}

// vagueKey: asked for that, a provider didn't say that it did. Google does so for some apps.
const vagueKey = "signin vague "

// onlyCode: nothing but the authenticator's code can stand in for u's missing password.
func (a *App) onlyCode(u *User) bool {
	return u.pwHash == "" && !slices.ContainsFunc(a.linkedWays(u, ""), func(id string) bool { return a.st.get(vagueKey+id) == "" })
}

// apiSigninStart: {provider, for: login|link|confirm|invite|no-password|no-passwords, next,
// invite} gives {url}.
func (a *App) apiSigninStart(w http.ResponseWriter, r *http.Request) {
	var in struct{ Provider, For, Next, Invite string }
	if readJSON(r, &in) != nil {
		httpErr(w, 400, "bad request")
		return
	}
	way := a.with.way(in.Provider)
	if way == nil {
		httpErr(w, 404, "This way to sign in isn't set up on this server.")
		return
	}
	if !onConnectName(r) {
		httpErr(w, 400, fmt.Sprintf("%s only works at %s. Open that address first.", providerName[way.id], a.host.url))
		return
	}
	if len(in.Next) > 4096 || !nextOK.MatchString(in.Next) {
		in.Next = "/"
	}
	f := &signinFlowWith{what: in.For, way: way, next: in.Next}
	switch in.For {
	case "login":
	case "invite":
		f.next, f.invite = "/", sha(in.Invite)
		if u := a.invited(f.invite); u == nil {
			httpErr(w, 410, inviteOver)
			return
		}
	case "link", "confirm", "no-password", "no-passwords":
		u := a.sessionUser(r)
		if u == nil {
			httpErr(w, 401, "sign in required")
			return
		}
		r = withAuth(r, authInfo{user: u})
		c, _ := r.Cookie(loginCookie(r))
		f.uid, f.session = u.ID, sha(c.Value)
		if in.For != "confirm" {
			f.next = settingsPage
			if in.For == "no-passwords" && !u.Admin {
				httpErr(w, 403, "admins only")
				return
			}
			if in.For != "link" && !slices.Contains(a.linkedWays(u, ""), way.id) {
				httpErr(w, 409, "Add your "+providerName[way.id]+" account first.")
				return
			}
			if in.For == "no-passwords" {
				if why := a.blocked(a.withPassword()); why != "" {
					httpErr(w, 409, why)
					return
				}
			}
			if !a.passwordAgain(w, r, "") {
				return
			}
		} else if u.pwHash != "" {
			httpErr(w, 400, "Enter your password instead.")
			return
		}
	default:
		httpErr(w, 400, "bad request")
		return
	}
	if to := a.begin(w, r, f); to != "" {
		writeJSON(w, map[string]string{"url": to})
	}
}

// opensProvider: an app sent this browser to /signin/google itself. With someone signed in
// here already there is nothing to ask Google.
func (a *App) opensProvider(r *http.Request) bool {
	id, ok := strings.CutPrefix(r.URL.Path, "/signin/")
	if !ok || r.Method != http.MethodGet || a.with.way(id) == nil {
		return false
	}
	q := r.URL.Query()
	return (q.Get("device") != "" || q.Get("user_code") != "") && (q.Get("again") == "1" || a.sessionUser(r) == nil || q.Get("add") == "1" && !a.signedInJustNow(r))
}

func (a *App) openProvider(w http.ResponseWriter, r *http.Request) {
	way := a.with.way(r.PathValue("provider"))
	if way == nil || !onConnectName(r) {
		http.NotFound(w, r)
		return
	}
	q := r.URL.Query()
	q.Del("again")
	next := "/signin?" + q.Encode()
	if len(next) > 4096 {
		next = "/"
	}
	if to := a.begin(w, r, &signinFlowWith{what: "login", way: way, next: next}); to != "" {
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, to, http.StatusSeeOther)
	}
}

// halt sends the browser to the page with a sentence, or the question for a code. The page
// finds it in its state.
func (a *App) halt(w http.ResponseWriter, r *http.Request, h *halted) {
	id := randToken(24)
	h.expires = time.Now().Add(flowTTL)
	if h.uid == 0 {
		h.expires = time.Now().Add(2 * time.Minute)
	}
	a.with.mu.Lock()
	a.with.sweep()
	room(a.with.halts, func(h *halted) time.Time { return h.expires })
	a.with.halts[id] = h
	a.with.mu.Unlock()
	setShort(w, haltCookie, id, http.SameSiteLaxMode)
	to := h.next
	if strings.HasPrefix(to, "/signin") || strings.HasPrefix(to, "/device") { // that page would send them back here
		to = "/?again=1&next=" + url.QueryEscape(to)
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// halted is where this browser's sign-in stopped, or nil.
func (a *App) haltedAt(r *http.Request) (id string, h *halted) {
	c, err := r.Cookie(haltCookie)
	if err != nil || a.with == nil {
		return "", nil
	}
	a.with.mu.Lock()
	defer a.with.mu.Unlock()
	if h = a.with.halts[c.Value]; h == nil || time.Now().After(h.expires) {
		return "", nil
	}
	return c.Value, h
}

const (
	inviteOver = "This invitation was used already or has expired. Ask whoever runs this server for a new one."
	signinOver = "This sign-in took too long or began in another browser. Try again."
)

func (a *App) signinCallback(w http.ResponseWriter, r *http.Request) {
	way := a.with.way(r.PathValue("provider"))
	if way == nil || !onConnectName(r) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if way.FormPost() != (r.Method == http.MethodPost) || r.ParseForm() != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	q := r.URL.Query()
	if way.FormPost() {
		q = r.PostForm
	}
	a.with.mu.Lock()
	f := a.with.flows[q.Get("state")]
	mine := false
	if c, err := r.Cookie(flowCookie(way.id)); err == nil && f != nil {
		mine = subtle.ConstantTimeCompare([]byte(c.Value), []byte(f.browser)) == 1
	}
	if f != nil && f.at != "" && f.at != webHost(r.Host) { // Google knows one address of this server; the sign-in goes on where it began
		a.with.mu.Unlock()
		http.Redirect(w, r, "https://"+f.at+r.URL.RequestURI(), http.StatusTemporaryRedirect)
		return
	}
	delete(a.with.flows, q.Get("state")) // once, whatever comes of it
	a.with.mu.Unlock()
	if f == nil || !mine || f.way.id != way.id || time.Now().After(f.expires) {
		if to := a.lostFlow(r, q.Get("state")); to != "" {
			http.Redirect(w, r, to, http.StatusSeeOther)
			return
		}
		a.halt(w, r, &halted{note: signinOver, next: "/"})
		return
	}
	if f.done == nil && !a.adminAllowed(r) { // secure() lets everyone get here, for links
		http.Error(w, "not available from this network", http.StatusForbidden)
		return
	}
	stop := func(note string) { a.halt(w, r, &halted{note: note, next: f.next}) }
	if f.stop != nil {
		stop = func(note string) { f.stop(w, r, note) }
	}
	if f.what == "confirm" {
		stop = func(note string) { a.halt(w, r, &halted{note: note, next: settingsPage}) }
	}
	if q.Get("error") != "" || q.Get("code") == "" { // they changed their mind
		stop("")
		return
	}
	name := providerName[way.id]
	id, err := f.way.Exchange(r.Context(), q.Get("code"), a.redirectFor(way.id), f.verifier, f.nonce)
	if err != nil {
		log.Printf("connect: sign-in with %s: %v", name, err)
		stop("Signing in with " + name + " didn't work. Try again. If it keeps failing, tell whoever runs this server.")
		return
	}
	if f.done != nil {
		f.done(w, r, id)
		return
	}
	if f.fresh() {
		a.st.set(vagueKey+way.id, map[bool]string{true: "1"}[now()-provedAt(id) > int64(freshSession/time.Second)])
	}
	switch f.what {
	case "no-password", "no-passwords":
		a.offWith(w, r, f, id)
	case "login":
		a.loginWith(w, r, f, id)
	case "confirm":
		a.confirmWith(w, r, f, id)
	case "link":
		err := a.link(f.uid, id, way.id, func(tx *sql.Tx, _ *User) error {
			var one int
			if tx.QueryRow(`SELECT 1 FROM sessions WHERE id=? AND user_id=? AND expires>?`, f.session, f.uid, now()).Scan(&one) != nil {
				return errTooLate
			}
			return nil
		})
		if err != nil {
			stop(linkNote(err, name, "You were signed out in the meantime. Sign in and try again."))
			return
		}
		log.Printf("connect: user %d linked %s", f.uid, name)
		http.Redirect(w, r, f.next, http.StatusSeeOther)
	case "invite":
		u := a.invited(f.invite)
		if u == nil {
			stop(inviteOver)
			return
		}
		err := a.link(u.ID, id, way.id, func(tx *sql.Tx, now0 *User) error {
			res, err := tx.Exec(`DELETE FROM invitations WHERE hash=? AND user_id=? AND expires>?`, f.invite, u.ID, now())
			if err != nil {
				return err
			}
			var has int
			err = tx.QueryRow(`SELECT count(*) FROM identities WHERE user_id=? AND pw=?`, u.ID, sha("")).Scan(&has)
			if n, _ := res.RowsAffected(); n != 1 || now0.pwHash != "" || has > 0 {
				return errTooLate
			}
			return err
		})
		if err != nil {
			stop(linkNote(err, name, inviteOver))
			return
		}
		log.Printf("connect: %s took the invitation with %s", u.Name, name)
		a.setSessionWay(a.newSession(w, r, u.ID), way.id)
		a.rememberBrowser(w, r, u.ID)
		http.Redirect(w, r, f.next, http.StatusSeeOther)
	}
}

func linkNote(err error, name, late string) string {
	switch err {
	case errTaken:
		return "That " + name + " account belongs to another username here."
	case errTooMany:
		return "You have too many accounts linked. Remove one first."
	case errTooLate:
		return late
	}
	log.Printf("connect: linking %s: %v", name, err)
	return "That didn't work. Try again."
}

func (a *App) loginWith(w http.ResponseWriter, r *http.Request, f *signinFlowWith, id *broker.Identity) {
	u, trusted := a.linkedTo(id.Issuer, id.Subject)
	if u == nil {
		a.halt(w, r, &halted{next: f.next, note: "This " + providerName[f.way.id] + " account isn't linked to a username here. Ask whoever runs this server, or sign in with your password and link it in Settings."})
		return
	}
	if u.TwoFA && !trusted {
		a.halt(w, r, &halted{next: f.next, uid: u.ID, sig: a.knownSig(u, "halted"), iss: id.Issuer, sub: id.Subject})
		return
	}
	a.enterWith(w, r, u, id, provedAt(id))
	http.Redirect(w, r, f.next, http.StatusSeeOther)
}

// provedAt is when the person last showed the provider who they are, as far as that is
// known. A browser that was already signed in there proves nothing about who sits at it.
func provedAt(id *broker.Identity) int64 {
	if id.AuthTime > now()+120 {
		return 0
	}
	return min(id.AuthTime, now())
}

// enterWith signs u in. proved is when they last showed who they are; passwordAgain counts
// from there.
func (a *App) enterWith(w http.ResponseWriter, r *http.Request, u *User, id *broker.Identity, proved int64) {
	sid := a.newSessionFrom(w, r, u.ID, http.SameSiteLaxMode, proved)
	_, _ = a.st.exec(`UPDATE sessions SET way=coalesce((SELECT provider FROM identities WHERE iss=? AND sub=?),'') WHERE id=?`, id.Issuer, id.Subject, sid)
	a.rememberBrowser(w, r, u.ID)
	_, _ = a.st.exec(`UPDATE identities SET used=? WHERE iss=? AND sub=?`, now(), id.Issuer, id.Subject)
	if id.Email != "" {
		_, _ = a.st.exec(`UPDATE identities SET email=? WHERE iss=? AND sub=?`, trunc(id.Email, 254), id.Issuer, id.Subject)
	}
}

// confirmWith takes the place of the password for someone who has none.
func (a *App) confirmWith(w http.ResponseWriter, r *http.Request, f *signinFlowWith, id *broker.Identity) {
	name, note := providerName[f.way.id], ""
	u, _ := a.linkedTo(id.Issuer, id.Subject)
	at := provedAt(id)
	switch {
	case u == nil || u.ID != f.uid:
		note = "That isn't the " + name + " account you sign in with here."
	case now()-at > int64(freshSession/time.Second):
		note = name + " didn't confirm that you signed in just now. Sign out of " + name + " in this browser and try again, or ask whoever runs this server to set a password for you."
	default:
		_, _ = a.st.exec(`UPDATE sessions SET created=max(created,?) WHERE id=? AND user_id=?`, at, f.session, f.uid)
		http.Redirect(w, r, f.next, http.StatusSeeOther)
		return
	}
	a.halt(w, r, &halted{note: note, next: settingsPage}) // where the page shows it
}

// apiSigninCode is the authenticator code after Google or Apple. The tries are the same as
// after a password.
func (a *App) apiSigninCode(w http.ResponseWriter, r *http.Request) {
	var in struct{ Code string }
	if readJSON(r, &in) != nil {
		httpErr(w, 400, "bad request")
		return
	}
	key, h := a.haltedAt(r)
	if h == nil || h.uid == 0 || !onConnectName(r) {
		httpErr(w, 410, signinOver)
		return
	}
	u, _ := a.linkedTo(h.iss, h.sub)
	if u == nil || u.ID != h.uid || !hmacEqual(h.sig, a.knownSig(u, "halted")) { // reset, turned off or unlinked since
		httpErr(w, 410, signinOver)
		return
	}
	if !a.codeOK(w, u, a.loginLimits(r, u.Name), in.Code) {
		return
	}
	a.with.mu.Lock()
	_, there := a.with.halts[key]
	delete(a.with.halts, key)
	a.with.mu.Unlock()
	if !there {
		httpErr(w, 410, signinOver)
		return
	}
	setShort(w, haltCookie, "", http.SameSiteLaxMode)
	a.enterWith(w, r, u, &broker.Identity{Issuer: h.iss, Subject: h.sub}, now())
	writeJSON(w, map[string]string{"next": h.next})
}

// ---- a person's own ways in ----

// signinState is what the sign-in page needs, nil when there is nothing but passwords.
func (a *App) signinState(r *http.Request) map[string]any {
	if a.with == nil {
		return nil
	}
	out := map[string]any{}
	if a.mail.on() {
		out["forgot"] = true
	}
	if u := a.enrolling(r); u != nil {
		out["setup_for"] = u.Name
		if a.enrollPassword(r, u) {
			out["setup_password"] = true
		}
	} else if u, lacks := a.sessionOf(r); u != nil && lacks {
		out["note"] = "This server now asks for an authenticator app. Sign in to set it up."
	}
	var h *halted
	if onConnectName(r) {
		on := a.with.on()
		if _, h = a.haltedAt(r); len(on) > 0 || h != nil || len(out) > 0 {
			out["providers"] = refs(on)
		}
	}
	if len(out) == 0 {
		return nil
	}
	if h != nil {
		if h.note != "" {
			out["note"] = h.note
		}
		if u := a.activeUser(h.uid); u != nil {
			out["code_for"] = u.Name
		}
	}
	return out
}

func (a *App) apiSignin(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	out := map[string]any{"providers": refs(a.with.on()), "linked": a.linksOf(u), "password": u.pwHash != "", "two_factor": u.TwoFA, "here": onConnectName(r), "url": a.host.url, "note": "", "rules": a.rules(), "mail": a.mail.on(), "recovery": a.recoveryOf(u)}
	if _, h := a.haltedAt(r); h != nil {
		out["note"] = h.note
	}
	writeJSON(w, out)
}

func (a *App) apiUnlink(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	a.adminMu.Lock()
	defer a.adminMu.Unlock()
	u := a.activeUser(userOf(r).ID)
	if u == nil {
		httpErr(w, 401, "sign in required")
		return
	}
	l, ok := a.linkOf(u, id)
	if ok && len(a.waysIn(u, l.Key)) == 0 {
		if a.passwordsOff() {
			httpErr(w, 409, "This is your only way to sign in. Add another account first.")
		} else {
			httpErr(w, 409, "This is your only way to sign in. Set a password first.")
		}
		return
	}
	if !a.sure(w, r) {
		return
	}
	if !ok {
		httpErr(w, 404, "That isn't linked.")
		return
	}
	res, err := a.st.exec(`DELETE FROM identities WHERE user_id=? AND iss=? AND sub=?`, u.ID, l.iss, l.sub)
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	if n, _ := res.RowsAffected(); n > 0 { // whoever came in that way is out too
		c, _ := r.Cookie(loginCookie(r))
		_, _ = a.st.exec(`DELETE FROM sessions WHERE user_id=? AND id<>?`, u.ID, sha(c.Value))
	}
	a.apiSignin(w, r)
}

// apiTrust: {trusted, code}. With it on, that provider is enough for a user with two-factor
// sign-in. Its own second step can't be seen from here.
func (a *App) apiTrust(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	var in struct {
		Trusted bool
		Code    string
	}
	if readJSON(r, &in) != nil {
		httpErr(w, 400, "bad request")
		return
	}
	l, ok := a.linkOf(u, r.PathValue("id"))
	if !ok {
		httpErr(w, 404, "That isn't linked.")
		return
	}
	mark := ""
	if in.Trusted {
		if a.stepRequired() && !a.providersCount() {
			httpErr(w, 409, "This server asks for the code after Google and Apple too.")
			return
		}
		if !u.TwoFA {
			httpErr(w, 400, "Two-factor sign-in is off.")
			return
		}
		if u.pwHash != "" && !a.sure(w, r) || !a.codeOK(w, u, loginLimit{code: " trust", codes: 10}, in.Code) {
			return
		}
		mark = u.trustMark()
	}
	res, err := a.st.exec(`UPDATE identities SET trusted=? WHERE user_id=? AND iss=? AND sub=? AND pw=?`, mark, u.ID, l.iss, l.sub, sha(u.pwHash))
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		httpErr(w, 404, "That isn't linked.")
		return
	}
	a.apiSignin(w, r)
}

// ---- invitations ----

// invited is the user an invitation is for, or nil when it is over.
func (a *App) invited(hash string) *User {
	var uid int64
	if a.st.db.QueryRow(`SELECT user_id FROM invitations WHERE hash=? AND expires>?`, hash, now()).Scan(&uid) != nil {
		return nil
	}
	if u := a.activeUser(uid); u != nil && u.pwHash == "" {
		return u
	}
	return nil
}

type invitation struct {
	URL     string `json:"url"`
	Expires int64  `json:"expires"`
}

// invite makes the link that lets a user without a password choose their Google or Apple
// account. An earlier one stops working. What decides is in the fragment, which browsers
// don't send, so it isn't in a proxy's log.
func (a *App) invite(uid int64) (*invitation, error) {
	tok := randToken(32)
	exp := time.Now().Add(inviteTTL).Unix()
	_, err := a.st.exec(`INSERT INTO invitations(hash,user_id,expires) VALUES(?,?,?) ON CONFLICT(user_id) DO UPDATE SET hash=excluded.hash, expires=excluded.expires`, sha(tok), uid, exp)
	return &invitation{a.host.url + "/#invite=" + tok, exp}, err
}

func (a *App) apiInvite(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	a.adminMu.Lock()
	defer a.adminMu.Unlock()
	u := a.activeUser(id)
	switch {
	case u == nil:
		httpErr(w, 404, "user not found")
	case id == userOf(r).ID:
		httpErr(w, 409, "Add another account for yourself under Signing in.")
	case a.passwordsOff() && len(a.linksOf(u)) > 0: // they lost their way in, and no password can replace it
		if len(a.with.on()) == 0 {
			httpErr(w, 400, noProvider)
		} else if a.sure(w, r) {
			a.endEverything(id)
			inv, err := a.invite(id)
			if err != nil {
				httpErr(w, 500, err.Error())
				return
			}
			a.host.follow(r.Context(), id)
			writeJSON(w, inv)
		}
	case u.pwHash != "" || len(a.linksOf(u)) > 0:
		httpErr(w, 409, u.Name+" can sign in already. If they lost their way in, set a new password.")
	case len(a.with.on()) == 0:
		httpErr(w, 400, noProvider)
	case a.sure(w, r):
		inv, err := a.invite(id)
		if err != nil {
			httpErr(w, 500, err.Error())
			return
		}
		writeJSON(w, inv)
	}
}

const noProvider = "Set up sign-in with Google or Apple in Settings first."

// apiInvited says whom an invitation is for.
func (a *App) apiInvited(w http.ResponseWriter, r *http.Request) {
	var in struct{ Invite string }
	if readJSON(r, &in) != nil {
		httpErr(w, 400, "bad request")
		return
	}
	u := a.invited(sha(in.Invite))
	if u == nil {
		httpErr(w, 410, inviteOver)
		return
	}
	writeJSON(w, map[string]string{"username": u.Name})
}

func (a *App) signinRoutes(m *http.ServeMux) {
	if a.with == nil {
		return
	}
	m.HandleFunc("GET /signin/{provider}", a.openProvider)
	m.HandleFunc("GET /signin/{provider}/callback", a.signinCallback)
	m.HandleFunc("POST /signin/{provider}/callback", a.signinCallback)
	m.HandleFunc("POST /api/signin/start", sameSite(a.apiSigninStart))
	m.HandleFunc("POST /api/signin/code", sameSite(a.apiSigninCode))
	m.HandleFunc("POST /api/signin/invited", sameSite(a.apiInvited))
	m.HandleFunc("GET /api/signin", a.requireSession(a.apiSignin))
	m.HandleFunc("DELETE /api/signin/linked/{id}", a.requireSession(a.apiUnlink))
	m.HandleFunc("PATCH /api/signin/linked/{id}", a.requireSession(a.apiTrust))
	m.HandleFunc("PUT /api/signin/recovery", a.requireSession(a.apiSetRecovery))
	m.HandleFunc("DELETE /api/signin/recovery", a.requireSession(a.apiSetRecovery))
	m.HandleFunc("POST /api/signin/recovery/code", a.requireSession(a.apiRecoveryCode))
	m.HandleFunc("POST /api/signin/forgot", sameSite(a.apiForgot))
	m.HandleFunc("POST /api/signin/reset", sameSite(a.apiReset))
	m.HandleFunc("PUT /api/signin/rules", a.requireAdminSession(a.apiSetRules))
	m.HandleFunc("GET /api/mail", a.requireAdminSession(a.apiMail))
	m.HandleFunc("PUT /api/mail", a.requireAdminSession(a.apiSetMail))
	m.HandleFunc("DELETE /api/mail", a.requireAdminSession(a.apiSetMail))
	m.HandleFunc("POST /api/mail/test", a.requireAdminSession(a.apiTestMail))
	m.HandleFunc("GET /api/signin/providers", a.requireAdminSession(a.apiProviders))
	m.HandleFunc("PUT /api/signin/providers/{id}", a.requireAdminSession(a.apiSetProvider))
	m.HandleFunc("DELETE /api/signin/providers/{id}", a.requireAdminSession(a.apiSetProvider))
	m.HandleFunc("POST /api/users/{id}/invite", a.requireAdminSession(a.apiInvite))
}
