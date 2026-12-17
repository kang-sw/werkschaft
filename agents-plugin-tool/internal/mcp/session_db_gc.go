package mcp

import (
	"context"
	"fmt"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// cacheGCLoop defaults to six hours: 12h skips one standard pass after a
// fruitless cycle; 24h avoids maintenance every pass while bounding idle debt.
const (
	sessionGCNoProgressRetry    = 12 * time.Hour
	sessionGCMaintenanceAge     = 24 * time.Hour
	sessionGCMaintenanceDeletes = 64
)

type sessionGCRow struct {
	key, reply, parent, policy, scope, root string
	activity                                int64
	identity                                []byte
}

// pruneSessionRows is called only on a pinned database by cacheGCLoop.
// Each pass examines at most 512 identities. Keyset continuation ensures that
// permanently retained old leads cannot starve older eligible workers.
func (db *sessionDB) pruneSessionRows(ctx context.Context, records *SessionRecordCaches, now time.Time, retention time.Duration, check wsdashboard.SessionGCCheck) (deleted []string, retErr error) {
	if db == nil || db.db == nil || !db.complete.Load() || retention <= 0 || check == nil || ctx.Err() != nil {
		return nil, nil
	}
	defer func() {
		if ctx.Err() != nil {
			return
		}
		if db.gcMaintenanceAt.IsZero() || now.Sub(db.gcMaintenanceAt) >= sessionGCMaintenanceAge || db.gcDeleted >= sessionGCMaintenanceDeletes {
			// The bound handle is pinned; keep file I/O outside the cache mutex.
			err := db.gcMaintain(ctx)
			if err == nil {
				db.gcMaintenanceAt = now
				db.gcDeleted = 0
			} else if retErr == nil {
				retErr = err
			}
		}
	}()
	if now.Before(db.gcRetryAt) {
		return nil, nil
	}
	cutoff := now.Add(-retention).UnixNano()
	for batch := 0; batch < 8; batch++ {
		rows, err := db.gcRows(ctx, cutoff)
		if err != nil {
			return deleted, err
		}
		if len(rows) == 0 {
			db.gcActivity, db.gcKey = 0, ""
			if !db.gcProgress {
				db.gcRetryAt = now.Add(sessionGCNoProgressRetry)
			}
			db.gcProgress = false
			break
		}
		last := rows[len(rows)-1]
		candidates := make([]wsdashboard.SessionGCCandidate, 0, len(rows))
		valid := make([]sessionGCRow, 0, len(rows))
		for _, row := range rows {
			rec, err := parseSessionIdentity(row.identity)
			if err != nil || !sessionKeyFilenamePattern.MatchString(row.key) || row.reply != wsmailbox.ReplyID(row.key) ||
				rec.Parent != row.parent || rec.Scope != row.scope || rec.Root != row.root || rec.CompanionRole != "" ||
				row.activity <= 0 {
				continue
			}
			valid = append(valid, row)
			candidates = append(candidates, wsdashboard.SessionGCCandidate{ReplyID: row.reply, Harness: rec.Harness, ParentlessLead: rec.Scope == "lead" && rec.Parent == ""})
		}
		if ctx.Err() != nil {
			return deleted, ctx.Err()
		}
		if len(candidates) == 0 {
			db.gcActivity, db.gcKey = last.activity, last.key
			continue
		}
		// No SQL rows, transaction, session key lock, or db.mu survives this call.
		approved, err := check(ctx, candidates)
		if err != nil {
			return deleted, err
		}
		if ctx.Err() != nil {
			return deleted, ctx.Err()
		}
		for _, row := range valid {
			if !approved[row.reply] {
				continue
			}
			if ctx.Err() != nil {
				return deleted, ctx.Err()
			}
			removed, err := db.gcDelete(ctx, row, cutoff)
			if err != nil {
				return deleted, err
			}
			if !removed {
				continue
			}
			deleted = append(deleted, row.key)
			db.gcProgress = true
			db.gcDeleted++
			if records != nil {
				guard := records.touchGuard(db.dirs)
				guard.touchMu.Lock()
				delete(guard.lastTouched, row.key)
				guard.touchMu.Unlock()
			}
		}
		// Advance only after examining the whole page; failures retry it immediately.
		db.gcActivity, db.gcKey = last.activity, last.key
	}
	return deleted, nil
}

func (db *sessionDB) gcRows(ctx context.Context, cutoff int64) ([]sessionGCRow, error) {
	db.mu.Lock()
	defer db.mu.Unlock()
	rows, err := db.db.QueryContext(ctx, `SELECT key, reply_id, parent, policy_parent, scope, root, last_touched_at, identity
 FROM sessions INDEXED BY sessions_activity
 WHERE (last_touched_at, key) > (?, ?) AND last_touched_at < ?
 ORDER BY last_touched_at, key LIMIT 64`, db.gcActivity, db.gcKey, cutoff)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []sessionGCRow
	for rows.Next() {
		var r sessionGCRow
		if err := rows.Scan(&r.key, &r.reply, &r.parent, &r.policy, &r.scope, &r.root, &r.activity, &r.identity); err != nil {
			return nil, err
		}
		result = append(result, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	return result, nil
}

func (db *sessionDB) gcDelete(ctx context.Context, r sessionGCRow, cutoff int64) (bool, error) {
	unlock := lockSessionKey(db.dirs, r.key)
	defer unlock()
	db.mu.Lock()
	defer db.mu.Unlock()
	// All retained children protect their ancestry, regardless of policy approval.
	// Duplicate reply IDs fail closed across the entire indexed store.
	result, err := db.db.ExecContext(ctx, `DELETE FROM sessions
 WHERE key = ? AND reply_id = ? AND last_touched_at = ? AND last_touched_at < ?
 AND identity = ? AND parent = ? AND policy_parent = ? AND scope = ? AND root = ?
 AND NOT EXISTS (SELECT 1 FROM sessions AS child INDEXED BY sessions_parent WHERE child.parent = ?)
 AND NOT EXISTS (SELECT 1 FROM sessions AS child INDEXED BY sessions_policy WHERE child.policy_parent = ?)
 AND NOT EXISTS (SELECT 1 FROM sessions AS duplicate INDEXED BY sessions_reply WHERE duplicate.reply_id = ? AND duplicate.key <> ?)`,
		r.key, r.reply, r.activity, cutoff, r.identity, r.parent, r.policy, r.scope, r.root, r.key, r.key, r.reply, r.key)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	if n != 0 {
		db.invalidateLocked(r.key)
		db.invalidateSidecar(r.key)
	}
	return n != 0, nil
}

// incremental_vacuum yields once per reclaimed page; Exec stops after the
// first yield with this driver. Drain through SQLITE_DONE before checkpointing.
func (db *sessionDB) gcMaintain(ctx context.Context) error {
	rows, err := db.db.QueryContext(ctx, "PRAGMA incremental_vacuum(128)")
	if err != nil {
		return err
	}
	for rows.Next() {
	}
	iterErr := rows.Err()
	closeErr := rows.Close()
	if iterErr != nil {
		return iterErr
	}
	if closeErr != nil {
		return closeErr
	}
	var busy, log, checkpointed int
	if err := db.db.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &log, &checkpointed); err != nil {
		return err
	}
	if busy != 0 || log != 0 || checkpointed != 0 {
		return fmt.Errorf("session GC checkpoint incomplete: busy=%d log=%d checkpointed=%d", busy, log, checkpointed)
	}
	return nil
}
