package drive

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"burrow/internal/product"
)

// Mounter shows an FS as a folder of the operating system. Its methods can be
// called from any goroutine.
type Mounter interface {
	// Available is nil when this computer can show the drive, else a sentence that
	// says what is missing.
	Available() error

	// Mount turns the drive on and returns where it is. If a crash left the last one
	// behind, it is cleaned up first.
	Mount(ctx context.Context, f FS, opt Options) (path string, err error)

	// Unmount turns the drive off and removes every trace of it. It first gives edits
	// that can be sent now up to 10 seconds. The rest stays: in the outbox on Linux
	// and macOS, as ordinary files in the folder on Windows.
	Unmount(ctx context.Context) error

	// Close is for when Burrow itself ends. On Windows the folder stays, with its
	// names, until the next Mount. Elsewhere it is the same as Unmount.
	Close(ctx context.Context) error

	Status() Status

	// Outbox lists the edits their owners don't have yet, oldest first. Retry sends
	// one again, SaveTo copies one to a new file on this computer and takes it out,
	// and Discard throws one away. They only work while the drive is on.
	Outbox() []Outgoing
	Retry(id string) error
	SaveTo(id, file string) error
	Discard(id string) error
}

// Status is how the drive is doing.
type Status struct {
	On    bool   `json:"on"`
	Path  string `json:"path"`
	Error string `json:"error,omitempty"` // why it is off although it was turned on
	// Pending edits are on their way or wait for a device; Failed ones need the
	// person. After Unmount these are the numbers it ended with.
	Pending int   `json:"pending"`
	Failed  int   `json:"failed"`
	Cache   int64 `json:"cache"` // bytes on this disk
}

// adapter is one operating system's way to show a drive.
type adapter interface {
	available() error
	// attach shows d at path; lost is called if the operating system takes the drive
	// away later.
	attach(ctx context.Context, d *Drive, path string, lost func(error)) error
	// hooks are asked for before attach.
	hooks() hooks
	// flush hands over what the adapter itself still holds back.
	flush()
	// detach undoes attach. With keep, what makes sense to leave for the next time
	// stays.
	detach(ctx context.Context, keep bool) error
}

type mounter struct {
	make func() adapter
	op   sync.Mutex // one mount or unmount at a time

	mu    sync.Mutex
	a     adapter
	d     *Drive
	path  string
	err   string
	last  Status
	epoch int
}

func (m *mounter) Available() error { return m.make().available() }

func (m *mounter) Mount(ctx context.Context, f FS, opt Options) (string, error) {
	m.op.Lock()
	defer m.op.Unlock()
	m.mu.Lock()
	on, at := m.d != nil && m.err == "", m.path
	m.mu.Unlock()
	if on {
		return at, nil
	}
	_ = m.off(ctx, false) // one that was lost

	a := m.make()
	if err := a.available(); err != nil {
		return "", err
	}
	path := opt.Path
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("the home folder can't be found: %w", err)
		}
		path = filepath.Join(home, product.Name)
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	d, err := newDrive(f, opt, a.hooks())
	if err != nil {
		return "", err
	}
	m.mu.Lock()
	m.epoch++
	epoch := m.epoch
	m.mu.Unlock()
	lost := func(err error) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.epoch == epoch && m.err == "" {
			m.err = "the drive was taken away by the system"
			if err != nil {
				m.err += ": " + err.Error()
			}
		}
	}
	if err := a.attach(ctx, d, path, lost); err != nil {
		d.close()
		return "", err
	}
	d.start()
	m.mu.Lock()
	m.a, m.d, m.path, m.err = a, d, path, ""
	m.mu.Unlock()
	return path, nil
}

func (m *mounter) Unmount(ctx context.Context) error { return m.stop(ctx, false) }
func (m *mounter) Close(ctx context.Context) error   { return m.stop(ctx, true) }

func (m *mounter) stop(ctx context.Context, keep bool) error {
	m.op.Lock()
	defer m.op.Unlock()
	return m.off(ctx, keep)
}

func (m *mounter) off(ctx context.Context, keep bool) error {
	m.mu.Lock()
	a, d := m.a, m.d
	m.mu.Unlock()
	if d == nil {
		m.mu.Lock()
		m.err = ""
		m.mu.Unlock()
		return nil
	}
	a.flush()
	wait, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	d.drain(wait)
	err := a.detach(ctx, keep)
	if err != nil && !errors.Is(err, errLeftBehind) {
		return err // still there, and still working
	}
	d.drain(wait) // turning it off may have brought out a last edit
	d.close()
	last := count(d)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.epoch++
	m.a, m.d, m.path, m.err, m.last = nil, nil, "", "", last
	return err
}

// errLeftBehind is wrapped when the drive is off but something of it is still there.
var errLeftBehind = errors.New("something of the drive couldn't be removed")

func count(d *Drive) Status {
	var s Status
	for _, o := range d.outgoing() {
		if o.State == "failed" {
			s.Failed++
		} else {
			s.Pending++
		}
	}
	s.Cache = d.blocks.size()
	return s
}

func (m *mounter) Status() Status {
	m.mu.Lock()
	d, s := m.d, m.last
	path, e := m.path, m.err
	m.mu.Unlock()
	if d == nil {
		return s
	}
	s = count(d)
	s.On, s.Path, s.Error = e == "", path, e
	return s
}

func (m *mounter) drive() *Drive {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.d
}

func (m *mounter) Outbox() []Outgoing {
	if d := m.drive(); d != nil {
		return d.outgoing()
	}
	return []Outgoing{}
}

func (m *mounter) Retry(id string) error {
	if d := m.drive(); d != nil {
		return d.retry(id)
	}
	return ErrClosed
}

func (m *mounter) SaveTo(id, file string) error {
	if d := m.drive(); d != nil {
		return d.saveTo(id, file)
	}
	return ErrClosed
}

func (m *mounter) Discard(id string) error {
	if d := m.drive(); d != nil {
		return d.throwAway(id)
	}
	return ErrClosed
}
