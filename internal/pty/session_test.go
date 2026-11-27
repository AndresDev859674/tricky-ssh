package pty

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tricky-ssh/internal/security"
)

func TestSessionMiningMatchBlocksOnce(t *testing.T) {
	s := &session{sid: "mining-test", guard: security.NewMiningGuard()}
	if match := s.miningMatch([]byte("xmrig -o pool.minexmr.com:4444")); match == "" {
		t.Fatal("expected a mining match")
	}
	if match := s.miningMatch([]byte("stratum+tcp://xmr.pool.example:3333")); match != "" {
		t.Fatalf("expected only the first match to be reported, got %q", match)
	}
}

func TestIncrementalDecoder(t *testing.T) {
	decoder := &incrementalDecoder{}
	if got := decoder.Decode([]byte("a\xe2\x82")); got != "a" {
		t.Fatalf("partial sequence decoded early as %q", got)
	}
	if got := decoder.Decode([]byte("\xac b")); got != "\u20ac b" {
		t.Fatalf("completed sequence decoded as %q", got)
	}

	invalid := &incrementalDecoder{}
	if got := invalid.Decode([]byte{0xff}); got != "\uFFFD" {
		t.Fatalf("invalid byte decoded as %q", got)
	}

	truncated := &incrementalDecoder{}
	truncated.Decode([]byte{0xe2, 0x82})
	if got := truncated.Final(); got != "\uFFFD" {
		t.Fatalf("truncated sequence finalized as %q", got)
	}
}

func TestSessionEcho(t *testing.T) {
	// Use a minimal PATH so the test shell is /bin/sh instead of the user's
	// interactive fish setup (which may draw a fastfetch screen and wait for
	// terminal capability responses).
	dir := t.TempDir()
	shPath, err := exec.LookPath("sh")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(shPath, filepath.Join(dir, "sh")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)

	session, err := newSession("test-echo", nil, 80, 24, "", buildEnv())
	if err != nil {
		t.Fatal(err)
	}
	defer session.Destroy()

	time.Sleep(100 * time.Millisecond)
	if !session.WriteInput([]byte("echo TRICKY_PTY_OK\n")) {
		t.Fatal("could not write to PTY")
	}

	deadline := time.Now().Add(3 * time.Second)
	collected := ""
	for time.Now().Before(deadline) {
		text, _ := session.ReadOutput(100 * time.Millisecond)
		collected += text
		if strings.Contains(collected, "TRICKY_PTY_OK") {
			return
		}
	}
	t.Fatalf("PTY output did not contain marker: %q", collected)
}
