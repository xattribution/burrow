package awake

import (
	"runtime"

	"golang.org/x/sys/windows"
)

var setState = windows.NewLazySystemDLL("kernel32.dll").NewProc("SetThreadExecutionState")

const continuous, systemRequired = 0x80000000, 0x00000001

func hold(string) func() {
	end := make(chan struct{})
	go func() { // it holds for as long as the thread that asked lives
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		_, _, _ = setState.Call(continuous | systemRequired)
		<-end
		_, _, _ = setState.Call(continuous)
	}()
	return func() { close(end) }
}
