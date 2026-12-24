//go:build !windows

package main

import (
	"os"
	"os/exec"
	"runtime"
	"strconv"

	"burrow/internal/receive"
)

func console() {}

// window: only Windows has one; elsewhere the terminal does the same.
func window(*receive.Code, []string) bool { return false }

// awake keeps the computer from going to sleep until the returned function is called.
func awake() func() {
	var c *exec.Cmd
	if runtime.GOOS == "darwin" {
		c = exec.Command("caffeinate", "-i", "-w", strconv.Itoa(os.Getpid()))
	} else {
		c = exec.Command("systemd-inhibit", "--what=idle:sleep", "--who=Send files", "--why=Files are being sent", "cat")
	}
	in, err := c.StdinPipe() // cat ends when this program does, however it does
	if err != nil || c.Start() != nil {
		return func() {}
	}
	return func() { _ = in.Close(); _ = c.Process.Kill(); _ = c.Wait() }
}
