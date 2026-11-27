package app

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestParseOptionsCloudflared(t *testing.T) {
	t.Setenv("TRICKY_PORT", "8000")
	t.Setenv("TRICKY_SSH_OPTS", "")
	t.Setenv("TRICKY_SSH_KEY", "")

	opts, err := parseOptions([]string{"cmd", "--cloudflared", "--ssh-server", "localhost:22"})
	if err != nil {
		t.Fatal(err)
	}
	if !opts.cloudflared || opts.private || opts.network || opts.public {
		t.Fatalf("unexpected mode flags: %+v", opts)
	}
	if _, err := parseOptions([]string{"cmd", "--cloudflared", "--public", "--ssh-server", "localhost"}); err == nil {
		t.Fatal("expected conflicting modes to fail")
	}
}

func TestCloudflaredArgsAndURL(t *testing.T) {
	got := cloudflaredArgs("http://127.0.0.1:8000", []string{"--edge", "us"})
	want := []string{"tunnel", "--no-autoupdate", "--url", "http://127.0.0.1:8000", "--edge", "us"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("args = %q, want %q", got, want)
	}
	line := "\x1b[32mINFO\x1b[0m | https://abc-def.trycloudflare.com | https://other.example.com"
	if url := findCloudflareURL(line); url != "https://abc-def.trycloudflare.com" {
		t.Fatalf("URL = %q, want the trycloudflare.com URL", url)
	}
}

func TestStartCloudflaredDetectsURL(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "cloudflared")
	body := "#!/bin/sh\necho 'INF | https://test-tunnel.trycloudflare.com |'\nexec sleep 30\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TRICKY_CLOUDFLARED_BIN", script)
	t.Setenv("TRICKY_CLOUDFLARED_ARGS", "")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tunnel, url, err := startCloudflared(ctx, "http://127.0.0.1:8000")
	if err != nil {
		t.Fatal(err)
	}
	if url != "https://test-tunnel.trycloudflare.com" {
		t.Fatalf("URL = %q, want test tunnel URL", url)
	}

	done := make(chan error, 1)
	go func() { done <- tunnel.Wait() }()
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("cloudflared did not stop after context cancellation")
	}
}
