package wsagent

import (
	"context"
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

// A committed recipient may accept routed arrivals. Keep the lifecycle and
// migration guards independent from the temporary routing fence. Startup
// installs every operation before it attempts the first settlement.
func (r *Runner) holdMoveRecipient(op, id string) {
	r.mu.Lock()
	if r.migrating == nil {
		r.migrating = make(map[string]struct{})
	}
	r.migrating[id] = struct{}{}
	r.mu.Unlock()
	c := &r.sessionRedirectCache
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.settling == nil {
		c.settling = make(map[string]map[string]bool)
	}
	if c.settling[id] == nil {
		c.settling[id] = make(map[string]bool)
	}
	c.settling[id][op] = true
}

// Only used before startup publishes conversations. Live execution already
// owns both reservations and drops them in its normal completion path.
func (r *Runner) releaseStartupRecipient(op, id string) {
	c := &r.sessionRedirectCache
	c.mu.Lock()
	delete(c.settling[id], op)
	last := len(c.settling[id]) == 0
	if last {
		delete(c.settling, id)
	}
	c.mu.Unlock()
	if last {
		r.endSessionMigration(id)
	}
}

// Only after the last sweep and source settlement (or verified purge).
// The durable retry deletion flushes any preceding relaxed record write.
func (r *Runner) completeMoveTransfer(ctx context.Context, op, dst string) bool {
	if r.meta != nil {
		if err := r.meta.CompleteSessionMigration(ctx, op); err != nil {
			fmt.Fprintf(r.opts.Log, "agent: settle migration %s: %v\n", op, err)
			return false
		}
	}
	return r.publishMoveMail(ctx, op, dst)
}

func (r *Runner) publishMoveMail(ctx context.Context, op, dst string) bool {
	m := r.opts.SessionMigration
	if err := m.ClearMailReceipt(ctx, op); err != nil {
		fmt.Fprintf(r.opts.Log, "agent: clear migration receipt %s: %v\n", op, err)
		return false
	}
	if err := m.ReleaseMoveMail(op, dst); err != nil {
		fmt.Fprintf(r.opts.Log, "agent: release migration %s: %v\n", op, err)
		return false
	}
	return true
}

type startupMove struct {
	wsmeta.SessionMigrationRetry
	orphan bool // receipt survived deletion of the retry
	legacy bool // interrupted retirement predates the retry table
}

// List receipts together with retries. A retry deleted in this run must not
// get a second chance at publication through the orphan path in this run.
func (r *Runner) startupMoveInventory() ([]startupMove, error) {
	if r.meta == nil {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), migrationStartupTimeout)
	defer cancel()
	retries, err := r.meta.SessionMigrationRetries(ctx)
	seen := make(map[string]bool, len(retries))
	var moves []startupMove
	for _, retry := range retries {
		seen[retry.OpID] = true
		moves = append(moves, startupMove{SessionMigrationRetry: retry})
	}
	if m := r.opts.SessionMigration; m != nil {
		ids, listErr := m.MailReceiptIDs(ctx)
		if listErr != nil {
			return moves, listErr
		}
		for _, op := range ids {
			if seen[op] {
				continue
			}
			src, dst, ok := strings.Cut(op, ":")
			if !ok || !wsdashboard.ValidReplyID(src) || !wsdashboard.ValidReplyID(dst) || src == dst {
				err = fmt.Errorf("invalid migration receipt ID %q", op)
				continue
			}
			moves = append(moves, startupMove{orphan: true, SessionMigrationRetry: wsmeta.SessionMigrationRetry{
				OpID: op, SourceReplyID: src, TargetReplyID: dst,
			}})
		}
	}
	return moves, err
}

func (r *Runner) settleStartupMoves(all []Record, index map[string]*Record) (map[string]wsmeta.SessionRedirect, map[string]bool) {
	moves, inventoryErr := r.startupMoveInventory()
	tombs, unknown := r.startupSessionRedirects(all, moves)
	pending := make(map[string]string, len(moves))
	for _, move := range moves {
		src, dst := move.SourceReplyID, move.TargetReplyID
		if move.OpID != migrationOperationID(src, dst) || pending[src] != "" ||
			!wsdashboard.ValidReplyID(src) || !wsdashboard.ValidReplyID(dst) || src == dst {
			unknown[src], unknown[dst] = true, true
		}
		pending[src] = dst
	}
	for id, tomb := range tombs {
		dst := tomb.TargetReplyID
		if !wsdashboard.ValidReplyID(dst) || dst == id || tomb.Reason != wsmeta.SessionRedirectMove {
			unknown[id] = true
		}
		if rec := index[id]; rec != nil {
			if rec.RetiredNonRecoverable && rec.RedirectTo != dst {
				unknown[id], unknown[rec.RedirectTo], unknown[dst] = true, true, true
				continue
			}
			rec.RetiredNonRecoverable, rec.RedirectTo = true, dst
		}
	}
	if inventoryErr != nil {
		// No proof of absence for any recipient, even one whose source
		// was purged or whose migration notice was already consumed.
		fmt.Fprintf(r.opts.Log, "agent: startup: incomplete migration inventory: %v\n", inventoryErr)
	}
	for i := range all {
		rec := &all[i]
		id, dst := rec.ReplyID, rec.RedirectTo
		if inventoryErr != nil && rec.Lead && rec.Parent == nil {
			unknown[id] = true
		}
		if pending[id] != "" || rec.handedOff() || !rec.RetiredNonRecoverable ||
			rec.ClosedAt != "" && len(rec.Mail) == 0 && inventoryErr == nil {
			continue
		}
		if !wsdashboard.ValidReplyID(dst) || dst == id {
			unknown[id] = true
			continue
		}
		pending[id] = dst
		moves = append(moves, startupMove{legacy: true, SessionMigrationRetry: wsmeta.SessionMigrationRetry{
			OpID: migrationOperationID(id, dst), SourceReplyID: id, TargetReplyID: dst,
			ClaimedMail: rec.Mail, CreatedAt: tombs[id].RetiredAt,
		}})
	}

	// Resolve every path before mutating any row. In particular, B -> C
	// cannot settle first and hide the fact that A -> B targets retired B.
	for _, move := range moves {
		src, dst := move.SourceReplyID, move.TargetReplyID
		if target := tombs[src].TargetReplyID; target != dst && (target != "" || !move.orphan && !move.legacy) {
			unknown[src], unknown[dst] = true, true
		}
		r.fenceStartupMove(move, pending, tombs, index, unknown)
	}
	for _, move := range moves {
		src, dst := move.SourceReplyID, move.TargetReplyID
		if inventoryErr != nil || unknown[src] || unknown[dst] {
			unknown[src], unknown[dst] = true, true
			fmt.Fprintf(r.opts.Log, "agent %s: startup: unverified or chained move to %s, deferring recovery\n", src, dst)
			continue
		}
		if r.settleStartupMove(move, tombs[src], index, unknown) {
			r.releaseStartupRecipient(move.OpID, dst)
		}
	}
	return tombs, unknown
}

// Follow only paths reachable from unsettled operations. A purged hop
// still has a keyed tombstone. A surviving older hop may have only a flag.
// Keep each original operation identity even at the terminal recipient.
func (r *Runner) fenceStartupMove(move startupMove, pending map[string]string, tombs map[string]wsmeta.SessionRedirect, index map[string]*Record, unknown map[string]bool) {
	ctx, cancel := context.WithTimeout(context.Background(), migrationStartupTimeout)
	defer cancel()
	src, dst := move.SourceReplyID, move.TargetReplyID
	visited := map[string]bool{}
	for id := dst; id != "" && !visited[id]; {
		visited[id] = true
		r.holdMoveRecipient(move.OpID, id)
		if m := r.opts.SessionMigration; m != nil {
			if err := m.FenceMoveMail(move.OpID, id); err != nil {
				fmt.Fprintf(r.opts.Log, "agent: startup: fence migration %s at %s: %v\n", move.OpID, id, err)
				unknown[id] = true
			}
		}
		if unknown[id] || !wsdashboard.ValidReplyID(id) {
			unknown[src], unknown[dst] = true, true
		}
		rec := index[id]
		tomb, found := tombs[id]
		if rec == nil && r.meta != nil && !found && !unknown[id] {
			var err error
			tomb, found, err = r.meta.SessionRedirect(ctx, id)
			if err == nil && !found {
				rec, err = r.storedMigrationRecord(id)
			}
			if err != nil {
				fmt.Fprintf(r.opts.Log, "agent %s: startup: verify move recipient: %v\n", id, err)
				unknown[id], unknown[src], unknown[dst] = true, true, true
			}
		}
		next := pending[id]
		if found {
			next = tomb.TargetReplyID
		} else if rec != nil && rec.RetiredNonRecoverable {
			next = rec.RedirectTo
		} else if next == "" {
			if id != dst {
				unknown[id] = true
			}
			break
		}
		unknown[src], unknown[id], unknown[dst] = true, true, true
		id = next
	}
}
