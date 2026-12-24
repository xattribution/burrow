//go:build darwin || drivenfs

package drive

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	iofs "io/fs"
	"net"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/go-git/go-billy/v5"
	nfs "github.com/willscott/go-nfs"
	nfsfile "github.com/willscott/go-nfs/file"
	"golang.org/x/sys/unix"
	"golang.org/x/text/unicode/norm"
)

// The drive as an NFSv3 server on this computer's loopback address: macOS can mount
// that without a kernel extension and without an administrator. The tag drivenfs
// builds it elsewhere, for the tests.
//
// Why NFS and not WebDAV, the other thing macOS mounts by itself: its WebDAV client
// copies a whole file to its own cache before a program can read the end of it, so
// films don't seek and a large file is stored twice. NFS reads just the part a
// program asks for.
//
// NFS has no login. What keeps other users of the computer out: the server listens
// on 127.0.0.1 only, the export has an unguessable name, it can only be mounted
// while we mount it ourselves (the name shows in the list of mounts afterwards), and
// every file handle carries a second secret that never shows anywhere.

type nfsServer struct {
	d       *Drive
	server  *nfs.Server
	port    int
	export  string // "/" and 32 hex digits
	open    atomic.Bool
	secret  [16]byte
	stopped chan struct{}

	mu        sync.Mutex
	ids       map[string]uint64
	paths     map[uint64]string
	lastID    uint64
	stamps    map[string]time.Time // when a folder last changed, for the client's cache
	listings  map[uint64][]iofs.FileInfo
	order     []uint64
	readers   map[string]*nfsSession
	writers   map[string]*nfsSession
	usedPaths keyLock
}

// nfsSession stands in for the open file NFSv3 doesn't have: a file counts as open
// until it wasn't used for a moment.
type nfsSession struct {
	f    *File
	used time.Time
	busy int
}

const (
	readerIdle = 5 * time.Second
	writerIdle = 2 * time.Second
)

type quietLogger struct{ nfs.Logger }

func (quietLogger) Errorf(string, ...any) {}
func (quietLogger) Error(...any)          {}
func (quietLogger) Warnf(string, ...any)  {}
func (quietLogger) Warn(...any)           {}
func (quietLogger) Infof(string, ...any)  {}
func (quietLogger) Info(...any)           {}

func newNFS() *nfsServer {
	s := &nfsServer{
		ids: map[string]uint64{"": 1}, paths: map[uint64]string{1: ""}, lastID: 1, stamps: map[string]time.Time{},
		listings: map[uint64][]iofs.FileInfo{}, readers: map[string]*nfsSession{}, writers: map[string]*nfsSession{}, stopped: make(chan struct{}),
	}
	_, _ = rand.Read(s.secret[:])
	var name [16]byte
	_, _ = rand.Read(name[:])
	s.export = "/" + hex.EncodeToString(name[:])
	return s
}

func (s *nfsServer) start(d *Drive) error {
	nfs.SetLogger(quietLogger{nfs.Log}) // it writes file names to stderr
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	s.d = d
	s.port = l.Addr().(*net.TCPAddr).Port
	s.server = &nfs.Server{Handler: s, ConcurrentHandlers: 64, EnabledNFSVersions: []uint32{3}, Context: d.ctx}
	go func() { _ = s.server.Serve(l) }()
	go func() {
		t := time.NewTicker(500 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-s.stopped:
				return
			case <-t.C:
				s.sweep(false)
			}
		}
	}()
	return nil
}

func (s *nfsServer) stop() {
	select {
	case <-s.stopped:
		return
	default:
	}
	close(s.stopped)
	_ = s.server.Close()
	s.sweep(true)
}

// sweep closes the files nobody used for a while.
func (s *nfsServer) sweep(all bool) {
	var old []*File
	s.mu.Lock()
	for _, m := range []struct {
		of   map[string]*nfsSession
		idle time.Duration
	}{{s.readers, readerIdle}, {s.writers, writerIdle}} {
		for p, x := range m.of {
			if x.busy == 0 && (all || time.Since(x.used) > m.idle) {
				old = append(old, x.f)
				delete(m.of, p)
			}
		}
	}
	s.mu.Unlock()
	for _, f := range old {
		_ = f.Close()
	}
}

// letGo closes what is open at p or below, before it moves or goes.
func (s *nfsServer) letGo(p string) {
	var old []*File
	s.mu.Lock()
	for _, m := range []map[string]*nfsSession{s.readers, s.writers} {
		for q, x := range m {
			if under(q, p) {
				delete(m, q)
				if x.busy == 0 { // else its last user closes it
					old = append(old, x.f)
				}
			}
		}
	}
	s.mu.Unlock()
	for _, f := range old {
		_ = f.Close()
	}
}

// use runs f with the open file at p.
func (s *nfsServer) use(ctx context.Context, p string, flag int, f func(*File) error) error {
	write := flag&(os.O_WRONLY|os.O_RDWR) != 0
	m := s.readers
	if write {
		m = s.writers
	}
	unlock := s.usedPaths.lock(p)
	s.mu.Lock()
	x := m[p]
	s.mu.Unlock()
	if x != nil && (flag&(os.O_TRUNC|os.O_EXCL) != 0 || !write && s.outdated(ctx, p, x.f)) {
		s.mu.Lock()
		delete(m, p)
		idle := x.busy == 0 // else its last user closes it
		s.mu.Unlock()
		if idle {
			_ = x.f.Close()
		}
		x = nil
	}
	if x == nil {
		file, err := s.d.open(ctx, p, flag)
		if err != nil {
			unlock()
			return err
		}
		x = &nfsSession{f: file}
		s.mu.Lock()
		m[p] = x
		s.mu.Unlock()
	}
	s.mu.Lock()
	x.busy++
	s.mu.Unlock()
	unlock()
	err := f(x.f)
	s.mu.Lock()
	x.busy--
	x.used = time.Now()
	orphan := x.busy == 0 && m[p] != x
	s.mu.Unlock()
	if orphan {
		_ = x.f.Close()
	}
	return err
}

func (s *nfsServer) outdated(ctx context.Context, p string, f *File) bool {
	i, err := s.d.stat(ctx, p)
	if err != nil || f.junk != nil {
		return false
	}
	f.d.mu.Lock()
	pending := f.current() != nil
	f.d.mu.Unlock()
	f.mu.Lock()
	defer f.mu.Unlock()
	return !pending && f.ver != i.Version()
}

// changed is the drive's hook. The client looks at a folder's time to see whether
// its cached names still hold.
func (s *nfsServer) changed(dir string) {
	s.mu.Lock()
	s.stamps[dir] = time.Now()
	s.mu.Unlock()
}

// real finds the name as its device spells it: macOS may write "é" as one character
// or as two, and a device keeps whichever it was given.
func (s *nfsServer) real(ctx context.Context, p string) string {
	if p == "" || junkPath(p) {
		return p
	}
	if _, err := s.d.stat(ctx, p); !errors.Is(err, ErrNotExist) {
		return p
	}
	if isASCII(p) {
		return p
	}
	dir, name := split(p)
	dir = s.real(ctx, dir)
	if l, err := s.d.list(ctx, dir); err == nil {
		want := norm.NFC.String(name)
		for _, i := range l {
			if norm.NFC.String(i.Name) == want {
				return join(dir, i.Name)
			}
		}
	}
	return join(dir, name)
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// ---------- nfs.Handler ----------

func (s *nfsServer) Mount(_ context.Context, _ net.Conn, r nfs.MountRequest) (nfs.MountStatus, billy.Filesystem, []nfs.AuthFlavor) {
	if !s.open.Load() || subtle.ConstantTimeCompare(r.Dirpath, []byte(s.export)) != 1 {
		return nfs.MountStatusErrAcces, nil, nil
	}
	return nfs.MountStatusOk, (*nfsFS)(s), []nfs.AuthFlavor{nfs.AuthFlavorUnix, nfs.AuthFlavorNull}
}

func (s *nfsServer) Change(billy.Filesystem) billy.Change { return (*nfsFS)(s) }

func (s *nfsServer) FSStat(_ context.Context, _ billy.Filesystem, out *nfs.FSStat) error {
	var st unix.Statfs_t
	if err := unix.Statfs(s.d.opt.Dir, &st); err != nil {
		return err
	}
	b := uint64(st.Bsize)
	out.TotalSize, out.FreeSize, out.AvailableSize = st.Blocks*b, st.Bfree*b, uint64(st.Bavail)*b
	out.TotalFiles, out.FreeFiles, out.AvailableFiles = st.Files, uint64(st.Ffree), uint64(st.Ffree)
	return nil
}

func (s *nfsServer) id(p string) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	id, ok := s.ids[p]
	if !ok {
		s.lastID++
		id = s.lastID
		s.ids[p], s.paths[id] = id, p
	}
	return id
}

// moved keeps the handles of what was renamed.
func (s *nfsServer) moved(from, to string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := map[string]uint64{}
	for p, id := range s.ids {
		if under(p, from) {
			next[to+p[len(from):]] = id
			delete(s.ids, p)
		}
	}
	for p, id := range next {
		if old, ok := s.ids[p]; ok {
			delete(s.paths, old)
		}
		s.ids[p], s.paths[id] = id, p
	}
}

func (s *nfsServer) ToHandle(_ billy.Filesystem, parts []string) []byte {
	return binary.BigEndian.AppendUint64(append([]byte(nil), s.secret[:]...), s.id(strings.Join(parts, "/")))
}

func (s *nfsServer) FromHandle(h []byte) (billy.Filesystem, []string, error) {
	stale := &nfs.NFSStatusError{NFSStatus: nfs.NFSStatusStale}
	if len(h) != 24 || subtle.ConstantTimeCompare(h[:16], s.secret[:]) != 1 {
		return nil, nil, stale
	}
	s.mu.Lock()
	p, ok := s.paths[binary.BigEndian.Uint64(h[16:])]
	s.mu.Unlock()
	if !ok {
		return nil, nil, stale
	}
	if p == "" {
		return (*nfsFS)(s), []string{}, nil
	}
	return (*nfsFS)(s), strings.Split(p, "/"), nil
}

// InvalidateHandle has nothing to do: moved and the paths themselves take care.
func (s *nfsServer) InvalidateHandle(billy.Filesystem, []byte) error { return nil }
func (s *nfsServer) HandleLimit() int                                { return 1 << 20 }

// VerifierFor keeps a listing, so one that comes in several parts is one state.
func (s *nfsServer) VerifierFor(_ string, list []iofs.FileInfo) uint64 {
	var b [8]byte
	_, _ = rand.Read(b[:])
	v := binary.BigEndian.Uint64(b[:]) | 1
	s.mu.Lock()
	defer s.mu.Unlock()
	s.listings[v] = list
	if s.order = append(s.order, v); len(s.order) > 64 {
		delete(s.listings, s.order[0])
		s.order = s.order[1:]
	}
	return v
}

func (s *nfsServer) DataForVerifier(_ string, v uint64) []iofs.FileInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.listings[v]
}

// ---------- billy.Filesystem ----------

type nfsFS nfsServer

func (n *nfsFS) s() *nfsServer { return (*nfsServer)(n) }

// limit bounds one request: the client gives up on a server that is silent for long.
func (n *nfsFS) limit() (context.Context, context.CancelFunc) {
	return context.WithTimeout(n.d.ctx, 25*time.Second)
}

// nfsErr is err as the os package's helpers, which go-nfs uses, understand it.
func nfsErr(op, p string, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ErrNotExist):
		err = os.ErrNotExist
	case errors.Is(err, iofs.ErrPermission):
		err = os.ErrPermission
	case errors.Is(err, iofs.ErrExist):
		err = os.ErrExist
	case isNoSpace(err):
		err = syscall.ENOSPC
	case errors.Is(err, io.EOF):
		return io.EOF
	}
	return &os.PathError{Op: op, Path: p, Err: err}
}

type nfsInfo struct {
	i  Info
	at time.Time
	id uint64
}

func (i nfsInfo) Name() string { return i.i.Name }
func (i nfsInfo) Size() int64 {
	if i.i.Dir {
		return 4096
	}
	return i.i.Size
}
func (i nfsInfo) Mode() os.FileMode {
	m := os.FileMode(0o600)
	if i.i.Dir {
		m = os.ModeDir | 0o700
	}
	if i.i.ReadOnly {
		m &^= 0o200
	}
	return m
}
func (i nfsInfo) ModTime() time.Time { return i.at }
func (i nfsInfo) IsDir() bool        { return i.i.Dir }
func (i nfsInfo) Sys() any {
	n := uint32(1)
	if i.i.Dir {
		n = 2
	}
	return &nfsfile.FileInfo{Nlink: n, UID: uint32(os.Getuid()), GID: uint32(os.Getgid()), Fileid: i.id}
}

func (n *nfsFS) info(p string, i Info) os.FileInfo {
	at := i.ModTime()
	if i.Dir {
		n.mu.Lock()
		if t := n.stamps[p]; t.After(at) {
			at = t
		}
		n.mu.Unlock()
	}
	return nfsInfo{i, at, n.s().id(p)}
}

func (n *nfsFS) Join(parts ...string) string { return strings.Join(parts, "/") }

func (n *nfsFS) Stat(p string) (os.FileInfo, error) {
	ctx, cancel := n.limit()
	defer cancel()
	p = n.s().real(ctx, p)
	i, err := n.d.stat(ctx, p)
	if err != nil {
		return nil, nfsErr("stat", p, err)
	}
	return n.info(p, i), nil
}

func (n *nfsFS) Lstat(p string) (os.FileInfo, error) { return n.Stat(p) }

func (n *nfsFS) ReadDir(p string) ([]os.FileInfo, error) {
	ctx, cancel := n.limit()
	defer cancel()
	p = n.s().real(ctx, p)
	l, err := n.d.list(ctx, p)
	if err != nil {
		return nil, nfsErr("readdir", p, err)
	}
	out := make([]os.FileInfo, len(l))
	for k, i := range l {
		out[k] = n.info(join(p, i.Name), i)
	}
	return out, nil
}

func (n *nfsFS) MkdirAll(p string, _ os.FileMode) error {
	ctx, cancel := n.limit()
	defer cancel()
	return nfsErr("mkdir", p, n.d.mkdir(ctx, n.s().real(ctx, p)))
}

func (n *nfsFS) Remove(p string) error {
	ctx, cancel := n.limit()
	defer cancel()
	p = n.s().real(ctx, p)
	n.s().letGo(p)
	i, err := n.d.stat(ctx, p)
	if err == nil {
		err = n.d.remove(ctx, p, i.Dir)
	}
	return nfsErr("remove", p, err)
}

func (n *nfsFS) Rename(from, to string) error {
	ctx, cancel := n.limit()
	defer cancel()
	from, to = n.s().real(ctx, from), n.s().real(ctx, to)
	if _, name := split(to); strings.HasPrefix(name, ".nfs.") {
		// The client's way to delete a file that a program still has open.
		return n.Remove(from)
	}
	n.s().letGo(from)
	n.s().letGo(to)
	err := n.d.rename(ctx, from, to, false)
	if err == nil {
		n.s().moved(from, to)
	}
	return nfsErr("rename", from, err)
}

func (n *nfsFS) Create(p string) (billy.File, error) {
	ctx, cancel := n.limit()
	defer cancel()
	p = n.s().real(ctx, p)
	if err := n.s().use(ctx, p, os.O_RDWR|os.O_CREATE|os.O_TRUNC, func(*File) error { return nil }); err != nil {
		return nil, nfsErr("create", p, err)
	}
	return &nfsFile{n: n, p: p, write: true}, nil
}

func (n *nfsFS) Open(p string) (billy.File, error) { return n.OpenFile(p, os.O_RDONLY, 0) }

// OpenFile doesn't touch the file yet: go-nfs reports every failure to open as
// "permission denied", but one to read or write as what it is.
func (n *nfsFS) OpenFile(p string, flag int, _ os.FileMode) (billy.File, error) {
	if flag&os.O_CREATE != 0 {
		return n.Create(p)
	}
	ctx, cancel := n.limit()
	defer cancel()
	p = n.s().real(ctx, p)
	if _, err := n.d.stat(ctx, p); err != nil {
		return nil, nfsErr("open", p, err)
	}
	write := flag&(os.O_WRONLY|os.O_RDWR) != 0
	if write && !junkPath(p) {
		if err := n.d.mayChange(p); err != nil {
			return nil, nfsErr("open", p, err)
		}
	}
	return &nfsFile{n: n, p: p, write: write}, nil
}

func (n *nfsFS) TempFile(string, string) (billy.File, error) { return nil, billy.ErrNotSupported }
func (n *nfsFS) Symlink(string, string) error                { return billy.ErrNotSupported }
func (n *nfsFS) Readlink(string) (string, error)             { return "", billy.ErrNotSupported }
func (n *nfsFS) Chroot(string) (billy.Filesystem, error)     { return nil, billy.ErrNotSupported }
func (n *nfsFS) Root() string                                { return "/" }

// Owners and permission bits mean nothing on another device; refusing them would only
// make copies fail.
func (n *nfsFS) Chmod(string, os.FileMode) error { return nil }
func (n *nfsFS) Lchown(string, int, int) error   { return nil }
func (n *nfsFS) Chown(string, int, int) error    { return nil }

func (n *nfsFS) Chtimes(p string, _, mtime time.Time) error {
	ctx, cancel := n.limit()
	defer cancel()
	n.d.setTime(n.s().real(ctx, p), mtime)
	return nil
}

type nfsFile struct {
	n     *nfsFS
	p     string
	write bool
	pos   int64
}

func (f *nfsFile) Name() string  { return f.p }
func (f *nfsFile) Close() error  { return nil } // the session closes when it is idle
func (f *nfsFile) Lock() error   { return nil }
func (f *nfsFile) Unlock() error { return nil }

func (f *nfsFile) Seek(off int64, whence int) (int64, error) {
	if whence != io.SeekStart {
		return 0, billy.ErrNotSupported
	}
	f.pos = off
	return off, nil
}

func (f *nfsFile) Read(p []byte) (int, error) {
	n, err := f.ReadAt(p, f.pos)
	f.pos += int64(n)
	return n, err
}

func (f *nfsFile) ReadAt(p []byte, off int64) (int, error) {
	ctx, cancel := f.n.limit()
	defer cancel()
	k := 0
	err := f.n.s().use(ctx, f.p, os.O_RDONLY, func(o *File) (err error) {
		k, err = o.ReadAt(ctx, p, off)
		return err
	})
	return k, nfsErr("read", f.p, err)
}

func (f *nfsFile) Write(p []byte) (int, error) {
	n, err := f.WriteAt(p, f.pos)
	f.pos += int64(n)
	return n, err
}

func (f *nfsFile) WriteAt(p []byte, off int64) (int, error) {
	ctx, cancel := f.n.limit()
	defer cancel()
	k := 0
	err := f.n.s().use(ctx, f.p, os.O_RDWR, func(o *File) (err error) {
		k, err = o.WriteAt(ctx, p, off)
		return err
	})
	return k, nfsErr("write", f.p, err)
}

func (f *nfsFile) Truncate(size int64) error {
	ctx, cancel := f.n.limit()
	defer cancel()
	return nfsErr("truncate", f.p, f.n.s().use(ctx, f.p, os.O_RDWR, func(o *File) error { return o.Truncate(ctx, size) }))
}
