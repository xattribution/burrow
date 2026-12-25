//go:build !windows

package drive

import "golang.org/x/sys/unix"

// changeTime moves with every change to a file. Unlike the time programs see, none of
// them sets it back. It is 0 when it can't be told.
func changeTime(file string) int64 {
	var st unix.Stat_t
	if unix.Stat(file, &st) != nil {
		return 0
	}
	return st.Ctim.Nano()
}
