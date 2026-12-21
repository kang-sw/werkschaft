---
title: "로컬 exec.locked 얇은 SSH 점유 방지 문구 보강 및 비차단 lock_notice 경고"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 6e0a043599835b7a
sage-review-completeness-reviewed: 6e0a043599835b7a
completed: 2026-12-21
---

# Local exec.locked thin-SSH guard: shipped wording and non-blocking lock_notice advisory

## Background

Owner-reported dogfood incident (2026-12-21; historical duration and utilization telemetry are not available in this tree): an `ops-runner:medium` worker held a local `ws/exec.locked` slot (`profile` omitted) for about 61 minutes across two calls while running a thin local `ssh` client waiting on remote Docker pulls and large downloads on another server. Local CPU, RAM, and disk usage stayed at 0%, and the held local lock blocked local builds and tests on the host.

The shipped tool descriptions and harness shell preambles use broad heavy-work guidance, while `exec-locked-setup.md` describes "heavy builds, tests, and contending jobs"; none of those cited passages distinguishes thin remote waits from local CPU/RAM/disk contention (`agents-plugin-tool/internal/mcp/toolsot/02_execution.d.ts#L41-L43`, `#L81-L83`, `#L117-L120`; `agents-plugin-tool/internal/werk/agent.go#L1158`; `agents-plugin-wsflow/rsrc/exec-locked-setup.md#L3`). `ops-runner.md` contains no heavy-job selection rule at present (`agents-plugin-wsflow/rsrc/ops-runner/ops-runner.md#L17-L41`). A host-local machine note mitigation was already applied separately; this ticket fixes the shipped surfaces and adds a runtime guard.

## Decisions

- **Scope (decision (6396)=a):** Land BOTH (1) shipped prompt / tool-description / playbook wording clarity defining `exec.locked` as local or profile-offloaded CPU/RAM/disk-heavy work (not thin remote-wait clients such as plain `ssh`, `curl`, or remote monitors), AND (2) a non-blocking runtime `lock_notice` advisory when local `exec.locked` (`profile == ""`) is invoked with a plain `ssh` / `ssh.exe` client.
  - Rejected: wording-only. It misses runtime call-time drift when prompts are overridden or overlooked.
  - Rejected: hard refusal of local `ssh`. It risks breaking rare intentional lock-around-ssh edge cases.
- **Prose and notice wording (decision (6397)=a, reconfirmed after schema-cap review):** The owner-approved verbatim English prose below applies across all shipped surfaces and the runtime `lock_notice`. Shipped text stays downstream-neutral: no `lane`, `w5090`, `libhbs`, `devenv`, `agents-plugin-`, internal host name, or ticket stem leaks. Respect the `agents-plugin-tool/internal/mcp/tool_catalog_test.go` byte caps and preserve all test-pinned substrings. Owner approved replacing only the exec.shell and exec.locked @wireDesc blocks with the compact verbatim strings below: 329 B / 1427 B total for shell and 337 B / 1431 B total for locked, within the 1450 B schema cap (`tool_schema_size_test.go:16-21`). All other approved prose remains verbatim unchanged.
  - Rejected: retaining the 412 B / 450 B descriptions and trimming inputSchema property descriptions (option b); Owner selected the two compact wire descriptions instead. Raising the cap would not resolve the documented agy drop threshold.
- **Compatibility: T0 (transparent, additive).** Verified against `ai-docs/manuals/release-compatibility.md`:
  - Tool-description wording edits change no wire schema, tool names, or arguments.
  - The runtime `lock_notice` reuses the existing `LockSpec.Notice` -> `row.LockNotice` -> SQLite `lock_notice TEXT` column (`agents-plugin-tool/internal/execjob/hosted_store.go:77`) -> `lock_notice:` reply line (`agents-plugin-tool/internal/mcp/server_exec_locked.go:258-260`, documented as reply line 11 in `ai-docs/manuals/ws-mcp.md:3763`), async completion notice (`agents-plugin-tool/internal/execjob/hosted_notice.go:118`), and HUD (`agents-plugin-tool/frontend/src/exec-hud-model.ts:37`). Zero schema or wire changes; old callers ignore the extra text.

- **Detector placement (6400), technical, auto-confirmed from the populator decision gap:** Use a package-private `thinSSHPayloadNotice` helper in `internal/execjob/hosted_thin_ssh_notice.go`, with pure detector tests in `hosted_thin_ssh_notice_test.go` and hosted-launch assertions in the existing execjob integration suite. Keep request interpretation next to its sole hosted caller; the wslock helper is a purity precedent, not a required API boundary. Rejected: exporting a new helper from `internal/wslock`, which would enlarge its API for a single hosted request consumer.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/, agents-plugin-wsflow/skills/, agents-plugin-tool/internal/wsdoc/conventions/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- Manuals that govern the touched trees:
  - `agents-plugin-wsflow/`, `agents-plugin-tool/` -> `ai-docs/manuals/shipped-surface-boundary.md`
  - `agents-plugin-wsflow/rsrc/`, `agents-plugin-wsflow/skills/`, `agents-plugin-tool/internal/wsdoc/conventions/` -> `ai-docs/manuals/skill-authoring.md`
  - `agents-plugin-wsflow/` -> `ai-docs/manuals/wsflow-mirroring.md`
  - `agents-plugin-tool/internal/mcp/` -> `ai-docs/manuals/ws-mcp.md`
  - `agents-plugin-tool/internal/` -> `ai-docs/manuals/release-compatibility.md`
  - `agents-plugin-tool/` -> `ai-docs/manuals/performance.md`
  - `agents-plugin-tool/` -> `ai-docs/manuals/testing.md`
- Wording updates, regenerations, the runtime thin-SSH `lock_notice` guard, unit/integration tests, and the `ws-mcp.md` update ship together as this single Phase 1.
- Do not edit the read-only harness shell preamble at `agents-plugin-tool/internal/werk/agent.go:1153`; it is pinned by `agents-plugin-tool/internal/werk/agent_test.go:809-811`.
- Leave the `exec.shell` and `exec.run` `@brief` lines unchanged (0 B catalog delta).
- Read-only workers remain gated by the existing allowlist unchanged.

## Prior Art

- `agents-plugin-tool/internal/wslock/breakaway_notice.go` is the precedent for a pure advisory helper: it takes the payload shape and returns a `wslock: ...` notice string without probing the filesystem or starting a process.
- `agents-plugin-tool/internal/execjob/hosted_lock.go:350-365` `mergeLockNotice` and the `"; "` join at `hosted_lock.go:171` define how runtime notices combine into `LockSpec.Notice` without duplicating `"; "`-joined segments.

## Prior Decisions

- 261216-feat-exec-locked-exclusive-yield-and-wait-nudge (2026-12-17, commit): "Ticket: 261216-feat-exec-locked-exclusive-yield-and-wait-nudge (strict T0, zero MCP schema/HostedJobRow/wslockremote wire changes)." — bearing: constrains
- 261214-bug-exec-locked-empty-sync-dirs-guard (2026-12-14, Result): "Hosted runs show the notice in both `lock_notice:` and the controller stderr line. This follows the `noticeHostedLockSyncDriver` precedent." — bearing: supports
- 261208-feat-ws-exec-locked-wave2a-nslots-qos-priority-and-job-compat (2026-12-08, commit): "Use target-host profiles as capacity/QoS source of truth and additive SQLite columns for T0 hosted-row readers." — bearing: constrains
- 261207-feat-ws-exec-locked-folder-queue-ssh-and-queue-ui (2026-12-07, commit): "Authorize and approve the original payload before wrapping only the spawn argv." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names toolsot/02_execution.d.ts, hosted_lock.go, harness instructions, shipped resources, generated artifacts, and ws-mcp.md. |
| scope.surface | public-interface | Shipped exec.locked/shell/run descriptions and agent instructions; existing lock_notice reply text. |
| scope.new_public_symbol | no | Decision (6400) keeps the helper package-private in execjob; no new MCP tool is planned. |
| scope.new_type_contract | no | Phase 1 reuses HostedLaunch, LockSpec.Notice and HostedJobRow.LockNotice; no new wire/store type is planned. |
| scope.test_surface | new-files | Decision (6400) adds hosted_thin_ssh_notice_test.go; existing catalog, golden, and hosted launch tests also apply. |
| complexity.reuse_points | confirmed | wslock/breakaway_notice.go#L5-L18 pure helper precedent; execjob/hosted_lock.go#L151-L173 notice assembly and #L350-L365 mergeLockNotice. |
| complexity.side_effect_risk | moderate | Launch-path detection adds user-visible advisory text; profile and hold exclusions must preserve execution and existing notices. |
| risk.correctness | moderate | Conservative shell token and heredoc handling must avoid compound-script and substring false positives across Windows/POSIX argv. |
| risk.fit | moderate | Approved wording spans multiple harnesses and shipped resources with pinned strings and catalog byte caps. |
| risk.test | moderate | Detector matrix and hosted-launch integration are required; existing static guards constrain new test waits. |
| risk.security_or_contract | moderate | Read-only authorization must remain unchanged; existing notice storage/replies are reused without schema changes under the recorded T0 decision. |

## Phases

### Phase 1: Shipped wording, regeneration, and non-blocking thin-SSH lock_notice guard

#### 1. Tool descriptions (`agents-plugin-tool/internal/mcp/toolsot/02_execution.d.ts`)

Regenerate via `go generate ./internal/mcp` -> `tools_generated.go`, and regenerate `internal/mcp/testdata/tools_golden.json` via `WS_REGEN_TOOLS_GOLDEN=1 go test ./internal/mcp -run '^TestToolsGoldenParity$'`.

`exec.locked` doc comment (line 117):

```text
Run one CPU/RAM/disk-heavy command under a local or remote lock. Do not wrap thin local clients waiting on another host (plain ssh, curl, remote monitors) in a local lock; run them with exec.shell or exec.run instead. The text reply includes exec_id and lock_state. Use exec.stop to cancel. Async completion wakes you, so end your turn without polling.
```

`exec.locked` `@wireDesc` (line 118):

```text
Local/profile-offloaded heavy jobs only (builds, tests, installs). Use exec.shell/exec.run for light commands or thin remote waits (ssh, curl). Pass cmd (Bash) or exe+args. SSH profile (exec.lock_profiles) required for sync, fetch, or hold (remote slot, local run); sync_dirs uploads. Hold forbids sync, fetch, job_breakaway. See ws/doc.
```

`exec.locked` `@brief` (line 120):

```text
Queue CPU/RAM/disk-heavy jobs. Use exec.shell or exec.run for light work or thin ssh waits.
```

`exec.shell` `@wireDesc` (line 41):

```text
Run Bash via cmd (default for light work and thin ssh/remote waits). profile: unlocked/no-sync remote inspect (existing workspace; CPU breaker); writes need authority. Heavy builds/tests: exec.locked. Async wakes you; do not poll. Windows Git Bash rewrites /flag args unless MSYS_NO_PATHCONV=1 or exec.run; read-only disables it.
```

`exec.run` `@wireDesc` (line 81):

```text
Run exe and args (default for light commands and thin remote waits like ssh). Optional profile: unlocked/no-sync remote inspection (relative cwd: existing remote workspace) with CPU circuit breaker; write authority required. Local/offloaded heavy builds or tests: exec.locked. Async completion wakes you; end your turn without polling.
```

The `exec.shell` and `exec.run` `@brief` lines stay unchanged.

#### 2. Harness shell preambles

`agents-plugin-tool/internal/werk/agent.go:1158` (workdir-write/full branch; leave read-only line 1153 untouched):

```text
Run shell commands with the ws exec tools (exec_shell, exec_run), including thin clients waiting on another host (ssh, curl); use exec_locked only for CPU/RAM/disk-heavy builds, tests, and installs, optionally setting profile from configured exec.lock_profiles for remote offload; read and change files with the file tools.
```

`agents-plugin-tool/internal/wsagent/instructions/agent-worker-werk.md:3`:

```text
Run shell commands with the ws exec tools (exec_shell, exec_run), including thin clients waiting on another host (ssh, curl); use exec_locked only for CPU/RAM/disk-heavy builds, tests, and installs, optionally setting profile from configured exec.lock_profiles for remote offload; a job that outlives its call reports its completion to you as a message.
```

`agents-plugin-tool/internal/wsagent/agy.go:171` (`agyExecCutoverInstruction`): replace only the exec-selection sentence, keeping the rest of the string intact including `exec.lock_profiles`:

```text
Run commands with the ws exec tools instead: `exec_shell` (cmd: one shell line) or `exec_run` (exe and args, no shell), including thin clients waiting on another host (ssh, curl); use `exec_locked` only for CPU/RAM/disk-heavy builds, tests, and installs, optionally setting `profile` from configured `exec.lock_profiles` for remote offload.
```

`agents-plugin-tool/internal/wsagent/exec_cutover.go:542` (`execCutoverContinuation`): replace the first sentence only, keeping pinned substrings intact:

```text
Continue and complete the previous turn's task immediately, using `exec_shell` or `exec_run` for commands (including thin remote waits like ssh) and `exec_locked` only for CPU/RAM/disk-heavy work.
```

#### 3. Shipped playbook, infra doc, manifest, and manual

`agents-plugin-wsflow/rsrc/ops-runner/ops-runner.md`: add one bullet immediately after the first bullet:

```markdown
- Default to `exec.shell` or `exec.run` for ordinary commands and thin local clients waiting on another host (for example, plain `ssh`, `curl`, or remote polling). Use `exec.locked` only for CPU/RAM/disk-heavy builds, tests, installs, or configured remote-profile offload; never hold a local lock slot while waiting on remote-only work.
```

`agents-plugin-wsflow/rsrc/exec-locked-setup.md:3`: replace the intro so it begins as follows, keeping the rest of line 3 unchanged:

```markdown
`exec.locked` serializes CPU/RAM/disk-heavy builds, tests, and locally contending jobs through a per-host lock pool. Do not wrap thin local clients waiting on another host (for example, plain `ssh`, `curl`, or remote monitors) in a local lock; run those with `exec.shell` or `exec.run` (or detach on the remote host). Every MCP `exec.locked` call runs in the `default` pool; ...
```

Regenerate `agents-plugin-wsflow/rsrc/manifest.json` via `WS_REGEN_MANIFEST=1 go test ./internal/wsrsrc -run TestRegenerateShippedManifest`.

`ai-docs/manuals/ws-mcp.md` (Locked Execution section, around lines 3728-3765): document that local `exec.locked` is for local CPU/RAM/disk-heavy work, and note the T0 additive thin-SSH `lock_notice` advisory emitted when `profile` is omitted.

#### 4. Runtime non-blocking thin-SSH `lock_notice` guard (T0 additive)

Implement the package-private `thinSSHPayloadNotice` helper in `internal/execjob/hosted_thin_ssh_notice.go` following the purity precedent of `internal/wslock/breakaway_notice.go` (decision (6400); no filesystem probing and no process start) and wire it into the local (`profile == ""`) launch branch of `prepareLock` in `agents-plugin-tool/internal/execjob/hosted_lock.go:151-173` before `notices` is joined into `spec.Notice`, so it prepends/merges cleanly via the existing `"; "` join / `mergeLockNotice` (`hosted_lock.go:352-365`).

Exact notice text:

```text
wslock: local exec.locked invoked with a plain ssh client; holding a local lock slot while waiting on remote-only work blocks local builds and tests without protecting the remote host. Use exec.shell or exec.run (or detach remotely) for thin SSH waits, or pass a configured profile in exec.lock_profiles for managed remote offload.
```

Detection rules and edge cases (strictly non-blocking, high-precision, zero false positives on remote profiles or substrings):

- Trigger ONLY when `profile == ""` (local lock). NEVER fire when `profile != ""` or when `mode == "hold"`, where SSH is the managed transport.
- Direct `exe:` mode (`req.Argv`): normalize the basename of `argv[0]` (lowercase, split on `\\` and `/`, take the last segment); match only `"ssh"` or `"ssh.exe"` (handles `C:\\Windows\\System32\\OpenSSH\\ssh.exe`, `/usr/bin/ssh`, `ssh`).
- Shell `cmd:` mode (`req.Command`): inspect command tokens conservatively. Skip leading whitespace, blank lines, comments, and optional leading `KEY=VAL` env assignments and an optional `exec` / `command` prefix; match when the leading executable token (basename normalized as above) is `ssh` or `ssh.exe`. Do NOT match arbitrary substrings such as `git -c core.sshCommand=ssh`, `make SSH=ssh`, or comments.
- Single-command vs compound shell: precision takes priority over warning coverage. Trigger on a plain `ssh` command line, including the multiline heredoc form used in the incident (`ssh host 'bash -se' <<'REMOTE' ... REMOTE`), where the heredoc body is not inspected. Do not trigger when local commands are chained with top-level `&&`, `||`, or `;` around or after the `ssh` segment, and never trigger on mixed scripts containing local build steps (for example `go test ./... && echo ssh`).
- Read-only workers remain gated by the existing allowlist unchanged.

#### 5. Verification

Run the Go regeneration and test commands below from `agents-plugin-tool/` (module-relative package paths; generator: `agents-plugin-tool/internal/mcp/server_schemas.go#L6`).

Regeneration gates:

```bash
go generate ./internal/mcp
WS_REGEN_TOOLS_GOLDEN=1 go test ./internal/mcp -run '^TestToolsGoldenParity$'
WS_REGEN_MANIFEST=1 go test ./internal/wsrsrc -run TestRegenerateShippedManifest
```

Targeted and contract tests:

```bash
go test ./internal/mcp -run 'TestToolsGoldenParity|TestToolsGeneratedFreshness|TestToolCatalogTiersAndBudget|TestExecLocked'
go test ./internal/wslock ./internal/execjob ./internal/werk ./internal/wsagent ./internal/wsdoc ./internal/wsrsrc
# run TestTestwaitRatchet and TestWindowsTestStaticGuards from the packages defined in ai-docs/manuals/testing.md
```

New unit tests for the thin-SSH detector must cover:

- Positive: `exe: "ssh"`; `exe: "ssh.exe"`; `exe: "C:\\Windows\\System32\\OpenSSH\\ssh.exe"`; `exe: "/usr/bin/ssh"`; `cmd: "ssh host 'cmd'"`; `cmd: "ssh host 'bash -se' <<'REMOTE'\necho hi\nREMOTE"`; `cmd: "FOO=1 ssh -o ServerAliveInterval=30 host"`.
- Negative: `git -c core.sshCommand=ssh`; `make SSH=ssh`; comment `# ssh`; compound local build `go test ./... && echo ssh`; remote `profile != ""`.

Hosted local `exec.locked` integration test: verify `lock_notice:` appears on the launch reply with the advisory text, execution is not blocked, and the notice does not fire when `profile != ""`.

Static guards: `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` pass (new tests follow `ai-docs/manuals/testing.md`).

### Result (e5e0a9cb) - 2026-12-21

Phase 1 landed in two commits on `impl/develop/dork-bok-judo`:

- `6bf6584c` — shipped wording across `02_execution.d.ts` (exec.shell/exec.run doc comments in place, exec.locked doc + `@wireDesc` + `@brief`), werk preamble (workdir-write/full line only), wsagent worker instructions, agy exec-cutover instruction (exec-selection sentence only) and continuation (first sentence only), ops-runner bullet, exec-locked-setup intro, and the ws-mcp Locked Execution note; regenerated `tools_generated.go`, `tools_golden.json`, and wsflow `manifest.json`. Runtime: package-private `thinSSHPayloadNotice` in `internal/execjob/hosted_thin_ssh_notice.go` wired into the local branch of `prepareLock` (`hosted_lock.go`), prepending the exact non-blocking `lock_notice` advisory to the existing `; `-joined notices. Detector: profile/hold gated, argv basename `ssh`/`ssh.exe`, or shell first word after blank/comment lines, `KEY=VAL` assignments, and an `exec`/`command` prefix, with top-level `&&`/`||`/`;` suppression.
- `e5e0a9cb` — Round 1 correctness repair: later executable lines (including after a heredoc terminator) suppress the advisory while heredoc bodies stay uninspected; heredoc test body now carries `&&`/`;`/`||`.

Verification: `go generate ./internal/mcp`, `WS_REGEN_TOOLS_GOLDEN=1` golden regen, and `WS_REGEN_MANIFEST=1` manifest regen pass. `TestThinSSHPayloadNotice|TestHostedLocalThinSSHLockNotice` pass (including spawn-not-blocked, stored-row, and remote-profile host assertions); full `./internal/execjob` passes. `./internal/mcp` targeted tests pass (`TestToolsGoldenParity`, `TestToolsGeneratedFreshness`, `TestToolCatalogTiersAndBudget`, `TestExecLocked`, `TestListedToolSchemasFitByteCap` — exec.shell 1427 B / exec.run 1387 B / exec.locked 1431 B under the 1450 B cap — and `TestExecAsyncTurnEndContract`). `./internal/wstestutil` `TestTestwaitRatchet|TestWindowsTestStaticGuards` pass. Package run `./internal/wslock ./internal/execjob ./internal/werk ./internal/wsagent ./internal/wsdoc ./internal/wsrsrc`: all pass except two wsagent tests that fail only under parallel package load and pass in isolation (`TestEphemeralPoolReclaimsWarmTurn`, `TestArchivedLeadMailDeferringPredicateStaysFalse`). `TestAllToolSchemasFitByteCapRatchet` fails only on pre-existing `studio.capture` 2608 B, untouched and disjoint from this diff.

Decisions: the `exec.shell` async pin in `exec_turn_end_test.go` was updated to the owner-approved compact wording (`Async wakes you; do not poll`) because the verbatim 329 B description cannot also carry the long pinned phrases under the 1450 B cap; exec.run keeps the pinned long form. Full 4-lens review ran Round 1 (correctness Important + test Minor repaired above) and Round 2 (fit/test/performance clean; correctness reports one remaining Important for the escaped heredoc delimiter form `<<\REMOTE`, recorded as unresolved for the lead's uncapped large handler rather than a third synthetic-edge round).
