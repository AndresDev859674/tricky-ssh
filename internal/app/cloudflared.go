package app

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
)

var (
	cloudflareURLPattern = regexp.MustCompile(`https://[A-Za-z0-9.-]+\.trycloudflare\.com(?:/[^\s]*)?`)
	ansiEscapePattern    = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)
)

type cloudflaredTunnel struct {
	cmd     *exec.Cmd
	urls    chan string
	done    chan struct{}
	waitErr chan error
	lines   []string
}

func cloudflaredBinary() string {
	if bin := strings.TrimSpace(os.Getenv("TRICKY_CLOUDFLARED_BIN")); bin != "" {
		return bin
	}
	return "cloudflared"
}

func cloudflaredArgs(localURL string, extra []string) []string {
	args := []string{"tunnel", "--no-autoupdate", "--url", localURL}
	return append(args, extra...)
}

func findCloudflareURL(line string) string {
	return cloudflareURLPattern.FindString(ansiEscapePattern.ReplaceAllString(line, ""))
}

func (t *cloudflaredTunnel) scan(output io.Reader) {
	defer close(t.done)
	scanner := bufio.NewScanner(output)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	for scanner.Scan() {
		line := scanner.Text()
		t.lines = append(t.lines, line)
		if len(t.lines) > 12 {
			t.lines = t.lines[len(t.lines)-12:]
		}
		if url := findCloudflareURL(line); url != "" {
			select {
			case t.urls <- url:
			default:
			}
		}
	}
}

func (t *cloudflaredTunnel) diagnostics() string {
	if len(t.lines) == 0 {
		return ""
	}
	return "\ncloudflared output:\n" + strings.Join(t.lines, "\n")
}

// startCloudflared exposes the loopback listener through a quick Cloudflare
// Tunnel. It waits until cloudflared prints its public URL so the caller can
// show it to the user.
func startCloudflared(ctx context.Context, localURL string) (*cloudflaredTunnel, string, error) {
	bin := cloudflaredBinary()
	if _, err := exec.LookPath(bin); err != nil {
		return nil, "", fmt.Errorf("cloudflared not found (%s); install cloudflared or set TRICKY_CLOUDFLARED_BIN", bin)
	}
	extra, err := shellSplit(os.Getenv("TRICKY_CLOUDFLARED_ARGS"))
	if err != nil {
		return nil, "", fmt.Errorf("invalid TRICKY_CLOUDFLARED_ARGS: %w", err)
	}

	cmd := exec.CommandContext(ctx, bin, cloudflaredArgs(localURL, extra)...)
	outputReader, outputWriter := io.Pipe()
	cmd.Stdout = outputWriter
	cmd.Stderr = outputWriter
	if err := cmd.Start(); err != nil {
		_ = outputReader.Close()
		_ = outputWriter.Close()
		return nil, "", fmt.Errorf("could not start cloudflared: %w", err)
	}

	tunnel := &cloudflaredTunnel{
		cmd:     cmd,
		urls:    make(chan string, 1),
		done:    make(chan struct{}),
		waitErr: make(chan error, 1),
	}
	go tunnel.scan(outputReader)
	go func() {
		err := cmd.Wait()
		_ = outputWriter.CloseWithError(err)
		tunnel.waitErr <- err
	}()

	select {
	case url := <-tunnel.urls:
		return tunnel, url, nil
	case <-tunnel.done:
		waitErr := <-tunnel.waitErr
		if waitErr == nil {
			waitErr = fmt.Errorf("exited before reporting a tunnel URL")
		}
		return nil, "", fmt.Errorf("cloudflared failed: %w%s", waitErr, tunnel.diagnostics())
	case <-ctx.Done():
		_ = cmd.Process.Kill()
		<-tunnel.done
		<-tunnel.waitErr
		return nil, "", ctx.Err()
	}
}

// Wait reaps the cloudflared process after its output has been drained.
func (t *cloudflaredTunnel) Wait() error {
	<-t.done
	return <-t.waitErr
}
