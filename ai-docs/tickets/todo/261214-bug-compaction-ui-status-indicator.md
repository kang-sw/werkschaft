---
title: 선퇴역 압축 중 세션 UI '중단됨' 오인 및 원격채팅·Companion 연쇄 오판 수정
review:
  design: pending
  completeness: pending
related:
  261213-feat-compaction-medium-lever-and-transcript-search: related (Track 2 retire-first compaction)
---

# Fix Retire-First Compaction UI Stopped Misreporting and Mobile/Companion Fallout

## Background

Hosted sessions using `ws`-managed compaction on external harnesses (`AGY/ACP`, `Claude`, `Codex`) run a retire-first rotation (`retiresFirst` in `internal/wsagent/compaction.go`): `startPooledRotation` calls `retireBeforeSummary`, which terminates the harness process and holder before launching the off-loop summarizer (up to 30s response start + 600s inference). During that entire summarizer window:

1. `writeRegistration()` sees `HostPID == 0 && !c.spawning` and records `reg.HostStopped = true` along with holder exit metadata.
2. Although in-memory `c.cmpActive` (`State.Compacting`) is `true`, `wslive.KindCompact` (`CompactStart`) is not emitted until `finishExternalSessionRotation` *after* the summarizer finishes (immediately followed by `CompactEnd`), and `publishCompaction` only wakes parent-watched workers (`Parent != nil`), never lead dashboard SSE subscribers.
3. `wsdashboard.AgentSessionMeta` lacks a `Compacting` field, `DeriveSessionLifecycle` maps `HostStopped` to `SessionStopped` / `SessionAsleep`, and `railRow` / `railRowHover` / `sessionHover` / `buildSessionView` / `buildIndexView` suppress live `wslive.Snapshot` activity behind `HostStopped` / `.Exit` / `.Stopped()`.

As a result, the dashboard renders `중단됨` (`head.stopped`) or `중지됨` (`hostexit.stopped`) across the sidebar rail (`rrow`), hover card (`rhc-pill`), index (`srow`), and chat header (`r-head`) while `r-convlive` shows no compaction indicator—leading users to think the holder crashed. The same missing compaction signal also causes three secondary regressions during retire-first compaction:

- **Mobile / Remote Chat:** `remoteSessionDirectory.entryWithOwners` (`remote_chat_routes.go`) classifies the session as `stopped` (`archived_stopped`, `read_only: true`) and rejects messages with `"Session is unavailable"`, even though `Runner.Send` cleanly queues messages in `c.inbox` until rotation finishes.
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
- **(2901)=ok — Route:** Execute via `/lead-ticket` -> `/lead-run` in an isolated pooled worktree.

## Constraints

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

## Phases

### Phase 1: Propagate retire-first compaction state across wsagent, wsdashboard, mobile/remote chat, and Companion

#### Backend (`internal/wsagent`, `internal/wslive`, `internal/wsdashboard`)
1. **Expose `Compacting` from runner RAM to dashboard:**
   - Add `Compacting bool` to `wsdashboard.AgentSessionMeta` (`internal/wsdashboard/agent_sessions.go`), populated by `wsagent.Runner.SessionMeta` (`internal/wsagent/runner_operations.go`) from `!closed && c.cmpActive`.
2. **Emit `CompactStart` before `retireBeforeSummary` and wake dashboard SSE:**
   - In `startPooledRotation` (`internal/wsagent/pooled_compaction.go`) and any retire-first `rotateExternalSession` path (`internal/wsagent/compaction.go`), emit `wslive.KindCompact` (`CompactStart`) *before* `retireBeforeSummary` terminates the harness/holder.
   - Guard `finishExternalSessionRotation` against emitting a duplicate `CompactStart` when already active, while ensuring every completion path emits `CompactEnd` and every abort/error/defer/interrupt path emits `CompactFailed` and clears `c.cmpActive`.
   - Ensure lead `c.cmpActive` transitions wake dashboard SSE consumers (`liveDep` via `slot.Publish` and `c.changed(false)` / `r.notify` as appropriate) so `r-head`, `rail`, `hover`, `/`, `r-convlive`, and `r-tree` update immediately without requiring a file write.
3. **Prioritize `Compacting` ahead of `HostStopped` / `Lifecycle == "stopped"` / `.Exit` in dashboard views and templates:**
   - Thread `Compacting bool` (active only for hosted, non-archived, non-`pending_deletion` sessions) through `RailRow` (`pageview_rail_row.go`), `sessionHover` / `railRowHover` (`pageview_hover.go`, `pageview_rail_row.go`), `SessionView` (`pageview_session.go`), and index rows (`pageview_conversation.go`).
   - While `Compacting == true`, do NOT suppress live `wslive.Snapshot` / `PhaseCompacting` behind `reg.HostStopped`, `row.Exit`, `Stopped()`, or `Lifecycle == SessionStopped`:
     - **Sidebar rail (`rrow`, `r-notif-row`, `dashboard.tmpl`):** do not add `.stopped` styling or render `<span class="rstate">{{t "head.stopped"}}</span>` or mask `.rmsg`/`.ract` behind `.Exit`; keep `row.Working = true` and `row.ActStage = RailActCompacting` (also keeping `dashboard-remote-chat.js` rail drag handling consistent so compacting rows are not dropped as `.stopped`).
     - **Rail hover card (`rhc-pill`, `dashboard.tmpl` + `dashboard-rail-overlays.css`):** check `.Compacting` before `eq .Lifecycle "stopped"` and `.Stopped`, rendering `<span class="rhc-pill compact"><i class="rhc-dot"></i>{{t "phase.compacting"}}</span>` styled with `--wb-ph-compact` / `--wb-on-ph-compact`, and keep hover activity live (`Hover.Stale = false`).
     - **Index `/` (`srow`, `dashboard.tmpl`):** check `.Compacting` before `.Exit` and `eq .Lifecycle "stopped"`, rendering `{{template "phase" "compacting"}}`.
     - **Session header (`r-head`, `dashboard.tmpl`):** when `.Compacting`, render `<span class="phase compacting"><span class="spin"></span>{{t "phase.compacting"}}</span>` instead of `<span class="ended-chip">{{t "head.stopped"}}</span>`, hide `nolive` (`head.stores`), and expose a clear DOM attribute (e.g. `data-compacting="1"`) so client scripts do not infer a dead holder from `data-process-running="0"`.
     - **Live activity (`r-convlive`) and `r-tree`:** verify `Phase == "compacting"` renders the live compaction boundary badge (`phase.compacting`) and lead tree status throughout the entire retire-first summarizer window.
4. **Fix the 3 coupled secondary fallout surfaces:**
   - **Mobile / Remote Chat (`internal/wsdashboard/remote_chat_routes.go` + `frontend/src/remote-chat/`):** when `meta.Compacting` is `true` on an open non-ended non-archived session, do NOT mark the room `stopped` / `archived_stopped` / `read_only: true` or reject sends with `"Session is unavailable"`. Keep it writable in its active section with a compacting/working indicator (messages queue cleanly in `c.inbox` via `Runner.Send`).
   - **Companion Relay (`internal/wsdashboard/assets/dashboard-companion-relay.js`):** update `sessionInactive()` so a compacting session (`data-compacting="1"` or active compacting badge) is NOT treated as dead/inactive while `data-process-running="0"`.
   - **Companion Messenger Brain (`internal/wsdashboard/assets/dashboard-companion-messenger-control.js` and its Brain status payload in `wsdashboard`):** propagate Brain `compacting` state so `syncBrainControls` shows a compacting status rather than `"Stopped"` (`js.companion.messenger.process.stopped`) when `!st?.process` during retire-first compaction.
5. **i18n Copy Unification:**
   - Update `rail.act.compacting` in `agents-plugin-tool/internal/wsi18n/tables/ko.json` from `"컴팩션 중"` to `"압축 중"`.

#### Verification
- **Go unit & integration tests (`-race`):**
  - `internal/wsagent`: test that retire-first rotation emits `CompactStart` *before* `retireBeforeSummary`, keeps `SessionMeta().Compacting == true` across the summarizer window, avoids duplicate `CompactStart`, emits `CompactEnd` on success and `CompactFailed` (clearing `Compacting`) on error/abort/interrupt, notifies lead SSE listeners on transitions, and queues `Runner.Send` messages cleanly during compaction.
  - `internal/wsdashboard`: test `railRow`, `railRowHover`, `sessionHover`, `buildSessionView`, `buildIndexView`, `remoteSessionDirectory`, and rendered HTML templates (`rrow`, `rhc-pill`, `srow`, `r-head`, `r-convlive`, `r-tree`) while `HostStopped == true && AgentSessionMeta.Compacting == true` (confirming `"압축 중"` / `compacting` renders, `"중단됨"` / `.ended-chip` / `archived_stopped` / `read_only` do not render, and reverting to stopped/asleep once `Compacting` clears).
  - Companion Brain status endpoint + JS/TS tests (and Playwright/browser regression check if applicable for `dashboard-companion-relay.js`, `dashboard-companion-messenger-control.js`, and `frontend/src/remote-chat/`).
- **Frontend & static gates:**
  - `node agents-plugin-tool/frontend/build.mjs` (and TS typecheck / embedded asset parity checks).
  - `gofmt`, `go vet`, `GOOS=windows go vet`, `TestTestwaitRatchet`.
  - Heavy package `-race` suites via `ws/exec.locked` (without `lane`): `./internal/wsagent/...`, `./internal/wsdashboard/...`, `./internal/wslive/...`, `./internal/wsi18n/...`.
