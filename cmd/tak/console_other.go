//go:build !windows

package main

// stdinIsConsole is only used on Windows.
func stdinIsConsole() bool { return false }
