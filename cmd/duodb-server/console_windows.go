package main

import (
	"syscall"
	"unsafe"
)

// launchedFromExplorer reports whether this process owns its console window,
// which is the case when the exe was double-clicked rather than run from a
// terminal. The window would then close the moment the process exits.
func launchedFromExplorer() bool {
	proc := syscall.NewLazyDLL("kernel32.dll").NewProc("GetConsoleProcessList")
	if proc.Find() != nil {
		return false
	}
	var ids [2]uint32
	n, _, _ := proc.Call(uintptr(unsafe.Pointer(&ids[0])), 2)
	return n == 1
}
