//go:build !windows

package server

import (
	"bufio"
	"os"
	"strconv"
	"strings"
	"sync"
)

// cpu.go samples /proc/stat between requests. loadavg is a one-minute
// average, so it does not show the instantaneous load that tools like htop
// display during a short build or stress test.

type cpuStatSample struct {
	total uint64
	idle  uint64
}

var cpuStatSampler struct {
	sync.Mutex
	last cpuStatSample
}

func parseCPUStatLine(line string) (cpuStatSample, bool) {
	fields := strings.Fields(line)
	if len(fields) < 5 || fields[0] != "cpu" {
		return cpuStatSample{}, false
	}
	sample := cpuStatSample{}
	for _, field := range fields[1:] {
		value, err := strconv.ParseUint(field, 10, 64)
		if err != nil {
			continue
		}
		sample.total += value
	}
	// idle is fields[4]; iowait is fields[5] and is treated as idle too,
	// matching how htop computes the aggregate CPU bar.
	sample.idle, _ = strconv.ParseUint(fields[4], 10, 64)
	if len(fields) > 5 {
		if iowait, err := strconv.ParseUint(fields[5], 10, 64); err == nil {
			sample.idle += iowait
		}
	}
	return sample, true
}

func readCPUStat() (cpuStatSample, bool) {
	file, err := os.Open("/proc/stat")
	if err != nil {
		return cpuStatSample{}, false
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		if sample, ok := parseCPUStatLine(scanner.Text()); ok {
			return sample, true
		}
	}
	return cpuStatSample{}, false
}

// cpuPercentFromSamples returns the percentage of all CPUs busy between two
// /proc/stat readings. The first reading has no previous sample to compare.
func cpuPercentFromSamples(previous, sample cpuStatSample) (float64, bool) {
	if previous.total == 0 {
		return 0, false
	}
	if sample.total < previous.total || sample.idle < previous.idle {
		// A counter wrap or CPU hotplug makes the interval unusable.
		return 0, true
	}
	totalDelta := sample.total - previous.total
	idleDelta := sample.idle - previous.idle
	if idleDelta > totalDelta {
		idleDelta = totalDelta
	}
	if totalDelta == 0 {
		return 0, true
	}
	return roundTo(float64(totalDelta-idleDelta)/float64(totalDelta)*100, 1), true
}

// cpuStatPercent samples /proc/stat on every call. The UI polls every two
// seconds, so the returned value is the current aggregate usage, not the
// one-minute load average (which lags short builds and stress tests).
func cpuStatPercent() (float64, bool) {
	sample, ok := readCPUStat()
	if !ok {
		return 0, false
	}
	cpuStatSampler.Lock()
	defer cpuStatSampler.Unlock()
	previous := cpuStatSampler.last
	cpuStatSampler.last = sample
	pct, complete := cpuPercentFromSamples(previous, sample)
	if !complete {
		return 0, true
	}
	return pct, true
}
