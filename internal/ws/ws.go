// Package ws carries a stream of bytes over a WebSocket (RFC 6455). Some proxies,
// Cloudflare's among them, pass on no other kind of upgraded connection. It is only what
// a tunnel needs: binary messages whose borders mean nothing, answers to pings, and a
// close. Extensions, text and subprotocols are left out.
package ws

import (
	"bufio"
	"crypto/rand"
	"crypto/sha1" // #nosec: the handshake asks for it, and nothing is kept secret by it
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	opMore   = 0x0
	opBinary = 0x2
	opClose  = 0x8
	opPing   = 0x9
	opPong   = 0xA

	maxHead  = 14
	maxFrame = 64 << 10 // what is written goes out in messages of at most this size
)

var errFrame = errors.New("websocket: the other side doesn't keep to the protocol")

// Key is a new value for Sec-WebSocket-Key.
func Key() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return base64.StdEncoding.EncodeToString(b[:])
}

// Accept is the Sec-WebSocket-Accept that answers key.
func Accept(key string) string {
	h := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11")) // #nosec
	return base64.StdEncoding.EncodeToString(h[:])
}

// Offer makes r ask for a WebSocket and returns the key, for Answered.
func Offer(r *http.Request) string {
	k := Key()
	r.Header.Set("Connection", "Upgrade")
	r.Header.Set("Upgrade", "websocket")
	r.Header.Set("Sec-WebSocket-Version", "13")
	r.Header.Set("Sec-WebSocket-Key", k)
	return k
}

// Answered: a 101 with these headers accepts the offer made with key.
func Answered(h http.Header, key string) bool {
	return Has(h, "Connection", "upgrade") && Has(h, "Upgrade", "websocket") && h.Get("Sec-WebSocket-Accept") == Accept(key) &&
		h.Get("Sec-WebSocket-Extensions") == "" && h.Get("Sec-WebSocket-Protocol") == ""
}

// Offered returns the key of a request that asks for a WebSocket this package can speak.
func Offered(r *http.Request) (key string, ok bool) {
	key = r.Header.Get("Sec-WebSocket-Key")
	b, err := base64.StdEncoding.DecodeString(key)
	return key, err == nil && len(b) == 16 && r.Method == http.MethodGet && r.ProtoMajor == 1 && r.ProtoAtLeast(1, 1) &&
		Has(r.Header, "Connection", "upgrade") && Has(r.Header, "Upgrade", "websocket") && r.Header.Get("Sec-WebSocket-Version") == "13"
}

// Has looks for a word in a header that is a list.
func Has(h http.Header, name, want string) bool {
	for _, v := range h.Values(name) {
		for f := range strings.SplitSeq(v, ",") {
			if strings.EqualFold(strings.TrimSpace(f), want) {
				return true
			}
		}
	}
	return false
}

// Conn is the stream over an upgraded connection. One goroutine may read while others write.
type Conn struct {
	net.Conn
	r      *bufio.Reader
	client bool // the client's frames are masked, the server's never

	// of the frame being read
	left    uint64
	mask    [4]byte
	masked  int // how far into the mask
	inMsg   bool
	readErr error

	wmu    sync.Mutex
	buf    []byte
	closed bool // a close went out, so nothing may follow

	pmu     sync.Mutex
	pong    []byte // the newest ping's, to be answered
	ponging bool
	once    sync.Once
}

func New(c net.Conn, client bool) *Conn {
	return &Conn{Conn: c, r: bufio.NewReaderSize(c, 32<<10), client: client, buf: make([]byte, maxHead+maxFrame)}
}

func (c *Conn) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for c.left == 0 {
		if c.readErr == nil {
			c.readErr = c.next()
		}
		if c.readErr != nil {
			return 0, c.readErr
		}
	}
	if uint64(len(p)) > c.left {
		p = p[:c.left]
	}
	n, err := c.r.Read(p)
	c.left -= uint64(n) // #nosec: never more than left
	if !c.client {
		c.masked = xor(p[:n], c.mask, c.masked)
	}
	if err == io.EOF {
		err = io.ErrUnexpectedEOF
	}
	return n, err
}

// next reads frame heads up to one with data, and deals with the control frames between.
func (c *Conn) next() error {
	var h [8]byte
	if _, err := io.ReadFull(c.r, h[:2]); err != nil {
		return err
	}
	fin, op, masked, n := h[0]&0x80 != 0, h[0]&0x0f, h[1]&0x80 != 0, uint64(h[1]&0x7f)
	if h[0]&0x70 != 0 || masked == c.client {
		return c.fail()
	}
	if op >= opClose && (!fin || n > 125) {
		return c.fail()
	}
	switch n {
	case 126:
		if _, err := io.ReadFull(c.r, h[:2]); err != nil {
			return cut(err)
		}
		if n = uint64(binary.BigEndian.Uint16(h[:])); n < 126 {
			return c.fail()
		}
	case 127:
		if _, err := io.ReadFull(c.r, h[:8]); err != nil {
			return cut(err)
		}
		if n = binary.BigEndian.Uint64(h[:]); n <= 0xffff || n>>63 != 0 {
			return c.fail()
		}
	}
	if masked {
		if _, err := io.ReadFull(c.r, c.mask[:]); err != nil {
			return cut(err)
		}
		c.masked = 0
	}
	switch op {
	case opBinary, opMore:
		if (op == opMore) != c.inMsg {
			return c.fail()
		}
		c.inMsg, c.left = !fin, n
		return nil
	case opClose, opPing, opPong:
	default:
		return c.fail()
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(c.r, b); err != nil {
		return cut(err)
	}
	if masked {
		xor(b, c.mask, 0)
	}
	switch op {
	case opPing:
		c.answer(b)
	case opClose:
		if n == 1 {
			return c.fail()
		}
		go c.sayClose(b[:min(n, 2)])
		return io.EOF
	}
	return nil
}

func cut(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}

func (c *Conn) fail() error {
	go c.sayClose([]byte{1002 >> 8, 1002 & 0xff})
	return errFrame
}

// answer sends a pong from the side: a reader that waits for a writer could wait forever,
// when the other end does the same. Only the newest ping needs an answer.
func (c *Conn) answer(b []byte) {
	c.pmu.Lock()
	defer c.pmu.Unlock()
	c.pong = b
	if c.ponging {
		return
	}
	c.ponging = true
	go func() {
		for {
			c.pmu.Lock()
			b := c.pong
			c.pong = nil
			if b == nil {
				c.ponging = false
				c.pmu.Unlock()
				return
			}
			c.pmu.Unlock()
			c.wmu.Lock()
			_ = c.frame(opPong, b)
			c.wmu.Unlock()
		}
	}()
}

func (c *Conn) Write(p []byte) (int, error) {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	done := 0
	for len(p) > 0 {
		n := min(len(p), maxFrame)
		if err := c.frame(opBinary, p[:n]); err != nil {
			return done, err
		}
		done += n
		p = p[n:]
	}
	return done, nil
}

// frame writes one whole message in one go. The caller holds wmu.
func (c *Conn) frame(op byte, p []byte) error {
	if c.closed {
		return net.ErrClosed
	}
	b := append(c.buf[:0], 0x80|op)
	var bit byte
	if c.client {
		bit = 0x80
	}
	switch n := len(p); {
	case n < 126:
		b = append(b, bit|byte(n))
	case n <= 0xffff:
		b = binary.BigEndian.AppendUint16(append(b, bit|126), uint16(n)) // #nosec: just checked
	default:
		b = binary.BigEndian.AppendUint64(append(b, bit|127), uint64(n))
	}
	var mask [4]byte
	if c.client {
		_, _ = rand.Read(mask[:])
		b = append(b, mask[:]...)
	}
	at := len(b)
	b = append(b, p...)
	if c.client {
		xor(b[at:], mask, 0)
	}
	if op == opClose {
		c.closed = true
	}
	_, err := c.Conn.Write(b)
	return err
}

func (c *Conn) sayClose(code []byte) {
	if c.wmu.TryLock() { // a writer that is stuck means there is nobody to tell
		defer c.wmu.Unlock()
		_ = c.frame(opClose, code)
	}
}

// Close says goodbye if that takes no time, and hangs up.
func (c *Conn) Close() error {
	var err error
	c.once.Do(func() {
		said := make(chan struct{})
		go func() { defer close(said); c.sayClose([]byte{1000 >> 8, 1000 & 0xff}) }()
		t := time.NewTimer(250 * time.Millisecond)
		defer t.Stop()
		select {
		case <-said:
		case <-t.C:
		}
		err = c.Conn.Close()
	})
	return err
}

// xor masks or unmasks b, which begins at the given place in the mask, and returns the
// place after it.
func xor(b []byte, mask [4]byte, at int) int {
	var m [1024]byte
	for i := range min(len(b), len(m)) {
		m[i] = mask[(at+i)&3]
	}
	for len(b) > 0 {
		n := min(len(b), len(m)) // a multiple of 4 until the last
		subtle.XORBytes(b[:n], b[:n], m[:n])
		b, at = b[n:], at+n
	}
	return at & 3
}

// Switch is the answer that accepts an offer with key.
func Switch(key string) string {
	return fmt.Sprintf("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Accept: %s\r\n\r\n", Accept(key))
}
