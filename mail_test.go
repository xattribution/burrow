package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"io"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/netip"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"burrow/internal/broker/brokertest"
)

type mailGot struct {
	from, to, raw string
	head          mail.Header
	body          string
}

// mailServer is a mail server that keeps what it gets. mode as in mailConf.
type mailServer struct {
	t     *testing.T
	mode  string
	auth  string // what it offers
	cert  tls.Certificate
	port  int
	mu    sync.Mutex
	got   []mailGot
	clear bool // a password came without TLS
	full  bool // refuses everyone
}

func newMailServer(t *testing.T, mode, auth string) *mailServer {
	s := &mailServer{t: t, mode: mode, auth: auth}
	cert, pool := brokertest.Cert(t, "localhost")
	s.cert, mailRoots = cert, pool
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s.port = ln.Addr().(*net.TCPAddr).Port
	t.Cleanup(func() { ln.Close(); mailRoots = nil })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serve(c)
		}
	}()
	return s
}

func (s *mailServer) serve(c net.Conn) {
	defer c.Close()
	secret := s.mode == "tls"
	if secret {
		c = tls.Server(c, &tls.Config{Certificates: []tls.Certificate{s.cert}})
	}
	r := bufio.NewReader(c)
	say := func(l string) { _, _ = io.WriteString(c, l+"\r\n") }
	line := func() string { l, _ := r.ReadString('\n'); return strings.TrimRight(l, "\r\n") }
	b64 := func(v string) string { b, _ := base64.StdEncoding.DecodeString(v); return string(b) }
	say("220 mail.test")
	var m mailGot
	for {
		l := line()
		switch v := strings.ToUpper(l); {
		case v == "":
			return
		case strings.HasPrefix(v, "EHLO"):
			say("250-mail.test")
			if s.mode == "starttls" && !secret {
				say("250-STARTTLS")
			}
			say("250 AUTH " + s.auth)
		case v == "STARTTLS":
			say("220 go on")
			c = tls.Server(c, &tls.Config{Certificates: []tls.Certificate{s.cert}})
			r, secret = bufio.NewReader(c), true
		case strings.HasPrefix(v, "AUTH"):
			who := ""
			if strings.HasPrefix(v, "AUTH PLAIN ") {
				who = b64(l[11:])
			} else {
				say("334 VXNlcm5hbWU6")
				who = "\x00" + b64(line())
				say("334 UGFzc3dvcmQ6")
				who += "\x00" + b64(line())
			}
			s.mu.Lock()
			s.clear = s.clear || !secret
			s.mu.Unlock()
			if who != "\x00nas\x00mail password" {
				say("535 5.7.8 wrong username or password")
				continue
			}
			say("235 yes")
		case strings.HasPrefix(v, "MAIL FROM:"):
			m = mailGot{from: l[10:]}
			say("250 ok")
		case strings.HasPrefix(v, "RCPT TO:"):
			if s.full {
				say("550 mailbox full")
				continue
			}
			m.to = l[8:]
			say("250 ok")
		case v == "DATA":
			say("354 go on")
			for l = line(); l != "."; l = line() {
				m.raw += strings.TrimPrefix(l, ".") + "\r\n"
			}
			p, err := mail.ReadMessage(strings.NewReader(m.raw))
			if err == nil {
				b, _ := io.ReadAll(quotedprintable.NewReader(p.Body))
				m.head, m.body = p.Header, string(b)
			}
			s.mu.Lock()
			s.got = append(s.got, m)
			s.mu.Unlock()
			say("250 ok")
		case v == "QUIT":
			say("221 bye")
			return
		default:
			say("250 ok")
		}
	}
}

func (s *mailServer) conf() mailConf {
	return mailConf{Host: "localhost", Port: s.port, Security: s.mode, User: "nas", Password: "mail password", From: "nas@home.test"}
}

func (s *mailServer) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.got)
}

// next waits for mail number n, counted from 1.
func (s *mailServer) next(n int) mailGot {
	s.t.Helper()
	for range 200 {
		s.mu.Lock()
		if len(s.got) >= n {
			defer s.mu.Unlock()
			return s.got[n-1]
		}
		s.mu.Unlock()
		time.Sleep(20 * time.Millisecond)
	}
	s.t.Fatal("no mail number ", n)
	return mailGot{}
}

var sixDigits = regexp.MustCompile(`\b\d{6}\b`)

func TestMailSettings(t *testing.T) {
	e := newWithEnv(t)
	e.user("ben", true)
	e.user("eve", false)
	b := e.browser("203.0.113.9").login(netURL, "ben")
	eve := e.browser("203.0.113.8").login(netURL, "eve")
	for _, m := range []string{"GET", "PUT", "DELETE"} {
		eve.want(403, m, netURL+"/api/mail", map[string]string{})
	}
	eve.want(403, "POST", netURL+"/api/mail/test", map[string]string{"to": "eve@example.test"})
	b.want(409, "POST", netURL+"/api/mail/test", map[string]string{"to": "ben@example.test"})

	n := 0
	for _, c := range []struct{ mode, auth string }{{"tls", "PLAIN LOGIN"}, {"starttls", "PLAIN"}, {"none", "LOGIN"}} {
		s := newMailServer(t, c.mode, c.auth)
		conf := s.conf()
		b.want(200, "PUT", netURL+"/api/mail", conf)
		if g := b.want(200, "GET", netURL+"/api/mail", nil); strings.Contains(g.body, "mail password") || !strings.Contains(g.body, `"on":true`) || !strings.Contains(g.body, `"has_secret":true`) {
			t.Fatal(g.body)
		}
		if v := e.a.st.get(mailKey); v == "" || strings.Contains(v, "nas") {
			t.Fatal("saved as it is:", v)
		}
		conf.Password = "" // stays
		b.want(200, "PUT", netURL+"/api/mail", conf)
		if n++; n == 1 {
			e.restart()
		}
		b.want(200, "POST", netURL+"/api/mail/test", map[string]string{"to": "ben@example.test"})
		m := s.next(1)
		if m.from != "<nas@home.test>" || m.to != "<ben@example.test>" || m.head.Get("Subject") != "Test from nas.test" || m.body != "Mail from nas.test works.\r\n" || m.head.Get("Date") == "" {
			t.Fatalf("%s: %+v", c.mode, m)
		}
		if s.clear != (c.mode == "none") {
			t.Fatal(c.mode, "sent the password in the clear:", s.clear)
		}
		// not kept: a wrong password, and one saved for a server isn't tried at another
		conf.Password = "wrong"
		if g := b.want(409, "PUT", netURL+"/api/mail", conf); !strings.Contains(g.body, "535") {
			t.Fatal(g.body)
		}
		conf.Password, conf.Host = "", "127.0.0.1"
		b.want(400, "PUT", netURL+"/api/mail", conf)
		s.full = true
		if g := b.want(409, "POST", netURL+"/api/mail/test", map[string]string{"to": "ben@example.test"}); !strings.Contains(g.body, "mailbox full") {
			t.Fatal(g.body)
		}
	}
	// a server that can't do what is asked for gets no password
	s := newMailServer(t, "none", "PLAIN")
	for _, mode := range []string{"starttls", "tls"} {
		c := s.conf()
		c.Security = mode
		b.want(409, "PUT", netURL+"/api/mail", c)
	}
	if s.clear {
		t.Fatal("it got one")
	}
	other, _ := brokertest.Cert(t, "other.test")
	s = newMailServer(t, "tls", "PLAIN")
	s.cert = other
	if g := b.want(409, "PUT", netURL+"/api/mail", s.conf()); !strings.Contains(g.body, "certificate") {
		t.Fatal(g.body)
	}
	for _, bad := range []mailConf{{}, {Host: "localhost", Port: 25, Security: "maybe", From: "a@b.c"}, {Host: "localhost", Port: 25, Security: "tls", From: "a@b.c\r\nBcc: x@y.z"}, {Host: "a b", Port: 25, Security: "tls", From: "a@b.c"}, {Host: "localhost", Port: 25, Security: "tls", From: "a@b.c", User: "x"}} {
		b.want(400, "PUT", netURL+"/api/mail", bad)
	}
	if !strings.Contains(b.want(200, "GET", netURL+"/api/mail", nil).body, `"on":true`) {
		t.Fatal("what worked is gone")
	}
	b.want(200, "DELETE", netURL+"/api/mail", nil)
	if e.a.mail.on() || e.a.st.get(mailKey) != "" {
		t.Fatal("still on")
	}
}

func TestMailText(t *testing.T) {
	for _, bad := range []string{"", "ben", "ben@", "@x", "a@b\r\nBcc: c@d", "Ben <ben@x.test>", "a@b, c@d", "a@b c@d", "\"a b\"@x.test", "bén@x.test", strings.Repeat("a", 250) + "@x.test", "a@b;c@d", "a@b\x00"} {
		if v, err := cleanEmail(bad); err == nil {
			t.Errorf("%q is taken as %q", bad, v)
		}
	}
	if v, err := cleanEmail("  Ben.O+x@Example.test "); err != nil || v != "Ben.O+x@Example.test" {
		t.Error(v, err)
	}
	b, err := mailText("\"Näs\" <nas@home.test>", "ben@x.test", "Zoë\r\nBcc: eve@x.test", "Hi.\n\n.\nÜ "+strings.Repeat("long ", 100))
	if err != nil {
		t.Fatal(err)
	}
	m, err := mail.ReadMessage(strings.NewReader(string(b)))
	if err != nil || m.Header.Get("Bcc") != "" || len(m.Header) != 9 {
		t.Fatal(err, m.Header)
	}
	body, _ := io.ReadAll(quotedprintable.NewReader(m.Body))
	if !strings.HasPrefix(string(body), "Hi.\r\n\r\n.\r\nÜ long") {
		t.Fatalf("%q", body)
	}
	for _, l := range strings.Split(string(b), "\r\n") {
		if len(l) > 200 {
			t.Error("a long line:", len(l))
		}
	}
	for ip, home := range map[string]bool{"192.168.1.5": true, "10.0.0.1": true, "100.100.1.1": true, "127.0.0.1": true, "::ffff:192.168.1.5": true, "fd00::1": true, "8.8.8.8": false, "2001:db8::1": false} {
		if atHome(netip.MustParseAddr(ip)) != home {
			t.Error(ip)
		}
	}
	c := mailConf{Host: "8.8.8.8", Port: 25, Security: "none"}
	if err := c.talk(context.Background(), "x", nil); err == nil || !strings.Contains(err.Error(), "own network") {
		t.Fatal(err)
	}
}

func TestMailCodes(t *testing.T) {
	var c mailCodes
	code := c.make("a", "ben@x.test")
	if c.check("b", code) != "" {
		t.Fatal("another key")
	}
	if c.check("a", " "+code[:3]+" "+code[3:]) != "ben@x.test" || c.check("a", code) != "" {
		t.Fatal("once")
	}
	code = c.make("a", "ben@x.test")
	wrong := "000000"
	if code == wrong {
		wrong = "111111"
	}
	for range mailCodeTries {
		c.check("a", wrong)
	}
	if c.check("a", code) != "" {
		t.Fatal("after five wrong ones")
	}
	code = c.make("a", "ben@x.test")
	c.m["a"].expires = time.Now().Add(-time.Second)
	if c.check("a", code) != "" {
		t.Fatal("too old")
	}
}
