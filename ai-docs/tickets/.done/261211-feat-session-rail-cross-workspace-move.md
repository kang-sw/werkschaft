---
title: "세션 레일 워크스페이스 간 복제·이동"
related:
  261211-feat-claude-native-session-import: shares handoff checkpoint boot primitive for creating a destination session seeded from prior state
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 9f2069b2c1d6cb4b
completed: 2026-12-15
---

# Session Rail Cross-Workspace Clone & Move

## Background

Users occasionally start a hosted lead conversation in one workspace or worktree and later want to move or clone that session into another workspace or worktree directly from the dashboard session rail — either by dragging the session row onto another workspace/worktree or via the session `...` menu.

Currently, `rail.js:247-256` (`dropRefusal`) and `dashboard-rail-interactions.js:627-784` explicitly refuse drops across workspaces (`"workspace"`) and worktrees (`"group"`). In addition, `session_auth.go:377-384` enforces `"only mint writes root"` and `replyid.go:26-30` derives `reply_id` deterministically from `ws_session_key`, so mutating `Root`/`Cwd` in place is unsafe. Instead, the codebase already provides the primitives needed for destination-session creation and state migration: global per-session whiteboard stores (`.board.sqlite`), external compaction checkpoint rotation (`PendingCompaction` + `<ws-restore>`), and `<ws-ambient>` compaction-epoch injection.

## Decisions

- **Approach A — Fresh destination session + state handoff (confirmed `(2712)=a`):**
  Create a fresh destination hosted lead bound to the target workspace/worktree with its own `ws_session_key` and deterministic `reply_id` (`session_auth.go:377-384`, `replyid.go:26-30`), migrate state, and handle the source session according to the selected mode (**Clone** or **Move**).
  - Preserves key-immutability across auth caches and lease validation surfaces, and shares handoff boot primitives with `261211-feat-claude-native-session-import`.
  - **Rejected:** Approach B (`(2712)=b`) — in-place `Root`/`Cwd` rebind keeping the same `reply_id` and mailbox address; violates `"only mint writes root"` across auth caches and worktree lease checks.

- **Two-tier Clone vs. Move model with permanent Move retirement, mailbox auto-redirect, and active-resource guards (confirmed 2026-12-14; supersedes `(2736)` and `(2739)`):**
  - **Clone:** creates a fresh destination session with copied state while keeping the source session alive and unmodified in its original workspace/worktree. Clone requires only a safe snapshot boundary (`!TurnOpen`, `!Compacting`, `!holding`, `!unparking/closing`); an idle/asleep process does not block Clone.
  - **Move:** creates the destination session with copied state, migrates pending source mailbox queue + `rec.Mail` into the destination queue, and **permanently retires** the source session (`retired_non_recoverable: true`, `redirect_to: <dest_reply_id>`) into the pending-deletion/retired lifecycle bucket.
    - All revival paths (`Runner.Reopen`, `Runner.ReopenHidden`, `Runner.TakeOver`, and rail revive actions) permanently refuse retired-by-move sessions.
    - Post-purge durability: redirect and non-recoverable tombstones must survive `PruneRegistrations`, `purgeWorktreeSessions`, and `wsmeta.Store.DeleteSession` after retention purge.
    - Mailbox auto-redirect + one-turn nudge: any subsequent `ws/mailbox.send` (including fan-out recipients) targeting a retired source `reply_id` (or slug whose owner resolves to one) resolves the redirect chain with cycle detection and a hop cap, enqueues atomically onto the resolved destination `reply_id`, and delivers a one-turn redirect nudge back to the sender telling it the session moved to the new `reply_id`. Redirect nudges must be strictly suppressed for `SystemLabel` / system-originated / redirect-nudge traffic (and self/retired senders) so automated notices can never loop or amplify.
  - **Active-resource guard for Move:** strictly blocks Move when the source session has any of the following, and reports the exact blocking resource(s) in preflight and the confirmation modal:
    1. Open, busy, or compacting turn, or pending approvals (`TurnOpen`, `Busy`, `Active`, `Compacting`, `len(approvals) > 0`, deferred/waiting mail).
    2. Any open or active child/descendant agents (`Runner.DescendantIDs` / `ActiveChildrenInWorktree`).
    3. Any active hosted or user-origin (`!`) exec jobs on the session or its descendants, or unbound exec-job tracking (`r.exec.deferred.Load() && !r.exec.bound.Load()` at `internal/wsagent/exec_lifecycle.go:591-594`).
    4. Any leased pooled worktrees owned by the source session or its descendants — checking **both** in-memory `childWorktreeLeases` **and** on-disk `ws-worktree-lease.json` files across pooled worktrees of `source.Root` so a daemon restart cannot bypass the guard.
  - **Rejected:** Old `(2736)` options (keeping a reversible closed/archived source session without permanent retirement or mailbox redirect), because dual-revival risks split-brain sessions and leaves peer mailbox addresses broken.

- **Remote / PWA binding rebind excluded (confirmed 2026-12-14; supersedes `(2737)`):**
  Remote/PWA session binding rebinding is out of scope for this ticket and remains untouched.

- **Unified rail drag-and-drop & session `...` menu via confirmation/target modal (confirmed `(3870)=a`; supersedes `(2738)`):**
  - Dragging an eligible hosted lead row (`.rs` whose `.drgrip` carries `data-host="1"`, read by `WsRail.rowMeta(row)` as `hosted && !child` at `rail.js:443-462` and `dashboard.tmpl:625`) over a different workspace (`.rws` `.wsbar`/`.wsbody`) or different worktree (`.rwt` `.wthd`/`.rs`) shows a distinct cross-workspace/worktree drop highlight instead of `dropRefusal`, and on drop opens a `<dialog>` confirmation modal (appended outside SSE-swapped `#rlist`, matching `rdelMake`/`rgitMake` with a stale-response `seq` guard) instead of calling `POST /rail/layout` (which remains strictly same-group).
  - The modal contains:
    - Mode toggle: **Move** (default on drag, or preselected from the chosen menu item) vs **Clone**.
    - Target **Workspace** selector (live workspaces) and target **Worktree** selector (for repo workspaces: preselected when dropped on a specific `.rwt`/`.rs`; defaulting to the workspace's root/primary worktree with an explicit dropdown when dropped on a multi-worktree `.wsbar` or opened from the menu).
    - Live preflight active-resource check summary (disabling Move with clear blocker reasons when Move is blocked, while still allowing Clone if Clone's snapshot boundary is satisfied) and an explicit notice of permanent retirement + new `reply_id` for Move.
  - Worktree selector edge cases (auto-confirmed technical `(3940)`): a plain-folder workspace hides the Worktree selector and targets the workspace root; a repo workspace with no admitted root worktree preselects its first live worktree in rail order and keeps the explicit dropdown; a workspace with no eligible target disables submit with a stated reason. **Rejected:** a single read-only worktree entry for plain folders — it presents a choice that does not exist.
  - The session `...` context menu (`dashboard-rail-row-menu.js`, `rpRowMake`) adds **"Move to…"** and **"Clone to…"** items for eligible hosted lead rows, opening the same `<dialog>` modal with the corresponding mode preselected.
  - Non-hosted CLI sessions, child rows, and already-retired (`retired_non_recoverable`) rows keep cross-group drops refused and omit Move/Clone menu actions.

- **State copy scope & post-compaction `<ws-ambient>` identity-check block (confirmed `(3869)=b`; upgrades `(2740)`):**
  - Destination session boots via `Runner.CreateLead` + external compaction checkpoint (`PendingCompaction` with `RestoreBundle: true`, using `wscompact.BuildCheckpoint` / summarizer ladder or existing completed checkpoint).
  - Copy `.board.sqlite` via `BoardDB.ExportArchive()` + `wswhiteboard.LoadNewBoardDB(...)` (safe under `locking_mode=EXCLUSIVE`, preserving `topics`, `entries`, `panels`, and `mockup_bundles` while resetting `item_holds`/`revision_receipts`).
  - Copy regular files from source `wsinbox.AttachmentsDir` to destination `AttachmentsDir` (refusing symlinks/irregular files) and rewrite `/s/<sourceReplyID>/attachment/<name>` URLs inside copied whiteboard `entries`/`panels` (and checkpoint text if referenced) to `/s/<destReplyID>/attachment/<name>`.
  - Copy `sessions/<wsKey>/agenda.json` (`partAgenda`) into the destination `wsKey` before the destination's first `RestoreBundle` render so `<ws-restore>` includes the migrated agenda; keep `todos.json`, `key.json`, and `whiteboard.json` fresh for the destination.
  - Destination seeding enters `Runner.CreateLead` through unexported `LeadOptions` fields (checkpoint seed + `MigrationNotice`) set only by an in-package `wsagent` migration entrypoint reached through the dashboard bridge, following the `importStagingDir` precedent (`internal/wsagent/runner_create.go:103`). **Rejected:** exported `LeadOptions` fields — they would widen the public `CreateLead` contract for a single internal caller. (auto-confirmed technical `(3942)`)
  - Inject a one-time post-compaction `<ws-ambient>` clone/move identity-check block via `conv.compactionAmbientBlock()` (persisted in an additive field on `Record` so it survives daemon restart before first turn, and cleared once `compactionAmbientSettled(true)` commits) informing the destination lead of its `move` vs `clone` provenance, new `ws_session_key`, new `reply_id`, source root, and target root, instructing it to verify workspace identity and current files rather than assuming prior root paths or source identity.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Manual-specific obligations:
  - `shipped-surface-boundary.md`: the `<ws-ambient>` identity-check notice and mailbox redirect nudge text ship to downstream agents and must stay completely project-neutral.
  - `release-compatibility.md`: the change must stay **T0–T2**; never bump `wsmeta.SchemaVersion` above `1` (T3).
  - `performance.md`: bounded hot-path file I/O; no per-event full scans on hot mailbox delivery.
- Package boundary: `wsdashboard` cannot import `wsagent` (`internal/wsdashboard/agent_sessions.go:172`); preflight inspection, checkpoint generation, destination lead creation, source retirement, and worktree lease checks must cross narrow bridge interfaces following `ClaudeImportBridge` and `AgentSessionMetaHost`.
- Compatibility guardrail: `wsagent.Record` preserves unknown top-level JSON members across rewrites via `Record.unknown` (`internal/wsagent/record.go:344-404`, **T0** for additive `omitempty` `agent.json` fields), whereas `wsdashboard.Registration` unmarshals/re-marshals through a plain typed struct without preserving unknown fields (`internal/wsdashboard/registry.go:82-152, 380-384, 497`; `release-compatibility.md` Scenario 10), so an older binary rewriting `registration.json` drops unknown fields and `PruneRegistrations` / `purgeWorktreeSessions` remove expired or deleted session directories and `agent_records`. Durable post-purge tombstones must live in an additive `wsmeta` table (`SchemaVersion == 1` at `internal/wsmeta/store.go:43, 223-257`, excluded from `keyedTables` at `store.go:812-819` / `import.go:128-132` and preserved by `wsmeta.Store.DeleteSession` at `live.go:603-624`) so older schema-1 binaries ignore and preserve it untouched (**T0**) and reopening on the new binary recovers `retired_non_recoverable` + `redirect_to` (**T2**).
- Accepted downgrade residual (auto-confirmed announced `(3943)`; consequence of the T0–T2 bound above): while an older schema-1 binary is running, it preserves `session_redirects` and `Record` additions (T0) but does not itself refuse revival of a retired source or redirect its mail; the new binary restores enforcement on reopen (T2). Enforcing in old binaries would require a T3 minor boundary, which `release-compatibility.md` reserves for explicit owner approval.
- Remote / PWA bindings are explicitly out of scope for this ticket.
- Never silently drop active processes, running turns, child agents, exec jobs, or pooled worktree leases during Move.
- Fast-verification-first policy for frontend gates (`node frontend/build.mjs --install`, `npm run --prefix frontend verify`, `generate-package-assets.py --check`, `internal/frontendcontract`, fast untagged/targeted Go tests; no unfiltered `-tags browser` sweeps).

## Prior Art

- **Session lifecycle, retirement & pruning:** `internal/wsdashboard/registry.go:35-152, 486-650`, `internal/wsdashboard/session_visibility.go:15-110`, `internal/wsdashboard/meta_routes.go:247-398`, `internal/wsdashboard/railworktreedelete.go:351-388`, `internal/wsagent/record.go:22-216, 344-404`, `internal/wsagent/handoff.go:56-201, 279-435`, `internal/wsagent/runner_operations.go:685-719, 940-977`.
- **Additive T0 `wsmeta` tables:** `internal/wsmeta/store.go:43, 223-257, 377-397, 733-819` (`retired_pi_archives`, `session_archive_catalog`, `session_layout_shadow`, `keyedTables`), `internal/wsmeta/import.go:128-132`, `internal/wsmeta/records.go:54-72` (`PutRecord`), `internal/wsmeta/live.go:603-624` (`DeleteSession`).
- **Mailbox delivery & dead-binding drain:** `internal/mcp/mailbox_tools.go:30-92, 147-250`, `internal/mcp/mailbox_fanout.go`, `internal/wsmailbox/address.go:24-93`, `internal/wsmailbox/replyid.go:26-49, 160, 228-243`, `internal/wsmailbox/queue_holds.go:47-149`, `internal/wsagent/dead_binding.go:293-310, 409-430`, `internal/mcp/lead_mail.go:359-513`.
- **Handoff boot, compaction checkpoint & `<ws-ambient>`:** `internal/wsdashboard/claude_import_routes.go:313-448`, `internal/wsagent/runner_create.go:62-134`, `internal/wsagent/compaction.go:71-108, 1510-1527, 1665-1676`, `internal/wsagent/compaction_restore.go:15-83`, `internal/wsagent/ambient.go:92-178`, `internal/wsagent/ambient_epoch.go:109-154`.
- **Whiteboard archive, attachments & agenda:** `internal/wswhiteboard/board_db.go:32, 134-186`, `internal/wswhiteboard/board_db_archive.go:18-39, 206-221`, `internal/wswhiteboard/attachment_url.go:14-22`, `internal/wsdashboard/attachment_route.go:23-67`, `internal/wsinbox/inbox.go:277-286`, `internal/mcp/session_layout.go:23-30, 67-71`, `internal/mcp/session_state.go:829-891`.
- **Active-resource & worktree-lease inspection:** `internal/wsagent/runner_archive.go:39-107`, `internal/wsagent/runner_operations.go:565-623`, `internal/wsagent/exec_lifecycle.go:425-641`, `internal/wsagent/agent_spawn.go:514-571`, `internal/mcp/worktree_lease.go:21-35, 104-125`, `internal/mcp/worktree_child_leases.go:15-54, 132-225`, `internal/mcp/worktree_list.go:277-294`.
- **Rail DnD, modals & `...` menu:** `internal/wsdashboard/assets/dashboard.tmpl:585-625`, `internal/wsdashboard/pageview_rail.go:157-186`, `internal/wsdashboard/pageview_rail_row.go:239-257, 296-414`, `internal/wsdashboard/assets/rail.js:188-199, 247-256, 306-326, 443-462`, `internal/wsdashboard/assets/dashboard-rail-interactions.js:413-848`, `internal/wsdashboard/assets/dashboard-rail-worktree-actions.js:5-277`, `internal/wsdashboard/assets/dashboard-rail-row-menu.js:23-275`.

## Prior Decisions

- 261213-feat-compaction-medium-lever-and-transcript-search (2026-12-14, commit): "Actor/capture-boundary invariant: rotateExternalSession now does only the following on the actor. It drains the capture pipeline under compactionCaptureDrainBudget (2 s)." — bearing: constrains
- bc6ed8f9 (2026-12-13, commit): "Startup already consumes only filtered metaSnap.Records plus authoritative private durable inventory. No boot Records() replacement was needed; a 40-cold/1-hot fixture verifies exclusion" — bearing: constrains
- 4b44986b (2026-12-13, commit): "badge renders strictly from authoritative RailRow.SquadLeader in every worktree regardless of Parallel Worktree Mode" — bearing: supports
- 728627cc (2026-12-08, commit): "Deletion authority must observe external resumes immediately. Keep ordinary read leases and stat-validated cache reuse; unconditional payload rereads would add I/O" — bearing: constrains
- 21564e85 (2026-12-03, commit): "Use storage type 2 (small mutable state) in the held SQLite store. Keep SchemaVersion=1: old migrate checks only newer versions, creates known tables without dropping unknown tables" — bearing: supports
- 68f935b9 (2026-12-02, commit): "Shared NeedsOverride now classifies a different clone as remote for move/close, matching ownership views." — bearing: supports
- 261114-bug-ws-dashboard-rail-drag-regression (2026-11-14, ticket): "Add wtmove with workspace, path, and exactly one displayed before or after reference in the same workspace." — bearing: constrains
- 6c7678ea (2026-11-14, commit): "dropZone(d, t, frac) takes two rowFacts objects ({rid, ws, group, live, parent, kids, star, first}) and a 0..1 pointer fraction, and returns {zone, ref, op} | {refusal} | null" — bearing: constrains

## Route Facts

| fact | allowed values (write one in `value` column) | evidence |
|---|---|---|
| scope.span | multi-file | internal/wsmeta, internal/wsagent, internal/wsdashboard, internal/mcp, internal/wswhiteboard, frontend/assets |
| scope.surface | cross-module | wsmeta, wsagent, mcp mailbox, wswhiteboard, and wsdashboard HTTP/JS interfaces |
| scope.new_public_symbol | yes | exported wsmeta redirect methods, bridge methods, and additive Record/Registration fields |
| scope.new_type_contract | yes | additive wsmeta session_redirects table, Record/Registration fields, dashboard bridge and HTTP/JS payloads |
| scope.test_surface | new-files | Go unit/-race tests in wsmeta/wsagent/mcp/wsdashboard plus TS unit tests in frontend |
| complexity.reuse_points | confirmed | Runner.CreateLead, wscompact.BuildCheckpoint, BoardDB.ExportArchive, LoadNewBoardDB, rdelMake |
| complexity.side_effect_risk | high | permanent move retirement, cross-store mailbox redirect, worktree lease and process guards, T0/T2 schema |
| risk.correctness | high | redirect cycle/hop-cap, active-resource guard parity, rollback on partial clone/move failure |
| risk.fit | moderate | wsdashboard-to-wsagent bridge boundary and existing rail drag/menu state integration |
| risk.test | high | cross-package concurrency/-race, post-prune T2 recovery, and JS modal/DnD unit coverage needed |
| risk.security_or_contract | high | CSRF/auth/target-root validation on dashboard endpoints, symlink refusal on attachments, T0/T2 boundary |

## Phases

### Phase 1: Backend Clone/Move engine, retirement tombstones, mailbox redirect & `<ws-ambient>` identity-check

- **Tombstone & compatibility store (`wsmeta`, `wsagent`, `wsdashboard`):**
  - Add T0 additive table `session_redirects` (`source_reply_id TEXT PRIMARY KEY, target_reply_id TEXT NOT NULL, retired_at INTEGER NOT NULL, reason TEXT NOT NULL DEFAULT 'move'`) to `internal/wsmeta/store.go` while keeping `SchemaVersion == 1`, excluding it from `keyedTables` and `DeleteSession`.
  - Add `omitempty` `RetiredNonRecoverable bool` and `RedirectTo string` on `wsagent.Record` and `wsdashboard.Registration`, plus `MigrationNotice` (additive `omitempty` struct: mode, source/target root, source `reply_id`) on `wsagent.Record`.
  - Enforce permanent non-recoverability in `Runner.Reopen`, `Runner.ReopenHidden`, `Runner.TakeOver`, and `railRow` (checking both record flags and `wsmeta.session_redirects`).
  - Tombstone recovery is read-through (auto-confirmed technical `(3941)`): `wsmeta.session_redirects` (plus `Record` flags) is authoritative, and registry/rail reads and revival guards overlay it in memory; `Registration` flags are written by the new binary for display but are never the sole source and are not backfilled into `registration.json` on reopen. **Rejected:** backfilling dropped `Registration` fields on reopen — adds a write per reopen and cannot help once `PruneRegistrations` has removed the directory.
- **Mailbox redirect & one-turn sender nudge (`mcp`, `wsmailbox`):**
  - Wire a bounded redirect resolver (cached/indexed in memory over `session_redirects`, no hot-path full table scans) into `deliverMailboxCopyAt` (and fan-out sends) for `AddressReplyID` (and `AddressSlug` owned by a redirected `reply_id`).
  - Resolve redirect chains with visited-set cycle detection and hop cap (`maxRedirectHops = 8`), enqueue atomically to the final `targetReplyID` (running `collectionMail` and `DrainDeadBindingMail` against `targetReplyID`), and emit a one-turn system redirect nudge (`Label: wsmailbox.SystemLabel`) back to the sender when the incoming message is non-system, non-nudge, and sender is neither empty, target, nor retired.
- **Migration engine & bridge endpoints (`wsagent`, `wswhiteboard`, `mcp`, `wsdashboard`):**
  - Expose narrow bridge methods for:
    1. **Preflight inspection:** returns eligible target workspaces/worktrees, Clone readiness (snapshot boundary), Move readiness, and structured Move blocker details (turn/busy/compacting/approvals, open/active children, active agent/user exec jobs or unbound exec state, and leased pooled worktrees combining `childWorktreeLeases` + on-disk `ws-worktree-lease.json` scan).
    2. **Execute Clone/Move:** re-validates preflight under lock; generates or reuses compaction checkpoint (`wscompact.BuildCheckpoint`); creates destination lead via `Runner.CreateLead` at target root/worktree with `PendingCompaction{RestoreBundle: true, ...}` and `MigrationNotice`; copies whiteboard via `BoardDB.ExportArchive()` + `LoadNewBoardDB(...)`; copies regular files from `wsinbox.AttachmentsDir` and rewrites `/s/<src>/attachment/<name>` URLs in copied entries/panels/checkpoint to `/s/<dest>/attachment/<name>`; copies `sessions/<wsKey>/agenda.json` (`partAgenda`); and for **Move** only, drains pending source mail into destination queue, records `session_redirects` + `retired_non_recoverable`/`redirect_to`, and retires the source session. Clean up partial destination state on failure so the source remains untouched.
  - Render `MigrationNotice` once in `conv.compactionAmbientBlock()` inside `<ws-ambient>` and clear it on `compactionAmbientSettled(true)`.
  - Expose dashboard HTTP endpoints for preflight and execute (CSRF/auth/method-guarded, rejecting non-hosted/child/retired sources and invalid/unadmitted target roots).
- **Verification:**
  - Go unit and `-race` tests covering: T0/T2 `wsmeta.session_redirects` persistence across `DeleteSession` and `PruneRegistrations`; permanent refusal of `Reopen`/`ReopenHidden`/`TakeOver`; redirect chain forwarding, cycle/hop-cap rejection, and system-label loop suppression; Move preflight blocking on open turn, active child, agent/user exec job, and both RAM + post-restart on-disk `ws-worktree-lease.json`; Clone leaving source untouched; `.board.sqlite` + `mockup_bundles` + attachment copy + `/s/<src>/attachment/` URL rewrite + `agenda.json` copy; `<ws-ambient>` clone/move identity-check emission and post-delivery clearing; and failure rollback leaving source intact.

### Result (fc86b904b0) - 2026-12-15

- **Landed** (`cb2e10a944`..`fc86b904b0`, Phase 1 commits `cb2e10a944` `c9cb938e75` `b77ae42253` `52d1f0141e` `6433f3b443` `11207464f1` `9ab95e6de1` `d0608fbdf2`, review repairs `ef2111d92b` `d310f8e7b8`, integration fixes `317a9cac00` (superseded by develop's line-stripped pooled I/O buckets in the merge) and `f90cc7da23` (cold redirect lookups gated on runner start, fixing a `SetMeta`/cold-redirect data race), develop merge `fc86b904b0`):
  - Spine: `wsagent.Record.RetiredNonRecoverable`/`RedirectTo`/`MigrationNotice`, `wsdashboard.Registration` display flags, `AgentSessionMeta` flags, `wsdashboard.SessionMigrationBridge` (preflight/execute/targets), `wsagent.SessionMigrationStores`, `Options.SessionMigration` (nil → migration disabled).
  - `wsmeta.session_redirects` T0 table (`SchemaVersion` stays 1, excluded from `keyedTables`/`DeleteSession`) with PK and batched lookups; permanent revival refusal in `Reopen`/`ReopenHidden`/`TakeOver`/`railRow` via read-through overlay (records + tombstone authoritative, `Registration` flags display-only, no backfill).
  - Runner redirect index is a bounded LRU (`sessionRedirectCache`, cap 1024, generation-guarded) with lookup order cached-positive → resident record → cached-negative → one wsmeta PK lookup; cold lookups only after runner start.
  - Mailbox redirect (`internal/mcp`): `id:` and fan-out sends resolve the redirect chain (visited set, `maxRedirectHops = 8`) inside the enqueue `Store().Update` tx so sends serialize with Move's `TransferMail`; fan-out recipients that resolve to the same final target deliver once; one-time system-label sender nudge posted after commit with loop suppression.
  - `mcp.SessionMigrationStores`: agenda copy, whiteboard copy via streamed archive rewrite (`/s/<src>/attachment/` → `/s/<dst>/attachment/`, 128 MiB inflated cap, archive bytes dropped before `LoadNewBoardDB`, mockup bundles copied byte-identical), attachment copy, `TransferMail` moving claimed texts + source reply queue + source-owned named-inbox queues ahead of the destination queue in one tx.
  - `wsagent`: readiness (Move blockers: turn/busy/compacting/approvals, open children, exec jobs, RAM + on-disk worktree leases; Clone snapshot boundary), mechanical checkpoint seed (no summarizer ladder), destination `CreateLead` with `PendingCompaction{RestoreBundle}` + `MigrationNotice` rendered once in `<ws-ambient>` and cleared on settle, `ExecuteSessionMigration` with destination hold, Move source hold from step 1, turn-generation + lease re-validation before retirement, durable tombstone before source close, detached-ctx post-close mail sweep, rollback that leaves the source intact, and startup reconciliation of interrupted Moves (open retired source → transfer + close; tombstone with missing target → forgotten; abandoned Move destination → closed).
  - `wsdashboard`: local-browser-only (TrustedWrite local) CSRF/method-guarded preflight/execute/targets routes refusing non-hosted, child, retired sources and unadmitted roots; source's current root excluded from targets; i18n strings in all dashboard locales; `cmd/ws-mcp` wiring.
- **Decisions:** source must be open; mechanical checkpoint; Runner implements the bridge directly; single-hop `Runner.MailRedirect` with chain resolution in `mcp`; `rec.Mail` alone is transferable (not a Move blocker); user input/sends during an in-flight Move are deferred by the source hold and abort the Move via the turn-generation guard rather than being lost; named-owner discovery via `Presence.Owner` → reply-id match.
- **Review (lite + performance):** fixed all Important findings — state drift before retirement (source hold + generation/lease re-validation), mail stranded by redirect resolved outside the tx (tx-internal resolution), crash split-brain (startup reconciliation), named-inbox mail (transferred in tx), unbounded redirect index (bounded LRU, cold PK lookup), whiteboard archive memory (streamed rewrite with limits); minor `resolveWorktreePoolValue` repeated config reads fixed; TransferMail ordering documented and enforced.
- **Verification:** `go build ./...`, `go vet ./...` and `GOOS=windows go vet ./...` pass on the merged tree `fc86b904b0` (develop `bb6be18d52` merged in; conflicts in `runner_operations.go`, `dashboard.tmpl` and `pooled_compaction_test.go` resolved). `-race` on the merged tree: `internal/wsdashboard/...` ok (2110s, 7374 pass, 29 skip, 0 races); `internal/wswhiteboard/...` ok (606s, 2579 pass, 0 races); `internal/wsmeta` ok (62.9s), `internal/wsi18n` ok, `internal/wsmailbox` ok, `internal/wstestutil` ok; `internal/mcp/...` full run 0 races, with failures limited to worktree hook/release/acquire tests, `TestSupervisorConfigKnobsTuneAndList`, a TempDir-cleanup race and a git segfault, all clustered in a host daemon-restart window — the whole 162-test failing group passes on an isolated `-race` rerun (379s, 0 races); `cmd/ws-mcp/...` 0 races, only `TestLockRemoteHoldControllerLeaseEnds/timeout` (untouched lock code, READY wait under load) failed and passes isolated under `-race`; `internal/wsagent` 0 races, with config-default test-isolation failures (e.g. `TestWerkShipsNoDefaultTierModel`, `TestScannerErrorIsFatal`) that pass in isolation and fail the same way on pristine develop `bb6be18d52`. Pre-merge: `internal/wsagent` `-race` at `f90cc7da23` 435.6s, 0 races (one load flake passing isolated x6, after the full run surfaced and `f90cc7da23` fixed a `SetMeta`/cold-redirect data race); `internal/mcp/...` `-race` at `d0608fbdf2` pass (2300s).
- **Unresolved (Minor):** a crash between source close (6c) and the post-close sweep (6d) leaves mail queued on the retired source's reply-id queue unswept at startup (startup reconciliation handles open retired sources only); rollback double failure can leave destination-queued mail; `DiscardDestination` does not clear the destination reply-id queue; `PrependReply` does not trim to `MaxQueueLen` until the next enqueue; named mail arriving after the source's presence owner is cleared at close is not swept.

### Phase 2: Rail cross-workspace/worktree DnD, `...` menu & Move/Clone confirmation modal

- **Rail drag-and-drop (`rail.js`, `dashboard-rail-interactions.js`):**
  - Keep `POST /rail/layout` strictly same-group.
  - For eligible hosted lead rows (`data-host="1"`, `!d.child`, not retired), detect cross-workspace (`.rws` `.wsbar`/`.wsbody`) and cross-worktree (`.rwt` `.wthd`/`.rs`) hover in `rdOver` with a distinct valid cross-target highlight (instead of `dropRefusal`), and on drop in `rdEnd` open the Move/Clone confirmation modal prefilled with the dropped workspace (and dropped `.rwt` worktree when dropped on a specific worktree/row, or default/root worktree when dropped on a multi-worktree `.wsbar`).
  - Keep cross-group drops refused for non-hosted CLI rows, child rows, and retired rows.
- **Session `...` context menu (`dashboard-rail-row-menu.js`):**
  - Add **"Move to…"** and **"Clone to…"** entries to `rpRowMake` for eligible hosted leads, opening the same confirmation modal with the corresponding mode preselected.
- **Confirmation & target-selection `<dialog>` modal (`wsdashboard` frontend/CSS/i18n):**
  - Implement a `<dialog>` modal mounted outside SSE-swapped `#rlist` (following `rdelMake`/`rgitMake` and `dashboard-style.md` borderless tonal surfaces, with stale-response `seq` protection) showing:
    - Mode toggle (**Move** vs **Clone**),
    - Target **Workspace** and **Worktree** selectors (hiding or simplifying worktree selector for plain-folder workspaces),
    - Live preflight status & active-resource blocker list (preventing Move submission when blocked, while allowing Clone if safe),
    - Clear warning of permanent retirement + new `reply_id` / auto-redirect on Move,
    - Busy/in-flight submission state and navigation/focus to the newly created destination session upon success.
  - Add localized strings across all supported dashboard locales.
- **Verification:**
  - Frontend build (`node frontend/build.mjs --install`), `npm run --prefix frontend verify` (`tsc` + TS unit tests covering cross-workspace/worktree drop detection, non-hosted/child refusal, modal state & blocker gating, menu item presence), `python agents-plugin-tool/scripts/generate-package-assets.py --check`, `internal/frontendcontract`, targeted `wsdashboard` Go tests (`TestRail*`, i18n parity tests), and live visual check once merged.

### Result (fc86b904b0) - 2026-12-15

- **Landed** (`5a8d598b77`, review repair `0a6c770e63`, develop merge `fc86b904b0` keeping develop's rail line plus `data-retired`): hosted-lead rail rows (`data-host="1"`, non-child, non-retired) get cross-workspace (`.rws` bar/body) and cross-worktree (`.rwt` header/row) drop targets with a distinct valid highlight in `rdOver`; `rdEnd` opens the Move/Clone `<dialog>` prefilled with the dropped workspace/worktree (default worktree on a multi-worktree workspace bar); `POST /rail/layout` stays same-group and non-hosted/child/retired rows keep `dropRefusal`. The row `...` menu adds **Move to…** / **Clone to…** for eligible hosted leads. The modal (mounted outside `#rlist`, `rdelMake`/`rgitMake` pattern, borderless tonal surfaces) has a mode toggle, workspace/worktree selectors (simplified for plain folders), live preflight with blocker list (Move submit gated, Clone allowed when safe), permanent-retirement + new `reply_id`/auto-redirect warning, busy state, stale-response `seq` guard, and focus/navigation to the new session. Strings localized in all dashboard locales.
- **Decisions:** preview runs once per opened source and mode/target changes re-gate locally; drop opens in Move mode; selector keys `js.rail.mig.field.workspace`/`worktree`; pending/rejected (non-admitted) worktrees are refused as drop targets and an explicitly wanted worktree that is not listed yields `no_target` instead of silently falling back; an unparseable 200 execute reply keeps submit disabled until re-check; the module script tag is emitted only for local/sysopen non-frame pages; preview requests use `AbortController` (execute is not aborted so completion toasts still fire).
- **Review (lite + performance):** fixed the Important pending/rejected worktree drop finding plus Minor unparseable-200 handling, drag-path hint/meta caching, script-tag gating and preview abort. Unfixed Minor: no dedicated DnD-wiring/menu-gating browser test beyond `TestRailScript`/`TestRailRowMenuSquadPromotionScript` and the TS model tests.
- **Verification:** `node frontend/build.mjs --install` ok (0 warnings); `npm run --prefix frontend verify` ok on the merged tree (3945 tests, 3942 pass, 0 fail, 3 skipped), including the `rail-session-migrate-model`/`rail-session-migrate` drop-detection, refusal, modal-state and stale-response tests; `frontendcontract` ok; `generate-package-assets --check` pass; Go markup/script tests (`rail_migrate_markup_test.go`, `TestRailScript`) pass inside the merged-tree `internal/wsdashboard/...` `-race` run. No approved visual reference is linked, so no side-by-side capture was required; a live browser check of drag hit-testing and the modal was not run.


## Resolution (2026-12-15)

Session rail cross-workspace/worktree Move and Clone landed: backend migration engine with durable retirement tombstones, mailbox redirect, ambient identity notice, and the rail DnD/menu/modal UI.
