package wsagent

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
)

const orphanNativeSessionGrace = 24 * time.Hour

// maxTreeModTime includes directory metadata and every descendant. An unsafe
// tree (including a linked descendant) is ineligible as a whole.
func maxTreeModTime(slotRoot, dir string) (time.Time, bool, error) {
	return maxNativeTreeModTime(context.Background(), slotRoot, dir)
}

func maxNativeTreeModTime(ctx context.Context, slot, dir string) (time.Time, bool, error) {
	var latest time.Time
	safe := true
	root, ok, err := managedDiscardPath(slot, dir, true)
	if err != nil || !ok {
		return latest, false, err
	}
	err = walkManagedNativeEntries(ctx, slot, root, true, func(p string, d fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			return walkErr
		}
		// Recheck all components to reject Windows junctions as well as symlinks.
		_, ok, err := managedDiscardPath(slot, p, d.IsDir())
		if err != nil {
			return err
		}
		if !ok {
			safe = false
			return fs.SkipAll
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.ModTime().After(latest) {
			latest = info.ModTime()
		}
		return nil
	})
	return latest, safe && err == nil, err
}

type orphanNativeArtifact struct {
	path string
	dir  bool
}
type orphanNativeGroups map[string][]orphanNativeArtifact

func orphanNativeID(id string) bool {
	return validDiscardSessionID(id) && !strings.HasPrefix(id, ".") && !strings.EqualFold(id, "memory")
}

// readOrphanNativeDir distinguishes absent directories from unsafe ones. A
// linked or unreadable discovery root invalidates the slot's entire census.
func readOrphanNativeDir(slot, dir string) ([]os.DirEntry, error) {
	_, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p, ok, err := managedDiscardPath(slot, dir, true)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fs.ErrInvalid
	}
	return os.ReadDir(p)
}

func collectOrphanNativeGroups(ctx context.Context, harness, slot string) (orphanNativeGroups, error) {
	groups := orphanNativeGroups{}
	add := func(id, p string, dir bool) {
		if orphanNativeID(id) {
			groups[id] = append(groups[id], orphanNativeArtifact{p, dir})
		}
	}
	scan := func(root string, directories bool, suffixes []string) error {
		entries, err := readOrphanNativeDir(slot, root)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if err := ctx.Err(); err != nil {
				return err
			}
			p := filepath.Join(root, e.Name())
			if directories {
				add(e.Name(), p, true)
				continue
			}
			for _, suffix := range suffixes {
				if strings.HasSuffix(e.Name(), suffix) {
					add(strings.TrimSuffix(e.Name(), suffix), p, false)
					break
				}
			}
		}
		return nil
	}
	switch harness {
	case BackendAgy:
		gemini := wscred.AgyGeminiDir(slot)
		if err := scan(agyConversationsDir(gemini), false, []string{".db-wal", ".db-shm", ".db"}); err != nil {
			return nil, err
		}
		for _, brain := range agyBrainDirs(gemini) {
			if err := scan(brain, true, nil); err != nil {
				return nil, err
			}
		}
	case BackendClaude:
		root := filepath.Join(slot, "projects")
		projects, err := readOrphanNativeDir(slot, root)
		if err != nil {
			return nil, err
		}
		for _, project := range projects {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if !project.IsDir() || strings.HasPrefix(project.Name(), ".") || strings.EqualFold(project.Name(), "memory") {
				continue
			}
			dir := filepath.Join(root, project.Name())
			entries, err := readOrphanNativeDir(slot, dir)
			if err != nil {
				return nil, err
			}
			for _, e := range entries {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				if e.IsDir() || (e.Type()&os.ModeSymlink != 0 && !strings.HasSuffix(e.Name(), ".jsonl")) {
					add(e.Name(), filepath.Join(dir, e.Name()), true)
				} else if strings.HasSuffix(e.Name(), ".jsonl") {
					add(strings.TrimSuffix(e.Name(), ".jsonl"), filepath.Join(dir, e.Name()), false)
				}
			}
		}
		if err := scan(filepath.Join(slot, "file-history"), true, nil); err != nil {
			return nil, err
		}
	}
	return groups, nil
}

func removeOrphanNativeGroup(ctx context.Context, slot string, artifacts []orphanNativeArtifact, cutoff time.Time) bool {
	// Finish every age/safety check before the first mutation.
	for _, a := range artifacts {
		if ctx.Err() != nil {
			return false
		}
		var at time.Time
		if a.dir {
			t, ok, err := maxNativeTreeModTime(ctx, slot, a.path)
			if err != nil || !ok {
				return false
			}
			at = t
		} else {
			p, ok, err := managedDiscardPath(slot, a.path, false)
			if err != nil || !ok {
				return false
			}
			info, err := os.Lstat(p)
			if err != nil {
				return false
			}
			at = info.ModTime()
		}
		if !at.Before(cutoff) {
			return false
		}
	}
	for _, a := range artifacts {
		if ctx.Err() != nil {
			return false
		}
		var err error
		if a.dir {
			err = removeManagedDir(slot, a.path)
		} else {
			err = removeManagedFile(slot, a.path)
		}
		if err != nil {
			return false
		}
	}
	return len(artifacts) > 0
}

// sweepOrphanNativeArtifacts requires an authoritative census from its caller.
// Counts removed groups per slot (Codex counts individual rollout files).
func (r *Runner) sweepOrphanNativeArtifacts(ctx context.Context, protected map[string]map[string]bool, now time.Time) int {
	root := r.managedSlotsRoot()
	if root == "" || ctx.Err() != nil {
		return 0
	}
	// Unlike explicit discard, orphan discovery does not accept root aliases.
	if _, ok, err := managedDiscardPath(filepath.Dir(root), root, true); err != nil || !ok {
		return 0
	}
	count := 0
	cutoff := now.Add(-orphanNativeSessionGrace)
	for _, harness := range []string{BackendAgy, BackendClaude, BackendCodex} {
		if ctx.Err() != nil {
			return count
		}
		_, slots, err := resolveManagedHarnessSlotDirs(harness, DiscardSpec{SessionID: "orphan-census", ManagedSlotsRoot: root, SearchAllManagedSlots: true})
		if err != nil {
			continue
		}
		for _, slot := range slots {
			if ctx.Err() != nil {
				return count
			}
			if harness == BackendCodex {
				_ = walkManagedNativeFiles(ctx, slot, filepath.Join(slot, "sessions"), func(p string, d fs.DirEntry, err error) error {
					if d.IsDir() || !strings.HasSuffix(d.Name(), ".jsonl") || strings.HasPrefix(d.Name(), ".") {
						return nil
					}
					for id, keep := range protected[harness] {
						if keep && codexRolloutMatchesSessionID(d.Name(), id) {
							return nil
						}
					}
					if removeOrphanNativeGroup(ctx, slot, []orphanNativeArtifact{{p, false}}, cutoff) {
						count++
					}
					return nil
				})
				continue
			}
			groups, err := collectOrphanNativeGroups(ctx, harness, slot)
			if err != nil {
				continue
			}
			for id, artifacts := range groups {
				if ctx.Err() != nil {
					return count
				}
				if !protected[harness][id] && removeOrphanNativeGroup(ctx, slot, artifacts, cutoff) {
					count++
				}
			}
		}
	}
	return count
}
