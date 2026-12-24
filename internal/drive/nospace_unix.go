//go:build !windows

package drive

import (
	"errors"
	"syscall"
)

func osNoSpace(err error) bool {
	return errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT)
}
