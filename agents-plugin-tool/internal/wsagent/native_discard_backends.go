package wsagent

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/wscred"
)

var (
	_ nativeSessionDiscarder = AgyBackend{}
	_ nativeSessionDiscarder = ClaudeBackend{}
	_ nativeSessionDiscarder = CodexBackend{}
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

// walkManagedNativeFiles refuses linked roots and never descends through a
// linked entry. The removal helpers recheck containment at the mutation site.
func walkManagedNativeFiles(ctx context.Context, slot, root string, visit fs.WalkDirFunc) error {
	return walkManagedNativeEntries(ctx, slot, root, false, visit)
}

// includeLinks lets age validation reject a whole tree containing links. The
// deletion walkers keep their existing behavior of skipping linked entries.
func walkManagedNativeEntries(ctx context.Context, slot, root string, includeLinks bool, visit fs.WalkDirFunc) error {
	root, ok, err := managedDiscardPath(slot, root, true)
	if err != nil || !ok {
		return err
	}
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if e := ctx.Err(); e != nil {
			return e
		}
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !includeLinks && d.Type()&os.ModeSymlink != 0 {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		return visit(p, d, nil)
	})
}

func (ClaudeBackend) DiscardNativeSession(ctx context.Context, spec DiscardSpec) error {
	_, slots, err := resolveManagedHarnessSlotDirs(BackendClaude, spec)
	if err != nil {
		return err
	}
	var errs []error
	for _, slot := range slots {
		if err := ctx.Err(); err != nil {
			return errors.Join(append(errs, err)...)
		}
		err := walkManagedNativeFiles(ctx, slot, filepath.Join(slot, "projects"), func(p string, d fs.DirEntry, _ error) error {
			if d.IsDir() && d.Name() == spec.SessionID {
				errs = append(errs, removeManagedDir(slot, p))
				return filepath.SkipDir
			}
			if !d.IsDir() && d.Name() == spec.SessionID+".jsonl" {
				errs = append(errs, removeManagedFile(slot, p))
			}
			return nil
		})
		errs = append(errs, err)
		if err := ctx.Err(); err != nil {
			return errors.Join(append(errs, err)...)
		}
		errs = append(errs, removeManagedDir(slot, filepath.Join(slot, "file-history", spec.SessionID)))
	}
	return errors.Join(errs...)
}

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
