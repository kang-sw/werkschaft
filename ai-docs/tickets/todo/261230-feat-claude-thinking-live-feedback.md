---
title: Claude 장시간 thinking 실시간 피드백 및 90초 스피너 멈춤 수정
related:
  261113-feat-ws-dashboard-hosted-claude-stream-agent-messages: hosted Claude stream path this work extends
  261119-feat-ws-audit-capture-harness-adapters: owns the Claude audit adapter that sees new ring lines
  261126-feat-ws-dashboard-conv-extra-motion-live-engine: owns the chat-view motion engine and its stale fallback
  261130-feat-ws-agy-worker-silence-watchdog: hung-turn recovery context for the staleness-policy trade-off
---

# Claude Long-Thinking Live Feedback and 90-Second Spinner Freeze Fix

## Background

During long Claude thinking turns (4–5 minutes), the dashboard chat view appears
frozen. Static inspection established two distinct causes.

1. **90-second client-side spinner freeze.** The chat view (`r-convlive` in
   `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl`) already
   renders `.activity` (spinner, label, and client-side ticking elapsed timer)
   immediately at `TurnStart`, projecting `ActivityAt = Snapshot.UpdatedAt` into
   `data-activity-at`. Hosted 30-second heartbeats only advance `UpdatedAt`,
   which `wsdashboard/snapshot_cache.go` excludes from canonical snapshot diffing
   (`changed=false`), so no SSE update wakes the page. After 90 seconds of
   silence, `dashboard-conv-motion-engine.js` marks the turn stale
   (`data-motion-fallback`) and `dashboard-conv-motion.css` collapses the spinner
   into a static 8px dot. Long silent tool runs and quiet reasoning turns on
   other backends hit the same 90-second freeze. The HUD (`dashboard-hud.js` /
   `hud-card.ts`) has no stale/spin logic; only chat `r-convlive` freezes.
2. **Invisible Claude lead progress.** On holder-backed Claude leads
   (`wsagent/claude.go`, `claude_protocol.go`):
   - `claudeRingSkip` intentionally drops `thinking_delta`, `signature_delta`,
     and `input_json_delta` to prevent about 15x ring bloat.
   - `content_block_start` passes through the ring un-skipped, but
     `claude_control_events.go` discards its block type (`thinking` vs
     `tool_use` plus tool name).
   - `wsagent/claude.go` does not configure `ringPulse`. `agy.go` does, using the
     existing `wsholdergo` `ring_pulse` feature for 5-second child-driven pulses.
   - `system/thinking_tokens` events are ignored by the mapper. They are real
     Claude CLI events, already captured in fixtures such as
     `wsagent/testdata/claude-lead-approval-allow.jsonl` and dropped by
     `audit_claude.go`.

## Decisions

- **(10671) [confirmed]** Prioritize Claude long-thinking live feedback ahead of
  vanilla-flow PPTX toolset/workflow optimization.
- **(10672) [confirmed]** Implement Option A (T0, Claude leads-only
  partial-message streaming): fix the 90-second spinner freeze and surface real
  Claude lead progress through sub-phase differentiation (`thinking` vs preparing
  a named tool), a 5-second child-driven holder liveness pulse (`ring_pulse`),
  and a throttled (about 1s) estimated thinking-token counter when
  `system/thinking_tokens` arrives.
  - *Rejected:* Option B (fix the 90-second spinner freeze only). It leaves
    multi-minute Claude thinking and tool-preparation phases opaque.
  - *Rejected:* Option C (live thinking text preview). Sampled Claude CLI
    thinking blocks arrive empty or signature-only without an unverified upstream
    summary opt-in, and a preview would require bypassing ring-skip and summary
    source admission.
  - *Rejected:* Enabling `--include-partial-messages` on Claude workers. Workers
    already display as active/thinking and map `stream_event` to `ModelContent`
    only, so it would add parse/audit/ring overhead with no UI benefit.

## Constraints

- **Compatibility (T0 vs `v0.57.1`):** All new snapshot fields must be additive
  `omitempty` JSON fields that older readers ignore. Holder `ring_pulse` wire
  negotiation already exists in `wsholdergo`. No durable store schema bump, no
  minor bump, and no Compat Ledger row is required. Downgrade-only note: an older
  daemon adopting a newer holder would log `ws_activity` pulse lines as
  `KindSystem` audit rows; holders launched before this change emit no pulses.
- **Hot-path I/O and render discipline:** Keep hosted snapshot disk persistence
  throttled (`>=30s`, skipping unchanged snapshots). Do not un-skip
  `thinking_delta` / `input_json_delta` in the holder ring. Throttle
  `system/thinking_tokens` updates to about 1s (well below the existing 100ms
  live reply throttle) and keep `ring_pulse` at most 1 per 5s.
- **Out of scope:** HUD (`dashboard-hud.js` / `hud-card.ts`, unaffected by the
  90-second stale freeze), companion VRM 90-second idle
  (`dashboard-companion-stage-signals.js`), Claude worker partial streaming, live
  thinking text preview, and vanilla-flow PPTX toolset changes.
- **Verification discipline:** Follow the fast-verification-first frontend policy
  and the unified test-wait rules (`wstestutil.Wait*`, fake clock or short
  timeouts, condition-based Playwright waits). Never run unfiltered
  `go test -tags browser ./internal/wsdashboard`.
- **Conventions:**
  - Convention: `ai-docs/manuals/release-compatibility.md` (paths: `agents-plugin-tool/internal/`)
  - Convention: `ai-docs/manuals/performance.md` (paths: `agents-plugin-tool/`)
  - Convention: `ai-docs/manuals/testing.md` (paths: `agents-plugin-tool/`)
  - Convention: `ai-docs/manuals/frontend-authoring.md` (paths: `agents-plugin-tool/internal/wsdashboard/assets/`)
  - Convention: `ai-docs/manuals/dashboard-style.md` (paths: `agents-plugin-tool/internal/wsdashboard/assets/`)
  - Convention: `ai-docs/manuals/live-ui-workflow.md` (paths: `agents-plugin-tool/internal/wsdashboard/assets/`)
  - Convention: `ai-docs/manuals/shipped-surface-boundary.md` (paths: `agents-plugin-tool/`)

## Open Decision Queue

Last ID: (10679)

- **(10675) [open] [policy] 90-second spinner staleness policy for hosted
  running turns (cross-backend scope trade-off)**
  - Context: `dashboard-conv-motion-engine.js` marks a turn stale after 90s
    without a `data-activity-at` change and collapses the spinner into a static
    8px dot. Hosted 30s heartbeats only bump `UpdatedAt`, which
    `snapshot_cache.go` ignores. Omitting `data-activity-at` still arms a 90s
    timer when `activityAt == 0`, so exempting hosted turns requires an explicit
    attribute (for example `data-live-hosted="1"`, driven by `InProcessLive`).
  - Options:
    - **a (Recommended):** Exempt daemon-owned hosted running turns
      (`InProcessLive` -> explicit `data-live-hosted="1"`) from the 90s
      client-side stale timer across all backends (Claude, Codex, AgY, Pi), and
      keep the 90s stale fallback for file-backed sessions. Fixes long silent
      tools, Codex quiet reasoning, and redacted thinking stretches with no extra
      SSE traffic. Trade-off: a truly hung hosted child keeps animating until
      interrupted or watchdogged.
    - **b:** Keep the 90s stale timer for hosted turns and advance canonical
      snapshot `ActivityAt` only on real child output or `RingPulse`. Preserves
      visual hung-turn detection, but silent tool runs, Codex quiet reasoning,
      and redacted stretches still freeze at 90s.
    - **c:** Keep staleness for hosted turns with a higher fixed threshold (for
      example 10 min) instead of exempting them. Still freezes past the cap.

- **(10676) [open] [technical] Synthetic `Generating` projection, distinct
  `'preparing <tool>'` UI, and order-independent clearing**
  - Proposal: add a dedicated `activityState.generating` field on `wslive`, fed
    by a new optional lead field on `wslive.Event`, that projects a synthetic
    `BatchView{Generating}` instead of mutating `ev.Batches`. `ev.Batches`
    replaces the entire batch list, so using it would wipe running or finished
    tool batches or distort batch/tool counters.
  - Map `content_block_start`: `thinking` / `redacted_thinking` -> `thinking`;
    `tool_use` / `server_tool_use` / `mcp_tool_use` -> `tool` plus `ToolName`;
    `text` -> clear only (avoids a premature `replying` state hiding
    `.activity`).
  - Clear order-independently on `content_block_stop`, `message_stop`, the
    matching assistant/tool line, turn end, interrupt, `api_retry`, compaction,
    reset, and exit.
  - Render a distinct `'preparing <tool>'` i18n label even when `LiveTools` is
    non-empty.

- **(10677) [open] [technical] Holder `RingPulse` (`ws_activity`),
  1s-throttled `~N tokens` from `system/thinking_tokens`, and audit ignore**
  - Proposal: reuse the existing `wsholdergo` `ring_pulse` (at most 1 per 5s,
    child-driven on skipped `thinking` / `signature` / `input_json` deltas,
    payload `{"type":"system","subtype":"ws_activity"}`) on Claude leads only,
    updating an optional `omitempty` `Lead.LiveAt`. Liveness then covers both
    thinking and tool-input generation, where `thinking_tokens` does not fire.
  - Ignore `ws_activity` in `audit_claude.go` (`case "ws_activity": return nil`,
    never reusing the audited `keep_alive`). Preferred over un-skipping deltas or
    dropping the pulse: no ring bloat and no audit noise.
  - Parse `system/thinking_tokens` lead-only at a 1s throttle into an additive
    `GeneratingView.Tokens` (`tokens,omitempty`), render `'· ~N tokens'` through
    new `wsi18n` keys, and omit it cleanly when zero or absent.
  - Verify subagent-parent filtering and per-block reset semantics against
    `wsagent/testdata/` fixtures during Phase 1.

- **(10678) [open] [announced] T0 compatibility, placement, out-of-scope
  boundaries, and verification boundary**
  - Cited: `ai-docs/manuals/release-compatibility.md`,
    `ai-docs/manuals/performance.md`, `ai-docs/manuals/testing.md`,
    `ai-docs/manuals/frontend-authoring.md`, and
    `frontend-fast-verify-policy-20261213`.
  - Standalone `todo/` ticket, T0 vs `v0.57.1` (no Compat Ledger row). Claude
    streaming stays leads-only per `(10672)`. HUD and companion VRM 90s idle are
    out of scope.
  - Verification uses targeted Go unit tests,
    `node --test ./testdata/conv-extra-motion.test.cjs`, frontend build/verify
    plus `generate-package-assets.py`, and one targeted `-tags browser -run`
    conv-extra-motion test (no unfiltered browser suite).

- **(10679) [open] [policy] Promote this ticket to `ready/` immediately after
  ODQ settlement?**
  - Options:
    - **a (Recommended):** Promote to `ready/` via local `ticket-handler` (Sage
      design and completeness review), push the branch, and hand off to the
      primary implementation host execution queue.
    - **b:** Retain in the `todo/` backlog for now.

## Phases

### Phase 1: Fix 90-Second Spinner Freeze and Surface Real Claude Lead Progress

Deliver the confirmed Option A contract `(10672)`. Mechanism choices named below
follow the still-open items `(10675)`–`(10678)` and are not settled until those
items are.

1. **90-second spinner freeze fix** (pending `(10675)`): resolve the client-side
   motion-engine stale freeze in `wsdashboard` (`pageview_session.go`,
   `assets/dashboard.tmpl`, `assets/dashboard-conv-motion.js`,
   `assets/dashboard-conv-motion-engine.js`,
   `testdata/conv-extra-motion.test.cjs`). Check
   `testdata/pre_effects/dashboard.tmpl` parity.
2. **Claude lead sub-phase progress** (pending `(10676)`): surface
   `content_block_start` from `wsagent/claude_control_events.go` through `wslive`
   (`state.go`, `state_projection.go`, `snapshot.go`) and render distinct
   tool-preparation wording in `assets/dashboard.tmpl` and
   `wsi18n/tables/*.json`, without disturbing active or finished batches or batch
   counters.
3. **Claude lead liveness pulse and thinking-token progress** (pending
   `(10677)`):
   - Wire the 5-second child-driven holder pulse in `wsagent/claude.go` /
     `claude_protocol.go` / `claude_events.go` (proposed:
     `spec.Holder.ringPulse` with a `ws_activity` payload, ignored in
     `wsagent/audit_claude.go`).
   - Consume `system/thinking_tokens` (`{type:"system",
     subtype:"thinking_tokens", estimated_tokens, estimated_tokens_delta,
     session_id, uuid}`) for leads at about a 1s throttle into additive
     `omitempty` snapshot state and UI rendering.
   - Verify subagent-parent filtering and per-block vs cumulative reset behavior
     against existing `wsagent/testdata/` fixtures, and check the
     `NotifySessionState` / `directorObserveSnapshot` cost at 1 Hz.
4. **Expected touch surface:**
   - `agents-plugin-tool/internal/wsagent/{claude.go, claude_protocol.go, claude_events.go, claude_control_events.go, audit_claude.go}` and tests (`claude_partial_test.go`, `audit_capture_test.go`)
   - `agents-plugin-tool/internal/wslive/{state.go, state_projection.go, snapshot.go}` and `state_test.go`
   - `agents-plugin-tool/internal/wsdashboard/{pageview.go, pageview_session.go, assets/dashboard.tmpl, assets/dashboard-conv-motion.js, assets/dashboard-conv-motion-engine.js, testdata/conv-extra-motion.test.cjs}` and pageview tests
   - `agents-plugin-tool/internal/wsi18n/tables/*.json`
5. **Verification boundary** (pending `(10678)`):
   - Targeted Go tests: `internal/wsagent`, `internal/wslive`,
     `internal/wsholdergo`, `internal/wsi18n`, `internal/frontendcontract`, and
     `internal/wsdashboard` with a targeted `-run`.
   - `node --test ./testdata/conv-extra-motion.test.cjs`
   - `node frontend/build.mjs --install`, `npm run --prefix frontend verify`,
     `python3 scripts/generate-package-assets.py`
   - One targeted `-tags browser -run` conv-extra-motion test (no unfiltered
     browser suite).
