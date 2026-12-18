package wsmeta

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// BeginSessionMigrationWithClaims moves delivery ownership from the source
// record to the retry in the same durable commit as the redirect. Callers
// serialize source writes until they have published the change in memory.
func (s *Store) BeginSessionMigrationWithClaims(ctx context.Context, retry SessionMigrationRetry) error {
	if len(retry.ClaimedMail) == 0 {
		return errors.New("wsmeta: missing migration claims")
	}
	return s.beginSessionMigration(ctx, retry, true)
}

// AbortSessionMigrationWithClaims returns claims to the source. The caller
// must know the mailbox has not committed a forward transfer. Its receipt
// lives outside this store and cannot be checked in this transaction.
func (s *Store) AbortSessionMigrationWithClaims(ctx context.Context, retry SessionMigrationRetry) error {
	if len(retry.ClaimedMail) == 0 {
		return errors.New("wsmeta: missing migration claims")
	}
	body, err := json.Marshal(retry.ClaimedMail)
	if err != nil {
		return err
	}
	return s.write(ctx, durable, func(tx *sql.Tx) error {
		if err := s.requireImported(ctx, tx); err != nil {
			return err
		}
		// Compare the exact payload written by insert, including duplicate
		// texts. Either missing match rolls back the whole abort.
		var deleted int
		if err := tx.QueryRowContext(driverCtx(ctx), `DELETE FROM session_migration_retry
			WHERE op_id = ? AND src_reply_id = ? AND dst_reply_id = ? AND created_at = ?
			AND claimed_mail_json = ? RETURNING 1`, retry.OpID, retry.SourceReplyID,
			retry.TargetReplyID, retry.CreatedAt, body).Scan(&deleted); err != nil {
			return fmt.Errorf("wsmeta: remove matching migration retry: %w", err)
		}
		if err := tx.QueryRowContext(driverCtx(ctx), `DELETE FROM session_redirects
			WHERE source_reply_id = ? AND target_reply_id = ? AND retired_at = ? AND reason = ?
			RETURNING 1`, retry.SourceReplyID, retry.TargetReplyID, retry.CreatedAt, SessionRedirectMove).Scan(&deleted); err != nil {
			return fmt.Errorf("wsmeta: remove matching migration redirect: %w", err)
		}
		return retry.swapSourceMail(ctx, tx, nil, retry.ClaimedMail)
	})
}

// A private record takes precedence over its common history projection.
// Fold common deltas without overlaying or resetting the holder's cursor.
func (r SessionMigrationRetry) swapSourceMail(ctx context.Context, tx *sql.Tx, want, next []string) error {
	id := r.SourceReplyID
	var raw []byte
	var backend string
	err := tx.QueryRowContext(driverCtx(ctx), `SELECT backend, record_json FROM durable_agent_records WHERE reply_id = ?`, id).Scan(&backend, &raw)
	private := err == nil
	if errors.Is(err, sql.ErrNoRows) {
		snapshot, deltas, err := loadRecordParts(ctx, tx, id)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNoRecord
		}
		if err != nil {
			return err
		}
		raw, err = mergeRecord(snapshot, deltas, nil)
		if err != nil {
			return err
		}
	} else if err != nil {
		return err
	}

	m, err := object(raw)
	if err != nil {
		return err
	}
	if err := r.checkSourceMail(m, backend, private, want); err != nil {
		return err
	}
	if len(next) == 0 {
		delete(m, "mail")
	} else if m["mail"], err = json.Marshal(next); err != nil {
		return err
	}
	body, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if private {
		_, err = tx.ExecContext(driverCtx(ctx), `UPDATE durable_agent_records SET record_json = ? WHERE reply_id = ?`, body, id)
		return err
	}
	if _, err := tx.ExecContext(driverCtx(ctx), `UPDATE agent_records SET snapshot_json = ?, next_delta = 1 WHERE reply_id = ?`, body, id); err != nil {
		return err
	}
	_, err = tx.ExecContext(driverCtx(ctx), `DELETE FROM agent_record_deltas WHERE reply_id = ?`, id)
	return err
}

func (r SessionMigrationRetry) checkSourceMail(m map[string]json.RawMessage, backend string, private bool, want []string) error {
	var source, kind, handedOff string
	if ok, err := member(m, "reply_id", &source); err != nil || ok && source != r.SourceReplyID {
		return errors.New("wsmeta: migration source identity changed")
	}
	if ok, err := member(m, "backend", &kind); err != nil || private && ok && kind != backend {
		return errors.New("wsmeta: migration source backend changed")
	}
	if _, err := member(m, "handed_off_at", &handedOff); err != nil || handedOff != "" {
		return errors.New("wsmeta: migration source handed off")
	}
	// Recovery can begin with a closed legacy source, but abort only
	// applies to the live source before the first transfer.
	if len(want) == 0 {
		var closed, target string
		var retired bool
		if _, err := member(m, "closed_at", &closed); err != nil || closed != "" {
			return errors.New("wsmeta: migration source closed")
		}
		if _, err := member(m, "retired_non_recoverable", &retired); err != nil || retired {
			return errors.New("wsmeta: migration source retired")
		}
		if _, err := member(m, "redirect_to", &target); err != nil || target != "" {
			return errors.New("wsmeta: migration source redirected")
		}
	}
	// A case-insensitive alias could still populate Record.Mail on read.
	for key := range m {
		if key != "mail" && strings.EqualFold(key, "mail") {
			return errors.New("wsmeta: ambiguous migration source mail")
		}
	}
	var mail []*string // Distinguish JSON null from an empty text.
	if _, err := member(m, "mail", &mail); err != nil || !slices.EqualFunc(mail, want, func(got *string, text string) bool {
		return got != nil && *got == text
	}) {
		return errors.New("wsmeta: migration source claims changed")
	}
	return nil
}
