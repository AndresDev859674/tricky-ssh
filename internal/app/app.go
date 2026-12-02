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

	"tricky-ssh/internal/approval"
	"tricky-ssh/internal/audio"
	"tricky-ssh/internal/console"
	"tricky-ssh/internal/pty"
	"tricky-ssh/internal/security"
	"tricky-ssh/internal/server"
	"tricky-ssh/web"
)

type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }

func (s *stringList) Set(value string) error {
	*s = append(*s, value)
	return nil
}

// trackedValue records whether a flag was supplied explicitly so --secure can
// supply defaults without overwriting a user's explicit choices.
type trackedString struct {
	value string
	set   bool
}

func (s *trackedString) String() string { return s.value }
func (s *trackedString) Set(value string) error {
	s.value = value
	s.set = true
	return nil
}

type trackedBool struct {
	value bool
	set   bool
}

func (b *trackedBool) String() string   { return strconv.FormatBool(b.value) }
func (b *trackedBool) IsBoolFlag() bool { return true }
func (b *trackedBool) Set(value string) error {
	parsed, err := parseBoolValue(value)
	if err != nil {
		return err
	}
	b.value = parsed
	b.set = true
	return nil
}

type options struct {
	private       bool
	network       bool
	public        bool
	cloudflared   bool
	sshServer     string
	sshUser       string
	sshKey        string
	sshOpts       stringList
	port          int
	welcome       bool
	ownerApproval trackedBool

	secure      trackedBool
	passAuth    trackedString
	noRoot      trackedBool
	fail2ban    trackedBool
	blockMining trackedBool
	proxy       trackedString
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
	fmt.Fprintln(out, "  --welcome             show welcome menu in browser")
	fmt.Fprintln(out)
	fmt.Fprintln(out, "Security options (secure hardening is enabled by default):")
	fmt.Fprintln(out, "  --secure[=BOOL]       master switch for root/fail2ban/mining hardening")
	fmt.Fprintln(out, "  --pass-auth yes|no    allow or disable SSH password authentication (default: yes)")
	fmt.Fprintln(out, "  --password-authentication yes|no   alias for --pass-auth")
	fmt.Fprintln(out, "  --no-root             refuse to log in as root (also sets PermitRootLogin no)")
	fmt.Fprintln(out, "  --fail2ban[=BOOL]     start a local sshd fail2ban jail when fail2ban is installed")
	fmt.Fprintln(out, "  --block-mining[=BOOL] block cryptomining traffic and SSH forwarding in sessions")
	fmt.Fprintln(out, "  --proxy onion|custom   publish the web UI as a Tor onion service or via TRICKY_PROXY_URL")
	fmt.Fprintln(out)
	fmt.Fprintln(out, "Access control:")
	fmt.Fprintln(out, "  --owner-approval[=BOOL]  require the owner to approve each new browser client")
	fmt.Fprintln(out, "  --require-approval       alias for --owner-approval")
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

func parseBoolValue(raw string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "on":
		return true, nil
	case "0", "false", "no", "off":
		return false, nil
	default:
		return false, fmt.Errorf("expected yes/no, true/false, 1/0 or on/off (got %q)", raw)
	}
}

func envBool(key string, fallback bool) (bool, error) {
	raw := os.Getenv(key)
	if raw == "" {
		return fallback, nil
	}
	return parseBoolValue(raw)
}

func envPassAuth(fallback string) (string, error) {
	raw := strings.ToLower(strings.TrimSpace(os.Getenv("TRICKY_PASS_AUTH")))
	if raw == "" {
		return fallback, nil
	}
	switch raw {
	case "yes", "no":
		return raw, nil
	default:
		return "", fmt.Errorf("TRICKY_PASS_AUTH must be yes or no (got %q)", raw)
	}
}

// secureDefaults derives the hardening defaults from --secure's value.
// Password authentication stays enabled by default; use --pass-auth=no to
// require key-based login.
func secureDefaults(secure bool) (passAuth string, noRoot, fail2ban, blockMining bool) {
	if secure {
		return "yes", true, true, true
	}
	return "yes", false, false, false
}

func applySecureDefaults(opts *options, secure bool) {
	passAuth, noRoot, fail2ban, blockMining := secureDefaults(secure)
	if !opts.passAuth.set {
		opts.passAuth.value = passAuth
	}
	if !opts.noRoot.set {
		opts.noRoot.value = noRoot
	}
	if !opts.fail2ban.set {
		opts.fail2ban.value = fail2ban
	}
	if !opts.blockMining.set {
		opts.blockMining.value = blockMining
	}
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

	secureDefault, err := envBool("TRICKY_SECURE", true)
	if err != nil {
		return opts, fmt.Errorf("TRICKY_SECURE: %w", err)
	}
	opts.secure.value = secureDefault
	opts.secure.set = false
	passAuthDefault, noRootDefault, fail2banDefault, miningDefault := secureDefaults(secureDefault)
	if passAuthDefault, err = envPassAuth(passAuthDefault); err != nil {
		return opts, err
	}
	if opts.noRoot.value, err = envBool("TRICKY_NO_ROOT", noRootDefault); err != nil {
		return opts, fmt.Errorf("TRICKY_NO_ROOT: %w", err)
	}
	if opts.fail2ban.value, err = envBool("TRICKY_FAIL2BAN", fail2banDefault); err != nil {
		return opts, fmt.Errorf("TRICKY_FAIL2BAN: %w", err)
	}
	if opts.blockMining.value, err = envBool("TRICKY_BLOCK_MINING", miningDefault); err != nil {
		return opts, fmt.Errorf("TRICKY_BLOCK_MINING: %w", err)
	}
	opts.passAuth.value = passAuthDefault
	opts.proxy.value = os.Getenv("TRICKY_PROXY")
	if opts.ownerApproval.value, err = envBool("TRICKY_OWNER_APPROVAL", false); err != nil {
		return opts, fmt.Errorf("TRICKY_OWNER_APPROVAL: %w", err)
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
	fs.BoolVar(&opts.welcome, "welcome", false, "show welcome menu in browser")
	fs.Var(&opts.secure, "secure", "enable the security defaults (default: true)")
	fs.Var(&opts.passAuth, "pass-auth", "SSH password authentication: yes or no")
	fs.Var(&opts.passAuth, "password-authentication", "alias for --pass-auth")
	fs.Var(&opts.noRoot, "no-root", "refuse to log in as root")
	fs.Var(&opts.fail2ban, "fail2ban", "start a local sshd fail2ban jail when available")
	fs.Var(&opts.blockMining, "block-mining", "block cryptomining traffic and SSH forwarding")
	fs.Var(&opts.proxy, "proxy", "web UI proxy: onion or custom")
	fs.Var(&opts.ownerApproval, "owner-approval", "require the owner to approve each new browser client")
	fs.Var(&opts.ownerApproval, "require-approval", "alias for --owner-approval")

	fs.Usage = func() { printUsage(fs.Output()) }

	if err := fs.Parse(args[1:]); err != nil {
		return opts, err
	}
	if opts.secure.set {
		applySecureDefaults(&opts, opts.secure.value)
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
	opts.passAuth.value = strings.ToLower(strings.TrimSpace(opts.passAuth.value))
	if opts.passAuth.value != "yes" && opts.passAuth.value != "no" {
		return opts, fmt.Errorf("--pass-auth must be yes or no (got %q)", opts.passAuth.value)
	}
	opts.proxy.value = strings.ToLower(strings.TrimSpace(opts.proxy.value))
	switch opts.proxy.value {
	case "", "onion":
	case "custom":
		if strings.TrimSpace(os.Getenv("TRICKY_PROXY_URL")) == "" {
			return opts, fmt.Errorf("--proxy custom requires TRICKY_PROXY_URL")
		}
	default:
		return opts, fmt.Errorf("--proxy must be onion or custom (got %q)", opts.proxy.value)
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

// isLocalSSHHost reports whether host refers to this machine. Audio capture is
// only safe when the terminal's SSH target is the same machine as the web
// server; otherwise the stream would expose the server's own audio for a
// session that is actually running somewhere else.
func isLocalSSHHost(host string) bool {
	host = strings.TrimSpace(strings.ToLower(strings.Trim(host, "[]")))
	if host == "" || host == "localhost" || host == "localhost.localdomain" || host == "ip6-localhost" {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsLoopback() || ip.IsUnspecified() {
			return true
		}
		return localIPsContain(ip)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return false
	}
	for _, addr := range addrs {
		if addr.IP.IsLoopback() || localIPsContain(addr.IP) {
			return true
		}
	}
	return false
}

func localIPsContain(ip net.IP) bool {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, addr := range addrs {
		var candidate net.IP
		switch value := addr.(type) {
		case *net.IPNet:
			candidate = value.IP
		case *net.IPAddr:
			candidate = value.IP
		}
		if candidate != nil && candidate.Equal(ip) {
			return true
		}
	}
	return false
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

// ownerDisplayHost picks a host the owner can realistically put in a browser.
// A wildcard bind is not a usable URL, so fall back to the machine's LAN
// address and finally to loopback.
func ownerDisplayHost(bindHost string) string {
	if bindHost != "" && bindHost != "0.0.0.0" && bindHost != "::" {
		return bindHost
	}
	if ip := getLocalIP(); ip != "" {
		return ip
	}
	return "127.0.0.1"
}

func defaultSSHUser() string {
	if current, err := user.Current(); err == nil && current.Username != "" {
		return current.Username
	}
	return "root"
}

// securitySSHOptions returns the ssh -o values implied by the security flags.
// These are prepended so they win over user-supplied --ssh-opt values
// (OpenSSH uses the first value it reads for each parameter).
func securitySSHOptions(opts options) []string {
	sshOptions := make([]string, 0, len(opts.sshOpts)+6)
	if opts.passAuth.value == "no" {
		sshOptions = append(sshOptions,
			"PasswordAuthentication=no",
			"KbdInteractiveAuthentication=no",
		)
	}
	if opts.blockMining.value {
		// OpenSSH has no portable client-side "disable TCP forwarding" option;
		// TCP/tunnel blocking is enforced by sshd in the bundled image. These
		// client options are accepted by OpenSSH versions in common use.
		sshOptions = append(sshOptions,
			"ForwardAgent=no",
			"ForwardX11=no",
			"ExitOnForwardFailure=yes",
			"PermitLocalCommand=no",
		)
	}
	return append(sshOptions, opts.sshOpts...)
}

func checkRootAccess(sshUser string, noRoot bool) error {
	if noRoot && strings.EqualFold(strings.TrimSpace(sshUser), "root") {
		return fmt.Errorf("root SSH access is disabled by --no-root/--secure; set --ssh-user to a non-root account or use --secure=false")
	}
	return nil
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

	printBanner(os.Stdout)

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
	if opts.proxy.value != "" {
		// The origin should never be reachable directly when published
		// through Tor or a user-supplied tunnel.
		bindHost = "127.0.0.1"
		modeLabel += fmt.Sprintf(" + %s proxy", opts.proxy.value)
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
	if err := checkRootAccess(sshUser, opts.noRoot.value); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 2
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
	sshOptions := securitySSHOptions(opts)

	manager := pty.NewManager()
	manager.ConfigureSSH(&pty.SSHTarget{
		Host:        sshHost,
		Port:        targetPort,
		User:        sshUser,
		Key:         keyPath,
		Options:     sshOptions,
		BlockMining: opts.blockMining.value,
	})

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	terminal := console.New(os.Stdout)
	interactiveConsole := stdinIsTerminal()

	var approvals *approval.Manager
	if opts.ownerApproval.value {
		approvals, err = approval.New(os.Getenv("TRICKY_OWNER_TOKEN"))
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: owner approval: %v\n", err)
			return 2
		}
		approvals.RegisterConsole(terminal)
		approvals.SetNotifier(func(req approval.Request) {
			terminal.Printf("[approval] %s requests access from %s", req.ID, req.Address)
			terminal.Printf("           : approve %s   : deny %s", req.ID, req.ID)
		})
	}

	if opts.fail2ban.value {
		_, detail := security.StartFail2ban(ctx, os.Getenv("TRICKY_FAIL2BAN_LOG"), os.Getenv("TRICKY_FAIL2BAN_CONFIG"))
		fmt.Printf("fail2ban: %s\n", detail)
	}
	if opts.passAuth.value == "no" && keyPath == "" {
		fmt.Fprintln(os.Stderr, "warning: password authentication is disabled and no --ssh-key was supplied; use an SSH agent or provide a key")
	}

	soundConfig := audio.ConfigFromEnv()
	soundConfig.SSHHost = sshHost
	soundConfig.Remote = !isLocalSSHHost(sshHost)
	if soundConfig.Remote {
		fmt.Fprintf(os.Stderr, "audio: disabled for remote SSH target %s; refusing to stream this machine's audio\n", sshHost)
	}
	sound := audio.New(soundConfig)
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

	proxy, err := startProxy(ctx, opts.proxy.value, opts.port, os.Getenv("TRICKY_PROXY_URL"))
	if err != nil {
		_ = listener.Close()
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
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
	if sshUser == "root" {
		fmt.Println("WARNING: You are connecting as root. Many sshd configurations (including FreeBSD's default)")
		fmt.Println("         disable password login for root (PermitRootLogin prohibit-password). If the password")
		fmt.Println("         prompt repeats and then fails with \"Permission denied\", use an SSH key instead:")
		fmt.Println("         tricky-ssh-server --ssh-server root@HOST --ssh-key /path/to/key")
	}
	if opts.passAuth.value == "yes" && keyPath == "" {
		fmt.Println("WARNING: No SSH key supplied. Password authentication depends on the remote sshd allowing")
		fmt.Println("         PasswordAuthentication yes (and KbdInteractiveAuthentication yes). If login fails,")
		fmt.Println("         either enable password auth on the remote host or supply --ssh-key.")
	}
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
	if proxy != nil {
		fmt.Printf("Proxy (%s): %s\n", proxy.mode, proxy.url)
		fmt.Println("The origin web server is bound to loopback only.")
	}
	if approvals != nil {
		ownerURL := "http://" + net.JoinHostPort(ownerDisplayHost(bindHost), strconv.Itoa(opts.port)) + "/owner"
		switch {
		case tunnelURL != "":
			ownerURL = strings.TrimRight(tunnelURL, "/") + "/owner"
		case proxy != nil && proxy.url != "":
			ownerURL = strings.TrimRight(proxy.url, "/") + "/owner"
		}
		fmt.Println("Owner approval: ON (each new browser client must be approved)")
		fmt.Printf("Owner console: %s\n", ownerURL)
		if os.Getenv("TRICKY_OWNER_TOKEN") == "" {
			fmt.Printf("Owner password: %s\n", approvals.Token())
		} else {
			fmt.Println("Owner password: set by TRICKY_OWNER_TOKEN")
		}
		fmt.Println("Owner commands: list | approve <id> | deny <id> (open with :)")
	}
	if interactiveConsole {
		fmt.Println("Server console: press : to open the command terminal (Esc leaves, Ctrl+C stops).")
	}
	fmt.Println("Press Ctrl+C to stop.")
	consoleCtx, stopConsole := context.WithCancel(ctx)
	consoleDone := make(chan struct{})
	go func() {
		defer close(consoleDone)
		terminal.Run(consoleCtx, os.Stdin, interactiveConsole)
	}()
	stopLogs := terminal.ForwardLogs()
	defer func() {
		// Flush pending log lines through the console while it is still
		// connected, then let it restore the terminal mode and its Perl child
		// before main calls os.Exit.
		stopLogs()
		stopConsole()
		<-consoleDone
	}()

	httpd := &http.Server{Handler: server.New(manager, []byte(web.Page), []byte(web.AppJS), []byte(web.StyleCSS), []byte(web.WelcomeHTML), web.Images, web.CDN, approvals, opts.welcome, sound)}
	var tunnelDone, proxyDone <-chan struct{}
	if tunnel != nil {
		tunnelDone = tunnel.done
	}
	if proxy != nil {
		proxyDone = proxy.done
	}
	go func() {
		select {
		case <-ctx.Done():
		case <-tunnelDone:
			fmt.Fprintln(os.Stderr, "cloudflared tunnel exited; shutting down web server")
		case <-proxyDone:
			fmt.Fprintln(os.Stderr, "proxy exited; shutting down web server")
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
