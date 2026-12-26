// Package broker is the Connect server: sign-in, storage for the signed
// device list, presence, the relay between a person's own devices, share
// hostnames and billing. docs/CONNECT.md has the contract.
//
// It is never trusted with the contents of anything. Device lists are signed by the
// devices, relayed requests are encrypted between devices, and visitors of a share
// hostname do TLS with the device itself. What the server does decide is who may
// use it, so the checks here are about that.
package broker

import (
	"crypto/ecdsa"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"burrow/internal/broker/site"
)

// Config is everything the server needs. New fills in defaults for zero values.
type Config struct {
	URL         string          // public address, e.g. https://connect.example.com
	Hosts       []string        // more Host values to accept in signed requests, besides URL's
	HostsNow    func() []string // and those that come and go. A page asked for there stays there
	LinksDomain string          // share hostnames are <random>.<LinksDomain>; "" turns them off
	DBPath      string
	Relays      []string        // iroh relays that help devices find a direct path; none: same network or /r/
	STUN        []string        // host:port of STUN servers for direct connections, usually this one's (ServeSTUN)
	STUNNow     func() []string // instead of STUN, where it can change while the server runs
	Version     string

	Providers []Provider
	Passwords bool // usernames and passwords kept here, for a server of one's own
	Dev       bool // a sign-in without a password, for tests and local work. Loopback only

	// Instead of all of the above, for a server inside a program that has users. host.go
	People    People
	LoginPage string          // where to send a browser nobody is signed in to; gets ?next=<path>
	ApproveAt string          // told to a new device: where the owner can approve it
	Ways      func() []string // the providers its login page has, for /v1/config; nil: none
	// CarriesLinks: share links at the server's own address can lead to other devices, whose
	// files then pass through here in the clear. Only for people's own server.
	CarriesLinks bool

	Stripe *Stripe // nil: self-hosted, no plans and no limits by plan

	Quiet time.Duration // how long no listed device may have been around before a sign-in alone can start the list over
	Trial time.Duration
	Grace time.Duration // how long a failed payment changes nothing

	Limits  Limits
	Proxies []netip.Prefix // reverse proxies whose X-Forwarded-For is believed

	Programs string // the folder with the programs for people who send files; "" offers none

	Site   site.Site    // what the pages say; Name, Price, Downloads…
	Client *http.Client // for calls to the sign-in providers and Stripe
	Logf   func(string, ...any)
	Now    func() time.Time // for tests

	PasswordCost int // of bcrypt; 0 is 12. Lower only in tests
}

// Limits protect the server and, on a paid one, its traffic bill.
type Limits struct {
	MonthlyRelay int64 // bytes per account and month at full speed; 0 is no limit
	SlowRate     int64 // bytes a second per account after that

	IPRate, IPBurst             float64 // requests a second per address
	SigninRate, SigninBurst     float64 // sign-in steps and typed codes per address
	DeviceRate, DeviceBurst     float64 // signed API calls per device
	RelayRate, RelayBurst       float64 // relayed requests per device
	PasswordRate, PasswordBurst float64 // wrong passwords and keys per address
	NameRate, NameBurst         float64 // wrong passwords per username, from everywhere
	HashRate, HashBurst         float64 // passwords per address, right or wrong: each takes a third of a second to check
	JoinsPerHour                float64 // approval requests per device
	RosterPerMinute             float64 // device list changes per account

	APIStreams     int // open relayed requests per receiving device
	LinkStreams    int // open visitor connections per device
	AccountStreams int // both kinds, per account
	VisitorConns   int // open connections to share hostnames per address
	Conns          int // open connections in all
	AddressConns   int // open connections per address, of any kind
	RosterBytes    int64
}

// DefaultLimits suit a small server. MonthlyRelay is only set for one with plans.
func DefaultLimits() Limits {
	return Limits{
		SlowRate: 5_000_000 / 8,
		IPRate:   20, IPBurst: 300,
		SigninRate: 0.25, SigninBurst: 40,
		DeviceRate: 10, DeviceBurst: 200,
		RelayRate: 100, RelayBurst: 1000,
		PasswordRate: 1. / 30, PasswordBurst: 10,
		NameRate: 1. / 10, NameBurst: 30,
		HashRate: 1. / 6, HashBurst: 20,
		JoinsPerHour: 20, RosterPerMinute: 30,
		APIStreams: 64, LinkStreams: 128, AccountStreams: 512,
		VisitorConns: 64, Conns: 20000, AddressConns: 512,
		RosterBytes: 32 << 20,
	}
}

// Provider is an OpenID Connect provider with pinned endpoints.
type Provider struct {
	ID           string   // google, apple
	Issuer       string   // identities are stored under this
	Issuers      []string // other spellings of iss to accept
	AuthURL      string
	TokenURL     string
	JWKSURL      string
	ClientID     string
	ClientSecret string
	Scope        string
	Algs         []string // signature algorithms to accept
	PKCE         bool     // Apple doesn't document it, so it is left out there
	FormPost     bool     // the answer comes as a cross-site POST (Apple, when asking for the email)

	// Apple's client secret is a short-lived token signed with this key.
	AppleTeam, AppleKeyID string
	AppleKey              *ecdsa.PrivateKey
}

func Google(clientID, secret string) Provider {
	return Provider{
		ID: "google", Issuer: "https://accounts.google.com", Issuers: []string{"accounts.google.com"},
		AuthURL:  "https://accounts.google.com/o/oauth2/v2/auth",
		TokenURL: "https://oauth2.googleapis.com/token",
		JWKSURL:  "https://www.googleapis.com/oauth2/v3/certs",
		ClientID: clientID, ClientSecret: secret, Scope: "openid email", Algs: []string{"RS256"}, PKCE: true,
	}
}

func Apple(servicesID, team, keyID string, key *ecdsa.PrivateKey) Provider {
	return Provider{
		ID: "apple", Issuer: "https://appleid.apple.com",
		AuthURL:  "https://appleid.apple.com/auth/authorize",
		TokenURL: "https://appleid.apple.com/auth/token",
		JWKSURL:  "https://appleid.apple.com/auth/keys",
		ClientID: servicesID, Scope: "openid email", Algs: []string{"RS256", "ES256"}, FormPost: true,
		AppleTeam: team, AppleKeyID: keyID, AppleKey: key,
	}
}

// Validate reports what is wrong with a Config, without starting anything.
func (c Config) Validate() error {
	if c.Stripe != nil { // check fills in defaults, which shouldn't reach the caller's
		st := *c.Stripe
		c.Stripe = &st
	}
	_, err := c.check()
	return err
}

func (c *Config) check() (*url.URL, error) {
	c.URL = strings.TrimRight(c.URL, "/")
	u, err := url.Parse(c.URL)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.Path != "" || u.RawQuery != "" {
		return nil, fmt.Errorf("the public address must look like https://connect.example.com, not %q", c.URL)
	}
	if u.Host != strings.ToLower(u.Host) {
		return nil, errors.New("write the public address in lower case")
	}
	if u.Scheme == "http" && !loopbackName(u.Hostname()) {
		return nil, errors.New("the public address must start with https://. Plain http only works on 127.0.0.1")
	}
	if c.Dev && !loopbackName(u.Hostname()) {
		return nil, errors.New("the developer sign-in has no password, so it only runs with a public address on 127.0.0.1")
	}
	if c.People != nil {
		if len(c.Providers) > 0 || c.Dev || c.Passwords || c.Stripe != nil {
			return nil, errors.New("a server that uses another program's users has no other way to sign in and no payments")
		}
		if c.LoginPage == "" {
			c.LoginPage = "/"
		}
	} else if len(c.Providers) == 0 && !c.Dev && !c.Passwords {
		return nil, errors.New("set up at least one way to sign in: a username and password, Google or Apple")
	}
	if c.CarriesLinks && c.People == nil {
		return nil, errors.New("only a server that runs on someone's own NAS can carry links to other devices: it sees the files in them")
	}
	if c.Passwords && c.Stripe != nil {
		return nil, errors.New("a server with payments doesn't take passwords. Use Google or Apple to sign in")
	}
	c.LinksDomain = strings.ToLower(strings.Trim(c.LinksDomain, "."))
	if c.LinksDomain != "" && (u.Hostname() == c.LinksDomain || strings.HasSuffix(u.Hostname(), "."+c.LinksDomain)) {
		return nil, errors.New("the share links domain must not contain the server's own address: a page someone shares could then act on the server's cookies")
	}
	for _, p := range c.Providers {
		if p.ClientID == "" || p.Issuer == "" || p.AuthURL == "" || p.TokenURL == "" || p.JWKSURL == "" || len(p.Algs) == 0 {
			return nil, fmt.Errorf("sign-in with %q isn't fully set up", p.ID)
		}
		if p.ClientSecret == "" && p.AppleKey == nil {
			return nil, fmt.Errorf("sign-in with %q has no secret", p.ID)
		}
	}
	if c.Stripe != nil {
		if err := c.Stripe.check(); err != nil {
			return nil, err
		}
	}
	if c.Quiet == 0 {
		c.Quiet = 24 * time.Hour
	}
	if c.Trial == 0 {
		c.Trial = 30 * 24 * time.Hour
	}
	if c.Grace == 0 {
		c.Grace = 7 * 24 * time.Hour
	}
	d := DefaultLimits()
	for _, f := range []struct{ v, def *float64 }{
		{&c.Limits.IPRate, &d.IPRate}, {&c.Limits.IPBurst, &d.IPBurst},
		{&c.Limits.SigninRate, &d.SigninRate}, {&c.Limits.SigninBurst, &d.SigninBurst},
		{&c.Limits.DeviceRate, &d.DeviceRate}, {&c.Limits.DeviceBurst, &d.DeviceBurst},
		{&c.Limits.RelayRate, &d.RelayRate}, {&c.Limits.RelayBurst, &d.RelayBurst},
		{&c.Limits.PasswordRate, &d.PasswordRate}, {&c.Limits.PasswordBurst, &d.PasswordBurst},
		{&c.Limits.NameRate, &d.NameRate}, {&c.Limits.NameBurst, &d.NameBurst},
		{&c.Limits.HashRate, &d.HashRate}, {&c.Limits.HashBurst, &d.HashBurst},
		{&c.Limits.JoinsPerHour, &d.JoinsPerHour}, {&c.Limits.RosterPerMinute, &d.RosterPerMinute},
	} {
		if *f.v <= 0 {
			*f.v = *f.def
		}
	}
	for _, f := range []struct{ v, def *int }{
		{&c.Limits.APIStreams, &d.APIStreams}, {&c.Limits.LinkStreams, &d.LinkStreams},
		{&c.Limits.AccountStreams, &d.AccountStreams}, {&c.Limits.VisitorConns, &d.VisitorConns}, {&c.Limits.Conns, &d.Conns},
		{&c.Limits.AddressConns, &d.AddressConns},
	} {
		if *f.v <= 0 {
			*f.v = *f.def
		}
	}
	if c.Limits.SlowRate <= 0 {
		c.Limits.SlowRate = d.SlowRate
	}
	if c.Limits.RosterBytes <= 0 {
		c.Limits.RosterBytes = d.RosterBytes
	}
	if c.Client == nil {
		c.Client = &http.Client{Timeout: 20 * time.Second}
	}
	// tokens and secrets go to the address they were meant for or nowhere
	cl := *c.Client
	cl.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	c.Client = &cl
	if c.Logf == nil {
		c.Logf = log.Printf
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.PasswordCost == 0 {
		c.PasswordCost = 12
	}
	if c.Version == "" {
		c.Version = "dev"
	}
	if c.Site.Name == "" {
		c.Site = site.Default()
	}
	c.Site.Origin, c.Site.LinksDomain, c.Site.SelfHosted = c.URL, c.LinksDomain, c.Stripe == nil
	c.Site.Hosted = c.People != nil
	c.Site.Passwords, c.Site.OnlyPasswords = c.Passwords, c.Passwords && len(c.Providers) == 0
	c.Site.Price.TrialDays = int(c.Trial / (24 * time.Hour))
	c.Site.Price.RelayGB, c.Site.Price.RelaySlowMbit = 0, 0
	if c.Limits.MonthlyRelay > 0 {
		c.Site.Price.RelayGB = int(c.Limits.MonthlyRelay / 1e9)
		c.Site.Price.RelaySlowMbit = int(c.Limits.SlowRate * 8 / 1e6)
	}
	return u, nil
}

func loopbackName(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
