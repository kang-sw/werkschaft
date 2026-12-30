---
title: macOS bash 3.2 구문 오류 exit 0 마스킹 방어 (사전 구문 검사 가드)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 02d4500aa39c92ae
sage-review-completeness-reviewed: 02d4500aa39c92ae
promoted: 2026-12-30
completed: 2026-12-30
---

# macOS bash 3.2 Syntax Error Exit-0 Masking Guard

## Background

Dogfood #649 surfaced a macOS-specific failure mode: Apple's bundled GNU Bash 3.2 (`/bin/bash`) can exit `0` on a script with a syntax error, silently turning a broken shell command into a false success.

The masking needs all three conditions together:
1. The script has several lines, so Bash runs the earlier lines before it parses the broken one.
2. Earlier lines have already run both `set -e` and `trap '...' EXIT`.
3. A later line has a syntax error, not a runtime expansion error.

The `EXIT` trap's `0` status then replaces the syntax error's exit `2`. Home Mac measured this on 2026-12-30 with Apple `/bin/bash` (`GNU bash, version 3.2.57(1)-release (arm64-apple-darwin25)`), running `/bin/bash -c` directly:

| script (`\n` is a newline) | `-c` exit | `-n` exit |
|---|---|---|
| `set -e\ntrap 'true' EXIT\necho 'unclosed\n` | 0 | 2 |
| `set -e\ntrap 'true' EXIT\necho "unclosed\n` | 0 | 2 |
| `set -e\ntrap 'true' EXIT\nif true; then\n  echo hi\n` | 0 | 2 |
| `set -e\ntrap 'true' EXIT\n(echo hi\n` | 0 | 2 |
| `set -e\ntrap 'true' EXIT\necho $(echo hi\n` | 0 | 2 |
| `set -e\ntrap 'true' EXIT\nfi\n` | 0 | 2 |
| same shape with only `trap`, or only `set -e` | 2 | 2 |
| one line: `set -e; trap 'true' EXIT; echo 'unclosed` | 2 | 2 |
| valid: `shopt -s extglob\necho @(a\|b)\n` | 0 | 2 |

The last row is the false rejection that the `shopt` exemption prevents.

`bash -n` does not catch every exit-0 failure. In upstream GNU Bash 3.2.57 built on Linux, these returned 0 under both `-c` and `-n`, and stay out of scope: a syntax error inside a complete `$(...)`, backticks, `<(...)`, `eval` or `source` followed by a successful command, and `set -e; trap 'true' EXIT; x=a; echo ${x^^}`.

Current shell-launch audit (`origin/develop` / `4d7437a75d16`) established:
- Modern hosted `exec.shell`, read-only hosted shell (`readonly_policy.go`), local `exec.locked` (`cmd` without remote profile), `exec.locked` `mode: hold` (`server_exec_locked.go`), dashboard composer (`composer_exec.go`), and hosted legacy explicit `shell: bash` all converge in `Hosted.launchForPlatform` (`hosted_launch.go`), which resolves `bash` via the job/session `PATH` (`wsgit.LookPathEnv` / `wsexec/lookpath.go`) and skips local executable lookup when `remotePayload == true`.
- Legacy file-backed `exec.shell` executes through a separate path, `execjob.Store.Launch` (`execjob.go`), where default POSIX shell is `/bin/sh` and explicit `shell: bash` invokes local `bash`.
- Remote `exec.locked` `run`/`probe` launches (`profile` set, non-`hold`) mark `remotePayload == true` and must never be syntax-checked against the local Darwin Bash 3.2 binary.
- `agents-plugin-tool/go.mod` has no `mvdan.cc/sh/v3` dependency, and `parseReadOnlyLine` in `readonly_policy.go` is intentionally restricted to read-only subsets and is not a general Bash tokenizer.

## Decisions

- **(10537) [confirmed 2026-12-30] Darwin Bash 3.x-only `bash -n` pre-parse guard with `shopt` exemption (T0):** Add a pre-execution `bash -n` syntax check gated exclusively to `runtime.GOOS == "darwin"` when the resolved local shell is GNU Bash major version `< 4`, with an exemption for commands that invoke `shopt` (e.g., `shopt -s extglob`) so parser-altering `shopt` scripts are not falsely rejected. Classify as T0 transparent internal launch behavior.
  - Rejected: Running `bash -n` unconditionally on Linux/Windows or Bash 4+/5+ (unnecessary per-command spawn overhead where the Bash 3.2 exit-0 bug does not occur).
  - Rejected: Changing the default shell away from `bash` or requiring users to install Homebrew Bash (breaks expected shell environment and adds external setup prerequisites).

- **(10581) [confirmed 2026-12-30] Shared precheck seam & cached Bash version probe:** Place a single shared helper (e.g., `precheckDarwinBash32` in `agents-plugin-tool/internal/execjob/`) at BOTH local shell launch seams — (1) `Hosted.launchForPlatform` (`hosted_launch.go`) after `!remotePayload` classification, local executable resolution and launch approval, before job admission and holder spawn (order amended by (10592)), covering modern `exec.shell`, read-only shell, local `exec.locked cmd`, `exec.locked mode: hold`, composer, and hosted legacy explicit `shell: bash`, AND (2) `execjob.Store.Launch` (`execjob.go`) after local shell resolution and before the first `writeRecord` for legacy file-backed explicit `shell: bash` — over duplicating guards across `server_exec_hosted.go`, `server_exec_locked.go`, and `composer_exec.go`.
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

- **(10591) [confirmed 2026-12-30] Proceed with the (10537) guard:** Apple `/bin/bash` 3.2.57 returns 0 under `-c` and 2 under `-n` for the trigger in Background. Regression coverage must use multi-line `set -e` + `trap '...' EXIT` + syntax-error fixtures.
  - Rejected: Restating the goal as only stopping earlier lines from running, or dropping this ticket for a different masking class; the reported masking is reproduced and `-n` catches it.

- **(10592) [confirmed 2026-12-30] Precheck runs after launch approval, before job admission:** Amends (10581). The resolved Bash comes from the job `PATH`, which the caller's `env` can set, so neither `--version` nor `-n` may start before approval. Legacy `Store.Launch` has no approval step; its seam is unchanged.
  - Rejected: Prechecking before approval so broken scripts never prompt; it would start an unapproved program.

- **(10593) [confirmed 2026-12-30] Strip `BASH_ENV` from the `-n` check's environment:** A `BASH_ENV` file with a syntax error makes `bash --noprofile --norc -n -c 'echo hi'` return 2.
  - Rejected: Inheriting `BASH_ENV`, which falsely rejects valid commands.

- **Contract details from Sage review (2026-12-30), clarifying (10581) and (10582):**
  - **Uncertain** means the scanner found the word `shopt` but cannot decide whether it is in command position. A script without that word is never exempt, and unclosed syntax is not uncertainty.
  - **Error text:** the quoted `exec.shell: ...` string is the final user-visible text. The MCP layer already prefixes modern hosted errors with the tool name (`agents-plugin-tool/internal/mcp/server_exec_hosted.go#L343`), so return those unprefixed; the legacy replies (`#L412`, `#L509`) add no prefix, so their errors carry it. `exec.locked` shows its own name. The dashboard composer returns the hosted error directly and may show it without a tool name; never add the prefix in `Hosted.Launch` for non-legacy launches.
  - **Masking:** "verbatim" means unedited apart from live-token masking. `Hosted.Launch` already masks through `shownError`; `Store.Launch` must mask this error with `st.LiveTokens`.
  - **Bounds:** the version cache has a small fixed entry cap (16) and stores successful parses only. Both runs are cancellable, bound to the launch context where one exists: `--version` keeps its ~500 ms timeout and `-n` gets 5 s. A timeout or signal is reported as such, never as a syntax error.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md
- Convention: ai-docs/manuals/release-compatibility.md
- Convention: ai-docs/manuals/performance.md
- Convention: ai-docs/manuals/testing.md
- Follow `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/release-compatibility.md` (T0 transparent), `ai-docs/manuals/performance.md` (no per-command version-probe spawns; bounded cache), and `ai-docs/manuals/testing.md` (unified waits, Windows/CI parity, `TestWindowsTestStaticGuards`).
- Remote `exec.locked` (`profile` in `run`/`probe` mode) payloads MUST NEVER be checked on the local Darwin host (`!remotePayload`).
- Never consume or inherit caller `stdin` / `stdin_open` during the `-n` syntax check.
- Never start the resolved Bash (`--version` or `-n`) before launch approval, and strip `BASH_ENV` from the `-n` environment.
- Never hardcode `/bin/bash`; always inspect the resolved local shell executable from the job/session `PATH`.
- Non-bash shells (`zsh`, `sh`, `/bin/sh`) and Bash `>= 4` MUST skip the guard without overhead.

## Prior Art

- `agents-plugin-tool/internal/execjob/hosted_launch.go` (`Hosted.launchForPlatform`, `ShellArgv`, `remotePayload` classification).
- `agents-plugin-tool/internal/execjob/readonly_policy.go` (`ReadOnlyShellLaunchReach` prepending `--noprofile --norc`).
- `agents-plugin-tool/internal/execjob/execjob.go` (`Store.Launch`, `LegacyShellArgv`, `shellCommand`).
- `agents-plugin-tool/internal/wsgit/executable.go` and `agents-plugin-tool/internal/wsexec/lookpath.go` (job-env `PATH` resolution).

## Prior Decisions

- 380c0c3466 (2026-12-26, commit): "rows, launch argv, stored records and output files keep raw values; only copies leaving Hosted or Store are masked" — bearing: constrains
- 761e61f2ea (2026-12-12, commit): "use same-binary --cmd-file rather than stdin because stdin belongs to the payload" — bearing: supports
- b9f4fb8047 (2026-11-10, commit): "the daemon-hosted server's tool subprocesses must run under the hello environment" — bearing: supports
- 261216-feat-ci-flaky-test-auto-retry (2026-12-16, Result): "Native macOS Bash 3.2, hosted Actions and full release runs were not executed." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/execjob/hosted_launch.go, agents-plugin-tool/internal/execjob/execjob.go, new helper and tests |
| scope.surface | internal | Hosted.launchForPlatform, Store.Launch; no MCP schema change |
| scope.new_public_symbol | no | helper precheckDarwinBash32 is package-private |
| scope.new_type_contract | no | none planned |
| scope.test_surface | new-files | no precheck or Darwin-only test file exists in agents-plugin-tool/internal/execjob |
| complexity.reuse_points | confirmed | lookProgram, wsgit.LookPathEnv, newHostedFixture |
| complexity.side_effect_risk | high | a false rejection blocks a local Bash command on macOS |
| risk.correctness | moderate | masking and -n detection measured on Apple /bin/bash 3.2.57; the shopt scanner must avoid false rejections |
| risk.fit | moderate | two launch seams with different approval and record ordering |
| risk.test | high | macOS CI jobs cover desktop only, .github/workflows/ws-mcp-ci.yml#L635 and .github/workflows/werkschaft-tauri-build.yml#L151 |
| risk.security_or_contract | moderate | precheck starts a PATH-resolved program and must stay behind approval |

## Phases

### Phase 1: Darwin Bash 3.x Syntax Precheck Guard & Tests

Implement the Darwin Bash 3.x pre-execution syntax check guard at the shared local shell-launch boundaries and add comprehensive cross-platform and Darwin-specific test coverage.

**Intended behavior:**
- When executing a local shell command on `darwin` whose resolved executable is GNU Bash `< 4` (detected via a cached, bounded-timeout `--version` probe keyed by resolved path + file stat identity), run an isolated noninteractive `bash --noprofile --norc -n` check, with `BASH_ENV` stripped, on the exact command payload after launch approval and before job admission or process launch.
- Exempt commands invoking `shopt` in actual command position (via conservative shell-aware scanning that ignores comments, quotes, escapes, variable names, and heredoc bodies; also matching `builtin shopt` and `command shopt`; an uncertain `shopt` word exempts rather than falsely rejects). Reaching end of input inside a quote, `(`, `$(`, backtick or compound command is not uncertain: `-n` still runs.
- When `bash -n` exits non-zero, abort launch before creating any holder or job record, abandon a joined `race_group` sibling (`raceAbandon`), close the legacy stream files and remove the job directory `Store.Launch` already created, and return `exec.shell: bash -n failed (exit <code>): <verbatim stderr>` (tool name and masking per the contract details in Decisions). A failed or timed-out `--version` probe, or a timed-out or signalled `-n` run, gets the same cleanup and its own launch error.
- Skip the precheck for a late `race_group` sibling (`race.late`), which must stay `race_lost`, and when the program lookup failed, which must keep today's legacy failed record.
- Bypass completely on non-Darwin OSes, remote `exec.locked` profiles (`remotePayload == true`), non-bash shells (`zsh`, `sh`, `/bin/sh`), and Bash major `>= 4` (e.g., Homebrew Bash 5).
- Cover both hosted launch (`Hosted.launchForPlatform`: modern `exec.shell`, read-only shell, local `exec.locked cmd`, `exec.locked hold`, composer, hosted legacy explicit `shell: bash`) and legacy file-backed `execjob.Store.Launch` (explicit `shell: bash`).

**Deferred scope:**
- Non-Darwin OS syntax prechecks, Bash 4+/5+ syntax prechecks, and introducing third-party full shell AST parser dependencies.
- Known uncovered path: `/bin/sh`, which on stock macOS normally runs Apple's Bash 3.2 in POSIX mode and is the default for legacy `exec.shell`. Masking there was not measured. The Result must not claim that every local shell entry point is protected.
- Known false rejections: valid scripts whose parser state changes indirectly (extglob enabled by a sourced file, `eval` or `BASH_ENV`), and unparsable text after a top-level `exit`. Document them in a code comment at the helper.

**Verification boundary:**
- Deterministic cross-platform unit tests covering:
  - Bash version parsing (`GNU bash, version 3.2.57(1)-release`, `5.2.37`, malformed/failing probe) and per-path/stat caching (confirming probe runs once, invalidates on binary replacement, stays within its entry cap, and does not cache a failed or timed-out probe).
  - Conservative `shopt` command-position scanner (positive: bare `shopt -s extglob`, after `;`/`&&`/`||`/`|`/newline/`if`/`then`, with `FOO=1 shopt -s ...`; negative: `# shopt`, `'shopt'`, `"shopt"`, `echo shopt`, `shopt_var=1`, heredoc body containing `shopt`; also positive: `builtin shopt`, `command shopt`; an uncertain `shopt` word exempts). Every syntax-error fixture from the Background table that lacks `shopt` must not be exempted; this runs on every platform.
  - `-n` execution contract (multiline scripts, heredocs, oversized-script stdin fallback, closed noninteractive stdin, exact exit code & verbatim stderr error string, no holder or job record on failure, a broken `BASH_ENV` file not rejecting a valid command).
  - Approval ordering: neither `--version` nor `-n` starts before approval, and a denied approval starts neither; a failed precheck or version probe abandons its `race_group` sibling; a late sibling and a failed program lookup start neither.
  - Reply text and cleanup: the final `exec.shell`, `exec.locked` and legacy replies each carry the tool name once; a live token quoted in stderr is masked on both the hosted and `Store.Launch` paths; timeout and signal errors differ from the syntax error; no legacy job directory remains after any precheck failure.
  - Bypass guarantees (non-Darwin, `remotePayload == true`, non-bash shells, Bash major `>= 4`).
- Darwin integration test exercising real `/bin/bash` (when major < 4 is present) to confirm that each multi-line `set -e` + `trap '...' EXIT` + syntax-error fixture from Background returns the launch error with exit code 2 and verbatim stderr, that the same fixture run directly under `/bin/bash -c` exits 0 (proving the fixture exercises the masking), and that valid multiline/heredoc and `shopt -s extglob` scripts proceed cleanly.
- Existing suites (`internal/execjob`, `internal/mcp` hosted/locked/remote-hold tests, `cmd/ws-mcp` composer tests) and `TestWindowsTestStaticGuards` pass without regressions.

### Result (dda8636908) - 2026-12-30

- Hosted and file-backed local Darwin Bash launches now check the approved, resolved shell before job admission. The shared guard caches successful version probes by file identity in 16 slots and isolates syntax checks from caller stdin and `BASH_ENV`. It checks the rewritten read-only payload and uses the overlaid job PATH for explicit legacy Bash even when the base environment is inherited.
- Syntax failures preserve Bash diagnostics with live tokens masked. A precheck failure abandons a joined race and leaves no holder or job record. Late losers, missing legacy programs and revoked grants retain their existing outcomes. The repair handles empty and quoted-dollar heredoc delimiters and terminates remaining wrapper processes in the probe group on failed waits.
- Home Mac `GNU bash, version 3.2.57(1)-release (arm64-apple-darwin25)` reproduced all six multiline masking fixtures. Direct execution returned 0. Each guarded launch reported exit 2 with identical stderr and no job. Valid heredoc and extglob commands ran, and a broken `BASH_ENV` did not affect the check.
- Verification passed on the final code with 679 top-level passes across runs and zero warnings. This covered the full normal `internal/execjob` suite, two focused race runs for Bash and reach revocation, hosted/locked/remote hold and reply tests in `internal/mcp`, composer tests in `cmd/ws-mcp`, `TestWindowsTestStaticGuards`, `TestTestwaitRatchet` and `go test -c` for Linux and Windows amd64 execjob. Six existing fixture skips covered a temp directory outside `/private/var`, unavailable tree and b2sum commands and a shell-only pipeline.
- T0 internal bugfix, no compatibility ledger row. `/bin/sh` stays uncovered, including the legacy default. Remote payloads, non-Darwin hosts and Bash 4+ skip syntax checks. Direct `shopt` commands are exempt. Indirect parser changes and invalid text after a top-level exit can still cause false rejection. Errors invisible to `bash -n` remain outside the guard.
- Full independent correctness, fit, test and performance review cleared the repair. Two minor test suggestions remain for forcing simultaneous in-flight cache misses and revoking permission between the version and syntax checks.
