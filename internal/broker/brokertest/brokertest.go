// Package brokertest runs a real Connect server on loopback, for tests.
//
//	s := brokertest.NewTest(t)
//	redirect := s.SignIn(signinURL, "ann@example.test") // plays the browser
//
// It uses the developer sign-in, so any address given is an account.
package brokertest

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"html"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"burrow/internal/broker"
)

// Server is a running Connect server. URL speaks plain HTTP. TLSAddr is the same
// server as it runs in production, one TLS port that also passes share hostnames
// through to devices.
type Server struct {
	*broker.Server
	URL     string // http://127.0.0.1:<port>
	TLSAddr string // 127.0.0.1:<port>; dial it with a share hostname as ServerName
	TLSURL  string // https://127.0.0.1:<port>
	Roots   *x509.CertPool
	DBPath  string
	t       testing.TB
}

// LinksDomain is the domain share hostnames are under in tests.
const LinksDomain = "links.test"

// NewTest starts a server that ends with the test. Options change its Config first.
func NewTest(t testing.TB, opts ...func(*broker.Config)) *Server {
	t.Helper()
	listen := func() net.Listener {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		return ln
	}
	plain, secure := listen(), listen()
	s := &Server{URL: "http://" + plain.Addr().String(), TLSAddr: secure.Addr().String(), TLSURL: "https://" + secure.Addr().String(), t: t}
	cert, pool := Cert(t, "127.0.0.1")
	s.Roots = pool
	s.DBPath = filepath.Join(t.TempDir(), "connect.db")

	many := broker.DefaultLimits() // everything in a test comes from one address
	many.IPRate, many.IPBurst, many.SigninRate, many.SigninBurst = 1e5, 1e5, 1e5, 1e5
	many.DeviceRate, many.DeviceBurst, many.RelayRate, many.RelayBurst = 1e5, 1e5, 1e5, 1e5
	many.PasswordRate, many.PasswordBurst, many.NameRate, many.NameBurst = 1e5, 1e5, 1e5, 1e5
	many.HashRate, many.HashBurst = 1e5, 1e5
	many.JoinsPerHour, many.RosterPerMinute = 1e6, 1e6
	cfg := broker.Config{
		URL: s.URL, Hosts: []string{s.TLSAddr}, LinksDomain: LinksDomain, DBPath: s.DBPath,
		Version: "test", Dev: true, Limits: many, PasswordCost: 4, Logf: func(f string, a ...any) { t.Logf("connect: "+f, a...) },
	}
	for _, o := range opts {
		o(&cfg)
	}
	s.DBPath = cfg.DBPath
	var err error
	if s.Server, err = broker.New(cfg); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{}, 2)
	go func() { _ = s.ServePlain(ctx, plain); done <- struct{}{} }()
	go func() {
		_ = s.Serve(ctx, secure, &tls.Config{Certificates: []tls.Certificate{cert}, NextProtos: []string{"h2", "http/1.1"}})
		done <- struct{}{}
	}()
	t.Cleanup(func() {
		cancel()
		<-done
		<-done
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s
}

// Cert makes a certificate for names (or IP addresses) and the pool that trusts it.
func Cert(t testing.TB, names ...string) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: names[0]},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, IsCA: true, BasicConstraintsValid: true,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	for _, n := range names {
		if ip := net.ParseIP(n); ip != nil {
			tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
		} else {
			tmpl.DNSNames = append(tmpl.DNSNames, n)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, _ := x509.ParseCertificate(der)
	pool := x509.NewCertPool()
	pool.AddCert(leaf)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}, pool
}

// Browser is an HTTP client with cookies that shows redirects instead of following them.
func Browser() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar, Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

var (
	csrfField = regexp.MustCompile(`name="csrf" value="([^"]+)"`)
	formPost  = regexp.MustCompile(`<form method="post" action="([^"]+)"`)
)

// SignIn opens the address an app made (…/signin?device=…), signs in as email and
// agrees on the consent page. It returns where the browser is sent at the end,
// with the code, and doesn't go there: do that with a GET, like the browser would.
func (s *Server) SignIn(signinURL, email string) string {
	s.t.Helper()
	b := Browser()
	return s.consent(b, s.start(signinURL, email))
}

// Passwords is an option for NewTest: a server as its owner starts it with nothing but
// an address. Dev stays off, so SignIn and ApproveCode don't work on it.
func Passwords(c *broker.Config) { c.Dev, c.Passwords = false, true }

// AddLogin makes a username and password, the first or one more, like someone who was
// given the key. It returns the page the browser is sent to.
func (s *Server) AddLogin(name, password string) string {
	s.t.Helper()
	key, _, err := broker.Invite(s.DBPath)
	if err != nil {
		s.t.Fatal(err)
	}
	b := Browser()
	res, err := b.PostForm(s.URL+"/setup", url.Values{"csrf": {s.csrf(s.page(b.Get(s.URL + "/setup")))}, "key": {key}, "username": {name}, "password": {password}})
	if err != nil {
		s.t.Fatal(err)
	}
	return s.sent(res)
}

// SignInAs is SignIn with a username and password.
func (s *Server) SignInAs(signinURL, name, password string) string {
	s.t.Helper()
	b := Browser()
	page := s.page(b.Get(signinURL))
	m := formPost.FindStringSubmatch(page)
	if m == nil {
		s.t.Fatalf("no form on the sign-in page: %s", page)
	}
	res, err := b.PostForm(s.URL+html.UnescapeString(m[1]), url.Values{"csrf": {s.csrf(page)}, "username": {name}, "password": {password}})
	if err != nil {
		s.t.Fatal(err)
	}
	return s.agree(b, s.sent(res))
}

func (s *Server) sent(res *http.Response) string {
	s.t.Helper()
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusSeeOther {
		s.t.Fatalf("not sent on: %d %s", res.StatusCode, body)
	}
	return res.Header.Get("Location")
}

// ApproveCode types a user code (POST /v1/signin/device) into the website as email.
func (s *Server) ApproveCode(userCode, email string) {
	s.t.Helper()
	b := Browser()
	page := s.page(b.Get(s.URL + "/device"))
	res, err := b.PostForm(s.URL+"/device", url.Values{"csrf": {s.csrf(page)}, "user_code": {userCode}})
	if err != nil {
		s.t.Fatal(err)
	}
	res.Body.Close()
	to := res.Header.Get("Location")
	if res.StatusCode != http.StatusSeeOther || !strings.HasPrefix(to, "/signin?") {
		s.t.Fatalf("the code wasn't accepted: %d", res.StatusCode)
	}
	s.consent(b, s.start(s.URL+to, email))
}

func (s *Server) start(signinURL, email string) string {
	u, err := url.Parse(signinURL)
	if err != nil {
		s.t.Fatal(err)
	}
	q := u.Query()
	q.Set("as", email)
	return s.URL + "/signin/dev?" + q.Encode()
}

func (s *Server) consent(b *http.Client, start string) string {
	s.t.Helper()
	res, err := b.Get(start)
	if err != nil {
		s.t.Fatal(err)
	}
	return s.agree(b, s.sent(res))
}

func (s *Server) agree(b *http.Client, to string) string {
	s.t.Helper()
	if !strings.HasPrefix(to, "/consent") {
		s.t.Fatalf("sign-in went to %s, not the consent page", to)
	}
	page := s.page(b.Get(s.URL + to))
	m := formPost.FindStringSubmatch(page)
	if m == nil {
		s.t.Fatalf("no form on the consent page: %s", page)
	}
	res, err := b.PostForm(s.URL+html.UnescapeString(m[1]), url.Values{"csrf": {s.csrf(page)}})
	if err != nil {
		s.t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusSeeOther && res.StatusCode != 200 {
		s.t.Fatalf("consent was refused: %d %s", res.StatusCode, body)
	}
	return res.Header.Get("Location")
}

func (s *Server) page(res *http.Response, err error) string {
	s.t.Helper()
	if err != nil {
		s.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 {
		s.t.Fatalf("page answered %d: %s", res.StatusCode, b)
	}
	return string(b)
}

func (s *Server) csrf(page string) string {
	s.t.Helper()
	m := csrfField.FindStringSubmatch(page)
	if m == nil {
		s.t.Fatalf("no form on the page: %s", page)
	}
	return html.UnescapeString(m[1])
}
