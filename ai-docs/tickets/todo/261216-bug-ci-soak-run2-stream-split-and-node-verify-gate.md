---
title: "CI 소크 Run 2: stream.js 분할, 진부한 switch-hotfix 테스트 제거 및 Node 스위트 검증 게이트 보강"
related:
  261216-bug-ci-soak-run1-windows-shard-fixtures-and-diagnostics: sibling CI soak ticket
---

# CI Soak Run 2: Split `stream.js`, Retire Obsolete `switch-hotfix` Check, and Close Node-Suite Verify Gate

## Background

CI Soak Run 2 (`https://github.com/kang-sw/werkschaft/actions/runs/49694098814` at `988f50ac5a8c86fd51b0934297e0ecf180bcc430`) passed all five previously failing Run 1 shards (29 pass / 6 fail overall), but failed deterministically across Ubuntu and Windows on two frontend/Node-suite regressions (Clusters A and B) rooted in a shared verification-gate gap:

1. **Cluster A (`TestFrontendLoafPhase4Contracts` / `loaf-phase4-assets.test.cjs`)**: `agents-plugin-tool/internal/wswhiteboard/assets/stream.js` grew from 58,718 B to 59,898 B in commit `a1a40fd7a7`, breaching its strict `< 59,392` B cap (at least 507 B over). The test comment at `loaf-phase4-assets.test.cjs:11-14` already documents splitting the file as the planned follow-up rather than raising the cap again.
2. **Cluster B (`TestSwitchHotfixClient` / `switch-hotfix.test.cjs:25-37`)**: Commit `7be699fbb1` intentionally replaced `var pendingGraph` buffering with abort-on-suspend and refetch-on-activate (`dashboard-ticketmap.js:907-926,1083-1097`), which is already verified end-to-end by `ticketmap-state.test.cjs:254-283`. In `switch-hotfix.test.cjs:30`, `s.indexOf('    var pendingGraph')` returns `-1`, producing an empty slice and leaving `c.fetchGraph` undefined.
3. **Systemic gate gap & stale markers**: `npm run verify` executes only `frontend/src/**/*.test.ts`, two `wstestutil` suites, and `frontendcontract` Go checks (`agents-plugin-tool/frontend/package.json:7-12`). Node-only `testdata/*.test.cjs` suites under `internal/wsdashboard/` and `internal/wswhiteboard/` (~80 ms each) run only through `//go:build browser` Go wrappers (`board_snap_deck_test.go:1-25`, `frontend_node_suites_test.go:1`, `ticketmap_model_test.go:22-30`), which skip under `-short` (CI lite) and untagged `go test`. Because `TestBrowserTagGuard` forbids `exec.Command("node")` in untagged Go tests and `frontend-authoring.md` §7/§8 mandates `npm run verify` plus untagged `go test`, neither frontend workers nor CI lite ever executed these suites before merge. A static audit of 288 literal source-slice markers also found two stale unreferenced suites: `agents-plugin-tool/internal/wsdashboard/frontend-perf-1642.test.js:630` (passes vacuously via `-1 < N` against `overview.js:276`) and `agents-plugin-tool/internal/wsdashboard/testdata/files-explorer.browser.cjs:22,27` (stale marker, only referenced by `agents-plugin-tool/internal/frontendcontract/testdata/jstestwait-baseline.tsv:1016`).

## Open Decision Queue

Last ID: (5102)

- (5100) [open] [policy] Scope of `npm run verify` Node-suite gate and orphaned test cleanup before `v0.55.10`
  Context: `internal/wsdashboard/` and `internal/wswhiteboard/` contain 388 non-`.browser.cjs` Node test files (228 under `testdata/`), of which ~136 appear unreferenced by any Go test or script. Wiring only the currently CI-executed (Go-wrapped) Node-only suites closes the exact gate gap that missed Clusters A and B without risking unknown breakage in unverified legacy orphans right before `v0.55.10`.
  - a: (Recommended) Wire all CI-active (Go-wrapped) Node-only `testdata/*.test.cjs` suites (excluding `*.browser.cjs`) into `npm run verify` and update `ai-docs/manuals/frontend-authoring.md`; add a shared fail-loud `between(src, start, end)` helper (migrating modified/sibling marker-slicing tests); delete obsolete test 2 of `switch-hotfix.test.cjs` (`:25-37`); delete the two confirmed stale orphaned suites (`frontend-perf-1642.test.js` and `files-explorer.browser.cjs` plus its `jstestwait-baseline.tsv:1016` row); defer auditing the remaining ~136 unreferenced historical JS test files to a separate post-`v0.55.10` chore ticket.
  - b: Wire all 388 non-browser Node tests under `internal/wsdashboard/` and `internal/wswhiteboard/` into `npm run verify` immediately and fix or retire every failing orphan before `v0.55.10`.
  - c: Fix only Cluster A (`stream.js` split) and Cluster B (delete `switch-hotfix.test.cjs` test 2) before `v0.55.10`, deferring the `npm run verify` gate, `between()` helper, and stale orphan cleanup entirely to post-`v0.55.10`.
  Recommended: a - closes the systemic verification gap deterministically for `v0.55.10` while keeping pre-release blast radius bounded.
- (5101) [open] [technical] Split `stream.js` at line 742 (`// Lazy history...`) into `stream-lazy.js` immediately after `"stream.js"` in `pageStreamFiles`, retaining the `59,392` B cap entry for `stream.js`
  Splitting at `stream.js:742` (`40,380` B remaining in `stream.js`, `19,518` B moved to `stream-lazy.js`) and registering `"stream-lazy.js"` immediately after `"stream.js"` in `pageStreamFiles` (`render_assets.go:45-54`) over cutting earlier at line 710 (to restore the `40,960` B cap) — cutting at `:710` breaks `board-scroll-update-boundary-fixture.cjs:66` (`payload`/`refresh`/`shell` at `:378/:391/:726`), whereas `:742` preserves all raw-file test targets (`stream_script_test.go:209-217`, `board-scroll-update-boundary-fixture.cjs:66`, `frontendcontract/testdata/allowlist.tsv:140-141`), stays inside the shared outer IIFE (`stream.js:5`..`stream-hydrate.js:364`), and produces a byte-identical concatenated stream script (SHA-256 unchanged).
- (5102) [open] [announced] Compatibility Tier T0 and `stream-navigation.js` out-of-scope boundary
  Cited: `AGENTS.md` `### Compatibility Tiers`, `ai-docs/manuals/release-compatibility.md`, `loaf-phase4-assets.test.cjs` (`stream-navigation.js` is 48,461 B / 49,152 B cap, 691 B headroom). Pure client-side asset split and test/verify tooling with zero wire, protocol, or served-byte changes (T0); `stream-navigation.js` stays untouched in this ticket and is tracked as a post-`v0.55.10` follow-up.

## Constraints

- **Compatibility Tier:** T0 — zero wire, protocol, store, or served-byte changes. The concatenated stream script served by `render_assets.go` (`pageStreamFiles`) and `asset-source.cjs` MUST have the exact same SHA-256 hash before and after splitting `stream.js`.
- **Shared IIFE & assembly order:** `stream.js:5` opens an outer IIFE closed at `stream-hydrate.js:364`. `stream.js:742` (after closing `split` at `:741`, before `function lazy` at `:750`) is an internal declaration boundary inside that shared IIFE, not an independently parseable standalone script. `"stream-lazy.js"` MUST be placed immediately after `"stream.js"` in `pageStreamFiles` (`render_assets.go:45-54`) to preserve variable initialization (`fetching`, `nameBatch`, `targets`, `imageStamp`) and top-level listener registration order (`stream.js:1047-1066`), and its filename MUST match `stream-*.js` for `//go:embed` (`render_assets.go:26`) and `asset_source_test.go:47-64`.
- **Raw `stream.js` consumers preserved:** `stream_script_test.go:209-217` (`readyHeight` at `:430`), `board-scroll-update-boundary-fixture.cjs:66` (`payload`/`refresh`/`shell` at `:378/:391/:726`), and `frontendcontract/testdata/allowlist.tsv:140-141` (`stream.js` + `admitted`/`resume`) MUST continue matching against `stream.js`.
- **Asset list & sourcemap consistency:** Update `asset_source_test.go:89` and `loaf-phase4-assets.test.cjs:8`, keep LF line endings only, and verify `jank_sourcemap_test.go:180`.
- **OS/CI parity & wait-criteria rules:** Never add `exec.Command("node")` in untagged Go test files (`TestBrowserTagGuard`, `ai-docs/manuals/testing.md`); never add new `jstestwait` baseline rows (`ai-docs/manuals/frontend-authoring.md`).
- **Out of scope:** Do not modify `stream-navigation.js` (48,461 / 49,152 B cap).
- **Applicable manuals (`AGENTS.md` `### Implementation Conventions`):**
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/live-ui-workflow.md`

## Phases

### Phase 1: Split `stream.js`, retire obsolete `switch-hotfix` check, and close Node-suite verify gate

Implement the settled options from `(5100)`, `(5101)`, and `(5102)` once confirmed:

- Split `agents-plugin-tool/internal/wswhiteboard/assets/stream.js` per settled `(5101)` and verify byte-identical assembled stream output (SHA-256 match against pre-split base), `TestFrontendLoafPhase4Contracts`, `TestPageSource*`, `TestHistoryReadyHeightAcceptsZeroHeightRows`, `jank_sourcemap_test.go`, board-scroll-boundary tests, and `frontendcontract`.
- Retire obsolete test 2 of `agents-plugin-tool/internal/wsdashboard/testdata/switch-hotfix.test.cjs` (`:25-37`) and confirm `TestSwitchHotfixClient` and `ticketmap-state.test.cjs` pass.
- Execute the settled `(5100)` scope for `npm run verify`, `ai-docs/manuals/frontend-authoring.md`, the fail-loud marker-slicing helper, and stale orphaned suite cleanup.
- Verification boundary: `npm run verify`, `go test -tags browser -run 'TestFrontendLoafPhase4Contracts|TestSwitchHotfixClient|TestTicketmapModel' ./internal/wsdashboard ./internal/wswhiteboard`, untagged `go test ./internal/wswhiteboard ./internal/wsdashboard ./internal/frontendcontract`, and `TestTestwaitRatchet` / `TestBrowserTagGuard` all pass cleanly.
