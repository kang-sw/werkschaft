# Ticket Conventions

Canonical reference for ticket structure, meaning, naming, and lifecycle.

## Path & Naming

- Path: `ai-docs/tickets/<status>/YYMMDD-<category>-<name>.md` (`YYMMDD` is
  creation date; never changes on move).
- Categories: actionable (`feat` capability/behavior, `bug` fix vs intent,
  `refactor` internal restructure preserving behavior, `chore`
  maintenance/tooling) and non-actionable (`research`, `epic`).
- Reference tickets by **stem only** (e.g., `260115-feat-foo-bar`), never path.
- Stems are immutable absolute references (`git log --grep`). If a ticket's
  concept changes fundamentally, create a new ticket absorbing it and move the
  old one to `.dropped/`.

## Status Flow & Sage Review

- Status is directory-based only (`idea/` → `todo/` → `ready/` → `.done/` or
  `.dropped/`); never duplicate status in frontmatter.
- `idea/` holds exploratory/underspecified items; `todo/` accepted backlog;
  `ready/` actionable tickets whose prerequisites are ready or done; `.done/`
  and `.dropped/` completed and abandoned items (add `completed:` date on
  `.done/`).
- Discover active work via `tickets.query`/`project_tree`, not a cached index.
  Move tickets via `tickets.move(stem, to)` or `tickets.close(stem, status)`
  (native `git mv` only if MCP tools are unavailable).
- Actionable `todo/` drafting is ungated. Before `ready/`, populate checkable
  facts and complete design + completeness Sage reviews on the populated body.
  Narrow exception: a trivial `todo/` or `ready/` ticket (1–2 files, no open
  decisions, new structure, or design/compatibility risk) may use delegate-and-close
  without `ready/` promotion.
- Epics and research tickets never enter `ready/`. Research is ungated; epic
  review is design-only and lead-judgment-invoked when cross-child design drifts
  materially (populate facts first).
- Per-stage frontmatter review posture: `pending` (use default), `skipped`,
  `blocked` (unresolved findings), `recommended` (ask first), `required`,
  `completed`.

## Epic Tickets

An epic decomposes one outcome into child tickets and owns cross-child
invariants:
- Use `parent:` for hierarchy, `related:` for soft links, and optional
  `blocked-by:` for hard landing prerequisites (`<stem>` requires `.done/`;
  `<stem>#<phaseN>` requires that phase's `### Result`). Checked live at
  promotion (prereq in `ready/` or `.done/`) and dispatch (prereq landed); omit
  when none.
- Epics carry scope, cross-child invariants, and closure conditions only — no
  implementation phases. Move implementation detail to child tickets (which may
  hold multiple sequential phases) and extended deliberation to `research`
  tickets.

## Research Tickets

Ungated, no phases, freeform topic sections. Use `## Outcome Ledger` to separate
investigation output from child authority:

```markdown
## Outcome Ledger

### Verified Findings
<!-- Evidence-backed observations. These may support later tickets but do not choose behavior. -->

### Confirmed Decisions
<!-- Normative choices explicitly confirmed by the user. -->

### Proposals
<!-- Unconfirmed candidates. Never treat these as actionable authority. -->

### Open Questions
<!-- Unresolved choices that require further investigation or user input. -->

### Rejected Alternatives
<!-- Alternatives explicitly rejected, with the reason when useful. -->
```

For actionable derivation, only `Verified Findings` supply evidence and
`Confirmed Decisions` supply contract; `Proposals`, `Open Questions`, and
unlisted narrative never become child authority. When absent, ask whether to add
the ledger or settle decisions via the Open Decision Queue.

## Phases & Results

- A phase (`### Phase N: <title>`) is a bounded, reviewable behavior slice
  stating intended behavior, deferred scope, and verification boundary. Note
  inter-phase dependencies explicitly.
- Phase numbers are sequential and **stable** — mark dropped phases `[dropped]`,
  never renumber.
- Plan text before a phase's first `### Result` freezes once that Result is
  written (unimplemented phases remain editable).
- `### Result (<short-hash>) - YYYY-MM-DD` cites the commit that first made the
  phase reviewable on its branch (or merge commit if already merged). Record
  deltas, deviations, verification evidence, unresolved findings, and deferred
  follow-ups without restating the plan.
- Later passes on a completed phase append `#### Edition (<short-hash>) - YYYY-MM-DD`
  under its Result area; prior Result and Edition entries remain frozen.

## Content & Language

- Record judgment implementation cannot re-derive: chosen alternative, why
  others lost, agreed interfaces, and deliberately untouched scope.
- Link approved text mockups (HTML/SVG) at tracked
  `ai-docs/assets/mockups/YYMMDD/<topic name>/` rather than copying; binary
  references keep tracked `<ticket root>/assets/<stem>/` (prefer text forms).
- Point at code by the search that finds it; `file:line` is claim evidence, not
  an edit target.
- Frontmatter `title:` uses `workflow.lang` when set, else English; the rest of
  the ticket stays English.
