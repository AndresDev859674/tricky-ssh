//go:build linux

package app

import (
	"os"
	"syscall"
	"unsafe"
)

// stdinIsTerminal reports whether standard input is an interactive terminal.
// It asks the kernel for the terminal attributes, so a character device such as
// /dev/null does not count as a terminal.
func stdinIsTerminal() bool {
	var termios syscall.Termios
	_, _, errno := syscall.Syscall6(
		syscall.SYS_IOCTL,
		os.Stdin.Fd(),
		uintptr(syscall.TCGETS),
		uintptr(unsafe.Pointer(&termios)),
		0, 0, 0,
	)
	return errno == 0
}
