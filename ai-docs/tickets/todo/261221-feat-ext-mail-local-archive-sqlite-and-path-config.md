---
title: 메일 확장 전용 단일 SQLite 무제한 로컬 아카이브, 청크 첨부 BLOB, 백필 이어받기 및 저장 경로 오버라이드 설정
related:
  261127-feat-ws-pluggable-chat-mail-client: existing ws-ext/v1 shared ext-cache.sqlite, sync_cursors, and history/fetch baseline
  261221-feat-ext-mail-protocol-triage-html-coauthor-and-demo: downstream capability-gated mail triage RPCs, HTML sanitizer, local drafts API, and demo adapter
  261221-feat-ext-mail-frontend-ux-v3-unified-draft-tabs: downstream frontend Mail UX v3 consumer
---

# Dedicated Single-File SQLite Mail Archive, Chunked Attachment BLOBs, Resumable Backfill, and Storage Path Override Config

## Background

Corporate email accounts frequently impose tight server mailbox quotas (e.g., 4 GB), forcing users to delete or let the server purge older messages and attachments. Meanwhile, Werkschaft's existing shared extension cache (`ext-cache.sqlite` + filesystem `ext-blobs/`, `internal/wsext/cache.go` & `blobs.go`) is structurally unsuitable as an unbounded local mail archive:

1. `DeletePluginData` (`internal/wsext/cache.go:1127-1163`) purges every `ext_records`, `sync_cursors`, and `ext_blobs` entry on adapter uninstall/reinstall.
2. Server tombstones and `replace_snapshot` sweeps (`internal/wsext/cache.go:615-634, 701-756`) clear `indexed_text` (`tombstone=1, data='{}', indexed_text=''`), wiping local search and display when the corporate server purges old mail.
3. The shared DB uses a single `SetMaxOpenConns(1)` + `locking_mode=EXCLUSIVE` WAL connection without `auto_vacuum` (`internal/wsext/cache.go:172, 189-195, 364-374`), so multi-GB mail FTS scans and checkpoints would stall live chat synchronization, freelist bloat would never shrink, and relocating mail storage onto another drive would force moving chat and all other extensions too.
4. Existing `ext-blobs` writes one un-deduplicated filesystem file per attachment (`internal/wsext/blobs.go:330-356`), magnifying Windows antivirus (AhnLab V3) per-file scan overhead and breaking single-artifact backup/portability.

This ticket establishes the dedicated, single-file SQLite local Mail Archive store (`mail-archive.sqlite`), content-addressed 128 KiB chunked attachment BLOB storage, co-located persistent Mail Drafts table, copy-on-upsert sync retention immune to server deletes and adapter reinstalls, Go-level federated search with fail-closed per-folder AI read authorization, resumable background mailbox backfill, explicit user-initiated trim with incremental vacuum, and the global-only `dashboard.ext_mail_archive_db_path` path-override setting. The approved interactive UX mockup v3 is tracked at `ai-docs/assets/mockups/261221/mail-extension/index.html` (with sibling `styles.css`, `app.js`, `mock-api.js`) and lands alongside this ticket so downstream references resolve cleanly.

## Decisions

1. **Dedicated single-file Mail Archive SQLite DB separate from `ext-cache.sqlite` (`(5473)=a`, `(5481)=ok`)**:
   - Store archived mail envelopes, bodies/HTML, dedicated FTS5 search index, chunked payload attachments, local unsent mail drafts, and resumable backfill state in one dedicated SQLite file (default `<dashboard-state-dir>/mail-archive.sqlite`), partitioned internally by `(plugin_id, workspace_ext_id)`.
   - Keep `ext-cache.sqlite` lean for live chat/extension sync, `sync_cursors`, `chat_conversation_host_prefs` (`agent_read_opt_in`), and Chat's `chat_proposals`.
   - *Rejected*: Storing unbounded mail history or attachments inside shared `ext-cache.sqlite` (broken by uninstall purge, tombstone FTS wipe, chat write contention, and inability to relocate mail alone); per-adapter split SQLite files (complicates cross-account search and single-file backup).

2. **`performance.md` Rule 8 approved exception — 128 KiB chunked SHA-256 deduplicated attachment BLOBs inside SQLite, no arbitrary cap on regular payload attachments (`(5479)=a`)**:
   - **Rule exception record**: `ai-docs/manuals/performance.md` Type-5 default (`performance.md:102, 114-116`) keeps opaque blobs as plain files; per Rule 8 (`performance.md:72-75`), Owner explicitly approved `(5479)=a` storing daemon-only payload-embedded regular mail attachments inside the single `mail-archive.sqlite` file for single-artifact portability, reduced Windows V3 AV file count, and unified backup/FTS management, subject to the cold-history RSS and Windows file-I/O verification gates below.
   - Store payload-embedded regular attachments in `mail_blobs(sha256 PK, ...)` + `mail_blob_chunks(sha256, chunk_no, data BLOB)` using **128 KiB chunks** (following the in-repo `execjob/output_store.go:39-49` and `hosted_store.go:236` pattern for pure-Go `modernc.org/sqlite v1.30.2`, which does not expose `sqlite3_blob_open` through `database/sql`). List/metadata/FTS queries NEVER select chunk rows; attachment ingest and HTTP download stream chunk-by-chunk with bounded RAM.
   - Do **not** impose an arbitrary 25 MiB truncation cap on payload-embedded regular attachments (bypassing the Type-5 `ext-blobs` `DefaultBlobMaxSizeBytes` cap via chunked ingest).
   - **Ignore external large-file download links** (e.g., corporate groupware expiring download URLs embedded in HTML/attachment metadata): never crawl or download external links; retain their metadata/links verbatim only.
   - *Rejected*: 25 MiB single-attachment cap on archived payloads; single-row unchunked BLOBs (would materialize whole attachments in RAM through `database/sql`); per-file filesystem `ext-blobs` directory.

3. **Unbounded retention immune to server deletion/4 GB purge and UI deletion (`(5478)=a`)**:
   - Every synced mail message is copied into `mail-archive.sqlite` on upsert (copy-on-upsert).
   - Adapter uninstall (`DeletePluginData`), server tombstones, `replace_snapshot` absence, or normal server-side deletion/trash actions NEVER erase the local archive copy; server absence transitions `server_state` from `'live'` to `'deleted_on_server'` and records `server_deleted_at`, keeping the full payload, FTS5 entry, and attachment chunks searchable and readable.
   - Local archive data is deleted ONLY by explicit user-initiated **Local Trim** or explicit **Local Purge** operations; zero automatic age/count/size eviction exists.
   - *Rejected*: Mirroring UI or server permanent deletes into local archive erasure; relying on accidental non-tombstone retention.

4. **Co-located local Mail Drafts table in `mail-archive.sqlite` (`(5473)=a`, `(5481)=ok`)**:
   - Place the `mail_drafts` table inside `mail-archive.sqlite` so unsent human drafts, AI-proposed drafts, and co-authoring state survive adapter uninstall/reinstall and travel with single-file backup/relocation, while never leaking unfinished drafts to external corporate mail servers before explicit human send.
   - Keep `chat_proposals` in `ext-cache.sqlite` completely untouched for Chat (`(5477)=ok`).
   - *Rejected*: Browser web storage (prohibited by `(5312)=a`); external corporate server Drafts folder as primary source of truth; storing mail drafts in `ext-cache.sqlite`.

5. **Global-only storage path override `dashboard.ext_mail_archive_db_path` with restart-apply & safe adoption (`(5480)=a`, `(5482)=ok`)**:
   - Register `dashboard.ext_mail_archive_db_path` (`type: "string"`, `default: ""`, `default_scope: "global"`, GlobalOnly) in `agents-plugin-wsflow/dashboard-config-manifest.json` using **existing manifest schema fields only** (never add new manifest fields -> **T0**), add catalog row (`section: "dashboard"`, `control: "text"`) in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-catalog.json`, add translations to ALL `internal/wsi18n/tables/*.json` locales, regenerate embedded assets via `scripts/generate-package-assets.py`, and exclude the machine-local path from portable config transfer (`internal/wsconfigservice/transfer_portability.go`, matching `dashboard.companion_soul_dir` and `dashboard.extension_sources`).
   - Resolve paths via `wssqlite.FileURI` (`internal/wssqlite/uri.go:12-18`) for Windows alternate-drive and special-character safety, creating parent directories `0700` when needed and setting OS owner-private file permissions (`makePrivate`).
   - **Transition semantics (`(5480)=a`)**: path changes take effect on the next daemon start. If the target path already contains a valid `mail-archive.sqlite` DB, adopt and open it; if absent, create and initialize a fresh archive DB; if a non-SQLite or corrupt file occupies the path, fail safely with a clear diagnostic without overwriting it. Never attempt live multi-GB auto-copying; guide users to stop the daemon and move/copy the single `.sqlite` file when relocating existing history.
   - **Security scope (`(5482)=ok`)**: rely on OS owner-private permissions and host disk encryption (e.g., BitLocker/FileVault); no custom SQLite encryption layer in v1.
   - *Rejected*: Live hot-relocation / automatic multi-GB background copy; `ext.mail.*` namespace (prohibited by `internal/mcp/config_manifest.go:201-203, 253-256`).

6. **Protocol-agnostic resumable background mailbox backfill (`mail_backfill_state`)**:
   - External mail protocols (IMAP `UID FETCH`/`CONDSTORE`, Exchange/Gmail delta APIs, corporate webmail paginated REST APIs) remain completely hidden behind `ws-ext/v1` adapters (`261127-feat-ws-pluggable-chat-mail-client`).
   - Support BOTH adapter-pushed backfill (`cache/upsert` + `sync/cursor_save`/`sync/cursor_load`) AND a host-driven throttled, resumable background backfill runner calling `history/fetch` (`direction: "older"`, bounded `limit`, polite rate limit) per mail folder for adapters advertising `sync_backfill`, checkpointing progress in `mail_backfill_state` so newest mail is immediately usable while older history loads incrementally across daemon restarts with explicit pause/resume/status controls.

7. **Compatibility tier — T0/T1 patch-safe (`(5477)=ok`, `release-compatibility.md` Row 64)**:
   - Adding `mail-archive.sqlite` as a separate file, adding `dashboard.ext_mail_archive_db_path` using existing manifest fields (old binaries ignore unknown config keys and preserve them via `internal/wsconfig/resolver.go:372-382` & `preserve.go:37-45`), and adding additive dashboard HTTP routes under `/api/ext/chat/mail/archive/*` is **T0/T1 patch-safe** (zero `ext-cache.sqlite` `schema_version` bump, zero new manifest schema fields, zero MCP tool/arg removals). Record the source-backed scenario as Row 64 in `ai-docs/manuals/release-compatibility.md`.

## Literal Contracts & Schema Sketches

### SQLite PRAGMAs & Schema (`mail-archive.sqlite`)

New DB initialization MUST execute `PRAGMA auto_vacuum = INCREMENTAL;` **before** creating any tables (following `internal/mcp/session_db_open.go:329-344`):

```sql
PRAGMA auto_vacuum = INCREMENTAL;
PRAGMA locking_mode = EXCLUSIVE;
PRAGMA journal_mode = WAL;
PRAGMA synchronous = NORMAL;
PRAGMA busy_timeout = 5000;
PRAGMA journal_size_limit = 67108864;
PRAGMA foreign_keys = ON;
PRAGMA temp_store = MEMORY;
PRAGMA cache_size = -16384; -- 16 MiB bounded page cache

CREATE TABLE IF NOT EXISTS mail_archive_meta (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
); -- stores schema_version = '1'

CREATE TABLE IF NOT EXISTS mail_archive_messages (
  rowid                 INTEGER PRIMARY KEY AUTOINCREMENT,
  plugin_id             TEXT NOT NULL,
  workspace_ext_id      TEXT NOT NULL,
  ext_msg_id            TEXT NOT NULL,
  folder_ext_id         TEXT NOT NULL,
  folder_role           TEXT NOT NULL DEFAULT '',
  thread_root_id        TEXT NOT NULL DEFAULT '',
  in_reply_to           TEXT NOT NULL DEFAULT '',
  sort_key              INTEGER NOT NULL,
  sent_at               TEXT NOT NULL,
  sender_ext_id         TEXT NOT NULL DEFAULT '',
  sender_name           TEXT NOT NULL DEFAULT '',
  sender_email          TEXT NOT NULL DEFAULT '',
  subject               TEXT NOT NULL DEFAULT '',
  recipients_text       TEXT NOT NULL DEFAULT '', -- indexed To/Cc/Bcc display text
  plain_fallback        TEXT NOT NULL DEFAULT '',
  text_md               TEXT NOT NULL DEFAULT '',
  body_html_sanitized   TEXT NOT NULL DEFAULT '',
  blocked_images_json   TEXT NOT NULL DEFAULT '[]',
  mail_meta_json        TEXT NOT NULL DEFAULT '{}',
  attachments_json      TEXT NOT NULL DEFAULT '[]', -- metadata + blob sha256 or external_link flag
  attachment_names      TEXT NOT NULL DEFAULT '',
  has_attachments       INTEGER NOT NULL DEFAULT 0,
  size_bytes            INTEGER NOT NULL DEFAULT 0,
  is_starred            INTEGER NOT NULL DEFAULT 0,
  is_unread             INTEGER NOT NULL DEFAULT 0,
  server_state          TEXT NOT NULL DEFAULT 'live' CHECK (server_state IN ('live', 'deleted_on_server')),
  server_deleted_at     TEXT NOT NULL DEFAULT '',
  archived_at           TEXT NOT NULL,
  updated_at            TEXT NOT NULL,
  UNIQUE(plugin_id, workspace_ext_id, ext_msg_id)
);

CREATE INDEX IF NOT EXISTS idx_mail_arch_folder_sort
  ON mail_archive_messages(plugin_id, workspace_ext_id, folder_ext_id, sort_key DESC, ext_msg_id DESC);
CREATE INDEX IF NOT EXISTS idx_mail_arch_thread
  ON mail_archive_messages(plugin_id, workspace_ext_id, thread_root_id, sort_key ASC);
CREATE INDEX IF NOT EXISTS idx_mail_arch_server_state_sort
  ON mail_archive_messages(plugin_id, workspace_ext_id, server_state, sort_key ASC);

CREATE VIRTUAL TABLE IF NOT EXISTS mail_archive_fts USING fts5(
  subject,
  sender_name,
  sender_email,
  recipients_text,
  plain_fallback,
  attachment_names,
  content='mail_archive_messages',
  content_rowid='rowid',
  tokenize='unicode61'
);

CREATE TABLE IF NOT EXISTS mail_blobs (
  sha256       TEXT PRIMARY KEY,
  size_bytes   INTEGER NOT NULL,
  chunk_count  INTEGER NOT NULL,
  mime         TEXT NOT NULL DEFAULT 'application/octet-stream',
  created_at   TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS mail_blob_chunks (
  sha256    TEXT NOT NULL REFERENCES mail_blobs(sha256) ON DELETE CASCADE,
  chunk_no  INTEGER NOT NULL,
  data      BLOB NOT NULL,
  PRIMARY KEY(sha256, chunk_no)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS mail_message_blobs (
  plugin_id        TEXT NOT NULL,
  workspace_ext_id TEXT NOT NULL,
  ext_msg_id       TEXT NOT NULL,
  sha256           TEXT NOT NULL REFERENCES mail_blobs(sha256),
  PRIMARY KEY(plugin_id, workspace_ext_id, ext_msg_id, sha256)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS mail_drafts (
  draft_id              TEXT PRIMARY KEY,
  plugin_id             TEXT NOT NULL,
  workspace_ext_id      TEXT NOT NULL,
  origin                TEXT NOT NULL CHECK (origin IN ('human', 'ai')),
  ai_linked_session_key TEXT NOT NULL DEFAULT '',
  tab_open              INTEGER NOT NULL DEFAULT 1,
  has_notice_dot        INTEGER NOT NULL DEFAULT 0,
  reply_thread_id       TEXT NOT NULL DEFAULT '',
  in_reply_to           TEXT NOT NULL DEFAULT '',
  to_json               TEXT NOT NULL DEFAULT '[]',
  cc_json               TEXT NOT NULL DEFAULT '[]',
  bcc_json              TEXT NOT NULL DEFAULT '[]',
  subject               TEXT NOT NULL DEFAULT '',
  body                  TEXT NOT NULL DEFAULT '',
  attachments_json      TEXT NOT NULL DEFAULT '[]',
  pending_ai_diff_json  TEXT NOT NULL DEFAULT '',
  undo_stack_json       TEXT NOT NULL DEFAULT '[]',
  created_at            TEXT NOT NULL,
  updated_at            TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_mail_drafts_scope
  ON mail_drafts(plugin_id, workspace_ext_id, tab_open, updated_at DESC);

CREATE TABLE IF NOT EXISTS mail_backfill_state (
  plugin_id        TEXT NOT NULL,
  workspace_ext_id TEXT NOT NULL,
  folder_ext_id    TEXT NOT NULL,
  oldest_cursor    TEXT NOT NULL DEFAULT '',
  status           TEXT NOT NULL DEFAULT 'idle' CHECK (status IN ('idle', 'running', 'paused', 'completed', 'error')),
  fetched_count    INTEGER NOT NULL DEFAULT 0,
  last_error       TEXT NOT NULL DEFAULT '',
  updated_at       TEXT NOT NULL,
  PRIMARY KEY(plugin_id, workspace_ext_id, folder_ext_id)
) WITHOUT ROWID;
```

### Federated Search, Trim, Blob Stream & Backfill API Contracts

```go
// Go-level federated search (no SQLite ATTACH across EXCLUSIVE WAL connections):
// 1. For agent-scoped queries, pre-query allowed (plugin_id, workspace_ext_id, folder_ext_id)
//    from ext-cache.sqlite chat_conversation_host_prefs WHERE agent_read_opt_in = 1 (fail-closed).
// 2. Query ext-cache.sqlite (chat/live) and mail-archive.sqlite (mail FTS5) separately.
// 3. Merge & deduplicate by (sort_key DESC, ext_msg_id DESC, plugin_id, workspace_ext_id, conversation_ext_id).

type MailArchiveTrimRequest struct {
	PluginID             string   `json:"plugin_id,omitempty"`
	WorkspaceExtID       string   `json:"workspace_ext_id,omitempty"`
	BeforeTS             string   `json:"before_ts,omitempty"`             // RFC3339
	FolderExtIDs         []string `json:"folder_ext_ids,omitempty"`
	DeletedOnServerOnly  bool     `json:"deleted_on_server_only,omitempty"`
	AttachmentsOverBytes int64    `json:"attachments_over_bytes,omitempty"` // strip >N byte blobs only, keep envelope+body
	DryRun               bool     `json:"dry_run,omitempty"`
}

type MailArchiveTrimResult struct {
	MatchedMessages int64 `json:"matched_messages"`
	DeletedMessages int64 `json:"deleted_messages"`
	FreedBlobs      int64 `json:"freed_blobs"`
	FreedBytes      int64 `json:"freed_bytes"`
	VacuumPages     int64 `json:"vacuum_pages"`
	DBSizeBytes     int64 `json:"db_size_bytes"`
}
```

Additive HTTP endpoints under `/api/ext/chat/mail/archive`:
- `GET  /api/ext/chat/mail/archive/stats` -> DB path, resolved override status, file size bytes, total messages, `deleted_on_server` count, unique blob count & total blob bytes, per-folder backfill status.
- `POST /api/ext/chat/mail/archive/trim` -> executes `MailArchiveTrimRequest` (supports `dry_run: true` preview; deletes in indexed `LIMIT 500` batches, GC unreferenced `mail_blobs`, runs bounded `PRAGMA incremental_vacuum(128)` loop — never O(N) single giant transaction).
- `GET  /api/ext/chat/mail/archive/blobs/{sha256}` -> streams 128 KiB chunks with `Content-Type` / `Content-Disposition` and bounded RAM (zero whole-blob `[]byte` allocation).
- `POST /api/ext/chat/mail/archive/backfill/{start|pause|resume}` + `GET /api/ext/chat/mail/archive/backfill` -> controls and inspects the throttled, resumable per-folder `history/fetch` runner.

## Constraints

- **Implementation Conventions** (read before editing matching paths):
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/wsflow-mirroring.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/config-settings-ui.md`
- **No machine-specific host/profile names** in tracked docs, code, or tests.
- **Process budget (`performance.md` Rule 6)**: in-process Go SQLite only — zero sidecar indexer or helper processes.
- **Unified test wait criteria (`ai-docs/manuals/testing.md`)**: all new/modified Go tests use `wstestutil.Wait*` / causal barriers (no `time.Sleep`, no POSIX-only mode assertions without Windows guards, no Node dependency outside `//go:build browser`).
- **Chat preservation**: zero behavioral changes to `ext-cache.sqlite` chat sync, `chat_proposals`, or `ext-blobs` for non-mail extensions.

## Prior Art

- Chunked BLOB storage & meta-only queries: `internal/execjob/output_store.go:39-49`, `internal/execjob/hosted_store.go:236`.
- `auto_vacuum=INCREMENTAL` & bounded `incremental_vacuum(128)`: `internal/mcp/session_db_open.go:329-344`, `internal/mcp/session_db_gc.go:178-181`.
- Global path-override config key & transfer exclusion: `agents-plugin-wsflow/dashboard-config-manifest.json:321-326` (`dashboard.companion_soul_dir`), `internal/wsdashboard/extension_host.go:97-102` (`dashboard.extension_sources`), `internal/wsconfigservice/transfer_portability.go:206-210`.
- Safe Windows SQLite URI encoding: `internal/wssqlite/uri.go:12-18`.

## Phases

### Phase 1: Dedicated Mail Archive SQLite Store, Copy-on-Upsert Retention, Chunked BLOBs, Federated Search, Resumable Backfill, User Trim & Path Config

1. Implement the dedicated Mail Archive store package (e.g., `internal/wsmailarchive/` or `internal/wschat/mail_archive_*.go`) with the schema, PRAGMAs (`auto_vacuum=INCREMENTAL`, `WAL`, `journal_size_limit`, bounded `cache_size`, `wssqlite.FileURI`, `makePrivate`), FTS5 triggers, 128 KiB chunked SHA-256 deduplicated BLOB writer/streamer, `mail_drafts` storage primitives, and `mail_backfill_state`.
2. Wire copy-on-upsert into the `wsext`/`wschat` mail ingestion path so every synced mail record and its payload-embedded regular attachments (ignoring external large-file links) archive idempotently; mark server tombstones and `replace_snapshot` absences as `server_state='deleted_on_server'` without deleting archive rows or clearing FTS5 text, and ensure `DeletePluginData` leaves `mail-archive.sqlite` untouched.
3. Implement Go-level federated search combining `ext-cache.sqlite` + `mail-archive.sqlite` on the canonical `(sort_key, ext_msg_id, plugin_id, workspace_ext_id, conversation_ext_id)` tuple, enforcing fail-closed `agent_read_opt_in` pre-filtering from `chat_conversation_host_prefs` for all AI agent queries.
4. Implement the explicit user-trim engine (including `dry_run`, attachments-over-bytes-only mode, batched `LIMIT` deletes, orphan BLOB GC, and bounded `incremental_vacuum(128)` loop), archive stats endpoint, chunked attachment streaming endpoint, and throttled resumable `history/fetch` background backfill runner with pause/resume/status endpoints.
5. Register `dashboard.ext_mail_archive_db_path` across `agents-plugin-wsflow/dashboard-config-manifest.json`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-catalog.json`, all `internal/wsi18n/tables/*.json` locales, `internal/wsconfigservice/transfer_portability.go`, and `wsdashboard` startup wiring (restart-apply + safe adopt/init without auto-copying), then regenerate assets via `scripts/generate-package-assets.py`.
6. Record the source-backed T0/T1 compatibility verdict as Row 64 in `ai-docs/manuals/release-compatibility.md`.

**Verification**:
- Unit and integration tests covering: copy-on-upsert retention across server tombstones, `replace_snapshot` sweeps, and `DeletePluginData` uninstall; 128 KiB chunked SHA-256 deduplication and >25 MiB streaming write/read with bounded heap allocation; external large-file link non-download; FTS5 search + Go-level federated merge + fail-closed `agent_read_opt_in` denial for non-opted-in folders; `dry_run` and real trim (date/folder/deleted-on-server/attachments-over-bytes) with `incremental_vacuum` file-size reduction; resumable backfill restart recovery and pause/resume; `dashboard.ext_mail_archive_db_path` adoption, fresh creation, corrupt-target refusal, Windows path/URI handling, transfer exclusion, and config/i18n/generated-asset drift tests.
- `performance.md` measurement verification: measure startup duration/read volume, hot-list file-ops-per-action (confirming zero chunk BLOB reads on list/search), and peak/steady RSS against a representative large cold archive fixture (thousands of messages + chunked attachments) and record empirical metrics in `### Result`.
- Static & parity guards: `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`, `internal/wsconfig*`, `internal/wsext`, `internal/wschat`, `internal/wsdashboard` targeted Go test suites green.
