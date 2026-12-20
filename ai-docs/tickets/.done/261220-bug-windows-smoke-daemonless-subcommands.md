---
title: "0.56 Windows ws-mcp 스모크 워크플로를 데몬리스 서브커맨드로 교체"
related:
  261214-feat-sessions-sqlite-store-and-retire-non-daemon-mcp: origin - commit 1c3807854b retired direct-mode ws-mcp smoke, serve, tools, and call in 0.56
  261220-feat-ws-canary-direct-develop-publish: related - enabled direct-develop canary publishing where Run 50619391662 surfaced this failure
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 5caae0d63e411f03
completed: 2026-12-20
---

# Replace Retired Direct-Mode `ws-mcp smoke` with Daemonless Subcommands in Windows Release/Canary Smoke Workflows

## Background

Commit `1c3807854b` (`261214-feat-sessions-sqlite-store-and-retire-non-daemon-mcp`) retired standalone direct-mode `ws-mcp smoke`, `serve`, `tools`, and `call` (`agents-plugin-tool/cmd/ws-mcp/hosted_cli.go:209-212`), preserving daemonless subcommands including `version`, `doctor`, and `runtime capabilities` (verified by `TestDaemonlessSubcommandsSucceedWithoutDaemon` at `agents-plugin-tool/cmd/ws-mcp/main_test.go:613-696`).

The caller reports that in live canary Run `50619391662` (`v0.56.0-canary.1`, `headSha: d32bfd68755d`), every build and 3-OS Electron packaging job passed (`Scan releases`, `Plan canary build`, `Build ws-mcp assets`, `Package Electron` for darwin/linux/win32, `Verify and combine Electron release assets`), and `Windows ws-mcp smoke` (`job/156193670093`) was the sole failure, aborting at `& .\dist\ws-mcp-windows-amd64.exe smoke --root ..` with:

`ws-mcp smoke: direct execution without the dashboard daemon is no longer supported; run via the plugin launcher (bin/ws-mcp-launcher.py) so requests connect to the dashboard daemon /mcp endpoint`

Source audit at HEAD 48151491fd confirmed the exact same retired invocation in both canary and stable release workflows and pinned in `ci_contract_test.go`:

1. `.github/workflows/ws-canary.yml:379` (`windows-smoke` job)
2. `.github/workflows/ws-mcp-release.yml:417` (`windows-smoke` job — latent `v0.56.0` stable release blocker)
3. `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go:1298,2612,2613` (pins the exact `smoke --root ..` strings)

Auditing `agents-plugin-tool/internal/wsdoc/doctor.go:14-47` confirmed the `wsdoc.Doctor(root)` helper performs strictly three `os.Stat` existence/type checks (`repo root` dir, `<root>/ai-docs` dir, `<root>/AGENTS.md` file) with zero git, daemon, HOME, CLI, or config dependencies, and the command paths for `version` (`agents-plugin-tool/cmd/ws-mcp/hosted_cli.go#L163-L165`) and `runtime capabilities` (`agents-plugin-tool/cmd/ws-mcp/hosted_cli.go#L195-L208`) do not construct a daemon server. Capabilities uses the caller environment to filter its inventory (`agents-plugin-tool/internal/mcp/server_inventory.go#L316-L347`); fresh Windows runner execution remains an implementation verification step.

## Decisions

- **Replace `smoke --root ..` with daemonless `version`, `doctor --root ..`, and `runtime capabilities` in both Windows smoke workflows (autonomous CI/bug repair under `pref.low-risk-autonomy-ci-soak-and-sweeps` and P0 blocker for Owner-approved `(6250)=a`):**
  - Update `.github/workflows/ws-canary.yml` and `.github/workflows/ws-mcp-release.yml` `windows-smoke` steps to execute the built `.\dist\ws-mcp-windows-amd64.exe` binary through all three daemonless subcommands:
    1. `version` — verify `$LASTEXITCODE -eq 0` and non-empty version output.
    2. `doctor --root ..` — verify `$LASTEXITCODE -eq 0` against the checked-out repository root (`working-directory: agents-plugin-tool`).
    3. `runtime capabilities` — verify `$LASTEXITCODE -eq 0` and parseable non-empty JSON output in PowerShell (`ConvertFrom-Json`) so an empty or malformed output cannot pass silently.
  - Preserve the existing `windows-smoke` job ID, `working-directory: agents-plugin-tool`, `ci_retry` `native-smoke` label, fail-fast PowerShell exit-code checks, and `ws-mcp-release.yml`'s no-rebuild invariant.
  - Update the pinned workflow contract assertions in `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go` (`:1298`, `:2612`, `:2613`) to assert the updated daemonless smoke commands instead of retired `smoke --root ..`.
  - *Rejected:* Spinning up a full isolated dashboard daemon + Python launcher inside `windows-smoke` (heavier, higher GitHub Actions Windows runner flake risk; daemon/launcher MCP stdio coverage already exists in Windows Go tests `hosted_cli_test.go`/`main_test.go` and desktop smoke); touching `agents-plugin-tool/scripts/smoke-ws-mcp.sh`, which is not invoked by these workflows (HEAD search: `git grep -n 'smoke-ws-mcp.sh' HEAD -- .github agents-plugin-tool/scripts` returns no matches; manual references remain in `ai-docs/manuals/ws-mcp.md` and `ai-docs/manuals/windows-dogfood.md`) (tracked separately as non-blocking dogfood `#96`).
- **Compatibility tier: T0 transparent:**
  - Touches only GitHub Actions CI workflows (`.github/workflows/ws-canary.yml`, `.github/workflows/ws-mcp-release.yml`) and Go CI contract tests (`agents-plugin-tool/internal/wsrsrc/ci_contract_test.go`).
  - Zero changes to runtime binaries, MCP tools/arguments, `/mcp` hello, SQLite schemas, `config.json`, or plugin manifests.

- **(6260) Technical, auto-confirmed from fact-populator decision gap — Use a literal PowerShell here-string for the retried child command:** Assign `$smokeCommand = @'` ... `'@` in each existing smoke step and pass it as the single argument after `pwsh -NoProfile -Command`. Set `$ErrorActionPreference = "Stop"` inside the child, capture version/capabilities stdout with `-join "`n"`, and immediately check `$LASTEXITCODE` after each native invocation. Reject whitespace-only version or capabilities stdout with `[string]::IsNullOrWhiteSpace`, parse capabilities via `ConvertFrom-Json -ErrorAction Stop`, reject null, non-object, and empty-object payloads, then explicitly `exit 0`. Preserve the outer retry exit-code guard. Rejected: an expanded double-quoted child script (outer-shell variable interpolation), parsing before checking native exit status, or relying on parent `$ErrorActionPreference` to propagate into the child.
- **(6261) Technical, auto-confirmed from fact-populator decision gap — Assert commands, validation, and retry wiring separately using existing Go text-contract helpers:** In `TestCIReleasePublication`, retain the artifact/no-rebuild assertions and check the replacement daemonless commands. In `TestCIRetryWorkflowCommands`, retain both exact retry-helper paths and `native-smoke -- pwsh -NoProfile -Command $smokeCommand`, then inspect each extracted smoke step to assert the literal child assignment, all three native calls in order, each immediate exit-code guard, nonempty stdout guards, `ConvertFrom-Json -ErrorAction Stop`, the parsed-object guard, and explicit success exit. Reject the retired `ws-mcp-windows-amd64.exe smoke --root ..` invocation in both jobs. Rejected: retaining the obsolete one-line command expectation, checking only command presence, or adding a mandatory PowerShell interpreter dependency to default Go tests.

- **(6266)=a Policy, Owner-confirmed via lead (whiteboard topic `canary-release-channel-056`) — Three daemonless launches on GitHub Actions `windows-latest` only:** Explicitly supersedes the historical single-launch decision in `e56a4291b0` (2026-05-13, local Windows AhnLab executable-launch overhead) for these CI jobs. Run `version`, `doctor --root ..`, and `runtime capabilities` with no Go binary change; retain the three-file CI/test-only P0 repair scope. Local Windows verification remains governed by `ai-docs/manuals/windows-dogfood.md`. Rejected: (b) single-launch `doctor --root ..` only, which drops version and capabilities checks; (c) restoring or adding a daemonless single-process aggregate command in the Go binary, which expands runtime scope and delays `v0.56.0-canary.1`.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- **CI-only launch-policy exception:** (6266)=a applies only to the two GitHub Actions `windows-latest` smoke jobs; do not alter local Windows dogfood procedures or add a runtime command.
- **No live workflow dispatch:** Do not dispatch live GitHub Actions runs (`gh workflow run`) during implementation; the lead/Main dispatches `v0.56.0-canary.1` after merge to `develop`.
- **Preserve release/canary workflow invariants:** Keep `ws-mcp-release.yml` no-rebuild invariant, `ws-canary.yml` `(6197)=b` direct-develop defaults/publish gates, and valid YAML syntax across both workflow files.

## Prior Decisions

- 261220-feat-ws-canary-direct-develop-publish (2026-12-20, commit): "ws-canary workflow_dispatch defaults now mode=prerelease bump=current run_ci=false" — bearing: constrains
- 261214-feat-sessions-sqlite-store-and-retire-non-daemon-mcp (2026-12-19, commit): "Resolve AGENTS.md and cmd/ws-mcp/main.go at the track version so the three-process rules, retirement of direct serve and 0.56.0-dev command agree." — bearing: supports
- cde3a22d14 (2026-12-16, commit): "Use a run-only absolute cutoff across reusable calls, then clamp separately at each job start" — bearing: constrains
- 14a976e7f1 (2026-12-16, commit): "Reuse existing text contract helpers and Bash fixtures rather than introduce an interpreter dependency or duplicate Python behavioral coverage." — bearing: constrains
- 260505-release-asset-build-checksum-pipeline (2026-05-13, commit): "The user reported local Windows smoke friction from AhnLab intercepting repeated executable launches and approved converting the smoke to a single execution point." — bearing: superseded for GitHub Actions `windows-latest` only by Owner-confirmed (6266)=a; local Windows guidance remains unchanged

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | .github/workflows/ws-canary.yml; .github/workflows/ws-mcp-release.yml; agents-plugin-tool/internal/wsrsrc/ci_contract_test.go |
| scope.surface | internal | CI job command bodies and existing test assertions; no exported runtime symbol |
| scope.new_public_symbol | no | none; existing subcommands only |
| scope.new_type_contract | no | none; existing JSON and CLI contracts |
| scope.test_surface | existing | agents-plugin-tool/internal/wsrsrc/ci_contract_test.go#L1298; #L2612-L2613 |
| complexity.reuse_points | confirmed | existing ci_retry native-smoke wrappers and daemonless CLI; agents-plugin-tool/cmd/ws-mcp/main_test.go#L613-L696 |
| complexity.side_effect_risk | moderate | Smoke success admits release publication; retry wrappers must preserve failures |
| risk.correctness | moderate | Nested PowerShell must propagate every native failure and reject empty or malformed output |
| risk.fit | moderate | Existing exact-command tests must follow command replacement while retaining retry wiring |
| risk.test | moderate | YAML and source contract checks cannot prove Windows PowerShell quoting and execution |
| risk.security_or_contract | moderate | Release admission changes coverage from hosted MCP smoke to daemonless binary checks |

## Phases

### Phase 1: Update Windows smoke workflows and CI contract tests to 0.56 daemonless subcommands

1. **Update `.github/workflows/ws-canary.yml` and `.github/workflows/ws-mcp-release.yml` (`windows-smoke`):**
   - Replace the retired `& .\dist\ws-mcp-windows-amd64.exe smoke --root ..` invocation in both `windows-smoke` jobs with strict PowerShell checks for:
     - `& .\dist\ws-mcp-windows-amd64.exe version` (exit 0 + non-empty stdout)
     - `& .\dist\ws-mcp-windows-amd64.exe doctor --root ..` (exit 0)
     - `& .\dist\ws-mcp-windows-amd64.exe runtime capabilities` (exit 0 + valid non-empty JSON via `ConvertFrom-Json`)
   - Apply (6266)=a only to these GitHub Actions jobs; local Windows procedures remain outside scope.
   - Implement the literal child command and output/error checks in (6260). Both parent and child set `$ErrorActionPreference = "Stop"`; retain the existing canary-local and stable `.ci-tools` retry-helper paths, passing the here-string variable as one child argument. An empty, whitespace-only, malformed, null, scalar, or empty-object capabilities payload must fail; a nonempty JSON object passes without introducing a new capabilities schema contract.
   - Keep job ID `windows-smoke`, `ci_retry` `native-smoke` label, `working-directory: agents-plugin-tool`, and all surrounding steps unchanged.
2. **Update `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go`:**
   - Update the assertions at lines ~1298, ~2612, and ~2613 (and any sibling assertions referencing `smoke --root ..`) to assert the daemonless `version`, `doctor --root ..`, and `runtime capabilities` commands and explicitly guard against regression back to retired `ws-mcp-windows-amd64.exe smoke --root ..`.
   - Apply the assertions in (6261) to both workflows with existing `ciStepBlock` / `ciStepScript` text helpers; no new Go test dependency on PowerShell, Node, or a frontend build. Preserve deadline ordering and artifact/no-rebuild checks.
3. **Verification:**
   - Parse both `.github/workflows/ws-canary.yml` and `.github/workflows/ws-mcp-release.yml` with YAML parser (`ruby -ryaml -e ...` or Python) to confirm valid YAML.
   - From `agents-plugin-tool/`, run `go test -count=1 ./internal/wsrsrc/...` (via `ws/exec.locked`) and targeted `go test -count=1 ./cmd/ws-mcp -run TestDaemonlessSubcommandsSucceedWithoutDaemon`.
   - Run `python3 -m unittest agents-plugin-tool/scripts/test_resolve_canary_version.py` from the repository root to verify the resolver and its workflow-contract test (the Go workflow assertions are covered separately above; source: `agents-plugin-tool/scripts/test_resolve_canary_version.py`).
   - Run `git diff --check` and confirm only the 3 scoped files are modified.

### Result (3b70554) - 2026-12-20

Landed Phase 1 in commits `f0347f4` + repair `3b70554` (range `dde78dc..3b70554`, exactly 3 files): both `windows-smoke` jobs now assign a literal here-string child (`$smokeCommand = @'` ... `'@`) and pass it as the single `pwsh -NoProfile -Command $smokeCommand` argument through the existing `ci_retry` `native-smoke` wrappers (canary-local and stable `.ci-tools` paths preserved). The child runs `version`, `doctor --root ..`, and `runtime capabilities` in order with an immediate `$LASTEXITCODE` exit guard after each native call, whitespace-only stdout rejection via `-join "`n"` + `[string]::IsNullOrWhiteSpace`, then `ConvertFrom-Json -ErrorAction Stop -NoEnumerate` with explicit null / non-`PSCustomObject` / empty-object guards and `exit 0`. `-NoEnumerate` (Round-1 repair) prevents singleton root arrays such as `[{"ok":true}]` from unwrapping into a passing object. `TestCIReleasePublication` retains artifact/no-rebuild assertions and forbids the retired `smoke --root ..`; `TestCIRetryWorkflowCommands` retains both retry-helper paths and separately pins the literal assignment, ordered calls, immediate guards, complete throw bodies, parser/type/empty guards, and explicit success exit for both workflows (6261). No Go runtime code changed (T0); no live workflow was dispatched.

Verification: ruby YAML parse of both workflows OK; `gofmt -l` clean; `git diff --check` clean; targeted `TestCIReleasePublication|TestCIRetryWorkflowCommands` PASS; full `go test -count=1 ./internal/wsrsrc/...` PASS on final head (ok 41.450s, exec.locked EXIT:0; also PASS pre-repair ok 41.361s); `TestDaemonlessSubcommandsSucceedWithoutDaemon` PASS (version/doctor/runtime_capabilities); `python3 -m unittest agents-plugin-tool/scripts/test_resolve_canary_version.py` 32 tests OK. No local pwsh on macOS, so Windows PowerShell execution remains covered by text contracts + reviewers' static trace only; lead dispatches the live canary after merge.

Review: lead-selected **full** 4-lens (large) over `dde78dc..f0347f4` — correctness + test raised the array-unwrap Important (and test a Minor on guard bodies), fit + performance clean; repair `3b70554` closed both. Round-2 fresh correctness + test (large, locked to repair `f0347f4..3b70554`) clean with receipts recorded. No reviewer `escalation:` signal in any artifact.
