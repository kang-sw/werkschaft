---
title: "EphemeralPool 보조 호출 통합 실시간 감사 UI: RAM 링 버퍼와 하단 바 매트릭스·감사 팝업"
related:
  261201-feat-ws-compact-pooled-summarizer-and-restore-dedup: sibling; its Phase 2 summarizer calls EphemeralPool.Execute and is covered by this hook once both land
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 69650242dc504b42
sage-review-completeness-reviewed: 69650242dc504b42
completed: 2026-12-01
---

# EphemeralPool audit UI: in-memory call log, bottom-bar matrix, audit popup

## Background

Every auxiliary one-shot or bounded-rotation agent call runs through
`EphemeralPool.Execute` (`agents-plugin-tool/internal/wsagent/ephemeral_pool.go`):
the Dynamic Tier Classifier (`internal/mcp/dynamic_tier_router.go`), the
Companion Director/Puppeteer (`internal/wsdashboard/companion_director.go`,
bridged by `companionPoolAdapter` in `cmd/ws-mcp/dashboard.go`), Worker
Supervisor Stage 1/2 (`internal/wsagent/supervisor.go`, `supervisorStage`),
and the upcoming compaction summarizer
(`261201-feat-ws-compact-pooled-summarizer-and-restore-dedup` Phase 2).
These calls are invisible today: a caller that falls back on timeout, schema
violation, or start failure leaves no trace of what was sent, what came back,
or how long it took.

Goal: one live audit surface for all of them in the dashboard shell's
bottom-right bar, fed by a single hook inside `EphemeralPool.Execute` and an
in-memory call log, with zero disk file I/O.

Approved visual and interaction reference (mockup v2, committed at
`7eb808b5f`):
`ai-docs/assets/mockups/261201/ephemeral-pool-audit-ui/index.html`
(with `styles.css`, `app.js`, `mock-api.js` beside it). It is authoritative
for layout, placement, states, and interaction except where `## Decisions`
below overrides it.

## Decisions

- **Single hook, all callers** (owner `(1938)=ok`). Record inside
  `EphemeralPool.Execute` only, so every current and future caller is covered
  without per-caller logging. Rejected: per-caller logging (drifts, misses the
  summarizer). Out of scope: `/audio/transcriptions` and main hosted agent
  turns.
- **Lifecycle states** (`(1938)`): `queued -> starting | resetting -> running
  -> succeeded | failed | timed_out | cancelled`. `starting` when the slot has
  no process and `startSlot` runs; `resetting` when `shouldReset` triggers
  `resetOrRestart`; a failed reset that closes the process continues
  `resetting -> starting` (`resetOrRestart` then `startSlot`); a warm slot
  goes straight from `queued` to `running`. A failure before the gate
  (invalid schema, unknown harness, closed pool) goes `queued -> failed`.
- **(T12) Context endings classify by `callCtx.Err()` at the moment
  `Execute` returns**, not by code path or by which context fired:
  `context.DeadlineExceeded` -> `timed_out` / `error_code: timeout`,
  whether the deadline came from the caller's context or from
  `req.Timeout` (the call's effective derived deadline); `context.Canceled`
  (caller cancel or pool shutdown through `deriveCallContext`) ->
  `cancelled` / `error_code: cancelled`. The `timedOut` handoff in
  `Execute` records whichever applies. T12 applies only when the returned
  error is a context error (`errors.Is(err, context.Canceled)` or
  `errors.Is(err, context.DeadlineExceeded)`) or the call took the
  `timedOut` handoff; every other result keeps its own outcome
  (`succeeded`, or `failed` with `start_failed`, `turn_failed`,
  `invalid_json`, `schema_violation`, ...) even if the context has expired
  by the time `Execute` returns. Rationale: `runTurn` reports
  `timedOut=true` on any `callCtx.Done()` (`ephemeral_pool.go` `runTurn`),
  and the companion director sets a caller deadline equal to its `Timeout`
  (`companion_director.go`), so path- or source-based rules would mislabel
  caller cancels as timeouts and companion timeouts as cancels. Rejected:
  classify by the `timedOut` flag; classify by which context ended.
- **In-memory only, zero file touches** (`(1938)`, `ai-docs/manuals/performance.md`
  Rules 1 and 5). An active map holds in-flight calls and is never evicted;
  a bounded completed ring holds the last **50** finished calls, also bounded
  by a total body-byte cap ((1977); oldest evicted first; the newest finished entry is
  always kept). Nothing is persisted, so no storage type applies; the log is
  empty after a daemon restart. Rejected: `wsauditstore` segment ring
  (persists to disk).
- **Redact, then truncate** (`(1938)`). Each body field (`system_prompt`,
  `prompt`, `output`, `error`) is redacted in full with `wsredact.Redact`
  before capping, in the order `wsauditstore/prepare.go` (`prepareBody`)
  uses; then a **64 KiB** total (32 KiB head + 32 KiB tail) cap per field on rune boundaries with the
  `capBody` semantics. Each field exposes `original_bytes`, `truncated`, and
  its redaction count. Share the helper with `wsauditstore` rather than
  copying it if the package boundary allows.
- **Raw rejected output kept** (`(1938)`). On `ErrInvalidJSONResponse` or
  `ErrSchemaViolation`, `output` holds the raw reply the model produced (not
  the empty string the caller receives) and `flags.rejected` is true; on
  success `output` holds what the caller received.
- **Token usage is reported, never estimated** (`(1938)`). When no usage is
  reported, `usage` is `null` and the UI shows `N/A`.
- **(T9) Usage = sum of the turn's `Event.TokenUsages` deltas.** `runTurn`
  sums every `TokenUsageDelta` (`internal/wsagent/backend.go`) arriving
  between `Send` and `TurnEnd`, across models, into one usage value; `null`
  when none arrived. Summing over reporting-backends-only - the claude, codex,
  pi and acp mappers emit deltas, possibly several per turn and per model,
  so taking only one would undercount. Rejected: `Live.Context.Tokens`
  (context-window size, not per-turn usage, which `runTurn` reads today
  for rotation only).
- **Additive T0 HTTP + rail event** (`(1938)`, `ai-docs/manuals/release-compatibility.md`).
  New routes and one new event name on the existing `/rail/events` stream; no
  existing route, event, or payload changes. Contract in `### Contract`
  below.
- **Owner authorization** (`(1939)=a`): one ticket covering backend and
  frontend phases, referencing mockup v2, promoted to `ready/` after sage
  design and completeness review.
- **(T1) Caller attribution travels on the request.** Add an optional
  `Attribution` value to `EphemeralRequest` (role, tier label, owning session
  reply ID); each caller fills it. The zero value records as role
  `unattributed`. `CompanionEphemeralRequest` gains the same three fields and
  `companionPoolAdapter` copies them, because `wsdashboard` cannot import
  `wsagent`. Rejected: inferring role from the system prompt or slot key
  (fragile, no session).
- **(T2) Recorder owned by the pool, consumed through a narrow interface.**
  `wsagent` owns the call log beside the pool (one instance per pool);
  `wsdashboard` reads it through a small interface it declares (list, get,
  revision/notify), bridged in `cmd/ws-mcp/dashboard.go` like
  `companionPoolAdapter`. Rejected: a global singleton (breaks tests that
  build several pools).
- **(T3) Rev-only rail event with badge counts.** `ephemeral-calls` carries
  `{"rev":N,"on":n,"err":m}` only, never bodies or rows, following the
  rev-only rail event `account-changed` in `internal/wsdashboard/sse.go`
  (`execjobs` is the session-stream analogue). Unlike `account-changed`,
  which seeds its sent rev so nothing goes out on connect, the stream
  starts from a `-1` sentinel as `execjobs` does, so every (re)connected
  local stream gets the current counts at once. The badge updates from the event alone; the
  popover re-reads the list route only while open. The server emits on
  state transitions only (no tick events); the client derives live durations
  from timestamps. Rejected: snapshot-in-event as in `mock-api.js` (pushes
  rows to every rail subscriber on every transition).
- **(T4) Local viewers only.** Both routes are gated by `localViewer(r)`
  (`internal/wsdashboard/access.go`) after the daemon's access guard; a
  non-local viewer (LAN token) gets 404 as if the routes did not exist, the
  rail stream sends `ephemeral-calls` only when `localStream` is true (the
  `account-changed` precedent in `sse.go`), and the shell hides the trigger
  when the list route answers 404. `localViewer` over the
  access-guard-only gate - prompt and output bodies, even redacted, carry
  project text a LAN viewer should not read; the gate matches the stricter
  of the two existing bottom-bar precedents. Rejected: the `GET /holders`
  gate (access guard only; a LAN-token viewer reads it, only its
  `POST /holders/<id>/stop` 404s a non-local viewer, `holders.go`, commit
  `fc9e3677`), which exposes bodies to LAN viewers.
- **(T5) Frontend split per `ai-docs/manuals/frontend-typescript.md`.** The
  popover matrix, audit window, and their pure logic (status mapping,
  filters, formatting, truncation notices) are a new TypeScript module under
  `agents-plugin-tool/frontend/src/` compiled to `generated/*.mjs` and loaded
  on first open; the server-rendered trigger, the rail-popover-controller
  kind registration, and the rail-event hook are small edits to the existing
  classic scripts, which are not converted.
- **(T6) Mockup deviations.** The ring capacity is 50 (mockup shows 16). The
  mockup's `mock-api.js` snapshot event and 250 ms tick are simulation only
  (see T3).
- **(1976) No cancel action.** The mockup's audit-window cancel button
  (`#ep-au-cancel`) is not shipped: the confirmed `(1938)` contract is
  read-only (two GET routes and one event), and cancelling another caller's
  context would add a write route outside it. Rejected: a
  `POST /api/ephemeral/calls/<id>/cancel` route (new write surface, caller
  fallback semantics unreviewed).
- **(1977) Completed-ring byte cap is 8 MiB** of stored body bytes (after
  redaction and the 64 KiB per-field cap) across the 50 entries; active
  entries do not count toward it. 8 MiB over 50 entries - the worst case
  (4 fields x 64 KiB x 50 = 12.5 MiB) stays bounded while typical calls of a
  few KiB never hit it. Rejected: no byte cap (unbounded worst case),
  2 MiB (evicts large compaction summaries early).
- **(T10) Tier router gets the reply ID as a parameter.** Both callers of
  `maybeRouteDynamicTier` in `internal/mcp/agent_tools.go` - the
  `agent.spawn` handler (`s.mailboxReplyID(key)`) and `handleAgentForward`
  for a spawned agent's forwarded spawn (`s.mailboxReplyID(trimmedKey)`) -
  resolve the reply ID and pass it in; the router puts it in
  `Attribution.Session`. Reply ID over the ws session key - the shell
  identifies sessions by reply ID, so the session filter matches it
  directly, and session keys are credentials that must not reach an HTTP
  payload.
- **(T11) Companion attribution uses the call's `sessionID`.** The director
  call is about the session it directs (`companionCall.sessionID`, which is
  the Brain session on Brain calls and the focused session otherwise,
  `companion_director.go`); that is the session the filter should match.
  Rejected: always the Brain session (misattributes focused-session
  direction).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/)
- Hook overhead stays off the caller's critical path: record transitions
  under a short lock, redact and cap stored bodies at terminal transition
  only, and never block `Execute` on a slow subscriber. An active entry
  keeps its raw `system_prompt` and `prompt` in memory only until terminal;
  the detail route redacts and caps them on demand per read and never
  serves raw text.
- The timeout handoff path in `Execute` (async `Interrupt` + `Close` after
  `timedOut`) records its terminal state (per T12) when the caller returns,
  not when the async cleanup finishes.
- Shell-owned surface: the trigger, popover, and audit window live in the
  shell (`#shell-bottom`), not in a frame, so they persist across warm
  session swaps.
- UI strings go through `internal/wsi18n` with entries in all 11 locale
  tables (`internal/wsi18n/tables/*.json`).
- Style per `ai-docs/manuals/dashboard-style.md`: borderless tonal surfaces,
  dark and light tokens, reuse of the existing `.rpop` popover and `.au-win`
  audit-window styles (`assets/dashboard-audit.css`,
  `assets/dashboard-audit-window.js`), narrow-viewport clipping guard.
- The trigger's perpetual ON-dot pulse (mockup `ep-pulse ... infinite` on
  `.ep-trigger[data-state="on"] .ep-dot`) animates `transform`/`opacity`
  only, pauses under `:root[data-animation-paused]`, and stops under
  `prefers-reduced-motion`, per `261123-bug-ws-dashboard-webview-idle-cpu`;
  the `frontend-idle.test.js` rate bounds must keep passing.
- Frontend minimal updates per `performance.md`: duration ticking runs only
  while the popover or audit window is open and the tab is visible; rows are
  patched by call id, not rebuilt with `innerHTML` on every event.
- `go test` is not part of ticket creation; implementation verification runs
  per the phases below.

## Prior Art

- `assets/dashboard-holders.js` / `.css`: bottom-bar trigger
  `[dot][icon][count]`, popover kind of the rail popover controller (mutual
  exclusion with Usage), no polling while closed.
- `assets/dashboard-audit-window.js`, `dashboard-audit.css`: draggable
  `.au-win` with tabs, wrap and copy toolbar.
- `internal/wsauditstore/prepare.go` (`prepareBody`, `capBody`): redact-then-cap
  order and head+tail rune-boundary cap.
- `internal/wsdashboard/sse.go`: rev-only events (`execjobs`,
  `account-changed`); `execjobs` is sent on session streams carrying a reply
  id, not on the rail stream (`sse.go#L772-L782`), and `account-changed` is
  the rail-stream event, sent to local viewers only (`sse.go#L792-L800`).

## Prior Decisions

- 261127-feat-ws-ephemeral-lightweight-harness-pool (2026-11-28, commit 9112dd77): "Routed harness-specific ephemeral differences through backend_policy.go ... rather than harness-name branches in common code so TestCommonCodeHasNoHarnessNameBranch stays clean." — bearing: constrains
- 261127-feat-ws-ephemeral-lightweight-harness-pool (2026-11-28, commit 9112dd77): "Extended StartSpec with Ephemeral, inline SystemPrompt, and ephemeralStateDir ... avoiding any parallel process-management layer above Backend/Process." — bearing: supports
- 261128-feat-ws-dashboard-global-holders-popup (2026-11-28, Result 8c8cfd589): "The shell's #botbar mounts a compact Holders trigger (#holders-trigger) at the far right of .bot-right, after .usage-toggle. It opens the upward #holders-pop as rail popover kind holders" — bearing: supports
- (no ticket) fc9e3677 (2026-11-10, commit): "The stop route is gated by localViewer then sameOrigin ...: a non-local viewer gets 404 as if the route did not exist ... The list route tells the page can_stop so a LAN token viewer's card shows no stop button." — bearing: contradiction-candidate
- 261128-feat-ws-dashboard-ide-shell-overhaul (2026-11-28, Decisions): "Add a seamless 26px bottom bar ... holding strictly Global Only controls" — bearing: constrains
- (no ticket) 9a7b4eb9 (2026-11-28, commit): "Preserved .usage-toggle trigger/popover DOM contract ... #slot-bot-right sibling readiness for future Holders button; anchored both #gmenu and .usage-pop upward with viewport clamping and single-popover mutual exclusion" — bearing: constrains
- (no ticket) 7eb808b5 (2026-12-01, commit): "Updated ephemeral-pool-audit-ui interactive mockup to v2 ...: single #holders-trigger-style ON-count badge, compact matrix grid popover, and separate floating .au-win audit log popup." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/ephemeral_pool.go, internal/wsagent/supervisor.go, internal/mcp/dynamic_tier_router.go, internal/wsdashboard/companion_director.go, internal/wsdashboard/sse.go, internal/wsdashboard/daemon_http.go, cmd/ws-mcp/dashboard.go, frontend/src/, assets classic scripts, 11 wsi18n tables |
| scope.surface | cross-module | new T0 routes /api/ephemeral/calls and /api/ephemeral/calls/<id>, new rail event ephemeral-calls, EphemeralRequest.Attribution crossing wsagent, mcp, wsdashboard and cmd/ws-mcp |
| scope.new_public_symbol | yes | EphemeralAttribution, EphemeralRequest.Attribution, the recorder type and its wsdashboard-side interface, CompanionEphemeralRequest attribution fields |
| scope.new_type_contract | yes | EphemeralAttribution struct and the JSON list and detail payloads in Phase 1 Contract |
| scope.test_surface | new-files | no recorder, route or frontend test exists yet; new wsagent recorder tests, wsdashboard route tests, frontend/src/*.test.ts, testdata/ephemeral-audit.browser.cjs; existing ephemeral_pool and supervisor tests stay in scope |
| complexity.reuse_points | confirmed | wsredact.Redact and wsauditstore prepareBody/capBody (unexported, helper must be shared), dashboard-rail-popovers.js kinds holders/usage, dashboard-audit-window.js .au-win, generated module loaded via import("/s/<name>.mjs") as dashboard-companion-clip-v2.js does |
| complexity.side_effect_risk | moderate | hook inside Execute sits on every pool caller's path including the timeout handoff goroutine at ephemeral_pool.go#L446-L476; one pool instance is shared by tier router, supervisor and companion adapter (dashboard.go#L212, L227-L231, L325) |
| risk.correctness | high | eight lifecycle states across gate wait, start, reset, turn and async timeout cleanup, plus ring and byte-cap eviction under concurrency; runTurn reads only Live.Context.Tokens (ephemeral_pool.go#L827-L831), per-turn counters are on Event.TokenUsages (backend.go#L509-L511) which runTurn ignores today |
| risk.fit | moderate | tier router receives only the ws session key (agent_tools.go#L89, mailboxReplyID(key) at L79 yields the reply id); companion call carries a focused-or-Brain sessionID plus isBrain (settled by T10, T11) |
| risk.test | moderate | needs fake-backend lifecycle tests, file-op instrumentation, a Node browser test and a visual comparison; no go test in ticket creation |
| risk.security_or_contract | high | redacted prompt and output bodies are served over HTTP and the rail stream, whose viewers include LAN-token holders; T4 gates routes and event on localViewer / localStream |

## Phases

### Phase 1: Call log, Execute hook, attribution, routes, rail event

Scope:

- `EphemeralRequest.Attribution` (T1) and the recorder (T2) in `wsagent`;
  hook every lifecycle transition in `EphemeralPool.Execute` per
  `## Decisions`.
- Fill attribution at every caller:
  - tier router: role `tier-router`, tier label `classifier`, session = the
    calling session's reply ID (T10);
  - companion director: role `companion-director`, tier label `director`,
    session = the call's `sessionID` (T11);
  - supervisor stages: `supervisor-stage1` / `supervisor-stage2`, tier label
    = the stage's routed tier, session = the supervised worker's
    `rec.ReplyID`.
  Compaction summarizer (`261201-feat-ws-compact-pooled-summarizer-and-restore-dedup`
  Phase 2): whichever of the two tickets lands second sets
  `Attribution{Role: "compaction-summary", Tier: <its routed tier>,
  Session: <the compacted session's reply ID>}` on the summarizer's
  `EphemeralRequest`; if this ticket lands second, its implementer does it
  here. Until then summarizer calls record as `unattributed`.
- Routes, event, and guard per `### Contract`, T3, and T4.

#### Contract

```go
// wsagent
type EphemeralAttribution struct {
    Role    string // stable caller family, e.g. "tier-router", "companion-director",
                   // "supervisor-stage1", "supervisor-stage2", "compaction-summary"
    Tier    string // tier/role label shown in the matrix; "" renders as "—"
    Session string // owning session reply ID for the session filter; "" when none
}

type EphemeralRequest struct {
    // existing fields unchanged
    Attribution EphemeralAttribution
}
```

`GET /api/ephemeral/calls[?session=<reply-id>]` — summaries, active calls
first, then completed, each group newest first:

```json
{
  "rev": 42,
  "capacity": 50,
  "on_count": 2,
  "err_count": 1,
  "total_recorded": 131,
  "evicted_count": 79,
  "calls": [
    {
      "id": "ep_…",
      "seq": 131,
      "status": "queued|starting|resetting|running|succeeded|failed|timed_out|cancelled",
      "role": "supervisor-stage1",
      "tier": "small",
      "session": "<reply-id or empty>",
      "harness": "codex",
      "model": "…",
      "effort": "low",
      "mode": "pure_one_shot|bounded_rotation",
      "created_at": 1764572400000,
      "started_at": 1764572400220,
      "ended_at": null,
      "usage": null,
      "error_code": null,
      "flags": { "redacted": false, "truncated": false, "rejected": false }
    }
  ]
}
```

- `id` is `ep_` plus a random suffix unique within the daemon run; `seq` is
  a per-pool counter starting at 1 (`total_recorded` is its last value).
- Timestamps are Unix milliseconds; `started_at` is when the call entered
  `running` (null if it never did); `ended_at` is null until terminal.
- `harness`, `model`, `effort`, and `mode` echo the request's `Acquire`
  spec as given, so a pre-gate failure (`unknown_harness`,
  `invalid_schema`, `pool_closed`) still shows what was asked for; an empty
  value is `""` and renders as `—`.
- `usage`, when reported: `{"input":n,"output":n,"cache_read":n,"cache_write":n}`
  (absent counters omitted).
- `on_count` counts `queued|starting|resetting|running`; `err_count` counts
  `failed|timed_out` in the retained log.
- `error_code`: `invalid_schema | unknown_harness | pool_closed |
  start_failed | turn_failed | invalid_json | schema_violation | timeout |
  cancelled`, or null.
- `?session=` filters by `session`; counts stay global.

`GET /api/ephemeral/calls/<id>` — the summary plus lazily served bodies;
404 when unknown or evicted:

```json
{
  "...summary fields": "…",
  "system_prompt": { "text": "…", "original_bytes": 812, "truncated": false, "redactions": 0 },
  "prompt":        { "text": "…", "original_bytes": 22480, "truncated": true, "redactions": 1 },
  "output":        { "text": "…", "original_bytes": 240, "truncated": false, "redactions": 0 },
  "error":         { "text": "…", "original_bytes": 160, "truncated": false, "redactions": 0 }
}
```

For an active entry, `system_prompt` and `prompt` are redacted and capped
on demand at read time (never stored redacted until terminal, never served
raw), and `output` and `error` are null until the call ends.
For a terminal entry, `error` is null without an error; an empty `system_prompt`, `prompt`, or
`output` is `{"text":"","original_bytes":0,"truncated":false,"redactions":0}`,
never null. The 64 KiB cap is the total per field: at most 32 KiB head plus
32 KiB tail, as `capBody` splits it. A truncated `text` is head + tail with the
omitted middle removed; the UI renders the omission notice from
`original_bytes` and the returned length.

Rail event on `/rail/events` (SSE and WS): name `ephemeral-calls`, data
`{"rev":42,"on":2,"err":1}`; one per lifecycle transition or eviction,
coalescing allowed.

Verification:

- Go unit tests in `wsagent` with fake backends: each lifecycle path
  (warm, cold start, reset, pre-gate failure, start failure, turn failure,
  invalid JSON, schema violation with raw output kept, timeout during gate
  wait and during turn, caller cancel, pool close) records the right state
  sequence and terminal `error_code`; a failed reset records
  `resetting -> starting -> running`.
- T12 cases: a caller deadline equal to `Timeout` (the companion pattern)
  records `timed_out` / `timeout`; a caller cancel mid-turn records
  `cancelled` / `cancelled` even though the async handoff runs; pool close
  mid-turn records `cancelled`; a schema violation whose context expires
  before `Execute` returns keeps `failed` / `schema_violation`, and a reply
  succeeding at the deadline records `succeeded`.
- Detail of an active entry: `system_prompt` / `prompt` come back redacted
  and capped, `output` / `error` are null.
- Ring: 50-entry and byte-cap eviction, active entries never evicted under a
  burst, `evicted_count` and `total_recorded` correct.
- Redaction before truncation: a secret straddling the 32 KiB head/tail
  boundary is masked; `original_bytes` is the pre-cap redacted length;
  multi-byte runes are not split.
- Zero file touches: no file is opened or written by the recorder (test
  asserts via an instrumented scratch root or file-op counter as other
  performance tests do).
- `wsdashboard` route tests: list shape, `?session=` filter, detail 404 after
  eviction, guard refusal returns 404, and `/rail/events` emits
  `ephemeral-calls` with the rev and counts on connect and after a
  transition, and never to a non-local stream.
- Each existing caller's tests still pass and assert its attribution role.

### Result (37a4a0c6) - 2026-12-01

Implemented the RAM-only `EphemeralCallLog` ring buffer (`50` completed cap, `8 MiB` byte cap, `64 KiB` per-field head+tail rune-safe cap via shared `wsredact.CapBody` with `wsauditstore` delegated), `EphemeralPool.Execute` 8-state lifecycle hooks + T9 `Event.TokenUsages` + T12 `callCtx.Err()` outcome classification, caller attribution across tier router (T10), companion director (T11), and supervisor, plus localhost-only `/api/ephemeral/calls[?session=]`, `/api/ephemeral/calls/<id>`, and `/rail/events` `ephemeral-calls` event (non-local streams suppressed, non-local routes return 404).

Hardened deterministic T12 context-expiry assertions and static+runtime zero-disk-I/O proofs in `ea0a30dd` following `code-review-lite`. Verified on `w5090`: `go test -count=1 -race ./internal/wsredact/...`, `go test -count=1 ./internal/wsauditstore/...`, `go test -count=1 -race -run "TestEphemeral|TestSupervisor" ./internal/wsagent/...`, `go test -count=1 -run "TestDynamicTierRouter" ./internal/mcp/...`, `go test -count=1 -race -run "TestCompanionPoolAdapter" ./cmd/ws-mcp/...`, and `go test -count=1 -race -run "TestEphemeralCalls|TestCompanionDirector" ./internal/wsdashboard/...`.

### Phase 2: Bottom-bar trigger, matrix popover, audit window

Depends on Phase 1 (consumes its routes and event).

Scope, matching mockup v2:

- **Trigger** `button#ephemeral-trigger.ep-trigger` inside `#slot-bot-right`,
  immediately left of `#holders-trigger` (order: `.usage-toggle`,
  `#ephemeral-trigger`, `#holders-trigger`), same dimensions as
  `#holders-trigger`: `[dot][icon][ON count]`. `data-state="on|idle"` from
  `on`; `data-has-err` from `err`; title and `aria-label` summarize ON and
  recent error counts. Participates in the existing `#slot-bot-right`
  overflow collapse (`rail.js`).
- **Popover** `.rpop` kind `ephemeral` of the rail popover controller,
  opening upward over the bar, mutually exclusive with Holders and Usage.
  Header: title, `N ON · count/capacity`, refresh, close. Strip: filter chips
  all / running / errors (client-side) and current-session toggle (re-reads
  with `?session=<current reply id>`, the reply ID of the session the shell
  currently shows, from the same shell state the rail uses for its current
  row; the toggle is disabled when no session is shown), total and evicted
  counts. Matrix
  columns: status · role · tier · harness · model · tokens · duration · time.
  Empty state and the footer note (RAM ring, no disk I/O; click a row to open
  the audit log) as in the mockup. Live updates on `ephemeral-calls` while
  open.
- **Audit window**: clicking a row opens a separate draggable `.au-win`
  (reusing the audit window styles) that lazily reads
  `GET /api/ephemeral/calls/<id>`. Tabs `Prompt` / `System` / `Response` /
  `Meta`; header status pill, role and id, previous/next over the current
  filtered list, close; toolbar wrap and copy. Response on a rejected reply
  shows the raw output with the schema error; truncated fields show the
  omission notice; redacted fields are marked; Meta shows session, harness,
  model, effort, mode, timestamps, durations, and token usage or `N/A`. A
  404 shows an evicted notice. At medium and compact widths the window docks
  to the bottom and is not draggable, as in the mockup.
- No polling while the popover is closed; the badge updates from the rail
  event only.
- i18n keys for every new string in all 11 locale tables.

Verification:

- `npm run verify` (TS typecheck + unit tests for the pure logic: status
  mapping, filters, duration and token formatting incl. `N/A`, truncation
  notice text).
- Browser test under `internal/wsdashboard/testdata/` (as
  `holders-popup.browser.cjs` does): trigger placement and order, popover
  mutual exclusion with Holders and Usage, persistence across a warm
  session swap, row click opens the audit window, tab content, previous/next,
  evicted 404 notice.
- Same browser test, minimal-update checks (`performance.md` Frontend
  Minimal Updates 3, 5, 6): with the popover closed, an `ephemeral-calls`
  event updates the badge and issues no list request; with it closed (and
  with the tab hidden) no duration timer is scheduled; with it open, an
  event changing one call patches that row only (count DOM node
  replacements: other rows untouched).
- ON-dot pulse: `frontend-idle.test.js` covers the new `ep-pulse` rule
  (keyframes touch only `transform`/`opacity`, the rule is paused under
  `:root[data-animation-paused]`, and a `prefers-reduced-motion` rule sets
  `animation: none`), and its rate bounds pass with the trigger in the
  `on` state.
- `internal/wsi18n` key tests pass with the new keys in all 11 tables.
- **Side-by-side visual comparison**: capture the shipped trigger, open
  popover, and audit window in dark and light themes at 1440 px, 900 px with
  a top-bar alert, and 580 px, and compare each against the same state of
  `ai-docs/assets/mockups/261201/ephemeral-pool-audit-ui/index.html`;
  record the captures and any intentional deviation in the Result.

### Result (8c6facc6) - 2026-12-01

Implemented `#ephemeral-trigger` inside `#slot-bot-right` (between `.usage-toggle` and `#holders-trigger`, local viewers only), lazy-loaded compiled TS module `frontend/src/ephemeral-audit.ts` + `frontend/src/lib/ephemeral-audit-logic.ts` served at `/s/ephemeral-audit-<hash>.mjs`, classic shell shim `dashboard-ephemeral.js`, borderless tonal dark+light `dashboard-ephemeral.css`, and 71 `js.ep.*` keys across all 11 `internal/wsi18n` locale tables (with `frontend/src/*.ts` added to `keys_test.go`). Follow-up `ea0a30dd` fixed tooltip ring count to use global `total_recorded - evicted_count`.

Verified on `w5090`: `node frontend/build.mjs --install && (cd frontend && npm run verify)` (158/158 pass), `internal/wsdashboard/frontend-idle.test.js` (new `ep-pulse` opacity/transform, pause, and reduced-motion assertions pass; pre-existing unrelated `.agisland` check in `dashboard-conversation.css` untouched), `go test -count=1 ./internal/wsi18n/...`, `TestCSSClassesDoNotCollideAcrossModules` (zero new collisions), and `WS_REQUIRE_FRONTEND_BUILD=1 go test -count=1 -race -run "TestDashboardAssetSourceAssembly|TestGeneratedAsset|TestEphemeralAuditAssetRoute|TestAuditCSSUsesAuPrefix|TestEphemeralCalls|TestEphemeralTrigger|TestCompanionDirector|TestEphemeralAuditBrowser" ./internal/wsdashboard/...` (including Chromium Playwright checks for closed-popover 0 fetches, hidden-tab timer stop, in-place row patching without DOM replacement, mutual exclusion with Holders/Usage, warm session swap persistence, audit tabs/redaction/truncation/evicted 404, and absent `#ep-au-cancel`).

Side-by-side visual comparison against `ai-docs/assets/mockups/261201/ephemeral-pool-audit-ui/index.html`:
- compared `live-dark-1440.png` vs `mockup-dark-1440.png`: match
- compared `live-light-1440.png` vs `mockup-light-1440.png`: match
- compared `live-dark-900.png` vs `mockup-dark-900.png`: match
- compared `live-light-900.png` vs `mockup-light-900.png`: match
- compared `live-dark-580.png` vs `mockup-dark-580.png`: match
- compared `live-light-580.png` vs `mockup-light-580.png`: match

Intentional deviations from mockup v2:
- Ring capacity is `50` (ticket spec) instead of the mockup's `16`.
- Cancel button `#ep-au-cancel` is omitted per ticket `(1976)` (read-only audit UI).
- Bounded-rotation rows render a `ROT` mode badge rather than the mockup's illustrative `4/8` turn counter.
- Live captures use the default English locale; mockup uses Korean copy.


## Resolution (2026-12-01)

Implemented Phase 1 (RAM-only EphemeralCallLog ring buffer, Execute lifecycle hooks, T9 usage summation, T10/T11 caller attribution, T12 outcome classification, localhost-only routes and /rail/events ephemeral-calls push) and Phase 2 (shell bottom-bar #ephemeral-trigger, lazy TS matrix popover and floating .au-win audit window, 71 i18n keys across 11 locales, idle/minimal-update and Chromium browser tests, and side-by-side visual verification against mockup v2). All Important review findings from code-review-lite fixed and re-verified on w5090.
