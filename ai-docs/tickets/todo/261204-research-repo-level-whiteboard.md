---
title: "리서치: Git 추적 저장소(Repo) 레벨 화이트보드 및 고정 갤러리 표시"
related:
  261203-refactor-whiteboard-storage-to-daemon-cache: moved session whiteboards to daemon cache
  261204-feat-pinned-gallery-new-panel-and-3-section-rail: potential Pinned Gallery host surface for repo whiteboard
---

# Research: Git-Tracked Repo-Level Whiteboard and Pinned Gallery Display

## Background

Session whiteboards were recently migrated to daemon-cached SQLite databases (`261203-refactor-whiteboard-storage-to-daemon-cache`). That design fits ephemeral/session-scoped deliberation well, because session boards are tied to a single `reply-id` and do not need to be shared via Git.

However, the owner also wants a **repo-level whiteboard** tracked in Git under the repository tree and displayed in a dedicated panel in the Pinned Gallery (`#bgal`), primarily for:
- Tracking project roadmaps across sessions and clones
- Persistent user reminders and cross-session notes

Key owner intent:
- **Opaque handling in `whiteboard.query` and `whiteboard.update`:** leads/agents should be able to update or query repo-level topics through the existing single whiteboard MCP API without learning a separate tool surface.
- **Known friction area:** indexing, monotonic ID assignment, and multi-branch/worktree merging can become messy if SQLite or naive integer counters are tracked directly in Git.

This research ticket investigates storage format, ID/indexing, opaque MCP routing, multi-session concurrency, and Pinned Gallery integration before any implementation ticket is drafted.

## Grounded Codebase Surface

*(Starting points to verify during investigation.)*

- `agents-plugin-tool/internal/mcp/whiteboard_store.go:13-40,65-135`, `whiteboard_registry.go:22-50,162-243`, `261203-refactor-whiteboard-storage-to-daemon-cache` (`.done/`): session boards live in daemon cache `<cache>/dashboard/whiteboards/<reply-id>/.board.sqlite` with `locking_mode=EXCLUSIVE` (`wswhiteboard/board_db.go:58-160`).
- `agents-plugin-tool/internal/wswhiteboard/store.go:288-340`: monotonic integer counters (`Counter` for `(01)`, `EntrySeq` for `e1`, `PanelCounter` for `p1`, `Seq`, `SettleSeq`, `AnswerSeq`).
- `agents-plugin-tool/internal/mcp/whiteboard_tools.go:172-381`, `session_state.go:955-962`: `whiteboard.query` and `whiteboard.update` currently route strictly by `session_key` -> `ReplyID(key)` and trigger session-scoped side effects (`stampBoardInputs`, `whiteboardSeen`, `enableWhiteboardKnobForSession`, `recordWhiteboardEffects`).
- `agents-plugin-tool/internal/wsdashboard/dashboard_page.go:66-77,325-360`, `cards-gallery.js`: `#bgal` currently docks active-session `#bcol` items or fixed `G.SYS` pages (`workpanel`, `ticketmap`, `git`).

## Storage Format & Git-Mergeability

Binary `.board.sqlite` files opened with `locking_mode=EXCLUSIVE` (and `-wal`/`-shm` sidecars) cannot be cleanly diffed, merged, or checked out concurrently across worktrees.

Candidate git-tracked canonical formats under `ai-docs/`:
1. **Per-topic Markdown/YAML files + local derived daemon cache index:** human-readable, diff-friendly, merges cleanly unless two branches edit the exact same topic lines; daemon maintains a derived in-memory or cache SQLite index invalidated by mtime/git-head.
2. **Append-only NDJSON event log + snapshot cache:** avoids merge conflicts on distinct topic appends, though edits/deletes remain event-sourced and harder for humans to inspect/hand-edit in Git.
3. **Pure on-demand file-backed loader (no SQLite cache):** simplest disk footprint, though full-board scans on every query must be evaluated against `ai-docs/manuals/performance.md` (especially Windows AV file-touch cost).

## Indexing & ID Collision Prevention

Session whiteboards allocate monotonic integer IDs (`Counter` -> `(01)`, `EntrySeq` -> `e1`, `PanelCounter` -> `p1`). Across concurrent branches or worktrees:
- Sequential integer IDs collide on merge whenever two branches independently create `(01)` or `e1`.
- Cache/index state can go stale on external `git pull`, `git checkout`, `git merge`, or `worktree.release`.

Investigation targets:
- Evaluate namespaced/short-hash/ULID topic and entry IDs (e.g., `(r-a1b2)` or date/hash prefix) vs per-file stem identity vs deterministic re-indexing.
- Define cache invalidation on external Git mutations (stat/dir-stamp check vs fsnotify vs on-demand git-tree/mtime validation).

## Opaque Single-API Routing (`whiteboard.query` & `whiteboard.update`)

`whiteboard.query` and `whiteboard.update` currently resolve the board exclusively from `session_key` -> `ReplyID(key)` and apply session-only side effects (`stampBoardInputs`, `whiteboardSeen`, `enableWhiteboardKnobForSession`, `recordWhiteboardEffects`).

Investigation targets:
- How callers address a repo-level topic transparently (explicit optional `scope`/`board` parameter, or topic ID prefix/namespace routing) while preserving **T0** additive compatibility (`ai-docs/manuals/release-compatibility.md`).
- Suppressing session-only side effects (`whiteboardSeen`, conversation ring projections, session unread badges) when mutating or querying the repo board.

## Multi-Session Concurrency & Write Ownership

Multiple leads or worktrees may read or mutate the repo-level whiteboard simultaneously:
- Clarify canonical path resolution across worktrees (active worktree `ai-docs/...` vs main clone root) so edits land in the branch/worktree the caller intends to commit.
- Clarify Git discipline: whether `whiteboard.update` only writes working-tree files (leaving staging/committing to the session's `git.commit`) or auto-commits on a dedicated metadata ref/branch.

## Pinned Gallery Presentation

Determine how the repo-level whiteboard surfaces in `#bgal`:
- Dedicated `G.SYS` page vs global pinned panel inside the 3-section rail (`261204-feat-pinned-gallery-new-panel-and-3-section-rail`).
- Live refresh path when repo files change (either via `whiteboard.update` SSE broadcast or filesystem/stat watch on the active repo root).

## Constraints

- **No phases:** Research ticket; follow-up implementation tickets will be derived from `## Outcome Ledger` (`Verified Findings` + `Confirmed Decisions`) once `## Open Decision Queue` items are settled.
- **No binary SQLite in Git:** Any Git-tracked repo-level whiteboard format must avoid committing `.board.sqlite` / `-wal` / `-shm` binaries.
- **T0 compatibility target:** Any additive parameters on `whiteboard.query` / `whiteboard.update` should remain **T0** per `ai-docs/manuals/release-compatibility.md`.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`)

## Outcome Ledger

### Verified Findings

- Session whiteboards are stored per `reply-id` in daemon cache `<cache>/dashboard/whiteboards/<reply-id>/.board.sqlite` with `locking_mode=EXCLUSIVE` (`whiteboard_store.go`, `whiteboard_registry.go`, `wswhiteboard/board_db.go`, `261203-refactor-whiteboard-storage-to-daemon-cache`).
- `wswhiteboard/store.go` uses monotonic integer counters (`Counter`, `EntrySeq`, `PanelCounter`, `Seq`, `SettleSeq`, `AnswerSeq`) scoped to a single SQLite board instance.
- `whiteboard.query` and `whiteboard.update` resolve strictly from `session_key` -> `ReplyID(key)` and trigger session-scoped side effects (`stampBoardInputs`, `whiteboardSeen`, `enableWhiteboardKnobForSession`, `recordWhiteboardEffects`).
- `#bgal` currently hosts active-session docked `#bcol` items and fixed `G.SYS` pages (`workpanel`, `ticketmap`, `git`).

### Confirmed Decisions

- None yet — pending office discussion of `## Open Decision Queue` (`(2086)`–`(2090)`).

### Proposals

- *(Non-authoritative)* Store canonical repo-level topics as human-readable text files (e.g., per-topic Markdown/frontmatter under `ai-docs/`) with a non-tracked derived index/cache in daemon memory or `<cache>`, using collision-resistant topic/entry IDs.
- *(Non-authoritative)* Route `whiteboard.query` / `whiteboard.update` opaquely via an additive T0 `scope` / `board` parameter (or distinct repo topic prefix) while bypassing session-ring and `whiteboardSeen` side effects.

### Open Questions

- Exact Git-tracked storage format, ID scheme, opaque routing contract, worktree write/commit ownership, and Pinned Gallery host surface — tracked in `## Open Decision Queue` (`(2086)`–`(2090)`).

### Rejected Alternatives

- Tracking `.board.sqlite` (`locking_mode=EXCLUSIVE`) directly in Git — causes binary merge conflicts, `-wal`/`-shm` hazards, and worktree lock contention.

## Open Decision Queue

Last ID: (2090)

- (2086) [open] [policy] Git-tracked canonical storage format and derived index strategy.
  - a) **(Recommended)** Per-topic Markdown + YAML frontmatter files under `ai-docs/whiteboard/` (human-editable, clean Git diffs/merges) backed by an ephemeral daemon in-memory/cache index invalidated on mtime/Git-head change.
  - b) Append-only NDJSON event log tracked in Git + daemon cache snapshot (minimizes merge conflicts on concurrent appends, less human-readable).
  - c) Single consolidated YAML/JSON document tracked in Git without a separate cache index.
- (2087) [open] [policy] Topic/entry ID scheme to prevent collisions across concurrent branches and worktrees.
  - a) **(Recommended)** Short collision-resistant hash/ULID or slug-scoped IDs (e.g., `r-<shortid>`) for repo boards while keeping `(01)` / `e1` integers for session boards.
  - b) File-stem identity for topics (`<YYMMDD>-<slug>`) with hash/timestamp entry IDs.
  - c) Keep monotonic integer counters with automatic renumbering on merge conflict.
- (2088) [open] [policy] Opaque single-API routing contract in `whiteboard.query` and `whiteboard.update` (T0 additive).
  - a) **(Recommended)** Explicit optional `scope: "repo"` (or `board: "repo"`) parameter, plus transparent prefix recognition (e.g., `repo:<id>`) on `update`/`query` so single-topic updates need no extra ceremony; suppress `whiteboardSeen` and conversation ring projections for repo boards.
  - b) Separate `repo_whiteboard.*` MCP tools rather than overloading `whiteboard.query` / `whiteboard.update`.
  - c) Implicit fallback: read/write repo board automatically whenever a topic ID matches a repo topic, without a `scope` parameter.
- (2089) [open] [policy] Worktree write target and Git commit discipline for repo-level whiteboard mutations.
  - a) **(Recommended)** Write into the caller session's active worktree `ai-docs/` path without auto-committing (included in the session's normal `ws/git.commit` flow), with file-level read/write serialization in the daemon.
  - b) Always write to the primary clone's `develop` (or `review-track`) worktree rather than pooled `impl/*` worktrees.
  - c) Auto-commit or store on a dedicated orphan/notes Git ref managed by the daemon.
- (2090) [open] [policy] Pinned Gallery host surface and live refresh model for the repo-level whiteboard.
  - a) **(Recommended)** Host as a built-in global panel/preset in the 3-section rail (`261204-feat-pinned-gallery-new-panel-and-3-section-rail`), refreshing on `whiteboard.update` SSE events plus periodic/focus stat checks.
  - b) Add `"repoboard"` as a 4th fixed `G.SYS` system icon in `.gal-group-sys`.
  - c) Render inside `#bcol` as a special pinned section rather than `#bgal`.
