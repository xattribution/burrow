//go:build windows && (amd64 || arm64)

package cloudfiles

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The placeholder operations the engine calls outside callbacks.

var errAlreadyExists = windows.ERROR_ALREADY_EXISTS

// createInfo fills a CF_PLACEHOLDER_CREATE_INFO for p; keep holds the Go
// memory it points into, which must stay alive until the platform call
// returns.
func createInfo(p Placeholder) (cfPlaceholderCreateInfo, []any, error) {
	if err := p.validate(); err != nil {
		return cfPlaceholderCreateInfo{}, nil, err
	}
	name, err := utf16Ptr(p.Name)
	if err != nil {
		return cfPlaceholderCreateInfo{}, nil, err
	}
	ci := cfPlaceholderCreateInfo{
		RelativeFileName: name,
		FsMetadata:       fsMetadata(p),
		Flags:            cfPlaceholderCreateFlagMarkInSync,
	}
	if p.Dir && p.Populated {
		ci.Flags |= cfPlaceholderCreateFlagDisableOnDemandPopulation
	}
	keep := []any{name}
	if len(p.Identity) > 0 {
		id := append([]byte(nil), p.Identity...)
		ci.FileIdentity = unsafe.Pointer(&id[0])
		ci.FileIdentityLength = uint32(len(id))
		keep = append(keep, id)
	}
	return ci, keep, nil
}

func fsMetadata(p Placeholder) cfFsMetadata {
	t := filetime(p.Modified)
	m := cfFsMetadata{BasicInfo: fileBasicInfo{CreationTime: t, LastAccessTime: t, LastWriteTime: t, ChangeTime: t}}
	if p.Dir {
		m.BasicInfo.FileAttributes = fileAttributeDirectory
	} else {
		m.BasicInfo.FileAttributes = fileAttributeNormal
		m.FileSize = p.Size
	}
	if p.ReadOnly {
		m.BasicInfo.FileAttributes = m.BasicInfo.FileAttributes&^fileAttributeNormal | fileAttributeReadonly
	}
	return m
}

// CreatePlaceholder creates p in dir (absolute), one entry per platform
// call.
func CreatePlaceholder(dir string, p Placeholder) error {
	return bounded(OpLimit, "create placeholder "+p.Name+" in "+dir, func() error { return createPlaceholder(dir, p) })
}

func createPlaceholder(dir string, p Placeholder) error {
	if err := loadAPI(); err != nil {
		return err
	}
	base, err := utf16Ptr(dir)
	if err != nil {
		return err
	}
	ci, keep, err := createInfo(p)
	if err != nil {
		return err
	}
	var processed uint32
	r, _, _ := procCfCreatePlaceholders.Call(uintptr(unsafe.Pointer(base)), uintptr(unsafe.Pointer(&ci)), 1, cfCreateFlagNone, uintptr(unsafe.Pointer(&processed)))
	runtime.KeepAlive(keep)
	if err := hresult(r); err != nil {
		if e := hresult(uintptr(uint32(ci.Result))); e != nil {
			err = e
		}
		return fmt.Errorf("cloudfiles: create placeholder %s in %s: %w", p.Name, dir, err)
	}
	return nil
}

// open opens path for a placeholder call. write asks for the access the
// platform requires to change a placeholder (WRITE_DAC, which a read-only
// file still allows its owner; FILE_WRITE_DATA as the fallback).
func open(path string, write bool) (windows.Handle, error) { return openFlags(path, write, 0) }

// openFlags is open with more flags (FILE_FLAG_OVERLAPPED).
func openFlags(path string, write bool, extra uint32) (windows.Handle, error) {
	p, err := utf16Ptr(path)
	if err != nil {
		return 0, err
	}
	share := uint32(windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE)
	flags := uint32(windows.FILE_FLAG_BACKUP_SEMANTICS) | extra
	access := uint32(windows.FILE_READ_ATTRIBUTES)
	if write {
		access |= windows.WRITE_DAC
	}
	h, err := windows.CreateFile(p, access, share, nil, windows.OPEN_EXISTING, flags, 0)
	if err != nil && write && errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		h, err = windows.CreateFile(p, windows.FILE_READ_ATTRIBUTES|windows.FILE_WRITE_DATA, share, nil, windows.OPEN_EXISTING, flags, 0)
	}
	if err != nil {
		return 0, fmt.Errorf("cloudfiles: open %s: %w", path, err)
	}
	return h, nil
}

// openAlone opens a file as its only user, apart from the ones share allows, so that what check sees stays true while the
// handle is open. Reading rights are asked for because sharing is only looked at for
// those; nothing is read.
func openAlone(path string, access, share, flags uint32, check Check) (windows.Handle, error) {
	p, err := utf16Ptr(path)
	if err != nil {
		return 0, err
	}
	access |= windows.FILE_READ_ATTRIBUTES | windows.FILE_READ_DATA
	h, err := windows.CreateFile(p, access, share, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|flags, 0)
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) && access&windows.WRITE_DAC != 0 { // as in openFlags
		h, err = windows.CreateFile(p, access&^windows.WRITE_DAC|windows.FILE_WRITE_DATA, share, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|flags, 0)
	}
	if err != nil {
		return 0, fmt.Errorf("cloudfiles: open %s: %w", path, err)
	}
	var fi windows.ByHandleFileInformation
	st, err := stateOf(h, path)
	if err == nil {
		err = windows.GetFileInformationByHandle(h, &fi)
	}
	if err == nil {
		var basic fileBasicInfo
		err = windows.GetFileInformationByHandleEx(h, windows.FileBasicInfo, (*byte)(unsafe.Pointer(&basic)), uint32(unsafe.Sizeof(basic)))
		st.Change = basic.ChangeTime
	}
	if err == nil && !check(int64(fi.FileSizeHigh)<<32|int64(fi.FileSizeLow), millis(fi.LastWriteTime), st) {
		err = fmt.Errorf("cloudfiles: %s: %w", path, ErrNotAsExpected)
	}
	if err != nil {
		_ = windows.CloseHandle(h)
		return 0, err
	}
	return h, nil
}

func millis(t windows.Filetime) int64 { return time.Unix(0, t.Nanoseconds()).UnixMilli() }

// Remove deletes the file at path if check agrees.
func Remove(path string, check Check) (err error) {
	exposed(func() {
		var h windows.Handle
		if h, err = openAlone(path, windows.DELETE, 0, 0, check); err != nil {
			return
		}
		gone := byte(1)
		err = windows.SetFileInformationByHandle(h, windows.FileDispositionInfo, &gone, 1)
		if cerr := windows.CloseHandle(h); err == nil {
			err = cerr
		}
	})
	return err
}

// DropProperties takes away what a provider set on the file or folder at path for Explorer
// to show. Windows keeps that in a stream next to the content. The rest stays as it is, the
// times included.
func DropProperties(path string) error {
	p, err := utf16Ptr(path + ":${3D0CE612-FDEE-43f7-8ACA-957BEC0CCBA0}.Metadata")
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(p, windows.DELETE|windows.FILE_WRITE_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_PATH_NOT_FOUND) {
		return nil // it has none
	}
	if err == nil {
		same := windows.Filetime{LowDateTime: 1<<32 - 1, HighDateTime: 1<<32 - 1} // what is done here is no change
		if err = windows.SetFileTime(h, nil, &same, &same); err == nil {
			gone := byte(1)
			err = windows.SetFileInformationByHandle(h, windows.FileDispositionInfo, &gone, 1)
		}
		_ = windows.CloseHandle(h)
	}
	if err != nil {
		return fmt.Errorf("cloudfiles: properties of %s: %w", path, err)
	}
	return nil
}

// ReadDir lists a folder with the state of what is in it, without opening any of it.
// Of a folder that Windows hasn't listed it must not be asked.
func ReadDir(dir string) (out []Entry, err error) {
	if err := loadAPI(); err != nil {
		return nil, err
	}
	p, err := utf16Ptr(dir + `\*`)
	if err != nil {
		return nil, err
	}
	exposed(func() {
		var d windows.Win32finddata
		h, ferr := windows.FindFirstFile(p, &d)
		if ferr != nil {
			err = fmt.Errorf("cloudfiles: list %s: %w", dir, ferr)
			return
		}
		defer windows.FindClose(h)
		for {
			if n := windows.UTF16ToString(d.FileName[:]); n != "." && n != ".." {
				out = append(out, Entry{Name: n, Dir: d.FileAttributes&fileAttributeDirectory != 0, Size: int64(d.FileSizeHigh)<<32 | int64(d.FileSizeLow),
					Mtime: millis(d.LastWriteTime), State: stateFrom(d.FileAttributes, d.Reserved0)})
			}
			if ferr := windows.FindNextFile(h, &d); ferr != nil {
				if !errors.Is(ferr, windows.ERROR_NO_MORE_FILES) {
					err = fmt.Errorf("cloudfiles: list %s: %w", dir, ferr)
				}
				return
			}
		}
	})
	return out, err
}

func withHandle(path string, write bool, what string, f func(windows.Handle) uintptr) (err error) {
	if err := loadAPI(); err != nil {
		return err
	}
	exposed(func() {
		h, oerr := open(path, write)
		if oerr != nil {
			err = oerr
			return
		}
		defer windows.CloseHandle(h)
		if herr := hresult(f(h)); herr != nil {
			err = fmt.Errorf("cloudfiles: %s %s: %w", what, path, herr)
		}
	})
	return err
}

// UpdatePlaceholder gives the placeholder at path new metadata and identity
// (the server copy changed).
func UpdatePlaceholder(path string, p Placeholder, opt UpdateOptions) error {
	if p.Name == "" {
		p.Name = "-" // the name is not part of an update; validate the rest
	}
	if err := p.validate(); err != nil {
		return err
	}
	meta := fsMetadata(p)
	var flags uintptr
	if opt.Dehydrate {
		flags |= cfUpdateFlagDehydrate
	}
	if opt.MarkInSync {
		flags |= cfUpdateFlagMarkInSync
	}
	if opt.ClearInSync {
		flags |= cfUpdateFlagClearInSync
	}
	if opt.Populated {
		flags |= cfUpdateFlagDisableOnDemandPopulation
	}
	id := append([]byte(nil), p.Identity...)
	var idPtr unsafe.Pointer
	if len(id) > 0 {
		idPtr = unsafe.Pointer(&id[0])
	}
	if opt.OnlySize {
		meta.BasicInfo = fileBasicInfo{} // 0 is "as it is"
	}
	share := uint32(0)
	if opt.Readers {
		share = windows.FILE_SHARE_READ | windows.FILE_SHARE_DELETE
	}
	metaPtr := unsafe.Pointer(&meta)
	if opt.KeepMetadata {
		metaPtr = nil
	}
	// No UpdateUsn (it is optional): on an overlapped call Windows writes it
	// at completion, after this frame is gone.
	return withHandleIf(path, true, opt.If, share, "update placeholder", OpLimit, func(h windows.Handle, ov *windows.Overlapped) uintptr {
		r, _, _ := procCfUpdatePlaceholder.Call(uintptr(h), uintptr(metaPtr), uintptr(idPtr), uintptr(len(id)), 0, 0, flags, 0, uintptr(unsafe.Pointer(ov)))
		runtime.KeepAlive(&meta)
		runtime.KeepAlive(id)
		return r
	})
}

// SetInSync marks the placeholder at path in sync (Explorer's green tick)
// or not (the sync engine has work to do on it).
func SetInSync(path string, inSync bool) error {
	state := uintptr(cfInSyncStateNotInSync)
	if inSync {
		state = cfInSyncStateInSync
	}
	return bounded(OpLimit, "set in-sync state "+path, func() error {
		return withHandle(path, true, "set in-sync state", func(h windows.Handle) uintptr {
			var usn int64
			r, _, _ := procCfSetInSyncState.Call(uintptr(h), state, 0, uintptr(unsafe.Pointer(&usn)))
			return r
		})
	})
}

var procSHChangeNotify = windows.NewLazySystemDLL("shell32.dll").NewProc("SHChangeNotify")

// Redraw has open windows look at the state of path again. Explorer notices by itself when
// a file or its attributes change, not when it only came to be in sync: it goes on showing
// the arrows of a file on its way.
func Redraw(path string) {
	const updateItem, pathW = 0x2000, 5
	if p, err := windows.UTF16PtrFromString(path); err == nil {
		_, _, _ = procSHChangeNotify.Call(updateItem, pathW, uintptr(unsafe.Pointer(p)), 0)
	}
}

// SetPin sets the pin state of path (and below, with recurse).
func SetPin(path string, pin Pin, recurse bool) error {
	flags := uintptr(cfSetPinFlagNone)
	if recurse {
		flags = cfSetPinFlagRecurse
	}
	return withHandleAsync(path, false, "set pin state", OpLimit, func(h windows.Handle, ov *windows.Overlapped) uintptr {
		r, _, _ := procCfSetPinState.Call(uintptr(h), uintptr(pin), flags, uintptr(unsafe.Pointer(ov)))
		return r
	})
}

// Hydrate brings the whole file at path here (FETCH_DATA through the
// connection, which must be open). It blocks until it is done, or until
// HydrateStall passes without a byte arriving, or until wanted, asked every
// second, says no. wanted can be nil.
func Hydrate(path string, wanted func(State) bool) error {
	var last int64 = -1
	ask := func() (alive, stop bool) {
		st, err := getState(path)
		if err != nil {
			return false, false
		}
		alive = st.OnDisk > last
		last = max(last, st.OnDisk)
		return alive, wanted != nil && !wanted(st)
	}
	return withHandleSync(path, false, nil, "hydrate", HydrateStall, ask, func(h windows.Handle) uintptr {
		eof := int64(cfEOF)
		r, _, _ := procCfHydratePlaceholder.Call(uintptr(h), 0, uintptr(eof), 0, 0)
		return r
	})
}

// Dehydrate frees the local bytes of the file at path if check agrees; it must be in
// sync, and no program may have it open.
func Dehydrate(path string, check Check) error {
	return withHandleSync(path, true, check, "dehydrate", OpLimit, nil, func(h windows.Handle) uintptr {
		eof := int64(cfEOF)
		r, _, _ := procCfDehydratePlaceholder.Call(uintptr(h), 0, uintptr(eof), 0, 0)
		return r
	})
}

// Convert makes the ordinary file or folder at path a placeholder with
// identity (after its upload), optionally in sync and optionally without
// its local bytes.
func Convert(path string, identity []byte, markInSync, dehydrate bool) error {
	if len(identity) > MaxIdentity {
		return fmt.Errorf("cloudfiles: identity of %d bytes, the platform allows %d", len(identity), MaxIdentity)
	}
	var flags uintptr
	if markInSync {
		flags |= cfConvertFlagMarkInSync
	}
	if dehydrate {
		flags |= cfConvertFlagDehydrate
	}
	id := append([]byte(nil), identity...)
	var idPtr unsafe.Pointer
	if len(id) > 0 {
		idPtr = unsafe.Pointer(&id[0])
	}
	return withHandleAsync(path, true, "convert to placeholder", OpLimit, func(h windows.Handle, ov *windows.Overlapped) uintptr {
		r, _, _ := procCfConvertToPlaceholder.Call(uintptr(h), uintptr(idPtr), uintptr(len(id)), flags, 0, uintptr(unsafe.Pointer(ov)))
		runtime.KeepAlive(id)
		return r
	})
}

// FILE_ATTRIBUTE_TAG_INFO
type fileAttributeTagInfo struct {
	FileAttributes uint32
	ReparseTag     uint32
}

// GetState reads what path is as far as the platform is concerned. It
// never hydrates.
func GetState(path string) (st State, err error) {
	if err := loadAPI(); err != nil {
		return State{}, err
	}
	err = bounded(OpLimit, "state of "+path, func() (e error) {
		exposed(func() { st, e = getState(path) })
		return e
	})
	return st, err
}

func getState(path string) (State, error) {
	h, err := open(path, false)
	if err != nil {
		return State{}, err
	}
	defer windows.CloseHandle(h)
	return stateOf(h, path)
}

// stateFrom is what a file's attributes and reparse tag say.
func stateFrom(attributes, tag uint32) State {
	r, _, _ := procCfGetPlaceholderStateFromAttributeTag.Call(uintptr(attributes), uintptr(tag))
	ps := uint32(r)
	st := State{Pinned: attributes&fileAttributePinned != 0, Unpinned: attributes&fileAttributeUnpinned != 0}
	if ps != cfPlaceholderStateInvalid {
		st.Placeholder = ps&cfPlaceholderStatePlaceholder != 0
		st.SyncRoot = ps&cfPlaceholderStateSyncRoot != 0
		st.InSync = ps&cfPlaceholderStateInSync != 0
		st.Partial = ps&cfPlaceholderStatePartial != 0
	}
	return st
}

var infoBufs = sync.Pool{New: func() any { b := make([]byte, cfPlaceholderStandardIdentityOffset+MaxIdentity); return &b }}

func stateOf(h windows.Handle, path string) (State, error) {
	var tag fileAttributeTagInfo
	if err := windows.GetFileInformationByHandleEx(h, windows.FileAttributeTagInfo, (*byte)(unsafe.Pointer(&tag)), uint32(unsafe.Sizeof(tag))); err != nil {
		return State{}, fmt.Errorf("cloudfiles: attributes of %s: %w", path, err)
	}
	st := stateFrom(tag.FileAttributes, tag.ReparseTag)
	if !st.Placeholder {
		return st, nil
	}
	b := infoBufs.Get().(*[]byte)
	defer infoBufs.Put(b)
	buf := *b
	var got uint32
	r, _, _ := procCfGetPlaceholderInfo.Call(uintptr(h), cfPlaceholderInfoStandard, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), uintptr(unsafe.Pointer(&got)))
	if err := hresult(r); err != nil {
		return st, fmt.Errorf("cloudfiles: placeholder info of %s: %w", path, err)
	}
	info := (*cfPlaceholderStandardInfo)(unsafe.Pointer(&buf[0]))
	st.OnDisk = info.OnDiskDataSize
	st.InSync = info.InSyncState == cfInSyncStateInSync
	if n := int(info.FileIdentityLength); n > 0 && cfPlaceholderStandardIdentityOffset+n <= len(buf) {
		st.Identity = append([]byte(nil), buf[cfPlaceholderStandardIdentityOffset:cfPlaceholderStandardIdentityOffset+n]...)
	}
	return st, nil
}

var procGetCompressedFileSizeW = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetCompressedFileSizeW")

// Takes is how many bytes of this disk the file at path takes. OnDisk isn't that after an
// edit.
func Takes(path string) int64 {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0
	}
	var high uint32
	low, _, err := procGetCompressedFileSizeW.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&high)))
	if uint32(low) == 1<<32-1 && err != windows.ERROR_SUCCESS {
		return 0
	}
	return int64(high)<<32 | int64(uint32(low))
}

// PlatformVersion is the Cloud Files platform's build, revision and
// integration numbers.
func PlatformVersion() (build, revision, integration uint32, err error) {
	if err := loadAPI(); err != nil {
		return 0, 0, 0, err
	}
	var pi cfPlatformInfo
	r, _, _ := procCfGetPlatformInfo.Call(uintptr(unsafe.Pointer(&pi)))
	if err := hresult(r); err != nil {
		return 0, 0, 0, fmt.Errorf("%w (CfGetPlatformInfo: %v)", ErrUnsupported, err)
	}
	return pi.BuildNumber, pi.RevisionNumber, pi.IntegrationNumber, nil
}
