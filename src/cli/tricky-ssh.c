#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>
#include <time.h>
#include <math.h>
#include <sys/statvfs.h>
#include <sys/sysinfo.h>

#ifndef M_PI
#define M_PI 3.14159265358979323846
#endif

#define TA_VERSION "1.4.0"

typedef struct {
    const char *long_flag;
    const char *short_flag;
    const char *args;
    const char *summary;
    const char *details;
} FlagDoc;

static const FlagDoc FLAG_DOCS[] = {
    {
        "--mem", "-m", "",
        "Display current session/container RAM usage",
        "Reads memory usage from cgroup v2 (/sys/fs/cgroup/memory.current),\n"
        "falls back to cgroup v1, then /proc/self/status VmRSS.\n"
        "If a memory limit is available, shows used/limit and percentage."
    },
    {
        "--cpu", "-c", "",
        "Display CPU load percentage",
        "Calculates CPU usage from the 1-minute load average divided by the\n"
        "number of online logical cores, capped at 100%.\n"
        "Output includes the computed percentage and core count."
    },
    {
        "--uptime", "-u", "",
        "Display runner/session uptime",
        "Reads system uptime from sysinfo() and prints it as hours, minutes,\n"
        "and seconds. In containerized runners this reflects the container/host\n"
        "uptime visible to the process."
    },
    {
        "--info", "-i", "",
        "Display comprehensive system dashboard",
        "Prints a compact dashboard with RAM usage/limit, CPU load percentage,\n"
        "logical core count, root filesystem disk usage, and uptime."
    },
    {
        "--top", "-t", "",
        "Display top processes by memory usage",
        "Runs: ps -eo pid,user,%cpu,%mem,comm --sort=-%mem | head -n 6\n"
        "Useful for quickly identifying memory-heavy processes in the runner."
    },
    {
        "--bench", "-b", "",
        "Run quick CPU performance benchmark",
        "Executes a short floating-point math loop and reports elapsed time and\n"
        "an approximate Mops/s score. Intended as a rough sanity check, not a\n"
        "scientific benchmark."
    },
    {
        "--audio-test", "-at", "",
        "Play a 440 Hz sine wave test tone",
        "Synthesizes a 1-second 440 Hz PCM tone and pipes it to aplay or paplay.\n"
        "Requires a working PulseAudio/ALSA setup in the environment."
    },
    {
        "--r-shell", "-rs", "",
        "Restart active fish shell instance",
        "Sends SIGKILL to fish processes (pkill -9 fish). The web terminal/session\n"
        "manager is responsible for spawning a replacement shell."
    },
    {
        "--reboot", "-r", "",
        "Reboot virtual session environment",
        "Clears the terminal display and restarts fish processes. This is a\n"
        "session-level reboot, not a machine/container reboot."
    },
    {
        "--shutdown", "-s", "[now]",
        "Shutdown active session process",
        "Sends SIGTERM to fish processes (pkill -TERM fish). The optional 'now'\n"
        "argument is accepted for compatibility and has the same effect."
    },
    {
        "--help", "-h", "[flag]",
        "Show general help or detailed flag help",
        "Use --help for all flags, or --help --cpu / --help cpu for complete\n"
        "information about a specific flag."
    },
};

// Format raw bytes into human-readable representation
void format_bytes(double bytes, char *buffer, size_t buf_size) {
    if (bytes >= 1073741824.0) {
        snprintf(buffer, buf_size, "%.2f GB", bytes / 1073741824.0);
    } else if (bytes >= 1048576.0) {
        snprintf(buffer, buf_size, "%.2f MB", bytes / 1048576.0);
    } else if (bytes >= 1024.0) {
        snprintf(buffer, buf_size, "%.2f KB", bytes / 1024.0);
    } else {
        snprintf(buffer, buf_size, "%.0f B", bytes);
    }
}

// Get container memory usage from cgroups or proc
unsigned long long get_session_memory_bytes(void) {
    FILE *f = NULL;
    unsigned long long bytes = 0;

    // cgroup v2
    f = fopen("/sys/fs/cgroup/memory.current", "r");
    if (f) {
        if (fscanf(f, "%llu", &bytes) == 1) {
            fclose(f);
            return bytes;
        }
        fclose(f);
    }

    // cgroup v1
    f = fopen("/sys/fs/cgroup/memory/memory.usage_in_bytes", "r");
    if (f) {
        if (fscanf(f, "%llu", &bytes) == 1) {
            fclose(f);
            return bytes;
        }
        fclose(f);
    }

    // Fallback VmRSS
    f = fopen("/proc/self/status", "r");
    if (f) {
        char line[256];
        while (fgets(line, sizeof(line), f)) {
            if (strncmp(line, "VmRSS:", 6) == 0) {
                unsigned long kb = 0;
                sscanf(line + 6, "%lu", &kb);
                fclose(f);
                return kb * 1024ULL;
            }
        }
        fclose(f);
    }

    return 0;
}

// Get container memory limit from cgroups
unsigned long long get_session_memory_limit(void) {
    FILE *f = NULL;
    char buf[64];

    // cgroup v2
    f = fopen("/sys/fs/cgroup/memory.max", "r");
    if (f) {
        if (fscanf(f, "%63s", buf) == 1) {
            fclose(f);
            if (strcmp(buf, "max") != 0) {
                return strtoull(buf, NULL, 10);
            }
        } else {
            fclose(f);
        }
    }

    // cgroup v1
    f = fopen("/sys/fs/cgroup/memory/memory.limit_in_bytes", "r");
    if (f) {
        unsigned long long bytes = 0;
        if (fscanf(f, "%llu", &bytes) == 1 && bytes < 9000000000000000000ULL) {
            fclose(f);
            return bytes;
        }
        fclose(f);
    }

    return 0;
}

// Calculate CPU load average percentage
double get_cpu_usage(void) {
    double load1;
    if (getloadavg(&load1, 1) != -1) {
        int cpus = sysconf(_SC_NPROCESSORS_ONLN);
        if (cpus < 1) cpus = 1;
        double pct = (load1 / cpus) * 100.0;
        return pct > 100.0 ? 100.0 : pct;
    }
    return 0.0;
}

// Get uptime in seconds
long get_runner_uptime(void) {
    struct sysinfo info;
    if (sysinfo(&info) == 0) {
        return info.uptime;
    }
    return 0;
}

// Get disk metrics for root filesystem
void get_disk_info(double *used_gb, double *total_gb) {
    struct statvfs st;
    if (statvfs("/", &st) == 0) {
        *total_gb = (double)(st.f_blocks * st.f_frsize) / (1024.0 * 1024.0 * 1024.0);
        double free_gb = (double)(st.f_bavail * st.f_frsize) / (1024.0 * 1024.0 * 1024.0);
        *used_gb = *total_gb - free_gb;
        if (*used_gb < 0) *used_gb = 0;
    } else {
        *used_gb = 0.0;
        *total_gb = 0.0;
    }
}

void print_mem(void) {
    unsigned long long used = get_session_memory_bytes();
    unsigned long long limit = get_session_memory_limit();

    char used_str[64];
    format_bytes((double)used, used_str, sizeof(used_str));

    if (limit > 0) {
        char limit_str[64];
        format_bytes((double)limit, limit_str, sizeof(limit_str));
        double pct = ((double)used / (double)limit) * 100.0;
        printf("[tricky-ssh] Session RAM: %s / %s (%.2f%%)\n", used_str, limit_str, pct);
    } else {
        printf("[tricky-ssh] Session RAM: %s\n", used_str);
    }
}

void print_cpu(void) {
    double cpu = get_cpu_usage();
    int cpus = sysconf(_SC_NPROCESSORS_ONLN);
    if (cpus < 1) cpus = 1;
    printf("[tricky-ssh] CPU Usage: %.2f%% (%d cores)\n", cpu, cpus);
}

void print_uptime(void) {
    long sec = get_runner_uptime();
    long min = sec / 60;
    long hours = min / 60;
    printf("[tricky-ssh] Runner Uptime: %ldh %ldm %lds\n", hours, min % 60, sec % 60);
}

void print_info(void) {
    unsigned long long used_mem = get_session_memory_bytes();
    unsigned long long limit_mem = get_session_memory_limit();
    char used_mem_str[64], limit_mem_str[64];
    format_bytes((double)used_mem, used_mem_str, sizeof(used_mem_str));

    if (limit_mem > 0) {
        format_bytes((double)limit_mem, limit_mem_str, sizeof(limit_mem_str));
    } else {
        snprintf(limit_mem_str, sizeof(limit_mem_str), "N/A");
    }

    double disk_used, disk_total;
    get_disk_info(&disk_used, &disk_total);

    long sec = get_runner_uptime();
    long min = sec / 60;
    long hours = min / 60;

    printf("+---------------------------------------------------+\n");
    printf("|            tricky-ssh session info            |\n");
    printf("+---------------------------------------------------+\n");
    printf("  RAM Usage    : %s / %s\n", used_mem_str, limit_mem_str);
    printf("  CPU Usage    : %.2f%% (%ld cores)\n", get_cpu_usage(), sysconf(_SC_NPROCESSORS_ONLN));
    printf("  Disk Usage   : %.2f GB / %.2f GB\n", disk_used, disk_total);
    printf("  Session Time : %ldh %ldm %lds\n", hours, min % 60, sec % 60);
    printf("+---------------------------------------------------+\n");
}

// Display top processes ordered by RAM usage
void handle_top(void) {
    printf("[tricky-ssh] Top processes by memory usage:\n");
    fflush(stdout);
    int res = system("ps -eo pid,user,%cpu,%mem,comm --sort=-%mem | head -n 6");
    (void)res;
}

// Run quick CPU stress math benchmark
void handle_bench(void) {
    printf("[tricky-ssh] Benchmarking CPU performance...\n");
    fflush(stdout);

    struct timespec start, end;
    clock_gettime(CLOCK_MONOTONIC, &start);

    volatile double x = 1.000001;
    long long iterations = 50000000LL;
    for (long long i = 0; i < iterations; i++) {
        x = x * 1.00000001 + 0.0000001;
    }

    clock_gettime(CLOCK_MONOTONIC, &end);
    double elapsed = (end.tv_sec - start.tv_sec) + (end.tv_nsec - start.tv_nsec) / 1e9;
    double mops = (iterations / elapsed) / 1e6;

    printf("[tricky-ssh] Time: %.3f sec | Score: %.2f Mops/s\n", elapsed, mops);
    (void)x;
}

// Generate 440 Hz audio sine wave test directly to PulseAudio / ALSA
void handle_audio_test(void) {
    printf("[tricky-ssh] Synthesizing 440 Hz test tone...\n");
    fflush(stdout);

    FILE *pipe = popen("aplay -q -f S16_LE -r 44100 -c 1 2>/dev/null || paplay --raw --channels=1 --rate=44100 2>/dev/null", "w");
    if (!pipe) {
        printf("[tricky-ssh] Error: Audio device unavailable.\n");
        return;
    }

    int sample_rate = 44100;
    short buffer[44100];
    double freq = 440.0;

    for (int i = 0; i < sample_rate; i++) {
        buffer[i] = (short)(16000.0 * sin(2.0 * M_PI * freq * (double)i / (double)sample_rate));
    }

    fwrite(buffer, sizeof(short), sample_rate, pipe);
    pclose(pipe);
    printf("[tricky-ssh] Tone test completed.\n");
}

// Restart active fish shell process
void handle_r_shell(void) {
    printf("[tricky-ssh] Restarting active fish shell instance...\n");
    fflush(stdout);
    int res = system("pkill -9 fish");
    (void)res;
}

// Trigger full session reboot
void handle_reboot(void) {
    printf("\033[2J\033[H");
    printf("[tricky-ssh] Rebooting virtual session environment...\n");
    fflush(stdout);
    int res = system("pkill -9 fish");
    (void)res;
}

// Gracefully shutdown active shell session
void handle_shutdown(void) {
    printf("[tricky-ssh] Shutting down active session...\n");
    fflush(stdout);
    int res = system("pkill -TERM fish");
    (void)res;
}

static const FlagDoc *find_flag_doc(const char *arg) {
    size_t count = sizeof(FLAG_DOCS) / sizeof(FLAG_DOCS[0]);
    for (size_t i = 0; i < count; i++) {
        const char *l = FLAG_DOCS[i].long_flag;
        const char *s = FLAG_DOCS[i].short_flag;
        if (strcmp(arg, l) == 0 || strcmp(arg, s) == 0) return &FLAG_DOCS[i];
        // Allow "cpu" or "--cpu" lookup style
        if (arg[0] != '-' && strcmp(arg, l + 2) == 0) return &FLAG_DOCS[i];
        if (arg[0] == '-' && arg[1] == '-' && strcmp(arg + 2, l + 2) == 0) return &FLAG_DOCS[i];
    }
    return NULL;
}

void print_flag_details(const FlagDoc *doc) {
    printf("tricky-ssh %s - flag details\n\n", TA_VERSION);
    printf("Flag: %s, %s %s\n", doc->long_flag, doc->short_flag, doc->args);
    printf("Summary: %s\n\n", doc->summary);
    printf("Details:\n%s\n", doc->details);
}

void print_help(void) {
    size_t count = sizeof(FLAG_DOCS) / sizeof(FLAG_DOCS[0]);
    printf("tricky-ssh CLI tool v%s\n", TA_VERSION);
    printf("Usage: tricky-ssh [OPTION] [ARGS]\n\n");
    printf("Options:\n");
    for (size_t i = 0; i < count; i++) {
        char left[64];
        snprintf(left, sizeof(left), "%s, %s %s", FLAG_DOCS[i].long_flag, FLAG_DOCS[i].short_flag, FLAG_DOCS[i].args);
        printf("  %-24s %s\n", left, FLAG_DOCS[i].summary);
    }
    printf("\nDetailed help:\n");
    printf("  tricky-ssh --help --cpu   Show complete information for --cpu\n");
    printf("  tricky-ssh --help cpu     Same as above\n");
}

int main(int argc, char *argv[]) {
    if (argc < 2) {
        print_help();
        return 0;
    }

    if (strcmp(argv[1], "--help") == 0 || strcmp(argv[1], "-h") == 0) {
        if (argc >= 3) {
            const FlagDoc *doc = find_flag_doc(argv[2]);
            if (doc) {
                print_flag_details(doc);
                return 0;
            }
            printf("Unknown flag for help: %s\n\n", argv[2]);
            print_help();
            return 1;
        }
        print_help();
        return 0;
    }

    if (strcmp(argv[1], "--mem") == 0 || strcmp(argv[1], "-m") == 0) {
        print_mem();
        return 0;
    }

    if (strcmp(argv[1], "--cpu") == 0 || strcmp(argv[1], "-c") == 0) {
        print_cpu();
        return 0;
    }

    if (strcmp(argv[1], "--uptime") == 0 || strcmp(argv[1], "-u") == 0) {
        print_uptime();
        return 0;
    }

    if (strcmp(argv[1], "--info") == 0 || strcmp(argv[1], "-i") == 0) {
        print_info();
        return 0;
    }

    if (strcmp(argv[1], "--top") == 0 || strcmp(argv[1], "-t") == 0) {
        handle_top();
        return 0;
    }

    if (strcmp(argv[1], "--bench") == 0 || strcmp(argv[1], "-b") == 0) {
        handle_bench();
        return 0;
    }

    if (strcmp(argv[1], "--audio-test") == 0 || strcmp(argv[1], "-at") == 0) {
        handle_audio_test();
        return 0;
    }

    if (strcmp(argv[1], "--r-shell") == 0 || strcmp(argv[1], "-rs") == 0) {
        handle_r_shell();
        return 0;
    }

    if (strcmp(argv[1], "--reboot") == 0 || strcmp(argv[1], "-r") == 0) {
        handle_reboot();
        return 0;
    }

    if (strcmp(argv[1], "--shutdown") == 0 || strcmp(argv[1], "-s") == 0) {
        // Accept optional "now"
        handle_shutdown();
        return 0;
    }

    printf("Unknown option: %s\n", argv[1]);
    printf("Run 'tricky-ssh --help' for usage, or 'tricky-ssh --help --cpu' for flag details.\n");
    return 1;
}
