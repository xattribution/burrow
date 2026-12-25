// Package drive shows the folders of all devices as one drive of the operating
// system: ~/Netspline on Linux and macOS, %USERPROFILE%\Netspline on Windows.
//
// It is made of three layers. The node implements FS, which talks to the other
// devices. Drive puts a cache and an outbox on top, so listings come at once, a
// device that went away gives a clear error instead of a hang, and an edit is kept
// until its owner has it. A Mounter shows a Drive to the operating system.
//
// Paths are slash paths without a slash at either end: "" is the top, "Study PC" a
// device, "Study PC/Photos" a shared folder. Devices and shared folders are fixed:
// they are managed in the app, and the operating system can't add, rename or delete
// them.
package drive

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

// FS is what the node implements: the files of every device on the account.
// Methods are called from many goroutines at once. They should end soon after ctx
// does; the caller stops waiting either way.
//
// Errors must be, or wrap, the ones below. ErrNotExist in particular is only for an
// owner that answered and doesn't have the path: it removes the name from the
// drive. A device that can't be reached is ErrOffline, never ErrNotExist.
type FS interface {
	// List is the content of a folder. List of "" is every device on the account,
	// the ones that are off included; List of a device is its shared folders.
	List(ctx context.Context, path string) ([]Info, error)
	Stat(ctx context.Context, path string) (Info, error)

	// ReadAt reads from a file that is still the given version, else ErrChanged. It
	// may return less than asked for with a nil error. A read that takes a while
	// must call Progress as bytes arrive, or it is given up after 10 seconds.
	ReadAt(ctx context.Context, path string, v Version, p []byte, off int64) (int, error)

	// Create stores a new file, or fails with ErrExist. Replace stores a new version
	// of a file that is still the version expected, else ErrChanged, and keeps the
	// old one in the owner's trash. Neither may leave a partial file under the name.
	// The owner gives the file the modification time mtime, to the millisecond.
	Create(ctx context.Context, path string, r io.Reader, size int64, mtime time.Time) (Info, error)
	Replace(ctx context.Context, path string, r io.Reader, size int64, mtime time.Time, expect Version) (Info, error)

	Mkdir(ctx context.Context, path string) (Info, error)
	// Rename moves a file or folder. It never replaces: ErrExist if something is at
	// the new path. ErrCrossDevice if the owner can't move between the two folders.
	Rename(ctx context.Context, from, to string) error
	// Remove puts a file, or a folder with what is in it, in the owner's trash.
	Remove(ctx context.Context, path string) error

	// Online answers from memory whether the device that has path can be reached, and
	// if not, when it was last seen. It is called often.
	Online(path string) (ok bool, lastSeen time.Time)

	// Changes gives the folders whose content changed, until ctx ends. Send a
	// device's name when everything on it may have changed, the name with a slash
	// behind it when it only came online or went offline, and "" when devices were added
	// or removed.
	Changes(ctx context.Context) <-chan string
}

// Source is what the outbox gives Create and Replace to read from. An FS that is asked to
// store the same content again after a try that failed can go on where that one stopped:
// what it needs for that is kept with the edit, through a restart too.
type Source interface {
	io.ReadSeeker
	Note() []byte     // what was last given to Keep for this content, or nil
	Keep(note []byte) // JSON; nil forgets it
}

// Forgetter is an FS that may hold a part of an edit that isn't wanted any more.
type Forgetter interface {
	Forget(ctx context.Context, path string, note []byte)
}

// SourceError reports an error that came from reading a Source: it says nothing about
// the device the file was going to.
func SourceError(err error) bool {
	var e *sourceError
	return errors.As(err, &e)
}

type sourceError struct{ error }

func (e *sourceError) Unwrap() error { return e.error }

// Version tells two contents of a file apart, the way the owner does.
type Version struct {
	Size  int64 `json:"size"`
	Mtime int64 `json:"mtime"` // milliseconds since 1970
}

// Info is a file or folder.
type Info struct {
	Name     string `json:"n"`
	Dir      bool   `json:"d,omitempty"`
	Size     int64  `json:"s,omitempty"`
	Mtime    int64  `json:"m,omitempty"` // milliseconds since 1970
	ReadOnly bool   `json:"r,omitempty"` // on a folder: nothing below it can be changed
}

func (i Info) Version() Version   { return Version{i.Size, i.Mtime} }
func (i Info) ModTime() time.Time { return time.UnixMilli(i.Mtime) }

// Error is an error of this package, with a sentence for people.
type Error struct {
	msg string
	is  error
}

func (e *Error) Error() string        { return e.msg }
func (e *Error) Is(target error) bool { return e.is != nil && target == e.is }

// Offline is ErrOffline that remembers why. People read the same sentence; the log gets the reason.
func Offline(why error) error { return &offline{why} }

type offline struct{ why error }

func (e *offline) Error() string        { return ErrOffline.Error() }
func (e *offline) Is(target error) bool { return target == ErrOffline }

// Why is err with the reason behind it, for logs.
func Why(err error) string {
	var o *offline
	if errors.As(err, &o) && o.why != nil {
		return err.Error() + ": " + o.why.Error()
	}
	return err.Error()
}

var (
	ErrNotExist    error = &Error{"there is no such file or folder", fs.ErrNotExist}
	ErrExist       error = &Error{"there is already something with this name", fs.ErrExist}
	ErrReadOnly    error = &Error{"this folder is read-only", fs.ErrPermission}
	ErrOffline     error = &Error{"the device is offline", nil}
	ErrTimeout     error = &Error{"the device didn't answer in time", nil}
	ErrChanged     error = &Error{"the file changed on its device", nil}
	ErrNoSpace     error = &Error{"the disk is full", nil}
	ErrNotDir      error = &Error{"this is a file, not a folder", nil}
	ErrIsDir       error = &Error{"this is a folder, not a file", nil}
	ErrNotEmpty    error = &Error{"the folder isn't empty", nil}
	ErrFixed       error = &Error{"devices and shared folders are added and removed in the app", fs.ErrPermission}
	ErrName        error = &Error{"this name can't be used", fs.ErrInvalid}
	ErrCrossDevice error = &Error{"this can only be copied, not moved", nil}
	ErrClosed      error = &Error{"the drive is off", fs.ErrClosed}
)

type progressKey struct{}

// Progress tells the drive that a call with this ctx is getting somewhere: call it
// as bytes arrive or leave. A call that shows no progress for a while is given up.
func Progress(ctx context.Context) {
	if t, ok := ctx.Value(progressKey{}).(*atomic.Int64); ok {
		t.Store(time.Now().UnixNano())
	}
}

// ---------- paths ----------

func join(dir, name string) string {
	if dir == "" {
		return name
	}
	return dir + "/" + name
}

func split(p string) (dir, name string) {
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		return p[:i], p[i+1:]
	}
	return "", p
}

func depth(p string) int {
	if p == "" {
		return 0
	}
	return strings.Count(p, "/") + 1
}

func deviceOf(p string) string { d, _, _ := strings.Cut(p, "/"); return d }

// under reports whether p is dir or below it.
func under(p, dir string) bool {
	return dir == "" || p == dir || strings.HasPrefix(p, dir+"/")
}

// goodName refuses what can't be one name in a path. Names come from other
// devices, so they are checked before they are used anywhere.
func goodName(n string) bool {
	return n != "" && n != "." && n != ".." && len(n) <= 255 && !strings.ContainsAny(n, "/\x00") && utf8.ValidString(n)
}

// goodPath reports whether every part of p is a good name. "" is the top.
func goodPath(p string) bool {
	if p == "" {
		return true
	}
	for _, n := range strings.Split(p, "/") {
		if !goodName(n) {
			return false
		}
	}
	return true
}

// junkName reports a name that operating systems leave everywhere and that means
// nothing on another device. These are kept in memory here and never sent.
func junkName(n string) bool {
	switch strings.ToLower(n) {
	case "desktop.ini", "thumbs.db", "ehthumbs.db", "autorun.inf", ".ds_store", ".spotlight-v100", ".trashes", ".fseventsd",
		".temporaryitems", ".apdisk", ".volumeicon.icns", ".metadata_never_index", ".com.apple.timemachine.donotpresent",
		"$recycle.bin", "system volume information", ".xdg-volume-info":
		return true
	}
	return strings.HasPrefix(n, "._") || strings.HasPrefix(n, ".fuse_hidden") || strings.HasPrefix(n, ".nfs.") || strings.HasPrefix(n, ".Trash-")
}

func junkPath(p string) bool {
	for p != "" {
		d, n := split(p)
		if junkName(n) {
			return true
		}
		p = d
	}
	return false
}

// isAny is errors.Is for several targets.
func isAny(err error, targets ...error) bool {
	for _, t := range targets {
		if errors.Is(err, t) {
			return true
		}
	}
	return false
}
