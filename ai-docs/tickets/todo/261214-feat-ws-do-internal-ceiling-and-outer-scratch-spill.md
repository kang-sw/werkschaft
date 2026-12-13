---
title: "ws/do 내부 4 MiB fail-closed 컨텍스트 예산 및 외부 반환 스크래치 실파일 스필"
related:
  261203-feat-mcp-ws-do-dsl-and-code-mode: origin of ws/do MaxReturnBytes (48 KiB) and MaxTotalBytes (64 KiB)
---

# `ws/do` Internal `4 MiB` Fail-Closed Call Budget and Outer Return Scratch-File Spill

## Background

Two production dogfood incidents on 2026-12-13 exposed a silent-truncation trap inside `ws/do` (Code Mode / Goja) scripts:

1. **Silent read truncation (I1 worker):** Calling `ws.fs_read({ path: "ai-docs/manuals/release-compatibility.md", format: "json" })` (~133 KB) inside `ws/do` silently returned a truncated slice because `doArguments` (`agents-plugin-tool/internal/mcp/do_tool.go:86,120-123`) deliberately overrides `fs.read` JSON `max_bytes` down to `24 KiB` (`doFSReadDefaultMaxBytes = 24576`), while default text mode caps at `4 KiB` / `200` lines / `512 B` line cuts (`server_fs.go:35-40`).
2. **Active file corruption / tail loss (I2–I5 whiteboard child):** A worker read `stream_residency_test.go` via `ws.fs_read({ path, format: "json" })` inside `ws/do` without chunk bounds, did not check `truncated: true`, and wrote the truncated ~300-line payload back via `fs_write`, cutting off the tail of the file before the parent caught it.

Source audit across `internal/mcp` and `internal/wsdo` revealed the root cause:
- `invokeDoTool` (`do_tool.go:559`) passes `dispatchOptions{doInner: true}` only to `s.callToolInternal` without attaching a `ws/do` budget or flag to `context.Context`, and most read handlers in `server_dispatch.go:457-644` do not receive `ctx` or `dispatchOptions`.
- 11 data-read tools/families (`fs.read`, `fs.grep`, `fs.glob`, `fs.list`, `git.diff`, `git.search`, `whiteboard.query`, `whiteboard.read_referenced`, `rationale.query`, `conv.read`, `session.list_user_commands`, `web.fetch`) plus `exec.tail` apply ad-hoc `4–64 KiB` caps (`session.list_user_commands` even mutates its JSON return shape from an array to `{commands, truncated: true}` at `32 KiB`).
- Several of those tight inner caps (`24 KiB` / `32 KiB`) existed only because `wsdo.DefaultLimits()` (`wsdo/types.go:44-51`) caps the **outer** `ws/do` return value at `MaxReturnBytes = 49152` (`48 KiB`, mechanically derived from `wslive.TextBytes (64 KiB) - 16 KiB trace reserve` in `a08c5a21a3`) and byte-slices oversized JSON returns mid-payload (`wsdo/format.go:64-88`).
- Meanwhile, Goja's `hardeningScript` (`wsdo/run.go:760,811-826`) caps `MaxStringBytes` at `1 MiB` (even though `HeapGrowthLimit` is `128 MiB`), which would reject `.join()` on 2–4 MiB files unless aligned with the raised inner ceiling.

Direct MCP tool results enter the LLM context window directly and need tight `4–64 KiB` caps. Intermediate values inside `ws/do` live in the Goja heap and never enter the LLM context unless explicitly returned — so inner read calls should allow lossless reads up to a safe `4 MiB` ceiling (failing closed with an actionable chunking error if exceeded), while oversized outer `ws/do` returns should spill cleanly to the session's existing real-file scratchpad (`<cache-root>/scratch/<id>/do-out/...`, already `fsGuardAllow` in `fs_cache_guard.go:272-274`) with a single-line nudge instead of dumping 48 KiB or half-cut JSON into chat context.

## Decisions

- **(3800)=a (Home Main handoff, 2026-12-13):** Raise the internal safety ceiling for read tools called inside `ws/do` instead of leaving `4–64 KiB` silent truncation active, and fail closed with an explicit error / chunked-read prompt when exceeded unless the caller opted into chunking (`offset`/`max_bytes`/`limit`/etc.).
  - Rejected: unbounded default-off inside `ws/do` (risks Goja UTF-16 + JSON OOM on multi-hundred-MB logs/binaries); keeping silent truncation.
- **(2857)=a:** Propagate `wsdo.CallBudget` on `context.Context` across all 11 Class A1 data-read tools/families (`fs.read`, `fs.grep`, `fs.glob`, `fs.list`, `git.diff`, `git.search`, `whiteboard.query`, `whiteboard.read_referenced`, `rationale.query`, `conv.read`, `session.list_user_commands`, `web.fetch`) and expand `exec.tail`'s explicit chunk ceiling to `4 MiB`. Keep command-execution previews (`exec.shell`, `exec.run`, `exec.locked`) non-failing so passing builds/tests with large stdout never throw JS errors or mask `exec_id`. Leave intentional count-paginated list tools (`git.log`, `conv.sessions/search/history/workspace`, `mailbox.history/lookup_peers`, `agent.list`, `companion.recall_memory`, `runtime.debug_events`, `exec.list`) and `daemon.curl`/`daemon.dom` unchanged.
  - Rejected: minimal Wave 1 of 5 tools only (`fs.read`, `git.diff`, `whiteboard.query`, `whiteboard.read_referenced`, `conv.read`), which would leave silent truncation traps (including `session.list_user_commands`'s 32 KiB shape flip) active in `ws/do`.
- **(2858)=a (with owner refinement):** Replace `ws/do`'s outer `48 KiB` truncation with real-file spill to the existing session scratchpad (`<cache-root>/scratch/<id>/do-out/...`) when the outer return exceeds the `12–16 KiB` threshold. Omit any 2–4 KiB preview snippet and return a **single-line nudge** carrying the spill path, total byte size, and total line count.
  - Rejected: pure in-memory virtual `sess/` store (unreadable by native `read_file`/`Grep` on non-cutover harnesses such as AGY and lost across daemon hot-reloads); strict `4 KiB` spill threshold (forces 2-turn round-trips on routine 4–12 KiB orchestration returns); retaining `48 KiB` truncation without spill; including a 2–4 KiB preview alongside the spill path.
- **(2859)=ok:** Set the inner `ws/do` safety ceiling to `4 MiB` (`wsdo.CallBudget{MaxPayloadBytes: 4 << 20}`) propagated via `context.Context`; align Goja `hardeningScript` `MaxStringBytes` (`wsdo/run.go:760`) from `1 MiB` to `4 MiB` (`1/32` of `HeapGrowthLimit = 128 MiB`) so `.join()` on 2–4 MiB strings succeeds; preserve `string` return types for default text-mode `fs.read`/`fs.grep`/`fs.glob`/`fs.list` inside `ws/do` by lifting their `4 KiB` / `200`-line / `512 B` line-cut up to `4 MiB` fail-closed when unchunked instead of auto-injecting `format: "json"`.
  - Rejected: auto-injecting `format: "json"` on `fs.*` inside `ws/do` (breaks scripts expecting `string` returns); keeping `MaxStringBytes = 1 MiB` (causes spurious errors when joining 2–4 MiB lines).
- **(2860)=ok:** Pure **T0 transparent** compatibility tier (`ai-docs/manuals/release-compatibility.md`): no MCP tool wire schema, `/mcp` hello, `tools_golden.json`, `testdata/return-shapes/baseline.json`, or on-disk store format changes. Queued for promotion and implementation after the `v0.55.7` release cut.

## Open Decision Queue

Last ID: (2866)

- (2864) [open] [technical] Pin the Phase 2 outer spill threshold within the confirmed `12–16 KiB` band to `16384` bytes (`16 KiB`) over `12288` bytes (`12 KiB`) — clean power-of-two boundary aligned with `whiteboard.query`/`conv.read` direct budgets while cutting the legacy `48 KiB` outer cap by 3x.
- (2865) [open] [technical] Emit the real OS scratch file path (`<cache-root>/scratch/<id>/do-out/<call-id>.<ext>`) in the Phase 2 one-line nudge AND add a thin `sess/` prefix alias in `ws/fs.*` (`fsResolvePath`) mapping `sess/<rel>` to `<scratch>/do-out/<rel>` (with traversal confinement) over emitting only a virtual `sess/` path — ensures AGY/Claude/Codex native `read_file`/`Grep` work immediately via the real path while `ws/fs.read`/`ws/fs.grep` accept either form.
- (2866) [open] [technical] Fall back to existing `48 KiB` `formatTruncate` (with an explicit filter-in-JS hint) when no session scratchpad root is available (unhosted/standalone `ws/do`) over failing the `ws/do` return or creating ad-hoc `/tmp` files — keeps standalone/unhosted `ws/do` bounded without leaking files outside managed cache roots.

## Constraints

- **Implementation Conventions manuals (read before editing):**
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`)
  - `ai-docs/manuals/ws-mcp.md` (`agents-plugin-tool/internal/mcp/`)
  - `ai-docs/manuals/performance.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/`)
- **Direct MCP caps unchanged:** Calls outside `ws/do` (`!inDo`) must preserve their existing `4–64 KiB` direct caps so direct MCP outputs never bloat LLM context.
- **Zero wire schema / parity churn (T0):** `TestToolsGoldenParity` (173 tools), `TestDocReturnShapePreservesExistingSurfaces` (`baseline.json`, 90 shaped), and `TestDocReturnShapeBindings` must pass without changing public tool schemas or return shapes.
- **Command-execution previews stay non-failing:** `exec.shell`, `exec.run`, and `exec.locked` completion previews must never fail closed into a JS error solely because command output exceeds `4 MiB` (which would mask exit status and `exec_id`).
- **Scratch spill isolation & hygiene:** Phase 2 spill files must reside strictly inside the calling session's `<cache-root>/scratch/<id>/do-out/` directory (`fsGuardAllow` in `fs_cache_guard.go:272-274`, inheriting 7-day idle pruning and session isolation); any `sess/` alias must reject `..` / absolute-escape traversal and cross-session access.
- **Event-driven tests:** Follow `ai-docs/manuals/testing.md` (no wall-clock sleeps).

## Phases

### Phase 1: Context-propagated `wsdo.CallBudget` (`4 MiB` fail-closed) across Class A1 read tools and `exec.tail`

#### Scope

1. **Context carrier & Goja alignment (`internal/wsdo`, `internal/mcp`):**
   - Define `wsdo.CallBudget` (`MaxPayloadBytes: 4 << 20`, strict unchunked fail-closed flag) and attach it to `invokeCtx` inside `wsdo.Run` / `invokeDoTool` (`do_tool.go:559`, `wsdo/run.go:577`).
   - Plumb `ctx` in `server_dispatch.go:457-644` into the read handlers that currently omit it (`callFS`, `handleGitDiff`, `handleGitLog`, `handleRationaleQuery`, `handleWhiteboardQuery`, `handleWhiteboardReadReferenced`, `handleUserCommandTool`, `handleTicketsQuery`).
   - Remove the `doFSReadDefaultMaxBytes` (`24 KiB`) override in `do_tool.go:86,120-123`.
   - Raise `wsdo/run.go:760` `MaxStringBytes` from `1 << 20` (`1 MiB`) to `4 << 20` (`4 MiB`).
2. **Handler enforcement across Class A1 tools + `exec.tail` (`internal/mcp`, `internal/wsgit`, `internal/wsrationale`, `internal/wswhiteboard`, `internal/wsconvidx`, `internal/wsweb`, `internal/execjob`):**
   - When `wsdo.CallBudget` is absent (`!inDo`): preserve all existing direct-MCP caps untouched.
   - When `wsdo.CallBudget` is present (`inDo`):
     - **Explicit chunking/paging args passed** (`offset`, `byte_offset`, `limit`, `max_bytes`, `from_byte`, `bytes`, etc.): honor the caller's requested slice, clamping explicit byte caps up to `4 MiB` (including `exec.tail` `bytes` up to `4 MiB`).
     - **No chunking/paging args passed** on Class A1 tools (`fs.read`, `fs.grep`, `fs.glob`, `fs.list`, `git.diff`, `git.search`, `whiteboard.query`, `whiteboard.read_referenced`, `rationale.query`, `conv.read`, `session.list_user_commands`, `web.fetch`): allow lossless payload return up to `4 MiB` (including lifting `fs.*` text-mode `4 KiB` / `200`-line / `512 B` line cuts while keeping `string` return type, lifting `rationale.query`'s `4096 B` `rec.Text` cut, and keeping `session.list_user_commands`'s JSON array shape up to `4 MiB`). If the full payload exceeds `4 MiB`, **fail closed** (MCP `isError: true` -> throwable JS `Error` in Goja) with an actionable message stating the actual size (or `> 4 MiB` for streaming reads) and the exact chunking/narrowing parameters for that tool.
     - Keep `exec.shell`, `exec.run`, and `exec.locked` completion previews non-failing, and leave Class B intentional count-paginated list tools and `daemon.*` unchanged.

#### Verification Expectations

- Targeted and `-race` tests across `internal/wsdo`, `internal/mcp`, `internal/wsgit`, `internal/wsrationale`, `internal/wswhiteboard`, `internal/wsconvidx`, `internal/wsweb`, and `internal/execjob` verifying:
  - Direct MCP (`!inDo`) caps are completely unchanged.
  - Inside `ws/do`: `fs.read` (JSON and default text `string`), `fs.grep`/`glob`/`list`, `git.diff`, `git.search`, `whiteboard.query`/`read_referenced`, `rationale.query`, `conv.read`, `session.list_user_commands`, and `web.fetch` return `> 64 KiB` (e.g. `~150 KiB`) payloads losslessly without truncation, and fail closed with an actionable JS `Error` naming size and chunking/narrowing parameters when exceeding `4 MiB`.
  - Explicit chunking args inside `ws/do` (including `exec.tail` with `bytes > 64 KiB` up to `4 MiB`) return the requested slice cleanly without failing closed.
  - `exec.shell`/`exec.run`/`exec.locked` with large stdout still succeed without throwing a fail-closed error.
  - Goja `Array.prototype.join` / string operations on `2–4 MiB` strings succeed under the aligned `MaxStringBytes = 4 MiB` guard.
  - `TestToolsGoldenParity`, `TestDocReturnShapePreservesExistingSurfaces`, and `TestDocReturnShapeBindings` pass unchanged.
- `go vet ./...`, `gofmt -l`, and independent `code-review-lite` CLEAR.

### Phase 2: Outer `ws/do` return spill to session scratchpad with one-line nudge

#### Scope

1. **Outer return spill (`internal/wsdo`, `internal/mcp`):**
   - Before truncating in `wsdo/format.go` (`FormatSuccess` / `do_tool.go`), when the serialized outer `ws/do` return payload exceeds the settled threshold (`16 KiB` per `(2864)`) and a session scratchpad root is available (`wsagent/scratch_root.go`), atomically write the complete return payload to `<cache-root>/scratch/<id>/do-out/<call-id>.<ext>` (`.json` for structured values, `.txt` for plain strings).
   - Replace the oversized return body with a **single-line nudge** stating the spill file path, total byte size, and total line count (no 2–4 KiB preview snippet), preserving the existing `--- trace (...) ---` footer behavior when trace is requested.
   - When no scratchpad root exists (standalone/unhosted `ws/do`), retain the fallback defined in `(2866)`.
2. **Optional `sess/` alias & test updates (`internal/mcp`):**
   - Wire the `sess/` prefix alias in `server_fs.go` (`fsResolvePath`) per `(2865)`, enforcing strict confinement inside the calling session's `<scratch>/do-out/` directory (rejecting `..`, symlinks escaping the dir, and cross-session paths).
   - Update the 4 legacy direct-return truncation tests (`do_tool_test.go`, `server_fs_json_test.go`, `user_commands_test.go`, `server_exec_tail_test.go`) to assert the new inner lossless + outer scratch-spill contract.

#### Verification Expectations

- Targeted and `-race` tests verifying:
  - Outer `ws/do` returns `<= 16 KiB` return inline unchanged; returns `> 16 KiB` write the complete, valid payload to `<cache-root>/scratch/<id>/do-out/...` and respond with a single-line nudge containing exact path, byte count, and line count (no mid-JSON slice and no 2–4 KiB preview).
  - Spilled files are readable verbatim via both `ws/fs.read` / `ws/fs.grep` (real OS path and `sess/` alias) and direct OS `os.ReadFile`, pass `fs_cache_guard.go`, and reject `sess/../...` or symlink escape attempts.
  - Unhosted/standalone `ws/do` without a scratchpad root falls back cleanly without error or `/tmp` leakage.
- Full `-race` checks for `./internal/wsdo/...` and `./internal/mcp/...`, `go vet ./...`, `gofmt -l`, and independent `code-review-lite` CLEAR before closing the ticket to `.done/`.
