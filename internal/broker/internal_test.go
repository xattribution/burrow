package broker

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRemoteIP(t *testing.T) {
	s := &Server{cfg: Config{Proxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}}}
	for _, c := range []struct{ from, xff, want string }{
		{"203.0.113.9:1", "1.1.1.1", "203.0.113.9"}, // not a proxy we know
		{"10.0.0.2:1", "1.1.1.1", "1.1.1.1"},
		{"10.0.0.2:1", "6.6.6.6, 1.1.1.1", "1.1.1.1"}, // the visitor wrote the first one
		{"10.0.0.2:1", "6.6.6.6, 1.1.1.1, 10.0.0.3", "1.1.1.1"},
		{"10.0.0.2:1", "nonsense", "10.0.0.2"},
		{"10.0.0.2:1", "", "10.0.0.2"},
		{"[::ffff:10.0.0.2]:1", "2001:db8::1", "2001:db8::1"},
	} {
		r, _ := http.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.from
		if c.xff != "" {
			r.Header.Set("X-Forwarded-For", c.xff)
		}
		if got := s.remoteIP(r); got != c.want {
			t.Errorf("%s via %q: %s, want %s", c.from, c.xff, got, c.want)
		}
	}
	if ipBucket("2001:db8:1:2:3::1") != ipBucket("2001:db8:1:2:ffff::9") || ipBucket("2001:db8:1:2::1") == ipBucket("2001:db8:1:3::1") {
		t.Error("IPv6 networks aren't grouped by /64")
	}
}

func TestBuckets(t *testing.T) {
	now := time.Now()
	b := newBuckets(1, 3)
	b.now = func() time.Time { return now }
	for i := range 3 {
		if !b.allow("a") {
			t.Fatal(i)
		}
	}
	if b.allow("a") || !b.allow("b") {
		t.Fatal("limits aren't per key")
	}
	now = now.Add(2 * time.Second)
	if !b.allow("a") || !b.allow("a") || b.allow("a") {
		t.Fatal("doesn't refill at its rate")
	}
	now = now.Add(time.Hour)
	b.allow("c")
	if len(b.m) != 1 {
		t.Fatal("idle keys are never forgotten", len(b.m))
	}
}

func TestNonces(t *testing.T) {
	var n nonces
	t0 := time.Now()
	const keep = 4 * time.Minute
	for i := range 40 { // seen at any moment, refused for at least keep
		at := t0.Add(time.Duration(i) * 30 * time.Second)
		key := at.String()
		if !n.fresh(key, at, keep) {
			t.Fatal("a new one was refused")
		}
		for back := 0; back < 8 && i-back >= 0; back++ {
			if n.fresh(t0.Add(time.Duration(i-back)*30*time.Second).String(), at, keep) {
				t.Fatalf("forgotten after %v", time.Duration(back)*30*time.Second)
			}
		}
	}
	if len(n.cur)+len(n.old) > 20 {
		t.Fatal("never forgets", len(n.cur)+len(n.old))
	}
}

func TestMeterMonth(t *testing.T) {
	now := time.Date(2027, 1, 31, 23, 59, 0, 0, time.UTC)
	m := &meter{month: month(now), saved: 90, limit: 100, rate: 10, now: func() time.Time { return now }}
	if m.add(10) != 0 || m.slowed() {
		t.Fatal("slowed within the limit")
	}
	if d := m.add(20); d != 2*time.Second {
		t.Fatal(d)
	}
	if d := m.add(10); d != 3*time.Second { // streams share the rate
		t.Fatal(d)
	}
	now = now.Add(2 * time.Minute)
	if m.used() != 0 || m.add(50) != 0 || m.used() != 50 {
		t.Fatal("a new month doesn't start at zero")
	}
}

func TestSlots(t *testing.T) {
	s := newSlots(1, 1)
	ctx, cancel := context.WithCancel(context.Background())
	if !s.take(ctx) {
		t.Fatal("the first has to wait")
	}
	waiting := make(chan bool)
	go func() { waiting <- s.take(ctx) }()
	for len(s.all) < 2 {
		time.Sleep(time.Millisecond)
	}
	if s.take(ctx) {
		t.Fatal("more wait than there is room for")
	}
	s.drop()
	if !<-waiting {
		t.Fatal("never got its turn")
	}
	cancel()
	if s.take(ctx) {
		t.Fatal("ran after the visitor left")
	}
	s.drop()
	if len(s.all) != 0 || len(s.busy) != 0 {
		t.Fatal("a place was lost")
	}
}

// One address gets a few places in the queue for hashing, and pays for them even if it
// leaves before its turn.
func TestHashingPerAddress(t *testing.T) {
	s := &Server{url: &url.URL{Scheme: "https"}, hashLimit: newBuckets(1e-9, 5), hashing: newSlots(1, 16)}
	from := func(ctx context.Context, ip string) *http.Request {
		return (&http.Request{}).WithContext(context.WithValue(ctx, ipKey, ip))
	}
	run := func() error { return nil }
	ctx, leave := context.WithCancel(context.Background())
	if !s.hashing.take(ctx) {
		t.Fatal("the first has to wait")
	}
	left := make(chan error)
	for range hashesPerAddress {
		go func() { left <- s.hashFor(from(ctx, "198.51.100.1"), nil, run) }()
	}
	for len(s.hashing.all) < 1+hashesPerAddress {
		time.Sleep(time.Millisecond)
	}
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.hashFor(from(gone, "198.51.100.1"), nil, run); err != errBusy {
		t.Fatal(err)
	}
	leave()
	for range hashesPerAddress {
		if err := <-left; err != errBusy {
			t.Fatal(err)
		}
	}
	s.hashing.drop()
	ctx = context.Background()
	if err := s.hashFor(from(ctx, "198.51.100.1"), nil, run); err != nil {
		t.Fatal("one address took more places than it has, or lost one:", err)
	}
	if err := s.hashFor(from(ctx, "198.51.100.1"), nil, run); err != errTries {
		t.Fatal("waiting and leaving was free:", err)
	}
	if err := s.hashFor(from(ctx, "192.0.2.1"), nil, run); err != nil {
		t.Fatal(err)
	}
}

type deadlines struct {
	http.ResponseWriter
	n int
}

func (d *deadlines) SetReadDeadline(time.Time) error { d.n++; return nil }

// The transport may read on when the request is over; with HTTP/2 a deadline set then
// took the whole server down.
func TestNoDeadlineAfterClose(t *testing.T) {
	d := &deadlines{}
	b := &idleBody{ReadCloser: io.NopCloser(strings.NewReader("abc")), rc: http.NewResponseController(d)}
	p := make([]byte, 1)
	_, _ = b.Read(p)
	if d.n != 1 {
		t.Fatal(d.n)
	}
	_ = b.Close()
	_, _ = io.ReadAll(b)
	if d.n != 1 {
		t.Fatal("it set a deadline after it was closed")
	}
}

// Whoever stops the server finds everything in the database's own file: a request that is
// still under way is waited for.
func TestCloseWaitsForRequests(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.db")
	s, err := New(Config{URL: "http://127.0.0.1", DBPath: path, Dev: true})
	if err != nil {
		t.Fatal(err)
	}
	in, end := make(chan struct{}), make(chan struct{})
	h := s.outer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		c, err := s.st.db.Conn(context.Background())
		if err != nil {
			t.Error(err)
			return
		}
		close(in)
		time.Sleep(100 * time.Millisecond)
		c.Close()
		close(end)
	}))
	go h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "http://127.0.0.1/x", nil))
	<-in
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-end:
	default:
		t.Error("closed under a request")
	}
	if _, err := os.Stat(path + "-wal"); err == nil {
		t.Error("changes were left beside the database")
	}
}
