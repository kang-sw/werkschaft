---
title: "사장된 구 pi.* 설정 키 코드 잔재 제거 및 config.list 비노출 정리"
---

# Retire dead legacy pi.* config key remnants and hide them from config.list

## Background

The retired Pi integration left code-level remnants of `pi.*` configuration
keys and a dead legacy compaction fallback path. The stored values in
`~/.ws/config.json` and the refusal behavior of `config.tune` must remain
unchanged, but the dead code and display leakage should be removed.

Verified source state in this worktree (Go paths under `internal/` are
relative to `agents-plugin-tool/`):

- **Dead compaction tune literals.** `isCompactionTuneKey`
  (`agents-plugin-tool/internal/mcp/compaction.go:22-39`) retains
  `"pi.compaction_advisory_percent"` and `"pi.compaction_hard_percent"`
  (`:34-35`). Both keys are undeclared: a `pi.*` manifest namespace is
  discarded before declaration (`internal/mcp/config_manifest.go:197-200`), and
  `config.tune` refuses any key that is neither a config-registry entry nor a
  declared manifest key (`internal/mcp/server_dispatch_config.go:65-71`). Thus
  the two literals in `isCompactionTuneKey` are unreachable for a successful
  tune. The harness-name scanner pins those exact literals in
  `internal/wsagent/mcp_harness_names_test.go:11-12`, so that allowlist and the
  source deletion must land in the same commit.
- **Dead compaction fallback path.**
  `CompactionProtocol.LegacyAdvisory` and `LegacyHard` are Go-internal fields
  without JSON tags (`internal/wsagent/catalog.go:144-161`, fields at
  `:158-159`), and `LegacyKey` (`:169-178`) maps only
  `compaction.lead_advisory` / `compaction.lead_hard` to them. No catalog sets
  either field (`ClaudeCatalog` at `internal/wsagent/catalog.go:390-394`,
  `PiRPCCatalog` at `internal/wsagent/pirpc.go:204-211`), so `LegacyKey`
  always returns `""` in production. Its call sites are
  `internal/mcp/compaction.go:135-143`, `internal/mcp/dashboard_settings_config.go:65-67`,
  and `internal/wsagent/compaction.go:917-922`; tests also pin it in
  `internal/wsagent/compaction_test.go:99` and
  `internal/wsconfigservice/compaction_claude_test.go:13`. The live
  `CompactionProtocol.AdvisoryEnabled` field (`catalog.go:160`) is read at
  `internal/wsagent/compaction.go:912-916` and must stay.
  `Resolver.Compaction` (`internal/wsconfig/compaction.go:110-125`) accepts a
  `legacy` string and consults it at `:123-125`; after removing
  `CompactionProtocol.LegacyKey`, no live caller can pass a non-empty legacy
  key. `internal/wsconfig/compaction_test.go:33-127` exercises that parameter
  (`:39`, `:54`, `:111-113`).
- **Retired keys leak into `config.list`.** `config.list` builds the scoped
  view with `wsconfig.ScopedShow` (`internal/mcp/server_dispatch_config.go:30-31`),
  which enumerates every key stored in project, global, repo, or session
  overrides and resolves it through `Resolver.Get`
  (`internal/wsconfig/scoped_show.go:45-114`), then applies
  `hideConfigDiscovery` before rendering JSON and text
  (`server_dispatch_config.go:46-50`). `hideConfigDiscovery`
  (`internal/mcp/server_config.go:280-320`) hides only registry entries with
  `HiddenFromDiscovery()` (`internal/mcp/config_registry.go:69-71,108`).
  Neither the retired `pi.*` namespace nor `dashboard.pi_spawn_enabled` is
  registered, so stored values of those keys appear in
  `view.Config.Overrides`, `view.ResolvedOverrides`, and the text
  `overrides:` lines (`internal/mcp/config_list_view.go:52-60`).
- **Retired-key discard is inline today.** The manifest discard checks are
  `namespace == "pi."` (`internal/mcp/config_manifest.go:197-200`) and
  `namespace == "dashboard." && raw.Key == "dashboard.pi_spawn_enabled"`
  (`:226-228`). `TestRetiredPiManifestKeysAreIgnored`
  (`internal/mcp/config_manifest_test.go:710-727`) asserts both are discarded
  and that `config.tune` still refuses them; the scanner pins the
  `dashboard.pi_spawn_enabled` literal in `config_manifest.go`
  (`internal/wsagent/harness_name_scan_test.go:130`).
- **Stored overrides are read/written per key.** `wsconfig.Config` stores
  overrides as additive maps (`internal/wsconfig/config.go:44-54`), and
  `Resolver.Set` / `Unset` modify only the requested key
  (`internal/wsconfig/resolver.go:173-231,253-260`). Hiding keys from
  discovery must not rewrite or prune the stored file.

## Decisions

1. **Retire dead `pi.*` code and hide retired keys from `config.list` display
   ((6399)=a, Owner confirmed 2026-12-21).** Remove the dead code remnants and
   hide retired `pi.*` and `dashboard.pi_spawn_enabled` keys from `config.list`
   display while preserving stored `~/.ws/config.json` untouched on read/write
   and keeping `config.tune` refusal intact. Compatibility tier is **T0/T1**
   (patch-safe on `0.56.x`), as detailed in Decision 2.
2. **Compatibility tier: T0/T1 (patch-safe on `0.56.x`)** per
   `ai-docs/manuals/release-compatibility.md`:
   - **T0 (transparent) for dead-code removal.** Deleting the unreachable
     `pi.compaction_*` literals (`internal/mcp/compaction.go:34-35`), the
     Go-internal `CompactionProtocol` fields/method
     (`internal/wsagent/catalog.go:158-159,169-178`), and the unused
     `Resolver.Compaction` `legacy` parameter
     (`internal/wsconfig/compaction.go:113,123-125`) changes no wire shape,
     store format, or accepted input. Stored config maps remain additive
     (`internal/wsconfig/config.go:44-54`).
   - **T1 (display-degraded) for `config.list` display filtering.** The new
     binary omits retired keys from `config.list` JSON
     `resolved_overrides`/`config` and text output, while stored bytes remain
     untouched and old binaries may still display the same stored keys. No
     data is changed or refused: `config.get` continues through the normal
     resolver read (`internal/mcp/config_manifest.go:546-620`), and
     `config.tune` continues refusing retired keys before any write
     (`internal/mcp/server_dispatch_config.go:65-71`,
     `internal/mcp/config_manifest_test.go:710-727`). Recovery/reopen with
     either version leaves the stored config intact.
3. **Retired-key predicate is single-source in `internal/mcp/config_manifest.go`.**
   Add one explicit predicate matching the retired `pi.` namespace prefix and
   the exact `dashboard.pi_spawn_enabled` key, and use it for both the manifest
   discard at `config_manifest.go:197-200,226-228` and the `config.list`
   display filter. Do not register retired keys in `config_registry.go`: a
   registry entry would let `resolveConfigEntryForKey` accept `config.tune`
   writes for them and violate `TestRetiredPiManifestKeysAreIgnored`
   (`config_manifest_test.go:710-727`; registry lookup is used at
   `server_dispatch_config.go:65-71`, and hidden registry entries still route
   through it per `config_registry.go:69-76`).
4. **Apply the retired-key display filter alongside `hideConfigDiscovery` in
   `handleConfigList`.** Remove matching keys from the rendered view
   (`view.Config.Overrides`, `view.Config.StructuredOverrides`,
   `view.ResolvedOverrides`) and catalog knobs, cloning maps lazily exactly as
   `hideConfigDiscovery` does (`internal/mcp/server_config.go:280-320`) so
   shared wsconfig RAM snapshots are never mutated. JSON and text `config.list`
   must both omit retired keys.
5. **Remove the entire dead compaction fallback chain.**
   - Delete the two `pi.compaction_*` cases from `isCompactionTuneKey`
     (`internal/mcp/compaction.go:22-39`) and remove their scanner allowlist
     rows (`internal/wsagent/mcp_harness_names_test.go:11-12`) in the same
     commit.
   - Delete `CompactionProtocol.LegacyAdvisory`, `LegacyHard`, and `LegacyKey`
     (`internal/wsagent/catalog.go:158-159,169-178`), preserving
     `AdvisoryEnabled`.
   - Remove the `legacy` parameter and legacy-key branch from
     `Resolver.Compaction` (`internal/wsconfig/compaction.go:110-125`) because
     no live caller supplies one after `LegacyKey` is removed; update all
     callers and tests listed in Background. Stored legacy keys remain
     preserved as ordinary config entries, but are no longer consulted as
     compaction fallbacks.
   - Stop assigning `rule.LegacyKey` in
     `internal/mcp/dashboard_settings_config.go:65-67` and stop supplying it in
     the test helper `internal/wsconfigservice/compaction_claude_test.go:13`.
     Keep the generic `wsconfigservice.Rule.LegacyKey` hook itself unchanged.
   - **Rejected:** allowing `config.tune(reset: true)` to delete retired keys
     (option b — out of scope for this patch). **Rejected:** auto-pruning
     retired keys from `config.json` on write (option c — destructive rewrite
     of shared config without a raw recovery copy -> T3 minor boundary).
     **Rejected:** skipping code changes / manual local file cleanup only
     (option d).

## Constraints

- Do **not** auto-prune or modify stored `~/.ws/config.json` overrides.
  Stored bytes must remain untouched on read/write; the preservation guarantees
  in `TestConfigListDeprecatedTinyAndClassifierHiddenButPreserved`
  (`internal/mcp/config_list_view_test.go:117-152`) and
  `TestConfigListHiddenDiscoveryPreservesRAMSnapshotUnderConcurrency`
  (`:154-236`) must remain intact.
- Do **not** add retired `pi.*` or `dashboard.pi_spawn_enabled` keys to
  `config_registry.go` (including as `HideFromDiscovery`/`Unimplemented`
  entries); `config.tune` refusal must remain
  (`TestRetiredPiManifestKeysAreIgnored`, `config_manifest_test.go:710-727`).
- Do **not** alter `claude.compaction_advisory_*` or `claude.display_summary_*`
  (actively read by standalone Claude hooks).
- Do **not** alter legacy `"pi"` tier buckets under `agents.model_aliases`
  (separate tier-routing surface handled by `retired_pi_tiers.go`).
- Do **not** add a `config.tune(reset: true)` bypass for retired keys.
- Keep `CompactionProtocol.AdvisoryEnabled` and its live read at
  `internal/wsagent/compaction.go:912-916`.
- Keep the pinned `dashboard.pi_spawn_enabled` literal inside
  `internal/mcp/config_manifest.go` (its scanner site is
  `internal/wsagent/harness_name_scan_test.go:130`) while consolidating the
  retired-key predicate there.
- Global decision ID floor is 6400: this ticket mints no new open decision IDs
  because (6399)=a settles scope. Any purely technical decision requiring an ID
  during implementation starts at (6401) and stays closed within this ticket;
  no Open Decision Queue is carried.
- Implementation conventions (matching edited paths per `AGENTS.md`):
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/ws-mcp.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  (`ai-docs/manuals/config-settings-ui.md` is not required: no file in its
  `AGENTS.md` row is edited.)
- Performance: display filtering is in-memory only over the already-loaded
  view; add no file reads, writes, or config rewrites on the `config.list`
  path, and preserve copy-on-write cloning of shared snapshots.

## Phases

### Phase 1: Remove dead pi.* compaction remnants and filter retired keys from config.list

Implement Decisions 1-5:

- Delete the unreachable `pi.compaction_advisory_percent` and
  `pi.compaction_hard_percent` cases from `isCompactionTuneKey` and update the
  scanner allowlist in `internal/wsagent/mcp_harness_names_test.go`.
- Delete `LegacyAdvisory`, `LegacyHard`, and `LegacyKey` from
  `CompactionProtocol`; remove the `legacy` parameter from
  `Resolver.Compaction`; update callers in `internal/mcp/compaction.go`,
  `internal/mcp/dashboard_settings_config.go`,
  `internal/wsagent/compaction.go`, and the affected tests
  (`internal/wsagent/compaction_test.go`,
  `internal/wsconfig/compaction_test.go`,
  `internal/wsconfigservice/compaction_claude_test.go`), keeping
  `AdvisoryEnabled`.
- Introduce the single-source retired-key predicate in
  `internal/mcp/config_manifest.go`, apply it to manifest discard and to the
  `config.list` display filter, and ensure both JSON and text views omit
  retired keys while stored config files and resolver reads stay unchanged.

Verification expectations:

- Targeted tests pass in `agents-plugin-tool`, including
  `TestRetiredPiManifestKeysAreIgnored`,
  `TestDashboardSettingsCatalog`,
  `TestDashboardAdapterReadLimitsKeepHarnessKeyScopes`,
  `TestConfigListStructuredCloneViews`,
  `TestConfigListDeprecatedTinyAndClassifierHiddenButPreserved`,
  `TestConfigListHiddenDiscoveryPreservesRAMSnapshotUnderConcurrency`,
  `TestCompactionLayerMajorAndLegacyRoundTrip`,
  `TestCompactionDescriptors`,
  `TestCompactionHostedClaudeProvenance`,
  `TestCompactionHostedClaudeIgnoresLegacyAdvisory`, and the harness-name
  scanner tests (`internal/wsagent/mcp_harness_names_test.go`,
  `internal/wsagent/harness_name_scan_test.go`).
- Regression coverage proves stored `pi.*` and `dashboard.pi_spawn_enabled`
  overrides are hidden from `config.list` in both JSON (`resolved_overrides`
  and `config`) and text; the underlying stored file bytes and resolver reads
  remain unchanged; `config.get` still reads stored retired keys without
  error; and `config.tune` still refuses retired keys.
- Compatibility remains T0/T1 patch-safe on `0.56.x`; no stored config
  migration or rewrite is introduced.
