// Package pty manages the interactive sessions behind the web terminal.
// It is a direct port of src/pty.py.
package pty

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

var logMu sync.Mutex

func logf(format string, args ...any) {
	logMu.Lock()
	defer logMu.Unlock()
	ts := time.Now().UTC().Format("2006-01-02 15:04:05")
	fmt.Fprintf(os.Stderr, "[%sZ] [pty] %s\n", ts, fmt.Sprintf(format, args...))
}

// SSHTarget describes the OpenSSH server new sessions connect to.
type SSHTarget struct {
	Host    string
	Port    int
	User    string
	Key     string
	Options []string

	// BlockMining enables detection of cryptomining traffic in PTY sessions.
	BlockMining bool
}

func (t *SSHTarget) String() string {
	if t == nil {
		return ""
	}
	destination := t.Host
	if t.User != "" {
		destination = t.User + "@" + t.Host
	}
	return fmt.Sprintf("%s:%d", destination, t.Port)
}

// WorkspaceDir is the starting directory of new sessions.
func WorkspaceDir() string {
	for _, key := range []string{"TRICKY_WORKSPACE", "GITHUB_WORKSPACE", "FORGEJO_WORKSPACE"} {
		if v := os.Getenv(key); v != "" {
			return v
		}
	}
	wd, err := os.Getwd()
	if err != nil {
		return "."
	}
	return wd
}

func buildEnv() []string {
	values := make(map[string]string)
	for _, entry := range os.Environ() {
		if i := strings.IndexByte(entry, '='); i > 0 {
			values[entry[:i]] = entry[i+1:]
		}
	}

	values["TERM"] = "xterm-256color"
	values["COLORTERM"] = "truecolor"
	// Force UTF-8 so shells and prompts can emit powerline/Nerd Font glyphs.
	locale := values["LC_ALL"]
	if locale == "" {
		locale = values["LANG"]
	}
	if !strings.Contains(strings.ToUpper(strings.ReplaceAll(locale, "-", "")), "UTF") {
		values["LANG"] = "C.UTF-8"
		values["LC_ALL"] = "C.UTF-8"
	} else {
		values["LANG"] = locale
		values["LC_ALL"] = locale
	}
	values["PYTHONIOENCODING"] = "utf-8"
	values["LESSCHARSET"] = "utf-8"
	values["XDG_RUNTIME_DIR"] = "/tmp/runtime-root"
	values["PULSE_SERVER"] = "unix:/tmp/runtime-root/pulse/native"
	values["fish_greeting"] = ""
	values["ESCDELAY"] = "25"
	if os.Getenv("GITHUB_ACTIONS") != "" {
		values["GITHUB_ACTIONS"] = "true"
	}

	out := make([]string, 0, len(values))
	for k, v := range values {
		out = append(out, k+"="+v)
	}
	return out
}

func pathExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func resolveShell() []string {
	candidates := [][]string{
		{"fish", "--init-command", "set -g fish_greeting ''"},
		{"bash", "--noprofile", "--norc"},
		{"sh"},
	}
	for _, cmd := range candidates {
		if _, err := exec.LookPath(cmd[0]); err == nil {
			return cmd
		}
	}
	for _, cmd := range candidates {
		for _, p := range []string{"/usr/bin/" + cmd[0], "/bin/" + cmd[0]} {
			if pathExists(p) {
				return cmd
			}
		}
	}
	return []string{"sh"}
}

func resolveCommand(target *SSHTarget) ([]string, error) {
	if target == nil {
		return resolveShell(), nil
	}
	if _, err := exec.LookPath("ssh"); err != nil {
		return nil, fmt.Errorf("OpenSSH client 'ssh' not found; install openssh-client")
	}
	cmd := []string{"ssh", "-tt", "-o", "ServerAliveInterval=30"}
	if target.Port != 0 {
		port := target.Port
		if port == 0 {
			port = 22
		}
		cmd = append(cmd, "-p", fmt.Sprintf("%d", port))
	}
	if target.Key != "" {
		cmd = append(cmd, "-i", target.Key)
	}
	for _, option := range target.Options {
		cmd = append(cmd, "-o", option)
	}
	destination := target.Host
	if target.User != "" {
		destination = target.User + "@" + target.Host
	}
	return append(cmd, destination), nil
}
