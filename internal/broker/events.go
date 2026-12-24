package broker

import (
	"fmt"
	"net/http"
	"sync"
	"time"
)

// hub tells an account's devices that something changed. An event carries no data:
// a client fetches what it wants with its own signature.
type hub struct {
	mu     sync.Mutex
	subs   map[string]map[*sub]bool // by account
	open   map[string]int           // event streams per device
	closed bool
}

type sub struct {
	device string
	ch     chan string
	quit   chan struct{}
}

const maxEventStreams = 4 // per device: the app, its background service and a reconnect overlapping

func (h *hub) add(acct, device string) *sub {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || h.open[device] >= maxEventStreams {
		return nil
	}
	if h.subs == nil {
		h.subs, h.open = map[string]map[*sub]bool{}, map[string]int{}
	}
	if h.subs[acct] == nil {
		h.subs[acct] = map[*sub]bool{}
	}
	u := &sub{device: device, ch: make(chan string, 16), quit: make(chan struct{})}
	h.subs[acct][u] = true
	h.open[device]++
	return u
}

func (h *hub) remove(acct string, u *sub) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.drop(acct, u)
}

func (h *hub) drop(acct string, u *sub) {
	if !h.subs[acct][u] {
		return
	}
	delete(h.subs[acct], u)
	if len(h.subs[acct]) == 0 {
		delete(h.subs, acct)
	}
	if h.open[u.device]--; h.open[u.device] <= 0 {
		delete(h.open, u.device)
	}
	close(u.quit)
}

func (h *hub) fire(acct, event string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for u := range h.subs[acct] {
		select {
		case u.ch <- event:
		default: // too far behind to trust: it reconnects and refetches everything
			h.drop(acct, u)
		}
	}
}

func (h *hub) has(device string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.open[device] > 0
}

func (h *hub) accounts() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]string, 0, len(h.subs))
	for a := range h.subs {
		out = append(out, a)
	}
	return out
}

func (h *hub) closeDevice(acct, device string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for u := range h.subs[acct] {
		if device == "" || u.device == device {
			h.drop(acct, u)
		}
	}
}

func (h *hub) closeAll() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for a, us := range h.subs {
		for u := range us {
			h.drop(a, u)
		}
	}
}

func (s *Server) getEvents(c *call) error {
	acct := c.dev.Account
	was := s.online(c.id)
	u := s.hub.add(acct, c.id)
	if u == nil {
		return fail(429, "slow_down", "This device has too many event streams open.")
	}
	defer func() {
		s.hub.remove(acct, u)
		s.touch(c.id)
		if !s.online(c.id) {
			s.hub.fire(acct, "presence")
		}
	}()
	// removed between the check and the stream: cutOff has already run, so look again
	if r, err := s.roster(acct); err != nil || r == nil || !r.Has(c.id) {
		return errRemoved
	}
	if !was {
		s.hub.fire(acct, "presence")
	}
	rc := http.NewResponseController(c.w)
	_ = rc.SetReadDeadline(time.Time{})
	h := c.w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no") // nginx would hold events back
	send := func(msg string) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(30 * time.Second))
		_, err := fmt.Fprint(c.w, msg)
		return err == nil && rc.Flush() == nil
	}
	c.w.WriteHeader(200)
	if !send(": connected\n\n") {
		return nil
	}
	t := time.NewTicker(20 * time.Second)
	defer t.Stop()
	for {
		msg := ""
		select {
		case <-c.r.Context().Done():
			return nil
		case <-u.quit:
			return nil
		case e := <-u.ch:
			msg = "event: " + e + "\ndata: {}\n\n"
		case <-t.C:
			msg = ": still here\n\n"
			s.touch(c.id)
		}
		if !send(msg) {
			return nil
		}
	}
}
