---
title: "워크트리 분대장(브랜치 관리) 세션 공식화 · 즐겨찾기 별표 정리 · 실시간 컨텍스트 주입"
related:
  261212-feat-session-index-hot-archive-buckets-and-lazy-load: Coordinate active eligibility, shadow layout, and rail pagination before implementation
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: c4f3f492151fe167
sage-review-completeness-reviewed: c4f3f492151fe167
completed: 2026-12-13
---
# Worktree Squad Leader and Favorite-Star Deprecation (Track A)

## Background

Formalize the top active lead in each worktree as its Squad Leader (Branch
Manager). Today rail ordering and favorite stars express presentation
preference, not a branch-coordination role. The new primitive must agree across
the rail, row-menu promotion, lifecycle inheritance, and model context. Removing
the unused multi-session favorites UI eliminates the starred/unstarred movement
barrier.

This is standalone foundational Track A, preceding a separate `/lead-hotfix`
ticket. It delivers role clarity and a reusable per-worktree ambient projection;
it does not implement hotfix commands, hotfix state, or server merge refusal.
Only this ticket document is being authored now; implementation remains backlog.

## Decisions

All owner policy choices below are settled. Rejected alternatives are retained
so implementation and review do not reopen them.

1. **(3730)=a — Per-worktree slot 0.** Each worktree group's topmost active,
   top-level ordinary lead is its Squad Leader. Child subagents, companion and
   support/utility sessions, and closed/ended sessions are ineligible. Hidden or
   archived rows cannot hold the role. Active includes an eligible idle/parked
   lead; running a model turn is not required. The selection is per worktree,
   never merely per repository or workspace. New ordinary sessions append at the
   tail and must not displace the existing leader. Dragging an eligible session
   to the top of its worktree group or invoking the localized row-menu shortcut
   moves it to slot 0 and immediately changes the role. Closing, hiding, or
   archiving the leader passes the role to the next eligible session; no eligible
   session means no leader. Preserve the related archive ticket's unconditional
   protection against archiving active sessions; inheritance is not an archive
   bypass. Election applies to every worktree (Decision 7).
   **Rejected:** (3730)=b, one repository-wide leader across worktrees.
2. **Owner directive — Favorite-star deprecation, patch-compatible only.** Remove
   the favorite toggle, multi-star pin badges, and starred/unstarred drag boundary
   in both client and server behavior. Any eligible active top-level session can
   move to/from slot 0 within its worktree. Preserve unrelated child, group,
   workspace, lifecycle, authorization, and request validation constraints.
   Legacy stored `stars` and legacy operations require a source-backed compatible
   treatment, not blind deletion. Target T0; T1 or T2 is permitted only with
   directional evidence meeting those definitions. No T3 schema, protocol,
   connection, or API boundary and no data corruption. **Rejected:** retaining
   the favorite partition as a prerequisite to promotion; removing old-call
   compatibility or raising a schema version to evade downgrade analysis.
3. **(3731)=a — Epoch delivery plus immediate changes.** For top-level ordinary
   leads in the same worktree, deliver one self-contained block element
   `<ws:squad ...>...</ws:squad>` (not a self-closing attribute tag) inside
   model-only `<ws-ambient>`. Attributes carry worktree identity, `role="leader"`
   or `role="member"` as the self representation, the leader mailbox address
   and label (member), and on change `event="changed"` with optional
   `previous-leader`. Body text is the role guidance of Decision 6. The block
   is the extensible hook for future per-worktree state: a follow-up (for
   example `/lead-hotfix`) can statelessly re-trigger `<ws:squad>` with
   additional optional attributes or addendum lines (such as hotfix
   active/ended when the root HEAD enters or leaves a hotfix branch) without
   this ticket implementing that state or breaking T0 compatibility. Do not
   project this role into child subagents or companion/support utility
   sessions.

   **Cadence:** emit once on session start and once after each
   compaction restore, then suppress unchanged data on subsequent turns in that
   compaction cycle. Additionally inject whenever the leader changes, including
   disappearance. An accepted live change counts as delivered in that epoch;
   do not repeat it unchanged on the next turn. Compaction resets delivery even
   when identity is unchanged. Running eligible leads whose harness supports
   non-replacing live steering receive the change immediately. Idle/parked leads
   receive the delta automatically on their next user turn, mailbox wake, or
   compaction restore. Never wake idle sessions solely for a leader change.
   Unsupported or failed live steering retains the delta for the next normal
   admission; only accepted input advances delivered state. Use the existing
   ambient epoch/delta and companion live-steer precedents. Per Decision 9 this
   cadence is a target, not an exactly-once guarantee: an occasional duplicate
   is harmless. **Rejected:**
   (3731)=b, waking idle sessions immediately; repeating unchanged identity every
   turn; treating a rejected steer as successful delivery.
4. **(3732)=a — Independent Track A.** `/lead-hotfix` is a follow-up consumer of
   this primitive. **Rejected:** (3732)=b, bundling its flow into this ticket.
5. **(3733)=a — Always-visible understated role badge.** Display a quiet Squad
   Leader badge on the topmost eligible active lead of every worktree,
   including groups with only one eligible session. A localized tooltip
   explains that it is the worktree's branch-management lead and that
   drag-to-top or the row menu changes it. Shortcut text: Korean
   `분대장으로 올리기`, English `Promote to Squad Leader`; translate all
   supported locales. **Rejected:** (3733)=b, suppressing the badge for a
   single-session worktree.
6. **(3734)=a as amended by (3736)=ok and (3738)=a — Role guidance inside the
   injected block.** The shipped role definition lives only in the
   `<ws:squad>` body, tailored to the recipient's role; the static lead
   workflow manual gets no conditional squad section. Guidance is informational
   and non-blocking, with no hard server merge refusal. Prose is
   downstream-first and host-neutral, with zero references to this
   repository's names, tickets, paths, or local policies. One template with
   two bodies; change events reuse the role body with a prepended notice.
   Locked owner wording (placeholders in `<...>`; `{{.McpNamespace}}` is the
   template variable, see (3739)):
   - Change notice, prepended to either body when `event="changed"` (omit the
     parenthetical when there is no previous leader): ``Squad Leader changed
     (previous: `<prev-label>` / `id:<prev-id>`).``
   - `role="leader"` body: ``You are the Squad Leader for this worktree (top
     active lead session).`` then ``You own worktree-wide actions (root
     branch/hotfix changes, shared coordination). Coordinate with peer leads in
     this worktree via {{.McpNamespace}}/mailbox.send
     ({{.McpNamespace}}/mailbox.workspace_peers) when multiple leads are active;
     leadership transfers automatically to the next top active lead if you close
     or hide.``
   - `role="member"` (attributes `leader="id:<leader-reply-id>"`, optional
     `leader-label="<leader-label>"`, `worktree="<worktree-id>"`) body:
     ``Squad Leader for this worktree: `<leader-label>` (`id:<leader-reply-id>`).``
     then ``Leave worktree-wide actions (root branch/hotfix switching, shared
     repo coordination) to the Squad Leader; coordinate or request them as a
     peer lead via {{.McpNamespace}}/mailbox.send(to: "id:<leader-reply-id>"),
     or work in your own pooled worktree ({{.McpNamespace}}/worktree.acquire).``

   **Rejected:** (3734)=b, deferring all role guidance to `/lead-hotfix`; a
   static conditional section in the lead workflow manual; duplicating
   leader/member prose for change events.
7. **(3738)=a — Every worktree, independent of Parallel Worktree Mode.**
   Election, the role badge, the row-menu promotion shortcut and `<ws:squad>`
   delivery apply to every worktree, whether the per-worktree Parallel Worktree
   Mode toggle is on or off; multiple leads sharing a serial root worktree are a
   primary case. The toggle neither creates nor clears leadership and is not a
   delivery trigger. **Rejected:** gating the role on Parallel Worktree Mode;
   an `event="ended"` deactivation notice.
8. **(3739) — Namespace-rendered tool references.** Tool references in the
   locked `<ws:squad>` wording (`mailbox.send`, `mailbox.workspace_peers`,
   `worktree.acquire`) render through the MCP namespace variable
   `{{.McpNamespace}}`, so the default namespace yields `ws/...` and other
   namespaces substitute their prefix. Citation:
   `agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md:27`
   writes `{{.McpNamespace}}/mailbox.send`, rendered as `ws/mailbox.send` in
   `internal/mcp/testdata/harness-wording/claude-workflow-manual.golden:20`;
   `ai-docs/manuals/shipped-surface-boundary.md` requires emitted strings to
   hold in downstream projects. **Rejected:** a hardcoded `ws/` prefix, which
   names a nonexistent tool under a custom namespace.
9. **(3742)=ok — Single stateless renderer.** One stateless function (for
   example `GetCurrentSquadMsg(changing)`) is the sole source of the
   `<ws:squad>` block. It reads the current live worktree projection (leader
   identity plus any future per-worktree state such as a hotfix branch) and
   renders the exact block for the recipient. Triggers are only the natural
   events: session start or compaction restore, and Squad Leader change (later,
   hotfix branch entry/exit from the follow-up). Correctness and simplicity win
   over dedup: an occasional duplicate injection is harmless, so add no
   multi-flag dedup, generation counter or receipt-correlation state machine;
   the latest injection always reflects exact current state. **Rejected:**
   complex delivery state to guarantee exactly-once injection.

## Verified Source Surface

Evidence is from this checkout at `0bb960cc97`; line numbers are observation
anchors, not mandated edit locations. Paths below are repository-relative.
Re-find symbols before implementation rather than assuming offsets stay fixed.

| Surface | Verified evidence and implication |
|---|---|
| `agents-plugin-tool/internal/wsdashboard/rail_layout.go:106-122,177-217` | Document and workspace objects retain unknown raw JSON fields; workspace explicitly consumes and writes `order`, `children`, and `stars`. Known legacy fields are not protected by unknown-field retention. |
| `agents-plugin-tool/internal/wsdashboard/rail_layout.go:386-467` | SQLite snapshot conversion and scoped patch construction preserve document extras and workspace bodies. Audit both file and SQLite paths. |
| `agents-plugin-tool/internal/wsdashboard/rail_layout.go:648-682,795-844` | Rail facts have workspace/group membership, child linkage, rank, and per-group sequences. This is the ordering evidence, not a standalone persisted leader flag. |
| `agents-plugin-tool/internal/wsdashboard/rail_layout.go:954-994,1088-1104` | Server move rejects crossing the star partition; legacy star operations mutate the stored list. Removing only client checks cannot deliver free promotion. |
| `agents-plugin-tool/internal/wsdashboard/rail_layout.go:1155-1203,1208-1220,1365-1396` | Legacy import/prune manipulate order/stars; ordinary unlisted live rows append at tail. Final live sorting currently prioritizes stars before rank, while ended rows also expose legacy stars. |
| `agents-plugin-tool/internal/wsdashboard/rail_layout_route.go:10-38,74-125` | POST `/rail/layout` documents legacy star/import operations, same-origin validation, lifecycle reread retry, generation reply, and broker wake on changed layout. Promotion and notification must agree with committed server state. |
| `agents-plugin-tool/internal/wsmeta/store.go:431-441`; `internal/wsmeta/live.go:148-220` under the same package root | Type 2 mutable layout uses SQLite document extras and complete workspace JSON bodies. UpdateRailLayout validates objects and writes changed rows atomically; an empty patch writes nothing. |
| `agents-plugin-tool/internal/wsdashboard/session_address.go:5-39` | Loaded registration/label/rail evidence supplies identity without filesystem discovery. |
| `agents-plugin-tool/internal/wsdashboard/session_peers.go:50-207` | Loaded index, runner lineage, companion roles and cached snapshots distinguish peers. Repository/workspace scope spans worktrees; leader election must use the actual worktree group. Avoid its documented cold railBaseView/children paths. |
| `agents-plugin-tool/internal/wsagent/ambient.go:12-81` | Model-only wrapping and cached ambient refresh exist. |
| `agents-plugin-tool/internal/wsagent/ambient_epoch.go:5-142` | Pending versus accepted input, steer receipts, epoch reset and revocation exist. Boolean deltas alone cannot encode changing leader identity. |
| `agents-plugin-tool/internal/wsagent/session_address.go:12-47` | Escaped identity and unchanged suppression exist; this path intentionally does not live-interrupt, so cannot alone deliver leader changes. |
| `agents-plugin-tool/internal/wsagent/companion_live.go:12-54,67-170,188-285` | Memory-only notifier, epoch baseline, accepted settlement and guarded non-replacing live steer are precedents. Current recipients are companion-work Brains, not ordinary leads. |
| `agents-plugin-tool/internal/wsagent/runner_conversation.go:16-85`; `runner_conv_input.go:199-248,375,889` | Shutdown stops notifier; queued steer tracking and accepted/refused turn settlement are integration points. |
| `agents-plugin-tool/internal/wsagent/compaction.go` | No direct compactionAmbient/companionLive symbol match; epoch handling is integrated elsewhere. Verify every restore path rather than presuming a hook here. |
| `agents-plugin-tool/internal/wsdashboard/assets/rail.js:150-207,224-256,282-326,451-530,595-623` | Legacy import, star reading, drop refusal, restored-row placement and first-unstarred positioning all encode favorites. |
| `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail.js:763-778`; `dashboard-rail-row-menu.js:141-148`; `dashboard-rail.css:12-13,294-312` | Optimistic star toggle, menu favorite and pin badge styling require replacement. Unrelated pinned-column behavior is separate. |
| `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl` | Shared rail rendering integration requires tracing included row templates and every Starred/data-star consumer before implementation. |
| `agents-plugin-tool/frontend/src/rail-folder-drop.ts`, `rail-folder-drop.test.ts`, `ext-chat/rail.ts` | Rail-related TS exists, but no full session-rail TS replacement. Do not migrate classic fragments incidentally. |
| `agents-plugin-tool/internal/wsi18n/tables/en.json:3057,3065-3067,3087,7596` | Favorite labels/refusals exist. Exactly 11 tables: de, en, es, fr, it, ja, ko, pt-BR, ru, zh-Hans, zh-Hant. |
| `agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md:1-40` | Canonical manual has namespace variables (`{{.McpNamespace}}`, line 27), includes, session invariant and language boundary. Per Decision 6 it gains no squad section; its namespace rendering is the precedent for tool references in the emitted block. |
| `ai-docs/manuals/wsflow-mirroring.md`; `agents-plugin-tool/internal/wsrsrc/wsrsrc_test.go:885-910` | Edit canonical resources directly; retired two-tree mirrors must not return. Resource manifest and embedded package checks remain only if a canonical resource changes. |
| agents-plugin-tool/internal/wsstate/parallel_worktree.go; agents-plugin-tool/internal/wsdashboard/railworktreeparallel.go#L11-L58 | Parallel Worktree Mode is per-worktree worktree.json metadata parallel_worktree_mode, not config-registry, SQLite, rail-layout or session-registration state. Setter read-modify-writes unknown JSON fields, atomically writes, then updates RAM; false deletes the key. POST /api/worktree/parallel-mode accepts path/enabled, validates a displayed Git worktree, refreshes agent ambient and wakes railListRepoKey SSE. |
| agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl:589; assets/dashboard-rail.js:730; pageview_rail_build.go:331 | Template rpwt branch-fork button reads ParallelWorktreeMode, data-path and aria-pressed; JS posts toggle state; rail builder reads wsstate manager for each worktree. |
| agents-plugin-tool/internal/wsagent/ambient.go#L62-L81; agents-plugin-tool/internal/wsstate/parallel_worktree.go | refreshAmbient caches parallelWorktree on the conversation. Manager caches values and exact top-level path aliases in process RAM; cache misses resolve/read metadata. These global maps have invalidation but no entry/byte cap in this file: warm RAM availability is proven, bounded capacity is not. Fresh reader revalidates cross-process metadata; ordinary cached hot reader is not a disk watcher. Current additive JSON setter preserves unknown fields; this feature must still prove old-writer/new-reopen compatibility, not infer it from the setter comment. |

### Populated integration facts (2026-12-12)

- First upgrade: rail_layout.go#L795-L844 ranks stored order; #L1365-L1396 sorts stars before rank. Stored A,B with stars B displays B,A today; ignoring stars yields A,B. No first-upgrade migration exists. layoutMove (#L954-L994) refuses cross-star moves; layoutStar (#L1088-L1104) settles placement and rewrites stars; import (#L1158-L1180) seeds only empty layouts; prune (#L1187-L1204) removes absent IDs. Both storage paths prune on loaded-index writes (#L571-L627). Known order/stars are decoded and rewritten (#L177-L217), so extras do not recover them.
- Eligibility: agents-plugin-tool/internal/wsdashboard/session_peers.go#L79-L103 combines registration Agent/ParentReplyID, runner Lead/Parent/CompanionRole and mini exclusion. Non-hosted/attached registrations need not have runner records; Hosted alone cannot classify ordinary leads. companion_live_context.go#L72-L96 accepts listed non-agent parentless registrations without a Hosted requirement, excluding hidden/ended by lifecycle. Its snapshot excludes mini/card-bound sessions (#L104-L128). This is not a complete utility classifier. pageview_rail_row.go#L470-L479 keeps asleep/stopped rows in normal order; excluding every Stopped row would exclude eligible parked leads.
- Worktree identity: session_peers.go#L164-L225 uses GitCommonDir, cached fallback and longest-prefix loaded worktree entries, then plain-folder/project fallback. It returns repository scope, not canonical worktree identity. rail_layout.go#L663-L685 groups by workspace and actual worktree path. Unknown evidence must remain distinguishable; rail.go#L107-L138 can read snapshots/rings and is unsuitable for hot admission.
- Wire: agents-plugin-tool/internal/wsagent/session_address.go#L12-L47 supplies escaped self-closing XML identity; ambient.go#L12-L81 supplies model-only wrapping/cache. ambient_epoch.go#L88-L142 represents boolean activation/revocation, not arbitrary leader identity. Wire, absence and extension are settled under Settled technical contracts.
- Capability matrix: Claude exposes non-replacing steer (claude_process.go#L37-L51); Pi does likewise (pirpc_process.go#L299-L313); Codex does likewise (codex.go#L277-L289), with lead turn/steer waiting for a control response scoped by expectedTurnId (#L758-L788). ACP/agy sets replacesTurn and confirmSteer (acp_process.go#L61-L65; agy.go#L19-L24), failing the non-replacing guard. Werk exposes steer (werk_loop.go#L611-L620) but registers ProcessDurable (werk.go:69), failing the durable guard. companion_live.go#L220-L259 also requires a running steerable unreleased conversation; arbitrary attached CLI sessions are not promised runner delivery.
- Receipt/compaction/shutdown: ambient_epoch.go#L16-L85 queues, drops and accepts steer IDs; children.go#L685-L742 requeues refusal and advances ambient on steerTaken. Companion live instead advances immediately on successful Steer return (companion_live.go#L245-L259); it is not a general late-receipt solution. Baseline compares compaction count and resets RAM (#L166-L213); reset callers include runner_process.go:105 and runner_acp_recovery.go:115. No direct compactionAmbient/companionLive match exists in compaction.go. runner_conversation.go#L23-L43 stops notifier before closing; companion_live.go#L119-L132 allows an already-running round to finish but forbids rearming.
- Template/commands: agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl:626 defines rrow directly with Starred, data-star, data-star-was and hstar. frontend/package.json defines verify. internal/wsrsrc/wsrsrc_test.go#L895-L910 documents WSRSRC_REGEN=1 / TestGenerateRealManifest; manifest_shipped_test.go#L48-L52 separately gates TestRegenerateShippedManifest with WS_REGEN_MANIFEST=1. Exactly 11 locale JSON tables were counted.

### Parallel archive contract found in Git

Exact-stem query returns not found locally, but Git resolves
dc362db5d2:ai-docs/tickets/todo/261212-feat-session-index-hot-archive-buckets-and-lazy-load.md
(status todo at that revision, unmerged here). Its Decisions and Phases require:

- Independent durable SQLite cold-layout shadow retains stars, relative order and scope/parent context before IDs leave old-visible membership; it survives old workspace replacement/pruning and derived-index removal. Reopen restores cold entries while preserving valid hot edits. Explicit new unstar/reorder/delete updates recovery authority to prevent resurrection (pending 261212-feat-session-index-hot-archive-buckets-and-lazy-load).
- Load More reads newest sibling date buckets in place without wake/unarchive; direct cold-ID reads need no prior pagination. Preserve grouping, order/stars and loaded history across SSE; stale/malformed cursors and concurrent moves cannot duplicate or omit history. Exact route/cursor/payload/DOM contracts are not chosen (pending 261212-feat-session-index-hot-archive-buckets-and-lazy-load).
- Hard pins override the approximately 500 target: live/active/running sessions, protected parked trees, active companion/support, asks/acks, unread mail, exec/cron and HostPID. Parking alone does not prove archive eligibility; only specified dormant tier-3/4 exceptions permit it. Writes/wakes promote to hot storage first (pending 261212-feat-session-index-hot-archive-buckets-and-lazy-load).
- Archive targets T2 and requires executable new/old/new recovery proof; this ticket targets T0. Shared stars/order authority and landing order need reconciliation without silently changing either Decisions section.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/, agents-plugin-wsflow/skills/, agents-plugin-tool/internal/wsdoc/conventions/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

### Matching Implementation Conventions

Read the matching manuals again before implementation against actual touched paths.

| AGENTS.md path coverage | Required manual |
|---|---|
| `agents-plugin-wsflow/`, `agents-plugin-tool/` | `ai-docs/manuals/shipped-surface-boundary.md` |
| `agents-plugin-wsflow/rsrc/`, `agents-plugin-wsflow/skills/`, `agents-plugin-tool/internal/wsdoc/conventions/` | `ai-docs/manuals/skill-authoring.md` |
| `agents-plugin-wsflow/` | `ai-docs/manuals/wsflow-mirroring.md` |
| `agents-plugin-tool/internal/` | `ai-docs/manuals/release-compatibility.md` |
| `agents-plugin-tool/` | `ai-docs/manuals/performance.md`, `ai-docs/manuals/testing.md` |
| `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/` | `ai-docs/manuals/dashboard-style.md` |
| `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/generated/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go` | `ai-docs/manuals/frontend-typescript.md` |
| `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/` | `ai-docs/manuals/live-ui-workflow.md` |

If integration touches `internal/mcp/`, also read `ai-docs/manuals/ws-mcp.md`.
No configuration-setting addition is required by this feature.

- One authoritative projection must serve UI and ambient. Selection cannot
  depend on currently loaded historical pages or only running conversations.
- Keep hot identity/delivery in bounded RAM; no filesystem scans, Git spawns,
  cold history hydration or per-turn SQLite reads. Layout is Type 2 mutable
  state in existing SQLite; unchanged values write nothing. Measure file
  operations per promotion, notification and unchanged turn before/after.
- Map every caller, alias, existence check, template reader and test before
  changing shared/exported contracts. Freeze FE/BE route, row-data and event
  contracts before splitting implementation worktrees. The `<ws:squad>` wire
  shape is settled below; exact dashboard route/row-data/event shapes beyond
  the reused `move` op remain implementation design.
- Use the dedicated FE live-source workflow for existing surfaces. Build before
  swap; swap requires the manual's explicit approval. New independent pure
  logic is strict TypeScript; classic fragments and VM tests stay classic.
- Use quiet tonal tokens and accessible tooltips/menu focus. Preserve light/dark
  contrast and narrow-rail readability. All 11 locale tables need consistent
  keys/placeholders. Remove obsolete keys only after checking all consumers.
- Tests need isolated setup and event/receipt synchronization, not sleeps.
  Node-spawning Go tests require `browser`. Native dogfood must use
  Werkschaft-Dev, never overwrite the installed application.

### Directional compatibility acceptance

Target T0; T1/T2 require evidence and T3 is forbidden. Name the exact old fixture
revision and new implementation revision in Results, citing readers, writers and
recovery. Unknown-field preservation alone cannot establish compatibility.

| Scenario | Required downgrade/upgrade behavior |
|---|---|
| Old layout to new | Read order, children, stars and extras without session loss. Effective order equals the old star-first display (`rail_layout.go:1365-1396`) via the legacy stars fold below; first upgrade writes nothing and moves no leader. |
| New writer to old | Keep schema readable and legacy calls usable. Old binary consumes and writes known stars/order (`177-217`, `1088-1104`, `1155-1203`); it retains additive extras through read-modify-write. Old favorite display/partition may return during downgrade but does not convey leader authority. |
| Old writer back to new | Reopen after old move, star/unstar, import, prune and workspace updates. The fold makes the new effective order equal the old display, so the leader is the first eligible row of what the old binary showed. Unrelated preserved extras are not relied on. |
| File and SQLite | Test document extras and complete workspace bodies through actual store paths (`wsmeta/live.go:148-220`, `rail_layout.go:386-467`), including children, other worktrees and dormant/shadow rows. No schema refusal or destructive reset. |
| Old/new clients | Existing move/star/unstar/import requests remain compatible. Promotion is the existing `move` op (no new op or argument); an old server's `layoutStars` refusal surfaces as an ordinary refused move with rollback. No removed calls, required new argument or hello bump disguised as refresh. |
| Shadow layout and pagination | Follow the archive landing contract below. Selection reads hot membership only and is independent of historical page loading; run actual shadow/pagination mixed-version tests only if the archive feature has landed. |
| Ambient and manual | Optional additive context needs no old harness schema change. Future per-worktree state attaches without version gating. Sessions without the new context remain usable. |

### Settled technical contracts

Settled during Dual Sage review from the populated facts; symbol anchors are
observations to re-find, not edit targets.

#### Legacy stars fold (T0)

Effective top-level order for every group is the old display order: a stable
sort of `layoutScope.seq(group)` with `starOn` rows first, then by rank and
pos, exactly orderRows' key. Election, badge and promotion use only this order.
Any new-binary op that stores a group's order (`move`, promotion, `detach`,
`attach`, and `settle` within them) first folds that group: (1)
`place(effectiveSeq(group))`; (2) remove every ID in `f.groups[group]` (live,
ended, nested) from that workspace's `Stars`; (3) apply the op. Remove the
`layoutStars` cross-partition refusal. Legacy `star`/`unstar` ops (stale tabs
only; the new UI never sends them) keep layoutStar behavior and take effect
through the star-first effective order. `import` is unchanged. Results:
old→new keeps display and leader; new→old folded groups carry no stars, so the
old display equals the new order; old writer→new reopen yields the same
star-first order on both binaries. Every reachable document is one the old
binary can produce itself (unstar plus move), so the tier is T0. Downgrade
residual: favorite marks of groups reordered on the new binary are gone
(deprecated presentation only; order preserved). **Rejected:** a separate
additive recovery record or independent shadow for stars/order, which adds a
competing authority without improving the T0 result.

#### Archive landing contract (no blocked-by)

Keep the archive ticket as `related:` only; each ticket is coherent alone and
archived rows are ineligible either way.

1. A fold counts as an explicit new-version reorder plus unstar for the archive
   ticket's recovery authority. If archive has landed, the fold clears shadowed
   stars for that group's cold members and rewrites their shadowed relative
   order to the folded order in the same layout commit. If archive lands
   second, its shadow writer must do this for any folded group, and its restore
   must never re-add an ID to `Stars` that a fold removed.
2. "Active" in Decision 1's archive-protection clause means the archive
   ticket's hard-pin set, not Decision 1's eligibility set. This ticket adds no
   archive pin for the Squad Leader; a dormant-tier archival of the leader is a
   lifecycle transition that passes the role.
3. Election reads only hot membership, so cold pagination (Load More) can never
   change the leader.
4. Phase 1 shadow/pagination tests run only if archive has landed at
   implementation time; otherwise record "archive not landed" as omitted
   evidence and hand the reciprocal requirement in item 1 to the archive
   ticket. Neither ticket implements the other's storage, routes or cursors.

#### Eligibility and worktree identity

One shared RAM-only predicate serves rail and ambient. A session can hold or
receive the role iff all hold:

- (a) it is in `index.Sessions()`, not `Unlisted`, not `isMiniSession`, not
  card-bound, and named by no in-memory support mapping (verify whether tracker
  support sessions register Unlisted);
- (b) it is not a spawned child: `!reg.Agent && reg.ParentReplyID == ""`, and a
  runner record, if present, has `Lead && Parent == nil && CompanionRole == ""`
  (session_peers.go:85-93; session_visibility.go:58-74);
- (c) `DeriveSessionLifecycle(...)` is active_on, asleep or stopped, so
  harness-asleep, stopped and runner-parked leads qualify while hidden/archived
  and pending_deletion do not. A non-hosted attached CLI lead qualifies while
  `Registration.Live(now)`; heartbeat expiry is treated like a close;
- (d) it is top-level in the rail layout (`!layoutScope.child(id)`); an orphan
  of an ended layout parent counts as top-level, a session nested under a live
  layout parent does not until dragged out;
- (e) its worktree identity is resolved: the lister has read the repository and
  the session maps by longest prefix to a listed entry, or it is a plain
  non-repo folder group. A fallback group (no list read yet, or worktree not
  yet listed) is unresolved: no election, no `<ws:squad>`, no badge and no
  `changed` event until a later list read resolves it. Never elect at
  repository scope.

The projection keeps its own wanted-repository set alive in the lister
(railworktrees.go:291-330 otherwise reads only while a page watches) and can
request a coalesced list read without an open page, reusing `directoryChanged`;
never spawn Git on admission. Extract the membership and grouping step of
`railBaseView` into a pure RAM function shared by rail render and projection
(railBaseView itself reads snapshots and rings). Non-hosted attached leads
hold the role and receive mail but have no runner `<ws-ambient>` channel, so
they get no block. Heartbeat expiry raises no event: store the earliest
non-hosted liveness deadline and recompute when a read passes it; no new timer.

#### Wire and delivery state

Inside `<ws-ambient>`, after the session-address and parallel-worktree lines:
`<ws:squad worktree="W" role="leader">...</ws:squad>` or
`<ws:squad worktree="W" role="member" leader="id:L" leader-label="LL">...</ws:squad>`,
plus `event="changed"` and optional `previous-leader="id:P"` on a change. `W`
is `filepath.Base` of the canonical worktree path (session-address `dir`
convention); the internal identity key is the canonical path key, never
rendered. Attributes use SessionAddress escaping; body labels are XML-escaped
and neutralized so they cannot close `</ws:squad>` or `</ws-ambient>`
(companion_live.go:383 precedent). Body per Decisions 6 and 8.

The Decision 9 renderer is a pure function of (projection value, recipient,
changing). Per-conversation state is a single delivered digest: a canonical
serialization of worktree key, role, leader id, leader label and every optional
extension attribute or addendum line, excluding `event`/`previous-leader`.
Render nothing when the current digest equals the delivered one. Set the digest
when the block is handed to accepted input, at the same settle point the
session-address delta uses; on refusal or error leave it unchanged so the next
admission re-renders. On confirm-steer and durable-steer queues (the AmbientID
paths), discard the pending squad digest without committing it; only
`compactionAmbientSettled(true)` and a successful non-confirm `Steer` commit
it. Those harnesses may therefore get one harmless duplicate on the next
admission (Decision 9). Add no squad-specific steer-ID map, generation counter
or receipt correlation; a late or lost receipt can at worst cause one harmless
duplicate. Epoch reset (compaction restore, conv creation, process start, ACP
recovery: the existing reset points) clears the digest. `event="changed"` is
added only when a delivered digest exists for the same worktree key and the
leader id differs; label- or extension-only changes re-render without `event`;
the first block of an epoch is plain.

Absence: the receiving set equals the eligible set, so every recipient sees a
leader (at least itself). An ineligible or unresolved session renders nothing
and keeps its digest; that silence is the only no-leader representation, with
no revocation block (consistent with Decision 7's rejected `ended` notice).
Decision 3's "including disappearance" is met by the `changed` block the
remaining eligible leads receive when the leader leaves; with no eligible
session left, no recipient exists.
**Rejected:** a withdrawal block with an empty leader, which would add
unlocked prose. Extension hook: a follow-up adds optional attributes or
addendum lines to the projection value; being part of the digest, a change
re-triggers delivery with no epoch-code change and no version gate.

#### Notification ownership and harness capability

The daemon owns the projection: an atomic snapshot pointer, bounded to one
entry per hot eligible session, rebuilt lazily on a dirty flag set by
`Daemon.sessionChanged`, a committed layout apply (`railLayoutAnswer.Changed
&& err == nil`; failed writes never notify), visibility changes (verify they
reach sessionChanged) and lister `directoryChanged`. Each trigger calls a
non-blocking hook installed like `SetCompanionLiveChanged`. The rail badge
reads the same snapshot and never computes on its own. Parallel Worktree Mode
toggles and `RefreshAmbient` are not triggers.

The runner owns delivery: a notifier instance with the companion notifier's
debounce, single-round and stop semantics (companion_live.go:54-155) fans out
only to resident `r.convs` with `rec.Lead && CompanionRole == ""`. It never
calls `conv()` or unparks, so idle and runner-parked leads are never woken.
Live push proceeds only if `steersMail()` (not idle, compacting, hidden or
replaying), not `released()`, not `durableProcess`, `ctl.steer != nil` and
`!ctl.replacesTurn`; render via the Decision 9 renderer and skip an empty
result. `Steer` returning nil counts as accepted input; an error keeps the
delta for next admission.

| Harness | Live push | Otherwise |
|---|---|---|
| Claude, Pi | yes | next admission after failure |
| Codex | yes; the control response is acceptance, a turn-id mismatch is a failure | next admission |
| ACP/agy | no (replacesTurn) | next admission |
| Werk | no (durable journal) | next admission or a mail steer's durable receipt |
| Non-hosted attached CLI | none (no runner channel) | none; role visible on rail and via mail |

Compaction: no live push while compacting; the first admission after restore
renders plainly. Shutdown: stop the squad notifier beside `stopCompanionLive`
in runner_conversation.go; a running round finishes without rearming; clear
the daemon hook on close.

## Prior Decisions

- 10b98f166c (2026-12-10, commit): "Reuse accepted-send and durable-steer epoch tracking so leads and workers retry rejected delivery, suppress unchanged identity, and re-emit after compaction or metadata changes." — bearing: supports
- b7e28f0735 (2026-12-01, commit): "Use loop-owned RAM maps for structural ambient delivery rather than repeating the parallel-worktree rule or polling config on each turn." — bearing: constrains
- a86129a28d (2026-12-01, commit): "Compatibility: T0 transparent — only additive optional omitempty JSON fields" — bearing: constrains
- 261113-feat-ws-dashboard-session-rail-tree (2026-11-14, Result): "A star click posts `star` or `unstar`." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wsagent, wsdashboard, wsmeta, wsi18n and canonical manual |
| scope.surface | cross-module | shared daemon and runner role projection |
| scope.new_public_symbol | unknown | exported projection and notification symbol names unset |
| scope.new_type_contract | yes | Phase 3 requires leader identity, absence and extensible worktree state |
| scope.test_surface | existing | rail_layout_test.go, railscript_test.go, companion_live_test.go, ambient_test.go |
| complexity.reuse_points | confirmed | railFactsOf, layoutScope, controlsFor and compactionAmbientState |
| complexity.side_effect_risk | high | layout and lifecycle changes drive cross-session delivery |
| risk.correctness | high | old-writer recovery and upgrade order can change leadership |
| risk.fit | moderate | attached and parked leads require identity without cold discovery |
| risk.test | high | mixed-version persistence and receipt/epoch race coverage |
| risk.security_or_contract | high | legacy calls and untrusted model-only identity cross session boundaries |

## Phases

### Phase 1: Compatible ordering and authoritative role projection

Establish per-worktree eligibility and selection for every worktree,
independent of Parallel Worktree Mode (Decision 7); remove effective favorite
partitioning while retaining the compatible legacy behavior settled above.
Promotion moves an eligible row to slot 0. Creation appends at tail. Closing,
hiding and archive transitions inherit from committed state without bypassing
active archive rejection. This landed projection is the input to later phases.

Acceptance and verification:

- Independently runnable tests cover two worktrees in one repo, root worktree,
  multiple repos, one/zero eligible sessions, idle/parked sessions, all child,
  utility and ended exclusions, creation, promotion/drag equivalence, lifecycle
  inheritance, no-op mutation and restart stability; a serial (Parallel
  Worktree Mode off) root worktree shared by several leads elects a leader, and
  toggling the mode leaves the projection unchanged. Eligibility fixtures cover
  each predicate clause: attached leads without runners, conflicting lineage,
  each utility class, parked/restored sessions, layout-nested sessions, and an
  unresolved worktree that resolves after a list read with no page open.
- Mixed-version fixtures cover every directional row above through file and
  SQLite paths, asserting exact retained fields, effective order and recovered
  leader. Fold fixtures: order[A,B]+stars[B] shows B,A and elects B on first
  upgrade with zero writes; promoting A stores order[A,B], stars[] for that
  group only; the old binary reads A,B; the old binary then stars B and new
  reopen elects B. Include failed writes: no uncommitted leadership
  notification. Record the actual tier per path with source evidence.
- Election ignores loaded historical pages. If the archive feature has landed,
  test the archive landing contract (fold clears shadowed stars, restore never
  re-adds folded stars, hard-pinned sessions stay unarchivable); otherwise
  record "archive not landed" as omitted evidence.
- On w5090 iterate narrow tests, then build/test touched `wsmeta` and
  `wsdashboard` once with `-count=1`, plus tooling-wide compile/typecheck.

### Result (7818ca48c9) - 2026-12-13

Commits `84f436666a`, `75844bf69b`, `7818ca48c9` on `impl/develop/email-whiny-doozy` (base `a2e4eba9d7`).

**Landed:**
- **Projection spine (`84f436666a`):** `SquadView`/`SquadAttr`, `Daemon.SquadFor(replyID)` (RAM-only snapshot read), `Daemon.SetSquadChanged(fn)` (non-blocking, schedule-only hook), and `RailRow.SquadLeader`/`SquadEligible` (`wsdashboard/squad.go`, `pageview_rail_row.go`, `daemon.go`).
- **Election and eligibility (`75844bf69b`, `7818ca48c9`):** each worktree's leader is the topmost eligible row in effective rail order (star descending, rank, pos), using clauses a–e (index membership, not Unlisted/mini/card-bound/support; not Agent and no parent; runner Lead with no Parent or CompanionRole; active_on/asleep/stopped, or Live(now) for non-hosted; top-level in layout; resolved worktree identity). Parallel Worktree Mode is never read. Election takes the min key over eligible candidates with indexed order ranks, so retained ended rows only contribute parent/lifecycle facts. The snapshot is atomic with a dirty flag and lazy rebuild. The earliest non-hosted liveness deadline triggers a rebuild on read, with no timer.
- **Triggers (`75844bf69b`, `7818ca48c9`):** `sessionChanged` (filtered by a RAM-only squad fingerprint that excludes `HeartbeatAt` and includes the live bit), committed layout applies (`Changed && err == nil`) in `rail_layout_route.go` and `session_hire.go`, visibility changes, meaningful lister directory changes, and newly resolved legacy identities. Failed writes never notify. Hooks run outside the squad, index, layout and lister locks.
- **Background identity resolution (`75844bf69b`):** `railworktrees.go` keeps the union of the page and projection wanted sets. Squad-only jobs run with no page open. Missing legacy repository evidence stays unresolved until the lister resolves it. `sessionChanged` stays RAM-only.
- **Legacy star fold (`75844bf69b`, `7818ca48c9`):** `rail_layout.go` folds before move, detach or attach stores a group's order: `place(effectiveSeq(group))`, then clears that group's `Stars`. Attach folds its source group and the destination orphan settlement. It runs only when stars exist, so unchanged documents write nothing. The `layoutStars` refusal is removed. Legacy star, unstar and import ops, schema 1, and unknown JSON fields are retained.
- **Tests:** `TestSquadEligibility`, `TestSquadElectionGroupsAndTail`, `TestSquadSerialRootIgnoresParallelToggle`, `TestSquadBackgroundResolutionAndWantedUnion`, `TestSquadHeartbeatDeadline`, `TestSquadTriggerHooks`, `TestSquadHookOutsideLocksAndNil`, `TestSquadFoldCompatibilityStores`, `TestSquadAttachFoldStores`, `TestSquadCrossGroupFoldPaths`, `TestSquadMinKeyEquivalent`, `TestSquadFingerprintRecord`, `TestSquadSessionFingerprint`, `TestSquadFingerprintHeartbeatResurrection`, `TestSquadRetainedElectionWork`, `TestRailLayoutFoldGroupMembers`. `meta_stores_test.go` now expects attach to clear folded stars.

**Directional grade:** T0 for both the file and SQLite stores. Folded documents stay schema 1 and contain only order and stars, which an old reader can already represent as legacy unstar plus move. Raw-field codecs retain unknown fields (`rail_layout.go` file apply, SQLite patch, `wsmeta/live.go`). Fold fixtures pin the following sequence: `order[A,B]+stars[B]` shows B,A and elects B with zero writes; promoting A stores `order[A,B], stars[]` for that group only; the old reader shows A,B; an old-binary star of B followed by a new reopen elects B. A failed write emits no leadership notification.

**Verification:** see the integrated run under Phase 3. Leaf runs: `go build ./...` and vet exited 0. Dashboard `Squad|RailLayout|Rail|RemoteDirectory|SessionPages`: 316 pass, 1 pre-existing skip (assets not built). wsmeta: 163 pass. After the repair: dashboard selector 407 pass/0 fail/1 skip, wsmeta 163 pass, and `-race -count=3 -run Squad` 384 pass. Warnings: 0.
- Large-group work bound (5000 ended rows + 3 live leads): the old order scan needed 12,517,506 comparisons. The repaired election indexes 5,003 entries and evaluates 3 candidate keys.
- Omitted: archive not landed. The archive landing-contract tests (fold clears shadowed stars, restore never re-adds folded stars, hard-pinned sessions stay unarchivable) and rail shadow/pagination interplay were not run. Reciprocal fold item 1 belongs to `261212-feat-session-index-hot-archive-buckets-and-lazy-load`.

**Decisions:**
- Pooled listed worktrees participate in squad membership and ambient context, while their rail rows stay hidden.
- The projection reads the layout store's immutable RAM document and never hydrates history or spawns git.
- Dirty is cleared before the build, so a concurrent change leaves the new snapshot dirty.
- Unchanged list reads stay quiet: `directoryChanged` fires only on meaningful remote changes, and `identityResolved` covers newly learned identity. This preserves `TestRemoteDirectoryTracksCompletedRailReadsOnlyWhenChanged`.
- The hiring outer lock may surround hook calls because hooks only schedule work.

### Phase 2: Rail badge, promotion and favorite cleanup

Depends on Phase 1's landed projection. Replace favorite toggle/pins with the
always-visible understated role badge, localized explanatory tooltip and menu
promotion in every worktree regardless of Parallel Worktree Mode. Drag and
shortcut commit the same order change: promotion sends the existing `move` op
with `before:` the first live top-level row of the group in effective order,
with no new op or argument. Remove favorite boundary checks throughout client
drop/restore behavior while preserving other movement and lifecycle
constraints.

Acceptance and verification:

- VM tests cover former favorite boundary crossings, drop-zone decisions,
  restored rows, menu promotion, repeated/no-op promotion, failed-save rollback
  (including an old server's `layoutStars` refusal) and server-rendered/SSE
  updates. No stale favorite toggle or badge remains.
- UI/template tests show exactly the authoritative leader in one-session,
  multi-worktree, hidden/closed, empty and all-ineligible groups, in both
  Parallel Worktree Mode states. Loading pages cannot independently move the
  badge. Test keyboard operation and tooltips.
- All 11 locales include role, shortcut and tooltip with matching keys and
  placeholders; assert exact Korean/English shortcut wording and safe labels.
- Capture light/dark and narrow rail results through the authorized live UI
  workflow. Existing settled surface does not require a new mockup decision.
- On w5090 build frontend, run frontend verify, generate embedded assets and
  run touched `wsdashboard`/`wsi18n` suites once. Run rail VM/browser fixtures
  with `-tags browser`; missing Node/Playwright is omitted evidence, not pass.

### Result (1ac42af2bf) - 2026-12-13

Commits `4b44986bc0`, `1ac42af2bf` on `impl/develop/email-whiny-doozy`.

**Landed:**
- **Badge (`4b44986bc0`):** an always-visible 15×15 tonal primary `.sqb` chip with a `#i-squad-leader` crown, placed after `.rid` inside `.rl`. It renders only from the authoritative `RailRow.SquadLeader` (`data-squad-leader`, `data-squad-eligible`) in every worktree, regardless of Parallel Worktree Mode, and carries a localized tooltip. Page loads cannot move it.
- **Promotion (`4b44986bc0`):** the row menu replaces the favorite toggle with `Promote to Squad Leader` / `분대장으로 올리기` (`.rmpromote`). It sends the existing `{op:"move", rid, before: <first live top-level row>}` with no new op or argument. Repeated and slot-0 promotions are no-ops that post nothing.
- **Favorite cleanup (`4b44986bc0`):** removed star partitions, boundaries and UI from `rail.js`, `dashboard-rail.js`, `dashboard-rail-interactions.js`, `dashboard-rail-row-menu.js`, CSS and `dashboard.tmpl`. `data-stored-child` replaces `data-star-was`. `LAYOUT_REFUSALS.stars` (`js.rail.layout.stars`) is kept so an old server's `layoutStars` refusal rolls back with a toast. The legacy localStorage import is kept.
- **i18n:** all 11 tables gain `rail.squad.leader`, `rail.squad.leader.title` and `js.rail.menu.promote_squad_leader`. `js.rail.menu.star`, `js.rail.menu.unstar` and `js.rail.starred` are removed. `rail.star` (referenced by a historical fixture) is retained.
- **Tests (`1ac42af2bf`):** `TestRailRowMenuSquadPromotionScript` (real `rail.js` VM covering wording, payload, no-op, `layoutStars` and network rollback, keyboard, SSE badge handoff, and no retired star UI). `railJSCases` now covers the former star-boundary drops, `keyMove` and `restoreOp`. `TestRailSquadLeaderMarkup` covers 11 locales × 7 row states. `TestRailSquadLeaderTemplateScenarios` covers one session with Parallel Worktree Mode on and off, multiple worktrees with page-load immutability, hidden/closed transfer, and empty and all-ineligible groups. Browser fixtures `rail-session-row.browser.cjs`, `rail-row-meta.browser.cjs` and `rail-horizontal-scroll.test.cjs` cover narrow 200/260 px geometry, keyboard promotion and refusal rollback. `TestSquadLeaderI18nContracts` checks parity, exact wording, downstream-neutral tooltips and escaping.

**Directional grade:** T0. The client uses only the existing `move` op. The server still accepts legacy star and unstar, and an old server's `stars` refusal rolls back.

**Verification:** `npm run --prefix frontend verify`: 3221 pass, 0 warnings. Browser `Rail|Squad|Template` and wsi18n: see the integrated run under Phase 3. Captures: 12 Playwright PNGs (light and dark; 1280/760 rows and menu; narrow 200/260) were inspected: the chip is crisp and unclipped, and the menu shows the Korean wording. These came from the authorized fixture harness, not a live Werkschaft-Dev Electron session.

**Decisions:** the chip sits after `.rid` so docked 216 px approval rows keep `.rid` and the 5 px `.hb` gap. The Go `RailRow.Starred`/`StarHidden` fields and the server legacy ops stay for mixed versions.

### Phase 3: Epoch-aware live ambient and shipped role guidance

Depends on Phase 1's landed projection; Phase 2 provides end-to-end promotion.
Deliver the `<ws:squad>` block (Decisions 3, 6-9) through the single
stateless renderer: role, leader identity, change events, locked guidance
bodies and the extensible per-worktree hook through model-only ambient, per
the wire, delivery and notification contracts above. Notify supported running
leads on committed leader change; retain pending delta for next normal
admission otherwise. The static lead workflow manual is unchanged.

Acceptance and verification:

- Count blocks on the synchronous path: one at start, zero on unchanged later
  turns/mail within an epoch, one after each compaction restore or new process
  start even with unchanged identity. A-to-B leader change within an epoch
  delivers immediately; the next unchanged turn emits zero. Repeat across
  multiple compactions. Do not assert against a duplicate caused by a late or
  lost receipt (Decision 9).
- Supported running harnesses (per the capability matrix) receive
  drag/promote/close/hide changes without replacing turns. Idle/parked leads
  show zero wake/start calls and get the latest state on next user
  turn/mailbox wake/restore. Unsupported or failed steering leaves the
  delivered digest unchanged so the next admission re-renders.
- Delivery is identical with Parallel Worktree Mode on or off; toggling it
  emits nothing.
- Test final-leader disappearance, label change, self promotion/demotion,
  inter-worktree isolation, child/utility exclusion, escaped/untrusted labels,
  restore before registration, change during compaction, unresolved-to-resolved
  identity, an optional extension attribute, and shutdown. No lost epoch reset
  and no unchanged repetition on ordinary turns; the renderer stays a pure
  function and no squad-specific receipt state exists.
- Operation-count tests prove hot projection and unchanged admission perform no
  file I/O, process spawn or history hydration; bound delivery state. Record
  before/after counts for promotion and notification.
- Golden rendering tests pin each emitted variant (leader, member, changed
  with/without previous leader, label-only change without `event`, optional
  extension) against the locked wording of Decision 6 under the default and a
  custom MCP namespace, escaped attributes/labels,
  downstream-neutral text with no repository names, tickets or local paths,
  and no hard server merge refusal. No hotfix implementation. Assert the lead
  workflow manual has no squad section. Perform the skill-authoring
  fresh-reader audit once on the emitted text and record findings and
  dispositions.
- On w5090 run focused ambient/live tests during iteration; once before handoff
  build/test touched `wsagent`, `wsdashboard`, `wsmeta` and `wsi18n` plus
  module-wide compile/typecheck. For changed concurrency packages run
  `GOMAXPROCS=2 go test -race -count=5`.
- Only if a canonical resource under `agents-plugin-wsflow/` changes:
  regenerate `rsrc/manifest.json` via the documented env-gated wsrsrc test, run
  `python3 -m unittest discover agents-plugin-wsflow/tests` and package asset
  generation, `--check`, and `--inventory`; report expected generator skips.

### Result (a7b3afe943) - 2026-12-13

Commits `2c8cb2979d`, `a7b3afe943` on `impl/develop/email-whiny-doozy`.

**Landed:**
- **Renderer (`2c8cb2979d`):** `wsagent/squad.go` `RenderSquadBlock` is a pure, namespace-parametric function. It emits the leader, member and changed variants (with or without a previous leader, and label-only changes without `event`), the optional extension attrs, and escaped labels, using the locked Decision 6 wording. The digest excludes `event` and the previous leader, so an accepted change does not repeat.
- **Epoch delivery (`2c8cb2979d`):** a per-conversation delivered digest lives in `compactionAmbientState` (`ambient_epoch.go`). It commits on `settled(true)` or a successful non-confirm Steer, is discarded on `AmbientID` queue paths, and resets on epoch (compaction restore or new process). No squad-specific receipt state exists.
- **Live notifier (`squad_live.go`):** debounced and wired through `SetSquadChanged` in `cmd/ws-mcp` (`dashboard_runner.go`, `companion_runtime.go`, `companion_workspace.go`, `dashboard_session_records.go`; `Options.SquadContext`). It fans out only to resident ordinary leads and never calls `conv()`, wakes or unparks. Unsupported or failed steering leaves the digest unchanged, so the next admission re-renders.
- **Runner-less guard (`a7b3afe943`):** `squadBlock` renders nothing when `c.r == nil`, as `session_address.go:37` does.
- **Tests:** `TestSquadGolden` (default and custom namespace), `TestSquadUntrustedAndDigest`, `TestSquadExclusionAndResolution`, `TestSquadHotOperationCounts`, `TestSquadEpochAdmission` (1 at start, 0 unchanged, 1 per restore across multiple compactions, A→B immediate then 0), `TestSquadLiveCapabilities`, `TestSquadNotifierResidentFanoutAndStopDuringRound`, `TestSquadNotifierStop`, `TestSquadManualUnchanged`, `TestSquadAmbientRunnerHooksBeforeRegistration` (cmd/ws-mcp), `TestSquadAmbientProjectionOperationCounts` (wsdashboard).

**Directional grade:** T0. The block is additive model-only ambient context, with no persisted schema or API change. No canonical `agents-plugin-wsflow/` resource changed, so the manifest and wsflow unittest steps did not apply.

**Operation counts:** hot projection reads and unchanged admission or notification: 0 file operations, 0 process starts, 0 history hydrations. File-backed promotion: 1 before and 1 after the hook install.

**Fresh-reader audit (emitted text):** the audit flagged "top active", peer discovery and action boundaries as ambiguous. These are intentional and owner-locked, so the wording is unchanged. Alternatives are emitted conditionally, never together. The lead workflow manual is unchanged, and `TestSquadManualUnchanged` asserts that.

**Integrated verification (w5090, tested SHA `7818ca48c9`, covers all three phases):**
- The frontend build and `generate-package-assets.py` exited 0 with 0 warnings. `go build ./...` and `go vet` over wsagent, wsdashboard, wsmeta, wsi18n and cmd/ws-mcp exited 0 with no output.
- wsagent: 5146 pass, 1 fail, 4 skip. The failure, `TestCommonCodeHasNoHarnessNameBranch` (9 claude-import lines), fails identically at base `a2e4eba9d7`. The 18 "warning" text matches in the log are test names and log text, not compiler warnings.
- wsagent race: `GOMAXPROCS=2 -race -count=5 -run 'Squad|Ambient|CompanionLive'` gave 405 pass, 0 fail.
- cmd/ws-mcp unfiltered (`-timeout=60m`): 1289 pass, 0 fail, 5 skip. cmd/ws-mcp race (`-run 'Squad|Ambient|SessionAddress|Companion' -timeout=30m`): ok.
- wsmeta: 163 pass (repair leaf at `7818ca48c9`).
- wsi18n: 51 pass, 1 fail at `a7b3afe943`; its inputs are unchanged since. The failure, `TestEveryEnglishKeyIsUsed` (17 `conv.*` keys), fails identically at base.
- wsdashboard non-browser unfiltered `-race` (`-timeout=60m`): no data races and 1 failure. `TestCSSInfiniteAnimationBudget` flags `dashboard-claude-import.css` `.ci-step-active .ci-step-dot`, a file this branch does not touch. Run alone it fails identically at base `a2e4eba9d7`, with or without generated assets. Squad race (`GOMAXPROCS=2 -race -count=5 -run Squad`): ok, 0 fail.
- wsdashboard browser (`-tags browser`) ran paired with base `a2e4eba9d7` under the same w5090 load, with pattern `Rail|Squad|Dashboard|Layout|Appearance|Template|Band3|BgExec|Board|Session|Shell|Overview|Landing|FirstPaint|Titlebar` and `-skip TestBoardJSONMetricsBrowser`. Branch: 669 pass, 37 fail. Base: 650 pass, 37 fail.
  - 35 failures are identical on both: Board*, SnapDeck*, SessionSwap*, Landing, ShellVanish, ParentSession, IdeShellPhase2, AppearanceFonts, Band3, and the rail fixtures already known to fail at base.
  - Base-only failures: `TestBgExecMonitorBrowser` and `TestRailSessionRowBrowser`.
  - Branch-only failures were rerun in isolation. `TestUnifiedTitlebarBrowser` passed 3/3 on both branch and base, so it failed only under load. `TestSessionSwapLoafBrowser` passed 6/10 on both branch and base, with the same `cjs:207` anchor drift. `TestBgExecMonitorBrowser` passed 1/3 on both. These are flakes that exist at base, not regressions.
- Omitted: the unfiltered full browser run was stopped at 24 minutes and 585 passes, inside `TestBoardJSONMetricsBrowser` (a node metrics script with its own 35-minute budget, unrelated to this change). The targeted paired run replaced it.

**Review:**
- code-review-lite: 1 Important. Attach skipped the source-group star fold, so a cross-group attach could store a group order that still carried legacy stars. Repaired in `7818ca48c9` with `TestSquadAttachFoldStores` and `TestSquadCrossGroupFoldPaths`.
- code-review-performance (medium): 1 Important. `buildSquad` ranked retained rows with `slices.Index` (O(N²) per large group), and activity-only `sessionChanged` invalidated the projection. Repaired in `7818ca48c9` with min-key election over indexed ranks and the squad fingerprint, covered by `TestSquadMinKeyEquivalent`, `TestSquadRetainedElectionWork` and `TestSquadSessionFingerprint`.
- No Minor findings.

### Shared verification execution contract

Routine Go/build/browser jobs use `ws/exec.locked(profile: "w5090",
sync_dirs: [...], sync_mode: "incremental")`, without legacy lane argument.
Sync `agents-plugin-tool`, `agents-plugin-wsflow`, `AGENTS.md`, `CLAUDE.md`,
`ai-docs`, `scripts`, `.github`, `.agents`, `.claude-plugin`; include `site` for
frontend npm tests. Use documented remote Go/Node PATH and library environment.
Remote shell is dash: no `set -o pipefail` or `/usr/bin/time`.

For full dashboard browser/asset suites raise FD limit with
`ulimit -n 65536 2>/dev/null || true`, then run
`node frontend/build.mjs --install` and
`python3 scripts/generate-package-assets.py` from `agents-plugin-tool` in the
same job. Run `npm run --prefix frontend verify`. Set both
`WS_PLAYWRIGHT_MODULE` and `PLAYWRIGHT_BROWSERS_PATH` to the documented w5090
installation because Go tests isolate HOME. Node-spawning Go tests need
`-tags browser`. Clear `WS_MCP_NAMESPACE` and `WS_RSRC_DEV_CHECKOUT` for hermetic
resource checks. If cmd/ws-mcp is touched, filtered race suites use
`-timeout=30m`, unfiltered `-timeout=60m`. Run touched-scope checks once before
handoff; full-repo regression belongs to integration/review. Read exit summaries,
warnings and skips before reporting pass, and report warning totals.

Current ticket authoring checks are structural verification and content/intent
review only. The implementation suites above are future acceptance criteria,
not already-run implementation results.


## Resolution (2026-12-13)

Worktree Squad Leader landed on impl/develop/email-whiny-doozy (a2e4eba9d7..409de41b1c). It covers the per-worktree authoritative projection with a T0 legacy-star fold, the rail badge and menu promotion via the existing move op with the favorite UI retired, and epoch-aware model-only <ws:squad> ambient with live notification of resident leads.
