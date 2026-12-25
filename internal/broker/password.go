package broker

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"burrow/internal/account"
	"burrow/internal/broker/site"

	"golang.org/x/crypto/bcrypt"
)

// Usernames and passwords, for a server a person runs for themselves. Nobody can
// sign up: the first login is made with the setup key from the log, and each one
// after it with a key the owner prints with "burrow-connect invite". From there on
// a password is one more way to learn who someone is, next to Google and Apple.

const (
	passwordMin = 10 // characters
	passwordMax = 72 // bytes: bcrypt ignores what comes after
	keyTTL      = 24 * time.Hour
	knownTTL    = 365 * 24 * time.Hour

	byPassword = "password" // the provider, and iss of accounts that began with a login
	keyInvite  = "invite"
	keyReset   = "reset"
)

// login is a username and password that opens an account.
type login struct{ ID, Name, Hash, Account string }

func (s *store) loginWhere(where string, args ...any) (*login, error) {
	var l login
	err := s.db.QueryRow(`SELECT id,name,hash,account FROM logins WHERE `+where, args...).Scan(&l.ID, &l.Name, &l.Hash, &l.Account)
	if errors.Is(err, errNoRows) {
		return nil, nil
	}
	return &l, err
}

func (s *store) loginNamed(name string) (*login, error) {
	return s.loginWhere(`lower=?`, strings.ToLower(name))
}

func (s *store) hasLogins() (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM logins)`).Scan(&n)
	return n > 0, err
}

// setupKey is the key for the first login. It follows from the database's secret and
// how many were used, so it isn't stored and the log can show the same one again.
func (s *store) setupKey() (key string, n int, err error) {
	secret, err := s.secret()
	if err != nil {
		return "", 0, err
	}
	err = s.db.QueryRow(`SELECT CAST(v AS INTEGER) FROM settings WHERE k='setups'`).Scan(&n)
	if err != nil && !errors.Is(err, errNoRows) {
		return "", 0, err
	}
	b := make([]byte, 0, 16)
	for i := 0; len(b) < cap(b); i++ {
		h := hmac.New(sha256.New, secret)
		h.Write([]byte("setup\x00" + strconv.Itoa(n) + "." + strconv.Itoa(i)))
		for _, c := range h.Sum(nil) {
			if int(c) < 256-256%len(userLetter) && len(b) < cap(b) { // no letter likelier than another
				b = append(b, userLetter[int(c)%len(userLetter)])
			}
		}
	}
	return spacedKey(string(b)), n, nil
}

func spacedKey(k string) string { return k[:4] + "-" + k[4:8] + "-" + k[8:12] + "-" + k[12:] }

// newKey makes a key that works once. Only its hash is kept.
func (s *store) newKey(kind string, login any, now time.Time) (string, error) {
	k := randFrom(userLetter, 16)
	return spacedKey(k), s.tx(func(t *sqlTx) error {
		if login != nil { // the newest one counts
			if _, err := t.Exec(`DELETE FROM login_keys WHERE login=?`, login); err != nil {
				return err
			}
		}
		_, err := t.Exec(`INSERT INTO login_keys(hash,kind,login,expires) VALUES(?,?,?,?)`, sha(k), kind, login, now.Add(keyTTL).Unix())
		return err
	})
}

// Invite prints a key for one more login, also while the server runs. While there is
// no login yet, that is the setup key, and first is true.
func Invite(dbPath string) (key string, first bool, err error) {
	st, err := openExisting(dbPath)
	if err != nil {
		return "", false, err
	}
	defer st.db.Close()
	some, err := st.hasLogins()
	if err != nil {
		return "", false, err
	}
	if !some {
		key, _, err = st.setupKey()
		return key, true, err
	}
	key, err = st.newKey(keyInvite, nil, time.Now())
	return key, false, err
}

// ResetPassword makes a key that sets a new password for a login. The old password
// works until then.
func ResetPassword(dbPath, name string) (key, shown string, err error) {
	st, err := openExisting(dbPath)
	if err != nil {
		return "", "", err
	}
	defer st.db.Close()
	l, err := st.loginNamed(strings.TrimSpace(name))
	if err != nil {
		return "", "", err
	}
	if l == nil {
		return "", "", fmt.Errorf("nobody has the username %q here", name)
	}
	key, err = st.newKey(keyReset, l.ID, time.Now())
	return key, l.Name, err
}

func openExisting(dbPath string) (*store, error) {
	if _, err := os.Stat(dbPath); err != nil {
		return nil, fmt.Errorf("no database at %s", dbPath)
	}
	return openStore(dbPath)
}

// SetupURL and ResetURL carry the key in the fragment, which browsers don't send, so
// no proxy writes it down.
func SetupURL(server, key string) string { return server + "/setup#" + key }
func ResetURL(server, key string) string { return server + "/reset#" + key }

// firstLaunch: nobody can sign in with a password yet.
func (s *Server) firstLaunch() (bool, error) {
	if !s.cfg.Passwords {
		return false, nil
	}
	some, err := s.st.hasLogins()
	return !some && err == nil, err
}

// LogSetup puts the setup key in the log while it is what the owner needs.
func (s *Server) LogSetup() error {
	first, err := s.firstLaunch()
	if err != nil || !first {
		return err
	}
	key, _, err := s.st.setupKey()
	if err != nil {
		return err
	}
	s.cfg.Logf("first launch: open %s to make your username and password. Setup key: %s", SetupURL(s.cfg.URL, key), key)
	return nil
}

// ---- what people type ----

var (
	errWrongPassword = fail(400, "wrong_password", "That username or password isn't right.")
	errTries         = fail(429, "slow_down", "Too many tries. Wait a minute and try again.")
	errKey           = fail(400, "bad_key", "That key isn't right, was already used or has expired.")
	errTaken         = fail(400, "taken", "That username is taken. Choose another one.")
)

func validName(n string) bool {
	return len(n) >= 2 && len(n) <= 64 && strings.IndexFunc(n, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._-@+", r))
	}) < 0
}

func checkName(n string) error {
	if !validName(n) {
		return fail(400, "bad_name", "A username has 2 to 64 letters, digits or . _ - @ + and no spaces.")
	}
	return nil
}

func checkPassword(p string) error {
	if !utf8.ValidString(p) || utf8.RuneCountInString(p) < passwordMin {
		return fail(400, "bad_password", "The password needs at least "+strconv.Itoa(passwordMin)+" characters.")
	}
	if len(p) > passwordMax {
		return fail(400, "bad_password", "That password is too long. "+strconv.Itoa(passwordMax)+" letters and digits fit, and fewer accented letters or emoji.")
	}
	return nil
}

// ---- hashing ----

// hashesPerAddress is how many places in the queue one address can have.
const hashesPerAddress = 4

// hashFor runs a hash someone asked for. Each one counts against the address, also for
// the right password, so nobody can fill the queue for everyone else by signing in over
// and over. If others used up the address, a browser that signed in as l before can use
// what l has.
func (s *Server) hashFor(r *http.Request, l *login, run func() error) error {
	ip := ipBucket(clientIP(r))
	if !s.hashers.take(ip, hashesPerAddress) {
		return errBusy
	}
	defer s.hashers.drop(ip)
	if !s.hashLimit.allow(ip) && (s.knownBrowser(r, l) == "" || !s.hashLimit.allow("login "+l.ID)) {
		return errTries
	}
	if !s.hashing.take(r.Context()) { // not given back, or leaving early would make waiting free
		return errBusy
	}
	defer s.hashing.drop()
	return run()
}

// hash makes the hash of a new password, for l unless the login is new too.
func (s *Server) hash(r *http.Request, l *login, password string) (h string, err error) {
	err = s.hashFor(r, l, func() (err error) { h, err = s.bcrypt(password); return err })
	return h, err
}

func (s *Server) bcrypt(password string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(password), s.cfg.PasswordCost)
	return string(b), err
}

// matches compares with l's password, or with nobody's if l is nil.
func (s *Server) matches(r *http.Request, l *login, password string) (ok bool, err error) {
	hash := s.noLogin
	if l != nil {
		hash = l.Hash
	}
	err = s.hashFor(r, l, func() error {
		right := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password[:min(len(password), passwordMax)])) == nil
		ok = right && l != nil && len(password) <= passwordMax
		return nil
	})
	return ok, err
}

// checkLogin says whose username and password these are. It answers an unknown name
// and a wrong password alike.
//
// Wrong tries count against the address and against the name. One address runs out
// long before a name does, so it can't keep the name's owner out. Many addresses
// together could, so a browser that signed in as this person before has tries of its own.
func (s *Server) checkLogin(r *http.Request, name, password string) (*login, error) {
	name = strings.TrimSpace(name)
	var l *login
	if validName(name) {
		var err error
		if l, err = s.st.loginNamed(name); err != nil {
			return nil, err
		}
	}
	back := func() {}
	if known := s.knownBrowser(r, l); known != "" {
		if !s.passwordLimit.allow("browser " + known) {
			return nil, errTries
		}
		back = func() { s.passwordLimit.giveBack("browser " + known) }
	} else {
		ip, lower := ipBucket(clientIP(r)), strings.ToLower(name[:min(len(name), 65)])
		if !s.passwordLimit.allow(ip) {
			return nil, errTries
		}
		if !s.nameLimit.allow(lower) {
			return nil, errTries
		}
		back = func() { s.passwordLimit.giveBack(ip); s.nameLimit.giveBack(lower) }
	}
	ok, err := s.matches(r, l, password)
	if err != nil {
		back()
		return nil, err
	}
	if !ok {
		return nil, errWrongPassword
	}
	back()
	return l, nil
}

// knownBrowser is the name of a browser that signed in as l before, or "".
func (s *Server) knownBrowser(r *http.Request, l *login) string {
	id, sig, ok := strings.Cut(s.cookie(r, "known"), ".")
	if l == nil || !ok || !same(sig, s.mac("known", l.ID+"."+id)) {
		return ""
	}
	return id
}

func (s *Server) remember(w http.ResponseWriter, l *login) {
	id := randToken(12)
	s.setCookie(w, "known", id+"."+s.mac("known", l.ID+"."+id), knownTTL, http.SameSiteLaxMode)
}

// who is what the rest of signing in works with. It holds the password's hash, so
// a sign-in that is under way ends when the password changes.
func (l *login) who() *who {
	return &who{Iss: byPassword, Sub: l.ID, Provider: byPassword, Email: l.Name, hash: l.Hash}
}

// whose finds the account someone signs in to, nil if there is none yet.
func (s *Server) whose(w *who) (*acct, error) {
	if w.Iss == issHost && (s.cfg.People == nil || !s.cfg.People.Active(w.Sub)) {
		return nil, errExpired
	}
	if w.Iss != byPassword {
		return s.st.acctWhere(`iss=? AND sub=?`, w.Iss, w.Sub)
	}
	l, err := s.st.loginWhere(`id=? AND hash=?`, w.Sub, w.hash)
	if err != nil {
		return nil, err
	}
	if l == nil {
		return nil, errExpired
	}
	a, err := s.st.account(l.Account)
	if err == nil && a == nil {
		err = errExpired
	}
	return a, err
}

// shown is what to call an account and how its owner signs in. An account from Google
// goes by its username once Google is gone from this server.
func (s *Server) shown(a *acct) (name, provider string, l *login, err error) {
	name, provider = a.Email, a.Provider
	if !s.cfg.Passwords {
		return name, provider, nil, nil
	}
	if l, err = s.st.loginWhere(`account=?`, a.ID); err != nil || l == nil {
		return name, provider, nil, err
	}
	if s.providers[provider] == nil && !(provider == "dev" && s.cfg.Dev) {
		name, provider = l.Name, byPassword
	}
	return name, provider, l, nil
}

// ---- signing in ----

func (s *Server) onlyPasswords() bool {
	return s.cfg.Passwords && len(s.cfg.Providers) == 0 && !s.cfg.Dev
}

func withQuery(path, query string) string {
	if query != "" {
		path += "?" + query
	}
	return path
}

func seeOther(w http.ResponseWriter, to string) error {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Location", to)
	w.WriteHeader(http.StatusSeeOther)
	return nil
}

// passwordPage has only the fields: password was already chosen in the app.
func (s *Server) passwordPage(w http.ResponseWriter, r *http.Request, a ask, name, msg string, status int) error {
	if first, err := s.firstLaunch(); err != nil {
		return err
	} else if first {
		return seeOther(w, withQuery("/setup", r.URL.RawQuery))
	}
	d := site.SignIn{Site: s.cfg.Site, DeviceKind: a.Kind, Error: msg, Username: name,
		Password: withQuery("/signin/password", r.URL.RawQuery), CSRF: s.mac("form", s.browser(w, r))}
	if len(s.cfg.Providers) > 0 {
		d.Others = withQuery("/signin", r.URL.RawQuery)
	}
	return s.render(w, status, "signin.html", d)
}

func (s *Server) passwordPost(w http.ResponseWriter, r *http.Request) error {
	if !s.cfg.Passwords {
		return errNotFound
	}
	if err := s.checkForm(r, s.cookie(r, "browser")); err != nil {
		return err
	}
	a, err := s.parseAsk(r.URL.Query())
	if err != nil {
		return err
	}
	name := strings.TrimSpace(r.PostForm.Get("username"))
	l, err := s.checkLogin(r, name, r.PostForm.Get("password"))
	if err != nil {
		f := s.asFault(err)
		return s.passwordPage(w, r, a, name, f.Msg, f.Status)
	}
	s.remember(w, l)
	return s.vouched(w, r, s.passwordFlow(w, r, a, l))
}

func (s *Server) passwordFlow(w http.ResponseWriter, r *http.Request, a ask, l *login) *flow {
	return &flow{ask: a, provider: byPassword, browser: s.browser(w, r), who: l.who(), expires: s.now().Add(flowTTL)}
}

// ---- making a login ----

func (s *Server) setupPage(w http.ResponseWriter, r *http.Request) error {
	if !s.cfg.Passwords {
		return errNotFound
	}
	a, err := s.parseAsk(r.URL.Query())
	if err != nil {
		return err
	}
	return s.renderSetup(w, r, 200, site.Setup{DeviceKind: a.Kind})
}

func (s *Server) renderSetup(w http.ResponseWriter, r *http.Request, status int, d site.Setup) error {
	var err error
	if d.First, err = s.firstLaunch(); err != nil {
		return err
	}
	d.Site, d.CSRF, d.Action = s.cfg.Site, s.mac("form", s.browser(w, r)), withQuery("/setup", r.URL.RawQuery)
	return s.render(w, status, "setup.html", d)
}

// keyTry limits guessing at keys, like guessing at passwords. A right one is free.
func (s *Server) keyTry(r *http.Request, check func() error) error {
	ip := ipBucket(clientIP(r))
	if !s.passwordLimit.allow(ip) {
		return errTries
	}
	err := check()
	if err == nil {
		s.passwordLimit.giveBack(ip)
	}
	return err
}

func (s *Server) setupPost(w http.ResponseWriter, r *http.Request) error {
	if !s.cfg.Passwords {
		return errNotFound
	}
	if err := s.checkForm(r, s.cookie(r, "browser")); err != nil {
		return err
	}
	a, err := s.parseAsk(r.URL.Query())
	if err != nil {
		return err
	}
	key, name := normalCode(r.PostForm.Get("key")), strings.TrimSpace(r.PostForm.Get("username"))
	var use func(*sqlTx) error
	if err := s.keyTry(r, func() (err error) { use, err = s.loginKey(key); return err }); err != nil {
		f := s.asFault(err)
		return s.renderSetup(w, r, f.Status, site.Setup{DeviceKind: a.Kind, Username: name, Error: f.Msg, Field: "key"})
	}
	l, err := s.addLogin(r, name, r.PostForm.Get("password"), "", use)
	if err != nil {
		f := s.asFault(err)
		d := site.Setup{DeviceKind: a.Kind, Username: name, Error: f.Msg, Field: faultField(f)}
		if d.Field != "key" { // it still works, so it needn't be typed again
			d.Key = spacedKey(key)
		}
		return s.renderSetup(w, r, f.Status, d)
	}
	s.remember(w, l)
	f := s.passwordFlow(w, r, a, l)
	if a.Device == "" {
		f.next = "/account?done=setup"
	}
	return s.vouched(w, r, f)
}

// faultField is the field an error is about.
func faultField(f *fault) string {
	return map[string]string{"bad_key": "key", "bad_name": "username", "taken": "username", "bad_password": "password"}[f.Code]
}

// loginKey checks a key for making a login and returns what uses it up.
func (s *Server) loginKey(key string) (func(*sqlTx) error, error) {
	first, err := s.firstLaunch()
	if err != nil {
		return nil, err
	}
	if first {
		k, n, err := s.st.setupKey()
		if err != nil {
			return nil, err
		}
		if same(key, normalCode(k)) {
			return once(`INSERT INTO settings(k,v) SELECT 'setups',? WHERE NOT EXISTS (SELECT 1 FROM logins)
				ON CONFLICT(k) DO UPDATE SET v=excluded.v WHERE CAST(v AS INTEGER)=?`, strconv.Itoa(n+1), n), nil
		}
	}
	_, use, err := s.printedKey(keyInvite, key)
	return use, err
}

// printedKey finds a key the owner printed, the login it is for and what uses it up.
func (s *Server) printedKey(kind, key string) (login string, use func(*sqlTx) error, err error) {
	err = s.st.db.QueryRow(`SELECT coalesce(login,'') FROM login_keys WHERE hash=? AND kind=? AND expires>?`, sha(key), kind, s.unix()).Scan(&login)
	if errors.Is(err, errNoRows) {
		err = errKey
	}
	return login, once(`DELETE FROM login_keys WHERE hash=?`, sha(key)), err
}

// once is a change that has to find its one row, so of two tries at the same time one fails.
func once(q string, args ...any) func(*sqlTx) error {
	return func(t *sqlTx) error {
		res, err := t.Exec(q, args...)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 1 {
			return err
		}
		return errKey
	}
}

// addLogin makes a login. Without an account it gets a new one. use runs with it: if
// anything fails, a key isn't spent.
func (s *Server) addLogin(r *http.Request, name, password, acct string, use func(*sqlTx) error) (*login, error) {
	if err := checkName(name); err != nil {
		return nil, err
	}
	if err := checkPassword(password); err != nil {
		return nil, err
	}
	if l, err := s.st.loginNamed(name); err != nil {
		return nil, err
	} else if l != nil {
		return nil, errTaken
	}
	h, err := s.hash(r, nil, password)
	if err != nil {
		return nil, err
	}
	l := &login{ID: randToken(16), Name: name, Hash: h, Account: acct}
	now := s.unix()
	return l, s.st.tx(func(t *sqlTx) error {
		if use != nil {
			if err := use(t); err != nil {
				return err
			}
		}
		if acct == "" {
			l.Account = hex.EncodeToString(account.Random(10))
			if _, err := t.Exec(`INSERT INTO accounts(id,iss,sub,provider,email,created,trial_end) VALUES(?,?,?,?,?,?,?)`,
				l.Account, byPassword, l.ID, byPassword, name, now, now+int64(s.cfg.Trial/time.Second)); err != nil {
				return err
			}
		}
		res, err := t.Exec(`INSERT INTO logins(id,lower,name,hash,account) VALUES(?,?,?,?,?) ON CONFLICT DO NOTHING`, l.ID, strings.ToLower(name), name, h, l.Account)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 1 {
			return err
		}
		return errTaken
	})
}

// ---- another password ----

// setPassword ends every sign-in made with the old one: browsers, except keep, and
// devices nobody let onto the list yet. Devices on the list have their own keys and stay.
func (s *Server) setPassword(r *http.Request, l *login, password, keep string, use func(*sqlTx) error) error {
	if err := checkPassword(password); err != nil {
		return err
	}
	h, err := s.hash(r, l, password)
	if err != nil {
		return err
	}
	mu := s.lock(l.Account)
	mu.Lock()
	defer mu.Unlock()
	list, err := s.roster(l.Account)
	if err != nil {
		return err
	}
	devs, err := s.st.devices(l.Account)
	if err != nil {
		return err
	}
	err = s.st.tx(func(t *sqlTx) error {
		if use != nil {
			if err := use(t); err != nil {
				return err
			}
		}
		if err := once(`UPDATE logins SET hash=? WHERE id=? AND hash=?`, h, l.ID, l.Hash)(t); err != nil {
			return err
		}
		if _, err := t.Exec(`DELETE FROM login_keys WHERE login=?`, l.ID); err != nil {
			return err
		}
		if _, err := t.Exec(`DELETE FROM web_sessions WHERE account=? AND hash<>?`, l.Account, keep); err != nil {
			return err
		}
		for id, d := range devs {
			if d.Removed == 0 && (list == nil || !list.Has(id)) {
				if _, err := t.Exec(`DELETE FROM devices WHERE id=?`, id); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if errors.Is(err, errKey) && use == nil {
		return fail(409, "changed", "The password was just changed somewhere else. Sign in again.")
	}
	if err == nil {
		l.Hash = h
	}
	return err
}

func (s *Server) resetPage(w http.ResponseWriter, r *http.Request) error {
	if !s.cfg.Passwords {
		return errNotFound
	}
	return s.renderReset(w, r, 200, site.Reset{})
}

func (s *Server) renderReset(w http.ResponseWriter, r *http.Request, status int, d site.Reset) error {
	d.Site, d.CSRF = s.cfg.Site, s.mac("form", s.browser(w, r))
	return s.render(w, status, "reset.html", d)
}

// resetPost takes the key first. The next page names the login, so a password manager
// knows which one it saves.
func (s *Server) resetPost(w http.ResponseWriter, r *http.Request) error {
	if !s.cfg.Passwords {
		return errNotFound
	}
	if err := s.checkForm(r, s.cookie(r, "browser")); err != nil {
		return err
	}
	key := normalCode(r.PostForm.Get("key"))
	var l *login
	var use func(*sqlTx) error
	if err := s.keyTry(r, func() error {
		id, u, err := s.printedKey(keyReset, key)
		if err != nil {
			return err
		}
		use = u
		if l, err = s.st.loginWhere(`id=?`, id); err == nil && l == nil {
			err = errKey
		}
		return err
	}); err != nil {
		f := s.asFault(err)
		return s.renderReset(w, r, f.Status, site.Reset{Error: f.Msg})
	}
	d := site.Reset{Key: spacedKey(key), Username: l.Name}
	if !r.PostForm.Has("password") {
		return s.renderReset(w, r, 200, d)
	}
	if err := s.setPassword(r, l, r.PostForm.Get("password"), "", use); err != nil {
		f := s.asFault(err)
		d.Error = f.Msg
		if f.Code == "bad_key" {
			d = site.Reset{Error: f.Msg}
		}
		return s.renderReset(w, r, f.Status, d)
	}
	s.remember(w, l)
	f := s.passwordFlow(w, r, ask{}, l)
	f.next = "/account?done=password"
	return s.vouched(w, r, f)
}

// accountPassword changes the password on the account page.
func (s *Server) accountPassword(r *http.Request, ws *webSession) error {
	l, err := s.st.loginWhere(`account=?`, ws.acct.ID)
	if err != nil {
		return err
	}
	if l == nil || !s.cfg.Passwords {
		return errNotFound
	}
	if err := checkPassword(r.PostForm.Get("password")); err != nil {
		return err
	}
	now, err := s.checkLogin(r, l.Name, r.PostForm.Get("current"))
	if errors.Is(err, errWrongPassword) {
		return fail(400, "wrong_password", "The current password isn't right. Nothing was changed.")
	}
	if err != nil {
		return err
	}
	return s.setPassword(r, now, r.PostForm.Get("password"), sha(ws.id), nil)
}

// accountLogin adds a username and password to an account that came from Google or Apple.
func (s *Server) accountLogin(r *http.Request, ws *webSession) error {
	if !s.cfg.Passwords {
		return errNotFound
	}
	if !ws.recent(s.unix()) { // it is a new way in, so an open browser isn't enough
		return errAgain
	}
	if l, err := s.st.loginWhere(`account=?`, ws.acct.ID); err != nil {
		return err
	} else if l != nil {
		return fail(409, "has_login", "This account already has a username.")
	}
	_, err := s.addLogin(r, strings.TrimSpace(r.PostForm.Get("username")), r.PostForm.Get("password"), ws.acct.ID, nil)
	return err
}
