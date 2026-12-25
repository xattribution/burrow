package main

// What a server asks of everyone who signs in: an authenticator app, and no passwords. Both
// are off until an admin turns them on, and only where Google and Apple can be used too
// (signinwith.go).

import (
	"database/sql"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"burrow/internal/broker"
)

const (
	stepKey   = "second_step"      // "required"
	countKey  = "second_step_with" // "1": Google and Apple count as one
	noPassKey = "no_passwords"     // "1"
)

func (a *App) stepRequired() bool   { return a.with != nil && a.st.get(stepKey) == "required" }
func (a *App) providersCount() bool { return a.st.get(countKey) == "1" }
func (a *App) passwordsOff() bool   { return a.with != nil && a.st.get(noPassKey) == "1" }

const errNoPasswords = "Passwords are off on this server."

// trusts: a provider is enough for u without the code. mark is what u chose for it.
func (a *App) trusts(u *User, mark string) bool {
	return u.TwoFA && mark == u.trustMark() && (!a.stepRequired() || a.providersCount())
}

// ---- sessions that still lack the second step ----

// sessionOf is whose session a browser has. lacks: they have to set up an authenticator app
// before it opens anything. sessionUser answers nil then, so nothing has to remember to ask.
func (a *App) sessionOf(r *http.Request) (u *User, lacks bool) {
	id := a.sessionID(r)
	if id == "" {
		return nil, false
	}
	var exp, uid int64
	if err := a.st.db.QueryRow(`SELECT expires,user_id FROM sessions WHERE id=?`, id).Scan(&exp, &uid); err != nil || exp <= now() {
		return nil, false
	}
	if u = a.activeUser(uid); u == nil || u.TwoFA || !a.stepRequired() {
		return u, false
	}
	return u, a.sessionWay(id) == "" || !a.providersCount()
}

func (a *App) sessionID(r *http.Request) string {
	c, err := r.Cookie(loginCookie(r))
	if err != nil || c.Value == "" {
		return ""
	}
	return sha(c.Value)
}

// sessionWay is the provider a session began with, "" for a password.
func (a *App) sessionWay(id string) (way string) {
	if a.with != nil {
		_ = a.st.db.QueryRow(`SELECT way FROM sessions WHERE id=?`, id).Scan(&way)
	}
	return
}

func (a *App) setSessionWay(id, way string) {
	if a.with != nil && way != "" {
		_, _ = a.st.exec(`UPDATE sessions SET way=? WHERE id=?`, way, id)
	}
}

// enrolling is who signed in a moment ago and has to set up an authenticator app now. With
// an older session they sign in again first: it alone must not put the second step on
// whatever phone is at hand.
func (a *App) enrolling(r *http.Request) *User {
	u, lacks := a.sessionOf(r)
	if u == nil || !lacks {
		return nil
	}
	var exp int64
	_ = a.st.db.QueryRow(`SELECT expires FROM sessions WHERE id=?`, a.sessionID(r)).Scan(&exp)
	if exp-int64(sessionTTL/time.Second) < now()-int64(freshSession/time.Second) {
		return nil
	}
	return u
}

// enrollPassword: a browser that is signed in to Google says nothing about who sits at it, so
// whoever came that way and has a password types it before the second step goes on a phone.
func (a *App) enrollPassword(r *http.Request, u *User) bool {
	var created int64
	_ = a.st.db.QueryRow(`SELECT created FROM sessions WHERE id=?`, a.sessionID(r)).Scan(&created)
	return u.pwHash != "" && now()-created > int64(freshSession/time.Second)
}

// requireEnrolling is requireSession that also lets those in who are setting it up.
func (a *App) requireEnrolling(next http.HandlerFunc) http.HandlerFunc {
	full := a.requireSession(next)
	return func(w http.ResponseWriter, r *http.Request) {
		if u := a.enrolling(r); u != nil {
			sameSite(func(w http.ResponseWriter, r *http.Request) { next(w, withAuth(r, authInfo{user: u})) })(w, r)
			return
		}
		full(w, r)
	}
}

// ---- the admin's side ----

type signinRules struct {
	Required  bool `json:"required"`
	Counts    bool `json:"counts"`
	Passwords bool `json:"passwords"`
}

func (a *App) rules() signinRules {
	return signinRules{a.stepRequired(), a.providersCount(), !a.passwordsOff()}
}

// apiSetRules: {required, counts, passwords}. Turning passwords off goes by the provider
// (offWith), which shows that it works.
func (a *App) apiSetRules(w http.ResponseWriter, r *http.Request) {
	var in struct{ Required, Counts, Passwords *bool }
	if readJSON(r, &in) != nil || in.Passwords != nil && !*in.Passwords {
		httpErr(w, 400, "bad request")
		return
	}
	if in.Required != nil && *in.Required && !userOf(r).TwoFA {
		httpErr(w, 409, "Set up your own authenticator app first.")
		return
	}
	if !a.sure(w, r) {
		return
	}
	set := func(k, on string, v *bool) {
		if v != nil {
			a.st.set(k, map[bool]string{true: on}[*v])
		}
	}
	set(countKey, "1", in.Counts)
	set(stepKey, "required", in.Required)
	if in.Passwords != nil {
		a.st.set(noPassKey, "")
	}
	for _, id := range a.ids(`SELECT id FROM users WHERE disabled=0`) {
		a.saidTo(id) // open pages look again, and find that they have to sign in
	}
	writeJSON(w, a.rules())
}

// ---- turning passwords off ----

// blocked says why passwords can't be turned off for these users, "" when they can.
func (a *App) blocked(us []*User) string {
	var who []string
	for _, u := range us {
		if len(a.linkedWays(u, "")) == 0 {
			who = append(who, u.Name)
		}
	}
	switch n := len(who); {
	case n == 0:
		return ""
	case n == 1:
		return who[0] + " has no Google or Apple account linked that works here."
	case n > 3:
		who = append(who[:3], fmt.Sprintf("%d more", n-3))
	}
	return strings.Join(who[:len(who)-1], ", ") + " and " + who[len(who)-1] + " have no Google or Apple account linked that works here."
}

func (a *App) withPassword() (us []*User) {
	for _, id := range a.ids(`SELECT id FROM users WHERE disabled=0 AND pw_hash<>''`) {
		if u := a.activeUser(id); u != nil {
			us = append(us, u)
		}
	}
	return
}

// offWith turns off the password of one person, or of everyone, once they came back from
// the provider they will depend on. There is no switch to undo it by: the password is gone,
// under an older version too, and a new one can be set.
func (a *App) offWith(w http.ResponseWriter, r *http.Request, f *signinFlowWith, id *broker.Identity) {
	a.adminMu.Lock() // with unlinking and with turning a provider off
	defer a.adminMu.Unlock()
	name, all := providerName[f.way.id], f.what == "no-passwords"
	stop := func(note string) { a.halt(w, r, &halted{note: note, next: settingsPage}) }
	u, _ := a.linkedTo(id.Issuer, id.Subject)
	if u == nil || u.ID != f.uid || all && !u.Admin {
		stop("That isn't the " + name + " account you sign in with here.")
		return
	}
	var one int
	if a.st.db.QueryRow(`SELECT 1 FROM sessions WHERE id=? AND user_id=? AND expires>?`, f.session, u.ID, now()).Scan(&one) != nil {
		stop("You were signed out in the meantime. Sign in and try again.")
		return
	}
	us := []*User{u}
	if all {
		us = a.withPassword()
	}
	if why := a.blocked(us); why != "" {
		stop(why)
		return
	}
	// Later the provider has to say that someone signed in just now, where today the
	// password is asked for. One that never says so would leave people stuck, unless they
	// have an authenticator app.
	at := provedAt(id)
	if now()-at > int64(freshSession/time.Second) && slices.ContainsFunc(us, func(u *User) bool { return !u.TwoFA }) {
		if all {
			stop(name + " didn't confirm that you signed in just now. Sign out of " + name + " in this browser and try again, or have everyone set up an authenticator app first.")
		} else {
			stop(name + " didn't confirm that you signed in just now. Sign out of " + name + " in this browser and try again, or set up an authenticator app first.")
		}
		return
	}
	if err := a.dropPasswords(u.ID, all); err != nil {
		log.Printf("connect: turning passwords off: %v", err)
		stop("That didn't work. Try again.")
		return
	}
	if all {
		log.Printf("connect: %s turned passwords off for everyone", u.Name)
	} else {
		log.Printf("connect: %s turned their password off", u.Name)
		_, _ = a.st.exec(`DELETE FROM sessions WHERE user_id=? AND id<>?`, u.ID, f.session)
	}
	_, _ = a.st.exec(`UPDATE sessions SET created=max(created,?) WHERE id=?`, at, f.session)
	a.setSessionWay(f.session, f.way.id)
	a.rememberBrowser(w, r, u.ID)
	http.Redirect(w, r, settingsPage, http.StatusSeeOther)
}

// dropPasswords takes the password of one user, or of everyone, also of those who are turned
// off, and carries over what is tied to it.
func (a *App) dropPasswords(id int64, all bool) error {
	return a.st.tx(func(tx *sql.Tx) error {
		was := map[int64]string{}
		rows, err := tx.Query(`SELECT id,pw_hash FROM users WHERE pw_hash<>'' AND (id=? OR ?)`, id, all)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var hash string
			if err := rows.Scan(&id, &hash); err != nil {
				return err
			}
			was[id] = hash
		}
		if err := rows.Err(); err != nil {
			return err
		}
		for id, hash := range was {
			for _, t := range []string{"identities", "recovery_emails"} {
				if _, err := tx.Exec(`UPDATE `+t+` SET pw=? WHERE user_id=? AND pw=?`, sha(""), id, sha(hash)); err != nil {
					return err
				}
			}
			if _, err := tx.Exec(`UPDATE users SET pw_hash='' WHERE id=?`, id); err != nil {
				return err
			}
		}
		if !all {
			return nil
		}
		_, err = tx.Exec(`INSERT INTO settings(k,v) VALUES(?,'1') ON CONFLICT(k) DO UPDATE SET v='1'`, noPassKey)
		return err
	})
}
