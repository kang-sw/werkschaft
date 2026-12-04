package wsagent

import (
	"context"
	"errors"
	"path/filepath"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
)

var (
	_ nativeSessionDiscarder = AgyBackend{}
	_ nativeOrphanSweeper    = AgyBackend{}
)

func (AgyBackend) DiscardNativeSession(ctx context.Context, spec DiscardSpec) error {
	_, slots, err := resolveManagedHarnessSlotDirs(BackendAgy, spec)
	if err != nil {
		return err
	}
	var errs []error
	for _, slot := range slots {
		if err := ctx.Err(); err != nil {
			return errors.Join(append(errs, err)...)
		}
		gemini, ok, err := managedDiscardPath(slot, wscred.AgyGeminiDir(slot), true)
		if err != nil {
			errs = append(errs, err)
		}
		if !ok {
			continue
		}
		for _, suffix := range []string{".db", ".db-wal", ".db-shm"} {
			errs = append(errs, removeManagedFile(slot, filepath.Join(agyConversationsDir(gemini), spec.SessionID+suffix)))
		}
		for _, brain := range agyBrainDirs(gemini) {
			errs = append(errs, removeManagedDir(slot, filepath.Join(brain, spec.SessionID)))
		}
	}
	return errors.Join(errs...)
}

func (AgyBackend) sweepOrphanNativeSlot(ctx context.Context, slot string, protected map[string]bool, cutoff time.Time) int {
	groups := orphanNativeGroups{}
	gemini := wscred.AgyGeminiDir(slot)
	if err := scanOrphanNativeDir(ctx, slot, agyConversationsDir(gemini), false, []string{".db-wal", ".db-shm", ".db"}, groups); err != nil {
		return 0
	}
	for _, brain := range agyBrainDirs(gemini) {
		if err := scanOrphanNativeDir(ctx, slot, brain, true, nil, groups); err != nil {
			return 0
		}
	}
	return sweepOrphanNativeGroups(ctx, slot, groups, protected, cutoff)
}
