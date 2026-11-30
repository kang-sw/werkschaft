package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// worktree_child_leases.go keeps the pooled worktree leases worktree.acquire
// published in this process, so a spawned agent's turn-done report can tell
// its parent lead which worktrees the agent still holds. It is memory only
// (performance.md rule 1): an acquire adds an entry, a release or remove
// drops it, and the turn-done check of an agent that acquired nothing
// returns at once without opening a file or starting git. Only an entry
// still tracked for the reporting agent reads its lease file (and HEAD) from
// the worktree's admin directory, to drop a lease released or re-acquired
// out of band instead of nudging about it. Nothing here ever releases a
// worktree.

// trackedWorktreeLease is one lease this process published.
type trackedWorktreeLease struct {
	// Path is the worktree's canonical root, as worktree.acquire returned it.
	Path string
	// AdminDir is its Git admin directory, where the lease file lives.
	AdminDir  string
	WorkerKey string
	// ParentKey is the acquiring session key (the lease's parent_key).
	ParentKey string
	// Conversation is the reply-id of the hosted conversation whose
	// connection acquired it, "" for a launcher connection.
	Conversation string
}

// worktreeLeaseRegistry indexes tracked leases by path and by owner: the
// acquiring session key and the acquiring conversation's reply-id.
type worktreeLeaseRegistry struct {
	mu     sync.Mutex
	byPath map[string]trackedWorktreeLease
	owners map[string]map[string]struct{}
}

func newWorktreeLeaseRegistry() *worktreeLeaseRegistry {
	return &worktreeLeaseRegistry{byPath: map[string]trackedWorktreeLease{}, owners: map[string]map[string]struct{}{}}
}

// childWorktreeLeases is the daemon process's registry; the hosted MCP
// servers and the agent runner share it.
var childWorktreeLeases = newWorktreeLeaseRegistry()

// readTrackedWorktreeFile reads a tracked lease's admin files; tests count
// its calls to pin the no-I/O fast path.
var readTrackedWorktreeFile = os.ReadFile

func registryPathKey(path string) string {
	return filepath.Clean(strings.TrimSpace(path))
}

func (r *worktreeLeaseRegistry) ownerIDs(l trackedWorktreeLease) []string {
	var ids []string
	for _, id := range []string{l.ParentKey, l.Conversation} {
		if id = strings.TrimSpace(id); id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

// track records a freshly published lease, replacing any earlier entry for
// the same worktree.
func (r *worktreeLeaseRegistry) track(l trackedWorktreeLease) {
	key := registryPathKey(l.Path)
	if key == "" || key == "." || strings.TrimSpace(l.AdminDir) == "" {
		return
	}
	l.Path = key
	r.mu.Lock()
	defer r.mu.Unlock()
	r.dropLocked(key)
	r.byPath[key] = l
	for _, id := range r.ownerIDs(l) {
		set := r.owners[id]
		if set == nil {
			set = map[string]struct{}{}
			r.owners[id] = set
		}
		set[key] = struct{}{}
	}
}

// forget drops path's entry after a release or remove.
func (r *worktreeLeaseRegistry) forget(path string) {
	key := registryPathKey(path)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.dropLocked(key)
}

// forgetIf drops path's entry only while it still names workerKey, so an
// eviction never removes a lease re-acquired since it was read.
func (r *worktreeLeaseRegistry) forgetIf(path, workerKey string) {
	key := registryPathKey(path)
	r.mu.Lock()
	defer r.mu.Unlock()
	if l, ok := r.byPath[key]; ok && l.WorkerKey == workerKey {
		r.dropLocked(key)
	}
}

func (r *worktreeLeaseRegistry) dropLocked(key string) {
	l, ok := r.byPath[key]
	if !ok {
		return
	}
	delete(r.byPath, key)
	for _, id := range r.ownerIDs(l) {
		if set := r.owners[id]; set != nil {
			delete(set, key)
			if len(set) == 0 {
				delete(r.owners, id)
			}
		}
	}
}

// owned returns the entries any of ids owns, sorted by path; nil when none.
func (r *worktreeLeaseRegistry) owned(ids ...string) []trackedWorktreeLease {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.owners) == 0 {
		return nil
	}
	seen := map[string]struct{}{}
	var out []trackedWorktreeLease
	for _, id := range ids {
		if id = strings.TrimSpace(id); id == "" {
			continue
		}
		for key := range r.owners[id] {
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, r.byPath[key])
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// unreleased confirms ids' tracked leases on disk and returns those still
// held, evicting any whose lease file is gone or names another holder.
func (r *worktreeLeaseRegistry) unreleased(ids ...string) []unreleasedWorktree {
	tracked := r.owned(ids...)
	if len(tracked) == 0 {
		return nil
	}
	var out []unreleasedWorktree
	for _, l := range tracked {
		data, err := readTrackedWorktreeFile(filepath.Join(l.AdminDir, worktreeLeaseFileName))
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				r.forgetIf(l.Path, l.WorkerKey)
			}
			// Any other read failure is transient: keep the entry and stay
			// quiet this turn rather than nudge about an unconfirmed lease.
			continue
		}
		var lease worktreeLease
		if json.Unmarshal(data, &lease) != nil || lease.WorkerKey != l.WorkerKey || lease.ParentKey != l.ParentKey {
			r.forgetIf(l.Path, l.WorkerKey)
			continue
		}
		out = append(out, unreleasedWorktree{Path: l.Path, Branch: trackedWorktreeBranch(l.AdminDir), WorkerKey: l.WorkerKey})
	}
	return out
}

// unreleasedWorktree is one line of the turn-done nudge.
type unreleasedWorktree struct {
	Path      string
	Branch    string
	WorkerKey string
}

// trackedWorktreeBranch reads the checked-out branch from the admin
// directory's HEAD file, without starting git.
func trackedWorktreeBranch(adminDir string) string {
	data, err := readTrackedWorktreeFile(filepath.Join(adminDir, "HEAD"))
	if err != nil {
		return "(unknown)"
	}
	head := strings.TrimSpace(string(data))
	if ref, ok := strings.CutPrefix(head, "ref: "); ok {
		return strings.TrimPrefix(strings.TrimSpace(ref), "refs/heads/")
	}
	return "(detached)"
}

// worktreeNudgeText renders the turn-done block for still-held leases, ""
// when there are none.
func worktreeNudgeText(held []unreleasedWorktree) string {
	if len(held) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n[unreleased worktrees] This subagent ended its turn still holding pooled worktrees it acquired; none was released automatically. Reuse the subagent there, or release each with worktree.release (its path is enough from the parent or an ancestor lead):\n")
	for _, h := range held {
		fmt.Fprintf(&b, "- path: %s\n  branch: %s\n  worker_key: %s\n", h.Path, h.Branch, h.WorkerKey)
	}
	return b.String()
}

// ChildWorktreeNudge is the daemon runner's Options.WorktreeNudge: the
// turn-done block naming the pooled worktrees the agent with session key
// wsKey and reply-id replyID acquired and still holds, "" when none. With no
// tracked lease for either identity it opens no file and starts no process.
func ChildWorktreeNudge(wsKey, replyID string) string {
	return worktreeNudgeText(childWorktreeLeases.unreleased(wsKey, replyID))
}
