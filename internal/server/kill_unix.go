//go:build !windows

package server

import "syscall"

func killPID(pid int) error {
	return syscall.Kill(pid, syscall.SIGTERM)
}
