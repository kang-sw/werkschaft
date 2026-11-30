---
title: "읽기 전용 ws/git.merge_plan MCP 도구 및 병렬 병합 절차 추가"
---

# Add read-only Git merge planning to parallel mode

## Background

Parallel mode orders work by strict dependencies and integrates finished branches one at a time. When earlier merges move the target, the lead inspects a Git merge preview and delegates interactions or conflicts for verification. With multiple completed branches, the lead must discover independent merges and conflicts incrementally. Build a read-only batch plan so the lead can land the clean wave in order and delegate independent conflicts concurrently. The target remains a single serial integration point.

The current flow is in `agents-plugin/rsrc/lead-workflow-manual/lead-workflow-manual.md:202–215`. That procedure already uses `git -c merge.directoryRenames=false merge-tree --write-tree` to match the directory-rename behavior of `mergeImplBranch` in `agents-plugin-tool/internal/mcp/git_merge.go:367–375`.

## Decisions

- **(1987)=a, superseded in scope by the owner's simplification. T0 transparent.** Ship the additive native `ws/git.merge_plan` tool and wire it into the existing workflow manual's parallel mode. The original option bundled a standalone batch handler. The revised scope assigns integration to the existing lead and conflict work to `lead-delegate`. There is no merge-handler playbook, tier role, skill shim, config, or i18n deliverable.

  **Version evidence.** The new daemon adds one sibling tool definition and dispatch case. Definitions are published through `agents-plugin-tool/internal/mcp/server_schemas.go:13` and filtered through `server_inventory.go:322–395`. Git dispatch selects each named case independently in `server_dispatch.go:372–375`, with the default unknown-tool error at line 507. Older binaries have no new case and continue to resolve existing calls. The workflow manual is a bundled text update in the existing `wsrsrc.LoadFS` path (`agents-plugin-tool/internal/wsrsrc/loader.go:120–126`), with the existing manifest shape (`manifest.go:17–30`). The tool and manual leave existing tool contracts intact and introduce no change to `/mcp` hello (`agents-plugin-tool/internal/wsdashboard/proxy.go:35,59–82`), version boundaries, or on-disk store shapes. The planner writes no shared ws data, so there is nothing for an old writer to lose or a new reader to recover. A new manual on an older same-minor runtime uses the existing serial preview and delegation when the tool is absent. An older manual on the new daemon still uses its existing calls. This meets the additive-tool case in `ai-docs/manuals/release-compatibility.md:53–84`.

- **(1988)=ok, with the lead owning the revised procedure.** Preserve the approved merge-planning request and response below. Use Git's real merge algorithm with directory-rename detection disabled. For two or more finished branches sharing a target, call the planner first, land the clean wave in order, and use `lead-delegate` for conflict resolution. Overlap hints trigger targeted semantic checks and tests. Serialization protects the target and related fixes, while `parallel_safe_with` identifies clusters that can be resolved concurrently.

  Request:

  ```text
  {
    session_key: string                 # required, any valid scope including read-only workers
    branches: string[]                  # required, 1–32 local source branch names
    target?: string                     # default current checked-out local branch
    check_overlaps?: bool               # default true
    format?: "text" | "json"             # default "text"
  }
  ```

  JSON response:

  ```text
  {
    target: string,
    target_oid: string,
    branches: [{
      branch: string,
      oid: string,
      merge_base: string,
      changed_files_count: integer,
      target_status: "clean" | "conflict" | "missing" | "already_merged" | "target_mismatch",
      target_conflicts: string[],
      target_overlaps: string[]
    }],
    pairwise_conflicts: [{a: string, b: string, conflict_files: string[]}],
    pairwise_overlaps: [{a: string, b: string, shared_files: string[]}],
    plan: {
      clean_wave: string[],
      conflict_clusters: [{
        cluster_id: string,
        branches: string[],
        conflict_files: string[],
        parallel_safe_with: string[],
        recommended_order: string[]
      }],
      skipped: [{branch: string, reason: string}]
    },
    diagnostics: {elapsed_ms: integer, merge_tree_calls: integer}
  }
  ```

  Default text summarizes the target, wave, conflicts, overlap hints and skips in fewer than 40 lines for about ten branches. Group or summarize long file lists in text. JSON keeps full paths and uses empty lists where there are no entries, including overlap lists when checks are disabled.

## Constraints

- Apply `ai-docs/manuals/shipped-surface-boundary.md`, `skill-authoring.md`, `wsflow-mirroring.md`, `ws-mcp.md`, `release-compatibility.md`, and `performance.md` under `ai-docs/manuals/`. Shipped instructions use namespace substitutions and work in projects bootstrapped with either distribution. Apply the rule checklist in `skill-authoring.md` to any new invariant and keep the new workflow directions in the existing parallel section. Use runtime discovery and executable tests as the tool contract.
- Planning uses committed Git data. Keep the index, worktree, refs, reflogs, repository object store, config and ws stores untouched. Git must read refs and objects, and `merge-tree --write-tree` can create objects even when paths conflict. Treat those objects as per-call scratch data in an isolated temporary object directory with read-only access to the actual repository objects. Clean up on completion, failure or cancellation. Keep other plan state in memory. Prevent incidental repository writes such as lazy fetches or externally configured merge-driver side effects. Fail with a useful diagnostic if the required safe Git behavior is unavailable.
- Preserve existing authorization, integration, release, strict-dependency and worktree-ownership rules. The planner reports structural compatibility for a snapshot. Semantic checks and the usual `git.merge` guards still apply before landings.

## Prior Art

- In `agents-plugin-tool/internal/mcp/`, use `server_schemas_workspace.go:245–256` (`git.merge_base`) for a read-only Git schema, `server_schemas.go:372–409` for shared required-key injection, `server_dispatch.go:372–375` for routing, `server_dispatch_git_worktree.go:117–129` for the handler shape, and `server_sessions.go:313–325` for key-bound root resolution. `server_schemas_workspace.go` and `server_schemas.go` are the registration files in this checkout.
- `server_inventory.go:37–39,428–443,529–553` separates the merge mutation's lead scope from delegate and leaf tools. `permission_gate.go:24–41,84–101` applies the independent read-only authority gate. Follow the existing read-only Git discovery and admission path across hosted workers, including `agents-plugin-tool/internal/wsagent/builtin.go:67–100` and the explicit Werk safe-name projection in `agents-plugin-tool/internal/werk/agent.go:142`. Keep the legacy profile diagnostic neutral for the new read in `agents-plugin-tool/internal/wsagent/permission.go:174–204` if that surface lists the tool. Preserve existing product-mode restrictions while allowing the planner for valid lead, delegate and leaf keys, including read-only authority.
- `git_merge.go:103–119` derives an implementation branch's merge root and uses the supplied target for other branches. `git_merge.go:287–295` detects containment. `git_merge.go:275–285,330–340` shows that expected OID arguments belong to the existing release-override acknowledgement and ordinary merge has its own tip rechecks. `git_merge.go:370–375` can leave an unexpected conflict in progress on the target.
- `agents-plugin-tool/internal/mcp/process_env.go:388` and `agents-plugin-tool/internal/wsgit/git.go:17–55` preserve the caller's Git executable and environment. The current `RunGit` uses combined output and discards raw output on error. Merge previews need access to structured stdout even for Git's conflict exit status. Keep any new command-output path narrow and preserve existing runner behavior for its callers.
- `agents-plugin/rsrc/lead-workflow-manual/lead-workflow-manual.md:160–199` covers merge ownership, worktree acquisition and release. `agents-plugin/rsrc/lead-delegate/lead-delegate.md:31–67` defines the bounded assignment and reporting route for delegated resolution.

## Phases

### Phase 1: Implement and verify the native Git merge planner

1. Add the planner under `agents-plugin-tool/internal/mcp/`, with a dedicated `git_merge_plan.go` alongside `git_merge.go`. Register `git.merge_plan` in the workspace schema, shared key schema and dispatch. Wire the handler through `resolveToolRoot`, checking the real read-only inventories and permission paths from Prior Art. Validate array item types, length, branch names, duplicates, and enum/boolean values before running pairwise work. Use only local branch refs for request names. Resolve the default target from the caller's checkout or return an actionable error if detached. An explicit target also works from detached HEAD. Resolve source and target refs to commit OIDs once, and use those OIDs throughout each plan.
2. For each branch, report a missing local ref, an implementation merge-root mismatch, or an already-contained tip before scheduling. For applicable branches, compute merge bases, source changed-file counts and target merge outcomes. Count the source changes relative to its merge base with the target. Base overlap hints on shared changed paths for each comparison using its own base. Filter out conflicted paths, so an overlap names a shared file Git merged automatically. Skip overlap-only work when `check_overlaps=false`. Treat unrelated histories, unsupported Git, and unexpected Git failures explicitly. Only a valid merge-tree conflict result produces a conflict status.
3. Probe each eligible pair with `git -c merge.directoryRenames=false merge-tree --write-tree` using machine-readable path output. Preserve the two kinds of evidence independently, including cases with conflicting paths and other paths Git merged automatically. Handle exit status and parse stdout and stderr separately, preserving NUL-delimited path names and any conflict paths that are present only in Git's structured conflict information. Reuse per-call snapshots and results. Count actual merge-tree invocations, including cumulative work, in `diagnostics.merge_tree_calls`. Report elapsed time in `elapsed_ms`.
4. Build the greedy maximal clean wave from target-clean candidates ordered by ascending `changed_files_count`, with a stable branch-name tie break. Require both pairwise compatibility with accepted members and a clean merge into the cumulative simulated target. The simulation must retain ancestry as well as tree content so subsequent merge-base calculations behave like sequential real merges. Keep simulated commits in the same scratch object store. At each position, include every candidate that passes the checks against the accepted prefix. Record the conflict evidence when the prefix rules out a candidate. A candidate excluded by pairwise or cumulative conflict belongs in the conflict plan, even when its standalone target status is `clean`.
5. Group unresolved work by conflict connections, including cumulative interactions. Include target-conflicting singletons, stable IDs, the union of relevant conflict paths and a deterministic smallest-conflict-first `recommended_order`. `parallel_safe_with` uses cluster IDs, is symmetric, and lists only clusters with independent repair work against the same target snapshot. Treat shared paths or incomplete evidence conservatively when advertising safe concurrency. A parallel launch set must be mutually safe across every pair. Each source is covered by the wave, one cluster, or a skip with a reason. Pairwise overlap alone does not block an otherwise clean integration.
6. Verify through MCP discovery and calls under both product namespaces, with lead, delegate, leaf and read-only worker paths. Assert arguments, defaults, error handling and key-root binding, including a second checkout. Use real temporary Git fixtures for isolated changes, simultaneous edits, auto-merged shared files, unusual names, renames and status-directory moves, missing or contained branches, mismatched implementation targets and target conflicts. Include transitive conflicts, independent clusters, a pairwise-clean case with a cumulative conflict, deterministic ordering, overlap suppression, invalid and over-limit requests, failed Git and detached HEAD. Compare supported simulations to serial real merges in disposable fixtures. Assert zero writes to the checkout, index, refs, reflogs and repository object store, including with dirty or staged files, and zero retained scratch state after errors. For a representative ten-branch case and the 32-branch cap, record preview calls, scratch/repository file operations and text line count. Keep probe work bounded by the branch cap with quadratic growth. Run the affected `mcp`, `wsgit`, `wsagent` and Werk tests.

### Phase 2: Use the planner in the existing parallel merge procedure

1. Update `agents-plugin/rsrc/lead-workflow-manual/lead-workflow-manual.md`, `### Git` → `#### Parallel mode`. When at least two finished, dependency-eligible branches share an integration target, the lead calls `{{.McpNamespace}}/git.merge_plan` with `format: "json"` before integrating them. Single-branch work keeps its existing path. If an older runtime lacks the new tool, use the existing serial preview and delegation procedure. Surface planner errors for diagnosis. Preserve the snapshot's target and source OIDs and replan affected remaining work when either moves outside the lead's expected sequence or a conflict fix updates a branch.
2. Merge `plan.clean_wave` in order via `{{.McpNamespace}}/git.merge`, identifying the planned target and observing existing merge and release guards. Mark `target_overlaps` and applicable `pairwise_overlaps` for targeted semantic or test verification. If a merge leaves the target conflicted or blocks on checkout ownership, resolve the current state through the existing flow before attempting another target write.
3. Fan out `{{.SkillNamespace}}:lead-delegate` resolution assignments over mutually `parallel_safe_with` clusters. Give each delegate its cluster branches, target snapshot, conflict files and affected verification. Use existing pooled `full` worktree and key-binding guidance for branch-side fixes. Process branches serially inside each cluster in `recommended_order`. Delegates rerun affected tests, report the resulting branch tips, and release their worktrees before integration. Replan the repaired candidates against the current target and land them through `git.merge` serially. The lead reports landed commits, resolved conflicts and tests, skipped branches, and unresolved semantic decisions with their evidence.
4. Regenerate the canonical resource manifest, then regenerate the wsflow mirror. Run from `agents-plugin-tool/` in this order:

   ```sh
   WSRSRC_REGEN=1 go test ./internal/wsrsrc/... -count=1 -run TestGenerateRealManifest
   WS_REGEN_WSFLOW_RSRC=1 go test ./internal/wsrsrc -count=1 -run TestRegenerateWsflowRsrcMirror
   ```

   Verify the mirrored workflow manual and manifest, run the wsflow package tests and the affected `wsrsrc` and MCP render tests. Check rendered ws and wsflow output for the correct namespaces, the existing `lead-delegate` handoff, clean-wave order, mutual concurrency rule and older-runtime fallback. Exercise the procedure on a fixture with a clean wave, an overlap hint, independent conflict clusters, and a target moved by an earlier merge. Confirm parallel resolution and serial landings.
