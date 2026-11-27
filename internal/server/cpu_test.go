package server

import "testing"

func TestParseCPUStatLine(t *testing.T) {
	line := "cpu  100 20 30 700 50 5 6 7 8 9"
	got, ok := parseCPUStatLine(line)
	if !ok {
		t.Fatal("expected aggregate cpu line to parse")
	}
	// Every field after "cpu" contributes to total time.
	if want := uint64(100 + 20 + 30 + 700 + 50 + 5 + 6 + 7 + 8 + 9); got.total != want {
		t.Fatalf("total = %d; want %d", got.total, want)
	}
	// htop treats idle and iowait as idle for the aggregate bar.
	if want := uint64(700 + 50); got.idle != want {
		t.Fatalf("idle = %d; want %d", got.idle, want)
	}
	if _, ok := parseCPUStatLine("cpu0 1 2 3 4"); ok {
		t.Fatal("per-core lines must not be mistaken for the aggregate")
	}
	if _, ok := parseCPUStatLine("intr 123 4 5"); ok {
		t.Fatal("non-cpu lines must be rejected")
	}
}

func TestCPUPercentFromSamples(t *testing.T) {
	cases := []struct {
		name string
		prev cpuStatSample
		next cpuStatSample
		want float64
		ok   bool
	}{
		{"baseline", cpuStatSample{}, cpuStatSample{total: 100, idle: 50}, 0, false},
		{"all cores busy", cpuStatSample{total: 100, idle: 50}, cpuStatSample{total: 500, idle: 50}, 100, true},
		{"half busy", cpuStatSample{total: 100, idle: 50}, cpuStatSample{total: 500, idle: 250}, 50, true},
		{"idle only", cpuStatSample{total: 100, idle: 50}, cpuStatSample{total: 300, idle: 250}, 0, true},
		{"counter reset", cpuStatSample{total: 500, idle: 100}, cpuStatSample{total: 200, idle: 50}, 0, true},
		{"zero elapsed", cpuStatSample{total: 100, idle: 50}, cpuStatSample{total: 100, idle: 50}, 0, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := cpuPercentFromSamples(tc.prev, tc.next)
			if ok != tc.ok || got != tc.want {
				t.Fatalf("cpuPercentFromSamples() = (%v, %v); want (%v, %v)", got, ok, tc.want, tc.ok)
			}
		})
	}
}
