//go:build !windows

package main

import "burrow/internal/receive"

func console() {}

// window: only Windows has one; elsewhere the terminal does the same.
func window(*receive.Code, []string) bool { return false }
