---
title: "로컬 exec.locked 얇은 SSH 점유 방지 문구 보강 및 비차단 lock_notice 경고"
---

# Local exec.locked thin-SSH guard: shipped wording and non-blocking lock_notice advisory

## Background

Dogfood incident (2026-12-21): an `ops-runner:medium` worker held a local `ws/exec.locked` slot (`profile` omitted) for about 61 minutes across two calls while running a thin local `ssh` client waiting on remote Docker pulls and large downloads on another server. Local CPU, RAM, and disk usage stayed at 0%, and the held local lock blocked local builds and tests on the host.

Root cause in the shipped surfaces: the `ws/exec.locked`, `ws/exec.shell`, and `ws/exec.run` descriptions, the harness shell preambles, `ops-runner.md`, and `exec-locked-setup.md` said "heavy jobs" without specifying local CPU/RAM/disk contention or clarifying that thin clients waiting on another host belong on `exec.shell` / `exec.run`. A host-local machine note mitigation was already applied separately; this ticket fixes the shipped surfaces and adds a runtime guard.

## Decisions

- **Scope (decision (6396)=a):** Land BOTH (1) shipped prompt / tool-description / playbook wording clarity defining `exec.locked` as local or profile-offloaded CPU/RAM/disk-heavy work (not thin remote-wait clients such as plain `ssh`, `curl`, or remote monitors), AND (2) a non-blocking runtime `lock_notice` advisory when local `exec.locked` (`profile == ""`) is invoked with a plain `ssh` / `ssh.exe` client.
  - Rejected: wording-only. It misses runtime call-time drift when prompts are overridden or overlooked.
  - Rejected: hard refusal of local `ssh`. It risks breaking rare intentional lock-around-ssh edge cases.
- **Prose and notice wording (decision (6397)=a):** The owner-approved verbatim English prose below applies across all shipped surfaces and the runtime `lock_notice`. Shipped text stays downstream-neutral: no `lane`, `w5090`, `libhbs`, `devenv`, `agents-plugin-`, internal host name, or ticket stem leaks. Respect the `agents-plugin-tool/internal/mcp/tool_catalog_test.go` byte caps and preserve all test-pinned substrings.
- **Compatibility: T0 (transparent, additive).** Verified against `ai-docs/manuals/release-compatibility.md`:
  - Tool-description wording edits change no wire schema, tool names, or arguments.
  - The runtime `lock_notice` reuses the existing `LockSpec.Notice` -> `row.LockNotice` -> SQLite `lock_notice TEXT` column (`agents-plugin-tool/internal/execjob/hosted_store.go:77`) -> `lock_notice:` reply line (`agents-plugin-tool/internal/mcp/server_exec_locked.go:258-260`, documented as reply line 11 in `ai-docs/manuals/ws-mcp.md:3763`), async completion notice (`agents-plugin-tool/internal/execjob/hosted_notice.go:118`), and HUD (`frontend/src/exec-hud-model.ts:37`). Zero schema or wire changes; old callers ignore the extra text.

## Constraints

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
Local or profile-offloaded CPU/RAM/disk-heavy jobs only (builds, tests, heavy installs). Use exec.shell or exec.run for light commands and thin clients waiting on another host (plain ssh, curl, remote monitors). Choose cmd (Bash on any OS) or exe with args. SSH profile (exec.lock_profiles) required for sync, fetch or hold (remote slot, local run). Pass sync_dirs to upload changes. Hold forbids sync, fetch and job_breakaway. See ws/doc for limits.
```

`exec.locked` `@brief` (line 120):

```text
Queue CPU/RAM/disk-heavy jobs. Use exec.shell or exec.run for light work or thin ssh waits.
```

`exec.shell` `@wireDesc` (line 41):

```text
Run Bash via cmd (default for light commands and thin remote waits like ssh). profile enables unlocked/no-sync remote inspection (existing workspace; CPU breaker); writes need authority. Local/offloaded heavy builds or tests: exec.locked. Async completion wakes you; end your turn without polling. Windows Git Bash rewrites /flag args unless MSYS_NO_PATHCONV=1 or exec.run; read-only launches disable conversion.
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

Implement a pure helper following the `internal/wslock/breakaway_notice.go` precedent (for example `ThinSSHPayloadNotice` in `internal/wslock/` or `internal/execjob/`; no filesystem probing and no process start) and wire it into the local (`profile == ""`) launch branch of `prepareLock` in `agents-plugin-tool/internal/execjob/hosted_lock.go:151-173` before `notices` is joined into `spec.Notice`, so it prepends/merges cleanly via the existing `"; "` join / `mergeLockNotice` (`hosted_lock.go:352-365`).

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
