package main

import "burrow/internal/receive"

// It is built as a console program, so double-clicking it opens a terminal of its own.
func console() {}

func window(*receive.Code, []string) bool { return false }
