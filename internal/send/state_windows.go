package send

import (
	"io/fs"
	"os"
	"strconv"
	"unsafe"

	"golang.org/x/sys/windows"
)

func state(f *os.File, _ fs.FileInfo) string {
	var in struct {
		created, read, written, changed int64
		attributes                      uint32
		_                               uint32
	}
	err := windows.GetFileInformationByHandleEx(windows.Handle(f.Fd()), windows.FileBasicInfo, (*byte)(unsafe.Pointer(&in)), uint32(unsafe.Sizeof(in)))
	if err != nil || in.changed == 0 { // FAT has none
		return ""
	}
	return strconv.FormatInt(in.changed, 36)
}
