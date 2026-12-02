//go:build linux

// Package platform provides the small set of OS-dependent metrics used by the
// CLI and server. Implementations are selected at compile time so no runtime
// OS branching is needed.
package platform

import "syscall"

// UptimeSeconds returns the system uptime in seconds.
func UptimeSeconds() int64 {
	var info syscall.Sysinfo_t
	if err := syscall.Sysinfo(&info); err != nil {
		return 0
	}
	return int64(info.Uptime)
}

// DiskUsage returns total and free space at path, in GiB.
func DiskUsage(path string) (totalGB, freeGB float64) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, 0
	}

	blockSize := int64(st.Frsize)
	if blockSize == 0 {
		blockSize = int64(st.Bsize)
	}
	const gib = float64(1024 * 1024 * 1024)
	return float64(st.Blocks) * float64(blockSize) / gib,
		float64(st.Bavail) * float64(blockSize) / gib
}
