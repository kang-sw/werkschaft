---
title: "ws/do 내부 4 MiB fail-closed 컨텍스트 예산 및 외부 반환 스크래치 실파일 스필"
related:
  261203-feat-mcp-ws-do-dsl-and-code-mode: origin of ws/do MaxReturnBytes (48 KiB) and MaxTotalBytes (64 KiB)
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 81643c4ce6a17f8d
completed: 2026-12-14
---

# `ws/do` Internal `4 MiB` Fail-Closed Call Budget and Outer Return Scratch-File Spill

## Background

Two production dogfood incidents on 2026-12-13 exposed a silent-truncation trap inside `ws/do` (Code Mode / Goja) scripts:

1. **Silent read truncation (I1 worker):** Calling `ws.fs_read({ path: "ai-docs/manuals/release-compatibility.md", format: "json" })` (~133 KB) inside `ws/do` silently returned a truncated slice because `doArguments` (`agents-plugin-tool/internal/mcp/do_tool.go:86,120-123`) deliberately overrides `fs.read` JSON `max_bytes` down to `24 KiB` (`doFSReadDefaultMaxBytes = 24576`), while default text mode caps at `4 KiB` / `200` lines / `512 B` line cuts (`server_fs.go:35-40`).
2. **Active file corruption / tail loss (I2–I5 whiteboard child):** A worker read `stream_residency_test.go` via `ws.fs_read({ path, format: "json" })` inside `ws/do` without chunk bounds, did not check `truncated: true`, and wrote the truncated ~300-line payload back via `fs_write`, cutting off the tail of the file before the parent caught it.

Source audit across `internal/mcp` and `internal/wsdo` revealed the root cause:
- `invokeDoTool` (`do_tool.go:559`) passes `dispatchOptions{doInner: true}` only to `s.callToolInternal` without attaching a `ws/do` budget or flag to `context.Context`, and most read handlers dispatched from the `server_dispatch.go` tool switch (`callFS` in `server_fs.go`, `handleGitDiff`/`handleRationaleQuery` in `server_dispatch_git_worktree.go`, `handleWhiteboardQuery` in `whiteboard_tools.go`, `handleWhiteboardReadReferenced` in `whiteboard_read_referenced.go`, `handleUserCommandTool` in `user_commands.go`) do not receive `ctx` or `dispatchOptions`.
- 12 data-read tools/families (`fs.read`, `fs.grep`, `fs.glob`, `fs.list`, `git.diff`, `git.search`, `whiteboard.query`, `whiteboard.read_referenced`, `rationale.query`, `conv.read`, `session.list_user_commands`, `web.fetch`) plus `exec.tail` apply ad-hoc `4–64 KiB` caps (`session.list_user_commands` even mutates its JSON return shape from an array to `{commands, truncated: true}` at `32 KiB`).
- Several of those tight inner caps (`24 KiB` / `32 KiB`) existed only because `wsdo.DefaultLimits()` (`wsdo/types.go:44-51`) caps the **outer** `ws/do` return value at `MaxReturnBytes = 49152` (`48 KiB`, mechanically derived from `wslive.TextBytes (64 KiB) - 16 KiB trace reserve` in `a08c5a21a3`) and byte-slices oversized JSON returns mid-payload (`wsdo/format.go:64-88`).
- Meanwhile, Goja's `hardeningScript` (`wsdo/run.go:760,811-826`) caps `MaxStringBytes` at `1 MiB` (even though `HeapGrowthLimit` is `128 MiB`), which would reject `.join()` on 2–4 MiB files unless aligned with the raised inner ceiling.

Direct MCP tool results enter the LLM context window directly and need tight `4–64 KiB` caps. Intermediate values inside `ws/do` live in the Goja heap and never enter the LLM context unless explicitly returned — so inner read calls should allow lossless reads up to a safe `4 MiB` ceiling (failing closed with an actionable chunking error if exceeded), while oversized outer `ws/do` returns should spill cleanly to the session's existing real-file scratchpad (`<cache-root>/scratch/<id>/do-out/...`, already `fsGuardAllow` in `fs_cache_guard.go:273-274`) with a single-line nudge instead of dumping 48 KiB or half-cut JSON into chat context.

## Decisions

- **(3800)=a (Home Main handoff, 2026-12-13):** Raise the internal safety ceiling for read tools called inside `ws/do` instead of leaving `4–64 KiB` silent truncation active, and fail closed with an explicit error / chunked-read prompt when exceeded unless the caller opted into chunking (`offset`/`max_bytes`/`limit`/etc.).
  - Rejected: unbounded default-off inside `ws/do` (risks Goja UTF-16 + JSON OOM on multi-hundred-MB logs/binaries); keeping silent truncation.
- **(2857)=a:** Propagate `wsdo.CallBudget` on `context.Context` across all 12 Class A1 data-read tools/families (`fs.read`, `fs.grep`, `fs.glob`, `fs.list`, `git.diff`, `git.search`, `whiteboard.query`, `whiteboard.read_referenced`, `rationale.query`, `conv.read`, `session.list_user_commands`, `web.fetch`) and expand `exec.tail`'s explicit chunk ceiling to `4 MiB`. Keep command-execution previews (`exec.shell`, `exec.run`, `exec.locked`) non-failing so passing builds/tests with large stdout never throw JS errors or mask `exec_id`. Leave intentional count-paginated list tools (`git.log`, `conv.sessions/search/history/workspace`, `mailbox.history/lookup_peers`, `agent.list`, `companion.recall_memory`, `runtime.debug_events`, `exec.list`) and `daemon.curl`/`daemon.dom` unchanged.
  - Rejected: minimal Wave 1 of 5 tools only (`fs.read`, `git.diff`, `whiteboard.query`, `whiteboard.read_referenced`, `conv.read`), which would leave silent truncation traps (including `session.list_user_commands`'s 32 KiB shape flip) active in `ws/do`.
- **(2858)=a (with owner refinement):** Replace `ws/do`'s outer `48 KiB` truncation with real-file spill to the existing session scratchpad (`<cache-root>/scratch/<id>/do-out/...`) when the outer return exceeds the `12–16 KiB` threshold. Omit any 2–4 KiB preview snippet and return a **single-line nudge** carrying the spill path, total byte size, and total line count.
  - Rejected: pure in-memory virtual `sess/` store (unreadable by native `read_file`/`Grep` on non-cutover harnesses such as AGY and lost across daemon hot-reloads); strict `4 KiB` spill threshold (forces 2-turn round-trips on routine 4–12 KiB orchestration returns); retaining `48 KiB` truncation without spill; including a 2–4 KiB preview alongside the spill path.
- **(2859)=ok:** Set the inner `ws/do` safety ceiling to `4 MiB` (`wsdo.CallBudget{MaxPayloadBytes: 4 << 20}`) propagated via `context.Context`; align Goja `hardeningScript` `MaxStringBytes` (`wsdo/run.go:760`) from `1 MiB` to `4 MiB` (`1/32` of `HeapGrowthLimit = 128 MiB`) so `.join()` on 2–4 MiB strings succeeds; preserve `string` return types for default text-mode `fs.read`/`fs.grep`/`fs.glob`/`fs.list` inside `ws/do` by lifting their `4 KiB` / `200`-line / `512 B` line-cut up to `4 MiB` fail-closed when unchunked instead of auto-injecting `format: "json"`.
  - Rejected: auto-injecting `format: "json"` on `fs.*` inside `ws/do` (breaks scripts expecting `string` returns); keeping `MaxStringBytes = 1 MiB` (causes spurious errors when joining 2–4 MiB lines).
- **(2860)=ok:** Pure **T0 transparent** compatibility tier (`ai-docs/manuals/release-compatibility.md`): no MCP tool wire schema, `/mcp` hello, `tools_golden.json`, `testdata/return-shapes/baseline.json`, or on-disk store format changes. Queued for promotion and implementation after the `v0.55.7` release cut.
- **(2864)=ok:** Pin the Phase 2 outer spill threshold within the confirmed `12–16 KiB` band to `16384` bytes (`16 KiB`).
  - Rejected: `12288` bytes (`12 KiB`) threshold (less aligned with `whiteboard.query`/`conv.read` direct budgets and power-of-two sizing).
- **(2865) (owner override):** Emit **only** the real absolute OS scratch file path (`<cache-root>/scratch/<id>/do-out/<call-id>.<ext>`) in the Phase 2 one-line nudge and omit any `sess/` prefix alias in `ws/fs.*`. Keeps both native harness file tools (`read_file`/`Grep`) and `ws/fs.*` working directly on the real path without adding path-alias complexity to `fsResolvePath`.
  - Rejected: adding a `sess/<rel>` alias in `ws/fs.*` (`fsResolvePath`); emitting only a virtual `sess/` path.
- **(2866)=ok:** When no session scratchpad root is available (unhosted/standalone `ws/do`), fall back to the existing `48 KiB` `formatTruncate` (with an explicit filter-in-JS hint).
  - Rejected: failing the `ws/do` return or creating ad-hoc `/tmp` files outside managed cache roots.
- **(2873) [technical, auto-confirmed]:** Chunking opt-in inside `ws/do` is defined per tool by its existing schema arguments. Byte-cap arguments (`fs.read`/`whiteboard.read_referenced`/`whiteboard.query`/`conv.read` `max_bytes`, `exec.tail` `bytes`) are the only opt-in that authorizes a truncated slice (clamped up to `4 MiB`). Window arguments (`offset`, `byte_offset`, `limit`, `from_byte`, `conv.read` `context_before`/`context_after`) select the window, which is then returned losslessly up to `4 MiB` or fails closed. Tools with no chunking argument (`fs.list`, `git.diff`, `git.search`, `session.list_user_commands`, `web.fetch`) are always unchunked: lossless up to `4 MiB`, else fail closed naming the actual size and that tool's narrowing arguments (`fs.list` `glob`; `git.diff` `paths`/`range`/`mode`; `git.search` `paths`/`options` such as `--max-count`) or, for tools without any (`session.list_user_commands`, `web.fetch`), stating that the payload exceeds the `ws/do` ceiling. Implicit default count/page sizes (`fs.grep`/`fs.glob`/`rationale.query`/`whiteboard.query` `limit` defaults) stay unchanged because they already surface continuation (`next_offset`/`truncated`); only byte and line-length caps lift.
  - Byte-cap-only truncation over count-window truncation - a count/offset window carries no byte intent, so silently byte-cutting it would reintroduce the trap this ticket removes; uncertainty: whether any tool's count default proves too small in practice is left to dogfood.
- **(2874) [announced, auto-confirmed]:** Keep the `doArguments` `agent.list` compact default (`full=false` when absent) while removing the `doFSReadDefaultMaxBytes` override. Citation: `03d5bd739d` (prevents ~437 KB unbounded arrays) and `(2857)`, which leaves `agent.list` unchanged.
- **(2875) [technical, auto-confirmed]:** Phase 1 may land and ship without Phase 2. In the interim, inner values become lossless while outer returns above `48 KiB` keep today's `formatTruncate`. Phase 1 verification asserts inner payloads inside the script (length/hash), not via the outer return.
  - Independent Phase 1 landing over a joint landing - the interim outer behavior is identical to HEAD, so there is no regression, and the inner silent-truncation trap (the incident cause) closes sooner.
- **(2876) [technical, auto-confirmed]:** The spill `<call-id>` is unique per outer `ws/do` invocation and stays unique across daemon restarts: the `ws/do` run sequence (`seq` in `do_tool.go`) plus a random or timestamp suffix, never the inner `do-<seq>-<step>` id alone. The `16 KiB` threshold is measured on the serialized return body alone, excluding the `--- trace (...) ---` footer, which keeps its own budget. The extension follows the JS return value's type: any JS `string` (even JSON-looking) → `.txt` written verbatim; any other value → `.json`.
  - Body-only threshold over body-plus-trace - trace size depends on the call count rather than on the payload, so including it would make spill depend on how many tool calls the script made; type-based extension over content sniffing - deterministic, and matches the existing string-vs-JSON branch in `formatSuccess`.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Direct MCP caps unchanged:** Calls outside `ws/do` (`!inDo`) must preserve their existing `4–64 KiB` direct caps so direct MCP outputs never bloat LLM context.
- **Zero wire schema / parity churn (T0):** `TestToolsGoldenParity` (173 tools), `TestDocReturnShapePreservesExistingSurfaces` (`baseline.json`, 90 shaped), and `TestDocReturnShapeBindings` must pass without changing public tool schemas or return shapes.
- **Command-execution previews stay non-failing:** `exec.shell`, `exec.run`, and `exec.locked` completion previews must never fail closed into a JS error solely because command output exceeds `4 MiB` (which would mask exit status and `exec_id`).
- **Scratch spill isolation & hygiene:** Phase 2 spill files must reside strictly inside the calling session's `<cache-root>/scratch/<id>/do-out/` directory (`fsGuardAllow` in `fs_cache_guard.go:273-274`, inheriting 7-day idle pruning and session isolation), emitting only the absolute OS path with no virtual `sess/` alias.
- **Event-driven tests:** Follow `ai-docs/manuals/testing.md` (no wall-clock sleeps).

## Prior Decisions

- 03d5bd739d (2026-12-13, commit): "T0 dogfood fix from Home Discussion (3ec352b818): injects full=false only inside doArguments auto-JSON branch for canonical agent.list when full is absent, preventing ~437KB unbounded legacy arrays." — bearing: constrains (Phase 1 edits the same doArguments region of do_tool.go; the agent.list full=false default must survive)
- 261213-bug-fs-cache-root-deny-by-default-allowlist (2026-12-13, commit): "Owner approved (2819)=a ... enforce fail-closed CacheRoot deny-by-default allowlist" — bearing: constrains (spill under `scratch/<id>/do-out/` must stay inside the `fsGuardAllow` scratch segment)
- 1c5f026982 (2026-12-13, commit): "Per-request dedupe-before-resolve invariant: memoize fsGuardResolve by cleaned literal candidate within construction ... Reject cross-call caching so symlink validation stays fresh" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdo/{run,format,types}.go, internal/mcp/{do_tool,server_dispatch,server_fs,user_commands,whiteboard_tools,whiteboard_read_referenced}.go and more |
| scope.surface | cross-module | wsdo, mcp, wsgit, wsrationale, wswhiteboard, wsconvidx, wsweb, execjob |
| scope.new_public_symbol | yes | wsdo.CallBudget (does not exist at HEAD: empty git grep) |
| scope.new_type_contract | yes | CallBudget on context.Context; spill nudge return contract |
| scope.test_surface | existing | do_tool_test.go, server_fs_json_test.go, user_commands_test.go, server_exec_tail_test.go, wsdo/run_test.go:161 asserts MaxStringBytes 1048576 and must be updated; new files likely |
| complexity.reuse_points | confirmed | fsGuardAllow scratch segment (fs_cache_guard.go:273-274), wsfs.ScratchBinding.SessionDir (file_intent.go:102), formatTruncate (format.go:123) |
| complexity.side_effect_risk | high | cross-cutting handler changes across 12+ tools; 4 MiB payloads in Goja heap; new file writes |
| risk.correctness | high | fail-closed vs chunking-arg detection per tool, text-mode string lifting |
| risk.fit | moderate | handlers lack ctx at HEAD (handleGitDiff, handleRationaleQuery, handleTicketsQuery, callFS take no ctx) |
| risk.test | high | 4 legacy tests flip contract; run_test.go:161 pins MaxStringBytes; -race suites are ~20 min |
| risk.security_or_contract | moderate | T0 golden parity (173 tools, 90 shaped verified) plus scratch confinement |

## Phases

### Phase 1: Context-propagated `wsdo.CallBudget` (`4 MiB` fail-closed) across Class A1 read tools and `exec.tail`

#### Scope

1. **Context carrier & Goja alignment (`internal/wsdo`, `internal/mcp`):**
   - Define `wsdo.CallBudget` (`MaxPayloadBytes: 4 << 20`, strict unchunked fail-closed flag) and attach it to `invokeCtx` inside `wsdo.Run` / `invokeDoTool` (`do_tool.go:559`, `wsdo/run.go:577`).
   - Plumb `ctx` from the `server_dispatch.go` tool switch into the read handlers that currently omit it (`callFS` in `server_fs.go`; `handleGitDiff`, `handleGitLog`, `handleRationaleQuery` in `server_dispatch_git_worktree.go`; `handleWhiteboardQuery` in `whiteboard_tools.go`; `handleWhiteboardReadReferenced` in `whiteboard_read_referenced.go`; `handleUserCommandTool` in `user_commands.go`; `handleTicketsQuery` in `server_dispatch_tickets_playbook.go`).
   - Keep the neighbouring `doArguments` `agent.list` `full=false` default (per `(2874)`).
   - Remove the `doFSReadDefaultMaxBytes` (`24 KiB`) override in `do_tool.go:86,120-123`.
   - Raise `wsdo/run.go:760` `MaxStringBytes` from `1 << 20` (`1 MiB`) to `4 << 20` (`4 MiB`).
2. **Handler enforcement across Class A1 tools + `exec.tail` (`internal/mcp`, `internal/wsgit`, `internal/wsrationale`, `internal/wswhiteboard`, `internal/wsconvidx`, `internal/wsweb`, `internal/execjob`):**
   - When `wsdo.CallBudget` is absent (`!inDo`): preserve all existing direct-MCP caps untouched.
   - When `wsdo.CallBudget` is present (`inDo`):
     - **Explicit chunking/paging args passed** (`offset`, `byte_offset`, `limit`, `max_bytes`, `from_byte`, `bytes`, etc.): honor the caller's requested slice, clamping explicit byte caps up to `4 MiB` (including `exec.tail` `bytes` up to `4 MiB`); only byte-cap arguments authorize a truncated slice, while window arguments return their window losslessly up to `4 MiB` or fail closed (per-tool argument classes in `(2873)`).
     - **No chunking/paging args passed** on Class A1 tools (`fs.read`, `fs.grep`, `fs.glob`, `fs.list`, `git.diff`, `git.search`, `whiteboard.query`, `whiteboard.read_referenced`, `rationale.query`, `conv.read`, `session.list_user_commands`, `web.fetch`): allow lossless payload return up to `4 MiB` (including lifting `fs.*` text-mode `4 KiB` / `200`-line / `512 B` line cuts while keeping `string` return type, lifting `rationale.query`'s `4096 B` `rec.Text` cut, and keeping `session.list_user_commands`'s JSON array shape up to `4 MiB`). If the full payload exceeds `4 MiB`, **fail closed** (MCP `isError: true` -> throwable JS `Error` in Goja) with an actionable message stating the actual size (or `> 4 MiB` for streaming reads) and the exact chunking/narrowing parameters for that tool.
     - Keep `exec.shell`, `exec.run`, and `exec.locked` completion previews non-failing, and leave Class B intentional count-paginated list tools and `daemon.*` unchanged.
3. **Inner-cap test updates (`internal/wsdo`, `internal/mcp`):**
   - Update the inner per-tool cap assertions this phase flips: the `fs.read` `24 KiB` `ws/do` cap (`do_tool_test.go`, `server_fs_json_test.go`), the `session.list_user_commands` `32 KiB` shape flip (`user_commands_test.go`), the `exec.tail` byte ceiling (`server_exec_tail_test.go`), and the `MaxStringBytes = 1048576` pin (`wsdo/run_test.go:161`). Outer-return (`48 KiB` `formatTruncate`) assertions stay until Phase 2.
4. **Interim state (per `(2875)`):** Phase 1 may land alone; until Phase 2, outer `ws/do` returns above `48 KiB` keep today's `formatTruncate` behavior.

#### Verification Expectations

- Targeted and `-race` tests across `internal/wsdo`, `internal/mcp`, `internal/wsgit`, `internal/wsrationale`, `internal/wswhiteboard`, `internal/wsconvidx`, `internal/wsweb`, and `internal/execjob` verifying:
  - Direct MCP (`!inDo`) caps are completely unchanged.
  - Inside `ws/do`: `fs.read` (JSON and default text `string`), `fs.grep`/`glob`/`list`, `git.diff`, `git.search`, `whiteboard.query`/`read_referenced`, `rationale.query`, `conv.read`, `session.list_user_commands`, and `web.fetch` return `> 64 KiB` (e.g. `~150 KiB`) payloads losslessly without truncation (asserted on the inner value inside the script, e.g. returning its byte length and hash, not on the outer return body), and fail closed with an actionable JS `Error` naming size and chunking/narrowing parameters when exceeding `4 MiB`.
  - Explicit chunking args inside `ws/do` (including `exec.tail` with `bytes > 64 KiB` up to `4 MiB`) return the requested slice cleanly without failing closed.
  - `exec.shell`/`exec.run`/`exec.locked` with large stdout still succeed without throwing a fail-closed error.
  - Goja `Array.prototype.join` / string operations on `2–4 MiB` strings succeed under the aligned `MaxStringBytes = 4 MiB` guard (`wsdo/run_test.go:161` pin updated).
  - `TestToolsGoldenParity`, `TestDocReturnShapePreservesExistingSurfaces`, and `TestDocReturnShapeBindings` pass unchanged.
- `go vet ./...`, `gofmt -l`, and independent `code-review-lite` CLEAR.

### Result (b08320fdea) - 2026-12-14

Landed in `0e432822ae..b08320fdea` (4 commits):

- **Spine (`0e432822ae`):** `wsdo.CallBudget` (`internal/wsdo/budget.go`: `WithCallBudget`/`CallBudgetFrom`, `Max`/`Clamp`/`Fits`, `Exceeded` wrapping `ErrPayloadCeiling`), attached in `invokeDoTool` (not `wsdo.Run`, keeping `run.go`/`RunOptions` untouched for the concurrent `fix-wsdo-join-watchdog` branch); `doFSReadDefaultMaxBytes` removed, `agent.list` `full=false` default kept; `DefaultLimits().MaxStringBytes = DefaultCallPayloadBytes` (4 MiB) and the `run_test.go` pin updated.
- **`fs.*` (`098862fc35`):** `callFS` receives `ctx` and threads an `fsLimits` value (zero = direct constants). Inside `ws/do`, `fs.read` text returns the whole file as a `string` (no 200-line default, 2000 clamp, 512 B cut or 4 KiB budget), `fs.read` JSON returns the selected window losslessly unless an explicit `max_bytes` (clamped to 4 MiB) authorizes a slice, `fs.grep`/`fs.glob`/`fs.list` lift byte budgets, line cuts and the 500-entry text cap while count defaults and scan caps stay; over 4 MiB all fail closed naming their narrowing arguments.
- **`git.diff`, `git.search`, `rationale.query`, `session.list_user_commands`, `web.fetch` (`03d97dd2f6`):** `ctx` plumbed into `handleGitDiff`/`handleGitLog`/`handleRationaleQuery`/`handleUserCommandTool`/`handleTicketsQuery` (plumbing only for `git.log`/`tickets.query`). Inside `ws/do` these return lossless payloads up to 4 MiB (`git.diff` skips `TruncateDiffResult`; `git.search` buffer = ceiling; `rationale.query` uses unbudgeted `FormatText`/new `FormatJSON` lifting the 4096 B `rec.Text` cut; `session.list_user_commands` keeps its plain array shape; `web.fetch` raises `MaxOutputBytes` and reports size via additive `wsweb.Result.OutputBytes`) and fail closed beyond it.
- **`whiteboard.query`, `whiteboard.read_referenced`, `conv.read`, `exec.tail` (`b08320fdea`):** explicit `max_bytes`/`bytes` clamp up to 4 MiB (`wswhiteboard.QueryOptions`, `readBoardReferencedText` `maxLines`, `wsconvidx.ReadOptions`/`ConvReadRequest.MaxBytesCeiling`, `execjob` `*Within` methods); omitted byte caps return losslessly or fail closed (count paging is not a failure); `exec.tail` keeps its 4 KiB default and never fails closed. `exec.shell`/`exec.run`/`exec.locked` previews are unchanged and guard-tested inside `ws/do` with 5 MiB stdout (no throw, `exec_id`/exit status intact).

Verification (integrated at `b08320fdea`, `WS_MCP_NAMESPACE`/`WS_RSRC_DEV_CHECKOUT` unset):

- `go vet ./...`: pass, 0 warnings. `gofmt -l` over changed Go files: only `internal/wsweb/fetch.go`, already unformatted at base `23893125b4` (not touched by alignment here).
- `go test -race -count=1` for `internal/wsdo`, `wsgit`, `wsrationale`, `wswhiteboard`, `wsconvidx`, `wsweb`, `execjob`: all ok.
- `go test -count=1 -timeout 40m ./internal/mcp/... ./internal/wsdashboard/...`: `wsdashboard` and `mcp/toolgen` ok; `internal/mcp` fails only `TestToolsGoldenParity` (`agenda.list` definition) and `TestToolCatalogTiersAndBudget` (full lead catalog 30032 > 30000 B). Both are pre-existing on the base: `b97804df85` changed `agenda.list`/`compact` descriptions without regenerating `tools_golden.json`; this phase changes no tool schema, description, golden or return-shape baseline. `TestDocReturnShapePreservesExistingSurfaces` and `TestDocReturnShapeBindings` pass. Full `internal/mcp` `-race` is deferred to the Phase 2 integrated run.

Decisions: `conv.read` lifts only the read clamp; the index-time 64 KiB stored-entry clip (`wsconvidx` `MaxEntryBytes`) is out of scope, so entries indexed before are still clipped at storage. Fail-closed tests for `rationale.query`/`session.list_user_commands` use a small `CallBudget` at handler level (the user-command registry caps at 32 commands, far below 4 MiB). Streamed reads (`fs.read` text, `fs.grep`, `git.search`, `whiteboard.read_referenced`) report size as "more than 4194304 bytes".

### Phase 2: Outer `ws/do` return spill to session scratchpad with one-line nudge

#### Scope

1. **Outer return spill (`internal/wsdo`, `internal/mcp`):**
   - Before truncating in `wsdo/format.go` (`FormatSuccess` / `do_tool.go`), when the serialized outer `ws/do` return payload exceeds `16384` bytes (`16 KiB`, per `(2864)`) and a session scratchpad root is available (`wsagent/scratch_root.go`), atomically write the complete return payload to `<cache-root>/scratch/<id>/do-out/<call-id>.<ext>` (`.json` for structured values, `.txt` for plain strings), with `<call-id>`, the threshold measure, and the extension rule per `(2876)`.
   - Replace the oversized return body with a **single-line nudge** stating the real absolute OS spill file path (no `sess/` alias, per `(2865)`), total byte size, and total line count (no 2–4 KiB preview snippet), preserving the existing `--- trace (...) ---` footer behavior when trace is requested.
   - When no scratchpad root exists (standalone/unhosted `ws/do`), fall back to the existing `48 KiB` `formatTruncate` with an explicit filter-in-JS hint (per `(2866)`).
2. **Outer-return test updates (`internal/mcp`, `internal/wsdo`):**
   - Update the outer-return `48 KiB` `formatTruncate` assertions (e.g. in `do_tool_test.go`) to assert the scratch-spill contract for hosted calls and the `(2866)` fallback for unhosted calls; inner per-tool cap tests were already updated in Phase 1.

#### Verification Expectations

- Targeted and `-race` tests verifying:
  - Outer `ws/do` returns `<= 16 KiB` return inline unchanged; returns `> 16 KiB` write the complete, valid payload to `<cache-root>/scratch/<id>/do-out/...` and respond with a single-line nudge containing the exact absolute OS path, byte count, and line count (no mid-JSON slice, no `sess/` alias, and no 2–4 KiB preview).
  - Spilled files are readable verbatim via both `ws/fs.read` / `ws/fs.grep` (using the emitted absolute OS path) and direct OS `os.ReadFile`, pass `fs_cache_guard.go`, and remain confined to the calling session's scratch directory.
  - Unhosted/standalone `ws/do` without a scratchpad root falls back cleanly to `48 KiB` `formatTruncate` without error or `/tmp` leakage.
- Full `-race` checks for `./internal/wsdo/...` and `./internal/mcp/...`, `go vet ./...`, `gofmt -l`, and independent `code-review-lite` CLEAR before closing the ticket to `.done/`.

### Result (4a09f4d730) - 2026-12-14

Landed in `44f07fb311` (spill) and `4a09f4d730` (test hardening):

- **`wsdo` (`internal/wsdo/format.go`):** `SpillThreshold = 16 << 10`, `Spiller func(content []byte, ext string) (string, error)`, and `FormatResult(result, trace, limits, spill)`, which reproduces `Run`'s formatting (static-refused header duplicated in `resultHeaderErr` so `run.go` stays untouched) and spills a successful body whose compact JSON encoding exceeds 16 KiB (trace footer excluded). JS strings spill verbatim to `.txt`; other values spill as valid JSON indented with 2 spaces to `.json` so line-oriented `fs.read`/`fs.grep` work. The body becomes one line: `return value (<N> bytes, <M> lines) written to <absolute path>; read it with fs.read/fs.grep or a native file reader, or filter in JS before returning`, followed by the unchanged trace footer when retained. Without a spiller, or on spill failure, the 48 KiB `formatTruncate` stays, and the success-body notice gains `; filter or slice the value in JS before returning` (also on `Run`'s own output); error bodies and trace summaries keep the plain notice.
- **`mcp` (`internal/mcp/do_spill.go`, `do_tool.go`):** `handleDo` re-formats only when `Err == nil && HasValue && len(Formatted) > SpillThreshold` and the caller has an enabled scratch binding. Files land in `ScratchBinding.SessionDir()/do-out/do-<UTC yyyymmddThhmmss>-<seq>-<8 hex crypto/rand>.<ext>` after scratch-boundary checks before and after `MkdirAll(0700)`, via `CreateTemp` + `Rename` (0600, never overwriting), with scratch occupancy accounted. `wsfs.CheckScratchBoundary` is exported as a thin wrapper.
- Tests: `internal/wsdo/format_spill_test.go` and `internal/mcp/do_spill_test.go` (inline at <= 16 KiB, verbatim `.txt`, round-tripping `.json`, trace footer, readback via direct `fs.read` through `fs_cache_guard` and inner `ws.fs.read`/`ws.fs.grep`, distinct paths, unhosted 48 KiB fallback with hint and no files, symlinked `do-out` refused). `4a09f4d730` lets the `ws/do` `exec.locked` 5 MiB launch guard accept a `status: running` preview when a loaded `-race` run outlasts the 10 s synchronous window (contract: no throw, `exec_id`, bounded preview).

Verification (integrated, `WS_MCP_NAMESPACE`/`WS_RSRC_DEV_CHECKOUT` unset):

- `go vet ./...`: pass, 0 warnings. `gofmt -l` over changed Go files: only the base-dirty `internal/wsweb/fetch.go`.
- `go test -race -count=1 -timeout 40m ./internal/wsdo/... ./internal/wsfs/... ./internal/mcp/...` at `44f07fb311`: `wsdo`, `wsfs`, `mcp/toolgen` ok; `internal/mcp` failed `TestDoExecLockedLargeStdoutKeepsPreview` (timing, fixed in `4a09f4d730`; re-run of it and `TestDoExecLaunchLargeStdoutKeepsPreview` under `-race`: ok) plus the pre-existing `TestToolsGoldenParity` (`agenda.list`) and `TestToolCatalogTiersAndBudget` (30032 > 30000 B) base failures this ticket does not touch. No data races reported.
- Independent reviews over `23893125b4..44f07fb311`: `code-review-lite` clean with 2 Minor (request `ctx` now cancels direct git/rationale runs, intended per Phase 1 scope; spill uses the tree-shared `SessionDir` per the ticket), `code-review-performance:medium` clean with 3 Minor (re-format when a large trace inflates `Formatted`; double marshal on the rare spill path; no per-session `do-out` file cap beyond idle GC).
