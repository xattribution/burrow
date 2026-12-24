package send

import (
	"io/fs"
	"os"
	"strconv"
	"syscall"
)

func state(_ *os.File, fi fs.FileInfo) string {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return strconv.FormatInt(st.Ctim.Nano(), 36)
	}
	return ""
}
