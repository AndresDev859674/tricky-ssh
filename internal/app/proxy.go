package app

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// proxyService describes an optional layer in front of the web interface.
// "onion" starts a Tor hidden service; "custom" only validates and displays a
// URL supplied through TRICKY_PROXY_URL.
type proxyService struct {
	mode string
	url  string
	done <-chan struct{}
}

func startProxy(ctx context.Context, mode string, port int, customURL string) (*proxyService, error) {
	switch mode {
	case "":
		return nil, nil
	case "custom":
		url := strings.TrimSpace(customURL)
		if url == "" {
			return nil, fmt.Errorf("--proxy custom requires TRICKY_PROXY_URL")
		}
		return &proxyService{mode: mode, url: url}, nil
	case "onion":
		return startOnionProxy(ctx, port)
	default:
		return nil, fmt.Errorf("invalid --proxy %q; use onion or custom", mode)
	}
}

func startOnionProxy(ctx context.Context, port int) (*proxyService, error) {
	torBinary, err := exec.LookPath("tor")
	if err != nil {
		return nil, fmt.Errorf("--proxy onion requires the tor binary; install tor or use --proxy custom")
	}

	dir, err := os.MkdirTemp("", "tricky-ssh-tor-")
	if err != nil {
		return nil, fmt.Errorf("could not create Tor data directory: %w", err)
	}
	hiddenDir := filepath.Join(dir, "hidden_service")
	if err := os.MkdirAll(hiddenDir, 0o700); err != nil {
		_ = os.RemoveAll(dir)
		return nil, fmt.Errorf("could not create Tor hidden service directory: %w", err)
	}

	var torrc strings.Builder
	fmt.Fprintf(&torrc, "DataDirectory %s\n", filepath.Join(dir, "data"))
	fmt.Fprintf(&torrc, "HiddenServiceDir %s\n", hiddenDir)
	fmt.Fprintf(&torrc, "HiddenServicePort 80 127.0.0.1:%d\n", port)
	torrc.WriteString("SocksPort 0\n")
	torrc.WriteString("Log notice stdout\n")
	if os.Geteuid() == 0 {
		torrc.WriteString("User root\n")
	}
	configPath := filepath.Join(dir, "torrc")
	if err := os.WriteFile(configPath, []byte(torrc.String()), 0o600); err != nil {
		_ = os.RemoveAll(dir)
		return nil, fmt.Errorf("could not write Tor configuration: %w", err)
	}

	cmd := exec.CommandContext(ctx, torBinary, "-f", configPath)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		_ = os.RemoveAll(dir)
		return nil, fmt.Errorf("could not start tor: %w", err)
	}

	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		_ = os.RemoveAll(dir)
		close(done)
	}()

	hostnamePath := filepath.Join(hiddenDir, "hostname")
	var hostname []byte
	for i := 0; i < 300; i++ {
		hostname, err = os.ReadFile(hostnamePath)
		if err == nil && strings.HasSuffix(strings.TrimSpace(string(hostname)), ".onion") {
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-done:
			return nil, fmt.Errorf("tor exited before publishing the onion address")
		case <-time.After(100 * time.Millisecond):
		}
	}
	if err != nil || !strings.HasSuffix(strings.TrimSpace(string(hostname)), ".onion") {
		return nil, fmt.Errorf("tor did not create an onion address; check tor logs")
	}
	return &proxyService{mode: "onion", url: "http://" + strings.TrimSpace(string(hostname)), done: done}, nil
}
