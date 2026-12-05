package wstrackerhost

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/gofrs/flock"
)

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
			// A free write lock plus no registry entry proves an interrupted
			// registration. The root lock excludes every new claimant.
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
		return nil
	})
	return claim, err
}

// releaseRegistrationClaim closes the handle before cleanup, under the same
// root lock as reclaim. Successful stores keep their directory and lock file.
func (h *Host) releaseRegistrationClaim(claim *flock.Flock, dir string, remove bool) error {
	if !remove {
		return claim.Unlock()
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
