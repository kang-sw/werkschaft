package wsdashboard

import (
	"container/list"
	"path/filepath"
	"strings"
	"sync"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// worktreeHeadKind classifies a worktree's <admin>/HEAD.
type worktreeHeadKind int

const (
	// worktreeHeadUnknown: missing or unreadable .git/HEAD, empty content, or
	// the reftable sentinel refs/heads/.invalid. Callers fall back to other
	// branch evidence.
	worktreeHeadUnknown worktreeHeadKind = iota
	// worktreeHeadBranch: HEAD is a symbolic ref to refs/heads/<branch>.
	worktreeHeadBranch
	// worktreeHeadNonBranch: HEAD is readable but detached (an object id) or a
	// symbolic ref outside refs/heads/.
	worktreeHeadNonBranch
)

// worktreeHeadPath resolves <worktree>/.git to <admin>/HEAD with at most two
// counted file operations: one Stat of .git and, for a linked worktree's
// gitdir: pointer file, one ReadFile. It never reads commondir, walks refs, or
// fingerprints metadata, and it does not walk parent directories.
func worktreeHeadPath(worktree string) (string, bool) {
	if worktree == "" {
		return "", false
	}
	gitPath := filepath.Join(worktree, ".git")
	info, err := wsstate.Stat(gitPath)
	if err != nil {
		return "", false
	}
	if info.IsDir() {
		return filepath.Join(gitPath, "HEAD"), true
	}
	if !info.Mode().IsRegular() {
		return "", false
	}
	raw, err := wsstate.ReadFile(gitPath)
	if err != nil {
		return "", false
	}
	line, _, _ := strings.Cut(string(raw), "\n")
	admin, ok := strings.CutPrefix(strings.TrimSpace(line), "gitdir:")
	if !ok {
		return "", false
	}
	admin = strings.TrimSpace(admin)
	if admin == "" {
		return "", false
	}
	if !filepath.IsAbs(admin) {
		admin = filepath.Join(worktree, admin)
	}
	return filepath.Join(filepath.Clean(admin), "HEAD"), true
}

// readWorktreeHead reads headPath with one counted file operation. A read error
// is returned so cached callers can invalidate their headPath.
func readWorktreeHead(headPath string) (string, worktreeHeadKind, error) {
	raw, err := wsstate.ReadFile(headPath)
	if err != nil {
		return "", worktreeHeadUnknown, err
	}
	branch, kind := parseWorktreeHead(raw)
	return branch, kind, nil
}

// parseWorktreeHead classifies raw <admin>/HEAD content.
func parseWorktreeHead(raw []byte) (string, worktreeHeadKind) {
	text := strings.TrimSpace(string(raw))
	if text == "" {
		return "", worktreeHeadUnknown
	}
	line, _, _ := strings.Cut(text, "\n")
	line = strings.TrimSpace(line)
	if branch, ok := strings.CutPrefix(line, "ref: refs/heads/"); ok {
		branch = strings.TrimSpace(branch)
		// Reftable repositories keep a placeholder HEAD naming this invalid
		// branch; the real HEAD lives in the reftable stack.
		if branch == "" || branch == ".invalid" {
			return "", worktreeHeadUnknown
		}
		return branch, worktreeHeadBranch
	}
	return "", worktreeHeadNonBranch
}

// worktreeHead resolves and reads a worktree's HEAD without caching. Cold
// callers such as workspace drop admission use it directly.
func worktreeHead(worktree string) (string, worktreeHeadKind) {
	headPath, ok := worktreeHeadPath(worktree)
	if !ok {
		return "", worktreeHeadUnknown
	}
	branch, kind, err := readWorktreeHead(headPath)
	if err != nil {
		return "", worktreeHeadUnknown
	}
	return branch, kind
}

// worktreeHeadCacheLimit bounds cached worktree -> headPath entries; the
// working set is the live hosted sessions' worktrees.
const worktreeHeadCacheLimit = 256

// worktreeHeadCache maps cleaned worktree paths to resolved <admin>/HEAD paths
// so warm lookups cost one ReadFile. It owns its mutex, never sharing labelMu
// or rail.mu, caps entries with LRU eviction, and never caches negative
// results. The zero value is ready to use.
type worktreeHeadCache struct {
	mu      sync.Mutex
	entries map[string]*list.Element
	order   list.List // front = most recently used; values are *worktreeHeadEntry
}

type worktreeHeadEntry struct {
	worktree string
	headPath string
}

func (c *worktreeHeadCache) get(worktree string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.entries[worktree]
	if !ok {
		return "", false
	}
	c.order.MoveToFront(el)
	return el.Value.(*worktreeHeadEntry).headPath, true
}

func (c *worktreeHeadCache) put(worktree, headPath string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[string]*list.Element{}
	}
	if el, ok := c.entries[worktree]; ok {
		el.Value.(*worktreeHeadEntry).headPath = headPath
		c.order.MoveToFront(el)
		return
	}
	c.entries[worktree] = c.order.PushFront(&worktreeHeadEntry{worktree: worktree, headPath: headPath})
	for c.order.Len() > worktreeHeadCacheLimit {
		oldest := c.order.Back()
		c.order.Remove(oldest)
		delete(c.entries, oldest.Value.(*worktreeHeadEntry).worktree)
	}
}

// drop removes worktree only while it still maps to headPath, so a concurrent
// re-resolution is not discarded.
func (c *worktreeHeadCache) drop(worktree, headPath string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.entries[worktree]
	if !ok || el.Value.(*worktreeHeadEntry).headPath != headPath {
		return
	}
	c.order.Remove(el)
	delete(c.entries, worktree)
}

func (c *worktreeHeadCache) size() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.order.Len()
}

// lookup reads worktree's HEAD through the cache. Warm hits cost one ReadFile;
// a failed read of a cached headPath invalidates it and re-resolves once, so a
// removed or moved admin directory never sticks. Cold misses cost at most
// three file operations.
func (c *worktreeHeadCache) lookup(worktree string) (string, worktreeHeadKind) {
	if worktree == "" {
		return "", worktreeHeadUnknown
	}
	worktree = filepath.Clean(worktree)
	if headPath, ok := c.get(worktree); ok {
		branch, kind, err := readWorktreeHead(headPath)
		if err == nil {
			return branch, kind
		}
		c.drop(worktree, headPath)
	}
	headPath, ok := worktreeHeadPath(worktree)
	if !ok {
		return "", worktreeHeadUnknown
	}
	branch, kind, err := readWorktreeHead(headPath)
	if err != nil {
		return "", worktreeHeadUnknown
	}
	c.put(worktree, headPath)
	return branch, kind
}
