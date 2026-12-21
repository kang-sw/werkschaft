package wsmailarchive

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

var (
	// ErrInvalidBackfillState rejects a backfill Folder without complete
	// plugin/workspace/folder identity, an empty failure reason, a negative
	// fetched delta, or an empty checkpoint cursor.
	ErrInvalidBackfillState = errors.New("wsmailarchive: invalid backfill state")
	// ErrBackfillStateNotFound reports a backfill row absent for the named
	// Folder. GetBackfillState reports absence with its bool instead.
	ErrBackfillStateNotFound = errors.New("wsmailarchive: backfill state not found")
	// ErrBackfillStateConflict reports a compare-and-swap mismatch: the
	// stored status (or oldest_cursor, where the operation compares it) no
	// longer matches the caller's expectation, e.g. a pause landed while a
	// fetch was in flight. The stored row is left untouched.
	ErrBackfillStateConflict = errors.New("wsmailarchive: backfill state conflict")
)

// Backfill status values stored on mail_backfill_state.status.
const (
	BackfillStatusIdle      = "idle"
	BackfillStatusRunning   = "running"
	BackfillStatusPaused    = "paused"
	BackfillStatusCompleted = "completed"
	BackfillStatusError     = "error"
)

// MailBackfillState is one durable per-Folder row of mail_backfill_state:
// the resumable cursor checkpoint for a throttled history/fetch backfill.
//
// Lifecycle: idle -> running -> paused -> running -> completed, with
// running -> error on failure and error -> running on retry. Every
// transition is a compare-and-swap against the expected status (and, for
// checkpoint/complete/fail, the expected oldest_cursor) inside one
// transaction, so an in-flight runner that loses a race with pause cannot
// advance the cursor afterwards: checkpointing requires status='running'
// AND oldest_cursor=expected, and a landed pause makes that fail with
// ErrBackfillStateConflict. Stored rows survive daemon restarts; the
// runner (a later leaf) reads them back to resume exactly where the last
// committed checkpoint left off.
type MailBackfillState struct {
	PluginID       string `json:"plugin_id"`
	WorkspaceExtID string `json:"workspace_ext_id"`
	FolderExtID    string `json:"folder_ext_id"`
	OldestCursor   string `json:"oldest_cursor,omitempty"`
	Status         string `json:"status"`
	FetchedCount   int64  `json:"fetched_count"`
	LastError      string `json:"last_error,omitempty"`
	UpdatedAt      string `json:"updated_at"`
}

// Folder projects the state into its complete backfill scope identity.
func (s MailBackfillState) Folder() Folder {
	return Folder{PluginID: s.PluginID, WorkspaceExtID: s.WorkspaceExtID, FolderExtID: s.FolderExtID}
}

const backfillColumns = `plugin_id, workspace_ext_id, folder_ext_id, oldest_cursor, status, fetched_count, last_error, updated_at`

func normalizeFolder(f Folder) (Folder, error) {
	if !validID(f.PluginID) || !validID(f.WorkspaceExtID) || !validID(f.FolderExtID) {
		return Folder{}, fmt.Errorf("%w: plugin_id, workspace_ext_id and folder_ext_id are required", ErrInvalidBackfillState)
	}
	return f, nil
}

func scanBackfillRow(row interface {
	Scan(dest ...any) error
}) (MailBackfillState, error) {
	var s MailBackfillState
	err := row.Scan(&s.PluginID, &s.WorkspaceExtID, &s.FolderExtID, &s.OldestCursor,
		&s.Status, &s.FetchedCount, &s.LastError, &s.UpdatedAt)
	return s, err
}

func getBackfillTx(ctx context.Context, tx *sql.Tx, f Folder) (MailBackfillState, bool, error) {
	row := tx.QueryRowContext(ctx,
		`SELECT `+backfillColumns+` FROM mail_backfill_state
		WHERE plugin_id = ? AND workspace_ext_id = ? AND folder_ext_id = ?`,
		f.PluginID, f.WorkspaceExtID, f.FolderExtID)
	s, err := scanBackfillRow(row)
	if errors.Is(err, sql.ErrNoRows) {
		return MailBackfillState{}, false, nil
	}
	if err != nil {
		return MailBackfillState{}, false, err
	}
	return s, true, nil
}

func ensureBackfillTx(ctx context.Context, tx *sql.Tx, f Folder, now string) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO mail_backfill_state(plugin_id, workspace_ext_id, folder_ext_id, oldest_cursor, status, fetched_count, last_error, updated_at)
		VALUES (?, ?, ?, '', ?, 0, '', ?)
		ON CONFLICT(plugin_id, workspace_ext_id, folder_ext_id) DO NOTHING`,
		f.PluginID, f.WorkspaceExtID, f.FolderExtID, BackfillStatusIdle, now)
	return err
}

// casBackfillTx applies one compare-and-swap update to a backfill row and
// returns the post-update row. The caller supplies the SET clause (without
// updated_at, which this helper owns) and the expected-status /
// expected-cursor predicate arguments; 0 rows affected distinguishes an
// absent row (ErrBackfillStateNotFound) from a lost race
// (ErrBackfillStateConflict).
func casBackfillTx(ctx context.Context, tx *sql.Tx, f Folder, setClause string, setArgs []any, extraWhere string, extraArgs []any, now string) (MailBackfillState, error) {
	args := make([]any, 0, len(setArgs)+len(extraArgs)+4)
	args = append(args, setArgs...)
	args = append(args, now)
	args = append(args, f.PluginID, f.WorkspaceExtID, f.FolderExtID)
	args = append(args, extraArgs...)
	res, err := tx.ExecContext(ctx,
		`UPDATE mail_backfill_state SET `+setClause+`, updated_at = ?
		WHERE plugin_id = ? AND workspace_ext_id = ? AND folder_ext_id = ?`+extraWhere,
		args...)
	if err != nil {
		return MailBackfillState{}, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return MailBackfillState{}, err
	}
	if affected == 0 {
		_, found, getErr := getBackfillTx(ctx, tx, f)
		if getErr != nil {
			return MailBackfillState{}, getErr
		}
		if !found {
			return MailBackfillState{}, fmt.Errorf("%w: %s/%s/%s", ErrBackfillStateNotFound, f.PluginID, f.WorkspaceExtID, f.FolderExtID)
		}
		return MailBackfillState{}, fmt.Errorf("%w: %s/%s/%s", ErrBackfillStateConflict, f.PluginID, f.WorkspaceExtID, f.FolderExtID)
	}
	out, found, err := getBackfillTx(ctx, tx, f)
	if err != nil {
		return MailBackfillState{}, err
	}
	if !found {
		return MailBackfillState{}, fmt.Errorf("%w: %s/%s/%s", ErrBackfillStateNotFound, f.PluginID, f.WorkspaceExtID, f.FolderExtID)
	}
	return out, nil
}

// GetBackfillState reads the durable backfill row for one Folder. The bool
// reports whether a row exists; an absent row is the idle starting point a
// runner treats as "nothing fetched yet".
func (s *Store) GetBackfillState(ctx context.Context, folder Folder) (MailBackfillState, bool, error) {
	f, err := normalizeFolder(folder)
	if err != nil {
		return MailBackfillState{}, false, err
	}
	var out MailBackfillState
	var found bool
	err = s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		var getErr error
		out, found, getErr = getBackfillTx(shielded, tx, f)
		return getErr
	})
	if err != nil {
		return MailBackfillState{}, false, err
	}
	return out, found, nil
}

// ListBackfillStates returns every backfill row in one plugin/workspace
// scope ordered by folder, so a runner or status view can resume/inspect
// all folders without scanning other scopes. Rows are per-Folder metadata
// (never message payloads), so the result is bounded by the folder count.
func (s *Store) ListBackfillStates(ctx context.Context, pluginID, workspaceExtID string) ([]MailBackfillState, error) {
	if !validID(pluginID) || !validID(workspaceExtID) {
		return nil, fmt.Errorf("%w: plugin_id and workspace_ext_id are required", ErrInvalidBackfillState)
	}
	out := []MailBackfillState{}
	err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		return listBackfillTx(shielded, tx, pluginID, workspaceExtID, &out)
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func listBackfillTx(ctx context.Context, tx *sql.Tx, pluginID, workspaceExtID string, out *[]MailBackfillState) error {
	rows, err := tx.QueryContext(ctx,
		`SELECT `+backfillColumns+` FROM mail_backfill_state
		WHERE plugin_id = ? AND workspace_ext_id = ?
		ORDER BY folder_ext_id ASC`,
		pluginID, workspaceExtID)
	if err != nil {
		return err
	}
	defer rows.Close()
	*out = (*out)[:0]
	for rows.Next() {
		st, err := scanBackfillRow(rows)
		if err != nil {
			return err
		}
		*out = append(*out, st)
	}
	return rows.Err()
}

// listAllBackfillTx returns every backfill row across scopes (folder
// metadata only), for archive-wide stats.
func listAllBackfillTx(ctx context.Context, tx *sql.Tx, out *[]MailBackfillState) error {
	rows, err := tx.QueryContext(ctx,
		`SELECT `+backfillColumns+` FROM mail_backfill_state
		ORDER BY plugin_id ASC, workspace_ext_id ASC, folder_ext_id ASC`)
	if err != nil {
		return err
	}
	defer rows.Close()
	*out = (*out)[:0]
	for rows.Next() {
		st, err := scanBackfillRow(rows)
		if err != nil {
			return err
		}
		*out = append(*out, st)
	}
	return rows.Err()
}

// EnsureBackfillState creates the folder's row in the idle state when
// absent and returns the current row either way. It never disturbs an
// existing row's cursor, status, or fetched count.
func (s *Store) EnsureBackfillState(ctx context.Context, folder Folder) (MailBackfillState, error) {
	f, err := normalizeFolder(folder)
	if err != nil {
		return MailBackfillState{}, err
	}
	var out MailBackfillState
	err = s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		if err := ensureBackfillTx(shielded, tx, f, formatArchiveTime(s.nowUTC())); err != nil {
			return err
		}
		var found bool
		var getErr error
		out, found, getErr = getBackfillTx(shielded, tx, f)
		if getErr != nil {
			return getErr
		}
		if !found {
			return fmt.Errorf("%w: %s/%s/%s", ErrBackfillStateNotFound, f.PluginID, f.WorkspaceExtID, f.FolderExtID)
		}
		return nil
	})
	if err != nil {
		return MailBackfillState{}, err
	}
	return out, nil
}

// StartBackfill CAS-transitions a folder from idle, paused, or error to
// running (creating the idle row first when absent) and clears last_error.
// A folder already running, or completed, conflicts: completed folders
// must be ResetBackfill before a fresh pass.
func (s *Store) StartBackfill(ctx context.Context, folder Folder) (MailBackfillState, error) {
	f, err := normalizeFolder(folder)
	if err != nil {
		return MailBackfillState{}, err
	}
	var out MailBackfillState
	err = s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		now := formatArchiveTime(s.nowUTC())
		if err := ensureBackfillTx(shielded, tx, f, now); err != nil {
			return err
		}
		var casErr error
		out, casErr = casBackfillTx(shielded, tx, f,
			`status = ?, last_error = ''`,
			[]any{BackfillStatusRunning},
			` AND status IN (?, ?, ?)`,
			[]any{BackfillStatusIdle, BackfillStatusPaused, BackfillStatusError}, now)
		return casErr
	})
	if err != nil {
		return MailBackfillState{}, err
	}
	return out, nil
}

// PauseBackfill CAS-transitions running -> paused. It is the operator
// side of the pause race: any in-flight checkpoint expecting running (and
// the pre-pause cursor) fails with ErrBackfillStateConflict from then on.
func (s *Store) PauseBackfill(ctx context.Context, folder Folder) (MailBackfillState, error) {
	f, err := normalizeFolder(folder)
	if err != nil {
		return MailBackfillState{}, err
	}
	var out MailBackfillState
	err = s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		var casErr error
		out, casErr = casBackfillTx(shielded, tx, f,
			`status = ?`, []any{BackfillStatusPaused},
			` AND status = ?`, []any{BackfillStatusRunning}, formatArchiveTime(s.nowUTC()))
		return casErr
	})
	if err != nil {
		return MailBackfillState{}, err
	}
	return out, nil
}

// CheckpointBackfill durably advances the resumable cursor after a fetched
// page: only while running and only when the stored oldest_cursor still
// equals expectedCursor. fetchedDelta (messages in the committed page, >=
// 0) is added to fetched_count. A pause or a competing checkpoint that
// landed first makes this fail with ErrBackfillStateConflict and leaves
// the cursor untouched, so the runner stops instead of skipping history.
func (s *Store) CheckpointBackfill(ctx context.Context, folder Folder, expectedCursor, nextCursor string, fetchedDelta int64) (MailBackfillState, error) {
	f, err := normalizeFolder(folder)
	if err != nil {
		return MailBackfillState{}, err
	}
	// Cursors are opaque IDs: compared and stored byte-exact (see
	// identity.go); only validity uses TrimSpace.
	if !validID(nextCursor) {
		return MailBackfillState{}, fmt.Errorf("%w: next cursor must be non-empty", ErrInvalidBackfillState)
	}
	if fetchedDelta < 0 {
		return MailBackfillState{}, fmt.Errorf("%w: fetched delta %d is negative", ErrInvalidBackfillState, fetchedDelta)
	}
	var out MailBackfillState
	err = s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		var casErr error
		out, casErr = casBackfillTx(shielded, tx, f,
			`oldest_cursor = ?, fetched_count = fetched_count + ?`,
			[]any{nextCursor, fetchedDelta},
			` AND status = ? AND oldest_cursor = ?`,
			[]any{BackfillStatusRunning, expectedCursor}, formatArchiveTime(s.nowUTC()))
		return casErr
	})
	if err != nil {
		return MailBackfillState{}, err
	}
	return out, nil
}

// CompleteBackfill CAS-transitions running -> completed, applying
// finalCursor, only when the stored cursor still equals expectedCursor.
// finalCursor may be empty (the folder never produced a page). It adds no
// fetched count; callers completing on a fetched terminal page should use
// CompleteBackfillPage so that page's count lands in the same CAS.
func (s *Store) CompleteBackfill(ctx context.Context, folder Folder, expectedCursor, finalCursor string) (MailBackfillState, error) {
	return s.CompleteBackfillPage(ctx, folder, expectedCursor, finalCursor, 0)
}

// CompleteBackfillPage is CompleteBackfill plus fetchedDelta (>= 0) added
// to fetched_count in the same compare-and-swap transaction. A runner
// completing on a terminal (next_cursor == nil) page must use this form:
// splitting the count into a separate checkpoint would either lose the
// final page's messages from the count or, if the completion CAS then
// lost a pause race, count a page whose cursor never advanced. Because
// the count and the terminal transition commit atomically, a lost race
// (ErrBackfillStateConflict) leaves both the cursor and the count
// untouched, so resuming replays the page and counts it exactly once at
// its eventual commit.
func (s *Store) CompleteBackfillPage(ctx context.Context, folder Folder, expectedCursor, finalCursor string, fetchedDelta int64) (MailBackfillState, error) {
	f, err := normalizeFolder(folder)
	if err != nil {
		return MailBackfillState{}, err
	}
	if fetchedDelta < 0 {
		return MailBackfillState{}, fmt.Errorf("%w: fetched delta %d is negative", ErrInvalidBackfillState, fetchedDelta)
	}
	// expectedCursor/finalCursor are compared and stored byte-exact (see identity.go).
	var out MailBackfillState
	err = s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		var casErr error
		out, casErr = casBackfillTx(shielded, tx, f,
			`status = ?, oldest_cursor = ?, fetched_count = fetched_count + ?`,
			[]any{BackfillStatusCompleted, finalCursor, fetchedDelta},
			` AND status = ? AND oldest_cursor = ?`,
			[]any{BackfillStatusRunning, expectedCursor}, formatArchiveTime(s.nowUTC()))
		return casErr
	})
	if err != nil {
		return MailBackfillState{}, err
	}
	return out, nil
}

// ListRunningBackfills returns every folder whose durable status is
// running, ordered by scope, across all plugins/workspaces. It is a
// restart-recovery discovery scan over the (folder-count bounded)
// metadata table only — never message rows — so a runner calls it once
// at startup, not from an idle loop.
func (s *Store) ListRunningBackfills(ctx context.Context) ([]MailBackfillState, error) {
	out := []MailBackfillState{}
	err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		rows, err := tx.QueryContext(shielded,
			`SELECT `+backfillColumns+` FROM mail_backfill_state
			WHERE status = ?
			ORDER BY plugin_id ASC, workspace_ext_id ASC, folder_ext_id ASC`,
			BackfillStatusRunning)
		if err != nil {
			return err
		}
		defer rows.Close()
		out = out[:0]
		for rows.Next() {
			st, err := scanBackfillRow(rows)
			if err != nil {
				return err
			}
			out = append(out, st)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// FailBackfill CAS-transitions running -> error with the failure reason,
// only when the stored cursor still equals expectedCursor. The cursor is
// NOT advanced: a later StartBackfill resumes from the last committed
// checkpoint, so the failed page is re-fetched rather than skipped.
func (s *Store) FailBackfill(ctx context.Context, folder Folder, expectedCursor, errorText string) (MailBackfillState, error) {
	f, err := normalizeFolder(folder)
	if err != nil {
		return MailBackfillState{}, err
	}
	// expectedCursor is compared byte-exact (see identity.go); errorText
	// is a non-ID diagnostic and keeps its trim below.
	errorText = strings.TrimSpace(errorText)
	if errorText == "" {
		return MailBackfillState{}, fmt.Errorf("%w: error text is required", ErrInvalidBackfillState)
	}
	var out MailBackfillState
	err = s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		var casErr error
		out, casErr = casBackfillTx(shielded, tx, f,
			`status = ?, last_error = ?`,
			[]any{BackfillStatusError, errorText},
			` AND status = ? AND oldest_cursor = ?`,
			[]any{BackfillStatusRunning, expectedCursor}, formatArchiveTime(s.nowUTC()))
		return casErr
	})
	if err != nil {
		return MailBackfillState{}, err
	}
	return out, nil
}

// ResetBackfill returns a paused, completed, or errored folder to a fresh
// idle state (cursor cleared, fetched_count zeroed, last_error cleared) so
// the next StartBackfill re-fetches from the newest page. A running folder
// conflicts — pause it first — so a reset can never strand an in-flight
// runner's next checkpoint CAS.
func (s *Store) ResetBackfill(ctx context.Context, folder Folder) (MailBackfillState, error) {
	f, err := normalizeFolder(folder)
	if err != nil {
		return MailBackfillState{}, err
	}
	var out MailBackfillState
	err = s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		var casErr error
		out, casErr = casBackfillTx(shielded, tx, f,
			`status = ?, oldest_cursor = '', fetched_count = 0, last_error = ''`,
			[]any{BackfillStatusIdle},
			` AND status IN (?, ?, ?)`,
			[]any{BackfillStatusPaused, BackfillStatusCompleted, BackfillStatusError}, formatArchiveTime(s.nowUTC()))
		return casErr
	})
	if err != nil {
		return MailBackfillState{}, err
	}
	return out, nil
}
