package broker

import (
	"context"
	"sync"
	"time"
)

// buckets is a token bucket per key.
type buckets struct {
	mu    sync.Mutex
	rate  float64
	burst float64
	m     map[string]bucket
	now   func() time.Time
	swept time.Time
}

type bucket struct {
	left float64
	at   time.Time
}

func newBuckets(rate, burst float64) *buckets {
	return &buckets{rate: rate, burst: burst, m: map[string]bucket{}, now: time.Now}
}

func (b *buckets) allow(key string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	t := b.now()
	if t.Sub(b.swept) > time.Minute { // forget everyone whose bucket is full again
		b.swept = t
		for k, v := range b.m {
			if v.left+t.Sub(v.at).Seconds()*b.rate >= b.burst {
				delete(b.m, k)
			}
		}
	}
	v, ok := b.m[key]
	if !ok {
		v = bucket{left: b.burst, at: t}
	}
	v.left = min(b.burst, v.left+t.Sub(v.at).Seconds()*b.rate)
	v.at = t
	ok = v.left >= 1
	if ok {
		v.left--
	}
	b.m[key] = v
	return ok
}

// giveBack undoes an allow for something that turned out not to count.
func (b *buckets) giveBack(key string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if v, ok := b.m[key]; ok {
		v.left = min(b.burst, v.left+1)
		b.m[key] = v
	}
}

// slots lets a few things happen at once and some more wait their turn.
type slots struct{ all, busy chan struct{} }

func newSlots(run, wait int) *slots {
	return &slots{all: make(chan struct{}, run+wait), busy: make(chan struct{}, run)}
}

// take reports false if too many wait already, or the caller gave up.
func (s *slots) take(ctx context.Context) bool {
	select {
	case s.all <- struct{}{}:
	default:
		return false
	}
	select {
	case s.busy <- struct{}{}:
		return true
	case <-ctx.Done():
		<-s.all
		return false
	}
}

func (s *slots) drop() { <-s.busy; <-s.all }

// counts keeps how many of something each key has open.
type counts struct {
	mu sync.Mutex
	m  map[string]int
}

func (c *counts) take(key string, limit int) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[string]int{}
	}
	if c.m[key] >= limit {
		return false
	}
	c.m[key]++
	return true
}

func (c *counts) drop(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m[key]--; c.m[key] <= 0 {
		delete(c.m, key)
	}
}

// nonces remembers request nonces for as long as their timestamps are accepted.
// Two generations, so forgetting is dropping a map.
type nonces struct {
	mu       sync.Mutex
	cur, old map[string]struct{}
	turned   time.Time
}

func (n *nonces) fresh(key string, t time.Time, keep time.Duration) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.cur == nil || t.Sub(n.turned) > keep {
		if t.Sub(n.turned) > 2*keep {
			n.cur = nil
		}
		n.old, n.cur, n.turned = n.cur, map[string]struct{}{}, t
	}
	if _, ok := n.cur[key]; ok {
		return false
	}
	if _, ok := n.old[key]; ok {
		return false
	}
	n.cur[key] = struct{}{}
	return true
}

// meter counts an account's relayed bytes this month and, over the limit, slows
// all of its streams together to a set rate.
type meter struct {
	mu    sync.Mutex
	month string
	saved int64 // already in the database
	fresh int64 // not yet
	next  time.Time
	limit int64
	rate  int64
	now   func() time.Time
}

func month(t time.Time) string { return t.UTC().Format("2006-01") }

// add counts n bytes and returns how long to wait before moving more.
func (m *meter) add(n int64) time.Duration {
	m.mu.Lock()
	defer m.mu.Unlock()
	t := m.now()
	if mo := month(t); mo != m.month {
		// at most one flush interval of last month's bytes is dropped, in the account's favor
		m.month, m.saved, m.fresh, m.next = mo, 0, 0, time.Time{}
	}
	m.fresh += n
	if m.limit <= 0 || m.saved+m.fresh <= m.limit {
		return 0
	}
	if m.next.Before(t) {
		m.next = t
	}
	m.next = m.next.Add(time.Duration(float64(n) / float64(m.rate) * float64(time.Second)))
	return m.next.Sub(t)
}

func (m *meter) slowed() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.limit > 0 && m.saved+m.fresh > m.limit
}

func (m *meter) used() int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if month(m.now()) != m.month {
		return 0
	}
	return m.saved + m.fresh
}

// take hands out what the database doesn't have yet.
func (m *meter) take() (string, int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := m.fresh
	m.saved, m.fresh = m.saved+n, 0
	return m.month, n
}

// giveBack undoes a take that couldn't be saved.
func (m *meter) giveBack(mo string, n int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.month == mo {
		m.saved, m.fresh = m.saved-n, m.fresh+n
	}
}
