package site

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

func sample() Site {
	s := Default()
	s.Name = "Testname"
	s.Origin, s.LinksDomain = "https://connect.example.com", "links.example.net"
	s.Operator, s.Contact, s.LegalDate = "Example LLC", "help@example.com", "January 5, 2027"
	return s
}

// every page, in every state that changes its layout
func cases() map[string]struct {
	page string
	data any
} {
	type c = struct {
		page string
		data any
	}
	s, own := sample(), sample()
	own.SelfHosted = true
	full := sample()
	full.Downloads[0].URL, full.Downloads[0].Version = "https://example.com/setup.exe", "2.0.0"
	full.Price.RelayGB, full.Price.RelaySlowMbit, full.SourceURL = 100, 5, "https://example.com/src"
	when := time.Date(2027, 1, 20, 0, 0, 0, 0, time.UTC)
	acct := func(state string, recent bool) Account {
		return Account{Site: s, Email: "a@example.com", Provider: "apple", Plan: Plan{State: state, Until: when}, CSRF: "tok", Billing: true,
			Customer: state != "trial", Recent: recent, ReauthURL: "/signin?again=1", RelayUsed: 5e9, RelayLimit: 1e11,
			Devices: []AccountDevice{{Kind: "nas", Online: true}, {Kind: "mac", LastSeen: when}, {Kind: "android"}}}
	}
	out := map[string]c{
		"landing": {"landing.html", s}, "landing full": {"landing.html", full}, "landing own": {"landing.html", own},
		"signin":      {"signin.html", SignIn{Site: s, DeviceKind: "windows", Providers: []Provider{{"google", "/a"}, {"apple", "/b"}}}},
		"signin none": {"signin.html", SignIn{Site: s, Error: "Google didn't answer."}},
		"consent":     {"consent.html", Consent{Site: s, DeviceKind: "mac", Email: "a@example.com", CSRF: "tok", Action: "/signin/confirm", Cancel: "burrow://signin?error=canceled"}},
		"device":      {"device.html", Device{Site: s, CSRF: "tok", Code: `"><script>`, Error: "That code isn't right."}},
		"link":        {"link.html", s},
		"message":     {"message.html", Message{Site: s, Title: "Done", Body: "Body", Action: &Link{"Close", "/account"}}},
		"own privacy": {"privacy.html", own}, "own terms": {"terms.html", own},
		"privacy": {"privacy.html", s}, "terms": {"terms.html", s}, "security": {"security.html", s},
	}
	for _, st := range []string{"trial", "active", "past_due", "ended", "self_hosted"} {
		out["account "+st] = c{"account.html", acct(st, st == "active")}
	}
	return out
}

func render(t *testing.T, page string, data any) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	if err := Render(w, 200, page, data); err != nil {
		t.Fatal(err)
	}
	return w
}

func TestPages(t *testing.T) {
	// The CSP blocks inline styles and scripts, so any that slip in would silently do nothing.
	inline := regexp.MustCompile(`<style|\sstyle=|\son[a-z]+=|<script(?:>| [^>]*>[^<])|javascript:`)
	outside := regexp.MustCompile(`(?:src|<link[^>]*href)="(?:https?:)?//`)
	ref := regexp.MustCompile(`(?:src|href)="/site/([^"]+)"`)
	anchor := regexp.MustCompile(`href="#([^"]+)"`)
	for name, c := range cases() {
		t.Run(name, func(t *testing.T) {
			b := render(t, c.page, c.data).Body.String()
			if m := inline.FindString(b); m != "" {
				t.Errorf("inline style or script: %q", m)
			}
			if m := outside.FindString(b); m != "" {
				t.Errorf("loads something from elsewhere: %q", m)
			}
			for _, bad := range []string{"ZgotmplZ", "<no value>", "Burrow", "%!"} {
				if strings.Contains(b, bad) {
					t.Errorf("page contains %q", bad)
				}
			}
			for _, m := range ref.FindAllStringSubmatch(b, -1) {
				if _, err := files.ReadFile(m[1]); err != nil {
					t.Errorf("missing file %s", m[1])
				}
			}
			for _, m := range anchor.FindAllStringSubmatch(b, -1) {
				if !strings.Contains(b, `id="`+m[1]+`"`) {
					t.Errorf("link to #%s goes nowhere", m[1])
				}
			}
			if n := strings.Count(b, "<h1"); n != 1 {
				t.Errorf("%d h1", n)
			}
		})
	}
}

func TestConsentCanReturnToTheApp(t *testing.T) {
	c := cases()["consent"]
	w := render(t, c.page, c.data)
	if !strings.Contains(w.Body.String(), `href="burrow://signin?error=canceled"`) {
		t.Error("the cancel link was blanked")
	}
	d := c.data.(Consent)
	d.Cancel = "netspline://signin?error=canceled"
	if !strings.Contains(render(t, c.page, d).Body.String(), `href="netspline://signin?error=canceled"`) {
		t.Error("the cancel link was blanked")
	}
	csp := w.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "http://127.0.0.1:* burrow: netspline:") || !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Errorf("csp %q", csp)
	}
	if strings.Contains(csp, "unsafe") || w.Header().Get("Cache-Control") != "no-store" {
		t.Error("consent must not be cached or allow inline code")
	}
}

func TestDeleteNeedsRecentSignIn(t *testing.T) {
	old, recent := cases()["account trial"], cases()["account active"]
	if strings.Contains(render(t, old.page, old.data).Body.String(), "/account/delete") {
		t.Error("delete form shown without a recent sign-in")
	}
	if !strings.Contains(render(t, recent.page, recent.data).Body.String(), `action="/account/delete"`) {
		t.Error("no delete form")
	}
}

func TestBadDataSendsNoHalfPage(t *testing.T) {
	w := httptest.NewRecorder()
	if err := Render(w, 200, "account.html", sample()); err == nil {
		t.Error("no error for the wrong data")
	}
	if w.Code != 500 || strings.Contains(w.Body.String(), "<html") {
		t.Errorf("%d %q", w.Code, w.Body.String())
	}
}

func TestLLMs(t *testing.T) {
	w := httptest.NewRecorder()
	if err := RenderLLMs(w, sample()); err != nil {
		t.Fatal(err)
	}
	b := w.Body.String()
	for _, want := range []string{"BURROW_JOIN", "deploy/connect/README.md", Default().Image, "https://connect.example.com/v1/config"} {
		if !strings.Contains(b, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(b, "&#") || strings.Contains(b, "<no value>") || strings.Contains(b, "Burrow ") {
		t.Error("escaped, missing or fixed text")
	}
}

func TestStatic(t *testing.T) {
	for p, want := range map[string]int{"site.css": 200, "tokens.css": 200, "link.js": 200, "favicon.svg": 200,
		"landing.html": 404, "llms.txt.tmpl": 404, "site.go": 404, "../site.go": 404, "": 404} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/", nil)
		r.URL.Path = "/site/" + p
		Static().ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("%s: %d, want %d", p, w.Code, want)
		}
		if w.Code == http.StatusOK && w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: no nosniff", p)
		}
	}
}

func TestTokensMatchTheApp(t *testing.T) {
	app, err := os.ReadFile("../../../web/app/tokens.css")
	if err != nil {
		t.Fatal(err)
	}
	ours, _ := files.ReadFile("tokens.css")
	if !bytes.Equal(app, ours) {
		t.Error("tokens.css differs from web/app/tokens.css; copy it over")
	}
}

func TestMissing(t *testing.T) {
	if len(Default().Missing()) != 3 || len(sample().Missing()) != 0 {
		t.Error("Missing doesn't list what's missing")
	}
}
