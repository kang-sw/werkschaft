---
title: "ScopeProject 클론 단위 격리 · HTTP target 실반영 · 티어 라우팅 설정 UI 범위 통합 및 config.list 표시 수정"
related:
  261204-feat-tier-routing-triage-group-split: "prerequisite (closed and merged before this ticket's implementation): same files (tier_routing.go byte cap, config_tier_routing.go, dashboard-settings-tiers*.js, release-compatibility.md row 36)"
  261119-feat-ws-config-git-sync: "its Decision 10 (1705)=b leaves the project file untouched on first enable; after this ticket that file is the per-clone proj/<rootID>/config.json"
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 8cf8e443af5deccb
sage-review-design-reviewed: 8cf8e443af5deccb
completed: 2026-12-04
---

# ScopeProject per-clone isolation, HTTP `target` wiring, Tier Routing Settings scope unification, and `config.list` display fix

## Background

Dogfood surprise on 2026-09-24 during `/ws:lead-tune` (resetting project-scope
`agents.tier` mappings): the user asked to reset "this project's bucket and any
other project buckets", and there are no per-project buckets. Main revisited it
on 2026-12-04 while tuning `agent.tier_routing` from the Settings page.

The `project` scope is one machine-wide file, stacked above `global`:

- `wsconfig.Path` (`agents-plugin-tool/internal/wsconfig/config.go`, `func Path`)
  returns `<CacheRoot>/config.json`. `CacheRoot`
  (`internal/wsstate/paths.go`, `func CacheRoot`) is
  `~/.cache/ws@kang-sw-devenv` or `$WS_CACHE_HOME`. No project identity enters
  the path. `Path` is the one place that names the project file: every project
  reader (`loadProjectConfig`, `Load`, `LoadAgentTierConfig`, `FileLayers` in
  `snapshot.go`, `ScopedShow`, `structured.go`'s scope paths,
  `LoadTierRoutingStored`, the `transfer.go` scope path) and writer
  (`Resolver.Set`/`Unset`, the structured writers) goes
  through it (agents-plugin-tool/internal/wsconfig/config.go#L665-L671; no `configFilePath` symbol exists: `rg -n configFilePath agents-plugin-tool/internal/mcp agents-plugin-tool/internal/wsconfig`).
- Comments describe the scope as per-project
  (`wsconfig/scope.go` `ScopeProject` doc: "per-project, machine-local
  (`~/.ws@<id>/config.json`)"; `repo.go`; the `resolver.go` `Resolver` doc instead omits repo from its precedence chain: agents-plugin-tool/internal/wsconfig/resolver.go#L52-L53), and
  `worktree_pool`, the review knobs, and the `git.merge_size_*` knobs default
  to project scope on that premise (`scope.go`, `RegisterDefaultScope(...,
  ScopeProject)` block).
- A `config.tune scope:"project"` meant for one repository therefore changes
  every repository on the machine, including `agent.tier_routing`, whose
  project value replaces the global graph whole (release-compatibility row 20).

Three coupled defects sit on top of that storage bug:

- **Dashboard HTTP `target` is ignored.** `queryConfigSelection` and
  `configRequest` carry `target` (a workspace settings ID for project scope),
  and `resolveConfig` (`internal/wsdashboard/config_routes.go`) checks that the
  workspace exists, but then computes `wsconfig.Path(result.opts)` from the
  daemon's anchorless base options. Every workspace's "Project" page reads and
  writes the same file. `mutation.Apply` (`internal/wsconfigservice/mutation.go`)
  writes through the same `resolved.opts`.
- **The Tier Routing card has its own disconnected scope switch.**
  `dashboard-settings-tiers.js` builds requests with a hardcoded
  `selection = { scope, target: "", context: {worktree: "", session: ""} }`
  and renders its own `범위 [전역 | 프로젝트]` segment (`renderScopeBar`);
  the `agents.tier` matrix (`dashboard-settings-tier-matrix.js`) also sends
  `target: ""`. The page-level scope bar (`dashboard-settings.js`,
  `selection` from the URL, `scopeHref`, `scopeButton`) is not consulted, so
  choosing a workspace's Project scope at the top does not change what the card
  edits. `dashboardTierRoutingScopedViewForLead`
  (`internal/mcp/dashboard_tier_routing.go`) silently collapses any non-project
  scope to global, while the route itself already refuses `repo`/`session`
  with `scope_unsupported` (`handleTierRouting`, `TierRoutingScope` check).
- **`config.list` misreports structured values and their scope.**
  `ScopedShow` (`internal/wsconfig/scoped_show.go`) enumerates only flat
  `Overrides` keys plus registered default-scope keys (agents-plugin-tool/internal/wsconfig/scoped_show.go#L29-L49, #L76-L80), so `structured_overrides` members (`agent.tier_routing`,
  `worktree.profile.*`, `agent.profile.*`) get no resolved row with their
  winning scope, and its `View.Path` names only the project file. The
  `config.list` knob catalog is built from anchorless options:
  `buildTuningCatalogForLead(..., s.configOptions(), ...)`
  (`internal/mcp/server_dispatch_config.go`, `handleConfigList`) and the
  `agent.tier_routing` family's `effective` callback
  (`internal/mcp/config_tier_routing.go`, `tierRoutingFamily`) call
  `LoadTierRoutingScoped(s.configOptions())`, ignoring the caller session's
  root that `sessionConfigOptions(sessionKey)` already anchors for the repo
  scope.

The owner settled the storage, migration, and UI shape on 2026-12-04 (below).

## Decisions

- **(2151)=a: per-clone storage `proj/<rootID>/config.json`.** The project
  file moves to `<CacheRoot>/proj/<rootID>/config.json`, where
  `rootID = shortHash(commonRoot)` is `wsstate`'s existing clone key
  (`Manager.Resolve`, `layoutFor`: `Layout.ProjectDir`). It is the same
  directory the `clone` note layer uses (`proj/<rootID>/shared/notes.json`,
  `wsnote.ClonePathIn`), shared by every worktree of one clone and isolated
  from every other repository on the machine. It applies to every
  `ScopeProject` knob, not only `agent.tier_routing`. Stale "per-project"
  comments (`scope.go` `ScopeProject`, `resolver.go` `Resolver`, `repo.go`,
  `Options`) are corrected to "per-clone, machine-local
  (`<CacheRoot>/proj/<rootID>/config.json`)". Rejected: renaming or documenting
  the scope as machine-wide (keeps the cross-repository leak the bug reports).
- **(2152)=a: one-time copy-migration on first clone access; the legacy file
  stays.** When a clone's `proj/<rootID>/config.json` does not exist and the
  legacy `<CacheRoot>/config.json` does, the first access copies the legacy
  file into the clone file once. `<CacheRoot>/config.json` is never modified or
  deleted. Once the clone file exists, no legacy stat happens again for that
  clone, and an unset or reset in one clone needs no tombstone because the
  clone file's existence is the migration marker. Leaving the legacy file
  intact keeps older binaries working (T0 forward / T1 old-binary
  display-degraded, patch-allowed, never T4; see Constraints) and honors
  `261119-feat-ws-config-git-sync` Decision 10, which leaves project-file
  values untouched. Settings shows a clear notice when the selected clone's
  project config was copied from the legacy shared file, with a one-click
  action to clear that clone's project overrides and start fresh. The
  release-compatibility manual gains a source-backed scenario row. Rejected:
  moving the legacy file (an older binary then loses every project value: T3
  or worse); a fresh empty project layer with no migration (the new binary
  cannot read existing project data: T4).
- **(2153)=a: the Tier Routing card follows the page's scope bar; two backend
  scopes remain.** The card's own scope segment and every hardcoded
  `target: ""` are removed. The card and the `agents.tier` matrix take the
  page's active `selection = {scope, target, context}`, show the active
  workspace name and the real save file path (`proj/<rootID>/config.json` for
  Project, `~/.ws/config.json` for Global), and, when the page scope is `repo`
  or `session`, render a read-only `scope_unsupported` guidance banner with
  quick links to the Global and Project scopes instead of collapsing to global.
  `ScopeRepo` support for `agent.tier_routing` is out of scope.
- **Layers 2 and 4 are core phases of this ticket** (owner instruction,
  2026-12-04): the HTTP `target` -> `resolved.opts` wiring, and the
  `config.list` `ScopedShow` plus knob-catalog structured-override display fix.
- **Main handoff context.** `(2133)=c`: the owner keeps the existing
  `<CacheRoot>/config.json` untouched on their machine for now (the copy-only
  migration and the clear action serve that). `(2134)=a`: structural design
  and ticketing were handed off from Main to `논의`.
- **(2160) technical: the clone anchor is a new `Options.ProjectRoot`,
  defaulting to `Options.RepoRoot`.** `wsconfig.Path` derives `rootID` from
  `ProjectRoot` when set, else from `RepoRoot` (the caller's canonical worktree
  root, already threaded for the repo scope by `sessionConfigOptions`, the
  hosted CLI, `workflow_manual.go`, and `dashboard_worktrees.go`). The
  dashboard sets `ProjectRoot` from the selected workspace without touching
  `RepoRoot`, so choosing a workspace's Project scope does not start reading
  that checkout's committed repo file. ProjectRoot over reusing RepoRoot alone -
  the dashboard's project target is a workspace, and setting `RepoRoot` to it
  would change the repo layer the Settings snapshot reports.
- **(2161) technical: no anchor means no project layer, and no legacy
  fallback.** With neither `ProjectRoot` nor `RepoRoot`, project reads see an
  absent layer (as the repo scope does with no `RepoRoot`), and project writes
  fail with an error that names the missing anchor (`pass session_key`, or
  select a workspace), mirroring `repoWritePath`. Every caller that reaches a
  project reader or writer passes the caller's root (Phase 1 audit). Absent
  layer over reading the legacy file when unanchored - the fallback would
  re-create the machine-wide leak for every unanchored caller.
- **(2162) technical: clone-key resolution and the migration check are
  memoized per process.** `rootID` comes from `wsstate`'s `gitIdentity` (its
  own `.git`-stat-revalidated cache), memoized per canonical anchor path for
  the process lifetime, so a resolution after the first adds no stat and no
  git spawn (performance Rules 4 and 6). The legacy check is memoized per
  `(CacheRoot, rootID)` (`rootID` does not depend on `CacheHome` or
  `$WS_CACHE_HOME`, so a process using two cache roots, such as tests with
  several temp `CacheHome`s, migrates each root independently) once the clone
  file exists or the legacy file was found absent.
  Process memo over stat revalidation per resolution - `rootID` hashes the
  common-root path, so it changes only when a linked worktree path is reused
  by another clone within one daemon lifetime, an accepted residual that a
  restart clears.
- **(2163) technical: the migration is a locked, atomic, read-path copy.** The
  copy goes through `rewriteLocked` (`wsconfig/config.go`) on the clone file
  and its `.lock` (the same `flock` the writers take, `lockTimeout`): its
  transform returns `errConfigUnchanged` when the clone file already exists
  (`exists=true`), else the legacy bytes plus the marker (2164), so the
  existence re-check, `MkdirAll` of `proj/<rootID>/`, and the atomic
  temp-write + rename all happen under the lock. The migration holds only the
  clone lock and releases it before a writer takes its own locks (Global
  before Project, `structured.go`; Prior Decision e8ed3356), so it never
  inverts that order. Two processes (daemon and a CLI) racing the first
  access copy at most once. A copy failure is returned as a load error naming
  both paths, never silently treated as an empty layer (that would be T4 for
  the duration). Locked copy-on-first-read over copy-on-first-write - a read
  before any write must already see the clone's inherited values.
- **(2164) technical: provenance is an additive `legacy_copy` member of the
  clone file.** The migration writes `"legacy_copy": {"source":
  "<CacheRoot>/config.json", "copied_at": "<RFC3339>"}` as a new top-level
  member modeled on `Config` (so every new writer's decode-mutate-encode
  keeps it). The Settings notice shows while it is present. "Clear project
  overrides" replaces the clone file with an empty config (schema version
  only, no marker), and "Keep" removes only the marker. Neither deletes the
  file, so migration never re-triggers. Member in the clone file over a side
  marker file - a side file costs a stat per read; only new binaries ever
  read clone files, so the member is T0.
- **(2165) technical: a global tier-routing edit checks the loaded clone's
  project only.** The global-edit bundle-removal and rename precondition in
  `handleConfigMutation` (`the loaded Project still references bundle`) and
  the global view's `project_override`/shadowed notice and bundle references
  (`dashboardTierRoutingScopedViewForLead`, `LoadTierRoutingStored(opts,
  ScopeProject)`) read the project of the page's selected workspace. On the
  Global view `resolveConfig` refuses a non-empty `target` for `ScopeGlobal`
  (`config_routes.go`, the `ScopeGlobal` target check), so the clone comes
  from `context.worktree` only, and the page sends the selected workspace's
  worktree settings ID as that context on Global scope (Phase 2 step 1). With no workspace selected, there is
  no project to check, as with `config.tune` today. Selected clone over
  scanning every `proj/*/config.json` - the scan reads unrelated clones on
  each global edit and cannot speak for clones not yet migrated. Residual:
  another clone can keep a reference to a removed global bundle and surfaces
  it as that clone's existing invalid-graph state.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin-wsflow/config-manifest.json, agents-plugin-wsflow/agy-config-manifest.json, agents-plugin-wsflow/dashboard-config-manifest.json, agents-plugin-tool/internal/wsdashboard/config_routes.go, agents-plugin-tool/internal/wsdashboard/config_proposals.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- **Compatibility: T0 forward-safe, T1 old-binary display-degraded; patch-safe.**
  - Forward (legacy `<CacheRoot>/config.json` -> new binary): the first access
    per clone copies it into `proj/<rootID>/config.json`, so every stored
    project value keeps resolving for every caller that carries a root (T0).
    Under (2161) an unanchored caller sees no project layer, so a value stored
    at project scope for a key that defaults elsewhere (e.g. `workflow.lang`
    or a whiteboard/tracker toggle) no longer reaches a read path still built
    on anchorless `s.configOptions()` (e.g. the whiteboard and tracker
    playbook-body renders in `mcp/whiteboard_text.go`, `mcp/whiteboard_tools.go`,
    `mcp/tracker_query.go`, and `wsagent/hosted_plugins.go`). The Phase 1 audit
    anchors each such site; any site that has no caller root to pass stays
    unanchored and is recorded as a named residual in the scenario row, not
    claimed as resolving. Without the copy, the new reader
    (`wsconfig.Path` -> `loadConfigFile`, which treats a missing file as an
    empty `Config`) would silently drop every existing project value: a new
    binary that cannot read old data, T4, which never ships.
  - Backward (new clone file -> older binary): an older binary's `Path` still
    returns `<CacheRoot>/config.json` and reads and writes only that file,
    which this change never modifies. It never opens `proj/<rootID>/config.json`.
    It shows the legacy project values (as they were before any clone-side
    edit) and changes no new data: T1. The `legacy_copy` member lives only in
    clone files, which no older binary reads (T0).
  - Mixed-version residual: a value an older binary (or an older-patch CLI
    during a rollout) writes into the legacy file after a clone migrated is not
    seen by that clone; a clone first accessed later still copies it. Recorded
    in the scenario row, not repaired.
  - The Settings routes gain optional request fields and additive response
    members only (`project_root`/workspace label, `legacy_copy` notice data);
    an older page ignores them. New routes for Clear/Keep are additive (T0).
  - `config.list` gains additive JSON members only; existing member names and
    the text lines it prints today keep their meaning.
- **File size.** `wsconfig/tier_routing.go` must not grow (43,390 B, over the
  40,960 B cap; see `261204-feat-tier-routing-triage-group-split`): new
  tier-routing scope logic goes in `wsconfig/tier_routing_scope.go`. New
  project-path and migration code goes in a new `wsconfig/project_scope.go`,
  not `config.go` (34,835 B). `mcp/server_config.go` (56,851 B) and
  `wsdashboard/assets/dashboard-settings.js` (53,427 B) are already over the
  cap and must not grow: new `config.list` code goes in a new
  `mcp/config_list_view.go`, and new Settings UI code in new asset files
  (e.g. `dashboard-settings-tiers-scope.js`). `dashboard-settings-tiers.js`
  (38,641 B) and `dashboard-settings-rows.js` (38,523 B) must stay under
  40,960 B. Every other touched file stays under 40,960 B.
- **Performance** (`performance.md`). Config files are storage type 5 (plain
  file) and keep the existing stat-revalidated read cache. The change adds no
  per-resolution stat or git spawn after a clone's first resolution (2162),
  and no legacy-file stat after a clone is migrated or found to have no
  legacy file. The one-time copy is a single read plus one atomic write per
  clone.
- **Coordination with `261204-feat-tier-routing-triage-group-split`**
  (`blocked-by`). That ticket touches `tier_routing.go`,
  `config_tier_routing.go`, the onboarding tutorial, and appends
  release-compatibility row 36. This ticket starts from its landed state; its
  scenario row is appended after row 36 (pending 261204-feat-tier-routing-triage-group-split).
- **Coordination with `261203-feat-settings-appearance-fonts-and-messenger-themes`**
  (ready, no ordering). It also edits `dashboard-settings.js`,
  `dashboard-settings-nav.js`, all 11 i18n tables, and `config-settings-ui.md`,
  and writes only global-only keys at global scope, which this ticket leaves
  alone. Whichever lands second rebases onto the other and keeps new code out
  of `dashboard-settings.js` (sibling modules). The legacy-copy notice shows
  on every Settings section at project scope, the Appearance section included.
- **Shipped surface** (`shipped-surface-boundary.md`): new `config.list`
  strings, MCP error text, and tool descriptions stay project-neutral (no
  devenv names, ticket stems, or decision IDs).
- **i18n.** Every new or changed UI string is added to all 11 locale tables
  under `agents-plugin-tool/internal/wsi18n/tables/` (de, en, es, fr, it, ja,
  ko, pt-BR, ru, zh-Hans, zh-Hant) with real translations, each table keeping
  its key order and no duplicate keys (`wsi18n` parity tests). Strings removed
  with the old card scope segment are deleted from all 11 tables.
- **Frontend** (`frontend-typescript.md`, `dashboard-style.md`). Existing
  classic `.js` assets are edited in place; the notice and banner use the
  existing Settings notice/banner tokens and patterns, no new visual language.
- **Out of scope.** `ScopeRepo` for `agent.tier_routing` (2153). Moving or
  deleting the legacy `<CacheRoot>/config.json`. A UI to browse or diff other
  clones' project files. The `agents.tiers` legacy-block reset gap noted in
  the original report (`config.tune` reset of `agents.tier` removes only
  `model_aliases` leaves while a legacy `agents.tiers` block keeps seeding the
  `codex` and `default` buckets): separate follow-up. `261119-feat-ws-config-git-sync`
  is not edited here; its Decision 10 report reads the per-clone file once it
  lands.

## Prior Decisions

- e74fc6fe (2026-12-04, commit): "Marked agent.tier_routing_dynamic and agent.tier_routing_dynamic_classifier Unimplemented: true in config_registry.go" — bearing: constrains
- e8ed3356 (2026-11-30, commit): "Project writes take the Global file lock before the Project lock and retain both through publication." — bearing: constrains
- 0a74924b (2026-11-29, commit): "dashboardTierView.ProjectName and the js.settings.tier_routing.scope.project key are removed from all 11 tables" — bearing: constrains
- 2916787d (2026-11-29, commit): "agent.tier_routing may now be stored in the project layer (wsconfig.TierRoutingScope, Rule.ProjectStored); a project value replaces the global one wholesale" — bearing: constrains
- 260921-feat-config-tune-agents-tier-global-scope (2026-09-21, Result): "Added the structured global writer and a shared builtin < global < project tier/harness leaf merge." — bearing: constrains
- 260917-feat-ws-committed-project-config-scope (2026-09-17, commit): "Layered into the wsconfig resolver at precedence session>project>repo>global>builtin and surfaced in config.list." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wsconfig/config.go, wsconfig/project_scope.go, wsdashboard/config_routes.go, mcp/server_dispatch_config.go and Settings assets under agents-plugin-tool/internal/ |
| scope.surface | cross-module | wsconfig.Options and Path feed MCP, dashboard HTTP, wsagent and hosted CLI callers |
| scope.new_public_symbol | yes | Phase 1 adds Options.ProjectRoot, LegacyPath and an exported wsstate clone-directory helper |
| scope.new_type_contract | yes | Options.ProjectRoot, Config.legacy_copy and additive View/snapshot response members |
| scope.test_surface | existing | internal/wsconfig/config_test.go, internal/mcp/read_cache_io_test.go, internal/wsdashboard/tier_routing_browser_test.go under agents-plugin-tool/ |
| complexity.reuse_points | confirmed | Read wsstate.Manager.Resolve/layoutFor, wsnote.ClonePathIn, wsconfig.rewriteLocked and FileLayers |
| complexity.side_effect_risk | high | First reads create clone files and migration provenance; every project writer changes destination |
| risk.correctness | high | Migration and concurrent writes must retain values while linked worktrees share one clone key |
| risk.fit | moderate | Existing scope, catalog and Settings selection mechanisms span several modules and anchoring call sites |
| risk.test | high | Existing unanchored fixtures require migration and multi-clone, concurrency and browser coverage |
| risk.security_or_contract | high | Persistent config paths, exported Go contracts, MCP display and HTTP mutation targets change |

## Phases

### Phase 1: Per-clone project storage, migration, caller anchoring, HTTP `target` wiring, and `config.list` display (Go)

Phase 1 and Phase 2 land on `develop` together: between them, the Tier Routing
card still sends `target: ""`, which Phase 1 answers with
`target_not_found` for the project scope.

1. **Storage and migration (`wsconfig`, `wsstate`).**
   - `Options` gains `ProjectRoot` (2160). `Path(opts)` returns
     `<CacheRoot>/proj/<rootID>/config.json` with `rootID` from the anchor via
     `wsstate` (export a small helper, e.g. `wsstate.CloneProjectDir(opts,
     root)`, built on `Manager.Resolve`/`layoutFor`; memoized per anchor
     (2162)). With no anchor, `Path` reports "no project scope" (an `ok` bool
     or a sentinel error) and readers treat the layer as absent; writers fail
     with the anchor error (2161).
   - `LegacyPath(opts)` names `<CacheRoot>/config.json` for the migration and
     tests only; no reader resolves values from it.
   - Migration (2152, 2163, 2164) in `wsconfig/project_scope.go`, invoked from
     `loadProjectConfig` and every project writer before their first touch of
     the clone file.
   - Correct the stale comments named in (2151).
2. **Caller anchoring audit (`mcp`, `wsagent`, `cmd/ws-mcp`, `wsdashboard`).**
   Every call site whose options reach a project reader or writer passes the
   caller's root: `sessionConfigOptions(sessionKey)` in MCP handlers (not the
   anchorless `configOptions()`), the record root in `wsagent`, the CLI root in
   `cmd/ws-mcp`. Known anchorless sites at drafting: `handleConfigList`'s
   catalog options, `tierRoutingFamily` (`effective` and its validation
   options), `tuneAgentsTier(s.configOptions(), ...)` in
   `handleConfigTune`, `s.tierGraph(s.configOptions())`, `mcp/tier_routing.go`
   (agent.spawn/playbook routing), `server_sessions.go`, `workflow_manual.go`'s
   warning resolvers, playbook render/print paths that resolve tiers, and
   `DashboardConfigBackend(packageName, wsconfig.Options{}, ...)`, the
   whiteboard and tracker playbook-body renders (`whiteboard_text.go`,
   `whiteboard_tools.go`, `tracker_query.go`), and `wsagent/hosted_plugins.go`.
   Re-run the search (`configOptions()` and `wsconfig.Options{` outside tests)
   and route each hit that reaches the project layer; global-only readers
   (`GlobalPath`, `GlobalOverride`, `getGlobalOnly`) need no anchor. A site
   with no caller root to pass is listed in the step 5 scenario row as an
   unanchored residual.
3. **HTTP `target` wiring (`wsdashboard/config_routes.go`,
   `wsdashboard/config_transfer.go`, `wsconfigservice`).** In
   `resolveConfig`, `ScopeProject` with a `target` sets
   `result.opts.ProjectRoot` to that workspace's path; with no `target`, the
   `context.worktree`'s worktree path anchors it; with neither, answer
   `target_not_found`. `resolved.path` then names the clone file. The context
   worktree keeps setting only `RepoRoot`. `mutation.Apply`, `configLayers`
   (`FileLayers`), the tier-routing GET/preview (`handleTierRouting`), the
   global-edit precondition (2165), and settings export/import
   (`config_transfer.go`, `wsconfigservice/transfer*.go`) use those options.
   `dashboardTierRoutingScopedViewForLead` returns an error for a scope other
   than global or project instead of collapsing it to global.
4. **`config.list` display (`wsconfig/scoped_show.go`, new
   `mcp/config_list_view.go`).** `ScopedShow` adds one resolved row per
   structured key stored in any scope (session excluded, which stores no
   structured values), carrying its winning scope and a compact value (`<object>`
   in text, the object in JSON). `View` gains additive per-scope file paths
   (project clone file or "none (no session root anchors it)", global,
   repo), printed under the existing `path:` line. The knob catalog uses the
   session-anchored options, so `agent.tier_routing`'s current value, scope,
   and path come from the caller's clone. Hidden-from-discovery keys stay
   hidden (`hideConfigDiscovery`).
5. **Release-compatibility row** (`ai-docs/manuals/release-compatibility.md`,
   Scenario Sheet, after row 36): "The project config scope moves from the
   machine-wide `<CacheRoot>/config.json` to per-clone
   `<CacheRoot>/proj/<rootID>/config.json` with a one-time copy migration".
   Forward, backward, mixed-version residual, and verdict as in Constraints,
   citing `wsconfig/config.go` (`Path`, `loadProjectConfig`,
   `loadConfigFile`), `wsconfig/project_scope.go`, `wsstate/paths.go`
   (`layoutFor`, `shortHash`), `wsdashboard/config_routes.go`
   (`resolveConfig`), and the tests below, with line ranges from the
   implementation commit and paths relative to `agents-plugin-tool/internal/`.
   Also update row 20's description of "the project file" to the clone file.
6. **Tests (Go).**
   - `wsconfig`: two clones (two temp git repos, plus a linked worktree of
     one) read and write isolated project values, and the linked worktree
     shares its clone's value; an unanchored resolver sees no project layer
     and an unanchored project write fails with the anchor error; migration
     copies the legacy file once, leaves its bytes unchanged, writes
     `legacy_copy`, and does not re-copy after the clone's values are reset;
     a second clone migrates independently; the same clone under two
     `CacheHome` roots in one process migrates once per root; two concurrent first accesses
     copy once; a migration failure surfaces as a load error; after the first
     resolution no further legacy stat happens (count through the existing
     read-cache I/O seam, as `mcp/read_cache_io_test.go` does).
   - Existing tests that call `wsconfig.Path(wsconfig.Options{})` or
     `Path(opts)` without an anchor (`config_test.go`, `scope_test.go`,
     `structured_test.go`, `tier_routing_test.go`,
     `tier_routing_multi_test.go`, `compaction_test.go`, `repo_test.go`,
     `hosted_plugin_package_test.go`, `mcp/agents_tier_reset_test.go`,
     `mcp/config_tier_routing_*_test.go`, `mcp/dashboard_config_test.go`,
     `mcp/read_cache_io_test.go`, `wsdashboard/config_*_test.go`,
     `cmd/ws-mcp/companion_tiers_test.go`) anchor a temp repository.
   - `mcp`: `config.tune scope:"project"` from sessions in two clones stays
     isolated; `agent.spawn` tier resolution reads the caller clone's
     `agent.tier_routing`; `config.list` JSON and text list `agent.tier_routing`
     and a `worktree.profile.<name>` with their winning scope and the per-scope
     paths.
   - `wsdashboard`: project GET/set/reset with two workspace targets stay
     isolated and report the clone path; project scope with neither target nor
     worktree context answers `target_not_found`; tier-routing GET/preview
     honor `target`; the global-edit precondition checks the selected clone
     only; settings export/import of the project scope uses the target clone.

### Result (105c0dcb6) - 2026-12-04

- **Landed** (`41ed391c8`, `5de313de2`, `a9b4520db`, `4195f3752`,
  `18da9f15b`, `3170de83a`; testwait baseline rekey `105c0dcb6`):
  - Storage and migration (`41ed391c8`): `wsconfig.Options.ProjectRoot`;
    `Path` resolves `<CacheRoot>/proj/<rootID>/config.json` through the new
    `wsstate/clone_dir.go` (memoized per anchor). Unanchored reads see no
    project layer, and unanchored writes return `ErrNoProjectAnchor`.
    `LegacyPath` exists for migration and tests only. The locked copy
    migration in `wsconfig/project_scope.go` writes
    `legacy_copy {source, copied_at}` and leaves the legacy bytes untouched. A
    process memo stops repeat legacy stats. `Show`/`ShowResolved` moved to the
    new `wsconfig/project_view.go`, and the stale comments are corrected.
  - Caller anchoring (`5de313de2`, `a9b4520db`): MCP handlers use
    `sessionConfigOptions(sessionKey)`. These paths are anchored to the caller
    clone: tier routing for agent.spawn and playbook render, `config.tune`,
    `config.list`, the workflow-manual resolvers, and the whiteboard and
    tracker bodies. `resolveAgentTier` moved to the new
    `mcp/tier_routing_resolve.go`. `wsagent` uses the record root, and
    `cmd/ws-mcp` uses the CLI root.
  - `config.list` (`4195f3752`): adds structured winner rows
    (`agent.tier_routing`, `worktree.profile.<name>`) with their winning scope.
    Per-scope paths (`View.Paths`) print under `path:` via the new
    `mcp/config_list_view.go`. Hidden keys stay hidden.
  - HTTP (`18da9f15b`): `resolveConfig` anchors the project scope to the
    `target` workspace path, else `context.worktree`, else answers
    `target_not_found`. Mutation, layers, tier-routing GET/preview (which gain
    `path`), the global-edit precondition, and export/import all use those
    options. Transfers exclude `legacy_copy`. Tier routing answers
    repo/session with 409 `scope_unsupported`. The snapshot gains
    `legacy_copy`. `POST /api/config/project/{clear,keep}` (TrustedWrite) live
    in the new `wsdashboard/config_project_routes.go`, which Phase 2 step 4
    uses.
  - Release compatibility (`3170de83a`): new Scenario Sheet row 37: T0
    forward for anchored callers, T1 backward, and T0 for the additive
    surfaces. It records the unanchored residuals R1–R6. Row 20 now names the
    clone file.
- **Verification** (w5090 final gate at `3c637b890`):
  - Asset generation (`build.mjs`, `go generate`,
    `generate-package-assets --check`), `go build ./...`, and
    `GOOS=windows go vet ./...` all pass.
  - `go test -race`: wsconfig (23.5s), wsstate (2.8s) and wsconfigservice
    (2.0s) pass.
  - `go test -short` over 75 packages: wsconfig, wsstate, wsconfigservice and
    cmd/ws-mcp pass.
  - mcp fails only on the pre-existing
    `TestPlaybookPrintWsflowProductModeFiltersHiddenGuidance`. wsagent fails
    only on the pre-existing `TestCommonCodeHasNoHarnessNameBranch`
    (`account_slot_signin.go`).
  - `TestTestwaitRatchet` failed because of the moved legacy waits.
    `105c0dcb6` rekeys them, and the w5090 rerun passes.
  - wsrsrc `TestValidateRealTree` fails on a stale, empty
    `agents-plugin-wsflow/rsrc/lead-discuss/` directory in the w5090 sync
    copy. That directory is absent locally and at base, and this branch
    changes nothing under `agents-plugin-wsflow`.
- **Decisions:**
  - Added `wsconfig.Options.Env` so hosted tool calls resolve clone identity
    with the connection's PATH and GIT_* (`TestHostedToolsRunGitOnTheConnectionPATH`).
    Test fixtures that set a partial Env gained PATH/SystemRoot. No runtime
    fallback was added.
  - CLI `ShowResolved` prints no per-scope paths. `View.Paths` is shown by MCP
    `config.list` only.
  - Size caps: `mcp/tier_routing.go` 15,812 → 12,038 B and
    `mcp/server_config.go` 56,851 → 55,315 B. `wsconfig/tier_routing.go` is
    unchanged at 43,380 B. New code went into new files.
  - Unanchored residuals R1–R6 read global/builtin values by design and are
    recorded in compat row 37:
    - R1: daemon-wide `wsagent` support choices
    - R2: companion tier selection
    - R3: dashboard startup settings
    - R4: whiteboard/tracker refusal sections
    - R5: keyless `config.resolve_agent`
    - R6: empty-key `sessionConfigOptions`

### Phase 2: Settings UI scope unification and the legacy-copy notice

Depends on Phase 1.

1. **Card follows the page selection (2153).** `dashboard-settings.js` passes
   its `selection` to the Tier Routing card and the `agents.tier` matrix
   (`dashboard-settings-tier-matrix.js`). Remove the card's `renderScopeBar`
   segment, `setScope`, the per-card `selection(scope)` helper with
   `target: ""`, and the matrix's hardcoded `target: ""`; requests carry the
   page's scope, target, and context. Global view: the shadowed notice and
   bundle references come from the selected workspace's project when one is
   selected, else none (2165); because the Global scope refuses a `target`,
   the page sends that workspace's worktree settings ID (the ID
   `settingsTargets()` lists, not a raw path; `settingsID("worktree", path)`
   for a plain-folder workspace, one of its listed worktrees for a repo
   workspace) as `context.worktree` on Global scope (a request without it
   shows no notice and checks no project). The `prec.project` label becomes the
   workspace name.
2. **Active workspace and save path.** The card header shows the workspace
   name (Project) or the machine scope (Global) and the snapshot's save path
   (`proj/<rootID>/config.json` or `~/.ws/config.json`).
3. **Unsupported scopes.** With the page scope at `repo` or `session`, the
   card renders a read-only `scope_unsupported` guidance banner with links to
   the Global and Project scope hrefs (`scopeHref`) and issues no tier-routing
   request.
4. **Legacy-copy notice (2152, 2164).** When the selected clone's project file
   carries `legacy_copy`, the Settings page (any section, project scope) shows
   a notice: the values were copied from the former shared project file, with
   the source path and date, and two actions: "Clear project overrides"
   (confirm step, then replaces the clone file with an empty config) and "Keep"
   (removes the marker). Both go through new `POST` routes under
   `/api/config/project/` with `TrustedWrite` and the project `target`, and
   refresh the snapshot. The snapshot response carries the marker as an
   additive member.
5. **i18n.** Add the new keys (unsupported-scope banner, workspace/save-path
   labels, notice text and actions, clear confirmation) to all 11 tables and
   delete the keys only the removed segment used (e.g.
   `js.settings.tier_routing.scope.label`, if no other use remains).
6. **Docs.** Update `ai-docs/manuals/config-settings-ui.md`'s `tier_routing`
   paragraph: the editor follows the page's scope bar (no switch of its own),
   names the workspace and clone file, and shows the banner for repo/session.
7. **Tests.** Browser tests (`wsdashboard/*_browser_test.go`, e.g.
   `tier_routing_browser_test.go`, `settings_gear_scope_browser_test.go`):
   switching the top scope between two workspaces' Project scopes changes the
   graph the card loads and saves; the card has no scope segment; `repo` and
   `session` show the banner and its links navigate; the save path shows the
   clone file; the notice appears for a migrated clone, Clear empties its
   overrides and the notice disappears, and Keep keeps values and removes the
   notice. `wsi18n` parity tests pass.

### Result (105c0dcb6) - 2026-12-04

- **Landed** (`65684a5f7`, `a34c8b0db`, `3c637b890`; the HTTP routes are from
  Phase 1's `18da9f15b`):
  - The Tier Routing card and the `agents.tier` matrix follow the page's
    scope, target and context. Removed: the card's own scope segment,
    `setScope`, the per-card `selection(scope)`, and the matrix's hardcoded
    `target: ""`. The Global view sends the selected workspace's worktree
    settings ID as `context.worktree`, and `prec.project` shows the workspace
    name.
  - The card header shows the workspace name (Project) or the machine scope
    (Global), plus the snapshot's save path.
  - With the page scope at repo or session, the card shows a read-only
    `scope_unsupported` banner with Global/Project `scopeHref` links and sends
    no tier-routing request.
  - Legacy-copy notice: the new lazy module
    `frontend/src/settings-project-notice.ts` (with
    `dashboard-settings-legacy-notice.css` and a mount point in
    `dashboard.tmpl`) shows the source path and date. Its Clear action has a
    confirm step; Clear and Keep call `POST /api/config/project/{clear,keep}`,
    then refresh the snapshot.
  - Project-scope callers: new rail helpers in `shell.js`
    (`railActiveWorkspace`, `railWorkspaceInfo`, `railProjectForWorktree`).
    `dashboard-onboarding.js` `setConfigWith`/`resetConfig` send the active
    workspace target, and send no request when there is none. The nav code
    moved to `dashboard-settings-nav.js`, so `dashboard-settings.js` shrank
    from 53,651 to 51,445 B.
  - i18n: 15 keys added to all 11 tables (`js.settings.legacy_copy.*`,
    `js.settings.tier_routing.header.{global,project}`,
    `js.settings.tier_routing.unsupported.{title,body}`).
    `js.settings.project_path` is updated, and
    `js.settings.tier_routing.scope.label` is deleted.
  - Docs: updated the `tier_routing` paragraph in `config-settings-ui.md`.
  - Tests: new `TestTierRoutingScopeUI` and `TestTierRoutingScopeBrowser`
    cover scope switching, the banner, the save path, project isolation, and
    the legacy notice's Clear/Keep. They live in the split files
    `tier-routing-scope-ui.test.cjs`, `tier-routing-ui-harness.cjs`,
    `tier-routing-scope.browser.cjs` and `tier-routing-browser-helpers.cjs`.
    `companion-settings.browser.cjs` now opens the project scope with a rail
    workspace target.
- **Verification** (w5090 final gate at `3c637b890`; build, generate,
  `--check` and vet as in Phase 1):
  - The browser run passes all Settings*, TierRouting*, Onboarding*,
    SettingsTransfer* and GeneratedAssetEmbedSmoke tests.
  - Leaf runs also hit two pre-existing Settings browser failures:
    `SettingsGearScopeBrowser:99` (fails identically at base `a07341468`) and
    `SettingsIAReorgBrowser:66`.
  - Frontend `npm` verify passes 706 tests.
  - wsi18n parity passes, apart from the pre-existing missing `js.loading` in
    `overview.js`.
  - Pre-existing or unrelated wsdashboard failures:
    - `TestCSSClassesDoNotCollideAcrossModules` (`.li`)
    - `RailSessionRowBrowser:76`
    - `BoardSnapDeck0512Browser`, `BoardSnapDeckP4Browser`
    - `BoardTopicSkipKeepsHeadsAndSheets`, `BoardFramesMountAtEveryInsert`,
      `BoardKeepWiring`
    - `ScriptLineStartMetadata`, `SessionOverlayLayerScale`
    - Seven `TestCompanion*Browser` tests. They fail on companion dock,
      pointer-passthrough and rim assertions in files this branch does not
      touch. `CompanionSettingsVrmAndTheme`'s console errors are four 404s from
      the messenger's `/api/companion/brain` fetch, which that fixture does not
      stub. The lead confirmed the dock failures on `develop`.
- **Decisions:**
  - code-review-lite I-01 (file growth): split the two tier-routing testdata
    files, so `tier-routing-ui.test.cjs` (56,389 → 37,653 B) and
    `tier-routing.browser.cjs` (53,546 → 51,235 B) end below base size.
  - Accepted the growth of the 11 i18n tables, `release-compatibility.md`,
    and `dashboard.tmpl` (+154 B). These file types are outside the source
    size guard, and step 5 requires the i18n growth.
  - No approved visual reference is linked, so no visual comparison was done.

## Verification Plan

- **Routine Go and Playwright runs go to remote `w5090`, never local Windows
  `go test`** (V3 AV policy; worker note
  `w5090-worker-verification-policy-20261202`). Use
  `D:/sys_lock.sh remote w5090 parallel-run <who> <min> --sync '<wt>' --
  'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && ...'`.
  Iterate with targeted packages
  (`go test ./internal/wsconfig/ ./internal/wsstate/ ./internal/wsconfigservice/ ./internal/mcp/ ./internal/wsdashboard/ -short -run 'Project|Scope|Config|TierRouting|Transfer|Settings'`),
  then one final broader gate (`go test ./internal/... ./cmd/... -short`,
  `-race` on `wsconfig`, `wsstate`, `wsconfigservice`, `GOOS=windows go vet ./...`).
- Browser tests run on w5090 with the Playwright environment from worker note
  `w5090-devenv-playwright-20261203` (`WS_PLAYWRIGHT_MODULE`,
  `PLAYWRIGHT_BROWSERS_PATH`). Locally only tiny 1-3 s Node unit tests.
- `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` and
  the `Settings|Manifest` checks from `config-settings-ui.md` pass.
- `wsi18n` tests pass with the new keys in all 11 tables.
- Size: `tier_routing.go` at most 43,390 B; `server_config.go` and
  `dashboard-settings.js` no larger than at the start; every other touched
  source file under 40,960 B.
- Manual dogfood (optional, Werkschaft-Dev only per worker note
  `electron-dev-separate-dir-20261204`): with a copy of a legacy
  `<CacheRoot>/config.json`, open two workspaces' Project settings; each shows
  its own `proj/<rootID>/config.json`, the legacy-copy notice, and independent
  tier-routing edits; the legacy file's bytes are unchanged.
