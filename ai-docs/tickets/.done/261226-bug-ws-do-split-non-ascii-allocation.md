---
title: "ws/do에서 한글 등 비ASCII가 섞인 큰 문자열을 split()할 때 생기는 과도한 메모리 할당 제거"
related:
  261214-feat-ws-do-internal-ceiling-and-outer-scratch-spill: "set the 4 MiB ceiling per inner payload; a script can still join many payloads"
  261226-feat-daemon-memory-step-attribution-and-pprof-dump: "makes later memory steps attributable; this ticket fixes one identified step"
  261226-refactor-rationale-corpus-cache-idle-expiry-and-singleflight: "separate cause of another step in the same daemon run"
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 5ce0f1801823461b
promoted: 2026-12-26
completed: 2026-12-26
---

# `split()` in ws/do allocates about 26 bytes per character on large non-ASCII strings

## Background

On 2026-12-26 between 13:18:05Z and 13:18:15Z the dashboard daemon's RSS rose by
750 MiB. One ws/do script ran at that time: it read nine pages of up to 4,000,000 bytes,
appended each to one string with `+=`, and called `split()` once on the result.

Paths are under `agents-plugin-tool/internal/wsdo/` unless noted; line numbers are evidence at
`4a6f449e4c`. The library is `github.com/dop251/goja v0.0.0-20260603125802-cfe4039cb6d7`
(`agents-plugin-tool/go.mod#L8`).

**Measured in the daemon.** The heap profile of 13:31:35Z holds the script's
allocations, one object each:

- `+=` results of 12.6, 18.9, 25.2, 32.8, 40.3, 47.8, 55.4 and 59.2 MiB. That is nine
  pages; the last result is 31.0 million characters at 2 bytes each.
- `split()` buffers of 60.1, 75.2, 94.0, 117.5 and 146.9 MiB, with smaller ones before
  them: one growth chain from one call.
- One UTF-8 copy of 29.7 MiB.

**Why `split()` is expensive.** Goja stores a string with any non-ASCII character as
UTF-16. `stringproto_split` (`builtin_string.go:829` in goja) first converts all of it to
a Go string. `utf16.Decode` does that through a slice of 4-byte runes that starts at 64
entries and grows by about a quarter each time, so the discarded buffers add up to about
five times the last one. The pieces are then converted back.

**Measured in isolation.** Same nine page sizes, one script, 1,173 MiB allocated:

| Part | MiB |
|---|---|
| `split()`: UTF-16 to runes | 733 |
| `+=` copies, including the first scan of each page | 357 |
| `split()`: runes to UTF-8 | 29 |
| Pages delivered to the script | 29 |
| `split()`: pieces | 21 |

Rise of the heap obtained from the OS, on Linux in a fresh process that holds 1,150 MiB
of live data (MiB, three rounds):

| Case | Current | With a native split |
|---|---|---|
| One script, nine pages, `+=`, one `split()` | 743, 887, 863 | 471, 495, 491 |
| Four such scripts at once | 2,155, 2,559, 2,875 | 1,187 in each round |
| `+=` only, no `split()` | 387 in each round | not affected |
| Same pages, split one page at a time | 111 in each round | not measured in this setup |

The native split was a scratch patch of about 25 lines. It allocated 490 MiB instead of
1,173 and took 264-321 ms instead of 458-526.

**Inferred.** This script caused most of the 13:18 step: time, sizes and object counts
match, and the isolated rise of 743-887 MiB fits the observed 750. Not proven: that
nothing else contributed. The step at 12:17Z has another, unknown cause.

**Known facts about the two limits that did not stop the script (out of scope here)**

- `MaxStringBytes` (4 MiB, `types.go#L45-L50`, the `RangeError: sandbox allocation limit exceeded`)
  guards `Array.prototype.join`, `String.prototype.repeat`, `String.prototype.padStart`,
  and `String.prototype.padEnd` in `hardeningScript` (`run.go#L966-L983`; `Array.prototype.concat`
  is guarded by `MaxArrayLen` at `run.go#L953-L965`). It does not cover `+=`,
  `String.prototype.concat`, or `String.prototype.split`.
- `HeapGrowthLimit` (128 MiB, `types.go#L45-L50`) takes a new baseline after every host call
  (`leaveHost` in `run.go#L298-L306`), so text held from earlier calls does not count. It also
  measures the heap of the whole process (`sampleWatchdogLocked` in `run.go#L379-L418`),
  samples every 50 ms (`HeapSamplePeriod`), and runs a confirmation GC before it refuses.

## Decisions

- **(8503) [confirmed, lead decision 2026-12-26]** Replace `String.prototype.split()` for
  plain string separators with a native implementation.
  - Rejected for this ticket: a size cap on `split()` input, a cap on delivered text, a
    daemon-wide waiting rule, and any change to the heap limit; the caps would refuse
    scripts that work today, and the first fix must be measured before more is added.
- **(8512) [confirmed, technical, auto-confirmed]** The replacement handles only a call
  whose receiver and separator are both primitive strings and whose separator is not empty.
  Every other call goes to the built-in with unchanged arguments: RegExp, objects with
  `Symbol.split`, `undefined`, `null`, numbers, the empty string, and non-string receivers.
  - Rejected: reimplementing RegExp, `Symbol.split`, receiver/separator coercion, or
    empty-separator splitting natively (unnecessary surface area and divergence risk when
    only non-empty primitive string splits hit the allocation cliff).
- **(8513) [confirmed, lead decision 2026-12-26]** The native `split()` produces the same
  result as the ECMAScript standard, keeping lone surrogates intact and matching UTF-16
  code units directly (including lone-surrogate separators). This is the one intended
  difference from the current goja built-in, which converts via `utf16.Decode` and replaces
  each lone surrogate with `U+FFFD`.
  - Rejected: copying goja's replacement of lone surrogates with `U+FFFD`.
- **(8514) [confirmed, lead decision 2026-12-26]** Handle the `limit` argument natively
  when `limit` is `undefined` (unlimited) or a primitive `number`, using the ECMAScript
  standard's `ToUint32` rule (`0`, `NaN`, and `±Infinity` yield `0` and return `[]`;
  negative numbers wrap modulo 2^32; fractional numbers truncate toward zero). Forward
  other `limit` values (objects, strings, booleans, `null`, symbols) to the built-in with
  unchanged arguments.
  - Rejected: sending every call that passes a `limit` argument to the built-in (would keep
    the full allocation cost whenever a numeric limit is passed).
- **(8515) [confirmed, technical, auto-confirmed]** The usage hint appears only in `ws/doc`.
  In `agents-plugin-tool/internal/mcp/toolsot/01_core.d.ts` (`function do_` at `#L28-L35`,
  exported as `do` at `#L45`), keep today's `do` wire text as `@wireDesc` (the text in
  every session's tool list, preserving the 900-byte `TestDoDeclarationSchemaSize` cap and
  `TestToolsGoldenParity`) and add the hint to the full description, as `fs.glob` does
  (`agents-plugin-tool/internal/mcp/toolsot/02_execution.d.ts#L459-L468`), then regenerate
  `agents-plugin-tool/internal/mcp/tools_generated.go` via `go generate ./internal/mcp`.
  - Rejected: a longer listed wire description. Every session would pay for it and risk the
    900-byte `do` schema cap.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Compatibility:** T0. No compat row. Neither MCP arguments nor stored data change.
- The native split must do no conversion of the whole string. Cut pieces with
  `goja.String.Substring`, and keep ASCII pieces as ASCII strings.
- Install it the way `hardeningScript` (`run.go#L848-L990`) installs its other guards:
  non-writable and non-configurable via `install(SP, 'split', ...)`, before the prototypes
  are frozen at `run.go#L985`, with the Go helper passed as an initializer argument and no
  reference reachable from user code.
- A freshly delivered page that is split directly and never measured or joined is cheaper
  in the built-in, because goja still holds its UTF-8 text. In the test, nine such pages
  allocated 189 MiB with the native split and 111 without; the peak did not rise. Accept
  this.

## Out of scope

- `+=` copies. JavaScript operators cannot be intercepted.
- `JSON.parse` and regular expressions on large non-ASCII strings. The same profile shows
  about 0.4 GiB and 0.7 GiB for them in objects of 1 MiB and more.

## Prior Decisions

- c2f1d9e9 (2026-12-14, commit): "Review 7231002e-01-findings.md caught UTF-16 lone/split surrogate corruption in joinParts because Goja Export()/.String() runs utf16.Decode and replaces unpaired surrogates with U+FFFD." — bearing: supports
- 261214-feat-ws-do-internal-ceiling-and-outer-scratch-spill (2026-12-14, Decisions): "Set the inner ws/do safety ceiling to 4 MiB ... align Goja hardeningScript MaxStringBytes from 1 MiB to 4 MiB" — bearing: supports
- 261203-feat-mcp-ws-do-dsl-and-code-mode (2026-12-04, Result): "pinned goja@cfe4039cb6d7 (latest Go 1.23-compatible revision reusing regexp2 v1.12.0)" — bearing: supports
- ccf614f4 (2026-12-16, commit): "Preserve input schemas and ReturnType so old calls, ws/do format injection and optional compact arguments stay compatible ... The fallback index consumes the first sentence of each wire description" — bearing: constrains
- 9041f6cc (2026-12-14, commit): "TestDoDeclarationSchemaSize failed (ws/do schema 959 > 900 bytes) because the code parameter description grew" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdo/run.go, internal/wsdo/runtime_harden_test.go (or new split test), internal/mcp/toolsot/01_core.d.ts, internal/mcp/tools_generated.go |
| scope.surface | internal | private native split helper inside wsdo hardeningScript plus doc-only ws/doc description for ws/do with unchanged wireDesc |
| scope.new_public_symbol | no | native split helper stays unexported in internal/wsdo; no exported Go symbols added |
| scope.new_type_contract | no | no new Go types, MCP arguments, return shapes, or persisted formats; ECMAScript String.prototype.split contract preserved |
| scope.test_surface | existing | internal/wsdo/runtime_harden_test.go, internal/mcp/tool_catalog_test.go, internal/mcp/do_tool_test.go, internal/mcp/tool_golden_test.go (new split test file optional) |
| complexity.reuse_points | confirmed | harden/hardeningScript initializer closure in run.go#L848-L990 (same pattern as utf8Bytes and install(SP,...)); @wireDesc pattern in toolsot/02_execution.d.ts#L463 |
| complexity.side_effect_risk | moderate | all ws/do scripts execute through the replaced String.prototype.split; fresh per-call VM only, no persistent state mutation |
| risk.correctness | moderate | ECMAScript String.prototype.split edge cases (ToUint32 limit, lone surrogates, non-string receivers/separators, empty separator, Symbol.split fallback) |
| risk.fit | low | follows existing harden() private-callback pattern in run.go#L848-L990 and toolsot @wireDesc + go generate ./internal/mcp pattern |
| risk.test | moderate | needs side-by-side comparison vs built-in, explicit ECMAScript lone-surrogate assertions, helper non-reachability, allocation bound, and tools_generated freshness/golden parity |
| risk.security_or_contract | moderate | sandbox hardening invariant (non-writable/non-configurable before prototype freeze; helper unreachable from user code) and 900-byte do wire schema cap |

## Phases

### Phase 1: Native `split()` for string separators, and a usage hint

1. Add the native `split()` helper and `hardeningScript` wrapper in
   `agents-plugin-tool/internal/wsdo/run.go` as in `(8503)`, `(8512)`, `(8513)` (same
   result as the ECMAScript standard, with lone-surrogate preservation / UTF-16 code-unit
   matching as the one intended difference from the current goja built-in), and `(8514)`
   (native `ToUint32` for primitive number `limit`; built-in fallback for other
   non-`undefined` limit values).
2. Add the usage hint of `(8515)` in `agents-plugin-tool/internal/mcp/toolsot/01_core.d.ts`
   (`function do_`): process large pages one at a time instead of joining them first,
   keeping today's wire description as `@wireDesc`, and regenerate
   `agents-plugin-tool/internal/mcp/tools_generated.go` via `go generate ./internal/mcp`.

**Verification**

- A comparison test runs each case against the built-in and requires equal results, for
  ASCII and non-ASCII strings: separator missing, at the start, at the end, repeated,
  longer than one character, partly matching, and longer than the string; an empty
  string; an empty and an undefined separator; limits of `0`, `1`, more than the piece
  count, negative, fractional, `NaN`, `Infinity`, `undefined`, and non-number limit values
  (e.g. string/object fallback); a RegExp separator; an object with `Symbol.split`; a
  number as separator; a number and an array as receiver; `null` as receiver (the same
  error).
- Lone surrogates in text and separator produce the same result as the ECMAScript standard
  per `(8513)` (asserted with explicit expected code units rather than against goja's
  `U+FFFD`-replacing built-in, covering e.g. `'a\ud800b,c'.split(',')`,
  `'\ud83d\ude00x'.split('\ud83d')`, and `'\ud800a\udc00'.split('\ud800')`).
- User code cannot replace `String.prototype.split`, and cannot reach the native helper
  (matching the hidden-helper assertions in `runtime_harden_test.go#L246-L265`).
- An allocation test splits a non-ASCII string of a few MiB and requires total allocation
  below a generous multiple of its UTF-16 size, for example 6 times. The current code
  needs more than 10 times. Post-landing daemon or RSS re-measurement gates any follow-up
  cap/limit work under `(8503)`, not closure of Phase 1.
- Codegen, schema-size, and `ws/doc` checks pass: `TestToolsGeneratedFreshness`
  (`internal/mcp/tool_catalog_test.go`), `TestDoDeclarationSchemaSize`
  (`internal/mcp/do_tool_test.go`), `TestToolsGoldenParity`
  (`internal/mcp/tool_golden_test.go`), and `ws/doc` lookup for `do` returns the usage
  hint while the listed wire description stays unchanged.

### Result (87934d5848) - 2026-12-26

**Landed**

- `379ab200dd`: Added the paging usage hint to `ws/doc` (`agents-plugin-tool/internal/mcp/toolsot/01_core.d.ts`, `function do_`) while preserving the existing listed wire description as `@wireDesc`, regenerated `agents-plugin-tool/internal/mcp/tools_generated.go`, and added `TestDoDocDescriptionAndWireDesc` in `agents-plugin-tool/internal/mcp/do_tool_test.go`.
- `058e0459df`: Implemented native UTF-16 `splitGojaString` (single-unit scan + KMP multi-unit scan, `Substring` piece slicing preserving ASCII pieces as ASCII strings, `ecToUint32` for ECMAScript `ToUint32` numeric limits) and installed non-writable/non-configurable `String.prototype.split` via `hardeningScript` in `agents-plugin-tool/internal/wsdo/run.go` (forwarding non-primitive-string receivers/separators, empty separators, RegExp/`Symbol.split`, and non-number/non-`undefined` limits to `origSplit` unchanged), plus comparison, lone-surrogate, hardening, and allocation tests in `agents-plugin-tool/internal/wsdo/split_test.go`.
- `980157388a`: Regenerated `agents-plugin-tool/internal/mcp/testdata/return-shapes/baseline.json` (only `do`'s `detail_json_sha256` and `detail_text_sha256` changed).
- `87934d5848`: Integrated `develop` at `86d74e5a4dc0e2d3cb3d95349cc11c1136d7ddd2` and cleanly regenerated `tools_generated.go` and `testdata/return-shapes/baseline.json` (no hand-merge).

**Nine-page benchmark (`wsl-build`, Linux)**

Fixture: 9 pages, 30.90 MiB UTF-8, 28,549,954 UTF-16 code units (54.45 MiB UTF-16), 320,787 lines. Subprocess heap measurements ran in a fresh process holding 1,150 MiB of live data (3 rounds).

| Case | Before (built-in `split()`) | After (native `split()`) |
|---|---|---|
| Isolated `+=` + `split()` (`TotalAlloc`) | 1,027.3–1,027.4 MiB | 431.8–431.9 MiB |
| Isolated `+=` + `split()` (elapsed) | 306–421 ms | 125–192 ms |
| 1 script, 1,150 MiB live (`HeapInuse` rise) | 1,028.5, 1,028.6, 1,028.5 MiB | 433.1, 433.0, 433.0 MiB |
| 1 script, 1,150 MiB live (`HeapSys` rise) | 1,027.9, 1,027.9, 1,027.9 MiB | 435.9, 435.9, 435.9 MiB |
| 4 concurrent, 1,150 MiB live (`TotalAlloc`) | 4,109.2 MiB | 1,727.4 MiB |
| 4 concurrent, 1,150 MiB live (`HeapInuse` rise) | 1,844.2, 1,919.5, 2,087.8 MiB | 1,039.4, 1,039.1, 886.3 MiB |
| 4 concurrent, 1,150 MiB live (`HeapSys` rise) | 3,079.7, 2,819.6, 2,639.6 MiB | 1,343.7, 1,043.8, 1,287.7 MiB |
| `TestNativeSplitAllocation` (5.83 MiB UTF-16) | 75.7 MiB (12.98x) | 9.87 MiB (1.69x) |

**Top five `alloc_space` inside `wsdo.Run` (after fix, 431.9 MiB = 442,257.35 kB total; fixture builder 31,688.85 kB excluded; rank 6 `Runtime.NewArray` 4.9 MiB)**

| Rank | Site | Flat MiB (kB) | % of `wsdo.Run` | Cause |
|---:|---|---:|---:|---|
| 1 | `github.com/dop251/goja.unicodeString.Concat` | 272.6 (279,096.19) | 63.1% | Quadratic `+=` UTF-16 copies across pages 2..9 |
| 2 | `github.com/dop251/goja.unicodeString.Substring` | 66.1 (67,665.80) | 15.3% | Per-piece UTF-16 copies for 320,787 non-ASCII lines |
| 3 | `github.com/dop251/goja/unistring.Scan` | 54.5 (55,792.09) | 12.6% | First-time UTF-8 to UTF-16 scan of the 9 imported pages |
| 4 | `github.com/kang-sw/devenv/internal/wsdo.splitGojaString.func1` | 27.1 (27,714.36) | 6.3% | `parts []any` append growth and interface boxing (320,787 pieces) |
| 5 | `github.com/dop251/goja.asciiString.Concat` | 6.1 (6,200.02) | 1.4% | First `"" += page0` conversion copy |

**`Array.prototype.join("")` measurement (`wsl-build`, no product change)**

- Nine-page fixture (30.90 MiB UTF-8) at default `MaxStringBytes` (4 MiB): `buf.join("")` throws `RangeError: sandbox allocation limit exceeded` (`hardeningScript` guards `Array.prototype.join` at 4 MiB; 12.9 MiB allocated / 32 ms before throwing).
- Nine-page fixture with `MaxStringBytes` raised to 64 MiB (measurement only): 359.1 MiB across 3 rounds (197–267 ms) vs 431.9 MiB (125–192 ms) for `+=`.
- Smaller nine-page fixture (3.09 MiB UTF-8, fits under 4 MiB cap): `+=` 43.7 MiB (17 ms) vs `buf.join("")` 36.6 MiB (18 ms).
- Decision: kept the `ws/doc` hint focused on processing large paged results one page at a time rather than recommending `Array.join("")`, since `join("")` throws `RangeError` above 4 MiB in `ws/do`.

**Verification (post-integration HEAD `87934d5848`)**

- `wsl-build` (`env -u GOTMPDIR -u WS_MCP_NAMESPACE`): `go vet ./internal/wsdo ./internal/mcp` (Linux and `GOOS=windows`) — PASS.
- `wsl-build`: `go test -count=1 ./internal/wsdo` — PASS (3.870s).
- `wsl-build`: `go test -race -count=1 -run '^(TestNativeSplit|TestRuntimeHarden)' ./internal/wsdo` — PASS (3.063s).
- `wsl-build`: `go test -count=1 ./internal/mcp -run '^(TestToolsGeneratedFreshness|TestDoDeclarationSchemaSize|TestToolsGoldenParity|TestToolBriefByteCapRatchet|TestToolBriefDescriptionNonDuplicationRatchet|TestDoDocDescriptionAndWireDesc|TestDocReturnShapePreservesExistingSurfaces|TestDo|TestDoc)'` — PASS (40.438s).
- Local: `go test -count=1 -short ./internal/wstestutil` — PASS (9.443s).

**Review**

- Round 1 FULL (`:large`, 4 lenses) over `be2556640c..980157388a`: clean across correctness (0 minor), fit (1 minor), test (4 minor), and performance (2 minor); no escalations.
- Post-integration `code-review-fit:large` over `86d74e5a4d..87934d5848`: clean (1 minor carried over); receipt recorded on `87934d5848`; no escalations.
- Minor notes (optional, unfixed per review phase): comment explaining object-literal method form at `run.go:1098`; `parts` slice growth/boxing (`run.go:948`) and `arguments` allocation in `origSplit.apply` (`run.go:1100`); additional test assertions in `split_test.go` (host-delivered text, cancel/limit test, ASCII-piece representation pin, built-in >6x assertion).
