package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"burrow/internal/broker"
	"burrow/internal/broker/site"
)

const (
	defaultAddr = ":47833"          // HTTPS; publish it as 443
	devAddr     = "127.0.0.1:47834" // plain HTTP on this machine only
	defaultSTUN = ":3478"           // UDP; helps two computers connect directly
)

type settings struct {
	broker.Config
	addr, httpAddr     string
	stunAddr           string
	data               string
	cert, key          string
	acmeEmail, acmeDir string
}

func dbPath(env func(string) string) string {
	d := env("BURROW_CONNECT_DATA")
	if d == "" {
		d = "/data"
	}
	return filepath.Join(d, "connect.db")
}

// load reads the environment. Every problem is reported at once, so setting up
// doesn't take one restart per mistake.
func load(env func(string) string) (*settings, error) {
	var bad []string
	get := func(k string) string { return strings.TrimSpace(env("BURROW_CONNECT_" + k)) }
	// a secret may come from a file instead, as Docker secrets do
	secret := func(k string) string {
		v, f := get(k), get(k+"_FILE")
		if f == "" {
			return v
		}
		if v != "" {
			bad = append(bad, fmt.Sprintf("set BURROW_CONNECT_%s or BURROW_CONNECT_%s_FILE, not both", k, k))
		}
		b, err := os.ReadFile(f)
		if err != nil {
			bad = append(bad, fmt.Sprintf("BURROW_CONNECT_%s_FILE: %v", k, err))
		}
		return strings.TrimSpace(string(b))
	}
	num := func(k string, def float64) float64 {
		v := get(k)
		if v == "" {
			return def
		}
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || !(f >= 0 && f <= 1e6) {
			bad = append(bad, fmt.Sprintf("BURROW_CONNECT_%s must be a number, not %q", k, v))
		}
		return f
	}
	group := func(what string, vals map[string]string) bool {
		var missing []string
		n := 0
		for k, v := range vals {
			if v == "" {
				missing = append(missing, "BURROW_CONNECT_"+k)
			} else {
				n++
			}
		}
		if n > 0 && len(missing) > 0 {
			bad = append(bad, fmt.Sprintf("%s also needs %s", what, strings.Join(missing, ", ")))
		}
		return n > 0 && len(missing) == 0
	}

	s := &settings{
		addr: get("ADDR"), httpAddr: get("HTTP_ADDR"), cert: get("TLS_CERT"), key: get("TLS_KEY"),
		acmeEmail: get("ACME_EMAIL"), acmeDir: get("ACME_DIRECTORY"),
	}
	s.DBPath = dbPath(env)
	s.data = filepath.Dir(s.DBPath)
	s.Version = version
	s.URL = strings.TrimRight(get("URL"), "/")
	s.LinksDomain = get("LINKS_DOMAIN")
	s.Programs = get("PROGRAMS")
	for _, r := range strings.FieldsFunc(get("RELAYS"), func(c rune) bool { return c == ',' || c == ' ' }) {
		if u, err := url.Parse(r); err != nil || u.Scheme != "https" || u.Host == "" {
			bad = append(bad, "BURROW_CONNECT_RELAYS must be https addresses, separated by commas")
			break
		}
		s.Relays = append(s.Relays, r)
	}
	if s.stunAddr = get("STUN_ADDR"); s.stunAddr == "" {
		s.stunAddr = defaultSTUN
	}
	s.STUN = strings.FieldsFunc(get("STUN"), func(c rune) bool { return c == ',' || c == ' ' })
	for _, x := range s.STUN {
		if _, _, err := net.SplitHostPort(x); err != nil {
			bad = append(bad, "BURROW_CONNECT_STUN must be host:port, separated by commas")
			break
		}
	}
	switch v := get("DEV"); v {
	case "", "0":
	case "1":
		s.Dev = true
	default:
		bad = append(bad, "BURROW_CONNECT_DEV is 1 or empty")
	}

	if s.Dev {
		if s.addr == "" && s.httpAddr == "" {
			s.httpAddr = devAddr
		}
		if s.URL == "" {
			s.URL = "http://" + s.httpAddr
		}
	} else if s.addr == "" && s.httpAddr == "" {
		s.addr = defaultAddr
	}
	if s.URL == "" {
		bad = append(bad, "set BURROW_CONNECT_URL to the public address, like https://connect.example.com")
	}
	group("your own certificate", map[string]string{"TLS_CERT": s.cert, "TLS_KEY": s.key})
	if s.LinksDomain != "" && s.addr == "" && !s.Dev {
		bad = append(bad, "share links need this server's own TLS port: set BURROW_CONNECT_ADDR, or leave BURROW_CONNECT_LINKS_DOMAIN empty. An HTTP proxy can't pass them on")
	}
	if u, err := url.Parse(s.URL); err == nil && s.addr != "" && s.cert == "" && u.Port() != "" && u.Port() != "443" {
		bad = append(bad, "Let's Encrypt only checks port 443. Leave the port out of BURROW_CONNECT_URL, or give a certificate with BURROW_CONNECT_TLS_CERT and BURROW_CONNECT_TLS_KEY")
	}

	google := map[string]string{"GOOGLE_CLIENT_ID": get("GOOGLE_CLIENT_ID"), "GOOGLE_CLIENT_SECRET": secret("GOOGLE_CLIENT_SECRET")}
	if group("Google sign-in", google) {
		s.Providers = append(s.Providers, broker.Google(google["GOOGLE_CLIENT_ID"], google["GOOGLE_CLIENT_SECRET"]))
	}
	apple := map[string]string{"APPLE_SERVICES_ID": get("APPLE_SERVICES_ID"), "APPLE_TEAM_ID": get("APPLE_TEAM_ID"), "APPLE_KEY_ID": get("APPLE_KEY_ID"), "APPLE_KEY_FILE": get("APPLE_KEY_FILE")}
	if group("Apple sign-in", apple) {
		b, err := os.ReadFile(apple["APPLE_KEY_FILE"])
		if err == nil {
			key, kerr := broker.ParseAppleKey(b)
			if err = kerr; err == nil {
				s.Providers = append(s.Providers, broker.Apple(apple["APPLE_SERVICES_ID"], apple["APPLE_TEAM_ID"], apple["APPLE_KEY_ID"], key))
			}
		}
		if err != nil {
			bad = append(bad, "BURROW_CONNECT_APPLE_KEY_FILE: "+err.Error())
		}
	}
	stripe := map[string]string{"STRIPE_KEY": secret("STRIPE_KEY"), "STRIPE_WEBHOOK_SECRET": secret("STRIPE_WEBHOOK_SECRET"), "STRIPE_PRICE_MONTHLY": get("STRIPE_PRICE_MONTHLY"), "STRIPE_PRICE_YEARLY": get("STRIPE_PRICE_YEARLY")}
	relayGB := 0.0
	if group("Stripe", stripe) {
		s.Stripe = &broker.Stripe{Key: stripe["STRIPE_KEY"], WebhookSecret: stripe["STRIPE_WEBHOOK_SECRET"], PriceMonthly: stripe["STRIPE_PRICE_MONTHLY"], PriceYearly: stripe["STRIPE_PRICE_YEARLY"], Tax: get("STRIPE_TAX") == "1"}
		relayGB = 100
	}
	switch v := get("PASSWORDS"); v {
	case "": // what a server for one household needs, and nothing to set up elsewhere
		s.Passwords = len(s.Providers) == 0 && !s.Dev && s.Stripe == nil
	case "0":
	case "1":
		if s.Passwords = true; s.Stripe != nil {
			bad = append(bad, "a server with payments doesn't take passwords: leave BURROW_CONNECT_PASSWORDS empty, or remove the BURROW_CONNECT_STRIPE_ settings")
		}
	default:
		bad = append(bad, "BURROW_CONNECT_PASSWORDS is 1, 0 or empty")
	}
	s.Limits = broker.DefaultLimits()
	s.Limits.MonthlyRelay = int64(num("RELAY_GB", relayGB) * 1e9)
	s.Limits.SlowRate = int64(num("RELAY_SLOW_MBIT", 5) * 1e6 / 8)
	if s.Limits.MonthlyRelay > 0 && s.Limits.SlowRate < 10_000 {
		bad = append(bad, "BURROW_CONNECT_RELAY_SLOW_MBIT is too low to be usable")
	}
	for _, p := range strings.FieldsFunc(get("TRUSTED_PROXIES"), func(r rune) bool { return r == ',' || r == ' ' }) {
		n, err := netip.ParsePrefix(p)
		if a, aerr := netip.ParseAddr(p); aerr == nil {
			n, err = netip.PrefixFrom(a, a.BitLen()), nil
		}
		if err != nil {
			bad = append(bad, fmt.Sprintf("BURROW_CONNECT_TRUSTED_PROXIES: %q isn't an address or network", p))
			continue
		}
		s.Proxies = append(s.Proxies, n)
	}

	s.Site = site.Default()
	for k, f := range map[string]*string{
		"NAME": &s.Site.Name, "OPERATOR": &s.Site.Operator, "CONTACT": &s.Site.Contact, "LEGAL_DATE": &s.Site.LegalDate,
		"SOURCE_URL": &s.Site.SourceURL, "IMAGE": &s.Site.Image, "PRICE_MONTHLY_TEXT": &s.Site.Price.Monthly, "PRICE_YEARLY_TEXT": &s.Site.Price.Yearly,
	} {
		if v := get(k); v != "" {
			*f = v
		}
	}
	if f := get("DOWNLOADS_FILE"); f != "" {
		var d []site.Download
		b, err := os.ReadFile(f)
		if err == nil {
			err = json.Unmarshal(b, &d)
		}
		if err != nil {
			bad = append(bad, "BURROW_CONNECT_DOWNLOADS_FILE: "+err.Error())
		} else {
			s.Site.Downloads = d
		}
	}
	if len(s.Providers) == 0 && !s.Dev && !s.Passwords && len(bad) == 0 {
		if s.Stripe != nil {
			bad = append(bad, "a server with payments needs Google or Apple to sign in")
		} else {
			bad = append(bad, "set up at least one way to sign in: Google or Apple, or leave BURROW_CONNECT_PASSWORDS empty for usernames and passwords")
		}
	}
	if len(bad) > 0 {
		return nil, errors.New("the settings need work:\n  - " + strings.Join(bad, "\n  - "))
	}
	if err := s.Config.Validate(); err != nil {
		return nil, err
	}
	return s, nil
}

// ways says how people sign in here.
func (s *settings) ways() string {
	var out []string
	if s.Passwords {
		out = append(out, "username and password")
	}
	for _, p := range s.Providers {
		out = append(out, map[string]string{"google": "Google", "apple": "Apple"}[p.ID])
	}
	if s.Dev {
		out = append(out, "developer sign-in")
	}
	return "ways to sign in: " + strings.Join(out, ", ")
}

// notes is what the owner should know but can start without.
func (s *settings) notes() []string {
	var out []string
	if s.Dev {
		out = append(out, "developer sign-in is on: anyone on this machine can sign in as anyone")
	}
	if len(s.STUN) == 0 && s.stunAddr == "off" {
		out = append(out, "direct connections for people who send files are off: BURROW_CONNECT_STUN_ADDR")
	}
	if s.LinksDomain == "" {
		out = append(out, "share links are off: BURROW_CONNECT_LINKS_DOMAIN isn't set")
	}
	if s.Stripe == nil {
		out = append(out, "no Stripe keys, so no plans and no payments: every account is free on this server")
		return out
	}
	for _, m := range s.Site.Missing() {
		out = append(out, "before opening to the public, set "+m)
	}
	return out
}
