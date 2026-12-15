---
title: "클로드 서브에이전트 턴 중 즉시 개입(steer) 허용 및 대기열 배지 정확도 개선"
blocked-by: [261214-refactor-retire-turn-done-report-contract-and-unify-mail]
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 92afd6a95d3ad8a5
sage-review-completeness-reviewed: 92afd6a95d3ad8a5
completed: 2026-12-16
---

# Enable Claude Worker Mid-Turn Steering and Fix Held-Item Badges & Steer Gating

## Background

1. **Blocked mid-turn steering for Claude workers (`internal/wsagent/`):**
   In `ClaudeCatalog()` (`agents-plugin-tool/internal/wsagent/catalog.go:421-424`), `RoleLead` declares `ItemSteer: GradeNative`, whereas `RoleWorker` declares `ItemSteer: GradeUnsupported` (unlike `codex` `:470-491` and `agy` `:534-555`). Meanwhile `claude_process.go:37-51` already builds `processControls{Process: p, steer: p}` (`Steer(text)` -> `p.Send(text)` at `:107-110`) with `reports: nil`, yet `claude.go:56-59` treats Claude workers as exposing no recoverable steer path, `runner_conv_input.go:189` (`steersMail()`) plus `children.go:605-607` (`steerWorker()`) gate non-leads on `ctl.reports != nil`, and `steerMail()` (`runner_conv_input.go:265-299`, `:283`) plus `takeSteerLive()` (`children.go:669-715`, `:689`) only support `ctl.reports != nil` for non-leads. Consequently, parent/peer mail, `Capability grant` `SystemNotice` deliveries (`capability_grant.go:403, 498, 540-549`, `runner_operations.go:317-319`), async `ws/exec` completions (`exec_seams.go:419-420`), and user steers queue for 20+ minutes until the worker's turn finishes. Meanwhile `claude_events.go:274-285` (`case "user"`) and `claude_results.go:96-132` (`toolResults`) ignore plain echoed user messages (emitting no `wslive.KindUser` event, pinned on leads by `lead_claude_approval_test.go:314-348`). Once `261214-refactor-retire-turn-done-report-contract-and-unify-mail` retires the `turn_done` report-hold model (including `children.go:611` FIFO `c.rec.Mail` flush and `compaction.go:1466, 1483` worker continuation steering), Claude workers can safely share the unconfirmed `st.Steer` stdin delivery path already used by Claude leads (`runner_inbox_steer.go:44-75`, `:46, 58-70`; `runner_conv_input.go:253-263`).

2. **Misleading held-item origin badges and ungated `/steer` (`internal/wsdashboard/`, `internal/wsi18n/`):**
   - `HeldView` (`internal/wsdashboard/pageview_inbox.go:23-64, 1173-1214`, called at `pageview_session.go:428`) carries `ExecNotice *ExecNoticeView` (`:61`) but does not propagate `SystemNotice` (`wsinbox/inbox.go:162-244, 231`, `inbox_store.go:54-65`) or a non-whiteboard origin classification, and `dashboard.tmpl:447` (`{{define "held"}}`) unconditionally hardcodes `<span class="src wb">{{t "origin.whiteboard"}}</span>` for every non-`ExecNotice` held item. `Capability grant` `SystemNotice` items are therefore mislabeled as whiteboard origin, and `origin.system` is missing from all 11 locale files under `agents-plugin-tool/internal/wsi18n/tables/` (`de.json`, `en.json`, `es.json`, `fr.json`, `it.json`, `ja.json`, `ko.json`, `pt-BR.json`, `ru.json`, `zh-Hans.json`, `zh-Hant.json`; parity enforced by `keys_test.go:215-315`).
   - `HeldView` does not expose session `CanSteer` (`ItemSteer` capability; `wsdashboard` cannot import `wsagent`, so session metadata flows via `AgentSessionMetaHost.SessionMeta` at `agent_sessions.go:209-247` / `HarnessTraits` at `harness_traits.go:11-39`), so `dashboard.tmpl:447` renders `.heldtag.steertag` (`held.steer`, e.g. `즉시 전달`) and clickable `hsteer` buttons (`dashboard.tmpl:453`, `#heldacts` at `:61`, `outboxBubble` at `dashboard-composer-outbox-bubble.js:2-28`, `dashboard-composer-status.js:649-685` -> `POST /s/<reply-id>/steer`) even on non-steerable backends, and `inbox_routes.go:931-969` (`case "steer"`, alongside `case "steer-all"` at `:970-1013`) calls `wsinbox.SteerWithAdmission` without checking `ItemSteer` capability.

## Decisions

- **(4496)=a (Owner confirmed 2026-12-15, topic `subagent-mail-steer-followup`):** Enable mid-turn steering for Claude subagents (workers) alongside Claude leads so lead mail, `Capability grant` system notices, and async `ws/exec` completions reach running Claude workers mid-turn instead of queuing for 20+ minutes until turn end, AND fix the two misleading dashboard held-item badge bugs (`origin.whiteboard` hardcoded on `SystemNotice` items; `held.steer` / `POST /s/<rid>/steer` showing/succeeding on non-steerable workers). Scheduled per `(4600)` as **`v0.55.9` Target #4 (before the `release/0.55.9` cut)**, immediately following prerequisite `261214-refactor-retire-turn-done-report-contract-and-unify-mail` (Target #1).
- **(4600) [technical] Sequence as `v0.55.9` Target #4 (pre-cut) behind Target #1 (`blocked-by: [261214-refactor-retire-turn-done-report-contract-and-unify-mail]`):**
  - Use stem `261215-feat-claude-worker-midturn-steer-and-held-badges` (`todo/` -> `ready/`) included **before the `release/0.55.9` cut as `v0.55.9` Target #4**, chaining immediately after prerequisite `261214-refactor-retire-turn-done-report-contract-and-unify-mail` (Target #1) lands on `develop`.
  - *Rejected:* Deferring past the `v0.55.9` cut (Owner explicitly directed pre-cut Target #4 inclusion) or executing concurrently with Target #1 (causes heavy merge conflicts in `children.go`, `runner_conv_input.go`, and `runner_inbox_steer.go` instead of building cleanly on Target #1's retired report-hold model).
- **(4601) [technical] Upgrade Claude worker `ItemSteer` to `GradeNative` using the unconfirmed `st.Steer` stdin delivery path (`ctl.steer != nil && ctl.reports == nil`):**
  - Upgrade `ClaudeCatalog()` worker `ItemSteer` to `GradeNative` and allow workers with `ctl.steer != nil && ctl.reports == nil` to use the same unconfirmed `st.Steer` stdin delivery path as Claude leads for parent/peer mail, `SystemNotice` (`Capability grant`), `ExecNotice`, and user steers, preserving `workerInstruction` exclusion, `noteGenuineSteer()` gating, hard-cap abort fence invariants, and `claude_events.go` duplicate-bubble safety; accepts the narrow abort-window non-requeue trade-off already standard on Claude leads.
  - *Rejected:* Keeping Claude workers on `GradeUnsupported` (leaves parent mail, `Capability grant` notices, and `ExecNotice` queued 20+ minutes until turn end) or forcing `c.steered` requeue without `UserTaken` (double-delivers consumed steers).
- **(4602) [technical] Propagate `SystemNotice` into in-memory `HeldView` and render `origin.system` in `dashboard.tmpl` `{{define "held"}}`:**
  - Propagate `SystemNotice` classification into in-memory `HeldView` (`pageview_inbox.go`) and render a dedicated `origin.system` (`"시스템"` / `"system"`) badge across locale tables in `dashboard.tmpl` `{{define "held"}}` for `SystemNotice` items, preserving whiteboard and exec-notice rendering.
  - *Rejected:* Hardcoding `origin.whiteboard` for all non-`ExecNotice` held entries (mislabels `Capability grant` `SystemNotice` items as whiteboard origin).
- **(4603) [technical] Gate held-item steering UI and `POST /s/<rid>/steer` on session `ItemSteer` capability (and degrade `messageRequest.Steer` to held):**
  - Gate dashboard held-item steering UI (`held.steer` badge & `hsteer` button) and `POST /s/<rid>/steer` on session `ItemSteer` capability, returning `409 Conflict` on unsupported `/steer` and gracefully degrading `messageRequest.Steer` to held (`Steer: false`) so user messages are never rejected.
  - *Rejected:* Silently returning `200 OK` on `/steer` and rendering misleading `즉시 전달` (`held.steer`) tags and clickable `hsteer` buttons on non-steerable backends.
- **(4604) [announced] Compatibility Tier `T0` (transparent, patch-safe for `v0.55.9`):**
  - Confirmed `T0` per `AGENTS.md` `### Compatibility Tiers` and `ai-docs/manuals/release-compatibility.md`: `HeldView` is in-memory only (`pageview_inbox.go:23-64`), `wsinbox.Entry` already persists `Steer` and `SystemNotice` (`wsinbox/inbox.go:206,231`, `inbox_store.go:54-65,169-179`), and no MCP tool/arg, `/mcp` hello, shared store on-disk schema, tracker event, or config/`rsrc` manifest field changes.
  - *Rejected:* Classifying in-memory `HeldView` origin rendering or capability-gated `/steer` as a T1/T3 cross-version change.

- **(4605) [technical] Resolve steering support once per session projection or write via runtime agent metadata.**
  - The runner exposes an optional `CanSteer` through `AgentSessionMeta` for hosted leads and workers. Read live `c.caps.Allows(ItemSteer)` first, then the registered catalog for the record's role and backend when no capabilities have arrived. Explicit unsupported always wins. Where no catalog verdict exists, preserve the existing live-adapter behavior, including external terminal sessions (`inbox_routes.go:217-240`, `steer_boardless_test.go:16-80`).
  - *Rejected:* Importing `wsagent` into `wsdashboard` creates a cycle. Persisting a snapshot field adds cross-version state. Treating missing metadata as unsupported disables existing independent adapters.
- **(4606)=a [policy] Apply (4603) to `POST /s/<rid>/steer-all` (owner confirmed).**
  - Return `409 Conflict` before any bulk mutation when the session does not support steering. Preserve existing bulk behavior for supported sessions. External terminal adapters have no daemon process-level steer control and retain their own delivery path under (4605).
  - *Rejected:* Option (b), hiding controls while allowing unsupported bulk requests to return `200` and remap held IDs. A stale client could bypass the single-item guard.
- **(4607) [technical] Use the existing neutral `.src` style for the system origin.**
  - `dashboard-conversation.css:100` already pairs `--wb-muted` with `--wb-muted-fg`. Omit the `.wb` class so `outboxBubble` cannot clone the system label as a whiteboard source.
  - *Rejected:* A new `.src.sys` color rule duplicates the existing token pair without adding information.
- **(4608) [announced] Preserve final worker admission for both unconfirmed writes.** `worktree_release.go:342-371` serializes `noteReleased` and `admitInput` on `inputMu`. A snapshot alone cannot protect either stdin write from checkout release.
- **(4609) [announced] Honor capability and the explicit held acknowledgement throughout the composer.** Under (4603) and (4606), an unsupported draft must still be submitted. Retrying a refused promotion via the bulk route would turn a successful held send into a spurious conflict. An absent acknowledgement field retains the supported legacy fallback.
- **(4610) [announced] Run the two dashboard Node suites directly.** `frontend/package.json:7-12` limits the npm test script to frontend TypeScript and testwait helpers. Neither the Go suite nor the frontend static checks execute these dashboard tests.

## Compatibility Tier Analysis

Confirmed under `(4604)`: **Tier T0 (transparent, patch-safe for `v0.55.9`)**.

- **In-memory dashboard view (`HeldView`):** `HeldView` (`agents-plugin-tool/internal/wsdashboard/pageview_inbox.go:23-64`) is a render-time, in-memory projection only; adding `SystemNotice` / origin classification and `CanSteer` writes nothing to disk and alters no wire schema.
- **Persisted inbox entries (`wsinbox.Entry`):** Both versions serialize and read the same optional `steer` and `systemNotice` fields (`wsinbox/inbox.go:206,231`, `inbox_store.go:54-65,169-179`). Older binaries can read new entries and vice versa. Reopening needs no migration or reconstruction.
- **Dashboard HTTP routes & template:** The daemon serves both the UI and the `/steer`, `/steer-all` and message handlers. An older open page can receive the existing `409 Conflict` error for an unsupported promotion. The held IDs and entries remain intact. Message submission retains its `steered` response field and accepts unsupported steer requests as held messages.
- **Untouched cross-version surfaces:** Zero changes to MCP tools or arguments, `/mcp` hello handshake, shared store on-disk schemas, tracker event types, or config/`rsrc` manifests.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- **Sequencing (`blocked-by`):** Depends on `261214-refactor-retire-turn-done-report-contract-and-unify-mail` landing first so `turn_done` report-hold coupling is retired before unconfirmed Claude worker steers are enabled. Before dispatch, verify the landed FIFO mail flush, advisory-turn promotion and derived child `Holding` against Target #1 decisions (4037), (4081), (4045) and (4085).
- **Safety & gating invariants (Phase 1):** Strictly preserve `workerInstruction` exclusion (`children.go:634-652`), `noteGenuineSteer()` gating (`compaction_hardcap.go:207-230`) so `SystemNotice` / `ExecNotice` do not mark genuine steer state, hard-cap abort fence (`compaction_cap_fence.go:12-252`; `Delivery.SystemNotice` contract at `agent_delivery.go:38-41`) and `c.refreshHolding()` invariants (`(pending 261214-refactor-retire-turn-done-report-contract-and-unify-mail)`), and `claude_events.go:274-285` duplicate-bubble safety in `applyLive`. Preserve the checkout-release fence on both worker writes per (4608).
- **i18n locale parity (Phase 2):** Add `origin.system` to `ko.json`, `en.json`, and **every** other locale file among all 11 files under `agents-plugin-tool/internal/wsi18n/tables/` (`de.json`, `en.json`, `es.json`, `fr.json`, `it.json`, `ja.json`, `ko.json`, `pt-BR.json`, `ru.json`, `zh-Hans.json`, `zh-Hant.json`), and verify `internal/wsi18n/keys_test.go:215-315` parity tests pass.
- **Performance (`ai-docs/manuals/performance.md`):** Keep `HeldView` derivation and `ItemSteer` capability checks in-memory over active session/catalog state with zero extra disk touches or O(N) threshold sweeps on hot interactive paths.
- **UI & styling (`ai-docs/manuals/dashboard-style.md`):** Render `origin.system` and capability-gated `.heldtag` badges using borderless Material tonal surfaces and canonical CSS tokens (no `1px` boxy borders or un-tokenized colors).
- **Host-neutral execution (`(3909)=a`):** Check `ws/config.get` for `exec.lock_profiles` before choosing execution placement; omit `profile` to run `ws/exec.locked` locally when no remote offload profile is configured. Never hardcode machine-specific profile names.
- **Unified test wait criteria (`ai-docs/manuals/testing.md`, `ai-docs/manuals/frontend-authoring.md`):**
  - Every new or modified Go test must use `wstestutil.Wait*` / `ShortTimeout*` or a fake clock (zero raw `time.Sleep`, `time.After`, `NewTimer`, `Now().Add`, `WithTimeout`, or positive-budget `WaitFor`/`Deadline`; zero new baseline rows; must pass `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`).
  - Every new or modified JS/Node test must use `internal/wstestutil/js/testwait.*` or omitted/inherited defaults (zero per-test `{ timeout }` literals or fixed `setTimeout`/`page.waitForTimeout` sleeps; must pass `TestJSTestwaitRatchet` in `agents-plugin-tool/internal/frontendcontract/jstestwait_test.go:60`).
- **Fast frontend verification (`(3807)=a`):** Run from `agents-plugin-tool/` the fast quantitative frontend gates (`node frontend/build.mjs --install`, `npm run --prefix frontend verify`, `python3 scripts/generate-package-assets.py --check`, `go test ./internal/frontendcontract/...`) and live visual peek/look rather than unfiltered `-tags browser` sweeps; any targeted `-tags browser -run <specific>` run is opt-in only.

## Prior Decisions

- 261214-refactor-retire-turn-done-report-contract-and-unify-mail (Decisions 3979, 4037, 4045, 4081, 4085) — bearing: constrains. Recheck the landed FIFO mail flush, advisory promotion and derived child Holding at dispatch. These contracts are pending on this branch.
- 261214-bug-compaction-hard-cap-latch-and-post-cap-drain (2026-12-14, Decisions): "Mark capabilityGrantNotice with Steer: true and SystemNotice: true (excluding SystemNotice from workerInstruction, respecting holdsNotices(ctl) on both workers and leads ...)" — bearing: constrains
- 9a1334e27c (2026-11-30, commit): "(1834)=a: Removed stale NoWorkerCompactionSteer: true on Werk (internal/wsagent/werk.go) so all 5 built-in harnesses (Claude, Codex, Pi-RPC, AgY, Werk) deliver mid-turn worker compaction steers" — bearing: supports
- d20202cd6d (2026-11-17, commit): "The catalog sits on BackendRegistration (Decision 9: with or beside the registry) so a stage-3 harness joins by registering a profile with its backend, not by editing a shared table keyed by harness name." — bearing: constrains
- 261107-feat-ws-dashboard-steer-promotion (2026-11-07, Result): "Page: POST /s/<rid>/steer {id} behind the same Origin, adapter (409), and id (400 malformed, 409 gone) checks, answering the new {id}. The held bubble shows a steer button, or a steer marker with no button once steered." — bearing: constrains
- 1ac50554ff (2026-11-15, commit): "Rejected: keeping Command with Steer=true. Drain would hand it to the adapter as a command, which mid-turn is exactly what cannot run. Rejected: a new wire field. The existing Parts+Steer entry shape carries it." — bearing: constrains
- bebb8ef4fe (2026-11-24, commit): "Owner-directed T0 hotfix to deliver ws/cron prompts mid-turn as steered inbox entries rather than holding them until turn end." — bearing: constrains
- 43a1a1993f (2026-12-14, commit): "Decision (2974): deleting the workerUsesMidTurnCompactionSteers && !durable clause restores the standalone internal advisory turn (compactInternalTurn) for external workers that crossed worker_advisory without receiving any mid-turn steer" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/{catalog.go,claude.go,runner_operations.go,runner_conv_input.go,children.go,catalog_test.go,compaction_v2_test.go}, agents-plugin-tool/internal/wsdashboard/{pageview_inbox.go,pageview_session.go,inbox_routes.go,agent_sessions.go,assets/dashboard.tmpl,assets/dashboard-composer-delivery.js,assets/dashboard-composer-status.js,assets/dashboard-composer-outbox-bubble.js}, agents-plugin-tool/internal/wsi18n/tables/*.json |
| scope.surface | cross-module | wsagent catalog/steer paths, wsdashboard HeldView/AgentSessionMeta/HTTP steer and message routes/templates/JS, and wsi18n locale tables |
| scope.new_public_symbol | yes | HeldView.SystemNotice, HeldView.CanSteer and AgentSessionMeta.CanSteer in internal/wsdashboard/{pageview_inbox,agent_sessions}.go |
| scope.new_type_contract | no | HeldView and AgentSessionMeta extensions stay in-memory only and preserve T0 wsinbox.Entry and wire schemas |
| scope.test_surface | existing | internal/wsagent/{worktree_release_test.go,catalog_test.go,compaction_v2_test.go,lead_claude_approval_test.go}, internal/wsdashboard/{conversation_flat_test.go,inbox_routes_test.go,steer_boardless_test.go,testdata/steer-outbox.test.cjs,testdata/convo-steer-all.test.cjs}, internal/wsi18n/keys_test.go |
| complexity.reuse_points | confirmed | unconfirmed st.Steer in runner_inbox_steer.go:44-75 and runner_conv_input.go:253-263, claudeProcess.Steer in claude_process.go:38,110, HeldView/heldViews in pageview_inbox.go:23-64,1173-1214, and AgentSessionMetaHost in agent_sessions.go:209-247 |
| complexity.side_effect_risk | moderate | touches worker steer/mail FIFO ordering and nil-reports branches in children.go and runner_conv_input.go alongside Target #1 retirement, plus dashboard HeldView/outboxBubble/steer gating |
| risk.correctness | moderate | checkout-release races, composer flush fallback, nil-pointer risk if steerMail/takeSteerLive assume ctl.reports != nil, FIFO mail vs steerWorker ordering under Target #1, workerInstruction/noteGenuineSteer/capFence exclusions, and CanSteer resolution for non-hosted sessions |
| risk.fit | moderate | layers on Target #1 children.go/compaction.go changes and preserves non-branching harness trait boundaries between wsagent and wsdashboard |
| risk.test | moderate | catalog_test.go:285 and compaction_v2_test.go:164-191 currently pin GradeUnsupported, plus TestTestwaitRatchet, TestWindowsTestStaticGuards, and TestJSTestwaitRatchet enforcement |
| risk.security_or_contract | moderate | capability check on POST /s/<rid>/steer and /steer-all returning 409 Conflict while degrading messageRequest.Steer to held and keeping T0 cross-version compatibility |

## Phases

### Phase 1: Enable Claude Worker Mid-Turn Steering (`internal/wsagent/`)

1. **Upgrade Claude worker capability and process steer wiring:**
   - In `ClaudeCatalog()` (`agents-plugin-tool/internal/wsagent/catalog.go:421-424`), upgrade `RoleWorker` `ItemSteer` from `GradeUnsupported` to `GradeNative` (matching `RoleLead`, alongside `codex` `:470-491` and `agy` `:534-555`), and update `catalog_test.go:285` and `compaction_v2_test.go:164-191` where `GradeUnsupported` and `steersMail() == false` are currently pinned.
   - Update `agents-plugin-tool/internal/wsagent/claude.go:56-59` to reflect that Claude workers expose the unconfirmed `st.Steer` stdin path (`claude_process.go:37-51, 107-110, 116-128`, where `processControls{Process: p, steer: p}` and `reports: nil` are already constructed).

2. **Unblock unconfirmed worker mid-turn steer delivery (`ctl.steer != nil && ctl.reports == nil`):**
   - Update `steersMail()` (`agents-plugin-tool/internal/wsagent/runner_conv_input.go:172-190`, gating at `:189`), `steerMail()` (`runner_conv_input.go:196-299`, adding an unconfirmed `ctl.steer.Steer` branch matching `:253-263` for `!c.rec.Lead && ctl.reports == nil` instead of assuming `ctl.reports.Steer` at `:283`), `steerWorker()` (`agents-plugin-tool/internal/wsagent/children.go:600-653`, early return on `ctl.reports == nil` at `:605-607`, and `len(c.rec.Mail) > 0` FIFO flush at `:611` `(pending 261214-refactor-retire-turn-done-report-contract-and-unify-mail)`), and `takeSteerLive()` (`children.go:669-715`, where `:689` currently checks only `controlsFor(c.proc).reports != nil` and must also route `ctl.steer != nil && ctl.reports == nil` via `ctl.steer.Steer`) so workers with `ctl.steer != nil && ctl.reports == nil` deliver mid-turn over the same unconfirmed `st.Steer` stdin path as Claude leads (`runner_inbox_steer.go:44-75`, unconfirmed lead path `:46, :58-70`), building on Target #1's retired `turn_done` report-hold model (including `compaction.go:1466, 1483` `(pending 261214-refactor-retire-turn-done-report-contract-and-unify-mail)`).
   - Keep `c.admitInput` around the final `st.Steer` call for both worker mail and inbox writes (`runner_conv_input.go:283`, `children.go:697`). If checkout release wins, skip the write, retain worker refusal and pending-input accounting, and notify held mail senders through the existing refusal path. Do not stop the process, mark a successful steer, or publish a success bubble on refusal. The lead examples illustrate the transport only.
   - Ensure all four mid-turn sources deliver on running Claude workers:
     1. Parent/peer mail (`steersMail()` / `steerMail()`),
     2. `SystemNotice` (`Capability grant`: `capability_grant.go:403, 498, 540-549`, `agent_delivery.go:36-134`, `runner_operations.go:275-339` setting `entry.Steer = true, entry.SystemNotice = true` at `:318`),
     3. `ExecNotice` (`exec_seams.go:368-499`, `AdmitCompletion` `Steer: true` at `:419-420`), and
     4. User steers (`runner_inbox_steer.go:11-75`).
   - Strictly preserve:
     - `workerInstruction` filtering (`children.go:634-652`, `compaction.go:341-355`): exclude `SystemNotice` and exec notices, retaining genuine user instruction text even in mixed batches,
     - `noteGenuineSteer()` gating (`compaction_hardcap.go:207-230`, alongside `allowsCompactionSteer` at `compaction_steer.go:25-51`) so `SystemNotice` and `ExecNotice` deliveries do not trigger genuine-steer side effects,
     - `takeSteerLive()` (`children.go:669-715`, called at `:649`) and `unsteer()` / `requeueSteered()` (`children.go:820-861`) separation between report-capable (`ctl.reports != nil`) and unconfirmed (`ctl.reports == nil`) backends, and
     - hard-cap abort fence (`compaction_cap_fence.go:12-252`; `Delivery.SystemNotice` contract at `agent_delivery.go:38-41`) and `c.refreshHolding()` invariants `(pending 261214-refactor-retire-turn-done-report-contract-and-unify-mail)`.

3. **Verify `claude_events.go` echo behavior for `applyLive`:**
   - The shared mapper (`claude_events.go:274-285`, `claude_control_events.go:147-165`, `claude_results.go:96-132`) handles tool results and approval settlement. Plain user text emits no `wslive.KindUser`. The lead recording (`testdata/claude-lead-steer.jsonl:9,14`, `TestClaudeLeadSteeredMessageJoinsTheTurn`) shows an echo. Worker turn fixtures (2.1.322 and 2.1.326) show tool results but do not establish mid-turn echo behavior.
   - Check a worker stream with an injected `{"type":"user"}` line under the actual worker arguments (`claude.go:488-501`). Record version and echo observation separately from synthetic replay. Exercise both echo and no-echo through the worker mapper and runner. Require one expected live entry per successful single input, no extra turn or duplicate bubble, and intact tool-result handling.

4. **Verification (Phase 1):**
   - Add unit and integration tests in `internal/wsagent/` covering: (a) Claude worker mid-turn delivery via `st.Steer` (`ctl.steer != nil && ctl.reports == nil`) for parent/peer mail, `SystemNotice`, `ExecNotice`, and user steers; (b) `claude_events.go:274-285` echo handling with zero duplicate live ring bubbles; (c) `workerInstruction` exclusion, `noteGenuineSteer()` gating for `SystemNotice`/`ExecNotice`, and hard-cap abort fence / `c.refreshHolding()` invariants.
   - Exercise both paths with a causal barrier between the initial snapshot and the final write (`worktree_release_test.go:254-285`). Verify release-first refusal, intact accounting, no write, no success event and no process stop. When admission wins, release waits for the write to return.
   - Use unified wait criteria (`wstestutil.Wait*`, `ShortTimeout*`, or fake clock; zero raw `time.Sleep`, `time.After`, or new baseline rows).
   - Run via `ws/exec.locked` from `agents-plugin-tool/` (checking `ws/config.get` for `exec.lock_profiles`; omitting `profile` locally if none is configured):
     - `go test -race -count=1 ./internal/wsagent/...`
     - `GOMAXPROCS=2 go test -race -count=5 ./internal/wsagent/...`
     - `go test ./internal/wstestutil/...` (`TestTestwaitRatchet`, `TestWindowsTestStaticGuards`)
     - `GOOS=windows go vet ./internal/wsagent/...`

### Result (f41aa098e7) - 2026-12-15

- Enabled native Claude worker steering for fresh and queued mail, user messages, capability grants and async completions. The shared transport selector prefers acknowledged writes. A successful plain stdin write consumes the input immediately, so only acknowledged transports keep recovery journals. This retains the lead's narrow abort-window loss risk and prevents replay of consumed messages.
- Preserved the final checkout-release barrier, sender order, advisory promotion, notice filtering, hard-cap fences and derived Holding. Updated daemon replacement coverage to assert exactly one delivery on the already running turn, including sender metadata and no new queued input.
- Live Claude Code 2.1.337 worker probe injected a second user line at Read tool use. One result answered both messages, with a tool result and no plain user echo. Separate mapper and runner regressions covered echo and no echo, one live bubble and intact tool results.
- Go 1.23.12 focused tests passed including causal checkout-release races, mixed batches, compaction and reattachment. The first full race run exposed the stale reattachment expectation and two transient failures (held count and a git subprocess crash). All three passed twice under isolated race runs. Wait and Windows static guards, native and Windows vet passed. Both independent medium reviews found no issues.
- The ticket-wide verification record in Phase 2 covers the post-fix full and two-core repeated race runs launched at this checkpoint.

### Phase 2: Honest Held-Item Origin Badges & Capability-Gated `/steer` (`internal/wsdashboard/`, `internal/wsi18n/`)

Depends on Phase 1 (which upgrades Claude worker `ItemSteer` to `GradeNative` so capability-gated UI and routes reflect real mid-turn steerability).

1. **Propagate `SystemNotice` origin and `CanSteer` into `HeldView` (`internal/wsdashboard/pageview_inbox.go`):**
   - Project `Entry.SystemNotice` and the session's `CanSteer` into `HeldView` in `heldViews` (`pageview_inbox.go:23-64,1173-1214`, `pageview_session.go:428`). Reuse the same in-memory verdict per (4605) in rendering and fresh request admission (`agent_sessions.go:209-247`, `runner_operations.go:567-644`). Read capabilities under the existing session lock, with no per-entry runner lookup. Keep persisted `Entry.Steer` independent of display eligibility.

2. **Add `origin.system` across all locale tables (`internal/wsi18n/tables/`):**
   - Add `origin.system` (`"시스템"` in `ko.json`, `"system"` in `en.json`, and matching translations across all 11 locale files under `agents-plugin-tool/internal/wsi18n/tables/`: `de.json`, `en.json`, `es.json`, `fr.json`, `it.json`, `ja.json`, `ko.json`, `pt-BR.json`, `ru.json`, `zh-Hans.json`, `zh-Hant.json`, alongside `held.held`..`held.steerbtn.title` at `:331-335` and `origin.mail`, `origin.terminal`, `origin.whiteboard` at `:7609-7611`; parity enforced by `keys_test.go:215-315`).

3. **Fix `{{define "held"}}` origin and steer badge rendering (`internal/wsdashboard/assets/dashboard.tmpl`, `dashboard-composer-status.js`):**
   - In `dashboard.tmpl:447`, retain the dedicated `ExecNotice` command/status row. For other held entries render `origin.system` on `.src` per (4607) for `SystemNotice`, otherwise preserve `origin.whiteboard` on `.src.wb`.
   - Gate every held `held.steer` label (including the exec row) on `CanSteer && Steer`. Show `held.held` otherwise. Offer `hsteer` only for eligible unsteered items and preserve cancel. Apply the same gate to the composer `#heldacts` clone and `outboxBubble` (`dashboard.tmpl:61,447,453`, `dashboard-composer-outbox-bubble.js:2-28`). Respect the server's explicit `steered:false` even if the submitted body requested steering. Verify no unsupported `[data-steer]` enables the bulk button (`dashboard-composer-status.js:649-685`).
   - Gate `sendAndSteerAll`, `pumpComposerFlush` and `steerAllHeld` for all callers including keyboard, send-hold and selection actions (`dashboard-composer-delivery.js:208-257`, `dashboard-composer-status.js:685-698`). With unsupported steering, submit a draft once via normal held delivery even with an ordinary send in flight. Skip all pre- and post-draft promotions. Without a draft do nothing.
   - At `settle` and `outboxAcked` (`dashboard-composer-delivery.js:811,860-864`), distinguish explicit `steered:false` for a requested steer from an omitted field. The former settles as held without bulk retry or warning. Keep the supported legacy missing-field fallback and ordinary in-flight promotion ordering.

4. **Enforce `ItemSteer` capability in `/steer` and `/steer-all` and degrade `messageRequest.Steer` (`internal/wsdashboard/inbox_routes.go`):**
   - In `POST /s/<rid>/steer` (`inbox_routes.go:931-969`, `case "steer"`), check the target session's `ItemSteer` capability before calling `wsinbox.SteerWithAdmission`; return `409 Conflict` when mid-turn steering is unsupported.
   - For `POST /s/<rid>/steer-all` (`inbox_routes.go:970-1013`), apply the same check after request validation and before `SteerAllRemappedWithAdmission`. Return `409` without claiming, rewriting, remapping or waking on unsupported requests. Preserve supported board-incarnation checks, remaps, counts and the empty-queue response.
   - In message submission (`messageRequest.Steer` at `inbox_routes.go:125-127`, `sendMessage` `:783, 801`), gracefully degrade `Steer: true` to held (`Steer: false`) when `ItemSteer` is unsupported so user messages are never rejected.

5. **Verification (Phase 2):**
   - Update/add Go and JS/Node tests:
     - `internal/wsdashboard/conversation_flat_test.go` (`:43`), `inbox_routes_test.go` (`:513, 658, 721, 870, 898`), `steer_boardless_test.go` (`:60`) covering `HeldView` `SystemNotice` / `origin.system` rendering, `CanSteer` gating of `held.steer` / `hsteer`, `POST /s/<rid>/steer` returning `409 Conflict` when unsupported, and `messageRequest.Steer` degrading gracefully to `Steer: false`. Test explicit support and refusal, pre-init catalog fallback, external sessions without metadata, and unchanged board-incarnation checks. Confirm unsupported submissions return `steered:false` and leave one held message.
     - Verify unsupported single and bulk requests leave every held ID, order, flag and payload unchanged and cause no wake. Exercise supported bulk remapping, empty queues and stale-board refusal.
     - `internal/wsdashboard/testdata/steer-outbox.test.cjs` and `testdata/convo-steer-all.test.cjs` for supported and unsupported outbox buttons, tags, cancellation and bulk visibility (using `testwait` helpers / omitted defaults per `TestJSTestwaitRatchet` in `internal/frontendcontract/jstestwait_test.go:60`);
     - Exercise the actual flush and acknowledgement path. Check unsupported shortcut submissions with and without a pending send, no-draft behavior, explicit false with no follow-up POST or warning, supported legacy omission, and ordered promotion of ordinary in-flight sends.
     - Locale parity tests (`internal/wsi18n/keys_test.go:215-315`) verifying `origin.system` across all 11 files in `internal/wsi18n/tables/`.
   - Run from `agents-plugin-tool/` fast quantitative verification via `ws/exec.locked` (checking `ws/config.get` for `exec.lock_profiles`; omitting `profile` locally if none is configured):
     - `node frontend/build.mjs --install`
     - `npm run --prefix frontend verify`
     - `node --test internal/wsdashboard/testdata/steer-outbox.test.cjs internal/wsdashboard/testdata/convo-steer-all.test.cjs`
     - `python3 scripts/generate-package-assets.py --check`
     - `go test ./internal/frontendcontract/...`
     - `go test -race -count=1 ./internal/wsdashboard/... ./internal/wsi18n/... ./internal/wsagent/...`
     - `go test ./internal/wstestutil/...` and `GOOS=windows go vet ./internal/wsdashboard/... ./internal/wsi18n/... ./internal/wsagent/...`
   - Run live visual peek/look per `ai-docs/manuals/live-ui-workflow.md` to confirm `{{define "held"}}` badge rendering; keep `-tags browser` targeted and opt-in only (`steer_boardless_browser_test.go:1-32`, never unfiltered sweeps), recording any unrun broad browser suites under `omitted:`.

### Result (d3b84e74a1) - 2026-12-16

- The runner reads the live ItemSteer grade under the session lock. Before initialization it applies the first matching registered catalog entry for the session role at the newest version. Missing catalogs leave the adapter in control. Sessions refresh when the effective verdict changes. The projection retains stored steer intent independently of eligibility.
- Both promotion routes return 409 before touching the queue when steering is unsupported. Message submission stores one held message and returns an explicit false acknowledgement. External adapters retain their existing behavior. The dashboard renders a neutral system source in all 11 locales and keeps whiteboard and exec presentations distinct.
- The composer follows the refreshed capability for individual, bulk and shortcut actions. Unsupported drafts use ordinary delivery once. A refused steer settles as held, while a missing acknowledgement keeps the legacy promotion fallback. Tests drive the actual post, settle and acknowledgement paths, including ordinary sends already in flight.
- Compatibility remains T0. The new fields are in-memory metadata and view projections. No persisted inbox fields, MCP schema or shared-store formats changed.
- Focused Go tests and the two direct Node suites passed (65 combined, 26 and 39 individually). Phase 1 post-fix Go 1.23.12 wsagent race passed in 441.635s.
- Both medium reviews ran once. Performance was clean. Correctness found two Important issues, fixed in d3b84e74a1. The first optimistic held badge now clones a server-localized label and tooltip from the composer template, and the toast test extracts the same capability helper as the browser. The targeted browser-tagged outbox and toast tests passed.
- Frontend build produced 82 bundles. npm verify passed 4,253 tests with three optional browser skips, zero failures and zero warnings. Asset generation checks, frontend contracts, Go and JavaScript wait guards, Windows static guards and native and Windows vet passed.
- At the lead's direction, stopped the pre-Phase-2 five-run package race after 28 minutes due to shared build queue contention and replaced it with a focused two-core five-run race on the final worker code. It passed in 67.675s, covering Claude worker delivery, mailbox FIFO, compaction, daemon reattachment, metadata and checkout release.
- Inspected a Chromium dark-theme capture with live-source assets and the real composer template under a temporary Go overlay. System and whiteboard badges were legible, the exec row showed the right state, and only the supported view exposed a steer control. Both views retained cancel and a nonempty localized first-send badge and tooltip. No daemon swap.
- The combined Go 1.23.12 race command passed dashboard (1936.167s) and locales (169.369s). The worker package reported two assertion failures and no data race. TestAgyHeldFinalAndSuccessorPersistTogether captured the first turn and TestArchivedLeadMailDeferringPredicateStaysFalse saw a startup debounce decision. Both passed five isolated race runs and the full worker package passed separately with GOMAXPROCS=2 (510.025s). The final template and test repair also passed focused dashboard race tests, browser fixtures, refreshed static guards and vet. Passing checks emitted zero warnings.
