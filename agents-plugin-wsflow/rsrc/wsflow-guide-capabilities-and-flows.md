---
guide_summary: Core workflow flows, child authority and config boundaries, whiteboard and interactive views, tracker and wiki scopes, and capability diagnosis.
---

# Workflow Capabilities, Permissions, and Flows

Reference for core workflow flows, child authority boundaries, whiteboard and
interactive views, tracker and wiki scopes, and live capability diagnosis.
Prefer calling `doc` and `config.list` to verify live schemas and settings.

## Core Workflow Flows

The lead coordinates the user-facing workflow and hands bounded or
ticket-scoped execution to spawned playbooks:

- **Discussion:** handled directly by the lead under the workflow manual's
  `Discussion` and `Asking the user` rules (no separate discuss skill).
- **Ticket (`lead-ticket`):** draft or revise tickets, settle Open Decision
  Queue items with the user, and promote actionable tickets to `ready/` via
  `ticket-handler`. Read `convention.read(name: "ticket-conventions")` for
  ticket format and status rules.
- **Delegate (`lead-delegate`):** hand a bounded, settled task with nameable
  files to an executor (`delegate-implementer`, `ops-runner`, `prose-writer`,
  `explore`, `delegate-report`) and continue follow-ups on the same agent via
  `mailbox.send`.
- **Run (`lead-run`):** execute one `ready/` ticket per cycle via
  `ticket-worker` or `ticket-worker-elevated`, with opt-in parallel worktree
  execution (`ticket-batch-selector` plus `worktree.acquire`) and merge/review
  gates.
- **Review (`lead-review`):** run `review-handler` over a branch or
  `base..head` range and stamp the review ledger (`review.marker`,
  `review.stamp`).
- **Ship (`lead-ship`):** run the release gate, then a `ship-handler` release
  sublead that stops at the Final Gate and publishes once approved.
- **Other lead skills:** `lead-tune` (workflow tuning), `lead-mockup`
  (visual/interactive mockups), `lead-bootstrap` (project setup and template
  migration), `lead-revive` (inline post-compaction recovery),
  `lead-audit-doc` (fresh-reader document audit), and
  `lead-coauthor-paged-document` (paged document co-authoring).
- **Playbook profile (`workflow.profile`):** `direct` (default, base lead
  playbooks) or `orchestrate` (routes through sub-leads on hosts verified for
  nested subagent spawn; inspect `config.list`).
- **Hiring hosted peers:** see the workflow manual's `Hiring hosted peers` rules (`session.request_hire`, `session.roster`).

## Permissions and Child Authority

- **Authority levels:** spawned children run at `read-only` (default; blocks
  commits, file edits, worktree leases, and ticket writes), `workdir-write`
  (edits and commands inside the checkout), or `full`.
- **Non-escalation:** a child can never exceed its parent's authority, and any
  descendant it spawns is capped at its own authority.
- **Scoped exceptions:** an ancestor may grant extra paths, read-only
  commands, or widened authority (still capped at the ancestor's level) via
  `agent.grant` and withdraw them via `agent.revoke` (check `doc` for timing
  and parameter details).
- **Playbook roles:** `role: worker` playbooks receive a lead-scoped child key
  bound to the checkout; `role: delegate` and `role: leaf` keys are narrower
  (leaves also cannot commit or lease worktrees). Playbooks with
  `delegates: false` cannot spawn subagents.
- **Config and note boundaries:** child keys (`delegate` and `leaf`) can read
  live settings and the tuning catalog via `config.get` and `config.list`, and
  read notes via `note.query`. All config writes (`config.tune`), note
  mutations (`note.write`, `note.erase`, `note.mute`, `note.unmute`), and
  flow-owned merges (`git.merge`) remain lead-only.

### Spawn Directories and Path Grants

- **`cwd` vs. `worktree`:** `agent.spawn` and `agent.spawn_playbook` take `cwd`
  to set only the child's native working directory while leaving its session
  root and key unchanged. `worktree` (a Git checkout root) sets both `root` and
  `cwd` to that checkout, rebinds the child's session key to it, and overrides
  any supplied `cwd`.
- **Relative spawn arguments:** relative `cwd`, `worktree`, and `agent.spawn`'s
  `system_prompt_path` (and an omitted `cwd`) resolve against the caller's
  `WorkDir` when set, otherwise its session root.
- **Split bases when `cwd` differs from `root`:** `git.*` is root-bound, and
  relative `fs.read`/`fs.list`/`fs.grep`/`fs.glob` and default or relative
  local `exec.*` working directories resolve against the session root, while
  native tools and relative `fs.write`/`fs.edit` resolve against `cwd`. Use
  explicit absolute `fs.*` paths and an explicit absolute local `exec.*` `cwd`
  whenever `cwd` differs from the session root.
- **External `cwd` and grants:** a differing `cwd` grants no write or exec-`cwd`
  authority. On modern hosted local `exec.run`, `exec.shell`, and `exec.locked`,
  either a live `read` or `write` path grant (`agent.grant`) admits an explicit
  external `cwd` — even for writable shells, which are not OS sandboxes.
- **Root-confined and write-only boundaries:** legacy `exec.spawn` (and legacy
  `exec.shell` `command` calls) stay confined to the session root regardless of
  path grants. `fs.write` and `fs.edit` outside the session root require a
  `write` path grant; a `read` grant never permits writes.

## Whiteboard and Interactive Views

- **Session whiteboard:** shared live workspace between a top-level lead and
  user (`whiteboard.query`, `whiteboard.update`, `whiteboard.load`, all
  lead-only). Read `playbook.read(name: "whiteboard")` before first use for
  the `<wb:*>` command grammar.
  - Relevant `config.list` knobs: `workflow.whiteboard_enabled` (harness-
    bucketed; adds the whiteboard section to the workflow manual, though the
    tools work either way and a first successful update turns it on for the
    session), `workflow.prefer_diagram`, and `workflow.whiteboard_log_emoji`.
- **Interactive views (`<ws:view>`):** server-sanitized sandboxed frames
  rendered in chat, whiteboard panels (inside `<wb:raw>`), and Messenger.
  Read `convention.read(name: "ws-view")` for supported `<v:*>` components,
  Mermaid diagram beats, tones, and state expressions.
- **Companion animation clips:** read
  `convention.read(name: "ws-companion-anim-clip")` for shipped clip format
  and authoring rules.

## Trackers and Wikis

- **Trackers (`tracker.query`, `tracker.update`):** manage personal and
  git-shared team stores. Restricted to top-level leads and a store's support
  conversation (workers report progress to their lead instead; support
  conversations cannot send `<tk:sync/>` or store admin commands).
  - Read `playbook.read(name: "tracker")` before first use; rarer tasks use
    `tracker-assign`, `tracker-admin`, or `tracker-hooks`.
  - `workflow.tracker_enabled` (harness-bucketed in `config.list`) adds the
    tracker section to the workflow manual; the tools still work in top-level
    leads either way.
- **Wikis (`wiki.query`, `wiki.update`):** Markdown or HTML pages stored in
  tracker stores, linked via `[text](wiki:<name>/<path>)`. Same top-level lead
  and store-support boundary as trackers.

## Runtime Capability Diagnosis

Before claiming a capability is missing or unsupported, check live discovery:

- `doc(query: "...")` or `doc(tool: "...")`: authoritative check for tool
  existence, role visibility, and exact parameter schemas.
- `config.list` and `config.get`: authoritative check for supported knobs,
  scopes, harness variance, worktree profiles, remote offload profiles, and
  tier routing (`agent.tier_routing`, `agent.tiers`).
- `runtime.read`: daemon `version` and `source_commit` for compatibility
  checks.
- `project_tree`: project document map and active ticket inventory.
- `playbook.read`, `convention.read`, and `infra.read`: inspect bundled
  procedures, conventions, and guide topics on demand.

### Bootstrap template access

Hosted leads receive the exact shipped `AGENTS.template.md` and `WORKFLOW.md`
appended to `/lead-bootstrap` and `playbook.read(name: "lead-bootstrap")`.
Leads and delegated subagents can read each source independently through
`infra.read(name: "lead-bootstrap-agents-template")` and
`infra.read(name: "lead-bootstrap-workflow")`.
Local `skills/lead-bootstrap/` files are the standalone fallback when MCP is unavailable.
