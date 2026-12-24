# Workflow Guide

This guide is copied to `ai-docs/WORKFLOW.md` by bootstrap so a contributor
can follow the project workflow when plugin skills or MCP tools are not
available. It is an explanation and manual fallback only: editing this file does
not change MCP parser behavior, plugin/runtime semantics, ticket status logic,
or any other machine contract.

When this guide and installed plugin tooling disagree, treat the installed plugin,
runtime, and bundled conventions as canonical. Update the upstream bootstrap
template rather than relying on a project-local guide override.

## Authority Files

- `AGENTS.md` is the canonical root workflow context for AI agents and automation.
  Its `## Workflow` section may declare `### Binding Anchor` (the pinned
  authority for a task), `### Review Policy` (including the optional
  `full-suite:` verification setting), `### Approval Protocol`, and
  `### Implementation Conventions`. The generic `## Code Standards` section is
  retired; keep only concrete project rules, as one-line rules in `AGENTS.md` or
  path-scoped manuals.
- `CLAUDE.md`, when present, should contain only `@AGENTS.md`.
- `ai-docs/WORKFLOW.md` is this pinned guide for plugin-less work. Keep root
  context short; put durable project orientation in `AGENTS.md`'s
  `## Project Orientation` section, procedures in `ai-docs/manuals/`, volatile
  session context in the `repo` note layer, and workflow-system changes in
  upstream tooling.

## `ai-docs/` Layout

- `AGENTS.md`'s `## Project Orientation` section is the every-session
  orientation: repo identity, project map/topology, and canonical flows. Keep
  it compact; route deep detail to `ai-docs/manuals/`.
- `manuals/` stores procedures, how-to content, and path-scoped conventions,
  one file per topic with a `summary:` frontmatter line describing when it
  applies; a `*.local.md` sibling (gitignored) holds machine-local procedure
  content such as credentials, IPs, hostnames, or host-specific runbooks.
- `ws-notes/` is the git-tracked `repo` note layer, one file per key. It holds
  volatile or tracked session context; prune stale entries as the project
  advances.
- `tickets/` stores work by status directory: `idea/`, `todo/`, `ready/`,
  `.done/`, and `.dropped/`. `tickets/assets/<stem>/` holds binary reference
  assets for a ticket.
- `assets/mockups/YYMMDD/<topic name>/` holds approved text mockups (HTML/SVG)
  that tickets link instead of copying.
- `ref/` stores static references and non-derivable external facts that are
  not active workflow state.
- `.deps/` holds cached dependency API documentation, when the project keeps it.
- `.plans/` holds optional local scratch plans; do not rely on it as record.
- `.old/` stores tracked archive material kept only as possible future
  reference and hidden from default listings.
- `WORKFLOW.md` is this human-readable fallback guide.

## Tickets

- Path: `ai-docs/tickets/<status>/YYMMDD-<category>-<name>.md`. The date is the
  creation date and never changes on move. Categories are `feat`, `bug`,
  `refactor`, `chore` (actionable) and `research`, `epic` (not actionable).
- Reference tickets by stem, never by path; stems stay stable when tickets move
  between status directories. If a ticket's concept changes fundamentally,
  create a new ticket that absorbs it and drop the old one.
- Status is the directory only; never duplicate it in frontmatter.
  `idea/` is rough intake, `todo/` is accepted backlog, `ready/` holds
  actionable tickets whose prerequisites are ready or done, `.done/` holds
  completed work, and `.dropped/` holds abandoned work.
- Frontmatter: `title:` uses `workflow.lang` when set, otherwise English; the
  body and H1 stay English. Optional fields are `blocked-by:` (hard landing
  prerequisites: `<stem>` needs `.done/`, `<stem>#<phaseN>` needs that phase's
  `### Result`; checked at `ready/` promotion and again at dispatch),
  `parent:`, `related:`, and `completed:` (date, on `.done/`
  tickets). Review posture fields `sage-review-design` and
  `sage-review-completeness` take `pending`, `skipped`, `blocked`,
  `recommended`, `required`, or `completed`.
- Ordinary actionable `todo/` creation and editing are ungated. At `ready/`
  promotion, populate checkable facts, then run design and completeness review
  against that populated body. A trivial `todo/` or `ready/` ticket (one or two
  files, no open decisions, new structure, or compatibility risk) may be
  delegated and closed without `ready/` promotion.
- A `ready/` ticket carries `## Route Facts`: a table of facts using the
  `scope.*`, `complexity.*`, and `risk.*` keys, each with evidence. Workers
  route from it and stop when it is missing.
- `## Open Decision Queue` lists unresolved choices. A ticket with a non-empty
  queue cannot be promoted to `ready/`; settle each item, record it under
  `## Decisions`, and delete the queue.
- Epics and research never enter `ready/`. Research is ungated and uses
  freeform topic sections. A research ticket can carry `## Outcome Ledger` with
  `Verified Findings`, `Confirmed Decisions`, `Proposals`, `Open Questions`,
  and `Rejected Alternatives`; only `Verified Findings` (evidence) and
  `Confirmed Decisions` (contract) may feed child tickets.
- Epics decompose one outcome into children and own cross-child invariants, not
  implementation phases. Epic review is design-only and runs when the lead
  judges that cross-child design has drifted materially, after facts are
  populated; ordinary edits do not auto-review.
- Actionable tickets use `## Phases` with stable `### Phase N: <title>`
  headings. Mark a dropped phase `[dropped]`; never renumber.
- When a phase is implemented, add `### Result (<short-hash>) - YYYY-MM-DD`
  naming the commit that first made the phase reviewable. After that, treat the
  phase's plan text and existing Result entries as frozen. Record later changes
  as `#### Edition (<short-hash>) - YYYY-MM-DD` under that Result.
- Approved text mockups live at `ai-docs/assets/mockups/YYMMDD/<topic name>/`
  and binary references at `ai-docs/tickets/assets/<stem>/`; link them from the
  ticket. When a ticket links a visual reference, compare the result side by
  side before closing the phase.
- Move tickets with `git mv` only when the tools are unavailable, and respect
  the same preconditions the tools enforce: promotion to `ready/` needs
  populated facts and no open queue, and closing a code-bearing ticket to
  `.done/` needs an independent review (see Execution Model).

## Behavioral Contract

Tests are the behavioral contract. A behavior that matters has a test; a
change that alters behavior changes a test in the same change, and review
treats a behavior change without a test change as a finding. There is no
separate specification document to keep in step with the code, and nothing
checks whether a project's tests are strong enough to carry this role: that
is the project's own property, and the workflow assumes it rather than
enforcing it.

Prescriptive knowledge - preferred libraries, patterns, boundaries, domain
constraints - is a human decision that code cannot reconstruct, so it is
written down: one-line universal rules inline in `AGENTS.md`; longer or
path-scoped rules as one manual each under `ai-docs/manuals/`, declared in
`AGENTS.md` under `## Workflow` -> `### Implementation Conventions` (add that
section when it is absent) with the paths they cover. A rule a test can check
becomes a test; a trap tied to one site becomes a code comment at that site; a
fact about an external system goes in `ai-docs/ref/`. Descriptive knowledge -
what the code does and why - is reconstructed from the code, the tests, and
commit `## AI Context` bodies when needed, and is not maintained as a
document. Manuals carry no per-commit update obligation; drift is fixed on
contact and by review.

## Execution Model

The ticket is the plan. At actionable `ready/` promotion its stated facts are
checked against the code and written into it, then its plan passes independent
design and completeness review against that populated body. Execution
consumes those decisions instead of re-making them.

When delegation is chosen, one worker executes one whole ticket. The executor
routes, edits, verifies, runs independent review, commits, records the phase
result, and closes the ticket. The executor reads the ticket, `AGENTS.md`, the
declared conventions and cited manuals, the tests, the code, and git history
directly, and relies on no summary of them. The lead converses with the user,
manages the ticket inventory, coordinates workers and escalations, and follows
the active delegation posture for whether source edits and execution are
delegated or performed directly. All ticket, review, and close gates apply
either way.

Review. Reviewers are fresh read-only delegates that did not write the change.
Review runs up to two rounds: round one finds issues, the worker fixes the
valid ones, and round two verifies the fixes. A finding the worker declines as
factually wrong is recorded with evidence rather than silently dropped. When a
medium-tier reviewer, where the tooling uses one, emits an `escalation:` line, the worker relays it verbatim
with one `escalated_lenses:` field and does not start another round on its own.
Closing a code-bearing ticket to `.done/` through `tickets.close` requires a
clean receipt from an independent read-only reviewer; a refused close is never
bypassed with a raw `git mv`.

The worker stops only for: a merge into a protected or release branch
(the default branch, `main`, `master`, `release/*`, or any branch `AGENTS.md`
marks protected), which needs user approval; an unresolved policy, scope, or
contract decision the ticket does not settle, or an irreversible action in the
always-ask category of the `### Approval Protocol` the project's `AGENTS.md`
declares; a branch-identity safety stop or an empty stale branch; a broken
ticket contract or missing `## Route Facts`; a Critical (blocking) review
finding still open after round two, or a second failed repair with the same
root cause; or another unrecoverable blocker. Every
other decision is recorded in the commit's `## AI Context` and the ticket's
`### Result` and listed in the worker's terminal report for veto. The lead
resolves a contradicted decision itself when it can, and hands a surviving
Critical finding to a stronger worker; the user sees low-reversibility
decisions and exhausted lead attempts.

Without the workflow tooling, one maintainer plays both roles and the same
model holds: before promoting a ticket to `ready/`, check its stated facts
against the code and have its plan reviewed by someone who did not write it;
then read the ticket and the declared manuals, work on a branch, keep the stop
list, and record decisions in the commit body and the ticket result.

## Legacy `_index.md`

`ai-docs/_index.md` was a legacy all-in-one memory file and is dissolved in
current projects. Orientation lives in `AGENTS.md`'s `## Project Orientation`
section, procedures in `ai-docs/manuals/`, volatile context in the `repo` note
layer, and ticket inventory in generated project-tree output. If a project still
has an `_index.md`, run the bootstrap migration that moves its content to those
homes and deletes it, rather than compacting it in place.

## Commit Traceability

- Use `<type>(<scope>): <summary>` for the commit title (for example
  `fix(parser): reject empty input`).
- Every AI-authored commit should include `## AI Context` explaining why the
  approach was chosen and what alternatives or constraints mattered.
- Ticket-driven commits may include `## Ticket Updates` with forward-facing
  findings for future phases: a `- <ticket-stem>[: <label>]` line followed by an
  indented `> Forward: <future-phase finding>` line.

## Branches and Pull Requests

- Work on a topic branch; do not push directly to the default or release
  branches.
- Keep each branch to one ticket or one cohesive change, and open a pull request
  whose description links the ticket stem and summarizes verification.
- Do not rewrite shared history; add a new commit for each correction.

## Manual Fallback

When workflow skills or MCP tools are unavailable:

1. Read `AGENTS.md`, this guide, and the relevant current docs.
2. Use existing nearby tickets and manuals as formatting examples.
3. Prefer conservative, append-only changes when parser behavior is uncertain.
4. A ticket's frontmatter `title:` uses `workflow.lang` when set, otherwise
   English; the rest of the ticket is English. Keep other generated AI docs and
   commit messages in English unless a human-facing product string requires
   another language.
5. Verify with plain Git and shell commands, then re-run plugin verification
   tools when they become available.
