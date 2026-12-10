---
title: "유저 커맨드 다단계 steps · 단계별 exec.locked · 단일 wsholder 파이프라인 러너"
related:
  261208-feat-ws-exec-locked-wave2b-remote-hold-sync-probe-and-prune: "prerequisite for the `mode`/`sync_mode` step lock options only (Wave 2b Phase 1 `mode: hold`, Phase 2 `sync_mode`); every other step lock option exists on develop today"
dropped: 2026-12-10
---

# User Commands: Multi-Step `steps` with Per-Step `exec.locked` and a Single `wsholder` Pipeline Runner

## Background

A user command (reusable `session.register_user_command` / dashboard CRUD, or a one-shot `session.call_user` `command`) is a single shell `line` run once via `exec.shell` with `Origin = OriginUser`. The motivating workflow is a **locked heavy step followed by an unlocked local step**, e.g. "build the daemon under the machine lock, then reload the local dev daemon" or "run remote tests on a lock profile, then summarize the fetched report locally". Today the user must either run the whole chain unlocked (violating the machine-lock policy) or ask an agent to sequence it.

Verified constraints on develop (exploration report, `id:pulserewirecollagesatin`):

- User commands run through `composerRun` → `svc.Launch(..., Window: ComposerWindow)` with `ComposerWindow = 10 * time.Second` (`internal/wsdashboard/composer_exec.go:39, 774-803`); `cmd/ws-mcp/composer_exec.go:42-94` builds a single `execjob.ShellLaunch` with `UserApproved = true`, `Origin = execjob.OriginUser`, and `OnConvert` → `PassiveHand`. A job finishing within 10s hands a passive receipt without waking the lead (`internal/wsagent/composer_exec.go:118-135`); a job converted after 10s wakes the session on completion via `Hosted.deliver` → `Sessions.Notify` (`internal/execjob/hosted_notice.go:11-40`, `cmd/ws-mcp/exec_hosted.go:171-180`).
- `composerSub` / `ComposerJob` model exactly one `ExecID` per submission (`internal/wsdashboard/composer_exec.go:91-95, 290`).
- `ws/exec.locked` launches go through `Hosted.Launch` → `prepareLock` → `lockedArgv`, wrapping the payload as `<ws-mcp> lock --domain ... [--lane ...] [--profile ...] [--job-breakaway] -- <payload>` under a `wsholder` holder (`internal/execjob/hosted_lock.go:56-191`).
- `ws/do` runs a single-threaded Goja VM with no event loop or timers (`internal/wsdo/run.go:147-149`), a 110s soft / 120s hard deadline (`internal/wsdo/types.go:44-51`), and `ws.exec_locked` inside it converts to async after `HostedWindow = 30s` (`internal/execjob/hosted_types.go:284`, `internal/mcp/server_exec_hosted.go:209-217`), so a script cannot wait for a >30s locked build and then run a follow-up step.

## Decisions

- **`(2944)=ok` — Single `wsholder` pipeline runner; T0 additive persistence:**
  - A **single `wsholder` pipeline runner** (an internal `ws-mcp` pipeline runner subcommand launched as **one `Hosted` holder job**) executes `steps` sequentially:
    - acquires `wslock` with `priority: "user"` for `locked` steps and **releases it immediately when that step completes**, before running any following unlocked step;
    - survives daemon reload (it lives in the holder, not in daemon memory);
    - exposes a **single `ExecID`** and one **combined output stream with step markers**;
    - preserves the existing user-command wake semantics: finished within the 10s `ComposerWindow` → sync / passive receipt (no lead wake); longer → async conversion with one completion wake for the whole pipeline (no intermediate per-step wakes);
    - **fails fast**: a step that exits non-zero (including lock timeout `124`) short-circuits the remaining steps, and the result reports the failed step index and exit code.
  - **Rejected — `ws/do` JS script execution inside user commands:** Goja `ws/do` is synchronous and single-threaded without async job-completion waiting, lacks `wsholder` reload/crash survival, and expands the user-command privilege/audit surface unnecessarily (a script can call any allowed tool and build command strings at runtime, so the 1s hold no longer approves an inspectable command).
  - **Rejected — Go-side multi-job coordinator in `composerExec`:** chaining separate `Hosted` jobs in daemon memory breaks on daemon reload and splits `ExecID`/receipts across steps.
  - **T0 additive persistence:** `user-commands.db` keeps `PRAGMA user_version = 2`, using `ensureV2Extensions` to add a nullable `steps_json` column; `alert-history.db` keeps `schemaVersion = 1` with an additive `steps` field inside `cmd_json`. Existing single-line callers and older binaries ignore the unknown fields cleanly (T0). See **Compatibility** below for the source-backed verdict.

- **`(2945)=a` — API & UI surface scope:**
  - Extend **both** `session.register_user_command` (plus the dashboard user-command CRUD HTTP routes) **and** the `session.call_user` one-shot `command` with an additive `steps` array, while retaining the backward-compatible single `command` (register) / `line` (call_user) form:

    ```ts
    steps?: Array<{
      line: string;
      cwd?: string;
      label?: string;
      locked?: boolean | LockOpts;
    }>;

    // Aligned with ws/exec.locked incl. Wave 2b; priority is fixed to "user" and not settable.
    type LockOpts = {
      lane?: string;              // default "default"
      exclusive?: boolean;
      profile?: string;           // global SSH lock profile; omit for local
      mode?: "run" | "hold";      // Wave 2b
      sync_dirs?: string[];
      sync_mode?: "incremental" | "ephemeral"; // Wave 2b
      fetch_paths?: string[];
      timeout_sec?: number;
      eta?: string;
      job_breakaway?: boolean;
    };
    ```

  - `locked: true` = default user-priority local lock (`lane: "default"`, no profile). `locked: { ... }` exposes the `exec.locked` options above with `priority` fixed to `"user"`. `locked` absent or `false` = the step runs unlocked.
  - Dashboard UI for multi-step commands ships in the **composer popover**, the **command editor**, and the **`call_user` alert card**.

- **`(2946)=b` — Landing posture:** Land in `todo/` as a structured design ticket. Related to `261208-feat-ws-exec-locked-wave2b-remote-hold-sync-probe-and-prune` (in `ready/`): its `mode` (Phase 1) and `sync_mode` (Phase 2) arguments are the only step lock options that do not exist on develop yet; see `## Constraints` → Ordering.

- **`(2947)=a` — Row-click behavior:** Clicking a multi-step command row in the composer popover opens a **read-only step preview** (step list, `locked`/`cwd` badges, pipeline note). Permanent edits stay exclusively in the `⋯` menu. There is **no** per-step Instance Mode one-off line editing for multi-step commands (single-line rows keep today's Instance Mode).

- **`(2948)=ok` + owner UI directive — approved visual reference:**
  - Approved mockup: `ai-docs/assets/mockups/261208/user-command-locked-steps/index.html` (with `app.js`, `styles.css`), locked at commit `f35894b18db33fd712975fed5308ff0349e91c6d` (v1 visual design).
  - **Unified row action buttons:** NO duplicate bottom hold-run / ask-agent action bar inside Tab 1's expanded step preview; hold-to-run (`▶`, 1s) and ask-agent (`↗`, 1s) remain exclusively in each command row's top-right action buttons. The Tab 1 design note at `index.html:74` ("실행 버튼은 두 겹 … `.d-hold-btn`") predates this directive and is superseded by it and by the Tab 2 note at `index.html:104`.
  - Tab 2 `exec.locked` tray uses `<select>` dropdowns for Wave 2b `mode` (`run` | `hold`) and `sync_mode` (`incremental` | `ephemeral`), with an empty "(기본)" option meaning the default.
  - UI contract carried by the mockup (literal):
    - **Tab 1 (list + step preview):** single-line rows render pixel-identical to today (no chips). A `steps` row adds at most two summary chips: `⛓ N단계` (agent-tone purple) and the lock-flow chip `🔒→🔓` (🔒 amber, local grey), plus a remote-profile chip when any step has `locked.profile`. The preview is a read-only rail (numbered circles + vertical connector; amber circle = locked step) with per-step label, `locked · <profile|lane>` chip, `cwd`, `line`, and the pipeline note "파이프라인 1개(ExecID 1개)로 순서대로 실행 · 데몬이 재로드돼도 유지 · 단계가 `exit≠0` 또는 `timeout 124`이면 즉시 중단".
    - **Tab 2 (permanent edit drawer, `⋯`):** a single-line drawer only adds one small link `＋ 단계 추가 · 잠금/다단계` under the line editor; activating it promotes `line → steps[0]` with no data loss. In multi-step mode the top-level `cwd`/`line` fields move into step cards and `id` shows as a read-only mono field. Each step card: label input, `🔒 locked` toggle chip (amber accent bar + collapsible `exec.locked` tray; collapsed summary shows only non-default values), `cwd`, `line` code editor, and 24px ↑/↓/delete icons in the card header (delete disabled with one step; with one unlocked step a `단일 라인으로` link reverts to single-line). Tray fields: `lane`, `profile` (empty = local), `timeout_sec`, `mode` select, `sync_mode` select, `sync_dirs`/`fetch_paths` tag inputs, `exclusive`/`job_breakaway` switches, `eta`.
    - **Tab 3 (`call_user` alert + run state):** the same step rail with state colors: pending (grey), running (blue + spinner), success (green ✓), failed (red ✕), skipped (dimmed ⊘). A locked step shows `대기 ▸ 실행` (queue wait vs run time on one line). A failure is stated once per place: the step line says `exit 124`, the status pill says `Step 1 실패 … Step 2 건너뜀`, the error line says only the cause. The composer receipt chip (`.xchip`) shows `<current>/<total>` steps + 🔒/🔓 + elapsed, with progress dots on the right and a fail-colored ring on failure.

- **Compatibility (T0 transparent, per `(2944)`; source lines from the develop exploration report, to be re-verified by fact population at `ready/` promotion):**
  - **MCP `session.register_user_command`:** `command` is currently required (`internal/mcp/toolsot/13_session.d.ts:119`, `internal/mcp/tools_generated.go:1174`). Adding optional `steps` is T0 for old callers on new servers. A new caller sending `steps` without `command` to an old server fails precheck — the standard capability-gating case in `ai-docs/manuals/release-compatibility.md:76-79`, not a data hazard.
  - **MCP `session.call_user`:** the one-shot `command: { label, line, cwd?, description? }` (`internal/mcp/toolsot/13_session.d.ts:9-26`) gains optional `steps`; same precheck note.
  - **`user-commands.db`:** writer/reader is `internal/wsusercmd/store.go`. `storeSchemaVersion = 2` (`store.go:28`) stays; `OpenStore` refuses `user_version > 2` with `ErrStoreNewer` (`store.go:151-153`), so a bump would be T3 and is not done. `steps_json` is added idempotently in `ensureV2Extensions` (`store.go:154-242`, the existing additive `ALTER TABLE ... ADD COLUMN` precedent). An older binary's `load` selects explicit columns (`store.go:300`) and its `putRoot` upserts explicit columns (`store.go:331-334`), so it neither reads nor clears `steps_json`; reopening with the new binary sees the column intact.
  - **`alert-history.db`:** writer/reader is `internal/wsalerthistory/`. `schemaVersion = 1` (`store.go:33`) stays; `steps` is an `omitempty` field of `wsalerthistory.Command` serialized inside `cmd_json` (`command.go:18-30, 136-142`). An older binary's `json.Unmarshal` (`store.go:163`) ignores the unknown key and updates only the `cmd_status`/`cmd_exec_id`/... columns (`command.go:247`).
  - **Dashboard HTTP routes:** `decodeUserCommandJSON` uses `DisallowUnknownFields` (`internal/wsdashboard/composer_usercmd.go:193`); page and daemon ship in one binary (`ai-docs/manuals/release-compatibility.md:133`), so new request fields are same-version only. New `omitempty` response fields are T0.
  - What an older binary shows and runs for a row whose only body is `steps`, and the old-binary re-save case for `cmd_json` (`command.go:129` re-serialization on restart recovery), are open in `(2950)`.

## Constraints

- **Required manuals** (rows from `AGENTS.md` `### Implementation Conventions` matching the expected edit paths):
  - Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/) — tool docs, UI strings, and receipts must carry no devenv-specific hostnames or paths (the mockup's `w5090` profile is illustrative only).
  - Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/) — edit `internal/mcp/toolsot/13_session.d.ts`, regenerate with `go generate ./internal/mcp`.
  - Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/) — the T0 verdict above is re-verified against source at promotion and recorded in the Result.
  - Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/) — `Registry` stays RAM-first (`internal/wsusercmd/registry.go:131-134, 162-203`); step progress for the UI must not add per-poll file opens beyond the existing composer settle path.
  - Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/) — runner and pipeline tests use event-driven synchronization and bounded waits, no `time.Sleep` timer debt.
  - Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
  - Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go) — the `call_user` card lives in `frontend/src/lib/user-alert-address.ts`.
  - Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
  - Conditional, only if `agents-plugin-wsflow/` tool docs or skills are touched: Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/); Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/, agents-plugin-wsflow/skills/, agents-plugin-tool/internal/wsdoc/conventions/).
- **Ordering with Wave 2b:** `mode` and `sync_mode` in `LockOpts` are passed through to the lock launch and need `261208-feat-ws-exec-locked-wave2b-remote-hold-sync-probe-and-prune` Phase 1 (`mode: "hold"`) and Phase 2 (`sync_mode`) to have landed. All other `LockOpts` fields (`lane`, `exclusive`, `profile`, `sync_dirs`, `fetch_paths`, `timeout_sec`, `eta`, `job_breakaway`) exist in `ws/exec.locked` on develop (`internal/mcp/toolsot/02_execution.d.ts:150-180`). Wave 2b's hold argument rules apply unchanged to a step: `mode: "hold"` rejects `sync_dirs`, `fetch_paths`, `sync_mode`, and `job_breakaway`.
- **Safety invariants:**
  - `priority` on a step lock is always `"user"`; the API does not accept a caller-supplied `priority`.
  - A locked step's lock is released before the next step starts; an unlocked step never runs while the pipeline holds a lock.
  - Stop (`StopByUser`) on the pipeline's `ExecID` terminates the active step (including a step waiting in the lock queue) and prevents every later step from starting.
  - Each step's `line` and `cwd` pass the same validation as today's single `line`/`cwd` (`wsusercmd.ValidateLine`, `ValidateCwdSyntax`, and `ValidateWorktreeCwd` at registration, `internal/wsusercmd/cwd.go:16-95`); ownership and lead gating of `register_user_command` / `call_user` are unchanged (`internal/mcp/user_commands.go:82-92`, `internal/mcp/session_call_user.go:43-81`).
  - The 1s hold approves exactly what the preview shows: every step's `line`, `cwd`, and lock options are statically visible before running.
- **Out of scope:** `ws/do` scripts in user commands; per-step Instance Mode one-off edits; conditional/branching steps or continue-on-error; caller-settable lock `priority`.

## Prior Art

- `cmd/ws-mcp/composer_exec.go` `composerExec.Launch` — the single-job user-command launch the pipeline job replaces for `steps` commands (single-line commands keep it).
- `internal/execjob/hosted_lock.go` `prepareLock` / `lockedArgv` — the existing `<ws-mcp> lock ... -- <payload>` wrapping and `LockSpec` (incl. `Priority`, `JobBreakaway`) that locked steps align with.
- `internal/execjob/hosted_lock_remote.go` `prepareRemoteLock` — remote profile lock preparation and default `timeout_sec`.
- `internal/wsusercmd/store.go` `ensureV2Extensions` — additive column precedent without a `user_version` bump.
- `internal/wsalerthistory/command.go` `ensureExtensions` / `commandJSON` — additive `cmd_json` precedent.
- `internal/wsdashboard/assets/dashboard-composer-ucmd.js` (`WsHoldConfirm.delegate`, `UCMD_HOLD_MS = 1000`, `ucmdCodeEditor`), `dashboard-composer-ucmd-card.js`, `dashboard-composer-exec.js` (`cexecTrackSubmission`), `frontend/src/lib/user-alert-address.ts:124-163` — current single-line UI surfaces.
- Windows containment notes for the runner: `wsholder` assigns its child to its own Job Object (`internal/wsholder/holder.py:2050-2072`); `wslock` domains use `KILL_ON_JOB_CLOSE` with opt-in `BREAKAWAY_OK` for `job_breakaway` (`internal/wslock/domain_windows.go:736-791`). A step that must leave a long-lived process behind (e.g. a daemon reload) depends on these semantics; Phase 1 acceptance covers it.

## Open Decision Queue

(2952)

(2950) [open] [technical] Fallback `line` for a `steps` command, and mixed-version write handling — keep a derived guard `line` over an empty `line` or a `&&`-joined `line` - an empty `line` shows a blank row and gives an older binary nothing valid to run; a `&&`-joined `line` would let an older binary run locked steps unlocked, breaking the machine-lock policy. Recommendation: when `steps` is set, the writer stores a derived, non-executing guard `line` (prints that the command needs a newer Werkschaft and exits non-zero) in the existing `line` column / `cmd_json.line`; the new binary honors `steps_json` / `cmd_json.steps` only while `line` still equals that derived guard, so an older binary's edit of the row's `line` (which leaves `steps_json` untouched via `putRoot`'s explicit-column upsert, `internal/wsusercmd/store.go:331-334`) wins instead of being silently overridden by stale steps. The same rule covers an older binary re-serializing `cmd_json` without `steps` on restart recovery (`internal/wsalerthistory/command.go:129`): that row degrades to the guard line and never runs steps unlocked.

(2951) [open] [technical] Runner wire contract: machine-parseable step markers and per-step progress for the UI — step-delimiting marker lines in the combined output over a separate per-step status side file - the dashboard already tails the job output for the Exec HUD and composer settle, so markers add no extra file opens (performance manual), and the receipt shows the same facts the agent sees. Recommendation: one marker line per transition (`step start`, `lock queued`, `lock acquired`, `step exit <code>`, `pipeline skipped <from..to>`) carrying step index, total, label, and locked flag, in a fixed prefix format specified in Phase 1; the Tab 3 rail, the `.xchip` receipt, and the final receipt's failed step index/exit code are derived from these markers.

(2952) [open] [technical] Step count bound — cap `steps` at 16 over unbounded - matches the bounded-input style of `wsusercmd` (`MaxPerScope = 32`, per-line limits in `ValidateLine`) and keeps the read-only preview and the 1s-hold approval surface reviewable; each step's `line`/`cwd`/`label` reuse the existing single-command limits.

## Phases

Phase 2 builds on Phase 1's runner; Phase 3 builds on Phase 2's stored and wire shape; Phase 4 builds on Phase 3's UI and needs Wave 2b Phases 1–2 (see `## Constraints` → Ordering).

### Phase 1: `wsholder` Pipeline Runner Subcommand

Behavior: an internal `ws-mcp` pipeline runner subcommand takes a validated step list (line, cwd, label, resolved lock options) and runs it inside one `Hosted` holder job per `(2944)`: per locked step, acquire `wslock` with `priority: "user"` and the step's options, run the step, release; run unlocked steps without a lock; emit step markers per `(2951)`; stop at the first failing step and exit with that step's exit code. `composerExec` launches a `steps` command as this one job with the unchanged 10s `ComposerWindow`, `OriginUser`, `UserApproved`, and `OnConvert` → `PassiveHand` wiring, so wake semantics match single-line commands.

Acceptance:
- `[locked build, unlocked reload]` runs as one job with one `ExecID`; the lock directory shows the holder only during step 1, and no holder while step 2 runs.
- Step 1 exiting non-zero or with lock timeout `124` skips step 2; the job's exit code and final receipt name step 1 and its exit code.
- A pipeline finishing within 10s yields a passive receipt and no lead wake; a pipeline running longer converts once and wakes the lead once at pipeline completion, never at an intermediate step boundary.
- Daemon reload mid-pipeline (during the locked step, and between steps) does not interrupt the pipeline; the reloaded daemon reports the same `ExecID` to completion.
- Stop while a locked step waits in the lock queue, and while a step runs, ends the pipeline and starts no later step.
- Windows: an unlocked step that spawns a detached long-lived process behaves as a single-line user command doing the same does today (Job Object semantics of `wsholder` per Prior Art), and a `job_breakaway: true` locked step behaves as `ws/exec.locked` with `job_breakaway` does.

### Phase 2: API, Validation & Persistence (`register_user_command`, `call_user`, CRUD routes, stores)

Behavior: `session.register_user_command`, the dashboard user-command CRUD routes, and `session.call_user` accept `steps` per `(2945)`; exactly one of the single form (`command`/`line`) or `steps` defines the body; `locked: true` normalizes to the default lock; `priority` is never accepted; per-step validation reuses the single-line validators; Wave 2b hold argument rules apply; the step bound per `(2952)`. Persistence per `(2944)` and the `(2950)` resolution. `/s/<rid>/user-commands/<id>/run` and `/api/alerts/<id>/run` launch `steps` commands through Phase 1.

Targets (to be refined by fact population): `internal/mcp/toolsot/13_session.d.ts` (+ `go generate ./internal/mcp`), `internal/mcp/user_commands.go`, `internal/mcp/session_call_user.go`, `cmd/ws-mcp/usercmd.go`, `internal/wsusercmd/` (`registry.go`, `store.go` `ensureV2Extensions`, `cwd.go`), `internal/wsalerthistory/command.go`, `internal/wsdashboard/composer_usercmd.go`, `internal/wsdashboard/user_alert_command.go`.

Acceptance:
- Existing single-`command` / single-`line` calls and stored rows behave exactly as before (store round-trip, list, run).
- A `steps` command round-trips through MCP, CRUD routes, and both stores, survives daemon restart (`Registry` reload), and runs as one pipeline job.
- `user-commands.db` stays at `user_version = 2`; `steps_json` is added idempotently on open; `alert-history.db` stays at `schemaVersion = 1`.
- A `steps` entry with `priority`, an invalid `cwd`, an over-limit `line`, too many steps, or `mode: "hold"` with `sync_dirs`/`fetch_paths`/`sync_mode`/`job_breakaway` is rejected before anything is stored or run.
- Old-binary simulation per the `(2950)` resolution: an explicit-column load/upsert of a `steps` row leaves `steps_json` intact and never runs a step unlocked.

### Phase 3: Dashboard UI — Composer Popover, Permanent-Edit Drawer, `call_user` Alert Card

Behavior: implement the Tab 1–3 contract in `## Decisions` (`(2947)`, `(2948)`) against the approved mockup: row chips and read-only step preview with no bottom action bar (row-top-right `▶`/`↗` only), the `＋ 단계 추가 · 잠금/다단계` promotion and `단일 라인으로` revert in the `⋯` drawer, step cards with the `exec.locked` tray (all `LockOpts` fields; `mode`/`sync_mode` selects rendered but submitted only once Phase 4 lands), and the `call_user` card step rail with live state from `(2951)` markers and the `.xchip` receipt. New UI strings go through `wsi18n` tables in all locales.

Targets (to be refined by fact population): `internal/wsdashboard/assets/dashboard-composer-ucmd.js`, `dashboard-composer-ucmd-card.js`, `dashboard-composer-exec.js`, related CSS, `frontend/src/lib/user-alert-address.ts`, `internal/wsi18n/tables/*.json`.

Acceptance:
- Single-line rows, drawers, and alert cards are visually unchanged.
- Clicking a `steps` row opens the read-only preview; it offers no line editing and no bottom hold/ask bar; the row's `▶` (1s) runs the whole pipeline and `↗` (1s) asks the agent.
- Promotion `line → steps[0]` and revert to single line lose no data; saving a multi-step command persists `steps` through the CRUD route.
- The alert card shows pending/running/success/failed/skipped per step, `대기 ▸ 실행` for a queued locked step, and the single-statement failure layout.
- Side-by-side comparison of result captures against `ai-docs/assets/mockups/261208/user-command-locked-steps/index.html` Tabs 1–3 (dark theme), honoring the `(2948)` unified-row-actions directive where the mockup's `index.html:74` note differs.

### Phase 4: Wave 2b `mode` / `sync_mode` Step Options

Behavior: `LockOpts.mode` and `LockOpts.sync_mode` pass through to the step lock launch with Wave 2b semantics (`hold`: remote slot, local command, no local slot; `ephemeral`: per-run remote sandbox). The Tab 2 selects submit their values. Starts only after Wave 2b Phase 1 and Phase 2 carry a `### Result`.

Acceptance:
- A `mode: "hold"` step holds one remote slot and no local slot for its duration and releases it before the next step; the next step sees no `WS_LOCK_HOLD_CONTEXT`.
- A `sync_mode: "ephemeral"` step syncs into a fresh per-run workspace and leaves none behind on success.
- Wave 2b's `hold_nesting` guard and hold argument rejections surface as the failing step's error in the pipeline receipt.

## Verification

Builds and tests run on the remote build host per the worker notes (targeted packages with `-run` while iterating, one broader `-race` pass as the final gate); local runs are limited to tiny focused node/Python checks.

- **Unit (Go, `agents-plugin-tool/`):** pipeline runner tests (lock acquire/release ordering per step, fail-fast exit propagation, marker format, stop during lock wait and during a step) with event-driven synchronization; `internal/wsusercmd` store tests for `steps_json` idempotent addition at `user_version = 2`, explicit-column old-binary simulation, and `Registry` round-trip; `internal/wsalerthistory` tests for `cmd_json.steps` round-trip and unknown-key tolerance; `internal/mcp` tests for `register_user_command` / `call_user` `steps` validation and `go generate ./internal/mcp` producing no diff; `internal/wsdashboard` route tests for CRUD and run of `steps` commands.
- **Integration:** composer run of a two-step `[locked, unlocked]` command over the 10s window (passive receipt) and beyond it (single completion wake); daemon reload mid-pipeline; Windows detached-process and `job_breakaway` cases from Phase 1.
- **UI:** live-ui-workflow loop; side-by-side comparison of result captures against `ai-docs/assets/mockups/261208/user-command-locked-steps/index.html` Tabs 1–3; dashboard asset tests for row chips, preview, drawer promotion/revert, and alert rail states; `wsi18n` locale parity.
- **Compatibility:** old-binary simulations for both stores per `(2950)`; single-line callers and rows unchanged.


## Resolution (2026-12-10)

Owner (3257)=a (2026-12-10): direct "$WS_MCP_BIN" lock invocation inside user command scripts (enabled via WS_MCP_BIN in 1edda25c2d) already covers practical locking needs without adding a separate steps[] pipeline runner.
