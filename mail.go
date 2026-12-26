package main

// Mail: the recovery address, a way back in and links are sent through a mail server the
// admin names. Only where this is also the server for a person's devices (connecthost.go).

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math/big"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/mail"
	"net/netip"
	"net/smtp"
	"net/textproto"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"burrow/internal/product"
)

const (
	mailKey     = "mail"
	mailTimeout = 30 * time.Second
	mailsAtOnce = 4
	mailsMax    = 200 // that wait for a turn
)

// a variable, so tests can trust a mail server of their own
var mailRoots *x509.CertPool

type mailConf struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Security string `json:"security"` // tls, starttls, or none for a server at home
	User     string `json:"user"`
	Password string `json:"password,omitempty"`
	From     string `json:"from"`
}

// mailer is nil unless this Burrow runs the Connect server.
type mailer struct {
	a     *App
	mu    sync.Mutex
	conf  mailConf
	set   bool
	err   string // why what was saved can't be used
	wait  int
	turns chan struct{}
}

func newMailer(a *App) *mailer {
	m := &mailer{a: a, turns: make(chan struct{}, mailsAtOnce)}
	v := a.st.get(mailKey)
	if v == "" {
		return m
	}
	b, err := base64.StdEncoding.DecodeString(v)
	if err == nil {
		b, err = a.unseal(b)
	}
	if err == nil {
		err = json.Unmarshal(b, &m.conf)
	}
	if err != nil {
		log.Printf("mail: what was saved can't be read: %v", err)
		m.conf, m.err = mailConf{}, "What was saved can't be read any more. Enter it again."
		return m
	}
	m.set = true
	return m
}

// on: mail can be sent. What needs it isn't offered otherwise.
func (m *mailer) on() bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.set
}

var errNoMail = errors.New("Set up email first.")

// send hands one plain text mail to the mail server and says what that answered.
func (m *mailer) send(ctx context.Context, to, subject, body string) error {
	if !m.on() {
		return errNoMail
	}
	m.mu.Lock()
	c := m.conf
	m.mu.Unlock()
	msg, err := mailText(c.From, to, subject, body)
	if err != nil {
		return err
	}
	return mailSaid(c.talk(ctx, m.a.host.host, func(s *smtp.Client) error {
		if err := s.Mail(bareAddr(c.From)); err != nil {
			return err
		}
		if err := s.Rcpt(bareAddr(to)); err != nil {
			return err
		}
		w, err := s.Data()
		if err != nil {
			return err
		}
		if _, err := w.Write(msg); err != nil {
			return err
		}
		return w.Close()
	}))
}

// soon sends in the background, for answers that must not show whether a mail went out.
func (m *mailer) soon(to, subject, body string) {
	m.soonThen(to, subject, body, func(err error) {
		if err != nil {
			log.Printf("mail: %q wasn't sent: %v", subject, err)
		}
	})
}

func (m *mailer) soonThen(to, subject, body string, then func(error)) {
	m.mu.Lock()
	if m.wait >= mailsMax {
		m.mu.Unlock()
		then(errors.New("too many emails wait to be sent"))
		return
	}
	m.wait++
	m.mu.Unlock()
	go func() {
		m.turns <- struct{}{}
		err := m.send(context.Background(), to, subject, body)
		<-m.turns
		m.mu.Lock()
		m.wait--
		m.mu.Unlock()
		then(err)
	}()
}

func atHome(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || cgnat.Contains(net.IP(ip.AsSlice()))
}

// talk signs in to the mail server and runs f there.
func (c mailConf) talk(ctx context.Context, us string, f func(*smtp.Client) error) error {
	ctx, cancel := context.WithTimeout(ctx, mailTimeout)
	defer cancel()
	hosts := []string{c.Host}
	if c.Security == "none" { // the addresses that were checked are the ones that are called
		ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", c.Host)
		if err != nil {
			return err
		}
		if len(ips) == 0 || slices.ContainsFunc(ips, func(ip netip.Addr) bool { return !atHome(ip) }) {
			return errors.New("without encryption only a mail server on your own network can be used")
		}
		hosts = nil
		for _, ip := range ips {
			hosts = append(hosts, ip.Unmap().String())
		}
	}
	var conn net.Conn
	var err error
	for _, h := range hosts {
		if conn, err = (&net.Dialer{Timeout: mailTimeout / time.Duration(len(hosts))}).DialContext(ctx, "tcp", net.JoinHostPort(h, strconv.Itoa(c.Port))); err == nil {
			break
		}
	}
	if err != nil {
		return err
	}
	defer conn.Close()
	end, _ := ctx.Deadline()
	_ = conn.SetDeadline(end)
	defer context.AfterFunc(ctx, func() { _ = conn.Close() })()
	t := &tls.Config{ServerName: c.Host, MinVersion: tls.VersionTLS12, RootCAs: mailRoots}
	if c.Security == "tls" {
		tc := tls.Client(conn, t)
		if err := tc.HandshakeContext(ctx); err != nil {
			return err
		}
		conn = tc
	}
	s, err := smtp.NewClient(conn, c.Host)
	if err != nil {
		return err
	}
	defer s.Close()
	if err := s.Hello(us); err != nil {
		return err
	}
	if c.Security == "starttls" {
		if ok, _ := s.Extension("STARTTLS"); !ok {
			return errors.New("the mail server doesn't offer STARTTLS on this port")
		}
		if err := s.StartTLS(t); err != nil {
			return err
		}
	}
	if c.User != "" {
		if err := s.Auth(&mailAuth{user: c.User, pass: c.Password}); err != nil {
			return err
		}
	}
	if err := f(s); err != nil {
		return err
	}
	_ = s.Quit() // it has the mail by now
	return nil
}

// mailAuth is PLAIN, or LOGIN where a server knows only that. smtp.PlainAuth refuses to
// work without TLS, which talk has decided already.
type mailAuth struct {
	user, pass string
	said       int
}

func (m *mailAuth) Start(s *smtp.ServerInfo) (string, []byte, error) {
	if !slices.Contains(s.Auth, "PLAIN") && slices.Contains(s.Auth, "LOGIN") {
		return "LOGIN", nil, nil
	}
	return "PLAIN", []byte("\x00" + m.user + "\x00" + m.pass), nil
}

func (m *mailAuth) Next(_ []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	m.said++
	switch m.said {
	case 1:
		return []byte(m.user), nil
	case 2:
		return []byte(m.pass), nil
	}
	return nil, errors.New("the mail server asks for more than a username and a password")
}

// mailSaid puts what went wrong in words for the person at Settings.
func mailSaid(err error) error {
	var said *textproto.Error
	var op *net.OpError
	var dns *net.DNSError
	var cert *tls.CertificateVerificationError
	var rec tls.RecordHeaderError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &said):
		return fmt.Errorf("the mail server said: %d %s", said.Code, trunc(strings.Join(strings.Fields(said.Msg), " "), 200))
	case errors.As(err, &dns):
		return errors.New("there is no mail server with that name")
	case errors.As(err, &cert):
		return errors.New("the mail server's certificate isn't valid for that name")
	case errors.As(err, &rec):
		return errors.New("the mail server doesn't speak TLS on this port")
	case errors.Is(err, context.DeadlineExceeded) || errors.As(err, &op):
		return errors.New("the mail server didn't answer")
	}
	return err
}

// cleanEmail is an address as people type it, or an error. Nothing that could end a header
// line or name a second person gets through.
func cleanEmail(s string) (string, error) {
	s = strings.TrimSpace(s)
	bad := errors.New("that isn't an email address")
	if s == "" || len(s) > 254 || strings.ContainsFunc(s, func(r rune) bool { return r <= ' ' || r > '~' }) || strings.ContainsAny(s, `<>",;:()[]\`) {
		return "", bad
	}
	a, err := mail.ParseAddress(s)
	if err != nil || a.Address != s || a.Name != "" {
		return "", bad
	}
	return s, nil
}

func bareAddr(s string) string {
	if a, err := mail.ParseAddress(s); err == nil {
		return a.Address
	}
	return s
}

// mailText writes the mail with its headers. Names and subjects are encoded, so nothing in
// them can become a header of its own.
func mailText(from, to, subject, body string) ([]byte, error) {
	f, err := mail.ParseAddress(from)
	if err != nil {
		return nil, errors.New("the address mails come from isn't one")
	}
	if to, err = cleanEmail(to); err != nil {
		return nil, err
	}
	if f.Name == "" {
		f.Name = product.Name
	}
	subject = strings.Join(strings.Fields(subject), " ")
	_, domain, _ := strings.Cut(f.Address, "@")
	var b bytes.Buffer
	for _, h := range [][2]string{
		{"From", f.String()}, {"To", "<" + to + ">"}, {"Subject", mime.QEncoding.Encode("utf-8", subject)},
		{"Date", time.Now().UTC().Format(time.RFC1123Z)}, {"Message-ID", "<" + randToken(18) + "@" + domain + ">"},
		{"Auto-Submitted", "auto-generated"}, {"MIME-Version", "1.0"},
		{"Content-Type", "text/plain; charset=utf-8"}, {"Content-Transfer-Encoding", "quoted-printable"},
	} {
		b.WriteString(h[0] + ": " + h[1] + "\r\n")
	}
	b.WriteString("\r\n")
	q := quotedprintable.NewWriter(&b)
	_, _ = q.Write([]byte(strings.ReplaceAll(strings.TrimSpace(body), "\n", "\r\n") + "\r\n"))
	_ = q.Close()
	return b.Bytes(), nil
}

// ---- six digits by mail ----

const (
	mailCodeTTL   = 10 * time.Minute
	mailCodeTries = 5
	mailCodesMax  = 5000
)

// mailCodes are the codes on their way. key says who may use one and what for.
type mailCodes struct {
	mu sync.Mutex
	m  map[string]*mailCode
}

type mailCode struct {
	hash, email string
	tries       int
	expires     time.Time
}

// make returns the code to send to email, "" when too many are open. An earlier one for the
// same key ends.
func (c *mailCodes) make(key, email string) string {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return ""
	}
	code := fmt.Sprintf("%06d", n)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[string]*mailCode{}
	}
	for k, x := range c.m {
		if time.Now().After(x.expires) {
			delete(c.m, k)
		}
	}
	if len(c.m) >= mailCodesMax {
		return ""
	}
	c.m[key] = &mailCode{hash: sha(key + "|" + code), email: email, expires: time.Now().Add(mailCodeTTL)}
	return code
}

// check returns the address a code was sent to and ends the code, or "".
func (c *mailCodes) check(key, code string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	x := c.m[key]
	if x == nil || time.Now().After(x.expires) {
		return ""
	}
	if x.tries++; x.tries > mailCodeTries {
		delete(c.m, key)
		return ""
	}
	if !hmacEqual(x.hash, sha(key+"|"+strings.ReplaceAll(strings.TrimSpace(code), " ", ""))) {
		return ""
	}
	delete(c.m, key)
	return x.email
}

// ---- Settings, Email ----

type mailView struct {
	Set      bool   `json:"on"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Security string `json:"security"`
	User     string `json:"user"`
	From     string `json:"from"`
	Secret   bool   `json:"has_secret"`
	Error    string `json:"error,omitempty"`
	To       string `json:"to"` // where a test goes
}

func (a *App) apiMail(w http.ResponseWriter, r *http.Request) {
	m := a.mail
	m.mu.Lock()
	c := m.conf
	out := mailView{m.set, c.Host, c.Port, c.Security, c.User, c.From, c.Password != "", m.err, ""}
	m.mu.Unlock()
	out.To = a.mailOf(userOf(r))
	writeJSON(w, out)
}

// mailOf is where mail reaches u, "" when nothing is known.
func (a *App) mailOf(u *User) string {
	if to := a.recoveryOf(u); to != "" {
		return to
	}
	for _, l := range a.linksOf(u) {
		if l.Email != "" {
			return l.Email
		}
	}
	return ""
}

// apiSetMail signs in to the mail server before it keeps anything, so what is saved works.
func (a *App) apiSetMail(w http.ResponseWriter, r *http.Request) {
	m := a.mail
	if r.Method == http.MethodDelete {
		if !a.sure(w, r, "Turn off email?", "Nobody can get back in by email then.") {
			return
		}
		_, _ = a.st.exec(`DELETE FROM settings WHERE k=?`, mailKey)
		m.mu.Lock()
		m.conf, m.set, m.err = mailConf{}, false, ""
		m.mu.Unlock()
		a.apiMail(w, r)
		return
	}
	var in mailConf
	if readJSON(r, &in) != nil {
		httpErr(w, 400, "bad request")
		return
	}
	in.Host, in.User, in.From = strings.TrimSpace(in.Host), strings.TrimSpace(in.User), strings.TrimSpace(in.From)
	m.mu.Lock()
	was := m.conf
	m.mu.Unlock()
	from, ferr := mail.ParseAddress(in.From)
	if ferr == nil {
		_, ferr = cleanEmail(from.Address)
	}
	switch {
	case in.Host == "" || strings.ContainsAny(in.Host, "/@ \t\r\n") || in.Port < 1 || in.Port > 65535:
		httpErr(w, 400, "Type the mail server's name and its port, such as smtp.example.com and 465.")
		return
	case !slices.Contains([]string{"tls", "starttls", "none"}, in.Security):
		httpErr(w, 400, "Choose how the connection is encrypted.")
		return
	case ferr != nil:
		httpErr(w, 400, "Type the address mails come from, such as nas@example.com.")
		return
	case strings.ContainsAny(in.User+in.Password, "\x00\r\n"):
		httpErr(w, 400, "The username or password has a sign in it that can't be sent.")
		return
	}
	if in.Password == "" && in.User != "" && in.User == was.User && in.Host == was.Host {
		in.Password = was.Password // never shown, so the page can't send it back; and never to another server
	} else if in.Password == "" && in.User != "" {
		httpErr(w, 400, "Type the password for the mail server.")
		return
	}
	if !a.sure(w, r, "Use this mail server?", "Links that let people back in are sent through it.") {
		return
	}
	if err := mailSaid(in.talk(r.Context(), a.host.host, func(*smtp.Client) error { return nil })); err != nil {
		httpErr(w, 409, sentence(err)+".")
		return
	}
	b, _ := json.Marshal(in)
	sealed, err := a.seal(b)
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	a.st.set(mailKey, base64.StdEncoding.EncodeToString(sealed))
	m.mu.Lock()
	m.conf, m.set, m.err = in, true, ""
	m.mu.Unlock()
	a.apiMail(w, r)
}

func (a *App) apiTestMail(w http.ResponseWriter, r *http.Request) {
	var in struct{ To string }
	if readJSON(r, &in) != nil {
		httpErr(w, 400, "bad request")
		return
	}
	to, err := cleanEmail(in.To)
	if err != nil {
		httpErr(w, 400, sentence(err)+".")
		return
	}
	if !a.limiter.take("mail-test", 10, 15*time.Minute) {
		httpErr(w, 429, "Too many attempts. Wait 15 minutes.")
		return
	}
	if err := a.mail.send(r.Context(), to, "Test from "+a.host.host, "Mail from "+a.host.host+" works."); err != nil {
		httpErr(w, 409, strings.TrimSuffix(sentence(err), ".")+".")
		return
	}
	writeJSON(w, map[string]string{"sent": to})
}
