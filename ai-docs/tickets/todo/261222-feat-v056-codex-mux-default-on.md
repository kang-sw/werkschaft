---
title: "v0.56.0 Codex 앱 서버 멀티플렉싱 기본값 ON 전환"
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
  v0.56.0. Unset resolves to `true`; an explicit `false` stored at any scope
  (session, project, repo, or global) still wins and disables multiplexing.
- Defer AGY to post-v0.56.0 (`v0.56.1`): AGY Dogfood #254 Boundary 4 alias
  stability plus the `agy.acp_multiplexer` default ON flip. This ticket does
  not touch AGY defaults, `agy_watchdog.go`, `agy-config-manifest.json`, or
  `acpshard/`.
- Preserve the existing Codex `>= 0.177.1` version gate
  (`codex_shard_version.go`: `codexShardMinimum = "0.177.1"`) and the config
  precedence `session > project > repo > global > builtin`.
- Rejected/Deferred: flipping the AGY default ON in v0.56.0 — deferred to
  v0.56.1 because the Boundary 4 rewrite is too risky immediately before the
  release cut. Claude CLI 2.1.346 muxing — rejected (no), per re-audit; out
  of scope entirely.
- Confirmed `(6518)` [announced] (Owner-confirmed 2026-12-22): T0
  compatibility within the already-approved v0.56.0 T3 minor boundary —
  explicit stored `false` overrides in user/repo/session config remain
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
  precedence (`session > project > repo > global > builtin`).
  - Rejected: catalog/manifest-only edits as the mechanism — rejected
    because `rolloutResolver` passes `nil` builtins, so they never reach
    the Codex launch path at runtime.

## Constraints

- Compatibility tier: `codex.app_server_multiplexer` default ON is **T0**
  within the existing `v0.56.0` **T3** boundary (`(6518)`) — explicit stored
  `false` overrides remain honored; only the unset builtin default flips.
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

## Phases

### Phase 1: Flip Codex multiplexer default ON (runtime, catalog, i18n, docs, tests)

Goal: every layer that states or supplies the Codex default agrees on
`true`, and the launch path actually resolves unset → `true`.

Source-verified starting points (re-check before editing; line numbers are
claim evidence, not edit targets):

1. **Runtime wiring (critical).** `agents-plugin-tool/internal/wsagent/exec_cutover.go:223-232`
   — `rolloutResolver` returns `wsconfig.NewResolver(cfg, nil, reader, nil)`;
   the `nil` builtin map is why a catalog-only flip does nothing. Its caller
   for this switch is `agents-plugin-tool/internal/wsagent/codex_shard.go:23-30`
   (`configureShard` → `GetBool("", wsconfig.ItemCodexAppServerMultiplexer)`;
   error leaves `enabled=false`). Inject the builtin default `true` for this
   key on that resolver path (e.g.
   `map[string]string{wsconfig.ItemCodexAppServerMultiplexer: "true"}`, or a
   canonical builtin-map helper — see `(6519)`), so unset → `true` while an
   explicit `false` at any scope wins. Note `rolloutResolver` is shared
   (exec/fs/quota/supervisor cutovers also read through it), so the injected
   map must be additive for this key only and must not change other keys'
   resolution. An import-cycle constraint applies: `internal/mcp` imports
   `internal/wsagent`, so `wsagent` cannot reuse the mcp-side declared key;
   if a shared canonical constant is wanted it belongs in `wsconfig`, with a
   test tying the two sides to the same default. Check for any other Codex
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
   manifest edit; confirm via `config_manifest_parity_test.go` rather than
   assuming.
3. **i18n (all 11 locales).** `js.settings.key.codex.app_server_multiplexer.description`
   sits at line 8536 in every file under
   `agents-plugin-tool/internal/wsi18n/tables/{de,en,es,fr,it,ja,ko,pt-BR,ru,zh-Hans,zh-Hant}.json`
   (verified in all 11). Rewrite each translation from
   disabled-by-default to enabled-by-default wording, keeping the explicit
   `false` opt-out and the Codex `>= 0.177.1` note.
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
     expectations to `true`.
   - `agents-plugin-tool/internal/wsagent/codex_shard_test.go` —
     `TestCodexShardReloadAndDrain` calls `launch(cfg.RepoRoot, false, 0)`
     (line 269) as the disabled case with nothing stored; under the new
     builtin that unset launch resolves enabled, so the disabled case must
     store an explicit `false` (and the helper's session-override read
     assertions re-checked). Add explicit cases: unset → `true`-enabled,
     explicit `false` at repo/project scope → disabled.
   - `agents-plugin-tool/internal/wsconfig/codex_multiplexer_test.go` injects
     its own `"false"` builtin map (test-local), so it should keep passing
     unchanged; extend it only if a canonical `wsconfig` default is added.
   - `agents-plugin-tool/internal/mcp/config_manifest_parity_test.go` —
     run to prove no manifest change is needed (see step 2).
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
