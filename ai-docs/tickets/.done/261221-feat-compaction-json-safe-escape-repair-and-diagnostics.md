---
title: "압축 JSON 안전 이스케이프 복구와 실패 진단 보존"
related:
  261218-bug-compaction-strict-fold-json-extraction: preserved intact — its fenced/wrapped extraction fast path becomes Tier 1 of the decode flow below
  261216-bug-compaction-fold-native-window-and-empty-guard: preserved intact — (4951)=a / (4955)=a anti-truncation, anti-echo, and anti-empty invariants remain fail-closed
  261215-feat-compaction-balanced-sequential-folding: preserved intact — (4736)=a closed seven-field JSON contract unchanged
  261205-feat-compaction-summary-carryover-and-rolling-dialog: preserved intact — D5 carryover contract unchanged
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 712454cdca3bf170
sage-review-completeness-reviewed: 712454cdca3bf170
completed: 2026-12-21
---

# Compaction JSON Safe Escape Repair and Preserved Diagnostics

## Background

Owner decision `(6439)=a` (2026-12-21) pivots away from switching the compaction output format (superseding `(6431)=a`) and instead keeps the existing seven-field JSON contract completely intact, adding a deterministic fail-closed safe escape repair pass plus preserved sanitized diagnostics.

Incident evidence (caller-reported from Office PC live ephemeral audit, 2026-12-21; not independently replayable from this checkout): the AgY compaction call `ep_8c1ef0c2c11f821b` (`gemini-helium`, ~35.8s, 13,900 chars, non-truncated, clean closing `}`) failed attempt 1 with bare `rejected_summary` because a verbatim transcript fragment `on="ticket:..."` inside `residual_details` contained unescaped `"` quotes. Attempt 2 retried blind (+29s) and succeeded. The reply was valid in intent and shape; only JSON string escaping was broken, and the failure discarded every clue about why.

Current source anatomy of the opacity (origin/develop @ ebb6071bfc90; lines are claim evidence, not edit targets):

- `decodeFoldUpdate` (`agents-plugin-tool/internal/wsagent/compaction_fold_validation.go:16-76`) returns bare `nil` for every failure class: oversized/invalid UTF-8 (`:17-19`), extraction failure (`:20-23`), non-`{` first token (`:25-27`), unknown or duplicate key (`:41-45`), non-string/non-null value (`:50-56`), normalized size blowout (`:64-66`), and trailing data (`:69-74`).
- `foldValidator.validate` (`compaction_fold_validation.go:96-99`) maps that `nil` to `EphemeralErrRejectedSummary`, and `:106-111` maps an unchanged echo to the same bare class on substantive windows.
- `validatedAttempt` (`compaction_fold_validation.go:126-132`) converts rejection to the sentinel `errRejectedSummary` (`pooled_compaction.go:25`, `errors.New(EphemeralErrRejectedSummary)`), whose `Error()` is exactly the opaque string `rejected_summary`.
- The ephemeral pool records `errText: err.Error()` (`ephemeral_pool.go:761-772`, recording at `:751-772`), so `ephemeralFinishSpec.errText` / `EphemeralCallDetail.Error` (ephemeral audit error text alongside `error_code`, surfaced through `ephemeral_log.go:153,295-306`) and `dashboard.log` carry no reason, field, or position.
- Attempt 2 appends only the fixed `summaryRepairSuffix` (`compaction_fold.go:19`) at `compaction_fold.go:314-320`, so the model retries with no actionable feedback.
- `extractJSONReply` (`agents-plugin-tool/internal/wsagent/ephemeral_pool.go#L1083-L1145`) accepts only a candidate that passes `decodeSingleJSON`. Its balanced-span scanner (`ephemeral_pool.go#L1149-L1182`) leaves string mode at an unescaped quote, but paired inner quotes can restore string state; brace miscounting is not guaranteed. Malformed string escaping is still rejected by candidate JSON validation (`ephemeral_pool.go#L1131-L1133`). Tier 2 therefore needs its own candidate check and must not loosen the shared extractor used by `validateResponseJSON` (`:1225`) and zero-delta normalization (`pooled_compaction.go:364`).

## Decisions

- (6441) Technical clarification (auto-confirmed from design reviewer autonomous issue): use the same bounded maximum suffix-plus-diagnostic reserve in `summaryFoldInput.snapshotBytes` (`compaction_fold_input.go:26`) and every driver planning/dispatch check. Replace `summaryFold.attempt`'s `strings.HasSuffix(prompt, summaryRepairSuffix)` reserve detection (`compaction_fold.go:224`) so a diagnostic-bearing retry is recognized without double charging; update affected constant-suffix test assertions and exact-ceiling cases together. Rejected: keeping constant-suffix detection or updating only dispatch checks, because either misaccounts the variable retry prompt against the existing input ceiling.

- `(6440)=a` (Owner confirmed, 2026-12-21), alongside `(6439)=a`: treat quote + comma + quoted key + colon as a structural JSON boundary regardless of key membership, seen status or value type. Strict re-validation must preserve duplicate/unknown/wrong-type rejection; ambiguous quoted-key prose fails closed to attempt 2. Rejected: the unseen-canonical-key terminator rule, because it could absorb forbidden fields into a valid string and bypass the original rejection contract.

- `(6439)=a`: keep the closed seven-field JSON contract and the Dec 18 `(6075)` extraction behavior (`261218-bug-compaction-strict-fold-json-extraction`), `(4736)=a` (`261215-feat-compaction-balanced-sequential-folding`), `(4951)=a` / `(4955)=a` (`261216-bug-compaction-fold-native-window-and-empty-guard`), and `261205` D5 (`261205-feat-compaction-summary-carryover-and-rolling-dialog`) completely intact. Rejected alternative: switching the compaction output format (`(6431)=a`, superseded) — it would churn the prompt, schema, frozen snapshots, and every downstream reader for a failure that is only string escaping.
- **Compatibility tier: T0 transparent.** No cross-version surface changes: the packaged prompt `compaction-summary.md` (`agents-plugin-wsflow/rsrc/compaction-summary/compaction-summary.md`), `SupervisorStage.Schema` (`supervisor.go:76-81`, wired as `ResponseSchema` at `pooled_compaction.go:590`), and the `ws/compact` MCP tool schema (`mcp/compaction.go:146` `compactTool()`) are untouched. `session_migration_snapshot.go` needs zero changes — it references neither `decodeFoldUpdate`, `extractJSONReply`, `ProseFields`, nor `LeadDraft`, and its frozen stage snapshot only clones the unchanged schema bytes (`session_migration_snapshot.go:344-349`). `BuildCheckpoint` (`wscompact/checkpoint.go:188`) / `ParseCheckpointSummary` (`wscompact/summary.go:322`), the ephemeral audit record shape (`error_code` stays `rejected_summary`; only `ephemeralFinishSpec.errText` / `EphemeralCallDetail.Error` (ephemeral audit error text alongside `error_code`) content becomes informative), and `extractJSONReply` behavior for all other callers are untouched. Old and new binaries therefore interoperate exactly as before.
- **Two-tier decode in the substantive fold path.** Tier 1 (fast path, unchanged): the existing strict decode — `extractJSONReply` plus the closed-key `encoding/json` token validation in `decodeFoldUpdate`. Valid JSON never invokes repair. Tier 2 (safe escape repair) runs only when Tier 1 fails, only for the flat seven-key compaction fold object, and its output must pass the exact same strict decoder (see Phase 1). Zero-delta behavior is unchanged: the non-substantive path keeps its existing lenient `classifyPooledSummary` / `decodePooledSummary` fallback (`compaction_fold_validation.go:88-94`; `pooled_compaction.go:308-311,792-802`) and repair is not inserted there.
- **Preserved sanitized diagnostics.** Stop discarding the decode error to `nil` → bare `rejected_summary`. Produce a compact sanitized diagnostic (closed reason category + canonical field name and/or line/byte-or-column offset where known; zero raw summary text, zero transcript secrets) and propagate it to (1) ephemeral audit `ephemeralFinishSpec.errText` / `EphemeralCallDetail.Error` (ephemeral audit error text alongside `error_code`) and `dashboard.log`, and (2) the attempt-2 repair suffix. The diagnostic must keep `errors.Is(err, errRejectedSummary)` and the existing `rejected_summary` class mapping (`pooled_compaction.go:779-780`) intact — richer text, same code.

## Constraints

- `(6440)=a` alongside `(6439)=a`: Tier 2 must preserve field-shaped syntax as structural regardless of key membership, seen status or value type. Never absorb a duplicate, unknown or wrong-type field into prose to make validation pass; ambiguous quoted-key prose fails closed to attempt 2.

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/, agents-plugin-wsflow/skills/, agents-plugin-tool/internal/wsdoc/conventions/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- `agents-plugin-tool/internal/` → `ai-docs/manuals/release-compatibility.md`: tier is T0 per the evidence in `## Decisions`; record it at implementation time against the landed diff.
- `agents-plugin-tool/` → `ai-docs/manuals/shipped-surface-boundary.md`: the attempt-2 repair suffix is text emitted to a model/agent and must not name this repository's tickets, stems, commit hashes, or repo files. Closed diagnostic categories and canonical field names only.
- `agents-plugin-tool/` → `ai-docs/manuals/performance.md`: repair is a single deterministic in-memory scan (O(n) over the already-bounded reply, `MaxLeadSummaryBytes` = 1 MiB at `wscompact/summary.go:40`); no file I/O, no new process, no extra model call, no new persisted store. Telemetry rides the existing attempt log detail / audit fields, length-bounded.
- `agents-plugin-tool/` → `ai-docs/manuals/testing.md`: new tests follow the unified wait criteria (these are synchronous pure-function/driver tests — no new raw timers, sleeps, or deadline loops; any wait added uses `wstestutil` primitives). Every new test must run in isolation with self-contained setup.
- Budget accounting is part of the contract, not an afterthought: today the attempt-2 reserve is exactly `len(summaryRepairSuffix)` (`compaction_fold.go:221-229`) and `next()` asserts exact prompt accounting against that constant (`compaction_fold.go:210`). A diagnostic-bearing suffix is variable-length, so the reserve/gate must charge a bounded maximum (suffix + bounded diagnostic) everywhere the constant is charged today, including the `attempt > 0` gate at `compaction_fold.go:316`. The diagnostic string itself must have a hard length cap.
- Per (6441), include `compaction_fold_input.go:26` (`snapshotBytes`) in shared reserve accounting. Replace the suffix-ending detection at `compaction_fold.go:224` and adjust existing constant-suffix test expectations; planning and dispatch must agree for both attempts, with the actual retry suffix counted once.
- Fail-closed invariants from `(4951)=a` / `(4955)=a` are preserved wholesale: anti-truncation, anti-refusal-prose, anti-echo (unchanged vs prior on substantive windows, `compaction_fold_validation.go:106-111`), anti-salvage (substantive replies never fall through to the lenient zero-delta decoder), duplicate-key rejection, unknown-key rejection, string-or-null values only, UTF-8 validity, and `MaxLeadSummaryBytes` on both raw and normalized size.

## Prior Art

- `extractJSONReply` (`ephemeral_pool.go:1083-1145`) and its tests (`ephemeral_pool_test.go:2175` table) — Tier 1 extraction; not to be loosened.
- Existing fold validation tests: `compaction_fold_validation_test.go` (`TestSummaryFoldRejectsIneffectiveUpdates` :19, `TestSummaryFoldAcceptsExtractedJSONReplies` :61, `TestSummaryFoldRejectsExtractionCandidates` :93, `TestSummaryFoldZeroDelta` :158), `compaction_fold_driver_test.go`, `pooled_compaction_test.go` (incl. `TestPooledSummaryFailureDetailSanitized` :803).
- Canonical keys and headings: `wscompact.ProseFields()` (`wscompact/summary.go:43-52`).

## Prior Decisions

- 261218-bug-compaction-strict-fold-json-extraction (2026-12-18, commit): "Landed 261218-bug-compaction-strict-fold-json-extraction (T0): routes decodeFoldUpdate through unchanged extractJSONReply after existing UTF-8 and 1 MiB prechecks" — bearing: constrains
- c60e1275bc91 (2026-12-18, commit): "Downstream strict validation still enforces the seven-field ProseFields schema, duplicate/unknown/type/EOF checks, incremental normalized-size budget, and effective-delta gate" — bearing: constrains
- 261216-bug-compaction-fold-native-window-and-empty-guard (2026-12-16, commit): "Keep the two-attempt repair allowance and log every attempt separately from existing pass outcomes." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | compaction_fold_validation.go, compaction_fold.go, existing validation and driver tests |
| scope.surface | internal | Unfinished Phase 1 changes wsagent internals; public schema remains unchanged |
| scope.new_public_symbol | no | Phase 1 proposes internal decoding and diagnostics only |
| scope.new_type_contract | yes | Phase 1 changes decodeFoldUpdate return contract and rejection error wrapping |
| scope.test_surface | existing | agents-plugin-tool/internal/wsagent/compaction_fold_validation_test.go; compaction_fold_driver_test.go |
| complexity.reuse_points | confirmed | decodeFoldUpdate strict validation; extractJSONReply; foldAttemptDetail; ephemeral pool audit |
| complexity.side_effect_risk | moderate | Changes retry prompts, byte reserves and attempt diagnostics |
| risk.correctness | high | Quote-boundary repair must preserve truncation and duplicate-key rejection |
| risk.fit | moderate | New scanner must preserve strict and zero-delta path separation |
| risk.test | high | Ambiguous quoted-key traps and exact-ceiling variable suffix budgets require regression coverage |
| risk.security_or_contract | high | Repair alters acceptance of untrusted summaries and diagnostics must exclude transcript secrets |

## Phases

### Phase 1: Safe Escape Repair Pass and Preserved Diagnostics in the Substantive Fold Decode

**Tier 2 candidate extraction (fail closed before scanning).** Trim whitespace; strip one optional outer Markdown code fence (``` or ```json); require the candidate to start with `{` and end with `}`. Anything else — refusal prose, truncated output without an outer `{ ... }`, prose-wrapped fragments — fails Tier 2 immediately and falls through to the existing attempt-2 retry. Note this is deliberately narrower than Tier 1: prose-wrapped *valid* JSON is already accepted by Tier 1 extraction (Dec 18 `(6075)`), but prose-wrapped *broken-escape* JSON is not repaired, because without the outer braces the scanner has no trustworthy string boundaries.

**Deterministic scanner over the closed seven canonical keys** (`user_preferences`, `working_practices`, `unrecorded_decisions`, `current_work`, `next_step`, `mood_rapport`, `residual_details`; values `string | null`, per `ProseFields()` at `wscompact/summary.go:43-52`). Structural syntax outside string values is copied verbatim; only string-value interiors are repaired:

- *Unescaped quote (`(6440)=a`):* on an unescaped `"` inside a string value, look ahead past optional whitespace. Treat it as the real terminator only if followed by (a) the final `}` at the end of the candidate, or (b) `,` + optional whitespace + a quoted key + optional whitespace + `:`. Boundary (b) is structural regardless of key membership, seen status or value type; do not require an unseen canonical key or a string/null value. Preserve that syntax for the strict decoder to reject duplicate, unknown or wrong-type fields. The quoted-key trap is handled by failing closed: ambiguous in-string field syntax is never absorbed to evade these checks and falls through to attempt 2. In every other case escape the quote as `\"` and continue the string.
- *Invalid backslash escape:* on `\X` inside a string value where `X` is not one of `"`, `\`, `/`, `b`, `f`, `n`, `r`, `t`, or a valid `uXXXX` (4 hex digits) — e.g. Windows paths `D:\Workspace`, `C:\Users` — escape the backslash as `\\`. A trailing lone backslash at string/candidate end fails closed via re-validation.
- *Raw control characters:* escape literal CR, LF, and TAB bytes inside string values to `\r` / `\n` / `\t`. Any other raw control byte (< 0x20) is left for strict re-validation to reject — fail closed.
- *Unterminated string:* reaching candidate end while still inside a string value fails Tier 2. In particular a truncated string that happens to end in a code `}` (e.g. `{"current_work":"new }`, with NO closing quote after `new`, matching the Tier-1 rejection case at `compaction_fold_validation_test.go:102`) must still fail: the `}` is string content, never an object close, and rule (a) above applies only when an actual `"` terminator precedes the final `}`.

**Mandatory strict re-validation.** Pass the repaired bytes through the exact same strict decoder used by Tier 1 — valid JSON, closed seven-key whitelist, duplicate-key rejection, string-or-null values, UTF-8, `MaxLeadSummaryBytes`, and on substantive windows the existing `>= 1 changed nonblank field` effective-change check (`compaction_fold_validation.go:103-111`). If re-validation fails for any reason, Tier 2 fails closed; no partial or salvaged draft escapes. Tier 2 never loosens `extractJSONReply` and never touches the zero-delta lenient path.

**Repair telemetry.** When Tier 2 succeeds, record structured repair telemetry in the existing attempt log detail (`foldAttemptDetail`, `compaction_fold_validation.go:140-142,150-171`): `repaired=true`, a closed kind set (`unescaped_quote` / `invalid_backslash` / `raw_newline`), and counts. Never raw prose or secrets. The success class remains `succeeded`; telemetry must not perturb `summaryRejected` classification.

**Sanitized diagnostics on double failure.** Restructure `decodeFoldUpdate` failure returns (a typed internal result or a diagnostic return alongside the draft) so `foldValidator.validate` can emit one compact diagnostic: a closed reason category from a fixed set (e.g. `oversized`, `invalid_utf8`, `extraction_failed`, `unterminated_string`, `syntax_error`, `unknown_key`, `duplicate_key`, `wrong_type`, `trailing_data`, `empty_update`, `unchanged_echo`), plus the canonical field name and/or line and byte/column offset where the strict decoder knows them. Never echo the unknown key's text, raw reply substrings, or transcript content. Propagate it along both existing channels:

1. Wrap the rejection error so `errors.Is(err, errRejectedSummary)` still holds while `err.Error()` carries the diagnostic; the pool's audit recording (`ephemeral_pool.go:766`) and `foldAttemptDetail` log then surface it in `ephemeralFinishSpec.errText` / `EphemeralCallDetail.Error` (ephemeral audit error text alongside `error_code`) / `dashboard.log` with no shape change.
2. Append a diagnostic clause to the attempt-2 repair suffix (existing suffix at `compaction_fold.go:19`), e.g. `Previous reply rejected: syntax_error field=residual_details line=1 col=812. ...`, so attempt 2 gets actionable feedback (syntax position, duplicate/unknown key, empty/unchanged, truncation) instead of retrying blind. Charge the bounded maximum suffix+diagnostic length in all existing budget accounting (`compaction_fold.go:210,221-229,316`).

Apply (6441) to the planning helper `summaryFoldInput.snapshotBytes` (`compaction_fold_input.go:26`) as well. Replace the old constant-suffix `HasSuffix` reserve detection in `summaryFold.attempt` and its affected test assertions. Verify maximum-length and shorter diagnostics on both attempts at exact fit and one byte over the ceiling; the retry's actual suffix is counted once and never misidentified as an unmodified first attempt.

**Verification — unit tests** (extending `compaction_fold_validation_test.go` / `compaction_fold_driver_test.go` style; synchronous, independently runnable):

- Positive repair: the real-incident shape (`on="ticket:..."` unescaped quotes inside `residual_details`); multiple unescaped quotes across several fields; Windows paths `D:\Workspace\Repos\devenv` and `C:\Users\user\...`; raw multiline newlines (and tabs) inside a string value; fenced ```json wrapper combined with unescaped quotes; valid `null` and `""` fields preserved alongside repaired fields; repaired output equals the intended prose after scrubbing.
- Negative fail-closed (`(6440)=a`): mid-sentence truncation; truncation ending in code `}` with no closing quote; refusal prose (`I cannot summarize...`); unknown key; duplicate key; wrong-type field; quoted-key trap (in-string `", "<already-seen-key>": "` remains structural and must fail strict duplicate-key validation rather than be absorbed as prose); equivalent unknown-key and wrong-type boundary cases, including when another field requires escape repair; unchanged echo vs prior summary; empty `{}` on a substantive window; oversized result exceeding `MaxLeadSummaryBytes`. Include `{"current_work":"new","current_work":"other"}` as a direct non-absorption regression. Each must still yield `rejected_summary` after 2 attempts with `HadRejection`, matching existing driver expectations.
- Diagnostic propagation: sanitized category + field/position reach audit `ephemeralFinishSpec.errText` / `EphemeralCallDetail.Error` (ephemeral audit error text alongside `error_code`), the attempt log detail, and the attempt-2 prompt suffix; assert no raw prose/secret substrings appear in any of them; assert the suffix stays within the fold input byte budget at the exact-ceiling boundary (the `compaction_fold_driver_test.go:573` room computation pattern).
- Regression: all pre-existing Tier 1 extraction accepts/rejects (`TestSummaryFoldAcceptsExtractedJSONReplies`, `TestSummaryFoldRejectsExtractionCandidates`) and zero-delta lenient cases (`TestSummaryFoldZeroDelta`) pass unchanged; valid JSON never enters Tier 2 (assert no `repaired=true` telemetry); `extractJSONReply` table tests in `ephemeral_pool_test.go` pass unchanged.

### Result (5e3bc140fd) - 2026-12-21

The substantive fold now repairs malformed string escapes in a bounded flat object and revalidates the entire result. Valid replies take the existing extraction path. The shared extractor and zero-delta fallback remain unchanged. Successful repairs report counts per kind in the attempt log. Rejections preserve the sentinel and add only a reason, canonical field when known and byte position when available. The same diagnostic, capped at 72 bytes, reaches the existing audit error, attempt log and retry prompt. Pass summaries keep the class. Planning and dispatch reserve the maximum suffix and append the actual suffix once.

T0 confirmed against the diff. Both versions use the same schema (`pooled_compaction.go:590`), rejection class (`:779`) and audit fields (`ephemeral_pool.go:751-770`, `ephemeral_log.go:295-350`). Neither version needs a migration on reopen. Only internal wsagent code and tests changed. No packaged resource changed.

The first full review found one Important issue. A brace in a string could conceal a second object after a comma. Both the comma and intervening-text cases reproduced before `3da1b9bca4` and passed afterward. The scanner now rejects another opening brace after an ambiguous close within the same value. This can send two separate unescaped snippets in one field to retry. Snippets in different fields still work.

**Verification**

From `agents-plugin-tool/`, the following checks ran on `5e3bc140fd` with JSON test events counted by test and subtest.

- `env -u WS_MCP_NAMESPACE -u WS_RSRC_DEV_CHECKOUT go test -count=1 -json ./internal/wsagent -run 'Test(SummaryFold|FoldPool|FoldDiagnostic|EphemeralJSONExtractionCascade|EphemeralPoolSummaryConsumerBoundary|PooledSummary|PooledWorkerExplicitSummaryKeepsPostCutHistory|SummarySalvageConsumer|WerkPooledSummary|WerkSummary|PooledCompactHint|ExternalSummaryPrompt|WerkCompactHint)'` and `env -u WS_MCP_NAMESPACE -u WS_RSRC_DEV_CHECKOUT go test -race -count=1 -json ./internal/wsagent -run 'Test(SummaryFold|FoldPool|FoldDiagnostic|EphemeralJSONExtractionCascade|EphemeralPoolSummaryConsumerBoundary|PooledSummary|PooledWorkerExplicitSummaryKeepsPostCutHistory|SummarySalvageConsumer|WerkPooledSummary|WerkSummary|PooledCompactHint|ExternalSummaryPrompt|WerkCompactHint)'` each passed 81 tests (299 including subtests), zero failures, skips or warnings.
- `env -u WS_MCP_NAMESPACE -u WS_RSRC_DEV_CHECKOUT go test -race -count=1 -json ./internal/wsagent -run '^Test(Ephemeral(Pool|JSON|Fold|Turn|CallLog|ACP)|(Werk|Codex|Claude|Agy)Ephemeral)'` passed 71 tests (207 including subtests), zero failures or warnings. Only `TestEphemeralPoolRealCLIProbe` skipped because it requires live provider opt-in.
- `go test -count=1 -json ./internal/wstestutil -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$'` passed both guards. `go vet ./internal/wsagent`, `gofmt -l` on all changed Go files, and `git diff --check` passed, zero warnings.
- `env -u WS_MCP_NAMESPACE -u WS_RSRC_DEV_CHECKOUT go test -race -count=1 -json ./internal/wsagent/...` hit the default 10-minute package deadline (1,419 pass, three skip, three failures in worktree parking tests reporting 100 ms deadline clamps). The same command with `-timeout 30m` timed out with 3,555 of 3,556 tests accounted for, 3,549 passed (8,397 including subtests), six live/helper skips and no failed assertions. The unfinished test was not identified in the retained summary. Each run logged 33 expected fixture warnings from capped carryover and high-context floor checks (`compaction_carryover.go:76`, `compaction_floor.go:38,45`). The lead accepted the targeted race runs and stopped further full-package retries.

After the repair at `3da1b9bca4`, the combined compaction and ephemeral tests passed under the race detector.

- `env -u WS_MCP_NAMESPACE -u WS_RSRC_DEV_CHECKOUT go test -race -count=1 -json ./internal/wsagent -run 'Test(SummaryFold|FoldPool|FoldDiagnostic|Ephemeral(Pool|JSON|Fold|Turn|CallLog|ACP)|(Werk|Codex|Claude|Agy)Ephemeral|PooledSummary|PooledWorkerExplicitSummaryKeepsPostCutHistory|SummarySalvageConsumer|WerkPooledSummary|WerkSummary|PooledCompactHint|ExternalSummaryPrompt|WerkCompactHint)'` passed 150 tests (494 including subtests), zero failures or warnings, with only the live CLI probe skipped.
- `go test -count=1 -json ./internal/wstestutil -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$'` passed both checks, zero warnings. `go vet ./internal/wsagent`, changed-file `gofmt -l` and `git diff --check` passed with zero warnings.

**Independent review**

All four independent read-only reviewers recorded clean large-tier receipts for `a22505763f733c2d05d165e8a770f3988c4397d4..3da1b9bca46542a25c4a0e75b7616f21fd0f8afc` on `impl/develop/pout-macaw-hut`. The first round covered all 13 files through `5e3bc140fdae0aca613f449018201b412018c51f`. Fresh reviewers checked the two-file repair and confirmed closure. No findings remain.

| Playbook | Reviewer reply ID | Tier | Authority | Verdict |
|---|---|---|---|---|
| code-review-correctness | deflectedhypnotizerottingoutwit | large | read-only | clean |
| code-review-fit | eastcoastthemeenclosurelasso | large | read-only | clean |
| code-review-test | sterlingelevenmothballtactful | large | read-only | clean |
| code-review-performance | spongescarfcurvycaucus | large | read-only | clean |
