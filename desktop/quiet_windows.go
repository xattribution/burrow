package main

import (
	"os/exec"
	"syscall"
)

// quiet keeps a console window from flashing up.
func quiet(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
}
