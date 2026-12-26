package main

// Links for certain people: a list of email addresses, and only who proves one of them gets
// past the first page. Google or Apple prove it, or a code by mail.
//
// The proof makes no user and opens nothing else. It is a cookie for one link that says
// whose browser this is. Whether that address is on the list is looked up at every request,
// so taking someone off ends their visit at once.
//
// The provider sends people back to this server's own name only. Where links have another
// one, the visitor goes there and comes back with a ticket that is good once, for a minute,
// in the browser that began.

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"burrow/internal/broker"
)

// peopleMark comes before the password hash of a link that is limited to people. No password
// matches it, so an older version, which knows nothing of the list, opens such a link for
// nobody.
const peopleMark = "people|"

const peopleSchema = `
CREATE TABLE IF NOT EXISTS share_people (share_id TEXT NOT NULL, email TEXT NOT NULL, added INTEGER NOT NULL, PRIMARY KEY(share_id, email)) WITHOUT ROWID;
`

const (
	peopleMax  = 50 // for one link
	peopleTTL  = 12 * time.Hour
	ticketTTL  = time.Minute
	linkState  = "link-" // begins the state of a flow for a link
	linkMails  = 300     // one user's links to people, a day
	linkCookie = "__Host-burrow_link"
)

var bindOK = regexp.MustCompile(`^[0-9a-f]{64}$`)

type errPeople struct{ error }

func startSharePeople(st *Store) error {
	if _, err := st.db.Exec(peopleSchema); err != nil {
		return err
	}
	_, _ = st.exec(`ALTER TABLE share_events ADD COLUMN who TEXT NOT NULL DEFAULT ''`) // "duplicate column" means already applied
	// Lists of links that are gone, also where an older version made a new one with the same
	// address. And that version drops the mark when someone changes the password there: the
	// list still counts.
	_, _ = st.exec(`DELETE FROM share_people WHERE NOT EXISTS (SELECT 1 FROM shares s WHERE s.id=share_id AND s.created<=added+60)`)
	_, err := st.exec(`UPDATE shares SET pw_hash='` + peopleMark + `'||pw_hash WHERE pw_hash NOT LIKE '` + peopleMark + `%' AND id IN (SELECT share_id FROM share_people)`)
	return err
}

// ---- the list ----

// linkOrigin is the address that links for people open at, nil when there is none that can
// keep a cookie safe.
func (a *App) linkOrigin() *url.URL {
	if !a.host.on() {
		return nil
	}
	u, err := url.Parse(a.baseURL(nil)) // where the server has a name, the request says nothing
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil
	}
	return u
}

// linkWays are the providers a visitor can prove their address with; none means that links
// can't be limited to people here.
func (a *App) linkWays() []string {
	if a.with == nil || a.linkOrigin() == nil {
		return nil
	}
	return a.with.on()
}

// apiLinkPeople says whether links here can be limited to people, also to the person's
// other devices.
func (a *App) apiLinkPeople(w http.ResponseWriter, r *http.Request) {
	if a.with == nil {
		httpErr(w, 404, "not found")
		return
	}
	writeJSON(w, map[string]any{"providers": refs(a.linkWays()), "mail": a.mail.on(), "devices": a.carries()})
}

// cleanPeople is the list as it is kept and compared: lower case, each once.
func cleanPeople(in []string) ([]string, error) {
	out := []string{}
	for _, s := range in {
		if strings.TrimSpace(s) == "" {
			continue
		}
		e, err := cleanEmail(s)
		if err != nil {
			return nil, errPeople{fmt.Errorf("%q isn't an email address", trunc(strings.TrimSpace(s), 100))}
		}
		if e = strings.ToLower(e); !slices.Contains(out, e) {
			if len(out) == peopleMax {
				return nil, errPeople{fmt.Errorf("a link can be for %d people at most", peopleMax)}
			}
			out = append(out, e)
		}
	}
	return out, nil
}

// newPeople checks the list of a link that is about to be made.
func (a *App) newPeople(in *ShareInput) error {
	if in.People == nil {
		if in.MailPeople {
			return errPeople{errors.New("say whom to email the link")}
		}
		return nil
	}
	list, err := cleanPeople(in.People)
	switch {
	case err != nil:
		return err
	case in.Mode == "receive":
		return errPeople{errNoReceivePeople}
	case len(list) == 0:
		return errPeople{errors.New("add the email address of someone who may open it")}
	case len(a.linkWays()) == 0:
		return errPeople{errNoPeople}
	case in.MailPeople && !a.mail.on():
		return errPeople{errNoMail}
	}
	in.People = list
	return nil
}

var (
	errNoReceivePeople = errors.New("a code for receiving files works for whoever has it; make an upload link for certain people instead")
	errNoPeople        = errors.New("links for certain people need sign-in with Google or Apple on this server")
	errPeopleMails     = errors.New("you emailed too many links today; make it without emailing it")
)

func setPeople(tx *sql.Tx, id string, list []string) error {
	if _, err := tx.Exec(`DELETE FROM share_people WHERE share_id=?`, id); err != nil {
		return err
	}
	for _, e := range list {
		if _, err := tx.Exec(`INSERT INTO share_people(share_id,email,added) VALUES(?,?,?)`, id, e, now()); err != nil {
			return err
		}
	}
	return nil
}

// limitShare changes who can open a link: a list, or anyone.
func (a *App) limitShare(s Share, list []string, anyone bool) error {
	err := a.tx(func(tx *sql.Tx) error {
		if err := setPeople(tx, s.ID, list); err != nil {
			return err
		}
		q := `UPDATE shares SET pw_hash='` + peopleMark + `'||pw_hash WHERE id=? AND pw_hash NOT LIKE '` + peopleMark + `%'`
		if anyone {
			q = fmt.Sprintf(`UPDATE shares SET pw_hash=substr(pw_hash,%d) WHERE id=? AND pw_hash LIKE '%s%%'`, len(peopleMark)+1, peopleMark)
		}
		_, err := tx.Exec(q, s.ID)
		return err
	})
	if err == nil && !anyone && s.Mode == "drop" { // the code of the sending program asks nobody who they are
		a.shareMu.Lock()
		defer a.shareMu.Unlock()
		a.dropReceive(s)
	}
	return err
}

func (a *App) forgetPeople(id string) {
	if a.with != nil {
		_, _ = a.st.exec(`DELETE FROM share_people WHERE share_id=?`, id)
	}
}

// people is a link's list. Where it can't be read nobody is on it.
func (a *App) people(id string) []string {
	return a.strs(`SELECT email FROM share_people WHERE share_id=? ORDER BY email`, id)
}

func (a *App) onList(id, email string) bool {
	var one int
	return email != "" && a.st.db.QueryRow(`SELECT 1 FROM share_people WHERE share_id=? AND email=?`, id, email).Scan(&one) == nil
}

// ---- whose browser this is ----

type visitorKey struct{}

// visitor is the address a request to a link was let in with, "" where nobody had to prove one.
func visitor(r *http.Request) string {
	s, _ := r.Context().Value(visitorKey{}).(string)
	return s
}

func asVisitor(r *http.Request, email string) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), visitorKey{}, email))
}

func forCookie(id string) string  { return "bf_" + id } // the address
func bindCookie(id string) string { return "bt_" + id } // the browser that went to sign in
func codeCookie(id string) string { return "bc_" + id } // the browser that asked for a code

func setLinkCookie(w http.ResponseWriter, id, name, value string, ttl time.Duration) {
	c := &http.Cookie{Name: name, Value: value, Path: "/s/" + id, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode, MaxAge: int(ttl / time.Second)}
	if value == "" {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

func (a *App) forSig(s Share, email, exp string) string {
	return a.sign(fmt.Sprintf("for|%s|%d|%s|%s", s.ID, s.Created, email, exp))
}

func (a *App) setVisitor(w http.ResponseWriter, s Share, email string) {
	exp := strconv.FormatInt(time.Now().Add(peopleTTL).Unix(), 10)
	setLinkCookie(w, s.ID, forCookie(s.ID), exp+"."+base64.RawURLEncoding.EncodeToString([]byte(email))+"."+a.forSig(s, email, exp), peopleTTL)
}

// provedAs is the address this browser proved for this link, on the list or not.
func (a *App) provedAs(r *http.Request, s Share) string {
	c, err := r.Cookie(forCookie(s.ID))
	if err != nil {
		return ""
	}
	p := strings.Split(c.Value, ".")
	if len(p) != 3 {
		return ""
	}
	email, err := base64.RawURLEncoding.DecodeString(p[1])
	if exp, _ := strconv.ParseInt(p[0], 10, 64); err != nil || exp < now() || !hmacEqual(p[2], a.forSig(s, string(email), p[0])) {
		return ""
	}
	return string(email)
}

// ---- the page in front ----

// doorPage is all a visitor learns before they proved who they are.
type doorPage struct {
	ID        string
	Ways      []providerRef
	Mail      bool   // a code by mail is possible
	As        string // the address they came with, which isn't on the list
	Elsewhere string // where the link opens, when it isn't here
	Note      string
	Email     string // a code may be on its way there
	Typed     string // with EmailErr
	EmailErr  string
	CodeErr   string
}

// what a visitor is told after coming back from the provider
var doorNotes = map[string]string{
	"failed":    "Signing in didn't work. Try again.",
	"unchecked": "That account has no confirmed email address. Use another one.",
}

// doorAction: what the page in front does, and nothing else of a link.
func doorAction(action string) bool {
	return strings.HasPrefix(action, "with-") || action == "in" || action == "code"
}

// peopleGate lets a request to a limited link pass if its browser proved an address on the
// list. Otherwise it answers itself and returns nil. Nothing about the link gets out here.
func (a *App) peopleGate(w http.ResponseWriter, r *http.Request, s Share, action string) *http.Request {
	who := a.provedAs(r, s)
	provider, signin := strings.CutPrefix(action, "with-")
	if a.onList(s.ID, who) {
		if doorAction(action) {
			http.Redirect(w, r, "/s/"+s.ID, http.StatusSeeOther)
			return nil
		}
		if action == "send-check" {
			a.setVisitor(w, s, who) // a send may take longer than the proof lasts
		}
		return asVisitor(r, who)
	}
	if strings.HasPrefix(action, "send-") || strings.HasPrefix(action, "upload") { // a script reads the answer
		if who != "" {
			httpErr(w, http.StatusForbidden, "this link is for certain people")
		} else {
			httpErr(w, http.StatusUnauthorized, "sign in again")
		}
		return nil
	}
	if a.shareState(&s) != "active" {
		a.renderShare(w, http.StatusGone, sharePage{State: "unavailable"})
		return nil
	}
	switch {
	case signin && r.Method == http.MethodGet:
		a.linkSignin(w, r, s, provider)
	case action == "in" && r.Method == http.MethodGet:
		a.redeem(w, r, s)
	case action == "code" && r.Method == http.MethodPost:
		a.linkCode(w, r, s)
	default:
		code := http.StatusUnauthorized
		if who != "" {
			code = http.StatusForbidden
		}
		a.showDoor(w, r, s, code, doorPage{As: who, Note: doorNotes[r.URL.Query().Get("no")]})
	}
	return nil
}

func (a *App) showDoor(w http.ResponseWriter, r *http.Request, s Share, code int, d doorPage) {
	d.ID = s.ID
	if at := a.linkOrigin(); at != nil {
		if a.askedAt(r, at) {
			d.Ways, d.Mail = refs(a.with.on()), a.mail.on()
		} else {
			d.Elsewhere = at.String() + "/s/" + s.ID
		}
	}
	a.renderShare(w, code, sharePage{Door: &d})
}

// askedAt: this request came by the address u.
func (a *App) askedAt(r *http.Request, u *url.URL) bool {
	host := r.Host
	peer, _, _ := net.SplitHostPort(r.RemoteAddr)
	if x := r.Header.Get("X-Forwarded-Host"); x != "" && a.trusted(peer) {
		host = x
	}
	return webHost(host) == webHost(u.Host)
}

func (a *App) tooMany(w http.ResponseWriter) {
	a.renderShare(w, http.StatusTooManyRequests, sharePage{State: "throttled"})
}

// ---- Google and Apple ----

// ticket carries a proof from the server's own name to the name links have.
type ticket struct {
	link, email, bind string
	created           int64
	expires           time.Time
}

// linkFlow: a visitor of a link that has another name than this server comes through here.
func linkFlow(r *http.Request) bool {
	_, action, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/s/"), "/")
	return r.Method == http.MethodGet && (action == "with-google" || action == "with-apple") && bindOK.MatchString(r.URL.Query().Get("b"))
}

// linkSignin sends a visitor to the provider, by way of this server's own name.
func (a *App) linkSignin(w http.ResponseWriter, r *http.Request, s Share, provider string) {
	way, at, page := a.with.way(provider), a.linkOrigin(), "/s/"+s.ID
	if way == nil || at == nil {
		http.Redirect(w, r, page, http.StatusSeeOther)
		return
	}
	if !a.limiter.take("with-link:"+limitIP(a.clientIP(r)), 30, 15*time.Minute) {
		a.tooMany(w)
		return
	}
	back, here, bind := at.String()+page, a.host.linksHere(), ""
	switch {
	case onConnectName(r) && here:
	case onConnectName(r) && linkFlow(r):
		bind = r.URL.Query().Get("b")
	case !here && a.askedAt(r, at):
		b := randToken(24)
		if c, err := r.Cookie(bindCookie(s.ID)); err == nil && len(c.Value) == len(b) {
			b = c.Value // another tab may be on its way too
		}
		setLinkCookie(w, s.ID, bindCookie(s.ID), b, flowTTL)
		http.Redirect(w, r, a.host.url+page+"/with-"+provider+"?b="+sha(b), http.StatusSeeOther)
		return
	case a.askedAt(r, at): // the name leads to the port at home, where nobody can be sent back to
		a.showDoor(w, r, s, http.StatusConflict, doorPage{Note: doorNotes["failed"]})
		return
	default:
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	f := &signinFlowWith{way: way, tag: linkState}
	f.stop = func(w http.ResponseWriter, r *http.Request, note string) {
		to := back
		if note != "" {
			to += "?no=failed"
		}
		http.Redirect(w, r, to, http.StatusSeeOther)
	}
	f.done = func(w http.ResponseWriter, r *http.Request, id *broker.Identity) {
		email, err := cleanEmail(id.Email)
		if err != nil { // the provider didn't check it, or it isn't one people can type
			http.Redirect(w, r, back+"?no=unchecked", http.StatusSeeOther)
			return
		}
		email = strings.ToLower(email)
		if !a.onList(s.ID, email) {
			a.logShare(asVisitor(r, email), s.ID, "refused", "")
		}
		if here {
			a.setVisitor(w, s, email)
			http.Redirect(w, r, back, http.StatusSeeOther)
			return
		}
		t := randToken(24)
		a.with.mu.Lock()
		a.with.sweep()
		a.with.tickets[t] = ticket{s.ID, email, bind, s.Created, time.Now().Add(ticketTTL)}
		a.with.mu.Unlock()
		http.Redirect(w, r, back+"/in?t="+t, http.StatusSeeOther)
	}
	to := a.begin(w, r, f)
	if to == "" {
		return
	}
	mode := http.SameSiteLaxMode
	if way.FormPost() {
		mode = http.SameSiteNoneMode
	}
	setShort(w, linkCookie, s.ID, mode)
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// lostFlow is where someone goes whose sign-in for a link took too long, or "".
func (a *App) lostFlow(r *http.Request, state string) string {
	c, err := r.Cookie(linkCookie)
	at := a.linkOrigin()
	if !strings.HasPrefix(state, linkState) || err != nil || at == nil || !slugRe.MatchString(c.Value) {
		return ""
	}
	return at.String() + "/s/" + c.Value + "?no=failed"
}

func (a *App) redeem(w http.ResponseWriter, r *http.Request, s Share) {
	if a.with == nil {
		http.Redirect(w, r, "/s/"+s.ID, http.StatusSeeOther)
		return
	}
	key := r.URL.Query().Get("t")
	a.with.mu.Lock()
	t, ok := a.with.tickets[key]
	delete(a.with.tickets, key) // once, whatever comes of it
	a.with.mu.Unlock()
	c, err := r.Cookie(bindCookie(s.ID))
	if !ok || err != nil || t.link != s.ID || t.created != s.Created || time.Now().After(t.expires) || !hmacEqual(t.bind, sha(c.Value)) {
		http.Redirect(w, r, "/s/"+s.ID+"?no=failed", http.StatusSeeOther)
		return
	}
	setLinkCookie(w, s.ID, bindCookie(s.ID), "", 0)
	a.setVisitor(w, s, t.email)
	http.Redirect(w, r, "/s/"+s.ID, http.StatusSeeOther)
}

// ---- a code by mail ----

// linkCode mails six digits to an address on the list, and takes them. For any other address
// it says the same.
func (a *App) linkCode(w http.ResponseWriter, r *http.Request, s Share) {
	at := a.linkOrigin()
	if at == nil || !a.mail.on() || !a.askedAt(r, at) {
		a.showDoor(w, r, s, http.StatusConflict, doorPage{})
		return
	}
	if !a.limiter.take("link-code:"+limitIP(a.clientIP(r)), 20, 15*time.Minute) {
		a.tooMany(w)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	email, err := cleanEmail(r.FormValue("email"))
	if err != nil {
		a.showDoor(w, r, s, http.StatusBadRequest, doorPage{Typed: trunc(r.FormValue("email"), 254), EmailErr: "That isn't an email address."})
		return
	}
	email = strings.ToLower(email)
	mine := ""
	if c, err := r.Cookie(codeCookie(s.ID)); err == nil && len(c.Value) == 32 {
		mine = c.Value
	}
	key := func() string { return "link|" + s.ID + "|" + email + "|" + sha(mine) }
	if code := r.FormValue("code"); code != "" {
		if mine == "" || a.mailed.check(key(), code) == "" {
			a.showDoor(w, r, s, http.StatusUnauthorized, doorPage{Email: email, CodeErr: "That code is wrong or too old."})
			return
		}
		setLinkCookie(w, s.ID, codeCookie(s.ID), "", 0)
		a.setVisitor(w, s, email)
		http.Redirect(w, r, "/s/"+s.ID, http.StatusSeeOther)
		return
	}
	if mine == "" {
		mine = randToken(24)
		setLinkCookie(w, s.ID, codeCookie(s.ID), mine, mailCodeTTL)
	}
	if a.onList(s.ID, email) && a.limiter.take("link-mail:"+s.ID+"|"+email, 5, time.Hour) {
		if code := a.mailed.make(key(), email); code != "" {
			a.mail.soon(email, "Your code for a link", fmt.Sprintf("%s\n\nType this code to open the link at %s. It works for 10 minutes.\n\nIf you didn't ask for it, ignore this email.", code, at.Host))
		}
	}
	a.showDoor(w, r, s, http.StatusOK, doorPage{Email: email})
}

// ---- mailing the link ----

// mayMail counts a new link's mails against the day's.
func (a *App) mayMail(u *User, n int) bool {
	key := "link-mails:" + strconv.FormatInt(u.ID, 10)
	for i := range n {
		if !a.limiter.take(key, linkMails, 24*time.Hour) {
			for range i {
				a.limiter.refund(key)
			}
			return false
		}
	}
	return true
}

// mailLink tells everyone on the list about the link, each in a mail of their own. The
// link's activity says how it went.
func (a *App) mailLink(u *User, s Share, to []string) {
	what := cmp.Or(s.Label, "files")
	subject := fmt.Sprintf("%s shared %s with you", u.Name, what)
	if s.Mode == "drop" {
		subject = fmt.Sprintf("%s asks you for files: %s", u.Name, what)
	}
	for _, e := range to {
		var b strings.Builder
		fmt.Fprintf(&b, "%s\n\n%s\n\nOnly %s can open this link.", subject, s.URL, e)
		if s.HasPW {
			b.WriteString(" It also needs a password, which isn't in this email.")
		}
		if s.Expires > 0 {
			fmt.Fprintf(&b, " It works until %s.", time.Unix(s.Expires, 0).Format("Jan 2, 2006, 15:04 MST"))
		}
		if s.Note != "" {
			b.WriteString("\n\n" + s.Note)
		}
		a.mail.soonThen(e, subject, b.String(), func(err error) {
			kind, detail := "mailed", ""
			if err != nil {
				kind, detail = "mail-failed", err.Error()
				log.Printf("mail: a link wasn't sent: %v", err)
			}
			_, _ = a.st.exec(`INSERT INTO share_events(share_id,ts,kind,who,detail) VALUES(?,?,?,?,?)`, s.ID, now(), kind, e, trunc(detail, 500))
		})
	}
}
