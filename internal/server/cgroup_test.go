package server

import (
	"testing"
	"time"
)

func TestCPUPercentFromUsage(t *testing.T) {
	cases := []struct {
		name  string
		usage uint64
		time  time.Duration
		cpus  int
		want  float64
	}{
		{"one cpu fully busy", uint64(time.Second), time.Second, 1, 100},
		{"half of one cpu", uint64(time.Second) / 2, time.Second, 1, 50},
		{"one cpu busy out of four", uint64(time.Second), time.Second, 4, 25},
		{"capped at 100", uint64(5 * time.Second), time.Second, 1, 100},
		{"no elapsed time", uint64(time.Second), 0, 1, 0},
		{"zero cpus", uint64(time.Second), time.Second, 0, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := cpuPercentFromUsage(tc.usage, tc.time, tc.cpus); got != tc.want {
				t.Fatalf("cpuPercentFromUsage() = %v; want %v", got, tc.want)
			}
		})
	}
}

func TestParseCPUSetCount(t *testing.T) {
	cases := map[string]int{
		"0-3":     4,
		"0,2,5":   3,
		"0-1,4-7": 6,
		"":        0,
		"garbage": 0,
	}
	for input, want := range cases {
		if got := parseCPUSetCount(input); got != want {
			t.Fatalf("parseCPUSetCount(%q) = %d; want %d", input, got, want)
		}
	}
}

func TestParseDUOutput(t *testing.T) {
	got, ok := parseDUOutput("1064900\t/\n")
	if !ok || got != 1 {
		t.Fatalf("parseDUOutput() = (%v, %v); want (1, true)", got, ok)
	}
	if _, ok := parseDUOutput("garbage\n"); ok {
		t.Fatal("expected malformed du output to be rejected")
	}
}

func TestCgroupStatValue(t *testing.T) {
	data := "usage_usec 12345\nuser_usec 5\ninactive_file 67890\n"
	if got := cgroupStatValue(data, "usage_usec"); got != 12345 {
		t.Fatalf("usage_usec = %d; want 12345", got)
	}
	if got := cgroupStatValue(data, "inactive_file"); got != 67890 {
		t.Fatalf("inactive_file = %d; want 67890", got)
	}
	if got := cgroupStatValue(data, "missing"); got != 0 {
		t.Fatalf("missing key = %d; want 0", got)
	}
}
