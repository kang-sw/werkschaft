---
title: 메일 확장 전용 단일 SQLite 무제한 로컬 아카이브, 청크 첨부 BLOB, 백필 이어받기 및 저장 경로 오버라이드 설정
related:
  261127-feat-ws-pluggable-chat-mail-client: existing ws-ext/v1 shared ext-cache.sqlite, sync_cursors, and history/fetch baseline
  261221-feat-ext-mail-protocol-triage-html-coauthor-and-demo: downstream capability-gated mail triage RPCs, HTML sanitizer, local drafts API, and demo adapter
  261221-feat-ext-mail-frontend-ux-v3-unified-draft-tabs: downstream frontend Mail UX v3 consumer
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 362894ef8d5f6644
sage-review-completeness-reviewed: 362894ef8d5f6644
completed: 2026-12-21
---

# Dedicated Single-File SQLite Mail Archive, Chunked Attachment BLOBs, Resumable Backfill, and Storage Path Override Config

## Background

Corporate email accounts frequently impose tight server mailbox quotas (e.g., 4 GB), forcing users to delete or let the server purge older messages and attachments. Meanwhile, Werkschaft's existing shared extension cache (`ext-cache.sqlite` + filesystem `ext-blobs/`, `agents-plugin-tool/internal/wsext/cache.go` & `blobs.go`) is structurally unsuitable as an unbounded local mail archive:

1. `DeletePluginData` (`agents-plugin-tool/internal/wsext/cache.go:1127-1163`) purges every `ext_records`, `sync_cursors`, and `ext_blobs` entry on adapter uninstall/reinstall.
2. Server tombstones and `replace_snapshot` sweeps (`agents-plugin-tool/internal/wsext/cache.go:615-634, 701-756`) clear `indexed_text` (existing rows retain `data_json`; tombstone insertion uses `'{}'`, while conflict updates and snapshot sweeps set `tombstone=1, indexed_text=''`; `agents-plugin-tool/internal/wsext/cache.go#L615-L622`, `agents-plugin-tool/internal/wsext/cache.go#L745-L745`), wiping local search and display when the corporate server purges old mail.
3. The shared DB uses a single `SetMaxOpenConns(1)` + `locking_mode=EXCLUSIVE` WAL connection without `auto_vacuum` (`agents-plugin-tool/internal/wsext/cache.go:172, 189-195, 364-374`), so multi-GB mail FTS scans and checkpoints share the live chat connection and may delay synchronization; without vacuum or reuse, freelist pages do not automatically reduce file size, and relocating mail storage onto another drive would force moving chat and all other extensions too.
4. Existing `ext-blobs` writes one un-deduplicated filesystem file per attachment (`agents-plugin-tool/internal/wsext/blobs.go:330-356`), magnifying Windows antivirus (AhnLab V3) per-file scan overhead and breaking single-artifact backup/portability.

This ticket establishes the dedicated, single-file SQLite local Mail Archive store (`mail-archive.sqlite`), content-addressed 128 KiB chunked attachment BLOB storage, co-located persistent Mail Drafts table, copy-on-upsert sync retention immune to server deletes and adapter reinstalls, Go-level federated search with fail-closed per-folder AI read authorization, resumable background mailbox backfill, explicit user-initiated trim with incremental vacuum, and the global-only `dashboard.ext_mail_archive_db_path` path-override setting. The approved interactive UX mockup v3 is tracked at `ai-docs/assets/mockups/261221/mail-extension/index.html` (with sibling `styles.css`, `app.js`, `mock-api.js`) and lands alongside this ticket so downstream references resolve cleanly.

## Decisions

1. **Dedicated single-file Mail Archive SQLite DB separate from `ext-cache.sqlite` (`(5473)=a`, `(5481)=ok`)**:
   - Store archived mail envelopes, bodies/HTML, dedicated FTS5 search index, chunked payload attachments, local unsent mail drafts, and resumable backfill state in one dedicated SQLite file (default `<dashboard-state-dir>/mail-archive.sqlite`), partitioned internally by `(plugin_id, workspace_ext_id)`.
   - Keep `ext-cache.sqlite` lean for live chat/extension sync, `sync_cursors`, `chat_conversation_host_prefs` (`agent_read_opt_in`), and Chat's `chat_proposals`.
   - *Rejected*: Storing unbounded mail history or attachments inside shared `ext-cache.sqlite` (broken by uninstall purge, tombstone FTS wipe, chat write contention, and inability to relocate mail alone); per-adapter split SQLite files (complicates cross-account search and single-file backup).

2. **`performance.md` Rule 8 approved exception — 128 KiB chunked SHA-256 deduplicated attachment BLOBs inside SQLite, no arbitrary cap on regular payload attachments (`(5479)=a`)**:
   - **Rule exception record**: `ai-docs/manuals/performance.md` Type-5 default (`performance.md:102, 114-116`) keeps opaque blobs as plain files; per Rule 8 (`performance.md:72-75`), Owner explicitly approved `(5479)=a` storing daemon-only payload-embedded regular mail attachments inside the single `mail-archive.sqlite` file for single-artifact portability, reduced Windows V3 AV file count, and unified backup/FTS management, subject to the cold-history RSS and Windows file-I/O verification gates below.
   - Store payload-embedded regular attachments in `mail_blobs(sha256 PK, ...)` + `mail_blob_chunks(sha256, chunk_no, data BLOB)` using **128 KiB chunks** (using chunked BLOB and metadata-only query precedents at `agents-plugin-tool/internal/execjob/output_store.go#L39-L49` and `agents-plugin-tool/internal/execjob/hosted_store.go#L236-L239` (these precedents do not specify the approved 128 KiB mail chunk size) for pure-Go `modernc.org/sqlite v1.30.2`, whose standard row reader materializes each selected BLOB as a full-length `[]byte` (`modernc.org/sqlite@v1.30.2/sqlite.go#L272-L278` and `#L917-L930` in the Go module cache); this evidence concerns ordinary row reads, not every possible low-level SQLite binding). List/metadata/FTS queries NEVER select chunk rows; attachment ingest and HTTP download stream chunk-by-chunk with bounded RAM.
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
   - Register `dashboard.ext_mail_archive_db_path` (`type: "string"`, `default: ""`, `default_scope: "global"`, GlobalOnly) in `agents-plugin-wsflow/dashboard-config-manifest.json` using **existing manifest schema fields only** (never add new manifest fields -> **T0**), add catalog row (`section: "dashboard"`, `control: "text"`) in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-catalog.json`, add translations to ALL `agents-plugin-tool/internal/wsi18n/tables/*.json` locales, regenerate embedded assets via `agents-plugin-tool/scripts/generate-package-assets.py`, and exclude the machine-local path from portable config transfer (`agents-plugin-tool/internal/wsconfigservice/transfer_portability.go`, matching `dashboard.companion_soul_dir` and `dashboard.extension_sources`).
   - Resolve paths via `wssqlite.FileURI` (`agents-plugin-tool/internal/wssqlite/uri.go:12-18`) for Windows alternate-drive and special-character safety, creating parent directories `0700` when needed and setting OS owner-private file permissions (follow the package-private `makePrivate` implementation in `agents-plugin-tool/internal/wsext/private_unix.go` and `agents-plugin-tool/internal/wsext/private_windows.go#L16-L18`; it is not exported for another package to call).
   - **Transition semantics (`(5480)=a`)**: path changes take effect on the next daemon start. If the target path already contains a valid `mail-archive.sqlite` DB, adopt and open it; if absent, create and initialize a fresh archive DB; if a non-SQLite or corrupt file occupies the path, fail safely with a clear diagnostic without overwriting it. Never attempt live multi-GB auto-copying; guide users to stop the daemon and move/copy the single `.sqlite` file when relocating existing history.
   - **Security scope (`(5482)=ok`)**: rely on OS owner-private permissions and host disk encryption (e.g., BitLocker/FileVault); no custom SQLite encryption layer in v1.
   - *Rejected*: Live hot-relocation / automatic multi-GB background copy; multi-segment manifest namespace `ext.mail.` (nested key suffixes are allowed; namespace validation is in `agents-plugin-tool/internal/mcp/config_manifest.go:201-203, 253-256`).

6. **Protocol-agnostic resumable background mailbox backfill (`mail_backfill_state`)**:
   - External mail protocols (IMAP `UID FETCH`/`CONDSTORE`, Exchange/Gmail delta APIs, corporate webmail paginated REST APIs) remain completely hidden behind `ws-ext/v1` adapters (`261127-feat-ws-pluggable-chat-mail-client`).
   - Support BOTH adapter-pushed backfill (`cache/upsert` + `sync/cursor_save`/`sync/cursor_load`) AND a host-driven throttled, resumable background backfill runner calling `history/fetch` (`direction: "older"`, bounded `limit`, polite rate limit) per mail folder for adapters advertising `sync_backfill`, checkpointing progress in `mail_backfill_state` so newest mail is immediately usable while older history loads incrementally across daemon restarts with explicit pause/resume/status controls.

7. **Compatibility tier — T0/T1 patch-safe (`(5477)=ok`, `release-compatibility.md` planned Row 64)**:
   - Adding `mail-archive.sqlite` as a separate file, adding `dashboard.ext_mail_archive_db_path` using existing manifest fields (old binaries ignore unknown config keys and preserve them via `agents-plugin-tool/internal/wsconfig/resolver.go:372-382` & `preserve.go:37-45`), and adding additive dashboard HTTP routes under `/api/ext/chat/mail/archive/*` is **T0/T1 patch-safe** (zero `ext-cache.sqlite` `schema_version` bump, zero new manifest schema fields, zero MCP tool/arg removals). Record the source-backed scenario as Row 64 in `ai-docs/manuals/release-compatibility.md` (the current scenario sheet ends at Row 63; Row 64 is a planned addition, not existing evidence).

8. **(5484) [technical] Archive durability before cursor acknowledgement.** Commit each mail envelope and complete attachment references durably in the archive before acknowledging ingestion or advancing the shared-cache/backfill cursor. Use stable scoped IDs and idempotent replay after any cross-database interruption; never hold cross-store locks while calling adapters. Rejected: cursor-first acknowledgement, which can skip unarchived messages after a crash.
9. **(5485) [technical] Checkpointed clean-close relocation.** The single-file copy instruction applies only after ingestion is quiesced, WAL checkpoint completion is verified, and all archive handles close successfully. On busy/checkpoint/close failure retain the original file and sidecars and refuse single-file-copy guidance; recover/open the original database before retrying. Rejected: copying only the main file while uncheckpointed WAL may contain committed history.
10. **(5486) [technical] Scoped attachment authorization.** Keep the content hash as storage identity, but require plugin/workspace plus message or draft context on every blob read. Resolve ownership through message/draft references, enforce dashboard authentication and agent folder/session authorization where applicable, and deny hash-only or cross-account access. Rejected: treating knowledge of a SHA-256 value as authority.
11. **(5487) [technical] Draft-owned blob references survive trim.** Add mail_draft_blobs(draft_id, sha256) with foreign keys and atomic reference updates alongside message references. GC deletes a blob only when neither message nor draft owns it; tab close does not release draft ownership, explicit draft delete does. Ingest failure must leave no visible partial blob. Rejected: message-only GC, which can destroy attachments of unsent drafts.

13. **(5488) [technical, Owner-confirmed] Negotiate a Mail-only staging-file archive transfer without the shared blob size cap.** Owner explicitly confirmed 5488=ok via lead digest (2026-12-21).
Use additive mail_archive_stream capability and mail/archive_blob_prepare / mail/archive_blob_commit over the existing private staging-file handoff pattern, rather than enlarging JSON-RPC frames or raising shared Chat blob caps. Prepare binds an opaque token/path to plugin/workspace/message-or-draft ownership, optional expected size and SHA-256 (unknown expectations are allowed). Adapter writes decoded regular payload bytes incrementally; commit streams 128 KiB chunks, computes authoritative size/hash at commit and validates any supplied expectations, then publishes complete metadata and ownership references atomically. Frames contain metadata/references only and retain the 4 MiB cap. Clean temporary staging on success/failure and stale uploads at restart; never expose partial blobs. No arbitrary regular payload cap and no external-link fetching.
The archive ticket owns minimal capability/method declarations and wsext/supervisor integration; protocol/demo successor implements demo support. Old adapters keep the existing capped path when representable and report an explicit retryable adapter-upgrade requirement for oversized unavailable payloads; do not advance ingestion cursors past an incomplete archive. Preserve Chat and test directional old/new host/adapter combinations as T0/T1.
Reason: current blob methods have a 25 MiB default cap, no range/chunk RPC and a separate 4 MiB frame cap. Scoped staging streams avoid whole-attachment RAM and preserve the confirmed archive contract. Rejected: attachment bytes in RPC frames, whole-attachment arrays, or silent truncation. Uncertainty: implementation must prove measured bounded RSS, crash cleanup, and old-adapter degradation.

12. **(5494) [technical] Stream unknown-length/hash inputs without a preliminary pass.** Prepare-time size/hash expectations are optional; commit computes authoritative values while streaming and rejects any supplied mismatch before atomic publication. Rejected: requiring a pre-read of every large attachment, which doubles source I/O. Applies to the confirmed (5488) contract. Evidence: existing commit declarations at agents-plugin-tool/internal/wsext/protocol.go:453-458.

## Literal Contracts & Schema Sketches

### SQLite PRAGMAs & Schema (`mail-archive.sqlite`)

New DB initialization MUST execute `PRAGMA auto_vacuum = INCREMENTAL;` **before** creating any tables (following `agents-plugin-tool/internal/mcp/session_db_open.go:329-344`):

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
  revision              INTEGER NOT NULL DEFAULT 1, -- optimistic concurrency for downstream draft service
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

CREATE TABLE IF NOT EXISTS mail_draft_blobs (
  draft_id TEXT NOT NULL REFERENCES mail_drafts(draft_id) ON DELETE CASCADE,
  sha256 TEXT NOT NULL REFERENCES mail_blobs(sha256),
  PRIMARY KEY(draft_id, sha256)
) WITHOUT ROWID;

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
- `GET  /api/ext/chat/mail/archive/blobs/{sha256}` (requires plugin_id, workspace_ext_id and ext_msg_id or draft_id ownership context) -> streams 128 KiB chunks with `Content-Type` / `Content-Disposition` and bounded RAM (zero whole-blob `[]byte` allocation).
- `POST /api/ext/chat/mail/archive/backfill/{start|pause|resume}` + `GET /api/ext/chat/mail/archive/backfill` -> controls and inspects the throttled, resumable per-folder `history/fetch` runner.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-wsflow/dashboard-config-manifest.json, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, ai-docs/assets/mockups/)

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

- Chunked BLOB storage & meta-only queries: `agents-plugin-tool/internal/execjob/output_store.go:39-49`, `agents-plugin-tool/internal/execjob/hosted_store.go:236`.
- `auto_vacuum=INCREMENTAL` & bounded `incremental_vacuum(128)`: `agents-plugin-tool/internal/mcp/session_db_open.go:329-344`, `agents-plugin-tool/internal/mcp/session_db_gc.go#L178-L188` (drain the PRAGMA rows through completion; this driver stops Exec after the first yield).
- Global path-override config key & transfer exclusion: `agents-plugin-wsflow/dashboard-config-manifest.json:321-326` (`dashboard.companion_soul_dir`), `agents-plugin-tool/internal/wsdashboard/extension_host.go:97-102` (`dashboard.extension_sources`), `agents-plugin-tool/internal/wsconfigservice/transfer_portability.go:206-210`.
- Safe Windows SQLite URI encoding: `agents-plugin-tool/internal/wssqlite/uri.go:12-18`.


- **Current adapter blob transport (existing behavior, not a new contract)**: `blob/prepare` returns a staging-file path and size ceiling; `blob/commit` validates the completed file, and `blob/fetch` accepts only `ext_ref` / `purpose` and returns `blob_id`. These wire types have no offset, length, or chunk fields (`agents-plugin-tool/internal/wsext/protocol.go#L436-L479`); supervisor fetch submits the whole-object request (`agents-plugin-tool/internal/wsext/supervisor.go#L603-L607`). Existing filesystem staging can be written incrementally, but is not an adapter bounded-range RPC.
- **Current blob and frame ceilings**: the default Type-5 blob ceiling is 25 MiB (`agents-plugin-tool/internal/wsext/blobs.go#L25-L26`, `#L96-L98`); prepare lowers it for a smaller positive adapter attachment limit and rejects an excessive size hint (`#L195-L208`), and commit rejects an oversized staged file (`#L298-L303`). Independently, ws-ext/v1 JSON-RPC frames default to 4 MiB (`agents-plugin-tool/internal/wsext/protocol.go#L14-L14`), enforced on outbound payloads (`agents-plugin-tool/internal/wsext/transport.go#L253-L256`) and inbound NDJSON lines (`#L360-L369`). This is a complete encoded-frame ceiling, not a 4 MiB attachment allowance. Positive adapter `max_text_bytes`, `max_attachments_per_msg`, and `max_attachment_bytes` further constrain sends (`agents-plugin-tool/internal/wschat/capabilities.go#L45-L48`, `#L79-L88`). None of these current limits changes the approved no-arbitrary-cap archive requirement.
- **Current HTTP blob download**: the dashboard resolves a completed blob then streams its file; `serveExtensionBlobContent` writes HTTP 200 and copies the whole file with `io.Copy`, with HEAD suppressing the body. It does not implement HTTP Range/206 handling (`agents-plugin-tool/internal/wsdashboard/ext_chat_routes.go#L70-L92`, `agents-plugin-tool/internal/wsdashboard/extension_routes.go#L1038-L1057`). Archive storage chunking alone therefore does not establish adapter chunk/range transfer or resumable HTTP downloads.

## Prior Decisions

- 261221-feat-ext-mail-protocol-triage-html-coauthor-and-demo (2026-12-21, Decisions): "Return both `unread_count` and `total_count` per folder (plus local `mail_drafts` count for the `drafts` folder role)" — bearing: supports
- d23d1dee66d3 (2026-12-01, commit): "Keep ext-cache.sqlite as a sibling single-connection EXCLUSIVE WAL+FTS5 store with meta.schema_version=1" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 spans storage, ingestion, search, dashboard, manifest, locales and compatibility documentation |
| scope.surface | cross-module | Archive ingestion, federated search and additive dashboard HTTP endpoints |
| scope.new_public_symbol | yes | MailArchiveTrimRequest and MailArchiveTrimResult in contract sketch |
| scope.new_type_contract | yes | Trim types, archive schema and dashboard.ext_mail_archive_db_path |
| scope.test_surface | unknown | Unit and integration coverage required; exact new versus existing test files unspecified |
| complexity.reuse_points | confirmed | wssqlite.FileURI, execjob chunked storage and metadata-only queries, session incremental vacuum |
| complexity.side_effect_risk | high | Trim deletes retained messages and chunks; ingestion spans separate databases |
| risk.correctness | high | Archive durability, deduplication, resumable cursors and search ordering require coordinated invariants |
| risk.fit | moderate | Archive ownership must integrate with downstream sanitizer and draft services while preserving Chat |
| risk.test | high | Large archive RSS, file-size reduction, restart recovery and Windows permission parity need empirical coverage |
| risk.security_or_contract | high | Folder authorization, blob access, private drafts and path adoption cross trust boundaries |

## Phases

### Phase 1: Dedicated Mail Archive SQLite Store, Copy-on-Upsert Retention, Chunked BLOBs, Federated Search, Resumable Backfill, User Trim & Path Config

1. Implement the dedicated Mail Archive store package (e.g., `agents-plugin-tool/internal/wsmailarchive/` or `agents-plugin-tool/internal/wschat/mail_archive_*.go`) with the schema, PRAGMAs (`auto_vacuum=INCREMENTAL`, `WAL`, `journal_size_limit`, bounded `cache_size`, `wssqlite.FileURI`, `makePrivate`), FTS5 triggers, 128 KiB chunked SHA-256 deduplicated BLOB writer/streamer, `mail_drafts` storage primitives, and `mail_backfill_state`.
2. Implement the confirmed (5488)/(5494) capability and staging methods with scoped tokens, incremental file-to-128KiB-chunk ingest, authoritative commit length/hash verification, atomic publication and restart cleanup; keep frames metadata-only and cursor-blocking legacy oversize failures explicit. Wire copy-on-upsert into the `wsext`/`wschat` mail ingestion path so every synced mail record and its payload-embedded regular attachments (ignoring external large-file links) archive idempotently; mark server tombstones and `replace_snapshot` absences as `server_state='deleted_on_server'` without deleting archive rows or clearing FTS5 text, and ensure `DeletePluginData` leaves `mail-archive.sqlite` untouched.
3. Implement Go-level federated search combining `ext-cache.sqlite` + `mail-archive.sqlite` on the canonical `(sort_key, ext_msg_id, plugin_id, workspace_ext_id, conversation_ext_id)` tuple, enforcing fail-closed `agent_read_opt_in` pre-filtering from `chat_conversation_host_prefs` for all AI agent queries.
4. Implement the explicit user-trim engine (including `dry_run`, attachments-over-bytes-only mode, batched `LIMIT` deletes, orphan BLOB GC, and bounded `incremental_vacuum(128)` loop), archive stats endpoint, chunked attachment streaming endpoint, and throttled resumable `history/fetch` background backfill runner with pause/resume/status endpoints.
5. Register `dashboard.ext_mail_archive_db_path` across `agents-plugin-wsflow/dashboard-config-manifest.json`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-catalog.json`, all `agents-plugin-tool/internal/wsi18n/tables/*.json` locales, `agents-plugin-tool/internal/wsconfigservice/transfer_portability.go`, and `wsdashboard` startup wiring (restart-apply + safe adopt/init without auto-copying), then regenerate assets via `agents-plugin-tool/scripts/generate-package-assets.py`.
6. Record the source-backed T0/T1 compatibility verdict as Row 64 in `ai-docs/manuals/release-compatibility.md`.

**Verification**:
- Unit and integration tests covering: copy-on-upsert retention across server tombstones, `replace_snapshot` sweeps, and `DeletePluginData` uninstall; 128 KiB chunked SHA-256 deduplication and >25 MiB streaming write/read with bounded heap allocation; external large-file link non-download; FTS5 search + Go-level federated merge + fail-closed `agent_read_opt_in` denial for non-opted-in folders; `dry_run` and real trim (date/folder/deleted-on-server/attachments-over-bytes) with `incremental_vacuum` file-size reduction; resumable backfill restart recovery and pause/resume; `dashboard.ext_mail_archive_db_path` adoption, fresh creation, corrupt-target refusal, Windows path/URI handling, transfer exclusion, and config/i18n/generated-asset drift tests.
- `performance.md` measurement verification: measure startup duration/read volume, hot-list file-ops-per-action (confirming zero chunk BLOB reads on list/search), and peak/steady RSS against a representative large cold archive fixture (thousands of messages + chunked attachments) and record empirical metrics in `### Result`.
- Static & parity guards: `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`, `agents-plugin-tool/internal/wsconfig*`, `agents-plugin-tool/internal/wsext`, `agents-plugin-tool/internal/wschat`, `agents-plugin-tool/internal/wsdashboard` targeted Go test suites green.

- Host-neutral verification command context: use working directory `agents-plugin-tool/`. Run `go test ./internal/wstestutil -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$'` and targeted `go test ./internal/wsext ./internal/wschat ./internal/wsconfig ./internal/wsconfigservice`. Select dashboard regression names after implementation, then run `go test ./internal/wsdashboard -run <targeted-pattern>`. Run `scripts/generate-package-assets.py` with the available Python 3 interpreter and record interpreter and selections in Result.

- Contract regression verification: inject crashes before/after archive commit and cursor save; verify replay without gaps, checkpoint refusal and clean single-file adoption, cross-account/hash-only blob denial, and shared message/draft GC ownership.

- Negotiated transfer verification: ingest >25 MiB regular payloads with unknown upfront length/hash while each metadata-only RPC frame stays under 4 MiB; measure bounded heap, test mismatch/partial-write/crash cleanup and scoped-token denial, and exercise new/old host-adapter combinations with explicit oversize failure and no cursor advance. Chat shared-blob limits remain unchanged.

### Result (8aeeb19748) - 2026-12-21

The archive stores mail, FTS5 text, unsent drafts, resumable backfill progress and deduplicated 128 KiB attachment chunks in one owner-private SQLite database. Server tombstones, snapshot omissions and extension removal retain local copies. Explicit trim preserves draft references. Search merges live and archived mail with per-folder opt-in for agents. A negotiated staging file keeps attachment bytes out of RPC frames. External links remain metadata.

The dashboard exposes local statistics, download, trim and backfill controls. The global `dashboard.ext_mail_archive_db_path` applies at restart, stays out of portable transfers and has a catalog entry in all 11 locales. Relocation requires quiescence, a verified WAL checkpoint and a successful close. An invalid archive leaves Chat running and blocks incomplete mail ingestion. Compatibility Row 64 records T0/T1 downgrade behavior. Mail received by older hosts requires replay. The first shipped archive schema requires the folder-role index. Intermediate development files missing that index fail validation.

Review repairs invalidate stale backfill pages on pause/resume and commit pending send receipts alongside the shared message. Retrying a send after a server tombstone now archives the retained body and attachments directly in the deleted state without repeating the remote send. Regression cases cover an explicit tombstone, a snapshot omission and a missing folder. Startup pages 256 projection identities and reads bodies only for repairs. Unchanged folder roles take two index probes. Changes update at most 500 rows per statement in one transaction. Unchanged indexed text skips FTS updates.

#### macOS verification

macOS arm64, new connection with a warm OS page cache. The archive contained 2,101 messages and 22 blobs in a 46,833,664 B file. Empty and large reopens took 1.046 and 1.156 ms. First list (100) and search (50) took 7.933 and 3.826 ms, hot runs 6.335–6.699 and 3.482–3.612 ms. Reopen, list and search each recorded 0 physical read/write bytes. macOS lacks operation counts. List and search passed with the chunk table hidden. Streaming 29,364,227 B with unknown size and digest matched SHA-256 and added 198,808 B on write and 3,319,688 B on read at sampled heap peaks. Sampled run peak RSS reached 66,519,040 B. Post-GC RSS was 64,012,288 B after write, 66,519,040 B after read, 41,222,144 B after hot queries and 52,838,400 B after trim. Trimming 1,501 messages freed 16 blobs and vacuumed 10,054 pages, shrinking the main file to 5,603,328 B. Reopening and registering Chat after 2,100 projected messages (35,307,300 B payloads) took 78.168 ms and allocated 5,243,536 B with a net heap increase of 826,832 B.

Commands ran in `agents-plugin-tool/` unless stated. Pass counts include subtests. The two platform skips cover Windows/Linux process cleanup and Linux watch budgets. The race run repeated the process cleanup skip. The archive race and timing inputs stayed unchanged through the last send repair, as confirmed by `go list -deps -test -tags timing ./internal/wsmailarchive`. The final fixture change only compiles on Windows. Final local checks had zero failures and zero warnings.

```text
go test -json -count=1 ./internal/wsmailarchive ./internal/wsext ./internal/wschat ./internal/wsconfig ./internal/wsconfigservice ./internal/wsi18n — 1,192 pass (74, 95, 246, 577, 147, 53), 2 platform skips (wsext/supervisor_test.go:1111, wsconfig/ram_snapshot_test.go:493)
go test -json -count=1 ./internal/wsdashboard -run 'ExtMail|MailArchive|ExtChat|ExtensionChat|ConfigTransfer|DashboardSettings|SettingsDescriptions' — 121 pass
go test -json -count=1 ./internal/wstestutil -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' — 2 pass
go test -json -count=1 ./internal/mcp ./internal/wspackage -run 'Settings|Manifest|ConfigTransfer|ExtChat' — 197 pass (196 + 1)
go test -json -count=1 -race ./internal/wsext — 95 pass, same wsext skip
go test -json -count=1 -race ./internal/wschat — 246 pass
go test -json -count=1 -race ./internal/wsmailarchive — 74 pass
go test -json -count=1 -race ./internal/wsdashboard -run 'ExtMail|MailArchive|ExtChatAPIGates|ExtensionChat|DaemonChatRegistrationAndInstalledSnapshotSafety' — 40 pass
go test -count=1 -tags timing -v ./internal/wsmailarchive -run '^TestMailArchiveColdHistory$' — 1 pass
go test -count=1 -tags timing -v ./internal/wschat -run '^TestRegisterWithMailArchiveStartupAfterBackfillHistory$' — 1 pass
go vet ./internal/wsmailarchive ./internal/wsext ./internal/wschat ./internal/wsconfig ./internal/wsconfigservice ./internal/wsi18n ./internal/wsdashboard ./internal/mcp && go vet -tags timing ./internal/wsmailarchive ./internal/wschat — clean
outdir=$(mktemp -d)
GOOS=windows GOARCH=amd64 go test -c -o "$outdir/" ./internal/wsmailarchive ./internal/wsext ./internal/wschat ./internal/wsconfig ./internal/wsconfigservice ./internal/wsi18n ./internal/wsdashboard ./internal/mcp
GOOS=windows GOARCH=amd64 go test -c -tags timing -o "$outdir/mail-timing.exe" ./internal/wsmailarchive
GOOS=windows GOARCH=amd64 go test -c -tags timing -o "$outdir/chat-timing.exe" ./internal/wschat — 10/10 built
```

From the root, Python 3.15.2 ran `python3 agents-plugin-tool/scripts/generate-package-assets.py` and its `--check` mode. Both passed, as did `git diff --check`. After the Windows fixture change, 74 archive tests and both static guards passed again and the regular and timing-tagged Windows archive binaries rebuilt successfully.

#### Native Windows verification

The first run on `955a1a9ad1` found a test fixture passing a zero-byte file created by `makePrivate` to `Open`, which correctly rejects existing empty files. `8aeeb19748` separates the fresh-open fixture from the permission helper checks, retaining every main file, WAL and journal assertion. The initial isolated checkout also lacked generated inventory, and the configuration selector missed the transfer classifier tests. The rerun regenerated assets and included `TransferClassification`.

The lead verified `8aeeb19748` on Windows 11 (build 26300, Go 1.26.2 windows/amd64, Python 3.12.10). Asset generation and `--check` passed from the isolated source root. All eight Go commands exited 0 with zero failures and zero warnings. Counts below are top-level passes/subtest passes. Two extension tests require POSIX shell shims. The dashboard drawer asset test requires a frontend build that was absent in the isolated archive. The owner-only DACL and special-character path tests passed in 0.03 s and 0.02 s.

```text
go test -count=1 -v ./internal/wsmailarchive — 69/7
go test -count=1 -v ./internal/wsmailarchive -run '^(TestStorePrivateWindowsOwnerOnlyDACL|TestOpenWindowsSpecialPathAdoption)$' — 2/0
go test -count=1 -tags timing -v ./internal/wsmailarchive -run '^TestMailArchiveColdHistory$' — 1/0
go test -count=1 -tags timing -v ./internal/wschat -run '^TestRegisterWithMailArchiveStartupAfterBackfillHistory$' — 1/0
go test -count=1 -v ./internal/wsext ./internal/wschat — 179/161, 2 skipped
go test -count=1 -v ./internal/wsdashboard -run 'ExtMail|MailArchive|ExtChat|ExtensionChat|ConfigTransfer|DashboardSettings|SettingsDescriptions' — 37/83, 1 skipped
go test -count=1 -v ./internal/wstestutil -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' — 2/0
go test -count=1 -v ./internal/wsconfigservice ./internal/mcp -run 'ShippedDashboardManifests|DashboardSettings|ConfigTransfer|SettingsDescriptions|DashboardAdapterReadLimits|TransferPortability|TransferClassification' — 20/24
```

Windows process I/O counters include cached transfers. Cold means a reopened connection with the OS page cache warm. The same 2,101-message archive contained 22 blobs in one 46,833,664 B file. List and search also worked with the chunk table hidden.

| Action | Time (ms) | Read bytes | Read / write / other operations |
|---|---:|---:|---:|
| Fresh open | 15.402 | 131,088 | 48 / 103 / 108 |
| Reopen empty | 4.809 | 53,448 | 15 / 0 / 75 |
| Reopen large | 5.299 | 53,448 | 15 / 0 / 71 |
| First list of 100 | 27.570 | 4,505,600 | 1,100 / 0 / 0 |
| First search with 50 hits | 6.942 | 90,112 | 22 / 0 / 0 |
| Hot list, three runs | 23.330–30.578 | 0 | 0 / 0 / 0 |
| Hot search, three runs | 6.190–10.430 | 0 | 0 / 0 / 0 |

The unknown-size 29,364,227 B attachment matched SHA-256. Write/read times were 1,051.715/356.834 ms with sampled peak heap increases of 821,000/3,323,624 B, both under 16 MiB. Sampled peak RSS reached 92,061,696 B. Post-GC working sets were 88,993,792 B after writing, 92,020,736 B after reading, 69,304,320 B after hot queries and 70,856,704 B after trim. Trimming 1,501 messages freed 16 blobs (37,317,635 B), vacuumed 10,054 pages and shrank the main file to 5,603,328 B in 394.783 ms. Reopening and registering Chat after 2,100 messages (35,307,300 B of payloads) took 415.3434 ms, allocated 5,644,928 B and added 499,864 B of live heap.

#### Review and follow-up

Full review started at `83a2cff0ad` and checked repairs at `6a52d8e1f0`. All four independent large lenses cleared `955a1a9ad1` after the send repair and `a5972550a1..8aeeb19748` after the Windows fixture correction. One non-blocking test coverage item remains at `internal/wschat/mail_send_test.go:378`. Add a retry case where server deletion already created an empty archive placeholder before the retained payload is replayed. Review found no production defect in that branch. The v3 mockup is a downstream reference. Live corporate antivirus acceptance remains a post-merge canary.
