package wsagent

import (
	"context"
	"fmt"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

// migrationStartupTimeout bounds each wsmeta read and mail transfer the
// startup Move reconciliation performs.
const migrationStartupTimeout = 30 * time.Second

// reconcileSessionMigrationsAtStart runs once per Start over the decoded
// records, before any record is loaded or started, and rewrites all in place:
//
//  1. Folds wsmeta Move tombstones onto top-level lead records (the only
//     sessions a Move retires), so a record rewritten without its retirement
//     flags is still retired and every later redirect/revival answer for a
//     resident id comes from memory. One batched primary-key query, bounded
//     by the resident top-level lead records.
//  2. An open record that is retired (tombstoned or flagged) is a Move source
//     a crash cut off between its tombstone and its close. When its
//     destination record exists, its claimed mail and reply-id queue move to
//     the destination and it is closed as retired; otherwise the tombstone is
//     forgotten, its flags cleared, and it stays an ordinary open session.
//  3. An open Move destination whose one-time notice is still pending and
//     whose source carries no tombstone to it is a Move that never committed:
//     it is closed (not deleted). Clone destinations are left as they are.
//
// The source of 2 is never started as a live conversation, so a crash can
// leave at most one live session per moved identity.
func (r *Runner) reconcileSessionMigrationsAtStart(all []Record) {
	if r == nil || len(all) == 0 {
		return
	}
	index := make(map[string]int, len(all))
	for i := range all {
		index[all[i].ReplyID] = i
	}

	tombs := r.startupSessionRedirects(all)
	for id, t := range tombs {
		i, ok := index[id]
		if !ok || t.TargetReplyID == "" || t.TargetReplyID == id {
			continue
		}
		all[i].RetiredNonRecoverable = true
		all[i].RedirectTo = t.TargetReplyID
	}

	for i := range all {
		rec := &all[i]
		if rec.ClosedAt != "" || rec.handedOff() || !rec.RetiredNonRecoverable {
			continue
		}
		_, durable := tombs[rec.ReplyID]
		r.settleInterruptedMoveSourceAtStart(rec, index, durable)
	}

	for i := range all {
		rec := &all[i]
		n := rec.MigrationNotice
		if rec.ClosedAt != "" || rec.handedOff() || n == nil || n.Mode != string(wsdashboard.MigrationMove) {
			continue
		}
		committed := false
		if t, ok := tombs[n.SourceReplyID]; ok && t.TargetReplyID == rec.ReplyID {
			committed = true
		} else if si, ok := index[n.SourceReplyID]; ok && all[si].RetiredNonRecoverable && all[si].RedirectTo == rec.ReplyID {
			committed = true
		}
		if committed {
			continue
		}
		rec.PendingCompaction, rec.QuotaContinuation = nil, nil
		if !r.persistClosedAtStart(rec) {
			fmt.Fprintf(r.opts.Log, "agent %s: startup: close abandoned move destination (source %s): record write failed; closed for this run\n", rec.ReplyID, n.SourceReplyID)
			continue
		}
		fmt.Fprintf(r.opts.Log, "agent %s: startup: closed abandoned move destination (source %s never retired)\n", rec.ReplyID, n.SourceReplyID)
	}
}

// startupSessionRedirects answers the wsmeta tombstones of the records a
// Move can have retired (top-level leads) and of the sources named by
// pending Move notices. Nil without wsmeta or on a read error (logged): the
// record-local flags then stand alone.
func (r *Runner) startupSessionRedirects(all []Record) map[string]wsmeta.SessionRedirect {
	if r.meta == nil {
		return nil
	}
	ids := make([]string, 0, len(all))
	for i := range all {
		rec := &all[i]
		if rec.Lead && rec.Parent == nil {
			ids = append(ids, rec.ReplyID)
		}
		if n := rec.MigrationNotice; n != nil && n.SourceReplyID != "" {
			ids = append(ids, n.SourceReplyID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), migrationStartupTimeout)
	defer cancel()
	tombs, err := r.meta.SessionRedirectsFor(ctx, ids)
	if err != nil {
		fmt.Fprintf(r.opts.Log, "agent: startup: read session redirects: %v\n", err)
		return nil
	}
	return tombs
}

// settleInterruptedMoveSourceAtStart settles one open, retired record rec
// (see reconcileSessionMigrationsAtStart, case 2). durable reports whether
// wsmeta holds its tombstone.
func (r *Runner) settleInterruptedMoveSourceAtStart(rec *Record, index map[string]int, durable bool) {
	id, target := rec.ReplyID, rec.RedirectTo
	if _, ok := index[target]; target == "" || target == id || !ok {
		// The destination never became durable: the Move did not happen.
		if durable {
			if err := r.forgetSessionRedirect(id); err != nil {
				// Keep it retired rather than risk a second live identity.
				fmt.Fprintf(r.opts.Log, "agent %s: startup: forget move redirect to missing %q: %v; closing as retired\n", id, target, err)
				r.closeInterruptedMoveSourceAtStart(rec, target)
				return
			}
		}
		rec.RetiredNonRecoverable, rec.RedirectTo = false, ""
		if err := r.persistAgentRecord(wsdashboard.SessionDir(r.opts.Dir, id), *rec); err != nil {
			fmt.Fprintf(r.opts.Log, "agent %s: startup: clear move retirement: record write: %v\n", id, err)
		}
		fmt.Fprintf(r.opts.Log, "agent %s: startup: move destination %q is missing; kept as an open session\n", id, target)
		return
	}
	if !durable && r.meta != nil {
		// Flag-only retirement: make the tombstone durable so revival
		// guards and redirects survive the record's purge.
		if err := r.recordSessionRedirect(id, target, r.opts.Now()); err != nil {
			fmt.Fprintf(r.opts.Log, "agent %s: startup: record move redirect to %s: %v\n", id, target, err)
		}
	}
	if m := r.opts.SessionMigration; m != nil {
		ctx, cancel := context.WithTimeout(context.Background(), migrationStartupTimeout)
		err := m.TransferMail(ctx, migrationOperationID(id, target), id, target, rec.Mail)
		cancel()
		if err != nil {
			// The claimed texts stay on the closed record rather than vanish.
			fmt.Fprintf(r.opts.Log, "agent %s: startup: transfer mail to %s: %v\n", id, target, err)
		} else {
			rec.Mail = nil
		}
	} else if len(rec.Mail) > 0 {
		fmt.Fprintf(r.opts.Log, "agent %s: startup: session migration disabled; %d claimed mail kept on the retired record\n", id, len(rec.Mail))
	}
	r.closeInterruptedMoveSourceAtStart(rec, target)
}

func (r *Runner) closeInterruptedMoveSourceAtStart(rec *Record, target string) {
	rec.RetiredNonRecoverable = true
	if target != "" && target != rec.ReplyID {
		rec.RedirectTo = target
	}
	rec.PendingCompaction, rec.QuotaContinuation = nil, nil
	if !r.persistClosedAtStart(rec) {
		fmt.Fprintf(r.opts.Log, "agent %s: startup: close interrupted move source: record write failed; closed for this run\n", rec.ReplyID)
		return
	}
	fmt.Fprintf(r.opts.Log, "agent %s: startup: closed interrupted move source as retired (moved to %s)\n", rec.ReplyID, rec.RedirectTo)
}
