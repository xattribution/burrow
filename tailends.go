package main

// Tailscale signs a machine out after a while (180 days, unless its network says otherwise),
// except where "key expiry" is turned off for it. Someone whose only way in is the ts.net
// address is locked out then, so an admin is told right after connecting, and again 30, 7
// and 1 days before, on the page and by mail.

import (
	"context"
	"fmt"
	"log"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	tailUntilKey = "tailscale_until" // when it ends, kept to know afterwards that this was it
	tailToldKey  = "tailscale_told"  // the last mail about it: the date and the days before
)

var tailMailAgain = time.Hour // after a mail that couldn't be sent

// tailEnds is what an admin sees on every page once it is near. Level is the days that were
// left when it was said last: 30, 7, 1, or 0 once it is over.
type tailEnds struct {
	Until   int64    `json:"until"`
	Level   int      `json:"level"`
	Machine string   `json:"machine,omitempty"`
	Ways    []string `json:"ways"`
}

func endLevel(until, now int64) (level int, near bool) {
	left := until - now
	for _, d := range []int{0, 1, 7, 30} {
		if left <= int64(d)*86400 {
			return d, true
		}
	}
	return 0, false
}

// machinePage is this server in Tailscale's list, where key expiry is turned off.
func machinePage(ip netip.Addr) string {
	if !ip.IsValid() {
		return tailMachines
	}
	return tailMachines + "/" + ip.String()
}

// keepEnd remembers when it ends.
func (t *tailnet) keepEnd(until int64) {
	v := ""
	if until > 0 {
		v = strconv.FormatInt(until, 10)
	}
	if t.a.st.get(tailUntilKey) != v {
		t.a.st.set(tailUntilKey, v)
	}
}

func (t *tailnet) keptEnd() int64 {
	n, _ := strconv.ParseInt(t.a.st.get(tailUntilKey), 10, 64)
	return n
}

// waysBesides are the addresses this server opens at without its place in the network.
func (t *tailnet) waysBesides() []string {
	a, out := t.a, []string{}
	add := func(u string) {
		p, err := url.Parse(u)
		if err != nil || p.Host == "" {
			return
		}
		h := webHost(p.Host)
		if ip, ok := hostIP(p.Hostname()); !strings.HasSuffix(p.Hostname(), ".ts.net") && !(ok && inTailnet(ip)) && !slices.Contains(out, h) {
			out = append(out, h)
		}
	}
	add(a.host.url)
	if a.publicUI.Load() {
		add(a.st.get("public_url"))
	}
	for _, u := range append(a.homeURLs(), a.homesFound()...) {
		add(u)
	}
	return out
}

// ends is nil while there is nothing to say.
func (t *tailnet) ends() *tailEnds {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	v, ip := t.now, t.ip
	t.mu.Unlock()
	until := v.Until
	if v.State == "lost" {
		until = v.Ended
	}
	level, near := endLevel(until, now())
	if until == 0 || !near {
		return nil
	}
	e := &tailEnds{Until: until, Level: level, Ways: t.waysBesides()}
	if v.State != "lost" {
		e.Machine = machinePage(ip)
	}
	return e
}

// stillOpens says what leads in without Tailscale.
func stillOpens(ways []string, over bool) string {
	it := "After that it opens at "
	if over {
		it = "It still opens at "
	}
	switch n := len(ways); n {
	case 0:
		return "No other address leads to it."
	case 1:
		return it + ways[0] + "."
	default:
		return it + strings.Join(ways[:n-1], ", ") + " and " + ways[n-1] + "."
	}
}

func mailedOf(e *tailEnds) string { return fmt.Sprintf("%d %d", e.Until, e.Level) }

// tellEnd mails the admins once for each level. Without mail set up it is kept for when it is.
func (t *tailnet) tellEnd(r *tailRun) {
	e, a := t.ends(), t.a
	if e == nil || !a.mail.on() || a.st.get(tailToldKey) == mailedOf(e) || time.Now().Before(r.mailAgain) || !r.mailing.CompareAndSwap(false, true) {
		return
	}
	r.mailAgain = time.Now().Add(tailMailAgain)
	t.mu.Lock()
	name := t.name
	t.mu.Unlock()
	day := time.Unix(e.Until, 0).Format("January 2, 2006")
	subject := "Tailscale signs " + name + " out on " + day
	body := fmt.Sprintf("On %s this server leaves your Tailscale network, and https://%s stops working. %s\n\nTo prevent that, open this page, choose the menu there and then Disable key expiry:\n\n%s\n", day, name, stillOpens(e.Ways, false), e.Machine)
	if e.Level == 0 {
		subject = "Tailscale signed " + name + " out"
		body = fmt.Sprintf("https://%s stopped working on %s, because its sign-in to Tailscale ran out. %s\n\nTo turn it on again, choose Connect under Settings, Tailscale.\n", name, day, stillOpens(e.Ways, true))
	}
	go func() {
		defer r.mailing.Store(false)
		sent := false
		for _, id := range a.ids(`SELECT id FROM users WHERE admin=1 AND disabled=0`) {
			u := a.activeUser(id)
			if u == nil {
				continue
			}
			to := a.mailOf(u)
			if to == "" {
				continue
			}
			ctx, cancel := context.WithTimeout(r.ctx, time.Minute)
			err := a.mail.send(ctx, to, subject, body)
			cancel()
			if err != nil {
				log.Printf("tailscale: the mail about its end wasn't sent: %v", err)
				continue
			}
			sent = true
		}
		if sent {
			a.st.set(tailToldKey, mailedOf(e))
		}
	}()
}
