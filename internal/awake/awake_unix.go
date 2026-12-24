//go:build !windows

package awake

import (
	"os"
	"os/exec"
	"runtime"
	"strconv"

	"burrow/internal/product"
)

func hold(why string) func() {
	var c *exec.Cmd
	if runtime.GOOS == "darwin" {
		c = exec.Command("caffeinate", "-i", "-w", strconv.Itoa(os.Getpid()))
	} else {
		c = exec.Command("systemd-inhibit", "--what=idle:sleep", "--who="+product.Name, "--why="+why, "cat")
	}
	in, err := c.StdinPipe() // cat ends when this program does, however it does
	if err != nil || c.Start() != nil {
		return func() {}
	}
	return func() { _ = in.Close(); _ = c.Process.Kill(); _ = c.Wait() }
}
