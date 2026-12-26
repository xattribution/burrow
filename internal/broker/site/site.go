// Package site holds the public pages and the Connect server's own pages: the
// templates, the data they take, and the headers they are served with.
package site

import (
	"bytes"
	"embed"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"path"
	"slices"
	"strings"
	text "text/template"
	"time"

	"burrow/internal/look"
	"burrow/internal/product"
)

//go:embed *.html *.css *.js *.svg *.tmpl
var files embed.FS

// Site is what every page knows. Change the product's name, price or downloads here
// and nowhere else.
type Site struct {
	Name          string // the product; may change for trademark reasons
	Origin        string // "https://connect.example.com", no slash at the end
	LinksDomain   string // share hostnames are <random>.<LinksDomain>
	SelfHosted    bool   // no price and no sales copy
	Passwords     bool   // people can sign in with a username and password kept on this server
	OnlyPasswords bool   // and in no other way
	Hosted        bool   // part of a NAS's own web page: no account page and no legal pages here
	Operator      string // who runs the service, as a legal name
	Contact       string // an email address people can write to
	LegalDate     string // "January 5, 2027": when the legal pages last changed
	SourceURL     string
	Image         string // container image, with tag
	Price         Price
	Downloads     []Download
}

type Price struct {
	Monthly, Yearly string // as shown: "$4.99"
	TrialDays       int
	RelayGB         int // a month through the server; 0 says nothing about a limit
	RelaySlowMbit   int // speed after that; 0 means it stops until the next month
}

// Download with no URL shows as not available yet.
type Download struct {
	Platform string // windows, mac, linux, android, nas, iphone
	Version  string
	URL      string
	Size     string // "24 MB"
	SHA256   string
}

type Provider struct{ ID, URL string } // ID: google or apple

type SignIn struct {
	Site
	DeviceKind string // "" when signing in on the web
	Providers  []Provider
	Password   string // where the username and password go; "" when the server takes none
	Setup      string // the page for the first login, while there is none
	Others     string // the page with the other ways, when only the fields are shown
	CSRF       string
	Username   string // what was typed, after an error
	Error      string
}

// Setup makes a login, with the setup key or an invitation.
type Setup struct {
	Site
	DeviceKind    string
	First         bool // nobody has a login yet
	CSRF          string
	Action        string
	Key, Username string // what was typed, after an error about something else
	Error         string
	Field         string // what the error is about: key, username or password
}

// Reset sets a new password. It asks for the key first, then shows whose password it is.
type Reset struct {
	Site
	CSRF          string
	Key, Username string // "" until the key was right
	Error         string
}

type Consent struct {
	Site
	DeviceKind string
	Email      string
	CSRF       string
	Action     string
	Add        bool         // it is on the person's list right after
	Runs       bool         // the person runs this server
	Again      string       // signs in as someone else first; "" leaves the link out
	Cancel     template.URL // may open the app, so it must come from the server, not the visitor
}

type Device struct {
	Site
	CSRF   string
	Action string // "" posts to /device
	Code   string // what was typed, after an error
	Error  string
}

type Link struct {
	Label string
	URL   template.URL
}

type Message struct {
	Site
	Title  string
	Body   string
	Action *Link
}

type Plan struct {
	State string // trial, active, past_due, ended, self_hosted
	Until time.Time
}

type AccountDevice struct {
	Kind     string
	Online   bool
	LastSeen time.Time
}

type Account struct {
	Site
	Email, Provider string // Email is the username for someone who signs in with one
	Username        string // "" without a login
	Plan            Plan
	RelayUsed       int64 // bytes this month
	RelayLimit      int64 // 0: no limit
	Devices         []AccountDevice
	CSRF            string
	Billing         bool // Stripe is set up
	Customer        bool // has a billing record to manage
	Recent          bool // signed in within 10 minutes, so may delete the account
	ReauthURL       string
	Notice          string // "Your plan is active." after coming back from billing
	Error           string
}

// Default is the hosted service's proposed setup. See README.md for what is decided.
func Default() Site {
	return Site{
		Name:      product.Name,
		Image:     "ghcr.io/xattribution/netspline:latest",
		Price:     Price{Monthly: "$4.99", Yearly: "$39", TrialDays: 30},
		Downloads: downloads(),
	}
}

func downloads() []Download {
	var d []Download
	for _, a := range product.Apps {
		x := Download{Platform: a.Platform, URL: a.URL, Size: a.Size, SHA256: a.SHA256}
		if a.URL != "" {
			x.Version = product.Version
		}
		d = append(d, x)
	}
	return append(d, Download{Platform: "nas"}, Download{Platform: "iphone"})
}

// Missing lists what the hosted service must have before it opens to the public.
func (s Site) Missing() []string {
	if s.SelfHosted {
		return nil
	}
	var out []string
	for _, f := range []struct{ v, what string }{
		{s.Operator, "the legal name of whoever runs the service"},
		{s.Contact, "a contact email address"},
		{s.LegalDate, "the date of the privacy and terms pages"},
	} {
		if f.v == "" {
			out = append(out, f.what)
		}
	}
	return out
}

func kindName(kind string) string {
	switch kind {
	case "windows":
		return "Windows PC"
	case "mac":
		return "Mac"
	case "linux":
		return "Linux computer"
	case "android", "phone":
		return "Android phone"
	case "iphone", "ios":
		return "iPhone or iPad"
	case "nas":
		return "NAS or server"
	}
	return "device"
}

func size(n int64) string {
	switch {
	case n >= 1_000_000_000:
		return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(n)/1e9), ".0") + " GB"
	case n >= 1_000_000:
		return fmt.Sprintf("%d MB", n/1_000_000)
	case n > 0:
		return "less than 1 MB"
	}
	return "0 GB"
}

var funcs = template.FuncMap{
	"kind": kindName,
	"size": size,
	"date": func(t time.Time) string { return t.UTC().Format("January 2, 2006") },
	"iso":  func(t time.Time) string { return t.UTC().Format(time.RFC3339) },
	"percent": func(used, limit int64) int64 {
		if limit <= 0 {
			return 0
		}
		return min(used*100/limit, 100)
	},
	"platform": func(p string) string {
		return map[string]string{"windows": "Windows", "mac": "Mac", "linux": "Linux",
			"android": "Android", "nas": "NAS or server", "iphone": "iPhone"}[p]
	},
	"provider": func(p string) string {
		return map[string]string{"google": "Google", "apple": "Apple", "password": "a password"}[p]
	},
	"dict": func(kv ...any) map[string]any {
		m := map[string]any{}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	},
}

var (
	pages = template.Must(template.New("").Funcs(funcs).Option("missingkey=error").ParseFS(files, "*.html"))
	llms  = text.Must(text.ParseFS(files, "llms.txt.tmpl"))
)

// csp allows this server's own files and nothing else. form-action also governs
// where a POST may redirect to, hence the two exceptions.
func csp(page string) string {
	form := "'self'"
	switch page {
	case "consent.html":
		form += " http://127.0.0.1:* burrow: " + product.ID + ":" // back to the app that asked
	case "account.html":
		form += " https://checkout.stripe.com https://billing.stripe.com"
	}
	return "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; font-src 'self'; " +
		"base-uri 'none'; frame-ancestors 'none'; form-action " + form
}

func headers(w http.ResponseWriter, page string) {
	h := w.Header()
	h.Set("Content-Security-Policy", csp(page))
	h.Set("Link", "</site/"+look.Main+">; rel=preload; as=font; type=\"font/woff2\"; crossorigin")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	switch page {
	case "landing.html", "link.html", "privacy.html", "terms.html", "security.html", "llms.txt":
		h.Set("Cache-Control", "public, max-age=300")
	default:
		h.Set("Cache-Control", "no-store")
	}
}

// Render writes one page. The page is built in full first, so a mistake in the data
// never sends half of one.
func Render(w http.ResponseWriter, status int, page string, data any) error {
	var b bytes.Buffer
	if err := pages.ExecuteTemplate(&b, page, data); err != nil {
		http.Error(w, "This page couldn't be shown. Try again in a minute.", http.StatusInternalServerError)
		return err
	}
	headers(w, page)
	if status >= 400 {
		w.Header().Set("Cache-Control", "no-store")
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, err := w.Write(b.Bytes())
	return err
}

// RenderLLMs writes /llms.txt, the instructions for AI agents.
func RenderLLMs(w http.ResponseWriter, s Site) error {
	var b bytes.Buffer
	if err := llms.Execute(&b, s); err != nil {
		http.Error(w, "This page couldn't be shown. Try again in a minute.", http.StatusInternalServerError)
		return err
	}
	headers(w, "llms.txt")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, err := w.Write(b.Bytes())
	return err
}

// Static serves /site/<file>: styles, scripts and the icon. Templates are not served.
func Static() http.Handler {
	types := map[string]string{".css": "text/css; charset=utf-8", ".js": "text/javascript; charset=utf-8", ".svg": "image/svg+xml"}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/site/")
		if look.Font(w, name) {
			return
		}
		ct, ok := types[path.Ext(name)]
		b, err := fs.ReadFile(files, name)
		if name == "site.css" {
			b = append(slices.Clone(look.CSS), b...)
		}
		if !ok || err != nil {
			http.NotFound(w, r)
			return
		}
		h := w.Header()
		h.Set("Content-Type", ct)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "public, max-age=3600")
		http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(b))
	})
}
