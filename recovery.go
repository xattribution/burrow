package main

// The recovery address: a person's way back in when the password is forgotten or Google
// can't be reached. It counts once a code sent there was typed, and it ends with a reset by
// an admin, like the linked accounts.

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// pw is the password of the time a row was written, as in identities: an older version
// doesn't know these tables, and a reset there has to end this way in too.
const recoverySchema = `
CREATE TABLE IF NOT EXISTS recovery_emails (user_id INTEGER PRIMARY KEY, email TEXT NOT NULL, pw TEXT NOT NULL, created INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS resets (hash TEXT PRIMARY KEY, user_id INTEGER NOT NULL UNIQUE, pw TEXT NOT NULL, expires INTEGER NOT NULL);
`

const resetTTL = 30 * time.Minute

func (a *App) recoveryOf(u *User) (email string) {
	if a.with != nil {
		_ = a.st.db.QueryRow(`SELECT email FROM recovery_emails WHERE user_id=? AND pw=?`, u.ID, sha(u.pwHash)).Scan(&email)
	}
	return
}

func recoveryKey(u *User) string { return "recovery " + strconv.FormatInt(u.ID, 10) }

// apiSetRecovery: {email} mails a code there. What was set before stays until it is typed.
func (a *App) apiSetRecovery(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	if r.Method == http.MethodDelete {
		was := a.recoveryOf(u)
		if !a.sure(w, r, "Remove your recovery email?", "") {
			return
		}
		_, _ = a.st.exec(`DELETE FROM recovery_emails WHERE user_id=?`, u.ID)
		_, _ = a.st.exec(`DELETE FROM resets WHERE user_id=?`, u.ID)
		a.tellOld(u, was)
		a.apiSignin(w, r)
		return
	}
	var in struct{ Email string }
	if readJSON(r, &in) != nil {
		httpErr(w, 400, "bad request")
		return
	}
	email, err := cleanEmail(in.Email)
	if err != nil {
		httpErr(w, 400, sentence(err)+".")
		return
	}
	if !a.mail.on() {
		httpErr(w, 409, "This server can't send mail yet. An admin sets it up in Settings.")
		return
	}
	if !a.sure(w, r, "Make "+email+" your recovery email?", "Whoever reads mail there can get into your account.") {
		return
	}
	if !a.limiter.take("mail-code:"+strconv.FormatInt(u.ID, 10), 5, time.Hour) {
		httpErr(w, 429, "Too many codes were sent. Wait an hour.")
		return
	}
	code := a.mailed.make(recoveryKey(u), email)
	if code == "" {
		httpErr(w, 503, sentence(errors.New(errBusy))+".")
		return
	}
	if err := a.mail.send(r.Context(), email, code+" is your code for "+a.host.host, fmt.Sprintf("Type this code to make this the recovery email of %s on %s:\n\n%s\n\nIt works for 10 minutes. If you didn't ask for it, ignore this mail.", u.Name, a.host.host, code)); err != nil {
		httpErr(w, 409, strings.TrimSuffix(sentence(err), ".")+".")
		return
	}
	writeJSON(w, map[string]string{"sent": email})
}

func (a *App) apiRecoveryCode(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	var in struct{ Code string }
	if readJSON(r, &in) != nil {
		httpErr(w, 400, "bad request")
		return
	}
	email := a.mailed.check(recoveryKey(u), in.Code)
	if email == "" {
		httpErr(w, 400, "That code is wrong or too old.")
		return
	}
	was := a.recoveryOf(u)
	if _, err := a.st.exec(`INSERT INTO recovery_emails(user_id,email,pw,created) VALUES(?,?,?,?) ON CONFLICT(user_id) DO UPDATE SET email=excluded.email, pw=excluded.pw, created=excluded.created`, u.ID, email, sha(u.pwHash), now()); err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	_, _ = a.st.exec(`DELETE FROM resets WHERE user_id=?`, u.ID) // sent to the old address
	if !strings.EqualFold(was, email) {
		a.tellOld(u, was)
	}
	a.apiSignin(w, r)
}

func (a *App) tellOld(u *User, was string) {
	if was != "" && a.mail.on() {
		a.mail.soon(was, "Your recovery email on "+a.host.host+" was changed", fmt.Sprintf("This address is no longer the recovery email of %s on %s.\n\nIf that wasn't you, sign in and change your password now, or ask whoever runs the server.", u.Name, a.host.host))
	}
}

// ---- forgot the password ----

// apiForgot answers the same at the same time for every name: whether there is someone, and
// whether they have an address, is looked up after the answer.
func (a *App) apiForgot(w http.ResponseWriter, r *http.Request) {
	var in struct{ User string }
	if readJSON(r, &in) != nil {
		httpErr(w, 400, "bad request")
		return
	}
	if !a.mail.on() {
		httpErr(w, 404, "This server can't send mail.")
		return
	}
	name := strings.ToLower(trunc(strings.TrimSpace(in.User), 64))
	l := a.loginLimits(r, name) // so that strangers can't use up the tries of the person's own browser
	if !a.limiter.take("forgot:"+l.ip, 10, time.Hour) || !a.limiter.take("forgot-user:"+l.user, 5, time.Hour) {
		httpErr(w, 429, "Too many attempts. Wait an hour.")
		return
	}
	go a.mailReset(name)
	writeJSON(w, map[string]bool{"ok": true})
}

func (a *App) mailReset(name string) {
	u, err := a.userByName(name)
	if err != nil || u.Disabled {
		return
	}
	to := a.recoveryOf(u)
	if to == "" || !a.limiter.take("forgot-all", 60, time.Hour) { // counts mails, not made-up names
		return
	}
	tok := randToken(32)
	if _, err := a.st.exec(`INSERT INTO resets(hash,user_id,pw,expires) VALUES(?,?,?,?) ON CONFLICT(user_id) DO UPDATE SET hash=excluded.hash, pw=excluded.pw, expires=excluded.expires`, sha(tok), u.ID, sha(u.pwHash), time.Now().Add(resetTTL).Unix()); err != nil {
		return
	}
	subject, what := "Set a new password on "+a.host.host, "set a new password for "+u.Name
	if u.pwHash == "" {
		subject, what = "Sign in on "+a.host.host, "sign in as "+u.Name
	}
	// in the fragment, so it isn't in a proxy's log
	a.mail.soon(to, subject, fmt.Sprintf("Open this to %s on %s. It works once, for 30 minutes:\n\n%s/#reset=%s\n\nIf you didn't ask for it, ignore this mail. Nothing has changed.", what, a.host.host, a.host.url, tok))
}

const resetOver = "This link was used already or has expired. Ask for a new one."

// resetFor is the user a mailed link is for, or nil when it is over.
func (a *App) resetFor(hash string) *User {
	var uid int64
	var pw string
	if a.st.db.QueryRow(`SELECT user_id,pw FROM resets WHERE hash=? AND expires>?`, hash, now()).Scan(&uid, &pw) != nil {
		return nil
	}
	if u := a.activeUser(uid); u != nil && pw == sha(u.pwHash) {
		return u
	}
	return nil
}

// apiReset: {token} says whom a mailed link is for and what it asks. With go it sets the
// password and signs in. Someone whose password is off is only signed in, once, so that
// they can link another account.
func (a *App) apiReset(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token, Password, Code string
		Go                    bool
	}
	if readJSON(r, &in) != nil {
		httpErr(w, 400, "bad request")
		return
	}
	if !a.limiter.take("reset:"+limitIP(a.clientIP(r)), 60, 15*time.Minute) {
		httpErr(w, 429, "Too many attempts. Wait 15 minutes.")
		return
	}
	u := a.resetFor(sha(in.Token))
	if u == nil {
		httpErr(w, 410, resetOver)
		return
	}
	if !in.Go {
		writeJSON(w, map[string]any{"username": u.Name, "password": u.pwHash != "", "code": u.TwoFA})
		return
	}
	hash := ""
	if u.pwHash != "" {
		if err := checkNewPassword(in.Password); err != nil {
			httpErr(w, 400, sentence(err)+".")
			return
		}
	}
	if u.TwoFA && !a.codeOK(w, u, loginLimit{code: " reset", codes: 10}, in.Code) {
		return
	}
	if u.pwHash != "" {
		h, err := bcrypt.GenerateFromPassword([]byte(in.Password), 12)
		if err != nil {
			httpErr(w, 500, err.Error())
			return
		}
		hash = string(h)
	}
	err := a.st.tx(func(tx *sql.Tx) error {
		res, err := tx.Exec(`DELETE FROM resets WHERE hash=?`, sha(in.Token))
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return errTooLate
		}
		if res, err = tx.Exec(`UPDATE users SET pw_hash=? WHERE id=? AND pw_hash=? AND disabled=0`, hash, u.ID, u.pwHash); err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return errTooLate
		}
		_, err = tx.Exec(`DELETE FROM sessions WHERE user_id=?`, u.ID)
		return err
	})
	if err == errTooLate {
		httpErr(w, 410, resetOver)
		return
	}
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	a.keepLinks(u.ID, u.pwHash)
	a.newSession(w, r, u.ID)
	a.rememberBrowser(w, r, u.ID)
	writeJSON(w, map[string]bool{"password": hash != ""})
}
