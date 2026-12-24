package main

// Turning the OS drive on and off for the app.

import (
	"context"
	"errors"
	"log"
	"path/filepath"
	"sync"
	"time"

	"burrow/internal/drive"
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
