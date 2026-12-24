---
title: README.md 전면 최신화 및 Claude/Codex 단독 하네스 플러그인 Soft Deprecation 안내
review:
  design: pending
  completeness: pending
---

# Refresh README.md and Place Standalone Claude/Codex Harness Plugins on Soft Deprecation Path

## Background

Root `README.md` has drifted behind current Werkschaft releases and runtime capabilities:

- Desktop availability still states `Latest v0.54.2` with macOS DMG, Windows portable, and Linux AppImage listed as unpublished (`README.md:91-94`), whereas `v0.56.2` is live, `origin/develop` is at `0.57.0-dev` (`agents-plugin-wsflow/runtime.json:2-7`, `AGENTS.md:327`), and the Electron Desktop shell has been standard since `0.55+` (`agents-plugin-tool/desktop/README.md:3-20`).
- The supported harness matrix lists four backends (Claude, Codex, Antigravity, Pi) and omits the fifth built-in hosted backend `Werk` (`README.md:67-74` vs `agents-plugin-tool/internal/wsagent/registration.go:226-235`).
- Hosted Werkschaft capabilities (dashboard + whiteboard operating model, pre-router sidecar, tracker/wiki, remote relay/desktop control, and multiplexers) versus standalone agentless boundaries (`WS_MCP_NO_AGENT=1`) are under-described (`README.md:203-209`, `agents-plugin-wsflow/.claude-plugin/plugin.json:17-33`).
- Standalone Claude and Codex CLI harness plugins are still presented alongside Desktop in the primary support matrix (`README.md:67-74`) with actionable install commands in the collapsed Advanced block (`README.md:198-236`), and `ai-docs/manuals/codex-integration.md:38-44` still references stale `$ws:<skill-name>` naming instead of `$wsflow:`.

Owner directed refreshing `README.md` when timing permits and explicitly placing standalone Claude/Codex harness `ws` plugins on a soft deprecation path, directing users to Werkschaft Desktop/Dashboard as the canonical experience while preserving existing standalone installs for now.

## Decisions

- **(7515) Scope — Tier 1 README refresh + non-breaking soft deprecation banners (`a`, Owner confirmed):**
  - Refresh root `README.md` thoroughly for current Werkschaft (current release/Electron Desktop shell, all five built-in hosted backends including `Werk`, hosted dashboard/whiteboard/sidecar capabilities vs standalone agentless limits, and demoting standalone Claude/Codex CLI harness plugins out of the primary support matrix into a clearly labeled **Deprecated / Legacy** section directing users to Werkschaft).
  - Update `ai-docs/manuals/codex-integration.md` (document deprecation posture and fix stale `$ws:<skill-name>` -> `$wsflow:` reference) and record the soft-deprecation notice in `CHANGELOG.md`.
  - Emit a clear, non-breaking deprecation warning banner (pointing users to Werkschaft Desktop/Dashboard) when running standalone Claude installers (`scripts/install-claude-plugin.sh`, `scripts/install-claude-plugin.ps1`) and when `agents-plugin-wsflow/bin/ws-mcp-launcher.py` is launched in standalone harness-plugin mode — without breaking existing installations or removing marketplace/installer files.
  - *Rejected:* Docs-only refresh without installer/launcher deprecation banners (`7515=b`); scheduling a concrete removal version and shrinking `ai-docs/ship/ws.md:140-146` marketplace gates in this ticket (`7515=c`, deferred to a future sunset ticket).
- **(7516) Intake timing — stage in `todo/` first (`a`, Owner confirmed):**
  - Keep this ticket in `todo/` so it does not compete with the active `0.57.0-dev` cutover drain; promote to `ready/` ahead of the `0.57.0` release or when an implementation slot opens.
  - *Rejected:* Immediate `ready/` promotion into the active queue (`7516=b`).
- **(7640) Compatibility tier — T0 transparent (compat, auto-confirmed):**
  - Documentation refreshes and non-breaking stderr/console deprecation notices change no MCP tool schema, `/mcp` hello, config/manifest format, or on-disk store. Existing standalone installs, `.claude-plugin/marketplace.json`, `.agents/plugins/marketplace.json`, `agents-plugin-wsflow/bin/wsflow-cli`, and `ai-docs/ship/ws.md:140-146` release checks remain intact and functional.
- **(7641) Launcher warning safety guardrail (announced, auto-confirmed):**
  - The deprecation notice in `agents-plugin-wsflow/bin/ws-mcp-launcher.py` MUST write strictly to `stderr` (never `stdout`, preserving JSON-RPC stdio framing) and MUST trigger only in standalone harness-plugin mode — never during hosted Werkschaft dashboard sessions.
- **(7642) Target release accuracy at implementation time (announced, auto-confirmed):**
  - Update version numbers, artifact availability, and feature summaries in `README.md` against the actual release/repo state at the time Phase 1 executes (do not hard-code obsolete `v0.54.2` caveats or claim unshipped capabilities).

## Constraints

- **Convention:** `agents-plugin-wsflow/` -> `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/wsflow-mirroring.md`.
- **Convention:** `agents-plugin-tool/internal/` (if any helper/test is touched) -> `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/testing.md`.
- **Out of scope (deferred from `(7515)`):** Do NOT delete `.claude-plugin/marketplace.json`, `.agents/plugins/marketplace.json`, `scripts/install-claude-plugin.{sh,ps1}`, `agents-plugin-wsflow/bin/wsflow-cli`, or modify `ai-docs/ship/ws.md:140-146` dual-marketplace release checks. Hard removal and target sunset version belong to a separate future ticket.
- **No JSON-RPC corruption:** Launcher deprecation notices must never write to `stdout` and must never alter exit codes or startup handshake behavior.
- **Cross-platform installer parity:** Keep deprecation notice wording and non-blocking behavior consistent between `scripts/install-claude-plugin.sh` (macOS/Linux) and `scripts/install-claude-plugin.ps1` (Windows).
- **Shipped-surface neutrality:** Any deprecation text emitted by `agents-plugin-wsflow/bin/ws-mcp-launcher.py` or `scripts/install-claude-plugin.*` must remain downstream-neutral and must not mention `devenv`-only paths or internal operational state.

## Phases

### Phase 1: Refresh README.md and Add Soft-Deprecation Banners for Standalone Claude/Codex Plugins

- **Root `README.md` refresh:**
  - Update desktop version/release availability and Electron shell overview to match current shipped reality (`README.md:76-126`).
  - Update the supported harness matrix (`README.md:67-74`) to include all five built-in hosted backends (`Claude`, `Codex`, `Antigravity`, `Werk`, `Pi`) and demote standalone Claude/Codex CLI harness plugins out of the primary matrix.
  - Refresh the product/workflow overview to accurately summarize hosted Werkschaft capabilities (dashboard + whiteboard decision queue, pre-router sidecar, multi-harness orchestration, tracker/wiki, optional companion) and clearly explain the standalone agentless boundary (`WS_MCP_NO_AGENT=1`).
  - Re-title and rewrite the collapsed `Advanced: CLI and Plugin Installation` block (`README.md:198-236`) as an explicitly **Deprecated / Legacy** standalone Claude/Codex plugin path with a clear migration pointer to Werkschaft Desktop/Dashboard while retaining accurate legacy install notes for existing users.
- **Documentation & manual alignment:**
  - Update `ai-docs/manuals/codex-integration.md` to reflect standalone plugin soft deprecation and correct the stale `$ws:<skill-name>` reference (`:38-44`) to `$wsflow:`.
  - Add a brief soft-deprecation entry to `CHANGELOG.md` under the target release section (or Unreleased).
- **Non-breaking installer & launcher soft-deprecation warnings:**
  - Print a concise, non-blocking deprecation notice pointing to Werkschaft Desktop/Dashboard in both `scripts/install-claude-plugin.sh` and `scripts/install-claude-plugin.ps1` without changing install exit codes or behavior.
  - Emit a concise `stderr`-only deprecation notice in `agents-plugin-wsflow/bin/ws-mcp-launcher.py` strictly when launched in standalone harness-plugin mode (never when launched in hosted Werkschaft mode), preserving JSON-RPC `stdout` and startup behavior.
- **Verification:**
  - Run existing launcher Python/Go tests covering `ws-mcp-launcher.py` and installer/mirroring tests covering `agents-plugin-wsflow/` (verifying zero `stdout` pollution in MCP stdio mode, zero warning emission in hosted mode, and warning emission on `stderr` in standalone mode).
  - Verify `README.md` links, version strings, backend list, and `codex-integration.md` `$wsflow:` references against live repository manifests.
  - Verify existing marketplace manifests and `ai-docs/ship/ws.md:140-146` checks remain intact.
