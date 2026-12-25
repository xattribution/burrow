package main

// Which way to a device is the best one, and when to look again: straight over the home
// network, then over Tailscale or another VPN, then a direct connection through the
// internet, then through the Connect server. peer.go does the rest.

import (
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	linkHome      = "home"
	linkTailscale = "tailscale"
	linkVPN       = "vpn"
	linkDirect    = "direct"
	linkRelay     = "relay"

	headStart  = 400 * time.Millisecond // how much later the home network may answer and still be taken
	stallAfter = 3 * time.Second        // nothing moved for so long: does the other end still answer?
	recent     = 2 * time.Minute        // a way that was used this lately is in use

	rateSpan   = 4 << 20  // what two ways are compared by: the time this much takes
	rateEnough = 12 << 20 // bytes a second no other way is tried for
	bigBody    = 256 << 10
	retryOther = 10 * time.Minute
	lookSoon   = 5 * time.Second
)

var linkOrder = []string{linkHome, linkTailscale, linkVPN, linkDirect, linkRelay}

func linkRank(kind string) int { return slices.Index(linkOrder, kind) }

var tailnet6 = netip.MustParsePrefix("fd7a:115c:a1e0::/48")

func inTailnet(ip netip.Addr) bool {
	ip = ip.Unmap()
	return tailnet6.Contains(ip) || ip.Is4() && cgnat.Contains(ip.AsSlice())
}

func ipOf(a net.Addr) netip.Addr {
	if t, ok := a.(*net.TCPAddr); ok {
		return t.AddrPort().Addr().Unmap().WithZone("")
	}
	return netip.Addr{}
}

// kindOf says what a connection runs over. The own end counts too: through a VPN one also
// reaches private addresses that look like those of the home network.
func kindOf(c net.Conn) string {
	to, from := ipOf(c.RemoteAddr()), ipOf(c.LocalAddr())
	switch {
	case to.IsLoopback():
		return linkHome
	case inTailnet(to), inTailnet(from) && (to.IsPrivate() || onTunnel(from)): // some mobile networks use that range too
		return linkTailscale
	case onTunnel(from):
		return linkVPN
	case to.IsPrivate(), to.IsLinkLocalUnicast():
		return linkHome
	}
	return linkDirect
}

// onTunnel: ip belongs to an interface that isn't a network card's.
func onTunnel(ip netip.Addr) bool {
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		as, _ := i.Addrs()
		for _, a := range as {
			if n, ok := a.(*net.IPNet); ok {
				if x, ok := netip.AddrFromSlice(n.IP); ok && x.Unmap() == ip {
					return i.Flags&net.FlagPointToPoint != 0 || i.Flags&net.FlagBroadcast == 0
				}
			}
		}
	}
	return false
}

type found struct {
	addr string // as the device lists it
	base string
	kind string
	took time.Duration // to connect: there and back once
}

// knock connects to every address at once and returns the best that shows the device's own
// certificate. One on the home network wins over another that answered a little sooner.
// Nothing is sent, so trying a home address on someone else's network gives nothing away.
func knock(ctx context.Context, addrs, pins []string) (best found, ok bool) {
	ctx, cancel := context.WithTimeout(ctx, lanDial)
	defer cancel()
	type reply struct {
		found
		home, ok bool
	}
	got := make(chan reply, len(addrs))
	n, homes := 0, 0
	for _, a := range addrs {
		u, err := url.Parse(a)
		if err != nil || u.Scheme != "https" || u.Host == "" {
			continue
		}
		host := u.Host
		if u.Port() == "" {
			host = net.JoinHostPort(u.Hostname(), "443")
		}
		ip, _ := netip.ParseAddr(u.Hostname())
		home := !inTailnet(ip)
		if n++; home {
			homes++
		}
		go func() {
			r := reply{found{addr: a, base: "https://" + host}, home, false}
			began := time.Now()
			if conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", host); err == nil {
				r.took = time.Since(began)
				if tls.Client(conn, pinned(pins)).HandshakeContext(ctx) == nil {
					r.kind, r.ok = kindOf(conn), true
				}
				conn.Close()
			}
			got <- r
		}()
	}
	var enough <-chan time.Time
	for n > 0 {
		select {
		case r := <-got:
			if n--; r.home {
				homes--
			}
			if r.ok && (!ok || linkRank(r.kind) < linkRank(best.kind)) {
				best, ok = r.found, true
			}
			if ok && (best.kind == linkHome || homes == 0) {
				return best, ok
			}
			if ok && enough == nil {
				t := time.NewTimer(headStart)
				defer t.Stop()
				enough = t.C
			}
		case <-enough:
			return best, ok
		}
	}
	return best, ok
}

// ---------- one way ----------

// peerRoute is one way to a device.
type peerRoute struct {
	kind string
	addr string // the one of the device's addresses it is, if any
	base string // https://host:port, or the relay's https://server/r/<id>
	hc   *http.Client
	life context.Context // ends once nothing gets through: so do the requests under way
	end  context.CancelFunc

	moved atomic.Int64 // bytes of requests and answers
	used  atomic.Int64 // when some last did, or a request began

	mu      sync.Mutex
	busy    int            // requests under way
	big     map[*flow]bool // of those, with much in them
	watched bool
}

func newRoute(kind, addr, base string, hc *http.Client) *peerRoute {
	r := &peerRoute{kind: kind, addr: addr, base: base, hc: hc, big: map[*flow]bool{}}
	r.life, r.end = context.WithCancel(context.Background())
	return r
}

func (r *peerRoute) count(n int) {
	if n > 0 {
		r.moved.Add(int64(n))
		r.used.Store(time.Now().UnixNano())
	}
}

func (r *peerRoute) load() (busy, big int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.busy, len(r.big)
}

func (r *peerRoute) inUse() bool {
	busy, _ := r.load()
	return busy > 0 || time.Since(time.Unix(0, r.used.Load())) < recent
}

// flow counts one request's bytes on a way, both directions.
type flow struct {
	r    *peerRoute
	mu   sync.Mutex
	n    int64
	big  bool
	over bool
	stop func()
	turn time.Time     // since when it waits for whoever reads the answer or writes the request
	rest time.Duration // how long it did, since spare was asked
}

// waits: the way itself has nothing to do until those at its ends have.
func (f *flow) waits(on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now()
	if !f.turn.IsZero() {
		f.rest += now.Sub(f.turn)
	}
	if f.turn = (time.Time{}); on {
		f.turn = now
	}
}

func (f *flow) spare() time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.turn.IsZero() {
		now := time.Now()
		f.rest += now.Sub(f.turn)
		f.turn = now
	}
	d := f.rest
	f.rest = 0
	return d
}

// held: for most of the last second what is under way on r waited for its ends, like a
// video that is paused. How much came then says nothing about the way.
func (r *peerRoute) held() bool {
	r.mu.Lock()
	fs := slices.Collect(maps.Keys(r.big))
	r.mu.Unlock()
	var d time.Duration
	for _, f := range fs {
		d += f.spare()
	}
	return d > time.Duration(len(fs))*time.Second/2
}

func (f *flow) add(n int) {
	f.r.count(n)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.n += int64(n); f.n >= bigBody && !f.big && !f.over {
		f.big = true
		f.r.mu.Lock()
		f.r.big[f] = true
		f.r.mu.Unlock()
	}
}

func (f *flow) done() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.over {
		return
	}
	f.over = true
	f.stop()
	f.r.mu.Lock()
	defer f.r.mu.Unlock()
	f.r.busy--
	delete(f.r.big, f)
}

type flowReader struct {
	io.Reader
	f    *flow
	sent bool
}

func (r flowReader) Read(b []byte) (int, error) {
	r.f.waits(r.sent)
	n, err := r.Reader.Read(b)
	r.f.waits(!r.sent)
	r.f.add(n)
	return n, err
}

type flowBody struct {
	flowReader
	c io.Closer
}

func (b flowBody) Close() error { err := b.c.Close(); b.f.done(); return err }

// send does req over rt, and ends it when rt does.
func (p *peer) send(rt *peerRoute, req *http.Request) (*http.Response, error) {
	ctx, cancel := context.WithCancel(req.Context())
	f := &flow{r: rt}
	unhook := context.AfterFunc(rt.life, cancel)
	f.stop = func() { unhook(); cancel() }
	rt.used.Store(time.Now().UnixNano())
	rt.mu.Lock()
	rt.busy++
	if !rt.watched {
		rt.watched = true
		go p.guard(rt)
	}
	rt.mu.Unlock()
	req = req.WithContext(ctx)
	if req.Body != nil && req.Body != http.NoBody {
		req.Body = flowSend{flowReader{req.Body, f, true}, req.Body}
	}
	resp, err := rt.hc.Do(req)
	if err != nil {
		f.done()
		return nil, err
	}
	f.waits(true)
	resp.Body = flowBody{flowReader{resp.Body, f, false}, resp.Body}
	return resp, nil
}

type flowSend struct {
	flowReader
	io.Closer
}

// ---------- how good they are ----------

// measure is what is known of the ways of one kind, from what went over them anyway and
// a few small requests.
type measure struct {
	rtt  time.Duration
	rate float64       // bytes a second, of transfers that had enough to send
	n    int           // how often that was looked at
	at   time.Time     // the last time
	then time.Duration // the delay around that time
	met  time.Duration // the delay before anything was known
}

func (m *measure) known() bool { return m.n >= 4 }

func (m *measure) pinged(took time.Duration) {
	m.rtt = took
	if m.n == 0 {
		return
	}
	if m.then == 0 {
		m.then = cmp.Or(m.met, took)
	}
	if took < m.then/2 { // a VPN that found a straight way: it isn't the same one any more
		m.forget()
		m.met = took
	}
}

// connected: that alone says how far it is, before the first transfer fills the way.
func (m *measure) connected(took time.Duration) {
	if m.n == 0 {
		m.met = took
	}
}

// fresh: what was seen a while ago may have changed since.
func (m *measure) fresh() {
	if time.Since(m.at) > retryOther {
		m.forget()
	}
}

func (m *measure) forget() { m.rate, m.n, m.then = 0, 0, 0 }

// of is called with mu held.
func (p *peer) of(kind string) *measure {
	if p.measures == nil {
		p.measures = map[string]*measure{}
	}
	m := p.measures[kind]
	if m == nil {
		m = &measure{}
		p.measures[kind] = m
	}
	return m
}

// beats: a is quicker than b by more than times, not just by chance. While a transfer
// runs the answers wait behind it, so then only the amounts say something.
func beats(a, b measure, times float64, loaded bool) bool {
	rates := a.known() && b.known() && a.rate > 0 && b.rate > 0
	delays := !loaded && a.rtt > 0 && b.rtt > 0
	if !rates && !delays {
		return false
	}
	cost := func(m measure) (s float64) {
		if delays {
			s = 2 * m.rtt.Seconds()
		}
		if rates {
			s += rateSpan / m.rate
		}
		return s
	}
	return cost(a)*times+0.02 < cost(b)
}

// ping measures how long rt takes for a request of a few hundred bytes. The first one may
// have to connect.
func (p *peer) ping(ctx context.Context, rt *peerRoute) bool {
	p.mu.Lock()
	s := p.sess
	p.mu.Unlock()
	r, _, ok := p.c.ready()
	if s == nil || !ok {
		return false
	}
	n, _ := r.Head()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var best time.Duration
	for range 3 {
		began := time.Now()
		resp, err := p.on(ctx, rt, s, "GET", "/api/device/roster?after="+strconv.Itoa(n), nil, nil, 0)
		if err != nil {
			return false
		}
		_, err = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
		if err != nil {
			return false
		}
		if took := time.Since(began); best == 0 || took < best {
			best = took
		}
	}
	p.mu.Lock()
	p.of(rt.kind).pinged(best)
	p.mu.Unlock()
	return true
}

// on sends one small request over rt, whichever way is in use, and only reads the answer.
func (p *peer) on(ctx context.Context, rt *peerRoute, s *peerSession, method, uri string, hdr map[string]string, body io.Reader, length int64) (*peerResp, error) {
	no := s.next()
	pr, pw := io.Pipe()
	go func() {
		_ = pw.CloseWithError(s.channel().Request(pw, no, innerReq{Method: method, URL: uri, Header: hdr, Length: &length}, nil))
	}()
	resp, err := p.post(ctx, rt, "/api/d", pr)
	if err != nil {
		_ = pr.CloseWithError(err)
		return nil, err
	}
	if resp.StatusCode != 200 {
		resp.Body.Close()
		_ = pr.CloseWithError(io.ErrClosedPipe)
		return nil, errPeerOffline
	}
	status, header, inner, err := s.channel().Reply(resp.Body, no)
	if err != nil {
		resp.Body.Close()
		return nil, err
	}
	return &peerResp{Status: status, Header: header, Body: readCloser{inner, resp.Body}}, nil
}

// ---------- looking ----------

// heard is what is known about the device from the server.
func (p *peer) heard() (pr presence, online, up bool) {
	p.c.mu.Lock()
	defer p.c.mu.Unlock()
	if d := p.c.devices[p.id]; d != nil {
		pr, online = d.P, d.Online
	}
	return pr, online, p.c.online
}

// straight finds the best way that doesn't lead through the server, nil if there is none.
func (p *peer) straight(ctx context.Context) *peerRoute {
	pr, _, _ := p.heard()
	if len(pr.Pins) == 0 {
		return nil
	}
	if a, ok := knock(ctx, pr.LAN, pr.Pins); ok {
		p.mu.Lock()
		p.of(a.kind).connected(a.took)
		p.mu.Unlock()
		return newRoute(a.kind, a.addr, a.base, directClient(pr.Pins))
	}
	if pr.Tether != "" {
		if base := p.c.a.tether.forward(ctx, pr.Tether); base != "" {
			if a, ok := knock(ctx, []string{base}, pr.Pins); ok {
				return newRoute(linkDirect, "", a.base, directClient(pr.Pins))
			}
		}
	}
	return nil
}

// relayed is the way through the server.
func (p *peer) relayed() (*peerRoute, error) {
	c := p.c
	_, online, up := p.heard()
	if !up {
		c.hurry()
	}
	if !up || !online {
		return nil, errPeerOffline
	}
	srv := c.serverFor(nil)
	if srv == "" {
		return nil, errPeerGone
	}
	hc := relayClient
	if c.tr != nil {
		hc = &http.Client{CheckRedirect: relayClient.CheckRedirect, Transport: c.tr}
	}
	return newRoute(linkRelay, "", srv+"/r/"+p.id, hc), nil
}

// find picks a path. deviceless answers (nobody home, relay says offline) are errors.
func (p *peer) find(ctx context.Context) (*peerRoute, error) {
	if rt := p.straight(ctx); rt != nil {
		return rt, nil
	}
	return p.relayed()
}

// better is a way that is clearly better than rt, nil if there is none.
func (p *peer) better(ctx context.Context, rt *peerRoute) *peerRoute {
	found := p.straight(ctx)
	if found != nil && found.kind == linkHome {
		return found
	}
	_, big := rt.load()
	if rt.kind == linkRelay {
		// connecting is not enough: something has to come through as well
		if found == nil || !p.ping(ctx, found) || big == 0 && p.ping(ctx, rt) && p.quicker(rt, found, 1.2, false) || big > 0 && p.quicker(rt, found, 1.2, true) {
			return nil
		}
		return found
	}
	// a VPN can lead through a server of its own that is slower
	far, err := p.relayed()
	if err != nil || big == 0 && !p.ping(ctx, far) {
		return nil
	}
	if big == 0 && !p.ping(ctx, rt) || p.quicker(far, rt, 1.5, big > 0) {
		return far
	}
	return nil
}

func (p *peer) quicker(a, b *peerRoute, times float64, loaded bool) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	m := p.of(b.kind)
	if p.route != b {
		m.fresh()
	}
	return beats(*p.of(a.kind), *m, times, loaded)
}

// change puts to in the place of from, unless something else has by now. What is under way
// on from comes to its end there.
func (p *peer) change(from, to *peerRoute) bool {
	p.mu.Lock()
	did := p.route == from && !p.dead
	if did {
		p.route, p.trial = to, nil
	}
	p.mu.Unlock()
	if did && (from == nil || to == nil || from.kind != to.kind) {
		p.c.changed()
	}
	return did
}

// maybeUpgrade looks for a better path now and then while not on the home network.
func (p *peer) maybeUpgrade(rt *peerRoute) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if rt.kind != linkHome && p.trial == nil && time.Since(p.since) >= upgradeEvery {
		p.lookLocked(rt)
	}
}

// lookLocked runs with mu held.
func (p *peer) lookLocked(rt *peerRoute) {
	if p.looking || p.dead || p.route != rt {
		return
	}
	p.looking = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		to := p.better(ctx, rt)
		if to != nil { // the session goes on: it doesn't depend on the path
			p.change(rt, to)
		}
		p.mu.Lock()
		p.looking, p.since = false, looked(to)
		if p.again { // a network that just came may not carry anything yet
			p.again, p.since = false, time.Now().Add(lookSoon-upgradeEvery)
		}
		p.mu.Unlock()
	}()
}

// looked is when the next look counts from after one that found to.
func looked(to *peerRoute) time.Time {
	if to != nil && to.kind != linkHome && to.kind != linkRelay { // it may be slow; don't wait a minute to find out
		return time.Now().Add(lookSoon - upgradeEvery)
	}
	return time.Now()
}

// peek finds out how the device is connected when nobody has opened anything on it yet,
// for a screen that shows it.
func (p *peer) peek() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.looking || p.dead || p.trial != nil || time.Since(p.peeked) < upgradeEvery {
		return
	}
	p.peeked = time.Now()
	rt := p.route
	if rt != nil && rt.inUse() { // whoever uses it notices
		return
	}
	p.looking = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if rt != nil && rt.kind != linkRelay && !p.answers(ctx, rt) {
			p.cut(rt)
			rt = nil
		}
		if rt == nil {
			if to, err := p.find(ctx); err == nil {
				p.change(nil, to)
			}
		} else if rt.kind != linkHome {
			if to := p.better(ctx, rt); to != nil {
				p.change(rt, to)
			}
		}
		p.mu.Lock()
		p.looking = false
		p.mu.Unlock()
	}()
}

// glance does that for all of the account's devices that are on.
func (c *acct) glance() {
	r, me, ok := c.ready()
	if !ok {
		return
	}
	c.mu.Lock()
	var ids []string
	for id, m := range r.Devices {
		d, p := c.devices[id], c.peers[id]
		near := p != nil && p.near()
		if id != me.ID() && hasFiles(m.Kind) && (near || d != nil && (d.Online || !c.online)) {
			ids = append(ids, id)
		}
	}
	c.mu.Unlock()
	for _, id := range ids {
		if p, err := c.peer(id); err == nil {
			p.peek()
		}
	}
}

// ---------- when a way breaks or changes ----------

// answers: whoever is at the end of rt still takes connections.
func (p *peer) answers(ctx context.Context, rt *peerRoute) bool {
	if rt.kind != linkRelay {
		pr, _, _ := p.heard()
		a, ok := knock(ctx, []string{rt.base}, pr.Pins)
		if ok && rt.kind != linkDirect { // that one is connected to on this device
			p.mu.Lock()
			p.of(rt.kind).connected(a.took)
			p.mu.Unlock()
		}
		return ok
	}
	req, err := http.NewRequest("GET", rt.base, nil)
	if err != nil || p.c.tr != nil {
		return true
	}
	if proxy, err := http.ProxyFromEnvironment(req); proxy != nil || err != nil {
		return true // the proxy's business
	}
	host := req.URL.Host
	if req.URL.Port() == "" {
		host = net.JoinHostPort(req.URL.Hostname(), map[string]string{"http": "80"}[req.URL.Scheme]+map[string]string{"https": "443"}[req.URL.Scheme])
	}
	conn, err := (&net.Dialer{Timeout: 2 * lanDial}).DialContext(ctx, "tcp", host)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

// cut gives rt up with all that is under way on it. Transfers go on over the next one.
func (p *peer) cut(rt *peerRoute) {
	p.change(rt, nil)
	rt.end()
	rt.hc.CloseIdleConnections()
}

// guard watches rt while requests are under way on it. TCP alone takes a quarter of an hour
// to notice that the other end is gone.
func (p *peer) guard(rt *peerRoute) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	var was int64
	var quiet, idle time.Duration
	wait, fails, full := stallAfter, 0, 0
	for {
		select {
		case <-rt.life.Done():
			return
		case <-t.C:
		}
		rt.mu.Lock()
		busy, big := rt.busy, len(rt.big)
		if busy > 0 {
			idle = 0
		} else if idle += time.Second; idle > 5*time.Second {
			rt.watched = false
			rt.mu.Unlock()
			p.settleTrial(rt, true)
			return
		}
		rt.mu.Unlock()
		is := rt.moved.Load()
		n := is - was
		was = is
		if n > 0 || busy == 0 {
			quiet, wait, fails = 0, stallAfter, 0
		} else if quiet += time.Second; quiet >= wait {
			ctx, cancel := context.WithTimeout(rt.life, 2*lanDial)
			if p.answers(ctx, rt) {
				quiet, fails, wait = 0, 0, min(2*wait, 30*time.Second)
			} else {
				fails++
			}
			cancel()
			if fails > 1 {
				p.cut(rt)
				return
			}
		}
		// the first seconds only fill buffers
		if held := rt.held(); big == 0 {
			full = 0
		} else if full++; full > 2 && !held {
			p.mu.Lock()
			m := p.of(rt.kind)
			m.at = time.Now()
			if m.n++; m.rate == 0 {
				m.rate = float64(n)
			} else {
				m.rate = (m.rate + float64(n)) / 2
			}
			p.mu.Unlock()
		}
		p.settleTrial(rt, false)
		p.maybeTry(rt, big)
		p.maybeUpgrade(rt)
	}
}

// maybeTry lets the next part of a slow transfer go through the server, to see whether
// that is faster. Nothing is sent twice for it.
func (p *peer) maybeTry(rt *peerRoute, big int) {
	if rt.kind == linkHome || rt.kind == linkRelay || big == 0 {
		return
	}
	p.mu.Lock()
	m, far := p.of(rt.kind), p.of(linkRelay)
	far.fresh()
	try := p.route == rt && p.trial == nil && !p.looking && m.known() && m.rate < rateEnough
	known := far.known()
	if known {
		try = try && beats(*far, *m, 1.5, true)
	} else {
		try = try && time.Since(p.tried) > retryOther
	}
	p.mu.Unlock()
	if !try {
		return
	}
	to, err := p.relayed()
	if err != nil {
		return
	}
	if known {
		p.change(rt, to)
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.route == rt && !p.dead {
		p.route, p.trial, p.tried = to, rt, time.Now()
	}
}

// settleTrial decides between the way that was tried and the one before.
func (p *peer) settleTrial(rt *peerRoute, over bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.route != rt || p.trial == nil {
		return
	}
	far, m := p.of(rt.kind), p.of(p.trial.kind)
	switch {
	case far.known() && beats(*far, *m, 1.5, true):
		p.trial = nil
		go p.c.changed()
	case far.known() || over || time.Since(p.tried) > 20*time.Second:
		if p.route, p.trial = p.trial, nil; p.route.life.Err() != nil { // it broke meanwhile
			p.route = nil
		}
	}
}

// roamed: this device is on another network now, or slept. What was known says nothing.
func (p *peer) roamed() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.measures, p.tried, p.peeked = nil, time.Time{}, time.Time{}
	rt := p.route
	if rt == nil || p.dead {
		return
	}
	p.again = true
	if !rt.inUse() {
		p.route, p.trial = nil, nil
		rt.hc.CloseIdleConnections()
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*lanDial)
		defer cancel()
		if !p.answers(ctx, rt) && !p.answers(ctx, rt) {
			p.cut(rt)
		} else if rt.kind != linkHome {
			p.mu.Lock()
			defer p.mu.Unlock()
			p.lookLocked(p.route)
		}
	}()
}

// ---------- this device's own networks ----------

// openLines are the connections to other devices and the server. One whose own address is
// gone from this device will never carry anything again, and says nothing of it.
var openLines lineSet

type lineSet struct {
	mu sync.Mutex
	m  map[*line]bool
}

type line struct {
	net.Conn
	s *lineSet
}

func (l *line) Close() error {
	l.s.mu.Lock()
	delete(l.s.m, l)
	l.s.mu.Unlock()
	return l.Conn.Close()
}

func (s *lineSet) dial(d *net.Dialer) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := d.DialContext(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		l := &line{c, s}
		s.mu.Lock()
		if s.m == nil {
			s.m = map[*line]bool{}
		}
		s.m[l] = true
		s.mu.Unlock()
		return l, nil
	}
}

func (s *lineSet) drop(gone func(netip.Addr) bool) {
	s.mu.Lock()
	var out []*line
	for l := range s.m {
		if ip := ipOf(l.LocalAddr()); ip.IsValid() && !ip.IsLoopback() && gone(ip) {
			out = append(out, l)
		}
	}
	s.mu.Unlock()
	for _, l := range out {
		_ = l.Close()
	}
}

func ownAddrs() map[netip.Addr]bool {
	out := map[netip.Addr]bool{}
	ifs, err := net.Interfaces()
	if err != nil {
		return nil
	}
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagRunning == 0 || i.Flags&net.FlagLoopback != 0 || forContainers(i.Name) {
			continue
		}
		as, _ := i.Addrs()
		for _, a := range as {
			if n, ok := a.(*net.IPNet); ok {
				if ip, ok := netip.AddrFromSlice(n.IP); ok && !ip.IsLinkLocalUnicast() {
					out[ip.Unmap()] = true
				}
			}
		}
	}
	return out
}

// roaming watches them for all accounts of this process that are at work.
var roaming struct {
	sync.Mutex
	on      map[context.Context]*acct
	running bool
	told    bool // the app hears of changes from the system and calls networkMoved
}

const (
	roamEvery = 2 * time.Second
	roamTold  = 30 * time.Second // still looked at, should the system have said nothing
)

var roamNow = make(chan struct{}, 1)

// networkWatched: the app says when the network changes, so asking all the time isn't needed.
func networkWatched() {
	roaming.Lock()
	roaming.told = true
	roaming.Unlock()
}

// networkMoved is called when the system says that this device is on another network. That can
// be one where it has the same address as before.
func networkMoved() { poke(roamNow) }

func (c *acct) watchNetwork(ctx context.Context) {
	roaming.Lock()
	defer roaming.Unlock()
	if roaming.on == nil {
		roaming.on = map[context.Context]*acct{}
	}
	roaming.on[ctx] = c
	context.AfterFunc(ctx, func() {
		roaming.Lock()
		defer roaming.Unlock()
		delete(roaming.on, ctx)
	})
	if !roaming.running {
		roaming.running = true
		go roam()
	}
}

func roam() {
	was, at := ownAddrs(), time.Now()
	for {
		roaming.Lock()
		every := roamEvery
		if roaming.told {
			every = roamTold
		}
		roaming.Unlock()
		moved := false
		select {
		case <-roamNow:
			moved = true
			time.Sleep(roamEvery / 4) // it says so more than once, the last time when all is set up
			select {
			case <-roamNow:
			default:
			}
		case <-time.After(every):
		}
		roaming.Lock()
		if len(roaming.on) == 0 {
			roaming.running = false
			roaming.Unlock()
			return
		}
		cs := make([]*acct, 0, len(roaming.on))
		for _, c := range roaming.on {
			cs = append(cs, c)
		}
		roaming.Unlock()
		slept := time.Now().Round(0).Sub(at.Round(0)) > time.Minute // the clock went on without us
		at = time.Now()
		is := ownAddrs()
		if is == nil || !slept && !moved && sameAddrs(is, was) {
			continue
		}
		if !slept && !moved { // one that comes back at once, like Wi-Fi between two access points, was no change
			time.Sleep(roamEvery / 4)
			if is = ownAddrs(); is == nil || sameAddrs(is, was) {
				continue
			}
		}
		was = is
		openLines.drop(func(ip netip.Addr) bool { return slept || !is[ip] })
		for _, c := range cs {
			c.roamed()
		}
	}
}

func sameAddrs(a, b map[netip.Addr]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for ip := range a {
		if !b[ip] {
			return false
		}
	}
	return true
}

func (c *acct) roamed() {
	c.mu.Lock()
	ps := make([]*peer, 0, len(c.peers))
	for _, p := range c.peers {
		ps = append(ps, p)
	}
	c.hurried = time.Time{}
	c.mu.Unlock()
	poke(c.relisten)
	poke(c.retunnel)
	c.publishSoon()
	for _, p := range ps {
		p.roamed()
	}
}

// ---------- a file that comes over more than one way ----------

// get is do for a file's bytes. When the way they come by breaks, or there is a better one,
// the rest comes over that.
func (p *peer) get(ctx context.Context, uri string, hdr map[string]string) (*peerResp, error) {
	resp, err := p.do(ctx, "GET", uri, hdr, nil, 0)
	if err != nil {
		return nil, err
	}
	b := &wayBody{ctx: ctx, p: p, uri: uri, hdr: hdr, body: resp.Body, rt: resp.rt, mark: resp.Header["Last-Modified"], tag: resp.Header["Etag"]}
	switch resp.Status {
	case http.StatusOK:
		b.size, err = strconv.ParseInt(resp.Header["Content-Length"], 10, 64)
		b.end = b.size
	case http.StatusPartialContent:
		b.off, b.end, b.size, err = spanOf(resp.Header["Content-Range"])
	default:
		return resp, nil
	}
	if err == nil && b.mark != "" {
		resp.Body = b
	}
	return resp, nil
}

// spanOf reads "bytes 5-9/20" as 5, 10, 20.
func spanOf(s string) (from, to, size int64, err error) {
	span, all, ok := strings.Cut(strings.TrimPrefix(s, "bytes "), "/")
	a, b, ok2 := strings.Cut(span, "-")
	if !ok || !ok2 {
		return 0, 0, 0, errors.New("no range")
	}
	from, e1 := strconv.ParseInt(a, 10, 64)
	to, e2 := strconv.ParseInt(b, 10, 64)
	size, e3 := strconv.ParseInt(all, 10, 64)
	return from, to + 1, size, errors.Join(e1, e2, e3)
}

type wayBody struct {
	ctx            context.Context
	p              *peer
	uri            string
	hdr            map[string]string
	body           io.ReadCloser
	rt             *peerRoute
	mark, tag      string
	off, end, size int64
	tries          int
}

func (s *wayBody) Read(b []byte) (int, error) {
	for {
		if s.body == nil || s.end-s.off > rateSpan && s.p.elsewhere(s.rt) {
			if err := s.reopen(); err != nil {
				if s.tries++; s.tries > 3 || s.ctx.Err() != nil || errors.Is(err, errCopyChanged) || !sleep(s.ctx, 200*time.Millisecond<<s.tries) {
					return 0, err
				}
				continue
			}
		}
		n, err := s.body.Read(b)
		if n > 0 {
			s.off += int64(n)
			s.tries = 0
			return n, nil
		}
		if err == nil || err == io.EOF || s.ctx.Err() != nil || s.off >= s.end {
			return 0, err
		}
		if s.tries++; s.tries > 3 {
			return 0, err
		}
		_ = s.body.Close()
		s.body = nil
	}
}

func (s *wayBody) reopen() error {
	hdr := map[string]string{}
	for k, v := range s.hdr {
		if k != "If-Range" && k != "If-None-Match" && k != "If-Modified-Since" {
			hdr[k] = v
		}
	}
	hdr["Range"] = "bytes=" + strconv.FormatInt(s.off, 10) + "-" + strconv.FormatInt(s.end-1, 10)
	resp, err := s.p.do(s.ctx, "GET", s.uri, hdr, nil, 0)
	if err != nil {
		return err
	}
	if s.body != nil {
		_ = s.body.Close()
	}
	s.body, s.rt = resp.Body, resp.rt
	if resp.Status >= 500 || resp.Status == http.StatusTooManyRequests {
		_ = s.Close()
		s.body = nil
		return errPeerOffline
	}
	from, _, size, err := spanOf(resp.Header["Content-Range"])
	if resp.Status != http.StatusPartialContent || err != nil || from != s.off || size != s.size || resp.Header["Last-Modified"] != s.mark || resp.Header["Etag"] != s.tag {
		_ = s.body.Close()
		s.body = nil
		return errCopyChanged
	}
	return nil
}

func (s *wayBody) Close() error {
	if s.body == nil {
		return nil
	}
	return s.body.Close()
}

// elsewhere: requests take another way than rt by now.
func (p *peer) elsewhere(rt *peerRoute) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.route != nil && p.route != rt
}
