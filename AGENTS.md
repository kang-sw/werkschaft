# AGENTS.md - devenv

## Current Authority

`AGENTS.md` is canonical; `CLAUDE.md` is an `@AGENTS.md` shim. On host-neutral
vs Claude conflict, follow the more conservative rule and surface it before
changing workflow semantics.

## Project Memory

Read at session start, before other action:

1. **Preamble** - `## Project Orientation`, `repo` notes, manuals, ticket
   dirs; keep only context a session must not re-derive.
2. **Project arc** - `git log --oneline --graph -50`.
3. **Binding anchor** - `### Binding Anchor` when the task touches its topics.

## Response Discipline

- **Evidence before claims.** Verify and read output before claiming success.
- **No performative agreement.** Restate, verify, then act or push back.
- **Dogfood surprises get fixed or reported.** ws tool defying caller
  expectations: fix in-change if small and in scope; else report
  `dogfood_surprises:` (symptom, tool/path, workaround), even if worked around.
  Lead acts at once: parallel small delegate (separate worktree), `ready/`
  ticket, or whiteboard topic; interrupt only on blocker or user-visible change.
- **Actions over words.** "Fixed. [what changed]" or the diff; no filler.

## Project Scope

Meta-workflow repo: workflow docs, skills, agents, plugin packaging, helper
commands, MCP tooling, dev-environment templates.

- Workflow = product; downstream projects = customer; this repo = first
  dogfood, not the design target.
- Design shipped features for downstream; this repo's posture (e.g.
  single-maintainer-serial releases) never constrains shipped behavior.

## Workflow

### Approval Protocol

- **Auto-proceed:** bug fixes, pattern-following additions, tests,
  boilerplate, single-module refactors, semantics-preserving doc updates.
- **Ask first:** new skills/agents, cross-skill interfaces, template changes
  affecting downstream, convention/architecture changes, observable workflow
  behavior changes, T3 compatibility changes.
- **Always ask:** deleting skills/agents, changing canonical flows, modifying
  migration checklist semantics, deleting functionality, changing protocol/API
  semantics.

### Delegation Gate

- **Surgical-only delegation gate.** Lead `/lead-delegate`
  (`delegate-implementer` outside ticketed `ticket-worker-elevated`): only 1-2
  file obvious surgical fixes or urgent hotfixes, with independent
  `code-review-lite`. Multi-file (`>2`), structural, contract, concurrency,
  Windows, or `large`-tier code: ticket + `ticket-worker-elevated`. No
  playbook-less/untagged direct code commits.

### Compatibility Tiers

Cross-version surface (MCP tool/argument, `/mcp` hello, store on-disk shape,
tracker event type, config/rsrc manifest field): state the tier when discussed;
record it in the ticket's `## Decisions` before release.

- T0 transparent: old binary ignores additions.
- T1 display-degraded: old binary shows defaults, changes no data.
- T2 recoverable overwrite: old binary may overwrite; reopening on the new
  version restores from retained raw/append-only data.
- T3 boundary: old binary blocked; minor bump + owner approval +
  `track/<minor>`.
- T4 unreadable history: never ship; lower to T3 or below.

Baseline: latest `main` release tag (now `v0.56.2`); surfaces added since are
exempt until first tagged. T4 forbidden on durable stores; regenerable caches
may rebuild. T0–T2 permit patches; prefer them (a minor bump locks out
previous-minor plugin sessions until update + restart). Scenarios, 8
LLM-refusal guardrails, launcher: `ai-docs/manuals/release-compatibility.md`.

### Branch Policy

`main` is a release artifact: push only release merges or on explicit user
request (local commits fine). Land work on `develop`/topic branches; push
`develop` and `track/*` to `origin` right after landing.

Minor-bump work (e.g. T3) goes on `track/<minor>` (e.g. `track/0.55`), keeping
`develop` for patches; merge into `develop` only when advancing to that minor,
with owner approval. Not the frozen `release/<version>`.

### Review Policy

```text
review-track: develop
release-boundary: present
rendezvous-backend: canary
full-suite: ai-docs/manuals/testing.md
```

`lead-ship` promotes `develop` -> `main` only when the range since the review
watermark is clear. `canary` = append-only review ledger; range sweeps run
`full-suite` alongside reviewers and clear only when it passes.

### Binding Anchor

```text
anchor: ai-docs/tickets/idea/260909-research-ws-refoundation-evidence-audit.md
topics: document-layer retirement, stop conditions
```

Read `anchor` before answering/editing matching `topics`. Keep both keys;
missing key disables gate.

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

Read every matching manual before editing its paths; ticket fact population
copies matching rows into `## Constraints`. Add rows only for binding manuals.

### Commit Rules

One commit per logical unit unless told otherwise; `## AI Context` explains why.

```text
<type>(<scope>): <summary>

<what changed - brief>

## AI Context
- <decision rationale, rejected alternatives, user directives, etc.>

## Ticket Updates                          # optional - ticket-driven only
- <ticket-stem>[: <optional-label>]
  > Forward: <future-phase finding>
```

Keep unrelated untracked files out; never stage `.codex` unless asked.

### Context Window Discipline

- Source code is ground truth; load only docs relevant to the task.
- Update drifted docs on contact.

## Architecture Rules

1. **Workflow repo scope.** Tickets and manuals describe the ws workflow
   itself; downstream application-domain material belongs downstream.
2. **Grouped package layout.** Code lives in `agents-plugin*/`; adding
   root-level `cmd/`, `internal/`, `scripts/`, or language module files for it
   requires a ticket.
3. **Host-neutral first.** Shared skill text prefers canonical MCP tool names;
   Claude-specific commands/paths are adapter/fallback.
4. **Shipped surfaces are downstream-first, non-negotiably.** Shipped text never
   depends on anything only this repo has
   (`ai-docs/manuals/shipped-surface-boundary.md`).
5. **No repo rules via shipped playbooks.** Push back on tickets asking one to
   enforce a rule from this file; redirect to a generic hook it already reads.
6. **Shell state is ephemeral.** Pass values captured from output explicitly.
7. **Retired Claude tree.** Never reintroduce `claude-plugin/`; history goes in
   `ai-docs/ref/`.

## Documentation System

- Terminology: `ai-docs/manuals/glossary.md`; notes: `repo` layer
  (`ai-docs/ws-notes/`); tickets: `ai-docs/tickets/`; references:
  `ai-docs/ref/`; archive: `ai-docs/.old/`.
- Caller-visible behavior is the test suite; the code is the structure; a
  non-derivable trap is a comment at the site that bites.
- Process budget: max 3 resident `ws-mcp` (`performance.md` Rule 6).

## Ticket System

Status dirs `ai-docs/tickets/{idea,todo,ready,.done,.dropped}/`; `todo/` =
backlog, `ready/` = implementation-ready.

- Reference by stem, not path; date prefixes are stable (never rename).
- Move via `ws/tickets.move` / `ws/tickets.close` (`git mv` only on failure).
- Research: freeform sections. Actionable: `## Phases`, stable
  `### Phase N: <title>`.
- Phase text freezes at `### Result`; append
  `#### Edition (<short-hash>) - YYYY-MM-DD`.
- Prior results: `git log --grep=<ticket-stem>` -> `## Ticket Updates`.

## Project Orientation

- **Repo identity.** Sole package `agents-plugin-wsflow/` (`wsflow@0.57.0`;
  conservative defaults, agentless standalone; hosted Werkschaft enables
  agent/exec). Native MCP/tooling source: `agents-plugin-tool/`. Retired
  Claude material: `ai-docs/ref/claude-home-legacy.md`, git history.
- **Topology.** `scripts/install-claude-plugin.{sh,ps1}` snapshot the package,
  migrating managed ws registrations but keeping local config. The package owns
  Codex/Claude manifests, MCP env, config manifests, launcher, `runtime.json`,
  skill shims, package contracts. Marketplaces expose only wsflow; pinned ws
  installs keep compatibility identities; `hosted.plugin_package="ws"`
  silently selects wsflow.
  `ai-docs/.old/`: tracked archive. MCP schemas: runtime `tools/list`; skills:
  `agents-plugin-wsflow/skills/`.
- **Canonical flows.**
  ```text
  Full ceremony:  discuss -> ticket -> run -> review
  Delegate:       delegate <bounded task> -> follow-up on the same native agent -> review
  Direct:         run <ticket-path>
  Queue:          run (no argument) -> next ready/ ticket, one worker per cycle
  Review:         review [branch|range] -> verdict -> (fix via run | comment | discuss | merge)
  Release:        ship <project> -> release gate -> execute
  ```
  The user decides each handoff. `run` spawns one worker per invocation; the
  worker, not the lead, executes the ticket.

## Project Knowledge

- **Language:** AI-authored docs, plans, commits, tickets, code comments are
  English; ticket `title:` uses `workflow.lang` when set; UI strings exempt.
- `ai-docs/WORKFLOW.md` is explanatory; never overrides ws runtime/MCP parsers.
- New guidance uses MCP tools, not `ws-*` on `PATH`.

<!-- Inclusion test: one sentence, every path. Else: manual + Conventions row;
     checkable -> test; site trap -> code comment; external fact -> ai-docs/ref/;
     context -> Orientation or repo notes; process -> skills. -->

<!-- Template Version: v0054 -->
