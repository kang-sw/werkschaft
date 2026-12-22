---
title: 워크플로우 모드 7-슬롯 레지스트리 · 4계층 스코프 설정 · Git 없는 plain 폴더 지원
parent: 261218-epic-workflow-mode-vanilla-and-registry
related:
  261116-feat-orchestration-profile-foundation: context - workflow.profile is deprecated and separate; workflow.mode is an independent scoped key
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 6c1a7a66358755a9
sage-review-completeness-reviewed: 6c1a7a66358755a9
completed: 2026-12-22
---

# Workflow Mode 7-Slot Registry, 4-Tier Scoped `workflow.mode` Config, and Git-Less Plain-Folder Support

## Background

Werkschaft and `ws-mcp` currently assume a software-engineering Git repository workflow everywhere: there is no mode concept separating a clean general-purpose **`vanilla`** mode (for non-SW teams such as mechanical/CAD designers working in plain folders) from the full **`wsflow`** engineering mode.

In addition, on Windows PCs where Git is not installed (`exec.ErrNotFound`), `wsstate`'s repository detection fails before the plain-folder fallback can run (`agents-plugin-tool/internal/wsstate/paths.go:370-378,393-404,457-485`; `agents-plugin-tool/internal/wsstate/plain.go:112-118,160-163`), breaking both `IsPlainFolder` and `project`-scoped config resolution (`wsconfig/project_scope.go:21-54`).

This foundation child ticket introduces the declarative 7-slot mode registry (`internal/wsflowmode`), registers the 4-tier scoped `workflow.mode` config key, fixes Git-less plain-folder / project-scope resolution, and implements automatic non-git fallback (`wsflow` → `vanilla`) with structured fallback metadata for downstream tickets.

## Decisions

- **(5574) Classify `workflow.mode` as `workflow/portable` in the config transfer inventory:** Follow the existing `workflow.profile` and neighboring workflow preference entries (`agents-plugin-tool/internal/mcp/config_transfer_audit_test.go:37-43`); reject machine-local exclusion because mode is a portable workflow preference rather than a host path or credential.

- **(5540) Independent 4-tier scoped `workflow.mode` key:** Register `workflow.mode` in `wsconfig/scope.go` and `mcp/config_registry.go` with full 4-tier scope resolution `session > project > repo > global > builtin` (`wsconfig/scope.go:9-34`, `wsconfig/resolver.go:87-136`), default write scope `global`, builtin floor `"wsflow"`, and valid enum values derived from the `wsflowmode` registry (`"wsflow"`, `"vanilla"`). Store as a plain string inside `config.json` `overrides` (`map[string]string`).
  - *Rejected:* Reusing deprecated `workflow.profile` (`mcp/config_registry.go:30-33`) or global-only `hosted.plugin_package`, or storing an object inside `overrides` (which breaks older binaries per `wsconfig/config.go:48-53`).
- **(5541) Automatic non-git plain-folder fallback with explicit metadata:** When resolving the effective mode for a workspace, if the resolved spec declares `RequiresGit == true` and the workspace is a plain non-git folder (`wsstate.IsPlainFolder`), resolve `EffectiveID` to `spec.FallbackMode` (`"vanilla"`), set `Fallback: true`, and populate `FallbackReason: "non_git_workspace"`. When `workflow.mode` is explicitly `"vanilla"` in either a Git repo or plain folder, `EffectiveID` is `"vanilla"` and `Fallback` is `false`.
  - *Rejected:* Failing on plain folders or silently rewriting the user's stored `workflow.mode` config value.
- **(5542) Preserve `wsflow` for existing users & separate global vs workspace snapshots:** Builtin default is `"wsflow"`. In the dashboard config snapshot (`wsdashboard/config_routes.go:handleConfigSnapshot`), expose **two distinct fields** so Home Page 0 and workspace badges never conflate global onboarding with plain-folder fallback:
  1. `global_workflow_mode` (`configured_mode`, `source_scope: "global" | "builtin"`) — answers whether the user has made an explicit global mode choice on first run, independent of any workspace plain-folder fallback.
  2. `workspace_workflow_mode` (`configured_mode`, `effective_mode`, `source_scope`, `fallback`, `fallback_reason`) — answers the active effective mode and fallback status for the current workspace/session.
- **(5554) Gate live mode-change UI exposure on launch-mode pinning:** Per epic decision (5554), Child 1 registers `workflow.mode` in the config resolver, MCP registry, and snapshot APIs, using the staged registry/catalog mechanism settled by (5556), so the key is non-exposed in live interactive UI until Child 4 lands launch-mode pinning and Child 5 enables Page 0 + Settings live controls while keeping `config-settings-ui.md` drift and 11-locale i18n parity tests passing.
- **(5556) Stage `workflow.mode` through the documented unimplemented reservation:** Until Child 4 lands launch-mode pinning and Child 5 enables Page 0 + Settings live controls, set `Unimplemented: true` on the `workflow.mode` `configKeyEntry` (which implies `HideFromDiscovery: true`, omitting it from `config.list` and `lead-tune` while keeping direct `config.tune` writes working), and add the matching `dashboard-settings-catalog.json` row with `"surface": "unimplemented"`, preserving its section/subgroup metadata and label/description keys across all 11 `internal/wsi18n/tables/*.json` tables. This follows `ai-docs/manuals/config-settings-ui.md:67` and keeps catalog drift and locale parity tests green.
  - *Rejected:* A new non-panel surface, renderer special case, or drift-test exception; the prescribed convention already provides `surface: "unimplemented"` plus `Unimplemented: true`.
- **(5557) Share registry modes as top-level snapshot metadata:** The dashboard config snapshot exposes `modes` as a separate top-level registry metadata list, keeping `workspace_workflow_mode` the confirmed five-field resolved object (`configured_mode`, `effective_mode`, `source_scope`, `fallback`, `fallback_reason`). Home Page 0 and workspace consumers share the registry list independently of either resolved object.
  - *Rejected:* Nesting the registry `modes` list inside `workspace_workflow_mode`, which would couple shared registry metadata to one workspace's resolved state.
- **(5559) Project confirmed ModeSpec slots into the shared modes list:** Each top-level `modes` entry exposes the per-mode UI metadata `id`, `display_order`, `title_key`, `summary_key`, `badge_key`, `hidden_tutorial_chapters`, and `non_sw_onboarding_copy`, derived from the confirmed ModeSpec slot 1 and slot 6 fields. Child 1 is the producer of this shared registry projection; Child 5 is its consumer and selects the Tutorial Hub entry by `workspace_workflow_mode.effective_mode` and generates Page 0 global choices from this same shared registry projection; `workspace_workflow_mode` remains the five-field resolved object.
  - *Rejected:* Extra independently resolved snapshot flags or client-side mode metadata hardcoding, which could drift from the registry.
- **(5563) Explicit supersession of missing-Git fail-closed behavior:** Under owner decision (5541), explicitly supersede the missing-Git fail-closed behavior of `03696ced01fc`: when `exec.ErrNotFound` shows that Git is unavailable, the bounded classification in (5564) may resolve a true plain directory as plain. Retain the nested-repository, bare-repository, and invalid/dangling `.git` safeguards.
  - *Rejected:* Keeping missing Git fail-closed after the owner chose automatic non-Git plain-folder fallback.
- **(5564) Bounded filesystem classification when Git is unavailable:** When `gitWithExit` reports `exec.ErrNotFound`, do not treat the selected directory alone as plain. Before caching a plain identity, perform bounded filesystem checks for `.git` directory/file and other ancestor worktree metadata, plus bare-repository evidence; reject any repository evidence or uncertainty. Preserve the existing invalid/dangling `.git` protections.
  - *Rejected:* A selected-directory-only `confirmPlainRoot` check, which would misclassify a nested descendant or bare-layout directory as plain when Git cannot report the repository.
- **(5543) Zero-internal-dependency leaf package `agents-plugin-tool/internal/wsflowmode` with 7 declarative slots:** Define `ModeSpec` and a built-in registry (`wsflow`, `vanilla`) in a pure leaf package importing only Go standard library packages (including in tests) so `wsstate`, `wsconfig`, `wsrsrc`, `wsagent`, `wsdashboard`, and `mcp` can all import it without Go import cycles (verified against the layered import graph `mcp > wsagent > wsdashboard > wsconfig > {wsstate, wsrsrc} > {wsexec, wspackage}`).
- **Agreed 7-slot `ModeSpec` & `ResolvedMode` contract (literal):**
  ```go
  package wsflowmode

  type ModeID string

  const (
      ModeWSFlow  ModeID = "wsflow"
      ModeVanilla ModeID = "vanilla"
  )

  type ModeSpec struct {
      // Slot 1: UI metadata (i18n keys, badge tone, display order)
      ID           ModeID
      DisplayOrder int
      TitleKey     string // wsi18n key
      SummaryKey   string // wsi18n key
      BadgeKey     string // wsi18n key

      // Slot 2: Workspace & Git requirements / fallback
      RequiresGit  bool
      FallbackMode ModeID // e.g. ModeVanilla for ModeWSFlow

      // Slot 3: Lead manual & initial-context policy
      ManualVariant         string // "wsflow" | "vanilla"
      IncludeSWBanners      bool   // bootstrap staleness, occupied-root, review watermark/track, parallel-worktree
      IncludeManualsSection bool   // # Manuals auto-injection (true in both)
      IncludeNotesSection   bool   // # Notes auto-injection (true in both)

      // Slot 4: Tool group exposure policy
      HideSWWorkflowTools bool // hides & blocks the 30 SW tools in vanilla

      // Slot 5: Playbook filtering policy
      DefaultUntaggedPlaybooks bool // true for wsflow, false for vanilla

      // Slot 6: Dashboard / Onboarding / Tutorial Hub chapter policy
      HiddenTutorialChapters []string // exactly ["worktree", "review-gates"] in vanilla; five of seven chapters remain
      NonSWOnboardingCopy    bool

      // Slot 7: Config & compatibility metadata
      BuiltIn         bool
      CompatTierNote  string // "T0"
  }

  type ResolvedMode struct {
      ConfiguredID   ModeID // raw winning config value (or builtin "wsflow")
      EffectiveID    ModeID // active mode after plain-folder fallback
      SourceScope    string // "session" | "project" | "repo" | "global" | "builtin"
      Fallback       bool   // true iff RequiresGit triggered FallbackMode
      FallbackReason string // "" | "non_git_workspace"
  }
  ```
- **Git-less Windows plain-folder / project-scope fix:** Treat `exec.ErrNotFound` from `gitWithExit` (`wsstate/paths.go:457-485`) as the trigger for the bounded non-Git classifier in (5564), not as sufficient plain-folder proof by itself. Before `gitIdentity` (`wsstate/paths.go:368-378`), `probePlain` (`wsstate/plain.go:102-120`), or plain-identity caching accepts a directory, inspect the selected directory and ancestors for `.git` directory/file and other worktree metadata, and for bare-repository evidence; reject repository evidence or uncertainty while preserving invalid/dangling `.git` rejection.
- **Compatibility tier — T0 (transparent), patch-safe on `develop`:**
  - Read path: config files decode into `Config` with `json.Unmarshal`, and `Overrides` is `map[string]string` (`wsconfig/config.go:41-58`; current cached read path `wsconfig/ram_snapshot.go:170-218`; repo read path `wsconfig/repo.go:73-79`). Unknown `"workflow.mode"` string entries therefore decode cleanly and are ignored by exact-key `Resolver.Get` (`wsconfig/resolver.go:87-136`).
  - Write path: global/project configs are written via `updateConfigFile` → `preserveConfigMembers` (`wsconfig/config.go:951-987`, `wsconfig/preserve.go:14-46`) and repo configs via `updateRepoConfigFile` (`wsconfig/repo.go:81-141`), preserving the string `overrides` entries verbatim across round-trips.
  - Builtin default remains `"wsflow"`, so existing users see zero behavior change on upgrade or downgrade.

## Constraints

- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`) — keep `workflow.mode` strictly as a string in `overrides` (never an object); preserve T0 across read/write/reopen.
- Convention: `ai-docs/manuals/config-settings-ui.md` (declared for `config_registry.go`, `config_registry_lookup.go`, `config_tuning_catalog.go`, manifests, `config_routes.go`, `config_proposals.go`, `dashboard-settings*`) — per decision (5556), keep the canonical registry entry `Unimplemented: true`, the `dashboard-settings-catalog.json` `workflow.mode` row `"surface": "unimplemented"` with section/subgroup metadata preserved, and all 11 `wsi18n` locale label/description tables synchronized until Child 5 enables live controls; regenerate package assets via `python3 agents-plugin-tool/scripts/generate-package-assets.py`.
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`).
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`).
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`) — mode resolution must reuse cached config/plain-root state with zero redundant `git` spawns or hot-path disk I/O.
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`) — all new/modified Go tests must comply with unified wait criteria and OS/CI parity static guards (`TestTestwaitRatchet`, `TestWindowsTestStaticGuards`).
- `internal/wsflowmode` MUST have zero internal package imports (including in `_test.go` files) to guarantee acyclicity permanently.
- Repo-scope writes via the dashboard MUST continue going through the existing proposal flow (`wsdashboard/config_proposals.go:30-100`) to the live lead; never bypass directly through `/api/config/set`.

## Prior Decisions

- `261116-feat-orchestration-profile-foundation` (2026-11-16, Constraints): "workflow.profile and its buckets live inside overrides as strings, never as a top-level config member or an object value" — bearing: supports
- `261218-epic-workflow-mode-vanilla-and-registry` (2026-12-18, commit): "Decomposed into 5 focused, dependency-ordered slices" — bearing: supports
- `6409d4914b` (2026-12-17, commit): "Explores Vanilla vs wsflow execution modes via an extensible mode registry." — bearing: supports
- `03696ced01fc` (2026-12-14, commit): "preserved fail-closed behavior for invalid/unrecognized .git entries, dangling gitfiles, bare repos, permission errors, missing git, timeouts/WaitDelay, and non-128 exits" — bearing: contradiction-candidate; acknowledged supersession (5563)
- `41ed391c89e0` (2026-12-04, commit): "Clone identity is memoized by GIT_* environment plus clean absolute anchor for process lifetime" — bearing: constrains
- `e73ed082b166` (2026-09-17, commit): "Precedence repo<project, repo>global chosen so a per-machine project override wins for local experimentation" — bearing: supports
- `6b3ea80024b0` (2026-06-19, commit): "MCP surface minimal: no new config.set/get tool; only formatConfigView extended and scopeSchemaProperty added" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsflowmode, agents-plugin-tool/internal/wsstate, agents-plugin-tool/internal/wsconfig, agents-plugin-tool/internal/mcp, agents-plugin-tool/internal/wsdashboard, agents-plugin-tool/internal/wsi18n, agents-plugin-tool/internal/wstestutil |
| scope.surface | cross-module | Workflow mode config key, resolver, MCP registry, dashboard snapshot, and workspace detection cross package boundaries |
| scope.new_public_symbol | yes | ModeSpec, ResolvedMode, ItemWorkflowMode, workflow.mode, global_workflow_mode, workspace_workflow_mode |
| scope.new_type_contract | yes | ModeSpec and ResolvedMode Go types plus top-level modes and resolved-mode dashboard snapshot JSON fields |
| scope.test_surface | new-files | New agents-plugin-tool/internal/wsflowmode tests plus existing wsstate, wsconfig, mcp, wsdashboard, wsi18n, and wstestutil suites |
| complexity.reuse_points | confirmed | Resolver.Get, SessionWriter, wsstate.CloneProjectDir, plain-root validation, config registry, transfer/catalog inventories, and proposal flow |
| complexity.side_effect_risk | moderate | Project-scope path resolution and global fallback behavior affect every workspace without Git |
| risk.correctness | high | Git absence, scope precedence, fallback metadata, UI gating, and T0 storage must agree |
| risk.fit | moderate | Existing resolver, wsstate, registry, catalog, and proposal seams cover the required change |
| risk.test | high | Coverage spans missing-Git behavior, session writes, four scopes, catalog parity, eleven locales, and config round trips |
| risk.security_or_contract | moderate | The new config key and hidden registry row are cross-version surfaces and repo writes stay proposal-gated |

## Phases

### Phase 1: Implement `internal/wsflowmode`, 4-tier `workflow.mode` config, and Git-less plain-folder fallback

1. **Create leaf package `agents-plugin-tool/internal/wsflowmode`:**
   - Implement `ModeID`, `ModeSpec` (all 7 slots), `ResolvedMode`, immutable built-in registry (`wsflow`, `vanilla`), lookup (`Get(id)`, `List()`, `IsValid(id)`, `DefaultID()`), and pure resolution helper `Resolve(configured string, sourceScope string, isPlainFolder bool) ResolvedMode` (handling unknown values safely back to default `"wsflow"` before applying plain-folder fallback).
   - Add stdlib-only unit tests covering registry lookup, deterministic ordering, unknown-value handling, Git repo vs plain-folder resolution, and `Fallback` / `FallbackReason` flags. Assert that the built-in vanilla `HiddenTutorialChapters` list is exactly `["worktree", "review-gates"]`, matching the current hub IDs (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-onboarding.js:29-36`) and leaving five of its seven chapters visible.
2. **Fix Git-less plain-folder & project-scope resolution in `agents-plugin-tool/internal/wsstate`:**
   - Update `gitIdentity` (`wsstate/paths.go:368-378`) and `probePlain` (`wsstate/plain.go:102-120`) so `errors.Is(err, exec.ErrNotFound)` invokes the bounded non-Git classifier from (5564). Before caching a plain identity, inspect the selected directory and ancestors for `.git` directory/file and other worktree metadata, plus bare-repository evidence; reject repository evidence or uncertainty and preserve invalid/dangling `.git` protections rather than relying only on `confirmPlainRoot`'s selected-directory check.
   - Verify `wsstate.Manager.Resolve`, `wsstate.IsPlainFolder`, `wsstate.PlainRoot`, and `wsstate.CloneProjectDir` (`wsstate/clone_dir.go:15-25`) succeed on a true plain directory when `git` is absent.
   - Update the existing missing-Git case in `plain_test.go:234-241` to the confirmed behavior in (5563): a true plain directory succeeds when `git` is absent, while a nested descendant, bare repository, `.git` directory, `.git` file, dangling `.git`, and invalid gitfile remain rejected. Use an injectable lookup hook or isolated test seam so Windows hosts with Git installed under `%ProgramFiles%\Git\cmd` still exercise the true `ErrNotFound` path per `wsexec/winpath.go:353-435`.
3. **Register `workflow.mode` across config & MCP surfaces:**
   - Add `ItemWorkflowMode` in `agents-plugin-tool/internal/wsconfig/scope.go` with default scope `ScopeGlobal`, allowed scopes `session`, `project`, `repo`, `global`, and builtin default `"wsflow"` in `mcp/server_config.go`.
   - Add `workflow.mode` entry in `mcp/config_registry.go` with `Unimplemented: true` (which implies `HideFromDiscovery: true`), plus `mcp/config_registry_lookup.go`, `mcp/config_tuning_catalog.go`, and `mcp/dashboard_settings_config.go`, validating values against `wsflowmode.IsValid`. Carry forward the lead-authority workflow-setting precedent shown by `workflow.profile` (`mcp/config_registry.go:579-604`, especially `RequiresLeadAuthority: true` at 601-604) and add `workflow.mode` to the explicit transfer inventory enforced by `mcp/config_transfer_audit_test.go:37-43,183-186` with category `workflow/portable` per (5574).
   - Expose distinct global onboarding (`global_workflow_mode`), workspace/session effective-mode (`workspace_workflow_mode`: `configured_mode`, `effective_mode`, `source_scope`, `fallback`, `fallback_reason`), and a separate top-level `modes` registry metadata list on the dashboard config snapshot (`wsdashboard/config_routes.go:handleConfigSnapshot`). Project each registry entry's confirmed ModeSpec slot 1 and slot 6 values as `id`, `display_order`, `title_key`, `summary_key`, `badge_key`, `hidden_tutorial_chapters`, and `non_sw_onboarding_copy`: Child 1 produces this canonical backend source of truth, while Child 4 and Child 5 consume it without independently resolving or hardcoding mode metadata.
   - Support real `session`-scoped writes through the session config writer (`SessionWriter`) alongside `global`, `project`, and `repo` scopes.
   - Keep `workflow.mode` gated from live interactive UI exposure per decisions (5554, 5556) until Child 4 lands launch-mode pinning and Child 5 enables Page 0 / Settings controls: add the matching `dashboard-settings-catalog.json` row with `"surface": "unimplemented"`, preserve its section/subgroup metadata, and add label/description keys to all 11 `internal/wsi18n/tables/*.json` tables, and keep the staged `dashboard-settings-catalog.json` inventory aligned with the registry so catalog drift and locale parity tests stay green (`ai-docs/manuals/config-settings-ui.md:67`; `mcp/config_transfer_audit_test.go:219-235`).
   - Regenerate embedded package assets if any manifest/asset changes (`python3 agents-plugin-tool/scripts/generate-package-assets.py`).
4. **Add T0 compatibility & resolution tests:**
   - Verify `workflow.mode` string in `overrides` survives round-trip read/write through `updateConfigFile` + `preserveConfigMembers` and `updateRepoConfigFile`.
   - Verify real `SessionWriter` `session`-scope writes, 4-tier precedence `session > project > repo > global > builtin`, distinct global onboarding vs workspace fallback snapshot outputs, the separate top-level `modes` registry metadata list projected from ModeSpec slots 1 and 6 with `id`, `display_order`, `title_key`, `summary_key`, `badge_key`, `hidden_tutorial_chapters`, and `non_sw_onboarding_copy` for shared Page 0 and workspace consumption, plain-folder auto-fallback (`wsflow` → `vanilla` with `Fallback: true` and `FallbackReason: "non_git_workspace"`), explicit `vanilla` in a Git repo (`Fallback: false`), and repo-scope proposal validation. Assert the transfer inventory classifies `workflow.mode` as `workflow/portable` per (5574).

**Verification boundary:**
- `go -C agents-plugin-tool test ./internal/wsflowmode ./internal/wstestutil ./internal/wsstate ./internal/wsconfig ./internal/wsconfigservice ./internal/mcp ./internal/wsdashboard ./internal/wsi18n` (targeted suites including config-catalog drift, `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`, and i18n key-parity tests; both named guards live in `./internal/wstestutil`).
- Confirm `go -C agents-plugin-tool list -f '{{.Imports}} {{.TestImports}}' ./internal/wsflowmode` contains zero `github.com/kang-sw/devenv/...` imports.

### Result (7c13bc9150) - 2026-12-22

- Landed the shared registry and scoped preference. The production dashboard catalog already derives its enum and validator from the MCP registry. Its existing adapter now serves this setting without a second registration. The portable transfer inventory also needed an explicit entry in `wsconfigservice/transfer_portability.go`. Compatibility scenario 70 documents T0 storage across v0.56.0 and this branch. Live controls remain staged for Children 4 and 5.
- Git-less discovery checks metadata only on initial `exec.ErrNotFound`. Even an empty or whitespace-only Git redirection makes discovery uncertain. A whitespace-only `GIT_DIR` resolved a real bare repository in an isolated reproduction. A warm plain identity rechecks the local `.git` entry with one Lstat. Snapshot fallback uses a verified rail path only when the selected mode requires Git.
- All eight Go packages passed uncached with 17,376 passing tests and subtests, 24 skips and zero warnings. MCP and dashboard hit the default ten-minute deadline and passed unchanged with the documented `-timeout 20m`. Coverage includes the wait and Windows guards, reload and four-scope reset sequences, lead and proposal gates, string and sibling preservation, missing-Git safeguards, snapshot wire shapes, seven Tutorial Hub IDs, catalog budget, transfer inventory and 11 locales.
- Focused race tests passed in six packages. Windows amd64 test binaries compiled in five packages. Native Windows execution was unavailable. Registry imports including tests were `[sort] [reflect testing] []`. Frontend build, type checks, source contracts, asset regeneration and parity checks passed with 7,477 tests passing, six skipped and zero warnings. No browser run was requested for the hidden setting.
- Full independent correctness, fit, test and performance review of `7c463e60a0..7c13bc9150` recorded four clean receipts. The only minor note concerned import order and alignment in `wsdashboard/config_workflow_mode_test.go`.
