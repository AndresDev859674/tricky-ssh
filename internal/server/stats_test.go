package server

import (
	"reflect"
	"testing"
)

func TestHtopMemoryUsed(t *testing.T) {
	// Values are MB, as returned by parseMeminfo().
	mem := meminfoSample{total: 9633, avail: 3470, free: 200, buffers: 216, cached: 3400}
	if got, want := htopMemoryUsed(mem), 9633-200-216-3400; got != want {
		t.Fatalf("htopMemoryUsed() = %d; want %d", got, want)
	}
	// Fall back to total - available when buffers/cache exceed free memory.
	mem = meminfoSample{total: 1000, avail: 300, free: 100, buffers: 900, cached: 900}
	if got, want := htopMemoryUsed(mem), 700; got != want {
		t.Fatalf("htopMemoryUsed() fallback = %d; want %d", got, want)
	}
	if got := htopMemoryUsed(meminfoSample{}); got != 0 {
		t.Fatalf("empty meminfo = %d; want 0", got)
	}
}

func TestSplitFieldsMax(t *testing.T) {
	got := splitFieldsMax("  123 user 1.0 2.0 my command  ", 4)
	want := []string{"123", "user", "1.0", "2.0", "my command"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	if fields := splitFieldsMax("123 user 1.0", 4); len(fields) != 3 {
		t.Fatalf("short line produced %d fields: %q", len(fields), fields)
	}
}
