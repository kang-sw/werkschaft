---
guide_summary: Workflow, child authority and config, HTTP requests (ws/curl) with stored-slot approval and credentials (ws/http_auth.request_secret), whiteboard and interactive views, tracker and wiki scopes, and capability diagnosis.
---

# Workflow Capabilities, Permissions, and Flows

Reference for core workflows, child authority boundaries, HTTP requests
and credentials, whiteboard and interactive views, tracker and wiki scopes, and
live capability diagnosis. Prefer calling `doc` and `config.list` to verify
live schemas and settings.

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
  `fs.write`, and `fs.edit` paths, relative or omitted `fs.glob` or
  `code.symbols` `path` values,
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

## Code Search (`code.symbols`)

`code.symbols` (tier 1) searches the session worktree's Tree-sitter code
index. Use `fs.grep` for literal text, regex, strings, logs, and comments
(`fs.grep` is pure text search and does not accept `kind` or `match_in`).

- **Outline mode (omit or empty `pattern`):** outlines definitions under
  `path` (`glob` narrows a directory) in path and line order. Accepts Group A
  definition kinds only (`kind` defaults to `def`), default `limit` 100 (max
  1000), and runs no tier 3 text scan. Group B and Group C kinds require
  `pattern`.
- **Pattern mode (`pattern` as RE2; `literal` and `case_insensitive` honored):**
  default `limit` 20 (max 1000); `offset`/`next_offset` page over tier 1
  confirmed, tier 2 candidate, then tier 3 text rows, exactly unless
  `index_status` is set or a note reports lower bounds.
- **Group A — definitions (code index):** `def` (matches every definition
  kind), `fn`, `method`, `type`, `const`, `var`, `macro`, `test`. Optional
  `match_in`: `name` (default; name and qualified name), `signature`, or `all`.
- **Group B — usages (pattern required; hybrid live-file):** `possible_call`,
  `import`, `type_ref`, `ref`. Each hit takes one kind by priority
  `possible_call` > `import` > `type_ref` > `ref`, and `ref` matches all four.
  Simple exact-name patterns (`^Name$` or `^(A|B)$`) match classified callee or
  identifier names; other patterns match source lines as regex.
  `possible_call` rows are `[syntactic-call]` (tier 1: direct call
  expressions) or `[possible-call]` (tier 2: indirect, callback, macro, or
  `ERROR`-touching), syntactic rather than LSP-resolved; a dotted match such
  as `obj\.Method` classifies its final identifier.
- **Group C — zones (pattern required; hybrid live-file):** `code`, `comment`,
  or `string`. Zones always match the original source-line regex, and
  classification skips leading spaces/tabs within the match before selecting
  the AST byte (or its final identifier for a dotted match).
- **`match_in` and mixed arrays:** `match_in` applies to Group A only. Without
  a definition kind, `signature` and `all` are argument errors and `name` is a
  no-op. Arrays may mix groups: rows are unioned, sorted by tier, path, start,
  end, and kind, and deduplicated; `match_in` applies to definitions only, with
  a note.
- **Hybrid execution, tier-3 gating, and bounds:** Groups B and C run a text
  prefilter (`git grep`) plus on-demand AST classification of up to 200
  candidate files in path order, stopping early once tier 1 rows pass
  `offset+limit`. Tuned languages are Go, TypeScript, TSX, JavaScript, and
  Python; other code grammars classify generically; other files are searched
  as text only. With a pattern, tier 3 text matches fill a short page only for in-scope
  files the index does not extract (other languages, files over 2 MiB) and
  files that failed to parse. Tier 3 widens to every in-scope file when the
  index is degraded (`index_status`: `downloading`, `offline`, `disabled`, or
  `partial`), when a row cap, the candidate-file cap, or an early exit cuts
  the classified search short, when more files failed to parse than are
  tracked by path, or when `respect_gitignore=false`. When tier 3 is skipped
  or narrowed, a note points to `fs.grep` for raw text. When classified rows
  fill the page, the text tier is skipped (`text: not_counted`). JSON omits
  `counts.text` and sets `text_counted: false`. A note flags lower bounds
  when scoped definitions or usage rows reach the 50,000-row cap, usage/zone
  kinds reach the 200 candidate-file cap or stop early once tier 1 rows pass
  `offset+limit`, or the text scan skips files (over 8 MiB, unreadable, or
  changed), stops at its 256 MiB budget, or stops at its 3s time limit—narrow
  `pattern`, `path`, or `glob`. The 3s limit covers the text scan and Git file
  listing. It excludes index refresh and usage classification. After
  the 3s limit, more matches may follow even on an empty page or one without
  `next_offset`.
  `respect_gitignore=false` widens the text tier and usage/zone candidates,
  never definitions, to ignored untracked files. `code.symbols` needs the
  session root's git worktree and refuses paths outside it, inside `.git`, or
  in nested repositories.
- **Output shape:** Text replies have YAML frontmatter (`query`, `kind`,
  `counts`, `showing`, `next_offset`, `index_status` when degraded, `notes`,
  `tip`), `@path` groups of `start-end` signature lines (usage and zone rows
  show the line tagged with their kind or `[syntactic-call]`/`[possible-call]`;
  text hits as `line: text`), and a `+N possible / +M text` footer.
  `format: "json"` returns `counts`, `files`, `cols` (`fi`, `s`, `e`, `k`, `t`,
  `qname`, `sig`), `rows`, `meta` keyed by row index, `next_offset`,
  `text_counted`, `index_status`, and `notes`. Text-hit lines are capped at
  1024 bytes plus an ellipsis even in `do`; otherwise direct text stops at
  whole rows within 4 KiB and direct JSON stops at whole rows within its byte
  budget, both with `next_offset` and a note, while `do` keeps rows whole and
  fails oversized replies.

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

## HTTP Requests and Credentials

`ws/curl` sends HTTP(S) requests from the daemon outside the shell's network
sandbox. It requires an open, writable hosted lead or subagent session.
Companion, board sidecar and web research sessions are excluded. A permission
denial reflects a live check. If `ws/doc` cannot find the tool, check live
authority first, since restrictions can hide it. Then check the daemon version
with `ws/runtime.read`. `v0.57.0` first exposed `ws/curl` to opted-in writable
top-level leads. `v0.57.1` removed that opt-in and added writable subagent
access and job tools.

- **Jobs.** By default the call waits up to 15 seconds for a direct response.
  Slower requests continue in the background. Use `async: true` or `wait_sec: 0`
  to detach immediately. After the completion notice, use the `curl_job_id` with
  `ws/curl.result` to read the response. Use `ws/curl.list` to find this
  session's jobs and `ws/curl.stop` to cancel a running job.
- **Files.** Set each file's `as` to `multipart` for form fields. For `data_url`
  or `base64`, supply a matching body placeholder (see `ws/doc`).
  The limits are 100 MiB total raw file input and 140 MiB for the encoded
  request body. Even with full authority, files
  stay within the workspace, session scratchpad or live path grants. Read
  grants cover uploads only. Protected credential files and hard links are refused.

### Using a Stored Slot

A slot is a stored credential scoped to a target. If several match, select
one by name or ID with `slot`. Requests without stored credentials skip
slot approval.

Only top-level interactive leads can directly use `default-shared` slots and
slots granted to their own session. Children cannot receive slot grants.
Every child request that uses a stored slot needs approval, even for a shared
slot or one granted to its lead. A valid initial call returns `pending` with
an `approval_id` before sending anything or starting a job.

If the slot allows delegation, the daemon first asks the nearest top-level
lead above the child with live access to that slot. The lead has 90 seconds
to answer with `ws/agent.decide_approval`. A denial is final. The daemon asks
the user if delegation is off, no lead qualifies, delivery fails, or the
lead loses access or times out before deciding. Parentless sessions ineligible
for direct slot access cannot request approval or use stored slots.

After `pending`, end your turn. A system notice tells you the decision.
If approved, repeat the identical call once within 90 seconds of approval.
Once you use that approval or it expires, you need fresh approval.

### Requesting Credentials

Only top-level interactive leads can use `ws/http_auth.request_secret` to propose
non-interactive authentication for any service allowed by HTTP auth policy,
including services beyond GitHub and GitLab. Propose a slot with non-secret
metadata only. A pending proposal creates no credential. The owner enters
secrets in the dashboard and the decision arrives by mailbox message.

Interactive sign-in starts only in Dashboard Settings and currently supports
GitHub Device Flow and GitLab PKCE. A daemon build without a built-in GitHub
client ID disables github.com Device sign-in. Personal access tokens (PATs),
GitHub Enterprise with an owner-supplied client ID and GitLab remain available.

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
