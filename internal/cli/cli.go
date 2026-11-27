// Package cli implements the companion tricky-ssh command.
// It is a direct port of src/cli/tricky-ssh.c.
package cli

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const version = "1.4.0"

type flagDoc struct {
	long, short, args, summary, details string
}

var flagDocs = []flagDoc{
	{
		"--mem", "-m", "",
		"Display current session/container RAM usage",
		"Reads memory usage from cgroup v2 (/sys/fs/cgroup/memory.current),\n" +
			"falls back to cgroup v1, then /proc/self/status VmRSS.\n" +
			"If a memory limit is available, shows used/limit and percentage.",
	},
	{
		"--cpu", "-c", "",
		"Display CPU load percentage",
		"Calculates CPU usage from the 1-minute load average divided by the\n" +
			"number of online logical cores, capped at 100%.\n" +
			"Output includes the computed percentage and core count.",
	},
	{
		"--uptime", "-u", "",
		"Display runner/session uptime",
		"Reads system uptime from sysinfo() and prints it as hours, minutes,\n" +
			"and seconds. In containerized runners this reflects the container/host\n" +
			"uptime visible to the process.",
	},
	{
		"--info", "-i", "",
		"Display comprehensive system dashboard",
		"Prints a compact dashboard with RAM usage/limit, CPU load percentage,\n" +
			"logical core count, root filesystem disk usage, and uptime.",
	},
	{
		"--top", "-t", "",
		"Display top processes by memory usage",
		"Runs: ps -eo pid,user,%cpu,%mem,comm --sort=-%mem | head -n 6\n" +
			"Useful for quickly identifying memory-heavy processes in the runner.",
	},
	{
		"--bench", "-b", "",
		"Run quick CPU performance benchmark",
		"Executes a short floating-point math loop and reports elapsed time and\n" +
			"an approximate Mops/s score. Intended as a rough sanity check, not a\n" +
			"scientific benchmark.",
	},
	{
		"--audio-test", "-at", "",
		"Play a 440 Hz sine wave test tone",
		"Synthesizes a 1-second 440 Hz PCM tone and pipes it to aplay or paplay.\n" +
			"Requires a working PulseAudio/ALSA setup in the environment.",
	},
	{
		"--r-shell", "-rs", "",
		"Restart active fish shell instance",
		"Sends SIGKILL to fish processes (pkill -9 fish). The web terminal/session\n" +
			"manager is responsible for spawning a replacement shell.",
	},
	{
		"--reboot", "-r", "",
		"Reboot virtual session environment",
		"Clears the terminal display and restarts fish processes. This is a\n" +
			"session-level reboot, not a machine/container reboot.",
	},
	{
		"--shutdown", "-s", "[now]",
		"Shutdown active session process",
		"Sends SIGTERM to fish processes (pkill -TERM fish). The optional 'now'\n" +
			"argument is accepted for compatibility and has the same effect.",
	},
	{
		"--help", "-h", "[flag]",
		"Show general help or detailed flag help",
		"Use --help for all flags, or --help --cpu / --help cpu for complete\n" +
			"information about a specific flag.",
	},
}

func formatBytes(bytes float64) string {
	switch {
	case bytes >= 1073741824.0:
		return fmt.Sprintf("%.2f GB", bytes/1073741824.0)
	case bytes >= 1048576.0:
		return fmt.Sprintf("%.2f MB", bytes/1048576.0)
	case bytes >= 1024.0:
		return fmt.Sprintf("%.2f KB", bytes/1024.0)
	default:
		return fmt.Sprintf("%.0f B", bytes)
	}
}

func readUintFile(path string) (uint64, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	s := strings.TrimSpace(string(data))
	if s == "max" || s == "" {
		return 0, false
	}
	v, err := strconv.ParseUint(s, 10, 64)
	return v, err == nil
}

func sessionMemoryBytes() uint64 {
	if v, ok := readUintFile("/sys/fs/cgroup/memory.current"); ok {
		return v
	}
	if v, ok := readUintFile("/sys/fs/cgroup/memory/memory.usage_in_bytes"); ok {
		return v
	}
	data, err := os.ReadFile("/proc/self/status")
	if err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(line, "VmRSS:") {
				fields := strings.Fields(line)
				if len(fields) >= 2 {
					if kb, err := strconv.ParseUint(fields[1], 10, 64); err == nil {
						return kb * 1024
					}
				}
			}
		}
	}
	return 0
}

func sessionMemoryLimit() uint64 {
	if v, ok := readUintFile("/sys/fs/cgroup/memory.max"); ok {
		return v
	}
	if v, ok := readUintFile("/sys/fs/cgroup/memory/memory.limit_in_bytes"); ok && v < 9000000000000000000 {
		return v
	}
	return 0
}

func cpuUsage() float64 {
	data, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(data))
	if len(fields) == 0 {
		return 0
	}
	load, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return 0
	}
	cpus := runtime.NumCPU()
	if cpus < 1 {
		cpus = 1
	}
	pct := (load / float64(cpus)) * 100.0
	if pct > 100.0 {
		pct = 100.0
	}
	return pct
}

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

func cores() int {
	c := runtime.NumCPU()
	if c < 1 {
		return 1
	}
	return c
}

func printMem() {
	used := sessionMemoryBytes()
	limit := sessionMemoryLimit()
	usedStr := formatBytes(float64(used))
	if limit > 0 {
		pct := (float64(used) / float64(limit)) * 100.0
		fmt.Printf("[tricky-ssh] Session RAM: %s / %s (%.2f%%)\n", usedStr, formatBytes(float64(limit)), pct)
	} else {
		fmt.Printf("[tricky-ssh] Session RAM: %s\n", usedStr)
	}
}

func printCPU() {
	fmt.Printf("[tricky-ssh] CPU Usage: %.2f%% (%d cores)\n", cpuUsage(), cores())
}

func printUptime() {
	sec := uptimeSeconds()
	min := sec / 60
	fmt.Printf("[tricky-ssh] Runner Uptime: %dh %dm %ds\n", min/60, min%60, sec%60)
}

func printInfo() {
	usedMem := formatBytes(float64(sessionMemoryBytes()))
	limit := sessionMemoryLimit()
	limitMem := "N/A"
	if limit > 0 {
		limitMem = formatBytes(float64(limit))
	}
	diskUsed, diskTotal := diskInfo()
	sec := uptimeSeconds()
	min := sec / 60

	fmt.Println("+---------------------------------------------------+")
	fmt.Println("|            tricky-ssh session info            |")
	fmt.Println("+---------------------------------------------------+")
	fmt.Printf("  RAM Usage    : %s / %s\n", usedMem, limitMem)
	fmt.Printf("  CPU Usage    : %.2f%% (%d cores)\n", cpuUsage(), cores())
	fmt.Printf("  Disk Usage   : %.2f GB / %.2f GB\n", diskUsed, diskTotal)
	fmt.Printf("  Session Time : %dh %dm %ds\n", min/60, min%60, sec%60)
	fmt.Println("+---------------------------------------------------+")
}

func shellPipe(command string) {
	fmt.Println("[tricky-ssh] Top processes by memory usage:")
	_ = os.Stdout.Sync()
	cmd := exec.Command("sh", "-c", command)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	_ = cmd.Run()
}

func handleTop() {
	shellPipe("ps -eo pid,user,%cpu,%mem,comm --sort=-%mem | head -n 6")
}

func handleBench() {
	fmt.Println("[tricky-ssh] Benchmarking CPU performance...")
	_ = os.Stdout.Sync()
	start := time.Now()
	const iterations = int64(50000000)
	x := 1.000001
	for i := int64(0); i < iterations; i++ {
		x = x*1.00000001 + 0.0000001
	}
	elapsed := time.Since(start).Seconds()
	mops := (float64(iterations) / elapsed) / 1e6
	fmt.Printf("[tricky-ssh] Time: %.3f sec | Score: %.2f Mops/s\n", elapsed, mops)
	_ = x
}

func handleAudioTest() {
	fmt.Println("[tricky-ssh] Synthesizing 440 Hz test tone...")
	_ = os.Stdout.Sync()
	const sampleRate = 44100
	buf := make([]byte, sampleRate*2)
	for i := 0; i < sampleRate; i++ {
		sample := int16(16000.0 * math.Sin(2.0*math.Pi*440.0*float64(i)/float64(sampleRate)))
		binary.LittleEndian.PutUint16(buf[i*2:], uint16(sample))
	}
	cmd := exec.Command("sh", "-c", "aplay -q -f S16_LE -r 44100 -c 1 2>/dev/null || paplay --raw --channels=1 --rate=44100 2>/dev/null")
	cmd.Stdin = bytes.NewReader(buf)
	_ = cmd.Run()
	fmt.Println("[tricky-ssh] Tone test completed.")
}

func pkill(signal string) {
	cmd := exec.Command("sh", "-c", "pkill "+signal+" fish")
	_ = cmd.Run()
}

func handleRShell() {
	fmt.Println("[tricky-ssh] Restarting active fish shell instance...")
	_ = os.Stdout.Sync()
	pkill("-9")
}

func handleReboot() {
	fmt.Print("\033[2J\033[H")
	fmt.Println("[tricky-ssh] Rebooting virtual session environment...")
	_ = os.Stdout.Sync()
	pkill("-9")
}

func handleShutdown() {
	fmt.Println("[tricky-ssh] Shutting down active session...")
	_ = os.Stdout.Sync()
	pkill("-TERM")
}

func findFlagDoc(arg string) *flagDoc {
	if arg == "" {
		return nil
	}
	for i := range flagDocs {
		d := &flagDocs[i]
		if arg == d.long || arg == d.short {
			return d
		}
		if arg[0] != '-' && arg == d.long[2:] {
			return d
		}
		if strings.HasPrefix(arg, "--") && arg[2:] == d.long[2:] {
			return d
		}
	}
	return nil
}

func printFlagDetails(d *flagDoc) {
	fmt.Printf("tricky-ssh %s - flag details\n\n", version)
	fmt.Printf("Flag: %s, %s %s\n", d.long, d.short, d.args)
	fmt.Printf("Summary: %s\n\n", d.summary)
	fmt.Printf("Details:\n%s\n", d.details)
}

func printHelp() {
	fmt.Printf("tricky-ssh CLI tool v%s\n", version)
	fmt.Println("Usage: tricky-ssh [OPTION] [ARGS]")
	fmt.Println()
	fmt.Println("Options:")
	for _, d := range flagDocs {
		left := fmt.Sprintf("%s, %s %s", d.long, d.short, d.args)
		fmt.Printf("  %-24s %s\n", left, d.summary)
	}
	fmt.Println()
	fmt.Println("Detailed help:")
	fmt.Println("  tricky-ssh --help --cpu   Show complete information for --cpu")
	fmt.Println("  tricky-ssh --help cpu     Same as above")
}

// Run executes the companion command with os.Args-style arguments and returns
// the process exit code.
func Run(args []string) int {
	if len(args) < 2 {
		printHelp()
		return 0
	}
	opt := args[1]
	if opt == "--help" || opt == "-h" {
		if len(args) >= 3 {
			if d := findFlagDoc(args[2]); d != nil {
				printFlagDetails(d)
				return 0
			}
			fmt.Printf("Unknown flag for help: %s\n\n", args[2])
			printHelp()
			return 1
		}
		printHelp()
		return 0
	}

	switch opt {
	case "--mem", "-m":
		printMem()
	case "--cpu", "-c":
		printCPU()
	case "--uptime", "-u":
		printUptime()
	case "--info", "-i":
		printInfo()
	case "--top", "-t":
		handleTop()
	case "--bench", "-b":
		handleBench()
	case "--audio-test", "-at":
		handleAudioTest()
	case "--r-shell", "-rs":
		handleRShell()
	case "--reboot", "-r":
		handleReboot()
	case "--shutdown", "-s":
		// Optional "now" argument is accepted and has the same effect.
		handleShutdown()
	default:
		fmt.Printf("Unknown option: %s\n", opt)
		fmt.Println("Run 'tricky-ssh --help' for usage, or 'tricky-ssh --help --cpu' for flag details.")
		return 1
	}
	return 0
}
