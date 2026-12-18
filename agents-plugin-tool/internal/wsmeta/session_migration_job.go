package wsmeta

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Async session-migration job phases. The strings match the dashboard bridge
// constants without importing wsdashboard (wsmeta stays below the dashboard).
const (
	SessionMigrationPhasePreparing   = "preparing"
	SessionMigrationPhaseSummarizing = "summarizing"
	SessionMigrationPhasePublishing  = "publishing"
	SessionMigrationPhaseCompleted   = "completed"
	SessionMigrationPhaseFailed      = "failed"
	SessionMigrationPhaseCanceled    = "canceled"
)

// Session-migration job modes, matching the dashboard bridge strings.
const (
	SessionMigrationModeClone = "clone"
	SessionMigrationModeMove  = "move"
)

// MaxSessionMigrationJobBlobBytes caps each persisted job body (Snapshot and
// Continuity). Oversized writes are refused before entering SQLite and
// oversized stored rows are rejected without materializing their body.
const MaxSessionMigrationJobBlobBytes = 64 << 20

const (
	// sessionMigrationJobTerminalKeep is how many terminal job rows recent
	// reads and bounded cleanup preserve. Older terminal rows are pruned in
	// small batches so one transition never removes an unbounded row set.
	sessionMigrationJobTerminalKeep = 200
	sessionMigrationJobCleanupBatch = 64
)

// SessionMigrationJob is one durable asynchronous Clone/Move admission. It is
// stored in the additive schema-v1 session_migration_job table, outside
// keyedTables and DeleteSession. CreatedAt and UpdatedAt are unix
// milliseconds.
//
// ActiveSessionMigrationJobs and RecentSessionMigrationJobs load only the
// scalar metadata columns and leave Snapshot and Continuity nil; callers use
// SessionMigrationJob(ctx, jobID) to lazily load the bodies.
type SessionMigrationJob struct {
	JobID              string
	SourceReplyID      string
	TargetReplyID      string
	Mode               string
	TargetRoot         string
	Phase              string
	Label              string
	TargetKey          string // private target key, cleared with terminal bodies
	Snapshot           []byte
	Continuity         []byte
	RestartResumeCount int
	Fallback           bool
	CreatedAt          int64
	UpdatedAt          int64
}

// sessionMigrationJobMetadataColumns deliberately excludes snapshot and
// continuity so metadata reads never touch job bodies.
const sessionMigrationJobMetadataColumns = `job_id, src_reply_id, dst_reply_id, mode, target_root, phase, label, target_key, restart_resume_count, fallback, created_at, updated_at`

const (
	sessionMigrationJobActivePhaseSQL   = `phase IN ('preparing','summarizing','publishing')`
	sessionMigrationJobTerminalPhaseSQL = `phase IN ('completed','failed','canceled')`
)

func sessionMigrationPhaseValid(phase string) bool {
	switch phase {
	case SessionMigrationPhasePreparing, SessionMigrationPhaseSummarizing, SessionMigrationPhasePublishing,
		SessionMigrationPhaseCompleted, SessionMigrationPhaseFailed, SessionMigrationPhaseCanceled:
		return true
	}
	return false
}

func sessionMigrationPhaseTerminal(phase string) bool {
	switch phase {
	case SessionMigrationPhaseCompleted, SessionMigrationPhaseFailed, SessionMigrationPhaseCanceled:
		return true
	}
	return false
}

func sessionMigrationBoolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func validSessionMigrationJobID(jobID string) error {
	if strings.TrimSpace(jobID) == "" {
		return errors.New("wsmeta: missing session migration job ID")
	}
	return nil
}

// CreateSessionMigrationJob inserts one job in a single durable WAL
// transaction. SourceReplyID and TargetReplyID must be valid, distinct reply
// IDs; Mode is clone or move; TargetRoot is required; an empty Phase defaults
// to preparing. At most one active job (preparing, summarizing, or publishing)
// may reserve a source reply-id, and a destination reply-id stays permanently
// reserved until bounded terminal cleanup prunes the terminal row. Terminal
// phases store no Snapshot, Continuity, or TargetKey. Snapshot and Continuity
// are each capped at MaxSessionMigrationJobBlobBytes. Zero timestamps are
// filled from the store clock; nonzero timestamps are preserved.
func (s *Store) CreateSessionMigrationJob(ctx context.Context, job SessionMigrationJob) error {
	if err := validSessionMigrationJobID(job.JobID); err != nil {
		return err
	}
	if err := validReplyID(job.SourceReplyID); err != nil {
		return fmt.Errorf("wsmeta: session migration job source: %w", err)
	}
	if err := validReplyID(job.TargetReplyID); err != nil {
		return fmt.Errorf("wsmeta: session migration job target: %w", err)
	}
	if job.SourceReplyID == job.TargetReplyID {
		return fmt.Errorf("wsmeta: session migration job source and target must differ (%q)", job.SourceReplyID)
	}
	if job.Mode != SessionMigrationModeClone && job.Mode != SessionMigrationModeMove {
		return fmt.Errorf("wsmeta: session migration job mode %q must be %q or %q", job.Mode, SessionMigrationModeClone, SessionMigrationModeMove)
	}
	if strings.TrimSpace(job.TargetRoot) == "" {
		return errors.New("wsmeta: missing session migration job target root")
	}
	if job.Phase == "" {
		job.Phase = SessionMigrationPhasePreparing
	}
	if !sessionMigrationPhaseValid(job.Phase) {
		return fmt.Errorf("wsmeta: invalid session migration job phase %q", job.Phase)
	}
	if job.RestartResumeCount < 0 {
		return fmt.Errorf("wsmeta: negative session migration job restart count %d", job.RestartResumeCount)
	}
	if len(job.Snapshot) > MaxSessionMigrationJobBlobBytes {
		return fmt.Errorf("wsmeta: session migration job snapshot is %d bytes (limit %d)", len(job.Snapshot), MaxSessionMigrationJobBlobBytes)
	}
	if len(job.Continuity) > MaxSessionMigrationJobBlobBytes {
		return fmt.Errorf("wsmeta: session migration job continuity is %d bytes (limit %d)", len(job.Continuity), MaxSessionMigrationJobBlobBytes)
	}
	if sessionMigrationPhaseTerminal(job.Phase) {
		job.Snapshot = nil
		job.Continuity = nil
		job.TargetKey = ""
	}
	now := s.opts.Now().UnixMilli()
	if job.CreatedAt == 0 {
		job.CreatedAt = now
	}
	if job.UpdatedAt == 0 {
		job.UpdatedAt = job.CreatedAt
	}
	return s.write(ctx, durable, func(tx *sql.Tx) error {
		if err := s.requireImported(ctx, tx); err != nil {
			return err
		}
		_, err := tx.ExecContext(driverCtx(ctx), `INSERT INTO session_migration_job
			(job_id, src_reply_id, dst_reply_id, mode, target_root, phase, label, target_key,
			 snapshot, continuity, restart_resume_count, fallback, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			job.JobID, job.SourceReplyID, job.TargetReplyID, job.Mode, job.TargetRoot, job.Phase,
			job.Label, job.TargetKey, job.Snapshot, job.Continuity, job.RestartResumeCount,
			sessionMigrationBoolInt(job.Fallback), job.CreatedAt, job.UpdatedAt)
		if err != nil {
			return fmt.Errorf("wsmeta: create session migration job %q: %w", job.JobID, err)
		}
		return pruneSessionMigrationJobsTx(ctx, tx)
	})
}

// SessionMigrationJob reads one job by primary key in O(1), including its
// Snapshot and Continuity bodies. found is false when no job has jobID. A
// stored Snapshot or Continuity larger than MaxSessionMigrationJobBlobBytes is
// rejected before its body is materialized. Terminal rows return empty bodies
// and an empty TargetKey.
func (s *Store) SessionMigrationJob(ctx context.Context, jobID string) (SessionMigrationJob, bool, error) {
	if err := validSessionMigrationJobID(jobID); err != nil {
		return SessionMigrationJob{}, false, err
	}
	var (
		out      SessionMigrationJob
		found    bool
		snapLen  int64
		contLen  int64
		fallback int
	)
	err := s.read(ctx, func(q querier) error {
		if err := s.requireImported(ctx, q); err != nil {
			return err
		}
		found = false
		err := q.QueryRowContext(driverCtx(ctx), `SELECT job_id, src_reply_id, dst_reply_id, mode, target_root, phase, label, target_key,
			COALESCE(length(snapshot), 0), CASE WHEN length(snapshot) <= ? THEN snapshot ELSE NULL END,
			COALESCE(length(continuity), 0), CASE WHEN length(continuity) <= ? THEN continuity ELSE NULL END,
			restart_resume_count, fallback, created_at, updated_at
			FROM session_migration_job WHERE job_id = ?`, MaxSessionMigrationJobBlobBytes, MaxSessionMigrationJobBlobBytes, jobID).
			Scan(&out.JobID, &out.SourceReplyID, &out.TargetReplyID, &out.Mode, &out.TargetRoot, &out.Phase,
				&out.Label, &out.TargetKey, &snapLen, &out.Snapshot, &contLen, &out.Continuity,
				&out.RestartResumeCount, &fallback, &out.CreatedAt, &out.UpdatedAt)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if snapLen > MaxSessionMigrationJobBlobBytes {
			return fmt.Errorf("wsmeta: session migration job %q snapshot is %d bytes (limit %d)", jobID, snapLen, MaxSessionMigrationJobBlobBytes)
		}
		if contLen > MaxSessionMigrationJobBlobBytes {
			return fmt.Errorf("wsmeta: session migration job %q continuity is %d bytes (limit %d)", jobID, contLen, MaxSessionMigrationJobBlobBytes)
		}
		out.Fallback = fallback != 0
		found = true
		return nil
	})
	if err != nil {
		return SessionMigrationJob{}, false, err
	}
	if !found {
		return SessionMigrationJob{}, false, nil
	}
	return out, true, nil
}

// ActiveSessionMigrationJobs returns at most limit unfinished jobs (phases
// preparing, summarizing, publishing) in created_at, job_id order. The limit
// is bounded like archive pages (0 defaults to 50, values clamp to 1..200).
// Only scalar metadata is read; Snapshot and Continuity are nil so callers
// load bodies lazily with SessionMigrationJob.
func (s *Store) ActiveSessionMigrationJobs(ctx context.Context, limit int) ([]SessionMigrationJob, error) {
	return s.sessionMigrationJobsMetadata(ctx,
		`SELECT `+sessionMigrationJobMetadataColumns+` FROM session_migration_job
		 WHERE `+sessionMigrationJobActivePhaseSQL+` ORDER BY created_at, job_id LIMIT ?`,
		archiveLimit(limit))
}

// RecentSessionMigrationJobs returns at most limit terminal jobs (phases
// completed, failed, canceled) in most-recently-updated order (updated_at
// descending, then job_id descending). The limit clamps like
// ActiveSessionMigrationJobs. Terminal rows already have empty bodies and
// TargetKey; the query also reads only scalar metadata.
func (s *Store) RecentSessionMigrationJobs(ctx context.Context, limit int) ([]SessionMigrationJob, error) {
	return s.sessionMigrationJobsMetadata(ctx,
		`SELECT `+sessionMigrationJobMetadataColumns+` FROM session_migration_job
		 WHERE `+sessionMigrationJobTerminalPhaseSQL+` ORDER BY updated_at DESC, job_id DESC LIMIT ?`,
		archiveLimit(limit))
}

func (s *Store) sessionMigrationJobsMetadata(ctx context.Context, query string, args ...any) ([]SessionMigrationJob, error) {
	var out []SessionMigrationJob
	err := s.read(ctx, func(q querier) error {
		if err := s.requireImported(ctx, q); err != nil {
			return err
		}
		out = nil
		return archiveEach(ctx, q, query, func(row scanner) error {
			j, err := scanSessionMigrationJobMetadata(row)
			if err != nil {
				return err
			}
			out = append(out, j)
			return nil
		}, args...)
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func scanSessionMigrationJobMetadata(row scanner) (SessionMigrationJob, error) {
	var (
		j        SessionMigrationJob
		fallback int
	)
	err := row.Scan(&j.JobID, &j.SourceReplyID, &j.TargetReplyID, &j.Mode, &j.TargetRoot, &j.Phase,
		&j.Label, &j.TargetKey, &j.RestartResumeCount, &fallback, &j.CreatedAt, &j.UpdatedAt)
	j.Fallback = fallback != 0
	return j, err
}

// TransitionSessionMigrationJob applies one compare-and-set phase transition
// in a single durable WAL transaction. It updates the row only when its
// current phase equals from and is still active (preparing, summarizing, or
// publishing), so a canceled or settled row can never transition to another
// phase (in particular never to publishing). fallback is sticky: a true value
// sets Fallback and a false value preserves an already-set flag. A transition
// to a terminal phase also clears Snapshot, Continuity, and TargetKey and runs
// bounded terminal cleanup in the same transaction. It returns false, nil
// when no row matched the CAS condition.
func (s *Store) TransitionSessionMigrationJob(ctx context.Context, jobID, from, to string, fallback bool) (bool, error) {
	if err := validSessionMigrationJobID(jobID); err != nil {
		return false, err
	}
	if !sessionMigrationPhaseValid(from) {
		return false, fmt.Errorf("wsmeta: invalid session migration job from phase %q", from)
	}
	if !sessionMigrationPhaseValid(to) {
		return false, fmt.Errorf("wsmeta: invalid session migration job to phase %q", to)
	}
	now := s.opts.Now().UnixMilli()
	var changed bool
	err := s.write(ctx, durable, func(tx *sql.Tx) error {
		if err := s.requireImported(ctx, tx); err != nil {
			return err
		}
		changed = false
		terminal := sessionMigrationPhaseTerminal(to)
		query := `UPDATE session_migration_job
			SET phase = ?, fallback = CASE WHEN ? THEN 1 ELSE fallback END, updated_at = ?
			WHERE job_id = ? AND phase = ? AND ` + sessionMigrationJobActivePhaseSQL
		if terminal {
			query = `UPDATE session_migration_job
				SET phase = ?, fallback = CASE WHEN ? THEN 1 ELSE fallback END, updated_at = ?,
				    snapshot = NULL, continuity = NULL, target_key = ''
				WHERE job_id = ? AND phase = ? AND ` + sessionMigrationJobActivePhaseSQL
		}
		res, err := tx.ExecContext(driverCtx(ctx), query, to, sessionMigrationBoolInt(fallback), now, jobID, from)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		changed = n > 0
		if !changed || !terminal {
			return nil
		}
		return pruneSessionMigrationJobsTx(ctx, tx)
	})
	if err != nil {
		return false, err
	}
	return changed, nil
}

// ResumeSessionMigrationJob atomically claims one restart-resume attempt in a
// single durable WAL transaction. It increments RestartResumeCount and sets
// Phase to summarizing only when the job is still unfinished (preparing or
// summarizing) and its persisted count is below maxAttempts. It returns false,
// nil when the job is missing, already publishing or terminal, or at the cap.
func (s *Store) ResumeSessionMigrationJob(ctx context.Context, jobID string, maxAttempts int) (bool, error) {
	if err := validSessionMigrationJobID(jobID); err != nil {
		return false, err
	}
	now := s.opts.Now().UnixMilli()
	var changed bool
	err := s.write(ctx, durable, func(tx *sql.Tx) error {
		if err := s.requireImported(ctx, tx); err != nil {
			return err
		}
		changed = false
		res, err := tx.ExecContext(driverCtx(ctx), `UPDATE session_migration_job
			SET restart_resume_count = restart_resume_count + 1, phase = ?, updated_at = ?
			WHERE job_id = ? AND phase IN ('preparing','summarizing') AND restart_resume_count < ?`,
			SessionMigrationPhaseSummarizing, now, jobID, maxAttempts)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		changed = n > 0
		return nil
	})
	if err != nil {
		return false, err
	}
	return changed, nil
}

// pruneSessionMigrationJobsTx keeps the newest sessionMigrationJobTerminalKeep
// terminal rows and deletes at most sessionMigrationJobCleanupBatch older ones
// using the terminal covering index. Callers run it inside the transition or
// creation transaction so cleanup never adds a second WAL commit.
func pruneSessionMigrationJobsTx(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(driverCtx(ctx), `DELETE FROM session_migration_job
		WHERE job_id IN (
			SELECT job_id FROM session_migration_job
			WHERE `+sessionMigrationJobTerminalPhaseSQL+`
			ORDER BY updated_at DESC, job_id DESC
			LIMIT ? OFFSET ?
		)`, sessionMigrationJobCleanupBatch, sessionMigrationJobTerminalKeep)
	return err
}
