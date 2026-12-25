package drive

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"
)

// macOS: the NFS server of nfs.go, mounted on a folder the person owns, which needs
// no administrator. Finder shows it as a volume named after the folder.

// NewMounter returns this system's way to show a drive.
func NewMounter() Mounter {
	return &mounter{make: func() adapter { return &nfsAdapter{nfsServer: newNFS(), end: make(chan struct{})} }}
}

type nfsAdapter struct {
	*nfsServer
	path string
	off  atomic.Bool
	end  chan struct{}
}

func (a *nfsAdapter) available() error {
	if _, err := os.Stat("/sbin/mount_nfs"); err != nil {
		return errors.New("this Mac can't mount network folders, which the drive needs")
	}
	return nil
}

func (a *nfsAdapter) hooks() hooks { return hooks{changed: a.changed} }
func (a *nfsAdapter) flush()       { a.sweep(true) }

func (a *nfsAdapter) attach(ctx context.Context, d *Drive, path string, lost func(error)) error {
	for i := 0; i < 5 && mountedAt(path); i++ { // left by a crash
		_ = unmountAt(ctx, path, true)
	}
	if err := os.MkdirAll(path, 0o700); err != nil {
		return fmt.Errorf("the folder for the drive can't be made: %w", err)
	}
	es, err := os.ReadDir(path)
	if err != nil {
		return fmt.Errorf("the folder for the drive can't be used: %w", err)
	}
	for _, e := range es {
		if !junkName(e.Name()) {
			return fmt.Errorf("there are already files in %s. Move or rename that folder, then turn the drive on again", path)
		}
	}
	if err := a.start(d); err != nil {
		return fmt.Errorf("the drive can't be shown: %w", err)
	}
	// soft and deadtimeout: if Burrow dies, programs get an error and the volume goes,
	// instead of the hang NFS is known for. A request is answered within 25 seconds.
	base := fmt.Sprintf("vers=3,tcp,port=%d,mountport=%d,soft,intr,nosuid,nodev", a.port, a.port)
	fine := base + ",timeo=300,retrans=2,deadtimeout=60,locallocks,nfc,rsize=262144,wsize=262144,readahead=8,actimeo=2,nonegnamecache"
	var problems []string
	a.open.Store(true)
	for _, opts := range []string{fine, base + ",locallocks", base + ",nolocks"} {
		c, cancel := context.WithTimeout(ctx, 20*time.Second)
		out, err := exec.CommandContext(c, "/sbin/mount_nfs", "-o", opts, "127.0.0.1:"+a.export, path).CombinedOutput()
		cancel()
		if err == nil && mountedAt(path) {
			problems = nil
			break
		}
		text := strings.ReplaceAll(strings.TrimSpace(string(out)), a.export, "/…")
		problems = append(problems, fmt.Sprintf("%v %s", err, text))
		d.log("drive: mount_nfs -o %s: %v %s", opts, err, text)
	}
	a.open.Store(false) // from here on nobody else can mount it
	if problems != nil {
		a.stop()
		_ = os.Remove(path)
		return fmt.Errorf("macOS didn't mount the drive: %s", problems[0])
	}
	a.path = path
	go func() {
		t := time.NewTicker(3 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-a.end:
				return
			case <-t.C:
				if !a.off.Load() && !mountedAt(path) {
					lost(nil) // ejected in Finder
					return
				}
			}
		}
	}()
	return nil
}

func (a *nfsAdapter) detach(ctx context.Context, keep bool) error {
	a.off.Store(true)
	if mountedAt(a.path) {
		if err := unmountAt(ctx, a.path, false); err != nil {
			if err = unmountAt(ctx, a.path, true); err != nil {
				a.off.Store(false)
				return fmt.Errorf("the drive can't be turned off: %w", err)
			}
		}
	}
	close(a.end)
	a.stop()
	for _, e := range mustNames(a.path) { // Finder leaves these where a volume was
		if junkName(e) {
			_ = os.Remove(a.path + "/" + e)
		}
	}
	if err := os.Remove(a.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w: %v", errLeftBehind, err)
	}
	return nil
}

func mustNames(dir string) []string {
	es, _ := os.ReadDir(dir)
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	return out
}

// unmountAt takes the volume away, first politely, so its last writes arrive.
func unmountAt(ctx context.Context, path string, force bool) error {
	ways := [][]string{{"/sbin/umount", path}, {"/usr/sbin/diskutil", "unmount", path}}
	if force {
		ways = [][]string{{"/usr/sbin/diskutil", "unmount", "force", path}, {"/sbin/umount", "-f", path}}
	}
	var last error
	for _, w := range ways {
		c, cancel := context.WithTimeout(ctx, 15*time.Second)
		out, err := exec.CommandContext(c, w[0], w[1:]...).CombinedOutput()
		cancel()
		if !mountedAt(path) {
			return nil
		}
		last = fmt.Errorf("%v %s", err, strings.TrimSpace(string(out)))
	}
	return last
}

// mountedAt asks the kernel's list, which unlike a look at the folder can't hang.
func mountedAt(path string) bool {
	n, err := unix.Getfsstat(nil, unix.MNT_NOWAIT)
	if err != nil {
		return false
	}
	buf := make([]unix.Statfs_t, n+8)
	if n, err = unix.Getfsstat(buf, unix.MNT_NOWAIT); err != nil {
		return false
	}
	for _, m := range buf[:n] {
		on := unix.ByteSliceToString(m.Mntonname[:])
		if unix.ByteSliceToString(m.Fstypename[:]) == "nfs" && (on == path || on == "/private"+path) {
			return true
		}
	}
	return false
}
