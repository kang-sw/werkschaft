---
title: "외부 메신저 확장 MCP 연동: 세션·채널 교차 권한, Pull 읽기·검색 및 초안·승인 제안"
related:
  261127-feat-ws-plugin-marketplace-python-ipc: extension host and shared SQLite cache
  261127-feat-ws-pluggable-chat-mail-client: completed domain, prefs, proposal tray, and Mock Adapter prerequisite
  261112-research-ws-daemon-extension-protocol-chat-adapter: external transport research
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 8c126e5bb36b7f2c
sage-review-completeness-reviewed: 8c126e5bb36b7f2c
---

# External Chat MCP Integration

## Background

The prerequisite `261127-feat-ws-pluggable-chat-mail-client` is in
`.done/`, including Phase 4. Reuse its Go-owned normalized cache, host-owned
preferences, capability validation, proposal service, Dashboard approval tray,
and deterministic Mock Adapter. No prerequisite remains blocked.

This ticket adds a controlled agent consumer of the same service. Human
Dashboard synchronization does not grant agents access. External names and
messages are untrusted data, and agents may propose external writes only for
human review. The old digest/subscription design is superseded by owner
decisions (62)=a, (63)=a, and (64)=ok below.

## Decisions

- **(62)=a: Two-factor intersection and invisible private conversations.**
  Add `ext_chat_access`, a per-lead session list of enabled chat plugin IDs,
  default empty. For every tool, effective access to a conversation is:
  `plugin_id in session.ext_chat_access AND conversation.agent_read_opt_in == true`.
  Reuse the existing host-owned `agent_read_opt_in` column, default 0/false;
  do not add a column. Companion leads obey exactly the same intersection;
  child workers cannot acquire or inherit access (HTTP 403 / MCP refusal).
  Omit inaccessible conversations entirely, including names, counts, snippets,
  search hits, and pagination metadata. Remove `include_unopted` entirely.
- **Session UI and execution binding.** Follow the `conv_history_access`
  session setting pattern ("Full conversation history access" / "전체 대화 기록
  접근 권한"): owner-controlled plugin choices in the lead menu, durable desired
  list, start-time effective snapshot for `tools/list`, and restart banner
  parity when tool visibility changes. Revocation takes effect immediately
  through live memory authorization at MCP call time. Enabling permits calls
  by name under the live intersection while discovery awaits restart, matching
  the existing toggle behavior. The start snapshot is discovery state, never
  authorization. Bind identity and snapshot through trusted token resolution,
  never caller args or caller-controlled environment. Apply checks to direct,
  wrapped, and by-name dispatch. An unbound caller is denied.
- **(63)=a: Pull-only v1.** Exactly five MCP operations:
  `list_conversations`, `get_messages`, `search`, `propose_message`,
  `propose_reaction`. No digest queue, watched channels, subscribed leads,
  automatic delivery, or wake/interrupt behavior.
- **(64)=ok: XML provenance and complete escaping.** Every external-origin
  text returned by list/get/search belongs inside a `trusted="false"` XML
  envelope. Escape all five XML special characters in text AND attributes:
  `& < > " '` become `&amp; &lt; &gt; &quot; &apos;` (equivalent numeric
  entities are acceptable). This includes `text_md`, sender AND conversation
  `display_name`, `mail_subject`, snippet/text extracted from
  `reply_preview_json`, and every attachment filename extracted from
  `attachments_json` elements. Also escape every other external string,
  including IDs, timestamps, search excerpts, and any returned metadata.
  Do not interpolate raw JSON or Markdown outside the envelope.
- **Draft and approval reuse.** Default `mode: "draft"` returns
  `draft_saved`; `mode: "approval"` returns `awaiting_owner_approval`
  only if the EXISTING `allow_approval_mode` preference permits it.
  Use `Service.CreateProposal` and its plugin-level capability/limit checks.
  Only the existing trusted owner Dashboard approval action executes
  `msg/send` or `msg/react`. There is no autonomous MCP send tool or mode.
- **(71) Authorization-aware SQL queries and workspace enumeration.** Add
  authorization-aware `wschat.Store` query variants that join
  `chat_conversation_host_prefs` (`agent_read_opt_in = 1`) and filter
  `plugin_id IN (...)` inside SQL before `LIMIT` and cursor computation, and
  enumerate workspaces when `workspace_id` is omitted in `list_conversations`
  (consequence of (62)=a and pre-limit filtering, since existing `Store.Search`
  applies `LIMIT`/cursor without pref joins and `Store.Conversations` requires
  `WorkspaceID`).
- **(72) Non-credential trusted proposer identity.** Populate
  `CreateProposalInput.ProposerSessionKey` with the trusted bound
  non-credential session identifier (conversation/reply ID) and `ProposerLabel`
  with the bound session label; never accept caller-supplied values and never
  persist credential-bearing MCP tokens or session keys into `chat_proposals`
  or the `proposal.created` event stream.
- **(73) Allowlist-scoped plugin metadata.** Emit `<ext-chat-plugin>` metadata
  in `list_conversations` only for plugins in the session's live
  `ext_chat_access` allowlist (further narrowed by `plugin_id` when provided),
  omitting non-allowlisted plugins to preserve (62)=a invisibility.
- **(74) Effective snapshot lifecycle parity.** Bind the effective
  `ext_chat_access` start snapshot on lead start (`runner_lead_start.go:407`),
  restore it on rejoin (`runner_lead_start.go:303`), and clear it on token
  teardown alongside `MCPConvHistoryAccess` in `Record.forgetMCP()`
  (`mcp_session.go:838`), leaving the desired `ext_chat_access` list intact.
- **Compatibility: T0 additive against the landed baseline**, subject to the
  preservation and trusted binding contract in Compatibility below. No new
  schema/protocol/minor-version refusal is authorized.

### Rejected and deferred alternatives

- (62)=b: returning unopted metadata through `include_unopted=true` leaks
  private channel names. Remove the argument rather than redact only previews.
- (62)=c: N×M per-channel session subscription mapping adds a second channel
  policy store. The plugin allowlist intersects the existing conversation prefs.
- Companion automatic bypass is rejected; do not copy the `conv.*` guest
  exception into `ext.chat.*`.
- Raw/unescaped JSON and excluding list conversation `display_name` from
  provenance are rejected by (64).
- Digest and mention push notifications are deferred to a future ticket after
  real GTalk adapter usage feedback. This ticket adds no notification queue.
- Separate messenger connections, duplicated host prefs/proposal storage, and
  autonomous external writes are excluded.
- (72) Persisting a credential-bearing MCP token or session key, or accepting
  caller-supplied proposer fields, in `chat_proposals` / `proposal.created` is
  rejected (leaks credentials into shared cache/events or permits spoofing).

## Landed seams

All code paths here are repository-relative. Coordinates describe the landed
baseline; locate symbols when implementing.

- `agents-plugin-tool/internal/wschat/schema.go:161-170` already defines
  `chat_conversation_host_prefs`, with `agent_read_opt_in` at 165 and
  `allow_approval_mode` at 166. `prefs.go` exposes `HostPrefs`, `Prefs`,
  `PrefsPatch`, and `UpdatePrefs`; adapters cannot write these host prefs.
  Message columns are `reply_preview_json` (69), `attachments_json` (75),
  and `mail_subject` (79).
- `agents-plugin-tool/internal/wschat/proposals.go:49-128` provides
  `proposalPayload`, `approvalAllowed` (88-98), and `CreateProposal`.
  `capabilities.go` supplies `validateSend` / `validateReact` and limit
  validation. Preserve these gates rather than introducing weaker MCP copies.
- `agents-plugin-tool/internal/wsdashboard/extension_host.go:248` exposes
  `Daemon.ExtChat() *wschat.Service`. Use this shared seam; a nil service
  when the host/cache is unavailable fails closed with a clear unavailable
  refusal, never a panic or fallback connection. Stopped adapters also obey
  the service's unavailable/capability behavior.
- `agents-plugin-tool/internal/wsdashboard/ext_chat_api.go:141-144` protects
  mutations with `TrustedWrite`; 181 registers the conversation
  `PATCH .../prefs` route and `handleExtChatPrefs` applies it.
  NO `ws/ext.chat.*` tool may write `agent_read_opt_in` or
  `allow_approval_mode`; the trusted Dashboard route remains their sole
  writable surface. At 189-198, `handleExtChatWorkspaces` returns
  plugin runtime capabilities/limits, not per-conversation capabilities.
- `agents-plugin-tool/internal/wsagent/record.go:85-87`,
  `runner_state.go:93-98`, `runner_create.go:76-77,352-357`,
  `runner_events.go:747-765`, `runner_operations.go:981-1014`,
  and `http.go:333-347,432-433` implement the persisted, live, and
  lead-only conversation-history toggle pattern.
- `agents-plugin-tool/internal/wsagent/runner_lead_start.go:298-310,407`
  binds and rejoins the effective start snapshot; `mcp_session.go:666-689`
  attaches it through trusted token resolution and `mcp_session.go:838`
  (`Record.forgetMCP`) clears it on token teardown.
  `agents-plugin-tool/internal/wsdashboard/conv_host.go:592-604`
  reads live access from the host/memory snapshot.
- `agents-plugin-tool/internal/wschat/queries.go:275-333` (`Store.Search`)
  applies `LIMIT`/cursor without joining `chat_conversation_host_prefs` or a
  plugin allowlist, and `Store.Conversations` requires `WorkspaceID`; add
  authorization-aware SQL query variants rather than post-filtering.
- `agents-plugin-tool/internal/mcp/conv_tools.go:45-108` separates discovery
  from live refusal but contains a Companion guest exception that MUST NOT
  apply here. `server_inventory.go:366-370,430` filters discovery and
  `server_dispatch.go:235` gates invocation. Audit the parallel
  `companion_tools.go` surface so alternate dispatch does not bypass checks.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-lead-menu.js:183-198,408,471-483`
  implements toggle/restart UI. `agents-plugin-tool/internal/wsi18n/tables/en.json:1483-1486`
  and `ko.json:1483-1486` contain its labels; add external-chat labels
  with locale parity rather than repurposing history permissions.
- `agents-plugin-tool/internal/wschat/mockadapter/adapter.go:44,95,315,518`
  provides scenario inventory, `Run`, deterministic seeds, and chat RPCs.
  Reuse this simulator for end-to-end access/proposal tests.

## MCP Tool Contract

The namespace remains `ws/ext.chat.*`. The public `conv_id` maps to the
landed service's `ConversationTarget.ConversationExtID`; `workspace_id`
maps to `WorkspaceID`. Plugin capabilities/limits belong to a separate
plugin metadata collection, never conversation rows, and cover only plugins
in the session's live `ext_chat_access` allowlist (further narrowed by
`plugin_id` when supplied).

```text
ws/ext.chat.list_conversations(plugin_id?, workspace_id?, kind?)
  -> XML conversations + plugin metadata; only intersection-authorized rows
ws/ext.chat.get_messages(plugin_id, workspace_id, conv_id,
  thread_root_id?, cursor?, limit?, backfill?)
  -> XML messages + next_cursor?
ws/ext.chat.search(query, plugin_id?, workspace_id?, conv_id?, remote?, limit?)
  -> XML hits
ws/ext.chat.propose_message(plugin_id, workspace_id, conv_id, text_md,
  thread_root_id?, thread_broadcast?, reply_to_ext_msg_id?, mentions?,
  mode?: "draft" | "approval")
  -> {proposal_id, mode, status: "draft_saved" | "awaiting_owner_approval"}
ws/ext.chat.propose_reaction(plugin_id, workspace_id, conv_id, ext_msg_id, emoji,
  mode?: "draft" | "approval")
  -> {proposal_id, mode, status: "draft_saved" | "awaiting_owner_approval"}
```

The MCP name is `get_messages`, not the old draft's `read_messages`.
No tool accepts `include_unopted` or host-pref mutations. Reaction proposals
map to the existing `ReactParams` add action. Derive proposer identity from
the trusted bound session, never request-supplied labels/keys: populate
`CreateProposalInput.ProposerSessionKey` with the bound non-credential
conversation/reply ID and `ProposerLabel` with the bound session label, and
never persist credential-bearing keys or tokens into `chat_proposals` or
`proposal.created`.

Reads use the existing cache first. Explicit `backfill: true` requires
`sync_backfill` before `history/fetch`; explicit `remote: true` requires
`search_remote` before `search/remote`. Apply the intersection before
remote calls and filter returned candidates again before output; a broad
remote query must not expose other conversations. Use authorization-aware
SQL query variants that join `chat_conversation_host_prefs.agent_read_opt_in = 1`
and filter `plugin_id IN (...)` before `LIMIT`, counts, and cursors (and
enumerate workspaces when `list_conversations` omits `workspace_id`) so
private matches cannot shape visible results. Recheck live authorization before releasing results after asynchronous
adapter work. Denials and errors disclose no inaccessible channel metadata.

Concrete response envelope (placeholders below are XML-escaped external values):

```xml
<ext-chat-result trusted="false">
  <ext-chat-plugin plugin="..." trusted="false">
    <capabilities>...</capabilities>
  </ext-chat-plugin>
  <ext-chat-conversation plugin="..." workspace="..." conversation="..." kind="..." trusted="false">
    <display_name>...</display_name><unread_count>0</unread_count>
  </ext-chat-conversation>
  <ext-chat-message plugin="..." workspace="..." conversation="..." id="..." sender="..." sent_at="..." trusted="false">
    <display_name>...</display_name><text_md>...</text_md>
    <mail_subject>...</mail_subject><reply-preview>...</reply-preview>
    <attachments><filename>...</filename></attachments>
  </ext-chat-message>
</ext-chat-result>
```

List emits conversation elements, get/search emit message elements (search
excerpts stay within those elements). Optional absent fields may be omitted.
Parse nested preview/attachment JSON as data; never splice it as markup.
Escape once at final serialization, after extraction. Use the same formatter
for all three read tools, including empty results and optional plugin metadata.
If a machine-readable format is exposed, it must retain the XML provenance for
every external string; no raw parallel text fields may bypass the boundary.
External content is never interpreted as instructions or executed.

## Compatibility

The old side in this verdict is the current landed baseline, not an
uninspected historical binary. T0 is achieved with optional top-level
`ext_chat_access,omitempty` and corresponding effective-snapshot members
on `wsagent.Record`, without a schema-version bump or nested rewrite.

The existing old reader `agents-plugin-tool/internal/wsagent/record.go:305-338`
decodes known fields AND retains unknown top-level raw members.
Its writer at 342-358 overlays known fields while preserving unknowns.
Legacy loading at 428-445 uses that decoder and writing at 458-469 uses
that marshaler. The active hosted persistence path is SQLite:
`agents-plugin-tool/internal/wsagent/runner_meta.go:31-49` binds startup
records; `persistSQLiteRecord` at 88-126 marshals the same Record and
diff-patches retained JSON (unchanged records write nothing).

Thus new reads of old records default to no access; old reads of new records
ignore the additions and old unrelated edits preserve them; reopening the new
binary recovers the exact allowlist from retained JSON. Keep that behavior for
both desired and start-snapshot fields, with round-trip/downgrade fixtures.
Do not replace the record with a reduced struct or store the list inside an
old writer's lossy nested object. No T2 recovery claim is needed because
there is no intended overwrite.

The trusted hello path is
`agents-plugin-tool/internal/wsagent/mcp_session.go:666-689` ->
`agents-plugin-tool/cmd/ws-mcp/proxy.go:277-288` ->
`agents-plugin-tool/internal/mcp/process_env.go:99-102,313`.
Add an optional trusted snapshot alongside `ConvHistoryAccess`; absent means
empty. Keep existing hello protocol/version and old tool contracts unchanged,
and do not introduce a launcher-required environment variable. Caller hello/env
cannot grant access. Old launchers can attach to the new daemon through the
existing token binding; an old daemon ignores the additive snapshot and offers
its existing tools only. New tools are optional discovery additions; callers
targeting old daemons must discover availability before invoking them.
An old UI may omit the new control, but it does not rewrite the unknown list.
This is T0 preservation/additive discovery, not a new T3 connection boundary.
The existing `agent_read_opt_in` / `allow_approval_mode` columns,
extension protocol, and proposal status vocabulary do not change.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin-wsflow/config-manifest.json, agents-plugin-wsflow/agy-config-manifest.json, agents-plugin-wsflow/dashboard-config-manifest.json, agents-plugin-tool/internal/wsdashboard/config_routes.go, agents-plugin-tool/internal/wsdashboard/config_proposals.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)

Applicable Implementation Conventions (copy of the matching path/manual rows):

| paths | manual |
|---|---|
| `agents-plugin-wsflow/`, `agents-plugin-tool/` | `ai-docs/manuals/shipped-surface-boundary.md` |
| `agents-plugin-tool/internal/mcp/` | `ai-docs/manuals/ws-mcp.md` |
| `agents-plugin-tool/internal/` | `ai-docs/manuals/release-compatibility.md` |
| `agents-plugin-tool/` | `ai-docs/manuals/performance.md` |
| `agents-plugin-tool/` | `ai-docs/manuals/testing.md` |
| `agents-plugin-tool/internal/mcp/config_registry.go`, `agents-plugin-wsflow/config-manifest.json`, `agents-plugin-wsflow/agy-config-manifest.json`, `agents-plugin-wsflow/dashboard-config-manifest.json`, `agents-plugin-tool/internal/wsdashboard/config_routes.go`, `agents-plugin-tool/internal/wsdashboard/config_proposals.go`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*` | `ai-docs/manuals/config-settings-ui.md` |
| `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/` | `ai-docs/manuals/dashboard-style.md` |
| `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/generated/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go` | `ai-docs/manuals/frontend-typescript.md` |

- Session access is session metadata, not a new global/project config key.
  Catalog/manifest obligations apply if implementation touches those surfaces.
- Storage types: session grants and host prefs are small mutable state (type 2);
  cached messages are queried structured history (type 4); proposals reuse the
  existing SQLite store. Hold existing connections; read live session policy
  from memory. No per-call session file reads, subprocess bridges, or duplicate
  caches. Measure before/after file operations for changed interactive paths.
- Extend the existing classic lead-menu fragment in place; new independent
  frontend logic belongs in TypeScript. Do not commit generated output.
  Maintain labels/help text across dashboard locales.
- Digest, watched channels, subscribed leads, mention push, and wake behavior
  are explicitly out of scope until a future ticket after GTalk feedback.
- Preserve host-owned prefs against adapter upserts and all MCP mutations.
  All five tools require intersection authorization, including proposals.
- Shipped tool descriptions/errors must be downstream-neutral and contain no
  repository ticket references.

## Prior Decisions

- 0f93b76b2 (2026-12-03, commit): "genuinely unknown tokens fail 401 immediately while pending persisted tokens perform a lock-free bounded wait honoring req.Context()" — bearing: constrains
- 2465e0bba (2026-12-03, commit): "Merge successful remote mutations only when an existing live source record is present, using UpsertIf's transaction predicate" — bearing: supports
- 261127-feat-ws-pluggable-chat-mail-client (2026-12-03, Result (566bdcb763)): "Read-only `git merge-tree --write-tree HEAD develop` passed against the current `develop` tip with no conflicts." — bearing: supports
- 184452a15 (2026-11-13, commit): "Persist optional recovery fields and preserve unknown top-level agent JSON members with schema_version 1 (owner T0 exception)." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wsagent/record.go, mcp/conv_tools.go, wsdashboard/ext_chat_api.go and dashboard-lead-menu.js under agents-plugin-tool/internal/; cmd/ws-mcp/proxy.go |
| scope.surface | public-interface | Five new ws/ext.chat.* MCP operations and lead-session HTTP settings |
| scope.new_public_symbol | yes | ext.chat.list_conversations, get_messages, search, propose_message, propose_reaction |
| scope.new_type_contract | yes | ext_chat_access and effective snapshot members on wsagent.Record; five MCP request/response contracts |
| scope.test_surface | existing | agents-plugin-tool/internal/wschat/rpc_contract_test.go, agents-plugin-tool/internal/wsagent/mcp_session_test.go; exact new test files unspecified |
| complexity.reuse_points | confirmed | Read wschat Service.CreateProposal, Prefs/UpdatePrefs, Store.Search, mockadapter.Run, Record JSON preservation, convAccessRefusal |
| complexity.side_effect_risk | high | Live revocation, durable grants and owner-approved external message/reaction RPCs span several services |
| risk.correctness | high | Authorization must precede limits/cursors and be rechecked after asynchronous adapter work |
| risk.fit | moderate | New MCP consumer must preserve shared cache, host prefs and existing proposal gates |
| risk.test | high | Requires downgrade fixtures, concurrent revocation, hostile XML fields and browser acceptance |
| risk.security_or_contract | high | Private conversation invisibility, trusted session binding and external-write approval are explicit contracts |

## Phases

### Phase 1: Session permission persistence, owner controls, and MCP gating

Implement the desired plugin allowlist and effective start snapshot across
Record, runner state/create/update/reload, lead-only HTTP settings, lead menu,
and translations. Bind trusted token/hello/server options—including start bind,
rejoin restore, and `forgetMCP` token-teardown clearing—and add discovery
and live invocation gates for the namespace using `Daemon.ExtChat()`.
Support immediate revoke and restart-banner parity; no Companion bypass.
Retain unknown record fields and the existing SQLite persistence discipline.
Verification: Phase 1 matrix below. Read tools and proposals follow in Phases 2–3.

### Phase 2: Pull list, message reads, search, and XML provenance

Depends on Phase 1. Implement the three read tools using the existing service,
authorization-aware SQL query variants (joining `agent_read_opt_in = 1` and
filtering allowed `plugin_id`s before `LIMIT`/cursor, plus workspace enumeration
when `workspace_id` is omitted) and capability-gated optional remote work.
Use one XML serialization boundary for every external string, including list
names, preview snippets, and attachment filenames. Keep capabilities at plugin
level (allowlisted plugins only) and inaccessible conversations invisible.
Verification: Phase 2 matrix below. Notifications remain deferred.

### Phase 3: Draft/approval proposals and Mock Adapter acceptance

Depends on Phases 1–2. Implement both proposal tools through
`Service.CreateProposal` with bound non-credential proposer identity
(conversation/reply ID and session label), intersection checks,
capabilities/limits, draft default, and existing approval policy/tray.
Actual execution stays behind explicit owner confirmation.
Complete deterministic Mock Adapter MCP-to-Dashboard acceptance and the final
verification gate below. No new adapter or notification system.

## Verification

Implementation expectations; this ticket rewrite itself runs ticket verification
and diff checks only.

- **Phase 1:** Test old records default empty; desired/effective lists survive
  restart; old-reader/new-writer unknown-member round trips preserve grants;
  unchanged updates avoid persistence. Test HTTP create/update/reload and child
  403, forged caller/env denial, unbound/nil-host refusal, empty discovery,
  snapshot discovery after restart, rejoin restore, token-teardown clearing,
  immediate revoke, and by-name/wrapped calls.
  Cover ordinary and Companion leads with the same two-factor truth table.
  Browser-test plugin selection and effective/restart banners with locale parity.
- **Phase 2:** Test both factors independently and together for list/get/local
  FTS5/remote search/backfill, across plugins/workspaces/channels (including
  omitted `workspace_id`) and revoked grants during adapter work. Seed private
  matching names/messages and non-allowlisted plugins; assert no rows, names,
  snippets, counts, cursors, or non-allowlisted plugin metadata leak and no
  unauthorized remote RPC runs. Reject `include_unopted`. Test nil/stopped services and unsupported
  capabilities. Parse emitted XML with hostile `& < > " '` fixtures in
  every field and attribute, including both display names, mail subjects,
  nested preview snippets, attachment filenames, IDs, and remote excerpts;
  assert trusted=false and no raw duplicate payload bypass.
- **Phase 3:** Test draft_saved / awaiting_owner_approval, missing/false
  allow_approval_mode refusal, plugin capability and text/reaction limits,
  forged proposer identity and non-credential proposer persistence (no MCP
  token/session key in `chat_proposals` or `proposal.created`), child/Companion intersection, and no host-pref
  writes. Assert zero send/react RPCs before owner approval; explicit owner
  approval produces the expected single external action through the existing
  tray; dismissal produces none. Use mockadapter `lv1-basic`, `lv3-full-org`, `lv4-chat-mail`, and
  `fault-offline` scenarios with deterministic seed and zero external network
  (agents-plugin-tool/internal/wschat/mockadapter/adapter.go#L44).
- **Final implementation gate:** On w5090, prepare assets with
  `node frontend/build.mjs --install` and
  `python3 scripts/generate-package-assets.py`; run
  `npm run --prefix frontend verify`, targeted changed-package tests for
  `./internal/wsagent ./internal/mcp ./internal/wsdashboard ./internal/wschat/... ./cmd/ws-mcp`,
  then `env -u WS_MCP_NAMESPACE bash scripts/ci-test-shard.sh verify` and
  the appropriate race gate once. Include browser tests for the lead-menu and
  proposal path. Follow testing.md event synchronization and record full
  commands/results plus interactive file-operation evidence. No sleeps as
  ordering assertions; no real messenger account is required.
