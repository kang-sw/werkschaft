package wsdashboard

import (
	"container/list"
	"crypto/sha256"
	"encoding/hex"
	"sort"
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
// gitKey otherwise), and worktreeKey admin's digest.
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
		key:         admin,
		worktreeKey: gitWorktreeKeyDigest(admin),
	}
}

// gitBadgeIdleEntry is one retained resolved worktree: its last badge and
// gate (the gate cleared when the last read failed, so a restore re-reads),
// the last read time for the refresh gap, when it went idle, and every
// alias spelling that watched it.
type gitBadgeIdleEntry struct {
	key         string
	admin       string
	opRoot      string
	worktreeKey string
	badge       GitBadge
	gate        gitReadGate
	lastRead    time.Time
	idleSince   time.Time
	aliases     []string
}

func (g *gitWatcher) idleTTLBound() time.Duration {
	if g != nil && g.idleTTL > 0 {
		return g.idleTTL
	}
	return gitBadgeIdleTTL
}

func (g *gitWatcher) idleCapBound() int {
	if g != nil && g.idleCap > 0 {
		return g.idleCap
	}
	return gitBadgeIdleCap
}

// clockNow is g.now when set (tests inject a fake clock), else time.Now.
func (g *gitWatcher) clockNow() time.Time {
	if g != nil && g.now != nil {
		return g.now()
	}
	return time.Now()
}

func (g *gitWatcher) ensureIdleLocked() {
	if g.idle == nil {
		g.idle = map[string]*list.Element{}
	}
	if g.idleList == nil {
		g.idleList = list.New()
	}
	if g.aliases == nil {
		g.aliases = map[string]string{}
	}
}

func (g *gitWatcher) idleExpiredLocked(e *gitBadgeIdleEntry) bool {
	return !g.clockNow().Before(e.idleSince.Add(g.idleTTLBound()))
}

// removeIdleLocked drops key's entry and every alias spelling pointing at
// it. Caller holds g.mu.
func (g *gitWatcher) removeIdleLocked(key string) {
	g.ensureIdleLocked()
	el, ok := g.idle[key]
	if !ok {
		return
	}
	e, _ := el.Value.(*gitBadgeIdleEntry)
	g.idleList.Remove(el)
	delete(g.idle, key)
	if e != nil {
		for _, alias := range e.aliases {
			if g.aliases[alias] == key {
				delete(g.aliases, alias)
			}
		}
	}
}

// peekIdleLocked returns key's retained entry when unexpired, marking it
// most recently used for cap eviction (its idle TTL still runs from when
// it went idle). Caller holds g.mu.
func (g *gitWatcher) peekIdleLocked(key string) *gitBadgeIdleEntry {
	g.ensureIdleLocked()
	el, ok := g.idle[key]
	if !ok {
		return nil
	}
	e, _ := el.Value.(*gitBadgeIdleEntry)
	if e == nil {
		g.removeIdleLocked(key)
		return nil
	}
	if g.idleExpiredLocked(e) {
		g.removeIdleLocked(key)
		return nil
	}
	g.idleList.MoveToFront(el)
	return e
}

// takeIdleLocked removes and returns key's unexpired entry for restoration
// into a new worker. Watcher alias spellings stay registered: the restored
// root owns the same key. Caller holds g.mu.
func (g *gitWatcher) takeIdleLocked(key string) *gitBadgeIdleEntry {
	g.ensureIdleLocked()
	el, ok := g.idle[key]
	if !ok {
		return nil
	}
	e, _ := el.Value.(*gitBadgeIdleEntry)
	if e == nil || g.idleExpiredLocked(e) {
		g.removeIdleLocked(key)
		return nil
	}
	g.idleList.Remove(el)
	delete(g.idle, key)
	return e
}

// insertIdleLocked retains e as most recently used, evicting least
// recently used entries past the cap. Caller holds g.mu.
func (g *gitWatcher) insertIdleLocked(e *gitBadgeIdleEntry) {
	g.ensureIdleLocked()
	e.idleSince = g.clockNow()
	if el, ok := g.idle[e.key]; ok {
		el.Value = e
		g.idleList.MoveToFront(el)
	} else {
		g.idle[e.key] = g.idleList.PushFront(e)
	}
	for len(g.idle) > g.idleCapBound() {
		back := g.idleList.Back()
		if back == nil {
			break
		}
		old, _ := back.Value.(*gitBadgeIdleEntry)
		if old == nil {
			g.idleList.Remove(back)
			continue
		}
		g.removeIdleLocked(old.key)
	}
}

// activeAliases is r's viewer-holding alias spellings (gitKey form),
// sorted so changed callbacks fire deterministically. Caller holds g.mu.
func (r *gitRoot) activeAliases() []string {
	if len(r.aliasCounts) == 0 {
		return nil
	}
	out := make([]string, 0, len(r.aliasCounts))
	for alias := range r.aliasCounts {
		out = append(out, alias)
	}
	sort.Strings(out)
	return out
}
