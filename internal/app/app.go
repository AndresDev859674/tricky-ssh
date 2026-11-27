// Package app implements the web-server entrypoint (formerly main.py/server.py).
package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

	"tricky-ssh/internal/audio"
	"tricky-ssh/internal/pty"
	"tricky-ssh/internal/server"
	"tricky-ssh/web"
)

type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }

func (s *stringList) Set(value string) error {
	*s = append(*s, value)
	return nil
}

type options struct {
	private     bool
	network     bool
	public      bool
	cloudflared bool
	sshServer   string
	sshUser     string
	sshKey      string
	sshOpts     stringList
	port        int
}

func printUsage(out io.Writer) {
	fmt.Fprintln(out, "Browser-based terminal interface for an OpenSSH server.")
	fmt.Fprintln(out)
	fmt.Fprintln(out, "Usage: tricky-ssh-server [OPTIONS]")
	fmt.Fprintln(out)
	fmt.Fprintln(out, "  --private             listen on 127.0.0.1 only")
	fmt.Fprintln(out, "  --network             listen on this machine's LAN/home IP address")
	fmt.Fprintln(out, "  --public              listen on all interfaces (0.0.0.0)")
	fmt.Fprintln(out, "  --cloudflared         bind locally and publish through a Cloudflare Tunnel")
	fmt.Fprintln(out, "  --ssh-server TARGET   [USER@]HOST[:PORT] SSH target (required)")
	fmt.Fprintln(out, "  --ssh-user USER       SSH user override")
	fmt.Fprintln(out, "  --ssh-key PATH        private key passed to ssh -i")
	fmt.Fprintln(out, "  --ssh-opt OPTION      extra ssh -o option, repeatable")
	fmt.Fprintln(out, "  --port PORT           web server port")
	fmt.Fprintln(out)
	fmt.Fprintln(out, "A mode (--private, --network, --public, or --cloudflared) and --ssh-server are both required.")
}

func envPort() (int, error) {
	for _, key := range []string{"TRICKY_PORT", "PORT"} {
		raw := os.Getenv(key)
		if raw == "" {
			continue
		}
		value, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil {
			return 0, fmt.Errorf("%s must be a number (got %q)", key, raw)
		}
		return value, nil
	}
	return 8000, nil
}

// shellSplit approximates shlex.split for TRICKY_SSH_OPTS, honoring single
// quotes, double quotes and backslash escapes.
func shellSplit(input string) ([]string, error) {
	args := make([]string, 0)
	var current strings.Builder
	var quote rune
	escaped := false
	started := false

	for _, r := range input {
		switch {
		case escaped:
			current.WriteRune(r)
			escaped = false
			started = true
		case r == '\\':
			if quote == '\'' {
				current.WriteRune(r)
			} else {
				escaped = true
			}
			started = true
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				current.WriteRune(r)
			}
			started = true
		case r == '\'' || r == '"':
			quote = r
			started = true
		case unicode.IsSpace(r):
			if started {
				args = append(args, current.String())
				current.Reset()
				started = false
			}
		default:
			current.WriteRune(r)
			started = true
		}
	}
	if escaped {
		return nil, fmt.Errorf("unterminated escape in TRICKY_SSH_OPTS")
	}
	if quote != 0 {
		return nil, fmt.Errorf("unterminated %c quote in TRICKY_SSH_OPTS", quote)
	}
	if started {
		args = append(args, current.String())
	}
	return args, nil
}

func parseOptions(args []string) (options, error) {
	var opts options
	port, err := envPort()
	if err != nil {
		return opts, err
	}
	opts.port = port

	opts.sshKey = os.Getenv("TRICKY_SSH_KEY")
	opts.sshOpts, err = shellSplit(os.Getenv("TRICKY_SSH_OPTS"))
	if err != nil {
		return opts, err
	}

	fs := flag.NewFlagSet("tricky-ssh-server", flag.ContinueOnError)
	// Keep flag's own output quiet so Main can print one consistent error and
	// usage block (including our custom validation errors).
	fs.SetOutput(io.Discard)
	fs.BoolVar(&opts.private, "private", false, "listen on 127.0.0.1 only")
	fs.BoolVar(&opts.network, "network", false, "listen on this machine's LAN/home IP address")
	fs.BoolVar(&opts.public, "public", false, "listen on all interfaces (0.0.0.0)")
	fs.BoolVar(&opts.cloudflared, "cloudflared", false, "publish through a Cloudflare Tunnel")
	fs.StringVar(&opts.sshServer, "ssh-server", "", "[USER@]HOST[:PORT] SSH target (required)")
	fs.StringVar(&opts.sshUser, "ssh-user", "", "SSH user (default: user in --ssh-server, TRICKY_SSH_USER, or current user)")
	fs.StringVar(&opts.sshKey, "ssh-key", opts.sshKey, "private key passed to ssh -i")
	fs.Var(&opts.sshOpts, "ssh-opt", "extra ssh -o option, repeatable (also TRICKY_SSH_OPTS)")
	fs.IntVar(&opts.port, "port", opts.port, "web server port")

	fs.Usage = func() { printUsage(fs.Output()) }

	if err := fs.Parse(args[1:]); err != nil {
		return opts, err
	}
	modes := 0
	for _, enabled := range []bool{opts.private, opts.network, opts.public, opts.cloudflared} {
		if enabled {
			modes++
		}
	}
	switch {
	case modes == 0:
		return opts, fmt.Errorf("one of --private, --network, --public, or --cloudflared is required")
	case modes > 1:
		return opts, fmt.Errorf("only one of --private, --network, --public, and --cloudflared may be used")
	case opts.sshServer == "":
		return opts, fmt.Errorf("--ssh-server is required")
	case opts.port < 1 || opts.port > 65535:
		return opts, fmt.Errorf("--port must be between 1 and 65535 (got %d)", opts.port)
	}
	return opts, nil
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func parsePort(value string) (int, error) {
	port, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		return 0, fmt.Errorf("invalid SSH port: %q", value)
	}
	if port < 1 || port > 65535 {
		return 0, fmt.Errorf("SSH port out of range: %d", port)
	}
	return port, nil
}

// parseSSHServer parses [USER@]HOST[:PORT], including [IPv6]:PORT form.
func parseSSHServer(value string) (host string, port int, user string, err error) {
	raw := strings.TrimSpace(value)
	if raw == "" {
		return "", 0, "", fmt.Errorf("SSH server must not be empty")
	}
	if at := strings.LastIndex(raw, "@"); at >= 0 {
		user, raw = raw[:at], raw[at+1:]
		if user == "" || raw == "" {
			return "", 0, "", fmt.Errorf("invalid SSH server %q; expected [USER@]HOST[:PORT]", value)
		}
	}
	if strings.HasPrefix(raw, "[") {
		end := strings.Index(raw, "]")
		if end < 0 {
			return "", 0, "", fmt.Errorf("invalid SSH server %q; expected [IPv6]:PORT", value)
		}
		host = raw[1:end]
		rest := raw[end+1:]
		if rest == "" {
			if host == "" {
				return "", 0, "", fmt.Errorf("SSH server host must not be empty")
			}
			return host, 0, user, nil
		}
		if !strings.HasPrefix(rest, ":") {
			return "", 0, "", fmt.Errorf("invalid SSH server %q; expected [IPv6]:PORT", value)
		}
		port, err = parsePort(rest[1:])
		if err != nil {
			return "", 0, "", err
		}
		return host, port, user, nil
	}
	if strings.Count(raw, ":") > 1 {
		return raw, 0, user, nil
	}
	if colon := strings.LastIndex(raw, ":"); colon >= 0 && allDigits(raw[colon+1:]) {
		host = raw[:colon]
		if host == "" {
			return "", 0, "", fmt.Errorf("invalid SSH server %q; missing host", value)
		}
		port, err = parsePort(raw[colon+1:])
		if err != nil {
			return "", 0, "", err
		}
		return host, port, user, nil
	}
	return raw, 0, user, nil
}

func getLocalIP() string {
	candidates := make([]string, 0, 2)
	if conn, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 80}); err == nil {
		if addr, ok := conn.LocalAddr().(*net.UDPAddr); ok && addr.IP != nil {
			candidates = append(candidates, addr.IP.String())
		}
		_ = conn.Close()
	}
	if hostname, err := os.Hostname(); err == nil {
		if ips, err := net.LookupIP(hostname); err == nil {
			for _, ip := range ips {
				if ip.To4() != nil {
					candidates = append(candidates, ip.String())
				}
			}
		}
	}
	for _, ip := range candidates {
		if ip == "" || ip == "0.0.0.0" || strings.HasPrefix(ip, "127.") || strings.HasPrefix(ip, "169.254.") {
			continue
		}
		return ip
	}
	return ""
}

func getPublicIP() string {
	client := &http.Client{Timeout: 5 * time.Second}
	for _, endpoint := range []string{
		"https://api.ipify.org",
		"https://ifconfig.me/ip",
		"https://icanhazip.com",
	} {
		req, err := http.NewRequest(http.MethodGet, endpoint, nil)
		if err != nil {
			continue
		}
		req.Header.Set("User-Agent", "tricky-ssh")
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		if err != nil {
			continue
		}
		if ip := strings.TrimSpace(string(body)); ip != "" {
			return ip
		}
	}
	return ""
}

func defaultSSHUser() string {
	if current, err := user.Current(); err == nil && current.Username != "" {
		return current.Username
	}
	return "root"
}

// Main runs the web server and returns a process exit code.
func Main(args []string) int {
	opts, err := parseOptions(args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			printUsage(os.Stdout)
			return 0
		}
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		printUsage(os.Stderr)
		return 2
	}

	if _, err := exec.LookPath("ssh"); err != nil {
		fmt.Fprintln(os.Stderr, "error: OpenSSH client 'ssh' not found; install openssh-client")
		return 1
	}
	if opts.sshKey != "" {
		info, err := os.Stat(opts.sshKey)
		if err != nil || !info.Mode().IsRegular() {
			fmt.Fprintf(os.Stderr, "error: SSH key not found: %s\n", opts.sshKey)
			return 1
		}
	}

	var bindHost, modeLabel string
	switch {
	case opts.private:
		bindHost = "127.0.0.1"
		modeLabel = "private (loopback only)"
	case opts.network:
		bindHost = os.Getenv("TRICKY_NETWORK_HOST")
		if bindHost == "" {
			bindHost = getLocalIP()
		}
		if bindHost == "" {
			fmt.Fprintln(os.Stderr, "error: could not detect a local network address for --network; set TRICKY_NETWORK_HOST or use --private/--public/--cloudflared")
			return 1
		}
		modeLabel = fmt.Sprintf("network (LAN address %s)", bindHost)
	case opts.cloudflared:
		bindHost = "127.0.0.1"
		modeLabel = "Cloudflare Tunnel (loopback only)"
	default:
		bindHost = "0.0.0.0"
		modeLabel = "public (all interfaces)"
	}

	sshHost, sshPort, serverUser, err := parseSSHServer(opts.sshServer)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 2
	}
	sshUser := opts.sshUser
	if sshUser == "" {
		sshUser = serverUser
	}
	if sshUser == "" {
		sshUser = os.Getenv("TRICKY_SSH_USER")
	}
	if sshUser == "" {
		sshUser = defaultSSHUser()
	}

	targetPort := sshPort
	if targetPort == 0 {
		targetPort = 22
	}
	keyPath := opts.sshKey
	if keyPath != "" {
		if abs, err := filepath.Abs(keyPath); err == nil {
			keyPath = abs
		}
	}
	manager := pty.NewManager()
	manager.ConfigureSSH(&pty.SSHTarget{
		Host:    sshHost,
		Port:    targetPort,
		User:    sshUser,
		Key:     keyPath,
		Options: opts.sshOpts,
	})

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	sound := audio.New(audio.ConfigFromEnv())
	sound.Start(ctx)

	destination := sshHost
	if sshUser != "" {
		destination = sshUser + "@" + sshHost
	}
	if sshPort != 0 {
		destination += fmt.Sprintf(":%d", sshPort)
	}

	address := net.JoinHostPort(bindHost, strconv.Itoa(opts.port))
	listener, err := net.Listen("tcp", address)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: could not listen on %s: %v\n", address, err)
		return 1
	}

	var tunnel *cloudflaredTunnel
	var tunnelURL string
	if opts.cloudflared {
		tunnel, tunnelURL, err = startCloudflared(ctx, fmt.Sprintf("http://127.0.0.1:%d", opts.port))
		if err != nil {
			_ = listener.Close()
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
	}

	fmt.Printf("tricky-ssh listening on http://%s:%d\n", bindHost, opts.port)
	fmt.Printf("mode: %s\n", modeLabel)
	fmt.Printf("SSH target: %s\n", destination)
	switch {
	case opts.network:
		fmt.Println("Reachable from devices on the same network.")
	case opts.public:
		if ip := getPublicIP(); ip != "" {
			fmt.Printf("Detected public IP: %s\n", ip)
		}
	case opts.cloudflared:
		fmt.Printf("Cloudflare Tunnel: %s\n", tunnelURL)
		fmt.Println("Your IP address is not exposed; share the tunnel URL above.")
	}
	fmt.Println("Press Ctrl+C to stop.")

	httpd := &http.Server{Handler: server.New(manager, []byte(web.Page), sound)}
	var tunnelDone <-chan struct{}
	if tunnel != nil {
		tunnelDone = tunnel.done
	}
	go func() {
		select {
		case <-ctx.Done():
		case <-tunnelDone:
			fmt.Fprintln(os.Stderr, "cloudflared tunnel exited; shutting down web server")
		}
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpd.Shutdown(shutdownCtx)
	}()

	if err := httpd.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	if tunnel != nil {
		_ = tunnel.Wait()
	}
	return 0
}
