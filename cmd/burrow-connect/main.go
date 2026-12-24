// burrow-connect is the Connect server. deploy/connect/README.md explains
// how to run it.
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/crypto/acme"
	"golang.org/x/crypto/acme/autocert"

	"burrow/internal/broker"
)

var version = "dev"

const usage = `burrow-connect: the Connect server

  burrow-connect                    run the server; settings come from the environment
  burrow-connect check              check the settings and stop
  burrow-connect invite             print a link for one more person to make a login
  burrow-connect reset-password <username>
                                    print a link that sets a new password
  burrow-connect healthcheck        succeed if the server on this machine is up
  burrow-connect backup <file>      copy the database, also while the server runs
  burrow-connect restore <file>     put a backup in place; stop the server first
                                    (- is standard output or input for these two)
  burrow-connect block-host <host>  turn a share hostname off; unblock-host undoes it
  burrow-connect version

Settings are listed in deploy/connect/.env.example.
`

func main() {
	log.SetFlags(log.LstdFlags | log.LUTC)
	flag.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	flag.Parse()
	if err := command(flag.Args()); err != nil {
		fmt.Fprintln(os.Stderr, "burrow-connect:", err)
		os.Exit(1)
	}
}

func command(args []string) error {
	cmd := ""
	if len(args) > 0 {
		cmd = args[0]
	}
	want := map[string]int{"backup": 2, "restore": 2, "block-host": 2, "unblock-host": 2, "reset-password": 2}[cmd]
	if want == 0 {
		want = min(len(args), 1)
	}
	if len(args) != want {
		flag.Usage()
		return errors.New("wrong arguments")
	}
	switch cmd {
	case "":
		return serve()
	case "check":
		s, err := load(os.Getenv)
		if err != nil {
			return err
		}
		fmt.Println("The settings are complete.")
		fmt.Println(upper(s.ways()) + ".")
		for _, m := range s.notes() {
			fmt.Println("Note:", m)
		}
		return nil
	case "invite":
		return invite(os.Stdout)
	case "reset-password":
		return resetPassword(os.Stdout, args[1])
	case "healthcheck":
		return healthcheck()
	case "backup":
		if args[1] == "-" {
			return backupTo(os.Stdout)
		}
		if err := broker.Backup(dbPath(os.Getenv), args[1]); err != nil {
			return err
		}
		fmt.Println("Saved", args[1])
		return nil
	case "restore":
		if healthcheck() == nil {
			return errors.New("stop the server first")
		}
		in := os.Stdin
		if args[1] != "-" {
			f, err := os.Open(args[1])
			if err != nil {
				return err
			}
			defer f.Close()
			in = f
		}
		if err := broker.Restore(dbPath(os.Getenv), in); err != nil {
			return err
		}
		fmt.Println("Restored. The database it replaced is", dbPath(os.Getenv)+".before-restore")
		return nil
	case "block-host", "unblock-host":
		return broker.BlockHost(dbPath(os.Getenv), strings.ToLower(args[1]), cmd == "block-host")
	case "version":
		fmt.Println(version)
		return nil
	}
	flag.Usage()
	return fmt.Errorf("there is no command %q", cmd)
}

func upper(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

// loginSettings are for the commands about logins, which run next to the server.
func loginSettings() (*settings, error) {
	s, err := load(os.Getenv)
	if err == nil && !s.Passwords {
		err = errors.New("this server doesn't take passwords. BURROW_CONNECT_PASSWORDS=1 turns them on")
	}
	return s, err
}

func invite(w io.Writer) error {
	s, err := loginSettings()
	if err != nil {
		return err
	}
	key, first, err := broker.Invite(s.DBPath)
	if err != nil {
		return err
	}
	if first {
		fmt.Fprintln(w, "Nobody has a login here yet. Open this link to make the first one:")
	} else {
		fmt.Fprintln(w, "This link lets one more person make a login. It works once, for 24 hours:")
	}
	printKey(w, broker.SetupURL(s.URL, key), key)
	return nil
}

func resetPassword(w io.Writer, name string) error {
	s, err := loginSettings()
	if err != nil {
		return err
	}
	key, shown, err := broker.ResetPassword(s.DBPath, name)
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "This link sets a new password for %s. It works once, for 24 hours:\n", shown)
	printKey(w, broker.ResetURL(s.URL, key), key)
	return nil
}

func printKey(w io.Writer, link, key string) {
	fmt.Fprintf(w, "\n  %s\n\nIf the page asks for the key: %s\n", link, key)
}

// backupTo goes through a file next to the database: a container may have no other
// place to write.
func backupTo(w io.Writer) error {
	tmp := dbPath(os.Getenv) + fmt.Sprintf(".backup-%d", time.Now().UnixNano())
	defer os.Remove(tmp)
	if err := broker.Backup(dbPath(os.Getenv), tmp); err != nil {
		return err
	}
	f, err := os.Open(tmp)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(w, f)
	return err
}

// The health check has its own loopback port, so it works the same whatever the
// server listens on and never touches a certificate.
func healthAddr() string {
	if a := os.Getenv("BURROW_CONNECT_HEALTH_ADDR"); a != "" { // for two servers on one machine
		return a
	}
	return "127.0.0.1:47835"
}

func healthcheck() error {
	c := &http.Client{Timeout: 4 * time.Second, Transport: &http.Transport{}} // no proxy
	res, err := c.Get("http://" + healthAddr() + "/healthz")
	if err != nil {
		return errors.New("the server isn't running")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("the server answered %d", res.StatusCode)
	}
	return nil
}

func serve() error {
	set, err := load(os.Getenv)
	if err != nil {
		return err
	}
	conf, err := set.tls()
	if err != nil {
		return err
	}
	// ports first: a second copy must not start working on the same database
	health, err := net.Listen("tcp", healthAddr())
	if err != nil {
		return fmt.Errorf("another burrow-connect seems to be running: %w", err)
	}
	defer health.Close()
	var secure, plain net.Listener
	if set.addr != "" {
		if secure, err = net.Listen("tcp", set.addr); err != nil {
			return err
		}
		defer secure.Close()
	}
	if set.httpAddr != "" {
		if plain, err = net.Listen("tcp", set.httpAddr); err != nil {
			return err
		}
		defer plain.Close()
	}
	var stun net.PacketConn
	if set.stunAddr != "off" {
		if stun, err = net.ListenPacket("udp", set.stunAddr); err != nil { // everything works without it, through this server
			log.Printf("direct connections for people who send files are off: %v", err)
		} else if len(set.STUN) == 0 {
			u, _ := url.Parse(set.URL)
			_, port, _ := net.SplitHostPort(stun.LocalAddr().String())
			set.STUN = []string{net.JoinHostPort(u.Hostname(), port)}
		}
	}
	s, err := broker.New(set.Config)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	hs := &http.Server{Handler: only("/healthz", s.Handler()), ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, ErrorLog: log.New(io.Discard, "", 0)}
	go func() { _ = hs.Serve(health) }()
	defer hs.Close()

	log.Printf("burrow-connect %s for %s", version, set.URL)
	log.Print(set.ways())
	for _, m := range set.notes() {
		log.Print(m)
	}
	if stun != nil {
		log.Printf("listening on %s (UDP: tells devices their address, so they can connect directly)", stun.LocalAddr())
		go func() { _ = s.ServeSTUN(ctx, stun) }()
	}
	done := make(chan error, 2)
	n := 0
	if secure != nil {
		n++
		log.Printf("listening on %s (HTTPS and share hostnames)", secure.Addr())
		go func() { done <- s.Serve(ctx, secure, conf) }()
	}
	if plain != nil {
		n++
		log.Printf("listening on %s (plain HTTP, for a reverse proxy on this machine or network)", plain.Addr())
		go func() { done <- s.ServePlain(ctx, plain) }()
	}
	if err := s.LogSetup(); err != nil { // last, where people look
		return err
	}
	var first error
	for ; n > 0; n-- {
		if err := <-done; err != nil && first == nil {
			first = err
		}
		stop() // one listener gone means all of them go
	}
	if err := s.Close(); err != nil && first == nil {
		first = err
	}
	log.Print("stopped")
	return first
}

func only(path string, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != path {
			http.NotFound(w, r)
			return
		}
		h.ServeHTTP(w, r)
	})
}

// tls picks the certificate for the server's own name: files, or Let's Encrypt.
func (s *settings) tls() (*tls.Config, error) {
	if s.addr == "" {
		return nil, nil
	}
	if s.cert != "" {
		c := &certFiles{cert: s.cert, key: s.key}
		if err := c.load(); err != nil {
			return nil, fmt.Errorf("the certificate didn't load: %w", err)
		}
		return &tls.Config{MinVersion: tls.VersionTLS12, NextProtos: []string{"h2", "http/1.1"}, GetCertificate: c.get}, nil
	}
	u, err := url.Parse(s.URL)
	if err != nil {
		return nil, err
	}
	m := &autocert.Manager{
		Prompt: autocert.AcceptTOS, HostPolicy: autocert.HostWhitelist(u.Hostname()), Email: s.acmeEmail,
		Cache: autocert.DirCache(filepath.Join(s.data, "certs")),
	}
	if s.acmeDir != "" {
		m.Client = &acme.Client{DirectoryURL: s.acmeDir}
	}
	c := m.TLSConfig() // answers TLS-ALPN-01, so port 80 isn't needed
	c.MinVersion = tls.VersionTLS12
	return c, nil
}
