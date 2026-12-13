package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"reflect"
	"time"
)

func (a *sessionArchive) logSkippedInvalidIDsOnce(skipped int) {
	if skipped > 0 && a.skippedInvalidLogOnce.CompareAndSwap(false, true) {
		a.logWorker(fmt.Errorf("skipped %d invalid reply-id(s)", skipped))
	}
}

func (a *sessionArchive) filterValidReplyIDs(ids []string) []string {
	valid := make([]string, 0, len(ids))
	skipped := 0
	for _, id := range ids {
		if !ValidReplyID(id) {
			skipped++
			continue
		}
		valid = append(valid, id)
	}
	a.logSkippedInvalidIDsOnce(skipped)
	return valid
}

func (a *sessionArchive) groupRefused(g archiveGroup, now time.Time) bool {
	for _, m := range g.Members {
		if until, ok := a.detachRefused.Load(m.ID); ok {
			if now.Before(until.(time.Time)) {
				return true
			}
			a.detachRefused.Delete(m.ID)
		}
	}
	return false
}

func (a *sessionArchive) coolDownGroup(g archiveGroup, d time.Duration) {
	until := a.now().Add(d)
	for _, m := range g.Members {
		a.detachRefused.Store(m.ID, until)
	}
}

func (a *sessionArchive) evictPass(ctx context.Context) (int, error) {
	if !a.Enabled() || !a.passing.CompareAndSwap(false, true) {
		return 0, nil
	}
	defer a.passing.Store(false)
	a.evictHitCap.Store(false)
	a.pruneAdmissions()
	sessions := a.idx.Sessions()
	if len(sessions) <= archiveHotTarget {
		return 0, nil
	}
	ids := make([]string, 0, len(sessions))
	for _, s := range sessions {
		ids = append(ids, s.ReplyID)
	}
	ids = a.filterValidReplyIDs(ids)
	if len(ids) == 0 {
		return 0, nil
	}
	facts, err := a.collectArchiveFacts(ctx, ids, false)
	if err != nil {
		return 0, err
	}
	if err = a.populateParentClosed(ctx, facts); err != nil {
		return 0, err
	}
	var changed []wsmeta.CatalogRow
	for _, id := range ids {
		f := facts[id]
		if f.Catalog.Location == wsmeta.ArchiveConflict {
			continue
		}
		row := archiveCatalogRow(f, a.now())
		if row.Location == "" {
			row.Location = wsmeta.ArchiveHot
		}
		if !reflect.DeepEqual(row, f.Catalog) {
			changed = append(changed, row)
		}
	}
	if len(changed) > 0 {
		if err = a.putChangedHotRows(ctx, changed); err != nil {
			return 0, err
		}
	}
	moved := 0
	attempts := 0
	remaining := len(sessions)
	now := a.now()
	hitCap := false
	for _, g := range buildArchiveGroups(facts, now) {
		if remaining <= archiveHotTarget {
			break
		}
		if a.groupRefused(g, now) {
			continue
		}
		if attempts >= 32 {
			hitCap = true
			break
		}
		attempts++
		if err = ctx.Err(); err != nil {
			return moved, err
		}
		if err = a.archiveGroup(ctx, g); err != nil {
			if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return moved, err
			}
			if !errors.Is(err, ErrArchiveBusy) && !errors.Is(err, ErrArchiveMissing) && !errors.Is(err, wsmeta.ErrIntentPending) {
				a.logWorker(err)
			}
			a.coolDownGroup(g, time.Hour)
			continue
		}
		moved++
		remaining -= len(g.Members)
		for _, m := range g.Members {
			if m.Row.PromotedAt > 0 {
				a.rearchives.Add(1)
			}
		}
	}
	a.evictHitCap.Store(hitCap)
	return moved, nil
}
func (a *sessionArchive) notifyArchive(id string) {
	if a == nil {
		return
	}
	if id != "" {
		a.detachRefused.Delete(id)
	}
	if a.wake == nil {
		return
	}
	if id != "" {
		a.dirty.Store(id, struct{}{})
	}
	select {
	case a.wake <- struct{}{}:
	default:
	}
}
func (a *sessionArchive) runWorker(ctx context.Context) {
	// The timer is injectable; production debounce never starts on a request lane.
	timer := a.after
	if timer == nil {
		timer = time.After
	}
	if ready, ok := a.rt.(SessionArchiveReady); ok {
		if err := ready.WaitArchiveReady(ctx); err != nil {
			if ctx.Err() != nil {
				return
			}
			a.logWorker(err)
		}
	}
	a.notifyArchive("")
	backoff := time.Second
	for {
		done, err := a.migrateStep(ctx)
		if err != nil {

			if ctx.Err() != nil {
				return
			}
			a.logWorker(err)
			due := timer(backoff)
			backoff = min(2*backoff, 5*time.Minute)
			waiting := true
			for waiting {
				select {
				case <-ctx.Done():
					return
				case <-due:
					waiting = false
				case <-a.wake:
					a.serviceArchiveWake(ctx)
				}
			}
			continue
		}
		backoff = time.Second
		if done {
			break
		}
	}
	maintenance := time.NewTicker(coldReadIdle)
	defer maintenance.Stop()
	previous := a.hotCount()
	var due <-chan time.Time
	if previous > archiveHotTarget {
		due = timer(30 * time.Second)
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-a.wake:
			a.serviceArchiveWake(ctx)
			count := a.hotCount()
			if count != previous {
				previous = count
				if due == nil {
					due = timer(30 * time.Second)
				}
			}
		case <-maintenance.C:
			a.pruneAdmissions()
		case <-due:
			due = nil
			moved, err := a.evictPass(ctx)
			if err != nil {
				a.logWorker(err)
				due = timer(backoff)
				backoff = min(2*backoff, 5*time.Minute)
				continue
			}
			backoff = time.Second
			previous = a.hotCount()
			if previous > archiveHotTarget {
				delay := time.Hour
				if moved > 0 || a.evictHitCap.Load() {
					delay = 30 * time.Second
				}
				due = timer(delay)
			}
		}
	}
}
func (a *sessionArchive) logWorker(err error) {
	if a.daemon != nil && a.daemon.log != nil {
		a.daemon.log.Write([]byte("dashboard: archive worker: " + err.Error() + "\n"))
	}
}
func (a *sessionArchive) refreshArchiveCounts(ctx context.Context, id string) error {
	rows, err := a.meta.CatalogGet(ctx, []string{id})
	if err != nil {
		return err
	}
	row, ok := rows[id]
	if !ok || row.Location != wsmeta.ArchiveArchived {
		return nil
	}
	unread, asks, acks := row.UnreadMail, row.OpenAsks, row.OpenAcks
	if a.idx != nil {
		if s, ok := a.idx.PeekSession(id); ok {
			asks = s.CountPolicy
			acks = s.CountUnheldAcks
		}
	}
	var session Session
	_ = json.Unmarshal(row.RowJSON, &session)
	if a.daemon != nil {
		if source, ok := a.daemon.source.(interface {
			ArchiveCounts(Registration) (int, int, bool)
		}); ok {
			if q, k, known := source.ArchiveCounts(session.Registration); known {
				asks = q
				acks = k
			}
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.invalidate(id)
	_, err = a.meta.CatalogSetCounts(ctx, id, unread, asks, acks)
	return err
}

func (s agentSessions) ArchiveCounts(reg Registration) (int, int, bool) {
	if source, ok := s.inner.(interface {
		ArchiveCounts(Registration) (int, int, bool)
	}); ok {
		return source.ArchiveCounts(reg)
	}
	return 0, 0, false
}

// Reconcile a bounded hot projection with a promotion/move that raced its
// collection. The location mutex covers only the SQLite comparison+commit.
func (a *sessionArchive) putChangedHotRows(ctx context.Context, rows []wsmeta.CatalogRow) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	validRows := make([]wsmeta.CatalogRow, 0, len(rows))
	ids := make([]string, 0, len(rows))
	skipped := 0
	for _, r := range rows {
		if !ValidReplyID(r.ReplyID) {
			skipped++
			continue
		}
		validRows = append(validRows, r)
		ids = append(ids, r.ReplyID)
	}
	a.logSkippedInvalidIDsOnce(skipped)
	if len(validRows) == 0 {
		return nil
	}
	fresh, err := a.meta.CatalogGet(ctx, ids)
	if err != nil {
		return err
	}
	changed := validRows[:0]
	for _, r := range validRows {
		current := fresh[r.ReplyID]
		if current.Location != "" && current.Location != wsmeta.ArchiveHot && current.Location != wsmeta.ArchivePendingHot {
			continue
		}
		if current.PromotedAt != r.PromotedAt {
			continue
		}
		if _, ok := a.idx.PeekSession(r.ReplyID); !ok {
			continue
		}
		if !reflect.DeepEqual(current, r) {
			changed = append(changed, r)
		}
	}
	if len(changed) == 0 {
		return nil
	}
	return a.meta.CatalogPutBatch(ctx, changed, nil)
}

func (a *sessionArchive) serviceArchiveWake(ctx context.Context) {
	a.pruneAdmissions()
	a.dirty.Range(func(k, v any) bool {
		a.dirty.Delete(k)
		id := k.(string)
		if !ValidReplyID(id) {
			return true
		}
		if err := a.refreshArchiveCounts(ctx, id); err != nil {
			a.logWorker(err)
		}
		return true
	})
	if err := a.repairStep(ctx); err != nil {
		a.logWorker(err)
	}
}
