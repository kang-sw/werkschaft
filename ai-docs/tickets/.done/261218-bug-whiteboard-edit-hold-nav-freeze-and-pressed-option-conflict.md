---
title: "화이트보드 편집 보류 시 네비게이션 먹통 및 선택 버튼 충돌·UI 설정 바깥 클릭 해제 불가 수정"
blocked-by:
  - 261216-feat-whiteboard-realtime-inplace-update-and-motion
related:
  261216-feat-whiteboard-realtime-inplace-update-and-motion: completed predecessor (a32c6bb969ca); regression origin (completed 2026-12-18)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 40fcf3185553ecb2
sage-review-completeness-reviewed: 40fcf3185553ecb2
completed: 2026-12-18
---

# Fix Whiteboard Edit-Hold Navigation Freeze, Pressed-Option Conflict Locking, and UI Settings Outside-Click Dismissal

## Background

The Owner-reported 2026-12-18 09:48:06 frontend-dump diagnosis identifies three connected defects after commit `a32c6bb969ca` (`261216-feat-whiteboard-realtime-inplace-update-and-motion`, completed 2026-12-18) landed. Merge `a32c6bb969ca` changed the realtime patcher/staging files implicated in the held-navigation and pressed-option paths; the Settings open/pointer-events path predates it: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-drawer.css#L10` was introduced by `44d2c73625` on 2026-11-25.

1. **Navigation is queued or swallowed by whiteboard edit/conflict holds.**
   - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-staging.js:585-592` defines `boardHeldNow(topic)`; it returns true for any `selection` hold, active drag/deferred state, or an `edit` hold (including `!topic`, the matching topic, composition, or missing latest HTML).
   - `dashboard-board-staging.js:596-628` defines `boardApplyPending` / `boardApplied`; navigation callbacks are queued when `boardHeldNow` is true and only retried later. `boardHome` (`dashboard-board-staging.js:668-685`) runs navigation through `boardApplyPending(go)`, and `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-staging.js:576-583` exposes `boardApplyPending` as `wbPill.apply` inside `boardPendingBadge`.
   - Current user-navigation call sites routed through this gate are `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frames.js:583`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-references.js:210`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conv-navigation.js:80`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-tracker-palette.js:158`, `agents-plugin-tool/internal/wsdashboard/assets/overview.js:812-813`, `agents-plugin-tool/internal/wswhiteboard/assets/stream-events.js:30`, `agents-plugin-tool/internal/wswhiteboard/assets/stream-panels.js:261`, and `agents-plugin-tool/internal/wswhiteboard/assets/pill.js:983,1007-1010`. Besides these sites, `boardHome`, and the lifecycle shell-return retry at `dashboard-board-staging.js:643-645`, the only other gate user is the separate no-retry explicit apply at `pill.js:1004`. When a hold is active, a supplied navigation retry is stored in the replaceable `boardAfterApply` slot and only rerun by `boardApplied`; a caller without a retry returns without navigating, so topic/session/overview/jump-link/panel/stream/pill navigation appears frozen.

2. **A pressed option button without a typed draft becomes a persistent edit hold and `changed` conflict.**
   - `agents-plugin-tool/frontend/src/board-json/protect.ts:16-17` puts `.opt[data-opt][aria-pressed="true"]`, `.btn[data-v][aria-pressed="true"]`, `button.no-toggle[aria-pressed="true"]`, and `[data-no]` in `PRESSED_DRAFT_SELECTOR`; `protect.ts:75-89,101-125` treats any matching element as protection and returns option value from `localDraftText`.
   - `agents-plugin-tool/frontend/src/board-json/patch.ts:1038-1050` (`classifyItemConflict`) classifies a still-active item as `changed`; `patch.ts:1310-1319` (`keepLeaf`) keeps the leaf, defers it, and writes a conflict indicator when a draft is present.
   - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-json.js:396-398` (`boardJsonEditorHeld`), `:530`, `:582`, and `:649-651`; `dashboard-board-staging.js:500-507` also scans pressed option controls and `textarea,input` as board guards; `dashboard-board-staging.js:585-592`, `:596-628`, and `:668-685` then propagate the held state into navigation. Clicking an option without note/IME/text-selection input therefore leaves a persistent blocking hold when `wb:patch` updates the item.

3. **UI 설정 (`data-settings-open`) outside-click dismissal leaves `.frames` unresponsive.**
   - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-popover-actions.js:181-183` sets `data-settings-open` on open and removes it on close.
   - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-drawer.css:10` applies `:root[data-shell][data-settings-open] .frames { pointer-events: none; }`.
   - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-shell-bridge.js:619` posts `press` on a frame `pointerdown`; `:328-333` handles `press` by calling `railPopClose(false)`, closing companion menus, and dispatching `ws-shell-focus`. With `.frames` receiving no pointer events while Settings is open, an outside click over the framed area can fail to reach that dismissal path and leaves the page area unresponsive until Settings is closed another way. Inspect and harden the dismissal path so clicking outside `UI 설정` reliably closes it and restores `.frames` interaction.

The original frontend-dump artifact was not found in the bounded repository search; the report is task context, while the source references below are independently checkable. Browser reproduction remains Phase 1 verification.

Existing dismissal coverage: `dashboard-rail-worktree-actions.js:474-480` already captures shell outside clicks with popover/opener, model-picker, confirmation and drag exclusions; its blur fallback is at `:481-489`. `agents-plugin-tool/internal/wsdashboard/testdata/settings-root.browser.cjs:95-97` tests outside dismissal before loading a session. Extend this fixture over a loaded session and inspect the real pointer target before introducing another handler; the reported failure is not proof that no capture handler exists.

## Decisions

- **(5862) Fix the 2026-12-18 navigation freeze regression (`a32c6bb969ca`) with full three-part scope:** Confirmed by Owner 2026-12-18.
  1. **Decouple all navigation from whiteboard edit/conflict holds:** User-initiated navigation (topic switch, session switch, overview/home, jump links, panel/stream/pill navigation) MUST NEVER be queued or blocked by `boardHeldNow` / `boardApplyPending`, even when an item holds an active edit or `changed` conflict. Holds protect only background in-place patching of the held item/topic.
  2. **Soften pressed-option (`aria-pressed="true"`) conflict locking:** Clicking an option button without a typed note/IME/text-selection draft MUST NOT create a persistent blocking `changed`-conflict edit hold when `wb:patch` updates the item. It must reconcile cleanly with a lightweight non-blocking notice while preserving real typed/IME/selection drafts safely.
  3. **Verify and harden `UI 설정` (`data-settings-open`) outside-click dismissal:** Inspect how `.frames { pointer-events: none }` interacts with `#gmenu`/settings drawer dismissal so clicking outside `UI 설정` reliably closes it instead of leaving `.frames` unresponsive.

- **(5887) Shell-owned outside-pointer dismissal over removing frame suppression:** Auto-confirmed technical fact-populator gap. Handle outside pointer events at the shell capture boundary, including targets retargeted to the shell by `.frames` suppression, through the existing `railPopClose(false)` lifecycle. Keep `#gmenu` and its opener excluded, preserve inside controls, and verify that closing removes `data-settings-open` and restores interaction. Rejected: simply removing `.frames` suppression, which permits background-frame actions while the popover is open and still relies on cross-document press delivery. The exact shell handler placement is implementation detail; prove the real pointer target path in the browser.

- **(5885) Incoming canonical state wins for draft-free pressed-option conflicts:** Owner confirmed option a. Clear stale local pressed state without auto-submit when the incoming patch differs; preserve real typed/IME/selection drafts. This avoids submitting stale clicks after prompt wording or options changed. Rejected: retaining a still-valid local pressed choice while advancing the remote baseline.

- **(5886) One bounded inline non-modal one-line status notice per affected item:** Owner confirmed option a and approved this exact visual contract without a separate mockup. Use existing tonal tokens, no Copy/Discard controls, no focus move, no hold/pending ownership; replace rather than accumulate; clear on next local interaction or navigation. Rejected: a global toast instead of item-local feedback. Phase 1 must compare a result capture side by side against this approved contract.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- **Compatibility:** Tier T0 client-side `wsdashboard`/`wswhiteboard` JS/CSS only; no MCP tool, protocol, stored shape, or config manifest change.
- **Preserve real user input:** Real typed text, dirty form controls, Korean IME composition, active text selection, popup/reply drafts, and genuine `changed` conflicts on typed drafts remain protected and continue to defer in-place patching of the affected item/topic.
- **Testing rules:** Follow the unified wait criteria and browser-test constraints in `ai-docs/manuals/testing.md`; do not add fixed sleeps or per-test timeout literals. Keep new browser tests condition-based and run them only through targeted filters.
- **Decision-ID fence:** Owner-confirmed decision `(5862)` remains authoritative. `global_decision_id_floor=5884`; new IDs reserved 5885..5894 only. The ticket handler must queue any unsettled choice by its playbook.

## Prior Art

- Typed board patcher and draft protection live in `agents-plugin-tool/frontend/src/board-json/protect.ts` and `patch.ts`, with unit tests in `protect.test.ts` and `patch.test.ts`.
- Whiteboard staging/pending and navigation integration live in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-staging.js`, `dashboard-board-json.js`, `dashboard-frames.js`, and `agents-plugin-tool/internal/wswhiteboard/assets/{pill,stream-events,stream-panels}.js`.
- Existing regression surfaces include the Node VM held-navigation suite `agents-plugin-tool/internal/wsdashboard/testdata/board-navigation.test.cjs`, the Playwright hold/press fixture `agents-plugin-tool/internal/wsdashboard/testdata/board-hold-pill.browser.cjs`, the Playwright JSON fixture `agents-plugin-tool/internal/wsdashboard/testdata/board-json-live.browser.cjs`, and the Node VM suites `agents-plugin-tool/internal/wsdashboard/testdata/board-scroll-update-boundary.test.cjs` and `agents-plugin-tool/internal/wsdashboard/testdata/board-virtualize.test.cjs`; reuse the existing dashboard/whiteboard harnesses rather than creating a parallel test stack. The VM settings open/close assertion in `agents-plugin-tool/internal/wsdashboard/frontend-idle.test.js:386-406` covers the `data-settings-open` attribute, not an outside click over `.frames`.

## Prior Decisions

- 33779d7c9f9 (2026-12-18, commit): "NAV-1 requires bounded navigation through long-lived drafts." — bearing: superseded for user navigation by Owner-confirmed (5862); background patch/draft protection remains constrained
- 7e8b2eae379d (2026-12-17, commit; predecessor confirms the underlying protection contract): "Use the draft owner's key, current text and controller identity before explicit resolution so stale clipboard actions cannot clear a later or unrelated draft." — bearing: constrains
- 892bc5d9e0 (2026-11-29, commit): "Split dashboard-lifecycle.js (105,763 B) into 5 contiguous files strictly < 40,960 B each while keeping the concatenated dashboard.js output byte-for-byte identical" — bearing: constrains
- 44d2c73625 (2026-11-25, commit): "Replaced sibling :has(+/~), :has(...:empty), and document-root/high-ancestor (:root, html, body, .dash, .dbody, .dwrap, .dgrid) :has() rules with explicit SSR+JS data-* attributes" — bearing: constrains
- 1a0e6a96b3 (2026-11-09, commit): "Live refresh listens on the host for click as well as input/change: the brief named input/change, but option and assumed-button picks only fire click" — bearing: constrains
- fa688946f1 (2026-11-04, commit): "Only policy option buttons changed; the assumed confirm/correct buttons keep their pressed fill since the user named the options only." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/frontend/src/board-json/protect.ts and patch.ts; agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-staging.js, dashboard-board-json.js, dashboard-frames.js, dashboard-composer-references.js, dashboard-conv-navigation.js, dashboard-tracker-palette.js, overview.js, dashboard-rail-popover-actions.js, dashboard-drawer.css, dashboard-shell-bridge.js; agents-plugin-tool/internal/wswhiteboard/assets/pill.js, stream-events.js, stream-panels.js; listed dashboard tests |
| scope.surface | cross-module | Existing wbPill.apply navigation gate, board-json protection and patch path, and dashboard shell press path |
| scope.new_public_symbol | no | Decision 5862 names existing boardHeldNow, boardApplyPending, PRESSED_DRAFT_SELECTOR, data-settings-open and shell press paths without naming a new exported symbol |
| scope.new_type_contract | unknown | The lightweight non-blocking notice and draft-free reconciliation result are not given a type or signature in the ticket |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/testdata/board-navigation.test.cjs, board-hold-pill.browser.cjs, board-json-live.browser.cjs, board-scroll-update-boundary.test.cjs, board-virtualize.test.cjs; agents-plugin-tool/frontend/src/board-json/protect.test.ts and patch.test.ts |
| complexity.reuse_points | confirmed | boardApplyPending and boardHeldNow, defaultIsProtected and localDraftText, railPopClose and data-settings-open, and the shell-bridge press path |
| complexity.side_effect_risk | high | The change couples live drafts, IME, selection, shell pointer events and frame navigation |
| risk.correctness | high | Queued navigation and pressed-option deferral can freeze user actions or retain stale content |
| risk.fit | moderate | The fix must remain inside the T0 realtime patcher and the existing hold contract |
| risk.test | high | Typed, IME, selection, pointer-events and navigation behavior need focused browser and VM coverage |
| risk.security_or_contract | moderate | The T0 client-only surface and the explicit duty to preserve real user input constrain the change |

## Phases

### Phase 1: Fix navigation decoupling, pressed-option conflict softening, and UI 설정 outside-click dismissal

Implement all three parts of Decision `(5862)` in the existing board patcher/staging and dashboard shell code:

1. **Navigation decoupling:** Remove navigation from `boardHeldNow` / `boardApplyPending` gating across all user-initiated navigation paths (topic/session switch, overview/home, jump links, panel/stream/pill navigation), while keeping holds scoped to background in-place patching of the held item/topic. Ensure jump/stream/pill callers never silently swallow or indefinitely queue navigation when an edit/conflict hold exists.
2. **Pressed-option softening:** Adjust `PRESSED_DRAFT_SELECTOR`/protection and conflict handling so a clicked option button with `aria-pressed="true"` but no typed note/IME/text-selection draft does not create a persistent blocking `changed`-conflict edit hold when `wb:patch` updates the item; apply incoming canonical state and clear stale local pressed state without auto-submit per (5885), and show the one-line item-local status notice per (5886). Preserve protection and blocking conflict behavior for real typed drafts, IME composition, and active selections.
3. **Settings outside-click dismissal:** Follow (5887) using the existing shell-owned capture/close lifecycle in `dashboard-rail-worktree-actions.js:474-480` rather than depending on a suppressed frame pointer event. Extend `settings-root.browser.cjs` with a loaded session, actual pointer target assertions and existing exclusions before adding any handler. Harden the `UI 설정` open state so clicking outside the settings popover (including over the `.frames` area where `pointer-events: none` applies) closes the drawer, removes `data-settings-open`, and restores `.frames` pointer interaction, while clicks inside `#gmenu` continue to operate settings controls normally.

Verification boundary:
- **Fast-verification-first frontend gates** (from `agents-plugin-tool` as applicable):
  - `node frontend/build.mjs --install`
  - `npm run --prefix frontend verify`
  - `python3 scripts/generate-package-assets.py`
  - `go test ./internal/frontendcontract`
  - Targeted untagged `go test` covering affected dashboard/whiteboard board packages and the new/updated test harness helpers
- **Unit coverage:** Extend `protect.test.ts` / `patch.test.ts` to verify pressed-option state without typed/IME/selection draft is not treated as a persistent blocking conflict, while real typed/IME/selection drafts remain protected. The existing Node VM suite `agents-plugin-tool/internal/wsdashboard/testdata/board-navigation.test.cjs:96-201` currently asserts held-navigation coalescing, so it is a retirement target for the navigation-gate change. Also audit later cases in that suite, `board-home-ack.test.cjs:37-61`, `board-anchor.test.cjs:401-414`, and `session-reset-retention.test.cjs:200-213`. Retire obsolete navigation waits while preserving safe pending-update acknowledgment, independent shell-return cleanup and target identity. Run these affected Node suites explicitly: the frontend suite registry omits several of them.
- **Retained-focus and legacy coverage:** Exercise a remote patch while the clicked pressed option still owns focus (`protect.ts:80-81`) and through the legacy staging path (`dashboard-board-staging.js:500-504`). Neither independent guard may retain a draft-free blocking conflict. Preserve mixed-draft copy behavior pinned by `patch.test.ts:970`; do not clear unrelated input.
- **Targeted browser repro test (run only with `-tags browser -run <TestName>`, never unfiltered browser suites):** Add/extend a browser repro covering:
  1. Pressed option + `wb:patch` applies incoming canonical state, clears stale local pressed state without submission, does not freeze navigation, and does not leave a persistent blocking `changed` hold. Assert the (5886) notice lifecycle, bounded replacement, lack of focus movement and hold ownership.
  2. An active typed/conflict hold still allows topic switch, overview/home, and pill navigation to complete immediately.
  3. Clicking outside `UI 설정` over the suppressed frame area closes the drawer, clears `data-settings-open`, and restores `.frames` interaction; inside controls and the opener remain functional.
- **Approved visual contract:** Decision (5886) in this ticket is Owner-approved in lieu of a separate mockup. Record a result capture and a side-by-side comparison against its one-line inline notice, tonal tokens, and no-action/no-focus/no-hold requirements.
- Report the exact commands and pass/fail output in the phase Result; leave broader unfiltered suites to integration/review sweeps.

### Result (7861fd573a) - 2026-12-18

User navigation acknowledges pending changes and resolves fresh targets immediately, including when an edit, selection or conflict keeps an item pending. Only an active Overview transition coordinates landing. Explicit pull still reports an outstanding edit and the separate shell return is cleaned up on Overview exit or session reset.

Keyed updates and legacy section restoration clear changed draft-free choices without submission. Dirty form controls, notes, IME composition, selection and popup drafts keep their existing protection. A single localized status line explains the reset in all 11 languages. The Settings shell handles outside pointerdown via the existing close lifecycle while frame suppression and opener/inside exclusions stay in place. T0, client only. No protocol or stored-format changes.

| Approved (5886) | Chromium result |
| --- | --- |
| One inline tonal line per affected item, without controls, focus movement or pending ownership. | ![Focused option and the single choice reset status](../assets/261218-bug-whiteboard-edit-hold-nav-freeze-and-pressed-option-conflict/choice-notice.png) |
| Replace the status and clear it on local interaction or navigation. | The 838 × 107 capture shows one muted line using the card and muted foreground tokens. Chromium confirmed the original button kept focus, the reset caused no submission or pending hold, replay left one status and a local option click cleared it. Navigation clears the status in `boardBeforeNavigate`. The capture matches (5886). |

Verified from `agents-plugin-tool` with the local Playwright module and Chromium cache, `WS_REQUIRE_FRONTEND_BUILD=1` and `WS_BOARD_HOLD_SHOTS=/private/tmp/tyke-tag-easel-5886`. All checks below exited 0 unless marked. One existing esbuild size warning for `remote-chat.mjs` (1.1 MB), zero other warnings.

- `node frontend/build.mjs --install` built 90 bundles. `npm run --prefix frontend verify` passed typecheck, 4558 TS tests, Node suites (2377 + 57 + 1 passed, 3 unrelated optional Chromium skips by runner design) and contracts.
- `python3 scripts/generate-package-assets.py` passed with no tracked asset drift. `go test ./internal/frontendcontract` passed. `go test -count=1 -v ./internal/wsi18n` passed 33.
- `node --test internal/wsdashboard/testdata/{board-navigation,board-home-ack,board-anchor,session-reset-retention,board-scroll-update-boundary,board-virtualize}.test.cjs internal/wswhiteboard/testdata/pill-layout.test.cjs` passed 181, no skips. `node --test --test-name-pattern='settings' internal/wsdashboard/frontend-idle.test.js` passed 1.
- `go test -count=1 -v -run '^(TestOverviewDismissDoesNotTouchBoardScroll|TestBoardJSON(ClientTranslationSubset|ParityAndLegacyBytes|WarmMutationAndDelta|SemanticIdentitiesAndInputs|GeneratedDevModule|AssetRoute)|TestBoardSwapCarriesACheckRowsAnswer|TestWhiteboardEffectsHistoryLayoutAndClientGuards|TestBoardTimelineAnswerJumpUsesHistoryOwner|TestConversationPresentationValidatedBoardNavigation|TestConversationBoardNavigationAttribution|TestPill(Layout|RedrawsTypingOnceAFrame|Segments|PendingCountIgnoresObserverDelivery|ReadsFarItemsByTheirTopic|TitleDefersToTheDashboard|CountsAnsweredCheckRows))$' ./internal/wsdashboard ./internal/wswhiteboard` passed 16 untagged tests. Browser-tagged selectors ran in the next command.
- `go test -tags browser -count=1 -v -run '^(TestBoardHoldPillBrowser|TestBoardJSONLiveBrowser|TestSettingsOutsidePointerBrowser|TestBoardSwapCarriesACheckRowsAnswer|TestBoardTimelineAnswerJumpUsesHistoryOwner|TestConversationPresentationValidatedBoardNavigation)$' ./internal/wsdashboard` passed all six, including both ws and sse. The shell received the suppressed press on `body.dash.live.shell`. The session saw no pointerdown or click until a second gesture, after frame hit-testing returned from none to auto.
- `go test -tags browser -count=1 -v -run '^TestBoardHoldPillBrowser$' ./internal/wsdashboard` passed all nine configurations, including T05 to T01, Home and Overview with a saved T02 note and its update held.
- `go test -tags browser -count=1 -v -run '^TestSettingsAndEmptyRootBrowser$' ./internal/wsdashboard` exited 1 before and after the handler change on the unrelated en@601 footer overlap. The compact right slot was 195 px wide with a 216 px lock control. The lead tracks this separately. The original assertion and CSS remain intact. The independent pointer test above passed.

- `node --test internal/wsdashboard/testdata/{wbupdate-virtualstore-perf,board-navigation,session-reset-retention}.test.cjs` passed 82 with no skips after review repairs. `git diff --check 2d600438f5..7861fd573a` passed.

Full correctness, fit, test and performance review covered `2d600438f5..1aea11cdfa44`. A second set of reviewers cleared `1aea11cdfa44..7861fd573ab1` after the Quick Look repair and simultaneous navigation and shell-return coverage in both orders. Quick Look compares against the prior staged item before replacing it and keeps the original topic mounted during active edits and selections. No remaining review findings.
