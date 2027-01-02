package wsdostate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

const reviewReceiptsDDL = "CREATE TABLE IF NOT EXISTS review_receipts (ticket_stem TEXT NOT NULL, branch TEXT NOT NULL, reviewed_head TEXT NOT NULL, reviewer_reply_id TEXT NOT NULL, reviewer_playbook TEXT NOT NULL DEFAULT '', reviewer_tier TEXT NOT NULL DEFAULT '', authority TEXT NOT NULL DEFAULT '', reviewed_base TEXT NOT NULL DEFAULT '', verdict TEXT NOT NULL DEFAULT '', findings_path TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL DEFAULT '', matched_rules TEXT NOT NULL DEFAULT '', rationale TEXT NOT NULL DEFAULT '', PRIMARY KEY (ticket_stem, branch, reviewed_head, reviewer_reply_id))"
const reviewGateOverridesDDL = "CREATE TABLE IF NOT EXISTS review_gate_overrides (ticket_stem TEXT NOT NULL, branch TEXT NOT NULL, head TEXT NOT NULL, actor_reply_id TEXT NOT NULL, actor_scope TEXT NOT NULL, reason TEXT NOT NULL, created_at TEXT NOT NULL)"

const reviewReceiptLegacyColumns = "ticket_stem,branch,reviewed_head,reviewer_reply_id,reviewer_playbook,reviewer_tier,authority,reviewed_base,verdict,findings_path,created_at"
const reviewReceiptColumns = reviewReceiptLegacyColumns + ",matched_rules,rationale"

// ReviewReceipt identifies one authenticated review of a ticket on a branch.
// Repeating the same (stem, branch, head, reviewer) replaces its verdict.
type ReviewReceipt struct {
	TicketStem       string
	Branch           string
	ReviewedHead     string
	ReviewerReplyID  string
	ReviewerPlaybook string
	ReviewerTier     string
	Authority        string
	ReviewedBase     string
	Verdict          string
	FindingsPath     string
	CreatedAt        string
	MatchedRules     string
	Rationale        string
}

// ReviewGateOverride records a single lead decision. It is never close evidence.
type ReviewGateOverride struct {
	TicketStem   string
	Branch       string
	Head         string
	ActorReplyID string
	ActorScope   string
	Reason       string
	CreatedAt    string
}

func validateReviewReceipt(row ReviewReceipt) error {
	for _, field := range []struct{ name, value string }{
		{"ticket stem", row.TicketStem},
		{"branch", row.Branch},
		{"reviewed head", row.ReviewedHead},
		{"reviewer reply id", row.ReviewerReplyID},
	} {
		if field.value == "" {
			return fmt.Errorf("wsdostate: empty review receipt %s", field.name)
		}
	}
	return nil
}

func validateReviewGateOverride(row ReviewGateOverride) error {
	for _, field := range []struct{ name, value string }{
		{"ticket stem", row.TicketStem},
		{"branch", row.Branch},
		{"head", row.Head},
		{"actor reply id", row.ActorReplyID},
		{"actor scope", row.ActorScope},
	} {
		if field.value == "" {
			return fmt.Errorf("wsdostate: empty review gate override %s", field.name)
		}
	}
	if strings.TrimSpace(row.Reason) == "" {
		return fmt.Errorf("wsdostate: empty review gate override reason")
	}
	return nil
}

// boundedConnLocked runs fn on a pinned connection with the short best-effort
// lock budget, restoring the ordinary timeout before the connection is returned.
// The caller must hold s.mu.RLock.
func (s *Store) boundedConnLocked(ctx context.Context, fn func(*sql.Conn) error) (err error) {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	defer func() {
		_, restoreErr := conn.ExecContext(context.Background(), busyTimeoutPragma(defaultBusyTimeout))
		err = errors.Join(err, restoreErr)
	}()
	if _, err = conn.ExecContext(ctx, busyTimeoutPragma(CommitProvenanceBusyTimeout)); err != nil {
		return err
	}
	return fn(conn)
}

// UpsertReviewReceipt replaces a receipt's verdict and metadata for the same
// (ticket stem, branch, reviewed head, reviewer) key. Unchanged data is a no-op.
func (s *Store) UpsertReviewReceipt(ctx context.Context, row ReviewReceipt) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return ErrClosed
	}
	if s.readOnly {
		return ErrReadOnly
	}
	if err := validateReviewReceipt(row); err != nil {
		return err
	}
	const query = "INSERT INTO review_receipts(" + reviewReceiptColumns + ") VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?) " +
		"ON CONFLICT(ticket_stem, branch, reviewed_head, reviewer_reply_id) DO UPDATE SET " +
		"reviewer_playbook=excluded.reviewer_playbook, reviewer_tier=excluded.reviewer_tier, authority=excluded.authority, " +
		"reviewed_base=excluded.reviewed_base, verdict=excluded.verdict, findings_path=excluded.findings_path, created_at=excluded.created_at, " +
		"matched_rules=excluded.matched_rules, rationale=excluded.rationale " +
		"WHERE review_receipts.reviewer_playbook<>excluded.reviewer_playbook OR review_receipts.reviewer_tier<>excluded.reviewer_tier " +
		"OR review_receipts.authority<>excluded.authority OR review_receipts.reviewed_base<>excluded.reviewed_base " +
		"OR review_receipts.verdict<>excluded.verdict OR review_receipts.findings_path<>excluded.findings_path " +
		"OR review_receipts.created_at<>excluded.created_at " +
		"OR review_receipts.matched_rules<>excluded.matched_rules OR review_receipts.rationale<>excluded.rationale"
	return s.boundedConnLocked(ctx, func(conn *sql.Conn) error {
		_, err := conn.ExecContext(ctx, query,
			row.TicketStem, row.Branch, row.ReviewedHead, row.ReviewerReplyID,
			row.ReviewerPlaybook, row.ReviewerTier, row.Authority, row.ReviewedBase,
			row.Verdict, row.FindingsPath, row.CreatedAt, row.MatchedRules, row.Rationale)
		return err
	})
}

// ensureReviewReceiptColumns idempotently adds the T0 routed_skip metadata
// columns to a pre-migration review_receipts table while keeping schema_version=1.
func ensureReviewReceiptColumns(ctx context.Context, conn *sql.Conn) error {
	rows, err := conn.QueryContext(ctx, "PRAGMA table_info(review_receipts)")
	if err != nil {
		return err
	}
	existing := map[string]bool{}
	for rows.Next() {
		var cid, notnull, pk int
		var name, colType string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &colType, &notnull, &dflt, &pk); err != nil {
			rows.Close()
			return err
		}
		existing[name] = true
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, col := range []struct{ name, ddl string }{
		{"matched_rules", "ALTER TABLE review_receipts ADD COLUMN matched_rules TEXT NOT NULL DEFAULT ''"},
		{"rationale", "ALTER TABLE review_receipts ADD COLUMN rationale TEXT NOT NULL DEFAULT ''"},
	} {
		if existing[col.name] {
			continue
		}
		if _, err := conn.ExecContext(ctx, col.ddl); err != nil {
			return err
		}
	}
	return nil
}

func isMissingReviewReceiptMetadataColumn(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "no such column: matched_rules") || strings.Contains(msg, "no such column: rationale")
}

// LookupReviewReceipts reads all receipts for one ticket stem and branch using
// the primary key prefix. Pre-receipt stores without the table read as empty,
// and read-only opens of pre-migration 11-column tables fall back cleanly.
func (s *Store) LookupReviewReceipts(ctx context.Context, stem, branch string) (out []ReviewReceipt, err error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return nil, ErrClosed
	}
	out = []ReviewReceipt{}
	const query = "SELECT " + reviewReceiptColumns + " FROM review_receipts WHERE ticket_stem = ? AND branch = ? ORDER BY reviewed_head ASC, reviewer_reply_id ASC"
	const legacyQuery = "SELECT " + reviewReceiptLegacyColumns + " FROM review_receipts WHERE ticket_stem = ? AND branch = ? ORDER BY reviewed_head ASC, reviewer_reply_id ASC"
	err = s.boundedConnLocked(ctx, func(conn *sql.Conn) error {
		rows, err := conn.QueryContext(ctx, query, stem, branch)
		legacy := false
		if err != nil {
			if strings.Contains(err.Error(), "no such table: review_receipts") {
				return nil
			}
			if !isMissingReviewReceiptMetadataColumn(err) {
				return err
			}
			legacy = true
			rows, err = conn.QueryContext(ctx, legacyQuery, stem, branch)
			if err != nil {
				if strings.Contains(err.Error(), "no such table: review_receipts") {
					return nil
				}
				return err
			}
		}
		for rows.Next() {
			var row ReviewReceipt
			var scanErr error
			if legacy {
				scanErr = rows.Scan(
					&row.TicketStem, &row.Branch, &row.ReviewedHead, &row.ReviewerReplyID,
					&row.ReviewerPlaybook, &row.ReviewerTier, &row.Authority, &row.ReviewedBase,
					&row.Verdict, &row.FindingsPath, &row.CreatedAt)
			} else {
				scanErr = rows.Scan(
					&row.TicketStem, &row.Branch, &row.ReviewedHead, &row.ReviewerReplyID,
					&row.ReviewerPlaybook, &row.ReviewerTier, &row.Authority, &row.ReviewedBase,
					&row.Verdict, &row.FindingsPath, &row.CreatedAt, &row.MatchedRules, &row.Rationale)
			}
			if scanErr != nil {
				rows.Close()
				return scanErr
			}
			out = append(out, row)
		}
		return errors.Join(rows.Err(), rows.Close())
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// RecordReviewGateOverride appends one lead override audit row. Audit rows are
// log-only and never authorize a later close.
func (s *Store) RecordReviewGateOverride(ctx context.Context, row ReviewGateOverride) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return ErrClosed
	}
	if s.readOnly {
		return ErrReadOnly
	}
	if err := validateReviewGateOverride(row); err != nil {
		return err
	}
	const query = "INSERT INTO review_gate_overrides(ticket_stem, branch, head, actor_reply_id, actor_scope, reason, created_at) VALUES(?,?,?,?,?,?,?)"
	return s.boundedConnLocked(ctx, func(conn *sql.Conn) error {
		_, err := conn.ExecContext(ctx, query,
			row.TicketStem, row.Branch, row.Head, row.ActorReplyID, row.ActorScope, row.Reason, row.CreatedAt)
		return err
	})
}
