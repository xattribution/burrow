//go:build !windows

package main

import "os/exec"

func quiet(*exec.Cmd) {}
