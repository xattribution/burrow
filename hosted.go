package main

// Which account a request is about. A Burrow is on one account at most, as one of its
// devices (App.acct). One that runs the Connect server itself is on an account for each
// of its users instead (App.hosted), and then has no account of its own.

import (
	"context"
	"net"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"
)

// hostedAccts are the accounts of a Burrow that runs the Connect server, by user id.
type hostedAccts struct {
	mu     sync.Mutex
	byUser map[int64]*acct
}

func (h *hostedAccts) of(uid int64) *acct {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.byUser[uid]
}

func (h *hostedAccts) put(c *acct) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.byUser == nil {
		h.byUser = map[int64]*acct{}
	}
	h.byUser[c.uid] = c
}

// drop forgets a user's account and returns it, for the caller to stop.
func (h *hostedAccts) drop(uid int64) *acct {
	h.mu.Lock()
	defer h.mu.Unlock()
	c := h.byUser[uid]
	delete(h.byUser, uid)
	return c
}

func (h *hostedAccts) all() []*acct {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []*acct
	for _, c := range h.byUser {
		out = append(out, c)
	}
	return out
}

// newHostedAcct loads what dir holds of the user uid's account, or starts empty. tr
// reaches the Connect server at srvURL, which is in this process.
func newHostedAcct(a *App, uid int64, dir, srvURL string, tr http.RoundTripper) (*acct, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	c := &acct{a: a, dir: dir, kind: "nas", uid: uid, srvURL: srvURL, tr: tr}
	c.life, c.end = context.WithCancel(context.Background())
	return loadAcct(c)
}

// retire ends c for good. Another may be loaded from the same folder right after, so work
// c still has under way must not write there any more.
func (c *acct) retire() {
	c.stop()
	c.mu.Lock()
	c.retired = true
	for id, p := range c.peers {
		p.close()
		delete(c.peers, id)
	}
	c.mu.Unlock()
	c.hc.CloseIdleConnections()
	c.putDown()
}

// putDown stops the copies where they are; they go on when c is loaded again.
func (c *acct) putDown() {
	c.end()
	idle := make(chan struct{}) // a copy that is taken up again must not meet itself
	go func() { c.work.Wait(); close(idle) }()
	select {
	case <-idle:
	case <-time.After(10 * time.Second):
	}
}

// hold keeps c from doing anything with the other devices, or lets it go on.
func (c *acct) hold(on bool) {
	c.mu.Lock()
	c.held = on
	c.mu.Unlock()
	if !on {
		c.start()
	}
	c.changed()
}

// person is the local user whose account this is.
func (c *acct) person() int64 {
	if c.uid != 0 {
		return c.uid
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.s.Owner
}

func (c *acct) myID() string {
	if _, me, ok := c.listed(); ok {
		return me.ID()
	}
	return ""
}

// acctOf is the account the user uid's requests are about, nil if there is none.
func (a *App) acctOf(uid int64) *acct {
	if a.hosted != nil {
		return a.hosted.of(uid)
	}
	return a.acct
}

func (a *App) accts() []*acct {
	if a.hosted != nil {
		return a.hosted.all()
	}
	if a.acct == nil {
		return nil
	}
	return []*acct{a.acct}
}

// acctWith is the account on which this Burrow is the device id, nil if there is none.
func (a *App) acctWith(id string) *acct {
	for _, c := range a.accts() {
		if _, me, ok := c.ready(); ok && me.ID() == id {
			return c
		}
	}
	return nil
}

// onAnyAcct: there is an account whose devices may connect here.
func (a *App) onAnyAcct() bool {
	for _, c := range a.accts() {
		if _, _, ok := c.ready(); ok {
			return true
		}
	}
	return false
}

// limitFrom is whose failed attempts to connect r counts with. Everything relayed has
// the same address, so when hosting, each user's tunnel counts for itself: one PC with a
// wrong clock mustn't keep the other users' devices out.
func (a *App) limitFrom(r *http.Request) string {
	from := limitIP(a.clientIP(r))
	if uid, _ := r.Context().Value(tunnelUserKey{}).(int64); uid != 0 {
		from += " user " + strconv.FormatInt(uid, 10)
	}
	return from
}

// noteLAN remembers the home address an admin's browser used. A container can't find
// out its own, and the users' other devices need one to connect without the proxy.
func (a *App) noteLAN(r *http.Request) {
	if a.hosted == nil || publicListener(r) || viaConnect(r) || viaTether(r) || a.st.get("lan_url") != "" {
		return
	}
	h, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		h = r.Host
	}
	if ip := net.ParseIP(h); ip == nil || !ip.IsPrivate() {
		return
	}
	if v := a.lanURL(r); v != "" && v != a.st.get("lan_seen") {
		a.st.set("lan_seen", v)
	}
}
