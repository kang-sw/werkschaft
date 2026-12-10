# Delegate Brief: Fix Review Sweep #126 Important Findings C1 & C2 (Evicted Topics)

## Outcome
Fix both Important findings (`C1` and `C2`) raised in Review Sweep #126 (regression from `945b33ff14`, `261208-feat-ws-dashboard-stream-single-parse-and-dom-memory-bounds`) on branch `impl/develop/fix-sweep126-c1-c2-evicted-topics`, with targeted unit/client/browser regression tests proving both bugs are fixed without breaking bounded DOM/memory invariants.

## Input Paths
- Review findings artifact: `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc/review-paths/d7c98b18-01-findings.md` (read the exact C1 and C2 sections first)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-stub.js` (around line 151)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-virtual.js` (around line 136)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conv-navigation.js` (around lines 180-208)
- Related tests: `agents-plugin-tool/internal/wsdashboard/testdata/board-stub.test.cjs`, `board-virtualize.test.cjs`, `dashboard-conv-actions.test.cjs`, and relevant `*_test.go` client/browser tests.

## Authorized Actions
1. **Fix C1 — palette search misses evicted topics (`dashboard-board-stub.js:151`):**
   - On a board with >128 evicted topic bodies (>64 if history fetch is off), command palette search currently loads only 1-2 batches of 64, silently dropping matches in remaining evicted topics because idle loading deliberately skips evicted topics and palette search never loops until all remaining evicted topics are fetched/indexed.
   - Ensure command palette search loops / drains all remaining unloaded or evicted topics (while keeping batches bounded, deduplicated, and preserving normal memory/eviction discipline outside search).
   - Add a regression test with >128 evicted topics (e.g., 140+ topics) proving palette search finds matches beyond the 2nd batch of 64, both with and without history fetch.
2. **Fix C2 — jumping to an entry in an evicted topic fails (`dashboard-board-virtual.js:136` / `dashboard-conv-navigation.js:180-208`):**
   - Clicking a conversation/frame reference to an entry inside an evicted topic while that topic body is still loading lands on the topic and immediately reports the element missing, never retrying once the topic body arrives.
   - Wait for / retry target entry resolution once the evicted topic's hydration completes (handling cancellation/superseding navigation cleanly so stale jumps don't hijack a later navigation).
   - Add a regression test proving that jumping to an entry in an evicted/loading topic succeeds once the topic body finishes loading (and does not falsely report missing while loading, while still handling genuinely nonexistent entries after load completes).
3. Commit on `impl/develop/fix-sweep126-c1-c2-evicted-topics` with `## AI Context`. Do NOT push or merge.

## Settled Constraints
- Read `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/performance.md`, and `ai-docs/manuals/testing.md` as applicable before editing.
- Preserve the DOM/memory bounds introduced in `945b33ff14` (do not disable topic eviction globally to work around C1/C2).
- Do NOT touch unrelated files or fix unrelated pre-existing tests (note `TestSessionPageFollowsTheLanguageChoice` is being fixed separately).
- Remember `ws/exec.locked` has NO `lane` parameter; use `ws/exec.shell`/`ws/exec.run` for fast narrow checks.

## Verification
- Targeted Node/CJS tests covering `board-stub.test.cjs`, `board-virtualize.test.cjs`, and navigation tests.
- Targeted Go tests in `./internal/wsdashboard` covering board stub/virtual/navigation (and `go vet ./internal/wsdashboard/...`).
- `git diff --check` and clean `git status` after commit.

## Return Boundary
Return `status: done`, exact commit SHA, root-cause & fix summary for C1 and C2, regression tests added, and verification results.
