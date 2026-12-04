package wsagent

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"time"
)

var (
	_ nativeSessionDiscarder = CodexBackend{}
	_ nativeOrphanSweeper    = CodexBackend{}
)

func codexRolloutMatchesSessionID(name, sessionID string) bool {
	return name == sessionID+".jsonl" || strings.HasSuffix(name, "-"+sessionID+".jsonl")
}

func (CodexBackend) DiscardNativeSession(ctx context.Context, spec DiscardSpec) error {
	_, slots, err := resolveManagedHarnessSlotDirs(BackendCodex, spec)
	if err != nil {
		return err
	}
	var errs []error
	for _, slot := range slots {
		if err := ctx.Err(); err != nil {
			return errors.Join(append(errs, err)...)
		}
		err := walkManagedNativeFiles(ctx, slot, filepath.Join(slot, "sessions"), func(p string, d fs.DirEntry, _ error) error {
			if !d.IsDir() && codexRolloutMatchesSessionID(d.Name(), spec.SessionID) {
				errs = append(errs, removeManagedFile(slot, p))
			}
			return nil
		})
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

func (CodexBackend) sweepOrphanNativeSlot(ctx context.Context, slot string, protected map[string]bool, cutoff time.Time) int {
	count := 0
	_ = walkManagedNativeFiles(ctx, slot, filepath.Join(slot, "sessions"), func(p string, d fs.DirEntry, _ error) error {
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".jsonl") || strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		for id, keep := range protected {
			if keep && codexRolloutMatchesSessionID(d.Name(), id) {
				return nil
			}
		}
		if removeOrphanNativeGroup(ctx, slot, []orphanNativeArtifact{{p, false}}, cutoff) {
			count++
		}
		return nil
	})
	return count
}
