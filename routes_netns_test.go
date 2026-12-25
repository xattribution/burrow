//go:build linux

package main

// Two devices and a Connect server on networks of their own: a home network, a VPN and the
// internet, each with a delay and a rate. ci/routes-test.sh runs it; it needs root.
//
// The home network is a bridge with tc on it. The VPN and the internet are TUN interfaces
// whose packets pass through this process, which holds them back or loses them: not every
// kernel has netem.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/rand/v2"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"burrow/internal/broker"
	"burrow/internal/broker/brokertest"

	"golang.org/x/sys/unix"
)

const netnsServer = "https://connect.test"

// ---------- the networks ----------

// wire joins TUN interfaces. What is sent into one comes out at the one with that address.
type wire struct {
	delay atomic.Int64 // one way
	rate  atomic.Int64 // bytes a second and direction
	dead  atomic.Bool
	bytes atomic.Int64
	to    map[netip.Addr]*os.File
}

func (w *wire) set(delay time.Duration, mbit int) {
	w.delay.Store(int64(delay))
	w.rate.Store(int64(mbit) * 1e6 / 8)
}

type packet struct {
	at time.Time
	to *os.File
	b  []byte
}

func (w *wire) carry(from *os.File) {
	line := make(chan packet, 4096)
	go func() {
		for p := range line {
			time.Sleep(time.Until(p.at))
			_, _ = p.to.Write(p.b)
		}
	}()
	defer close(line)
	var free time.Time
	for {
		b := make([]byte, 2048)
		n, err := from.Read(b)
		if err != nil {
			return
		}
		if n < 20 || b[0]>>4 != 4 || w.dead.Load() {
			continue
		}
		w.bytes.Add(int64(n))
		to := w.to[netip.AddrFrom4([4]byte(b[16:20]))]
		now := time.Now()
		if free.Before(now) {
			free = now
		}
		if to == nil || free.Sub(now) > 150*time.Millisecond { // the queue is full
			continue
		}
		free = free.Add(time.Duration(int64(n) * int64(time.Second) / w.rate.Load()))
		select {
		case line <- packet{free.Add(time.Duration(w.delay.Load())), to, b[:n]}:
		default:
		}
	}
}

func tun(t *testing.T, ns, name string) *os.File {
	t.Helper()
	type res struct {
		f   *os.File
		err error
	}
	got := make(chan res)
	go func() {
		runtime.LockOSThread() // and never unlocked: the thread stays in the other namespace and ends
		f, err := func() (*os.File, error) {
			n, err := os.Open("/var/run/netns/" + ns)
			if err != nil {
				return nil, err
			}
			defer n.Close()
			if err := unix.Setns(int(n.Fd()), unix.CLONE_NEWNET); err != nil {
				return nil, err
			}
			fd, err := unix.Open("/dev/net/tun", unix.O_RDWR|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
			if err != nil {
				return nil, err
			}
			r, _ := unix.NewIfreq(name)
			r.SetUint16(unix.IFF_TUN | unix.IFF_NO_PI)
			if err := unix.IoctlIfreq(fd, unix.TUNSETIFF, r); err != nil {
				return nil, err
			}
			return os.NewFile(uintptr(fd), name), nil
		}()
		got <- res{f, err}
	}()
	r := <-got
	if r.err != nil {
		t.Fatal("tun: ", r.err)
	}
	t.Cleanup(func() { r.f.Close() })
	return r.f
}

func sh(t *testing.T, args ...string) {
	t.Helper()
	if out, err := exec.Command(args[0], args[1:]...).CombinedOutput(); err != nil {
		t.Fatalf("%s: %v %s", strings.Join(args, " "), err, out)
	}
}

type world struct {
	t        *testing.T
	vpn, wan *wire
	hub      string
	nas, pc  *box
	srv      *box
}

// box is one computer: a namespace with a process in it that does as it is told.
type box struct {
	t    *testing.T
	ns   string
	c    *http.Client
	id   string
	name string
}

func (b *box) ip(args ...string) {
	b.t.Helper()
	sh(b.t, append([]string{"ip", "-n", b.ns}, args...)...)
}

func (b *box) call(path string, q url.Values) string {
	b.t.Helper()
	s, err := b.try(path, q)
	if err != nil {
		b.t.Fatalf("%s %s: %v", b.name, path, err)
	}
	return s
}

func (b *box) try(path string, q url.Values) (string, error) {
	resp, err := b.c.Post("http://box"+path, "application/x-www-form-urlencoded", strings.NewReader(q.Encode()))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	if err == nil && resp.StatusCode != 200 {
		err = errors.New(string(out))
	}
	return string(out), err
}

// newWorld has a NAS and a PC that are both on the home network, the VPN and the internet.
func newWorld(t *testing.T) *world {
	if os.Getenv("BURROW_TEST_NETNS") == "" {
		t.Skip("run ci/routes-test.sh")
	}
	w := &world{t: t}
	dir := t.TempDir()
	cert, _ := brokertest.Cert(t, "connect.test")
	key, _ := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	crt := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]})
	if err := errors.Join(os.WriteFile(filepath.Join(dir, "ca.pem"), crt, 0o600), os.WriteFile(filepath.Join(dir, "key.pem"), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}), 0o600)); err != nil {
		t.Fatal(err)
	}
	tag := fmt.Sprintf("brt%d", os.Getpid()%10000)
	mk := func(name string) *box {
		b := &box{t: t, ns: tag + name, name: name}
		_ = exec.Command("ip", "netns", "del", b.ns).Run()
		sh(t, "ip", "netns", "add", b.ns)
		etc := "/etc/netns/" + b.ns // ip netns exec puts what is in it over /etc
		if err := errors.Join(os.MkdirAll(etc, 0o755), os.WriteFile(etc+"/hosts", []byte("127.0.0.1 localhost\n198.51.100.1 connect.test\n"), 0o644)); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = exec.Command("ip", "netns", "del", b.ns).Run(); _ = os.RemoveAll(etc) })
		b.ip("link", "set", "lo", "up")
		return b
	}
	w.srv, w.nas, w.pc = mk("srv"), mk("nas"), mk("pc")
	w.hub = w.srv.ns
	w.srv.ip("link", "add", "br0", "type", "bridge")
	w.srv.ip("link", "set", "br0", "up")
	w.vpn, w.wan = &wire{to: map[netip.Addr]*os.File{}}, &wire{to: map[netip.Addr]*os.File{}}
	for i, b := range []*box{w.srv, w.nas, w.pc} {
		plug := func(on *wire, name, addr, bits string) {
			f := tun(t, b.ns, name)
			on.to[netip.MustParseAddr(addr)] = f
			b.ip("addr", "add", addr+bits, "dev", name)
			b.ip("link", "set", name, "mtu", "1400", "up")
		}
		plug(w.wan, "wan0", fmt.Sprintf("198.51.100.%d", i+1), "/24")
		if b == w.srv {
			continue
		}
		plug(w.vpn, "tailscale0", fmt.Sprintf("100.64.0.%d", i+1), "/10")
		port := "p" + b.name
		w.srv.ip("link", "add", port, "type", "veth", "peer", "name", "home0", "netns", b.ns)
		w.srv.ip("link", "set", port, "master", "br0", "up")
		b.ip("addr", "add", fmt.Sprintf("192.168.77.%d/24", i+1), "dev", "home0")
		b.ip("link", "set", "home0", "up")
		sh(t, "tc", "-n", b.ns, "qdisc", "add", "dev", "home0", "root", "tbf", "rate", "400mbit", "burst", "256k", "limit", "2m")
	}
	w.vpn.set(15*time.Millisecond, 100)
	w.wan.set(20*time.Millisecond, 40)
	for _, x := range []*wire{w.vpn, w.wan} {
		for _, f := range x.to {
			go x.carry(f)
		}
	}
	for _, b := range []*box{w.srv, w.nas, w.pc} {
		b.run(dir)
	}
	// the NAS begins the account, the PC joins with a code
	at := w.nas.call("/signin", nil)
	w.nas.call("/follow", url.Values{"to": {w.srv.call("/login", url.Values{"at": {at}})}})
	code := w.nas.call("/invite", nil)
	w.pc.call("/join", url.Values{"code": {code}})
	w.nas.id, w.pc.id = w.nas.call("/id", nil), w.pc.call("/id", nil)
	return w
}

func (b *box) run(dir string) {
	b.t.Helper()
	sock := filepath.Join(dir, b.name+".sock")
	logTo, err := os.Create(filepath.Join(dir, b.name+".log"))
	if err != nil {
		b.t.Fatal(err)
	}
	bin := os.Args[0]
	if v := os.Getenv("BURROW_TEST_OLD_" + b.name); v != "" { // this test built with an older version
		bin = v
	}
	cmd := exec.Command("ip", "netns", "exec", b.ns, bin, "-test.run=^TestNetnsBox$", "-test.timeout=20m")
	cmd.Env = append(os.Environ(), "BURROW_TEST_BOX="+b.name, "BURROW_TEST_SOCK="+sock, "SSL_CERT_FILE="+filepath.Join(dir, "ca.pem"), "BURROW_TEST_KEY="+filepath.Join(dir, "key.pem"),
		"BURROW_CONNECT_URL="+netnsServer, "HTTPS_PROXY=", "HTTP_PROXY=", "https_proxy=", "http_proxy=", "ALL_PROXY=", "all_proxy=")
	cmd.Stdout, cmd.Stderr = logTo, logTo
	if err := cmd.Start(); err != nil {
		b.t.Fatal(err)
	}
	b.t.Cleanup(func() {
		_, _ = b.try("/end", nil)
		_ = cmd.Wait()
		if b.t.Failed() || os.Getenv("BURROW_TEST_LOG") != "" {
			out, _ := os.ReadFile(logTo.Name())
			b.t.Logf("---- %s\n%s", b.name, out)
		}
	})
	b.c = &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", sock)
	}}}
	if err := soon(func() error { _, err := b.try("/", nil); return err }); err != nil {
		b.t.Fatal(b.name, " didn't start: ", err)
	}
}

// home takes b off the home network, or puts it back: its address goes and comes.
func (w *world) home(b *box, up bool) {
	w.t.Helper()
	b.ip("link", "set", "home0", map[bool]string{true: "up", false: "down"}[up])
	if os.Getenv("BURROW_TEST_TOLD") != "" {
		b.call("/other-network", nil)
	}
}

// mute keeps the interface and its address and loses every packet: out of the Wi-Fi's
// reach, or a cable pulled at the far end of a switch.
func (w *world) mute(b *box, on bool) {
	w.t.Helper()
	if on {
		w.srv.ip("link", "set", "p"+b.name, "nomaster")
	} else {
		w.srv.ip("link", "set", "p"+b.name, "master", "br0")
	}
}

// ---------- the process in a namespace ----------

type moveLog struct {
	Bytes int64
	Took  time.Duration
	Gap   time.Duration // the longest time nothing arrived
	First time.Duration // until the first byte
	Links []string      // each way that was used, in order, with when
	Err   string
}

func TestNetnsBox(t *testing.T) {
	role := os.Getenv("BURROW_TEST_BOX")
	if role == "" {
		t.Skip("a part of TestRoutes")
	}
	end := make(chan struct{})
	m := http.NewServeMux()
	m.HandleFunc("/", func(http.ResponseWriter, *http.Request) {})
	m.HandleFunc("/end", func(http.ResponseWriter, *http.Request) { close(end) })
	say := func(pattern string, f func(url.Values) (string, error)) {
		m.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			_ = r.ParseForm()
			s, err := f(r.PostForm)
			if err != nil {
				http.Error(w, err.Error(), 500)
				return
			}
			_, _ = io.WriteString(w, s)
		})
	}
	if role == "srv" {
		s := brokertest.NewTest(t, brokertest.Passwords, func(c *broker.Config) { c.URL, c.Hosts = netnsServer, []string{"connect.test"} })
		s.URL = netnsServer
		crt, err := tls.LoadX509KeyPair(os.Getenv("SSL_CERT_FILE"), os.Getenv("BURROW_TEST_KEY"))
		if err != nil {
			t.Fatal(err)
		}
		var spied spy
		conf := &tls.Config{Certificates: []tls.Certificate{crt}, NextProtos: []string{"h2", "http/1.1"}}
		ln, err := net.Listen("tcp", "198.51.100.1:443")
		if err == nil && os.Getenv("BURROW_TEST_SPY") != "" {
			front := ln
			if ln, err = net.Listen("tcp", "127.0.0.1:0"); err == nil {
				conf.NextProtos = []string{"http/1.1"} // to read what is said
				go spied.stand(front, ln.Addr().String(), conf)
			}
		}
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			_ = s.Serve(context.Background(), ln, conf)
		}()
		s.AddLogin("Ann", "correct horse battery")
		say("/login", func(q url.Values) (string, error) {
			return s.SignInAs(q.Get("at"), "ann", "correct horse battery"), nil
		})
		var mu sync.Mutex
		var seen []string
		say("/pose", func(q url.Values) (string, error) {
			other, _ := brokertest.Cert(t, "stranger")
			ln, err := net.Listen("tcp", q.Get("at"))
			if err != nil {
				return "", err
			}
			go func() {
				for {
					c, err := ln.Accept()
					if err != nil {
						return
					}
					go func() {
						defer c.Close()
						h := ""
						s := tls.Server(c, &tls.Config{GetConfigForClient: func(i *tls.ClientHelloInfo) (*tls.Config, error) { h = i.ServerName; return nil, nil }, Certificates: []tls.Certificate{other}})
						_ = s.Handshake()
						_ = s.SetReadDeadline(time.Now().Add(5 * time.Second))
						b, _ := io.ReadAll(s)
						mu.Lock()
						defer mu.Unlock()
						seen = append(seen, fmt.Sprintf("name %q, %d bytes", h, len(b)))
					}()
				}
			}()
			return "", nil
		})
		say("/posed", func(url.Values) (string, error) {
			mu.Lock()
			defer mu.Unlock()
			for _, s := range seen {
				if s != `name "", 0 bytes` {
					return "", errors.New(s)
				}
			}
			return fmt.Sprintf("%d connections without a name or a byte", len(seen)), nil
		})
		say("/leak", func(url.Values) (string, error) {
			if db, _ := filepath.Glob(s.DBPath + "*"); len(db) > 0 {
				for _, f := range db {
					b, _ := os.ReadFile(f)
					spied.look(b)
				}
			}
			return spied.told()
		})
	} else {
		boxDevice(t, role, say)
	}
	ln, err := net.Listen("unix", os.Getenv("BURROW_TEST_SOCK"))
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = http.Serve(ln, m) }()
	<-end
}

// spy stands before the server and reads all that is said to it and by it.
type spy struct {
	mu    sync.Mutex
	read  int64
	found map[string]bool
}

// look finds the devices' own addresses in b, also in base64.
func (s *spy) look(b []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.found == nil {
		s.found = map[string]bool{}
	}
	s.read += int64(len(b))
	for _, a := range []string{"192.168.77.", "100.64.0.", ":47823"} {
		pats := []string{a}
		for i := range 3 {
			e := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("x", i) + a))
			pats = append(pats, e[(i*8+5)/6:(len(a)+i)*8/6])
		}
		for _, p := range pats {
			if at := bytes.Index(b, []byte(p)); at >= 0 {
				s.found[fmt.Sprintf("%s in %q", a, b[max(0, at-60):min(len(b), at+40)])] = true
			}
		}
	}
}

func (s *spy) told() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.read < 1<<20 {
		return "", fmt.Errorf("only %d bytes were read", s.read)
	}
	return fmt.Sprint(slices.Collect(maps.Keys(s.found))), nil
}

func (s *spy) stand(ln net.Listener, to string, conf *tls.Config) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go func() {
			a := tls.Server(c, conf)
			b, err := tls.Dial("tcp", to, &tls.Config{ServerName: "connect.test", NextProtos: conf.NextProtos})
			if err != nil {
				a.Close()
				return
			}
			pipe := func(to, from net.Conn) {
				defer to.Close()
				defer from.Close()
				buf := make([]byte, 64<<10)
				keep := 0 // what was cut in two is seen too
				for {
					n, err := from.Read(buf[keep:])
					if n > 0 {
						s.look(buf[:keep+n])
						if _, err := to.Write(buf[keep : keep+n]); err != nil {
							return
						}
						k := min(32, keep+n)
						copy(buf, buf[keep+n-k:keep+n])
						keep = k
					}
					if err != nil {
						return
					}
				}
			}
			go pipe(a, b)
			pipe(b, a)
		}()
	}
}

func boxDevice(t *testing.T, role string, say func(string, func(url.Values) (string, error))) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	files := filepath.Join(dir, "Files")
	cfg := Config{Addr: "0.0.0.0:47823", StateDir: state, DataDir: filepath.Join(state, "library"), DropDir: filepath.Join(state, "drop"), ScanInterval: time.Hour}
	for _, d := range []string{cfg.DataDir, cfg.DropDir, files} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	n, err := startNode(ctx, cfg, map[string]string{"nas": "nas"}[role]+map[string]string{"pc": "windows"}[role], true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); n.close() })
	c := n.a.acct
	c.s.Name = role
	if _, err := n.a.shareFolder(files, ""); err != nil {
		t.Fatal(err)
	}
	link := func(id string) string {
		w := httpRecorder{h: http.Header{}}
		r, _ := http.NewRequest("GET", "/api/app/state", nil)
		(&appServer{a: n.a, c: c}).state(&w, r)
		var s appState
		_ = json.Unmarshal(w.b.Bytes(), &s)
		for _, d := range s.Devices {
			if d.ID == id {
				return d.Link
			}
		}
		return ""
	}
	if os.Getenv("BURROW_TEST_TOLD") != "" { // as the Apple apps do, which hear of it from the system
		networkWatched()
	}
	say("/other-network", func(url.Values) (string, error) { networkMoved(); return "", nil })
	say("/signin", func(url.Values) (string, error) {
		if err := soon(func() error { _, err := c.startSignin("password"); return err }); err != nil {
			return "", err
		}
		return c.startSignin("password")
	})
	say("/follow", func(q url.Values) (string, error) {
		resp, err := http.Get(q.Get("to"))
		if err != nil {
			return "", err
		}
		resp.Body.Close()
		return "", soon(func() error { return online(c) })
	})
	say("/invite", func(url.Values) (string, error) {
		code, _, err := c.invite(ctx, time.Hour)
		return code, err
	})
	say("/join", func(q url.Values) (string, error) {
		if err := c.join(ctx, q.Get("code")); err != nil {
			return "", err
		}
		return "", soon(func() error { return online(c) })
	})
	say("/id", func(url.Values) (string, error) { return myID(c), nil })
	say("/sum", func(q url.Values) (string, error) { // what was sent here is whole
		f, err := os.Open(filepath.Join(files, q.Get("name")))
		if err != nil {
			return "", err
		}
		defer f.Close()
		h := sha256.New()
		n, _ := io.Copy(h, f)
		return "", sameSum(h.Sum(nil), n)
	})
	say("/link", func(q url.Values) (string, error) { return link(q.Get("id")), nil })
	say("/presence", func(q url.Values) (string, error) {
		c.mu.Lock()
		defer c.mu.Unlock()
		if d := c.devices[q.Get("id")]; d != nil {
			return strings.Join(d.P.LAN, "\n"), nil
		}
		return "", nil
	})
	say("/make", func(q url.Values) (string, error) {
		b := make([]byte, 1<<20)
		r := rand.NewChaCha8([32]byte{7})
		f, err := os.Create(filepath.Join(files, q.Get("name")))
		if err != nil {
			return "", err
		}
		defer f.Close()
		for range atoiDef(q.Get("mb"), 1) {
			_, _ = r.Read(b)
			if _, err := f.Write(b); err != nil {
				return "", err
			}
		}
		return "", nil
	})
	var moved atomic.Int64
	say("/moved", func(url.Values) (string, error) { return fmt.Sprint(moved.Load()), nil })
	// watched runs one transfer and writes down how it went.
	watched := func(id string, f func(add func(int64)) error) (string, error) {
		var l moveLog
		var mu sync.Mutex
		moved.Store(0)
		start := time.Now()
		last := start
		p, err := c.peer(id)
		if err != nil {
			return "", err
		}
		add := func(n int64) {
			mu.Lock()
			defer mu.Unlock()
			if n > 0 {
				if l.First == 0 {
					l.First = time.Since(start)
				}
				l.Gap = max(l.Gap, time.Since(last))
				last = time.Now()
			}
			l.Bytes += n
			moved.Add(n)
			if k := p.link(); k != "" && (len(l.Links) == 0 || !strings.HasPrefix(l.Links[len(l.Links)-1], k+" ")) {
				l.Links = append(l.Links, fmt.Sprintf("%s at %.1fs", k, time.Since(start).Seconds()))
			}
		}
		if err := f(add); err != nil {
			l.Err = err.Error()
		}
		l.Took = time.Since(start)
		b, _ := json.Marshal(l)
		return string(b), nil
	}
	say("/read", func(q url.Values) (string, error) {
		return watched(q.Get("id"), func(add func(int64)) error {
			s, err := c.peerSide(q.Get("id"))
			if err != nil {
				return err
			}
			s.once, s.away = false, func(string) {}
			fi, err := s.stat(ctx, "Files/"+q.Get("name"))
			if err != nil {
				return err
			}
			r, _ := s.open(ctx, "Files/"+q.Get("name"), fi, 0)
			defer r.Close()
			h := sha256.New()
			b := make([]byte, 64<<10)
			for {
				n, err := r.Read(b)
				h.Write(b[:n])
				add(int64(n))
				if err == io.EOF {
					break
				} else if err != nil {
					return err
				}
			}
			return sameSum(h.Sum(nil), fi.Size())
		})
	})
	say("/send", func(q url.Values) (string, error) {
		return watched(q.Get("id"), func(add func(int64)) error {
			s, err := c.peerSide(q.Get("id"))
			if err != nil {
				return err
			}
			s.once, s.away = false, func(string) {}
			at := filepath.Join(files, q.Get("name"))
			fi, err := os.Stat(at)
			if err != nil {
				return err
			}
			var off int64
			src := &upSource{mark: upMark{Size: fi.Size(), Mtime: fi.ModTime().UnixMilli()}, open: func(off int64) (io.Reader, error) {
				f, err := os.Open(at)
				if err == nil {
					_, err = f.Seek(off, io.SeekStart)
				}
				return f, err
			}, keep: func(m upMark) { add(m.Off - off); off = m.Off }}
			return s.put(ctx, "Files/sent-"+q.Get("name"), src, fi)
		})
	})
}

func sameSum(got []byte, size int64) error {
	h := sha256.New()
	b := make([]byte, 1<<20)
	r := rand.NewChaCha8([32]byte{7})
	for range size >> 20 {
		_, _ = r.Read(b)
		h.Write(b)
	}
	if !bytes.Equal(got, h.Sum(nil)) {
		return errors.New("the file is damaged")
	}
	return nil
}

type httpRecorder struct {
	h http.Header
	b bytes.Buffer
}

func (w *httpRecorder) Header() http.Header         { return w.h }
func (w *httpRecorder) Write(b []byte) (int, error) { return w.b.Write(b) }
func (w *httpRecorder) WriteHeader(int)             {}

// ---------- the scenarios ----------

// move has the PC read name from the NAS, or send it there, while during runs.
func (w *world) move(how, name string, during func(at func(mb int64))) moveLog {
	w.t.Helper()
	type res struct {
		s   string
		err error
	}
	done := make(chan res, 1)
	w.pc.call("/link", url.Values{"id": {w.nas.id}})
	go func() {
		s, err := w.pc.try("/"+how, url.Values{"id": {w.nas.id}, "name": {name}})
		done <- res{s, err}
	}()
	if during != nil {
		time.Sleep(100 * time.Millisecond)
		during(func(mb int64) {
			w.t.Helper()
			if err := soon(func() error {
				if n := atoiDef(w.pc.call("/moved", nil), 0); int64(n) < mb<<20 {
					return fmt.Errorf("only %d bytes moved", n)
				}
				return nil
			}); err != nil {
				w.t.Fatal(err)
			}
		})
	}
	r := <-done
	var l moveLog
	if r.err != nil || json.Unmarshal([]byte(r.s), &l) != nil {
		w.t.Fatal(how, r.s, r.err)
	}
	if l.Err != "" {
		w.t.Error(how, ": ", l.Err)
	}
	w.t.Logf("%-28s %s: %4d MB in %5.1fs = %5.1f MB/s, first byte %4dms, longest silence %5.1fs, %s", w.t.Name()[strings.LastIndex(w.t.Name(), "/")+1:], how, l.Bytes>>20, l.Took.Seconds(), float64(l.Bytes)/1e6/l.Took.Seconds(), l.First.Milliseconds(), l.Gap.Seconds(), strings.Join(l.Links, ", "))
	return l
}

func (l moveLog) last() string {
	if len(l.Links) == 0 {
		return ""
	}
	k, _, _ := strings.Cut(l.Links[len(l.Links)-1], " ")
	return k
}

func (l moveLog) wants(t *testing.T, link string, silence time.Duration) {
	t.Helper()
	if os.Getenv("BURROW_TEST_NETNS") == "before" { // how it was, for the numbers
		return
	}
	if l.last() != link {
		t.Errorf("ended by %v, want %s", l.Links, link)
	}
	if l.Gap > silence {
		t.Errorf("nothing moved for %s", l.Gap)
	}
}

func TestRoutes(t *testing.T) {
	atHome := func(w *world, on bool) { w.home(w.pc, on) }
	for _, c := range []struct {
		name string
		run  func(t *testing.T, w *world)
	}{
		{"everything", func(t *testing.T, w *world) {
			w.nas.call("/make", url.Values{"name": {"a"}, "mb": {"100"}})
			w.move("read", "a", nil).wants(t, "home", 2*time.Second)
		}},
		{"VPN and server", func(t *testing.T, w *world) {
			atHome(w, false)
			w.nas.call("/make", url.Values{"name": {"a"}, "mb": {"60"}})
			w.move("read", "a", nil).wants(t, "tailscale", 2*time.Second)
		}},
		{"server only", func(t *testing.T, w *world) {
			atHome(w, false)
			w.vpn.dead.Store(true)
			w.nas.call("/make", url.Values{"name": {"a"}, "mb": {"30"}})
			w.move("read", "a", nil).wants(t, "relay", 4*time.Second)
		}},
		{"slow VPN", func(t *testing.T, w *world) {
			atHome(w, false)
			w.vpn.set(90*time.Millisecond, 4)
			w.nas.call("/make", url.Values{"name": {"a"}, "mb": {"40"}})
			w.pc.call("/make", url.Values{"name": {"b"}, "mb": {"40"}})
			w.move("read", "a", nil).wants(t, "relay", 4*time.Second)
			w.move("send", "b", nil).wants(t, "relay", 9*time.Second)
		}},
		{"thin VPN, as near", func(t *testing.T, w *world) { // only the amount shows it
			atHome(w, false)
			w.vpn.set(20*time.Millisecond, 4)
			w.nas.call("/make", url.Values{"name": {"a"}, "mb": {"40"}})
			w.move("read", "a", nil).wants(t, "relay", 4*time.Second)
		}},
		{"leaving home", func(t *testing.T, w *world) {
			w.nas.call("/make", url.Values{"name": {"a"}, "mb": {"200"}})
			w.move("read", "a", func(at func(int64)) { at(40); atHome(w, false) }).wants(t, "tailscale", 8*time.Second)
		}},
		{"leaving home, sending", func(t *testing.T, w *world) {
			w.pc.call("/make", url.Values{"name": {"a"}, "mb": {"200"}})
			w.move("send", "a", func(at func(int64)) { at(40); atHome(w, false) }).wants(t, "tailscale", 10*time.Second)
		}},
		{"home goes silent", func(t *testing.T, w *world) {
			w.nas.call("/make", url.Values{"name": {"a"}, "mb": {"200"}})
			w.move("read", "a", func(at func(int64)) { at(40); w.mute(w.pc, true) }).wants(t, "tailscale", 12*time.Second)
		}},
		{"home goes silent, sending", func(t *testing.T, w *world) {
			w.pc.call("/make", url.Values{"name": {"a"}, "mb": {"200"}})
			w.move("send", "a", func(at func(int64)) { at(40); w.mute(w.pc, true) }).wants(t, "tailscale", 14*time.Second)
		}},
		{"coming home from the VPN", func(t *testing.T, w *world) {
			atHome(w, false)
			w.nas.call("/make", url.Values{"name": {"a"}, "mb": {"300"}})
			w.move("read", "a", func(at func(int64)) { at(20); atHome(w, true) }).wants(t, "home", 3*time.Second)
		}},
		{"coming home from the server", func(t *testing.T, w *world) {
			atHome(w, false)
			w.vpn.dead.Store(true)
			w.pc.call("/make", url.Values{"name": {"a"}, "mb": {"200"}})
			w.move("send", "a", func(at func(int64)) { at(10); atHome(w, true) }).wants(t, "home", 9*time.Second)
		}},
		{"VPN gets quicker", func(t *testing.T, w *world) { // it began over a VPN server and then found the straight way
			atHome(w, false)
			w.vpn.set(90*time.Millisecond, 4)
			w.nas.call("/make", url.Values{"name": {"a"}, "mb": {"500"}})
			w.move("read", "a", func(at func(int64)) { at(60); w.vpn.set(5*time.Millisecond, 100) }).wants(t, "tailscale", 4*time.Second)
		}},
		{"two ways just as good", func(t *testing.T, w *world) {
			atHome(w, false)
			w.vpn.set(40*time.Millisecond, 38)
			w.nas.call("/make", url.Values{"name": {"a"}, "mb": {"700"}})
			l := w.move("read", "a", nil)
			l.wants(t, "tailscale", 4*time.Second)
			if len(l.Links) > 1 {
				t.Error("it went to and fro: ", l.Links)
			}
		}},
		{"nothing at all for a while", func(t *testing.T, w *world) {
			w.nas.call("/make", url.Values{"name": {"a"}, "mb": {"100"}})
			w.pc.call("/make", url.Values{"name": {"b"}, "mb": {"100"}})
			for how, name := range map[string]string{"read": "a", "send": "b"} {
				w.move(how, name, func(at func(int64)) {
					at(20)
					w.vpn.dead.Store(true)
					w.wan.dead.Store(true)
					atHome(w, false)
					time.Sleep(12 * time.Second)
					w.wan.dead.Store(false)
				}).wants(t, "relay", 40*time.Second)
				w.vpn.dead.Store(false)
				atHome(w, true)
				time.Sleep(5 * time.Second)
			}
			w.nas.call("/sum", url.Values{"name": {"sent-b"}})
		}},
		{"in and out", func(t *testing.T, w *world) {
			w.nas.call("/make", url.Values{"name": {"a"}, "mb": {"300"}})
			w.pc.call("/make", url.Values{"name": {"b"}, "mb": {"300"}})
			for how, name := range map[string]string{"read": "a", "send": "b"} {
				w.move(how, name, func(at func(int64)) {
					for i := range 4 {
						at(int64(20 + 20*i))
						atHome(w, i%2 == 1)
					}
				}).wants(t, "home", 10*time.Second)
			}
			w.nas.call("/sum", url.Values{"name": {"sent-b"}})
		}},
		{"a stranger's network", func(t *testing.T, w *world) { // where another machine has the NAS's address
			w.srv.ip("link", "add", "br1", "type", "bridge")
			w.srv.ip("addr", "add", "192.168.77.2/24", "dev", "br1")
			w.srv.ip("link", "set", "br1", "up")
			w.srv.call("/pose", url.Values{"at": {"192.168.77.2:47823"}})
			atHome(w, false)
			w.srv.ip("link", "set", "ppc", "master", "br1")
			atHome(w, true)
			w.nas.call("/make", url.Values{"name": {"a"}, "mb": {"30"}})
			w.move("read", "a", nil).wants(t, "tailscale", 4*time.Second)
			w.vpn.dead.Store(true)
			w.move("read", "a", nil).wants(t, "relay", 12*time.Second)
			t.Log("the other machine got: ", w.srv.call("/posed", nil))
			atHome(w, false)
			w.srv.ip("link", "set", "ppc", "master", "br0")
			w.srv.ip("addr", "del", "192.168.77.2/24", "dev", "br1") // else it answers for it at home too
			time.Sleep(3 * time.Second)                              // on the way
			atHome(w, true)
			time.Sleep(10 * time.Second)
			w.move("read", "a", nil).wants(t, "home", 4*time.Second)
			if s := w.srv.call("/leak", nil); s != "[]" {
				t.Error("the server knows ", s)
			}
		}},
		{"what it costs", func(t *testing.T, w *world) { // two ways that are about as good, for minutes
			atHome(w, false)
			w.vpn.set(20*time.Millisecond, 40)
			w.nas.call("/make", url.Values{"name": {"a"}, "mb": {"1"}})
			w.move("read", "a", nil)
			id := url.Values{"id": {w.nas.id}}
			for _, c := range []struct {
				what string
				do   func()
			}{{"nobody looks", func() {}}, {"the app is open", func() { w.pc.call("/link", id) }}, {"files are opened all the time", func() { w.move("read", "a", nil) }}} {
				v, s, links := w.vpn.bytes.Load(), w.wan.bytes.Load(), map[string]bool{}
				for end := time.Now().Add(150 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Second) {
					c.do()
					if c.what != "nobody looks" {
						links[w.pc.call("/link", id)] = true
					}
				}
				t.Logf("%-30s VPN %6.1f KB, internet %6.1f KB in 150 s, by %v", c.what, float64(w.vpn.bytes.Load()-v)/1e3, float64(w.wan.bytes.Load()-s)/1e3, links)
				if len(links) > 1 {
					t.Error("it goes to and fro")
				}
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if strings.Contains(c.name, "stranger") {
				t.Setenv("BURROW_TEST_SPY", "1")
			}
			c.run(t, newWorld(t))
		})
	}
}
