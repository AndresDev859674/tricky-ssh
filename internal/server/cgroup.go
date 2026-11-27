package server

import (
	"context"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// cgroup.go makes the status bar report the resources available to this
// process. Inside a container /proc/meminfo, /proc/loadavg and statfs("/")
// describe the host, which made the CPU/RAM/DISK badges misleading.

const mebibyte = 1024 * 1024

func cgroupFile(parts ...string) string {
	return filepath.Join(append([]string{"/sys/fs/cgroup"}, parts...)...)
}

func readCgroupTrimmed(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func readCgroupUint(path string) (uint64, bool) {
	raw := readCgroupTrimmed(path)
	if raw == "" {
		return 0, false
	}
	value, err := strconv.ParseUint(raw, 10, 64)
	return value, err == nil
}

func cgroupStatValue(data, key string) uint64 {
	for _, line := range strings.Split(data, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == key {
			value, err := strconv.ParseUint(fields[1], 10, 64)
			if err == nil {
				return value
			}
		}
	}
	return 0
}

// parseCPUSetCount counts the CPUs listed in a cpuset string such as "0-3,8".
func parseCPUSetCount(value string) int {
	count := 0
	for _, part := range strings.Split(value, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if bounds := strings.SplitN(part, "-", 2); len(bounds) == 2 {
			start, err1 := strconv.Atoi(bounds[0])
			end, err2 := strconv.Atoi(bounds[1])
			if err1 == nil && err2 == nil && end >= start {
				count += end - start + 1
			}
			continue
		}
		if _, err := strconv.Atoi(part); err == nil {
			count++
		}
	}
	return count
}

func availableCPUs() int {
	for _, path := range []string{cgroupFile("cpuset", "cpuset.cpus"), cgroupFile("cpuset.cpus.effective")} {
		if value := readCgroupTrimmed(path); value != "" {
			if n := parseCPUSetCount(value); n > 0 {
				return n
			}
		}
	}
	if n := runtime.NumCPU(); n > 0 {
		return n
	}
	return 1
}

func cpuLimitV2() int {
	fields := strings.Fields(readCgroupTrimmed(cgroupFile("cpu.max")))
	if len(fields) >= 2 && fields[0] != "max" {
		quota, err1 := strconv.ParseFloat(fields[0], 64)
		period, err2 := strconv.ParseFloat(fields[1], 64)
		if err1 == nil && err2 == nil && period > 0 {
			if n := int(math.Ceil(quota / period)); n > 0 {
				return n
			}
		}
	}
	return availableCPUs()
}

func cpuLimitV1() int {
	quota, okQuota := readCgroupInt64(cgroupFile("cpu", "cpu.cfs_quota_us"))
	period, okPeriod := readCgroupInt64(cgroupFile("cpu", "cpu.cfs_period_us"))
	if okQuota && okPeriod && quota > 0 && period > 0 {
		if n := int(math.Ceil(float64(quota) / float64(period))); n > 0 {
			return n
		}
	}
	return availableCPUs()
}

func readCgroupInt64(path string) (int64, bool) {
	raw := readCgroupTrimmed(path)
	if raw == "" {
		return 0, false
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	return value, err == nil
}

// cpuPercentFromUsage converts cgroup CPU time into a percentage of the
// available CPUs. usageDelta is in nanoseconds.
func cpuPercentFromUsage(usageDelta uint64, elapsed time.Duration, cpus int) float64 {
	if elapsed <= 0 || cpus <= 0 || usageDelta == 0 {
		return 0
	}
	capacity := float64(elapsed.Nanoseconds()) * float64(cpus)
	if capacity <= 0 {
		return 0
	}
	return math.Min(100, roundTo(float64(usageDelta)/capacity*100, 1))
}

var cpuSampler struct {
	sync.Mutex
	lastUsageNS uint64
	lastAt      time.Time
}

// cgroupCPUSample returns the CPU percentage since the previous call and the
// effective CPU count. The first call has no interval to compare, so it
// returns 0 and just records the baseline.
func cgroupCPUSample() (float64, int, bool) {
	var usageNS uint64
	var cpus int
	if data, err := os.ReadFile(cgroupFile("cpu.stat")); err == nil {
		usageNS = cgroupStatValue(string(data), "usage_usec") * 1000
		cpus = cpuLimitV2()
	} else if usage, ok := readCgroupUint(cgroupFile("cpuacct", "cpuacct.usage")); ok {
		// cpuacct.usage is already in nanoseconds.
		usageNS = usage
		cpus = cpuLimitV1()
	} else {
		return 0, 0, false
	}
	if cpus <= 0 {
		cpus = availableCPUs()
	}

	now := time.Now()
	cpuSampler.Lock()
	defer cpuSampler.Unlock()
	pct := 0.0
	if !cpuSampler.lastAt.IsZero() && now.After(cpuSampler.lastAt) && usageNS >= cpuSampler.lastUsageNS {
		pct = cpuPercentFromUsage(usageNS-cpuSampler.lastUsageNS, now.Sub(cpuSampler.lastAt), cpus)
	}
	cpuSampler.lastUsageNS = usageNS
	cpuSampler.lastAt = now
	return pct, cpus, true
}

// inContainer avoids running du over the whole host filesystem when the
// server is launched directly on a machine that also mounts cgroup v2.
func inContainer() bool {
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return true
	}
	data, err := os.ReadFile("/proc/1/cgroup")
	if err != nil {
		return false
	}
	line := strings.ToLower(string(data))
	for _, marker := range []string{"docker", "containerd", "kubepods", "lxc"} {
		if strings.Contains(line, marker) {
			return true
		}
	}
	return false
}

func parseDUOutput(out string) (float64, bool) {
	fields := strings.Fields(out)
	if len(fields) == 0 {
		return 0, false
	}
	kb, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return 0, false
	}
	return roundTo(kb/1024/1024, 1), true
}

var diskSampler struct {
	sync.Mutex
	path string
	at   time.Time
	used float64
}

// containerDiskUsageGB sums the files owned by this container's filesystem.
// statfs() reports the whole host filesystem, which is not what the DISK badge
// should show inside Docker. The result is cached because du can be slow.
func containerDiskUsageGB(path string) (float64, bool) {
	now := time.Now()
	diskSampler.Lock()
	defer diskSampler.Unlock()
	if diskSampler.path == path && !diskSampler.at.IsZero() && now.Sub(diskSampler.at) < 30*time.Second {
		return diskSampler.used, true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "du", "-xsk", path).Output()
	if err != nil {
		return 0, false
	}
	used, ok := parseDUOutput(string(out))
	if !ok {
		return 0, false
	}
	diskSampler.path = path
	diskSampler.at = now
	diskSampler.used = used
	return used, true
}

type cgroupMemorySample struct {
	used  int
	total int
	avail int
	free  int
}

// cgroupMemoryStats reports container memory in MB. If the cgroup has no
// memory limit, the host total is used as the denominator while usage still
// comes from the cgroup.
func cgroupMemoryStats(hostTotal int) (cgroupMemorySample, bool) {
	var usedBytes, limitBytes uint64
	var statPath string
	if current, ok := readCgroupUint(cgroupFile("memory.current")); ok {
		usedBytes = current
		statPath = cgroupFile("memory.stat")
		raw := readCgroupTrimmed(cgroupFile("memory.max"))
		if raw == "" || raw == "max" {
			limitBytes = uint64(hostTotal) * mebibyte
		} else if limit, err := strconv.ParseUint(raw, 10, 64); err == nil {
			limitBytes = limit
		}
	} else if usage, ok := readCgroupUint(cgroupFile("memory", "memory.usage_in_bytes")); ok {
		usedBytes = usage
		statPath = cgroupFile("memory", "memory.stat")
		if limit, ok := readCgroupUint(cgroupFile("memory", "memory.limit_in_bytes")); ok && limit < 1<<60 {
			limitBytes = limit
		}
	} else {
		return cgroupMemorySample{}, false
	}

	// Reclaimable page cache should not count as memory "used".
	if data, err := os.ReadFile(statPath); err == nil {
		if inactive := cgroupStatValue(string(data), "inactive_file"); inactive < usedBytes {
			usedBytes -= inactive
		}
	}
	used := int(usedBytes / mebibyte)
	total := int(limitBytes / mebibyte)
	if total <= 0 {
		total = hostTotal
	}
	if used > total {
		used = total
	}
	return cgroupMemorySample{used: used, total: total, avail: total - used, free: total - used}, true
}
