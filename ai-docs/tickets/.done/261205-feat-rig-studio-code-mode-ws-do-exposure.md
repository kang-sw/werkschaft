---
title: "Rig Studio 세션 ws/do·ws/doc 코드 모드 및 studio.* 카탈로그 노출"
related:
  261205-feat-rig-studio-workflow-phase1-editor-and-ai-awareness: "foundation: Phase 1 Rig Studio toolset and studio.capture"
  261205-feat-rig-studio-multiframe-sequence-capture: "sibling: extends studio.capture with multi-frame args (automatically surfaced via studio.* code-mode catalog/dispatch)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: c8b970ce5716ec3c
sage-review-design-reviewed: c8b970ce5716ec3c
completed: 2026-12-06
---

# Expose `ws/do`, `ws/doc`, and `studio.*` Code-Mode Catalog to Rig Studio Sessions

## Background

Rig Studio agent sessions perform repetitive multi-step workflows across pack files and studio tools: listing standard library clips (`studio.std_list`), reading multiple `.clip2.json` files (`studio.std_read` / `fs.read`), applying mathematical keyframe transformations (mirroring, offset shifts, retiming across 10+ clips), writing updated clips (`fs.write` / `studio.unpack`), scrubbing (`studio.preview`), and capturing verification views (`studio.capture`).

Source inspection confirms that the Goja code-mode runtime (`ws/do`) and MCP dispatcher already support all `studio.*` tools (`agents-plugin-tool/internal/mcp/do_tool.go:217-228`, `agents-plugin-tool/internal/mcp/server_dispatch.go:416-427`, `agents-plugin-tool/internal/mcp/toolsot/03_studio.d.ts`, `agents-plugin-tool/internal/mcp/tools_generated.go:1052-1059`). However, Rig Studio sessions currently cannot use code mode because:

1. `agents-plugin-tool/internal/wsagent/rig_studio_permission.go:29-36` omits `do` and `doc` from the Rig Studio toolset, and `agents-plugin-tool/internal/mcp/server_exec_cutover.go:46-47` checks that membership (`agents-plugin-tool/internal/mcp/rig_studio_state_test.go:76-92`, `agents-plugin-tool/internal/mcp/doc_tool_test.go:344-357`).
2. `agents-plugin-tool/internal/mcp/code_mode_catalog.go:64-65` and `agents-plugin-tool/internal/mcp/hosted_render.go:133-150,184-197` place Rig Studio in `codeModeBypassEntry`, skipping `<tool-catalog>` injection entirely.
3. All `studio.*` tools are generated as `Tier: 2` (`agents-plugin-tool/internal/mcp/tools_generated.go:1052-1059`), while `agents-plugin-tool/internal/mcp/code_mode_catalog.go:262-289` emits only `Tier: 1` entries by default — so even without the bypass, `studio.*` signatures would be omitted from the Rig Studio `<tool-catalog>`.

Enabling `ws/do` and `ws/doc` for Rig Studio sessions allows agents to execute batch reads, JSON math transforms, writes, previews, and captures in a single turn without bloating LLM context with raw clip JSON, while preserving Rig Studio's strict single-pack directory confinement (`agents-plugin-tool/internal/wsagent/rig_studio_permission.go:130-167,181-235`).

## Decisions

1. **Expose `ws/do`, `ws/doc`, and Rig Studio `<tool-catalog>` with Pack-Confined Read + Edit Allowed and Destructive Delete Restricted to Direct Calls (`(2389)=a`, owner policy):**
   - Add `ws/do` and `ws/doc` to the Rig Studio toolset allowlist (`agents-plugin-tool/internal/wsagent/rig_studio_permission.go:29-36`) and expose them in `tools/list` when code mode is active for Rig Studio sessions.
   - Remove Rig Studio from `codeModeBypassEntry` (`agents-plugin-tool/internal/mcp/code_mode_catalog.go:64-65`) so hosted initial and restore renders (`agents-plugin-tool/internal/mcp/hosted_render.go:133-150,184-197`) inject a concise `<tool-catalog>` tailored to the Rig Studio session's visible inventory.
   - Explicitly include the Rig Studio session's visible `studio.*` (Tier 2) and pack-confined `fs.*` entries in the rendered Rig Studio `<tool-catalog>` (`agents-plugin-tool/internal/mcp/code_mode_catalog.go:262-289`) using the canonical Goja namespace paths (`ws.studio.*`, `ws.fs.*`, etc.) — without leaking `studio.*` into non-Rig-Studio sessions.
   - **Inner-call safety policy inside `ws/do` for Rig Studio sessions:**
     - Every inner call inside `ws/do` continues to pass through the existing Rig Studio visibility and pack-directory confinement checks (`agents-plugin-tool/internal/mcp/do_tool.go:235-260`, `agents-plugin-tool/internal/wsagent/rig_studio_permission.go:102-167,181-235`) so no script can escape the active pack directory or invoke disallowed tools.
     - Allow all pack-confined read and non-destructive edit/preview/capture tools inside `ws/do` (`studio.std_list`, `studio.std_read`, `studio.inspect`, `studio.preview`, `studio.capture`, `studio.unpack`, `studio.file_rename`, `fs.read`, `fs.write`, etc., plus any other read-safe Rig Studio tools such as `compact` / `mailbox.*` already permitted in `RigStudioToolset`).
     - **Restrict destructive `studio.file_delete` inside `ws/do`** (both at static pre-validation and runtime dispatch for Rig Studio sessions): return a clear, actionable refusal explaining that destructive `studio.file_delete` must be invoked as a direct MCP tool call rather than inside `ws/do`.
     - Ensure native harness pre-approval lists (`agents-plugin-tool/internal/wsagent/claude.go:221-231`, `agents-plugin-tool/internal/wsagent/codex.go:455-461`) align with the Rig Studio `doc`/`do` surface cleanly so Rig Studio agents can invoke `ws/doc` and `ws/do` smoothly under the configured policy.
   - *Rejected alternatives:*
     - Allowing `studio.file_delete` inside `ws/do` (`(2389)=b`): permits silent batch deletion of pack assets inside a single script without an explicit per-delete call boundary.
     - Read-only `ws/do` only (`(2389)=c`): blocks the primary authoring win (read → math transform → write → preview/capture in one turn inside an already pack-confined sandbox).
     - Keeping `ws/do` hidden (`(2389)=d`): leaves Rig Studio agents paying full LLM round-trips and context bloat for every multi-clip JSON edit.

   - **Scoped approval supersession (`(2396)`, announced; owner `(2389)=a`):** The later owner directive supersedes `0338d872` / `(2357)=a` only for pack-confined `studio.file_rename` inside `ws/do`. Direct `studio.file_rename` and `studio.file_delete` retain native user approval; inner deletion remains forbidden. Rejected: retaining the earlier inner-rename approval boundary, which contradicts the confirmed batch-edit policy.

2. **Update `RigStudioPrompt()` Guidance (downstream-neutral, technical):**
   - Add brief, host-neutral guidance in `RigStudioPrompt()` (`agents-plugin-tool/cmd/ws-mcp/companion_studio.go`) noting that `ws/do` can batch pack-confined `ws.studio.*` / `ws.fs.*` reads, math transforms, writes, previews, and captures in one turn, while `studio.file_delete` must be called directly.

3. **Compatibility Tier — T0 (Transparent Additive):**
   - Persisted `MCPToolset` metadata is already explicitly marked T0 (`agents-plugin-tool/internal/wsagent/record.go:293-295`), and existing Rig Studio child processes are automatically recycled when their effective toolset changes (`agents-plugin-tool/internal/wsagent/mcp_session.go:386-405`).
   - Direct `studio.*` and `fs.*` MCP tool calls remain 100% unchanged for older/non-code-mode callers; no on-disk clip, pack, or store formats change.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- **Strict pack confinement invariant:** `ws/do` inner calls in a Rig Studio session must enforce the exact same pack-root confinement (`agents-plugin-tool/internal/wsagent/rig_studio_permission.go:130-167,181-235`) and toolset membership checks (`agents-plugin-tool/internal/mcp/server_exec_cutover.go:46-47`, `agents-plugin-tool/internal/mcp/server_inventory.go:101-114`) as direct MCP calls — zero path-traversal or out-of-toolset leaks.
- **No non-studio catalog pollution:** Including Tier-2 `studio.*` in `<tool-catalog>` must apply strictly when the session's visible inventory includes `studio.*` (Rig Studio sessions), keeping normal lead/worker `<tool-catalog>` token footprint unchanged.
- **40 KiB file-size cap & LF endings:** Keep every edited non-exempt source file strictly under `40,960` bytes with LF-only line endings. Do not edit `.gitattributes`.

## Prior Art

- Studio tool declarations & generated catalog metadata: `agents-plugin-tool/internal/mcp/toolsot/03_studio.d.ts`, `agents-plugin-tool/internal/mcp/tools_generated.go:1052-1059`.
- Goja `ws/do` runtime, static validator, and `studio.*` dispatcher: `agents-plugin-tool/internal/mcp/do_tool.go:217-260`, `agents-plugin-tool/internal/mcp/server_dispatch.go:416-427`.
- `ws/doc` visibility filtering: `agents-plugin-tool/internal/mcp/doc_tool.go:61-115`, `agents-plugin-tool/internal/mcp/tool_catalog.go:98-102`.
- Rig Studio permission allowlist, pack confinement, and code-mode bypass: `agents-plugin-tool/internal/wsagent/rig_studio_permission.go:29-36,102-167,181-235`, `agents-plugin-tool/internal/mcp/server_exec_cutover.go:46-47`, `agents-plugin-tool/internal/mcp/server_inventory.go:101-114`, `agents-plugin-tool/internal/mcp/code_mode_catalog.go:64-65,262-289`, `agents-plugin-tool/internal/mcp/hosted_render.go:133-150,184-197`.
- Existing Rig Studio code-mode tests to update: `agents-plugin-tool/internal/mcp/rig_studio_state_test.go:76-92`, `agents-plugin-tool/internal/mcp/doc_tool_test.go:344-357`.

## Prior Decisions

- 0338d872 (2026-12-05, commit): "T0 additive compatibility: existing handler and store formats remain unchanged; old callers retain their tools and calls. New file tools require discovery from a new daemon, while older daemons continue refusing unknown names without mutation." — bearing: constrains
- 0338d872 (2026-12-05, commit): "Owner settled (2356)=a and (2357)=a: all twelve session-local tools are preapproved; file delete and rename require native user approval." — bearing: constrains direct calls; superseded for pack-confined inner rename by owner `(2389)=a` (Decision 1).
- 76b4f12f (2026-12-05, commit): "T0 additive tool and optional argument; keep studio.capture out of the shipped runtime inventory. Existing calls retain their signatures." — bearing: supports
- de0e77b2 (2026-12-02, commit): "Pack isolation is complete (1921=a); the workflow bundle (1920=a) exposes studio.std_list, studio.std_read, studio.unpack, studio.inspect, and studio.preview." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/mcp/, agents-plugin-tool/internal/wsagent/, agents-plugin-tool/cmd/ws-mcp/companion_studio.go |
| scope.surface | cross-module | MCP dispatch/catalog, wsagent permissions/harnesses, and Rig Studio prompt |
| scope.new_public_symbol | no | reuses existing ws/do, ws/doc, studio.*, fs.*, RigStudioToolset, and RigStudioPrompt |
| scope.new_type_contract | no | existing TypeScript tool schemas remain in agents-plugin-tool/internal/mcp/toolsot/03_studio.d.ts; ticket records T0 additive exposure |
| scope.test_surface | existing | agents-plugin-tool/internal/mcp/rig_studio_state_test.go, doc_tool_test.go, and requested existing-package Go suites |
| complexity.reuse_points | confirmed | existing wsdo.Run, codeModeVisibleTools, callDiscoveryTools, Rig Studio pack confinement, and MCPToolset recycle path |
| complexity.side_effect_risk | high | enables pack-confined batch writes and previews inside ws/do while adding a direct-call-only delete guard |
| risk.correctness | high | changes role visibility, code-mode catalog rendering, inner dispatch, and native harness approval alignment |
| risk.fit | moderate | follows existing Rig Studio allowlists, tiered catalog, and hosted-render mechanisms across established package boundaries |
| risk.test | high | requires race-tested MCP/wsagent/cmd coverage plus path-escape, delete-guard, non-Rig-Studio, and Windows vet checks |
| risk.security_or_contract | high | code-mode inner calls must preserve trusted session identity, pack-root confinement, toolset membership, and direct-only deletion |

## Phases

### Phase 1: Enable `ws/do`, `ws/doc`, and `studio.*` Catalog for Rig Studio with Delete Guard

Wire `ws/do` and `ws/doc` into `RigStudioToolset`, render `studio.*`-inclusive `<tool-catalog>` for Rig Studio sessions, enforce the `studio.file_delete` direct-call restriction inside `ws/do`, and verify with race-tested Go unit/integration coverage.

1. **Rig Studio Toolset, Inventory & Pre-Approval Alignment (Go):**
   - Include `ws/do` and `ws/doc` in the Rig Studio toolset (`agents-plugin-tool/internal/wsagent/rig_studio_permission.go`, `agents-plugin-tool/internal/mcp/server_inventory.go`) and update harness pre-approval wiring (`agents-plugin-tool/internal/wsagent/claude.go`, `agents-plugin-tool/internal/wsagent/codex.go`, and any sibling harness adapters) cleanly so Rig Studio sessions can use `ws/doc` and `ws/do` without friction.
   - Add the Rig Studio `ws/do` inner-call guard blocking `studio.file_delete` (at static pre-validation and runtime dispatch) with an explicit error telling the caller to invoke `studio.file_delete` directly, while allowing pack-confined reads and non-destructive writes/previews/captures (`studio.std_list`, `studio.std_read`, `studio.inspect`, `studio.preview`, `studio.capture`, `studio.unpack`, `studio.file_rename`, `fs.read`, `fs.write`).

2. **Rig Studio `<tool-catalog>` Rendering & Prompt Guidance (Go):**
   - Remove Rig Studio from `codeModeBypassEntry` (`agents-plugin-tool/internal/mcp/code_mode_catalog.go`) so hosted initial and restore renders (`agents-plugin-tool/internal/mcp/hosted_render.go`) emit `<tool-catalog>` for Rig Studio sessions.
   - Include the session's visible `studio.*` (Tier 2) and `fs.*` tools in the rendered Rig Studio `<tool-catalog>` without adding `studio.*` to non-Rig-Studio sessions.
   - Add concise downstream-neutral `ws/do` usage guidance (including the `studio.file_delete` direct-call rule) to `RigStudioPrompt()` (`agents-plugin-tool/cmd/ws-mcp/companion_studio.go`).

3. **Verification:**
   - Update `agents-plugin-tool/internal/mcp/rig_studio_state_test.go` and `agents-plugin-tool/internal/mcp/doc_tool_test.go` to assert that Rig Studio sessions expose `ws/doc` and `ws/do`, can inspect `studio.*` via `ws/doc`, and receive a `<tool-catalog>` containing `studio.*` (while normal lead sessions do NOT receive `studio.*` in `<tool-catalog>`).
   - Add Go unit/integration tests covering:
     - Read + edit batch script inside `ws/do` (`studio.std_list` / `studio.std_read` / `fs.read` / `fs.write` / `studio.unpack` / `studio.file_rename` / `studio.preview`) succeeding within the active pack root.
     - Path-escape attempt via `fs.read` / `fs.write` inside `ws/do` refused by pack confinement.
     - `studio.file_delete` inside `ws/do` refused with the direct-call guidance error, while direct `studio.file_delete` still works per existing rules.
     - Disallowed non-Rig-Studio tools (e.g. `git.commit`, `exec.shell`) inside `ws/do` refused for Rig Studio sessions.
   - Run `go test -race ./internal/mcp/... ./internal/wsagent/... ./cmd/ws-mcp/...` and `GOOS=windows go vet ./...`.

### Result (7aa87001e) - 2026-12-06

- Enabled Rig Studio `ws/do` and `ws/doc` discovery and native preapproval. Initial and restore catalogs now include the visible canonical `ws.studio.*` and pack-confined `ws.fs.*` signatures; ordinary session catalogs retain their existing tier filtering. The separate Rig Studio web-research exclusion remains enforced.
- All inner calls retain shared visibility, trusted session identity and pack confinement. Pack-confined batch reads, writes, rename, unpack, inspect, preview and capture succeed. Destructive `studio.file_delete` is refused in both static preflight and runtime dispatch with direct-call guidance; direct deletion remains available under the existing native approval policy. Prompt guidance describes this boundary.
- Retry corrections: `c5d9a357` supplies the authenticated Agy agent record needed to select sanitized aliases, and tests canonical plus alias delete refusal; `a7a7240f` updates the legacy companion bypass expectation. Tests assert actual filesystem transitions, host-boundary calls, path escape and foreign-key/tool refusal, catalog rendering and ordinary-lead isolation.
- Integrated the lead-directed parent `develop @ 62fa891dab42318cd3403c28c347c81725b23620` in true merge `7aa87001ef67e63d9973748ab66498b69423afa9`, with no conflicts or source adjustments. `server_dispatch.go` preserves the Studio inner-delete guard alongside grant/revoke routing; `codex.go` preserves Rig Studio lead approvals alongside worker-only per-turn write grants. The lead explicitly authorized preserving the exact inherited upstream review ledger, with zero worker-authored edits.

Verification on the merged tree (`exec_armless-venus-unraveled`, all PASS):

- `WS_MCP_NAMESPACE= go test -count=1 -race ./internal/mcp -run 'Test.*Golden|Test.*Catalog|Test.*Do|Test.*Doc|Test.*Studio|Test.*Rig|Test.*CodeMode|Test.*Tool|Test.*Permission|Test.*Agent'` (125.896s).
- `WS_MCP_NAMESPACE= go test -count=1 -race ./internal/wsagent -run 'Test.*Codex|Test.*Studio|Test.*Rig|Test.*CodeMode|TestCommonCodeHasNoHarnessNameBranch'` (30.281s).
- `WS_MCP_NAMESPACE= GOOS=windows go vet ./...`.
- Embedded inputs rebuilt with frontend `npm ci`, `npm run build` and `python3 scripts/generate-package-assets.py` before verification. Temporary node_modules and all 30 untracked generated `.mjs` bundles were removed afterward.

Additional passing evidence before parent integration:

- Expanded focused race tests for RigStudio, DocRigStudio, CodeModeCatalog, CodeModeCompanionBypass, CompanionStudioRuntime and WebResearchVisibility across MCP/wsagent/cmd (`exec_affluent-monopoly-voyage`).
- Full wsagent race suite (527.119s, `exec_stylishly-decimeter-kindred`) and full cmd/ws-mcp race suite (333.015s, `exec_clammy-velcro-wool`; the skip pattern matches no cmd tests).
- Dashboard Studio/CodeMode race tests, wsi18n, Windows vet (`exec_vocally-evidence-overgrown`); frontend verification: 1,130 passed, 2 existing skips.
- Independent `code-review-lite`: CLEAN, 0 findings over exact fork base `8d22ded71b4e499c8721137d0cadf846f668f844..c5d9a3571a63ee384f3314e4b895a1f0af723636`. Full report: `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@45c37606/review-paths/2fbb05a2-01-findings.md`. The later one-line test correction and parent integration were verified by the affected race suites; no second lite review per allocation.

Limitations and disposition:

- Broad MCP race runs timed out at 20m and 40m. The second emitted no assertion failures but left parallel merge/worktree fixtures blocked for about 19m, including `TestProvisionWorktreeAdoptsLegacyIntoBuiltinsOnly`, through `reserveWorktreeRelease` (`worktree_release_lock.go:50`). The lead explicitly replaced this unrelated hanging broad gate with the passing affected selectors above and directed closure; the full MCP suite is not claimed passing.
- The old fork base's golden expected 162 tools while base and HEAD generated 163; this mismatch reproduced on an isolated untouched base checkout. The incoming parent supplies the updated golden, and the merged-tree golden tests now pass. The first full cmd run's Werk held-report timeout did not repeat in the later full cmd run. The temporary baseline checkout was cleaned and released.
- Task-authored sources are LF-only, below 40,960 bytes, with zero `time.Sleep`; go.mod remains unchanged at `go 1.23.0`. The task-only diff passes whitespace checks. An incoming-only trailing blank line in `workspace-sync.test.ts` remains unchanged.
- omitted: another full MCP hang retry, per explicit lead direction; a second lite review, per allocation; visual comparison, because no approved visual reference is linked. No forward merge, push, or implementation-worktree release was performed.
