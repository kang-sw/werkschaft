---
title: "코드 모드(ws/do) 공통 파일 도구 고도화·전 하네스 비대칭 개방·호출 스코프 raw blobs 및 opt-in 네이티브 FS 컷오버"
related:
  261203-feat-mcp-ws-do-dsl-and-code-mode: "prerequisite; introduced ws/do Goja code mode, Tier 0/1/2 catalog projection, and ws/doc"
  261204-bug-code-mode-child-double-surface-and-readonly-catalog: "prior art; fixed child double surfaces and read-only ChildSafeWSTools discovery/runtime parity"
---

# Code Mode Shared Filesystem Parity, Asymmetric Cross-Harness Exposure, Call-Scoped Raw Blobs, and Opt-In Native FS Cutover

## Background

Today `ws/do` has no blanket ban on filesystem tools, but external harnesses cannot use `ws/fs.*` uniformly:

- **Claude and AGY** do not receive daemon `fs.*` tools at all; **Codex** receives only daemon read tools (`fs.read`, `fs.grep`, `fs.list`) because exec cutover removes its shell; **Werk** exposes both daemon read and write tools, yet calling `ws.fs_write` / `ws.fs_edit` inside `ws/do` fails because `callFSWrite` requires the active model tool call name and arguments to match the exact file tool call (`agents-plugin-tool/internal/mcp/server_fs_write.go:76-92`; `internal/werk/file_calls.go:45-130`).
- Existing `ws/fs.*` tools lag behind native harness file tools: `fs.read` caps output at 4 KiB and truncates lines at 512 bytes before JS sees the content (`internal/mcp/server_fs.go:27-61`); there is no recursive `.gitignore`-aware `fs.glob`; `fs.grep` lacks context lines, `files`/`count` modes, and structured JSON output; `fs.edit` lacks optional `replace_all` and content-hash guardrails; and generic `internal/wsfs` mutations lack `.git/` write protection (unlike dashboard HTTP routes).
- Passing large or backtick/template-heavy file contents inside a JS `code` string in `ws/do` suffers from JSON-inside-JS double escaping and template-literal collisions (` `` ` `` and `${...}`).

This feature upgrades `ws/fs.*` to native-parity (T0), adds call-scoped `blobs` / `ws.blob(key)` to `ws/do`, opens `ws/fs.*` asymmetrically across all harnesses with authenticated inner-call write admission, and adds an opt-in (default OFF) native FS cutover path for Claude and Pi.

## Decisions

1. **Asymmetric cross-harness exposure (`(2551)=c`).**
   - Expose `fs.edit` and `fs.write` on **both** direct MCP `tools/list` and inside `ws/do` (for write-capable sessions) so complex single-file multi-hunk edits avoid JS glue while batch edits work in one `ws/do` turn.
   - Keep `fs.read`, `fs.grep`, `fs.list`, and `fs.glob` centered on `ws/do` + `ws/doc` (Tier 2 catalog/discovery) by default so multi-file fan-out, filtering, and aggregation happen inside Goja without bloating the LLM context window or duplicating native read schemas.
   - Promote `fs.read`, `fs.grep`, `fs.list`, and `fs.glob` to direct `tools/list` **only** when a harness session runs with daemon-only / native-FS-cutover active (Werk today, Codex daemon-read cutover today, and opt-in Claude/Pi cutover in Phase 3).
   - *Rejected:* (a) `ws/do` + `ws/doc`-only for all 5+ tools (forces JS boilerplate for complex single-file replacements); (b) unconditional direct `tools/list` + `ws/do` for all 5+ tools on every harness (unnecessary read/search schema duplication alongside native tools).

2. **Cross-harness write execution and `ws/do` inner mutation admission (`(2552)=a`).**
   - Execute `fs.write` and `fs.edit` immediately across all write-capable harnesses using the shared `authority` + `FileWriteSession` boundary (`workdir-write` containment to worktree + dynamically granted `extra_paths`, symlink canonicalization, pinned directory handles, credential/daemon-state protection, and `.git/` write guard).
   - For `ws/do` inner `fs.write`/`fs.edit` calls, mint a deterministic synthetic inner mutation identity `<do_id>#<seq>` (where `<do_id>` is the outer `ws/do` call ID and `<seq>` is the 1-based inner call sequence) and record per-call audit/intent entries without requiring the outer model tool call name to equal `fs.write`/`fs.edit`. Preserve Werk's existing active-call validation for direct Werk calls and adapt Werk's recorder to accept verified `<do_id>#<seq>` inner calls bound to an active outer `ws/do` call.
   - *Rejected:* Per-inner-call interactive approval prompts inside `ws/do` (destroys single-turn batch ergonomics while adding no boundary beyond `authority` + `FileWriteSession`).

3. **Read reach and `.git/` write protection (`(2553)=a`).**
   - Keep `fs.read`, `fs.grep`, `fs.list`, and `fs.glob` read reach at native-equivalent scope (credentials and daemon-state aliases remain blocked; Rig Studio keeps its pack-root fence).
   - Confine `fs.write` and `fs.edit` to worktree + granted `extra_paths` under `workdir-write` (preserving `read-only` denial and `full` authority semantics after protection checks) and add a shared `.git/` write/edit block in `internal/wsfs` (blocking writes to `.git` files/directories and symlink targets resolving inside `.git/`, matching dashboard HTTP route safety).
   - *Rejected:* Restricting all reads strictly to worktree + `extra_paths` grants (breaks native-equivalent inspection of sibling repos, references, and system headers).

4. **Phased native FS cutover rollout (`(2554)=a`).**
   - Land Phase 1 (native-parity `ws/fs.*` + `.git/` guard + `ws/do` `blobs`) and Phase 2 (cross-harness asymmetric exposure + `ws/do` inner write admission) first for live dogfooding across all harnesses without disabling native tools by default.
   - Add Phase 3 opt-in native FS cutover (default OFF) for Claude (`--disallowedTools` adding `Read,Write,Edit,Grep,Glob,MultiEdit`) and Pi (`--exclude-tools` / `-nbt`), enabling gradual verification before considering wider defaults.
   - Do not claim or implement full native FS removal for Codex (native `apply_patch` survives `features.shell_tool=false`) or AGY (permission-interception only; tool discovery removal is unavailable).
   - *Rejected:* Enabling Claude native FS cutover on by default in Phase 1 before `ws/fs.*` parity and inner writes are verified in daily use.

5. **Call-scoped raw text escape avoidance (`(2555)=a`).**
   - Guide callers to use standard ``String.raw`...` `` for short backslash-heavy strings, and add an optional call-scoped `blobs?: Record<string, string>` parameter to `ws/do` paired with `ws.blob(key: string): string` inside the Goja runtime.
   - `blobs` values are parsed once by JSON transport (eliminating JSON-inside-JS double escaping and backtick/`${...}` collisions), read-only inside JS, strictly scoped to that single `ws/do` invocation (never persisted to `ws.local`/`ws.global`, GC'd on return), and fail-fast on missing keys (`ws.blob("MISSING")` throws an explicit error rather than returning `undefined`).
   - *Rejected:* ``String.raw`...` `` guidance alone without `blobs` (cannot express raw Markdown/Go/JS text containing backticks or `${...}` without non-standard JS syntax).

6. **Compatibility tier: T0 transparent.**
   - Every new tool (`fs.glob`), optional parameter (`ws/do.blobs`, `format: "json"`, `before`/`after`/`mode`, `replace_all`, `expected_sha256`, `ignore_gitignore`, etc.), and additive config setting (opt-in native FS cutover, default OFF) preserves existing defaults and legacy string return formats (`ai-docs/manuals/release-compatibility.md:62-89`). Old clients and scripts continue working unchanged.

## Constraints

- **Required manuals (read before editing matching paths):**
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-tool/`, `agents-plugin-wsflow/`)
  - `ai-docs/manuals/ws-mcp.md` (`agents-plugin-tool/internal/mcp/`)
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`)
  - `ai-docs/manuals/performance.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/config-settings-ui.md` (when adding the Phase 3 opt-in config knob to `config_registry.go`, manifests, settings UI, and 11 i18n tables)
- **Read-only permission parity:** Read-only callers inside `ws/do` must continue enforcing `wsagent.ChildSafeWSTools` (`internal/mcp/permission_gate.go:45-57`; `server_dispatch.go:166-175`); `fs.read`, `fs.grep`, `fs.list`, and `fs.glob` may run for read-only callers only when explicitly admitted as read-safe, while `fs.write` and `fs.edit` must always be refused for `read-only` authority both at catalog/static validation and at runtime.
- **No atomic multi-file transaction claims:** `ws/do` executes inner calls synchronously up to its existing call cap (32 main calls, 8 cleanup calls) and per-reply/total output budgets (48 KiB value / 64 KiB total). Partial failure across multiple inner `fs.write`/`fs.edit` calls must report clear per-call results/errors without falsely claiming cross-file rollback.
- **Payload bounds for `blobs`:** Bound total `blobs` map size and per-blob size cleanly in `internal/wsdo` (reusing or aligning cleanly with the existing 256 KiB inner-argument / 1 MiB string guard ceilings in `internal/wsdo/types.go:39-46`) so huge blobs cannot bypass memory guards, while allowing a single large file write (up to the inner-argument limit) cleanly.
- **Performance discipline (`ai-docs/manuals/performance.md`):** Keep authorization and grant checks memory-first, keep audit/intent recording append-only without whole-file rewrites, keep interactive control paths I/O-free, and measure file operations per action for representative read/grep/glob/batch-write workloads.
- **TS SOT synchronization:** Every MCP tool schema change (`fs.read`, `fs.grep`, `fs.list`, `fs.glob`, `fs.edit`, `fs.write`, `do`) must update `agents-plugin-tool/internal/mcp/toolsot/` and regenerate `tools_generated.go` (and pass codegen drift tests).

## Prior Art

- `agents-plugin-tool/internal/wsfs/files.go` and `mutation_target.go`: canonical symlink resolution, `extra_paths` containment, pinned directory handle race protection, CRLF-preserving `fs.edit`, and diff generation.
- `agents-plugin-tool/internal/wsdashboard/fs_model_write_protection.go`, `fs_mkdir_route.go`, `fs_routes.go`: credential/daemon-state hard-link protection and existing `.git/` write guard pattern for HTTP file routes.
- `agents-plugin-tool/internal/mcp/server_fs.go`, `server_fs_write.go`, `server_exec_cutover.go`, `code_mode.go`, `code_mode_catalog.go`, `do_tool.go`: current `fs.*` read/write handlers, Tier 0/1/2 projection, and Goja `ws.*` bridge.
- `agents-plugin-tool/internal/werk/file_calls.go`: current active-call validation and intent/recovery recording for Werk file mutations.
- `agents-plugin-tool/internal/wsagent/claude.go`, `pirpc_process.go`, `pirpc.go`, `codex.go`, `agy.go`, `werk.go`, `mcp_session.go`: per-harness tool cutover flags and MCP session capability wiring.

## Phases

### Phase 1: Native-parity `ws/fs.*` upgrades (T0), `.git/` write guard, and `ws/do` call-scoped `blobs`

Deliver the foundational filesystem engine and raw-text API without yet changing cross-harness visibility or native cutover defaults.

1. **Shared `.git/` write protection in `internal/wsfs`:**
   - Reject writes/edits whose resolved target is `.git` or inside any `.git/` directory (including via symlinks or relative traversal), across both `workdir-write` and `full` authority modes, matching dashboard HTTP route protection.
   - Preserve existing credential and daemon-state protection.

2. **Native-parity `ws/fs.*` upgrades (all additive, T0):**
   - `fs.read`: preserve default string output for legacy callers. Add optional `format?: "text" | "json"` and `max_bytes?: int` (clamped safely for in-VM lossless chunks, e.g. up to 256 KiB per chunk, without the 512-byte line truncation or 4 KiB cap when `format: "json"` is requested). JSON result shape:
     ```ts
     type FSReadJSON = {
       path: string;
       content: string;        // lossless chunk (no 512B line cut)
       offset: number;         // 0-based skipped lines
       lines_returned: number;
       total_lines: number;
       truncated: boolean;
       next_offset?: number;
       sha256: string;         // full-file sha256 for optimistic fs.edit guards
     };
     ```
     Note: only the final `ws/do` model-facing reply applies the 48 KiB / 64 KiB formatter cap; inner JS receives lossless `FSReadJSON`.
   - `fs.glob` (new tool): recursive glob discovery (`**/*.go`, `agents-plugin-tool/**/*.ts`) respecting `.gitignore` by default (`respect_gitignore?: boolean`, default `true`), skipping `.git/`, deterministic sorted output with pagination (`limit?: int`, `offset?: int`, `format?: "text" | "json"`):
     ```ts
     type FSGlobJSON = {
       root: string;
       entries: Array<{ path: string; is_dir: boolean; is_symlink: boolean; size?: number }>;
       truncated: boolean;
       next_offset?: number;
     };
     ```
   - `fs.grep`: preserve default `path:line:text` string output. Add optional `mode?: "content" | "files" | "count"`, `before?: int`, `after?: int`, `case_insensitive?: boolean`, `literal?: boolean`, `respect_gitignore?: boolean` (default `true`), `offset?: int`, `limit?: int`, and `format?: "text" | "json"` returning structured matches with continuation metadata.
   - `fs.list`: preserve default text listing; add optional `format?: "text" | "json"` returning structured entries (`name`, `is_dir`, `is_symlink`, `size`).
   - `fs.edit`: preserve default exact-once match + unified diff string return. Add optional per-edit `replace_all?: boolean` (default `false`), optional file-level `expected_sha256?: string` (fails with conflict error if file changed since `fs.read`), and optional `format?: "text" | "json"` returning `{ path, changed, replacements, sha256, diff }`.
   - `fs.write`: preserve default string summary; add optional `expected_sha256?: string` (or `create_only?: boolean` when `""`? No: keep explicit `expected_sha256?: string` where present checks existing file hash before overwrite) and `format?: "text" | "json"` returning `{ path, created, bytes, sha256 }`.

3. **Call-scoped `ws/do` `blobs` and `ws.blob(key)` (T0):**
   - Extend `ws/do` input schema with optional `blobs?: Record<string, string>`:
     ```ts
     // MCP tool call arguments for ws/do:
     {
       code: string;
       blobs?: Record<string, string>;
       session_key?: string;
     }
     ```
   - Bind `ws.blob(key: string): string` inside the Goja runtime (and list `ws.blob(key)` in the `<tool-catalog>` header alongside `ws.local`/`ws.global`):
     - Reads strictly from the current `ws/do` call's `blobs` map (immutable/read-only, never persisted, discarded when the call exits).
     - Calling `ws.blob(key)` with a non-string key or a key absent from `blobs` throws an immediate JS error (`blob not found: <key>`), preventing silent `undefined` writes.
     - Enforce bounded `blobs` total/entry size limits in `internal/wsdo` (matching inner-argument / string guard ceilings) with clear validation errors before step 1.
   - Update `ws/do` prompt/catalog guidance to mention ``String.raw`...` `` for short backslash strings and `blobs` + `ws.blob("KEY")` for raw multi-line / backtick / `${...}` file or document payloads.

4. **Verification (Phase 1):**
   - Unit tests in `internal/wsfs` covering `.git/` write/edit rejection (direct, nested, symlink into `.git/`), `replace_all`, `expected_sha256` match/mismatch, CRLF preservation.
   - Unit tests in `internal/mcp` covering `fs.read` lossless JSON chunking + `sha256` + continuation, `fs.glob` recursive `.gitignore` traversal + paging, `fs.grep` `before`/`after`/`files`/`count`/`literal`/`case_insensitive`/JSON, legacy string output backward compatibility.
   - Unit tests in `internal/wsdo` and `internal/mcp` covering `blobs` + `ws.blob("KEY")` happy path, backticks/`${...}`/newlines lossless round-trip, missing-key throw, non-persistence across calls, and size-limit rejection.
   - TS SOT codegen check (`tools_generated.go` up to date) and `GOOS=windows go vet ./...`.

### Phase 2: Cross-harness asymmetric `fs.*` exposure and `ws/do` inner mutation admission

Depends on Phase 1 landing. Opens the upgraded `ws/fs.*` suite across all harnesses (Claude, Codex, AGY, Pi, Werk) with unified authorization and inner-call recording.

1. **Unified session mutation context across external harnesses:**
   - Ensure hosted MCP session bindings (`internal/wsagent/mcp_session.go` and daemon MCP wiring) supply the shared `FileWriteSession` / authority / dynamic `extra_paths` grant resolver and append-only audit recorder for external harnesses (Claude, Codex, AGY, Pi), not only Werk.
   - Enforce live authority and grant checks on every `fs.write` / `fs.edit` call (direct and inner `ws/do`), including immediate reflection of `agent.grant` / `agent.revoke`.

2. **`ws/do` inner mutation admission with synthetic ID `<do_id>#<seq>`:**
   - Refactor `callFSWrite` (`internal/mcp/server_fs_write.go`) and `internal/werk/file_calls.go` so inner `fs.write` / `fs.edit` invocations dispatched from `ws/do` carry an explicit authenticated inner-call context containing `outer_call_id` (`<do_id>`) and 1-based `seq`, producing synthetic mutation ID `<do_id>#<seq>`.
   - Werk's recorder validates that `<do_id>` matches the active outer `ws/do` model tool call and records per-inner-call intent/recovery entries under `<do_id>#<seq>` (while direct Werk `fs.write`/`fs.edit` calls retain their exact existing active-call validation).
   - Non-Werk harnesses record `<do_id>#<seq>` (or direct call ID for direct MCP calls) into the session's append-only mutation audit log without blocking on interactive approval prompts.

3. **Asymmetric surface projection (`(2551)=c`):**
   - Update `internal/mcp/code_mode.go`, `code_mode_catalog.go`, `server_inventory.go`, and `server_exec_cutover.go`:
     - **Write-capable sessions on all harnesses:** expose `fs.edit` and `fs.write` in **both** direct `tools/list` (Tier 0/direct) and `ws/do` (`ws.fs_edit`, `ws.fs_write`), and expose `fs.read`, `fs.grep`, `fs.list`, `fs.glob` in `ws/do` + `ws/doc` (Tier 2 discovery) without cluttering direct `tools/list`.
     - **Daemon-read / cutover sessions** (Werk, Codex daemon-read cutover, and Phase 3 opt-in cutover sessions): additionally expose `fs.read`, `fs.grep`, `fs.list`, `fs.glob` in direct `tools/list` as required by cutover.
     - **Read-only sessions:** never expose `fs.write` or `fs.edit` in `tools/list`, `ws/doc`, or `ws/do`; admit `fs.read`, `fs.grep`, `fs.list`, `fs.glob` inside `ws/do` through `ChildSafeWSTools` parity so discovery and runtime enforcement match identically.

4. **Verification (Phase 2):**
   - Integration tests in `internal/mcp`, `internal/werk`, and `internal/wsagent` proving:
     - Claude, Codex, AGY, Pi, and Werk sessions can execute `ws/do` scripts combining `ws.fs_glob` -> `ws.fs_read({ format: "json" })` -> `ws.fs_edit` / `ws.fs_write({ content: ws.blob("...") })`.
     - Werk inner `ws/do` `fs.write`/`fs.edit` succeeds with `<do_id>#1`, `<do_id>#2` intent/recovery records while forged/unmatched direct Werk calls still fail.
     - Direct `tools/list` projection matches the asymmetric contract per harness and authority (`read-only` vs `workdir-write` vs cutover).
     - Dynamic `agent.grant` (`extra_paths`) and `agent.revoke` take effect immediately for both direct and `ws/do` inner writes.
     - File-operation count & latency measurement recorded per `ai-docs/manuals/performance.md` for a representative multi-file `ws/do` read+edit batch.

### Phase 3: Opt-in Claude and Pi native FS cutover (default OFF)

Depends on Phase 2 landing. Adds an explicit opt-in configuration switch to disable native FS tools on Claude and Pi while switching their session projection to cutover mode.

1. **Opt-in configuration setting (T0, default OFF):**
   - Add a `T0` boolean setting (e.g., `agent.fs_cutover` or harness-scoped cutover flag following existing `exec_cutover` naming conventions in `config_registry.go`) defaulting to `false`.
   - Maintain config catalog, manifests (`agents-plugin-wsflow/*config-manifest.json`), settings UI, and all 11 `wsi18n` locale tables together per `ai-docs/manuals/config-settings-ui.md`.

2. **Harness adapter wiring (Claude and Pi only):**
   - **Claude (`internal/wsagent/claude.go`):** when opt-in FS cutover is enabled for the session, append `Read,Write,Edit,Grep,Glob,MultiEdit` to `--disallowedTools` (preserving Rig Studio or explicit exception contracts) and mark the MCP session as FS-cutover active so `fs.read`, `fs.grep`, `fs.list`, `fs.glob` are promoted to direct `tools/list` alongside `fs.edit`/`fs.write` and `ws/do`.
   - **Pi (`internal/wsagent/pirpc_process.go`, `pirpc.go`):** when opt-in FS cutover is enabled, exclude Pi's built-in FS tools via `--exclude-tools` / `-nbt` and mark the MCP session as FS-cutover active.
   - **Codex / AGY:** leave unaffected by the opt-in cutover flag (document explicitly in config help text that full native FS cutover applies to Claude and Pi; Werk already uses daemon-only FS).

3. **Verification (Phase 3):**
   - Adapter command-line / flag tests in `internal/wsagent` for Claude (`--disallowedTools` with flag OFF vs ON) and Pi (`--exclude-tools` with flag OFF vs ON).
   - MCP projection tests verifying `fs.read`/`fs.grep`/`fs.list`/`fs.glob` appear in direct `tools/list` when cutover is ON and stay `ws/do` + `ws/doc` only when OFF.
   - Config registry, manifest, and `wsi18n` 11-locale consistency tests (`go test ./internal/wsi18n/... ./internal/mcp/... ./internal/wsagent/... ./internal/wsdashboard/...`) plus `GOOS=windows go vet ./...`.
