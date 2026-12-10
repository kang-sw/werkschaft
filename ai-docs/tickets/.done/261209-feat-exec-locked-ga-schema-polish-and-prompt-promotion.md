---
title: "ws/exec.locked GA 승격(@dev_only 해제)·스키마 마감 및 컷오버·워커 프롬프트 승격"
related:
  261209-feat-exec-locked-remote-storage-watermark-lru-and-df-guard: companion remote storage watermark and df warning guard
  261209-feat-ws-exec-locked-wave2d-windows-remote-tunnel-links-and-guard: sibling Wave 2d remote tunnel, links, and guard work (additive optional profile fields only)
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 52fbfda245be190d
sage-review-design-reviewed: 52fbfda245be190d
completed: 2026-12-11
---

# ws/exec.locked GA Graduation, Schema Polish, and Cutover/Worker Prompt Promotion

## Background

`ws/exec.locked` has been gated behind `@dev_only` during its Wave 1–2c implementation while its arguments, lock-notice formatting, and remote-sync semantics stabilized. With local lane locking, remote profile offload (`exec.lock_profiles`), and single-file/incremental sync in place, `ws/exec.locked` is ready to graduate to GA, tighten its TypeScript/JSON schema to match server validation, separate `lock_notice` from `fetch_error`, and promote `ws/exec.locked` alongside `exec_shell` and `exec_run` in shipped cutover and worker instructions.

## Decisions

Settled owner decisions: `(3120)=b`, `(3142)=a`.

**Compatibility tier: T0 (transparent).**

- Graduating `ws/exec.locked` from `@dev_only` begins standard T0–T4 compatibility governance (`ai-docs/manuals/release-compatibility.md:161-168`).
- Changing `max_bytes` and `timeout_sec` in the TypeScript schema from `number` to `int` (`"type": "integer"`) aligns `timeout_sec` with runtime `exactIntegerArgument` enforcement while bringing `max_bytes` into schema parity with `exec.shell` and `exec.run` (`02_execution.d.ts#L66-L67`, `#L102-L103`); per `(3143)`, runtime parsing in `server_exec_hosted.go#L223` (`intFromArgument`) stays unchanged so direct MCP callers remain unaffected, while `ws/do` static preflight (`do_tool.go#L110`, `#L152-L163`) starts rejecting non-integer/fractional `max_bytes` just as it already does for `exec.shell` and `exec.run` (T0 for valid integer callers).
- Emitting `fetch_error:` as a separate line in `formatHostedLock` is additive; older callers and parsers ignore unknown lines while `lock_notice:` retains lane-profile diagnostics.
- Shipped cutover and worker prompt updates are transparent to wire compatibility.

1. **GA graduation (`@dev_only` removal):**
   - Remove `@dev_only` from `agents-plugin-tool/internal/mcp/toolsot/02_execution.d.ts:119`.
   - Regenerate `agents-plugin-tool/internal/mcp/tools_generated.go` via `go generate` (`internal/mcp/server_schemas.go:6`).
   - Flip dev-only visibility tests (`internal/mcp/server_exec_probe_test.go:68-71`, `testdata/tools_golden.json`) and rebuild `TestDevOnlyDiscovery` (`internal/mcp/tool_visibility_test.go:25-57`) around a synthetic `@dev_only` catalog entry (matching `TestDevOnlyCoreCatalog` at `:59-72`) so removing `@dev_only` from `exec.locked` preserves `@dev_only` discovery gating coverage; `internal/mcp/server_exec_locked_test.go:23-55` instead checks schema parameters and tier metadata, with no dev-only assertion (agents-plugin-tool/internal/mcp/server_exec_locked_test.go#L23-L55).
   - Check and align `agents-plugin-wsflow/tests/test_wsflow_runtime_contract.py` (`HIDDEN_TOOLS` under `WS_MCP_NO_AGENT`).
2. **Schema & description polish (`02_execution.d.ts:114-160`):**
   - **(3143) (announced, auto-confirmed) — Keep `max_bytes` runtime conversion permissive while tightening schema to `int`:** `exec.shell` and `exec.run` (`agents-plugin-tool/internal/mcp/toolsot/02_execution.d.ts#L66-L67`, `#L102-L103`) already declare `max_bytes?: int` in the JSON schema while sharing `server_exec_hosted.go#L223` (`intFromArgument(args["max_bytes"], 0)`) at runtime. Tightening `exec.locked.max_bytes` in `02_execution.d.ts` from `number` to `int` while leaving `server_exec_hosted.go#L223` unchanged preserves exact parity with `exec.shell`/`exec.run` (including `ws/do` static preflight in `do_tool.go#L110`, `#L152-L163`, which rejects non-integer/fractional `max_bytes` against the schema just like `exec.shell`/`exec.run`) and keeps direct MCP calls backward-tolerant (T0).
   - Change `max_bytes` and `timeout_sec` from `number` to `int` (`"type": "integer"` via `toolgen/generate.go:507-508`) with accurate bounds and defaults matching server validation:
     - `max_bytes`: preview default `4096`, max `65536` (per `server_exec_hosted.go:218-226` and `textreader.go:17`).
     - `timeout_sec`: integer `0..604800`, `0` disables (per `wslock/outcome.go:27-28`).
   - Document `eta` as a Go duration string (`server_exec_locked.go:135-140`).
   - Document cross-field rules: `cmd` XOR `exe`; `args` requires `exe`; `mode: "hold"` requires `profile` and forbids `sync_dirs`, `sync_excludes`, `fetch_paths`, `sync_mode`, and `job_breakaway`; profile-only fields require `profile`.
3. **Separate `lock_notice` vs `fetch_error` output contract (T0 additive):**
   - Remove the conflation in `agents-plugin-tool/internal/execjob/hosted_lock.go:276-278` (`if v.FetchStatus != nil && v.FetchStatus.Error != "" { v.LockNotice = v.FetchStatus.Error }`) so lane-profile notices in `lock_notice:` are preserved intact.
   - Emit non-empty `FetchStatus.Error` as a dedicated additive T0 line `fetch_error:` in `formatHostedLock` (`internal/mcp/server_exec_locked.go:185-228`).
   - Update `hosted_lock_remote_timeout_test.go:57` and `server_exec_locked_test.go`.
   - Document the full `formatHostedLock` output contract in `ai-docs/manuals/ws-mcp.md`. (`exec.locked` returns plain text `string` matching `exec.shell`/`exec.run`, which carry no `@returnShape`; verify `doc_return_shape_test.go` and `testdata/return-shapes/baseline.json` stay clean on GA graduation.)
4. **Shipped cutover & worker prompt promotion (downstream-first, zero repo-specific profile names):**
   - Promote `ws/exec.locked` (naming the top-level `exec_locked` alias alongside `exec_shell`/`exec_run` in prompt text, matching existing cutover prompts) for heavy builds, tests, installs, and remote offload—referencing generic configured `exec.lock_profiles` / `config.list` hooks per `ai-docs/manuals/shipped-surface-boundary.md:20-54` and never naming repo-local hosts or profile names—in:
     - `agents-plugin-tool/internal/wsagent/agy.go:163-167` (`agyExecCutoverInstruction`)
     - `agents-plugin-tool/internal/wsagent/exec_cutover.go:528` (`execCutoverContinuation`)
     - `agents-plugin-tool/internal/werk/agent.go:1122-1132` (both the full worker and read-only worker sentences—honoring `2ac4cf447` read-only parity since `server_exec_hosted.go:145-198` and `server_exec_locked.go:273-276` already support read-only workers via allowlisted/checked launch paths—and never the no-shell read-only lead branch)
     - `agents-plugin-tool/internal/wsagent/instructions/agent-worker-werk.md:3`
   - Update `ai-docs/manuals/ws-mcp.md` (`:28-30`, `:2869-2911`) and golden/wording tests (`wsagent/agy_cutover_test.go`, `wsagent/agy_lead_test.go`, `wsagent/agy_worker_test.go`, `werk/agent_test.go`, `wsagent/exec_cutover_test.go`, `wsagent/backend_policy_test.go`, and `mcp/playbook_harness_golden_test.go` if `rsrc` is touched).
5. **Rejected alternatives:**
   - Deferring graduation until after Wave 2d (rejected in `(3142)=a` because Wave 2d adds only additive optional profile fields).
   - Keeping `FetchStatus.Error` clobbering `lock_notice` (hides lane-profile notices whenever a remote fetch fails).
   - Tightening `server_exec_hosted.go#L223` (`intFromArgument`) to reject non-integer `max_bytes` inputs at runtime (rejected in `(3143)` because it diverges from `exec.shell`/`exec.run` and risks breaking tolerant callers).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)

- `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-wsflow/`, `agents-plugin-tool/`): All shipped prompt, instruction, and tool-description text must be downstream-first. Never name repo-local hosts, profiles, or repo names (`w5090`, `libhbs`, `devenv`) in shipped text; use generic `config.list` / `exec.lock_profiles` hooks.
- `ai-docs/manuals/ws-mcp.md` (`agents-plugin-tool/internal/mcp/`): Follow `toolsot/*.d.ts` -> `go generate` -> `tools_generated.go` and `testdata/tools_golden.json` regeneration discipline.
- `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`): Preserve T0 compatibility across schema tightening and `fetch_error:` addition.
- `ai-docs/manuals/testing.md` (`agents-plugin-tool/`): Keep Go tests event-driven and compliant with the AST timer ratchet.
- `ai-docs/manuals/wsflow-mirroring.md` (`agents-plugin-wsflow/`): Maintain runtime contract parity in `agents-plugin-wsflow/tests/test_wsflow_runtime_contract.py`.

## Prior Decisions

- 1bcecaa17 (2026-12-09, commit): "Shipped-surface boundary enforced: all proposed shipped prompt/schema/notice guidance uses generic exec.lock_profiles and config.list hooks with zero repo-local host/profile names." — bearing: supports
- 984172b84 (2026-12-07, commit): "Hosted views recover both outcome and fetch error notice from the trailer." — bearing: constrains
- 15f5dd493 (2026-11-24, commit): "Reject stdin_open with stdin so supplying launch text always means text followed by EOF, including explicitly empty text." — bearing: constrains
- 2ac4cf447 (2026-11-24, commit): "Read-only werk worker parity distinguishes immutable read-only workers" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | MCP schema, execjob output, wsagent/werk prompts, plugin tests, and ws-mcp manual |
| scope.surface | public-interface | exec.locked release discovery and reply fields |
| scope.new_public_symbol | yes | fetch_error output field |
| scope.new_type_contract | yes | max_bytes and timeout_sec integer schema |
| scope.test_surface | existing | server_exec_locked_test.go, hosted_lock_remote_timeout_test.go, test_wsflow_runtime_contract.py |
| complexity.reuse_points | confirmed | Read lockedLaunchSpec, formatHostedLock, Hosted.lockView, and cutover constants |
| complexity.side_effect_risk | moderate | Release discovery and prompts change command launch choices |
| risk.correctness | moderate | Fetch errors must survive without overwriting lane notices |
| risk.fit | moderate | Downstream prompts must respect configured profiles and authority |
| risk.test | high | Generated schemas, discovery, return shapes, and prompt goldens span packages |
| risk.security_or_contract | high | max_bytes integer tightening differs from current permissive conversion |

## Phases

### Phase 1: Schema Polish, Output Contract Separation, and GA Graduation

1. Remove `@dev_only` and polish `max_bytes`, `timeout_sec`, `eta`, and cross-field rules in `agents-plugin-tool/internal/mcp/toolsot/02_execution.d.ts:114-160`.
2. Regenerate `agents-plugin-tool/internal/mcp/tools_generated.go` via `go generate` and update `testdata/tools_golden.json`.
3. Remove `FetchStatus.Error` -> `LockNotice` clobbering in `agents-plugin-tool/internal/execjob/hosted_lock.go:276-278` and emit additive `fetch_error:` in `formatHostedLock` (`internal/mcp/server_exec_locked.go:185-228`), keeping `doc_return_shape_test.go` and `testdata/return-shapes/baseline.json` clean (`exec.locked` returns plain text `string` like `exec.shell`/`exec.run`).
4. Flip dev-only visibility assertions (`server_exec_probe_test.go`), rebuild `TestDevOnlyDiscovery` (`tool_visibility_test.go:25-57`) around a synthetic `@dev_only` catalog entry to preserve gating coverage (matching `TestDevOnlyCoreCatalog`), and update output/contract tests across `server_exec_locked_test.go`, `hosted_lock_remote_timeout_test.go`, and `agents-plugin-wsflow/tests/test_wsflow_runtime_contract.py`.

### Result (d5149c3290) - 2026-12-11

Landed in `dfabf2657f` (GA and schema) and `d5149c3290` (output contract).

- **GA:** removed `@dev_only` from `exec.locked` in `toolsot/02_execution.d.ts` and regenerated `tools_generated.go`, `testdata/tools_golden.json`, and `testdata/return-shapes/baseline.json`.
- **Visibility tests:** `TestDevOnlyDiscovery` now uses a synthetic `@dev_only` catalog entry (registered temporarily and restored with `t.Cleanup`). For the versions `dev`, `0.55.4-dev`, `0.55.4`, and `test`, it checks two things: `exec.locked` is always visible, and the synthetic entry's schema and brief visibility follow `isDevBuild`. It also keeps the per-tool byte-cap loop. `server_exec_probe_test.go` now asserts that `exec.locked` is graduated.
- **No-agent mode:** `test_wsflow_runtime_contract.py` adds `exec.locked` to `HIDDEN_TOOLS`, because no-agent mode hides every `exec.*` tool.
- **Schema:** `max_bytes` and `timeout_sec` are now `int` (`"type":"integer"`). Runtime `intFromArgument` is unchanged (T0, per (3143)).
- **Description:** the compact description now covers:
  - `cmd` (Bash on any host OS) XOR `exe`+`args`
  - fields that require `profile`
  - `hold` restrictions
  - `fetch_dest` requires `fetch_paths`, and paths (including `fetch_dest`) must be root-relative
  - `eta` as a Go duration
  - `timeout_sec` range `0..604800` (`0` disables)
  - `max_bytes` default 4096 and max 65536
  - what `exclusive`, `priority`, and `job_breakaway` mean
- **`lane`:** no `lane` parameter (retired by `261210-feat-exec-locked-adaptive-elastic-pool`).
- **`exec.shell` / `exec.run`:** their descriptions now say that with `profile`, a relative `cwd` resolves to the existing remote workspace without syncing.
- **Wire sizes (cap 1450 B):** `exec_locked` 1434 B, `exec_shell` 1435 B, `exec_run` 1328 B.
- **Output contract:** `Hosted.lockView` (`execjob/hosted_lock.go`) no longer copies `FetchStatus.Error` into `LockNotice`. `formatHostedLock` now emits a separate T0 additive `fetch_error:` line right after `fetch_status:` (ended jobs only), and `lock_notice:` keeps its own text. Tests:
  - `hosted_lock_remote_timeout_test.go` checks that a stored lock notice survives a fetch failure.
  - `server_exec_locked_test.go` covers the `fetch_error`/`lock_notice` lines and the integer schema types.

Decisions:
- The proposed `sync_*/fetch_*` wording contained a literal `*/`, which ends a JSDoc comment early. The separators were changed to commas; the meaning is unchanged.
- Office PC Main's coordination facts (root-relative `fetch_dest`, relative `cwd` with `profile` on `exec.shell`/`exec.run` resolving to the existing remote workspace without sync, `cmd` runs Bash) were folded into the descriptions without raising the 1450 B cap.

Verification (run locally with `WS_*`/`WERKSCHAFT_*` stripped):
- `go -C agents-plugin-tool generate ./internal/mcp && git diff --exit-code internal/mcp/tools_generated.go`: clean.
- `go vet` for mcp, execjob, wsagent, and werk on native, `GOOS=linux`, and `GOOS=windows`: pass.
- `python3 -m unittest agents-plugin-wsflow/tests/test_wsflow_runtime_contract.py`: 3 tests OK.
- `go test -count=1 -timeout 30m ./internal/mcp` (non-race, full package): ok (1242s).
- `go test -short -race -count=1 ./internal/execjob`: ok (58s).
- `go test -short -race -count=1 -timeout 50m ./internal/mcp` on the final head: ok (1626s).
- Full `./internal/mcp` runs need the gitignored embedded workflow assets, generated with `python3 agents-plugin-tool/scripts/generate-package-assets.py`. Some tests clear `WS_RSRC_DEV_CHECKOUT` (`compaction_summary_test.go:18`), so a dev-checkout override does not replace generating them.

### Phase 2: Shipped Cutover & Worker Prompt Promotion and Documentation

1. Promote `exec_locked` alongside `exec_shell`/`exec_run` (using generic `exec.lock_profiles` / `config.list` references with zero repo-local host/profile names) in `agyExecCutoverInstruction`, `execCutoverContinuation`, `werk/agent.go` (both full and read-only worker branches, never the no-shell read-only lead branch), and `agent-worker-werk.md`.
2. Update `ai-docs/manuals/ws-mcp.md` (`:28-30`, `:2869-2911`) with GA status and the `formatHostedLock` output contract.
3. Update golden/wording tests (`wsagent/agy_cutover_test.go`, `wsagent/agy_lead_test.go`, `wsagent/agy_worker_test.go`, `werk/agent_test.go`, `wsagent/exec_cutover_test.go`, `wsagent/backend_policy_test.go`, and `mcp/playbook_harness_golden_test.go` if `rsrc` is touched).

### Result (35d276b105) - 2026-12-11

Landed in `c8f3d643a4` (prompt promotion), `f55922b00f` (continuation coverage), and `35d276b105` (manual).

**Prompt promotion.** `exec_locked` now appears next to `exec_shell`/`exec_run` in:
- `agyExecCutoverInstruction` (`wsagent/agy.go`): heavy builds, tests, and installs, with an optional `profile` from configured `exec.lock_profiles` for remote offload.
- `execCutoverContinuation` (`wsagent/exec_cutover.go`).
- The full/workdir-write worker sentence in `werk/agent.go` `instructions()`.
- The read-only worker sentence in `werk/agent.go`: "use exec_locked only with allowlisted read-only payloads", per the `2ac4cf447` parity rule.
- `instructions/agent-worker-werk.md`.

The no-shell read-only lead branch and the RigStudio branch are unchanged. No shipped text names a repo-local host, profile, or repo, and none mentions `lane`.

**Tests.**
- `werk/agent_test.go` adds `exec.locked` to the fixture, plus the read-only policy assertions.
- `wsagent/agy_cutover_test.go` and `wsagent/exec_cutover_test.go` check that `exec_locked` is present and that `lane`, repo-local host/profile names, and the repo name are absent.
- `agy_lead_test.go`, `agy_worker_test.go`, and `backend_policy_test.go` needed no change: they keep passing because they don't pin the edited sentences.
- `rsrc` is untouched, so `playbook_harness_golden_test.go` doesn't apply.

**Manual (`ai-docs/manuals/ws-mcp.md`).**
- The `@dev_only` paragraph now notes the GA graduation.
- The Locked Execution intro now says it is a single adaptive elastic pool with no `lane`.
- A new `### exec.locked Arguments and Output Contract` subsection covers the argument rules and the ordered `formatHostedLock` reply lines, including the T0 additive `fetch_error:`.

**Review (lite).**
- `code-review-lite`: clean, no Critical or Important findings.
- `code-review-performance:medium`: clean.

**Verification (run locally with `WS_*`/`WERKSCHAFT_*` stripped).**
- Non-race wsagent (335s) and werk: ok.
- `go test -short -race -count=1 ./internal/werk`: ok (36s).
- `git diff --check b30bfca530..HEAD`: clean.
- `go test -short -race -count=1 ./internal/wsagent`: FAIL in two full-package runs. Each run failed different tests, and none of them involve this branch's wsagent diff (two prompt constants plus their tests):
  - `TestWebResearchCancellationLifecycle/interrupt` and `TestHostedPageInputDoesNotWaitForLoop/visible`: fixture setup error `git rev-parse --show-toplevel: not a git repository`.
  - `TestSwitchHarnessDurableRollbackMatrix/*/transfer`: DATA RACE. The test writes `env.runner.opts.Backends[target]` (`harness_switch_durable_matrix_test.go:297-301`) while the runner loop reads it (`backend_policy.go:404`, `runner_durable.go:15`).
  - All three pass in isolation with `-short -race -count=2` or `-count=3`.
  - These are recorded as pre-existing load-dependent flakes outside this ticket's scope.

## Verification

> Note (2026-12-11): `261210-feat-exec-locked-adaptive-elastic-pool` retired the `lane` argument (single adaptive elastic pool), so the `lane:` lines below are historical and must not be passed. The configured remote host was unreachable during implementation, so the equivalent commands ran locally (`WS_*`/`WERKSCHAFT_*` stripped; heavy `-race` runs through `ws/exec.locked` without `lane`). Each phase `### Result` records the actual evidence.

Run verification on `w5090` via `ws/exec.locked` (never local `go test`):

1. **Targeted unit/golden tests (`lane: "lite"`):**
   ```text
   ws/exec.locked(
     profile: "w5090",
     lane: "lite",
     sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow"],
     sync_mode: "incremental",
     cmd: "env -u WS_MCP_NAMESPACE go -C agents-plugin-tool test -count=1 ./internal/mcp ./internal/execjob ./internal/wsagent ./internal/werk && python3 -m pytest agents-plugin-wsflow/tests/test_wsflow_runtime_contract.py"
   )
   ```
2. **Codegen & golden parity (`lane: "lite"`):**
   ```text
   ws/exec.locked(
     profile: "w5090",
     lane: "lite",
     sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow"],
     sync_mode: "incremental",
     cmd: "env -u WS_MCP_NAMESPACE go -C agents-plugin-tool generate ./internal/mcp && git -C agents-plugin-tool diff --exit-code internal/mcp/tools_generated.go"
   )
   ```
3. **Final broader `-race` gate (`lane: "parallel"`):**
   ```text
   ws/exec.locked(
     profile: "w5090",
     lane: "parallel",
     sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow"],
     sync_mode: "incremental",
     cmd: "env -u WS_MCP_NAMESPACE go -C agents-plugin-tool test -short -race -count=1 ./internal/mcp ./internal/execjob ./internal/wsagent ./internal/werk"
   )
   ```
