---
title: "읽기 전용 텍스트 파이프라인 도구 (ws/fs.pipe) 1부 — 코어 엔진·AST 가드·가상 FS·핵심 16종·MCP 배선"
blocked-by:
  - 261230-feat-fs-read-confinement-for-subagents
related:
  261230-feat-ws-fs-pipe-awk-jq-sed-and-release-gates: Part 2 follow-up adding awk/jq/sed extensions and release size gates
  261230-feat-fs-read-confinement-for-subagents: Stage 1 prerequisite providing shared read-confinement reach and agent.grant guidance
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 288e5b74e13c0057
sage-review-completeness-reviewed: 288e5b74e13c0057
promoted: 2026-12-30
completed: 2026-12-31
---

# Sandboxed Read-Only Text & File Pipeline Tool (ws/fs.pipe) Part 1 — Core Engine, AST Guard, Virtual FS, Core 16 Builtins, and MCP Wiring

## Background

Agents exploring codebases frequently compose multi-step POSIX text and file inspection pipelines (`find | xargs grep | sort | uniq -c`, `head`/`tail`/`cut`/`tr`, `diff`). Host `exec.shell` spawns OS processes (slow on Windows and unavailable to `read-only` subagents), while `ws/do` JavaScript covers general scripting well but is verbose for classic Unix filter one-liners and unavailable when `mcp.code_mode=off`.

A quantitative Go 1.23.12 PoC spike (Owner `(10718)=a`, `(10726)=a`, whiteboard panel `p810`) verified that embedding `mvdan.cc/sh/v3@v3.12.0` (plus Part 2's `goawk`, `gojq`, and custom read-only `sed`) executes read-only pipelines in-process with zero OS spawns and bounded marginal binary deltas (`+1.94..+2.17 MiB` across all 6 OS/arch targets). Scoping the tool under the `ws/fs.*` namespace as `ws/fs.pipe` cleanly separates read-only file/text filtering from host build/execution (`ws/exec.*`), eliminating model confusion about running compilers or write commands.

This Part 1 ticket builds the core pure-Go pipeline engine, strict AST/runtime read-only guards, virtual read-only filesystem bound to Stage 1's shared confinement reach (`261230-feat-fs-read-confinement-for-subagents`; pending upstream implementation), 16 core POSIX builtins, extension-builtin hook for Part 2, opt-in configuration, and direct MCP + `ws/do` (`ws.fs_pipe`) wiring.

## Decisions

- **(10738)=a — Pragmatic stock-interpreter safety & budget architecture (no upstream forks):** Use stock `mvdan.cc/sh/v3` (and stock `goawk`/`gojq` in Part 2) without maintaining internalized interpreter forks. Enforce safety and resource bounds via AST rejection + strict virtual read-only FS + bounded I/O/output/open-file/wall-clock timeout + process-level heap watchdog, explicitly stating that stock interpreters do not expose per-VM step/allocation/EPIPE hooks. *Rejected:* forking and instrumenting upstream `mvdan/sh`/`goawk`/`gojq`.
- **(10766)=a — Additive Tier-1 coexistence with existing `fs.*` tools:** Keep `fs.read`, `fs.grep`, `fs.list`, and `fs.glob` intact (preserving multimodal image returns, typed JSON/cursor/SHA-256 edit pairing, and native `.gitignore` search caps) and expose `ws/fs.pipe` as a direct MCP tool with Code Mode parity per (10791), plus `ws.fs_pipe(...)` inside `ws/do` Code Mode (T0 transparent). *Rejected:* Tier-2-only exposure; hiding or removing existing `fs.*` tools in v1.
- **(10767)=a — All-authority exposure with T0 opt-in default `off`:** Make `ws/fs.pipe` available to all authorities (lead, `read-only`, `workdir-write`, `full`) when enabled, shipped initially disabled by default (`off`/`false`) as a T0 opt-in patch so dogfooding validates real usage before promoting to default-ON. *Rejected:* `read-only`-only restriction; immediate default-ON launch.
- **(10768)=a — 19-builtin PoC target set (16 core in Part 1 + `awk`/`jq`/`sed` in Part 2) and concise 1-line tool description:** Deliver the full PoC-verified 19-builtin set across Part 1 and Part 2, and ship only a concise 1-line MCP tool description in v1 (defer playbook prompt rewrites until after dogfooding). *Rejected:* omitting `awk`/`jq`; rewriting `explore`/lead playbooks in v1.
- **(10774)=ok — Config key, allowed scopes, and catalog/portability parity:** Declare `fs.pipe.enabled` (`bool`, default `false`, default scope `project`, allowed scopes `session | project | global` via `allowedScopesRegistry` matching `prepare.mode`, `NoAgentVisible: true`, hidden from the rendered Dashboard Settings UI in v1 with its catalog row/translations retained per Stage 1 (10789)=b; included in `/api/config`, `ws/do` catalog cache-keying and `config_transfer_audit_test.go` portability audit). *Rejected:* `fs.pipe.mode` or `global+repo`. This matches `(10767)=a` boolean opt-in semantics and avoids committing machine-specific opt-in toggles into shared repo files while resolving prior Sage scope ambiguity. Implementation note: v1 Dashboard Settings UI hiding reuses the hidden Dashboard catalog surface introduced by prerequisite Stage 1 (`261230-feat-fs-read-confinement-for-subagents`, settled under `(10789)=b`) so `dashboard_settings_ui_catalog_test.go` 1:1 parity passes cleanly without exposing a Settings UI row.
- **(10775)=ok — Accepted vs rejected POSIX shell subset & virtual-FS parity:** Explicitly reject at AST/runtime: `eval`, `source`/`.`, `trap`, `alias`, `unalias`, `enable`, `builtin`, dynamic/indirect command dispatch, background `&`, `select`, `coproc`, all output/append/in-place redirections (`>`, `>>`, `<>`, `>|`, `&>`), process substitution (`<(...)`, `>(...)`), `fd > 2` (fixing the PoC pipeline panic), `shopt`, `ulimit`, `umask`, `exec`, `kill`, `wait`, `jobs`, `fg`, `bg`, host-tty `read` (virtual closed stdin), and external OS binary execution. Virtualize `[`/`test`, `cd`, `pwd`, globbing, and all builtins using Stage 1's shared read-confinement reach with hosted-child enforcement and lead/full exemptions clarified by (10793) (`worktree` + `CurrentGrants().ReadRoots` + `CacheArtifact` + unconditional `fsProtection`), normalizing Windows `/c/` paths before `mvdan` `absPath` (including `stat`/`cd` ordering), hiding protected entries during enumeration (`find`/`ls`/glob), and returning explicit bounded errors with `agent.grant extra_paths` guidance on out-of-reach opens. *Rejected:* implicit partial blocking.
- **(10776)=ok — Shared cross-engine resource limits & Part 1 -> Part 2 extension-hook contract:** Sync-only execution (`timeout_ms` default `5000`, max `30000`, reserving `timeout` flag for deadlines), combined stdout+stderr cap `64 KiB` (with explicit truncation marker), max input read `16 MiB` per pipeline, max open files `64` per invocation, sanitized minimal env (no host credentials/tokens), process-level heap watchdog (`128 MiB` delta guard matching `ws/do`), bounded pipe buffers with context cancellation; define a shared `ExtensionBuiltin` hook interface passing `(ctx, vfs, stdin, stdout, stderr, budget, argv, env)` so Part 2 (`awk`/`jq`/`sed`) enforces the exact same FS/budget/env/cancellation rules. *Rejected:* ad-hoc per-builtin wiring. Clarified by Owner (10797)=a: add explicit argv and sanitized env alongside the original shared service inputs.
- **(10778)=ok — Compatibility tier T0 & Compat Ledger row #155:** T0 transparent vs baseline `v0.57.1` (default `fs.pipe.enabled = false` leaves `tools/list`, `ws/do`, and all existing `fs.*` tools byte-for-byte unchanged); record Compat Ledger row `#155` in `ai-docs/manuals/release-compatibility.md` — cites `AGENTS.md` `### Compatibility Tiers` and `release-compatibility.md`. *Rejected:* changing existing `tools/list`, `ws/do`, or `fs.*` behavior while the toggle is default false.
- **(10779)=ok — 2-ticket implementation split & dependency order:** Split into Part 1 (`261230-feat-ws-fs-pipe-core-engine-and-mcp-tool`, blocked by Stage 1 `261230-feat-fs-read-confinement-for-subagents`) and Part 2 (`261230-feat-ws-fs-pipe-awk-jq-sed-and-release-gates`, blocked by Part 1) in `todo/` on isolated branch `docs/ws-fs-pipe-tickets-261230` (retiring parked `idea/261230-feat-ws-fs-pipe-sandboxed-text-pipeline` upon promotion) — cites `ticket-conventions`, `### Risk Rubric`, and active parallel worktree mode. *Rejected:* inferring unresolved queue items or promoting before the dependency order is settled.

- **(10798) — Per-ticket dependency notice ownership:** Import/regenerate/check notices for dependencies in the same ticket that adds them: Part 1 owns mvdan.cc/sh/v3 and its new transitive modules; Part 2 owns newly added goawk/gojq/transitives. Update checked-in notice metadata, root THIRD_PARTY_NOTICES.md and the generated Dashboard gzip together. Auto-confirmed announced correction from the reviewer, citing 65afd9e88a, .github/workflows/ws-mcp-ci.yml#L253-L258 and agents-plugin-tool/scripts/build-release-assets.sh#L74. *Rejected:* delaying Part 1 notice coverage until Part 2.
- **(10799) — Guard visibility and existing restricted boundaries:** Reuse the bounded GC-confirmation approach of wsdo/run.go before confirming a process-heap overage; report cancellation visibly under the confirmed shared (10795)/(10796) failure/diagnostic mapping. Document that unrelated daemon allocations can cancel a legitimate invocation. Config-resolution failure leaves fs.pipe unavailable with a visible diagnostic, and existing Rig Studio pack-root, routerExplore and split-base restrictions remain intact. Auto-confirmed technical clarification from the reviewer. *Rejected:* silent disablement, silent heap cancellation or bypassing existing stricter connection boundaries.

- **(10791)=a — Direct and Code Mode exposure with disabled parity:** When fs.pipe.enabled=true, expose both direct MCP ws/fs.pipe and ws.fs_pipe in ws/do under mcp.code_mode=on and off, for all supported harnesses and standalone agentless callers. Use config-dependent child/read-only admission; default false preserves tools/list, ws/do catalog and child/read-only launch allowlists byte-for-byte. This clarifies (10766)'s Tier-1 wording: native tier/direct projection must implement both surfaces rather than hide direct access in Code Mode. *Rejected:* cutover/Rig-Studio-only direct listing; literal native Tier-1 Code-Mode-only exposure.
- **(10792)=a — Prepare baseline admission:** Under prepare.mode=enforce, enabled ws/fs.pipe belongs to the baseline file-access bundle and needs no separate ws/prepare unlock. fs.pipe.enabled remains the opt-in gate. *Rejected:* requiring explicit prepare unlock.
- **(10793)=a — Always-enforced hosted-child pipe reach:** Enabled pipes enforce the shared Stage 1 reach for hosted read-only/workdir-write children even when fs.read_confinement is off or warn. Leads/full retain Stage 1's exemption outside unconditional fsProtection. Protected entries remain hidden; escaping non-protected entries follow enforce partial skips with aggregate diagnostics. This clarifies the authority/mode scope of (10775), without changing Stage 1's own fs.* modes. *Rejected:* following Stage 1 off/warn/enforce directly for pipes.
- **(10794)=a — Direct schema and fixed JSON:** Direct ws/fs.pipe declares optional session_key and returns the same fixed JSON value as ws.fs_pipe; no format selector. Authenticated connection identity remains authoritative; supplied keys cannot widen reach per Stage 1 (10786). *Rejected:* omitting session_key with a bespoke injection exception; text/json format selection.
- **(10795)=a — Shared admission/runtime failure matrix:** Before execution, invalid schema/args, invalid or split-base cwd, rejected AST/fd greater than 2, authority/config-resolution refusal and pre-open/admission handle-verification failure return MCP isError and throw in ws/do. After a pipeline starts, reach/fsProtection/opened-handle denials, Part 2 sed/jq input/line/pattern/instruction cap failures, timeout and GC-confirmed process-heap cancellation return normal JSON with non-zero exit_code, bounded output and structured diagnostics. *Rejected:* returning all operational failures as values and throwing only on malformed schema.
- **(10796)=ok — Shared structured diagnostic channel:** Reuse Stage 1 (10761)/(10790)=a keyed separate response diagnostic block and independent ws/do multi-call aggregation across both parts, distinct from interpreter stderr and optional warnings[], aligned with (10795).
- **(10797)=a — Additive hook clarification under (10776):** Pass explicit argv and sanitized env inputs alongside ctx/vfs/stdin/stdout/stderr/budget. Both tickets use this additive clarification of the confirmed shared hook. *Rejected:* replacing the inputs with one Invocation/request struct.

- **(10803) — Prepare baseline implementation anchor:** Put enabled pipe baseline admission alongside prepare/do, outside the !topLevelLead branch, so (10792) applies to top-level leads as well as children. Reusing isFSReadTool alone would preserve the existing lead exclusion and cutover-only direct-read path. Auto-confirmed technical reviewer correction; cites agents-plugin-tool/internal/mcp/prepare_types.go#L62-L69 and server_exec_cutover.go#L127-L147. *Rejected:* implementing the pipe baseline solely through isFSReadTool.

## Constraints

- Compatibility tier: T0 transparent (default `false` preserves existing MCP `tools/list`, `ws/do`, and `fs.*` behavior byte-for-byte).
- Zero OS process spawns (`os/exec` forbidden anywhere in the `ws/fs.pipe` package).
- Never weaken `fsProtection` (provider credentials + protected daemon cache/state) under any authority (including leads and `full` authority); for hosted child subagents (`read-only` + `workdir-write`), enforce Stage 1's shared read-confinement reach (`worktree` + `CurrentGrants().ReadRoots` + `CacheArtifact`) consistently across direct file opens, globs, `find`, `ls`, `stat`, `cd`, `[`/`test`, and `xargs`.
- Never claim hard per-VM step/allocation/EPIPE guarantees on stock `mvdan.cc/sh/v3`; document and test the exact bounded I/O/output/open-file/deadline/heap-watchdog guarantees honestly.
- Shipped MCP tool schema description stays 1 concise line and downstream-first (no devenv-only references); do not edit shipped playbooks in this ticket.
- Matching manuals (read before editing matching paths):
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`)
  - `ai-docs/manuals/performance.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/config-settings-ui.md` (`agents-plugin-tool/internal/mcp/config_registry*.go`)
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-tool/`)

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin-tool/internal/mcp/config_registry_tail.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-catalog.json)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)

## Implementation Evidence

- Relations: Stage 1 `261230-feat-fs-read-confinement-for-subagents` is `ready/` with no Phase 1 Result; Part 2 is the dependent member of this promotion batch. Promotion readiness does not establish implementation landing.
- Shared upstream read reach, trusted connection identity, opened-handle failure matrix, directory omission/diagnostics and structured response diagnostics are specified by Stage 1 Decisions (10755), (10762), (10784)-(10790) and Phase 1 (`ai-docs/tickets/ready/261230-feat-fs-read-confinement-for-subagents.md#L119-L175`) (pending 261230-feat-fs-read-confinement-for-subagents).
- Stage 1's hidden Settings surface retains its catalog row/translations and API/transfer coverage (`ai-docs/tickets/ready/261230-feat-fs-read-confinement-for-subagents.md#L145-L162`); `NoAgentVisible` alone is an agentless-catalog flag (`agents-plugin-tool/internal/mcp/config_registry.go#L94-L96`). The current UI surface allowlist is at `agents-plugin-tool/internal/mcp/dashboard_settings_ui_catalog_test.go#L211-L220` (pending 261230-feat-fs-read-confinement-for-subagents).
- Existing reuse anchors: `fsCacheGuard.execVerdict` and `fsProtection.CheckPath/CheckOpened` (`agents-plugin-tool/internal/mcp/fs_cache_guard.go#L378-L391`, `#L412-L468`); live `FileWriteSession.CurrentGrants` (`agents-plugin-tool/internal/wsfs/file_intent.go#L152-L175`); config registry precedent (`agents-plugin-tool/internal/mcp/config_registry_tail.go#L245-L262`); scope registry (`agents-plugin-tool/internal/wsconfig/scope.go#L524-L592`).
- Existing prepare display snapshots are latched for enforce connections: agents-plugin-tool/internal/mcp/prepare_listing.go#L12-L23,#L32-L61 and prepare_surface_matrix_test.go#L203-L214. Those tests preserve the latched tools/list and Code Mode display while live eligibility is evaluated separately. Exercise live off/on/off listing changes on non-latched sessions and enabled/disabled discovery on fresh enforce connections, while retaining existing latch regressions; this evidence does not waive the confirmed live execution/admission gate or disabled parity.
- Direct/inner catalog integration anchors are `agents-plugin-tool/internal/mcp/code_mode_catalog.go#L27-L69`, `tool_catalog.go`, `prepare_catalog.go` and `do_tool.go`. The existing process-level heap growth limit is `128 << 20` in `agents-plugin-tool/internal/wsdo/types.go#L39-L49`; it is not a per-interpreter allocation quota.
- Existing regression anchors: `TestFSProjectionDirectAndInner` (`agents-plugin-tool/internal/mcp/fs_projection_test.go#L16`), `agents-plugin-tool/internal/mcp/tool_catalog_cache_test.go`, `code_mode_catalog_test.go`, `config_transfer_audit_test.go` and `dashboard_settings_ui_catalog_test.go`. The proposed package and new engine tests do not exist yet: `rg --files agents-plugin-tool/internal | rg '/wsfspipe/'` returned no matches; `rg -n 'wsfspipe|fs_pipe|fs[.]pipe|mvdan.cc/sh|goawk|gojq' agents-plugin-tool/go.mod agents-plugin-tool/internal/mcp agents-plugin-tool/internal/wsdo` returned no matches on 2026-12-30.
- Historical PoC provenance confirmed by the lead: Go 1.23.12 Option B spike, baseline repository HEAD `317dd450d3`, Owner (10718)=a / (10726)=a, whiteboard panels `p810` / `p814`. Reported stripped ws-mcp deltas were darwin/arm64 +2.09 MiB, darwin/amd64 +2.17 MiB, linux/amd64 +2.12 MiB, linux/arm64 +1.94 MiB, windows/amd64 +2.17 MiB and windows/arm64 +2.04 MiB. The historical spike verified the pinned mvdan/sh, goawk and gojq versions on that toolchain and reported only Apache-2.0 / MIT / BSD-3-Clause licenses. These historical decision measurements are not post-implementation verification; this branch has no pipeline implementation or new build/size results. No machine-local ephemeral report path is part of the handoff.
- Historical stock-interpreter observation: a 67 MiB shell variable and 220-310 MiB peak process Sys informed (10738)/(10776). The 128 MiB process heap-delta watchdog is not a hard per-VM allocation quota; only owned custom sed has the separate 4 MiB line/pattern and 100,000 instruction/branch caps under (10777).
- Ledger evidence: `ai-docs/manuals/release-compatibility.md#L305` contains row 153; rows 154 and 155 are not yet present in this checkout. Row 154 is reserved by Stage 1; row 155 belongs to this ticket under (10778).
- Retirement is already recorded by commit `6f0cf0f4e65d0da4b5560413cb591bb356b30b31` and `ai-docs/tickets/.dropped/261230-feat-ws-fs-pipe-sandboxed-text-pipeline.md`; no additional retirement edit is required.

## Prior Decisions

- 261230-feat-fs-read-confinement-for-subagents (2026-12-30, Decisions): "Scope to hosted child subagents (`read-only` + `workdir-write`)" — bearing: constrains
- 6f0cf0f4e6 (2026-12-30, commit): "261230-feat-ws-fs-pipe-sandboxed-text-pipeline: moved idea -> .dropped" — bearing: supports
- 23e3a6279d (2026-12-29, commit): "resolvePrepareMode now passes warn through." — bearing: supports
- 261226-feat-code-symbols-tool-split-and-fixes (2026-12-26, commit 42ff651ab5): "fs.grep kind/match_in: handler-owned retired args" — bearing: constrains
- 261224-feat-erouter-rich-cards-direct-steer-attachments-and-handoff (2026-12-25, commit 07a787d65e): "Relation is attached only to fs.read guards in callFS (guard.exploreLead), so fs.list/fs.grep/fs.glob and exec reach never see it; listings already hide fsGuardFile entries." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 adds an internal engine package and changes MCP dispatch/catalog/config, ws/do integration and tests; agents-plugin-tool/internal/mcp/code_mode_catalog.go and internal/wsdo/types.go. |
| scope.surface | cross-module | New ws/fs.pipe MCP tool and ws.fs_pipe Code Mode API cross internal/mcp, proposed internal/wsfspipe, internal/wsdo and internal/wsconfig. |
| scope.new_public_symbol | yes | Literal Tool Surface Contract introduces ws/fs.pipe, ws.fs_pipe and fs.pipe.enabled. Empty source search is recorded in Implementation Evidence. |
| scope.new_type_contract | yes | New result shape and shared ExtensionBuiltin context/VFS/budget interface are specified by Phase 1 and (10776). |
| scope.test_surface | new-files | New engine and builtin package coverage plus existing MCP projection/catalog/config test files are named in Phase 1 Verification and Implementation Evidence. |
| complexity.reuse_points | confirmed | fsProtection.CheckPath/CheckOpened, fsCacheGuard.execVerdict, CurrentGrants, codeCatalogKey/codeSurfaceKey and wsdo heap sampler are present at the cited anchors; upstream shared guard is pending Stage 1. |
| complexity.side_effect_risk | high | In-process interpreter work shares daemon resources; Phase 1 caps input/output/open files/deadline and uses a process heap watchdog; the toggle also changes live tool exposure. |
| risk.correctness | high | AST rejection, virtual path semantics, concurrent pipes and resource cancellation span 16 builtins and two dispatch surfaces; Phase 1 Verification names these cases. |
| risk.fit | high | Existing FS/image/JSON semantics must coexist with a new interpreter and new hidden catalog support pending Stage 1; (10766), (10774), code_mode_catalog.go and dashboard_settings_ui_catalog_test.go. |
| risk.test | high | No engine tests exist yet; new Windows path, symlink/handle, live grant/config and cancellation coverage is required alongside existing catalog/projection guards. |
| risk.security_or_contract | high | Read-only execution and trusted child read reach are security boundaries; fsProtection remains unconditional, stock interpreter limitations remain explicit, and T0 default-off parity is required by (10738), (10775), (10778). |

## Phases

### Phase 1: Core pure-Go pipeline engine, AST/FS guards, 16 core builtins, and MCP/ws-do wiring

Create a dedicated pure-Go package (e.g. `agents-plugin-tool/internal/wsfspipe/`) built on `mvdan.cc/sh/v3@v3.12.0` and wire it into `internal/mcp` and `internal/wsdo`:

#### Literal Tool Surface Contract

```text
MCP tool: ws/fs.pipe (direct under code_mode on/off when enabled; omitted when disabled)
MCP args: { script: string, cwd?: string, timeout_ms?: number, session_key?: string }
MCP success/runtime-failure value: same fixed JSON as ws/do; no format selector
ws/do API: ws.fs_pipe({ script: string, cwd?: string, timeout_ms?: number }): {
  stdout: string;
  stderr: string;
  exit_code: number;
  truncated?: boolean;
  warnings?: string[];
}
```

- Core 16 builtins in Part 1: `cat`, `head`, `tail`, `wc`, `sort`, `uniq`, `cut`, `tr`, `grep`, `find`, `ls`, `stat`, `basename`, `dirname`, `diff`, `xargs` (plus safe read-only POSIX shell plumbing: `echo`, `printf`, `true`, `false`, `[`/`test`, `pwd`, `cd` bound to virtual FS).
- Fix all PoC bypasses and the `fd > 2` pipeline panic (`xargs`/`find` virtual-FS enforcement, symlink re-check on pre-`Stat` and opened handles, AST rejection of writes/redirections/proc-sub/background/eval/source/external commands, Windows `/c/` path normalization prior to `mvdan` `absPath`).
- Expose a clean `ExtensionBuiltin` registration hook so Part 2 (`awk`, `jq`, `sed`) plugs into the same virtual FS, budget, sanitized env, and context-cancellation lifecycle without duplicating plumbing.
- Wire config toggle into `config_registry*.go`, `ws/do` catalog cache-keying, `prepare` eligibility, and `config_transfer_audit_test.go`, taking effect live via config-generation invalidation.
- The settled `fs.pipe.enabled` config key remains opt-in (`false`) and hidden from the rendered v1 Dashboard Settings UI with its catalog row/translations retained by reusing Stage 1's hidden catalog surface (`(10789)=b`); preserve 1:1 parity in `dashboard_settings_ui_catalog_test.go` without exposing a Settings UI row.

- **Part 1 dependency notices:** For mvdan.cc/sh/v3 and each newly introduced transitive Go dependency, import metadata from local dependency caches with `python3 agents-plugin-tool/scripts/generate-third-party-notices.py --import`, regenerate `agents-plugin-tool/third_party/notices/`, `THIRD_PARTY_NOTICES.md` and `agents-plugin-tool/internal/wsdashboard/assets/third-party-notices.md.gz`, then run the same generator with `--check`. Part 1 must pass the existing CI notice gate independently of Part 2.
- **Guard visibility and restricted boundaries:** Follow (10799). Confirm heap overages using the existing bounded GC-confirmation pattern before cancellation; the process-wide sampler can count unrelated daemon activity, so document this false-positive blast radius and expose the cancellation reason. If fs.pipe.enabled cannot resolve, do not admit execution and return a visible config diagnostic using the confirmed (10795)/(10796) failure mapping. Preserve Rig Studio pack-root and routerExplore isolation, and apply the existing split-base refusal for omitted/relative cwd; test those restricted contexts.

#### Admission, Reach and Failure Contracts

- Apply (10791) across the direct MCP listing/dispatch, ws/do catalog/dispatch, all supported harnesses and standalone agentless callers. Make child/read-only launch admission config-dependent: adding a static allowlist entry while disabled would violate the confirmed off-mode parity. Both code_mode states must preserve direct-plus-inner exposure when enabled. Preserve stricter Rig Studio/routerExplore boundaries.
- Under prepare.mode=enforce, include enabled fs.pipe in the baseline file-access bundle per (10792), without a prepare unlock round-trip. Wire its baseline predicate outside !topLevelLead alongside prepare/do per (10803), rather than relying solely on isFSReadTool.
- For hosted read-only/workdir-write children, enforce Stage 1's shared reach independently of fs.read_confinement's off/warn/enforce setting. Bind identity/root/live grants to the authenticated connection per (10786); substituted session keys never widen reach. Leads/full retain their upstream reach exemption; unconditional fsProtection and stricter restricted-connection boundaries still apply.
- Enforce Stage 1 (10784) fail-closed handle/authority/config rules for admitted child pipes. Hide protected enumeration entries unconditionally. Omit escaping non-protected entries with aggregate structured diagnostics per (10785); refuse explicitly requested out-of-reach targets. Internal linked-worktree ignore metadata and exact-file artifact policies remain those of the upstream shared layer.
- Register ExtensionBuiltin(ctx, vfs, stdin, stdout, stderr, budget, argv, env) under the additive (10776)/(10797) clarification; env is sanitized, never inherited host credentials. Part 2 receives arguments and the same VFS/budget/cancellation services.

| failure boundary | response |
|---|---|
| Before execution: invalid schema/args; invalid or split-base cwd; rejected AST or fd greater than 2; authority/config-resolution refusal; pre-open/admission handle-verification failure | MCP isError; throws in ws/do; structured diagnostics for guard refusals |
| Started pipeline: mid-pipeline reach/fsProtection/opened-handle denial; Part 2 sed/jq input/line/pattern/instruction cap; timeout; GC-confirmed process-heap cancellation | Normal fixed JSON with non-zero exit_code and bounded output, plus structured diagnostics |

Use Stage 1's keyed diagnostic data in a separate response block for direct and inner calls. Aggregate distinct diagnostics independently across ws/do calls under existing response budgets, with deduplication and explicit overflow reporting. Do not replace this channel with stderr or warnings[]. Successful and non-zero-exit result values retain the fixed JSON shape.


#### Historical PoC Bypass Inventory

The eight observed vectors, supplied by the lead from the historical spike, are the explicit regression inventory for this phase:

1. Process-substitution FIFO access through `<(...)` / `>(...)`.
2. Host stat/access calls from `[` / `test` permission checks.
3. Physical-path and symlink escapes, including Windows `/c/` normalization before mvdan `absPath`.
4. Host `PATH` lookup resolving or spawning external OS binaries.
5. `read -s` accessing the daemon's host stdin/tty pipe.
6. Tilde `~user` expansion performing host user/passwd lookup.
7. `Go.Sed` direct file I/O; retire that path by using only the custom read-only sed in Part 2 (pending 261230-feat-ws-fs-pipe-awk-jq-sed-and-release-gates).
8. Exec/open/stat/readdir handler fallthrough to host OS defaults.

Also prevalidate and reject descriptors greater than 2 before execution: the historical `echo x >&7 | cat` case returned exit code 2 then triggered an unrecoverable interpreter goroutine panic. Re-audit parser/AST rejection when upgrading mvdan/sh. Exercise vectors 1-6 and 8 plus that panic regression in Part 1; Part 2 owns vector 7 and mixed-language regressions. Reject or virtualize host-sensitive expansion/handler paths consistently with (10775), without invoking host user lookup or OS fallback.

#### Verification

- Assert enabled prepare baseline access for top-level leads and hosted children explicitly; retain the existing enforce display-latch regression. Distinguish non-latched live listing toggle checks from fresh-connection enabled/disabled listing checks under prepare=enforce, and verify the live execution/admission toggle in both contexts.
- Assert both code_mode states, every supported harness and agentless caller, enabled direct-plus-inner exposure, disabled byte-for-byte catalog/listing/child-launch allowlist parity, prepare=enforce baseline access without unlock, optional session_key injection and fixed direct/inner JSON parity. Cross Stage 1 off/warn/enforce with child read-only/workdir-write always-enforcement, lead/full exemption, substituted keys, live grants/revocation and non-protected enumeration skips with aggregate diagnostics.
- Assert each (10795) matrix row before execution and after pipeline start: isError/throw versus a normal non-zero-exit result; include mid-stream opened-handle denial, caps and cancellation. Assert separate structured diagnostics across multiple ws/do calls, independent of stderr/warnings[], with deduplication and explicit budget overflow. Verify argv and sanitized env reach all hook consumers without host environment leakage.
- Verify Part 1 notice metadata and both generated outputs with `python3 agents-plugin-tool/scripts/generate-third-party-notices.py --check` before Part 2 lands. Add targeted cases for config-resolution failure, GC-confirmed heap cancellation with an observable reason, Rig Studio/routerExplore isolation and split-base omitted/relative cwd refusal; failure transport follows (10795)/(10796).
- Unit + `-race` tests covering: all 16 core builtins, pipeline composition, every rejected AST/runtime construct (including `fd > 2`, output redirects, `eval`/`source`, proc-sub, external commands), Part 1 PoC bypass vectors 1-6 and 8 plus the fd-greater-than-2 panic regression and symlink escapes (vector 7 belongs to Part 2), `fsProtection` hiding on enumeration + bounded error on direct open, Stage 1 `read-only`/`workdir-write` reach + `agent.grant extra_paths` live grant/revoke, Windows `/c/` path normalization (`stat`/`cd`), output/input/open-file/timeout budget enforcement, config toggle `off -> on -> off` live visibility on direct `tools/list` and `ws/do`, and `config-settings-ui.md` / `testing.md` / `config_transfer_audit_test.go` parity guards.

### Result (41f2740557) - 2026-12-31

Implemented a read-only pipeline engine with stock mvdan/sh v3.12.0, a guarded shell subset, 16 commands and the Part 2 extension interface. The virtual filesystem and invocation budgets cover concurrent stages. The heap watchdog confirms growth after GC and can cancel a legitimate invocation when unrelated daemon allocations raise the process heap.

Added direct `ws/fs.pipe` and inner `ws.fs_pipe` in both code modes, configuration, hidden Settings metadata, worker launch and approvals, generated definitions, locales and dependency notices. The default remains off, recorded as T0 in compatibility row #155. Hosted read-only and workdir-write children always enforce Stage 1 reach, even when ordinary read confinement is off or warn. Pre-execution refusals use MCP errors or inner throws. Runtime failures preserve the JSON result and separate keyed diagnostics.

Under (10791), the launch allowlist limits live admission. Workers launched without the tool require relaunch to add it. Ordinary workers launched with it honor live on → off → on changes, and unrestricted leads and standalone callers honor off → on → off. Prepare enforcement retains its display snapshot while execution resolves live configuration. Restricted profiles retain their smaller lists.

Verified Part 1 bypass vectors 1–6 and 8, the descriptor panic regression, command composition, limits, cancellation, live grant revocation, launch and prepare admission, direct and inner diagnostics, settings, transfer, i18n, static guards, generated surfaces, notices and package assets. The disabled projection matched all 36 Stage 1 baseline combinations byte for byte. Targeted race runs covered the engine, launch and MCP. Native Windows covered the engine and adapter. Go vet passed for Linux, Darwin and Windows.

Four independent reviews covered `a56fb14082..49371568d8`. The correctness repair gives whole-line selection precedence for `grep -wx`, including fixed strings. The new regression failed before the fix. The repair passed focused race tests (46), the full engine suite (517), both static guards and three-target vet with no skips or warnings. Independent correctness review of `49371568d8..41f2740557` closed the finding. The lead deferred optional path and reason helper reuse to follow-up. Part 2 owns the three extensions and vector 7.
