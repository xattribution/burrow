package drive

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// changeTime moves with every change to a file. Unlike the time programs see, none of
// them sets it back. It is 0 when it can't be told.
func changeTime(file string) int64 {
	p, err := windows.UTF16PtrFromString(file)
	if err != nil {
		return 0
	}
	h, err := windows.CreateFile(p, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return 0
	}
	defer windows.CloseHandle(h)
	var info struct { // FILE_BASIC_INFO
		creation, access, write, change int64
		attributes                      uint32
		_                               uint32
	}
	if windows.GetFileInformationByHandleEx(h, windows.FileBasicInfo, (*byte)(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))) != nil {
		return 0
	}
	return info.change
}
