---
title: "ws 플러그인 드롭 및 wsflow 단일 패키지 통합"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 46af309c269125ce
sage-review-completeness-reviewed: 46af309c269125ce
---

# Drop the ws distribution and consolidate on wsflow

## Background

The current README publicly documents both CLI distributions and uses ws in
its Claude marketplace install example (`README.md#L127-L151`). The parallel ws
distribution imposes a 109-file byte-identical mirror tax, six parity guards,
and recurring confusion between hosted and standalone packages. Owner
confirmation `(1860)=a` (recorded at ticket creation, `98e4ed62`, as `(1857)=a`)
approves retiring ws distribution after `v0.54.1` and consolidating the two
trees in two sequential phases.
The supplied inventory baseline is 149 tracked files in `agents-plugin/`;
recount the inventory before removing it so unique sources survive consolidation.

## Decisions

- Owner `(1860)=a` approved removing ws from Claude/Codex marketplaces and
  installers, then retiring `agents-plugin/`. Keep `agents-plugin-wsflow/` as
  the canonical directory. Both marketplaces already point wsflow there:
  `.claude-plugin/marketplace.json:8-15` and
  `.agents/plugins/marketplace.json:8-23` show the two entries and the existing
  wsflow source path (the Codex path itself is at line 23). Renaming the
  retained directory would add churn for installed wsflow users.
  Supersedes 260513-epic-wsflow-agentless-plugin ("`agents-plugin/` remains
  the canonical full ws distribution") under `(1860)=a`.
- Owner `(1855)=a`, reaffirmed by `(1860)=a`: standalone wsflow keeps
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
  Commit `636363c7b` landed the override after the manifest environment merge
  (`agents-plugin-tool/internal/wsagent/hosted_plugins.go#L65-L77`). The hosted
  command and rendered environment already share it
  (`agents-plugin-tool/cmd/ws-mcp/agent_mcp.go#L67-L90`,
  `agents-plugin-tool/cmd/ws-mcp/agent_mcp.go#L115-L131`).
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
- (1960) A stored `hosted.plugin_package="ws"` behaves exactly as `"wsflow"`
  for newly started hosted sessions: stage wsflow, apply the wsflow manifest
  environment (`WS_MCP_NAMESPACE=wsflow`, `WS_MCP_SETUP_TOOL=setup`), then the
  hosted `WS_MCP_NO_AGENT="0"` override. The hosted MCP server name stays
  `ReservedMCPServer="ws"` (`agents-plugin-tool/internal/wsagent/profile.go:53`),
  so hosted tool prefixes do not change. "Preserving display namespaces" means
  caller-side namespaces: an unset, `ws`, or custom `WS_MCP_NAMESPACE` from an
  old launcher still resolves resources (to the single retained package after
  Phase 2) instead of erroring. Running hosted sessions keep their start-time
  environment until restart. Rejected: keeping an unset namespace for the
  stored `"ws"` value - it would recreate a second package identity on the
  hosted path, while unset hosted config already starts with the wsflow
  namespace (fixed default since 261116-feat-ws-daemon-plugin-package-select)
  and `rsrc/` is byte-identical across both trees today.
  The alias also reaches daemon-wide consumers of `ResolveHostedPackage`:
  - the dashboard Settings catalog (`agents-plugin-tool/cmd/ws-mcp/dashboard.go:223`);
  - the agy model-wait default, which drops from 120 to 0 under wsflow
    (`dashboard.go:684-689`) and so turns off the timers of
    261130-feat-ws-agy-worker-silence-watchdog;
  - the four `claude.*` features the wsflow manifest turns off for hosted
    leads.
  Stored-`"ws"` hosted users therefore move to wsflow's conservative defaults.
  This is the owner-approved alias (T0 bullet above, `(1860)=a`) together with
  `(1855)=a`'s opt-in rule; the CHANGELOG discloses it (see `(1961)=a`).
- Installed-plugin identities are not package sources.
  `hostedPluginPackages = []string{"ws", "wsflow"}`
  (`agents-plugin-tool/internal/wsagent/hosted_plugins.go:16`) names installed
  plugins that hosted Claude leads disable (`claude_lead_plugins.go:30-34`) or
  skip (`werk_skills.go:328,414`). `claude_results.go:133-137` maps
  `mcp__plugin_ws_ws__*` dashboard tool rows. "ws" stays in both places as a
  compatibility identity for pinned ws installs. Removing it would load a
  pinned ws plugin inside hosted leads (a second MCP server, and claude-mod
  hooks firing twice) and drop dashboard tool-row mapping for external leads,
  a T1 regression.
- The ws-only Codex Stop hook (`agents-plugin/.codex-plugin/hooks.json`, a
  mailbox-drain wake wired at ws `.codex-plugin/plugin.json:17`) is retired,
  not absorbed. Adding it to wsflow would change wsflow's curated Codex hook
  set against `(1855)=a`. Migrated Codex users lose mailbox wake, and the
  `(1961)=a` CHANGELOG entry says so.
- T0 invariants Phase 2 must keep and record as evidence:
  - agent and exec tool exposure stays decided by the caller's environment
    (`internal/mcp/process_env.go:529`, `server_inventory.go:305`,
    `server.go:482-490`), not by the package;
  - config manifests stay caller-owned through `WS_MCP_CONFIG_MANIFESTS`
    (`internal/mcp/config_manifest.go:18-27`);
  - literal `"ws"` package callers keep resolving, for example
    `wsrsrc.PackageResources("ws")` in `internal/mcp/tier_routing.go:32`;
    `wspackage.Open`/`Embedded` accept `"ws"` as an alias of the retained
    package;
  - `CLICommandNameFrom` (`internal/mcp/playbook_vars.go:158`) keeps accepting
    `WS_MCP_CLI_NAME=ws-cli`, which pinned ws plugins send
    (`agents-plugin/.claude-plugin/plugin.json:26`), so their rendered CLI
    guidance stays runnable;
  - release workflows do not delete or rename earlier ws release assets,
    because pinned ws launchers download their release by `release_tag`
    (`agents-plugin/bin/ws-mcp-launcher.py:381-383`).
- (1961)=a, owner 2026-11-30: accept and announce the retirement for ws users
  outside the installers. `README.md#L127-L151` publicly directs
  `claude plugin install ws@kang-sw-devenv` and the Codex marketplace exposes
  ws, so marketplace installs are not internal-only; removing the entries
  leaves them pinned at their last version. Phase 1 rewrites the README CLI
  section to install wsflow only, and the `CHANGELOG.md` `## Unreleased` entry
  gives the manual migration for Claude (`claude plugin uninstall
  ws@kang-sw-devenv`, then `claude plugin install wsflow@kang-sw-devenv`) and
  the Codex equivalent. It also states plainly that standalone CLI agent tools
  (`agent.spawn`, exec) are gone: wsflow ships `WS_MCP_NO_AGENT=1`
  (`agents-plugin-wsflow/.mcp.json:8`), and multi-agent orchestration is
  hosted-Werkschaft only. This includes the owner's migrated CLI installs.
  The entry also covers:
  - the loss of the Codex mailbox-wake Stop hook;
  - the tool-prefix change from `mcp__plugin_ws_ws__*` to
    `mcp__plugin_wsflow_wsflow__*`, which stops user permission allow-rules
    keyed to the old prefix from matching (the installers do not rewrite them);
  - the pinned-launcher "update this plugin and restart" refusal at the next
    minor boundary (release-compatibility row 4a), which means "migrate to
    wsflow";
  - for hosted users who stored `hosted.plugin_package="ws"`, the move to
    wsflow defaults (agy model wait 0, the four `claude.*` features off) and
    the opt-in keys that restore them.
  Rejected: (b) keeping a deprecated ws marketplace entry that shows a
  migration notice for one more release, which costs a release of dual-tree
  upkeep; (c) silent removal with the README as the only notice.
- Migrate installer-managed
  `ws@kang-sw-devenv` to `wsflow@kang-sw-devenv` through the installers; preserve
  existing wsflow installs and unrelated registrations/settings. Both installers
  remove the wsflow enabled setting and enable ws
  (`scripts/install-claude-plugin.sh#L197-L200`,
  `scripts/install-claude-plugin.ps1#L108-L121`). The shell installer also
  removes the wsflow installed record
  (`scripts/install-claude-plugin.sh#L312-L330`). PowerShell clears the ws
  installed record before reinstalling ws
  (`scripts/install-claude-plugin.ps1#L146-L169`).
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
  persisted data. Successful repeat hosted staging of embedded packages in the
  same process must retain zero file I/O. Explicit dev-checkout staging rehashes
  six inputs per launch (`agents-plugin-tool/internal/wspackage/hosted.go#L23-L53`).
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

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin/, agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin/rsrc/, agents-plugin/skills/, agents-plugin-wsflow/rsrc/, agents-plugin-wsflow/skills/, agents-plugin-tool/internal/wsdoc/conventions/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin/rsrc/, agents-plugin/skills/, agents-plugin/hooks/, agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin/config-manifest.json, agents-plugin/agy-config-manifest.json, agents-plugin/dashboard-config-manifest.json, agents-plugin-tool/internal/wsdashboard/config_routes.go, agents-plugin-tool/internal/wsdashboard/config_proposals.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)

## Prior Decisions

- 636363c7b (2026-11-30, commit): "Override WS_MCP_NO_AGENT=0 after the build-owned manifest merge, including when daemon OS environment says 1." — bearing: supports
- 261130-feat-test-suite-lite-heavy-split (2026-11-30, Decisions): "CI and release gates retain full all/heavy coverage." — bearing: constrains
- 1493cb49b (2026-11-28, commit): "Compatibility tier T0: no MCP tool, /mcp hello, store schema, or plugin runtime contract changed" — bearing: constrains
- 292355d5d (2026-11-24, commit): "The offline desktop builder keeps its established finite staging inputs and CRLF-normalized skills manifest." — bearing: constrains
- 261118-feat-ws-embed-rsrc-in-daemon (2026-11-19, commit): "The generator's PACKAGES map emits the retained PLACEHOLDER JSON index; both --check and the inventory cover it." — bearing: constrains
- 261116-feat-ws-daemon-plugin-package-select (2026-11-16, Result): "Added built-in `hosted.plugin_package`, global-only through `config.tune`, enum `ws|wsflow`, fixed default `wsflow`, visible on the no-agent surface." — bearing: constrains
- 261029-feat-claude-mod-package-parity-knob-defaults (2026-10-29, Decisions): "Both declare the same key set, and only `default` may differ (D9)." — bearing: constrains
- 260513-epic-wsflow-agentless-plugin (2026-05-13, Cross-Child Decisions): "`agents-plugin/` remains the canonical full ws distribution." — bearing: superseded by (1860)=a (see Decisions)

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Both marketplace manifests, both Claude installers, CI workflows, package generation, daemon readers and distribution tests |
| scope.surface | public-interface | Marketplace distribution removal, installer migration, stored `hosted.plugin_package` alias and legacy MCP namespaces |
| scope.new_public_symbol | no | The package move retains the existing plugin name, launcher name and MCP tools |
| scope.new_type_contract | no | The existing hosted setting still accepts its current string values and the phase retains the daemon protocol and store formats |
| scope.test_surface | existing | `test_wsflow_runtime_contract.py`, `hosted_plugin_package_test.go`, `hosted_test.go`, `test_generate_package_assets.py`, and `assemble-daemon-input.test.js`; isolated installer fixtures are required |
| complexity.reuse_points | confirmed | `HostedPluginEnvironment` already applies the override, `wspackage.Open` and `StageHosted` own package reads and staging, and the existing installers own registration |
| complexity.side_effect_risk | high | Both installer entry points edit persisted Claude settings and installation records while preserving unrelated and existing wsflow state |
| risk.correctness | high | Removing a package used by multiple builds, manifests and resource readers can strand assets or leave broken package paths |
| risk.fit | high | Shared distribution consolidation must preserve the standalone and hosted behavior split and downstream resource resolution |
| risk.test | high | Existing cross-package guards are retired while coverage must still span isolated installations, version combinations, staged caches and Windows builds |
| risk.security_or_contract | high | Hosted agent capability, standalone agent restrictions, and legacy launcher, configuration and MCP compatibility depend on package-independent behavior |

## Worker Checkpoint - 2026-12-01

Implementation branch: `impl/track/0.55/tag-clay-finch`, based on
`track/0.55` at `2f648d8660f95215821c99a4a0c194d9ba6795c9`. Phase 1 is
incomplete; no phase Result or closure is claimed.

- `a256f90d4`: partial marketplace/installer migration and new
  `scripts/test_install_claude_plugin.py`. Both embedded record-migration
  blocks contain a malformed multiline `f.write` string (shell lines 297–298,
  PowerShell lines 161–162 at this checkpoint). Two remote fixture attempts
  failed with this same syntax error; the delegate stopped under the
  non-convergence rule. The fixtures execute extracted Python blocks rather
  than complete shell/PowerShell entry points. Review registration metadata,
  unconditional CLI installation after prewriting records, and preservation
  of existing local runtime markers when repairing the leaf.
- `d4c90617d`: stored hosted `ws` now silently selects `wsflow` without a config
  rewrite. Added catalog/default/override assertions and retained hosted
  `WS_MCP_NO_AGENT=0` checks; README/CHANGELOG migration notice drafted.
  Both package source trees are still present.
- Remote checkout `/storage/sys-lock/src/9b13401c56decda6d3f7d47e` syncs the
  worktree bytes and excludes `.git`: verification identifies the base plus
  checkpoint content, not a remotely queryable Git revision. Job
  `5d393d04f68342b0a17a1f79e8b2f913` ran
  `python3 agents-plugin-tool/scripts/generate-package-assets.py`, then from
  `agents-plugin-tool` ran
  `WS_TEST_EMBEDDED_PACKAGES=1 go test ./internal/wsagent ./cmd/ws-mcp ./internal/mcp -run 'Test(HostedPackage|AgentMCPSelected|HostedPluginEnvironment|HostedAgent|ConfigHostedPluginPackage)' -count=1 -timeout 12m`.
  Passed: wsagent 0.059s, cmd/ws-mcp 0.151s, mcp 0.069s; exit 0.
- Failing retry command (on w5090 through the required remote wrapper):
  `bash -n scripts/install-claude-plugin.sh && PYTHONDONTWRITEBYTECODE=1 python3 scripts/test_install_claude_plugin.py`.
  Latest job `f3abe51bc80e4fb6a35601f0e753b928`: marketplace check passed;
  installer matrix produced 16 errors; exit 1. No local Go/Node/Python test
  suite ran. The leaf used automatically cleaned remote `/tmp` fixtures;
  this deviated from the requested temporary-artifact location.
- Read-only recount: 149 tracked ws files and 139 wsflow files, 108 identical
  pairs, 22 differing pairs, 19 ws-only paths and 9 wsflow-only paths. The
  background's 109-identical baseline has drifted. rsrc, launcher, effort
  agents, Claude mod, revive nudge, and bootstrap WORKFLOW remain identical.
- Remaining Phase 1 work: repair/verify the installers with full entry-point
  coverage, workflows and version scripts with fixtures, orientation docs,
  retained package contracts and broader hosted verification, and lite review.
  Phase 2 has not started. Additional Phase 2 source consumers include
  `scripts/write-runtime-metadata.py` under `agents-plugin-tool`, the launcher
  starter test dispatcher, and Go resource/bootstrap/manifest fixtures.
  Embedded prefix and manifest-name checks need alias handling independently
  of the generated package-directory index.

Retry at a higher tier; preserve these commits and continue on this branch.
No merge or push was performed. Omitted: unfinished Phase 1 work, all Phase 2
work, and independent review because the two-failure stop was reached.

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
`werkschaft-tauri-build.yml:97-103`. The Tauri workflow already passes
`--package wsflow` through the shared assembly entry point. Version scripts
currently read and compare both packages (`resolve-canary-version.py:37-55`) and
write both (`agents-plugin-tool/scripts/bump-ws-version.sh#L85-L90`). Use wsflow
as release authority while maintaining any temporary internal ws metadata
needed by Phase 1's remaining dual-tree guards. Physical consolidation and deletion belong to Phase 2.

Preserve and verify the landed agent-enabled override on every hosted
environment path when adding the accepted hosted config alias (`636363c7b`).
The alias changes `ResolveHostedPackage`, so its daemon-wide consumers in
`agents-plugin-tool/cmd/ws-mcp/dashboard.go:223,684-689` follow it too (see
(1960)). Keep `hostedPluginPackages` listing "ws". Release workflow edits keep
earlier ws release assets downloadable.
Update AGENTS.md Project Orientation and current distribution documentation to describe wsflow
as the only distributed package and the temporary internal source tree accurately.
Per (1961)=a, rewrite the README CLI plugin section (`README.md#L127-L151`) to
install wsflow only, and add a `CHANGELOG.md` `## Unreleased` entry with the
manual Claude and Codex migration commands and the removal of standalone CLI
agent tools.

Verification boundary: validate both marketplaces contain only wsflow; exercise
both installers against isolated home/config fixtures for fresh install, legacy
ws-only, existing wsflow, mixed registrations, and repeat installation. After
every fixture, assert these postconditions:
- the Claude settings enable `wsflow@kang-sw-devenv` and carry no
  `ws@kang-sw-devenv` enabled key;
- the installed-plugins record holds exactly one wsflow entry, pointing at the
  snapshot this run produced, and no ws entry;
- the stale ws snapshot is no longer the active install;
- unrelated plugins, marketplaces, and settings are unchanged;
- a repeat run leaves the same enabled set and a single wsflow record (no
  duplicates, no re-added ws).
Assert fallback commands name wsflow. Confirm the README
and the CHANGELOG entry name no ws install command except the uninstall step
of the migration. Check canary/release
version resolution and bump fixtures and workflow package assertions. Run
`python3 -m unittest discover agents-plugin-wsflow/tests`; verify standalone
env/defaults and hosted `WS_MCP_NO_AGENT=0` with exec/agent capabilities. Test
the hosted selector matrix at this boundary, while the ws tree still exists:
stored `hosted.plugin_package` = `"ws"`, `"wsflow"`, and unset. Each case must
stage the wsflow package, produce the wsflow manifest environment per (1960)
(`WS_MCP_NAMESPACE=wsflow`, `WS_MCP_SETUP_TOOL=setup`, `WS_MCP_NO_AGENT=0`),
emit no warning, and leave the stored config bytes unchanged. For stored
`"ws"`, also assert the daemon-wide consumers follow wsflow:
- the dashboard Settings catalog is the wsflow catalog;
- the agy model-wait default is 0;
- the four `claude.*` features default off;
- an explicit user override of any of these keys is still honored.
Update existing
assertions that expect `"ws"` to stage ws (for example
`agents-plugin-tool/cmd/ws-mcp/hosted_plugin_package_test.go:133`). Run
relevant hosted/config/command Go tests remotely on w5090. This phase must remain
buildable with both source trees still present.

### Phase 2: Consolidate canonical sources and remove mirror machinery

Depends on the landed Phase 1 Result: ws is no longer distributed and hosted
capabilities no longer depend on selecting the full ws distribution.

Inventory both trees with `diff -rq agents-plugin agents-plugin-wsflow`.
rsrc, the Claude mod hooks, `compact-revive-nudge.py`,
`bin/ws-mcp-launcher.py`, and the Claude effort agents are already
byte-identical in wsflow; only verify them. Decide each ws-only source
explicitly:
- the ws-only tests move to the retained tree: the six
  `test_ws_mcp_launcher_*.py` (cross-version launcher surface),
  `test_shipped_surfaces_downstream_neutral.py`,
  `test_skill_dispatch_contracts.py`, `test_ws_manifest_contract.py`, and the
  Claude agents/hooks manifest tests, adapted to the wsflow identity;
- `.codex-plugin/hooks.json` is retired per (1961)=a/(1855)=a;
- `bin/ws-cli{,.cmd}` is retired, because wsflow already ships the equivalent
  `bin/wsflow-cli{,.cmd}`. Repoint only shipped text and scripts that name
  `ws-cli` to `wsflow-cli`. `CLICommandNameFrom`
  (`internal/mcp/playbook_vars.go:158`) keeps accepting
  `WS_MCP_CLI_NAME=ws-cli` as a compatibility identity (see the T0 invariants);
  the `toolsMappingRule` display text (`cmd/ws-mcp/main.go:117`) may change;
- the tracked `skills/manifest.json` is retired (wsflow's is generated by
  `desktop/scripts/stage-workflow-package.py:23-28`);
- `skills/lead-discuss/agents/` is retired with wsflow's curated skills kept.
Reconcile config/dashboard/AGY manifests, keeping wsflow defaults. Retain
wsflow identities, curated skills/hooks and defaults; retire `agents-plugin/`
after its consumers resolve to the retained tree.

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
  `agents-plugin-tool/desktop/scripts/assemble-daemon-input.cjs:5-13,36-56`;
- the desktop package validators `desktop/scripts/daemon-selection.cjs:71`,
  `desktop/src/daemon_package.rs:396-397`, and
  `desktop/scripts/stage-workflow-package.py`, which keep accepting `ws` as an
  alias of the retained package for retained inputs;
- literal `"ws"` package callers: search `Open("ws")`,
  `PackageResources("ws")`, and `PackageSkills("ws")` (for example
  `internal/mcp/tier_routing.go:32`).

`hostedPluginPackages` and the `mcp__plugin_ws_ws__*` row mapping are
installed-plugin identities, not sources; keep "ws" there (see Decisions) and
add a test that a pinned `ws@kang-sw-devenv` stays disabled in hosted leads.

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
Assert the T0 invariants in Decisions:
- a caller without `WS_MCP_NO_AGENT` (a pinned ws launcher) still gets agent
  and exec tools;
- caller-supplied config manifests are still honored;
- `Open("ws")` and `PackageResources("ws")` resolve to the retained package;
- hosted leads still disable an enabled `ws@kang-sw-devenv`;
- a caller with `WS_MCP_CLI_NAME=ws-cli` still renders `ws-cli` CLI guidance,
  not the launcher placeholder.
Search active consumers for the retired directory and explain remaining
historical/compatibility references. Record final source-backed T0 evidence and
the removed mirror inventory in the Result.
