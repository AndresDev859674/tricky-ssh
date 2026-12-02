//go:build !linux && !windows

package platform

// UptimeSeconds is unavailable outside Linux; report zero instead of using
// OS-specific syscalls that do not exist on BSD, Haiku, plan9, wasm, etc.
func UptimeSeconds() int64 { return 0 }

// DiskUsage is unavailable outside Linux. Keeping the signature lets callers
// stay platform agnostic while the Linux implementation supplies real values.
func DiskUsage(path string) (totalGB, freeGB float64) {
	_ = path
	return 0, 0
}
