package main

// One state folder under a released version, this one as its own Connect server, the
// released one again and this one again. Everything made at the start has to work each
// time. ci/upgrade-test.sh builds the two programs and runs this.

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

type release struct {
	t            *testing.T
	dir          string
	home, public string
	cmd          *exec.Cmd
	log          *os.File
}

func (r *release) start(program string, env ...string) {
	r.t.Helper()
	cmd := exec.Command(program)
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + r.dir, "TZ=UTC", "BURROW_ADDR=" + r.home, "BURROW_PUBLIC_ADDR=" + r.public, "BURROW_SCAN_HOURS=6",
		"BURROW_DATA=" + r.dir + "/data", "BURROW_DROP=" + r.dir + "/data/Drop", "BURROW_STATE=" + r.dir + "/state"}, env...)
	cmd.Stdout, cmd.Stderr = r.log, r.log
	if err := cmd.Start(); err != nil {
		r.t.Fatal(err)
	}
	r.cmd = cmd
	c := &http.Client{Timeout: time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	if err := soon(func() error {
		resp, err := c.Get("https://" + r.home + "/healthz")
		if err == nil {
			resp.Body.Close()
		}
		return err
	}); err != nil {
		r.t.Fatal(program, "doesn't start:", err)
	}
}

func (r *release) stop() {
	if r.cmd == nil {
		return
	}
	_ = r.cmd.Process.Signal(os.Interrupt)
	done := make(chan error, 1)
	go func() { done <- r.cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		_ = r.cmd.Process.Kill()
		r.t.Error("it didn't stop when asked to")
		<-done
	}
	r.cmd = nil
}

func TestUpgrade(t *testing.T) {
	older, newer := os.Getenv("BURROW_TEST_OLDER"), os.Getenv("BURROW_TEST_NEWER")
	if older == "" || newer == "" {
		t.Skip("run ci/upgrade-test.sh")
	}
	free := func() string {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		return ln.Addr().String()
	}
	r := &release{t: t, dir: t.TempDir(), home: free(), public: free()}
	for f, body := range map[string]string{"DOCS/plan.txt": "the plan", "DOCS/taxes/2025.txt": "taxes", "PHOTOS/cat.txt": "a cat", "Drop/.keep": ""} {
		p := filepath.Join(r.dir, "data", f)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.MkdirAll(filepath.Join(r.dir, "state"), 0o755)
	var err error
	if r.log, err = os.Create(filepath.Join(r.dir, "log")); err != nil {
		t.Fatal(err)
	}
	defer func() {
		r.stop()
		if t.Failed() {
			b, _ := os.ReadFile(r.log.Name())
			t.Logf("what they said:\n%s", b)
		}
	}()
	h := &hostEnv{t: t, tr: &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
		to := r.public
		if strings.HasPrefix(addr, "home.test:") {
			to = r.home
		}
		return (&net.Dialer{}).DialContext(ctx, "tcp", to)
	}}}

	// ---- the released version, as someone uses it ----
	r.start(older)
	ben := h.browser("192.168.5.7")
	logged, _ := os.ReadFile(r.log.Name())
	key := regexp.MustCompile(`Setup key: (\S+)`).FindSubmatch(logged)
	if key == nil {
		t.Fatalf("no setup key in the log: %s", logged)
	}
	ben.want(200, "POST", homeURL+"/api/setup", map[string]any{"user": "ben", "password": goodPass, "public_url": shareURL, "roots": []string{"DOCS", "PHOTOS", "Drop"}, "key": string(key[1])})
	ben.want(200, "POST", homeURL+"/api/users", map[string]any{"username": "anna", "password": goodPass, "grants": []Grant{{Path: "PHOTOS", Read: true}}})
	share := func(in map[string]any) string {
		t.Helper()
		var s Share
		ben.want(200, "POST", homeURL+"/api/shares", in).into(t, &s)
		if s.URL != shareURL+"/s/"+s.ID {
			t.Fatal(s.URL)
		}
		return s.URL
	}
	link := share(map[string]any{"path": "DOCS/plan.txt", "expires_hours": -1})
	locked := share(map[string]any{"path": "DOCS/taxes", "expires_hours": -1, "password": "sesame open"})
	drop := share(map[string]any{"mode": "drop", "label": "From Mom", "expires_hours": -1})
	box := share(map[string]any{"mode": "collection", "label": "Trip", "items": []string{"PHOTOS/cat.txt"}, "expires_hours": -1})
	var tok struct{ Token string }
	ben.want(200, "POST", homeURL+"/api/tokens", map[string]any{"name": "script"}).into(t, &tok)
	var pair struct{ Link string }
	ben.want(200, "POST", homeURL+"/api/devices/pair", map[string]any{}).into(t, &pair)
	phone, code, err := pairWith(t, &http.Client{Transport: h.tr}, homeURL, pair.Link, "Fold")
	if err != nil || code != 200 {
		t.Fatal(code, err)
	}
	var fa struct{ Secret string }
	ben.want(200, "POST", homeURL+"/api/2fa/start", nil).into(t, &fa)
	raw, _ := b32.DecodeString(fa.Secret)
	var codes struct {
		R []string `json:"recovery_codes"`
	}
	ben.want(200, "POST", homeURL+"/api/2fa/enable", map[string]string{"code": totpCode(raw, uint64(time.Now().Unix()/30)), "password": goodPass}).into(t, &codes)
	twofa := func(base string) *browser { // each code is good for one sign-in
		t.Helper()
		b := h.browser("192.168.5.8")
		if g := b.try(base, "ben", goodPass, ""); g.code != 401 || !strings.Contains(g.body, "need_code") {
			t.Fatal("no second step:", g.code, g.body)
		}
		if g := b.try(base, "ben", goodPass, codes.R[0]); g.code != 200 {
			t.Fatal(g.code, g.body)
		}
		codes.R = codes.R[1:]
		return b
	}

	// one long upload to the file drop, a quarter under each version
	film := bytes.Repeat([]byte("sixteen bytes..\n"), 256<<10)
	var up struct {
		ID     string
		Offset int
		Done   bool
	}
	mom := h.browser("198.51.100.7")
	mom.want(200, "POST", drop+"/upload-start", map[string]any{"name": "film.mkv", "size": len(film)}).into(t, &up)
	goOn := func(what string) {
		t.Helper()
		mom.want(200, "GET", drop+"/upload-state?u="+up.ID, nil).into(t, &up)
		from, to := up.Offset, up.Offset+len(film)/4
		if g := mom.send("PUT", fmt.Sprintf("%s/upload-part?u=%s&offset=%d", drop, up.ID, from), film[from:to]); g.code != 200 {
			t.Fatal(what, "half an upload:", g.code, g.body)
		} else if g.into(t, &up); up.Offset != to || up.Done != (to == len(film)) {
			t.Fatalf("%s half an upload: %+v", what, up)
		}
	}

	uploads := 0
	works := func(what string) {
		t.Helper()
		// strangers with links, under the name in them
		x := h.browser("198.51.100.7")
		if g := x.want(200, "GET", link+"/raw", nil); g.body != "the plan" {
			t.Fatal(what, "link:", g.body)
		}
		if g := x.want(401, "GET", locked, nil); strings.Contains(g.body, "2025") {
			t.Fatal(what, "a link with a password opens without it")
		}
		if g := x.want(303, "POST", locked+"/auth", url.Values{"password": {"sesame open"}}); g.h.Get("Set-Cookie") == "" {
			t.Fatal(what, "the password isn't taken")
		}
		if g := x.want(200, "GET", locked+"/raw?p=2025.txt", nil); g.body != "taxes" {
			t.Fatal(what, "locked link:", g.body)
		}
		if g := x.want(200, "GET", box, nil); !strings.Contains(g.body, "cat.txt") {
			t.Fatal(what, "shared folder:", g.body)
		}
		x.want(200, "GET", drop, nil)
		var form bytes.Buffer
		mw := multipart.NewWriter(&form)
		uploads++
		w, _ := mw.CreateFormFile("files", fmt.Sprintf("photo %d.txt", uploads))
		_, _ = io.WriteString(w, "from mom")
		mw.Close()
		if g := x.send("POST", drop+"/upload", form.Bytes(), "Content-Type", mw.FormDataContentType()); g.code != 200 {
			t.Fatal(what, "file drop:", g.code, g.body)
		}
		if got, _ := filepath.Glob(filepath.Join(r.dir, "data", "Drop", "*", "photo *.txt")); len(got) != uploads {
			t.Fatal(what, "file drop:", got)
		}
		goOn(what)
		x.want(404, "GET", shareURL+"/", nil)
		x.want(404, "GET", shareURL+"/api/state", nil)
		// the session from the first day, the two users, the token
		if g := ben.want(200, "GET", homeURL+"/api/ls?path=", nil); lsNames(t, g) != "DOCS,Drop,PHOTOS" {
			t.Fatal(what, g.body)
		}
		var all []Share
		if ben.want(200, "GET", homeURL+"/api/shares", nil).into(t, &all); len(all) != 4 {
			t.Fatal(what, len(all), "links")
		}
		twofa(homeURL).want(200, "GET", homeURL+"/api/search?q=plan", nil)
		if g := h.browser("192.168.5.9").login(homeURL, "anna").want(200, "GET", homeURL+"/api/ls?path=", nil); lsNames(t, g) != "PHOTOS" {
			t.Fatal(what, "anna sees", g.body)
		}
		script := h.browser("192.168.5.10")
		bearer := []string{"Authorization", "Bearer " + tok.Token}
		if g := script.send("GET", homeURL+"/api/raw?path=DOCS%2Fplan.txt", nil, bearer...); g.body != "the plan" {
			t.Fatal(what, "token:", g.code, g.body)
		}
		if g := script.send("POST", homeURL+"/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": "read_text_file", "arguments": map[string]any{"path": "DOCS/plan.txt"}}}, bearer...); g.code != 200 || !strings.Contains(g.body, "the plan") {
			t.Fatal(what, "MCP:", g.code, g.body)
		}
		// the phone, at home and away
		for _, base := range []string{homeURL, shareURL} {
			phone.base = base
			if c := phone.hello(); c != 200 {
				t.Fatal(what, "phone:", base, c)
			}
			if g := phone.do("GET", "/api/raw?path=DOCS%2Fplan.txt", nil, nil); g.status != 200 || string(g.body) != "the plan" {
				t.Fatalf("%s phone: %+v", what, g)
			}
		}
	}
	works("released version:")
	r.stop()

	// ---- the new image and the one new line ----
	serve := "BURROW_SERVE_CONNECT=" + netURL
	r.start(newer, serve)
	works("upgraded:")
	web := twofa(netURL)
	pc := h.pc("Office PC", false)
	id := web.addBySignin(netURL, pc)
	if g := web.want(200, "GET", netURL+"/api/peer/"+id+"/api/raw?path=Docs%2Fplan.txt", nil); g.body != "the plan of Office PC" {
		t.Fatal(g.body)
	}
	nas := web.devices(netURL).Devices[0].ID
	if code, body, _ := pc.req("GET", "/api/peer/"+nas+"/api/raw?path=DOCS%2Fplan.txt", nil); code != 200 || string(body) != "the plan" {
		t.Fatal(code, string(body))
	}
	var far struct{ Token string } // for folders on the PC only
	web.want(200, "POST", netURL+"/api/tokens", map[string]any{"name": "far", "scope": map[string]any{"tools": map[string]string{"list_directory": "on", "read_text_file": "on"}, "api": true, "none_here": true, "devices": map[string][]string{id: {"Docs"}}}}).into(t, &far)
	r.stop()

	// ---- back to the old image, which may not know the line ----
	r.start(older, serve)
	works("gone back:")
	if g := h.browser("198.51.100.7").send("GET", netURL+"/v1/config", nil); g.code != 404 && !strings.Contains(g.body, `"self_hosted":true`) { // unless it knows the line already
		t.Fatal(g.code, g.body)
	}
	x := h.browser("192.168.5.10")
	if g := x.send("GET", homeURL+"/api/raw?path=DOCS%2Fplan.txt", nil, "Authorization", "Bearer "+far.Token); g.code == 200 {
		t.Fatal("a token without folders on the NAS reads all of them in the old version")
	}
	if g := x.send("GET", homeURL+"/api/search?q=plan", nil, "Authorization", "Bearer "+far.Token); g.code == 200 && lsNames(t, g) != "" {
		t.Fatal("it finds", g.body)
	}
	r.stop()

	// ---- and forward again ----
	r.start(newer, serve)
	works("forward again:")
	if got, _ := filepath.Glob(filepath.Join(r.dir, "data", "Drop", "*", "film.mkv")); len(got) != 1 {
		t.Fatal("the film:", got)
	} else if b, _ := os.ReadFile(got[0]); !bytes.Equal(b, film) {
		t.Fatal("the film is damaged")
	}
	if err := soon(func() error {
		if g := web.send("GET", netURL+"/api/peer/"+id+"/api/ls?path=", nil); g.code != 200 {
			return fmt.Errorf("%d %s", g.code, g.body)
		}
		_, err := lists(pc.n.a.acct, nas)
		return err
	}); err != nil {
		t.Fatal("the PC isn't back:", err)
	}
}
