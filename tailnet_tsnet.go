//go:build tailscale

package main

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/netip"
	"os"
	"strings"
	"sync"

	"tailscale.com/client/local"
	"tailscale.com/envknob"
	"tailscale.com/feature/buildfeatures"
	"tailscale.com/ipn"
	"tailscale.com/logtail"
	"tailscale.com/tsnet"
)

func init() { startTailNode = openTsNode }

// Tailscale's library also has a small server of its own that answers everyone in the
// network, and ways for Tailscale to look into this process, its environment included. The
// tags ts_omit_peerapiserver and ts_omit_debug leave them out, and nothing builds without.
var _ = map[bool]bool{true: true, buildfeatures.HasPeerAPIServer || buildfeatures.HasDebug: false}

// tsNode is the machine in the network, from Tailscale's own library (tsnet). Funnel, which
// would open it to the internet, is never asked for, and what an older run may have left of
// such a wish is cleared when it connects.
type tsNode struct {
	s       *tsnet.Server
	lc      *local.Client
	stop    context.CancelFunc
	unlock  func()
	changed chan struct{}

	mu      sync.Mutex
	trouble string
	cleared bool
	gone    bool // Tailscale says it doesn't know this machine
}

// tailCertFor stands in for Let's Encrypt in tests.
var tailCertFor func(name string) (*tls.Certificate, error)

func openTsNode(dir, name, key string) (tailNode, error) {
	envknob.SetNoLogsNoSupport() // Tailscale's programs send it their logs; this one doesn't, and keeps none
	logtail.Disable()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, err
	}
	unlock, err := lockState(dir)
	if err != nil {
		return nil, errors.New("another server uses this state folder")
	}
	n := &tsNode{unlock: unlock, changed: make(chan struct{}, 1), s: &tsnet.Server{
		Dir: dir, Hostname: name, AuthKey: key,
		UserLogf: func(string, ...any) {}, // would log the address to sign in at
	}}
	n.s.Logf = n.hear
	if err := n.s.Start(); err != nil {
		unlock()
		return nil, err
	}
	if n.lc, err = n.s.LocalClient(); err != nil {
		n.s.Close()
		unlock()
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	n.stop = cancel
	go n.watch(ctx)
	return n, nil
}

// hear is given what Tailscale's side would write to a log, for one thing it says nowhere
// else: a machine deleted from the network can go on for as long as it runs.
func (n *tsNode) hear(_ string, args ...any) {
	for _, a := range args {
		if err, ok := a.(error); ok && strings.Contains(err.Error(), "node not found") {
			n.mu.Lock()
			n.gone = true
			n.mu.Unlock()
			poke(n.changed)
		}
	}
}

func (n *tsNode) watch(ctx context.Context) {
	for ctx.Err() == nil {
		w, err := n.lc.WatchIPNBus(ctx, ipn.NotifyInitialState)
		if err != nil {
			return // only when it is closed
		}
		for {
			m, err := w.Next()
			if err != nil {
				break
			}
			if m.ErrMessage != nil {
				n.mu.Lock()
				n.trouble = *m.ErrMessage
				n.mu.Unlock()
			}
			if m.SelfChange != nil || m.NetMap != nil {
				n.mu.Lock()
				n.gone = false
				n.mu.Unlock()
			}
			if m.State != nil || m.ErrMessage != nil || m.BrowseToURL != nil || m.SelfChange != nil || m.NetMap != nil {
				poke(n.changed)
			}
		}
		w.Close()
	}
}

func (n *tsNode) Changed() <-chan struct{} { return n.changed }

func (n *tsNode) Trouble() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.trouble
}

func (n *tsNode) Look(ctx context.Context) (l tailLook, err error) {
	st, err := n.lc.StatusWithoutPeers(ctx)
	if err != nil {
		return l, err
	}
	l.State, l.Login = st.BackendState, st.AuthURL
	if st.Self != nil {
		l.Name = strings.ToLower(strings.TrimSuffix(st.Self.DNSName, "."))
		if st.Self.KeyExpiry != nil {
			l.Expires = st.Self.KeyExpiry.Unix()
		}
	}
	for _, d := range st.CertDomains {
		l.HTTPS = l.HTTPS || strings.EqualFold(d, l.Name)
	}
	l.HTTPS = l.HTTPS && st.CurrentTailnet != nil && st.CurrentTailnet.MagicDNSEnabled
	for _, ip := range st.TailscaleIPs {
		if !l.IP.IsValid() || ip.Is4() {
			l.IP = ip
		}
	}
	for _, h := range st.Health {
		l.Cut = l.Cut || strings.Contains(h, "coordination server")
	}
	n.mu.Lock()
	gone := n.gone
	n.mu.Unlock()
	if gone && l.State == "Running" {
		l.State = "NeedsLogin"
	}
	if l.State == "Running" {
		n.mu.Lock()
		done := n.cleared
		n.trouble = ""
		n.mu.Unlock()
		if !done {
			if err = n.plain(ctx); err == nil {
				n.mu.Lock()
				n.cleared = true
				n.mu.Unlock()
			}
		}
	}
	return l, err
}

// plain: only this server is reached there. It passes nothing on, takes no routes and uses
// no other machine's names.
func (n *tsNode) plain(ctx context.Context) error {
	if err := n.lc.SetServeConfig(ctx, &ipn.ServeConfig{}); err != nil {
		return err
	}
	_, err := n.lc.EditPrefs(ctx, &ipn.MaskedPrefs{
		RouteAllSet: true, CorpDNSSet: true, AdvertiseRoutesSet: true, AdvertiseServicesSet: true, RunSSHSet: true,
		Prefs: ipn.Prefs{AdvertiseRoutes: []netip.Prefix{}, AdvertiseServices: []string{}},
	})
	return err
}

func (n *tsNode) Listen(port string) (net.Listener, error) { return n.s.Listen("tcp", ":"+port) }

func (n *tsNode) Cert(ctx context.Context, name string) error {
	if tailCertFor != nil {
		_, err := tailCertFor(name)
		return err
	}
	_, _, err := n.lc.CertPair(ctx, name)
	return err
}

func (n *tsNode) GetCertificate(hi *tls.ClientHelloInfo) (*tls.Certificate, error) {
	if tailCertFor != nil {
		return tailCertFor(hi.ServerName)
	}
	return n.lc.GetCertificate(hi)
}

func (n *tsNode) Logout(ctx context.Context) error { return n.lc.Logout(ctx) }

func (n *tsNode) Close() {
	n.stop()
	_ = n.s.Close()
	n.unlock()
}
