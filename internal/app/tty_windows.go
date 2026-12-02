//go:build windows

package app

import (
	"os"
	"syscall"
)

// stdinIsTerminal reports whether standard input is an interactive console.
func stdinIsTerminal() bool {
	var mode uint32
	return syscall.GetConsoleMode(syscall.Handle(os.Stdin.Fd()), &mode) == nil
}
