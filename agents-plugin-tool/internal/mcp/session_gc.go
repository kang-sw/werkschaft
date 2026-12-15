package mcp

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsdostate"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// SessionKeyAbsent reports only confirmed absence from the daemon's fully
// imported store. Unavailable or uncertain stores preserve catalog evidence.
func (r *SessionRecordCaches) SessionKeyAbsent(ctx context.Context, replyID string) bool {
	return r.AbsentSessionKeys(ctx, []string{replyID})[replyID]
}

// AbsentSessionKeys confirms absence for a bounded page using the reply ID index.
// Any uncertainty invalidates the entire page; callers must preserve evidence.
func (r *SessionRecordCaches) AbsentSessionKeys(ctx context.Context, ids []string) map[string]bool {
	if r == nil || ctx == nil || ctx.Err() != nil || len(ids) == 0 || len(ids) > 64 {
		return nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		if !wsmailbox.IsValidReplyID(id) {
			return nil
		}
		args[i] = id
	}
	r.mu.Lock()
	db := r.sessionDB
	if r.sessionClosed || r.bindCh != nil || !r.sessionBound || db == nil || db.db == nil || !db.complete.Load() {
		r.mu.Unlock()
		return nil
	}
	r.activeDBOps.Add(1)
	r.mu.Unlock()
	defer r.activeDBOps.Done()
	rows, err := db.db.QueryContext(ctx, "WITH wanted(id) AS (VALUES "+strings.Repeat("(?),", len(ids)-1)+"(?)) SELECT id FROM wanted WHERE NOT EXISTS (SELECT 1 FROM sessions INDEXED BY sessions_reply WHERE reply_id = wanted.id)", args...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	absent := make(map[string]bool, len(ids))
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil
		}
		absent[id] = true
	}
	if err := rows.Err(); err != nil {
		return nil
	}
	if err := rows.Close(); err != nil || ctx.Err() != nil {
		return nil
	}
	return absent
}

// PruneSessions runs on the serialized daemon maintenance loop. Pin the bound
// handle through every cascade so shutdown cannot close it between checks.
func (r *SessionRecordCaches) PruneSessions(ctx context.Context, now time.Time, retention time.Duration, check wsdashboard.SessionGCCheck, stores *wsdostate.DoStateStores) error {
	if r == nil || now.IsZero() || retention <= 0 || check == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	for {
		r.mu.Lock()
		if r.sessionClosed {
			r.mu.Unlock()
			return nil
		}
		if ch := r.bindCh; ch != nil {
			r.mu.Unlock()
			select {
			case <-ch:
				continue
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		db := r.sessionDB
		if !r.sessionBound || db == nil || db.db == nil || !db.complete.Load() {
			r.mu.Unlock()
			return nil
		}
		r.activeDBOps.Add(1)
		r.mu.Unlock()
		defer func() {
			if ctx.Err() != nil {
				db.gcProjects.reset()
				db.gcHistory.reset()
			}
			r.activeDBOps.Done()
		}()
		if err := ctx.Err(); err != nil {
			return err
		}
		deleted, err := db.pruneSessionRows(ctx, r, now, retention, check)
		if err != nil {
			return err
		}
		return db.gcSideData(ctx, deleted, now, now.Add(-retention), check, stores)
	}
}

// gcSideAbsent protects both identity aliases and ancestors whose own row is
// already missing. Errors always preserve side data.
func (db *sessionDB) gcSideAbsent(ctx context.Context, key string) bool {
	if ctx.Err() != nil || !sessionKeyFilenamePattern.MatchString(key) {
		return false
	}
	db.mu.Lock()
	defer db.mu.Unlock()
	var present bool
	err := db.db.QueryRowContext(ctx, `SELECT
 EXISTS(SELECT 1 FROM sessions WHERE key = ?) OR
 EXISTS(SELECT 1 FROM sessions WHERE reply_id = ?) OR
 EXISTS(SELECT 1 FROM sessions WHERE parent = ?) OR
 EXISTS(SELECT 1 FROM sessions WHERE policy_parent = ?)`, key, wsmailbox.ReplyID(key), key, key).Scan(&present)
	return err == nil && !present
}

func (db *sessionDB) gcSideData(ctx context.Context, deleted []string, now, cutoff time.Time, check wsdashboard.SessionGCCheck, stores *wsdostate.DoStateStores) error {
	// Permissions belong only to the current local page or history group.
	// Repeated keys must consult current policy before destructive work.
	decisions := make(map[string]bool)
	approve := func(keys []string) (err error) {
		clear(decisions)
		defer func() {
			// A later failed flush invalidates earlier grants in this invocation.
			if err != nil {
				clear(decisions)
			}
		}()
		var batch []wsdashboard.SessionGCCandidate
		var batchKeys []string
		flush := func() error {
			if len(batch) == 0 {
				return nil
			}
			allowed, err := check(ctx, batch)
			if err != nil {
				return err
			}
			for _, key := range batchKeys {
				decisions[key] = allowed[wsmailbox.ReplyID(key)]
			}
			batch, batchKeys = nil, nil
			return nil
		}
		for _, key := range keys {
			if err := ctx.Err(); err != nil {
				return err
			}
			if _, seen := decisions[key]; seen {
				continue
			}
			decisions[key] = false
			if !db.gcSideAbsent(ctx, key) {
				continue
			}
			batch = append(batch, wsdashboard.SessionGCCandidate{ReplyID: wsmailbox.ReplyID(key), Missing: true})
			batchKeys = append(batchKeys, key)
			if len(batch) == 64 {
				if err := flush(); err != nil {
					return err
				}
			}
		}
		return flush()
	}

	explicit := make(map[string]bool, len(deleted))
	for _, key := range deleted {
		explicit[key] = true
	}
	if stores == nil {
		stores = wsdostate.NewDoStateStores(wsdostate.Options{})
		defer stores.Close()
	}
	recheck := func(key string) bool { return decisions[key] && db.gcSideAbsent(ctx, key) }
	// Each tree owns its cursor; failure in one must not discard the other's
	// position. Cancellation is the exception: shutdown releases both handles.
	projectErr := db.gcLocalSide(ctx, now, cutoff, explicit, stores, approve, recheck)
	if err := ctx.Err(); err != nil {
		db.gcProjects.reset()
		db.gcHistory.reset()
		return err
	}
	historyErr := db.gcHistorySide(ctx, now, cutoff, len(deleted) != 0, approve, func(key string) bool { return decisions[key] })
	if err := ctx.Err(); err != nil {
		db.gcProjects.reset()
		db.gcHistory.reset()
		return err
	}
	return errors.Join(projectErr, historyErr)
}
