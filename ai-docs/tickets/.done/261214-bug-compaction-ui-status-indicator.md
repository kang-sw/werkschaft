---
title: 선퇴역 압축 중 세션 UI '중단됨' 오인 및 원격채팅·Companion 연쇄 오판 수정
review:
  design: pending
  completeness: pending
related:
  261213-feat-compaction-medium-lever-and-transcript-search: related (Track 2 retire-first compaction)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: f4df57316a61037f
sage-review-completeness-reviewed: f4df57316a61037f
completed: 2026-12-14
---

# Fix Retire-First Compaction UI Stopped Misreporting and Mobile/Companion Fallout

## Background

Hosted sessions using `ws`-managed compaction on external harnesses (`AGY/ACP`, `Claude`, `Codex`) run a retire-first rotation (`retiresFirst` in `internal/wsagent/compaction.go`): `startPooledRotation` calls `retireBeforeSummary`, which terminates the harness process and holder before launching the off-loop summarizer (up to 30s response start + 600s inference). During that entire summarizer window:

1. `writeRegistration()` sees `HostPID == 0 && !c.spawning` and records `reg.HostStopped = true` along with holder exit metadata.
2. Although in-memory `c.cmpActive` (`State.Compacting`) is `true`, `wslive.KindCompact` (`CompactStart`) is not emitted until `finishExternalSessionRotation` *after* the summarizer finishes (immediately followed by `CompactEnd`), and `publishCompaction` only wakes parent-watched workers (`Parent != nil`), never lead dashboard SSE subscribers.
3. `wsdashboard.AgentSessionMeta` lacks a `Compacting` field, `DeriveSessionLifecycle` maps `HostStopped` to `SessionStopped` / `SessionAsleep`, and `railRow` / `railRowHover` / `sessionHover` / `buildSessionView` / `buildIndexView` suppress live `wslive.Snapshot` activity behind `HostStopped` / `.Exit` / `.Stopped()`.

As a result, the dashboard renders `중단됨` (`head.stopped`) or `중지됨` (`hostexit.stopped`) across the sidebar rail (`rrow`), hover card (`rhc-pill`), index (`srow`), and chat header (`r-head`) while `r-convlive` shows no compaction indicator—leading users to think the holder crashed. The same missing compaction signal also causes three secondary regressions during retire-first compaction:

- **Mobile / Remote Chat:** `remoteSessionDirectory.entryWithOwners` (`remote_chat_routes.go`) classifies the session as `stopped` (Go side: `entryWithOwners` sets `state, status := "stopped", "stopped"` at `agents-plugin-tool/internal/wsdashboard/remote_chat_routes.go#L127-L133` when `s.Lifecycle == SessionStopped || !s.Live`; the `archived_stopped` / `read_only` / `"Session is unavailable"` strings are not in Go but in `agents-plugin-tool/frontend/src/remote-chat/broker.ts`, `broker-members.ts`), even though `Runner.Send` cleanly queues messages in `c.inbox` until rotation finishes.
- **Companion Relay:** `sessionInactive()` (`dashboard-companion-relay.js`) treats the session as dead/inactive because of `.ended-chip` or `data-process-running="0"`.
- **Companion Messenger Brain:** `syncBrainControls` (`dashboard-companion-messenger-control.js`) renders `"Stopped"` whenever `!st?.process`, even while Brain is compacting.

Separately, Korean rail activity copy (`rail.act.compacting` = `"컴팩션 중"`) drifts from the rest of the UI (`phase.compacting`, `js.hud.compacting`, `js.overview.agents.state.compacting` = `"압축 중"`).

## Decisions

- **(2897)=a, (2898)=a — Unified scope (Dashboard Main UI + 3 Secondary Surfaces):** Fix all main dashboard surfaces (`rail` / `rrow`, hover `rhc-pill`, `/` index `srow`, chat header `r-head`, live activity `r-convlive`, agent tree `r-tree`) AND the three coupled fallout bugs (Mobile/Remote Chat `archived_stopped`/`read_only` blocking, Companion Relay `sessionInactive`, and Companion Messenger Brain `"Stopped"`) together in one ticket rather than splitting secondary surfaces into a follow-up.
  - *Rejected:* Main dashboard only with separate follow-up for Mobile/Remote Chat and Companion (causes duplicate plumbing and leaves users blocked from sending messages on mobile during compaction).
- **(2899)=ok — In-memory `AgentSessionMeta.Compacting` + early `wslive` `CompactStart` (Compatibility Tier: T0):**
  - Expose `Compacting bool` in RAM on `wsdashboard.AgentSessionMeta` (populated from `wsagent.Runner.SessionMeta`: `!closed && c.cmpActive`), emit `wslive.KindCompact` (`CompactStart`) *before* `retireBeforeSummary` (deduplicated in `finishExternalSessionRotation`, with guaranteed `CompactEnd` on completion and `CompactFailed` on abort/error/defer/interrupt), and wake dashboard SSE immediately (`liveDep` via `slot.Publish` plus lead state-change notification so `r-head`, `rail`, `hover`, `/`, `r-convlive`, and `r-tree` update immediately without disk writes).
  - *Compatibility Tier (T0 — patch-allowed):* `AgentSessionMeta` is an in-process Go struct inside one daemon binary, and `wslive.KindCompact` / `PhaseCompacting` already exist. Neither `registration.json` (`wsdashboard/registry.go` `Registration`), `agent.json`, `SessionLifecycle` enum strings, MCP tool schemas, nor `/mcp` hello change. Keeping compacting RAM-only avoids crash-stuck disk state: on daemon restart, in-memory state resets cleanly and `restorePendingCompaction` re-arms `c.compactPending` only when an interrupted retired rotation resumes.
  - *Rejected:*
    - Adding `SessionCompacting = "compacting"` to `SessionLifecycle` (changes JSON enum values serialized on `wsagent.State.Lifecycle` and `AccountSlotConversation.Lifecycle`, and risks unhandled switch cases in `companionRosterStatus`, `squad.go`, and `session_archive_ladder.go` — T1/regression risk).
    - Persisting `HostExitReason = "compacting"` or a new field in `registration.json` (crash-stuck disk state; per `ai-docs/manuals/release-compatibility.md` Scenario Sheet Row 10, `wsdashboard/registry.go` whole-file rewrites strip unknown fields and older binaries map unknown `HostExitReason` back to `SessionStopped` `"중단됨"`).
- **(2900)=ok — UI Tokens, Korean Copy Unification, and Composer Behavior:**
  - Reuse existing `--wb-ph-compact` / `--wb-on-ph-compact` tokens and `.phase.compacting` / `.spin` patterns across `r-head`, `srow`, `rrow`, and hover `.rhc-pill` (adding `.rhc-pill.compact` styling using those tokens).
  - Unify `rail.act.compacting` in `agents-plugin-tool/internal/wsi18n/tables/ko.json` from `"컴팩션 중"` to `"압축 중"` to match `phase.compacting`, `js.hud.compacting`, and `js.overview.agents.state.compacting`.
  - Keep composer input queuing into `c.inbox` unchanged during compaction, and keep `#ibadge` (interrupt button in `dashboard-composer-status.js`) hidden during `compacting` so users do not accidentally cancel compaction.
- **(2902) — Brain compacting signal and label (technical, auto-confirmed from Sage review):** carry `compacting` on the existing JS `agent-state` postMessage relay (`dashboard-leads.js`) and label it with the existing `js.hud.compacting` key, over a new `wsdashboard` Brain status endpoint/field and a new `js.companion.messenger.process.compacting` key — `lead.st` already serializes `wsagent.State.compacting`, so no Go/HTTP contract is added (keeps T0), and reusing a key already present in all 11 locale tables avoids per-locale additions. Remote chat is fixed in Go `entryWithOwners` only, over changing `broker.ts` / `broker-members.ts` logic — the broker derives `read_only` purely from contact `status` / `turn_state` / `delivery_mode`.
  - *Rejected:* new Brain status endpoint field; new `js.companion.messenger.process.compacting` key; TS broker logic change.
- **(2901)=ok — Route:** Execute via `/lead-ticket` -> `/lead-run` in an isolated pooled worktree.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)
- Path note: ticket paths written as `internal/...` and `frontend/...` are rooted at `agents-plugin-tool/`.
- **Required manuals (read before editing matching paths per `AGENTS.md` `### Implementation Conventions`):**
  - `ai-docs/manuals/release-compatibility.md` (T0 invariant: zero schema/enum/wire breaks on `registration.json`, `SessionLifecycle`, or MCP tools)
  - `ai-docs/manuals/dashboard-style.md` (borderless Material tonal surface system; reuse canonical `--wb-ph-compact` / `--wb-on-ph-compact` tokens)
  - `ai-docs/manuals/frontend-authoring.md` (TypeScript authoring, bounded residency, lifecycle, `node agents-plugin-tool/frontend/build.mjs` build/parity)
  - `ai-docs/manuals/live-ui-workflow.md` (dashboard/whiteboard UI workflow guardrails)
  - `ai-docs/manuals/performance.md` (no extra disk I/O on hot poll/render paths; `AgentSessionMeta.Compacting` is RAM-only; `wslive` heartbeat stays in-memory when `!isDiskDirty()`)
  - `ai-docs/manuals/testing.md` (event-driven synchronization, zero `time.Sleep`, `TestTestwaitRatchet`, `-race` discipline)
  - `ai-docs/manuals/shipped-surface-boundary.md` (downstream-neutral i18n/UI copy)
- **Deliberately untouched scope:**
  - Do not change `registration.json` schema, `SessionLifecycle` enum values, or `HostExitReason` persisted values.
  - Preserve existing native/durable compaction paths (Claude `/compact`, Codex native, Werk durable where `c.proc != nil`) without regression.
  - Preserve existing `InProcessLive` staleness immunity (`KeepAliveInProcess()` in `startConvWithCursor` + `conv.loop()` heartbeat while `c.proc == nil`) and `Runner.Send` inbox queuing (`compaction.go` / `pooled_compaction.go`).
  - Inspect `HostMayRun` (`wsdashboard/registry.go` / `mcp/hosted_login.go`) during retire-first compaction: do not regress terminal takeover guards, and do not add disk fields to `registration.json`.

## Prior Decisions

- 628f0dca (2026-12-13, commit): "Owner (3757)=a settled Pure T0 compacting UI indicator and compaction turn-cut / held-mail continuation fixes." — bearing: supports
- 049c21d9 (2026-12-14, commit): "startPooledRotation then fixes the capture boundary on the actor, after retireBeforeSummary ... The summarizer goroutine runs readRotationSpan before the ladder" (261213-feat-compaction-medium-lever-and-transcript-search) — bearing: constrains
- d902b654 (2026-12-14, commit): "Retire-first rotation (wsagent compaction.go startPooledRotation -> stopProcess -> lifecycleProcess.Close) can run from the idle kick once the tuned threshold applies, closing the fake's events chan while the test goroutine emits" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wsagent, wsdashboard Go, assets .tmpl/.js/.css, ko.json, frontend/src/remote-chat |
| scope.surface | cross-module | wsagent.Runner.SessionMeta -> wsdashboard.AgentSessionMeta (runner_operations.go#L561, agent_sessions.go#L203) |
| scope.new_public_symbol | yes | AgentSessionMeta.Compacting; Go-exported field |
| scope.new_type_contract | yes | AgentSessionMeta.Compacting bool (in-process Go); `compacting` field on the JS-only `agent-state` postMessage relay (dashboard-leads.js#L15-L20), no Go/HTTP contract |
| scope.test_surface | existing | rail_test.go, rail_lifecycle_test.go, in_process_live_test.go, broker.test.ts; new cases added |
| complexity.reuse_points | confirmed | wsagent.State.Compacting (runner_conv_state.go#L164), wslive.KindCompact, RailActCompacting, --wb-ph-compact |
| complexity.side_effect_risk | high | CompactStart emission ordering around retireBeforeSummary and cmpActive transitions (compaction.go#L2451-L2456) |
| risk.correctness | high | CompactStart/End/Failed pairing across abort, defer, interrupt paths |
| risk.fit | moderate | rail/hover/index/head templates plus 3 secondary surfaces in one phase |
| risk.test | high | -race wsagent/wsdashboard suites, browser JS paths, restore ordering |
| risk.security_or_contract | moderate | RAM-only T0 claim; remote-chat send gating and HostMayRun guards |

## Phases

### Phase 1: Propagate retire-first compaction state across wsagent, wsdashboard, mobile/remote chat, and Companion

Checkpoint: land steps 1–2 (backend state + emission) with the `internal/wsagent` verification cases green before starting steps 3–5, which consume `AgentSessionMeta.Compacting` and the early `PhaseCompacting` snapshot.

#### Backend (`internal/wsagent`, `internal/wslive`, `internal/wsdashboard`)
1. **Expose `Compacting` from runner RAM to dashboard:**
   - Add `Compacting bool` to `wsdashboard.AgentSessionMeta` (`internal/wsdashboard/agent_sessions.go`), populated by `wsagent.Runner.SessionMeta` (`internal/wsagent/runner_operations.go`) from `!closed && c.cmpActive`.
2. **Emit `CompactStart` before `retireBeforeSummary` and wake dashboard SSE:**
   - In `startPooledRotation` (`internal/wsagent/pooled_compaction.go`) and any retire-first `rotateExternalSession` path (`internal/wsagent/compaction.go`), emit `wslive.KindCompact` (`CompactStart`) *before* `retireBeforeSummary` terminates the harness/holder.
   - Current emission sites (verified): on the retire-first path the only `CompactStart` is `compaction.go#L1694` inside `finishExternalSessionRotation`, reached from `pooled_compaction.go#L600` after the off-loop summarizer and from `compaction.go#L1594` on the synchronous path; `compaction.go#L1242` is the native `/compact` command path (`sendStandalonePrompt`) and is out of scope. `startPooledRotation` calls `retireBeforeSummary` at `pooled_compaction.go#L491-L496`, then sets `c.compactCommand = true` at `#L509`.
   - Placement constraint: `compactEvent` (`compaction.go#L2290-L2294`) cancels any non-nil `c.summaryPending`, so the early `CompactStart` must run before `retireBeforeSummary` (`pooled_compaction.go#L491-L496`) and therefore before `c.summaryPending = p` (`#L507`) and `captureRotationBound`; emitting it later would supersede the rotation's own summary (constrains per `049c21d9`). Place it inside `if retired { ... }` immediately before `c.retireBeforeSummary` (`pooled_compaction.go#L492-L493`) and set the per-rotation dedup flag there too — not before the `return nil` early exit at `#L450` (the caller then falls through to the synchronous path and `finishExternalSessionRotation` would emit a second `CompactStart`), and not when `retired == false` (the old holder is still alive, and setting `c.compacting` for the whole summarizer window would change how its events are handled at `runner_events.go#L380` / `#L615`).
   - Once the early `CompactStart` sets `c.compacting`, these exits currently skip `CompactEnd`/`CompactFailed` and must emit `CompactFailed` (and run `publishCompaction` so `c.cmpActive` clears) explicitly: the `retireBeforeSummary` error return (`pooled_compaction.go#L493-L494`), the quit abort (`#L575-L578`), the closed/quitting/superseded-non-retired abort (`#L585-L591`, which today clears only `compactCommand`), and `finishExternalSessionRotation` failing before `started = true` (`compaction.go#L1682-L1691`). `stopProcess` and `processExitedWithoutRecovery` return early while `retiredSummaryPending()` holds, so they will not emit `CompactFailed` on this path.
   - Guard `finishExternalSessionRotation` against emitting a duplicate `CompactStart` when already active — key the dedup on a per-rotation "early start already emitted" flag (e.g. on `externalRotationInput` / `pendingRotation`), not on `c.compacting`, so a native auto-compaction cannot suppress the synchronous path's `CompactStart` — while ensuring every completion path emits `CompactEnd` and every abort/error/defer/interrupt path emits `CompactFailed` and clears `c.cmpActive`.
   - Ensure lead `c.cmpActive` transitions wake dashboard SSE consumers (`liveDep` via `slot.Publish` and `c.changed(false)` / `r.notify` as appropriate) so `r-head`, `rail`, `hover`, `/`, `r-convlive`, and `r-tree` update immediately without requiring a file write.
3. **Prioritize `Compacting` ahead of `HostStopped` / `Lifecycle == "stopped"` / `.Exit` in dashboard views and templates:**
   - Thread `Compacting bool` (active only for hosted, non-archived, non-`pending_deletion` sessions) through `RailRow` (`pageview_rail_row.go`), `sessionHover` / `railRowHover` (`pageview_hover.go`, `pageview_rail_row.go`), `SessionView` (`pageview_session.go`), and index rows (`pageview_conversation.go`).
   - While `Compacting == true`, do NOT suppress live `wslive.Snapshot` / `PhaseCompacting` behind `reg.HostStopped`, `row.Exit`, `Stopped()`, or `Lifecycle == SessionStopped`:
     - **Sidebar rail (`rrow`, `r-notif-row`, `dashboard.tmpl`):** do not add `.stopped` styling or render `<span class="rstate">{{t "head.stopped"}}</span>` or mask `.rmsg`/`.ract` behind `.Exit`; keep `row.Working = true` and `row.ActStage = RailActCompacting` (also keeping `dashboard-remote-chat.js` rail drag handling consistent so compacting rows are not dropped as `.stopped`).
     - **Rail hover card (`rhc-pill`, `dashboard.tmpl` + `dashboard-rail-overlays.css`):** check `.Compacting` before `eq .Lifecycle "stopped"` and `.Stopped`, rendering `<span class="rhc-pill compact"><i class="rhc-dot"></i>{{t "phase.compacting"}}</span>` styled with `--wb-ph-compact` / `--wb-on-ph-compact`, and keep hover activity live (`Hover.Stale = false`).
     - **Index `/` (`srow`, `dashboard.tmpl`):** check `.Compacting` before `.Exit` and `eq .Lifecycle "stopped"`, rendering `{{template "phase" "compacting"}}`.
     - **Session header (`r-head`, `dashboard.tmpl`):** when `.Compacting`, render `<span class="phase compacting"><span class="spin"></span>{{t "phase.compacting"}}</span>` instead of `<span class="ended-chip">{{t "head.stopped"}}</span>`, hide `nolive` (`head.stores`), and expose `data-compacting="1"` on the same `#r-head .tph-id` element that carries `data-process-running` so client scripts do not infer a dead holder from `data-process-running="0"`.
     - **Live activity (`r-convlive`) and `r-tree`:** verify `Phase == "compacting"` renders the live compaction boundary badge (`phase.compacting`) and lead tree status throughout the entire retire-first summarizer window.
4. **Fix the 3 coupled secondary fallout surfaces:**
   - **Mobile / Remote Chat (logic: `internal/wsdashboard/remote_chat_routes.go`; regression tests only: `frontend/src/remote-chat/`):** when `meta.Compacting` is `true` on an open non-ended non-archived session, do NOT mark the room `stopped` / `archived_stopped` / `read_only: true` or reject sends with `"Session is unavailable"` (Go: `remote_chat_routes.go#L107-L133` stopped/status derivation; the `archived_stopped` / `Session is unavailable` strings live in `frontend/src/remote-chat/broker.ts` and `broker-members.ts`). Keep it writable in its active section with a compacting/working indicator (messages queue cleanly in `c.inbox` via `Runner.Send`).
     - Fix on the Go side only: `broker.ts#L337` and `broker-members.ts#L13` derive `archived_stopped` / `read_only` / `"Session is unavailable"` purely from contact `status`, `turn_state`, and `delivery_mode`. In `entryWithOwners`, a compacting session must not be `stopped` — including the `!s.Live`, `p.classify` → `wsremote.Stopped`, and `RemoteSessionWakeable` branches (`#L107-L121`) — so it reports `status: "active"` and `wsremote.AutoWake`, and `state = "busy"` (the existing working turn-state), set by a direct `meta.Compacting` check in `entryWithOwners` rather than relying on `remoteTurnState` (`#L232-L237`), whose `snapshots.lastKnown` file-cached snapshot can lag the in-memory `PhaseCompacting`. The push needs no new hook: the step 2 runner change notification reaches `notifyRemoteSession` via `agentChanged` → `sessionChanged` (`daemon_runtime.go#L23`). The TS broker needs only regression tests, no logic change.
     - Confirm a remote send to an `AutoWake` session during the retired summary goes through `Runner.Send` inbox queuing and does not trigger a wake/restart that races the rotation.
     - Verify the `notifyRemoteSession` directory/turn-state push (`remote_chat_routes.go#L239-L246`) fires on `Compacting` transitions so the mobile client updates without polling.
   - **Companion Relay (`internal/wsdashboard/assets/dashboard-companion-relay.js`):** update `sessionInactive()` so a compacting session (`data-compacting="1"` or active compacting badge) is NOT treated as dead/inactive while `data-process-running="0"`.
   - **Companion Messenger Brain (`internal/wsdashboard/assets/dashboard-companion-messenger-control.js` + `dashboard-leads.js`):** propagate Brain `compacting` state so `syncBrainControls` shows a compacting status rather than `"Stopped"` (`js.companion.messenger.process.stopped`) when `!st?.process` during retire-first compaction.
     - `S.brainAgentState` is fed only by the `agent-state` postMessage relay built in `dashboard-leads.js#L5-L20` from `lead.st` (serialized `wsagent.State`, which already carries `compacting` at `runner_state.go#L83`). Add `compacting: st ? !!st.compacting : !!(headEl && headEl.getAttribute("data-compacting") === "1")` to that payload (reusing the existing `headEl` = `#r-head .tph-id[data-process-running]` at `#L11`, so step 3 must put `data-compacting` on that same element), and force it `false` when `status` is `closed`/`handed_off` (`#L14`); no new `wsdashboard` endpoint or Go field.
     - Store it in `applyBrainAgentState` (`dashboard-companion-messenger-control.js#L348-L353`) and add a `compacting` state in `syncBrainControls` (`#L303-L314`) checked before `idle`/`stopped`, labeled with the existing `js.hud.compacting` key (present in all 11 `wsi18n/tables/*.json`) rather than a new `js.companion.messenger.process.compacting` key, to avoid adding a key to every locale table. Keep the stop button disabled while compacting (`#L328`).
5. **i18n Copy Unification:**
   - Update `rail.act.compacting` in `agents-plugin-tool/internal/wsi18n/tables/ko.json` from `"컴팩션 중"` to `"압축 중"`.

#### Verification
- **Go unit & integration tests (`-race`):**
  - `internal/wsagent`: test that retire-first rotation emits `CompactStart` *before* `retireBeforeSummary`, keeps `SessionMeta().Compacting == true` across the summarizer window, avoids duplicate `CompactStart`, emits `CompactEnd` on success and `CompactFailed` (clearing `Compacting`) on error/abort/interrupt, notifies lead SSE listeners on transitions, and queues `Runner.Send` messages cleanly during compaction.
  - `internal/wsdashboard`: test `railRow`, `railRowHover`, `sessionHover`, `buildSessionView`, `buildIndexView`, `remoteSessionDirectory`, and rendered HTML templates (`rrow`, `rhc-pill`, `srow`, `r-head`, `r-convlive`, `r-tree`) while `HostStopped == true && AgentSessionMeta.Compacting == true` (confirming `"압축 중"` / `compacting` renders, `"중단됨"` / `.ended-chip` / `archived_stopped` / `read_only` do not render, and reverting to stopped/asleep once `Compacting` clears).
  - `internal/wsagent` abort-path cases: each exit listed in step 2 (retire error, quit, closed/superseded, pre-`started` finish failure) emits `CompactFailed` and clears `SessionMeta().Compacting`; a native auto-compaction during the window does not suppress the synchronous path's `CompactStart`.
  - Companion JS tests: `frontend-compact-agent-state.test.js` asserts the `agent-state` payload carries `compacting`; `frontend-companion-messenger.test.js` asserts `syncBrainControls` renders the compacting label (not `Stopped`) for `{process: false, compacting: true}` and keeps stop disabled; relay `sessionInactive()` returns false for `data-compacting="1"` with `data-process-running="0"`.
  - Remote chat: Go `remoteSessionDirectory` test that a `HostStopped` + `Compacting` session yields `status: "active"`, `state: "busy"`, `AutoWake`; `broker.test.ts` asserts such a contact keeps the room in `section: "active"`, `read_only: false`, and send does not throw `"Session is unavailable"`.
  - Playwright/browser regression check if applicable for `dashboard-companion-relay.js`, `dashboard-companion-messenger-control.js`, and `frontend/src/remote-chat/`.
- **Frontend & static gates:**
  - `node agents-plugin-tool/frontend/build.mjs` (and TS typecheck / embedded asset parity checks).
  - `gofmt`, `go vet`, `GOOS=windows go vet`, `TestTestwaitRatchet`.
  - Heavy package `-race` suites via `ws/exec.locked` (without `lane`): `./internal/wsagent/...`, `./internal/wsdashboard/...`, `./internal/wslive/...`, `./internal/wsi18n/...`.

### Result (1b7bdbfb62) - 2026-12-14

Landed in `5a182ee861..1b7bdbfb62` on `impl/develop/dwarf-swoop-sixth`:

- **Backend (`5a182ee861`, `ee42880ad6`):**
  - `AgentSessionMeta.Compacting` is set from `!closed && c.cmpActive`. It stays RAM-only.
  - `startPooledRotation` emits `CompactStart` inside `if retired`, before `retireBeforeSummary`, and sets the per-rotation flag `externalRotationInput.earlyCompactStart`. This start goes to the live slot only, via the new `conv.applyRAM`, so the pooled-summary I/O budget is unchanged.
  - `finishExternalSessionRotation` emits its own start only when `!in.earlyCompactStart || !c.compacting`.
  - Each of these paths emits exactly one `CompactFailed` and clears `cmpActive`: retire error, quit abort, closed/quitting abort, and a finish failure before or after `started`. The helpers are `failEarlyCompactStart` and `failStartedRotation`.
  - `compactEvent(CompactFailed)` no longer clears a `Stage == retired` handoff during a daemon quit (`quitKeepsRetiredHandoff`), so a restart still completes the rotation.
  - `publishCompaction` calls `c.changed(false)` only when `cmpActive` flips.
- **Dashboard (`3c856dafb7`):**
  - New `Compacting` on `RailRow`, `SessionView` and `IndexRow`, gated by the `sessionCompacting` helper: hosted, live, not archived, not `pending_deletion`.
  - While compacting, `Exit` is masked, `Stopped()` is false, and the row has `Working` and `RailActCompacting`; this holds even when the snapshot lags.
  - Hover: `Stale` is false.
  - Templates: `rrow` gets no `.stopped` and no `rstate`. The hover shows `rhc-pill compact`. `srow` shows the compacting phase. `r-head` shows `phase compacting` plus a spinner, hides `nolive`, and sets `data-compacting="1"` on the `.tph-id[data-process-running]` span.
  - `sessionStamp` includes the compacting bit, so SSE re-renders on a flip.
  - New `.rhc-pill.compact` style, using `--wb-ph-compact` / `--wb-on-ph-compact`.
- **Secondary surfaces (`5145cac420`, `36d1ae6ee4`, `1b7bdbfb62`):**
  - Remote chat: in `entryWithOwners`, a hosted compacting session reports `active` / `busy` / `AutoWake` (Go only; `broker.ts` is unchanged).
  - Companion relay: `sessionInactive()` ignores `data-process-running="0"` while compacting.
  - `dashboard-leads.js` adds `compacting` to the `agent-state` payload.
  - Brain: `syncBrainControls` checks `compacting` before `running`/`idle`/`stopped` and labels it with `js.hud.compacting`. Stop is disabled and Interrupt is hidden while compacting.
  - `ko.json`: `rail.act.compacting` is now `"압축 중"`.

Verification:
- Static: `gofmt -l` on the changed Go files is clean apart from `pageview.go`. Its `activeChild` one-liner already fails gofmt at base `bf501292dd`, and no line this ticket added is affected.
- `go vet` and `GOOS=windows go vet` on wsagent, wsdashboard, wslive and wsi18n: ok, 0 warnings.
- `TestTestwaitRatchet`: ok.
- Frontend: `node frontend/build.mjs` built 74 bundles with no tracked diff. `npm run typecheck`: ok. `broker.test.ts`: 33/33.
- wsdashboard JS: relay, messenger, harness-switch, compact-agent-state and testdata suites pass 92/93. The one failure, `delegated Interrupt validates parent...` (`inlineRows` ReferenceError), also fails on the base tree.
- `go test -race ./internal/wslive/... ./internal/wsi18n/...`: ok.
- `go test -race ./internal/wsagent/...`: 0 data races. `TestBoardNoticeEmptyIncarnationAndReopen` and `TestAgyCrossHarnessCallersSpawnOnEveryRoute` failed because the `git rev-parse` subprocess crashed (segfault / TSAN CHECK). Both pass when re-run alone with `-race`.
- `go test -race ./internal/wsdashboard/...`:
  - `TestScriptBundlesExposeServingParts` failed because the messenger JS was edited while the suite was running.
  - `TestCompanionDirectorBrainPuppeteerBusAndTriggers` failed on a test-harness race on `f.d.config` in `companion_puppeteer_test.go:32`, a file this ticket did not touch.
  - Both pass when re-run alone with `-race`.
- New tests:
  - `retire_first_compaction_ui_test.go`: early start before retire; abort paths; quit keeps the handoff, for lead and worker; dedup on the sync path; notify only on a flip.
  - `rail_compacting_test.go`.
  - `TestRemoteSessionDirectoryCompactingOverridesStopped`.
  - JS cases in the relay, leads and messenger tests.
- Review (lite): `code-review-lite` and `code-review-performance:medium` were both clean, with Minors only. Fixed in `1b7bdbfb62`: Brain Interrupt is hidden while compacting, and the remote-directory `SessionMeta` lookup is gated on Hosted.

Decisions:
- The early `CompactStart` is published RAM-only, because a snapshot write there would exceed the pooled-summary I/O budget.
- A daemon quit still emits an in-memory `CompactFailed`, but it keeps the retired handoff.
- The `session_peers.go` peer list (`railRow` without `AgentMeta`) still shows a compacting peer as stopped. That list is out of scope.
- Review Minors left open:
  - Worker conversations now also call `r.notify` when `cmpActive` flips. This only happens on a flip, so the cost is small.
  - The summarizer's `summaryPending != p` early return relies on every canceller ending compaction itself. All current cancellers do.
