---
title: "화이트보드 저장 경로 데몬 캐시(<cache>/dashboard/whiteboards/) 이전 (T3)"
related:
  - 261203-feat-session-retention-180d-bottlenecks-and-bin-gc
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 5205c1bb2601955e
sage-review-completeness-reviewed: 5205c1bb2601955e
---

# Move Whiteboard Storage from Repo `ai-docs/whiteboards/` to Daemon Cache (`<cache>/dashboard/whiteboards/`)

## Background

Whiteboards currently store `.board.sqlite` (and `.bak-*` backups) inside each Git worktree at `<root>/ai-docs/whiteboards/<reply-id>/`, registered in `<git-common-dir>/info/exclude` via `registerWhiteboardExclude`. The original reason for keeping boards inside the repository — letting users open raw HTML whiteboard files directly in the workspace — was retired when whiteboards moved to SQLite-only storage and dashboard-rendered `<ws:view>` / sandboxed mockup bundles (`mockup_bundles` table inside `.board.sqlite`).

Keeping `.board.sqlite` inside the repository has two concrete drawbacks:
1. `worktree.release` runs `git reset --hard && git clean -ffdx`, which can wipe git-excluded `ai-docs/whiteboards/` inside pooled worktrees (silent board loss).
2. Repo metadata pollution via `<git-common-dir>/info/exclude` and 8 duplicated `ai-docs/whiteboards` path joins across `internal/mcp/`.

Code inspection confirmed that mockups are already snapshotted inside `.board.sqlite` (`mockup_bundles`), item images/file links resolve live against `record.Root`, and standalone `ws-mcp` never opens boards (`boards == nil` → `errWhiteboardOwner`).

## Decisions

- **(41)=a (Owner explicit T3 approval, 2026-12-03):**
  - **Target cache path (Option A):** `<cache>/dashboard/whiteboards/<reply-id>/` — I/O-free pure string join (preserving `mcp/whiteboard_registry.go#L222-L231` hot-path invariant), survives worktree/root deletion, reuses existing flat `wswhiteboard/artifact_gc.go` (`<id>` + `.bak-<stamp>` + `trySweepDir` held-board guard), and avoids `dashboard/sessions/<id>/` (`PruneRegistrations` `os.RemoveAll` EXCLUSIVE-SQLite hazard).
  - **Compatibility tier: T3 (owner explicitly approved on `v0.55` minor line).** Isolate implementation on `track/0.55` per `AGENTS.md` `### Branch Policy` while `develop` ships `0.54.x` patches; integrate only when advancing to `0.55`.
  - **Lazy 1-time migration:** Refined and finalized by `(57)` below (non-destructive copy-once, no legacy deletion or sentinel).
- **(57) (Owner final settled migration design, 2026-12-03; supersedes `(55)` / queue `(46)` and the move/sentinel clause of `(41)=a`):**
  1. **Cache-only active authority in `0.55+`:** `0.55+` always opens, reads, and mutates whiteboards exclusively at `<cache>/dashboard/whiteboards/<reply-id>/`. It never writes to `<record.Root>/ai-docs/whiteboards/<reply-id>/` and does not maintain a dual-path active read/write resolver.
  2. **Non-destructive copy-once lazy migration (no deletion, no sentinel, no re-migration):** On open of `<reply-id>`:
     - If `<cache>/dashboard/whiteboards/<reply-id>/` already exists: open it directly and **never** re-migrate from `<record.Root>/ai-docs/whiteboards/<reply-id>/`, even if the legacy folder still exists or its contents differ.
     - Else if `<record.Root>/ai-docs/whiteboards/<reply-id>/` exists: perform a non-mutating, WAL-safe copy (copy `.board.sqlite` + `-wal`/`-shm` as-is — or read-only snapshot — into a dot-prefixed staging directory under `<cache>/dashboard/whiteboards/`, leaving any checkpointing to the staged cache copy so legacy files are never opened read-write or modified), fsync, and atomically rename to `<cache>/dashboard/whiteboards/<reply-id>/`, **without deleting or modifying legacy repo files** and **without writing any `schema_version: 3` or `schema_version: 4` sentinel** at the legacy path.
     - Else (neither exists): preserve lazy open semantics (read/peek paths return `os.ErrNotExist` and `Revision()` returns `0`, still consulting any pre-folder legacy session-record reader); create a fresh board lazily only on first mutation (`mutateWhiteboard` → `CreateBoardDBWithBundles`) directly in `<cache>/dashboard/whiteboards/<reply-id>/`, with zero writes under `<record.Root>/ai-docs/whiteboards/` and zero new `registerWhiteboardExclude` entries.
  3. **Retain legacy-path retirement GC only:** Keep legacy-path retirement GC (`SweepArtifacts` / `removeRetiredBoard` against existing `<root>/ai-docs/whiteboards/` directories) so leftover legacy repo copies age out naturally after their sessions retire, alongside unified `<cache>/dashboard/whiteboards/` GC.
  4. **T3 old-version boundary enforcement (source-verified):** In `0.54.x`, all whiteboard open, query, mutate, load, and dashboard calls are exclusively daemon-backed (`agents-plugin-tool/cmd/ws-mcp/dashboard.go#L94`; non-daemon processes have `boards == nil` and are rejected by `agents-plugin-tool/internal/mcp/server_dispatch.go#L92-L93`, `whiteboard_store.go#L51-L56,L85-L87`, `dashboard_page.go#L419,L440,L475,L504`, `dashboard_board_close.go#L18`, and `dashboard_answer_revision.go#L28` with `errWhiteboardOwner` / `boardUnavailable`). Under daemon-backed `v0.55`, the T3 old-version boundary is enforced at process/session startup by `dashboard/daemon-minor-floor` (`agents-plugin-tool/internal/wsdashboard/daemon_start.go#L446`, `minor_floor.go#L148-L202`), Electron's daemon connection/LKG floor checks (`agents-plugin-tool/desktop/electron/daemon-connect.cjs#L181-L194`, `lkg.cjs#L141-L158`), and the plugin launcher's `DaemonNewerMinor` guard (`agents-plugin-wsflow/bin/ws-mcp-launcher.py#L995-L1001,L1846-L1849`).
  - **Rejected:** Destructive move-and-delete migration, `.board.sqlite.migrated-bak` legacy backups, `schema_version: 3` or `schema_version: 4` legacy refusal sentinels (superseded `(55)` / `(46)`), and dual-path active read/write resolution.

## Constraints

- Read `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/ws-mcp.md`, and `ai-docs/manuals/testing.md` before editing under `agents-plugin-tool/internal/`.
- `WhiteboardStores` held-board paths MUST preserve their existing synchronization and I/O-free directory resolution: `Revision` takes the registry mutex, while `peekHeld` and `withHeldBoard` also take the slot mutex (agents-plugin-tool/internal/mcp/whiteboard_registry.go#L114-L132, agents-plugin-tool/internal/mcp/whiteboard_registry.go#L222-L231, agents-plugin-tool/internal/mcp/whiteboard_audit.go#L33-L51); no Git lookup on board path resolution.
- Authoring mockup files (`ai-docs/assets/mockups/YYMMDD/<topic>/`) remain in the repository; only `.board.sqlite` and its `.bak-*` siblings move to `<cache>/dashboard/whiteboards/<reply-id>/`.
- **Branch & `daemon-minor-floor` isolation:** Isolate implementation on `track/0.55` per `AGENTS.md` T3 Branch Policy and `ai-docs/manuals/release-compatibility.md#L200-L205`, and record a concrete T3 scenario row in `ai-docs/manuals/release-compatibility.md`. Pre-rollout dogfooding MUST run under an isolated `WS_CACHE_HOME` (`agents-plugin-tool/desktop/RELEASE.md#L377`) so the host's `dashboard/daemon-minor-floor` (`agents-plugin-tool/internal/wsdashboard/daemon_start.go#L446`, `minor_floor.go#L186-L202`) is not raised prematurely.
- **Synchronized Electron bundle + plugin rollout:** Never deploy `0.55` via `scripts/dev.py rerun daemon` alone (it skips `%LOCALAPPDATA%\Werkschaft\resources\daemon\ws-mcp.exe`, loaded via `agents-plugin-tool/desktop/electron/main.cjs#L554` → `runtime-candidates.cjs#L117`). Once a `0.55` daemon raises `daemon-minor-floor`, a `0.54.x` Electron binary fails hard on reboot (`minor_floor.go#L169-L175`) and LKG fallback is also blocked (`daemon-connect.cjs#L181-L194`, `lkg.cjs#L141-L158`). Rollout MUST build/stamp/bundle `0.55` `ws-mcp.exe` into Electron (`desktop/scripts/windows-version-info.cjs` → `verify-windows-version.cjs` → `scripts/write-runtime-metadata.py` → `desktop/scripts/assemble-daemon-input.cjs` → `desktop/scripts/package.cjs` / installer or validated `resources\daemon` mirror) AND update installed plugins (`install-claude-plugin.ps1`, Codex/AGY) atomically so plugin sessions do not hit `DaemonNewerMinor` (`agents-plugin-wsflow/bin/ws-mcp-launcher.py#L995-L1001,L1846-L1849`).
- **Post-deploy & reboot-safety acceptance check:** Rollout is incomplete until `%LOCALAPPDATA%\Werkschaft\resources\daemon\ws-mcp.exe.metadata.json` (`version: 0.55.x`, `binary_sha256`, `verify-windows-version.cjs` PASS), `/health` + `ws/runtime.read` parity, a cold-boot simulation (stop non-holder daemon with Electron closed → relaunch installed `%LOCALAPPDATA%\Werkschaft\Werkschaft.exe` cleanly against `daemon-minor-floor` without LKG recovery or stale `<userData>\runtime-updates\` shadowing), and clean plugin reconnection are all verified.
- Follow w5090 verification policy: targeted `go test` on w5090, final `-race` pass on changed packages.

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/ws-mcp.md (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)

## Prior Decisions

- 261119-refactor-ws-whiteboard-sqlite-board-store (2026-11-22, commit): "The re-check and file removal happen under the legacy lock" — bearing: constrains
- 8ac01ecf (2026-11-20, commit): "made the SQLite file authoritative before writing the old-reader refusal sentinel" — bearing: constrains
- c3aabcfc (2026-11-28, commit): "Revision() returns 0 for a board that is not held; generation starts at 1 on create." — bearing: constrains
- 0a14c785 (2026-12-03, commit): "Details reads RAM under BoardDB.mu with release(activity=false)" — bearing: constrains
- 261119-epic-ws-daemon-sqlite-storage (2026-11-19, commit): "the whiteboard is the pilot store" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/mcp/, internal/wswhiteboard/, cmd/ws-mcp/, and ai-docs/manuals/ |
| scope.surface | cross-module | daemon construction, MCP board registry, SQLite lifecycle and GC; T3 persisted-location boundary |
| scope.new_public_symbol | no | reuses NewWhiteboardStores, OpenBoardDBLazy and SweepArtifacts; new helper is unexported |
| scope.new_type_contract | yes | NewWhiteboardStores gains a cache-root argument per Phase 1 |
| scope.test_surface | existing | agents-plugin-tool/internal/mcp/whiteboard_load_test.go, whiteboard_registry_test.go; internal/wswhiteboard/board_db_test.go and artifact_gc_test.go |
| complexity.reuse_points | confirmed | whiteboardBoardDir, SweepArtifacts and trySweepDir read; flat backup parsing and held-board admission guard exist |
| complexity.side_effect_risk | high | copies authoritative SQLite data across roots via atomic staging and extends background GC across cache and legacy roots |
| risk.correctness | high | WAL-safe copy, crash-safe staging/rename, zero re-migration idempotency, and concurrent daemon ownership must preserve all board data |
| risk.fit | moderate | unified cache-root GC must coexist with legacy-path retirement GC and per-board held guards |
| risk.test | high | WAL copy, crash recovery, zero-repo-I/O idempotency, and dual-root GC scenarios span three packages |
| risk.security_or_contract | high | approved T3 minor-line boundary enforced by daemon-only 0.54.x ownership plus daemon-minor-floor and synchronized 0.55 Electron/plugin rollout |

## Phases

### Phase 1: Centralize Cache-Backed Board Directory & Remove Repo Path Duplication

**Goal:** Route all active whiteboard opens, mutations, exports, mockups, audits, closes, and unified cache GC sweeps through one cache-backed `whiteboardBoardDir(cacheRoot, replyID)` helper under `<cache>/dashboard/whiteboards/<reply-id>/`, retiring repo-side `.git/info/exclude` registration.

**Changes:**
- Pass the daemon dashboard cache root (`<cache>/dashboard`, `cmd/ws-mcp/dashboard.go#L59,L94`) into `NewWhiteboardStores` (`mcp/whiteboard_store.go`, `mcp/whiteboard_registry.go`, `mcp/whiteboard_nudges.go#L85`).
- Replace `whiteboardBoardDir(root, key)` (`mcp/whiteboard_store.go#L15-L17`) and all 8 duplicated `ai-docs/whiteboards` joins (`mcp/dashboard_page.go#L421,L442,L477,L506`, `mcp/dashboard_board_close.go#L20`, `mcp/dashboard_answer_revision.go#L13`, `mcp/whiteboard_audit.go#L34`, `mcp/whiteboard_retirement.go#L60`) with the single cache-backed helper `<cache>/dashboard/whiteboards/<reply-id>`.
- Stop calling `registerWhiteboardExclude` at all creation/import/load sites (`mcp/whiteboard_store.go#L28,L114`, `mcp/whiteboard_tools.go#L422`) and retire `registerWhiteboardExclude` (`mcp/whiteboard_tools.go#L526-L544`) once no production callers remain; keep `record.Root` only for live item image/file-link resolution, legacy-path copy-once lookup (Phase 2), and legacy-path retirement GC.
- Wire `wswhiteboard/artifact_gc.go` (`SweepArtifacts`) to sweep `<cache>/dashboard/whiteboards/` cleanly via a once-per-daemon (cache-root-keyed) trigger whose liveness set (`liveReplyIDs`) is resolved from the same daemon cache root that owns `<cache>/dashboard/whiteboards/` (not an arbitrary per-connection `WS_CACHE_HOME`), preserving `.bak-*` and `trySweepDir` held-board guards while retaining per-root legacy-path retirement GC on existing `<root>/ai-docs/whiteboards/` directories.

**Verification:**
- Targeted `go test ./internal/mcp/... ./internal/wswhiteboard/...` on w5090 confirming all board CRUD, mockup bundle serving, zip export/load, and GC operate under `<cache>/dashboard/whiteboards/<reply-id>/` with zero repo `ai-docs/whiteboards/` creation and zero `<git-common-dir>/info/exclude` writes.

### Phase 2: Non-Destructive Copy-Once Lazy Migration & Legacy-Path Retirement GC

**Goal:** Preserve every existing repo whiteboard seamlessly on upgrade (no T4 data loss) via non-destructive copy-once migration into `<cache>/dashboard/whiteboards/<reply-id>/`, with zero re-migration once present in cache and zero legacy writes or sentinels.

**Changes:**
- Extend `WhiteboardStores` open path (`mcp/whiteboard_registry.go#L182-L197`, `wswhiteboard/board_db.go#L181-L321`) to implement the `(57)` copy-once contract:
  1. **Cache exists:** If `<cache>/dashboard/whiteboards/<reply-id>/` already exists, open it directly with zero repo I/O and never re-migrate from `<record.Root>/ai-docs/whiteboards/<reply-id>/`, even if the legacy folder still exists or its contents differ.
  2. **Legacy exists (cache absent):** If `<cache>/dashboard/whiteboards/<reply-id>/` is absent and `<record.Root>/ai-docs/whiteboards/<reply-id>/` exists (`.board.sqlite` or unmigrated legacy folder-store authority), serialize against legacy-root retirement GC on the legacy directory (using the same `holdsDir`/`trySweepDir` admission guard so `removeRetiredBoard` cannot delete legacy files mid-copy; if the guard refuses because a sweep holds the legacy directory, retry or return a busy/draining error — never fall through to Case 3), perform a non-mutating WAL-safe copy (copy `.board.sqlite` + `-wal`/`-shm` — or unmigrated legacy folder files — without opening the legacy DB read-write or running a checkpoint against the legacy copy; any checkpointing runs only on the staged cache copy) into a dot-prefixed staging directory under `<cache>/dashboard/whiteboards/` (a name that cannot match `retiredBoardID` or `backupBoardID`, e.g., `.<reply-id>.migrate-<nonce>`), verify copy completeness, fsync, and atomically rename into `<cache>/dashboard/whiteboards/<reply-id>/`. Clean up stale staging directories on subsequent migration attempts for that id and/or during the cache sweep. Do **not** delete or modify any legacy repo files and do **not** write any `schema_version: 3` or `schema_version: 4` sentinel at the legacy path.
  3. **Neither exists:** Preserve lazy open semantics — read/peek paths create nothing (`OpenBoardDBLazy` returns `os.ErrNotExist`, still consulting any pre-folder legacy session-record reader; `Revision()` returns `0`), and first mutation (`mutateWhiteboard` → `CreateBoardDBWithBundles`) creates the fresh board directly in `<cache>/dashboard/whiteboards/<reply-id>/` with zero writes under `<record.Root>/ai-docs/whiteboards/`.
- Ensure legacy-path retirement GC (`mcp/whiteboard_retirement.go`, `wswhiteboard/artifact_gc.go`) continues sweeping aged retired-session directories under existing `<root>/ai-docs/whiteboards/` roots alongside the once-per-daemon `<cache>/dashboard/whiteboards/` GC (keyed to the daemon's own cache root for liveness), with held-board guards (`holdsDir` / `trySweepDir`) protecting both active cache boards and in-flight legacy copy-once migrations.
- Add tests covering:
  - Non-destructive copy-once lazy migration from repo `.board.sqlite` (including WAL + mockup bundles) to `<cache>/dashboard/whiteboards/<reply-id>/`, asserting legacy repo files remain unmodified (including no checkpoint mutation) and no sentinel is written.
  - Idempotency / no re-migration: second open hits `<cache>/dashboard/whiteboards/<reply-id>/` with zero repo I/O and never overwrites cache state even if legacy repo contents differ.
  - Lazy creation preservation: read/peek/revision on a missing board creates no cache or repo directory; first mutation creates under `<cache>/dashboard/whiteboards/<reply-id>/`.
  - Crash-safe staging & stale staging cleanup: interrupted copy before atomic rename leaves no partial `<cache>/dashboard/whiteboards/<reply-id>/` directory, staging names are ignored by board/backup GC rules, stale staging dirs are cleaned up, and the next open retries cleanly.
  - Dual-root artifact GC & concurrency: sweeps retired sessions and backups in `<cache>/dashboard/whiteboards/` using the daemon cache root's liveness set (independent of per-connection `WS_CACHE_HOME`), serializes legacy retirement against in-flight copy-once migration (proving guard contention retries or errors without falling through to Case 3), naturally retires aged dead-session legacy folders under `<root>/ai-docs/whiteboards/`, and pins non-resurrection of retired boards from leftover legacy copies (either by verifying no open path reaches a retired non-live reply-id or via an explicit guard compatible with `(57)`).

**Verification:**
- Targeted `go test -race ./internal/wswhiteboard/... ./internal/mcp/... ./cmd/ws-mcp/...` on w5090.

### Phase 3: Update Manuals, Compatibility Sheet, Literal-Path Tests & Rollout Acceptance

**Goal:** Bring all documentation, T3 compatibility records, and the 6 test files containing literal whiteboards paths (search: `rg -l whiteboards agents-plugin-tool --glob '*_test.go'`) into alignment with the new daemon cache location, and verify synchronized `0.55` rollout safety.

**Changes:**
- Update `ai-docs/manuals/ws-mcp.md#L101-L111` (replace stale `ai-docs/whiteboards/` and retired topic-folder prose with `<cache>/dashboard/whiteboards/<reply-id>/.board.sqlite` and copy-once migration semantics).
- Update whiteboard storage guidance in `ai-docs/manuals/performance.md` as needed; lines 101-103 state the general Type 5 external-reader rule, with no whiteboard-specific exception to remove (`ai-docs/manuals/performance.md#L101-L103`).
- Add a concrete T3 scenario row to `ai-docs/manuals/release-compatibility.md` citing exact `0.54.x` daemon-only ownership (`server_dispatch.go#L92-L93`, `whiteboard_store.go#L51-L56,L85-L87`, `cmd/ws-mcp/dashboard.go#L94`), `v0.55` startup floor enforcement (`daemon_start.go#L446`, `minor_floor.go#L148-L202`, `daemon-connect.cjs#L181-L194`, `lkg.cjs#L141-L158`, `ws-mcp-launcher.py#L995-L1001,L1846-L1849`), and the explicit-downgrade consequence under `(57)` (edits made by a `0.54.x` daemon after an explicit `--below-floor` downgrade write to the legacy repo copy and are not read back by a subsequent `0.55+` daemon because it never re-migrates once `<cache>/dashboard/whiteboards/<reply-id>/` exists).
- Update the 6 test files containing literal whiteboards paths: `cmd/ws-mcp/hosted_cli_notification_test.go`, `cmd/ws-mcp/whiteboard_owner_test.go`, `mcp/whiteboard_refresh_skip_test.go`, `mcp/whiteboard_tools_test.go`, `wswhiteboard/render_test.go`, and `wsdashboard/pages_test.go` (search: `rg -l whiteboards agents-plugin-tool --glob '*_test.go'`); other tests such as `mcp/whiteboard_load_test.go` use shared helpers rather than literal paths.

**Verification:**
- Automated gate: targeted `go test -race ./internal/wswhiteboard/... ./internal/mcp/... ./cmd/ws-mcp/...` on w5090 passing with zero stale repo-path assumptions.
- Pre-rollout dogfood gate (`track/0.55`): run local verification strictly under an isolated `WS_CACHE_HOME` (`agents-plugin-tool/desktop/RELEASE.md#L377`) so the host's `dashboard/daemon-minor-floor` is not raised prematurely.
- Synchronized `0.55` rollout & reboot-safety acceptance gate (when promoting `0.55`): build/stamp/bundle `0.55` `ws-mcp.exe` into Electron (`windows-version-info.cjs` → `verify-windows-version.cjs` → `write-runtime-metadata.py` → `assemble-daemon-input.cjs` → `package.cjs` / validated `resources\daemon` mirror) and update installed plugins (`install-claude-plugin.ps1`, Codex/AGY) atomically; verify `%LOCALAPPDATA%\Werkschaft\resources\daemon\ws-mcp.exe.metadata.json` (`version: 0.55.x`, `binary_sha256`, `verify-windows-version.cjs` PASS), `/health` + `ws/runtime.read` parity, a cold-boot simulation (stop non-holder daemon with Electron closed → relaunch installed `%LOCALAPPDATA%\Werkschaft\Werkschaft.exe` cleanly against `daemon-minor-floor` without LKG recovery or stale `<userData>\runtime-updates\` shadowing), and clean plugin reconnection.
