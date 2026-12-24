// Package direct connects two computers that are both behind a router, without either
// of them opening a port: each asks a STUN server how its socket looks from outside,
// they swap those addresses over a connection they already have, and send to each other
// at the same moment, so that each router takes the other's packets for answers. Then
// QUIC runs on the same sockets, and gives out ordinary connections.
//
// Some routers give a socket another port for every address it talks to. If both ends
// have one of those, this can't work and Punch says so.
package direct

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"math/big"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/quic"
)

const (
	TokenLen = 16
	MaxAddrs = 12 // of one end; more are ignored

	punchFor   = 8 * time.Second
	punchEvery = 150 * time.Millisecond
	idle       = 20 * time.Second
	window     = 4 << 20 // what one connection may have on its way
	alpn       = "burrow-direct/1 "
	magic      = 0x2112A442 // STUN's
)

// ErrNoPath: the two routers don't let these sockets reach each other.
var ErrNoPath = errors.New("no direct way between the two networks")

// Socket is one UDP socket, for asking STUN servers, punching and QUIC at once.
type Socket struct {
	c   *net.UDPConn
	ep  *quic.Endpoint
	pin string
	in  chan net.Conn
	end chan struct{}

	mu     sync.Mutex
	stun   map[[12]byte]chan netip.AddrPort
	tokens map[[TokenLen]byte]*punch
	last   time.Time // a connection was made or used
	conns  int
}

type punch struct {
	heard chan netip.AddrPort // where the other end's packets came from
	ends  time.Time
}

// Open makes a socket. One that listens takes connections from whoever has a token that
// Expect was told of.
func Open(listen bool) (*Socket, error) {
	c, err := net.ListenUDP("udp", nil)
	if err != nil {
		return nil, err
	}
	_ = c.SetReadBuffer(4 << 20)
	_ = c.SetWriteBuffer(4 << 20)
	s := &Socket{c: c, in: make(chan net.Conn), end: make(chan struct{}), stun: map[[12]byte]chan netip.AddrPort{}, tokens: map[[TokenLen]byte]*punch{}, last: time.Now()}
	var conf *quic.Config
	if listen {
		cert, pin, err := selfSigned()
		if err != nil {
			c.Close()
			return nil, err
		}
		s.pin = pin
		conf = config(&tls.Config{Certificates: []tls.Certificate{cert}, GetConfigForClient: func(h *tls.ClientHelloInfo) (*tls.Config, error) {
			for _, p := range h.SupportedProtos {
				if t, ok := strings.CutPrefix(p, alpn); ok && s.expected(t) {
					return &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}, NextProtos: []string{p}}, nil
				}
			}
			return nil, errors.New("not expected")
		}})
	}
	if s.ep, err = quic.NewEndpoint(packets{c, s}, conf); err != nil {
		c.Close()
		return nil, err
	}
	if listen {
		go s.acceptLoop()
	}
	return s, nil
}

func config(t *tls.Config) *quic.Config {
	t.MinVersion = tls.VersionTLS13
	return &quic.Config{TLSConfig: t, MaxBidiRemoteStreams: 1, MaxUniRemoteStreams: -1, MaxStreamReadBufferSize: window, MaxStreamWriteBufferSize: 512 << 10,
		MaxConnReadBufferSize: window, MaxIdleTimeout: idle, KeepAlivePeriod: 5 * time.Second, HandshakeTimeout: 8 * time.Second}
}

func selfSigned() (tls.Certificate, string, error) {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	t := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-24 * time.Hour), NotAfter: time.Now().Add(365 * 24 * time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, t, t, &k.PublicKey, k)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: k}, Pin(der), err
}

// Pin is how a certificate is named to the other end.
func Pin(der []byte) string {
	sum := sha256.Sum256(der)
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// Pin of the certificate this socket answers with.
func (s *Socket) Pin() string { return s.pin }

func (s *Socket) Close() {
	s.mu.Lock()
	select {
	case <-s.end:
		s.mu.Unlock()
		return
	default:
		close(s.end)
	}
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	_ = s.ep.Close(ctx)
	_ = s.c.Close()
}

// Idle is how long nobody has used the socket.
func (s *Socket) Idle() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conns > 0 {
		return 0
	}
	return time.Since(s.last)
}

func (s *Socket) used(d int) {
	s.mu.Lock()
	s.conns += d
	s.last = time.Now()
	s.mu.Unlock()
}

// ---- the packets that aren't QUIC's: their second bit is 0, QUIC's is 1 ----

const punchByte, answerByte = 0x05, 0x06

type packets struct {
	*net.UDPConn
	s *Socket
}

func unmap(a netip.AddrPort) netip.AddrPort { return netip.AddrPortFrom(a.Addr().Unmap(), a.Port()) }

func (p packets) ReadFrom(b []byte) (int, net.Addr, error) {
	for {
		n, from, err := p.ReadFromUDPAddrPort(b)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return 0, nil, err
			}
			time.Sleep(time.Millisecond) // Windows reports here that some earlier packet wasn't wanted
			continue
		}
		from = unmap(from)
		if n > 0 && b[0]&0x40 != 0 {
			return n, net.UDPAddrFromAddrPort(from), nil
		}
		p.s.other(b[:n], from)
	}
}

func (s *Socket) other(b []byte, from netip.AddrPort) {
	switch {
	case len(b) == 1+TokenLen && (b[0] == punchByte || b[0] == answerByte):
		s.mu.Lock()
		p := s.tokens[[TokenLen]byte(b[1:])]
		s.mu.Unlock()
		if p == nil {
			return
		}
		if b[0] == punchByte { // it got through to us; an answer tells the other end, from the way it came
			_, _ = s.c.WriteToUDPAddrPort(append([]byte{answerByte}, b[1:]...), from)
			return
		}
		select {
		case p.heard <- from:
		default:
		}
	case len(b) >= 20 && binary.BigEndian.Uint32(b[4:]) == magic && binary.BigEndian.Uint16(b) == 0x0101:
		id := [12]byte(b[8:20])
		s.mu.Lock()
		ch := s.stun[id]
		delete(s.stun, id)
		s.mu.Unlock()
		if a, ok := mapped(b); ok && ch != nil {
			ch <- a
		}
	}
}

// mapped reads the XOR-MAPPED-ADDRESS of a STUN answer.
func mapped(b []byte) (netip.AddrPort, bool) {
	id := b[4:20] // the magic and the id, which IPv6 addresses are mixed with
	for a := b[20:]; len(a) >= 4; {
		kind, n := binary.BigEndian.Uint16(a), int(binary.BigEndian.Uint16(a[2:]))
		if len(a) < 4+n {
			break
		}
		if v := a[4 : 4+n]; kind == 0x0020 && (n == 8 || n == 20) {
			ip := slices.Clone(v[4:])
			for i := range ip {
				ip[i] ^= id[i]
			}
			addr, ok := netip.AddrFromSlice(ip)
			return netip.AddrPortFrom(addr.Unmap(), binary.BigEndian.Uint16(v[2:])^(magic>>16)), ok
		}
		a = a[min(4+(n+3)&^3, len(a)):]
	}
	return netip.AddrPort{}, false
}

func (s *Socket) ask(ctx context.Context, server string) (netip.AddrPort, bool) {
	ua, err := net.DefaultResolver.LookupNetIP(ctx, "ip", hostOnly(server))
	_, port, perr := net.SplitHostPort(server)
	n, nerr := net.LookupPort("udp", port)
	if err != nil || perr != nil || nerr != nil || len(ua) == 0 {
		return netip.AddrPort{}, false
	}
	var id [12]byte
	_, _ = rand.Read(id[:])
	req := binary.BigEndian.AppendUint32([]byte{0, 1, 0, 0}, magic)
	req = append(req, id[:]...)
	ch := make(chan netip.AddrPort, 4)
	t := time.NewTicker(300 * time.Millisecond)
	defer t.Stop()
	defer func() {
		s.mu.Lock()
		delete(s.stun, id)
		s.mu.Unlock()
	}()
	for {
		s.mu.Lock()
		s.stun[id] = ch
		s.mu.Unlock()
		for _, a := range ua {
			_, _ = s.c.WriteToUDPAddrPort(req, netip.AddrPortFrom(a.Unmap(), uint16(n)))
		}
		select {
		case a := <-ch:
			return a, true
		case <-t.C:
		case <-ctx.Done():
			return netip.AddrPort{}, false
		}
	}
}

func hostOnly(s string) string {
	h, _, err := net.SplitHostPort(s)
	if err != nil {
		return s
	}
	return h
}

// Addrs is where this socket may be reached: as the STUN servers see it, and on its own
// networks. ok is false when no server answered.
func (s *Socket) Addrs(ctx context.Context, servers []string) (out []string, ok bool) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	add := func(a netip.AddrPort) {
		if x := a.String(); usable(a) && !slices.Contains(out, x) && len(out) < MaxAddrs {
			out = append(out, x)
		}
	}
	got := make(chan netip.AddrPort, len(servers))
	for _, x := range servers {
		go func() {
			a, _ := s.ask(ctx, x)
			got <- a
		}()
	}
	for range servers {
		if a := <-got; a.IsValid() {
			add(a)
			ok = true
			break // one is enough
		}
	}
	port := s.c.LocalAddr().(*net.UDPAddr).AddrPort().Port()
	for _, ip := range HostAddrs() {
		add(netip.AddrPortFrom(ip, port))
	}
	return out, ok
}

// HostAddrs are this computer's own addresses that someone else could use.
func HostAddrs() (out []netip.Addr) {
	for _, n := range hostNets() {
		out = append(out, n.Addr())
	}
	return out
}

func hostNets() (out []netip.Prefix) {
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 || strings.HasPrefix(i.Name, "docker") || strings.HasPrefix(i.Name, "br-") || strings.HasPrefix(i.Name, "veth") {
			continue
		}
		as, _ := i.Addrs()
		for _, x := range as {
			if n, ok := x.(*net.IPNet); ok {
				if a, ok := netip.AddrFromSlice(n.IP); ok && a.Unmap().IsGlobalUnicast() {
					bits, _ := n.Mask.Size()
					out = append(out, netip.PrefixFrom(a.Unmap(), bits))
				}
			}
		}
	}
	return out
}

var shared = netip.MustParsePrefix("100.64.0.0/10") // behind a provider's own router, or in a private network over the internet

// Askable leaves the addresses a stranger may have packets sent to: public ones, and
// private ones in a network this computer is in itself. Each counts once.
func Askable(addrs []string) (out []string) {
	nets := hostNets()
	for _, s := range addrs {
		ap, err := netip.ParseAddrPort(s)
		if ap = unmap(ap); err != nil || !usable(ap) || ap.Addr().IsLoopback() || ap.Addr().Zone() != "" || slices.Contains(out, ap.String()) {
			continue
		}
		if a := ap.Addr(); !(a.IsPrivate() || shared.Contains(a)) || slices.ContainsFunc(nets, func(n netip.Prefix) bool { return n.Contains(a) && !broadcast(n, a) }) {
			out = append(out, ap.String())
		}
	}
	return out
}

func broadcast(n netip.Prefix, a netip.Addr) bool {
	if !a.Is4() || n.Bits() >= 31 {
		return false
	}
	b := a.As4()
	host := uint32(1)<<(32-n.Bits()) - 1
	return binary.BigEndian.Uint32(b[:])&host == host
}

func usable(a netip.AddrPort) bool {
	return a.IsValid() && a.Port() != 0 && (a.Addr().IsGlobalUnicast() || a.Addr().IsLoopback())
}

// NewToken names one attempt of two ends to reach each other.
func NewToken() string {
	b := make([]byte, TokenLen)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func parseToken(t string) (k [TokenLen]byte, ok bool) {
	b, err := hex.DecodeString(t)
	if err != nil || len(b) != TokenLen {
		return k, false
	}
	return [TokenLen]byte(b), true
}

func (s *Socket) expected(t string) bool {
	k, ok := parseToken(t)
	if !ok {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for x := range s.tokens {
		if subtle.ConstantTimeCompare(x[:], k[:]) == 1 {
			return true
		}
	}
	return false
}

// Expect lets the holder of token in for as long as ttl, and sends to its addresses for
// a few seconds, which is what opens this end's router.
func (s *Socket) Expect(token string, addrs []string, ttl time.Duration) error {
	k, ok := parseToken(token)
	if !ok {
		return errors.New("bad token")
	}
	s.mu.Lock()
	for x, p := range s.tokens {
		if time.Now().After(p.ends) {
			delete(s.tokens, x)
		}
	}
	if len(s.tokens) >= 1024 {
		s.mu.Unlock()
		return errors.New("too many at once")
	}
	s.tokens[k] = &punch{heard: make(chan netip.AddrPort, 1), ends: time.Now().Add(ttl)}
	s.last = time.Now()
	s.mu.Unlock()
	go s.send(context.Background(), k, addrs)
	return nil
}

func (s *Socket) send(ctx context.Context, k [TokenLen]byte, addrs []string) {
	var to []netip.AddrPort
	for _, a := range addrs[:min(len(addrs), MaxAddrs)] {
		if ap, err := netip.ParseAddrPort(a); err == nil && usable(ap) {
			to = append(to, unmap(ap))
		}
	}
	b := append([]byte{punchByte}, k[:]...)
	t := time.NewTicker(punchEvery)
	defer t.Stop()
	for end := time.Now().Add(punchFor); time.Now().Before(end); {
		for _, a := range to {
			_, _ = s.c.WriteToUDPAddrPort(b, a)
		}
		select {
		case <-t.C:
		case <-ctx.Done():
			return
		case <-s.end:
			return
		}
	}
}

// Punch looks for a way to the other end, which must have been told token and this
// socket's addresses just now. It returns the address that answered.
func (s *Socket) Punch(ctx context.Context, token string, addrs []string) (string, error) {
	k, ok := parseToken(token)
	if !ok {
		return "", errors.New("bad token")
	}
	p := &punch{heard: make(chan netip.AddrPort, 1)}
	s.mu.Lock()
	s.tokens[k] = p
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, punchFor)
	defer cancel()
	go s.send(ctx, k, addrs)
	select {
	case a := <-p.heard:
		return a.String(), nil
	case <-ctx.Done():
		return "", ErrNoPath
	}
}

// Dial makes one connection to an address Punch found. pin is the certificate that
// has to answer.
func (s *Socket) Dial(ctx context.Context, addr, token, pin string) (net.Conn, error) {
	c, err := s.ep.Dial(ctx, "udp", addr, config(&tls.Config{NextProtos: []string{alpn + token}, InsecureSkipVerify: true, // #nosec: replaced by the pin
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 1 && Pin(cs.PeerCertificates[0].Raw) == pin {
				return nil
			}
			return errors.New("not the device we're looking for")
		}}))
	if err != nil {
		return nil, err
	}
	st, err := c.NewStream(ctx)
	if err != nil {
		c.Abort(nil)
		return nil, err
	}
	return s.conn(c, st), nil
}

func (s *Socket) acceptLoop() {
	for {
		c, err := s.ep.Accept(context.Background())
		if err != nil {
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			st, err := c.AcceptStream(ctx)
			if err != nil {
				c.Abort(nil)
				return
			}
			nc := s.conn(c, st)
			select {
			case s.in <- nc:
			case <-s.end:
				nc.Close()
			}
		}()
	}
}

// Accept, Close and Addr make the socket a net.Listener.
func (s *Socket) Accept() (net.Conn, error) {
	select {
	case c := <-s.in:
		return c, nil
	case <-s.end:
		return nil, net.ErrClosed
	}
}

// Listener is the socket for an http.Server, which closes what it is given.
func (s *Socket) Listener() net.Listener { return listener{s} }

type listener struct{ s *Socket }

func (l listener) Accept() (net.Conn, error) { return l.s.Accept() }
func (l listener) Close() error              { l.s.Close(); return nil }
func (l listener) Addr() net.Addr            { return l.s.c.LocalAddr() }
