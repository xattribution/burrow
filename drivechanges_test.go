package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"burrow/internal/broker/brokertest"
)

// TestDriveChanges: the drive hears which folder changed, and after a restart only what
// changed since, not that everything may be different.
func TestDriveChanges(t *testing.T) {
	was := changesEvery
	changesEvery = 300 * time.Millisecond
	defer func() { changesEvery = was }()
	srv := brokertest.NewTest(t)
	const who = "ann@example.test"
	pc := newDevice(t, srv, "Study PC", "windows", true)
	pc.write("Docs/Deep/a.txt", "hello")
	pc.signIn(srv, who)
	pc.ready()
	laptop := newDevice(t, srv, "Laptop", "mac", true)
	laptop.approveOn(srv, pc, who)
	pc.do("POST", "/api/app/folders", map[string]string{"path": filepath.Join(pc.dir, "Docs")}, 200, nil)

	var heard []string
	var ch <-chan string
	until := func(want string) {
		t.Helper()
		for end := time.After(20 * time.Second); ; {
			select {
			case s := <-ch:
				if heard = append(heard, s); s == want {
					return
				}
			case <-end:
				t.Fatalf("%q wasn't said, only %q", want, heard)
			}
		}
	}
	follow := func() (stop func()) {
		ctx, cancel := context.WithCancel(context.Background())
		heard, ch = nil, driveFS{laptop.n.a.acct}.Changes(ctx)
		return cancel
	}
	stop := follow()
	until("Study PC") // the first time everything has to be looked at
	time.Sleep(3 * changesEvery)
	pc.write("Docs/Deep/b.txt", "new")
	until("Study PC/Docs/Deep")
	time.Sleep(4 * changesEvery) // it is written down a round later
	stop()

	pc.write("Docs/c.txt", "while the laptop was off")
	time.Sleep(4 * time.Second) // the PC notices
	stop = follow()
	defer stop()
	until("Study PC/Docs")
	for _, s := range heard {
		if s == "Study PC" || strings.HasSuffix(s, "Deep") {
			t.Errorf("it was told %q again", heard)
		}
	}
}
