---
title: "사장된 구 pi.* 설정 키 코드 잔재 제거 및 config.list 비노출 정리"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 98e3d9e17981a31d
sage-review-completeness-reviewed: 98e3d9e17981a31d
completed: 2026-12-21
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
  Additional signature-update sites are `internal/wsagent/compaction.go:832,880`,
  `internal/wsagent/compaction_fallback.go:31`,
  `internal/wsagent/compaction_idle_nudge.go:83,90`,
  `internal/wsagent/pooled_compaction.go:64`, and
  `internal/wsconfig/compaction_summary_compat_test.go:85` (bounded search for
  `.Compaction(` under `agents-plugin-tool/internal/`).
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
   display while leaving `~/.ws/config.json` bytes identical on reads and
   refused `config.tune`; unrelated accepted writes preserve retired entries
   and values through the existing writer (JSON re-serialization allowed).
   Keep `config.tune` refusal intact. Compatibility tier is **T0/T1**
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
     `resolved_overrides`/`config` and text output, while reads and refused tunes leave file bytes identical, unrelated
     accepted writes retain retired entries/values via the existing writer,
     and old binaries may still display the same stored keys. No
     data is changed or refused: `config.get` continues through the normal
     resolver read (`internal/mcp/config_manifest.go:546-620`), and
     `config.tune` continues refusing retired keys before any write
     (`internal/mcp/server_dispatch_config.go:65-71`,
     `internal/mcp/config_manifest_test.go:710-727`). Recovery/reopen with
     either version retains the stored entries/values.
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

6. **Storage preservation ((6402)=a, Owner confirmed 2026-12-21).**
   `config.list`, `config.get`, and refused `config.tune` leave
   `~/.ws/config.json` file bytes identical. Unrelated accepted writes preserve
   retired entries and values using the existing writer
   (`agents-plugin-tool/internal/wsconfig/preserve.go:14-45`); JSON
   re-serialization is allowed.
   **Rejected:** option b, expanding the writer contract to preserve exact raw
   JSON bytes during unrelated accepted writes.

## Constraints

- Do **not** auto-prune or modify retired `~/.ws/config.json` entries/values.
  Reads and refused tunes must leave file bytes identical; unrelated accepted
  writes retain retired entries/values through the existing writer, whose JSON
  re-serialization is allowed per (6402). The preservation guarantees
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
- Global decision ID floor is 6402; new IDs start at (6403). Decision
  (6399)=a remains confirmed. Further decisions follow the ticket-handler.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Implementation conventions (matching edited paths per `AGENTS.md`):
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/ws-mcp.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  (`ai-docs/manuals/config-settings-ui.md` is not required for the planned edits:
  `config_registry.go` is cited as a prohibited edit target, not an edited file.
  Read that manual if an implementation change touches any covered path.)
- Performance: display filtering is in-memory only over the already-loaded
  view; add no file reads, writes, or config rewrites on the `config.list`
  path, and preserve copy-on-write cloning of shared snapshots.

## Prior Decisions

- 261123-chore-ws-retire-pi-harness (2026-11-23, Decisions): "Config keys retire without migration (technical (22))." — bearing: supports
- 261117-feat-ws-hosted-compaction-lifecycle (2026-11-17, Decisions): "use scalar keys `compaction.lead_advisory`, `compaction.lead_hard`, `compaction.worker_advisory`, `compaction.worker_hard`" — bearing: constrains
- 94c6d6b (2026-11-19, commit): "live-reload compaction thresholds on config.tune" — bearing: constrains
- 48ecaeed (2026-11-30, commit): "T0 for old->new (old clients/parsers ignore additive structured fields and legacy string summary still parses" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/mcp/compaction.go, internal/wsagent/catalog.go, internal/wsconfig/compaction.go and callers/tests |
| scope.surface | public-interface | config.list JSON/text visibility changes; config.get and config.tune contracts preserved |
| scope.new_public_symbol | no | Retired-key predicate is MCP-internal; exported fields/method and parameter are removed |
| scope.new_type_contract | yes | Resolver.Compaction signature and CompactionProtocol fields/method change across Go packages |
| scope.test_surface | existing | internal/mcp/config_list_view_test.go, config_manifest_test.go; internal/wsagent/compaction_test.go; internal/wsconfig/compaction_test.go |
| complexity.reuse_points | confirmed | hideConfigDiscovery lazy map cloning, manifest discard, ScopedShow and Resolver.Get |
| complexity.side_effect_risk | moderate | Display filtering touches shared RAM views and resolver signature changes affect several packages |
| risk.correctness | moderate | Preserve config.get reads, config.tune refusal, live advisory reads and stored overrides |
| risk.fit | moderate | Existing visibility and manifest seams fit; all compaction callers must be updated together |
| risk.test | moderate | Existing fallback tests require signature changes and retired-key JSON/text preservation regression coverage |
| risk.security_or_contract | moderate | config.list output changes while persisted config and write refusal remain contractual |

## Phases

### Phase 1: Remove dead pi.* compaction remnants and filter retired keys from config.list

Implement Decisions 1-6:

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
- Update the additional `Resolver.Compaction` call sites listed in Background,
  including fallback, idle-nudge, pooled-compaction, and summary compatibility
  tests, for the shortened signature.
- Introduce the single-source retired-key predicate in
  `internal/mcp/config_manifest.go`, apply it to manifest discard and to the
  `config.list` display filter, and ensure both JSON and text views omit
  retired keys while read/list/refused tune leave file bytes identical and
  resolver reads stay unchanged. Preserve retired entries/values during
  unrelated accepted writes using the existing writer (re-serialization allowed).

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
  and `config`) and text; read/list/refused tune leave underlying file bytes identical;
  resolver reads and `config.get` still return stored retired values;
  `config.tune` still refuses retired keys; and unrelated accepted writes
  retain retired entries/values while allowing existing JSON re-serialization.
- Compatibility remains T0/T1 patch-safe on `0.56.x`; no stored config
  migration or rewrite is introduced.

### Result (b4ed8bca) - 2026-12-21

Phase 1 landed in `c0f0c746` + repair `b4ed8bca` on `impl/develop/mural-jury-poet`
over base `403aff7307a9c4870c7849bfb53b1a56ee484fba`:

- Deleted the unreachable `pi.compaction_advisory_percent` /
  `pi.compaction_hard_percent` cases from `isCompactionTuneKey` together with
  their `internal/wsagent/mcp_harness_names_test.go` allowlist rows (same commit).
- Deleted `CompactionProtocol.LegacyAdvisory`/`LegacyHard`/`LegacyKey` and the
  `Resolver.Compaction` `legacy` parameter; all 20 call sites updated
  (`internal/mcp/compaction.go`, `internal/wsagent/{compaction,compaction_fallback,compaction_idle_nudge,pooled_compaction}.go`,
  plus wsconfig/wsagent/wsconfigservice tests). `AdvisoryEnabled` and the generic
  `wsconfigservice.Rule.LegacyKey` hook are unchanged. Stored legacy values remain
  preserved as ordinary entries but are no longer consulted;
  `TestCompactionLayerMajorAndLegacyRoundTrip` now asserts that removal (including
  the eight additional `.Compaction(` sites in `internal/wsconfig/compaction_test.go`).
- Single-source `isRetiredConfigKey` predicate in `internal/mcp/config_manifest.go`
  (exactly one `pi.` prefix literal and one `dashboard.pi_spawn_enabled` literal,
  with `Retained name check` comment for the harness scanner) drives manifest
  discard (manifest keys validated before the retired skip) and the new
  `hideRetiredConfigKeys` `config.list` display filter alongside
  `hideConfigDiscovery` (lazy map cloning; JSON+text omit retired keys).
  Retired keys are not registered in `config_registry.go`; `config.tune` refusal
  and `config.get` reads are unchanged; reads/list/refused tunes leave file bytes
  identical and unrelated accepted writes preserve retired entries/values.
  `claude.*` and `agents.model_aliases` untouched.

Verification (all passing):

- `go test ./internal/wsconfig/ ./internal/wsconfigservice/` (full packages) ok.
- `internal/mcp`: `TestRetiredPiManifestKeysAreIgnored`,
  `TestConfigListRetiredPiKeysHiddenButPreserved` (new; JSON+text hidden,
  bytes identical on list/refused tune, resolver reads preserved, unrelated-write
  preservation, global+project seeding), `TestConfigListDeprecatedTinyAndClassifierHiddenButPreserved`,
  `TestConfigListStructuredCloneViews`, `TestConfigListStructuredDiscoveryHidden`,
  `TestConfigListHiddenDiscoveryPreservesRAMSnapshotUnderConcurrency`,
  `TestDashboardSettingsCatalog`, `TestDashboardAdapterReadLimitsKeepHarnessKeyScopes` ok.
- `internal/wsagent`: `TestCommonCodeHasNoHarnessNameBranch` (exercises the
  `mcp_harness_names_test.go` allowlist) + `TestHarnessNameScan*`,
  `TestCompactionDescriptors`, `TestCompactionHostedClaudeIgnoresLegacyAdvisory` ok;
  `internal/wsconfigservice` `TestCompactionHostedClaudeProvenance` ok;
  `internal/wstestutil` `TestTestwaitRatchet|TestWindowsTestStaticGuards` ok.

Review: lead-approved `full` (four lenses, medium-clamped, read-only). Round 1 over
`403aff73..c0f0c746` clean with two minors, both repaired in `b4ed8bca`
(manifest validation before retired skip; project-scope test seeding). Round 2 over
`403aff73..b4ed8bca` clean in all four lenses (correctness carries one remaining
non-blocking minor: a retired dashboard manifest entry with malformed metadata is
now validated and can reject the whole manifest instead of being silently skipped;
malformed-metadata-only edge, recorded unresolved in the handoff report).
No reviewer emitted an `escalation:` signal.
