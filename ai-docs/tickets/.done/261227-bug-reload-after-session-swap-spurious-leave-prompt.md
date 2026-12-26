---
title: "세션 전환 직후 새로고침하면 입력한 글이 없어도 '페이지를 나가시겠습니까' 창이 뜨는 문제"
related:
  261216-bug-electron-reload-will-prevent-unload-and-draft-guard: prerequisite (landed; decided the present veto rule in (8142) and (8150))
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: ffaecdf3e9182384
sage-review-completeness-reviewed: ffaecdf3e9182384
promoted: 2026-12-27
completed: 2026-12-27
---

# Spurious leave-page prompt on a reload right after a warm session swap

## Background

A tab reload right after a warm session swap can raise the browser's leave-page
prompt although the user typed nothing. Seen intermittently in Playwright runs
(swap to a peer, swap back, reload) and verified by static code inspection at
develop `54418a0ed8` (originally traced at `143896a585`). Nobody has reproduced
it in an isolated test yet.

Verified trace (paths under `agents-plugin-tool/internal/wsdashboard/assets/`,
hand-written classic JS concatenated into `dashboard.js` at `pages.go:240-244`):

- The swap reset clears `draftLoaded`, `draftUnsaved`, `draftWrite`, and
  `draftInputKey` (`dashboard-session-reset.js:23-25`), and the drafts store
  reset hook clears `draftCommittedContent` (`dashboard-drafts-store.js:357-362`,
  assignment at `:360`).
- Boot starts `startDraftRecovery()` without awaiting it inside the deferred
  `bootComposer` step (`dashboard-lifecycle.js:56-67`, call at `:61`).
- Recovery's `finally` (`dashboard-drafts-recovery.js:237-242`) sets
  `draftLoaded = true`, clears `grid.inert = false`, and calls `saveDraft()` at
  `:241` when `!draftDetached && ctext && !draftCaptureRow && !(draftCaptureReadFailed && draftCaptureObserved) && !pendingCancelRestores.has(row)`.
  `commitDraft` sets `draftUnsaved = true` (`dashboard-drafts-commit.js:251`).
- With nothing stored, `restoreDraft` (`dashboard-drafts-recovery.js:261-268`)
  returns early at `:268` (`if (!d) return;`) before `draftSeedRestored`
  (`:420-426`), so `draftCommittedContent` stays `null`.
- The in-flight exemption of the `beforeunload` guard
  (`dashboard-drafts-recovery.js:431-437`, wrapped by `WsRail.leaveGuard` at
  `rail.js:34-41`) compares `draftWriteContent === draftCommittedContent`
  against `null` and vetoes.
- For a fully empty composer (`open: {}`, default tab), `draftProjection` is
  `null === previous`, so `draftCommitMirrorRegular` writes nothing
  (`dashboard-drafts-commit-prep.js:60-65`) and `rich` is false (no regular IDB
  transaction): the boot save takes the row Web Lock
  (`ws.dashboard.capture.<rid>`, `dashboard-drafts.js:109-111`) and reads the
  capture IndexedDB (`ws.dashboard.recovery.capture`,
  `dashboard-drafts-commit-prep.js:73`). Unloading during it loses nothing.
  (If `open`/`tab` are non-default, the boot save does write the localStorage
  mirror for view state.)
- A cold load has the same window. If the write fails, `commitDraft`'s
  rejection handler clears `draftCommittedContent = null` and sets
  `draftUnsaved = true` (`dashboard-drafts-commit.js:389-397`), so the veto
  stays until a write succeeds per `(8150)`.

## Decisions

- `(8570)` [technical, auto-confirmed] Seed `draftCommittedContent` once at the
  end of `startDraftRecovery` (after the local-cancel block in the loaded
  handler, `dashboard-drafts-recovery.js:226-236`, which runs in the same
  microtask chain as `finally`'s `saveDraft`), using
  `draftInputSnapshot(d, row).contentKey` (`dashboard-drafts-commit.js:181-213`),
  only when ALL of the following hold:
  1. `ctext` is present (gate on `ctext &&` first so VM unit tests in
     `frontend/src/lib/capture-recovery.test.ts:296-336` with `ctext: null` do
     not throw on `outbox`/`draftInputSnapshot`);
  2. recovery loaded nothing: `!legacy && !(record && record.active)` (both
     checked because `active` can exist when `prepared` is null at
     `dashboard-drafts-recovery.js:199-211`), `!deliveries.length`,
     `!outbox.length`, `!draftCaptureRow && !(draftCaptureReadFailed && draftCaptureObserved)`,
     `!pendingCancelRestores.has(row)` (map check across swaps, not only local
     `cancels`), and `!draftExitHeld && !draftActiveAmbiguity`;
  3. the current draft `d = readDraft()` is empty: `WsRail.emptyDraft(d)`
     (`rail-layout.js:63-69`, which also requires empty `open` and default
     `tab`) AND `!d.selections.length && !d.capsules.length && !d.mentions.length && !imgs.length`.
  - Why it cannot hide typed or cleared text: while recovery runs, `grid.inert`
    blocks user typing/paste inside `#composer` (`dashboard.tmpl:68,79`,
    `dashboard-drafts-recovery.js:43,240`); text entered before `bootComposer`
    or programmatically is present in `readDraft()`, preventing seeding; stored
    text fails condition (2) so clearing it still differs from the restored
    seed and vetoes; typing after seeding causes the guard's own `saveDraft()`
    to re-serialize `contentKey !== draftWriteContent`, nulling
    `draftWriteContent` (`dashboard-drafts-commit.js:225-229`) and vetoing.
  - Rejected: exempting an empty editor inside the `beforeunload` guard —
    breaks the guard's single rule and risks hiding cleared stored drafts.
- `(8571)` [technical, auto-confirmed] Leave the second spurious case out of
  scope: `open` and `tab` are part of `contentKey`, so a view-state change
  after the last commit (or between boot save and unload) can veto too. This
  decision note serves as the follow-up record (no separate ticket is required
  during Phase 1) — stripping `open`/`tab` needs its own evaluation of stored
  view-state value.
  - Rejected: widening this fix to drop `open`/`tab` from `contentKey`.
- `(8577)` [technical, auto-confirmed] Keep `(8150)`'s failed-write veto
  unchanged: do not exempt a failed boot save in `commitDraft`'s rejection
  handler (`dashboard-drafts-commit.js:389-397`). Seeding in
  `startDraftRecovery` resolves the in-flight and lock-wait windows only; a
  storage failure still clears `draftCommittedContent` and vetoes until a write
  succeeds, matching `(8150)`, `railscript_test.go:914-919`, and
  `draft-recovery.browser.cjs:453-491`.
  - Rejected: preserving `draftCommittedContent` on failure or special-casing
    seeded-empty failures in `commitDraft`, which weakens `(8150)`'s single
    failure rule.
- Compatibility tier: **T0** against `v0.56.2`. In-memory
  `draftCommittedContent` seeding only; no new storage field, no stored draft
  shape change, no MCP/wire/manifest change.

## Constraints

- `(8142)`(b) and `(8150)` stay in force: unsaved new content whose write is in
  flight still vetoes, and failed writes keep vetoing. This ticket only covers
  "nothing stored and nothing typed" during the boot-save in-flight / lock-wait
  window.
- A composer the user cleared while stored text exists must still veto: without
  the write, the old text comes back.
- Do not exempt an empty editor in general, and do not weaken the held-exit,
  missing-blob, Chat/Mail (`ExtDockHub`), preview-edit (`preview.js:90-94`), or
  settings-proposal (`dashboard-settings-extras.js:84-87`) guards.
- Keep the `beforeunload` guard function text shape intact so
  `testdata/draft-merge.test.cjs:21-24`'s regex extractor keeps matching.
- Gate new recovery-seed references on `ctext &&` so
  `frontend/src/lib/capture-recovery.test.ts:296-336` VM evals (`ctext: null`)
  remain green.
- No new storage field and no change to the stored draft shape (T0).
- Waits in tests are condition-based (`ai-docs/manuals/testing.md`).
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)

## Prior Decisions

- 261216-bug-electron-reload-will-prevent-unload-and-draft-guard (2026-12-26, Decisions): "(8150) beforeunload vetoes only when the serialized draft differs from the last committed snapshot; new unsaved content in flight, draftExitHeld, missing blobs and failed writes keep vetoing" — bearing: constrains
- 20aeba664e (2026-12-26, commit): "Content key = commitDraft's inputKey serializer with the caret (sel) dropped, factored into one synchronous helper draftInputSnapshot(d, row) used by commitDraft and the restore seed" — bearing: supports
- 8f920c21d4 (2026-12-26, commit): "guard semantics must stay identical; both keys are in-memory only (draftInputKey/draftWriteKey/draftWriteContent/draftCommittedContent never persist)" — bearing: constrains
- 5f26ad91f3 (2026-12-24, commit): "Keep five complete classic-JS fragments in loader order inside the existing dashboard.js IIFE; raw mid-function splitting and extra IIFE wrappers were rejected" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | assets/dashboard-drafts-recovery.js plus unit/browser tests (testdata/draft-swap.test.cjs, testdata/draft-recovery.browser.cjs or sibling browser spec) |
| scope.surface | internal | internal renderer draft recovery seeding in dashboard.js IIFE; no route, MCP, store, or wire surface |
| scope.new_public_symbol | no | none |
| scope.new_type_contract | no | T0; in-memory draftCommittedContent only |
| scope.test_surface | existing | railscript_test.go:787,920-1056, testdata/draft-swap.test.cjs:65-294, testdata/draft-merge.test.cjs:21-24,142, testdata/draft-recovery.browser.cjs:453-491, frontend/src/lib/capture-recovery.test.ts:296-336 |
| complexity.reuse_points | confirmed | draftInputSnapshot dashboard-drafts-commit.js:181-213, WsRail.emptyDraft rail-layout.js:63-69, draftSeedRestored pattern dashboard-drafts-recovery.js:420-426, Web Lock hold pattern testdata/capture-parallel.browser.cjs:143 |
| complexity.side_effect_risk | moderate | touches beforeunload draft leave-guard state; any overly broad seed risks losing typed or cleared drafts on reload |
| risk.correctness | high | subtle async/recovery edge cases (active-without-legacy blobs, pendingCancelRestores across swaps, pre-inert typing, failed writes) must never suppress a real veto |
| risk.fit | low | localized block inside startDraftRecovery loaded handler; no overlap with shell-bridge or footer tickets |
| risk.test | moderate | browser repro requires deterministic Web Lock interception on the 2nd ws.dashboard.capture.<rid> request without fixed sleeps |
| risk.security_or_contract | low | T0; no auth, MCP, storage schema, or wire protocol change |

## Phases

### Phase 1: No veto when nothing is stored and nothing was typed

Suggested shape: in `startDraftRecovery` (`dashboard-drafts-recovery.js`),
after the local-cancel block of the loaded handler (`:226-236`), when all
conditions of `(8570)` hold, set
`draftCommittedContent = draftInputSnapshot(d, row).contentKey` for the empty
current draft `d = readDraft()`.

Acceptance:

- Fresh boot or warm swap with nothing stored and an untouched empty composer
  (with default `open`/`tab` view state per `(8570)` and `(8571)`): the guard
  does not veto while the boot save is in flight or waiting on its Web Lock.
- A failed boot save still vetoes until a write succeeds per `(8150)` and
  `(8577)`.
- One typed character in that window (or text present before recovery
  completes) vetoes.
- Clearing stored text vetoes until the clear is stored.
- Existing pins stay unchanged: `railscript_test.go` (`TestRailDraftRestore`,
  `TestRailDraftLeaveGuard`), `testdata/draft-swap.test.cjs`,
  `testdata/draft-merge.test.cjs`, `testdata/draft-recovery.browser.cjs`
  (`failedStorage`), `frontend/src/lib/capture-recovery.test.ts`.

Verification:

- Unit cases in `testdata/draft-swap.test.cjs` (resetting
  `draftCommittedContent` and `draftInputKey` in the new test helper like
  production `resetSession` + `drafts-store` reset hook, without disturbing the
  existing test at `:258`; `railscript_test.go` does not execute
  `startDraftRecovery`) covering: untouched empty recovery seed (no veto while
  in flight), typed character during/before recovery (vetoes), clearing stored
  text (vetoes), active-without-legacy/outbox/pending-cancel exclusion (does
  not seed), and failed boot save (vetoes per `(8577)`).
- One headless browser test that fails before the fix every time, without a
  settle wait: swap to a peer, wrap `navigator.locks.request` in the session
  frame to hold the **second** request for `ws.dashboard.capture.<rid>` of the
  returned session (confirmed lock order: request 1 is `startDraftRecovery` at
  `dashboard-drafts-recovery.js:47`, request 2 is the boot `saveDraft` at
  `dashboard-drafts-commit.js:272`; holding a real lock beforehand would block
  request 1 and leave `draftLoaded` false), swap back, wait for the lock gate
  to be entered, dispatch a cancelable `beforeunload` and assert it is not
  prevented, then release the lock.
- A real tab reload variant with a prior user click and a `page` `dialog`
  listener, verifying that the end-to-end reload path shows no leave-page
  dialog after the fix (the deterministic Web Lock-gated test above is the
  required failing-before-fix / passing-after-fix regression gate; if the
  pre-fix timing race is intermittent in real reload, Phase 1 may still close
  on the deterministic test plus a clean post-fix real reload).
- Run `go test -tags browser -run '^(TestRailDraftRestore|TestRailDraftLeaveGuard|TestDashboardDraftRecoveryBrowser)$' ./internal/wsdashboard`
  (extending the `-run` pattern if the new browser test lives in a sibling Go
  test function), pure-Node draft tests (`draft-swap.test.cjs`,
  `draft-merge.test.cjs`), and `npm run --prefix frontend test` (covering
  `capture-recovery.test.ts`).

### Result (8ee960ddee) - 2026-12-27

- Recovery now seeds the in-memory committed key only for an untouched empty
  composer after the pending-cancel check. It reuses the editor snapshot read
  for the capture base. The guard, write-failure handling, view-state keys and
  storage format stay unchanged (T0).
- The new `TestDashboardDraftSwapReloadBrowser` kept the same session document
  across a warm round trip. Holding the second row lock until pagehide
  reproduced both a canceled event and a native reload dialog on both runs
  against `45c4081796` (`exec_antiquity-underfoot-wilder`). Both checks passed
  after the fix. The existing Chromium recovery suite, both rail draft tests,
  board JSON parity and CSS collision checks passed.
- The two draft Node suites passed 26/26, including first input, clearing a
  stored draft, failed save and retry, and recovery exclusions. Both VM draft
  stubs now return the selection, capsule and mention arrays used by production.
  Frontend build, package generation and byte parity, and `npm run --prefix
  frontend verify` passed with six unrelated optional skips and zero warnings.
- `TestScriptLineStartMetadata` exceeded the 500000-byte limit on base assets
  (501665 bytes, `exec_spoon-ramp-clapper`) and on the candidate (501694 bytes,
  `exec_snowboard-stiffness-derby`). The lead accepted separate repair on
  develop. The limit is unchanged.
- Full review of `45c4081796..8ee960ddee` finished in one round with four
  clean receipts and no Critical or Important findings. Minor notes covered
  automatic discovery of the manually run draft-swap suite, isolating the
  legacy-only exclusion, and clarifying the existing key declaration comment.
