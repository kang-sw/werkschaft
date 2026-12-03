# Delegate Plan: Add `mailbox.workspace_peers` MCP tool and daemon `GET /session-peers`

## Goal
Add a new **T0-transparent**, read-only MCP tool `mailbox.workspace_peers` backed by a RAM-only daemon loopback endpoint `GET /session-peers` so hosted leads and child subagents can discover peer sessions in their workspace/family and obtain their `id:<reply-id>` mailbox addresses for `mailbox.send`.

## Applicable Manuals (read before editing)
- `ai-docs/manuals/ws-mcp.md`
- `ai-docs/manuals/release-compatibility.md`
- `ai-docs/manuals/performance.md`
- `ai-docs/manuals/testing.md`
- `ai-docs/manuals/wsflow-mirroring.md`
- `ai-docs/manuals/shipped-surface-boundary.md`

## Compatibility Tier
- **T0 transparent**: purely additive MCP tool (`mailbox.workspace_peers`) and purely additive daemon loopback endpoint (`GET /session-peers`). Existing `mailbox.lookup_peers` and `session.roster` behavior and schemas remain untouched; no on-disk file schema changes.

## Design Requirements
1. **Daemon endpoint `GET /session-peers`**:
   - Protected by the existing loopback bearer/auth middleware (`internal/wsdashboard/localhost_auth.go`), accepting the caller's session identity (session key / reply ID) as query/header matching existing daemon loopback conventions.
   - **Zero added file I/O / zero subprocess spawns**: project exclusively from in-memory daemon session/rail state (never invoke `git` or read disk files on interactive requests).
   - **Visibility rules**:
     - **Root / top-level lead caller**: return sibling root sessions in the same worktree AND root sessions in other worktrees belonging to the same `RailWorkspace`, **excluding**: self, unlisted sessions, sessions where `!InSessionList()` (archived/closed/deleted/hidden), and **all child subagents**.
     - **Child subagent caller**: return its **own parent** (`role: "parent"`) and its **own direct siblings** sharing that parent (`role: "sibling"`), derived from in-memory parent/children tracking (`s.sessions.children` + daemon session metadata), excluding self and closed/unlisted sessions.
   - **Per-peer response fields**:
     - `mailbox`: `"id:<reply-id>"`
     - `label`: session display label
     - `worktree`: worktree path
     - `branch`: in-memory git branch (empty if unknown)
     - `harness`: harness identifier (e.g. `agy`, `codex`, `claude`, `pi`)
     - `status`: `"running"` | `"idle"` | `"stopped"`
     - `role`: omitted for root callers; `"parent"` or `"sibling"` for child callers
2. **MCP tool `mailbox.workspace_peers`**:
   - Open to both root leads and child subagents (read-only authority permitted).
   - Arguments: `session_key` (required), `format` (optional `"json"` for structured JSON; compact human-readable text by default).
   - Keep tool description/schema compact to stay strictly under the `internal/mcp` per-tool schema byte cap (1450 B).
   - Wire into MCP server tool registration, `ws/call` dispatch, daemon forwarder, and any mirrored capability/runtime/package files (`agents-plugin-wsflow/runtime.json`, `scripts/generate-package-assets.py`, etc. — check exact repo tests and manifests).
   - Do not mutate mailbox state (pure read-only query; no unexpected reply-id side effects).
3. **Tests & Verification (all Go tests/builds remotely on `w5090` via `D:/sys_lock.sh remote w5090 run`)**:
   - Unit + HTTP handler tests for `GET /session-peers` covering:
     - Root caller sees same-worktree sibling roots + cross-worktree same-workspace roots, excludes self, closed/hidden (`!InSessionList()`), unlisted, other workspaces, and all child subagents.
     - Child caller sees parent (`role: "parent"`) + direct siblings (`role: "sibling"`), excludes self, closed/unlisted, cousins/unrelated roots.
     - Loopback auth enforcement.
     - Zero added file I/O assertion (beyond established common loopback auth baseline if applicable).
   - MCP tool tests covering schema size cap, `format: "json"` and text rendering, root & child authority access, and daemon forwarding.
   - Run `go test -short ./internal/wsdashboard/... ./internal/mcp/...`, targeted `-race`, `go build ./cmd/ws-mcp`, and `agents-plugin-wsflow` contract/manifest tests on `w5090`.
   - Never run local `go test` or `go build`.
   - Do not poll `exec.tail` or `sys_lock status` in a loop — launch async remote jobs and end turn cleanly to wait for `<ws:exec>` completion.
   - Commit via `ws/git.commit` on `impl/develop/workspace-peer-sessions-mcp` including this plan file unchanged, with no `Co-Authored-By` trailer.
