//go:build unix

package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const oNoFollow = syscall.O_NOFOLLOW

func accessWrite(p string) bool { return unix.Access(p, unix.W_OK) == nil }

func diskSpace(p string) (avail, total uint64, err error) {
	var st unix.Statfs_t
	if err = unix.Statfs(p, &st); err != nil {
		return 0, 0, err
	}
	return uint64(st.Bavail) * uint64(st.Bsize), uint64(st.Blocks) * uint64(st.Bsize), nil
}

func osNameOK(string) bool { return true }

func hideFile(string) {} // a leading dot already hides it

func hiddenDir(os.DirEntry) bool { return false } // names with a dot are left out already

func explorer(string, bool) *exec.Cmd { return nil }

func fromInternet(string) {} // no such mark on Linux; on a Mac these are the person's own files, copied like any other

// lockState keeps two Burrows from using one state folder. The system drops the lock
// when the program ends, however it ends.
func lockState(dir string) (func(), error) {
	f, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, err
	}
	return func() { f.Close() }, nil
}

// untilRoamed waits until the network may be another one, or until told says that it is.
func untilRoamed(every time.Duration, told <-chan struct{}) bool {
	select {
	case <-told:
		return true
	case <-time.After(every):
		return false
	}
}

// watchTree watches a folder with all below it, where the system has that.
var watchTree func(ctx context.Context, dir string, began func(), changed func(path string)) error

// away reports whether nobody has been at this computer for a while.
func away() bool { return false }
