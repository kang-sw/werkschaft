package wsmeta

import (
	"context"
	"database/sql"
)

// RetiredPiPurges loads committed worktree history deletions at startup.
func (s *Store) RetiredPiPurges(ctx context.Context) (map[string]string, error) {
	var pending map[string]string
	err := s.read(ctx, func(q querier) error {
		rows, err := q.QueryContext(driverCtx(ctx), `SELECT reply_id, worktree FROM retired_pi_purges`)
		if err != nil {
			return err
		}
		defer rows.Close()
		pending = make(map[string]string)
		for rows.Next() {
			var id, worktree string
			if err := rows.Scan(&id, &worktree); err != nil {
				return err
			}
			pending[id] = worktree
		}
		return rows.Err()
	})
	return pending, err
}

// BeginRetiredPiPurge commits the deletion before any archived bytes are removed.
func (s *Store) BeginRetiredPiPurge(ctx context.Context, id, worktree string) error {
	if err := validReplyID(id); err != nil {
		return err
	}
	return s.write(ctx, durable, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(driverCtx(ctx), `INSERT INTO retired_pi_purges(reply_id, worktree) VALUES (?, ?) ON CONFLICT(reply_id) DO NOTHING`, id, worktree)
		return err
	})
}

// FinishRetiredPiPurge drops the state once the session and archive are gone.
func (s *Store) FinishRetiredPiPurge(ctx context.Context, id string) error {
	return s.write(ctx, durable, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(driverCtx(ctx), `DELETE FROM retired_pi_archives WHERE reply_id = ?`, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(driverCtx(ctx), `DELETE FROM retired_pi_purges WHERE reply_id = ?`, id)
		return err
	})
}

// RetiredPiArchiveStamp caches verified retired history (small mutable state).
// Times are Unix nanoseconds; source mtimes must predate verification safely.
type RetiredPiArchiveStamp struct {
	ReplyID             string
	RecordSHA256        string
	VerifiedAt          int64
	RegistrationPresent bool
	RegistrationSize    int64
	RegistrationMtime   int64
	SnapshotPresent     bool
	SnapshotSize        int64
	SnapshotMtime       int64
	PiPresent           bool
	PiSize              int64
	PiMtime             int64
	PiHardlinked        bool
	PiIdentity          string // source file identity; rejects replacements that preserve size/mtime
	RingSegmentCount    int
	RingLatestName      string
	RingLatestSize      int64
	RingLatestMtime     int64
}

const retiredPiArchiveColumns = `reply_id, record_sha256, verified_at, registration_present, registration_size, registration_mtime, snapshot_present, snapshot_size, snapshot_mtime, pi_present, pi_size, pi_mtime, pi_hardlinked, pi_identity, ring_segment_count, ring_latest_name, ring_latest_size, ring_latest_mtime`

func loadRetiredPiArchives(ctx context.Context, q querier) (map[string]RetiredPiArchiveStamp, error) {
	stamps := make(map[string]RetiredPiArchiveStamp)
	err := each(ctx, q, `SELECT `+retiredPiArchiveColumns+` FROM retired_pi_archives`, func(row scanner) error {
		var stamp RetiredPiArchiveStamp
		if err := row.Scan(&stamp.ReplyID, &stamp.RecordSHA256, &stamp.VerifiedAt, &stamp.RegistrationPresent, &stamp.RegistrationSize, &stamp.RegistrationMtime, &stamp.SnapshotPresent, &stamp.SnapshotSize, &stamp.SnapshotMtime, &stamp.PiPresent, &stamp.PiSize, &stamp.PiMtime, &stamp.PiHardlinked, &stamp.PiIdentity, &stamp.RingSegmentCount, &stamp.RingLatestName, &stamp.RingLatestSize, &stamp.RingLatestMtime); err != nil {
			return err
		}
		stamps[stamp.ReplyID] = stamp
		return nil
	})
	return stamps, err
}

// RetiredPiArchives reads the archive cache once at startup.
func (s *Store) RetiredPiArchives(ctx context.Context) (map[string]RetiredPiArchiveStamp, error) {
	var stamps map[string]RetiredPiArchiveStamp
	err := s.read(ctx, func(q querier) error {
		var err error
		stamps, err = loadRetiredPiArchives(ctx, q)
		return err
	})
	return stamps, err
}

// PutRetiredPiArchive records a successful full archive verification.
func (s *Store) PutRetiredPiArchive(ctx context.Context, stamp RetiredPiArchiveStamp) error {
	if err := validReplyID(stamp.ReplyID); err != nil {
		return err
	}
	return s.write(ctx, relaxed, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(driverCtx(ctx), `INSERT INTO retired_pi_archives (`+retiredPiArchiveColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(reply_id) DO UPDATE SET record_sha256 = excluded.record_sha256, verified_at = excluded.verified_at, registration_present = excluded.registration_present, registration_size = excluded.registration_size, registration_mtime = excluded.registration_mtime, snapshot_present = excluded.snapshot_present, snapshot_size = excluded.snapshot_size, snapshot_mtime = excluded.snapshot_mtime, pi_present = excluded.pi_present, pi_size = excluded.pi_size, pi_mtime = excluded.pi_mtime, pi_hardlinked = excluded.pi_hardlinked, pi_identity = excluded.pi_identity, ring_segment_count = excluded.ring_segment_count, ring_latest_name = excluded.ring_latest_name, ring_latest_size = excluded.ring_latest_size, ring_latest_mtime = excluded.ring_latest_mtime`, stamp.ReplyID, stamp.RecordSHA256, stamp.VerifiedAt, stamp.RegistrationPresent, stamp.RegistrationSize, stamp.RegistrationMtime, stamp.SnapshotPresent, stamp.SnapshotSize, stamp.SnapshotMtime, stamp.PiPresent, stamp.PiSize, stamp.PiMtime, stamp.PiHardlinked, stamp.PiIdentity, stamp.RingSegmentCount, stamp.RingLatestName, stamp.RingLatestSize, stamp.RingLatestMtime)
		return err
	})
}
