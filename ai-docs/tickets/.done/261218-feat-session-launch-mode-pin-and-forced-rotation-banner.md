---
title: 세션 시작 모드 고정 · 변경 감지 채팅 배너 · 강제 회전 압축 적용
parent: 261218-epic-workflow-mode-vanilla-and-registry
blocked-by:
  - 261218-feat-workflow-mode-registry-and-scoped-config
  - 261218-feat-vanilla-mode-tool-hiding-slim-manual-and-context
related:
  261218-feat-session-inplace-clone-and-llm-compaction: context - forced mode-apply rotation must stay orthogonal to read-only clone/move snapshot isolation and honor PendingCompaction reuse
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 034e89724cbffbdd
sage-review-design-reviewed: 034e89724cbffbdd
completed: 2026-12-23
---

# Session Launch-Mode Pinning, Event-Driven Mismatch Banner, and Forced-Rotation Compaction Apply

## Background

Across all four supported harnesses (Claude, Codex, AgY, Pi), `instructions.md` is a launch-only snapshot with no hot reload (`Codex` and `AgY` also have `ResumeReappliesInstructions=false`), and `notifications/tools/list_changed` is never emitted. If `workflow.mode` changes mid-session and tool gating flips live while the system prompt keeps the old workflow manual, the lead becomes desynchronized (telling itself to use hidden tools or missing newly enabled ones) (pending 261218-feat-workflow-mode-registry-and-scoped-config, 261218-feat-vanilla-mode-tool-hiding-slim-manual-and-context). Conversely, if a user has `compaction.lead_mode=native`, ordinary native compaction keeps the running process and leaves stale `instructions.md` stuck in the system prompt.

This ticket pins each live session's effective workflow mode at launch, detects launch-vs-effective mode drift via the existing event-driven SSE/WebSocket stream (zero polling), renders a chat-bottom inline banner before `#qcbox` ("Mode changed — compact & apply now?"), and exposes a dedicated AgentHost action endpoint that performs forced-rotation compaction (`compactRequest{rotate: true, forceRotate: true}` + `restartProcess`) so both `instructions.md` and `<tool-catalog>` refresh cleanly across all 4 harnesses and Werk.

## Decisions

- **(5551, 5554) Pin effective workflow mode per live session via one captured pre-MCP launch target (T0 `Record` member):**
  - Add an additive top-level field `workflow_mode_applied` (Go: `WorkflowModeApplied string \`json:"workflow_mode_applied,omitempty"\``) on `wsagent.Record` (`agents-plugin-tool/internal/wsagent/record.go`), stamped alongside `HarnessInstructionsApplied` (`wsagent/harness_instructions.go:43-70`, `runner_harness_instructions.go:17-38`).
  - **Single captured launch target invariant (epic decision (5554)):**
    1. Capture ONE pre-MCP effective mode target before MCP attachment and pass that same target to manual rendering (`instructions.md`), tool discovery/dispatch, child-tool policy (Child 2's hook), and the applied stamp.
    2. Publish the new `WorkflowModeApplied` stamp ONLY after launch/rotation succeeds; on launch failure, retain the previous `WorkflowModeApplied` state intact.
    3. Concurrent config edits during an in-flight launch/rotation do NOT mutate the in-flight launch; once launch settles, they surface as a new mismatch against the newly applied mode.
    4. **Legacy unstamped live sessions** (records with empty `WorkflowModeApplied` already running across upgrade) preserve their existing prompt mode (`wsflow`) for tool/manual/child behavior until refreshed via rotation — never silently flipping tools live under an unchanged prompt.
  - *Rejected:* Live-mutating tool visibility mid-session without refreshing `instructions.md`, independently resolving live mode per surface, or mutating an unstamped legacy session's tools under its old prompt.
  - **(5562) Legacy unstamped baseline:** a record with empty `WorkflowModeApplied` uses the logical `wsflow` baseline for mismatch comparison and the banner from-mode, preserving decision (5554)'s legacy prompt behavior. The stored stamp stays empty until a successful launch/rotation stamps it — never create a false empty→`wsflow` mismatch.
  - **(5567) Lifecycle capture:** preserve the previously applied mode with validated holder/session provenance on MCP reattachment and on stamped non-instruction-reapplying native resumes (Codex/AgY `ResumeReappliesInstructions=false`, `wsagent/codex.go:58`, `wsagent/agy.go:100`, policy table `wsagent/backend_policy_test.go:58-76`); all resumes/reattachments reuse the prior captured mode even when `ResumeReappliesInstructions=true` (other instructions may refresh); capture a new effective mode ONLY in a fresh launch or explicit rotation, when instructions actually apply.
  - **(5567) Resume/reattach integration rule:** existing harness-instruction stamping/reapply remains — the `applyHarnessInstructionsStamp` consumers (`wsagent/runner_lead_start.go:552`, `wsagent/runner_process.go:724`, gated by `LifecyclePolicy.ResumeReappliesInstructions`, `wsagent/harness_instructions.go:46`, `wsagent/runner_harness_instructions.go:25`) are preserved, not retired; no independent workflow-mode resolution exists in current source to retire. At those reapply callsites preserve the lifecycle captured workflow target and eliminate any newly introduced independent per-surface/resume mode lookup, while preserving existing harness-instruction stamping/reapply.
  - **(5573) Provenance failure:** failed holder/session provenance validation treats the mode stamp as untrusted/unstamped → the logical `wsflow` baseline (decision (5562)); never reuse an unvalidated target or synthesize a persisted applied stamp.
  - **Coherence:** every discovery cache, dispatch, and worker allowlist consumes the same lifecycle target; hosted sessions predating Child 4 retain the existing `wsflow` behavior (Child 2 matching fix).
- **(5551) Event-driven mismatch detection projected through `wsagent.State` (zero polling):**
  - Project launch-vs-effective mode state (`workflow_mode_applied`, `workflow_mode_effective`, `workflow_mode_stale: bool`, `workflow_mode_fallback: bool`) through `wsagent.State` / RAM session metadata into `wslive` snapshot (`wslive/snapshot.go`) — mirroring how `Compacting` is projected from RAM without redundant disk I/O (`wsagent.State.Compacting` `wsagent/runner_state.go:91-98` → `wsdashboard.AgentSessionMeta.Compacting` `internal/wsdashboard/agent_sessions.go:207-234` → `internal/wsdashboard/page_reader.go:373-393`, woken by `publishCompaction` `wsagent/compaction.go:2216-2237`).
  - **(5560) Carrier settlement:** keep the new mode fields mirrored in the additive `wslive` snapshot as already required by parent epic Cross-Child Decisions (5551) / T0 scope and child Phase 1; the dashboard live banner reads the existing `wsagent.State` → `AgentSessionMeta` → `page_reader` RAM projection with event-driven publication, not repeated snapshot disk reads — prefer the mandated wslive mirror plus the current RAM live path over a sole RAM carrier that would drop the parent snapshot contract.
  - **(5561) `workflow_mode_fallback` semantics:** exactly the current live `ResolvedMode.Fallback` (Child 1, decision (5541), pending 261218-feat-workflow-mode-registry-and-scoped-config): `true` only for the automatic RequiresGit plain-folder fallback, `false` for explicit `vanilla`. It is projected metadata and never independently triggers stale/banner/rotation (decision (5553)).
  - Whenever `workflow.mode` changes (via `/api/config/set`, `/api/config/reset`, or `config.tune`), wake active affected session streams through the existing SSE/WebSocket region/state publication mechanism (`wsdashboard/sse.go:20-72`, `wsagent/compaction.go:2219-2237`) — zero browser polling timers.
  - Per epic decision (5553), mismatch compares **effective** mode (`workflow_mode_applied` vs live `EffectiveID`, pending 261218-feat-workflow-mode-registry-and-scoped-config): toggling configured mode between `wsflow` and `vanilla` inside a plain non-git folder (where both resolve to effective `vanilla`) produces `workflow_mode_stale == false` and triggers **no spurious banner or rotation**.
- **(5551) Chat-bottom inline banner before `#qcbox`:**
  - Anchor inside `#convo` immediately before `#qcbox` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl:74`), reusing the `.bpcard` visual/interaction pattern (`assets/dashboard-bootstrap-prompt.js:131-149`, `assets/dashboard-bootstrap-prompt.css:3-19`) and generation-guarded controller pattern (`assets/dashboard-leads.js:373-405`).
  - Banner copy (localized across all 11 `wsi18n` tables) shows the active pinned mode vs the newly configured mode (e.g., `wsflow → vanilla` or `vanilla → wsflow`) with two actions:
    1. Primary button: **"Compact & Apply"** (triggers forced-rotation compaction and disables while compacting).
    2. Secondary button: **"Later"** (dismisses banner for the current mismatch pair; reappears if the target mode changes again or on next mismatch).
  - Banner auto-clears as soon as the session rotates onto the new mode (`workflow_mode_applied == workflow_mode_effective`) or if the user reverts `workflow.mode` back to the pinned mode.
- **(5551) Dedicated forced-rotation compaction endpoint across all 4 harnesses + Werk:**
  - Register a dedicated AgentHost action endpoint `POST /agents/<replyID>/apply-workflow-mode` in `agents-plugin-tool/internal/wsagent/http.go`, following the `auth-refresh` precedent (strict-body decode at `http.go:380-390` via `decodeStrictFields` at `http.go:736-765`); register the route in the POST gate (`http.go:232-259`) and the trusted `leadControl` list (`http.go:682-686`). The generic `settings` route (`http.go:526-534`) uses permissive decode, so only its trusted-write gate carries over.
  - Request/response contract (literal):
    ```json
    // POST /agents/<replyID>/apply-workflow-mode
    // Request body (strict decode; empty {} allowed):
    { "expected_mode": "vanilla" }

    // 200 OK (rotation queued / started):
    { "ok": true, "status": "queued", "from_mode": "wsflow", "to_mode": "vanilla" }

    // 200 OK (already applied / no-op):
    { "ok": true, "status": "already_applied", "mode": "vanilla" }
    ```
  - **(5572) Busy/conflict contract:** busy/conflict is literal HTTP 409 through the existing AgentHost standard error envelope — handlers return `&requestError{status: http.StatusConflict, msg: <reason>}` (`wsagent/runner_create.go:27-35`), serialized by `writeAnswer` (`wsagent/http.go:801-819`) as `http.Error(w, re.msg, re.status)` (plain-text reason body). The reason distinguishes the two cases: `expected_mode_mismatch` for a stale `expected_mode`, and `conversation_busy` (existing token, `wsagent/auth_refresh.go:86`, `wsagent/account_slots.go:607`) for incompatible in-flight compaction/apply. No alternate success envelope: success remains the JSON shapes above.
  - Execution mechanics:
    - Re-resolves the session's current effective mode, validates optional `expected_mode` against current effective mode (returning HTTP 409 with reason `expected_mode_mismatch` if stale so concurrent changes are never silently misapplied, decision (5572)), and enqueues forced-rotation compaction:
      `&compactRequest{resume: false, rotate: true, forceRotate: true, triggerPath: "workflow_mode_apply"}`
      — mirroring `RefreshAndRotateCompanionPrompt` (`wsagent/companion_prompt_source.go:126-194`) and forcing fresh-process rotation **even when `compaction.lead_mode=native`**!
    - Accepted-target capture (5567): the accepted apply target is captured at acceptance and carried durably with forced intent through queued compaction, `restorePendingCompaction` (`wsagent/compaction.go:111`), and process start; a concurrent later config edit remains a fresh mismatch after the accepted target is applied.
    - Deterministic admission: coalesce duplicate same-target pending applies idempotently; reject incompatible in-flight compaction/apply with an explicit conflict/busy response instead of overwriting or losing the accepted target; preserve the current HTTP success shape for admitted requests.
    - Atomic persistence: persist/restore target + `forceRotate` + trigger atomically before the acknowledged queued response; preserve `Record` T0 unknown fields.
    - For standard harnesses (Claude, Codex, AgY, Pi): performs normal ws-managed summary checkpoint + fresh process rotation (`rotateExternalSession` → `finishExternalSessionRotation` (`wsagent/compaction.go:1510-1621`, `:1623-1744`) → `startOnSlot` (`wsagent/runner_process.go:215-223`) → `startLeadOnSlot` (`wsagent/runner_lead_start.go:24-28`)), rewriting `instructions.md` (with the new mode's workflow manual and updated `WorkflowModeApplied` stamp) and delivering `<ws-restore cause="compaction">` with the fresh `<tool-catalog>`.
    - For durable Werk sessions: explicitly restart the durable Werk process via `c.restartProcess()` (existing prompt-refresh precedent at `wsagent/compaction.go:1276-1309`: restart on the same SessionID before `admitDurableTransition` is acquired — release/avoid the durable transition lock before `restartProcess` reacquires it, retaining checkpoint continuity; durable restart at `wsagent/runner_recovery.go:400-436`) after checkpointing so `startLead()` rewrites `instructions.md`, refreshes `<tool-catalog>`, and updates `WorkflowModeApplied` with full conversation continuity (do NOT rely on non-restarting native compaction; the generic external rotation path currently retires then calls `startOnSlot`, so the explicit durable restart is new wiring).
    - Respect `261218-feat-session-inplace-clone-and-llm-compaction`: never trigger forced rotation from read-only clone/move snapshots, and reuse any unconsumed completed `PendingCompaction` note before invoking an LLM summarizer.
  - *Rejected:* Routing the banner through `/compact` text command in the composer (requires a live running harness and fails to rotate `instructions.md` when `compaction.lead_mode=native`).
- **Compatibility tier — T0 (transparent), patch-safe on `develop`:**
  - `Record.WorkflowModeApplied` is an additive top-level JSON member preserved verbatim across read-modify-write by older daemons via `Record.unknown` in `agent.json` (`wsagent/record.go:276-281`, `:377-472`; JSON unknown round-trip test `wsagent/account_slot_phase1_test.go:13-47`; stronger Record unknown-preservation test `wsagent/ext_chat_access_test.go:17-98`), while `wsmeta` SQLite stores whole JSON snapshots and top-level deltas opaquely (`wsmeta/records.go:72-106`).
  - `wslive` snapshot fields are additive and ignored by older readers (`wslive/snapshot.go:19-33`).
  - `POST /agents/<replyID>/apply-workflow-mode` is a purely additive HTTP action route.

## Constraints

- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`) — preserve `Record` T0 unknown-member round-trip; never bump `Record` `schema_version` or touch `registration.json`.
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`) — zero polling timers; wake dashboard streams only on config/compaction transitions.
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`) — match Werkschaft's borderless tonal `.bpcard` tokens and light/dark themes.
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`) — author the new mode-banner controller in TypeScript under `agents-plugin-tool/frontend/src/` (with unit tests), compiled via `node frontend/build.mjs --install` into `assets/generated/` and served via `generatedAsset`.
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`).
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`).
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`) — unified wait criteria; zero fixed sleeps/timeouts in Go or JS/TS tests.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`).
- Add all new banner UI strings to all 11 `agents-plugin-tool/internal/wsi18n/tables/*.json` locale files.

## Prior Decisions

- 261218-epic-workflow-mode-vanilla-and-registry (2026-12-18, Cross-Child Decisions): "Pin each live session's effective launch mode so mid-session config edits never silently desynchronize prompt vs toolset" — bearing: supports
- 486a3a164374 (2026-12-18, commit): "Preserve Settings TTL, reject stale policy responses, and clear opt-in grants on deselection without mutating in-flight session ..." — bearing: constrains
- d907933b0159 (2026-12-14, commit): "Route takes the trusted local same-origin gate unconditionally (like harness/companion-choice) and is also listed in leadControl. Strict fields decode." — bearing: constrains
- 201c611eb1e9 (2026-12-17, commit): "The owning loop publishes pending work under mu. Separate resume intent lets publishCompaction expose requests queued or cancelled while kick is blocked by a running advisory." — bearing: constrains
- 0d1ef01d9f23 (2026-12-17, commit): "Rendered via dedicated #mmwbox container inside {{if .Hosted}} alongside #qcbox/#apbox ... Alternative rejected: reusing #qcbox (skipped for workers and coupled to quota/failure states)" — bearing: constrains
- 6a3697b28ebe (2026-11-25, commit): "T0 transparent — pure dashboard template/JS/CSS and 11-locale i18n additions over existing Phase 2 HTTP routes and JSON fields; older binaries ignore unknown UI assets and fields." — bearing: supports
- 81a47b5b778c (2026-12-09, commit): "Record gains only omitempty Playbook/Role (no authority, per 261115 Decision 8 / (3145)=a)" — bearing: supports
- b4cf40ee6b33 (2026-12-15, commit): "261215-bug-sweep15-cross-workspace-move-hardening C05/C07 requires an idle snapshot without suspending a Clone source. Compare actor generations from readiness through the lease and off-actor reads" — bearing: constrains
- `261218-feat-session-inplace-clone-and-llm-compaction` (`ready/`): Prohibits clone/move read-only summarizers from mutating rotation state (`retireBeforeSummary`, `startPooledRotation`, `PendingCompaction`) and requires reusing an unconsumed completed `PendingCompaction` note — bearing: constrains.

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/, agents-plugin-tool/internal/wslive/, agents-plugin-tool/internal/wsdashboard/, agents-plugin-tool/frontend/src/, agents-plugin-tool/internal/wsi18n/ |
| scope.surface | cross-module | new apply-workflow-mode HTTP action and Record field WorkflowModeApplied consumed by wsdashboard session metadata and the frontend banner controller |
| scope.new_public_symbol | yes | WorkflowModeApplied record member, workflow_mode_applied/effective/stale/fallback state fields, apply-workflow-mode POST action route |
| scope.new_type_contract | yes | Record.workflow_mode_applied JSON member, expected_mode request and status JSON contract, compactRequest triggerPath workflow_mode_apply |
| scope.test_surface | new-files | new frontend banner .test.ts module plus new Go Record round-trip and forced-rotation acceptance tests named in Phase 1 |
| complexity.reuse_points | confirmed | .bpcard banner pattern, publishCompaction wake path, RefreshAndRotateCompanionPrompt rotation chain, decodeStrictFields trusted gate, wsi18n locale tables |
| complexity.side_effect_risk | high | forced rotation retires and restarts live harness processes and rewrites instructions.md and the tool catalog of a running session |
| risk.correctness | high | per-harness rotation semantics differ (ResumeReappliesInstructions, durable Werk restart) and stale-instruction desynchronization is the failure mode being fixed |
| risk.fit | moderate | the new action and state fields follow the auth-refresh and companion-rotation precedents but add a new endpoint, fields, and banner |
| risk.test | high | cross-harness rotation plus the frontend banner need new test files under the unified wait ratchet and Windows static guards |
| risk.security_or_contract | high | the new POST route must join the trusted leadControl gate with strict decode and the T0 Record additive contract must not regress |

## Phases

### Phase 1: Pin launch mode, publish event-driven mismatch, add forced-rotation apply endpoint, and wire chat-bottom banner

1. **Launch-mode pinning (`internal/wsagent/`, `internal/mcp/`):**
   - Add additive `WorkflowModeApplied` to `wsagent.Record` (`record.go`) and implement the single captured pre-MCP launch target contract (epic decision (5554)): capture one effective target before MCP attachment, pass it to manual rendering, tool discovery/dispatch, child-tool policy (Child 2's hook, pending 261218-feat-vanilla-mode-tool-hiding-slim-manual-and-context), and stamp `WorkflowModeApplied` ONLY after successful launch/rotation (retaining previous applied state on launch failure; legacy unstamped live sessions preserve existing `wsflow` prompt mode until refreshed; an empty stamp uses the logical `wsflow` baseline for mismatch and banner from-mode and stays empty until a successful launch/rotation stamps it — never a false empty→`wsflow` mismatch, decision (5562)).
   - Lifecycle capture (decision (5567)): on MCP reattachment and stamped non-instruction-reapplying native resumes (Codex/AgY), preserve the previously applied mode with validated holder/session provenance; all resumes/reattachments reuse the prior captured mode even when `ResumeReappliesInstructions=true` (other instructions may refresh); capture a new effective mode only in a fresh launch or explicit rotation when instructions actually apply. Existing harness-instruction stamping/reapply remains (the `applyHarnessInstructionsStamp` consumers are preserved, not retired); at the runner_lead_start/runner_process reapply callsites preserve the lifecycle captured workflow target and eliminate any newly introduced independent per-surface/resume mode lookup. Every discovery cache, dispatch, and worker allowlist consumes the same lifecycle target; hosted sessions predating Child 4 retain the existing `wsflow` behavior (Child 2 matching fix).
2. **Mismatch detection & event-driven broadcast (`internal/wsagent/`, `internal/wslive/`, `internal/wsdashboard/`):**
   - Project `workflow_mode_applied`, `workflow_mode_effective`, `workflow_mode_stale`, and `workflow_mode_fallback` through `wsagent.State` into `wslive` snapshot (`wslive/snapshot.go`) from RAM (zero redundant file I/O); the banner reads the RAM live metadata, and the additive snapshot mirror must stay consistent with it without redundant hot-path I/O (decision (5560)); `workflow_mode_fallback` mirrors the live `ResolvedMode.Fallback` exactly (decision (5561), Child 1 (5541)) and never independently triggers stale/banner/rotation (decision (5553)).
   - Hook config mutation notifications (`workflow.mode` changes via `/api/config/set`, `/api/config/reset`, or `config.tune`) to notify active sessions and push an SSE/WebSocket wake immediately without polling.
3. **Forced-rotation apply action (`internal/wsagent/`):**
   - Add `POST /agents/<replyID>/apply-workflow-mode` in `wsagent/http.go` (strict body decode via `decodeStrictFields`, registration in the POST gate `http.go:232-259` and trusted `leadControl` list `http.go:682-686`, `expected_mode` conflict check). Busy/conflict: literal HTTP 409 through the standard error envelope (`requestError` `runner_create.go:27-35` serialized by `writeAnswer` `http.go:801-819`), reason distinguishing `expected_mode_mismatch` from `conversation_busy` (decision (5572)).
   - Wire runner method queuing `&compactRequest{resume: false, rotate: true, forceRotate: true, triggerPath: "workflow_mode_apply"}`, bypassing `compaction.lead_mode=native`'s in-place non-rotating path so fresh-process rotation rewrites `instructions.md` and refreshes `<tool-catalog>` across Claude, Codex, AgY, Pi, and explicitly invokes `c.restartProcess()` for durable Werk sessions.
   - Capture the accepted apply target at acceptance and carry it durably with forced intent through queued compaction, `restorePendingCompaction`, and process start; a concurrent later config edit remains a fresh mismatch after the accepted target is applied (decision (5567)). Coalesce duplicate same-target pending applies idempotently; reject incompatible in-flight compaction/apply with explicit HTTP 409 busy (`conversation_busy`) instead of overwriting or losing the accepted target, preserving the current HTTP success shape for admitted requests (decision (5572)). Persist/restore target + `forceRotate` + trigger atomically before the acknowledged queued response, preserving `Record` T0 unknown fields.
   - Update `WorkflowModeApplied` only after rotation succeeds (retaining previous applied mode on failure; leaving any concurrent config change as a fresh mismatch), clear resolved mismatch state, and publish compaction/state wake (`publishCompaction`).
   - Guard against interfering with read-only clone/move summarizers and honor `PendingCompaction` reuse per `261218-feat-session-inplace-clone-and-llm-compaction`.
4. **Chat-bottom inline banner (`agents-plugin-tool/frontend/src/`, `internal/wsdashboard/assets/`, `internal/wsi18n/`):**
   - Author a new TypeScript module under `frontend/src/` (plus `.test.ts`) rendering the `.bpcard` mode-change banner anchored immediately before `#qcbox` (`dashboard.tmpl:74`), with generation guards, busy/compacting state, "Compact & Apply" POST to `/agents/<replyID>/apply-workflow-mode`, and "Later" dismiss (resetting if target mode changes).
   - Add localized strings to all 11 `internal/wsi18n/tables/*.json` tables, build with `node frontend/build.mjs --install`, and wire module loading on hosted lead session pages.
5. **Tests (honoring epic decisions (5553) and (5554)):**
   - Go tests:
     - `Record` T0 unknown-field round-trip (JSON + `wsmeta` SQLite).
     - **RAM live metadata / snapshot consistency (5560):** the additive `wslive` snapshot mirror stays consistent with the RAM live metadata the banner reads, with event-driven publication and no redundant hot-path disk I/O.
     - **Fallback-flag semantics (5561):** `workflow_mode_fallback` mirrors `ResolvedMode.Fallback` exactly — explicit `vanilla` yields `false`, automatic RequiresGit plain-folder fallback yields `true`; the projected flag alone never triggers stale/banner/rotation (decision (5553)).
     - **Legacy unstamped baseline (5562):** an unstamped record shows no mismatch against the logical `wsflow` baseline (never a false empty→`wsflow` mismatch), while an unstamped record whose effective mode is `vanilla` shows a real mismatch with from-mode `wsflow`; the stored stamp stays empty until a successful launch/rotation.
     - **Lifecycle capture (5567):** daemon restart/reopen/config edits then later rotation — previously applied mode preserved on MCP reattachment and on both reapplying backends (Claude/Pi/Werk, `ResumeReappliesInstructions=true`, other instructions refreshed) and non-reapplying backends (Codex/AgY); new effective capture only in a fresh launch or explicit rotation when instructions actually apply; existing harness-instruction stamping/reapply behavior unchanged.
     - **Apply admission/persistence (5567):** acceptance→start interval, restart recovery, native mode, duplicate same-target coalescing, conflicting in-flight busy/conflict (HTTP 409 with the distinct reasons per (5572)), and rotation failure retaining prior applied mode; concurrent later config edit remains fresh mismatch after the accepted target applied; atomic target+forceRotate+trigger persistence precedes the acknowledged queued response.
     - **Provenance failure (5573):** mismatched holder/session provenance treats the mode stamp as untrusted/unstamped (logical `wsflow` baseline per (5562)); never reuse an unvalidated target or synthesize a persisted applied stamp; no false empty→`wsflow` mismatch.
     - **Plain-folder acceptance (5553):** Git-less plain folder falls back to `vanilla` and toggling configured mode between `wsflow` and `vanilla` produces `workflow_mode_stale == false` with zero spurious banner or rotation.
     - **Git-backed bidirectional rotation acceptance (5553, 5554):** both `wsflow → vanilla` and `vanilla → wsflow` forced rotations under BOTH `compaction.lead_mode=ws` and `compaction.lead_mode=native` plus explicit durable Werk `c.restartProcess()` path, verifying regenerated `instructions.md` + `<tool-catalog>`, concurrent config edit (HTTP 409 `expected_mode_mismatch` per (5572) / fresh mismatch after settlement), launch failure retaining previous `WorkflowModeApplied`, and legacy unstamped live session preserving `wsflow` until refresh.
   - Frontend tests: `npm run --prefix frontend verify` covering banner show/hide, dismiss/re-show on new target mode, POST payload, busy disable, and auto-clear after rotation; `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`, and `internal/wsi18n` key parity.

**Verification boundary:**
- `go -C agents-plugin-tool test ./internal/wsagent ./internal/wslive ./internal/wsdashboard ./internal/mcp ./internal/wsi18n ./internal/frontendcontract ./internal/wstestutil`
- `node agents-plugin-tool/frontend/build.mjs --install && npm run --prefix agents-plugin-tool/frontend verify`
- Fast-verification-first policy: run targeted `-tags browser -run` only if debugging a live DOM issue; do not run unfiltered browser suites.

### Result (3c9b7bd0b1) - 2026-12-23

- Hosted leads capture one mode for the launch instructions, catalog and MCP attachment. A validated stamp survives reattachment. Legacy and untrusted stamps use the logical `wsflow` baseline. Silent router and board launches inherit the lead restriction through the separate deny-only `ParentWorkflowMode`, including checks before worker reuse.
- Config changes update resident lead metadata and its snapshot mirror. A localized card before the chat composer offers Compact & Apply or Later. Fallback alone does not display the card. The apply endpoint persists the accepted target before acknowledgement, coalesces duplicates, distinguishes the two 409 reasons and forces a fresh launch or durable Werk restart. Settlement preserves the old stamp on failure and exposes a subsequent mode change as a new mismatch.
- T0 storage compatibility follows the existing top-level JSON preservation path. The new writer adds the fields in `internal/wsagent/record.go:318-332`. At `fae6a41762`, that file's lines 429–484 and 492–508 retain and re-emit unknown fields. On reopen, `workflow_mode_launch.go:32` and `workflow_mode_apply.go:38` read the stamp and intent. JSON and SQLite round trips passed.
- Frontend build, package asset check and npm verification passed (7,616 passed, 6 skipped). Go vet and Windows amd64 test compilation passed for all six changed packages. The eight Go test packages passed on the final candidate after reruns with four base failures excluded from wsdashboard. Frontend contracts, all 11 locale tables, the wait ratchet and Windows static guards passed.
- Focused two-CPU race checks passed five times. Full cmd/ws-mcp, wslive, wsi18n and split dashboard race checks passed with the same dashboard exclusions. The wsagent and MCP split runs encountered Git crashes, sanitizer runtime errors, an intermittent mailbox assertion and a timeout. Both affected wsagent tests and all nine affected MCP tests passed isolated race reruns. Final split runs and retries emitted zero warnings.
- Base archive `fae6a41762` independently reproduced `TestDaemonCloseUnregistersNotifySuppressionAndClosesWatchers`, `TestStreamingTickChangesOnlyTheLiveRegion`, `TestConversationPresentationStyleContract`, `TestCSSInfiniteAnimationBudget`, `TestStopTreeWakeOldPreBarrierMailStaysResidual` and two extra frontend idle checks for the voice LED and CSS selectors. Tests used isolated fixtures. No live daemon or browser suite was used.
- Full independent correctness, fit, test and performance review covered `fae6a41762..3c9b7bd0b1`. No Critical or Important findings. Minor fit notes concerned reuse of the request constructor and redundant legacy manual wiring.
