---
title: "압축 엄격 검증 경로 마크다운 코드 펜스·산문 래핑 JSON 추출 허용"
related:
  261216-bug-compaction-fold-native-window-and-empty-guard: refines substantive-fold raw-envelope rejection to allow fenced/wrapped JSON extraction while preserving (4951)/(4955) effective-delta and no-malformed-salvage invariants
  261215-feat-compaction-balanced-sequential-folding: preserves (4736)=a seven-field JSON schema unchanged
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: f80255b9bbc97641
sage-review-completeness-reviewed: f80255b9bbc97641
completed: 2026-12-18
---

# Allow Strict Compaction Fold JSON Extraction From Fenced and Wrapped Replies

## Background

A caller-reported live `claude/haiku` `ep_*` compaction incident produced a valid seven-field JSON summary wrapped in a leading ```json Markdown fence; no incident artifact or transcript is present in the tree, so this provenance is not independently source-verifiable. The substantive fold path rejected it as `rejected_summary`: `decodeFoldUpdate` currently requires its first decoder token to be `{` (`agents-plugin-tool/internal/wsagent/compaction_fold_validation.go:16-22`), so a fence or prose envelope never reaches the strict field and effective-change checks. The rejection is returned as `EphemeralErrRejectedSummary` by `foldValidator.validate` (`compaction_fold_validation.go:83-107`; constant declaration `ephemeral_log.go:52`).

The repository already has the needed lenient extraction cascade for other ephemeral consumers: direct JSON, a unique fenced block, and a unique string/escape-aware balanced JSON span (`agents-plugin-tool/internal/wsagent/ephemeral_pool.go:1070-1145`), with `findBalancedJSONSpan` and `findQuotedLiteralEnd` preserving string/escape and quote-skipping behavior (`ephemeral_pool.go:1147-1223`). The pooled-summary path also establishes that the raw memory ceiling is checked before extraction (`agents-plugin-tool/internal/wsagent/pooled_compaction.go:346-365`). The strict fold path should reuse that existing extractor without changing prompts, assets, or extractor behavior for its current callers.

## Decisions

- **(6074)=b, with the Owner note refined by (6075)=a:** Use tolerant JSON extraction rather than fence-only stripping. The Owner specifically cautioned against changing the compaction prompt so summary prose quality is unaffected, and requested outer-bounds `{`-to-`}` tolerance.
- **(6075)=a (Owner confirmed; final contract):**
  - Keep the seven-field `wscompact.ProseFields` JSON wire format unchanged. This preserves `261215 (4736)=a` multi-pass sparse-patch byte stability and the `261216 (4951)`/`(4955)` structural truncation, refusal, and no-op guards. The seven-field schema decision is recorded in `261215-feat-compaction-balanced-sequential-folding` (line 56).
  - Do not modify compaction prompts or `rsrc/` assets: `agents-plugin-wsflow/rsrc/compaction-summary/compaction-summary.md`, the `wscompact.SummaryInput` closing anchor, and `summaryRepairSuffix` remain untouched. This keeps summary-content regression risk and rsrc manifest churn at zero.
  - In substantive-window strict decoding, route `decodeFoldUpdate` through the existing `extractJSONReply` cascade (`agents-plugin-tool/internal/wsagent/compaction_fold_validation.go:16-71`; extractor `ephemeral_pool.go:1081-1145`): Tier 1 direct JSON, Tier 2 one unique fenced block, then Tier 3 one unique string/escape-aware balanced JSON span. Ambiguous multiple candidates and unbalanced/truncated spans remain rejected.
  - Enforce `len(raw) > wscompact.MaxLeadSummaryBytes` (1 MiB) and `utf8.ValidString(raw)` on the original raw reply before calling `extractJSONReply`. An oversized raw envelope wrapping a small object must not bypass the memory/DoS bound. This mirrors `normalizePooledSummary` (`pooled_compaction.go:353-356`).
  - Keep every downstream strict invariant intact: the extracted candidate begins with `{`; contains only the seven allowed `wscompact.ProseFields` keys; rejects duplicate keys, unknown keys, nested objects/arrays, scalars, and wrapper objects such as `{"summary":{...}}`; accepts string or null values only; terminates with `}` followed by `io.EOF`; stays within the incremental normalized 1 MiB budget; and passes `foldValidator.validate`'s post-merge effective-change gate (`compaction_fold_validation.go:83-107`).
  - Continue rejecting `{}`, null-only, clear-only, blank, unchanged echo, malformed, and truncated updates. Do not salvage malformed substantive-fold JSON into `residual_details`; this preserves `(4955)=a), which supersedes coercion of malformed or unknown content and acceptance of `{}` (`261216-bug-compaction-fold-native-window-and-empty-guard:75`).
  - Leave `extractJSONReply` unchanged. Its `TestEphemeralJSONExtractionCascade` contract remains intact (`agents-plugin-tool/internal/wsagent/ephemeral_pool_test.go:2156`), as do all other ephemeral pool consumers.
  - The raw pre-check must happen inside the strict substantive decode path before extraction; the non-substantive path and its existing pooled-summary behavior are outside this change.

- (6076) Technical clarification (auto-confirmed from completeness reviewer autonomous issue): Interpret the garbled bare-fence regression as JSON inside an unlabeled code fence. Rejected: interpreting it as another unfenced JSON case, because direct JSON is already the unchanged baseline while this case covers the separate fence envelope next to the tagged-fence regression. The extractor remains unchanged per (6075).

- (6077) Announced clarification (auto-confirmed from design reviewer autonomous issue): Preserve extraction-tier precedence and apply strict EOF validation to the extracted candidate. A unique valid fenced block takes precedence over surrounding objects; balanced-span extraction may ignore trailing scalars or recover a valid span from an otherwise invalid fence body. Use two competing unfenced objects for ambiguity regressions and a malformed fence body with no valid extractable span for malformed rejection. Citation: (6075)=a requires the unchanged `extractJSONReply`; `ephemeral_pool.go:1102-1144` implements these boundaries. Rejected: whole-raw EOF or cross-tier candidate counting, which would change the confirmed extractor behavior.

### Rejected:

- Prompt edits or fence-prohibition instructions. They conflict with the (6074) Owner caution and (6075)=a decision to avoid unintended compaction-summary prose regressions.
- A naive first-`{` to last-`}` outward squeeze. It is fragile around stray braces in preamble/epilogue prose and fenced blocks; `extractJSONReply` already handles escaped code fences inside JSON strings, quote-skipping check (c), and ambiguity rejection.
- A Markdown `###` heading prose wire format ((6075)=b). It has medium blast radius, weakens truncation/refusal detection, and reverses `261215 (4736)=a`.
- Loose unstructured prose ((6075)=c). It loses multi-pass sparse-patch byte stability, inflates multi-pass output tokens, and loses structural refusal, truncation, and per-field-diff guarantees.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Compatibility:** T0 transparent under `ai-docs/manuals/release-compatibility.md:62`. This is an ephemeral LLM-reply parsing change only: no persisted metadata, checkpoint text, config key, MCP schema, or `rsrc/` manifest changes.
- **Invariant preservation:** Do not weaken `261216 (4951)` structural validation, `(4955)` effective-delta/no-malformed-salvage behavior, or fail-closed exhaustion after rejected attempts. The completed ticket records the strict fold and fail-closed contract at `261216-bug-compaction-fold-native-window-and-empty-guard:42-75`.
- **Scope discipline:** Change only substantive strict fold decoding and its regression tests. Do not edit prompts, `rsrc/` assets, `SummaryInput` anchors, `summaryRepairSuffix`, or `extractJSONReply` behavior for existing callers.
- **Test discipline:** Follow `ai-docs/manuals/testing.md:2` and the unified wait criteria/static AST ratchet. New or modified tests must not add sleeps, fixed timeouts, raw timer APIs, or new unapproved wait sites.
- **Raw-size discipline:** Check the original raw reply's UTF-8 validity and 1 MiB ceiling before extraction, then retain the existing incremental normalized-size check after extraction and field scrubbing.
- **Schema discipline:** Preserve exactly the seven `wscompact.ProseFields`; no new wire property or wrapper normalization is allowed.

## Prior Decisions

- 261216-bug-compaction-fold-native-window-and-empty-guard (2026-12-16, commit): "Phase 2 of 261216-bug-compaction-fold-native-window-and-empty-guard requires each event-bearing window to contribute new prose." — bearing: constrains
- 261216-bug-compaction-fold-native-window-and-empty-guard (2026-12-16, commit): "Phase 2 of 261216-bug-compaction-fold-native-window-and-empty-guard requires proof that substantive replies survive caller overlays." — bearing: constrains
- 261216-bug-compaction-fold-native-window-and-empty-guard (2026-12-16, commit): "Preserves frontmatter, JSON schema, downstream neutrality, and all continuity/English/no-tools anchors checked by TestCompactionSummaryAndManualPromptsDetailedContinuity." — bearing: supports
- 261213-bug-compaction-lossless-prose-detailed-prompts (2026-12-13, commit): "Pooled normalization: removed per-field BoundedText, field-order budget redistribution, overlay re-cut and raw[:MaxSummaryBytes/8] salvage." — bearing: supports
- e3d966e2be60 (2026-12-04, commit): "Use direct JSON, unique valid fenced JSON, then unique balanced object/array extraction so prose-wrapped replies work without guessing between ambiguous values." — bearing: supports
- 4d97d393786d (2026-12-04, commit): "findQuotedLiteralEnd skips complete single-line quoted literals in prose while still preserving unmatched prose quote tolerance." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/compaction_fold_validation.go, agents-plugin-tool/internal/wsagent/compaction_fold_validation_test.go |
| scope.surface | internal | decodeFoldUpdate and extractJSONReply are unexported |
| scope.new_public_symbol | no | none |
| scope.new_type_contract | no | none; ProseFields keeps seven keys |
| scope.test_surface | existing | agents-plugin-tool/internal/wsagent/compaction_fold_validation_test.go, agents-plugin-tool/internal/wsagent/ephemeral_pool_test.go |
| complexity.reuse_points | confirmed | extractJSONReply and its existing cascade tests |
| complexity.side_effect_risk | moderate | only internal reply parsing changes; no prompt, asset, or store edit |
| risk.correctness | moderate | strict seven-field and effective-delta guards must remain |
| risk.fit | moderate | existing extractor handles prose envelopes while strict fold adds ambiguity and schema checks |
| risk.test | moderate | new acceptance and rejection cases exercise the strict fold path |
| risk.security_or_contract | moderate | 1 MiB raw and UTF-8 prechecks plus schema and EOF guards remain |

## Phases

### Phase 1: Route strict folds through bounded JSON extraction and lock regressions

Preserve the existing original-raw `utf8.ValidString` and `len(raw) > wscompact.MaxLeadSummaryBytes` checks in `decodeFoldUpdate` (`compaction_fold_validation.go:17-19`), then call `extractJSONReply`. Keep all downstream strict JSON token, seven-key, duplicate-key, string/null type, clean-`}`+`io.EOF`, incremental normalized-size, and `foldValidator.validate` effective-change checks untouched.

Update `TestSummaryFoldRejectsIneffectiveUpdates` (`agents-plugin-tool/internal/wsagent/compaction_fold_validation_test.go:19-59`): remove the current `"wrapped"` rejection row at line 40, retain the other 16 ineffective-update rejection cases, and add dedicated regressions for:

- Accepted fenced ```json``` JSON.
- Accepted JSON inside a code fence without a language tag (opening and closing lines each contain three backticks).
- Accepted JSON wrapped in preamble and epilogue prose.
- Accepted valid JSON whose string contains escaped ```go``` fences.
- Accepted complete JSON in an unclosed fence.
- Accepted JSON followed by a stray `}` in prose.
- Rejected oversized raw input (>1 MiB) wrapping a small valid JSON object.
- Rejected ambiguity from two competing unfenced valid JSON objects; do not include a unique valid fenced block, which takes precedence.
- Rejected truncated JSON whose string contains `}`.
- Rejected malformed JSON inside a fence whose body contains no valid extractable JSON span; do not require rejection when the unchanged cascade can recover a valid span.
- Rejected unfenced `{}` in prose plus another unfenced valid object (ambiguous candidates).
- Rejected wrapper object `{"summary":{...}}`.
- Retained rejection of all remaining 16 existing cases: no reply, blank, empty object, `null`, null-only, clear-only, blank field, wrong type, unknown key, unknown key with change, wrong type with change, duplicate key, malformed JSON, trailing second value, array root, and reread-only.

Keep `TestEphemeralJSONExtractionCascade` unchanged. Use the existing oversized raw-reply precedent in `TestPooledSummaryOversizedReplyRejectedNotTruncated` (`agents-plugin-tool/internal/wsagent/compaction_lossless_prose_test.go:130`) as the boundary expectation.

Verification acceptance:

- From `agents-plugin-tool/`: `go test ./internal/wsagent/...` with focused coverage for the changed fold-validation tests and the unchanged ephemeral extraction cascade.
- From `agents-plugin-tool/`: the applicable static wait-guard tests under `go test ./internal/wstestutil`, including the unified wait/AST ratchet and Windows parity guards where present.
- Confirm no prompt or `rsrc/` file changes and no changes to existing `extractJSONReply` consumers.

### Result (c60e127) - 2026-12-18

Landed strict substantive fold extraction in `decodeFoldUpdate` (`agents-plugin-tool/internal/wsagent/compaction_fold_validation.go`) and regression coverage in `agents-plugin-tool/internal/wsagent/compaction_fold_validation_test.go`. The original-raw 1 MiB and UTF-8 prechecks still run before `extractJSONReply`; the unchanged extractor cascade supplies the candidate, then the existing strict seven-key/duplicate/type/EOF/normalized-size/effective-delta checks apply. Added accepted fence/prose/unclosed-fence/stray-brace/escaped-fence-string cases and rejected oversized/ambiguous/truncated/malformed-fence/empty-plus-object/wrapper cases, while retaining the other 16 ineffective-update rejections and leaving `TestEphemeralJSONExtractionCascade` and prompts/rsrc untouched.

Verification: focused `go test ./internal/wsagent -run` fold/extraction suites passed; `go test ./internal/wsagent -run 'TestSummaryFold|TestFoldPool|TestFoldDriver|TestEphemeralJSONExtractionCascade|TestPooledSummary' -count=1` passed; the lead-requested `-race` variant passed (11.321s); `go test ./internal/wstestutil -count=1` passed. Unfiltered `go test ./internal/wsagent/...` did not complete within 5m/20m timeouts due to unrelated long-running suites (lever_hold_test.go, spawn/inbox concurrency tests); focused package coverage passed.

Review: `lite` (code-review-lite + code-review-performance:medium) clean over `e31a586bb80f41963edf92323a9a14f1ce9cc0c7..c60e1275bc91a69e39e8b0473719fe8a8a19ff71`; no escalation signal. Performance reviewer was clamped from `:large` to medium per worker tier cap.
