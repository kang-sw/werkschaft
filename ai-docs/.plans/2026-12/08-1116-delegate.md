# Delegate Brief: Chat Drawer Round 1 Backend Display Fields (`wschat`)

## Target Checkout & Branch
- Worktree: `D:\Workspace\Repos\.ws-worktrees\devenv\client-error-colonial`
- Branch: `impl/develop/wschat-drawer-display-fields`
- Worker session key: `lent-basket-alibi`
- Execution posture: Proceed directly and serially in this worker session. Do NOT spawn child subagents above `medium` tier (never spawn `@lead.large`).

## Required Pre-Edit Manuals
Read before editing:
- `ai-docs/manuals/release-compatibility.md` (T0 additive JSON contract)
- `ai-docs/manuals/performance.md` (SQLite query efficiency, zero extra file I/O)
- `ai-docs/manuals/testing.md`

## Scope & Strict Ownership Boundaries
Own ONLY backend `wschat` query/record/directory files and Go tests:
- `agents-plugin-tool/internal/wschat/records.go`
- `agents-plugin-tool/internal/wschat/queries.go`
- `agents-plugin-tool/internal/wschat/directory.go`
- `agents-plugin-tool/internal/wschat/queries_test.go` (and/or a focused new test file in `internal/wschat/`)
- `agents-plugin-tool/internal/wsdashboard/ext_chat_api_test.go` (optional HTTP pass-through assertion)

Do NOT touch `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wsi18n/`, or `testdata/*.cjs` (owned by a parallel FE worktree).

## Frozen Round 1 T0 Contract (Additive `omitempty` Fields Only)

### 1. `Message` enrichment (`internal/wschat/records.go` & `queries.go`)
Add T0 `omitempty` JSON fields to `wschat.Message`:
- `SenderDisplayName string \`json:"sender_display_name,omitempty"\``
- `SenderAvatarBlobID string \`json:"sender_avatar_blob_id,omitempty"\``
- `SenderIsSelf bool \`json:"sender_is_self,omitempty"\``

In `Store.Messages()` (`queries.go`), LEFT JOIN `chat_users` using the exact same pattern as `agent_queries.go:67`:
```sql
LEFT JOIN chat_users u
  ON u.plugin_id = r.plugin_id
 AND u.workspace_ext_id = r.workspace_ext_id
 AND u.ext_user_id = r.sender_ext_id
 AND u.tombstone = 0
```
Select `COALESCE(u.display_name, '')`, `COALESCE(u.avatar_blob_id, '')`, `COALESCE(u.is_self, 0)` and populate the three fields on each returned `Message`.
Keep all existing pagination, thread filtering, and deleted-message behavior intact (`Messages()` still returns deleted messages with `deleted_at_ms > 0`).

### 2. `Conversation` last-message preview enrichment (`internal/wschat/records.go` & `queries.go`)
Add T0 `omitempty` JSON fields to `wschat.Conversation`:
- `LastMessagePreview string \`json:"last_message_preview,omitempty"\``
- `LastMessageSenderName string \`json:"last_message_sender_name,omitempty"\``
- `LastMessageTSMS int64 \`json:"last_message_ts_ms,omitempty"\``

In `Store.Conversations()` (`queries.go`), populate these from the latest visible non-deleted root/broadcast message in `chat_messages` for `(r.plugin_id, r.workspace_ext_id, r.conversation_ext_id)`:
- Eligibility: `m.tombstone = 0 AND m.deleted_at_ms = 0 AND (m.thread_root_id = '' OR m.thread_broadcast = 1)`
- Order: `ORDER BY m.sort_key DESC, m.ext_msg_id DESC LIMIT 1` (reuses existing `chat_messages_timeline_idx` without full table scans or new DDL!)
- Preview text extraction & normalization (in Go after scanning `plain_fallback`, `text_md`, and optionally attachment names if both text fields are empty):
  - Prefer trimmed `plain_fallback`; if empty, use trimmed `text_md`.
  - Collapse runs of whitespace/newlines (`\r`, `\n`, `\t`, spaces) to single spaces and trim.
  - Truncate cleanly at 120 runes (append `…` if truncated).
- `LastMessageSenderName`: resolve from `chat_users` (`tombstone = 0`) for that latest message's `sender_ext_id` -> `COALESCE(u.display_name, '')`. IMPORTANT: leave empty (`""`) if the user has no `display_name` in `chat_users` — do NOT leak raw UUIDs/`sender_ext_id` into `last_message_sender_name`.
- `LastMessageTSMS`: `m.ts_ms` of that latest eligible message (0 if no eligible message exists).
- Avoid N+1 separate DB round-trips per conversation if avoidable (a single query with correlated scalar subqueries / lateral-style lookup using `chat_messages_timeline_idx` or a single-tx batched lookup over returned conversation IDs is clean and fast; verify SQLite query plan / performance).

### 3. `Service.Members` local `chat_users` enrichment (`internal/wschat/directory.go`)
`MembersResult` (`rpc.go:165-170`) already carries `Members []Member` and `Users []UserProfile`.
When an adapter's `conversation/members` RPC returns `Members` whose `ExtUserID` is missing from `res.Users` (or has an empty `DisplayName`), enrich `res.Users` from local `chat_users` (`tombstone = 0`, matching `plugin_id` & `workspace_ext_id`) via a clean `Store` helper (e.g. `UsersByIDs`). Preserve any adapter-supplied `UserProfile` fields and never fail `Members()` if local enrichment finds no match.

## Compatibility Tier
- **T0 transparent**: all new fields are additive `omitempty` JSON fields on existing endpoints (`conversations`, `messages`, `members`), with zero SQLite DDL changes and zero breaking wire changes.

## Tests & Verification (w5090 ONLY — NEVER run `go test` locally)
Add thorough unit & regression tests in `internal/wschat/` (and HTTP JSON serialization check in `internal/wsdashboard/ext_chat_api_test.go` if helpful):
1. `Messages()` populates `sender_display_name`, `sender_avatar_blob_id`, `sender_is_self`, ignores tombstoned `chat_users`, and returns empty strings cleanly when `sender_ext_id` is absent from `chat_users`.
2. `Conversations()` populates `last_message_preview` (preferring `plain_fallback`, falling back to `text_md`, collapsing newlines/whitespace, truncating >120 runes with `…`), `last_message_sender_name` (from `chat_users.display_name`, empty when unknown — no raw UUID), and `last_message_ts_ms`; skips deleted (`deleted_at_ms > 0`), tombstoned (`tombstone = 1`), and non-broadcast thread replies (`thread_root_id != '' AND thread_broadcast = 0`).
3. `Service.Members()` enriches missing `Users` from local `chat_users` without overwriting adapter-supplied profiles.
4. Run on `w5090` (NEVER locally):
   ```bash
   D:/sys_lock.sh remote w5090 parallel-run ext-be-r1 15 --sync 'D:/Workspace/Repos/.ws-worktrees/devenv/client-error-colonial' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && go vet ./internal/wschat/... ./internal/wsdashboard/... && go test -race -count=1 ./internal/wschat/... && go test -count=1 -run "TestExtChat" ./internal/wsdashboard/...'
   ```

## Commit & Handoff Rules
- Commit via `ws/git.commit` on `impl/develop/wschat-drawer-display-fields` with `## AI Context` (explicitly noting T0 compatibility tier and frozen Round 1 BE/FE contract).
- **NO `Co-Authored-By` trailer** (non-Claude worker rule).
- Do NOT merge, push, or release the worktree; leave checkout clean and report commit hash, changed files, and exact `w5090` test results.
