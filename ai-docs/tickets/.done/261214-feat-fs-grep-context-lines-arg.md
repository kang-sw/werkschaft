---
title: "ws/fs.grep에 context_lines 인자(rg -C 규약) 추가"
related:
  261214-chore-mcp-schema-diet-exec-fs-board-tracker: sibling schema-diet ticket touching 02_execution.d.ts
  261214-epic-mcp-schema-diet-and-gap-audit: MCP wire schema byte cap ratchet
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 8a905fe488461d81
sage-review-completeness-reviewed: 8a905fe488461d81
completed: 2026-12-15
---

# Add `context_lines` Argument (`rg -C` Convention) to `ws/fs.grep`

## Background

Callers migrating from shell `rg -C N` or using `ws/exec.tail`'s `context_lines` parameter (`agents-plugin-tool/internal/mcp/toolsot/02_execution.d.ts#L199`, `server_exec_hosted.go#L113-L127`) routinely pass `context_lines` to `ws/fs.grep`, which currently only declares `before` and `after` (`02_execution.d.ts#L307-L309`). Because `precheckToolArguments` (`tool_arguments.go#L84-L172`) and `strictDoArguments` (`do_tool.go#L136-L198`, `server_dispatch.go#L327`) validate closed top-level schemas against `tools_generated.go`, passing `context_lines` to `ws/fs.grep` fails before reaching the handler (`unknown argument: context_lines` in `ws/do` or `unknown arguments: context_lines` in direct MCP calls).

Adding optional `context_lines?: int` to `ws/fs.grep` following the standard `rg -C` / `grep -C` explicit-override convention removes this dogfood friction while preserving full backward compatibility for existing callers.

## Decisions

- **(4048)=a Add optional `context_lines?: int` to `ws/fs.grep`:**
  - Declare `context_lines?: int` on `ws.fs.grep` in `agents-plugin-tool/internal/mcp/toolsot/02_execution.d.ts` (matching `ws/exec.tail`'s `context_lines` naming at `02_execution.d.ts#L199`), regenerate `tools_generated.go`, and update schema goldens/baselines.
  - *Rejected:* Adding a hidden handler-only alias (`handlerOwnedArguments` in `tool_arguments.go#L31-L42`), which would leave `context_lines` undiscoverable in `tools/list`, `<tool-catalog>`, and `ws/doc`, and rejected by `strictDoArguments` in `ws/do`.
- **(4204)=a Follow `rg -C` / `grep -C` explicit-override semantics (`before` / `after` presence-aware):**
  - `context_lines` sets the default context line count for both `before` and `after`, while an explicitly supplied `before` or `after` key in `args`—including explicit `before: 0` or `after: 0`—overrides only its respective side:
    - Parse `context_lines` via `exactIntegerArgument(args, "context_lines", 0)` (`server_util.go#L255-L277`), rejecting non-integers (including floats, strings, booleans, and explicit `null`) with `"context_lines must be an integer"` in the handler (reached via direct MCP; `ws/do` refuses these earlier in `strictDoArguments` preflight).
    - Add `"context_lines"` to the `advanced` gate slice in `callFS` (`server_fs.go#L161`) so `fs.grep` calls passing `context_lines` without any other advanced argument enter `fsGrepWithOptions` rather than falling through to legacy `fsGrep` (`server_fs.go#L167-L170`).
    - Resolve `o.before` and `o.after` using key presence (`_, hasBefore := args["before"]`, `_, hasAfter := args["after"]`): use the parsed `context_lines` value as fallback for `exactIntegerArgument` (or assign `o.before = ctxLines` when `!hasBefore` and `o.after = ctxLines` when `!hasAfter`) so explicit `before: 0` or `after: 0` is never overwritten by a positive `context_lines`.
  - *Rejected:* Only applying `context_lines` when `o.before == 0` / `o.after == 0` (breaks `rg -C 3 -B 0` / explicit `before: 0` override) or letting `context_lines` overwrite `before`/`after` unconditionally.
- **Range clamping consistency (`0..20`) with `fs.grep`'s `before` / `after`:**
  - Clamp `context_lines` to `0..20` consistently with `fs.grep`'s `before` and `after` (`server_fs.go#L1551-L1552`, `02_execution.d.ts#L307-L309`: `"Content lines; clamped 0..20."`): clamp resolved `context_lines` (and independently `o.before` / `o.after`) with `max(0, min(..., 20))`. Note that clamping `context_lines` before applying it as fallback for omitted `before`/`after` ensures `context_lines: -1` + `before: 2` yields `before=2, after=0`, and `context_lines: 25` yields `before=20, after=20`, matching `before`/`after` behavior while still rejecting non-integers via `exactIntegerArgument`.
  - *Alternative noted:* `ws/exec.tail` (`server_exec_hosted.go#L120-L121`) errors on `< 0 || > 20`; keeping `fs.grep` consistent with its own `before`/`after` `0..20` clamp avoids asymmetric behavior within `fs.grep` between `context_lines: 25` and `before: 25, after: 25`.
- **Schema byte cap budget (`allToolSchemaByteCapAllowlist["fs.grep"] = 2512`):**
  - `toolSchemaByteCap` is `1450` B (`tool_schema_size_test.go#L21`), and `fs.grep` currently sits on the shrinking allowlist ceiling at `2512` B (`tool_schema_size_test.go#L232`). `evaluateShrinkingCeilingRatchet` (`tool_ratchet_test.go#L159-L178`) fails both if `fs.grep` grows above `2512` B on either `ws` or `wsflow`, and if it shrinks below `2512` B without lowering the allowlist ceiling to match.
  - Adding `context_lines` in `02_execution.d.ts` MUST NOT raise `allToolSchemaByteCapAllowlist["fs.grep"]` above `2512` B: keep the `fs.grep` wire definition `<= 2512` B on both `ws` and `wsflow` (even a bare `"context_lines":{"type":"integer"}` adds ~35 B, so other `fs.grep` wire text must shrink — e.g., fold the duplicated `"Content lines; clamped 0..20."` text on `before`/`after` into the `context_lines` description, or tighten the tool-level description; measure on both `ws` and `wsflow` before choosing; use `@wireDesc` or minor wire prose tightening on `fs.grep` without touching `format`'s `"Direct MCP: JSON text; ws/do: object."` pin in `server_fs_json_test.go#L359`, or `@wireOmit` on `context_lines` if needed—preferring a short wire description if wire prose trim fits cleanly), and lower `allToolSchemaByteCapAllowlist["fs.grep"]` to the new measured max size if `< 2512` B (or remove the entry if `<= 1450` B).
  - `261214-chore-mcp-schema-diet-exec-fs-board-tracker` may lower this same ceiling; whichever ticket lands second re-measures `fs.grep` against the then-current ceiling.
- **(3909)=a Host-neutral verification:**
  - Never hardcode machine-local `exec.lock_profiles` names in tickets or verification commands; check `ws/config.get` for `exec.lock_profiles` at run time and omit `profile` to run locally when none is configured.

## Compatibility

- **Compatibility tier: T0 (transparent, patch-safe on `develop` / `0.55.x`).**
  - Evidence per `ai-docs/manuals/release-compatibility.md#L62,L76-L79,L93-L97,L106`:
    - `context_lines` is an additive optional integer parameter (`context_lines?: int`, absent from `required` in `02_execution.d.ts#L295-L323` and `tools_generated.go#L280`).
    - Existing callers omitting `context_lines` hit the unchanged `advanced` check (`server_fs.go#L160-L170`), unchanged defaults (`before=0, after=0, offset=0, limit=fsGrepMaxMatches` at `server_fs.go#L180-L190`), and unchanged precheck/dispatch paths (`tool_arguments.go#L84-L172`, `do_tool.go#L136-L198`, `server_dispatch.go#L324-L332,#L653`).
    - No persistent store, config manifest, tracker event, or `/mcp` hello surface is modified.
    - Note for new callers targeting older servers: as documented in `release-compatibility.md#L76-L79,#L93-L97`, precheck on older binaries refuses undeclared top-level arguments without executing the handler.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`) — `02_execution.d.ts` descriptions and Go error strings ship to downstream projects and must contain no devenv-only references.
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`) — maintain `toolsot/*.d.ts` SoT -> `go generate ./internal/mcp` -> `tools_generated.go` freshness (`tool_catalog_test.go#L140-L152`) and preserve `ReturnType: "string"` / non-auto-JSON parity for `fs.grep` in `ws/do` (`do_tool.go#L60-L64`, `server_fs_json_test.go#L345-L365`).
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`) — T0 additive optional parameter contract; preserve all existing `fs.grep` wire/dispatch behavior when `context_lines` is omitted.
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`) — no additional file I/O or per-line allocation overhead on `fs.grep` beyond existing `o.before`/`o.after` buffering (`server_fs.go#L1659-L1691`).
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`) — every new or modified Go test must comply with `rule.unified-test-wait-criteria` (`TestTestwaitRatchet`, no raw sleeps/timers/positive-budget `WaitFor`) and OS/CI-parity guards (`TestWindowsTestStaticGuards`).
- **Schema ratchets & golden fixtures:** Keep `TestAllToolSchemasFitByteCapRatchet` (`tool_schema_size_test.go#L283-L310`, `fs.grep <= 2512 B` ceiling never raised), `TestToolBriefByteCapRatchet`, `TestToolsGoldenParity` (`tool_golden_test.go#L21-L57`), and `TestDocReturnShapePreservesExistingSurfaces` (`doc_return_shape_test.go#L51-L144`) green after intentional fixture regeneration.

## Prior Decisions

- 261214-feat-ws-do-internal-ceiling-and-outer-scratch-spill (2026-12-14, commit): "Inner (CallBudget present) paths bypass the direct bounding helpers entirely (TruncateDiffResult, FormatJSONBounded/FormatTextBounded, boundedUserCommands, wsweb MaxOutputBytes default) and size-..." — bearing: constrains
- 8945fc1a41 (2026-12-12, commit): "Use a separate grep matcher so existing basename clauses and fs.list retain their contracts (T0); no persistent or wire shape changes." — bearing: constrains
- 261206-feat-code-mode-shared-fs-and-raw-blobs (2026-12-06, Decisions): "**`respect_gitignore` defaults per tool (`(2556)`).** - `fs.grep` adds `respect_gitignore?: boolean` defaulting to `false`, keeping today's walk..." — bearing: constrains
- 261213-bug-fs-cache-root-deny-by-default-allowlist (2026-12-13, Result (9820f66a0a) - 2026-12-13): "`f798475979` wiring: one guard per fs.* call (from the call's `session_key`, or the hosted session key for Rig Studio) across `server_fs_read.go` (fs.read), `server_fs_image.go`..." — bearing: constrains
- 261214-epic-mcp-schema-diet-and-gap-audit (2026-12-14, commit): "Ratchet semantics: each allowlist records exact current measured ceilings/offenders from the tree; entries may only be lowered or removed as Children 2-7 of 261214-epic-mcp-schema-diet-and-gap-audit..." — bearing: constrains
- 16e443fba8 (2026-12-12, commit): "Remove wording redundant with names, enums and summary while retaining search-root versus basename semantics, path defaults, context bounds, pagination versus scan stop, ignore pruning and UTF-8..." — bearing: constrains
- f496a467b3 (2026-12-12, commit): "T0 transparent: only advisory notice text changes; MCP schemas, arguments and result shapes remain unchanged. Every filesystem dispatch path passes toolAllowed(gitSearchTool) rather than advertising..." — bearing: constrains
- da332586e7 (2026-12-09, commit): "Owner-approved plan changes grep default ignore behavior and raises the scan budget to 256 MiB so ignored dependency trees do not consume searches before source callers are reached." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `02_execution.d.ts`, `tools_generated.go`, `server_fs.go`, `tool_schema_size_test.go`, `server_fs_search_test.go`, `server_fs_do_budget_test.go`, `testdata/tools_golden.json`, `testdata/return-shapes/baseline.json` |
| scope.surface | public-interface | adds optional `context_lines?: int` to `ws.fs.grep` wire schema in `02_execution.d.ts#L295-L323` and `tools_generated.go#L280` |
| scope.new_public_symbol | no | no new tool or exported Go symbol; adds optional `context_lines` parameter on existing `ws.fs.grep` |
| scope.new_type_contract | yes | adds `context_lines?: int` to `ws.fs.grep` input contract in `02_execution.d.ts` and `tools_generated.go` |
| scope.test_surface | existing | `server_fs_search_test.go`, `server_fs_do_budget_test.go`, `tool_schema_size_test.go`, `tool_golden_test.go`, `doc_return_shape_test.go` |
| complexity.reuse_points | confirmed | reuses `exactIntegerArgument` (`server_util.go#L255-L277`), `o.before`/`o.after` `0..20` clamp (`server_fs.go#L1551-L1552`), and existing context buffering (`server_fs.go#L1659-L1691,#L1795`) |
| complexity.side_effect_risk | low | read-only search argument resolution in `callFS` (`server_fs.go#L161-L190`) using existing bounded context buffering |
| risk.correctness | moderate | presence-aware `before: 0`/`after: 0` override semantics, negative clamping before fallback, non-integer rejection, and `advanced` gate routing in `server_fs.go#L161-L190` |
| risk.fit | moderate | `fs.grep` wire schema sits at `2512` B shrinking ceiling (`tool_schema_size_test.go#L232`), shares `02_execution.d.ts` with `261214-chore-mcp-schema-diet-exec-fs-board-tracker`, and pins `format` prose in `server_fs_json_test.go#L359` |
| risk.test | low | deterministic in-memory fixtures in `server_fs_search_test.go` and `server_fs_do_budget_test.go` plus automated schema ratchet and golden parity suites |
| risk.security_or_contract | moderate | modifies public MCP wire `inputSchema` and golden/baseline fixtures while preserving T0 compatibility and `ReturnType: "string"` `ws/do` parity (`do_tool.go#L60-L64`) |

## Phases

### Phase 1: Add `context_lines` to `ws/fs.grep` Schema, Parser, and Tests

1. **Schema SoT & codegen (`agents-plugin-tool/internal/mcp/toolsot/02_execution.d.ts`):**
   - Add `context_lines?: int;` to `ws.fs.grep` (`02_execution.d.ts#L295-L323`) near `before` and `after` with concise documentation stating it sets default context lines for both `before` and `after` (clamped `0..20`) and that explicit `before`/`after` override their respective side.
   - Keep `fs.grep`'s serialized `tools/list` size `<= 2512 B` on both `ws` and `wsflow` (using `@wireDesc` or concise wire prose trim while preserving `"Direct MCP: JSON text; ws/do: object."` on `format` for `TestFSJSONDocumentationAndDoParity` at `server_fs_json_test.go#L359`), and lower `allToolSchemaByteCapAllowlist["fs.grep"]` in `tool_schema_size_test.go#L232` if the resulting size is `< 2512 B` (never increase the ceiling).
   - Regenerate `agents-plugin-tool/internal/mcp/tools_generated.go` via `go generate ./internal/mcp` (`server_schemas.go#L6`), and regenerate `testdata/tools_golden.json` (`WS_REGEN_TOOLS_GOLDEN=1`) and `testdata/return-shapes/baseline.json` (`WS_REGEN_RETURN_SHAPE_BASELINE=1`) after reviewing their diffs.

2. **Argument parsing & `advanced` gate (`agents-plugin-tool/internal/mcp/server_fs.go`):**
   - Add `"context_lines"` to the `advanced` key list in `callFS` (`server_fs.go#L161`).
   - Parse `context_lines` via `exactIntegerArgument(args, "context_lines", 0)` (`server_util.go#L255-L277`); clamp the parsed value to `[0, 20]` (`defaultCtx := max(0, min(ctxLines, 20))`).
   - Resolve `before` and `after` with presence-aware defaults: pass `defaultCtx` as the fallback to `exactIntegerArgument` for `"before"` and `"after"` (or apply `defaultCtx` only when `!hasBefore` / `!hasAfter`), so explicit `before: 0` or `after: 0` overrides `context_lines` on that side while omitted sides inherit `defaultCtx`.
   - Keep `o.before = max(0, min(o.before, 20))` and `o.after = max(0, min(o.after, 20))` in `fsGrepWithOptions` (`server_fs.go#L1551-L1552`); downstream rendering (`--` separator at `server_fs.go#L1795`, `Before`/`After` collection at `server_fs.go#L1659-L1691`, JSON `before`/`after` slices, text truncation at `fsResultBudget`, and `ws/do` `CallBudget` charging) works automatically from `o.before` and `o.after`.

3. **Tests (`agents-plugin-tool/internal/mcp/server_fs_search_test.go`, `server_fs_do_budget_test.go`):**
   - Cover all edge cases in both direct MCP (`fx.call("fs.grep", ...)`) and `ws/do` (`runDo` / `strictDoArguments`):
     - `context_lines` only (e.g., `context_lines: 1` with no other advanced args — exercises the `advanced` gate in `server_fs.go#L161` and verifies `--` separator + `-` context lines + JSON `before`/`after`).
     - `context_lines` + explicit `before: 0` (e.g., `context_lines: 2, before: 0` -> `before=0`, `after=2`).
     - `context_lines` + explicit `after: 2` (e.g., `context_lines: 1, after: 2` -> `before=1`, `after=2`, plus explicit `after: 0` override).
     - `context_lines: 0` alone and with explicit `before: 1`.
     - Negative and out-of-range values (`context_lines: -1` clamping to `0` while explicit `before: 2` still yields `before=2, after=0`; `context_lines: 25` clamping to `20`).
     - Non-integer rejection (`context_lines: "1"`, `1.5`, `null`): direct MCP -> handler error containing `"context_lines must be an integer"` (`precheckToolArguments` does no type checking); `ws/do` -> `strictDoArguments` / `doSchemaValueError` (`do_tool.go#L174,#L216-L238`) preflight refusal (`fs.grep: invalid arguments; the tool did not run.` with `context_lines: expected integer`) before the handler runs — assert each path's own message.
     - `ws/do` parity (`ws.fs.grep({path: ..., pattern: ..., context_lines: 1})` in text and `format: "json"` modes, verifying `strictDoArguments` acceptance and `CallBudget` / unclipped line behavior).

**Verification boundary:**
- `cd agents-plugin-tool && go run ./cmd/ws-toolgen -in internal/mcp/toolsot -out internal/mcp/tools_generated.go -check` passes.
- `cd agents-plugin-tool && env -u WS_MCP_NAMESPACE go test -count=1 -run 'TestToolsGeneratedFreshness|TestToolsGoldenParity|TestDocReturnShapePreservesExistingSurfaces|TestAllToolSchemasFitByteCapRatchet|TestToolBriefByteCapRatchet|TestToolCatalog|TestFSGrep|TestDoFSGrep|TestFSJSONDocumentationAndDoParity' ./internal/mcp` passes.
- `cd agents-plugin-tool && env -u WS_MCP_NAMESPACE go test -count=1 ./cmd/ws-toolgen/... ./internal/wstestutil/...` passes (`TestTestwaitRatchet`, `TestWindowsTestStaticGuards`).
- Full race run on `./internal/mcp/...` via `ws/exec.locked` (`-race -count=1 -timeout 40m ./internal/mcp/...`, checking `ws/config.get` for `exec.lock_profiles` and omitting `profile` when running locally) and `GOOS=windows go vet ./...` pass.

### Result (a094100401) - 2026-12-15

- **Landed:** `ws/fs.grep` accepts optional `context_lines` (rg -C). In `callFS` (`server_fs.go`), `context_lines` is parsed with `exactIntegerArgument`, clamped to `0..20`, and used as the fallback for `before`/`after`. So an explicitly supplied `before`/`after` key, including `0`, overrides only its own side, and `context_lines: -1` + `before: 2` yields `before=2, after=0`. `context_lines` is in the `advanced` gate, so a call with only `context_lines` takes the options path. Non-integer values, including `null`, are refused in the handler with `context_lines must be an integer`; `ws/do` refuses them earlier, at its schema check (`context_lines: expected integer`).
- **Schema budget:** The `wsflow` `fs.grep` wire definition is now 2511 B (`ws` 2507 B). `allToolSchemaByteCapAllowlist["fs.grep"]` was lowered from 2512 to 2511. To make room, `before`/`after` lost their duplicate `Content lines; clamped 0..20.` description (the bounds and override rule now live on `context_lines`), and the tool description was tightened (`.git dirs`, `25s`, `respect_gitignore reads ... repo info/exclude`). The pinned `format` prose is unchanged. `tools_generated.go`, `tools_golden.json`, and `return-shapes/baseline.json` were regenerated.
- **Tests:** Added `TestFSGrepContextLinesFollowsRgDashC` (direct MCP: context-only gate with `--` separator, explicit `before: 0`/`after: 0`/`after: 2` overrides, `0`, negative clamp before fallback, `25` -> 20/20 JSON, `"1"`/`1.5`/`null`/`true` refusal) and `TestDoFSGrepContextLines` (ws/do text and JSON modes, override, runtime preflight refusals). A mutation check confirmed it: removing the gate entry fails `context_only`.
- **Verification:** `ws-toolgen -check` OK. The focused ticket suite (`TestToolsGeneratedFreshness|TestToolsGoldenParity|TestDocReturnShapePreservesExistingSurfaces|TestAllToolSchemasFitByteCapRatchet|TestToolBriefByteCapRatchet|TestToolCatalog|TestFSGrep|TestDoFSGrep|TestFSJSONDocumentationAndDoParity`) is ok. `./cmd/ws-toolgen/... ./internal/wstestutil/...` is ok. `GOOS=windows go vet ./...` is ok. All touched Go files are gofmt-clean.
- **Race suite not green:** Two full `go test -race -count=1 -timeout 40m ./internal/mcp/...` runs (with no lock profile configured, so local) hit the 40m timeout (2402 s, 2409 s) with load average ~28. The second run also failed `TestCommitProvenanceBoundedDuringConcurrentOrdinaryOpen/merge` on its legacy 2.3 s wait budget, and was running `TestWorktreeReleaseWaitsOutAnAcquire` at the timeout. Both pass `-race -count=3` in isolation. Neither touches `fs.grep`. A full race run on an idle host is still owed.
