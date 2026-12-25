package main

// One Burrow on an account for each of its users, as when it runs the Connect server
// itself. The server here is the usual one for tests, reached the way hosting will reach
// it: without the network, under a name nothing else can find.

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"burrow/internal/account"
	"burrow/internal/broker"
	"burrow/internal/broker/brokertest"
)

const insideURL = "https://nas.test"

// inside reaches srv through a pipe and keeps the Host a request was signed for.
type inside struct{ http.RoundTripper }

func (in inside) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host != "nas.test" {
		return nil, errors.New("not the server in this process: " + r.URL.Host)
	}
	r = r.Clone(r.Context())
	r.URL.Scheme = "http"
	return in.RoundTripper.RoundTrip(r)
}

func newInside(t *testing.T, srv *brokertest.Server) http.RoundTripper {
	ln := newChanLn()
	hs := &http.Server{Handler: srv.Handler(), ErrorLog: quietLog}
	go func() { _ = hs.Serve(ln) }()
	t.Cleanup(func() { hs.Close(); ln.Close() })
	return inside{&http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
		ours, theirs := net.Pipe()
		go ln.put(theirs)
		return ours, nil
	}}}
}

type hostNAS struct {
	t   *testing.T
	a   *App
	srv *brokertest.Server
	tr  http.RoundTripper
}

func newHostNAS(t *testing.T, folders ...string) *hostNAS {
	t.Helper()
	srv := brokertest.NewTest(t, func(c *broker.Config) { c.Hosts = append(c.Hosts, "nas.test") })
	dir := t.TempDir()
	cfg := Config{Addr: "127.0.0.1:0", StateDir: filepath.Join(dir, "state"), DataDir: filepath.Join(dir, "data"), DropDir: filepath.Join(dir, "drop"), ScanInterval: time.Hour}
	for _, f := range folders {
		p := filepath.Join(cfg.DataDir, f)
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(p, "in "+f+".txt"), []byte("from "+f), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, d := range []string{cfg.StateDir, cfg.DropDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	st, err := openStore(filepath.Join(cfg.StateDir, "burrow.db"))
	if err != nil {
		t.Fatal(err)
	}
	a, err := newApp(cfg, st)
	if err != nil {
		t.Fatal(err)
	}
	if a.certs, err = newCertSource(cfg); err != nil {
		t.Fatal(err)
	}
	a.tlsCfg = tlsConfig(a.certs, false)
	hosted := &hostedAccts{}
	a.hosted = hosted
	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		t.Fatal(err)
	}
	a.cfg.Addr = ln.Addr().String()
	hs := &http.Server{Handler: a.publicRoutes(), ErrorLog: quietLog}
	go func() { _ = serveTLSOnly(hs, ln, a.tlsCfg) }()
	ctx, cancel := context.WithCancel(context.Background())
	idx := make(chan struct{})
	go func() { defer close(idx); a.idx.run(ctx) }()
	a.saveRoots(folders)
	a.idx.Rescan()
	h := &hostNAS{t, a, srv, newInside(t, srv)}
	t.Cleanup(func() {
		for _, c := range hosted.all() {
			c.stop()
		}
		hs.Close()
		cancel()
		<-idx
		st.db.Close()
	})
	return h
}

func (h *hostNAS) user(name string, admin bool, folders ...string) *User {
	h.t.Helper()
	res, err := h.a.st.exec(`INSERT INTO users(username,pw_hash,admin,created) VALUES(?,'',?,1)`, name, admin) // nobody signs in, and hashing is slow under the race detector
	if err != nil {
		h.t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	var gs []Grant
	for _, f := range folders {
		gs = append(gs, Grant{Path: f, Read: true})
	}
	if err := h.a.saveGrants(id, gs); err != nil {
		h.t.Fatal(err)
	}
	return h.a.activeUser(id)
}

func (h *hostNAS) load(u *User) *acct {
	h.t.Helper()
	c, err := newHostedAcct(h.a, u.ID, filepath.Join(h.a.cfg.StateDir, "connect", "users", u.Name), insideURL, h.tr)
	if err != nil {
		h.t.Fatal(err)
	}
	h.a.hosted.put(c)
	return c
}

// open begins u's account with the NAS as its first device.
func (h *hostNAS) open(u *User) *acct {
	h.t.Helper()
	c := h.load(u)
	to, err := c.startSignin("dev")
	if err != nil {
		h.t.Fatal(err)
	}
	r, err := http.Get(h.srv.SignIn(to, u.Name+"@example.test"))
	if err != nil {
		h.t.Fatal(err)
	}
	r.Body.Close()
	if err := soon(func() error { return online(c) }); err != nil {
		h.t.Fatal(u.Name, err)
	}
	return c
}

func online(c *acct) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.phase != phaseReady || !c.online {
		return fmt.Errorf("%s, online %v", c.phase, c.online)
	}
	return nil
}

// soon tries until it works, and returns the last error when it never does.
func soon(try func() error) error {
	end := time.Now().Add(40 * time.Second)
	for {
		err := try()
		if err == nil || time.Now().After(end) {
			return err
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// joinTo adds pc to the account the NAS is on as c.
func joinTo(c, pc *acct) error {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	code, _, err := c.invite(ctx, time.Hour)
	if err != nil {
		return fmt.Errorf("invite: %w", err)
	}
	code, _, _ = strings.Cut(code, "#") // the PC goes over the network
	if err := pc.join(ctx, code); err != nil {
		return fmt.Errorf("join: %w", err)
	}
	return soon(func() error { return online(pc) })
}

func myID(c *acct) string {
	if _, me, ok := c.ready(); ok {
		return me.ID()
	}
	return ""
}

// lists asks the device id for its top folders, as from's other device.
func lists(from *acct, id string) (string, error) {
	p, err := from.peer(id)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var out struct{ Entries []Entry }
	if err := p.json(ctx, "GET", "/api/ls?path=", nil, &out); err != nil {
		return "", err
	}
	var names []string
	for _, e := range out.Entries {
		names = append(names, e.Name)
	}
	slices.Sort(names)
	return strings.Join(names, ","), nil
}

func wantLists(t *testing.T, from *acct, id, want string) {
	t.Helper()
	if err := soon(func() error {
		got, err := lists(from, id)
		if err == nil && got != want {
			err = fmt.Errorf("sees %q, want %q", got, want)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func (h *hostNAS) rows(u *User) (n int) {
	_ = h.a.st.db.QueryRow(`SELECT count(*) FROM devices WHERE acct<>'' AND user_id=?`, u.ID).Scan(&n)
	return n
}

func TestAccountsPerUser(t *testing.T) {
	h := newHostNAS(t, "Music", "Private")
	ben, anna := h.user("ben", true), h.user("anna", false, "Music")
	bensNAS, annasNAS := h.open(ben), h.open(anna)
	if bensNAS.s.Owner != ben.ID || annasNAS.s.Owner != anna.ID || myID(bensNAS) == myID(annasNAS) {
		t.Fatal("the two accounts aren't apart")
	}
	bensPC := newDevice(t, h.srv, "Ben's PC", "windows", true)
	annasPC := newDevice(t, h.srv, "Anna's PC", "linux", false) // only through the relay
	for _, d := range []*device{bensPC, annasPC} {
		d.write("Docs/a.txt", "a")
		c := bensNAS
		if d == annasPC {
			c = annasNAS
		}
		if err := joinTo(c, d.n.a.acct); err != nil {
			t.Fatal(err)
		}
		d.do("POST", "/api/app/folders", map[string]string{"path": filepath.Join(d.dir, "Docs")}, 200, nil)
	}
	bens, annas := bensPC.n.a.acct, annasPC.n.a.acct

	// each device sees what its owner may see, and the NAS reaches each as its owner
	wantLists(t, bens, myID(bensNAS), "Music,Private")
	wantLists(t, annas, myID(annasNAS), "Music")
	wantLists(t, bensNAS, myID(bens), "Docs")
	wantLists(t, annasNAS, myID(annas), "Docs")
	if p, _ := annasNAS.peer(myID(annas)); p.link() != linkRelay {
		t.Fatal("not through the relay:", p.link())
	}
	if _, err := annasNAS.peer(myID(bens)); !errors.Is(err, errPeerGone) {
		t.Fatal("Anna's account reaches Ben's PC:", err)
	}
	if h.rows(ben) != 1 || h.rows(anna) != 1 {
		t.Fatal("devices:", h.rows(ben), h.rows(anna))
	}

	// what the note to her other devices says about the NAS
	if err := soon(func() error {
		if files := bensNAS.myPresence().Files; files != 2 {
			return fmt.Errorf("%d files", files)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if b, a := bensNAS.myPresence(), annasNAS.myPresence(); b.Folders != 2 || a.Folders != 1 || a.Files != 0 {
		t.Fatalf("notes: %+v %+v", b, a)
	}

	// the server id in a request chooses the account: Ben's PC isn't on Anna's
	post := func(path string, body []byte) (int, []byte, error) {
		return postBin(directClient(h.a.certPins()), "https://"+h.a.cfg.Addr+path, body)
	}
	_, pcKey, _ := bens.ready()
	_, nasKey, _ := annasNAS.ready()
	if _, _, _, code, _ := enrollWith(pcKey, nasKey.ID(), nasKey.Public, post); code != 401 {
		t.Fatal("Ben's PC on Anna's account:", code)
	}
	stranger := account.NewIdentity()
	if _, _, _, code, _ := enrollWith(pcKey, stranger.ID(), stranger.Public, post); code != 404 {
		t.Fatal("a request for another server:", code)
	}
	// a row counts only on the account of the user it names
	var row string
	_ = h.a.st.db.QueryRow(`SELECT id FROM devices WHERE user_id=?`, ben.ID).Scan(&row)
	if !h.a.stillListed(row) {
		t.Fatal("Ben's PC isn't listed")
	}
	_, _ = h.a.st.exec(`UPDATE devices SET user_id=? WHERE id=?`, anna.ID, row)
	if h.a.stillListed(row) {
		t.Fatal("Ben's PC counts as Anna's")
	}
	_, _ = h.a.st.exec(`UPDATE devices SET user_id=? WHERE id=?`, ben.ID, row)

	// a key for an AI reaches the user's own devices only
	scope := func(id string) map[string][]string { return map[string][]string{id: {"Docs"}} }
	if _, err := h.a.cleanDevices(anna, scope(myID(bens))); err == nil {
		t.Fatal("Anna made a key for Ben's PC")
	}
	devs, err := h.a.cleanDevices(ben, scope(myID(bens)))
	if err != nil {
		t.Fatal(err)
	}
	if n := len(h.a.devicesOf(ben, &TokenScope{Devices: devs})); n != 1 {
		t.Fatal("Ben's key reaches", n)
	}
	if n := len(h.a.devicesOf(anna, &TokenScope{Devices: devs})); n != 0 {
		t.Fatal("Anna's key reaches", n)
	}

	// a phone paired with a QR code is told what it always was, and is all the paired devices list shows
	r := httptest.NewRequest("GET", "/", nil)
	if h.a.serverInfo(ben, row, "", r)["roster"] == nil || h.a.serverInfo(ben, "phone", "", r)["roster"] != nil {
		t.Fatal("the wrong devices are told about the list")
	}
	_, _ = h.a.st.exec(`INSERT INTO devices(id,user_id,name,key,created) VALUES('phone',?,'Phone',x'00',1)`, ben.ID)
	if ds, err := h.a.listDevices(ben, true); err != nil || len(ds) != 1 || ds[0].ID != "phone" {
		t.Fatal(ds, err)
	}
	if !h.a.stillListed("phone") {
		t.Fatal("the phone was cut off")
	}

	// removing hers leaves his connected
	if err := annasNAS.removeDevice(context.Background(), myID(annas)); err != nil {
		t.Fatal(err)
	}
	if h.rows(anna) != 0 || h.rows(ben) != 1 || !h.a.stillListed("phone") {
		t.Fatal("after the removal:", h.rows(anna), h.rows(ben))
	}
	wantLists(t, bens, myID(bensNAS), "Music,Private")

	// a restart, and an account that ends
	was := myID(annasNAS)
	h.a.hosted.drop(anna.ID).stop()
	if h.a.acctWith(was) != nil {
		t.Fatal("still answers for an account that is off")
	}
	if _, _, _, code, _ := enrollWith(pcKey, was, nasKey.Public, post); code != 404 { // what "isn't on this account" is told by
		t.Fatal("an account that is off, while Ben's is on:", code)
	}
	annasNAS = h.load(anna)
	annasNAS.start()
	if myID(annasNAS) != was || h.a.acctWith(was) != annasNAS || h.rows(ben) != 1 {
		t.Fatal("the account didn't come back as it was")
	}
	if err := annasNAS.leave(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if h.rows(ben) != 1 || !h.a.stillListed(row) {
		t.Fatal("the end of Anna's account cut off Ben's PC")
	}
	wantLists(t, bens, myID(bensNAS), "Music,Private")
}

// Three users whose accounts and devices come and go at the same time, for the race detector.
func TestAccountsComeAndGo(t *testing.T) {
	h := newHostNAS(t, "Music")
	type home struct {
		u  *User
		pc *acct
	}
	var homes []home
	for _, name := range []string{"ben", "anna", "cy"} {
		u := h.user(name, name == "ben", "Music")
		h.open(u)
		homes = append(homes, home{u, newDevice(t, h.srv, name+"'s PC", "linux", name != "cy").n.a.acct})
	}
	round := func(x home) error {
		c := h.a.acctOf(x.u.ID)
		if err := joinTo(c, x.pc); err != nil {
			return err
		}
		see := func(c *acct) error {
			return soon(func() error {
				got, err := lists(x.pc, myID(c))
				if err == nil && got != "Music" {
					err = fmt.Errorf("sees %q", got)
				}
				return err
			})
		}
		if err := see(c); err != nil {
			return fmt.Errorf("the NAS: %w", err)
		}
		h.a.hosted.drop(x.u.ID).stop() // turned off and on
		c, err := newHostedAcct(h.a, x.u.ID, c.dir, insideURL, h.tr)
		if err != nil {
			return err
		}
		h.a.hosted.put(c)
		c.start()
		if err := soon(func() error { return online(c) }); err != nil {
			return fmt.Errorf("back on: %w", err)
		}
		if err := see(c); err != nil {
			return fmt.Errorf("the NAS, back on: %w", err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := c.removeDevice(ctx, myID(x.pc)); err != nil {
			return fmt.Errorf("remove: %w", err)
		}
		if n := h.rows(x.u); n != 0 {
			return fmt.Errorf("%d devices left after the removal", n)
		}
		if err := soon(func() error {
			if x.pc.on() {
				return errors.New("the PC hasn't heard that it was removed")
			}
			return nil
		}); err != nil {
			return err
		}
		return x.pc.leave(ctx, true)
	}
	var work sync.WaitGroup
	for _, x := range homes {
		work.Go(func() {
			for i := range 3 {
				if err := round(x); err != nil {
					t.Errorf("%s, round %d: %v", x.u.Name, i, err)
					return
				}
			}
		})
	}
	stop, looked := make(chan struct{}), make(chan struct{})
	go func() { // everyone else who asks which account something is about
		defer close(looked)
		for {
			select {
			case <-stop:
				return
			case <-time.After(5 * time.Millisecond):
			}
			for _, x := range homes {
				c := h.a.acctOf(x.u.ID)
				h.a.acctWith(myID(c))
				h.a.devicesOf(x.u, &TokenScope{Devices: map[string][]string{"x": {"y"}}})
				_, _ = h.a.listDevices(x.u, true)
				if c != nil {
					c.myPresence()
				}
			}
		}
	}()
	work.Wait()
	close(stop)
	<-looked
}

// Relayed requests all have the same address: one user's failing device must not use up
// the attempts of another's.
func TestAccountLimitsApart(t *testing.T) {
	h := newHostNAS(t, "Music")
	bensNAS, annasNAS := h.open(h.user("ben", true)), h.open(h.user("anna", false, "Music"))
	bensPC := newDevice(t, h.srv, "Ben's PC", "linux", false).n.a.acct // only through the relay
	annasPC := newDevice(t, h.srv, "Anna's PC", "linux", false).n.a.acct
	if err := errors.Join(joinTo(bensNAS, bensPC), joinTo(annasNAS, annasPC)); err != nil {
		t.Fatal(err)
	}
	p, err := annasPC.peer(myID(annasNAS))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	var rt *peerRoute
	if err := soon(func() (err error) { rt, err = p.find(ctx); return }); err != nil || rt.kind != linkRelay {
		t.Fatal(rt, err)
	}
	for _, path := range []string{"/api/d/enroll", "/api/d/hello"} {
		code := 0
		for i := 0; i <= max(enrollLimit, helloLimit) && code != 429; i++ {
			if code, _, err = p.postBytes(ctx, rt)(path, []byte{chVersion}); err != nil {
				t.Fatal(err)
			}
		}
		if code != 429 {
			t.Fatal(path, "never ran out:", code)
		}
	}
	wantLists(t, bensPC, myID(bensNAS), "Music")
}

func TestAccountHomeAddress(t *testing.T) {
	h := newHostNAS(t, "Music")
	ben, anna := h.user("ben", true), h.user("anna", false)
	c := h.load(ben)
	c.port = "" // only what is learned; the machine this runs on has addresses of its own
	visit := func(u *User, host string, wrap func(http.Handler) http.Handler) string {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "https://"+host+"/", nil)
		h.a.newSession(w, r, u.ID)
		r.AddCookie(w.Result().Cookies()[0])
		wrap(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			if h.a.sessionUser(r) == nil {
				t.Fatal("not signed in")
			}
		})).ServeHTTP(w, r)
		return h.a.st.get("lan_seen")
	}
	lan := func(h http.Handler) http.Handler { return h }
	if v := visit(anna, "192.168.5.10:47823", lan); v != "" {
		t.Fatal("from someone who isn't an admin:", v)
	}
	if v := visit(ben, "192.168.5.10:47823", markPublic); v != "" {
		t.Fatal("from the public port:", v)
	}
	for _, host := range []string{"nas.example.com", "203.0.113.5:47823", "127.0.0.1:47823"} {
		if v := visit(ben, host, lan); v != "" {
			t.Fatal("not a home address:", v)
		}
	}
	if v := visit(ben, "192.168.5.10:47823", lan); v != "https://192.168.5.10:47823" || !slices.Equal(c.lanAddrs(), []string{v}) {
		t.Fatal(v, c.lanAddrs())
	}
	h.a.st.set("lan_url", "https://10.0.0.2:47823") // the admin's own word goes first
	if v := visit(ben, "192.168.5.11:47823", lan); v != "https://192.168.5.10:47823" || c.lanAddrs()[0] != "https://10.0.0.2:47823" {
		t.Fatal(v, c.lanAddrs())
	}
	h.a.st.set("lan_url", "")
	h.a.st.set("lan_seen", "")
	h.a.hosted = nil
	if v := visit(ben, "192.168.5.10:47823", lan); v != "" {
		t.Fatal("kept although nothing hosts:", v)
	}
}

// Only a Burrow that hosts leaves account devices out of the paired devices list.
func TestAccountDevicesStayListed(t *testing.T) {
	h := newHostNAS(t)
	ben, anna := h.user("ben", true), h.user("anna", false)
	for _, u := range []*User{ben, anna} {
		_, _ = h.a.st.exec(`INSERT INTO devices(id,user_id,name,key,created,acct) VALUES(?,?,'PC',x'00',1,?)`, "pc-"+u.Name, u.ID, "of "+u.Name)
	}
	for _, c := range []struct {
		hosted    *hostedAccts
		all, hers int
	}{{nil, 2, 1}, {h.a.hosted, 0, 0}} {
		h.a.hosted = c.hosted
		all, err := h.a.listDevices(ben, true)
		hers, err2 := h.a.listDevices(anna, true)
		if err != nil || err2 != nil || len(all) != c.all || len(hers) != c.hers {
			t.Fatal(c.hosted != nil, len(all), len(hers), err, err2)
		}
	}
}
