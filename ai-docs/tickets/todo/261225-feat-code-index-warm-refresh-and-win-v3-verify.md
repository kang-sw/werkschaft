---
title: "warm git-status 바닥 지연 축소 및 네이티브 Windows V3 검증 (Slice 4)"
parent: 261225-epic-optimistic-layered-treesitter-symbol-grep
related:
  261225-feat-code-index-core-and-symbol-grep: landed Slice 1 (.done/)
  261225-feat-fs-grep-hybrid-usage-and-lexical-kinds: Slice 2 (ready/ promotion per (48)=a)
  261225-feat-code-index-cpp-rust-3tier-extractor: Slice 3 (deferred per (48)=a)
---

# Warm Refresh Git-Status Floor Reduction and Native Windows V3 Verification (Slice 4)

## Background

Warm refresh of the dirty overlay currently pays a verified ~130-200 ms `git status --porcelain=v1 -z -uall` floor on every query, which dominates the otherwise `<50 ms` definition lookup. Separately, the index's file-operation pattern has not been measured on native Windows (V3/Defender), where per-file costs differ sharply. This slice lowers the warm floor with bounded cached dirty state and records a native Windows baseline.

## Deferral Gate

`(48)=a` (2026-12-25): this ticket stays in `todo/` and must not be promoted to `ready/` until empirical Office PC (`C0000146`) Windows V3 latency and `git status` refresh benchmarks on landed Slice 1 pinpoint the actual refresh and V3 pain points.

## Slice 1 Landed Facts

- Slice 1 (`261225-feat-code-index-core-and-symbol-grep`) is in `.done/` (merged `55076afdab`, sweep closed `cb8b726736`). Code lives in `agents-plugin-tool/internal/wscodeindex/`; grammars come from the Core98 pack through the local MIT-only `./third_party/gotreesitter-runtime`; the compatibility row is Row 88 (`ai-docs/manuals/release-compatibility.md:252`, T0).
- The warm snapshot reuse to replace is in `internal/wscodeindex/snapshot.go` with an explicit `2 s` TTL, keyed by worktree `HEAD` OID and git index mtime per `(41)=b`.

## Decisions

Owner-confirmed:

- `(06)=a`: pure-Go optimistic layered design with 3-tier fallback stays intact; dirty overlay correctness is never traded for speed.
- `(25)=ok`: central DB stays separate from `ext-cache.sqlite` and `indexer/index.db`; cold parse cap `min(4, NumCPU)`.
- `(31)=a`: this is Slice 4; Slice 1 is landed, Slices 2 and 3 are siblings.
- `(48)=a` (2026-12-25): deferred in `todo/`; see Deferral Gate.
- `(32)=ok`: verified technical defaults (no build tags, DB at `Layout.SharedDir`, shutdown hook in `(*Server).Close`).
- `(41)=b` context: Slice 1 delivers bounded per-worktree warm snapshot reuse (worktree `HEAD` OID + git index mtime via `git rev-parse --git-path index` + explicit `2 s` TTL in `snapshot.go`) and conditional Tier 3 text counting to meet the `<50 ms` p95 end-to-end gate on warm hits. This slice upgrades that TTL-bounded reuse to event-driven / persistent warm refresh, eliminating TTL staleness while preserving Rule 6's 3-process cap and Windows V3 parity.

**Compatibility Tier: T0 transparent.** Internal performance optimization only; no MCP surface, schema, or config change.

Approach:

- Replace the Slice 1 TTL-bounded snapshot reuse with event-driven / persistent invalidation (no TTL staleness window).
- Use a bounded watcher or cached dirty state to avoid re-running `git status` on every query.
- On watcher overflow or miss, fall back cleanly to `git status --porcelain=v1 -z -uall`.
- Respect `ai-docs/manuals/performance.md` Rules 1, 4, 6, 7, 8, and 9: no unbounded watcher goroutines and no per-file stat storms.
- Measure native Windows V3/Defender file-op counts and latency per `ai-docs/manuals/performance.md` and `ai-docs/manuals/windows-dogfood.md`.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- `CGO_ENABLED=0`; at most 3 resident `ws-mcp` processes; no sidecar.
- Unified test wait criteria (`wstestutil.Wait*`, no new raw sleeps/timeouts); `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` must pass.

## Phases

### Phase 1: Warm refresh floor reduction and native Windows V3 verification

Goals:

- Implement bounded watcher / cached dirty state in `internal/wscodeindex` with a clean fallback to `git status --porcelain=v1 -z -uall` on overflow or miss.
- Run the native Windows V3 verification per `ai-docs/manuals/windows-dogfood.md` and record a file-op count and latency report.

Verification (quantitative):

- Warm refresh is `<30 ms` on a clean or small-dirty repo, versus the 130-200 ms baseline.
- No TTL staleness: an edit made within what was the Slice 1 TTL window is visible on the next query.
- Dirty-write correctness holds under rapid edits (create, modify, delete, rename): no stale or missing overlay entries after the next query.
- Watcher overflow forces the git-status fallback and results stay correct.
- A native Windows V3 file-op count and latency report is recorded.
- Static, wait, and process guards pass: `TestSelfSpawnGuard`, `TestThreeProcessLiveGuard`, `TestWindowsTestStaticGuards`, `TestTestwaitRatchet`.
