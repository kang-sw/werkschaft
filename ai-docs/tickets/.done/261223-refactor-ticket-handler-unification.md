---
title: ticket-handler 오케스트레이션 통합·fact-populator T0 별칭 전환·설계 리뷰어 정체성 분리 및 전보체 압축
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 329dfc4cf328d3ae
sage-review-completeness-reviewed: 329dfc4cf328d3ae
completed: 2026-12-24
---

# Unify Ticket Handler Orchestration, Thin Fact-Populator Alias, and Strict Design-Reviewer Boundary

## Background

Current ticket promotion and fact-population flows incur unnecessary multi-agent overhead, redundant codebase exploration, and blurred agent boundaries:

- `ticket-handler` (`large`, `delegates: true`) delegates fact population to a separate writing child (`ticket-fact-populator`, `medium`, leaf), forcing edit -> diff-audit/revert -> retry overhead instead of exploring read-only in parallel and writing the ticket once itself.
- `ticket-reviewer-design` (`large`, `delegates: true`) receives only a `relations:` table and re-explores the same codebase from scratch (double-explore).
- When `sage_review_design: off`, `ticket-fact-populator` only validated existing claims, leaving cross-ticket surface overlaps and unacknowledged `## Prior Decisions` contradiction-candidates unchecked.
- After fixes, `ticket-handler` reruns design review with prior findings (or batch delta review); completeness reruns only when its cited sections or relations changed, and an unchanged completeness verdict can already be retained for a combined stamp (`agents-plugin-wsflow/rsrc/ticket-handler/ticket-handler.md#L163-L169`). The remaining reduction is selective design re-review.
- `ticket-handler` unconditionally stops at `awaiting-confirmation` before Step 6 move/commit even when edits were purely factual/mechanical or permitted auto-confirmed items, forcing an extra lead full re-read and `confirm` round-trip.
- Playbook prose across the 4 core ticket-review/promotion files (`ticket-fact-populator.md`, `ticket-handler.md`, `ticket-reviewer-design.md`, `ticket-reviewer-completeness.md`) is verbose (~4,685 words across 687 lines) and still carries retired `## Doctrine` sections.

This ticket unifies grounding and orchestration into `ticket-handler` as sole writer, retains `ticket-fact-populator` as a T0 1-minor thin alias, draws a strict identity boundary between neutral factual grounding (`ticket-handler`) and independent fresh-implementer design critique (`ticket-reviewer-design`), eliminates redundant exploration/re-review/confirmation hops, and compresses the 6 affected workflow files into telegraphic prose.

## Decisions

- **Compatibility tier: T0 (transparent, patch-eligible, zero Go runtime breaking changes).**
  - `agents-plugin-wsflow/rsrc/ticket-fact-populator/ticket-fact-populator.md` stays for **one minor release** as a thin ~22-line deprecated compatibility alias (matching the `implementer.md` precedent), retaining `kind: render`, `delegates: false`, `role: delegate`, `tier: medium`, `tier-role: ticket-fact-populator`, and `tier-parent: review:*`. Legacy callers invoke it without error; it calls `{{.McpNamespace}}/playbook.read(name: "ticket-handler")` and executes only the `populate-facts` procedure inline with zero child spawns.
  - Under `sage_review_design: off`, ticket frontmatter retains existing `sage-review-design: skipped` (no new posture value, preserving full compatibility with older `readyPostureProblems` validators).
  - Slim re-review reuses the existing `tickets.sage_stamp(stage: "combined", verdicts: [...])` contract (`agents-plugin-tool/internal/wsdoc/tickets_sage.go`).
  - Go changes are restricted to 3 advisory/guidance text strings (`agents-plugin-tool/internal/mcp/server_tickets.go#L284`, `agents-plugin-tool/internal/mcp/implement_resolver.go#L1025`, `agents-plugin-tool/internal/wsdoc/tickets_verify.go#L218`) and corresponding tests/goldens/manifests; zero MCP schema, store-shape, or runtime-logic changes.
  - *Rejected:* Immediate deletion of `ticket-fact-populator.md` — T3 breaking change for older callers and tier-role configs.
- **Single-writer orchestrator unification (`(6910)=a`):**
  - `ticket-handler` (`large`, `delegates: true`, `role: worker`, `tier-role: ticket-handler`, `tier-parent: orchestrate:*`) owns **four operations**: `promote`, `epic-review`, `revise`, and new **`populate-facts`** (grounds verifiable facts, `## Prior Decisions`, `## Route Facts`, and `- Convention:` sync without Sage review or move; commits only when a commit branch is passed).
  - `ticket-handler` replaces the child `ticket-fact-populator` spawn and its diff-audit/revert loop with parallel read-only `explore` (`explore:small`, or `explore:medium` for cross-module tickets) and edits each member directly once.
  - `run-section.md` (Spawn step 1) and `ticket-section.md` route missing/incomplete Route Facts grounding directly to `ticket-handler` (`populate-facts` mode).
- **Strict identity boundary between `ticket-handler` and `ticket-reviewer-design` (`(6915)=a`):**
  - **`ticket-handler` (`orchestrate:*`, sole writer)** is strictly a **neutral factual grounder and transactional state machine** (fact verification, `## Prior Decisions`, `## Route Facts`, convention sync, ODQ lifecycle, gates, stamps, moves, commits).
    - Ground builds and retains a neutral **`Evidence:`** bundle containing **raw verifiable anchors only** (`relations:`, `path#Lstart-Lend`, symbol definitions, caller/test lists, reuse points, raw `## Prior Decisions` quotes + `contradiction-candidate` pointers, `unverified:`) — **no design opinions or architectural conclusions**.
    - When `sage_review_design: off` (`sage_gate` resolves `skipped`), `ticket-handler` runs ONLY a bounded **factual & surface consistency self-check** (NOT architectural/design critique): screening `ready/` metadata (reading overlapping bodies only) and any `parent:` epic for surface/contract collisions, surfacing unacknowledged `## Prior Decisions` `contradiction-candidate` pointers without `supersedes`, and flagging missing facts, `blocked-by:` ordering advisories, or policy gaps. Clear factual/mechanical fixes are applied directly; policy gaps or unnamed reversals are queued via Step 2; results are reported under `self_audit:`. Never stamps a `skipped` stage.
  - **`ticket-reviewer-design` (`critique:*`, pure read-only)** exclusively owns **independent fresh-implementer design critique** (architectural soundness, root-cause vs duct-tape, premature commitment, alternatives/guard-cost advisories, high-level plan sketch, and `sufficiency` judgment).
    - Treats `ticket-handler`'s `Evidence:` as **untrusted pointers to spot-check**, never conclusions to accept blindly: opens exact cited anchors directly to verify load-bearing claims (cheap default: zero `explore` spawns when anchors + direct reads suffice) and spawns independent read-only `explore` whenever evidence is thin, one-sided, unverified, or suspected of contradicting code, callers, or tests.
  - *Rejected:* (b) duplicating design-coherence / root-cause-vs-duct-tape critique inside `ticket-handler`'s `off` self-check (blurs identities and duplicates reviewer checklists); (c) folding ordinary design review into `ticket-handler` with conditional escalation only (weakens cross-model fresh-eyes independence and would require `sage_gate` Go logic changes).
- **Promotion overhead reduction (`(6911)=a`):**
  - **Evidence handoff:** Ground passes neutral `Evidence:` to `ticket-reviewer-design` to avoid redundant exploration of already-verified anchors.
  - **Slim re-review:** After edits since the last review, rerun `ticket-reviewer-design` (prior findings or batch `delta`) **only** when edits changed architecture, scope, phase contracts, dependencies, or a flagged design premise; rerun `ticket-reviewer-completeness` **only** when sections/relations cited by its verdict or phase structure/verification changed. Otherwise retain valid verdicts and call `tickets.sage_stamp(stage: "combined", verdicts: [retained_design, current_completeness])` to refresh both body digests cleanly.
  - **Conditional `awaiting-confirmation`:** Cheap default is **auto-proceed directly to Step 6 (Move & Commit)** when ALL hold: (a) required stages passed (or design `skipped` with clean factual/surface consistency self-check) and stamps are current, (b) edits since the lead's draft are strictly factual/mechanical (Ground facts, `## Prior Decisions`, `## Route Facts`, `- Convention:` sync, or auto-confirmed `announced`/`technical` edits permitted by confirmation overrides), and (c) no substantive scope, phase-contract, or policy-decision change occurred. Stop at `awaiting-confirmation` otherwise (after any lead-settled `decisions` round, substantive reviewer rework, `revise` contract drift beyond `proposed_resolution:`, or when confirmation override disables auto-confirm). Expand `done` reporting with `changes:`, `self_audit:`, and `follow_ups:`.
- **Telegraphic prose compression & retired section removal (`(6914)=ok`):**
  - Compress the 4 core playbooks (`ticket-fact-populator.md`, `ticket-handler.md`, `ticket-reviewer-design.md`, `ticket-reviewer-completeness.md`) by ~35% (all 6 workflow files ~-24%) using telegraphic style (`→` state/condition mapping, bold lead-ins, no semicolon chaining, cheap default + escalation trigger), while preserving plain English for ownership, ordering, and safety gates.
  - Remove retired `## Doctrine` sections from `ticket-reviewer-design.md` and `ticket-reviewer-completeness.md` (folding the 1-sentence intent into each intro per `skill-authoring.md`).

- **(6916) [announced] Preserve skipped-stage and latest-verdict safety on the reduced path.** Auto-confirmed from the design review's autonomous guard-cost finding: existing invariants and `261215-bug-ticket-reviewer-design-child-wait-and-handler-supersede` require `stage: "completeness"` when design is skipped, clean/resolved retained verdicts, and superseding-result invalidation before either explicit confirmation or auto-proceed enters Step 6. `sageRecordCombined` does not enforce these prose boundaries (`agents-plugin-tool/internal/wsdoc/tickets_sage.go#L553-L612`).
- **(6917) [technical] One explicit populate-facts report for both the handler and deprecated alias.** Auto-confirmed from the design review's autonomous alias finding: reuse the existing populator fact fields and handler status/commit envelope over a separate alias report, so the caller consumes the same result regardless of entry path. The alias uses direct bounded searches without child spawns; ordinary handler grounding retains its confirmed explorer path. Run passes its commit branch to the handler, consistent with sole-writer ownership and (6910). *Rejected:* A separate alias result shape or a second lead-owned commit path, which would duplicate the interface and ownership rules.
- **(6918) [announced] Preserve existing dispatch markers and bounded-history safeguards during compression.** Auto-confirmed from the design review's autonomous marker finding: existing dispatch/override contract tests, `7cab239240`, `827114ad14`, `c093d86e8f`, and `cb2e16615e` constrain the absorbed text; retain hosted/fallback markers, bounded rationale queries, child commit restrictions, and `.done` status handling.
- **(6919) [announced] Include the declared manuals' inventory and fresh-reader checks.** Auto-confirmed from the design review's autonomous verification finding: `ai-docs/manuals/skill-authoring.md#L134-L153` requires one independent fresh-reader audit per edited playbook before landing, and `ai-docs/manuals/wsflow-mirroring.md#L98-L107` includes the generated-asset inventory check. Regenerate and inspect affected harness-wording snapshots.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/, agents-plugin-wsflow/skills/, agents-plugin-tool/internal/wsdoc/conventions/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- **Implementation conventions (read before editing):**
  - `ai-docs/manuals/shipped-surface-boundary.md` — zero `devenv`-only terms in shipped playbooks, manifests, or MCP guidance strings.
  - `ai-docs/manuals/skill-authoring.md` — telegraphic style, retired `## Doctrine`, cheap default + escalation trigger, rule lifecycle.
  - `ai-docs/manuals/wsflow-mirroring.md` — `agents-plugin-wsflow/` mirroring, `rsrc/manifest.json`, and `generate-package-assets.py`.
  - `ai-docs/manuals/ws-mcp.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/testing.md`.
- **Test-pinned markers, templates, and strings that MUST stay intact:**
  - `agents-plugin-wsflow/rsrc/ticket-handler/ticket-handler.md`:
    - `<!-- ws:override:TicketHandlerPersistConfirmation -->` ... `<!-- ws:/override:TicketHandlerPersistConfirmation -->`
    - `<!-- ws:override:TicketHandlerReviewAutoAck -->` ... `<!-- ws:/override:TicketHandlerReviewAutoAck -->`
    - Template variables `{{.SpawnIdiom}}` and `{{.WorkflowLang}}`.
    - `<!-- ws:hosted-only:start -->` ... `<!-- ws:hosted-only:end -->` containing `current discovery advertises`, `{{.McpNamespace}}/agent.spawn_playbook(`, and wording matching `capability\s+miss`; keep `{{.McpNamespace}}/playbook.render` outside that block (`agents-plugin-wsflow/tests/test_skill_dispatch_contracts.py#L256-L277`).
    - `ticket-section.md`'s `<!-- ws:override:TicketQueueWhiteboard -->` ... `<!-- ws:/override:TicketQueueWhiteboard -->` pair (`agents-plugin-tool/internal/mcp/ticket_review_text_test.go#L90-L149`).
    - Exact `## Route Facts` 11-row schema and allowed plain-text values, currently defined in `agents-plugin-wsflow/rsrc/ticket-fact-populator/ticket-fact-populator.md#L77-L106`, to be absorbed by the handler.
  - `agents-plugin-wsflow/rsrc/ticket-reviewer-design/ticket-reviewer-design.md`:
    - `<!-- ws:native-only:start -->` ... `<!-- ws:native-only:end -->` model/effort table and exact phrase `"dispatch a read-only explorer."`.
    - Template variables `{{.RoleModel}}` and `{{.ExploreAgent}}`.
    - All 8 design checklist items (including selective `ready/` pagination handling `related` as `Record<string, string>`, `parent:` epic check, single batched commit-only `rationale.query` for `## Prior Decisions`, `blocked-by:` advisory, unacknowledged reversal check, guard-cost advisory), severity heuristics, and batch/delta review boundaries.
  - `agents-plugin-wsflow/rsrc/ticket-fact-populator/ticket-fact-populator.md`:
    - Frontmatter preserving `kind: render`, `delegates: false`, `role: delegate`, `tier: medium`, `tier-role: ticket-fact-populator`, `tier-parent: review:*`.

## Invariants preserved across all operations:

  - Sole ticket writer: never edits `.done/` or `.dropped/`; preserves `### Result`, frozen phase plan text, `#### Edition`, confirmed decisions, and phase goals.
  - Never stamps a `skipped` stage or unreviewed body.
  - Reviewer `missing` issues always require a lead round regardless of class; lead never edits tickets directly.
  - Batch blocking coherence holds all moves while marking only `affected_stems` blocked.
  - `revise` remains design-stage only at worker tier +1 (clamped `xlarge`); if gate resolves `skipped`, spawns `ticket-reviewer-design:<size>` and stamps nothing.
  - `awaiting-confirmation` here is strictly the `ticket-handler` report status; do not touch whiteboard topic state definitions.
  - Reuse only clean/resolved verdicts. When design is `skipped`, stamp `stage: "completeness"` only; never pass a retained design verdict to `combined`. Check superseding results immediately before both explicit-confirm and auto-proceed transitions into Step 6; changed outcomes invalidate stamps/authorization and resume review.
  - Preserve absorbed `rationale.query` bounds (`limit: 12`, `exclude_stem`, at most six calls including continuations; `7cab239240`, `827114ad14`), root-lead-only `git.commit` `followups` omission with `follow_ups:` relay (`c093d86e8f`), and `.done` status matching (`cb2e16615e`).
  - Keep the confirmed three-Go-guidance-string scope. Residual populator wording in `playbook_overrides.go` and `config_tuning_catalog.go` remains outside this ticket; existing knob-off semantics continue to govern every announced/technical item. Leave legacy `ticket_review_text.go` unchanged.

## Obsolete code/prose to retire in this ticket:

  - Standalone 150-line `ticket-fact-populator.md` body (replaced by the ~22-line T0 1-minor alias; full file removal is deferred to the next minor release after the 1-minor deprecation window).
  - Child `ticket-fact-populator` spawn + diff-audit/revert loop inside `ticket-handler.md`.
  - Retired `## Doctrine` sections in `ticket-reviewer-design.md` and `ticket-reviewer-completeness.md`.

## Prior Decisions

- 261222-feat-reviewer-guard-cost-and-silent-failure-rubric (2026-12-23, commit): "Preserved verbatim owner-approved prose per (6640)=ok for code-reviewer.md and code-review-correctness.md, and thin advisory Checklist 8 per (6624)=b for ticket-reviewer-design.md." — bearing: constrains
- 261215-bug-ticket-reviewer-design-child-wait-and-handler-supersede (2026-12-16, commit): "Removed the redundant opening read-only prohibition in ticket-reviewer-design.md (covered by Constraints)" — bearing: constrains
- fa5618c015 (2026-12-16, commit): "Each playbook is rendered independently. Link the handler to Batch design review and the reviewer to Batch review boundary so superseding a result keeps the original delta rules in force." — bearing: constrains
- 3254be9c9a (2026-12-10, commit): "Keep the owner-approved task, constraints, stops, and reports while reducing repeated procedure text" — bearing: constrains
- d4050ea90a (2026-12-04, commit): "Fact populator stalled twice without edits; Route Facts and Prior Decisions written by the handler from source verification." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names six workflow resources, manifest.json, three Go guidance files, existing contract tests, and harness-wording goldens. |
| scope.surface | cross-module | ticket-handler, ticket-reviewer-design, lead ticket/run sections, and MCP/wsdoc advisories share dispatch and report contracts. |
| scope.new_public_symbol | no | No new Go symbol or MCP tool; populate-facts extends the existing handler operation vocabulary. |
| scope.new_type_contract | yes | Phase 1 adds populate-facts input semantics, neutral Evidence and self_audit report fields, and conditional confirmation across playbooks; no Go signature or store-schema change. |
| scope.test_surface | existing | agents-plugin-wsflow/tests/test_skill_dispatch_contracts.py; agents-plugin-tool/internal/mcp/tickets_sage_test.go; agents-plugin-tool/internal/mcp/playbook_harness_golden_test.go; agents-plugin-tool/internal/wsdoc/tickets_verify_test.go. |
| complexity.reuse_points | confirmed | Existing combined stamp: agents-plugin-tool/internal/wsdoc/tickets_sage.go#L553-L557; deprecated alias precedent: agents-plugin-wsflow/rsrc/implementer/implementer.md; asset generator: agents-plugin-tool/scripts/generate-package-assets.py. |
| complexity.side_effect_risk | moderate | Conditional confirmation and sole-writer ownership change when promotion edits, moves, and commits occur; Go edits remain guidance-only. |
| risk.correctness | high | Reusing verdicts while changing body digests and confirmation gates must preserve latest-result and batch-delta validity; ticket-handler.md#L154-L179 and #L193-L212. |
| risk.fit | moderate | Neutral grounding and independent critique must remain distinct while six shipped workflow files are compressed under confirmed (6915); binding anchor ai-docs/tickets/idea/260909-research-ws-refoundation-evidence-audit.md#L144-L165 preserves independent review while bounding stops. |
| risk.test | moderate | Existing dispatch and render goldens pin text and markers but cannot alone prove judgment equivalence after prose compression. |
| risk.security_or_contract | moderate | Shipped alias authority, delegated review boundaries, stamps and commit authorization change prose contracts; preserve legacy leaf identity and T0 runtime/store compatibility. |

## Phases

### Phase 1: Unify ticket-handler orchestration, add T0 fact-populator alias, enforce design-reviewer boundary, and compress playbooks

1. **Rewrite the 4 core playbooks in telegraphic style with strict role boundaries:**
   - `agents-plugin-wsflow/rsrc/ticket-fact-populator/ticket-fact-populator.md`: convert to a ~22-line deprecated T0 1-minor thin alias retaining `kind: render`, `delegates: false`, `role: delegate`, `tier: medium`, `tier-role: ticket-fact-populator`, `tier-parent: review:*`; instruct callers/runners to call `{{.McpNamespace}}/playbook.read(name: "ticket-handler")` and execute only `populate-facts` inline with zero child spawns, editing only the assigned ticket(s), committing only if a commit branch was supplied, and reporting in `populate-facts` shape.
   - `agents-plugin-wsflow/rsrc/ticket-handler/ticket-handler.md`: absorb `populate-facts` (4th operation alongside `promote`, `epic-review`, `revise`); replace child `ticket-fact-populator` spawn with parallel read-only `explore` (`explore:small` / `explore:medium` for cross-module) and direct single-writer edits; build a strictly neutral raw `Evidence:` bundle (no design opinions); under `sage_review_design: off` (`skipped`), run only the bounded factual & surface consistency self-check (no design-coherence / root-cause-vs-duct-tape critique duplication) keeping `sage-review-design: skipped` and reporting `self_audit:`; hand `Evidence:` to `ticket-reviewer-design` on single/batch dispatches; implement slim selective re-review with retained verdicts + `tickets.sage_stamp(stage: "combined", ...)`; make Step 5 `awaiting-confirmation` conditional (cheap default auto-proceed to Step 6 on factual/mechanical/auto-confirmed-only edits); preserve both `ws:override` blocks, template variables, and all safety invariants.
   - `agents-plugin-wsflow/rsrc/ticket-reviewer-design/ticket-reviewer-design.md`: clarify exclusive ownership of independent fresh-implementer design critique; accept optional `Evidence:` from Ground explicitly as untrusted pointers to spot-check (open cited anchors directly first; cheap default zero `explore` spawns when anchors + direct reads suffice; escalate to independent read-only `explore` on thin, one-sided, unverified, or suspicious claims); remove retired `## Doctrine` (fold 1-sentence intent into intro); compress to telegraphic prose while preserving `native-only` model/effort table, `"dispatch a read-only explorer."`, template variables, all 8 checklist checks, heuristics, and batch/delta boundaries.
   - `agents-plugin-wsflow/rsrc/ticket-reviewer-completeness/ticket-reviewer-completeness.md`: remove retired `## Doctrine` (fold into intro), trim redundant read-only phrasing, and preserve checklist, heuristics, and output contract (`verdict`, `sufficiency`, `issues` with `resolution: <autonomous|missing>`).
   - Publish the exact `populate-facts` report contract in the handler for both entry paths: existing handler `status:` / `tickets:` / optional `commit:` plus the populator's `edited:`, `corrections:`, `decision_gaps:`, `unverified:`, `relations:`, `prior_contradictions:`, `omitted:`, and the neutral `Evidence:` bundle. Preserve count/list semantics (`ticket-fact-populator.md#L118-L150`), report open choices as `decisions`, and emit `done` only when the requested grounding and optional branch commit are complete. The deprecated leaf alias executes bounded direct searches inline with zero child spawns even if reading the handler appends delegation guidance; define that leaf entry path explicitly.
2. **Update lead manual sections (`ticket-section.md`, `run-section.md`):**
   - `agents-plugin-wsflow/rsrc/ticket-section.md` (canonical flat resource; `agents-plugin-wsflow/tests/test_skill_dispatch_contracts.py#L68-L101`): add `populate-facts` to the handler operation heading/bullets, mark `awaiting-confirmation` as conditional, and include `changes:` / `self_audit:` / `follow_ups:` in the `done` relay.
   - `agents-plugin-wsflow/rsrc/run-section.md#L11`: switch Spawn step 1 missing/incomplete Route Facts recovery from `ticket-fact-populator` to `ticket-handler` (`populate-facts` mode, `authority: "workdir-write"`), passing the commit branch so the handler owns the grounding commit before Run re-queries.
3. **Update Go advisory strings, manifests, generated assets, and tests (T0 non-breaking):**
   - Update the 3 Go guidance/advisory strings referencing `ticket-fact-populator` to point callers at `ticket-handler` (`populate-facts` mode) in `agents-plugin-tool/internal/mcp/server_tickets.go`, `agents-plugin-tool/internal/mcp/implement_resolver.go`, and `agents-plugin-tool/internal/wsdoc/tickets_verify.go#L218`, plus their companion Go string assertions.
   - Update `agents-plugin-wsflow/rsrc/manifest.json` metadata/descriptions as needed and regenerate package assets via `python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest`, then `python3 agents-plugin-tool/scripts/generate-package-assets.py` (verify with `--check`; `ai-docs/manuals/wsflow-mirroring.md#L70-L78`).
   - Update contract tests and harness-wording goldens (`test_skill_dispatch_contracts.py`, Go render/override/harness golden tests) to match the updated prose and `ticket-handler` `populate-facts` dispatch while keeping `ticket-fact-populator` alias resolution tested.
4. **Verification:**
   - Perform one independent fresh-reader audit per changed playbook before landing (`skill-authoring.md#L134-L153`); include alias zero-spawn behavior, skipped design stamping, clean retained verdicts, and superseding-result invalidation before auto-proceed as review scenarios.
   - Regenerate and inspect the nine affected harness-wording goldens (`{claude,codex,pi}-{render-ticket-reviewer-design,read-lead-run,workflow-manual}.golden`) via `WS_REGEN_HARNESS_WORDING_GOLDEN=1`, then rerun with regeneration disabled.
   - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`
   - `python3 agents-plugin-tool/scripts/generate-package-assets.py --inventory`
   - Run Python skill/dispatch/mirroring contract test suite (including `test_skill_dispatch_contracts.py`)
   - Run Go tests across `internal/mcp` (ticket review text, `tickets_verify`, `implement_resolver`, `server_tickets`, playbook render/override/harness goldens), `internal/wsdoc`, and `internal/wstestutil` static guards (`TestTestwaitRatchet`, `TestWindowsTestStaticGuards`)
   - Verify shipped-surface boundary (0 `devenv`-only terms in changed shipped files) and confirm `ticket-fact-populator` alias still renders cleanly with `delegates: false` and `tier-role: ticket-fact-populator`.

### Result (c5701a561a) - 2026-12-24

- Landed the sole-writer `ticket-handler` with four operations, neutral `Evidence:`, shared `populate-facts` reporting, bounded factual self-audit when design is skipped, selective clean-verdict reuse, and conditional confirmation. Superseding complete results invalidate both explicit-confirm and auto-proceed authority. The elevated `revise` design/no-stamp exception remains explicit.
- Retained the T0 deprecated `ticket-fact-populator` leaf alias: inline grounding, zero child spawns, and optional commit only with a caller-supplied named Git branch. Run now dispatches the handler with that branch. Preserved the 11-row Route Facts schema, bounded rationale queries, override/dispatch markers, frozen-phase rules, and independent design critique.
- Updated exactly three production Go guidance strings; no runtime logic, MCP schema, or store changes. Synchronized the two changed playbook descriptions across all 11 locale tables, regenerated the six manifest hashes and nine affected harness-wording goldens, and updated companion contract tests. Re-pinned the raw assembled-manual fixture after proving the original fixture passes on a read-only base archive.
- First complete reviewable candidate: `c5701a561a`; final substantive candidate after the fit repair: `3c3a19687c9b2d759cc2b24063aa4d4508146138`. Full independent four-lens `:large` review covered `e47d0d086a788bb81cd9416095007963dee247d1..3c3a19687c9b2d759cc2b24063aa4d4508146138` in two rounds (Round 2 limited to finding closure and repair regressions). Correctness, fit, test, and performance are clean; independent same-daemon receipts are recorded for the final range. No escalation or unresolved findings.
- Verification: `python3 -m unittest discover agents-plugin-wsflow/tests`: 273 run, 268 passed, five platform/external-fixture skips; generator unit tests: 18/18 passed. Integrated Go checks: MCP 142 passed; wsdoc 300 passed/one environment skip; wsrsrc 121 passed/two opt-in generator skips; wstestutil 55 passed, including `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`. The repaired locale package passed in full; both tier-role checks, the changed Python test in isolation, and all 33 dispatch tests passed. Both static guards and full Python discovery were repeated after the repair. `go vet` passed for mcp, wsdoc, wsrsrc, wstestutil, and wsi18n. Zero warnings.
- Package verification: manifest regeneration, normal asset generation, `--check`, and `--inventory` passed (120 embedded inputs, 97 resource manifest files). All nine affected goldens were regenerated, inspected against source, and passed without regeneration; six other snapshots stayed unchanged. Shipped-surface neutrality and alias rendering/leaf identity passed. All six changed playbooks received separate target-only fresh-reader audits; validated findings were repaired.
- Decisions: preserve schema/report/safety clarity over the approximate compression target (6,935 to 5,744 words, -17.2% overall; core 4,685 to 3,628, -22.6%). Kept the legacy override/catalog/review-text wording explicitly excluded by the plan. The ticket's `RoleModel` pointer refers to an existing frontmatter declaration, not a body placeholder; preserved that source behavior.
- Omitted: unfiltered backend race, frontend/browser, release, benchmark, and daemon-reload suites were outside this advisory/prose/fixture surface. Generated embedded assets are intentionally gitignored; canonical sources and manifest are committed. No merge or push was performed.
