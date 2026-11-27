package security

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const fail2banJail = "tricky-sshd"

// StartFail2ban enables a local sshd jail when fail2ban is installed. It is
// intentionally non-fatal: a missing package, an unwritable config directory
// or an existing service that cannot be reloaded are reported to the caller
// but never stop the web server from starting.
func StartFail2ban(ctx context.Context, logPath, configDir string) (bool, string) {
	client, err := exec.LookPath("fail2ban-client")
	if err != nil {
		return false, "fail2ban-client not found; skipped"
	}
	serverBin, err := exec.LookPath("fail2ban-server")
	if err != nil {
		return false, "fail2ban-server not found; skipped"
	}

	if configDir == "" {
		configDir = "/etc/fail2ban"
	}
	if logPath == "" {
		logPath = "/var/log/auth.log"
	}
	jailDir := filepath.Join(configDir, "jail.d")
	if err := os.MkdirAll(jailDir, 0o755); err != nil {
		return false, fmt.Sprintf("cannot create %s: %v; skipped", jailDir, err)
	}
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err == nil {
		if log, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o640); err == nil {
			_ = log.Close()
		}
	}

	config := fmt.Sprintf(`# Managed by tricky-ssh.
[%s]
enabled  = true
port     = ssh
filter   = sshd
logpath  = %s
backend  = auto
maxretry = 3
findtime = 600
bantime  = 3600
`, fail2banJail, logPath)
	if err := os.WriteFile(filepath.Join(jailDir, "tricky-ssh.conf"), []byte(config), 0o644); err != nil {
		return false, fmt.Sprintf("cannot write fail2ban jail: %v; skipped", err)
	}

	if _, err := fail2banCommand(client, configDir, "ping"); err != nil {
		cmd := exec.CommandContext(ctx, serverBin, "-c", configDir, "-b", "-x")
		if out, err := cmd.CombinedOutput(); err != nil {
			return false, fmt.Sprintf("could not start fail2ban-server: %v: %s", err, strings.TrimSpace(string(out)))
		}
		ready := false
		for i := 0; i < 50; i++ {
			if _, err := fail2banCommand(client, configDir, "ping"); err == nil {
				ready = true
				break
			}
			select {
			case <-ctx.Done():
				return false, "startup cancelled while waiting for fail2ban"
			case <-time.After(100 * time.Millisecond):
			}
		}
		if !ready {
			return false, "fail2ban-server did not become ready; skipped"
		}
	}

	if out, err := fail2banCommand(client, configDir, "-q", "reload"); err != nil {
		return false, fmt.Sprintf("fail2ban reload failed: %v: %s", err, strings.TrimSpace(out))
	}
	if out, err := fail2banCommand(client, configDir, "-q", "start", fail2banJail); err != nil {
		return false, fmt.Sprintf("fail2ban jail start failed: %v: %s", err, strings.TrimSpace(out))
	}
	return true, fmt.Sprintf("jail %s active (log: %s)", fail2banJail, logPath)
}

func fail2banCommand(binary, configDir string, args ...string) (string, error) {
	cmd := exec.Command(binary, append([]string{"-c", configDir}, args...)...)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}
