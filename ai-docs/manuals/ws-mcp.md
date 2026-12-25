---
summary: MCP operational runbook, launcher environment, release and verification steps
---

# ws MCP Operations Runbook

Operational runbook for the host-neutral `ws-mcp` runtime used by the `ws`
plugin package.

This file is not the MCP tool contract or current tool inventory. That contract
is the test suite under `agents-plugin-tool/internal/`, and the implementation
coupling is the code itself:

- MCP dispatch, schemas, and tool allowlist: `agents-plugin-tool/internal/mcp/`
- plugin launcher and release packaging: `agents-plugin-tool/internal/wsrsrc/`
  and each package's `runtime.json`

For live tool schemas and current inventory, ask the runtime: use MCP
`tools/list` (narrowed to Tier 0 when `mcp.code_mode` is enabled), `ws/doc`
for full catalog discovery, `ws/runtime.read`, `ws-mcp runtime capabilities`,
or the TypeScript schema/metadata source-of-truth under
`agents-plugin-tool/internal/mcp/toolsot/*.d.ts` (compiled by
`agents-plugin-tool/cmd/ws-toolgen` into
`agents-plugin-tool/internal/mcp/tools_generated.go` and indexed in
`agents-plugin-tool/internal/mcp/tool_catalog.go:13`, with session-key
postprocessing in `agents-plugin-tool/internal/mcp/server_schemas.go:12`).

`@dev_only` hides a tool from schema discovery in release binaries; empty, `dev`,
and versions containing `-dev` retain it. Backend dispatch stays available. Never-released tools may freely iterate their
schemas until graduation removes the annotation; shared stores still follow T0–T4. `exec.locked` has graduated from `@dev_only` and is now GA: release binaries list it and standard T0–T4 compatibility governance applies (see `ai-docs/manuals/release-compatibility.md`).

`git.search` is hidden unless explicitly allowlisted. Filesystem partial-scan
notices recommend it only when the current session can call it.

## Tool Output Convention

An MCP tool's output is read by an LLM before it is read by anything else, so a
new tool's default response is compact, readable text. Return JSON only when a
caller needs stable machine parsing, protocol metadata, or a
compatibility-preserving shape, and put it behind an explicit opt-in (a
`format: "json"` argument) rather than making it the default. Nothing enforces
this - `toolTextResponse` and `toolJSONResponse` are equally available at every
dispatch site in `agents-plugin-tool/internal/mcp/server_dispatch.go:39` - so it has to be
applied when the tool is written.

## Hidden Call Summaries

Every tool accepts optional top-level `summary`, `toolSummary`, or
`tool_summary` metadata without advertising those fields in its schema. The
precheck harvests the first nonblank string in that order and strips all
undeclared aliases before argument validation, including inner calls through
`call`. A tool-declared property with one of those names remains its own input.
Descriptions reach the rows through harness-stream previews, not per-call
debug logging. Previews use the same key list and prefer the description in
running and completed tool rows; the Claude hook places these keys before
ordinary flattened arguments so truncation does not hide them. Existing
masking and display limits still apply. Callers write these values in English
regardless of the conversation's language, matching the English descriptions
in the tool schemas.

This is T0 for existing calls: no summary is required and no store shape
changes. It does not make old binaries accept metadata: their precheck rejects
undeclared arguments, so callers targeting an older server must omit the
optional metadata or retry without it.

## Process Model

One dashboard daemon per cache root hosts the MCP servers and one-shot CLI
handlers. Harnesses run Python adapters, not ws executables:

```bash
python3 <plugin>/bin/ws-mcp-launcher.py serve --stdio --root <repo-root>
```

Stdin/stdout remains newline-delimited JSON-RPC (MCP protocol `2025-03-26`).
The same launcher accepts `version`, `doctor`, `runtime`, `tools`, `call`,
`config`, `path`, `git`, `tickets`, `mailbox`, and `credential` commands. Only a necessary
`daemon-start`/replacement executes the daemon launch binary—on Windows, verified
staged bytes published to the canonical `<daemon dir>/bin/ws-mcp-dashboard.exe`
(falling back to the own runtime image only when a live differing build owns
that path so Go arbitrates); on macOS, the stable `<daemon dir>/bin/ws-mcp-dashboard`
path when matching; on Linux, its own launch image—and with
`WS_MCP_DAEMON_START_SERVE=1`, a winning `daemon-start` already running from
that target image serves as the daemon in-process instead of spawning a second
process. There are no executable version/capability probes or direct server/CLI
fallbacks: direct `ws-mcp` session/MCP commands (`serve --stdio`, `smoke`,
`tools`, `call`) are retired and rejected without a running daemon, while
non-session process CLI subcommands (`version`, `runtime info|capabilities|fetch`,
`doctor`, `daemon-start`, `dashboard`, `holder`, `lock*`, `mailbox wait`,
`mailbox codex-stop-hook`, `credential`) remain directly callable without a
daemon. Use `python3 <plugin>/bin/ws-mcp-launcher.py` via the daemon `/mcp`
endpoint for all session and tool calls.

`doctor` is a host-independent smoke check. It verifies the repository root,
`ai-docs/`, and `AGENTS.md`; downstream projects should rely on MCP tools for
bundled conventions rather than repository-local source paths.

### Mailbox store

Mailbox state lives in memory, one store per cache root
(`internal/wsmailbox/memstore.go`): every scope's presence and queues, the
reply-id registry, each session's 100-entry history window, and the
armed-wait listening markers. The daemon holds it for its life. A committed
change (a send, a recv, a heartbeat) is one JSONL record appended to the
restore ring `<cache root>/mailbox-ring/` before the call returns, so mail
survives a killed daemon; there is no fsync, so an OS crash may lose the
tail. The ring keeps ten segments of about 1 MiB, each opening with a
snapshot of the whole live state; a rotation reaps idle history windows and
expired reply entries, never live mail. The ring is read only at open; a
torn last record is cut.

The per-scope `mailbox.json` files, `mailbox-replyids.json`, and the
`mailbox-history/` entry files are the layout a previous ws-mcp version
uses. The store imports them at open (then clears their queues, so nothing
is delivered twice) and writes them back at a graceful daemon shutdown, so a
downgrade keeps its mail; the old version's changes are imported at the next
open. `mailbox-listening/` is no longer read or written. Inside the memory store and restore ring (`internal/wsmailbox/history.go`,
`legacy.go`, `history_reap.go`), each session's `mailbox.history` window holds
at most `HistoryCap = 100` entries. That in-memory window is governed
independently by `HistoryRetention = 30 d` (which reaps idle windows on ring
rotation and skips `<cache root>/mailbox-history/<key>/` directories older than
`30 d` during startup `reconcileHistory` import) and by the global `8 MiB`
`historyByteCap` (which, once active-session data is ready, drops inactive
windows oldest-first and then trims active windows down to `10` protected
entries and finally `1`). Keeping an on-disk
`<cache root>/mailbox-history/<key>/` directory past `30 d` under session
retention GC preserves the legacy directory on disk without guaranteeing that
archived bodies remain or reappear in `mailbox.history`.

The daemon holds the ring's lock. The non-session process CLI subcommands
(`ws-mcp mailbox wait` and `ws-mcp mailbox codex-stop-hook`) still read the
ring lock-free, while direct `ws-mcp` session/MCP execution (`serve --stdio`,
`smoke`, `tools`, `call`) is retired and rejected without a running daemon;
run session and tool calls through the Python launcher
(`bin/ws-mcp-launcher.py`) via the daemon `/mcp` endpoint.

### Session key store

Session keys, identities, parts, and playbook/board markers live in one SQLite
database per cache root, `<cache root>/sessions.db` (`internal/mcp/session_db*.go`,
schema version `1` in `session_meta`, `PRAGMA auto_vacuum=INCREMENTAL` set
before table creation, `PRAGMA locking_mode=EXCLUSIVE`, `PRAGMA journal_mode=WAL`,
`PRAGMA synchronous=NORMAL`, `PRAGMA journal_size_limit=64 MiB`).
`cmd/ws-mcp/dashboard_session_records.go` creates an unbound `SessionRecordCaches`
(`newDaemonReaders`) without opening `sessions.db` before locking. Under
`dashboard.lock`, `wsdashboard.StartDaemon` opens and binds the daemon's single
persistent `EXCLUSIVE` handle via `SessionRecordCaches.BindSessions`, shares it
across daemon consumers (`DashboardSessionSource`, `WhiteboardStores`,
`WhiteboardNudges`, `AgentKeyStore`, `LeadMailbox`, `SessionMigrationStores` in
`cmd/ws-mcp/dashboard_runner.go`, `proxyHost`), starts background legacy
import post-`Serve` (`servingListener.first`), and `BeforeUnlock` joins import
and calls `SessionRecordCaches.Close()` before releasing `dashboard.lock`.
Unbound callers (`SessionRecordCaches == nil` or unbound, such as in-process
unit tests) serialize per canonical cache root across 64 mutex shards
(`unboundSessionDBMu`), open `sessions.db` per operation in non-exclusive WAL
mode (`PRAGMA busy_timeout=5000`) without the in-memory identity cache, and
close before returning (standalone `sessionStore` instances retain a per-store
`boardSidecarCache`).

- **Ownership and lock boundaries:** `SessionRecordCaches.BindSessions` and
  `Close` serialize on `sessionMu` and drain `activeDBOps`. Inside `sessionDB`,
  `db.mu` serializes SQLite statements with the in-memory identity cache
  (`db.identity`). Across `sessionStore` instances in-process, `lockSessionKey`
  (64 mutex shards keyed by canonical cache root and key) serializes
  read-modify-write sequences (`claimSession`, `claimKeyWithPolicyParent`,
  `mutateRecordPartsObserved`, `writePlaybookColumnMarker`, `writePolicyParent`,
  `writeBoardExplorerMarker`, `CopyAgenda`, `PublishCloneStores`, `discardAgenda`)
  outside `withSessionDB`/`db.mu`, and board callbacks (`openWhiteboard` /
  `mutateWhiteboard`) run only after `db.mu` and SQLite handles are released.
  `invalidateSidecar` / `invalidateBoardSidecar` bump `sidecarGeneration(key)`
  and evict `boardSidecarCache` without holding cache locks across SQL or
  filesystem work.
- **Schema, indexes, and caches:** `sessions` stores `key`
  (`PRIMARY KEY`), `reply_id`, `parent`, `policy_parent`, `scope`, `root`,
  `last_touched_at`, `identity` (`sessionKeyRecord` JSON at `schema_version: 2`
  holding root, scope, parent, overrides, child note, once-only flags, harness
  resume metadata, and `companion_role`), plus optional blobs `agenda`, `todos`,
  `whiteboard` (legacy snapshot), `sublead`, `playbook`, `board_explorer`, and
  `board_sidecar`. Opening an existing version-1 database runs
  `upgradeSessionSidecarColumn` -> `ensureSessionSidecarColumn` in one
  idempotent transaction (`PRAGMA table_info(sessions)` +
  `ALTER TABLE sessions ADD COLUMN board_sidecar BLOB` when absent), leaving
  `schema_version = 1`, `import_cursor`, and `import_complete` untouched so v1
  openers remain compatible. Secondary indexes cover `sessions_reply(reply_id, key)`,
  `sessions_parent(parent, key)`, `sessions_policy(policy_parent, key)`,
  `sessions_scope(scope)`, `sessions_root(root)`, and
  `sessions_activity(last_touched_at, key)`. On the daemon's bound `EXCLUSIVE`
  handle, `db.identity` caches up to 2048 entries / 4 MiB of raw `identity`
  blobs under `db.mu` (updated on reads, claims, and `partKey` writes;
  invalidated on missing rows or errors). `boardSidecarCache` (on
  `SessionRecordCaches.sidecar` or standalone `sessionStore.boardSidecar`)
  caches up to `256` definitive sidecar classifications (`<= 1024` key+owner
  bytes) fenced by a `4096`-slot atomic `sidecarGeneration(key)` counter and
  invalidated on `claimSession`, `writeParts`, `writeMarker`, `ensureKey`,
  `importSessions`, `gcDelete`, and `Close` (missing publication and transient
  read errors are never cached). `intakeCache` (used only by
  `dashboard.intake` and the live snapshot writer's activity check) holds
  `{root, scope, parent, companionRole}` in memory and re-queries
  `last_touched_at` in `sessions.db` at most every 10 s (`intakeRecheck`), while
  every other keyed call reads through `sessionDB` so revocation takes effect at
  once. Keyed calls refresh `last_touched_at` at most hourly
  (`touchGuardWindow = 1 h`) through a per-root in-memory `lastTouched` map capped
  at `4096` entries (`touchGuardMaxEntries = 4096`, `internal/mcp/session_layout.go`).
  Before inserting a new key at capacity, `trimLastTouchedLocked` sweeps expired
  entries (`>= 1 h`, plus future-skewed entries during `touch`) first and, if
  still at or above `4096`, trims entries down to `3584` (`4096 - 512`,
  `touchGuardEvictChunk = 512`). `pruneSessionRows` removes deleted keys from
  `lastTouched`, and `inspect` and `recordMtime` do not touch.
- **Independent part and marker authority, plus sidecar live proof:**
  `readParts` and `writeParts` selectively read and atomically update only the
  requested `recordPart` columns (`partKey` -> `identity` +
  `parent`/`scope`/`root`, `partAgenda` -> `agenda`, `partTodos` -> `todos`,
  `partWhiteboard` -> `whiteboard`) plus `last_touched_at`; an absent `agenda`
  or `todos` is empty (`NULL`). The four mutable marker columns
  (`policy_parent`, `sublead`, `playbook`, `board_explorer`) sit outside
  `recordParts` (`writeParts` never modifies them) and are read/written
  independently via `readMarker` / `writeMarker` without modifying `identity` or
  `last_touched_at`. `board_sidecar` likewise sits outside `recordParts` and is
  immutable/write-once: `AgentKeyStore.MintBoardSidecarChild` issues the
  executor key via `claimSession`, which atomically inserts the row (`roleLead`,
  `parent == policy_parent == sidecarOwner`, empty `companion_role`) and writes
  `boardSidecarMarker{ChildKey, BoardKey}` into `board_sidecar` in one SQLite
  transaction before publication. `readBoardSidecarColumn` (`SELECT
  board_sidecar, board_sidecar IS NULL`) and `lookupBoardSidecar` /
  `lookupBoardSidecarDB` treat `NULL` as unmarked while treating both valid and
  malformed bytes (plus read errors and listing-time vanished rows) as
  `marked=true` without caching absence, hiding executor subtrees in
  `session.children` and `boardDiscoveryFor`. Admission (`boundBoardSidecar`,
  `boardSidecarFor`) and recovery (`recoverBoardExecutorKey`,
  `validBoardExecutorParent`) never rely on caches alone: `boardSidecarProof` /
  `boardSidecarProofIn` reads fresh `identity`, `policy_parent`, and
  `board_sidecar` (`IS NULL`) for both child and board from `sessions.db`
  (returning `boardSidecarProofMissing`, `boardSidecarProofInvalid`, or
  `boardSidecarProofValid`), and callers pair that SQL proof outside `db.mu`
  with independent live proof via `boardSidecarLead` (live open, non-child,
  non-retired, non-incomplete-clone lead record with `BoardSidecarEnabled`),
  `validBoardExecutorLive` (`lead.BoardSidecarKey == child`, matching `Root`,
  parent `ReplyID`), `boardSidecarFor`, and `boardSidecarCaller` (open child
  record and authenticated read-only worker MCP connection). Missing durable
  credentials return `wsagent.ErrBoardSidecarUnavailable` so replacement runs
  only through the unavailable-child path without restoring missing keys.

Active whiteboards live in the daemon cache at
`<cache root>/dashboard/whiteboards/<reply-id>/.board.sqlite` (SQLite-only
active storage holding board state and snapshotted `mockup_bundles`; authoring
mockup files remain under `ai-docs/assets/mockups/`). Opening or mutating a
board creates no repository `ai-docs/whiteboards/` directory and registers no
`<git-common-dir>/info/exclude` entry.

On a cold open, when `<cache root>/dashboard/whiteboards/<reply-id>/` is absent
and legacy `<root>/ai-docs/whiteboards/<reply-id>/` exists, the daemon performs
a non-destructive, copy-once lazy migration: it copies legacy files read-only
(WAL-safe) into a dot-prefixed staging directory under
`<cache root>/dashboard/whiteboards/`, verifies and checkpoints only the staged
copy, fsyncs it, and atomically renames it into place. It never deletes or
modifies legacy repository files, writes a legacy sentinel, or re-migrates once
the cache board exists; leftover legacy copies cannot resurrect retired
sessions.

The daemon's first board open schedules one cache-root artifact sweep of
`<cache root>/dashboard/whiteboards/` (liveness comes from `sessions.db` via
`listLiveReplyIDsInCache` / `liveReplyIDsInCache`, failing closed `(nil, false)`
while legacy import is incomplete; aged backups, retired boards, and stale
migration staging directories) and one per-project legacy retirement sweep on
existing `<root>/ai-docs/whiteboards/` directories (retired
index/stamp/Mermaid/embed files and aged retired legacy boards). It uses no
recovery marker. The first board open (queries and dashboard reads included)
converts an imported pre-0.50 `sessions.whiteboard` snapshot only when neither
cache nor legacy board exists; new writes never update `sessions.whiteboard`,
and key expiry does not delete active board databases.

- **Pre-`Serve` no scan and cursored post-`Serve` legacy import:**
  `openSessionDB` inspects `sqlite_master` read-only first (refusing newer
  `schema_version > 1` without modifying the file). On initial DB creation,
  `legacyDirsExist` only `Stat`s `<cache root>/sessions` and
  `<cache root>/keys` (zero directory scans before `/health`/`Serve`),
  committing `import_complete = 1` immediately when neither exists and
  `import_complete = 0` otherwise. Post-`Serve`, `sessionKeyLifecycle` runs
  resumable `ImportSessions` (`importMu`): lists path-safe keys from
  `<cache root>/sessions/` and `<cache root>/keys/` in sorted lexicographic
  order, skips keys `<= import_cursor`, loads legacy files outside SQL
  transactions in `64`-key batches (`sessionImportBatchSize = 64`) using
  split-over-legacy precedence (`sessions/<key>/key.json` + split parts and
  markers including optional `board-sidecar.json`, falling back to
  `keys/<key>.json`'s `whiteboard` field when split `whiteboard.json` is
  absent, else `keys/<key>.json`; `last_touched_at` from `key.json` mtime, else
  `keyDir` mtime, else `<key>.json` mtime), inserts via `INSERT OR IGNORE`
  (importing `board_sidecar` only when inserting a new row and calling
  `invalidateSidecar` on insert, never overlaying legacy markers onto existing
  `sessions.db` rows), advances `import_cursor` per batch transaction with
  `runtime.Gosched()` yield and context-cancel stop/resume (exponential backoff
  100 ms..30 s on transient error), and commits `import_complete = 1` on the
  final batch before calling `WhiteboardNudges.RefreshSessions()`. Batch import
  skips invalid or future-schema legacy identities so migration finishes without
  granting authority, whereas on-demand lookups surface unreadable/future-schema
  records.
- **Incomplete-import fallback and authority after completion.** While
  `!import_complete`, on-demand per-key read-through (`ensureKey` on DB miss
  before reads, writes, markers, `readBoardSidecarColumn`, `boardSidecarProofIn`,
  or `touch`) imports that key through `INSERT OR IGNORE` (again importing
  `board-sidecar.json` only with a newly inserted row) so legacy files never
  overwrite `0.56+` rows. `claimKey` and `claimSession` check `legacyKeyExists`
  (`Lstat`) to avoid colliding with unimported legacy keys, `listKeys` unions
  `sessions.db` with `legacyKeys`, `keysForReply` (`DashboardSessionSource.keysFor`,
  `AgentKeyStore.LeadSession`) queries indexed `reply_id` first and falls back to
  `legacyKeys` + `ensureKey` on miss, and `session.children` merges
  `sessions.db` (`childrenOf`) with `legacyChildren`. While import is
  incomplete, `listLiveReplyIDsInCache` and `liveReplyIDsInCache` report unknown
  (`(nil, false)`), and `SessionRecordCaches.PruneSessions` skips the entire
  retention cleanup. `WhiteboardNudges` (`internal/mcp/whiteboard_nudges.go`,
  `whiteboard_nudges_records.go`) binds `SetSessionRoster(d.InitialRefreshDone(),
  d.index.memberIDs)` in `wsdashboard.StartDaemon`, waits asynchronously for
  `InitialRefreshDone()` before its first discovery scan, queries `sessions
  INDEXED BY sessions_reply` in batches of `128` registered plus pending-poke
  reply IDs (`nudgeRosterReplyBatchSize = 128`) with strict retained `identity`
  JSON validation (`parseLeadNudgeIdentity` / `parseSessionIdentity`, caching
  validated identities in `n.known`) and duplicate-`reply_id` suppression, and
  triggers a one-shot refresh once `import_complete = 1` commits. Once
  `import_complete = 1` commits, `ensureKey` returns immediately and
  `sessions.db` is the sole authority with zero legacy filesystem reads or scans.
- **Preserved legacy files and direct SQLite lineage.** No operation ever
  writes, mutates, or deletes `<cache root>/sessions/<key>/*` or
  `<cache root>/keys/<key>.json`, keeping legacy files untouched on disk.
  `session.children`, `isAncestor`, and `walkLineage` query `sessions.db`
  directly.
- **SQL Move/Clone staging and rollback (`internal/mcp/session_migration_stores.go`,
  `session_migration_clone.go`, `internal/wsagent/session_migration_clone.go`).**
  `cmd/ws-mcp/dashboard_runner.go` wires `SessionMigrationStores` with the
  daemon's shared `SessionRecordCaches`, `WhiteboardStores`, and `LeadMailbox`.
  For Move, `CopyAgenda` reads `srcKey`'s `partAgenda` from `sessions.db` under
  `lockSessionKey(d, srcKey)` via `loadRecordWithBoard` (missing source keys and
  empty agendas are no-ops; `todos`, `identity`, and `whiteboard` are never
  copied) and updates `dstKey`'s `agenda` via `mutateRecord`, keeping
  `SessionRecordCaches` and primed compaction summaries coherent. For Clone,
  when `wsagent.CloneStageFromContext(ctx)` is active, `CopyAgenda`,
  `CopyWhiteboard`, and `CopyAttachments` write private staged blobs
  (`"agenda"`, `"board"`, `"attachment/<name>"`) into `CloneStage` without
  mutating destination SQL or final paths. `PublishCloneStores` checks directory
  preconditions and absent `inbox`/`board` paths (`requireAbsentClonePath`),
  holds `lockSessionKey(d, dst.WSKey)` across a cache-bypassed SQL read
  (`loadCloneDestinationLocked` -> `removeIdentityLocked` + `readParts(key,
  partKey|partAgenda, nil)`), validates fresh ownership (`Root == dst.Root`,
  `roleLead`, empty `Parent` and `CompanionRole`, empty `Agenda`), and runs
  `stage.Install` under that key lock—writing staged `agenda` via
  `writeAgendaLocked` (`writeParts` + `cacheCompactionSummary`, without
  re-entering `lockSessionKey`), loading staged `board` via
  `wswhiteboard.LoadNewBoardDB`, and hard-linking attachments. On Move rollback,
  `DiscardDestination` evicts/removes `dst`'s board directory, removes `dst`'s
  attachments directory, and clears only `dst`'s SQL `agenda` (`discardAgenda`
  -> `writeAgendaLocked(..., nil)` when non-empty), preserving source state and
  destination identity/`todos`. On Clone abort (`wsagent.Runner.abortClone`),
  `s.discard()` discards the private stage only before `s.markPublishing()`;
  once publication begins (`s.publishing`), `PublishCloneStores` leaves final
  paths intact on error and `abortClone` defers recovery
  (`deferMigrationRecovery`) instead of running Move's destructive rollback.
- **Session retention GC (`sessions.db`, local `do-state.db`, `mailbox-history/`).**
  Retention cleanup runs asynchronously inside `cacheGCLoop`
  (`internal/wsdashboard/cache_gc.go`, `session_gc.go`, `session_child_gc.go`,
  `session_child_policy.go`, `session_child_reap.go`, `session_archive_expiry.go`,
  `session_archive_child_expiry.go`, `session_archive_child_expiry_proof.go`,
  `session_archive_child_expiry_run.go`, `session_archive_child_expiry_retry.go`,
  `agent_sessions.go`, `meta_routes.go`,
  `session_archive_recovery.go`, `session_archive_hot.go`,
  `internal/mcp/session_db_gc.go`, `session_gc.go`, `session_gc_side.go`,
  `internal/wsdostate/session_gc.go`, `session_gc_stat_other.go`,
  `session_gc_stat_windows.go`, `internal/wsmeta/session_gc.go`,
  `session_archive_expiry.go`, `internal/wsinbox/inbox_empty.go`,
  `internal/wsagent/support.go`, `runner_child_gc.go`, `runner_closed_cache.go`,
  `agent_admission.go`, `runner.go`, `cmd/ws-mcp/dashboard.go`,
  `cmd/ws-mcp/dashboard_archive.go`), starting after `45 s`
  (`cacheGCStartDelay`) and repeating every `6 h` (`cacheGCInterval`, or
  `WS_CACHE_GC_INTERVAL` floored at `1 m`, disabled when `WS_CACHE_GC=off`).
  When `onSessionGC` is set, `PruneRegistrationsFor` coalesces startup prune
  hints and returns without scanning so the first owned `dashboardTouch`
  triggers no cohort scan. Launcher reconnection through `dashboardReconnect`
  remains independent existing behavior. Hourly `pruneSessionsTick` skips
  non-lead hosted workers in `pruneRegistrationsInMeta` before reading
  registration files, leaving child proof checks and directory cleanup to
  `cacheGCLoop`.
  - **Fail-closed startup, hydration, and uncertainty gates.** Both
    `wsdashboard.runSessionGC` and `mcp.PruneSessions` skip all deletions until
    `d.InitialRefreshDone()` closes, `d.index` is loaded with zero `readErrors`
    and certain registration reads (`!registeredUncertain`), `d.meta != nil`,
    `d.archive` is enabled with `d.archive.rt != nil`,
    `ArchiveMigrationState.Complete` is persisted, the current boot's archive
    intent recovery and hot-listing reconciliation have completed
    (`d.archive.reconciled`, distinct from persisted migration because
    `InitialRefreshDone()` closes before `archive.start`),
    `WaitArchiveReady` has completed (`Runner.WaitStartupLoaded` and
    `cronHost.waitReady`), and `sessions.db` has committed
    `import_complete = 1`. Readiness is re-checked at the start and end of each
    `SessionGCCheck` policy batch. Under one `d.index.mu` lock, `runSessionGC`
    snapshots `readErrors` together with each candidate's `entry.session` and
    `entry.pendingHydration` (`pending[id]`), vetoing entries still awaiting
    deferred hydration so unhydrated registration-only entries cannot pass with
    zero ask/ack counts. Registered lookup uses `sort.Search` over the
    `ReadDir`-ordered `registered` slice (no pass-wide census map), and
    support membership uses candidate-scoped `ArchiveSupportMembership` backed by
    incremental `supportRefs` (failing closed if unknown). Definite vetoes
    short-circuit before `wsmeta.Store.SessionGCRecords`, which reads up to
    `64` survivor IDs from `agent_records`, `agent_record_deltas` (without
    `agent_holder_cursors`), and `durable_agent_records` in three queries under
    one shared metadata lock (`Store.read`), then decodes and merges after
    releasing the lock. Durable and common-record vetoes run before probing
    `ReadRegistrationFresh` on disk. Any candidate with unread mail
    (`UnreadMail > 0`), `Alive`, `Holding`, open asks/acks, pending reports,
    active runner/exec/cron state, `HostPID != 0` or `HolderID != ""`,
    unparseable non-empty timestamps in registration, runtime, or merged common
    records, unknown harnesses, or `conflict`/`missing` catalog status is
    preserved. `runSessionGC` also checks `childKVGroupBlocked` and
    `ExpiryMarked` (`childKVGroupMarkedAllowed`) so no `sessions.db` key in a
    closed lead group is deleted unless the whole group satisfies the shared
    child proof (or post-quarantine proof under a surviving claim, leaving
    catalog/marks for coordinated expiry release).
  - **Retention classes, clock parity, and closed-worker proof (`dashboard.session_retention_days`, `180 d` default).**
    Candidates selected by `last_touched_at < now - retention` expire only when
    every valid timestamp (`last_touched_at`, catalog `ExpiryBasisAt`/`PromotedAt`,
    runtime `EndedAt`/`LastActiveAt`/`CreatedAt`, registration timestamps/`LastSeen`,
    record `CreatedAt`/`LastActiveAt`/`ClosedAt`/`HandedOffAt`) precedes
    `now - retention` (equivalent to `max(...) < cutoff`). Permanently retained
    records include active, parked, stopped, and non-deleted archived hosted
    leads, `durable_agent_records`, support owners
    (`wsagent.Support.ArchiveSupportMembership`), `CompanionRole != ""` /
    `MiniOwnerReplyID` / `MiniReplyID` sessions, `retainsPiHistory(harness)`
    sessions, duplicate `reply_id` rows, and every ancestor (`parent` or
    `policy_parent`) of any retained or live descendant. Only three classes
    expire, namely `retired_lead` (explicitly deleted hosted lead), `ended_cli`
    (ended standalone CLI session, including catalog/registry/runtime-absent
    parentless lead keys when all sources are healthy), and `closed_subagent`
    (closed non-lead worker or subagent). Startup `reconcileOne` always
    preserves verified hot `closed_subagent` catalog rows with zero
    `sessions.db` lookups under `a.mu`, deferring expiry checks and proof
    release to `pruneClosedChildren` in `runSessionGC`. `pruneClosedChildren`
    advances an ephemeral `childGC` cursor over `64` hot catalog rows per
    serialized `cacheGCLoop` pass (`wsmeta.Store.SessionGCChildPage`), setting
    a `12 h` backoff (`childGC.retryAt`) only after a complete cycle
    (`next == 0`) with zero removals. It applies in-memory vetoes first
    (`ArchiveFacts`, `ArchiveSupportMembership`, `childGCSession` using raw
    registration clocks and failing closed on `readErrors` or
    `pendingHydration`, `recentAdmission`, runtime and clock protection, and
    `Live`), then calls `CatalogGet` and batched
    `SessionRecordCaches.AbsentSessionKeys` (up to `64` IDs against
    `sessions_reply`) outside archive locks. For expired candidates with a
    known runtime entry, `wsinbox.ProbeHeldEmpty` checks inbox emptiness
    outside `a.mu` and `a.lane` before `wsmeta.Store.SessionGCRecords` runs. A
    verified missing inbox returns a recheck predicate for continued absence
    and matching revision, while an existing inbox requires a directory
    `ModTime` older than `namesTrustAge` (`3 s` trusted mtime) and checks at
    most `32` directory entries (`heldEmptyNames`) and `64 KiB` aggregate
    payload bytes (`heldEmptyBytes`), failing closed on uncertainty, symlinks,
    non-regular files, unparseable or noninterrupt entries, or budget
    exhaustion and returning a `fresh()` predicate. After skipping durable
    members from the `SessionGCRecords` batch, candidates with
    `runtime[id].Known` prepare outside `a.mu` and `a.lane`. Before preparing,
    `pruneClosedChildren` checks `closedLeadStatus`, `childMarkGroup`, and
    `ExpiryMarked` (and rechecks under `a.mu` and `a.lane`): closed lead groups,
    multi-member groups (`len(group) != 1`), `ExpiryMarked` rows, and ambiguous
    discovery defer to `sessionArchive`'s coordinated expiry path
    (`expireChildGroup` / `retryChildExpiryMark`) so no member detaches
    independently. For standalone hot children, `pruneClosedChildren` calls
    `ChildGCGroupPlanner.PrepareChildGCGroup` (falling back to
    `ChildGCPlanner.PrepareChildGC`) and skips the candidate if the planner is
    absent or returns `nil`. Under `r.mu`, `PrepareChildGC` /
    `PrepareChildGCGroup` snapshots the edge-only `descendantRev` and the
    liveness and pending-spawn `childGCRev`, which increments on
    `indexClosedLocked`,
    `removeClosedLocked`, `reserveParentSlot`, and `releasePendingSpawnLocked`.
    It reads only in-memory `closed` and `closedIndex` summaries via
    `childGCRecordLocked` without hydrating cold records, requiring
    `!r.closing`, no live, parked, unparking, or expiring conversation, `!Lead`,
    a closed or handed-off timestamp, and zero `pendingSpawns`. It traverses
    `childrenIndex` by bounded constant-depth DFS up to depth `32`, yielding
    `r.mu` every `64` edges and failing closed on cancellation, `r.closing`,
    depth `> 32`, or any revision change without resuming a suspended map
    iterator. Next, `prepareChildDetach` ensures `<daemon dir>/.session-reap`
    is a private `0700` non-symlink directory and creates a unique `child-*`
    wrapper path there. `pruneClosedChildren` then acquires `a.mu` and `a.lane`
    and runs one of two paths. For gone workers absent from runtime, index,
    agent records, common records, and `sessions.db` whose session directory is
    missing on `Lstat`, `ReleaseChildExpiry` deletes the hot `closed_subagent`
    row and archive side rows (including `session_archive_expiry`) while
    `agent_records`, `durable_agent_records`, and `session_archive_intents`
    remain absent. For closed workers still backed by agent, runtime, and inbox
    proof, `ReadRegistrationFresh` and
    `childExpiryBasis` validate merged common records, rejecting malformed or
    active records and malformed non-empty stamps, along with raw
    registration, record, and runtime clocks before cutoff and `closed_subagent`
    status, using `projectStatRemoved` when unindexed. `ConfirmChildExpiry`
    persists `MAX(expiry_basis_at)` while `agent_records` exists and
    `durable_agent_records` and `session_archive_intents` remain absent. Then
    `fresh()` revalidates the inbox, `wslive.DropRing` drops the live ring, and
    the one-use `ChildGCCommit` closure takes `r.mu`, rechecks `ctx.Err()`,
    `!r.closing`, `descendantRev`, `childGCRev`, and `childGCRecordLocked`,
    runs a single atomic `a.rename` into `.session-reap`, and removes the
    worker in `O(1)` via `removeClosedLocked`, `deadRefusals`, and
    `dropParkedLocked`. On veto or rename failure, `commit` leaves the runner
    untouched and `pruneClosedChildren` deletes the empty `child-*` wrapper
    after unlock. On commit success, `notifyRegistration`, the returned
    `finish` closure (`pruneClosedBase`, plus `cronGone`,
    `removeWebResearchScratchOnPurge`, `deleteDurableRecord`, and
    `deleteMetaSession` when `!CronKnown`), `deleteSessionMeta`,
    `deleteConvIndexSession`, and `scheduleRegistrationRead` run outside
    `a.mu` and `a.lane`, logging `deleteSessionMeta` errors when `d.log != nil`
    without aborting the loop. Because `<daemon dir>/.session-reap` sits
    outside `sessions/`, detached trees never reappear in registration scans. A
    `defer` registered at entry to `pruneClosedChildren` before readiness,
    `childGC.retryAt` backoff, and metadata gates runs `reapDetachedChildren`
    with the caller's GC clock `now` at the end of every ready `runSessionGC`
    pass. That includes the first ready pass after startup or restart and
    passes skipped by the `12 h` `childGC.retryAt` backoff.
    `reapDetachedChildren` removes `.session-reap` contents as opaque Storage
    Type 5 blobs in serial passes bounded to `childReapBudget = 256` returned
    names via `Readdirnames(1)`, `256` removal attempts (failures spend budget),
    and `childReapDepth = 64`. No background workers, open handles, or
    traversal cursors survive a pass. It relies on private `0700` single-owner
    serial GC ownership under `<daemon dir>` to exclude concurrent
    ancestor-swap races. Top-level unowned non-`child-[0-9]+` entries skip
    silently. Initial top-level wrapper `os.Lstat` errors and non-directory,
    symlink, or irregular wrappers also skip silently. By contrast, a real
    top-level directory whose `os.Open` fails records an error and can trigger
    wrapper cooldown. Nested directory symlinks and irregular entries inside a
    wrapper are removed directly as leaves without traversal. Each visited real
    directory is `Lstat`-checked before `os.Open`, verified with `os.SameFile` on
    the opened handle afterward, closed before removal, and rechecked with
    `os.Lstat` plus `os.SameFile` before `remove`. Missing targets
    (`os.IsNotExist`) count as gone, and successful deletions expose remaining
    entries on later passes. Each owned wrapper tracks an independent
    daemon-local `12 h` cooldown (`childReapRetryCooldown` in
    `childGC.reapRetry`, capped at `256` entries and cleared on daemon restart).
    Only a wrapper whose non-cancelled walk fails with zero successful removals
    sets a retry deadline. Partial progress, `256`-budget exhaustion alone, and
    cancellation leave the wrapper eligible on the next pass. Cooling wrappers
    skip walking without extending their deadlines so healthy siblings keep
    draining. When the root listing completes (`io.EOF` or missing root),
    vanished or expired wrapper rows are pruned. On an incomplete listing,
    active unseen retries survive within available slots up to the `256` cap,
    with encountered names taking priority. Invalid, symlink, or irregular
    roots, depth `>= 64`, `Readdirnames`/`Lstat`/`Close`/`os.Open` errors,
    permission failures, and open-handle removal errors are joined and logged
    when `d.log != nil` and `ctx.Err() == nil` without failing `runSessionGC`.
    Sufficient blocked or cooling wrappers at root can still consume the
    `256`-name budget before reaching later entries.
    When `!Runtime.Known`, hot upkeep (`session_archive_hot.go`) preserves that
    prior hot `closed_subagent` proof only for an inactive, still-indexed
    non-lead agent (`f.Session.Agent`) without index uncertainty, support
    ownership, companion role, or Pi-history retention.
    For gradual archive expiry (`session_archive_expiry.go`,
    `session_archive_child_expiry.go`, `session_archive_child_expiry_proof.go`,
    `session_archive_child_expiry_run.go`,
    `session_archive_child_expiry_retry.go`), `expireCandidate` routes
    `closed_subagent` seeds and non-lead child records through
    `childExpiryGroup` (climbing non-lead ancestors up to a closed lead or
    stopping below an open lead, then expanding `ArchiveRelatedIDs`) and
    `expireChildGroup`. When all group directories are already absent
    (`childGroupDirsAbsent`), `expireChildGroup` jumps straight to
    `releaseQuarantinedChildGroup`; otherwise `proveChildGroup` collects
    `CatalogGet`, `ArchiveFacts`, `wsinbox.ProbeHeldEmpty` (hot and archived),
    `SessionGCRecords`, `ArchiveSupportMembership`, and batched
    `childKeyAbsence` (`AbsentSessionKeys`) outside `archive.mu` and `a.lane`,
    binds all hot children with `ChildGCGroupPlanner.PrepareChildGCGroup` (or
    `ChildGCPlanner.PrepareChildGC`), checks `CanForgetClosed`, revalidates
    non-key evidence under `a.mu` and `a.lane` (`revalidateChildGroupLocked`),
    runs `ConfirmChildExpiry` and `MarkExpiry(pending)`, and atomically moves
    every member into `sessions-expiring/` inside `commit(detach)` (rolling back
    renames and clearing safe marks on failure). After `runnerFinish`,
    `reconcileExpiredOwner`, and `removeTrash` (rotating partial marks via
    `rotateExpiryPartial` on error), `releaseQuarantinedChildGroup` re-collects
    `childKeyAbsence` outside locks and atomically deletes all `closed_subagent`
    and `retired_lead` catalog rows plus `session_layout_shadow`,
    `session_archive_intents`, `session_index_acks`, `session_index`,
    `session_archive_hot_due`, and `session_archive_expiry` via
    `wsmeta.Store.ReleaseChildExpiryGroup` (refusing release unless every key is
    absent, records/durable/support/intents/inboxes are clear, and all session
    and quarantine directories are gone). Interrupted or restarted marks route
    via `retryExpiryMark` -> `childMarkGroup` -> `retryChildExpiryMark` (never
    falling back to unconditional `ExpireCommit`), clearing `ExpiryPending` when
    original directories survive without trash, rotating partial marks when both
    original and trash exist or `childGroupRetryFreshLocked` fails, and
    releasing only through `childGroupReleaseVeto` and `releaseChildGroupCore`.
  - **Bounded pagination, `12 h` backoff, maintenance debt, and orphan safety.**
    Each pass inspects at most `512` `sessions.db` rows (`8` × `64`-row SQL
    pages via `(last_touched_at, key)` keyset cursor on `sessions_activity` so
    retained `>180 d` leads never starve newer expired keys), at most `32`
    project entries and `512` local `do-state.db` scopes (`<cache root>/proj/*/do-state.db`,
    `64`-scope SQL pages via `LocalSessionPage`), and at most `512`
    `<cache root>/mailbox-history/<key>/` entries (`ReadDir(512)`). Each tree
    (`sessions.db`, `gcProjects`, `gcHistory`) keeps an independent resumable
    cursor without discarding other cursors. When a full cycle makes zero
    deletions, that tree sets a `12 h` backoff (`sessionGCNoProgressRetry = 12 h`,
    skipping one standard `6 h` pass), while any row deletion in
    `pruneSessionRows` lets `gcProjects` and `gcHistory` bypass backoff on that
    pass. `pruneSessionRows` runs `gcMaintain` outside `db.mu` on the first
    pass, after `24 h` (`sessionGCMaintenanceAge = 24 h`), or after `64`
    deletions (`sessionGCMaintenanceDeletes = 64`), draining
    `PRAGMA incremental_vacuum(128)` via `QueryContext` through `SQLITE_DONE`
    before checking `PRAGMA wal_checkpoint(TRUNCATE)` (`busy == 0 && log == 0 &&
    checkpointed == 0`). It sets `gcMaintenanceAt = now` and resets `gcDeleted`
    to `0` only on full success so incomplete vacuum or checkpoint debt retries.
    `gcDelete` re-checks `last_touched_at`, `identity`,
    `parent`/`policy_parent`/`scope`/`root`, and `NOT EXISTS` child, policy, and
    duplicate-`reply_id` rows inside SQLite so newer touches or children protect
    rows. Side-store cleanup (`gcSideData`) requires `key` (and its `reply_id`,
    `parent`, `policy_parent`) to be absent from `sessions.db` plus
    `SessionGCCheck` (`Missing: true`) approval. `approve` clears `decisions` on
    entry and on any policy failure, so permissions apply only to the current
    `64`-scope local page or `64`-key history group and never cross batches or
    run inside local delete transactions. `PruneLocalSessions` bounds *deleted*
    rows (not row-read caps) to `32` deleted rows per transaction
    (`pruneLocalSessionChunk`) and `256` deleted rows per sampled `64`-scope
    local page. It releases `writeMu`, the connection, and the maintenance store
    reservation and checks cancellation between chunks so oversize scopes prune
    partially and are revisited on wrap. `LocalSessionPage` captures (and
    `pruneLocalSessions` carries across chunks, or captures once for explicit
    keyed approvals) an immutable `localSessionIdentity` over the root, project,
    and `do-state.db` file (`filepath.Dir(dir)`, `dir`, `do-state.db`, verified
    via `localGCStat` without following symlinks or Windows reparse points), and
    each `32`-row `pruneLocalSessionChunk` re-verifies `identity.matches` before
    opening, after `writeMu.TryLock()`, and before `COMMIT` so a directory or
    database swapped across released chunks stops the page cleanly. Each chunk
    temporarily sets `100 ms` `PRAGMA busy_timeout` (`CommitProvenanceBusyTimeout`,
    restoring the prior timeout in `defer`), re-verifies `schema_version`, and
    rechecks `MAX(updated_at) == age.UpdatedMS` atomically inside `DELETE`
    (preserving the newest timestamp until the scope's final chunk). Local
    `do-state.db` scopes whose keys were deleted in the current pass may be
    removed despite a recent local update if `gcSideAbsent`, `SessionGCCheck`,
    `sameSideRoot`, `identity.matches`, and the `MAX(updated_at)` transaction
    check all pass. Other orphan local scopes require `MAX(updated_at) < cutoff`,
    and projects deferred when the per-pass cap (`32` projects or `512` scopes)
    is hit are handled as orphans on later passes. `gcHistorySideRemove` filters
    by `permitted(key)` before `os.Lstat` (`ModTime < cutoff`) and
    `gcSideAbsent`. Isolated `os.RemoveAll` failures are collected while
    continuing across the `512`-entry page, preserving page progress and the
    open `c.dir` stream so failed entries retry on wrap without starving later
    directories. Directory read, policy (`approve`), cancellation,
    root-replacement, and cycle-completion (`io.EOF` / `< 512` entries) paths
    can still reset this cursor. Preserving a
    `<cache root>/mailbox-history/<key>/` directory keeps legacy downgrade files
    on disk without governing `mailbox.history` retention (see Mailbox store).
  - **Offline SQLite recovery and lack of automatic recovery on re-upgrade.**
    Legacy `<cache root>/sessions/<key>/*`, `<cache root>/keys/<key>.json`, and
    unpruned `<cache root>/mailbox-history/<key>/` files remain on disk during
    normal operation. To inspect or repair `<cache root>/sessions.db` offline,
    stop the dashboard daemon first so `Daemon.Close` waits for `cacheGCLoop`
    (`gcDone`) and `BeforeUnlock` joins import and calls
    `SessionRecordCaches.Close()` to close the `PRAGMA locking_mode=EXCLUSIVE`
    handle and release `dashboard.lock`, back up `sessions.db` (and `-wal` if
    present), inspect or repair with an offline SQLite client, and restart. On a
    `--below-floor` downgrade to `0.55.x`, that binary never opens `sessions.db`
    and cannot see post-cutover keys or mutations. On re-upgrade to `0.56+`,
    once `import_complete = 1` has committed, `sessions.db` never re-scans or
    re-imports `<cache root>/sessions/` or `<cache root>/keys/`, and even
    while import is incomplete `INSERT OR IGNORE` never overwrites existing
    rows, so `0.55.x` downgrade writes have no automatic recovery into
    `sessions.db`. Rows, local `do-state.db` scopes, and
    `<cache root>/mailbox-history/<key>/` directories already deleted by
    retention GC are unrecoverable.
- **Cross-minor visibility (`0.56.0` T3):** `0.56.0` enforces a T3 minor
  boundary (`daemon-minor-floor`, `/mcp` hello `SameMinor`, launcher
  `DaemonNewerMinor`). `0.55.x` binaries only access `<cache root>/sessions/`
  and `<cache root>/keys/`, never open `sessions.db`, and do not see
  post-cutover writes (see `ai-docs/manuals/release-compatibility.md` Row 62).

### Provider credential store

Provider credentials for OpenRouter, Sign in with ChatGPT, and optional keys
for named local endpoints (`internal/wscred`) live in one owner-only file,
`<cache root>/dashboard/auth/credentials.json`:
POSIX mode 0600 in a 0700 directory, on Windows a protected DACL granting
the current user alone; never in a project tree. It sits under the daemon's
state directory because the file preview has denied that whole directory
since v0.51.1, so a rolled-back daemon cannot show it. A pre-release build kept
it at `<cache root>/auth/`; the daemon at start, and the offline CLI under
the daemon lock, move that file once (`Store.MigrateLegacy`). It is a plain file (storage type 5),
not a SQLite row, so the offline CLI can write it and nothing that copies
the state databases copies a secret. At startup the daemon reads the file
while reconciling saved endpoint keys with the machine configuration. It
serves later reads from memory. While running, the daemon is the file's
only writer and atomically replaces it when a credential changes. A writer
keeps members it does not know and leaves files with a newer
`schema_version` untouched. The daemon's environment reaches every hosted
session and exec subprocess, so credentials are read from the credential
file.

On update, the writer stages the new file beside `credentials.json`. It
adds a store-owned retiring hard link to the current generation and opens
that file for scrubbing before atomically publishing the replacement. A
successful update truncates the retiring file and removes the store's link,
so existing aliases to that generation read empty. If publication fails,
the writer removes the retiring link and leaves the current bytes intact.
On recovery, a retiring link with the same identity as the current file is
removed with its bytes intact. A different retiring generation and any
staged file are truncated and removed. On Windows, replacement requires
native POSIX rename and unlink support. A volume without that support or
a reader that blocks opening the retiring handle causes the update to
fail before publication.

On the machine running the dashboard, open Settings → Account to manage
provider credentials and named vLLM or Ollama endpoints. The OpenRouter row
checks a new key with OpenRouter and shows its saved mask and verification
result. A rejected key leaves the previous key in place. Connection and
temporary errors leave the new key available for a re-check.

The OpenAI row runs Sign in with ChatGPT in the system browser and shows the
active registration and its background-use consent. Sign-out deletes that
local registration and its consent. When a background request first needs
an answer, the dashboard shows a prompt. Use the Account toggle to change
the answer later.

To edit a named endpoint from the CLI, use
`credential endpoint set <name> --base-url <url> --kind <vllm|ollama>`
or `credential endpoint remove <name>`. Select `local/<name>` as the
Werk tier provider. Use `credential set local/<name>` if the endpoint
requires a key. Removing an endpoint or changing its API root deletes the
retired root's key. The machine's endpoint map stays in the global
`agent.werk_endpoints` setting.

`credential set <provider>` (the key on stdin, never in argv),
`credential show [<provider>]` (masked), and `credential remove <provider>`
manage it (`--format json` for structured output). The command reads only
the first stdin line, and the launcher forwards only that line; on a
terminal both the launcher and a directly run binary prompt for it without
echo. An unrecognized argument is never echoed back, since it may be a
misplaced key. Through the launcher the daemon applies the change itself. A
directly run ws binary sends it to the running daemon's
`POST /auth/provider/change` (authenticated by the endpoint file's token);
with no daemon running it writes the file while holding the daemon's
single-instance lock, so no daemon starts mid-write. A stopping daemon
closes its store to changes, and lets a change already in flight finish,
before it releases the lock; a change that arrives later is answered as a
drain, so the sender retries against the successor.

Run the local `ws-mcp credential sign-in openai` binary command with the
dashboard daemon stopped to authorize ChatGPT plan usage in the system
browser. The command holds the daemon's writer lock during sign-in.
`credential show openai` lists saved registrations. Use `--new-account`
to register another account, `--account <client-id>` to reauthorize a
saved registration, or `--enable-plan` to request plan consent again.
The builtin harness uses the daemon's in-process store for its account
catalog and access token. The store serializes refresh rotation and
requires explicit consent on that registration before background use.

Werk carries the operator flag from trusted lead input through the daemon's
inbox, queue, and turn replay. Automatic nudges run as background input.
Model file tools refuse writes anywhere in the daemon state directory
(`<cache root>/dashboard`, `wsdashboard.Dir`), by path and by file identity.
Nothing there is a model write target: it holds the durable metadata store,
session state, and every other daemon-owned store. An existing write target
with more than one hard link is also compared by identity against
`metadata.sqlite` and its `-wal`, `-shm`, and `-journal` sidecars, and against
the session files the daemon reads back as authority (`agent.json`,
`registration.json`, `permission.json`, `system_prompt.md`, `snapshot.json`,
hosted Werk journals, and held or claimed inbox entries), so an external
hard link cannot bypass the path check. If the state directory cannot be
resolved, model writes fail closed. Model reads of that state still follow
normal file-read permissions.
Project-scoped workflow paths outside it are unaffected.

Background consent also covers scheduled prompts. A durable Werk lead on a
ChatGPT plan records the consent decision when it claims a `ws/cron` entry,
whether the lead is idle or already in a turn. An authorized claim can steer
the running turn and keeps its authorization across restart. A refused claim
settles separately with the consent-required error, after any running turn
ends. Its text stays out of the model history, including across restart.
Recovery checks current consent for any interrupted claim without a recorded
decision. Other providers keep their harness's delivery rules.

Scoped file replacement (`fs.write`/`fs.edit` over an existing file) never
lets the staging file hold new bytes with wider access than the destination.
On Linux and macOS the staging file is created exclusively at `0600` and,
before the first byte, takes the destination's mode, owner, group, and
access ACL, read from the verified destination handle; both are rechecked
before the rename. On macOS the replacement holds an exclusive lock on the
destination inode through publication. Each write exclusively creates a
fresh `0700` child directory (`.ws-write-<random hex>`) and clears its inherited
ACL before creating the staging file. A later write leaves any stage from an
interrupted write in place. On Windows the staging file is created with
the destination's DACL, protection flag, owner, and integrity label, and the
result is verified before writing and again before publication. Metadata
that cannot be reproduced, or any mismatch, aborts the write without
publishing. A brand-new file keeps the default creation mode.

`POST /auth/provider/token` is an internal HTTP route for an external
hosted harness with a per-session bearer (`WS_MCP_SESSION_TOKEN`) and a
backend registration that enables `ProviderCredentials`. Current external
harnesses use their own logins. Werk uses the credential store in process,
and the route refuses `openai` (Sign in with ChatGPT). The dashboard file
browser and daemon file tools protect the credential directory and its
current, staged, and retiring files by path and file identity. The guards
also cover the default and legacy store locations. Keys and tokens are
never logged.

Trust boundary: the token route's answer to an admitted session is the only
response that carries a secret; no ws tool output returns one. Processes
running as the same OS user are trusted. The file's owner-only mode or DACL
keeps other users out, but not a same-user process such as a hosted exec
job, which can read the file directly; OS permissions cannot prevent that.

### Dashboard daemon

`ws-mcp dashboard` is the machine-wide daemon (one per OS environment, one
per cache root) that the plugin launcher starts when none runs and connects
every `serve --stdio` session to (see Daemon-Hosted MCP below): it hosts one
MCP server per connected session and serves the dashboard pages. Whether a
session's pages exist follows `dashboard.enabled` per session; the daemon
runs either way, and the MCP tools never depend on its pages. Its state lives
under `<cache root>/dashboard/`:

- `last-running-executable.json` - owner-only restart evidence written once by
  the lock-owning daemon: schema 1, retained executable path, version, SHA-256
  and build time. Still written and retained alongside its hashed
  `ws-mcp-dashboard-<sha256[:16]><ext>` twin for older launchers (and on
  Windows and macOS as verified restore bytes if a running daemon detects
  canonical drift). New Windows launches execute only
  `bin/ws-mcp-dashboard.exe` and never the twin. On macOS, the Python starter
  runs the staged twin when canonical does not match, while winning daemons and
  holders execute only `bin/ws-mcp-dashboard`. Hosted launchers reread and
  validate it only when a daemon start is needed. Older daemons ignore it;
  settled binaries remain available.
  The retired `hosted-plugin-roots.json` registry is ignored, not migrated.
- `hosted-packages/<ws|wsflow>/<hash>/` - retained launcher plus that package's
  five embedded manifests.
- `dashboard.lock` - the single-instance OS file lock; `endpoint.json` - port,
  pid, version, and the shutdown token; `launcher-start.lock` - the persistent
  advisory lock updated Python launchers and `scripts/dev.py` hold across a
  necessary daemon start (Electron's Go child joins it via `JoinStarterLock`);
  `bin/ws-mcp-dashboard[.exe]` and `bin/ws-mcp-dashboard.publish.lock` - on
  Windows and macOS, the single canonical daemon executable (single-link `0755`
  on macOS) and its publisher lock (Windows exclusive share-mode-zero open;
  macOS Go-only `gofrs/flock` on the persistent empty file, never unlinked, no
  Node/Python change);
  `dashboard.log` - the running daemon's
  log, including one line per session added to or removed from its index;
  `lan-token` - the LAN access token (LAN mode only), kept across daemon
  restarts; deleting it issues a new one at once. `localhost-secret` - the
  separate owner-only persisted key for the localhost browser cookie; deleting
  it invalidates existing cookies without a restart. `last-port` - the port the
  last daemon bound: when `dashboard.port` is taken by another program, the
  daemon binds this port before an OS-assigned one, so a restart keeps its
  origin (page localStorage, LAN bookmark); a free `dashboard.port` always
  wins.
- `user-commands.db` stores dashboard user commands in two scopes. Agent
  commands belong to a hosted lead's reply-id and worktree root. The lead
  registers and unregisters them through `session.register_user_command`
  and `session.unregister_user_command`. The command stays with that
  conversation while it is known to the runner, including while its process
  sleeps. Commands created by the user belong to the worktree root. Leads
  in that root share them, and they outlive any one conversation.
  The store keeps a held SQLite connection and a WAL (storage type 2), loads
  into memory at startup, and commits one transaction per changed command.
  Each change or withdrawal advances the durable revision high-water mark.
  An opaque `usercmd` stream event prompts affected pages to refetch.
  The registering tools are listed to authenticated open hosted leads and
  resolve the scope from the calling conversation. The dashboard's localhost
  composer routes list both scopes (`GET /s/<reply-id>/user-commands`),
  create root commands (`POST` to the list), and edit either scope
  (`PUT .../<id>`) or delete a command (`POST .../<id>/remove`).
  Commands carry a label, optional description, bash line, optional
  multiline Ask prompt, optional cwd, and a revision. PUT accepts field
  patches, including prompt and cwd. Ask sends a conversation message.
  Run (`POST .../<id>/run`) executes through the composer's `!` path and
  accepts a one-off line or cwd override without changing the command.
  The effective cwd must resolve to an existing directory under the
  worktree root. Run and Delete check the displayed revision at admission.
  The v1 daemon already loads and updates agent-scope rows. Its SQL leaves
  the root table and the agent prompt and cwd columns intact on an update
  (`bbdbba130^`, `internal/wsusercmd/store.go:173,204–206`).
  Root rows are invisible to v1 and reappear with v2 (T0). Agent prompt and
  cwd are omitted by v1 and restored when v2 reloads the surviving rows (T1,
  `internal/wsusercmd/store.go:263–289`). Withdrawing an agent command
  still deletes that row in either version.
- `metadata.sqlite` (`internal/wsmeta`) - owner-only SQLite store (storage type
  2 in `ai-docs/manuals/performance.md`, opened by the lock-owning daemon under
  `dashboard.lock` with `PRAGMA locking_mode=EXCLUSIVE`, `journal_mode=WAL`,
  `wal_autocheckpoint=0`, write-class `PRAGMA synchronous` (`NORMAL` for
  routine updates, `FULL` for durable journal/commit boundaries), a 30 s idle
  WAL checkpoint away from interactive actions, and a final checkpoint on
  close). It owns the bundled daemon-only metadata stores loaded once into
  memory at startup: conversation records (`agent_records`, bounded top-level
  deltas in `agent_record_deltas`, and per-holder cursors in
  `agent_holder_cursors` so sequence-only updates never rewrite whole records),
  durable Werk records (`durable_agent_records`), pending retired-Pi purges
  (`retired_pi_purges`), explicit permission selections (`permissions`),
  tracker support selection and store mappings (`support_state`,
  `support_mappings`), Pi probe observations (`pi_probes`), rail layout
  (`rail_layout`, `rail_layout_workspaces`), latest usage projections and
  history samples (`usage_latest_*`, `usage_history_*`), workspace memos
  (`memo_docs`, `memo_items`), session labels (`session_labels`), answer checks
  (`ack_checks`), hiring metadata (`session_hiring`), tracker hook progress
  (`tracker_hooks_state`), and per-repo "Don't ask for this repo" dismissals of
  the dashboard's unbootstrapped-repository prompt
  (`bootstrap_prompt_dismissals`, a T0 additive table keyed by canonical git
  common dir; never written into the repository). Shared/external contracts stay in their existing
  files outside SQLite: `workspaces.json`, tracker `ui-seen.json`,
  `workspace-admission.json`, `hire-proposals.json`, `visibility.json`,
  `registration.json`, holder files, `wslive` snapshots/rings, `wsinbox`,
  `wsmailbox`, `wswhiteboard`, and `wscred`.
  - **One-time cutover and fences:** On the first start against a legacy state
    directory, `wsmeta.Cutover` runs under `dashboard.lock`, stages original
    legacy bytes into the durable `legacy_captures` journal, applies four
    one-time fences so a downgraded older binary cannot silently act on stale
    state — (1) invalid `permission.json` selector on every imported session
    (including previously absent files), (2) `Enabled=false` in `hiring.json`
    while keeping `Hired` and `RequestID`, (3) `closed_at` on open parentless
    non-lead support `agent.json` records and `profile: "!cutover-fenced"`
    (preserving `cutover_profile`) on open parented non-lead child `agent.json`
    records so the older tracker gate refuses stale writes without making child
    directories prune-eligible, and (4) moving `tracker-hooks.json` to the
    live reloadable input `tracker-hooks-v2.json` — and commits imported rows
    plus the completion marker in one transaction. An interrupted cutover
    re-stages unfenced files on retry so intervening permission lowerings or
    pruned sessions are respected; an unreadable removal target returns
    `ErrCutoverUnsupported` and leaves the daemon in legacy file mode. Once
    committed, SQLite is authoritative, the surviving legacy files remain as
    the frozen cutover snapshot, and the daemon makes zero further bundled-file
    publications.
  - **Session and `/meta/*` access:** Production sessions and tool calls run
    inside the daemon via the Python launcher (`bin/ws-mcp-launcher.py` over
    `/mcp`), so handlers read daemon-owned state in-process and never open
    `metadata.sqlite` from an external process. Raw `ws-mcp call`, `tools`,
    `smoke`, and `serve --stdio` are retired and fail without a running daemon
    instead of opening `metadata.sqlite` or ensuring the daemon directly; the
    authenticated loopback `/meta/*` routes (`/meta/agent-record`,
    `/meta/hosted-descendant`, `/meta/unregister-check`, `/meta/prune`) remain
    for `mcp.Server` callers configured with a daemon `Endpoint`.
  - **Offline SQLite recovery (schema/error protection):** Legacy files that
    failed import as invalid JSON or a newer schema version are recorded in
    `legacy_captures` (`import_status` of `invalid` or `future`) and surfaced
    through `Snapshot.ImportIssues` so owners (such as rail layout and usage
    history) refuse destructive overwrites without re-reading legacy files. To
    inspect or repair stored metadata offline: (1) stop the dashboard daemon so
    it checkpoints WAL and releases `PRAGMA locking_mode=EXCLUSIVE`, (2) back
    up `metadata.sqlite` (and `metadata.sqlite-wal` if present), (3) open
    `metadata.sqlite` with an offline SQLite client to inspect
    `legacy_captures` (original captured bytes and `import_detail`) or repair /
    remove corrupted rows (for example in `usage_history_docs` /
    `usage_history_samples` or `rail_layout*`), and (4) restart the daemon.
- `sessions/<reply-id>/registration.json` - one entry per top-level lead
  session whose `dashboard.enabled` resolves on (session scope included),
  written by the serving ws-mcp at its first keyed call and heartbeated every
  2 minutes (a session the daemon hosts under `WS_HOSTED_SESSION` is
  registered by the daemon, not by the serving ws-mcp: its row carries
  `hosted: true` and `host_pid`, the session's harness process, 0 until the
  daemon has started it, with `host_stopped: true` while it has no process
  and starts none), and one per agent
  runner conversation (below), written by the runner with `agent: true`
  (and `unlisted: true` when its profile keeps it off the index page) while
  the daemon runs. A session counts as live while
  its heartbeat is under 5 minutes old and it has not ended. The daemon's
  index only reads this registry; pruning runs through daemon-owned metadata
  (in-process or via `/meta/prune`), consulting `AgentForgetter.ForgetClosed`
  for hosted sessions before removing entries unseen for 7 days and deleting
  their per-session SQLite rows (`wsmeta.Store.DeleteSession`). Agent
  conversations stay protected while the runner may still serve them; ended
  records age from their last registry row write. Retired Pi runner records
  keep their session directory and recovery archive (see
  [Retired Pi history](#retired-pi-history)).
- `sessions/<reply-id>/snapshot.json` and `sessions/<reply-id>/ring/` - the
  session's live snapshot (current lead and subagent activity, served from
  daemon RAM for slotted sessions and flushed for recovery on turn end, close,
  and debounced heartbeat) and its conversation ring (finished messages; while
  a session holds an active daemon `HostedSlot`, its ring stays pinned in RAM
  and appends to owner-only JSONL segment files `seg-<seq>.jsonl` rotated
  whole; unpinned/external writers write atomic per-entry `.json` files and
  close immediately; readers merge segments and `.json` files on load; the
  newest 2000 are kept, the page shows the newest 50 and
  pages older ones in through the session's history route).
  ws-mcp writes them from host adapter events
  (`dashboard.intake`) and from its mailbox send and recv path, only for a
  registered session; `internal/wslive` holds the schema and readers. An
  intake result carries an `accepts: status, compact, commands, command`
  line naming the optional event kinds this ws-mcp takes; an adapter sends a
  `status` event (the session's context, usage limits, and cost for the
  page's status band), a `compact` event (a lead compaction's `start`, then
  its `end` or `failed`, with an `auto` or `manual` trigger), a `commands`
  event (the slash commands it runs from a page command entry, which the
  snapshot keeps as `commands` until the next list or a reset), or a
  `command` event (a slash command it ran: its typed line and output text,
  a `command` ring entry) only while the latest result names that kind,
  since an older ws-mcp skips the kind per event, and the "dashboard off"
  result names none. A running compaction is the lead's
  `compacting` phase in the snapshot; its end or failure is a `compact` ring
  entry, and a reset or the next `turn_start` clears a compaction whose end
  never came. The snapshot's `repo` fields (the
  root's folder, branch, upstream, ahead and behind, and the counts of
  modified, staged, and untracked working-tree entries) come from ws-mcp's own
  `status --porcelain=v2 --branch --ahead-behind` read (plus short HEAD
  discovery when detached), cached per session and refreshed at most once
  per heartbeat interval from the writer's timer, never on an intake call, and
  only when a tool batch ended since the last read (an idle session runs no
  git); the snapshot write that finds the cache missing or stale (a session's
  first, then at most one per heartbeat interval, change or heartbeat alike)
  waits for the refresh, up to its 5 s timeout. There is no automatic fetch, so
  behind reflects the last one. The status read takes no optional
  lock and gets a 3 s sub-deadline within the 5 s overall timeout; when it
  fails, the reserved remainder lets cheap branch/ref reads preserve the
  available standing while counts stay zero. The
  page's status band shows only the folder; the git handle reads the rest
  itself (below).
- `sessions/<reply-id>/inbox/` - the board-answer inbox (`internal/wsinbox`):
  held messages the user sent from the page, one file each; `drained/` keeps
  the newest 50 as sent records. The adapter-only `dashboard.inbox_drain` tool
  drains it, and `mailbox wait --board-inbox` also wakes on it (peek only). A
  message promoted to steering is rewritten with `steer: true` and a fresh
  name, so it joins the end of the steer queue; a full drain claims the
  steered messages first, in the order promoted, then the rest, oldest first.
  `dashboard.inbox_drain steer_only: true` claims only
  those, and `mailbox wait --board-steer` wakes only on one (the wait an
  adapter arms mid-turn; exclusive with `--board-inbox`). An interrupt entry
  (`interrupt: true`, only its creation time as `sentAt`) asks the adapter to
  stop the running turn; it is never a message (no image cap, no
  held bubble; cancel and steer refuse it).
  `dashboard.inbox_drain interrupt_only: true` claims only those (each
  record `interrupt: true`; exclusive with `steer_only`), the steer-only
  drain leaves them, and the full drain drops them without a `drained/`
  record. `mailbox wait --board-interrupt` also wakes on one (alone, or with
  `--board-inbox` or `--board-steer`), counted as `interrupt` (its own
  `kinds` value), never as `board`. A command entry (`command: {name,
  args}`) is one slash command the page sent, only to a session whose
  snapshot lists `commands`, only from a browser on this machine (403 to any
  other viewer, a LAN token holder included), and only with a name that
  list holds (400 otherwise). Steering converts it to a steered text
  message containing its typed slash-command line, so the agent reads it
  mid-turn instead of the adapter running it natively. Left unsteered, a
  drain returns it in its place among the unsteered messages with a
  `command` field (steered messages drain ahead of it), where the adapter
  splits its batch and runs it natively. A hosted backend passes a plain
  message verbatim and runs a leading-slash line as a command, so a message
  from any viewer not on this machine whose text, trimmed of leading
  whitespace, starts with `/` is
  refused too (403); a slash later in the text is held as usual.
  A board item's sent mark comes from these records (the newest send's chip per item,
  held over drained; a chip sent before the item's latest re-ask marks
  nothing). A drained note-only chip (a note, no value) sent before the
  start of the session's newest settled turn clears its item's mark, so the
  item counts as waiting on the owner again; the note stays in the
  delivered message and the drained record. The settled turn is the ring's
  newest `turn` entry, which starts at its time minus `durationMs`. A
  `turn` entry without a duration settles nothing.
- `sessions/<reply-id>/ack-check.json` - legacy cutover input for the daemon's
  answer check (`internal/wsdashboard/ack_check.go`); live state is stored in
  `metadata.sqlite` (`ack_checks`, zero post-cutover writes to `ack-check.json`):
  `{"through": <epoch ms>, "interruptedAt": <epoch ms>}`. When a session's
  turn settles, the daemon checks the batch of answers that turn received
  and holds one plain inbox message (no chips) naming the batch items still
  `open` on the board, asking the agent to record them with `wb:answer`.
  The batch is every drained value chip (an answer, with or without a note;
  never a note-only chip or a topic note) sent in `[through, settled turn
  start)`, minus the chips sent before the item's re-ask. The check runs
  about 1 s after a session change, an agent runner write, a hosted
  snapshot change, or a hosted ring append (a daemon start re-checks every
  session through the index's first refresh), and only when all of these
  hold:
  - the session source reads board items;
  - the session is indexed, has a board, and is not an agent conversation;
  - its host adapter is live;
  - the lead is idle (no turn, phase idle, no permission wait);
  - the ring's newest `turn` entry has a duration and an end `reason` other
    than `aborted` (the Claude mod's terminal stop);
  - that turn started after `interruptedAt`, which the dashboard interrupt
    route records;
  - the inbox holds no message (held input means another turn is coming).

  A skip leaves `through` as it was. A non-empty batch moves `through` to
  the turn's start, whether a nudge goes out or not, so each answer is
  checked once and a nudge (no chips) never triggers another. The
  session's first check (no `through`) only seeds it and sends nothing.
  The record is written, under the daemon's inbox lock, before the nudge,
  and only when it is unchanged since the check read it. A crash can
  therefore lose a nudge but never double one, and two checks never both
  send.
- `sessions/<reply-id>/agent.json` and `instructions.md` - live conversation
  records (`internal/wsagent`) are stored in `metadata.sqlite` (`agent_records`
  + bounded `agent_record_deltas`, with holder sequence-only updates written to
  `agent_holder_cursors` rather than rewriting the whole record); `agent.json`
  is the frozen/fenced cutover snapshot only. The record holds what a process
  start needs after a daemon restart (profile, backend, working root, backend
  session id, model and effort, the conversation's ws session key), and
  `instructions.md` stays on disk as the composed instruction file appended to
  the harness's system prompt (owner-only; it carries the session key when the
  profile allows ws tools, and a Claude lead's file always carries the key and
  the `workflow_manual` instruction). A legacy Pi record can still refer to the
  session file under its `pi/` directory.
  The daemon reads the conversation from its live stores alone, since no
  ws-mcp serves it and it has no session record.
- `sessions/<reply-id>/permission.json` - legacy cutover input and one-time
  downgrade fence for a hosted lead's explicit common permission selection
  (`{permission_level}`); live selections are stored in `metadata.sqlite`
  (`permissions`), preserving unknown members and keeping an existing
  unreadable or invalid selection distinct from absence (fail closed,
  `internal/wsagent/permission_store.go`, `internal/wsagent/permission.go`).

After a store write the serving ws-mcp sends `POST /nudge {reply_id,
project}`. The daemon wakes every `mailbox wait` it hosts on each nudge,
registered or not, before it checks the named session (at most one recheck
per wait per second, plus a trailing one). A server the daemon
hosts (Daemon-Hosted MCP below) instead hands each live snapshot to the
daemon in memory (`wsdashboard.HostedSlot`): the daemon serves that copy in
place of `snapshot.json` and wakes the session's pages with a live-only
wake, whose render re-reads only the snapshot (and the ring after an append,
which the slot signals in place of a nudge). The hosted writer still writes
`snapshot.json` for recovery: once per heartbeat interval while the state
changed, at each turn end, and when its server closes (which also drops the
copy, so the file renders again); an idle heartbeat writes nothing and only
moves the copy's `updatedAt`. A session whose directory the daemon does not
serve stays on the file-and-nudge path. The daemon runs full registry
safety discovery every five minutes, with targeted 30-second legacy
liveness/recovery checks between scans. An ended session already applied
is not re-read unless a nudge, resume, or retry requires it. Scheduled per-session re-reads are coalesced to at most one per second,
with a trailing read. A runner write refreshes only the live-store fingerprint
(snapshot and live directory entry names), retaining the last full read's
record, board, tickets, mailbox history and contacts. A nudge, periodic safety
refresh or board poke reads both parts. Known inbox-only changes on boardless
sessions list only the inbox stores; unknown runner writes still list every
live store. A re-read builds no panel; the board renders only when a page
reads the changed session. Active hosted sessions pin their conversation ring
in daemon RAM (loaded once from segments plus any `.json` entry files, with
held-open append handles released on slot close or shutdown; closed and
non-hosted rings are fingerprinted by directory metadata without loading bodies
or pinning RAM); drained-inbox entry files are parsed once per daemon and kept by
name for the window the page shows; mailbox
history, contacts, and unread counts come from the memory store (Mailbox
store below) with no file read. The small files every read and render
re-reads (session snapshots, the session record's part files) share parsed
values and stat validation for up to five seconds per path, and daemon
live-store inbox polling (`HashLiveStores`) reuses `wsinbox` directory listings
for the same five-second fallback window while `/nudge` invalidates them before
waking readers. Recent files are reread at validation until
outside the two-second timestamp ambiguity window. Explicit session change
signals expire the targeted source and snapshot validation before the index
reads, and write admission/capability checks read current evidence rather than
the presentation cache. A session's entries drop when it leaves the index. A
page's refresh stamp and the board memo stamp a ticket status directory by
its listing rather than each ticket file, and key the board on the
session's own reply-registry contacts and unread count rather than the
whole registry file.

The daemon serves its pages with no CORS: `/` lists sessions by project
(ended ones for a day), `/s/<reply-id>` shows one session, and `/events` and
`/s/<reply-id>/events` are their SSE streams, which send only the page regions
whose hash changed. A session with a fresh adapter snapshot gets the live
layout (lead, agent tree, conversation, board); one without gets the
board-first page. The live layout's composer carries the status band: the
context bar (percent, tokens of the window, the last response's cache hit
rate) above the message box, and below it the folder, the 5-hour and
weekly usage limits (each with its reset and its
pace, which the page computes), and the cost (`~$` for an estimate, a
trailing `+` when calls of unknown price were left out). A part with no
figure is left out; context and limits warn at 80% and turn critical at 95%;
below a 360px band only the limit under more pressure stays. The composer also
holds the `cmds` region, the snapshot's `commands` as hidden data, rendered
for a viewer on this machine only (a LAN viewer's page has no region and no
picker): typing `/`
in an empty message box opens a picker over them (grouped under user and
agent headings when any command names its `layer`), and a pick becomes a
command selection whose box text is its arguments, sent as `{command, args}`
alone (answer chips and notes stay for the next send; images refuse it). A
session with no list renders the region empty and gets no picker. A
`command` ring entry shows its typed line and output text, or an "opens in
the terminal" note when the text is empty.

The session page's drawer frame (not the `/` hub) carries a git handle left
of the panels handle: the session root's branch, abbreviated (an
`impl/<parent>/<stem>` branch as a hammer and the stem, a `goal/...` one as a
gold trophy and the stem, a branch naming both kinds as both icons; any
other branch whole, ellipsized; a detached HEAD as its short id), its ahead
and behind counts, and a dot for uncommitted changes. Its title spells the
whole branch and, for an impl or goal stem, the title of the ticket
`<root>/ai-docs/tickets/*/<stem>.md` names (front matter `title:`, else the
first `# ` heading; 16 KB read, cached a minute). The daemon reads it itself
(`internal/wsdashboard/gitbadge.go`), not from the snapshot, but follows it: when a session's live snapshot brings repo figures that differ
from its earlier ones and the handle's last read, the stream
asks for a read as a refresh would. It reads
a root only while a page watches its git display: once on first use,
then rechecks Git administration metadata every 3 minutes. Unchanged metadata
suppresses commands, but a complete read is forced within five minutes
(in-place edits, untracked files). Explicit refresh bypasses the hint, including `POST /s/<reply-id>/git` (sent when the git drawer opens; needs
the daemon's own `Origin`, answers 204, and 409 when no open page watches the root). One goroutine per watched root runs its reads, so pages
sharing a root share one read and none overlap; a refresh
inside 2 seconds of the last read waits for that gap's end, and requests
meanwhile fold into that read. The last stream's close ends the
root's reads and drops its value. New WebSocket pages opt into `display=0|1`
and optional client visibility frames: hiding releases only git/rail watches,
not functional region/tracker streams; showing refreshes the display. Older
WebSocket clients and SSE retain stream-lifetime watches. A complete badge
read is porcelain-v2 status plus top-level and git-dir discovery (and short HEAD
when detached), plus one `diff --numstat` against HEAD when tracked changes exist
(the top bar's branch-pill counts); the git dir's marker
files name an operation in progress. No optional lock, C locale, 10 s bound
together, no daemon-wide lock held; it never fetches. A
non-repository root shows no handle; a failed read shows it dimmed, with the
reason (git's message) in its title.

The handle opens the git drawer (`internal/wsdashboard/gitdrawer.go`,
`gitpush.go`), which shares the panels drawer's frame. Its right panel lists
the changed files from `GET /s/<reply-id>/git/status` (JSON: the branch
standing and the staged, unstaged, and untracked files, each with its status
letter and `diff --numstat` line delta, at most 300 per group; read when the
drawer opens and after each action, with no optional lock and no fetch) and
carries three actions, each a `POST /s/<reply-id>/git/<push|pull|fetch>`
under the same rules (POST only, the daemon's own `Origin`, the session's
root, one action per root at a time, 60 s): push re-reads the branch,
refuses a detached HEAD, a branch with no upstream, and one with nothing to
push, and runs `git push -- <remote> refs/heads/<branch>:<merge ref>` with
no option, so the remote moves by fast-forward only; pull fetches the
upstream's remote and fast-forwards only, refusing a detached HEAD, a branch
with no upstream (also one the fetch pruned), modified or staged tracked
files (untracked ones do not count), and a branch that has diverged; fetch
is a plain `git fetch`. No network step of push, pull, or fetch
prompts on a console (the daemon's console is hidden, so ssh runs in batch
mode): an ssh key that
needs a passphrase must be in ssh-agent, and an unknown host must be
accepted once in a terminal, while a Git Credential Manager sign-in dialog
still appears. An action answers 204, 200 with a note (nothing to
pull), 409 with the refusal's reason, or 502 with git's message (a ref's
`! [rejected]` line first, then an `error:` or `fatal:` line, over a hook's
`remote:` lines), which the panel shows inline; each re-reads the handle.
The drawer's reads parse git's stdout alone, so stderr warnings (CRLF
conversion) never corrupt them. The wide left area is reserved for a
future commit graph. There is no commit action.

The panels drawer's pooled-worktree card (`internal/wsdashboard/worktrees.go`,
served when the daemon has a `WorktreeSource`, else 404) reads `GET
/s/<reply-id>/worktrees`: JSON `{pool, worktrees, sizing}`, the session
project's `worktree_pool` and the pooled worktrees `worktree.list` owns
(path, profile, branch or detached, lease with holder and parent reply-ids,
acquire and last-activity times, quarantine, disk size), read when the
drawer opens. Sizes are measured off the request path (two walks at once,
cached 2 minutes); an answer with a size still unmeasured says `sizing`, and
`?wait=1` holds it until those sizes land (20 s at most). `POST
/s/<reply-id>/worktrees/cleanup` (body ignored) follows the composer's send
rules below and holds one message: a line in the page's language asking the
session to clean up unused worktrees, then the pool as text, cut at 48 KiB
with a `... N more worktrees` line (singular for one). The dashboard never
removes or releases a pooled worktree itself.

Every session page carries the session rail (`internal/wsdashboard/rail.go`,
`pageview_rail.go`): the listed sessions grouped by repository (or plain
folder) and worktree. It is one shared render (region `rail`, keyed by
language and theme, no reply-id) that each session stream sends beside its
page with a broker subscription of its own, so a session's change renders
the rail at most once for all open pages and no other session's page;
unchanged visible rail inputs reuse the render. The daemon retains each
session's snapshot, repository and last message in memory, refreshing only
sessions whose index revision or named session/snapshot/ring generation moved.
Explicit current-state queries such as the hiring roster still read through.
Clock-derived liveness is recomputed from those retained inputs. A transient
snapshot or ring read failure retains last-good presentation and keeps only
that session eligible for retry on refresh, even without another wake.
Rail passes are capped at one per second per shared language/theme view, with
a trailing pass so the last wake is not lost (`internal/wsdashboard/rail.go`). Streams opt into row deltas
with `railrows=1`: the first send on each connection is a full `region`
(`name: "rail"`), even when `h` holds the current hash. Later `rail-rows`
SSE events carry `{hash, order, rows: [{key, hash, html}]}`: the full row
order and only new or changed rows, keyed by reply-id. A changed grouping
shell or an uncertain row decomposition falls back to the full region;
without the opt-in, every rail update stays a full region
(`internal/wsdashboard/sse.go`, `Daemon.stream`,
`internal/wsdashboard/rail_rows.go:28-32,88-106`). The page also uses these
event names over WebSocket, reconnecting for a full rail if it cannot apply
a row patch (`assets/dashboard-stream.js:144-175,178-191,214-224`). A session's
repository comes from the registration's `git_common_dir` (ws-mcp's one
`rev-parse --git-common-dir` at first registration), else from its root's
`.git` on disk. The worktree rows come from `git worktree list --porcelain`
through the source's optional `RepoWorktreeSource` (pooled worktrees under
the `worktree_pool` roots show only while they hold a session), read only
while a page watches the rail display: on first use, for a newly shown
repository alone, and after changed Git metadata or the five-minute safety
deadline. The prior 3-minute checks remain; metadata never replaces mutation
admission, and pool configuration is re-resolved on complete reads. Explicit
refresh and opt-in visible resumption bypass the hint, including `POST /rail/refresh` (own Origin;
409 with no streaming page). Change counts come from the newest session
snapshot in the worktree; the rail never reads a working tree. Drafts,
stars, and collapsed workspaces are browser-local (`assets/rail.js`).
A linked worktree row that no pool root holds (the source's pools, the
default `<root>/../.ws-worktrees/<name>`, the legacy `<root>/.ws-worktrees`)
offers a delete to a browser on this machine (`railworktreedelete.go`):
`POST /rail/worktrees/delete/preview` answers the check (changes, a detached
HEAD's unreached commits, initialized submodules, lock, the sessions and
terminals in it, whether force is needed, and a token of that state); `POST
/rail/worktrees/delete` checks again and answers 409 with the fresh check
when it is refused (primary, pooled, missing, locked, a live session or
terminal, or a live retired Pi holder whose working directory is in the
checkout, even when its session row has ended or lacks a holder ID), needs force the submit did not carry, or was forced on a stale
token; else it runs `git worktree remove [--force]` from the primary and
keeps the branch. A viewer elsewhere gets 404. The retired Pi holder check
runs at preview, at final authorization, and again before the archive purge;
a holder inventory that has not finished scanning counts as occupied. Force
applies only to Git's own removal checks.
Ended sessions fold apart under each worktree while their registry directory
and session record exist, including beyond the index page's 24-hour window.
An eligible closed hosted lead offers `reopen` and an eligible Claude terminal
session offers `takeover` (`RailRow.Revive`). The takeover route checks whether
the terminal harness has exited. A retired Pi row opens its history without
a revival action or deletion countdown. `PruneRegistrations` spares the
directory while the runner may serve it. Other ended rows normally age out
after 7 days unseen.

On the served board and in the conversation's lead
replies, a file link renders as an action link (`data-wl="file"`, titled with
its repo-relative path) and an http(s) link is marked `data-wl="url"`: a
click opens a menu (open in new tab, open in system browser, open in native
app for an image file, copy relative or absolute path; copy URL for an
http(s) link), and Cmd/Ctrl+click opens a new tab. Every markdown renderer (the board, lead replies, tracker text) also
links a bare http(s) URL (a loopback or LAN host included) and a bare file
path (absolute or drive, two segments or more, or relative with a `/` and a
file extension; optional `:line[:col]`) outside code and raw anchors,
rendered as a written link to the same target would be. A file inside the
session's project root links `GET
/s/<reply-id>/file?path=<root-relative path>`, the file view, which serves a
regular, non-symlink file that still resolves inside the root after every
symlink (404 otherwise), to a loopback viewer and a LAN token holder alike:
an image inline, markdown rendered in the board's escaped mode with relative
links resolved against the file's own directory, other UTF-8 text as
`text/plain`, and a binary or over-2-MiB file as a page offering the path
copies. A preview card shows an HTML or SVG file inside the session's own
root in a sandboxed frame, through a 15-minute capability on
`/s/<reply-id>/fs/cap/`; for loopback and LAN viewers alike the capability route
allows non-dot gitignored files while enforcing `dotDenied`, root
containment, and a CSP sandbox, matching `fs/view`, and a file it
refuses previews as its source (`internal/wsdashboard/fs_capability.go`
states the rules). Static web cards retain `webCardDenied`: dot paths and
gitignored files are refused, and gitignore errors fail closed inside a
repository. A file outside the root offers the copies only, not the file view,
with two exceptions. A local viewer can preview a file linked anywhere on the
dashboard. HTML files also open in a sandboxed tab. Clicking the link sends
`POST /s/<reply-id>/fs/outside {"path"}`. The route answers only a loopback
request (`localViewer`), returning 404 otherwise, including to a LAN token
holder. It also requires a same-origin request (`sameOrigin`), returning 403
otherwise. There is no board or live-ring provenance check, so older messages,
user messages, tool output, and file mentions work alike. The POST mints a
15-minute capability for the linked file's folder. That capability is served
only to this machine on `/s/<reply-id>/fs/ocap/` and `/fs/oview/`. A volume
root, the home, a folder directly under either, or a path checked when the
daemon cannot determine its home grants the linked file alone. `~/.ssh`,
`~/.gnupg`, `~/.aws`, `~/.config/gh`, `~/.netrc`, and `~/.docker` stay denied
to agent-reachable local requesters (`daemon.curl` and `daemon.screenshot`
renderers, including cookie-free screenshot capability fetches) through
`fileViewer`, by written path, resolved path, or file identity. The ordinary
local owner can open those paths. Linux process environment files remain denied
to both. Capability serving re-checks the redeeming request's own `fileViewer`
policy, so a capability minted for the owner still refuses an agent's request
for a protected path. Below the granted folder, a dot-named path is refused
except for the linked file itself. A git-ignored file is served, matching the
in-root capability route for every viewer. Every read stays inside the granted
folder once resolved, and symlinked files are refused
(`internal/wsdashboard/fs_outside.go` states the rules). A card re-mints on
every load, and a tab whose capability expired lands on a page that re-posts
the mint. The other exception is an image
written as an absolute path in a lead reply, a board item field, or (through
the relay below) a topic body. A board image inside
the root loads through `GET /s/<reply-id>/image?path=<root-relative path>`,
which serves only an image-extension file under the same containment, and
any other image renders as its path, with that one exception: an absolute
image path outside the root (not a UNC or device path, image extension on
the name and on the file its symlinks resolve to) renders inline on the
image route and links through it (`data-out`), and the route serves it only
to a viewer on this machine (404 to a LAN viewer, token or not, and to a
request whose `Sec-Fetch-Site` is `same-site` or `cross-site`; absent,
`same-origin`, and `none`, a navigation the user started, are served), with
`Cross-Origin-Resource-Policy: same-origin`. Where such an image fails to
load (a LAN viewer, a missing file), the page puts its alt text and a
copy-only path link in its place, and its link offers the copies only; for
a viewer on this machine its menu offers open in new tab and open in native
app, not open in system browser. On a served page each topic body on the board
renders in its own sandboxed `srcdoc` frame (`allow-scripts allow-popups
allow-popups-to-escape-sandbox`, an opaque origin that sends no cookie). No
server response inlines an image as a `data:` URL: each file image in a
topic body, inside the root or outside it, stays path text marked
`data-relay` with its image route URL, and the frame element lists those
URLs as its own `data-relay`. The frame cannot load
that route itself (its opaque origin's requests are `Sec-Fetch-Site:
cross-site`, which the route 404s), so it asks the page by `postMessage`;
the page's relay handler accepts the request only from one of its own body
frames and only for a URL on that frame's list that is this session's image
route for an image name, fetches it same-origin (served only to a loopback
viewer when outside the root), and posts the frame an image `Blob`, which
the frame shows in the path text's place once it decodes. A LAN viewer's
fetch of an outside image 404s and the path text stays. The route streams
the file as is with an ETag of its size and modification time, and caches
a URL whose `&v=` matches that version as immutable. A loopback viewer is
also served a message attachment by its absolute path in a session's inbox
attachments directory, which the credential deny set otherwise refuses with
the rest of the daemon's state directory. The served board renders the 30 most
recently closed topics (with nothing waiting on the user) and a show-more
control; `GET /s/<reply-id>/closed?from=<index>&n=<count>` (from at least 1,
n default 30, at most 300) answers `{html}` with the next closed topics in
close order, rendered and framed as on the board, through the optional
`wsdashboard.ClosedTopicsSource`; a session without a board is 404. A finished lead reply draws its mermaid
fences; the reply still streaming keeps them code blocks. A finished lead
reply also keeps its inline HTML and SVG through an allow-list sanitizer: no
script, form, embed, or fetching element or attribute survives, and a raw
link or image follows the same link rule, so it renders as the same action
link or path text as its markdown form; the streaming reply, user messages,
and mail bodies show HTML as text. `POST
/s/<reply-id>/open {target}` opens an http(s) URL or this session's own file
view path in the host's default browser, and `{native}` opens an absolute
image path (inside the root or outside it, under the image rules above; the
file its symlinks resolve to is what opens) in the host's default app for
it, with the OS open command, run with no shell (`rundll32
url.dll,FileProtocolHandler` on Windows, `open` on macOS, `xdg-open`
elsewhere); a body names exactly one of them. It requires a
viewer on this machine (404 to any other, token or not) and an `Origin`
equal to the daemon's own, and the page offers the items only to such a
viewer. The live layout's
composer sends: `POST /s/<reply-id>/message {text, chips, topics, images,
refs, refNums}` holds the message in the session's inbox as its own held
message; sends never merge. `images` are new uploads `{name, data, n}` (base64,
sniffed as PNG/JPEG/GIF/WebP, at most 8 per held message), `refs` name files
a cancel returned, and `refNums` numbers them; the daemon writes the uploads
into the inbox's `attachments/` directory. The text names image `n` with an
`[Image #n]` marker, and the delivered message is the `<wb:answers>` block
of the board answers and topic notes (`wsinbox.AnswerBlock`), then the text,
then one `Image #n: <absolute path>` line per image. Numbers are per
message, as the draft numbered them: a turn that delivers several held
messages joins their texts, so the same `Image #n` can name a different
image in each, and each `[Image #n]` marker means the image of its own
message's lines. The page still reads the older `[image: <path>]` lines. `POST
/s/<reply-id>/cancel {id}` takes a held one back, answering `{text, chips,
topics, images, nums}`, and `POST
/s/<reply-id>/steer {id}` promotes a held one to steering, answering the
rewritten entry's new `{id}` (409 once the session has received it). The
adapter claims a steered message at the session's next tool boundary instead
of at the turn end. `POST /s/<reply-id>/interrupt` (body ignored) takes back
every held message, steered or not, and writes an interrupt entry in one step
under the inbox lock, answering `{held: [{id, text, chips, topics, images, nums}]}`
in queue order (steered first, then the rest), each shaped as a cancel's answer. All four require an `Origin` equal to the daemon's own,
and a session without a fresh adapter snapshot gets 409. `whiteboard.update`'s
`full:` line names the session's dashboard URL once its last nudge was answered,
and the page path otherwise. The URL never carries a login code, because tool
results land in transcripts; a browser without the localhost cookie gets the
login gate, whose clipboard button mints the single-use link out of band when
the host has a native clipboard writer.

The daemon creates one tracker host (`wstrackerhost.New`) before it starts
serving, shared by the tracker's background poll and the tracker routes, and
never a second; a host that could not be created still goes in, so every
tracker route answers 503 with its (redacted) error and the page's "+ store"
dialog shows it. The routes, JSON in and out with errors as `{"error"}`:
`GET /tracker/stores` (`{stores, rev}`), `GET /tracker/stores/<id>/view`
(`{view, seen}`; the view adds `html {items, comments}`, item bodies and
comment texts rendered as markdown under untrusted-text rules: only http(s)
links and in-page fragments become anchors, tags stay text), `GET
/tracker/stores/<id>/search?q=` (`{ids}`: the items passing the tracker
search grammar, `wstracker.ParseQuery`, the one `tracker.query`'s `q` takes;
a malformed query is 400 with the message the Items panel shows), `POST
/tracker/stores/<id>/dispatch {events}` (origin forced
to `human`, `"$N"` names the batch's Nth event; a refusal is 409 with
`refusal {index, type, reason}`), `POST .../check` and `.../sync` (a report; an
unreachable remote is `offline: true`, not an error), `POST .../seen {badge,
read}` (204), `GET`/`POST /tracker/profiles`, and `POST /tracker/register`.
The editor routes: `POST .../render {text, attachments, wiki}` (an editor's
preview through the view's renderer; `wiki` names a wiki whose tree images
also show), `POST .../attachments?name=` (raw image bytes staged for a later
write) and `GET .../attachments/<sha256>` (the bytes, magic-byte typed). The
wiki routes over the store's `refs/heads/wiki/<name>` branches: `GET
.../wiki` (the list), `GET .../wiki/<name>/pages`, `GET
.../wiki/<name>/page?path=` (content plus the commit a save sends back as
`base`), `POST .../wiki/<name>/save` (an edit; a merge conflict is 409 with
`conflict {path, kind, reason, base, theirs, oursText, theirsText}`, a
refused edit 422), and `GET .../wiki/<name>/attachments/<sha256>`.
An unknown store id is 404. Every POST requires an `Origin` equal to the
daemon's own and a body under 256 KiB, and runs to completion even when the
page closes mid-request. Every string a route returns has credentials
redacted. The tracker revision bumps after a route's write (and after a
check or sync, even a failed one), after the daemon's first poll round and
each later round that changed something (`wstrackerhost` `StartPoll`,
`PollOnce`), when the 10 s store watch sees a write by another process, and
when a reload that a page read stopped waiting for lands with a view other
than the one that read was served (`now` aside): a page read waits at most
500 ms behind whatever holds the store's lock (a wiki save, another
process's write), or a slow reload, then serves the last folded state
(`ViewWithin`). A check or sync holds that lock only for its local steps:
its fetch and push run under the store's network lock (`net.lock`), which
only a read of an attachment not yet fetched waits for, with the same
500 ms bound. The daemon's tracker git
runs resolve the git executable once per `PATH`. Both pages' SSE streams send `event:
tracker` with `{"rev": N}` when it differs from what that stream last sent
(once on connect too), and the page re-reads.

The daemon also hosts headless agent conversations (`internal/wsagent`, wired
in by `cmd/ws-mcp/dashboard.go`). Each conversation starts from a named profile
in `agent.profile.<name>`. The whole object resolves through the conversation's
working root at project, repo, or global scope. Repo scope may set neither
`mcp_servers` nor `plugins`. The built-in `tracker-support-claude` profile
can be replaced as a whole by a profile of the same name. Its
`instructions` value `builtin:tracker-support` names embedded text.
The profile allows the `Agent` tool as its only built-in tool, so it may spawn
subagents: Claude applies the launch's `--tools` and dontAsk allowlist to
them too (a subagent type whose every tool is outside it is refused), and
its system/init reports the tool as `Task`, which the init check accepts
for `Agent`. Claude runs such a subagent as a background task: the
runner maps its `task_started` and terminal `task_updated` /
`task_notification` lines to a snapshot subagent (running, then done or
failed; failed too when the process ends first), which drives the
conversation's subagent badge, and drops the subagent's own
`parent_tool_use_id` lines from the lead's reply and batches. Each
conversation is a dashboard session (registration, snapshot, ring, inbox)
whose page shows it like a lead session. Its routes, behind the same access
guard: `GET /agents` (every conversation's state), `POST /agents {profile,
root}` (open one), `GET /agents/<id>`, and `POST /agents/<id>/send {text}`,
`/interrupt` (answers the held text it took back), `/stop` (ends the
process; the next send resumes the backend session), `/close` (ends the
conversation for good; later writes get 409), and `/settings {model?,
effort?}` (from the next turn). Every POST needs a JSON body
(`Content-Type: application/json`) and either no `Origin` (a client on this
machine) or the daemon's own, so no other web page can drive an agent. After
a daemon restart or replace, process continuity follows the ownership matrix
in Daemon replacement and process ownership below.

An attached ws-mcp gets
`WS_MCP_ALLOWED_TOOLS` (the profile's ws tools) and `WS_MCP_NO_DASHBOARD`,
and no mailbox identity. Its command is Python plus the selected build-owned
package's staged `bin/ws-mcp-launcher.py serve --stdio`, never the daemon's
staged executable as a stdio server.
The built-in global-only `hosted.plugin_package` key (`config.tune`, values
`ws` or `wsflow`, fixed default `wsflow`, visible with no-agent) selects the
whole package for hosted Claude leads and this attached MCP. Each process
start reads the setting; running and holder-reattached processes stay unchanged.
Both packages come from the daemon's embedded inputs (or its explicit process
source override), never a connected plugin root or registry. An invalid
hand-edited selection warns and uses `wsflow`; missing/corrupt build inputs
refuse the launch. Non-hosted connections keep their own package identity. The launcher's interpreter (`WS_MCP_HOLDER_PYTHON`) is reused
when known, else `python3` on PATH (Windows: `py -3` fallback). The conversation's
root overrides `WS_MCP_PROJECT_ROOT` in that command's environment, keeping
proxy mode's exact arguments and preventing the daemon's lead root leaking
into the worker. A proxy-hosted worker still uses its capability token for
nested `agent.*` calls and authorized legacy Pi history reads.

A spawned conversation (`internal/wsagent/spawn.go`) is a non-lead
conversation another session opens with its first message (`Runner.Spawn`:
profile, root, optional cwd, model, effort, label, and parent `{kind,
reply_id}`) and steers by its id; its record keeps `cwd`, `label`, and
`parent`, and it is unlisted like a support conversation. Each turn settles
once: done, failed (the harness's error, its process ending under it, or a
process that could not start or take the message), or interrupted (an open
turn the next daemon cannot recover because its holder/process is gone,
or it ran without a holder; the record's `turn_open` marks it). A daemon
replace lets a surviving holder continue its turn. A settle of a
conversation with a parent goes to the runner's `Options.Report`; closing
one settles nothing.
`Runner.Wait` waits for a turn that took every message sent before the
wait (a message the page cancelled before a drain counts for no turn, and
a slash command's turn covers none of the text drained behind it); the
last reported turn is kept in the record (`last_turn`), so after a daemon
restart a wait on a conversation that settled before it answers at once.
`Runner.Watch` reports each change of a conversation with a parent.
A spawn records its `tier` (`SpawnSpec.Tier`, `Record.tier`).

In 0.52, `claude.exec_cutover_enabled` defaults to true in both ws and wsflow
for hosted Claude leads and spawned workers. Set false to opt out. The native
removal switch, verified Claude Code version, trusted binding, and worker
`exec.shell` allowlist conditions still apply; config read errors keep native tools.

#### Legacy Pi compatibility

0.52 is a T3 upgrade. A 0.51.2 launcher reading the shared 0.52 daemon's
`/health` refuses the newer minor and tells the operator to update the
plugin and restart the session. The daemon also checks the protocol and
major.minor on a versioned `/mcp` hello before accepting the connection.
Update the installed `ws` or `wsflow` plugin in each affected harness to
0.52, then restart each affected harness session so its launcher and skill
shims load the update. A reconnect from the old session still uses its
older launcher.

The daemon keeps the `ws-pi-bridge` initialization identity and two hidden
legacy history reads (`pi.list`, `pi.transcript`) out of `tools/list`
(`internal/mcp/pi_tools.go`). Authorized callers can use `pi.list` for their
own recorded Pi children and `pi.transcript` for a child's retained transcript;
these reads work without the retired `dashboard.pi_spawn_enabled` setting. In
0.53, the four legacy execution refusal stubs (`pi.spawn`, `pi.send`, `pi.stop`,
`pi.wait`), their worker-token routes, and the Pi-specific refusal branches in
`session.request_hire` were removed (unknown tool / normal harness admission);
v0.53 also rejected standalone `pi.<tier>` call tokens, which is now superseded
by the active `pi-rpc` alias below. Current worker operations use `agent.spawn`,
`agent.interrupt`, `agent.list`, `agent.tiers`, and `mailbox.send`.

Today, genuine explicit `pi.<tier>` tokens and explicit `pi` harness inputs
alias to the active `pi-rpc` runtime (`wsconfig.DirectTierToken`,
`wsconfig.DirectTierHarness`), while wire requests and saved configs remain
canonical `pi-rpc` / `pi-rpc.*` and UI labels display `Pi` / `pi.*`
(`WsBundleBadge.displayHarness`, `WsBundleBadge.displayTierToken`). By
contrast, stored `pi` tier pointers, aliases, and bundles continue resolving to
`werk` at runtime under werk's availability check, and persisted
dynamic-classifier and companion `pi.small` selectors retain their static/auto
fallback without load-time migration. When the werk slot is unset, the resolver
uses a stored Pi model only if its ID exactly matches the OpenRouter catalog.
Stored Pi records, profiles, and routing values remain readable. Retired Pi
conversations show as ended. The startup sweep leaves live legacy holders to
exit on their own, including orphan holders. Revival, wake, handoff, and
legacy standalone Pi execution remain retired.

##### Retired Pi history

Before retiring a Pi record, 0.52 commits a copy to
`<daemon state>/retired-pi-history/<reply-id>/`. It preserves `agent.json`
and, when present, `registration.json`, `snapshot.json`, `ring/`, and the
daemon-owned `pi/session.jsonl`. On startup, 0.52 refreshes changed archives
from surviving sessions and keeps archived components missing from the
live directory. It combines archived and surviving ring entries within
the existing ring retention limit. A complete copy stays recoverable
during refresh. The archived JSONL keeps later appends through a hard link
where supported. Other filesystems keep a copy from the last archive snapshot.

During a matched v0.51.2 rollback, the old pruner walks only `sessions/`
and can remove aged, retired sessions that lack a terminal owner (v0.51.2
`internal/wsdashboard/registry.go:386–425,461–472`). On return, 0.52 can
recover the Pi history it last saw before rollback. History written by
v0.51.2 during rollback follows v0.51.2 retention. On startup, 0.52 restores
missing session directories from the archive and retires restored open
metadata again. Recover an existing partial session directory manually from
the archive, or explicitly purge it. The 0.52 seven-day sweep leaves
retired Pi session directories and archives in place.

When you delete a checkout from the dashboard, 0.52 commits pending Pi
history deletions before removing their archives and running
`git worktree remove`. If archive removal fails, the dashboard returns
HTTP 503. Retry deletion on the same checkout, even if its session row has
disappeared. Startup honors the committed deletion and skips restoring or
refreshing that archive. If Git fails after archive removal, the live
session directory and pending deletion stay available for retry. Successful
purge removes the live session directory and clears the pending state once
both copies are gone.

#### Worker mail and delegation

Mail to a spawned child's address (`id:<reply-id>`, as `agent.spawn`
returns it) is ordinary `mailbox.send` to that reply-id queue in the
memory-first store: one restore-ring line per send and no `mailbox.json`
while the daemon runs, with the usual history and reply-id handling. The
runner watches every spawned child's mailbox (`Options.Mail`, the daemon's
`LeadMailbox` in `internal/mcp/lead_mail.go`), awake or asleep, and claims
what arrives. At claim time, the daemon derives the local sender's relation
from the `Record.Parent` lineage and prefixes the body with
`[relation: parent]`, `[relation: child]`, or `[relation: peer]`. Remote
senders use `[relation: remote]`, `[relation: remote-owner]`, or
`[relation: remote-room]`. The relation has no `Envelope` field. System mail
carries no relation header. A running turn takes
the mail as a steer when the harness's catalog profile does not grade steer
`unsupported` and the process has a steer handle. A child's steered mail
is held like a steered report, so its turn's report covers it. Otherwise the mail waits in `Record.Mail` for the
next turn. Mail to a sleeping child wakes it, ignoring the width cap, and
resets its waiting clock (`LastActiveAt`); a refused wake keeps the mail and
tells each sender once (`Options.WakeRefused`, posted as `agent:<id>`
system mail). Each intake-fed
server watches the runner and feeds the owning lead's recursive spawn tree
(linked to each child's page) into its live state;
a live session the server creates, or one an adapter resets, gets its open
descendants' rows again, so they come back after a reconnect. A dashboard-hosted
lead instead gets those rows from its runner-owned snapshot writer, including
after daemon replacement; hosted intake remains off. Descendants nest under
their spawner through ordinary `parentId` links. When a harness also reports the
same conversation (its reply-id or native conversation id), the snapshot keeps
one daemon-owned lifecycle row with the harness's activity and telemetry. An
intake-only session whose dashboard feed is off gets no row.
The composer's subagent badge opens the agents popover over the conversation;
it stays visible but muted with no running agents, even on a non-live
session. Escape or a click outside closes an unpinned popover; a pin is
browser-local and reopens it on the next load, and close unpins it
(`assets/dashboard.tmpl:239-250`,
`assets/dashboard-composer.js:1459-1464,1483-1489,1525-1565`).

A spawned worker delegates through the daemon's capability-token route
(`internal/wsagent/children.go`, `internal/mcp/agent_tools.go`). The daemon
owns the tree. Current `agent.*` calls and legacy Pi history reads share
this route.

- **Token.** A spawned conversation with a parent and a recorded tier gets a
  token when its profile allows delegation tools. The attached ws-mcp reads
  the token from `WS_MCP_PI_TOKEN` and the daemon's loopback base URL from
  `WS_MCP_PI_ENDPOINT`. The runner sets the endpoint before start.
  The token is drawn at every actual process launch and void once that
  process ends or the conversation closes. A holder-backed worker keeps it
  in its record; the successor restores it only after checking the recorded
  holder association, so reattachment does not revoke a surviving worker's
  ability to call delegation tools. A conversation opened through `POST /agents`, or
  spawned with no tier, gets none. Its session key stays a parent-less
  delegate key: the token authorizes delegation tools alone, so
  every other lead-only tool stays refused.
- **Forwarding.** A ws-mcp with no runner and both variables set forwards
  worker operations and authorized legacy Pi history reads. The token scopes
  the route to the caller's children. Forwarded calls rediscover the current
  daemon endpoint.
- **Cwd and limits.** A nested spawn defaults to the worker's working
  directory and resolves relative paths there. The lead is depth 0 and the
  tree is capped at depth 4. `agent.spawn` allows up to 99 awake direct
  children per spawner.
- **Close.** Closing a conversation closes open descendants deepest first.
  A worker's idle timeout stops its process and puts the conversation to sleep.
  A forced `worktree.release` closes the conversations bound there and ends
  their processes (holder stop: graceful, then killed) before it persists the
  closure; a stop that fails keeps the closure with its holder, which still
  counts as occupancy until a later daemon with a complete holder inventory
  ends it (`wsagent/dead_binding.go`). A spawned non-lead conversation with evidence
  that its worktree was removed (a bound checkout's directory, `.git` entry
  or admin directory gone, or its root or working directory gone from a
  parent that still exists and inside no live bound checkout) is closed at
  startup and refused at any later start or wake, so a removed worktree is
  never repopulated (`goneBinding`, `wsgit.CheckoutRegistrationGone`). A
  missing subdirectory of a live checkout, or a path on an unreachable
  volume, is not evidence: that start fails and can be retried. An emptied
  directory that still exists but has lost its `.git`, and a worktree of an
  in-repository pool removed while no daemon ran, cannot be told apart and
  are not caught. `worktree.remove` refuses, before it touches
  files or Git state, while any bound conversation occupies the worktree (an
  open binding, or a released one whose process still lives), naming each
  one's address, state, holder, PID and cwd; a daemon that cannot answer
  fails it closed.
- **Worktree removal.** After its checks and `pre_remove` hooks,
  `worktree.remove` renames the checkout into `<pool root>/.trash/` and the
  worktree's admin directory into `<git common dir>/ws-worktree-trash/`
  (same-volume renames, O(1) on the request path), then deletes both on one
  background goroutine (`mcp/worktree_trash.go`). A failed checkout rename
  (on Windows, a process outside ws with a file or working directory open
  inside it; or a cross-volume pool) changes nothing; a failed admin rename
  moves the checkout back, and a failed move back names both paths. A locked
  worktree is refused before the hooks. Entries a process left behind are
  retried by a background sweep of both trash directories on the first
  `worktree.*` call or dashboard rail read per repository in each process,
  then at most every 30 minutes; a sweep skips entries younger than one
  minute (a concurrent remove's rollback window, read from the entry name)
  and deletes at most 32 per directory. It also keeps a pool trash entry
  whose `.git` names an admin directory still under `worktrees/` whose
  registered path has no checkout (the failed-move-back case), until it is
  moved back or the registration is pruned. Pool scans (`worktree.list`,
  `worktree.acquire` reuse, the stale nudge, the dashboard pool card) skip
  `.trash/`, and release and remove refuse paths in it. A path under an
  owned pool root that is no longer a registered worktree (git unregistered
  it but could not delete its directory) is resolved from the calling lead's
  repository by filesystem path and cleaned up through the same trash, under
  the pool acquisition lock, only when it holds directories alone (no file,
  `.git` entry, symlink or junction, and is not one itself); the pool root
  and `.trash/` are refused.
  Waiting children expire after `agent.child_waiting_days` (default 15),
  measured from their last activity.
- **Keep-awake.** With the global-only `agent.keep_awake_during_turns` on
  (default false), the runner holds one idle-system-sleep assertion while any
  conversation instance has a live turn (`wsagent/keep_awake.go`,
  `internal/wsawake`). A turn counts from admission, before its send, through
  tool calls, approvals and retries, to its end, transport loss, close,
  hand-off or shutdown; a standalone prompt counts during its send and a
  native `/compact` until its command settles. A rejoin keeps the membership
  it had while replaying and then publishes what the replay rebuilt. Queued
  input, idle processes, terminal sessions and exec jobs never count. The
  daemon reads the value after publishing its endpoint and rereads it on the
  companion-changed invalidation (`config.tune` set or reset) and on a
  settings write. One worker goroutine makes every OS call: `caffeinate -i -w
  <daemon pid>` on macOS, `SetThreadExecutionState` on one locked thread on
  Windows, nothing elsewhere. A failed assertion is logged once and retried
  only at the next activation.

The runner also hosts lead sessions. A headless Claude Code, agy, or Codex
process that loads the user's own harness setup (no profile allowlist or
plugins of the runner's; a Claude lead gets one appended daemon-written
instruction file with its session key and the `workflow_manual` instruction,
so a machine that blocks some plugin hooks still teaches it), started from
the corresponding built-in lead profile. The daemon also hosts werk leads
in process.
`POST /agents` refuses a lead profile; a lead is spawned
by `POST /agents/leads {root, harness: <registered lead harness>, provider?, model?, effort?,
permission_mode?, plugin_isolation?}` (201 with the state; `root` must be
inside git, since the session key is minted at the canonical root).
`plugin_isolation` accepts `default` (the default, replace ws only) or
`isolated` (bundled plugins only); a Claude lead ignores it.

For `harness: "werk"`, supply a `model` ID for the selected provider. The
`provider` selector defaults to `openrouter` and also accepts `openai`
(Sign in with ChatGPT) or a configured `local/<name>` (see [Provider
credential store](#provider-credential-store)). Omit `effort` to use the
built-in profile's unset reasoning effort. The default permission mode is
`full-access`; `read-only` and `workspace-write` are also supported.
Werk's `default` isolation loads the normal skill roots. `isolated` uses
only enabled bundled skills, including on reopen. The daemon mints the
lead key at the canonical root and binds the tool session to the werk
conversation, its working directory, and its authority in process. A werk
lead has no harness PID or OS holder.

Differences from a support conversation:

- **Process.** An external harness runs under a session holder (`internal/wsholder`,
  pipe mode), not as the daemon's child, so it outlives the daemon. The
  record (`agent.json`) keeps the holder id, the harness PID, and the last
  holder record sequence applied. A starting daemon rejoins each lead's
  holder, replays its ring up to the holder's current sequence, and applies
  only records past the recorded one: no entry is written twice, and a
  permission prompt that waited across the restart waits again. It never
  starts a `--resume` process while the holder's process runs. A lead holder
  no conversation runs under is ended after the first scan, subject to the
  legacy Pi holder guard. The hosted session's launcher restarts the daemon
  on ws-mcp reconnect (Daemon-Hosted MCP below).
- **Identity.** The daemon mints the session's lead key at spawn and writes
  the registration itself (`hosted: true`, `host_pid`), heartbeats it, and
  end-marks it at close. An external harness gets `WS_HOSTED_SESSION`,
  `WS_HOSTED_SESSION_KEY`, and `WS_HOSTED_SESSION_ROW` (Environment below);
  a Claude lead's appended instruction file (`instructions.md`) is a second
  route for the key; the daemon's own `CLAUDE*`, `WS_MAILBOX*`, `WS_MCP_*`, `WS_RSRC*`,
  `WS_HOSTED_*`, and `WS_PI_*` variables are not passed on. A ws-mcp that is
  not the hosted harness's never writes, heartbeats, removes, or end-marks a
  row that carries `hosted: true`, whatever key it is given.
- **Prompt.** Each launch (a resume included) of a Claude, agy, or Codex lead
  appends `<session dir>/instructions.md` to the harness's own system
  prompt (Claude `--append-system-prompt-file`, agy's
  `_meta.antigravity.systemPrompt.append`, Codex `developerInstructions`): the session key, and the
  workflow manual the daemon renders for it as of that launch (the daemon's
  `LeadManual`, the same render as `workflow_manual` on the session's own
  connection). A failed render leaves the key sentence alone and is logged.
  A session under the subagent-removal policy (a lead or an `agent.spawn` worker) whose backend catalog names a
  native subagent tool for its role also gets a line never to use that
  tool and to delegate through `agent.spawn`/`mailbox.send`
  (`Runner.subagentSteer`); a worker gets it after its key sentence. A lead
  of a backend with `PreferNativeSubagent` (agy) gets a native-first line
  instead, whether or not its catalog names the tool: its native subagent
  explores without ws tools at the harness's default model (a tier-specific
  question goes to a read-only `agent.spawn` subagent at an external-harness
  tier), rendered playbooks and ws-tool work go to `agent.spawn` with the
  rendered tier passed as returned (a role tier may end on agy, which is
  allowed; the Antigravity terms risk steers it to an external fixed tier
  such as `claude.small` when another harness fits, never a harness prefix
  before a role tier), and a native subagent is one-shot.
- **Playbook commands.** A backend with `PlaybookCommands` (Claude, agy)
  hosts leads with no ws skills: the lead's connection (not a worker's)
  renders under the `ws` server's names whatever package the daemon
  serves, a `{{ns}}:lead-*` skill reference renders as the `/lead-*`
  dashboard command, and delegation renders as `agent.spawn`. Its prompt
  says what a `/lead-*` reference is and, when the manual rendered, keeps
  it as the only copy: for fresh state, and in place of `/lead-revive`, the
  lead calls `workflow_state`. The runner adds the package's
  self-preloading lead skills (`wsrsrc.PreloadCommands`, read once per
  runner, a failed read included, the workflow manual's own left out) to
  the lead's command list whenever its conversation opens or its harness
  reports a list, replacing a harness command of the same name and any
  earlier runner's entries. Running one sends the
  playbook the daemon renders for the lead's key (`RenderLeadPlaybook`, the
  same text as `playbook.read` on its connection) as the turn; a failed
  render sends a pointer to `playbook.read`. The page's user entry stays the
  typed line.
- **Backend descriptor.** What differs per harness here is data on the
  backend's `BackendRegistration`, read through the conversation record's
  `Backend`; common code names no backend. `ManualHarness` is the harness the
  lead's manual renders under (for example, claude, agy, or codex);
  `PlaybookCommands` is described above. `PreferNativeSubagent` (agy only)
  selects the native-first prompt line above and, for text the hosted lead
  executes itself (`workflow_manual`, `playbook.read`, the playbook-command
  render), native-first terminology: `ExploreAgent` names its native
  subagent, `SpawnIdiom` names `agent.spawn` with the same tier rule as the
  prompt line (`nativeFirstTierRule`, `internal/mcp/playbook_terminology.go`),
  and the continuity tip names `agent.spawn`'s subagents.
  For that lead's workflow manual, the renderer also rewrites three rendered
  sentences (`nativeFirstManual`; plain text, not declared variables, so the
  resource and caller-context validation are unchanged). The exploration
  bullet loses the "tier the question needs" suffix. A rendered delegate is
  spawned through `agent.spawn` with the returned path and the rendered tier
  (no model/effort bindings, which `agent.spawn` does not take), and the tier
  line states the tier rule. agy-to-agy restraint is this prompt only: agy
  adds no harness-specific count or tier limit, while the generic depth,
  nested-tier, and width limits of every `agent.spawn` still apply.
  `playbook.render` output is unchanged for every caller: a rendered
  delegate runs on another process.
  `CallFallback` opts hosted lead connections into the compact `call` tool
  and a generated callable-tool index appended to their workflow manual.
  Only agy sets it today; ordinary plugin/stdio connections, other hosted
  harnesses, and every worker neither list nor accept `call`. This is a
  boolean for clients that may hide tools for any reason, not a size cap:
  agy drops definitions over 1,500 B including its 39 B description prefix;
  other clients may cap tool count. The independent listed-definition test
  cap is 1,450 B. The index uses the same permission- and role-filtered set
  as `call` list/schema discovery, with advertised names and the first
  sentence of each description. Runtime catalogs omit this conditional
  tool from their default connection surface.
  `ToolNameScheme` is how its connection's `tools/list` spells ws's dotted
  tool names. agy's `sanitize` scheme writes `tickets_query` for
  `tickets.query`. agy adds `mcp_ws_` itself and the Anthropic API refuses dots.
  A call by alias maps back to the canonical name first in
  `callTool`, so allowlists, the session-key rule, and dispatch see dotted
  names; the dotted name stays accepted. The alias table refuses a collision
  when it is built. Workers identify their own record with
  `WS_MCP_AGENT_SESSION_KEY` in the attached MCP environment; this selects
  spelling, code-mode configuration, and discovery identity only; never the
  hosted lead's implicit-key rule or authority.
  `WorkerCapable` and `WorkerProfile` admit worker tiers; `WorkerHTTPMCP`
  selects HTTP attachment. Claude uses HTTP.
  **agy workers accept callers from every harness.** Antigravity's
  [Terms, Clause 6](https://antigravity.google/terms/) (verified December 1,
  2026; Last-Modified `Tue, 01 Dec 2026 02:52:21 GMT`) permits supported ACP
  wrapping of the unmodified harness, calls as a tool or subagent from another
  harness, headless CLI use, and supported customization (agents, MCP servers,
  skills, rules, hooks, plugins and prompt extensions). ws launches the
  official `agy acp` runtime and leaves its own agent loop in control.
  Credentials and entitlements must stay inside that official runtime;
  extracting tokens for external use, modifying or bypassing the runtime,
  using it as a raw model proxy for an external agent loop or inference
  backend, and sharing, pooling or reselling individual entitlements remain
  prohibited. Violations may suspend Antigravity access, with an appeal path;
  Clause 6 explicitly excludes impact on the broader Google account.
  The older FAQ's consumer-plan account-rotation warning is not a prohibition
  on supported ACP wrapping. Automatic companion tier selection still excludes
  agy as a conservative ws policy; explicit companion selection and supervisor
  checks remain available. Automatic quota-exhaustion account-slot failover
  is removed across all harnesses, leaving manual and pending slot switches
  intact. A 429 or usage-limit notice leaves the current and queued account
  slot unchanged. A hosted lead schedules a same-slot delayed retry
  (`agent.quota_continuation`) when enabled except on manual-only pauses, while
  a failed worker turn sends a single exhaustion report to its parent
  (`quota_hop`). On agy, 403, auth, suspension, and revocation errors remain
  terminal and never trigger continuation or stall retries.
  No caller-backend restriction applies to agy spawn tiers, aliases, graph
  routes, bundles, profile-based creation, wakes or holder rejoins. Existing
  spawner stamps remain provenance, not agy admission requirements. The
  generic restricted-backend registration option and holder retirement path
  remain available without a shipped backend enabling them. Worker
  authority, ownership matching, exec cutover, stall watchdog, unmanaged-slot
  refusal and the probe latch retain their existing checks. All ACP worker
  handshakes identify the ws daemon version. Permission answers select only
  `allow_once` or `reject_once`; a missing once option never escalates to an
  always decision, including reused ephemeral sessions.
- **No ws plugin (Claude).** A Claude lead loads no ws bundle: the installed
  `ws` and `wsflow` plugins are turned off for the launch (`--settings`
  `enabledPlugins`), its ws-mcp is the `--mcp-config` server `ws` (no
  `--strict-mcp-config`, so the user's own servers still load) with an
  `--allowedTools mcp__ws` rule, and a launch with no ws-mcp at all is
  refused. Its ws tools are `mcp__ws__*`, not `mcp__plugin_<pkg>_<pkg>__*`,
  so user permission rules written for the plugin names do not match them.
- **Claude account-slot authentication.** Ordinary implicit default Claude
  launches (slot-less or inherited default, including ephemeral, summary, and
  web-research calls) remain CLI-managed so environment-only authentication
  works without a credential file. Web research inherits the owner or active
  slot even under explicit harness routing, with no explicit default account
  request. Warm ephemeral pools separate implicit and explicit Claude defaults
  so reuse never bypasses preflight. Named Claude slots, pending targets,
  explicit default selections, explicit default ephemeral requests, and
  inherited or explicitly routed named-slot web-research calls run credential
  preflight before switching or launching, without redirecting missing named
  slots to the default home. For the Claude default slot, the platform Keychain
  bypass applies only when `platformClaudeKeychain()` is non-nil (macOS) and
  `<defaultConfigDir>/.credentials.json` is absent (`fs.ErrNotExist`), so
  Windows and Linux (and macOS when `.credentials.json` exists) validate the
  disk file directly, while named slots still check `.credentials.json` or
  their slot-scoped Keychain item. Preflight inspects `claudeAiOauth`
  (`expiresAt` accepts numeric or quoted epochs normalized to milliseconds and
  RFC3339Nano strings) and rejects when both `accessToken` and `refreshToken`
  are empty or when `accessToken` is expired with no `refreshToken`, while a
  non-empty `refreshToken` (including refresh-only payloads) or an
  omitted/unknown `expiresAt` remains ready. A failed check rejects a manual
  Switch Now before mutating the slot, pending target, cursor, or session
  (including processless direct bindings), while authenticated switches keep
  Path 2a transcript migration and `--resume` with Path 2b fresh-session
  fallback after migration or resume failure or post-resume auth rejection.
- **Codex app-server.** A hosted Codex lead uses one sustained `codex
  app-server` under the existing holder, with thread/start or thread/resume
  and thread.cliVersion as the catalog version. It shadows the installed
  plugins' `ws` and `wsflow` MCP servers with required HTTP entries, with
  the bearer token only in the child's environment; skills and the user's
  hooks remain enabled. `agents.enabled=false` removes native subagents;
  delegation is through `agent.*`.
  An `agent.spawn` worker (`agent-worker-codex`, tiers `codex.<tier>`) uses
  the same start with no holder and no lead spec: the
  runner sets `StartSpec.PermissionLevel` from the child's authority.
  Workdir-write authority runs in the `workspace-write` sandbox with approval
  policy `on-request`, which `WorkerAutoApprove` answers and traces; full
  authority uses the `danger-full-access` sandbox with the same approval
  policy; read-only runs in the native `read-only` sandbox with policy
  `never` on `thread/start` and every `turn/start`, so Codex refuses
  an escalation itself and nothing reaches the auto-allow. Both are
  advisory: the sandbox does not confine a user-config MCP server shell, and
  a worker's sandbox is not changed after spawn.
  Send, steer, interrupt, next-turn model/effort and native sandbox mode
  changes, and `/compact` use app-server controls. Approvals stay binary:
  allow accepts, deny declines, permission grants last one turn; session
  grants, policy amendments, cancel and elicitation persistence are not
  offered. User-question requests get a chat-only error. Output is scoped
  by thread and turn, so late interrupted items cannot finish newer work.
  After a lost holder ring, thread/read recovers status and final output
  before held input is released. Native reply identities in the existing
  conversation-ring `source` member prevent already-persisted replies from
  being appended again; they are read once at reattach, not per message.
  Missing aggregate background telemetry stays unknown, never known zero.
- **Key rule.** On a hosted lead connection, a tool call that omits
  `session_key` (or leaves it blank) runs with the connection's key when the
  tool declares one; an explicit key must be the connection's own or the
  key of one of its descendant sessions (a runner conversation whose
  `Record.Parent` chain reaches the lead), and any other is refused naming
  the rule. A key a `ferrule` call minted under the hosted key has no runner
  record and is refused. Child and non-hosted connections are unchanged.
- **One holder.** A conversation is the daemon's or a terminal harness's,
  never both, and the registration row says which. The adapters report the
  harness conversation at login (`ferrule`'s unadvertised `harness_session`
  and `harness_cwd`, stored on the key record as `harness`,
  `harness_session`, `harness_cwd`; the directory is the harness's own, not
  the record's root), and a terminal ws-mcp writes its harness process on
  its row (`harness_pid`). Neither PID makes a session live; each only
  refuses a change of holder. A terminal re-login (`relogin_session_key`)
  to a key whose row is hosted is refused with the marker
  `hosted-session-held` while the row's process may run: `host_pid` alive,
  or no `host_pid` on a row that is neither `host_stopped` nor ended (a
  spawn under way). The adapter then stays keyless and shows the refusal
  instead of minting. The hosted harness's own login (the hosted flag, or a
  harness PID equal to `host_pid`) is accepted. Any other re-login to a
  hosted row takes it: the row becomes the terminal's (`hosted` cleared,
  `harness_pid` set), and the daemon lets the session go when it next reads
  the row - its record is marked `handed_off_at`, its mail watch and
  heartbeat end, mail it had claimed and not delivered goes back to the
  key's reply queue, and no later daemon start serves it. The daemon reads
  the row under `registration.json.lock` before every row write, mail
  claim, and spawn, and the login takes the same lock, so the two cannot
  both decide they hold the session. An accepted re-login to a row that
  is not hosted marks it at once as the terminal's (`harness_pid`, no
  `ended_at`, a fresh heartbeat), whatever the session's dashboard key
  says, so a row left ended (by an earlier run, or by a hand to the
  terminal) never reads as free for a takeover while that harness runs. A
  terminal ws-mcp whose dashboard key
  turns off leaves such a row in place (its directory holds `agent.json`)
  rather than removing it.
- **Moves.** Three control routes move a lead between the daemon and a
  terminal, each one step under the row lock and each behind the trusted
  gate for every id (`internal/wsagent/handoff.go`):
  - `POST /agents/<id>/takeover` makes the terminal session `<id>` a hosted
    one. The daemon finds its lead key by the row's root and reply-id
    (`AgentKeyStore.LeadSession`), keeps that key (no mint), and resumes
    the conversation its key record names on the next input or mail:
    Claude resumes with `--resume <harness_session>` in `harness_cwd`.
    The record preserves the working directory for later starts. Takeover
    refuses with 409 while the terminal harness may run. It requires an
    eligible terminal harness, a lead key with a recorded conversation,
    and a working directory that still exists.
    A ws-mcp that outlived the session's harness re-reads the row under
    the lock before each of its row writes and stops writing once the row
    is hosted.
  - `POST /agents/<id>/handoff` **(Deprecated — scheduled for removal in
    `261124-refactor-remove-terminal-handoff`)** hands a hosted session to
    the terminal: the process ends, the row becomes an ended terminal row
    (`hosted`, `host_pid`, `harness_pid` cleared, `ended_at` set), the record
    is marked `handed_off_at` as in an implicit hand-off, and the state
    carries `resume_command` (`cd <dir> && claude --resume <id>` for Claude),
    which is answered to a viewer with `can_control` only. It is refused
    (409) for a session with no harness conversation yet, and fails when the
    process could not be ended. The session's page carries `data-handed`
    while the row is an ended terminal row and the record is handed off, and
    then reads the command from `GET /agents/<id>`. UI entry points are
    hidden; `POST /agents/<id>/handoff`, `Runner.HandOff`,
    `terminalSession.terminalResume`, and `State.ResumeCommand` remain
    working for T0 compatibility until Phase 2 removal. **New harnesses do
    not need to implement terminal handoff (`terminalResume`).** Implicit
    terminal re-login (`conv.release()`, `handed_off_at`, `StatusHandedOff`)
    and reverse `POST /agents/<id>/takeover` (`TakeOver`,
    `checkTerminalSession`, `adoptTerminalSession`) remain active and are not
    deprecated.
  - `POST /agents/<id>/reopen` opens a closed hosted session again under
    its key, conversation, and settings. It is refused (409) once the
    session's row is a terminal's, and for a handed-off record; such a
    session comes back through takeover.
- **Input.** Every input is the daemon's. A composer message is held in the
  inbox and submitted at the turn's end; a steered one is written to the
  running process at once (a mid-turn user message in Claude). The daemon
  watches the lead key's mailbox (`LeadMail`, in
  `internal/mcp/lead_mail.go`) and claims what arrives: during a turn it is
  steered into the running process like a composer steer, else it goes into
  the record and is submitted as a turn whose text is what the mailbox wait
  hands a session; the session arms no wait of its own. A turn no send started (a background
  task's result) and a compaction's replayed assistant line are handled as
  the stream reports them. A page command entry splits the drain: the
  messages before it go as one turn (with the claimed mail), the command
  runs alone as the next turn. The text drained after it waits in the record
  (`queued`) for later turns, across a daemon restart. Close or hand-off drops
  it. Interrupt keeps it. Claude supplies `slash_commands` at init.
- **Turns.** With `CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS=1` the CLI reports
  `session_state_changed`; once one is seen, only `idle` ends a turn and
  releases held sends (a `result` does not: background work may still run).
  Without those lines a `result` ends the turn.
- **Approvals.** Claude runs with `--permission-prompt-tool stdio`. A
  `can_use_tool` request becomes a pending approval in the state
  (`approvals[]`, keyed by request id; several may wait, a subagent's with
  `agent_id`), shown on the page as a card, and is answered by `POST
  /agents/<id>/approvals/<request-id> {behavior: "allow"|"deny", message?}`
  once (a later or unknown answer is 409). `AskUserQuestion`,
  `ExitPlanMode`, and any request that needs user interaction are denied at
  once with a message telling the model to ask in chat. A harness that
  reports `requires_action` with no prompt pending for two seconds shows
  `action_needed` in the state. An answered id is kept in the record, so a
  restart does not ask again.
- **Settings.** `POST /agents/<id>/settings {model?, effort?,
  permission_mode?}` applies in-stream where the harness has a control
  (Claude: `set_model`, `apply_flag_settings` for effort,
  `set_permission_mode`) and keeps
  the process; a restart on the same backend session is the last resort.
  The record holds the current values, and every resume launches with them.
  Native permission modes: `auto` (the default), `default`, `acceptEdits`,
  `plan`, `dontAsk`, `bypassPermissions`. The legacy
  spawn and settings URLs reject `permission_level` or
  `permission_full_ack` with 400, including explicit nulls. On a
  common-aware backend a native `permission_mode` change that raises the
  common level is 403 unless it is the local, own-Origin user's request;
  the public `Runner.SetPermissionMode` cannot grant that authority. An
  explicit selection cannot be raised to `full` through the native-only
  URL, which carries no full acknowledgement
  (`internal/wsagent/http.go:202-207,273-284`,
  `internal/wsagent/runner.go:1004-1020`,
  `internal/wsagent/permission.go:214-242`).
- **Common permissions.** `POST /agents/leads/permission {root, harness,
  permission_level, permission_full_ack?, model?, effort?, plugin_isolation?}`
  spawns a lead (201 with its state; `plugin_isolation` has the same choices
  and default as `/agents/leads`); `POST /agents/<id>/settings/permission
  {permission_level, permission_full_ack?, model?, effort?}` changes one
  (200 with its state). Both take the trusted gate, require a level from
  `read-only`, `workdir-write`, `full`, and require
  `permission_full_ack: true` for `full`. Their strict JSON objects reject
  unknown or null fields (including `permission_mode`) with 400; unsupported
  selections and worker selections are also 400. Only the trusted route
  supplies user authority; an acknowledgement alone grants none
  (`internal/wsagent/http.go:94-106,158-177,183-207,249-271,364-398`,
  `internal/wsagent/permission.go:78-96,180-210`). These are lead-only intent,
  not sandbox guarantees or worker capability changes: Claude maps the
  levels to `plan`, `acceptEdits`, `bypassPermissions` respectively. Lead state
  includes `permission_level`,
  `permission_source` (`explicit` from `permission.json`, else
  `legacy-derived`), and `permission_enforcement`: `partial` only for
  Claude `read-only` while a running harness reports `plan`, `advisory`
  otherwise. Worker state omits these fields. Without an explicit
  selection, Claude `plan` derives `read-only`, `bypassPermissions` derives
  `full`, and its other admitted modes derive `workdir-write`
  (`internal/wsagent/permission.go:53-75,98-109`).
- **Recovery and failures.** A hosted Claude lead or worker's init line lists
  its MCP servers. A server reported `failed`, a failed `mcp__*` tool call, or the
  process's call of a `*__request_mcp_reconnect` tool makes the runner ask the
  harness in-stream, off the loop: `mcp_status` for the failed servers
  when none is named, then `mcp_reconnect {serverName}` and `mcp_status`
  for each. Previously seen servers absent from status or reported
  non-connected also reconnect. A missing-tool result or explicit reconnect
  lever targets its server even when status says connected. A repeated
  missing-tool result after an in-stream reconnect requires an idle restart.
  The tool-table restart bound survives replacement processes: transport
  `connected` alone never releases it. A successful MCP tool result from
  the current process (excluding the reconnect lever) restores eligibility;
  replayed historical successes do not.
  Ordinary tool errors on connected servers trigger only a status check.
  A server back as `connected` restarts nothing. One that is not
  is tracked internally as broken (leads also expose the state's
  `mcp_broken` and snapshot's `host.mcpBroken`), and the process restarts
  on the same backend session
  at the first idle point with no background task (`stop` then a
  `--resume` start). A server an automatic restart was for that fails again
  without having connected restarts nothing more until it connects (no
  restart loop). Worker recovery is silent; ephemeral and web-research-only
  launches do not expose MCP recovery controls. `POST /agents/<id>/restart`
  restarts by hand. For account-slot harnesses (`claude`, `codex`, `agy`,
  `pi-rpc`, excluding durable backends such as `werk`), `POST
  /agents/<id>/auth-refresh {mode, confirmed_background_tasks?}` (strict JSON
  object, lead-only) refreshes credentials or recovers from a login failure:
  `mode` is `now` (restart idle session), `interrupt` (restart across a
  running turn), `queue` (set `auth_refresh_queued` and restart at the next
  idle point via `restartIfDue`, or start a stopped session when compaction
  does not own restart and `background_tasks <= confirmed_background_tasks`),
  or `cancel` (clear a queued refresh); when neither refresh-due
  (`credential_stale` or `failure.kind == "login"`) nor `auth_refresh_queued`,
  non-`cancel` calls succeed as a no-op (`internal/wsagent/auth_refresh.go`,
  `internal/wsagent/http.go:342-352`). `now` (while `turn`, `compacting`, or
  `compactCommand` is active) and `now`/`interrupt` on a stopped session while
  compaction owns restart return `409` `conversation_busy`; `now` and
  `interrupt` return `409` `background_tasks_unconfirmed: <n> running` when
  `background_tasks` exceeds `confirmed_background_tasks` (default `0`).
  Lead state exposes the RAM-only fields `State.CredentialStale`
  (`json:"credential_stale,omitempty"`, set when a live eligible process's
  start credential generation predates its `(harness, slot)` generation) and
  `State.AuthRefreshQueued` (`json:"auth_refresh_queued,omitempty"`, true for
  an open eligible conversation with a live process and a queued refresh;
  `internal/wsagent/runner_state.go:41-43`,
  `internal/wsagent/runner_conv_state.go:113-114`,
  `internal/wsagent/credential_refresh.go:88-96`), mirrored in
  `wsdashboard.AgentSessionMeta` (`CredentialStale`, `AuthRefreshQueued`,
  `internal/wsdashboard/agent_sessions.go:226-227`,
  `internal/wsagent/runner_operations.go:588-589,626-627`) for page rendering
  and SSE stamp invalidation. A typed failure on an
  assistant line (`error`: `authentication_failed`, `model_not_found`,
  `rate_limit`; `api_error: usage_limit_reached`, with the reset time from
  the refusal's or the last rejected `rate_limit_event`'s `resetsAt`) is a
  `notice` ring line and the state's `failure` (snapshot `host.failure`)
  until a turn ends with no error or alert (`turnSettled`,
  `internal/wsagent/runner_recovery.go:98-113`); a `login` failure
  (`wslive.NoticeLogin`) also clears on a fresh non-attach lead launch
  (`authRefreshLaunched`, `internal/wsagent/runner_lead_start.go:507`,
  `internal/wsagent/auth_refresh.go:155-168`) and on genuine non-alerted live
  mid-turn activity (`GenuineActivity` or `ToolBoundary`,
  `internal/wsagent/runner_events.go:72-74`,
  `internal/wsagent/runner_recovery.go:87-94`); an `api_retry` line is the snapshot's
  `host.retry` until output resumes or the turn ends; a compaction that
  failed carries its `compact_error` on the compaction line. The
  background task count (`background_tasks_changed`, subagents included)
  is in the state and `host.backgroundTasks`; a subagent the lead's Agent
  call started takes its effort from an `effort-<level>` subagent type and
  its model and context size from its own assistant lines. Idle stop is
  the profile's `idle_timeout_seconds`: when omitted on lead profiles, it
  resolves `hosted.lead_idle_timeout_seconds` (default 900 seconds / 15 minutes;
  `0` disables; `internal/wsagent/profile.go`,
  `internal/wsagent/lead_idle_timeout.go`), and on worker profiles it defaults
  to 600 seconds; an explicit `0` on the profile disables it. Idle stop waits for
  no running turn or pending input, a zero reported background task count,
  and no active spawned child (including a child's background work or held
  report).
- **Streaming.** A hosted Claude lead starts with
  `--include-partial-messages`. The `stream_event` mapper accumulates text
  deltas into the reply so far, emitting at most once per 100 ms within a
  block; `message_start` and `content_block_start` reset the partial text
  and throttle. The whole assistant text block supplies the final reply.
  Subagent stream events and non-text deltas supply no partial reply.
  The lead's holder uses `--ring-skip` to keep matching tool-input,
  thinking, and signature delta lines out of its ring and client stream.
  It skips only whole stdout lines that fit one record and match from the
  line's start; split or unmatched lines stay. Skipped lines consume no
  sequence number. The daemon sets the holder manager's `AuditChannel` to
  offer the optional `audit` field on attach. Capable Claude lead holders
  with `--ring-skip` accept it. Older holders ignore the offer and attach
  as before. On a negotiated connection the holder tees each skipped line
  as an unsequenced `audit` event anchored on the last kept stdout sequence
  and fences every kept run (`audit_fence`); lines skipped while no daemon
  is attached, or past the audit queue, are only counted in the fence. The
  daemon's audit capture (`wsagent/audit_capture.go`) orders tee lines
  before the kept lines a fence releases and never blocks the holder reader
  or the stream mapper. When the audit store opens, the daemon binds it as
  the runner's `AuditSink` before hosted Claude, Codex, and Antigravity sessions can
  start or reattach. If the store is unavailable, hosted sessions still run.
  The Claude adapter writes `meta.request = {id, prev_id, ctx}` on every
  event from a model request (`wsaudit.RequestChain`): one chain for the lead and one per
  native subagent (`parent_tool_use_id`), advancing once per assistant
  message ID, text-only messages included; `ctx` is input + cache read +
  cache creation tokens and is absent without usage. Codex streams carry
  usage but no request ID, so their events omit it. The Antigravity adapter
  caps an assembled thought at 1 MiB of decoded text: past the cap it drops
  the body and records one bodyless `thinking` event with `incomplete` and
  `loss_reason: capture_cap`, then ignores chunks until the next thought
  boundary. On reattachment it recovers the latest retained manual
  compaction cut for that holder (the `inferred.compaction.<boundary>.<counter>`
  source key) and resets the usage baseline at that position, so the replay
  does not record a second cut.
- **Access.** Spawn, settings, stop, restart, `/agents/<id>/auth-refresh`,
  close, and an approval answer take the
  trusted gate (`wsdashboard.TrustedWrite`): 404 to any viewer that is not a
  browser on this machine, 403 without the daemon's own `Origin`. A LAN
  viewer reads the session and may send messages and interrupt, but not slash
  commands: a command entry, or a message whose text starts with `/`, is 403
  to it; the state's `can_control` tells the page which viewer it serves.
- **Page.** The rail's new-session "+" (right after a worktree row's label,
  quiet until the row is hovered like the other rail "+" buttons; worktree
  rows only, a plain folder's bar has none, since the spawn route takes only
  a Git worktree root) opens the spawn popover, with model and effort choices from
  `GET /support/choices`. A hosted session's page reads `GET /agents/<id>`
  on load, on a head swap, when the live region's permission line changes,
  and when its menu opens (no timer): approval cards, the `action_needed`
  notice, the harness chip's menu (model, permission mode, effort,
  stop, restart while `mcp_broken` is non-empty or while an eligible non-child
  lead (`claude`, `codex`, `agy`, `pi-rpc`) has `credential_stale`,
  `auth_refresh_queued`, or `failure.kind === "login"` — posting
  `POST /agents/<id>/auth-refresh` with `mode: "queue"` while running or
  compacting and `mode: "now"` while idle, instead of `restart` — close; stop,
  non-queued restart, and close confirm naming `background_tasks` when it is
  above zero), and the inline re-authentication card
  (`frontend/src/auth-refresh.ts`, `dashboard-leads.js`, offering `now`,
  `queue`, `interrupt`, `cancel`, `reauth`, and `dismiss` for controllable
  slot-harness leads) come from that state. From the snapshot's `host` block the page draws an error ring
  on the head's harness chip and the rail row plus a failure chip while
  `failure` is set (when `failure.kind === "login"`, a clickable badge
  `[data-auth-badge]` that reveals the re-authentication card or opens account
  settings; `dashboard.tmpl:289`, `dashboard-leads.js:429-442`,
  `dashboard-shell-bridge.js:380,729`), an MCP-broken chip, a retry line in
  the live region,
  and the background task count in the agents popover and beside the
  composer's subagent badge; `notice` ring lines and a failed compaction's
  `text` render as failure lines in the conversation. The rail and index mark a hosted row and show its waiting approval
  from the live snapshot, which names the oldest pending prompt only. The
  local-viewer controls are hidden by CSS unless `<html>` carries
  `data-sysopen`; the routes refuse regardless. A tab asks for notification
  permission on Start or a composer send and raises one notification when a
  session starts waiting (a toast without permission, which is every
  plain-http LAN tab).

A tracker store's support conversation is an ordinary runner conversation
on a support profile whose working root is the store's registry `Dir`; the
daemon keeps one per store under `/support` (`internal/wsagent/support.go`,
mounted when `cmd/ws-mcp/dashboard.go` passes it, with store roots read from
the daemon's own tracker host). Routes, behind the same guard and POST rule
as `/agents`, an unknown store 404: `GET /support/choices` (`{harnesses:
[{harness, profile, available, error?, models: [{id, thinking?}],
efforts, lead?, permission_modes?, permission_levels?}], last}`: optional
`lead` is a bool marking admission as a hosted lead, optional
`permission_modes` is that harness's native modes, and optional
`permission_levels` is its supported common lead spawn/settings selections,
not worker support; these fields belong to each harness entry. Levels are
listed in `read-only`, `workdir-write`, `full` order, restricted to the
registration's supported choices, and omitted when none are supported
(`internal/wsagent/support.go:216-230,422-430,449-450`). Support
profiles' backends resolve through the global and builtin layers, with
duplicate backends listed once; registered lead-capable backends not already
listed are appended in backend-name order, with an empty `profile`.
`BackendRegistration` is the runtime-only descriptor pairing a backend
implementation with its optional `LeadProfile`, `PermissionModes`, and
`PermissionLevels` (`internal/wsagent/registration.go:10-20`); process
controls remain instance-owned and choice listing comes from the
backend's `ChoiceLister` implementation. A harness is unavailable when the
daemon lacks the backend or, for a `ChoiceLister`, its executable is not on
PATH; Claude's models are the CLI's
version-less aliases `opus`, `sonnet`, `haiku`, `fable` and its efforts the
Claude levels, Codex's models and effort choices come from `model/list` on
its last opened app-server process while that report is younger than the
five-minute choices TTL (a newer report replaces it), else from the CLI's
`models_cache.json` (read once per TTL window with no account probe on a
dashboard read: a missing file is an empty list, an unreadable, empty, or
model-less one an error on the 30 s failure TTL). A listing failure appears
under that harness's `error`. The support routes also include `GET
/support/stores/<store>` (`{store, conversation: State|null, selection}`),
`POST .../send {text}` (opens the conversation with the current selection
first when none is open), `POST .../new` (closes the open one and opens a
fresh one; sends nothing), and `POST .../select {harness?, model?,
effort?}` (`{conversation, selection}`: saves the machine-wide last choice;
a harness change replaces the open conversation with one on that harness's
profile, resetting model and effort unless given; a model or effort change
goes through the runner's settings, from the next message; with no open
conversation it only saves). Live support selection (`last`) and per-store
conversation mappings (`stores`) are stored in `metadata.sqlite`
(`support_state` and `support_mappings`, loaded after the daemon acquires
`dashboard.lock`, importing legacy `<state dir>/support.json` once at cutover),
so a store keeps
the same conversation across restarts; with no saved choice, or one whose
harness is unavailable, the selection is the first available harness with
the profile's defaults. A saved legacy Pi choice falls back with a retirement
notice.

The tracker gate admits a support conversation's key like a top-level
lead when the daemon holds an open agent record for the key's reply-id that
names this key at the key's root, and that record's profile, resolved at
call time, names the tool. Its writes are pinned to the store whose
canonical registry `Dir` equals that root (any other `store` is refused),
and the store commands (`tk:register`, `tk:sync`, `tk:unregister`,
`tk:relabel`, `tk:hide`, `tk:unhide`) stay refused, since the conversation
runs in its store's clone; every other spawned key is
refused as before. `tracker.show {item}` is that conversation's card call:
an item of its own store answers `card <store> <alias>` plus the mini-card
fields, which the chat draws as a card; another store's item is answered as
text; a lead gets a refusal. `tracker.ui {op, ...}` is its dashboard UI
command: `search {query}`, `focus {item, comment?}`, `scope {scope}`, or
`view {mode}`, checked first (an item of its own store, a comment on that
item's thread, the scope and mode keys of `wslive.UIScopes` /
`UIViewModes`, a query `wstracker.ParseQuery` accepts), answering `ui <op> <arg>`; the runner writes that as a `ui`
ring entry, and the store chat acts on it once, only when it arrives live
after the stream's first (history) entries region, so a reload or reconnect
draws it as an inert line. A narrow-layout search, scope, or view switch
closes the chat's stream, so a later command in that reply is lost; the
prompt and the tool's answer ask for at most one per reply. `git.search` runs `log`, `show`, `grep`,
`blame`, or `ls-files` read-only (a per-subcommand flag allowlist, no git
global options, external diff and textconv off, no pager, a 20 s timeout and
64 KiB of output) in a repository at or under an allowed root: the project
roots of non-agent dashboard registrations seen within the registry
retention, plus `agent.git_search_roots` (a global-only path list that needs
lead authority); without `repo` it lists the roots.

Before a worktree read, `git.search` checks the protected credential files,
including any retiring generation, for extra hard links and for a credential
filename that is itself a symbolic link or Windows reparse point. Worktree reads
include `grep` outside the index or a revision, all `blame`, `ls-files`
modes and format fields that inspect the worktree, and `log` or `show`
with mailmap enabled or a mailmap-aware format. Index and revision reads
that do not inspect the worktree continue normally. If a protected file has
an extra link, the tool answers:

> git.search: worktree search refused because a provider credential file has
> an extra hard link; remove the extra link while keeping the store's file,
> then retry

A linked credential filename is refused with:

> git.search: worktree search refused because a provider credential filename
> is a symbolic link or reparse point; restore a regular credential file,
> then retry

The credential store itself still loads through a linked filename. The
loader and the file-tool guards resolve it the same way, so both the link
path and the resolved target's identity are protected.

Pages render in one language end to end, chosen by the server from the first
byte: the `ws_dashboard_lang` cookie when it names an available language (the
gear menu's language `<select>` writes it; no cookie, or the empty choice,
follows the browser), else the best `Accept-Language` match, else English. A
language is one table file, `internal/wsi18n/tables/<code>.json`, embedded in
the binary: the file name is the code (matched case-insensitively), its
`lang.name` key is the name the menu shows, and a new file adds the language
with no code change. English is the fallback and the key set: another table
may hold only keys English has, and `internal/wsi18n`'s key sweep fails on a
key a source names that English lacks or an English key nothing uses. Keys
that start with `js.` ship to the page scripts as the page's own table.

The theme works the same way: the gear menu's theme buttons write the
`ws_dashboard_theme` cookie (`light` or `dark`; any other value or none renders
dark), and the server renders the page root's `data-theme` from it on the
first byte, on every page. A topic body's frame is a separate document, so
the daemon pins the same `data-theme` on each frame document's root, on the
session page and its SSE stream; a switch needs no reload: the page sets its
root, posts the theme to every body frame (and again to a frame that reports
its height, covering late swaps), and redraws
drawn mermaid diagrams, in the page and in the frames, in the new palette.

By default the daemon binds loopback and every route requires a loopback
Host. Browser-facing routes additionally require the localhost HttpOnly,
SameSite=Strict cookie, derived from `localhost-secret` and kept for up to 400
days. Cookieless navigations show the self-contained login gate; fetches and
WebSocket handshakes answer `401 {"error":"login_required"}`. Explicit gate
copying asks the daemon to place a fresh single-use ten-minute link in the OS
clipboard, then the page reads it once and automatically logs in with the
link. The browser may prompt for clipboard permission; if the read is unavailable
or refused, or returns no login link, the copied hint stays visible for manual
paste. This route accepts only a loopback peer and Host with its own Origin and
same-origin fetch metadata when present; it is rate-limited and returns no
credential. Unavailable native writers hide the
action, while runtime write failures allow retry. Nothing reads or writes the
clipboard on page load. Settings and the desktop Connection menu provide
additional explicit login-link paths. Electron requests the browser cookie through
the native endpoint bridge (`agents-plugin-tool/desktop/electron/daemon-endpoint.cjs`,
`browserCookie`) and sets it before navigation
(`agents-plugin-tool/desktop/electron/runtime-manager.cjs`, `setCookie`; `electron/main.cjs`, `attach`).
A same-origin status probe recovers a Strict-cookie browser
that followed a cross-site link, retaining the requested fragment.

LAN mode (`dashboard.lan_enabled`, global-only, passed as `dashboard --lan`)
binds every interface. Local peer plus Host still requires the localhost cookie;
a non-local browser needs the separate LAN token. Neither credential grants
access through the other branch, and a LAN token never grants trusted writes.
The LAN token arrives as `?token=` on the Settings addresses shown only to a
local viewer and becomes its existing HttpOnly cookie. Machine routes retain
their own checks without requiring the browser cookie: `/health`, `/mcp`,
`/shutdown`, `/shutdown/all`, `/nudge`, `/session-hire/roster`,
`/agents/by-token/<op>`, and machine-only metadata/runtime routes
(`/api/runtime/fetch`, `/api/meta/*`, `/internal/user-alert`, and
`/api/config/changed`, which require a loopback peer and `Host`, no `Origin` or
cross-site fetch headers, and the endpoint bearer token).
Nudge and roster clients now send the endpoint bearer, but enforcement is deferred
to preserve older clients. GET/HEAD public frame assets, path-capability routes
and `/pwa/*` also remain cookieless. Every other route is gated by default.
`/health` reports the mode as `lan`, and the daemon re-reads the global value
when a session connects: a changed mode replaces it through the drain path below.

`POST /api/runtime/fetch` (`internal/wsdashboard/runtime_fetch.go`) stages
signed runtime updates through the running daemon: it is forbidden to
`daemon.curl`, validates a bounded (`64 KiB`) JSON body (`channel` `"stable"` or
`"canary"`, absolute `into`, `shell_api >= 1`, optional `current_version`,
`mcp_protocol` defaulting to `mcpframe.ProtocolVersion`, and `https`-only
`manifest_url` without userinfo), serializes through a daemon-wide single-flight
gate (`runtimeFetchGate`, including aliased destinations) that cancels on client
disconnect, and returns the CLI `ws-mcp runtime fetch --json` `Result` line with
HTTP `200` (even when `Result.Status` is an error). Electron's `RuntimeManager`
(`desktop/electron/runtime-manager.cjs` `_fetchUpdate` via
`daemon-endpoint.cjs` `runtimeFetch`) uses this route for scheduled and manual
updates, falling back to spawning `ws-mcp runtime fetch --json` only when the
daemon is unreachable (`ECONNREFUSED` or endpoint missing/changed) or answers
`404`/`405` (older daemon); any other error or invalid response is reported
directly and never retried through the CLI.

At an equal numeric core, ordinary connection keeps the healthy daemon
regardless of version suffix, build time or content hash. `/health` retains
`build_time` and `content_hash` as identity, not automatic swap authority.
`daemon-start --replace` explicitly drains an equal-core daemon once, including
identical content; a newer numeric core stays protected against downgrade.
The existing LAN-mode change still drains an equal-core daemon. In local
development, `python3 scripts/dev.py rerun daemon` owns explicit build+swap
and passes `--replace` with `--build-time` to its newly built staged binary.

A daemon asked to stop (a replacement, or `/shutdown`) drains: it closes its
listener at once, so the successor can take the lock and the port, refuses
new sessions, lets the MCP calls in flight finish for up to the lock wait
minus 1.8 s (`proxyDrainBudget`), cancels long waits (a `mailbox wait`) at
once, then closes its session streams; a git commit or merge in flight is
not cut midway, and the sessions' launchers reconnect to the successor.
The session holders outlive that stop and attach to the next daemon.

`POST /shutdown/all` is the desktop app's Full Quit. It takes the same
endpoint bearer as `/shutdown`. The daemon fences holder launches and
durable starts, wakes, and reopens. An admitted start finishes before the
stop pass. The daemon rescans the holders directory, stops holders in
parallel via the protocol or a start-time-guarded kill, and closes the
open durable sessions, including sleeping ones, through normal close.

Full Quit counts holder processes, durable sessions, and surviving locked
domains. The hosted domain census installed through `SetDomainSurvivors`
adds non-empty or unproven-empty containment domains to `remaining`; each
such `StopFailure` identifies its domain through `remaining[].lock_domain`
(`StopFailure.LockDomain`), even after its holder has exited. Full Quit
answers `202 {"shutting_down": true, "stopped": [...], "remaining": []}`
and drains only when all three sets are clear. It can answer `409` with no
OS holder left if a durable session or locked domain survives. On `409`
the daemon reports the survivors and reasons in `remaining`, stays running,
and reopens admission. Durable IDs use `durable.<reply-id>` in `stopped`,
`remaining`, and `GET /holders`. A daemon already stopping answers
`503 {"error": "shutting_down"}`. An older daemon can answer `401` with
`login_required` or `404` for an unsupported route. The route itself uses
`401 unauthorized` for a bad bearer. A still-running MCP client can start
a fresh daemon through its launcher's normal recovery.

Dev assets: the daemon can serve the dashboard and whiteboard page assets
(`internal/wsdashboard/assets`, `internal/wswhiteboard/assets`: templates, CSS,
JS, sprites) from a source tree instead of its embedded copies. Active mounts
watch both asset directories with native notifications on Windows/Linux; a
one-second metadata check covers confined symlink targets, platforms without a
native adapter, and watcher setup failures. Ordinary native mounts without
symlinks do no periodic scans. Save bursts are debounced for 40 ms before a
content revision and generation are published. The source is switched at
runtime, with no daemon restart, through one process-wide snapshot
(`internal/wsdevassets`: `Current`, `Swap`, `Revert`). Published revisions
invalidate compiled templates and conversation-entry HTML, while warm page,
stream, fragment, and subresource requests reuse compiled output from RAM and
open tabs receive an `assets` SSE event. A failed build retains the last-good
compiled output for that source root and reports the error through status and
`/dev/ems`; before the first successful build it still returns `500`. A request
or render loads the snapshot once, so a response never mixes two generations.
Inactive (the embedded assets) costs one atomic load and no file I/O. A file
that resolves outside the root (a symlink) is refused, and a root without the
two asset directories is refused.

Routes. All four answer 404 to anything but a local viewer (loopback peer and
Host; a LAN-token viewer never reaches them) and sit behind the localhost cookie
like the rest of the daemon. The two writes also require POST (405 otherwise) and
a same-origin `Origin` header (403 otherwise; a missing or `null` Origin is
refused).

| Route | Purpose |
|---|---|
| `GET /api/dev/live-source` | Status JSON: `active`, `path`, `generation`, `build` (`dev` or `release`), `swap_allowed`, `swap_refusal`, `last_error` (`{generation, message}` of the last failed live build, else `null`), `ems_url` (`/dev/ems`). |
| `POST /api/dev/live-source/swap` | Body `{"path": "<abs>"}` (at most 4 KiB, no other fields). Answers 200 with the status JSON. |
| `GET /dev/ems` | Emergency-recovery page: state, path, generation, build kind, last live build error, and a red revert button. |
| `POST /dev/ems/revert` | Reverts to the embedded assets and answers 303 to `/dev/ems?reverted=1`. |

Swap checks run in this order: local viewer (404), POST (405), same origin
(403), the gate (403 with the reason), then the body (400). The gate allows a
dev build, meaning a version whose SemVer prerelease is exactly `dev` (for
example `0.56.0-dev`; `dev.1`, `canary.N`, and a plain `0.56.0` are release
builds). A release build needs the global-only setting
`dashboard.dev_source_swap_enabled`, read on each call, so toggling it needs no
restart. A missing config counts as off. Revert and `/dev/ems` are never gated.

`path` must be absolute. It may name a repo or worktree root or an
`agents-plugin-tool` directory: the daemon uses `<path>/agents-plugin-tool` when
that holds the asset directories, else `<path>` itself, else answers 400. The
resolved real path (symlinks followed, case-insensitive on Windows) must lie
inside a workspace or worktree root the dashboard rail lists, else 403; the root
`Open` resolves is checked again. Every successful swap publishes a new
generation, including a swap to the path already active, which therefore works as
a forced refresh. Each swap and revert logs one line to the daemon log. A revert
while already inactive publishes nothing.

`daemon.curl` is forbidden from `/api/dev/live-source/swap` for every method,
because a swapped tree runs as code on the dashboard origin. The status GET and
the EMS revert (through its usual 1-click confirmation) stay reachable. Swap from
a browser session or from a shell with the localhost cookie, the same way as the
profiling request below, except that this route needs an `Origin` equal to the
daemon's own (the pprof route refuses any `Origin`):

```sh
curl -s -X POST -H "Cookie: ws_dashboard_localhost=$COOKIE" \
  -H "Origin: http://localhost:$PORT" -H "Content-Type: application/json" \
  -d '{"path":"<worktree or repo root>"}' \
  "http://localhost:$PORT/api/dev/live-source/swap"
```

While a source is active, a local viewer's full shell pages (not `?frame=1`)
carry a "Live source" chip linking to `/dev/ems`. Open dashboard streams get the
new assets without a reload: each swap or revert re-sends the stream's `assets`
event, and the page reloads when the id differs. An edit inside the active tree
sends no event and shows on the next request or manual reload.

A broken live template, or a generated module the binary requests and the
embedded copy carries but the live tree lacks, does not fall back to the embedded
assets. A local viewer's full page answers 500 with a plain error page holding
the error text and a link to `/dev/ems`; a fragment or JSON route answers the
error text; a LAN viewer gets a generic "render failed". Fix the file and reload,
or revert on `/dev/ems`. The error is also in `dashboard.log`. These pages and
`/dev/ems` are Go literals with no template, CSS, or JS dependency, so they work
when the dashboard's own assets are broken. Open streams then receive the id
`dev-error-<generation>`, which reloads the tab into the error page.

`WS_MCP_DASHBOARD_DEV_SOURCE=<repo>/agents-plugin-tool` in the environment of
`ws-mcp dashboard` still works and becomes generation 1 of the same mechanism;
a root without the asset directories fails the daemon at startup. It is
read once at startup, so changing it needs the daemon restart (`POST /shutdown`
above); the runtime swap and revert need none.

Not live, whatever the source: the vendored Mermaid and KaTeX bundles, the
Insights standalone report runtime, `wswhiteboard.ImageViewerAssets`, the
Go-literal HTML surfaces, whiteboards rendered by the MCP server process (it
never reads the source), and any Go code change, which still needs a rebuild.

An isolated probe daemon needs a disposable `HOME`, scratch `WS_CACHE_HOME`
(state directory, session keys, mailboxes) and `WS_CONFIG_HOME` (global config,
workspace list), and its own `-port`. `WS_CONFIG_HOME` directs the rail's
workspace routes away from the default `~/.ws/dashboard/workspaces.json`.
Unset `CLAUDE_CONFIG_DIR`, `CODEX_HOME`, `PI_CODING_AGENT_DIR`, all `XDG_*`
overrides, and `ZDOTDIR` so the daemon and its children use the scratch home.
Hosted harnesses use the probe daemon's embedded packages and retained restart
record. Give their launchers the same isolated environment so they restart
only the probe daemon. External harness/plugin tests retain their own runtime
path. Use an explicit scratch bootstrap binary for those.

The repository's `scripts/{board,rail,palette,webcard}-headless.mjs` capture
helpers start their daemons with scratch home, XDG, and ws state directories.
Their launch environment allows Git for the fixture repositories and sets
`WS_MCP_DASHBOARD_SCRATCH_CAPTURE=1`. The daemon then serves empty usage with
no provider lookup and offers only the scratch home in its folder picker.
The Go build and Playwright still use the runner's toolchain and browser
caches. Generate the embedded package assets before running the captures with
`python3 agents-plugin-tool/scripts/generate-package-assets.py` from the repo
root.

For a board capture, pass the URL and `--endpoint FILE` printed by
`node scripts/board-headless.mjs serve` to the scenario command so the
browser can authenticate to that scratch daemon. For standalone captures,
pass an existing HTML fixture to `--url`.

Profiling: with `WS_MCP_DASHBOARD_PPROF=1` (also `true`/`yes`/`on`) in the
environment of `ws-mcp dashboard`, the daemon serves `net/http/pprof` under
`/debug/pprof/` to loopback viewers only; a LAN-mode request carrying the LAN
token is refused (403), and with the variable unset the routes do not exist
(404). The daemon the launcher starts inherits the launcher's environment
(the daemon-start step runs under it), so the simplest route is a
restart (dev assets need none; they swap at runtime): `POST /shutdown`, then
`WS_MCP_DASHBOARD_PPROF=1 ws-mcp dashboard --port 29417`.
The pprof routes sit behind the default localhost cookie gate
(`localhost_auth.go`), so a bare `curl` or
`go tool pprof http://localhost:29417/...` gets
`401 {"error":"login_required"}`. Get the cookie from `POST /auth/cookie`.
Send the bearer token from `<cache root>/dashboard/endpoint.json` and no
`Origin` header; the route refuses any request that has one. Download the
profile with that cookie, then read the file:

```sh
EP=<cache root>/dashboard/endpoint.json
PORT=$(jq -r .port "$EP"); TOKEN=$(jq -r .token "$EP")
COOKIE=$(curl -s -X POST -H "Authorization: Bearer $TOKEN" \
  "http://localhost:$PORT/auth/cookie" | jq -r .value)
curl -s -H "Cookie: ws_dashboard_localhost=$COOKIE" -o cpu.pb.gz \
  "http://localhost:$PORT/debug/pprof/profile?seconds=30"
go tool pprof -top cpu.pb.gz
curl -s -H "Cookie: ws_dashboard_localhost=$COOKIE" \
  "http://localhost:$PORT/debug/pprof/streams"
```

The same cookie works for `heap`, `allocs`, `goroutine` and the other
profiles. The answer's `maxAge` gives the cookie's lifetime; never log
the cookie or the token.
`/debug/pprof/streams` answers the live-update counters since the daemon
started as JSON: wakes by source, signals, renders, `nudges`,
`session_reads_changed` and `session_reads_unchanged` (re-reads whose
fingerprint did or did not change), `tracker_reloads`,
`tracker_late_reloads`, and `tracker_late_reloads_changed`, and each parse
cache's `<kind>_cache_hits` and `<kind>_cache_misses` (a miss reads the
file): `snapshot` (the daemon's pages), `source_snapshot` (session
re-reads), `record`, `reply_registry`, and `scope_store`.

The same route includes `file_io_total`, per-operation `file_io_<operation>`,
and `file_io_site:<package>/<file>:<line>:<operation>` counters for instrumented
hot identity, inbox, permission, evidence, snapshot and folder-store paths.
These count attempted OS API operations, including failures and retries, not
estimated costs or every kernel syscall. `read_file` includes its internal
open/read; `create_temp` includes temp creation, and `atomic_replace` counts
actual replacement attempts. Third-party flock and directory-entry `Info`
operations are not included. Counts are process-lifetime and never reset by
reading the route; compare two samples over the same observation interval.

### Daemon replacement and process ownership

For a graceful replace, the process owner determines whether an in-flight turn
continues (`internal/wsagent/runner_events.go` L804-818).

| Child kind | Owner | Survives graceful replace? | What to do |
|---|---|---|---|
| Hosted Claude, agy, or Codex lead | Session holder (`internal/wsagent/runner_process.go` L229-258, L294-312) | Yes, while holder and child survive | Replace; check rejoin if progress stalls. |
| Durable werk lead or worker | Daemon (`internal/wsagent/runner_durable.go`) | The loop stops and the successor recovers the conversation and its recoverable turn from the journal | Replace to keep durable sessions open. Use Full Quit to close them. |
| Claude, Codex, or agy `agent.spawn` worker | Session holder (`internal/wsagent/runner_process.go`, `startWorker`) | Yes inside a turn, while holder and child survive; a finished, idle worker is put to sleep instead (see below) | Replace; check rejoin if progress stalls. A sleeping worker wakes on its next message. |
| Legacy direct worker still running under an older daemon | Daemon subprocess | No; shutdown stops it | Send a new message after replace; its next launch uses a holder. |

Healthy held leads and workers can continue through a normal daemon replacement.
A successor validates the worker holder's kind, backend, reply id, cwd,
capability hash, and harness PID before restoring its delegation capability
and HTTP-MCP tuple. The tuple keeps the original token, URL, environment, and
holder binding: an already-running worker cannot learn a rotated token.
Attach uses the child's persisted authority; current-parent admission is checked
after records load and governs its next launch. Replay rebuilds turn state,
deduplicates answered controls, and auto-allows remaining requests for backends
whose worker policy enables it.

New workers use the `agent-worker` holder kind and a `handed_off_at` fence.
An older daemon sees that child as ended, starts no worker, leaves its record
unchanged, and does not recognize its holder kind. This surviving-child-row
behavior is T1. The complete downgrade surface follows owner decision (1855)=a:
T2 with the explicit exception that a downgrade beyond the 7-day
`RegistryRetention` may irrecoverably delete the child's session history.
An old daemon may also release and rewrite a held conversation parent's turn.
Live legacy `pi-worker` holders keep running while their records open as ended
history.

Closing a werk conversation records the intentional turn close before
cancelling its execution and discards staged inbox claims at that boundary.
Reopen can accept a new turn in the same conversation. A normal replacement
leaves the recovery state for the next daemon.

On re-upgrade, a fenced open child of a settled conversation parent is silently
retired only when its nonzero start strictly predates the parent's terminal
settlement stamp, the parent's sends do not exceed its last turn's mark, and
its held mail and queued input are empty. Invalid, equal, or same-second
stamps adopt the child; the parent timestamp has second precision. Retirement
clears the active turn and holder fence in one record update and leaves a
wakeable sleeping child, preserving its last result and sending no second
parent report. A lead parent instead restores its held turn, adopts the child,
and receives one late report. An old-pruned child leaves an unowned holder for
the successor's orphan sweep.

A Claude `agent.spawn` worker is launched with session-state lines on and
reads its harness's background-task list (`StartSpec.SessionState`), as a lead
does: a worker whose native background task (for example a Bash
`run_in_background`) still runs is not idle, so neither the idle timer nor the
stale-route restart (`restartIfDue`) stops it, and its done turn is held until
the task ends and any wake-up turn it brings settles. A worker started before
this change has no such lines and keeps the old behaviour until its next launch.

A spawned non-lead worker that has finished its turn and is idle (no open or
held turn, no queued input, mail or reports, no approvals, compaction, quota
or model-wait continuation, no held children or unsettled sends; a Codex
worker's unknown background count does not keep it awake) does not survive
a replacement as a running process. At shutdown its holder is detached and
asked to stop without waiting, so the successor's lock budget is not spent,
and the record drops its holder fields. A worker the successor rejoins and
finds finished and idle after replay is put to sleep the same way, instead
of the stale-route restart (`replayDone`, `finishedIdleChild` in
`internal/wsagent/runner_events.go`). Either way the successor runs no
standalone restart-restore turn for it; the restore bundle is prepended to
the input of its next wake. Leads and workers still inside a turn keep the
detach-and-rejoin behaviour above. This keeps an idle worker's process (and
its working directory) from outliving its usefulness in a worktree that is
about to be released or removed.

Interrupt remains turn-scoped. Idle timeout, explicit stop, close, and expiry
end the holder and revoke its tokens. A legacy direct worker's open turn
settles `interrupted` once before queued input starts its next held process.
Output lost from the holder's ring uses existing backend recovery. A backend
that cannot reconcile the lost turn reports failure honestly. Re-arming agy's
model-wait watchdog across replacement remains outside this contract, matching
held leads.
A bearer the successor has not registered yet (its startup holder scan is
still restoring the surviving workers') waits for that rejoin, up to 8 s
(`mcpRejoinWait`), then resolves; past the rejoin an unknown bearer is a 401 at
once, so a hard 401 never reaches a restored worker in that window.
MCP calls during drain may receive 503. Windows survival requires a
restart-safe holder; one still inside its starter's job object may end with it.

After rolling back the daemon, terminal sessions refresh their tool list.

#### Metadata lock/drain barrier and downgrade residuals

During daemon replacement, the predecessor stops `/meta/*` admission, drains
in-flight HTTP/MCP/proxy calls, polling, agent runner shutdown, and tracker
hook/watch/poll goroutines (`BeforeUnlock`), and checkpoints and closes
`metadata.sqlite` strictly before removing `endpoint.json` and releasing
`dashboard.lock`. Every successor — including a prestarted successor and its
tracker `Support` controller — acquires `dashboard.lock` before opening
`metadata.sqlite`, running cutover/snapshot load, or serving requests.

Under owner compatibility exception `(2125)=a` (2026-11-22), running a
pre-cutover binary against an already-cutover state directory (same-root
downgrade) has the following disclosed residuals:

- **No T2 recovery for old-side bundled edits:** once the cutover completion
  marker commits, re-upgrade always restores from `metadata.sqlite` and ignores
  edits, additions, or deletions made to legacy bundled files while downgraded.
- **Mixed-version prune residual:** an older `ws-mcp` binary pruning `sessions/`
  consults stale on-disk `agent.json` and can delete an aged session directory
  that was revived in SQLite after cutover.
- **Stale holder replay or orphaning:** an older daemon reading stale holder
  identity or `holder_seq` from frozen `agent.json` can replay or orphan a
  holder.
- **Pending hire approval journal replay and nested CLI toggle:** an older
  daemon can replay pending entries from the separate `hire-proposals.json`
  journal (the hiring gate still applies), and can accept an owner's trusted
  toggle to re-enable hiring on a CLI lead nested after cutover because the
  frozen `rail-layout.json` still lists it as a root (`(2137)=b`).
- **Post-downgrade support records:** a support conversation newly created by a
  downgraded older binary stays open on re-upgrade because the one-time `(2136)`
  support fence already ran, so stale authenticated tracker writes from its
  retained key remain admissible against a downgraded binary.
- **Fenced open children during downgrade:** an older daemon cannot launch a
  fresh process for a child that was open at cutover because its legacy
  `profile` was fenced to `!cutover-fenced`; surviving holders can still
  reattach (and held Pi workers keep their stored resolved definition), tracker
  writes stay refused because the gate resolves profile on every call, old
  prune keeps their directories because `closed_at` stays empty, and re-upgrade
  restores their original profile and open state from SQLite.

Minor floor (`<daemon dir>/daemon-minor-floor`): a plain text file beside
`dashboard.lock` and `last-port` holding one numeric `major.minor` (storage
type 5 in `performance.md`, read raw by the Python launchers and Electron LKG).
Under `dashboard.lock` (`daemon_start.go:61`), `StartDaemon` checks
`checkMinorFloorForIntent` (`:115`), computes the first `0.56` crossing
(`holder_cutover_start.go:112-124`), and resolves any pending
`daemon-cutover-intent` marker (`daemon_start.go:136-183`). A pre-floor marker
remnant is cleaned unhonored; a marker whose floor committed is honored only by
a compatible candidate (below-marker candidates refuse with the marker retained
and floor untouched), and corrupt or truncated markers fail closed retained. On
a fresh crossing, explicit CLI consent (`--cutover-stop-holders`, never
env-implied) runs the bounded Go-holder stop (`holder_cutover_stop.go:16-111`,
no fabricated Ack; legacy Python holders refuse), the read-only stage
(`holder_cutover_records_plan.go:59-125`, `execjob/hosted_cutover.go:46-71`),
and, when work is staged, the atomic streamed v1 marker write
(`daemon_start.go:213-238`, `holder_cutover_recovery.go:19-54,220-366`).
Without consent, the read-only `preflightHolderCutover` recheck
(`daemon_start.go:239-243`, `holder_cutover.go:71-106`) refuses recoverable
active/dead-holder/hosted-running cases as holders-active so the caller can ask
for consent, and refuses corruption or unresolved evidence non-modally; it opens
no writable store, writes nothing, and fabricates no acknowledgement.
`StartDaemon` then atomically advances and verifies `daemon-minor-floor`
(`updateMinorFloor` / `verifyDurableMinorFloor`, `daemon_start.go:245-252`; no
write when equal) **before** post-floor idempotent registration repairs
(`holder_cutover_records_plan.go:326-433`; never rewrites agent records) and
hosted running-row settlement (`HostedLost`, pending owner notice only where
owed, no fabricated Ack or changed exit/remote-cleanup evidence, terminal rows
untouched; `execjob/hosted_cutover.go:73-129`), then `SessionKeys.BindSessions`
(`daemon_start.go:272-282`), `wsmeta.Open` (`:288`), `Cutover` (`:305`),
`startAgentsForCutover` settlement (`:781`,
`wsagent/runner_cutover.go:54-77,186-329`), marker clear (`:792-801`), the
`cutover-recovered` stage (`:803-810`), and `writeEndpoint` (`:817`). A restart
of a committed pending intent verifies quiescence, recomputes the plan
read-only, unions the original agent ids and settles without a fresh stop or
consent; the marker clears only after settlement before publication.

Preflight is read-only and scales with active state: `wsholder` legacy holders
and Go holder generations are discovered without stopping,
`wsmeta.VisitHolderCutoverCandidates` bounds only fresh registration file opens
by active/candidate IDs with no `sessions/*` directory census and no
orphan-display rejection when `metadata.sqlite` exists with
`import_state=complete` (SQLite still streams historical records and looks up
`session_index` per record,
`wsmeta/holder_preflight_candidates.go:207-216,346-351`), and uses exactly one
legacy `sessions/*` traversal when the database is absent or incomplete
(`wsmeta/holder_preflight_candidates.go:47-112`). `holderhub` skips per-file
stat for inert `.owner.lock`/`.start.lock` entries while still type-checking
and stability-comparing them (`holderhub/preflight.go:394-450`), and hosted
exec is read through the read-only WAL snapshot
(`execjob/hosted_preflight.go:35-145`). `Ensure` never runs the census against
a healthy predecessor that may still be rewriting data: without consent it
refuses as holders-active with the consent hint, and with consent the locked
successor owns stop/stage (`ensure.go:278-293`). An in-flight successor is not
scanned a second time, a typed failure is reused, and only a detached wait
failure runs one bounded classification census (`ensure.go:348-380`,
`holder_cutover_start.go:216-260`). Cutover wait timing is phased and latched:
`CutoverPhaseWait` equals `SuccessorLockWait` (180 s) and runs from `cutover`
to `cutover-recovered`, separate from post-handoff readiness
(`ensure.go:43-59,486-531,615-674`; `daemon_start_serve.go:76-83,174-213`),
Desktop arms matching 180 s/195 s windows and defers a progressing
post-handoff starter instead of killing it
(`desktop/electron/daemon-starter.cjs:6-18,75-125`), and an admitted running
successor blocks on its serve instead of `os.Exit(1)` over it
(`cmd/ws-mcp/proxy.go:688-716`).

An absent floor file is legacy state and admits any candidate; an unreadable or
malformed existing file is a startup error, never an admit. Production commands
reject unparseable versions (`ValidateCommandVersion`,
`holder_cutover_start.go:126-135`). Cold starts and replacements enforce the
floor at four points, each refusing a lower minor with the "update this plugin"
error shape: Go `Ensure` (before requesting any drain, so a refused successor
never stops a running daemon, passing its `--start-intent` of `absence`,
`upgrade`, or `replace` to the child), Go `StartDaemon` (under the singleton
lock, before side effects, using that same intent), the Python launchers (after
candidate selection and before staging, including the hosted launcher's
`last-running-executable.json` restart, which on Windows publishes verified
bytes to `bin/ws-mcp-dashboard.exe` rather than running the twin directly), and
Electron LKG (`desktop/electron/daemon-connect.cjs`, `lkg.cjs`). Live newer
daemons are still protected by `keepRunning`. The floor also applies when no
healthy daemon answers; on a pre-commit `0.56` cutover wait/preflight failure
while the floor stays below `0.56`, no automatic old-version start or
acknowledgement runs. Unconsented refusals leave the predecessor, floor and
original data unchanged so the original owner can finish durable consumption;
an explicitly consented stop may already have stopped holders and is guided to
finish remaining old-owner work or restart that owner
(`holder_cutover_start.go:168-214`), never with a fabricated acknowledgement.

For `0.56.0` (Owner `(5792)=a`, **T3** boundary in `release-compatibility.md`
Rows 62–63), post-commit recovery is **forward-only** once
`daemon-minor-floor=0.56` is written: there is no supported rollback to `0.55.x`.
Later startup failures keep the `0.56` fence, retain any pending
`daemon-cutover-intent` marker, publish no endpoint, and finish idempotent
recovery on the next compatible `0.56+` start
(`daemon_start.go:258-268,781-817`; `holder_cutover_recovery.go:380-397`).
Ordinary `0.55.x` launchers, Electron LKG and direct `StartDaemon` refuse
before opening metadata/recovery, and cross-minor `/mcp` hellos are rejected
(`wsdashboard/proxy.go:293-295`), while the `0.55.11` launcher refuses a healthy
`0.56.0` endpoint with `"update this plugin and restart this session"`. Electron
re-reads the floor at every launch and fallback decision and never launches a
below-floor candidate (`daemon-connect.cjs:111-116,193-206,305-392`,
`daemon-lifecycle.cjs:85-116,158-165`, `lkg.cjs:127-185`); `fallBack` revalidates each
eligible LKG at/above the floor and re-reads the floor before launch, and a
floor-blocked failure with a candidate at/above the floor reports
`FORWARD_RETRY` (`below-floor-forward`). Before generic quarantine or
rollback, `_postFloorRetainMessage` re-reads the floor and retains a failed
at/above-floor candidate for forward retry when no re-open-validated LKG
at/above the floor exists besides the candidate itself; an eligible same-minor
LKG keeps ordinary rollback (`runtime-manager.cjs:1278-1326`), and cutover
refusals keep the staged update pending (`runtime-manager.cjs:1229-1290`). On
the Desktop first crossing, one explicit confirmation ("Stop Sessions &
Upgrade") authorizes a single-step direct stop of the verified `0.55.x` owner:
authenticated-health owner proof plus OS listener ownership at capture
(post-authenticated teardown may accept a positively vacant listener),
best-effort `POST /shutdown/all`, `POST /shutdown` fallback, bounded exit waits,
and verified prior-PID termination only after stall reproof, closed-set step
tokens and positive OS death verification
(`desktop/electron/runtime-manager.cjs:382-621,985-1060`,
`cutover-process.cjs:1-24,718-737,966-1015`, `main.cjs:755-786`); ordinary Full Quit
keeps its separate remote-lock rescue unchanged
(`runtime-manager.cjs:754-794,812-884`). Do **not** run
`daemon-start --below-floor`, delete `daemon-minor-floor`, or open
stores/holders directly with an older binary after `0.56` cutover: those forced
bypasses are unsupported and carry no T2 recovery promise (`0.55.x` never opens
`sessions.db` and loses post-cutover writes on re-upgrade, while `wsagent`
missing-holder recovery can settle unseen `gs-` Core tenants as lost and clear
`Capability`/credentials).

Historical pre-floor example (`0.52` to matched `v0.51.2` plugin and daemon):

1. End sessions that use the 0.52 plugin so their launchers stop reconnecting,
   and stop the newer daemon. The desktop app's Full Quit also closes hosted
   sessions.
2. Install v0.51.2 in each affected harness and start a fresh harness session
   with that plugin. With the daemon stopped, the v0.51.2 plugin launcher
   cold-starts its own verified v0.51.2 binary.
3. Verify the daemon reports v0.51.2 at `/health` before resuming work.

The v0.51.2 pair predates the floor, leaves the floor file in place, and starts
with its normal arguments. While `StartDaemon` still accepts `--below-floor` to
lower `daemon-minor-floor` mechanically for non-forward-only floor-aware
candidates, it is explicitly unsupported after the `0.56.0` T3 cutover.

#### Session holders

The steady-state resident `ws-mcp` process budget is **max 3 per owner/cache
root** in same-version steady state — the daemon, one **Core holder**
(`kind=core`, pipe children `gc-` plus Core-hosted adapter shard tenants `gs-`
via `holderhub.CoreShardHost` and
`shard_launch`/`shard_drain`/`shard_inventory` under `wsholdergo`
`ProtocolVersion = 1` with `multi_tenant_shards`, records under
`<dashboard dir>/live/holders-go/`), and one **PTY holder** (`kind=pty`,
PTY/ConPTY children `gp-` for `terminal` and `pi-login`, records under
`<dashboard dir>/live/holders-go/pty/`). Under the `0.56.0` **T3** clean Core
cutover on `track/0.56` (Owner `(5792)=a`), eligible adapter shards run inside
the Core holder with zero per-tenant listeners or standalone `kind=shard`
processes. Released `v0.55.11` (`d5135aba`) workloads cover Core/PTY and
default-`false` opt-in `agy` (`agy.acp_multiplexer=false`), whereas `codex`
and `framed` Pi SDK shards were introduced on post-tag development (`48e01392`).
In `v0.56.0`, `codex.app_server_multiplexer` defaults to `true` at launch
(requires Codex CLI `>= 0.177.1`, per-holder precedence
`project > repo > global > builtin`, session overrides excluded; explicit
`false` at `project`, `repo`, or `global` disables it), while
`agy.acp_multiplexer` stays `false` by default. Custom-env/unset-ACP bypasses
stay preserved.

Both Go holder kinds outlive daemon restarts and replacements
(`internal/wsholdergo`, `internal/holderhub`) so live sessions survive while
their holder and child remain alive (Windows holders without restart-safe
status lack this guarantee). The `live/` namespace separates production holders
from `<dashboard dir>/holders-go[/pty]`, used by `v0.55.6` and earlier daemons
and pre-`64e1cf37` default test binaries (`wsholdergo` refuses an empty
`CacheDir`). Drain-only managers (`holderhub.Options.LegacyCore`/`LegacyPTY`,
`EnsureOptions.DrainOnly`) still discover, adopt, stop, and retire generations
left in `<dashboard dir>/holders-go[/pty]`, start zero generations there, and
treat a missing directory as empty. Rollback effects stay under owner
exception `(3794)=b` in
[`release-compatibility.md`](release-compatibility.md#release-rules).

- **Closed conditional exception list.** Beyond the three steady-state
  residents, only three conditional exceptions apply, and any change requires
  owner approval under [performance.md](performance.md) Rule 8.
  - **Remote host lock workers (`lock-remote-*`)** — subcommands at
    `cmd/ws-mcp/main.go:29-38` and remote spawn sites in
    `cmd/ws-mcp/lock_remote_tunnel.go:417`,
    `cmd/ws-mcp/lock_remote_telemetry_stream.go:91-92`,
    `cmd/ws-mcp/lock_remote_prune_worker.go:61`, and
    `cmd/ws-mcp/lock_remote_worker.go:257`, running on remote hosts outside
    local steady state.
  - **Hash-mismatch or non-pipe native lock fallback**
    (`cmd/ws-mcp/holder_lock.go:109-119`) — `holderLockStarter` delegates to
    `wsholdergo.NativeStarter()` when the child spec uses a non-pipe mode, a
    non-`lock` argv, or a binary hash differing from Core.
  - **Direct CLI `serve --stdio` bridge** (`cmd/ws-mcp/agent_mcp.go:35`,
    `cmd/ws-mcp/hosted_cli.go:209-231` via `hostedCLI.run` at
    `cmd/ws-mcp/main.go:78-83`, and the Process Model launcher flow above).
- **Scope and non-resident helpers.** The cap governs same-version steady
  state, while same-supported-minor other-hash holder generation drain counts as
  documented transience. One-shot non-resident utilities such as `wssplash`
  (`startup-splash` at `cmd/ws-mcp/main.go:49-50`,
  `cmd/ws-mcp/dashboard.go:395`, `internal/wssplash/launcher.go:53-63`) sit
  outside the resident cap. Legacy Python holders
  (`internal/wsholder/manager_launch.go:37-49`) remain drain-only with zero new
  launches, and `lock-supervisor` (`cmd/ws-mcp/main.go:41-46`) remains
  dispatch-only compatibility with zero non-test production spawn callers.
- **Clean Core selection and default/CI guards.** Production shard admission,
  discovery, and retirement route solely through
  [`CoreShardHost`](../../agents-plugin-tool/internal/holderhub/core_shards.go).
  Only [`dashboard.go`](../../agents-plugin-tool/cmd/ws-mcp/dashboard.go#L1089)
  sets `RequireCoreShards: true` in production, while
  [`hub.go`](../../agents-plugin-tool/internal/holderhub/hub.go) consumes that
  flag and [`holder.go`](../../agents-plugin-tool/internal/wsagent/holder.go)
  calls `wsholder.ShardHost`. The obsolete production fallback
  `Hub.launchStandaloneShard` (which called `Manager.ShardManagerFor`) was
  removed. On a
  misconfigured `Hub` with `RequireCoreShards` false, `Hub.LaunchShard`
  refuses launches with `errCoreShardsRequired` while `Hub.DrainShards` and
  `Hub.DrainShardProfile` ignore drains
  ([`shards.go`](../../agents-plugin-tool/internal/holderhub/shards.go#L87-L112)).
  Preserved public `kind=shard` holder serve parsing
  (`cmd/ws-mcp/holder.go:122-128,173-174`) and `Manager.ShardManagerFor`
  (`wsholdergo/ensure.go:402`, used in
  [`standalone_shard_test.go`](../../agents-plugin-tool/internal/holderhub/standalone_shard_test.go))
  stay separate from raw read-only cutover preflight discovery
  (`holderhub/preflight.go:52` via `wsholdergo.Discover` and
  `wsholdergo/discovery.go:192-212,249-288`). Both guards run immediately in
  default and CI suites — AST classification in
  [`self_spawn_guard_test.go`](../../agents-plugin-tool/cmd/ws-mcp/self_spawn_guard_test.go)
  (`TestSelfSpawnGuard`, `TestSelfSpawnDetectionFixtures`,
  `TestSelfSpawnRoleFixtures`) checking recognized self-spawn, carrier, role,
  exception, and transient patterns across non-test `cmd/ws-mcp` and `internal`
  sources, plus runtime census in
  [`three_process_guard_test.go`](../../agents-plugin-tool/cmd/ws-mcp/three_process_guard_test.go)
  (`TestThreeProcessLiveGuard`, `TestThreeProcessStandaloneSelectionRejected`)
  verifying physical Core association, zero standalone shard processes, at most
  3 resident `ws-mcp` PIDs across initial run and same-minor restart, and
  standalone-selection rejection.
- **`0.56.0` T3 compatibility boundary (`(5792)=a`).** See
  [`release-compatibility.md`](release-compatibility.md#scenario-sheet) Row 63
  for full source-backed evidence. Under `dashboard.lock`, `StartDaemon` checks
  the floor, resolves any committed pending intent, and then runs either the
  read-only preflight or the explicitly consented stop/stage and intent write
  before atomically persisting and verifying `daemon-minor-floor=0.56`; only
  after the floor commit does it run idempotent registration/hosted-exec
  reconciliation, session and metadata stores, cutover and cutover agent
  settlement, clear the intent, and publish the endpoint
  (`daemon_start.go:115-305,781-817`). Pre-floor failure leaves the floor and
  data unchanged for original-owner recovery (a consented stop may already have
  stopped holders); post-write failure retains `0.56` and any pending intent
  with no endpoint for forward-compatible recovery. Once durable, `0.56` blocks
  direct `0.55.11` `StartDaemon`, launcher fallback/reconnect, and Electron
  below-floor launch/fallback before metadata open or recovery, while
  at/above-floor candidates recover forward or roll back only through a
  revalidated eligible same-minor LKG
  (`daemon-connect.cjs:193-206,305-392`, `runtime-manager.cjs:1278-1326`);
  malformed or unreadable floors fail closed. `0.55.11` callers receive
  cross-minor proxy refusal or `"update this plugin and restart this session"`
  from the launcher, while updated `0.56.0` callers connect normally and
  same-minor restarts recover existing tenants directly. New readers reopen
  retained `v0.55.11` (`d5135aba`) and dev (`48e01392`) histories free of T4
  loss, keeping old associations cold and wakeable after original-owner
  completion. Explicit `--below-floor`, manual floor deletion, empty-version
  hellos, and direct authenticated holder or store access bypass these
  cooperative guards, stay unsupported, and carry zero T2 recovery guarantee.

- **Holder generations (`internal/holderhub`, `internal/wsholdergo`):** Each
  holder kind is selected by the daemon's captured executable content hash
  (`core-v1-<hash>`, `pty-v1-<hash>`). Generations of another hash continue
  serving their live children and are retired promptly (`retireOtherHashes` ->
  `finalInventory` + `Shutdown`) once every inventory page contains only
  `reserved` or `exited` and acknowledged (`acked`) children (PTY exits require
  explicit acknowledgement). Passive retirement never stops a live child;
  `List`/`Shutdown` errors, incomplete shutdowns, failed authentication, or an
  unknown expected hash retain the generation.
- **In-process lock controllers (`cmd/ws-mcp/holder_lock*.go`, `internal/wslock/anchor*.go`):**
  Hosted `exec.locked` runs and `lock probe` execute inside the Core holder
  without spawning a `ws-mcp lock` controller or `ws-mcp lock-supervisor`
  process. The Core holder (`holderLockStarter`) intercepts pipe-mode `lock`
  child specs whose `argv[0]` matches the holder's own build (`os.SameFile`/size/mtime
  or a 16-entry hash cache) and runs `runLockCommand` in-process over `os.Pipe`
  stdio; mismatched builds, PTY mode, or other `argv` fall back to
  `wsholdergo.NativeStarter()`. Per-job containment uses per-job anchors
  (`wslock.StartAnchor`): on POSIX, a fixed `/bin/sh` gate (new session leader;
  Linux binds `Pdeathsig` on an OS thread kept alive until gate exit) blocks on
  a private admission pipe and `exec`s the payload in place; on Windows, a
  never-resumed suspended `%SystemRoot%\System32\cmd.exe` is placed first in
  the per-job named Job object and then in an unnamed kill-on-close sub-job held
  only by the controller, and the payload is created suspended, assigned to the
  sub-job, and resumed at admission. `AnchorExitCode` preserves the retired
  supervisor's exit mapping (`125` abort, `127` lookup failure, `128+N` POSIX
  signal termination). For display, a holder-hosted lock row reports the Core
  holder's PID (stop still routes by `gc-` child ID via `Hub.Stop`), and
  `GET /holders/metrics` (`SharedProcessPIDs`) omits per-row CPU/RSS for shared
  Go generation PIDs so sibling rows are not charged the Core holder's subtree.
- **Legacy Python holders (`internal/wsholder`):** Retained only for draining
  existing `<dashboard dir>/holders/` Python holder processes (standard library
  only, Python 3.10+, staged to `<dashboard dir>/holders/bin/holder-<hash>.py`
  with `<holder id>/descriptor.json` and `holder.log`, `WS_MCP_HOLDER_PYTHON`)
  started by older pre-Go-holder daemons.
- **Inspection and stop (`GET /holders`, `POST /holders/<id>/stop`):**
  `GET /holders` lists every active holder with its state and cause, recent
  holder start failures, whether the viewer may stop one, and open durable
  sessions as `durable.<reply-id>` with `restart_safe` and `attached`. The
  drawer's holders card shows unattached holders, holders marked not
  restart-safe, and start failures, with a stop button on each unattached one
  for local Origin-verified browsers (hidden from LAN viewers).
  `POST /holders/<id>/stop` stops a holder and its child via protocol when
  attached, or by killing its process group (POSIX) / process tree (Windows)
  after verifying the recorded process start identity (`start_ticks` on Linux,
  creation time within 2 s elsewhere; `409` on mismatch), or uses conversation
  close for `durable.<reply-id>`. Closing the daemon detaches and ends no
  live holder, except a finished, idle spawned worker's, which it asks to stop
  (see Daemon replacement and process ownership).

Legacy Python holder tests: `go test ./internal/wsholder/` runs real Python
holders (skipped without Python 3.10+ on `PATH`), and
`python3 -m unittest discover -s agents-plugin-tool/internal/wsholder/tests`
runs the script's own tests; Go Core/PTY holder and generation tests live in
`internal/wsholdergo/` and `internal/holderhub/`.

## Plugin-Managed Startup

Codex plugin bundles can reference plugin-local MCP configuration:

```json
{
  "skills": "./skills/",
  "mcpServers": "./.mcp.json"
}
```

The plugin-local `.mcp.json` starts the runtime through the Python launcher:

```json
{
  "mcpServers": {
    "ws": {
      "command": "python3",
      "cwd": ".",
      "args": ["./bin/ws-mcp-launcher.py", "serve", "--stdio"],
      "startup_timeout_sec": 30,
      "tool_timeout_sec": 600
    }
  }
}
```

`cwd: "."` is intentional. Codex normalizes it to the installed plugin cache so
`./bin/ws-mcp-launcher.py` resolves inside the plugin package. Because that also
makes the MCP process cwd the plugin cache, tools must not infer the project
root from process cwd.

The launcher exports `WS_MCP_PROJECT_ROOT` when it can infer the caller project
root from the parent Codex process. Skills may still pass explicit absolute
roots for compatibility, and lead actor setup should pass the repository's
absolute filesystem path.

Native Windows plugin-managed startup uses the same Python launcher. Windows
users need a working `python3` command on `PATH`; if the Windows Store alias is
present without Python installed, install Python 3 and refresh the plugin.

## Daemon-Hosted MCP

Every product command uses the Python launcher. `serve --stdio` copies MCP
bytes to the cache root's dashboard daemon; other commands run in-process
handlers there through the authenticated CLI transport. CLI commands, including
mailbox stream and one-shot waits, have network-only authority on initial
connect and retry: they never repair, stage or start a runtime. An unavailable
daemon yields an explicit error/backoff. `version` can read
live health or content-bound build metadata locally. The only ws executable
launch is a needed daemon start/replacement, never a probe or fallback.
`WS_MCP_LAUNCHER_DIRECT` is obsolete and cannot restore an executable bypass.

Finding and starting the daemon (`DaemonLink` in the launcher):

1. The daemon directory is `<cache root>/dashboard`, the cache root being
   `WS_CACHE_HOME` (absolute, symlinks resolved when it exists) or
   `~/.cache/ws@kang-sw-devenv`, as `wsstate.CacheRoot` resolves it; the test
   `test_cache_root_and_staged_name_follow_the_go_rules` pins the parity.
2. `endpoint.json` names the port and token; `GET /health` answers the
   daemon's version, `build_time`, and `content_hash` (the sha256 of the
   daemon's executable). For an unreachable endpoint, the launcher probes
   Go's `dashboard.lock` non-blockingly to prove absence; it does not consult
   the recorded PID. Only a held or unqueryable lock gets the 20-second swap
   grace. A cold cache or a stale endpoint with a free lock starts without
   that wait. After starter coordination and a health recheck, a lock still
   held or unqueryable refuses absence-based startup; a connected port that
   never answers is diagnosed as hung. TCP handshake failure alone establishes
   only unreachability. A missing health route or version field falls back to
   the existing `/mcp` hello's
   returned version, not to executable inspection.
3. Ordinary startup starts an absent daemon or replaces an older numeric
   core using the selected runtime. Equal cores keep the healthy daemon,
   regardless of suffix, timestamp or hash (`keepRunning` in Go,
   `needs_start` in Python). Explicit `daemon-start --replace` bypasses the
   launcher's lifecycle keep shortcut and requests one equal-core swap;
   Go consumes that request before checking the successor.
   On Windows (`ws-mcp-launcher.py`, `desktop/electron/daemon-publish.cjs`,
   `daemon-launch.cjs`, `internal/wsdashboard/spawn_stable_windows.go`), callers
   acquire `bin/ws-mcp-dashboard.publish.lock` (exclusive share-mode-zero open;
   lock order is `launcher-start.lock`, then `ws-mcp-dashboard.publish.lock`)
   and publish verified staged bytes to the canonical
   `<daemon dir>/bin/ws-mcp-dashboard.exe` by temp copy, SHA-256 verification,
   and rename-aside (`ws-mcp-dashboard.exe.ws-mcp-dashboard.<temp>.tmp.old`,
   with rollback on rename failure and opportunistic aside cleanup). If the
   canonical image already matches the candidate hash, no publish occurs; if it
   is missing/unreadable or no live daemon runs, the caller publishes directly
   and runs `ws-mcp-dashboard.exe`; if a live daemon runs from a differing
   canonical image, the caller releases the publisher lock and executes its own
   runtime binary with `WS_MCP_DAEMON_START_SERVE=1` so Go arbitrates (`Ensure`
   `keepRunning`) and only a winning replacement publishes. The hashed
   `ws-mcp-dashboard-<sha256[:16]><ext>` twin (`StageExecutable` /
   `LaunchCandidate`) is still written and retained with schema-1
   `last-running-executable.json` for older launchers (and used on Windows and
   macOS by `PrepareHolderLaunch` to restore canonical bytes if a running daemon
   sees canonical drift when no starter holds `launcher-start.lock`). New
   Windows code never executes the twin. On macOS, the Python starter still runs
   the staged twin when `bin/ws-mcp-dashboard` does not match
   (`agents-plugin-wsflow/bin/ws-mcp-launcher.py:1954-1959,1996-2006`), while
   winning daemons and holders execute only canonical `bin/ws-mcp-dashboard`.
   `LaunchCandidate` stages only the twin without taking the publisher lock.
   Go's winning detached launch (`internal/wsdashboard/spawn_launch_darwin.go`
   / `spawn_launch_canonical.go`) acquires the Go-only `gofrs/flock`
   `bin/ws-mcp-dashboard.publish.lock` (lock order `launcher-start.lock`, then
   `ws-mcp-dashboard.publish.lock`, no Node/Python changes), publishes the
   canonical single-link `0755` `<daemon dir>/bin/ws-mcp-dashboard`, and spawns
   via direct `setsid` to preserve kernel starter ancestry while holding the
   lock through `wsexecidentity.Await` (`WS_DASHBOARD_EXPECTED_HASH`). Core,
   PTY, and Shard holder launches share `PrepareHolderLaunch` without handle
   pinning and retry bounded `wsexecidentity.Await`/fresh-or-forwarded mismatch
   races up to 3 total attempts (`internal/wsholdergo`). On Linux, callers
   execute their own launch image.

   Callers pass `WS_MCP_DAEMON_START_SERVE=1` (consumed and scrubbed
   immediately) and `WS_DASHBOARD_EXPECTED_HASH=<sha256>` alongside
   `daemon-start --build-time <mtime ms>`. When `WS_DASHBOARD_EXPECTED_HASH` is
   set, the child prints `WS_EXECUTABLE_IDENTITY <sha256>` on stdout before
   daemon/holder work (`internal/wsexecidentity`); the parent holds the
   publisher lock only until that line (or legacy outcome JSON / child exit
   for older binaries). A `daemon-start` winner already running from the target
   image serves as the daemon in-process (`cmd/ws-mcp/daemon_start_serve*.go`)
   after printing the identity and JSON outcome (`outcome`, `port`, `pid`,
   `version`) lines—unless on Windows it runs inside a Job object without
   `WS_MCP_DAEMON_JOB_LIFETIME=1`, in which case it falls back to detached
   spawn (preserving `WS_DAEMON_BREAKAWAY_DENIED=5` retry). Both Python
   (`ws-mcp-launcher.py`) and Electron (`daemon-starter.cjs`) start the child
   detached/new-session, read the identity and outcome lines, close caller pipe
   ends, and do not wait for the serving daemon to exit. When the caller sets
   `WS_MCP_DAEMON_START_PROGRESS=1`, optional
   `{"startup_progress":{"stage":<name>,"seq":<n>,"total":7}}` lines may appear
   between the identity line and the terminal outcome line (stages in order:
   `lock`, `metadata`, `subsystems`, `agents`, `server`, `index`, `ready`;
   defined in `internal/wssplash/event.go`). Callers must skip lines carrying
   `startup_progress` and treat only the JSON outcome line as terminal;
   progress writes never block startup. On Windows, without
   `WS_MCP_DAEMON_NO_SPLASH` (or desktop callers, CI, or SSH), a cold start
   slower than the 250ms grace delay may show the internal
   `ws-mcp startup-splash` helper subcommand window (`internal/wssplash`),
   which is not a user-facing command. Core/PTY holder launches bind identity
   the same way via `WS_HOLDER_GO_IDENTITY_LINE=1` and
   `WS_HOLDER_GO_EXPECTED_HASH`.
   A starter the dashboard does not apply to (no dashboard manifest, or
   `WS_MCP_NO_DASHBOARD=1`) does not decide the LAN mode, the same rule as
   for a hosted session below: a running daemon keeps its mode, and with
   none running the global file's `dashboard.lan_enabled` decides.
   Python launchers and `scripts/dev.py` acquire `launcher-start.lock` before
   invoking the Go starter (and before `ws-mcp-dashboard.publish.lock`) and hold
   it through health confirmation or bounded failure. Waiting launchers poll
   health within the 75-second budget.
   Detached successors wait up to 180 seconds for predecessor lock release;
   the default post-handoff start wait is 195 seconds. The Go starter's outer
   default budget is 945 seconds (195 + 2 * (180 + 195)); Python mirrors it,
   and Electron's explicit 90-second start wait gives a 735-second budget.
   `scripts/dev.py` gives the starter at least 960 seconds (975-second lifecycle
   budget before contention), but an exited `unavailable` starter gets only a
   five-second REST reconciliation window, capped by the remaining deadline.
   Failure diagnostics report the PID captured before replacement and whether
   the singleton lock is free or held/unqueryable. These observations never
   authorize terminating the predecessor or durable children.
   Plain `daemon-start` leaves `launcher-start.lock` to its caller, including
   same-minor launchers that predate `WS_MCP_LAUNCHER_START_LOCK_HELD=1`. When
   supplied, the Go starter consumes the marker before spawning a child.
   Daemon-initiated LAN changes acquire the lock in Go (direct `ws-mcp serve`
   is retired). Electron cannot take the byte-range `launcher-start.lock`; its Go child
   joins it (`JoinStarterLock`) when `--desktop-start` or
   `--require-independent-lifetime` is set and `WS_MCP_LAUNCHER_START_LOCK_HELD=1`
   is absent. Electron invokes `daemon-start --desktop-start` through its native
   starter (`agents-plugin-tool/desktop/electron/daemon-launch.cjs`,
   `launchCandidate`). On replacements through `Ensure`, the successor
   reports readiness before the starter requests an incumbent drain.
   Staging reuses matching hashes and failed copies clean only their own temp
   file. Settled artifacts are collected only by the daemon's background cache
   GC (startup plus every 6 h; `WS_CACHE_GC=off` and `WS_CACHE_GC_*` override
   it), never on a start path: it keeps the running executable, the macOS
   stable `ws-mcp-dashboard`, the build `last-running-executable.json` names,
   builds under 24 h, every non-`ws-mcp-dashboard-<sha16>` entry (including
   Windows `ws-mcp-dashboard.exe`, `ws-mcp-dashboard.publish.lock`, and any
   retained `.tmp.old` asides), and the
   newest five builds, and removes older builds past 7 d with their
   `.metadata.json` sidecars. The same pass trims `dashboard/rollback/`
   (7 d / newest 3) and the wsstate-owned `proj/` areas (`review-paths`,
   `report-paths`, `prompt-paths`, `tmp` 14 d; `shared/docs` 30 d; 2 GiB LRU
   cap each; deleted `project@worktree` directories after 14 d with no
   session naming them); anything under 24 h is skipped.
   The same gated pass also discards native transcripts (closed children at
   0 grace and closed leads after 24 h), cleans orphan native artifacts after
   a 24 h mtime grace within managed `<cache>/dashboard/slots/`, and
   runs deferred background child-proof retention and release (`64` hot catalog
   rows per serialized pass with `12 h` no-progress-cycle backoff, bounded
   `32`-entry and `64 KiB` inbox checks, and removed-project fallback) alongside
   session retention GC across `sessions.db`, `proj/` local `do-state.db`
   scopes (`32` rows per chunk, re-verifying root, project, and database
   identity across released chunks), and `mailbox-history/` once startup refresh,
   current-boot archive reconciliation, and legacy import complete (see Session
   key store). These steps use the shared `WS_CACHE_GC=off` gate, coalesce
   first owned startup registration hints (`PruneRegistrationsFor`) without
   scanning, and keep startup archive reconciliation free of `sessions.db`
   lookups while still walking the catalog. Failed native transcript or staged
   artifact removals retry when rescanned, while bounded local `do-state.db` and
   `mailbox-history/` cursors continue past failures or contention and retry
   affected items on wrap.
   The launcher then waits up to
   `DefaultStartWait` + 5 s (Windows
   + 10 s) for a healthy daemon and applies the replace rule to the one
   that answers: when that is still the older daemon (it refused to stop,
   or won the lock race), the adapter diagnoses the failed replacement and
   retries; no second server is launched.
4. Hosted stdio launches set `WS_MCP_HOSTED_PACKAGE=1`: they neither repair nor
   download a plugin runtime and do not wait for a local rsrc tree. Healthy
   daemons are followed without package-contract-driven replacement. After
   absence is proven and starter coordination is acquired, the launcher reads
   `last-running-executable.json`, validates its retained path/content hash,
   and starts that build (on Windows, publishing those verified bytes to
   `bin/ws-mcp-dashboard.exe` under the publisher lock rather than executing
   the twin). Each later restart rereads the record, so a launcher
   surviving replacement never pins its original build. A missing/corrupt record
   refuses restart. External plugin launchers keep their own runtime and
   repair path.
5. The current hello rejects another minor. A newer same-minor daemon is
   used as is, with no mandatory local binary or metadata upgrade. The
   mixed-version guards ticket separately owns cross-minor acceptance,
   notices, schema guards, and tool-list refresh.

A hosted session's global `dashboard.lan_enabled` can switch the daemon's
LAN mode (the daemon respawns itself with the other setting), but only a
session that takes part in the dashboard has a say: a hello whose server
declares no dashboard manifest, sets `WS_MCP_NO_DASHBOARD=1`, or reads a
global config other than the daemon's (a different `WS_CONFIG_HOME`) never
changes the mode, so two harnesses with different config homes cannot flip
the daemon back and forth.

Drain: a daemon being replaced drains its hosted sessions within
`DefaultLockWait` − 1.8 s, then releases its lock and endpoint so the
successor proceeds, and only then waits for the calls still running (up to
two minutes, `hostedCallLinger`) before the process exits: a `git.commit`,
`git.merge`, or `tickets.close` in flight finishes and its answer is
delivered on the old connection before it closes. A draining server refuses
a new request with `-32000` "server draining", and the drain cancels a
blocked `exec.result` wait at once, which answers with the job state it
finds. A CLI-mode `mailbox wait` is cancelled by the drain (exit 130).

Compatibility and version inspection execute zero ws binaries: the live
identity comes from `/health` or the existing hello; staged identity comes
from a SHA-256-bound `<binary>.metadata.json`. A missing stamp requests
verified release repair or a source rebuild, never a temporary MCP server or
an executable capabilities/command/version probe. Inspection alone never
starts a daemon.

Unavailability is explicit: stderr includes "dashboard daemon not reachable"
and the underlying cause. MCP requests receive `-32000` with their original
IDs when a sent request's outcome is unknown; no tool side effect is replayed.
Requests not yet sent wait up to 75 s for the daemon, re-reading its endpoint
about every 3 s; exhaustion adds `(waited 75s for the dashboard daemon)` to
the existing error. This includes MCP `initialize`, `tools/list`, and
`tools/call`, and one-shot CLI forwarding before its command-carrying hello
is sent. A failure after sending that hello or an MCP request is not retried.
Codex Stop retains its fail-open exit 0.

Reconnect: when the connection ends while the client is still attached (the
daemon was replaced or died), the session MCP proxy connects again (giving a
successor the swap grace only when the unreachable endpoint's singleton lock
is held or unqueryable, before coordinated absence startup), re-sends the
client's captured `initialize` request under an id of its own
(`ws-mcp-launcher-replay-<n>`, so a late answer from the old daemon can never
be mistaken for it) and drops its
answer, re-sends `notifications/initialized`, and answers every request that
was in flight with a JSON-RPC error (`-32000`, "ws-mcp daemon connection was
replaced"); the client never sees the server go away. Reconnecting is
paced: a connection the daemon closes within 2 s counts as a quick close;
retries wait at least 3 s, rising by 0.5 s × the count to a 5 s cap. Three
quick closes, failed starts, refused hellos, and reconnect failures never
switch to a child server. In-flight calls fail before waiting for recovery;
calls not yet sent wait within the 75 s budget instead. The stdio proxy stays
alive even after a `tools/list` wait expires, so later requests can use the
successor. A hosted server for a reconnected session re-registers that session's
mailbox presence on its first keyed call and keeps the owner pointer and the
`WS_MAILBOX_AUTO` stem its predecessor published, provided
that record is still live (its PID alive and `last_seen` within the ten-minute
liveness threshold); a stale record under a reused PID is replaced whole, and
among several live auto records the first name in order is the one kept.

Client EOF: when the client closes the proxy's stdin, the proxy half-closes
the daemon stream for writing and keeps copying answers to its stdout until
the daemon closes the stream or 10 s pass (`PROXY_DRAIN_SECONDS`), so a
response to the client's last request is not dropped.

Wire format (`internal/wsdashboard/proxy.go`): `GET /mcp HTTP/1.1` with
`Upgrade: ws-mcp`, `Connection: Upgrade`, and `Authorization: Bearer <token
from endpoint.json>`, from a loopback peer (also in LAN mode) with no
`Origin` header; the daemon answers `101 Switching Protocols` (401 for a
missing or wrong token, 403 for a non-loopback peer or a browser Origin, 426
without the upgrade headers) and the connection becomes a raw
newline-delimited stream with no framing. The launcher's first line is the
hello, one JSON object:

```json
{"protocol": 1, "mode": "mcp" | "cli", "argv": ["serve", "--stdio"],
 "cwd": "<launcher cwd>", "project_root": "<WS_MCP_PROJECT_ROOT or empty>",
 "env": {"<every variable of the launcher's environment>": "..."},
 "harness": "", "owner_pid": <launcher pid>, "version": "<runtime.json plugin_version>"}
```

Path-valued ws variables in the hello (`WS_CACHE_HOME`, `WS_CONFIG_HOME`,
`WS_RSRC_ROOT`, `WS_SKILLS_ROOT`, `WS_MCP_PROJECT_ROOT`, `WS_WORKTREE_DIR`,
`WS_MCP_DEBUG_LOG`, `WS_MCP_RUNTIME_BINARY`, `WS_MCP_RUNTIME_DIR`, and each
entry of `WS_MCP_CONFIG_MANIFESTS`) are made absolute against the launcher's
cwd before sending: a harness may set them relative (Codex's `.mcp.json`
names `./config-manifest.json` with cwd `.`), and the daemon would resolve
them against its own cwd.

The daemon answers one line, `{"ok": true, "version": "<daemon version>",
"pid": <daemon pid>}` or `{"ok": false, "reason": "..."}` (a protocol other
than 1, an unknown mode, an empty `cwd`, a missing `env` or `owner_pid`, a
version outside the daemon's minor, or a malformed CLI hello), closing the connection after a refusal. After `ok` the stream is the MCP session in `mcp` mode: the daemon
builds one `mcp.Server` from the hello (`NewServerWithOptions`: the hello's
environment is the server's whole environment and that of every subprocess
its tools start, `owner_pid` is its PID for mailbox presence and listening
markers, the debug event ring and `WS_MCP_DEBUG_LOG` are its own, while
resource and workflow-skill/template reads select the daemon's embedded package
by `WS_MCP_NAMESPACE` (`wsflow`, otherwise `ws`). Hello resource paths and
hello `WS_RSRC_DEV_CHECKOUT` do not redirect those reads. Startup diagnostics such as a rejected
config manifest go to the daemon log and the connection's debug events). The
harness is detected from `initialize` as on stdio; the hello's `harness` is
an optional hint. Closing the connection ends the session: its dashboard
session, its mailbox presence, and any wait it holds.

HTTP route (`internal/wsdashboard/proxy_http.go`): a session the agent runner
hosts reaches the same server with no launcher, by MCP Streamable HTTP with
JSON responses only. It exists only when the daemon hosts MCP sessions and its
agent runner implements `AgentMCPTokenHost`. `POST /mcp/session` carries one
JSON-RPC message with `Authorization: Bearer <per-session token>`, from a
loopback peer with no `Origin` (403 otherwise); the token is resolved on every
request (401 for a missing, unknown, or void one) to the hello a launcher would
have sent, and other methods (a client's SSE `GET`, its exit `DELETE`) get 405.
No `Mcp-Session-Id` is issued: the token is the session, one per token, built
by the same `acceptProxy` and counted, drained, and closed with the stdio
sessions; voiding the token (re-issue, process exit, close) cancels its calls
in flight and ends it. A request
is answered in its POST's body once the session writes the answer with that
id; a notification or client response gets 202; a POST whose client goes away
sends `notifications/cancelled` for its id; a session end answers `-32000`
"ws-mcp session ended". A token's first message that is not `initialize` (its
client initialized against a replaced daemon) is preceded by a replayed
`initialize` (id `ws-mcp-http-replay-<n>`, `clientInfo` mapped from the
hello's harness, answer dropped) and `notifications/initialized`. A body is
limited to 65535 bytes (413), must be one JSON object (400: `-32700` invalid
JSON, `-32600` batch), and is compacted to one line; a duplicate in-flight id
gets `-32600`. A refused hello answers 403 and a draining daemon 503, each
with a JSON-RPC error body.

AGY sharded-worker idle-stop exception (`internal/wsagent/worker_mcp_recycle.go`).
For a resumable, non-ephemeral, non-silent AGY persistent worker exiting cleanly
on `idle_timeout` while its shard host stays live, only the capability token
(`r.tokens`) is revoked while the bearer token and HTTP session stay parked. A
`superseded_core` stop labelled `idle_timeout` bypasses parked retention (Row 81
preserved). While
parked, an atomic admission guard fails closed for new local and forwarded
`tools/call` dispatch with no side effects. Protocol housekeeping (`initialize`,
`tools/list`, `ping`, notifications) keeps the session live without reopening tool
authority. On restart, in-place reuse requires `startChild` to prove the same
`(coreGenID, tenantID, pid)` tuple and immutable policy/hello inputs (URL, harness,
cwd, env except `EnvPiToken`, and cached policy/`fileWrites` fields) with a fresh
forwarding capability. Tool access resumes only after successful session open.
Terminal exits void the entry. A periodic runner sweep (`sweepDeadParkedMCP`) also
voids parked entries after detecting physical host exit and clears their stored
MCP fields while preserving resumability. A positive live-PID check never
substitutes for full tuple verification on wake, and fresh credentials are used
after mismatch or retirement.

Who uses it (`internal/wsagent/mcp_session.go`): a hosted Claude process the
runner starts while it knows its daemon endpoint. Every start draws a new
token; the harness gets the URL and token in `WS_MCP_SESSION_URL` and
`WS_MCP_SESSION_TOKEN`, never in argv or a file. A worker's and a lead's
inline `--mcp-config` entry `ws` is the HTTP server; a lead loads no ws
bundle, so it has exactly one ws server, named `ws`. (A lead an older daemon
started ran a hosted variant of its bundle under `<daemon
dir>/hosted-bundles/`, whose server is `plugin:<package>:<package>`; the lead
result mapper still accepts those names for a rejoined process.)
A held lead's token is kept in its `agent.json` (`mcp_token_secret`) with its
URL (`mcp_url`), the ws-mcp environment its hello was built from (`mcp_env`:
the package its ws-mcp was resolved from) and
the holder it was drawn for (`mcp_holder_id`), so a daemon that rejoins the
process restores the token and its hello without resolving the package again.
When the recorded URL is not the rejoining daemon's (it listens on another
port) or the hello is missing, the process restarts at its first idle point
with a new token; when the record names another holder (a daemon without
this route started the process again over stdio), the token is forgotten and
nothing restarts. With no endpoint the `ws` entry is the bundled stdio
launcher instead. A daemon without this route (an older
one rejoining an HTTP lead) answers its calls `401 login_required` until the
process restarts.

In `cli` mode the daemon dispatches the existing command argv in-process.
An optional `stdin` string carries Codex Stop JSON or `git commit
--description-file -` input; older hellos omit it. A relative `--root`
resolves against the hello's `cwd`; stores, manifests, tool restrictions,
subprocess environment and owner identity belong to that hello, never another
package's daemon-wide values. The daemon answers in frames, one
JSON object per line: `{"stream": "stderr", "data": "..."}` for each stderr
write as it happens, then one `{"final": true, "exit_code": <n>, "data":
"<the whole stdout>"}`, `exit_code` always present (0 included). An explicitly
streaming command (`mailbox wait --stream`) instead sends live stdout in
`{"stream": "stdout", "data": "..."}` frames before its final frame; ordinary
one-shot stdout remains buffered. The
launcher writes them as UTF-8 bytes to its own stderr and stdout and exits
with `exit_code`. Closing the connection (the launcher exits, or the
daemon drains) cancels the wait at once and clears its listening marker
(`exit_code` 130, "interrupted"). A hosted wait rechecks on an in-process
signal (a mailbox send by a server the daemon hosts, a board-answer inbox
write, or a nudge) with a five-minute lost-notification backstop poll.
The daemon's undelivered-mail maintenance likewise discovers queue stores
at startup and every five minutes, visiting changed stores and pending
notice deadlines between scans; presence-only heartbeats do not schedule
maintenance. Failed notice delivery retains its 30-second retry cadence.

`mailbox wait --stream` emits one JSON line per arrival without draining and
keeps its listening marker until interruption, client disconnect, or parent
death. `--timeout` becomes the unchanged-pending-arrival reminder interval
(default 10 minutes), not a process deadline; an empty timeout emits nothing.
The Claude mod reuses that child across wakes and restarts it when board flags
change. A rejected stream flag (usage/unknown-flag diagnostics, or a nonzero
exit before any arrival) selects the one-shot loop for the remaining session.
Model-armed waits keep the one-shot contract.

## Launcher Environment

Current launcher inputs:

| Variable | Purpose |
|----------|---------|
| `WS_MCP_RUNTIME_DIR` | Override the runtime binary directory; defaults to plugin-local `.runtime/<os>-<arch>`. |
| `WS_MCP_RUNTIME_BINARY` | Exact repaired runtime binary path exported by an external plugin launcher for async worker recovery. Hosted launchers choose the retained executable only at necessary daemon restart. |
| `WS_MCP_HOSTED_PACKAGE` | Internal hosted-launch marker (`1`): the staged launcher has no plugin runtime and restarts from the daemon's last-running-executable record. Cleared from the daemon starter's environment. |
| `WS_DASHBOARD_EXPECTED_HASH` | Internal launch-identity binding (`<sha256>`): consumed and unset by `wsexecidentity.VerifyEnvironment`; instructs the started process to hash `os.Executable()` and emit `WS_EXECUTABLE_IDENTITY <sha256>` before `daemon-start` or holder work begins so the parent can release `ws-mcp-dashboard.publish.lock`. |
| `WS_MCP_DAEMON_START_SERVE` | Internal opt-in (`1`): consumed and unset by `daemon-start`; when running from the target image (Windows canonical, macOS stable, Linux own exe) and allowed by job-lifetime rules, `daemon-start` wins arbitration and serves as the daemon in-process instead of spawning a second process. |
| `WS_MCP_LAUNCHER_START_LOCK_HELD` | Internal starter-lock marker (`1`): consumed and unset by `daemon-start`; marks a caller (Python launcher or `scripts/dev.py`) that holds `launcher-start.lock` until reading the outcome and confirming health, so Go does not re-acquire it. |
| `WS_MCP_DAEMON_JOB_LIFETIME` | Internal/test Windows job-containment opt-in (`1`): explicitly permits daemon breakaway fallback / in-process serving inside an existing Windows Job object; unset or `0` preserves breakaway enforcement (`WS_DAEMON_BREAKAWAY_DENIED=5` retry). |
| `WS_MCP_DAEMON_NO_SPLASH` | `1` or `true` (case-insensitive, trimmed) disables the standalone Windows `startup-splash` helper (`wssplash.EnvNoSplash`). `daemon-start --desktop-start` / `--require-independent-lifetime` sets it in its own environment (`cmd/ws-mcp/proxy.go`), so in-process serving and any detached successor/daemon descendants inherit it; `scripts/dev.py` sets it for dev daemons; tests launching `ws-mcp dashboard` on Windows set it so no real splash window appears. |
| `WS_MCP_DAEMON_START_PROGRESS` | Internal opt-in (`1`): consumed and unset by `daemon-start` (`consumeDaemonStartProgressEnvironment()` in `cmd/ws-mcp/daemon_start_serve.go`); the winner emits non-blocking `{"startup_progress":{"stage":...,"seq":...,"total":...}}` JSON lines on stdout ahead of the terminal outcome line. Set by `desktop/electron/daemon-launch.cjs` alongside `--desktop-start`. Its presence also suppresses the standalone splash (the desktop renders progress itself). Older runtimes ignore it (T0). |
| `WS_HOLDER_GO_IDENTITY_LINE` | Internal holder bootstrap opt-in (`1`): instructs `ws-mcp holder serve` to emit `WS_EXECUTABLE_IDENTITY <sha256>` before printing its JSON discovery record (scrubbed before child launch). |
| `WS_HOLDER_GO_EXPECTED_HASH` | Internal holder bootstrap expectation (`<sha256>`): verified by `ws-mcp holder serve` against `os.Executable()` during identity binding and scrubbed before child launch. |
| `WS_MCP_BOOTSTRAP_BINARY` | Copy a prebuilt local binary into the runtime directory. |
| `WS_MCP_BOOTSTRAP_URL` | Download a prebuilt binary when no runtime binary exists. |
| `WS_MCP_BOOTSTRAP_SHA256` | Optional SHA-256 checksum for `WS_MCP_BOOTSTRAP_URL`. |
| `WS_MCP_RELEASE_REPOSITORY` | Override the GitHub release repository from `runtime.json`. |
| `WS_MCP_RELEASE_TAG` | Override the release tag from `runtime.json`, for example `v0.57.0`. |
| `WS_MCP_RELEASE_BASE_URL` | Override the full release asset base URL; useful for local file or HTTP smoke tests. |
| `WS_MCP_LAUNCHER_DEBUG` | Print launcher diagnostics to stderr when set to `1`. |
| `WS_CODESIGN_IDENTITY` | macOS local dev builds only: code-signing identity name or SHA-1 passed to `codesign --force -s "$WS_CODESIGN_IDENTITY" -i dev.ws.mcp <binary>` before SHA-256 metadata generation; unset leaves builds untouched, and a signing failure aborts the build. |
| `WS_MCP_LAUNCHER_DIRECT` | Obsolete; ignored. It never enables executable fallback. |
| `WS_MCP_PROJECT_ROOT` | Project root default for root-aware tools and CLI commands when no higher-priority root exists. |
| `WS_RSRC_DEV_CHECKOUT` | Explicit daemon-process-only repository checkout for package inputs (rsrc, workflow skills/templates, and manifests). Uses the package's canonical directory, logs the override, and permits live playbook edits. Never honored from a connection hello. Production embeds always win over `WS_RSRC_ROOT`. |
| `WS_MCP_DASHBOARD_DEV_SOURCE` | Read once by `ws-mcp dashboard` at startup: the `agents-plugin-tool` source root the daemon serves dashboard and whiteboard page assets from instead of the embedded copies; it becomes generation 1 of the live-source mechanism. Unset is off. A running daemon switches or reverts the source at runtime through `POST /api/dev/live-source/swap` and `POST /dev/ems/revert`, with no restart or env var (see Dashboard daemon, Dev assets). |
| `WS_MCP_DASHBOARD_PPROF` | Read by `ws-mcp dashboard`: `1`/`true`/`yes`/`on` serves `net/http/pprof` under `/debug/pprof/` to loopback viewers only, never to a LAN-token request (see Dashboard daemon, Profiling). Unset is off: the routes do not exist. |
| `WS_MCP_HOLDER_PYTHON` | Read by `ws-mcp dashboard` for legacy Python holders (`internal/wsholder`): the Python interpreter that runs legacy session holders (see Dashboard daemon, Session holders). Go Core/PTY holders do not use Python. The launcher sets it to its own interpreter on the daemon-start step unless it is already set; unset, the daemon uses `python3` on PATH. |
| `WS_MCP_NO_AGENT` | Product-mode gate for agentless distributions such as wsflow. |
| `WS_MCP_NO_DASHBOARD` | `1`/`true`/`yes`/`on` turns the dashboard off for this ws-mcp whatever `dashboard.enabled` resolves: no session registration, no prune (the daemon itself is started by the launcher, never by this ws-mcp). The agent runner sets it on the ws-mcp it attaches to a conversation. |
| `WS_HOSTED_SESSION` | `1`/`true`/`yes`/`on` marks a session the dashboard daemon hosts; the daemon sets it, with `WS_HOSTED_SESSION_KEY` and `WS_HOSTED_SESSION_ROW`, on the harness it spawns. Every process below that harness inherits the three, so each reader (this ws-mcp and the Claude mod) honours them only when the row names its own harness process (see `WS_HOSTED_SESSION_ROW`), resolves that once, and never becomes hosted later. Hosted, this ws-mcp neither registers, heartbeats, nor prunes (the daemon writes the session's registration) but still nudges the daemon and names the daemon's page in `whiteboard.update`; `ferrule` returns the hosted key for a parent-less lead bootstrap and refuses a re-login with any other key; every tool call that omits `session_key` runs with the hosted key, and one that passes a key other than the hosted key or a descendant session's (Key rule above) is refused, `workflow_manual` included; child mints are unchanged. Set without a key, it changes nothing here. Unset is off. |
| `WS_HOSTED_SESSION_KEY` | The parent-less lead key the daemon minted for the session it hosts, read only while `WS_HOSTED_SESSION` is on; the session's key stays fixed to it. |
| `WS_HOSTED_SESSION_ROW` | Absolute path of the hosted session's `registration.json`. Its `host_pid` is the one harness process the flag holds for: equal to the reader's harness PID, hosted; another nonzero PID, an ordinary session, silently (a nested harness, a CLI call from the session's shell); 0, absent, or unreadable, read again about every 100 ms for about 3 s, then an ordinary session with one warning. Unset (an older daemon, a stray flag) is not hosted. The harness PID is `WS_MCP_HARNESS_PID` for ws-mcp (with a Windows `cmd.exe` wrapper skipped, see that row), the mod's own process for Claude (read as the parent of a host command; on Windows, when that parent is the `cmd.exe` shell the host command ran through, that shell's parent, by the same one-level rule). |
| `WS_MCP_HARNESS_PID` | Set by the launcher on every start to its own parent PID, over any inherited value: the harness that started this ws-mcp. The runtime reads it as that harness's PID, except on Windows when that process is a `cmd.exe` (the wrapper a harness commonly starts a stdio server through): then its parent. Exactly one level is skipped, so a harness nested under another still tells itself from the outer one, and a failed process lookup keeps the PID as set. It reaches the runtime via the `/mcp` hello's `env` for a daemon-hosted connection, so it is per caller. A ws-mcp started without the launcher has none and is never hosted; `ws-mcp dashboard` drops it, with the three `WS_HOSTED_SESSION*` variables, from its own environment at start, so the conversations it spawns inherit no session's. |
| `WS_MCP_ALLOWED_TOOLS` | Comma list of ws tool names; when set, `tools/list` advertises and `tools/call` accepts only these. A hosted lead whose descriptor opts into `CallFallback` also gets `call`; naming `call` in an allowlist alone never enables it. Its inner tool still obeys this allowlist and the normal dispatch gates. Fallback discovery applies permission and role gates using its optional `session_key` (implicit on hosted connections); without a known key it hides role-gated tools. The agent runner sets the allowlist to a profile's ws tools. `tracker.show`, `tracker.ui`, and `git.search` are listed and callable only when it names them. |
| `WS_MCP_PI_TOKEN` | Per-process worker-delegation capability for the daemon's `POST /agents/by-token/<op>` route. With `WS_MCP_PI_ENDPOINT` and no local runner, ws-mcp forwards `agent.*` and authorized legacy Pi history calls to that route. The variable keeps its historical name for installed readers. |
| `WS_MCP_PI_ENDPOINT` | Set beside `WS_MCP_PI_TOKEN`: the dashboard daemon's loopback base URL. `WS_MCP_PI_TOKEN`, `WS_MCP_PI_ENDPOINT`, and `WS_MCP_AGENT_SESSION_KEY` are scrubbed from child process environments. |
| `WS_MCP_NAMESPACE` | Caller-visible MCP namespace. Empty/unset, legacy `ws`, `wsflow`, and custom display namespaces all resolve the canonical wsflow resources; the namespace does not select capability policy. |
| `WS_MCP_SETUP_TOOL` | Advertised setup tool name override; empty or unset defaults to `ws.setup`. |
| `WS_MCP_CONFIG_MANIFESTS` | Caller-owned adapter config manifests, separated by the platform path-list separator (`:` POSIX, `;` Windows); `;` is accepted everywhere. Declared keys become `config.tune`-writable, cataloged by `config.list`, and typed in `config.get`; rejected manifests appear in stderr and `config.list`. Manifest-declared (and `extraDeclaredConfigKeys`) keys that are global-only automatically require a lead `session_key` for `config.tune` (`RequiresLeadAuthority` derived from `wsconfig.GlobalOnly`), matching hand-written global-only rows. Both wsflow launch configs list `config-manifest.json` (`claude.`; conservative defaults pinned by `TestShippedClaudePackageDefaults`), `agy-config-manifest.json` (`agy.`; model wait 0, retries 3, stall log check on, HTTP/2 frame trace off), and `dashboard-config-manifest.json` (`dashboard.`; enabled on, port 29417, global-only LAN off). Hosted stored `ws` selections use these same defaults; explicit user overrides remain effective. Stall log checking cuts a hosted agy model wait only when its worker log has no response headers; HTTP/2 tracing uses `GODEBUG=http2debug=2` and `agy-http2-frames.log`. Codex paths are relative to plugin-root `cwd: "."`; Claude paths use `${CLAUDE_PLUGIN_ROOT}`. Package resource selection leaves this caller-supplied list intact. Missing paths leave their keys undeclared; check `config.list` after changing the list. |
| `WS_MCP_CLI_NAME` | Declared `ws-cli` / `wsflow-cli` shim or Python launcher command used in printed mailbox wait and re-arm guidance when it matches the supported safe form. The launcher sets it unless already set; an absent or unrecognized value uses an illustrative Python launcher path, never the runtime binary. |

Launcher diagnostics must go to stderr. Stdout belongs to the MCP JSON-RPC
stream from the moment the launcher connects to the daemon.

## Runtime Repair And Drift

The launcher reads plugin-local `runtime.json` and connects to a compatible
running daemon without requiring a local binary upgrade. When a start or
replacement is needed, it repairs a missing/incompatible runtime from
hash-bound metadata, then runs only the daemon starter.

Runtime binaries live in the installed plugin cache by default:

```text
<installed-plugin-cache>/.runtime/<os>-<arch>/ws-mcp-<plugin-version>-<runtime-json-sha12>[.exe]
```

Compatibility checks read `<binary>.metadata.json`, validating its content
SHA-256 and actual build/release version. Build-written protocol and surface
inventories are optional and checked when present. Compatibility stamps also
bind content hash and accepted actual version, not the connecting package's
desired version. Unstamped older release bytes remain usable through a
versioned release's verified SHA256SUMS or metadata-producing repair/rebuild.
Build, bootstrap, copy, stage and seed paths carry that identity; none runs
the binary to discover it.

`runtime.json` is active compatibility data, not release notes. Version, tool,
command, and prompt-bundle drift can make a working binary stale. Use the
version bump helper instead of editing release/version references by hand:

```bash
agents-plugin-tool/scripts/bump-ws-version.sh <X.Y.Z>
```

The helper updates plugin manifests, runtime contracts, Go runtime development
defaults, release workflow references, build script defaults, and selected
documentation references. Development binaries such as `0.57.0-dev` satisfy the
plugin version the helper just set; older or newer minor releases are stale. The
concrete range lives in `runtime.json.required_mcp` — read it there rather than
restating a version here, which froze at `0.29.2` for seven minor releases
because no bump-script regex matches a bare `X.Y.Z`.

## Release Distribution

`ws-mcp` is distributed as prebuilt native binaries produced from
`agents-plugin-tool/`. End users should not need Go, Node, Cargo, or Visual
Studio Build Tools to run the MCP server.

Release asset names follow this pattern:

```text
ws-mcp-<os>-<arch>[.exe]
```

Initial assets:

```text
ws-mcp-darwin-arm64
ws-mcp-darwin-amd64
ws-mcp-linux-amd64
ws-mcp-linux-arm64
ws-mcp-windows-amd64.exe
ws-mcp-windows-arm64.exe
SHA256SUMS
```

`SHA256SUMS` is a plain `shasum -a 256` manifest covering every release binary.
The launcher verifies the matching checksum line before installation or daemon start. Offline or
proxy failures should keep stdout clean and report the URL or runtime directory
that needs manual repair.

Every supported build entry generates the gitignored embedded package set
before Go compilation. For a direct source build/test, run
`python3 scripts/generate-package-assets.py` from `agents-plugin-tool` first;
`--check` verifies drift. Bare `go build` compiles with a placeholder but cannot
serve playbooks without generation or the explicit dev checkout. Text-only
production edits require a rebuilt daemon; the rsrc schema version tracks
shape, not content. Skills still ship in the external plugin for harness discovery.

Desktop assembly consumes an already-built binary and checks its embedded
inventory against canonical inputs; generating assets after compilation cannot
repair that binary. It still stages the complete external package for its
outside-daemon validation/launcher/config readers. Hosted sessions no longer
use that copy.

The local build script is:

```bash
agents-plugin-tool/scripts/build-release-assets.sh [version]
```

CI runs `desktop change detection`, an Ubuntu lite job, an Ubuntu/Windows
heavy matrix, and optional desktop shell legs (`desktop tests (*)`). A
`prepare generated assets` (`prep`) job on Ubuntu builds and verifies the
TypeScript frontend, generates and `--check`s the embedded workflow packages,
runs the generator unittest, and uploads the generated files as artifact
`ws-mcp-ci-generated-assets`. Every Go test job (Ubuntu/Windows heavy matrix,
Ubuntu lite, opt-in long jobs) downloads that artifact and sets
`CI_TEST_SHARD_PREPARED_ASSETS=1`, which makes `ci-test-shard.sh` skip its own
asset refresh; a standalone run without the flag still regenerates and checks
assets first. `windows_shard` selects one heavy Windows leg for debugging.
The `ws-mcp CI verdict` job (`if: always()`, needs every other job) is the
run's single gate: it fails when the run did not select the full matrix (a
`windows_shard` debug dispatch), when any job failed or was cancelled, or when
a required job was skipped. It accepts skipped `desktop tests (*)` legs only
when `desktop change detection` reported no desktop change, and skipped long
jobs only when `long_tests` was not requested. Set `long_tests` to add both
long jobs, and `run_desktop_tests=true` on manual dispatch to force
`desktop tests (*)` even when there is no desktop or workflow diff against
`origin/main`.

From `agents-plugin-tool`, `bash scripts/ci-test-shard.sh lite all` runs
the default group with `-tags=browser -short`. Bare selectors add
`-tags=heavy,browser`. The heavy matrix covers the default group once per OS.
Ubuntu runs `mcp`, `wsagent`, `rest`, and `ws-mcp` in separate jobs and splits
`wsdashboard` into three shards. Windows splits `mcp` and `wsdashboard` into six
shards each, `wsagent` into five, `ws-mcp` into two, and `rest` into three
(with the heaviest `rest` packages pinned across all three shards and
`WS_SHARD_DEADLINE_SEC=840` unchanged).
A joined selector
(`A+B...` of the whole selectors `mcp`, `wsdashboard`, `ws-mcp`, `wsagent`,
`rest`) runs their packages in one `go test` invocation. Run `long` separately
when requested. `verify` checks full and lite partition coverage.

Workflow `.github/workflows/ws-mcp-release.yml` requires a CI run on the
tagged commit whose `ws-mcp CI verdict` job succeeded and whose every job
succeeded or was skipped; no shard names are listed. Its `build` job
cross-compiles assets and uploads the `ws-mcp-assets` workflow artifact
without publishing. `windows-smoke` downloads that artifact, verifies
`SHA256SUMS`, and smoke-runs the built `ws-mcp-windows-amd64.exe` (no
rebuild). A separate `publish` job (needs `build` and `windows-smoke`)
publishes the GitHub release assets for pushed `v*` tags, so a failed smoke
blocks publication; `tauri-desktop` also waits for `windows-smoke`. Pull
requests touching workflow or plugin/runtime paths run checks without
publishing. This project's `ai-docs/ship/ws.md` records the owner's
long-test choice and requires both long legs to succeed when long tests are
requested.

Workflow `.github/workflows/ws-canary.yml` provides a one-click
`workflow_dispatch` canary build directly from `develop` without merging to
`main`, cutting an ephemeral branch, or pushing tags manually.
`agents-plugin-tool/scripts/resolve-canary-version.py` resolves the build plan
and emits non-blocking `::warning::` annotations if `develop` is ahead of the
review-watermark frontier (`ai-docs/.review-ledger.md`):

- `mode=artifact` builds `ws-mcp-assets` and `werkschaft-tauri-assets` at
  `<current-core>-canary.0` (skipping CI by default unless `run_ci=true`). It
  defaults to evaluation signing (`signing=eval`, `WERKSCHAFT_EVALUATION=1`),
  and restricts `signing=production` to `refs/heads/develop`.
- `mode=prerelease` enforces `refs/heads/develop`, runs `.github/workflows/ws-mcp-ci.yml`
  via `workflow_call`, and selects a core using `bump=patch|minor`
  (`resolve-canary-version.py --bump`, default `patch`). `patch` selects
  `X.Y.(Z+1)` from the manifest. The owner-approved `minor` flow selects
  `X.(Y+1).0` from the highest stable shipped or manifest major/minor;
  existing canaries claim counters only and do not advance that baseline.
  It fails fast if `v<core>` already exists, selects the next monotonic
  `v<core>-canary.<N>` (`N >= 1`), runs `bump-ws-version.sh`
  ephemerally in `build`, `windows-smoke`, and `werkschaft-tauri-build.yml`
  `package` checkouts (via `bump_core`), and publishes an atomic
  draft-then-undraft GitHub prerelease targeting `GITHUB_SHA`.

## Local Devenv Repair

Local development has one repository-specific repair exception. The
gitignored `.local-devenv-runtime` marker in the plugin directory is the only
opt-in: with no marker the launcher takes the normal release path whatever the
plugin's location. A valid contract selects source repair for a missing or
incompatible runtime when the plugin runs from a per-user host plugin tree (`~/.codex/plugins/cache/kang-sw-devenv/<ws|wsflow>/`,
`~/.claude/plugins/cache/kang-sw-devenv/<ws|wsflow>/`, or the `scripts/install-claude-plugin.sh`
snapshot under `~/.claude/plugins/ws-plugin/<ws|wsflow>/`), or straight from
its source checkout, i.e. when the plugin directory lies inside the marker's own
`source_root` (resolved paths; case-insensitive on Windows). Both the Codex and
Claude plugin trees are recognized so the same source-build dogfood loop works
on either host.

The contract format is:

```json
{
  "schema_version": 1,
  "source_root": "/absolute/path/to/checkout",
  "tool_dir": "/absolute/path/to/checkout/agents-plugin-tool",
  "go": "/opt/homebrew/bin/go"
}
```

All paths must be absolute. `source_root` and `tool_dir` must exist, `tool_dir`
must contain `cmd/ws-mcp`, and `go` must be an existing file (an executable bit is
required on POSIX; on Windows the `go.exe` file is trusted because
`os.access(X_OK)` is not meaningful there). If the marker is missing, invalid
JSON, missing required fields, or references missing paths, local repair is
inactive and the launcher uses the normal cache/release path. Local devenv repair
is honored on all platforms including Windows; the build inherits a launch
environment with `HOME` recovered on POSIX and `USERPROFILE`/`LOCALAPPDATA`
recovered on Windows so `go build` resolves its module/build caches under a
sanitized launch env.

When the contract is valid, ordinary startup reuses a hash-bound compatible
runtime even when its source fingerprint is stale. A stale or missing source
stamp emits one stderr advisory pointing at `python3 scripts/dev.py rerun daemon`;
reuse leaves the old fingerprint intact. Missing or incompatible runtimes still
build `<tool_dir>/cmd/ws-mcp` with the declared Go executable. Explicit bootstrap
binary/URL overrides retain their installation semantics. Non-forced repair may
copy a local runtime binary from `<tool_dir>/dist/` or the contract-addressed
`<source_root>/agents-plugin-wsflow/.runtime/<os>-<arch>/ws-mcp-<plugin-version>-<runtime-json-sha12>`
path before building. Legacy fixed-name source-cache binaries such as
`agents-plugin-wsflow/.runtime/darwin-arm64/ws-mcp` are not local repair candidates.

If no compatible local runtime can be installed while a valid marker is active,
startup fails instead of falling back to the published release asset.

While a valid marker is active, the runtime version gate is relaxed from an exact
patch match to a **same-minor** match: a locally built runtime is accepted when
its `(major, minor)` equals the installed snapshot's `plugin_version`, regardless
of patch (a `-dev` suffix is ignored). The live source version routinely drifts a
few patches ahead of the installed snapshot's `runtime.json` between
`scripts/install-claude-plugin.sh` runs, and the exact-match gate would otherwise reject the
freshly built runtime after every local patch bump, breaking the MCP server until
a re-snapshot. A different minor or major is still rejected, because a minor bump
is a real contract change that must go through a re-snapshot. Released/downloaded
runtimes (no marker) keep the strict exact-match gate unchanged.

### Enabling the local dogfood loop (manual setup)

The marker is per-machine and gitignored, so place it once in the source
checkout for each package you dogfood, then let the plugin install or refresh
copy it into the plugin cache:

1. Write `agents-plugin-wsflow/.local-devenv-runtime` with this machine's
   absolute paths (use `command -v go` for the Go path):

   ```json
   {
     "schema_version": 1,
     "source_root": "/home/you/devenv",
     "tool_dir": "/home/you/devenv/agents-plugin-tool",
     "go": "/home/linuxbrew/.linuxbrew/bin/go"
   }
   ```

2. Run `./scripts/install-claude-plugin.sh`. The snapshot step copies the marker into the
   plugin snapshot and `claude plugin install` carries it into the versioned
   cache, so the next MCP launch can build when no compatible runtime exists.

After setup, edit source and run `python3 scripts/dev.py rerun daemon` at the
coordinated swap time to build, stage and seed the selected runtime. Reconnecting
alone reuses it and reports source drift. To disable local mode, remove
`.local-devenv-runtime` from the source `agents-plugin-wsflow/` directory and
the installed snapshot at `~/.claude/plugins/ws-plugin/wsflow/`. During a legacy
migration, also remove it from `~/.claude/plugins/ws-plugin/ws/` if present:
the installer preserves either snapshot's marker during refresh. Remove any
marker in another active versioned cache named by the installed-plugin record,
then rerun `./scripts/install-claude-plugin.sh` and restart the plugin session.
The launcher uses the cache/release path once its active copy has no marker.
The Windows PowerShell dogfood installer creates a marker automatically, so
rerunning that installer enables local mode again.

This path exists only for the repository-local Codex or Claude plugin
development loop, including Windows developer installs. The marker file is
gitignored and should not exist in normal GitHub release installs or downstream
repositories.

### Stable macOS code signing for local builds

On macOS, `ws-mcp` launches the dashboard daemon from the stable path
`<cache-root>/dashboard/bin/ws-mcp-dashboard`. This executable is a separate
copy of the retained `ws-mcp-dashboard-<sum16>` file. On Windows, new callers
likewise launch only the canonical path
`<cache-root>/dashboard/bin/ws-mcp-dashboard.exe` under
`ws-mcp-dashboard.publish.lock`, replacing running images by rename-aside
(`ws-mcp-dashboard.exe.ws-mcp-dashboard.<temp>.tmp.old` with rollback on
failure) while writing and retaining the `ws-mcp-dashboard-<sum16>.exe` twin and
schema-1 `last-running-executable.json` for older launchers and canonical
drift recovery. Ad-hoc linker-signed dev
rebuilds still rotate their `cdhash` on every compile, which causes macOS TCC
prompts (for example Desktop folder access) to repeat. To keep one TCC identity
across local rebuilds:

1. In **Keychain Access**, open **Certificate Assistant → Create a
   Certificate…**, choose **Self-Signed Root** with **Certificate Type: Code
   Signing**, and create it in your `login` keychain.
2. Export `WS_CODESIGN_IDENTITY` to that certificate's name (or SHA-1
   fingerprint) in your shell profile. When unset, local builds are unchanged.
3. Rebuild locally (for example `python3 scripts/dev.py rerun daemon --local` or
   a local-devenv launcher build); `codesign --force -s "$WS_CODESIGN_IDENTITY"
   -i dev.ws.mcp <binary>` runs before `.metadata.json` SHA-256 generation, and
   any signing error fails the build step rather than installing an unsigned
   binary.
4. Grant **Full Disk Access** once in **System Settings → Privacy & Security →
   Full Disk Access** to `<cache-root>/dashboard/bin/ws-mcp-dashboard`.

## Local Deadlines for exec.shell and exec.run (timeout_sec)

- **Validation:** `exec.shell`/`exec.run` accept integer `timeout_sec >= 0` with or without `profile` (`callHostedExec` in `agents-plugin-tool/internal/mcp/server_exec_hosted.go`; `lane` still requires `profile`). Omitted or `0` sets no deadline; no upper cap exists beyond `time.Duration` overflow (largest accepted is `9223372036` seconds), and negative or overflowing values are rejected before launch with `<tool>: timeout_sec ...`.
- **Profiled remote probes:** With `profile` (unlocked remote probe), `timeout_sec` stays the remote probe timeout without the `3600` cap (`wslockremote.ValidateProbeTimeoutSec` in `internal/wslockremote/probe.go`), and profiled jobs carry no local deadline.
- **Local lifetime & persistence:** Without `profile`, `timeout_sec` arms a local deadline covering the whole job lifetime, including async conversion when the call's sync window elapses and `stdin_open: true` jobs. It persists as `HostedJobRow.DeadlineAt` (epoch milliseconds, `0` = none; additive SQLite column `deadline_at` in `agents-plugin-tool/internal/execjob/hosted_store.go`), so daemon hot-reload re-arms running rows and expires past-due ones immediately (`agents-plugin-tool/internal/execjob/hosted_deadline.go`).
- **Expiry & precedence:** Expiry stops the job via the hosted holder-stop path (`stopHolderOf` in `internal/execjob/hosted_ops.go`), which verifies holder identity and takes the payload's whole process group (Unix) or job object (Windows) — never calling `KillTree` on a stored PID — and ends in terminal state `timed_out` (`execjob.HostedTimedOut`). Precedence is first terminal transition wins: a natural exit or user `exec.stop` recorded before expiry keeps its state, a later `exec.stop` joins an in-progress timeout stop without changing the result, and a failed timeout stop is retried.
- **Reload classification:** When a daemon restart loses the in-memory timeout intent, an exit with `DeadlineAt != 0` observed at or after the deadline is classified `timed_out` when the holder reason is `stop` or the exit carries a signal with exit code absent or `-1` (Unix Core-holder stop shape); a natural non-signal exit never is. Windows limitation: a job-object termination reports exit code `1` with no signal, indistinguishable from a natural exit code `1`, so in that lost-intent window it stays `exited`.
- **Reporting:** `exec.tail`/`exec.list` show `status: timed out after <N>s` and jobs with a local deadline add a `timeout_sec: <N>` meta line; the async completion notice says the job `timed out after timeout_sec=<N>` and is always delivered (unlike a user `exec.stop`, which suppresses it). The legacy projection maps `timed_out` to failed with a timeout error, and the dashboard exec HUD shows a dedicated `timed_out` state (label `Timed out`) styled and counted like `failed` (`frontend/src/exec-hud-model.ts`, `internal/wsdashboard/assets/dashboard-exec-hud.js`).
- **Compatibility (T1):** The `deadline_at` column is additive, and an older daemon reading the store shows the unknown `timed_out` state string verbatim.

## Locked Execution (`ws-mcp lock` / `exec.locked`)

Use `exec.locked` (which schedules jobs on a single adaptive elastic pool and has no `lane` parameter) or `ws-mcp lock` from a terminal (across a configured lane) for heavy builds, tests, or remote-synced jobs. Local `exec.locked` (`profile` omitted) is for local CPU/RAM/disk-heavy work only: do not wrap thin local clients waiting on another host (plain `ssh`, `curl`, or remote monitors) in a local lock; run those with `exec.shell` or `exec.run` (or detach on the remote host), or pass a configured `exec.lock_profiles` profile for managed remote offload.

Hosted `exec.locked` runs and `lock probe` run inside the Core holder (`cmd/ws-mcp/holder_lock*.go`, `internal/wslock/anchor*.go`) with no extra `ws-mcp` controller or `lock-supervisor` process. Per-job containment uses a `/bin/sh` admission-pipe gate on POSIX and a never-resumed suspended `%SystemRoot%\System32\cmd.exe` plus nested kill-on-close sub-job on Windows (`AnchorExitCode` preserves `125` abort, `127` lookup failure, and `128+N` POSIX signal exit mapping). Dashboard lock rows display the Core holder PID while stopping by `gc-` child ID and omitting per-row CPU/RSS for shared holder PIDs.

### `exec.locked` Arguments and Output Contract

**Arguments** (`lockedLaunchSpec` in `agents-plugin-tool/internal/mcp/server_exec_locked.go` and `02_execution.d.ts`):

- **Payload:** exactly one of `cmd` (runs Bash, even on Windows hosts) or `exe` (both non-whitespace); `args` requires `exe`.
- **Mode:** `mode` is `"run"` (default) or `"hold"`. `"hold"` requires `profile` (`<profile>`) and forbids `sync_dirs`, `sync_excludes`, `fetch_paths`, `fetch_dest`, `sync_mode`, and `job_breakaway`.
- **Remote profile & sync/fetch:** `sync_dirs`, `sync_excludes`, `fetch_paths`, and `sync_mode` (`"incremental"` | `"ephemeral"`) require `profile` (a configured `exec.lock_profiles` entry). `fetch_dest` requires `fetch_paths` and `profile`. All `sync_dirs`, `fetch_paths`, and `fetch_dest` paths are root-relative.
- **Fetch destination:** `fetch_dest: "."` and `"./"` normalize to the empty worktree-root prefix; both still require `profile` and `fetch_paths`.
- **Working directory:** Relative `cwd` resolves from the session root. For remote locked runs, it maps into the synced remote workspace and must stay inside the session root (`remote cwd must be inside session root`). Unlocked remote probes (`exec.shell`/`exec.run` with `profile`) use the existing remote workspace without syncing or creating it; if that workspace is missing, an omitted `cwd` falls back to the remote root, while a supplied subdirectory `cwd` errors.
- **Timing & output bounds:** `eta` is a Go duration string (e.g., `"15m"`, `"1h30m"`); `timeout_sec` is an integer `0..604800` (`0` disables); `max_bytes` is an integer inline preview limit (default `4096`, max `65536` — schema is `"integer"`, runtime conversion stays tolerant like `exec.shell`/`exec.run`, while `ws/do` static preflight rejects fractional values).
- **Reason:** optional `reason` string (T0 additive; callers should always pass a brief explanation of why the lock is needed). Precedence: normalized explicit `reason` > normalized `toolCallReason(ctx)` fallback (`summary`, `toolSummary`, `tool_summary`). `normalizeLockedReason` strips invalid UTF-8, collapses whitespace, control, and Unicode `Cf` format runes to single spaces, and truncates to at most 512 valid UTF-8 bytes. Persisted as additive schema-1 `call_reason` columns on `exec_jobs` and `lock_history`, and projected to the dashboard Locks view as `call_reason` (distinct from lock outcome/guard `reason`).
- **Scheduling:** `exclusive` (boolean), `priority` (`"normal"` default | `"user"`), `job_breakaway` (boolean, Windows-only).
  - **Normal exclusive yield (`internal/wslock/owner_queue.go`):** When all live waiters advertise yield support on their v1 lease, normal `exclusive: true` waiters yield to eligible non-exclusive work. They add no demand, owner-round, or segment boundary to non-exclusive ranking, and admit only with zero holders, no earlier exclusive or legacy waiter, and no non-exclusive waiter able to advance before the next full barrier (`priority: "user"` exclusive or legacy waiter). Continuous non-exclusive traffic can therefore postpone a normal exclusive indefinitely.
  - **Mixed-queue fallback & preserved invariants:** If any live waiter omits or reports false for the yield bit, the scan falls back to full-barrier ordering for the whole queue until every waiter supports yield. Held records always retain physical exclusion, and `priority: "user"` with `exclusive: true` (as well as legacy waiters) keeps full drain-barrier semantics even on priority-band overflow. `timeout_sec` still counts only post-admission execution time, never queue wait time.

For heavy local work (builds, tests, installs, simulation, verification, rendering, batch compute), invoke `exec.locked` with `cmd` (or `exe`+`args`), a brief `reason`, and no `profile`.

**Reply contract** (`formatHostedLock` in `agents-plugin-tool/internal/mcp/server_exec_locked.go`, metadata, list, and launch hint in `agents-plugin-tool/internal/mcp/server_exec_hosted.go`):

`exec.locked` returns plain text with the same base lines as `exec.shell`/`exec.run` (with `holder_pid` and optional `payload_pid` replacing `pid`), plus these lock lines in order (emitted only for locked jobs; unlocked `exec.shell`/`exec.run` replies keep plain `pid` when known, no lock lines, and no PID lines in `exec.list`, and may add a CPU advisory line when a hosted local unlocked job crosses the built-in CPU threshold):

1. `lock_state: <state>` (`queued` | `syncing` | `running` | `fetching` | `done` | `stopped`)
2. `queue_position: <n>` (only when `lock_state` is `queued`)
3. `mode: hold` (only in `hold` mode)
4. `profile: <profile>` (when set)
5. `priority: <priority>` (only when non-`normal`)
6. `exclusive: true` (only when `exclusive` is true)
7. `job_breakaway: true` (only when `job_breakaway` is true)
8. `eta: <duration>` (when set)
9. `timeout_sec: <n>` (only when `> 0`)
10. Ended jobs only: `lock_outcome: <outcome>`, `fetch_status: <json>`, and `fetch_error: <err>` (only when the fetch reported an error)
11. `lock_notice: <notice>` (when non-empty). This includes a T0 additive thin-SSH advisory when a local `exec.locked` launch (`profile` omitted, not `hold`) invokes a plain `ssh`/`ssh.exe` client: execution is not blocked, but the notice warns that holding the local slot while waiting on remote-only work blocks local builds and tests, and points to `exec.shell`/`exec.run`, a remote detach, or a configured profile instead.
12. `exclusive_wait: <advice>` (T0 additive, launch reply only when `lock_state` is `queued`, `exclusive` is true, and `priority` is `"normal"` across immediate `async: true` or 30s sync-to-async conversion). It reports cached same-profile and effective-lane counts (`non-exclusive active=<n|unknown>, non-exclusive queued=<n|unknown>, exclusive ahead=<n|unknown>`) excluding self without blocking launch on a remote refresh, and advises `ws/exec.stop` plus a non-exclusive rerun. Counts include work beyond barriers and do not predict admission, and the line is omitted from `exec.tail`, `exec.stop`, `exec.list`, `priority: "user"`, admitted, and terminal replies.
13. `hint: pass reason with a brief explanation of why this job needs the lock.` (launch reply only, when resolved `CallReason` is empty). It never replaces `lock_outcome`, `lock_notice`, or `exclusive_wait`, and is omitted from `exec.tail`, `exec.stop`, `exec.list`, and unlocked `exec.shell`/`exec.run` replies.

While a hosted normal `exclusive: true` job remains queued, `Hosted` (`internal/execjob/hosted_exclusive_wait.go`) sends a steered system notice at 30-minute multiples (`30m`, `60m`, ...). It measures wait time from `CachedLockQueue().EnqueuedAt` (matching `LockEnqueuedAt`), falling back to persisted `StartedAt` across restarts, and coalesces missed intervals to the latest due step. Notices require affirmative `ObservedWaiting` evidence for the matching profile and effective lane, ignoring synthetic queued defaults and stale snapshots after refresh errors, and stop on admission or termination (never emitted for `priority: "user"`). Each notice admits under `exec:<id>:exclusive-wait-nudge:<step>` and is stored as `system:exec:<id>:exclusive-wait-nudge:<step>` (`SystemNotice: true` in `internal/wsagent/exec_seams.go`), leaving terminal `exec:` notices and `HostedJobRow.Notice` untouched.

For hosted local unlocked `exec.shell` and `exec.run` jobs (excluding `exec.locked`, `exec.probe`, and remote `profile` calls; `monitorHostedCPU` in `internal/execjob/hosted_cpu.go`), `wsholdergo` (`internal/wsholdergo/cpu_monitor.go`) starts the child at normal OS priority and samples process-tree/group CPU every 1s. When built-in thresholds are crossed (cumulative CPU time >= 20s or sustained rolling utilization >= 150% over a 10s window, with a final check at process exit so short bursts still latch), the monitor applies one-way, fail-open background priority demotion (`BELOW_NORMAL_PRIORITY_CLASS` on Windows accepting OS E-core placement, `setpriority(PRIO_PGRP, pgid, 10)` on Linux/macOS; no demotion after `Wait` returns). The single latched `cpubudget.Advisory` is persisted on the holder child (exposed in `Status` and replayed ahead of ring output on reattach, and attached to `exit` events) and on `HostedJobRow.CPUAdvisory` independently of `LockDomain`/`LockNotice`. It renders statelessly across sync `exec.shell`/`exec.run` replies, `exec.tail`, and async `[ws exec]` completion notices (`CPUAdvisoryText` in `internal/execjob/hosted_cpu.go`), reporting measured CPU seconds and whether background priority was applied, and omitting the `exec.locked` recommendation when `exec.locked` is unavailable to the session.

For locked jobs, `exec.locked`, `exec.tail` (including pattern search), and `exec.stop` emit `holder_pid` and optional `payload_pid` after `cwd` replacing `pid`. `exec.list` emits the same `holder_pid` and optional `payload_pid` lines immediately after the lock fields for locked jobs. Both PIDs appear only when known and are omitted when unknown. After a job exits, any reported `holder_pid` and `payload_pid` are historical values retained for inspection.

- `holder_pid: <n>` reports the Core holder PID for in-process `ws-mcp lock` jobs, or the native lock controller PID under the native fallback.
- `payload_pid: <n>` is optional and appears once local lock admission succeeds for local `run` and remote `mode: "hold"` jobs (reporting the admitted local payload PID on POSIX or Windows, or the admitted local hold PID for remote `hold`).
- `payload_pid` is omitted while a job is queued, after lock abort (`125`), or on pre-admission launch failures (executable lookup failure `127` or pre-admission start failure `126`).
- `payload_pid` is omitted for remote `run` and remote `probe` jobs because the payload runs on the remote host.
- `payload_pid` is omitted under the native `ws-mcp lock` fallback when `ws-mcp lock` runs as a separate native child, leaving `holder_pid` as the native controller PID.
- On POSIX, once the admission gate opens, a late runtime `exec` failure exits with a nonzero, shell-specific code (for example, macOS can return `1` for a missing interpreter) while `payload_pid` already reports the gate PID.
- `payload_pid` is persisted in the job store and retained across child exit and daemon restarts, so `exec.tail`, `exec.stop`, and `exec.list` continue to report `holder_pid` and `payload_pid` after exit or restart.

`fetch_error:` is a T0 additive line (older parsers ignore unknown lines), and `lock_notice:` now always preserves the lane-profile/stored notice instead of being overwritten by a fetch error.

### Human Terminal Priority and CLI Help

Run a human-initiated command ahead of normal queued waiters with `--priority user` (`normal` is the default; current holders finish normally):

```bash
ws-mcp lock --priority user -- PROGRAM [ARGS...]
```

The `--` separator is required so payload flags are never parsed as controller options. Passing `-h`/`--help` before `--`, or omitting `--`, prints the usage line and public flag list with defaults to `stderr` and exits with code `2` (`agents-plugin-tool/cmd/ws-mcp/lock.go`).

### Lane Profile and `job_breakaway` Precedence

Per-PC lane settings live in `~/.werkschaft/sys_lock_profile.json` (resolved from the OS user home; override with `--profile-file`), configured per `<lane>`:

```json
{"lanes": {"<lane>": {"max_concurrent": 2, "job_breakaway": true}}}
```

Other lane fields are `cpu_affinity` and `nice` (`agents-plugin-tool/internal/wslock/profile.go`). Effective breakaway is `lane.job_breakaway || caller job_breakaway`: a lane's `"job_breakaway": true` wins over a caller's `job_breakaway: false` or `--job-breakaway=false` (`agents-plugin-tool/cmd/ws-mcp/lock.go`). `job_breakaway` is Windows-only (`CREATE_BREAKAWAY_FROM_JOB`); broken-away descendants escape JobObject accounting, so leave it `false` unless a tool requires it.

The `exec.lock_profiles` config setting only configures SSH remote profiles (`host`, `remote_root`, sync driver, etc.). It has no `job_breakaway` field because lane QoS and breakaway belong only in `~/.werkschaft/sys_lock_profile.json` above. `exec.lock_profiles` follows a **T0 (Transparent Additive)** contract where `ParseProfiles` decodes leniently so older binaries ignore unknown JSON fields and keep loading existing profiles. `ValidateProfilesJSON` (enforced on `config.tune` writes) uses `DisallowUnknownFields` and rejects `null` values for known fields, so an older strict writer rejects the entire submitted `exec.lock_profiles` map if any profile in it sets a newer-only field such as `guard_process_globs`, even when editing another profile. Unrelated setting-key writes preserve the opaque JSON string intact.

### Remote SSH Profiles (`exec.lock_profiles`), Windows Transport, Guards, and Filtered Fetch

Windows drive-letter `remote_root` paths accept both `/` and `\` separators; the worker canonicalizes separators before validation. Trailing separators (except the drive root), repeated separators, and `.` or `..` components remain invalid. Detached pruning receives this canonical root; direct prune CLI calls require native clean spelling.

In addition to base SSH/sync/prune/probe settings (and the Go-cache, storage-watermark, entry-warning, and cache-subpath prune settings under [Shared Remote Go Build Cache and Hourly Pruning](#shared-remote-go-build-cache-and-hourly-pruning)), each profile in `exec.lock_profiles` supports ten optional additive fields (`agents-plugin-tool/internal/wslockremote/profile.go`):

- `control_transport`: `""` (auto-selects `"tunnel"` when the target OS is Windows via `os_hint: "windows"` or cached platform detection, else `"stdio"`), `"stdio"`, or `"tunnel"`. Windows profiles that specify an explicit `remote_bin_path` must set `os_hint: "windows"` or `control_transport: "tunnel"` so initial runs (before the platform cache file exists) do not default to `stdio`.
- `remote_links`: map of workdir-relative link paths (validated via `ValidateRelPath`, rejecting absolute paths and `..`) to existing host absolute target directories (created as NTFS Directory Junctions on Windows, POSIX symlinks on Unix). Declared roots are automatically added to sync excludes and protected from `sftp_push` delete-diffs; `lock-remote-prune` unlinks junctions/symlinks without traversing or deleting target contents.
- `remote_env`: map of default environment variables merged into the remote payload (`Control.Env`, controller-merged; caller-supplied `env` takes precedence, with case-insensitive key deduplication on Windows).
- `max_cpu_count`: `>= 0` (`0` = unset); Windows-only logical CPU cap enforced best-effort via Job Object affinity within `applyJobLimits`'s fail-open ladder.
- `guard_processes`: literal process image names (trimmed, case-insensitive, trailing `.exe` stripped, taking basename on running names) checked pre-flight, in flight, and before detached pruning via exact normalized equality. Existing entries containing `*`, `?`, or `[` remain literal and are never migrated or reinterpreted as globs.
- `guard_process_globs`: explicit opt-in Go `path.Match` wildcard patterns (`*`, `?`, `[...]`) using the same normalization (`NormalizeGuardProcessName` and `ValidateProcessGuards` in `internal/wslockremote/guard.go`). Both lists may coexist up to `128` entries combined (`<= 256` UTF-8 bytes each, no control characters or `/` or `\` separators). `Profile`, `Control`, and detached-prune payloads reject `null`, wrong types, `null` items, and invalid raw UTF-8. Globs reject malformed syntax, empty normalized patterns (such as `".exe"`), and universal catch-alls composed solely of `*` and `?` with at least one `*` and at most one `?` (`*`, `**`, `*.exe`, `?*`, `*?`), while allowing `[*]`.
- `guard_override_file`: absolute or `remote_root`-relative regular file path (checked link-free via `Lstat`, rejecting symlinks/reparse points and symlinked ancestors inside `remote_root`) that bypasses `guard_processes` and `guard_process_globs` when present.
- `fetch_excludes`: server-side `tar_pull` exclude globs evaluated before opening or packing files so excluded artifacts are never read.
- `fetch_includes`: optional server-side `tar_pull` include globs (applied before `fetch_excludes`). Local extraction preserves atomic non-destructive per-file replacement.
- `compression`: `auto` (default, adaptive) | `fastest` | `default` | `better` | `off`; zstd stream compression for mux `tar_push` (`sync_dirs`) and `tar_pull` (`fetch_paths`); strict writes (`ValidateProfilesJSON`) reject other values and `null`, while lenient reads (`ParseProfiles`) treat an unknown value as `auto` so an older binary keeps loading a profile written by a newer one.

**Transport, Windows dual-shell bootstrap, and SFTP path normalization:**

- **Loopback control tunnel vs. telemetry channels:** When `control_transport` is `"tunnel"`, the controller launches `ws-mcp lock-remote-worker --listen-loopback` via `ssh -n`, forwards `ssh -n -N -T -o ExitOnForwardFailure=yes -L <loopback>:<lport>:<loopback>:<rport>`, authenticates with a single-use random token (`WS-LOCK-TUNNEL-V1 <token>\n`, verified with `ConstantTimeCompare`, single-accept listener with bounded TTL), and runs the `wslockremote.NewConn` mux over that `net.Conn`. Active-job `ControlTelemetry` frames piggyback over the established `wslockremote.Conn` mux (`stdio` or loopback tunnel) with zero extra listening ports, whereas dedicated `#lk-modal` `lock-remote-telemetry` streams remain strictly outbound `stdio`-only (no extra listening ports; skip/degrade cleanly on tunnel-only Windows profiles).
- **Dual `cmd.exe` / PowerShell bootstrap and SFTP upload:** Windows remote bootstrap runs shell-agnostic `powershell -NoProfile -NonInteractive -EncodedCommand ...` commands so probe, `%LOCALAPPDATA%` absolute path resolution/caching, and setup work identically whether Windows `sshd` uses `cmd.exe` or PowerShell as `DefaultShell`, and uploads `ws-mcp.exe` via SFTP rather than `scp -O` / SSH `exec` stdin.
- **SFTP `/X:/...` path normalization:** Windows OpenSSH SFTP commands (`put`, `mkdir`, `rm`, staging paths) normalize `X:\...` / `X:/...` drive-letter paths to `/X:/...` for `sftp-server.exe` while leaving POSIX paths unchanged.
- **Capability gating and Windows-only `FeatureMaxCPU`:** `ControlHello.Features` advertises additive tokens (`FeatureRemoteLinks`, `FeatureMaxCPU`, `FeatureGuard`, `FeatureGuardWildcards`, `FeatureFetchFilter`), keeping `ProtocolVersion = 1`. The controller fails closed with an actionable `upgrade remote_bin_path` (or unsupported-platform) error whenever the profile uses a capability missing from `ControlHello.Features` (or if an older worker rejects `--listen-loopback` with exit `2`). `FeatureMaxCPU` (`"max_cpu_count"`) is advertised **only** by Windows workers; Linux/macOS workers omit it so configuring `max_cpu_count` against non-Windows targets fails closed rather than silently ignoring the cap. `FeatureGuardWildcards` (`"guard_wildcards"`) is advertised on Windows, Linux, and macOS. Literal-only `guard_processes` requests (including literals containing `*`, `?`, or `[`) require only `FeatureGuard`. Any nonempty `guard_process_globs` list (even without metacharacters) requires both `FeatureGuard` and `FeatureGuardWildcards` pre-start (`checkWave2dRemoteFeatures` in `cmd/ws-mcp/lock_remote_wave2d.go`).

**Declarative process guards (`exit 75` / `exit 76`) and detached prune:**

```json
{
  "guard_processes": ["msbuild", "inspect*"],
  "guard_process_globs": ["inspect*", "tgv-*.exe", "app-?"]
}
```

- Pre-flight checks run across `run`, `probe`, and `hold` before sync, `remote_links` setup, or payload start. `matchNormalizedGuardProcesses` (`cmd/ws-mcp/lock_remote_guard.go`) checks `guard_processes` first in configured order, then `guard_process_globs` in configured order, returning the first matched trimmed entry for `GuardProcess`. A match without a link-free `guard_override_file` exits `75` with `wslock.OutcomeFail` (`fail`) and guard reason `guard_blocked`.
- In-flight `run` and `probe` payloads run a 30-second monotonic watcher over `guard_processes`, `guard_process_globs`, and `guard_override_file`, using `checkGuardSnapshot` pre/post `SelfPIDs` job exclusion. A match without override terminates the owned Job Object tree or process group without graceful drain and reports exit `76`, `wslock.OutcomeFenced` (`fenced`), and guard reason `guard_terminated`. Transient process-lister or runtime glob errors emit deduplicated `ControlNotice` diagnostics and continue polling without terminating the job, whereas direct `checkRemoteGuard` and `checkGuardSnapshot` callers propagate errors. Using `OutcomeFail` and `OutcomeFenced` preserves T0 compatibility for `ValidOutcome`, `ParseResult`, and `wslockhistory`.
- Detached `lock-remote-prune` receives `GuardProcesses`, `GuardProcessGlobs` (`json:"GuardProcessGlobs,omitempty"`), and `GuardOverrideFile` in `remotePrunePayload` (`cmd/ws-mcp/lock_remote_prune_worker.go`), rejecting `null`, wrong types, `null` items, and invalid UTF-8 before any prune or notice mutation. Because the worker launches `lock-remote-prune` via `os.Executable()` (same binary, no separate prune handshake) and the pre-start `FeatureGuardWildcards` gate blocks older workers before deferred pruning runs, incapable workers never drop wildcard guards. A guard match without override makes `remotePrune` exit `0` without modifying workspace files or `.ws-prune-last`.
- On Linux (`cmd/ws-mcp/lock_remote_guard_unix.go`), process enumeration reads `/proc/<pid>/exe` and falls back to `/proc/<pid>/comm` only when `/proc/<pid>/exe` is unreadable. Because kernel `comm` is truncated to 15 characters, longer unreadable process names can miss exact literals or suffix-sensitive globs unless a shorter prefix glob matches.
- Enforcing `guard_process_globs` requires upgrading both the local controller and the remote worker (`remote_bin_path` when set). An older controller's lenient `ParseProfiles` ignores the unknown field and silently omits wildcard protection. An older strict `ValidateProfilesJSON` writer refuses the whole `exec.lock_profiles` map if any profile sets `guard_process_globs`, even when editing another profile, leaving stored bytes untouched. Unrelated config-key writes keep the opaque JSON string intact, and reopening on a newer binary restores the identical list without migration.

### Single-File `sync_dirs` / `--sync`

In Git worktrees `.git` is a file. Include both ".git" and ".git/" in
`sync_excludes` to exclude pointer files and standard Git directories.

`sync_dirs` (and `--sync`) accept root-relative directories or regular files (`.` syncs the whole worktree) for `sftp_push`, `tar_push` (mux tar), and `rsync`. For a regular-file entry:

- Only that file is created or replaced inside its remote parent directory (an older non-file entry at that path is replaced); siblings are never deleted, parent directory metadata is untouched, and direct `rsync` omits `--delete` for file operands.
- Symlinked files and special files are rejected.
- The `external` driver accepts directories only and rejects regular-file entries before SSH starts (keeping its `WS_SYNC_DIRS` hook contract directory-only); `none` is unaffected.
- **Version gate:** the remote worker must advertise `sync_file` in its hello features; against an older remote `ws-mcp`, a regular-file entry fails with an `upgrade remote_bin_path` error before touching the remote workspace.

### `sftp_push` Incremental Hash Skip

In `sftp_push` incremental mode, a file whose size and whole-second mtime match the remote copy is skipped without opening or hashing either side:

- **Same size, different mtime:** compared by SHA-256; matching content updates only mtime/mode, while differing content is uploaded. With a worker advertising `sync_lazy_hash`, the remote hashes only the candidate paths named by the controller instead of every file up front (older workers still hash everything up front, which remains accurate but slower).
- **Racy guard (stateless):** no index file is kept. A local file modified within ~2 s of scan start is always re-checked (hashed when sizes match, uploaded otherwise) and written to the remote with `mtime = local mtime + 1 s` so the next sync re-checks it; a later non-racy sync with matching content restores the exact local mtime.
- **Accepted blind spot:** an edit outside the racy window that preserves both size and whole-second mtime (for example, a tool that restores mtimes) is not detected by `sftp_push` or `tar_push` against `tar_lazy_hash` workers; use `sync_mode: "ephemeral"` or touch the file to force a re-check. Full content checks for equal-size/equal-mtime files remain only for `sync_v2` workers lacking `tar_lazy_hash` and for the tar fallback after an `sftp_push` failure.

### Remote Transfer Compression and Bulk Mux Window

- **Scope:** in-memory streaming zstd (`github.com/klauspost/compress`) on mux `tar_push` (`sync_dirs`) and `tar_pull` (`fetch_paths`); no temporary archive files are created on either host.
- **Negotiation (T0):** the remote worker advertises `transfer_zstd`, `bulk_mux_window`, and `tar_lazy_hash` in its hello features; each is gated independently. Older workers or controllers keep uncompressed tar and the 256 KiB channel window with no wire errors; a worker sends `transfer_stats` telemetry only when the controller opts in (`want_stats`).
- **Bulk window:** transfer channels negotiate a 2 MiB per-channel credit window (4 MiB cap) reserved before the open request; control and stdio channels stay at 256 KiB.
- **Bypass:** the stream is sent uncompressed when the content to transfer is under 64 KiB or at least 80% of its bytes are already-compressed formats (`.zip`, `.gz`, `.tgz`, `.zst`, `.7z`, `.xz`, `.bz2`, `.png`, `.jpg`, `.jpeg`, `.webp`, `.gif`, `.whl`, `.jar`, `.mp4`, `.mkv`, `.woff2`, `.pdf`, `.br`). `tar_pull` decides on the filtered entry set before replying; `tar_push` decides on the post-delta files that actually carry content (metadata-only updates excluded).
- **Levels:** `fastest` (~zstd L1), `default` (~L3), `better` (~L6–7), `off` (never compress). Encoders use a 2 MiB window, single-threaded, and pooled.
- **`auto` (adaptive):** starts at `fastest`; the sender measures wire bytes, raw bytes, wire I/O time, and stream time per transfer (only transfers with >= 256 KiB on the wire count) and keeps an EWMA (`alpha = 0.3`) per profile and direction (upload = `tar_push`, download = `tar_pull`). At most one tier step occurs per qualifying transfer:
  - `fastest` -> `off` after 2 consecutive samples above 200 MB/s with wire-wait ratio < 0.25; `off` -> `fastest` below 120 MB/s.
  - `fastest` -> `default` below 25 MB/s with wire-wait ratio > 0.60 and compressed ratio < 0.90; back to `fastest` above 45 MB/s or wait < 0.35.
  - `default` -> `better` below 5 MB/s with wait > 0.70 and ratio < 0.85; back to `default` above 10 MB/s or wait < 0.45.
  - After 15 minutes without a qualifying transfer, a direction resets to `fastest`.
  - State lives only in the Werkschaft daemon's memory (bounded, no disk I/O); if the daemon is unreachable, each exec call starts at `fastest`.
- **`sync_driver: auto`:** on CLI `ws-mcp lock` runs, when the worker advertises all three features and `compression` is not `off`, `sync_dirs` uses compressed in-memory `tar_push` instead of direct rsync/sftp (staying on `tar_push` even when adaptive picks `off` so measurements continue); explicit `rsync`/`sftp`/`tar` choices and older workers keep their previous behavior. Dashboard-hosted `exec.locked` sync runs always use the tar transport (`tar_push`, compressed when advertised) and skip the local rsync probe, emitting a `ws-mcp lock: notice:` naming any other configured profile `sync_driver` as CLI-only (`hold` and `probe` remain `SyncDriverNone`).
- **`tar_push` lazy hash:** with `tar_lazy_hash`, `tar_push` uses the same quick-check as `sftp_push` — equal size and whole-second mtime skips without hashing either side; same size with different mtime compares SHA-256 on demand; files modified within ~2 s of scan start are sent with `mtime + 1 s` and flagged so the worker always re-checks them. The `sftp_push` -> tar fallback and `sync_v2` workers without `tar_lazy_hash` keep full content checks.

### Shared Remote Go Build Cache and Hourly Pruning

Remote locked workers share a managed Go build cache at `<remote_root>/.ws-go-build` (created lazily by Go so launch adds no extra file I/O and non-Go jobs leave no empty directory, keeping `<remote_root>/Projects` and `<remote_root>/Common` untouched):

- **Default environment (`agents-plugin-tool/cmd/ws-mcp/lock_remote_worker_layout.go`):** `remoteEnv` sets `GOCACHE=<remote_root>/.ws-go-build` only when `GOCACHE` is unset or empty across both the caller `env` overlay (`Control.Env`) and the remote base environment (explicit values, including `GOCACHE=off`, are preserved). It appends `-trimpath` to `GOFLAGS` while preserving existing tokens and skipping injection when `-trimpath`, `--trimpath`, `-trimpath=*`, or `--trimpath=*` (including `-trimpath=false`) is already present as a flag token.
- **Opt-out and `GOENV` precedence:** Set `WS_LOCK_DISABLE_TRIMPATH=1` to disable automatic `-trimpath` injection; caller `Control.Env` takes precedence over the remote base environment (for example, passing `WS_LOCK_DISABLE_TRIMPATH=0` or `""` overrides a base `1`). Because process environment variables override `go env -w` / `GOENV` files and workers intentionally avoid reading `GOENV` on launch, specify custom `GOCACHE` or `GOFLAGS` values via caller `env` (`Control.Env`) or the remote host base environment, or disable `-trimpath` with `WS_LOCK_DISABLE_TRIMPATH=1`.
- **Profile limits (T0 additive fields on `exec.lock_profiles`):** `prune_gocache_max_bytes` sets the Go cache size cap in bytes (`0` or omitted defaults to `20 GiB`; negative disables Go build cache pruning), and `prune_gocache_protect_hours` sets the minimum-age window in hours protecting concurrent Go builds (`0` or omitted defaults to `6`; valid non-zero range `1..87600`). Four additional T0 additive `omitempty` fields (`internal/wslockremote/profile.go`) configure disk watermarks, entry warnings, and idle cache-subpath budgets: `prune_min_free_bytes` (`0` or omitted = off), `warn_free_bytes` (`0` or omitted = off), `prune_cache_subpaths`, and `prune_cache_max_bytes` (`0` or omitted = off). All four are forwarded on the `Control` `start` frame across every mode (`run`, `hold`, and `probe` in `lock_remote_controller_options.go`), and the prune fields (`prune_min_free_bytes`, `prune_cache_subpaths`, `prune_cache_max_bytes`) travel in the detached `lock-remote-prune` helper payload (`remotePrunePayload` in `lock_remote_prune_worker.go`), keeping `ProtocolVersion=1` unchanged. Older readers ignore unknown fields (`ParseProfiles`), `ValidateProfilesJSON` rejects unknown fields and `null` values on writes, and `ValidatePruneStorageLimits` rejects negative values for `prune_min_free_bytes`, `warn_free_bytes`, and `prune_cache_max_bytes`.
- **Hourly sweep order (`agents-plugin-tool/cmd/ws-mcp/lock_remote_prune.go`, `lock_remote_prune_gocache.go`):** Inside the existing hourly `.ws-prune.lock` / `.ws-prune-last` gate (after any `guard_processes` / `guard_process_globs` skip), the `<remote_root>/.ws-go-build` pass (`remotePruneGoCache`) runs **first**, before `remotePruneWorkspaces`, so Go-cache reclamation completes before watermark free-space checks and still always runs whenever the gate admits—even when workspace pruning subsequently exits early (admission lock contention, identity-less snapshot abort, or workspace scan error). Its result is joined (`errors.Join(goCacheErr, wsErr)`) with the workspace pass result and written atomically via `.ws-prune-notice-*` to `.ws-prune-notice` (capped at 8000 bytes). `remotePruneGoCache` skips symlinks and irregular files, preserves top-level `README` and `trim.txt`, checks Lstat/realpath confinement, and when total size exceeds the cap removes the oldest regular files strictly older than `now - prune_gocache_protect_hours` down to an 80% hysteresis target (re-verifying directory identity, regular-file mode, and mtime before unlink).
- **Workspace pass order (`lock_remote_prune.go`):** Inside the short `.ws-prune-admission.lock` window, after collecting live-set and candidate state, `remotePruneWorkspaces` executes four passes in order: TTL cleanup (`prune_ttl_hours`, `24h` for auxiliary workspaces) -> idle cache-subpath budget (`prune_cache_subpaths` / `prune_cache_max_bytes`) -> `prune_max_bytes` LRU budget -> `prune_min_free_bytes` watermark. Quarantined directories are renamed into `.ws-prune-trash` under admission lock, settled/restored for any newly live legacy workers after lock release, and removed via `os.RemoveAll`.
- **Storage watermark (`prune_min_free_bytes`, `lock_remote_prune.go`, `lock_remote_freespace*.go`):** When `> 0`, takes one free-space reading (`unix.Statfs` on POSIX; `windows.GetDiskFreeSpaceEx` caller-available bytes on Windows; no `df` subprocess) of the filesystem holding `<remote_root>` inside the short `.ws-prune-admission.lock` window. Idle, non-auxiliary persistent workspaces are evicted in least-recently-used order until available bytes plus bytes already queued for deletion (including pre-existing `.ws-prune-trash` and items quarantined by TTL, cache-subpath, and `prune_max_bytes` passes) reach `prune_min_free_bytes`. Live/active workspaces are never evicted. If the free-space query fails, the watermark step is skipped fail-safely (no eviction) with a notice in `.ws-prune-notice`. After deletion completes (or after admission release when trash is empty), free space is re-queried when trash was removed, and a notice is written when available space remains below `prune_min_free_bytes` (for example when active workspaces or data outside idle workspaces hold the space).
- **Entry free-space warning (`warn_free_bytes`, `lock_remote_worker.go`, `lock_remote_freespace.go`):** When `> 0`, at worker entry across `run`, `hold`, and `probe` modes right after `ValidateStart`, `remoteEntryFreeSpaceNotice` checks free space on the filesystem holding `<remote_root>` (walking up parent directories to the nearest existing ancestor if `<remote_root>` does not exist yet, and skipping silently if no ancestor exists). Below the threshold it sends a non-blocking `ControlNotice` warning to the caller and the job continues; a query failure also produces a `ControlNotice` diagnostic and the job continues without blocking.
- **Idle cache-subpath budget (`prune_cache_subpaths`, `prune_cache_max_bytes`, `profile.go`, `lock_remote_prune_cache.go`, `lock_remote_prune.go`):**
  - `prune_cache_subpaths` lists workspace-relative directory paths such as build output or package caches (leaving `<remote_root>/.ws-go-build` managed by Go build cache pruning). `ValidatePruneCacheSubpaths` enforces at most `64` entries of at most `256` bytes each; rejects absolute paths, `..`, `.`, control characters, and Windows-invalid filename characters; rejects `.ws-staging` / `.ws-ephemeral` segments; and rejects duplicates and nested overlaps compared case-insensitively. At prune time (`remotePruneCacheEntries`), every path component is checked with `os.Lstat` and reparse-point guards without following links (`remotePruneConfined`), so symlinks and Windows junctions (such as `remote_links` targets) are skipped and never followed.
  - `prune_cache_max_bytes` (`0` or omitted = off; requires non-empty `prune_cache_subpaths`) sets one profile-wide aggregate cap over the configured cache subpaths of all idle, non-auxiliary persistent workspaces under `<remote_root>`. Active workspaces' caches are neither counted nor trimmed. When the total exceeds the cap, whole cache-subpath directories are quarantined into `.ws-prune-trash` oldest-workspace-first (by last-use timestamp, tie-breaking by `prune_cache_subpaths` index then path) until the total is at or below the cap. Trimming restores the workspace's pre-trim directory mtime via `os.Chtimes` without creating or touching `.ws-prune` markers, preserving last-use age so trimming does not reset TTL. Trimmed bytes are charged before `prune_max_bytes` and `prune_min_free_bytes` evaluate, so those passes evict fewer whole workspaces.
- **Sizing caveats (`lock_remote_prune_paths.go`):** `remotePruneSize` computes apparent sizes (sum of file lengths), not allocated filesystem blocks, so sparse or compressed filesystems can differ. Sizing is best-effort: unreadable subtrees are skipped with a bounded notice (up to 8 details plus overflow count) and counted as partial, and undercounting can evict one extra idle workspace; the post-deletion `prune_min_free_bytes` watermark check reports any remaining shortfall.
- **One-time legacy cache cleanup:** Automatic pruning never reads or deletes under `$HOME`. Pre-existing `$HOME/.cache/go-build` contents left from before this default must be cleared once manually while idle (for example, removing `~/.cache/go-build` or running `GOCACHE=~/.cache/go-build go clean -cache`).

## Development Verification

Use three verification levels while developing `ws-mcp` and plugin-managed
runtime behavior.

For CI parity, follow `.github/workflows/ws-mcp-ci.yml`, the required test
gate consumed by `.github/workflows/ws-mcp-release.yml`. Strip **all**
inherited `WS_*` variables from hosted sessions; set only
`WS_TEST_EMBEDDED_PACKAGES=1` and `WS_REQUIRE_FRONTEND_BUILD=1`.
Leave `WS_PLAYWRIGHT_MODULE` unset unless intentionally overriding the module
path. `internal/wstestutil/playwright.go` still discovers `playwright` from
`NODE_PATH` even when `WS_PLAYWRIGHT_MODULE` is unset. Because the wrapper sets
`CI="1"`, `scripts/ci-test-shard.sh` defaults `WS_ALLOW_PLAYWRIGHT_SKIP` to `1`
so Node-only hosts skip unavailable Playwright, while explicit broken paths and
resolved load or launch failures still fail. From the repository root, this
portable wrapper prepares inputs before asset drift checks and embedded Go tests.

```bash
python3 - <<'PY'
import os
import subprocess

env = {k: v for k, v in os.environ.items() if not k.upper().startswith("WS_")}
env.update(CI="1", WS_TEST_EMBEDDED_PACKAGES="1", WS_REQUIRE_FRONTEND_BUILD="1")
commands = [
    ["node", "agents-plugin-tool/frontend/build.mjs", "--install"],
    ["npm", "run", "--prefix", "agents-plugin-tool/frontend", "verify"],
    ["python3", "agents-plugin-tool/scripts/generate-package-assets.py"],
    ["python3", "agents-plugin-tool/scripts/generate-package-assets.py", "--check"],
    ["python3", "agents-plugin-tool/scripts/generate-third-party-notices.py", "--check"],
]
for command in commands:
    subprocess.run(command, env=env, check=True)
subprocess.run(["bash", "scripts/ci-test-shard.sh", "lite", "all"],
               cwd="agents-plugin-tool", env=env, check=True)
# Run required heavy selectors in the same environment before release.
PY
```

After a `go.mod`, frontend `package-lock.json`, speech `Cargo.lock`, Electron or
Rust toolchain (`rust-version`) bump, run
`python3 agents-plugin-tool/scripts/generate-third-party-notices.py --import`
on a maintainer machine with populated local caches (Go module cache,
`frontend/node_modules`, `~/.cargo` registry, Rust sysroot), then commit the
regenerated notice files. CI only runs `--check` and never refreshes metadata.

Run targeted `CI=1` 3-OS preflight on changed/touched packages and OS-sensitive
seams across macOS, Windows, and Linux before triggering release
CI (`pref.local-and-thinkpad-verify-before-ci`), rather than duplicating the
entire full 3-OS CI matrix locally; GHA CI remains the authoritative full 3-OS
matrix (see [ws ship](../ship/ws.md#pre-flight) and
[Pre-Final-Gate CI](../ship/ws.md#pre-final-gate-ci)).
GitHub Actions Windows runners may supply NTFS 8.3 paths in `TEMP`, `TMP`
or `USERPROFILE`, such as `C:\Users\<short-name>\AppData\Local\Temp`.
On native Windows, exercise short-path `TEMP` when pre-verifying or changing
path normalization/validation, or explicitly guard canonical symlink/short-path
equivalence. Compare resolved identities rather than rejecting equivalent
short and long spellings; retain confinement checks.


Level 1 validates routine Go and MCP changes. With `CI` unset locally,
`lite all` (`-tags=browser -short`) fails loud by default when Playwright is
absent from `WS_PLAYWRIGHT_MODULE` and `NODE_PATH`. Pass
`WS_ALLOW_PLAYWRIGHT_SKIP=1` on Node-only hosts to skip unavailable Playwright,
noting that explicit broken paths and resolved load or launch failures still
fail.

```bash
cd agents-plugin-tool
bash scripts/ci-test-shard.sh lite all
# Node-only host without Playwright
# WS_ALLOW_PLAYWRIGHT_SKIP=1 bash scripts/ci-test-shard.sh lite all
# Only when explicitly requested:
# bash scripts/ci-test-shard.sh long
scripts/smoke-ws-mcp.sh ..
```

Level 2 validates local release assets:

```bash
cd agents-plugin-tool
scripts/build-release-assets.sh 0.57.0-dev
python3 ../agents-plugin-wsflow/bin/ws-mcp-launcher.py version
cd dist
shasum -a 256 -c SHA256SUMS
```

Level 3 validates Codex plugin-managed MCP startup from the installed plugin
cache. This level requires a human-in-the-loop plugin cache refresh when plugin
files change: uninstall/install `wsflow` in the Codex UI or start a fresh session
after cache refresh is available. Then run:

```bash
codex mcp get wsflow
codex exec --dangerously-bypass-approvals-and-sandbox --json \
  'There is an enabled MCP server named wsflow. Use its tool named project_tree with arguments {"root":"/absolute/path/to/checkout"}. Do not use shell commands. Reply with the exact server name, exact tool name, and the first non-empty line of the tool result.' \
  < /dev/null
```

Success means the JSONL output contains an MCP tool call with server `wsflow`, tool
`project_tree`, and a result whose first non-empty line is `ai-docs/`.

Pair Level 1 lite coverage with `go test -short -race` on the changed behavior.
Use Level 2 for release/build changes and Level 3 whenever `.codex-plugin/plugin.json`, `.mcp.json`, launcher behavior, or
installed plugin packaging changes.

### Schema-Change Verification Checklist

When editing `agents-plugin-tool/internal/mcp/toolsot/*.d.ts`, catalog rendering, or tool metadata, do not rely on a feature-scoped `-run` filter alone:

- **Run the cross-surface parity tests:** Always run `TestDoAutoInjectJSONFormatParity` and `TestDocVisibleTransformations` alongside `TestToolCatalogTiersAndBudget`, `TestToolsGoldenParity`, and `TestDocReturnShape*`, because schema or metadata edits can silently regress Code Mode return-shape auto-injection or transformed `ws/doc` views.
- **Check pinned tool counts after fixture regeneration:** `WS_REGEN_TOOLS_GOLDEN=1` and `WS_REGEN_RETURN_SHAPE_BASELINE=1` rewrite `testdata/tools_golden.json` and `testdata/return-shapes/*` and return early without updating hardcoded tool/binding counts. When adding or removing tools, inspect the fixture diff and update the pinned counts manually in `agents-plugin-tool/internal/mcp/tool_golden_test.go`, `agents-plugin-tool/internal/mcp/doc_return_shape_test.go`, and `agents-plugin-tool/internal/mcp/tool_catalog_test.go`, then rerun without the `WS_REGEN_*` flags.

## Standalone CLI-Only Recovery Runbook

These steps are for the operator at a terminal, outside a hosted agent.
Use the affected OS account and start from the repository root.
Go source paths below are relative to `agents-plugin-tool/`.
Keep the same `WS_CACHE_HOME` and `WS_CONFIG_HOME` as the failed owner. Pause
automatic restarters and close clients that could launch another daemon.
Explicitly disable both multiplexers by setting
`codex.app_server_multiplexer=false` and `agy.acp_multiplexer=false` in
`project`, `repo`, or `global` config (because `codex.app_server_multiplexer`
defaults to `true` in `v0.56.0`; session overrides do not apply to launch
resolution). Do not launch a successor under `exec.locked` or
`lock-supervisor`. On macOS, descendant cleanup can kill it even after
detachment with `setsid`.

**If an upgrade failed, read step 5 before terminating processes or starting
any binary.** The floor on disk decides which owner can safely run. No part of
this procedure requires a working MCP session or dashboard UI.

### 1. Identify the owner and stop only confirmed orphans

`WS_CACHE_HOME` overrides the entire cache root. Otherwise both Go and the
launcher use `~/.cache/ws@kang-sw-devenv` (a fixed product directory name)
under the account's home, including on native Windows. Call its `dashboard` subdirectory D. Desktop installation
paths do not establish which cache is active.

Run this inventory from the checkout with Python 3. On Windows
use `python` in place of `python3` if appropriate. It prints only selected
fields because endpoint and holder records contain credentials. On
PowerShell, if quoting interferes, paste the Python code between
the single quotes into the Python interpreter started from this directory.
Leave a blank line after indented blocks in interactive mode.
The singleton probe may create a missing lock file.

```sh
python3 -c '
import json, os
from scripts.dev import load_launcher
launcher = load_launcher()
d = launcher.proxy_daemon_dir(os.environ)
print("D", d)
for p in [d/"endpoint.json", d/"last-running-executable.json",
          *sorted((d/"live"/"holders-go").rglob("*.json")),
          *sorted((d/"holders-go").rglob("*.json"))]:
    if p.is_file():
        r = json.loads(p.read_text(encoding="utf-8"))
        print(p, {k:r[k] for k in ("kind","id","pid","port","started_at","start_ticks","binary_hash","version","executable","binary_sha256") if k in r})
print("singleton free", launcher.daemon_absence_proven(d))
'
```

Set `D` to the exact printed directory with `D='/absolute/path/to/dashboard'`
or `$D = Read-Host 'Dashboard directory'` in PowerShell.
The launcher probes `D/dashboard.lock` briefly. Only a successful probe
establishes absence at that instant. A stale
`endpoint.json` or a persistent lock filename alone proves nothing. Stop on
unreadable evidence. Cross-check endpoint PID, start time, executable and
command line against the OS. Match `D/live/holders-go/core-v1-<binary_hash>.json`
to `holder serve`, `--kind=core` and `--cache-dir` pointing to `D/live`.
Also check the legacy `D/holders-go` under cache dir D, `pty/` and old
`shards/`. The generation's `.owner.lock` and `.start.lock` are coordination
files. Leave them in place. Compare the executable digest with the recorded
hash when the file still identifies the running binary. PID reuse or a changed
path requires fresh evidence.

```sh
# macOS or Linux. Supply one positive PID from the inventory.
read -r target
case "$target" in ''|0*|*[!0-9]*) echo "Invalid PID" >&2; exit 1 ;; esac
if [ "$target" -le 1 ]; then exit 1; fi
ps -p "$target" -o user=,pid=,ppid=,lstart=,command=
ps -ax -o pid=,ppid=,command= | awk -v p="$target" '$2 == p'
```

```powershell
$target = [int](Read-Host 'Verified PID')
if ($target -le 1) { throw 'Invalid PID' }
$owner = Get-CimInstance Win32_Process -Filter "ProcessId=$target"
$owner | Select-Object ProcessId,ParentProcessId,CreationDate,ExecutablePath,CommandLine
Get-CimInstance Win32_Process -Filter "ParentProcessId=$target" |
    Select-Object ProcessId,CreationDate,ExecutablePath,CommandLine
```

A Core holder can outlive a healthy daemon replacement and serve several
tenants. Check descendants recursively. Preserve every holder with live,
unacknowledged or uncertain work and recover its compatible owner. Prefer a
normal shutdown when available. Only for a confirmed stranded process, verify
the same PID, creation time and command again immediately before acting.
For a verified decimal PID greater than 1, use `kill -TERM "$target"` on POSIX. Reinspect
before considering `kill -KILL "$target"` as a last resort. On Windows,
`Stop-Process -Id $target -Confirm` terminates the process forcibly.
Never kill by image name or process group. Recheck the OS inventory and
singleton lock before starting a replacement. Preserve records and logs.

Sources include `internal/wsstate/paths.go`, `internal/wsdashboard/endpoint.go`,
`cmd/ws-mcp/dashboard.go`, `internal/wsholdergo/{discovery,ensure}.go` and
`agents-plugin-wsflow/bin/ws-mcp-launcher.py`.

### 2. Build and start from a shell

Direct `ws-mcp serve --stdio` is retired in 0.56.0. The plugin launcher still
proxies stdio to the daemon. Use `dashboard` for a foreground cold start.
For a local build, set the resource roots in that shell with
`export WS_RSRC_ROOT="$PWD/agents-plugin-wsflow/rsrc" WS_SKILLS_ROOT="$PWD/agents-plugin-wsflow/skills"`
or use `$env:WS_RSRC_ROOT = (Resolve-Path agents-plugin-wsflow/rsrc).Path`
and `$env:WS_SKILLS_ROOT = (Resolve-Path agents-plugin-wsflow/skills).Path`.
The restart script sets both for you. Embedded package resources take
precedence. Clear any separate `WS_RSRC_DEV_CHECKOUT` override for a clean
embedded start.

With Go, Python 3, Node and the frontend dependencies installed, build into a
fresh private directory you can retain. Stop on any command failure. The
following POSIX example uses the checkout's source version, `0.56.0-dev`.

```sh
stage=$(mktemp -d)
bin="$stage/ws-mcp"
python3 agents-plugin-tool/scripts/generate-package-assets.py
node agents-plugin-tool/frontend/build.mjs
(cd agents-plugin-tool && go build -trimpath -o "$bin" ./cmd/ws-mcp)
python3 agents-plugin-tool/scripts/write-runtime-metadata.py "$bin"
shasum -a 256 "$bin"  # Linux may use sha256sum "$bin"
```

```powershell
$stage = New-Item -ItemType Directory -Path (Join-Path $HOME ([guid]::NewGuid().ToString()))
$bin = Join-Path $stage.FullName 'ws-mcp.exe'
python agents-plugin-tool/scripts/generate-package-assets.py
node agents-plugin-tool/frontend/build.mjs
Push-Location agents-plugin-tool
try { go build -trimpath -o $bin ./cmd/ws-mcp } finally { Pop-Location }
python agents-plugin-tool/scripts/write-runtime-metadata.py $bin
Get-FileHash -Algorithm SHA256 $bin
```

Choose one start method after step 4. Keep the binary and hash-bound
`.metadata.json` sidecar together. Any signing must precede metadata creation.

- For foreground diagnostics with a free singleton, run `"$bin" dashboard`
  or `& $bin dashboard` in PowerShell. Leave the terminal open. Check stderr
  as well as `D/dashboard.log`.
- For a detached restart, run
  `python3 scripts/dev.py rerun daemon --staged "$bin" --embedded --no-seed --health-window 0`.
  PowerShell can use `python scripts/dev.py rerun daemon --staged $bin --embedded --no-seed --health-window 0`.
  This reuses the specified file in place and requires valid runtime metadata.
  Alternatively use `python3 scripts/dev.py rerun daemon --local --embedded --no-seed --health-window 0`
  for local build and staging, including configured macOS signing.
  The script runs `daemon-start --replace` under the starter gate and checks
  the replacement via REST. A zero monitoring window disables the five-minute
  watch and automatic rollback. `--no-seed` leaves package runtimes alone.
  If the old HTTP listener hangs, resolve its ownership in step 1 first.

Read the **new** endpoint and compare the returned `pid`, `port`, `version`
and `content_hash` with its identity and the SHA-256 above. The following
uses the launcher's loopback `GET /health` and sends no token. Adjust the
expected version when checking a different build.

```sh
python3 -c '
import os
from scripts.dev import load_launcher
l = load_launcher()
e = l.read_daemon_endpoint(l.proxy_daemon_dir(os.environ))
if not e: raise SystemExit("missing endpoint")
h = l.daemon_health(e["port"], 3)
if not h or any(h[k] != e[k] for k in ("pid","port","version")): raise SystemExit("owner mismatch")
print({k:h[k] for k in ("pid","port","version","content_hash")})
if h["version"] != "0.56.0-dev": raise SystemExit("unexpected source version")
if h["content_hash"].lower() != input("Expected binary SHA-256: ").strip().lower(): raise SystemExit("binary hash mismatch")
'
```

See `scripts/dev.py` (`build_local`, `check_built`, `restart_daemon`),
`cmd/ws-mcp/{main,hosted_cli,dashboard}.go` and `internal/wsdashboard/daemon_http.go`.

### 3. Refresh plugin snapshots

Back up local configuration first. From the intended checkout run
`bash scripts/install-claude-plugin.sh` on macOS/Linux or
`.\scripts\install-claude-plugin.ps1` in PowerShell. The installers stage
`agents-plugin-wsflow` into `~/.claude/plugins/ws-plugin/wsflow`, update managed
marketplace and plugin registrations, and preserve an existing
`.local-devenv-runtime` from `wsflow` or legacy `ws`. PowerShell creates the
marker if missing. Check the preserved `source_root`, `tool_dir` and `go`
paths before relying on source repair. Review the changes to the managed
entries in `~/.claude/settings.json` and `~/.claude/plugins/known_marketplaces.json`.
The shell installer also updates `~/.claude.json` and attempts
`claude plugin install wsflow@kang-sw-devenv` when Claude is on PATH.
Keep unrelated local settings and restart Claude.

Codex has no verified standalone local snapshot installer or updater in this
checkout. Inspect `~/.codex/config.toml` for the local marketplace and
`~/.codex/plugins/cache/kang-sw-devenv/wsflow/<version>/.codex-plugin/plugin.json`
for the installed version (older pins can use `ws`). Register a missing source
with `codex plugin marketplace add "$PWD"` from the checkout. Registration
alone does not install it. Start a fresh Codex session after editing a registered
local source. For first install or stale plugin-managed MCP configuration,
use the Codex Plugins UI to install or uninstall/reinstall and start a new
session. Local marketplaces cannot use the Git marketplace upgrade command.
Avoid hand-editing the cache. See [Codex integration](codex-integration.md#plugin-operations)
and [Local Devenv Repair](#local-devenv-repair).

### 4. Revert live source with no HTTP service

Unset `WS_MCP_DASHBOARD_DEV_SOURCE` in the starting shell and remove it from
any launch environment that would restore it. Use
`unset WS_MCP_DASHBOARD_DEV_SOURCE` or
`Remove-Item Env:WS_MCP_DASHBOARD_DEV_SOURCE -ErrorAction SilentlyContinue`.
The swap lives in a process-local atomic snapshot initialized to embedded
assets. There is **no persisted mount file** to remove. The global
`dashboard.dev_source_swap_enabled` setting gates swaps and does not select a
root. Restart with step 2's foreground command or `--embedded`, which skips
`dev.py`'s attempt to restore the previous live root. Its `run_daemon_start`
also removes the environment override. The CLI `live-source revert`
also needs HTTP. After recovery run `python3 scripts/dev.py live-source status`
and check that the mount is inactive. See `internal/wsdevassets/devassets.go`,
`internal/wsdashboard/devassets.go` and [Live UI workflow](live-ui-workflow.md).

### 5. Recover a failed 0.55 → 0.56 T3 boot

Inspect `D/daemon-minor-floor`, any `D/daemon-cutover-intent` marker, and the
failed start's log lines before any restart. With D set to the dashboard
directory from step 1, use
`cat "$D/daemon-minor-floor"` and `tail -n 150 "$D/dashboard.log"`, or
`Get-Content (Join-Path $D 'daemon-minor-floor')` and
`Get-Content (Join-Path $D 'dashboard.log') -Tail 150`. Also check starter
stderr. A missing endpoint does not identify the commit point.

- **Before commit** the old floor still reads `0.55` or the root is confirmed
  legacy with no prior floor. Look for `holder cutover preflight before predecessor replacement failed`
  (unconsented healthy predecessor or detached classification census),
  `holder cutover recheck under dashboard.lock failed before minor floor advancement`
  (unconsented locked preflight), or
  `holder cutover recheck under dashboard.lock failed before minor floor advancement after --cutover-stop-holders was requested`
  (consented path; this message makes no unchanged-data claim because holders
  may already have been stopped). Strict read-only preflight checks legacy
  holders, live and legacy Go holder generations, complete-SQLite (bounded fresh
  registration opens, no `sessions/*` census) or single-traversal legacy records,
  and hosted exec from a read-only WAL
  snapshot. Recoverable active-holder, dead-holder record/association and
  hosted-running refusals request `--cutover-stop-holders` consent; corruption,
  unreadable state, unsupported schema and unresolved evidence refuse
  non-modally. With consent, a bounded Go-holder stop must prove quiescence and
  never fabricates an acknowledgement (legacy Python holders still refuse).
  Unconsented refusal leaves the predecessor, floor and original data unchanged:
  leave the original owner running or, if absent, restart its verified original
  0.55 binary with `dashboard` in the same environment, let it finish and
  durably consume work normally, then retry 0.56. On a consented or wait-failure
  refusal, follow the message: finish remaining old-owner work or restart the
  original owner; do not fabricate acknowledgements. A pre-floor
  `daemon-cutover-intent` remnant is not consent and is cleaned unhonored on the
  next start.
- **After commit** the file contains `0.56` followed by a newline. Recovery is
  forward-only from this write, even when no listener ever appeared. The
  singleton owner writes and verifies the floor before post-floor registration
  repair, hosted-exec settlement, `SessionKeys.BindSessions`, `wsmeta.Open`,
  migration and endpoint publication; a pending `daemon-cutover-intent` marker
  is retained on failure with `holder cutover recovery under dashboard.lock failed after minor floor 0.56 was committed; pending cutover intent is retained and no endpoint was published`.
  Restart the compatible 0.56 owner to resume idempotent recovery: it verifies
  quiescence, recomputes the stage read-only, unions the original agent ids,
  reconciles and settles, then clears the marker before publishing. Check
  `bind session store`, `open metadata store`, `metadata cutover`,
  `load metadata snapshot` and `holder cutover recovery` errors. Repair the
  cause, rebuild the compatible 0.56 owner and repeat step 2. A corrupt,
  truncated or unreadable intent marker fails closed retained. Never delete or
  lower the floor, invoke `--below-floor`, or open changed stores with 0.55.
  In Desktop, a post-floor update failure with no eligible revalidated LKG at
  or above the floor keeps the staged update for a forward retry instead of
  rolling back; an eligible same-minor LKG may still be used for ordinary
  rollback.
- **Uncertain state** includes `minor floor refused start`, `write minor floor`
  or `verify minor floor` errors, and an unreadable, corrupt or truncated
  `daemon-cutover-intent` marker, until the durable floor and marker state are
  independently verified. Stop if the floor is unexpectedly missing, malformed,
  unreadable or newer than the proposed owner, or if a committed floor is below
  the pending marker floor. Preserve the complete cache, marker and logs for
  recovery. Never infer downgrade safety from a failed boot.

For an offline integrity check, first ensure the owner has exited and the
singleton is free. Back up the stores with their WAL and SHM companions.
Run these read-only checks on a consistent offline copy with D set to its
dashboard directory. Require `ok` from each existing database. Investigate
missing expected databases or errors before starting the compatible owner.
Do not create empty replacement files. Finish with step 2's health check.

```sh
sqlite3 -readonly "$D/../sessions.db" 'PRAGMA quick_check;'
sqlite3 -readonly "$D/metadata.sqlite" 'PRAGMA quick_check;'
```

See `internal/wsdashboard/{ensure,daemon_start,minor_floor,holder_cutover,holder_cutover_start,holder_cutover_recovery,holder_cutover_records_plan,holder_cutover_stop}.go`,
`internal/wsmeta/holder_preflight_candidates.go`,
`internal/execjob/hosted_cutover.go`,
`desktop/electron/{runtime-manager,cutover-process,daemon-connect,daemon-starter}.cjs`
and [Release compatibility, row 63](release-compatibility.md#scenario-sheet).

## Troubleshooting

- MCP startup fails before JSON-RPC: inspect launcher stderr; stdout must remain
  clean.
- Plugin-managed root resolution points at the plugin cache: pass an explicit
  absolute `root`, call setup with the repository's absolute filesystem path, or
  check `WS_MCP_PROJECT_ROOT` propagation.
- Installed plugin files changed but Codex still starts old behavior: refresh
  the plugin cache through UI uninstall/install or a fresh Codex session.
- Runtime surface mismatch: inspect the running daemon with the Python
  launcher's `runtime capabilities`, or check the binary's hash-bound metadata
  and compare it with `runtime.json`; never execute the binary as a probe.
- Windows startup reports Python alias problems: install Python 3 and refresh
  the plugin so Codex rematerializes the MCP entry.
- Routing or implementation context lost after context compaction: expected — the
  transcript is summarized, but session state persists in
  `<cache root>/sessions.db` (see Session key store). Recover by calling
  `ws.workflow_manual(session_key: <key preserved in the compaction summary>)`,
  which reloads the manual primitives and restores the agenda/todo Session State.
  Do not call `ws.ferrule` to "re-enter" — it is non-idempotent and mints a new key,
  orphaning the prior state.

### Debugging Live Dashboard APIs with an Owner-Provided Login URL

Daemon state and cache directories (`<cache-root>/dashboard/`, `<cache-root>/sessions/`, etc.) are intentionally protected from `ws/agent.grant` and direct subagent file reads. When the owner explicitly shares a localhost dashboard `?login=<token>` URL during live debugging (for example, `http://<same-loopback-host>:<port>/s/<reply-id>?login=<token>`), inspect live daemon state through the authenticated dashboard HTTP API instead of attempting cache grants:

1. **Delegate via `ops-runner:small`** (`authority: "workdir-write"`).
2. **Authenticate with a temporary cookie jar and remove it in the same command:**
   ```bash
   ck=$(mktemp /tmp/ws-dash-ck.XXXXXX)
   trap 'rm -f "$ck"' EXIT
   curl -sS -c "$ck" -L -o /dev/null '<owner-provided-login-url>'
   curl -sS -b "$ck" 'http://<same-loopback-host>:<port>/api/ephemeral/calls'
   ```
   (Common read-only debug endpoints include `/api/ephemeral/calls`, `/api/ephemeral/calls/<id>`, `/health`, and other dashboard JSON routes defined under `agents-plugin-tool/internal/wsdashboard/`.)
3. **Strict token hygiene:** Never echo, log, commit, or paste the `?login=<token>` query value or session cookie bytes into chat, whiteboard entries, tickets, or repository files. Always clean up the cookie jar via `trap` in the same shell invocation.
