---
title: 메일 확장 정리 프로토콜(기능 협상), 보안 HTML·외부 이미지 차단, 로컬 초안·AI 공동 저작 및 내장 데모 어댑터
blocked-by:
  - 261221-feat-ext-mail-local-archive-sqlite-and-path-config
related:
  261127-feat-ws-pluggable-chat-mail-client: existing ws-ext/v1 chat/mail RPC, capabilities, and proposal pipeline
  261221-feat-ext-mail-frontend-ux-v3-unified-draft-tabs: downstream frontend Mail UX v3 consumer
---

# Mail Extension Capability-Gated Triage Protocol, HTML Sanitizer & Blocked Remote Images, Local Drafts / AI Co-Authoring, and Demo Adapter

## Background

With the dedicated single-file Mail Archive SQLite store (`mail-archive.sqlite`, including the co-located `mail_drafts` table) established by `261221-feat-ext-mail-local-archive-sqlite-and-path-config`, Werkschaft still lacks the mail-specific backend protocol, sanitization, AI co-authoring, and demo fixture layers required to drive the approved interactive Mail Extension UX v3 (`ai-docs/assets/mockups/261221/mail-extension/index.html`, `mock-api.js`):

1. `internal/wschat/rpc.go` and `mutations.go` currently expose only chat primitives (`msg/send|edit|delete|react|mark_read`) — there are no capability-gated mail triage or folder operations (bulk mark-read/unread, star toggle, folder move, trash/delete, spam, folder create/empty), no folder `total_count`, no advanced folder filters, and no deterministic thread-grouping fallback.
2. `internal/wschat/wsext_markup.go` HTML-escapes everything as plain Markdown (`text_md`); there is no sanitized `body_html` pipeline or blocked remote-image metadata extraction.
3. **Critical MCP gap**: `ext.chat.propose_message` (`internal/mcp/tools_generated.go:681`, `internal/mcp/ext_chat_proposal.go:69`) omits `mail_meta` (`subject`, `to`, `cc`, `bcc`, `in_reply_to`), making it impossible for AI leads to draft emails with headers; and there are no HTTP/MCP endpoints for unified multi-draft tabs, private-by-default vs session-linked co-authoring, inline diff proposals with recipient-change warnings, or 1-click Undo.
4. Built-in `lv4-chat-mail` (`internal/wschat/mockadapter/adapter.go:281-351`) seeds only one inbox message and zero mail triage RPCs, preventing end-to-end live verification of the approved v3 UX without an external corporate mail server.

## Decisions

1. **Capability-gated optional `ws-ext/v1` mail RPCs (`(5475)=ok`, `(5477)=ok`)**:
   - Add additive capability tokens `mail_triage`, `mail_folders`, and `mail_html` (unknown capabilities are already retained by `internal/wschat/capabilities.go:10`).
   - Add optional host->adapter RPCs gated strictly by those capabilities: `mail/mark_read` (bulk IDs + `unread: bool`), `mail/star` (bulk IDs + `starred: bool`), `mail/move` (bulk IDs + `target_folder_ext_id`), `mail/delete` (bulk IDs + `permanent: bool`), `mail/spam` (bulk IDs + `is_spam: bool`), `mail/folder_create` (`name`, `parent_ext_id`), and `mail/folder_empty` (`folder_ext_id`).
   - Legacy adapters returning `-32601` or omitting these capabilities degrade gracefully (**T1 display-degraded**; unsupported actions are reported via folder/adapter capability flags so the UI hides/disables only those controls).
   - `mail/delete` and `mail/folder_empty` execute on the server adapter while marking local archive rows `server_state = 'deleted_on_server'` per `(5478)=a` — never deleting local archived copies.
   - *Rejected*: Silently overloading single-message `msg/delete` or cursor-only `msg/mark_read` for bulk mail triage; requiring all adapters to implement every mail triage RPC.

2. **Folder counts, advanced folder filters, and deterministic thread grouping (`(5475)=ok`, `(5476)=ok`)**:
   - Return both `unread_count` and `total_count` per folder (plus local `mail_drafts` count for the `drafts` folder role), backed by `mail-archive.sqlite` + live folder metadata without bumping `ext-cache.sqlite` `schema_version`.
   - Support folder-scoped filter queries matching approved mockup v3: `query`, `sender`, `subject`, `unread_only`, `has_attachment`, `starred_only`, `ai_allowed_only`, `server_state` (`all | live | deleted_on_server`), `sort_by` (`date | size`), `sort_dir` (`asc | desc`), and cursor pagination.
   - Group mail threads deterministically by adapter-provided `thread_root_id` first, falling back to `in_reply_to` / `references` chain linkage when `thread_root_id` is absent (`(5476)=ok`).
   - *Rejected*: Grouping unrelated messages by matching normalized subject strings (risk of mis-merging generic recurring subjects such as weekly reports).

3. **Server-side Go HTML sanitizer & remote-image blocking (`(123)=a`, `(5474)=ok`)**:
   - Accept optional `body_html` inside `mail_meta` (keeping `ext_records` schema unchanged -> T0/T1) and sanitize on ingest before storing `body_html_sanitized` and `blocked_images_json` in `mail-archive.sqlite`.
   - Strip `<script>`, `<iframe>`, `<object>`, `<embed>`, `<form>`, `<base>`, `<meta http-equiv>`, inline event handlers (`on*`), `javascript:`/`vbscript:`/non-safe `data:` URIs, external `<link>`/`@import`, and external CSS `url(...)`.
   - Rewrite every external `<img src="http(s)://...">` (and `srcset`) into an inert placeholder carrying `data-blocked-src` (and zero active `src` attribute) while emitting structured `blocked_images[]` metadata (`id`, `original_url`, `alt`) — NEVER fetching external images server-side.
   - Preserve safe `cid:` / archived inline blob references and enforce `target="_blank" rel="noopener noreferrer"` on anchor links.
   - *Rejected*: Client-only HTML sanitization; proxying or pre-fetching external remote images server-side.

4. **Unified local Mail Drafts & In-Place AI Co-Authoring service, HTTP API, and T0 MCP tools (`(110)=a`, `(124)=a`, `(5466)=a`, `(5467)=a`, `(5468)=a`, `(5473)=a`)**:
   - All unsent human and AI mail drafts live in `mail_drafts` inside `mail-archive.sqlite` (created by Ticket 1A). Chat's `chat_proposals` and `proposal-tray` pipeline remain 100% untouched (`(5477)=ok`).
   - **Privacy boundary (`(5468)=a`)**: human-started drafts default to `ai_linked_session_key = ""` (private — invisible and permission-denied to all AI sessions). Users can toggle 1-click session linking (`ai_linked_session_key = <session_key>`) or detach anytime. AI-initiated / mail-handoff drafts start linked to the invoking session and remain detachable anytime.
   - **Tab vs Draft lifecycle (`(5466)=a`)**: closing a draft tab sets `tab_open = 0` while preserving the draft in `임시보관함`; permanent deletion requires explicit `DELETE`.
   - **AI draft arrival & in-place diff (`(5466)=a`, `(5467)=a`)**:
     - Creating an AI draft emits SSE `mail.draft.created` carrying `focus_mode: "requested" | "background"` (`requested` opens & focuses the tab; `background` opens a quiet `✦` tab with `has_notice_dot = 1` without focus stealing).
     - Proposing an edit to a linked draft fills immediately (recording an undo snapshot in `undo_stack_json`) when the draft is empty/unedited by the human, OR attaches `pending_ai_diff_json` (with explicit `recipient_changed: bool`, `to/cc/bcc` deltas for amber warning, and body/subject diff) when the human has edited the draft.
   - **Human-only final send boundary (`(110)=a`, `(124)=a`, `(5468)=a`)**: only the Dashboard HTTP `POST /api/ext/chat/mail/drafts/{id}/send` endpoint invokes adapter `msg/send` with `mail_meta` + attachments; MCP tools can NEVER trigger sending.
   - **Additive T0 MCP surface**:
     - Extend `ext.chat.propose_message` with OPTIONAL `mail_meta` (`subject`, `to`, `cc`, `bcc`, `in_reply_to`, `reply_thread_id`) and OPTIONAL `focus_mode` (`"requested" | "background"`). For mail targets, this creates an `origin="ai"` linked draft in `mail_drafts` instead of a legacy `chat_proposals` row; for chat targets, behavior is 100% unchanged.
     - Add lead-gated additive MCP tools (`ext.chat.list_linked_mail_drafts`, `ext.chat.get_linked_mail_draft`, `ext.chat.propose_mail_draft_edit`) strictly enforcing `ai_linked_session_key == caller_session_key` (fail-closed) and per-folder `agent_read_opt_in` when referencing source threads.
   - *Rejected*: Reusing `chat_proposals` for mail drafts (lacks tab state, privacy toggle, diff/undo, and lives in uninstall-purged `ext-cache.sqlite`); allowing AI MCP tools to send mail directly or inspect unlinked human drafts.

5. **Expanded built-in `lv4-chat-mail` demo adapter (`(125)=a`, `(5475)=ok`)**:
   - Upgrade `internal/wschat/mockadapter` (`lv4-chat-mail`) to advertise `mail_triage`, `mail_folders`, `mail_html`, and `sync_backfill`, seeding realistic multi-folder corporate threads (inbox, sent, drafts, archive, junk, trash, custom project folders), multi-message threads, HTML bodies with blocked external image placeholders, regular payload-embedded attachments + an external large-file link example, full triage RPC handlers, and simulated server-delete retention so the entire v3 UX runs end-to-end with zero external mail server.

6. **Compatibility tier — T0/T1 patch-safe (`(5477)=ok`, `release-compatibility.md` Row 65)**:
   - Optional `mail_meta` / `focus_mode` arguments on `ext.chat.propose_message` and additive new `ext.chat.*` mail draft MCP tools are **T0** (`release-compatibility.md:76-79`); capability-gated optional `ws-ext/v1` RPCs with `-32601` fallback are **T1**; additive `/api/ext/chat/mail/*` HTTP routes are **T0**. Record as Row 65 in `ai-docs/manuals/release-compatibility.md`.

## Literal Wire, HTTP & MCP Contract Sketches

### `ws-ext/v1` Optional Mail RPCs

```json
// Capabilities added to internal/wschat/capabilities.go:
// "mail_triage", "mail_folders", "mail_html"

// Host -> Ext: mail/mark_read  (cap: mail_triage)
{ "workspace_id": "ws1", "folder_ext_id": "inbox", "ext_msg_ids": ["m1", "m2"], "unread": false }
// Host -> Ext: mail/star       (cap: mail_triage)
{ "workspace_id": "ws1", "ext_msg_ids": ["m1"], "starred": true }
// Host -> Ext: mail/move       (cap: mail_triage)
{ "workspace_id": "ws1", "ext_msg_ids": ["m1"], "target_folder_ext_id": "proj-a" }
// Host -> Ext: mail/delete     (cap: mail_triage)
{ "workspace_id": "ws1", "ext_msg_ids": ["m1"], "permanent": false }
// Host -> Ext: mail/spam       (cap: mail_triage)
{ "workspace_id": "ws1", "ext_msg_ids": ["m1"], "is_spam": true }
// Host -> Ext: mail/folder_create (cap: mail_folders)
{ "workspace_id": "ws1", "name": "Q4 Review", "parent_ext_id": "" }
// Host -> Ext: mail/folder_empty  (cap: mail_folders)
{ "workspace_id": "ws1", "folder_ext_id": "trash" }
```

### Mail Draft & Pending AI Diff Types

```go
type BlockedImage struct {
	ID          string `json:"id"`
	OriginalURL string `json:"original_url"`
	Alt         string `json:"alt,omitempty"`
}

type PendingAIDiff struct {
	SessionKey       string   `json:"session_key"`
	Summary          string   `json:"summary,omitempty"`
	ProposedTo       []string `json:"proposed_to,omitempty"`
	ProposedCc       []string `json:"proposed_cc,omitempty"`
	ProposedBcc      []string `json:"proposed_bcc,omitempty"`
	ProposedSubject  string   `json:"proposed_subject,omitempty"`
	ProposedBody     string   `json:"proposed_body"`
	RecipientChanged bool     `json:"recipient_changed"` // drives amber recipient-change warning
	CreatedAt        string   `json:"created_at"`
}
```

### Dashboard HTTP Routes (`/api/ext/chat/mail/*`) & SSE Events

- `GET  /api/ext/chat/mail/folders` -> folders with `unread_count`, `total_count`, `agent_read_opt_in`, and adapter capability flags (`mail_triage`, `mail_folders`, `mail_html`, `sync_backfill`).
- `GET  /api/ext/chat/mail/threads` -> filtered, sorted, paginated thread list (`folder_id`, `query`, `sender`, `subject`, `unread_only`, `has_attachment`, `starred_only`, `ai_allowed_only`, `server_state`, `sort_by`, `sort_dir`, `cursor`, `limit`).
- `GET  /api/ext/chat/mail/threads/{thread_id}` -> ordered thread messages with `body_html_sanitized`, `blocked_images[]`, attachment metadata, and `server_state`.
- `POST /api/ext/chat/mail/actions/{mark-read|star|move|delete|spam|folder-create|folder-empty}` -> capability-gated triage mutations with archive state sync.
- `GET/POST /api/ext/chat/mail/drafts`, `GET/PATCH/DELETE /api/ext/chat/mail/drafts/{id}`, `POST /api/ext/chat/mail/drafts/{id}/{link|unlink|apply-diff|discard-diff|undo|send}` -> full multi-draft lifecycle + SSE events `mail.draft.created`, `mail.draft.updated`, `mail.draft.deleted`.

### MCP Tool Extensions (T0 Additive)

```json
// ext.chat.propose_message — existing args unchanged + optional additive fields:
{
  "mail_meta": {
    "subject": "string",
    "to": ["string"],
    "cc": ["string"],
    "bcc": ["string"],
    "in_reply_to": "string",
    "reply_thread_id": "string"
  },
  "focus_mode": "requested | background"
}

// New lead-gated additive tools (strictly scoped to ai_linked_session_key == caller_session_key):
// - ext.chat.list_linked_mail_drafts({ plugin_id?, workspace_ext_id? })
// - ext.chat.get_linked_mail_draft({ draft_id })
// - ext.chat.propose_mail_draft_edit({ draft_id, summary?, subject?, to?, cc?, bcc?, body })
```

## Constraints

- **Implementation Conventions** (read before editing matching paths):
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/ws-mcp.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
- **Chat non-regression**: `chat_proposals`, `proposal-tray.ts` backend endpoints, and non-mail `ext.chat.propose_message` behavior remain completely unchanged.
- **No machine-specific host/profile names** in tracked docs, code, or tests.
- **Unified test wait criteria (`ai-docs/manuals/testing.md`)**: all new/modified Go tests follow `wstestutil.Wait*` / causal barriers and Windows parity static guards.

## Phases

### Phase 1: Capability-Gated Mail Triage RPCs, Go HTML Sanitizer, Local Drafts & AI Co-Authoring HTTP/MCP APIs, and Expanded `lv4-chat-mail` Demo Adapter

1. Add `mail_triage`, `mail_folders`, `mail_html` capabilities and optional `ws-ext/v1` mail RPC wrappers (`mail/mark_read|star|move|delete|spam|folder_create|folder_empty`) with `-32601` graceful fallback, folder total/unread/drafts aggregation, advanced folder filter queries, and deterministic `thread_root_id` -> `in_reply_to` thread grouping (updating `mail-archive.sqlite` `server_state='deleted_on_server'` on server delete without removing local archive copies).
2. Implement the server-side Go HTML sanitizer and remote-image blocker (rewriting external `<img>` URLs into `data-blocked-src` + `blocked_images[]`, stripping active/script/form/external-CSS vectors, preserving `cid:`/inline blobs, enforcing `noopener noreferrer`) and wire it into mail ingestion and archive storage.
3. Implement the Mail Drafts & AI Co-Authoring service, Dashboard HTTP endpoints (`/api/ext/chat/mail/*`), and SSE events (`mail.draft.created|updated|deleted`), enforcing private-by-default human drafts, 1-click session link/detach, close-tab retention vs permanent delete, inline `PendingAIDiff` with `recipient_changed` flagging, 1-click Undo, and strictly human-only `send`.
4. Extend `ext.chat.propose_message` with optional `mail_meta` + `focus_mode` and add lead-gated `ext.chat.list_linked_mail_drafts`, `ext.chat.get_linked_mail_draft`, and `ext.chat.propose_mail_draft_edit` (updating `internal/mcp/tools_generated.go` via the standard schema generator), enforcing strict fail-closed `ai_linked_session_key == caller_session_key` authorization.
5. Expand built-in `lv4-chat-mail` (`internal/wschat/mockadapter`) with realistic multi-folder threads, HTML + blocked external image placeholders, payload-embedded attachments + external large-file link example, full mail triage/folder/backfill RPCs, and server-delete archive retention support.
6. Record the source-backed T0/T1 compatibility verdict as Row 65 in `ai-docs/manuals/release-compatibility.md`.

**Verification**:
- Go unit & fuzz/adversarial XSS tests for the HTML sanitizer & remote-image blocker (confirming zero surviving `<script>`, `on*`, `javascript:`, external CSS `url()`, or active external `<img src>` attributes).
- Go integration & MCP E2E tests against `lv4-chat-mail` verifying: all 7 mail triage/folder RPCs and `-32601` graceful degradation on a legacy adapter; thread grouping without subject-only merging; `ext.chat.propose_message` with `mail_meta` creating a linked AI draft (`requested` vs `background` SSE); fail-closed denial when an unlinked or different session attempts to read or edit a private human draft; empty-draft direct fill + Undo vs human-edited draft `PendingAIDiff` + `recipient_changed` flag + apply/discard/undo; human-only `send` invoking adapter `msg/send`; and Chat `chat_proposals` zero-regression.
- `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`, MCP schema generation consistency checks, and `internal/wschat`, `internal/mcp`, `internal/wsdashboard` targeted test suites green.
