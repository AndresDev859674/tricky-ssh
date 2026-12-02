//go:build windows

package server

import (
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"tricky-ssh/internal/platform"
)

type systemStatsPayload struct {
	CPU        float64   `json:"cpu"`
	CPUCount   int       `json:"cpu_count"`
	CPUSockets int       `json:"cpu_sockets"`
	LoadAvg    []float64 `json:"load_avg"`
	MemUsed    int       `json:"mem_used"`
	MemAvail   int       `json:"mem_avail"`
	MemFree    int       `json:"mem_free"`
	MemTotal   int       `json:"mem_total"`
	DiskUsed   float64   `json:"disk_used"`
	DiskFree   float64   `json:"disk_free"`
	DiskTotal  float64   `json:"disk_total"`
}

func systemStats() systemStatsPayload {
	cpus := runtime.NumCPU()
	if cpus < 1 {
		cpus = 1
	}
	total, free := statfsGB("/", 1)
	used := roundTo(total-free, 1)
	if used < 0 {
		used = 0
	}
	return systemStatsPayload{
		CPU:        0,
		CPUCount:   cpus,
		CPUSockets: 1,
		LoadAvg:    []float64{0, 0, 0},
		MemUsed:    0,
		MemAvail:   0,
		MemFree:    0,
		MemTotal:   0,
		DiskUsed:   used,
		DiskFree:   free,
		DiskTotal:  total,
	}
}

type diskEntry struct {
	Mount string `json:"mount"`
	Total string `json:"total"`
	Used  string `json:"used"`
	Free  string `json:"free"`
	Pct   string `json:"pct"`
}

func statfsGB(path string, digits int) (total, free float64) {
	total, free = platform.DiskUsage(path)
	return roundTo(total, digits), roundTo(free, digits)
}

func diskDetails(workspace string) []diskEntry {
	targets := []string{workspace}
	seen := map[string]bool{}
	result := make([]diskEntry, 0, len(targets))
	for _, path := range targets {
		if path == "" {
			continue
		}
		if _, err := os.Stat(path); err != nil {
			continue
		}
		real := path
		if r, err := filepath.EvalSymlinks(path); err == nil {
			real = r
		}
		if seen[real] {
			continue
		}
		seen[real] = true
		total, free := statfsGB(path, 2)
		used := roundTo(total-free, 2)
		if used < 0 {
			used = 0
		}
		pct := 0.0
		if total != 0 {
			pct = math.Min(100, roundTo(used/total*100, 1))
		}
		_ = strings.TrimSpace
		result = append(result, diskEntry{
			Mount: path,
			Total: strconv.FormatFloat(total, 'f', 2, 64) + " GB",
			Used:  strconv.FormatFloat(used, 'f', 2, 64) + " GB",
			Free:  strconv.FormatFloat(free, 'f', 2, 64) + " GB",
			Pct:   strconv.FormatFloat(pct, 'f', 1, 64) + "%",
		})
	}
	return result
}

type processEntry struct {
	PID  string `json:"pid"`
	User string `json:"user"`
	CPU  string `json:"cpu"`
	Mem  string `json:"mem"`
	Cmd  string `json:"cmd"`
}

func processes() []processEntry {
	return []processEntry{}
}
