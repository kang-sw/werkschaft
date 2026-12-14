---
title: "세션 키 스토어 단일 라이터 SQLite(sessions.db) 이관·비데몬 ws-mcp 제거 및 180일 보관 정합화 (T3)"
related:
  261214-refactor-daemon-cold-scan-and-archive-fallback-io: "Companion 0.55.x T0 patch on develop covering Areas 1/3/4 while this T3 ticket isolates Area 2 on track/0.56."
  261212-feat-session-index-hot-archive-buckets-and-lazy-load: "Defines session_archive_catalog, permanent retention of non-deleted leads, and dashboard.session_retention_days (180d) expiration of (3748)=a classes."
  261214-bug-session-children-full-key-store-scan: "Introduced session-lineage.db (subsumed and retired by sessions.db here) and deferred <cache>/sessions/ GC."
  261119-epic-ws-daemon-sqlite-storage: "Prior daemon SQLite storage epic that migrated daemon-only boards and metadata (wsmeta), leaving <cache>/sessions/ on individual JSON files because standalone ws-mcp still existed."
---

# Daemon-Exclusive Session Key Store SQLite Migration (sessions.db), Non-Daemon ws-mcp Retirement, and 180-Day Retention Alignment (T3)

## Background

Post-reload pprof diagnosis of the running daemon (PID 75942, owner-reported workload observation) revealed 23,276 `<cache>/sessions/<key>/` directories on disk (`key.json`, `agenda.json`, `todos.json`, `whiteboard.json`, `sublead.json`, `policy_parent.json`, `playbook.json`, `key.json.lock`; `agents-plugin-tool/internal/mcp/session_layout.go:23-30,57-58`, `session_sublead.go:25`, `session_policy_parent.go:30`, `session_playbook_marker.go:18`), driving severe cold-scan IOPS and forcing persistent side-indexes (`<cache>/session-lineage.db`; `session_lineage.go:70`, `session_lineage_db.go:23-34`) and bounded RAM record caches (`SessionRecordCaches` / `sessionRecordCache`; `session_record_cache.go:24-79,104`).

Codebase inspection confirms that `agents-plugin-wsflow/bin/ws-mcp-launcher.py:2405-2425,2620-2638` already proxies 100% of production MCP (`serve --stdio`) and CLI calls through the daemon over HTTP `/mcp` and forbids standalone fallback (`DaemonUnavailable` at `ws-mcp-launcher.py:1002-1004`), while `agents-plugin-wsflow/hooks/compact-revive-nudge.py`, `agents-plugin-tool/cmd/ws-mcp/holder.go`, and `agents-plugin-tool/internal/wsholdergo/` never read or write `<cache>/sessions/`. Only legacy Go entrypoints (`DirectStdio` in `agents-plugin-tool/cmd/ws-mcp/main.go:51-53,89-130` and `DirectCall` in `agents-plugin-tool/cmd/ws-mcp/hosted_cli.go:113-117`) still construct out-of-daemon servers against `<cache>/sessions/`.

In addition, `agents-plugin-tool/internal/mcp/session_auth.go:155` hardcodes `keyRetentionAge = 30 * 24 * time.Hour` and runs `s.sessions.maybePrune()` (`session_prune.go:41-87`) synchronously inside `ferrule` (`handleLeadLogin`, `server_sessions.go:57`). This 30-day TTL conflicts with `RegistryRetention = 180 * 24 * time.Hour` (`agents-plugin-tool/internal/wsdashboard/registry.go:63`), `dashboard.session_retention_days` (`wsdashboard/session_retention.go:5-19`), and `261212-feat-session-index-hot-archive-buckets-and-lazy-load`'s permanent retention of non-deleted leads: premature key deletion wipes `Overrides`, `Note`, `Agenda`, `Todos`, and `do-state.db` `kv_state` rows (via `pruneDoStateStores`, `session_prune.go:177-227`) before lead revive (`EnsureLead`, `agent_keys.go:119-120`) and breaks standalone `ferrule` (`relogin_session_key` / `handleLeadRelogin`, `server_sessions.go:70-72,98-126`).

## Decisions

- **(4055)=c — T3 compatibility boundary (`0.56.0`):** Owner approved a T3 minor boundary (`0.56.0`) to migrate `<cache>/sessions/` and `<cache>/keys/` to a SQLite single source of truth alongside retiring non-daemon `ws-mcp`.
- **(4056)=a — `track/0.56` branch isolation:** Isolate this T3 work on `track/0.56` while Areas 1/3/4 ship immediately as a T0 patch (`261214-refactor-daemon-cold-scan-and-archive-fallback-io`) on `develop` (`0.55.x`).
- **(4057)=a — Retire non-daemon `ws-mcp` & adopt daemon-exclusive `sessions.db`:** Remove production non-daemon `ws-mcp` (`DirectStdio` and `DirectCall`, keeping in-process Go `mcp.NewServerWithOptions` / `mcp.Server` unit-test constructors) and store `<cache>/sessions/` in a daemon-owned single-writer (`PRAGMA locking_mode=EXCLUSIVE`, WAL) `<cache>/sessions.db` that subsumes `<cache>/session-lineage.db`.
- **(4058)=a — 180d retention alignment & async `cacheGCLoop` GC:** Align `sessions.db` retention GC 100% with `session_archive_catalog` / `dashboard.session_retention_days` (180d default): retain active, parked, and archived non-deleted leads (and any ancestor of a retained or live descendant) permanently until explicitly deleted, and expire the three `(3748)=a` classes (explicitly deleted leads, ended standalone CLI sessions, and closed non-lead workers/subagents) at `dashboard.session_retention_days` (180d default). Remove synchronous pruning from `ferrule` and run GC asynchronously inside `cacheGCLoop`.
- **Dedicated DB (`<cache>/sessions.db`):** Store session key records in a dedicated `<cache>/sessions.db` (`PRAGMA locking_mode=EXCLUSIVE`, WAL, following `wsmeta/store.go:162-170`) rather than inside `<cache>/dashboard/metadata.sqlite` (`wsmeta`), avoiding write-lock contention with dashboard metadata while subsuming `session-lineage.db`.

### Compatibility Tier: T3 (Old-Version Boundary, Owner-Approved)

- **Boundary enforcement:** Advance the minor boundary from `0.55` to `0.56`:
  - `agents-plugin-tool/cmd/ws-mcp/main.go:19` (`var version = "0.55.8-dev"` -> `0.56.0-dev` on `track/0.56`).
  - `agents-plugin-wsflow/runtime.json:3-4` (`"plugin_version"`, `"required_mcp"` range updated for `0.56`).
  - `agents-plugin-tool/internal/wsdashboard/minor_floor.go:148-202` (`CheckMinorFloor`, `checkMinorFloorForIntent`, `updateMinorFloor`) and `agents-plugin-tool/internal/wsdashboard/daemon_start.go:87-91,549-553` write and enforce `daemon-minor-floor` (`0.56`) under `dashboard.lock`.
  - `agents-plugin-tool/internal/wsdashboard/ensure.go:229-231,265-269` enforces `checkMinorFloorForIntent` before replacement or startup.
  - `agents-plugin-tool/internal/wsdashboard/proxy.go:268-270,290-292` refuses `/mcp` hellos whose protocol or minor (`SameMinor`) mismatches the `0.56` daemon before any store write.
  - `agents-plugin-wsflow/bin/ws-mcp-launcher.py:1010-1016,2419-2421` (`DaemonNewerMinor`) immediately fails previous-minor plugin sessions with the update-and-restart error when a `0.56` daemon is running.
- **T4 avoidance (non-destructive one-time boot import):** Under the daemon singleton lock (`dashboard.lock`), run a one-time idempotent boot import reading legacy `<cache>/sessions/<key>/*` and `<cache>/keys/<key>.json` into `<cache>/sessions.db`, recording completion in SQLite metadata while leaving all legacy files untouched on disk for rollback safety (following `ai-docs/manuals/release-compatibility.md` Row 17 `metadata.sqlite` cutover and Row 35 whiteboard copy-once pattern).
- **Explicit `--below-floor` downgrade consequence:** Because `0.56+` writes exclusively to `<cache>/sessions.db` and leaves legacy files untouched, new `0.56+` key writes are not visible to a `0.55.x` daemon started with `--below-floor`, and legacy file edits made during a downgrade are not re-imported once the boot migration marker is set.

### Rejected Alternatives

1. **Multi-process WAL SQLite keeping `DirectStdio`/`DirectCall` alive:** Unnecessary cross-process lock complexity for dead non-daemon entrypoints already proxied 100% by `ws-mcp-launcher.py`.
2. **Sibling date-bucket directory archival (`<cache>/sessions-archive/YYYYMMDD/`) for `<cache>/sessions/`:** Inferior to SQLite for hot small structured key records (`performance.md` Storage Type 2); owner selected T3 SQLite.
3. **7d/30d short TTL for session keys:** Conflicts with 180d `dashboard.session_retention_days` and permanent non-deleted lead revival (`EnsureLead`, `ferrule(relogin)`), wiping `Agenda`, `Todos`, `Overrides`, `Note`, and `do-state.db` `kv_state`.
4. **Merging session keys into `dashboard/metadata.sqlite` (`wsmeta`):** Unnecessary write-lock coupling between high-frequency MCP session-key operations and dashboard metadata writes.

## Constraints

- **Target branch / merge destination:** **`track/0.56`**. Isolate all T3 / minor-bump work on `track/0.56` and do NOT merge into `develop` until advancing to `0.56` with explicit owner approval (`AGENTS.md` `### Branch Policy`).
- **Implementation conventions (read before editing matching paths):**
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`)
  - `ai-docs/manuals/performance.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/ws-mcp.md` (`agents-plugin-tool/internal/mcp/`)
  - `ai-docs/manuals/wsflow-mirroring.md` (`agents-plugin-wsflow/`)
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-wsflow/`, `agents-plugin-tool/`)
- **Rollback safety (T4 avoidance):** Never delete or mutate legacy `<cache>/sessions/<key>/*` or `<cache>/keys/<key>.json` during the initial boot import.
- **Test constructor preservation:** Keep in-process Go `mcp.NewServer` / `mcp.NewServerWithOptions` constructors working for unit tests.
- **Unified test wait criteria:** All new or modified Go tests MUST comply with `ai-docs/manuals/testing.md` (`wstestutil.Wait*`, zero new `time.Sleep`/raw timers) and pass `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`.
- **Performance rules (`ai-docs/manuals/performance.md`):** Classify `sessions.db` as Storage Type 2 (small mutable state) with a single daemon-held `PRAGMA locking_mode=EXCLUSIVE` WAL connection (Rule 4), bounded RAM caching of hot metadata (Rule 1), and indexed `LIMIT batch` queries with zero O(N) full-collection scans on steady-state reads, mutations, or GC passes (Rule 9).
- **Host-neutral rule `(3909)=a`:** Never hardcode machine-specific lock profile names.

## Phases

### Phase 1: Retire production non-daemon `ws-mcp` (`DirectStdio` / `DirectCall`) and establish `track/0.56` T3 boundary

- Remove production `DirectStdio` (`agents-plugin-tool/cmd/ws-mcp/main.go:51-53,89-130`) and `DirectCall` (`agents-plugin-tool/cmd/ws-mcp/hosted_cli.go:113-117`, `internal/mcp/process_env.go:163-173`) out-of-daemon execution paths so production `ws-mcp` requires a daemon `/mcp` endpoint and fails clearly without one; keep Go in-process `mcp.NewServer` / `mcp.NewServerWithOptions` constructors for unit tests and update `agents-plugin-tool/cmd/ws-mcp/main_test.go` and affected `internal/mcp/*_test.go` tests accordingly.
- Advance `0.56` minor-boundary version and floor constants across `agents-plugin-tool/cmd/ws-mcp/main.go`, `agents-plugin-wsflow/runtime.json`, and `wsdashboard/minor_floor` / `wsflow` compatibility fixtures per `release-compatibility.md` and `wsflow-mirroring.md`.
- **Verification:** Targeted `go test -race` on `./cmd/ws-mcp/...` and `./internal/wsdashboard/...` proving direct CLI/stdio rejection without a running daemon, `0.56` minor-floor T3 lockout enforcement, and `agents-plugin-wsflow` contract tests (`python3 -m unittest discover agents-plugin-wsflow/tests`, `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`).

### Phase 2: Implement daemon-exclusive `<cache>/sessions.db` (subsuming `session-lineage.db`) and T4-safe boot import

- Design and implement `<cache>/sessions.db` (`PRAGMA locking_mode=EXCLUSIVE`, WAL) with indexed columns for `key`, `parent`, `policy_parent`, `scope`, `root`, `last_touched_at`, plus all `sessionKeyRecord` fields (`Overrides`, `Note`, `ReviewTrackNudgeShown`, `MailboxReplyOpened`, `Harness`, `HarnessSession`, `HarnessCwd`, `CompanionRole`), immutable markers (`sublead`, `policy_parent`, `playbook`), and `agenda` / `todos` / legacy `whiteboard` payloads.
- Implement one-time idempotent boot migration under `dashboard.lock` importing all legacy `<cache>/sessions/<key>/*` and `<cache>/keys/<key>.json` records into `sessions.db` (preserving `key.json`/directory/legacy-file mtime as `last_touched_at`, recording migration completion in SQLite metadata, and leaving legacy files untouched on disk).
- Cut over `sessionStore` (`session_auth.go`, `session_layout.go`, `session_sublead.go`, `session_policy_parent.go`, `session_playbook_marker.go`, `agent_keys.go`, `server_sessions.go`), `isAncestor`, `session.children`, `WhiteboardNudges.discover()` (`whiteboard_nudges.go:282`), and `do-state.db` `liveCheck` (`session_prune.go:190-200`) to query `sessions.db` directly; retire `<cache>/session-lineage.db`, `key.json.lock`, and `sessionRecordCache` filesystem polling.
- **Verification:** `go test -race` across `./internal/mcp/...`, `./internal/wsdostate/...`, and `./internal/wsdashboard/...` proving idempotent boot import, untouched legacy file preservation, exact `isAncestor` / `session.children` / `WhiteboardNudges` parity, zero `sessions/` directory scans after cutover, and `do-state.db` `liveCheck` parity.

### Phase 3: Unify `sessions.db` retention GC with `dashboard.session_retention_days` (180d) and move off synchronous `ferrule`

- Remove synchronous `s.sessions.maybePrune()` from `handleLeadLogin` (`agents-plugin-tool/internal/mcp/server_sessions.go:57`) so `ferrule` never stalls on retention sweeps.
- Wire async `cacheGCLoop` (`wsdashboard/cache_gc.go:560-577`, `cmd/ws-mcp/dashboard.go:453-456`) SQLite GC honoring `(4058)=a`: permanently retain active, parked, and archived non-deleted leads (consulting `session_archive_catalog` / live registry) and all ancestors of any retained or live descendant; expire the three `(3748)=a` classes (explicitly deleted leads, ended standalone CLI sessions, and closed non-lead workers/subagents) via bounded indexed `LIMIT batch` queries at `dashboard.session_retention_days` (180d default), cascading `pruneDoStateStores` and `pruneMailboxHistory`.
- **Verification:** `go test -race` covering >180d archived lead revival (preserving `Agenda`, `Todos`, `Overrides`, `Note`, and `do-state.db` `kv_state` rows), ancestor-chain retention protection, 180d expiration of `(3748)=a` classes, non-blocking `ferrule`, `TestTestwaitRatchet`, and `TestWindowsTestStaticGuards`.
