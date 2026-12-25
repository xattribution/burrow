package main

// The addresses at which this Burrow is reached without the Connect server. On a computer
// they are those of its interfaces. A container can't see them: there they are what an admin
// wrote down, and what admins' browsers used to open it, as long as Burrow itself answers.

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	homeMost  = 8 // addresses in all; the other devices try no more
	homeKeep  = 30 * 24 * time.Hour
	homeCheck = 5 * time.Minute
)

// homeSeen is an address someone reached this Burrow by.
type homeSeen struct {
	URL  string `json:"url"`
	Used int64  `json:"used"`         // when someone last did
	OK   int64  `json:"ok,omitempty"` // when it last answered from here with the own certificate
	Miss int    `json:"miss,omitempty"`
}

// offered: a container may be unable to reach its own machine's address. Then what counts is
// that others do. One that did answer from here has to go on doing so.
func (h homeSeen) offered() bool { return h.OK == 0 || h.Miss < 2 }

type homeState struct {
	mu      sync.Mutex
	checked time.Time
	busy    bool
	noted   map[string]time.Time // so not every request reads and writes the settings
}

// homeURLs are the addresses an admin wrote down.
func (a *App) homeURLs() (out []string) {
	for _, u := range append([]string{a.st.get("lan_url")}, strings.Fields(a.st.get("lan_more"))...) {
		if u != "" && !slices.Contains(out, u) {
			out = append(out, u)
		}
	}
	return out
}

// setHomeURLs keeps the first where versions before 0.1.2 look for the only one.
func (a *App) setHomeURLs(us []string) {
	first := ""
	if len(us) > 0 {
		first, us = us[0], us[1:]
	}
	a.st.set("lan_url", first)
	a.st.set("lan_more", strings.Join(us, "\n"))
}

func parseHomeURLs(s string) (out []string, err error) {
	for _, l := range strings.FieldsFunc(s, func(r rune) bool { return strings.ContainsRune(" ,\t\r\n", r) }) {
		u, err := normalizeURL(l)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(out, u) {
			out = append(out, u)
		}
	}
	return out, nil
}

// homesSeen runs with home.mu held.
func (a *App) homesSeen() []homeSeen {
	var out []homeSeen
	_ = json.Unmarshal([]byte(a.st.get("lan_learned")), &out)
	if v := a.st.get("lan_seen"); v != "" && !slices.ContainsFunc(out, func(h homeSeen) bool { return h.URL == v }) {
		out = append(out, homeSeen{URL: v, Used: now()})
	}
	return out
}

func (a *App) saveHomes(hs []homeSeen) {
	b, _ := json.Marshal(hs)
	a.st.set("lan_learned", string(b))
}

// homesFound are the addresses that were learned and still count, home network first.
func (a *App) homesFound() (out []string) {
	a.home.mu.Lock()
	defer a.home.mu.Unlock()
	for _, h := range a.homesSeen() {
		if h.offered() {
			out = append(out, h.URL)
		}
	}
	sortHomes(out)
	return out
}

func sortHomes(us []string) {
	slices.SortStableFunc(us, func(x, y string) int {
		far := func(u string) int {
			if ip, ok := hostIP(hostOf(u)); ok && inTailnet(ip) {
				return 1
			}
			return 0
		}
		return far(x) - far(y)
	})
}

// hostIP is the address in a Host header or a URL's host, if it is one.
func hostIP(host string) (netip.Addr, bool) {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	ip, err := netip.ParseAddr(strings.Trim(host, "[]"))
	return ip.Unmap(), err == nil && ip.Zone() == ""
}

// proxied: r came through something that isn't this Burrow, whether that is trusted or not.
func proxied(r *http.Request) bool {
	for _, k := range []string{"X-Forwarded-For", "X-Forwarded-Host", "X-Real-Ip", "Forwarded", "Cf-Ray", "Cf-Connecting-Ip"} {
		if r.Header.Get(k) != "" {
			return true
		}
	}
	return false
}

// noteLAN remembers the address on a private network an admin's browser used. A container
// can't find out its own, and the users' other devices need them to connect without the
// proxy.
func (a *App) noteLAN(r *http.Request) {
	if a.hosted == nil && !ownNetwork() || publicListener(r) || viaConnect(r) || viaTether(r) || proxied(r) {
		return
	}
	ip, ok := hostIP(r.Host)
	if !ok || !ip.IsPrivate() && !inTailnet(ip) {
		return
	}
	v := "https://" + r.Host
	if pu := a.st.get("public_url"); pu != "" && strings.EqualFold(hostOf(pu), r.Host) || onConnectName(r) {
		return
	}
	if a.homeUsed(v, true) {
		for _, c := range a.accts() {
			c.publishSoon()
		}
	}
	if ip.Is4() && ip.IsPrivate() && a.st.get("lan_url") == "" && v != a.st.get("lan_seen") {
		a.st.set("lan_seen", v)
	}
}

// homeUsed: someone got here by v. Only what an admin uses is added; the certificate a
// device insists on proves an address too, so its use keeps one. It returns whether v is new.
func (a *App) homeUsed(v string, add bool) bool {
	a.home.mu.Lock()
	defer a.home.mu.Unlock()
	if time.Since(a.home.noted[v]) < time.Hour || !add && time.Since(a.home.noted["not "+v]) < time.Hour {
		return false
	}
	hs := a.homesSeen()
	i := slices.IndexFunc(hs, func(h homeSeen) bool { return h.URL == v })
	if i < 0 {
		if !add {
			a.home.note("not " + v)
			return false
		}
		a.home.note(v)
		if len(hs) >= 2*homeMost { // the one that went unused longest makes room
			slices.SortFunc(hs, func(x, y homeSeen) int { return int(y.Used - x.Used) })
			hs = hs[:2*homeMost-1]
		}
		a.home.checked = time.Time{}
		a.saveHomes(append(hs, homeSeen{URL: v, Used: now()}))
		return true
	}
	a.home.note(v)
	hs[i].Used = now()
	a.saveHomes(hs)
	return false
}

func (h *homeState) note(v string) {
	if h.noted == nil || len(h.noted) > 100 {
		h.noted = map[string]time.Time{}
	}
	h.noted[v] = time.Now()
}

// checkHomes asks each learned address, now and then, who answers there. It returns whether
// that changed what other devices are told.
func (a *App) checkHomes(ctx context.Context) bool {
	a.home.mu.Lock()
	hs := a.homesSeen()
	wait := homeCheck
	if slices.ContainsFunc(hs, func(h homeSeen) bool { return h.Miss == 1 }) {
		wait = time.Minute / 2
	}
	if a.home.busy || len(hs) == 0 || time.Since(a.home.checked) < wait {
		a.home.mu.Unlock()
		return false
	}
	a.home.busy, a.home.checked = true, time.Now()
	a.home.mu.Unlock()
	was := a.homesFound()

	said := map[string]string{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, h := range hs {
		wg.Go(func() {
			s := whoAnswers(ctx, h.URL, a.certPins())
			mu.Lock()
			defer mu.Unlock()
			said[h.URL] = s
		})
	}
	wg.Wait()

	a.home.mu.Lock()
	defer func() { a.home.busy = false; a.home.mu.Unlock() }()
	if ctx.Err() != nil {
		return false
	}
	var out []homeSeen
	for _, h := range a.homesSeen() { // more may have come meanwhile
		switch said[h.URL] {
		case "me":
			h.OK, h.Miss = now(), 0
		case "other":
			delete(a.home.noted, h.URL)
			if a.st.get("lan_seen") == h.URL {
				a.st.set("lan_seen", "")
			}
			continue
		case "nobody":
			h.Miss++
		}
		if now()-max(h.Used, h.OK) < int64(homeKeep.Seconds()) {
			out = append(out, h)
			continue
		}
		delete(a.home.noted, h.URL)
		if a.st.get("lan_seen") == h.URL {
			a.st.set("lan_seen", "")
		}
	}
	a.saveHomes(out)
	is := []string{}
	for _, h := range out {
		if h.offered() {
			is = append(is, h.URL)
		}
	}
	sortHomes(is)
	return !slices.Equal(was, is)
}

// whoAnswers is "me" for this Burrow's own certificate, "other" for another one, "nobody".
func whoAnswers(ctx context.Context, at string, pins []string) string {
	u, err := url.Parse(at)
	if err != nil {
		return "other"
	}
	host := u.Host
	if u.Port() == "" {
		host = net.JoinHostPort(u.Hostname(), "443")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	who := "nobody"
	d := tls.Dialer{Config: &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: true, VerifyConnection: func(cs tls.ConnectionState) error { // #nosec: only compared, nothing is sent
		who = "other"
		if len(cs.PeerCertificates) > 0 {
			sum := sha256.Sum256(cs.PeerCertificates[0].Raw)
			if slices.Contains(pins, base64.RawURLEncoding.EncodeToString(sum[:])) {
				who = "me"
			}
		}
		return nil
	}}}
	if c, err := d.DialContext(ctx, "tcp", host); err == nil {
		c.Close()
	}
	return who
}

// learns: this device can't see its own addresses.
func (c *acct) learns() bool { return c.uid != 0 || ownNetwork() }

// lanAddrs are the addresses this device has on its own networks, in the order others
// should prefer them.
func (c *acct) lanAddrs() []string {
	out := c.a.homeURLs()
	add := func(us []string) {
		for _, u := range us {
			if !slices.Contains(out, u) {
				out = append(out, u)
			}
		}
	}
	set := len(out) > 0
	if c.learns() {
		add(c.a.homesFound())
	}
	bound, _, _ := net.SplitHostPort(c.a.cfg.Addr)
	if ip := net.ParseIP(bound); c.port != "" && !ownNetwork() && (!set || ip == nil || ip.IsUnspecified()) {
		add(ifaceURLs(c.port)) // else a container's own address, which means nothing outside it
	}
	if t := c.a.tail.address(); t != "" {
		out = append(out[:min(len(out), homeMost-1)], t)
	}
	return out[:min(len(out), homeMost)]
}

// forContainers: a network between this computer and its containers. It comes and goes with them.
func forContainers(name string) bool {
	return strings.HasPrefix(name, "docker") || strings.HasPrefix(name, "br-") || strings.HasPrefix(name, "veth")
}

func ifaceURLs(port string) []string {
	var out, six []string
	tail4 := false
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 || forContainers(i.Name) {
			continue
		}
		as, _ := i.Addrs()
		for _, x := range as {
			n, ok := x.(*net.IPNet)
			if !ok {
				continue
			}
			ip, _ := netip.AddrFromSlice(n.IP)
			if ip = ip.Unmap(); !ip.IsPrivate() && !inTailnet(ip) {
				continue
			}
			u := "https://" + net.JoinHostPort(ip.String(), port)
			if ip.Is4() {
				out = append(out, u)
				tail4 = tail4 || inTailnet(ip)
			} else {
				six = append(six, u)
			}
		}
	}
	slices.Sort(out)
	slices.Sort(six)
	if tail4 { // the same way once more
		six = slices.DeleteFunc(six, func(u string) bool { ip, _ := hostIP(hostOf(u)); return inTailnet(ip) })
	}
	out = append(out, six[:min(len(six), 2)]...) // a network card can have a new one every day
	sortHomes(out)
	return out
}

// browserWay is how a browser got to this server. Under the server's name that is always
// through whatever the name leads to, also at home.
func (a *App) browserWay(r *http.Request) string {
	if viaTailnet(r) {
		return linkTailscale
	}
	if publicListener(r) || viaConnect(r) || viaTether(r) || proxied(r) || onConnectName(r) {
		return linkRelay
	}
	ip, ok := hostIP(r.Host)
	if !ok {
		h := strings.ToLower(r.Host)
		if x, _, err := net.SplitHostPort(h); err == nil {
			h = x
		}
		if strings.HasSuffix(h, ".ts.net") {
			return linkTailscale
		}
		for _, end := range []string{".local", ".lan", ".home.arpa"} { // names that lead nowhere else
			if strings.HasSuffix(h, end) || !strings.Contains(h, ".") {
				return linkHome
			}
		}
		return linkRelay
	}
	switch {
	case inTailnet(ip):
		return linkTailscale
	case ip.IsPrivate(), ip.IsLoopback():
		return linkHome
	}
	return linkDirect
}
