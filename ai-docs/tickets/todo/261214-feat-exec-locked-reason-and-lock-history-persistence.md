---
title: "exec.locked 선택적 reason 인자·힌트 및 락 이력 SQLite 영속화 복구"
related:
  261214-feat-mcp-schema-diet-foundation-and-cap-fixes: MCP wire and catalog byte cap invariants
  261214-chore-mcp-schema-diet-exec-fs-board-tracker: sibling schema-diet ticket touching 02_execution.d.ts
---

# Restore Optional `exec.locked` `reason` Argument, Empty-Reason Hint, and SQLite Persistence

## Background

The Locks dashboard (`internal/wsdashboard/assets/dashboard-locks-view.js`) displays `call_reason` (`Execution reason` / `실행 사유`) on active timeline bars, queue rows, tooltips, and the detail inspector drawer, falling back to `"Context (no reason): ..."` / `"컨텍스트 (사유 없음): ..."` whenever `call_reason` is empty.

An earlier implementation on unmerged branch `origin/impl/develop/fe-exec-locked-reason` (`fa620f213b..726cbacd51`) added an explicit `reason?: string` parameter, an empty-reason response hint, and SQLite persistence in `execjob` and `wslockhistory`, but was never merged into `develop`. Instead, `develop` landed `2673469769` + `1930360690`, which avoided adding a `reason` parameter and populated `LockSpec.CallReason` solely from unadvertised keys (`summary`, `toolSummary`, `tool_summary`) while keeping `CallReason` live-only (`json:"-"` in `internal/execjob/hosted_lock.go` and absent from `internal/wslockhistory/`). As a result, `ws/do` scripts and Claude/Codex callers leave `call_reason` blank on every call, explicitly passing `reason` is rejected as `unknown argument: reason`, and historical lock records lose caller intent.

## Decisions

- **(4021) Restore optional `reason?: string` (T0), `toolSummary` fallback, empty-reason hint, and SQLite persistence:**
  - Advertise optional `reason?: string` on `exec.locked` in the MCP schema SoT (`internal/mcp/toolsot/02_execution.d.ts`) with concise 1-line guidance (`"Why this lock is needed; always pass."`), regenerating `tools_generated.go` and golden artifacts within existing schema byte caps.
  - Resolve `LockSpec.CallReason` in `internal/mcp/server_exec_locked.go` (and hosted lock projection in `server_exec_hosted.go`) with precedence: normalized explicit `reason` > existing `toolCallReason(ctx)` (`summary`, `toolSummary`, `tool_summary`).
  - When both explicit `reason` and `toolCallReason(ctx)` are empty, attach a concise additive `hint` in the `exec.locked` tool response instructing the caller to pass `reason`.
  - Persist `CallReason` in `internal/execjob/hosted_lock.go` (removing `json:"-"` / storing in persisted metadata) and in `internal/wslockhistory/` SQLite records, projecting it cleanly through `internal/wslockview/details.go` and `internal/wsdashboard/lock_view.go` for both active/queued locks and historical drawer records.
  - *Rejected:*
    - Making `reason` schema-`required` (breaks existing `0.55.x` callers/scripts and raises compatibility to T3).
    - Keeping `toolSummary` unadvertised without adding `reason` (`ws/do` and Claude/Codex callers continue omitting it and passing `reason` continues failing with `unknown argument: reason`).

## Prior Art

- Unmerged reference branch `origin/impl/develop/fe-exec-locked-reason` (`1ae6a9690e`, `81e5af23c1`, `c746610a2f`, `726cbacd51`) contains the prior `reason?: string`, `normalizeLockedReason`, empty-reason `hint`, `execjob`, and `wslockhistory` persistence design. Adapt and verify against current `develop` (do not blindly cherry-pick stale commits without reconciling current `toolsot` byte caps, `hosted_lock.go`, `lock_view.go`, and `wsdashboard` tests).

## Constraints

- **Compatibility tier: T0 (transparent, patch-safe on `0.55.x`).**
  - `reason` is optional in `exec.locked` schema and `strictDoArguments` / `precheckToolArguments`; older callers omitting `reason` continue to succeed normally and still benefit from `toolSummary` fallback when present.
  - `execjob` persisted JSON and `wslockhistory` SQLite changes must be strictly additive (`ALTER TABLE ... ADD COLUMN` guarded by column-existence check, defaulting to `""` for pre-existing rows) so existing databases upgrade seamlessly and older `0.55.x` readers do not fail.
  - MCP schema wire/catalog byte budgets (`ws-toolgen -check`, `TestToolCatalogTypeScriptSyntax`, `testdata/tools_golden.json`, `testdata/return-shapes/baseline.json`) must remain passing without exceeding existing caps.
- **Keep `it.reason` (lock outcome / guard failure reason) distinct from `it.call_reason` (caller intent):** do not conflate or overwrite lock outcome reasons with caller `reason`.
- **Shipped surface boundary & conciseness:** Follow `ai-docs/manuals/shipped-surface-boundary.md` and `ai-docs/manuals/skill-authoring.md` when updating `agents-plugin-wsflow/rsrc/exec-locked-setup.md` (if applicable) and `ai-docs/manuals/ws-mcp.md`.
- **Host-neutral execution (`(3909)=a`):** Check `ws/config.get` for `exec.lock_profiles` before specifying any remote `profile`; omit `profile` to run `ws/exec.locked` locally when none is configured.
- **Unified test wait criteria (`ai-docs/manuals/testing.md`):** Every new or modified Go test must use `wstestutil.Wait*` / `ShortTimeout*` (no new raw `time.Sleep`, `time.After`, `NewTimer`, or positive-budget `WaitFor`).
- Follow `ai-docs/manuals/ws-mcp.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, and `ai-docs/manuals/testing.md`.

## Phases

### Phase 1: Add Optional `exec.locked` `reason`, Response Hint, and Persist `CallReason`

1. **MCP schema & argument handling (`internal/mcp/`):**
   - Add optional `reason?: string` with concise guidance (`"Why this lock is needed; always pass."`) to `exec.locked` in `agents-plugin-tool/internal/mcp/toolsot/02_execution.d.ts`, and regenerate `tools_generated.go`, `testdata/tools_golden.json`, and `testdata/return-shapes/baseline.json` via `ws-toolgen`.
   - In `internal/mcp/server_exec_locked.go` (and `server_exec_hosted.go`), normalize explicit `reason` (trimming whitespace, collapsing newlines, bounding length) and resolve `LockSpec.CallReason` as explicit `reason` first, falling back to `toolCallReason(ctx)` (`summary`/`toolSummary`/`tool_summary`).
   - Emit a concise additive `hint` in the `exec.locked` response whenever the resolved reason is empty.
2. **Persistence & projection (`internal/execjob/`, `internal/wslockhistory/`, `internal/wslockview/`, `internal/wsdashboard/`):**
   - Persist `CallReason` in `internal/execjob/hosted_lock.go` (remove `json:"-"` and ensure persisted hosted-lock records round-trip `CallReason` safely with retained byte accounting).
   - Add additive `call_reason` persistence to `internal/wslockhistory/` SQLite schema (idempotent upgrade for pre-existing DBs, distinct from lock outcome `reason`) and propagate it through `internal/wslockview/details.go` and `internal/wsdashboard/lock_view.go` so both live timeline/queue entries and historical drawer rows populate `call_reason`.
3. **Documentation & asset parity:**
   - Update `ai-docs/manuals/ws-mcp.md` (and `agents-plugin-wsflow/rsrc/exec-locked-setup.md` if applicable) concisely to document optional `reason` and fallback behavior, and verify `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`.

**Verification:**
- `ws-toolgen -check` (or `go run ./cmd/ws-toolgen -check`) and `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`.
- `go test -race -count=1 ./internal/mcp/... ./internal/execjob/... ./internal/wslockhistory/... ./internal/wslockview/... ./internal/wsdashboard/... ./cmd/ws-toolgen/...` (via `ws/exec.locked`, checking `ws/config.get` for `exec.lock_profiles` and omitting `profile` locally when none is configured).
- Focused tests verifying:
  1. `exec.locked` accepts `reason` in both direct MCP calls and `ws/do` (`strictDoArguments`), prefers explicit `reason` over `toolSummary`, falls back to `toolSummary` when `reason` is omitted, and returns the empty-reason `hint` when neither is supplied.
  2. `execjob` JSON round-trip and `wslockhistory` SQLite upgrade (pre-existing DB without `call_reason` column -> opens cleanly -> inserts and reads `call_reason` without touching lock outcome `reason`).
  3. `wsdashboard/lock_view` exposes `call_reason` for both active/queued locks and persisted history rows.
  4. `TestToolCatalogTypeScriptSyntax`, `TestTestwaitRatchet`, and `GOOS=windows go vet ./...` pass.
