package main

import (
	"os"
	"os/exec"
)

// again opens a terminal with this program in it when there is none, as after a double
// click in the file manager.
func again() {
	if t, err := os.Open("/dev/tty"); err == nil {
		t.Close()
		return
	}
	exe, err := os.Executable()
	if err != nil || len(os.Args) > 1 || os.Getenv("DISPLAY")+os.Getenv("WAYLAND_DISPLAY") == "" {
		return
	}
	for _, t := range [][]string{{"x-terminal-emulator", "-e"}, {"gnome-terminal", "--"}, {"ptyxis", "--"}, {"kgx", "--"}, {"konsole", "-e"}, {"xfce4-terminal", "-x"}, {"kitty"}, {"xterm", "-e"}} {
		if p, err := exec.LookPath(t[0]); err == nil && exec.Command(p, append(t[1:], exe)...).Start() == nil {
			os.Exit(0)
		}
	}
}
