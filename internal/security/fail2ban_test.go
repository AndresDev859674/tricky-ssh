package security

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestStartFail2banSkipsWithoutBinaries(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	root := t.TempDir()
	active, detail := StartFail2ban(context.Background(), filepath.Join(root, "auth.log"), filepath.Join(root, "fail2ban"))
	if active {
		t.Fatalf("expected fail2ban to be skipped, got: %s", detail)
	}
	if !strings.Contains(detail, "not found") {
		t.Fatalf("expected a 'not found' skip reason, got: %s", detail)
	}
}
