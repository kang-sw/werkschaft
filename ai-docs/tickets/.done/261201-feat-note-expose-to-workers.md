---
title: "opt-in expose_to_workers note 플래그와 spawn된 worker 지시문 주입"
related:
  261117-feat-role-scoped-workflow-context: split from it by (1955)=a; it keeps manual modularization and agenda exposure
  261125-feat-ws-daemon-prompt-injection-mcp-output-budget: overlaps - daemon-side prompt injection and byte budgets; this ticket's block is uncapped (1969)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 6e1c83e21a31cf9f
sage-review-completeness-reviewed: 6e1c83e21a31cf9f
completed: 2026-12-01
---

# Opt-in expose_to_workers note flag injected into spawned worker instructions

## Background

Operational machine and clone rules live in notes (`heavy-work-sys-lock`,
`no-local-go-test-v3-*`, `remote-build-w5090`, `temp-artifacts-under-d-temp`,
`owner-cad-subagent-no-web-*`, and similar). A hosted lead sees them in its
`# Notes` block, but an `agent.spawn` child sees them only if its lead pastes
them into the brief or the child calls `workflow_manual` itself. Delegates and
grandchildren (for example a `ship-handler` spawned by a sub-lead) therefore
miss them, and every brief has to repeat "Relay to delegates".

`261117-feat-role-scoped-workflow-context` collected the broader owner
direction (role-scoped manuals, subagent-visible notes and agenda). Owner
decision (1955)=a splits the worker-visible note part out into this ticket.

Notes also carry lead-only context (handoffs, release state, owner-confidential
paths), so exposure is opt-in per note and never applies to an existing note
that has not been flagged.

Current state (survey 2026-12-01; the populator verifies):

- `wsnote.Record` (`agents-plugin-tool/internal/wsnote/record.go`) has
  `{Key, Value, Priority, WrittenAt, Visible}`; `Visible` is mute state, set
  only by `note.mute`/`note.unmute`, preserved by `note.write` on an overwrite.
  `Record.UnmarshalJSON` decodes through a shadow struct, so unknown fields are
  dropped on read and lost on the next rewrite.
- Storage: machine, clone, and worktree layers are one JSON file per layer
  rewritten whole by `wsnote.Write`/`SetVisible`; the repo layer is one file per
  key under `ai-docs/ws-notes/` (`repo_store.go`). The daemon keeps a
  memory-only `wsnote.Cache` (`cache.go`).
- `composeInstructions` (`wsagent/runner_instructions.go`) builds every
  `agent.spawn` child's appended system prompt (spawn system prompt, profile
  instructions, ws key line) on each non-attach start
  (`wsagent/runner_process.go`, the `composeInstructions(` call). It carries no
  notes today.
- `computeNotesBlock` (defined in `mcp/note_announcement.go#L34-L36`, called from
  `mcp/workflow_manual.go#L671` and `#L730`) renders `# Notes` for
  `workflow_manual`/`workflow_state` from `wsnote.ComputeIn`
  (`wsnote/inject.go`), which reads the note files directly, not the cache.

## Decisions

- **(1955)=a Split and opt-in (owner, 2026-12-01).** Worker-visible note
  injection is its own ticket. Exposure is an opt-in per-note flag
  `expose_to_workers`, default `false`; no existing note is exposed without an
  explicit write that sets it.
- **(1968)=ok An omitted `expose_to_workers` on `note.write` writes `false`,
  also on an overwrite (owner, 2026-12-01).** Each write states its own
  exposure; re-flagging is needed on every overwrite. Rejected: preserving the
  stored value on an overwrite as `Visible` does - a lead could rewrite an
  exposed note with lead-only content and expose it without opting in, against
  (1955).
- **(1969)=ok Inject in `composeInstructions` for every `agent.spawn` child, at
  any depth and for every profile, uncapped (owner, 2026-12-01).** A
  daemon-rendered block through a runner option hook (the `LeadManual`
  pattern), resolved against the child record's `Root`; each exposed visible
  note renders with its body, no tiering, no byte cap (opt-in keeps the set
  small; a cap would silently drop a binding rule;
  `261125-feat-ws-daemon-prompt-injection-mcp-output-budget` may budget it
  later). Rejected: a playbook or manual line asking children to call
  `note.query` - it depends on the child's compliance, the failure this ticket
  fixes; injecting only into profiles with ws tools - the rules bind a child
  without ws tools too.
- **(1973)=ok `[workers]` tag in the lead's `# Notes` block (owner,
  2026-12-01).** An exposed note carries `[workers]` after its layer tag in the
  body-listed and key-only tiers. Rejected: no marker - a lead would see
  exposure only through `note.query`.
- **(1974)=a Ship in a patch with an accepted fail-closed residual (owner,
  2026-12-01).** An older binary's rewrite drops the flag with no retained raw
  (neither T0 nor T2; release-compatibility row 10 pattern); the loss only
  stops worker exposure, never exposes a lead-only note, and one `note.write`
  restores it. Phase 1 adds a scenario row to
  `ai-docs/manuals/release-compatibility.md` citing (1974)=a, as rows 12 and 18
  do. Rejected: a per-layer sidecar exposure index (T0 for the flag, but an
  older binary's erase leaves a stale entry that would expose a later note
  reusing the key - fail-open); a T3 store-schema boundary (minor bump and
  track branch for a small feature).
- **(1975)=a A parented key's own `workflow_manual`/`workflow_state` `# Notes`
  block is unchanged here (owner, 2026-12-01).** Workers that call
  `workflow_manual` with their child key keep seeing every visible note of
  their root; what a parented key's manual shows is decided by
  `261117-feat-role-scoped-workflow-context`. Rejected: filtering non-lead
  parented keys, or every parented key, to exposed notes in this ticket - it
  would pre-empt 261117's role axis.
- **(1971) Store identity and cache key at spawn.** The hook resolves the
  child's layers with the config and state options the child's own ws session
  reads notes with (the environment its own `note.query` resolves;
  `cache.go#L54-L60`). A non-durable child starts with `spec.Env = environ()`
  (`runner_process.go#L264-L266`), the daemon's own environment, so there its
  options equal the daemon's zero-valued `wsconfig.Options`/`wsstate.Options`
  (`wsnote.ReadPaths`, `store.go#L70-L81`, `cache.go#L18-L31`); the durable
  path (no `spec.Env`) is traced by the implementer and resolved by the same
  rule; a durable child whose options differ simply gets its own
  fingerprint-keyed context. `Cache.Paths(id, root, ...)` falls back to zero
  options for an unbound id (`cache.go#L76-L84`), so the helper binds the
  context id with the child's options before `Paths`, or uses a `Paths`
  variant that takes the options. The cache context key is the child's root plus a fingerprint of those
  options, so two spawns on one root with different options do not evict each
  other's resolved paths (`Cache.Bind`/`Paths` drop `paths[id]` on a context
  change). Rejected: the daemon's own options unconditionally - a hosted
  caller's stores may differ (the reason `Cache.Bind` exists); keying by reply
  id - the `contexts` and `paths` maps grow per child with no unbind; keying by
  root alone - differing option sets thrash one entry.
- **(1972) Spawn reads the cache without `force`.** Writes that pass the
  daemon cache (`note.write`/`erase`/`mute`/`unmute` hand `s.notes` to the
  store calls, `note_tools.go#L37-L127`; the proxy host shares
  `sessions.Notes`, `cmd/ws-mcp/dashboard.go#L227`) are current at the next
  spawn; the repo layer's directory fingerprint already catches git-side
  changes. A note file edited by hand or by a ws-mcp process the daemon does
  not proxy reaches children only after the next forced refresh (dashboard
  Notes refresh or daemon restart). Rejected: a forced re-read of the three
  local layer files on every spawn - three scanned file reads per spawn
  against `performance.md` rule 1.

## Constraints

- **Opt-in only.** A note without `expose_to_workers: true`, or muted
  (`Visible == false`), never reaches a child's instructions.
- **Child root, not parent root.** Layers resolve against the child's `Root`:
  machine (global), clone (shared by every worktree of the project), the
  child's worktree layer, and the repo layer as checked out in the child's
  worktree. A lead's worktree-layer note does not reach a child in another
  worktree; the clone or machine layer is the way to expose across worktrees.
- **No block when empty.** Zero matching notes adds nothing to the
  instructions file (no heading, no hint).
- **Performance** (`ai-docs/manuals/performance.md`, rules 1, 4, 5): the spawn
  path reads notes from the daemon's in-memory `wsnote.Cache`, not the note
  files; the instructions file the start already writes carries the block, so a
  spawn adds no file write (a profile with no spawn system prompt, no
  instructions, and no ws tools writes no instructions file today and would
  gain one: `wsagent/runner_instructions.go#L18-L48`). A cold cache for an
  unseen root loads once, as the cache already does (a warm repo layer still
  lists and stats `ai-docs/ws-notes/` on every `Cache.Read`,
  `wsnote/cache.go#L165-L205`; the local layers are neither statted nor
  re-read without `force`).
- **Compatibility:** an older binary's rewrite of a note file drops the field
  (shadow-struct decode, whole-file rewrite for the three file layers;
  per-key rewrite for the repo layer, including another machine's older binary
  editing a tracked note; `wsnote/record.go#L44-L65`, `store.go#L206-L277`,
  `repo_store.go#L227-L250`; on the repo layer only a mute, unmute, or
  overwrite of that key rewrites it, other keys' files stay untouched). The
  loss fails closed: the note stops being exposed. Shipped in a patch as an
  accepted residual under (1974)=a.
- Out of scope: role-scoped manual modules, agenda exposure, and the content of
  a parented key's own `workflow_manual`/`workflow_state` notes block (stay with
  `261117-feat-role-scoped-workflow-context`; (1975)=a); hosted lead and
  companion instructions (`composeLeadInstructions`,
  `composeCompanionInstructions`) are unchanged.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin/, agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin/rsrc/, agents-plugin-wsflow/rsrc/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin/rsrc/, agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)

## Prior Decisions

- 261030-feat-note-layer-discipline-and-worker-readonly (2026-10-31, Result): "callTool denies note.write/erase/mute/unmute beside the role gate to every key where isTopLevelLead() is false ... The denial names the final-report hand-off" — bearing: constrains
- 260811-feat-note-visibility-mute (2026-08-11, Decisions): "Muted notes leave the injection entirely, including the cap budget. A muted note is excluded from the # Notes block and does not consume a notesInjectionCap slot" — bearing: supports
- 260823-feat-notes-postit-discipline (2026-08-23, Decisions): "Remediation verbs are relocate / erase - NOT mute. note.mute is a visibility flag only (data retained until note.erase)" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wsnote/record.go, store.go, repo_store.go, inject.go, cache.go; mcp/note_tools.go, server_schemas_collab.go; wsagent/runner.go, runner_instructions.go; cmd/ws-mcp/dashboard.go; lead-workflow-manual.md in both plugins, release-compatibility.md |
| scope.surface | cross-module | exported Record field, MCP tool schema, wsagent.Options hook, daemon wiring in cmd/ws-mcp |
| scope.new_public_symbol | yes | Record.ExposeToWorkers, a wsagent.Options hook field, an exported wsnote helper for the worker block |
| scope.new_type_contract | yes | Record JSON gains expose_to_workers; the runner hook func type |
| scope.test_surface | existing | wsnote/store_test.go, cache_test.go, inject_test.go; mcp/note_tools_test.go; wsagent/companion_prompt_source_test.go calls composeInstructions; harness-wording workflow-manual goldens if the manual changes |
| complexity.reuse_points | confirmed | LeadManual hook pattern, Cache.Paths/Read, CompareRecords, ComputeIn layer order |
| complexity.side_effect_risk | moderate | every spawned child's instructions change; the cache is read at spawn and never re-read for local layers without force, so a hand-edited or foreign-process write stays stale |
| risk.correctness | moderate | store identity for the child (daemon env vs the caller's bound config and cache home, cache.go#L54-L60), repo-layer stat per Read, whole-file rewrites round-trip the field |
| risk.fit | moderate | newAgentRunnerWithHooks takes no notes cache today; the 261117 ticket still lists subagent-visible notes |
| risk.test | moderate | remote builder only; daemon wiring test needs a spawned child's instructions.md and a read-seam counter |
| risk.security_or_contract | high | exposes operator notes to child prompts on any backend or provider; persisted record schema gains a field an older binary drops ((1974)=a accepted residual); omitted-writes-false changes overwrite semantics |

## Phases

### Phase 1: Stored flag, note tools, and spawn-time injection

Goal: a note written with `expose_to_workers: true` reaches every
`agent.spawn` child's instructions; no other note does.

1. **Record and storage (`internal/wsnote`).** Add
   `ExposeToWorkers bool` with JSON name `expose_to_workers` to `Record`, and
   to the `UnmarshalJSON` shadow struct (absent or `null` decodes `false`).
   Every layer round-trips it: `Write` and `writeRepoRecordFile` take it from
   the incoming record (they keep preserving `Visible` as today);
   `SetVisible`/`RepoSetVisible` keep the stored value; the `Cache` publishes
   it. There is no other in-process writer of note records: the dashboard
   Notes route is read-only (`mcp/dashboard_notes.go`, `wsdashboard/notes.go`;
   GET reads the cache, POST only refreshes), `wsmailbox` only resolves paths
   beside `notes.json`, `wsmeta` holds no notes, and `mcp/note_tools.go#L247`
   is the sole non-test `wsnote.Record` literal. The dashboard's `notes` JSON
   marshals `Record` whole, so it emits the new field with no route change.
2. **Tools (`internal/mcp`).** `note.write` items accept an optional boolean
   `expose_to_workers` (schema in `server_schemas_collab.go`, parse in
   `noteRecordsArg`); a non-boolean value is refused before any write; omitted
   writes `false` (1968). The `notes` property is `objectArrayProperty` with
   untyped `{"type":"object"}` items; `key`/`value`/`priority` appear only in
   its description string (`server_schemas_collab.go#L18`), and
   `noteRecordsArg` (`note_tools.go#L225-L250`) ignores undeclared item keys
   today, so the boolean needs its own explicit parse and description text.
   Only a top-level lead can set it: `note.write` is denied to every other key
   (`isNoteMutationTool`, `server_inventory.go#L512-L520`). `note.query` (the
   only read tool; there is no `note.search` tool, `handleNoteSearch` is its
   handler) shows the flag in text and JSON output; no new filter argument.
   JSON marshals `Record` whole, so the field appears with no code, while the
   text formatters `formatNoteSearch`/`formatNoteSearchTagged`
   (`note_tools.go#L589-L615`) print fields individually and need an edit; both
   read the layer files through `store.Load()`, not the cache. Tool
   descriptions mention the flag and that it exposes the note to spawned
   workers.
3. **Lead visibility.** `wsnote.Compute`/`ComputeIn` mark an exposed note in
   the `# Notes` block with a `[workers]` tag after its layer tag, in the
   body-listed and key-only tiers, so a lead sees which notes reach workers.
4. **Injection (`internal/wsagent`, daemon wiring).** Add a runner option
   (beside `LeadManual` in `wsagent/runner.go#L167-L175`, wired at
   `cmd/ws-mcp/dashboard.go#L771` inside `newAgentRunnerWithHooks`, which takes
   no notes cache today) that returns the worker-notes block for a root; the
   daemon implements it with a `wsnote` helper reading the daemon's
   `wsnote.Cache` for the child's `Root` under (1971) and (1972) (the daemon's cache is
   `sessions.Notes`, created at `dashboard.go#L93` and shared as
   `proxyHost.notes`; `Cache.Paths(id, root, refresh)` resolves layer paths per
   id and `Cache.Read(path, repo, force)` returns records sorted by
   `CompareRecords`; `wsagent` already reaches `wsnote` through `wsmailbox` and
   `wsnote` imports only `wsconfig` and `wsstate`, so no import cycle). `composeInstructions`
   appends the block after the profile instructions and before the ws key
   line, for every profile; an empty block appends nothing. Block shape:

   ```text
   # Worker Notes
   Binding operating rules exposed to spawned workers. An agent you spawn receives this block too.
   - [machine] heavy-work-sys-lock: <value>
   - [clone] remote-build-w5090: <value>
   ```

   Ordering, as `ComputeIn` orders visible notes: machine notes first in
   `CompareRecords` order, then the worktree, clone, and repo notes merged in
   one `CompareRecords` order; every exposed visible note renders with its
   body (no tiering). A hook error, a cache miss that cannot load, or a child
   with an empty or unresolvable `Root` degrades to the layers that resolve
   (machine only for an empty `Root`, as `ComputeIn` does) or to no block, and
   is logged, never failing the spawn.
5. **Docs.** Shipped surfaces that document `note.write` fields (the lead
   workflow manual and any playbook in `agents-plugin/` and
   `agents-plugin-wsflow/`, mirrored per `ai-docs/manuals/wsflow-mirroring.md`
   and bounded by `ai-docs/manuals/shipped-surface-boundary.md`) gain one line
   on `expose_to_workers`, in whichever plugin trees exist when this lands
   (`261130-refactor-drop-ws-plugin-unify-wsflow` retires `agents-plugin/`;
   whichever lands second keeps the line in the surviving tree). A manual
   edit regenerates the `harness-wording/*-workflow-manual.golden` files. `ai-docs/manuals/release-compatibility.md` gains the
   scenario row for the accepted fail-closed residual, citing (1974)=a (the
   older-writer drop path above, the fail-closed effect, and the one-write
   recovery, with source lines as rows 12 and 18 carry).

Verification (tests run on the remote builder per the `remote-build-w5090`
note, never locally):

- `wsnote`: round-trip of the flag through each layer; a pre-change record
  (no key) decodes `false`; `SetVisible`/`RepoSetVisible` keep it; `Compute`
  renders the `[workers]` tag.
- `mcp`: `note.write` with `true`, omitted, and a non-boolean value (refused,
  nothing written); an overwrite that omits the flag clears it; `note.query`
  shows it.
- `wsagent`: `composeInstructions` with a hook returning a block (present,
  between profile text and key line, opening with the `# Worker Notes`
  heading and the intro line of step 4), an empty block (file content unchanged
  from today), and a muted or unflagged note (absent); the hook receives the
  child's `Root`.
- Daemon wiring: a spawned child's `instructions.md` contains an exposed
  clone note and omits an unflagged one, with no note-file read on a warm
  cache (cache read-seam counter, as `cache_test.go` uses); a daemon
  `note.write` that sets the flag on a local-layer note shows in the next
  spawn's block without a forced refresh, and one that clears it removes the
  note from the next block (1972); a child with an empty `Root` spawns with
  machine notes only and no error.
- Docs: the `note.write` description and the lead workflow manual line name
  `expose_to_workers`; the plugin trees present at landing agree per
  `wsflow-mirroring.md`; the harness-wording goldens match the regenerated
  manual; `release-compatibility.md` carries the (1974)=a row with source
  lines.

### Result (f9c1727) - 2026-12-01

Implemented opt-in `expose_to_workers` note flag and daemon-side spawn-time `# Worker Notes` injection across all four note layers:

- `internal/wsnote`: added `Record.ExposeToWorkers` (`json:"expose_to_workers"`, absent/`null` decodes `false`), `[workers]` tag in `Compute`/`ComputeIn` for body and key-only tiers, empty-root guard and independent error collection in `ReadPaths`, `Cache.SetLoaders`, option-fingerprinted `Cache.PathsFor`, and `WorkerNotesBlock` (reading `Cache` without `force`, machine first then worktree/clone/repo in `CompareRecords` order, degrading partial errors to surviving layers).
- `internal/mcp`: documented `expose_to_workers` in `note.write`/`note.query` schemas, parsed optional boolean in `noteRecordsArg` (refusing non-boolean before any write; omitted writes `false` including on overwrite), and added `[workers]` tag in `formatNoteSearch`/`formatNoteSearchTagged`.
- `internal/wsagent` & `cmd/ws-mcp`: added `Options.WorkerNotes` hook wired in `newAgentRunnerWithHooks` from `sessions.Notes`, appended `# Worker Notes` in `composeInstructions` after profile instructions and before the ws key line for every profile, and degraded hook errors via `c.r.opts.Log` without failing spawn.
- Docs & compatibility: added `expose_to_workers` guidance to `lead-workflow-manual.md` in both `agents-plugin/` and `agents-plugin-wsflow/`, regenerated both `manifest.json` files and `harness-wording/*-workflow-manual.golden`, and added row 34 citing `(1974)=a` to `ai-docs/manuals/release-compatibility.md`.
- Verification on `w5090`: `go build ./...`, `go test -race -count=1 ./internal/wsnote/...`, `go test -count=1 ./internal/wsrsrc/...`, targeted `-race` tests in `internal/wsagent` and `cmd/ws-mcp`, full `internal/mcp` and `cmd/ws-mcp` (only pre-existing baseline failures observed), and `python3 -m unittest discover agents-plugin-wsflow/tests` all passed; `code-review-lite` returned `clean`.


## Resolution (2026-12-01)

Phase 1 completed in f9c1727: opt-in expose_to_workers flag on wsnote.Record, note.write/note.query support, [workers] lead visibility tag, daemon-side # Worker Notes injection for spawned workers, updated manuals/goldens, and release-compatibility.md row 34 citing (1974)=a. Verified remotely on w5090 and passed code-review-lite cleanly.
