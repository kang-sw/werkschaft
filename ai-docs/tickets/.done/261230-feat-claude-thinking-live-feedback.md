---
title: Claude 장시간 thinking 실시간 피드백 및 90초 스피너 멈춤 수정
related:
  261113-feat-ws-dashboard-hosted-claude-stream-agent-messages: hosted Claude stream path this work extends
  261119-feat-ws-audit-capture-harness-adapters: owns the Claude audit adapter that sees new ring lines
  261126-feat-ws-dashboard-conv-extra-motion-live-engine: owns the chat-view motion engine and its stale fallback
  261130-feat-ws-agy-worker-silence-watchdog: hung-turn recovery context for the staleness-policy trade-off
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 56e659f92a162497
sage-review-completeness-reviewed: 56e659f92a162497
promoted: 2026-12-30
completed: 2026-12-30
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
   (`data-motion-fallback`, also set when motion is off or reduced) and
   `dashboard-conv-motion.css` collapses the spinner into a static 8px dot. Long silent tool runs and quiet reasoning turns on
   other backends hit the same 90-second freeze. The HUD
   (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-hud.js` /
   `agents-plugin-tool/frontend/src/hud-card.ts`) has no stale/spin logic; only
   chat `r-convlive` freezes.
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
   - `wslive.GeneratingView` and the template's `.Generating` rendering already
     exist, but only adapter-supplied batches fill them. The Claude mod's
     dashboard feed supplies them for terminal sessions and is off in hosted
     sessions (`agents-plugin-wsflow/hooks/claude-mod/register.ts`), so hosted
     Claude leads never carry a generating state.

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
- **(10675) [confirmed]** Exempt daemon-owned hosted running turns from the 90s
  client-side stale timer across all backends (Claude, Codex, AgY, Pi), and keep
  the 90s stale fallback for file-backed sessions. `InProcessLive` drives an
  explicit `data-live-hosted="1"` attribute; merely omitting `data-activity-at`
  still arms a 90s timer when `activityAt == 0`. This fixes long silent tools,
  quiet reasoning, and redacted thinking stretches with no extra SSE traffic. The
  accepted trade-off is that a truly hung hosted child keeps animating until
  interrupted or watchdogged.
  - *Rejected:* (b) keeping the 90s timer for hosted turns and advancing
    canonical snapshot `ActivityAt` only on real child output or `RingPulse`.
    It preserves visual hung-turn detection, but silent tool runs, quiet
    reasoning, and redacted stretches still freeze at 90s.
  - *Rejected:* (c) keeping staleness for hosted turns with a higher fixed
    threshold (for example 10 min). It still freezes past the cap.
- **(10676) [confirmed]** Project generating state through a dedicated
  `activityState.generating` field on `wslive`, fed by a new optional lead field
  on `wslive.Event`, as a synthetic `BatchView{Generating}`. The field is
  internal projection state that feeds additive `omitempty` snapshot fields,
  keeping the change T0.
  - Map `content_block_start`: `thinking` / `redacted_thinking` -> `thinking`;
    `tool_use` / `server_tool_use` / `mcp_tool_use` -> `tool` plus `ToolName`;
    `text` -> clear only (avoids a premature `replying` state hiding
    `.activity`).
  - Clear order-independently on `content_block_stop`, `message_stop`, the
    matching assistant/tool line, turn end, interrupt, `api_retry`, compaction,
    reset, and exit.
  - Render a distinct `'preparing <tool>'` i18n label even when `LiveTools` is
    non-empty.
  - *Rejected:* mutating `ev.Batches`. It replaces the entire batch list, so it
    would wipe running or finished tool batches or distort batch/tool counters.
- **(10677) [confirmed]** Use a holder pulse and a throttled token counter for
  Claude leads.
  - Reuse the existing `wsholdergo` `ring_pulse` on Claude leads only: at most 1
    per 5s, child-driven on skipped `thinking` / `signature` / `input_json`
    deltas, payload `{"type":"system","subtype":"ws_activity"}`, updating an
    optional `omitempty` `Lead.LiveAt`. Liveness then covers both thinking and
    tool-input generation, where `thinking_tokens` does not fire.
  - `audit_claude.go` ignores it (`case "ws_activity": return nil`), never
    reusing the audited `keep_alive`.
  - Parse `system/thinking_tokens` lead-only at a 1s throttle into an additive
    `GeneratingView.Tokens` (`tokens,omitempty`), render `'· ~N tokens'` through
    new `wsi18n` keys, and omit it cleanly when zero or absent.
  - Subagent-parent filtering and per-block reset semantics are verified against
    `wsagent/testdata/` fixtures during implementation
    (now settled by `(10692)`).
  - *Rejected:* un-skipping `thinking_delta` / `input_json_delta` in the holder
    ring (ring bloat).
  - *Rejected:* dropping the pulse (no liveness signal where `thinking_tokens`
    does not fire).
- **(10678) [confirmed]** Deliver as one standalone ticket, T0 vs `v0.57.1` with
  no Compat Ledger row. Claude partial streaming stays leads-only. HUD and
  companion VRM 90s idle are out of scope. Verification is the targeted fast
  boundary listed in Phase 1, following
  `ai-docs/manuals/release-compatibility.md`,
  `ai-docs/manuals/performance.md`, `ai-docs/manuals/testing.md`,
  `ai-docs/manuals/frontend-authoring.md`, and
  `frontend-fast-verify-policy-20261213`.
- **(10691) [confirmed]** While a hosted Claude lead is generating, the activity
  line shows a quiet-time note once the last liveness pulse (`Lead.LiveAt`) is
  older than about 30s. Accepted costs: up to one page refresh per 5s, new
  `wsi18n` strings, and the note also appearing during healthy silent stretches
  such as redacted thinking.
  - *Rejected:* (b) keeping `LiveAt` as data only, excluded from the canonical
    diff and shown nowhere.
  - *Rejected:* (c) dropping the pulse and `LiveAt`.
- **(10692) [confirmed]** Show the latest `estimated_tokens` value, only while the
  lead's generating state is `thinking`.
  - *Rejected:* filtering by subagent parent (the lines carry no
    `parent_tool_use_id`) or summing across the turn (the value restarts per
    model request).
- **(10693) [confirmed]** `(10675)` supersedes the stale-state guard of
  `261126-feat-ws-dashboard-conv-extra-motion-live-engine` for hosted turns only.
  File-backed sessions keep it.
- **(10694) [auto-confirmed, technical]** Measure quiet time from the later of
  `LiveAt` and the current generating state's start, and show no note while
  `LiveAt` is absent.
  - *Rejected:* measuring from `LiveAt` alone. A pulse left from an earlier block
    would show the note at once on a new block, and holders launched before this
    change never pulse.
- **(10695) [auto-confirmed, technical]** The hosted stale exemption `(10675)`
  holds only while the page's live stream is connected (`connected()` in
  `assets/dashboard-stream.js`). After a drop the 90s fallback applies again,
  counted from the drop, not from `data-activity-at`, which can already be old
  on a quiet turn. Reconnecting clears the stale state and its timer explicitly.
  The quiet-time note is hidden while disconnected.
  - *Rejected:* keying only on the server-rendered `data-live-hosted`. It stays
    in the DOM when the daemon exits mid-turn, and nothing else stops the motion.
- **(10696) [auto-confirmed, technical]** Carry the new lead state on a
  `wslive.KindAgent` event with an empty `AgentID`, in fields tagged `json:"-"`.
  - *Rejected:* `KindStatus`. `State.Apply` replaces the held usage with the
    event's, so each pulse or token update would clear the context meter.
- **(10697) [auto-confirmed, technical]** Tick the quiet-time note from the shared
  relative-time ticker (`fmtTime` in `assets/dashboard.js`, `tickTrack` in
  `assets/dashboard-ticks.js`), with a 30s threshold
  constant and the English text `'· no output for {0}'` (elapsed time).
  - *Rejected:* the conv-motion scripts. They stop when motion is off, reduced or
    hidden.

## Constraints

- **Compatibility (T0 vs `v0.57.1`):** All new snapshot fields must be additive
  `omitempty` JSON fields that older readers ignore. Holder `ring_pulse` wire
  negotiation already exists in `wsholdergo`. No durable store schema bump, no
  minor bump, and no Compat Ledger row is required. Downgrade-only note: an older
  daemon adopting a newer holder would log `ws_activity` pulse lines as
  `KindSystem` audit rows; holders launched before this change emit no pulses.
  `v0.57.1` holders already advertise `ring_pulse`.
- **Snapshot wake cost:** `wsdashboard/snapshot_cache.go` excludes only
  `updatedAt` (plus `holderId` / `holderSeq` when parsing) from the canonical
  diff. Any other changed snapshot field, including a new `Lead.LiveAt` or
  `GeneratingView.Tokens`, reports `changed=true` and wakes the page through
  `live_hosted.go` `Publish`.
- **Hosted marker scope:** `InProcessLive` is true for any runner-owned slot with
  an adapter, idle or running and lead or worker, on every backend. The stale
  timer arms only in the `thinking` and `tool` phases with `.activity` present,
  so the marker needs no turn-state gate. The timer has two arming paths,
  `observe` and `setEnabled`; both need the exemption.
- **Pulse ordering:** the holder appends a pulse after the kept lines of the same
  read batch, so `ws_activity` can arrive after that block's
  `content_block_stop` or assistant line. A pulse must never open or restore a
  generating state.
- **Thinking-token semantics:** in the recorded fixtures `estimated_tokens`
  accumulates within one model request and restarts at 50 on the next request,
  also inside one turn. It is not a turn total. No line carries
  `parent_tool_use_id`.
- **Unproven token premise:** no recording shows the CLI emitting
  `system/thinking_tokens` with `--include-partial-messages`, which hosted leads
  always use. In `wsagent/testdata/claude-lead-partial-tool-input.jsonl`, a
  sanitized subset, the estimate appears only inside `thinking_delta`, which
  `claudeRingSkip` drops.
- **Batch window:** `setBatches` keeps the newest `BatchCap` (5) batches, and
  `derivePhase` reads only the last batch in the list.
- **Hot-path I/O and render discipline:** Keep hosted snapshot disk persistence
  throttled (`>=30s`, skipping unchanged snapshots). Do not un-skip
  `thinking_delta` / `input_json_delta` in the holder ring. Throttle
  `system/thinking_tokens` updates to about 1s (a tenth of the update rate the
  existing 100ms live reply throttle allows) and keep `ring_pulse` at most 1 per 5s.
- **Out of scope:** HUD
  (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-hud.js` /
  `agents-plugin-tool/frontend/src/hud-card.ts`, unaffected by the 90-second
  stale freeze), companion VRM 90-second idle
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

## Prior Decisions

- 261126-feat-ws-dashboard-conv-extra-motion-live-engine (2026-11-27, Decisions): "a busy/thinking state with no live event for a bounded interval ... drops to the static dot, so a stale state cannot hold a 15fps loop" — bearing: contradiction-candidate (superseded for hosted turns by `(10693)`)
- 7196ef2692 (2026-11-15, commit): "Filter over leadRingBytes raise: the raise only delays the wrap, costs memory per hosted lead, and keeps 15x waste" — bearing: constrains
- dc64137da (2026-11-15, commit): "Throttle 100 ms because each reply event makes the runner take a snapshot (runner.go activity check). Rejected: forwarding every delta." — bearing: constrains
- 5354d1973d (2026-11-20, commit): "The holder emits at most one in-memory pulse per five seconds" — bearing: supports
- 4aed32d8e4 (2026-12-24, commit): "Kept bindActiveListeners in dashboard-conv-motion.js (Part 1) to preserve allowlist.tsv:195 unchanged" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | internal/wsagent, internal/wslive, internal/wsdashboard, internal/wsi18n/tables |
| scope.surface | cross-module | wsagent mapper to wslive.Event to wsdashboard template and motion engine |
| scope.new_public_symbol | yes | new exported optional fields on wslive.Event, wslive.Lead (LiveAt) and wslive.GeneratingView (Tokens) |
| scope.new_type_contract | yes | additive omitempty snapshot JSON fields; data-live-hosted attribute |
| scope.test_surface | new-files | one new wsagent/testdata recording; existing claude_partial_test.go, audit_capture_test.go, state_test.go, conv_extra_motion_test.go, conv-extra-motion.test.cjs |
| complexity.reuse_points | confirmed | GeneratingView, BatchView.Generating, Holder.ringPulse (agy.go), Snapshot.InProcessLive |
| complexity.side_effect_risk | moderate | new snapshot fields enter the canonical diff and wake the page, remote bridge and companion observers |
| risk.correctness | moderate | order-independent clearing across stop, assistant line, retry, compaction, reset and exit; pulses can trail a block stop |
| risk.fit | low | follows the AgY ring_pulse and adapter generating-batch patterns |
| risk.test | moderate | no fixture combines stream_event blocks with system/thinking_tokens, so a new capture is required; browser stale timing needs a fake clock or short threshold |
| risk.security_or_contract | low | T0 additive fields; no store schema, wire negotiation or permission change; thinking text stays dropped |

## Phases

### Phase 1: Fix 90-Second Spinner Freeze and Surface Real Claude Lead Progress

Deliver Option A `(10672)` with the mechanisms settled in `(10675)`–`(10678)` and
`(10691)`–`(10697)`.

1. **90-second spinner freeze fix** `(10675)`: mark daemon-owned hosted sessions
   (`InProcessLive`) with `data-live-hosted="1"` and exempt their running turns
   from the client-side stale timer on every backend; file-backed sessions keep the 90s
   fallback. Lift the exemption while the page's stream is down `(10695)`.
   Touches `pageview_session.go`, `assets/dashboard.tmpl`,
   `assets/dashboard-conv-motion.js`, `assets/dashboard-conv-motion-engine.js`,
   `assets/dashboard-stream.js`, and `testdata/conv-extra-motion.test.cjs`. Do not edit
   `testdata/pre_effects/dashboard.tmpl`: it is a SHA-pinned frozen fixture with
   no parity requirement.
2. **Claude lead sub-phase progress** `(10676)`: surface `content_block_start`
   from `wsagent/claude_control_events.go` through `wslive` (`state.go`,
   `state_projection.go`, `snapshot.go`) as the synthetic generating projection
   on the `(10696)` carrier,
   clear it order-independently, and render the distinct `'preparing <tool>'`
   wording in `assets/dashboard.tmpl` and `wsi18n/tables/*.json`, without
   disturbing active or finished batches or batch counters.
3. **Claude lead liveness pulse and thinking-token progress** `(10677)`:
   - Set `spec.Holder.ringPulse` to the `ws_activity` payload for Claude leads
     (`wsagent/claude.go`, `claude_protocol.go`, `claude_events.go`) and ignore
     `ws_activity` in `wsagent/audit_claude.go`.
   - Before building the token counter, capture one real lead turn that thinks
     with partial messages on and add it as a sanitized fixture. It must settle
     whether `system/thinking_tokens` arrives and its order relative to
     `content_block_start`. If the line is absent, leave the counter out, finish
     the rest of the phase, and report to the lead. Do not un-skip deltas
     `(10677)`.
   - Consume `system/thinking_tokens` (`{type:"system",
     subtype:"thinking_tokens", estimated_tokens, estimated_tokens_delta,
     session_id, uuid}`) for leads at about a 1s throttle into
     `GeneratingView.Tokens` (`tokens,omitempty`) and render `'· ~N tokens'`,
     omitting it when zero or absent. Apply it only while the lead's generating
     state is `thinking` `(10692)`.
   - Project `Lead.LiveAt` into `.activity` and show the quiet-time note
     `(10691)`, `(10694)`, `(10697)`. The client decides when to show it, because a quiet
     child sends no update that could re-render the page. Hide it when a newer
     `LiveAt` arrives or the generating state clears. A new `data-f` kind must be
     added to both the `tickTrack` whitelist and the `rel` list in `fmtTime`, or
     it formats once and never ticks.
   - Test the counter against the recorded fixture series (see Constraints,
     thinking-token semantics) and against the new capture. Cover the 1 Hz
     snapshot cost with a fake-clock mapper test that a burst of token lines
     yields at most one live event per second, and confirm by reading that
     `NotifySessionState` still invalidates the directory only on a task or turn
     state change.
4. **Expected touch surface:**
   - `agents-plugin-tool/internal/wsagent/{claude.go, claude_protocol.go, claude_events.go, claude_control_events.go, audit_claude.go}` and tests (`claude_partial_test.go`, `audit_capture_test.go`, one new sanitized `testdata/` recording)
   - `agents-plugin-tool/internal/wslive/{state.go, state_projection.go, snapshot.go}` and `state_test.go`
   - `agents-plugin-tool/internal/wsdashboard/{pageview.go, pageview_session.go, assets/dashboard.tmpl, assets/dashboard-conv-motion.js, assets/dashboard-conv-motion-engine.js, assets/dashboard.js, assets/dashboard-ticks.js, assets/dashboard-stream.js, testdata/conv-extra-motion.test.cjs}` and pageview tests (including `conv_extra_motion_test.go`)
   - `agents-plugin-tool/internal/wsi18n/tables/*.json`
5. **Verification boundary** `(10678)`:
   - Targeted Go tests: `internal/wsagent`, `internal/wslive`,
     `internal/wsholdergo`, `internal/wsi18n`, `internal/frontendcontract`, and
     `internal/wsdashboard` with a targeted `-run`.
   - From `agents-plugin-tool/`: `node frontend/build.mjs --install`,
     `npm run --prefix frontend verify`,
     `python3 scripts/generate-package-assets.py`
   - From `agents-plugin-tool/internal/wsdashboard/`, after the build above:
     `node --test ./testdata/conv-extra-motion.test.cjs`
   - `go test -tags browser -run 'TestConvExtraMotion' ./internal/wsdashboard`
     (no unfiltered browser suite).
   - Quiet-note cases: shown past the threshold, hidden after a new pulse, absent
     without `LiveAt`, not carried over from an earlier block, still shown with
     Extra Motion off, hidden while the stream is down. Use a fake clock and
     drive the tick through `tickTimes`, not a direct `fmtTime` call.
   - Stale cases: a hosted turn keeps animating past 90s while connected, and
     falls back 90s after the stream drops, even when `data-activity-at` is already
     old; a reconnect resumes the animation.

### Result (d35a6945bf) - 2026-12-30

Implemented the complete phase across the Claude mapper, hosted live reducer,
dashboard motion and shared clock, and all 11 locales. Hosted running turns
retain motion while the live stream is connected; disconnect fallback starts at
the drop and reconnect resumes motion. Lead preparation, thinking estimates,
and quiet time remain independent of real tool-batch accounting and context
usage. Holder pulses never restore generation and are excluded from audit.

- **Capture gate:** committed sanitized real CLI 2.1.358 partial-message evidence
  in `a183db0470`: thinking block start precedes estimates 50/350/550. The
  estimate counter is included; thinking/signature/input-JSON delta filtering
  remains unchanged. One real request was captured; fake-clock tests cover
  block/request reset and the one-second event throttle.
- **Compatibility:** T0 against v0.57.1, additive omitempty snapshot fields and
  existing ring-pulse negotiation; internal inputs use empty-AgentID KindAgent
  and json:"-" fields. No compatibility-ledger row is needed.
- **Verification:** focused wsagent tests (21), wslive test compilation and
  reducer/projection regressions, wsholdergo parity/pulse tests (3), dashboard
  projection/render tests (10), motion Node tests (64), related stream/VM tests
  (84), quiet/ticker tests (40), and all wsi18n tests (42, including
  TestEveryEnglishKeyIsUsed) passed. Final-head
  `go test ./internal/wsagent -run '^TestCommonCodeHasNoHarnessNameBranch$'`,
  TestWindowsTestStaticGuards and TestTestwaitRatchet passed; baseline files
  have no diff.
- **Frontend/integration:** `node frontend/build.mjs --install` built 109
  bundles; `npm run --prefix frontend verify` passed typechecking, Node
  suites (5837 pass/3 skip; 5686 pass/3 skip; 322 pass/0 skip), and frontend
  source/JS-wait contracts. Both
  `python3 scripts/generate-package-assets.py` and its `--check` passed.
  Local headless
  `go test -count=1 -v -tags browser -run '^TestConvExtraMotion' ./internal/wsdashboard`
  passed both tests, including dark/light, settings synchronization, hover
  mute and reduced motion. Compiler/test warning count: 0; each remote
  invocation emitted one existing SSH transport warning.
- **Review:** independent full correctness, fit, test and performance :large
  reviews are clean over
  `f59783975154ae5f1a1ed1dc18c2919255ad3b47..d35a6945bfcf78f54ef1f297e38b691205581505`.
  Authenticated read-only receipts: poutregaliaslamcabdriver,
  wildlyhalfcopierunstitch, helpfulslappingconsultbunt and
  threefoldtranspirezippyivy. Every findings artifact was inspected; no
  escalation signal or Critical/Important finding. Fit noted two Minor items:
  raw phase strings instead of existing constants, and a second JSON decode
  while generating.
- **Preserved boundaries:** both frozen fixtures retain their original blobs;
  no new wait baselines. Source inspection confirmed NotifySessionState
  invalidates the remote directory only for task/directory or turn changes.
- **Omitted:** no unfiltered backend race/browser suite under the bounded
  verification contract. Generic frontend suites skipped five unrelated
  optional Chromium cases and one built-in skipped case; the requested real
  Chromium motion acceptance ran and passed. No merge, push or live-daemon
  access.
