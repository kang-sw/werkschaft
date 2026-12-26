---
title: 리드 에이전트 전용 파일·익스플로러 카드 열기 MCP 도구 추가
related:
  261216-epic-global-panel-drawer-docking: covers machine-global pinned panel kinds (orthogonal to session-scoped agent card opens)
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 70f7221952819195
sage-review-design-reviewed: 70f7221952819195
promoted: 2026-12-26
completed: 2026-12-27
---

# Add Lead-Only MCP Tool to Open Session-Scoped File Preview and Explorer Cards

## Background

Currently there is no dedicated MCP tool allowing an agent to open a specific file preview card or directory explorer card in the user's dashboard session.

Existing indirect mechanisms fall short: `daemon.ui` `select_panel` (`panel:"files"`, `assets/dashboard-daemon-bridge-frame.js:400-407`, `mcp/toolsot/17_daemon.d.ts:103-123`) only focuses an existing explorer without accepting a path; `daemon.curl` POST to `/api/gallery/global-panels` (`wsdashboard/global_panels_http.go:98-134`) requires manual user approval and pollutes every session/worktree globally (32-panel cap, `global_panels.go:29-78`).

Meanwhile, the dashboard already has clean client card APIs (`WsPreview.open(path, {keep, root, line, out, zoom})` at `assets/preview-edit.js:825-844` which reuses an existing card for the same file at `:830-845`; `WsFiles.open({root, dir})` at `assets/files-dom.js:697-725`) and two stream-event precedents: `conv-reveal` (`wsdashboard/conv_reveal.go:22-107`, `sse_stream.go:257-274`), a bounded ring broadcast on the rail stream to every open shell with no per-session subscriber, and `board-audit` (`wsdashboard/board_audit.go:55-85`, `sse_stream.go:371-388`), a hub keyed by reply ID and sent on that session page's own stream. `WsFiles.open` always adds a new explorer card (`openCard`, `files-dom.js:697-701`); it has no reuse path today.

Security gap to close up front: `validateAbsHostPath` (`global_panels.go:553-563`) only checks syntax, and cards in the user's live tab render under the local owner's `fileViewer` policy (`fs_local.go:46-51`, which does NOT block credential directories for the owner). Any agent-invoked card-open tool MUST enforce strict server-side worktree confinement and agent credential-dir deny BEFORE sending the open event to the browser.

Owner settled `(7757)=a` and `(7758)=a` (2026-12-26 21:50 KST).

## Decisions

- `(7757)` **Owner decision (`(7757)=a`):** Session-scoped live open + thin server-side pending queue. When the user's session tab is live, deliver the open immediately so the dashboard opens (or focuses/reuses) a `preview` or `explorer` card in that session; when no tab is connected, hold the request in a thin bounded per-session in-memory pending queue so the next tab attach for that session drains and opens it. Rejected: live-bridge-only (fails when no tab is open), machine-global pinned panels (pollutes all sessions/worktrees, 32-panel cap), and clickable chat-only card (does not open the card).
- `(7758)` **Owner decision (`(7758)=a`):** Lead-only caller authority. Restrict the tool to open top-level hosted leads matching existing `daemon.*` authority checks (`internal/mcp/daemon_tools.go:64-100`, `server_inventory.go:274,421,625`); refuse workers and non-hosted/launcher sessions. Rejected: allowing workers with a cap. **Opt-in part superseded by `(8343)`:** the per-session dashboard-control opt-in that the `daemon.*` checks also require does not apply to this tool; the lead-only refusals stand.
- `(8343)` **Owner decision (`(8343)=a`, 2026-12-26 22:21 KST): on by default for every open top-level hosted lead.** The tool does not require the per-session dashboard-control opt-in. This is a narrow carve-out that supersedes `(1745)=a` of `261128-feat-ws-dashboard-control-mcp-api` for this one tool only; every `daemon.*` tool (including `daemon.ui` and `daemon.curl`) keeps its default-OFF opt-in. Workers and subagents, non-hosted or launcher sessions, closed sessions and companion-body stay refused, and the `(9520)` path checks run both before publishing and again when a queued request drains. The decision does not name companion-work; refusing it is the technical choice recorded in `(9545)`. Rejected: requiring the opt-in, which would leave the tool off for ordinary leads.
- `(9545)` **Name and gate: `ws/session.open_card` (technical):** Place the tool with the other hosted-lead `session.*` tools behind its own predicate: a trusted hosted conversation binding (`s.conversation`, never a supplied `session_key`) whose record is a lead with no parent, not closed and with an empty `CompanionRole`. Listing, dispatch and code-mode visibility must share that one predicate, and the name must be added to `isLeadOnlyTool` (`server_inventory.go:39-41`). Listing and code-mode visibility have one extra branch: a daemon-side prompt render (`leadRender`, `hosted_render.go:76-167`) has no connection to authenticate and may have no record yet, so it lists the tool when the session entry satisfies `isTopLevelLead()` (`session_auth.go:40-42`) and its `companionRole` is empty, as `whiteboard_sidecar.go:357-358` already does. `leadRender` alone is not enough: worker catalogs render through the same server (`hosted_render.go:202-218`), and a worker key can be lead-scoped with a parent. Dispatch never uses that branch. `roleAllowsTool` already refuses `session.*` to delegate and leaf keys, and the companion-body, mini-assistant and rig-studio allowlists already exclude it. Companion-work is refused too, by adding the name to its marker rule (`server_inventory.go:129-133`), because the existing hosted-lead `session.*` tools (`call_user`, `request_hire`, `roster` and the user-command tools) are refused there. Rejected: `ws/daemon.open_card` with an opt-in exemption. `isDaemonControlTool` matches the whole `daemon.` prefix, so the opt-in refusal (`daemon_tools.go:64-100`), listing and dispatch (`server_inventory.go:421,625`), code-mode visibility (`code_mode_catalog.go:223,254`), forced direct exposure (`server_exec_cutover.go:58`) and the companion-work approval bypass (`server_inventory.go:274`) would each need checking or an exception, and one mistake could loosen the opt-in for real control tools.
- `(9520)` **Mandatory server-side path confinement and credential-dir deny:** Before broadcasting or enqueuing any open request, the server MUST canonicalize/resolve symlinks and verify: (1) the target file/dir exists and stays strictly within the caller session's authorized worktree/project root (never accepting arbitrary outside-root host paths or `out` links), and (2) the target passes the agent credential/secret deny rules (`wsdashboard/fs_local.go:22-51`, denying `~/.ssh`, `~/.aws`, `~/.gnupg`, `~/.cache/ws@*`, etc. and symlink escapes). Return a clear error on violation so no blocked path ever reaches the browser tab.
- `(9521)` **Tier 2 MCP tool schema:** Register `ws/session.open_card` as a Tier 2 (`@tier 2`) tool in `internal/mcp/toolsot/13_session.d.ts`, gated as in `(8343)` and `(9545)`; regenerate generated tool defs and golden snapshots. Because it is now visible to every hosted lead, keep its brief short and the catalog byte-cap tests passing. Arguments:
  - `kind`: `"preview" | "explorer"` (required)
  - `path`: string (required when `kind === "preview"`; relative to session worktree root or absolute path confined inside it)
  - `dir`: string (optional when `kind === "explorer"`, relative directory inside session worktree root, default `""`)
  - `line`: positive integer (optional, `preview` only, passed to `WsPreview.open` to jump/highlight)
  - `focus`: boolean (optional, default `true`, brings/reuses card into view)
  
  Return `{ status: "delivered" | "queued", request_id, kind, path|dir, active_subscribers }`.
- `(9522)` **Bounded in-memory pending queue, SSE delivery, and multi-tab dedup:** Follow the `conv-reveal` ring/wake pattern (`wsdashboard/conv_reveal.go:22-107`, `sse_stream.go:257-274`), keyed per session as in `(9524)`. Store pending opens in a strictly bounded per-session in-memory ring/queue (max 16 items per session, TTL 30 min, evict oldest on overflow, dedup identical `(kind, canonical_path, line)` while queued, with the newest request's `focus` winning; cleared on session close — `ai-docs/manuals/performance.md` Rules 1-3, no persistent DB schema needed). When a session has active SSE subscribers, broadcast the `card-open` event with a monotonic `request_id` immediately (consumed as defined in `(9525)`, so reloads don't replay); when no subscriber is connected, enqueue and flush once on the next subscriber attach (with a client-side `request_id` dedup set so one page never opens the same event twice; the queued flush goes to one page, while a live broadcast opens in every connected page of that session). On the frontend, handle `card-open` by invoking `WsPreview.open(relPath, {keep: true, line})` or `WsFiles.open({dir})` (session root implied) and honoring `focus`, which live and queued events both carry (see `(9526)`-`(9529)`) once `WsCards` is mounted (deferring until mount if arrived during bootstrap).
- `(9523)` **Compatibility tier T0:** New Tier 2 MCP tool + additive SSE event + ephemeral in-memory queue + existing `preview`/`explorer` card kinds (`ai-docs/manuals/release-compatibility.md:76-77`). Zero persistent store changes; old browsers simply ignore the unknown SSE event. No new `release-compatibility.md` row needed unless review identifies one.
- `(9524)` **Session-page stream, hub keyed by reply ID (technical):** Key the hub by the caller's reply ID and send `card-open` on that session page's own stream (`/s/<reply-id>/events`), as `board-audit` does. Rejected: the rail-wide `conv-reveal` broadcast, which reaches shells that do not show the session and cannot count its subscribers.
- `(9525)` **What counts as a subscriber, and when a request is consumed (technical):** Only a WebSocket-upgraded session stream that has no `regions` filter and carries an additive opt-in query parameter whose value is the page's asset ID (`data-assets`), sent by pages that have the `card-open` handler and equal to the daemon's current asset ID, counts toward `active_subscribers` or may drain the queue. Filtered streams (`dashboard-tracker-support.js:383`) have no card surface, and plain GETs of the same route are liveness probes (`recheckGone`, `dashboard-stream-connect.js:483-489`). A request leaves the queue only after a successful sink write, so a dead socket does not lose it. `delivered` means handed to at least one such stream, not that the card rendered. A hidden cached session frame closes its stream (`dashboard-stream-reload.js:287-293`), so its requests queue until the user shows that session. `request_id` must stay unique across daemon restarts, since a page can outlive one. A page running an older script or outdated assets has no matching value, so it cannot swallow a request before it reloads. The handler takes no action while an asset reload is pending; it keeps the event only if that page goes on without reloading. Rejected: marking a request consumed at publish time.
- `(9526)` **Agent previews open as kept cards (technical):** Pass `keep: true`, as `openSessionCardForKind` does (`cards-gallery-global-panels.js:332-335`). Rejected: the transient preview slot, where each open replaces the last, so a drained queue would leave only its final file and could replace the user's own preview.
- `(9527)` **Explorer reuse (technical):** Reuse an open explorer card whose current `location()` is the session root and the requested `dir`; otherwise open a new one. Rejected: calling `WsFiles.open` unconditionally, which adds a duplicate card on every call. A restored card may still be deferred (`_deferredOpen`, `cards-mount.js:124-138`) with no `c.explorer`; finish opening it or skip it before comparing.
- `(9528)` **`focus: false` (technical):** Open or update the card without unfolding it, showing it or switching the active tab. `WsPreview.open` and `WsFiles.open` always call `show()` today, so this needs an additive option on both. If the file is already open with unsaved edits, an agent open never reloads it or raises the discard prompt (`preview-edit.js:845-862`); it leaves the content alone and at most shows the card. Rejected: accepting `focus` and ignoring it.
- `(9529)` **Relative payload and drain-time recheck (technical):** The event carries only the slash-separated path relative to the session root, never an absolute root, because LAN viewers may also hold a session stream (`fs_routes.go:39-52`). Run the `(9520)` checks again when a queued request drains and drop it if they now fail, since the path can change during the 30-minute TTL. Log every discarded queued request (failed recheck, TTL expiry, overflow eviction) with its `request_id` and reason, and say in the tool description that `queued` is best effort. Rejected: trusting the enqueue-time check alone.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/wsflow-mirroring.md` (declared for `agents-plugin-wsflow/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Strictly enforce server-side path confinement + symlink resolution + agent credential-dir deny before any SSE/queue publish (never rely on browser-side checks or owner `fileViewer` leniency).
- Keep the tool lead-only through the `(9545)` predicate; never expose it in a worker, companion-body or companion-work inventory. Do not change `daemonControlCallRefusal`, `isDaemonControlTool` or the dashboard-control opt-in.
- Regenerate MCP tool definitions/goldens per repo toolgen tests; follow `policy.worker-race-test-scope` (targeted `-race` on touched queue/SSE/session tool tests) and `rule.unified-test-wait-criteria` (no raw sleeps).

## Prior Decisions

- 261128-feat-ws-dashboard-control-mcp-api (2026-11-28, Decisions (1745)=a): "Regular hosted leads default to OFF (omitted from `tools/list` and `agy` `DirectTools` unless opted in per session)." — bearing: contradiction-candidate (superseded for this tool only by `(8343)`)
- 261128-feat-ws-dashboard-control-mcp-api (2026-11-28, Decisions (1745)=a): "Worker subagents, Tier-1 `companion-body`, and remote/untrusted viewers are strictly blocked." — bearing: supports
- 261128-feat-ws-dashboard-control-mcp-api (2026-11-28, Decisions (1746)=a): "Reuse the existing `openStream` WebSocket (`/rail/events`) with zero new SSE/WS connections." — bearing: constrains
- 261128-feat-conv-history-mcp-api-and-session-permission-toggle (2026-11-28, Decisions (1639)=a): "Rejected: auto-navigating away from the user's current view on every `conv.reveal` call (disruptive)" — bearing: constrains
- 97a48c910b (2026-12-25, commit): "The local owner keeps all path hygiene but no credential-location denial. Agent curl, screenshot render, and LAN viewers keep today's responses." — bearing: supports
- 1ec3ee1412 (2026-11-15, commit): "single click previews, double click or Enter opens, open cards have no eviction cap, and pinning vacates the preview slot." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | internal/wsdashboard, internal/mcp, internal/wsdashboard/assets, agents-plugin-wsflow/runtime.json |
| scope.surface | cross-module | internal/mcp session tool dispatch calls into wsdashboard.Daemon and the browser card APIs |
| scope.new_public_symbol | yes | MCP tool session.open_card; exported wsdashboard request and response types behind a host interface |
| scope.new_type_contract | yes | card-open stream event payload; status, request_id, kind, path or dir, active_subscribers result |
| scope.test_surface | new-files | no card-open tests exist (search for card-open, cardOpen, open_card is empty); extend return_shape_struct_test.go and the hosted-tool leak checks in whiteboard_explorer_test.go |
| complexity.reuse_points | confirmed | convRevealHub, boardAuditHub, openLocalContained, containedDir, newDenySet, isLeadOnlyTool, companionMarkerAllowsTool, WsPreview.open, WsFiles.open |
| complexity.side_effect_risk | moderate | shared session stream loop, and additive options on card APIs that other callers use |
| risk.correctness | moderate | publish, attach and write-failure ordering decide whether a request is lost or opened twice |
| risk.fit | moderate | follows the existing hub and hosted-lead session tool patterns, but is the first queued event on a session stream |
| risk.test | moderate | needs targeted race tests plus a browser test of live and queued opens |
| risk.security_or_contract | high | agent-supplied paths render under the owner file policy, so server checks are the only credential guard |

## Phases

### Phase 1: Server-Side Confined Queue/SSE, Lead-Only `session.open_card` Tool, and Dashboard Handler

1. Implement the bounded per-session `card-open` hub/queue + SSE event (`wsdashboard/`, following `conv_reveal.go` & `sse_stream.go`) with strict server-side canonical worktree confinement, symlink-escape rejection, and agent credential-dir deny (`fs_local.go`). Reuse `openLocalContained` for files and `containedDir` plus the strict `newDenySet()` for directories; `containedDir` alone applies no credential deny. Both helpers refuse a path whose final component is a symlink, even one pointing inside the root; the error must say so, so the agent can retry with the real path.
2. Register Tier 2 `ws/session.open_card` in `internal/mcp/toolsot/13_session.d.ts`, regenerate tool defs/goldens, declare the tool in `agents-plugin-wsflow/runtime.json` and regenerate the embedded package copy (`agents-plugin-tool/scripts/generate-package-assets.py`), enforce the `(9545)` predicate in listing, dispatch and code-mode visibility, with its listing-only `leadRender` branch (`mcp/server_inventory.go`, `mcp/server_dispatch.go`, `mcp/code_mode_catalog.go`, including its cache key), and wire dispatch to the daemon session card-open endpoint/hook.
3. Add the dashboard SSE listener (`assets/dashboard-stream-connect.js` + card-open handler) invoking `WsPreview.open` / `WsFiles.open` with `request_id` deduplication and safe deferral until `WsCards` is mounted.
4. Verification: Go unit + targeted `-race` tests covering a hosted lead without the dashboard-control opt-in both listing and calling the tool while `daemon.*` stays hidden and refused for it, a default lead's rendered prompt catalog naming the tool (also when no record exists yet) while a companion render and a lead-scoped worker's rendered catalog omit it and dispatch on a render server refuses it, refusal for workers, non-hosted and closed sessions, companion-body and companion-work, a supplied `session_key` never selecting another session, symlink-escape and credential-dir refusal (`~/.ssh`, `..`, outside root), queue cap (16) + TTL + drain-once on reconnect, no drain by a plain GET, a filtered stream or a stream whose opt-in asset ID is missing or outdated, a logged reason for each discarded request, no discard prompt on a preview with unsaved edits, a queued path dropped when its drain-time recheck fails, explorer reuse and `focus: false`, toolgen/golden checks, and a headless Playwright/browser test verifying live `preview` (with `line`) & `explorer` card opening plus offline-queued drain on tab mount.

### Result (ecc70b135f) - 2026-12-27

An open top-level hosted lead can open a file preview or an explorer card on its own session page with `ws/session.open_card`. If no page is connected, the request waits and opens on the next connect.

**What landed**
- Server (`1cfe8168af`): a per-session in-memory hub (16 requests, 30 minutes, newest focus wins), the path checks, and delivery on the session stream. The canonical path is confined to the project root and refused for credential locations, before publishing and again before each write.
- Tool (`2bc743860c`): Tier 2, with one predicate for listing, dispatch and code mode. The `daemon.*` dashboard-control opt-in is unchanged.
- Page (`240cb97c83`, `5feb0ca372`): opens after the board mounts, ignores repeated request IDs, reuses a matching explorer, and honours `focus: false`.
- Review repair (`1584e5ef9b`): a lead handed off to a terminal is refused too. Test-only race fix: `ecc70b135f`.
- Develop is merged at `c091fb0982` (`15a045a394`).

**Decisions made during the work**
- A path that starts with `~` is refused, also after links are resolved, because the page's file routes expand it to the home folder.
- `session_key` is declared so that `ws/call` forwards it, but it never selects a session.
- Streams of LAN viewers count as subscribers; the event carries only paths relative to the root.
- Expiry is applied when the queue is touched, not by a timer.
- Four tool briefs were shortened (`debug_events`, `agenda.clear`, `todo.read`, `agent.list`) so the full-lead catalog stays under its 32,000-byte cap (31,969).
- Compatibility is T0; no release-compatibility row.

**Verification** (macOS only)
- At `15a045a394`: frontend build, typecheck and 5,551 tests; the headless `TestCardOpenBrowser`; board parity, CSS collision and asset guards. `TestScriptLineStartMetadata` fails, as it does without the page code.
- On the repaired code: `internal/mcp` in three shards (3,625 passed, 12 skipped).
- At `ecc70b135f`: all `TestCardOpen` tests three times under `-race`; the two reworked tests 30 times.
- Removing a guard makes a test fail in 126 of 127 tried mutations. The one that survives is a second outside check that only a file-system race can reach.
- Review: four large lenses on the whole range, then a second correctness round on the repair, which was clean. The test-only commit `ecc70b135f` came after that round.

**Known limits**
- A request written at the moment the page closes its connection is lost, and so are requests a page still holds when it reloads for new assets.
- A session handed off and taken back within 30 minutes, with no page connecting in between, can still open its queued card.
- With the board scrolled to the top, a new unfocused card joins at the head and pushes the others down. This is the existing board policy.
- Not run: native Windows and Linux.


## Resolution (2026-12-27)

completed
