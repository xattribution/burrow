package direct

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// pair is two sockets that know of each other, as after a swap of addresses.
func pair(t *testing.T) (a, b *Socket, token, addr string) {
	t.Helper()
	a, err := Open(false)
	if err != nil {
		t.Fatal(err)
	}
	b, err = Open(true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close(); b.Close() })
	token = NewToken()
	port := func(s *Socket) string {
		_, p, _ := net.SplitHostPort(s.c.LocalAddr().String())
		return "127.0.0.1:" + p
	}
	if err := b.Expect(token, []string{port(a)}, time.Minute); err != nil {
		t.Fatal(err)
	}
	if addr, err = a.Punch(t.Context(), token, []string{"127.0.0.1:9", port(b)}); err != nil || addr != port(b) {
		t.Fatal(addr, err)
	}
	return
}

func TestHTTPOverDirect(t *testing.T) {
	a, b, token, addr := pair(t)
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := sha256.New()
		n, err := io.Copy(h, r.Body)
		if err != nil || n != r.ContentLength {
			http.Error(w, "short", 400)
			return
		}
		_, _ = w.Write(h.Sum(nil))
	})}
	go srv.Serve(b.Listener())
	defer srv.Close()
	hc := &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 8, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return a.Dial(ctx, addr, token, b.Pin())
	}}}
	body := make([]byte, 5<<20)
	_, _ = rand.Read(body)
	sum := sha256.Sum256(body)
	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 3 {
				resp, err := hc.Post("http://direct/", "", bytes.NewReader(body))
				if err != nil {
					t.Error(err)
					return
				}
				got, _ := io.ReadAll(resp.Body)
				resp.Body.Close()
				if !bytes.Equal(got, sum[:]) {
					t.Errorf("%d %q", resp.StatusCode, got)
				}
			}
		}()
	}
	wg.Wait()
	hc.CloseIdleConnections()
	for end := time.Now().Add(10 * time.Second); a.Idle() == 0 || b.Idle() == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("connections weren't let go")
		}
	}
}

func TestDirectRefusals(t *testing.T) {
	a, b, token, addr := pair(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if _, err := a.Dial(ctx, addr, NewToken(), b.Pin()); err == nil {
		t.Error("another token was let in")
	}
	if _, err := a.Dial(ctx, addr, token, "x"); err == nil {
		t.Error("another certificate was taken")
	}
	if _, err := a.Punch(ctx, "zz", nil); err == nil {
		t.Error("bad token")
	}
	short, cancel2 := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel2()
	if _, err := a.Punch(short, NewToken(), []string{addr}); !errors.Is(err, ErrNoPath) {
		t.Error("someone who doesn't expect us answered:", err)
	}
}

func TestDirectDeadlines(t *testing.T) {
	a, b, token, addr := pair(t)
	c, err := a.Dial(t.Context(), addr, token, b.Pin())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Write([]byte("hi")); err != nil {
		t.Fatal(err)
	}
	o, err := b.Accept()
	if err != nil {
		t.Fatal(err)
	}
	p := make([]byte, 2)
	if _, err := io.ReadFull(o, p); err != nil || string(p) != "hi" {
		t.Fatal(err)
	}
	go func() { time.Sleep(50 * time.Millisecond); _ = o.SetReadDeadline(time.Unix(1, 0)) }()
	if _, err := o.Read(p); !errors.Is(err, os.ErrDeadlineExceeded) { // set while it waits
		t.Fatal(err)
	}
	_ = o.SetReadDeadline(time.Time{})
	go c.Write([]byte("yo"))
	if _, err := io.ReadFull(o, p); err != nil || string(p) != "yo" {
		t.Fatal(err)
	}
	c.Close()
	if _, err := o.Read(p); err == nil {
		t.Fatal("still open")
	}
	o.Close()
}

func TestAddrs(t *testing.T) {
	s, err := Open(false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, ok := s.Addrs(t.Context(), nil); ok {
		t.Error("nobody was asked")
	}
	for _, a := range HostAddrs() {
		if strings.HasPrefix(a.String(), "127.") {
			t.Error(a)
		}
	}
}
