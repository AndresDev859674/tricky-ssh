//go:build !windows

package server

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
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

func readTrimmed(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func parseCPUInfo(data string) (name string, cores int) {
	for _, line := range strings.Split(data, "\n") {
		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 {
			continue
		}
		key := strings.TrimSpace(parts[0])
		value := strings.TrimSpace(parts[1])
		switch key {
		case "model name", "Hardware", "Processor":
			if name == "" && value != "" {
				name = value
			}
		case "cpu cores":
			if cores == 0 {
				cores, _ = strconv.Atoi(value)
			}
		}
	}
	if name == "" {
		name = strings.ToUpper(runtime.GOARCH)
	}
	if cores < 1 {
		cores = runtime.NumCPU()
	}
	return name, cores
}

func cpuDetails() (string, int) {
	name, cores := parseCPUInfo(readTrimmed("/proc/cpuinfo"))
	if cores < 1 {
		cores = 1
	}
	return name, cores
}

func parseOSRelease(data string) string {
	for _, line := range strings.Split(data, "\n") {
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 || strings.TrimSpace(parts[0]) != "PRETTY_NAME" {
			continue
		}
		value := strings.TrimSpace(parts[1])
		return strings.Trim(value, `"'`)
	}
	return ""
}

func osName() string {
	if name := parseOSRelease(readTrimmed("/etc/os-release")); name != "" {
		return name
	}
	name := runtime.GOOS
	if name == "linux" {
		return "Linux"
	}
	return strings.ToUpper(name[:1]) + name[1:]
}

func kernelVersion() string {
	if version := readTrimmed("/proc/sys/kernel/osrelease"); version != "" {
		return version
	}
	if out, err := exec.Command("uname", "-r").Output(); err == nil {
		return strings.TrimSpace(string(out))
	}
	return "unknown"
}

func memTotalBytesFromFile(data string) uint64 {
	for _, line := range strings.Split(data, "\n") {
		if !strings.HasPrefix(line, "MemTotal:") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return 0
		}
		kb, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			return 0
		}
		return kb * 1024
	}
	return 0
}

func parseLSPciGPUs(output string) []string {
	result := make([]string, 0, 2)
	current := -1
	for _, raw := range strings.Split(output, "\n") {
		line := strings.TrimSpace(raw)
		lower := strings.ToLower(line)
		switch {
		case strings.Contains(lower, "vga compatible controller") ||
			strings.Contains(lower, "3d controller") ||
			strings.Contains(lower, "display controller"):
			if index := strings.Index(line, ": "); index >= 0 {
				line = strings.TrimSpace(line[index+2:])
			}
			result = append(result, line)
			current = len(result) - 1
		case current >= 0 && strings.HasPrefix(lower, "kernel driver in use:"):
			driver := strings.TrimSpace(line[strings.Index(line, ":")+1:])
			if driver != "" && !strings.Contains(result[current], driver) {
				result[current] += " (driver: " + driver + ")"
			}
		}
	}
	return result
}

func drmGPUs() []string {
	paths, err := filepath.Glob("/sys/class/drm/card[0-9]*")
	if err != nil {
		return nil
	}
	result := make([]string, 0, len(paths))
	for _, path := range paths {
		device := filepath.Join(path, "device")
		vendor := readTrimmed(filepath.Join(device, "vendor"))
		product := readTrimmed(filepath.Join(device, "device"))
		name := "PCI device"
		if vendor != "" || product != "" {
			name = fmt.Sprintf("PCI device %s:%s", vendor, product)
		}
		if target, err := os.Readlink(filepath.Join(device, "driver")); err == nil {
			name += " (driver: " + filepath.Base(target) + ")"
		}
		result = append(result, filepath.Base(path)+": "+name)
	}
	return result
}

func gpuDetails() []string {
	if out, err := exec.Command("lspci", "-nnk").Output(); err == nil {
		if gpus := parseLSPciGPUs(string(out)); len(gpus) > 0 {
			return gpus
		}
	}
	if gpus := drmGPUs(); len(gpus) > 0 {
		return gpus
	}
	return []string{"Not detected"}
}

func loadModules() []string {
	file, err := os.Open("/proc/modules")
	if err != nil {
		return nil
	}
	defer file.Close()
	modules := make([]string, 0, 64)
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) > 0 {
			modules = append(modules, fields[0])
		}
	}
	sort.Strings(modules)
	return modules
}

func matchingModules(modules, prefixes []string) []string {
	result := make([]string, 0, len(prefixes))
	seen := map[string]bool{}
	for _, module := range modules {
		for _, prefix := range prefixes {
			if module == prefix || strings.HasPrefix(module, prefix) {
				if !seen[module] {
					seen[module] = true
					result = append(result, module)
				}
				break
			}
		}
	}
	if len(result) > 12 {
		result = result[:12]
	}
	return result
}

func driverGroups(modules []string) []driverGroup {
	groups := []driverGroup{
		{"GRAPHICS", matchingModules(modules, []string{"nvidia", "nouveau", "i915", "amdgpu", "radeon", "vmwgfx", "virtio_gpu", "v3d", "panfrost", "drm"})},
		{"STORAGE", matchingModules(modules, []string{"nvme", "ahci", "sd_mod", "usb_storage", "ext4", "xfs", "btrfs", "overlay", "dm_mod", "virtio_blk", "libata"})},
		{"NETWORK", matchingModules(modules, []string{"e1000", "igb", "ixgbe", "r8169", "iwlwifi", "ath10k", "ath9k", "brcmfmac", "virtio_net", "tun", "bridge", "bonding"})},
		{"VIRTUALIZATION", matchingModules(modules, []string{"kvm", "virtio", "vboxguest", "vmhgfs"})},
	}
	populated := false
	for _, group := range groups {
		if len(group.Modules) > 0 {
			populated = true
			break
		}
	}
	if !populated && len(modules) > 0 {
		top := modules
		if len(top) > 12 {
			top = top[:12]
		}
		groups = append(groups, driverGroup{"LOADED MODULES", top})
	}
	return groups
}

func formatUptime(seconds int64) string {
	minutes := seconds / 60
	hours := minutes / 60
	days := hours / 24
	if days > 0 {
		return fmt.Sprintf("%dd %dh %dm", days, hours%24, minutes%60)
	}
	return fmt.Sprintf("%dh %dm", hours, minutes%60)
}

func systemSpecs() systemSpecsPayload {
	hostname, _ := os.Hostname()
	cpuName, cpuCores := cpuDetails()
	threads := runtime.NumCPU()
	if threads < 1 {
		threads = 1
	}
	memoryBytes := memTotalBytesFromFile(readTrimmed("/proc/meminfo"))
	var info syscall.Sysinfo_t
	var uptime int64
	if err := syscall.Sysinfo(&info); err == nil {
		uptime = int64(info.Uptime)
	}
	return systemSpecsPayload{
		Hostname:     hostname,
		OS:           osName(),
		Kernel:       kernelVersion(),
		Architecture: runtime.GOARCH,
		CPU:          cpuName,
		CPUCores:     cpuCores,
		CPUThreads:   threads,
		GPUs:         gpuDetails(),
		MemoryTotal:  formatBytes(int64(memoryBytes)),
		MemoryBytes:  memoryBytes,
		Uptime:       formatUptime(uptime),
		Drivers:      driverGroups(loadModules()),
	}
}
