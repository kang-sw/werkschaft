---
title: "코드 실행(ws/do) 인자 거부 스키마 안내 및 정적 사전 검사 보강"
related:
  261221-feat-spawn-cwd-mismatch-warnings-and-diagnostics: sibling companion under 8-guardrail LLM 1-turn self-recoverable tool input refusal sub-rule ((6510)=a)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 0a230ada0c074889
sage-review-completeness-reviewed: 0a230ada0c074889
completed: 2026-12-22
---

# Harden ws/do Argument Refusals with Input Schema Guidance and Closed-Literal Preflight

## Background

Direct MCP tool calls already return schema-bearing refusal errors. `toolArgumentsRefusal`
(`agents-plugin-tool/internal/mcp/tool_arguments.go:209-227`) names the always-exact line 0
`<tool>: invalid arguments; the tool did not run.`, lists the missing/unknown arguments, and then
appends the called tool's own compact JSON `inputSchema` under the marker
`Retry with arguments matching this inputSchema:` so the caller can correct the call in one retry.
Its callers are the direct dispatch paths (`server_dispatch.go:373-375,87-89`,
`server_exec_hosted.go:215`).

In contrast, `ws/do` is the primary surface through which agents actually call tools, and its
argument refusals are much weaker:

- `strictDoArguments` (`agents-plugin-tool/internal/mcp/do_tool.go:136-198`) returns terse
  problem-only lines with no `inputSchema`, so an LLM authoring JavaScript inside `ws/do` learns
  what was wrong but not the accepted argument shape.
- Multi-site static preflight (`agents-plugin-tool/internal/wsdo/validate.go:44-48,106-120`) feeds
  `wsdo/format.go:118-133,190-192`, which flattens every diagnostic to one line
  (`L<line> <problem>`) with no per-tool schema dedup and no schema-appendix byte budget inside
  `MaxReturnBytes = 49152` (`agents-plugin-tool/internal/wsdo/types.go:45-50`).
- `ArgDynamic` (`agents-plugin-tool/internal/mcp/do_tool.go:406`,
  `agents-plugin-tool/internal/wsdo/validate.go:622-707`) skips required-argument checks even for
  provably-closed literal shapes, so obviously invalid literal calls pass static preflight and only
  fail later (or silently degrade) instead of refusing statically with schema guidance.

Under the Owner-approved 8-guardrail LLM 1-turn self-recoverable MCP tool input refusal sub-rule
(`(6510)=a`, documented in `AGENTS.md` and `ai-docs/manuals/release-compatibility.md` Guardrail #7),
**any future schema-shape tightening** — adding required arguments, narrowing types/enums, or
closing open objects — is strictly gated on this companion ticket landing first. Once `ws/do`
refusals carry the same schema guidance as direct MCP calls, such tightenings can rely on 1-turn
LLM self-recovery inside `ws/do` as well as on direct calls. The related sibling
`261221-feat-spawn-cwd-mismatch-warnings-and-diagnostics` plans a zero-schema-growth split-base
pre-dispatch guard and is independent of this ticket, with no hard landing prerequisite between
them (sibling Decisions, Compatibility Tier and Promotion Gate;
`ai-docs/manuals/release-compatibility.md#L136-L148`). The eight-guardrail policy has landed
in ed7652910e; the sibling ticket still contains stale pending-policy wording.

## Decisions

1. **Companion gate under the 8-guardrail compatibility sub-rule (`(6510)=a`, `(6514)=ok`).**
   Standalone `feat` ticket in `todo/`, queued for post-`release/0.56.0` `v0.56.x` delivery on
   `develop`. Satisfies Guardrail #7 of `ai-docs/manuals/release-compatibility.md` so future
   schema-shape changes can rely on 1-turn LLM self-recovery inside `ws/do` as well as direct MCP
   calls.

2. **Compact JSON `inputSchema` reuse and internal parser preservation (`(6512)=ok`).**
   - Reuse the direct MCP compact JSON `inputSchema` helper (`toolArgumentsRefusalWithReason` /
     `namespaceValue`, `agents-plugin-tool/internal/mcp/tool_arguments.go:209-227,268-280`,
     `server_inventory.go:755-786`) emitting the identical marker
     `Retry with arguments matching this inputSchema:` plus the single-tool compact JSON schema —
     never the full tool list. A marshal failure degrades to `(inputSchema unavailable: %v)`,
     exactly as the direct helper does.
   - **Literal structural invariant (`doMissingSessionKeyRefusal`, `do_tool.go:87-104`):** preserve
     line 0 ending verbatim with `: invalid arguments; the tool did not run.` and keep the per-key
     problem lines (`missing required: <key>`, `unknown argument: <key>`, `<key>: <reason>`,
     handler-owned hints) immediately following line 0. Append the
     `Retry with arguments matching this inputSchema:` block **strictly AFTER** all problem lines so
     `doMissingSessionKeyRefusal` (`do_tool.go:407,584`) and existing `strings.Contains` assertions
     continue matching unmodified.
   - For **runtime** refusals inside `ws/do` (`server_dispatch.go:367-372`, `do_tool.go:577-640`,
     `wsdo/run.go:515-518,630-654`), the schema-bearing refusal reaches `catch(e)` via `e.message`
     verbatim after existing guidance composition (Decision 10), and the uncaught path goes through
     the outer `FormatError` with bounded prior executed trace
     entries preserved.

3. **Multi-site static preflight per-tool schema dedup and bounded appendix (`(6513)=ok`).**
   - When static preflight detects argument refusals across one or more call sites in a script,
     emit each failing canonical tool's `inputSchema` **at most once per `ws/do` error response** in
     a dedicated post-diagnostics appendix placed AFTER the `L<line> <problem>` diagnostic list and
     BEFORE any trace block.
   - Keep the existing `L<line> <problem>` single-line diagnostic formatting
     (`wsdo/format.go:118-133,190-192`) and the per-site diagnostic count intact, so existing exact
     format and count tests (`wsdo/format_test.go:58-66`, `wsdo/run_test.go:511-540`) stay unbroken
     when no schema appendix is attached.
   - Enforce an explicit schema-appendix byte budget inside `MaxReturnBytes = 49152` /
     `MaxTotalBytes = 65536` (`wsdo/types.go:45-50`, `wsdo/format.go:137-187`) so multi-tool schemas
     never displace existing bounded diagnostics or trace output (Decision 9). Omit overflow
     schemas cleanly with a concise omission notice rather than mid-JSON truncation.

4. **Sound provably-closed `ArgDynamic` static-preflight refinement (`(6523)=a`, renumbered from
   whiteboard `(6511)` to avoid collision with
   `261222-feat-v056-desktop-nsis-i18n-prose-and-release-notes`).**
   Tighten static preflight (`wsdo/validate.go:622-707`, `do_tool.go:391-410`) **only** for
   provably-closed literal subcases where zero valid scripts can regress:
   1. Object literal containing literal-string computed property keys (`{ ["bad"]: 1 }` /
      `{ ["path"]: "a" }`): record the resolved literal string keys in `StaticKeys` (and
      `LiteralProps` when the value is literal) so unknown-key and missing-required checks work
      statically.
   2. Inline spread of a closed object literal (`{ ...{ a: 1 } }`): fold the closed literal
      properties statically instead of downgrading unconditionally to `ArgDynamic`.
   3. Object literal whose only non-identifier key is a numeric property key
      (`validate.go:680-682`): treat as closed for required-key checking, since schema required
      property names are identifier/string keys.
   Genuinely dynamic call shapes (`ws.fs_read(args)`, `{ ...dynamicVar }`, computed non-literal
   keys) stay allowed in static preflight and are guarded at runtime with a zero-side-effect
   pre-handler schema-bearing refusal (`server_dispatch.go:367-372`).

5. **Suspected duplicate-diagnostic cleanup (`(6514)=ok`).**
   Verify and fix duplicate static diagnostic emission on `ArgInvalidLiteral`
   (`wsdo/validate.go:111-113` + `wsdo/run.go:70-82` + `do_tool.go:392-394`) and recursive
   `ws.do`/`ws.call` (`validate.go:108-110` + `run.go:75-77` + `do_tool.go:404`) so each invalid
   call site emits one clean diagnostic rather than duplicated lines.

6. **Compatibility Tier (`(6514)=ok`, source-backed directional verdict per
   `release-compatibility.md`).**
   - **`T0` transparent (patch-eligible).**
   - Additive-only error enrichment: the line-0 header and existing problem lines remain verbatim,
     `doMissingSessionKeyRefusal` (`do_tool.go:87-104`) continues matching, valid dynamic
     variable-arg scripts (`ws.fs_read(args)`) remain completely unaffected, and no MCP wire
     schema, `/mcp` hello, store, or manifest changes occur.
   - Both directions (`old client -> new daemon` and `new client -> old daemon`) remain transparent;
     existing `ws/do` refusal-text tests using `strings.Contains` (`mcp/do_tool_test.go:400-638,1035`,
     `server_fs_do_budget_test.go:210`) continue passing.
   - Record a concrete source-backed row in `ai-docs/manuals/release-compatibility.md` when
     implementing.

7. **Rejected Alternatives.**
   - Compact TypeScript signature (`catalogFunctionSignature`, `tool_catalog.go:326-362`): drops
     property descriptions and enum details, brief mode drops `session_key`/`format`, and needs
     visibility-filtered `callDiscoveryTools` plumbing instead of direct `toolInputSchema`.
   - Per-site inline schema inside each `L<line>` diagnostic (no dedup): blows through the
     `49 KiB` `MaxReturnBytes` on multi-site failures, truncates mid-JSON, crowds out the trace,
     and breaks `wsdo/format_test.go:58-66` one-line equality.
   - Blanket static rejection of all `ArgDynamic` calls missing statically-proven required keys:
     breaks valid variable-arg JS scripts (`const args = {path}; ws.fs_read(args)`), causing a
     behavioral regression.
   - Prepending the schema before the problem lines, or rewriting line 0: breaks
     `doMissingSessionKeyRefusal` (`do_tool.go:87-104`).
   - Including pre-dispatch policy refusal texts (`do_tool.go:404`, e.g. permission/role/split-base
     refusals) in automatic JSON schema attachment: out of scope — those already print their own
     specific guidance (e.g. `261221` prints concrete `session root` and `cwd`).

8. **Safe literal boundary (`(6536)`, technical, auto-confirmed from fact-populator gap).**
   Prefer conservative own-data-property analysis over treating every inline literal as safe.
   Respect left-to-right overwrite order; never evaluate JavaScript in preflight. Getters/setters,
   prototype setters (`__proto__` syntax), side-effecting computed keys/values, and spreads whose
   complete own-data-property shape cannot be proven remain dynamic. Decision 4's three subcases
   are eligible only within this boundary. Analyze the runtime JSON-serialized shape, not raw
   JavaScript own properties: the wrapper serializes arguments before validation
   (`internal/wsdo/run.go#L572-L588`), omitting object properties whose values are `undefined`.
   A computed `unused` key with an `undefined` value must not cause an unknown-key refusal when
   serialization omits it. Account for other JSON-omitted values and serialization hooks; any
   shape whose serialized keys/values cannot be proven without evaluation remains dynamic.
   Rejected: unsound flattening of arbitrary inline spreads or checking pre-serialization keys.

9. **Budget precedence (`(6537)`, technical, auto-confirmed from fact-populator gap).**
   Preserve existing bounded base-diagnostic and trace output before allocating appendix bytes:
   schema enrichment cannot displace bytes the same response without schemas would retain.
   Existing truncation of oversized base output remains unchanged. Emit only whole JSON entries,
   reserve a complete omission notice in the remaining budget, and omit the appendix entirely if
   even that notice cannot fit. Uncaught runtime schemas follow the same rule and must be carried
   separately from flattenable/truncatable primary errors. Caught runtime payloads are not outer
   formatted responses. Rejected: unbounded output or mid-JSON truncation.

10. **Exact runtime surface (`(6538)`, technical, auto-confirmed from fact-populator gap).**
    `catch(e).message` equals the schema-bearing refusal after existing `doOuterSessionKeyGuidance`
    composition (`do_tool.go#L581-L585`); do not remove or duplicate that guidance. Header/problem
    lines remain unchanged, schema follows them. Outer uncaught `FormatError` retains existing
    whitespace flattening for primary/diagnostic lines and bounded trace rendering; schemas use
    Decision 9. Rejected: byte equality between the entire outer formatted response and inner error.

11. **Earlier-refusal compatibility evidence (`(6539)`, technical, auto-confirmed from
    fact-populator gap).**
    Retain the confirmed T0 target, but verify all newly refined shapes were already runtime-invalid
    and audit deterministic MCP callers (hooks, CLI shims, internal callers, ws-ext-python and
    workflow scripts) for reliance on preceding calls before a later invalid call. Record both
    directional retry scenarios and guardrails 6/8 evidence in the implementation scenario row.
    Valid-script regressions or programmatic caller dependencies invalidate the premise: return
    those findings for a decision before expanding coverage. Rejected: inferring compatibility
    solely from unchanged schemas or error substring tests.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- Applicable `AGENTS.md` `### Implementation Conventions` manuals:
  `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/ws-mcp.md`,
  `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`,
  `ai-docs/manuals/testing.md`.
- Preserve `doMissingSessionKeyRefusal` (`do_tool.go:87-104`),
  `wsdo/format_test.go:58-66` exact one-line formatting for plain diagnostics,
  `wsdo/run_test.go:511-540` diagnostic count/appear-once invariants, and
  `MaxReturnBytes=49152` / `MaxTotalBytes=65536` (`wsdo/types.go:45-50`).
- Do NOT leak the full tool catalog in refusals — emit only the failing tool's `inputSchema`
  (consistent with `tool_arguments_test.go:91-99`).
- Unified Go test wait criteria (`ai-docs/manuals/testing.md`).
- Out of scope: changing the direct MCP `toolArgumentsRefusal` format, changing
  `tools/list_changed` (`261112`), attaching schemas to non-argument policy refusals
  (`do_tool.go:404`), or breaking variable-arg `ArgDynamic` scripts.

## Prior Decisions

- ec404728 (2026-12-13, commit): "Track B Phase 1 Leaf L1 (D1): ws/compact is now advertised as a zero-argument immediate compaction lever (T0 compatibility) while hidden aliases continue working for old callers and ws/do." — bearing: constrains
- 261209-feat-werkschaft-native-auto-permission-mode (2026-12-09, commit): "Keep wsdo's existing ban on nesting ws.call inside ws.do." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names internal/mcp/do_tool.go, internal/wsdo/validate.go, format.go, tests and release-compatibility.md. |
| scope.surface | cross-module | mcp.StaticCheck integration into wsdo.Run and caller-visible refusal output; do_tool.go#L388-L415. |
| scope.new_public_symbol | unknown | Phase 1 leaves schema appendix transport across package boundaries unspecified. |
| scope.new_type_contract | unknown | No signature is settled for carrying schemas into FormatError. |
| scope.test_surface | existing | internal/mcp/do_tool_test.go, server_fs_do_budget_test.go, internal/wsdo/format_test.go and run_test.go. |
| complexity.reuse_points | confirmed | tool_arguments.go#L209-L227 and #L268-L280; server_inventory.go#L755-L786; do_tool.go#L87-L104. |
| complexity.side_effect_risk | moderate | Closed-literal classification changes whether the entire script executes; validate.go#L106-L122. |
| risk.correctness | high | Property overwrite, computed-key and spread semantics must preserve the zero-valid-script-regression invariant. |
| risk.fit | moderate | Schema appendix transport must respect the wsdo package boundary and existing error layout. |
| risk.test | moderate | New coverage must distinguish static whole-script refusal from caught runtime refusal and bounded truncation. |
| risk.security_or_contract | high | Pre-handler refusal and bidirectional recovery are explicit compatibility conditions; release-compatibility.md#L108-L153. |

## Phases

### Phase 1: Add deduped inputSchema guidance to ws/do refusals, refine closed-literal static preflight, and clean duplicate diagnostics

Single phase (default) — all parts land cleanly together as one reviewable slice.
Apply Decisions 8–11 to every deliverable and verification expectation below.

Deliverables:

- **Runtime single-call refusal (inside `ws/do`, observed verbatim via `catch(e)`):** line 0 and
  per-key problem lines unchanged and first; the schema block strictly after them:

  ```text
  fs.read: invalid arguments; the tool did not run.
  missing required: path
  unknown argument: paths
  Retry with arguments matching this inputSchema:
  <compact JSON inputSchema of fs.read only>
  ```

  On marshal failure the last line is instead `(inputSchema unavailable: <err>)`, matching the
  direct helper. The uncaught path renders through `FormatError` with the schema content and the
  prior executed trace entries preserved.

- **Static multi-site preflight:** diagnostics keep their exact `L<line> <problem>` one-line shape
  and count; failing tools' schemas appear once each in a post-diagnostics appendix, before the
  trace block:

  ```text
  error: <primary error, existing one-line flattening preserved>
  L12 fs.read: unknown argument: paths
  L20 fs.read: missing required: path
  L27 exec.run: missing required: exe
  Retry with arguments matching this inputSchema:
  fs.read: <compact JSON inputSchema of fs.read only>
  exec.run: <compact JSON inputSchema of exec.run only>

  --- trace (<n> calls, <ms>ms) ---
  <existing trace entries, unchanged>
  ```

  `fs.read` appears twice in diagnostics but only once in the appendix. When the appendix byte
  budget inside `MaxReturnBytes=49152` / `MaxTotalBytes=65536` cannot hold every failing schema,
  overflow schemas are omitted whole with a concise omission notice (never mid-JSON truncation),
  and existing bounded problem/trace output is never displaced to make room (Decision 9).

- **Closed-literal `ArgDynamic` refinement** (`wsdo/validate.go:622-707`, `do_tool.go:391-410`)
  for exactly the three provably-closed subcases in Decision 4; genuinely dynamic shapes
  (`ws.fs_read(args)`, `{ ...dynamicVar }`, computed non-literal keys) still pass static preflight
  and execute normally, guarded at runtime by the zero-side-effect pre-handler refusal.

- **Duplicate-diagnostic cleanup** (Decision 5): one clean diagnostic per invalid call site for
  `ArgInvalidLiteral` and for recursive `ws.do`/`ws.call`.

- **`release-compatibility.md` scenario row:** source-backed `T0` transparent row (Decision 6)
  covering both directions.

Verification expectations:

1. Static preflight single-site and multi-site argument refusals (unknown arg, wrong type/enum,
   missing required) emit each failing tool's `Retry with arguments matching this inputSchema:` +
   compact JSON schema at most once in the post-diagnostics appendix, without altering the
   `L<line>` diagnostic count or formatting.
2. Multi-site budget test (many failing tools exceeding the appendix budget): problem lines and
   trace remain intact, total bytes stay within `MaxReturnBytes`/`MaxTotalBytes`, and there is no
   mid-JSON corruption.
3. Runtime `ArgDynamic` refusal inside `ws/do`: `catch(e)` observes the schema-bearing `e.message`
   verbatim after existing guidance composition (Decision 10); uncaught rendering includes only
   whole schemas that fit without displacing the bounded trace of earlier
   side-effecting calls while the refused call itself has zero side effects.
4. `doMissingSessionKeyRefusal` test: session-key guidance still fires verbatim when `inputSchema`
   is appended after the problem lines.
5. Provably-closed `ArgDynamic` refinement tests: literal-string computed key (`{["bad"]: 1}`,
   `{["path"]: "ok"}`), inline literal spread (`{...{a: 1}}`), and numeric-key-only literal are
   statically checked; genuine variable args (`const a = ...; ws.fs_read(a)`) and `{...dynVar}`
   still pass static preflight and execute normally.
6. Duplicate-diagnostic regression tests for `ArgInvalidLiteral` and recursive `ws.do`/`ws.call`
   (exactly one diagnostic per site).
7. Existing suites (`internal/mcp`, `internal/wsdo`) stay green (`wsdo/format_test.go:58-66`,
   `wsdo/run_test.go:511-540`, `mcp/do_tool_test.go`, `server_fs_do_budget_test.go`), plus the
   added `release-compatibility.md` scenario row.

8. Exercise accessors, prototype setters, property overwrites, and side-effecting computed
   expressions, JSON-omitted values (`undefined`, functions, symbols), and serialization hooks
   (`toJSON`): uncertain serialized shapes stay dynamic; safe closed shapes respect final JS
   key/value order and runtime JSON serialization. Include the valid regression
   `ws.fs_read({path:"AGENTS.md", ["unused"]:undefined})`: it must not be newly refused because
   runtime JSON serialization omits `unused`.
9. Test oversized base diagnostics, zero/tiny remaining appendix budgets, and uncaught runtime
   schema overflow; compare retained diagnostic/trace bytes against the no-schema baseline.
10. Complete the deterministic-caller audit and directional retry evidence in Decision 11.

### Result (bd84f66961) - 2026-12-22

- Added per-tool input schemas to strict argument refusals. Typed `wsdo.ArgumentError`
  keeps the catchable message separate from the primary error and trace.
  `Diagnostic.Schema` lets `FormatError` preserve its signature, deduplicate by tool,
  and use only spare response bytes for whole entries and a complete omission notice.
  Policy refusals stay schema-free. Recursive and invalid-literal sites report once.
- Restricted new static checks to proven computed-string, numeric, and inline spread
  literals. The proof follows overwrite order and falls back on uncertain serialization.
  Paired static and runtime tests cover omitted values, valid reads, and refusal before
  mutation. The runtime validator and direct MCP refusal text are unchanged.
- Compatibility row 66 records both directions at T0. Source comparison and same-runtime
  tests show that preflight can stop an invalid script before line 1, even
  inside a try block. On the older daemon inspect the trace before retrying to avoid repeating earlier writes.
- Decision 11 audit searched shipped sources for `ws/do`, `ws.do`, `mcp__ws__do`,
  `mcp_ws_do`, `wsdo.Run`, and `tools/call`. No deterministic caller depended on
  earlier writes before an invalid closed call. Under `agents-plugin-wsflow/hooks/claude-mod`,
  `session-bootstrap.ts:222–227,363–367` and `mailbox-bridge.ts:445–470` call tools
  directly. Under `agents-plugin-tool`, `cmd/ws-mcp/hosted_cli.go:249–258,566–615`
  handles smoke calls and generic relay, `scripts/smoke-ws-mcp.sh:46–77` uses direct
  calls, and `sdk/ws-ext-python/ws_ext_sdk/core.py:92–142,266–272` uses ws-ext/v1.
  The only production `wsdo.Run` site is `internal/mcp/do_tool.go:400`.
- Verification passed with zero warnings. Ran gofmt, `git diff --check`, row 66 checks,
  `go vet ./internal/wsdo ./internal/mcp`, `TestTestwaitRatchet` and
  `TestWindowsTestStaticGuards`, focused `-short -race` tests (56 wsdo, 37 mcp),
  and full non-race tests (117 wsdo, 3,179 mcp passed, 12 environment-dependent
  skips). The first MCP run reached the default 10m timeout and reported an intake
  failure. That test passed alone and in the full rerun with
  `env -u WS_MCP_NAMESPACE go test -timeout 25m -parallel 8 -count=1 ./internal/mcp`.
- Full independent review of `802eb65503..bd84f66961` completed with clean
  correctness, fit, test, and performance receipts. No live two-version retry
  fixture was available.
