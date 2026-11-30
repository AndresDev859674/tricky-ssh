//go:build !windows

package cli

import "syscall"

func uptimeSeconds() int64 {
	var info syscall.Sysinfo_t
	if err := syscall.Sysinfo(&info); err == nil {
		return int64(info.Uptime)
	}
	return 0
}

func diskInfo() (usedGB, totalGB float64) {
	var st syscall.Statfs_t
	if err := syscall.Statfs("/", &st); err != nil {
		return 0, 0
	}
	frsize := int64(st.Frsize)
	if frsize == 0 {
		frsize = int64(st.Bsize)
	}
	totalGB = float64(st.Blocks) * float64(frsize) / (1024.0 * 1024.0 * 1024.0)
	freeGB := float64(st.Bavail) * float64(frsize) / (1024.0 * 1024.0 * 1024.0)
	usedGB = totalGB - freeGB
	if usedGB < 0 {
		usedGB = 0
	}
	return usedGB, totalGB
}
