//go:build darwin || drivenfs

package drive

// ServeNFS runs the NFS server over a drive without mounting it.
func ServeNFS(f FS, opt Options) (d *Drive, port int, export string, close func(open bool), stop func(), err error) {
	s := newNFS()
	d, err = newDrive(f, opt, hooks{changed: s.changed})
	if err != nil {
		return nil, 0, "", nil, nil, err
	}
	if err = s.start(d); err != nil {
		d.close()
		return nil, 0, "", nil, nil, err
	}
	d.start()
	s.open.Store(true)
	return d, s.port, s.export, func(open bool) { s.open.Store(open) }, func() { s.stop(); d.close() }, nil
}
