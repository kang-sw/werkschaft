package wsmeta

import (
	"context"
	"database/sql"
	"strings"
)

// maxBootstrapRepoKey bounds a stored repo key (a canonical path) so a
// malformed caller cannot grow the table with one huge row.
const maxBootstrapRepoKey = 4096

// PutBootstrapDismissal records that the owner dismissed the unbootstrapped
// repository prompt for repoKey (a canonical git common dir or repo root) at
// atMs. It is idempotent: a repeat keeps the earliest time. An empty or
// oversized key is refused as a no-op.
func (s *Store) PutBootstrapDismissal(ctx context.Context, repoKey string, atMs int64) error {
	if repoKey == "" || len(repoKey) > maxBootstrapRepoKey || strings.ContainsRune(repoKey, 0) {
		return nil
	}
	return s.write(ctx, relaxed, func(tx *sql.Tx) error {
		if err := s.requireImported(ctx, tx); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx,
			`INSERT INTO bootstrap_prompt_dismissals(repo_key, dismissed_at) VALUES(?, ?)
			ON CONFLICT(repo_key) DO NOTHING`, repoKey, atMs)
		return err
	})
}
