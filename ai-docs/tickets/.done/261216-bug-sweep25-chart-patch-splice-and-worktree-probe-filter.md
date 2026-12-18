---
title: 스윕 25 수선 — 차트 속성 전용 wb:change 스플라이스 누락 및 풀 워크트리 Git 프로브 필터링
related:
  261215-feat-ws-view-chart-local-json-snapshot: follow-up (repairs S25-I1 and S25-I2 from Immediate Sweep 25)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 84b2e888d75f11fe
sage-review-completeness-reviewed: 84b2e888d75f11fe
completed: 2026-12-16
---

# Fix Immediate Sweep 25 chart attribute-only wb:change splice and pooled worktree Git probe filtering

## Background

Immediate Sweep 25 (`e00d77f268e71427ab084adf494660c40d7c40f5..68f63cf8d8e91ea1554f7a26a26dcc51ff62ae9a`, findings artifact `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@f5a06e21/review-paths/62208580-01-findings.md`, claim commit `38b5bcaab4f2`) passed the full verification suite with zero Critical findings and surfaced two bounded Important findings introduced by `261215-feat-ws-view-chart-local-json-snapshot` (`4fc07ad4e84d`):

1. **`S25-I1` — Attribute-only `wb:change` can persist an unresolved chart `data-src` path (`agents-plugin-tool/internal/wswhiteboard/entries.go:294,333,349,401`, `chart_panel.go:45-51`, `chart_expand.go:161,183-186`):**
   - Decision `(4277)` and Phase 1 of `261215-feat-ws-view-chart-local-json-snapshot` require `wb:change` to expand local chart snapshots inline and refuse missing or unreadable sources before committing the panel (`board_db_write.go:150-162`).
   - Starting from `<ws:view><v:chart title="Sales">{"mark":"bar"}</v:chart></ws:view>` and applying `<wb:change><wb:old>title="Sales"</wb:old><wb:new>title="Sales" data-src="rows.json"</wb:new></wb:change>`, the splice starts after the `<v:chart` opening byte. Provenance tracking in `c76f56350a` records every prior `<v:chart` opening offset and `panelChartSplice` (`chart_panel.go:45-51`) keeps that opening offset in `prior`, so `expandChartSources` (`chart_expand.go:161,183-186`) treats the entire edited chart as previously stored/inactive and skips resolution, validation, and value injection.
   - As a result, a missing file is committed without error and a valid file is persisted with the raw `data-src="rows.json"` path and no injected rows, making reopening or exporting unable to recover the data.

2. **`S25-I2` — Lazy pooled-worktree chart discovery probes every eligible worktree under shared locks (`agents-plugin-tool/internal/mcp/whiteboard_panel_source.go:141,153-179,197-201`, `whiteboard_tools.go:215-216`):**
   - When a local `<wb:panel src="fragment.md"/>` contains a chart pointing into a leased pooled worktree, lazy discovery runs during `Apply` while holding session and board locks (`session_state.go:669-693`, `whiteboard_registry.go:205-212`, `wswhiteboard/board_db_write.go:138-150`).
   - Although the resolver already knows the absolute chart source path, discovery runs `git worktree list`, a root `rev-parse`, and a separate `rev-parse` + lease/ancestry check for every eligible worktree before checking lexical path containment at `whiteboard_panel_source.go:197-201`. With 20 pooled worktrees, one chart issues 22 serial Git launches under lock (`worktree_tools.go:129-131,192-193`, `wsgit/git.go:89-94`), violating `ai-docs/manuals/performance.md` rules 5–6.

## Decisions

Both repairs are bounded autonomous immediate-sweep bug fixes under `### Immediate sweep` and `AGENTS.md` Approval Protocol auto-proceed (no user-facing policy change; strictly restoring settled `(4277)` chart snapshot semantics and `performance.md` rules 5–6).

- **`S25-I1` — Track newly introduced `data-src` attributes on `wb:change` separately from preserved inert examples:**
  - Update provenance/splice tracking in `agents-plugin-tool/internal/wswhiteboard/entries.go`, `chart_panel.go`, and `chart_expand.go` so that an attribute-only `wb:change` that introduces (or modifies into an active tag) a `data-src` attribute inside an existing `<v:chart ...>` opening tag is NOT skipped as a prior-stored inert chart: `expandChartSources` must resolve it, inject inline `data.values`, strip `data-src`, and refuse missing/unreadable files without advancing panel revision.
  - Retain the existing no-read protection for previously stored escaped/inert `data-src` examples: editing unrelated text in or around a previously stored escaped example must still perform zero file reads.
  - Add targeted unit tests in `agents-plugin-tool/internal/wswhiteboard/chart_panel_test.go` covering: (1) attribute-only `wb:change` adding `data-src` for an existing file (asserting injected `data.values` and stripped `data-src`), (2) same edit for a missing file (asserting error and unchanged panel revision/body), and (3) editing a previously escaped example (asserting zero source reads).
  - *Rejected:* Re-scanning every `<v:chart>` in the panel unconditionally on `wb:change` (would break the no-read guarantee on previously stored escaped/inert examples).

- **`S25-I2` — Pre-filter listed pooled worktree roots by lexical containment before Git/lease probes:**
  - In `agents-plugin-tool/internal/mcp/whiteboard_panel_source.go`, filter listed worktree roots by lexical containment against the already-known absolute chart source path **before** running per-worktree `git rev-parse --git-common-dir`, lease reads, or ancestry checks.
  - Cache matching root discovery per batch while preserving release reservation and lease recheck semantics so pool confinement and security checks are unchanged.
  - Extend `TestWhiteboardChartLocalPanelPooledLineage` with the Git spy from `agents-plugin-tool/internal/mcp/whiteboard_panel_dispatch_test.go:48` and assert that adding unrelated sibling pooled worktrees adds zero extra Git probes when resolving a chart pointing into one leased worktree.
  - *Rejected:* Dropping release reservation or lease rechecks, or scanning all worktrees upfront outside the lock for every `whiteboard.update` call regardless of whether any chart references a pooled worktree.

- **Compatibility Tier — T0 transparent:**
  - Pure internal bug fix and lock-path probe reduction preserving the `(4277)` inline chart snapshot format and pooled worktree confinement contract. No MCP tool/argument, `/mcp` hello, shared-store on-disk shape, tracker event, or config/rsrc manifest changes.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)
- Maintain Go 1.23.0 module compatibility (`agents-plugin-tool/go.mod:3`), follow `rule.unified-test-wait-criteria` (zero new raw sleeps/timers/timeout literals or `testwait-baseline` rows), and pass `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`.
- Follow `policy.exec-locked-discipline` (never pass `lane`; use `exec.shell`/`exec.run` for narrow targeted checks and `exec.locked` for `-race` or multi-package suites).
- Keep minor follow-ups `S25-M1..M5` out of scope (tracked via ledger follow-up metadata) and keep review focused on practical impact per `pref.lead-cut-codex-edgecase-loops`. Obtain one clean independent `code-review-lite` pass before closing the ticket and reporting `done` + `next: merge`.

## Prior Decisions

- 261215-feat-ws-view-chart-local-json-snapshot (2026-12-16, Result): "Whiteboard expands `src` and `data-src` on panel creation, full replacement and `wb:change`. The stored text contains HTML-safe inline JSON with the source attribute removed." — bearing: constrains
- ebe58c636f (2026-12-16, commit): "The lazy chart fallback and external-panel preflight share the same parsed source list to avoid a second XML parse." — bearing: constrains
- c76f56350a (2026-12-15, commit): "Track entity-only inert openings through dedent and replacement; track old chart openings rather than view wrappers so new charts inside existing views remain eligible." — bearing: constrains
- c96e86d04d (2026-12-15, commit): "Use original-byte ASCII comparisons and the parser viewClose boundary so Unicode case folding cannot corrupt offsets and lexical skips cannot cross the view close." — bearing: constrains
- 94a14b08ec (2026-12-15, commit): "Keep chart source reads and validation stable across applyWork defaults replay with an invocation-local lazy memo keyed by command index and exact pre-expansion body." — bearing: constrains
- 261206-feat-housekeeping-linear-merge-git-lock-and-worktree-panel-src (2026-12-06, commit): "Panel authorization uses same-clone caller/descendant leases and shared release reservations through fragment and bundle reads. Reuse existing containment, symlink and bundle guards." — bearing: constrains
- 261126-feat-ws-lead-mockup-and-multifile-panel (2026-11-26, Decisions): "`wb:change` on a mockup panel is refused, with a message to re-post `<wb:panel src>` instead." — bearing: supports
- 261115-feat-ws-whiteboard-panel-first-stream (2026-11-16, commit): "Require name on patches so v0.50.0 fails closed on its already-unknown attribute rather than storing a literal replacement." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-tool/internal/wswhiteboard/entries.go`, `chart_panel.go`, `chart_expand.go`, `chart_panel_test.go`; `agents-plugin-tool/internal/mcp/whiteboard_panel_source.go`, `whiteboard_chart_source_test.go` |
| scope.surface | internal | Unexported helpers `panelChartSplice`, `expandChartSources`, `discoverPanelSourceCandidates`, `resolvePooledPanelSource`, and `lazyPanelSourceResolver` inside `internal/wswhiteboard` and `internal/mcp` |
| scope.new_public_symbol | no | Edits only unexported functions and unit tests inside `internal/wswhiteboard` and `internal/mcp` |
| scope.new_type_contract | no | Preserves existing `(4277)` chart snapshot format, `wswhiteboard.Env` contract, and pooled worktree confinement semantics |
| scope.test_surface | existing | `agents-plugin-tool/internal/wswhiteboard/chart_panel_test.go`, `agents-plugin-tool/internal/mcp/whiteboard_chart_source_test.go`, `whiteboard_panel_dispatch_test.go` |
| complexity.reuse_points | confirmed | Reuses `panelChartEntities`/`panelChartSplice` (`chart_panel.go`), `expandChartSources` (`chart_expand.go`), `pathUnder`/`WorktreeReleaseLock` (`whiteboard_panel_source.go`), and Git spy (`whiteboard_panel_dispatch_test.go:48`) |
| complexity.side_effect_risk | moderate | Changes `wb:change` chart provenance/splice logic in `entries.go`/`chart_panel.go`/`chart_expand.go` and pooled worktree discovery under `session_state.go` and `BoardDB.Apply` locks |
| risk.correctness | moderate | Must expand newly added `data-src` in `wb:change` while keeping zero-read protection for previously stored escaped/inert examples and refusing missing files without advancing panel revision |
| risk.fit | low | Bounded T0 internal repair restoring settled `(4277)` chart snapshot semantics and `performance.md` rules 5-6 without changing public APIs or conventions |
| risk.test | moderate | Requires unit tests for attribute-only `wb:change` expansion/refusal/no-read preservation, pooled Git-probe spy count across sibling worktrees, and `-race` + Windows static guard checks |
| risk.security_or_contract | moderate | Must preserve `chartSourceResolver` pooled worktree lineage confinement, `WorktreeReleaseLock`, lease revalidation, and escaped-example zero-read safety |

## Phases

### Phase 1: Repair S25-I1 attribute-only chart patch expansion and S25-I2 pooled worktree containment pre-filter

1. **S25-I1 (`agents-plugin-tool/internal/wswhiteboard/`):**
   - Update `entries.go`, `chart_panel.go`, and `chart_expand.go` so attribute-only `wb:change` edits introducing `data-src` inside an existing `<v:chart ...>` tag are expanded and validated (injecting `data.values`, stripping `data-src`, and refusing missing/unreadable files before persisting), while preserving zero-read protection for previously stored escaped/inert examples.
   - Add unit tests in `chart_panel_test.go` covering existing-file expansion, missing-file refusal with unchanged revision, and zero-read preservation on previously escaped examples.

2. **S25-I2 (`agents-plugin-tool/internal/mcp/`):**
   - Update `whiteboard_panel_source.go` to filter listed worktree roots by lexical containment of the resolved absolute chart path before per-worktree `git rev-parse --git-common-dir`, lease lookup, or ancestry checks, caching matching roots per batch and preserving release reservation and lease recheck invariants.
   - Extend `TestWhiteboardChartLocalPanelPooledLineage` using the Git spy from `whiteboard_panel_dispatch_test.go:48` to assert that unrelated sibling pooled worktrees add zero extra Git probes.

3. **Verification (from `agents-plugin-tool/`):**
   - `gofmt -l` on touched Go files and `git diff --check`.
   - Native and `GOOS=windows GOARCH=amd64` `go vet` across `./internal/wswhiteboard/...`, `./internal/mcp/...`, `./internal/wstestutil/...`.
   - `go test -race -count=5 -v ./internal/wswhiteboard -run 'Test.*Chart|Test.*Panel|Test.*Change'`.
   - `go test -race -count=5 -v ./internal/mcp -run 'TestWhiteboardChart|TestWhiteboardPanel|TestWhiteboardUpdate'`.
   - `go test -count=1 ./internal/wstestutil -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$'`.
   - Obtain one clean independent `code-review-lite` pass on the complete diff before closing the ticket and reporting `done` + `next: merge`.

### Result (4cc7a2e9c5) - 2026-12-16

- S25-I1 now protects stored sourced and ambiguous openings in `chart_panel.go`. A title-only splice that adds `data-src` on an unsourced chart reaches the existing expansion and validation path. The panel stores inline values without the path. Missing files leave the revision and body unchanged. No changes to `entries.go` or `chart_expand.go` were needed. Disjoint tag scans keep malformed input linear and prevent unrelated Markdown from hiding escaped examples. All five escaped-example cases recorded zero source reads.
- S25-I2 now lists pooled roots once per lazy batch and checks containment before probing and caching each matching root. The eager preflight still runs outside the session lock. Each read still reserves the worktree and rechecks the lease. In the POSIX Git spy, adding an unrelated sibling increased launches from five to six on the original code and added zero after the fix. The lineage assertions remain cross-platform.
- The T0 snapshot and authorization contracts are unchanged. S25-M1 through S25-M5 remain outside this repair.
- Go 1.23.0 passed native and Windows AMD64 vet for all three package trees, both static guards, and both five-run race selectors. Whiteboard recorded 3,295 passes and no skips. MCP recorded 185 passes and ten skips across the two opt-in measurement tests. No failures or diagnostic warnings. Formatting and `git diff --check` passed.
- Independent `code-review-lite` and `code-review-performance:medium` reviews of `e8ace26dcd..4cc7a2e9c5` were clean.
