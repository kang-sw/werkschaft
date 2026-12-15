package wsagent

import (
	"context"
	"fmt"
	"slices"
	"strings"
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

	var retries []wsmeta.SessionMigrationRetry
	var retryErr error
	if r.meta != nil {
		ctx, cancel := context.WithTimeout(context.Background(), migrationStartupTimeout)
		retries, retryErr = r.meta.SessionMigrationRetries(ctx)
		cancel()
		if retryErr != nil {
			fmt.Fprintf(r.opts.Log, "agent: startup: read migration retries: %v\n", retryErr)
		}
	}

	tombs, unknown := r.startupSessionRedirects(all, retries)
	for id, t := range tombs {
		if rec := index[id]; rec != nil {
			rec.RetiredNonRecoverable = true
			rec.RedirectTo = t.TargetReplyID
		}
	}

	// Keep this set through receipt cleanup, including any operations
	// whose transfer, record write or durable retry deletion failed.
	pending := make(map[string]bool, len(retries))
	for _, retry := range retries {
		id, dst := retry.SourceReplyID, retry.TargetReplyID
		pending[id] = true
		if unknown[id] || unknown[dst] || tombs[id].TargetReplyID != dst || retry.OpID != migrationOperationID(id, dst) {
			fmt.Fprintf(r.opts.Log, "agent %s: startup: unverified move to %s, deferring recovery\n", id, dst)
			unknown[id], unknown[dst] = true, true
			continue
		}
		rec := index[id]
		if rec == nil || rec.handedOff() {
			// An archived or undecodable row is not proof of purge.
			var err error
			rec, err = r.storedMigrationRecord(id)
			if err != nil {
				fmt.Fprintf(r.opts.Log, "agent %s: startup: read move source: %v\n", id, err)
				unknown[id] = true
				continue
			}
		}
		r.recoverMoveTransfer(rec, retry)
	}

	// Legacy interrupted Moves have a tombstone or record flag but no
	// retry row. Some older recovery attempts already closed the source
	// with undelivered claims. Promote either case before transferring.
	for i := range all {
		rec := &all[i]
		id, dst := rec.ReplyID, rec.RedirectTo
		if pending[id] || unknown[id] || rec.handedOff() || !rec.RetiredNonRecoverable ||
			(rec.ClosedAt != "" && len(rec.Mail) == 0) {
			continue
		}
		if retryErr != nil || unknown[dst] {
			unknown[id] = true
			continue
		}
		retry, err := r.prepareLegacyMove(rec, index[dst], tombs[id])
		if err != nil {
			fmt.Fprintf(r.opts.Log, "agent %s: startup: prepare interrupted move: %v\n", id, err)
			unknown[id] = true
			continue
		}
		if retry.OpID == "" {
			continue // abandoned legacy Move with no destination
		}
		pending[id] = true
		r.recoverMoveTransfer(rec, retry)
	}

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
	if retryErr == nil && len(unknown) == 0 && r.meta != nil && r.opts.SessionMigration != nil {
		r.clearOrphanMoveReceipts(pending)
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

// prepareLegacyMove promotes old interrupted retirements to a durable
// retry. Only an open legacy source with a verified missing destination
// can roll back. A pending retry always commits forward, even after purge.
func (r *Runner) prepareLegacyMove(rec, target *Record, tomb wsmeta.SessionRedirect) (wsmeta.SessionMigrationRetry, error) {
	id, dst := rec.ReplyID, rec.RedirectTo
	if rec.ClosedAt == "" && target == nil && dst != "" && dst != id && r.meta != nil {
		var err error
		target, err = r.storedMigrationRecord(dst)
		if err != nil {
			return wsmeta.SessionMigrationRetry{}, err
		}
	}
	if rec.ClosedAt == "" && (target == nil || dst == id) {
		if tomb.SourceReplyID != "" {
			if err := r.forgetSessionRedirect(id); err != nil {
				return wsmeta.SessionMigrationRetry{}, err
			}
		}
		rec.RetiredNonRecoverable, rec.RedirectTo = false, ""
		return wsmeta.SessionMigrationRetry{}, r.persistAgentRecord(wsdashboard.SessionDir(r.opts.Dir, id), *rec)
	}
	at := tomb.RetiredAt
	if tomb.SourceReplyID == "" {
		at = r.opts.Now().UnixMilli()
	}
	return r.beginMoveTransfer(id, dst, rec.Mail, at)
}

// A failed batch says nothing about absence. Resolve individual keys on
// that exceptional path and defer only the identities still in doubt.
func (r *Runner) startupSessionRedirects(all []Record, retries []wsmeta.SessionMigrationRetry) (map[string]wsmeta.SessionRedirect, map[string]bool) {
	unknown := map[string]bool{}
	if r.meta == nil {
		return nil, unknown
	}
	ids := make([]string, 0, len(all)+len(retries))
	for i := range all {
		rec := &all[i]
		if rec.Lead && rec.Parent == nil {
			ids = append(ids, rec.ReplyID)
		}
		if n := rec.MigrationNotice; n != nil && n.Mode == string(wsdashboard.MigrationMove) && n.SourceReplyID != "" {
			ids = append(ids, n.SourceReplyID)
		}
	}
	for _, retry := range retries {
		ids = append(ids, retry.SourceReplyID)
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
	if found != r.durableProcess(rec.Backend) {
		return nil, fmt.Errorf("unresolved migration record authority for %s", id)
	}
	return &rec, nil
}

func (r *Runner) recoverMoveTransfer(rec *Record, retry wsmeta.SessionMigrationRetry) {
	ctx, cancel := context.WithTimeout(context.Background(), migrationStartupTimeout)
	defer cancel()
	id, dst := retry.SourceReplyID, retry.TargetReplyID
	err := errSessionMigrationDisabled
	if m := r.opts.SessionMigration; m != nil {
		err = m.TransferMail(ctx, retry.OpID, id, dst, retry.ClaimedMail)
	}
	if err != nil {
		fmt.Fprintf(r.opts.Log, "agent %s: startup: transfer mail to %s: %v\n", id, dst, err)
	}
	if rec != nil {
		dirty := !rec.RetiredNonRecoverable || rec.RedirectTo != dst
		rec.RetiredNonRecoverable, rec.RedirectTo = true, dst
		if err == nil && len(rec.Mail) != 0 {
			rec.Mail = nil
			dirty = true
		}
		if rec.ClosedAt == "" {
			rec.PendingCompaction, rec.QuotaContinuation = nil, nil
			if !r.persistClosedAtStart(rec) {
				return
			}
		} else if dirty {
			if writeErr := r.persistAgentRecord(wsdashboard.SessionDir(r.opts.Dir, id), *rec); writeErr != nil {
				fmt.Fprintf(r.opts.Log, "agent %s: startup: settle retired record: %v\n", id, writeErr)
				return
			}
		}
	}
	if err == nil {
		r.completeMoveTransfer(ctx, retry.OpID)
	}
}

// completeMoveTransfer is called only after the last sweep and durable
// removal of claimed mail (or verified purge). Release the receipt last.
func (r *Runner) completeMoveTransfer(ctx context.Context, opID string) {
	if r.meta != nil {
		if err := r.meta.CompleteSessionMigration(ctx, opID); err != nil {
			fmt.Fprintf(r.opts.Log, "agent: settle migration %s: %v\n", opID, err)
			return
		}
	}
	if err := r.opts.SessionMigration.ClearMailReceipt(ctx, opID); err != nil {
		fmt.Fprintf(r.opts.Log, "agent: clear migration receipt %s: %v\n", opID, err)
	}
}

// A crash after durable completion but before receipt deletion leaves
// only a mailbox key. Verify the source independently of the hot snapshot.
func (r *Runner) clearOrphanMoveReceipts(pending map[string]bool) {
	ctx, cancel := context.WithTimeout(context.Background(), migrationStartupTimeout)
	defer cancel()
	m := r.opts.SessionMigration
	ids, err := m.MailReceiptIDs(ctx)
	if err != nil {
		fmt.Fprintf(r.opts.Log, "agent: startup: list migration receipts: %v\n", err)
		return
	}
	for _, opID := range ids {
		src, dst, ok := strings.Cut(opID, ":")
		if !ok || pending[src] || !wsdashboard.ValidReplyID(src) || !wsdashboard.ValidReplyID(dst) || src == dst {
			continue
		}
		if ctx.Err() != nil {
			return
		}
		rec, err := r.storedMigrationRecord(src)
		if err != nil {
			fmt.Fprintf(r.opts.Log, "agent %s: startup: verify orphan receipt: %v\n", src, err)
			continue
		}
		if rec != nil && len(rec.Mail) > 0 {
			continue
		}
		if err := m.ClearMailReceipt(ctx, opID); err != nil {
			fmt.Fprintf(r.opts.Log, "agent: startup: clear migration receipt %s: %v\n", opID, err)
		}
	}
}
