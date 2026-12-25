package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"burrow/internal/drive/cloudfiles"

	"golang.org/x/sys/windows"
)

const (
	oNoFollow  = 0
	maxWatches = 0 // see watchTree
)

func longPath(p string) string {
	if len(p) < 240 || strings.HasPrefix(p, `\\`) || !filepath.IsAbs(p) {
		return p
	}
	return `\\?\` + p
}

func accessWrite(p string) bool {
	u, err := windows.UTF16PtrFromString(longPath(p))
	if err != nil {
		return false
	}
	// asks for the right to add files, which checks the real permissions and touches nothing
	h, err := windows.CreateFile(u, windows.FILE_WRITE_DATA, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		return true // someone has the file open; that says nothing about permission
	}
	if err != nil {
		return false
	}
	_ = windows.CloseHandle(h)
	return true
}

func diskSpace(p string) (avail, total uint64, err error) {
	u, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return 0, 0, err
	}
	err = windows.GetDiskFreeSpaceEx(u, &avail, &total, nil)
	return avail, total, err
}

func mountOf(abs string) string { return strings.ToUpper(filepath.VolumeName(abs)) + `\` }

// osNameOK refuses what Windows would change or treat specially: reserved
// characters (a colon would open a hidden stream of the file), device names, and
// a trailing dot or space, which Windows drops.
func osNameOK(n string) bool {
	if strings.ContainsAny(n, `<>:"|?*`) || strings.HasSuffix(n, ".") || strings.HasSuffix(n, " ") {
		return false
	}
	return filepath.IsLocal(n)
}

func hideFile(p string) {
	if u, err := windows.UTF16PtrFromString(longPath(p)); err == nil {
		if at, err := windows.GetFileAttributes(u); err == nil {
			_ = windows.SetFileAttributes(u, at|windows.FILE_ATTRIBUTE_HIDDEN)
		}
	}
}

// renameNoReplace renames without ever overwriting what is at to.
func renameNoReplace(from, to string) error {
	f, err := windows.UTF16PtrFromString(longPath(from))
	if err != nil {
		return err
	}
	t, err := windows.UTF16PtrFromString(longPath(to))
	if err != nil {
		return err
	}
	for wait := 10 * time.Millisecond; ; wait *= 2 {
		err = windows.MoveFileEx(f, t, windows.MOVEFILE_WRITE_THROUGH)
		// a virus scanner looks at every new file and holds it for a moment
		if !errors.Is(err, windows.ERROR_SHARING_VIOLATION) || wait > time.Second {
			break
		}
		time.Sleep(wait)
	}
	switch {
	case err == nil:
		return nil
	case errors.Is(err, windows.ERROR_ALREADY_EXISTS), errors.Is(err, windows.ERROR_FILE_EXISTS):
		return errExists
	case errors.Is(err, windows.ERROR_NOT_SAME_DEVICE):
		return errCrossMount
	case errors.Is(err, windows.ERROR_ACCESS_DENIED):
		if _, serr := os.Lstat(to); serr == nil { // a folder there reports access denied
			return errExists
		}
	}
	return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
}

func hiddenDir(d os.DirEntry) bool {
	fi, err := d.Info()
	if err != nil {
		return true
	}
	at, ok := fi.Sys().(*syscall.Win32FileAttributeData)
	return ok && at.FileAttributes&(windows.FILE_ATTRIBUTE_HIDDEN|windows.FILE_ATTRIBUTE_SYSTEM|windows.FILE_ATTRIBUTE_REPARSE_POINT) != 0
}

// explorer needs its own quoting, so the command line is written out.
func explorer(p string, sel bool) *exec.Cmd {
	c := exec.Command("explorer.exe")
	line := `explorer.exe "` + p + `"`
	if sel {
		line = `explorer.exe /select,"` + p + `"`
	}
	c.SysProcAttr = &syscall.SysProcAttr{CmdLine: line}
	return c
}

// fromInternet marks a saved file the way browsers do, so Windows asks before running
// a program that came from another device.
func fromInternet(p string) {
	_ = os.WriteFile(p+":Zone.Identifier", []byte("[ZoneTransfer]\r\nZoneId=3\r\n"), 0o600)
}

// fromStranger marks a file someone sent with a code. Its new name keeps the mark.
func fromStranger(p string) { fromInternet(p) }

// lockState keeps two Burrows from using one state folder: the file can't be opened a
// second time, and the system closes it when the program ends, however it ends.
func lockState(dir string) (func(), error) {
	u, err := windows.UTF16PtrFromString(longPath(filepath.Join(dir, "lock")))
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(u, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, err
	}
	return func() { _ = windows.CloseHandle(h) }, nil
}

// watchTree watches a folder with all below it: one handle and one buffer, however many
// folders that is.
var watchTree = cloudfiles.WatchTree

var lastInput = windows.NewLazySystemDLL("user32.dll").NewProc("GetLastInputInfo")

// away reports whether nobody has been at this computer for a while.
func away() bool {
	in := struct{ size, tick uint32 }{size: 8}
	if r, _, _ := lastInput.Call(uintptr(unsafe.Pointer(&in))); r == 0 {
		return false
	}
	return uint32(windows.DurationSinceBoot()/time.Millisecond)-in.tick > uint32(5*time.Minute/time.Millisecond)
}

// addrsChange gives a value whenever an address of this computer came or went. It is nil
// if Windows doesn't say so.
var addrsChange = sync.OnceValue(func() chan struct{} {
	ch := make(chan struct{}, 1)
	cb := windows.NewCallback(func(uintptr, uintptr, uintptr) uintptr { poke(ch); return 0 })
	var h windows.Handle
	if windows.NotifyUnicastIpAddressChange(windows.AF_UNSPEC, cb, nil, false, &h) != nil {
		return nil
	}
	return ch
})

// untilRoamed waits until the network may be another one, or until told says that it is.
// Asking Windows for all its addresses every other second is work that never ends; being
// told costs nothing. The time limit is for a computer that slept and woke up in the same
// place.
func untilRoamed(every time.Duration, told <-chan struct{}) bool {
	ch := addrsChange()
	if ch != nil {
		every *= 10
	}
	select {
	case <-told:
		return true
	case <-ch:
		time.Sleep(every / 40) // a new address needs a moment before it can be used
	case <-time.After(every):
	}
	return false
}
