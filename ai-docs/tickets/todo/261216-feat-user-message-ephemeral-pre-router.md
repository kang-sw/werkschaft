---
title: "소형 이페메럴 유저 메시지 선행 분류 라우터 (리드·사이드카·다이렉트 리포트·스티어링)"
related:
  261216-feat-whiteboard-sidecar-agent: prerequisite sidecar infrastructure layered under the pre-router
---

# Small Ephemeral User-Message Pre-Router (Lead, Sidecar, Direct-Report, Steer & Command Modal)

## Background

When a user hits Enter in a hosted lead session today, every non-command message flows straight through the dashboard HTTP inbox (`agents-plugin-tool/internal/wsdashboard/page_routes.go:69-71`, `inbox_routes.go:291-335,475-540,678-793`) into `wsinbox.Entry`, is wrapped in `<ws:user>` (`agents-plugin-tool/internal/wsinbox/user_message.go:53-79`) with server-formatted `<wb:answers>` (`wsinbox/answers.go:50-90`), and wakes a full top-level Lead turn (`agents-plugin-tool/internal/wsagent/runner_conv_input.go:636-709,861-899`). There is currently no pre-turn LLM intent classifier in the inbox dispatch path.

This creates three friction points as Werkschaft adds the whiteboard sidecar (`261216-feat-whiteboard-sidecar-agent`) and heavier multi-peer workflows:

1. **Avoidable Lead ↔ Sidecar round-trips:** When `whiteboard-executor` sidecar is active, mechanical whiteboard updates (`<wb:answers>` recording, `<wb:close-request>`, topic/panel hygiene) currently require Lead → `whiteboard.execute` → Sidecar → Lead, burning a heavy Lead turn before the sidecar even touches the board.
2. **Expensive Lead turns for ambient read-only queries:** Pure factual lookups and progress checks (e.g., *"우리 아까 그 구현 상태가 어떻게 되죠?"*, open ticket list, codebase symbol lookup) wake the heavy Lead model, bloat its context window, and stall behind any currently executing Lead turn.
3. **Manual mode switching at input time:** Users have to mentally choose between normal send, steering an active turn, invoking a shell command card, opening `mini-chat`, or asking the Lead, instead of typing once and hitting Enter.

The Owner proposed introducing a fast **`small`-tier ephemeral pre-router** (building on the proven `EphemeralPool` `PureOneShot` + `ResponseSchema` pattern already used by `Server.maybeRouteDynamicTier` in `internal/mcp/dynamic_tier_router.go:34-114`) that inspects incoming user messages (plus compact recent excerpt & structured `wsinbox.Entry` metadata) and routes them across:

- **`lead` (default / fail-open fallback):** design/policy discussions, approvals, multi-step work, mixed intent, or classifier timeout/low confidence.
- **`sidecar-pre` / `sidecar-direct`:** pre-route mechanical whiteboard updates to the persistent `whiteboard-executor` sidecar first, forwarding the committed WB delta together with the original user message to the Lead (or completing directly to the user via `report-direct` for pure board explore / housekeeping).
- **`direct-report` (ambient read-only Lead-skip):** route pure read-only search/status queries to a fast read-only responder (`explore:small` / `whiteboard.explore` / mini-assistant read-only surface) that replies directly to the user without waking or interrupting the Lead.
- **Unified Enter-key intents (proposed expansion):** auto-detecting mid-turn **steering** (`steer-lead`) vs queued follow-up, and proposing a **confirmation modal** for shell/program execution requests (`exec-command`) without auto-executing.

## Decisions

- **Layering with `261216-feat-whiteboard-sidecar-agent` (Owner directive, 2026-12-16 23:52 KST):** Do not derail or modify the in-flight `261216-feat-whiteboard-sidecar-agent` Phase 1 implementation (`impl/develop/human-said-shout`). Scaffold this pre-router as a follow-up `todo/` ticket designed to layer cleanly on top of the sidecar and existing `EphemeralPool` / `wsinbox` ingress infrastructure.
- **No other design or policy decisions are settled yet.** All routing scope, latency/prefilter, ambient context-continuity, sidecar-direct boundaries, busy-lead concurrency, and unified Enter-key expansion choices remain open in `## Open Decision Queue` for follow-up discussion.

## Open Decision Queue

Last ID: (5425)

- (5419) [open] [policy] Route rollout scope and sequencing relative to `261216-feat-whiteboard-sidecar-agent`
  - Context: `261216-feat-whiteboard-sidecar-agent` Phase 1 is already implementing the persistent `whiteboard-executor` sidecar and `whiteboard.execute`. The pre-router can land incrementally or bundled with sidecar Phase 2.
  - Options:
    - a) Layered follow-up in two phases — Phase 1: `lead` + `direct-report` (ambient read-only search/progress Lead-skip); Phase 2: `sidecar-pre` (sidecar pre-apply -> delta + original message to Lead, plus `sidecar-direct` for pure board explore/housekeeping) once `whiteboard-sidecar-agent` lands.
    - b) Bundle all three routes (`lead` / `sidecar-pre` / `direct-report`) together in one single phase after `whiteboard-sidecar-agent` Phase 2.
    - c) `sidecar-pre` only (eliminate Lead ↔ Sidecar round-trip; leave read-only direct Q&A to existing `mini-chat`).
  - Recommendation: a — cleanly decouples read-only `direct-report` value from sidecar Phase 2 while keeping `whiteboard-sidecar-agent` Phase 1 untouched.

- (5420) [open] [policy] Per-message classifier latency (TTFT) budget and deterministic fast-path pre-filter
  - Context: Running a `small` ephemeral LLM call on every user message adds ~0.5–2s TTFT even when the destination is `lead`. However, `wsinbox.Entry` already carries structured fields (`Chips`, `Topics`, `CloseRequests`, `Parts`, `Mentions`, `WhiteboardFirst`, `Steer`, commands) before text wrapping (`inbox_routes.go:678-786`).
  - Options:
    - a) Structural fast-path pre-filter + strict classifier budget (e.g. 2–3s timeout) + fail-open to `lead` — slash commands, explicit lead triggers (`/lead-*`, `@lead`), and short approvals bypass the LLM classifier at 0ms; classifier timeout, error, low confidence, or mixed write+read intent fails open straight to `lead`.
    - b) Classify every non-command message via `small` ephemeral with a longer 5–10s timeout (mirroring `dynamic_tier_router.go:17`) to prioritize classification accuracy over TTFT.
    - c) Run the classifier only conditionally (e.g. when the Lead is busy mid-turn, or only on sessions with whiteboard sidecar opted in), keeping 0ms overhead on idle non-sidecar leads.
  - Recommendation: a — protects everyday Lead responsiveness with 0ms bypasses and fail-open latency caps while keeping the unified Enter experience active on every turn.

- (5421) [open] [policy] Lead context continuity after an ambient `direct-report` (Lead-skip) answer
  - Context: Skipping the Lead on `"우리 아까 그 구현 상태가 어떻게 되죠?"` saves tokens and avoids context bloat, but if the user's next message says `"그럼 두 번째 파일 고쳐줘"`, an amnesiac Lead will not know what was reported unless a minimal trace is shared.
  - Options:
    - a) Silent passive breadcrumb (no Lead wake) — `direct-report` replies directly to the user without waking the Lead, and appends a compact 1–2 line summary (plus board/entry reference ID) to the Lead's next-turn `turnInput` passive context only when the Lead later runs.
    - b) Strictly ambient / zero Lead injection — keep `direct-report` 100% invisible to the Lead (zero context pollution); the user cites the board entry/panel explicitly if they later hand off to the Lead.
    - c) Whiteboard-only record — write the direct answer to a WB `wb:reply`/`wb:panel` and rely solely on normal board visibility without any inbox/turnInput breadcrumb.
  - Recommendation: a — preserves zero idle wake cost and minimal context footprint while preventing jarring follow-up amnesia; b is viable if strict zero-token Lead isolation is prioritized over follow-up convenience.

- (5422) [open] [policy] Boundary between `sidecar-pre` (forward to Lead) and `sidecar-direct` (skip Lead)
  - Context: Even when a user message comes from the whiteboard, decision answers (`<wb:answers>` like `5417=a`) require the Lead to act on the decision, whereas pure board explore or pure housekeeping (`<wb:close-request>` on a confirmed topic, relabeling) may not.
  - Options:
    - a) Pre-apply mechanical board updates in Sidecar, ALWAYS forward decision-bearing inputs (original user message + compact committed WB delta) to Lead; allow `sidecar-direct` Lead-skip ONLY for pure read-only board explore or explicitly non-decision board housekeeping.
    - b) Never allow `sidecar-direct` Lead-skip — `sidecar-pre` always forwards original user message + WB delta to Lead (round-trip elimination only).
    - c) Consolidate read-only board Q&A inside Sidecar (`sidecar-direct`) rather than a separate `direct-report` responder, reserving `direct-report` strictly for codebase/non-board exploration.
  - Recommendation: a — ensures user policy/approval answers are never silently swallowed by the sidecar while still eliminating round-trips and handling pure board lookups cleanly.

- (5423) [open] [policy] Behavior when a read-only lookup arrives while the Lead is actively executing a turn (busy)
  - Context: Today, sending a progress question while the Lead is mid-turn either queues behind the active turn or steers/interrupts the Lead.
  - Options:
    - a) Parallel non-interrupting `direct-report` — run the read-only lookup immediately in parallel without steering or waiting for the busy Lead, while routing actual redirection/write messages to the Lead's normal steer/queue path.
    - b) Idle-Lead only — apply pre-routing only when the Lead is idle; while busy, route all inputs through the existing inbox queue/steer path for simpler concurrency.
  - Recommendation: a — answering `"지금 어디까지 됐어?"` while the Lead is busy without interrupting its work is one of the highest-value UX wins of a pre-router.

- (5424) [open] [policy] Unified Enter-key intent expansion: auto-steering (`steer-lead`) and shell/command execution modal (`exec-command`)
  - Context: The Owner noted that a single Enter-key classifier could also distinguish mid-turn steering from queued follow-ups, and detect program/shell execution requests (strictly gated by a confirmation modal, never auto-executed).
  - Options:
    - a) Include as explicit follow-up Phase 3 in this ticket's roadmap — auto-`steer-lead` classification for busy turns + `exec-command` confirmation-modal card proposal (reusing existing `user_command` / confirmation UI; zero unsupervised execution).
    - b) Scope this ticket strictly to `lead | sidecar-pre | direct-report`, and split auto-steering and command-modal classification into a separate follow-up ticket once Phase 1–2 accuracy is proven.
    - c) Include auto-`steer-lead` in Phase 1–2, but defer `exec-command` confirmation modals to a separate ticket (higher false-positive / safety bar).
  - Recommendation: b or c — proving classifier precision on read-only `direct-report` and `sidecar-pre` first avoids accidental mid-turn interruptions or noisy command modals before confidence calibration is tuned.

- (5425) [open] [policy] Dedicated daemon-global `tiny` decision-agent mapping (`harness` + `model` + `effort`)
  - Context: Existing `small` tier still serves codebase exploration (`explore:small`) and mechanical execution (`ops-runner:small`), so lowering its model/effort aggressively risks degrading exploration quality. A dedicated daemon-global `tiny` mapping could let pure JSON classifiers (`user-message-pre-router`, `dynamic_tier_router`, `alarm-watcher`) target a specific fast harness/model at `low` effort without affecting `small`.
  - Options:
    - a) Add a single daemon-global `tiny` decision-agent slot (`{harness, model, effort}`, falling back to `small` when unset — T0 transparent) shared by ultra-low-latency JSON classifiers (`user-message-pre-router`, `dynamic_tier_router`, `alarm-watcher`) while keeping `small` intact for exploration/execution.
    - b) Reuse existing `small` tier without a new global `tiny` slot, adding only a classifier-side `effort` override (minimizes config surface, but cannot point to a separate ultra-lightweight model).
    - c) Promote `tiny` to a full 5th global agent tier (`tiny` < `small` < `medium` < `large` < `xlarge`) selectable across all playbooks and subagents (widest config/UI/playbook matrix impact).
  - Recommendation: a — cleanly separates ultra-low-latency classification tuning (`low` effort + lightweight model) from `small` coding/exploration quality with a minimal single-slot config surface.

## Prior Art

- **Small ephemeral JSON-schema classifier:** `Server.maybeRouteDynamicTier` (`agents-plugin-tool/internal/mcp/dynamic_tier_router.go:34-114`, `resolveDynamicClassifier` `:138-174`) executes `EphemeralPool.Execute` (`internal/wsagent/ephemeral_pool.go:494`) with `PureOneShot`, strict `ResponseSchema`, default `"small"` tier, hard timeout, opt-in config gate (`agent.tier_routing_dynamic`), and fail-open fallback.
- **Alarm watcher & supervisor ephemeral stages:** `Runner.RunAlarmWatcher` (`internal/wsagent/alarms.go:152-185`) and `executeSupervisorStage` (`internal/wsagent/supervisor.go:679-755`) demonstrate role-attributed small ephemeral pool calls.
- **Structured user-message ingress:** Dashboard `/s/<reply-id>/message` (`internal/wsdashboard/page_routes.go:69-71`, `inbox_routes.go:291-335,475-540,678-793`) constructs `wsinbox.Entry` with structured `Chips`, `Topics`, `CloseRequests`, `Mentions`, `Parts`, `WhiteboardFirst`, `Steer` before `Entry.Text()` wraps `<ws:user>` (`internal/wsinbox/user_message.go:53-79`) and `runner_conv_input.go:636-709,861-899` drains into `QueuedInput` / `sendNativePrompt`.
- **Read-only direct responder analog:** `MiniManager` (`internal/wsagent/mini_assistant.go:13-70`, read-only policy `internal/mcp/mini_assistant.go:14-59`, route `wsdashboard/page_routes.go:65-68`) already establishes a read-only workspace/board responder boundary.
- **Whiteboard sidecar infrastructure:** `261216-feat-whiteboard-sidecar-agent` establishes the persistent per-lead `whiteboard-executor` sidecar, `whiteboard.execute` (sync 60s / async fallback), and sidecar-owned raw `<wb:*>` / `<ws:view>` grammar.

## Constraints

- **Required manuals (read before editing implementation):**
  - `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
  - `ai-docs/manuals/skill-authoring.md` (if any bundled classifier/responder playbooks are added)
  - `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)
  - `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
  - `ai-docs/manuals/config-settings-ui.md` (if opt-in config settings are added)
  - `ai-docs/manuals/performance.md` & `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- **Safety invariant (non-negotiable):** `direct-report` must remain strictly read-only (zero repo/git/ticket/exec mutations, zero approval/decision settlement). Any future `exec-command` route must strictly propose a user confirmation modal and never auto-execute.
- **Fail-open invariant:** Any classifier error, timeout, low-confidence result, or mixed-intent input must fall back cleanly to the normal `lead` route without dropping or mutating user input.
- **Compatibility posture:** Target opt-in default OFF and T0 transparent on persisted inbox/session stores (exact compatibility tier audit required when settling implementation phases).

## Phases

> **Provisional scaffold:** Exact phase boundaries and file scope will be finalized after resolving `(5419)`–`(5424)` in `## Open Decision Queue`.

### Phase 1: Small ephemeral ingress pre-router & ambient read-only `direct-report` (provisional)

- Add an opt-in pre-routing hook at hosted user-message ingress (`internal/wsagent/` / `internal/wsdashboard/`) reusing `EphemeralPool` (`PureOneShot` + strict `ResponseSchema` + bounded timeout + fail-open to `lead`) with deterministic structural fast-path bypasses over `wsinbox.Entry`.
- Route verified pure read-only search/status queries to a strictly read-only `direct-report` responder (skipping the Lead turn, with context-continuity and busy-lead concurrency behavior governed by `(5421)` and `(5423)`).
- Verification: unit/integration tests covering pre-filter bypasses, fail-open timeout/error/mixed-intent fallback to `lead`, read-only authority enforcement, and latency/race checks under `ai-docs/manuals/testing.md`.

### Phase 2: Whiteboard sidecar pre-routing (`sidecar-pre` / `sidecar-direct`) (provisional)

- Layer on top of landed `261216-feat-whiteboard-sidecar-agent` so opted-in sidecar sessions can pre-route mechanical whiteboard updates to `whiteboard-executor` first, delivering committed WB delta + original user message to the Lead (or completing directly to the user per `(5422)`).
- Verification: round-trip elimination tests, decision-answer forwarding guarantees (no silently dropped `(nn)` answers), and compaction/restart continuity.

### Phase 3: Unified Enter-key auto-steering & command-modal proposal (provisional, gated on `(5424)`)

- Contingent on `(5424)`: classify mid-turn steering vs queued follow-up (`steer-lead`) and surface shell/program execution requests as confirmation modals without auto-execution.
