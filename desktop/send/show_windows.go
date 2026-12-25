package main

import (
	"os"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// canShow looks for WebView2, the part of Windows that draws the window. Windows 11 has
// it and nearly every Windows 10 got it with an update. Microsoft documents these keys.
func canShow() bool {
	const id = `Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}`
	for _, at := range []struct {
		root registry.Key
		path string
	}{{registry.LOCAL_MACHINE, `SOFTWARE\WOW6432Node\` + id}, {registry.LOCAL_MACHINE, `SOFTWARE\` + id}, {registry.CURRENT_USER, `Software\` + id}} {
		k, err := registry.OpenKey(at.root, at.path, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		v, _, err := k.GetStringValue("pv")
		k.Close()
		if err == nil && v != "" && v != "0.0.0.0" {
			return true
		}
	}
	return false
}

// terminal opens a console, which a program with a window starts without.
func terminal() {
	r, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("AllocConsole").Call()
	if r == 0 {
		return
	}
	if f, err := os.OpenFile("CONIN$", os.O_RDWR, 0); err == nil {
		os.Stdin = f
	}
	if f, err := os.OpenFile("CONOUT$", os.O_RDWR, 0); err == nil {
		os.Stdout, os.Stderr = f, f
	}
}
