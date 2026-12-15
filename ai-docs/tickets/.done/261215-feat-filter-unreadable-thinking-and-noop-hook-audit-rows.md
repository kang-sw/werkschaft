---
title: "대화창 읽을 수 없는 생각 블록 및 무정보 훅 감사 행 필터링"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 9c814f7bda4cb1ef
sage-review-completeness-reviewed: 9c814f7bda4cb1ef
completed: 2026-12-15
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
- Existing protocol-noise filtering, hidden-preview fallback, stream interleaving, and turn-count inputs are in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-audit-plan.js:31-100, 164-175, 460-541`; audit row rendering and turn-count application are in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-audit-rows.js:97-128, 273-287`.
- Any new truncation or hook localization key must update every table under `agents-plugin-tool/internal/wsi18n/tables/*.json` (all 11 locale tables).

Source references below use the pre-change baseline `2cc10ae09f` and paths relative to `agents-plugin-tool/internal/` unless otherwise indicated.

## Decisions

- `(4620)=a`: Suppress unreadable thinking blocks (empty/encrypted/redacted/signature-only across Codex, Claude, PiRPC, Werk) and silent/no-op hooks (start notifications and quiet no-output/no-error completions across Codex, Claude) from the conversation stream and turn audit counts (covering both live and historical rings on disk), while keeping informative hooks (failed/blocked/denied/non-zero/message-bearing) visible with readable summaries instead of raw JSON, and preserving raw audit records in the audit store / dedicated Audit Inspector. Rejected: (b) dropping empty thinking and no-op hooks at audit capture/storage time (would lose forensic audit completeness and still require display filtering for historical disk rings).
- `(4621)=a`: Author and promote as a standalone ticket queued for priority implementation on `develop` immediately after `release/0.55.9` cuts (under cut-vs-release policy). Rejected: (b) adding to the v0.55.9 release cut scope.
- `(4622)=ok (Owner-confirmed 2026-12-15)`: Enrich `auditSummary` in `agents-plugin-tool/internal/wsdashboard/audit_query.go` with additive `omitempty` fields (thinking signature-only/incomplete indicators + extracted Codex/Claude hook phase/status/outcome/exit_code/message summary computed in memory during `summarize`) over pure frontend filtering, because `auditTitle` (`audit_query.go:372-387`) clips Codex hook `ev.Out` at 160 bytes inside `{"threadId":...,"turnId":...` before `status`/`statusMessage`/`entries` appear, so frontend alone cannot distinguish informative hooks from silent no-ops. Rejected: pure frontend filtering, because the required hook fields are clipped before the frontend receives them.
- `(4623)=ok (Owner-confirmed 2026-12-15)`: Keep genuine `MetaIncomplete` / `capture_cap` thinking entries (e.g., AGY >1 MiB truncated thoughts, `audit_agy.go:117-119`) visible with a localized truncation label (never falling back to raw internal `ev.id`), while suppressing empty/signature-only/redacted thinking rows (`signature_only: true`, or empty `in`/`out` without incomplete/loss metadata across Codex `audit_codex.go:170-180`, Claude `audit_claude.go:357-376,583-594`, PiRPC `audit_pirpc.go:269-276`, Werk `audit_werk.go:100-107`). Rejected: blindly suppressing every empty-output thinking row, because genuine incomplete/capture-cap entries remain informative.
- `(4624)=ok (Owner-confirmed 2026-12-15)`: Classify hooks as uninformative when `phase == started` (Codex `hook/started`, Claude `hook_started`) or when completion is silent success (Codex `hook/completed` with `status == completed`, empty `statusMessage`, empty `entries`; Claude `hook_response` with `exit_code == 0`, `outcome == success`, empty `output`/`stdout`/`stderr`), while keeping and rendering concise human-readable summaries for hooks with non-success status, non-zero exit code, or non-empty `statusMessage`/`entries`/`output`/`stdout`/`stderr` (and decode `statusMessage`/`entries` in `audit_codex.go:105-130` for new events). Rejected: hiding all `preToolUse`/`postToolUse` hooks unconditionally, because informative failures and message-bearing hooks must remain visible.
- `(4625)=ok (Owner-confirmed 2026-12-15)`: Compatibility tier is T0 transparent (patch-safe) per `ai-docs/manuals/release-compatibility.md`: additive `omitempty` fields on `/s/<rid>/audit/events` `auditSummary` JSON and optional metadata keys on new Codex hook envelopes leave on-disk `wsaudit.Envelope` format unchanged; older binaries ignore unknown JSON fields and read/write existing rings without degradation.
  - New to old. The existing read-only events and call routes (`wsdashboard/audit_read_routes.go:98-182,194-242`) return summaries. Existing JS reads named properties and ignores additions (`dashboard-audit-plan.js:460-541`, `dashboard-audit-rows.js:97-128,347-357`). Both schema versions stay at 1 (`wsaudit/envelope.go:14`, `wsauditstore/ring.go:20`). Optional hook markers use the existing map, preserved by envelope JSON encode/decode (`wsaudit/envelope.go:217,360,406,416-452`). The old metadata projection skips unknown keys (`wsauditstore/read_lines.go:25-49`). Old writes append new records or rotate segments (`wsauditstore/store_batch.go:12-56`, `ring_write.go:195-289`), preserving retained event lines subject to normal retention.
  - Old to new and reopen after old appends. The reader decodes retained records (`wsauditstore/read_selection.go:207-288`, `ring_recover.go:552-599`). `pageSummaries` passes selected envelopes into `summarize` (`wsdashboard/audit_read_routes.go:194-242`, `audit_query.go:279-367`). Recompute from available signature/loss markers, Claude metadata and output (`wsagent/audit_claude.go:518-533`) and Codex params (`wsagent/audit_codex.go:128`). No rewrite or migration is needed. New JS must accept older responses without the additions and never interpret missing evidence as successful completion.
- `(4626)=ok (Owner-confirmed 2026-12-15)`: Standalone ticket placement (`261215-feat-filter-unreadable-thinking-and-noop-hook-audit-rows`, queued right after `release/0.55.9` cut), zero extra disk I/O per `ai-docs/manuals/performance.md` (classification runs on already-decoded page envelopes in `summarize`), verified with host-neutral `ws/exec.locked` Go tests (`ai-docs/manuals/testing.md` unified wait criteria; no hardcoded remote profile names per `(3909)=a`) and fast-verification-first frontend node tests (`ai-docs/manuals/frontend-authoring.md`, `(3807)=a`).
- (4627) Use optional `signature_only`, `incomplete` and `thinking_empty` booleans (empty after trimming both In and Out), plus an optional `hook` object with string `phase`, `status`, `outcome`, `message`, nullable-by-omission integer `exit_code` (preserve zero) and boolean `silent_success`. Omit absent fields. Confirm silence only with the evidence in (4624). Decode Codex `run.statusMessage` and `run.entries` from stored Out in memory for old events. For new events retain presence information as optional booleans in Meta and keep text in Out. Derive a bounded, redacted, UTF-8-safe message from available content, including Claude stderr. Rejected: inferring silence from a clipped title, absent exit code or undecodable payload, and copying free text into Codex Meta. Body redaction covers In/Out/Raw, not arbitrary Meta (`wsauditstore/prepare.go:48-61,70-84`).
- (4628) Keep `auditSummary.Attached` and the tool's `.au-att` count intact. (4620) filters conversation rows and turn counts. The separate attachment inventory feeds the inspector and tool badge (`audit_query.go:315-325,338-346`, `dashboard-audit.js:1424-1434`).
- (4629) Use `js.audit.thinking.incomplete` for truncation and `js.audit.hook.exit` for exit-code formatting. Reuse existing kind labels for a final inline preview fallback in `auFormatHiddenPreview` across kinds, leaving Inspector identity and navigation unchanged. Rejected: an internal ID as a label or a separate generic placeholder per kind, because the existing localized labels identify the event.
- (4630) Keep `MetaIncomplete` optional under the existing storage bound. Detect retained incomplete or loss evidence before signature-only and empty checks, including when both markers coexist (`audit_claude.go:365-375,583-605`). AGY capture-cap events have small marker metadata and an empty body (`audit_agy.go:117-119,234-247`). Rejected: changing global metadata retention priorities for display logic (`wsauditstore/prepare.go:19,223-233,267-307`). Historical markers already dropped at overflow cannot be recovered. A generic metadata overflow alone does not prove thought loss.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Follow `ai-docs/manuals/release-compatibility.md` for the settled T0 compatibility decision and before changing any shared JSON/event surface.
- Follow `ai-docs/manuals/performance.md`: do not add disk reads to classify rows; use already-decoded page envelopes and preserve the audit store / Audit Inspector path for raw records.
- Follow `ai-docs/manuals/testing.md`: Go tests use the unified wait criteria, and frontend tests use condition-based waits and inherited harness defaults. Do not add fixed sleeps, per-test timeout literals, or new unbaselined wait sites.
- Follow `ai-docs/manuals/frontend-authoring.md` for dashboard asset/runtime changes and the fast-verification-first frontend gates.
- Follow `ai-docs/manuals/shipped-surface-boundary.md` for any user-facing text, localization key, or shipped workflow text; do not make the ticket depend on this repository's private project rules.
- Keep all 11 locale tables synchronized if a truncation or hook-summary key is added. Do not use raw internal event IDs as user-facing fallback text.
- Queue implementation on `develop` immediately after the `release/0.55.9` cut per (4621), independently of release publication.
- Run heavy checks from `agents-plugin-tool/` in a full checkout via `ws/exec.locked`. Check local `exec.lock_profiles` through `ws/config.get` or `local-machine-context.local.md` and omit `profile` for local execution when no remote is configured.

## Prior Decisions

- 261214-feat-conv-chain-thinking-alignment-and-density (2026-12-14, Decisions): "Row-kind scope: typography, height, and right-column parity apply to every standalone .conv > .au-hid kind built by auBuildRowNode (thinking, hook, system_reminder, compaction, system, other)." — bearing: constrains
- 0e021baa4 (2026-11-29, commit): "dashboard.js (48,297 B) is still over the 40,960 B budget: Go tests read assets/dashboard.js as one file and slice it by function name" — bearing: constrains
- b829e4956 (2026-11-22, commit): "The routes take /history's access guard only and do not require a registry entry: an audit ring can outlive its registration; an invalid reply-ID grammar is 404, a missing audit store 503." — bearing: supports
- 94a00415b (2026-11-22, commit): "Audit channel is a negotiated additive capability (T0): old holders ignore the attach field (holder.py _authenticate reads only op/token/protocol/id); new holders push audit only when att.audit is set" — bearing: supports
- ba9896127 (2026-11-22, commit): "Verified: go test -race ./internal/wsagent -run 'Audit|Holder|RingCallID|Codex|Claude' ok." — bearing: supports

## Route Facts

| fact | allowed values (write one in `value` column) | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/audit_codex.go, agents-plugin-tool/internal/wsdashboard/audit_query.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-audit-plan.js, agents-plugin-tool/internal/wsdashboard/assets/dashboard-audit-rows.js, agents-plugin-tool/internal/wsi18n/tables/*.json |
| scope.surface | cross-module | wsagent -> wsdashboard/audit_query.go -> /s/<rid>/audit/events auditSummary JSON -> dashboard-audit-plan.js / dashboard-audit-rows.js / wsi18n |
| scope.new_public_symbol | no | auditSummary is unexported in wsdashboard; additive omitempty JSON keys only |
| scope.new_type_contract | yes | additive omitempty fields on auditSummary JSON and optional Codex hook meta keys on Envelope |
| scope.test_surface | existing | agents-plugin-tool/internal/wsagent/audit_codex_test.go, agents-plugin-tool/internal/wsdashboard/audit_routes_test.go, agents-plugin-tool/internal/wsdashboard/frontend-audit-rows.test.js |
| complexity.reuse_points | confirmed | summarize in audit_query.go:279-367, auIsProtocolNoiseEvent/auFormatHiddenPreview/auInterleavePlan in dashboard-audit-plan.js:90-175,460-541, 11 wsi18n tables |
| complexity.side_effect_risk | moderate | changes /s/<rid>/audit/events summary JSON, stream filtering, turn audit counts, and 11 locale tables across Go and JS |
| risk.correctness | moderate | must suppress unreadable thinking and silent hooks without hiding MetaIncomplete/capture_cap thoughts or informative/failing hooks on live or historical rings |
| risk.fit | moderate | spans wsagent capture, wsdashboard audit_query summary, dashboard-audit-plan/rows JS interleaving/counts, and all 11 wsi18n locale tables |
| risk.test | moderate | spans Go wsagent/wsdashboard unit tests, node vm tests in internal/wsdashboard/frontend-audit-rows.test.js outside npm run verify, and 11-locale i18n parity |
| risk.security_or_contract | low | additive omitempty fields on read-only /s/<rid>/audit/events JSON and optional Envelope.Meta keys preserve T0 compatibility and raw audit store retention |

## Phases

### Phase 1: Backend `auditSummary` and Codex hook metadata enrichment + Go unit tests

Implement the settled backend contract for thinking metadata and Codex/Claude hook summaries at the dashboard audit query boundary, preserving raw envelopes and avoiding extra disk I/O. Cover empty, encrypted, redacted, signature-only, incomplete, start, silent-success, and informative hook cases with independently runnable Go unit tests. Include both live-page and historical-ring inputs in the test fixtures so the classification contract is not limited to newly captured events.

Verification boundary:

- Run `go test -count=1 -run 'Audit' ./internal/wsagent ./internal/wsdashboard` including the new tests. Exercise legacy and enriched Codex payloads with messages beyond the title clip, malformed/truncated JSON, nonempty entries, Claude stderr and missing versus zero exit codes, plus combined loss and signature markers. Check no secret from hook content enters new metadata or summaries.
- Include a Claude `hook_response` fixture where metadata bounding kept phase, zero exit code and success outcome but dropped stderr (`audit_claude.go:527-533`, `wsauditstore/prepare.go:236-259,267-307`). With empty Out and `meta_truncated`, assert that missing stderr cannot establish `silent_success` and the row remains visible and counted.
- Check page and call JSON plus retained raw detail, append/reopen behavior, unchanged attachment IDs and event order. Compare file operations and latency per equivalent page load before and after per `performance.md`. Classification must add zero file operations, detail fetches or scans of other pages.
- Run the package compile/typecheck gate and inspect the summary for failures, skips, or warnings; do not claim success from a truncated log.
- Run `git diff --check` for the implementation checkout and retain raw audit records in assertions where applicable.

### Result (5d5265903e) - 2026-12-15

- Added optional thinking and hook evidence to both selected-page and call summaries in `1209a5cb35` and `cc8ba27943`. Codex capture keeps two presence booleans. Existing records use retained params. Missing or contradictory evidence, body loss and metadata overflow cannot certify silent success. Hook titles and messages use redacted text. Raw event detail, schema 1 rings and tool attachment IDs remain intact (T0).
- `5d5265903e` exercises capture, live and reopened rings, legacy-shaped appends, selected-only pages, stored detail, and dropped Claude stderr. A single independent lite and performance review identified the same cost of redacting discarded lines. `f60c680a9d` limits sanitization to a rune-aligned 1 KiB first-line window, masks cut URL authorities and tests Unicode and credentials crossing the 160-byte display clip.
- `go test -count=1 -run Audit -v ./internal/wsagent ./internal/wsdashboard` compiled both packages and passed 153 tests. Two holder tests skipped under the system Python and both passed with Python 3.15.2 under `-run '^TestAuditRealHolder'`. Focused display tests also passed on Go 1.23. Formatting and `git diff --check` passed. Zero warnings.
- A temporary timing overlay compared `44023a4f18` with the repaired implementation on macOS arm64. Five runs of 300 warm `/s/sess/audit/events?n=100` requests on a mixed page measured median server latency of 120.272 µs before and 220.754 µs after, with 0 tracked file operations per page in both cases. The new code reads only the selected envelopes and makes no additional detail requests. These are local server measurements. A Windows scanner baseline and browser render latency were unavailable.

### Phase 2: Frontend stream filter, preview fallback, and turn-count suppression + node/i18n tests + verification

Depends on Phase 1. Apply the settled backend metadata to conversation stream filtering, readable hidden previews, and turn audit counts for both live and historical data. Suppress only the confirmed unreadable/no-op categories, keep incomplete thinking visible with localized truncation text, and render concise summaries for informative hooks. Update all locale tables for any new labels. Cover interleaving, protocol-noise classification, hidden-preview fallback, row rendering, and count behavior with independently runnable node/i18n tests.

Filter before turn counting, attachment placement and standalone insertion in `auInterleavePlan`, without pruning the fetched event index or changing Inspector access. Exercise old summaries with absent fields, mixed turns, fully suppressed turns, informative and unknown hooks, incomplete thinking, title/tooltip text, and the independent tool attachment count. Verify both live updates and historical replay.

Verification boundary:

- Run `node frontend/build.mjs --install`. From `agents-plugin-tool/`, run the fast verification command `npm run --prefix frontend verify` (which runs `tsc`, `frontend/src/**/*.test.ts`, and `internal/frontendcontract`) and `node --test internal/wsdashboard/frontend-audit-rows.test.js internal/wsdashboard/frontend-audit.test.js` through host-neutral `ws/exec.locked` (omit `profile` when no remote profile is configured), and inspect TypeScript, node-test, and warning summaries.
- Run `python3 scripts/generate-package-assets.py`, check generated asset parity, and run `go test -count=1 ./internal/wsi18n` for all 11 locales. Verify visible row previews and footer counts with the live-source peek/look gate in `live-ui-workflow.md`.
- Repeat focused audit contract tests and run `git diff --check`. Omit broad browser and race sweeps. Only opt into a specific browser test for an explicit quantitative contract or bug reproduction per `frontend-authoring.md`.

### Result (62812bdec7) - 2026-12-15

- `ec8fe10d49` and `5ff572ca44` filter confirmed empty or signature-only thinking, hook starts and confirmed silent successes in the shared interleave plan before placement and counts. Incomplete thinking and ambiguous hooks stay visible. Previews use redacted summary fields and localized labels in all 11 tables. Legacy hook titles are never decoded as JSON on the client. The existing row renderer already uses this plan and preview formatter.
- `62812bdec7` adds six regressions for live updates, history replay, absent fields, previews and tooltips, counts, retained index entries, independent tool badges and Inspector links. Both independent single-pass Phase 2 reviews were clean.
- `node frontend/build.mjs --install` built 82 bundles with one existing size warning for the unchanged 1.1 MB remote-chat bundle. `npm run --prefix frontend verify` passed both TypeScript checks, 4,267 tests and the frontend contracts including the wait ratchet. Three unrelated opt-in Chromium cases skipped without WS_PLAYWRIGHT_MODULE (overview agents, user alerts and remote chat palette). Both audit Node files passed 82/82. Asset generation and `--check`, all 32 wsi18n tests, all 155 focused Go Audit tests with Homebrew Python and `git diff --check` passed. No additional warnings.
- Isolated Chromium using the worktree scripts, CSS and English locale showed zero rows and a hidden footer with all three suppressed records indexed. After incremental updates the footer read “Hook 2 · Thinking 1”. Both informative hook previews and “Truncated thinking” matched their tooltips, all six records remained indexed and there were no page errors. The production daemon stayed untouched. Broad browser and race runs were outside this ticket's verification scope.
