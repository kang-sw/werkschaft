---
title: 설계 리뷰어 자식 완료 대기 및 티켓 핸들러 후속 판정 우선 규칙 보강
related:
  261214-refactor-retire-turn-done-report-contract-and-unify-mail: orthogonal sibling (zero authored-file overlap; runtime non-delivery notice deferred until after it lands)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: ca1de3fb56eee8b2
sage-review-completeness-reviewed: ca1de3fb56eee8b2
completed: 2026-12-16
---

# Enforce Child-Wait and Superseding-Verdict Contract in `ticket-reviewer-design` and `ticket-handler`

## Background

During dogfood ticket promotion (`261214-feat-mcp-schema-diet-foundation-and-cap-fixes`), `ticket-reviewer-design` (`delegates: true`, spawning read-only explorers under `## Autonomous Exploration`) emitted a premature verdict while an explorer child was still running, followed by a second turn-end report. Unlike `code-reviewer.md` and `review-handler.md`—which received the wait-for-children, interim-note tolerance, and superseding-report contract in commit `4923446343` (merged `9d79f10238`)—`ticket-reviewer-design.md` and `ticket-handler.md` never received the corresponding playbook rules:

- `agents-plugin-wsflow/rsrc/ticket-reviewer-design/ticket-reviewer-design.md:78,145-148` emits inline verdict text (`Return verdict text only.`) with no instruction to wait for all delegated explorers before emitting a verdict, to omit verdict keys from interim waiting notes, or to emit a complete superseding verdict if a late explorer result revises an earlier one.
- `agents-plugin-wsflow/rsrc/ticket-handler/ticket-handler.md:151-158,185-187` has no rule distinguishing a verdict-free interim waiting note from malformed/incomplete output (lines 186–187 escalate a second incomplete output to `blocked`) and no rule stating that a subsequent complete verdict from the same reviewer supersedes earlier ones.

The related runtime refactor `261214-refactor-retire-turn-done-report-contract-and-unify-mail` retires legacy `HeldTurn` storage and delivers turn-end reports through automatic mail when no work is pending (Decision (4039)). It explicitly preserves both ticket reviewers (Decision (4022), line 32). Its only authored resource edits are to `delegate-report.md` and `worker-stop-protocol.md` (Phase 1 step 2, line 199). The playbook fix can land independently.

## Decisions

- **(82)=a — Playbook-only scope with zero runtime or `mailbox:` frontmatter overlap:** Limit this ticket strictly to porting the `4923446343` wait-for-children, interim waiting-note tolerance, and superseding-verdict rules into `ticket-reviewer-design.md` and `ticket-handler.md` (plus deterministic regeneration of `manifest.json` and the `ticket-reviewer-design` harness-wording goldens). Defer any `wsagent` runtime non-delivery notice for suppressed `holding == true` turns until after `261214-refactor-retire-turn-done-report-contract-and-unify-mail` lands on `develop`.
  - Rejected: Keeping legacy `HeldTurn` retention with a Turn B notice — superseded by `261214-refactor-retire-turn-done-report-contract-and-unify-mail`, which removes `HeldTurn` altogether.
  - Rejected: Setting `mailbox: false` on `ticket-reviewer-design.md` / `ticket-reviewer-completeness.md` — conflicts with `261214-refactor-retire-turn-done-report-contract-and-unify-mail` Decision `(4022)` which leaves own-contract playbooks unmodified within that refactor. This ticket preserves the same mailbox setting and inline output.
  - Rejected: Deferring the playbook contract until after mail unification or dropping the issue — the playbook edits have zero authored-file overlap with the in-flight runtime refactor and protect upcoming ticket promotions immediately.

- **(83)=a — Keep `ticket-reviewer-completeness.md` untouched and make the handler rules symmetric:** `ticket-reviewer-completeness.md` remains single-ticket read-only with no child spawns, so the ticket-reviewer-design playbook receives the wait-for-children and no-duplicate-`mailbox.send` rules. Apply the ignore-interim-wait-memo / latest-verdict-supersedes rule in `ticket-handler.md` across single-ticket, batch, and revise review paths. Confirmed 2026-12-15.
  - Rejected: Mirroring wait-for-children into `ticket-reviewer-completeness.md` — its `delegates: false` single-ticket scope cannot spawn children, so that rule would be dead text.
- **(84)=a — Compatibility tier T0 (transparent):** Only playbook text and hash/render snapshots are in scope; no MCP tool, schema, store, or manifest field changes. The generator refreshes two hashes in the existing schema v1 files map (`agents-plugin-tool/scripts/generate-package-assets.py:92-103`), which old and new loaders read identically (`agents-plugin-tool/internal/wsrsrc/manifest.go:21-37`). No stored data needs recovery. Confirmed 2026-12-15.
- **(85)=a — Standalone ticket handoff:** Promote this standalone bug ticket to `ready/`, push the branch, and send RTM to Home Mac Main. The runtime TurnDone holding-suppression non-delivery notice remains deferred until `261214-refactor-retire-turn-done-report-contract-and-unify-mail` merges. Confirmed 2026-12-15.

- **(4219) [announced] Return waiting notes and complete verdicts inline, without a second copy via `mailbox.send`.** Decisions (82)–(83), `ticket-reviewer-design.md:20-21`, and `agents-plugin-tool/internal/wsagent/runner_instructions.go:64-65` preserve the reviewer's own output contract. Other mailbox use stays unchanged. The handler applies the latest complete verdict rule, with no separate mail deduplication protocol.
- **(4220) [announced] Preserve the existing retry and stop boundaries.** Decisions (82)–(83) extend waiting and supersession to every review path. Only initial batch design review specifies one correction request before blocking on a second malformed result (`ticket-handler.md:185-187,192-197`). A waiting note alone leaves review pending and consumes no retry. It cannot authorize a stamp. Existing failure handling still applies, with no new timeout.
- **(4221) [announced] A changed outcome before confirmation invalidates the earlier review result.** Decision (83) requires the latest complete verdict. `ticket-handler.md:159-169` requires current verdicts before confirmation and move. Reopen review even if already stamped or awaiting confirmation. Post-finalization recovery is outside this ticket.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md — keep shipped text downstream-neutral.
- Convention: ai-docs/manuals/skill-authoring.md — apply the Layer 3 prose test, seven rule tests, and fresh-reader audit to each playbook.
- Convention: ai-docs/manuals/wsflow-mirroring.md — edit canonical resources directly and check regenerated assets.
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Zero authored-file overlap with `261214-refactor-retire-turn-done-report-contract-and-unify-mail`:** Do not edit `agents-plugin-tool/internal/wsagent/`, `delegate-report.md`, `worker-stop-protocol.md`, or `mailbox:` frontmatter on reviewers. Whichever change lands second must regenerate the resource manifest and snapshots from the combined sources instead of hand-merging generated output.
- **Inline-verdict contract preserved:** `ticket-reviewer-design.md:20-21` emits inline verdict text only (`Return verdict text only.`) and must not reference `path.generate`/`path.write` artifacts like `code-reviewer.md`.
- **Go verification and snapshot regeneration:** Check `exec.lock_profiles` via `ws/config.get`. Use `ws/exec.locked` with the configured remote profile and incremental sync of `agents-plugin-wsflow` and `agents-plugin-tool`. On hosts without remote offload, omit `profile` for local locked execution.

## Prior Art

- Commit `4923446343` (merged `9d79f10238`): added wait-for-children, interim waiting-note tolerance, and superseding-report rules to `agents-plugin-wsflow/rsrc/code-reviewer.md:56-58` and `agents-plugin-wsflow/rsrc/review-handler/review-handler.md:51`.

## Prior Decisions

- de7bdae81b (2026-12-14, commit): "Addresses review-handler (lite) Important finding I1: TestHarnessWordingGolden pinned rendered ticket-reviewer-design against stale golden fixtures." — bearing: constrains
- c093d86e8f (2026-12-13, commit): "Keep child commits free of followups and route reviewer follow-ups through the playbook report's follow_ups field." — bearing: constrains
- 3254be9c9a (2026-12-10, commit): "Keep the owner-approved task, constraints, stops, and reports while reducing repeated procedure text; preserve both ticket-handler override pairs and downstream-neutral guidance rather than..." — bearing: constrains
- e6045a72fe (2026-12-10, commit): "Keep native exploration read-only while qualifying authority as hosted-only, preserve both override marker pairs, and propagate not-assigned through the parallel route. Regenerate..." — bearing: constrains
- da73a44ffc (2026-12-01, commit): "Preserve the explicit launch for plan-reserving stems and for native delegation. Restrict hosted fallback to pre-launch capability misses and carry the same size, placement, prompt,..." — bearing: supports
- 261122-fix-ws-dogfood-surprises-batch (2026-11-22, Decisions): "**(2) A handler is spawned at or above every tier it must spawn.** ticket-handler and review-handler frontmatter move to tier: large, matching the reviewers they spawn." — bearing: constrains
- 9cc6f86bd7 (2026-11-18, commit): "Owner-approved semantics-preserving diet (124)=a, (126)=ok; fresh-read audit edits applied." — bearing: supports
- 260912-feat-batch-promotion-design-review (2026-09-12, Decisions): "A ticket whose effective design posture is skipped participates in a batch review as context only. It receives no design verdict or design stamp, and the batch review does not override..." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-wsflow/rsrc/ticket-reviewer-design/ticket-reviewer-design.md, agents-plugin-wsflow/rsrc/ticket-handler/ticket-handler.md, agents-plugin-wsflow/rsrc/manifest.json, agents-plugin-tool/internal/mcp/testdata/harness-wording/{claude,codex,pi}-render-ticket-reviewer-design.golden, gitignored agents-plugin-tool/internal/wspackage/generated/ |
| scope.surface | internal | playbook prose, manifest hashes, and harness-wording test fixtures only; no exported Go API, MCP schema, or store contract changes |
| scope.new_public_symbol | no | none |
| scope.new_type_contract | no | none |
| scope.test_surface | existing | agents-plugin-wsflow/tests/, agents-plugin-tool/internal/wsrsrc/, agents-plugin-tool/internal/mcp/playbook_harness_golden_test.go, ticket_batch_review_test.go, ticket_review_design_test.go, ticket_review_text_test.go |
| complexity.reuse_points | confirmed | agents-plugin-wsflow/rsrc/code-reviewer.md:56-58 and agents-plugin-wsflow/rsrc/review-handler/review-handler.md:51 from commit 4923446343 |
| complexity.side_effect_risk | low | playbook prose additions plus deterministic manifest and golden regeneration with zero runtime Go or mailbox frontmatter changes |
| risk.correctness | moderate | mailbox defaults on (`agents-plugin-tool/internal/wsrsrc/loader.go:313-332`), so the reviewer must avoid sending duplicate output. The handler must distinguish waiting notes from malformed results. |
| risk.fit | low | matches 4923446343 pattern and preserves Decision (4022) / Phase 1 step 2 zero-overlap boundary with 261214-refactor-retire-turn-done-report-contract-and-unify-mail |
| risk.test | low | TestHarnessWordingGolden pins design reviewer text. Render tests exercise handler overrides. The fresh-reader audits check the meaning of both sets of instructions. |
| risk.security_or_contract | moderate | changes shipped downstream playbook contract between ticket-handler and ticket-reviewer-design under T0 compatibility |

## Phases

### Phase 1: Port Child-Wait and Superseding-Verdict Contract to `ticket-reviewer-design` and `ticket-handler`

1. **Update `agents-plugin-wsflow/rsrc/ticket-reviewer-design/ticket-reviewer-design.md`:**
   - In `## Process` step 5 (line 78), require all delegated explorers to have returned before classifying issues and emitting `## Output`.
   - Reconcile the opening read-only instruction (`Return verdict text only.`) with the waiting exception. Return the verdict or waiting note as turn-end text only, without duplicating it via `mailbox.send` (4219).
   - At the opening of `## Output` (before `Single ticket:`, lines 145–148), add concise inline-verdict waiting and superseding prose (adapted from `code-reviewer.md:56` without artifact paths): wait for all delegated explorers before emitting a verdict; end any waiting turn with a brief interim note containing no verdict keys (`verdict:`, `sufficiency:`, `ticket_verdicts:`, `coherence:`); if a late explorer report or follow-up revises an already emitted verdict, emit the complete updated output (single-ticket or batch format) to supersede the earlier report.
2. **Update `agents-plugin-wsflow/rsrc/ticket-handler/ticket-handler.md`:**
   - In `4. Review:`, apply the rule to single tickets, initial and delta batches, and `revise`. A brief note explicitly waiting for delegated children and containing no verdict keys leaves the review pending. Wait for the final verdict before acting or stamping. A subsequent complete verdict from the same reviewer for that review replaces the earlier one. Use only the latest complete verdict for the reviewed body, preserving delta reversal requirements.
   - If a replacement for that body changes the outcome after stamping or reporting `awaiting-confirmation` but before executing `confirm`, return to step 4. Resolve or queue the revised issues and refresh applicable stamps before reporting `awaiting-confirmation` again (4221).
   - In `### Batch design review`, exempt those waiting notes from the initial pass retry count. Preserve the one-retry-then-`blocked` rule for actual malformed or incomplete initial output without extending it to other paths (4220).
3. **Regenerate manifest, embedded package assets, and harness-wording goldens:**
   - Regenerate `agents-plugin-wsflow/rsrc/manifest.json` and gitignored `agents-plugin-tool/internal/wspackage/generated/` via `agents-plugin-tool/scripts/generate-package-assets.py`.
   - Regenerate the three tracked `ticket-reviewer-design` harness-wording golden files (`agents-plugin-tool/internal/mcp/testdata/harness-wording/{claude,codex,pi}-render-ticket-reviewer-design.golden`) from `agents-plugin-tool/` via `WS_REGEN_HARNESS_WORDING_GOLDEN=1 go test -count=1 ./internal/mcp -run '^TestHarnessWordingGolden$'`. The test rewrites all snapshots (`playbook_harness_golden_test.go:74-92`). Bring the three changed files back to the worktree if generated remotely, verify only the intended text changed, and rerun verification with the variable unset.
4. **Verification:**
   - `python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest && python3 agents-plugin-tool/scripts/generate-package-assets.py && python3 agents-plugin-tool/scripts/generate-package-assets.py --check`
   - `python3 -m unittest discover agents-plugin-wsflow/tests` (covers downstream neutrality, skill dispatch contracts, runtime/bundle contracts)
   - Run from `agents-plugin-tool/` via `ws/exec.locked` as described under Constraints, after syncing the regenerated files:
     - `go test -count=1 ./internal/wsrsrc/...`
     - `go test -count=1 ./internal/mcp -run 'TestHarnessWordingGolden|TestNativeFirstLeavesPlaybookRenderUnchanged|TestRenderGoldenShippedPhase4Delegates|TestRenderReturnsFrontmatterRecommendedTier|TestClaudeSpawnIdiomRendersAtEverySite|TestSpawnIdiomSitesListIsComplete|TestBatchPromotionRenderedContract|TestTicketDesignReviewExplorationBindings|TestPlaybookReadLeadTicketReviewAutoAckFollowsKnob|TestTicketHandlerReviewAutoAckFollowsKnobOnRenderAndRead|TestTicketKnobOverridePoints'`
   - Run `git diff --check` and one independent fresh-reader audit per edited playbook per `ai-docs/manuals/skill-authoring.md`. Check that the reviewer waits for all explorers, emits no verdict keys while waiting, and returns complete replacements inline without duplicate mail. Check that the handler waits without consuming a retry, uses only the latest complete result across review paths, and still blocks after two malformed initial batch outputs. Include a changed verdict after stamping and before confirmation in the handler audit.

### Result (eebc983a22) - 2026-12-16

- The design reviewer waits for all explorers before judging sufficiency or classifying issues. It returns waiting notes without verdict keys and full replacements inline. The handler uses the latest complete result for each reviewer, round and body. A changed outcome invalidates the earlier stamp and confirmation before a move or commit.
- Both playbooks had independent fresh-reader audits. The edits clarified waiting turns, delta baselines, retry counting and fresh confirmation after a replacement. A malformed initial batch report followed by a waiting note and another malformed report still blocks. Other review paths keep their existing failure handling. The explicit key list avoids requiring an exact waiting phrase. Broader suggestions about ticket discovery, eligibility, queue policy and recovery stayed outside this fix.
- Regenerated the embedded package, two schema v1 hashes and three design-reviewer snapshots. Verified snapshot diffs against source, unchanged frontmatter and override markers, and the T0 scope in (84). No changes to the completeness reviewer or runtime.
- Asset generation and `--check` passed. Python discovery ran 251 tests with 5 platform or opt-in skips. Local locked Go checks passed for `./internal/wsrsrc/...` (two opt-in generators skipped) and all 11 listed MCP tests with golden regeneration disabled. `git diff --check` passed. Zero warnings.
- Independent lite and performance reviews of `4fc07ad4e8..eebc983a22` were clean. The runtime delivery notice remains deferred under (82).
