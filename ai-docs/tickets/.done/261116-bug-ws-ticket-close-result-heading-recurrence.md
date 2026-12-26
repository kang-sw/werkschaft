---
title: "중첩된 phase 결과에 대해 tickets.close가 여전히 Result 누락 경고를 내는 문제"
related:
  260917-bug-ticket-close-checker-result-heading-level-drift: "closed predecessor; fresh recurrence, not an edit to its historical resolution"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 25e6cd663f9758b4
sage-review-completeness-reviewed: 25e6cd663f9758b4
promoted: 2026-12-26
completed: 2026-12-26
---

# tickets.close still warns about missing Result for nested phase outcomes

## Background

Dogfood finding #6, 2026-11-16. `tickets.close` warns `no ### Result` even when
the ticket has `#### Result` sections under its phases. The heading-level mismatch
produces a false unresolved-phase advisory from the caller's perspective.
The exact incident ticket/close output was not supplied; recover it before
claiming a new checker regression.

The closed predecessor records the same symptom and a 2026-11-08 resolution:
worker and verifier both use `### Result`. Today's ticket conventions also name
`### Result`. A nested heading is therefore evidence of producer/checker drift
or historical input, not authority to silently change the canonical heading.

## Reproduction

Use isolated ticket fixtures with `### Phase 1` followed by `#### Result`, then
compare `### Result`, a genuinely missing Result, fenced heading examples, and
multiple phases. Trace the exact authoring producer and close warning path.
Do not close a real unrelated ticket merely to collect the warning.

## Grounded Findings (2026-12-26, develop a8df92571a)

- Incident recovered: `261116-feat-ws-worktree-release-guard` (`.done/`). Its
  Phase 1 outcome was written as a bare `#### Result` by hand in commit
  `b4c59b0017` (2026-11-16, "docs(ticket): record worktree release guard Phase
  1 result", Claude Sonnet 5.5 lead session) and closed in `8902674d83`.
  Runtime version is not recorded in either commit.
- Current producers are already canonical: `tickets.template` emits
  `### Result (<short-hash>) - YYYY-MM-DD`
  (agents-plugin-tool/internal/wsdoc/tickets_template.go#L35), as do
  `executor-wrapup.md`, `worker-stop-protocol.md`, and `ticket-worker.md`
  under `agents-plugin-wsflow/rsrc/`. No shipped producer emits `#### Result`
  (search `#### Result` over agents-plugin-tool, agents-plugin-wsflow,
  ai-docs/manuals, AGENTS.md: no hits).
- Three independent `### Result` line scans with divergent rules:
  - `ticketPhases` (agents-plugin-tool/internal/wsdoc/tickets_parse.go#L405-L424):
    prefix `### Result` sets `TicketPhase.ResultPresent`; no fence or quote
    skipping. Feeds `TicketInfo.ResultPresent`, `UnresolvedPhases`
    (tickets_parse.go#L124-L128), the `blocked-by` phase gate via
    `phaseResultPresent`/`edgeLanded` (tickets_deps.go#L106-L163), the ticket
    map (tickets_map.go#L646-L650), and `tickets.query` text flags
    (internal/mcp/server_tickets.go#L610).
  - `ticketUnresolvedPhaseWarning` (tickets_verify.go#L247-L288): the
    `tickets.close` tip (tickets_mutate.go#L198-L206) and the `.done`/`.dropped`
    `unresolved-phases` verify warning (tickets_verify.go#L204-L211); no fence
    or quote skipping; message `closed with unresolved phase heading(s) (no ###
    Result before close)`.
  - `ticketPhaseHeadingProblems` (tickets_verify.go#L309-L350): hard
    `phase-result-heading` finding on malformed `### Result`; skips `>` quotes
    and CommonMark fences via `markdownFence`; does not look at `#### Result`.
- `#### Result` misses all three because the trimmed line starts with `####`,
  not `### Result`.
- Board impact scan (all `ai-docs/tickets/**`): adding fence/quote skipping to
  the completion scan changes zero phase verdicts; ending phase scope at an
  `## ` heading would flip 19 `.done`/`.dropped` phases to unresolved (so the
  phase scope stays "until next `### Phase ` or EOF"); six `.done` tickets
  carry `#### Result` lines (`261116-feat-ws-worktree-release-guard`,
  `260915-bug-windows-exec-abort-tempdir-cleanup-flake`,
  `260529-refactor-rename-reference-discovery`,
  `260702-feat-enter-implement-policy-feedback`,
  `260917-bug-exec-mcp-windows-test-timing-margin-flake`,
  `261124-bug-ws-0520-release-gate-last-blockers`), all in `.done/`, so whole-
  and phase-scoped `blocked-by` edges already land via `.done` status.
- Unchanged consumers that also read only `### Result` (kept as-is, see
  Constraints): `stripTicketResultSections` (tickets_sage_freshness.go#L309-L374),
  `wsrationale` `resultHeadingRE` (internal/wsrationale/tickets.go#L40),
  `wsgit` diff detection (internal/wsgit/git_ticket_changes.go#L164), and the
  instruction text at internal/mcp/session_state.go#L550 (canonical wording,
  no parser).

## Candidate fix directions

- Align the emitting worker/template with the current canonical heading if it
  still writes nested results.
- Consider tolerant recognition of historical nested results, with clear phase
  association, if that compatibility is desired.
- Share heading recognition between close/verify/query paths rather than letting
  their completion judgments drift.

## Decisions

Compatibility tier: **n/a** for detection/authoring consistency with unchanged
MCP arguments and ticket format. A deliberate change to persisted ticket
semantics or cross-version completion gates needs a concrete tier assessment
before readiness. This ticket does not choose a new canonical heading.

- (8700) One shared phase/Result scanner in `internal/wsdoc` replaces the
  per-site prefix scans in `ticketPhases` and `ticketUnresolvedPhaseWarning`.
  It skips `>`-quoted lines and CommonMark fenced blocks exactly as
  `ticketPhaseHeadingProblems` does (reuse `markdownFence`), associates a
  Result line with the most recent `### Phase ` heading until the next
  `### Phase ` heading or EOF (unchanged scope), keeps the lenient prefix match
  for canonical `### Result` (format strictness stays in
  `ticketPhaseHeadingProblems`), and reports per phase: heading, `[dropped]`
  flag, canonical-Result presence, and nested `#### Result` line numbers.
  Rejected: patching each prefix check in place - that is how close, verify,
  and query drifted apart.
- (8701) Recognition stays strict: only `### Result` resolves a phase for
  `ResultPresent`, `UnresolvedPhases`, the `blocked-by` phase gate, dispatch,
  the ticket map, and the close/verify unresolved-phase judgment. A nested
  `#### Result` never resolves a phase. Rejected: tolerant recognition of
  `#### Result` - it changes completion and dependency-gate semantics for
  non-canonical input (which this ticket's tier n/a excludes) and silently
  legitimizes producer drift, while no current producer emits h4.
- (8702) Nested-heading diagnostic replaces the false generic advisory: when an
  unresolved, non-`[dropped]` phase carries one or more `#### Result` lines, the
  `tickets.close` tip and the `.done`/`.dropped` `unresolved-phases` warning
  name that phase with a neutral "nested `#### Result` at line N is not a
  canonical `### Result`" clause instead of the plain "no `### Result`"
  listing. Only the `tickets.close` tip adds the repair hint (promote it to
  `### Result (<short-hash>) - YYYY-MM-DD` before committing the close); the
  verify warning carries no rewrite advice because `.done`/`.dropped` tickets
  are not rewritten. Phases without any Result keep the existing wording. Both
  stay soft (warning/tip), never hard findings.
  Rejected: a new hard `phase-result-heading` finding for `#### Result` - it
  would newly veto commits that touch the six historical `.done` tickets
  (e.g. `261124-bug-ws-0520-release-gate-last-blockers`'s `#### Result (4a)`
  sub-phase results), a commit-gate change outside tier n/a.

## Constraints

- `### Result (<short-hash>) - YYYY-MM-DD` stays the only canonical heading;
  no producer, template, playbook, convention, or AGENTS.md text changes.
- Never rewrite `.done/` or `.dropped/` tickets (including the six carrying
  `#### Result`); test with isolated fixtures only.
- Out of scope (deliberately untouched): sage freshness stripping
  (`stripTicketResultSections`), `wsrationale` Result section extraction,
  `wsgit` `+### Result` diff detection, and `ticketPhaseHeadingProblems`'
  hard-finding rules. Their strict `### Result` reading already agrees with
  (8701).
- Phase scope boundary is unchanged (next `### Phase ` or EOF); do not end it
  at `## ` headings (board scan: 19 historical phases would flip).
- No MCP argument, response-field, or ticket-format change; only the advisory
  text for the nested case is new.

## Prior Decisions

- f3748b0991 (2026-07-23, commit): "The scan predicate lives once in tickets_verify.go and is called from both tickets.close (tickets_mutate.go) and tickets.verify's .done/ .dropped branch, so the Phase/Result heading definition has a s[ingle source]" — bearing: supports
- 6c807bb809 (2026-11-15, commit): "This corrects heading well-formedness only, not phase-text immutability; real Phase/Result/Edition validation and unresolved-phase warnings remain unchanged." — bearing: constrains
- 260917-bug-ticket-close-checker-result-heading-level-drift (2026-11-08, Resolution): "Fixed: ticket-worker.md and tickets_verify.go both use ### Result." — bearing: supports
- tickets_verify.go doc comment on ticketPhaseHeadingProblems (in-code, 040dda624f 2026-12-24 split): "ticketPhases itself is left untouched so its existing lenient callers (ticket listing) are undisturbed" — bearing: constrains
- 04aad5e42f (2026-09-10, commit): "Kept a dated Result heading for compatibility with the installed commit verifier's previously captured phase-result-heading mismatch." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdoc/tickets_parse.go, tickets_verify.go, plus wsdoc tests |
| scope.surface | internal | unexported ticketPhases and ticketUnresolvedPhaseWarning; tickets.close tip and verify warning text only |
| scope.new_public_symbol | no | new scanner is unexported inside package wsdoc |
| scope.new_type_contract | no | TicketPhase and TicketInfo fields unchanged; scanner result type is unexported |
| scope.test_surface | existing | wsdoc/tickets_verify_test.go TestTicketVerifyUnresolvedPhaseIsSoftWarnOnly, wsdoc/tickets_test.go ResultPresent cases, mcp/tickets_mutate_stdio_test.go TestServeStdioTicketsCloseUnresolvedPhaseStatesSoftWarnNextInstruction |
| complexity.reuse_points | confirmed | markdownFence in tickets_parse.go and fence/quote loop in ticketPhaseHeadingProblems tickets_verify.go#L317-L350 |
| complexity.side_effect_risk | moderate | ticketPhases feeds blocked-by phase gate, dispatch, query, ticket map; board scan shows zero verdict change from fence/quote skipping |
| risk.correctness | moderate | phase association across multiple phases, dropped phases, and fenced examples must match existing verdicts |
| risk.fit | low | consolidates three existing scans in one package; canonical heading unchanged |
| risk.test | low | pure string-parsing functions with existing unit and stdio tests; isolated fixtures |
| risk.security_or_contract | low | no MCP argument or field change; soft advisory text only; tier n/a |

## Phases

### Phase 1: Reconcile result production and completion detection

Recover the incident, compare the predecessor fix with current producers and
consumers, settle historical-heading treatment, and implement the smallest
consistent correction. Future verification covers both heading levels, actual
missing results, phase boundaries, fenced text, and close/verify/query agreement.
Preserve historical Result/Edition entries. No tests or close mutations are
performed during this docs capture.

Implementation (per (8700)-(8702)):

- Add the shared unexported scanner in `internal/wsdoc` and route
  `ticketPhases` and `ticketUnresolvedPhaseWarning` through it; update the
  `ticketPhaseHeadingProblems` doc comment so it no longer claims
  `ticketPhases` is fence-unaware.
- Emit the nested-heading clause from (8702) in the unresolved-phase message
  (shared by `tickets.close` and verify).
- Producers need no change (Grounded Findings).

Verification (`go test ./internal/wsdoc/ -run` on touched tests plus the
`internal/mcp` close stdio test by `-run '^TestServeStdioTicketsClose'`; no
`-race` needed, no concurrency touched):

- Fixture `### Phase 1` + `#### Result`: unresolved in `ticketPhases`
  (`ResultPresent` false, listed in `UnresolvedPhases`) and the close/verify
  message names the nested heading line.
- `### Result` resolves; a phase with no Result keeps the plain wording;
  `[dropped]` phases are never listed.
- Multiple phases: a `#### Result` or `### Result` under Phase 2 never resolves
  Phase 1.
- `### Result` and `#### Result` inside fenced blocks or `>` quotes neither
  resolve a phase nor trigger the nested clause.
- Unclosed fence: every later `### Phase`/`### Result` line is hidden (same as
  `ticketPhaseHeadingProblems`); assert the resulting verdict (a phase whose
  only Result sits after the unclosed opener stays unresolved and is reported,
  never silently resolved).
- The verify warning for a `.done` fixture with `#### Result` carries the
  neutral clause without the promotion hint; the close tip carries the hint.
- Agreement test: for the same fixture set, `ticketPhases` unresolved headings
  minus `[dropped]` phases equal the phases listed by
  `ticketUnresolvedPhaseWarning` (`UnresolvedPhases` keeps listing `[dropped]`
  phases as today; only the warning excludes them).
- Existing tests listed in Route Facts stay green.

### Result (1b5614b501) - 2026-12-26

Landed shared fence/quote-aware `scanTicketPhases` (wsdoc/tickets_parse.go); `ticketPhases` and `ticketUnresolvedPhaseWarning(raw, repairHint)` route through it. Nested `#### Result` stays unresolved and is named with line numbers; the `tickets.close` tip adds the promotion hint, the verify warning does not. Strict `### Result` recognition and phase scope unchanged; no producer changes.

Verification: `go vet ./internal/wsdoc`, `go test ./internal/wsdoc`, `go test ./internal/mcp -run '^TestServeStdioTicketsClose'` all ok; new tests in tickets_phase_scan_test.go. Lite review (range 6f52372caf..1b5614b501): clean. The performance lens was not run (large tier refused under medium cap).
