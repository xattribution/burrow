package direct

import (
	"context"
	"net"
	"os"
	"sync"
	"time"

	"golang.org/x/net/quic"
)

// conn is a QUIC connection with one stream, as a net.Conn. Each has its own congestion
// control, so several of them are several flows, as with TCP.
type conn struct {
	s    *Socket
	c    *quic.Conn
	st   *quic.Stream
	r, w deadline
	wmu  sync.Mutex
	once sync.Once
}

func (s *Socket) conn(c *quic.Conn, st *quic.Stream) *conn {
	s.used(1)
	return &conn{s: s, c: c, st: st}
}

// deadline is a context that ends when the net.Conn's deadline does. Setting one also
// reaches a call that is waiting.
type deadline struct {
	mu     sync.Mutex
	ctx    context.Context
	cancel context.CancelFunc
	timer  *time.Timer
}

func (d *deadline) now() context.Context {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.ctx == nil {
		d.ctx, d.cancel = context.WithCancel(context.Background())
	}
	return d.ctx
}

func (d *deadline) set(t time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.timer != nil {
		d.timer.Stop()
		d.timer = nil
	}
	if d.ctx == nil || d.ctx.Err() != nil {
		d.ctx, d.cancel = context.WithCancel(context.Background())
	}
	switch left := time.Until(t); {
	case t.IsZero():
	case left <= 0:
		d.cancel()
	default:
		d.timer = time.AfterFunc(left, d.cancel)
	}
}

func timedOut(ctx context.Context, err error) error {
	if err != nil && ctx.Err() != nil {
		return os.ErrDeadlineExceeded
	}
	return err
}

func (c *conn) Read(p []byte) (int, error) {
	ctx := c.r.now()
	c.st.SetReadContext(ctx)
	n, err := c.st.Read(p)
	return n, timedOut(ctx, err)
}

func (c *conn) Write(p []byte) (int, error) {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	ctx := c.w.now()
	c.st.SetWriteContext(ctx)
	n, err := c.st.Write(p)
	if err == nil {
		err = c.st.Flush()
	}
	return n, timedOut(ctx, err)
}

func (c *conn) Close() error {
	c.once.Do(func() {
		c.w.set(time.Unix(1, 0))
		c.r.set(time.Unix(1, 0))
		go func() {
			defer c.s.used(-1)
			c.wmu.Lock()
			defer c.wmu.Unlock()
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second) // for the last bytes to arrive
			defer cancel()
			c.st.SetWriteContext(ctx)
			_ = c.st.CloseRead()
			_ = c.st.Close()
			c.c.Abort(nil)
		}()
	})
	return nil
}

func (c *conn) LocalAddr() net.Addr                { return net.UDPAddrFromAddrPort(c.c.LocalAddr()) }
func (c *conn) RemoteAddr() net.Addr               { return net.UDPAddrFromAddrPort(c.c.RemoteAddr()) }
func (c *conn) SetDeadline(t time.Time) error      { c.r.set(t); c.w.set(t); return nil }
func (c *conn) SetReadDeadline(t time.Time) error  { c.r.set(t); return nil }
func (c *conn) SetWriteDeadline(t time.Time) error { c.w.set(t); return nil }
