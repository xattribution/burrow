package main

// This Burrow as its own Connect server (BURROW_SERVE_CONNECT, docs/CONNECT.md). The
// server from internal/broker runs in this process and on the public port, under a name
// of its own. Burrow signs people in, so there are no other passwords; each of its users
// is one account, and this Burrow is the first device on all of them.
//
// Nothing here may keep Burrow from starting. When the Connect part can't run, Settings
// says why and everything else works as it always did.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"burrow/internal/account"
	"burrow/internal/broker"
	"burrow/internal/broker/site"
	"burrow/internal/edge"
	"burrow/internal/product"
)

// hosting is the Connect server of this Burrow. The accounts themselves are in App.hosted.
type hosting struct {
	a         *App
	url, host string   // https://netspline.example.com, and what a request for it has as its Host
	err       string   // why it didn't start; the rest is unset then
	former    []string // names it had before, where devices from then still come in

	srv       *broker.Server
	inside    *http.Server // srv for this process's own requests
	ln        *chanLn
	downloads []site.Download
	stopLoop  context.CancelFunc
	stun      *stunner
	looped    chan struct{}

	mu     sync.Mutex
	locks  map[int64]*sync.Mutex // by user: one change to an account at a time
	closed bool
}

var errSettingUp = errors.New("this NAS is still setting up your account; try again in a minute")

func (h *hosting) on() bool { return h != nil && h.srv != nil }

// serveOrJoin starts the Connect server if BURROW_SERVE_CONNECT asks for one. Otherwise
// this Burrow can be on someone else's.
func (a *App) serveOrJoin(ctx context.Context) error {
	address := env("BURROW_SERVE_CONNECT", "")
	if address == "" {
		return a.joinOnStart(ctx)
	}
	h, err := startHosting(ctx, a, address)
	if err == nil {
		log.Printf("connect: serving %s on the public port", h.url)
		return nil
	}
	log.Printf("connect: didn't start: %v", err)
	a.host = &hosting{a: a, url: strings.TrimRight(address, "/"), err: sentence(err) + "."}
	if u, perr := url.Parse(address); perr == nil {
		a.host.host = webHost(u.Host)
	}
	return a.joinOnStart(ctx)
}

func startHosting(ctx context.Context, a *App, address string) (_ *hosting, err error) {
	srvURL, ok := serverURL(address)
	if !ok || !strings.HasPrefix(srvURL, "https://") {
		return nil, fmt.Errorf("BURROW_SERVE_CONNECT must look like https://connect.example.com, not %q", address)
	}
	if a.cfg.PublicAddr == "" {
		return nil, errors.New("it needs the public port, which BURROW_PUBLIC_ADDR turns off")
	}
	was, err := newAcct(a, "nas")
	if err != nil {
		return nil, err
	}
	if env("BURROW_JOIN", "") != "" {
		return nil, errors.New("this Burrow is told to join another server's account. Remove BURROW_JOIN to use its own")
	}
	if was.on() {
		return nil, fmt.Errorf("this Burrow is on an account at %s already. Remove it there on another device first", was.server())
	}
	was.leftSoon() // an account it left may still have to hear of it
	if err := a.settingsFromEnv(); err != nil {
		return nil, err
	}

	h := &hosting{a: a, url: srvURL, host: strings.TrimPrefix(srvURL, "https://"), locks: map[int64]*sync.Mutex{}, looped: make(chan struct{})}
	h.former = h.formerNames()
	a.tail = newTailnet(a)
	conf := broker.Config{
		Hosts: h.former,
		URL:   srvURL, DBPath: filepath.Join(h.dir(), "connect.db"), Version: version,
		People: h, LoginPage: "/", ApproveAt: srvURL + "/?view=devices", Ways: func() []string { return a.with.on() }, Site: site.Default(),
		CarriesLinks: true, Limits: broker.Limits{APIStreams: 2 * visitDevice}, // half of them for its owner
	}
	for _, n := range a.proxyNets {
		ip, _ := netip.AddrFromSlice(n.IP)
		bits, _ := n.Mask.Size()
		conf.Proxies = append(conf.Proxies, netip.PrefixFrom(ip, bits))
	}
	conf.HostsNow = a.tail.hosts
	conf.STUNNow = func() []string { return h.stun.servers() }
	conf.Site.Downloads = readDownloads(conf.Site.Downloads)
	h.downloads = conf.Site.Downloads
	if h.srv, err = broker.New(conf); err != nil {
		return nil, err
	}
	h.ln = newChanLn()
	h.inside = &http.Server{Handler: h.srv.Handler(), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: time.Minute, WriteTimeout: time.Minute, IdleTimeout: 2 * time.Minute, ErrorLog: quietLog}
	go func() { _ = h.inside.Serve(h.ln) }()

	a.host, a.hosted = h, &hostedAccts{}
	a.idx.quietNew.Store(true)
	_, _ = a.st.exec(`CREATE INDEX IF NOT EXISTS files_size ON files(size)`) // see sameSize
	h.stun = newStunner(a)
	if err := a.startSigninWith(); err != nil {
		log.Printf("connect: sign-in with Google and Apple is off: %v", err)
	}
	lctx, cancel := context.WithCancel(ctx)
	h.stopLoop = cancel
	a.ai = startAI(lctx, a, srvURL)
	h.dropOrphans()
	h.ensureAll(ctx)
	go h.loop(lctx)
	h.stun.apply()
	a.tail.resume()
	return h, nil
}

// formerNames are the other names this server had. A device keeps the address it signed in
// at and names it in each signature. So when the line in the container's settings changes,
// devices go on at the old name for as long as that leads here, with nothing to do for anyone.
func (h *hosting) formerNames() []string {
	var names []string
	h.a.st.getJSON("connect_names", &names)
	if names == nil { // a version that didn't keep them; each account says where it began
		files, _ := filepath.Glob(filepath.Join(h.dir(), "users", "*", "account.json"))
		for _, f := range files {
			var s struct{ Server string }
			if b, err := os.ReadFile(f); err == nil && json.Unmarshal(b, &s) == nil && strings.HasPrefix(s.Server, "https://") {
				names = append(names, strings.TrimPrefix(s.Server, "https://"))
			}
		}
	}
	names = append(names, h.host)
	slices.Sort(names)
	names = slices.Compact(names)
	h.a.st.setJSON("connect_names", names)
	return slices.DeleteFunc(slices.Clone(names), func(n string) bool { return n == h.host })
}

// readDownloads takes the app's download links from BURROW_CONNECT_DOWNLOADS_FILE, as the
// separate Connect server does.
func readDownloads(def []site.Download) []site.Download {
	f := env("BURROW_CONNECT_DOWNLOADS_FILE", "")
	if f == "" {
		return def
	}
	var d []site.Download
	b, err := os.ReadFile(f)
	if err == nil {
		err = json.Unmarshal(b, &d)
	}
	if err != nil {
		log.Printf("connect: BURROW_CONNECT_DOWNLOADS_FILE: %v", err)
		return def
	}
	return d
}

// stop ends the accounts, then the server. It comes before the listeners' Shutdown, which
// would wait for open event streams.
func (h *hosting) stop() {
	if !h.on() {
		return
	}
	h.mu.Lock()
	h.closed = true
	h.mu.Unlock()
	h.stopLoop()
	h.a.tail.stop()
	h.stun.stop()
	<-h.looped
	h.a.ai.stop()
	for _, c := range h.a.hosted.all() {
		c.retire()
	}
	_ = h.srv.Close()
	_ = h.inside.Close()
	_ = h.ln.Close()
}

func (h *hosting) dir() string { return filepath.Join(h.a.cfg.StateDir, "connect") }

// ---- people: Burrow's users as the server sees them ----

// personID never comes back. A user's id alone could: after an older burrow.db was put
// back, the next new user gets a number that connect.db still knows, with someone else's
// account and computers behind it.
func personID(u *User) string { return fmt.Sprintf("%d.%d", u.ID, u.Created) }

func (h *hosting) userDir(person string) string { return filepath.Join(h.dir(), "users", person) }

// Browser is broker.People: who is signed in to Burrow in this browser.
func (h *hosting) Browser(r *http.Request) (*broker.Person, error) {
	if !h.a.adminAllowed(r) { // the broker's pages don't go through secure()
		return nil, nil
	}
	u := h.a.sessionUser(r)
	if u == nil {
		return nil, nil
	}
	// A device that signs in to an account without a list couldn't start one.
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if _, err := h.ensure(ctx, u.ID); err != nil {
		return nil, fmt.Errorf("the account of %s: %w", u.Name, err)
	}
	return &broker.Person{ID: personID(u), Name: u.Name, Fresh: h.a.signedInJustNow(r), Runs: u.Admin}, nil
}

// Admit is broker.People. The person signed in here and said that the device is theirs. This
// Burrow is on their list, so it adds the device.
func (h *hosting) Admit(ctx context.Context, id string, dev account.Public, kind string) error {
	if !h.Active(id) {
		return errors.New("this username is turned off")
	}
	uid, _ := strconv.ParseInt(strings.Split(id, ".")[0], 10, 64)
	c, err := h.ensure(ctx, uid)
	if err != nil {
		return err
	}
	err = c.change(ctx, func(r *account.Roster, me *account.Identity) (*account.Roster, account.Entry, error) {
		if r.Has(dev.ID()) && r.AddedBy(dev.ID(), me.ID()) {
			return nil, account.Entry{}, errApproved
		}
		return r.Add(me, dev, kind, kind != "nas")
	})
	if err != nil && !errors.Is(err, errApproved) {
		return err
	}
	c.refreshSoon()
	return nil
}

// Active is broker.People.
func (h *hosting) Active(id string) bool {
	uid, created, _ := strings.Cut(id, ".")
	var one int
	return h.a.st.db.QueryRow(`SELECT 1 FROM users WHERE id=? AND created=? AND disabled=0`, uid, created).Scan(&one) == nil
}

// ---- one account for each user ----

func (h *hosting) lock(uid int64) (unlock func()) {
	h.mu.Lock()
	l := h.locks[uid]
	if l == nil {
		l = &sync.Mutex{}
		h.locks[uid] = l
	}
	h.mu.Unlock()
	l.Lock()
	return l.Unlock
}

func (h *hosting) isClosed() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.closed
}

// ensure returns a user's account with this Burrow on it, and makes what is missing. A
// password reset that is still to be carried out there (expel) comes first.
func (h *hosting) ensure(ctx context.Context, uid int64) (*acct, error) {
	defer h.lock(uid)()
	if h.isClosed() {
		return nil, errSettingUp
	}
	u := h.a.activeUser(uid)
	if u == nil {
		return nil, errors.New("this username is turned off")
	}
	mark := h.a.st.get(expelKey(uid))
	if mark != "" {
		h.srv.Hold(personID(u), true)
	}
	c := h.a.hosted.of(uid)
	if !c.on() {
		var err error
		if c, err = h.open(ctx, u); mark != "" && errors.Is(err, errKeysLost) {
			c, err = h.beginAgain(ctx, u)
		}
		if err != nil {
			return nil, err
		}
	}
	if mark == "" {
		return c, nil
	}
	return h.expel(ctx, c, u, mark)
}

var errKeysLost = errors.New("the folder with this NAS's keys was lost")

func (h *hosting) load(u *User) (*acct, error) {
	c, err := newHostedAcct(h.a, u.ID, h.userDir(personID(u)), h.url, h.transport(u.ID))
	if err != nil {
		return nil, err
	}
	c.s.Name = h.name()
	c.held = h.a.st.get(expelKey(u.ID)) != ""
	if c.me == nil { // kept before anything else, so a crash on the way goes on with the same one
		err = c.newKey("")
	}
	return c, err
}

func (h *hosting) open(ctx context.Context, u *User) (_ *acct, err error) {
	if old := h.a.hosted.drop(u.ID); old != nil {
		old.retire()
	}
	c, err := h.load(u)
	if err != nil {
		return nil, err
	}
	p := broker.Person{ID: personID(u), Name: u.Name}
	id, err := h.srv.HostDevice(p, c.me.Public, "nas")
	if err != nil {
		return nil, err
	}
	again := c.s.Account != "" && c.s.Account != id
	if again {
		log.Printf("connect: the account of %s begins again. Its devices have to sign in again", u.Name)
		if err := os.RemoveAll(c.dir); err != nil {
			return nil, err
		}
		if c, err = h.load(u); err != nil {
			return nil, err
		}
		if id, err = h.srv.HostDevice(p, c.me.Public, "nas"); err != nil {
			return nil, err
		}
	}
	h.a.hosted.put(c) // before anyone can hear that it is on
	defer func() {
		if err != nil {
			h.a.hosted.drop(u.ID)
			c.retire()
		}
	}()
	if r, _, on := c.listed(); on {
		// An older connect.db was put back: this NAS's own copy has what it lacks.
		if err := h.srv.CatchUp(id, r.Entries); err != nil {
			log.Printf("connect: the two device lists of %s don't fit together: %v", u.Name, err)
			c.stuck = "The device list on this NAS is damaged, so devices can't be added or removed. To begin a new one, an admin resets your password. Then sign in again on each device."
		}
		c.start()
		c.goOnCopies()
		return c, nil
	}
	for try := 0; ; try++ {
		r, err := c.fetchList(ctx, h.url, c.me, wholeList, id)
		if err == nil && r == nil {
			if r, _, err = account.Start(id, c.me, c.kind); err == nil {
				err = c.callOn(ctx, h.url, c.me, "POST", "/v1/roster", map[string]any{"account": id, "entry": r.Entries[0]}, nil)
			}
		}
		if isCode(err, "behind") && try < 3 { // an earlier try did arrive
			continue
		}
		if err != nil {
			return nil, err
		}
		if !r.Has(c.me.ID()) {
			return nil, fmt.Errorf("%w: %s", errKeysLost, c.dir)
		}
		if err := c.enter(r, way{me: c.me, srv: h.url, email: u.Name, provider: "password"}); err != nil {
			return nil, err
		}
		c.dropAcctDevices(r, false) // those of an account before, also when it was stopped while beginning again
		return c, nil
	}
}

// off ends what a user has open, after they were turned off or deleted. The device list
// of one who was only turned off stays for when they are back. No files are touched.
func (h *hosting) off(u *User, deleted bool) {
	if !h.on() {
		return
	}
	defer h.lock(u.ID)()
	if c := h.a.hosted.drop(u.ID); c != nil {
		c.copies.endAll() // these don't go on when they are back
		c.retire()
	}
	h.a.dropDeviceSessions("", u.ID)
	h.a.ai.off(u.ID, deleted)
	h.srv.Suspend(personID(u))
	_, _ = h.a.st.exec(`DELETE FROM copies WHERE user_id=?`, u.ID)
	if deleted {
		h.forget(personID(u))
		_, _ = h.a.st.exec(`DELETE FROM settings WHERE k=?`, expelKey(u.ID))
	}
}

// forget deletes a person's account. What fails here is tried again at the next start,
// for as long as the folder is there.
func (h *hosting) forget(person string) {
	err := h.srv.DeletePerson(person)
	if err == nil {
		err = os.RemoveAll(h.userDir(person))
	}
	if err != nil {
		log.Printf("connect: couldn't delete the account of a deleted user: %v", err)
	}
}

// follow brings a user's account in line after an admin made or changed them.
func (h *hosting) follow(ctx context.Context, uid int64) {
	if !h.on() {
		return
	}
	u, err := h.a.loadUser(uid)
	if err != nil {
		return
	}
	if u.Disabled {
		h.off(u, false)
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	if _, err := h.ensure(ctx, uid); err != nil {
		log.Printf("connect: the account of %s isn't ready yet: %v", u.Name, err)
	}
}

// dropOrphans deletes the accounts of users who were deleted while nothing here was
// looking, as under an older version.
func (h *hosting) dropOrphans() {
	if h.a.userCount() == 0 { // more likely an empty database than a family that left
		return
	}
	des, _ := os.ReadDir(filepath.Join(h.dir(), "users"))
	for _, d := range des {
		var uid, created int64
		if n, _ := fmt.Sscanf(d.Name(), "%d.%d", &uid, &created); n != 2 || d.Name() != fmt.Sprintf("%d.%d", uid, created) {
			continue // not one of ours
		}
		var one int
		if errors.Is(h.a.st.db.QueryRow(`SELECT 1 FROM users WHERE id=? AND created=?`, uid, created).Scan(&one), sql.ErrNoRows) {
			h.forget(d.Name())
		}
	}
}

func (h *hosting) ensureAll(ctx context.Context) {
	for _, uid := range h.a.ids(`SELECT id FROM users WHERE disabled=0`) {
		if ctx.Err() == nil && !h.a.hosted.of(uid).on() {
			h.follow(ctx, uid)
		}
	}
}

func (a *App) ids(q string, args ...any) (out []int64) {
	rows, err := a.st.db.Query(q, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			out = append(out, id)
		}
	}
	return out
}

// loop does what happens without anyone asking this process for it: a password reset by
// the command line, and accounts that couldn't be opened earlier.
func (h *hosting) loop(ctx context.Context) {
	defer close(h.looped)
	for n := 1; sleep(ctx, 3*time.Second); n++ {
		for _, uid := range h.a.ids(`SELECT id FROM users WHERE disabled=0 AND EXISTS (SELECT 1 FROM settings WHERE k='expel ' || users.id)`) {
			h.follow(ctx, uid)
		}
		if n%100 == 0 { // five minutes
			h.ensureAll(ctx)
		}
	}
}

// ---- after a password reset ----

func expelKey(uid int64) string { return "expel " + strconv.FormatInt(uid, 10) }

// markExpel asks for a user's other devices to be taken off their account. A reset is how
// one gets rid of a thief, and dropping the devices' keys isn't enough for that: a device
// that is still on the list sets itself up again. The mark is kept until it is done, also
// when the reset came from the command line, or while the Connect server was off.
func (a *App) markExpel(uid int64) (marked bool) {
	if _, err := os.Stat(filepath.Join(a.cfg.StateDir, "connect", "connect.db")); err != nil {
		return false
	}
	a.st.set(expelKey(uid), randToken(8))
	return true
}

// expel carries out a reset. Until it has, the other devices are cut off (Hold, acct.held),
// so it doesn't matter to them how long it takes.
func (h *hosting) expel(ctx context.Context, c *acct, u *User, mark string) (*acct, error) {
	c.hold(true)
	errNone := errors.New("nothing to do")
	var err error
	_ = c.refresh(ctx) // what was added a moment ago counts; without it the change below says why
	if r, _, _ := c.listed(); crowded(r) {
		c, err = h.beginAgain(ctx, u)
	}
	for err == nil {
		err = c.change(ctx, func(r *account.Roster, me *account.Identity) (*account.Roster, account.Entry, error) {
			others := slices.DeleteFunc(r.IDs(), func(id string) bool { return id == me.ID() })
			if len(others) > 0 { // which cancels the join codes too
				return r.Remove(me, others...)
			}
			codes := slices.Collect(maps.Keys(r.Invites))
			if len(codes) == 0 {
				return nil, account.Entry{}, errNone
			}
			return r.Void(me, codes[:min(len(codes), 1000)]...) // more don't fit in one entry
		})
	}
	if err != errNone && !passing(err) && ctx.Err() == nil && !isCode(err, "turned_off") {
		log.Printf("connect: the device list of %s can't be changed: %v", u.Name, err)
		c, err = h.beginAgain(ctx, u)
	}
	if err == nil || err == errNone {
		err = h.srv.ForgetSignins(personID(u))
	}
	if err != nil {
		return c, fmt.Errorf("couldn't sign out the devices of %s yet: %w", u.Name, err)
	}
	log.Printf("connect: the other devices of %s were signed out, because the password was reset", u.Name)
	_, _ = h.a.st.exec(`DELETE FROM settings WHERE k=? AND v=?`, expelKey(u.ID), mark)
	h.srv.Hold(personID(u), false)
	c.hold(false)
	return c, nil
}

// crowded: what a person does never makes a list this long. Someone was filling it, and
// it would soon take no more devices.
var crowdedBytes = 8 << 20

func crowded(r *account.Roster) bool {
	n := 0
	for _, e := range r.Entries {
		n += len(e.Body) + len(e.Sig)
	}
	return len(r.Entries) > account.MaxEntries/2 || n > crowdedBytes
}

// beginAgain gives a person a new account with only this NAS on it. The devices that were
// on the old one have to sign in again.
func (h *hosting) beginAgain(ctx context.Context, u *User) (*acct, error) {
	if old := h.a.hosted.drop(u.ID); old != nil {
		old.retire()
	}
	if err := h.srv.DeletePerson(personID(u)); err != nil {
		return nil, err
	}
	return h.open(ctx, u) // sees that the account is another one
}

// ---- this Burrow's name on the accounts ----

// name is what other devices call this one. A container's host name is a random number.
func (h *hosting) name() string {
	if n := env("BURROW_NAME", ""); n != "" {
		return trunc(n, 60)
	}
	if n := h.a.st.get("nas_name"); n != "" {
		return n
	}
	return "NAS"
}

func (h *hosting) rename(name string) error {
	name, err := deviceName(name)
	if err != nil {
		return err
	}
	if env("BURROW_NAME", "") != "" {
		return errors.New("the name comes from BURROW_NAME in the container's settings; change it there")
	}
	h.a.st.set("nas_name", name)
	for _, c := range h.a.hosted.all() {
		c.mu.Lock()
		c.s.Name = name
		_ = c.save()
		c.mu.Unlock()
		c.publishSoon()
		c.changed()
	}
	return nil
}

// ---- reaching the server without the network ----

// insideWay takes this process's own requests to the server through a pipe, so they don't
// depend on the proxy, on DNS or on a certificate. The Host stays: signatures cover it.
type insideWay struct {
	host string
	*http.Transport
}

func (i insideWay) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host != i.host {
		return nil, fmt.Errorf("%s isn't the server in this process", r.URL.Host)
	}
	r = r.Clone(r.Context())
	r.URL.Scheme = "http"
	return i.Transport.RoundTrip(r)
}

type pipeFrom struct {
	net.Conn
	from addrString
}

func (p pipeFrom) RemoteAddr() net.Addr { return p.from }

// transport is one user's way there. The server counts requests by address, and each user
// is one, so many accounts starting at once don't use up each other's.
func (h *hosting) transport(uid int64) http.RoundTripper {
	from := addrString("user-" + strconv.FormatInt(uid, 10) + ":0")
	return insideWay{h.host, &http.Transport{
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			ours, theirs := net.Pipe()
			go h.ln.put(pipeFrom{theirs, from})
			return ours, nil
		},
		MaxIdleConnsPerHost: 8, IdleConnTimeout: 90 * time.Second, WriteBufferSize: 64 << 10, ReadBufferSize: 64 << 10,
	}}
}

// ---- the public port ----

type connectNameKey struct{}

// onConnectName: the request came to the public port under the Connect server's name.
func onConnectName(r *http.Request) bool {
	v, _ := r.Context().Value(connectNameKey{}).(bool)
	return v
}

// webHost is a Host as it is compared: 443 may be left out.
func webHost(s string) string { return strings.TrimSuffix(strings.ToLower(s), ":443") }

// linksHere: share links are made with the Connect server's own name, because there is no
// other public address.
func (h *hosting) linksHere() bool {
	pub := h.a.st.get("public_url")
	if pub == "" {
		return true
	}
	u, err := url.Parse(pub)
	return err == nil && webHost(u.Host) == h.host
}

// brokerPath: the paths of the Connect server's own API and pages.
func brokerPath(p string) bool {
	switch p {
	case "/signin", "/signin/password", "/signin/google", "/signin/apple", "/consent", "/consent/cancel", "/device":
		return true
	}
	return strings.HasPrefix(p, "/v1/") || strings.HasPrefix(p, "/r/") || strings.HasPrefix(p, "/site/")
}

// front is the public port when a Connect server was asked for. Its name gets that server
// and the whole web UI. Every other name gets public, as if there were none.
func (h *hosting) front(public http.Handler) http.Handler { return edge.Handler(h.byName(public)) }

func (h *hosting) byName(public http.Handler) http.Handler {
	if h == nil || h.host == "" {
		return public
	}
	if h.srv == nil {
		return h.down(public)
	}
	ours := h.ours()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name, p := webHost(r.Host), r.URL.Path
		switch {
		case name == h.host:
			ours.ServeHTTP(w, r)
			return
		case !slices.Contains(h.former, name):
		case strings.HasPrefix(p, "/v1/") || strings.HasPrefix(p, "/r/"): // devices, never the web UI
			ours.ServeHTTP(w, r)
			return
		case r.Method == "GET" && (p == "/signin" || p == "/device" || strings.HasPrefix(p, "/signin/") && brokerPath(p)): // what an app opens in the browser
			w.Header().Set("Cache-Control", "no-store, no-transform")
			http.Redirect(w, r, h.url+r.URL.RequestURI(), http.StatusTemporaryRedirect)
			return
		}
		public.ServeHTTP(w, r)
	})
}

// ours is what the Connect server's name gets: that server and the whole web UI.
func (h *hosting) ours() http.Handler {
	web, srv := h.a.routes(), h.srv.Handler()
	return markPublic(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r = r.WithContext(context.WithValue(r.Context(), connectNameKey{}, true))
		p := r.URL.Path
		switch {
		case h.a.opensProvider(r):
		case brokerPath(p):
			h.a.clientIP(r) // notes a proxy that isn't named; the server here can't tell anyone
			rc := http.NewResponseController(w)
			if !strings.HasPrefix(p, "/r/") { // relayed requests take as long as they take
				_ = rc.SetReadDeadline(time.Now().Add(time.Minute))
			}
			// The broker's streams set deadlines of their own. It was made for a server that
			// starts each request with new ones; this one doesn't.
			defer func() { _, _ = rc.SetReadDeadline(time.Time{}), rc.SetWriteDeadline(time.Time{}) }()
			srv.ServeHTTP(w, r)
			return
		case p == "/account":
			http.Redirect(w, r, "/?view=settings", http.StatusSeeOther)
			return
		case h.a.ai.serves(r):
			h.a.ai.ServeHTTP(w, r)
			return
		case p == "/mcp":
			if !h.a.publicMCP.Load() && !h.a.publicUI.Load() {
				http.NotFound(w, r)
				return
			}
		case strings.HasPrefix(p, "/s/"):
			if !h.linksHere() && !linkFlow(r) && !(viaTailnet(r) && h.a.tail.only(h.a.st.get("public_url"))) {
				// pages for strangers stay off the name with the signed-in file manager
				w.Header().Set("Referrer-Policy", "no-referrer")
				http.Redirect(w, r, strings.TrimRight(h.a.st.get("public_url"), "/")+r.URL.RequestURI(), http.StatusTemporaryRedirect)
				return
			}
		case !h.a.publicUI.Load():
			r.Header.Del("Authorization") // tokens made for the network at home don't work from the internet unasked
		}
		if p == "/api/login" {
			rc := http.NewResponseController(w)
			_ = rc.SetReadDeadline(time.Now().Add(time.Minute))
			defer func() { _ = rc.SetReadDeadline(time.Time{}) }()
		}
		web.ServeHTTP(w, r)
	}))
}

// down answers for a Connect server that didn't start. Where its name is also the public
// address, share links and paired phones go on as before.
func (h *hosting) down(public http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if webHost(r.Host) != h.host || !brokerPath(r.URL.Path) && h.a.st.get("public_url") != "" && h.linksHere() && (r.URL.Path != "/" || h.a.publicUI.Load()) {
			public.ServeHTTP(w, r)
			return
		}
		baseHeaders(w, r)
		http.Error(w, "Connect didn't start. Look under Settings on the home address.", http.StatusServiceUnavailable)
	})
}

// ---- what the web UI gets ----

// connectState is the "connect" part of /api/state, nil when nothing was asked for.
func (a *App) connectState(u *User) map[string]any {
	h, admin := a.host, u != nil && u.Admin
	switch {
	case h == nil || h.srv == nil && !admin:
		return nil
	case h.srv == nil:
		return map[string]any{"url": h.url, "error": h.err}
	}
	out := map[string]any{"name": product.Name, "url": h.url} // the name is what turns everything on over there
	if u != nil {
		ds := []map[string]string{}
		for _, d := range h.downloads {
			ds = append(ds, map[string]string{"platform": d.Platform, "version": d.Version, "url": d.URL, "size": d.Size, "sha256": d.SHA256})
		}
		out["downloads"] = ds
		if u.pwHash == "" {
			out["no_password"] = true // the page leaves out the fields for it
		}
		if a.ai != nil {
			out["ai"] = a.ai.state(u)
		}
	}
	if admin {
		if out["home"] = a.st.get("lan_url"); out["home"] == "" {
			out["home"] = a.st.get("lan_seen")
		}
	}
	return out
}

// connectRoutes are the calls about a person's other devices and the files on them, for a
// browser that is signed in. The account is always the session's user's own.
func (a *App) connectRoutes(m *http.ServeMux) {
	if a.hosted == nil {
		return
	}
	a.signinRoutes(m)
	m.HandleFunc("POST /api/app/confirm", a.requireSession(a.apiConfirm))
	a.aiRoutes(m)
	a.tailRoutes(m)
	on := func(pattern string, f func(*appServer, http.ResponseWriter, *http.Request)) {
		m.HandleFunc(pattern, a.requireSession(func(w http.ResponseWriter, r *http.Request) {
			c := a.acctOf(userOf(r).ID)
			if !c.on() && a.host.on() { // it failed earlier; the loop tries only now and then
				ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
				c, _ = a.host.ensure(ctx, userOf(r).ID)
				cancel()
			}
			if !c.on() {
				httpErr(w, 404, sentence(errSettingUp)+".")
				return
			}
			ctx, cancel := context.WithCancel(r.Context()) // ends with the account: streams don't outlast someone who was turned off
			defer cancel()
			defer context.AfterFunc(c.life, cancel)()
			f(&appServer{a: a, c: c}, w, r.WithContext(ctx))
		}))
	}
	on("GET /api/app/state", (*appServer).state)
	on("GET /api/app/events", func(s *appServer, w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Accel-Buffering", "no") // nginx would hold them back
		s.events(w, r)
	})
	on("POST /api/app/joins/{id}/open", func(s *appServer, w http.ResponseWriter, r *http.Request) {
		s.reply(w, s.c.openJoin(r.Context(), r.PathValue("id")))
	})
	on("DELETE /api/app/joins/{id}", func(s *appServer, w http.ResponseWriter, r *http.Request) {
		s.reply(w, s.c.deny(r.Context(), r.PathValue("id")))
	})
	on("POST /api/app/joins/{id}/approve", func(s *appServer, w http.ResponseWriter, r *http.Request) {
		var in struct{ Code string }
		if readJSON(r, &in) != nil {
			httpErr(w, 400, "bad request")
		} else if a.okay(w, r, "Let this device in?", "It can open the files of your devices until you remove it.") {
			s.reply(w, s.c.approve(r.Context(), r.PathValue("id"), in.Code))
		}
	})
	on("POST /api/app/invites", func(s *appServer, w http.ResponseWriter, r *http.Request) {
		var in struct{ Hours int }
		if readJSON(r, &in) != nil {
			httpErr(w, 400, "bad request")
		} else if a.okay(w, r, "Make a code for a new device?", "The device that uses it joins your account and can open the files of your devices.") {
			s.newInvite(w, r, in.Hours)
		}
	})
	on("DELETE /api/app/devices/{id}", func(s *appServer, w http.ResponseWriter, r *http.Request) {
		s.reply(w, s.c.removeDevice(r.Context(), r.PathValue("id")))
	})
	on("PATCH /api/app/device", func(s *appServer, w http.ResponseWriter, r *http.Request) {
		if !userOf(r).Admin { // one name, on everyone's account
			httpErr(w, 403, "Only an admin can rename this NAS.")
			return
		}
		var in struct{ Name string }
		_ = readJSON(r, &in)
		s.reply(w, a.host.rename(in.Name))
	})
	m.HandleFunc("GET /app/{file...}", (&appServer{a: a}).asset)
	m.HandleFunc("GET /api/app/ai-change", a.requireSession(a.apiAIChanges))
	m.HandleFunc("PUT /api/app/ai-change", a.requireSession(a.apiAIChanges))
	on("GET /api/app/search", (*appServer).search)
	on("GET /api/app/receives", (*appServer).hostReceives)
	m.HandleFunc("POST /api/app/stun", a.requireAdminSession(a.apiStunCheck))
	on("POST /api/app/copy", (*appServer).copy)
	on("POST /api/app/copy/{id}", (*appServer).holdCopy)
	on("GET /api/app/copy", (*appServer).copies)
	on("DELETE /api/app/copy/{id}", (*appServer).endCopy)
	on("/api/peer/{device}/api/{rest...}", func(s *appServer, w http.ResponseWriter, r *http.Request) {
		// also whether that device lets AIs change files; to change them this way is for AIs alone
		if rest := r.PathValue("rest"); !peerFileCall(rest) && !(r.Method == http.MethodGet && "/api/"+rest == aiChangePath) {
			httpErr(w, 404, "There is nothing here.")
			return
		}
		s.peerProxy(w, r)
	})
}

// peerFileCall: what a browser may ask another device for through this one is its files and
// the links to them, not its connected NAS, its keys or its other settings.
func peerFileCall(p string) bool {
	if path.Clean("/"+p) != "/"+p { // never something else over there than it looks like here
		return false
	}
	first, more, deeper := strings.Cut(p, "/")
	switch first {
	case "ls", "search", "info", "raw", "thumb", "zip":
		return !deeper
	case "uploads", "send", "trash", "jobs", "shares", "receives":
		return true
	case "fs":
		return more == "mkdir" || more == "move" || more == "delete"
	}
	return false
}

// backupConnect copies the Connect server's database next to a backup of Burrow's own:
// x.db gets x.connect.db. It returns "" when there is none.
func backupConnect(state, to string) (string, error) {
	from := filepath.Join(state, "connect", "connect.db")
	if _, err := os.Stat(from); err != nil {
		return "", nil
	}
	db, err := sql.Open("sqlite", "file:"+from+"?_pragma=busy_timeout(10000)")
	if err != nil {
		return "", err
	}
	defer db.Close()
	to = strings.TrimSuffix(to, ".db") + ".connect.db"
	_ = os.Remove(to)
	if _, err := db.Exec(`VACUUM INTO ?`, to); err != nil {
		return "", err
	}
	return to, os.Chmod(to, 0o600)
}
