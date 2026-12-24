---
title: "WORKFLOW.md 현행화, AGENTS 템플릿 v0054 반영 및 자동 패리티 테스트 추가"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: d68188cf928d3a5a
sage-review-completeness-reviewed: d68188cf928d3a5a
completed: 2026-12-24
---

# Refresh `WORKFLOW.md`, Bump `AGENTS.template.md` to `v0054`, and Add Drift-Parity Guard

## Background

`agents-plugin-wsflow/skills/lead-bootstrap/WORKFLOW.md` (189 lines) and its repository copy `ai-docs/WORKFLOW.md` (188 lines) serve external contributors and AI agents working without the Werkschaft / `ws` MCP plugin. An audit on 2026-12-24 confirmed both copies are clean of retired document layers (`spec/`, `mental-model/`, `project-notes.md`, `claude-plugin/`, `ws-*` CLI binaries, `wip/`) and free of `devenv`-only leaks, but materially stale against current `tickets_verify.go`, `ticket-conventions.md`, `worker-stop-protocol.md`, and `AGENTS.template.md` (`v0053`):

- Six critical drifts violate live `tickets.verify`, `tickets.move`, `tickets.close`, or worker-stop rules (frontmatter fields & localized `title:`, exact `### Result (<short-hash>) - YYYY-MM-DD` / `#### Edition (<short-hash>) - YYYY-MM-DD` headings, `## Route Facts` / `## Open Decision Queue` / `## Outcome Ledger`, current epic review settlement rule, Round 2 / protected-branch / review-receipt-gated close / visual reference / trivial-delegate rules, and `<type>(<scope>): <summary>` + `> Forward:` commit and branch/PR guidance).
- Moderate drifts include an incomplete `ai-docs/` layout table, an oversized 49-line legacy `## Index Health` section covering dissolved `_index.md` (26% of the file), and unreflected `AGENTS.template.md` `v0048`–`v0053` sections (`### Binding Anchor`, `### Review Policy` / `full-suite:`, `## Code Standards` retirement).
- `WORKFLOW.md` has no version marker or automated parity test, so `ai-docs/WORKFLOW.md` already drifted by one clause from the shipped template (`2bf2f6c03e` vs `cb7e889f91`).

## Decisions

- **(7304)=a:** Full `WORKFLOW.md` refresh + `AGENTS.template.md` `v0054` migration bump + automated parity test — refresh `agents-plugin-wsflow/skills/lead-bootstrap/WORKFLOW.md` to fix all 6 critical drifts, moderate drifts, and minor wording issues, re-converge `ai-docs/WORKFLOW.md` byte-identically, bump `AGENTS.template.md` to `v0054` (and update repo `AGENTS.md` marker) with a checklist item instructing `lead-bootstrap` to refresh `ai-docs/WORKFLOW.md` while preserving project-specific additions, and add an automated parity test checking both template/repo equality and key `tickets_verify.go` / `ticket-conventions.md` markers.
  - *Rejected:* `(7304)` b skipping the `v0054` template version bump; `(7304)` c fixing only the 6 critical drifts while leaving obsolete `## Index Health` and missing parity coverage.
- **Compatibility tier (T0):** Template documentation refresh, advisory `AGENTS.template.md` `v0054` checklist bump, and repo-local parity tests introduce no cross-version MCP tool, store, or wire break; older binaries ignore or pass through updated markdown files transparently.
- **(7316)=ok:** Placement confirmed — standalone T0 `todo/` ticket `261224-chore-workflow-md-refresh-and-parity-guard`, proceeding immediately to `ready/` promotion.
- **(7350) Parity test placement (technical, auto-confirmed at promotion):** Put the parity and contract-marker test in a new Go file `agents-plugin-tool/internal/wsdoc/workflow_parity_test.go`. Read both `WORKFLOW.md` copies from their repository source paths (`filepath.Join("..", "..", "..", ...)`, the pattern in `agents-plugin-tool/internal/wsrsrc/skills_manifest_test.go:14`), not from the embedded `wsrsrc.PackageSkills` copy, so a stale gitignored `internal/wspackage/generated/` tree cannot mask drift. Same-package access lets the test check documented heading forms against `ticketResultHeadingRE` / `ticketEditionHeadingRE` (`agents-plugin-tool/internal/wsdoc/tickets_verify.go:58-59`) and the embedded `conventions/ticket-conventions.md` (`agents-plugin-tool/internal/wsdoc/conventions.go:11`). Retired-layer and repo-name leak coverage for the shipped copy stays with the existing `agents-plugin-wsflow/tests/test_shipped_surfaces_downstream_neutral.py` scan of `agents-plugin-wsflow/skills`; byte equality extends it to `ai-docs/WORKFLOW.md`.
  - *Rejected:* A Python-only check in `agents-plugin-wsflow/tests/test_wsflow_skill_bundle.py`. It cannot reach the live `tickets_verify.go` heading regexes without parsing Go source.

## Constraints

- **Downstream-first boundary:** `agents-plugin-wsflow/skills/lead-bootstrap/WORKFLOW.md` and `AGENTS.template.md` ship to downstream repositories. Keep both strictly host-neutral and downstream-neutral with zero `devenv`-only rules, internal repo ticket stems, or retired-layer references (`ai-docs/manuals/shipped-surface-boundary.md`).
- **Explanatory, not authoritative:** Preserve the explicit opening rule that `WORKFLOW.md` explains the workflow for plugin-less contributors and does not override the live `ws` runtime, MCP parsers, or bundled playbooks.
- **Preserve project additions on migration:** The `v0054` checklist entry in `AGENTS.template.md` must instruct `lead-bootstrap` to refresh stale `ai-docs/WORKFLOW.md` sections while keeping any project-specific additions intact (matching `v0048`/`v0049` migration conventions).
- **Concise plain-English prose:** Keep shipped documentation clear, concise, and direct without dense stacked clauses.
- **Implementation Conventions manuals to follow at promotion/implementation time (per `AGENTS.md`):**
  - Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
  - Convention: `ai-docs/manuals/skill-authoring.md` (declared for `agents-plugin-wsflow/rsrc/`, `agents-plugin-wsflow/skills/`, `agents-plugin-tool/internal/wsdoc/conventions/`)
  - Convention: `ai-docs/manuals/wsflow-mirroring.md` (declared for `agents-plugin-wsflow/`)
  - Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
  - Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)
  - Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
  - Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)

## Prior Decisions

- 260909-feat-bootstrap-refoundation-template-migration (2026-09-10, commit): "Migration ships as ONE numbered item, not several: the template tag is a single counter and the upgrade handler walks forward-only" — bearing: supports
- 260506-feat-bootstrap-workflow-guide (2026-05-06, Result (5472921) - 2026-05-06): "The guide is 92 lines in both packages and explicitly remains explanatory: plugin/runtime semantics and MCP parser behavior stay canonical." — bearing: supports
- 260825-refactor-ws-wsflow-bootstrap-artifact-convergence (2026-08-25, commit): "capability-specific content (tool names, skill names) must live in runtime skills, not in the emitted bootstrap artifact" — bearing: constrains
- 90aea84b8e (2026-12-02, commit): "Root AGENTS.md and AGENTS.template.md: removed the generic ## Code Standards section" — bearing: supports
- 261211-feat-delegate-inline-spawn-and-verification-tempo (2026-12-11, commit): "the handler reads full-suite only from Review Policy in git show <pinned head>:AGENTS.md" — bearing: supports
- e2b74824a8 (2026-10-28, commit): "converge ai-docs/WORKFLOW.md to the shipped bootstrap template" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-wsflow/skills/lead-bootstrap/WORKFLOW.md, ai-docs/WORKFLOW.md, agents-plugin-wsflow/skills/lead-bootstrap/AGENTS.template.md, AGENTS.md, agents-plugin-tool/internal/mcp/bootstrap_template_anchor_test.go, new agents-plugin-tool/internal/wsdoc/workflow_parity_test.go |
| scope.surface | public-interface | WORKFLOW.md and AGENTS.template.md ship to downstream projects via lead-bootstrap; wsbootstrap.ShippedTemplateVersion reads the template tag |
| scope.new_public_symbol | no | test-only Go addition; no exported symbol |
| scope.new_type_contract | no | markdown plus test; template version stays the existing vNNNN tag parsed by agents-plugin-tool/internal/wsbootstrap/version.go:24 |
| scope.test_surface | new-files | new workflow_parity_test.go; edits existing bootstrap_template_anchor_test.go:75-76 v0053 pin; existing test_wsflow_skill_bundle.py lineage and heading assertions |
| complexity.reuse_points | confirmed | repo-relative read pattern agents-plugin-tool/internal/wsrsrc/skills_manifest_test.go:14; ticketResultHeadingRE and ticketEditionHeadingRE tickets_verify.go:58-59; embedded conventions conventions.go:11; downstream-neutral scan test_shipped_surfaces_downstream_neutral.py TEXT_TREES |
| complexity.side_effect_risk | moderate | bumping the shipped tag to v0054 makes the dashboard stale-bootstrap prompt reappear for every project at v0053 via wsbootstrap.ShippedTemplateVersion version.go:112; intended migration signal |
| risk.correctness | moderate | refreshed guide must match many live contract points across tickets_verify.go, ticket-conventions.md, worker-stop-protocol.md and AGENTS.template.md |
| risk.fit | moderate | shipped text must pass test_shipped_surfaces_downstream_neutral.py rules 1-4: no real stems, no tracked non-installed ai-docs file paths, no repo names such as skill-authoring or wsflow-mirroring |
| risk.test | low | deterministic static file reads; lineage test requires a contiguous v0054 checklist entry test_wsflow_skill_bundle.py:271-274 |
| risk.security_or_contract | low | Decisions record T0; markdown-only shipped change plus repo-local tests; no MCP tool, store, or wire change |

## Phases

### Phase 1: Refresh `WORKFLOW.md` Template & Repo Copy, Bump `AGENTS.template.md` to `v0054`, and Add Parity Guard

#### Intended Behavior

1. **Refresh `agents-plugin-wsflow/skills/lead-bootstrap/WORKFLOW.md` (`(7304)=a`):**
   - **Ticket format & `tickets.verify` alignment:** Document frontmatter (`title:` localized via `workflow.lang` when set, else English; body and H1 in English; `blocked-by:`, `parent:`, `related:`, `completed:` on `.done/`, `sage-review-*` posture), exact `### Result (<short-hash>) - YYYY-MM-DD` and `#### Edition (<short-hash>) - YYYY-MM-DD` headings, frozen plan text once `### Result` exists, `[dropped]` phases without renumbering, `## Route Facts` (`scope.*`, `complexity.*`, `risk.*` valid enums), `## Open Decision Queue` (blocks `ready/` promotion until cleared and deleted), and `## Outcome Ledger` (`Verified Findings` and `Confirmed Decisions` as sole derivation authority for research-derived children).
   - **Epic settlement:** Update epic settlement wording to match `ticket-conventions.md` (design-only review, lead-judgment-invoked on material cross-child drift after populating facts).
   - **Execution model & review contract:** Update to Round 2 repair limit, `escalation:` / `escalated_lenses:` handling, protected/release-branch merge stop rule (rather than stopping on every parent-branch merge), review-receipt-gated `tickets.close(status: "done")` with explicit rule never to bypass refusal via raw `git mv`, branch-identity / empty-stale-branch / broken-contract / missing-Route-Facts stops, trivial `todo/`/`ready/` delegate-and-close exception, and visual reference rules (`ai-docs/assets/mockups/YYMMDD/<topic name>/`, `<ticket root>/assets/<stem>/`, side-by-side comparison).
   - **Commit format & external contributor branch/PR flow:** Document `<type>(<scope>): <summary>`, `## AI Context`, `## Ticket Updates` with `> Forward:` syntax, and concise branch/PR hygiene for plugin-less contributors (work on a topic branch; do not push directly to protected/release branches).
   - **Layout, `AGENTS.md` sections, and legacy cleanup:** Update the `ai-docs/` layout table (`.deps/`, `assets/mockups/`, `tickets/assets/`, optional `.plans/`), mention `### Binding Anchor`, `### Review Policy` (`full-suite:`), and `## Code Standards` retirement, shrink the 49-line obsolete `## Index Health` section into a concise legacy pointer noting `_index.md` dissolution, tighten `CLAUDE.md` wording, drop stale "Claude compatibility commands" phrasing, and clarify the manual `git mv` fallback against active `tickets.move` / `tickets.close` preconditions.
2. **Re-converge `ai-docs/WORKFLOW.md`:**
   - Sync `ai-docs/WORKFLOW.md` byte-identically to `agents-plugin-wsflow/skills/lead-bootstrap/WORKFLOW.md`, resolving the `2bf2f6c03e` wording divergence.
3. **Bump `AGENTS.template.md` to `v0054`:**
   - Advance `agents-plugin-wsflow/skills/lead-bootstrap/AGENTS.template.md` from `v0053` to `v0054` with a checklist item guiding `lead-bootstrap` to refresh `ai-docs/WORKFLOW.md` while preserving project-specific additions.
   - Update the root `AGENTS.md` template version marker to `<!-- Template Version: v0054 -->` once `ai-docs/WORKFLOW.md` is refreshed.
   - Update the hardcoded shipped-version pin in `TestBootstrapTemplateDeclaresNoReviewPolicy` (`agents-plugin-tool/internal/mcp/bootstrap_template_anchor_test.go:75-76`, currently `<!-- Template Version: v0053 -->`) to `v0054`. `agents-plugin-wsflow/tests/test_wsflow_skill_bundle.py:271-274` derives the version dynamically and requires a contiguous `- v0054:` checklist line. `agents-plugin-tool/internal/wsdashboard/bootstrap_prompt_test.go:784-806` uses fixture versions and needs no change.
4. **Add automated parity & drift test:**
   - Add a lightweight test in new `agents-plugin-tool/internal/wsdoc/workflow_parity_test.go` (placement per `(7350)`) verifying:
     1. `ai-docs/WORKFLOW.md` matches `agents-plugin-wsflow/skills/lead-bootstrap/WORKFLOW.md` byte-identically.
     2. Key `WORKFLOW.md` contract markers stay aligned with live `tickets_verify.go` / `ticket-conventions.md` rules (exact `### Result (<short-hash>) - YYYY-MM-DD` and `#### Edition (<short-hash>) - YYYY-MM-DD` heading forms, all 5 status directories `idea/`/`todo/`/`ready/`/`.done/`/`.dropped/`, `## Route Facts`, `## Open Decision Queue`, `## Outcome Ledger`). Check heading forms by matching concrete examples against `ticketResultHeadingRE` / `ticketEditionHeadingRE`, and check section names and status directories as exact tokens. Never assert on prose wording, so ordinary edits to `WORKFLOW.md` do not fail the test.
     3. Failure messages name the drifted copy (template or repo path) or the missing marker, so a CI failure is actionable without a local diff.
   - Retired-layer and `devenv`-only leak checks stay with `test_shipped_surfaces_downstream_neutral.py` per `(7350)`; the Go test adds no leak denylist.
   - Optionally add a brief cross-reference note in `CONTRIBUTING.md` / `.github/PULL_REQUEST_TEMPLATE.md` if aligned with existing wording without violating downstream neutrality.
5. **Verification Expectations:**
   - Regenerate the gitignored embedded package before Go tests: `python3 agents-plugin-tool/scripts/generate-package-assets.py` from the repository root. `TestReadBootstrapTemplates` (`agents-plugin-tool/internal/wsdoc/bootstrap_templates_test.go`) and `TestBootstrapTemplateDelivery` (`agents-plugin-tool/internal/mcp/bootstrap_delivery_test.go`) read `wsrsrc.PackageSkills("ws")`, which serves `agents-plugin-tool/internal/wspackage/generated/` (`package.go:25`).
   - From `agents-plugin-tool/`: `go test ./internal/wsdoc/... ./internal/wsbootstrap/... ./internal/mcp/...` (including the new parity test and existing `bootstrap_delivery_test.go` / `bootstrap_templates_test.go` / `tickets_verify` tests).
   - `agents-plugin-wsflow/tests/test_wsflow_skill_bundle.py` passing with updated `v0054` / `WORKFLOW.md` assertions; the refreshed guide keeps its `## Tickets` and `## Execution Model` headings (asserted at `test_wsflow_skill_bundle.py:283-284`).
   - `agents-plugin-wsflow/tests/test_shipped_surfaces_downstream_neutral.py` passing.
   - Verified byte-for-byte equality between `agents-plugin-wsflow/skills/lead-bootstrap/WORKFLOW.md` and `ai-docs/WORKFLOW.md`, and zero `shipped-surface-boundary.md` violations.

### Result (9888268864) - 2026-12-24

- Rewrote the shipped `WORKFLOW.md` against live ticket conventions, verify rules and worker stop rules; shrank `## Index Health` to a legacy pointer; `ai-docs/WORKFLOW.md` is byte-identical.
- `AGENTS.template.md` and root `AGENTS.md` bumped to `v0054` with a contiguous `- v0054:` checklist entry; `bootstrap_template_anchor_test.go` pin updated.
- Added `agents-plugin-tool/internal/wsdoc/workflow_parity_test.go` (byte parity plus structural markers checked against the live heading regexes). Review fixes in `42d2baec5e`.
- Verification: `go test ./internal/wsdoc/... ./internal/wsbootstrap/...` ok; `go test ./internal/mcp -run 'Bootstrap|Template'` ok; python bundle + downstream-neutral tests 25 OK. The unfiltered `internal/mcp` package run hit the 10m default timeout (not a failure in changed code).
- Review: full lenses (fit, test as large-allowed; correctness and performance clamped to medium); only Minors, all fixed; round 2 clean with receipt for `0a05945e5f..42d2baec5e`.
