---
title: "ws 플러그인 드롭 및 wsflow 단일 패키지 통합"
---

# Drop the ws distribution and consolidate on wsflow

## Background

Only wsflow was promoted publicly. The parallel ws distribution imposes a
109-file byte-identical mirror tax, six parity guards, and recurring confusion
between hosted and standalone packages. Owner confirmation `(1857)=a` approves
retiring ws distribution and consolidating the two trees in two sequential phases.
The supplied inventory baseline is 149 tracked files in `agents-plugin/`;
recount the inventory before removing it so unique sources survive consolidation.

## Decisions

- Owner `(1857)=a` approved removing ws from Claude/Codex marketplaces and
  installers, then retiring `agents-plugin/`. Keep `agents-plugin-wsflow/` as
  the canonical directory. Both marketplaces already point wsflow there:
  `.claude-plugin/marketplace.json:8-15` and
  `.agents/plugins/marketplace.json:8-23` show the two entries and the existing
  wsflow source path (the Codex path itself is at line 23). Renaming the
  retained directory would add churn for installed wsflow users.
- Owner `(1855)=a`, reaffirmed by `(1857)=a`: standalone wsflow keeps
  `WS_MCP_NO_AGENT=1`, `WS_MCP_NAMESPACE=wsflow`, `WS_MCP_SETUP_TOOL=setup`,
  curated skills/hooks, and conservative defaults. Preserve the four Claude
  differences: `claude.compaction_advisory_enabled=false`,
  `claude.mailbox_drain="notice"`, `claude.status_band_enabled=false`, and
  `claude.mcp_watchdog_enabled=false`; preserve
  `agy.model_wait_timeout_seconds=0`. Sources:
  `agents-plugin-wsflow/.mcp.json:8-11`,
  `agents-plugin-wsflow/config-manifest.json:6-8,25-31,41-43,74-76`, and
  `agents-plugin-wsflow/agy-config-manifest.json:6-9`. Existing aggressive ws
  settings remain opt-in through lead-tune or `~/.ws/config.json`.
- Hosted Werkschaft uses the same wsflow package but explicitly overrides
  `WS_MCP_NO_AGENT="0"` to retain exec and full hosted agent capabilities.
  This is an approved implementation requirement, not current behavior:
  `agents-plugin-tool/internal/wsagent/hosted_plugins.go:34-73` copies the
  manifest environment without that override; the hosted command and rendered
  environment paths are in `agents-plugin-tool/cmd/ws-mcp/agent_mcp.go:67-90,115-131`.
- Compatibility tier: **T0**, conditional on preserving the contracts below.
  Keep `hosted.plugin_package` accepted as a deprecated compatibility key;
  a stored `"ws"` silently resolves to `"wsflow"`, without rewriting the stored
  value. Current readers accept both names in
  `agents-plugin-tool/internal/wsagent/hosted_plugins.go:14-30`; current resource
  selection maps wsflow explicitly and everything else to ws in
  `agents-plugin-tool/internal/wsrsrc/package.go:9-35`. Normalize these existing
  inputs to the single build-owned package while preserving legacy calls and
  display namespaces. The alias is required behavior to implement, not an
  already-existing alias. Old binaries still read either existing string; new
  binaries read both and reopening requires no recovery or data transformation.
- Standalone ws installations are internal/dogfood only. Migrate
  `ws@kang-sw-devenv` to `wsflow@kang-sw-devenv` through the installers; preserve
  existing wsflow installs and unrelated registrations/settings. Current reverse
  migration is visible in `scripts/install-claude-plugin.sh:197-200,312-330`
  and `scripts/install-claude-plugin.ps1:103-121,146-169`.
- No daemon wire protocol, hello version, shared-store shape, tracker event,
  or existing MCP call is removed by this package retirement. Those old-daemon
  surfaces remain T0; do not couple retirement to a minor-version lockout.
  Build-owned assets are selected by `wspackage.Open`/`Embedded`
  (`agents-plugin-tool/internal/wspackage/package.go:25-98`), not a shared-store
  migration. Hosted stages are immutable content-addressed outputs
  (`agents-plugin-tool/internal/wspackage/hosted.go:12-70`); retain old stages,
  allowing old processes to keep reading their inputs. New processes stage
  wsflow without altering old data; reopening uses the same retained inputs.
  Verify both version directions before release per
  `ai-docs/manuals/release-compatibility.md`; a removed legacy call would break
  this T0 contract even if tool discovery refreshed successfully.

## Constraints

- Apply `ai-docs/manuals/shipped-surface-boundary.md` to all three package
  trees: shipped text resolves in downstream projects independently of this repo.
- Apply `ai-docs/manuals/skill-authoring.md` to skills, rsrc, prompts, and
  conventions; retain bootstrap migration semantics during source relocation.
- Apply `ai-docs/manuals/wsflow-mirroring.md` to package skills, rsrc, and hooks
  through Phase 1. Phase 2 explicitly replaces its dual-tree rules with the
  single-package contract; preserve curated wsflow semantics during that change.
- Apply `ai-docs/manuals/ws-mcp.md` to any touched
  `agents-plugin-tool/internal/mcp/` implementation or registry paths.
- Apply `ai-docs/manuals/release-compatibility.md` to tooling internals and
  cross-version surfaces; keep the accepted hosted key and namespace aliases.
- Apply `ai-docs/manuals/performance.md` to tooling: preserve in-memory caching,
  count file operations per action, and select a Storage Type before changing
  persisted data. Successful repeat hosted staging must retain zero file I/O.
- Apply `ai-docs/manuals/config-settings-ui.md` to config/dashboard/AGY manifests
  and any matching registry or catalog changes; keep manifest self-validation
  and user overrides. If dashboard asset changes are needed, also apply
  `ai-docs/manuals/dashboard-style.md`; frontend/generated asset changes also
  require `ai-docs/manuals/frontend-typescript.md` per the path table.
- Run Go tests on remote `w5090`; do not run local `go test` on the Windows V3
  PC. Record the remote checkout revision, commands, and results.
- Retain the native `ws-mcp` tooling name and existing protocol/API semantics;
  retirement concerns the ws plugin distribution. Keep historical references
  when they explain history; update active package instructions and consumers.

## Phases

### Phase 1: Publish and install wsflow only

Remove ws marketplace entries while preserving the wsflow source path. Invert
both Claude installers to snapshot/install wsflow and migrate stale ws enabled
and installed records. Preserve unrelated settings, marketplace records, local
configuration, and existing wsflow installation state. Update installer help
and fallback commands along with the implementation.

Switch CI, release validation, and version authority to wsflow. Locate the
current two-package assumptions with searches for `agents-plugin`, `ws wsflow`,
and `ws@kang-sw-devenv` in:

- `.claude-plugin/marketplace.json`, `.agents/plugins/marketplace.json`;
- `scripts/install-claude-plugin.sh` and `scripts/install-claude-plugin.ps1`;
- `.github/workflows/ws-mcp-release.yml`, `ws-canary.yml`, `ws-mcp-ci.yml`,
  and `werkschaft-tauri-build.yml` under `.github/workflows/`;
- `agents-plugin-tool/scripts/resolve-canary-version.py` and
  `agents-plugin-tool/scripts/bump-ws-version.sh`.

The CI/release touchpoints are currently
`ws-mcp-release.yml:7-15,111-125`, `ws-canary.yml:196-219`,
`ws-mcp-ci.yml:17-23,161-164,285-286,331-332`, and
`werkschaft-tauri-build.yml:97-103`. Version scripts currently read/compare both
packages (`resolve-canary-version.py:37-55`) and write both
(`bump-ws-version.sh:71-89`). Use wsflow as release authority while maintaining
any temporary internal ws metadata needed by Phase 1's remaining dual-tree
guards. Physical consolidation and deletion belong to Phase 2.

Make hosted wsflow's explicit agent-enabled override effective on every hosted
environment path, with the accepted hosted config alias. Update AGENTS.md
Project Orientation and current distribution documentation to describe wsflow
as the only distributed package and the temporary internal source tree accurately.

Verification boundary: validate both marketplaces contain only wsflow; exercise
both installers against isolated home/config fixtures for fresh install, legacy
ws-only, existing wsflow, mixed registrations, and repeat installation. Assert
unrelated entries survive and fallback commands name wsflow. Check canary/release
version resolution and bump fixtures and workflow package assertions. Run
`python3 -m unittest discover agents-plugin-wsflow/tests`; verify standalone
env/defaults and hosted `WS_MCP_NO_AGENT=0` with exec/agent capabilities. Run
relevant hosted/config/command Go tests remotely on w5090. This phase must remain
buildable with both source trees still present.

### Phase 2: Consolidate canonical sources and remove mirror machinery

Depends on the landed Phase 1 Result: ws is no longer distributed and hosted
capabilities no longer depend on selecting the full ws distribution.

Inventory both trees and absorb surviving unique canonical sources into
`agents-plugin-wsflow/`: rsrc, Claude mod hooks, compact-revive-nudge.py,
bin/ws-mcp-launcher.py, Claude effort agents, config/dashboard/AGY manifests,
and shared tests. Retain wsflow identities, curated skills/hooks and defaults;
retire `agents-plugin/` after its consumers resolve to the retained tree.

Simplify embedding, staging, dev resolution and desktop assembly to one source.
Find `PACKAGES`, `packageDirIn`, `StageHosted`, `ResolveHostedPackage`,
`PackageName`, and references to `agents-plugin` across these integration points:

- `agents-plugin-tool/scripts/generate-package-assets.py:15-18,41-65`;
- `agents-plugin-tool/internal/wspackage/package.go:25-98` and
  `agents-plugin-tool/internal/wspackage/hosted.go:12-70`;
- `agents-plugin-tool/internal/wsagent/hosted_plugins.go:14-73` and
  `agents-plugin-tool/internal/wsrsrc/package.go:9-35`;
- `agents-plugin-tool/cmd/ws-mcp/agent_mcp.go:67-90,115-131`;
- `scripts/dev.py:20-27,43-63,97-105,153-157` and
  `agents-plugin-tool/desktop/scripts/assemble-daemon-input.cjs:5-13,36-56`.

Retire obsolete two-tree comparisons in `wsflow_mirror_test.go`,
`wsflow_hooks_mirror_test.go`, `skills_mirror_test.go`, and cross-package
`config_manifest_parity_test.go` comparisons, including six parity guards and
their mirror generators. Keep single-package contracts in
`test_wsflow_skill_bundle.py`, `test_wsflow_runtime_contract.py`,
`claudeagents_test.go`, and config manifest self-validation. Redirect required
resource/skill/effort-agent generation and drift checks to the canonical tree.
Replace dual-tree maintenance rules in `ai-docs/manuals/wsflow-mirroring.md`
and update the AGENTS.md path table/orientation and active manuals on contact.

Verification boundary: package generator generation plus `--check` and
`--inventory`, explicit dev checkout resolution, embedded package reads,
hosted staging, desktop daemon assembly, and release/version scripts must work
from the retained tree alone. Run retained Python package contracts and the
relevant generator/assembly tests. On w5090 run focused Go tests for wspackage,
wsrsrc, wsagent, claudeagents, MCP config manifests and cmd/ws-mcp, then the
appropriate CI suite. Assert stored `hosted.plugin_package="ws"` starts silently
as wsflow without rewriting config; wsflow and unset settings do likewise.
Verify legacy namespace/resource calls and old/new launcher-daemon combinations
within the existing compatible minor still work, with no store or protocol
migration. Confirm old hosted stages remain readable, repeat staging keeps its
file-I/O budget, standalone remains agentless, and hosted exec remains enabled.
Search active consumers for the retired directory and explain remaining
historical/compatibility references. Record final source-backed T0 evidence and
the removed mirror inventory in the Result.
