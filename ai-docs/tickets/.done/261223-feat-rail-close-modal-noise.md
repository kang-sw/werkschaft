---
title: "세션 영구 종료 확인 모달 UI 단순화 (비활성 하위 세션 접기·조용한 요약형)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 01e3ed21938debbc
sage-review-completeness-reviewed: 01e3ed21938debbc
completed: 2026-12-23
---

# Simplify the permanent session-close confirmation modal

## Background

The permanent-close modal now exposes every affected and excluded descendant in full, which makes long cascades noisy and pushes the confirmation actions below the fold. The existing coordinator already has the authoritative preview, exact deepest-first order, localized state labels, cancellation guard, and close-incomplete outcome dialog. This ticket is a standalone frontend and localization refinement of that settled contract; it does not redesign the close protocol or change backend cascade behavior.

## Goal

Make the permanent-close modal calm and scannable while keeping every safety-relevant fact inspectable: show active descendants immediately, fold inactive descendants and excluded linked sessions into quiet expandable disclosure rows, preserve exact backend order when expanded, keep cancellation a no-op, and keep the close-incomplete result legible without adding a second close path.

## Decisions

- **(6802)=a — Owner confirmed 2026-12-23:** Show active descendants (`running`, `awaiting_permission`, `compacting`, `holding`) immediately. Collapse inactive descendants (`idle`, `parked`, `archived`, `handed_off`, `closed`) into one quiet expandable disclosure row with counts by state, for example `비활성 하위 세션 N개 (대기 X · 파킹 Y) ▸ 펼치기`, or `함께 종료되는 하위 세션 N개 (대기 X · 파킹 Y) ▸ 펼치기` when there are zero active descendants. Expanding replaces the active-only list with the full cascade plan in the exact backend deepest-first order. **Rejected:** (b), all descendants collapsed by default; (c), a top 3–5 preview.
- **(6803)=a — Owner confirmed 2026-12-23:** Use quiet summary styling: a human label plus a subtle tonal state chip per row; remove browser `<ol>` numbering from descendant rows; replace the loud red `.rdnote.bad` Archive-versus-permanent-close warning box with a calm secondary single-line notice; soften `Sessions to close before the target, deepest first` / `대상 전에 종료할 세션, 가장 깊은 것부터` to `Sub-sessions closed together` / `함께 종료되는 하위 세션`; keep the buttons strictly Cancel plus the danger Close permanently action, with no Archive button inside the modal; preserve the Close-incomplete outcome dialog, with no state chips and the failed group tinted. **Rejected:** (b), add an Archive button inside the modal; (c), keep raw IDs always visible.
- **(6804)=a — Owner confirmed 2026-12-23:** Preview layout and visual density through the standalone HTML mockup at `ai-docs/assets/mockups/261223/rail-close-modal-noise/index.html`, committed at `2cc6f2e331ed` and mounted on the whiteboard as `p1040`, before implementation. **Rejected:** (b), skip the mockup.
- **(6812)=a — Owner confirmed 2026-12-23:** Approve `ai-docs/assets/mockups/261223/rail-close-modal-noise/index.html` (`2cc6f2e331ed`, `p1040`) as the implementation reference for layout and density: reduce the heavy lead from 688px scrolling to 315px non-scrolling.
- **(6813)=a — Owner confirmed 2026-12-23:** Use a concise single-line notice that fits within the 460px modal width: Korean `대상과 하위 세션이 모두 중지되며 되돌릴 수 없습니다.`, concise English, and equivalent localized wording in all 11 supported locale tables. **Rejected:** (b), a longer two-line notice.
- **(6814)=a — Owner confirmed 2026-12-23:** Hide the raw 26-character reply-ID/slug on default collapsed rows and expose it through a hover tooltip. When the disclosure list is expanded, show it inline as subtle secondary monospace metadata for keyboard and touch accessibility. **Rejected:** (b), hover tooltip only even when expanded.
- **(6815)=a — Owner confirmed 2026-12-23:** Unify the existing `excluded linked sessions` group with the same quiet single-line expandable disclosure pattern: `제외된 연결 세션 N개 ▸ 펼치기`, with concise English and equivalent wording in all 11 supported locales. **Rejected:** (b), keep a separate always-expanded section.
- **(6816)=ok — Owner confirmed 2026-12-23:** This is a standalone `todo/` ticket with one Phase 1 targeting the `v0.56.2` release train on `develop`. Implementation launches immediately in parallel on `develop` upon `ready/` promotion, per `(6818)=a`. Compatibility Tier is **T0 transparent** under `ai-docs/manuals/release-compatibility.md`: no MCP, hello, store, config, or API-schema changes. Update all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/*.json` with double-quoted full-key literals so `TestEveryEnglishKeyIsUsed` and `TestOtherTablesHold*` can see them; the non-live asset path requires a Go rebuild per `ai-docs/manuals/live-ui-workflow.md` Trap 4. The approved mockup is `ai-docs/assets/mockups/261223/rail-close-modal-noise/index.html` (`2cc6f2e331ed`).
- **(6817)=ok — Owner confirmed 2026-12-23:** Keep `agents-plugin-tool/internal/wsagent/rail_close_plan.go` untouched. Implement pure frontend/i18n classification from the existing backend state enum: `running`, `awaiting_permission`, `compacting`, and `holding` are active/visible; `idle`, `parked`, `archived`, `handed_off`, and `closed` are inactive/folded. Any unrecognized or future state defaults to visible/active so safety-relevant rows are never hidden. Do not extend the `/agents/{id}/close-preview` JSON schema with backend grouping fields; preserving the current schema keeps the change T0 and retains the exact deepest-first order on expansion.
- **(6826)=a — Owner confirmed 2026-12-23:** Accept unknown nonblank session states in the close preview and render those descendants immediately as visible active rows with the raw state text in a neutral chip. Preserve all other validation, including rejection of `closed`/`handed_off` target or affected rows and server plan-token revalidation. Excluded sessions with an unknown state stay inside the (6815) folded row. Update the three existing unknown-state test assertions from reject to accept. **Rejected:** (b), keep refusing the preview and leave visible-by-default as a classifier-only fallback.
- **(6827)=ok — Owner confirmed 2026-12-23:** Omit the inactive disclosure row completely when there are zero inactive descendants; active-row IDs then stay tooltip-only per (6814). **Rejected:** a zero-count row, which has nothing to expand.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- Read and follow `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/live-ui-workflow.md`, `ai-docs/manuals/testing.md`, and `ai-docs/manuals/release-compatibility.md` before implementation. The applicable repository conventions also bind `ai-docs/manuals/shipped-surface-boundary.md` for tooling sources and `ai-docs/manuals/performance.md` for `agents-plugin-tool/`.
- Preserve the safety invariants: Cancel is a no-op; confirmation is always required, including an idle leaf; the full deepest-first cascade remains inspectable after expansion; the disclosure toggle stays reachable in long lists; and the existing pre-submit guard, close token, outcome reconciliation, focus restoration, and stale-preview behavior remain unchanged.
- The backend is not part of this change. Do not modify `agents-plugin-tool/internal/wsagent/rail_close_plan.go`, the close-preview/outcome routes, their JSON shape, or the deepest-first execution order. The frontend must treat the existing backend state value `permission` (currently localized by `js.rail.close.state.permission`) as the approved awaiting-permission category rather than introducing a new wire value.
- Keep the confirmation surface on `window.wsConfirm` and its existing Cancel/danger action contract (`agents-plugin-tool/internal/wsdashboard/assets/confirm.js:12-43,45-77`). Do not add an Archive action to this modal. Preserve the dismiss-only Close-incomplete dialog path in `rail-close.ts:225-232` and its no-chip outcome rendering at `:157-161`.
- Where the mockup's initial toggle settings differ from `## Decisions`, the decisions win: the mockup opens with the long notice and with expanded-row IDs off, while (6813) requires the short notice and (6814) requires IDs shown on expansion. The mockup has no excluded-sessions scenario; (6815) defines that row.
- Follow the borderless Material tonal surface system and dark-theme mockup rules in `dashboard-style.md`; use existing tokens, visible focus, calm secondary tones, and no high-contrast container borders. Keep the disclosure control keyboard reachable and usable on touch.
- Keep frontend state bounded and keyed, avoid detached DOM retention or polling, and preserve read/compute/write scheduling and focus/IME behavior from `frontend-authoring.md`.
- Maintain all 11 locale tables (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`). Every new or changed key must use a double-quoted full-key literal so `TestEveryEnglishKeyIsUsed` and `TestOtherTablesHold*` detect it. Do not hardcode visible English in markup.
- Use the fast-verification-first frontend policy: `node frontend/build.mjs --install`; `npm run --prefix frontend verify`; `python3 scripts/generate-package-assets.py` and its parity check; `go test ./internal/frontendcontract/...`; `go test -count=1 ./internal/wsi18n ./internal/wsdashboard` with focused filters as needed; and a live-source visual check in both themes. Do not run unfiltered `-tags browser` suites for `internal/wsdashboard` or `internal/wswhiteboard`.
- Any modified test must remain independently runnable and use inherited/shared condition-based waits. Do not add fixed sleeps, per-test timeout literals, or new raw timer waits.

## Verified Source Map

The following anchors were read on the bound branch before drafting this ticket. Re-find named symbols if implementation changes move line numbers.

| Surface | Verified evidence and implementation relevance |
|---|---|
| Existing typed preview contract | `agents-plugin-tool/frontend/src/lib/rail-close.ts:9-15` defines `ClosePreview` with `target`, `affected`, and `excluded`; `:54-70` lists the accepted frontend state values and `:60-69` maps them to localized keys. `:94-112` validates complete unique membership, rejects unknown state strings, and rejects closed/handed-off target or affected rows, and `:146-169` currently renders target, affected, and excluded groups. |
| Current noisy rendering | `rail-close.ts:151-161` chooses `<ol>` for `affected`, emits every raw ID in `<code>`, and emits a state span before outcome rendering. The implementation must replace this with active/inactive disclosure projection while preserving outcome behavior. |
| Safety and outcome paths | `rail-close.ts:225-236` preserves unknown/stale/partial outcome handling; `:239-269` performs the preview, mandatory `wsConfirm`, guard recheck, submit, and focus restoration. Existing tests cover idle-leaf confirmation/cancel/no-write at `agents-plugin-tool/frontend/src/lib/rail-close.test.ts:346-377` and full preview/order/token behavior at `:379-420`. |
| Modal shell | `agents-plugin-tool/internal/wsdashboard/assets/confirm.js:12-43` builds the dialog and only creates the danger accept button for a non-report confirmation; `:45-77` owns close, Escape, focus restoration, and the two-button action row. |
| Rail-close CSS | `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail.css:265-284` makes `.rail-close` scrollable and currently styles the numbered `ol`, `ul`, IDs, and state spans. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-popovers.css:33-52` defines the loud `.rdnote.bad` and shared dialog button tones to soften/reuse. |
| Existing localized keys | `agents-plugin-tool/internal/wsi18n/tables/en.json:8637-8661` and `ko.json:8637-8661` contain the title, accept label, warning/effects copy, affected/excluded headings, outcome strings, and state labels. The current technical headings and long effects notice are visible at `:8639-8642`; all 11 tables must stay key-complete. |
| Backend state and order | `agents-plugin-tool/internal/wsagent/rail_close_plan.go:102-121` projects live state (`permission`, `compacting`, `running`, `holding`, `archived`, `idle`, plus closed/handed-off); `:148-180` projects parked/closed records. Traversal recurses before appending each affected node at `:270-304`, and the plan order appends affected IDs before the target at `:362-367`. No backend grouping field is needed. |

## Prior Decisions

- 261217-feat-rail-child-close-cascade-and-archive-transparency (2026-12-18, commit 6a5e4d0c5578): owner decision (5752)=a: every permanent close, including idle or descendant-free leaves, requires the shared confirmation modal; Archive stays immediate. This ticket revises only the modal presentation. — bearing: constrains
- 261217-feat-rail-child-close-cascade-and-archive-transparency (2026-12-18, commit): "Incomplete or unsupported preview prevents the new coordinator from submitting." — bearing: constrains
- 2cc6f2e331ed (2026-12-23, commit): "Committed exploratory HTML mockup per /lead-mockup Step 3 before whiteboard mounting and Owner visual review." — bearing: supports
- b118ddca182b (2026-12-18, commit): "Replaced dynamic js.rail.close.* concatenation with literal typed groupKeys/stateKeys tables so the i18n unused-key sweep sees every group and state key;" — bearing: constrains
- 261217-feat-rail-child-close-cascade-and-archive-transparency (2026-12-18, commit): "T0 compatibility: memory-only close plan token and opt-in cascade preview/outcomes preserve legacy close request/response bytes." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | frontend TypeScript, dashboard CSS, confirmation copy, and all 11 locale tables |
| scope.surface | cross-module | existing `rail-close.ts` coordinator, classic dialog shell, rail styles, and 11 locale tables; backend remains untouched |
| scope.new_public_symbol | no | Phase 1 changes existing coordinator rendering and locale keys; no new exported symbol requested |
| scope.new_type_contract | no | existing ClosePreview and CloseOutcome shapes retained by decision 6817 |
| scope.test_surface | existing | `rail-close.test.ts` already exercises modal safety and ordering; extend it independently for disclosure states and IDs |
| complexity.reuse_points | confirmed | `window.wsConfirm`, existing `ClosePreview`, `CloseOutcome`, `stateKeys`, and `groupKeys` |
| complexity.side_effect_risk | moderate | rendering feeds an irreversible close confirmation but retains existing guarded submission |
| risk.security_or_contract | moderate | (6826) relaxes only the unknown-state check in preview admission at rail-close.ts#L94-L112; other validation and server plan-token revalidation stay |
| risk.correctness | high | the UI summarizes an irreversible action, so unknown states must remain visible and expansion must preserve exact order |
| risk.fit | moderate | strict TypeScript, classic dialog shell CSS, and 11 locale tables must remain synchronized |
| risk.test | moderate | requires typed unit coverage, locale parity, frontend contract gates, targeted Go tests, and visual checks |

## Phases

### Phase 1: Reduce close-modal noise without weakening disclosure

Implement the approved mockup as a frontend/i18n-only refinement of the existing rail-close coordinator.

- Classify the existing preview rows into active/visible and inactive/folded categories in TypeScript. Treat unknown/future states as active/visible, labelled with the raw state text in a neutral chip, and relax only the state check in `isClosePreview` to admit them (6826). Preserve target separately and keep the affected array's backend order untouched.
- Render active descendants immediately with human labels and subtle tonal state chips. Remove browser numbering from descendant rows. Keep the exact target and active descendant semantics clear without adding an Archive button.
- Render inactive descendants as one quiet expandable disclosure row with per-state counts, omitted entirely when there are no inactive descendants (6827). When expanded, replace the active-only projection with every affected node in the original deepest-first order. Keep the toggle sticky/reachable in long lists and expose hidden IDs in subtle monospace metadata when expanded; collapsed rows use a hover tooltip only.
- Render excluded linked sessions through the same quiet single-line disclosure pattern, with counts and expansion behavior. Preserve their existing semantic separation from the close cascade.
- Replace the red Archive-versus-close paragraph and technical affected heading with the approved concise notice and softer headings in all 11 locales. Keep the Close-incomplete outcome dialog unchanged, including its failed-group tint and no state chips.
- Extend `agents-plugin-tool/frontend/src/lib/rail-close.test.ts` with isolated assertions for active/inactive classification, unknown-state visibility, counts, no disclosure row at zero inactive descendants, exact expanded ordering, excluded disclosure, ID visibility, the concise notice, and unchanged cancel/no-write and outcome behavior. Change the `bogus`, `constructor`, and `toString` preview assertions from reject to accept, and keep every other rejection case, adding a blank-state one. Add or adjust only the smallest directly affected harness support.

Acceptance:

- An idle leaf still opens confirmation and Cancel performs only `close-preview`, with no destructive request.
- Active descendants are visible immediately; inactive descendants and excluded linked sessions, when present, are each represented by a quiet expandable disclosure row with localized counts; an empty group renders no row.
- Expansion shows the complete affected cascade in the backend's exact deepest-first order, and descendants in unknown states are never folded. A preview with an unknown state opens the modal; one with a blank state, or a `closed`/`handed_off` target or affected row, is still refused.
- Collapsed rows hide raw IDs except for hover tooltip; expanded rows show IDs as accessible secondary monospace metadata.
- The modal is visually aligned with `2cc6f2e331ed`/`p1040`, its disclosure toggle remains reachable in long lists, and its actions are only Cancel and Close permanently.
- Close-incomplete retains its current report semantics: no state chips, failed group tinted, and dismiss-only dialog behavior.
- All 11 locale tables pass key and placeholder parity; no backend source or close-preview schema changes are present.

### Result (db3e166a3367) - 2026-12-23

- **Landed (`db3e166a3367`):** Implemented the permanent session-close confirmation modal refinement as a T0 frontend + CSS + 11-locale `wsi18n` change (no backend or `/agents/{id}/close-preview` JSON schema edits):
  - `agents-plugin-tool/frontend/src/lib/rail-close.ts`: Relaxed only the state check in `isClosePreview` to admit unknown nonblank states (including `unknown`) while retaining blank/non-string rejection and `closed`/`handed_off` target/affected rejection (`(6826)=a`). Classified `running`, `permission`, `compacting`, `holding`, and any unrecognized nonblank state as immediately visible active rows with human labels and subtle tonal state chips (neutral chip + raw text for unknown states); folded inactive descendants (`idle`, `parked`, `archived`, `handed_off`, `closed`) into one quiet sticky expandable disclosure row with localized per-state counts (omitted when zero inactive descendants per `(6827)=ok`); folded excluded linked sessions using the same disclosure pattern (`(6815)=a`). Expansion renders the complete affected cascade in exact backend deepest-first order and reveals raw IDs as subtle inline monospace metadata (tooltip-only when collapsed per `(6814)=a`). Scoped preview layout/notice under `data-mode="preview"` and kept Close-incomplete outcome reports on `data-mode="outcome"` with no state chips and `.rdnote.bad` intact.
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail.css`: Styled `.rail-close[data-mode="preview"]` quiet summary rows, tonal state chips, sticky keyboard-reachable disclosure toggles, inline expanded monospace IDs, and calm secondary single-line notice without altering `.rdnote.bad` or outcome/other delete dialogs.
  - `agents-plugin-tool/internal/wsi18n/tables/*.json` (all 11 locales): Added/updated the 16 close-modal localization keys (concise single-line notice per `(6813)=a`, softened sub-sessions heading, disclosure summary/count/toggle copy) with full double-quoted key literals.
  - `agents-plugin-tool/frontend/src/lib/rail-close.test.ts` and `agents-plugin-tool/internal/wsdashboard/testdata/rail-close-browser-helpers.cjs`: Added isolated unit coverage for active/inactive classification, unknown-state acceptance and visibility, zero-inactive omission, exact expanded ordering, excluded disclosure, tooltip vs inline IDs, concise notice, and unchanged cancel/no-write and outcome behavior; updated shared browser helper for collapsed/expanded disclosure verification.
- **Verification (`db3e166a3367`):**
  - `node --test frontend/src/lib/rail-close.test.ts`: 20/20 pass.
  - `node frontend/build.mjs --install && npm run --prefix frontend verify`: pass (typecheck, 5096 unit + 2556 node tests, `frontendcontract` + `jstestwait`).
  - `python3 scripts/generate-package-assets.py && python3 scripts/generate-package-assets.py --check`: pass.
  - `go test -count=1 ./internal/wsi18n`: pass (11-locale parity, unused-key sweep, placeholder & duplicate-key checks).
  - `go test -count=1 -run 'RailClose|Confirm|GeneratedAsset|I18n|TestGitWatcherFoldsRefreshRequests|TestExecJobsChangedReachesTheRailStream' ./internal/wsdashboard`: pass.
  - `go test -tags browser -count=1 -run '^(TestSubagentChildCloseBrowser|TestRailArchiveTrashBrowser)$' ./internal/wsdashboard`: pass.
  - Visual check (Playwright, dark/light & ko/en): `compared live-heavy-collapsed-dark.png vs ref-mockup-heavy-dark.png: match` (460px modal width, 297px non-scrolling height, single-line notice, sticky disclosure, Close-incomplete outcome unchanged).
  - Omitted: unfiltered `-tags browser` sweeps for `internal/wsdashboard`/`internal/wswhiteboard` (per ticket/manual constraints) and full unfiltered untagged `./internal/wsdashboard` (exceeded 10m default timeout; replaced by focused package filter above).
- **Review:** Full 4-lens `:large` review (`code-review-correctness`, `code-review-fit`, `code-review-test`, `code-review-performance`) over `bb2725a29649..db3e166a3367` — all 4 partitions clean (0 Critical, 0 Important; 4 Minor noted in findings artifacts: 3 Fit, 1 Test; no `escalation:` signals).
- **Decisions:** Used backend wire value `permission` (not `awaiting_permission`) per `rail_close_plan.go:111`; scoped preview notice/disclosure styling strictly under `.rail-close[data-mode="preview"]` so `.rdnote.bad` and Close-incomplete outcomes stay untouched.

## Verification

Run from `agents-plugin-tool/` and record actual results in the implementation Result:

1. Build with `node frontend/build.mjs --install`, then run `npm run --prefix frontend verify` (typecheck, unit tests, Node suites, frontend contract and wait ratchet).
2. Run `python3 scripts/generate-package-assets.py` then `python3 scripts/generate-package-assets.py --check` (`scripts/generate-package-assets.py#L229-L232`); dashboard CSS and generated JS under `internal/wsdashboard/assets/` are live-source surfaces, whereas changed Go-embedded locale tables require a Go rebuild/reload (`ai-docs/manuals/live-ui-workflow.md#L94-L102`; `agents-plugin-tool/internal/wsi18n/i18n.go#L31-L32`).
3. Run `go test -count=1 ./internal/frontendcontract/...` and targeted untagged tests, including `go test -count=1 ./internal/wsi18n ./internal/wsdashboard` or exact filters for changed contracts. Confirm `TestEveryEnglishKeyIsUsed`, `TestOtherTablesHoldEveryEnglishKey`, `TestOtherTablesHoldOnlyEnglishKeysAndNames`, placeholder parity, and duplicate-key checks.
4. Run the focused frontend unit test directly (`node --test frontend/src/lib/rail-close.test.ts`) and keep every new test independently runnable. No fixed waits or per-test timeout literals.
5. Perform the required live-source/visual check in light and dark themes against the approved mockup: 460px modal width, 315px non-scrolling reference density, active rows, folded inactive counts, expanded deepest-first cascade, excluded disclosure, focusable disclosure control, concise notice, and unchanged Close-incomplete report.
6. Do not run unfiltered `go test -tags browser ./internal/wsdashboard` or `./internal/wswhiteboard`; if a targeted browser repro is needed, use only the exact `-run` filter and record the omitted broad suites.

## Notes

This is a ticket draft, not implementation evidence. The source map and verification list are preparation anchors; implementation must re-check moved lines, report warnings honestly, and preserve the approved decisions without silently changing the settled scope.
