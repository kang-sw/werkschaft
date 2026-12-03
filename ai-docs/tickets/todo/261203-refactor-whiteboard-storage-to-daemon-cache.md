---
title: "화이트보드 저장 경로 데몬 캐시(<cache>/dashboard/whiteboards/) 이전 (T3)"
related:
  - 261203-feat-session-retention-180d-bottlenecks-and-bin-gc
---

# Move Whiteboard Storage from Repo `ai-docs/whiteboards/` to Daemon Cache (`<cache>/dashboard/whiteboards/`)

## Context

Whiteboards currently store `.board.sqlite` (and `.bak-*` backups) inside each Git worktree at `<root>/ai-docs/whiteboards/<reply-id>/`, registered in `<git-common-dir>/info/exclude` via `registerWhiteboardExclude`. The original reason for keeping boards inside the repository — letting users open raw HTML whiteboard files directly in the workspace — was retired when whiteboards moved to SQLite-only storage and dashboard-rendered `<ws:view>` / sandboxed mockup bundles (`mockup_bundles` table inside `.board.sqlite`).

Keeping `.board.sqlite` inside the repository has two concrete drawbacks:
1. `worktree.release` runs `git reset --hard && git clean -ffdx`, which can wipe git-excluded `ai-docs/whiteboards/` inside pooled worktrees (silent board loss).
2. Repo metadata pollution via `<git-common-dir>/info/exclude` and 8 duplicated `ai-docs/whiteboards` path joins across `internal/mcp/`.

Code inspection confirmed that mockups are already snapshotted inside `.board.sqlite` (`mockup_bundles`), item images/file links resolve live against `record.Root`, and standalone `ws-mcp` never opens boards (`boards == nil` → `errWhiteboardOwner`).

## Decisions

- **(41)=a (Owner explicit T3 approval, 2026-12-03):**
  - **Target cache path (Option A):** `<cache>/dashboard/whiteboards/<reply-id>/` — I/O-free pure string join (preserving `mcp/whiteboard_registry.go:222-231` hot-path invariant), survives worktree/root deletion, reuses existing flat `wswhiteboard/artifact_gc.go` (`<id>` + `.bak-<stamp>` + `trySweepDir` held-board guard), and avoids `dashboard/sessions/<id>/` (`PruneRegistrations` `os.RemoveAll` EXCLUSIVE-SQLite hazard).
  - **Compatibility tier: T3 (owner explicitly approved on `v0.55` minor line).** Isolate implementation on `track/0.55` per `AGENTS.md` `### Branch Policy` if `develop` is still shipping `0.54.x` patches, or land on the `0.55` minor promotion branch once advancing to `0.55`.
  - **Lazy 1-time migration + old-side refusal sentinel (avoids T4):** On first open, if `<cache>/dashboard/whiteboards/<reply-id>/.board.sqlite` is absent and `<record.Root>/ai-docs/whiteboards/<reply-id>/.board.sqlite` exists, migrate it once into the cache path and leave a schema-3 `pending.json` sentinel stub at the legacy repo path (with clear non-destructive wording) so any downgraded pre-0.55 binary refuses open cleanly (`boardDBRollbackError`) instead of silently creating a diverging empty board.

## Constraints

- Read `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/ws-mcp.md`, and `ai-docs/manuals/testing.md` before editing under `agents-plugin-tool/internal/`.
- `WhiteboardStores` hot paths (`Revision`, `peekHeld`, `withHeldBoard` in `mcp/whiteboard_registry.go:114-132,222-231`) MUST remain lock-free and I/O-free (no Git lookup on board path resolution).
- Authoring mockup files (`ai-docs/assets/mockups/YYMMDD/<topic>/`) remain in the repository; only `.board.sqlite` and its `.bak-*` siblings move to `<cache>/dashboard/whiteboards/<reply-id>/`.
- Follow `AGENTS.md` T3 Branch Policy (`track/0.55` isolation until advancing `develop` to `0.55`) and record a concrete scenario row in `ai-docs/manuals/release-compatibility.md`.
- Follow w5090 verification policy: targeted `go test` on w5090, final `-race` pass on changed packages.

## Phases

### Phase 1: Centralize Cache-Backed Board Directory & Remove Repo Path Duplication

**Goal:** Route all whiteboard opens, exports, mockups, audits, closes, and GC sweeps through one cache-backed `whiteboardBoardDir(cacheRoot, replyID)` helper.

**Changes:**
- Pass the daemon cache root (`<cache>/dashboard`) into `NewWhiteboardStores` (`cmd/ws-mcp/dashboard.go:94`, `mcp/whiteboard_store.go`, `mcp/whiteboard_registry.go`).
- Replace `whiteboardBoardDir(root, key)` (`mcp/whiteboard_store.go:15-17`) and all 8 duplicated `ai-docs/whiteboards` joins (`mcp/dashboard_page.go:421,442,477,506`, `mcp/dashboard_board_close.go:20`, `mcp/dashboard_answer_revision.go:13`, `mcp/whiteboard_audit.go:34`, `mcp/whiteboard_retirement.go:60`) with the single cache-backed helper `<cache>/dashboard/whiteboards/<reply-id>`.
- Stop calling `registerWhiteboardExclude` (`mcp/whiteboard_tools.go:526-544`) for newly created boards in the cache path; keep `record.Root` only for live item image/file-link resolution and legacy-path migration lookup.
- Wire `wswhiteboard/artifact_gc.go` (`SweepArtifacts`) to sweep `<cache>/dashboard/whiteboards/` cleanly (preserving `.bak-*` and `trySweepDir` held-board guards).

**Verification:**
- Targeted `go test ./internal/mcp/... ./internal/wswhiteboard/...` on w5090 confirming all board CRUD, mockup bundle serving, zip export/load, and GC operate under `<cache>/dashboard/whiteboards/<reply-id>/` with zero repo `ai-docs/whiteboards/` creation.

### Phase 2: Lazy 1-Time Legacy Migration & T3 Old-Side Refusal Sentinel

**Goal:** Preserve every existing repo whiteboard seamlessly on upgrade (no T4 data loss) while preventing silent divergence if an older binary ever opens the legacy path.

**Changes:**
- Extend `OpenBoardDBLazy` / `WhiteboardStores` open path (`mcp/whiteboard_registry.go:182-197`, `wswhiteboard/board_db.go:181-321`): when `<cache>/dashboard/whiteboards/<reply-id>/.board.sqlite` does not exist and `<record.Root>/ai-docs/whiteboards/<reply-id>/.board.sqlite` exists:
  1. Checkpoint/copy the legacy DB cleanly (handling WAL safely) into a temp dir under `<cache>/dashboard/whiteboards/` and atomically rename into `<cache>/dashboard/whiteboards/<reply-id>/`.
  2. Write a schema-3 `pending.json` sentinel stub (with updated refusal text that explains the board moved to the daemon cache rather than instructing users to delete files) at `<record.Root>/ai-docs/whiteboards/<reply-id>/` and remove the legacy `.board.sqlite` (+ `-wal`/`-shm`).
  3. Re-opening on the new binary is idempotent (cache path wins immediately without re-touching the repo path).
- Ensure any legacy repo-side sweep never deletes a migration sentinel stub prematurely, while `<cache>/dashboard/whiteboards/` GC runs normally.
- Add tests covering:
  - Lazy 1-time migration from repo `.board.sqlite` (including WAL + mockup bundles) to cache path.
  - Re-upgrade / second open idempotency (zero repo I/O once present in cache).
  - Old-side refusal when opening the sentinel stub (`boardDBRollbackError`).
  - Artifact GC safety around both cache boards and legacy sentinel stubs.

**Verification:**
- Targeted `go test -race ./internal/wswhiteboard/... ./internal/mcp/... ./cmd/ws-mcp/...` on w5090.

### Phase 3: Update Manuals, Compatibility Sheet & Literal-Path Tests

**Goal:** Bring all documentation, compatibility records, and the 13 literal-path tests into alignment with the new daemon cache location.

**Changes:**
- Update `ai-docs/manuals/ws-mcp.md:101-111` (replace stale `ai-docs/whiteboards/` and retired topic-folder prose with `<cache>/dashboard/whiteboards/<reply-id>/.board.sqlite`).
- Update `ai-docs/manuals/performance.md:101-103` (remove obsolete raw-file-reader exception for whiteboards).
- Add a concrete T3 scenario row to `ai-docs/manuals/release-compatibility.md` citing exact read/write/sentinel lines.
- Update the 13 test files that reference `ai-docs/whiteboards` literally (`cmd/ws-mcp/hosted_cli_notification_test.go`, `cmd/ws-mcp/whiteboard_owner_test.go`, `mcp/whiteboard_refresh_skip_test.go`, `mcp/whiteboard_tools_test.go`, `mcp/whiteboard_load_test.go`, etc.).

**Verification:**
- Targeted `go test -race ./internal/wswhiteboard/... ./internal/mcp/... ./cmd/ws-mcp/...` on w5090 passing with zero stale repo-path assumptions.
