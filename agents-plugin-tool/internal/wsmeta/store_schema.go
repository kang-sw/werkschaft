package wsmeta

// schema is the complete store layout. Tables are keyed by the identity each
// decision names; *_json and body columns hold raw JSON with every member the
// legacy document carried, known or not.
var schema = []string{
	generatedPathGrantsSchema,
	generatedPathGrantsSessionIndex,
	generatedPathGrantsExpiryIndex,
	insightsReportSchema,
	// Type 4 aggregate history and Type 2 recovery cursors are additive:
	// schema-1 readers enumerate only their own tables and leave these intact.
	`CREATE TABLE IF NOT EXISTS insights_hourly_buckets (
		bucket_start INTEGER NOT NULL, workspace TEXT NOT NULL,
		harness TEXT NOT NULL, role TEXT NOT NULL, counters TEXT NOT NULL,
		PRIMARY KEY (bucket_start, workspace, harness, role)
	)`,
	`CREATE TABLE IF NOT EXISTS insights_tool_day_buckets (
		day_start INTEGER NOT NULL, workspace TEXT NOT NULL, harness TEXT NOT NULL,
		name TEXT NOT NULL, calls INTEGER NOT NULL, failed INTEGER NOT NULL,
		unattributed_failures INTEGER NOT NULL,
		PRIMARY KEY (day_start, workspace, harness, name)
	)`,
	`CREATE TABLE IF NOT EXISTS insights_session_cursors (
		session_id TEXT PRIMARY KEY, cursor_json TEXT NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS insights_ring_watermarks (
 session_id TEXT PRIMARY KEY, fingerprint TEXT NOT NULL,
 cursor_name TEXT NOT NULL DEFAULT '', cursor_entries INTEGER NOT NULL DEFAULT 0,
 updated_at INTEGER NOT NULL
 )`,
	sessionIndexSchema,
	// Type 2 derived cache, T0: schema-1 readers ignore and preserve this table.
	`CREATE TABLE IF NOT EXISTS session_index_acks (reply_id TEXT PRIMARY KEY, count_unheld_acks INTEGER NOT NULL DEFAULT 0, open_ack_ids TEXT NOT NULL DEFAULT '')`,
	werkEffortsSchema,
	// Type 2 learned pi efforts, T0: schema-1 readers ignore and preserve this
	// table and its timestamp index; no snapshot hydration reads it.
	piEffortsSchema,
	piEffortsUpdatedIndex,
	// The capture journal: the durable original bytes of every bundled
	// legacy file, keyed by its slash path relative to the dashboard
	// directory. Rows of a session carry the session generation they were
	// read under. fence_* is the migration-owned fence bookkeeping: a fence
	// records its exact result digest before it replaces the file
	// ('intent'), so a retry recognises a landed fence even when the crash
	// came before 'landed'. witness_* is the publication a removal fence last
	// made at its witness path (digest and sentinel mtime), so the migration
	// only ever replaces or deletes its own file there. import_* is set by the
	// import commit.
	`CREATE TABLE IF NOT EXISTS legacy_captures (
		path TEXT PRIMARY KEY,
		store TEXT NOT NULL,
		reply_id TEXT NOT NULL DEFAULT '',
		session_gen TEXT NOT NULL DEFAULT '',
		state TEXT NOT NULL CHECK(state IN ('present', 'absent', 'unreadable')),
		bytes BLOB,
		digest TEXT NOT NULL,
		read_error TEXT NOT NULL DEFAULT '',
		attempt INTEGER NOT NULL,
		captured_at TEXT NOT NULL,
		fence_state TEXT NOT NULL DEFAULT 'none' CHECK(fence_state IN ('none', 'intent', 'landed')),
		fence_digest TEXT NOT NULL DEFAULT '',
		fence_required INTEGER NOT NULL DEFAULT 0,
		fence_kind TEXT NOT NULL DEFAULT '' CHECK(fence_kind IN ('', 'replace', 'remove')),
		fence_mtime INTEGER NOT NULL DEFAULT 0,
		fence_witness TEXT NOT NULL DEFAULT '',
		witness_digest TEXT NOT NULL DEFAULT '',
		witness_mtime INTEGER NOT NULL DEFAULT 0,
		import_status TEXT NOT NULL DEFAULT '',
		import_detail TEXT NOT NULL DEFAULT ''
	)`,
	`CREATE INDEX IF NOT EXISTS legacy_captures_session ON legacy_captures(reply_id)`,
	// Consecutive staging passes on which a bundled path failed with a
	// confirmable read error (capture.go confirmUnread).
	`CREATE TABLE IF NOT EXISTS legacy_unread (
		path TEXT PRIMARY KEY,
		first_at TEXT NOT NULL,
		passes INTEGER NOT NULL,
		error TEXT NOT NULL DEFAULT ''
	)`,
	// One row per discovered session directory and the generation it was
	// captured under; a deleted or recreated directory drops its captures,
	// except that a vanished one with a fence record is kept as missing.
	`CREATE TABLE IF NOT EXISTS legacy_sessions (
		reply_id TEXT PRIMARY KEY,
		session_gen TEXT NOT NULL,
		attempt INTEGER NOT NULL,
		missing INTEGER NOT NULL DEFAULT 0
	)`,

	// (1991) Conversation state: a reply-id keyed snapshot (the whole legacy
	// record object, unknown members included) plus bounded top-level member
	// deltas, folded into the snapshot at RecordDeltaBound.
	`CREATE TABLE IF NOT EXISTS agent_records (
		reply_id TEXT PRIMARY KEY,
		session_gen TEXT NOT NULL DEFAULT '',
		snapshot_json BLOB NOT NULL,
		next_delta INTEGER NOT NULL DEFAULT 1
	)`,
	`CREATE TABLE IF NOT EXISTS agent_record_deltas (
		reply_id TEXT NOT NULL REFERENCES agent_records(reply_id) ON DELETE CASCADE,
		seq INTEGER NOT NULL,
		patch_json BLOB NOT NULL,
		PRIMARY KEY(reply_id, seq)
	)`,
	// (1992) Applied holder sequence keyed by conversation and holder
	// identity: a cursor never applies to another holder's ring.
	`CREATE TABLE IF NOT EXISTS agent_holder_cursors (
		reply_id TEXT NOT NULL REFERENCES agent_records(reply_id) ON DELETE CASCADE,
		holder_id TEXT NOT NULL,
		holder_seq INTEGER NOT NULL,
		PRIMARY KEY(reply_id, holder_id)
	)`,

	// Durable runner records are private to the daemon that understands
	// their process kind. Import and the legacy agent.json projection
	// manage the common records independently.
	`CREATE TABLE IF NOT EXISTS durable_agent_records (
		reply_id TEXT PRIMARY KEY,
		backend TEXT NOT NULL,
		record_json BLOB NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS retired_pi_purges (
		reply_id TEXT PRIMARY KEY,
		worktree TEXT NOT NULL
	)`,

	// T0 additive cache: older schema-1 binaries ignore and preserve this table.
	`CREATE TABLE IF NOT EXISTS retired_pi_archives (
		reply_id TEXT PRIMARY KEY,
		record_sha256 TEXT NOT NULL,
		verified_at INTEGER NOT NULL,
		registration_present INTEGER NOT NULL,
		registration_size INTEGER NOT NULL,
		registration_mtime INTEGER NOT NULL,
		snapshot_present INTEGER NOT NULL,
		snapshot_size INTEGER NOT NULL,
		snapshot_mtime INTEGER NOT NULL,
		pi_present INTEGER NOT NULL,
		pi_size INTEGER NOT NULL,
		pi_mtime INTEGER NOT NULL,
		pi_hardlinked INTEGER NOT NULL,
		pi_identity TEXT NOT NULL,
		ring_segment_count INTEGER NOT NULL,
		ring_latest_name TEXT NOT NULL,
		ring_latest_size INTEGER NOT NULL,
		ring_latest_mtime INTEGER NOT NULL
	)`,

	// (1993) Explicit permission selections. 'invalid' keeps an existing
	// unusable selection (fail closed) apart from absence (no row).
	`CREATE TABLE IF NOT EXISTS permissions (
		reply_id TEXT PRIMARY KEY,
		state TEXT NOT NULL CHECK(state IN ('valid', 'invalid')),
		level TEXT NOT NULL DEFAULT '',
		delegated_set INTEGER NOT NULL DEFAULT 0,
		delegated INTEGER NOT NULL DEFAULT 0,
		body_json BLOB,
		error TEXT NOT NULL DEFAULT ''
	)`,

	// (1994) Support: the last selection apart from the keyed mappings.
	`CREATE TABLE IF NOT EXISTS support_state (
		id INTEGER PRIMARY KEY CHECK(id = 1),
		last_json BLOB,
		extra_json BLOB
	)`,
	`CREATE TABLE IF NOT EXISTS support_mappings (
		store TEXT PRIMARY KEY,
		conversation TEXT NOT NULL
	)`,

	// (1995) Pi probe observations keyed by fingerprint and kind.
	`CREATE TABLE IF NOT EXISTS pi_probes (
		fingerprint TEXT NOT NULL,
		kind TEXT NOT NULL,
		observed_at TEXT NOT NULL,
		body_json BLOB NOT NULL,
		PRIMARY KEY(fingerprint, kind)
	)`,

	// (1996) Rail layout: document-level order and extras, plus one row per
	// workspace (its complete layout object).
	`CREATE TABLE IF NOT EXISTS rail_layout (
		id INTEGER PRIMARY KEY CHECK(id = 1),
		workspace_order_json BLOB NOT NULL,
		extra_json BLOB
	)`,
	`CREATE TABLE IF NOT EXISTS rail_layout_workspaces (
		workspace TEXT PRIMARY KEY,
		body_json BLOB NOT NULL
	)`,

	// (1997) Latest usage projections keyed by source file and entry.
	`CREATE TABLE IF NOT EXISTS usage_latest_docs (
		source TEXT PRIMARY KEY,
		extra_json BLOB
	)`,
	`CREATE TABLE IF NOT EXISTS usage_latest (
		source TEXT NOT NULL REFERENCES usage_latest_docs(source) ON DELETE CASCADE,
		position INTEGER NOT NULL,
		entry_key TEXT NOT NULL,
		body_json BLOB NOT NULL,
		PRIMARY KEY(source, position)
	)`,

	// (1998) Usage samples keyed per history; body keeps unknown members.
	`CREATE TABLE IF NOT EXISTS usage_history_docs (
		history TEXT PRIMARY KEY,
		extra_json BLOB
	)`,
	`CREATE TABLE IF NOT EXISTS usage_samples (
		history TEXT NOT NULL REFERENCES usage_history_docs(history) ON DELETE CASCADE,
		seq INTEGER NOT NULL,
		harness TEXT NOT NULL,
		grp TEXT NOT NULL DEFAULT '',
		kind TEXT NOT NULL,
		source TEXT NOT NULL,
		resets_at INTEGER NOT NULL,
		as_of INTEGER NOT NULL,
		percent REAL NOT NULL,
		body_json BLOB NOT NULL,
		PRIMARY KEY(history, seq)
	)`,
	`CREATE INDEX IF NOT EXISTS usage_samples_series ON usage_samples(history, harness, grp, kind, as_of)`,

	// (1999) Memos keyed by workspace hash; items keep stable order.
	`CREATE TABLE IF NOT EXISTS memo_docs (
		workspace_hash TEXT PRIMARY KEY,
		workspace TEXT NOT NULL DEFAULT '',
		schema_version INTEGER NOT NULL,
		extra_json BLOB
	)`,
	`CREATE TABLE IF NOT EXISTS memos (
		workspace_hash TEXT NOT NULL REFERENCES memo_docs(workspace_hash) ON DELETE CASCADE,
		position INTEGER NOT NULL,
		memo_id TEXT NOT NULL DEFAULT '',
		body_json BLOB NOT NULL,
		PRIMARY KEY(workspace_hash, position)
	)`,

	// (2000) Labels: a cleared label has no row.
	`CREATE TABLE IF NOT EXISTS labels (
		reply_id TEXT PRIMARY KEY,
		label TEXT NOT NULL,
		body_json BLOB NOT NULL
	)`,
	// (2001) Answer-check markers.
	`CREATE TABLE IF NOT EXISTS ack_checks (
		reply_id TEXT PRIMARY KEY,
		body_json BLOB NOT NULL
	)`,
	// (2002) Hiring metadata (the imported original, before any fence).
	`CREATE TABLE IF NOT EXISTS hiring (
		reply_id TEXT PRIMARY KEY,
		enabled INTEGER NOT NULL,
		hired INTEGER NOT NULL,
		request_id TEXT NOT NULL DEFAULT '',
		body_json BLOB NOT NULL
	)`,

	// (2004) Tracker hook progress scoped by registration nonce.
	`CREATE TABLE IF NOT EXISTS tracker_hook_state (
		store_id TEXT NOT NULL,
		nonce TEXT NOT NULL,
		cursor_json BLOB,
		extra_json BLOB,
		PRIMARY KEY(store_id, nonce)
	)`,
	`CREATE TABLE IF NOT EXISTS tracker_hook_processed (
		store_id TEXT NOT NULL,
		nonce TEXT NOT NULL,
		event_id TEXT NOT NULL,
		body_json BLOB NOT NULL,
		PRIMARY KEY(store_id, nonce, event_id),
		FOREIGN KEY(store_id, nonce) REFERENCES tracker_hook_state(store_id, nonce) ON DELETE CASCADE
	)`,
	`CREATE TABLE IF NOT EXISTS tracker_hook_due (
		store_id TEXT NOT NULL,
		nonce TEXT NOT NULL,
		item_id TEXT NOT NULL,
		at_json BLOB NOT NULL,
		PRIMARY KEY(store_id, nonce, item_id),
		FOREIGN KEY(store_id, nonce) REFERENCES tracker_hook_state(store_id, nonce) ON DELETE CASCADE
	)`,

	// Werk per-model token and cost aggregates keyed by (provider, account_key, model).
	// T0 additive table: SchemaVersion stays 1 so older binaries ignore it cleanly.
	// account_key is optional (empty for OpenRouter; non-secret ClientID for OpenAI SIWC).
	`CREATE TABLE IF NOT EXISTS werk_model_usage (
		provider TEXT NOT NULL,
		account_key TEXT NOT NULL DEFAULT '',
		model TEXT NOT NULL,
		requests INTEGER NOT NULL DEFAULT 0,
		input_tokens INTEGER NOT NULL DEFAULT 0,
		output_tokens INTEGER NOT NULL DEFAULT 0,
		cached_tokens INTEGER NOT NULL DEFAULT 0,
		cache_write_tokens INTEGER NOT NULL DEFAULT 0,
		reasoning_tokens INTEGER NOT NULL DEFAULT 0,
		cost_usd REAL NOT NULL DEFAULT 0,
		updated_at INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY(provider, account_key, model)
	)`,

	// Werk 3-hour UTC per-model usage buckets with 14-day retention pruning.
	// T0 additive table: SchemaVersion stays 1 so older binaries ignore it cleanly.
	`CREATE TABLE IF NOT EXISTS werk_model_usage_buckets (
		bucket_start INTEGER NOT NULL,
		provider TEXT NOT NULL,
		account_key TEXT NOT NULL DEFAULT '',
		model TEXT NOT NULL,
		requests INTEGER NOT NULL DEFAULT 0,
		input_tokens INTEGER NOT NULL DEFAULT 0,
		output_tokens INTEGER NOT NULL DEFAULT 0,
		cached_tokens INTEGER NOT NULL DEFAULT 0,
		cache_write_tokens INTEGER NOT NULL DEFAULT 0,
		reasoning_tokens INTEGER NOT NULL DEFAULT 0,
		cost_usd REAL NOT NULL DEFAULT 0,
		updated_at INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY(bucket_start, provider, account_key, model)
	)`,

	// OpenRouter 3-hour UTC balance snapshots and detected top-up totals.
	// T0 additive table: SchemaVersion stays 1 so older binaries ignore it cleanly.
	`CREATE TABLE IF NOT EXISTS openrouter_balance_buckets (
		bucket_start INTEGER NOT NULL PRIMARY KEY,
		balance_usd REAL NOT NULL DEFAULT 0,
		total_credits REAL NOT NULL DEFAULT 0,
		total_usage REAL NOT NULL DEFAULT 0,
		topup_usd REAL NOT NULL DEFAULT 0,
		updated_at INTEGER NOT NULL DEFAULT 0
	)`,
	// Per-fingerprint OpenRouter 3-hour UTC balance snapshots. T0 additive
	// table: SchemaVersion stays 1 so older binaries ignore and preserve it;
	// the legacy singleton openrouter_balance_buckets stays shared-key only.
	`CREATE TABLE IF NOT EXISTS openrouter_key_balance_buckets (
		fingerprint TEXT NOT NULL,
		bucket_start INTEGER NOT NULL,
		balance_usd REAL NOT NULL DEFAULT 0,
		total_credits REAL NOT NULL DEFAULT 0,
		total_usage REAL NOT NULL DEFAULT 0,
		topup_usd REAL NOT NULL DEFAULT 0,
		updated_at INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY(fingerprint, bucket_start)
	)`,
	// Cross-key retention prune ranges over bucket_start without a fingerprint
	// prefix. T0 additive index: schema-1 binaries ignore and preserve it.
	`CREATE INDEX IF NOT EXISTS openrouter_key_balance_buckets_bucket_start ON openrouter_key_balance_buckets(bucket_start)`,

	// Type 2 per-lead mini selection and identity. T0: older schema-1 writers
	// never touch this table, including when they update support_state.
	`CREATE TABLE IF NOT EXISTS mini_assistant_state (
		lead_reply_id TEXT NOT NULL PRIMARY KEY,
		mini_reply_id TEXT NOT NULL DEFAULT '',
		explicit_harness TEXT NOT NULL DEFAULT '',
		explicit_provider TEXT NOT NULL DEFAULT '',
		explicit_model TEXT NOT NULL DEFAULT '',
		explicit_effort TEXT NOT NULL DEFAULT '',
		updated_at INTEGER NOT NULL DEFAULT 0
	)`,
	`CREATE UNIQUE INDEX IF NOT EXISTS idx_mini_assistant_mini_reply_id
		ON mini_assistant_state(mini_reply_id) WHERE mini_reply_id != ''`,

	// Repos whose owner chose "Don't ask for this repo" on the dashboard's
	// unbootstrapped-repository prompt. UI state only; never written to the
	// repository. T0 additive table: SchemaVersion stays 1 so older binaries
	// ignore it cleanly.
	`CREATE TABLE IF NOT EXISTS bootstrap_prompt_dismissals (
		repo_key TEXT NOT NULL PRIMARY KEY,
		dismissed_at INTEGER NOT NULL DEFAULT 0
	)`,
	// 1-hour UTC token usage buckets per harness, account, and model across all
	// harnesses (35-day retention). T0 additive table: SchemaVersion stays 1 so
	// older binaries ignore it cleanly.
	`CREATE TABLE IF NOT EXISTS harness_token_usage_buckets (
		bucket_start INTEGER NOT NULL,
		harness TEXT NOT NULL,
		account_key TEXT NOT NULL,
		model TEXT NOT NULL,
		input_tokens INTEGER NOT NULL DEFAULT 0,
		output_tokens INTEGER NOT NULL DEFAULT 0,
		cache_read_tokens INTEGER NOT NULL DEFAULT 0,
		cache_write_tokens INTEGER NOT NULL DEFAULT 0,
		turns INTEGER NOT NULL DEFAULT 0,
		updated_at INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (bucket_start, harness, account_key, model)
	)`,

	// Type 4 cold queried history. T0 additive: SchemaVersion stays 1;
	// older binaries preserve this table. Never reimport or preload into Snapshot.
	`CREATE TABLE IF NOT EXISTS session_token_usage_turns (
        event_id TEXT PRIMARY KEY,
        ts_ms INTEGER NOT NULL,
        root_reply_id TEXT NOT NULL,
        reply_id TEXT NOT NULL,
        agent_id TEXT NOT NULL,
        parent_id TEXT NOT NULL,
        harness TEXT NOT NULL,
        account_key TEXT NOT NULL,
        model TEXT NOT NULL,
        input_tokens INTEGER NOT NULL,
        output_tokens INTEGER NOT NULL,
        cache_read_tokens INTEGER NOT NULL,
        cache_write_tokens INTEGER NOT NULL,
        turns INTEGER NOT NULL
    )`,
	`CREATE INDEX IF NOT EXISTS idx_session_token_usage_reply_ts ON session_token_usage_turns (reply_id, ts_ms)`,
	`CREATE INDEX IF NOT EXISTS idx_session_token_usage_root_ts ON session_token_usage_turns (root_reply_id, ts_ms)`,
	`CREATE INDEX IF NOT EXISTS idx_session_token_usage_parent ON session_token_usage_turns (parent_id)`,
	`CREATE INDEX IF NOT EXISTS idx_session_token_usage_expiry ON session_token_usage_turns (ts_ms) WHERE ` + sessionUsageNonCarry,
	// Daily usage is type 4 queried history, independent of legacy import.
	// T0 additive tables: SchemaVersion stays 1; older binaries ignore and
	// preserve these tables. Do not add them to keyedTables: reimport must
	// never clear live daily usage or its retained workspace attribution.
	`CREATE TABLE IF NOT EXISTS harness_token_usage_daily (
		day_start INTEGER NOT NULL,
		harness TEXT NOT NULL,
		account_key TEXT NOT NULL DEFAULT '',
		model TEXT NOT NULL,
		project_root TEXT NOT NULL DEFAULT '',
		input_tokens INTEGER NOT NULL DEFAULT 0,
		output_tokens INTEGER NOT NULL DEFAULT 0,
		cache_read_tokens INTEGER NOT NULL DEFAULT 0,
		cache_write_tokens INTEGER NOT NULL DEFAULT 0,
		turns INTEGER NOT NULL DEFAULT 0,
		updated_at INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY(day_start, harness, account_key, model, project_root)
	)`,
	// Type 4 cost ledger: 35-day detail plus folded all-time carry rows in
	// harness_cost_events, durable 180-day admission identities in
	// harness_cost_seen, and 180-day daily provenance rollups. T0 additive
	// tables: SchemaVersion stays 1, legacy usage tables stay untouched, and
	// none belong in keyedTables so reimport preserves them.
	`CREATE TABLE IF NOT EXISTS harness_cost_events (
		event_id TEXT PRIMARY KEY,
		ts_ms INTEGER NOT NULL,
		root_reply_id TEXT NOT NULL DEFAULT '',
		reply_id TEXT NOT NULL DEFAULT '',
		agent_id TEXT NOT NULL DEFAULT '',
		parent_id TEXT NOT NULL DEFAULT '',
		harness TEXT NOT NULL,
		account_key TEXT NOT NULL DEFAULT '',
		provider TEXT NOT NULL DEFAULT '',
		model TEXT NOT NULL,
		project_root TEXT NOT NULL DEFAULT '',
		event_kind TEXT NOT NULL DEFAULT '',
		input_tokens INTEGER NOT NULL DEFAULT 0,
		output_tokens INTEGER NOT NULL DEFAULT 0,
		cache_read_tokens INTEGER NOT NULL DEFAULT 0,
		cache_write_tokens INTEGER NOT NULL DEFAULT 0,
		turns INTEGER NOT NULL DEFAULT 0,
		cost_total_usd REAL,
		cost_input_usd REAL,
		cost_output_usd REAL,
		cost_cache_read_usd REAL,
		cost_cache_write_usd REAL,
		total_from_provider INTEGER,
		provenance TEXT NOT NULL,
		event_count INTEGER NOT NULL DEFAULT 1
	)`,
	`CREATE INDEX IF NOT EXISTS idx_harness_cost_events_expiry ON harness_cost_events (ts_ms) WHERE ` + harnessCostNonCarry,
	`CREATE INDEX IF NOT EXISTS idx_harness_cost_events_reply_ts ON harness_cost_events (reply_id, ts_ms)`,
	`CREATE INDEX IF NOT EXISTS idx_harness_cost_events_root_ts ON harness_cost_events (root_reply_id, ts_ms)`,
	`CREATE TABLE IF NOT EXISTS harness_cost_seen (
		event_id TEXT PRIMARY KEY,
		ts_ms INTEGER NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS idx_harness_cost_seen_expiry ON harness_cost_seen (ts_ms)`,
	// Opaque carry-stable event_kind discriminator mapping for fingerprinted
	// cost events. T0 additive table: SchemaVersion stays 1 so older binaries
	// ignore it while their event_kind carry folding preserves the discriminator.
	`CREATE TABLE IF NOT EXISTS harness_cost_event_kinds (
		encoded_kind TEXT PRIMARY KEY,
		event_kind TEXT NOT NULL DEFAULT '',
		fingerprint TEXT NOT NULL DEFAULT ''
	)`,
	`CREATE TABLE IF NOT EXISTS harness_cost_daily (
		day_start INTEGER NOT NULL,
		harness TEXT NOT NULL,
		account_key TEXT NOT NULL DEFAULT '',
		provider TEXT NOT NULL DEFAULT '',
		model TEXT NOT NULL,
		project_root TEXT NOT NULL DEFAULT '',
		provenance TEXT NOT NULL,
		cost_total_usd REAL NOT NULL DEFAULT 0,
		input_tokens INTEGER NOT NULL DEFAULT 0,
		output_tokens INTEGER NOT NULL DEFAULT 0,
		cache_read_tokens INTEGER NOT NULL DEFAULT 0,
		cache_write_tokens INTEGER NOT NULL DEFAULT 0,
		event_count INTEGER NOT NULL DEFAULT 0,
		updated_at INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY(day_start, harness, account_key, provider, model, project_root, provenance)
	)`,
	`CREATE TABLE IF NOT EXISTS werk_model_usage_daily (
		day_start INTEGER NOT NULL,
		provider TEXT NOT NULL,
		account_key TEXT NOT NULL DEFAULT '',
		model TEXT NOT NULL,
		project_root TEXT NOT NULL DEFAULT '',
		requests INTEGER NOT NULL DEFAULT 0,
		input_tokens INTEGER NOT NULL DEFAULT 0,
		output_tokens INTEGER NOT NULL DEFAULT 0,
		cached_tokens INTEGER NOT NULL DEFAULT 0,
		cache_write_tokens INTEGER NOT NULL DEFAULT 0,
		reasoning_tokens INTEGER NOT NULL DEFAULT 0,
		cost_usd REAL NOT NULL DEFAULT 0,
		updated_at INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY(day_start, provider, account_key, model, project_root)
	)`,
	`CREATE TABLE IF NOT EXISTS usage_project_workspaces (
		project_root TEXT NOT NULL PRIMARY KEY,
		workspace TEXT NOT NULL DEFAULT '',
		updated_at INTEGER NOT NULL DEFAULT 0
	)`,

	// Type 2 pricing cache, additive to schema 1. Older writers leave this
	// independent table untouched.
	`CREATE TABLE IF NOT EXISTS pricing_catalog (
		id INTEGER PRIMARY KEY CHECK(id = 1),
		payload BLOB NOT NULL,
		etag TEXT NOT NULL,
		as_of TEXT NOT NULL
	)`,
	// Type 2 OpenRouter model pricing cache, additive to schema 1 alongside
	// pricing_catalog. Older writers ignore and preserve this table.
	`CREATE TABLE IF NOT EXISTS openrouter_pricing_catalog (
		id INTEGER PRIMARY KEY CHECK(id = 1),
		payload BLOB NOT NULL,
		etag TEXT NOT NULL,
		as_of TEXT NOT NULL
	)`,

	// Machine-global dashboard memos and their 1-time idempotent migration
	// marker from legacy per-workspace memos. T0 additive tables: SchemaVersion
	// stays 1 and memo_docs/memos remain untouched for v0.54.x downgrades.
	`CREATE TABLE IF NOT EXISTS global_memos (
		position INTEGER PRIMARY KEY,
		memo_id TEXT NOT NULL DEFAULT '',
		source_workspace TEXT NOT NULL DEFAULT '',
		body_json BLOB NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS global_memo_migration (
		id INTEGER PRIMARY KEY CHECK(id = 1),
		migrated_at INTEGER NOT NULL DEFAULT 0
	)`,

	// Version-scoped stale AGENTS.md prompt dismissals (repo_key, shipped_version).
	// T0 additive table: SchemaVersion stays 1 and bootstrap_prompt_dismissals
	// remains untouched for older binary downgrades.
	`CREATE TABLE IF NOT EXISTS bootstrap_stale_dismissals (
		repo_key TEXT NOT NULL,
		shipped_version INTEGER NOT NULL,
		dismissed_at INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (repo_key, shipped_version)
	)`,

	// Machine-global pinned gallery panels and saved launcher presets.
	// T0 additive tables: SchemaVersion stays 1 so older schema-1 binaries
	// ignore and preserve them without corruption.
	`CREATE TABLE IF NOT EXISTS global_panels (
		position INTEGER PRIMARY KEY,
		panel_id TEXT NOT NULL UNIQUE,
		kind TEXT NOT NULL,
		source_workspace TEXT NOT NULL DEFAULT '',
		body_json BLOB NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS global_launch_presets (
		position INTEGER PRIMARY KEY,
		preset_id TEXT NOT NULL UNIQUE,
		kind TEXT NOT NULL,
		body_json BLOB NOT NULL
	)`,
	// Type 2/4 recovery state, additive schema-1 (T0 DDL; T2 recovery).
	// Never derive from session_index or add to keyedTables: old reimports
	// must preserve catalog, intents and cold layout shadow.
	`CREATE TABLE IF NOT EXISTS session_archive_catalog (
  reply_id TEXT PRIMARY KEY,
  location TEXT NOT NULL CHECK(location IN ('hot','pending-hot','archive','conflict','missing')),
  bucket_date TEXT NOT NULL DEFAULT '',
  archive_activity INTEGER NOT NULL DEFAULT 0,
  date_source TEXT NOT NULL DEFAULT '',
  archive_seq INTEGER NOT NULL DEFAULT 0,
  expiry_class TEXT NOT NULL DEFAULT '',
  expiry_basis_at INTEGER NOT NULL DEFAULT 0,
  tier INTEGER NOT NULL DEFAULT 0,
  group_id TEXT NOT NULL DEFAULT '',
  promoted_at INTEGER NOT NULL DEFAULT 0,
  unread_mail INTEGER NOT NULL DEFAULT 0,
  open_asks INTEGER NOT NULL DEFAULT 0,
  open_acks INTEGER NOT NULL DEFAULT 0,
  row_json BLOB,
  updated_at INTEGER NOT NULL DEFAULT 0
)`,
	`CREATE INDEX IF NOT EXISTS session_archive_catalog_page ON session_archive_catalog(bucket_date DESC, archive_activity DESC, reply_id ASC)`,
	`CREATE INDEX IF NOT EXISTS session_archive_catalog_location ON session_archive_catalog(location)`,
	`CREATE INDEX IF NOT EXISTS session_archive_catalog_expiry ON session_archive_catalog(expiry_basis_at) WHERE expiry_class != ''`,
	`CREATE INDEX IF NOT EXISTS session_archive_catalog_seq ON session_archive_catalog(archive_seq) WHERE archive_seq > 0`,
	`CREATE INDEX IF NOT EXISTS session_archive_catalog_seq_key ON session_archive_catalog(archive_seq, reply_id) WHERE archive_seq > 0`,
	// (3792-r1) bounded eviction candidates in ladder order; additive schema-1 (T0).
	// Trailing location makes the candidate read covering (the partial-index
	// predicate's IN term still references the column).
	`CREATE INDEX IF NOT EXISTS session_archive_catalog_evict ON session_archive_catalog(tier, archive_activity, reply_id, location) WHERE location IN ('hot','pending-hot') AND tier BETWEEN 1 AND 4`,
	// (3792-r2) time-driven tier changes (dormancy, cooldown expiry, heartbeat
	// staleness) wake only their own hot rows; additive schema-1 (T0).
	`CREATE TABLE IF NOT EXISTS session_archive_hot_due (
  reply_id TEXT PRIMARY KEY,
  due_at INTEGER NOT NULL
)`,
	`CREATE INDEX IF NOT EXISTS session_archive_hot_due_at ON session_archive_hot_due(due_at, reply_id)`,
	// One-shot cursored hot-catalog backfill; additive schema-1 (T0).
	`CREATE TABLE IF NOT EXISTS session_archive_hot_backfill (
  id INTEGER PRIMARY KEY CHECK(id = 1),
  version INTEGER NOT NULL DEFAULT 0,
  cursor TEXT NOT NULL DEFAULT '',
  complete INTEGER NOT NULL DEFAULT 0,
  updated_at INTEGER NOT NULL DEFAULT 0
)`,
	`CREATE TABLE IF NOT EXISTS session_archive_intents (
  reply_id TEXT PRIMARY KEY,
  group_id TEXT NOT NULL,
  op TEXT NOT NULL CHECK(op IN ('archive','promote')),
  src TEXT NOT NULL,
  dst TEXT NOT NULL,
  bucket_date TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL
)`,
	`CREATE TABLE IF NOT EXISTS session_layout_shadow (
  scope TEXT NOT NULL,
  reply_id TEXT NOT NULL,
  starred INTEGER NOT NULL DEFAULT 0,
  parent TEXT NOT NULL DEFAULT '',
  prev_id TEXT NOT NULL DEFAULT '',
  next_id TEXT NOT NULL DEFAULT '',
  ordinal INTEGER NOT NULL DEFAULT -1,
  in_order INTEGER NOT NULL DEFAULT 0,
  scope_json BLOB,
  revision INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY(scope, reply_id)
)`,
	`CREATE INDEX IF NOT EXISTS session_layout_shadow_id ON session_layout_shadow(reply_id)`,
	`CREATE TABLE IF NOT EXISTS session_archive_migration (
  id INTEGER PRIMARY KEY CHECK(id = 1),
  phase TEXT NOT NULL DEFAULT 'classify' CHECK(phase IN ('classify','move','done')),
  cursor TEXT NOT NULL DEFAULT '',
  classified INTEGER NOT NULL DEFAULT 0,
  complete INTEGER NOT NULL DEFAULT 0,
  updated_at INTEGER NOT NULL DEFAULT 0
)`,
	// Durable Move redirect tombstones (source -> target reply-id).
	// T0 additive table: SchemaVersion stays 1 so older schema-1 binaries ignore
	// and preserve it. Never add to keyedTables and never clear in DeleteSession:
	// tombstones survive session expiry/purge and legacy reimport.
	`CREATE TABLE IF NOT EXISTS session_redirects (
		source_reply_id TEXT PRIMARY KEY,
		target_reply_id TEXT NOT NULL,
		retired_at INTEGER NOT NULL,
		reason TEXT NOT NULL DEFAULT 'move'
	)`,
	// Incomplete transfers belong to the Move, never to the purgeable
	// source. Like session_redirects, keep this out of keyedTables.
	`CREATE TABLE IF NOT EXISTS session_migration_retry (
		op_id TEXT PRIMARY KEY,
		src_reply_id TEXT NOT NULL UNIQUE,
		dst_reply_id TEXT NOT NULL,
		claimed_mail_json BLOB NOT NULL,
		created_at INTEGER NOT NULL
	)`,
	// Async migration job state. T0 additive table: SchemaVersion stays 1 so
	// older schema-1 binaries ignore and preserve it. Never add it to
	// keyedTables and never clear it in DeleteSession: terminal jobs retain
	// their destination identity until bounded terminal cleanup prunes them.
	`CREATE TABLE IF NOT EXISTS session_migration_job (
		job_id TEXT PRIMARY KEY,
		src_reply_id TEXT NOT NULL,
		dst_reply_id TEXT NOT NULL UNIQUE,
		mode TEXT NOT NULL,
		target_root TEXT NOT NULL,
		phase TEXT NOT NULL CHECK(phase IN ('preparing','summarizing','publishing','completed','failed','canceled')),
		label TEXT NOT NULL DEFAULT '',
		target_key TEXT NOT NULL DEFAULT '',
		snapshot BLOB,
		continuity BLOB,
		restart_resume_count INTEGER NOT NULL DEFAULT 0,
		fallback INTEGER NOT NULL DEFAULT 0,
		created_at INTEGER NOT NULL,
		updated_at INTEGER NOT NULL
	)`,
	// At most one unfinished job may reserve a source reply-id. Destination
	// uniqueness stays table-wide (the column UNIQUE) until terminal cleanup
	// prunes an old row.
	`CREATE UNIQUE INDEX IF NOT EXISTS session_migration_job_active_source ON session_migration_job(src_reply_id) WHERE phase IN ('preparing','summarizing','publishing')`,
	// Covering partial indexes serve bounded active/terminal metadata reads
	// and terminal cleanup without scanning the table or its blob columns.
	`CREATE INDEX IF NOT EXISTS session_migration_job_active_order ON session_migration_job(created_at, job_id, src_reply_id, dst_reply_id, mode, target_root, phase, label, target_key, restart_resume_count, fallback, updated_at) WHERE phase IN ('preparing','summarizing','publishing')`,
	`CREATE INDEX IF NOT EXISTS session_migration_job_terminal_order ON session_migration_job(updated_at, job_id, src_reply_id, dst_reply_id, mode, target_root, phase, label, target_key, restart_resume_count, fallback, created_at) WHERE phase IN ('completed','failed','canceled')`,
	// 261212 Phase 2 indexed retention expiry candidates and delete marks; additive schema-1 (T0).
	`CREATE INDEX IF NOT EXISTS session_archive_catalog_expiry_key ON session_archive_catalog(expiry_basis_at, reply_id, location) WHERE expiry_class != ''`,
	`CREATE TABLE IF NOT EXISTS session_archive_expiry (
  reply_id TEXT PRIMARY KEY,
  state TEXT NOT NULL CHECK(state IN ('pending','partial')),
  location TEXT NOT NULL DEFAULT '',
  trash TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
)`,
	`CREATE INDEX IF NOT EXISTS session_archive_expiry_order ON session_archive_expiry(state, updated_at, reply_id)`,
	// Type 2 daemon-private HTTP auth secret requests (non-secret recipes and
	// their outcome checkpoints). T0 additive table: SchemaVersion stays 1 so
	// older schema-1 binaries ignore and preserve it. Never add it to
	// keyedTables: a request outlives its requester's session metadata until
	// its outcome is delivered.
	`CREATE TABLE IF NOT EXISTS http_auth_proposals (
		id TEXT PRIMARY KEY,
		requester TEXT NOT NULL,
		recipe_json BLOB NOT NULL,
		status TEXT NOT NULL,
		saved_method TEXT NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL,
		decided_at INTEGER NOT NULL DEFAULT 0,
		save_attempted INTEGER NOT NULL DEFAULT 0,
		notified INTEGER NOT NULL DEFAULT 0
	)`,
	`CREATE INDEX IF NOT EXISTS http_auth_proposals_delivered ON http_auth_proposals(decided_at DESC, id) WHERE notified = 1`,
	// Type 2 owner setting per HTTP auth slot, kept out of the sealed slot
	// file, whose older readers refuse unknown members. T0 additive table:
	// SchemaVersion stays 1 so older schema-1 binaries ignore and preserve it.
	// Never add it to keyedTables: a legacy reimport has no such setting.
	`CREATE TABLE IF NOT EXISTS http_auth_delegation (
		slot_id TEXT PRIMARY KEY,
		delegable INTEGER NOT NULL DEFAULT 0 CHECK(delegable IN (0, 1))
	)`,
	// Type 2 local-only private mappings behind preview_outside global panels:
	// path and title never enter global_panels. T1 additive table: SchemaVersion
	// stays 1. No foreign key, so older binaries can still delete panel rows;
	// LoadOutsidePreviews sweeps the orphans they leave. Never add it to
	// keyedTables: a legacy reimport must not clear it.
	`CREATE TABLE IF NOT EXISTS global_panel_previews (
		panel_id TEXT PRIMARY KEY,
		ref TEXT NOT NULL UNIQUE,
		path TEXT NOT NULL,
		title TEXT NOT NULL DEFAULT ''
	)`,
}
