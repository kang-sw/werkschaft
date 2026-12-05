package wsledger

import (
	"context"
	"errors"
	"fmt"
	"github.com/gofrs/flock"
	"github.com/kang-sw/devenv/internal/wsexec"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ensureKey returns the personal key, generating it with ssh-keygen (on
// env's PATH; nil means this process's) when absent. A file lock in the key
// directory keeps two processes from generating at once.
func ensureKey(ctx context.Context, dir string, env []string) (path, norm, fp string, err error) {
	return ensureKeyAt(ctx, dir, env, "ssh-keygen")
}

func ensureKeyAt(ctx context.Context, dir string, env []string, keygen string) (path, norm, fp string, err error) {
	path = filepath.Join(dir, "id_ed25519")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", "", err
	}
	if _, statErr := os.Stat(path); errors.Is(statErr, os.ErrNotExist) {
		fl := flock.New(filepath.Join(dir, ".lock"))
		if _, err := fl.TryLockContext(ctx, 20*time.Millisecond); err != nil {
			return "", "", "", err
		}
		if _, statErr := os.Stat(path); errors.Is(statErr, os.ErrNotExist) {
			if r, _ := ctx.Value(registrationKey{}).(*registration); r != nil {
				r.helpers.Add(1)
			}
			out, err := wsexec.CommandContext(ctx, env, keygen, "-q", "-t", "ed25519", "-N", "", "-C", "ws-ledger", "-f", path).CombinedOutput()
			if err != nil {
				fl.Unlock() //nolint:errcheck
				return "", "", "", fmt.Errorf("ledger: ssh-keygen could not generate %s: %w: %s", path, err, strings.TrimSpace(string(out)))
			}
		}
		fl.Unlock() //nolint:errcheck
	}
	pub, err := os.ReadFile(path + ".pub")
	if err != nil {
		return "", "", "", fmt.Errorf("ledger: public key: %w", err)
	}
	norm, fp, err = parseKey(string(pub))
	if err != nil {
		return "", "", "", fmt.Errorf("ledger: %s.pub: %w", path, err)
	}
	return path, norm, fp, nil
}
