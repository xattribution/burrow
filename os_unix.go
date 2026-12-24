//go:build unix

package main

import (
	"os"
	"os/exec"
	"syscall"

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
