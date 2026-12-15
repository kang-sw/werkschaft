---
title: "대화창 읽을 수 없는 생각 블록 및 무정보 훅 감사 행 필터링"
---

# Filter unreadable thinking and no-op hook audit rows

## Background

The conversation stream currently exposes unreadable thinking blocks and silent hook lifecycle records as if they were useful user-facing activity. These rows also inflate turn audit counts, while the audit store already retains the raw records needed for forensic inspection. This ticket defines the display and count behavior for live and historical audit rings without deleting raw audit data.

The implementation must cover Codex, Claude, PiRPC, and Werk thinking records, and Codex and Claude hook records. Informative failures, blocks, denials, non-zero outcomes, and message-bearing hooks remain visible with concise readable summaries. The source-backed behavior to preserve and test is:

- Codex hooks and encrypted reasoning are handled in `agents-plugin-tool/internal/wsagent/audit_codex.go:105-130, 170-180, 307-331` (`hook/started`, `hook/completed`, and `MetaSignatureOnly`).
- Claude `redacted_thinking`, empty thinking, and `hook_started`/`hook_progress`/`hook_response` are handled in `agents-plugin-tool/internal/wsagent/audit_claude.go:357-376, 515-534, 583-594`.
- AGY `capture_cap` entries carry `MetaIncomplete` in `agents-plugin-tool/internal/wsagent/audit_agy.go:102-129, 220-247`.
- PiRPC and Werk signature-only records are handled in `agents-plugin-tool/internal/wsagent/audit_pirpc.go:269-276` and `agents-plugin-tool/internal/wsagent/audit_werk.go:100-107`.
- Raw envelope retention and preparation are defined by `agents-plugin-tool/internal/wsaudit/envelope.go:31-33, 48-51` and `agents-plugin-tool/internal/wsauditstore/prepare.go:19, 35-65`.
- Dashboard summaries, summarization, and the 160-byte `auditTitle` clip are in `agents-plugin-tool/internal/wsdashboard/audit_query.go:59-79, 279-387`.
- Existing protocol-noise filtering, hidden-preview fallback, and stream interleaving are in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-audit-plan.js:31-100, 164-175, 460-513`; audit row rendering and turn-count inputs are in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-audit-rows.js:97-128, 821-850`.
- Any new truncation or hook localization key must update every table under `agents-plugin-tool/internal/wsi18n/tables/*.json` (all 11 locale tables).

`lasso-polar-shredder` is a `housekeeping` sparse worktree containing `ai-docs` only. The source anchors above were verified on `de71f9f8768c` by the read-only explore agent and are implementation evidence, not edit targets in this worktree.

## Decisions

- `(4620)=a`: Suppress unreadable thinking blocks (empty/encrypted/redacted/signature-only across Codex, Claude, PiRPC, Werk) and silent/no-op hooks (start notifications and quiet no-output/no-error completions across Codex, Claude) from the conversation stream and turn audit counts (covering both live and historical rings on disk), while keeping informative hooks (failed/blocked/denied/non-zero/message-bearing) visible with readable summaries instead of raw JSON, and preserving raw audit records in the audit store / dedicated Audit Inspector. Rejected: (b) dropping empty thinking and no-op hooks at audit capture/storage time (would lose forensic audit completeness and still require display filtering for historical disk rings).
- `(4621)=a`: Author and promote as a standalone ticket queued for priority implementation on `develop` immediately after `release/0.55.9` cuts (under cut-vs-release policy). Rejected: (b) adding to the v0.55.9 release cut scope.
- `(4622)=ok (Owner-confirmed 2026-12-15)`: Enrich `auditSummary` in `agents-plugin-tool/internal/wsdashboard/audit_query.go` with additive `omitempty` fields (thinking signature-only/incomplete indicators + extracted Codex/Claude hook phase/status/outcome/exit_code/message summary computed in memory during `summarize`) over pure frontend filtering, because `auditTitle` (`audit_query.go:372-387`) clips Codex hook `ev.Out` at 160 bytes inside `{"threadId":...,"turnId":...` before `status`/`statusMessage`/`entries` appear, so frontend alone cannot distinguish informative hooks from silent no-ops. Rejected: pure frontend filtering, because the required hook fields are clipped before the frontend receives them.
- `(4623)=ok (Owner-confirmed 2026-12-15)`: Keep genuine `MetaIncomplete` / `capture_cap` thinking entries (e.g., AGY >1 MiB truncated thoughts, `audit_agy.go:117-119`) visible with a localized truncation label (never falling back to raw internal `ev.id`), while suppressing empty/signature-only/redacted thinking rows (`signature_only: true`, or empty `in`/`out` without incomplete/loss metadata across Codex `audit_codex.go:170-180`, Claude `audit_claude.go:357-376,583-594`, PiRPC `audit_pirpc.go:269-276`, Werk `audit_werk.go:100-107`). Rejected: blindly suppressing every empty-output thinking row, because genuine incomplete/capture-cap entries remain informative.
- `(4624)=ok (Owner-confirmed 2026-12-15)`: Classify hooks as uninformative when `phase == started` (Codex `hook/started`, Claude `hook_started`) or when completion is silent success (Codex `hook/completed` with `status == completed`, empty `statusMessage`, empty `entries`; Claude `hook_response` with `exit_code == 0`, `outcome == success`, empty `output`/`stdout`/`stderr`), while keeping and rendering concise human-readable summaries for hooks with non-success status, non-zero exit code, or non-empty `statusMessage`/`entries`/`output`/`stdout`/`stderr` (and decode `statusMessage`/`entries` in `audit_codex.go:105-130` for new events). Rejected: hiding all `preToolUse`/`postToolUse` hooks unconditionally, because informative failures and message-bearing hooks must remain visible.
- `(4625)=ok (Owner-confirmed 2026-12-15)`: Compatibility tier is T0 transparent (patch-safe) per `ai-docs/manuals/release-compatibility.md`: additive `omitempty` fields on `/s/<rid>/audit/events` `auditSummary` JSON and optional metadata keys on new Codex hook envelopes leave on-disk `wsaudit.Envelope` format unchanged; older binaries ignore unknown JSON fields and read/write existing rings without degradation.
- `(4626)=ok (Owner-confirmed 2026-12-15)`: Standalone ticket placement (`261215-feat-filter-unreadable-thinking-and-noop-hook-audit-rows`, queued right after `release/0.55.9` cut), zero extra disk I/O per `ai-docs/manuals/performance.md` (classification runs on already-decoded page envelopes in `summarize`), verified with host-neutral `ws/exec.locked` Go tests (`ai-docs/manuals/testing.md` unified wait criteria; no hardcoded remote profile names per `(3909)=a`) and fast-verification-first frontend node tests (`ai-docs/manuals/frontend-authoring.md`, `(3807)=a`).

## Constraints

- Follow `ai-docs/manuals/release-compatibility.md` for the settled T0 compatibility decision and before changing any shared JSON/event surface.
- Follow `ai-docs/manuals/performance.md`: do not add disk reads to classify rows; use already-decoded page envelopes and preserve the audit store / Audit Inspector path for raw records.
- Follow `ai-docs/manuals/testing.md`: Go tests use the unified wait criteria, and frontend tests use condition-based waits and inherited harness defaults. Do not add fixed sleeps, per-test timeout literals, or new unbaselined wait sites.
- Follow `ai-docs/manuals/frontend-authoring.md` for dashboard asset/runtime changes and the fast-verification-first frontend gates.
- Follow `ai-docs/manuals/shipped-surface-boundary.md` for any user-facing text, localization key, or shipped workflow text; do not make the ticket depend on this repository's private project rules.
- Keep all 11 locale tables synchronized if a truncation or hook-summary key is added. Do not use raw internal event IDs as user-facing fallback text.
- The ticket remains standalone and in `todo/` until the normal readiness reviews are requested. Its planned landing follows the owner-confirmed cut-vs-release placement in `(4621)=a`.

## Phases

### Phase 1: Backend `auditSummary` and Codex hook metadata enrichment + Go unit tests

Implement the settled backend contract for thinking metadata and Codex/Claude hook summaries at the dashboard audit query boundary, preserving raw envelopes and avoiding extra disk I/O. Cover empty, encrypted, redacted, signature-only, incomplete, start, silent-success, and informative hook cases with independently runnable Go unit tests. Include both live-page and historical-ring inputs in the test fixtures so the classification contract is not limited to newly captured events.

Verification boundary:

- From a full source checkout, use host-neutral `ws/exec.locked` with no `profile` argument and run focused `go test -run` filters for the changed `wsagent` and `wsdashboard` packages.
- Run the package compile/typecheck gate and inspect the summary for failures, skips, or warnings; do not claim success from a truncated log.
- Run `git diff --check` for the implementation checkout and retain raw audit records in assertions where applicable.

### Phase 2: Frontend stream filter, preview fallback, and turn-count suppression + node/i18n tests + verification

Apply the settled backend metadata to conversation stream filtering, readable hidden previews, and turn audit counts for both live and historical data. Suppress only the confirmed unreadable/no-op categories, keep incomplete thinking visible with localized truncation text, and render concise summaries for informative hooks. Update all locale tables for any new labels. Cover interleaving, protocol-noise classification, hidden-preview fallback, row rendering, and count behavior with independently runnable node/i18n tests.

Verification boundary:

- From the frontend package directory, run the fast verification command `npm run --prefix frontend verify` through host-neutral `ws/exec.locked` (omit `profile` when no remote profile is configured), and inspect TypeScript, node-test, and warning summaries.
- Run the frontend build/asset parity check required by `ai-docs/manuals/frontend-authoring.md` and confirm all 11 locale tables agree on new keys.
- Run focused backend contract tests for the changed audit JSON, then `git diff --check`; broader browser/race sweeps remain outside this ticket's fast verification boundary unless a later review explicitly opts them in.
