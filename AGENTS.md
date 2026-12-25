# AGENTS.md - devenv

## Current Authority

`AGENTS.md` is the canonical root workflow context for this repository.
`CLAUDE.md` is a compatibility shim whose body is `@AGENTS.md`.

If shared host-neutral guidance and Claude compatibility guidance conflict,
follow the more conservative rule and surface the conflict before changing
workflow semantics.

## Project Memory

Read at every session start, before other action:

1. **Preamble** - repo identity, plugin topology, and canonical flows live in
   this file's `## Project Orientation` section below; read the `repo` note
   layer at `ai-docs/ws-notes/` (one file per key) for volatile session
   context, `ai-docs/manuals/` for procedures, and the ticket status
   directories for current work. Keep only context a session must not
   re-derive.
2. **Project arc** - run `git log --oneline --graph -50`.
3. **Binding anchor** - read this project's declared binding anchor
   (`## Workflow` -> `### Binding Anchor`) when the task touches one of its
   declared topics.

## Response Discipline

- **Evidence before claims.** Run verification and read output before stating
  success.
- **No performative agreement.** Restate the requirement, verify, then act or
  push back.
- **Dogfood surprises get fixed, not parked.** When a ws tool behaves contrary
  to reasonable caller expectations during dogfooding, fix it in the same
  change only when the fix is small and within the current task's scope.
  Whenever a worker or subagent encounters a ws tool bug, unexpected behavior,
  or workflow friction outside its current task's scope, it must report a
  `dogfood_surprises:` item in its result with the symptom, tool or path, and
  workaround used, even when the workaround succeeds and the worker is not
  blocked. A lead receiving `dogfood_surprises:` must not drop it or park it in
  `idea/`; the lead immediately spins up a parallel small delegate in a
  separate worktree, promotes a `ready/` ticket, or opens a whiteboard topic.
  Interrupt the active workflow only when the surprise blocks progress or
  changes the user-visible outcome.
- **Actions over words.** Prefer "Fixed. [what changed]" or the diff. Skip
  filler.

## Project Scope

This is a meta-workflow repo: workflow docs, skills, agents, plugin packaging,
helper commands, MCP tooling, and dev-environment templates. Tickets and
manuals here describe the workflow system itself; do not add downstream
application-domain material.

The workflow is the product; a downstream project using it is the customer.
This repository is also that workflow's first dogfood: its own `AGENTS.md`,
ticket board, and release posture are a validation instance of the shipped
workflow, not the design target. So when a feature's audience is in question,
design for the downstream project — this repository's own operational posture
(for example, its single-maintainer-serial release cadence) is never a design
constraint on shipped behavior. This is distinct from Architecture Rule 4,
which governs what shipped text may depend on, not who a feature is designed
for.

Deliverables stay grouped by package:

- `agents-plugin-wsflow/` - the canonical `wsflow` plugin, with conservative
  config defaults and shared resources for standalone and hosted use.
- `agents-plugin-tool/` - native tooling and MCP source tree.

Do not add loose root-level `cmd/`, `internal/`, `scripts/`, or language module
files for plugin or tooling code unless a ticket changes the layout.

## Workflow

### Approval Protocol

- **Auto-proceed:** bug fixes, pattern-following additions, tests, boilerplate,
  single-module refactors, and documentation updates that preserve existing
  semantics.
- **Ask first:** new skills/agents, cross-skill interfaces, template changes that
  affect downstream projects, convention changes, architecture changes,
  observable workflow behavior changes, and a T3 compatibility change (see
  `### Compatibility Tiers`).
- **Always ask:** deleting skills/agents, changing canonical flows, modifying
  migration checklist semantics, deleting functionality, or changing protocol/API
  semantics.

### Delegation Gate

- **Surgical-only delegation gate.** Restrict lead-level `/lead-delegate`
  (`delegate-implementer` outside a ticketed `ticket-worker-elevated` run) to
  1-2 file obvious surgical fixes or urgent hotfixes (with independent
  `code-review-lite`), require a ticket and `ticket-worker-elevated` for
  multi-file (`>2`), structural, contract, concurrency, Windows, or
  `large`-tier code changes, and forbid playbook-less/untagged direct code
  commits.

### Compatibility Tiers

A change that touches a cross-version surface - an MCP tool or argument, the
`/mcp` hello, a shared store's on-disk shape, a tracker event type, or a
config/rsrc manifest field - states its compatibility tier when it is
discussed, and the ticket records it in `## Decisions`. The tier is settled
before release, not discovered there.

- T0 transparent: the old binary ignores unknown additions and works normally.
- T1 display-degraded: the old binary shows unknown/default values and changes
  no data.
- T2 recoverable overwrite: the old binary may overwrite new data, but reopening
  with the new version restores it from retained raw or append-only data.
- T3 old-version boundary: the old binary is blocked from running, connecting,
  reading, or writing the affected surface. Requires a minor bump and the
  owner's explicit approval before the ticket settles it. Isolate T3 /
  minor-bump work on `track/<minor>` (see `### Branch Policy`).
- T4 unreadable history: the new binary cannot read old data. Never ship it;
  migration must lower the change to T3 or below.

Grade `T0–T3` against the latest officially released stable version (`main`
release tag, now `v0.56.2`), not earlier unreleased `develop` snapshots:
surfaces new since that tag are exempt until their first release tag ships,
then join the baseline. `T4` stays forbidden on `develop` for durable user-data
stores; regenerable caches may rebuild on version mismatch. Details:
`ai-docs/manuals/release-compatibility.md` (`## Released Baseline`).

T0–T2 permit patches. Prefer them to a T3 boundary. A minor bump currently
locks out installed-plugin sessions on the previous minor when a newer-minor
daemon replaces theirs (a dev rebuild, an upgraded plugin's start, or
Werkschaft). 0.50+ launchers have no direct fallback; from 0.50.6 they fail
each call at once with an "update this plugin" error, and recovery needs the
updated plugin and a session restart. Every concrete verdict cites source
lines for which version writes and reads what, and whether reopening the new
version recovers it. Whole-file loss of unknown fields is not T2 without that
recovery; preserve the fields or enforce a T3 boundary. A behavior-preserving
alias is normally T0; a tool-list refresh alone does not make broken old calls
compatible. Narrow LLM-facing MCP tool input refusals that fail pre-handler
with zero side effects and enable deterministic 1-turn LLM self-recovery may
qualify for same-minor patch delivery only when all eight mandatory
guardrails and the required scenario-sheet entry in
`ai-docs/manuals/release-compatibility.md` are satisfied, keeping T0–T4 and
cross-minor plugin lockout intact.

Scenario sheet and enforcement: `ai-docs/manuals/release-compatibility.md`.

### Branch Policy

The `main` (release/master) branch is itself a release artifact. Do not push
routine, non-release work directly to it; frequent non-release pushes to the
release branch are costly. Land day-to-day work on `develop` or a feature/topic
branch and push there, reserving `main` for release-worthy merges. Local commits
on `main` are fine when a flow calls for them, but only push `main` when the
merge is a release (or the user explicitly asks).

Isolate work requiring a minor bump, such as a T3 compatibility boundary, on a
dedicated `track/<minor>` branch (for example, `track/0.55`) so `develop` stays
free for ongoing patch releases such as `0.54.x`; merge `track/<minor>` into
`develop` only when advancing to that minor line, with owner approval. Keep
`track/<minor>` distinct from the frozen `release/<version>` shipping branch.
Push `develop` and `track/*` to `origin` immediately after landing commits or
merges there; reserve `main` pushes for releases or explicit user request.

### Review Policy

```text
review-track: develop
release-boundary: present
rendezvous-backend: canary
full-suite: ai-docs/manuals/testing.md
```

`review-track` is the branch the review sweep tracks (work lands and is
reviewed on `develop`; shipping is `develop` -> `main`). `release-boundary:
present` declares that this project has a real `develop` -> `main` release
step, gated by the `lead-ship` release gate: before promoting `develop` to
`main`, ship reads the review-watermark frontier head and requires the range
since it to be clear. `rendezvous-backend: canary` uses the append-only
review-ledger canary (no GitHub branch-protection config needed) rather than
the `platform` backend, matching this project's current
single-maintainer-serial posture. Range review sweeps run that manual's full
suite in parallel with reviewers and clear only when it passes.

### Binding Anchor

```text
anchor: ai-docs/tickets/idea/260909-research-ws-refoundation-evidence-audit.md
topics: document-layer retirement, stop conditions
```

`anchor` names the ticket a lead must read before answering or editing when a
target touches one of the `topics`. The workflow manual's `### Discussion`
posture reads it directly, and the routed run path injects it through the
generic binding-anchor hook rather than naming this repository's anchor in
shipped text. Both keys are required: a
project that declares no such section (or only one key) has no binding-anchor
gate, and the
proceed fact normalizes to `n/a`.

### Implementation Conventions

| paths | manual |
|---|---|
| `agents-plugin-wsflow/`, `agents-plugin-tool/` | `ai-docs/manuals/shipped-surface-boundary.md` |
| `agents-plugin-wsflow/rsrc/`, `agents-plugin-wsflow/skills/`, `agents-plugin-tool/internal/wsdoc/conventions/` | `ai-docs/manuals/skill-authoring.md` |
| `agents-plugin-wsflow/` | `ai-docs/manuals/wsflow-mirroring.md` |
| `agents-plugin-tool/internal/mcp/` | `ai-docs/manuals/ws-mcp.md` |
| `agents-plugin-tool/internal/` | `ai-docs/manuals/release-compatibility.md` |
| `agents-plugin-tool/` | `ai-docs/manuals/performance.md` |
| `agents-plugin-tool/` | `ai-docs/manuals/testing.md` |
| `agents-plugin-tool/internal/mcp/config_registry.go`, `agents-plugin-tool/internal/mcp/config_registry_tail.go`, `agents-plugin-tool/internal/mcp/config_registry_lookup.go`, `agents-plugin-tool/internal/mcp/config_tuning_catalog.go`, `agents-plugin-tool/internal/mcp/computer_use_config.go`, `agents-plugin-wsflow/config-manifest.json`, `agents-plugin-wsflow/agy-config-manifest.json`, `agents-plugin-wsflow/dashboard-config-manifest.json`, `agents-plugin-tool/internal/wsdashboard/config_routes.go`, `agents-plugin-tool/internal/wsdashboard/config_proposals.go`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*` | `ai-docs/manuals/config-settings-ui.md` |
| `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/` | `ai-docs/manuals/dashboard-style.md` |
| `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go` | `ai-docs/manuals/frontend-authoring.md` |
| `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/` | `ai-docs/manuals/live-ui-workflow.md` |

Each row's manual is read before editing a file its `paths` cover. This is a
live obligation, not a pointer list: the worker playbook reads every matching
row's manual before editing, and ticket fact population copies matching rows
into a ticket's `## Constraints`. Adding a row binds every future edit under its
`paths`, so add one only for a manual whose rules a change to those paths must
not contradict.

### Commit Rules

Auto-create one commit per logical unit unless the user asks not to commit.
Include `## AI Context` explaining why the approach was chosen.

```text
<type>(<scope>): <summary>

<what changed - brief>

## AI Context
- <decision rationale, rejected alternatives, user directives, etc.>

## Ticket Updates                          # optional - ticket-driven only
- <ticket-stem>[: <optional-label>]
  > Forward: <future-phase finding>
```

Keep unrelated untracked files out of commits. `.codex` may exist locally; do
not stage it unless explicitly requested.

### Context Window Discipline

- Source code is ground truth; load only docs relevant to the task.
- Update drifted docs on contact.

## Architecture Rules

1. **Workflow repo scope.** Tickets and manuals describe the ws workflow system
   itself; downstream application rules belong in downstream projects.
2. **Grouped package layout.** Plugin and tooling code lives in the
   `agents-plugin*/` packages; do not introduce new root module directories
   without a ticket.
3. **Host-neutral first.** Shared skill text prefers canonical MCP tool names
   and host-neutral behavior, treating Claude-specific commands and paths as
   adapter or fallback behavior.
4. **Shipped surfaces are downstream-first, non-negotiably.** Text that ships
   to a downstream project must not depend on anything this repository alone
   has; `ai-docs/manuals/shipped-surface-boundary.md` states what that
   excludes and which generic hook to use instead.
5. **A ticket may not ask a shipped playbook to enforce a rule from this
   file.** Such a ticket is asking for a leak; push back and redirect it to a
   generic hook the playbook already reads.
6. **Shell state is ephemeral.** Shell state does not persist between tool calls;
   values needed later must be captured from output and passed explicitly.
7. **Retired Claude tree.** Do not reintroduce `claude-plugin/`; preserve
   historical Claude material under `ai-docs/ref/` when needed.

## Documentation System

- Canonical terminology: `ai-docs/manuals/glossary.md`.

- Project orientation: this file's `## Project Orientation` section.
- Volatile or tracked session notes: the `repo` note layer
  (`ai-docs/ws-notes/`, written via `ws/note.write(layer: "repo", ...)`).
- Tickets: `ai-docs/tickets/`
- Static references: `ai-docs/ref/`
- Shipped-surface boundary: `ai-docs/manuals/shipped-surface-boundary.md`
- Skill/agent authoring: `ai-docs/manuals/skill-authoring.md`
- Codex behavior notes: `ai-docs/manuals/codex-integration.md`
- MCP operational runbook: `ai-docs/manuals/ws-mcp.md`
- Steady-state process budget & exceptions: [`performance.md`](ai-docs/manuals/performance.md) Rule 6, [`ws-mcp.md`](ai-docs/manuals/ws-mcp.md#session-holders) Session holders, [`release-compatibility.md`](ai-docs/manuals/release-compatibility.md) Row 63 (max 3 resident `ws-mcp` processes, `0.56.0` T3 `(5792)=a` clean Core), and default/CI guards [`TestSelfSpawnGuard`](agents-plugin-tool/cmd/ws-mcp/self_spawn_guard_test.go) / [`TestThreeProcessLiveGuard`](agents-plugin-tool/cmd/ws-mcp/three_process_guard_test.go).
- Release compatibility tiers: `ai-docs/manuals/release-compatibility.md`
- Frontend authoring & runtime contract: `ai-docs/manuals/frontend-authoring.md`
- Dashboard & mockup visual style guide: `ai-docs/manuals/dashboard-style.md`
- Live UI workflow (FE-first live-source swap & EMS): `ai-docs/manuals/live-ui-workflow.md`
- Tracked archive of retired material: `ai-docs/.old/`

There is no spec or mental-model layer. Caller-visible behavior is the test
suite; the code is the structure; a non-derivable trap is a comment at the site
that bites.

Before editing:

- Skills, agents, prompts, or convention docs: read
  `ai-docs/manuals/skill-authoring.md`.
- Tickets: read ticket conventions through `ws/convention.read` or the
  bundled convention fallback.

## Ticket System

Status is directory-based:

```text
ai-docs/tickets/idea/
ai-docs/tickets/todo/
ai-docs/tickets/ready/
ai-docs/tickets/.done/
ai-docs/tickets/.dropped/
```

- Reference tickets by stem, not path: `260429-research-host-neutral-ws-plugin`.
- Creation-date prefixes are stable; never rename to change the date.
- Move status with `ws/tickets.move` / `ws/tickets.close`; use `git mv` only when
  those tools are unavailable or error.
- `todo/` is accepted backlog; `ready/` is the implementation-ready status.
- Research tickets use freeform topic sections and no phases.
- Actionable tickets use `## Phases` and stable `### Phase N: <title>`.
- Do not edit phase plan text after it has a `### Result` section; append
  `#### Edition (<short-hash>) - YYYY-MM-DD` for later implementation tweaks.
- To check ticket completion or prior phase results, use
  `git log --grep=<ticket-stem>` and inspect `## Ticket Updates`.
- A ticket's frontmatter `title:` uses `workflow.lang` when set, otherwise English; the rest of the ticket is English.

## Project Orientation

<!-- Every-session orientation: repo identity, project map/topology, and
     canonical flows. Keep compact; route deep detail to manuals. -->

- **Repo identity.** Meta-workflow repository for workflow documents, skills,
  agents, plugin packaging, helper commands, MCP tooling, and dev-environment
  templates. Tickets and manuals here describe the workflow system itself;
  downstream application material belongs in downstream projects. Sole distributed
  package: `agents-plugin-wsflow/` (`wsflow@0.57.0`), with conservative defaults
  and an agentless standalone environment. Hosted Werkschaft explicitly enables
  agent and exec capabilities. Native
  MCP/tooling source: `agents-plugin-tool/`. Retired Claude source material:
  `ai-docs/ref/claude-home-legacy.md` and git history.
- **Project map / topology.**
  - `./scripts/install-claude-plugin.sh` handles Claude plugin snapshot
    syncing and settings registration on macOS/Linux (Windows equivalent:
    `scripts/install-claude-plugin.ps1`).
  - Root `CLAUDE.md` is the only live Claude compatibility shim and points at
    `AGENTS.md`.
  - Both Claude installers snapshot `agents-plugin-wsflow/` and migrate their
    managed ws registrations while preserving local configuration.
  - `agents-plugin-wsflow/` owns Codex/Claude manifests, package-local MCP env,
    config manifests, launcher, `runtime.json`, thin product-mode skill shims,
    and runtime/skill package contracts.
  - Both marketplace manifests expose only wsflow. Pinned ws installs retain
    compatibility identities; `hosted.plugin_package="ws"` silently selects
    wsflow without rewriting the stored setting.
  - Codex plugin refresh and plugin-managed MCP config behavior:
    `ai-docs/manuals/codex-integration.md`.
  - `ai-docs/.old/` is the Git-tracked project archive for inactive reference
    material that should not appear in default file listings.
  - MCP tool schemas and inventory are runtime-discoverable through
    `tools/list` and runtime capabilities; do not copy them into project
    memory or reference docs.
  - Skill/prompt/agent inventory lives in the `agents-plugin-wsflow/skills/` source
    tree and plugin manifest/tests; not duplicated here.
- **Canonical flows.**
  ```text
  Full ceremony:  discuss -> ticket -> run -> review
  Delegate:       delegate <bounded task> -> follow-up on the same native agent -> review
  Direct:         run <ticket-path>
  Queue:          run (no argument) -> next ready/ ticket, one worker per cycle
  Review:         review [branch|range] -> verdict -> (fix via run | comment | discuss | merge)
  Release:        ship <project> -> release gate -> execute
  ```
  The user decides the next step at each handoff. `run` spawns one worker per
  invocation; the worker, not the lead, executes the ticket.

## Project Knowledge

- **Language:** AI-authored docs, plans, commits, tickets, and code comments are
  English, except ticket frontmatter `title:` uses `workflow.lang` when set,
  otherwise English. Human-facing UI strings are exempt.
- Workflow shape and plugin-less maintenance guidance live in
  `ai-docs/WORKFLOW.md`; it is explanatory and does not override ws runtime or
  MCP parser behavior.
- Existing historical Claude workflow notes may mention `ws-*` on `PATH`; new
  shared guidance should use MCP tools and bundled runtime documents.

<!-- Inclusion test: keep a rule in this file only if it applies to every
     path and its body is one sentence after the bold name. A rule whose
     body takes more, or that applies to some paths only, goes in
     `ai-docs/manuals/<name>.md` and is declared under `## Workflow` ->
     `### Implementation Conventions` with the paths it covers.
     A rule a test can check becomes a test. A trap
     tied to one site becomes a code comment at that site. A fact about an
     external system goes in `ai-docs/ref/`. Context goes in this file's
     `## Project Orientation` section or the `repo` note layer; a procedure
     goes in `ai-docs/manuals/`; process goes in skills. -->

<!-- Template Version: v0054 -->
