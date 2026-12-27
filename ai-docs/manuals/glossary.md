---
summary: Canonical Werkschaft/ws terms - session identity, workspace boundaries, ambient context
---

# Glossary

## Session identity

**Session Address** is the hosted session's model-visible identity, delivered in
`<ws-ambient>` as a self-closing XML element:

```xml
<ws:session-address repo="project" branch="develop" mailbox="id:replyid" label="Discussion"/>
<ws:session-address repo="project" mailbox="id:replyid" label="Discussion"/>
<ws:session-address dir="folder" mailbox="id:replyid"/>
<ws:session-address repo="project" mailbox="id:childreply" parent="id:parentreply" note="mailbox is your own address; parent is your parent, send reports there"/>
```

Git workspace uses `repo` (repository root folder name); `branch` omitted for
detached HEAD. Plain directory uses `dir` (folder name) and omits `branch`.
`mailbox` is `id:<ReplyID>`, omitted if no Reply ID. `label` optional, omitted when
empty/whitespace-only. Attribute values escape XML characters; legacy double
quotes are stripped. Emitted on the first turn or steer of each compaction window,
and the next turn or steer after a repo, directory, branch, or label change.
`parent` (`id:<parent reply id>`) and the fixed `note` appear only when the session
has a parent and may call `mailbox.send`.
Identity changes neither wake idle sessions nor inject interrupting steers into
running turns. Failed delivery leaves the address eligible for retry.

**Session Label** is an editable display name; no double quotes; does not replace
mailbox identity.

**Session Key** (`session_key`) binds tool calls to authenticated session state
and authority. Preserve across compaction. Distinct from the public mailbox
destination; never in a Session Address.

**Reply ID** identifies a session for replies; mailbox spelling `id:<ReplyID>`;
not a session key.

## Sessions and roles

**Hosted Session**: conversation whose harness lifecycle and turns Werkschaft
manages.

**Lead** owns the user conversation and coordinates work. **Peer Lead**: another
independent lead with equal authority, reachable via mailbox.

**Subagent**: child conversation assigned work by a parent. **Sublead**
coordinates a bounded assignment and may delegate within its authority.
**Worker** executes an assigned outcome and returns a report.

**Companion**: hosted role supporting the user's workspace (e.g. animated
assistant, authoring companion).

## Workspace boundaries

**Root**: directory to which a session's workspace authority is bound.

**Clone**: independent Git repository copy with its own common metadata.
**Worktree**: checkout with its own working files and HEAD; linked worktrees share
the clone's Git object database.

**Pooled Worktree**: managed checkout leased for isolated work, returned to the
pool after use.

## Context and coordination

**Compaction Window**: context epoch between compactions. Ambient delivery
tracking restarts when it changes or a conversation restores.

**Ambient Directive**: model-only context in `<ws-ambient>`, appended to turn or
steering input without being added to the user's displayed message.

**Whiteboard**: shared conversation surface for replies, progress, panels, durable
discussion items.

**Review Watermark**: ledger frontier through which completed review has cleared
tracked commit history.

**Tool Catalog**: runtime-discovered inventory of callable tools and contracts,
scoped to the session's available capabilities.
