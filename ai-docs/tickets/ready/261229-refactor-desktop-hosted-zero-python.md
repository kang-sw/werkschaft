---
title: 데스크톱 호스트 Zero-Python 전환 (시작 게이트 제거 및 선택적 Python 조회)
related:
  261120-research-ws-daemon-supervision-http-attach: standalone CLI plugin launcher track (deprecated per Owner 2026-12-29; out of scope here)
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 792ead1527b9807b
sage-review-design-reviewed: 792ead1527b9807b
promoted: 2026-12-29
---

# Desktop-Hosted Zero-Python Transition (Remove Startup Gate and Optional Daemon Python Lookup)

## Background

During first-time Windows user onboarding (`2026-12-29`), users hit unnecessary Python 3 installation clutter even though:

1. **Session holders already migrated to Go:** `agents-plugin-tool/internal/wsholder/holder.go:26-35,130` and `manager_launch.go:37-48` refuse new Python holder launches (and retained-holder draining never resolves Python).
2. **Desktop already launches the Go daemon directly:** `agents-plugin-tool/desktop/electron/daemon-starter.cjs:26` spawns the bundled Go `ws-mcp` binary, not Python.
3. **Desktop-hosted agents already use daemon-owned MCP without a Python launcher on the active route:** `agents-plugin-tool/internal/wsdashboard/proxy_http.go:21-35` serves `/mcp/session` directly ("no launcher between them"). Hosted Claude (`internal/wsagent/claude.go:647-651`, `claude_lead_plugins.go:60-66`), Codex (`codex.go:177-178`), AGY (`agy.go:322-323`), and Pi (`pirpc_process.go:116-121`) attach over HTTP when the daemon route exists. Werk/durable starts already use the Python-free `agentDaemonMCP` path and daemon-owned in-process MCP (`cmd/ws-mcp/agent_mcp.go:40-67`, `internal/wsagent/runner_create.go:369-374`, `cmd/ws-mcp/dashboard_runner.go:167-170`). Desktop-hosted Claude also disables standalone `ws`/`wsflow` plugins (`claude_lead_plugins.go:20-40`, `hosted_plugins.go:16`; workers pass `--setting-sources ""` at `claude.go:556`), preventing those standalone plugin Python hooks from loading through the hosted Claude plugin path.

Static audit (`2026-12-29`) isolated the exact two vestigial gates that still block Python-less Desktop users on Windows and macOS:

- **Vestigial Desktop startup gate:** `agents-plugin-tool/desktop/electron/daemon-connect.cjs:188-189,213` refuses to start or replace the Go daemon when `identity.cjs:82-130` finds no Python 3 — enforced on Windows as well despite `desktop/README.md:23` claiming macOS-only and `desktop/ui/python-missing.html:13-16` linking only the macOS installer.
- **Vestigial daemon Python precondition:** `agents-plugin-tool/cmd/ws-mcp/agent_mcp.go:23-37,99-115` packages both the hosted HTTP environment and a fallback `python ws-mcp-launcher.py serve --stdio` command into one struct and returns a hard error when Python is absent. Because `internal/wsagent/runner_lead_start.go:324-341` and `runner_process.go:528-537,588-592` require that struct before HTTP attach, missing Python aborts hosted Claude, Codex, AGY, and Pi starts even though the stdio command is never executed on the HTTP path.

## Decisions

- **Desktop-hosted Zero-Python scope (Home WB `(10499)=a` + Owner deprecation comment on `e11493`, `onboarding-python-cli-install-261229`, 2026-12-29):** Eliminate the end-user Python 3 requirement for Desktop-hosted Werkschaft sessions (Claude, Codex, AGY, Pi, and Werk on Windows and macOS) as a focused standalone T0 refactor ticket. Standalone CLI plugin mode (`ws-mcp-launcher.py`, `.claude-plugin/plugin.json`, `.mcp.json`, `wsflow-cli`, `261120`) is on a deprecation path and stays out of scope here, as do opt-in `runtime: python` extensions (`internal/wsext/launch.go:216-227`) and contributor dev/build/CI scripts.
  - *Rejected:* `(b)` designing a Go cold-bootstrap replacement for the deprecated standalone CLI plugin in the same ticket; `(c)` keeping the Desktop Python startup gate and only fixing Windows wording/probe mismatches.
- **Compatibility Tier:** T0 transparent (removes a client-local Desktop startup gate and makes a daemon-internal Python lookup optional when HTTP MCP attach is active; no wire protocol, store format, MCP tool, `/mcp` hello, or config/rsrc manifest changes).
- **Ticket placement and Desktop startup gate removal (Home WB `(10502)` confirmed under Owner autonomous approval directive for Python dependency removal, `onboarding-python-cli-install-261229`, 2026-12-29):** Track as standalone `refactor` ticket `261229-refactor-desktop-hosted-zero-python` promoted to `ready/` (`(10505)=a`). Remove the vestigial Python 3 startup/replacement block in `agents-plugin-tool/desktop/electron/daemon-connect.cjs:188-189,213` along with its dead `desktop/ui/python-missing.html` page, routing (`main-policy.cjs:190-192,231-235`, `navigation.cjs:13`, `local-pages.cjs:47`, `window-chrome.cjs:349`), Electron i18n keys (`i18n-en.cjs:180-193`, `i18n-ko.cjs:180-193`), probe wiring (`identity.cjs:82-127`, `runtime-manager.cjs:65`, `daemon-lifecycle.cjs:53`), and update `desktop/README.md:23` to drop the Python 3 prerequisite. Keep opt-in `internal/wsext` `runtime: python` checks untouched.
  - *Rejected:* Keeping `python-missing.html` and probe paths as unreachable dead code.
- **Daemon optional Python lookup and Claude stdio-fallback error semantics (Home WB `(10503)` confirmed, 2026-12-29):** In `agents-plugin-tool/cmd/ws-mcp/agent_mcp.go:23-37,99-115`, make Python lookup optional so hosted HTTP env/plugin configuration always succeeds with `Command` left empty when Python is absent, keeping `spec.WSMCP` non-nil because Claude logic (`claude.go:503,608-610,648,810`) and worker HTTP attach depend on it. In `claude.go:650` and `claude_lead_plugins.go:64`, if the daemon ever has no HTTP route AND `Command` is empty, return a clear error explaining that Python/stdio fallback is unavailable rather than spawning an empty argv.
  - *Rejected:* Adding a new Go stdio-to-HTTP proxy subcommand in `cmd/ws-mcp` (unneeded because hosted sessions already attach directly via `/mcp/session`).
- **Standalone plugin residue, hosted Codex/AGY plugin isolation check, and hosted fallback wording (Home WB `(10504)` confirmed, 2026-12-29):** Keep `ws-mcp-launcher.py` staged in the package (`internal/wspackage/hosted.go:15`) untouched so deprecated standalone CLI plugin users are not broken; verify during implementation whether hosted Codex lead startup (`internal/wsagent/codex.go:190-196`) or AGY startup lets an already-installed standalone `wsflow` plugin spuriously spawn `python3` (document or suppress cleanly if non-breaking); and inspect `internal/mcp/playbook_vars.go:137,157` to ensure hosted sessions do not instruct users/agents to invoke `python3 ...ws-mcp-launcher.py` when unnecessary, without breaking standalone CLI text.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md`
- Convention: `ai-docs/manuals/release-compatibility.md`
- Convention: `ai-docs/manuals/performance.md`
- Convention: `ai-docs/manuals/testing.md`
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/; named standalone paths remain out of scope)
- **Compatibility Tier:** T0 transparent; zero wire, store, manifest, or MCP tool breaking changes.
- **Sequencing invariant:** Remove the Desktop startup gate and relax `cmd/ws-mcp/agent_mcp.go` in the same landing; relaxing only Desktop without `agent_mcp.go` would let Desktop open while failing hosted Claude/Codex/AGY/Pi starts.
- **Out of scope:**
  - Standalone CLI plugin cold-bootstrap / launcher replacement (`agents-plugin-wsflow/.claude-plugin/plugin.json`, `.mcp.json`, `bin/ws-mcp-launcher.py`, `bin/wsflow-cli*`, `hooks/compact-revive-nudge.py`, `261120-research-ws-daemon-supervision-http-attach`).
  - Opt-in `runtime: python` extensions (`internal/wsext/launch.go:216-227`, `internal/pythonresolve/`).
  - Contributor dev/build/CI scripts (`scripts/dev.py`, `scripts/generate-package-assets.py`, `.github/workflows/`).
- **Guardrails:**
  - Any edit in `agents-plugin-tool/internal/wsagent/` must preserve `TestCommonCodeHasNoHarnessNameBranch`.
  - Keep `agents-plugin-tool/desktop/` Electron unit tests green and verify `python-missing` page/routing removal leaves no broken i18n keys or dangling references.
  - Follow `testing.md` rules (no raw sleeps, no new ratchet baselines, `TestWindowsTestStaticGuards` green).

## Prior Decisions

- 261227-feat-claude-mcp-config-0600-session-token-carrier (2026-12-27, commit 78d3b5e3280a): "T0 compatibility tier against v0.56.2; queued for cherry-pick onto release/0.57.0 per Owner (9762)=a." — bearing: constrains
- 70d4644f55cb (2026-12-23, commit): "Item 2 (force dialog): escalateAndLaunch now offers confirmCutoverForceStop only when the last helper result sub_reason is termination_failed" — bearing: constrains
- 261223-bug-v056-cutover-deadend-trap-elimination (2026-12-23, commit ab67f5683c02): "never probe/enumerate/signal real live processes — all verification used injected synthetic spawn seams only" — bearing: supports
- 261221-bug-cutover-one-step-reconcile-io-and-floor-safety (2026-12-21, commit 5cb06acdfe05): "re-read daemon-minor-floor before generic quarantine/rollback, never launch below floor" — bearing: constrains
- 261221-feat-056-cutover-modal-and-holder-stop (2026-12-21, commit 4e602e2189ef): "starter captures Go's unavailable JSON reason with bounded stdout drain after exit" — bearing: constrains
- 1ad29c7d1751 (2026-12-12, commit): "Restore agent_mcp.go's Python 3.9-compatible launcher resolution and explicit configured-interpreter existence check" — bearing: constrains
- 89deb6f77f8b (2026-11-24, commit): "Use the daemon's configured stores for in-process MCP so the tool server resolves the same keys and policy as the runner." — bearing: supports
- 261118-feat-ws-embed-rsrc-in-daemon (2026-11-19, commit a085da0a8a5e): "StageHosted(name, stateDir string) (root string, err error) publishes launcher plus exactly four manifests" — bearing: constrains

The launcher-resolution history concerns the retained standalone/stdio path; confirmed decision (10503) supersedes its mandatory use as a hosted HTTP precondition. The Desktop cutover history concerns independent floor, authentication, holder-stop, and recovery checks surrounding the Python gate.

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names cmd/ws-mcp/agent_mcp.go, internal/wsagent/claude*.go, internal/mcp/playbook_vars.go, and desktop/electron/*.cjs under agents-plugin-tool/. |
| scope.surface | cross-module | agents-plugin-tool/cmd/ws-mcp/dashboard_runner.go#L167-L170 wires agentMCPCommand and agentDaemonMCP into wsagent; desktop/electron/daemon-connect.cjs#L184-L218 controls daemon startup and replacement. |
| scope.new_public_symbol | no | Phase 1 changes existing agentMCPCommand, Claude MCP config generation, and Desktop Python gate/removal paths; confirmed Decisions add no public API symbol. |
| scope.new_type_contract | no | agents-plugin-tool/internal/wsagent/backend.go#L259-L268 MCPCommand and mcp_session.go#L96-L101 MCPSession carry the same fields; decision (10503) specifies an empty existing Command field and non-nil WSMCP. |
| scope.test_surface | existing | agents-plugin-tool/cmd/ws-mcp/agent_mcp_test.go#L564-L599, internal/wsagent/claude_lead_plugins_test.go#L139-L180, internal/mcp/cli_command_test.go, and desktop/test/*.test.cjs already exercise touched surfaces. |
| complexity.reuse_points | confirmed | agents-plugin-tool/cmd/ws-mcp/agent_mcp.go#L69-L93 supplies hosted metadata before Python lookup; agentDaemonMCP#L40-L67 already omits Python; Claude config functions and Desktop injected lifecycle/spawn seams exist. |
| complexity.side_effect_risk | moderate | Phase 1 changes cold start, daemon replacement, lead/worker MCP setup, and local-page routing; agents-plugin-tool/desktop/electron/daemon-connect.cjs#L184-L218 and internal/wsagent/runner_process.go#L528-L592. |
| risk.correctness | moderate | Both Python gates must change in one landing; Claude HTTP versus stdio selection must preserve non-nil WSMCP and reject empty stdio Command, per confirmed decision (10503). |
| risk.fit | moderate | Confirmed decision (10504) retains staged standalone Python assets while checking hosted Codex/AGY plugin isolation; agents-plugin-tool/internal/wspackage/hosted.go#L14-L17 and internal/wsagent/codex.go#L190-L202 and internal/wsagent/codex.go#L552-L558. |
| risk.test | moderate | Existing missing-Python assertions cover agentMCPPython rather than complete hosted startup; desktop/package.json#L9 includes contributor scripts requiring Python, so end-user no-Python smoke is a separate check. |
| risk.security_or_contract | moderate | Claude MCP bearer carrier, session binding, and Desktop local-page admission surround changed paths; agents-plugin-tool/internal/wsagent/claude_lead_plugins.go#L59-L73, internal/wsagent/mcp_session.go#L184-L199, desktop/electron/local-pages.cjs#L43-L59; compatibility remains confirmed T0. |

## Phases

### Phase 1: Optional Daemon Python Lookup and Desktop Python Startup Gate Removal

1. **Daemon optional Python lookup (`agents-plugin-tool/cmd/ws-mcp/`, `agents-plugin-tool/internal/wsagent/`):**
   - Update `cmd/ws-mcp/agent_mcp.go` so missing Python, including an unresolvable `WS_MCP_HOLDER_PYTHON` override, leaves `Command` and `Args` empty while still returning valid hosted env/plugin metadata (`spec.WSMCP` stays non-nil). Make lookup optional at `agentMCPCommand`; keep `agentMCPPython`'s explicit-interpreter existence check and error returns, so an invalid override does not silently select another PATH interpreter. Reuse `hostedMCPCommand` (`agent_mcp.go:69-93`), which already resolves this metadata independently of Python; Werk/durable uses the already Python-free `agentDaemonMCP` path (`runner_create.go:369-374`).
   - Update `internal/wsagent/claude.go:650` and `claude_lead_plugins.go:64` to fail cleanly with a descriptive error if the rare no-HTTP-route stdio fallback is hit with an empty or whitespace-only `Command`. Existing selection points are `claudeWorkerMCPConfig` and `claudeLeadMCPConfig`; the lead's existing default error handles nil `WSMCP` rather than an empty command. Preserve HTTP selection precedence, retain the lead's "no ws-mcp to attach" diagnostic, and mention both missing Python 3 (`python3`/Windows `py`) and an invalid `WS_MCP_HOLDER_PYTHON` override as fallback-unavailable causes. Codex/AGY already reject fresh hosted starts without an HTTP route (`codex.go:177-178`, `agy.go:322-323`), and Pi requires an authenticated HTTP session (`pirpc_process.go:116-121`); these paths have no Python stdio fallback to receive the empty command.
   - Audit normal hosted Codex lead startup and AGY startup for spurious standalone-plugin `python3` spawns. `internal/wsagent/codex.go:190-202` disables plugins only for ephemeral/web-research/board-explorer/RigStudio starts; ordinary thread configuration overrides `ws` and disables `wsflow` at `codex.go:552-558`. Installed-plugin behavior at app-server startup and AGY plugin isolation remain unverified until runtime checks, as required by decision (10504).
   - Check hosted fallback wording at `internal/mcp/playbook_vars.go:137,152-157` and its retirement redirect caller `playbook_tools.go:219-225`. `internal/wsagent/hosted_plugins.go:64-76` initially clears and then overlays `WS_MCP_CLI_NAME` from the package manifest; `agents-plugin-wsflow/.claude-plugin/plugin.json:29` supplies `wsflow-cli`, pinned by `cmd/ws-mcp/hosted_plugin_package_test.go:170`. The Python illustrative fallback applies to keyless/unregistered or missing-CLI-name contexts; hosted leads receive mail directly from the daemon (`dashboard_runner.go:160-163`). Under decision (10504), scope any necessary hosted-only wording change by established hosted session context, preserving `HostedPluginEnvironment`'s CLI name and standalone CLI fallback behavior.
   - Keep the helper-level `TestAgentMCPPythonResolution` assertions (`cmd/ws-mcp/agent_mcp_test.go:564-599`) for missing Python and an invalid configured interpreter; optionality belongs to the caller. `TestAgentMCPCommandFailsWithoutBuildInputs` checks package staging and must continue to fail for that cause. Add command-level cases proving both missing Python and an invalid override return valid hosted metadata with empty `Command`/`Args`, and hosted lead/worker startup cases with no Python on `PATH` and `WS_MCP_HOLDER_PYTHON` unset across Claude, Codex, AGY, Pi, and the already Python-free Werk path. Existing reuse points include `TestAgentMCPHostedWorkerDescriptorThroughProxy`, `TestClaudeLeadMCPArgs`, `TestClaudeWorkerMCPOverHTTP`, and `TestClaudeLeadMCPOverHTTP`.
   - Add Claude lead and worker config cases for HTTP available plus empty `Command` (HTTP wins), no HTTP plus empty/whitespace-only `Command` (actionable Python/stdio-unavailable error before spawn), and no HTTP plus available Python (existing stdio fallback remains usable). Cover both absent interpreters and an invalid configured interpreter in the command-level/diagnostic assertions.
   - Retain the available-Python stdio fallback shape checked by `cmd/ws-mcp/self_spawn_guard_test.go:1185-1194` (`launcher := filepath.Join(..., "ws-mcp-launcher.py")` and `cmd.Args = append(prefix, launcher, "serve", "--stdio")`); verify its self-spawn fixtures with the optional lookup.
2. **Desktop startup gate removal (`agents-plugin-tool/desktop/`):**
   - Remove the Python 3 startup/replacement refusal in `desktop/electron/daemon-connect.cjs:188-190,213`, its Python-only constants/refusal mapping/error metadata/exports (`:11,22,37,73-76,508-509`), probe code and export in `identity.cjs:82-134`, wiring in `runtime-manager.cjs:65,169` and `daemon-lifecycle.cjs:53`, and copied Python failure metadata in `runtime-manager-recovery.cjs:103`.
   - Remove `desktop/ui/python-missing.html` and its routes/exports in `main-policy.cjs:190-193,231-237`, `navigation.cjs:13-14,100`, `local-pages.cjs:47,349`, and `window-chrome.cjs:349`. Clean corresponding stale comments in `navigation.cjs:6`, `local-preload.cjs:2-3`, `close.cjs:248`, `daemon-lifecycle.cjs:22`, and `runtime-manager-cutover.cjs:96`.
   - Remove only Python-specific keys at `i18n-{en,ko}.cjs:180-181,193` and English-string mappings at `i18n.cjs:32,43`; the intervening notice/refusal keys at lines 182-192 serve unrelated paths. Update `desktop/README.md:23,151` to drop the end-user prerequisite and obsolete Python-guide mention; contributor Python build scripts remain excluded.
   - Update Desktop Electron tests to verify daemon start and replacement succeed with no `python`/`python3`/`py` on `PATH` and `WS_MCP_HOLDER_PYTHON` unset. Existing references occur in `desktop/test/{daemon-connect,daemon-lifecycle,identity,runtime-manager,main,navigation,local-pages,daemon-notice,i18n,strip-page,titlebar,window-chrome,remote-lock-cutover,shell-runtime}.test.cjs`; remove obsolete probe fixtures and Python-page expectations while retaining independent lifecycle/navigation checks.
3. **Verification:**
   - From `agents-plugin-tool/`: run `go test -count=1 ./cmd/ws-mcp` (includes `TestAgentMCP*`, hosted-package tests, and `TestSelfSpawnGuard`/`TestSelfSpawn*Fixtures`) and the affected `./internal/wsagent` package tests, including `TestCommonCodeHasNoHarnessNameBranch`, `TestClaude*`, and the new no-Python backend cases. For touched renderer wording, run `go test -count=1 ./internal/mcp -run '^(TestMailboxCLICommandName|TestMailboxWaitCommandRenderVariable|TestPlaybookPrint.*|TestPlaybookReservedNamespaceVarsFullWs|TestReservedNamespaceVarsDoNotRequireFrontmatter)$'`. There is no existing `TestPlaybookVars*` test.
   - From `agents-plugin-tool/desktop/`: run `npm test` (`package.json:9`) for Electron unit tests and package-script regression coverage. This contributor suite includes Python-based build-script tests (`scripts/assemble-daemon-input.test.js:13`), so run end-user no-Python start/replacement checks separately from it.
   - Cross-OS parity & real no-Python verification from `agents-plugin-tool/`: `go test ./internal/wstestutil -run '^TestWindowsTestStaticGuards$'`, `GOOS=windows go vet ./...`, `GOOS=linux go vet ./...`, and an isolated no-Python `PATH` smoke check (including daemon restart with hosted agents rejoining; Windows ThinkPad check if available). Record actual backend/OS coverage and unavailable runtime plugin checks without claiming static evidence proves installed-plugin isolation.
