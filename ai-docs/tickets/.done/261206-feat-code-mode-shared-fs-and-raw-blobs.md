---
title: "코드 모드(ws/do) 공통 파일 도구 고도화·전 하네스 비대칭 개방·호출 스코프 raw blobs 및 opt-in 네이티브 FS 컷오버"
related:
  261203-feat-mcp-ws-do-dsl-and-code-mode: "prerequisite; introduced ws/do Goja code mode, Tier 0/1/2 catalog projection, and ws/doc"
  261204-bug-code-mode-child-double-surface-and-readonly-catalog: "prior art; fixed child double surfaces and read-only ChildSafeWSTools discovery/runtime parity"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 1a9f2de5c460a1f0
sage-review-completeness-reviewed: 1a9f2de5c460a1f0
completed: 2026-12-06
---

# Code Mode Shared Filesystem Parity, Asymmetric Cross-Harness Exposure, Call-Scoped Raw Blobs, and Opt-In Native FS Cutover

## Background

Today `ws/do` has no blanket ban on filesystem tools, but external harnesses cannot use `ws/fs.*` uniformly:

- **Claude and AGY** do not receive daemon `fs.*` tools at all. **Codex** receives only daemon read tools (`fs.read`, `fs.grep`, `fs.list`) because exec cutover removes its shell. **Pi-RPC** (`BackendPiRPC = "pi-rpc"`) also gets direct daemon read tools: its lifecycle sets `ExecReadTools: true` (`agents-plugin-tool/internal/wsagent/pirpc.go`), and it launches with `-nbt` (no built-in tools) at read-only and `--exclude-tools bash` under exec cutover (`pirpc_process.go`). **Werk** exposes both daemon read and write tools, yet calling `ws.fs_write` / `ws.fs_edit` inside `ws/do` fails because `callFSWrite` requires an active call ID and Werk’s recorder requires the active model call ID, tool name, and arguments to match the mutation (`agents-plugin-tool/internal/mcp/server_fs_write.go#L76-L95`; `agents-plugin-tool/internal/werk/file_calls.go`, `recordMutation`).
- Existing `ws/fs.*` tools lag behind native harness file tools: `fs.read` caps output at 4 KiB and truncates lines at 512 bytes before JS sees the content (`internal/mcp/server_fs.go:27-61`); there is no recursive `.gitignore`-aware `fs.glob`; `fs.grep` lacks context lines, `files`/`count` modes, and structured JSON output; `fs.edit` lacks optional `replace_all` and content-hash guardrails; and generic `internal/wsfs` mutations lack `.git/` write protection (unlike dashboard HTTP routes).
- Passing large or backtick/template-heavy file contents inside a JS `code` string in `ws/do` suffers from JSON-inside-JS double escaping and template-literal collisions (` `` ` `` and `${...}`).

This feature upgrades `ws/fs.*` to native-parity (T0), adds call-scoped `blobs` / `ws.blob(key)` to `ws/do`, opens `ws/fs.*` asymmetrically across all harnesses with authenticated inner-call write admission, and adds an opt-in (default OFF) native FS cutover path for Claude and Pi.

## Decisions

1. **Asymmetric cross-harness exposure (`(2551)=c`).**
   - Expose `fs.edit` and `fs.write` on **both** direct MCP `tools/list` and inside `ws/do` (for write-capable sessions) so complex single-file multi-hunk edits avoid JS glue while batch edits work in one `ws/do` turn.
   - Keep `fs.read`, `fs.grep`, `fs.list`, and `fs.glob` centered on `ws/do` + `ws/doc` (Tier 2 catalog/discovery) by default so multi-file fan-out, filtering, and aggregation happen inside Goja without bloating the LLM context window or duplicating native read schemas.
   - Promote `fs.read`, `fs.grep`, `fs.list`, and `fs.glob` to direct `tools/list` **only** when a harness session runs with daemon-only / native-FS-cutover active (Werk today; Codex and Pi-RPC exec-cutover sessions today, through their `ExecReadTools` lifecycle; Pi-RPC read-only sessions, added whether or not exec cutover is on, because `-nbt` removes their native read tools; and opt-in Claude/Pi cutover in Phase 3).
   - *Rejected:* (a) `ws/do` + `ws/doc`-only for all 5+ tools (forces JS boilerplate for complex single-file replacements); (b) unconditional direct `tools/list` + `ws/do` for all 5+ tools on every harness (unnecessary read/search schema duplication alongside native tools).

2. **Cross-harness write execution and `ws/do` inner mutation admission (`(2552)=a`).**
   - Execute `fs.write` and `fs.edit` immediately across all write-capable harnesses using the shared `authority` + `FileWriteSession` boundary (`workdir-write` containment to worktree + dynamically granted `extra_paths`, symlink canonicalization, pinned directory handles, credential/daemon-state protection, and `.git/` write guard).
   - For `ws/do` inner `fs.write`/`fs.edit` calls, mint a deterministic synthetic inner mutation identity `<do_id>#<seq>` (where `<do_id>` is the outer `ws/do` call ID and `<seq>` is the 1-based inner call sequence) and record per-call audit/intent entries without requiring the outer model tool call name to equal `fs.write`/`fs.edit`. Preserve Werk's existing active-call validation for direct Werk calls and adapt Werk's recorder to accept verified `<do_id>#<seq>` inner calls bound to an active outer `ws/do` call.
   - **Operator approval gate (`(2552)=b`, reopened and re-settled):** when the session's `FileWriteSession.Approve` is set (Werk `workdir-write` leads today), inner writes take one operator approval per outer `ws/do` call. The first inner `fs.write` / `fs.edit` prompts once, showing the outer `ws/do` script and that call's preview, and the approval covers the remaining inner writes of that same `ws/do` call. A refusal fails that inner call and every later inner write in the call. Direct `fs.write` / `fs.edit` keep their existing per-call approval. Sessions without `FileWriteSession.Approve` (Claude, Codex, AGY, Pi) keep immediate execution. Claude needs no prompt because `--allowedTools mcp__ws` already auto-allows `exec.shell`, so an un-prompted daemon write grants no new reach.
   - *Rejected:* Per-inner-call interactive approval prompts inside `ws/do` (destroys single-turn batch ergonomics); (2552a) inner calls skipping the approval gate (lets the model bypass Werk's `workdir-write` operator approval just by wrapping `fs.write` in `ws/do`); (2552c) refusing inner writes in approval-gated sessions (removes batch writes from Werk `workdir-write` leads).

3. **Read reach and `.git/` write protection (`(2553)=a`).**
   - Keep `fs.read`, `fs.grep`, `fs.list`, and `fs.glob` read reach at native-equivalent scope (provider credentials and their aliases are currently blocked on reads; daemon-state protection currently applies to writes; Rig Studio keeps its pack-root fence: `agents-plugin-tool/internal/mcp/server_fs.go#L21-L26`, `agents-plugin-tool/internal/wsdashboard/fs_model_write_protection.go#L20-L22`).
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
   - Every new tool (`fs.glob`), optional parameter (`ws/do.blobs`, `format: "json"`, `before`/`after`/`mode`, `replace_all`, `expected_sha256`, `respect_gitignore`, etc.), and additive config setting (opt-in native FS cutover, default OFF) preserves existing defaults and legacy string return formats (`ai-docs/manuals/release-compatibility.md:62-89`). Old clients and scripts continue working unchanged.

7. **`respect_gitignore` defaults per tool (`(2556)`).**
   - `fs.grep` adds `respect_gitignore?: boolean` defaulting to `false`, keeping today's walk (skips `.git/`, symlinked directories, and binaries, but not `.gitignore`d paths: `fsGrep` / `fsWalk` in `agents-plugin-tool/internal/mcp/server_fs.go`). The new `fs.glob` defaults `respect_gitignore` to `true`, since it has no legacy callers.
   - Follows from Decision 6: a `true` default would change existing `fs.grep` output for unchanged callers.
   - *Rejected:* `respect_gitignore` defaulting to `true` on `fs.grep` (changes legacy results and breaks the T0 claim).

8. **Read-path protection scope stays as is (`(2557)`).**
   - Phases 1-3 do not add new read denials. `fs.read`, `fs.grep`, `fs.list`, and `fs.glob` keep today's read guard: provider-credential protection on reads, Rig Studio pack-root fence. Daemon-state protection (`modelFileWriteProtection`) stays write-only, and Phase 1 adds the `.git/` guard to writes only.
   - Decision 3 keeps read reach at native-equivalent scope, and harness-native read tools can already read the daemon state directory, so a new daemon-state read denial would remove no capability and would change behavior outside the T0 claim.
   - *Rejected:* Adding daemon-state read denial to `fs.*` reads in this ticket (a behavior change Decision 3 did not ask for; it can be a separate ticket if wanted).

9. **Phase 3 setting name: `fs.native_tool_removal` (`(2558)`).**
   - Phase 3's opt-in switch is `fs.native_tool_removal` (a `wsconfig` item constant beside `ItemExecNativeToolRemoval`). It is stored per harness bucket under the bucket set `scope.go` registers for its siblings (`<claude|codex|pi|pi-rpc|agy|werk|all>`), defaults to off, and is read at process start like `exec.native_tool_removal`. Lookup is `"fs.native_tool_removal." + rec.Backend`, then `all`, as in `exec_cutover.go`. Only the Claude backend (`claude`) and the live Pi backend (`pi-rpc`, `BackendPiRPC`) honor it, along with `all` as it applies to them. Every other bucket is stored but has no effect.
   - Mirrors the existing exec-cutover rollout switch `exec.native_tool_removal` (`agents-plugin-tool/internal/wsconfig/scope.go`, `ItemExecNativeToolRemoval`), so both native-tool removals share one naming scheme and one per-harness bucket shape.
   - *Rejected:* `agent.fs_cutover` (no sibling in the registry; breaks the existing `<surface>.native_tool_removal` pattern).

10. **Surface when `mcp.code_mode` is off (`(2560)`).**
    - `mcp.code_mode` can be turned off per harness bucket (`agents-plugin-tool/internal/wsconfig/scope.go`, `ItemMCPCodeMode`), and then no `ws/do` / `ws/doc` exists. In that case write-capable sessions still list `fs.edit` / `fs.write` directly, since Decision 1's direct write exposure does not depend on code mode. Non-cutover sessions get no daemon `fs.read` / `fs.grep` / `fs.list` / `fs.glob`: native tools serve reads, which matches today's surface. Daemon-read and cutover sessions keep their direct read tools.
    - Direct read tools on a code-mode-off session over no daemon reads: the direct list would duplicate native read schemas, the cost Decision 1 rejected in alternative (b).
    - *Rejected:* Promoting read tools to direct `tools/list` whenever code mode is off.

11. **Phase 3 covers leads and workers, gated on the replacement (`(2561)`).**
    - Phase 3 FS removal applies to hosted leads and spawned workers alike, mirroring the exec cutover. A worker loses native FS tools only when its ws tool allowlist contains the replacement: `fs.read`, `fs.grep`, `fs.list`, `fs.glob`, plus `fs.edit` / `fs.write` when write-capable. That is a `cutoverReplacement`-style check (`agents-plugin-tool/internal/wsagent/exec_cutover.go`). Otherwise the worker keeps native FS tools and no FS-cutover projection. The worker init expected-surface check is updated so that removed native FS tools do not trigger a capability-mismatch refusal.
    - Leads and workers both, over leads only: it follows the existing exec-cutover precedent and keeps one decision path for every Claude/Pi process start.
    - *Rejected:* Leads only (forks the cutover decision path from the exec-cutover precedent); unconditional worker removal (leaves workers whose allowlist lacks `fs.*` with no file tools).

12. **Inner-call ID alignment and Werk recovery (`(2562)`).**
    - In `<do_id>#<seq>`, `<seq>` is the same inner step number as `wsdo.CallRequest.Step`, which already forms the inner audit ID `do-<n>-<step>` (`invokeDoTool` in `agents-plugin-tool/internal/mcp/do_tool.go`). The audit row and the mutation ID therefore name the same inner call. They differ only in prefix: Werk's active-call validation needs the outer model call ID, while `do-<n>-<step>` uses the server-local `ws/do` counter. The audit row records both.
    - On Werk recovery (`file_intent` replay into `fileIntents`, `agents-plugin-tool/internal/werk/store.go`), intents keyed `<do_id>#<seq>` are grouped under the outer `<do_id>` function call. The synthesized result of an interrupted outer `ws/do` lists each inner intent (seq, path, recorded-vs-unconfirmed), the same way a direct interrupted file call reports its single intent.
    - Reusing the step counter, over a separate counter for mutations only: it keeps one numbering per `ws/do` call.
    - *Rejected:* Counting only `fs.write` / `fs.edit` calls for `<seq>` (a second counter that diverges from the audit step).

13. **Intra-line continuation for `fs.read` JSON (`(2563)`).**
    - `fs.read` with `format: "json"` adds input `byte_offset?: int`, a byte position within the line at `offset` that defaults to 0. Output gains `next_byte_offset?: number`. When one line exceeds `max_bytes`, the chunk ends inside that line on a UTF-8 rune boundary. `next_offset` then names that same line, and `next_byte_offset` gives the resume byte. A chunk that ends on a line boundary omits `next_byte_offset`.
    - Line offset plus intra-line byte cursor, over a pure byte cursor: it keeps `offset` line-oriented, matching the legacy text `offset`, while still making oversized lines lossless.
    - *Rejected:* Replacing line offsets with a whole-file byte cursor (breaks offset parity with legacy `fs.read`); returning an over-cap line whole (breaks the `max_bytes` bound).

14. **Phase 3 removal is version-gated after a live probe (`(2564)`).**
    - Phase 3 live-probes the installed Claude and Pi. The probe confirms that `--disallowedTools Read,Write,Edit,Grep,Glob,MultiEdit` and Pi's `--exclude-tools` / `-nbt` actually remove the FS tools from the model's tool list. The verified harness version is recorded the way `ExecCutoverSupport.Since` records it for the exec cutover (`agents-plugin-tool/internal/wsagent/exec_cutover.go`). A process whose last reported harness version is unknown, from a different binary, or older keeps native FS tools and gets no FS-cutover projection.
    - Version-gating over trusting the flags: the existing flag wiring (`claude.go` `--disallowedTools`, `pirpc_process.go` `-nbt` / `--exclude-tools bash`) was inspected but not live-probed for FS tool names during ticket preparation.
    - *Rejected:* Enabling the removal on any harness version without a recorded probe.

15. **External-harness write authority: workers keep c57dfef92, hosted leads resolve per call (`(2559)`, amended).**
    - **External workers** (Claude, Codex, AGY, Pi children) keep the immutable launch-level authority from `EnvPermissionLevel`. Only `extra_paths` / reach grants are live, through the existing `FileWriteSession.Grants` resolver (`mcpFileWrites` in `agents-plugin-tool/internal/wsagent/mcp_session.go`). Permission-level elevations stay pending until the child's next idle restart.
    - **Hosted external leads** (Claude, Codex, AGY, Pi) resolve write authority on each call from the lead's current permission selection. They use the same memory-first resolver as `bindDurableMCP`'s lead branch (`cachedPermissionSelection` + `resolveLeadPermission`). Lowering a lead to `read-only` refuses its next `fs.write` / `fs.edit` immediately. Today `EnvPermissionLevel` is set only for spawned workers (`runner_process.go`), so leads have no launch-level value to inherit.
    - **Both:** the authority reaches `admitFileWrite` / `AuthorityForCall` as per-call authority only, never as `CurrentAuthority`. Direct `tools/list` projection (`fsReadToolsForRole`) therefore stays keyed on the explicit exec-cutover / FS-cutover flags. `fileWriteToolsForRole` (`agents-plugin-tool/internal/mcp/server_fs_write.go`) gates write listing on a valid write-capable per-call authority instead of `binding.Record != nil`. Its backend `FileWriteTools` lifecycle gate (true only for Werk today) is extended to every write-capable harness. External bindings set `Root` / `Cwd` (the session's worktree root and working directory) so `workdir-write` containment and the absolute-`Root` gate work. `Approve`, `HoldAuthority`, and `Record` stay empty for external sessions. A hosted lead's per-call resolver takes the permission-slot admission read lock for the duration of the write, as Werk leads do, so a lowering cannot be acknowledged while an admitted write is in flight; this does not use the `HoldAuthority` field. Their direct and inner-call audit uses the existing MCP audit sink in `invokeDoTool`, not `binding.Record`.
    - Follows c57dfef92 (2026-12-06), whose immutable-level rule is scoped to external *workers*. That commit keeps the external authority/recorder fields empty because a full binding "would alter handshake discovery, no-cutover file reads, unresolved legacy permissions, and pending mid-turn elevations", and it requires external workers to keep enforcing immutable `EnvPermissionLevel`. It also follows 261115-feat-ws-permission-profile Decision 3 (via 261205 D3): elevations stay pending until the next idle restart. Setting `CurrentAuthority` would make `fsReadToolsForRole` (`agents-plugin-tool/internal/mcp/server_exec_cutover.go`) ignore `execCutover`, contradicting Decision 1's projection. Werk leads already resolve their authority per call this way.
    - *Rejected:* A live `CurrentAuthority` binding for external sessions (rewrites projection and conflicts with c57dfef92 for workers and with the pending-elevation contract); a blank authority for hosted external leads (no `fs.write` for the main Claude-lead case, against Decision 1); a launch-time snapshot of a lead's level (a lead lowered to `read-only` would keep writing until restart, against the read-only Constraint and 261115-feat-ws-permission-profile Decisions 3/8).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin-wsflow/config-manifest.json, agents-plugin-wsflow/agy-config-manifest.json, agents-plugin-wsflow/dashboard-config-manifest.json, agents-plugin-tool/internal/wsdashboard/config_routes.go, agents-plugin-tool/internal/wsdashboard/config_proposals.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*) — applies to Phase 3's `fs.native_tool_removal` setting: config catalog, manifests, settings UI, and all 11 `wsi18n` locale tables change together.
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

## Prior Decisions

- f00944c48 (2026-12-05, commit): "Read capability reach from the in-memory binding on each exec and file write, using existing Reach launch helpers rather than duplicating policy." — bearing: constrains
- 58624d023 (2026-12-02, commit): "Rig Studio fs.* schemas do not declare session_key; callFS/callFSWrite fall back to hostedSessionKey when isRigStudioConnection() is true" — bearing: constrains
- ba056dd37 (2026-12-05, commit): "Honor the assigned zero-file-I/O package boundary: StateBridge owns storage and authority; this leaf neither imports storage/MCP/session packages nor wires the server." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/mcp/, internal/wsfs/, internal/wsdo/, internal/wsagent/, internal/werk/; agents-plugin-wsflow/*config-manifest.json |
| scope.surface | public-interface | New fs.glob MCP tool, ws/do blobs argument and ws.blob helper, filesystem response schemas and cutover setting |
| scope.new_public_symbol | yes | fs.glob and ws.blob(key) |
| scope.new_type_contract | yes | FSReadJSON, FSGlobJSON, optional hash guards and structured mutation replies in Phase 1 |
| scope.test_surface | existing | agents-plugin-tool/internal/mcp/server_fs_test.go, internal/wsfs/mutations_test.go, internal/wsdo/run_test.go; extend package suites in Phases 1–3 |
| complexity.reuse_points | confirmed | Read wsfs.Files.Edit/Write, pinMutationTarget, callFSWrite/admitFileWrite, mcpFileWrites/bindDurableMCP, and Werk recordMutation |
| complexity.side_effect_risk | high | Enables authenticated cross-harness batch filesystem mutations and changes optional native tool removal |
| risk.correctness | high | Must preserve legacy output while adding lossless chunking, paging, hashing, grants and per-inner-call identities |
| risk.fit | high | MCP projection, Goja helpers, filesystem engine and five harness authority/recorder boundaries must agree |
| risk.test | high | Requires cross-harness authority/discovery matrix, symlink races, legacy output and native cutover flag coverage |
| risk.security_or_contract | high | Expands write admission and read exposure while enforcing worktree/grant containment, credential and .git protection |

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
       byte_offset: number;    // byte position the chunk starts at within line `offset` (0 unless resuming)
       lines_returned: number;
       total_lines: number;
       truncated: boolean;
       next_offset?: number;
       next_byte_offset?: number; // present only when the chunk ended inside line `next_offset` (Decision 13)
       sha256: string;         // full-file sha256 for optimistic fs.edit guards
     };
     ```
     Input adds `byte_offset?: int` (JSON format only, default 0). An oversized line is split on a UTF-8 rune boundary and resumed with `{ offset: next_offset, byte_offset: next_byte_offset }`.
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
     On a Rig Studio connection, `fs.glob` applies the same pack-root confinement (`fsResolveRigStudioPath`) and the same `hostedSessionKey` fallback (58624d023) as the existing `fs.read` / `fs.grep` / `fs.list`, and the provider-credential read guard applies as in `fs.grep`.
   - `fs.grep`: preserve default `path:line:text` string output. Add optional `mode?: "content" | "files" | "count"`, `before?: int`, `after?: int`, `case_insensitive?: boolean`, `literal?: boolean`, `respect_gitignore?: boolean` (default `false`, Decision 7), `offset?: int`, `limit?: int`, and `format?: "text" | "json"` returning structured matches with continuation metadata.
   - `fs.list`: preserve default text listing; add optional `format?: "text" | "json"` returning structured entries (`name`, `is_dir`, `is_symlink`, `size`).
   - `fs.edit`: preserve default exact-once match + unified diff string return. Add optional per-edit `replace_all?: boolean` (default `false`), optional file-level `expected_sha256?: string` (fails with conflict error if file changed since `fs.read`), and optional `format?: "text" | "json"` returning `{ path, changed, replacements, sha256, diff }`.
   - `fs.write`: preserve default string summary; add optional `expected_sha256?: string` (when present, the existing file's full-content sha256 must match before overwrite; a missing target or a mismatch fails with a conflict error and writes nothing) and `format?: "text" | "json"` returning `{ path, created, bytes, sha256 }`.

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
   - Unit tests in `internal/mcp` covering `fs.read` lossless JSON chunking + `sha256` + continuation (including a single line larger than `max_bytes` resumed via `next_byte_offset` with a multi-byte rune at the split), `fs.glob` recursive `.gitignore` traversal + paging + Rig Studio pack-root confinement, `fs.grep` default `respect_gitignore: false` returning the same matches as today, `fs.grep` `before`/`after`/`files`/`count`/`literal`/`case_insensitive`/JSON, legacy string output backward compatibility.
   - Unit tests in `internal/wsdo` and `internal/mcp` covering `blobs` + `ws.blob("KEY")` happy path, backticks/`${...}`/newlines lossless round-trip, missing-key throw, non-persistence across calls, and size-limit rejection.
   - TS SOT codegen check (`tools_generated.go` up to date) and `GOOS=windows go vet ./...`.

### Result (7df0b11b5) - 2026-12-06

Landed in `0ac3a1b9b..7df0b11b5` (four commits):

- `1bb5f66c2`, `internal/wsfs`: a shared `.git` write guard rejects writes when a lexical or canonical (symlink-resolved) path component equals `.git`. The comparison is case-insensitive and applies under both `workdir-write` and `full`. Also adds per-edit `replace_all`, `expected_sha256` for `fs.edit` / `fs.write` (a conflict refuses the call and writes nothing; `fs.write` treats a missing target as a conflict), and `format:"json"` results for both tools. Covered by the new `wsfs/parity_test.go` and the updated `mcp/server_fs_write_test.go`.
- `fdd9d2118`, `internal/mcp/server_fs.go`: `fs.read` JSON (`FSReadJSON`) returns lossless UTF-8 chunks with CRLF preserved. `max_bytes` defaults to 65536 and is clamped to [1, 262144]. A streaming single pass computes the full-file `sha256` and `total_lines`. An oversized line splits on a rune boundary and resumes with the absolute in-line `next_byte_offset`. `byte_offset` / `max_bytes` are refused in text mode. Invalid UTF-8, a file past the 64 MiB scan cap, or a `max_bytes` too small for the next rune is refused. `fs.list` JSON returns sorted entries with `is_dir`, `is_symlink`, and Lstat `size`. Tests: `server_fs_json_test.go`.
- `3474b144d`: an in-process gitignore matcher (`fs_gitignore.go`, no git subprocess, nested `.gitignore` plus `.git/info/exclude`; `core.excludesFile` is not read). New `fs.glob`: sorted and paged (default limit 200, max 2000), uses Rig Studio pack-root confinement and the credential guard. Upgraded `fs.grep`: `mode`, `before` / `after`, `case_insensitive`, `literal`, `respect_gitignore` (default false), and `offset` / `limit` (default 100, max 1000); JSON match lines are cut at 4096 bytes. Legacy text output is unchanged. `fs.glob` is registered in every offered list: MCP read lists, dispatch, `RigStudioToolset` plus the `fs_glob` alias, `AgentWSTools`, Codex per-tool approvals, and the Werk `parallelMCP` set. Required sets (`CodexReadWSTools` / `cutoverReplacement`, `ChildSafeWSTools`, the wscompact fallback) are unchanged (Phase 2 owns the projection).
- `7df0b11b5`, `internal/wsdo` and `do_tool.go`: optional `blobs` on `ws/do` and a read-only `ws.blob(key)`. Bounds are checked before step 1: ≤262144 bytes per blob, ≤1 MiB total, ≤64 entries, key ≤256 bytes. A literal missing key is a static diagnostic. A dynamic missing key or non-string key throws a catchable JS error. The getter makes no trace entry and costs no call budget. Catalog guidance covers ``String.raw`...` `` and `blobs`. The `do` description was shortened to stay within its 900-byte cap. Tests: `wsdo/blob_test.go`, `mcp/do_blob_test.go`.

Decisions:
- `fs.*` toolsot keeps the `): string` return type so `ws/do` never auto-injects `format:"json"` (T0). JSON is explicit opt-in, and `invokeDoTool` parses it when `format:"json"` is passed.
- Test pins were updated intentionally: catalog count 166→167; per-FS schema byte budgets read 1800 / grep 2400 / glob 1600 (others stay at 1450); `tools_golden.json` regenerated.

Verification:
- `bash scripts/ci-test-shard.sh lite all` plus targeted reruns: every package passes except three tests that also fail without this branch's changes, so they are pre-existing:
  - `internal/mcp`: `TestConfigRegisteredAgentProfile*` (builtin `agent.profile.lead-werk` sets `permission_mode` "full-access").
  - `internal/wsagent`: `TestCommonCodeHasNoHarnessNameBranch` flags `internal/wsdashboard/plan_usage_insights.go`. The branch never touches that file; it was last changed by base commit `f71c413b0`.
  - `internal/wsagent`: `TestPermissionAttachAdmissionAdvisories` times out at `permission_recovery_test.go:44`. It still fails with every branch-modified wsagent/werk/wsfs file restored to `0ac3a1b9b`.
- `env -u WS_MCP_NAMESPACE GOOS=windows go vet ./...`: exit 0, no output.
- `go generate ./internal/mcp`: no diff (generated tools up to date).

### Phase 2: Cross-harness asymmetric `fs.*` exposure and `ws/do` inner mutation admission

Depends on Phase 1 landing. Opens the upgraded `ws/fs.*` suite across all harnesses (Claude, Codex, AGY, Pi, Werk) with unified authorization and inner-call recording.

1. **Unified session mutation context across external harnesses:**
   - Admit external harnesses (Claude, Codex, AGY, Pi) through the shared `FileWriteSession` boundary under Decision 15. External workers use launch-level `EnvPermissionLevel` authority. Hosted external leads use a per-call authority resolved from the lead's current permission selection (the `bindDurableMCP` lead-branch resolver, memory-first). Both use the existing live `extra_paths` / reach `Grants` resolver and keep `CurrentAuthority` / `HoldAuthority` / `Approve` / `Record` empty. Attach the binding on the hosted external lead start/rejoin path too, not only on worker start/rejoin.
   - Change `fileWriteToolsForRole` to gate on a valid write-capable per-call authority instead of `binding.Record != nil`. Extend its `lifecycleOf(backend).FileWriteTools` gate beyond Werk to every write-capable harness, and set `Root` / `Cwd` on external bindings (today left empty by c57dfef92) so the absolute-`Root` check and `callFSWrite` containment hold. A hosted lead's per-call resolver holds the permission-slot admission read lock across the admitted write (Werk's ordering, `mcp_session.go`), so a lowering waits for the in-flight write. Record external direct and inner mutations through the existing append-only MCP audit sink (`invokeDoTool` / direct-call audit), not a new binding recorder.
   - Check authority and grants on every `fs.write` / `fs.edit` call (direct and inner `ws/do`). `agent.grant` / `agent.revoke` of `extra_paths` / reach take effect on the next call. A worker's permission-level elevations stay pending until its next idle restart. A hosted lead's level change applies on its next call (Decision 15).
   - **Approval-gated sessions (Decision 2, `(2552)=b`):** when `FileWriteSession.Approve` is set (Werk `workdir-write` leads), the first inner `fs.write` / `fs.edit` of an outer `ws/do` call requests one operator approval, showing the outer `ws/do` script and that inner call's preview. The approval is held for the remaining inner writes of that `ws/do` call and dropped when the call returns. A refusal fails that inner call and every later inner write in the call. Werk's `recordMutation` accepts a `workdir-write` inner intent as approved when the outer `ws/do` call holds that approval. Direct `fs.write` / `fs.edit` keep their existing per-call approval.

2. **`ws/do` inner mutation admission with synthetic ID `<do_id>#<seq>`:**
   - Refactor `callFSWrite` (`internal/mcp/server_fs_write.go`) and `internal/werk/file_calls.go` so inner `fs.write` / `fs.edit` invocations dispatched from `ws/do` carry an explicit authenticated inner-call context containing `outer_call_id` (`<do_id>`) and 1-based `seq` (`wsdo.CallRequest.Step`, Decision 12), producing synthetic mutation ID `<do_id>#<seq>`. The inner audit row (`do-<n>-<step>`) records the mutation ID alongside.
   - Werk's recorder validates that `<do_id>` matches the active outer `ws/do` model tool call and records per-inner-call intent/recovery entries under `<do_id>#<seq>` (while direct Werk `fs.write`/`fs.edit` calls retain their exact existing active-call validation). Werk recovery groups `<do_id>#<seq>` intents under the interrupted outer `ws/do` function call and reports each one in its synthesized result (Decision 12).
   - Non-Werk harnesses record `<do_id>#<seq>` (or direct call ID for direct MCP calls) into the existing append-only MCP audit sink without interactive approval prompts (their `FileWriteSession.Approve` is empty under Decision 15).

3. **Asymmetric surface projection (`(2551)=c`):**
   - Update `internal/mcp/code_mode.go`, `code_mode_catalog.go`, `server_inventory.go`, and `server_exec_cutover.go`:
     - **Write-capable sessions on all harnesses:** expose `fs.edit` and `fs.write` in **both** direct `tools/list` (Tier 0/direct) and `ws/do` (`ws.fs_edit`, `ws.fs_write`), and expose `fs.read`, `fs.grep`, `fs.list`, `fs.glob` in `ws/do` + `ws/doc` (Tier 2 discovery) without cluttering direct `tools/list`.
     - **Daemon-read / cutover sessions** (Werk; Codex and Pi-RPC exec-cutover `ExecReadTools` sessions; Pi-RPC read-only `-nbt` sessions; and Phase 3 opt-in cutover sessions): additionally expose `fs.read`, `fs.grep`, `fs.list`, `fs.glob` in direct `tools/list` as required by cutover. Today's direct `fs.read` / `fs.grep` / `fs.list` on Pi-RPC and Codex cutover sessions must not be demoted (Decision 6). Pi-RPC read-only membership is keyed on `PermissionReadOnly` as well as the cutover flag, so it holds with `exec.native_tool_removal.pi-rpc` off. Today `fsReadToolsForRole` lists reads only when `execCutover != ""`, so this case is additive.
     - **`mcp.code_mode` off:** direct `fs.edit` / `fs.write` stay for write-capable sessions. Non-cutover sessions get no daemon read tools; daemon-read / cutover sessions keep direct reads (Decision 10).
     - **Read-only sessions:** never expose `fs.write` or `fs.edit` in `tools/list`, `ws/doc`, or `ws/do`; admit `fs.read`, `fs.grep`, `fs.list`, `fs.glob` inside `ws/do` through `ChildSafeWSTools` parity so discovery and runtime enforcement match identically.

4. **Verification (Phase 2):**
   - Integration tests in `internal/mcp`, `internal/werk`, and `internal/wsagent` proving:
     - Claude, Codex, AGY, Pi, and Werk sessions can execute `ws/do` scripts combining `ws.fs_glob` -> `ws.fs_read({ format: "json" })` -> `ws.fs_edit` / `ws.fs_write({ content: ws.blob("...") })`.
     - Werk inner `ws/do` `fs.write`/`fs.edit` succeeds with `<do_id>#1`, `<do_id>#2` intent/recovery records while forged/unmatched direct Werk calls still fail; an outer `ws/do` interrupted after its first inner write recovers with both inner intents listed in its synthesized result.
     - Direct `tools/list` projection matches the asymmetric contract per harness and authority (`read-only` vs `workdir-write` vs cutover), including Pi-RPC exec-cutover sessions keeping direct `fs.read` / `fs.grep` / `fs.list` (now with `fs.glob`), Pi-RPC read-only sessions listing them with `exec.native_tool_removal.pi-rpc` both on and off, and code-mode-off sessions per Decision 10.
     - Dynamic `agent.grant` (`extra_paths`) and `agent.revoke` take effect immediately for both direct and `ws/do` inner writes, while an external worker's permission-level elevation does not change its write authority before the next idle restart. A hosted Claude lead lowered from `workdir-write` to `read-only` mid-session has its next direct and inner `fs.write` refused, and its direct `tools/list` read projection is unchanged by the level change (still keyed on cutover flags). A hosted external lead without a recorder lists `fs.edit` / `fs.write` at `workdir-write` (non-Werk backend, absolute `Root` set). A lowering issued while a lead's write is admitted is acknowledged only after that write completes.
     - Werk `workdir-write` lead with an approver: a `ws/do` with three inner writes prompts exactly once (the prompt carries the script and the first call's preview), and all three succeed on approval. On refusal the first and all later inner writes fail and nothing is written. A direct `fs.write` in the same session still prompts per call. A Claude session runs the same script with no prompt.
     - File-operation count & latency measurement recorded per `ai-docs/manuals/performance.md` for a representative multi-file `ws/do` read+edit batch.

### Result (1d61706c9) - 2026-12-06

Landed in `d18b8c371..1d61706c9` (five commits):

- `783ca9f72`, external write authority (Decision 15): `wsfs.FileWriteSession` gains `PerCallAuthority func(hold bool) (Authority, func())`. `AuthorityForCall` and `admitFileWrite` consult it only when `CurrentAuthority` is nil, so it never changes the read projection. External workers bind `Root` / `Cwd`, the launch `EnvPermissionLevel` (rejoin reads `rec.MCPEnv`), and live `Grants`. Hosted Claude / Codex / Pi / AGY leads get `bindExternalLeadMCP` (not Rig Studio; the Claude stdio fallback has no binding). Its resolver is `cachedPermissionSelection` + `resolveLeadPermission`, and with `hold=true` it holds the permission-slot admission read lock across the write; liveness is token void + `c.closed`, with no `c.proc` guard because the MCP handshake runs inside `Backend.Start`. `fileWriteToolsForRole` drops the `binding.Record != nil` gate. `LifecyclePolicy.FileWriteTools` is on for claude / codex / agy / pi-rpc. `callFSWrite` requires a model call id only when `binding.Record` is set, and otherwise uses `mcp:<rpc id>`. Write-capable workers are offered `fs.edit` / `fs.write`, and Codex per-tool preapproval follows write authority.
- `acb134b3c`, asymmetric projection (Decisions 1, 10): split `fsReadDirectForRole` (direct `tools/list`, `cutoverListed`, direct runtime admission) from `fsReadInnerForRole` (direct, or a hosted conversation with code mode on; used by `ws/do`, `ws/doc`, and inner dispatch). `ws/doc` now shares `codeModeVisibleTools` with `ws/do`. `fs.read` / `fs.grep` / `fs.list` / `fs.glob` are `@tier 2`; `fs.edit` / `fs.write` stay tier 0. `tools_golden.json` is byte-identical because tier is not in the wire golden. `ChildSafeWSTools` gains the four reads; required native-init sets (`CodexReadWSTools`, `cutoverReplacement`, Claude init) are unchanged. Pi-RPC read-only (`-nbt`) direct reads use a new immutable launch fact: the `LifecyclePolicy.ReadOnlyRemovesNativeReads` declaration plus `Record.NativeReadsRemovedHolder` (`native_reads_removed_holder_id`), persisted with the first spawn's holder and restored on rejoin only by holder match, never from live permission. It travels token → `ProxyHello` (`json:"-"`) → `ServerOptions`, so a live permission change never changes direct discovery. Phase 3's FS cutover reuses this fact.
- `27e6d0b49`, inner mutation identity (Decision 12): `wsfs.FileCallOuter{ID, Seq, Script}` on `FileCall.Outer`. `handleDo` keeps one memory-only `doCallState` threaded through `dispatchOptions.doCall`, and its id is the outer `ToolCallIDMeta`, else `do-<seq>` from the same server counter as the `do-<seq>-<step>` audit id. Inner writes get `FileCall.ID = <do_id>#<step>`, with `step` = `wsdo.CallRequest.Step`. A `Record` binding still requires the outer model id (no fallback). One `Approve` per outer `ws/do`, bracketed by `PauseTimer` / `ResumeTimer`. Approval covers the rest of the call; a refusal is cached and fails every later inner write without prompting again. Authority is re-resolved per inner call, so a lowering refuses later inner writes even while the approval is held. Both inner audit events carry `Meta.mutation_id`.
- `db530851f`, Werk side (Decisions 2, 12): `invoke` opens an active mutation call for a correlated `ws/do`. `ApproveFileCall` / `recordMutation` accept an inner call only when it matches that outer call: id `Outer.ID#Seq`, a file tool, not yet recorded. `explicit` holds the one operator grant for the script. The prompt carries `{script, tool, arguments}` of the first scoped write. Approval barriers are keyed by the inner id and never replay the outer `ws/do`. Recovery never re-runs an outer `ws/do`, and lists each `<do_id>#<seq>` intent (numeric order; path; applied / not applied / outcome unknown) from the in-memory index. Direct calls keep exact validation, and inner exec launches stay refused.
- `1d61706c9`, integration evidence (tests only): `cmd/ws-mcp/external_do_fs_test.go` runs `ws.fs_glob` → `ws.fs_read({format:"json"})` → hash-guarded `ws.fs_edit` → `ws.fs_write({content: ws.blob(...)})` with backticks, `${...}`, and backslashes byte-for-byte. Claude, Codex, Pi, and AGY workers run it through real wsagent launch bindings over the HTTP proxy, and Claude, Codex, and Pi hosted leads through `PerCallAuthority`. `internal/werk/mcpclient_fs_batch_test.go` runs it through a real Werk agent with an approver (one prompt; ids `#3`, `#4`). The tests also cover: the next call honouring `agent.grant` / `agent.revoke` for inner writes, a worker's elevation staying pending, a hosted Claude lead lowered to `read-only` refusing its next inner write with direct reads unchanged, and a hosted AGY lead failing closed.

Decisions:
- Hosted AGY lead: the existing permission resolver yields no common write level for AGY, so its binding is attached but admits no daemon writes (fail closed). No new AGY level mapping was added; that is out of scope and recorded as a limitation. AGY workers write at their launch level.
- No direct MCP `fs.write` / `fs.edit` audit sink exists today (only `invokeDoTool` appends `wsaudit` rows). Direct external writes are therefore audited by their harness tool-call events, and Werk direct writes by `binding.Record`; no new sink was introduced.
- Compatibility: `FileCallOuter`, `doCallState`, and audit `mutation_id` are T0 additive. The Werk log keeps its row shapes; an older daemon reads inner-id rows verbatim and only shows the generic outcome for an interrupted `ws/do` (T1 backward display degradation). `native_reads_removed_holder_id` is an additive top-level record member preserved by older serializers, and its absence means false (T0).
- Read-only and code-mode-off assertions were not duplicated: `TestFSProjectionDirectAndInner` and `TestFSProjectionLeadLoweringKeepsDirectReads` already pin them.

Measurement (`ai-docs/ref/261206-code-mode-fs-batch-measurement.md`; opt-in `DEVENV_FS_BATCH_MEASURE=1 go test -tags timing -run ^TestDoFSBatchMeasurement$ ./cmd/ws-mcp`): a 20-file glob, 10 JSON reads, and 5 edits, run as one `ws/do` versus 16 direct MCP calls, on macOS darwin/arm64 with Go 1.26.2, 11 alternating warmed samples. Model-visible tool calls drop 16 → 1. In-process p50 is 27.51 ms for `ws/do` versus 14.35 ms direct (≈1.9× slower: Goja and catalog setup), so no latency improvement is claimed. File operations: a source-derived lower bound of 245 selected payload operations for both routes (FS calls 16 each); the batch adds no file I/O. This is supporting evidence only: unprivileged macOS has no `fs_usage` / `dtruss`, and the manual's Windows security-scanner baseline was not measured.

Verification:
- Each leaf ran `env -u WS_MCP_NAMESPACE go test -short -count=1 -timeout 25m` over its packages (`internal/mcp`, `internal/wsagent`, `internal/werk`, `internal/wsfs`, `cmd/ws-mcp`, `cmd/ws-toolgen`): all pass except the Phase 1 pre-existing failures (`TestConfigRegisteredAgentProfile*`, `TestCommonCodeHasNoHarnessNameBranch` on `plan_usage_insights.go`, `TestPermissionAttachAdmissionAdvisories`). `TestChildWaitingExpiryRetriesAfterFailedClose` timed out once during `acb134b3c` and passed in isolation and on a full `internal/wsagent` rerun.
- `env -u WS_MCP_NAMESPACE GOOS=windows go vet ./...`: pass at every commit; `go generate ./internal/mcp`: no diff.

### Phase 3: Opt-in Claude and Pi native FS cutover (default OFF)

Depends on Phase 2 landing. Adds an explicit opt-in configuration switch to disable native FS tools on Claude and Pi while switching their session projection to cutover mode.

1. **Opt-in configuration setting (T0, default OFF):**
   - Add the T0 per-harness switch `fs.native_tool_removal` (Decision 9) as a `wsconfig` item beside `ItemExecNativeToolRemoval` (`agents-plugin-tool/internal/wsconfig/scope.go`). Store it per harness bucket (`fs.native_tool_removal.<claude|codex|pi|pi-rpc|agy|werk|all>`, looked up by `rec.Backend` then `all`), default off, and read it at process start. Only the `claude` and `pi-rpc` backends honor it.
   - Gate the removal on a verified harness version, as `ExecCutoverSupport.Since` does (Decision 14). Live-probe the installed Claude and Pi to confirm the FS tools disappear from the model's tool list, and record that version. An unknown, different-binary, or older version keeps native FS tools and no FS-cutover projection.
   - Maintain config catalog, manifests (`agents-plugin-wsflow/*config-manifest.json`), settings UI, and all 11 `wsi18n` locale tables together per `ai-docs/manuals/config-settings-ui.md`.

2. **Harness adapter wiring (Claude and Pi only):**
   - **Claude (`internal/wsagent/claude.go`):** when opt-in FS cutover is enabled for the session, append `Read,Write,Edit,Grep,Glob,MultiEdit` to `--disallowedTools` (preserving Rig Studio or explicit exception contracts) and mark the MCP session as FS-cutover active so `fs.read`, `fs.grep`, `fs.list`, `fs.glob` are promoted to direct `tools/list` alongside `fs.edit`/`fs.write` and `ws/do`.
   - **Pi (`internal/wsagent/pirpc_process.go`, `pirpc.go`):** when opt-in FS cutover is enabled, build on the existing launch wiring: read-only already runs `-nbt`, and exec cutover runs `--exclude-tools bash`. Extend `--exclude-tools` with Pi's built-in FS tool names (confirmed by the Decision 14 probe) and mark the MCP session as FS-cutover active. Read-only `-nbt` sessions are already daemon-read sessions and need no change.
   - **Leads and workers (Decision 11):** apply to both. A worker gets the removal only when its ws tool allowlist holds the replacement `fs.*` set, via a `cutoverReplacement`-style check. Update the worker init expected-surface check so removed native FS tools do not cause a capability-mismatch refusal.
   - **Codex / AGY:** leave unaffected by the opt-in cutover flag (document explicitly in config help text that full native FS cutover applies to Claude and Pi; Werk already uses daemon-only FS).

3. **Verification (Phase 3):**
   - Adapter command-line / flag tests in `internal/wsagent` for Claude (`--disallowedTools` with flag OFF vs ON) and Pi-RPC (`--exclude-tools` with flag OFF vs ON), the `pi-rpc` bucket taking effect, a below-`Since` / unknown harness version keeping native FS tools, and a worker whose allowlist lacks the `fs.*` replacement keeping native FS tools without an init capability-mismatch.
   - Recorded live probe of the installed Claude and Pi tool lists with the flag ON (Decision 14), naming the verified versions.
   - MCP projection tests verifying `fs.read`/`fs.grep`/`fs.list`/`fs.glob` appear in direct `tools/list` when cutover is ON and stay `ws/do` + `ws/doc` only when OFF.
   - Config registry, manifest, and `wsi18n` 11-locale consistency tests (`go test ./internal/wsi18n/... ./internal/mcp/... ./internal/wsagent/... ./internal/wsdashboard/...`) plus `GOOS=windows go vet ./...`.

### Result (472a5bbf4) - 2026-12-06

Landed in `bf38e3b21..472a5bbf4` (two commits):

- `0136f0f3b`, configuration surface (Decision 9, T0): `wsconfig.ItemFSNativeToolRemoval` (`fs.native_tool_removal`) sits beside `ItemExecNativeToolRemoval`. It has global scope with the bare key, `.all`, and the `claude` / `codex` / `pi` / `pi-rpc` / `agy` / `werk` buckets. The `internal/mcp/config_registry.go` entry is default off; its help text names the removed tools, requires a verified harness version, and says that Codex, AGY, and Werk are unaffected. The change also covers `server_config.go`, the portable category in `wsconfigservice/transfer_portability.go`, the dashboard settings catalog, all 11 `wsi18n` tables, and the `scope_more_test.go` / `config_transfer_audit_test.go` pins.
- `472a5bbf4`, harness wiring (Decisions 11, 14):
  - `BackendRegistration.FSCutover *FSCutoverSupport{Since, Tools}` is registered only for `claude` (`Since: "2.1.337"`, `Read,Write,Edit,Grep,Glob,MultiEdit`) and `pi-rpc` (`Since: "1.5.2"`, `read,edit,write,grep,find,ls`). Codex, AGY, Werk, and legacy Pi stay nil.
  - `internal/wsagent/fs_cutover.go` `fsCutoverFor` requires, in order:
    - the switch on (bucket → `all` → bare; unset, invalid, or unreadable config means off, read at process start);
    - the version and launch-binary gate, now shared with exec cutover through `cutoverVersionFor`;
    - a trusted ws-mcp token binding;
    - not Rig Studio;
    - a resolved launch permission level;
    - for workers, an allowlist holding `fs.read` / `fs.grep` / `fs.list` / `fs.glob`, plus `fs.edit` / `fs.write` when write-capable;
    - for write-capable launches, an admitted daemon write path (`Lifecycle.FileWriteTools` and a bound `FileWriteSession` admitting a write level).
  - Launch: `decideFSCutover` runs on first start for leads and workers. The worker's `bindMCPFileWrites` moves ahead of it so the decision sees the binding. `StartSpec.FSCutover` feeds:
    - Claude `claudeRemovedTools` → `--disallowedTools`, also filtered out of the worker `--tools` bases and `claudeAllowedRules`, so `checkClaudeInit` expects the same removed set and sees no capability mismatch;
    - Pi `--exclude-tools`, joined with exec cutover's `bash` into one comma list (read-only `-nbt` is unchanged).
  - Projection reuses Phase 2's immutable `NativeReadsRemovedHolder` launch fact: `nativeReadsRemovedForStart` is `FSCutover || read-only native-read removal`. Rejoin restores `FSCutover` only from the matching holder (`rejoinFSCutover`), never from live permission or a new flag build.

Live probes (Decision 14), recorded before wiring:
- `internal/wsagent/testdata/claude-2.1.337-native-fs-tools.jsonl`: four Claude Code 2.1.337 `system/init` tool lists, one per combination of FS removal off/on and exec removal off/on.
  - Runs used an empty temp cwd, `--setting-sources "" --strict-mcp-config`, and one trivial haiku prompt each, because `initialize` alone emits no init. Each PID was stopped after init.
  - FS removal drops `Edit,Read,Write`. Exec-only removal adds `Glob,Grep`, and the combined run lists neither, so all six names are removed together. `MultiEdit` is unknown to 2.1.337 and accepted by the denylist.
- `internal/wsagent/testdata/pi-1.5.2-native-fs-tools.jsonl`: six Pi 1.5.2 RPC `session_start` `getActiveTools` rows, captured by a temporary probe extension with no model request.
  - Native: `[read,bash,edit,write]`. FS exclusion leaves `[bash]`; combined exclusion leaves `[]`.
  - Optional `grep,find,ls`, explicitly enabled, are also removed by the exclusion.
- Both fixtures hold only tool names, versions, and the command lines, and are pinned by `TestFSCutoverProbeFixtures`. No older version floor is claimed.

Decisions:
- No `agents-plugin-wsflow/*config-manifest.json` change: the core registry owns the key, and no plugin manifest declares an `exec.native_tool_removal` sibling. Its only mention is inside the `claude.exec_cutover_enabled` description.
- A worker integration fixture first failed closed on an unresolved launch authority. That was correct production behavior. The fixture now uses the existing production `writeGenericPermissionSelection` after Create and before Send; no production guard was relaxed and no test-only API added. A separate case asserts that an unresolved worker gets no cutover and no daemon write authority.
- Pi read-only launches keep `-nbt` (all built-ins off), so the FS removal does not change their flags.
- Compatibility: `FSCutoverSupport`, `StartSpec.FSCutover`, and the config key are T0 additive. No new persisted record field; the existing `native_reads_removed_holder_id` carries the fact.

Verification:
- New tests `TestFSCutoverAdapterFlagsAndWorkerInit`, `TestFSCutoverSwitchAndSafetyGates`, `TestFSCutoverLeadLaunchFactAndRejoin`, and `TestFSCutoverWorkerLaunchUsesBoundReplacement` cover:
  - Claude and Pi flags off/on × exec off/on, Rig Studio kept, and the worker init check accepting the removal while rejecting a retained `Read`;
  - switch precedence, the `pi-rpc` bucket, and invalid or unreadable config;
  - unknown, older, or changed-binary versions, an untrusted binding, and a worker lacking a replacement, each keeping native tools;
  - unregistered backends staying unaffected;
  - lead launch fact and rejoin.
- `internal/mcp/fs_projection_test.go` adds Claude and Pi FS-cutover leads and workers: reads are direct when removed and stay `ws/do` + `ws/doc` only otherwise, and a lead lowering keeps the projection.
- P3-A: `go test` over `internal/wsconfig/...`, `internal/wsi18n/...`, `internal/wsdashboard/...`, and the transfer tests pass. Build and asset parity pass.
- P3-B: `env -u WS_MCP_NAMESPACE go test -short -count=1 -timeout 25m ./internal/wsagent/ ./internal/mcp/ ./cmd/ws-mcp/ ./internal/wsconfig/...`. `cmd/ws-mcp` and `wsconfig` pass. `wsagent` and `mcp` fail only the pre-existing `TestCommonCodeHasNoHarnessNameBranch` (`plan_usage_insights.go`), `TestPermissionAttachAdmissionAdvisories`, and `TestConfigRegisteredAgentProfile*`.
- `TestIntakeStopsWithinRecheckOfARemovedKey` hit one TempDir cleanup failure during P3-A and passed in isolation.
- `env -u WS_MCP_NAMESPACE GOOS=windows go vet ./...`: pass. `go build ./...` and `git diff --check`: pass.
