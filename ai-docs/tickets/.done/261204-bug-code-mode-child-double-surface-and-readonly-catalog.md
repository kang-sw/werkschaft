---
title: "코드모드 자식 세션 이중 툴 노출 · 읽기 전용 카탈로그 과다 광고 · ws/do 에러/문서 드리프트 수정"
related:
  261203-feat-mcp-ws-do-dsl-and-code-mode: origin of opt-in mcp.code_mode Tier-0 pruning, worker catalog rendering, and ws/do static validation
  261203-feat-mcp-ts-sot-codegen-and-ws-doc: origin of TS SoT 04_config.d.ts @brief generation and ws/doc discovery
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 4b21ccf14e114683
sage-review-completeness-reviewed: 4b21ccf14e114683
completed: 2026-12-04
---

# Fix code-mode child double-surface, read-only catalog over-advertisement, and ws/do error/doc drift

## Background

Live dogfooding of opt-in `mcp.code_mode.<harness>=on` surfaced three P0/P1
defects across worker tool discovery, read-only catalog/doc parity, and
`ws/do` diagnostics/documentation:

1. **[P0] Child session double-surface bug (`scope:session` and `scope:repo`
   with child root).**
   - `RenderWorkerToolCatalog` (`agents-plugin-tool/internal/mcp/hosted_render.go:130-146`)
     calls `s.codeModeEnabledForKey(key)`, which walks `policy_parent.json` via
     `sessionStore.getOverride` -> `walkLineage`
     (`agents-plugin-tool/internal/mcp/session_auth.go:618-666`) and injects
     `<tool-catalog>` into the worker prompt.
   - Meanwhile, live worker `tools/list`
     (`agents-plugin-tool/internal/mcp/server.go:479`) calls
     `s.codeModeEnabled()` -> `s.resolveCodeMode(s.hostedSessionKey())`
     (`agents-plugin-tool/internal/mcp/code_mode.go:7-21`).
   - On spawned worker connections, `WS_HOSTED_SESSION_KEY` is stripped
     (`DropHarnessSessionEnv` in `agents-plugin-tool/internal/mcp/process_env.go:564-568`)
     and only `WS_MCP_AGENT_SESSION_KEY`
     (`agents-plugin-tool/internal/wsagent/runner_process.go:316`) is set.
   - Unlike `connectionDescriptorWithError()`
     (`agents-plugin-tool/internal/mcp/tool_aliases.go:109-113`),
     `codeModeEnabled()` and `applyCodeModeSurfacePiggyback()`
     (`agents-plugin-tool/internal/mcp/code_mode_catalog.go:287-289`) do not
     fall back to `s.getenv(wsagent.EnvAgentSessionKey)`. `resolveCodeMode("")`
     skips worker session lineage and the recorded root, but can still resolve
     enabled repo/global configuration through the connection root; failure is
     conditional (`agents-plugin-tool/internal/mcp/code_mode.go#L24-L31`,
     `agents-plugin-tool/internal/mcp/server_config.go#L78-L85`,
     `agents-plugin-tool/internal/mcp/config_registry.go#L241-L256`). When it
     resolves off, the worker allowlist remains unpruned (defined in
     `agents-plugin-tool/internal/wsagent/builtin.go#L68-L76` and
     `agents-plugin-tool/internal/wsagent/builtin.go#L152-L163`; marked
     `antigravity/alwaysLoad: true` on AgY via
     `agents-plugin-tool/internal/wsagent/agy.go:75` and
     `agents-plugin-tool/internal/mcp/server_inventory.go:397-408`) exposed
     alongside `<tool-catalog>` across all worker-capable harnesses (AgY,
     Codex, Claude, Werk, Pi-RPC).
2. **[P1] Read-only worker `<tool-catalog>` and `ws/doc` over-advertisement.**
   - `ws/do` inner preflight/dispatch
     (`agents-plugin-tool/internal/mcp/server_dispatch.go:167-169`) refuses any
     tool outside `wsagent.ChildSafeWSTools` when `s.readOnlyAuthority()` is
     true.
   - Neither `codeModeVisibleTools`
     (`agents-plugin-tool/internal/mcp/code_mode_catalog.go:160-220`) nor
     `handleDoc` (`agents-plugin-tool/internal/mcp/doc_tool.go:65`, which
     currently reads `callDiscoveryTools` directly) enforces
     `ChildSafeWSTools` under `readOnlyAuthority()`, so `agenda.set` and
     `playbook.render` (which are outside `readOnlyRefusedTool` in
     `permission_gate.go:24-32`) are advertised in `<tool-catalog>` and `ws/doc`
     despite `ws/do` refusing them. (`callDiscoveryTools` at
     `server_inventory.go:419-445` also backs `ws/call` listing/schema and
     `workflow_manual`'s `"Callable ws tools"` index when `mcp.code_mode` is
     off, where `ws/call` execution at `server_dispatch.go:107-111` does not
     set `opts.doInner`.)
   - In addition, `workerByToken` (`code_mode_catalog.go:189-192`,
     `server_inventory.go:458-460`) bypasses `isLeadOnlyTool` whenever
     `WS_MCP_PI_TOKEN`/`WS_MCP_PI_ENDPOINT` are present. On live read-only
     workers (which receive `AgentWSTools` + forwarding token via
     `runner_process.go:313-329`), and in `RenderWorkerToolCatalog` when
     `hostedRenderEnv` (`agents-plugin-tool/cmd/ws-mcp/agent_mcp.go:144`)
     inherits ambient `WS_MCP_PI_TOKEN`/`WS_MCP_PI_ENDPOINT` that neither
     `DropHarnessSessionEnv` (`process_env.go:565`) nor `hostedRenderServer`
     (`hosted_render.go:56-60`) strips, non-`ChildSafeWSTools` `agent.*` tools
     (`agent.spawn`, `agent.spawn_batch`, `agent.interrupt`, `agent.list`,
     `agent.collection_release`, `agent.tiers`) leak into `<tool-catalog>` and
     `ws/doc`.
3. **[P1] `ws/do` static-validation duplicate `L1:` output and `config.tune`
   `@brief` drift.**
   - `wsdo/validate.go:113-119` formats `validationError(ds)` by joining
     `L<n>: <msg>`, and `wsdo/run.go:31,53-60` passes both that `result.Err`
     and `result.StaticDiagnostics` to `FormatError`
     (`agents-plugin-tool/internal/wsdo/format.go:43-58`), emitting
     `error: L1: ...` followed by a duplicate `L1 ...` line from the
     `diagnostics` loop.
   - `agents-plugin-tool/internal/mcp/toolsot/04_config.d.ts:31` (generated to
     `agents-plugin-tool/internal/mcp/tools_generated.go:1033`) carries
     `@brief Inspect or change a supported setting at its permitted scope. Omitted value inspects; pass structured objects directly.`,
     contradicting its own wire description (`04_config.d.ts:29` /
     `tools_generated.go:315`), `handleConfigTune`
     (`agents-plugin-tool/internal/mcp/server_dispatch_config.go#L53-L286`), and
     the pinned contract in `TestConfigTuneRejectsNonStringValueForStringKeys`
     (`agents-plugin-tool/internal/mcp/config_tune_value_type_test.go:45-48,94-97`).

## Decisions

- **(2196)=b — Split and fix the 3 P0/P1 live dogfood bugs first before
  v2/default-on changes.** Confirmed owner policy decision. Fix the three
  live dogfood defects on the existing opt-in `mcp.code_mode` surface as one
  bounded Track A bug ticket without changing default-on posture, code-mode v2
  architecture, or `ChildSafeWSTools` membership.
  Compatibility Tier: **T0** across all 3 items
  (`ai-docs/manuals/release-compatibility.md:60-88`):
  - Item 1 restores opt-in Tier-0 worker discovery pruning and surface-hash key
    lookup without changing wire tool schemas, arguments, `/mcp` hello, or
    on-disk state (tool-list refresh preserving compatible calls is T0,
    `release-compatibility.md:83-88`).
  - Item 2 aligns read-only `<tool-catalog>`/`ws/doc` visibility with existing
    `ws/do` `ChildSafeWSTools` authority enforcement and strips ambient worker
    env vars in render/daemon servers (authority-based hiding/refusal with
    schemas and stored data unchanged is T0, `release-compatibility.md:88`).
  - Item 3 deduplicates static validation error text and fixes a drifted
    `@brief` docstring with zero schema, argument, or wire-behavior change (T0).
- **(2223) — Shared `connectionSessionKey()` helper for code-mode resolution
  and surface piggyback.** Introduce `(s *Server) connectionSessionKey() string`
  returning `s.hostedSessionKey()` when non-empty, else
  `s.getenv(wsagent.EnvAgentSessionKey)` (matching
  `connectionDescriptorWithError`, `tool_aliases.go:109-113`). Use it in
  `codeModeEnabled()` (`code_mode.go:14`), `codeModeEnabledForKey()`
  (`code_mode.go:35`, so a worker's own key reuses its connection latch), and
  `applyCodeModeSurfacePiggyback()` (`code_mode_catalog.go:287-289`, when
  `key == ""`). Keep `hostedSessionKey()` and `hostedSessionEntry()` strictly
  hosted-lead-only (`server_exec_cutover.go:53-61`), preserving
  `wsagent.EnvAgentSessionKey`'s non-escalating contract
  (`wsagent/mcp_session.go:48-50`).
  Rejected: falling back inside `hostedSessionKey()` itself — that helper gates
  hosted-lead bindings (`hostedSessionEntry`, Rig Studio, companion roles, user
  commands) and widening it would grant workers lead-bound capabilities.
- **(2224) — Single-source-of-truth `readOnlyChildSafeRefusal(name)` across
  `ws/do`, `<tool-catalog>`, and `ws/doc`, leaving `ChildSafeWSTools`
  unchanged.** Extract `(s *Server) readOnlyChildSafeRefusal(name string) string`
  returning `name + ": permission denied: read-only ws/do calls require ChildSafeWSTools"`
  when `s.readOnlyAuthority() && !slices.Contains(wsagent.ChildSafeWSTools, name)`
  (and `""` otherwise). Apply it exclusively to code-mode and `ws/doc` surfaces
  per `(2228)=a`: `server_dispatch.go` (`opts.doInner`), `codeModeVisibleTools`
  (`code_mode_catalog.go`), and `handleDoc` (`doc_tool.go`) via a shared
  `codeModeDiscoveryTools` wrapper over `callDiscoveryTools`. Keep
  `wsagent.ChildSafeWSTools` (`wsagent/builtin.go:83-123`) unchanged:
  `todo.*` remains permitted (out of scope; `ws/do` permits them today) and
  `agent.spawn_playbook` (`wsagent/builtin.go:108-110`) remains in
  `ChildSafeWSTools` (excluded in `RenderWorkerToolCatalog` where
  `workerForwards()` is false, and aligned with `ChildSafeWSTools` on live
  forwarding read-only workers where spawn authority is capped at read-only).
  Rejected: widening `readOnlyRefusedTool` in `permission_gate.go` (would break
  direct non-`ws/do` worker token calls such as `agent.list` pinned in
  `TestAgentChildGetsATokenAndItsAuthority`, `wsagent/agent_prompt_test.go:113-139`),
  or duplicating a hand-maintained deny list in catalog/discovery code.
- **(2225) — Strip `WS_MCP_PI_TOKEN`, `WS_MCP_PI_ENDPOINT`, and
  `WS_MCP_AGENT_SESSION_KEY` in `hostedRenderServer` and
  `DropHarnessSessionEnv`.** Extend the strip lists in both
  `hostedRenderServer` (`hosted_render.go:56-60`) and `DropHarnessSessionEnv`
  (`process_env.go:564-568`) to remove `wsagent.EnvPiToken`,
  `wsagent.EnvPiEndpoint`, and `wsagent.EnvAgentSessionKey`. This prevents
  ambient worker forwarding credentials or an ambient worker session key from
  leaking from `os.Environ()` into daemon-hosted renders (`agent_mcp.go:144`)
  or into `hostedRenderServer`'s `connectionSessionKey()`/`workerForwards()`.
  Because `hostedRenderServer` never forwards (`workerForwards() == false`) and
  `isLeadOnlyTool` includes all `agent.*` (`server_inventory.go:37-39`), a
  token-forwarding worker's initial prompt render (`RenderWorkerToolCatalog`)
  deliberately omits `agent.*` (matching today's non-forwarding
  `hostedRenderEnv`), whereas the live forwarding connection admits its
  authorized `agent.*` tools (`agent.spawn_playbook` for read-only workers;
  `applyCodeModeSurfacePiggyback` initializes `lastSurfaceHash` silently on the
  first response when `previous == ""`).
  Rejected: stripping only inside `cmd/ws-mcp/agent_mcp.go`'s
  `hostedRenderEnv` — direct `RenderWorkerToolCatalog`/`RenderLeadManual`
  callers and daemon startup would remain exposed.
- **(2226) — Deduplicate static-validation `FormatError` header in `wsdo.Run`
  while preserving `Validate()` and direct `FormatError()` contracts.** In
  `wsdo/run.go` (`defer` at `:25-35`), when
  `result.StaticRefused && len(result.StaticDiagnostics) > 0`, pass a concise
  non-duplicating summary error
  (`fmt.Errorf("static validation failed (%d issue(s))", len(result.StaticDiagnostics))`)
  to `FormatError` while emitting each per-line `Diagnostic` once via
  `FormatError`'s `diagnostics` loop (`L<n> <msg>`). Preserve `Validate()`
  returning `validationError(ds)` (`wsdo/validate.go:113-119`) for direct
  `Validate()` callers, keep `result.Err` / `result.PrimaryErr` populated, and
  keep `FormatError` honoring any explicit `err` passed by direct callers (so
  `TestFormatErrorDetails` in `wsdo/format_test.go:58-63` stays valid).
  Rejected: unconditionally discarding `err` inside `FormatError` whenever
  `len(diagnostics) > 0` — that breaks direct callers and
  `TestFormatErrorDetails`, which explicitly passes a distinct primary error
  alongside a `Diagnostic`.
- **(2227) — Correct `config.tune` `@brief` in TS SoT to write-only while
  retaining structured-object guidance, and regenerate.** Update
  `agents-plugin-tool/internal/mcp/toolsot/04_config.d.ts:31` `@brief` to
  replace only the drifted `"Omitted value inspects"` claim with write/reset
  semantics pointing inspection to `config.get`/`config.list` while keeping
  `"pass structured objects directly"` (e.g., `"Write or reset a supported setting at its permitted scope (use config.get/config.list to inspect); pass structured objects directly."`),
  then run `go generate ./internal/mcp/...` to update
  `agents-plugin-tool/internal/mcp/tools_generated.go`.
  Rejected: implementing inspect-on-omitted-value in `handleConfigTune` —
  contradicts `TestConfigTuneRejectsNonStringValueForStringKeys`
  (`config_tune_value_type_test.go:45-48,94-97`) and duplicates
  `config.get`/`config.list`.
- **(2228)=a — Scope `readOnlyChildSafeRefusal` to code-mode and `ws/doc`
  surfaces only, leaving `callDiscoveryTools` (`ws/call` and `workflow_manual`
  call-index) untouched.** Confirmed owner policy decision. Add a shared
  `(s *Server) codeModeDiscoveryTools(key string, entry sessionEntry, found bool) []map[string]any`
  wrapper over `s.callDiscoveryTools(key, entry, found)` that filters out tools
  where `s.readOnlyChildSafeRefusal(canonical) != ""`, call it from `handleDoc`
  (`doc_tool.go:65`), apply `readOnlyChildSafeRefusal` in `codeModeVisibleTools`
  (`code_mode_catalog.go`) alongside `server_dispatch.go`'s `opts.doInner`, and
  re-scope `TestCodeModeCatalogAuthorityParity`
  (`code_mode_catalog_test.go:315-336`) to compare `codeModeVisibleTools`
  against `codeModeDiscoveryTools`. Leave `callDiscoveryTools`
  (`server_inventory.go:419-445`) unchanged so `ws/call` name listing
  (`server_dispatch.go:334-340`), `ws/call` schema-only inspection
  (`server_dispatch.go:257-268`), and `workflow_manual`'s `"Callable ws tools"`
  index (`workflow_manual.go:841-852`, used when `mcp.code_mode` is off) retain
  exact parity with non-`doInner` `ws/call` execution
  (`server_dispatch.go:107-111`).
  Rejected: (b) also enforcing `readOnlyChildSafeRefusal` on read-only `ws/call`
  execution (alters read-only `ws/call` runtime behavior even when
  `mcp.code_mode=off`); (c) filtering inside `callDiscoveryTools` while leaving
  `ws/call` execution unchanged (creates discovery/execution mismatch on
  code-mode-off surfaces).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **No `ChildSafeWSTools` membership changes:** keep `todo.*` and
  `agent.spawn_playbook` in `wsagent.ChildSafeWSTools` unchanged; parity with
  `ChildSafeWSTools` is the invariant.
- **No hosted-lead privilege escalation:** `EnvAgentSessionKey` must remain
  non-authoritative for hosted-lead gates (`hostedSessionKey()`,
  `hostedSessionEntry()`, Rig Studio, companion roles, user commands).
- **No default-on or code-mode v2 changes:** `mcp.code_mode` remains opt-in
  (`off` by default); out of scope for this ticket.
- **Go build/test execution:** per worker notes (`remote-build-w5090`,
  `w5090-worker-verification-policy-20261202`), run Go tests and
  `go generate` on `w5090` via `D:/sys_lock.sh remote w5090 parallel-run` (or
  generate cleanly and verify zero generated drift).

## Prior Decisions

- 261203-feat-mcp-ws-do-dsl-and-code-mode (2026-12-04, Resolution): "pure-Go Goja ws/do sandbox + AST validator + shared dispatch/security parity + observability, opt-in mcp.code_mode" — bearing: supports
- 261203-feat-mcp-ts-sot-codegen-and-ws-doc (2026-12-04, commit): "Establishes pure-Go TypeScript declaration SoT for all 156+1 tools" — bearing: supports
- 1a2e8685 (2026-12-04, commit): "Latch configuration rather than rereading it on each tools/list so disk edits cannot mutate the live connection." — bearing: constrains
- 75e575d9 (2026-12-04, commit): "Keep catalog_hash scoped to rendered Tier 1 text and surface_hash scoped to authorized Tier 2 names" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | MCP discovery/render/env/doc files, wsdo/run.go, toolsot/04_config.d.ts, tools_generated.go, and tests under agents-plugin-tool/ |
| scope.surface | cross-module | internal/mcp, internal/wsagent environment contract, internal/wsdo, cmd/ws-mcp |
| scope.new_public_symbol | no | Proposed connectionSessionKey, readOnlyChildSafeRefusal, and codeModeDiscoveryTools methods are unexported |
| scope.new_type_contract | no | Existing tool schemas, arguments, and persisted state are explicitly preserved |
| scope.test_surface | existing | internal/mcp/code_mode_test.go, code_mode_catalog_test.go, doc_tool_test.go; cmd/ws-mcp/worker_tool_catalog_test.go; internal/wsdo/run_test.go and format_test.go |
| complexity.reuse_points | confirmed | Read ChildSafeWSTools, connectionDescriptorWithError, hostedRenderServer, callDiscoveryTools, handleDoc, codeModeVisibleTools, FormatError |
| complexity.side_effect_risk | moderate | Shared env stripping affects renders and daemon startup; connection identity changes config resolution |
| risk.correctness | moderate | Scope resolution, connection latching, and diagnostic contracts must remain consistent |
| risk.fit | moderate | Catalog projection and runtime gates must agree while preserving hosted-lead authority |
| risk.test | moderate | Existing parity test compares two discovery paths; regressions must independently pin runtime enforcement and ambient env behavior |
| risk.security_or_contract | high | Forwarding tokens and session keys cross read-only and hosted-lead authority boundaries |

## Phases

### Phase 1: Fix code-mode child double-surface, read-only catalog/doc parity, and ws/do error/doc drift

Implement all three T0 fixes and regression tests as one cohesive change:

1. **Worker connection session key fallback for code-mode (`code_mode.go`,
   `code_mode_catalog.go`):**
   - Add `(s *Server) connectionSessionKey() string` returning
     `s.hostedSessionKey()` if non-empty, else
     `s.getenv(wsagent.EnvAgentSessionKey)`.
   - Use `s.connectionSessionKey()` in `codeModeEnabled()`,
     `codeModeEnabledForKey()`, and `applyCodeModeSurfacePiggyback()` when
     `key == ""`.
   - Add regression tests in `agents-plugin-tool/internal/mcp/code_mode_test.go`
     covering worker `tools/list` with `WS_MCP_AGENT_SESSION_KEY` set and
     `WS_HOSTED_SESSION_KEY` unset for both `ScopeSession` (inherited via
     `MintChild`/`MintPlaybookChild` `policy_parent.json`) and `ScopeRepo`
     across worker-capable harnesses (`agy`, `claude`, `codex`, `werk`),
     asserting Tier-0 pruning (no leaked Tier 1/2 tools), AgY
     `antigravity/alwaysLoad` only on the pruned Tier-0 set, and
     catalog/surface-hash consistency (`RenderWorkerToolCatalog` vs live
     connection) scoped to non-forwarding / agent-free allowlists (since a
     token-forwarding worker's prompt render deliberately omits `agent.*`
     while the live forwarding connection admits authorized `agent.*`).

2. **Read-only `ChildSafeWSTools` parity on code-mode/`ws/doc` surfaces &
   ambient worker env stripping (`permission_gate.go`, `server_dispatch.go`,
   `code_mode_catalog.go`, `server_inventory.go`, `doc_tool.go`,
   `hosted_render.go`, `process_env.go`):**
   - Add `(s *Server) readOnlyChildSafeRefusal(name string) string` checking
     `s.readOnlyAuthority() && !slices.Contains(wsagent.ChildSafeWSTools, name)`.
   - Apply it in `server_dispatch.go` (`opts.doInner`) and
     `codeModeVisibleTools` (`code_mode_catalog.go`).
   - Add `(s *Server) codeModeDiscoveryTools(key string, entry sessionEntry, found bool) []map[string]any`
     (in `server_inventory.go` beside `callDiscoveryTools`) wrapping
     `s.callDiscoveryTools(key, entry, found)` and dropping tools where
     `s.readOnlyChildSafeRefusal(canonical) != ""`; call
     `s.codeModeDiscoveryTools` from `handleDoc` (`doc_tool.go:65`). Keep
     `callDiscoveryTools` itself untouched so `ws/call` name listing
     (`server_dispatch.go:334-340`), `ws/call` schema-only lookup
     (`server_dispatch.go:257-268`), and `workflow_manual`'s `"Callable ws tools"`
     index (`workflow_manual.go:841-852`) stay unaffected.
   - Strip `wsagent.EnvPiToken`, `wsagent.EnvPiEndpoint`, and
     `wsagent.EnvAgentSessionKey` in `hostedRenderServer` (`hosted_render.go`)
     and `DropHarnessSessionEnv` (`process_env.go`).
   - Add regression tests in
     `agents-plugin-tool/internal/mcp/code_mode_catalog_test.go` and
     `agents-plugin-tool/cmd/ws-mcp/worker_tool_catalog_test.go` using full
     `wsagent.AgentWSTools` + `wsagent.PermissionReadOnly` (including with
     ambient `WS_MCP_PI_TOKEN`/`WS_MCP_PI_ENDPOINT` set in env) asserting:
     - `RenderWorkerToolCatalog` excludes all `agent.*` tools (including when
       ambient `WS_MCP_PI_TOKEN`/`WS_MCP_PI_ENDPOINT` are set in env),
       `agenda.set`, and `playbook.render`.
     - Live read-only worker `<tool-catalog>` (`codeModeVisibleTools`) and
       `ws/doc` (`handleDoc` / `codeModeDiscoveryTools`) exclude `agent.spawn`,
       `agent.spawn_batch`, `agent.interrupt`, `agent.list`,
       `agent.collection_release`, `agent.tiers`, `agenda.set`, and
       `playbook.render`, matching `ws/do` runtime enforcement.
     - `TestCodeModeCatalogAuthorityParity` (`code_mode_catalog_test.go:315-336`)
       is re-scoped to compare `codeModeVisibleTools` against
       `codeModeDiscoveryTools` and passes for both `full` and `read-only`
       across `roleLead`, `roleDelegate`, `roleLeaf`.
     - Non-code-mode `callDiscoveryTools` (backing `ws/call` and
       `workflow_manual` call-index when `mcp.code_mode=off`) still preserves
       non-`ChildSafeWSTools` read-only tools such as `agenda.set` and
       `playbook.render`.

3. **`ws/do` static-validation error deduplication & `config.tune` `@brief`
   regeneration (`wsdo/run.go`, `wsdo/format_test.go` or `wsdo/run_test.go`,
   `mcp/toolsot/04_config.d.ts`, `mcp/tools_generated.go`):**
   - In `agents-plugin-tool/internal/wsdo/run.go`, when
     `result.StaticRefused && len(result.StaticDiagnostics) > 0`, pass a
     non-duplicating summary header error
     (`fmt.Errorf("static validation failed (%d issue(s))", len(result.StaticDiagnostics))`)
     to `FormatError` so each diagnostic line (`L<n> <msg>`) is emitted once
     while `Validate()` and direct `FormatError()` callers retain their
     existing behavior.
   - Add unit test in `agents-plugin-tool/internal/wsdo/` asserting single-line
     diagnostic emission (no duplicate `L1:` / `L1` pair) for single and
     multi-diagnostic static refusals while `TestFormatErrorDetails` continues
     to pass.
   - Update `@brief` on `config.tune` in
     `agents-plugin-tool/internal/mcp/toolsot/04_config.d.ts` to accurately
     state write/reset-only semantics (directing inspection to
     `config.get`/`config.list`) while retaining `"pass structured objects directly"`,
     and run `go generate ./internal/mcp/...` to
     regenerate `agents-plugin-tool/internal/mcp/tools_generated.go`.

#### Verification

- Targeted Go tests on `w5090`:
  - `go test ./internal/mcp/... -run 'TestCodeMode|TestWorkerToolCatalog|TestConfigTune|TestDo|TestDoc|TestDropHarnessSessionEnv'`
  - `go test ./internal/wsdo/...`
  - `go test ./cmd/ws-mcp/... -run 'TestWorkerToolCatalog'`
  - `go test ./internal/wsagent/... -run 'TestAgentChildGetsATokenAndItsAuthority|TestAgy|TestCodex'`
- Codegen cleanliness check:
  - `go generate ./internal/mcp/...` followed by `git diff --exit-code agents-plugin-tool/internal/mcp/tools_generated.go` (after committing or inspecting generated diff) and running the TS SoT drift test in `./internal/mcp/...`.
- Final gate on `w5090`:
  - `go test -race ./internal/wsdo/... ./internal/mcp/... ./cmd/ws-mcp/...`


### Result (f1ed8ab8e) - 2026-12-04

Phase 1 completed on `impl/develop/growl-ended-cold`, based on
`6087d8db13d29d46b410c0badb0bc909cc605ad3`. Implementation:
`f1ed8ab8e1e11a143dd2ce4107df7aa6cc035b5e`; catalog-budget correction:
`81be3771615a1f376483c9902297fe1329ece3e8`.

- Added configuration/discovery-only `connectionSessionKey()` at all three
  specified sites. Hosted lead authority helpers remain unchanged.
- Shared `readOnlyChildSafeRefusal` across ws/do, the live catalog, and ws/doc,
  with canonical-name filtering in `codeModeDiscoveryTools`.
  `callDiscoveryTools` and `ChildSafeWSTools` membership remain unchanged.
- Scrubbed all three ambient worker variables at both render and daemon
  startup boundaries.
- Preserved original static errors and direct formatter behavior while
  emitting each static diagnostic once. Corrected and regenerated the
  `config.tune` brief.
- Tests cover both child mint paths, session/repo scopes across agy, claude,
  codex, and werk, Tier-0 pruning/alwaysLoad metadata, prompt/live catalog and
  surface hashes, own-key latching, read-only runtime/discovery parity with
  ambient forwarding credentials, safe-tool preservation, and diagnostic
  deduplication.

Decisions:
- Kept the ticket's T0 boundaries and opt-in posture; no schema or persisted
  shape changed. No structural deviations.
- Shortened the corrected brief from 132 to 119 bytes after the final race
  gate found a 28806-byte full-lead catalog against its existing 28800-byte
  budget. Kept all required guidance and the unchanged budget/test contract.
  The corrected full-lead catalog is 28793 bytes.
- Diagnosed and removed two unused imports left by the gate extraction
  before the implementation commit. The later catalog-budget failure had a
  distinct root cause and was corrected once.

Verification (all Go tests and Windows vet ran on w5090 through
`D:/sys_lock.sh remote w5090 parallel-run` with the worktree synchronized
inside the slot; `WS_MCP_NAMESPACE` unset):

1. Targeted batch, exec `exec_daylight-valley-putt`; exact command/output
   summaries below. Each of these gates exited 0:

   ```text
   go test -count=1 ./internal/mcp/... -run "TestCodeMode|TestWorkerToolCatalog|TestConfigTune|TestDo|TestDoc|TestDropHarnessSessionEnv|TestToolsGeneratedFreshness"
   ok  github.com/kang-sw/devenv/internal/mcp 7.215s
   ok  github.com/kang-sw/devenv/internal/mcp/toolgen 0.004s [no tests to run]

   go test -count=1 ./internal/wsdo/...
   ok  github.com/kang-sw/devenv/internal/wsdo 1.982s

   go test -count=1 ./cmd/ws-mcp/... -run "TestWorkerToolCatalog"
   ok  github.com/kang-sw/devenv/cmd/ws-mcp 0.126s

   go test -count=1 ./internal/wsagent/... -run "TestAgentChildGetsATokenAndItsAuthority|TestAgy|TestCodex"
   ok  github.com/kang-sw/devenv/internal/wsagent 19.528s

   go test -short -count=1 ./internal/wstestutil
   ok  github.com/kang-sw/devenv/internal/wstestutil 4.061s
   ```

2. Final corrected-input batch, exec `exec_nimbly-affront-rubbing`, remote
   job `c656dd28b0e84f7da276323526260965`; complete batch exit 0:

   ```text
   go test -race -count=1 ./internal/mcp/... -run "TestToolCatalog|TestToolsGeneratedFreshness|TestCodeMode|TestConfigTune"
   ok  github.com/kang-sw/devenv/internal/mcp 16.105s
   ok  github.com/kang-sw/devenv/internal/mcp/toolgen 1.015s [no tests to run]

   go test -race -count=1 ./internal/wsdo/... ./internal/mcp/... ./cmd/ws-mcp/... -skip "^TestPlaybookPrintWsflowProductModeFiltersHiddenGuidance$"
   ok  github.com/kang-sw/devenv/internal/wsdo 5.018s
   ok  github.com/kang-sw/devenv/internal/mcp 526.948s
   ok  github.com/kang-sw/devenv/internal/mcp/toolgen 1.268s
   ok  github.com/kang-sw/devenv/cmd/ws-mcp 366.041s

   GOOS=windows CGO_ENABLED=0 go vet ./...
   [no output; exit 0]
   ```

3. Local source generation only (no local Go tests):
   `go generate ./internal/mcp/...` under the local sys-lock succeeded.
   Before the brief-budget correction, regeneration followed by
   `git diff --exit-code -- agents-plugin-tool/internal/mcp/tools_generated.go`
   produced no diff. Regeneration of the corrected brief succeeded; the
   final `TestToolsGeneratedFreshness` passed on those committed bytes.
   `git diff --check` passed. All 16 implementation files passed a byte-level
   LF check: `LF check: 16 files; CR-containing: []`.
   Remote frontend/package embed preparation succeeded.

Independent review:
- Fresh `code-review-lite` delegate `id:mondaywrigglyblatancychowtime`
  computed and reviewed
  `6087d8db13d29d46b410c0badb0bc909cc605ad3..f1ed8ab8e1e11a143dd2ce4107df7aa6cc035b5e`.
- Read its complete artifact:
  `C:/Users/user/.cache/ws@kang-sw-devenv/proj/de04b4ac@bea3fc17/review-paths/b056eb98-01-findings.md`.
  No Critical or Important findings; remaining: none.
- Per the one-pass lite allocation, no second review followed the two-file,
  13-byte brief correction. Its generated freshness, catalog budget, affected
  race suites, and Windows vet all passed afterward.

Unresolved / baseline:
- Confirmed the owner-identified pre-existing
  `TestPlaybookPrintWsflowProductModeFiltersHiddenGuidance` failure separately
  in exec `exec_darkening-paddling-anemia`:
  `playbook_render_test.go:243: prefer-subagent off: wsflow playbook output contains bare ws namespace notation`.
  It was the only failure in that MCP selector. Its unrelated playbook source
  was untouched; the final full race gate explicitly skips only that test.
- Ticket acquisition was recorded pending because origin was unreachable;
  no ownership override was used.
- The read-only contract auditor reported that ws `git_status` said clean
  while native porcelain showed the worker's owned changes. The lead was
  notified; this tool-reporting surprise was not diagnosed in this code-mode
  fix. Native porcelain was authoritative.

Omitted: local Go tests (owner prohibition); second independent review
(one-pass lite allocation); the confirmed baseline test in the final race gate;
visual comparison (no linked approved visual reference); merge, push, and release
(explicitly retained for the lead). No in-scope work remains.
