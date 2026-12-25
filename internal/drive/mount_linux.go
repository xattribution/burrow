package drive

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"burrow/internal/product"

	"github.com/hanwen/go-fuse/v2/fs"
	"github.com/hanwen/go-fuse/v2/fuse"
	"golang.org/x/sys/unix"
)

// Linux: a FUSE file system, mounted with the fusermount3 helper every desktop has,
// so Burrow needs no rights of its own.

// NewMounter returns this system's way to show a drive.
func NewMounter() Mounter { return &mounter{make: func() adapter { return &fuseAdapter{} }} }

type fuseAdapter struct {
	server *fuse.Server
	path   string
	off    atomic.Bool
}

func fusermount() string {
	for _, n := range []string{"fusermount3", "fusermount", "/bin/fusermount3", "/usr/bin/fusermount3"} {
		if p, err := exec.LookPath(n); err == nil {
			return p
		}
	}
	return ""
}

func (a *fuseAdapter) available() error {
	if _, err := os.Stat("/dev/fuse"); err != nil {
		return errors.New("this system has no FUSE, which the drive needs")
	}
	if fusermount() == "" {
		return errors.New("the drive needs the fuse3 package. Install it with your package manager, for example: sudo apt install fuse3")
	}
	f, err := os.OpenFile("/dev/fuse", os.O_RDWR, 0)
	if err != nil {
		return errors.New("this user isn't allowed to use FUSE, which the drive needs")
	}
	f.Close()
	return nil
}

func (a *fuseAdapter) hooks() hooks { return hooks{} }
func (a *fuseAdapter) flush()       {}

func (a *fuseAdapter) attach(ctx context.Context, d *Drive, path string, lost func(error)) error {
	clearStale(path)
	if err := os.MkdirAll(path, 0o700); err != nil {
		return fmt.Errorf("the folder for the drive can't be made: %w", err)
	}
	es, err := os.ReadDir(path)
	if err != nil {
		return fmt.Errorf("the folder for the drive can't be used: %w", err)
	}
	if len(es) > 0 {
		return fmt.Errorf("there are already files in %s. Move or rename that folder, then turn the drive on again", path)
	}
	second := time.Second
	var none time.Duration
	server, err := fs.Mount(path, &fuseNode{d: d}, &fs.Options{
		MountOptions: fuse.MountOptions{
			FsName: product.Name, Name: product.ID, DisableXAttrs: true, MaxWrite: 1 << 20, MaxReadAhead: 1 << 20, MaxBackground: 64,
			Options: []string{"nosuid", "nodev"},
		},
		// Names and sizes are answered from memory, so the kernel needn't hold on to
		// them: what changes on another device shows within a second.
		EntryTimeout: &second, AttrTimeout: &second, NegativeTimeout: &none,
		UID: uint32(os.Getuid()), GID: uint32(os.Getgid()),
	})
	if err != nil {
		_ = os.Remove(path)
		return fmt.Errorf("the drive can't be shown: %w", err)
	}
	a.server, a.path = server, path
	go func() {
		server.Wait()
		if !a.off.Load() {
			lost(nil)
		}
	}()
	addBookmarks(path)
	return nil
}

func (a *fuseAdapter) detach(ctx context.Context, keep bool) error {
	a.off.Store(true)
	removeBookmarks(a.path)
	err := a.server.Unmount()
	if err != nil && mountedAt(a.path) {
		// A program still has something open. Take the drive out of sight now; the
		// kernel lets go of it when that program does.
		if out, lerr := exec.CommandContext(ctx, fusermount(), "-uz", a.path).CombinedOutput(); lerr != nil && mountedAt(a.path) {
			a.off.Store(false)
			return fmt.Errorf("the drive can't be turned off: %s", strings.TrimSpace(string(out)))
		}
	}
	if err := os.Remove(a.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w: %v", errLeftBehind, err)
	}
	return nil
}

func mountedAt(path string) bool {
	b, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return false
	}
	// spaces and the like are written as octal in this file
	want := strings.NewReplacer(`\`, `\134`, " ", `\040`, "\t", `\011`, "\n", `\012`).Replace(path)
	for _, line := range strings.Split(string(b), "\n") {
		if f := strings.Fields(line); len(f) > 4 && f[4] == want && strings.Contains(line, " fuse."+product.ID+" ") {
			return true
		}
	}
	return false
}

// clearStale removes the mount a crash left behind. Every access to one fails with
// "transport endpoint is not connected" until then.
func clearStale(path string) {
	for i := 0; i < 5 && mountedAt(path); i++ {
		_ = exec.Command(fusermount(), "-uz", path).Run()
	}
}

// ---------- the file system ----------

type fuseNode struct {
	fs.Inode
	d    *Drive
	size atomic.Int64 // what the kernel was last told
}

type fuseFile struct{ f *File }

var _ = (interface {
	fs.NodeLookuper
	fs.NodeGetattrer
	fs.NodeSetattrer
	fs.NodeReaddirer
	fs.NodeOpener
	fs.NodeCreater
	fs.NodeMkdirer
	fs.NodeUnlinker
	fs.NodeRmdirer
	fs.NodeRenamer
	fs.NodeStatfser
	fs.NodeReader
	fs.NodeWriter
	fs.NodeReleaser
	fs.NodeFsyncer
})((*fuseNode)(nil))

func errno(err error) syscall.Errno {
	var no syscall.Errno
	switch {
	case err == nil:
		return 0
	case errors.Is(err, context.Canceled):
		return syscall.EINTR
	case errors.Is(err, ErrOffline):
		return syscall.EHOSTDOWN // "Host is down"
	case isAny(err, ErrTimeout, context.DeadlineExceeded):
		return syscall.ETIMEDOUT
	case errors.Is(err, ErrFixed):
		return syscall.EPERM
	case errors.Is(err, ErrReadOnly):
		return syscall.EROFS
	case errors.Is(err, ErrNotExist):
		return syscall.ENOENT
	case errors.Is(err, ErrExist):
		return syscall.EEXIST
	case isNoSpace(err):
		return syscall.ENOSPC
	case errors.Is(err, ErrNotDir):
		return syscall.ENOTDIR
	case errors.Is(err, ErrIsDir):
		return syscall.EISDIR
	case errors.Is(err, ErrNotEmpty):
		return syscall.ENOTEMPTY
	case errors.Is(err, ErrName):
		return syscall.EINVAL
	case errors.Is(err, ErrCrossDevice):
		return syscall.EXDEV
	case errors.Is(err, ErrChanged):
		return syscall.ESTALE
	case errors.As(err, &no):
		return no
	}
	return syscall.EIO
}

func (n *fuseNode) at() string { return n.Path(n.Root()) }

func (n *fuseNode) fill(i Info, a *fuse.Attr) {
	a.Owner = fuse.Owner{Uid: uint32(os.Getuid()), Gid: uint32(os.Getgid())}
	a.Mode = mode(i)
	a.Nlink = 1
	a.Size = uint64(i.Size)
	a.Blocks = (a.Size + 511) / 512
	a.Blksize = 128 << 10
	if i.Mtime > 0 {
		t := i.ModTime()
		a.SetTimes(&t, &t, &t)
	}
	n.size.Store(i.Size)
}

func mode(i Info) uint32 {
	m := uint32(syscall.S_IFREG | 0o600)
	if i.Dir {
		m = syscall.S_IFDIR | 0o700
	}
	if i.ReadOnly {
		m &^= 0o200
	}
	return m
}

func (n *fuseNode) child(ctx context.Context, i Info, out *fuse.EntryOut) *fs.Inode {
	m := mode(i) & syscall.S_IFMT
	ch := n.GetChild(i.Name) // the same file keeps its inode number
	if ch == nil || ch.Mode() != m {
		ch = n.NewInode(ctx, &fuseNode{d: n.d}, fs.StableAttr{Mode: m})
	}
	ch.Operations().(*fuseNode).fill(i, &out.Attr)
	return ch
}

func (n *fuseNode) Lookup(ctx context.Context, name string, out *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	i, err := n.d.stat(ctx, join(n.at(), name))
	if err != nil {
		return nil, errno(err)
	}
	i.Name = name
	return n.child(ctx, i, out), 0
}

func (n *fuseNode) Getattr(ctx context.Context, fh fs.FileHandle, out *fuse.AttrOut) syscall.Errno {
	p := n.at()
	if h, ok := fh.(*fuseFile); ok {
		i, err := n.d.stat(ctx, h.f.Path())
		if err != nil || i.Dir { // open, but no longer there under a name
			i = Info{Mtime: time.Now().UnixMilli()}
		}
		i.Size = h.f.Size()
		n.fill(i, &out.Attr)
		return 0
	}
	i, err := n.d.stat(ctx, p)
	if err != nil {
		return errno(err)
	}
	n.fill(i, &out.Attr)
	return 0
}

func (n *fuseNode) Setattr(ctx context.Context, fh fs.FileHandle, in *fuse.SetAttrIn, out *fuse.AttrOut) syscall.Errno {
	h, _ := fh.(*fuseFile)
	if size, ok := in.GetSize(); ok {
		var err error
		if h != nil {
			err = h.f.Truncate(ctx, int64(size))
		} else {
			err = n.d.truncate(ctx, n.at(), int64(size))
		}
		if err != nil {
			return errno(err)
		}
	}
	if t, ok := in.GetMTime(); ok {
		p := n.at()
		if h != nil {
			p = h.f.Path()
		}
		n.d.setTime(p, t)
	}
	// Owners and permission bits mean nothing on another device; saying so would only
	// make cp -p and archivers fail.
	return n.Getattr(ctx, fh, out)
}

func (n *fuseNode) Readdir(ctx context.Context) (fs.DirStream, syscall.Errno) {
	list, err := n.d.list(ctx, n.at())
	if err != nil {
		return nil, errno(err)
	}
	es := make([]fuse.DirEntry, len(list))
	for k, i := range list {
		es[k] = fuse.DirEntry{Name: i.Name, Mode: mode(i)}
	}
	return fs.NewListDirStream(es), 0
}

func (n *fuseNode) Open(ctx context.Context, flags uint32) (fs.FileHandle, uint32, syscall.Errno) {
	f, err := n.d.open(ctx, n.at(), int(flags)&^(os.O_CREATE|os.O_EXCL))
	if err != nil {
		return nil, 0, errno(err)
	}
	var ff uint32
	if f.Size() != n.size.Load() {
		ff = fuse.FOPEN_DIRECT_IO // the kernel would cut the file at the old size
	}
	return &fuseFile{f}, ff, 0
}

func (n *fuseNode) Create(ctx context.Context, name string, flags uint32, _ uint32, out *fuse.EntryOut) (*fs.Inode, fs.FileHandle, uint32, syscall.Errno) {
	ctx = toTheEnd(ctx)
	f, err := n.d.open(ctx, join(n.at(), name), int(flags)|os.O_CREATE)
	if err != nil {
		return nil, nil, 0, errno(err)
	}
	i := Info{Name: name, Size: f.Size(), Mtime: time.Now().UnixMilli()}
	return n.child(ctx, i, out), &fuseFile{f}, 0, 0
}

// toTheEnd is for what changes something. A signal to the program that asks cancels ctx, and
// Go programs get one every few milliseconds. They ask again then, and would hear that the
// folder they are making exists already, or that the file they are deleting doesn't.
func toTheEnd(ctx context.Context) context.Context { return context.WithoutCancel(ctx) }

func (n *fuseNode) Mkdir(ctx context.Context, name string, _ uint32, out *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	ctx = toTheEnd(ctx)
	p := join(n.at(), name)
	if err := n.d.mkdir(ctx, p); err != nil {
		return nil, errno(err)
	}
	i, err := n.d.stat(ctx, p)
	if err != nil {
		return nil, errno(err)
	}
	return n.child(ctx, i, out), 0
}

func (n *fuseNode) Unlink(ctx context.Context, name string) syscall.Errno {
	return errno(n.d.remove(toTheEnd(ctx), join(n.at(), name), false))
}

func (n *fuseNode) Rmdir(ctx context.Context, name string) syscall.Errno {
	return errno(n.d.remove(toTheEnd(ctx), join(n.at(), name), true))
}

func (n *fuseNode) Rename(ctx context.Context, name string, parent fs.InodeEmbedder, newName string, flags uint32) syscall.Errno {
	if flags&^unix.RENAME_NOREPLACE != 0 {
		return syscall.EINVAL
	}
	to := join(parent.EmbeddedInode().Path(n.Root()), newName)
	return errno(n.d.rename(toTheEnd(ctx), join(n.at(), name), to, flags&unix.RENAME_NOREPLACE != 0))
}

// Statfs gives the space of this computer's disk: what is written here passes
// through the outbox first, so that is what a copy has to fit in.
func (n *fuseNode) Statfs(ctx context.Context, out *fuse.StatfsOut) syscall.Errno {
	var st unix.Statfs_t
	if err := unix.Statfs(n.d.opt.Dir, &st); err != nil {
		return errno(err)
	}
	out.Blocks, out.Bfree, out.Bavail = st.Blocks, st.Bfree, st.Bavail
	out.Bsize, out.Frsize = uint32(st.Bsize), uint32(st.Frsize)
	out.Files, out.Ffree, out.NameLen = st.Files, st.Ffree, 255
	return 0
}

func (n *fuseNode) Read(ctx context.Context, fh fs.FileHandle, dest []byte, off int64) (fuse.ReadResult, syscall.Errno) {
	h, ok := fh.(*fuseFile)
	if !ok {
		return nil, syscall.EBADF
	}
	k, err := h.f.ReadAt(ctx, dest, off)
	if k == 0 && err != nil && !isEOF(err) {
		return nil, errno(err)
	}
	if k > 0 && err != nil && !isEOF(err) {
		return nil, errno(err) // a short read would look like the end of the file
	}
	return fuse.ReadResultData(dest[:k]), 0
}

func (n *fuseNode) Write(ctx context.Context, fh fs.FileHandle, data []byte, off int64) (uint32, syscall.Errno) {
	h, ok := fh.(*fuseFile)
	if !ok {
		return 0, syscall.EBADF
	}
	k, err := h.f.WriteAt(ctx, data, off)
	if err != nil {
		return uint32(k), errno(err)
	}
	n.size.Store(h.f.Size())
	return uint32(k), 0
}

func (n *fuseNode) Fsync(ctx context.Context, fh fs.FileHandle, _ uint32) syscall.Errno {
	if h, ok := fh.(*fuseFile); ok {
		return errno(h.f.Sync())
	}
	return 0
}

func (n *fuseNode) Release(ctx context.Context, fh fs.FileHandle) syscall.Errno {
	if h, ok := fh.(*fuseFile); ok {
		return errno(h.f.Close())
	}
	return 0
}
