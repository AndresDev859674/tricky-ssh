package backend

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

var ErrPasswordTooLong = errors.New("password exceeds maximum allowed length")

// MaxPasswordBytes is the maximum accepted password length for direct hash verification.
const MaxPasswordBytes = 256

// ValidatePassword rejects passwords that are too long for safe hash verification.
func ValidatePassword(pw string) error {
	if len([]byte(pw)) > MaxPasswordBytes {
		return fmt.Errorf("%w: %d bytes", ErrPasswordTooLong, len([]byte(pw)))
	}
	return nil
}

// HardenedSSHDConfig returns conservative sshd settings for password verification safety.
func HardenedSSHDConfig() string {
	return strings.Join([]string{
		"UsePAM yes",
		"PasswordAuthentication no",
		"KbdInteractiveAuthentication no",
		"PermitRootLogin no",
		"",
	}, "\n")
}

// WriteHardenedSSHDConfig writes the hardening snippet to path with mode 0644.
func WriteHardenedSSHDConfig(path string) error {
	return os.WriteFile(path, []byte(HardenedSSHDConfig()), 0o644)
}
