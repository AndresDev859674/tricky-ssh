//go:build !linux && !windows

package app

import "os"

// stdinIsTerminal is a conservative fallback for platforms without a native
// check: treat only a character device as an interactive terminal.
func stdinIsTerminal() bool {
	info, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}
