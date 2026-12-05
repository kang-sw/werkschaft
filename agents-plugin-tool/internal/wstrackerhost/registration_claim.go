package wstrackerhost

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/gofrs/flock"
)

const registrationClaimFile = ".ws-register-claim"

// claimRegistration holds the store write lock for the complete registration.
// Mkdir, reclaim and acquiring that lock share the registry root lock, so a
// second process cannot mistake a newly made directory for a crashed writer.
func (h *Host) claimRegistration(ctx context.Context, entry StoreEntry) (*flock.Flock, error) {
	var claim *flock.Flock
	err := h.withRootLockContext(ctx, func() error {
		var doc registryDoc
		if err := readJSON(filepath.Join(h.root, registryFile), &doc); err != nil {
			return err
		}
		for _, have := range doc.Stores {
			if have.ID == entry.ID {
				return ErrRegistrationConflict
			}
		}
		if err := os.Mkdir(entry.Dir, 0o700); err != nil {
			if !errors.Is(err, os.ErrExist) {
				return err
			}
			// T0: legacy writers claim with Mkdir alone and hold neither lock
			// during remote registration. Never reclaim their unmarked directory,
			// even when write.lock is free: their error cleanup can delete ours.
			if _, err := os.Stat(filepath.Join(entry.Dir, registrationClaimFile)); err != nil {
				if errors.Is(err, os.ErrNotExist) {
					return fmt.Errorf("tracker: %s already exists; remove it or register under another id", entry.Dir)
				}
				return err
			}
			// Only a marked claim with a free lock proves an interrupted new
			// writer. The root lock serializes marker publication and reclaim.
			old := flock.New(filepath.Join(entry.Dir, writeLockFile))
			locked, err := old.TryLock()
			if err != nil {
				return err
			}
			if !locked {
				return fmt.Errorf("%w: store %q is being registered", ErrRegistrationConflict, entry.ID)
			}
			// Close the handle before deletion for Windows. The root lock
			// still excludes both claim and reclaim during this gap.
			if err := old.Unlock(); err != nil {
				return err
			}
			if err := os.RemoveAll(entry.Dir); err != nil {
				return err
			}
			if err := os.Mkdir(entry.Dir, 0o700); err != nil {
				return err
			}
		}
		claim = flock.New(filepath.Join(entry.Dir, writeLockFile))
		locked, err := claim.TryLock()
		if err != nil {
			return err
		}
		if !locked {
			return ErrRegistrationConflict
		}
		// This sidecar is outside Dir/repo.git (wsledger.Options.normalize),
		// so neither git init nor ledger history reads or commits it. Legacy
		// Register refuses at Mkdir before inspecting any directory contents.
		if err := os.WriteFile(filepath.Join(entry.Dir, registrationClaimFile), nil, 0o600); err != nil {
			_ = claim.Unlock()
			_ = os.RemoveAll(entry.Dir)
			return err
		}
		return nil
	})
	return claim, err
}

// releaseRegistrationClaim closes the handle before cleanup, under the same
// root lock as reclaim. Successful stores keep their directory and lock file.
func (h *Host) releaseRegistrationClaim(claim *flock.Flock, dir string, remove bool) error {
	if !remove {
		defer claim.Unlock() //nolint:errcheck
		return os.Remove(filepath.Join(dir, registrationClaimFile))
	}
	// A contended root lock must never leave a dead writer lock held.
	defer claim.Unlock() //nolint:errcheck
	return h.withRootLock(func() error {
		if err := claim.Unlock(); err != nil {
			return err
		}
		return os.RemoveAll(dir)
	})
}
