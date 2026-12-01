---
title: "읽기 전용 ws/git.merge_plan MCP 도구 및 병렬 병합 절차 추가"
related:
  261130-refactor-drop-ws-plugin-unify-wsflow: "no landing order; its Phase 2 changes where the workflow manual lives and how resources regenerate (see (1991))"
  261116-feat-orchestration-profile-foundation: "no landing order; its Phase 2 splits lead-workflow-manual.md into includes (see (1994))"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: d097a468a17bb7f4
sage-review-completeness-reviewed: d097a468a17bb7f4
completed: 2026-12-01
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

- **(1989) Conflict clusters describe repair work against the post-wave target.** The lead lands the whole `clean_wave` before fanning out, so every cluster is repaired against the target as the full wave advances it. After the wave is built, the planner merges each remaining candidate into the final simulated post-wave target (the original target when the wave is empty) and adds those conflict paths to its cluster's `conflict_files`. A candidate excluded only by a cumulative conflict is a cluster member with that post-wave evidence. It joins another cluster only through a pairwise conflict or shared post-wave conflict path with that cluster's members. `branches[].target_conflicts` and `target_status` keep describing the original target snapshot. Delegates receive the real target tip after the wave lands. Simulated commit OIDs differ from real merge commits and are not exposed. The approved response schema is unchanged. Rejected: repairing clusters against the original target snapshot. Each repaired branch would have to be resolved a second time once the wave lands, and cumulative-only exclusions would have no reproducible conflict to repair.

  A remaining candidate can merge cleanly into the post-wave target even though it was ruled out at its position, because merges are not monotone. If such a candidate also has no pairwise conflict with any wave member, it joins the wave. Repeat these passes in the stable wave order until a pass admits nothing, recomputing post-wave probes after each admission. Probe work stays quadratic. If such a candidate does have a pairwise conflict with a wave member, it stays a singleton cluster whose `conflict_files` are those pairwise paths. The Phase 2 replan after the wave lands either confirms that conflict against the real target or lands the branch without repair. No cluster has empty `conflict_files`. Rejected: putting such candidates under `skipped`, which would hide branches that can land, and dropping the pairwise check for them, which would contradict the greedy wave rule.
- **(1990) External commands make the call fail before any probe runs under them.** The Constraints forbid merge-driver side effects and require a diagnostic when safe Git behavior is unavailable.
  - **Attribute source.** The real `git.merge` runs in the target's checkout, so a clean target checkout's attributes are the target tree's. The planner uses committed data, so every probe passes an explicit attribute source. Target and pairwise probes use the target snapshot OID. Cumulative and post-wave probes use the simulated target commit they merge into. Git also reads `$GIT_DIR/info/attributes` and `core.attributesFile` during real merges, so the planner includes them too. The caller's checkout and worktree `.gitattributes` never decide the result. If the Git in use cannot take an explicit attribute source (`--attr-source` or `attr.tree`), the call fails with a diagnostic.
  - **Merge drivers.** For every changed path of the eligible sources and every attribute source a probe uses, resolve the effective merge driver the way `ll-merge` does. That is the `merge` attribute value, or `merge.default` when the attribute is unspecified. Fail the call when that name has a configured `merge.<name>.driver`, including a configured override of a built-in name such as `text` or `union`. Only a truly built-in resolution proceeds. Unset (`-merge`) resolves to built-in binary.
  - **Renormalization.** When `merge.renormalize` is true, the merge runs content through configured filter drivers. Fail the call if any changed path resolves a `filter` attribute whose `filter.<name>.clean` or `filter.<name>.process` is configured.
  - **Timing.** Checks against the target snapshot and configuration run before the first merge-tree probe. Each simulated target commit is checked before the first probe that uses it as an attribute source. A wave member that commits attributes naming an external driver therefore fails the call before any probe runs under them.
  - **Diagnostic.** It names the setting or driver and the affected paths, grouping them when the list is long.

  Rejected: probing with the driver disabled or overridden, because the preview could disagree with the real `git.merge`. Also rejected: running the driver, because it executes arbitrary commands with side effects inside a read-only call.
- **(1991) No landing order with 261130-refactor-drop-ws-plugin-unify-wsflow.** Neither ticket blocks the other. Phase 2 edits the canonical workflow-manual source that exists at implementation time. Before that ticket's Phase 2 lands, the source is `agents-plugin/rsrc/` and the wsflow mirror is regenerated as written. After it lands, the source is the retained `agents-plugin-wsflow/rsrc/` and only the single-tree manifest generation and drift checks it leaves in place are run. The mirror step does not apply in that case. Rejected: declaring a prerequisite in either direction, which would serialize two unrelated changes for a path difference the implementer resolves on contact.
- **(1992) Batches above the 32-branch cap are planned in sequence.** The approved request cap stays at 32. When more than 32 dependency-eligible branches share a target, the lead plans up to 32 in dependency order, with stable branch-name order as the tie break. It completes that batch and then plans the next batch against the moved target. Later batches see the earlier landings in their target, so interactions across batches surface as target conflicts there. Rejected: raising the cap, which would change the approved schema; planning independent batches against the same snapshot, which would miss interactions across batches.
- **(1993) Delegated clusters come from a replan against the real post-wave target.** After the clean wave lands, the lead calls the planner again on the remaining branches against the current target. Branches in that replan's clean wave land without delegation. The lead repeats this replan and landing until a replan returns an empty `clean_wave`. That final plan's `target_oid` is the real current tip and its clusters reproduce against it. The lead delegates those clusters. A delegate's assignment is its cluster's branches, the target branch name, that plan's `target_oid`, conflict files and affected verification. The request takes only a branch name as target, so the completion check calls the planner with the target branch on the repaired cluster branches. The check passes when the response's `target_oid` equals the assigned OID, every repaired branch is in `clean_wave`, and the affected tests pass. If `target_oid` differs because the target moved, the delegate does not claim completion. It reports its branch tips and the observed OID, and the lead replans those branches against the current target. Rejected: delegating the first plan's clusters directly, or a replan's clusters while its clean wave is still landing. That evidence comes from simulated merges against a tip that later landings replace, so delegates could repair against a stale target and a conflict would come back after the landing.
- **(1994) No landing order with 261116-feat-orchestration-profile-foundation.** Its Phase 2 splits `lead-workflow-manual.md` into includes and compares `direct` output byte for byte with a capture taken before the split. Whichever ticket lands second makes the adjustment. If the split lands first, this ticket edits `#### Parallel mode` inside the core include it created. If this ticket lands first, the split ticket retakes its pre-split capture.

## Constraints

- Apply `ai-docs/manuals/shipped-surface-boundary.md`, `skill-authoring.md`, `wsflow-mirroring.md`, `ws-mcp.md`, `release-compatibility.md`, and `performance.md` under `ai-docs/manuals/`. Shipped instructions use namespace substitutions and work in projects bootstrapped with either distribution. Apply the rule checklist in `skill-authoring.md` to any new invariant and keep the new workflow directions in the existing parallel section. Use runtime discovery and executable tests as the tool contract.
- Planning uses committed Git data. Keep the index, worktree, refs, reflogs, repository object store, config and ws stores untouched. Git must read refs and objects, and `merge-tree --write-tree` can create objects even when paths conflict. Treat those objects as per-call scratch data in an isolated temporary object directory with read-only access to the actual repository objects. Clean up on completion, failure or cancellation. Keep other plan state in memory. Prevent incidental repository writes such as lazy fetches or externally configured merge-driver side effects. Fail with a useful diagnostic if the required safe Git behavior is unavailable.
- Preserve existing authorization, integration, release, strict-dependency and worktree-ownership rules. The planner reports structural compatibility for a snapshot. Semantic checks and the usual `git.merge` guards still apply before landings.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin/, agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin/rsrc/, agents-plugin/skills/, agents-plugin-wsflow/rsrc/, agents-plugin-wsflow/skills/, agents-plugin-tool/internal/wsdoc/conventions/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin/rsrc/, agents-plugin/skills/, agents-plugin/hooks/, agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)

## Prior Art

- In `agents-plugin-tool/internal/mcp/`, use `server_schemas_workspace.go:245–256` (`git.merge_base`) for a read-only Git schema, `server_schemas.go:372–409` for shared required-key injection, `server_dispatch.go:372–375` for routing, `server_dispatch_git_worktree.go:117–129` for the handler shape, and `server_sessions.go:313–325` for key-bound root resolution. `server_schemas_workspace.go` and `server_schemas.go` are the registration files in this checkout.
- `server_inventory.go:37–39,428–443,529–553` separates the merge mutation's lead scope from delegate and leaf tools. `permission_gate.go:24–41,84–101` applies the independent read-only authority gate. Follow the existing read-only Git discovery and admission path across hosted workers, including `agents-plugin-tool/internal/wsagent/builtin.go:67–100`. Werk uses `parallelMCP` to classify discovered tools for concurrent execution (`agents-plugin-tool/internal/werk/agent.go#L136-L146`, `agents-plugin-tool/internal/werk/agent.go#L1022-L1058`). Keep the legacy profile diagnostic neutral for the new read in `agents-plugin-tool/internal/wsagent/permission.go:174–204` if that surface lists the tool. Preserve existing product-mode restrictions while allowing the planner for valid lead, delegate and leaf keys, including read-only authority.
- `git_merge.go:103–119` derives an implementation branch's merge root and uses the supplied target for other branches. `git_merge.go:287–295` detects containment. `git_merge.go:275–285,330–340` shows that expected OID arguments belong to the existing release-override acknowledgement and ordinary merge has its own tip rechecks. `git_merge.go:370–375` can leave an unexpected conflict in progress on the target.
- `agents-plugin-tool/internal/mcp/process_env.go:388` and `agents-plugin-tool/internal/wsgit/git.go:17–55` preserve the caller's Git executable and environment. The current `RunGit` uses combined output and discards raw output on error. Merge previews need access to structured stdout even for Git's conflict exit status. Keep any new command-output path narrow and preserve existing runner behavior for its callers.
- `agents-plugin/rsrc/lead-workflow-manual/lead-workflow-manual.md:160–199` covers merge ownership, worktree acquisition and release. `agents-plugin/rsrc/lead-delegate/lead-delegate.md:31–67` defines the bounded assignment and reporting route for delegated resolution.

## Prior Decisions

- 261127-refactor-split-oversized-multi-responsibility-files (2026-11-29, commit e2e214443): "Split server_schemas.go and server_dispatch.go into four files each (< 40,960 bytes per file) with zero behavioral, tools/list order, or wire-format changes." — bearing: constrains
- 261110-bug-ws-git-merge-ticket-dir-rename-false-conflict (2026-11-10, Decisions): "The manual's preview command passes the same option `ws/git.merge` uses: `git -c merge.directoryRenames=false merge-tree --write-tree <target> <branch>`" — bearing: supports
- bcc267066 (2026-11-08, commit): "Rejected `-X no-renames`: it also disables file rename detection, which real merges rely on." — bearing: constrains
- 261030-feat-workflow-manual-worktree-work-mode (2026-10-30, Decisions): "Before merging a branch onto a target that earlier merges moved, the lead reads what the branch adds on top of them, names any interaction, and delegates its resolution" — bearing: constrains (preserved by Phase 2 step 2; overlap hints add checks without replacing the review)
- 740738947 (2026-10-07, commit): "Release-before-merge fixes git.merge's impl-branch delete failing while the pooled worktree still has that branch checked out, observed in this session's 261007 parallel run." — bearing: constrains
- 48d033c12 (2026-09-12, commit): "Extend the existing exact-ref merge safety pipeline in place; non-impl sources require an explicit target while impl sources retain encoded-root assertions and derivation." — bearing: supports
- c7c1de4d6 (2026-09-12, commit): "Keep main/master default-deny regardless of inferred topology; only explicit release-target acknowledgement with both inspected OIDs permits retry." — bearing: constrains
- 260911-feat-ws-git-merge-lead-owned-merge-authority (2026-09-11, Decisions): "Merge becomes a lead-only tool call, not worker prose." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names the new `git_merge_plan.go`, the workspace schema and dispatch. Phase 2 updates the workflow manual and regenerates the mirrors. |
| scope.surface | cross-module | Public MCP discovery and dispatch, hosted worker and Werk projections, and shared workflow resources. |
| scope.new_public_symbol | yes | `git.merge_plan` in both product namespaces. |
| scope.new_type_contract | yes | Decisions define request defaults, branch statuses, conflict clusters and structured diagnostics. |
| scope.test_surface | existing | Phase 1 names affected suites, with precedents in `agents-plugin-tool/internal/mcp/server_stdio_git_test.go`, `agents-plugin-tool/internal/wsagent/child_safe_mcp_tools_test.go` and `agents-plugin-tool/internal/werk/agent_test.go`. Phase 2 uses existing MCP render, wsrsrc and wsflow suites. |
| complexity.reuse_points | confirmed | `git.merge_base` uses `resolveToolRoot` with shared schema injection. The manual already routes conflict work to `lead-delegate`. |
| complexity.side_effect_risk | high | `merge-tree --write-tree` creates Git objects and the planner must isolate them from the caller repository and discard them after cancellation or error. |
| risk.correctness | high | Pairwise outcomes and cumulative ancestry must both match real serial Git merges, including path conflicts absent from the staged-file list. |
| risk.fit | moderate | A public tool must fit both product inventories and preserve existing lead-owned merge and worktree rules. |
| risk.test | high | Real Git fixtures must cover cumulative conflicts, unusual paths, role and checkout binding, scratch isolation and bounded probe counts. |
| risk.security_or_contract | high | Read-only worker admission requires key-bound repository resolution and isolation from Git config, external drivers and lazy fetches. |

## Phases

### Phase 1: Implement and verify the native Git merge planner

1. Add the planner under `agents-plugin-tool/internal/mcp/`, with a dedicated `git_merge_plan.go` alongside `git_merge.go`. Register `git.merge_plan` in the workspace schema, shared key schema and dispatch. Wire the handler through `resolveToolRoot`, checking the real read-only inventories and permission paths from Prior Art. Validate array item types, length, branch names, duplicates, and enum/boolean values before running pairwise work. Use only local branch refs for request names. Resolve the default target from the caller's checkout or return an actionable error if detached. An explicit target also works from detached HEAD. Resolve source and target refs to commit OIDs once, and use those OIDs throughout each plan.
2. For each branch, report a missing local ref, an implementation merge-root mismatch, or an already-contained tip before scheduling. For applicable branches, compute merge bases, source changed-file counts and target merge outcomes. Count the source changes relative to its merge base with the target. Base overlap hints on shared changed paths for each comparison using its own base. Filter out conflicted paths, so an overlap names a shared file Git merged automatically. Skip overlap-only work when `check_overlaps=false`. Treat unrelated histories, unsupported Git, and unexpected Git failures explicitly. Only a valid merge-tree conflict result produces a conflict status. Apply the external-command refusals in (1990) on its timing: snapshot checks before the first merge-tree probe, and each simulated attribute source before its first use.
3. Probe each eligible pair with `git -c merge.directoryRenames=false merge-tree --write-tree` using machine-readable path output. Preserve the two kinds of evidence independently, including cases with conflicting paths and other paths Git merged automatically. Handle exit status and parse stdout and stderr separately, preserving NUL-delimited path names and any conflict paths that are present only in Git's structured conflict information. Pass every probe the explicit attribute source that (1990) assigns it. Reuse per-call snapshots and results. Count actual merge-tree invocations, including cumulative work, in `diagnostics.merge_tree_calls`. Report elapsed time in `elapsed_ms`.
4. Build the greedy maximal clean wave from target-clean candidates ordered by ascending `changed_files_count`, with a stable branch-name tie break. Require both pairwise compatibility with accepted members and a clean merge into the cumulative simulated target. The simulation must retain ancestry as well as tree content so subsequent merge-base calculations behave like sequential real merges. Keep simulated commits in the same scratch object store. At each position, include every candidate that passes the checks against the accepted prefix. Record the conflict evidence when the prefix rules out a candidate. A candidate excluded by pairwise or cumulative conflict belongs in the conflict plan, even when its standalone target status is `clean`.
5. Merge each remaining candidate into the final simulated post-wave target and keep that conflict evidence per (1989). Repeat the wave-admission passes until no further candidate joins, as (1989) specifies. Group unresolved work by conflict connections, including cumulative interactions. Include target-conflicting singletons, stable IDs, the union of relevant conflict paths and a deterministic smallest-conflict-first `recommended_order`. `parallel_safe_with` uses cluster IDs, is symmetric, and lists only clusters with independent repair work against the same target snapshot. Treat shared paths or incomplete evidence conservatively when advertising safe concurrency. A parallel launch set must be mutually safe across every pair. Each source is covered by the wave, one cluster, or a skip with a reason. Pairwise overlap alone does not block an otherwise clean integration.
6. Verify through MCP discovery and calls under both product namespaces, with lead, delegate, leaf and read-only worker paths. Assert arguments, defaults, error handling and key-root binding, including a second checkout. Use real temporary Git fixtures for isolated changes, simultaneous edits, auto-merged shared files, unusual names, renames and status-directory moves, missing or contained branches, mismatched implementation targets and target conflicts. Include transitive conflicts, independent clusters, and a pairwise-clean case with a cumulative conflict whose cluster evidence reproduces against a real post-wave target. Cover a candidate ruled out at its position that joins the wave in a later pass. Cover a pairwise-excluded candidate that is clean after the wave, as a singleton cluster with non-empty `conflict_files`. Cover these (1990) refusals, each against a built-in driver that proceeds:
   - an external driver named by the `merge` attribute;
   - one reached through `merge.default`;
   - a configured override of a built-in driver name;
   - `merge.renormalize` with a configured clean filter;
   - a missing attribute-source capability;
   - a wave member whose committed `.gitattributes` introduces an external driver, refused before any probe that uses that simulated attribute source.
   Include a fixture where the caller checkout's `.gitattributes` names an external driver but the target tree does not, and the reverse. Only the target-side view decides the result. Also cover deterministic ordering, overlap suppression, invalid and over-limit requests, failed Git and detached HEAD. Compare supported simulations to serial real merges in disposable fixtures. Assert zero writes to the checkout, index, refs, reflogs and repository object store, including with dirty or staged files, and zero retained scratch state after errors. For a representative ten-branch case and the 32-branch cap, record preview calls, measured elapsed time, scratch/repository file operations and text line count. Set an elapsed-time budget only if `performance.md` requires one. Keep probe work bounded by the branch cap with quadratic growth. Run the affected `mcp`, `wsgit`, `wsagent` and Werk tests.

### Result (b90552f8f) - 2026-12-01

- Added the T0 read-only planner to both MCP inventories, runtime manifests, hosted worker projections, and Werk. JSON reports pinned branch OIDs, clean waves, conflict clusters, overlap hints, skips, and probe counts.
- Fixed the independent lite review findings in `c50c9316a`. Git can refresh objects in writable alternates, so the planner imports pinned histories into a temporary Git object pack. The call also pins configuration and attribute inputs in that Git directory, uses an isolated index, disables fsmonitor, and refuses potentially external commands at synthesized conflict paths. Cluster independence uses post-wave merge-base diffs.
- The macOS ARM64 planner and render fixtures passed under `go test -short -race`, as did the MCP schema and agent definition byte caps, the hosted child tool tests, and the wsgit, Werk, and wsrsrc package race tests. Native and Windows-targeted `go vet ./...` passed.
- The ten- and 32-branch fixtures took 3,954 ms and 25,826 ms under the race run, using 64 and 559 merge-tree calls and two text lines each. File snapshots found zero changed repository files in each case. An instrumented run counted 80 and 597 scratch files, respectively, created and removed per call. This counts file mutations at the path level. The macOS syscall tracer requires root, so per-syscall read and write counts were unavailable.

### Phase 2: Use the planner in the existing parallel merge procedure

1. Update `agents-plugin/rsrc/lead-workflow-manual/lead-workflow-manual.md`, `### Worktree-based work mode` → `#### Parallel mode` (`agents-plugin/rsrc/lead-workflow-manual/lead-workflow-manual.md#L189-L215`). When at least two finished, dependency-eligible branches share an integration target, the lead calls `{{.McpNamespace}}/git.merge_plan` with `format: "json"` before integrating them. More than 32 branches are planned in sequential batches per (1992). Single-branch work keeps its existing path. If 261116-feat-orchestration-profile-foundation has split the manual first, edit `#### Parallel mode` in its core include per (1994). If an older runtime lacks the new tool, use the existing serial preview and delegation procedure. Surface planner errors for diagnosis. Preserve the snapshot's target and source OIDs and replan affected remaining work when either moves outside the lead's expected sequence or a conflict fix updates a branch.
2. Merge `plan.clean_wave` in order via `{{.McpNamespace}}/git.merge`, identifying the planned target and observing existing merge and release guards. Keep the existing interaction review from 261030-feat-workflow-manual-worktree-work-mode. Before each landing on a target that earlier merges moved, read what the branch adds on top of them, name any interaction, and delegate its resolution. `target_overlaps` and applicable `pairwise_overlaps` add targeted semantic or test verification. They do not replace that review. If a merge leaves the target conflicted or blocks on checkout ownership, resolve the current state through the existing flow before attempting another target write.
3. After the clean wave has landed, replan the remaining branches against the current target per (1993). Land each replan's clean wave as in step 2, and repeat until a replan's `clean_wave` is empty. Then fan out `{{.SkillNamespace}}:lead-delegate` resolution assignments over that plan's mutually `parallel_safe_with` clusters. Give each delegate its cluster branches, the target branch name, that plan's `target_oid`, conflict files and affected verification. Use existing pooled `full` worktree and key-binding guidance for branch-side fixes. Process branches serially inside each cluster in `recommended_order`. A delegate is done when a planner call on its repaired branches reports `target_oid` equal to the assigned OID, puts all of them in `clean_wave`, and the affected tests pass. A different `target_oid` goes back to the lead for replanning per (1993). Delegates report the resulting branch tips and release their worktrees before integration. Replan the repaired candidates against the current target and land them through `git.merge` serially. The lead reports landed commits, resolved conflicts and tests, skipped branches, and unresolved semantic decisions with their evidence.
4. Regenerate the canonical resource manifest, then regenerate the wsflow mirror. If 261130-refactor-drop-ws-plugin-unify-wsflow Phase 2 has already landed, edit the retained tree and run the single-tree generation instead, per (1991). Otherwise, run from `agents-plugin-tool/` in this order:

   ```sh
   WSRSRC_REGEN=1 go test ./internal/wsrsrc/... -count=1 -run TestGenerateRealManifest
   WS_REGEN_WSFLOW_RSRC=1 go test ./internal/wsrsrc -count=1 -run TestRegenerateWsflowRsrcMirror
   ```

   Verify the mirrored workflow manual and manifest, run the wsflow package tests and the affected `wsrsrc` and MCP render tests. Check rendered ws and wsflow output for the correct namespaces, the existing `lead-delegate` handoff, clean-wave order, mutual concurrency rule and older-runtime fallback. Exercise the procedure on a fixture with a clean wave, an overlap hint, independent conflict clusters, and a target moved by an earlier merge. Confirm parallel resolution and serial landings. Exercise a 33-branch fixture that plans 32 branches, lands that batch, and plans the remaining branch against the advanced target per (1992). Exercise a delegate completion check that reports a moved target instead of claiming completion per (1993).

### Result (b01f5cc00) - 2026-12-01

- The shared parallel procedure plans dependency-eligible batches, serializes landings, and delegates mutually independent repairs against a real post-wave target. Single branches and older runtimes without the tool use the serial preview.
- Regenerated the canonical manifest and wsflow mirror. Both rendered namespaces passed the parallel manual test. The wsflow package suite passed with two Windows-only skips.
- The serial integration fixture exercised overlap hints, independent repair clusters, ordered clean landings, a 32-plus-one batch against an advancing target, and delegate detection of a moved target.

#### Edition (e49ed4384) - 2026-12-01

- Regenerated the Claude, Codex, and Pi workflow-manual goldens after the full Go lane exposed the intended parallel-section update. The focused heavy race run passed the golden comparison, both namespace renders, the planner fixtures, and the schema caps.

## Local Verification Notes

- Existing Git MCP calls and merge compatibility fixtures passed in the final worktree after package asset generation.
- The wider default-timeout suites reported unrelated failures and timeouts. A clean export of `f5a90979d6` reproduced the dashboard CSS collision and harness-name scan failures. The flagship package fingerprint test also failed with the launcher and test from the base commit.
- The full Go lane reported a launcher contract mismatch involving four memo tools and a pinned-binary recovery timeout involving worker permissions. Both failures reproduced in a clean local checkout of the base commit.
- The full local `bash scripts/ci-test-shard.sh all -p 4` exited 1. The MCP golden was the only reported MCP test failure and passed after regeneration. The base export reproduced the dashboard client and harness-name scan failures. Two worker account-slot tests failed during the full run and passed three consecutive isolated runs on the implementation branch. The full lane passed wsgit, Werk, wsrsrc, and wswhiteboard.
