package app

import (
	"os/exec"
	"strings"
	"testing"
)

func clearSecurityEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"TRICKY_PORT", "TRICKY_SSH_KEY", "TRICKY_SSH_OPTS",
		"TRICKY_SECURE", "TRICKY_PASS_AUTH", "TRICKY_NO_ROOT",
		"TRICKY_FAIL2BAN", "TRICKY_BLOCK_MINING", "TRICKY_PROXY",
		"TRICKY_PROXY_URL",
	} {
		t.Setenv(key, "")
	}
}

func parseSecurityOptions(t *testing.T, extra ...string) (options, error) {
	t.Helper()
	args := append([]string{"cmd", "--private", "--ssh-server", "localhost:22"}, extra...)
	return parseOptions(args)
}

func TestSecureDefaults(t *testing.T) {
	clearSecurityEnv(t)
	opts, err := parseSecurityOptions(t)
	if err != nil {
		t.Fatal(err)
	}
	if !opts.secure.value || opts.passAuth.value != "yes" || !opts.noRoot.value || !opts.fail2ban.value || !opts.blockMining.value {
		t.Fatalf("unexpected secure defaults: %+v", opts)
	}
}

func TestDefaultSSHOptionsAllowPasswordAuth(t *testing.T) {
	clearSecurityEnv(t)
	opts, err := parseSecurityOptions(t)
	if err != nil {
		t.Fatal(err)
	}
	for _, option := range securitySSHOptions(opts) {
		if strings.HasPrefix(option, "PasswordAuthentication=") || strings.HasPrefix(option, "KbdInteractiveAuthentication=") {
			t.Fatalf("default options must not disable password auth, got %q", option)
		}
	}
}

func TestSecureFalseRestoresLegacyDefaults(t *testing.T) {
	clearSecurityEnv(t)
	opts, err := parseSecurityOptions(t, "--secure=false")
	if err != nil {
		t.Fatal(err)
	}
	if opts.secure.value || opts.passAuth.value != "yes" || opts.noRoot.value || opts.fail2ban.value || opts.blockMining.value {
		t.Fatalf("unexpected insecure defaults: %+v", opts)
	}
}

func TestExplicitSecurityFlagsOverrideSecure(t *testing.T) {
	clearSecurityEnv(t)
	opts, err := parseSecurityOptions(t, "--secure=false", "--pass-auth=no", "--no-root", "--fail2ban", "--block-mining")
	if err != nil {
		t.Fatal(err)
	}
	if opts.passAuth.value != "no" || !opts.noRoot.value || !opts.fail2ban.value || !opts.blockMining.value {
		t.Fatalf("explicit flags did not override --secure=false: %+v", opts)
	}
}

func TestPasswordAuthenticationAlias(t *testing.T) {
	clearSecurityEnv(t)
	opts, err := parseSecurityOptions(t, "--password-authentication", "yes")
	if err != nil {
		t.Fatal(err)
	}
	if opts.passAuth.value != "yes" {
		t.Fatalf("alias did not set passAuth: %+v", opts)
	}
}

func TestProxyValidation(t *testing.T) {
	clearSecurityEnv(t)
	if _, err := parseSecurityOptions(t, "--proxy", "custom"); err == nil || !strings.Contains(err.Error(), "TRICKY_PROXY_URL") {
		t.Fatalf("expected custom proxy URL error, got %v", err)
	}
	t.Setenv("TRICKY_PROXY_URL", "https://tunnel.example.com")
	opts, err := parseSecurityOptions(t, "--proxy", "custom")
	if err != nil {
		t.Fatal(err)
	}
	if opts.proxy.value != "custom" {
		t.Fatalf("unexpected proxy: %q", opts.proxy.value)
	}
	if _, err := parseSecurityOptions(t, "--proxy", "bogus"); err == nil {
		t.Fatal("expected invalid proxy error")
	}
}

func TestSecuritySSHOptionsAcceptedByOpenSSH(t *testing.T) {
	sshBin, err := exec.LookPath("ssh")
	if err != nil {
		t.Skip("ssh client not installed")
	}
	clearSecurityEnv(t)
	opts, err := parseSecurityOptions(t)
	if err != nil {
		t.Fatal(err)
	}
	for _, option := range securitySSHOptions(opts) {
		cmd := exec.Command(sshBin, "-G", "-o", option, "localhost")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("ssh rejects generated option %q: %v\n%s", option, err, out)
		}
	}
}

func TestCheckRootAccess(t *testing.T) {
	if err := checkRootAccess("root", true); err == nil {
		t.Fatal("expected root to be refused")
	}
	if err := checkRootAccess("ROOT", true); err == nil {
		t.Fatal("expected case-insensitive root refusal")
	}
	if err := checkRootAccess("root", false); err != nil {
		t.Fatalf("root should be allowed: %v", err)
	}
	if err := checkRootAccess("tricky", true); err != nil {
		t.Fatalf("non-root should always be allowed: %v", err)
	}
}

func TestEnvSecurityOverrides(t *testing.T) {
	clearSecurityEnv(t)
	t.Setenv("TRICKY_SECURE", "0")
	t.Setenv("TRICKY_PASS_AUTH", "no")
	t.Setenv("TRICKY_NO_ROOT", "true")
	opts, err := parseSecurityOptions(t)
	if err != nil {
		t.Fatal(err)
	}
	if opts.passAuth.value != "no" || !opts.noRoot.value || opts.fail2ban.value || opts.blockMining.value {
		t.Fatalf("unexpected env-derived options: %+v", opts)
	}
}
