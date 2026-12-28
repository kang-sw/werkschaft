---
title: 화이트보드 토픽별 자율 승인(러버스탬프) 토글 및 재사용 가능 예약 컴포저 액션 계층
---

# Whiteboard Per-Topic Rubber-Stamp Toggle and Reusable Staged-Composer-Action Layer

## Background

When an Owner delegates routine low-risk workstreams on the whiteboard, the Lead still surfaces low-risk policy/technical asks on the board and waits for manual clicks on every round. The Owner wants a per-topic **Rubber-Stamp (자율 승인)** toggle directly on the whiteboard topic header so that, once enabled for a topic, the Lead proceeds autonomously on low-risk decisions (recording concise audit summaries) and escalates only genuinely risky trade-offs or hard safety boundaries.

During design discussion, the Owner also directed that the staging mechanic—queuing a UI state change as a composer capsule and committing it atomically only when the message is actually delivered to the agent right before its next turn starts—must be extracted as a **reusable staged-composer-action -> delivery-time-commit layer** rather than hard-coded as a one-off toggle RPC. This prevents accidental clicks, preserves clean Cancel/restore semantics while the agent is busy, and establishes a unified capsule grammar for future staged board actions.

Approved interactive visual reference (v3): `ai-docs/assets/mockups/261228/wb-rubber-stamp-toggle/index.html` (paired with `styles.css`, `app.js`, and `mock-api.js`).

## Decisions

- **(9943) Staged composer capsule over immediate RPC mutation (2026-12-28):** Clicking the topic-card toggle stages a desired-state capsule (`{topic, on}`) in the composer instead of mutating topic state immediately. Re-clicking the toggle or closing the capsule before Send is a pure no-op with zero DB write; stamp-only messages with an empty text body are valid to send; while the agent is busy and the message sits in the held outbox bubble, topic state stays unchanged in the DB and clicking Cancel restores the capsule cleanly.
  - *Rejected:* Immediate HTTP toggle RPC (like Hold/Close) that mutates DB before the agent sees the user's message, and toggle-flip semantics that could invert state on duplicate/replayed delivery.
- **(9956) Atomic commit at actual agent delivery time + reusable staged-action layer (2026-12-28, `#p1113` directive):** Staged composer actions commit atomically when the message is actually delivered/drained by the agent right before the next turn opens—not at Send/HTTP acceptance time—so held messages never mutate board state prematurely and Cancel requires zero DB rollback. Extract this mechanism as a reusable staged-composer-action -> delivery-time-commit layer across composer, inbox/drain, and daemon delivery hooks.
  - *Rejected:* Committing on HTTP Send acceptance (forces rollback on Cancel of held outbox messages) and one-off rubber-stamp-only plumbing.
- **(9955) Schema-free runtime enforcement with Lead-only bounce-back (2026-12-28, supersedes initial `(9942)` flag discussion):** Add **zero** new `<wb:add>` XML attributes and **zero** new `whiteboard.execute` top-level arguments. Instead: (1) expose active rubber-stamp status proactively on `board_index` (`rubber_stamp` / `[rubber-stamp]`), (2) deliver the staged composer capsule text in the user's turn input, and (3) when a new ask is added on a rubber-stamp-enabled topic, append a bounce-back reminder exclusively to `LeadNudges` -> `whiteboard.execute` `info` (kept strictly out of executor-visible `out.Info` on sidecar writes, while keeping `Info` for direct Lead writes). The whiteboard executor must **never** self-answer or autonomously approve asks on a rubber-stamp topic; it always bounces back to the Lead.
  - *Rejected:* Adding `<wb:add high_risk="true"/>` XML attributes or a new top-level `whiteboard.execute` argument (breaks older daemons' closed XML/JSON schemas and adds unnecessary protocol surface).
- **(9944) Hard safety exclusions always require Owner confirmation (2026-12-28):** Even when rubber-stamp is ON for a topic, the Lead must never auto-approve and must always ask the Owner for: (1) Ship Final Gate / release publish confirmations, (2) destructive or irreversible operations, (3) T3 compatibility boundaries, and (4) Approval Protocol boundary actions (new protocols/architecture/cross-module API/schema changes).
  - *Rejected:* Unconditional rubber-stamping without safety carve-outs.
- **(9945) Transparent audit trail and post-merge final confirmation (2026-12-28):** For every autonomous decision taken under rubber-stamp, the Lead posts a concise 1–2 line audit summary on the topic (always reversible by toggling rubber-stamp OFF), and merged work still transitions to `awaiting-confirmation` with a final `[check]` waiting for Owner confirmation before closing.
  - *Rejected:* Silent autonomous approvals or auto-closing merged topics without final Owner sign-off.
- **(9957), (9958), (9959), (9960), (9961) Approved visual & interaction design (`ai-docs/assets/mockups/261228/wb-rubber-stamp-toggle/index.html`, 2026-12-28):**
  - **Header toggle button (`(9958)=b`, `(9961)=a`):** Placed in the topic-card header action bar in order `Edit -> Rubber-Stamp -> Hold -> Close`. Uses **Family B** (single centered stamp glyph + tonal/dashed/dotted button ring matching neighboring Hold; no corner mini-badges) with the **S3->S2 kinetic solid transition**:
    - `OFF`: tilted solid S3 (`-18deg` lifted off the ink-pad bar, muted neutral tone)
    - `Staged ON`: seated solid S2 (`0deg`) inside Family B dashed warm ring (DB unchanged)
    - `Held ON / Held OFF`: target solid pose inside Family B dotted amber ring (DB unchanged)
    - `Committed ON`: flat stamped-down solid S2 (`0deg`) with warm lit highlight/glow inside Family B solid warm button surface
    - `Staged OFF`: lifted tilted solid S3 (`-18deg`) inside Family B dashed neutral/cool ring (DB still ON)
  - **Active ON topic header scanability cue (`(9959)=a`):** Subtle borderless `'자율 승인'` tonal pill + 3px warm left accent bar on the topic card while Committed ON.
  - **Reusable composer capsule (`(9960)=a`):** **Layout 3** grammar `[icon | action badge] target [×]` sitting alongside existing answer pills:
    - Enable capsule: `[flat solid S2 + 3-ray lit spark | 자율 승인 ON] <topic title> [×]`
    - Disable capsule: `[tilted solid S3 + 2-prong unplugged mark | 수동 복귀] <topic title> [×]`
  - *Rejected:* Header icon Families A (corner mini-badges) and C (check/X seal), fixed single-pose S2/S3 without kinetic transition, active header pill-only or icon-tint-only without left bar, and composer capsule Layouts 1 (icon+title only) and 2 (inline status suffix without reusable badge slot).

## Open Decision Queue

Last ID: (9972)

- (9968) [open] [announced] Standalone two-phase feature ticket placement (`todo/` -> `ready/`), stem `261228-feat-wb-topic-rubber-stamp-and-staged-composer-actions`, Compatibility Tier **T0 Transparent** vs `v0.57.0` (records Compatibility Ledger Row `139`), with the approved v3 mockup tracked at `ai-docs/assets/mockups/261228/wb-rubber-stamp-toggle/` on this ticket's `impl/` branch.
  - Citation: `ai-docs/manuals/release-compatibility.md` (T0 additive surfaces; `compat_row_floor=138` -> next free Row `139`), `lead-mockup` Step 3 (commit approved mockup text files explicitly by path), and Office PC standing boundary (keep local `develop` ff-only; ticket + mockup live on `impl/` branch).
- (9969) [open] [technical] Two-phase split — **Phase 1**: reusable staged-composer-action -> delivery-time-commit substrate, `topic_rubber_stamp` T0 persistence, `board_index` marker, `LeadNudges`-only bounce-back, and canonical `wsflow/rsrc` playbook updates; **Phase 2**: whiteboard header toggle (`S3->S2` + Family B + active pill/3px bar), reusable Layout 3 composer capsule UI, drafts/restore/outbox/cancel-restore wiring, i18n, and visual/browser verification against the approved v3 mockup — over implementing backend delivery substrate and full dashboard/whiteboard UI in a single phase.
  - Reason: Phase 2 builds directly on Phase 1's landed wire/inbox/delivery contract and allows focused independent verification of daemon concurrency/durability before UI wiring and visual sign-off.
- (9970) [open] [technical] Dedicated `topic_rubber_stamp` SQLite side table keyed by `(topic_dir, loaded_at)` keeping `schema_version = 1` (deleted on `LoadArchive`/session clone so clones safely default to OFF; added to emptiness check and stale hygiene pruning; no FK to `entries` so older binaries' archive deletes never fail under `foreign_keys=ON`) — over adding a column to fixed-struct `topic_hygiene` or `TopicDoc`.
  - Reason: `TopicDoc` is a fixed struct rewritten by older binaries (`board_db_write.go`) and `topic_hygiene` uses fixed-column `INSERT OR REPLACE`, so both would drop additions on older binaries; a dedicated side table matches `item_holds`/`topic_hygiene` T0 precedence while staying safe under `foreign_keys=ON`.
- (9971) [open] [technical] Delivery-time durability & standing quote — write a durable pending-action marker file at `wsinbox.drain()` / `ClaimInputs` (post-steer filename, file I/O only, never written on Cancel/Interrupt; applied outside runner locks `c.mu`/`inboxMu`/`slot.mu` at pre-turn sites + startup/index replay; idempotent desired-state apply; board incarnation check; pre-router bypass; `useDirectoryQuiet` + `d.index.Reread`) and persist a standing attribution quote alongside the flag so later-turn / post-compaction `<wb:answer assumed="true">` writes remain auditable — over reusing the send-time answer journal.
  - Reason: The send-time answer journal is written on HTTP Send and replayed asynchronously regardless of held/cancelled state, which would violate `(9956)` by mutating DB while a message is still held in the outbox.
- (9972) [open] [policy] Promote `261228-feat-wb-topic-rubber-stamp-and-staged-composer-actions` to `ready/` immediately after settling `(9968)`–`(9971)`?
  - Options:
    - `a` (recommended): Run local `ticket-handler` promotion to `ready/` immediately (Sage design+completeness gate) and hand off the promoted `ready/` ticket to Home Main for execution (`v0.57.2+`).
    - `b`: Keep in `todo/` backlog for now.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (downstream-shipped prompts, playbooks, and MCP output strings must contain no repo-specific references).
- Convention: `ai-docs/manuals/skill-authoring.md` (authoring standard for canonical `agents-plugin-wsflow/rsrc/` playbook and manual edits).
- Convention: `ai-docs/manuals/wsflow-mirroring.md` (edit canonical `agents-plugin-wsflow/rsrc/` only, then regenerate embedded assets with `python3 agents-plugin-tool/scripts/generate-package-assets.py` and verify `--check`).
- Convention: `ai-docs/manuals/release-compatibility.md` (T0 Transparent vs `v0.57.0`: older binaries ignore additive wire/SQLite surfaces without corrupting existing data; record Compatibility Ledger Row `139`; no closed-schema `<wb:add>` or `whiteboard.execute` argument additions).
- Convention: `ai-docs/manuals/performance.md` (AhnLab V3 corporate AV budget: avoid extra hot-path file I/O or per-poll DB reads; keep rubber-stamp state in bounded resident board memory alongside holds/snoozes and invalidate `board_index` memo only on actual state transitions).
- Convention: `ai-docs/manuals/testing.md` (unified waits via `wstestutil.Wait*`, no raw sleeps, Windows static parity `TestWindowsTestStaticGuards`, no prose pins in prompt tests).
- Convention: `ai-docs/manuals/dashboard-style.md` (borderless Material tonal ladder, canonical `--wb-*` light/dark tokens, no hard card outlines).
- Convention: `ai-docs/manuals/frontend-authoring.md` (bounded residency, clean lifecycle teardown, condition-based Playwright waits).
- Convention: `ai-docs/manuals/live-ui-workflow.md` (fast quantitative verification first; targeted `-tags browser -run` for repros/acceptance; never run unfiltered `-tags browser`).
- **Lock ordering & deadlock safety:** `LockBoardIncarnation` is non-reentrant. Never apply board DB mutations while holding `c.mu`, `inboxMu`, or `slot.mu`; apply staged actions strictly outside runner locks, check the send-time board incarnation token (dropping stale actions safely), and refresh via `useDirectoryQuiet` + `d.index.Reread`.
- **Pre-router bypass:** Messages carrying staged actions must be ineligible for pre-router shortcutting (`routeCandidate`/`directLead` and defense-in-depth in `wsagent/router.go` / `router_board.go`) so the Lead always receives the transition turn.
- **Executor isolation:** Rubber-stamp bounce-back notices must never appear in executor-visible `out.Info` on sidecar writes; route them strictly through `LeadNudges` -> `whiteboard.execute` `info` so the executor cannot act on them.
- **Zero emoji fallbacks:** All header and composer icons must be crisp inline SVGs matching existing sprite stroke/visual weight.

## Prior Art

- `item_holds` (`agents-plugin-tool/internal/wswhiteboard/board_db_holds.go`, `board_hold_route.go`) and `topic_hygiene` (`board_db_hygiene.go`, `topic_snooze.go`) for T0 SQLite side tables, `holdRev` memo invalidation, and `d.index.Reread` refresh without advancing `Revision`.
- `closeRequest` staged composer chip (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer.js`, `dashboard-composer-send.js`, `wsinbox.Entry.Text()`) and `heldAnswer` restore (`wsdashboard/inbox_routes.go`) for staged composer payloads and Cancel-held restoration.
- `LeadNudges` forwarding (`agents-plugin-tool/internal/mcp/whiteboard_execute_apply.go`, `whiteboard_execute_nudges.go`, `whiteboard_execute_result.go`) for Lead-only diagnostic delivery out of executor sight.
- Approved v3 interactive reference mockup: `ai-docs/assets/mockups/261228/wb-rubber-stamp-toggle/index.html` (and `styles.css`, `app.js`, `mock-api.js`).

## Phases

### Phase 1: Reusable Staged-Composer-Action Delivery Substrate, Rubber-Stamp Persistence, and Lead-Only Bounce-Back

Build the reusable staged-composer-action -> delivery-time-commit layer, T0 rubber-stamp persistence, `board_index` signaling, Lead-only bounce-back, and canonical `wsflow` prompt updates so the entire backend and agent-workflow contract works end to end and is verified by Go unit/race/prompt tests.

#### Contract & Sketches

1. **Reusable staged composer action payload (`wsinbox.Entry` + HTTP message request):**
   ```go
   // Additive optional field on messageRequest and wsinbox.Entry (JSON omitempty; T0 ignored by older daemons).
   type StagedAction struct {
       Kind        string `json:"kind"`                  // e.g. "topic_rubber_stamp"
       Topic       string `json:"topic,omitempty"`       // topic slug / key
       On          *bool  `json:"on,omitempty"`          // desired state (not toggle flip)
       Incarnation string `json:"incarnation,omitempty"` // board incarnation captured at send
   }
   ```
   - `messageRequest.entry()`, `wsinbox.Entry.Clone()`, `normalize.go` emptiness/command checks, `cron.go`, `HeldView`, `heldAnswer` restore (serving Cancel and Interrupt), and `messageAck` must all preserve `StagedActions`.
   - `wsinbox.Entry.Text()` must render a concise human/agent-readable line for each staged action (e.g. indicating the topic switched to rubber-stamp ON or back to manual OFF) so action-only sends with an empty user text body are never treated as empty or dropped before a turn opens.
   - Pre-router admission (`routeCandidate`/`directLead`, plus defense-in-depth in `wsagent/router.go` and `router_board.go`) must reject messages with non-empty `StagedActions` so they always wake the Lead.

2. **Delivery-time commit seam (exact durability mechanism settled via `(9971)`):**
   - Actions commit **at agent delivery time right before the new turn opens**—never on HTTP Send acceptance, and never on Cancel or Interrupt.
   - Cover all live delivery paths (`kickInput`, `steer`, `steerDurableInbox`, compaction fence / MCP `dashboard_inbox.go` drain, plus startup/index replay for crash recovery) strictly outside `c.mu`, `inboxMu`, and `slot.mu`.
   - Check the captured board incarnation token at apply time and drop stale actions cleanly; apply idempotently using desired state `{topic, on}` and refresh board state via `useDirectoryQuiet` + `d.index.Reread`.

3. **T0 persistence & `board_index` projection (exact table shape settled via `(9970)`):**
   - Store per-topic rubber-stamp state (enabled flag + standing attribution quote for post-compaction / later-turn `<wb:answer assumed="true">` auditability) without bumping `schema_version` or mutating `TopicDoc`.
   - Clones / `LoadArchive` reset rubber-stamp safely to `OFF`.
   - Expose additive `rubber_stamp?: boolean` (`omitempty`) on JSON `board_index` topic entries and `[rubber-stamp]` next to `[state]` in text `board_index` (counted in `indexTopicCost`, memo invalidated on flag transition like `holdRev`, and `tools_generated.go` regenerated).

4. **Schema-free Lead-only bounce-back & canonical `wsflow` rules:**
   - When `whiteboard.update` adds a new ask on a topic with rubber-stamp enabled, append a bounce-back notice to `LeadNudges` only (excluded from executor-visible `out.Info` on sidecar writes; preserved in `Info` for direct Lead `whiteboard.update` writes).
   - Update canonical `agents-plugin-wsflow/rsrc/` manuals/playbooks (`lead-workflow-manual/whiteboard-execute.md`, `vanilla-whiteboard-execute.md`, `whiteboard/whiteboard.md`, `whiteboard-executor/whiteboard-executor.md`):
     - Executor invariant: never self-answer or autonomously approve asks on a rubber-stamp topic; relay/bounce back to the Lead.
     - Lead rules: on a rubber-stamp topic, resolve low-risk decisions autonomously with a 1–2 line audit summary (`(9945)`), always escalate hard safety exclusions (`(9944)`: Ship Final Gate, destructive/irreversible actions, T3 compatibility boundaries, Approval Protocol) and genuine high-risk trade-offs, keep merged topics in `awaiting-confirmation` with a final `[check]` (`(9945)`), and note reversibility by toggling OFF.
   - Regenerate embedded assets with `python3 agents-plugin-tool/scripts/generate-package-assets.py` and verify `--check`.
   - Record Compatibility Ledger Row `139` (T0 Transparent vs `v0.57.0`) in `ai-docs/manuals/release-compatibility.md`.

#### Phase 1 Verification
- Go unit & `-race` tests covering: desired-state idempotency, empty-text action-only send, held outbox Cancel/Interrupt leaving DB untouched and restoring actions, atomic delivery-time apply on idle kick / busy steer / durable steer / MCP drain / crash replay, stale incarnation drop, pre-router bypass, clone/`LoadArchive` reset to OFF, `board_index` JSON/text marker & memo invalidation, and `LeadNudges` isolation from executor `out.Info`.
- `TestToolsGeneratedFreshness`, `TestToolsGoldenParity`, `TestWindowsTestStaticGuards`, `whiteboard_sidecar_prompt_test.go`, and `generate-package-assets.py --check`.

### Phase 2: Whiteboard Topic Header Toggle and Reusable Layout 3 Composer Capsule UI

Wire the dashboard composer and whiteboard topic header UI to Phase 1's reusable staged-action contract, matching the approved v3 interactive mockup `ai-docs/assets/mockups/261228/wb-rubber-stamp-toggle/index.html` faithfully in both Dark and Light themes.

#### UI & Interaction Contract
1. **Topic-card header button (`wswhiteboard/assets/page.tmpl`, CSS, JS):**
   - Action order: `Edit -> Rubber-Stamp -> Hold -> Close`.
   - **Family B** single centered solid stamp icon with **S3->S2 kinetic solid transition** (`-18deg` tilted solid S3 when `OFF`/`Staged OFF` <-> `0deg` seated/stamped solid S2 when `Staged ON`/`Held ON`/`Committed ON`; smooth CSS transition on in-place DOM updates; warm lit highlight when `Committed ON`, dashed ring when staged, dotted amber ring when held).
   - Active `Committed ON` topic card shows the borderless `'자율 승인'` tonal pill + 3px warm left accent bar (`(9959)=a`), cleared immediately when `OFF` commits.
   - Clicking the toggle stages the opposite desired state `{kind: "topic_rubber_stamp", topic, on}` into the dashboard composer; re-clicking before Send or removing the composer capsule unstages cleanly as a pure no-op; if an action for that topic is already in the held outbox bubble, surface a clear non-destructive notice instead of duplicating or mutating DB.
2. **Reusable Layout 3 staged-action composer capsule (`wsdashboard/assets/dashboard-composer*.js`, drafts/restore/outbox CSS & JS):**
   - Literal capsule grammar (`(9960)=a`): `[icon | action badge] <topic title> [×]` rendered alongside existing answer pills:
     - Enable: `[flat solid S2 + 3-ray lit spark | 자율 승인 ON] <topic title> [×]`
     - Disable: `[tilted solid S3 + 2-prong unplugged mark | 수동 복귀] <topic title> [×]`
   - Integrates cleanly with composer empty-send check (enabling Send when only staged action capsules are present), clear on Send, rollback on transport failure, draft persistence/recovery, composer restore, and held outbox bubble display + Cancel restore.
   - All user-facing labels, tooltips, and notices localized via `wsi18n` (matching existing Korean/English/other supported UI locales).

#### Phase 2 Verification
- Fast quantitative frontend gates per `ai-docs/manuals/live-ui-workflow.md` and `frontend-fast-verify-policy-20261213`: `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, `generate-package-assets.py`, `internal/frontendcontract`, and targeted untagged Go tests.
- Targeted browser tests (`go test -tags browser -run ...` only; never unfiltered) verifying: toggle stage -> re-click pure no-op -> empty-text Send in Idle commits ON (pill + 3px left bar + `S2` lit) -> Busy Send holds in outbox with DB unchanged -> Cancel restores capsule with zero DB mutation -> delivery commits ON atomically -> stage OFF -> delivery returns to `S3` tilted OFF.
- **Side-by-side visual verification:** Capture real rendered Dark and Light screenshots of the topic header (OFF / Staged ON / Held / Committed ON / Staged OFF) and composer Layout 3 capsules and compare side-by-side against `ai-docs/assets/mockups/261228/wb-rubber-stamp-toggle/index.html`.
