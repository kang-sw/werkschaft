package wsagent

import "context"

// MigrationNotice is a migrated destination lead's provenance, persisted on
// its Record until the first turn carrying the identity-check block is
// accepted. Mode is "clone" or "move" (wsdashboard.MigrationClone /
// MigrationMove); the destination's own reply-id and session key are on its
// Record. Additive optional member (T0).
type MigrationNotice struct {
	Mode          string `json:"mode"`
	SourceReplyID string `json:"source_reply_id"`
	SourceRoot    string `json:"source_root"`
	TargetRoot    string `json:"target_root"`
}

// MigrationSessionRef names one side of a session migration for the stores
// outside the runner. Root is the session's bound root (Record.Root).
type MigrationSessionRef struct {
	ReplyID string
	WSKey   string
	Root    string
}

// SessionMigrationStores are the session stores a Clone/Move inspects or
// copies that live outside the runner (whiteboard boards, attachments, the
// per-key session state, the mailbox queue, pooled worktree leases).
// cmd/ws-mcp supplies them from internal/mcp through Options.SessionMigration;
// a nil value disables migration (the readiness answer refuses Move and
// Clone alike with an error). Every method is safe to call off the
// conversation actor and must not call back into the Runner.
type SessionMigrationStores interface {
	MoveMailSettlement

	// LeasedWorktrees answers the pooled worktrees of root (the source's
	// bound root) leased to any of keys (session keys of the source and its
	// descendants), merging the in-memory child lease registry with an
	// on-disk ws-worktree-lease.json scan so a daemon restart cannot hide a
	// lease. Paths are absolute; order is stable.
	LeasedWorktrees(ctx context.Context, root string, keys []string) ([]string, error)
	// CopyWhiteboard copies src's whiteboard (topics, entries, panels,
	// mockup bundles; not item holds or revision receipts) into dst's empty
	// board, rewriting /s/<src>/attachment/<name> URLs to dst's reply-id.
	// A source without a board is a no-op.
	CopyWhiteboard(ctx context.Context, src, dst MigrationSessionRef) error
	// CopyAttachments copies src's regular attachment files into dst's
	// attachments directory, refusing symlinks and irregular files.
	CopyAttachments(ctx context.Context, srcReplyID, dstReplyID string) error
	// CopyAgenda copies sessions/<srcKey>/agenda.json to dstKey; a missing
	// source agenda is a no-op. Other per-key state stays fresh.
	CopyAgenda(ctx context.Context, srcKey, dstKey string) error
	// During Clone, the three copy methods write exclusively to
	// CloneStageFromContext(ctx). Install them only at publication.
	PublishCloneStores(ctx context.Context, dst MigrationSessionRef) error
	// TransferMail atomically inserts claimed Record.Mail once per opID,
	// followed by each sweep's reply and owned named queues in order, ahead
	// of destination mail. Use the same opID on restart. A blank opID is
	// a rollback prepend without a receipt. A reserved Move records even an empty sweep.
	TransferMail(ctx context.Context, opID, srcReplyID, dstReplyID string, claimed []string) error
	// MailReceiptIDs lists only private migration operation IDs for
	// startup cleanup after an interrupted receipt deletion.
	MailReceiptIDs(ctx context.Context) ([]string, error)
	// ClearMailReceipt forgets a transfer only after both Record.Mail and
	// its retry obligation have been durably cleared.
	ClearMailReceipt(ctx context.Context, opID string) error
	// DiscardDestination removes every copy made for dst (board directory,
	// attachments, per-key state) during a failed migration's rollback.
	DiscardDestination(ctx context.Context, dst MigrationSessionRef) error
}

// A migration creates a fresh destination. Neither reply ID can contain a
// colon, so this pair also identifies the operation after a restart, even
// for a Move begun before durable transfer receipts were introduced.
func migrationOperationID(src, dst string) string {
	return src + ":" + dst
}

// MigrationLeaseUncertainError means ownership could not be verified. It blocks
// Move while leaving Clone's snapshot boundary available.
type MigrationLeaseUncertainError struct{ Err error }

func (e *MigrationLeaseUncertainError) Error() string {
	return "worktree lease ownership uncertain: " + e.Err.Error()
}
func (e *MigrationLeaseUncertainError) Unwrap() error { return e.Err }
