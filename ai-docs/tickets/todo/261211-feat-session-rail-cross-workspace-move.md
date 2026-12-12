---
title: "세션 레일 크로스 워크스페이스 드래그 이동"
related:
  261211-feat-claude-native-session-import: shares handoff checkpoint boot primitive for creating a destination session seeded from prior state
---

# Session Rail Cross-Workspace Drag Move

## Background

Users occasionally start a conversation in one workspace or worktree and later want to move that session into another workspace or worktree directly from the dashboard session rail via drag-and-drop.

Currently, `rail.js:247` / `interactions.js:681` (`dropRefusal()`) explicitly rejects drops across workspaces (`"workspace"`) and worktrees (`"group"`). Codebase exploration confirmed that two core primitives already make cross-workspace migration feasible without breaking worktree isolation:

1. Whiteboard stores live globally outside project folders (`C/dashboard/whiteboards/<reply_id>/.board.sqlite`, `whiteboard_store.go:38`).
2. External compaction rotation (`compaction.go:1629`) already builds a `<compaction-checkpoint>` (`<lead-summary>` + recent dialog) and boots a fresh process at a target `cwd` with restored `Session State`.

## Decisions

- **Approach A — Destination session creation + state handoff + source closure (confirmed `(2712)=a`):**
  Create a new session bound to the destination workspace/worktree with a fresh `session_key`, migrate the whiteboard store (`.board.sqlite`), attachments (`inbox/attachments`), agenda, and a compaction handoff checkpoint, and close (or retire) the source session.
  - Preserves the `"only mint writes root"` key-immutability invariant (`session_auth.go:377`) and deterministic `ReplyID(key)` derivation (`replyid.go:22`), avoiding widened auth-cache and lease validation risk.
  - Shares the handoff checkpoint boot primitive with `261211-feat-claude-native-session-import`.
  - **Rejected:** Approach B (`(2712)=b`) — atomic in-place `root`/`cwd` rebind keeping the same `reply_id`, URL, and peer mailbox address. Rejected because mutating `root` on an existing key breaks key-immutability across auth caches and lease validation surfaces.

## Constraints

- Required manuals to consult before implementation and `ready/` promotion:
  - `ai-docs/manuals/release-compatibility.md` (settle T0–T2 compatibility tier before `ready/` promotion; avoid T3)
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/frontend-typescript.md`
  - `ai-docs/manuals/live-ui-workflow.md`
- Never silently drop active processes, child agents, or pooled worktree leases during migration.

## Open Decision Queue

Last ID: (2740)

- (2736) [open] [policy] Source session post-move handling
  Context: After migrating whiteboard, attachments, agenda, and checkpoint to the new destination session, how should the source session appear in the original workspace?
  Options: (a) Close and archive the source session immediately with a final migration log entry pointing to the new `reply_id`; (b) Keep the source session visible as closed/read-only with a "moved" badge until manually archived.
  Recommendation: a — avoids duplicate clutter in the rail while keeping an audit pointer in the closed log.

- (2737) [open] [policy] PWA remote binding handoff on move
  Context: Under Approach A, the destination session gets a new `reply_id` and `/s/<reply_id>` URL.
  Options: (a) Automatically rebind active PWA remote pointers from the old `reply_id` to the new `reply_id` inside the migration transaction; (b) Leave PWA bindings untouched and let the user select the new session manually.
  Recommendation: a — prevents mobile PWA sessions from breaking unexpectedly after a desktop rail drag.

- (2738) [open] [policy] Target worktree resolution when dropping onto a multi-worktree workspace group
  Context: A workspace group in the rail may contain multiple worktrees (`.rwt` headers).
  Options: (a) Require dropping onto a specific worktree header (`.rwt`) when multiple worktrees exist, while allowing workspace-header drop when only one worktree exists; (b) Always target the workspace's root/default worktree on workspace-header drop and show the resolved path in the confirmation modal.
  Recommendation: b — keeps workspace-level drag ergonomic while making the destination path explicit before confirming.

- (2739) [open] [announced] Active-resource guard before migration
  Citation: OS processes (`exec` jobs), running turns (`TurnOpen`), live child agents (`direct-children`), and pooled worktree leases (`worktree.acquire`) cannot be teleported across roots; the confirmation flow must block migration while any of these are active and display which resource blocks it.

- (2740) [open] [announced] Cross-repo path awareness in handoff checkpoint
  Citation: Whiteboard panel snapshots are preserved verbatim, while `wb:relate ticket`, `wb:panel src`, `whiteboard_read_referenced`, and `agenda` entries may contain relative paths from the old root. Inject explicit `"migrated from <oldRoot> to <newRoot>"` metadata into the compaction handoff checkpoint so the destination session does not misinterpret stale paths.

## Phases

### Phase 1: Cross-workspace move backend & rail drop UX

*To be refined into concrete API/UI contracts, compatibility tier, and verification cases once the Open Decision Queue is settled before `ready/` promotion.*

- Add backend migration endpoint and transactional handoff (active-resource guard, destination session minting, `.board.sqlite` + `inbox/attachments` + `agenda` copy/move, compaction checkpoint boot sharing primitives with `261211-feat-claude-native-session-import`, source closure, and optional PWA rebind).
- Update session rail drag-and-drop (`rail.js`, `interactions.js`) to distinguish valid cross-workspace/worktree move drops from invalid drops and open a confirmation modal showing source/destination roots, active-resource checks, and `reply_id` change notice.
- Add Go unit/race tests for active-resource rejection, atomic handoff, whiteboard/attachment preservation, and frontend tests for rail drop target detection and confirmation flow.
