package main

// Turning the OS drive on and off for the app.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"burrow/internal/drive"
	"burrow/internal/product"
)

type driveMount struct {
	a   *App
	dir string
	m   drive.Mounter

	op  sync.Mutex // one change at a time
	mu  sync.Mutex
	on  bool
	err string
	p   string
}

func newDriveCtl(a *App, state string) driveCtl {
	return &driveMount{a: a, dir: filepath.Join(state, "drive"), m: drive.NewMounter()}
}

func (d *driveMount) Status() driveStatus {
	d.mu.Lock()
	s := driveStatus{Available: true, On: d.on, Path: d.p, Error: d.err}
	d.mu.Unlock()
	if err := d.m.Available(); err != nil {
		s.Available = false
		if s.Error == "" {
			s.Error = sentence(err)
		}
	}
	if s.On {
		st := d.m.Status()
		s.Pending, s.Failed = st.Pending, st.Failed
		if st.Error != "" {
			s.Error = sentence(errors.New(st.Error))
		}
	}
	return s
}

func (d *driveMount) Set(on bool) error {
	d.op.Lock()
	defer d.op.Unlock()
	d.mu.Lock()
	was := d.on
	d.mu.Unlock()
	if on == was {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var p string
	var err error
	if on {
		d.a.acct.mu.Lock()
		name := d.a.acct.s.Name
		d.a.acct.mu.Unlock()
		p, err = d.m.Mount(ctx, driveFS{d.a.acct}, drive.Options{Dir: d.dir, DeviceName: name, Log: log.Printf})
	} else {
		err = d.m.Unmount(ctx)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if !on && err != nil && !d.m.Status().On { // off, with files left behind that nobody has yet
		d.on, d.p, d.err = false, "", sentence(err)
		return nil
	}
	if err != nil {
		d.err = sentence(err)
		return err
	}
	d.on, d.p, d.err = on, p, ""
	return nil
}

// Stop is for when Burrow ends: the choice to have a drive stays.
func (d *driveMount) Stop() {
	d.op.Lock()
	defer d.op.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := d.m.Close(ctx); err != nil {
		log.Printf("drive: %v", err)
	}
}

func (d *driveMount) Outbox() []drive.Outgoing { return d.m.Outbox() }

func (d *driveMount) Settle(id, action, dir string) error {
	switch action {
	case "retry":
		return d.m.Retry(id)
	case "discard":
		return d.m.Discard(id)
	case "save":
		for _, o := range d.m.Outbox() {
			if o.ID != id {
				continue
			}
			name := path.Base(o.Path)
			ext := path.Ext(name)
			for i := 1; i < 1000; i++ {
				as := name
				if i > 1 {
					as = fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(name, ext), i, ext)
				}
				if _, err := os.Lstat(filepath.Join(dir, as)); err == nil {
					continue
				}
				return d.m.SaveTo(id, filepath.Join(dir, as))
			}
		}
		return errors.New("that change is gone")
	}
	return errors.New("bad request")
}

// removeDrive takes the drive away while Burrow isn't running, for the uninstaller.
// It is mounted once more, with every device offline, because only that takes back
// everything the last time left. Edits that were never sent stay as files.
func removeDrive(state string) error {
	if _, err := os.Stat(filepath.Join(state, "drive")); err != nil {
		return nil // there never was one
	}
	if _, ok := runningApp(state); ok {
		return errors.New("quit " + product.Name + " first")
	}
	m := drive.NewMounter()
	if m.Available() != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	nobody := &acct{subs: map[chan struct{}]bool{}, peers: map[string]*peer{}, devices: map[string]*acctDevice{}}
	if _, err := m.Mount(ctx, driveFS{nobody}, drive.Options{Dir: filepath.Join(state, "drive"), Log: log.Printf}); err != nil {
		return err
	}
	return m.Unmount(ctx)
}
