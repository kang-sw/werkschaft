---
title: "부모가 하위 에이전트에 좁은 권한 예외를 MCP로 직접 부여·회수 (ws/agent.grant)"
related:
  261115-feat-ws-permission-profile: "related, not a prerequisite: D3 supersedes its Decision 3/11 'agents cannot runtime-raise children' clause for agent.grant on agent.spawn children only (owner 2485=a); Phase 1 records the exception in its Decision 3 and Phase 5 verification; its open Phase 5 cross-path child ceilings must keep this ticket's grant ceiling checks"
  261115-feat-ws-worker-profile-session-spawn: "related, not a prerequisite: its Decision 6 user-only raises stay intact; D3 limits grant elevation to agent.spawn children, so hired workers are never elevated by agents"
  261115-feat-ws-whiteboard-agent-card: "related, not a prerequisite: its Decision 6 user-only raises stay intact for the sessions it covers (D3 limits grant elevation to agent.spawn children)"
  261117-feat-ws-agent-tools-mailbox-routing: "done; source of agent.* routing, explicit spawn authority and the worker-side explicit-level persistence this ticket extends"
  261123-bug-ws-exec-cutover-worker-authority: "done; origin of the read-only exec allowlist policy that extra_commands extends"
  261123-bug-ws-exec-readonly-external-exec: "done; read-only exec launch rules that extra_commands must keep"
  261117-feat-ws-exec-tools: "done; exec.run/exec.shell cwd confinement that extra_paths extends"
  261117-feat-ws-harness-capability-catalog: "done; per-harness capability facts consulted for Layer 2"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: f5a38ed30b00f742
sage-review-completeness-reviewed: f5a38ed30b00f742
completed: 2026-12-06
---

# Parent-granted narrowed capability exceptions for descendants (ws/agent.grant)

## Background

A spawned agent's reach is fixed at spawn: `authority` (read-only,
workdir-write, full) capped at the parent's level
(`wsagent/agent_spawn.go:44-50,135-141`), a session root that confines exec
cwd (`execjob/execjob.go:677-705`) and workdir-write file mutation
(`wsfs/files.go:114-155`), and, for read-only children, a bare-name exec
allowlist (`execjob/readonly_policy.go:33-39,58-70`). When a child hits a wall
that its parent could lift (it needs to write a folder outside its root, read
from an external checkout as its exec cwd, or run one safe command missing from
the read-only allowlist), the only way out today is respawning at a wider
authority, which discards the child's context and grants far more than needed.
Raising a live child is user-only (`wsagent/permission.go:42-53`); agents may
only lower (`permission.go:233-235`).

Goal: a parent or ancestor that already holds a capability can give one owned
descendant a narrowed exception directly through MCP, revoke it explicitly,
and see what is active. Path and command exceptions take effect immediately
in daemon-owned enforcement and, where a harness has its own sandbox, widen
that sandbox at the next idle boundary without losing the child's session.
Authority elevation applies at that idle restart, because a worker's
authority is bound at launch (D6). Every narrowing (revoke or cascade) applies
to daemon enforcement immediately.

Owner-settled policy (whiteboard 2484, 2485; not re-asked):

- 2484=a: two-layer enforcement. Layer 1 is daemon enforcement, effective
  immediately (`exec.run`/`exec.shell`, exec cwd validation, the read-only exec
  policy, the MCP permission gate, ws file-write tools). Layer 2 widens a native
  harness sandbox only when needed, through an idle-safe restart that keeps the
  session/thread resume id. Each harness's ability is verified in code; a
  harness with no path-widening control gets the daemon-only fallback.
- 2485=a: pinpoint grants. Dimensions: `extra_paths` (read or write, bounded by
  the granter), `extra_commands` (bare names, read-only children, existing
  injection/redirection/dangerous-flag guards kept), optional `authority`
  elevation (read-only → workdir-write → full). Lifetime is the child session's
  lifetime, surviving sleep, restart and compaction, with explicit revoke.
- Invariant: a grant ⊆ the granter's current effective authority and scope,
  extending `wsagent/agent_admission.go:33-90`. Only a strict ancestor may grant
  or revoke, only for an owned descendant; never a peer, an ancestor or itself.
  Every grant and revoke is audited, active grants are exposed in `agent.list`
  and status, and the child is notified.

## Decisions

### D1. Tool surface: `agent.grant` and `agent.revoke`; inspection through `agent.list`

New tools in `mcp/toolsot/19_agent.d.ts` (then `go generate`):

```ts
/** Give an owned descendant a narrowed capability exception within your own
 *  reach. Paths and commands take effect for ws tools at once; authority and
 *  native harness widening apply at its next idle restart. Text by default;
 *  format=json for structured output.
 *  @tier 2  @brief Grant a descendant extra paths, read-only commands or authority within your reach. */
function grant(args: {
  session_key: string;
  /** Descendant address (id:<id>), as agent.spawn returned it or agent.list shows it (subtree rows included). */
  address: string;
  /** Absolute existing paths; access read or write. @maxItems 16 */
  extra_paths?: Array<{ path: string; access: "read" | "write" }>;
  /** Bare program names for a read-only descendant's ws exec. @maxItems 16 */
  extra_commands?: Array<string>;
  /** workdir-write or full; capped at your level and its parent's. */
  authority?: string;
  /** Why; shown to the descendant and kept in the audit history. */
  note?: string;
  format?: string;
}): Record<string, unknown>;

/** Revoke a grant on your descendant that you, or a session below you, made. Takes effect
 *  for ws tools at once; native narrowing restarts it at its next turn boundary.
 *  @tier 2  @brief Revoke one grant by id, or all grants, from a descendant. */
function revoke(args: {
  session_key: string;
  address: string;
  /** Grant id from agent.grant or agent.list. Exactly one of grant_id or all. */
  grant_id?: string;
  all?: boolean;
  format?: string;
}): Record<string, unknown>;
```

- At least one of `extra_paths`, `extra_commands`, `authority` is required; an
  empty grant is refused before any write. One call creates one grant id
  (`g<n>`, per-child monotonic counter); the result echoes the id, what was
  stored, what was a no-op (for example a command already on the allowlist),
  and the Layer 2 state (`native: applied | pending-idle-restart |
  daemon-only (<harness>)`).
- Inspection is an additive `grants` member on `wsagent.AgentChild`
  (`wsagent/agent_tools.go:145-165`), filled in `AgentList`
  (`agent_spawn.go:581-625`), plus an additive `subtree_grants` member. That
  member holds the active grants on that child's descendants, each row
  carrying the target address, label, grant id and granter, capped at 32 rows
  plus a remainder count. `AgentList` lists direct children only
  (`agent_spawn.go:581-583`), so `subtree_grants` is how a grandparent granter
  finds the address and grant id it needs to inspect or revoke deeper grants.
  The array shape of `agent.list` stays unchanged. The compact text adds one
  `grants:` line per child with active grants and one `subtree grants:` line
  when its subtree has any. Rejected: a separate `agent.grants` tool.
  `agent.list` already is the caller's view of its children, and a second
  inspect tool grows the catalog for no new capability.
- Tier 2 (on demand) over tier 1: grants are exceptional; tier 2 keeps the
  default catalog lean while `ws/doc` discovers them.
- Tool text names no ticket, commit or repo path
  (`ai-docs/manuals/shipped-surface-boundary.md`).
- Wiring: `mcp/agent_tools.go:47-52` (`isAgentTool`) and both dispatch arms
  (lead path near `agent_tools.go:119-140`, worker forward near `:213-235`),
  `mcp/server_dispatch.go:556`, the daemon worker route
  `wsagent/agent_delivery.go:917-936`, `wsagent/builtin.go:156`
  (`AgentWSTools`) and the agy direct-tool list `wsagent/agy.go:71`.
- Read-only sessions cannot grant or revoke. `agent.grant` and `agent.revoke`
  join `readOnlyRefusedTool` (`mcp/permission_gate.go:25-33`). Today that list
  does not cover `agent.*`, and `AgentWSTools` gives agent tools to every
  child whatever its authority (`builtin.go:152-162`). The daemon route
  repeats the check against the caller's current level, so a forwarded call
  cannot bypass it. Consequence: every granter is at workdir-write or above.

### D2. Ownership: strict ancestor of a hosted descendant

- The caller is identified by its `AgentCaller.Parent` (`ParentRef`), the
  identity `ownAgent` compares (`agent_spawn.go:358-366`). The target must be a
  strict descendant: walk the target's `Parent` chain through
  `memoryRecordOf` until a link equals the caller's `ParentRef`, generalizing
  `ownAgent` from one hop to the full chain (the same walk
  `compactDescendant` does by reply id, `wsagent/compaction.go:402-414`). Self,
  peers, ancestors, unknown ids and closed targets are refused before any
  write, with one error naming the rule.
- **Record-less leads** (an external CLI lead with no hosted record) may grant
  to their hosted descendants. Their ceiling is the detached-lead fallback
  `agentCeiling` already applies to their spawns (workdir-write,
  `agent_admission.go:41-47`). Their reach root is their key's root
  (`AgentCaller.Root`). Their granter identity is the lead's reply id. They
  have no record that can close or narrow, so D4's granter-liveness check
  treats them as live; their grants end with the target, by revoke, or by
  cascade from the target's direct parent (D4).
- **Targets**: open hosted descendants with an explicit permission selection.
  Every `agent.spawn` child has one (`agent_admission.go:136-138`). A target
  whose level is legacy-derived is refused, because storing grants would mean
  writing the derived level back, which permission-profile Decision 8 forbids
  (the body requires `permission_level`, `permission_store.go:143`).
- Revoke: the original granter or any strict ancestor of the granter that is
  also an ancestor of the target may revoke. A sibling branch cannot revoke
  another branch's grant.

### D3. Subset rule: a grant ⊆ the granter's current effective reach

Checked at grant time against the granter's current memory state, under the
locks in D4's lock order (the target's admission write lock, then read locks
up its Parent chain to the granter, as `holdParentAdmission` does at
`agent_admission.go:24-31`):

- **Paths.** Absolute, no NUL, no `~`, must exist. Canonicalized with
  `wsfs` `realPath` semantics (`wsfs/files.go:81-111`: EvalSymlinks; dangling
  symlinks refused); the canonical path is stored and enforced.
  - `read`: allowed anywhere the granter can read through ws tools. That is
    the whole filesystem minus the provider credential store, which is how
    `fs.read`/`fs.grep`/`fs.list` treat absolute paths at every authority
    (`mcp/server_fs.go:20-25`).
  - `write`: requires the target's level ≥ workdir-write, counting an
    authority elevation in the same call, which applies at the restart. Every
    granter is ≥ workdir-write (D1). The canonical path must lie
    inside the granter's session root or one of the granter's own active
    `write` grants. A `full` granter may grant any path.
  - Always refused, at any level: paths the provider credential protection
    denies (`wsdashboard/fs_provider_credentials.go:101-127`, `DeniesName`/
    `CheckPath`) and the daemon's own state directory. A grant there would let
    a child edit permission records, keys or other sessions' state.
- **Commands.** Only for a target whose effective level is read-only;
  otherwise refused as meaningless (its exec is not allowlisted). Each entry is
  a bare program name: no `/`, no whitespace, no shell metacharacters, matching
  the existing bare-name rule (`readonly_policy.go:58-70`). A name already on
  `readOnlyPrograms` is a reported no-op, so its per-program flag checks keep
  governing it. A hard-deny set is never grantable: shells (`sh`, `bash`,
  `zsh`, `dash`, `fish`, `ksh`, `csh`, `tcsh`), command launchers (`env`,
  `xargs`, `sudo`, `su`, `doas`, `nohup`, `timeout`, `nice`, `exec`, `eval`,
  `command`, `builtin`, `time`, `watch`) and general interpreters (`python`,
  `python3`, `node`, `deno`, `bun`, `perl`, `ruby`, `php`, `lua`, `osascript`,
  `awk`, `gawk`, `tclsh`). Such a grant would erase the read-only label in a
  single word. Every granter is at workdir-write or above (D1) and already
  runs unrestricted shells, so any other name is within its reach.
- **Authority.** `workdir-write` or `full`, strictly above the target's current
  level (equal or lower is refused: lowering stays `SetPermissionLevel`'s job),
  and ≤ min(granter's current level per `agentCeiling`
  (`agent_admission.go:38-71`), the target's direct parent's current level).
  The second bound keeps `childAdmission` (`agent_admission.go:122-144`)
  admitting the target at its next launch when the granter is a grandparent or
  higher. Only targets whose selection has `agent.spawn` delegated-authority
  provenance (`delegatedAuthority: true`, `agent_spawn.go:190-208`) may be
  elevated. Sessions hired or launched by the user (worker-profile hires,
  dashboard-launched workers) keep user-only raises, as
  261115-feat-ws-worker-profile-session-spawn Decision 6 and
  261115-feat-ws-whiteboard-agent-card Decision 6 require. Path and command
  grants are not raises and apply to any target in D2.
- **Supersession, recorded explicitly.** Authority elevation reverses, for
  `agent.grant` on `agent.spawn` children only, the clause "Agents cannot
  runtime-raise themselves or children" in 261115-feat-ws-permission-profile
  Decision 3, and that ticket's user-only raise in Decision 11. Basis: owner
  2485=a lists authority elevation (read-only → workdir-write → full) as a
  grantable dimension. It is the same parent-bounded act as the sanctioned
  `ws/agent.spawn` exception in Decision 3 (a child at its parent's level,
  `full` included), applied to a live child. `full` elevation is therefore
  announced, not queued. Grant elevation does not route through
  `authorizePermission` (`permission.go:40-53`), whose user-only rule (with a
  user acknowledgement for any `full` selection) stays unchanged for every
  other raise path. Phase 1 records this exception in permission-profile
  Decision 3 and its Phase 5 verification ("rejected model raises" gains
  "`agent.grant` elevation of an `agent.spawn` child within the ceiling is an
  exception, not a raise"). That mirrors how the `agent.spawn` exception was
  recorded from agent-tools Decision 13, so a Phase 5 implementer does not
  write fixtures that reject this feature.
- Caps: ≤ 16 entries per dimension per call and ≤ 32 active paths plus 32
  active commands per target; beyond that the call is refused. This bounds
  memory, the permission body and Claude `--add-dir` argv.

### D4. Transitivity and cascade

- A grant counts as part of the target's own reach. A granted workdir-write
  child may pass a granted write path on to its own descendants (D3 checks
  against the granter's active write grants), and its spawn ceiling uses its
  applied level. Commands never chain: they apply only to read-only targets,
  and read-only sessions cannot grant (D1).
- Narrowing cascades eagerly. Triggers:
  - a session's own reach narrows (its level is lowered, one of its grants is
    revoked, or it closes): every grant it issued is revalidated against its
    new reach, recursively down the tree;
  - a target's direct parent's level is lowered: that parent's children's
    authority grants are revalidated against the parent's new level, whoever
    issued them, because D3 bounds elevation by the direct parent.

  A grant that no longer fits is revoked with reason `granter-narrowed`,
  `parent-narrowed` or `granter-closed`, audited and notified like an
  explicit revoke. Hooks: `setPermissionLevel` (`permission.go:237-314`), the
  lead permission-change path, the revoke path itself, and record close.
- **Lock order** (avoids the inversion with `setPermissionLevel`, which takes
  the target's admission write lock and then its parent's read lock,
  `permission.go:244,279-280`): always descendant first, then ancestors
  upward. A grant or revoke takes the target's write lock, then read locks up
  the Parent chain to the granter; it never takes a lock on an ancestor before
  a descendant. The cascade never runs under the narrowed session's lock.
  After the narrowing write commits and its lock is released, the narrowed
  session collects the affected targets from memory. Each target's revocation
  is then posted to that target's own conv loop (`r.act`) and acquires that
  target's locks in the same order. A `-race` fixture runs grant, lowering
  and cascade concurrently (Phase 1).
- Defense in depth: Layer 1 also ignores, at use time, any path or command
  grant whose hosted granter record is no longer open. This is a memory-only
  check. Record-less lead granters count as live (D2).

### D5. Storage: additive `capability_grants` member in the permission body

- Per target, in the existing permission selection body (memory slot
  `permissionSelection`/`permissionSlot`, `wsagent/permission_store.go:19-53`;
  SQLite `PutPermission` through `writePermissionSelectionAs`,
  `permission_store.go:343-393`; the legacy file path preserves members,
  `:207-246`). Shape:

  ```json
  "capability_grants": {
    "next_id": 4,
    "base_level": "read-only",
    "active": [{"id": "g3", "by": "<granter reply id>", "at": "<rfc3339>",
                "paths": [{"path": "/abs/canon", "access": "write"}],
                "commands": ["make"], "authority": "workdir-write",
                "applied": false, "note": "..."}],
    "history": [{"id": "g2", "op": "revoke", "by": "...", "at": "...",
                 "reason": "explicit|granter-narrowed|parent-narrowed|granter-closed|superseded",
                 "summary": "..."}]
  }
  ```

- One `PutPermission` per grant or revoke (storage type 2: memory-first, one
  commit per change, `ai-docs/manuals/performance.md`). Readers use the memory
  slot only, so Layer 1 checks do no I/O. `history` keeps the last 32 entries.
- **Authority elevation is stored pending, then applied at the restart.** The
  grant is persisted with `"applied": false` and sets only `dirtyGrantLaunch`
  (D7), never `dirtyPermission`. `permission_level`, `workerPermissionLevel`
  and every Layer 1 gate keep the launch level until the idle apply. Then, on
  the target's conv loop, the effective level is written to `permission_level`
  through the worker path `setPermissionLevel` uses (the
  `writePermissionSelection` call at `permission.go:289`, then
  `workerPermissionLevel` at `:299-305`), the grant flips to
  `"applied": true`, and `stopProcess` restarts the target. Every existing
  level reader (`childLevel`, `agentCeiling`, `AgentList` authority, launch
  args, the MCP authority closure in `mcp_session.go:262-359`,
  `readOnlyAuthority`, `childAdmission`) then switches at once, with no
  per-reader grant folding and no early widening. A pending elevation revoked
  before apply is simply removed. Rejected: keeping `permission_level` at base
  and folding grants into every reader. That needs six or more readers
  changed, and missing one silently under- or over-authorizes.
- `dirtyGrantLaunch` is memory-only, so the stored `"applied": false` is the
  source of truth. On record load, daemon restart and holder reattach, any
  pending elevation re-arms `dirtyGrantLaunch`, and a launch that finds one
  pending applies it first. The apply itself re-checks both D3 bounds (the
  granter's current level and the target's direct parent's current level)
  under D4's lock order. A grant that no longer fits is dropped as
  `granter-narrowed` or `parent-narrowed` instead of being applied.
- Levels: `base_level` is the level from the last non-grant write. Applied
  effective level = max(base_level, applied authority grants). Revoking an
  applied authority grant writes the recomputed level immediately
  (narrowing, D7), never above the current ceiling.
- **Non-grant level writes reconcile live.** Any path that writes the level
  other than a grant apply or revoke rebases `base_level` to the written level
  and marks every authority grant on the target superseded (history reason
  `superseded`). This covers `setPermissionLevel` (user raise or agent
  lowering), a native-mode raise, and a lead permission change. Path and
  command grants survive unless D4 revalidation removes them. A later revoke
  therefore never re-raises above a user's or agent's lowering and never undoes
  a user's raise. The same reconcile runs on load when the stored level
  disagrees with the grants (for example after an older binary wrote it); the
  stored level wins. Fail-closed when lowered; never raises.
- Lifetime: the body lives with the record, so grants survive sleep, daemon
  restart, compaction and harness resume, and disappear when the record
  closes. No separate store and no TTL: lifetime is the child session's
  (owner 2485).

### D6. Layer 1: daemon enforcement (paths and commands immediate)

The hosted MCP binding gains a live `Grants` view read from the target's memory
slot, beside the existing live authority closure (`bindDurableMCP`,
`wsagent/mcp_session.go:262-359`):

- **Exec cwd** (`mcp/server_exec_hosted.go:114-185`): a cwd that falls outside
  root is accepted when its canonical form lies inside an active path grant
  (read or write). `execjob.ResolveWorkingDir` (`execjob.go:677-705`) gains a
  roots-list variant; the existing single-root call stays for every other
  caller. `exec.shell` resolves its cwd inside `ShellLaunch` and
  `ReadOnlyShellLaunch` (`server_exec_hosted.go:150-159`), so the extra roots
  are passed into those launch functions too, not only into the
  `ResolveWorkingDir` call.
- **Read-only exec programs**: `ReadOnlyArgvLaunch`/`ReadOnlyShellLaunch`
  (`readonly_policy.go:528-600`) take an extra-program set. The bare-name check
  admits a granted name; every parser rule stays (no `$`, no backticks,
  redirects limited to `2>&1`, `>/dev/null`, `2>/dev/null`, re-quoted
  serialization, segment checks: `:290-341`), as do the allowlisted environment
  (`:451-497`) and absolute PATH resolution (`:503-521`). Granted names have no
  per-program flag table. Their argv passes the generic guards only, and that
  is why D3's hard-deny set exists.
- **File writes**: `wsfs.Files` (`wsfs/files.go:36-49`) gains canonical
  `ExtraWriteRoots`. `writable()` (`:114-155`) accepts a target whose
  `realPath` lies inside realRoot or any extra write root. Protection checks
  (credential store, protected parents) run unchanged. Read grants add no
  fs-read change: ws reads already reach absolute paths.
- **Permission gate** (`mcp/permission_gate.go`): the only tool-list change
  is D1's addition of `agent.grant`/`agent.revoke` to `readOnlyRefusedTool`.
  Program admission happens only in `ReadOnly*Launch`. `refuseBoundReadOnlyExec`
  (`:75-98`) checks no program names and needs no change. It does refuse all
  exec for a worker bound at a higher level that is now read-only, until it
  restarts, so commands granted to a just-lowered child take effect only after
  that restart. The grant result and the child notice report this case as
  `pending-idle-restart`. So do write paths that depend on a pending
  elevation in the same call: `wsfs` `writable()` still sees the launch
  authority (`files.go:115-117`) until the apply.
- **Authority**: an elevation stays pending (D5). `workerPermissionLevel`,
  `readOnlyAuthority` and `FileWriteSession.AuthorityForCall`
  (`wsfs/file_intent.go:29-53`) keep the launch level, so the child's existing
  exec, file writes and read-only refusals are unchanged until the idle
  restart applies the new level to every gate at once. It is neither widened
  early nor cut off. A revocation of an applied elevation narrows at once: the
  level write makes `readOnlyAuthority` refuse immediately, and
  `AuthorityForCall` fails closed (no `LiveAuthority` for workers) until the
  restart at the lower level. That is the same behavior as today's lowering.

### D7. Layer 2: native harness widening at an idle-safe restart

- **Widening** (path grants a harness can express natively, or a pending
  authority elevation) sets a new conv flag, `dirtyGrantLaunch`, and never
  `dirtyPermission`, which would restart at turn end even with background work
  running (`runner_events.go:798-845`). It is applied only when the target is
  not working: `workingLocked()`
  (`agent_admission.go:202-204`: no turn, no harness background task, no hold,
  no owned live exec). It is checked on grant and wherever `workingLocked()`
  turns false: turn end (`runner_events.go:703`), background-task and exec-job
  completion. Apply writes any pending elevation (D5), then restarts with
  `stopProcess` as in `applySettings`
  (`runner_events.go:798-845`); the next turn relaunches the same backend
  session with its resume id (Claude `--resume` at `claude.go:355-420`, Codex
  `thread/resume` at `codex.go:346-352`). Widening never interrupts work;
  Layer 1 already serves the child meanwhile.
- **Narrowing** (revoke or cascade) of anything the native sandbox holds uses
  the existing `dirtyPermission` semantics: restart at the next turn boundary,
  or at once when idle (`permission.go:299-307`, `applySettings`). Native
  tools must not keep a revoked reach while background work finishes, so
  security wins over continuity, matching how a lowering behaves today.
  Layer 1 narrows instantly in both cases.
- Per harness:
  - **Claude** (Phase 2): worker launch args (`claude.go:355-420`; no
    `--add-dir` exists today) gain `--add-dir <canonical path>`, placed
    before the variadic `--allowedTools`. Leads are never targets (D2), so
    the lead argument path (`claude.go:172-234`) is unchanged. `--add-dir`
    does not distinguish read from write, so it is emitted for:
    - every active `write` grant (the target is ≥ workdir-write);
    - a `read` grant only when the target's launch carries no native
      write-capable tool (`Edit`, `Write` or `Bash` absent from its `--tools`
      and `--allowedTools`); otherwise that read grant stays daemon-only on
      Claude, so native write reach is never granted where only read was
      authorized.

    Gate: a recorded probe on the pinned Claude CLI must show that, under the
    worker's `--permission-mode dontAsk` with its `--allowedTools`,
    `--add-dir` widens Read (and Edit/Write where those tools are present) to
    the added directory, and that paths outside it stay denied. If the probe
    fails, Claude takes the daemon-only fallback and the result is recorded
    in the Phase 2 Result.
  - **Codex** (Phase 2): read reach is already whole-filesystem in Codex's
    read-only sandbox. Write widening needs `writableRoots` on the per-turn
    `sandboxPolicy` (`codex.go:696-717`) or the thread config. No such field
    exists in the repo or its fixtures today; the current per-turn payload sends
    only `{type}` (agents-plugin-tool/internal/wsagent/codex.go#L708-L715). Gate: a recorded app-server fixture on the pinned
    version proving the field is accepted and enforced. Then it is sent per
    turn and needs no restart. Otherwise it is daemon-only, which is the Phase
    2 default. Authority changes keep the existing worker restart and mode
    mapping (`codex.go:664-674`).
  - **agy**: no dir-widening launch flag (`agy_slots.go:31-51`). Daemon-only.
  - **pi-rpc**: no path flag (`pirpc.go:101-145`). Daemon-only.
  - **werk**: in-daemon harness with no native process or file tools
    (`werk.go:62-99`); Layer 1 is complete. Authority changes take the
    existing in-process restart.
- The grant result and the child notice state which applies:
  `native: applied`, `pending-idle-restart`, or `daemon-only (<harness>)`.
  Daemon-only means native harness tools keep their launch reach, so the child
  must use ws `exec.*`/`fs.*` for the granted reach.

### D8. Audit, exposure, and child notice

- **Audit**: one daemon log line per grant, revoke and cascade, via
  `opts.Log` like `permissionNudge` (`permission.go:207-229`), plus the
  bounded `history` (D5). The audit records who, whom, what, and why (note or
  reason).
- **Exposure**: `AgentChild.grants` (active grants, each with id, granter,
  paths, commands, authority, native state) in `agent.list`, and an additive
  `capability_grants` summary on the target's runner `State` for status
  consumers. Dashboard rendering is out of scope (see Constraints).
- **Notice**: after the grant is persisted and any idle restart is triggered,
  the daemon delivers a mail from the granter's address to the target through
  the existing delivery seam (`Runner.Deliver`, `wsagent/agent_delivery.go:52`).
  It steers a running turn or wakes an idle child, as `mailbox.send` would.
  Body: grant id, the reach added or removed, native state, and the granter's
  note, in a fixed one-paragraph format with no repo paths or ticket stems in
  daemon-authored text (granted paths themselves are data). Rejected: a
  silent queued notice. There is no non-waking enqueue seam today, and the
  granter normally grants because it wants the child to proceed. Grant then
  wake is the intended flow, and `note` carries the instruction.
- Revoke and cascade notify the same way.

### D9. Compatibility: T0

Directional grading per `ai-docs/manuals/release-compatibility.md:53-98`:

- **New tools** `agent.grant`/`agent.revoke`: new tools; legacy calls are
  unchanged → T0 (`release-compatibility.md`, "A new tool … is T0 when legacy
  calls still work normally"). A new MCP frontend against an older daemon: the
  worker forward hits `agent_delivery.go:935`'s `unknown agent route` (404)
  before any write. The forward maps that 404 to an explicit "daemon does not
  support agent.grant" refusal. No data is touched.
- **Role refusals** (read-only callers, non-ancestors, over-reach): raised
  before any write, schema unchanged → T0 (`release-compatibility.md`, role
  authority refusal clause).
- **Permission body `capability_grants`** (new writer → old reader/writer):
  older binaries keep unknown body members on rewrite (`permissionSelection.rawBody`,
  `permission_store.go:19-41`; file path `:207-246`), so a reopen by the new
  binary restores the grants → T0. The old binary ignores path and command
  grants and pending (`applied: false`) elevations, so the child runs
  narrower (fail-closed). It honors an applied elevated
  `permission_level` as a plain level. That is still bounded by the parent at
  every launch, because `childAdmission` exists in the old binary too
  (`agent_admission.go:122-144`), and the user lowering control still works.
  If the old side changed the level, the new binary's reconcile (D5) lets the
  stored level win.
- **`AgentChild.grants`, `AgentChild.subtree_grants`, `State.capability_grants`**: additive JSON members
  with `omitempty`. Older decoders ignore unknown members (pattern:
  `wsagent/record.go:136-147`) → T0.
- **`ResolveWorkingDir`, `ReadOnly*Launch`, `wsfs.Files`**: in-process Go
  APIs, no wire or store shape → not graded.
- Highest tier: **T0** → patch release allowed on the v0.55.x track.

### D10. Shipped guidance

No playbook or manual change. The tool descriptions are the discoverable
surface (tier 2 via `ws/doc`). No observed failure case calls for a new
workflow rule (`ai-docs/manuals/skill-authoring.md` rule lifecycle). Rejected:
a lead-workflow-manual paragraph now. A rule without a failure case is
speculative and costs every reader.

## Constraints

- Never exceed the granter. Every check in D3 runs before the write, under
  the granter's admission read lock, against current memory state. No grant
  path raises a level above `agentCeiling`.
- Layer 1 reads are memory-only (no SQLite or filesystem reads beyond the
  canonicalization the existing write path already performs). One permission
  commit per grant or revoke (`performance.md`, storage type 2).
- No widening restart while `workingLocked()`; no change to how existing
  `SetPermissionLevel` lowering or user raises restart.
- The existing read-only exec parser, environment and redirect rules are not
  relaxed for any program. Listed programs keep their flag checks.
- Out of scope (deferred): dashboard UI for grants (the API and `State` carry
  them); grants to leads or to non-hosted sessions; network-access grants;
  time-limited grants; agy/pi-rpc native widening (no harness control
  exists).
- Tests follow `ai-docs/manuals/testing.md`: event-driven synchronization and
  bounded waits, no raw `time.Sleep` (`TestTestwaitRatchet`).

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/ws-mcp.md (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)

## Prior Art

- `Compact`'s owned-descendant rule (`compaction.go:280-330,402-414`) is the
  ownership walk.
- `setPermissionLevel`'s worker path (`permission.go:237-314`) is the
  persistence, dirty-flag and restart pattern for authority.
- `holdParentAdmission`/`agentCeiling`/`childAdmission`
  (`agent_admission.go:24-144`) are the ceiling semantics.
- `permissionSelection.rawBody` (`permission_store.go:19-41`) is
  unknown-member preservation for the additive body member.
- `wsfs` `realPath`/`writable` (`files.go:81-155`) is the canonicalization
  and confinement to extend.
- Read-only launch (`readonly_policy.go:528-600`) is where the extra-program
  set enters.

## Prior Decisions

- 261121-refactor-ws-daemon-metadata-sqlite (2026-11-27, commit ce66e6ef4): "Switches wsagent conversation records, holder cursors, explicit permissions, hire markers, retired Pi history archive/restore, and tracker support state to SQLite authority" — bearing: constrains
- 111ab9282 (2026-11-29, commit): "Set truthful PermissionPolicy{LegacyDefault: PermissionWorkdirWrite} without fabricated native modes" — bearing: constrains
- 261201-feat-ws-companion-rig-studio-v2-coauthor (2026-12-02, commit 4cc183ce6): "require both native Catalog ItemApproval and an explicit adapter RigStudioMode rather than backend-name checks or a new transport." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/, internal/mcp/, internal/execjob/, internal/wsfs/ |
| scope.surface | cross-module | New MCP agent.grant/agent.revoke, AgentChild and State JSON additions, execjob and wsfs APIs |
| scope.new_public_symbol | yes | agent.grant, agent.revoke; proposed exported wsfs.Files.ExtraWriteRoots |
| scope.new_type_contract | yes | D1 grant/revoke argument shapes; D5 capability_grants permission body |
| scope.test_surface | new-files | New capability_grant.go model and TestCapabilityGrant fixtures; existing mcp/tool_golden_test.go and wsagent/claude_test.go |
| complexity.reuse_points | confirmed | Read permission_store.go, agent_admission.go, compaction.go compactDescendant, wsfs/files.go and execjob/readonly_policy.go |
| complexity.side_effect_risk | high | Grants mutate live permissions, cascade revocations and restart harness processes |
| risk.correctness | high | Ancestor ceilings, concurrent admission, persistence reconciliation and recursive cascade must agree |
| risk.fit | moderate | Extends existing admission and permission slots across MCP, runner and harness seams |
| risk.test | high | Native widening requires pinned CLI probes; persistence and concurrent restart/cascade coverage is new |
| risk.security_or_contract | high | New authority elevation exception and command/path grants cross sandbox and permission boundaries |

## Phases

### Phase 1: Grant model, tools, Layer 1 enforcement, authority restart, audit and notice

Implement D1–D6, D8, D9, and D7's authority half
(`dirtyGrantLaunch` idle deferral and pending apply for elevation,
`dirtyPermission` semantics for narrowing). Every harness gets Layer 1. Path
grants report `daemon-only (<harness>)` until Phase 2.

- Record the D3 supersession in 261115-feat-ws-permission-profile, in the
  same commit as the code. Decision 3 gains the `agent.grant` elevation
  exception for `agent.spawn` children within the ceiling, and its Phase 5
  verification gains the matching exception beside "rejected model raises".
  This is a recorded exception, not a policy change to that ticket.

- `go generate` after the `.d.ts` edit updates `tools_generated.go`;
  `tool_catalog.go` and `testdata/tools_golden.json` need separate updates
  (agents-plugin-tool/internal/mcp/server_schemas.go#L6;
  agents-plugin-tool/cmd/ws-toolgen/main.go#L28-L43).
- Grant model in `wsagent` (new file, for example `capability_grant.go`):
  validation (D3), storage (D5), cascade (D4), audit/notice (D8).
- Layer 1 hooks (D6) through the `bindDurableMCP` live view.

Verification (run from `agents-plugin-tool/`; new test names are fixtures to
add):

- `go generate ./internal/mcp` (`server_schemas.go:6`), then
  `go test ./internal/mcp -count=1 -run '^TestToolsGoldenParity$'` (golden in sync).
- `go test ./internal/wsagent -count=1 -run '^TestCapabilityGrant'`, covering:
  - ownership:
    - a grandparent may grant, and so may a record-less lead (detached
      fallback ceiling) to its hosted descendant;
    - the caller's parent, siblings, peers, the caller itself and its
      ancestors are refused as targets;
    - a target with a legacy-derived level is refused;
    - a revoke by the granter or the granter's ancestor succeeds, while a
      middle parent revoking its grandparent's grant and a sibling branch are
      refused;
    - a read-only caller is refused at the daemon route;
  - subset:
    - refused: over-level authority, writes outside the granter's root by a
      workdir-write granter, credential-store and state-dir paths, dangling
      symlinks, nonexistent and relative paths, and hard-deny commands;
    - commands to a non-read-only target are refused;
    - an allowlisted command is a no-op;
    - a workdir-write child may pass a granted write path to its own child;
  - authority bound: elevation is capped by the target's direct parent level,
    and refused for a target without `agent.spawn` delegated provenance;
  - persistence: grants survive a Runner reopen from SQLite and from the
    legacy permission file; `history` is capped at 32; unknown body members
    round-trip;
  - reconcile:
    - lower then revoke: a user or agent lowering supersedes an applied
      elevation, and a later revoke of any grant does not re-raise;
    - raise then revoke: a user raise rebases `base_level`, and a later revoke
      does not undo it;
    - on load, a stored level that disagrees with the grants wins;
  - cascade:
    - lowering, revoking or closing the granter revokes the grants it issued,
      recursively, with reasons;
    - lowering the target's direct parent revokes over-bound authority grants
      issued by a grandparent (`parent-narrowed`);
  - concurrency (`-race`): grant, lowering and cascade run concurrently with
    no deadlock, in D4's lock order;
  - restart and pending elevation:
    - while the target is working, `permission_level`, `readOnlyAuthority`
      and its existing read-only exec stay at the launch level;
    - the apply happens when `workingLocked()` turns false, writing the level
      and restarting with the same session id;
    - a pending elevation revoked before apply is removed with no level write;
    - a pending elevation survives a Runner reopen, re-arms, and is applied
      at the next idle point or launch;
    - an elevation whose bound narrowed before apply is dropped with a
      reason, not applied;
    - a write path granted with a pending elevation reports
      `pending-idle-restart`;
    - narrowing restarts at the next turn boundary;
  - notice and exposure:
    - the notice is delivered to the target with the grant id, and an audit
      log line is emitted;
    - `AgentList` shows `grants` on direct children and `subtree_grants`
      (with target address) for a grandchild's grants.
- `go test ./internal/execjob -count=1 -run '^TestReadOnly(ExtraProgram|ResolveWorkingDirRoots)'`:
  a granted program passes while the parser, redirect and environment guards
  still refuse; a cwd inside a granted root passes and one outside fails, for
  both the argv path and the shell launch path.
- `go test ./internal/wsfs -count=1 -run '^TestExtraWriteRoots'`: writes
  inside an extra root pass; a symlink escape and a protected parent are
  refused.
- `go test ./internal/mcp -count=1 -run '^TestAgentGrant'`: lead and worker
  forward paths, the read-only caller refusal, compact text and JSON output,
  and an old-daemon 404 mapped to an explicit refusal.
- Existing anchors stay green: `go test ./internal/wsagent ./internal/mcp ./internal/execjob ./internal/wsfs -count=1`.

### Result (2f37c1805) - 2026-12-06

Landed in c945b7125..2f37c1805:
- 2481f1665: contract spine. It holds the `capability_grant_types.go` arguments, answers and views; `AgentChild.grants`/`subtree_grants`/`subtree_grants_more`; `State.capability_grants`; `wsfs.CapabilityGrants` with the `FileWriteSession.Grants` live view; `wsfs.Files.ExtraWriteRoots`; and `execjob.Reach` with `HostedLaunch.ExtraRoots`. The same commit records the D3 exception in 261115-feat-ws-permission-profile: Decision 3, plus Phase 5 verification.
- 77fa0cd1e: Layer 1 reach. It adds `ResolveWorkingDirRoots`, the `*Reach` read-only launch variants, granted bare programs behind every existing guard, and workdir-write admission into granted write roots.
- 9fb335499 and 476ea4c6c: grant model.
  - `AgentGrant`/`AgentRevoke` with D2 ownership and the D3 subset checks under admission locks.
  - D5 storage as one permission-body write; history capped at 32; unknown members preserved.
  - D8 audit line, plus the notice through `Runner.Deliver`.
  - Exposure through `agent.list` and `State`.
  - Native state comes from the `LifecyclePolicy.DaemonOnlyTools` registration trait (werk), not a harness-name branch.
- f00944c48: MCP surface.
  - Tier-2 `agent.grant`/`agent.revoke` in `19_agent.d.ts`, with the generated catalog and golden.
  - Lead dispatch and worker forward. An old-daemon 404 maps to an explicit "daemon does not support" refusal.
  - Read-only refusal; compact text plus `format=json`; `grants:`/`subtree grants:` lines in `agent.list`.
  - Live exec and fs-write enforcement read from the memory grant view per call.
- 2f37c1805: elevation lifecycle.
  - Idle apply re-checks both D3 bounds. It runs at turn end, before kick or start, on an idle grant, and at background, exec and hold release.
  - Pending elevations re-arm on load and on holder reattach.
  - Non-grant level writers rebase `base_level` and supersede authority grants in the same write. On load, the stored level wins.
  - D4 cascades (granter lowered, revoked or closed; direct parent lowered) are posted to each target loop after the origin locks release.

Verification (from `agents-plugin-tool/`, final branch head):
- Pass: `go build ./...`, `go vet` of the touched packages, `GOOS=windows go vet ./...`.
- Pass: `go test ./internal/execjob ./internal/wsfs -count=1`.
- Pass: full `go test ./internal/wsagent -count=1 -timeout=20m`, 323.983s.
- Pass: `go test -race ./internal/wsagent -run TestCapabilityGrant -count=1`.
- Full `go test ./internal/mcp -count=1 -timeout=25m`: see the lead verification in the Phase 2 Result. The embedded package assets are generated beforehand and removed afterward.
- Pass: `TestTestwaitRatchet`.

Decisions:
- Commit 4670e33b0 removes three stale wsawake testwait baseline rows that already made the ratchet fail on the base.
- Cascades use the tracked off-loop posting pattern rather than synchronous cross-conv calls.
- Superseding an authority grant keeps its path and command dimensions.

### Phase 2: Native path widening (Claude `--add-dir`, probe-gated Codex `writableRoots`)

Builds on Phase 1's `dirtyGrantLaunch` deferral and grant view.

- Claude: record the D7 probe on the pinned CLI, as a fixture or the probe
  transcript summarized in the Result. If it holds, emit worker `--add-dir`
  per D7's read/write rule before `--allowedTools`, restart at idle on
  widening and at the turn boundary on narrowing, and report
  `native: applied`. Lead args are unchanged.
- Codex: record an app-server fixture for `writableRoots` on the pinned
  version. If it is accepted and enforced, send it per turn for write grants
  (no restart). Otherwise keep daemon-only and record the finding.
- agy, pi-rpc and werk: unchanged (daemon-only, or Layer-1 complete).

Verification:

- `go test ./internal/wsagent -count=1 -run '^(TestClaudeArgsAddDir|TestClaudeArgsAllOffByDefault|TestCodexWritableRoots|TestCapabilityGrantNativeState)$'`:
  arg placement before the variadic flag; no `--add-dir` without grants
  (existing default unchanged); a `read` grant emits no `--add-dir` when the
  launch carries `Edit`, `Write` or `Bash`; Codex fixture-backed `sandboxPolicy` only
  when the gate is set; the native state reported per harness.
- The probe evidence (CLI version, command, observed allow/deny) appears in
  the Phase 2 Result.

### Result (5242c92f2) - 2026-12-06

Landed in 2f37c1805..5242c92f2:
- d15efd80b: Codex per-turn `writableRoots`.
  - A workspace-write worker turn carries `sandboxPolicy {"type":"workspaceWrite","writableRoots":[...]}` from the memory-only live grant view. No roots are sent for lead, read-only or full modes, and the field is absent without write grants.
  - The fixture-pinned `LifecyclePolicy.PerTurnWriteGrants` registration trait selects this (Codex). Native state for Codex write grants is `applied` with no restart.
  - Widening never arms a restart. A revoked or cascaded native-held write root arms `dirtyPermission` even at unchanged authority, so the next turn boundary retires it.
- 35dff6a6e: scrubbed host-local paths from the probe notes.
- c631d21ad: the new mcp test uses `wstestutil.CanonicalTempDir`, per the Windows static guard.
- Claude stays daemon-only. agy, pi-rpc and werk are unchanged.
- 5242c92f2: fixes for the lite review (c945b7125..c631d21ad, 2 Important, 0 Critical).
  - Per-program read-only checks dispatch on `ReadOnlyProgramIdentity`: lower case, with an `.exe`/`.com`/`.cmd`/`.bat` suffix removed. A granted `git.exe` or `Git` therefore keeps git's checks.
  - `agent.grant` refuses an alias of an allowlisted program.
  - `wsfs` compares targets against the stored canonical extra write roots without re-resolving them, so replacing a granted directory with a symlink cannot move the boundary.
  - Tests: `TestReadOnlyExtraProgramAliasKeepsChecks`, the `TestCapabilityGrant` alias refusals, and `TestExtraWriteRootsReplacedRoot`.
  - These pass: `go build ./...`; `go vet` and `GOOS=windows go vet` on execjob, wsfs, wsagent and mcp; `go test ./internal/execjob ./internal/wsfs`; the wsagent `TestCapabilityGrant` and harness-guard tests; and mcp `TestAgentGrant`.

Probe evidence. Details are in `agents-plugin-tool/internal/wsagent/testdata/native-grant-probes.md`, and the Codex wire fixture is `testdata/codex-0.170.0-writable-roots.jsonl`.
- Claude Code 2.1.337, gate unproven.
  - Command: `claude -p --output-format stream-json --verbose --setting-sources '' --settings '{"enabledPlugins":{}}' --strict-mcp-config --mcp-config '{"mcpServers":{}}' --tools Read,Edit,Write --permission-mode dontAsk --model haiku --max-turns 5 [--add-dir B] --allowedTools Read Edit Write`, with the stdin prompt asking for Read and Write in B (added) and C (outside).
  - Both runs, with and without `--add-dir`, returned HTTP 429 `usage_limit_reached` (weekly quota) before any tool call. That gave zero tool invocations, so allow and deny were not observed.
  - This is not a negative sandbox result. Per D7's fallback, no `--add-dir` is emitted, and Claude path grants report `daemon-only (claude)`.
  - Because of that, `TestClaudeArgsAddDir` asserts the fallback (no `--add-dir` with grants present). `TestClaudeArgsAllOffByDefault` holds the existing default.
- codex-cli 0.170.0, gate passes.
  - Schema: `codex app-server generate-json-schema` shows `TurnStartParams` workspaceWrite `writableRoots: AbsolutePathBuf[]`, defaulting to `[]`.
  - A real app-server turn ran with `TMPDIR=A`, approvalPolicy never, and `sandboxPolicy {"type":"workspaceWrite","writableRoots":[B]}`.
  - One shell command wrote to B and to C, giving `B=0 C=1` and `operation not permitted` for C. The host confirmed B's file exists and C's does not.

Verification (from `agents-plugin-tool/` at the branch head):
- Pass: `go build ./...`, `go vet ./internal/wsagent ./internal/mcp ./internal/execjob ./internal/wsfs`, `GOOS=windows go vet ./...`.
- Pass: `go test ./internal/wsagent -count=1 -run '^(TestClaudeArgs|TestCodexWritableRoots|TestCapabilityGrant|TestCommonCodeHasNoHarnessNameBranch)'`.
- Pass: full `go test ./internal/wsagent -count=1 -timeout=20m`, 323.983s.
- Pass: `go test -race ./internal/wsagent -run TestCapabilityGrant -count=1`.
- Pass: `go test ./internal/execjob ./internal/wsfs -count=1`.
- Pass: full `go test ./internal/mcp -count=1 -timeout=25m`, 835.178s, with package assets generated by `scripts/generate-package-assets.py` and removed afterward.
- `go test ./internal/wstestutil -count=1`:
  - Pass: `TestTestwaitRatchet`.
  - Fail: `TestWindowsTestStaticGuards`, but only on `wsagent/native_discard_fs_test.go` and `wsdashboard/fs_mkdir_root_test.go`. Both violations already exist on base c945b7125, outside this ticket.

Decisions:
- The Claude native widening rule from D7 is not implemented. It waits on a probe that can actually run the positive and negative controls. Re-running the documented probe once quota allows is the follow-up.
- Codex narrowing follows D7's narrowing rule (`dirtyPermission`). Only widening is per-turn with no restart.


## Resolution (2026-12-06)

agent.grant/agent.revoke with daemon Layer 1 enforcement, idle-safe authority elevation, D4 cascades, and Codex per-turn writableRoots; Claude native --add-dir deferred (probe blocked by quota, daemon-only fallback).
