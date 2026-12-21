---
title: "하위 에이전트 외부 작업 폴더(cwd) 경로 불일치 경고·오류 진단 및 스키마 정비"
related:
  261117-feat-ws-agent-tools-mailbox-routing: defines worktree vs cwd separation for agent.spawn
  261121-bug-ws-dogfood-context-routing-gaps: decision 1924 establishes immutable session key root binding
  261205-feat-agent-dynamic-capability-grant: establishes dynamic capability grant subset and non-implicit-authority invariants
  261206-feat-code-mode-shared-fs-and-raw-blobs: extended working-directory-relative hosted fs.write/edit binding to external harnesses
  261209-feat-universal-fs-cutover-and-lead-delegation-gate: established root-relative hosted fs.read/list/grep/glob replacements
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 84fce8bf40cfc14f
sage-review-design-reviewed: 84fce8bf40cfc14f
---

# Spawn External Cwd Mismatch Warnings, Error Diagnostics, and Schema Alignment

## Background

When a lead or nested agent at session root `A` spawns a child with a differing `cwd` `B` (either a subdirectory inside `A` or an external folder outside `A`), all five harnesses (`werk`, `pi-rpc`, `codex`, `claude`, `agy`) launch their native process/session in `B`, while the child's newly minted session key stays immutably bound to `A`. Inside MCP tools, two separate path conventions then diverge silently:

- Relative `ws/fs.read`, `ws/fs.list`, `ws/fs.grep`, `ws/fs.glob`, ordinary `ws/git.*`, and omitted/relative local `ws/exec.*` resolve against the session key's root `A`.
- Hosted `ws/fs.write` and `ws/fs.edit` resolve relative paths against `cwd` (`B`) and independently check write authority against `A` plus live write grants and scratch.

During dogfooding (spawning isolated external-folder benchmark children with `cwd` instead of `worktree`), this dual-base split caused silent reads against parent checkout `A`, unexpected outside-worktree write refusals on `B`, and confusion over why a read-only path grant on `B` still permitted writable `ws/exec.*(cwd: B)` while `ws/fs.write` refused `B`.

Source investigation also confirmed two concrete documentation/code discrepancies:
1. In `agents-plugin-tool/internal/mcp/agent_tools.go` (`agentWorkerTool`) and `agents-plugin-tool/internal/mcp/toolsot/19_agent.d.ts`, worker-facing `cwd` rewrites `"relative to the session's root"`, while raw spawn `worktree` (`"Root-relative"`) and `system_prompt_path` (`"relative to session root"`) use different phrasing that misses the worker rewrite even though nested workers resolve all three against their effective `WorkDir`.
2. `agents-plugin-tool/internal/wsagent/spawn.go` retains stale guidance referring to the retired legacy Pi `cwd`-key override removed in commit `29fa10e6`.

## Decisions

- **Preserve existing path-resolution defaults and security boundaries; fix visibility, diagnostics, and docs (Owner `(5579)=a`, `(5582)=a`).**
  - Keep session key root binding immutable at `A` for `cwd` spawns; keep `worktree` as the root-shifting parameter for Git checkouts; keep `fs.read/list/grep/glob`, `git.*`, and default local `exec` relative to session root `A`; keep hosted `fs.write/edit` and native processes relative to `cwd` (`B`); keep `cwd` from ever conferring implicit write authority.
  - Deliver clear warnings at spawn time and in child startup instructions when `cwd != root`, actionable dual-path error diagnostics on outside-worktree write and external `exec` `cwd` refusals, and schema/guide/comment alignment.
  - **Rejected:**
    - Switching hosted `fs.write/edit` to resolve relative to session root `A` — breaks existing direct tests (`server_fs_write_test.go`, `wsfs/mutations_test.go`) and risks redirecting a denied external edit into the parent checkout `A`.
    - Switching `fs.read/list/grep/glob` or default local `exec` to resolve relative to `cwd` (`B`) unconditionally — changes published `02_execution.d.ts` contracts and can break ungranted external `cwd` spawns.
    - Blanket rejection of external `cwd` spawns — breaks covered external-checkout/grant/release-fencing tests (`agent_worktree_test.go`, `worktree_release_test.go`, `capability_grant_test.go`) and risks a T3 breaking change for existing callers.
    - Opt-in read/write/exec base unification in this ticket (Owner `(5582)` option `b`) — deferred out of scope so this fix stays minimal, safe, and patch-compatible.
    - Independent non-Git external-folder root binding with a new session key (Owner `(5582)` option `c`) — deferred out of scope due to broad config/mail/approval/restart/five-harness policy impact.

- **Keep existing writable-exec external `cwd` admission behavior and document the boundary explicitly (Owner `(5583)=a`).**
  - Retain current admission where an explicit external `cwd` in local hosted `ws/exec.*` accepts either a live read or live write path grant (even for writable shells), while `ws/fs.write`/`ws/fs.edit` require a write path grant.
  - Document and clarify this boundary clearly in schemas/guides/warnings so callers understand that writable shells are not OS sandboxes and that a read path grant allows external `exec` `cwd` without granting `ws/fs.write`.
  - **Rejected:**
    - Tightening writable `ws/exec.*` external `cwd` admission to require a write grant inside this ticket (Owner `(5583)` option `b`) — writable shells are not OS sandboxes and narrowing admission now risks breaking existing callers.
    - Opening a separate tightening ticket right now (Owner `(5583)` option `c`).

- **Standalone `feat` placement (`(5584)` confirmed).**
  - Standalone `feat` ticket `261221-feat-spawn-cwd-mismatch-warnings-and-diagnostics` authored on dedicated ticket branch `impl/develop/ticket-spawn-cwd-mismatch-warnings` off `origin/develop`, with no parent epic or prerequisites.

- **Compatibility Tier `T0` transparent, patch-eligible (`(5585)` confirmed).**
  - Per `ai-docs/manuals/release-compatibility.md:62,76-88`:
    - Adding ``Warnings []string `json:"warnings,omitempty"` `` on spawn results is ignored by older forwarders (`agents-plugin-tool/internal/mcp/worker_forward.go:101-111` `json.Unmarshal`), and newer forwarders decode absent `warnings` from older daemons as the zero-value slice through the same `json.Unmarshal` path (`agents-plugin-tool/internal/mcp/worker_forward.go#L101-L111`); `agent_delivery.go#L1068-L1109` instead serializes the daemon results.
    - `agents-plugin-tool/internal/mcp/toolgen/return_fields.go:122-125,167-169` emits `omitempty` fields as optional TS return properties (`warnings?: string[]`).
    - Text output preserves its first line and all existing keys; same-root (`cwd == root`) startup instructions remain byte-identical (`agents-plugin-tool/internal/wsagent/agent_prompt_test.go:44,72,184-218`); tested error substrings stay intact (`agents-plugin-tool/internal/mcp/server_fs_write_test.go:125`).
    - Zero on-disk storage shape changes and zero runtime routing/authority semantic changes.

- **Additive `Warnings []string` across all three spawn surfaces (`(5586)` confirmed).**
  - Add ``Warnings []string `json:"warnings,omitempty"` `` to `AgentSpawnResult` (`agents-plugin-tool/internal/wsagent/agent_tools.go`) and to batch item results (`agents-plugin-tool/internal/wsagent/agent_batch.go`, explicitly copied per item when building batch output), matching `agents-plugin-tool/internal/mcp/config_manifest.go#L539-L545,#L630-L646`.
  - Surface warnings consistently across `agent.spawn`, `agent.spawn_playbook`, and `agent.spawn_batch` (both direct and worker-forwarded calls). In text mode (`formatAgentSpawn`), append separate `warning: <text>` lines after the unchanged existing first line.
  - **Rejected:** Emitting warnings only inside child startup instructions or only on raw `agent.spawn` — leads primarily call `agent.spawn_playbook` and need immediate visibility at spawn time.

- **Three-way `cwd != root` classification and non-duplicating error diagnostics (`(5587)` confirmed).**
  - Classify differing `cwd` spawns into three explicit cases (skipping deliberate overrides such as private/web-research scratch):
    1. **Subdirectory inside `root`:** warn that native shell and relative `ws/fs.write`/`ws/fs.edit` resolve against `cwd`, while relative `ws/fs.read`/`list`/`grep`/`glob`, `ws/git.*`, and default local `ws/exec.*` resolve against session `root`.
    2. **External plain folder outside `root` (no `.git` entry):** state that `cwd` is outside session `root`, does not change the session key root or grant write/exec-cwd access, explain the read/Git/default-exec (`root`) vs. write/native (`cwd`) split, and advise explicit absolute paths plus `ws/agent.grant`.
    3. **External Git checkout outside `root` (`.git` entry present at `cwd`):** state the same root/authority boundary and explicitly recommend passing `worktree: <cwd>` (without `cwd`) to bind the child's session root, key, and working directory together, or else using absolute paths and `ws/agent.grant`.
  - In `composeInstructionsWithBytes` (`agents-plugin-tool/internal/wsagent/runner_instructions.go`), emit the dual-base startup notice only when `cwd != root` (leaving `cwd == root` bytes and private/web-research skips unchanged).
  - Enrich outside-worktree `wsfs` write refusals (when `cwd != root`) and local `execjob` external-`cwd` refusals to name both `root` and `cwd` plus actionable recovery guidance (`worktree` for Git checkouts vs. `ws/agent.grant` for external folders), preserving tested substrings, avoiding duplicate `agent.grant` hints where `readonly_policy.go` already appends one, and keeping remote (`"remote cwd must be inside session root"`) and legacy single-root errors separate.
  - **Rejected:** A single generic warning or unconditional startup banner — would clutter same-root prompts, break `agent_prompt_test.go`, omit the critical `worktree` recovery path for external Git checkouts, or duplicate read-only shell hints.

- **Align worker-facing schema rewrites, docs, and dead comments to live runtime behavior (`(5588)` confirmed).**
  - Fix the `agentWorkerTool` rewrite gap in `agents-plugin-tool/internal/mcp/toolsot/19_agent.d.ts` and `agents-plugin-tool/internal/mcp/agent_tools.go` so worker-facing `worktree` and `system_prompt_path` descriptions match live `WorkDir`-relative nested-worker resolution alongside `cwd` (with zero runtime resolution change).
  - Concisely document the dual-base `cwd` vs. `worktree` rules and the `(5583)=a` read-grant writable-exec `cwd` boundary in `toolsot/19_agent.d.ts`, `toolsot/02_execution.d.ts`, and `agents-plugin-wsflow/rsrc/wsflow-guide-capabilities-and-flows.md` (keeping `TestAgentToolDefinitionSize` green).
  - Add a differing-base nested-worker relative `cwd`/`worktree` resolution test and remove stale retired-Pi guidance in `agents-plugin-tool/internal/wsagent/spawn.go` (and stale `"control key"` comment on `AgentSpawnResult` in `agents-plugin-tool/internal/wsagent/agent_tools.go`).
  - **Rejected:** Changing nested-worker runtime path resolution to match the stale schema text — risks breaking existing nested workers (non-T0).

- **Regenerate hashed resource manifests after the guide edit (`(5593)` auto-confirmed, announced).**
  - Follow `ai-docs/manuals/wsflow-mirroring.md#L70-L78`: explicitly regenerate the wsflow resource manifest, then regenerate and check package assets so the shipped guide hash is current. This resolves the design reviewer's autonomous verification finding without changing scope or policy.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/, agents-plugin-wsflow/skills/, agents-plugin-tool/internal/wsdoc/conventions/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- **Required manuals (must be read before editing covered paths):**
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-tool/`, `agents-plugin-wsflow/`) — all emitted warnings, child startup instruction lines, error strings, schema text, and shipped guide prose must be downstream-first and never reference this repository's internals.
  - `ai-docs/manuals/ws-mcp.md` (`agents-plugin-tool/internal/mcp/`) — run `go generate ./internal/mcp` after `toolsot` edits and run catalog freshness, tool-size, return-shape, and parity suites.
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`) — maintain T0 transparency across direct, forwarded, and batch callers.
  - `ai-docs/manuals/performance.md` (`agents-plugin-tool/`) — avoid hot-path file I/O; any `.git` presence check for `cwd != root` runs only at spawn time when `cwd` differs from `root`.
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/`) — new/modified Go tests must satisfy unified wait criteria (`TestTestwaitRatchet`) and OS/CI parity static guards (`TestWindowsTestStaticGuards`).
  - `ai-docs/manuals/skill-authoring.md` and `ai-docs/manuals/wsflow-mirroring.md` (when editing `agents-plugin-wsflow/rsrc/wsflow-guide-capabilities-and-flows.md` or shipped agent instruction text).
- **Backward-compatibility and test-pinning guardrails:**
  - Preserve exact child startup instruction output when `cwd == root` (pinned by `agents-plugin-tool/internal/wsagent/agent_prompt_test.go`) and continue skipping private/web-research instruction injection (`runner_instructions.go`).
  - Preserve existing tested outside-worktree write error substrings (pinned by `agents-plugin-tool/internal/mcp/server_fs_write_test.go`).
  - Preserve existing text response first line and existing JSON keys for `agent.spawn`, `agent.spawn_playbook`, and `agent.spawn_batch`.
  - Keep `agent.*` tool definitions within `TestAgentToolDefinitionSize` (`agents-plugin-tool/internal/mcp/agent_tool_size_test.go`).
  - Avoid duplicating the `agent.grant` hint already appended by `agents-plugin-tool/internal/execjob/readonly_policy.go`, and keep remote (`"remote cwd must be inside session root"`) and legacy single-root errors distinct.
- **Out of scope:**
  - Changing runtime path resolution of `fs.read/list/grep/glob`, `fs.write/edit`, `git.*`, local `exec`, or nested-worker relative `cwd`/`worktree`/`system_prompt_path`.
  - Adding an opt-in base-unification toggle or a new non-Git external-folder root-binding mode (deferred from `(5582)` options `b` and `c`).
  - Tightening writable `ws/exec.*` external `cwd` admission or altering `agent.grant` authority rules (settled by `(5583)=a`).

## Prior Decisions

- 261216-feat-user-message-ephemeral-pre-router (2026-12-17, commit): "Use the existing isolated silent worker with the executor role" — bearing: constrains
- e83b0a7f (2026-12-17, commit): "Phase 1 requires silent children to lose every authority on teardown, including after downgrade." — bearing: constrains
- 261215-bug-worker-hosted-prompt-mailbox-codemode-hint (2026-12-15, commit): "Follows 261215-bug-worker-hosted-prompt-mailbox-codemode-hint and reuses hostedMailboxCodeModeHint from 332a3cd698 without duplicating lead steer logic." — bearing: constrains
- 261209-feat-exec-lock-resource-telemetry-backend (2026-12-09, commit): "Kept develop's composeInstructionsWithBytes accounting as the canonical writer" — bearing: constrains
- 261130-feat-ws-agent-spawn-inline-playbook (2026-12-01, commit): "Both worker render paths exercise the same destination body in tests." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names wsagent, wsfs, execjob, mcp and the wsflow guide. |
| scope.surface | cross-module | AgentSpawnResult crosses wsagent/mcp and the daemon worker-forward boundary. |
| scope.new_public_symbol | yes | Phase 1 adds exported Warnings fields to AgentSpawnResult and AgentBatchItemResult. |
| scope.new_type_contract | yes | Optional warnings string-array return members on three spawn surfaces; agent_tools.go#L130-L135 and agent_batch.go#L30-L40 under agents-plugin-tool/internal/wsagent/. |
| scope.test_surface | existing | Existing agent_prompt_test.go, server_fs_write_test.go, return_shape_bound_test.go and wstestutil guard suites; new test files are not required by the plan. |
| complexity.reuse_points | confirmed | AgentCaller.base; composeInstructionsWithBytes; formatAgentSpawn; config_manifest.go#L644-L645 warning formatter; ResolveWorkingDirRoots. |
| complexity.side_effect_risk | moderate | Changes emitted prompts, errors and result serialization across launch paths; preserve admission and same-root output. |
| risk.correctness | high | Three path classes, nested effective WorkDir and direct/forwarded/batch propagation must agree; agent_spawn.go#L156-L198. |
| risk.fit | moderate | Shipped guide and worker schema rewrites must express the settled asymmetric bases without changing runtime defaults. |
| risk.test | high | Exact prompt fixtures and generated return contracts can regress independently; agent_prompt_test.go#L43-L52 and return_shape_bound_test.go#L23-L40. |
| risk.security_or_contract | high | Diagnostics touch grant and write-refusal boundaries; preserve read-grant exec reach versus write-grant file mutations; server_exec_hosted.go#L231-L232 and server_fs_write.go#L100. |

## Phases

### Phase 1: Add spawn mismatch warnings, dual-base child instructions, error diagnostics, and schema/doc alignment

1. **Spawn-time mismatch warnings (`wsagent` & `mcp`):**
   - Locate `AgentSpawnResult` (`agents-plugin-tool/internal/wsagent/agent_tools.go`), `Runner.agentSpawn` (`agent_spawn.go`), `agent_playbook.go`, `agent_batch.go`, `formatAgentSpawn` and `handleAgentTool`/`handleAgentForward` (`agents-plugin-tool/internal/mcp/agent_tools.go`), and `agent_playbook.go`/`agent_batch.go` in `internal/mcp/`.
   - Add additive optional warnings to the Go return structs:
     ```go
     Warnings []string `json:"warnings,omitempty"`
     ```
     Explicitly copy `Warnings` per item in `agent_batch.go` result assembly.
   - When the spawned child's effective working directory differs from its bound session root (excluding deliberate overrides such as web-research scratch), classify into the three settled cases (subdirectory inside `root`, external plain folder outside `root`, external Git checkout with `.git` outside `root` recommending `worktree`), and append a concise, downstream-neutral warning explaining both bases, non-grant of authority (for external cases), and concrete recovery action (`worktree` vs. absolute paths + `ws/agent.grant`).
   - In text mode (`formatAgentSpawn`), preserve the existing first line verbatim and append each warning on its own trailing `warning: <msg>` line (matching `config_manifest.go`).

2. **Child startup instructions (`wsagent/runner_instructions.go`):**
   - Locate `composeInstructionsWithBytes` in `agents-plugin-tool/internal/wsagent/runner_instructions.go`.
   - Keep `cwd == root` output and private/web-research bypasses byte-identical.
   - When `cwd != root`, inject a concise dual-base notice naming both `<root>` (relative `ws/fs.read|list|grep|glob`, `ws/git.*`, default local `ws/exec.*`) and `<cwd>` (native shell, relative `ws/fs.write|edit`). For external `cwd` outside `<root>`, state that `cwd` confers no write or exec-cwd permission and advise explicit absolute paths plus `ws/agent.grant` (or respawning with `worktree` if `<cwd>` is a Git checkout).

3. **Actionable dual-path error diagnostics (`wsfs`, `execjob`, `mcp`):**
   - Locate outside-worktree write refusal formatting in `agents-plugin-tool/internal/wsfs/` (`files.go`, `mutation_target.go`) and `agents-plugin-tool/internal/mcp/server_fs_write.go`. When `cwd != root`, preserve existing tested substrings (e.g., `"is outside the session's worktree; workdir-write may write inside it only"`) while appending both `root` and `cwd` context and actionable recovery guidance (`worktree` for a Git checkout vs. a write `ws/agent.grant` for an external folder).
   - Locate local external-`cwd` refusal paths in `agents-plugin-tool/internal/execjob/` (`execjob.go`, `reach_paths.go`, `hosted_launch.go`, `readonly_policy.go`) and `agents-plugin-tool/internal/mcp/server_exec_hosted.go`. Ensure `run`, `locked`, and writable `shell` local external-`cwd` refusals name both `root` and requested `cwd` plus recovery guidance (`worktree` vs. `ws/agent.grant`) without duplicating the `agent.grant` hint already appended by `readonly_policy.go`, and without altering remote (`"remote cwd must be inside session root"`) or legacy single-root errors.

4. **Schema, guide, and comment alignment (`mcp/toolsot`, `mcp/agent_tools.go`, `wsagent/spawn.go`, `wsflow/rsrc`):**
   - Locate `19_agent.d.ts`, `02_execution.d.ts`, and `agentWorkerTool` in `agents-plugin-tool/internal/mcp/`.
   - Align `worktree` and `system_prompt_path` phrasing in `19_agent.d.ts` / `agentWorkerTool` so nested workers see accurate `WorkDir`-relative descriptions alongside `cwd` (preserving live runtime resolution).
   - Add concise downstream-neutral wording in `19_agent.d.ts`, `02_execution.d.ts`, and `agents-plugin-wsflow/rsrc/wsflow-guide-capabilities-and-flows.md` covering (a) `cwd` vs. `worktree` and the dual-base read/write/exec split, and (b) the `(5583)=a` boundary that a read path grant permits external `cwd` for local hosted `ws/exec.*` (even for writable shells, which are not OS sandboxes) while `ws/fs.write`/`ws/fs.edit` require a write path grant. Stay within `TestAgentToolDefinitionSize`.
   - Remove stale retired-Pi `cwd`-key override guidance in `agents-plugin-tool/internal/wsagent/spawn.go` and update the stale `"control key"` comment on `AgentSpawnResult` in `agents-plugin-tool/internal/wsagent/agent_tools.go`.
   - Run `go generate ./internal/mcp` from `agents-plugin-tool/` so generated catalog/schema/return-shape files stay synchronized (`warnings?: string[]`). After the guide edit, run `python3 scripts/generate-package-assets.py --regen-manifest`, then `python3 scripts/generate-package-assets.py` and `python3 scripts/generate-package-assets.py --check` from the same directory to refresh and verify the resource manifest and embedded package assets.

5. **Verification:**
   - Unit and integration tests covering:
     - Spawn warnings across direct, worker-forwarded, playbook, and batch calls for (i) same-root (`cwd == root`, omitted `warnings`, no warning line), (ii) subdirectory `cwd` inside `root`, (iii) external plain folder `cwd`, and (iv) external Git checkout `cwd` (`.git` present, recommends `worktree`), plus preserved web-research override and backward-compatible empty/omitted `warnings`.
     - Child startup instructions: byte-identical output for `cwd == root`; dual-base warning for subdirectory and external `cwd`.
     - Outside-worktree `wsfs` write refusal and local `execjob` external-`cwd` refusal diagnostics (tested substrings preserved, both paths and recovery hints shown, zero duplicate `agent.grant` hint on read-only shells, remote/legacy errors unchanged).
     - Transformed worker-facing schema assertions for `cwd`, `worktree`, and `system_prompt_path`, plus a differing-base nested-worker relative `cwd`/`worktree` resolution test.
   - Mandatory verification from `agents-plugin-tool/`:
     - `go generate ./internal/mcp`
     - `python3 scripts/generate-package-assets.py --regen-manifest`, then `python3 scripts/generate-package-assets.py` and `python3 scripts/generate-package-assets.py --check` (resource hash regeneration plus embedded-asset freshness).
     - `go test -count=1 ./internal/wsagent ./internal/wsfs ./internal/execjob ./internal/mcp ./internal/wstestutil` (including `TestAgentToolDefinitionSize`, `TestToolsGeneratedFreshness`, `TestReturnShapeBoundHandlers/agent` (`internal/mcp/return_shape_bound_test.go#L23-L40`), `TestTestwaitRatchet`, and `TestWindowsTestStaticGuards`; the last two live in `internal/wstestutil/testwait_guard_test.go#L98` and `internal/wstestutil/wstestutil_test.go#L206`).
