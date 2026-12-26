package main

// Being asked once more, for what outlives a browser's session. Someone who signed in a
// moment ago isn't asked. After that there are two groups (docs/CONNECT.md, section 8):
//
//   - okay is for everyday things: one question that says what will happen, OK or Cancel.
//   - sure is for what could lock someone out or hand everything over. It asks in the way
//     the person chose under Signing in: Google or Apple, a PIN, the authenticator's code,
//     the password, or OK as well, which is their own risk.
//
// An OK counts once, for the very call it was asked for, from the same session and from a
// page of this server. Keys never get here: these calls take a browser's session only.

import (
	"bytes"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"burrow/internal/broker"
)

// pw is the password of the time a row was written, as in recovery_emails: after a reset
// everything is as if nothing had been chosen.
const askingSchema = `
CREATE TABLE IF NOT EXISTS asking (user_id INTEGER PRIMARY KEY, way TEXT NOT NULL, pin TEXT NOT NULL, tries INTEGER NOT NULL DEFAULT 0, pw TEXT NOT NULL);
`

// The ways to be asked. byProvider is Google and Apple, whichever is linked.
const (
	byProvider = "provider"
	byCode     = "code"
	byPassword = "password"
	byPIN      = "pin"
	byOK       = "ok"

	pinTries = 5
	okayFor  = 5 * time.Minute
	leastKey = "asking least" // what an admin wants of people who aren't admins: "", pin or proof
	okHeader = "X-Burrow-OK"
)

var pinOK = regexp.MustCompile(`^[0-9]{4,8}$`)

// ---- an OK ----

type okays struct {
	mu sync.Mutex
	m  map[string]okay
}

type okay struct {
	about string
	until time.Time
}

// askedFor is the call an OK is for: whose session, what, and with which content.
func (a *App) askedFor(r *http.Request) (string, error) {
	var b []byte
	if r.Body != nil {
		var err error
		if b, err = io.ReadAll(io.LimitReader(r.Body, 1<<20+1)); err != nil || len(b) > 1<<20 {
			return "", errors.New("bad request")
		}
		r.Body = io.NopCloser(bytes.NewReader(b))
	}
	return sha(a.sessionID(r) + "\n" + r.Method + " " + r.URL.RequestURI() + "\n" + sha(string(b))), nil
}

// asksOK lets the call through that brings the OK it was given, and otherwise answers with
// the question. title and text say what will happen.
func (a *App) asksOK(w http.ResponseWriter, r *http.Request, title, text string) bool {
	about, err := a.askedFor(r)
	if err != nil {
		httpErr(w, 400, err.Error())
		return false
	}
	o := &a.okays
	o.mu.Lock()
	defer o.mu.Unlock()
	for k, v := range o.m {
		if time.Now().After(v.until) {
			delete(o.m, k)
		}
	}
	if tok := r.Header.Get(okHeader); tok != "" {
		v, ok := o.m[tok]
		delete(o.m, tok) // once, whatever comes of it
		if ok && hmacEqual(v.about, about) {
			return true
		}
	}
	if o.m == nil {
		o.m = map[string]okay{}
	}
	room(o.m, func(v okay) time.Time { return v.until })
	tok := randToken(24)
	o.m[tok] = okay{about, time.Now().Add(okayFor)}
	refuse(w, map[string]any{"error": "Nothing was changed yet. " + title, "code": byOK, "ok": tok, "title": title, "text": text})
	return false
}

func refuse(w http.ResponseWriter, out map[string]any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusForbidden) // never 401, which the page takes as signed out
	_ = jsonEncode(w, out)
}

// fromHere: a browser says which page a call comes from. The header X-Burrow already keeps
// other sites out; this also holds for one that shares this server's domain.
func (a *App) fromHere(w http.ResponseWriter, r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		httpErr(w, 403, "this has to be done on a page of this server")
		return false
	} else if o := r.Header.Get("Origin"); site == "" && o != "" {
		peer := peerOf(r)
		u, err := url.Parse(o)
		if err != nil || u.Host == "" || webHost(u.Host) != webHost(r.Host) && !(a.trusted(peer) && webHost(u.Host) == webHost(r.Header.Get("X-Forwarded-Host"))) {
			httpErr(w, 403, "this has to be done on a page of this server")
			return false
		}
	}
	return true
}

// proved: the person signed in or answered sure within the last minutes.
func (a *App) proved(r *http.Request) bool {
	var created int64
	_ = a.st.db.QueryRow(`SELECT created FROM sessions WHERE id=? AND user_id=?`, a.sessionID(r), userOf(r).ID).Scan(&created)
	return now()-created <= int64(freshSession/time.Second)
}

// okay guards everyday things. Without a Connect server there is nothing to ask.
func (a *App) okay(w http.ResponseWriter, r *http.Request, title, text string) bool {
	return a.hosted == nil || a.fromHere(w, r) && (a.proved(r) || a.asksOK(w, r, title, text))
}

// ---- proof ----

func (a *App) askedBy(u *User) (way string, pin bool, tries int) {
	if a.with != nil {
		_ = a.st.db.QueryRow(`SELECT way, pin<>'', tries FROM asking WHERE user_id=? AND pw=?`, u.ID, sha(u.pwHash)).Scan(&way, &pin, &tries)
	}
	return
}

// leastFor is what an admin wants of u at least.
func (a *App) leastFor(u *User) string {
	if u.Admin {
		return "" // they could change it anyway
	}
	return a.st.get(leastKey)
}

// mayAskBy are the ways u can choose from, those with the least typing first, and the two
// that nobody signs in with last.
func (a *App) mayAskBy(u *User) (out []string) {
	if len(a.linkedWays(u, "")) > 0 {
		out = append(out, byProvider)
	}
	if u.pwHash != "" {
		out = append(out, byPassword)
	}
	if u.TwoFA {
		out = append(out, byCode)
	}
	least := a.leastFor(u)
	if least != "proof" {
		out = append(out, byPIN)
	}
	if least == "" {
		out = append(out, byOK)
	}
	return
}

// asksBy is how u is asked: as chosen while that is possible, else by the strongest they
// have that needs no typing.
func (a *App) asksBy(u *User) string {
	ways := a.mayAskBy(u)
	if way, pin, _ := a.askedBy(u); way != "" && slices.Contains(ways, way) && (way != byPIN || pin) {
		return way
	}
	if len(ways) == 0 || ways[0] == byPIN || ways[0] == byOK {
		return "" // those have to be chosen
	}
	return ways[0]
}

// answers are what counts for u at the address of r, the way they are asked first. What
// signs them in counts too, so a lost PIN locks nobody out. A PIN counts only for those who
// chose it, and until it was wrong too often.
func (a *App) answers(r *http.Request, u *User) (out []string) {
	by := a.asksBy(u)
	if by == byOK {
		return []string{byOK}
	}
	if _, _, tries := a.askedBy(u); by == byPIN && tries < pinTries {
		out = append(out, byPIN)
	}
	for _, w := range a.mayAskBy(u) {
		if w == byProvider && onConnectName(r) {
			out = append(out, a.linkedWays(u, "")...)
		} else if w == byPassword || w == byCode {
			out = append(out, w)
		}
	}
	first := func(w string) int {
		if w == by || by == byProvider && providerName[w] != "" {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(out, func(x, y string) int { return first(x) - first(y) })
	return out
}

// asksProof answers with what the person can show. wrong is what was wrong with the last try.
func (a *App) asksProof(w http.ResponseWriter, r *http.Request, title, text, wrong string) {
	u := userOf(r)
	ways := a.answers(r, u)
	out := map[string]any{"code": "password", "ways": ways, "title": title, "text": text}
	switch {
	case len(ways) == 0 && len(a.linkedWays(u, "")) > 0:
		out["error"] = fmt.Sprintf("Open %s to do this. %s only works there.", a.host.url, providerName[a.linkedWays(u, "")[0]])
	case len(ways) == 0:
		out["error"] = "Sign out and in again to do this."
	default:
		out["error"] = map[string]string{"google": "Confirm with Google to go on.", "apple": "Confirm with Apple to go on.", byPIN: "Enter your PIN to go on.", byCode: "Enter the code from your authenticator app to go on.", byPassword: "Enter your password to go on."}[ways[0]]
		if ways[0] != byPassword {
			out["need"] = ways[0]
		}
	}
	if wrong != "" {
		out["error"], out["wrong"] = wrong, true
	}
	refuse(w, out)
}

// sure guards what could lock someone out or hand everything over.
func (a *App) sure(w http.ResponseWriter, r *http.Request, title, text string) bool {
	switch {
	case a.hosted == nil:
		return true
	case !a.fromHere(w, r):
		return false
	case a.proved(r):
		return true
	case a.asksBy(userOf(r)) == byOK:
		return a.asksOK(w, r, title, text)
	}
	a.asksProof(w, r, title, text, "")
	return false
}

// apiConfirm takes what sure asked for: {password}, {code} or {pin}. The page then makes its
// call again, and what comes in the next minutes isn't asked. Empty, it says whether there
// is anything to ask, for a page that waits for Google in another window.
func (a *App) apiConfirm(w http.ResponseWriter, r *http.Request) {
	var in struct{ Password, Code, PIN string }
	if readJSON(r, &in) != nil {
		httpErr(w, 400, "bad request")
		return
	}
	if !a.fromHere(w, r) {
		return
	}
	u, ok := userOf(r), map[string]bool{"ok": true}
	if a.proved(r) {
		writeJSON(w, ok)
		return
	}
	ways := a.answers(r, u)
	if in.Password != "" && u.pwHash == "" { // pages from before had one field for both
		in.Password, in.Code = "", in.Password
	}
	how, said := "", ""
	for _, x := range [][2]string{{byPIN, in.PIN}, {byCode, in.Code}, {byPassword, in.Password}} {
		if x[1] != "" && slices.Contains(ways, x[0]) {
			how, said = x[0], x[1]
		}
	}
	if how == "" {
		a.asksProof(w, r, "", "", "")
		return
	}
	key := "pw:" + strconv.FormatInt(u.ID, 10) // the same tries as for changing the password
	if how != byPIN && !a.limiter.take(key, 8, 15*time.Minute) {
		httpErr(w, 429, "Too many attempts. Wait 15 minutes.")
		return
	}
	good := false
	if how == byCode {
		good = a.checkSecondFactor(u, said)
	} else {
		done := a.hashTurn(r, u.Name)
		if done == nil {
			if how == byPassword {
				a.limiter.refund(key)
			}
			httpErr(w, 503, sentence(errors.New(errBusy)))
			return
		}
		if how == byPIN {
			good = a.checkPIN(u, said)
		} else {
			_, good = a.checkPassword(u.Name, said)
		}
		done()
	}
	if !good {
		wrong := map[string]string{byPIN: "That PIN is wrong.", byCode: "That code is wrong or was already used.", byPassword: "That password is wrong."}[how]
		if how == byPIN && !slices.Contains(a.answers(r, u), byPIN) {
			wrong = "That PIN was wrong too often."
		}
		a.asksProof(w, r, "", "", wrong)
		return
	}
	if how != byPIN {
		a.limiter.refund(key)
	}
	a.showed(a.sessionID(r), u.ID)
	writeJSON(w, ok)
}

// showed: the person showed who they are, so the next minutes don't ask, and a PIN that was
// wrong too often has its tries again.
func (a *App) showed(session string, uid int64) {
	_, _ = a.st.exec(`UPDATE sessions SET created=? WHERE id=? AND user_id=?`, now(), session, uid)
	_, _ = a.st.exec(`UPDATE asking SET tries=0 WHERE user_id=?`, uid)
}

// checkPIN counts the try before it looks, so many at once are no more than a few.
func (a *App) checkPIN(u *User, pin string) bool {
	res, err := a.st.exec(`UPDATE asking SET tries=tries+1 WHERE user_id=? AND pw=? AND pin<>'' AND tries<?`, u.ID, sha(u.pwHash), pinTries)
	if err != nil {
		return false
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return false
	}
	var hash string
	_ = a.st.db.QueryRow(`SELECT pin FROM asking WHERE user_id=?`, u.ID).Scan(&hash)
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(pin)) == nil
}

// confirmWith is the answer by Google or Apple: that account, chosen just now by whoever
// sits at this browser. The provider isn't made to ask for its own password again.
func (a *App) confirmWith(w http.ResponseWriter, r *http.Request, f *signinFlowWith, id *broker.Identity) {
	u, _ := a.linkedTo(id.Issuer, id.Subject)
	if u == nil || u.ID != f.uid {
		a.confirmStops(w, r, f, "That isn't the "+providerName[f.way.id]+" account you sign in with here.")
		return
	}
	a.showed(f.session, f.uid)
	if f.popup {
		windowEnds(w, "Confirmed")
		return
	}
	http.Redirect(w, r, f.next, http.StatusSeeOther)
}

// confirmStops: note is empty when they changed their mind.
func (a *App) confirmStops(w http.ResponseWriter, r *http.Request, f *signinFlowWith, note string) {
	if !f.popup {
		a.halt(w, r, &halted{note: note, next: settingsPage}) // where the page shows it
		return
	}
	if note == "" {
		note = "Nothing was confirmed"
	}
	windowEnds(w, note)
}

// windowEnds is the last page in the window that was opened for Google or Apple.
func windowEnds(w http.ResponseWriter, title string) {
	nonce, h := randToken(16), w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'nonce-"+nonce+"'; script-src 'nonce-"+nonce+"'; frame-ancestors 'none'; base-uri 'none'")
	fmt.Fprintf(w, `<!DOCTYPE html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>%s</title><style nonce="%s">:root{color-scheme:light dark}body{font:17px system-ui,sans-serif;display:grid;place-content:center;min-height:90vh;text-align:center;padding:0 24px}h1{font-size:22px}</style><h1>%[1]s</h1><p>You can close this window.</p><script nonce="%[2]s">window.close()</script>`, html.EscapeString(title), nonce)
}

// ---- choosing it ----

type askingView struct {
	Way  string   `json:"way"`
	Ways []string `json:"ways"`
}

func (a *App) askingOf(u *User) askingView { return askingView{a.asksBy(u), a.mayAskBy(u)} }

// apiSetAsking: {way, pin}. It is asked in the way that held until now.
func (a *App) apiSetAsking(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	var in struct{ Way, PIN string }
	if readJSON(r, &in) != nil || !slices.Contains([]string{byProvider, byCode, byPassword, byPIN, byOK}, in.Way) {
		httpErr(w, 400, "bad request")
		return
	}
	if !slices.Contains(a.mayAskBy(u), in.Way) {
		httpErr(w, 409, "You can't choose that here.")
		return
	}
	if in.Way == byPIN && !pinOK.MatchString(in.PIN) {
		httpErr(w, 400, "A PIN has 4 to 8 digits.")
		return
	}
	title, text := "Change how you confirm?", ""
	if in.Way == byOK {
		title, text = "Confirm with OK only?", "Then anyone at a browser where you are signed in can lock you out or take over what you manage."
	}
	if !a.sure(w, r, title, text) {
		return
	}
	pin := ""
	if in.Way == byPIN {
		h, err := bcrypt.GenerateFromPassword([]byte(in.PIN), 12)
		if err != nil {
			httpErr(w, 500, err.Error())
			return
		}
		pin = string(h)
	}
	if _, err := a.st.exec(`INSERT INTO asking(user_id,way,pin,tries,pw) VALUES(?,?,?,0,?) ON CONFLICT(user_id) DO UPDATE SET way=excluded.way, pin=excluded.pin, tries=0, pw=excluded.pw`, u.ID, in.Way, pin, sha(u.pwHash)); err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	a.apiSignin(w, r)
}

// changeOf names what a change of someone's account does, for the question.
func changeOf(name string, password bool, admin, disabled *bool, reset bool) string {
	switch {
	case password:
		return "Set a new password for " + name + "?"
	case reset:
		return "Turn off the authenticator app of " + name + "?"
	case admin != nil && *admin:
		return "Make " + name + " an admin?"
	case admin != nil:
		return "Take admin rights from " + name + "?"
	case disabled != nil && *disabled:
		return "Stop " + name + " from signing in?"
	case disabled != nil:
		return "Let " + name + " sign in again?"
	}
	return "Change what " + strings.TrimSpace(name) + " can open?"
}
