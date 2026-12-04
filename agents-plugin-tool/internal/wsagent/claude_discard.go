package wsagent

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var (
	_ nativeSessionDiscarder = ClaudeBackend{}
	_ nativeOrphanSweeper    = ClaudeBackend{}
)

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

func (ClaudeBackend) sweepOrphanNativeSlot(ctx context.Context, slot string, protected map[string]bool, cutoff time.Time) int {
	groups := orphanNativeGroups{}
	root := filepath.Join(slot, "projects")
	projects, err := readOrphanNativeDir(slot, root)
	if err != nil {
		return 0
	}
	for _, project := range projects {
		if ctx.Err() != nil {
			return 0
		}
		if !project.IsDir() || strings.HasPrefix(project.Name(), ".") || strings.EqualFold(project.Name(), "memory") {
			continue
		}
		dir := filepath.Join(root, project.Name())
		entries, err := readOrphanNativeDir(slot, dir)
		if err != nil {
			return 0
		}
		for _, e := range entries {
			if ctx.Err() != nil {
				return 0
			}
			if e.IsDir() || (e.Type()&os.ModeSymlink != 0 && !strings.HasSuffix(e.Name(), ".jsonl")) {
				groups.add(e.Name(), filepath.Join(dir, e.Name()), true)
			} else if strings.HasSuffix(e.Name(), ".jsonl") {
				groups.add(strings.TrimSuffix(e.Name(), ".jsonl"), filepath.Join(dir, e.Name()), false)
			}
		}
	}
	if err := scanOrphanNativeDir(ctx, slot, filepath.Join(slot, "file-history"), true, nil, groups); err != nil {
		return 0
	}
	return sweepOrphanNativeGroups(ctx, slot, groups, protected, cutoff)
}
