---
title: "코드 모드 스키마 다이어트 배치 6: 스튜디오·데몬·대시보드·세션 (27개 툴)"
parent: 261214-epic-mcp-schema-diet-and-gap-audit
blocked-by:
  - 261214-feat-mcp-schema-diet-foundation-and-cap-fixes
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 179da0d6b2c48018
sage-review-completeness-reviewed: 179da0d6b2c48018
completed: 2026-12-16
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

### Result (e8c255fc86) - 2026-12-16

All 27 Tier 2 tools now meet both wire limits. The largest brief is 83 B.
The largest schema is daemon.highlight at 1,440 B in wsflow. Removed all
Batch 6 exceptions from the brief, duplication and schema ratchets. All 18
nested highlight fields retain their schemas and have guidance on the two
parent parameters in both text and JSON detail. Dashboard adapters stay hidden.

**Compatibility (T0).** Paths below are relative to `agents-plugin-tool/internal/mcp/`.

- Old callers' accepted inputs still work. The only input type changes are
  capture frames and trace_steps. The direct handler already rejects fractions
  (`studio_tools.go:194,240`) and Code Mode enforces integers in
  `do_tool.go:216–227`. Direct and ws/do cases cover valid and fractional
  inputs, view values and caps, times_sec conflicts and noncanonical formats.
- Kept 14 open format strings for normalization, ignored values and handler
  defaults (`server_util.go:23–26`, `daemon_guide.go:59–71`,
  `studio_tools.go:135–143`). HTTP method and hire settings remain open
  (`../wsdashboard/daemon_curl.go:174–188`, `session_hire.go:203–224`).
  Verified lead and adapter key wording and cron's ignored key in Parameters.
- Old and new clients receive the same payloads. Only the cron list type
  changes, describing the existing fields in `server_cron.go:132–148`.
  Inbox JSON detail follows `dashboard_inbox.go:24–46,98–127` and retains
  its string return. Code Mode format injection is unchanged (`do_tool.go:59–73`).
  Updated the actual base's 100 shaped tools and 36 explicit tags to 101 and
  37 respectively. No stored data changes or recovery steps.

**Catalog bytes against d0c04d60de**

| Fixture | Before | After | Delta | Inputs | Returns | Briefs | Limit |
|---|---:|---:|---:|---:|---:|---:|---:|
| Standard lead | 21,818 | 21,867 | +49 | 0 | +120 | -71 | 28,000 |
| Full lead | 29,882 | 29,577 | -305 | 0 | +120 | -425 | 32,500 |
| Tier 1 lead | 11,748 | 11,748 | 0 | 0 | 0 | 0 | 14,000 |
| Worker Tier 1 | 6,924 | 6,924 | 0 | 0 | 0 | 0 | 8,500 |

Only standard lead retains growth under (4228). Its visible briefs offset
71 of the 120 bytes for the concrete cron list type. Rendering the 27
definitions together with RenderBriefCatalog for measurement gives
7,830 → 7,060 B (-770). The following table sums Go-marshaled definitions
without list framing and measures ws/doc text using formatDocDetail.
Adapter rows measure internal detail only. Input signature excludes the
return type. Across all 175 definitions ws is 155,412 → 149,603 B and
wsflow is 155,616 → 149,819 B.

| Tool | Wire ws | Wire wsflow | Text detail | Brief | Input signature | Return type |
|---|---:|---:|---:|---:|---:|---:|
| studio.std_list | 297 → 461 (+164) | 297 → 461 (+164) | 470 → 718 (+248) | 101 → 42 (-59) | 5 → 5 (+0) | 25 → 25 (+0) |
| studio.std_read | 316 → 311 (-5) | 316 → 311 (-5) | 266 → 296 (+30) | 94 → 34 (-60) | 26 → 26 (+0) | 6 → 6 (+0) |
| studio.unpack | 960 → 1017 (+57) | 960 → 1017 (+57) | 1130 → 1281 (+151) | 137 → 65 (-72) | 87 → 87 (+0) | 23 → 23 (+0) |
| studio.materialize | 694 → 604 (-90) | 694 → 604 (-90) | 1002 → 904 (-98) | 94 → 58 (-36) | 58 → 58 (+0) | 23 → 23 (+0) |
| studio.inspect | 423 → 526 (+103) | 423 → 526 (+103) | 2765 → 2732 (-33) | 229 → 52 (-177) | 5 → 5 (+0) | 23 → 23 (+0) |
| studio.preview | 739 → 927 (+188) | 739 → 927 (+188) | 2085 → 2375 (+290) | 119 → 73 (-46) | 126 → 126 (+0) | 23 → 23 (+0) |
| studio.file_delete | 283 → 283 (+0) | 283 → 283 (+0) | 256 → 303 (+47) | 46 → 46 (+0) | 27 → 27 (+0) | 6 → 6 (+0) |
| studio.file_rename | 534 → 552 (+18) | 534 → 552 (+18) | 593 → 605 (+12) | 77 → 71 (-6) | 60 → 60 (+0) | 6 → 6 (+0) |
| studio.capture | 1850 → 1365 (-485) | 1850 → 1369 (-481) | 2542 → 2766 (+224) | 85 → 83 (-2) | 276 → 276 (+0) | 23 → 23 (+0) |
| studio.view_attachment | 422 → 358 (-64) | 422 → 358 (-64) | 556 → 485 (-71) | 62 → 55 (-7) | 27 → 27 (+0) | 23 → 23 (+0) |
| cron | 1377 → 1434 (+57) | 1377 → 1434 (+57) | 1586 → 1822 (+236) | 48 → 30 (-18) | 112 → 112 (+0) | 77 → 197 (+120) |
| session.call_user | 1417 → 1304 (-113) | 1417 → 1304 (-113) | 1666 → 1575 (-91) | 16 → 38 (+22) | 190 → 190 (+0) | 101 → 101 (+0) |
| session.request_hire | 1346 → 1388 (+42) | 1346 → 1388 (+42) | 1493 → 1541 (+48) | 94 → 52 (-42) | 122 → 122 (+0) | 23 → 23 (+0) |
| session.roster | 665 → 805 (+140) | 665 → 805 (+140) | 928 → 1046 (+118) | 48 → 28 (-20) | 5 → 5 (+0) | 25 → 25 (+0) |
| session.register_user_command | 1369 → 1400 (+31) | 1369 → 1400 (+31) | 1451 → 1474 (+23) | 116 → 60 (-56) | 110 → 110 (+0) | 48 → 48 (+0) |
| session.unregister_user_command | 555 → 614 (+59) | 555 → 614 (+59) | 519 → 665 (+146) | 77 → 38 (-39) | 25 → 25 (+0) | 30 → 30 (+0) |
| session.list_user_commands | 622 → 633 (+11) | 622 → 633 (+11) | 1018 → 1073 (+55) | 37 → 31 (-6) | 5 → 5 (+0) | 51 → 51 (+0) |
| daemon.curl | 1466 → 1146 (-320) | 1466 → 1150 (-316) | 1817 → 1636 (-181) | 85 → 67 (-18) | 141 → 141 (+0) | 23 → 23 (+0) |
| daemon.tabs | 328 → 355 (+27) | 328 → 355 (+27) | 657 → 638 (-19) | 87 → 41 (-46) | 5 → 5 (+0) | 23 → 23 (+0) |
| daemon.dom | 1144 → 1130 (-14) | 1144 → 1130 (-14) | 2196 → 2156 (-40) | 94 → 68 (-26) | 127 → 127 (+0) | 23 → 23 (+0) |
| daemon.ui | 2604 → 1377 (-1227) | 2604 → 1381 (-1223) | 3421 → 3435 (+14) | 44 → 39 (-5) | 738 → 738 (+0) | 23 → 23 (+0) |
| daemon.screenshot | 870 → 763 (-107) | 870 → 763 (-107) | 2054 → 1918 (-136) | 90 → 61 (-29) | 31 → 31 (+0) | 23 → 23 (+0) |
| daemon.request_permission | 1000 → 989 (-11) | 1000 → 989 (-11) | 1304 → 1247 (-57) | 101 → 55 (-46) | 78 → 78 (+0) | 23 → 23 (+0) |
| daemon.highlight | 5433 → 1436 (-3997) | 5437 → 1440 (-3997) | 6908 → 5499 (-1409) | 94 → 55 (-39) | 764 → 764 (+0) | 23 → 23 (+0) |
| daemon.monitor | 1343 → 1371 (+28) | 1343 → 1371 (+28) | 2172 → 2190 (+18) | 102 → 58 (-44) | 285 → 285 (+0) | 23 → 23 (+0) |
| Agent tools (25) | 28057 → 22549 (-5508) | 28061 → 22565 (-5496) | 40855 → 40380 (-475) | 2177 → 1300 (-877) | 3435 → 3435 (+0) | 720 → 840 (+120) |
| dashboard.intake | 1430 → 1319 (-111) | 1430 → 1319 (-111) | 1467 → 1387 (-80) | 35 → 30 (-5) | 70 → 70 (+0) | 6 → 6 (+0) |
| dashboard.inbox_drain | 1319 → 1129 (-190) | 1327 → 1137 (-190) | 1300 → 1648 (+348) | 45 → 37 (-8) | 62 → 62 (+0) | 6 → 6 (+0) |
| Hidden adapters (2) | 2749 → 2448 (-301) | 2757 → 2456 (-301) | 2767 → 3035 (+268) | 80 → 67 (-13) | 132 → 132 (+0) | 12 → 12 (+0) |
| All 27 | 30806 → 24997 (-5809) | 30818 → 25021 (-5797) | 43622 → 43415 (-207) | 2257 → 1367 (-890) | 3567 → 3567 (+0) | 732 → 852 (+120) |

**Verification and review**

- `go test -count=1 -timeout 40m -json ./internal/mcp/... ./cmd/ws-toolgen/...`
  passed on the final tree with 6,490 passes including subtests, 11 platform
  or opt-in fixture skips, and 0 warnings. The default 10-minute deadline
  expired on a previous run.
- Focused `go test -short -race -count=1` passed all 19 tests, including
  catalog TypeScript syntax, transport parity, visibility, shape bindings,
  board flattening and wire limits. No skips or warnings.
- `ws-toolgen -check`, `tsc --noEmit -p toolsot/tsconfig.json`,
  `TestTestwaitRatchet`, `TestWindowsTestStaticGuards` and `git diff --check`
  passed. Fixture comparisons against the base found no changes outside the
  27 tools. Removing descriptions left identical nested highlight schemas.
  Only cron's return type changed. The board fixture stayed unchanged.

Full review covered d0c04d60de..9a90b720b2 and the repair
9a90b720b2..22558f9d9f. Restored discovery terms in searchable descriptions,
clarified the roster's last tool call and caller-supplied timestamp order,
and added 17 role-specific search checks. The post-Round 2 correction
22558f9d9f..e8c255fc86 restored five additional queries for topic, discussion,
approval, subagents and opt-in. All five failed before the correction, and all
22 pass after it. The two-round review ended at 22558f9d9f.
Temporary probes verified fractional
preflight before any host call, object versus string results, and a populated
mixed inbox response against its declared shape.
