---
title: 세션 레일 홀딩 중단 버튼 및 세션 트리 재귀 종료
related:
  261203-feat-rail-child-sleep-and-lead-parking-timeout-15m: supersedes rail moon button behavior for sessions with live descendants while preserving self-only SafeStop for context-menu single-process stop
  261216-feat-interrupt-button-hold-guard-and-reject-feedback: reuses WsHoldConfirm hold-guard UX conventions
  261214-refactor-dashboard-rail-snapshot-cache-and-spawn-tree: shares rail snapshot projection and spawn-tree lineage concepts
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 12584f3e7de445a0
sage-review-completeness-reviewed: 12584f3e7de445a0
completed: 2026-12-20
---

# Session-Rail Hold-to-Stop Button and Recursive Session-Tree Stop

## Background

In the dashboard session rail (`agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl`, `{{define "rrow"}}`), each live process-backed hosted session renders a `.drstop` action button that switches between a 1-click moon (`d-stop-safe`) and a 1.5-second radial hold-to-stop button (`d-stop-unsafe`).

Today, both the safety predicate and the stop handler are strictly single-process:
- `Runner.safeStopSelfLocked()` (`agents-plugin-tool/internal/wsagent/runner_conv.go`) intentionally ignores daemon child sessions and hosted `exec` jobs (a contract originally pinned by `261203-feat-rail-child-sleep-and-lead-parking-timeout-15m` in `safe_stop_test.go`).
- As a result, a lead session with live spawned subagents or running agent `exec` jobs still renders the 1-click moon icon; clicking it stops only the lead process while descendants and `exec` jobs keep running and immediately wake the lead again on completion.
- `POST /agents/<id>/stop` (`agents-plugin-tool/internal/wsagent/http.go`) stops only the target process and exposes no recursive tree-stop operation.

This ticket updates the session-rail `.drstop` button so that any session with live `ParentRef` descendants or running subtree agent `exec` jobs switches from the 1-click moon to a 1.5-second radial hold-to-stop button that recursively stops the session tree leaf-to-root (including fencing and stopping subtree agent `exec` jobs), while preserving single-process-only stop in the row's right-click context menu.

## Decisions

- **(6160) Reversible leaf-to-root process Stop + agent `exec` fence & stop (Owner confirmed `a`):**
  - Holding `.drstop` on a session with a live subtree performs a reversible **process Stop** deepest-first (leaf → root): it ends each target node's running process and releases its holder (`stopProcess`), preserving conversation history, durable records, and queued/held mail so every stopped session remains resumable on the next message or mail. It NEVER closes conversations.
  - Before/during the leaf-to-root process stop, the cascade fences and stops all running **agent-origin** `exec` jobs owned by every node in the target subtree so completing `exec` jobs cannot immediately re-wake a stopped parent. Standalone user-origin worktree `exec` jobs are NOT stopped.
  - **Critical resumability invariant:** Unlike `CloseConversation` (where conversations remain closed), `StopTree` MUST release all temporary `exec` and spawn-admission fences upon exit (both on full success and on partial failure) so stopped sessions can immediately resume, run `exec`, and spawn children when woken later.
  - *Rejected:*
    - `(6160)=b`: Stop processes leaf-to-root while leaving running `exec` jobs alive — rejected because completing `exec` jobs would re-wake the stopped root.
    - `(6160)=c`: Destructive recursive `CloseConversation` cascade — rejected because the rail `.drstop` button replaces sleep/stop, not permanent close (which remains a separate context-menu action).

- **(6161) Tree-stop boundary and hold trigger predicate (`ParentRef` lineage, excluding hired peers and drag-nested sessions) (Owner confirmed `a`):**
  - A session has a live stop-tree (`HasLiveTree == true`) when ANY of the following holds across its `ParentRef` subtree (traversing ALL `ParentConversation` and `ParentLead` edges recursively across all harnesses — matching `exec_lifecycle.go` `DescendantIDs`/`Subtree`):
    1. At least one `ParentRef` descendant (any depth) currently has a live process (whether actively working OR idle).
    2. At least one pending spawn reservation (`pendingSpawns`) exists under the root or any `ParentRef` descendant.
    3. At least one running agent-origin `exec` job exists on the root (`OwnAgentExecJobs` / `LiveExec`) or on any `ParentRef` descendant (`SubtreeExecJobs`).
  - **Exclusions:** Layout-only **hired peers** (`session_hire.go` attaches accepted hires via display layout without `ParentRef` lineage) and **drag-nested sessions** (display-only layout nesting) are strictly excluded from both the hold trigger and the recursive stop cascade.
  - **Lineage helper boundary:** MUST NOT silently reuse `descendsFrom` (`children.go`), because `descendsFrom` restricts `ParentLead` edges to Pi/agent-worker backends for legacy close behavior (pinned by `rail_close_test.go`). Keep `descendsFrom` / `CloseConversation` behavior unchanged; introduce or share an explicit `ParentRef`-based subtree walk (consistent with `exec_lifecycle.go` `DescendantIDs`/`Subtree`) that traverses both `ParentConversation` and `ParentLead` edges regardless of harness.
  - **Child-row semantics:** Holding `.drstop` on a child row applies the exact same recursive logic rooted at that child — it stops only that child's own subtree, never its ancestors or siblings.
  - *Rejected:*
    - `(6161)=b`: Switch to hold only when a descendant is actively busy (`busy-only`) — rejected because leaving idle-but-alive child processes undermines tree-stop intent.
    - `(6161)=c`: Include layout-attached hired peers in the tree stop — rejected because hired peers are independent top-level leads, matching existing recursive-close protection.

- **(6162) Right-click context menu preserves single-process-only stop gated by self-safety (Owner confirmed `a`):**
  - The right-click / long-touch row context menu (`dashboard-lead-menu.js`) keeps its single-process stop action, relabeled clearly as **"Stop this process only"** (`이 프로세스만 끄기` and equivalent phrasing across all 11 `wsi18n` locales).
  - Its guard depends ONLY on **self-safety** (`st.safe_stop`):
    - Self-safe (idle process, no own active turn/approval/native subagents/compaction/bgTasks): **1-click** posting `POST /agents/<id>/stop` with `{"safe_only": true}` (even when live daemon descendants or subtree `exec` jobs exist).
    - Self-unsafe (own turn/approval/native subagents active): **1.5s bar hold** posting `POST /agents/<id>/stop` with `{}`.
  - *Rejected:*
    - `(6162)=b`: Force 1.5s hold on context-menu single-process stop whenever descendants or tasks exist — rejected because the user already explicitly opened the context menu to select single-process stop, and stopping an idle process is safely reversible.

- **(6163) Additive `POST /agents/<id>/stop` `{tree: true}` extension, partial-failure reporting, `409` race defense, `WsHoldConfirm` reuse, and 11-locale `wsi18n` update (Owner confirmed `ok`):**
  - Extend `POST /agents/<id>/stop` additively with `tree?: boolean` instead of introducing a separate stop-tree HTTP endpoint, minimizing caller and test surface.
  - Reuse `window.WsHoldConfirm` (`1500ms` radial mode on `.drstop`) and add `@media (prefers-reduced-motion: reduce)` handling for `.drstop` radial hold in `dashboard-rail.css` (aligned with `dashboard-hold-confirm.css`).
  - Keep self-safe (`SafeStop` / `safe_stop`) and tree-active (`HasLiveTree` / `has_live_tree`) as separate fields and separate client hold-override sets (`railStopNeedsHold` vs context-menu `stopNeedsHold`) so a rail `409` caused by a newly spawned child flips `.drstop` in-place to hold-to-stop without blocking 1-click single-process stop in the context menu when the process itself is still idle.
  - Update all 11 `wsi18n` locale tables (`en`, `ko`, `ru`, `it`, `fr`, `pt-BR`, `zh-Hans`, `de`, `es`, `ja`, `zh-Hant`).

- **(6166) Explicit tree-stop acknowledgement (lead confirmed; renumbered from local (6164)):**
  - Add `TreeStopped bool` with `json:"tree_stopped,omitempty"` to `stopTreeResponse`; set it to `true` whenever the server handles a `tree: true` request, including safe-only success and partial failure. This marks tree-handler support, not that every node stopped successfully; `failed` remains authoritative for partial failures.
  - Legacy requests without `tree: true` retain their existing response shape, omitting `tree_stopped`, `stopped`, `skipped` and `failed`.
  - For a non-safe-only rail tree-stop request (`{tree: true}`), HTTP `200` without `tree_stopped === true` must show a localized warning/reload toast instead of silently reporting a completed cascade. This detects a retained new tab talking to an older daemon after downgrade; it cannot prevent that older server's single-process stop.
  - Add the warning key to all eleven locales and test a successful older-server response that omits the marker.
  - Rejected: silently treating an older server's successful single-process response as a completed tree cascade. A new endpoint or hard version boundary is unnecessary for this additive acknowledgement.

- **(6167) Admission-boundary verification (technical, auto-confirmed from completeness autonomous issue):** Define the StopTree admission boundary explicitly and account for spawn reservations and agent exec starts already admitted before fencing, publication while collecting the subtree, and admission between safe-only checking and stopping. Use deterministic barriers to prove admitted work is either included and stopped or prevented from publishing/starting beyond the boundary. Prefer coordinated admission and settlement over a one-time topology snapshot, which can miss in-flight children/jobs and permit a completion wake after the cascade.
- **(6168) Overlapping fence ownership (technical, auto-confirmed from completeness autonomous issue):** Release only temporary fences owned by this StopTree operation; preserve fences owned by concurrent StopTree/CloseConversation operations and permanent committed-close fences. Verify overlapping operations and both success/failure cleanup. Prefer ownership-aware cleanup over unconditional unfencing, which can reopen another operation's admission boundary.
- **(6169) Locking and termination acceptance (technical, auto-confirmed from completeness autonomous issue):** State the locking protocol for tree collection, admission fences, reservation settlement, wake/resume coordination and process/exec termination. Never hold `r.mu` across `c.mu`; do not hold runner/admission/Lead write locks while awaiting callbacks or settlement that require those locks. Use deterministic contention and existing cancellation/shutdown/error seams to prove termination and owned-fence cleanup without adding a new public cancellation API. Prefer explicit lock-order and callback progress checks over timing-based race tests, which cannot establish absence of a deadlock.

- **(6170) Origin-aware exec integration (technical, auto-confirmed from design autonomous issue):** Adapt the internal exec integration so StopTree fences/stops only agent-origin jobs, including when a user-origin job shares an owner/worktree. Preserve existing CloseConversation semantics and operation-owned cleanup. Existing `execjob/hosted_ops.go:600-642` StopOwner/FenceOwner select every origin; using them unchanged would violate (6160). Prefer an origin-aware internal seam over applying the all-origin close helper directly.
- **(6171) Completion admission and pending notices (technical, auto-confirmed from design autonomous issue):** Include completion admission and pending-notice settlement in the stop boundary. An exec may naturally complete during the cascade and leave a deferred notice for retry (`execjob/hosted_notice.go:30-59,84-94`); prevent stopped work from waking the tree after unfencing, while preserving already-admitted inbox mail and existing conversation retention. Prefer coordinated completion settlement over merely killing running jobs, which misses late retry paths.
- **(6172) Reliable process retirement outcomes (technical, auto-confirmed from design autonomous issue):** Use loop-owned stop coordination and reliable retirement/error evidence to decide `stopped` versus `failed`; calling `stopProcess` alone is not proof of termination. That helper returns no error, ignores `proc.Close` errors, and has retirement-related early returns (`wsagent/runner_events_process.go:415-474`). Preserve its existing consumers' behavior while adapting the StopTree path to observe actual outcomes; do not report a live/wedged holder as stopped.
- **(6173) Lock-safe cascade protocol (technical, auto-confirmed from design autonomous issue):** Await exec binding before lifecycle serialization; fence admissions, settle existing reservations outside callback-required locks, recollect published descendants, then retire deepest-first. Keep runner and conversation locks separate, release only owned fences, and derive HasLiveTree from memory-only projections. Prefer this ordered protocol over waiting for exec binding or publication while holding lifecycle/callback-required locks, which can deadlock completion and admission.

- **Compatibility Tier: T0 transparent** (per `ai-docs/manuals/release-compatibility.md:62,76-79`):
  - **Writer / reader sites:** `agents-plugin-tool/internal/wsagent/http.go` (`POST /agents/<id>/stop`), `agents-plugin-tool/internal/wsagent/runner_state.go` (`State` JSON), and `agents-plugin-tool/internal/wsdashboard/agent_sessions.go` (`AgentSessionMeta`, in-memory/transient API projection only — zero on-disk SQLite/JSONL/config store changes).
  - Legacy callers sending `{}` or `{"safe_only": true}` hit unchanged single-process semantics, unchanged HTTP `409` plain-text error (`"session no longer safe to stop"`), and unchanged top-level `State` JSON fields on HTTP `200`.
  - All new request/response/state fields (`tree`, `tree_stopped`, `stopped`, `skipped`, `failed`, `has_live_tree`) are optional/additive with `omitempty`; older clients ignore unknown JSON fields and newer servers default absent `tree` to `false`. No persistent file overwrite or downgrade data loss occurs.
  - **Old client / new server:** absent `tree` remains single-process-only with the exact legacy response. Existing clients ignore optional state additions.
  - **New client / old server:** the old decoder (`wsagent/http.go:388-396`) ignores unknown `tree` and performs single-process stop, returning legacy `State` without `tree_stopped`. The new client warns/recommends reload on a non-safe-only tree request without that acknowledgement; it must not claim descendants were stopped. This is a detectable reversible fallback, not a guarantee that the old server can execute a cascade.
  - **Recovery:** no persisted format changes are involved; reopening the newer daemon restores tree-stop support, and stopped conversations remain resumable.

## Contracts

### 1. HTTP API: `POST /agents/<id>/stop`

Request JSON (additive extension of `wsagent/http.go`):

```json
{
  "safe_only": false,
  "tree": false
}
```

Behavior matrix:

| `tree` | `safe_only` | Caller | Semantics |
|---|---|---|---|
| `false` / omitted | `false` / omitted | Context menu (bar hold) / legacy | Unchanged single-process stop of `<id>` (`stopProcess` only; children & `exec` untouched). Returns HTTP `200` `State` JSON. |
| `false` / omitted | `true` | Context menu (1-click) / legacy | Unchanged single-process safe stop: checks `safeStopSelfLocked()` only. Returns HTTP `409` plain text (`"session no longer safe to stop"`) if self-unsafe; else stops `<id>` and returns HTTP `200` `State` JSON. |
| `true` | `true` | Rail `.drstop` (1-click moon) | Atomic tree-safe check: requires BOTH `safeStopSelfLocked()` AND `!hasLiveTreeLocked()` (no live `ParentRef` descendants, no pending child spawn reservations in subtree, no live subtree agent `exec`). If either fails → HTTP `409` plain text (`"session no longer safe to stop"`). If both pass → stops `<id>` and returns HTTP `200` `StopTreeResponse` JSON. |
| `true` | `false` / omitted | Rail `.drstop` (1.5s radial hold) | Executes `StopTree(id)`: fences subtree spawn admission & agent `exec`, stops running agent `exec` jobs and live processes leaf → root across `<id>` and all `ParentRef` descendants (excluding hired peers and drag-nested sessions), releases all temporary fences, and returns HTTP `200` `StopTreeResponse` JSON. |

Response JSON for `tree: true` on HTTP `200` (embeds `State` at top level for T0 compatibility):

```go
type StopTreeFailure struct {
    ID    string `json:"id"`
    Stage string `json:"stage"` // e.g. "exec" | "process"
    Error string `json:"error"`
}

type StopTreeResult struct {
    Stopped []string          `json:"stopped,omitempty"`
    Skipped []string          `json:"skipped,omitempty"`
    Failed  []StopTreeFailure `json:"failed,omitempty"`
}

type stopTreeResponse struct {
    State
    TreeStopped bool         `json:"tree_stopped,omitempty"`
    Stopped []string          `json:"stopped,omitempty"`
    Skipped []string          `json:"skipped,omitempty"`
    Failed  []StopTreeFailure `json:"failed,omitempty"`
}
```

- `tree_stopped`: always `true` on successful HTTP handling of `tree: true`, including safe-only and partial-failure responses; omitted for legacy requests. It acknowledges the tree handler, while `failed` still reports incomplete node stops.
- `stopped`: conversation IDs whose live process (or subtree agent `exec` when process was already absent) was stopped during the cascade, ordered leaf → root.
- `skipped`: `ParentRef` descendant conversation IDs already without a live process and without running agent `exec`.
- `failed`: per-node failure entries when an `exec` stop or `stopProcess` fails (e.g., wedged holder). Cascade continues best-effort across remaining independent nodes, rolls back/releases all temporary fences before returning, and never silently masks failures.

### 2. Backend Meta, State, and Rail Row Projection

```go
// AgentSessionMeta (internal/wsdashboard/agent_sessions.go) — additive:
SafeStop    bool // unchanged: self-only safeStopSelfLocked()
HasLiveTree bool // true iff any ParentRef descendant has live proc, subtree has pending spawn reservation, or subtree has live agent exec

// State (internal/wsagent/runner_state.go) — additive:
SafeStop    bool `json:"safe_stop,omitempty"`     // unchanged: self-only
HasLiveTree bool `json:"has_live_tree,omitempty"` // additive T0
```

Rail row projection (`internal/wsdashboard/pageview_rail_row.go`):
- Preserve self-safe calculation (`SafeStop` / `SelfSafe`).
- Compute `TreeStop` (true when `meta.HasLiveTree` or `SubtreeExecJobs > 0` or any live `ParentRef` descendant is present in memory — zero extra disk I/O).
- Rail button `.drstop` is 1-click safe (`RailSafeStop`) ONLY when `SelfSafe && !TreeStop` (and `HasProcess`, no `runningNativeAgents`, not `Working`, no `permission`/`Approval`, no `BackgroundTasks`).

### 3. Rail Button `.drstop` & Context Menu DOM/JS Contract

Server-rendered `.drstop` in `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl` (only when `and .Hosted .Live .HasProcess`):

| Condition | Class | `data-safe` | `data-tree` | Icon | `title` / `aria-label` key | Interaction & POST body |
|---|---|---|---|---|---|---|
| `RailSafeStop` (`SelfSafe && !TreeStop`) | `d-stop-safe` | `"1"` | `"0"` | `#i-moon` | `rail.stop.safe` | 1-click → `POST /agents/<id>/stop {"safe_only":true,"tree":true}` |
| `TreeStop` (live `ParentRef` child / pending spawn / subtree agent `exec`, whether self-safe or self-busy) | `d-stop-unsafe` | `"0"` | `"1"` | `#i-stop` | `rail.stop.tree` | 1.5s radial hold (`WsHoldConfirm`) → `POST /agents/<id>/stop {"tree":true}` |
| `!SelfSafe && !TreeStop` (self-busy, native subagents, approval, bgTasks; no live daemon tree) | `d-stop-unsafe` | `"0"` | `"0"` | `#i-stop` | `rail.stop.unsafe` | 1.5s radial hold (`WsHoldConfirm`) → `POST /agents/<id>/stop {"tree":true}` |

- On `409` from a 1-click rail moon request (`{safe_only: true, tree: true}`): record `rid` in a rail-scoped hold-override set (`railStopNeedsHold`), flip `.drstop` in-place to `d-stop-unsafe` / `#i-stop` / `data-safe="0"` with hold hint toast, and do NOT add `rid` to the context menu's self-safe hold set (`stopNeedsHold`).
- On HTTP `200` from a non-safe-only `{tree: true}` request without `tree_stopped === true`: show a clear localized warning/reload toast (`js.rail.stop.tree.unsupported` or equivalent), and do not report a completed cascade.
- On HTTP `200` from `{tree: true}` with non-empty `failed`: surface a clear non-blocking error/warning toast naming the failure count/summary so partial failures are never hidden.
- Right-click context menu (`dashboard-lead-menu.js`):
  - Uses `js.lead.stop` ("Stop this process only" / "이 프로세스만 끄기") and `js.lead.stop.note` clarifying that only this session's process stops while subagents/exec continue.
  - `canClickStop = st.safe_stop && !stopNeedsHold.has(rid)`.
  - 1-click posts `{"safe_only": true}`; 1.5s bar hold posts `{}`.

### 4. `wsi18n` 11-Locale Updates

Update all 11 shipped tables under `agents-plugin-tool/internal/wsi18n/tables/{en,ko,ru,it,fr,pt-BR,zh-Hans,de,es,ja,zh-Hant}.json`:
- `rail.stop.safe`: remove the obsolete "(active subagents keep running and wake it on completion)" wording; describe 1-click sleep for an idle session with no active subagents/tasks.
- `rail.stop.tree` (new): instruct 1.5s hold to stop this session and all live subagents/running tasks in its tree (reversible; sessions remain resumable).
- `js.lead.stop` & `js.lead.stop.note`: explicitly label single-process-only stop ("Stop this process only" / "이 프로세스만 끄기") and note that only this process ends while subagents continue.
- `js.rail.stop.tree.partial` (new, or equivalent key): concise message for partial-failure toast when `failed.length > 0`.
- `js.rail.stop.tree.unsupported` (new, or equivalent key): warn that this server did not acknowledge tree stop, only the selected process may have stopped, and reloading/updating is needed before retrying.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- **Required manuals** (read before editing matching paths):
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md` — `HasLiveTree` / `TreeStop` projection on the rail hot path MUST use in-memory runner/snapshot state with zero per-row disk/SQLite scans.
  - `ai-docs/manuals/testing.md` — all new/modified Go tests MUST follow unified wait criteria (`wstestutil.Wait*`; no raw `time.Sleep`/`time.After`/unbounded timeouts) and Windows/CI static guards.
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/frontend-authoring.md` — no fixed `waitForTimeout` sleeps or per-test timeout literals in JS/Playwright tests.
  - `ai-docs/manuals/live-ui-workflow.md` — because this change edits Go templates, `wsi18n` tables, and Go view structs, full verification requires a Go rebuild (not live-source asset swap alone).
- **Explicit non-goals / untouched surfaces:**
  - Do NOT alter `descendsFrom` (`children.go`) or `CloseConversation` recursive-close boundary (`rail_close_test.go`).
  - Do NOT alter global header `#railsleep` ("Sleep idle sessions") or `POST /agents/sleep-idle`.
  - Do NOT alter `SafeStop` / `safe_stop` self-only semantics (preserve `safe_stop_test.go` parent self-safe invariant for single-process stop).
  - Do NOT change the `1500ms` canonical hold duration in `hold-confirm.js`.

## Prior Art

- `agents-plugin-tool/internal/wsagent/exec_lifecycle.go` (`DescendantIDs`, `Subtree`) — `ParentRef` (`ParentConversation` + `ParentLead`) traversal across all harnesses.
- `agents-plugin-tool/internal/wsagent/runner_operations.go` (`closeCascadeTracked`, `fenceExec`, `stopExec`, `rollbackExec`) — exec fencing and deepest-first cascade pattern (adapted here with mandatory fence release on exit for resumability).
- `agents-plugin-tool/internal/wsagent/agent_admission.go` (`reserveParentSlot`, `pendingSpawns`) — spawn-admission concurrency guard.
- `agents-plugin-tool/internal/wsdashboard/assets/hold-confirm.js` (`WsHoldConfirm.delegate`) & `dashboard-rail-interactions.js` — existing 1500ms radial hold binding on `.drstop`.

Verified code evidence (2026-12-20):
- AgentSessionMeta is declared in agents-plugin-tool/internal/wsdashboard/agent_sessions.go#L229-L268; agents-plugin-tool/internal/wsagent/agent_sessions.go does not exist. The original compatibility decision's wsagent path was a stale locator, corrected here without a change in ownership.
- Current self-safety includes boardRoute, holder-backed process, closed, holding, approvals, turn, bgTasks, compaction, loopBusy and native-agent checks (agents-plugin-tool/internal/wsagent/runner_conv.go#L835-L851). SelfSafe, TreeStop and RailSafeStop are planned projection names; current RailRow has SafeStop (pageview_rail_row.go#L121-L125).
- Current stop decoding accepts only SafeOnly in its request struct and calls r.stop (agents-plugin-tool/internal/wsagent/http.go#L388-L397). StopTree, HasLiveTree and hasLiveTreeLocked are planned additions; bounded symbol search in internal/wsagent and pageview_rail_row.go finds no declarations.
- DescendantIDs includes retained historical closed/cold IDs and returns deterministic BFS order, not leaf-first stop order (agents-plugin-tool/internal/wsagent/exec_lifecycle.go#L420-L458). descendsFrom retains its harness restriction (children.go#L971-L976).
- reserveParentSlot waits on expiring and records pendingSpawns; it has no temporary StopTree admission gate today (agents-plugin-tool/internal/wsagent/agent_admission.go#L288-L320). New reversible coordination must cover reservations already in flight.
- fenceExec also fences web research; rollbackExec releases only fences acquired by that operation and preserves committed deletion fences (agents-plugin-tool/internal/wsagent/exec_lifecycle.go#L664-L715). This is the existing ownership constraint on releasing temporary fences.
- Hire attachment is display layout only (agents-plugin-tool/internal/wsdashboard/session_hire.go#L151-L156,L465); it does not supply ParentRef ancestry.
- Eleven locale tables exist under agents-plugin-tool/internal/wsi18n/tables/: en, ko, ru, it, fr, pt-BR, zh-Hans, de, es, ja, zh-Hant. The earlier seven-locale count was an exploration miscount, corrected by the lead digest for (6163); all eleven tables receive the new/updated keys.
- The three named relations resolve to done, done, and ready respectively: 261203-feat-rail-child-sleep-and-lead-parking-timeout-15m; 261216-feat-interrupt-button-hold-guard-and-reject-feedback; 261214-refactor-dashboard-rail-snapshot-cache-and-spawn-tree. The ready snapshot ticket has no Result; it is context, with no hard landing prerequisite identified here.

## Prior Decisions

- 261203-feat-rail-child-sleep-and-lead-parking-timeout-15m (2026-12-03, commit): "Manual safe_only admission, State, and SessionMeta share self-only safety because daemon children and hosted exec holders survive process sleep; retain native harness and background-work guards." — bearing: constrains
- 30f2b221da69 (2026-11-24, commit): "T0 transparent compatibility: added optional omitempty JSON field State.SafeStop and in-memory AgentSessionMeta/RailRow HasProcess+SafeStop fields with zero extra disk I/O." — bearing: constrains
- 261216-feat-user-message-ephemeral-pre-router (2026-12-17, commit): "Page input owns the Lead write lock. A nonblocking loop admission avoids waiting behind loop work that needs that lock." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names wsagent/http.go, runner_state.go, execjob origin-aware fence/stop and notice integration, wsdashboard/pageview_rail_row.go, assets and wsi18n tables under agents-plugin-tool/internal/ |
| scope.surface | cross-module | Runner.StopTree; execjob origin-aware admission, completion and retirement integration; HTTP stop; wsagent State and wsdashboard AgentSessionMeta/RailRow projection |
| scope.new_public_symbol | yes | Planned Runner.StopTree and StopTreeResult |
| scope.new_type_contract | yes | Planned StopTreeFailure, StopTreeResult, stopTreeResponse, optional tree and has_live_tree fields |
| scope.test_surface | existing | wsagent/safe_stop_test.go, rail_close_test.go; wsdashboard/rail_safe_stop_test.go and testdata/hold-confirm.test.cjs, rail-four-state.browser.cjs, rail-session-row.browser.cjs exist |
| complexity.reuse_points | confirmed | exec_lifecycle.go DescendantIDs/Subtree, fenceExec/stopExec/rollbackExec; assets/hold-confirm.js WsHoldConfirm; dashboard-rail-interactions.js delegate |
| complexity.side_effect_risk | high | Stops processes and agent exec jobs across descendants while coordinating spawn and wake admission |
| risk.correctness | high | Concurrent spawn reservations, fence ownership and partial failure must preserve resumability and subtree boundaries |
| risk.fit | moderate | Existing runner cascade and hold helpers fit; tree safety must remain separate from self safety |
| risk.test | high | Requires race, post-stop wake, failure injection and browser gesture/state reconciliation coverage |
| risk.security_or_contract | high | Recursive termination must exclude independent peers and user exec jobs and preserve legacy stop semantics |

## Phases

### Phase 1: Recursive Tree-Stop Backend, Rail Hold-to-Stop UI, Context-Menu Preservation, and Tests

1. **Backend (`internal/wsagent/`, `internal/execjob/`):**
   - Add an explicit `ParentRef` subtree collector (traversing `ParentConversation` and `ParentLead` edges regardless of harness, excluding layout-only hired peers and drag-nested sessions) producing deepest-first order, plus `hasLiveTreeLocked(root)` checking live descendant processes (running or idle), subtree `pendingSpawns`, and live subtree agent-origin `exec` jobs.
   - Expose additive `HasLiveTree` on `AgentSessionMeta` and `has_live_tree,omitempty` on `State` while keeping `SafeStop` / `safe_stop` self-only.
   - Implement `Runner.StopTree(id string, safeOnly bool) (State, StopTreeResult, error)`:
     - When `safeOnly == true`: atomically verify `safeStopSelfLocked() && !hasLiveTreeLocked(id)` under lock, returning `requestError{status: 409, msg: "session no longer safe to stop"}` on violation; otherwise stop the single process and return `{stopped: [id]}`.
     - When `safeOnly == false`: fence subtree spawn admission and agent `exec` jobs, stop running agent-origin `exec` jobs and live processes deepest-first (leaf → root) via `stopProcess`, record already-stopped descendants in `skipped` and per-node failures in `failed` while continuing best-effort, and ALWAYS release all temporary fences before returning so stopped sessions stay resumable.
   - Document and enforce (6167)-(6169)'s admission boundary, owned-fence cleanup and locking protocol. Account for previously admitted spawn/exec work and concurrent publication; coordinate safe-only checking through process stop with the same admission boundary. Do not wait under locks needed by completion, publication or wake callbacks. Preserve concurrent and permanent-close fence ownership.
   - Adapt origin-aware exec fence/stop integration under `internal/execjob/` per (6170), preserving CloseConversation's existing all-origin behavior. Coordinate completion admission and pending retry settlement per (6171) while keeping already-admitted mail intact. Await exec binding before lifecycle serialization, settle reservations outside callback-required locks, recollect published descendants, then retire deepest-first per (6173).
   - Observe loop-owned process retirement/error evidence per (6172), including existing retirement early-return paths and holder failures, before adding a node to `stopped`; report unretired nodes in `failed` without changing unrelated `stopProcess` consumers.
   - Extend `POST /agents/<id>/stop` (`wsagent/http.go`) to accept additive `tree?: bool` and emit `stopTreeResponse` (top-level `State` + `tree_stopped: true` + `stopped`/`skipped`/`failed`) when `tree == true`, preserving exact legacy behavior when `tree` is omitted/`false`.

2. **Frontend & Dashboard (`internal/wsdashboard/`, `internal/wsi18n/`):**
   - Project `TreeStop` and `RailSafeStop` on `RailRow` (`pageview_rail_row.go`) using in-memory `AgentSessionMeta.HasLiveTree` / subtree exec state (no disk I/O).
   - Update `dashboard.tmpl` `.drstop` markup (`data-safe`, `data-tree`, icon `#i-moon` vs `#i-stop`, `rail.stop.safe` / `rail.stop.tree` / `rail.stop.unsafe` titles/aria-labels).
   - Update `dashboard-rail.js`, `dashboard-rail-interactions.js`, and `dashboard-rail-popover-actions.js` so:
     - 1-click `.drstop` sends `{safe_only: true, tree: true}`; 1.5s radial hold sends `{tree: true}`.
     - `409` on rail 1-click updates rail-only `railStopNeedsHold` (flipping `.drstop` in-place to hold-to-stop) without affecting context-menu `stopNeedsHold`.
     - Non-empty `failed` from a `tree: true` stop shows a clear partial-failure toast; an HTTP 200 response to a non-safe-only tree request without `tree_stopped === true` shows the warning/reload toast instead of claiming a completed cascade.
   - Keep `dashboard-lead-menu.js` on single-process stop (`{safe_only: true}` on 1-click when `st.safe_stop`, `{}` on 1.5s bar hold) with updated single-process-only label/note.
   - Add `@media (prefers-reduced-motion: reduce)` radial hold styling for `.drstop` in `dashboard-rail.css`.
   - Update all 11 `wsi18n` locale files (`en`, `ko`, `ru`, `it`, `fr`, `pt-BR`, `zh-Hans`, `de`, `es`, `ja`, `zh-Hant`).

3. **Verification:**
   - Go unit & `-race` tests in `internal/wsagent/` and `internal/execjob/` covering:
     - `StopTree` leaf → root order across multi-level `ParentConversation` and `ParentLead` trees (non-Pi harnesses included).
     - Exclusion of layout-only hired peers and drag-nested sessions from both `HasLiveTree` and `StopTree`.
     - Idle-but-live descendant triggers `HasLiveTree == true` and is stopped by `StopTree`; already-asleep descendant is reported in `skipped`.
     - Running agent-origin `exec` jobs in subtree are fenced and stopped (preventing parent re-wake), while standalone user-origin worktree `exec` jobs are untouched.
     - **Post-stop resumability:** after `StopTree` (both clean and partial-failure), temporary `exec` and spawn fences are released, conversation & queued mail remain intact, and sending a new message/mail wakes the session with working `exec` and child spawn.
     - `409` race defense: `{safe_only: true, tree: true}` returns `409` when a live child, pending spawn reservation, or live subtree agent `exec` appears, while `{safe_only: true}` (without `tree`) still succeeds on a self-safe parent with active children (preserving T0 and `261203` single-process contract).
     - Tree responses include `tree_stopped: true` for safe-only success, normal cascade and partial failure; legacy requests omit the marker and all tree-result fields.
     - Partial failure: simulated holder/exec stop failure records `{id, stage, error}` in `failed`, releases fences, and stops unaffected nodes.
     - Deterministic admission races: reserve a child slot or admit an exec before fencing, publish while subtree collection is paused, and attempt admission between safe-only checking and process stop. Prove that admitted work is included/stopped or cannot publish/start beyond the boundary; no surviving accepted child/job may immediately re-wake the stopped tree.
     - Overlapping StopTree/StopTree and StopTree/CloseConversation success and failure: each operation removes only its temporary fences, preserves another operation's active fences and permanent close fences, and leaves no owned temporary fence behind.
     - Explicit locking-protocol review plus deterministic contention and existing cancellation/shutdown/error-path checks: callbacks needing runner, conversation, admission or Lead locks still progress during reservation settlement and process/exec retirement; operations terminate and release owned fences. Use unified waits and causal barriers, not timing sleeps or new public cancellation APIs.
     - Agent-origin jobs are fenced/stopped while a user-origin job sharing the same owner/worktree continues; CloseConversation's existing all-origin semantics remain covered.
     - Natural exec completion and deferred pending-notice retry around the stop boundary do not re-wake the stopped tree after unfencing; already-admitted inbox mail remains intact. Use deterministic barriers around completion admission and retry settlement.
     - A process Close error, retained retiring holder or summary-related early return cannot be reported as stopped until reliable retirement evidence exists; a remaining live holder is reported in `failed` and independent nodes continue.
     - Exec binding delayed before lifecycle serialization and spawn publication delayed during reservation settlement both make progress without runner/conversation lock inversion; recollection includes newly published descendants before deepest-first stop.
     - Child-row `StopTree` stops only that child's subtree, leaving ancestors and siblings running.
     - Unchanged `descendsFrom` / `CloseConversation` tests (`rail_close_test.go`) continue to pass.
   - Go dashboard & i18n tests in `internal/wsdashboard/` and `internal/wsi18n/`:
     - `rail_safe_stop_test.go` / new tests asserting all 3 `.drstop` states (safe moon, self-unsafe single hold, live-tree hold for live idle child and live subtree agent exec, plus hired-peer exclusion).
     - All 11 locale tables contain the new/updated keys with parity tests passing.
   - JS / Playwright browser tests (`hold-confirm.test.cjs`, `rail-four-state.browser.cjs`, `rail-session-row.browser.cjs`, or dedicated rail tree-stop browser test):
     - Safe row 1-click posts `{safe_only: true, tree: true}`; tree-active row requires 1.5s radial hold and posts `{tree: true}`.
     - `409` on rail 1-click flips `.drstop` to hold without disabling 1-click single-process stop in the right-click context menu.
     - Right-click context menu shows "Stop this process only" and posts `{safe_only: true}` (1-click when self-safe) or `{}` (1.5s bar hold when self-busy).
     - Partial-failure response (`failed.length > 0`) displays the failure toast.
     - New-client/old-server response: a non-safe-only tree-stop HTTP 200 response lacking `tree_stopped` shows the localized warning/reload toast and never claims a completed cascade.
     - `@media (prefers-reduced-motion: reduce)` radial hold behaves cleanly.

### Result (d88d3ff746) - 2026-12-20

- The session rail now uses one-click sleep only for a self-safe session without live tree work. A 1.5-second hold requests a reversible stop of the selected ParentRef subtree. The context menu keeps single-process stop, including for a self-safe parent with active children. All eleven locales explain the scope and warn on partial failures or an older server's missing acknowledgement.
- StopTree fences new work, settles admitted starts and notices, recollects published children, and retires jobs and processes deepest first. Only agent-origin jobs participate. Operation-owned holds release on success, error and shutdown. Process retirement failures remain visible. Fresh input can wake a stopped session with its retained mail.
- The memory-only rail projection preserves self-only SafeStop. Legacy HTTP requests, recursive close ancestry, idle sleep and the canonical hold duration are unchanged. Compatibility stays T0. The two older browser fixtures now seed the holder cutover floor and use current harness choices.
- Review repairs tied fresh-message accounting to the inbox drain, protected retained jobs of unknown origin after hosted-store startup failure and distinguished newly deferred scheduled prompts from old consent refusals. Unknown jobs block a safe click or surface as per-owner exec failures during a cascade. An incomplete holder scan refuses the operation before retirement.
- Verified the daemon rebuild, asset generation and consistency, Go vet and static guards. All 365 dashboard rail cases, eleven-language parity checks and three Chromium scenarios passed. The final screenshot confirmed the Korean single-process note fits. The frontend verification command passed with 7,148 tests and three unrelated composer browser skips. The execjob race suite passed 1,079 cases with five tool/pipeline skips. After the scheduled-prompt fix, 123 focused runner race cases passed with no skips or warnings.
- The race suite exposed an intermittent 409 in the safe-only success fixture. A descendant completion report could wake the lead between an idle check and the stop request. Those success fixtures now start a settled lead and independent peer without descendants. The affected case passed ten race-enabled repetitions. Separate tests retain coverage of sleeping descendants and user-origin jobs.
- The final full wsagent race suite passed 8,234 cases with six opt-in or helper skips, 33 expected compaction diagnostics and zero tool or race warnings. The wait and Windows guards, Go vet and `git diff --check` passed again after the fixture change.
- Full review covered the implementation and repair commits through `d88d3ff746`. The lead deferred a rare recurring-schedule case. Canceling a scheduled prompt admitted during one tree stop can leave its schedule ID marked fresh. A later stop with that schedule refused and operator input delivered could trigger an extra wake. Mid-turn durable steering can also leave a marker resident until the conversation is evicted.
