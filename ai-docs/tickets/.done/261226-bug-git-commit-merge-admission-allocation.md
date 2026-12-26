---
title: "병합 커밋 승인 검사가 경로마다 전체 트리를 네 번 훑으며 문자열을 만드는 할당 낭비 제거"
related:
  261115-bug-ws-git-commit-cannot-conclude-merge: "introduced automatic merge admission and its file/directory check"
  261226-refactor-daemon-steady-ram-darwin-watcher-and-gogc: "daemon memory backlog; this ticket lowers GC work, not resident memory"
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 13b87fc6e9bca3c2
promoted: 2026-12-26
completed: 2026-12-26
---

# `git.commit` merge admission allocates two strings per tree entry for every staged path

## Background

A daemon heap profile taken on 2026-12-26 at 13:31:35Z, 90 minutes after start,
attributes 22.6 GiB in 338 million objects to one helper of `git.commit`. The daemon
had allocated about 950 GB in total by then. Paths are under
`agents-plugin-tool/internal/wsgit/`; line numbers are evidence at `4a6f449e4c`.

**Call path**

1. `git.commit` (`(*Client).Commit` at `git_commit.go#L148-L174`) finds a staged path
   outside the caller's `paths` grant via `validateCommitStatus` (`git_commit_staging.go#L112-L130`,
   called at `git_commit.go#L154`), and falls through to `admitMergeStaging` at `git_commit.go#L158`.
   This is the normal case when an agent concludes a merge and names only its own files.
2. `admitMergeStaging` (`commit_merge.go#L54-L137`) reads the base, HEAD and incoming trees
   and the index into four maps.
3. For every changed path outside the grant, the check at `commit_merge.go#L99` calls
   `commitFileDirectoryRelationship` (`commit_merge.go#L265-L274`, sole caller) with all four maps.

**Why there are so many objects**

- The helper loops over every entry of all four maps and builds `path+"/"` and
  `other+"/"` for each entry. Go allocates each result that does not fit its 32-byte
  stack buffer.
- This repository has 18,016 tracked files, and 17,950 of the paths are 31 characters or
  longer. One staged path therefore costs about 4 x 18,000 x 2 = 144,000 objects.
- The work is staged paths times tracked files. A merge that brings in hundreds of paths
  repeats the full scan for each one.

**Measured in isolation**

Benchmark on an Apple M3 Max with this repository's HEAD tree in all four maps, 3 x 60
iterations, load average above 40. Values are for one staged path:

| Version | Time | Allocated | Objects |
|---|---|---|---|
| Current code | 5.4-6.0 ms | 10.3 MiB | 143,000 |
| Same loops, comparison without building strings | 0.73 ms | 0 | 0 |
| Lookup in a prepared directory set | below 1 us, plus 3.4-4.1 ms once per commit | 0, plus 106 KiB once | 0, plus 22 once |

**Inferred**

- 338 million objects divided by 143,000 gives about 2,350 path checks in those 90
  minutes. At the measured speed that is about 13 seconds of CPU before GC cost. The GC
  cost was not measured.
- The objects die at once and are small, so they raise allocation rate and GC frequency,
  not the live heap.

**This is not a known cause of the daemon's memory steps.** The steps at 12:17, 12:21,
13:08 and 13:18 UTC were not traced to it.

## Decisions

- **(8510) [confirmed, technical, auto-confirmed]** Behavior stays the same: the same paths
  are admitted and refused, with the same error text and order.
  - Rejected: changing admission rules, error wording, or refusal order (would alter the
    `261115-bug-ws-git-commit-cannot-conclude-merge` safety boundary).
- **(8511) [confirmed, lead decision 2026-12-26]** Compare in place inside
  `commitFileDirectoryRelationship`: `len(a) > len(b) && a[len(b)] == '/' && a[:len(b)] == b`,
  in both directions. Removes every allocation and about 87% of per-path time with a small
  change in one function.
  - Rejected: preparing a parent-directory set once per commit and changing the helper
    signature (extra helper and signature churn not justified unless merges with thousands
    of staged paths become common).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Compatibility:** T0. No compat row. No stored data, wire format, or MCP tool argument
  changes.
- Do not weaken the admission rules in
  `261115-bug-ws-git-commit-cannot-conclude-merge`: a file that replaces a directory, or
  the reverse, must still be refused.

## Prior Decisions

- 261115-bug-ws-git-commit-cannot-conclude-merge (2026-11-15, Decisions): "Reject any unmatched bytes or mode, unresolved index stage, or unsupported rename/file-directory relationship." — bearing: constrains
- 778c4493 (2026-11-15, commit): "A pure incoming rename requires equality at both endpoints; file/directory replacements, composite content and unsupported relationships require the existing explicit paths grant" — bearing: constrains
- 4e92f3b9 (2026-11-22, commit): "only the per-path grant failures (equality, file/directory relationship) are collected into commitMergeGrantError; rename, dirty-tree and merge-state refusals stay single errors" — bearing: constrains
- 4bd888e9 (2026-12-13, commit): "Resolve index.lock using git rev-parse --git-path only after a matching failed staging or commit operation, avoiding extra processes or file touches on successful commits." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsgit/commit_merge.go and agents-plugin-tool/internal/wsgit/commit_merge_test.go |
| scope.surface | internal | unexported commitFileDirectoryRelationship helper; sole caller at commit_merge.go#L99 |
| scope.new_public_symbol | no | no exported symbols added or changed |
| scope.new_type_contract | no | function signature commitFileDirectoryRelationship(path string, trees ...map[string]commitTreeEntry) bool and merge admission contract unchanged |
| scope.test_surface | existing | agents-plugin-tool/internal/wsgit/commit_merge_test.go (9 TestCommitMerge* tests incl. TestCommitMergeRenameAndFileDirectoryBoundaries#L285-L333) |
| complexity.reuse_points | confirmed | commitFileDirectoryRelationship in commit_merge.go#L265-L274; no existing zero-alloc bidirectional prefix helper in internal/wsgit |
| complexity.side_effect_risk | low | pure read-only string-prefix predicate; mutates no maps, index, or merge state |
| risk.correctness | moderate | prefix-boundary edge cases (empty string, trailing/leading slash, shared prefix a/b vs a/bc, both parent/child directions) guard merge file/directory safety |
| risk.fit | low | in-place edit inside a single 10-line helper with zero signature or caller changes |
| risk.test | low | direct unit table test, testing.AllocsPerRun check, and existing TestCommitMerge* suite |
| risk.security_or_contract | moderate | must preserve exact refusal of file/directory replacements established by 261115-bug-ws-git-commit-cannot-conclude-merge |

## Phases

### Phase 1: Check file/directory relationships without building strings

1. Change `commitFileDirectoryRelationship` (`agents-plugin-tool/internal/wsgit/commit_merge.go#L265-L274`)
   to compare in place without string concatenation, as decided in `(8510)` and `(8511)`.
2. Leave the rest of `admitMergeStaging` as it is.

**Verification**

- A table test for the helper in `agents-plugin-tool/internal/wsgit/commit_merge_test.go`:
  a parent of a tracked file (`true`), a child of a tracked file (`true`), the same path
  (`false`), a sibling that shares a prefix (`a/b` and `a/bc`, `false`), an unrelated path
  without a slash (`false`), and an empty tree (`false`). Each case runs with the entry in
  each of the four maps.
- An allocation test with `testing.AllocsPerRun` on a synthetic tree of long paths: the
  number of allocations must not grow with the number of tree entries (zero allocations).
- The existing `TestCommitMerge*` tests pass, in particular
  `TestCommitMergeRenameAndFileDirectoryBoundaries` (`commit_merge_test.go#L285-L333`).

### Result (8d33ab211c) - 2026-12-26

- `commitFileDirectoryRelationship` compares in place in both directions. Signature, sole
  caller, refusal order and error text are unchanged.
- Added `TestCommitFileDirectoryRelationship` (boundary table, each case in all four trees)
  and `TestCommitFileDirectoryRelationshipDoesNotAllocate`.
- The table passed against the old helper before the change; the allocation test failed
  there with 8000 allocations on a 1000-entry tree and reports zero after.
- One staged path, this repository's HEAD tree (18,018 entries) in all four maps, Apple M3
  Max, temporary benchmark (not committed), 60 iterations on a loaded host:

  | Version | Allocated | Objects | Time |
  |---|---|---|---|
  | Before | 9,945,767 B | 143,865 | 4.6 ms |
  | After | 32 B | 1 | 0.68 ms |

  The one remaining object comes from the benchmark calling through a function value; the
  direct call in the allocation test reports zero.
- Verification: the new tests and all `TestCommitMerge*` pass; `go vet` and `gofmt` are
  clean; `internal/wsgit` passes non-race on `wsl-build`.
- Review: lite (`code-review-lite` and `code-review-performance`, medium) over
  `be2556640c..8d33ab211c`, both clean.
- This lowers allocation rate and GC work. It is not a fix for the daemon's memory steps.
