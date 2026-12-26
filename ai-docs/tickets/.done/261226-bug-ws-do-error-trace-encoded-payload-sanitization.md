---
title: "ws/do 에러 본문 및 자동 트레이스 요약의 Base64·인코딩 페이로드 모델 노출 마스킹"
related:
  261226-bug-ws-do-split-non-ascii-allocation: "same files (internal/wsdo/run.go), disjoint hunks: that ticket edits hardeningScript, this one the error formatting call in Run; neither blocks the other"
  261214-feat-ws-do-internal-ceiling-and-outer-scratch-spill: "raised inner payloads to 4 MiB; scripts hold multi-MB encoded payloads that error and trace text can echo"
  261224-feat-ws-curl-domain-auth-store-and-secret-modal: "concurrent active work also touches internal/mcp/do_tool.go and internal/wsredact/redact.go; disjoint/rebaseable, no blocked-by needed"
  261226-bug-ws-mcp-pi-token-hardening-and-allowlist: "concurrent active work on impl/develop/guy-dares-fog (Phase 3) also touches internal/wsredact and internal/mcp/do_tool.go; disjoint/rebaseable, no blocked-by needed"
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 27a67d9350674456
sage-review-design-reviewed: 27a67d9350674456
promoted: 2026-12-26
completed: 2026-12-27
---

# Encoded payloads leak into model-facing ws/do error text and trace previews

## Background

A ws/do script may inspect large encoded data and return only a summary. When it fails,
or when its trace is shown, raw Base64 still reaches the model. A playground audit
(2026-12-26) saw about 1,784 raw Base64 characters echoed from `transcript.read`
continuation chunks: they started in the middle of the Base64 (no `data:` header) and
held escaped newlines (`\n`) and 76-character MIME wrapping. The script had failed with
`RangeError: sandbox allocation limit exceeded`.

Paths are under `agents-plugin-tool/internal/`; line numbers are evidence at `e034600c4f`.

- **Primary error path has no filter at all.** `formatError` (`wsdo/format.go#L139-L168`,
  wrapped by exported `FormatError` at `#L131-L137`) writes the primary error, the cleanup
  error and each diagnostic through `formatOneLine` (`#L330-L332`) only: no credential
  redaction, no session-key scrub, no payload elision. `Run` (`wsdo/run.go#L43`, inside its
  deferred formatter `#L37-L47`) builds `Result.Formatted` from `FormatError` (`FormatResult`
  at `wsdo/format.go#L49` also calls `formatError`), and `mcp/do_tool.go#L499-L500` returns
  that text for every failed script. `formatOneLine` also turns newlines into spaces.
- **Trace summaries are redacted but not elided.** `doPreview` (`mcp/do_tool.go#L658-L664`)
  runs `ScrubSessionKeys`, then `RedactCredentials`, then cuts at 512 bytes. Its direct
  callers (`#L679`, `#L709`, `#L761`, `#L790`) are the argument preview (also reused by the
  live activity path at `#L735-L740`), the audit result row, the trace summary and the
  warning summary.
- **Some trace summaries bypass `doPreview`.** `wsdo/run.go#L679-L682` falls back to
  `res.Err.Error()` when the summary is empty, and `wsdo/state_bridge.go#L216-L224`
  (`#L220-L223`) writes its own. All of them pass through `boundedResponse`
  (`wsdo/format.go#L284-L328`, 512-byte trace summary cut at `#L310-L313`).
- **No rule covers encoded data**, and `RedactCredentials` covers less than its callers may
  assume: `wsredact.Credentials` (`wsredact/redact.go#L129-L142`, `#L152-L163`) omits the
  `jwt` (`#L87`, currently `{0,2}` matching dot-less `eyJ...`) and `private_key_block`
  (`#L90`, body capture retaining `BEGIN`/`END` lines) rules, which only
  `wsredact.Secrets`/`Redact` apply. A bare JWT or a PEM private key is not masked in ws/do
  output today.

## Decisions

- **(8346) [confirmed, Owner]** Two tickets. This one (priority 1, Go backend only) removes
  encoded payloads from model-facing ws/do error text and trace previews. Audit UI metrics
  separation and encoded-payload collapsing go to a separate follow-up ticket.
- **(9550) [confirmed, technical, auto-confirmed]** The elision helper lives in
  `internal/wsredact`. That package imports no internal package, and `internal/wsdo`
  imports none outside tests, so `wsdo` and `mcp` can both use it without a cycle. It is
  applied at:
  1. the primary error, cleanup error and diagnostic messages in `formatError`, before
     `formatOneLine` (so line breaks are still visible) and before any truncation;
  2. every trace entry summary in `boundedResponse`, before `formatOneLine` and the
     512-byte cut; this is the common point for all summary sources;
  3. `doPreview`, before its cut.

  Elision in (1) and (2) happens inside `wsdo`, so direct `wsdo.Run` and `FormatError`
  callers get it without configuration.
  - Rejected: a helper inside `internal/wsdo` (the rule is display redaction, and
    `wsredact` is where those rules live).
  - Rejected: filtering only `doPreview` (leaves the primary error path, the larger leak,
    raw).
  - Rejected: filtering `Result.Formatted` after assembly (truncation has already cut runs,
    and the success return body would be altered).
  - Rejected: adding the rule to `wsredact.Credentials` or `Secrets` (would change
    `ws/curl`, `daemon.curl`, `daemon.dom`, dashboard displays and the shared browser
    mirror fixture).
- **(9551) [confirmed, technical, auto-confirmed]** Detection rules *(refined by `(9556)`)*.
  - *Alphabet:* `A-Z a-z 0-9 + / - _` (standard and URL-safe), plus up to two trailing `=`.
  - *Block:* a maximal run of alphabet bytes, continued across one line break when the run
    on at least one side of the break is 60 bytes or longer (covers 64- and 76-character
    wrapping, a partial first line and a short last line) — subject to `(9556)`'s
    lowercase-hex non-join rule and `-----` block boundary. A line break is a real `\n` or
    `\r\n`, or the escaped text `\n` / `\r\n` with any number of leading backslashes
    (nested JSON). The escape is consumed as a break, never as the letter `n` or `r`. Up to
    8 spaces or tabs after a break belong to the break.
  - *Length* N counts alphabet bytes and padding, not breaks.
  - *Data URI:* `data:<mime>[;params];base64,` (case-insensitive, header at most 128 bytes)
    followed by a block with N ≥ 32 becomes `data:<mime>[;params];base64,[omitted: N chars]`.
  - *Raw block* (no header needed): replaced by `[omitted: N chars]` when N ≥ 128 and either
    - it has both an upper-case and a lower-case letter, and the class (upper, lower,
      digit, other) changes between adjacent alphabet bytes in at least 40% of the pairs
      *(raised to 50% and scoped to at least one ≥60-byte run by `(9556)`)*;
      or
    - it holds 64 or more consecutive `A` or `/` (zero-filled or `0xFF`-filled binary).

    A block may start at byte 0 of the text or after any non-alphabet byte or escape
    (quote, colon, space), so continuation chunks cut mid-Base64 are covered.
  - *Must stay unchanged:* 40-hex git SHAs and a list of 64-hex digests one per line;
    UUIDs and short tokens; long lower-case and CamelCase identifiers; long file paths and
    ordinary URLs; a list of short words or paths one per line; English and Korean prose.
  - *Accepted limits:* a chunk shorter than 128 characters stays visible; a long opaque
    mixed-case token in a URL is elided; a short word on the line right after a wrapped
    block can be elided with it; sparse low-entropy binary payloads without 64 consecutive
    `A`/`/` and heavily space-dominated Base64 chunks (`ICAg...`) can stay visible *(see
    `(9556)`)*.
  - Rejected: detecting only `data:` URIs (the observed leak had no header).
  - Rejected: a length threshold alone (mangles long paths, identifiers and hex lists).
  - Rejected: joining every adjacent line (word lists would merge into one block).
- **(9552) [confirmed, technical, auto-confirmed]** Order and reach.
  - Secrets are masked first, elision second, truncation last. On the three paths of
    `(9550)`, ws/do applies: the session-key scrub, `RedactCredentials`, and masking of PEM
    private key blocks and of JWTs (at least one `.` after the `eyJ` head) as
    `[REDACTED]`. So a key or token is reported as a secret, not as an omitted payload.
    A dot-less `eyJ...` run is ordinary Base64 of JSON and is left to elision.
  - PEM and JWT masking is added for ws/do output only, reusing the existing `wsredact`
    patterns; `Credentials` and `Secrets` keep their behavior.
  - The primary error path gains the scrub and credential masking it lacks today. `wsdo`
    has no session keys, so `mcp` supplies that step to `wsdo` (for example a `RunOptions`
    function); the plumbing shape is the implementer's choice. Error text from a caller
    that supplies nothing is still elided.
  - Warning summaries and static diagnostics are covered by these paths.
  - Not altered: values inside the script, including the message a `catch` sees; the outer
    `return` value of a successful run and its spill file; the input-schema appendix; and
    the split-base refusal, which stays verbatim.
  - Rejected: sanitizing inner tool results or JS error objects (breaks scripts that
    process or intentionally return Base64).
- **(9553) [confirmed, technical, auto-confirmed]** The elision scan is one linear pass over
  bytes with no regular expression. It reads the whole text (inner payloads are capped at
  4 MiB, and `N` needs the full run), and returns the input without allocating when nothing
  matches. PEM and JWT patterns are compiled once at package level.
  - Rejected: a fixed input window (would report wrong lengths and cut runs); per-call
    regex compilation or a backtracking-style pattern.
- **(9554) [confirmed, technical, auto-confirmed]** Compatibility T0 (transparent): only the
  wording of model-facing ws/do error, trace and preview text changes. No tool schema,
  `/mcp` hello, stored format, tracker event or manifest field changes. No row is added to
  the `release-compatibility.md` table.
- **(9555) [confirmed, technical, auto-confirmed]** Elision in `doPreview` also applies to the
  ws/do argument preview, the live activity preview and the inner-call audit rows. This is
  intended: they are already 512-byte redacted display previews, not raw records. Other
  audit rows and the audit UI belong to the follow-up of `(8346)`.
  - Rejected: a second preview function that keeps audit rows raw.
- **(9556) [confirmed, technical, auto-confirmed]** Refinements to `(9551)`'s detection
  rules to preserve its *Must stay unchanged* guarantees and PEM certificate markers:
  - *Lowercase-hex non-join & per-run qualification:* do not join across a line break when a
    ≥60-byte run on either side consists solely of lowercase hex (`[0-9a-f]+`), and require
    a multi-line raw block to contain at least one ≥60-byte run that itself passes the
    raw-block test (mixed-case + transition rate, or 64 consecutive `A`/`/`). Uppercase hex
    is not excluded because zero-filled Base64 is all `A`. This prevents 64-hex digest lists
    from merging with a capitalized heading, word, or path on an adjacent line.
  - *Transition threshold 50% over 40%:* require adjacent alphabet class transitions in at
    least 50% of pairs (up from 40% in `(9551)`). Long Go CamelCase identifiers peak near
    44.3% and 4-letter-word CamelCase stays strictly under 50%, whereas Base64 averages
    ~60–65%.
  - *PEM marker boundary:* treat `-----` (five or more consecutive `-`) as a block boundary
    so PEM certificate headers/footers (`-----BEGIN CERTIFICATE-----` /
    `-----END CERTIFICATE-----`) are preserved and `N` counts only the encoded body.
  - *Accepted limit (sparse/space-dominated low-entropy payloads):* little-endian
    small-integer binary data (e.g. `AQAAAAIAAAADAAAA...`) lacking a 64-byte consecutive
    `A`/`/` run, and short or space-dominated Base64 chunks (long runs of spaces encode to
    repeated `ICAg` at ~49.7% transitions), can stay visible.
  - Rejected: excluding uppercase hex (misses zero-filled Base64); adding an overall `A`/`/`
    percentage rule (unneeded false-positive surface for an unobserved case); letting PEM
    certificate markers merge into `[omitted: N chars]`.
- **(9557) [confirmed, technical, auto-confirmed]** Refinements to `(9552)` for the spill
  re-format path and shared `mcp` secret-masking helper:
  - *Spill re-format path:* when `handleDo` re-formats a large successful return via
    `wsdo.FormatResult` (`mcp/do_tool.go#L468-L472`), trace summaries on `Result` must still
    pass through the `mcp`-supplied secret-masking hook without changing `FormatResult`'s
    signature (for example by sanitizing trace summaries stored on `Result.Trace` or
    carrying the hook on `Result`).
  - *Shared `mcp` masking helper:* build session-key scrub, `RedactCredentials`, PEM, and
    JWT masking as one shared `mcp` function used by both `doPreview` and the `wsdo`
    error-path hook, so Phase 3 of `261226-bug-ws-mcp-pi-token-hardening-and-allowlist`
    (exact live-token masking) reaches the error path automatically regardless of landing
    order.
  - Rejected: applying the hook only in `Run`'s deferred formatter (misses trace summaries
    on spilled returns); duplicating the masking pipeline between `doPreview` and the `wsdo`
    hook.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- The placeholder is shipped output: it names nothing specific to this repository.
- Best effort, like the rest of `wsredact`: it bounds accidental exposure and is not a
  security boundary.
- Active concurrent branches for `261224-feat-ws-curl-domain-auth-store-and-secret-modal`
  and `261226-bug-ws-mcp-pi-token-hardening-and-allowlist` (`impl/develop/guy-dares-fog`,
  Phase 3) also touch `internal/mcp/do_tool.go` and `internal/wsredact`; changes are
  disjoint and rebaseable with no `blocked-by:` ordering, so implementation can start from
  current `develop` without waiting and rebase if either lands first.

## Prior Decisions

- be91800e (2026-12-26, commit): "wsredact.Credentials reuses the distinctive token-shape rules from Secrets plus credential-only rules; CredentialMask \"[REDACTED]\" is the shared sentinel" — bearing: supports
- 2847f1bc (2026-12-26, commit): "maskActive: strings.NewReplacer consumed the earliest match and leaked suffixes of overlapping occurrences; replaced with span union." — bearing: supports
- 508ad56b (2026-12-22, commit): "The inner JS exception needs a complete message. The outer response budgets schema text after the original diagnostic and trace." — bearing: constrains
- 4b99db25 (2026-12-22, commit): "normalize once at the FormatError/formatSuccess/FormatResult entries and pass pre-resolved budgets through a boundedResponse helper that returns the bounded body with the full baseline" — bearing: constrains
- 261204-bug-code-mode-child-double-surface-and-readonly-catalog (2026-12-04, Decisions): "(2226) — Deduplicate static-validation FormatError header in wsdo.Run while preserving Validate() and direct FormatError() contracts." — bearing: constrains
- a4ef8668 (2026-12-04, commit): "Use one authoritative dispatch pipeline with a side-effect-free preflight mode rather than copying a script-specific subset of security gates." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsredact/ (elision + ws/do PEM/JWT masking + tests), internal/wsdo/format.go, internal/wsdo/run.go, internal/wsdo/types.go, internal/mcp/do_tool.go, plus wsdo/mcp tests |
| scope.surface | cross-module | adds exported wsredact helper(s) consumed by internal/wsdo and internal/mcp; adds optional sanitization plumbing on internal/wsdo.RunOptions |
| scope.new_public_symbol | yes | new exported elision and ws/do PEM/JWT masking helper(s) in internal/wsredact; optional sanitizer hook on internal/wsdo.RunOptions (preserving FormatError/FormatResult signatures) |
| scope.new_type_contract | no | no new MCP tool arguments, return schemas, tracker events, or persisted formats; existing FormatError/FormatResult and wsredact.Credentials/Secrets contracts unchanged |
| scope.test_surface | existing | agents-plugin-tool/internal/wsredact/redact_test.go (or new elide test), internal/wsdo/format_test.go, internal/wsdo/run_test.go, internal/mcp/do_tool_test.go, internal/mcp/do_trace_test.go |
| complexity.reuse_points | confirmed | wsredact.CredentialMask and private_key_block/jwt rules (wsredact/redact.go#L87-L90, #L110); wsdo.formatError/boundedResponse (wsdo/format.go#L139-L168, #L284-L328); mcp.doPreview (mcp/do_tool.go#L658-L664) |
| complexity.side_effect_risk | moderate | filters model-facing error text, trace previews, argument previews, and inner-call audit previews for every ws/do script; must keep JS catch errors, successful return bodies/spills, schema appendices, and split-base refusals unaltered |
| risk.correctness | moderate | linear byte scanner edge cases: escaped vs real line breaks (including nested JSON), 60-byte wrap continuation with lowercase-hex non-join and PEM `-----` boundary, 50% class-transition heuristic vs false positives (hex SHAs, paths, URLs, CamelCase, prose), dotted-JWT vs dot-less eyJ precedence |
| risk.fit | low | wsredact imports only stdlib and wsdo has zero internal production imports, so wsdo and mcp both import wsredact without cycles; leaves wsredact.Credentials/Secrets and shared browser mirror fixture untouched |
| risk.test | moderate | needs exhaustive elision/false-positive table tests, secret-before-elision precedence tests, end-to-end ws/do OOM/throw/cleanup/trace error-path tests, and byte-for-byte unaltered success/catch assertions |
| risk.security_or_contract | moderate | secret-masking precedence (session key, Credentials, PEM/JWT before elision before truncation), preserving verbatim split-base refusal and schema appendix, and keeping wsredact.Credentials shared fixture unchanged |

## Phases

### Phase 1: Elide encoded payloads in ws/do error text and previews

Deliverables:

1. The `(9551)`/`(9553)`/`(9556)` elision helper and the ws/do-only PEM/JWT masking
   (reusing `private_key_block` and using a dotted `{1,2}` JWT variant while leaving
   `wsredact.Credentials`/`Secrets` unchanged) in `internal/wsredact`, with table tests.
2. `formatError` and `boundedResponse` in `internal/wsdo` apply them as in `(9550)`,
   `(9552)`, and `(9557)` (covering both `Run` and `FormatResult` spill re-formatting while
   preserving `FormatError` and `FormatResult` signatures).
3. One shared `mcp` secret-masking helper in `internal/mcp/do_tool.go` (`(9557)`) serves
   both `doPreview` (before elision and its 512-byte cut) and the error/trace-path hook
   supplied to `wsdo`.

Verification cases:

- Elided: a mid-Base64 chunk starting at byte 0 and one right after `"text":"`; a block
  with escaped `\n` and one with escaped `\r\n`, also doubly escaped; 76- and
  64-character real wrapping; URL-safe Base64; a zero-filled block; a data URI keeping its
  MIME prefix; a PEM certificate block (`-----BEGIN CERTIFICATE-----` /
  `-----END CERTIFICATE-----`) keeping its markers intact while eliding the body. Use
  realistic non-space-dominated payloads (not repeated spaces/`ICAg`), and assert the
  reported N and that no 128-character payload substring remains.
- Unchanged: every item of *Must stay unchanged* in `(9551)`, with inputs of 128
  characters or more where the item can be that long — including a list of 64-hex digests
  one per line with a capitalized heading, word, or path before and after (e.g. `Digests`,
  `Total`, `Done`, `/Users/me/Projects/app/build`), and a 128+ character CamelCase
  identifier made of 4-letter words (and realistic Go test-name style identifiers).
- Precedence: a PEM private key and a dotted JWT come out as `[REDACTED]`; a data URI whose
  Base64 starts with `eyJ` comes out as an omitted payload.
- Error and spill paths: a script receives a Base64 chunk, then fails with
  `RangeError: sandbox allocation limit exceeded`; the output keeps that message and the
  trace lines and holds no payload run. A script that throws the chunk as its error
  message, a cleanup error carrying it, and a session key and Bearer token in an error are
  filtered too. A large successful return that spills via `wsdo.FormatResult` with
  `trace: true` (or a warning) still applies secret masking and elision to trace summaries
  while writing the spilled return file byte-for-byte unaltered.
- Not altered: a successful script returns the same Base64 byte-for-byte, and a `catch`
  block sees the unfiltered message and can return it.

Commands, from `agents-plugin-tool/` (pure string logic, so no `-race` run):

- `go test -count=1 ./internal/wsredact/ ./internal/wsdo/`
- `go test -count=1 -run '^TestDo' ./internal/mcp`
- `go vet ./internal/wsredact ./internal/wsdo ./internal/mcp`

### Result (6134976c0d) - 2026-12-27

Landed Phase 1 across `internal/wsredact`, `internal/wsdo`, and `internal/mcp` (compatibility tier T0; `develop` `76aefd3609ea` integrated into the branch before review):

- **`internal/wsredact` (`elide.go`, `redact.go`, `elide_test.go`):**
  - Added linear single-pass `ElideEncodedPayloads` implementing `(9551)`, `(9553)`, and `(9556)` (0-allocation no-match path, data URI headers up to 128 bytes, raw blocks ≥128 chars with ≥50% class transitions or 64 consecutive `A`/`/`, 60-byte wrap continuation across real and nested-JSON escaped `\n`/`\r\n`, lowercase-hex non-join + per-run qualification, PEM `-----` boundaries, exact `data:` scheme boundary).
  - Added `DoCredentials` reusing `credentialRules`, `private_key_block`, and dotted `{1,2}` JWT (`jwt_dotted`) via shared lazy-alloc `maskCredentials` and tightened linear prefilters; left `Credentials` and `Secrets` behavior and shared browser mirror fixtures unchanged.
- **`internal/wsdo` (`types.go`, `format.go`, `run.go`, `format_sanitize_test.go`):**
  - Added `RunOptions.Sanitize` and unexported `Result.sanitize` (preserving `FormatError` and `FormatResult` signatures per `(9557)`).
  - Wired `sanitizeDisplayText` (secrets -> elision -> single-pass `formatOneLine` -> truncation) across `formatError` (primary error, cleanup error, diagnostics), `boundedResponse` (all trace summaries), and `FormatResult` spill re-formatting while keeping JS `catch` values, successful return values/spill files, schema appendices, and split-base refusals unaltered.
- **`internal/mcp` (`do_tool.go`, `do_tool_test.go`, `do_sanitize_test.go`):**
  - Unified secret masking into `(*Server).maskDoSecrets` called by both `(*Server).doPreview` (secrets -> `ElideEncodedPayloads` -> 512-byte cut) and `wsdo.RunOptions.Sanitize` per `(9557)`, so Phase 3 live-token masking from `impl/develop/guy-dares-fog` needs only one hook inside `(*Server).maskDoSecrets`.
  - Tracked registered hyphenated inner `session_key` values (`strings.Contains(innerKey, "-")` + `s.lookupSession`) alongside `callerKey` (capped at 64), preventing exponential multi-pass handle expansion or word garbling from untrusted short keys.
  - Added `formatStrictDoProblem` so `*session_key` argument refusals use parentheses (`relogin_session_key (adapter-only ...)`, `session_key (expected string)`) instead of `: `, avoiding `wslive.ScrubSessionKeys` rewriting diagnostic words into `id:<reply-id>`.

#### 4 MiB Hot-Path Benchmarks (Apple M3 Max, `-benchtime=500ms`)

- **Before (pre-change):**
  - `wsredact.Credentials` `base64_4MiB`: `301.80 ms/op`, `4,368 B/op`, `11 allocs/op`
  - `wsredact.Credentials` `plain_4MiB`: `259.49 ms/op`, `834 B/op`, `1 allocs/op`
  - `wsdo.FormatError` `base64_4MiB`: `18.58 ms/op`, `13,917,528 B/op` (13.27 MiB), `41 allocs/op`
  - `wsdo.FormatError` `plain_4MiB`: `23.86 ms/op`, `41,901,753 B/op` (39.96 MiB), `51 allocs/op`
- **After (post-change, `wsredact`/`wsdo` unchanged through `6134976c0d`):**
  - `wsredact.DoCredentials` `base64_4MiB`: `19.5 ms/op`, `0 B/op`, `0 allocs/op` (~15× faster vs old prefilters)
  - `wsredact.DoCredentials` `plain_4MiB`: `19.4 ms/op`, `0 B/op`, `0 allocs/op` (~13× faster vs old prefilters)
  - `wsredact.ElideEncodedPayloads` `base64_4MiB`: `17.4 ms/op`, `48 B/op`, `2 allocs/op`
  - `wsredact.ElideEncodedPayloads` `plain_4MiB`: `14.2 ms/op`, `0 B/op`, `0 allocs/op`
  - `wsdo.FormatError` `base64_4MiB`: `37.44 ms/op`, `1,091 B/op`, `10 allocs/op` (allocation down from 13.27 MiB to 1.1 KiB)
  - `wsdo.FormatError` `plain_4MiB`: `40.97 ms/op`, `8,571,412 B/op` (8.17 MiB), `19 allocs/op` (allocation down from 39.96 MiB to 8.17 MiB)

#### Verification (`6134976c0d`)

- `env -u GOTMPDIR go test -count=1 ./internal/wsredact/ ./internal/wsdo/`: pass (`wsredact` 0.164s, `wsdo` 2.767s on `wsl-build`; also passed locally)
- `env -u GOTMPDIR go test -count=1 -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' ./internal/wstestutil`: pass (9.106s on `wsl-build`; also passed locally)
- `env -u GOTMPDIR go test -count=1 -run '^TestDo' ./internal/mcp`: pass (38.319s on `wsl-build`)
- `env -u GOTMPDIR go vet ./internal/wsredact ./internal/wsdo ./internal/mcp` and `GOOS=windows go vet`: clean
- `gofmt -l` on all changed files: clean
- Full partitioned review (4 `:large` lenses, `76aefd3609ea..6134976c0db3`): Round 1 Correctness & Test clean at `fd91aea854`; Round 1 Fit & Performance Important findings fixed in `6134976c0db3` and verified clean in Round 2 with clean `review.receipt` records at `6134976c0db3`.

#### Decisions & Merge Notes

- Kept `internal/wsredact/redact.go` package doc and `Redact` lines untouched and placed `(*Server).maskDoSecrets` above `(*Server).doPreview` to keep merges with `impl/develop/guy-dares-fog` clean; when integrating `guy-dares-fog`, keep this branch's `(*Server).doPreview` and move `s.liveTokens.Mask` into `(*Server).maskDoSecrets`.
- Accepted edge limits aligned with `(9551)`/`(9556)`: other JSON escapes (e.g. `\t`) are not line breaks; a wrapped block diluted below 50% transitions by a long adjacent low-transition line stays visible; `data:;base64,` with empty MIME counts as a data URI.
