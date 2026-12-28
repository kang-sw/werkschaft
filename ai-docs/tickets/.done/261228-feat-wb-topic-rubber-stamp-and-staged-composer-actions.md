---
title: 화이트보드 토픽별 자율 승인(러버스탬프) 토글 및 재사용 가능 예약 컴포저 액션 계층
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: a49e52b885321743
sage-review-completeness-reviewed: a49e52b885321743
promoted: 2026-12-28
completed: 2026-12-28
---

# Whiteboard Per-Topic Rubber-Stamp Toggle and Reusable Staged-Composer-Action Layer

## Background

When an Owner delegates routine low-risk workstreams on the whiteboard, the Lead still surfaces low-risk policy/technical asks on the board and waits for manual clicks on every round. The Owner wants a per-topic **Rubber-Stamp (자율 승인)** toggle directly on the whiteboard topic header so that, once enabled for a topic, the Lead proceeds autonomously on low-risk decisions (recording concise audit summaries) and escalates only genuinely risky trade-offs or hard safety boundaries.

During design discussion, the Owner also directed that the staging mechanic—queuing a UI state change as a composer capsule and committing it atomically only when the message is actually delivered to the agent (commit points in `(10004)`)—must be extracted as a **reusable staged-composer-action -> delivery-time-commit layer** rather than hard-coded as a one-off toggle RPC. This prevents accidental clicks, preserves clean Cancel/restore semantics while the agent is busy, and establishes a unified capsule grammar for future staged board actions.

Approved interactive visual reference (v3): `ai-docs/assets/mockups/261228/wb-rubber-stamp-toggle/index.html` (paired with `styles.css`, `app.js`, and `mock-api.js`).

## Decisions

- **(9943) Staged composer capsule over immediate RPC mutation (2026-12-28):** Clicking the topic-card toggle stages a desired-state capsule (`{topic, on}`) in the composer instead of mutating topic state immediately. Re-clicking the toggle or closing the capsule before Send is a pure no-op with zero DB write; stamp-only messages with an empty text body are valid to send; while the agent is busy and the message sits in the held outbox bubble, topic state stays unchanged in the DB and clicking Cancel restores the capsule cleanly.
  - *Rejected:* Immediate HTTP toggle RPC (like Hold/Close) that mutates DB before the agent sees the user's message, and toggle-flip semantics that could invert state on duplicate/replayed delivery.
- **(9956) Atomic commit at actual agent delivery time + reusable staged-action layer (2026-12-28, `#p1113` directive):** Staged composer actions commit atomically when the message is actually delivered to the agent (exact commit points in `(10004)`)—not at Send/HTTP acceptance time—so held messages never mutate board state prematurely and Cancel requires zero DB rollback. Extract this mechanism as a reusable staged-composer-action -> delivery-time-commit layer across composer, inbox/drain, and daemon delivery hooks.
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
    - `Held ON`: seated solid S2 inside Family B dotted amber ring (DB unchanged)
    - `Held OFF`: tilted solid S3 inside Family B dotted neutral ring (DB unchanged)
    - `Committed ON`: flat stamped-down solid S2 (`0deg`) with warm lit highlight/glow inside Family B solid warm button surface
    - `Staged OFF`: lifted tilted solid S3 (`-18deg`) inside Family B dashed muted rose ring (DB still ON)
  - **Active ON topic header scanability cue (`(9959)=a`):** Subtle `'자율 승인'` tonal pill with a 1px inset ring and a small lit dot, a 3px warm left accent bar, and an 8% warm header tint on the topic card while Committed ON.
  - **Reusable composer capsule (`(9960)=a`):** **Layout 3** grammar `[icon | action badge] target [×]` sitting alongside existing answer pills:
    - Enable capsule: `[flat solid S2 + 3-ray lit spark | 자율 승인 ON] <topic title> [×]`
    - Disable capsule: `[tilted solid S3 + 2-prong unplugged mark | 수동 복귀] <topic title> [×]`
  - *Rejected:* Header icon Families A (corner mini-badges) and C (check/X seal), fixed single-pose S2/S3 without kinetic transition, active header pill-only or icon-tint-only without left bar, and composer capsule Layouts 1 (icon+title only) and 2 (inline status suffix without reusable badge slot).
- **(9968) Ticket placement, compatibility tier, and tracked v3 mockup (2026-12-28, confirmed):** Standalone two-phase feature ticket placement (`todo/` -> `ready/`), stem `261228-feat-wb-topic-rubber-stamp-and-staged-composer-actions`, Compatibility Tier **T0 Transparent** vs `v0.57.0` (Compatibility Ledger Row `139`), with the approved v3 mockup tracked at `ai-docs/assets/mockups/261228/wb-rubber-stamp-toggle/`.
  - *Rejected:* Folding into an existing ticket, non-T0 compatibility tier, or leaving the approved v3 mockup untracked.
- **(9969) Two-phase implementation split (2026-12-28, confirmed):** **Phase 1**: reusable staged-composer-action -> delivery-time-commit substrate, `topic_rubber_stamp` T0 persistence, `board_index` marker, `LeadNudges`-only bounce-back, and canonical `wsflow/rsrc` updates. **Phase 2**: whiteboard header toggle (`S3->S2` + Family B + active pill/3px bar), Layout 3 composer capsule UI, drafts/restore/outbox/cancel-restore wiring, i18n, and visual/browser verification against the approved v3 mockup.
  - *Rejected:* Single-phase implementation combining backend durability substrate and full UI.
- **(9970) Dedicated `topic_rubber_stamp` SQLite side table (2026-12-28, confirmed):** Dedicated `topic_rubber_stamp` SQLite side table keyed by `(topic_dir, loaded_at)` keeping `schema_version = 1` (deleted on `LoadArchive`/session clone so clones default OFF, and on topic close per `(10002)`; included in emptiness check and stale hygiene pruning; no FK to `entries` so older binaries' archive deletes remain safe under `foreign_keys=ON`).
  - *Rejected:* Adding a column to fixed-struct `TopicDoc` or fixed-column `topic_hygiene`.
- **(9971) Delivery-time durability & standing quote (2026-12-28, confirmed; marker write point corrected and reconfirmed 2026-12-28):** Durable pending-action marker written by the turn-delivering callers after their claim, never inside `wsinbox.Drain` / `ClaimInputs` (post-steer filename, file I/O only, never written on Cancel/Interrupt; discarded when the claimed entry is dropped without a turn; kept across a failed send until the retried text is delivered; applied outside the runner and inbox locks at the `(10004)` commit points + startup/index replay; idempotent desired-state apply; board incarnation check; pre-router bypass; `useDirectoryQuiet` + `d.index.Reread`) plus persisted standing attribution quote alongside the flag for later-turn / post-compaction `<wb:answer assumed="true">`.
  - *Rejected:* Reusing the send-time answer journal, and writing the marker inside `Drain` / `ClaimInputs` (`applyCapAbortFence` also drains, then drops the entries without a turn, so the toggle would commit undelivered).
- **(9972) Immediate local promotion to `ready/` (2026-12-28, confirmed `a`):** Promote immediately to `ready/` locally on Office PC (`a`) via local `ticket-handler` promotion (Sage design+completeness gate) and hand off to Home Main for `v0.57.2+` execution.
  - *Rejected:* Holding in `todo/` backlog (`b`).

- **(9984) The approved v3 mockup is the visual source of truth (2026-12-28, confirmed `a`):** Where earlier visual text and the mockup disagreed, the mockup wins, and the text above is corrected to match it.
  - *Rejected:* Keeping the earlier text and changing the mockup.
- **(9985) Toggle-to-composer bridge and toggle availability (2026-12-28, technical, auto-confirmed):** The header toggle hands its desired state to the composer with a same-document DOM `CustomEvent`, as `wb-topic-close-admission` already does (`wswhiteboard/assets/topic-close.js` -> `wsdashboard/assets/dashboard-board-staging.js`). The toggle is hidden on closed topics, like Hold and Close, and stays enabled on topics with no open asks because it also governs future asks. It shows only once a composer on the page has registered for the event.
  - *Rejected:* A new global function bridge, and disabling the toggle at zero asks as Hold does.
- **(9986) No bounce-back on writes the Lead cannot read (2026-12-28, technical, auto-confirmed):** The bounce-back follows the existing `Env.SkipLeadNudges` gate. A private routed execution has no completion the Lead reads, so it computes no notice there; the `board_index` marker carries the state to the Lead's next turn.
  - *Rejected:* Forcing the notice into a routed execution's result, where only the executor would see it.
- **(10005) Standing quote contract (2026-12-28, technical, auto-confirmed):** The quote is the typed body of the message that carried the ON action, bounded in length; a capsule-only send stores the rendered capsule line. A later ON replaces it and OFF deletes it. The Lead reads it from the bounce-back line and from the topic's `whiteboard.query` output, which still works after compaction.
  - *Rejected:* Putting the quote in `board_index`, which has a tight size budget.
- **(10006) Bounce-back ask classes (2026-12-28, technical, auto-confirmed):** New `policy`, `technical`, and `announced` asks trigger the notice; `check` never does, because the final `[check]` in `(9945)` always waits for the Owner.
  - *Rejected:* Triggering on every class.
- **(10007) The delivered line is a request (2026-12-28, technical, auto-confirmed):** The turn text says the user requested ON or OFF, because it is rendered without knowing whether the action applied. The rule is one-directional: ON needs the `board_index` marker before the Lead acts on it, while a delivered OFF request ends autonomous approval at once, whatever the marker says.
  - *Rejected:* Stating that the topic switched, which would mislead the Lead when the action is dropped, and trusting the marker for OFF, which would keep approving after the Owner revoked it.
- **(10008) Standing quote for a Lead that uses the executor (2026-12-28, technical, auto-confirmed):** Raw whiteboard tools are hidden from that Lead (`rawBoardHidden`, `mcp/whiteboard_sidecar.go`). When its intent explicitly says to use the standing quote, the executor may copy it from its own `whiteboard.query` output into `<wb:answer assumed="true">`. The executor still never decides an answer itself.
  - *Rejected:* Relying on the bounce-back line alone, which does not appear for asks already open at ON.
- **(10009) Failed apply and its notice (2026-12-28, technical, auto-confirmed):** A stale incarnation or a missing or closed topic discards the marker. A store error discards an ON marker but keeps an OFF marker for retry, so a revocation is never lost. The retry runs at the next inbox pass and at board open. While an accepted OFF is waiting for that retry, every Lead-visible output omits the `rubber_stamp` marker and the standing quote. Actions for one topic apply in entry order, and a newer action replaces an older pending marker only once the newer one is accepted. The dashboard learns of a failure from an additive optional field on the session page state it already refreshes, holding the entry ID, topic, requested state, and reason.
  - *Rejected:* A server log only, and retrying ON, which could enable approval after the Owner saw "not applied".
- **(10001) Authority while ON (2026-12-28, confirmed `b`):** On a rubber-stamp topic the Lead may settle low-risk ticket Open Decision Queue items, promotion to `ready/`, and merge. The four hard exclusions in `(9944)` and the final `[check]` in `(9945)` stay mandatory. This supersedes, for rubber-stamp topics only, the explicit-confirmation rule for those three cases added in `18cd928b5f`.
  - *Rejected:* Allowing ticket decisions only, and allowing none of the three.
- **(10002) Close clears rubber-stamp (2026-12-28, confirmed `a`):** Closing a topic turns its rubber-stamp OFF, whoever closes it, and an action delivered to a closed topic is not applied. A reopened topic therefore starts OFF.
  - *Rejected:* Keeping the flag through close and reopen, which would resume autonomous approval unnoticed.
- **(10003) Asks already open at ON (2026-12-28, confirmed `a`):** When the toggle turns ON, the Lead may also settle low-risk asks that were already open, under the same limits and audit-summary rule.
  - *Rejected:* Covering only asks added after ON.
- **(10004) Commit on harness acceptance (2026-12-28, confirmed):** The toggle commits when the harness accepts the input: a turn start on accepted submission, a steer on its delivery receipt, and the MCP drain just before its response returns. This refines the timing wording in `(9956)` and `(9971)`.
  - *Rejected:* Committing just before the send, because the send can fail and its text be dropped later, leaving an undelivered toggle in the DB.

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
- **Lock ordering & deadlock safety:** `LockBoardIncarnation` is non-reentrant. Apply staged actions outside the runner and inbox locks (`c.mu`, `c.wmu`, `d.inboxMu`). The board store's own `whiteboardSlot.mu` is different: `useDirectoryQuiet` runs its callback under it, and that callback is where the board mutation belongs (precedent: `UserCloseBoardTopic`, `agents-plugin-tool/internal/mcp/dashboard_board_close.go#L15-L31`). Open the board first, then check the send-time incarnation inside the callback (precedent: `UserCloseTopic`, `agents-plugin-tool/internal/wswhiteboard/user_close.go#L28-L46`). Taking `LockBoardIncarnation` before opening the board self-deadlocks, and checking before the board is open in this process fails closed and drops valid actions on startup replay. Refresh with `Index.Reread` afterwards.
- **Pre-router bypass:** Messages carrying staged actions must be ineligible for pre-router shortcutting (`routeCandidate`/`directLead` and defense-in-depth in `wsagent/router.go` / `router_board.go`) so the Lead always receives the transition turn.
- **Executor isolation:** Rubber-stamp bounce-back notices must never appear in executor-visible `out.Info` on sidecar writes; route them strictly through `LeadNudges` -> `whiteboard.execute` `info` so the executor cannot act on them.
- **Zero emoji fallbacks:** All header and composer icons must be crisp inline SVGs matching existing sprite stroke/visual weight.

## Prior Art

- `item_holds` (`agents-plugin-tool/internal/wswhiteboard/board_db_holds.go`, `agents-plugin-tool/internal/wsdashboard/board_hold_route.go`) and `topic_hygiene` (`board_db_hygiene.go`, `topic_snooze.go`) for T0 SQLite side tables, `holdRev` memo invalidation, and `d.index.Reread` refresh without advancing `Revision`.
- `closeRequest` staged composer chip (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer.js`, `dashboard-composer-send.js`, `wsinbox.Entry.Text()`) and `heldAnswer` restore (`wsdashboard/inbox_routes.go`) for staged composer payloads and Cancel-held restoration. The chip, draft, restore, and outbox code exists, but `addCloseRequest` has had no production caller since `c4a488d6b7`, so there is no live trigger or whiteboard-to-composer bridge to copy.
- `LeadNudges` forwarding (`agents-plugin-tool/internal/mcp/whiteboard_execute_apply.go`, `whiteboard_execute_nudges.go`, `whiteboard_execute_result.go`) for Lead-only diagnostic delivery out of executor sight.
- Approved v3 interactive reference mockup: `ai-docs/assets/mockups/261228/wb-rubber-stamp-toggle/index.html` (and `styles.css`, `app.js`, `mock-api.js`).

## Prior Decisions

- f23a9e2a1e (2026-12-02, commit): "The bug treated drained/ as proof of delivery although non-durable dispatch and failed steering retain unsent text in Record.Queued." — bearing: constrains
- 45d5b6bfcb (2026-12-25, commit): "Sidecar/executor success response now prints one "info: <line>" per structural warning only (not stale/transition nudges)" — bearing: constrains
- 90bfefced0 (2026-12-26, commit): "receipts and user_at writes never move the board generation or Revision()" — bearing: supports
- bcafc98125 (2026-12-09, commit): "Use a Type 2 additive SQLite side table without bumping schema version so old schema-1 readers/writers preserve existing count_policy and open_ask_ids behavior." — bearing: supports
- 261105-feat-whiteboard-lead-confirmed-status (2026-11-10, Resolution): "Superseded by the whiteboard `assumed` answer status (`wb:answer assumed="true"`), which records a lead's reading of a vague reply as a settled, vetoable row." — bearing: supports
- 18cd928b5f (2026-12-10, `whiteboard.md` text added by the commit): "This does not satisfy Approval Protocol asks, ship/merge/destructive approvals, or ticket Open Decision Queue confirmation" — bearing: contradiction-candidate (superseded in part by `(10001)`)

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wsinbox, wsagent, wsdashboard, wswhiteboard, mcp, wsi18n, agents-plugin-wsflow/rsrc |
| scope.surface | cross-module | StagedActions crosses wsdashboard HTTP, wsinbox, wsagent and the board store |
| scope.new_public_symbol | yes | StagedAction; rubber_stamp field on board_index topics |
| scope.new_type_contract | yes | StagedAction; topic_rubber_stamp table |
| scope.test_surface | existing | wsinbox/close_requests_test.go, mcp/dashboard_inbox_test.go, wsagent/compaction_cap_fence_test.go, wsdashboard/cards_browser_test.go |
| complexity.reuse_points | confirmed | item_holds side table, UserCloseTopic, LeadNudges, closeRequest draft and outbox code |
| complexity.side_effect_risk | high | delivery paths of every hosted conversation change |
| risk.correctness | high | a wrong commit point applies a toggle the agent never received |
| risk.fit | moderate | runner to board store needs a new seam across packages |
| risk.test | moderate | crash replay and lock ordering need race coverage |
| risk.security_or_contract | moderate | flag widens autonomous approval; additive wire and SQLite surfaces |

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
   - Every explicit field copier must carry `StagedActions`: `messageRequest.entry()`, `StagedMessage.Entry()` (`wsinbox/router.go`), `Normalize` (builds its output field by field, plus its emptiness and command checks), `sendCommand` (`wsdashboard/inbox_routes.go`), `HeldView` (`wsdashboard/pageview_inbox.go`, `pageview_inbox_parse.go`), and `heldAnswer` restore (serving Cancel and Interrupt). `bodyText()` (`wsinbox/inbox.go`) decides emptiness for `Text()`. Cron entries are text-only and `messageAck` echoes no payload, so neither carries the field.
   - The board-incarnation gates must also count staged actions as a board link: `boardLinks()` (`wsdashboard/router_http.go`) and the steer / steer-all checks (`wsdashboard/inbox_routes.go`).
   - `wsinbox.Entry.Text()` must render a concise human/agent-readable line for each staged action (e.g. saying the user requested rubber-stamp ON, or a return to manual OFF) so action-only sends with an empty user text body are never treated as empty or dropped before a turn opens. The line follows `(10007)`: it reports a request, not a result.
   - Send rejects a malformed action (unknown `Kind`, empty `Topic`, nil `On`) with a 4xx.
   - Pre-router admission (`routeCandidate`/`directLead`, plus defense-in-depth in `wsagent/router.go` and `router_board.go`) must reject messages with non-empty `StagedActions` so they always wake the Lead.

2. **Delivery-time commit seam (exact durability mechanism settled via `(9971)`):**
   - Actions commit **when the harness accepts the input** (`(10004)`)—never on HTTP Send acceptance, and never on Cancel or Interrupt. The commit runs as soon as acceptance is known. A `board_index` read that lands before it still shows the old state, which is safe because `(10007)` requires the marker only for ON.
   - A transport without `confirmSteer` has no delivery receipt; a successful write counts as acceptance there.
   - Cover all live delivery paths: `kickInput` (durable and non-durable), `steer`, `steerDurableInbox` (including the resume call with no process), `steerWorker`, and the MCP `dashboard_inbox.go` drain, plus startup/index replay for crash recovery. Locking follows `## Constraints`.
   - The compaction cap-abort fence (`applyCapAbortFence`, `wsagent/compaction_cap_fence.go`) drains and drops entries without opening a turn, so it is not a delivery path and must never commit an action.
   - Claiming is not delivery: after a claim, `kickInput` can return early, and a failed send keeps only `QueuedInput` text, which has no action field and needs the persisted link below.
   - Persist the inbox entry ID for undelivered text; today `QueuedInput.inboxIDs` is process-local. Follow the existing top-level queue stamp, because older writers rebuild nested queue and steer structs and lose new fields. Startup replay skips a marker whose text is still undelivered in any store: `Record.Queued`, `DurableSteers`, confirmed native steers (`applySteeredRecord`), and requeued steers in `Record.Reports`; and any path that drops queued text discards its marker.
   - An action that cannot be applied (stale incarnation, missing or closed topic, store error) leaves the flag unchanged and never turns it ON. `(10009)` says which markers are discarded or retried and which page-state field reports the failure.
   - Check the captured board incarnation token at apply time and drop stale actions cleanly; apply idempotently using desired state `{topic, on}`. `useDirectoryQuiet` is unexported in package `mcp` and `Index.Reread` belongs to `wsdashboard`, so the runner reaches them through a source interface or runner hook (precedent: `BoardHoldSource`, `wsdashboard/board_hold_route.go`).

3. **T0 persistence & `board_index` projection (exact table shape settled via `(9970)`):**
   - Store per-topic rubber-stamp state (enabled flag + standing attribution quote for post-compaction / later-turn `<wb:answer assumed="true">` auditability, defined in `(10005)`) without bumping `schema_version` or mutating `TopicDoc`.
   - Clones / `LoadArchive` reset rubber-stamp safely to `OFF`, and closing a topic clears it in the same transaction, as snoozes are cleared (`clearClosedSnoozesLocked`, `wswhiteboard/topic_snooze.go`). Board load also prunes rows of closed topics, because an older binary closes a topic without clearing its row.
   - `whiteboard.query` topic output gains an additive line with the standing quote while the flag is ON.
   - Expose additive `rubber_stamp?: boolean` (`omitempty`) on JSON `board_index` topic entries and `[rubber-stamp]` next to `[state]` in text `board_index` (memo invalidated on flag transition like `holdRev`). Both JSON topic types carry it (`boardIndexTopic`, `boardIndexTopicSummary` in `mcp/whiteboard_index.go`), and both budgets count it: `indexTopicCost` (`wswhiteboard/board_index.go`) and the JSON/text codecs in `mcp/whiteboard_index.go`. Regenerate `tools_generated.go` only if `toolsot` text changes; the `board_index` fields are not in the generated schemas.

4. **Schema-free Lead-only bounce-back & canonical `wsflow` rules:**
   - When `whiteboard.update` adds a new `policy`, `technical`, or `announced` ask on a topic with rubber-stamp enabled (`(10006)`), append a bounce-back notice, including the standing quote, to `LeadNudges` (read by `whiteboard.execute`) and to `Info` (the only field a direct Lead `whiteboard.update` prints), as the stale and transition nudges do in `wswhiteboard/store_apply.go`. Never add it to `StructuralWarnings` or `Warnings`, which sidecar results print to the executor. Sidecar results never print `Info`, so the executor does not see the notice there, and the `Env.SkipLeadNudges` gate applies as `(9986)` says.
   - Update canonical `agents-plugin-wsflow/rsrc/` manuals/playbooks (`lead-workflow-manual/whiteboard-execute.md`, `vanilla-whiteboard-execute.md`, `vanilla-whiteboard.md`, `whiteboard/whiteboard.md`, `whiteboard-executor/whiteboard-executor.md`, `ticket-section.md`):
     - Executor invariant: never self-answer or autonomously approve asks on a rubber-stamp topic; relay/bounce back to the Lead. Extend its allowed-quote rule so the standing quote counts when the Lead supplies it or explicitly tells the executor to use the stored one (`(10008)`).
     - Lead rules: on a rubber-stamp topic, resolve low-risk decisions autonomously with a 1–2 line audit summary (`(9945)`), including asks already open at ON (`(10003)`) and low-risk ticket queue items, promotion to `ready/`, and merge (`(10001)`), always escalate hard safety exclusions (`(9944)`: Ship Final Gate, destructive/irreversible actions, T3 compatibility boundaries, Approval Protocol) and genuine high-risk trade-offs, keep merged topics in `awaiting-confirmation` with a final `[check]` (`(9945)`), note reversibility by toggling OFF, and stop at once on a delivered OFF request (`(10007)`).
     - Give every existing explicit-confirmation rule an exception for rubber-stamp topics that matches `(10001)`; the rules stay unchanged everywhere else. They are in the `whiteboard/whiteboard.md` lead-only block, `lead-workflow-manual/whiteboard-execute.md`, the "never guess" lines of both `vanilla-whiteboard*.md` files, and `ticket-section.md` (confirmed decisions only, Open Decision Queue acknowledgement, and the promotion ask). Check `wsflow-asking-and-discussion.md` and `ticket-handler/ticket-handler.md` for the same conflict: the handler takes the Lead's digest as confirmation, so it may need no change.
   - Regenerate embedded assets with `python3 agents-plugin-tool/scripts/generate-package-assets.py` and verify `--check`.
   - Record Compatibility Ledger Row `139` (T0 Transparent vs `v0.57.0`) in `ai-docs/manuals/release-compatibility.md`. It covers the inbox field, the side table, the `board_index` marker, the `whiteboard.query` line, the page-state failure field, and the persisted inbox-ID stamp, including what an older binary drops when it rewrites a record. Note one limit: a topic closed and reopened entirely on an older binary comes back ON.

#### Phase 1 Verification
- Go unit & `-race` tests covering: desired-state idempotency, empty-text action-only send, held outbox Cancel/Interrupt leaving DB untouched and restoring actions, atomic delivery-time apply on idle kick / busy steer / durable steer / MCP drain / crash replay, no apply when the cap-abort fence drops the entry, exactly one apply after a failed send is retried, stale incarnation drop, pre-router bypass, clone/`LoadArchive` reset to OFF, close clearing the flag and reopen staying OFF, no apply on a closed topic, no commit before the harness accepts the input, `board_index` JSON/text marker & memo invalidation, `LeadNudges` isolation from executor-visible results, bounce-back on `policy` / `technical` / `announced` asks but not on `check`, malformed-action rejection, an unapplied action leaving the flag unchanged, a store error discarding ON but retrying OFF, an accepted OFF waiting for retry hiding the marker and quote and retrying at the next inbox pass and board open, a newer action replacing a pending marker only once accepted (a dropped ON leaves a pending OFF in place), the page-state failure field, replay skipping a marker whose text is still undelivered in each store, load pruning rows of closed topics, the executor using the stored quote only on explicit instruction in sidecar mode, and the standing quote (typed body, capsule-only fallback, replace on ON, delete on OFF, returned by `whiteboard.query`).
- `TestToolsGeneratedFreshness`, `TestToolsGoldenParity`, `TestWindowsTestStaticGuards`, `whiteboard_sidecar_prompt_test.go`, and `generate-package-assets.py --check`.

### Result (f0fea33802) - 2026-12-28

- Staged composer actions now travel with the inbox entry, bypass routing shortcuts and commit only at harness acceptance or the return of an MCP drain. The runner preserves links through queued inputs, steers and reports. Cancel, Interrupt and cap-abort never approve anything.
- A per-topic SQLite row stores the standing quote and ON entry receipt. Close, copy and archive load clear the permission. A pending OFF hides its topic from the Lead. Unreadable accepted journals withhold approval across that board until reconciled. An OFF always revokes, even if late. An older ON cannot overwrite newer settled state. When a prior ON might already have committed, replay checks the receipt and reports an unconfirmed result if the board is unavailable.
- The board index, query and Lead-only notices reflect active authority. The seven canonical workflow files stop at a delivered OFF, keep the executor from deciding, and require user confirmation for hard boundaries and the final post-merge check. Review clarified (10007). A Lead using the executor must see the `board_index` marker. A direct Lead receives no such index and must verify `rubber_stamp: on` in the server-projected topic header of a fresh `whiteboard.query`. Both paths use the same pending OFF and unreadable journal masks. Neither the request nor a quote alone proves ON.
- **Compatibility** is T0 against v0.57.0, recorded in ledger row 140, with 141 next (139 was reassigned to v0.57.1). The Phase 1 plan's line 167 missed that ws-toolgen reads both Go topic return types. Regenerating tools_generated.go added exactly 48 bytes to whiteboard.execute return metadata, with two optional rubber_stamp fields. No input schema, toolsot or parity baseline changed.
- **Limits** include close and reopen entirely on an old binary retaining an ON row, and a crash or restart before an unavailable journal stores an accepted action losing in-memory recovery state.
- **Verification** on wsl-build included the frontend and Go builds, vet, generated package check, harness fixtures and tool freshness and parity, all six static guards, 1,436 inbox/board tests (six optional historical/fixture skips), 245 selected integration tests and 800 targeted race runs across five packages at GOMAXPROCS=2 and count=5. After the direct Lead repair, 22 static and prompt checks and 43 targeted race tests passed without skips. The local Git metadata guard passed all 11 checks. No code warnings. Each remote connection issued one SSH key-exchange warning.
- **I/O** by code inspection relative to the base. The idle MCP drain adds zero file reads and the page fingerprint uses resident state. A conversation start adds one prepared-directory check. Board open adds one table read and an accepted-directory check. An explicit successful ON adds one marker publication, two fence publications, one marker rename and removal, and a SQLite commit. The scanner-equipped Windows baseline was outside the assigned WSL lane and WSL had no strace, so measured before/after counts and latency remain unavailable.
- **Execution note** One journal contributor ran local Go vet and dependency listing despite the remote-only direction. The Lead was notified. The integrated Go results above came from WSL.
- **Review** Four independent large reviewers covered 100b70007af7..f789d066d03f. Follow-ups concern sharing the atomic file writer, consolidating failure reason constants, distinguishing two test names, and exercising cmd wiring and owner-less drains end to end. The direct Lead correction cleared a fresh correctness review over f789d066d03f..f0fea33802.

### Phase 2: Whiteboard Topic Header Toggle and Reusable Layout 3 Composer Capsule UI

Wire the dashboard composer and whiteboard topic header UI to Phase 1's reusable staged-action contract, matching the approved v3 interactive mockup `ai-docs/assets/mockups/261228/wb-rubber-stamp-toggle/index.html` faithfully in both Dark and Light themes.

#### UI & Interaction Contract
1. **Topic-card header button (`wswhiteboard/assets/page.tmpl`, CSS, JS):**
   - Action order: `Edit -> Rubber-Stamp -> Hold -> Close`. `Edit` is the shipped topic-note pen (`.tnote-toggle`); the dashboard also inserts pin, maximize, and minimize before it, and those stay where they are.
   - First check whether any whiteboard page renders topic headers without a composer; the toggle stays hidden there (`(9985)`).
   - No stamp, spark, or unplug symbol exists in either `sprite.svg`; add them. The mockup's `--rs-*` colors need canonical light/dark token definitions.
   - Button state must survive in-place board patching, which special-cases `.wb-topic-hold` attributes today (`wswhiteboard/assets/pill.js`).
   - **Family B** single centered solid stamp icon with **S3->S2 kinetic solid transition** (`-18deg` tilted solid S3 when `OFF`/`Staged OFF` <-> `0deg` seated/stamped solid S2 when `Staged ON`/`Held ON`/`Committed ON`; smooth CSS transition on in-place DOM updates; warm lit highlight when `Committed ON`, dashed ring when staged, warm for ON and muted rose for OFF; dotted ring when held, amber for ON and neutral for OFF). `Held OFF` uses the tilted pose.
   - Active `Committed ON` topic card shows the `'자율 승인'` tonal pill (1px inset ring and lit dot), the 3px warm left accent bar, and the 8% warm header tint (`(9959)=a`, `(9984)=a`), cleared immediately when `OFF` commits.
   - Clicking the toggle stages the opposite desired state `{kind: "topic_rubber_stamp", topic, on}` into the dashboard composer over the `(9985)` event bridge; re-clicking before Send or removing the composer capsule unstages cleanly as a pure no-op; if an action for that topic is already in the held outbox bubble, surface a clear non-destructive notice instead of duplicating or mutating DB.
2. **Reusable Layout 3 staged-action composer capsule (`wsdashboard/assets/dashboard-composer*.js`, drafts/restore/outbox CSS & JS):**
   - Literal capsule grammar (`(9960)=a`): `[icon | action badge] <topic title> [×]` rendered alongside existing answer pills:
     - Enable: `[flat solid S2 + 3-ray lit spark | 자율 승인 ON] <topic title> [×]`
     - Disable: `[tilted solid S3 + 2-prong unplugged mark | 수동 복귀] <topic title> [×]`
   - Integrates cleanly with every composer emptiness gate so a capsule-only message sends (the early return in `dashboard-composer-send.js`, `composerHasDraft`, and `cexecAttached` in `dashboard-composer-exec.js`), with the draft store (`dashboard-drafts-store.js`, `dashboard-drafts-recovery.js`), clear on Send, rollback on transport failure, draft persistence/recovery, composer restore, and held outbox bubble display + Cancel restore.
   - When the page state reports a failed apply (`(10009)`), show one localized `WsToast` "not applied" notice per entry ID and return the toggle to its committed state; a pending OFF retry says it will be retried.
   - All user-facing labels, tooltips, and notices localized via `wsi18n` (matching existing Korean/English/other supported UI locales).

#### Phase 2 Verification
- Fast quantitative frontend gates per `ai-docs/manuals/live-ui-workflow.md` and `frontend-fast-verify-policy-20261213`: `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, `generate-package-assets.py`, `internal/frontendcontract`, and targeted untagged Go tests.
- Targeted browser tests (`go test -tags browser -run ...` only; never unfiltered) verifying: toggle stage -> re-click pure no-op -> empty-text Send in Idle commits ON (pill + 3px left bar + `S2` lit) -> Busy Send holds in outbox with DB unchanged -> Cancel restores capsule with zero DB mutation -> delivery commits ON atomically -> stage OFF -> delivery returns to `S3` tilted OFF.
- Targeted tests also cover draft recovery, rollback on transport failure, the notice for a click while the same topic's action is held, the "not applied" notice, the toggle hidden on closed topics and where no composer is registered, enabled at zero asks, and `wsi18n` key parity across all 11 UI locales.
- **Side-by-side visual verification:** Capture real rendered Dark and Light screenshots of the topic header (OFF / Staged ON / Held / Committed ON / Staged OFF) and composer Layout 3 capsules and compare side-by-side against `ai-docs/assets/mockups/261228/wb-rubber-stamp-toggle/index.html`.

### Result (0091b8982b) - 2026-12-28

- Topic cards now show the committed permission from the board view, including in-place patches and topic history. The header keeps its pen, stamp, Hold and Close order. Compact and saved pages can render topic headers without a composer. The stamp stays hidden until the matching composer registers and remains hidden on closed topics. Zero-ask open topics can use it.
- Staging or removing a Layout 3 capsule is local. Send passes only the action kind, topic and boolean choice alongside the board incarnation. Drafts, rollback, cancel and session changes retain local titles without moving authority to another board. Held actions leave the committed state alone. The UI reports a held duplicate and shows one localized failure message per entry during the page session, including an OFF retry. All 11 locale tables include the new labels.
- **Visual comparison** on WSL Chromium with ANGLE D3D12 (NVIDIA GeForce RTX 5080) matched the v3 mockup at `ai-docs/assets/mockups/261228/wb-rubber-stamp-toggle/index.html`. The dark and light contact sheets in `agents-plugin-tool/frontend/node_modules/.cache/stamp-p2/agents-plugin-tool/stamp-comparison/` show OFF, staged ON, held ON, committed ON, staged OFF and held OFF side by side. The stamp, rings, pill, tint, 3px accent and composer badges match. The wider dashboard retains pin and expand, omits the sample ETA and disables Hold on the zero-ask fixture.
- **Verification** on wsl-build passed package generation and freshness, the 107-bundle frontend build, `npm run --prefix frontend verify`, 66 frontend contract and locale tests, six static and generator checks, 83 focused UI and backend tests, ten tagged composer tests and `TestBoardRubberStampBrowser` in both themes. The browser fixture used an isolated inbox and SQLite board, exercised real Send and Cancel and checked transaction counts at acceptance. After the test-only fixture landed, a repeat of frontend verification stopped with exit 143. The changed files then passed tagged vet, Go and JS wait ratchets, the frontend source contract and Windows static guards. Each remote invocation reported one SSH key exchange warning. Two unchanged bundles triggered esbuild size flags.
- **Additional checks** outside the normal Node suite found the same 25 failures and one skip in 12 standalone files on the candidate and the original dashboard, whiteboard and locale inputs at 100b70007af7. The comparison used a temporary copy with those 54 file changes reversed (exec_slush-antivirus-irritate).
- **Omitted** The extra legacy `TestTopicHeaderHoverBrowser` and `TestStandaloneTopicFoldBrowser` checks have no result. The WSL connection dropped at 06:57 UTC after tagged vet passed, and the one approved retry lost SSH before starting. Home Main accepted this omission. The required GPU test had already passed in both themes.
- **Review** Phase 1 full review covered `100b70007af7..f789d066d03f` (correctness 33e23d44, fit 257c8b86, tests 04ce85b4 and performance 84918f95). The fresh correctness review e3afd881 cleared the direct Lead repair over `f789d066d03f..f0fea3380252`. All four large reviewers recorded clean receipts for `f0fea3380252..0091b8982b75` (correctness c7ea9f31, fit 1151c22d, tests 3b694e0b and performance cb4a8e36). The two stages give full review coverage through `0091b8982b75bef682011fa2f6674d7e0708da7d`. No Critical or Important findings remain.
- **Minor follow-ups** A draft that restores before composer registration on an in-place session swap could lack its capsule until the next chip render, while the header shows the staged state and Send includes it. This ordering was identified by inspection and was not reproduced. Reloading can show an outstanding failure again. An unreadable marker can produce a notice with an empty topic prefix. The test reviewer identified gaps for the committed JSON client patch, default-suite registration of the in-place button identity test and the unanswered outbox label. The fit reviewer suggested simpler composer hooks, a dedicated stamp test suite, documentation of the CSS token family and clearer wording around the in-place patch in pill.js.
