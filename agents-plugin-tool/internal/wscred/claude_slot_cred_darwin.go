//go:build darwin

package wscred

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/user"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	claudeKeychainErrItemNotFound = 44
	claudeKeychainCommandTimeout  = 5 * time.Second
)

var claudeKeychainAccountRe = regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)

type darwinClaudeKeychain struct{}

var claudeKeychainWriteMu sync.Mutex

func platformClaudeKeychain() ClaudeKeychain {
	return darwinClaudeKeychain{}
}

// claudeKeychainAccount matches Claude Code CLI's J1() account derivation so
// lookups and restores target the exact Keychain entry created by `claude`.
func claudeKeychainAccount() string {
	name := os.Getenv("USER")
	if name == "" {
		if u, err := user.Current(); err == nil {
			name = u.Username
		}
	}
	if !claudeKeychainAccountRe.MatchString(name) {
		return "claude-code-user"
	}
	return name
}

func isScopedClaudeKeychainService(service string) bool {
	return strings.HasPrefix(service, ClaudeKeychainServicePrefix+"-")
}

func (darwinClaudeKeychain) Read(service string) ([]byte, error) {
	if !isScopedClaudeKeychainService(service) {
		return nil, errClaudeKeychainUnavailable
	}
	acct := claudeKeychainAccount()
	if out, exitCode, err := runSecurityFind(service, acct); err == nil {
		return out, nil
	} else if exitCode != claudeKeychainErrItemNotFound {
		return nil, fmt.Errorf("%w: exit=%d", errClaudeKeychainUnreadable, exitCode)
	}
	// Fallback without -a in case $USER differed when the slot entry was saved;
	// service already includes the slot configDir SHA-256 hash suffix.
	out, exitCode, err := runSecurityFind(service, "")
	if err == nil {
		return out, nil
	}
	if exitCode == claudeKeychainErrItemNotFound {
		return nil, fs.ErrNotExist
	}
	return nil, fmt.Errorf("%w: exit=%d", errClaudeKeychainUnreadable, exitCode)
}

func runSecurityFind(service, account string) ([]byte, int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), claudeKeychainCommandTimeout)
	defer cancel()
	args := []string{"find-generic-password"}
	if account != "" {
		args = append(args, "-a", account)
	}
	args = append(args, "-w", "-s", service)
	cmd := exec.CommandContext(ctx, "security", args...)
	out, err := cmd.Output()
	if err != nil {
		exitCode := -1
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			exitCode = exitErr.ExitCode()
		}
		return nil, exitCode, err
	}
	return bytes.TrimSpace(out), 0, nil
}

func (darwinClaudeKeychain) Write(service string, payload []byte) error {
	return darwinClaudeKeychain{}.write(service, payload, true)
}

func (darwinClaudeKeychain) WriteIfMissing(service string, payload []byte) error {
	return darwinClaudeKeychain{}.write(service, payload, false)
}

func (darwinClaudeKeychain) WriteIfUnchanged(service string, expected, payload []byte) error {
	claudeKeychainWriteMu.Lock()
	defer claudeKeychainWriteMu.Unlock()
	current, err := darwinClaudeKeychain{}.Read(service)
	if err != nil {
		return err
	}
	if !bytes.Equal(current, expected) {
		return errClaudeKeychainChanged
	}
	return darwinClaudeKeychain{}.write(service, payload, true)
}

func (darwinClaudeKeychain) write(service string, payload []byte, overwrite bool) error {
	if !isScopedClaudeKeychainService(service) {
		return errClaudeKeychainUnavailable
	}
	acct := claudeKeychainAccount()
	args, stdin, err := buildClaudeKeychainAddCommand(acct, service, payload, overwrite)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), claudeKeychainCommandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "security", args...)
	cmd.Stdin = bytes.NewReader(stdin)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%w: write failed", errClaudeKeychainUnreadable)
	}
	return nil
}

func (darwinClaudeKeychain) Delete(service string) error {
	if !isScopedClaudeKeychainService(service) {
		return errClaudeKeychainUnavailable
	}
	acct := claudeKeychainAccount()
	if exitCode, err := runSecurityDelete(service, acct); err == nil {
		return nil
	} else if exitCode != claudeKeychainErrItemNotFound {
		return fmt.Errorf("%w: delete exit=%d", errClaudeKeychainUnreadable, exitCode)
	}
	if exitCode, err := runSecurityDelete(service, ""); err == nil || exitCode == claudeKeychainErrItemNotFound {
		return nil
	} else {
		return fmt.Errorf("%w: delete exit=%d", errClaudeKeychainUnreadable, exitCode)
	}
}

func runSecurityDelete(service, account string) (int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), claudeKeychainCommandTimeout)
	defer cancel()
	args := []string{"delete-generic-password"}
	if account != "" {
		args = append(args, "-a", account)
	}
	args = append(args, "-s", service)
	cmd := exec.CommandContext(ctx, "security", args...)
	if err := cmd.Run(); err != nil {
		exitCode := -1
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			exitCode = exitErr.ExitCode()
		}
		return exitCode, err
	}
	return 0, nil
}
