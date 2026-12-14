---
title: "exec.locked 선택적 reason 인자·힌트 및 락 이력 SQLite 영속화 복구"
related:
  261214-feat-mcp-schema-diet-foundation-and-cap-fixes: MCP wire and catalog byte cap invariants
  261214-chore-mcp-schema-diet-exec-fs-board-tracker: sibling schema-diet ticket touching 02_execution.d.ts
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 80cf895ce171f0e5
sage-review-completeness-reviewed: 80cf895ce171f0e5
completed: 2026-12-15
---

# Restore Optional `exec.locked` `reason` Argument, Empty-Reason Hint, and SQLite Persistence

## Background

The Locks dashboard (`internal/wsdashboard/assets/dashboard-locks-view.js`) displays `call_reason` (`Execution reason` / `실행 사유`) on active timeline bars, queue rows, tooltips, and the detail inspector drawer, falling back to `"Context (no reason): ..."` / `"컨텍스트 (사유 없음): ..."` whenever `call_reason` is empty.

An earlier implementation on unmerged branch `origin/impl/develop/fe-exec-locked-reason` (tip `726cbacd51`; lock-reason commits `81e5af23c1`, `c746610a2f`, `1ae6a9690e`, `726cbacd51` within `fa620f213b..726cbacd51`, merge-base `12a7e855b3`) added an explicit `reason?: string` parameter, an empty-reason response hint, and SQLite persistence in `execjob` (`hosted_store.go`) and `wslockhistory` (`store.go`), but was never merged into `develop`. Instead, `develop` landed `2673469769` + `1930360690`, which avoided adding a `reason` parameter and populated `LockSpec.CallReason` solely from unadvertised keys (`summary`, `toolSummary`, `tool_summary`) while keeping `CallReason` live-only (`json:"-"` in `agents-plugin-tool/internal/execjob/hosted_lock.go#L21`, in-memory `hostedJob.callReason` in `agents-plugin-tool/internal/execjob/hosted.go#L168`, and absent from `HostedJobRow` in `hosted_types.go#L46-L121`, `SQLiteHostedStore` in `hosted_store.go#L64-L98`, `LockFinish` in `hosted_lock_outcome.go#L20-L31`, and `agents-plugin-tool/internal/wslockhistory/store.go#L36-L73,L127-L169`). As a result, `ws/do` scripts and Claude/Codex callers leave `call_reason` blank on every call, explicitly passing `reason` is rejected (`unknown argument: reason` in `ws/do` via `do_tool.go#L167`, and `unknown arguments: reason` in direct `tools/call` via `tool_arguments.go#L216`), and historical lock records lose caller intent.

## Decisions

- **(4021) Restore optional `reason?: string` (T0), `toolSummary` fallback, empty-reason hint, and SQLite persistence (`(4042)`):**
  - Advertise optional `reason?: string` on `exec.locked` in the MCP schema SoT (`internal/mcp/toolsot/02_execution.d.ts`) with concise 1-line guidance (`"Why this lock is needed; always pass."`), regenerating `tools_generated.go` and golden artifacts within existing schema byte caps.
  - Resolve `LockSpec.CallReason` in `internal/mcp/server_exec_locked.go` (and hosted lock projection in `server_exec_hosted.go`) with precedence: normalized explicit `reason` > existing `toolCallReason(ctx)` (`summary`, `toolSummary`, `tool_summary`).
  - When both explicit `reason` and `toolCallReason(ctx)` are empty, attach a concise additive `hint` in the `exec.locked` tool response instructing the caller to pass `reason`.
  - Persist `CallReason` in `internal/execjob/hosted_lock.go` (removing `json:"-"` / storing in persisted metadata) and in `internal/wslockhistory/` SQLite records, projecting it cleanly through `internal/wslockview/details.go` and `internal/wsdashboard/lock_view.go` for both active/queued locks and historical drawer records.
  - `supersedes 26734697`: Unadvertised `summary`/`toolSummary`/`tool_summary` alone leaves `ws/do` scripts and Claude/Codex callers blank on every call and rejects explicit `reason` with `unknown argument: reason`; adding optional `reason?: string` while keeping `toolCallReason(ctx)` as fallback preserves T0 compatibility and restores caller intent across all callers (`(4021)=a`, `(4042)=ok`).
  - `supersedes 19303606`: Keeping `CallReason` live-only loses caller intent across daemon restarts and in Locks dashboard history drawer rows; additive schema-1 defaulted `call_reason` columns in `exec_jobs` (`hosted_store.go`) and `lock_history` (`wslockhistory/store.go`) preserve T0 compatibility for older `0.55.x` named-column readers/writers while persisting caller intent (`(4021)=a`, `(4042)=ok`).
  - *Rejected:*
    - Making `reason` schema-`required` (breaks existing `0.55.x` callers/scripts and raises compatibility to T3).
    - Keeping `toolSummary` unadvertised without adding `reason` (`ws/do` and Claude/Codex callers continue omitting it and passing `reason` continues failing with `unknown argument: reason`).
- **(4040) Keep `exec.locked` under `toolSchemaByteCap = 1,450 B` by tightening its tool description in `02_execution.d.ts`:**
  - `exec.locked` currently serializes to `1,421 B` on `ws` and `1,425 B` on `wsflow` (`ws/config.get` -> `wsflow/config.get`). Adding `"reason":{"description":"Why this lock is needed; always pass.","type":"string"}` adds `+81 B` (`1,506 B` on `wsflow`), and even omitting the parameter description adds `+27 B` (`1,452 B` > `1,450 B`).
  - Tighten `exec.locked`'s tool-level description in `agents-plugin-tool/internal/mcp/toolsot/02_execution.d.ts#L117` by `>= 56 B` (to `<= 352 B` on `ws` / `<= 356 B` on `wsflow`), preserving `exec.lock_profiles` / `ws/config.get` (`eee7388e`) and all existing parameter constraints, avoiding `<`, `>`, and `&` (`6 B` each under Go `encoding/json` escaping, `tool_schema_size_test.go#L18`), and keeping `@brief` at or below its current `81 B` (`02_execution.d.ts#L119`) so it does not worsen the `<= 80 B` Tier 0/1 ratchet in `261214-feat-mcp-schema-diet-foundation-and-cap-fixes`. This keeps `exec.locked` `<= 1,450 B` on both `ws` and `wsflow`, keeps `"Why this lock is needed; always pass."` directly on `reason` in wire JSON, and lands independently of `261214-feat-mcp-schema-diet-foundation-and-cap-fixes`.
  - *Rejected:*
    - Adding `blocked-by: 261214-feat-mcp-schema-diet-foundation-and-cap-fixes` to depend on `@wireOmit`/`@wireDesc` (`@wireOmit` would hide `reason`'s guidance from direct `tools/list` callers, weakening `(4021)`, and `@wireDesc` still requires the same `>= 56 B` wire trim while unnecessarily delaying this fix behind the schema-diet foundation; `261214-chore-mcp-schema-diet-exec-fs-board-tracker` will later expand full `ws/doc` parameter prose).
    - Omitting the wire description on `reason` (still exceeds `1,450 B` at `1,452 B` on `wsflow` and drops the `(4021)` 1-line guidance for direct callers).
- **(4041) Gate the empty-reason `hint` strictly to the `exec.locked` launch reply path:**
  - Emit the additive empty-reason `hint` line exclusively on the `exec.locked` launch reply path in `callHostedExec` (`agents-plugin-tool/internal/mcp/server_exec_hosted.go#L331`, or via an explicit launch-only parameter/helper), never unconditionally inside shared `formatHostedLock` (`server_exec_locked.go#L193-L237`). `formatHostedLock` is shared with `writeHostedMetaWithStatus` (`server_exec_hosted.go#L674`, used by `exec.stop` and `exec.tail`) and `formatHostedList` (`server_exec_hosted.go#L763`, used for up to 50 rows of `exec.list`), so gating to launch keeps `exec.tail`, `exec.stop`, and `exec.list` free of inapplicable or repeated `pass reason` hints.
  - *Rejected:*
    - Emitting the `hint` inside `formatHostedLock` (mirroring `1ae6a9690e`), which leaks `pass reason` hints into `exec.tail`, `exec.stop`, and every empty-reason or pre-upgrade row of `exec.list`.
- **(4042) Explicitly supersede `26734697` and `19303606` under `(4021)`:**
  - Owner confirmed `(4042)=ok`: Decision `(4021)` explicitly records `supersedes 26734697` (no `reason` argument) and `supersedes 19303606` (live-only `CallReason`, no SQLite schema change), and `## Prior Decisions` updates both entries from `bearing: constrains` to `bearing: superseded`.

## Prior Art

- Unmerged reference branch `origin/impl/develop/fe-exec-locked-reason` (`1ae6a9690e`, `81e5af23c1`, `c746610a2f`, `726cbacd51`) contains the prior `reason?: string`, `normalizeLockedReason`, empty-reason `hint`, `execjob`, and `wslockhistory` persistence design. Adapt and verify against current `develop` (do not blindly cherry-pick stale commits without reconciling current `toolsot` byte caps, `hosted_lock.go`, `lock_view.go`, and `wsdashboard` tests).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/, agents-plugin-wsflow/skills/, agents-plugin-tool/internal/wsdoc/conventions/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Compatibility tier: T0 (transparent, patch-safe on `0.55.x`).**
  - `reason` is optional in `exec.locked` schema and `strictDoArguments` / `precheckToolArguments`; older callers omitting `reason` continue to succeed normally and still benefit from `toolSummary` fallback when present.
  - `execjob` (`exec_jobs` in `hosted_store.go`) and `wslockhistory` (`lock_history` in `store.go`) SQLite changes must keep schema version 1 with strictly additive defaulted columns (`ALTER TABLE ... ADD COLUMN call_reason TEXT NOT NULL DEFAULT ''` guarded by column-existence check, overlaid on `Open` in `wslockhistory` so older baseline rewrites of the `entry` JSON do not lose it) so existing databases upgrade seamlessly and older `0.55.x` named-column readers/writers do not fail or overwrite `call_reason`.
  - MCP schema wire/catalog byte budgets (`ws-toolgen -check`, `TestToolCatalogTypeScriptSyntax`, `testdata/tools_golden.json`, `testdata/return-shapes/baseline.json`) must remain passing without exceeding existing caps.
- **Keep `it.reason` (lock outcome / guard failure reason) distinct from `it.call_reason` (caller intent):** do not conflate or overwrite lock outcome reasons with caller `reason`.
- **Shipped surface boundary & conciseness:** Follow `ai-docs/manuals/shipped-surface-boundary.md` and `ai-docs/manuals/skill-authoring.md` when updating `agents-plugin-wsflow/rsrc/exec-locked-setup.md` (if applicable) and `ai-docs/manuals/ws-mcp.md`.
- **Host-neutral execution (`(3909)=a`):** Check `ws/config.get` for `exec.lock_profiles` before specifying any remote `profile`; omit `profile` to run `ws/exec.locked` locally when none is configured.
- **Unified test wait criteria (`ai-docs/manuals/testing.md`):** Every new or modified Go test must use `wstestutil.Wait*` / `ShortTimeout*` (no new raw `time.Sleep`, `time.After`, `NewTimer`, or positive-budget `WaitFor`).
- Follow `ai-docs/manuals/ws-mcp.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, and `ai-docs/manuals/testing.md`.

## Prior Decisions

- 261214-bug-exec-locked-empty-sync-dirs-guard (2026-12-14, commit): "Review-lite Minor for 261214-bug-exec-locked-empty-sync-dirs-guard: strings.Contains dedupe dropped a worker notice that happened to be a substring of the long stored EmptySyncNotice." — bearing: supports
- 26734697 (2026-12-12, commit): "Reuse existing summary/toolSummary/tool_summary precedence and tool-owned property rules (internal/wslive/toolsummary.go:35-54); do not introduce a new tool argument or repurpose notices." — bearing: superseded (by (4021)/(4042))
- 19303606 (2026-12-12, commit): "Call reason is live-only, separate from Notice, command and terminal reason. No shared SQLite shape or schema change: hosted_store.go:23 schema1, :88-120 named-column UPSERT." — bearing: superseded (by (4021)/(4042))
- b97513a0 (2026-12-11, commit): "Keep lane as the effective pool key so slot assignment and operator actions continue targeting default; requested lane is display metadata only." — bearing: constrains
- 261208-feat-ws-exec-locked-wave2b-remote-hold-sync-probe-and-prune (2026-12-08, commit): "Leaf B3 of 261208-feat-ws-exec-locked-wave2b-remote-hold-sync-probe-and-prune; reuse B2 Control.SyncMode and reserved-path exclusions rather than add a second layout seam." — bearing: supports
- 261207-feat-ws-exec-locked-folder-queue-ssh-and-queue-ui (2026-12-07, commit): "L3a scope of 261207-feat-ws-exec-locked-folder-queue-ssh-and-queue-ui: the holder owns the ws-mcp lock controller; the daemon only projects." — bearing: constrains
- da4a6219 (2026-12-07, commit): "Leaf P3a of 261207-feat-ws-exec-locked-folder-queue-ssh-and-queue-ui: follow the wsalerthistory held-handle SQLite precedent; reject a JSONL ring because bounded whole-list clear and queried snapshots." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/mcp/toolsot/02_execution.d.ts, tools_generated.go, server_exec_locked.go, server_exec_hosted.go, testdata/tools_golden.json, testdata/return-shapes/baseline.json; internal/execjob/hosted_lock.go, hosted_types.go, hosted_store.go, hosted_launch.go, hosted_lock_outcome.go, hosted_retention.go, hosted.go; internal/wslockhistory/store.go; internal/wslockview/details.go; internal/wsdashboard/lock_view.go, lock_history.go; ai-docs/manuals/ws-mcp.md; agents-plugin-wsflow/rsrc/exec-locked-setup.md, manifest.json |
| scope.surface | cross-module | MCP exec.locked schema and reply in internal/mcp plus execjob, wslockhistory, wslockview, and wsdashboard lock timeline and history projection |
| scope.new_public_symbol | yes | HostedJobRow.CallReason, LockFinish.CallReason in internal/execjob; wslockhistory.Entry.CallReason in internal/wslockhistory |
| scope.new_type_contract | yes | Optional reason argument and hint on exec.locked; additive call_reason column on exec_jobs and lock_history; call_reason JSON on wsdashboard history items |
| scope.test_surface | existing | agents-plugin-tool/internal/mcp/server_exec_locked_test.go, tool_schema_size_test.go, tool_golden_test.go, doc_return_shape_test.go; internal/execjob/hosted_lock_test.go, hosted_store_test.go; internal/wslockhistory/store_test.go; internal/wslockview/details_call_reason_test.go; internal/wsdashboard/lock_view_pool_test.go |
| complexity.reuse_points | confirmed | toolCallReason in internal/mcp/tool_call_context.go, LockMeta.CallReason and wslockview.Details.CallReason from 2673469769, hostedStoreAddedColumns in internal/execjob/hosted_store.go, lock_history column migration in internal/wslockhistory/store.go |
| complexity.side_effect_risk | moderate | touches MCP tools/list wire schema at 1,425 B on wsflow against 1,450 B cap, schema-1 additive SQLite columns on exec_jobs and lock_history, and hosted job retained byte accounting |
| risk.correctness | moderate | precedence between explicit reason and toolCallReason, UTF-8 byte bounding and normalization, and distinctness between outcome Reason and caller CallReason |
| risk.fit | moderate | spans internal/mcp, internal/execjob, internal/wslockhistory, internal/wslockview, internal/wsdashboard, and wsflow/docs surfaces |
| risk.test | moderate | 1,450 B wire cap on wsflow requires schema-diet/description reconciliation; SQLite upgrade tests, retention tests, and -race tests across packages |
| risk.security_or_contract | moderate | T0 patch compatibility on exec.locked schema, strictDoArguments/precheckToolArguments parity, and schema-1 additive SQLite upgrades preserving older 0.55.x readers and writers |

## Phases

### Phase 1: Add Optional `exec.locked` `reason`, Response Hint, and Persist `CallReason`

1. **MCP schema & argument handling (`internal/mcp/`):**
   - Add optional `reason?: string` with concise guidance (`"Why this lock is needed; always pass."`) to `exec.locked` in `agents-plugin-tool/internal/mcp/toolsot/02_execution.d.ts` and tighten `exec.locked`'s tool-level description (`02_execution.d.ts#L117`) by `>= 56 B` (to `<= 352 B` on `ws` / `<= 356 B` on `wsflow`, preserving `exec.lock_profiles` / `ws/config.get` and all parameter constraints, avoiding `<`, `>`, `&`, and keeping `@brief` `<= 81 B`) per `(4040)`, regenerate `tools_generated.go` via `go generate ./internal/mcp` (`ws-toolgen -in toolsot -out tools_generated.go`), and regenerate `testdata/tools_golden.json` (`WS_REGEN_TOOLS_GOLDEN=1`) and `testdata/return-shapes/baseline.json` (`WS_REGEN_RETURN_SHAPE_BASELINE=1`) so `TestListedToolSchemasFitByteCap` (`toolSchemaByteCap = 1,450 B`, `tool_schema_size_test.go#L21`) passes on both `ws` and `wsflow`. Update `TestExecLockedSchemaLiteralParameters` (`server_exec_locked_test.go`) to include `"reason"`.
   - In `internal/mcp/server_exec_locked.go` (and `server_exec_hosted.go#L305`), validate explicit `reason` as an optional string, normalize both explicit `reason` and fallback `toolCallReason(ctx)` (`summary`/`toolSummary`/`tool_summary`) via `normalizeLockedReason` (collapsing whitespace/control/format characters to single spaces and bounding to 512 valid UTF-8 bytes), and resolve `LockSpec.CallReason` as normalized explicit `reason` first, falling back to normalized `toolCallReason(ctx)`.
   - Per `(4041)`, emit a concise additive `hint` line exclusively on the `exec.locked` launch reply path in `callHostedExec` (`internal/mcp/server_exec_hosted.go#L331`, or via a launch-only helper/parameter rather than unconditionally inside shared `formatHostedLock`) whenever the resolved `CallReason` is empty, without replacing lock outcome or `lock_notice` and without leaking the hint into `exec.tail`, `exec.stop`, or `exec.list`.
2. **Persistence & projection (`internal/execjob/`, `internal/wslockhistory/`, `internal/wslockview/`, `internal/wsdashboard/`):**
   - Persist `CallReason` across `internal/execjob/` (`hosted_lock.go#L21` removing `json:"-"`, `HostedJobRow.CallReason` in `hosted_types.go#L46`, retiring the obsolete live-only `hostedJob.callReason` field in `hosted.go#L168`, additive `call_reason` column in `SQLiteHostedStore` in `hosted_store.go#L64-L98,L270-L380`, `hosted_launch.go#L187-L196`, `LockFinish.CallReason` in `hosted_lock_outcome.go#L20,L99`, `syncLockJobs` in `hosted_lock.go#L258`, and `residentJobMetadataBytes` in `hosted_retention.go#L27-L45`) so hosted-lock SQLite records round-trip `CallReason` safely with retained byte accounting.
   - Add additive `call_reason` persistence to `internal/wslockhistory/store.go` (`Entry.CallReason` with `json:"call_reason,omitempty"`, schema-1 additive defaulted `call_reason TEXT NOT NULL DEFAULT ''` column in `CREATE TABLE`, idempotent `ALTER TABLE` upgrade for pre-existing DBs, `SELECT` column overlay on `Open`, named-column upsert, 512-byte UTF-8 bound in `normalize`, and sticky preservation in `merge`, distinct from lock outcome `Entry.Reason`), wire `f.CallReason` in `internal/wsdashboard/lock_history.go#L105-L109` (`RecordLockFinished`) and `e.CallReason` in `internal/wsdashboard/lock_view.go#L486-L492` (`internal/wslockview/details.go#L11,L34` and `lock_view.go#L105,L334` already project `CallReason` for active/queued entries) so both live timeline/queue entries and historical drawer rows populate `call_reason`.
3. **Documentation & asset parity:**
   - Update `ai-docs/manuals/ws-mcp.md` (and `agents-plugin-wsflow/rsrc/exec-locked-setup.md` plus `agents-plugin-wsflow/rsrc/manifest.json` if applicable) concisely to document optional `reason` and fallback behavior, and verify `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`.

**Verification:**
- `go run ./cmd/ws-toolgen -in internal/mcp/toolsot -out internal/mcp/tools_generated.go -check` (from `agents-plugin-tool/`) and `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`.
- `go test -race -count=1 ./internal/mcp/... ./internal/execjob/... ./internal/wslockhistory/... ./internal/wslockview/... ./internal/wsdashboard/... ./internal/wstestutil/... ./cmd/ws-toolgen/...` (via `ws/exec.locked`, checking `ws/config.get` for `exec.lock_profiles` and omitting `profile` locally when none is configured).
- Focused tests verifying:
  1. `exec.locked` accepts `reason` in both direct MCP calls and `ws/do` (`strictDoArguments`), prefers explicit `reason` over `toolSummary`, falls back to `toolSummary` when `reason` is omitted, returns the empty-reason `hint` on the `exec.locked` launch reply when neither is supplied, and does NOT emit that `hint` on `exec.tail`, `exec.stop`, or `exec.list` replies.
  2. `execjob` SQLite round-trip (`SQLiteHostedStore` in `hosted_store.go`, plus `LockSpec` JSON marshaling) and `wslockhistory` SQLite upgrade (pre-existing DB without `call_reason` column -> opens cleanly -> inserts and reads `call_reason` without touching lock outcome `reason`).
  3. `wsdashboard/lock_view` exposes `call_reason` for both active/queued locks and persisted history rows.
  4. `TestToolCatalogTypeScriptSyntax`, `TestTestwaitRatchet` (`./internal/wstestutil/...`), and `GOOS=windows go vet ./...` pass.

### Result (27813fa8be) - 2026-12-15

Implemented across three commits on `impl/develop/vowed-strum-dwarf` (`e27ad95394..27813fa8be`), preserving T0 patch compatibility on `0.55.x`:

- **Leaf 1 (`2eb2a213ae`, `internal/wslockhistory/`):** Added `Entry.CallReason` (`json:"call_reason,omitempty"`), schema-1 additive `call_reason TEXT NOT NULL DEFAULT ''` column in `CREATE TABLE` and `PRAGMA table_info`-guarded `ALTER TABLE` migration (keeping `PRAGMA user_version=1`), `Open` `SELECT` overlay after `json.Unmarshal` so older `0.55.x` baseline rewrites preserve `call_reason`, named-column upsert in `Record`, 512-byte valid UTF-8 bound in `normalize`, sticky first-non-empty `merge` independent of outcome `Reason`, and unit/migration/baseline-writer tests.
- **Leaf 2 (`f86665b710`, `internal/execjob/`):** Tagged `LockSpec.CallReason` with `json:"call_reason,omitempty"` (removing `json:"-"`), added `HostedJobRow.CallReason` and `LockFinish.CallReason`, retired obsolete live-only `hostedJob.callReason`, added schema-1 additive `call_reason` (51st column) to `SQLiteHostedStore` (`hostedStoreAddedColumns`, `hostedStoreColumns`, `hostedStorePut`, `scanHostedRow`, `put`), wired `hosted_launch.go` / `syncLockJobs` / `lockFinish`, charged `len(r.CallReason)` in `residentJobMetadataBytes`, and added store migration, JSON/SQLite restore, and `LockFinish` tests.
- **Leaf 3 (`27813fa8be`, `internal/mcp/`, `internal/wsdashboard/`, docs & wsflow assets):**
  - Added optional `reason?: string` (`"Why this lock is needed; always pass."`, `required: ["session_key"]`) to `exec.locked` in `toolsot/02_execution.d.ts` and tightened `exec.locked`'s tool description per `(4040)` (`ws`: `1,446 B`, `wsflow`: `1,450 B`, both `<= 1,450 B` `toolSchemaByteCap`, `@brief` unchanged at `81 B`); regenerated `tools_generated.go`, `testdata/tools_golden.json`, and `testdata/return-shapes/baseline.json`.
  - Added `normalizeLockedReason` (invalid UTF-8 strip, whitespace/control/Unicode `Cf` collapse, 512-byte valid UTF-8 bound), optional string validation in `lockedLaunchSpec`, and precedence `normalized explicit reason > normalized toolCallReason(ctx)` in `lockWithCallReason`.
  - Gated additive empty-reason `hint: pass reason with a brief explanation of why this job needs the lock.` strictly to `formatHostedLaunchView` in `callHostedExec` per `(4041)`, keeping shared `formatHostedLock`, `exec.tail`, `exec.stop`, `exec.list`, and unlocked `exec.shell`/`exec.run` free of the hint while preserving `lock_outcome` and `lock_notice`.
  - Wired `f.CallReason` in `wsdashboard.Daemon.RecordLockFinished` and `e.CallReason` in `locksViewWithHistory` (distinct from `LockHistoryFields.Reason`), updated `ai-docs/manuals/ws-mcp.md` and downstream-neutral `agents-plugin-wsflow/rsrc/exec-locked-setup.md` (plus regenerated `rsrc/manifest.json`), and added focused MCP (`server_exec_locked_test.go`, `tool_call_context_test.go`) and `wsdashboard` (`lock_call_reason_test.go`) tests.

**Verification & Reviews:**
- `go run ./cmd/ws-toolgen -in internal/mcp/toolsot -out internal/mcp/tools_generated.go -check` — PASS (exit 0).
- `env -u WS_MCP_NAMESPACE GOOS=windows go vet ./...` — PASS (exit 0, 0 warnings).
- `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` — PASS (exit 0).
- `python3 -m unittest discover agents-plugin-wsflow/tests` — PASS (`Ran 251 tests, OK (skipped=5)`).
- `go test -race -count=1 -timeout 20m ./internal/wslockhistory/... ./internal/execjob/... ./internal/wslockview/... ./internal/wstestutil/... ./cmd/ws-toolgen/...` (via local `ws/exec.locked`, `exec_marry-bobbed-tank`) — PASS (all 5 packages including `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`).
- `go test -race -count=1 -run '^(TestListedToolSchemasFitByteCap|TestToolCatalogTypeScriptSyntax|TestToolsGolden|TestDocReturnShape|TestExecLocked|TestToolCallReason|TestDoTool)' ./internal/mcp` (`exec_vegan-maturing-refinance`) — PASS (14.77s). Full `./internal/mcp/... -race -count=1 -timeout 60m` (`exec_hardhat-seminar-freebee`) had zero data races and zero logic failures across `internal/mcp` + `internal/mcp/toolgen` (only `TestWatermarkLandedMergeHandoffMatrix` hit a macOS arm64 TSan runtime `CHECK failed: tsan_rtl.cpp:94` after 47m; standalone `go test -race -count=1 -run '^TestWatermarkLandedMergeHandoffMatrix$' ./internal/mcp` passed 15/15 subtests in 8.33s).
- `go test -race -count=1 -timeout 15m -run '^(TestLock|TestExecHUDLock)' ./internal/wsdashboard/...` (via local `ws/exec.locked`, `exec_opt-pellet-vocation`) — PASS (112.78s). Unfiltered `./internal/wsdashboard/... -race` (`exec_chitchat-chair-crablike`) hit only pre-existing unrelated companion test races (`f.d.config` mutated concurrently with `loadLockProfiles`), load timeouts, and process-table churn.
- Independent read-only reviews (`e27ad95394..27813fa8be`): `code-review-lite` (`3c63c686-01-findings.md`) — clean (Remaining: none); `code-review-performance:medium` (`0ffcfbe7-01-findings.md`) — clean (Remaining: none).

