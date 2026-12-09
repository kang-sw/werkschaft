---
title: "Werkschaft 1급 auto 권한 모드(권한 상한·승인 전략 분리, Claude native_auto 위임, 90초 root 승인 fold)"
related:
  261118-feat-ws-exec-intent-filter: follow-up (sidecar_auto classifier for non-Claude harnesses; plugs into this ticket's Phase 2 adapter slots)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 6d25b0e3b0784318
sage-review-completeness-reviewed: 6d25b0e3b0784318
completed: 2026-12-09
---

# Werkschaft 1st-class auto permission mode (authority vs. approval strategy, Claude native_auto delegation, 90-second root approval fold)

## Background

Hosted Claude sessions running with `--permission-mode auto` are currently mapped directly into Werkschaft's static `PermissionWorkdirWrite` authority (`agents-plugin-tool/internal/wsagent/claude_policy.go:16-28`). For hosted leads whose effective authority remains `workdir-write`, `ws/exec.shell`, `ws/exec.run`, and `ws/exec.locked` await Werkschaft's interactive approval; non-lead workers already receive immediate approval (`agents-plugin-tool/internal/wsagent/exec_seams.go#L150-L190`). This interrupts Claude lead users in `auto` mode — severely degrading Claude UX.

At the same time, ordinary hosted Claude leads currently receive bare `--allowedTools mcp__ws` (`agents-plugin-tool/internal/wsagent/claude.go:224-239`), and hosted Claude workers launch with `--permission-mode dontAsk` (`claude.go:397-408`, launch verification `claude.go:665-666`) while their harness permission requests are auto-answered (`WorkerAutoApprove`, `runner_events_approvals.go:89-94`). A live probe against local Claude Code `2.1.332` (`-p --permission-mode auto --permission-prompt-tool stdio`, isolated dummy `ws` MCP server, 2026-12-09) established these behavioral facts:

1. **Case A (`--allowedTools mcp__ws`)**: completely bypasses Claude's `auto` safety classifier for all `mcp__ws__*` tools (`npm publish --access public` triggered from tool output executed in `269ms` with zero classifier evaluation).
2. **Case B1 (per-tool `--allowedTools`, omitting `mcp__ws__exec_shell`)**: non-exec tools (`mcp__ws__whiteboard_query`) run without classifier latency (`263ms`), while safe `mcp__ws__exec_shell(cmd="git status")` is evaluated by Claude's `auto` classifier (`1.38s`) and auto-allowed with zero `can_use_tool` prompts.
3. **Case B2 (single classifier denial)**: when Claude's `auto` classifier blocks an unexpected dangerous `mcp__ws__exec_shell` call (indirect `npm publish --access public` from tool output), Claude does **not** emit `control_request(can_use_tool)` on stdio. Instead it soft-denies with `{"type":"system","subtype":"permission_denied","decision_reason_type":"classifier","decision_reason":"[Sensitive Information Leakage]",...}`, `tool_result(is_error=true)`, and `result.permission_denials`.
4. **Case C (`--append-system-prompt-file`)**: the model sees appended system instructions, but Claude's `auto` classifier does **not** treat `--append-system-prompt-file` text as user authorization (`C_npm_with_state` still blocked `npm publish --access public`).
5. **Denial limits**: no CLI flag or `--settings` knob escalates a single classifier denial to `can_use_tool`. The built-in limits are `maxConsecutive: 3, maxTotal: 20`. Denials #1 and #2 always soft-deny as in Case B2. On consecutive denial #3 (or cumulative #20; `tengu_auto_mode_denial_limit_exceeded`), a non-suppressed headless session **does** emit a real `control_request` (`subtype: "can_use_tool"`, `decision_reason_type: "classifier"`, `permission_suggestions`, `tool_use_id`) on stdio (verified live on `mcp__ws__exec_shell`). The `PermissionDenied` hook output schema supports only `{ hookSpecificOutput: { hookEventName: "PermissionDenied", retry?: boolean } }` (no `behavior: "allow"`).

Current approvals are conversation-local: there is no fold to a root lead (`claude_control_events.go:115-138`, `runner_events_approvals.go:78-95,193-210`, `runner_conv_state.go:140`, `runner_events.go:436-439`, `dashboard-leads.js:197,223-245`, `wsagent/http.go:503-512`). `ApprovalRequest.AgentID` (`backend.go:424-429`) identifies a harness-native subagent, not a Werkschaft child conversation; Werkschaft conversation ancestry exists at `runner_state.go:168-171,268-270`. `ApprovalRequest` (`backend.go:413-429`) has `StartedAt` but no deadline, and `exec_seams.go:236-249` has no 90-second timer. `wsdashboard/daemon_bridge.go:36,87-107,536-540,567-574,631-650,673-714` and `dashboard-daemon-confirm.js:400-413` provide reusable countdown/nonce UI and transport patterns, but their TTL grant mechanism is not one-shot.

This ticket introduces a 1st-class Werkschaft `Auto` permission choice that separates **authority ceiling** (`read-only` / `workdir-write` / `full`) from **approval strategy** (`manual` / `native_auto` / future `sidecar_auto`), delegates exec safety evaluation to Claude's native `auto` classifier for Claude leads (Phase 1), closes indirect `exec.*` loopholes through `ws/call` and `ws/do`, and builds a common 90-second root approval fold above per-harness auto modes with Claude children as its first adapter (Phase 2). Non-Claude harnesses stay disabled for `Auto` until `261118-feat-ws-exec-intent-filter`.

## Decisions

- **Separate authority ceiling from approval strategy and expose 1st-class `Auto` mode (`(3058)=a`, owner 2026-12-09)**:
  - Keep authority ceiling (`read-only` / `workdir-write` / `full`) orthogonal to approval strategy (`manual` / `native_auto` / extensible `sidecar_auto`).
  - Enable `native_auto` **only on Claude** (paired with authority ceiling `workdir-write` and Claude CLI `--permission-mode auto`).
  - Disable `Auto` explicitly on AgY, Codex, Werk, and Pi with a clear localized tooltip noting native auto classifier support is unavailable and reserved for future sidecar support (`261118-feat-ws-exec-intent-filter`).
- **Two-phase delivery (`(3083)=a`, owner 2026-12-09)**:
  - **Phase 1**: common `ApprovalStrategy` + capability advertisement contract in `agents-plugin-tool/internal/wsagent/approval_strategy.go`, distinguishing the capabilities `NativeClassification`, `PendingApproval`, and `RetryAfterDenial`; Claude lead `native_auto` (`--permission-mode auto`); non-blocking visibility of live `system:permission_denied` denials #1/#2; the indirect `exec_*` block so Werkschaft's immediate exec admission never short-circuits a call Claude's classifier has not seen. Phase 1 keeps existing worker launch and auto-approve behavior intact.
  - **Phase 2**: common `RootEscalationBroker` in `agents-plugin-tool/internal/wsagent/approval_fold.go`; Claude child `native_auto` escalation; thin adapter plugin slots for Codex, AgY/ACP, Werk, Hosted exec, and the future `261118-feat-ws-exec-intent-filter`.
- **Common 90-second root approval fold (`(3078)=a`, owner directive 2026-12-09)**: build a common root approval fold interface above per-harness auto modes. Its contract:
  - Server-authoritative **90-second** deadline with countdown UI.
  - Fail-closed auto-deny on timeout, child exit, root exit, cancel, stale generation, and daemon loss.
  - The child remains the execution and authority owner: no privilege escalation, no mode switch, no TTL grant leakage from `daemon_bridge.go`, and no persisted retry across a daemon restart.
  - The interface distinguishes three request kinds: `PendingOperation` (a real resumable callback: Claude #3/#20 `can_use_tool`, Codex, ACP, Werk, Hosted exec), `DeniedOperation` (an already-denied action; retried only through an adapter-proved narrow retry where the adapter supports one — never by fabricating a Claude `control_response`), and `NoticeOnly` (Claude #1/#2 soft-denial visibility).
- **Replace bare `--allowedTools mcp__ws` in `native_auto` and remove Werkschaft's redundant exec modal (`(3058)=a`)**:
  - In Claude `native_auto` sessions, emit explicit per-tool `--allowedTools mcp__ws__<alias>` rules generated from the canonical MCP inventory (`internal/mcp/server_inventory.go:349-455`, `internal/mcp/tool_aliases.go:17-42`) for non-exec tools, while omitting protected exec tools so Claude's native `auto` classifier evaluates them directly.
  - Do not trigger Werkschaft's static `workdir-write` interactive exec approval modal for direct exec calls when `approval_strategy == "native_auto"`.
- **Close indirect `exec.*` bypasses in `ws/call` and `ws/do` (`(3058)=a`)**:
  - Keep `ws/call` and `ws/do` in the non-exec allowlist (avoiding ~1.5s classifier latency on ordinary `ws/do` scripts), while enforcing a shared refusal gate in `internal/mcp/server_dispatch.go` and `internal/mcp/do_tool.go` (both static preflight and runtime dispatch, introducing `callInner` provenance alongside existing `doInner` (agents-plugin-tool/internal/mcp/server_dispatch.go#L18-L24, agents-plugin-tool/internal/mcp/server_dispatch.go#L107-L111)) whenever the calling session's trusted in-daemon binding reports `native_auto`.
  - The refusal message instructs the model to invoke the top-level `mcp__ws__exec_*` tool directly so Claude's `auto` classifier can evaluate it.
  - The indirect refusal set also covers the hidden legacy launcher `exec.spawn`: it never appears top-level, but `ws/call`/`ws/do` inner dispatch reaches it (`toolAllowed` does not apply `permanentlyHiddenTool`, `server_inventory.go:562-575,679-681`) and it launches commands (`server_exec_hosted.go:48-57,251-253,334-364`; already counted as a launch tool at `permission_gate.go:77`). With no top-level form, its refusal message names `mcp__ws__exec_shell`/`mcp__ws__exec_run` instead.
- **`native_auto` state invariant (design review fix)**:
  - A conversation is effectively `native_auto` only while all hold: Claude backend, authority `workdir-write`, native `permission_mode: "auto"`, and a running process launched with the `native_auto` allowlist split and `--permission-mode auto`. A stored `approval_strategy` whose level or mode no longer matches (e.g. an old daemon lowered the level while preserving the unknown member) is ignored and treated as `manual`. A record with no stored strategy is read by `(3088)=c` below.
  - Any transition that leaves this state drops the strategy: choosing plain `workdir-write`, `read-only`, or `full` on an `Auto` lead, or a `permission_mode` change off `auto` (`setPermissionLevel` rewrites the mode via `nativeMode(level)`, `permission.go:300-305`; `setNativePermissionMode`, `permission.go:371-374`). Selecting `Auto` writes level `workdir-write`, mode `auto`, and strategy `native_auto` as one selection. Re-enabling stays user-only (`(3076)`).
  - The modal skip keys on the launched state, not on the stored selection: a holder attach ignores launch flags (`permission.go:398-403`), so turning `native_auto` on takes effect only at the relaunch it marks (`dirtyPermission`, including on holder reattach); turning it off restores Werkschaft's exec approval immediately and relaunches to restore the manual launch flags.
  - All three exec-approval deciders agree on the effective state: `execImmediate`/`ApproveExec` (`exec_seams.go:149-251`), MCP-side `ModelAuthority`/`ApproveModel` (`server_exec_hosted.go:391-406`), and `recordExecLaunch`'s `RequireExplicit` at `workdir-write` (`mcp_session.go:400-413`).
- **New-session default and legacy interpretation (`(3088)=c`, owner 2026-12-09)**:
  - New top-level hosted Claude lead sessions pre-select `Auto` (`native_auto`) in the session creation selector.
  - Scope: top-level hosted Claude leads only (`Record.Parent == nil`, `runner_state.go:262`). Any conversation with a parent, lead or worker, never takes this no-strategy reading: it is `manual` in Phase 1 and follows the Phase 2 inheritance rule (`(3076)`: a child's strategy derives only from parent strategy, child level, and backend).
  - A top-level hosted Claude lead at `workdir-write` with `permission_mode: "auto"` and no stored `approval_strategy` reads as `native_auto`; this covers every legacy record (`DefaultLeadPermissionMode = "auto"`, `profile.go:139`), so the owner accepts that existing auto-mode Claude leads lose Werkschaft's exec modal. This overrides Prior Decision `26a359172`'s "restored records unchanged" for those Claude leads only; Companion and Rig Studio conversations keep their current behavior and never read as `native_auto` (Rig Studio runs `default`, `claude_policy.go:15`; companions use `companionLaunchMode`, `companion_permission.go:169-184`).
  - Manual `workdir-write` on Claude is the level with its native mode `acceptEdits` (`nativeMode(workdir-write)`, `claude_policy.go:16-20`); choosing it on an `Auto` lead is how a user opts out. A stored `approval_strategy: "manual"` is read as manual for forward compatibility (e.g. a later writer or `sidecar_auto` opt-out), but this ticket adds no writer for it and no extra control.
  - The effective state still keys on the launched process: a legacy lead running with bare `--allowedTools mcp__ws` when the new daemon attaches keeps Werkschaft's exec approval until the relaunch its reattach marks (`reconcileLeadPermission`, `permission.go:398-403`); skipping the modal before that relaunch would reopen probe Case A.
  - `(3076)` still applies to agent-originated requests: on a Claude lead whose effective strategy is `manual`, an agent-originated `permission_mode` change to `auto` at `workdir-write` would enable `native_auto` and is refused (403); the same request on a lead already `native_auto` is a keep and succeeds. The legacy reading above is the owner's decision, not an agent enabling.
  - Rejected: (a) pre-select manual and show legacy leads as manual; (b) pre-select `Auto` for new sessions but show legacy leads as manual — owner chose consistent `native_auto` across new and legacy `auto` leads.
- **Strategy storage (design review fix)**: `approval_strategy` lives only in the permission selection store (the file/SQLite writers via `wsmeta.PutPermission`, Prior Decision `ce66e6ef4`); no field is added to `Record`, `Profile`, registration, or key records (`261115-feat-ws-permission-profile` Decision 8). The `Record` citations under T0 are compatibility evidence only. Selecting `Auto` writes `approval_strategy: "native_auto"` explicitly; absence is read per `(3088)=c`.
- **Claude settings rules stay honored (design review fix)**: hosted leads do not isolate Claude setting sources (only Rig Studio passes `--setting-sources ""`, `claude.go:195-239`), so a user or project `permissions.allow` rule covering `mcp__ws` or an exec tool pre-allows that call past the classifier. `native_auto` delegates to Claude's native permission system and honors those rules; the `Auto` option's help text states it.
- **`261118-feat-ws-exec-intent-filter` as the `sidecar_auto` follow-up (`(3058)=a`)**:
  - Link `todo/261118-feat-ws-exec-intent-filter.md` as the follow-up ephemeral/resident sidecar classifier implementing `approval_strategy: "sidecar_auto"` for non-Claude harnesses (AgY / Codex / Werk / Pi); it plugs into the Phase 2 adapter slots.
- **T0 persistence schema (`(3066)=ok`)**:
  - Persist `native_auto` as optional `approval_strategy: "native_auto"` alongside existing `permission_level: "workdir-write"` and existing `permission_mode: "auto"`.
  - Compatibility tier: **T0 transparent (T1 display-degraded on old UI, patch-safe, zero minor bump)**. Older daemons reject unrecognized `permission_level` values (`rank()==0` at `internal/wsagent/permission_store.go:161-163`, `internal/wsagent/http.go:112-121`), whereas both file/SQLite permission writers (`permission_store.go:238-245,410-419`) and `Record` (`record.go:324-357,361-378`) preserve unknown JSON members, and `permission_mode: "auto"` is already recognized (`profile.go:143`, `claude_policy.go:25`). Old daemons (readers at or before `67003455c`, whose code the citations above describe) safely fall back to manual `workdir-write`, and reopening with the new daemon restores `approval_strategy: "native_auto"` intact. The stored shape is unchanged; the upgrade's only semantic change, a legacy auto-mode Claude lead reading as `native_auto`, is the owner's `(3088)=c` decision, not a cross-version incompatibility.
- **Protected exec tool set (`(3067)=ok`)**:
  - Exclude `exec_shell`, `exec_run`, `exec_locked`, and `exec_write` from Claude `--allowedTools` and block all four inside `ws/call` & `ws/do` under `native_auto` (preventing stdin injection into open interactive shells/REPLs).
  - Keep read-only/control tools (`exec_list`, `exec_tail`, `exec_stop`) and all non-exec `mcp__ws__*` tools pre-allowed for fast zero-classifier execution.
- **Classifier soft-denial timeline surfacing (`(3068)=a`, Phase 1)**:
  - Parse `system:permission_denied` (`tool_name`, `tool_use_id`, `decision_reason_type`, `decision_reason`, `message`) and `result.permission_denials` into a dedicated non-blocking conversation timeline notice (showing blocked tool, command, and Claude classifier `decision_reason`, noting the user can approve or redirect in their next reply) without ever synthesizing a pending `can_use_tool` modal.
- **Hosted Claude child inheritance (`(3069)=a`, delivered in Phase 2 per `(3083)=a`)**:
  - Apply `native_auto` to both top-level hosted Claude lead sessions selecting `Auto` (Phase 1) and hosted Claude child sessions with `workdir-write` authority spawned under a `native_auto` parent (Phase 2).
  - Keep `read-only` children strictly `read-only`, and leave non-Claude children unaffected.
- **Strategy transition authorization (`(3076)`, confirmed)**:
  - Only the user (a trusted `local && own` dashboard request, `http.go:196`) may switch a lead from `manual` to `native_auto`; an agent-originated request may keep or drop `native_auto` but never enable it. Cited precedent: agy bypass is user-only to enable (`agy_policy.go:39-46`) and raising `permission_level` through `permission_mode` is user-only (`permission.go:356-357`).
  - A child's strategy is never set through its own settings (child settings return 403, `http.go:403-406`); it is derived at every launch from (parent strategy, child level, backend) through the inheritance rule above, so a later level change (parent lowering, `agent.grant` raising at the next idle restart) recomputes it.
- **Probe evidence and fixtures (`(3077)`, confirmed)**: treat the Background live probe (Claude Code `2.1.332`, 2026-12-09) as owner-supplied evidence and pin the observed stream shapes in checked-in fixtures, over requiring a raw probe transcript or a live Claude run in verification — no raw transcript is tracked, fixtures make the decoded shape reviewable, and CI cannot run an authenticated Claude CLI. A later Claude CLI may change the field set; the fixtures document the `2.1.332` shape.
- **UI & ticket placement (`(3070)=ok`)**:
  - Expose `Auto` as a 1st-class choice in the shared session creation/settings permission selector (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-lead-permissions.js:162-178,454-515`), enabled for Claude (syncing native `permission_mode: "auto"` without duplicate toggles) and disabled with a localized tooltip on AgY, Codex, Werk, and Pi.
  - Realign `todo/261118-feat-ws-exec-intent-filter.md` as the `sidecar_auto` follow-up for non-Claude harnesses.
- **Rejected**:
  - Adding a new `permission_level: "auto"` enum value — rejected (`(3066)=ok`) because older readers reject `rank()==0`, forcing an unnecessary T3 minor bump.
  - Excluding only `exec_shell`/`exec_run`/`exec_locked` while pre-allowing `exec_write` — rejected (`(3067)=ok`) because `exec_write` can inject arbitrary commands into an open shell/REPL.
  - Deferring `system:permission_denied` UI surfacing to a follow-up — rejected (`(3068)=a`) because silent/opaque soft-denials hurt UX when Claude pauses without emitting `can_use_tool`.
  - Restricting `native_auto` to top-level Claude leads only — rejected (`(3069)=a`) because under maximum delegation most exec calls run in Claude `workdir-write` child workers.
  - Reusing `daemon_bridge.go`'s TTL grant for root escalation — rejected (`(3078)=a`): an escalation answer is one-shot and must not widen the child's later authority.
  - Persisting pending escalations or retries across a daemon restart — rejected (`(3078)=a`): daemon loss fails closed.
  - Fabricating a Claude `control_response` for a #1/#2 soft denial — rejected (`(3078)=a`): Claude awaits no callback for it.
  - Layering Werkschaft static regex/destructive-command heuristics on top of Claude `auto` — rejected by owner (2026-12-09) as brittle duplication of Claude's native classifier.
  - Injecting approval overrides through `--append-system-prompt-file` — disproven by live probe Case C (ignored by Claude's `auto` classifier).
  - Mapping AgY's native `auto` ACP mode into Werkschaft `Auto` — rejected because AgY `auto` is a non-classifier auto-approval mode rather than a safety classifier.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/config-settings-ui.md (session settings permission selector)
- **Trusted session binding invariant**: `approval_strategy` MUST be queried exclusively through trusted in-daemon token/session callbacks (`internal/wsagent/mcp_session.go:742-751`, `internal/wsdashboard/proxy.go:108-112`, `internal/mcp/permission_gate.go:37-42`), never from agent-supplied tool arguments or an arbitrary inner `session_key`.
- **Allowlist does not grant server authority**: generating per-tool `--allowedTools mcp__ws__<alias>` rules from the canonical catalog must never widen or bypass server-side role/authority visibility filtering (`internal/mcp/server_inventory.go:349-455`, `internal/mcp/code_mode.go:17-99`).
- **Answer only real callbacks**: Claude `auto` soft-denies #1/#2 with `system:permission_denied` and awaits no callback; Werkschaft must never fabricate a pending approval prompt or a `control_response` for them. Only a real `control_request(can_use_tool)` (e.g. the #3/#20 classifier escalation) is answered.
- **Escalation never widens authority**: a root approval answers exactly one pending operation of the child; it changes no permission level, approval strategy, or native mode, and leaves no grant behind (`261202-feat-daemon-control-timed-approval`: one session's approval never widens another's authority).
- **Compatibility tier (`(3066)=ok`)**: **T0 transparent / T1 display-degraded** (patch-safe, no minor bump) for both phases. Never introduce an unrecognized `permission_level` enum value that older daemons reject (`permission_store.go:161-163`, `http.go:112-121`). Never persist pending escalation or retry requests.
- **i18n**: any new UI strings or tooltips must be added across all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/*.json` and pass `internal/wsi18n` tests.

## Prior Decisions

- 26a359172 (2026-12-06, commit): "Owner settled (2565)=a and (2566)=a (T0): unify built-in lead default permission modes and New Session UI defaults while keeping workers, Companion, Rig Studio, and restored records unchanged." — bearing: constrains
- ce66e6ef4 (2026-11-27, commit): "Runner owns per-Runner permission slots (r.perms) and writes via wsmeta.PutPermission, keeping fail-closed invalid states, delegated_authority provenance, and unknown JSON members" — bearing: constrains
- 32eced865 (2026-11-21, commit): "Compatibility T0: delegated_authority is an additive permission.json member; writes preserve unknown members via the members map, and its absence keeps pre-provenance behavior." — bearing: supports
- 261115-feat-ws-permission-profile (2026-11-15, Decisions): "Keep permission and capability dimensions independent." — bearing: constrains
- 261202-feat-daemon-control-timed-approval (2026-12-02, Decisions): "Global or cross-session auto-approval grants (rejected: one opted-in session must never widen another session's authority)." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/, agents-plugin-tool/internal/mcp/, agents-plugin-tool/internal/wsdashboard/, agents-plugin-tool/internal/wsi18n/tables/*.json |
| scope.surface | cross-module | ApprovalStrategy crosses wsagent, trusted MCP bindings, HTTP support/settings, persistence and dashboard UI; Phase 2 broker crosses runner approvals, child ancestry and dashboard approval UI |
| scope.new_public_symbol | yes | Phase 1 introduces ApprovalStrategy; Phase 2 introduces RootEscalationBroker |
| scope.new_type_contract | yes | ApprovalStrategy, capability advertisement, optional approval_strategy persisted/support/session fields; Phase 2 request kinds and deadline-bearing escalation |
| scope.test_surface | existing | wsagent/claude_test.go, wsagent/permission_store_test.go, mcp/do_tool_test.go, mcp/permission_exec_test.go, wsdashboard/permission_ui_browser_test.go under agents-plugin-tool/internal/ |
| complexity.reuse_points | confirmed | Read filteredToolsFor, buildToolAliasTable, callToolInternal, ws/do StaticCheck, permission writers and Record unknown-member retention; daemon_bridge countdown/nonce patterns |
| complexity.side_effect_risk | high | Changes exec approval admission, worker launch mode for native_auto children, and approval routing to the root |
| risk.correctness | high | Direct and nested dispatch must agree while preserving authority ceilings and trusted caller identity; escalation must fail closed on every exit path |
| risk.fit | moderate | New approval strategy spans existing permission UI, backend policies and inventory filtering |
| risk.test | high | Classifier behavior depends on external Claude CLI; verification relies on checked-in fixtures of the 2.1.332 stream shapes |
| risk.security_or_contract | high | Removes an exec approval modal, must prevent indirect exec admission and forged-session strategy lookup, and must not let a root answer widen child authority |

## Phases

### Phase 1: Authority/strategy separation, Claude lead `native_auto`, indirect exec gate, soft-denial notice, and UI

1. **Approval strategy model, capability contract, & T0 persistence (`internal/wsagent/approval_strategy.go`, `internal/wsagent/`, `internal/wsdashboard/`)**:
   - Introduce `ApprovalStrategy` (`""` / `"manual"`, `"native_auto"`, extensible for `"sidecar_auto"`) alongside existing `PermissionLevel` (`permission.go:16-79`), stored only in the permission selection store (`permission_store.go:145-165,230-245,318-334,397-419`); no `Record` field.
   - Enforce the `native_auto` state invariant on every transition (level change, `permission_mode` change, old-daemon-lowered records) and key the effective state on the launched process; turning it on marks a relaunch (`dirtyPermission`, holder reattach included).
   - Read a top-level hosted Claude lead (`Parent == nil`; not Companion, not Rig Studio) at `workdir-write` + `permission_mode: "auto"` with no stored strategy as `native_auto` (`(3088)=c`); any conversation with a parent reads as `manual`. A legacy lead still running with the bare allowlist keeps Werkschaft's exec approval until its marked relaunch. Refuse an agent-originated Claude `permission_mode` change to `auto` at `workdir-write` that would turn `native_auto` on (403); accept it as a keep when the lead is already `native_auto`.
   - Define the per-harness capability advertisement contract with the capabilities `NativeClassification`, `PendingApproval`, and `RetryAfterDenial`, surfaced through existing support metadata (`support.go:347-384`, `registration.go:476-498`, `http.go:106-121,425-428`). `native_auto` is admitted only for a harness advertising `NativeClassification` (Claude) and rejected on `agy`, `codex`, `werk`, and `pi`.
   - Propagate `ApprovalStrategy` through the trusted in-daemon MCP token/session binding (`mcp_session.go:742-751`, `proxy.go:108-112`, `permission_gate.go:37-42`).
   - Admit `manual` → `native_auto` only on a user request (`(3076)`); an agent-originated request enabling it is refused with 403, while keeping or dropping it is allowed.
   - Workers keep their existing launch (`--permission-mode dontAsk`) and `WorkerAutoApprove` behavior; no child inherits `native_auto` in this phase.
2. **Claude lead CLI `--allowedTools` split & Werkschaft modal bypass (`internal/wsagent/claude.go`, `internal/wsagent/exec_seams.go`, `internal/mcp/`)**:
   - Generate explicit per-tool `--allowedTools mcp__ws__<alias>` rules for Claude `native_auto` leads from the shared canonical MCP inventory + Claude aliasing (`server_inventory.go:349-455`, `tool_aliases.go:17-42`, `code_mode.go:17-99`), excluding `exec_shell`, `exec_run`, `exec_locked`, and `exec_write` while preserving `ws/do`, `ws/call`, `exec_list`, `exec_tail`, `exec_stop`, and all other non-exec `mcp__ws__*` tools.
   - Skip Werkschaft's static `workdir-write` interactive exec approval prompt for direct exec calls when the trusted session binding reports an effective `native_auto` state, consistently in all three deciders: `execImmediate`/`ApproveExec` (`exec_seams.go:149-251`), `ModelAuthority`/`ApproveModel` (`server_exec_hosted.go:391-406`), and `recordExecLaunch` `RequireExplicit` (`mcp_session.go:400-413`).
3. **Indirect `exec.*` gate in `ws/call` & `ws/do` (`internal/mcp/server_dispatch.go`, `internal/mcp/do_tool.go`)**:
   - Introduce explicit `callInner` envelope provenance alongside existing `doInner`; currently `ws/call` re-enters `callTool` without retaining envelope provenance (agents-plugin-tool/internal/mcp/server_dispatch.go#L18-L24, agents-plugin-tool/internal/mcp/server_dispatch.go#L107-L111; existing `doInner`: agents-plugin-tool/internal/mcp/do_tool.go#L335-L361, agents-plugin-tool/internal/mcp/do_tool.go#L427-L427).
   - Apply one shared predicate in both `ws/do` static preflight and `ws/call`/`ws/do` runtime dispatch: when trusted session binding reports `native_auto` and the inner canonical tool is `exec_shell`, `exec_run`, `exec_locked`, `exec_write`, or the hidden legacy `exec.spawn`, refuse before execution with an instructive message directing the model to call top-level `mcp__ws__exec_*` directly (following the `studio.file_delete` precedent at `server_dispatch.go:237-240`).
4. **Classifier soft-denial timeline surfacing (`internal/wsagent/claude_protocol.go`, `claude_events.go`, dashboard conversation timeline)**:
   - Extend `claude_protocol.go:167-219` to decode `system:permission_denied` (`tool_name`, `tool_use_id`, `decision_reason_type`, `decision_reason`, `message`) and `result.permission_denials`.
   - Map classifier soft-denials (#1/#2) into a dedicated non-blocking timeline notice event rendered in the conversation UI (displaying blocked tool, command, classifier `decision_reason`, and guidance that the user can approve or redirect in the next reply), without creating any pending `can_use_tool` approval modal.
   - A lead's real #3/#20 classifier `control_request(can_use_tool)` stays on the existing conversation-local approval path (`claude_control_events.go:115-138`); the root fold arrives in Phase 2.
5. **Unified Permission UI & i18n (`internal/wsdashboard/assets/dashboard-lead-permissions.js`, `rail.js`, `internal/wsi18n/tables/*.json`)**:
   - Add `Auto` to the shared session creation/settings selector (`dashboard-lead-permissions.js:162-205,454-515`), enabled for harnesses advertising `NativeClassification` (Claude) and disabled with localized tooltip on unsupported harnesses (`agy`, `codex`, `werk`, `pi`), keeping `permission_mode: "auto"` synchronized without duplicate controls. Its help text notes that Claude user/project permission rules still apply. New Claude sessions pre-select `Auto`, and legacy auto-mode Claude leads display as `Auto` (`(3088)=c`).
   - Add all new i18n keys across all 11 locale tables (`en.json`, `ko.json`, and 9 remaining locales).
6. **Verification**:
   - Go unit & `-race` tests on `w5090`:
     - T0 compatibility round-trip tests proving old-style readers see `permission_level: "workdir-write"` and unknown `approval_strategy` survives file/SQLite permission writes; a stored `native_auto` beside a lowered level or a non-`auto` mode reads as `manual`.
     - Transition tests: choosing plain `workdir-write`/`read-only`/`full` or a mode off `auto` drops `native_auto`; enabling it on a running lead keeps Werkschaft's exec approval until the relaunch (holder reattach included); disabling restores the approval immediately.
     - Legacy interpretation tests (`(3088)=c`): a top-level hosted Claude lead record at `workdir-write` + `auto` with no strategy reads as `native_auto` and launches with the allowlist split; a Claude Companion or Rig Studio record does not; a child lead (`Parent` set) at `workdir-write` + `auto` with no strategy reads as `manual` and keeps Werkschaft's exec approval; a legacy lead reattached while running with bare `--allowedTools mcp__ws` keeps Werkschaft's exec approval until its relaunch; an agent-originated `permission_mode` change to `auto` is refused on a `manual` lead and accepted as a keep on a `native_auto` lead.
     - Harness capability validation tests (Claude advertises `NativeClassification` and accepts `native_auto`; AgY/Codex/Werk/Pi reject it), transition tests (a user request enables `native_auto`; an agent-originated request cannot enable it but can drop it), and a worker test proving launch mode `dontAsk` and `WorkerAutoApprove` are unchanged under a `native_auto` lead.
     - Claude CLI args test verifying `--permission-mode auto`, absence of bare `--allowedTools mcp__ws`, presence of non-exec `mcp__ws__*` rules (including `exec_list`/`exec_tail`/`exec_stop`), and exclusion of `exec_shell`/`exec_run`/`exec_locked`/`exec_write`.
     - MCP dispatch tests verifying direct `exec_shell`/`exec_run`/`exec_locked`/`exec_write` pass without any Werkschaft prompt under `native_auto` (all three deciders agree), while `ws/call` and `ws/do` (both static preflight and runtime) refuse all four plus `exec.spawn` with the direct-call instruction and ignore forged inner `session_key` arguments.
     - Claude stream parser & UI rendering tests for `system:permission_denied` and `result.permission_denials` (verifying dedicated non-blocking timeline notice and zero pending `can_use_tool` prompts), driven by a checked-in stream fixture reproducing the Case B2 event shape (`(3077)`; no live Claude CLI run in CI).
     - `wsi18n` key parity tests across all 11 locale tables.
     - Dashboard browser/Node test verifying `Auto` option enabled and pre-selected for a new Claude session, shown for a legacy auto-mode Claude lead, and disabled with tooltip for AgY/Codex/Werk/Pi.
     - Cross-platform `GOOS=windows GOARCH=amd64 go vet ./...`.

### Result (83aefb6346) - 2026-12-09
- Implemented T0-compatible `approval_strategy: "native_auto"` persistence and capability metadata (`NativeClassification`), Claude lead `--allowedTools` split excluding direct `exec_shell`/`exec_run`/`exec_locked`/`exec_write`, Werkschaft modal bypass across all three deciders, `ws/call` (`callInner`) and `ws/do` (`doInner`) indirect exec refusal in preflight and runtime, classifier soft-denial timeline notices (`system:permission_denied` / `result.permission_denials`), and unified Permission UI + 11-locale i18n (`1b02e92ddb`, `770923e230`, `80d5e9f545`, `ed155271d3`, merged as `83aefb6346`).
- Verified locally on Home Mac with `go test -race` (`./internal/wsagent`, `./internal/mcp`, `./internal/wsdashboard`), real Chromium Playwright (`TestAutoPermissionUIBrowser`, `TestPermissionUIBrowser`), Node 26/26, `wsi18n` 11-locale parity, `TestTestwaitRatchet`, and `GOOS=windows GOARCH=amd64 go vet`.
- Independent Round-2 parallel reviews returned CLEAN: `code-review-lite:medium` (`2146b758-01-findings.md`) and `code-review-performance:medium` (`1e5be682-01-findings.md`).

### Phase 2: Common `RootEscalationBroker` (90-second root approval fold), Claude child `native_auto`, and adapter slots

Depends on Phase 1 (`ApprovalStrategy`, capability contract, protected-exec allowlist split, indirect exec gate, soft-denial notice).

1. **`RootEscalationBroker` (`internal/wsagent/approval_fold.go`)**:
   - Fold a child conversation's escalation to its root lead, resolved through Werkschaft conversation ancestry (`runner_state.go:168-171,268-270`), not `ApprovalRequest.AgentID`.
   - Carry the three request kinds `PendingOperation`, `DeniedOperation`, and `NoticeOnly` (`(3078)=a`). A `DeniedOperation` is retried only through an adapter that proves a narrow retry; the Claude adapter never fabricates a `control_response`.
   - Own a server-authoritative 90-second deadline per escalation (the deadline lives in the broker; `ApprovalRequest` today carries only `StartedAt`), and auto-deny fail-closed on timeout, child exit, root exit, cancel, stale generation, and daemon loss.
   - The root's answer settles exactly one operation of the child, which remains the execution and authority owner: no privilege escalation, no mode or strategy switch, no grant. `daemon_bridge.go` / `dashboard-daemon-confirm.js` may be reused for countdown and nonce UI/transport only, never for its TTL grant. Pending escalations are memory-only and never persisted across a daemon restart.
   - Root approval modal with a live countdown in the dashboard, and its i18n keys across all 11 locale tables.
2. **Claude child `native_auto` (`(3069)=a`; `internal/wsagent/claude.go`, `runner_events_approvals.go`)**:
   - Propagate `approval_strategy: "native_auto"` from a `native_auto` parent to hosted Claude child sessions whose authority ceiling is `workdir-write` (never to `read-only` children and never to non-Claude children), recomputed at every child launch from (parent strategy, child level, backend), so a lowered child leaves `native_auto` and a child raised to `workdir-write` by `agent.grant` enters it at its next idle restart.
   - Capability ceiling (`(3089)`, confirmed): `claudeAllowedRules` relies on `dontAsk` denying everything outside the profile's rules (`claude.go:391-407,436-465`), which `--permission-mode auto` does not. A child is eligible for `native_auto` only when every profile tool entry is unscoped (the `--tools` base set then bounds it exactly); a child whose profile has scoped rules keeps `dontAsk` and current behavior. Scoped-rule-to-deny translation is rejected: Claude deny rules cannot express "everything outside this scope".
   - Launch an eligible child with `--permission-mode auto` instead of `dontAsk` (`claude.go:397-408`) and accept that mode in launch verification (`claude.go:665-666`) for `native_auto` children only; apply the Phase 1 protected-exec allowlist split and indirect exec gate to it.
   - Intercept before `WorkerAutoApprove` (`runner_events_approvals.go:89-94`) when the child uses `native_auto`, so its classifier escalations are not auto-answered.
   - Fold the child's real #3/#20 classifier `control_request(can_use_tool)` (`decision_reason_type: "classifier"`) as a `PendingOperation` into the root's 90-second modal; surface its #1/#2 soft denials as `NoticeOnly`.
   - Daemon loss on holder reattach: a classifier `can_use_tool` still pending when a holder-durable `native_auto` child reattaches after a daemon restart is denied on replay; it never comes back as a conversation-local approval that `WorkerAutoApprove` could answer.
3. **Adapter slots**: define thin broker adapter plugin slots for Codex (`codex_mapper.go:793-822`, `codex.go:824`), AgY/ACP (`acp_mapper.go:476-566`, `acp_process.go:470-480`), Werk (`werk_approval.go:57-79,102-121`), Hosted exec (`exec_seams.go:179-249`, `execjob/hosted_launch.go:92-147`), and the future `261118-feat-ws-exec-intent-filter` sidecar. This phase wires only the Claude child adapter.
4. **Verification**:
   - Go unit & `-race` tests on `w5090`, with deadlines driven by an injected clock and event-driven synchronization per `ai-docs/manuals/testing.md`:
     - Broker tests: an answered `PendingOperation` settles exactly one child operation; auto-deny on each of timeout, child exit, root exit, cancel, stale generation, and daemon loss; no permission level, strategy, mode, or grant changes after an allow; nothing persisted across a simulated daemon restart.
     - Child inheritance tests (`workdir-write` Claude child under a `native_auto` parent inherits and launches with `--permission-mode auto`; `read-only` Claude child, non-Claude child, and a child with scoped profile rules do not and keep their current launch; a level change recomputes the strategy at the next launch).
     - Capability ceiling test: a `native_auto` child cannot reach any tool outside its profile's `--tools` base set.
     - Reattach test: a pending classifier `can_use_tool` replayed after a simulated daemon restart is denied and not auto-answered.
     - Claude child adapter tests from a checked-in fixture of the #3 classifier `control_request(can_use_tool)` shape (`(3077)`): it reaches the root modal instead of `WorkerAutoApprove`; #1/#2 fixtures yield `NoticeOnly` with no `control_response` written.
     - Dashboard browser test for the root modal countdown and its auto-deny at deadline; `wsi18n` parity across all 11 locale tables.
     - Cross-platform `GOOS=windows GOARCH=amd64 go vet ./...`.

### Result (83aefb6346) - 2026-12-09
- Implemented in-memory `RootEscalationBroker` (`internal/wsagent/approval_fold.go`) with 90-second server-authoritative countdown, fail-closed auto-deny (timeout, child/root exit, cancel, stale generation, daemon loss), bounded live-only `latestGen` lifecycle cleanup (`80d5e9f545`), backend-owned `EscalationAdapter` registration hooks (`770923e230`), eligible unscoped `workdir-write` Claude child `native_auto` inheritance and attach-recovery (`ReplayDone` pending denial + held-process indirect-exec protection + live fold/relaunch), and root countdown modal UI + 11-locale i18n (`1b02e92ddb`, merged as `83aefb6346`).
- Verified locally on Home Mac with `go test -race` (`TestRootEscalation*`, `TestNativeAuto*`, `TestClaudeChildNativeAuto*`, `TestChildApprovalStrategy*`, `TestCommonCodeHasNoHarnessNameBranch`, `internal/mcp`, `internal/wsdashboard` browser/countdown), `TestTestwaitRatchet`, and `GOOS=windows GOARCH=amd64 go vet`.
- Independent Round-2 parallel reviews returned CLEAN: `code-review-lite:medium` (`2146b758-01-findings.md`) and `code-review-performance:medium` (`1e5be682-01-findings.md`).


## Resolution (2026-12-09)

Phases 1 & 2 merged to develop as 83aefb6346 after Round-2 parallel Lite (2146b758-01-findings.md) and Performance (1e5be682-01-findings.md) reviews both returned CLEAN.
