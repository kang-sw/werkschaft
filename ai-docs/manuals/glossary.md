---
summary: Canonical Werkschaft and ws terminology, session identity, workspace boundaries, and ambient context
---

# Glossary

## Session identity

**Session Address** is the hosted session's model-visible identity, delivered
inside `<ws-ambient>` as a self-closing XML element:

```xml
<ws:session-address repo="project" branch="develop" mailbox="id:replyid" label="Discussion"/>
<ws:session-address repo="project" mailbox="id:replyid" label="Discussion"/>
<ws:session-address dir="folder" mailbox="id:replyid"/>
```

A Git workspace uses `repo`, the repository root folder name. `branch` is
omitted for detached HEAD. A plain directory uses `dir`, its folder name,
and omits `branch`. `mailbox` is `id:<ReplyID>` and is omitted if no Reply ID
is available. `label` is optional and omitted when empty or whitespace-only.
Attribute values escape XML characters; legacy double quotes are stripped.
The address is emitted on the first turn or steer of each compaction window,
and on the next turn or steer after a repo, directory, branch, or label change.
Identity changes neither wake idle sessions nor inject interrupting steers into
running turns. Failed delivery leaves the address eligible for retry.

**Session Label** is an editable display name. Labels cannot contain double
quotes. A label does not replace the session's mailbox identity.

**Session Key** (`session_key`) binds tool calls to authenticated session state
and authority. Preserve it across compaction. It is distinct from the public
mailbox destination and is never included in a Session Address.

**Reply ID** identifies a session for replies. Its mailbox spelling is
`id:<ReplyID>`; it is not a session key.

## Sessions and roles

**Hosted Session** is a conversation whose harness lifecycle and turns are
managed by Werkschaft.

**Lead** owns the user conversation and coordinates work. A **Peer Lead** is
another independent lead with equal authority, reachable through its mailbox.

**Subagent** is a child conversation assigned work by a parent. A **Sublead**
coordinates a bounded assignment and may delegate within its authority.
A **Worker** executes an assigned outcome and returns a report.

**Companion** is a hosted role supporting the user's workspace, such as an
animated assistant or authoring companion.

## Workspace boundaries

**Root** is the directory to which a session's workspace authority is bound.

**Clone** is an independent Git repository copy with its own common metadata.
A **Worktree** is a checkout with its own working files and HEAD; linked
worktrees share the clone's Git object database.

**Pooled Worktree** is a managed checkout leased for isolated work and returned
to the pool after use.

## Context and coordination

**Compaction Window** is the context epoch between compactions. Ambient
delivery tracking restarts when that epoch changes or a conversation restores.

**Ambient Directive** is model-only context in `<ws-ambient>`, appended to turn
or steering input without adding it to the user's displayed message.

**Whiteboard** is the shared conversation surface for replies, progress,
panels, and durable discussion items.

**Review Watermark** is the ledger frontier through which completed review
has cleared the tracked commit history.

**Tool Catalog** is the runtime-discovered inventory of callable tools and
their contracts, scoped to the session's available capabilities.
