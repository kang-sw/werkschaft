---
title: "internal/mcp·wsconfig·wslive 대형 Go 파일 4종(config_registry·tier_routing·config·ring_store) 30KiB 이하 기계적 분할"
related:
  261127-refactor-split-oversized-multi-responsibility-files: "Wave 2 Batch 2B parallel lane (config_registry + wsconfig + wslive/ring_store)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 694028916be85f88
sage-review-design-reviewed: 694028916be85f88
completed: 2026-12-24
---

# Split Wave 2 Oversized Config and Ring-Store Go Files (`mcp/config_registry.go`, `wsconfig/tier_routing.go`, `wsconfig/config.go`, `wslive/ring_store.go`) `<= 30 KiB`

## Background

Four remaining clean production Go source files across `internal/mcp`, `internal/wsconfig`, and `internal/wslive` exceed the repository's `35 KiB` Wave 2 split threshold (`agents-plugin-tool/internal/mcp/git_merge_size.go` soft ceiling `40 KiB`, target `<= 30 KiB`) on `develop @ d593496c5a29` (all verified LF-only, zero `.gitattributes` overrides):

- `agents-plugin-tool/internal/mcp/config_registry.go` (`47,315 B`, `1,067` lines)
- `agents-plugin-tool/internal/wslive/ring_store.go` (`46,681 B`, `1,726` lines)
- `agents-plugin-tool/internal/wsconfig/tier_routing.go` (`43,957 B`, `1,176` lines)
- `agents-plugin-tool/internal/wsconfig/config.go` (`42,165 B`, `1,212` lines)

Under Owner decisions `(6927)=a` and `(6928)=a` (umbrella `261127-refactor-split-oversized-multi-responsibility-files`), this ticket splits all 4 files mechanically into 9 cohesive same-package Go files, each `<= 30 KiB` (`<= 30,720 B`), with **zero test-pin churn** (`insights_watermark_test.go:85` and `scripts/check-companion-choice-compat.py` untouched) and **zero config-registry semantic changes**.

## Decisions

- **Pure mechanical zero-behavior-change same-package split (`T0 transparent`):** Preserve all exported and unexported types, functions, methods, config registry keys/order/defaults/descriptions, tier-routing resolution, config file update helpers, ring-store I/O attribution, and package initialization order verbatim.
- **Zero churn on external script & `file_io_site:` pins:**
  - `agents-plugin-tool/scripts/check-companion-choice-compat.py:342,359,380` extracts `updateConfigFile` (`L1011`) and `normalizedTier` (`L1150`) directly from `internal/wsconfig/config.go`. Keeping `L998–1212` inside `config.go` keeps that script 100% intact.
  - `agents-plugin-tool/internal/wsdashboard/insights_watermark_test.go:85` pins `"wslive/ring_store.go"` (`open`/`read_file` `file_io_site`). Extracting only the two pure non-I/O ranges `L52–316` and `L974–1546` (verified zero `wsstate.*`, `ringReadFile`, or `os.*` file-I/O calls) retains every file-I/O call site inside `ring_store.go` with zero test edits.
  - `internal/mcp/config_registry.go` has zero `harness_name_scan_test.go` allowlist entries (its harness-word mentions in `L606–1067` are long prose `Description` strings `> 24 B` with whitespace, which are not gated; `internal/wsconfig` and `internal/wslive` are outside `scanRoots` at `harness_name_scan_test.go:266–270`) and is covered by `ai-docs/manuals/config-settings-ui.md` (`AGENTS.md:202`, `config-settings-ui.md:41`); splitting the `configRegistry` slice cleanly at `L605/L606` preserves the exact slice element order at package init without altering any key, adapter, manifest, or i18n entry.
- **Convention hook sync (`AGENTS.md:202` and `ai-docs/manuals/config-settings-ui.md:41`):** Because `AGENTS.md:202` enumerates exact paths (`config_registry.go`, `config_registry_lookup.go`, ...) rather than a glob to bind edits to `ai-docs/manuals/config-settings-ui.md`, register `agents-plugin-tool/internal/mcp/config_registry_tail.go` alongside `config_registry.go` in both `AGENTS.md:202` and `ai-docs/manuals/config-settings-ui.md:41` in the same change so future workers editing keys in `config_registry_tail.go` keep the live convention hook intact.
- **Exact 9-file cohesive split layout** (baseline line ranges, raw slice byte counts, and original `package`+`import` header upper bounds verified on `develop @ d593496c5a29`; pruning unused imports manually or via `goimports` before `gofmt` reduces each new file further):
  1. `agents-plugin-tool/internal/mcp/config_registry.go` (`47,315 B`, `1,067 L`, orig header `L1–14` = `293 B`) -> 2 files `<= 30,720 B`:
     - `config_registry.go` (`L1–605`, `26,662 B` + `~40 B` `append(..., configRegistryEntriesTail...)` wiring = `~26,702 B`): keeps registry types, helpers, and `var configRegistry = append(append(compactionConfigEntries(), []configKeyEntry{ ... }...), configRegistryEntriesTail...)` (`L347–605`, closing the entry at `L605` before `{` at `L606` / `Key: wsconfig.ItemWorkflowProfile` at `L607`), preserving the exact `configRegistry` slice order (note: `L347–1067` alone is `30,756 B`, 36 B over `30,720 B`, which is why the split occurs at `L605/L606`).
     - `config_registry_tail.go` (`L606–1067`, `20,653 B` raw + `293 B` orig header + `~45 B` `var configRegistryEntriesTail = []configKeyEntry{` = `~20,991 B` upper bound): holds the remaining entries starting at `{` (`L606`, `Key: wsconfig.ItemWorkflowProfile` at `L607`) through `L1067` (closing with `}`).
  2. `agents-plugin-tool/internal/wsconfig/tier_routing.go` (`43,957 B`, `1,176 L`, orig header `L1–14` = `152 B`) -> 2 files `<= 30,720 B`:
     - `tier_routing.go` (`L1–621`, `23,297 B` with existing header): tier-routing schema, parsing, and normalization.
     - `tier_routing_resolve.go` (`L622–1176`, `20,660 B` raw + `152 B` orig header = `20,812 B` upper bound): starts at `// TierHop is one transition...` (`L622`) through `L1176`.
  3. `agents-plugin-tool/internal/wsconfig/config.go` (`42,165 B`, `1,212 L`, orig header `L1–15` = `189 B`) -> 2 files `<= 30,720 B`:
     - `config.go` (`L1–499` `18,555 B` + `L998–1212` `7,554 B` = `26,109 B`): retains core config load/types plus `errConfigUnchanged` (`L998`), `updateConfigFile` (`L1011`), and `normalizedTier` (`L1150`) so `scripts/check-companion-choice-compat.py` needs zero edits.
     - `config_resolve.go` (`L500–997`, `16,056 B` raw + `189 B` orig header = `16,245 B` upper bound): `ResolveAgent` (`L500`) through `useAliasMappingForBackend` (`L997`).
  4. `agents-plugin-tool/internal/wslive/ring_store.go` (`46,681 B`, `1,726 L`, orig header `L1–24` = `265 B`) -> 3 files `<= 30,720 B`:
     - `ring_store.go` (`L1–51` `1,613 B` + `L317–973` `17,640 B` + `L1547–1726` `4,952 B` = `24,205 B`): retains every file-I/O call site (`ringReadFile` `L47`, `ReadDir` `L330,951,1571,1640,1696,1716`, `OpenFile` `L728`, `CreateTemp` `L921`, `Stat` `L1706,1721`) so `insights_watermark_test.go:85` (`"wslive/ring_store.go"`) needs zero edits.
     - `ring_store_mem.go` (`L52–316`, `6,981 B` raw + `265 B` orig header = `7,246 B` upper bound): pure in-memory segment naming, observers, `PinRing`/`UnpinRing`/`DropRing`, `close` (zero file-I/O calls).
     - `ring_store_read.go` (`L974–1546`, `15,495 B` raw + `265 B` orig header = `15,760 B` upper bound): pure ring entry/page/fingerprint helpers (`appendRingEntries`, `appendRingNamed`, `sliceRingPage`, `RingFingerprint`, `RingWatermarkFingerprint`, `listRingNames`, `readRingPage*`, `ReadRingRecords*`; zero direct file-I/O calls).
- **Rejected alternatives:**
  - A 2-way split of `wslive/ring_store.go` (`L1–973` + `L1547–1726` = `31,186 B`) exceeds `30,720 B`, while moving I/O into a new file would require editing `insights_watermark_test.go:85`; the 3-way split keeps all files well below `30,720 B` with zero test edits.
  - A top/bottom split of `wsconfig/config.go` moving `updateConfigFile` or `normalizedTier` would break `scripts/check-companion-choice-compat.py:342,359,380`.

## Constraints

- `T0 transparent`: zero config catalog, key metadata, tier-routing resolution, config file serialization, or ring-store I/O attribution changes.
- Every resulting Go file (all 9 files) must measure `<= 30,720 B` (`30 KiB`, including `package` and `import` headers) after `gofmt` and remain LF-only (zero `\r`).
- Zero edits to `internal/wsdashboard/insights_watermark_test.go`, `scripts/check-companion-choice-compat.py`, `internal/wsagent/harness_name_scan_test.go`, `agents-plugin-wsflow/*config-manifest.json`, `.gitattributes`, or `internal/frontendcontract/testdata/allowlist.tsv`.
- New filenames must not introduce harness tokens (`werk`, `codex`, `claude`, `agy`, `pi`).
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: `ai-docs/manuals/config-settings-ui.md` (declared for `agents-plugin-tool/internal/mcp/config_registry.go`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)

## Prior Decisions

- `d9ab7ec0` (2026-12-23, commit): "Made workflow.mode live in config_registry.go while keeping NoAgentVisible: true and RequiresLeadAuthority: true." — bearing: constrains
- `52e16621` (2026-12-14, commit): "readRingDirEntries retries ReadDir once on concurrent MkdirAll/ErrNotExist with T0 compatibility and zero extra happy-path I/O." — bearing: constrains
- `261208-feat-daemon-startup-insights-watermark-and-audit-async-scan` (2026-12-08, commit `2ec39491`): "Capture ring fingerprints before full reads; insights_watermark_test.go pins wslive/ring_store.go file I/O attribution." — bearing: constrains
- `261204-feat-tier-routing-triage-group-split` (2026-12-04, commit `a0734146`): "Implements Depth-1 triage tier-routing group split in wsconfig/tier_routing.go with cycle/chain/legacy-bundle guards." — bearing: constrains
- `261127-refactor-split-oversized-multi-responsibility-files` (2026-12-24, Decisions): "Target <= 30 KiB per resulting file; every split is a T0 transparent behavior-preserving mechanical split." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 4 Go files edited and 5 new same-package Go files created across `internal/mcp`, `internal/wsconfig`, and `internal/wslive` (9 resulting Go files), plus registering `config_registry_tail.go` in `AGENTS.md:202` and `ai-docs/manuals/config-settings-ui.md:41` |
| scope.surface | internal | Intra-package declaration relocation only; zero exported signature, config key, catalog order, or I/O attribution changes |
| scope.new_public_symbol | no | Verbatim relocation of existing symbols plus unexported `configRegistryEntriesTail`; zero new exported symbols |
| scope.new_type_contract | no | Config registry metadata, tier-routing schema/resolution, config persistence, and ring-store formats stay verbatim |
| scope.test_surface | existing | Covered by existing `internal/wsconfig`, `internal/wslive`, `internal/mcp`, `TestInsightsWatermark`, `TestCommonCodeHasNoHarnessNameBranch`, and `scripts/check-companion-choice-compat.py` with zero test edits |
| complexity.reuse_points | not-applicable | Pure mechanical intra-package Go split with no new abstractions |
| complexity.side_effect_risk | moderate | Splits package-level `configRegistry` var via `configRegistryEntriesTail` and must preserve `check-companion-choice-compat.py` extraction plus `wslive/ring_store.go` I/O attribution (`insights_watermark_test.go:85`) |
| risk.correctness | low | Verbatim intra-package Go relocations preserving `configRegistry` order and verified by host + Windows `go vet`, package suites, and compat script |
| risk.fit | low | Follows Wave 2 Batch 1A Go split pattern; all 9 resulting files measure `<= 26,702 B` (`<= 30,720 B`) with zero filename collisions |
| risk.test | low | Existing unit, watermark, harness-scan, and compat-probe suites cover all 4 files directly with zero test edits |
| risk.security_or_contract | low | T0 transparent move-only split; zero config manifest, key catalog, `allowlist.tsv`, or `.gitattributes` changes |

## Phases

### Phase 1: Mechanical split of `mcp/config_registry.go`, `wsconfig/tier_routing.go`, `wsconfig/config.go`, and `wslive/ring_store.go`

Out of scope: `internal/wsdashboard/insights_watermark_test.go`, `scripts/check-companion-choice-compat.py`, `internal/wsagent/harness_name_scan_test.go`, config manifests, `.gitattributes`, `allowlist.tsv`, and other Wave 2 files in `internal/mcp`, `internal/wsconfig`, or `internal/wslive`.

1. Split all 4 files along the exact seams in `## Decisions`, preserving `configRegistry` order via `configRegistryEntriesTail`, retaining `updateConfigFile`/`normalizedTier` in `wsconfig/config.go`, retaining every file-I/O call site in `wslive/ring_store.go`, pruning unused imports manually or via `goimports`, formatting with `gofmt`, and registering `agents-plugin-tool/internal/mcp/config_registry_tail.go` in `AGENTS.md:202` and `ai-docs/manuals/config-settings-ui.md:41`.
2. Verify from `agents-plugin-tool/`:
   - `gofmt -l internal/mcp/config_registry*.go internal/wsconfig/tier_routing*.go internal/wsconfig/config.go internal/wsconfig/config_resolve.go internal/wslive/ring_store*.go` is empty.
   - All 9 resulting files measure `<= 30,720 B` (`wc -c`) and contain zero CR (`\r`) bytes (`! grep -l $'\r' internal/mcp/config_registry*.go internal/wsconfig/tier_routing*.go internal/wsconfig/config.go internal/wsconfig/config_resolve.go internal/wslive/ring_store*.go`).
   - `git diff -- internal/wsdashboard/insights_watermark_test.go scripts/check-companion-choice-compat.py internal/wsagent/harness_name_scan_test.go internal/frontendcontract/testdata/allowlist.tsv ':(top).gitattributes' ':(top)agents-plugin-wsflow/*config-manifest.json'` is empty.
   - `go vet ./internal/mcp ./internal/wsconfig ./internal/wslive` and `GOOS=windows go vet ./internal/mcp ./internal/wsconfig ./internal/wslive` pass.
   - `go test -count=1 ./internal/wsconfig/... ./internal/wslive/...` passes.
   - `go test -count=1 -run 'TestConfig|TestSettings|TestTierRouting' ./internal/mcp` passes.
   - `go test -count=1 -run TestInsightsWatermark ./internal/wsdashboard` passes with zero edits to `insights_watermark_test.go`.
   - `python3 scripts/check-companion-choice-compat.py` (no arguments; `L429–431` exits 2 on any CLI arg) passes and confirms `updateConfigFile` and `normalizedTier` remain extractable from `internal/wsconfig/config.go`.
   - `go test -count=1 -run TestCommonCodeHasNoHarnessNameBranch ./internal/wsagent` passes.

### Result (3db5532b) - 2026-12-24

Mechanically split all 4 oversized Go files into 9 cohesive same-package LF-only Go files (`<= 30,720 B` each, zero CR bytes) with zero behavioral, API, initialization-order, or file-I/O attribution changes (`T0 transparent`), and registered `agents-plugin-tool/internal/mcp/config_registry_tail.go` alongside `config_registry.go` in `AGENTS.md:202` and `ai-docs/manuals/config-settings-ui.md:41`.

- Commit range (code + convention-hook docs): `4429873bcd7bd739e47ee06b8c20d38a0a2903de..3db5532b6ea1a82de8cc893d57c12ae586cd1f31` (11 files, +2420/-2368).
- Resulting Go file sizes (`wc -c`, all `<= 30,720 B`, zero `\r`):
  - `agents-plugin-tool/internal/mcp/config_registry.go`: `26,644 B`
  - `agents-plugin-tool/internal/mcp/config_registry_tail.go`: `20,898 B`
  - `agents-plugin-tool/internal/wsconfig/tier_routing.go`: `23,296 B`
  - `agents-plugin-tool/internal/wsconfig/tier_routing_resolve.go`: `20,726 B`
  - `agents-plugin-tool/internal/wsconfig/config.go`: `26,109 B`
  - `agents-plugin-tool/internal/wsconfig/config_resolve.go`: `16,113 B`
  - `agents-plugin-tool/internal/wslive/ring_store.go`: `24,183 B`
  - `agents-plugin-tool/internal/wslive/ring_store_mem.go`: `7,099 B`
  - `agents-plugin-tool/internal/wslive/ring_store_read.go`: `15,649 B`
- Guarded files untouched (`git diff` empty): `internal/wsdashboard/insights_watermark_test.go`, `scripts/check-companion-choice-compat.py`, `internal/wsagent/harness_name_scan_test.go`, `internal/frontendcontract/testdata/allowlist.tsv`, `.gitattributes`, `agents-plugin-wsflow/*config-manifest.json`.
- Verification (all exit 0):
  - `gofmt -l` on all 9 files: empty
  - `go vet ./internal/mcp ./internal/wsconfig ./internal/wslive`: pass
  - `GOOS=windows go vet ./internal/mcp ./internal/wsconfig ./internal/wslive`: pass
  - `go test -count=1 ./internal/wsconfig/... ./internal/wslive/...`: pass (`wsconfig` 32.728s, `wslive` 7.145s)
  - `go test -count=1 -timeout 40m -run 'TestConfig|TestSettings|TestTierRouting' ./internal/mcp`: pass (49.860s)
  - `go test -count=1 -run TestInsightsWatermark ./internal/wsdashboard`: pass (2.222s)
  - `go test -count=1 -run '^TestCommonCodeHasNoHarnessNameBranch$' ./internal/wsagent`: pass (3.336s)
  - `python3 scripts/check-companion-choice-compat.py` (post-commit against `3db5532b6ea1`): pass 6/6, 0 skips, 0 warnings (`PASS identical dotted/normalizedTier callers across 11 tags`; retained `/private/var/folders/qz/mxbhy9fs5zq_ymx5vr1_ztv80000gn/T/companion-choice-compat-q_groqqs`).
- Review (`review_scope: full`, Round 1, `4429873bcd7bd739e47ee06b8c20d38a0a2903de..3db5532b6ea1a82de8cc893d57c12ae586cd1f31`): all 4 lenses clean with read-only `ws/review.receipt` records and zero escalation triggers:
  - `code-review-correctness` (clamped `large` -> `medium`, `morallyfifthspiritualearwig`, `2026-12-24T02:48:44Z`): clean
  - `code-review-fit` (native `agy.medium`, `revengeverifyendnotetaps`, `2026-12-24T02:48:10Z`): clean (1 minor doc pointer note on `ai-docs/manuals/config-settings-ui.md:68`)
  - `code-review-test` (native `agy.medium`, `salvagingspottysulkshrubbery`, `2026-12-24T02:48:06Z`): clean
  - `code-review-performance` (clamped `large` -> `medium`, `puzzlingpathquotequery`, `2026-12-24T02:48:14Z`): clean


## Resolution (2026-12-24)

Mechanically split mcp/config_registry.go, wsconfig/tier_routing.go, wsconfig/config.go, and wslive/ring_store.go into 9 LF-only Go files <= 30,720 B (T0, 3db5532b6ea1); all vet/test/compat checks and 4-lens full review passed cleanly with read-only receipts.
