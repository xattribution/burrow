package send

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"burrow/internal/receive"
)

// item is one file to send.
type item struct {
	receive.File
	src     string
	changes int // how often it was found changed
	touches int // or only touched: its size and time are the same
}

// at is what tells one item of a transfer from another.
func (it item) at() string { return it.Path + "\x00" + it.src }

// Failure is a file that couldn't be sent, and why.
type Failure struct {
	Path string `json:"path"`
	Why  string `json:"why"`
}

// left out without a word: the system makes these by itself
var junk = map[string]bool{".ds_store": true, "thumbs.db": true, "desktop.ini": true, "$recycle.bin": true, "system volume information": true, ".trashes": true, ".spotlight-v100": true, ".fseventsd": true}

// scan lists the files at paths, folders with everything in them. Each keeps its name
// and, below a folder that was picked, its place in it.
func scan(ctx context.Context, paths []string, found func(item), failed func(Failure), empty func(string)) error {
	seen := map[string]string{} // files of the same name, picked in different places, and where each was
	add := func(rel, src string, fi fs.FileInfo) {
		f := receive.File{Path: rel, Size: fi.Size(), Mtime: fi.ModTime().UnixMilli()}
		if len(paths) > 1 {
			ext := path.Ext(rel)
			for n := 2; ; n++ {
				was, taken := seen[f.Path]
				if taken && was == src { // picked twice
					return
				}
				if !taken {
					break
				}
				f.Path = fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(rel, ext), n, ext)
			}
			seen[f.Path] = src
		}
		found(item{File: f, src: src})
	}
	for _, p := range paths {
		p, err := filepath.Abs(p)
		if err != nil {
			return err
		}
		if real, err := filepath.EvalSymlinks(p); err == nil {
			p = real
		}
		fi, err := os.Stat(p)
		if err != nil {
			failed(Failure{p, reason(err)})
			continue
		}
		top := filepath.Base(p)
		if vol := filepath.VolumeName(p); top == string(filepath.Separator) { // a whole drive
			top = "Drive " + strings.Trim(vol, `:\`)
		}
		if !fi.IsDir() {
			if fi.Mode().IsRegular() {
				add(top, p, fi)
			} else {
				failed(Failure{p, "it isn't a file"})
			}
			continue
		}
		full := map[string]bool{} // folders with something in them
		var dirs []string
		err = filepath.WalkDir(p, func(at string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if at != p && junk[strings.ToLower(d.Name())] {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			var fi fs.FileInfo
			if err == nil && !d.IsDir() {
				fi, err = d.Info()
			}
			if err != nil {
				failed(Failure{at, reason(err)})
				if d != nil && d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				dirs = append(dirs, at)
				full[filepath.Dir(at)] = true
				return nil
			}
			full[filepath.Dir(at)] = true
			if !fi.Mode().IsRegular() {
				failed(Failure{at, "it only points somewhere else"})
				return nil
			}
			rel, err := filepath.Rel(p, at)
			if err != nil {
				return err
			}
			add(top+"/"+filepath.ToSlash(rel), at, fi)
			return nil
		})
		if err != nil {
			return err
		}
		for _, d := range dirs {
			if rel, err := filepath.Rel(p, d); err == nil && !full[d] {
				empty(strings.TrimSuffix(top+"/"+filepath.ToSlash(rel), "/."))
			}
		}
	}
	return nil
}

func reason(err error) string {
	switch {
	case os.IsNotExist(err):
		return "it isn't there"
	case os.IsPermission(err):
		return "you aren't allowed to read it"
	}
	return "it can't be read"
}
