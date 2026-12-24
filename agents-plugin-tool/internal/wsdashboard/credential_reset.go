package wsdashboard

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gofrs/flock"
	"github.com/kang-sw/devenv/internal/wssecret"
)

// KeyringResetMove is one file an offline keyring reset moves aside: From is
// renamed to To in the same directory, never deleted.
type KeyringResetMove struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// keyringResetSuffix precedes the UTC stamp in a quarantined file's name.
const keyringResetSuffix = ".unrecoverable-"

// ErrKeyringResetDaemonRunning refuses a confirmed reset while a daemon owns
// the stores (it holds the bridge database exclusively).
var ErrKeyringResetDaemonRunning = errors.New("the dashboard daemon is running; stop the daemon first, then run `ws-mcp credential reset-keyring --confirm` again")

// beforeKeyringResetMove runs under the lock before each rename; tests use it
// to observe the lock and inject a failure.
var beforeKeyringResetMove func(i int, move KeyringResetMove) error

// ResetKeyringOffline moves the keyring and every sealed-store file
// (wssecret.ResetPaths for credPath's auth directory) aside to
// <name>.unrecoverable-<UTC YYYYMMDDTHHMMSSZ>, skipping absent files and
// never deleting. dir is the daemon directory holding the lock; credPath must
// sit in its auth directory. Without confirm it only lists the moves and
// touches nothing. With confirm it takes the daemon's lock (refusing while a
// daemon holds it, never forwarding), re-lists under the lock, refuses when
// any target name already exists, and renames in order; a failed rename
// moves the earlier files back. It returns the moves it planned (dry run) or
// made, and forgets the process's cached keyring after a reset.
func ResetKeyringOffline(dir, credPath string, confirm bool, now time.Time) ([]KeyringResetMove, error) {
	dir = filepath.Clean(dir)
	authDir := filepath.Dir(filepath.Clean(credPath))
	if filepath.Dir(authDir) != dir {
		return nil, fmt.Errorf("the credential directory %s is not under the daemon directory %s", authDir, dir)
	}
	stamp := now.UTC().Format("20060102T150405Z")
	if !confirm {
		return planKeyringReset(authDir, stamp)
	}
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, fmt.Errorf("check the daemon directory: %w", err)
	}
	lock := flock.New(filepath.Join(dir, lockFileName))
	defer func() { _ = lock.Close() }()
	locked, err := lock.TryLock()
	if err != nil {
		return nil, fmt.Errorf("dashboard lock: %w", err)
	}
	if !locked {
		return nil, ErrKeyringResetDaemonRunning
	}
	defer func() { _ = lock.Unlock() }()
	moves, err := planKeyringReset(authDir, stamp)
	if err != nil {
		return nil, err
	}
	for i, move := range moves {
		err := error(nil)
		if beforeKeyringResetMove != nil {
			err = beforeKeyringResetMove(i, move)
		}
		if err == nil {
			err = os.Rename(move.From, move.To)
		}
		if err != nil {
			return nil, rollbackKeyringReset(moves[:i], move, err)
		}
	}
	wssecret.Forget(authDir)
	return moves, nil
}

// planKeyringReset lists the present reset files with their targets. A file
// that cannot be checked, or a target name already taken, fails the plan so a
// reset never overwrites anything.
func planKeyringReset(authDir, stamp string) ([]KeyringResetMove, error) {
	var moves []KeyringResetMove
	for _, path := range wssecret.ResetPaths(authDir) {
		if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return nil, fmt.Errorf("check %s: %w", path, err)
		}
		target := path + keyringResetSuffix + stamp
		if _, err := os.Lstat(target); err == nil {
			return nil, fmt.Errorf("refusing to overwrite %s; move it away or retry in a second", target)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("check %s: %w", target, err)
		}
		moves = append(moves, KeyringResetMove{From: path, To: target})
	}
	return moves, nil
}

// rollbackKeyringReset moves done back after the move failed failed with
// cause. A file that cannot be moved back is named by its quarantined name,
// so the operator can restore it or rerun the reset.
func rollbackKeyringReset(done []KeyringResetMove, failed KeyringResetMove, cause error) error {
	var stuck []string
	for i := len(done) - 1; i >= 0; i-- {
		move := done[i]
		if _, err := os.Lstat(move.From); err == nil {
			stuck = append(stuck, move.To+" (its original name is taken)")
			continue
		}
		if err := os.Rename(move.To, move.From); err != nil {
			stuck = append(stuck, move.To)
		}
	}
	if len(stuck) == 0 {
		return fmt.Errorf("move %s aside: %w; nothing was deleted and every file moved so far was moved back", failed.From, cause)
	}
	return fmt.Errorf("move %s aside: %w; nothing was deleted, but these files could not be moved back: %s; rename them to their names without the %s<stamp> suffix, or run the reset again to finish it", failed.From, cause, strings.Join(stuck, ", "), keyringResetSuffix)
}
