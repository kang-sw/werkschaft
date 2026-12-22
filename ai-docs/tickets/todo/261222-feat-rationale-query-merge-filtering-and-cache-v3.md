---
title: "근거 검색(rationale.query) 머지 커밋 기본 필터링 및 3세대 캐시 확장"
related:
  261214-feat-rationale-query-compact-high-signal-output: supersedes (4158) %P exclusion; preserves (4167)/(4169) cursor contract
  261215-bug-sweep13-rationale-cache-v2-isolation-and-r2-hardening: follows filename-generation T0 cache isolation precedent (rationale-cache-v2.db, SchemaVersion 1)
  261217-feat-wsrationale-thread-limit-timestamp-sort-and-docs: preserves (5701) page-local contiguous-prefix pagination contract
sage-review-design: pending
sage-review-completeness: pending
---

# Filter Merge Commits by Default in rationale.query via Isolated v3 Cache

## Background

Dogfood origin: `ticket-fact-populator` called `ws/rationale.query` with
`limit: 12` and the 4 KiB byte trimming returned mostly merge commits.

This behavior is faithful to the settled
`261214-feat-rationale-query-compact-high-signal-output` /
`261217-feat-wsrationale-thread-limit-timestamp-sort-and-docs` design, not an
implementation bug:

- Neither the uncached scanner (`agents-plugin-tool/internal/wsrationale/commits.go`,
  `logFormat()` at `commits.go:43-44`: `%H %ad %ct %s %b`) nor the cached path
  (`agents-plugin-tool/internal/wsrationale/source.go`, `CommitLogArgs()` /
  `parseCommitLogChunk()`) captures the `%P` parent count.
- `wsrationalecache` (`rationale-cache-v2.db`, `store.go:67` `commits` table)
  likewise stores no parent count.
- The existing `>50` path cutoff (`highFanoutPaths = 50`, `commits.go:38-39`)
  only guards `stemCommitPaths` attribution (decision `(4158)` in
  `261214-feat-rationale-query-compact-high-signal-output`), not commit
  selection. That decision explicitly rejected adding `%P` parent hashes to
  the cache schema; this ticket supersedes that rejection.
- Records are newest-first, paging keeps whole `(date, pointer)` thread
  groups, and scans use `--diff-merges=first-parent`
  (`commits.go:60`, `source.go:73-76`), so merge commits can consume all 12
  thread slots and the 4 KiB compact ceiling first.

Blanket deletion of merges is nevertheless wrong: `ws/git.merge` commits
carry unique pre-review, audit, compatibility-tier, and watermark-override
AI Context bullets that `rationale.query` is meant to surface. By contrast,
`linear_docs` commits have exactly 1 parent and are unaffected by a
`parent_count >= 2` rule, and subject-text heuristics ("merge" substring,
path-count guessing) are unreliable. Parent count from the git commit header
is the only structural signal.

Spot-checked anchors in this checkout (claim evidence, found by searching
these symbols):

- `rationale.query` declaration, `order` field without `@wireOmit`:
  `agents-plugin-tool/internal/mcp/toolsot/05_git_worktree.d.ts` (`query`
  namespace `ws.rationale`, `order?: "relevance" | "time"`).
- Schema cap: `agents-plugin-tool/internal/mcp/tool_schema_size_test.go:21`
  `const toolSchemaByteCap = 1450`.
- Uncached scan: `commits.go:43` `logFormat()`, `commits.go:47` `rawCommit`,
  `commits.go:166` `parseCommitChunk()` (5-field split).
- Cached scan: `source.go:20` `Commit`, `source.go:73` `CommitLogArgs()`,
  `source.go:107` `parseCommitLogChunk()` (6-field split), `source.go:205`
  `Commit.raw()` conversion into `rawCommit`.
- Assembly: `rationale.go:53` `Options`, `rationale.go:82` `Record`,
  `rationale.go:517` `assemblePage()` (BM25 statistics computed before the
  candidate filter loop; `pageLen` at `rationale.go:688`),
  `rationale.go:18` `var scanTimeout = 20 * time.Second`.
- Formatting: `format.go:205` `writeOmitted()` renders `Result.Omitted`
  (`rationale.go:167-172`); existing coverage in `format_test.go` /
  `compact_test.go`.
- Cache: `manager.go:46-48` `DBName = "rationale-cache-v2.db"`,
  `SchemaVersion = 1`; `store.go:67` `commits` DDL, `store.go:590` insert,
  `store.go:705` `commitColumns`; `trim_test.go:111` asserts the v2 path.
- Warm-up: `agents-plugin-tool/internal/wsdashboard/rationale_warm.go`
  (post-boot single-flight warm-up driving `wsrationalecache.Manager.Warm`).
- Bundled playbook callers of `rationale.query`:
  `agents-plugin-wsflow/rsrc/explore/explore.md:35`,
  `agents-plugin-wsflow/rsrc/ticket-fact-populator/ticket-fact-populator.md:56`,
  `agents-plugin-wsflow/rsrc/ticket-reviewer-design/ticket-reviewer-design.md:37,67`,
  `agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md:60`.
- `ai-docs/manuals/release-compatibility.md`: `## Scenario Sheet` at line 155
  contains 0 existing rationale rows (confirmed by search; this ticket adds
  the first).

Site-mode finding (verified, not assumed): `site.go` parses commits through
the same shared path — `scanSiteChain()` (`site.go:122-132`) calls
`logFormat()` and `runCommitStream()` / `parseCommitChunk()`. Extending
`logFormat()` therefore flows `%P` into site-mode commits automatically; no
separate site log format exists or is needed. The same shared `logFormat()`
is used by `followups.go:82` `scanBodies()`, whose parser must keep working
under the widened field layout. Ticket records have no parents and are
never classified as merges.

## Decisions

1. **`(5590)=a` — Structural fix via `%P` parent counts plus an explicit
   merge policy.** Capture the git header parent count in both the uncached
   scanner and the cached store, and apply an explicit, caller-overridable
   merge policy in `wsrationale`. Title/path-count heuristics and manual
   caller workarounds are rejected (see Rejected alternatives).

2. **`(5591)=a`, `(6524)=ok` — Mode defaults, combined-mode rule,
   cursor-safe pipeline, and omission hint.**
   - Add optional `include_merges?: boolean` across all `rationale.query`
     modes (`true` includes merges; `false` excludes merges). In Go terms
     this is a nil-distinguished optional (`*bool` on `Options`); omitted
     means "apply the mode default".
   - Default when omitted (`nil`): `len(paths) > 0` — covering `paths` alone,
     `paths + since`/`kinds`, and `paths + query` — yields `false`
     (merges excluded). All non-`paths` modes (`query`-only, `site`,
     `pickaxe`, unscoped `Options{}`) yield `true` (merges included).
   - Pre-`pageLen` filtering (`include_merges == false`): compute BM25
     corpus statistics first (the existing `assemblePage` order computes
     `newBM25(records)` before candidate filtering), then drop commits with
     `parent_count >= 2` before `pageLen` slicing and `next_before` cursor
     computation, alongside the existing post-scan candidate filters in
     `assemblePage`. This preserves the `(4167)`/`(4169)`/`(5701)`
     zero-skip contiguous-prefix pagination and the monotonic `next_before`
     cursor: excluded merges never occupy page slots and never create
     cursor gaps.
   - Within-thread ordering (`include_merges == true`): sort non-merge
     commits (`parent_count <= 1`) ahead of merge commits
     (`parent_count >= 2`) *within each thread*, preserving relative order
     within each partition (stable partition), without altering cross-thread
     time/relevance order.
   - Omission hint: when `include_merges == false` and
     `excluded_merges > 0`, append a concise note to `Result.Omitted`
     (rendered by `format.go`) stating the number of excluded merge commits
     and the `include_merges: true` re-query option. Emit nothing extra when
     `excluded_merges == 0`, so existing output/footer tests stay unchanged.

3. **`(5592)=a` — Simple `%P` parent-count classification.**
   `parent_count >= 2` is a merge; `parent_count <= 1` (including 0-parent
   root commits and 1-parent regular/`linear_docs` commits) is non-merge.
   Classification comes from the git commit header `%P` only. There is no
   combined-diff (`--diff-merges=cc`) conflict-merge auto-retention; rare
   conflict merges are reachable via `include_merges: true`. This explicitly
   supersedes `261214-feat-rationale-query-compact-high-signal-output`
   decision `(4158)` ("rather than modifying … to store parent hashes
   (`%P`)"), whose `>50` `stemCommitPaths` cutoff itself is unchanged.

4. **`(6525)=ok` — 1,450 B tool schema cap budget.** `rationale.query` is
   currently 1,435 B on `ws` / 1,439 B on `wsflow` (11 B headroom against
   the 1,450 B cap, `tool_schema_size_test.go:21`). To fund the new argument:
   - Add `@wireOmit` to `order` in `05_git_worktree.d.ts`, saving 120 B on
     the wire while keeping `order`'s enum on the wire and 100% of its
     `ws/doc` prose intact.
   - Add `include_merges?: boolean` with a terse wire description noting the
     default-false-with-paths behavior (e.g.
     `"Include merges (false with paths)."` → ~1,406 B / ~44 B headroom on
     `wsflow`, or `"Include merges."` → ~1,387 B / ~63 B headroom) plus full
     `ws/doc` JSDoc prose stating the mode-default rule.
   - Regenerate `tools_generated.go` via toolgen.

5. **`(6526)=ok` — Isolated `rationale-cache-v3.db`, T0 transparent
   compatibility, and docs.**
   - Bump `wsrationalecache.DBName` to `"rationale-cache-v3.db"` while
     keeping `SchemaVersion = 1` — the exact precedent of
     `261215-bug-sweep13-rationale-cache-v2-isolation-and-r2-hardening`.
     `rationale-cache-v2.db` is untouched, so older binaries keep using
     their v2 cache and no `ErrNewerSchema` refusal can occur.
   - Add `parent_count INTEGER NOT NULL` to the `commits` table
     (`store.go` DDL, insert, and `commitColumns` load list); extend the
     cached `CommitLogArgs()` / `parseCommitLogChunk()` (`source.go`) and the
     uncached `logFormat()` (`commits.go`) with `%P`; carry `ParentCount int`
     on `Commit` (and through `rawCommit` / `Commit.raw()` / `Record` as the
     pipeline requires). The shared `logFormat()` means `site.go`'s chain
     scan and `followups.go`'s body scan parse the widened layout through
     the same `parseCommitChunk()` — verified above; no separate site format
     change.
   - Add a source-backed `T0` scenario row for `rationale-cache-v3.db` and
     the optional `include_merges` argument in
     `ai-docs/manuals/release-compatibility.md` `## Scenario Sheet`.
   - Keep existing bundled playbook calls
     (`agents-plugin-wsflow/rsrc/...`) free of mandatory `include_merges`:
     existing callers auto-benefit on new daemons (paths-mode default
     excludes merges) and stay T0-compatible on older daemons (unknown
     argument absent). Add at most a brief conditional opt-in hint for
     merge-only rationale checks in `ws/doc` and, optionally,
     `ticket-fact-populator.md` / `explore.md` (refreshing the wsflow
     manifest/assets if any `agents-plugin-wsflow/` file is edited).

6. **Rejected alternatives.**
   - Title/path-count merge heuristics — `(5590)` option b; unreliable
     (subjects vary, path counts conflate mechanical sweeps with merges).
   - Manual caller workarounds (each caller filters by hand) — `(5590)`
     option c; pushes a structural fix onto every playbook.
   - Blanket merge exclusion across all modes — `(5591)` option b; loses
     the unique `ws/git.merge` audit rationale in query/site/pickaxe modes.
   - Keeping `paths` default-included and patching playbooks instead —
     `(5591)` option c; contradicts the dogfood failure mode.
   - Cross-thread merge demotion or render-time skip caps — breaks
     `(4167)`/`(4169)`/`(5701)` cursor monotonicity (pages would no longer
     be contiguous prefixes of one active order).
   - `--diff-merges=cc` conflict-merge auto-retention — `(5592)` option b;
     rare, and `include_merges: true` already reaches those commits.
   - In-place `SchemaVersion = 2` bump on `rationale-cache-v2.db` — breaks
     coexistence: older binaries would refuse the newer schema.
   - Editing `order` JSDoc prose instead of `@wireOmit` — loses `ws/doc`
     information to save wire bytes.
   - Defaulting `paths + query` to `include_merges = true` — the combined
     mode is still paths-scoped; the dogfood failure is paths-driven.

## Constraints

- Applicable `AGENTS.md` `### Implementation Conventions` manuals:
  `ai-docs/manuals/shipped-surface-boundary.md` (playbook/tool text ships
  downstream),
  `ai-docs/manuals/skill-authoring.md`,
  `ai-docs/manuals/wsflow-mirroring.md` (refresh wsflow manifest/assets if
  any `agents-plugin-wsflow/` file changes),
  `ai-docs/manuals/ws-mcp.md`,
  `ai-docs/manuals/release-compatibility.md` (source-backed T0 scenario row),
  `ai-docs/manuals/performance.md` (bounded scans; no new per-page git
  invocations), and `ai-docs/manuals/testing.md` including the unified test
  wait criteria for any new tests.
- Preserved invariants:
  - `(4167)`/`(4169)`/`(5701)` cursor monotonicity and zero-skip,
    zero-duplicate contiguous-prefix pagination.
  - `TestListedToolSchemasFitByteCap <= 1,450 B` on every surface, including
    `wsflow`.
  - Output/footer unchanged when `excluded_merges == 0` (no new `Omitted`
    text).
  - `rationale-cache-v2.db` file untouched; `SchemaVersion` stays `1`.
  - `order` enum remains on the wire; its full prose remains in `ws/doc`.
- Explicitly out of scope (tracked separately in `dogfood-followups`):
  upstream `before:` cursor narrowing, per-page `rev-list` and
  `scanTickets` caching, and the 20 s `scanTimeout` pagination timeout fix.
  Also out of scope: deleting legacy v1/v2 cache files, and combined-diff
  (`--diff-merges=cc`) conflict-merge detection.

## Phases

### Phase 1: `%P` parent counts, `include_merges` policy, and the v3 cache

Extend `%P` parsing across the uncached scanner (`commits.go` `logFormat()`
+ `parseCommitChunk()`; shared with `site.go` and `followups.go` — no
separate format), the cached path (`source.go` `CommitLogArgs()` +
`parseCommitLogChunk()` + `Commit.raw()`, `wsrationalecache/store.go`
`commits` DDL/insert/load, `DBName` → `rationale-cache-v3.db`), and the
`wsrationale` assembly (`Options.IncludeMerges *bool` mode defaults,
pre-`pageLen` merge filtering after BM25 statistics, within-thread stable
merge demotion when included, `Result.Omitted` note iff
`excluded_merges > 0`). Update the tool surface
(`05_git_worktree.d.ts`: `@wireOmit` on `order`, `include_merges` with terse
wire description and full `ws/doc` prose; regenerate `tools_generated.go`
via toolgen), add the `release-compatibility.md` T0 scenario row, and add at
most the brief conditional playbook hint.

Verification expectations:

1. `%P` parsing yields correct parent counts (0, 1, 2+) for uncached scans,
   cached `parseCommitLogChunk`, the site chain (shared `logFormat()`), and
   the `followups.go` body scan continues to parse the widened layout.
2. v2 coexistence: `rationale-cache-v2.db` is byte-untouched, the new binary
   builds/selects `rationale-cache-v3.db` at `SchemaVersion = 1`, and no
   `ErrNewerSchema` path is reachable by filename isolation.
3. Cold-start behavior: `wsdashboard/rationale_warm.go` warm-up builds the
   v3 cache after boot, and queries still answer through the uncached
   fallback under the 20 s `scanTimeout` (`rationale.go:18`) while the cache
   is incomplete.
4. Full mode × override matrix: omitted `include_merges` defaults to
   excluded for `paths` alone, `paths + since`/`kinds`, and `paths + query`;
   defaults to included for `query`-only, `site`, `pickaxe`, and unscoped
   `Options{}`; explicit `true`/`false` overrides in every mode.
5. Within-thread ordering holds under `include_merges = true` (stable
   non-merge-before-merge partition per thread, cross-thread order
   unchanged), and page walks remain contiguous prefixes with monotonic
   `next_before` and zero skipped/duplicated records per
   `(4167)`/`(4169)`/`(5701)`.
6. The `Result.Omitted` merge note is emitted iff
   `include_merges == false && excluded_merges > 0`, stating the excluded
   merge count and the `include_merges: true` option; nothing extra is
   emitted when `excluded_merges == 0`.
7. `TestListedToolSchemasFitByteCap` passes on both `ws` and `wsflow`
   surfaces (≤ 1,450 B), `order`'s enum stays on the wire, and `ws/doc`
   retains the full prose for both `order` and `include_merges`.
8. Targeted Go tests pass for the touched packages (`wsrationale`,
   `wsrationalecache`, MCP tool schema size, `wsdashboard` warm-up) using
   the unified test wait criteria, including `TestTestwaitRatchet` and
   `TestWindowsTestStaticGuards`.
