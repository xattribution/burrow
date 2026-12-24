package send

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"burrow/internal/channel"
	"burrow/internal/receive"
)

const (
	stallAfter = 45 * time.Second // nothing went out for this long: the connection is dead
	replyAfter = 4 * time.Minute  // a proxy may hold a request back until it has all of it
)

// Fatal ends the whole transfer: trying again won't help until someone does something.
type Fatal struct{ Msg string }

func (e *Fatal) Error() string { return e.Msg }

// refused is an answer from the server itself about one request.
type refused struct {
	Code int
	Msg  string
}

func (e *refused) Error() string { return e.Msg }

// httpError is an answer from something on the way, or a server that is just starting.
type httpError struct{ code int }

func (e *httpError) Error() string { return fmt.Sprintf("the server answered with error %d", e.code) }

var errTooBig = errors.New("a proxy in front of the server doesn't let requests this large through")

// client makes requests to one link through the encrypted channel. The certificate
// isn't checked because it wouldn't add anything: only a server that has the key from
// the code can take part in the channel, and everything goes inside that.
type client struct {
	code receive.Code
	hc   *http.Client

	setup sync.Mutex
	sess  *channel.Session
	ends  time.Time // our clock
	msg   atomic.Uint64
	info  receive.Info
}

func newClient(code receive.Code, conns int) *client {
	d := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 15 * time.Second}
	return &client{code: code, hc: &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, DialContext: d.DialContext,
			TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: true}, // #nosec: see above
			TLSNextProto:    map[string]func(string, *tls.Conn) http.RoundTripper{},              // a connection for each stream: HTTP/2 would put all of them on one
			MaxIdleConns:    conns, MaxIdleConnsPerHost: conns, IdleConnTimeout: 90 * time.Second, TLSHandshakeTimeout: 15 * time.Second,
			WriteBufferSize: 128 << 10, ReadBufferSize: 16 << 10}}}
}

var linkStates = map[string]string{
	"expired":     "This link has ended. Ask for a new one.",
	"revoked":     "This link was turned off. Ask for a new one.",
	"missing":     "The folder these files go to isn't there any more. Ask the person who sent you the link.",
	"unavailable": "This link doesn't work any more. Ask for a new one.",
}

// post sends one request. The body is written by write, which reports what it wrote
// through alive so that a dead connection is noticed.
func (c *client) post(ctx context.Context, path string, length int64, write func(w io.Writer) error) (*http.Response, error) {
	ctx, cancel := context.WithCancel(ctx)
	watch := time.AfterFunc(stallAfter, cancel)
	pr, pw := io.Pipe()
	wrote := make(chan struct{})
	defer func() { <-wrote }() // what it counted is final once this returns
	defer pr.CloseWithError(io.ErrClosedPipe)
	go func() {
		defer close(wrote)
		err := write(writerFunc(func(p []byte) (int, error) {
			n, err := pw.Write(p)
			watch.Reset(stallAfter)
			return n, err
		}))
		watch.Reset(replyAfter)
		_ = pw.CloseWithError(err)
	}()
	req, err := http.NewRequestWithContext(ctx, "POST", c.code.Base+path, pr)
	if err != nil {
		cancel()
		return nil, err
	}
	req.ContentLength = length
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("User-Agent", "burrow-send")
	resp, err := c.hc.Do(req)
	if err != nil {
		cancel()
		return nil, err
	}
	resp.Body = &closer{resp.Body, func() { watch.Stop(); cancel() }}
	if resp.StatusCode == 200 {
		return resp, nil
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	switch st := resp.Header.Get(receive.LinkHeader); {
	case st != "":
		if m := linkStates[st]; m != "" {
			return nil, &Fatal{m}
		}
		return nil, &Fatal{linkStates["unavailable"]}
	case resp.StatusCode == 401 && bytes.Contains(b, []byte("session")):
		return nil, errSession
	case resp.StatusCode == 401:
		return nil, &Fatal{"The code is wrong. Copy the whole link again, to the very end."}
	case resp.StatusCode == 404, resp.StatusCode == 410:
		return nil, &Fatal{"This link doesn't exist. Ask for a new one."}
	case resp.StatusCode == 413:
		return nil, errTooBig
	}
	return nil, &httpError{resp.StatusCode}
}

type writerFunc func(p []byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

type closer struct {
	io.ReadCloser
	then func()
}

func (c *closer) Close() error { c.then(); return c.ReadCloser.Close() }

var errSession = errors.New("the session ended")

func (c *client) session(ctx context.Context) (*channel.Session, error) {
	c.setup.Lock()
	defer c.setup.Unlock()
	if c.sess != nil && time.Now().Before(c.ends) {
		return c.sess, nil
	}
	s, _, err := channel.Hello(receive.SessionID(c.code.ID), c.code.Key, func(b []byte) (int, []byte, error) {
		resp, err := c.post(ctx, "/hello", int64(len(b)), func(w io.Writer) error { _, err := w.Write(b); return err })
		if err != nil {
			return 0, nil, err
		}
		defer resp.Body.Close()
		out, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return 200, out, err
	})
	if errors.Is(err, channel.ErrAuth) || errors.Is(err, channel.ErrFrame) {
		return nil, &Fatal{"What answered isn't the server this code is for, so nothing was sent."}
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(s.Payload, &c.info); err != nil {
		return nil, err
	}
	c.sess, c.ends = s, time.Now().Add(50*time.Minute) // it lasts an hour
	return s, nil
}

func (c *client) forget(s *channel.Session) {
	c.setup.Lock()
	defer c.setup.Unlock()
	if c.sess == s {
		c.sess = nil
	}
}

type innerReq struct {
	Method string `json:"m"`
	URL    string `json:"u"`
	Length int64  `json:"l"`
}

// do sends a request to the server's own handlers and reads the JSON reply into out.
func (c *client) do(ctx context.Context, method, what string, length int64, write func(io.Writer) error, out any) error {
	s, err := c.session(ctx)
	if err != nil {
		return err
	}
	h := innerReq{method, "/api/" + what, length}
	n := c.msg.Add(1)
	total, err := channel.RequestLen(h, length)
	if err != nil {
		return err
	}
	resp, err := c.post(ctx, "/x", total, func(w io.Writer) error { return s.Request(w, n, h, write) })
	if errors.Is(err, errSession) {
		c.forget(s)
	}
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	code, _, body, err := s.Reply(resp.Body, n)
	if err != nil {
		return err
	}
	b, err := io.ReadAll(io.LimitReader(body, 64<<20))
	if err != nil {
		return err
	}
	if code != 200 {
		var e struct{ Error string }
		_ = json.Unmarshal(b, &e)
		return &refused{code, e.Error}
	}
	return json.Unmarshal(b, out)
}

func (c *client) json(ctx context.Context, what string, in, out any) error {
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	write := func(w io.Writer) error { _, err := w.Write(b); return err }
	if err = c.do(ctx, "POST", what, int64(len(b)), write, out); errors.Is(err, errSession) {
		err = c.do(ctx, "POST", what, int64(len(b)), write, out)
	}
	return err
}
