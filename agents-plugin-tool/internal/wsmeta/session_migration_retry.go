package wsmeta

// SessionMigrationRetry keeps a retired source's mail recoverable after
// session purge. A matching mailbox receipt suppresses replay of ClaimedMail
// but still allows a sweep of late source queues.
type SessionMigrationRetry struct {
	OpID          string
	SourceReplyID string
	TargetReplyID string
	ClaimedMail   []string
	CreatedAt     int64 // unix ms
}
