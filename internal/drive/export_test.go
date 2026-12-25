package drive

import (
	"context"
	"path/filepath"
	"time"
)

// What the tests, which live outside the package because localfs imports it, need
// from inside.

func NewDrive(f FS, opt Options) (*Drive, error) {
	d, err := newDrive(f, opt, hooks{})
	if err == nil {
		d.start()
	}
	return d, err
}

func (d *Drive) CloseNow()                                              { d.close() }
func (d *Drive) Stat(c context.Context, p string) (Info, error)         { return d.stat(c, p) }
func (d *Drive) List(c context.Context, p string) ([]Info, error)       { return d.list(c, p) }
func (d *Drive) Mkdir(c context.Context, p string) error                { return d.mkdir(c, p) }
func (d *Drive) Remove(c context.Context, p string, dir bool) error     { return d.remove(c, p, dir) }
func (d *Drive) Rename(c context.Context, a, b string) error            { return d.rename(c, a, b, false) }
func (d *Drive) Open(c context.Context, p string, f int) (*File, error) { return d.open(c, p, f) }
func (d *Drive) SetTime(p string, t time.Time)                          { d.setTime(p, t) }
func (d *Drive) Outgoing() []Outgoing                                   { return d.outgoing() }
func (d *Drive) Retry(id string) error                                  { return d.retry(id) }
func (d *Drive) SaveTo(id, f string) error                              { return d.saveTo(id, f) }
func (d *Drive) Drain(c context.Context)                                { d.drain(c) }
func (d *Drive) SendFile(p, src string, base *Version) error {
	return d.sendFile(p, src, func() *Version { return base })
}

// Holds says whether p is in what is known of its folder, without asking anyone.
func (d *Drive) Holds(p string) bool {
	dir, name := split(p)
	d.mu.Lock()
	defer d.mu.Unlock()
	l := d.known(dir)
	if l == nil {
		return false
	}
	_, ok := l.entries[name]
	return ok
}

// BlocksOnDisk counts blocks in the cache.
func BlocksOnDisk(dir string) int {
	m, _ := filepath.Glob(filepath.Join(dir, "blocks", "*", "*", "*"))
	return len(m)
}

var FromName = fromName
