package main

// Links for certain people: every address of a link, without a proof, with the wrong one
// and after the person was taken off the list.

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"burrow/internal/receive"
	"burrow/internal/ws"

	"golang.org/x/crypto/bcrypt"
)

// linkVia follows a visitor to the provider, as sub, and back to the link.
func (e *withEnv) linkVia(b *browser, base, id, provider, sub string, claims map[string]any) got {
	e.t.Helper()
	g := b.want(303, "GET", base+"/s/"+id+"/with-"+provider, nil)
	if base != netURL { // by way of the server's own name
		if !strings.HasPrefix(g.to(), netURL+"/s/"+id+"/with-"+provider+"?b=") {
			e.t.Fatal("sent to", g.to())
		}
		g = b.want(303, "GET", g.to(), nil)
	}
	to, q := e.i.Say(provider, g.to(), sub, claims)
	if g = b.back(provider, to, q); g.code != 303 || !strings.HasPrefix(g.to(), base+"/s/"+id) {
		e.t.Fatal(g.code, g.to(), g.body)
	}
	if strings.Contains(g.to(), "/in?t=") {
		g = b.want(303, "GET", g.to(), nil)
		g.h.Set("Location", base+g.to())
	}
	return g
}

func (b *browser) share(in map[string]any) (s Share) {
	b.h.t.Helper()
	b.want(200, "POST", netURL+"/api/shares", in).into(b.h.t, &s)
	return
}

type linkRoute struct {
	method, action, query string
	body                  any
	ok                    int // what someone on the list gets
}

var (
	lookRoutes = []linkRoute{
		{"GET", "", "", nil, 200}, {"GET", "", "p=sub", nil, 200}, {"GET", "", "p=a.jpg", nil, 200}, {"GET", "", "p=nope", nil, 404},
		{"GET", "dl", "p=c.txt", nil, 200}, {"GET", "raw", "p=c.txt", nil, 200}, {"GET", "thumb", "p=a.jpg", nil, 200},
		{"GET", "zip", "", nil, 200}, {"GET", "zip", "p=sub", nil, 200}, {"GET", "qr.png", "", nil, 200},
	}
	takeRoutes = []linkRoute{
		{"POST", "upload", "", nil, 400}, {"POST", "upload-start", "", map[string]any{"name": "x.txt", "size": 3}, 200},
		{"GET", "upload-state", "u=none", nil, 404}, {"PUT", "upload-part", "u=none&offset=0", []byte("abc"), 404},
		{"POST", "send-list", "", map[string]any{"files": 1, "bytes": 1, "last": true, "items": []map[string]any{{"p": "new.txt", "s": 1, "m": 1}}}, 200},
		{"GET", "send-state", "f=none", nil, 404}, {"PUT", "send-piece", "f=none&b=0&at=0&sum=" + sha("x"), []byte("x"), 404},
		{"POST", "send-bundle", "", []byte("[]\n"), 200}, {"POST", "send-check", "", map[string]string{"send": "none"}, 404},
		{"POST", "send-cancel", "", map[string]string{"send": "none"}, 200}, {"POST", "send-probe", "", []byte("abc"), 200},
		{"GET", "send-line", "", nil, 426}, {"POST", "send-program", "", nil, 404},
	}
)

func newPeopleEnv(t *testing.T) (e *withEnv, ben *browser) {
	e = newWithEnv(t)
	e.user("ben", true)
	for n, body := range map[string]string{"a.jpg": "", "c.txt": "a private line", "sub/d.txt": "deeper"} {
		p := e.lib("Music/Wedding/" + n)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if n == "a.jpg" {
			var b bytes.Buffer
			_ = jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, 40, 30)), nil)
			body = b.String()
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return e, e.browser("203.0.113.9").login(netURL, "ben")
}

func TestLinksForPeople(t *testing.T) {
	// the list of routes above is all there is
	known := map[string]bool{"auth": true}
	for _, r := range append(slices.Clone(lookRoutes), takeRoutes...) {
		known[r.action] = true
	}
	for file, funcs := range map[string][]string{"shares.go": {"handleShare", "handleDrop"}, "collections.go": {"handleCollection"}, "dropup.go": {"handleDropUpload"}, "sends.go": {"handleFolderSend"}} {
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range funcs {
			// a checkout on Windows has other line ends
			_, body, ok := strings.Cut(strings.ReplaceAll(string(src), "\r\n", "\n"), "\nfunc (a *App) "+f+"(")
			body, _, _ = strings.Cut(body, "\n}\n")
			found := regexp.MustCompile(`(?:action == |case |"dl", )"([a-z.-]+)"|"([a-z-]+)":\s+[{h]`).FindAllStringSubmatch(body, -1)
			if !ok || len(found) == 0 {
				t.Fatal(f, "wasn't understood")
			}
			for _, m := range found {
				name := m[1] + m[2]
				if f == "handleFolderSend" {
					name = "send-" + name
				}
				if !known[name] && !strings.HasPrefix(name, "upload-") {
					t.Errorf("%s answers to %q, which isn't tested here", f, name)
				}
			}
		}
	}
	for _, base := range []string{shareURL, netURL} {
		t.Run(strings.TrimPrefix(base, "https://"), func(t *testing.T) { testLinksForPeople(t, base) })
	}
}

func TestLinksForPeopleThroughCloudflare(t *testing.T) {
	throughCloudflare.Store(true)
	defer throughCloudflare.Store(false)
	testLinksForPeople(t, shareURL)
}

func testLinksForPeople(t *testing.T, base string) {
	e, ben := newPeopleEnv(t)
	if base == netURL {
		e.a.st.set("public_url", "")
	}
	who := []string{" Ann@Example.test", "ann@example.TEST ", "cid@example.test"}
	links := map[string]struct {
		in     map[string]any
		routes []linkRoute
	}{
		"folder":        {map[string]any{"path": "Music/Wedding"}, lookRoutes},
		"file":          {map[string]any{"path": "Music/Wedding/c.txt"}, []linkRoute{{"GET", "", "", nil, 200}, {"GET", "dl", "", nil, 200}, {"GET", "raw", "", nil, 200}, {"GET", "qr.png", "", nil, 200}}},
		"shared folder": {map[string]any{"mode": "collection", "label": "Wedding", "allow_upload": true}, append(slices.Clone(lookRoutes), takeRoutes...)},
		"upload link":   {map[string]any{"mode": "drop", "path": "Music", "label": "Wedding"}, append([]linkRoute{{"GET", "", "", nil, 200}, {"GET", "qr.png", "", nil, 200}}, takeRoutes...)},
		"old drop":      {map[string]any{"mode": "drop", "label": "Wedding"}, append([]linkRoute{{"GET", "", "", nil, 200}}, takeRoutes...)},
	}
	n := 0
	for name, l := range links {
		n++
		l.in["people"], l.in["note"] = who, "Dear guests"
		s := ben.share(l.in)
		if !s.Limited || !slices.Equal(s.People, []string{"ann@example.test", "cid@example.test"}) || s.HasPW || !strings.HasPrefix(s.URL, base+"/s/") {
			t.Fatalf("%s: %+v", name, s)
		}
		if s.Mode == "collection" {
			ben.want(200, "POST", netURL+"/api/shares/"+s.ID+"/items", map[string]any{"paths": []string{"Music/Wedding/a.jpg", "Music/Wedding/c.txt", "Music/Wedding/sub"}})
		}
		rows := func() (c [3]int) {
			_ = e.a.st.db.QueryRow(`SELECT count(*) FROM drop_uploads`).Scan(&c[0])
			_ = e.a.st.db.QueryRow(`SELECT count(*) FROM send_files`).Scan(&c[1])
			_ = e.a.st.db.QueryRow(`SELECT count(*) FROM receives`).Scan(&c[2])
			return
		}
		at := "/s/" + s.ID
		uri := func(r linkRoute) string {
			u := at
			if r.action != "" {
				u += "/" + r.action
			}
			return u + "?" + r.query
		}
		shut := func(what string, b *browser, base string, want int) {
			t.Helper()
			before := rows()
			for _, r := range append(slices.Clone(l.routes), linkRoute{"POST", "auth", "", url.Values{"password": {"x"}}, 0}, linkRoute{"GET", "anything", "", nil, 0}) {
				for _, m := range []string{r.method, "HEAD", "OPTIONS"} {
					g := b.send(m, base+uri(r), r.body)
					if g.code != want {
						t.Errorf("%s, %s: %s %s gives %d, want %d", name, what, m, uri(r), g.code, want)
					}
					if x := regexp.MustCompile(`(?i)wedding|guests|c\.txt|a\.jpg|private|ben\b|cid@|og:|example\.test`).FindString(strings.ReplaceAll(g.body, "eve@example.test", "")); x != "" {
						t.Errorf("%s, %s: %s %s tells %q", name, what, m, uri(r), x)
					}
				}
			}
			if rows() != before {
				t.Errorf("%s, %s: something was kept", name, what)
			}
		}
		stranger := e.browser(fmt.Sprintf("203.0.113.%d", 20+n))
		shut("nobody", stranger, base, 401)
		if g := stranger.want(401, "GET", base+at, nil); strings.Count(g.body, "<h1") != 1 || !strings.Contains(g.body, "Continue with Google") || !strings.Contains(g.body, "Continue with Apple") || strings.Contains(g.body, "Email me") {
			t.Fatal(g.body)
		}
		for _, other := range []string{homeURL, "https://nas.test"} { // the same link at the other addresses
			if g := stranger.send("GET", other+at, nil); g.code != 401 && (g.code != 307 || g.to() != base+at) {
				t.Errorf("%s at %s: %d %s", name, other, g.code, g.to())
			}
		}
		shut("nobody, at home", stranger, homeURL, 401)
		if g := stranger.send("GET", homeURL+at, nil); !strings.Contains(g.body, `href="`+base+at+`">Continue`) {
			t.Fatal(g.body)
		}
		// signed in to the server itself is no proof either
		if g := ben.send("GET", base+at, nil); g.code != 401 {
			t.Error("the owner's session opens it:", g.code)
		}
		eve := e.browser(fmt.Sprintf("203.0.113.%d", 40+n))
		e.linkVia(eve, base, s.ID, "google", "eve", nil)
		shut("the wrong person", eve, base, 403)
		if g := eve.want(403, "GET", base+at, nil); !strings.Contains(g.body, "eve@example.test") || !strings.Contains(g.body, "Continue with Google") {
			t.Fatal(g.body)
		}
		// she tries another account, and it is Apple's with other letters
		ann := eve
		if g := e.linkVia(ann, base, s.ID, "apple", "x", map[string]any{"email": "ANN@example.test", "email_verified": "true"}); g.to() != base+at {
			t.Fatal(g.to())
		}
		for _, r := range l.routes {
			if g := ann.send(r.method, base+uri(r), r.body); g.code != r.ok {
				t.Errorf("%s: ann gets %d for %s %s, want %d: %.200s", name, g.code, r.method, uri(r), r.ok, g.body)
			}
		}
		// no one else's link opens with it, no user was made, and no session
		two := ben.share(map[string]any{"path": "Music/Wedding/sub", "people": []string{"ann@example.test"}})
		if g := ann.send("GET", base+"/s/"+two.ID, nil); g.code != 401 {
			t.Error("another link opens too:", g.code)
		}
		if ann.state().SignedIn {
			t.Fatal("signed in to the server")
		}
		var users int
		_ = e.a.st.db.QueryRow(`SELECT count(*) FROM users`).Scan(&users)
		if users != 1 {
			t.Fatal(users, "users")
		}
		// off the list, on it again, and the link turned off
		ben.want(200, "PATCH", netURL+"/api/shares/"+s.ID, map[string]any{"people": []string{"cid@example.test"}})
		if g := ann.send("GET", base+at, nil); g.code != 403 || !strings.Contains(g.body, "ann@example.test isn&#39;t one of them") && !strings.Contains(g.body, "ann@example.test isn't one of them") {
			t.Fatal(g.code, g.body)
		}
		for _, r := range l.routes {
			g := ann.send(r.method, base+uri(r), r.body)
			if g.code != 403 || strings.Contains(g.body, "Wedding") || strings.Contains(g.body, "cid@") {
				t.Errorf("%s, taken off: %s %s gives %d: %s", name, r.method, uri(r), g.code, g.body)
			}
		}
		ben.want(200, "PATCH", netURL+"/api/shares/"+s.ID, map[string]any{"people": []string{"ann@example.test"}})
		ann.want(200, "GET", base+at, nil)
		ben.want(200, "PATCH", netURL+"/api/shares/"+s.ID, map[string]any{"revoked": true})
		for _, r := range l.routes {
			if g := ann.send(r.method, base+uri(r), r.body); g.code != 410 {
				t.Errorf("%s, turned off: %s %s gives %d", name, r.method, uri(r), g.code)
			}
		}
		if g := stranger.send("GET", base+at, nil); g.code != 410 || strings.Contains(g.body, "Wedding") || strings.Contains(g.body, "turned off") {
			t.Error("a stranger learns:", g.code, g.body)
		}
		ben.want(200, "PATCH", netURL+"/api/shares/"+s.ID, map[string]any{"revoked": false, "anyone": true})
		stranger.want(200, "GET", base+at, nil)
	}
}

// A download that is on its way goes on; the next piece of it needs the list again. A line
// stays open, and each request on it is checked too.
func TestLinkPeopleMidway(t *testing.T) {
	e, ben := newPeopleEnv(t)
	s := ben.share(map[string]any{"path": "Music/Wedding", "people": []string{"ann@example.test"}, "max_downloads": 1})
	ann := e.browser("203.0.113.20")
	e.linkVia(ann, shareURL, s.ID, "google", "ann", nil)
	at := shareURL + "/s/" + s.ID
	part := func() got { return ann.send("GET", at+"/dl?p=c.txt", nil, "Range", "bytes=2-5") }
	if g := part(); g.code != 206 || g.body != "priv" {
		t.Fatal(g.code, g.body)
	}
	if g := part(); g.code != 206 { // counted once, and it goes on after the limit
		t.Fatal(g.code, g.body)
	}
	ben.want(200, "PATCH", netURL+"/api/shares/"+s.ID, map[string]any{"people": []string{}})
	if g := part(); g.code != 410 { // with the limit reached there is nothing to say to her
		t.Fatal(g.code, g.body)
	}
	ben.want(200, "PATCH", netURL+"/api/shares/"+s.ID, map[string]any{"max_downloads": 0})
	if g := part(); g.code != 403 || strings.Contains(g.body, "priv") {
		t.Fatal(g.code, g.body)
	}

	d := ben.share(map[string]any{"mode": "drop", "path": "Music", "people": []string{"ann@example.test"}})
	e.linkVia(ann, shareURL, d.ID, "google", "ann", nil)
	line := func(b *browser) (*ws.Conn, int) {
		c, err := tls.Dial("tcp", mustDialPublic(e), &tls.Config{InsecureSkipVerify: true, NextProtos: []string{"http/1.1"}, ServerName: "share.test"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		_ = c.SetDeadline(time.Now().Add(10 * time.Second))
		r, _ := http.NewRequest("GET", shareURL+"/s/"+d.ID+"/send-line", nil)
		ws.Offer(r)
		r.Header.Set("Origin", shareURL)
		for _, k := range b.c.Jar.Cookies(r.URL) {
			r.AddCookie(k)
		}
		_ = r.Write(c)
		br := bufio.NewReader(c)
		resp, err := http.ReadResponse(br, r)
		if err != nil {
			t.Fatal(err)
		}
		return ws.New(lineConn{c, br}, true), resp.StatusCode
	}
	if _, code := line(e.browser("203.0.113.21")); code != 401 {
		t.Fatal("a line for a stranger:", code)
	}
	c, code := line(ann)
	if code != 101 {
		t.Fatal(code)
	}
	ask := func() (a lineAnswer) {
		b, _ := json.Marshal(lineAsk{Method: "POST", Action: "probe", Length: 3})
		_, _ = c.Write(append(append(binary.BigEndian.AppendUint32(nil, uint32(len(b))), b...), "abc"...))
		var n [4]byte
		if _, err := io.ReadFull(c, n[:]); err != nil {
			t.Fatal(err)
		}
		b = make([]byte, binary.BigEndian.Uint32(n[:]))
		_, _ = io.ReadFull(c, b)
		_ = json.Unmarshal(b, &a)
		return
	}
	if a := ask(); a.Status != 200 {
		t.Fatal(a.Status)
	}
	ben.want(200, "PATCH", netURL+"/api/shares/"+d.ID, map[string]any{"people": []string{"cid@example.test"}})
	if a := ask(); a.Status != 403 {
		t.Fatal("still open on the line:", a.Status)
	}
}

func mustDialPublic(e *withEnv) string {
	c, err := e.direct.Load().DialContext(e.t.Context(), "tcp", "share.test:443")
	if err != nil {
		e.t.Fatal(err)
	}
	defer c.Close()
	return c.RemoteAddr().String()
}

// The ways around the proof.
func TestLinkPeopleAttacks(t *testing.T) {
	e, ben := newPeopleEnv(t)
	list := []string{"ann@example.test"}
	s := ben.share(map[string]any{"path": "Music/Wedding", "people": list, "password": "red boat"})
	page := "/s/" + s.ID
	x := e.browser("203.0.113.30")
	fail := func(what string, g got) {
		t.Helper()
		if now := x.send("GET", shareURL+page, nil); now.code != 401 && now.code != 403 || strings.Contains(now.body, "Wedding") || strings.Contains(now.body, "password") {
			t.Fatalf("%s: %d %s then %d %s", what, g.code, g.to(), now.code, now.body)
		}
	}
	// addresses the provider doesn't vouch for, and ones that only look alike
	for what, claims := range map[string]map[string]any{
		"unchecked": {"email": list[0], "email_verified": false}, "says nothing": {"email": list[0], "email_verified": nil}, "a word": {"email": list[0], "email_verified": "yes"},
		"dots": {"email": "a.nn@example.test"}, "plus": {"email": "ann+x@example.test"}, "none": {"email": nil}, "two": {"email": "ann@example.test,eve@example.test"},
		"another sign": {"email": "ann@example.te\u017ft"}, "spaces": {"email": "ann @example.test"},
	} {
		g := e.linkVia(x, shareURL, s.ID, "google", "eve", claims)
		if slices.Contains([]string{"unchecked", "says nothing", "a word", "none", "two", "another sign", "spaces"}, what) != strings.HasSuffix(g.to(), "?no=unchecked") {
			t.Error(what, "ends at", g.to())
		}
		fail(what, g)
	}
	if g := x.send("GET", shareURL+page+"?no=unchecked", nil); !strings.Contains(g.body, "no confirmed email address") {
		t.Fatal(g.body)
	}
	if g := x.send("GET", shareURL+page+"?no=%3Cscript%3E", nil); strings.Contains(g.body, "script>alert") || strings.Contains(g.body, `role="alert"`) {
		t.Fatal(g.body)
	}

	// a proof for Ann, and what can be done with it
	ann := e.browser("203.0.113.31")
	toName := func(b *browser) string { return b.want(303, "GET", shareURL+page+"/with-google", nil).to() }
	ticketFor := func(b *browser, u string) string {
		to, q := e.i.Say("google", b.want(303, "GET", u, nil).to(), "ann", nil)
		return b.back("google", to, q).to()
	}
	stolen := ticketFor(ann, toName(ann))
	if !strings.HasPrefix(stolen, shareURL+page+"/in?t=") {
		t.Fatal(stolen)
	}
	fail("another browser has the ticket", x.want(303, "GET", stolen, nil))
	_ = toName(x) // it has begun one of its own
	fail("and one of its own under way", x.want(303, "GET", stolen, nil))
	if g := ann.want(303, "GET", stolen, nil); !strings.HasSuffix(g.to(), "?no=failed") {
		t.Fatal("a ticket was good twice:", g.to())
	}
	// Eve sends Ann to finish what Eve began
	lured := ticketFor(ann, toName(x))
	ann.want(303, "GET", lured, nil) // that is where her browser goes
	ann.want(401, "GET", shareURL+page, nil)
	fail("the wrong browser finished it", x.want(303, "GET", lured, nil))
	late := ticketFor(ann, toName(ann))
	e.a.with.mu.Lock()
	for k, v := range e.a.with.tickets {
		v.expires = time.Now().Add(-time.Second)
		e.a.with.tickets[k] = v
	}
	e.a.with.mu.Unlock()
	ann.want(303, "GET", late, nil)
	ann.want(401, "GET", shareURL+page, nil)
	// a ticket for one link at another
	two := ben.share(map[string]any{"path": "Music/Wedding/c.txt", "people": list})
	tk := ticketFor(ann, toName(ann))
	_ = ann.want(303, "GET", shareURL+"/s/"+two.ID+"/with-google", nil)
	ann.want(303, "GET", strings.Replace(tk, s.ID, two.ID, 1), nil)
	ann.want(401, "GET", shareURL+"/s/"+two.ID, nil)

	// the real thing: the password comes after, and the cookie is the browser's own
	g := ann.want(303, "GET", ticketFor(ann, toName(ann)), nil)
	var pass *http.Cookie
	for _, c := range (&http.Response{Header: g.h}).Cookies() {
		if c.Name == forCookie(s.ID) {
			pass = c
		}
	}
	if pass == nil || !pass.HttpOnly || !pass.Secure || pass.SameSite != http.SameSiteLaxMode || pass.Domain != "" || pass.Path != page || pass.MaxAge != 12*3600 {
		t.Fatalf("%+v", pass)
	}
	if g := ann.want(401, "GET", shareURL+page, nil); !strings.Contains(g.body, `type="password"`) {
		t.Fatal(g.body)
	}
	ann.want(303, "POST", shareURL+page+"/auth", url.Values{"password": {"red boat"}})
	ann.want(200, "GET", shareURL+page, nil)
	p := strings.Split(pass.Value, ".")
	b64 := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
	for what, v := range map[string]string{
		"no signature": p[0] + "." + p[1], "someone else's": p[0] + "." + b64("eve@example.test") + "." + p[2], "longer": "9999999999." + p[1] + "." + p[2],
		"empty": "", "of the past": "1." + p[1] + "." + e.a.forSig(s, list[0], "1"), "another link's": p[0] + "." + p[1] + "." + e.a.forSig(two, list[0], p[0]),
		"nobody": p[0] + ".." + e.a.forSig(s, "", p[0]),
	} {
		if g := x.send("GET", shareURL+page, nil, "Cookie", forCookie(s.ID)+"="+v); g.code != 401 {
			t.Errorf("a cookie, %s: %d", what, g.code)
		}
	}
	// a new link under an old one's address isn't open for whoever proved themselves at that
	named := map[string]any{"path": "Music/Wedding/c.txt", "people": list, "slug": "our-wedding"}
	was := ben.share(named)
	e.linkVia(ann, shareURL, was.ID, "google", "ann", nil)
	ann.want(200, "GET", shareURL+"/s/our-wedding", nil)
	ben.want(200, "DELETE", netURL+"/api/shares/our-wedding", nil)
	if l := e.a.people("our-wedding"); len(l) != 0 {
		t.Fatal(l)
	}
	time.Sleep(1100 * time.Millisecond)
	ben.share(named)
	ann.want(401, "GET", shareURL+"/s/our-wedding", nil)

	// too late, canceled, and without the browser that began: back at the link, never at the server's sign-in
	u := e.browser("203.0.113.32")
	to, q := e.i.Say("google", u.want(303, "GET", toName(u), nil).to(), "ann", nil)
	if g := u.back("google", to, url.Values{"error": {"access_denied"}, "state": q["state"]}); g.to() != shareURL+page {
		t.Fatal(g.to())
	}
	if g := u.back("google", to, q); g.to() != shareURL+page+"?no=failed" {
		t.Fatal(g.to())
	}
	if g := x.back("google", to, url.Values{"error": {"x"}, "state": {"link-made-up"}}); g.to() != shareURL+page+"?no=failed" {
		t.Fatal(g.to())
	}
	// nobody chooses where people come back to
	for _, h := range []string{"evil.test", "home.test"} {
		g := u.send("GET", homeURL+page+"/with-google", nil)
		if g.to() != shareURL+page {
			t.Fatal(h, g.to())
		}
	}
	if g := u.send("GET", netURL+page+"/with-google?b=short", nil); g.to() != shareURL+page+"/with-google?b=short" {
		t.Fatal(g.code, g.to())
	}
	// the admin's list of networks keeps strangers from everything but links
	e.a.st.set("admin_cidrs", "203.0.113.9/32")
	v := e.browser("198.51.100.7")
	e.linkVia(v, shareURL, two.ID, "apple", "ann", nil)
	v.want(200, "GET", shareURL+"/s/"+two.ID, nil)
	v.want(403, "POST", netURL+"/api/signin/start", map[string]string{"provider": "google", "for": "login"})
	e.a.st.set("admin_cidrs", "")
	to, q = e.i.Say("google", v.url(v.begin("google", "login")), "ann", nil)
	e.a.st.set("admin_cidrs", "203.0.113.9/32")
	if g := v.back("google", to, q); g.code != 403 {
		t.Fatal(g.code, g.to())
	}
	e.a.st.set("admin_cidrs", "")

	// the activity says who
	var ev []ShareEvent
	ben.want(200, "GET", netURL+"/api/shares/"+s.ID+"/events", nil).into(t, &ev)
	seen := map[string]bool{}
	for _, x := range ev {
		seen[x.Kind+" "+x.Who] = true
	}
	for _, w := range []string{"view ann@example.test", "refused a.nn@example.test", "refused ann+x@example.test"} {
		if !seen[w] {
			t.Errorf("no %q in %+v", w, ev)
		}
	}
}

func TestLinkPeopleSettings(t *testing.T) {
	e, ben := newPeopleEnv(t)
	bad := func(in map[string]any, says string) {
		t.Helper()
		if g := ben.want(400, "POST", netURL+"/api/shares", in); !strings.Contains(g.body, says) {
			t.Fatal(g.body)
		}
	}
	var fifty []string
	for i := range 51 {
		fifty = append(fifty, fmt.Sprintf("p%d@example.test", i))
	}
	bad(map[string]any{"path": "Music", "people": []string{}}, "add the email address")
	bad(map[string]any{"path": "Music", "people": []string{"  "}}, "add the email address")
	bad(map[string]any{"path": "Music", "people": []string{"ann"}}, "isn't an email address")
	bad(map[string]any{"path": "Music", "people": fifty}, "50 people")
	bad(map[string]any{"path": "Music", "mode": "receive", "people": fifty[:1]}, "code")
	bad(map[string]any{"path": "Music", "people": fifty[:1], "mail_people": true}, "email first")
	bad(map[string]any{"path": "Music", "mail_people": true}, "whom")
	ben.want(400, "POST", netURL+"/api/shares", map[string]any{"path": "Music", "people": "ann@example.test"})
	var n int
	_ = e.a.st.db.QueryRow(`SELECT count(*) FROM shares`).Scan(&n)
	if n != 0 {
		t.Fatal("made all the same")
	}
	if s := ben.share(map[string]any{"path": "Music", "people": fifty[:50]}); len(s.People) != 50 {
		t.Fatal(s.People)
	}

	// changes to the password and the list don't undo each other
	s := ben.share(map[string]any{"path": "Music", "password": "red boat"})
	patch := func(code int, in map[string]any) (s2 Share) {
		t.Helper()
		if g := ben.want(code, "PATCH", netURL+"/api/shares/"+s.ID, in); code == 200 {
			g.into(t, &s2)
		}
		return
	}
	is := func(got Share, limited, pw bool) {
		t.Helper()
		if got.Limited != limited || got.HasPW != pw || limited == (got.People == nil) && len(got.People) > 0 {
			t.Fatalf("%+v", got)
		}
	}
	is(patch(200, map[string]any{"people": fifty[:2]}), true, true)
	is(patch(200, map[string]any{"password": "blue boat"}), true, true)
	is(patch(200, map[string]any{"password": ""}), true, false)
	is(patch(200, map[string]any{"password": "red boat"}), true, true)
	is(patch(200, map[string]any{"people": []string{}}), true, true)
	is(patch(200, map[string]any{"note": "x"}), true, true)
	patch(400, map[string]any{"people": []string{"nope"}})
	patch(400, map[string]any{"people": []string{}, "anyone": true})
	is(patch(200, map[string]any{"anyone": true}), false, true)
	is(patch(200, map[string]any{"anyone": true, "password": ""}), false, false)
	is(patch(200, map[string]any{"people": fifty[:1]}), true, false)
	eve := e.user("eve", false, "Music")
	evb := e.browser("203.0.113.8").login(netURL, "eve")
	evb.want(404, "PATCH", netURL+"/api/shares/"+s.ID, map[string]any{"anyone": true})
	_ = eve
	r := ben.share(map[string]any{"path": "Music", "mode": "receive"})
	ben.want(400, "PATCH", netURL+"/api/shares/"+r.ID, map[string]any{"people": fifty[:1]})

	// the code that the sending program was given ends with the limit
	d := ben.share(map[string]any{"path": "Music", "mode": "drop"})
	if err := e.a.saveReceive(d.ID, 0); err != nil {
		t.Fatal(err)
	}
	c := receive.Code{}
	_ = e.a.st.db.QueryRow(`SELECT secret FROM receives WHERE share_id=?`, d.ID).Scan(&c.Secret)
	x := e.browser("203.0.113.40")
	x.want(200, "GET", shareURL+"/send/"+c.Handle(), nil)
	ben.want(200, "PATCH", netURL+"/api/shares/"+d.ID, map[string]any{"people": fifty[:1]})
	x.want(404, "GET", shareURL+"/send/"+c.Handle(), nil)

	// an older version: it only knows the hash, and no password matches it
	var hash string
	_ = e.a.st.db.QueryRow(`SELECT pw_hash FROM shares WHERE id=?`, s.ID).Scan(&hash)
	for _, pw := range []string{"", "people|", "red boat"} {
		if hash == "" || bcrypt.CompareHashAndPassword([]byte(hash), []byte(pw)) == nil {
			t.Fatal("an older version opens it")
		}
	}

	// without a provider nothing new can be limited, and what is limited stays shut
	var can struct {
		Providers []providerRef
		Mail      bool
	}
	ben.want(200, "GET", netURL+"/api/shares/people", nil).into(t, &can)
	if len(can.Providers) != 2 || can.Mail {
		t.Fatalf("%+v", can)
	}
	e.linkVia(x, shareURL, s.ID, "google", "p0", nil)
	x.want(200, "GET", shareURL+"/s/"+s.ID, nil)
	e.a.st.set("public_url", "http://share.test") // no address that keeps a cookie safe
	bad(map[string]any{"path": "Music", "people": fifty[:1]}, "need sign-in with Google or Apple")
	e.a.st.set("public_url", shareURL)
	for _, k := range []string{"GOOGLE_CLIENT_ID", "GOOGLE_CLIENT_SECRET", "APPLE_SERVICES_ID", "APPLE_TEAM_ID", "APPLE_KEY_ID", "APPLE_KEY_FILE"} {
		t.Setenv("BURROW_CONNECT_"+k, "")
	}
	e.restart()
	ben = e.browser("203.0.113.9").login(netURL, "ben")
	bad(map[string]any{"path": "Music", "people": fifty[:1]}, "need sign-in with Google or Apple")
	y := e.browser("203.0.113.41")
	if g := y.want(401, "GET", shareURL+"/s/"+s.ID, nil); !strings.Contains(g.body, "be opened right now") || strings.Contains(g.body, "Music") {
		t.Fatal(g.body)
	}
	ben.want(200, "PATCH", netURL+"/api/shares/"+s.ID, map[string]any{"people": []string{}}) // taking people off always works
	x.want(403, "GET", shareURL+"/s/"+s.ID, nil)
	// and without the Connect server at all
	t.Setenv("BURROW_SERVE_CONNECT", "")
	e.restart()
	for _, u := range []string{"", "/dl?p=c.txt", "/zip", "/in?t=x", "/with-google", "/qr.png"} {
		if g := y.send("GET", shareURL+"/s/"+s.ID+u, nil); g.code != 401 && g.code != 303 || strings.Contains(g.body, "Music") {
			t.Fatal(u, g.code, g.body)
		}
	}
	if g := y.want(401, "GET", shareURL+"/s/"+s.ID, nil); !strings.Contains(g.body, "certain people") {
		t.Fatal(g.body)
	}
	y.want(401, "POST", shareURL+"/s/"+s.ID+"/auth", url.Values{"password": {"red boat"}})
	if g := y.send("POST", shareURL+"/s/"+s.ID+"/code", url.Values{"email": {"p0@example.test"}}); g.code != 409 {
		t.Fatal(g.code, g.body)
	}
}

func TestLinkPeopleByMail(t *testing.T) {
	e, ben := newPeopleEnv(t)
	m := newMailServer(t, "tls", "PLAIN")
	ben.want(200, "PUT", netURL+"/api/mail", m.conf())
	s := ben.share(map[string]any{"path": "Music/Wedding", "people": []string{"ann@example.test", "cid@hidden.test"}, "mail_people": true, "note": "Pick some.", "password": "red boat"})
	to := map[string]bool{}
	for i := 1; i <= 2; i++ {
		g := m.next(i)
		to[g.to] = true
		if g.head.Get("Subject") != "ben shared Wedding with you" || !strings.Contains(g.body, s.URL) || !strings.Contains(g.body, "Pick some.") || !strings.Contains(g.body, "password") || strings.Contains(g.body, "red boat") || strings.Contains(g.body, "ann@") == strings.Contains(g.body, "cid@") {
			t.Fatalf("%+v", g)
		}
	}
	if len(to) != 2 {
		t.Fatal(to)
	}
	count := func(kind string) (n int) {
		_ = e.a.st.db.QueryRow(`SELECT count(*) FROM share_events WHERE share_id=? AND kind=? AND who<>''`, s.ID, kind).Scan(&n)
		return
	}
	waitFor(t, func() bool { return count("mailed") == 2 })
	ben.want(200, "PATCH", netURL+"/api/shares/"+s.ID, map[string]any{"password": ""})

	page := shareURL + "/s/" + s.ID
	x := e.browser("203.0.113.50")
	if g := x.want(401, "GET", page, nil); !strings.Contains(g.body, "Email me a code") {
		t.Fatal(g.body)
	}
	form := func(b *browser, email, code string) got {
		return b.send("POST", page+"/code", url.Values{"email": {email}, "code": {code}})
	}
	if g := form(x, "nope", ""); g.code != 400 || !strings.Contains(g.body, "isn&#39;t an email address") {
		t.Fatal(g.code, g.body)
	}
	// the same words for someone who isn't on the list, and no mail
	yes, no := form(x, "Cid@hidden.test", ""), form(x, "eve@hidden.test", "")
	if yes.code != 200 || no.code != 200 || strings.ReplaceAll(yes.body, "cid@", "eve@") != no.body {
		t.Fatal(yes.body, no.body)
	}
	g := m.next(3)
	if g.to != "<cid@hidden.test>" || strings.Contains(g.body, "Wedding") {
		t.Fatalf("%+v", g)
	}
	code := sixDigits.FindString(g.body)
	wrong := "000000"
	if code == wrong {
		wrong = "111111"
	}
	other := e.browser("203.0.113.51")
	form(other, "eve@hidden.test", "") // has a cookie of its own
	for what, g := range map[string]got{"wrong": form(x, "cid@hidden.test", wrong), "another address": form(x, "eve@hidden.test", code), "another browser": form(other, "cid@hidden.test", code)} {
		if g.code != 401 || !strings.Contains(g.body, "wrong or too old") {
			t.Fatal(what, g.code, g.body)
		}
	}
	if g := form(x, "cid@hidden.test", code); g.code != 303 {
		t.Fatal(g.code, g.body)
	}
	x.want(200, "GET", page, nil)
	if x.state().SignedIn {
		t.Fatal("signed in to the server")
	}
	other.want(401, "GET", page, nil)
	form(other, "cid@hidden.test", code)
	other.want(401, "GET", page, nil) // once

	// five tries for a code, five codes an hour for an address
	y := e.browser("203.0.113.52")
	form(y, "ann@example.test", "")
	code = sixDigits.FindString(m.next(4).body)
	if code == wrong {
		wrong = "222222"
	}
	for range 5 {
		form(y, "ann@example.test", wrong)
	}
	if g := form(y, "ann@example.test", code); g.code != 401 {
		t.Fatal("a sixth try:", g.code)
	}
	for range 6 {
		if g := form(y, "ann@example.test", ""); g.code != 200 {
			t.Fatal(g.code)
		}
	}
	z := e.browser("203.0.113.53")
	if g := form(z, "ann@example.test", ""); g.code != 200 {
		t.Fatal(g.code)
	}
	time.Sleep(300 * time.Millisecond)
	if n := m.count(); n != 3+5 {
		t.Fatal(n, "mails, not 8")
	}
	last := 0
	for range 25 {
		last = form(z, "eve@hidden.test", "").code
	}
	if last != 429 {
		t.Fatal("no end to it:", last)
	}
	// a mail that fails is in the activity
	m.full = true
	s = ben.share(map[string]any{"path": "Music/Wedding", "people": []string{"ann@example.test"}, "mail_people": true})
	waitFor(t, func() bool { return count("mail-failed") == 1 })
	// and nobody mails without end
	m.full = false
	for range linkMails {
		e.a.limiter.take(fmt.Sprintf("link-mails:%d", 1), linkMails, 24*time.Hour)
	}
	if g := ben.want(400, "POST", netURL+"/api/shares", map[string]any{"path": "Music", "people": []string{"ann@example.test"}, "mail_people": true}); !strings.Contains(g.body, "too many links") {
		t.Fatal(g.body)
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for range 200 {
		if ok() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("it never happened")
}

// An AI that may make links can name the people, and a list it gets wrong makes no link for
// everyone.
func TestLinkPeopleFromAnAI(t *testing.T) {
	e, ben := newPeopleEnv(t)
	var tok struct{ Token string }
	ben.want(200, "POST", netURL+"/api/tokens", map[string]any{"name": "ai"}).into(t, &tok)
	call := func(method string, params any) string {
		g := ben.send("POST", homeURL+"/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params}, "Authorization", "Bearer "+tok.Token)
		return g.body
	}
	if l := call("tools/list", nil); strings.Count(l, `"people":{`) != 3 {
		t.Fatal(l)
	}
	for _, t2 := range mcpTools {
		if _, there := t2.InputSchema["properties"].(map[string]any)["people"]; there {
			t.Fatal("the shared definition was changed")
		}
	}
	use := func(tool string, args map[string]any) string {
		return call("tools/call", map[string]any{"name": tool, "arguments": args})
	}
	for _, p := range []any{"ann@example.test", []any{}, []any{1}, []any{"ann@example.test", 2}, map[string]any{}, []any{"ann"}} {
		if r := use("create_share_link", map[string]any{"path": "Music", "people": p}); !strings.Contains(r, `"isError":true`) {
			t.Fatal(p, r)
		}
	}
	for tool, args := range map[string]map[string]any{"create_share_link": {"path": "Music"}, "create_file_drop": {"label": "In"}, "create_shared_folder": {"label": "Box"}} {
		args["people"] = []any{"Ann@example.test"}
		if r := use(tool, args); !strings.Contains(r, `"only_for":["ann@example.test"]`) {
			t.Fatal(tool, r)
		}
	}
	var n int
	_ = e.a.st.db.QueryRow(`SELECT count(*) FROM shares WHERE pw_hash NOT LIKE 'people|%'`).Scan(&n)
	if n != 0 {
		t.Fatal(n, "links are open to anyone")
	}
}
