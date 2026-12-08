package wsstate

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// ErrNotGitWorktree is returned when attempting to configure a Git-worktree-only
// setting on a plain (non-Git) folder.
var ErrNotGitWorktree = errors.New("parallel worktree mode requires a Git worktree")

var parallelWorktreeCache struct {
	mu      sync.RWMutex
	entries map[string]bool
	paths   map[string]string // clean top-level repoPath + GIT_* env + cache root -> WorktreeMeta
}

func setParallelWorktreeCache(metaPath string, enabled bool) {
	if metaPath == "" {
		return
	}
	key := filepath.Clean(metaPath)
	parallelWorktreeCache.mu.Lock()
	if parallelWorktreeCache.entries == nil {
		parallelWorktreeCache.entries = map[string]bool{}
	}
	// Aliases reference this key, so every alias sees the new value together.
	parallelWorktreeCache.entries[key] = enabled
	parallelWorktreeCache.mu.Unlock()
}

func deleteParallelWorktreeCache(metaPath string) {
	if metaPath == "" {
		return
	}
	key := filepath.Clean(metaPath)
	parallelWorktreeCache.mu.Lock()
	delete(parallelWorktreeCache.entries, key)
	for path, entry := range parallelWorktreeCache.paths {
		if entry == key {
			delete(parallelWorktreeCache.paths, path)
		}
	}
	parallelWorktreeCache.mu.Unlock()
}

// forgetParallelWorktreeRoot drops aliases even after the checkout disappears,
// when Resolve can no longer recover its metadata path. All cache roots and
// GIT_* environments for the affected top level are invalidated together.
func forgetParallelWorktreeRoot(root string) {
	parallelWorktreeCache.mu.Lock()
	defer parallelWorktreeCache.mu.Unlock()
	for path, meta := range parallelWorktreeCache.paths {
		if strings.SplitN(path, "\x00", 2)[0] == root {
			delete(parallelWorktreeCache.entries, meta)
			delete(parallelWorktreeCache.paths, path)
		}
	}
}

// ClearParallelWorktreeModeCache drops all cached per-worktree parallel mode
// entries from memory.
func ClearParallelWorktreeModeCache() {
	parallelWorktreeCache.mu.Lock()
	parallelWorktreeCache.entries = nil
	parallelWorktreeCache.paths = nil
	parallelWorktreeCache.mu.Unlock()
}

// InvalidateParallelWorktreeMode removes any cached parallel worktree mode
// state for repoPath so the next read reloads worktree.json from disk.
func (m Manager) InvalidateParallelWorktreeMode(repoPath string) {
	if repoPath == "" {
		return
	}
	if abs, err := filepath.Abs(repoPath); err == nil {
		forgetGitIdentityRoot(filepath.Clean(abs))
		defer forgetGitIdentityRoot(filepath.Clean(abs))
	}
	layout, _, _, err := m.Resolve(repoPath)
	if err != nil || layout.Plain {
		return
	}
	deleteParallelWorktreeCache(layout.WorktreeMeta)
}

// ParallelWorktreeMode reports whether per-worktree parallel worktree mode is
// enabled for repoPath, returning false for plain folders and unknown paths.
// Hot paths (dashboard rail renders, hosted-lead ambient) read from the
// in-memory cache populated on first lookup and kept current on writes.
func (m Manager) ParallelWorktreeMode(repoPath string) bool {
	if repoPath == "" {
		return false
	}
	abs, err := filepath.Abs(repoPath)
	if err != nil {
		return false
	}
	cacheRoot, err := CacheRoot(m.opts)
	if err != nil {
		return false
	}
	pathKey := gitIdentityKey(m.opts.Env, filepath.Clean(abs)) + "\x00" + cacheRoot
	parallelWorktreeCache.mu.RLock()
	meta, havePath := parallelWorktreeCache.paths[pathKey]
	enabled, haveValue := parallelWorktreeCache.entries[meta]
	parallelWorktreeCache.mu.RUnlock()
	if havePath && haveValue {
		return enabled
	}
	layout, _, worktree, err := m.Resolve(repoPath)
	if err != nil {
		return false
	}
	meta = ""
	if !layout.Plain {
		meta = filepath.Clean(layout.WorktreeMeta)
		parallelWorktreeCache.mu.RLock()
		enabled, haveValue = parallelWorktreeCache.entries[meta]
		parallelWorktreeCache.mu.RUnlock()
		if !haveValue {
			enabled = m.readAndCacheParallelWorktreeMode(meta, false)
		}
	} else {
		enabled = false
	}
	// Subdirectories must discover nested repositories; plain folders must
	// discover promotion. Only an exact top-level spelling may bypass Resolve.
	if !layout.Plain && filepath.Clean(abs) == worktree.WorktreePath {
		parallelWorktreeCache.mu.Lock()
		if parallelWorktreeCache.paths == nil {
			parallelWorktreeCache.paths = map[string]string{}
		}
		parallelWorktreeCache.paths[pathKey] = meta
		parallelWorktreeCache.mu.Unlock()
	}
	return enabled
}

// ParallelWorktreeModeFresh revalidates worktree.json (via ReadFileCached) and
// updates the in-memory cache, ensuring callers across processes (such as stdio
// workflow_manual) observe toggles persisted by the dashboard daemon.
func (m Manager) ParallelWorktreeModeFresh(repoPath string) bool {
	if repoPath == "" {
		return false
	}
	layout, _, _, err := m.Resolve(repoPath)
	if err != nil || layout.Plain {
		return false
	}
	deleteParallelWorktreeCache(layout.WorktreeMeta)
	return m.readAndCacheParallelWorktreeMode(filepath.Clean(layout.WorktreeMeta), true)
}

func (m Manager) readAndCacheParallelWorktreeMode(metaPath string, fresh bool) bool {
	var raw []byte
	var err error
	if fresh {
		raw, err = ReadFileCached(metaPath)
	} else {
		raw, err = ReadFileOnce(metaPath)
	}
	if err != nil {
		if os.IsNotExist(err) {
			setParallelWorktreeCache(metaPath, false)
		}
		return false
	}
	var data WorktreeMetadata
	if json.Unmarshal(raw, &data) != nil {
		return false
	}
	setParallelWorktreeCache(metaPath, data.ParallelWorktreeMode)
	return data.ParallelWorktreeMode
}

// SetParallelWorktreeMode persists parallel_worktree_mode for repoPath's Git
// worktree using read-modify-write preserving unknown fields (T0 compatible)
// and updates the in-memory cache. Plain folders are refused with
// ErrNotGitWorktree.
func (m Manager) SetParallelWorktreeMode(repoPath string, enabled bool) error {
	if repoPath == "" {
		return ErrNotGitWorktree
	}
	layout, _, worktree, err := m.Resolve(repoPath)
	if err != nil {
		return err
	}
	if layout.Plain {
		return ErrNotGitWorktree
	}

	metaPath := filepath.Clean(layout.WorktreeMeta)
	metadataWriteMu.Lock()
	defer metadataWriteMu.Unlock()

	raw, err := os.ReadFile(metaPath)
	if err != nil {
		if !os.IsNotExist(err) {
			return fmt.Errorf("read metadata %s: %w", metaPath, err)
		}
		if !enabled {
			setParallelWorktreeCache(metaPath, false)
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(metaPath), 0o755); err != nil {
			return fmt.Errorf("create metadata dir %s: %w", filepath.Dir(metaPath), err)
		}
		worktree.ParallelWorktreeMode = true
		data, err := json.MarshalIndent(&worktree, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal metadata %s: %w", metaPath, err)
		}
		if err := writeAtomicMetadataFile(metaPath, data); err != nil {
			return err
		}
		setParallelWorktreeCache(metaPath, true)
		return nil
	}

	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		// Fallback to a fresh object if existing JSON was malformed/null.
		obj = map[string]json.RawMessage{}
	}
	if enabled {
		obj["parallel_worktree_mode"] = json.RawMessage("true")
	} else {
		delete(obj, "parallel_worktree_mode")
	}
	data, err := json.MarshalIndent(obj, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal metadata %s: %w", metaPath, err)
	}
	if err := writeAtomicMetadataFile(metaPath, data); err != nil {
		return err
	}
	setParallelWorktreeCache(metaPath, enabled)
	return nil
}
