---
title: "Rig Studio 세션 ws/do·ws/doc 코드 모드 및 studio.* 카탈로그 노출"
related:
  261205-feat-rig-studio-workflow-phase1-editor-and-ai-awareness: "foundation: Phase 1 Rig Studio toolset and studio.capture"
  261205-feat-rig-studio-multiframe-sequence-capture: "sibling: extends studio.capture with multi-frame args (automatically surfaced via studio.* code-mode catalog/dispatch)"
---

# Expose `ws/do`, `ws/doc`, and `studio.*` Code-Mode Catalog to Rig Studio Sessions

## Background

Rig Studio agent sessions perform repetitive multi-step workflows across pack files and studio tools: listing standard library clips (`studio.std_list`), reading multiple `.clip2.json` files (`studio.std_read` / `fs.read`), applying mathematical keyframe transformations (mirroring, offset shifts, retiming across 10+ clips), writing updated clips (`fs.write` / `studio.unpack`), scrubbing (`studio.preview`), and capturing verification views (`studio.capture`).

Source inspection confirms that the Goja code-mode runtime (`ws/do`) and MCP dispatcher already support all `studio.*` tools (`do_tool.go:217-228`, `server_dispatch.go:416-427`, `03_studio.d.ts`, `tools_generated.go:1052-1059`). However, Rig Studio sessions currently cannot use code mode because:

1. `rig_studio_permission.go:29-36` and `server_inventory.go:101-114` omit `do` and `doc` from the Rig Studio allowlist (`rig_studio_state_test.go:76-92`, `doc_tool_test.go:344-357`).
2. `code_mode_catalog.go:64-65` and `hosted_render.go:133-150,184-197` place Rig Studio in `codeModeBypassEntry`, skipping `<tool-catalog>` injection entirely.
3. All `studio.*` tools are generated as `Tier: 2` (`tools_generated.go:1052-1059`), while `code_mode_catalog.go:262-289` emits only `Tier: 1` entries by default — so even without the bypass, `studio.*` signatures would be omitted from the Rig Studio `<tool-catalog>`.

Enabling `ws/do` and `ws/doc` for Rig Studio sessions allows agents to execute batch reads, JSON math transforms, writes, previews, and captures in a single turn without bloating LLM context with raw clip JSON, while preserving Rig Studio's strict single-pack directory confinement (`rig_studio_permission.go:130-167`).

## Decisions

1. **Expose `ws/do`, `ws/doc`, and Rig Studio `<tool-catalog>` with Pack-Confined Read + Edit Allowed and Destructive Delete Restricted to Direct Calls (`(2389)=a`, owner policy):**
   - Add `ws/do` and `ws/doc` to the Rig Studio toolset allowlist (`rig_studio_permission.go:29-36`) and expose them in `tools/list` when code mode is active for Rig Studio sessions.
   - Remove Rig Studio from `codeModeBypassEntry` (`code_mode_catalog.go:64-65`) so hosted initial and restore renders (`hosted_render.go:133-150,184-197`) inject a concise `<tool-catalog>` tailored to the Rig Studio session's visible inventory.
   - Explicitly include the Rig Studio session's visible `studio.*` (Tier 2) and pack-confined `fs.*` entries in the rendered Rig Studio `<tool-catalog>` (`code_mode_catalog.go:262-289`) using the canonical Goja namespace paths (`ws.studio.*`, `ws.fs.*`, etc.) — without leaking `studio.*` into non-Rig-Studio sessions.
   - **Inner-call safety policy inside `ws/do` for Rig Studio sessions:**
     - Every inner call inside `ws/do` continues to pass through the existing Rig Studio visibility and pack-directory confinement checks (`do_tool.go:235-260`, `rig_studio_permission.go:102-167`) so no script can escape the active pack directory or invoke disallowed tools.
     - Allow all pack-confined read and non-destructive edit/preview/capture tools inside `ws/do` (`studio.std_list`, `studio.std_read`, `studio.inspect`, `studio.preview`, `studio.capture`, `studio.unpack`, `studio.file_rename`, `fs.read`, `fs.write`, etc., plus any other read-safe Rig Studio tools such as `compact` / `mailbox.*` already permitted in `RigStudioToolset`).
     - **Restrict destructive `studio.file_delete` inside `ws/do`** (both at static pre-validation and runtime dispatch for Rig Studio sessions): return a clear, actionable refusal explaining that destructive `studio.file_delete` must be invoked as a direct MCP tool call rather than inside `ws/do`.
     - Ensure native harness pre-approval lists (`claude.go:221-231`, `codex.go:455-461`) align with the Rig Studio `doc`/`do` surface cleanly so Rig Studio agents can invoke `ws/doc` and `ws/do` smoothly under the configured policy.
   - *Rejected alternatives:*
     - Allowing `studio.file_delete` inside `ws/do` (`(2389)=b`): permits silent batch deletion of pack assets inside a single script without an explicit per-delete call boundary.
     - Read-only `ws/do` only (`(2389)=c`): blocks the primary authoring win (read → math transform → write → preview/capture in one turn inside an already pack-confined sandbox).
     - Keeping `ws/do` hidden (`(2389)=d`): leaves Rig Studio agents paying full LLM round-trips and context bloat for every multi-clip JSON edit.

2. **Update `RigStudioPrompt()` Guidance (downstream-neutral, technical):**
   - Add brief, host-neutral guidance in `RigStudioPrompt()` (`agents-plugin-tool/cmd/ws-mcp/companion_studio.go`) noting that `ws/do` can batch pack-confined `ws.studio.*` / `ws.fs.*` reads, math transforms, writes, previews, and captures in one turn, while `studio.file_delete` must be called directly.

3. **Compatibility Tier — T0 (Transparent Additive):**
   - Persisted `MCPToolset` metadata is already explicitly marked T0 (`record.go:293-295`), and existing Rig Studio child processes are automatically recycled when their effective toolset changes (`mcp_session.go:386-405`).
   - Direct `studio.*` and `fs.*` MCP tool calls remain 100% unchanged for older/non-code-mode callers; no on-disk clip, pack, or store formats change.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- **Strict pack confinement invariant:** `ws/do` inner calls in a Rig Studio session must enforce the exact same pack-root confinement (`rig_studio_permission.go:130-167`) and toolset membership checks (`server_inventory.go:101-114`) as direct MCP calls — zero path-traversal or out-of-toolset leaks.
- **No non-studio catalog pollution:** Including Tier-2 `studio.*` in `<tool-catalog>` must apply strictly when the session's visible inventory includes `studio.*` (Rig Studio sessions), keeping normal lead/worker `<tool-catalog>` token footprint unchanged.
- **40 KiB file-size cap & LF endings:** Keep every edited non-exempt source file strictly under `40,960` bytes with LF-only line endings. Do not edit `.gitattributes`.

## Prior Art

- Studio tool declarations & generated catalog metadata: `agents-plugin-tool/internal/mcp/toolsot/03_studio.d.ts`, `agents-plugin-tool/internal/mcp/tools_generated.go:1052-1059`.
- Goja `ws/do` runtime, static validator, and `studio.*` dispatcher: `agents-plugin-tool/internal/mcp/do_tool.go:217-260`, `agents-plugin-tool/internal/mcp/server_dispatch.go:416-427`.
- `ws/doc` visibility filtering: `agents-plugin-tool/internal/mcp/doc_tool.go:61-115`, `agents-plugin-tool/internal/mcp/tool_catalog.go:98-102`.
- Rig Studio permission allowlist, pack confinement, and code-mode bypass: `agents-plugin-tool/internal/mcp/rig_studio_permission.go:29-36,102-167`, `agents-plugin-tool/internal/mcp/server_inventory.go:101-114`, `agents-plugin-tool/internal/mcp/code_mode_catalog.go:64-65,262-289`, `agents-plugin-tool/internal/wsagent/hosted_render.go:133-150,184-197`.
- Existing Rig Studio code-mode tests to update: `agents-plugin-tool/internal/mcp/rig_studio_state_test.go:76-92`, `agents-plugin-tool/internal/mcp/doc_tool_test.go:344-357`.

## Phases

### Phase 1: Enable `ws/do`, `ws/doc`, and `studio.*` Catalog for Rig Studio with Delete Guard

Wire `ws/do` and `ws/doc` into `RigStudioToolset`, render `studio.*`-inclusive `<tool-catalog>` for Rig Studio sessions, enforce the `studio.file_delete` direct-call restriction inside `ws/do`, and verify with race-tested Go unit/integration coverage.

1. **Rig Studio Toolset, Inventory & Pre-Approval Alignment (Go):**
   - Include `ws/do` and `ws/doc` in the Rig Studio toolset (`rig_studio_permission.go`, `server_inventory.go`) and update harness pre-approval wiring (`claude.go`, `codex.go`, and any sibling harness adapters) cleanly so Rig Studio sessions can use `ws/doc` and `ws/do` without friction.
   - Add the Rig Studio `ws/do` inner-call guard blocking `studio.file_delete` (at static pre-validation and runtime dispatch) with an explicit error telling the caller to invoke `studio.file_delete` directly, while allowing pack-confined reads and non-destructive writes/previews/captures (`studio.std_list`, `studio.std_read`, `studio.inspect`, `studio.preview`, `studio.capture`, `studio.unpack`, `studio.file_rename`, `fs.read`, `fs.write`).

2. **Rig Studio `<tool-catalog>` Rendering & Prompt Guidance (Go):**
   - Remove Rig Studio from `codeModeBypassEntry` (`code_mode_catalog.go`) so hosted initial and restore renders (`hosted_render.go`) emit `<tool-catalog>` for Rig Studio sessions.
   - Include the session's visible `studio.*` (Tier 2) and `fs.*` tools in the rendered Rig Studio `<tool-catalog>` without adding `studio.*` to non-Rig-Studio sessions.
   - Add concise downstream-neutral `ws/do` usage guidance (including the `studio.file_delete` direct-call rule) to `RigStudioPrompt()` (`cmd/ws-mcp/companion_studio.go`).

3. **Verification:**
   - Update `rig_studio_state_test.go` and `doc_tool_test.go` to assert that Rig Studio sessions expose `ws/doc` and `ws/do`, can inspect `studio.*` via `ws/doc`, and receive a `<tool-catalog>` containing `studio.*` (while normal lead sessions do NOT receive `studio.*` in `<tool-catalog>`).
   - Add Go unit/integration tests covering:
     - Read + edit batch script inside `ws/do` (`studio.std_list` / `studio.std_read` / `fs.read` / `fs.write` / `studio.unpack` / `studio.file_rename` / `studio.preview`) succeeding within the active pack root.
     - Path-escape attempt via `fs.read` / `fs.write` inside `ws/do` refused by pack confinement.
     - `studio.file_delete` inside `ws/do` refused with the direct-call guidance error, while direct `studio.file_delete` still works per existing rules.
     - Disallowed non-Rig-Studio tools (e.g. `git.commit`, `exec.shell`) inside `ws/do` refused for Rig Studio sessions.
   - Run `go test -race ./internal/mcp/... ./internal/wsagent/... ./cmd/ws-mcp/...` and `GOOS=windows go vet ./...`.
