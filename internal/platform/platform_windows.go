//go:build windows

package platform

func UptimeSeconds() int64 { return 0 }

func DiskUsage(path string) (totalGB, freeGB float64) {
	_ = path
	return 0, 0
}
