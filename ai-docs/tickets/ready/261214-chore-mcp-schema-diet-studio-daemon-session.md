---
title: "코드 모드 스키마 다이어트 배치 6: 스튜디오·데몬·대시보드·세션 (27개 툴)"
parent: 261214-epic-mcp-schema-diet-and-gap-audit
blocked-by:
  - 261214-feat-mcp-schema-diet-foundation-and-cap-fixes
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 179da0d6b2c48018
sage-review-completeness-reviewed: 179da0d6b2c48018
---

# MCP Schema Diet Batch 6: Studio, Daemon, Dashboard, and Session (27 Tools)

## Background

This is Child 6 of `261214-epic-mcp-schema-diet-and-gap-audit`, covering 4 disjoint Tier 2 schema SoT files (27 tools total, all Tier 2) that contain the worst remaining `> 1,450 B` wire cap violations and duplicated descriptions:
- `agents-plugin-tool/internal/mcp/toolsot/03_studio.d.ts` (10 tools: `studio.*`)
- `agents-plugin-tool/internal/mcp/toolsot/17_daemon.d.ts` (8 tools: `daemon.*`)
- `agents-plugin-tool/internal/mcp/toolsot/10_dashboard.d.ts` (3 tools: `cron`, `dashboard.intake`, `dashboard.inbox_drain`)
- `agents-plugin-tool/internal/mcp/toolsot/13_session.d.ts` (6 tools: `session.{call_user,request_hire,roster,register_user_command,unregister_user_command,list_user_commands}`)

Key baseline defects in these 4 files:
- **Layer 1:** **4 hard `> 1,450 B` wire cap violations** (`daemon.highlight` **5,433 B raw / 5,437 B `wsflow`**, `daemon.ui` **2,604 B Go-marshaled / 2,564 B raw**, `studio.capture` **1,850 B**, `daemon.curl` **1,466 B**) plus 7 near-cap tools (`dashboard.intake` 1,430 B, `session.call_user` 1,417 B, `cron` 1,377 B, `session.request_hire` 1,346 B, `daemon.monitor` 1,343 B, `session.register_user_command` 1,369 B, `dashboard.inbox_drain` 1,319 B). `studio.inspect` (`@brief` 229 B, `03_studio.d.ts#L96-L99`) lists return fields in `Description` (259 B) but is not a `Brief`–`Description` duplicate (`tool_ratchet_test.go#L85-L142`); `studio.unpack` (`@brief` 137 B, `03_studio.d.ts#L38-L41`) is a prefix duplicate of `Description` (187 B) and does not list return fields. `daemon.highlight` `Description` (907 B) re-explains every parameter documented below.
- **Layer 2:** `daemon.highlight.steps` (473 B) repeats every sub-field already documented inline in `steps[]`, and `"For show: ..."` repeats across 11 params; 14 tools declare raw `format?: string`; `session.*` and `dashboard.*` use non-canonical `session_key` wording (`cron` `"Ignored."` and adapter keys are genuinely distinct and stay explicit).
- **Layer 3:** `studio.inspect`, `session.roster`, and `session.list_user_commands` duplicate `@returnsGo`/`@returnShape` fields in `Description` (`03_studio.d.ts#L97`, `13_session.d.ts#L79,#L169`); `cron` list-mode return elements are untyped `Record<string, unknown>[]`; `cron` and `session.{call_user,register_user_command,unregister_user_command}` have concrete/union TypeScript `ReturnType`s that `returnShapeCoveragePolicy` forbids from carrying `@returnShape`, while `dashboard.inbox_drain` remains eligible.
- **Layer 4:** `cron` omits `add`/`delete` mutual exclusivity; `studio.capture` omits `times_sec` exclusion of `frames`/`start_sec`/`end_sec` and per-`view` cap numbers; `daemon.{dom,ui,screenshot,highlight,monitor}` omit hosted/top-level-lead-only gate; `session.call_user` already documents `Top-level leads only.` in `Description` (`13_session.d.ts#L5`) and omits it only from `@brief` (`13_session.d.ts#L7`); inspect `daemon.curl.method` and `session.request_hire.{effort,harness}` handlers before deciding whether they are open strings or closed enums.

## Decisions

Follows cross-child decisions `(60)`–`(69)`, `(72)` and `(73)` recorded in `261214-epic-mcp-schema-diet-and-gap-audit`:
- T0 patch-safe compatibility only (`(63)`).
- Tier 2 `@brief` byte cap: `<= 96 B` (`(68)`).
- Use `@wireOmit` / `@wireDesc` (`(66)`) on `daemon.highlight`, `daemon.ui`, `studio.capture`, `daemon.curl` (and any near-cap tool) so ALL 27 tools fit `<= 1,450 B` on `tools/list` while keeping full parameter docs in `ws/doc`.
- Preserve `cron`’s `"Ignored."` and adapter-specific `dashboard.*` keys under (67). Keep adapter tools hidden from agent catalogs and `ws/doc` while preserving `tools/list` and dispatch per (69)/(72).
- (4215) Relocate `daemon.highlight` subfield prose into `steps` and `target` docs. Top-level omission alone leaves 2,375 B, while moving the nested text leaves 1,348 B before wire description text. Rejected: generator changes for nested omission add scope without adding coverage, and a cap exception conflicts with (66).
- (4216) Preserve the 14 string formats under (63). `wantsJSON` (`server_util.go:23-26`), `daemonFormatJSON` (`daemon_guide.go:59-71`) and ignored formats (`studio_tools.go:135-143`) accept values outside the exact enum enforced by `do_tool.go:240-251`. Apply the same compatibility test to integer annotations.
- (4217) Preserve `"Caller's lead session key."` for `session.request_hire`, `roster` and user-command tools under `Parameters:`. Decision (73) and `doc_tool_test.go:1130-1152` exclude this role-bearing wording from canonical folding.
- (4211) Option A supersedes the funding rule in (74). Publish all 29 Tier 1 projections across Batches 3–5 with disjoint `.d.ts` ownership and readable catalog formatting.
- (4224)/(4226) Preserve the working limits in `tool_catalog_test.go` (28,000 B standard lead, 32,500 B full lead, 14,000 B Tier 1 lead and 8,500 B worker Tier 1). Only Batch 7 tightens the cap literals.
- (4225) Require matching accepted inputs in direct Go handlers and `ws/do` preflight before narrowing any type. Keep incompatible types unchanged and document accepted values. Check both the 1,450 B wire limit and all four catalog budgets.
- (4227)/(4228) Target 0 B growth against the same base in every fixture, counting only this batch’s savings. Only standard lead may have a reported residual within its working cap. Require nonpositive deltas in full lead, Tier 1 lead and worker Tier 1. No return projections belong to this batch. Count input changes and the concrete `cron` list return (about +120 B in standard and full lead). Offset that growth with briefs visible to each fixture. Standard lead excludes studio, daemon and user-command tools, so measure its savings separately. The epic estimates leave only 139 B of full-lead margin.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Disjoint file ownership:** Edit ONLY `03_studio.d.ts`, `17_daemon.d.ts`, `10_dashboard.d.ts`, and `13_session.d.ts` among `toolsot/*.d.ts` (plus generated/baseline/ratchet test updates).
- **Test pins:** Check `daemon_guide_test.go`, `daemon_ui_sections_test.go`, `dashboard_inbox_test.go`, `live_snapshot_test.go`, `session_call_user_test.go` (`shouldAutoInjectJSONFormat("session.call_user") == true`), `user_commands_test.go`, and `supervisor_alert_test.go`; for `dashboard.inbox_drain` `@returnShape`, update `doc_return_shape_test.go` (`explicitTags != 28` at line 206, `shaped != 92` at line 141). If Go tests change, also check `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` per `ai-docs/manuals/testing.md`.
- (4229) Before dispatch, require `git merge-base --is-ancestor 6a1c864123 <base>` to succeed on the actual implementation base. The separate cap change landed in `749314b991`.
- **Testing host rule (3909):** Check `exec.lock_profiles` via `ws/config.get` and `local-machine-context.local.md`. Use the configured remote offload profile with `ws/exec.locked` when available. Otherwise omit `profile` for local `ws/exec.locked` on an approved Go host. Do not run local `go test` on Windows.

## Prior Decisions

- 261214-feat-mcp-schema-diet-foundation-and-cap-fixes (2026-12-14, Result (db66e508) - 2026-12-14): "e9cdbacf toolgen @catalogReturn auto | <TS>, @wireDesc, @wireOmit (top-level params only, mutually exclusive with @emptyDescription)" — bearing: constrains
- 261214-epic-mcp-schema-diet-and-gap-audit (2026-12-14, Cross-Child Decisions): "docCommonParameter folds session_key when its TS type is string, its residual schema is empty, and its description is \"\", \"Your ws session key.\", \"Caller's ws session key.\", or \"Session key.\"." — bearing: constrains
- bc6268d7 (2026-12-14, commit): "Enrichment precedence (Decision 66): toolCatalogDetailWith restores entry.DocDescription only when entry.WireDesc != \"\" and the visible description equals entry.WireDesc or namespaceText(entry.WireDesc, ns)" — bearing: constrains
- 261115-feat-ws-session-hire-approval (2026-12-13, Result (7189612eef) - 2026-12-13): "Rail data (server-rendered, presentation only): RailRow.HireOn, HireLock (nested/hired/ended, the same rule as the flag route's refusal) and HirePending come from memory." — bearing: supports

- 261206-feat-ws-doc-go-struct-return-type-codegen (2026-12-06, commit): "Keep ReturnType, brief catalog, overview fields, and ws/do JSON format injection byte-identical; separate additive ReturnShape metadata documents all 87 generic tools." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/mcp/toolsot/{03_studio,17_daemon,10_dashboard,13_session}.d.ts, tools_generated.go, testdata/tools_golden.json, testdata/return-shapes/baseline.json, test files |
| scope.surface | public-interface | tools/list, ws/doc, and tool-catalog Tier 2 schemas for 27 tools in package mcp |
| scope.new_public_symbol | no | edits existing 27 tool definitions and test allowlists/baselines only |
| scope.new_type_contract | yes | concrete cron list elements and dashboard.inbox_drain JSON shape, with integer annotations conditional on handler parity |
| scope.test_surface | existing | updates tool_ratchet_test.go, tool_schema_size_test.go, doc_return_shape_test.go; pins in daemon_guide_test.go, daemon_ui_sections_test.go, dashboard_inbox_test.go, live_snapshot_test.go, session_call_user_test.go, user_commands_test.go, supervisor_alert_test.go |
| complexity.reuse_points | confirmed | @wireOmit and @wireDesc in toolgen/generate.go#L479-L543, docCommonParameter in doc_tool.go#L320, returnShapeCoveragePolicy in doc_return_shape_test.go#L182-L190, ratchet allowlists in tool_ratchet_test.go and tool_schema_size_test.go |
| complexity.side_effect_risk | moderate | regenerates tools_generated.go, tools_golden.json, baseline.json; daemon.highlight nested steps/target descriptions leave a 2,375 B floor above 1,450 B under top-level-only @wireOmit |
| risk.correctness | moderate | daemon.highlight top-level-only @wireOmit floor exceeds 1,450 B; cron list-mode TS fields must match server_cron.go#L139-L145; studio.capture per-view caps must match companion_studio_capture_options.go#L10-L14 |
| risk.fit | moderate | spans 4 toolsot/*.d.ts files plus shared generated fixtures and preserves Child 1 Decision 73 on lead-scoped keys |
| risk.test | moderate | description pins in dashboard_inbox_test.go#L80-L119, live_snapshot_test.go#L413-L423, daemon_guide_test.go#L187-L203, session_call_user_test.go#L256, doc_return_shape_test.go#L141,#L206, rig_studio_code_mode_test.go#L188 |
| risk.security_or_contract | moderate | T0 wire compatibility, preserving lead-authority session_key signals per Decision 73, and adapter-only contract pins on dashboard.intake and dashboard.inbox_drain |

## Phases

### Phase 1: 4-Layer Schema Audit & Cleanup for Studio, Daemon, Dashboard, and Session

1. **Layer 1 (`@brief` & `Description`):**
   - Trim all 27 `@brief` strings to `<= 96 B` (especially `studio.inspect` 229 B, `studio.unpack` 137 B, `studio.preview` 119 B).
   - Remove `Brief`–`Description` duplication, parameter re-explanations (`daemon.highlight`), and `@returnsGo`/`@returnShape` field re-listings (`studio.inspect` at `03_studio.d.ts#L97`, `session.roster` at `13_session.d.ts#L79`, `session.list_user_commands` at `13_session.d.ts#L169`).
   - Slim `dashboard.intake` (955 B) and `dashboard.inbox_drain` (659 B) while preserving adapter contract essentials.
2. **Layer 2 (Inputs & `Common:` folding):**
   - Move all 14 `steps[]` and 4 `target` subfield descriptions into the two parent parameters’ `@wireOmit` prose. Remove the redundant nested comments, retain all field names, constraints, defaults and interactions, and use a nonempty compact `@wireDesc`.
   - Keep the 14 existing `format` strings. Document actual defaults, ignored inputs and case/whitespace behavior. Preserve `cron`, adapter and lead-specific `session_key` wording outside `Common:`.
   - Apply `@integer` to `studio.capture.frames` and `trace_steps` only if fractional inputs are already rejected on every affected path (`studio_tools.go:194,240`, `rig_studio_code_mode_test.go:188`). Check valid and fractional cases via direct calls and `ws/do`.
3. **Layer 3 (`ReturnShape`):**
   - Type `cron` list-mode elements directly in its TypeScript `ReturnType` (replacing `Record<string, unknown>[]`) rather than adding `@returnShape`; for `session.{call_user,register_user_command,unregister_user_command}`, omit `@returnShape` (none currently declared in `13_session.d.ts#L5-L146`) because their concrete TypeScript `ReturnType`s already print all fields and `returnShapeCoveragePolicy` (`doc_return_shape_test.go:182-190`, line 216) forbids tags on concrete/union returns; add `@returnShape` only for `dashboard.inbox_drain` (`ReturnType: "string"`, none currently declared at `10_dashboard.d.ts#L76-L79`).
4. **Layer 4 (Missing essentials & `1,450 B` cap):**
   - Bring `daemon.highlight` (5,433 B raw / 5,437 B `wsflow` -> `<= 1,450 B`), `daemon.ui` (2,604 B Go-marshaled / 2,564 B raw, `tool_schema_size_test.go#L230` -> `<= 1,450 B`), `studio.capture` (1,850 B -> `<= 1,450 B`), and `daemon.curl` (1,466 B -> `<= 1,450 B`) cleanly under `1,450 B` on `tools/list` via `@wireOmit`/`@wireDesc` and prose diet while keeping `ws/doc` lossless.
   - Document `cron` `add`/`delete` mutual exclusivity, `studio.capture` `times_sec` exclusion and per-`view` frame caps, `daemon.{dom,ui,screenshot,highlight,monitor}` hosted/top-level-lead-only gate, and `session.call_user` top-level-lead-only gate in `@brief` (`13_session.d.ts#L5` already documents `Top-level leads only.` in `Description`).
   - Inspect Go handlers for `daemon.curl.method` and `session.request_hire.{effort,harness}`; narrow ONLY if strictly closed-enum validated in Go.
5. **Ratchet & baseline updates:**
   - Remove the allowlisted tools from these 4 files from the Child 1 ratchet allowlists (`tool_ratchet_test.go#L17-L81` has 7 in `briefByteCapAllowlist`, `tool_ratchet_test.go#L85-L142` has 9 in `briefDescDuplicationAllowlist`, `tool_schema_size_test.go#L227-L237` has 4 in `allToolSchemaByteCapAllowlist`).
   - Regenerate `tools_generated.go`, `testdata/tools_golden.json` and `testdata/return-shapes/baseline.json` from the merged declarations at integration. Review fixture diffs, including `conv-board.txt` if affected, and reconcile shared counts and ratchets against the current base.

**Verification boundary:**
- Run `TestToolCatalogTypeScriptSyntax` with `tsc --noEmit` available and `TestToolCatalogTiersAndBudget` for all four (4211) working limits. Record before/after bytes and signed deltas for each fixture, including inputs, returns and briefs. Check (4228) against the base and recheck on integration. Report any residual standard-lead growth against the zero target and verify the other three deltas are nonpositive. Verify accepted and rejected enum examples through both direct calls and `ws/do`, and measure the wire schemas in `ws` and `wsflow`.
- `ws-toolgen -check` and `go test ./internal/mcp/... ./cmd/ws-toolgen/...` pass with zero tools from these 4 files left in any ratchet allowlist (and all 4 former `> 1,450 B` cap offenders verified `<= 1,450 B` on `tools/list`); if Go test files are modified, `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` also pass per `ai-docs/manuals/testing.md`.
- Compare `daemon.highlight` nested schemas before and after with only descriptions excluded. Check all 18 subfield contracts in text and JSON detail, and measure both wire namespaces. Exercise noncanonical formats and lead-specific key placement. Report hidden adapter measurements separately from agent-visible docs.
- `### Result` reports before/after wire bytes, `<tool-catalog>` bytes, and `ws/doc` bytes for these 27 tools.
