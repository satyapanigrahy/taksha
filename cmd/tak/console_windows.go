//go:build windows

package main

import (
	"os"
	"syscall"
)

// stdinIsConsole reports whether stdin is a real Windows console (not NUL,
// a pipe or a file).
func stdinIsConsole() bool {
	var mode uint32
	return syscall.GetConsoleMode(syscall.Handle(os.Stdin.Fd()), &mode) == nil
}
