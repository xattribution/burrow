package main

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// Watching is off by default on a Mac (loadConfig): kqueue needs an open file for
// every file watched. Browsing reads the disk, and the index is rescanned more often.
const maxWatches = 0

func mountOf(abs string) string {
	var st unix.Statfs_t
	if unix.Statfs(abs, &st) != nil {
		return ""
	}
	return unix.ByteSliceToString(st.Mntonname[:])
}

// renameNoReplace renames without ever overwriting what is at to.
func renameNoReplace(from, to string) error {
	err := unix.RenamexNp(from, to, unix.RENAME_EXCL)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, unix.EEXIST):
		return errExists
	case errors.Is(err, unix.ENOTSUP), errors.Is(err, unix.EINVAL):
		if _, err := os.Lstat(to); err == nil {
			return errExists
		}
		return os.Rename(from, to)
	case errors.Is(err, unix.EXDEV):
		return errCrossMount
	}
	return err
}
