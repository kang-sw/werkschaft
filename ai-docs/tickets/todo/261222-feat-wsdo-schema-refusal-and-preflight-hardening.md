---
title: "코드 실행(ws/do) 인자 거부 스키마 안내 및 정적 사전 검사 보강"
related:
  261221-feat-spawn-cwd-mismatch-warnings-and-diagnostics: sibling companion under 8-guardrail LLM 1-turn self-recoverable tool input refusal sub-rule ((6510)=a)
sage-review-design: pending
sage-review-completeness: pending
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
LLM self-recovery inside `ws/do` as well as on direct calls. The sibling ticket
`261221-feat-spawn-cwd-mismatch-warnings-and-diagnostics` is the companion for direct MCP refusals;
this ticket is its `ws/do` counterpart.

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
     verbatim, and the uncaught path goes through the outer `FormatError` with prior executed trace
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
     never truncate problem lines mid-diagnostic or crowd out the execution trace. Omit overflow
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

## Constraints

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

## Phases

### Phase 1: Add deduped inputSchema guidance to ws/do refusals, refine closed-literal static preflight, and clean duplicate diagnostics

Single phase (default) — all parts land cleanly together as one reviewable slice.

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
  and problem lines and trace entries are never truncated to make room.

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
   verbatim; an uncaught refusal includes the schema and preserves the trace of earlier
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
