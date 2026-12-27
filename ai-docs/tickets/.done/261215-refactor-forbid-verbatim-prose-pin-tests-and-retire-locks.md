---
title: "문구 원문 고정 테스트 금지 규칙 명문화 및 기존 Go·Python 원문 고정 검사 정리"
related:
  261215-feat-review-scope-envelope-rebalance-and-integration-sweep: Ticket 1 Phase 1 retired the 11 brittle implement_todos_test.go assertions plus two range/tier pins directly touched by Prose v3.1 (corrected from 6 by its (4904)); this ticket codifies the general rule and retires the remaining verbatim prose locks
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: eedfbc434704d574
sage-review-completeness-reviewed: eedfbc434704d574
promoted: 2026-12-26
completed: 2026-12-26
---

# Codify Prohibition on Verbatim Prose-Pin Tests and Retire Existing Go and Python Prose Locks

## Background

During `84b1f825f5` (2026-09-09, `docs(manual): re-baseline skill-authoring on current-model readers`), an Owner precedent relaxed a doctrine-phrase pin in `agents-plugin-tool/internal/mcp/playbook_tools_test.go` to frontmatter-only inspection, but that precedent lived only in commit `## AI Context` and was never codified into project manuals. Three months later, `fd28daccf0` and `55ed0ff34d` (2026-12-09) added new verbatim prose locks back in (`agents-plugin-tool/internal/mcp/playbook_render_surface_test.go:607-620`, `agents-plugin-tool/internal/mcp/implement_todos_test.go:166-172`, line numbers as of 2026-12-09).

Verbatim prose-pin tests force wording compressions and clarifications to either break unrelated tests or append redundant clauses behind legacy strings. An audit across Go and Python test suites identified ~70+ remaining verbatim prose locks outside the 11 `implement_todos_test.go` assertions plus two range/tier pins handled in `261215-feat-review-scope-envelope-rebalance-and-integration-sweep` Phase 1 (see `(8720)`). The ~70+ figure was the drafting estimate; current develop holds 100+ candidate assertions (87 in the Python file alone). Current develop anchors (re-grounded 2026-12-26):

- `agents-plugin-tool/internal/mcp/playbook_render_surface_test.go:606-652` (`TestRenderGoldenShippedReviewLiteCoversCorrectnessAndTest`): 11 verbatim Lite checklist labels (`:627-635`) and 8 forbidden Fit label strings (`:636-640`); the test also checks the `Non-clean findings report:` / `Clean findings report:` templates carry `Omitted:` (`:641-651`).
- `agents-plugin-tool/internal/mcp/playbook_audit_rules_test.go:27,84,92-94` (`assertAuditBodies`): verbatim gate-heading prose locks (`"Gate 1 — contract and shape-change sweep"`, `"Gate 2 — deleted-invariant accounting"`, `"Gate 3 — non-vacuous verification"`), mixed alongside genuine safety and tool-name guards (`fs.grep`, `fs.read`, `ws.exec.shell` ban, no `{{`, no `\brg\b`). The same helper also pins implementer pre-edit phrases (`auditCore = "non-call reader"` `:25`, `"every repo-wide caller, alias"` / `"Before editing, read every manual"` `:59-66`) and `"assigned partition"` (`:84`).
- `agents-plugin-tool/internal/mcp/implement_todos_test.go`: remaining verbatim sentence pins outside the sibling's retired set, e.g. `:154`, `:157`, `:280`, `:290`, `:293`, `:313`, `:320`, `:323`, `:350`, `:459`, `:538`, and the `implementReviewRoundWants()` / `implementReviewRoundForbidden()` token lists (`:176-209`).
- `agents-plugin-wsflow/tests/test_skill_dispatch_contracts.py`: 87 `assertIn` / `assertNotIn` calls across 30 of 33 test methods in 715 lines (e.g., `:68-100`, `:103-160`, `:161-206`, `:245-316`, `:318-390`, `:391-458`, the range-routing/range-suite block `:459-658`, `:660-715`).

## Decisions

- `(4786)=a`: Codify the `'no verbatim prose-pin tests (except option/config/mode branching, rendering/template-substitution, regenerable harness goldens, structural/manifest/i18n/tier parity, and security/tool-name guards)'` rule in project manuals and retire the ~70+ existing verbatim prose locks in a dedicated post-v0.55.9 ticket, separate from `261215-feat-review-scope-envelope-rebalance-and-integration-sweep` (whose Phase 1 already cleans up the 6 `implement_todos_test.go` pins it directly touches).
- `(4792)=ok`: Placement & status — standalone 2-phase `refactor` ticket `261215-refactor-forbid-verbatim-prose-pin-tests-and-retire-locks` in `todo/` for the post-v0.55.9 queue, decoupled from `261215-feat-review-scope-envelope-rebalance-and-integration-sweep` per `(4786)=a`.
- `(4793)=ok`: Compatibility tier **T0 transparent** — modifies repo-local manuals and Go/Python test suites only; zero shipped runtime, MCP, or on-disk store changes.
- `(4794)=ok`: Place the canonical `'no verbatim prose-pin tests'` rule in `ai-docs/manuals/testing.md` with a concise cross-reference next to `ai-docs/manuals/skill-authoring.md:46-48` (delegate-prompt exemption; now at `:41-43`) — keeps `testing.md` as the single source of truth for test-authoring rules while surfacing the pointer where prompt/skill authors look (`AGENTS.md` `### Implementation Conventions` already binds both manuals).
  - *Rejected:* Duplicating the full rule prose in both `ai-docs/manuals/testing.md` and `ai-docs/manuals/skill-authoring.md` (creates a second copy that can drift from the single test-authoring authority).
- `(8720)` [announced, auto-confirmed]: The sibling's retired `implement_todos_test.go` set is 11 verbatim-prose assertions plus two range/tier pins (not 6, as `(4786)=a` was drafted); `(4786)`'s intent is unchanged. Citation: `261215-feat-review-scope-envelope-rebalance-and-integration-sweep` `(4904)` and its Phase 1 step 6.
- `(8721)` [technical, auto-confirmed]: Phase 2's audit covers every verbatim prose pin in the four named files (including the implementer pre-edit phrase pins in `assertAuditBodies` and the post-draft range-suite methods in `test_skill_dispatch_contracts.py`) over auditing only the drafted line ranges — reason: the drafted ranges are stale after the sibling landed, and `(4786)=a` targets all remaining locks.
- `(8722)` [announced, auto-confirmed]: Phase 2 verification drops unfiltered `go test -race ./internal/mcp/...` and runs non-race package tests (plus targeted `-race -run '^...'` only if a change touches concurrency or shared mutable state). Citation: `policy.worker-race-test-scope` `(7569)=a` (no unfiltered full-package `-race` on mega-packages such as `internal/mcp` without lead sign-off); this refactor touches tests/manuals only.
- `(8723)` [technical, auto-confirmed]: Phase 1 verification runs `go -C agents-plugin-tool test -count=1 ./internal/wstestutil/` over manual-review-only — reason: `agents-plugin-tool/internal/wstestutil/testing_manual_test.go:16,28` reads `ai-docs/manuals/testing.md` and the `AGENTS.md` `testing.md` row.

## Constraints

- **Implementation Conventions (read before editing matching paths):**
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/skill-authoring.md` (`agents-plugin-wsflow/rsrc/`, `agents-plugin-wsflow/skills/`, `agents-plugin-tool/internal/wsdoc/conventions/`)
  - `ai-docs/manuals/wsflow-mirroring.md` (`agents-plugin-wsflow/`)
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-wsflow/`, `agents-plugin-tool/`)
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`)
  - `ai-docs/manuals/performance.md` (`agents-plugin-tool/`)
- **Preserved legitimate contract tests (MUST NOT be weakened or retired):**
  - **Option, config, and mode branching:** e.g., review mode selection (`lite`, `full`, `single`, `none`), config override precedence, and capability gating.
  - **Rendering and template-substitution checks:** `{{.` variable substitution, no unsubstituted placeholders (`strings.Contains(body, "{{")`), and credential-splice verification (`TestRenderGoldenShippedPhase4Delegates` in `agents-plugin-tool/internal/mcp/playbook_render_surface_test.go:545-582`, `playbook_audit_rules_test.go:31,78`).
  - **Regenerable harness goldens:** `agents-plugin-tool/internal/mcp/testdata/harness-wording/*.golden` (`playbook_harness_golden_test.go`).
  - **Structural, manifest, i18n, and tier parity:** `agents-plugin-tool/internal/wsrsrc/tier_roles_test.go`, `agents-plugin-tool/internal/mcp/tier_groups_packaged_test.go`, `agents-plugin-tool/internal/wsi18n/playbook_test.go` (frontmatter description ↔ 11-locale parity), `agents-plugin-tool/internal/wsrsrc/manifest_shipped_test.go` (`generate-package-assets.py --check`), and `agents-plugin-wsflow/tests/test_wsflow_skill_bundle.py`.
  - **Security, read-only, and tool-name guards:** MCP tool-response schema contracts, required MCP tool-name presence (`fs.grep`, `fs.read`), `ws.exec.shell` ban during read-only reviews, `agent.spawn_playbook` hosted-only boundary, and `\brg\b` ban (`playbook_audit_rules_test.go:34-36,40-50,84`).
- **Go test discipline (`ai-docs/manuals/testing.md`):** Any modified Go test must comply with `wstestutil` unified wait criteria and pass `TestTestwaitRatchet` (`agents-plugin-tool/internal/wstestutil/testwait_guard_test.go`) and `TestWindowsTestStaticGuards` (`agents-plugin-tool/internal/wstestutil/wstestutil_test.go`) with zero new baseline entries.
- **Host-neutral verification execution (`(3909)=a`):** Never hardcode machine-specific remote profile names in commands or notes. Check local `exec.lock_profiles` via `ws/config.get` / `local-machine-context.local.md`; use `ws/exec.locked` with a configured remote offload profile when present, or omit `profile` for local `ws/exec.locked` when none is configured.
- **Race scope (`(8722)`, `(7569)=a`):** No unfiltered full-package `go test -race` on `internal/mcp`; use targeted `-race -run '^(...)'` only when a change touches concurrency or shared mutable state.

## Prior Decisions

- 261116-bug-ticket-handler-split-gaps (2026-11-16, Decisions): "**Prose tests (user directive)**: add no test that pins English prose; in the area this ticket touches, delete assertions that pin prose sentences or removed headings" — bearing: supports
- 261215-feat-review-scope-envelope-rebalance-and-integration-sweep (2026-12-15, Decisions): "Correct the historical count of prose pins from 6 to 11 (7 at implement_todos_test.go:166-172 and 4 at :407-410), plus the two affected range/tier pins at :442,:448" — bearing: constrains
- 261215-feat-review-scope-envelope-rebalance-and-integration-sweep (2026-12-15, Decisions): "leaving it untouched avoids colliding with agents-plugin-tool/internal/mcp/playbook_render_surface_test.go:607-615 before 261215-refactor-forbid-verbatim-prose-pin-tests-and-retire-locks retires verbatim prose pins." — bearing: supports
- fd28daccf0 (2026-12-09, commit): "Implement immutable ai-docs/.plans/2026-12/09-1704-playbook-diet-review-audit.md exactly for the five verbatim drafts; preserve remaining wrapper frontmatter and technical checklists." — bearing: constrains
- b888fd09df (2026-12-10, commit): "Prefer direct read-only filesystem tools because exec.shell is intentionally unavailable inside read-only" — bearing: constrains
- bba06548eb (2026-12-26, commit): "Verified: env -u WS_MCP_NAMESPACE go test -count=1 ./internal/wstestutil (testing_manual_test.go reads this manual) ok." — bearing: constrains
- 7c680e40c4 (2026-10-06, commit): "Prose tests pin the ticket text verbatim with interpolated values; the 1cd1cd0de per-clause advisory and guide assertions were replaced." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | ai-docs/manuals/testing.md, ai-docs/manuals/skill-authoring.md, agents-plugin-tool/internal/mcp/{playbook_render_surface_test.go,playbook_audit_rules_test.go,implement_todos_test.go}, agents-plugin-wsflow/tests/test_skill_dispatch_contracts.py |
| scope.surface | internal | repo-local manuals and test files only; T0 per (4793); no shipped rsrc, MCP, or store edits |
| scope.new_public_symbol | no | test helpers stay package-private; none required |
| scope.new_type_contract | no | no wire, schema, or persisted shape change per (4793) |
| scope.test_surface | existing | rewrites assertions in 4 existing test files; wstestutil/testing_manual_test.go#L16-L28 reads testing.md |
| complexity.reuse_points | confirmed | renderPlaybookBody and shippedRsrcRootForTest in playbook_render_surface_test.go; assertAuditBodies in playbook_audit_rules_test.go#L22; deriveImplementTodosFromVerdict and requireInstruction in implement_todos_test.go; code-review-lite.md#L6-L10 frontmatter tier/tier-parent/includes for structural checks |
| complexity.side_effect_risk | low | test and manual edits only; no production code path changes per (4793) |
| risk.correctness | low | no runtime behavior changes; correctness risk confined to test logic |
| risk.fit | moderate | each of ~100+ assertions needs a prose-vs-contract judgment against the six preserved categories and the new testing.md rule |
| risk.test | high | retiring many assertions can silently drop real contract coverage or leave vacuous checks; preserved categories in Constraints must survive |
| risk.security_or_contract | moderate | assertAuditBodies mixes prose pins with exec.shell ban, rg ban, spawn_playbook hosted-only boundary and fs.grep/fs.read guards that must be retained |

## Phases

### Phase 1: Codify the no-verbatim-prose-pin rule in project manuals

Record the `'no verbatim prose-pin tests'` policy and its explicit allowlist of exempted contract categories in project manuals per `(4794)=ok`:

1. **Canonical test-authoring rule:** Add the prohibition on verbatim prose-pin tests and the exact allowlist from `(4786)=a` (option/config/mode branching, rendering/template-substitution, regenerable harness goldens, structural/manifest/i18n/tier parity, and security/tool-name guards) to `ai-docs/manuals/testing.md`, citing why verbatim prose locks block legitimate playbook compression without validating behavior.
2. **Skill-authoring pointer:** Add a concise cross-reference next to the delegate-prompt exemption in `ai-docs/manuals/skill-authoring.md:41-43` pointing authors and reviewers to the canonical test-authoring rule so prompt-change tests verify structural, mode, or tool contracts rather than prose wording.
3. **Verification:** Confirm manual cross-references match `AGENTS.md` `### Implementation Conventions` (`AGENTS.md:113-126`) and run `go -C agents-plugin-tool test -count=1 ./internal/wstestutil/` (`testing_manual_test.go` reads `testing.md` and the `AGENTS.md` row, per `(8723)`). No Go/Python test behavior changes yet.

### Result (37ce17cf1d) - 2026-12-26

- `ai-docs/manuals/testing.md`: new `## No verbatim prose-pin tests` section (before `## Commands and lanes`) with the `(4786)=a` five-category allowlist, the mixed-pin/keep-only-the-token rule, delete-over-weaken, no heading re-pins, and reuse of existing parity tests; scope explicitly covers Python tests under `agents-plugin-wsflow/tests/`; frontmatter summary widened to Go/Python and "no prose pins".
- `ai-docs/manuals/skill-authoring.md`: one-line pointer after the delegate-prompt exemption to the canonical `testing.md` rule (no duplicated rule text, per `(4794)=ok`).
- Verification: `AGENTS.md` `### Implementation Conventions` rows for both manuals unchanged and consistent; `env -u WS_MCP_NAMESPACE go -C agents-plugin-tool test -count=1 ./internal/wstestutil/` ok.

### Phase 2: Audit and migrate existing (100+ candidate) Go and Python verbatim prose locks to structural and behavioral contracts

Builds on Phase 1's codified manual rule to audit and retire or migrate existing verbatim prose locks across Go and Python test suites while leaving every preserved contract category intact (audit scope per `(8721)`). Audit rules:

- Classify each candidate case by case against the Phase 1 allowlist; a mixed pin (part tool-name/schema guard, part prose, e.g. `"assigned partition"` or the `Omitted:` report-template check) keeps only its guard token.
- Prefer deleting a prose pin over rewriting it as a weaker pin; never replace a heading pin with a check that re-pins the heading text.
- Before adding a structural assertion, check whether existing parity tests (`internal/wsrsrc/tier_roles_test.go`, `internal/mcp/tier_groups_packaged_test.go`) already cover it; do not duplicate.
- Record the retire/keep/migrate call per file (with the allowlist category for each kept assertion) in the commit `## AI Context` so the judgments are auditable.
- **Exit criterion:** no non-allowlisted verbatim prose pin remains in the four files below, every preserved category in `## Constraints` still has an assertion, and the verification commands pass.

1. **`agents-plugin-tool/internal/mcp/playbook_render_surface_test.go:606-652` (`TestRenderGoldenShippedReviewLiteCoversCorrectnessAndTest`):**
   - Retire the 11 verbatim Lite checklist label pins (`:627-635`) and 8 forbidden Fit label pins (`:636-640`); replace with structural verification that `code-review-lite` renders non-empty `## Checklist` and `## Out of scope` sections, keeps the existing medium-tier assertion, carries `review:*` parent metadata (`agents-plugin-wsflow/rsrc/code-review-lite/code-review-lite.md:6-8`), and includes `code-reviewer` (`:9-10`) without leaking unsubstituted `{{.` placeholders.
   - Audit the `Omitted:` report-template check (`:641-651`) under the same rule.
2. **`agents-plugin-tool/internal/mcp/playbook_audit_rules_test.go:22-97` (`assertAuditBodies`):**
   - Replace verbatim gate-heading string pins (`:27,84,92-94`: `"Gate 1 — contract and shape-change sweep"`, `"Gate 2 — deleted-invariant accounting"`, `"Gate 3 — non-vacuous verification"`) with structural gate presence / non-duplication checks, while retaining real safety and tool-name guards (`fs.grep`, `fs.read`, `ws.exec.shell` ban, `agent.spawn_playbook` hosted-only boundary, no `{{`, no `\brg\b`).
   - Audit the implementer pre-edit phrase pins (`:25,59-66`) and `"assigned partition"` (`:84`) under the same rule.
3. **`agents-plugin-tool/internal/mcp/implement_todos_test.go`:**
   - Audit every assertion outside the 11 assertions plus two range/tier pins retired in `261215-feat-review-scope-envelope-rebalance-and-integration-sweep` Phase 1 (e.g., `:154`, `:157`, `:280`, `:290`, `:293`, `:313`, `:320`, `:323`, `:350`, `:459`, `:538`, `:176-209`) and migrate any remaining verbatim prose locks to behavioral/structural checks (mode branching, role names, protocol tokens such as `merge_confirm: skip|ask`, `review-scope`, `unresolved:`).
4. **`agents-plugin-wsflow/tests/test_skill_dispatch_contracts.py`:**
   - Audit all 87 `assertIn` / `assertNotIn` calls across the 30 asserting test methods (of 33), including `:68-100`, `:103-160`, `:161-206`, `:245-316`, `:318-390`, `:391-458`, `:459-658`, `:660-715`.
   - Retire pure verbatim prose locks and migrate true contract assertions to frontmatter fields, role/tier/authority invariants, structural section/schema presence, or tool-name/placeholder guards without duplicating prose sentences.
5. **Verification** (non-race per `(8722)`):
   - Run host-neutral `ws/exec.locked` (checking `ws/config.get` for `exec.lock_profiles` first; omit `profile` locally when unconfigured):
     - `python3 -m unittest discover agents-plugin-wsflow/tests`
     - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`
     - `go -C agents-plugin-tool test -count=1 ./internal/wsrsrc/... ./internal/wsi18n/... ./internal/wspackage/... ./internal/wstestutil/...`
     - `go -C agents-plugin-tool test -count=1 ./internal/mcp/...` (non-race; `-race` only as targeted `-run '^(...)'` if a change touches concurrency or shared mutable state)
     - `go -C agents-plugin-tool vet ./...`

### Result (6830f9bad9) - 2026-12-26

Commits `2897fa674e`, `03eda40529`, `b04d319a7a`, `024fd3ccbf`, review repairs `cbcee8d7f7`, `1864acbc53`, `6830f9bad9`. Test files and manuals only; no production, rsrc, or shipped text change (T0). Each commit's `## AI Context` records the per-function retire/keep/migrate call and allowlist category.

- `playbook_render_surface_test.go`: the Lite test was renamed `TestRenderGoldenShippedReviewLiteStructure`, and its 19 checklist/Fit label pins are retired. It now asserts tier `medium`, no `{{.`, exactly one non-empty `## Checklist` / `## Out of scope` section (fence-aware `allMarkdownSections`), and `Omitted:` in every fenced report template. The `review:*` tier parent is not duplicated because it is already covered by `wsrsrc` `TestShippedPlaybooksDeclareTierRoles`. Partition tests gain a frontmatter `includes` check for `code-reviewer`. The credential-block wording pins became key-splice and token checks (`TestRenderKeyBlockWordingFollowsCallerAndRole` → `TestRenderKeyBlockFollowsCallerAndRole`). The escalation include scope is keyed on the relayed signal line, extracted from `rsrc/code-review-escalation.md`.
- `playbook_audit_rules_test.go`: the Gate 1/2/3 heading pins became `assertGateMarkers` (numbered gate markers 1..N, N≥3, each exactly once). The `non-call reader`, `every repo-wide caller, alias`, `Before editing, read every manual`, `assigned partition` and `capability miss` pins are retired. The `ws.exec.shell` ban sentence is reduced to its token. These guards are kept: `fs.grep`/`fs.read`, `explore:small` hosted branching, the `agent.spawn_playbook` hosted-only boundary, `{{`, `\brg\b`, stray punctuation, header non-duplication, and the implementer redirect.
- `implement_todos_test.go`: sentence and phrase pins became mode-branch, role, interpolated-value and protocol tokens (`merge_confirm:`, `unresolved:`, `omitted:`, `Round 2`, `Accepted dispositions`, `Reviewer tier:`, `escalated_lenses:`, `Escalated lenses:`). The two-round review tests now check the review instruction's `escalation:` line verbatim against the copy in `rsrc/code-review-escalation.md` (parity). The retired roles `implementer-relay`, `implementer-elevated` and `review-adjudicator` are asserted absent. The branch-stop instruction must not embed the continue step. `TestImplementReviewInstructionReviewerOwnsArtifact`, `TestDeriveImplementTodoInstructionsCriticalStop` and the `implementReviewRoundForbidden` helper were deleted. `TestImplementReviewCarriesRangeAndTierCeiling` was renamed `TestImplementReviewCarriesTierAndEscalationTokens`. In `route_resolve_implement_test.go` (glue), the no-op caller loop and 3 prose phrases were dropped.
- `test_skill_dispatch_contracts.py`: 33 → 27 methods. 6 methods were deleted as pure prose or duplicates of existing bundle/watermark/tier tests. The rest moved to role→authority dispatch parsing, ship-config key parity, impl-playbook/delegate-implementer verification-bullet parity, review-handler table consistency, hosted spawn authority parsing, frontmatter fields, and protocol/git tokens.
- Review: full, with 4 lenses at `:large` over `d5caa3e3b2..024fd3ccbf`. Test raised 1 Important (Go escalation-line parity lost), fixed in `1864acbc53`; correctness, fit and performance came back clean or Minor. The Round 2 test lens over `024fd3ccbf..1864acbc53` was clean with 1 Minor, fixed post-review in `6830f9bad9` (not re-reviewed).
- Verification: `generate-package-assets.py --check` rc=0; `go test` wsrsrc/wsi18n/wspackage/wstestutil ok; `go vet ./...` rc=0; focused `go test -run` over every function in the touched mcp files passes; `test_skill_dispatch_contracts.py` 27 OK. `go test -count=1 ./internal/mcp/...` (non-race) fails only `TestWhiteboardExecuteWarningAfterParentTurn`, `TestWhiteboardExecuteWarningRestart` and `TestDocReturnShapePreservesExistingSurfaces`, and those also fail with the package's test files reverted to base `d5caa3e3b2`. Python `discover` has 1 failure that predates this branch: `test_go_string_literals_downstream_neutral` on `grammarpack/runtime.go`, which this branch does not touch.
- Follow-ups: an `AGENTS.md` Implementation Conventions row `agents-plugin-wsflow/tests/` → `testing.md`, so the rule reaches Python-only editors. Prose pins outside the four files remain: `playbook_golden_test.go` `assertExploreWorkerContract`, `prose_dispatch_render_test.go:20`, `agent_playbook_test.go:330-332,491`, `hosted_worker_prompt_test.go:118`, `test_review_escalation_contracts.py`, `test_review_watermark_contracts.py`.
