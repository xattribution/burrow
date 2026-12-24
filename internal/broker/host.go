package broker

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"net/url"

	"burrow/internal/account"
)

// A Connect server inside another program, which has users of its own: Burrow on a
// NAS. That program says who is signed in, so there are no passwords or providers
// here. It is also a device on every account, and the one that lets others in.

// Person is someone the program around this server has signed in. ID is never reused.
type Person struct{ ID, Name string }

// People stands in for sign-in providers when the server runs inside a program with users.
type People interface {
	Browser(r *http.Request) (*Person, error) // who is signed in to this browser; nil: nobody
	Active(id string) bool                    // may this person's account be used now
}

const issHost = "host" // iss of accounts that belong to a Person

var errTurnedOff = &fault{403, "This username is turned off on the NAS.", "turned_off"}

func (p Person) who() *who {
	return &who{Iss: issHost, Sub: p.ID, Provider: byPassword, Email: p.Name}
}

// active refuses an account whose person was turned off.
func (s *Server) active(acct string) error {
	if s.cfg.People == nil {
		return nil
	}
	a, err := s.st.account(acct)
	if err != nil {
		return err
	}
	if a == nil || a.Iss != issHost || !s.cfg.People.Active(a.Sub) {
		return errTurnedOff
	}
	return nil
}

// hostSignin goes on to the question about the device with whoever is signed in to the
// program, or has them sign in there first. again=1 asks for another person. It stays in
// the address that is passed on, so the login page knows to ask, and drops it.
func (s *Server) hostSignin(w http.ResponseWriter, r *http.Request, a ask, query string) error {
	if a.Device == "" { // only the website, and the program has its own
		return seeOther(w, "/")
	}
	if err := s.signinRate(r); err != nil {
		return err
	}
	var p *Person
	if r.URL.Query().Get("again") != "1" {
		var err error
		if p, err = s.cfg.People.Browser(r); err != nil {
			return err
		}
	}
	if p == nil {
		return seeOther(w, s.cfg.LoginPage+"?next="+url.QueryEscape(withQuery("/signin", query)))
	}
	return s.vouched(w, r, &flow{ask: a, provider: issHost, browser: s.browser(w, r), who: p.who(), expires: s.now().Add(flowTTL)})
}

// query is the ask as it came in the address.
func (a ask) query() url.Values {
	if a.UserCode != "" {
		return url.Values{"user_code": {a.UserCode}}
	}
	q := url.Values{"device": {a.Device}, "challenge": {a.Challenge}, "redirect": {a.Redirect}, "state": {a.State}}
	if a.Kind != "" {
		q.Set("kind", a.Kind)
	}
	return q
}

// HostDevice puts the program's own device on a person's account, which it makes if need
// be, and returns the account's id. The device can then start the list, and no other can;
// nobody can take it off again. Calling it again changes nothing. A new device takes the
// place of an earlier one whose key was lost.
func (s *Server) HostDevice(p Person, dev account.Public, kind string) (acct string, err error) {
	if s.cfg.People == nil {
		return "", errors.New("this Connect server doesn't run inside another program")
	}
	if err := dev.Valid(); err != nil {
		return "", err
	}
	if !validKind(kind) {
		return "", errBad
	}
	if !s.cfg.People.Active(p.ID) {
		return "", errTurnedOff
	}
	a, _, err := s.enroll(p.who(), dev, kind)
	if err != nil {
		return "", err
	}
	// kept in the database, so it holds before the program has called this after a restart
	_, err = s.st.exec(`INSERT INTO settings(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, hostKey(a.ID), dev.ID())
	return a.ID, err
}

func hostKey(acct string) string { return "host " + acct }

// hostDevice is the program's own device on an account, "" if it has none.
func (s *Server) hostDevice(acct string) (id string, err error) {
	err = s.st.db.QueryRow(`SELECT v FROM settings WHERE k=?`, hostKey(acct)).Scan(&id)
	if errors.Is(err, errNoRows) {
		err = nil
	}
	return id, err
}

// Suspend ends what a person's devices have open: tunnels, event streams and relayed
// requests. Active must already say no, or they connect again.
func (s *Server) Suspend(personID string) {
	a, err := s.st.acctWhere(`iss=? AND sub=?`, issHost, personID)
	if err != nil {
		s.cfg.Logf("couldn't cut off a person who was turned off: %v", err)
	} else if a != nil {
		s.endAll(a.ID)
	}
}

// DeletePerson deletes a person's account, if there is one. Active must already say no.
// No files are touched on any device.
func (s *Server) DeletePerson(personID string) error {
	a, err := s.st.acctWhere(`iss=? AND sub=?`, issHost, personID)
	if err != nil || a == nil {
		return err
	}
	if err := s.deleteAccount(context.Background(), a.ID); err != nil && err != errNotFound {
		return err
	}
	_, err = s.st.exec(`DELETE FROM settings WHERE k=?`, hostKey(a.ID))
	return err
}

// ForgetSignins ends every sign-in of a person that isn't finished: pages that are open,
// codes not yet used, and devices that wait to be let in. Devices on the list stay. It is
// for after a password reset, once the program no longer knows the browsers it let in.
func (s *Server) ForgetSignins(personID string) error {
	theirs := func(w *who) bool { return w != nil && w.Iss == issHost && w.Sub == personID }
	s.flows.mu.Lock()
	maps.DeleteFunc(s.flows.consents, func(_ string, f *flow) bool { return theirs(f.who) })
	maps.DeleteFunc(s.flows.grants, func(_ string, g *grant) bool { return theirs(g.who) })
	maps.DeleteFunc(s.flows.codes, func(_ string, u *userCode) bool { return theirs(u.who) })
	s.flows.mu.Unlock()
	a, err := s.st.acctWhere(`iss=? AND sub=?`, issHost, personID)
	if err != nil || a == nil {
		return err
	}
	mu := s.lock(a.ID)
	mu.Lock()
	defer mu.Unlock()
	r, err := s.roster(a.ID)
	if err != nil {
		return err
	}
	devs, err := s.st.devices(a.ID)
	if err != nil {
		return err
	}
	for id, d := range devs {
		if d.Removed == 0 && (r == nil || !r.Has(id)) {
			if _, err := s.st.exec(`DELETE FROM devices WHERE id=?`, id); err != nil { // its request to join goes with it
				return err
			}
		}
	}
	s.hub.fire(a.ID, "joins")
	return nil
}
