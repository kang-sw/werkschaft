# Plan: Add `code-review-performance` Playbook, Shared Explore-Boundary Rule, and 2-Tier Parallel Wiring

## Context & Settled Owner Decisions
- **`(2919)=a`:** 2-tier parallel performance review policy:
  - **`lite` review (`review_phase: lite` / single-branch code review):** run `code-review-lite` (`medium`) + `code-review-performance:medium` in **parallel** on code diffs (skip `code-review-performance` when the diff touches only docs, tickets, localization tables, or static notes with no runtime code/assets).
  - **`full` / merge-sweep review (`review-handler` / `lead-review`):** expand from 3-lens (`correctness`, `fit`, `test`) to **4-lens parallel** (`code-review-correctness`, `code-review-fit`, `code-review-test`, `code-review-performance` at `large`).
- **`(2922)=ok`:** Owner explicitly approved verbatim slim v3 prose for `code-review-performance.md` and the 2-line shared `explore` boundary in `code-reviewer.md`.
- **`(2929)=a`:** Implement directly via single delegate in pooled `full` worktree `atlantic-refurbish-envoy` (`impl/develop/feat-code-review-performance-playbook`).

## Required Manuals (Read BEFORE Editing)
Per `AGENTS.md` `### Implementation Conventions`, read these manuals first:
- `ai-docs/manuals/shipped-surface-boundary.md` (CRITICAL: shipped playbooks must be strictly downstream-first; ZERO references to devenv-only paths, ticket IDs, `w5090`, `AhnLab`, or internal conventions)
- `ai-docs/manuals/skill-authoring.md`
- `ai-docs/manuals/wsflow-mirroring.md`
- `ai-docs/manuals/testing.md`

## Deliverables

### 1. Shared Reviewer Base (`agents-plugin-wsflow/rsrc/code-reviewer/code-reviewer.md`)
Add this concise 2-line tool-capability & no-judgment-delegation boundary in the appropriate section (e.g., `## Constraints` or `## Process` / off-diff verification area, avoiding duplication with any existing delegation bullet):
```markdown
- Read-only `explore:small` / `explore:medium` subagents are available for
  scoped fact-finding and causal tracing (callers, lifecycle/teardown sites,
  symbol inventory). Never delegate review judgment or dismissal to `explore`;
  read the relevant code directly before concluding.
```

### 2. New Playbook (`agents-plugin-wsflow/rsrc/code-review-performance/code-review-performance.md`)
Create using the owner-approved verbatim slim v3 prose (check sibling frontmatter fields in `code-review-correctness.md`, `code-review-fit.md`, `code-review-test.md` so all schema keys match exactly):
```markdown
---
description: Review runtime performance, idle CPU/GPU cost, memory bounds, I/O storms, and scaling regressions.
kind: render
delegates: true
role: reviewer
tier: large
tier-role: code-review-performance
tier-parent: review:*
includes:
  - code-reviewer
variables:
  - RoleModel
---
# Code Review — Performance Partition

You are a code reviewer assigned the **Performance** partition. The general
reviewer role, severity model, process, and output format are appended below;
restrict your findings to this partition's scope.

## Partition scope

Review whether the change introduces or worsens runtime performance, resource
consumption, idle burn, or scaling regressions. Check the root context's
declared conventions for any path-matched performance manuals governing the
changed files.

Restrict findings to this partition's scope. Do not report issues that belong
to the Fit, Correctness, or Test partitions.

## Checklist

1. **Idle burn & render/compositor cost** — continuous animations on
   non-compositable properties (`stroke-dashoffset`, `background-position`,
   `background-size`, `mask-position`, layout/filter properties), broken paint
   containment (`contain: paint`) or `overflow: visible` spilling repaints into
   shared or `backdrop-filter` layers, unquantized phase offsets defeating
   throttled cadences, animations left running while hidden/offscreen/paused,
   and unthrottled `requestAnimationFrame`/canvas/WebGL loops.
2. **Timers, polling & observers** — periodic timers scanning the full document
   or sweeping `O(N)`, unscoped `MutationObserver` (`subtree`/`childList`/
   `attributes`) on large roots, zero-hysteresis `IntersectionObserver`
   mount/unmount thrash, or missing visibility/idle gating and teardown.
3. **Layout thrashing & DOM/render churn** — DOM writes interleaved with
   synchronous layout reads (`getBoundingClientRect`, `offset*`, `scroll*`,
   `getComputedStyle`), wildcard descendant selectors (`*`, `*::before`,
   `*::after`) under frequently toggled attributes, or repeated full-subtree
   re-parse/`innerHTML`/text sweeps on high-frequency updates.
4. **Algorithmic scaling & memory bounds** — `O(N²)` loops, N+1 RPC/queries,
   unbounded caches, arrays, DOM lists, attribute payload duplication, or
   unreleased listeners, timers, handles, and offscreen buffers.
5. **I/O, filesystem & concurrency hot paths** — synchronous disk/network I/O
   on interactive paths, per-event or periodic file touches and full-file
   rewrites where delta appends or memory-first state belong, unbounded
   directory scans, `fsync`/stat storms, and mutexes held across I/O.

## Out of scope

Conventions, naming, reuse, patterns -> Fit partition.
Functional/logic bugs, error handling, or security without performance impact -> Correctness partition.
Assertion validity, test coverage, mock integrity -> Test partition.
Speculative micro-optimizations on cold or one-shot paths without measurable
runtime impact -> omit.
```

### 3. Update Sibling Partition `Out of scope` & Review Wiring (`review-handler`, `lead-review`, `lead-run`, `lead-delegate`, `code-review-lite`, etc.)
- Search `agents-plugin-wsflow/rsrc/` and `agents-plugin-tool/` for references to `code-review-correctness`, `code-review-fit`, `code-review-test`, `code-review-lite`, `review-handler`, and `review_phase`.
- Update `review-handler.md` (and any lead playbooks that invoke `code-review-lite` or full review partitions) to reflect `(2919)=a`:
  - Full / deep / sweep review: 4 partitions in parallel (`code-review-correctness`, `code-review-fit`, `code-review-test`, `code-review-performance` at their default `large` tier).
  - Lite review on runtime code diffs: `code-review-lite` + `code-review-performance:medium` in parallel (skip `code-review-performance` on docs/tickets/localization-only diffs).
- Check sibling `code-review-correctness.md`, `code-review-fit.md`, `code-review-test.md` `## Out of scope` lines: keep clean (optionally add `Runtime performance, idle burn, or scaling regressions -> Performance partition.` if appropriate and consistent with audit rules).

### 4. Regenerate / Sync Manifests, Embedded Assets, and Go Registry/Audit/Tier Tests
- Regenerate/update `agents-plugin-wsflow/rsrc/manifest.json` and any mirrored/embedded rsrc copies per `ai-docs/manuals/wsflow-mirroring.md`.
- Update Go tests & registries referencing packaged review playbooks / tier groups:
  - `agents-plugin-tool/internal/mcp/tier_groups_packaged_test.go` (`packagedTierGroupMapping["review"]` + routed count)
  - `agents-plugin-tool/internal/mcp/playbook_audit_rules_test.go` (`auditReviewers`)
  - Any `wspackage` / `wsdoc` / `mcp` / `wsconfig` / golden tests covering packaged playbooks, `tier-role` routing, or `review-handler` wording.
- Check if `dashboard-settings-catalog.json` or `config_tuning_catalog.go` or `wsi18n` lists per-playbook tier overrides — update if needed so `config_transfer_audit_test.go` and `wsi18n` stay green!

## Verification
- NEVER run `go test` locally on Windows (AhnLab V3 policy). Run targeted `go test` on `w5090` via:
  `bash D:/sys_lock.sh remote w5090 parallel-run <who> 15 --sync 'D:\Workspace\Repos\.ws-worktrees\devenv\atlantic-refurbish-envoy' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && go test -v ./internal/wspackage/... ./internal/wsdoc/... ./internal/wsagent/... ./internal/mcp -run "TestPlaybook|TestTier|TestPackaged|TestReview|TestConfig|TestMirror|TestHarness"'`
- Run `go vet ./...` on `w5090` (and verify `wsi18n` tests if any i18n keys touched).
- Commit via `ws/git.commit` on `impl/develop/feat-code-review-performance-playbook` (NO `Co-Authored-By` trailer; no push/merge). Keep worktree clean and retained for `code-review-lite`.
