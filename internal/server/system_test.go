package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestSystemEndpoint(t *testing.T) {
	srv := New(nil, nil, nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/system", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var specs systemSpecsPayload
	if err := json.Unmarshal(rec.Body.Bytes(), &specs); err != nil {
		t.Fatal(err)
	}
	if specs.CPU == "" || specs.MemoryTotal == "" || len(specs.GPUs) == 0 {
		t.Fatalf("incomplete system specs: %+v", specs)
	}
}

func TestParseCPUInfo(t *testing.T) {
	cpuinfo := "processor\t: 0\nmodel name\t: Test CPU @ 3.00GHz\ncpu cores\t: 4\n" +
		"processor\t: 1\nmodel name\t: Test CPU @ 3.00GHz\ncpu cores\t: 4\n"
	name, cores := parseCPUInfo(cpuinfo)
	if name != "Test CPU @ 3.00GHz" || cores != 4 {
		t.Fatalf("cpu = (%q, %d), want test CPU with 4 cores", name, cores)
	}
}

func TestParseOSReleaseAndMemory(t *testing.T) {
	if got := parseOSRelease("NAME=Test\nPRETTY_NAME=\"Test Linux 1.0\"\n"); got != "Test Linux 1.0" {
		t.Fatalf("OS = %q, want Test Linux 1.0", got)
	}
	if got := memTotalBytesFromFile("MemTotal:       16384000 kB\nMemFree:         1024000 kB\n"); got != 16384000*1024 {
		t.Fatalf("memory bytes = %d, want %d", got, uint64(16384000)*1024)
	}
}

func TestParseLSPciGPUs(t *testing.T) {
	output := "00:02.0 VGA compatible controller [0300]: Intel Corporation Test GPU [8086:1234]\n" +
		"\tKernel driver in use: i915\n" +
		"01:00.0 3D controller [0302]: NVIDIA Corporation Test RTX [10de:0001]\n" +
		"\tKernel driver in use: nvidia\n"
	got := parseLSPciGPUs(output)
	want := []string{
		"Intel Corporation Test GPU [8086:1234] (driver: i915)",
		"NVIDIA Corporation Test RTX [10de:0001] (driver: nvidia)",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("GPUs = %q, want %q", got, want)
	}
}

func TestDriverGroups(t *testing.T) {
	groups := driverGroups([]string{"amdgpu", "drm", "ext4", "i915", "iwlwifi", "nvme"})
	if len(groups) != 4 {
		t.Fatalf("got %d driver groups, want 4", len(groups))
	}
	if !reflect.DeepEqual(groups[0].Modules, []string{"amdgpu", "drm", "i915"}) {
		t.Fatalf("graphics drivers = %q", groups[0].Modules)
	}
	if !reflect.DeepEqual(groups[1].Modules, []string{"ext4", "nvme"}) {
		t.Fatalf("storage drivers = %q", groups[1].Modules)
	}
}
