package wsagent

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

const migrationStartupTimeout = 30 * time.Second

// reconcileSessionMigrationsAtStart runs before any record is admitted.
// Retry rows outlive session purge, so even an empty snapshot needs recovery.
func (r *Runner) reconcileSessionMigrationsAtStart(all []Record) []Record {
	// Clone completion is independent of Move tombstones. Remove every
	// incomplete destination before indexing, including closed records
	// that could otherwise be reopened and rows with a consumed notice.
	all = slices.DeleteFunc(all, func(rec Record) bool {
		if !rec.CloneIncomplete {
			return false
		}
		r.discardIncompleteClone(rec)
		return true
	})
	index := make(map[string]*Record, len(all))
	for i := range all {
		index[all[i].ReplyID] = &all[i]
	}

	tombs, unknown := r.settleStartupMoves(all, index)

	for i := range all {
		rec := &all[i]
		n := rec.MigrationNotice
		if rec.ClosedAt != "" || rec.handedOff() || n == nil || n.Mode != string(wsdashboard.MigrationMove) {
			continue
		}
		if unknown[rec.ReplyID] || unknown[n.SourceReplyID] {
			unknown[rec.ReplyID] = true
			continue
		}
		src := index[n.SourceReplyID]
		if tombs[n.SourceReplyID].TargetReplyID == rec.ReplyID ||
			(src != nil && src.RetiredNonRecoverable && src.RedirectTo == rec.ReplyID) {
			continue
		}
		rec.PendingCompaction, rec.QuotaContinuation = nil, nil
		if !r.persistClosedAtStart(rec) {
			fmt.Fprintf(r.opts.Log, "agent %s: startup: close abandoned move destination (source %s): record write failed; closed for this run\n", rec.ReplyID, n.SourceReplyID)
			continue
		}
		fmt.Fprintf(r.opts.Log, "agent %s: startup: closed abandoned move destination (source %s never retired)\n", rec.ReplyID, n.SourceReplyID)
	}
	if len(unknown) == 0 {
		return all
	}
	// A deferred parent must not make its children look orphaned.
	for changed := true; changed; {
		changed = false
		for i := range all {
			rec := &all[i]
			if !unknown[rec.ReplyID] && rec.Parent != nil && unknown[rec.Parent.ReplyID] {
				unknown[rec.ReplyID], changed = true, true
			}
		}
	}
	for id := range unknown {
		r.deferMigrationRecovery(id)
	}
	return slices.DeleteFunc(all, func(rec Record) bool { return unknown[rec.ReplyID] })
}

// Keep the marker for another startup if external cleanup fails. Never
// admit the partial clone while cleanup or record deletion is outstanding.
func (r *Runner) discardIncompleteClone(rec Record) {
	id := rec.ReplyID
	r.fenceMigrationDestination(id)
	defer r.finishMigrationRouting("", id, false)
	err := errSessionMigrationDisabled
	if stores := r.opts.SessionMigration; stores != nil {
		ctx, cancel := context.WithTimeout(context.Background(), migrationStartupTimeout)
		err = stores.DiscardDestination(ctx, MigrationSessionRef{ReplyID: id, WSKey: rec.WSKey, Root: rec.Root})
		cancel()
	}
	if err == nil {
		err = r.discardMigratedLead(id)
	}
	if err != nil {
		r.deferMigrationRecovery(id)
		fmt.Fprintf(r.opts.Log, "agent %s: startup: discard incomplete clone: %v\n", id, err)
	}
}

// A failed batch says nothing about absence. Resolve individual keys on
// that exceptional path and defer only the identities still in doubt.
func (r *Runner) startupSessionRedirects(all []Record, moves []startupMove) (map[string]wsmeta.SessionRedirect, map[string]bool) {
	unknown := map[string]bool{}
	if r.meta == nil {
		return nil, unknown
	}
	ids := make([]string, 0, len(all)+2*len(moves))
	for i := range all {
		rec := &all[i]
		if rec.Lead && rec.Parent == nil {
			ids = append(ids, rec.ReplyID)
		}
		if n := rec.MigrationNotice; n != nil && n.Mode == string(wsdashboard.MigrationMove) && n.SourceReplyID != "" {
			ids = append(ids, n.SourceReplyID)
		}
	}
	for _, move := range moves {
		ids = append(ids, move.SourceReplyID, move.TargetReplyID)
	}
	ctx, cancel := context.WithTimeout(context.Background(), migrationStartupTimeout)
	defer cancel()
	tombs, err := r.meta.SessionRedirectsFor(ctx, ids)
	if err == nil {
		return tombs, unknown
	}
	fmt.Fprintf(r.opts.Log, "agent: startup: read session redirects: %v\n", err)
	tombs = map[string]wsmeta.SessionRedirect{}
	for _, id := range ids {
		if unknown[id] || ctx.Err() != nil {
			unknown[id] = true
			continue
		}
		t, found, err := r.meta.SessionRedirect(ctx, id)
		if err != nil {
			unknown[id] = true
		} else if found {
			tombs[id] = t
		}
	}
	return tombs, unknown
}

// storedMigrationRecord checks both authorities, including archived rows,
// without making the record resident. Only a verified purge returns nil,nil.
func (r *Runner) storedMigrationRecord(id string) (*Record, error) {
	ctx, cancel := context.WithTimeout(context.Background(), migrationStartupTimeout)
	defer cancel()
	private, found, err := r.meta.DurableAgentRecord(ctx, id)
	if err != nil {
		return nil, err
	}
	raw := private.JSON
	if !found {
		row, ok, err := r.meta.Record(ctx, id)
		if err != nil || !ok {
			return nil, err
		}
		raw = row.JSON
	}
	rec, err := decodeRecord("migration source", id, raw)
	if err != nil {
		return nil, err
	}
	if found != r.durableProcess(rec.Backend) || found && private.Backend != rec.Backend {
		return nil, fmt.Errorf("unresolved migration record authority for %s", id)
	}
	return &rec, nil
}

func (r *Runner) settleStartupMove(move startupMove, tomb wsmeta.SessionRedirect, index map[string]*Record, unknown map[string]bool) bool {
	ctx, cancel := context.WithTimeout(context.Background(), migrationStartupTimeout)
	defer cancel()
	src, dst := move.SourceReplyID, move.TargetReplyID
	fail := func(err error) bool {
		fmt.Fprintf(r.opts.Log, "agent %s: startup: settle move to %s: %v\n", src, dst, err)
		unknown[src] = true
		return false
	}
	rec := index[src]
	if r.meta != nil {
		// Check private authority even when a common projection survived.
		// A skipped, unreadable private row is not evidence of purge.
		stored, err := r.storedMigrationRecord(src)
		if err != nil {
			return fail(err)
		}
		if rec == nil {
			rec = stored
		} else if stored == nil || rec.Backend != stored.Backend || rec.WSKey != stored.WSKey ||
			rec.ClosedAt != stored.ClosedAt || !slices.Equal(rec.Mail, stored.Mail) {
			return fail(fmt.Errorf("migration source changed since startup snapshot"))
		} else if move.orphan {
			rec = stored // inspect original flags before the tombstone overlay
		}
	}
	if rec != nil && (rec.handedOff() || rec.RetiredNonRecoverable && rec.RedirectTo != dst ||
		len(rec.Mail) != 0 && !slices.Equal(rec.Mail, move.ClaimedMail)) {
		return fail(fmt.Errorf("unverified source ownership"))
	}
	m := r.opts.SessionMigration
	if m == nil {
		return fail(errSessionMigrationDisabled)
	}
	if move.orphan {
		// A committed reversal has no tombstone. ClearMailReceipt knows
		// the direction and will leave returned mail at the source. Never
		// perform a forward transfer merely because a receipt survived.
		reversed := tomb.SourceReplyID == ""
		if rec != nil && (reversed && rec.RetiredNonRecoverable || !reversed && rec.ClosedAt == "") {
			return fail(fmt.Errorf("unverified orphan receipt"))
		}
		// Validate the receipt endpoints and protect late arrivals before
		// publication. The receipt already accounts for any claims.
		if err := m.ReserveMoveMail(ctx, move.OpID, src, dst, 0); err != nil {
			return fail(err)
		}
		if !r.publishMoveMail(ctx, move.OpID, dst) {
			if reversed {
				unknown[src] = true
			}
			return false
		}
		return true
	}
	if move.legacy && rec.ClosedAt == "" && index[dst] == nil {
		// Only a legacy Move with a verified missing destination may
		// roll back. A durable retry must roll forward even after purge.
		var target *Record
		var err error
		if r.meta != nil {
			target, err = r.storedMigrationRecord(dst)
			if err != nil {
				return fail(err)
			}
		}
		if target == nil {
			if tomb.SourceReplyID != "" {
				if err := r.forgetSessionRedirect(src); err != nil {
					return fail(err)
				}
			}
			rec.RetiredNonRecoverable, rec.RedirectTo = false, ""
			if err := r.persistAgentRecord(wsdashboard.SessionDir(r.opts.Dir, src), *rec); err != nil {
				return fail(err)
			}
			if err := m.ReleaseMoveMail(move.OpID, dst); err != nil {
				return fail(err)
			}
			return true
		}
	}

	// A receipt suppresses duplicate claims inside the mailbox. Always
	// provide the full count so an interrupted first sweep is protected.
	if err := m.ReserveMoveMail(ctx, move.OpID, src, dst, len(move.ClaimedMail)); err != nil {
		return fail(err)
	}
	if move.legacy {
		at := tomb.RetiredAt
		if tomb.SourceReplyID == "" {
			at = r.opts.Now().UnixMilli()
		}
		retry, err := r.beginMoveTransfer(src, dst, move.ClaimedMail, at)
		if err != nil {
			return fail(err)
		}
		rec.Mail = nil
		move.SessionMigrationRetry = retry
	}
	return r.recoverMoveTransfer(ctx, rec, move.SessionMigrationRetry)
}

// Older retries could leave two copies of a claim. Before handing it to
// the mailbox, make the source non-runnable even for a reader unaware of
// redirects. Keep its closed copy until the mailbox confirms transfer.
func (r *Runner) recoverMoveTransfer(ctx context.Context, rec *Record, retry wsmeta.SessionMigrationRetry) bool {
	id, dst := retry.SourceReplyID, retry.TargetReplyID
	if rec != nil {
		rec.RetiredNonRecoverable, rec.RedirectTo = true, dst
		if rec.ClosedAt == "" {
			rec.PendingCompaction, rec.QuotaContinuation = nil, nil
			if len(rec.Mail) != 0 {
				if !r.closeLegacyClaimOwner(rec) {
					return false
				}
			} else if !r.persistClosedAtStart(rec) {
				return false
			}
		}
	}
	if err := r.opts.SessionMigration.TransferMail(ctx, retry.OpID, id, dst, retry.ClaimedMail); err != nil {
		fmt.Fprintf(r.opts.Log, "agent %s: startup: transfer mail to %s: %v\n", id, dst, err)
		return false
	}
	if rec != nil && len(rec.Mail) != 0 {
		next := *rec
		next.Mail = nil
		if err := r.persistAgentRecord(wsdashboard.SessionDir(r.opts.Dir, id), next); err != nil {
			fmt.Fprintf(r.opts.Log, "agent %s: startup: settle retired record: %v\n", id, err)
			return false
		}
		*rec = next
	}
	return r.completeMoveTransfer(ctx, retry.OpID, dst)
}

// An ordinary common record patch is a relaxed write. Here a mailbox
// commit depends on the close surviving a crash, so commit the runnable
// record and its private/common projection with the durable write class.
func (r *Runner) closeLegacyClaimOwner(rec *Record) bool {
	now := r.opts.Now()
	stampClosed(rec, now)
	id := rec.ReplyID
	if err := r.transferAgentRecord(wsdashboard.SessionDir(r.opts.Dir, id), *rec); err != nil {
		fmt.Fprintf(r.opts.Log, "agent %s: startup: close migration claim owner: %v\n", id, err)
		return false
	}
	if err := wsdashboard.WriteRegistration(r.opts.Dir, registration(*rec, now)); err != nil {
		fmt.Fprintf(r.opts.Log, "agent %s: registration write: %v\n", id, err)
	}
	r.notify(id, rec.Root)
	return true
}
