---
title: README.md 전면 최신화 및 Claude/Codex 단독 하네스 플러그인 Soft Deprecation 안내
review:
  design: pending
  completeness: pending
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 13f335762d05d0a3
sage-review-completeness-reviewed: 13f335762d05d0a3
promoted: 2026-12-26
completed: 2026-12-26
---

# Refresh README.md and Place Standalone Claude/Codex Harness Plugins on Soft Deprecation Path

## Background

Root `README.md` has drifted behind current Werkschaft releases and runtime capabilities:

- Desktop availability still states `Latest v0.54.2` with macOS DMG, Windows portable, and Linux AppImage listed as unpublished (`README.md:91-94`, plus `README.md:122-123` stating `v0.54.2` ships no `Werkschaft-SHA256SUMS`), whereas the latest `main` release tag is `v0.56.2` (`AGENTS.md:75`, `git tag`) and `develop` carries `wsflow@0.57.0` with `release_tag: v0.57.0` (`agents-plugin-wsflow/runtime.json:3-8`, `AGENTS.md:197`), and the Electron Desktop shell has been standard since `0.55+` (`agents-plugin-tool/desktop/README.md:3-20`).
- The supported harness matrix lists four backends (Claude, Codex, Antigravity, Pi) and omits the fifth built-in hosted backend `Werk` (`README.md:67-74` vs `agents-plugin-tool/internal/wsagent/registration.go:229`).
- Hosted Werkschaft capabilities (dashboard + whiteboard operating model, pre-router sidecar, tracker/wiki, remote relay/desktop control, and multiplexers) versus standalone agentless boundaries (`WS_MCP_NO_AGENT=1`) are under-described (`README.md:203-209`, `agents-plugin-wsflow/.claude-plugin/plugin.json:17-35`).
- Standalone Claude and Codex CLI harness plugins are still presented alongside Desktop in the primary support matrix (`README.md:67-74`) with actionable install commands in the collapsed Advanced block (`README.md:198-236`), and `ai-docs/manuals/codex-integration.md:25` (`## Plugin Operations`) still references stale `$ws:<skill-name>` naming instead of `$wsflow:`.

Owner directed refreshing `README.md` when timing permits and explicitly placing standalone Claude/Codex harness `ws` plugins on a soft deprecation path, directing users to Werkschaft Desktop/Dashboard as the canonical experience while preserving existing standalone installs for now.

## Decisions

- **(7515) Scope — Tier 1 README refresh + non-breaking soft deprecation banners (`a`, Owner confirmed):**
  - Refresh root `README.md` thoroughly for current Werkschaft (current release/Electron Desktop shell, all five built-in hosted backends including `Werk`, hosted dashboard/whiteboard/sidecar capabilities vs standalone agentless limits, and demoting standalone Claude/Codex CLI harness plugins out of the primary support matrix into a clearly labeled **Deprecated / Legacy** section directing users to Werkschaft).
  - Update `ai-docs/manuals/codex-integration.md` (document deprecation posture and fix stale `$ws:<skill-name>` -> `$wsflow:` reference) and record the soft-deprecation notice in `CHANGELOG.md`.
  - Emit a clear, non-breaking deprecation warning banner (pointing users to Werkschaft Desktop/Dashboard) when running standalone Claude installers (`scripts/install-claude-plugin.sh`, `scripts/install-claude-plugin.ps1`) and when `agents-plugin-wsflow/bin/ws-mcp-launcher.py` is launched in standalone harness-plugin mode — without breaking existing installations or removing marketplace/installer files.
  - *Rejected:* Docs-only refresh without installer/launcher deprecation banners (`7515=b`); scheduling a concrete removal version and shrinking `ai-docs/ship/ws.md:143-146` marketplace gates in this ticket (`7515=c`, deferred to a future sunset ticket).
- **(7516) Intake timing — stage in `todo/` first (`a`, Owner confirmed):**
  - Keep this ticket in `todo/` so it does not compete with the active `0.57.0-dev` cutover drain; promote to `ready/` ahead of the `0.57.0` release or when an implementation slot opens.
  - *Rejected:* Immediate `ready/` promotion into the active queue (`7516=b`).
  - Trigger met 2026-12-26 13:15 KST: Owner cleared promoting this ticket to `ready/` now.
- **(7640) Compatibility tier — T0 transparent (compat, auto-confirmed):**
  - Documentation refreshes and non-breaking stderr/console deprecation notices change no MCP tool schema, `/mcp` hello, config/manifest format, or on-disk store. Existing standalone installs, `.claude-plugin/marketplace.json`, `.agents/plugins/marketplace.json`, `agents-plugin-wsflow/bin/wsflow-cli`, and `ai-docs/ship/ws.md:143-146` release checks remain intact and functional.
- **(7641) Launcher warning safety guardrail (announced, auto-confirmed):**
  - The deprecation notice in `agents-plugin-wsflow/bin/ws-mcp-launcher.py` MUST write strictly to `stderr` (never `stdout`, preserving JSON-RPC stdio framing) and MUST trigger only in standalone harness-plugin mode — never during hosted Werkschaft dashboard sessions.
- **(7642) Target release accuracy at implementation time (announced, auto-confirmed):**
  - Update version numbers, artifact availability, and feature summaries in `README.md` against the actual release/repo state at the time Phase 1 executes (do not hard-code obsolete `v0.54.2` caveats or claim unshipped capabilities).
- **(8740) Launcher notice trigger predicate (technical, auto-confirmed from fact grounding):**
  - Emit the launcher deprecation notice only when `not hosted and mode == "mcp"` in `main()` of `agents-plugin-wsflow/bin/ws-mcp-launcher.py`, once per stdio serve start, before `proxy_serve(...)`. `hosted` is the existing `WS_MCP_HOSTED_PACKAGE == "1"` flag (set by every hosted launch via `hostedMCPCommand`, `agents-plugin-tool/cmd/ws-mcp/agent_mcp.go:88`); `mode` is the existing `proxy_mode(argv)` result.
  - *Rejected:* Emitting on every non-hosted invocation — `cli` mode (`wsflow-cli`, hooks, mailbox waits), `lifecycle` mode (`daemon-start`, whose JSON goes to stdout), and inspection (`version`, `runtime info`) run per call and would repeat the notice or mix it into machine-read output. *Rejected:* Keying on `WS_MCP_NO_AGENT=1` — it is a tool-policy flag, not a hosting signal; `WS_MCP_HOSTED_PACKAGE` is the launcher's existing hosted discriminator.
- **(8741) Launcher notice fails open and stays bounded (technical, auto-confirmed from design review):**
  - Wrap the stderr write so any failure (closed or broken stderr pipe, encoding error) is swallowed and never changes the exit code or the stdio startup handshake. Frequency is once per stdio serve start, i.e. once per standalone Claude Code or Codex session; that is the accepted noise bound.
- **(8742) Verify hosted Claude never starts the staged plugin's own MCP server (technical, auto-confirmed from design review):**
  - Hosted Claude launches with `--strict-mcp-config --mcp-config <generated>` plus `--plugin-dir` for the staged package (`agents-plugin-tool/internal/wsagent/claude.go:495`, `:506-507`); `HostedPluginEnvironment` (`agents-plugin-tool/internal/wsagent/hosted_plugins.go:38`) reads the staged `.claude-plugin/plugin.json` env. During implementation, confirm that `--strict-mcp-config` keeps the staged manifest's `mcpServers.wsflow` entry (which lacks `WS_MCP_HOSTED_PACKAGE`) from starting. If it can start, extend the hosted-silence test to cover that path and make the predicate exclude it.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for `agents-plugin-wsflow/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`, only if a helper/test there is touched)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`, only if a helper/test there is touched)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`, only if a helper/test there is touched)
- **Out of scope (deferred from `(7515)`):** Do NOT delete `.claude-plugin/marketplace.json`, `.agents/plugins/marketplace.json`, `scripts/install-claude-plugin.{sh,ps1}`, `agents-plugin-wsflow/bin/wsflow-cli`, or modify `ai-docs/ship/ws.md:143-146` dual-marketplace release checks. Hard removal and target sunset version belong to a separate future ticket.
- **No JSON-RPC corruption:** Launcher deprecation notices must never write to `stdout` and must never alter exit codes or startup handshake behavior.
- **Cross-platform installer parity:** Keep deprecation notice wording and non-blocking behavior consistent between `scripts/install-claude-plugin.sh` (macOS/Linux) and `scripts/install-claude-plugin.ps1` (Windows).
- **Shipped-surface neutrality:** Any deprecation text emitted by `agents-plugin-wsflow/bin/ws-mcp-launcher.py` or `scripts/install-claude-plugin.*` must remain downstream-neutral and must not mention `devenv`-only paths or internal operational state.

## Prior Decisions

- 8d3831ec91 (2026-12-02, commit): "Saved actual GitHub Latest API response is v0.54.2 ... DMG, portable ZIP, AppImage and Werkschaft-SHA256SUMS" (261201-feat-ws-cross-platform-packaging-and-launch-surface Phase 3, truthful GUI downloads) — bearing: supports
- a1425d4b79 (2026-12-25, commit): "Governed by ticket 261225-feat-oss-third-party-notices-and-about-ui ... decisions 7842, 7849, 7852." (added the README `THIRD_PARTY_NOTICES.md` line) — bearing: constrains
- c7ce758d46 (2026-12-25, commit): "Non-binding manuals; cited anchors (#plugin-operations, #rig-studio-preview) preserved per Research." (codex-integration.md compression) — bearing: constrains
- 11f975fb7f (2026-11-19, commit): "Hosted stdio still runs Python, never the daemon executable as a stdio server" — bearing: constrains
- 261214-feat-subagent-mail-debounce-and-batch-deprecation (2026-12-14, commit): "docs(tickets): record Phase 3 result for spawn_batch soft deprecation" — bearing: supports
- e0ea4383b0 (2026-11-15, commit): "Owner approved the commit as (945)=a; the edit is the owner's own working-tree change." (README Werkschaft rename wording) — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | README.md, CHANGELOG.md, ai-docs/manuals/codex-integration.md, scripts/install-claude-plugin.sh, scripts/install-claude-plugin.ps1, agents-plugin-wsflow/bin/ws-mcp-launcher.py, plus test files under agents-plugin-wsflow/tests/ and scripts/ |
| scope.surface | public-interface | shipped launcher stderr output and installer console output change; README/manual text; no MCP schema, hello, manifest or store change per (7640) |
| scope.new_public_symbol | no | notice is an output line; no new function, tool, flag or env var required by (8740) |
| scope.new_type_contract | no | none |
| scope.test_surface | existing | new cases in agents-plugin-wsflow/tests/test_ws_mcp_launcher_proxy_main.py, test_ws_mcp_launcher_hosted.py, scripts/test_install_claude_plugin.py; test_shipped_surfaces_downstream_neutral.py rerun |
| complexity.reuse_points | confirmed | hosted flag ws-mcp-launcher.py:2543, proxy_mode :2440, unconditional stderr precedent :2599, installer warn() install-claude-plugin.sh:14, Write-Warning install-claude-plugin.ps1:166 |
| complexity.side_effect_risk | moderate | launcher main() runs on every standalone stdio start; any stdout write breaks JSON-RPC framing; installer runs under set -euo pipefail and ErrorActionPreference Stop |
| risk.correctness | moderate | predicate must exclude hosted launches (WS_MCP_HOSTED_PACKAGE=1 via agent_mcp.go:88) and cli/lifecycle/inspection modes; README version/artifact claims must match live Latest per (7642) |
| risk.fit | low | additive stderr/console lines following existing launcher and installer output patterns; docs edits within existing sections |
| risk.test | moderate | stdout/stderr separation and hosted-mode silence need new assertions; scripts/test_install_claude_plugin.py is not referenced by any CI workflow |
| risk.security_or_contract | low | T0 per (7640); stdout framing guarded by (7641); downstream-neutral text checked by test_shipped_surfaces_downstream_neutral.py |

## Phases

### Phase 1: Refresh README.md and Add Soft-Deprecation Banners for Standalone Claude/Codex Plugins

- **Root `README.md` refresh:**
  - Update desktop version/release availability and Electron shell overview to match current shipped reality (`README.md:76-127`, including the `v0.54.2` checksum caveat at `README.md:122-126`).
  - Update the supported harness matrix (`README.md:67-74`) to include all five built-in hosted backends (`Claude`, `Codex`, `Antigravity`, `Werk`, `Pi`) and demote standalone Claude/Codex CLI harness plugins out of the primary matrix.
  - Refresh the product/workflow overview to accurately summarize hosted Werkschaft capabilities (dashboard + whiteboard decision queue, pre-router sidecar, multi-harness orchestration, tracker/wiki, optional companion) and clearly explain the standalone agentless boundary (`WS_MCP_NO_AGENT=1`).
  - Re-title and rewrite the collapsed `Advanced: CLI and Plugin Installation` block (`README.md:198-236`) as an explicitly **Deprecated / Legacy** standalone Claude/Codex plugin path with a clear migration pointer to Werkschaft Desktop/Dashboard while retaining accurate legacy install notes for existing users.
- **Documentation & manual alignment:**
  - Update `ai-docs/manuals/codex-integration.md` to reflect standalone plugin soft deprecation and correct the stale `$ws:<skill-name>` reference (`:25`, under `## Plugin Operations`; keep that heading's `#plugin-operations` anchor) to `$wsflow:`.
  - Add a brief soft-deprecation entry to `CHANGELOG.md` under the target release section (or Unreleased).
- **Non-breaking installer & launcher soft-deprecation warnings:**
  - Print a concise, non-blocking deprecation notice pointing to Werkschaft Desktop/Dashboard in both `scripts/install-claude-plugin.sh` and `scripts/install-claude-plugin.ps1` without changing install exit codes or behavior. Existing output helpers: `warn()` (`scripts/install-claude-plugin.sh:14`, under `set -euo pipefail` at `:7`) and `Write-Warning` (`scripts/install-claude-plugin.ps1:166`, under `$ErrorActionPreference = 'Stop'` at `:17`).
  - Emit a concise `stderr`-only deprecation notice in `agents-plugin-wsflow/bin/ws-mcp-launcher.py` strictly when launched in standalone harness-plugin mode (never when launched in hosted Werkschaft mode), preserving JSON-RPC `stdout` and startup behavior. Trigger per `(8740)`: `hosted` flag at `ws-mcp-launcher.py:2543`, `mode = proxy_mode(argv)` at `:2552` (`proxy_mode` at `:2440`), stdio serve at `:2655-2656`. Precedent for unconditional stderr lines: `ws-mcp-launcher.py:2599` (`note()` at `:63` is debug-gated and unsuitable). Standalone manifests that reach this path: `agents-plugin-wsflow/.claude-plugin/plugin.json` (Claude) and `agents-plugin-wsflow/.mcp.json` (Codex), both `serve --stdio` without `WS_MCP_HOSTED_PACKAGE`. `agents-plugin-tool/internal/wspackage/generated/` copies are gitignored (`.gitignore:26`); no mirror edit is needed.
- **Verification:**
  - Run existing launcher Python/Go tests covering `ws-mcp-launcher.py` and installer/mirroring tests covering `agents-plugin-wsflow/` (verifying zero `stdout` pollution in MCP stdio mode, zero warning emission in hosted mode, and warning emission on `stderr` in standalone mode). Add these launcher assertions as new cases in existing suites (`agents-plugin-wsflow/tests/test_ws_mcp_launcher_proxy_main.py`, `agents-plugin-wsflow/tests/test_ws_mcp_launcher_hosted.py`); CI runs `python -m unittest discover -s ../agents-plugin-wsflow/tests` (`.github/workflows/ws-mcp-ci.yml:497`).
  - Extend `scripts/test_install_claude_plugin.py` (asserts `returncode == 0` at `:72`, `:187`) to check the installer notice and unchanged exit code; it is not wired into CI, so run it directly (`python3 -m unittest scripts/test_install_claude_plugin.py` from repo root).
  - Run `agents-plugin-wsflow/tests/test_shipped_surfaces_downstream_neutral.py` (scans `scripts/install-claude-plugin.sh`, `:83`) to keep notice text downstream-neutral.
  - Verify `README.md` links, version strings, backend list, and `codex-integration.md` `$wsflow:` references against live repository manifests.
  - Verify existing marketplace manifests and `ai-docs/ship/ws.md:143-146` checks remain intact.

### Result (1336551bc8) - 2026-12-26

- **Landed:** `821f1d1d29` (launcher and installer notices plus tests), `08438d8269` (README, `codex-integration.md`, CHANGELOG), `1336551bc8` (lite-review test repair).
- **Launcher:** `emit_standalone_deprecation_notice` writes `STANDALONE_DEPRECATION_NOTICE` to stderr only and swallows any write failure. `main()` calls it only when `not hosted and mode == "mcp"`, just before `proxy_serve`, per `(8740)`/`(8741)`.
- **`(8742)` verified by code; no predicate change needed:**
  - The staged hosted root only locates the launcher for the hosted stdio command (`agent_mcp.go:28`, which sets `WS_MCP_HOSTED_PACKAGE=1`).
  - Claude `--plugin-dir` comes only from `Profile.PluginPaths` (`claude.go:506`).
  - Hosted leads disable installed ws/wsflow plugins (`claude_lead_plugins.go`).
  - Workers run `--strict-mcp-config` and refuse launch when an MCP server outside the profile appears.
- **Installers:** `install-claude-plugin.sh` (`warn`) and `.ps1` (`Write-Warning`) print an identical two-line notice before any work. Wording parity is pinned by `NOTICE_LINES` in `scripts/test_install_claude_plugin.py`.
- **Docs:**
  - `README.md`: Latest `v0.56.2` with all desktop formats and `Werkschaft-SHA256SUMS`, checked via `gh release view`. It also covers the Electron shell and all five hosted backends, including Werk.
  - `README.md` features: sidecar, tracker/wiki, Remote Chat and computer use. All exist in `git ls-tree v0.56.2`.
  - `README.md` structure: a hosted-vs-agentless boundary section, and a Deprecated / Legacy section that replaces the Advanced block.
  - `codex-integration.md` gains a soft-deprecation posture and `$wsflow:` naming; the `#plugin-operations` anchor is kept.
  - `CHANGELOG.md` Unreleased gains a `### Deprecated` entry.
- **Verification:**
  - `python3 -m unittest discover -s agents-plugin-wsflow/tests`: 277 run, 1 failure, 5 skipped. The failure is `test_go_string_literals_downstream_neutral` on `agents-plugin-tool/scripts/grammarpack/runtime.go` from base `779827b483`. The diff has no `.go` files and that test scans only Go literals.
  - After the repair, the launcher main/hosted/proxy/capabilities suites pass (77 tests).
  - `python3 -m unittest scripts/test_install_claude_plugin.py` passes. The `.ps1` real entrypoint is skipped because `pwsh` is absent on every available host (disclosed gap).
  - `generate-package-assets.py --check` passes after a local regen.
  - The marketplace JSONs, `wsflow-cli` and `ai-docs/ship` are untouched.
- **Review:** lite review (Main-approved) over `d5caa3e3b2..08438d8269`. `code-review-lite` and `code-review-performance:medium` were both clean with receipts recorded. The lite minor (the `None` stderr subTest) was fixed in `1336551bc8`.
- **Follow-ups:** `site/release-data.js` and `SECURITY.md:127` still cite `v0.54.2`, and the grammarpack downstream-neutral failure pre-dates this change.


## Resolution (2026-12-26)

README refreshed for v0.56.2; standalone Claude/Codex plugins soft-deprecated with stderr-only launcher and installer notices.
