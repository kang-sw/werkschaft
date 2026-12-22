package wsdashboard

import (
	"container/list"
	"crypto/sha256"
	"encoding/hex"
	"sync"
	"time"
)

// Idle retention bounds for a resolved worktree's last badge and read gate
// after its last viewer leaves (see gitbadge.go). Retention is passive RAM
// only: no worker goroutine, viewer, or seen state survives with it.
const (
	// gitBadgeIdleTTL is how long an idle retained badge stays reusable
	// after its last viewer left.
	gitBadgeIdleTTL = 10 * time.Minute
	// gitBadgeIdleCap bounds the retained entries; the least recently
	// used entry is evicted first.
	gitBadgeIdleCap = 64
)

// gitWorktreeKeyDigest is the opaque DOM-safe identity of a resolved
// worktree: the SHA-256 hex digest of its folded admin directory. It never
// carries a path. Empty when the admin identity is unresolved.
func gitWorktreeKeyDigest(admin string) string {
	if admin == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(admin))
	return hex.EncodeToString(sum[:])
}

// gitIdentity is one requested root's resolution: admin is the folded
// per-worktree admin directory (empty when unresolved), worktree the
// canonical operational top probe/read calls run in (gitKey(root) when
// unresolved), key the watcher's map key (admin when resolved, the lexical
// gitKey otherwise), and worktreeKey admin's digest. The NUL prefix keeps
// a resolved admin key distinct from a session path naming that directory.
type gitIdentity struct {
	admin       string
	worktree    string
	key         string
	worktreeKey string
}

// gitIdentityFor resolves root through gitBadgeWorktree. It touches the
// filesystem (see lookupGitAdminDir), so callers keep it off g.mu and
// behind the RAM alias cache for already-watched spellings.
func gitIdentityFor(root string) gitIdentity {
	admin, worktree := gitBadgeWorktree(root)
	if admin == "" {
		return gitIdentity{worktree: worktree, key: gitKey(root)}
	}
	return gitIdentity{
		admin:       admin,
		worktree:    worktree,
		key:         "\x00" + admin,
		worktreeKey: gitWorktreeKeyDigest(admin),
	}
}

// gitBadgeSlot memoizes one session page source's resolved identity for
// a stable project spelling, so its recurring renders (including a hidden
// or filtered stream's, which releases its watch but keeps rendering)
// consult the newest active or retained badge from RAM alone instead of
// re-resolving the filesystem on every wake. The slot holds only the
// identity, never a badge snapshot: badgeResolved rechecks the active
// root and the idle entry (with its TTL) on each render, and a project
// change rebinds. One slot per page source; a new stream or fragment
// source starts unbound and resolves off-lock once, as a cold lookup.
type gitBadgeSlot struct {
	mu      sync.Mutex
	project string
	id      gitIdentity
	bound   bool
}

// badge returns g's badge for project under the slot's resolved identity,
// resolving off g.mu only on first use or a project change.
func (s *gitBadgeSlot) badge(g *gitWatcher, project string) *GitBadge {
	s.mu.Lock()
	if !s.bound || s.project != project {
		s.id = g.identityFor(project)
		s.project = project
		s.bound = true
	}
	id := s.id
	s.mu.Unlock()
	return g.badgeResolved(project, id)
}

// gitBadgeIdleEntry is one retained resolved worktree: its last badge and
// gate (the gate cleared when the last read failed, or when a forced wake
// was queued as its last viewer left, so a restore re-reads), the last
// read time for the refresh gap, and when it went idle. It holds no path
// spelling: a cold or idle lookup re-resolves its root off-lock, so a
// retargeted symlink or .git pointer can never reuse another worktree's
// retention, and churned subdirectories leave nothing behind.
type gitBadgeIdleEntry struct {
	key       string
	badge     GitBadge
	gate      gitReadGate
	lastRead  time.Time
	idleSince time.Time
}

func (g *gitWatcher) idleTTLBound() time.Duration {
	if g.idleTTL > 0 {
		return g.idleTTL
	}
	return gitBadgeIdleTTL
}

func (g *gitWatcher) idleCapBound() int {
	if g.idleCap > 0 {
		return g.idleCap
	}
	return gitBadgeIdleCap
}

// clockNow is g.now when set (tests inject a fake clock), else time.Now.
func (g *gitWatcher) clockNow() time.Time {
	if g.now != nil {
		return g.now()
	}
	return time.Now()
}

// idleEntryLocked returns key's retained entry when unexpired, marking it
// most recently used for cap eviction (its idle TTL still runs from when
// it went idle). Caller holds g.mu.
func (g *gitWatcher) idleEntryLocked(key string) *gitBadgeIdleEntry {
	el, ok := g.idle[key]
	if !ok {
		return nil
	}
	e := el.Value.(*gitBadgeIdleEntry)
	if !g.clockNow().Before(e.idleSince.Add(g.idleTTLBound())) {
		g.idleList.Remove(el)
		delete(g.idle, key)
		return nil
	}
	g.idleList.MoveToFront(el)
	return e
}

// takeIdleLocked removes and returns key's unexpired entry for restoration
// into a new worker. Caller holds g.mu.
func (g *gitWatcher) takeIdleLocked(key string) *gitBadgeIdleEntry {
	e := g.idleEntryLocked(key)
	if e == nil {
		return nil
	}
	g.idleList.Remove(g.idle[key])
	delete(g.idle, key)
	return e
}

// putIdleLocked retains e as most recently used, evicting least recently
// used entries past the cap. Caller holds g.mu.
func (g *gitWatcher) putIdleLocked(e *gitBadgeIdleEntry) {
	if g.idle == nil {
		g.idle = map[string]*list.Element{}
		g.idleList = list.New()
	}
	e.idleSince = g.clockNow()
	if el, ok := g.idle[e.key]; ok {
		g.idleList.Remove(el)
	}
	g.idle[e.key] = g.idleList.PushFront(e)
	for len(g.idle) > g.idleCapBound() {
		back := g.idleList.Back()
		if back == nil {
			break
		}
		old := back.Value.(*gitBadgeIdleEntry)
		g.idleList.Remove(back)
		delete(g.idle, old.key)
	}
}
