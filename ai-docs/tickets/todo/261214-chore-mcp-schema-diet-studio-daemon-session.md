---
title: "코드 모드 스키마 다이어트 배치 6: 스튜디오·데몬·대시보드·세션 (27개 툴)"
parent: 261214-epic-mcp-schema-diet-and-gap-audit
blocked-by:
  - 261214-feat-mcp-schema-diet-foundation-and-cap-fixes
---

# MCP Schema Diet Batch 6: Studio, Daemon, Dashboard, and Session (27 Tools)

## Background

This is Child 6 of `261214-epic-mcp-schema-diet-and-gap-audit`, covering 4 disjoint Tier 2 schema SoT files (27 tools total, all Tier 2) that contain the worst remaining `> 1,450 B` wire cap violations and duplicated descriptions:
- `agents-plugin-tool/internal/mcp/toolsot/03_studio.d.ts` (10 tools: `studio.*`)
- `agents-plugin-tool/internal/mcp/toolsot/17_daemon.d.ts` (8 tools: `daemon.*`)
- `agents-plugin-tool/internal/mcp/toolsot/10_dashboard.d.ts` (3 tools: `cron`, `dashboard.intake`, `dashboard.inbox_drain`)
- `agents-plugin-tool/internal/mcp/toolsot/13_session.d.ts` (6 tools: `session.{call_user,request_hire,roster,register_user_command,unregister_user_command,list_user_commands}`)

Key baseline defects in these 4 files:
- **Layer 1:** **4 hard `> 1,450 B` wire cap violations** (`daemon.highlight` **5,433 B raw / 5,437 B `wsflow`**, `daemon.ui` **2,604 B**, `studio.capture` **1,850 B**, `daemon.curl` **1,466 B**) plus 7 near-cap tools (`dashboard.intake` 1,430 B, `session.call_user` 1,417 B, `cron` 1,377 B, `session.request_hire` 1,346 B, `daemon.monitor` 1,343 B, `session.register_user_command` 1,369 B, `dashboard.inbox_drain` 1,319 B). `studio.inspect` (`@brief` 229 B) and `studio.unpack` (137 B) duplicate `Description` verbatim and list every return field. `daemon.highlight` `Description` (907 B) re-explains every parameter documented below.
- **Layer 2:** `daemon.highlight.steps` (473 B) repeats every sub-field already documented inline in `steps[]`, and `"For show: ..."` repeats across 11 params; 14 tools declare raw `format?: string`; `session.*` and `dashboard.*` use non-canonical `session_key` wording (`cron` `"Ignored."` and adapter keys are genuinely distinct and stay explicit).
- **Layer 3:** `studio.inspect`, `session.roster`, and `session.list_user_commands` duplicate `@returnsGo` fields in `Description`; `cron` list-mode return elements are untyped `Record<string, unknown>[]`; `cron` and `session.{call_user,register_user_command,unregister_user_command}` have concrete/union TypeScript `ReturnType`s that `returnShapeCoveragePolicy` forbids from carrying `@returnShape`, while `dashboard.inbox_drain` remains eligible.
- **Layer 4:** `cron` omits `add`/`delete` mutual exclusivity; `studio.capture` omits `times_sec` exclusion of `frames`/`start_sec`/`end_sec` and per-`view` cap numbers; `daemon.{dom,ui,screenshot,highlight,monitor}` omit hosted/top-level-lead-only gate; `session.call_user` omits top-level-lead-only gate; inspect `daemon.curl.method` and `session.request_hire.{effort,harness}` handlers before deciding whether they are open strings or closed enums.

## Decisions

Follows cross-child decisions `(60)`–`(69)` recorded in `261214-epic-mcp-schema-diet-and-gap-audit`:
- T0 patch-safe compatibility only (`(63)`).
- Tier 2 `@brief` byte cap: `<= 96 B` (`(68)`).
- Use `@wireOmit` / `@wireDesc` (`(66)`) on `daemon.highlight`, `daemon.ui`, `studio.capture`, `daemon.curl` (and any near-cap tool) so ALL 27 tools fit `<= 1,450 B` on `tools/list` while keeping full parameter docs in `ws/doc`.
- Preserve genuinely distinct `session_key` explanations (`cron` `"Ignored."`, adapter keys on `dashboard.*`) while normalizing pure boilerplate (`"Caller's lead session key."` -> canonical) (`(67)`).

## Constraints

- **Implementation Conventions manuals:** Read `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/ws-mcp.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, and `ai-docs/manuals/testing.md` before editing.
- **Disjoint file ownership:** Edit ONLY `03_studio.d.ts`, `17_daemon.d.ts`, `10_dashboard.d.ts`, and `13_session.d.ts` among `toolsot/*.d.ts` (plus generated/baseline/ratchet test updates).
- **Test pins:** Check `daemon_guide_test.go`, `daemon_ui_sections_test.go`, `dashboard_inbox_test.go`, `live_snapshot_test.go`, `session_call_user_test.go` (`shouldAutoInjectJSONFormat("session.call_user") == true`), `user_commands_test.go`, and `supervisor_alert_test.go`; for `dashboard.inbox_drain` `@returnShape`, update `doc_return_shape_test.go` (`explicitTags != 28` at line 206, `shaped != 92` at line 141). If Go tests change, also check `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` per `ai-docs/manuals/testing.md`.
- **Testing host rule:** Run Go tests on `w5090` via `ws/exec.locked(profile: "w5090", ...)`; never run local `go test` on Windows.

## Phases

### Phase 1: 4-Layer Schema Audit & Cleanup for Studio, Daemon, Dashboard, and Session

1. **Layer 1 (`@brief` & `Description`):**
   - Trim all 27 `@brief` strings to `<= 96 B` (especially `studio.inspect` 229 B, `studio.unpack` 137 B, `studio.preview` 119 B).
   - Remove `Brief`–`Description` duplication, parameter re-explanations (`daemon.highlight`), and `@returnsGo` field re-listings (`studio.inspect`, `session.roster`, `session.list_user_commands`).
   - Slim `dashboard.intake` (955 B) and `dashboard.inbox_drain` (659 B) while preserving adapter contract essentials.
2. **Layer 2 (Inputs & `Common:` folding):**
   - Deduplicate `daemon.highlight.steps` summary prose against its nested item fields and trim repetitive `"For show:"` prefixes.
   - Standardize canonical `format?: "text" | "json"` and normalize boilerplate `session_key` descriptions (keeping `cron` and adapter-specific `session_key` semantics explicit).
   - Verify `@integer` annotations on integer `number` params in `03_studio.d.ts` (`frames`, `trace_steps`).
3. **Layer 3 (`ReturnShape`):**
   - Type `cron` list-mode elements directly in its TypeScript `ReturnType` (replacing `Record<string, unknown>[]`) rather than adding `@returnShape`; for `session.{call_user,register_user_command,unregister_user_command}`, drop `@returnShape` because their concrete TypeScript `ReturnType`s already print all fields and `returnShapeCoveragePolicy` (`doc_return_shape_test.go:182-190`, line 216) forbids tags on concrete/union returns; keep `@returnShape` only for `dashboard.inbox_drain` (`ReturnType: "string"`).
4. **Layer 4 (Missing essentials & `1,450 B` cap):**
   - Bring `daemon.highlight` (5,433 B -> `<= 1,450 B`), `daemon.ui` (2,564 B -> `<= 1,450 B`), `studio.capture` (1,850 B -> `<= 1,450 B`), and `daemon.curl` (1,466 B -> `<= 1,450 B`) cleanly under `1,450 B` on `tools/list` via `@wireOmit`/`@wireDesc` and prose diet while keeping `ws/doc` lossless.
   - Document `cron` `add`/`delete` mutual exclusivity, `studio.capture` `times_sec` exclusion and per-`view` frame caps, `daemon.{dom,ui,screenshot,highlight,monitor}` hosted/top-level-lead-only gate, and `session.call_user` top-level-lead-only gate.
   - Inspect Go handlers for `daemon.curl.method` and `session.request_hire.{effort,harness}`; narrow ONLY if strictly closed-enum validated in Go.
5. **Ratchet & baseline updates:**
   - Remove all 27 tools in these 4 files from the Child 1 ratchet allowlists.
   - Regenerate `tools_generated.go`, `testdata/tools_golden.json`, and `testdata/return-shapes/baseline.json`; verify full `./internal/mcp/... ./cmd/ws-toolgen/...` on `w5090`.

**Verification boundary:**
- `ws-toolgen -check` and `go test ./internal/mcp/... ./cmd/ws-toolgen/...` pass on `w5090` with zero tools from these 4 files left in any ratchet allowlist (and all 4 former `> 1,450 B` cap offenders verified `<= 1,450 B` on `tools/list`); if Go test files are modified, `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` also pass per `ai-docs/manuals/testing.md`.
- `### Result` reports before/after wire bytes, `<tool-catalog>` bytes, and `ws/doc` bytes for these 27 tools.
