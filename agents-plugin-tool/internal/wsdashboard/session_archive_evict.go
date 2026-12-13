package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/kang-sw/devenv/internal/wsmeta"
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

func (a *sessionArchive) notifyArchive(id string) {
	if a == nil {
		return
	}
	if id != "" {
		if _, refused := a.detachRefused.LoadAndDelete(id); refused {
			a.evictRetry.Store(id, struct{}{})
		}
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

// serviceArchiveWake keeps notification handling O(1): dirty IDs wait for the
// coalesced upkeep cadence (session_archive_hot.go).
func (a *sessionArchive) serviceArchiveWake(ctx context.Context) {
	a.pruneAdmissions()
	if err := a.repairStep(ctx); err != nil {
		a.logWorker(err)
	}
}
