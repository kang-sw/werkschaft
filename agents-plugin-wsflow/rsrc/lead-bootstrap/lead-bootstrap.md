---
kind: print
---

# Bootstrap

Mode: user request

## Invariants

- Template sources `AGENTS.template.md` and `WORKFLOW.md` are appended verbatim to this playbook through `/lead-bootstrap` or `{{.McpNamespace}}/playbook.read(name: "lead-bootstrap")`. Delegated subagents can read them individually through `{{.McpNamespace}}/infra.read(name: "lead-bootstrap-agents-template")` and `{{.McpNamespace}}/infra.read(name: "lead-bootstrap-workflow")`. When MCP is unavailable, use the local `skills/lead-bootstrap/` files as the standalone fallback.
- Canonical downstream workflow context is `AGENTS.md`; `CLAUDE.md` is a compatibility shim whose body is `@AGENTS.md`.
- Never overwrite project-specific sections: Architecture Rules, custom Project Knowledge entries, and any project-specific rules a project keeps under a legacy `## Code Standards` (v0052 removes only the generic defaults).
- Merge surgically; flag unresolved conflicts inline with `<!-- CONFLICT: ... -->`.
- Every migration item is idempotent; re-running on an already-migrated project produces no changes. When ambiguous, preserve idempotency and downstream content.
- Commit each logical unit separately following the repository commit rules.
- `project_mode: plain` (the folder is not a Git repository) → skip every
  `.gitignore` and commit step and the ticket ownership index check; write the
  files only. Then tell the user that after a later `git init`, the fresh-mode
  `.gitignore` entries belong in place before the first commit.

## On: invoke

1. Read both template sources before any action, then downstream `AGENTS.md` and `CLAUDE.md` if they exist.
2. Detect mode:
   - **fresh** - neither root file exists.
   - **upgrade** - `AGENTS.md` has `<!-- Template Version: vNNNN -->` at or below the supplied package's own `AGENTS.template.md` head.
   - **refuse** - `AGENTS.md` has a `Template Version` marker whose value is above that head, or one that does not parse as `vNNNN` at all.
   - **adopt** - `AGENTS.md` exists without a version tag.
   - **claude-migrate** - `CLAUDE.md` exists and `AGENTS.md` does not.
3. Execute the matching handler.
4. Run the index health check when `ai-docs/_index.md` exists.
5. Unless the mode was refuse, run the ticket ownership index check.

## On: fresh

1. Copy template to `AGENTS.md`, stripping template-internal migration blocks and leaving placeholder markers in project-specific sections.
2. Create `ai-docs/` structure per the template setup block.
3. Copy `WORKFLOW.md` to `ai-docs/WORKFLOW.md`.
4. Add `ai-docs/**/*.local.md` and `ai-docs/.deps/` to `.gitignore` if absent.
5. Create `ai-docs/.old/` as a tracked project archive when project archive material exists.
6. Set `<!-- Template Version: vNNNN -->` to the latest version from the template.
7. Write `CLAUDE.md` with body `@AGENTS.md`.
8. Commit scaffolding.
9. Suggest declaring `### Implementation Conventions` when the project has path-scoped rules, and creating the first ticket through `{{.SkillNamespace}}:lead-ticket`.

## On: upgrade

1. Parse current version from `AGENTS.md`; walk migration checklist items where version > current, in order, applying each only when its condition is met.
2. Update `AGENTS.md` template-managed sections from `AGENTS.template.md`.
3. Ensure `ai-docs/WORKFLOW.md` exists from `WORKFLOW.md`; if a project-local guide already exists, preserve project additions and only merge missing bootstrap semantics.
4. Preserve or merge project-specific sections.
5. Ensure `CLAUDE.md` body is `@AGENTS.md`.
6. Update the template version tag.
7. Commit.

## On: refuse

1. Stop before making any change: do not update `AGENTS.md`, `WORKFLOW.md`, `CLAUDE.md`, or the version tag, and do not commit.
2. Report the mismatch to the user: the on-disk `AGENTS.md` tag versus this package's own `AGENTS.template.md` head, and whether the tag was above-head or unparseable.
3. Ask the user how to proceed, restating that this refusal is an agent-followed instruction backed by the code-level staleness warning, not a mechanical hard-block on reconcile/restamp.

## On: adopt

1. Audit v0001 through latest against current project state.
2. Apply only missing migration items.
3. Add the latest template version tag to `AGENTS.md`.
4. Proceed to the upgrade handler.

## On: claude-migrate

1. Create `AGENTS.md` from existing `CLAUDE.md` content.
2. Preserve project-specific sections and all existing template-version evidence.
3. Apply the AGENTS migration checklist in order.
4. Replace `CLAUDE.md` body with `@AGENTS.md`.
5. Preserve no separate Claude-only section unless explicitly requested.
6. Commit.

## On: ticket ownership index check

The ticket ownership index is an optional ref on `origin` that records which
person, clone, and branch holds each open ticket, so collaborators do not pick
up the same ticket. Call `{{.McpNamespace}}/tickets.index_init(check: true)`
and handle its `state:`:

- `uninitialized`: explain what the index does, and that setting it up pushes
  one ref to `origin` with the user's credentials and publishes each holder's
  git email there. Ask whether to set it up now. On yes, call
  `{{.McpNamespace}}/tickets.index_init()`; when it fails, report the failure
  and finish the rest of bootstrap. On no, change nothing; a later bootstrap
  run asks again.
- `initialized`: one line saying the index is active.
- `no-origin`: one line saying the index can be set up by re-running bootstrap
  once an `origin` remote exists.
- `unreachable`: one line saying the check could not reach `origin`.

## On: index health check

`ai-docs/_index.md` is a legacy all-in-one memory file that current projects
no longer keep; this advisory check runs only while one exists. The first pass
reads `_index.md` only and moves no semantic content into manuals, tickets, or
refs.

1. Apply **judge: index-scope-drift** to `ai-docs/_index.md`.
2. When candidates exist, emit a concise health note and ask whether to clean up `_index.md` now, defer cleanup, or route semantic follow-up.
3. Route user-approved second passes by the judge's Route column. Other findings: procedure or how-to content (has a one-line applicability description) → `ai-docs/manuals/` with a `summary:` frontmatter line equal to that description; focus or ticket ordering → the lead-ticket procedure; ambiguous project direction → the workflow manual's `### Discussion` posture.

## On: user approves index cleanup

Cleanup writes only `ai-docs/_index.md`; semantic migration routes through owning workflow skills, so do not author or semantically update manuals, tickets, or refs.

1. Re-read `ai-docs/_index.md`.
2. Keep the memory-policy comment, summary, stack, workspace, build/test commands, read-before-edit pointers, active inventory, compact notes, unique project direction, active priorities, and unresolved operational caveats.
3. Compact deep sections into links only when a clear owning document already exists.
4. Report each compacted section with its replacement path or retained-note reason.

## Judgments

### judge: section-merge

| Decision | When |
|----------|------|
| Replace | Project section is identical to the old template or only trivially reformatted |
| Merge | Project section has meaningful additions that do not conflict with the new template |
| Conflict marker | Project section and template give incompatible instructions |

### judge: migration-condition

| Decision | When |
|----------|------|
| Skip | No matching files or no project state exists for the condition |
| Apply subset | Some matching files need the migration and others already satisfy it |
| Apply all | The condition is met across the affected project state |

### judge: index-scope-drift

Cheap `_index.md` scan only; report candidates, not confirmed defects.

| Candidate | Signal | Route |
|-----------|--------|-------|
| Source-derived detail | Deep source tree, file-by-file roles, type listings, or implementation inventory | Compact to source pointers; discuss unclear meaning using the workflow manual's `### Discussion` posture |
| Behavior inventory | Long "what works" lists, player-visible behavior descriptions, or feature semantics | Compact to the tests and source that already state the behavior |
| Modification knowledge | Data flows, lifecycle narratives, extension recipes, common mistakes, audit/logging rules | Prescriptive convention to `ai-docs/manuals/`; site-specific trap to a code comment at the site |
| Static reference material | Dependency API notes, archived design excerpts, or long external-reference summaries | Compact to `ai-docs/ref/` or API-doc pointers |
| Project reading map | Stable task/topic -> docs routing maps mixed into `_index.md`; feature or status claims remain behavior inventory | `AGENTS.md`'s `## Project Orientation` section; discuss material mixed with status claims using the workflow manual's `### Discussion` posture |
| Work history | Done/dropped tickets, completed milestones, or stale session chronology | Compact to Git history, ticket archives, or roadmap pointers |
| Duplicated doc map | Long manual, module, or ticket indexes beyond start-here pointers | Compact to start-here pointers |
