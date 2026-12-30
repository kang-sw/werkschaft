---
title: macOS bash 3.2 구문 오류 exit 0 마스킹 방어 (사전 구문 검사 가드)
---

# macOS bash 3.2 Syntax Error Exit-0 Masking Guard

## Background

Dogfood #649 surfaced a macOS-specific failure mode: Apple's bundled GNU Bash 3.2 (`/bin/bash`) can mask certain syntax errors (such as Bash 4+ constructs or malformed scripts executed under `-c`) with exit status `0` instead of returning non-zero exit code `2`, silently turning broken shell commands into false successes.

Current shell-launch audit (`origin/develop` / `4d7437a75d16`) established:
- Modern hosted `exec.shell`, read-only hosted shell (`readonly_policy.go`), local `exec.locked` (`cmd` without remote profile), `exec.locked` `mode: hold` (`server_exec_locked.go`), dashboard composer (`composer_exec.go`), and hosted legacy explicit `shell: bash` all converge in `Hosted.launchForPlatform` (`hosted_launch.go`), which resolves `bash` via the job/session `PATH` (`wsgit.LookPathEnv` / `wsexec/lookpath.go`) and skips local executable lookup when `remotePayload == true`.
- Legacy file-backed `exec.shell` executes through a separate path, `execjob.Store.Launch` (`execjob.go`), where default POSIX shell is `/bin/sh` and explicit `shell: bash` invokes local `bash`.
- Remote `exec.locked` `run`/`probe` launches (`profile` set, non-`hold`) mark `remotePayload == true` and must never be syntax-checked against the local Darwin Bash 3.2 binary.
- `agents-plugin-tool/go.mod` has no `mvdan.cc/sh/v3` dependency, and `parseReadOnlyLine` in `readonly_policy.go` is intentionally restricted to read-only subsets and is not a general Bash tokenizer.

## Decisions

- **(10537) [confirmed 2026-12-30] Darwin Bash 3.x-only `bash -n` pre-parse guard with `shopt` exemption (T0):** Add a pre-execution `bash -n` syntax check gated exclusively to `runtime.GOOS == "darwin"` when the resolved local shell is GNU Bash major version `< 4`, with an exemption for commands that invoke `shopt` (e.g., `shopt -s extglob`) so parser-altering `shopt` scripts are not falsely rejected. Classify as T0 transparent internal launch behavior.
  - Rejected: Running `bash -n` unconditionally on Linux/Windows or Bash 4+/5+ (unnecessary per-command spawn overhead where the Bash 3.2 exit-0 bug does not occur).
  - Rejected: Changing the default shell away from `bash` or requiring users to install Homebrew Bash (breaks expected shell environment and adds external setup prerequisites).

- **(10581) [confirmed 2026-12-30] Shared precheck seam & cached Bash version probe:** Place a single shared helper (e.g., `precheckDarwinBash32` in `agents-plugin-tool/internal/execjob/`) at BOTH local shell launch seams — (1) `Hosted.launchForPlatform` (`hosted_launch.go`) after `!remotePayload` classification and local executable resolution (before approval/holder spawn), covering modern `exec.shell`, read-only shell, local `exec.locked cmd`, `exec.locked mode: hold`, composer, and hosted legacy explicit `shell: bash`, AND (2) `execjob.Store.Launch` (`execjob.go`) after local shell resolution and before `cmd.Start` for legacy file-backed explicit `shell: bash` — over duplicating guards across `server_exec_hosted.go`, `server_exec_locked.go`, and `composer_exec.go`.
  - Resolve `bash` from the job/session `PATH` (never hardcode `/bin/bash`). Probe `[resolvedBash, "--version"]` once per resolved executable path plus file stat identity (mtime/size/inode where available) with a ~500 ms timeout and cache the parsed major version behind a concurrency-safe cache (`sync.Map`/mutex). Return a clear launch error if version probing fails rather than masking it. Skip the guard whenever `runtime.GOOS != "darwin"`, `remotePayload == true`, the resolved executable is not bash (`zsh`, `sh`, `/bin/sh`), or parsed major version `>= 4` (e.g., Homebrew Bash 5).
  - Reason: Avoids per-command version-probe spawns (`performance.md`), honors user/job `PATH` overrides (Homebrew Bash 5 skips automatically), covers every local Darwin bash entry point consistently, and strictly isolates remote profile payloads.
  - Rejected: Duplicating the guard separately across `server_exec_hosted.go`, `server_exec_locked.go`, and `composer_exec.go` instead of using the two shared local launch seams.
  - Rejected: Probing Bash's version for every command or hardcoding `/bin/bash` instead of caching by resolved executable identity and honoring the job/session `PATH`.
  - Rejected: Applying the precheck to remote payloads, non-Darwin hosts, non-Bash shells, or Bash major versions `>= 4`.

- **(10582) [confirmed 2026-12-30] Pre-spawn syntax failure contract & conservative `shopt` scanner:** For Bash `< 4` on Darwin, run `[resolvedBash, "--noprofile", "--norc", "-n", "-c", cmd]` (falling back to `[resolvedBash, "--noprofile", "--norc", "-n"]` with exact `cmd` on stdin when `len(cmd)` exceeds an argv-size threshold) with closed, noninteractive stdin (never inheriting caller `stdin` or `stdin_open`), preserving multiline scripts and heredocs verbatim without requoting. On non-zero exit, abort before holder spawn and return a launch error preserving the numeric exit code and verbatim stderr:
    ```text
    exec.shell: bash -n failed (exit <code>): <verbatim stderr>
    ```
    over spawning a holder process or synthesizing a completed job row.
  - Detect command-position `shopt` using a small, conservative shell-aware scanner in `internal/execjob/` that skips comments, single/double quotes, backslash escapes, and heredoc bodies, matching `shopt` only as a command word after command separators/operators and valid `VAR=value` assignment prefixes (and conservatively exempting/skipping the precheck when tokenization is uncertain), over naive `strings.Contains(cmd, "shopt")` or adding a new third-party shell parser dependency (`mvdan.cc/sh/v3`).
  - Reason: Delivers immediate actionable diagnostics on the existing `toolTextResponse` error path with zero MCP schema/wire changes (T0), avoids false exemptions from comments/strings/heredocs while preventing false rejections on `shopt -s extglob`, and avoids expanding `go.mod`.
  - Rejected: Spawning a holder process or synthesizing a completed job row before reporting a `bash -n` failure.
  - Rejected: Using naive `strings.Contains(cmd, "shopt")` matching or adding a third-party full shell parser dependency instead of the conservative scanner.
  - Rejected: Inheriting caller `stdin` or `stdin_open`, requoting the payload, or dropping the oversized-script stdin fallback.

- **(10583) [confirmed 2026-12-30] Ticket placement and T0 compatibility posture:** Track as standalone bug ticket `ai-docs/tickets/todo/261230-bug-darwin-bash32-syntax-precheck.md` (T0 transparent internal launch refusal; no MCP schema, wire field, or durable store change and no compatibility-ledger row required), promoted locally to `ready/` on Office PC before Home Mac implementation handoff per standing workflow split.
  - Rejected: Treating this internal launch refusal as a schema, wire, durable-store, or T3 compatibility change, or requiring a compatibility-ledger row.
  - Rejected: Combining the ticket with source implementation or a different platform's syntax-precheck scope instead of keeping the announced standalone handoff.

## Constraints

- Follow `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/release-compatibility.md` (T0 transparent), `ai-docs/manuals/performance.md` (no per-command version-probe spawns; bounded cache), and `ai-docs/manuals/testing.md` (unified waits, Windows/CI parity, `TestWindowsTestStaticGuards`).
- Remote `exec.locked` (`profile` in `run`/`probe` mode) payloads MUST NEVER be checked on the local Darwin host (`!remotePayload`).
- Never consume or inherit caller `stdin` / `stdin_open` during the `-n` syntax check.
- Never hardcode `/bin/bash`; always inspect the resolved local shell executable from the job/session `PATH`.
- Non-bash shells (`zsh`, `sh`, `/bin/sh`) and Bash `>= 4` MUST skip the guard without overhead.

## Prior Art

- `agents-plugin-tool/internal/execjob/hosted_launch.go` (`Hosted.launchForPlatform`, `ShellArgv`, `remotePayload` classification).
- `agents-plugin-tool/internal/execjob/readonly_policy.go` (`ReadOnlyShellLaunchReach` prepending `--noprofile --norc`).
- `agents-plugin-tool/internal/execjob/execjob.go` (`Store.Launch`, `LegacyShellArgv`, `shellCommand`).
- `agents-plugin-tool/internal/wsgit/executable.go` and `agents-plugin-tool/internal/wsexec/lookpath.go` (job-env `PATH` resolution).

## Phases

### Phase 1: Darwin Bash 3.x Syntax Precheck Guard & Tests

Implement the Darwin Bash 3.x pre-execution syntax check guard at the shared local shell-launch boundaries and add comprehensive cross-platform and Darwin-specific test coverage.

**Intended behavior:**
- When executing a local shell command on `darwin` whose resolved executable is GNU Bash `< 4` (detected via a cached, bounded-timeout `--version` probe keyed by resolved path + file stat identity), run an isolated noninteractive `bash --noprofile --norc -n` check on the exact command payload before holder/process launch.
- Exempt commands invoking `shopt` in actual command position (via conservative shell-aware scanning that ignores comments, quotes, escapes, variable names, and heredoc bodies; uncertain scans exempt rather than falsely reject).
- When `bash -n` exits non-zero, abort launch before spawning any holder or job record and return `exec.shell: bash -n failed (exit <code>): <verbatim stderr>`.
- Bypass completely on non-Darwin OSes, remote `exec.locked` profiles (`remotePayload == true`), non-bash shells (`zsh`, `sh`, `/bin/sh`), and Bash major `>= 4` (e.g., Homebrew Bash 5).
- Cover both hosted launch (`Hosted.launchForPlatform`: modern `exec.shell`, read-only shell, local `exec.locked cmd`, `exec.locked hold`, composer, hosted legacy explicit `shell: bash`) and legacy file-backed `execjob.Store.Launch` (explicit `shell: bash`).

**Deferred scope:**
- Non-Darwin OS syntax prechecks, Bash 4+/5+ syntax prechecks, and introducing third-party full shell AST parser dependencies.

**Verification boundary:**
- Deterministic cross-platform unit tests covering:
  - Bash version parsing (`GNU bash, version 3.2.57(1)-release`, `5.2.37`, malformed/failing probe) and per-path/stat caching (confirming probe runs once, invalidates on binary replacement).
  - Conservative `shopt` command-position scanner (positive: bare `shopt -s extglob`, after `;`/`&&`/`||`/`|`/newline/`if`/`then`, with `FOO=1 shopt -s ...`; negative: `# shopt`, `'shopt'`, `"shopt"`, `echo shopt`, `shopt_var=1`, heredoc body containing `shopt`; uncertain syntax conservatively exempts).
  - `-n` execution contract (multiline scripts, heredocs, oversized-script stdin fallback, closed noninteractive stdin, exact exit code & verbatim stderr error string, no holder spawned on failure).
  - Bypass guarantees (non-Darwin, `remotePayload == true`, non-bash shells, Bash major `>= 4`).
- Darwin integration test exercising real `/bin/bash` (when major < 4 is present) to confirm a syntax-broken command fails with exit code 2 and verbatim stderr instead of masked exit 0, while valid multiline/heredoc and `shopt -s extglob` scripts proceed cleanly.
- Existing suites (`internal/execjob`, `internal/mcp` hosted/locked/remote-hold tests, `cmd/ws-mcp` composer tests) and `TestWindowsTestStaticGuards` pass without regressions.
--- END TICKET MARKDOWN ---