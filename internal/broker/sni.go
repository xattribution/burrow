package broker

import (
	"bytes"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"time"
)

// One port for everything: the first TLS message names the host a client wants.
// The server's own name goes to its HTTP server, a share hostname goes to that
// device, and anything else is closed.

const (
	helloTimeout = 10 * time.Second
	helloMax     = 64 << 10
)

type sniListener struct {
	net.Listener
	s    *Server
	ch   chan net.Conn
	done chan struct{}
	once sync.Once
}

func (l *sniListener) acceptLoop() {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			select {
			case <-l.done:
				return
			default:
			}
			if errors.Is(err, net.ErrClosed) {
				l.Close()
				return
			}
			time.Sleep(50 * time.Millisecond) // out of file handles, most likely
			continue
		}
		// counted before anything is read, so opening connections and saying nothing
		// can't use up the server from one address
		key := "from " + ipBucket(connIP(c))
		if !l.s.conns.take(key, l.s.cfg.Limits.AddressConns) {
			c.Close()
			continue
		}
		if !l.s.conns.take("", l.s.cfg.Limits.Conns) {
			l.s.conns.drop(key)
			c.Close()
			continue
		}
		// those that haven't said a name yet get a small share, or a few machines that
		// connect and stay silent could keep everyone else out
		if !l.s.conns.take("silent "+key, silentConns) {
			l.s.conns.drop(key)
			l.s.conns.drop("")
			c.Close()
			continue
		}
		go l.sort(&countedConn{Conn: c, drop: func() { l.s.conns.drop(""); l.s.conns.drop(key) }}, func() { l.s.conns.drop("silent " + key) })
	}
}

// sort runs per connection, so a slow client can't hold up accepting others.
func (l *sniListener) sort(c net.Conn, spoke func()) {
	_ = c.SetDeadline(time.Now().Add(helloTimeout))
	name, hello, err := peekHello(c)
	spoke()
	if err != nil {
		c.Close()
		return
	}
	_ = c.SetDeadline(time.Time{})
	if name == l.s.url.Hostname() || (name == "" && loopbackName(l.s.url.Hostname())) {
		select {
		case l.ch <- buffered{c, io.MultiReader(bytes.NewReader(hello), c)}:
		case <-l.done:
			c.Close()
		}
		return
	}
	l.s.passthrough(c, hello, name)
}

func (l *sniListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.ch:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *sniListener) Close() error {
	var err error
	l.once.Do(func() {
		close(l.done)
		err = l.Listener.Close()
	})
	return err
}

type countedConn struct {
	net.Conn
	drop func()
	once sync.Once
}

func (c *countedConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(c.drop)
	return err
}

func (c *countedConn) CloseWrite() error {
	if t, ok := c.Conn.(*net.TCPConn); ok {
		return t.CloseWrite()
	}
	return c.Close()
}

// silentConns is how many connections one address may have that sent no ClientHello yet.
const silentConns = 32

var errGotHello = errors.New("got it")

// peekHello reads a ClientHello, however many packets and records it spans, and
// returns the name in it and every byte read. Go's own TLS code does the parsing;
// it never gets to answer.
func peekHello(c net.Conn) (name string, raw []byte, err error) {
	var buf bytes.Buffer
	got := false
	in := readOnly{Conn: c, r: io.TeeReader(io.LimitReader(c, helloMax), &buf)}
	err = tls.Server(in, &tls.Config{GetConfigForClient: func(h *tls.ClientHelloInfo) (*tls.Config, error) {
		got, name = true, strings.ToLower(strings.TrimSuffix(h.ServerName, "."))
		return nil, errGotHello
	}}).Handshake()
	if !got {
		return "", nil, err
	}
	return name, buf.Bytes(), nil
}

type readOnly struct {
	net.Conn
	r io.Reader
}

func (c readOnly) Read(p []byte) (int, error)     { return c.r.Read(p) }
func (readOnly) Write(p []byte) (int, error)      { return 0, io.ErrClosedPipe }
func (readOnly) Close() error                     { return nil }
func (readOnly) SetDeadline(time.Time) error      { return nil }
func (readOnly) SetReadDeadline(time.Time) error  { return nil }
func (readOnly) SetWriteDeadline(time.Time) error { return nil }
