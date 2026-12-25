package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"burrow/internal/broker/brokertest"
)

// Two devices that share no network find a direct path through the bridge, once the
// Connect server names relays. The bridge is burrow-tether, built from tether/.
func TestAccountDirectPath(t *testing.T) {
	bin := os.Getenv("BURROW_TEST_TETHER_BIN")
	if bin == "" {
		t.Skip("BURROW_TEST_TETHER_BIN isn't set")
	}
	t.Setenv("BURROW_TETHER_BIN", bin)
	srv := brokertest.NewTest(t)
	a := newDevice(t, srv, "A", "windows", false)
	a.write("Docs/a.txt", "straight there")
	a.signIn(srv, "ed@example.test")
	a.ready()
	a.do("POST", "/api/app/folders", map[string]string{"path": filepath.Join(a.dir, "Docs")}, 200, nil)
	b := newDevice(t, srv, "B", "linux", false)
	b.approveOn(srv, a, "ed@example.test")
	for _, d := range []*device{a, b} {
		d.n.a.tether.setRelays([]string{"https://relay.invalid"}) // unreachable: only a direct path can work
	}
	wait := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(25 * time.Second); !ok(); time.Sleep(200 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("still waiting for ", what)
			}
		}
	}
	wait("the bridges", func() bool { return a.n.a.tether.address() != "" && b.n.a.tether.address() != "" })
	a.n.a.acct.publishSoon()
	b.n.a.acct.publishSoon()
	aID := a.id()
	knows := func(d *device, other string) bool {
		d.n.a.acct.mu.Lock()
		defer d.n.a.acct.mu.Unlock()
		x := d.n.a.acct.devices[other]
		return x != nil && x.P.Tether != ""
	}
	wait("each other's address", func() bool { return knows(b, aID) && knows(a, b.id()) })
	b.n.a.acct.mu.Lock()
	addr := b.n.a.acct.devices[aID].P.Tether
	b.n.a.acct.mu.Unlock()
	wait("a direct path", func() bool { return b.n.a.tether.forward(t.Context(), addr) != "" })
	// A direct path that takes longer than lanDial, as on a busy machine, means the relay for
	// now and another look a minute later. Look again at once instead.
	wait("the direct path to be used", func() bool {
		if p, err := b.n.a.acct.peer(aID); err == nil {
			p.failed(nil, 500) // forget the route it has
		}
		if code, body, _ := b.req("GET", "/api/peer/"+aID+"/api/raw?path=Docs/a.txt", nil); code != 200 || string(body) != "straight there" {
			t.Fatal(code, string(body))
		}
		return linkTo(b, aID) == linkDirect
	})
	// taken off the account: the bridge stops trusting it too
	a.do("DELETE", "/api/app/devices/"+b.id(), nil, 200, nil)
	wait("the bridge to forget it", func() bool {
		ps, _, err := a.n.a.tether.peers()
		return err == nil && len(ps) == 0
	})
}

func TestShellHelpers(t *testing.T) {
	srv := brokertest.NewTest(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("PATH", t.TempDir()) // no xdg-user-dir
	d := newDevice(t, srv, "A", "linux", true)
	d.write("Docs/sub/a.txt", "to keep")
	d.do("POST", "/api/app/folders", map[string]string{"path": filepath.Join(d.dir, "Docs")}, 200, nil)
	d.signIn(srv, "fay@example.test")
	d.ready()
	b := newDevice(t, srv, "B", "linux", false)
	b.approveOn(srv, d, "fay@example.test")
	dID := d.id()

	saved := func(x *device, want string) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
			all := x.s.saves.list()
			last := all[len(all)-1]
			if last.State == "done" {
				if last.Name != want {
					t.Fatalf("saved as %q, want %q", last.Name, want)
				}
				return
			}
			if last.State == "failed" || time.Now().After(end) {
				t.Fatalf("not saved: %+v", last)
			}
		}
	}
	d.do("POST", "/api/app/save", map[string]any{"device": "this", "path": "Docs/sub/a.txt"}, 200, nil)
	saved(d, "a.txt")
	b.do("POST", "/api/app/save", map[string]any{"device": dID, "path": "Docs/sub/a.txt"}, 200, nil)
	saved(b, "a (2).txt") // never over a file that is there
	b.do("POST", "/api/app/save", map[string]any{"device": dID, "path": "Docs", "zip": true}, 200, nil)
	saved(b, "Docs.zip")
	if got, err := os.ReadFile(filepath.Join(home, "Downloads", "a (2).txt")); err != nil || string(got) != "to keep" {
		t.Fatal(string(got), err)
	}
	b.do("POST", "/api/app/save", map[string]any{"device": dID, "path": "Docs/../../state/device.key"}, 200, nil)
	time.Sleep(500 * time.Millisecond)
	if all := b.s.saves.list(); all[len(all)-1].State != "failed" {
		t.Fatalf("saved something that isn't shared: %+v", all[len(all)-1])
	}
	if left, _ := filepath.Glob(filepath.Join(home, "Downloads", ".burrow-save-*")); len(left) > 0 {
		t.Fatal("left behind:", left)
	}

	var opened string
	d.s.open = func(u string) { opened = u }
	for _, bad := range []string{"file:///etc/passwd", "javascript:alert(1)", "calc.exe", "https://user:pw@evil.example/", "http://example.com/"} {
		d.do("POST", "/api/app/open", map[string]string{"url": bad}, 400, nil)
	}
	if opened != "" {
		t.Fatal("opened", opened)
	}
	d.do("POST", "/api/app/open", map[string]string{"url": "https://example.com/a"}, 200, nil)
	if opened != "https://example.com/a" {
		t.Fatal("not opened")
	}
}
