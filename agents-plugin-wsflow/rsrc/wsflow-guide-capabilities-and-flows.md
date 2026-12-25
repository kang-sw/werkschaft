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

- **Mutually exclusive `cwd` and `worktree`:** Ordinary `agent.spawn` and
  `agent.spawn_playbook` calls accept either `cwd` or `worktree`, rejecting
  calls that supply both. Pass `worktree` alone (omitting `cwd`) to bind a Git
  checkout root.
- **Session key binding:** With `cwd`, the native process runs in `cwd`, and
  the freshly minted child session key binds to the session root. With
  `worktree`, both the session root and `cwd` match that checkout, and the
  freshly minted child session key binds to the worktree. `git.*` remains
  bound to that session root.
- **Relative spawn arguments:** Relative `cwd`, `worktree`, and `agent.spawn`
  `system_prompt_path` values (plus an omitted `cwd`) resolve against the
  caller's `WorkDir` when set, and otherwise against the caller's session root.
- **Split-session refusals:** When `cwd` differs from the session root,
  pre-handler guards refuse relative `fs.read`, `fs.list`, `fs.grep`,
  `fs.write`, and `fs.edit` paths, relative or omitted `fs.glob` `path` values,
  and omitted or relative working directories on local `exec.run`, `exec.shell`,
  and `exec.locked` (including `hold` mode), legacy `exec.spawn`, and legacy
  `exec.shell` `command` calls. Each refusal names both `session root` and `cwd`
  so callers can retry in one turn with an explicit absolute `path`, explicit
  absolute `cwd`, or explicit absolute `working_dir` for legacy forms.
- **Preserved surfaces:** Same-root sessions keep existing relative path and
  default working-directory resolution. Remote-profile `exec.run`, `exec.shell`,
  and non-`hold` `exec.locked` calls continue mapping relative `cwd` values into
  the synced remote root. `git.*`, `tickets.*`, `worktree.*`, and Rig Studio
  pack reads keep their existing behavior.
- **External `cwd` and grants:** A differing `cwd` carries zero write or
  exec-`cwd` authority. On modern hosted local `exec.run`, `exec.shell`, and
  `exec.locked`, either a live `read` or `write` path grant (`agent.grant`)
  admits an explicit external `cwd`, including writable shells without OS
  sandboxing.
- **Write-only and root-confined boundaries:** `fs.write` and `fs.edit` outside
  the session root require a `write` path grant. A `read` grant leaves external
  `fs.write` and `fs.edit` denied. Legacy `exec.spawn` and legacy `exec.shell`
  `command` calls stay confined to the session root regardless of path grants.

## Code Search (`fs.grep` `kind`)

Passing `kind` (a string or non-empty array) switches `fs.grep` to symbol mode:
default `limit` 20 (max 1000); `offset`/`next_offset` page exactly over tier 1
confirmed, tier 2 candidate, then tier 3 text rows; `mode`, `before`, `after`,
and `context_lines` must stay at their defaults. Drop `kind` for raw text
search.

- **Group A — definitions (code index):** `def` (umbrella over all), `fn`,
  `method`, `type`, `const`, `var`, `macro`, `test`. Optional `match_in`:
  `name` (default; name and qualified name), `signature`, or `all`.
- **Group B — usages (hybrid live-file):** `possible_call`, `import`,
  `type_ref`, `ref`. Every non-definition hit gets exactly one kind by priority
  `possible_call` > `import` > `type_ref` > `ref`; `kind: "ref"` is the
  umbrella returning all four (rows carry the concrete kind). Definition-name
  sites are never Group B. `possible_call` rows are tagged `[syntactic-call]`
  (tier 1: direct calls, member calls `x.Foo()`, `new Foo()`) or
  `[possible-call]` (tier 2: indirect callee, callback argument, macro, or
  parse-error-adjacent). Classification is syntactic, not LSP/type-resolved:
  indirect, callback, and macro calls may be missed or over-reported (the reply
  carries that caveat as a note).
- **Group C — lexical zones (hybrid live-file):** `code`, `comment`, `string`
  (zone of the match's start). Groups B and C are independent: an import path
  string is both `import` and `string`.
- **`match_in` and mixed arrays:** `match_in` applies to Group A only. On pure
  Group B/C queries, `signature` and `all` return an argument error while `name`
  is accepted as a no-op. Mixed Group A + B/C arrays union both paths,
  deduplicate, and apply `match_in` to definition kinds only (with a note).
- **Hybrid execution and bounds:** Group B/C runs a text prefilter over live
  worktree files (dirty edits are seen immediately; nothing is indexed), then
  on-demand AST classification of each regex match. Tuned rules cover Go,
  TypeScript/TSX, JavaScript, and Python; other code grammars use generic
  node-type rules; data/markup files and unavailable grammars are answered only
  by tier 3 text rows. At most 200 candidate files are classified, and
  classification may stop early once tier 1 rows fill the page; either case (or
  a row cap) makes counts lower bounds with a leading note—narrow `pattern`,
  `path`, or `glob`. Tier 2 also covers rows touching parse errors. Tier 3 text
  rows (`k: text`) fill short pages and may include lines outside the requested
  zone.
- **Output shape:** Text replies carry YAML frontmatter (`counts`, `showing`,
  `next_offset`, `notes`) and `@path` groups of `start-end line [tags]` rows;
  Group B/C rows show their kind as a tag (`possible_call` shows
  `[syntactic-call]`/`[possible-call]`). `format: "json"` gives tabular rows
  `cols: [fi, s, e, k, t, qname, sig]`.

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
