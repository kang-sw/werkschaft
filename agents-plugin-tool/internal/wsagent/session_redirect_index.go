package wsagent

import (
	"container/list"
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

// sessionRedirectCacheCap bounds the resident Move redirect cache. Ids the
// runner holds a record for never need an entry (their record carries the
// retirement), so the cache only serves recent retirements and lookups of
// ids with no resident record (purged sessions, other ids a sender names).
const sessionRedirectCacheCap = 1024

// sessionRedirectColdTimeout bounds one cold wsmeta tombstone lookup.
const sessionRedirectColdTimeout = 5 * time.Second

// sessionRedirectCache is a bounded LRU of Move redirect answers keyed by
// source reply-id. A non-empty target is a tombstone; an empty target is a
// cached "no tombstone" answer of a cold lookup. Insert and lookup cost does
// not grow with the number of lifetime tombstones. gen advances on every
// record/forget so a cold lookup that raced one never caches a stale answer.
type sessionRedirectCache struct {
	mu           sync.Mutex
	cap          int // 0 means sessionRedirectCacheCap
	gen          uint64
	entries      map[string]*list.Element
	sources      map[string]chan struct{}   // tentative Move, closed after settlement
	destinations map[string]bool            // unpublished Move and Clone destinations
	settling     map[string]map[string]bool // incoming operations by recipient, independent of routing
	recovery     map[string]bool            // failed rollbacks fenced until restart
	lru          list.List                  // front = most recently used; values are *sessionRedirectEntry
}

// migrationRecoveryPending reports a failed rollback or an unresolved
// startup lookup. Neither identity is safe to admit until reconciliation.
func (r *Runner) migrationRecoveryPending(id string) bool {
	c := &r.sessionRedirectCache
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.recovery[id]
}

func (r *Runner) deferMigrationRecovery(ids ...string) {
	c := &r.sessionRedirectCache
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.recovery == nil {
		c.recovery = make(map[string]bool)
	}
	for _, id := range ids {
		c.recovery[id] = true
	}
	c.gen++
}

type sessionRedirectEntry struct {
	discarded bool
	id        string
	target    string
}

func (c *sessionRedirectCache) limit() int {
	if c.cap > 0 {
		return c.cap
	}
	return sessionRedirectCacheCap
}

// get answers id's cached target and whether id is cached at all.
func (c *sessionRedirectCache) get(id string) (target string, cached bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.entries[id]
	if !ok {
		return "", false
	}
	c.lru.MoveToFront(el)
	return el.Value.(*sessionRedirectEntry).target, true
}

// generation answers the write generation a cold lookup must still match
// when it stores its answer (putIfGen).
func (c *sessionRedirectCache) generation() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.gen
}

// put stores id's answer as a write (advancing gen).
func (c *sessionRedirectCache) put(id, target string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gen++
	c.storeLocked(id, target)
}

// putIfGen stores a cold lookup's answer unless a record/forget ran since gen.
func (c *sessionRedirectCache) putIfGen(id, target string, gen uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gen != gen {
		return
	}
	c.storeLocked(id, target)
}

// remove drops id as a write (advancing gen).
func (c *sessionRedirectCache) remove(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gen++
	if el, ok := c.entries[id]; ok {
		c.lru.Remove(el)
		delete(c.entries, id)
	}
}

func (c *sessionRedirectCache) storeLocked(id, target string) {
	if c.entries == nil {
		c.entries = make(map[string]*list.Element)
	}
	if el, ok := c.entries[id]; ok {
		*el.Value.(*sessionRedirectEntry) = sessionRedirectEntry{id: id, target: target}
		c.lru.MoveToFront(el)
		return
	}
	c.entries[id] = c.lru.PushFront(&sessionRedirectEntry{id: id, target: target})
	for c.lru.Len() > c.limit() {
		oldest := c.lru.Back()
		c.lru.Remove(oldest)
		delete(c.entries, oldest.Value.(*sessionRedirectEntry).id)
	}
}

func (c *sessionRedirectCache) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lru.Len()
}

// MailRedirect projects the resident single-hop redirect for dashboard
// readers. Delivery and revival must also check nonresident tombstones.
func (r *Runner) MailRedirect(replyID string) (target string, ok bool) {
	if r == nil || replyID == "" {
		return "", false
	}
	target, retired, _ := r.memorySessionRedirect(replyID)
	return target, retired && target != ""
}

// RetiredByMove is an admission guard. On an uncertain read, refuse this
// attempt without caching the failure as either a redirect or an absence.
func (r *Runner) RetiredByMove(replyID string) bool {
	if r == nil || replyID == "" {
		return false
	}
	_, retired, err := r.lookupSessionRedirect(replyID)
	return err != nil || retired
}

// memorySessionRedirect checks positive overlays first, then resident
// records (including flag-only retirement), then cached negatives. No
// nested locks. The last result distinguishes a miss from a known absence.
func (r *Runner) memorySessionRedirect(replyID string) (target string, retired, known bool) {
	cachedTarget, cached := r.sessionRedirectCache.get(replyID)
	if cached && cachedTarget != "" {
		return cachedTarget, true, true
	}
	r.mu.Lock()
	c := r.convs[replyID]
	if c == nil {
		if rec, ok := r.closed[replyID]; ok {
			r.mu.Unlock()
			return rec.RedirectTo, rec.RetiredNonRecoverable, true
		}
		if s, ok := r.closedIndex[replyID]; ok {
			r.mu.Unlock()
			return s.redirectTo, s.retiredNonRecoverable, true
		}
		if r.parked[replyID] {
			r.mu.Unlock()
			return "", false, true
		}
	}
	r.mu.Unlock()
	if c != nil {
		c.mu.Lock()
		target, retired = c.rec.RedirectTo, c.rec.RetiredNonRecoverable
		c.mu.Unlock()
		return target, retired, true
	}
	return "", false, cached
}

func (r *Runner) lookupSessionRedirect(replyID string) (string, bool, error) {
	if r.migrationRecoveryPending(replyID) {
		return "", false, fmt.Errorf("session %s is awaiting migration recovery", replyID)
	}
	gen := r.sessionRedirectCache.generation()
	if target, retired, known := r.memorySessionRedirect(replyID); known {
		return target, retired, nil
	}
	return r.coldSessionRedirect(replyID, gen)
}

// coldSessionRedirect looks replyID's tombstone up in wsmeta by primary key
// and caches the answer (positive or negative). Without wsmeta no durable
// tombstone exists beyond the resident records, so the answer is negative.
//
// r.meta is a pre-start field (SetMeta refuses once started), so it may only
// be read after r.started is observed true: the daemon may still be wiring
// SetMeta. Before start the answer is negative and not cached.
func (r *Runner) coldSessionRedirect(replyID string, gen uint64) (string, bool, error) {
	if !r.started.Load() || r.meta == nil || !wsdashboard.ValidReplyID(replyID) {
		return "", false, nil
	}
	r.sessionRedirectColdReads.Add(1)
	ctx, cancel := context.WithTimeout(context.Background(), sessionRedirectColdTimeout)
	row, found, err := r.meta.SessionRedirect(ctx, replyID)
	cancel()
	if err != nil {
		// Not cached: the next lookup retries.
		fmt.Fprintf(r.opts.Log, "agent %s: session redirect lookup: %v\n", replyID, err)
		return "", false, fmt.Errorf("session %s redirect lookup failed: %w", replyID, err)
	}
	target := ""
	if found {
		if !wsdashboard.ValidReplyID(row.TargetReplyID) {
			return "", false, fmt.Errorf("session %s has an invalid redirect", replyID)
		}
		target = row.TargetReplyID
	}
	r.sessionRedirectCache.putIfGen(replyID, target, gen)
	return target, target != "", nil
}

// beginMoveTransfer publishes the redirect only after the retry payload
// and tombstone share a durable commit. The actor owns the claimed slice.
func (r *Runner) beginMoveTransfer(src, dst string, claimed []string, at int64) (wsmeta.SessionMigrationRetry, error) {
	retry := wsmeta.SessionMigrationRetry{
		OpID: migrationOperationID(src, dst), SourceReplyID: src,
		TargetReplyID: dst, ClaimedMail: claimed, CreatedAt: at,
	}
	r.sessionRedirectMu.Lock()
	defer r.sessionRedirectMu.Unlock()
	if len(claimed) != 0 {
		if r.meta == nil {
			return retry, fmt.Errorf("cannot transfer claimed mail without durable migration storage")
		}
		if err := r.changeMoveClaims(retry, r.meta.BeginSessionMigrationWithClaims); err != nil {
			return retry, err
		}
	} else if r.meta != nil {
		if err := r.meta.BeginSessionMigration(context.Background(), retry); err != nil {
			return retry, err
		}
	}
	r.sessionRedirectCache.put(src, dst)
	return retry, nil
}

// recordSessionRedirect durably writes a Move redirect tombstone to wsmeta
// (when wired) before publishing src -> dst into the redirect cache.
// Must not be called while holding r.mu or c.mu.
func (r *Runner) recordSessionRedirect(src, dst string, at time.Time) error {
	if !wsdashboard.ValidReplyID(src) {
		return fmt.Errorf("session redirect: invalid source reply-id %q", src)
	}
	if !wsdashboard.ValidReplyID(dst) {
		return fmt.Errorf("session redirect: invalid target reply-id %q", dst)
	}
	if src == dst {
		return fmt.Errorf("session redirect: source and target must differ (%q)", src)
	}
	if at.IsZero() {
		if r.opts.Now != nil {
			at = r.opts.Now()
		} else {
			at = time.Now()
		}
	}
	r.sessionRedirectMu.Lock()
	defer r.sessionRedirectMu.Unlock()
	if r.meta != nil {
		if err := r.meta.PutSessionRedirect(context.Background(), wsmeta.SessionRedirect{
			SourceReplyID: src,
			TargetReplyID: dst,
			RetiredAt:     at.UnixMilli(),
			Reason:        wsmeta.SessionRedirectMove,
		}); err != nil {
			return err
		}
	}
	r.sessionRedirectCache.put(src, dst)
	return nil
}

// forgetSessionRedirect removes a Move redirect tombstone during rollback of a
// failed Move (or startup reconciliation of a tombstone whose destination is
// gone), deleting from wsmeta first (when wired) and then from the cache.
// Must not be called while holding r.mu or c.mu.
func (r *Runner) forgetSessionRedirect(src string) error {
	if !wsdashboard.ValidReplyID(src) {
		return fmt.Errorf("session redirect: invalid source reply-id %q", src)
	}
	r.sessionRedirectMu.Lock()
	defer r.sessionRedirectMu.Unlock()
	if r.meta != nil {
		if err := r.meta.DeleteSessionRedirect(context.Background(), src); err != nil {
			return err
		}
	}
	r.sessionRedirectCache.remove(src)
	return nil
}

// retiredByMoveError returns a 409 Conflict when id was permanently retired by
// a Move (either in the redirect index or on rec / in-memory runner state).
func (r *Runner) retiredByMoveError(id string, rec *Record) error {
	target, retired, err := r.lookupSessionRedirect(id)
	if err != nil {
		return conflict("session retirement could not be verified and the session cannot be revived: %v", err)
	}
	if rec != nil && rec.RetiredNonRecoverable {
		retired = true
	}
	if !retired {
		return nil
	}
	if target == "" && rec != nil {
		target = rec.RedirectTo
	}
	if target == "" {
		if mem, ok := r.memoryRecordOf(id); ok {
			target = mem.RedirectTo
		}
	}
	if target != "" {
		return conflict("session was moved to id:%s and cannot be revived", target)
	}
	return conflict("session was moved and cannot be revived")
}

func retiredByMoveRegistrationError(reg wsdashboard.Registration) error {
	if !reg.RetiredNonRecoverable {
		return nil
	}
	if reg.RedirectTo != "" {
		return conflict("session was moved to id:%s and cannot be revived", reg.RedirectTo)
	}
	return conflict("session was moved and cannot be revived")
}
