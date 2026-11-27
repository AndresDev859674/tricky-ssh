package server

import (
	"bufio"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"unicode"
)

func roundTo(v float64, digits int) float64 {
	f := math.Pow(10, float64(digits))
	return math.Round(v*f) / f
}

func formatBytes(size int64) string {
	v := float64(size)
	switch {
	case v >= 1073741824:
		return strconv.FormatFloat(v/1073741824, 'f', 2, 64) + " GB"
	case v >= 1048576:
		return strconv.FormatFloat(v/1048576, 'f', 2, 64) + " MB"
	case v >= 1024:
		return strconv.FormatFloat(v/1024, 'f', 2, 64) + " KB"
	default:
		return strconv.FormatInt(size, 10) + " B"
	}
}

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

func statfsGB(path string, digits int) (total, free float64) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, 0
	}
	blockSize := int64(st.Frsize)
	if blockSize == 0 {
		blockSize = int64(st.Bsize)
	}
	div := float64(1024 * 1024 * 1024)
	return roundTo(float64(st.Blocks)*float64(blockSize)/div, digits),
		roundTo(float64(st.Bavail)*float64(blockSize)/div, digits)
}

type meminfoSample struct {
	total   int
	avail   int
	free    int
	buffers int
	cached  int
}

func parseMeminfo() meminfoSample {
	file, err := os.Open("/proc/meminfo")
	if err != nil {
		return meminfoSample{}
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	var sample meminfoSample
	for scanner.Scan() {
		line := scanner.Text()
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		value, err := strconv.Atoi(fields[1])
		if err != nil {
			continue
		}
		switch {
		case strings.HasPrefix(line, "MemTotal:"):
			sample.total = value / 1024
		case strings.HasPrefix(line, "MemAvailable:"):
			sample.avail = value / 1024
		case strings.HasPrefix(line, "MemFree:"):
			sample.free = value / 1024
		case strings.HasPrefix(line, "Buffers:"):
			sample.buffers = value / 1024
		case strings.HasPrefix(line, "Cached:"):
			sample.cached = value / 1024
		}
	}
	return sample
}

func countSockets() int {
	file, err := os.Open("/proc/cpuinfo")
	if err != nil {
		return 1
	}
	defer file.Close()
	seen := map[string]bool{}
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "physical id") {
			continue
		}
		parts := strings.SplitN(line, ":", 2)
		if len(parts) > 1 {
			seen[strings.TrimSpace(parts[1])] = true
		}
	}
	if len(seen) == 0 {
		return 1
	}
	return len(seen)
}

func loadAverage() ([]float64, float64, int) {
	cpus := 1
	if n := runtime.NumCPU(); n > 0 {
		cpus = n
	}
	data, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return []float64{0, 0, 0}, 0, cpus
	}
	fields := strings.Fields(string(data))
	loads := make([]float64, 0, 3)
	for i := 0; i < 3 && i < len(fields); i++ {
		v, _ := strconv.ParseFloat(fields[i], 64)
		loads = append(loads, v)
	}
	for len(loads) < 3 {
		loads = append(loads, 0)
	}
	pct := 0.0
	if len(fields) > 0 {
		v, _ := strconv.ParseFloat(fields[0], 64)
		pct = math.Min(100, roundTo(v/float64(cpus)*100, 1))
	}
	return loads, pct, cpus
}

// htopMemoryUsed matches the "Mem" number in htop/free: physical memory minus
// free space, buffers and page cache. MemTotal - MemAvailable is deliberately
// not used because it reports a much smaller number on busy machines.
func htopMemoryUsed(mem meminfoSample) int {
	used := mem.total - mem.free - mem.buffers - mem.cached
	if used < 0 {
		used = mem.total - mem.avail
	}
	if used < 0 {
		return 0
	}
	return used
}

func systemStats() systemStatsPayload {
	mem := parseMeminfo()
	memUsed := htopMemoryUsed(mem)

	diskTotal, diskFree := statfsGB("/", 1)
	diskUsed := roundTo(diskTotal-diskFree, 1)
	if diskUsed < 0 {
		diskUsed = 0
	}

	loads, fallbackCPU, cpus := loadAverage()
	cpuPct, ok := cpuStatPercent()
	if !ok {
		cpuPct = fallbackCPU
	}
	return systemStatsPayload{
		CPU:        cpuPct,
		CPUCount:   cpus,
		CPUSockets: countSockets(),
		LoadAvg:    []float64{roundTo(loads[0], 2), roundTo(loads[1], 2), roundTo(loads[2], 2)},
		MemUsed:    memUsed,
		MemAvail:   mem.avail,
		MemFree:    mem.free,
		MemTotal:   mem.total,
		DiskUsed:   diskUsed,
		DiskFree:   diskFree,
		DiskTotal:  diskTotal,
	}
}

type diskEntry struct {
	Mount string `json:"mount"`
	Total string `json:"total"`
	Used  string `json:"used"`
	Free  string `json:"free"`
	Pct   string `json:"pct"`
}

func diskDetails(workspace string) []diskEntry {
	targets := []string{"/", "/tmp", "/workspace", "/home", workspace}
	seen := map[string]bool{}
	result := make([]diskEntry, 0, len(targets))
	for _, path := range targets {
		if path == "" {
			continue
		}
		if _, err := os.Stat(path); err != nil {
			continue
		}
		real, err := filepath.EvalSymlinks(path)
		if err != nil {
			real = path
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

// splitFieldsMax mirrors Python's str.split(None, maxsplit): leading and
// trailing whitespace is ignored and the final field keeps any remaining
// whitespace, which matters for ps command names containing spaces.
func splitFieldsMax(s string, max int) []string {
	fields := make([]string, 0, max+1)
	for len(fields) < max {
		s = strings.TrimLeftFunc(s, unicode.IsSpace)
		if s == "" {
			break
		}
		end := strings.IndexFunc(s, unicode.IsSpace)
		if end < 0 {
			fields = append(fields, s)
			s = ""
			break
		}
		fields = append(fields, s[:end])
		s = s[end:]
	}
	s = strings.TrimFunc(s, unicode.IsSpace)
	if s != "" {
		fields = append(fields, s)
	}
	return fields
}

func processes() []processEntry {
	out, err := exec.Command("ps", "-eo", "pid,user,%cpu,%mem,comm", "--sort=-%mem").Output()
	if err != nil {
		return []processEntry{}
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	result := make([]processEntry, 0, 14)
	for i := 1; i < len(lines) && i < 15; i++ {
		fields := splitFieldsMax(lines[i], 4)
		if len(fields) != 5 {
			continue
		}
		result = append(result, processEntry{
			PID: fields[0], User: fields[1], CPU: fields[2], Mem: fields[3], Cmd: fields[4],
		})
	}
	return result
}
