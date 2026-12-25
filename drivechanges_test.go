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
		c := driveFS{laptop.n.a.acct}.Changes(ctx)
		heard, ch = nil, c
		return func() { ended(cancel, c) }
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

// TestDriveChangesNotMissed: a clock that is set back, and a device that takes the name of
// another one.
func TestDriveChangesNotMissed(t *testing.T) {
	was := changesEvery
	changesEvery = 300 * time.Millisecond
	defer func() { changesEvery = was }()
	srv := brokertest.NewTest(t)
	const who = "ann@example.test"
	pc := newDevice(t, srv, "Study PC", "windows", true)
	pc.write("Docs/a.txt", "hello")
	pc.signIn(srv, who)
	pc.ready()
	laptop := newDevice(t, srv, "Laptop", "mac", true)
	laptop.approveOn(srv, pc, who)
	pc.do("POST", "/api/app/folders", map[string]string{"path": filepath.Join(pc.dir, "Docs")}, 200, nil)
	time.Sleep(3 * time.Second) // it is indexed

	ctx, cancel := context.WithCancel(context.Background())
	ch := driveFS{laptop.n.a.acct}.Changes(ctx)
	defer ended(cancel, ch)
	until := func(want string) {
		t.Helper()
		var heard []string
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
	until("Study PC")

	// this one was logged while the clock was two hours ahead
	if _, err := pc.n.a.st.exec(`INSERT INTO changes(ts,kind,path,is_dir,size) VALUES(?,'added','Docs/Ahead/x.txt',0,1)`, now()+7200); err != nil {
		t.Fatal(err)
	}
	until("Study PC/Docs/Ahead")
	pc.write("Docs/b.txt", "new")
	until("Study PC/Docs")

	// what is known below a name isn't about the device that has the name now
	pc.do("PATCH", "/api/app/device", map[string]string{"name": "Old PC"}, 200, nil)
	until("Old PC")
}

// ended waits until nobody uses changesEvery any more.
func ended(cancel func(), ch <-chan string) {
	cancel()
	for range ch {
	}
}
