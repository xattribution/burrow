//go:build !linux

package main

import (
	"os"
	"path/filepath"
	"strings"
)

// openBeneath opens rel inside base. os.Root keeps the path inside; then every
// component is checked not to be a link, and the open file to be the one checked.
func openBeneath(base, rel, _ string) (*os.File, error) {
	root, err := os.OpenRoot(base)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if fi, err := root.Lstat(rel); err != nil {
		return nil, err
	} else if !fi.Mode().IsRegular() { // opening a pipe would wait for a writer
		return nil, errNotAllowed
	}
	f, err := root.Open(rel)
	if err != nil {
		return nil, err
	}
	p := ""
	var last os.FileInfo
	for _, seg := range strings.Split(filepath.Clean(rel), string(os.PathSeparator)) {
		p = filepath.Join(p, seg)
		if last, err = root.Lstat(p); err != nil || last.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
			f.Close()
			return nil, errNotAllowed
		}
	}
	if fi, err := f.Stat(); err != nil || !os.SameFile(fi, last) {
		f.Close()
		return nil, errNotAllowed
	}
	return f, nil
}
