---
title: "v0.56.0 Codex 앱 서버 멀티플렉싱 기본값 ON 전환"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 77a9ad439772e604
sage-review-completeness-reviewed: 77a9ad439772e604
---

# v0.56.0 Codex app-server multiplexer defaults ON

## Background

For v0.56.0, flip only the Codex app-server multiplexer default
(`codex.app_server_multiplexer`) from opt-in `false` to default `true`, so
eligible hosted Codex sessions share one app-server process per account slot
unless the user explicitly opts out. This is a single-phase, standalone
pre-release ticket: the AGY multiplexer default stays `false` in v0.56.0.

The trap this ticket exists to prevent: flipping the config catalog alone is
a runtime no-op. The Codex launch path reads the switch through
`rolloutResolver`, which currently passes no builtin defaults at all, so an
unset key resolves to the zero value (`false`) regardless of the catalog.
The runtime wiring, catalog, locales, docs, and false-default tests must move
together in this one phase.

## Decisions

Confirmed `(6497)`, as modified by the Owner directive of 2026-12-22 10:57
KST on harness-muxing-status ("AGY default ON is deferred past the v0.56.0
cut"):

- Flip **only** `codex.app_server_multiplexer` to default `true` for
  v0.56.0. Unset resolves to `true`; an explicit `false` stored at a supported launch scope
  (project, repo, or global) still wins and disables multiplexing. Session
  overrides are intentionally excluded from the per-holder launch decision.
- Defer AGY to post-v0.56.0 (`v0.56.1`): AGY Dogfood #254 Boundary 4 alias
  stability plus the `agy.acp_multiplexer` default ON flip. This ticket does
  not touch AGY defaults, `agy_watchdog.go`, `agy-config-manifest.json`, or
  `acpshard/`.
- Preserve the existing Codex `>= 0.177.1` version gate
  (`codex_shard_version.go`: `codexShardMinimum = "0.177.1"`) and the config
  precedence `project > repo > global > builtin`.
- Rejected/Deferred: flipping the AGY default ON in v0.56.0 — deferred to
  v0.56.1 because the Boundary 4 rewrite is too risky immediately before the
  release cut. Claude CLI 2.1.346 muxing — rejected (no), per re-audit; out
  of scope entirely.
- Confirmed `(6518)` [announced] (Owner-confirmed 2026-12-22): T0
  compatibility within the already-approved v0.56.0 T3 minor boundary —
  explicit stored `false` overrides in project/repo/global config remain
  honored; unset default for `codex.app_server_multiplexer` flips to `true`;
  `agy.acp_multiplexer` stays `false` in v0.56.0 and is deferred with
  Boundary 4 to v0.56.1. Placement is the standalone v0.56.0 pre-release
  ticket `261222-feat-v056-codex-mux-default-on`.
  - Citation basis: `AGENTS.md` Compatibility Tiers &
    `ai-docs/manuals/release-compatibility.md` Row 63; Owner 2026-12-22
    10:57 KST directive deferring AGY default ON past v0.56.0 cut; standalone
    ticket required by `AGENTS.md` Surgical-only Delegation Gate
    (multi-package config/runtime/i18n/manual/test change).
- Confirmed `(6519)` [technical] (Owner-confirmed 2026-12-22): wire runtime
  builtin default `true` into Codex `rolloutResolver` (`exec_cutover.go:232`
  currently passes `nil` builtins, so catalog-only flips are a runtime
  no-op) alongside `config_registry_lookup.go` default/description, all 11
  `wsi18n` locale files
  (`js.settings.key.codex.app_server_multiplexer.description`),
  `release-compatibility.md` Row 63 / `ws-mcp.md` docs, and false-default
  tests, while preserving the existing Codex `>= 0.177.1` gate and config
  precedence (`project > repo > global > builtin`).
  - Rejected: catalog/manifest-only edits as the mechanism — rejected
    because `rolloutResolver` passes `nil` builtins, so they never reach
    the Codex launch path at runtime.

- Confirmed `(6528)` [policy] (Owner-confirmed 2026-12-22): Option A —
  preserve the existing per-holder launch precedence `project > repo > global > builtin`,
  intentionally excluding session-level overrides. This corrects the session-level
  wording in (6497), (6518), and (6519); it does not add a new config scope.
  Evidence: `codex_shard.go:21-26` deliberately supplies an empty session key,
  and prior implementation commit `45ad705ef128` records no session override.
  - Rejected: Option B, adding session-level override support across runtime,
    config read limits, tests, and docs, because that expands this default-only
    change beyond the existing per-holder contract.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin-tool/internal/mcp/config_registry_lookup.go, agents-plugin-tool/internal/mcp/config_tuning_catalog.go, agents-plugin-tool/internal/mcp/computer_use_config.go, agents-plugin-wsflow/config-manifest.json, agents-plugin-wsflow/agy-config-manifest.json, agents-plugin-wsflow/dashboard-config-manifest.json, agents-plugin-tool/internal/wsdashboard/config_routes.go, agents-plugin-tool/internal/wsdashboard/config_proposals.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- Compatibility tier: `codex.app_server_multiplexer` default ON is **T0**
  within the existing `v0.56.0` **T3** boundary (`(6518)`) — explicit stored
  `false` overrides at project/repo/global scopes remain honored; only the unset
  builtin default flips. Session overrides remain intentionally unsupported.
- Deferred out of scope to `v0.56.1`: AGY Boundary 4 alias stability plus
  the `agy.acp_multiplexer` default ON flip. Do not touch
  `agy.acp_multiplexer` defaults, `agy_watchdog.go`,
  `agy-config-manifest.json`, `acpshard/`, or any Claude CLI muxing here.
  AGY stays documented and shipped as default `false` in v0.56.0.
- Read errors on the switch keep today's fail-closed behavior:
  `codex_shard.go` `configureShard` logs the error and leaves multiplexing
  off. Only the unset-default changes.
- `AGENTS.md` Implementation Conventions manuals covering this change —
  read each before editing files under its paths:
  - `agents-plugin-tool/` → `ai-docs/manuals/shipped-surface-boundary.md`,
    `ai-docs/manuals/performance.md`, `ai-docs/manuals/testing.md`
  - `agents-plugin-tool/internal/mcp/` → `ai-docs/manuals/ws-mcp.md`
  - `agents-plugin-tool/internal/` → `ai-docs/manuals/release-compatibility.md`
  - `agents-plugin-tool/internal/mcp/config_registry_lookup.go`,
    `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*`
    → `ai-docs/manuals/config-settings-ui.md`
  - `agents-plugin-wsflow/` (only if a manifest edit proves necessary) →
    `ai-docs/manuals/wsflow-mirroring.md`

## Prior Decisions

- 261214-feat-codex-app-server-multiplexer (2026-12-16, commit): "Owner Proposal A TOP PRIORITY (2026-12-16 20:03 KST, holder-process-leak-audit); strictly default=false with NO unsupervised activation on Home Mac or Office PC" — bearing: constrains
- 45ad705ef128 (2026-12-16, commit): "Phase 1 goals 3 and 4 are opt-in only. Resolve the setting for each fresh holder with project and repo overrides and no session override. No live configuration was changed." — bearing: preserved by confirmed (6528); earlier session wording corrected
- 261217-chore-sync-develop-into-track-056 (2026-12-18, commit): "Preserved 0.56.0 T3 manifests, deleted legacy file store/entrypoints, nullable v1 board_sidecar, SQLite agenda publication/rollback, both disabled multiplexers" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Runtime wsagent/exec_cutover.go, mcp/config_registry_lookup.go, wsconfig/scope.go, 11 wsi18n tables, tests, and manuals named below. |
| scope.surface | cross-module | Existing public config key codex.app_server_multiplexer; wsagent runtime, mcp registry, wsconfig resolver and wsi18n. |
| scope.new_public_symbol | no | Existing wsconfig.ItemCodexAppServerMultiplexer at agents-plugin-tool/internal/wsconfig/scope.go#L314-L316; no new public symbol required. |
| scope.new_type_contract | no | Phase 1 changes defaults through existing wsconfig.NewResolver; no new type/signature required. |
| scope.test_surface | existing | agents-plugin-tool/internal/mcp/codex_multiplexer_test.go and internal/wsagent/codex_shard_test.go; additional existing catalog coverage below. |
| complexity.reuse_points | confirmed | wsconfig.NewResolver accepts builtin defaults; builtinConfigDefaults already reads codexAppServerMultiplexerKey.Default. |
| complexity.side_effect_risk | high | Shared rolloutResolver also serves exec/fs/quota/supervisor; default enables shared process lifecycle for eligible launches. |
| risk.correctness | high | Runtime ignores catalog default today; (6528) confirms preserving the deliberate no-session contract at codex_shard.go#L21-L30. |
| risk.fit | moderate | Confirmed Codex-only scope; (6528) preserves the existing per-holder no-session contract. |
| risk.test | high | Existing tests pin false and zero session reads; runtime unset/explicit-false behavior needs coverage, including alternate roots. |
| risk.security_or_contract | high | Multiplexing shares app-server processes; scope precedence and fail-closed reads are contract-sensitive. |

## Phases

### Phase 1: Flip Codex multiplexer default ON (runtime, catalog, i18n, docs, tests)

Goal: every layer that states or supplies the Codex default agrees on
`true`, and the launch path actually resolves unset → `true`.

Source-verified starting points (re-check before editing; line numbers are
claim evidence, not edit targets):

Confirmed contract correction (6528): `codex_shard.go:21-26` intentionally
excludes session overrides. Keep its empty-key read, no-session MCP read limits,
and zero-session-read test assertions. Runtime precedence for this switch is
`project > repo > global > builtin`; the generic resolver supporting session
precedence does not make it a supported scope for this key.

1. **Runtime wiring (critical).** `agents-plugin-tool/internal/wsagent/exec_cutover.go:223-232`
   — `rolloutResolver` returns `wsconfig.NewResolver(cfg, nil, reader, nil)`;
   the `nil` builtin map is why a catalog-only flip does nothing. Its caller
   for this switch is `agents-plugin-tool/internal/wsagent/codex_shard.go:23-30`
   (`configureShard` → `GetBool("", wsconfig.ItemCodexAppServerMultiplexer)`;
   error leaves `enabled=false`). Inject the builtin default `true` for this
   key on that resolver path (e.g.
   `map[string]string{wsconfig.ItemCodexAppServerMultiplexer: "true"}`, or a
   canonical builtin-map helper — see `(6519)`), so unset → `true` while an
   explicit `false` at project/repo/global scopes wins; session reads stay excluded. Note `rolloutResolver` is shared
   (exec/fs/quota/supervisor cutovers also read through it), so the injected
   map must be additive for this key only and must not change other keys'
   resolution. An import-cycle constraint applies: `internal/mcp` imports
   `internal/wsagent`, so `wsagent` cannot reuse the mcp-side declared key;
   `wsconfig.ItemCodexAppServerMultiplexer` already exists at
   `agents-plugin-tool/internal/wsconfig/scope.go#L314-L316`; a shared default
   value/helper, if wanted, belongs in `wsconfig`, with a test tying the two
   sides to the same default. Check for any other Codex
   resolver/fallback that hardcodes `false` before declaring done.
2. **Config catalog & schema.** `agents-plugin-tool/internal/mcp/config_registry_lookup.go:97-104`
   — `codexAppServerMultiplexerKey` currently `Default: "false"`,
   `DefaultValue: false`, description "disabled by default". Flip default
   and `DefaultValue` to `true` and reword the description to enabled by
   default with explicit `false` opt-out. This single flip propagates to
   MCP-side resolvers because `builtinConfigDefaults()` in
   `agents-plugin-tool/internal/mcp/server_config.go:17-19` already sources
   this key from `codexAppServerMultiplexerKey.Default` — do not duplicate
   the literal there. Also update the stale comment at
   `agents-plugin-tool/internal/wsconfig/scope.go:314-316` ("disabled by
   default"). Verified: `agents-plugin-wsflow/config-manifest.json`,
   `dashboard-config-manifest.json`, and `agy-config-manifest.json` contain
   no `codex.app_server_multiplexer` entry, and
   `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-catalog.json`
   carries only label/description i18n references (no default) — expect no
   manifest edit: bounded literal search of `agents-plugin-wsflow/*config-manifest.json`
   returned no matches for this key. `config_manifest_parity_test.go` covers
   Claude/AGY settings, not this Codex default; `TestDashboardSettingsUICatalog`
   in `agents-plugin-tool/internal/mcp/dashboard_settings_ui_catalog_test.go`
   checks registry/manifest/catalog coverage.
3. **i18n (all 11 locales).** `js.settings.key.codex.app_server_multiplexer.description`
   sits at line 8536 in every file under
   `agents-plugin-tool/internal/wsi18n/tables/{de,en,es,fr,it,ja,ko,pt-BR,ru,zh-Hans,zh-Hant}.json`
   (verified in all 11). Rewrite each translation from
   disabled-by-default to enabled-by-default wording, including the explicit
   `false` opt-out and the Codex `>= 0.177.1` note. Those details are not in
   the current descriptions (for example, `en.json#L8536` states only sharing,
   read-at-launch, and disabled-by-default).
4. **Docs/manuals.** `ai-docs/manuals/release-compatibility.md` Row 63
   (line 169) currently says "preserving rollout defaults
   (`agy.acp_multiplexer=false`, `codex.app_server_multiplexer=false`)" —
   update the Codex half to the new default and leave AGY `false` untouched
   for v0.56.0. `ai-docs/manuals/ws-mcp.md:2925-2928` states the Codex
   `=false` default — update likewise. `ws-mcp.md:4099-4100` ("Keep both
   multiplexers disabled", standalone recovery runbook) is an explicit
   operator action, not a default statement: reword only if needed so the
   recovery steps still explicitly disable multiplexing rather than relying
   on the old default; do not weaken the recovery safety intent.
5. **Tests.** Update false-default assertions and add precedence coverage:
   - `agents-plugin-tool/internal/mcp/codex_multiplexer_test.go:18-22`
     asserts `DefaultValue == false` and builtin `"false"` — flip both
     expectations to `true`. `TestCodexMultiplexerTuneAndList` also expects
     builtin `"false"` at line 76; update that default assertion.
   - `agents-plugin-tool/internal/wsagent/codex_shard_test.go` —
     `TestCodexShardReloadAndDrain` calls `launch(cfg.RepoRoot, false, 0)`
     (line 269) as the disabled case with nothing stored; under the new
     builtin that unset launch resolves enabled, so the disabled case must
     store an explicit `false` (and the helper's session-override read
     assertions must remain zero). The alternate-root disabled launch at line 276
     also currently relies on unset resolving false. Add explicit cases: unset → `true`-enabled,
     explicit `false` at repo/project scope → disabled.
   - `agents-plugin-tool/internal/wsconfig/codex_multiplexer_test.go` injects
     its own `"false"` builtin map (test-local), so it should keep passing
     unchanged; extend it only if a canonical `wsconfig` default is added.
   - `agents-plugin-tool/internal/mcp/config_manifest_parity_test.go` —
     retained Claude/AGY regression coverage; it has no Codex default assertion.
     Run `TestDashboardSettingsUICatalog` in
     `agents-plugin-tool/internal/mcp/dashboard_settings_ui_catalog_test.go`
     for registry/manifest/catalog coverage (see step 2).
   - Read-limits tuples (e.g. `dashboard_settings_config_test.go:162`
     `{ItemCodexAppServerMultiplexer, false, true}`) assert scope limits,
     not defaults — leave unchanged.
   - New/edited tests must run in isolation and follow the unified wait
     criteria in `ai-docs/manuals/testing.md` (no new raw sleeps/timeouts).

Verification boundary: from `agents-plugin-tool/`, run the focused tests —
`go test ./internal/mcp/... ./internal/wsagent/... ./internal/wsi18n/... ./internal/wsconfig/...`
scoped with `-run` to the multiplexer/registration/shard tests first, then
the package suites for the touched packages. Passing requires evidence of
both unset → `true` and explicit `false` → `false` at the runtime
(`rolloutResolver`/`configureShard`) layer, not only at the catalog layer.
