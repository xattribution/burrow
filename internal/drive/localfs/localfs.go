// Package localfs is a drive.FS over a folder of this computer, for trying the
// drive without a second device and for its tests. The folder's own folders act as
// devices, and theirs as shared folders.
package localfs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"burrow/internal/drive"

	"github.com/fsnotify/fsnotify"
)

// Trash is where removed and replaced files go, at the top of the folder.
const Trash = ".burrow-trash"

// FS serves a folder.
type FS struct {
	dir  string
	root *os.Root

	mu   sync.Mutex
	hook Hook
	off  map[string]time.Time // offline devices, and since when
	subs map[chan string]struct{}
	n    int
}

// A Hook runs before every call: tests use one to make a device slow, silent or
// full. A non-nil error is the call's answer.
type Hook func(ctx context.Context, op, path string, off int64) error

// Before sets the hook, or removes it with nil.
func (f *FS) Before(h Hook) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hook = h
}

// New serves dir.
func New(dir string) (*FS, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	if err := root.Mkdir(Trash, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, err
	}
	return &FS{dir: dir, root: root, off: map[string]time.Time{}, subs: map[chan string]struct{}{}}, nil
}

func (f *FS) Close() error { return f.root.Close() }

// SetOnline makes a device reachable or not.
func (f *FS) SetOnline(device string, on bool) {
	f.mu.Lock()
	if on {
		delete(f.off, device)
	} else {
		f.off[device] = time.Now()
	}
	f.mu.Unlock()
	f.Changed(device)
}

// Changed announces that a folder's content changed.
func (f *FS) Changed(p string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for ch := range f.subs {
		select {
		case ch <- p:
		default: // a listener this far behind refreshes by itself
		}
	}
}

func (f *FS) before(ctx context.Context, op, p string, off int64) error {
	if ok, _ := f.Online(p); !ok {
		return drive.ErrOffline
	}
	for _, part := range strings.Split(p, "/") {
		if part == Trash || part == ".." {
			return drive.ErrNotExist
		}
	}
	f.mu.Lock()
	h := f.hook
	f.mu.Unlock()
	if h != nil {
		return h(ctx, op, p, off)
	}
	return nil
}

func answer(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, fs.ErrNotExist):
		return drive.ErrNotExist
	case errors.Is(err, fs.ErrExist):
		return drive.ErrExist
	case errors.Is(err, fs.ErrPermission):
		return drive.ErrReadOnly
	case strings.Contains(err.Error(), "no space left"):
		return drive.ErrNoSpace
	}
	return err
}

func local(p string) string {
	if p == "" {
		return "."
	}
	return filepath.FromSlash(p)
}

func info(fi fs.FileInfo) drive.Info {
	i := drive.Info{Name: fi.Name(), Dir: fi.IsDir(), Mtime: fi.ModTime().UnixMilli(), ReadOnly: fi.Mode().Perm()&0o200 == 0}
	if !i.Dir {
		i.Size = fi.Size()
	}
	return i
}

func (f *FS) List(ctx context.Context, p string) ([]drive.Info, error) {
	if err := f.before(ctx, "list", p, 0); err != nil && p != "" {
		return nil, err
	}
	d, err := f.root.Open(local(p))
	if err != nil {
		return nil, answer(err)
	}
	defer d.Close()
	es, err := d.ReadDir(-1)
	if err != nil {
		return nil, answer(err)
	}
	out := []drive.Info{}
	for _, e := range es {
		fi, err := e.Info()
		if err != nil || !(fi.IsDir() || fi.Mode().IsRegular()) || strings.HasPrefix(e.Name(), ".burrow-") || strings.Count(p, "/") < 1 && !fi.IsDir() {
			continue
		}
		out = append(out, info(fi))
	}
	return out, nil
}

func (f *FS) Stat(ctx context.Context, p string) (drive.Info, error) {
	if err := f.before(ctx, "stat", p, 0); err != nil {
		return drive.Info{}, err
	}
	fi, err := f.root.Stat(local(p))
	if err != nil {
		return drive.Info{}, answer(err)
	}
	return info(fi), nil
}

func (f *FS) ReadAt(ctx context.Context, p string, v drive.Version, b []byte, off int64) (int, error) {
	if err := f.before(ctx, "read", p, off); err != nil {
		return 0, err
	}
	file, err := f.root.Open(local(p))
	if err != nil {
		return 0, answer(err)
	}
	defer file.Close()
	fi, err := file.Stat()
	if err != nil {
		return 0, answer(err)
	}
	if info(fi).Version() != v {
		return 0, drive.ErrChanged
	}
	return file.ReadAt(b, off)
}

func (f *FS) trashName(p string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.n++
	return filepath.Join(Trash, fmt.Sprintf("%d-%d-%s", time.Now().UnixMilli(), f.n, path.Base(p)))
}

func (f *FS) store(ctx context.Context, p string, r io.Reader, size int64, mtime time.Time, commit func(tmp string) error) (drive.Info, error) {
	dir := path.Dir(p)
	if fi, err := f.root.Stat(local(dir)); err != nil {
		return drive.Info{}, answer(err)
	} else if !fi.IsDir() {
		return drive.Info{}, drive.ErrNotDir
	}
	f.mu.Lock()
	f.n++
	tmp := local(dir + fmt.Sprintf("/.burrow-part-%d-%d", os.Getpid(), f.n))
	f.mu.Unlock()
	w, err := f.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return drive.Info{}, answer(err)
	}
	n, err := io.Copy(w, r)
	if err == nil && n != size {
		err = io.ErrUnexpectedEOF
	}
	if cerr := w.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = f.root.Chtimes(tmp, mtime, mtime)
	}
	if err == nil {
		err = commit(tmp)
	}
	if err != nil {
		_ = f.root.Remove(tmp)
		return drive.Info{}, answer(err)
	}
	f.Changed(dir)
	fi, err := f.root.Stat(local(p))
	if err != nil {
		return drive.Info{}, answer(err)
	}
	return info(fi), nil
}

func (f *FS) Create(ctx context.Context, p string, r io.Reader, size int64, mtime time.Time) (drive.Info, error) {
	if err := f.before(ctx, "create", p, 0); err != nil {
		return drive.Info{}, err
	}
	if _, err := f.root.Lstat(local(p)); err == nil {
		return drive.Info{}, drive.ErrExist
	}
	return f.store(ctx, p, r, size, mtime, func(tmp string) error {
		if _, err := f.root.Lstat(local(p)); err == nil {
			return drive.ErrExist
		}
		return f.root.Rename(tmp, local(p))
	})
}

func (f *FS) Replace(ctx context.Context, p string, r io.Reader, size int64, mtime time.Time, expect drive.Version) (drive.Info, error) {
	if err := f.before(ctx, "replace", p, 0); err != nil {
		return drive.Info{}, err
	}
	check := func() error {
		fi, err := f.root.Stat(local(p))
		if err != nil {
			return err
		}
		if fi.IsDir() || info(fi).Version() != expect {
			return drive.ErrChanged
		}
		return nil
	}
	if err := check(); err != nil {
		return drive.Info{}, answer(err)
	}
	return f.store(ctx, p, r, size, mtime, func(tmp string) error {
		if err := check(); err != nil {
			return err
		}
		if err := f.root.Rename(local(p), f.trashName(p)); err != nil {
			return err
		}
		return f.root.Rename(tmp, local(p))
	})
}

func (f *FS) Mkdir(ctx context.Context, p string) (drive.Info, error) {
	if err := f.before(ctx, "mkdir", p, 0); err != nil {
		return drive.Info{}, err
	}
	if err := f.root.Mkdir(local(p), 0o700); err != nil {
		return drive.Info{}, answer(err)
	}
	f.Changed(path.Dir(p))
	fi, err := f.root.Stat(local(p))
	if err != nil {
		return drive.Info{}, answer(err)
	}
	return info(fi), nil
}

func (f *FS) Rename(ctx context.Context, from, to string) error {
	if err := f.before(ctx, "rename", from, 0); err != nil {
		return err
	}
	if b, err := f.root.Lstat(local(to)); err == nil {
		if a, err := f.root.Lstat(local(from)); err != nil || !os.SameFile(a, b) { // "a" to "A" on a disk that ignores case
			return drive.ErrExist
		}
	}
	if err := f.root.Rename(local(from), local(to)); err != nil {
		return answer(err)
	}
	f.Changed(path.Dir(from))
	f.Changed(path.Dir(to))
	return nil
}

func (f *FS) Remove(ctx context.Context, p string) error {
	if err := f.before(ctx, "remove", p, 0); err != nil {
		return err
	}
	if err := f.root.Rename(local(p), f.trashName(p)); err != nil {
		return answer(err)
	}
	f.Changed(path.Dir(p))
	return nil
}

func (f *FS) Online(p string) (bool, time.Time) {
	device, _, _ := strings.Cut(p, "/")
	f.mu.Lock()
	defer f.mu.Unlock()
	since, off := f.off[device]
	if !off {
		return true, time.Now()
	}
	return false, since
}

func (f *FS) Changes(ctx context.Context) <-chan string {
	ch := make(chan string, 256)
	f.mu.Lock()
	f.subs[ch] = struct{}{}
	f.mu.Unlock()
	go func() {
		<-ctx.Done()
		f.mu.Lock()
		delete(f.subs, ch)
		f.mu.Unlock()
	}()
	return ch
}

// Watch announces changes other programs make in the folder, until ctx ends.
func (f *FS) Watch(ctx context.Context) error {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	add := func(dir string) {
		_ = filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
			if err == nil && e.IsDir() {
				if e.Name() == Trash {
					return fs.SkipDir
				}
				_ = w.Add(p)
			}
			return nil
		})
	}
	add(f.dir)
	go func() {
		defer w.Close()
		for {
			select {
			case <-ctx.Done():
				return
			case _, ok := <-w.Errors:
				if !ok {
					return
				}
			case e, ok := <-w.Events:
				if !ok {
					return
				}
				if strings.HasPrefix(filepath.Base(e.Name), ".burrow-") {
					continue
				}
				if fi, err := os.Lstat(e.Name); err == nil && fi.IsDir() && e.Has(fsnotify.Create) {
					add(e.Name)
				}
				if rel, err := filepath.Rel(f.dir, filepath.Dir(e.Name)); err == nil {
					if rel = filepath.ToSlash(rel); rel == "." {
						rel = ""
					}
					f.Changed(rel)
				}
			}
		}
	}()
	return nil
}
