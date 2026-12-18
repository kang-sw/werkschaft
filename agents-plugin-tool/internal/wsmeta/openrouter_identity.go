package wsmeta

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
)

const openRouterEventKindPrefix = "ws-or-fp-v1:"

// ValidOpenRouterFingerprint reports whether s is a canonical lowercase
// SHA-256 hex fingerprint of a trimmed OpenRouter API key. Any other value,
// including whitespace-padded, uppercase, or raw key material, is invalid and
// must be treated as unattributed.
func ValidOpenRouterFingerprint(s string) bool {
	if len(s) != sha256.Size*2 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func normalizeOpenRouterFingerprint(s string) string {
	if ValidOpenRouterFingerprint(s) {
		return s
	}
	return ""
}

// openRouterEnrichedEventKind derives an opaque, carry-stable event_kind
// discriminator for a fingerprinted event. The mapping table stores the
// original event_kind and fingerprint under this key, so older binaries that
// only group and prefix by event_kind still preserve identity across carry
// folding without knowing the mapping table.
func openRouterEnrichedEventKind(eventKind, fingerprint string) string {
	sum := sha256.Sum256([]byte("wsmeta-openrouter-event-kind-v1\x00" + eventKind + "\x00" + fingerprint))
	return openRouterEventKindPrefix + hex.EncodeToString(sum[:])
}

// UpsertOpenRouterKeyBalanceBucket writes one 3-hour UTC balance snapshot for
// one key fingerprint and prunes rows older than pruneBeforeMs in one
// relaxed-durability WAL transaction. Invalid fingerprints and malformed or
// non-finite buckets commit nothing; a stale UpdatedAt never overwrites a
// newer stored row. The legacy singleton openrouter_balance_buckets table is
// deliberately untouched.
func (s *Store) UpsertOpenRouterKeyBalanceBucket(ctx context.Context, fingerprint string, bucket OpenRouterBalanceBucket, pruneBeforeMs int64) error {
	if !ValidOpenRouterFingerprint(fingerprint) {
		return nil
	}
	clean, ok := sanitizeOpenRouterBalanceBucket(bucket)
	if !ok {
		return nil
	}
	return s.write(ctx, relaxed, func(tx *sql.Tx) error {
		if err := s.requireImported(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.ExecContext(driverCtx(ctx), `INSERT INTO openrouter_key_balance_buckets(
			fingerprint, bucket_start, balance_usd, total_credits, total_usage, topup_usd, updated_at
		) VALUES(?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(fingerprint, bucket_start) DO UPDATE SET
			balance_usd = excluded.balance_usd,
			total_credits = excluded.total_credits,
			total_usage = excluded.total_usage,
			topup_usd = excluded.topup_usd,
			updated_at = excluded.updated_at
		WHERE excluded.updated_at >= openrouter_key_balance_buckets.updated_at`,
			fingerprint, clean.BucketStart, clean.BalanceUSD, clean.TotalCredits, clean.TotalUsage, clean.TopupUSD, clean.UpdatedAt,
		); err != nil {
			return err
		}
		if pruneBeforeMs > 0 {
			if _, err := tx.ExecContext(driverCtx(ctx), `DELETE FROM openrouter_key_balance_buckets WHERE bucket_start < ?`, pruneBeforeMs); err != nil {
				return err
			}
		}
		return nil
	})
}
