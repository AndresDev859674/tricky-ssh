//go:build windows

package server

import (
	"os"
	"runtime"
)

type driverGroup struct {
	Name    string   `json:"name"`
	Modules []string `json:"modules"`
}

type systemSpecsPayload struct {
	Hostname     string        `json:"hostname"`
	OS           string        `json:"os"`
	Kernel       string        `json:"kernel"`
	Architecture string        `json:"architecture"`
	CPU          string        `json:"cpu"`
	CPUCores     int           `json:"cpu_cores"`
	CPUThreads   int           `json:"cpu_threads"`
	GPUs         []string      `json:"gpus"`
	MemoryTotal  string        `json:"memory_total"`
	MemoryBytes  uint64        `json:"memory_bytes"`
	Uptime       string        `json:"uptime"`
	Drivers      []driverGroup `json:"drivers"`
}

func systemSpecs() systemSpecsPayload {
	hostname, _ := os.Hostname()
	threads := runtime.NumCPU()
	if threads < 1 {
		threads = 1
	}
	return systemSpecsPayload{
		Hostname:     hostname,
		OS:           "Windows",
		Kernel:       "unknown",
		Architecture: runtime.GOARCH,
		CPU:          stringsToUpper(runtime.GOARCH),
		CPUCores:     threads,
		CPUThreads:   threads,
		GPUs:         []string{"Not detected"},
		MemoryTotal:  "0 B",
		MemoryBytes:  0,
		Uptime:       "0h 0m",
		Drivers:      []driverGroup{},
	}
}

func stringsToUpper(s string) string {
	if s == "" {
		return s
	}
	b := []byte(s)
	if b[0] >= 'a' && b[0] <= 'z' {
		b[0] -= 32
	}
	return string(b)
}
