package drive

import "time"

// Hurry makes what failed be tried again soon.
func Hurry() (undo func()) {
	was := retryFirst
	retryFirst = 100 * time.Millisecond
	return func() { retryFirst = was }
}

// DiskFree says how much room this disk has.
func DiskFree(f func() int64) (undo func()) {
	was := diskFree
	diskFree = func(string) (int64, error) { return f(), nil }
	return func() { diskFree = was }
}
