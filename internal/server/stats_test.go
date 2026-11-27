package server

import (
	"reflect"
	"testing"
)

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
