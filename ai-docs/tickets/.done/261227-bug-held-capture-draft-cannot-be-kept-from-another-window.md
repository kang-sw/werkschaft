---
title: "다른 창에서 만든 글 첨부가 있으면 보류된 초안을 편집하거나 보관할 수 없는 문제"
related:
  261227-bug-composer-text-lost-on-quick-reload: the other draft fault measured in the same settling run; edits the same draft modules
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: the lane that showed the red; its allow-list needs this stem until the repair lands
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: ff298ee76bd0cd7e
sage-review-completeness-reviewed: ff298ee76bd0cd7e
promoted: 2026-12-27
completed: 2026-12-27
---

# A held draft cannot be edited or kept when its text attachment belongs to another window

## Background

The held-draft card (camera/window capture recovery) offers Edit, Keep and Discard. When the held
version carries a text attachment that another window created, Edit and Keep fail and only Discard
works. The text and the bytes stay in the store, so nothing is lost, but the user cannot get the
draft back into the composer.

Cause, measured (settling run of 2026-12-27 at `92873159`, headless Chromium):
`assets/dashboard-drafts-store.js:288` checks the attachment bytes with
`draftFilesIncomplete(next.active.draft, next.active.textFiles, next.active.textMine && new Set(next.active.textMine))`.
`draftHasFile` (`:443-447`) then ignores every file whose id is not in the owner set. For a version
that belongs to another window `textMine` is `[]`, so a file whose bytes are present counts as
missing and the action ends with `Recovery attachment bytes unavailable`.

- At the failure: `lostTextFiles=[1]`, one text file with 27 bytes, `textMine=[]`, one image with
  94 bytes.
- Experiment: with the owner set left out of this one call, the whole `foreign=true` case of
  `TestCaptureHeldBrowser` passes, including the reload, both Keep actions and the removal.
- The image check one line above (`:287`) has no owner filter. The other two callers
  (`dashboard-drafts-commit.js:246`, `dashboard-drafts-commit-prep.js:167`) pass none either.
- No commit, ticket or test gives a reason for the owner set (`261215-feat-composer-binary-file-drop-and-local-path-attach` read in full: no mention or requirement of an owner filter on held checks). It arrived with `df30047e81` (2026-12-17), whose message does not mention it; before `df30047e81`, the held check (`dashboard-drafts.js:775`) checked `missingText` with no owner filter.

`testdata/capture-held.browser.cjs:284-330` already covers the case and is red because of it.

## Decisions

- (8705) The held-version check counts a text or binary attachment as present when its bytes are
  present, whoever owns it: `dashboard-drafts-store.js:288` passes no owner set. Installing the
  version gives foreign files fresh numbers through the existing `restoreDraft` path, the same way
  foreign images already behave. `draftFilesIncomplete` is a pure predicate, so nothing else is
  counted, moved or deleted.
  Rejected: adding the foreign ids to `textMine` before the check, because that claims ownership of
  a file another live window may still use.
- (8720) [technical, auto-confirmed] Keep `restoreDraft`'s owner-set check (`assets/dashboard-drafts-recovery.js:289-290`) unchanged so foreign text/binary attachments retain the same `textfileslost`/`binfileslost` notice + fresh-number re-restore behavior as foreign images (`imgslost`), and record this retained notice in the Phase 1 Result.
  Rejected: suppressing the notice inside `restoreDraft`, which widens the one-call predicate fix into recovery-notice semantics and diverges from foreign image behavior.

## Constraints

- Storage rules of Decision (35) in `261212-feat-desktop-status-camera` stay as they are: no capture
  data in legacy-visible storage, no version silently overwritten.
- A version whose bytes are really missing must still be refused with the same error.
- Do not change the assertions of `testdata/capture-held.browser.cjs`.
- Tier T0: page script only, no stored shape changes.
- Read `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/dashboard-style.md`,
  `ai-docs/manuals/live-ui-workflow.md` and `ai-docs/manuals/testing.md` before editing.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)

## Prior Decisions

- 261212-feat-desktop-status-camera (2026-12-13, Decisions): "Present the protected draft as a held, explicitly user-controlled recovered draft... Offer explicit keep, edit and discard. Restore beside the protected draft under fresh image numbers." — bearing: constrains
- df30047e81 (2026-12-17, commit): "Keep metadata and marker numbers separate for each attachment kind while sharing the existing IndexedDB transaction and Blob retention path." — bearing: supports
- 261215-feat-composer-binary-file-drop-and-local-path-attach (2026-12-17, Constraints): "Pending temp binary blobs persist in IndexedDB (ws.dashboard.recovery), with metadata-only localStorage projection and missing-blob reporting on restore." — bearing: supports
- 5f26ad91f3 (2026-12-24, commit): "Keep five complete classic-JS fragments in loader order inside the existing dashboard.js IIFE; all five fragments are LF-only and below the size ceiling." — bearing: constrains
- 20aeba664e (2026-12-26, commit): "draftCommittedContent set to null on store resets (recovery-action settle, its failure path) and captureInstallVersion (an installed version is not this renderer's commit)." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/assets/dashboard-drafts-store.js and agents-plugin-tool/internal/wsdashboard/testdata/draft-merge.test.cjs |
| scope.surface | internal | draftFilesIncomplete call and signature inside dashboard-drafts-store.js IIFE |
| scope.new_public_symbol | no | none; internal IIFE helpers only |
| scope.new_type_contract | no | none; stored draft and IndexedDB shapes unchanged |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/testdata/capture-held.browser.cjs (already covers foreign=true) and testdata/draft-merge.test.cjs |
| complexity.reuse_points | confirmed | draftFilesIncomplete and draftHasFile in dashboard-drafts-store.js:443-451; captureInstallVersion and restoreDraftFiles in dashboard-composer-binfiles.js:339-378 |
| complexity.side_effect_risk | low | draftFilesIncomplete is a pure read-only predicate; ownership and fresh-number assignment stay in restoreDraft and restoreDraftFiles |
| risk.correctness | moderate | must keep refusing genuinely missing blobs while accepting foreign-owned text and binary blobs without mutating textMine |
| risk.fit | low | aligns dashboard-drafts-store.js:288 with the adjacent image check at :287 and the other two draftFilesIncomplete callers (commit.js:246, commit-prep.js:167) |
| risk.test | moderate | TestCaptureHeldBrowser covers foreign=true end-to-end; no existing Node test invokes captureShowHeld or draftFilesIncomplete, so add one in testdata/draft-merge.test.cjs (or adjacent draft Node test) |
| risk.security_or_contract | low | T0 page-script-only predicate fix; Decision (35) protected isolation and textMine ownership rules stay unchanged |

## Phases

### Phase 1: Count attachments by their bytes, not by their owner

- Confirmed during promotion grounding: `261215-feat-composer-binary-file-drop-and-local-path-attach`
  (read in full) gives no reason for the owner set.
- Drop the owner set at `assets/dashboard-drafts-store.js:288` as in `(8705)`. If no caller passes
  `mine` to `draftFilesIncomplete` afterwards, remove the parameter there; `draftHasFile` keeps it
  while other callers (`assets/dashboard-drafts-recovery.js:289-290`) need it.
- Add a Node test in `testdata/draft-merge.test.cjs` (no existing Node test invokes
  `captureShowHeld` or `draftFilesIncomplete`; its VM harness loads the assembled draft IIFE block
  via `readAssetSource('wsdashboard', 'dashboard-drafts.js')` at `:13-20`, so tests invoke
  `draftFilesIncomplete` / `captureShowHeld` directly inside the VM context) for: foreign text file
  with bytes is accepted; foreign binary file with bytes is accepted; a file without bytes is
  refused. Record the retained foreign-owner notice behavior per `(8720)` in the Result.
- Verification: `TestCaptureHeldBrowser` headless passes for both `foreign` values and does not
  skip; the draft Node tests pass (`node testdata/draft-merge.test.cjs`,
  `node testdata/textfiles.test.cjs`, `node testdata/binfiles.test.cjs` from
  `agents-plugin-tool/internal/wsdashboard`, or their Go wrappers `TestDraftRecoveryMerge`,
  `TestTextFileComposerClientSuite`, `TestBinFileComposerClientSuite`); `TestJSTestwaitRatchet`,
  `TestCSSClassesDoNotCollideAcrossModules` and `TestScriptLineStartMetadata` pass on the final
  head.
- If the browser lane's allow-list (`261226-feat-browser-playwright-sweep-lane-and-skip-visibility`,
  Phase 2; path not yet landed on `develop`) has landed before close, remove the
  `TestCaptureHeldBrowser` entry.

### Result (05abddd166) - 2026-12-27

- `draftFilesIncomplete` lost its `mine` parameter and the held-version check passes no owner set
  (`assets/dashboard-drafts-store.js`), so text and binary attachments count when their bytes are
  present (8705). A file without bytes is still refused with the same error. `draftHasFile` keeps
  `mine` for `restoreDraft`.
- Retained notice (8720): `restoreDraft`'s owner-set check is unchanged, so installing a foreign
  version still shows the `textfileslost`/`binfileslost` notice and re-restores the files under
  fresh numbers, as foreign images do with `imgslost`.
- `testdata/draft-merge.test.cjs` drives the held card's action for text and binary files, with and
  without bytes. It failed on the old call site with `Recovery attachment bytes unavailable`. A
  test of the predicate alone would not have caught the fault.
- Browser allow-list (`261226-feat-browser-playwright-sweep-lane-and-skip-visibility`, Phase 2):
  not landed at `c58c2d629e`, so there was no `TestCaptureHeldBrowser` entry to remove.
- Verification at `05abddd166`: `TestCaptureHeldBrowser` PASS headless, `foreign=false` and
  `foreign=true` both ran; `TestDraftRecoveryMerge`, `TestTextFileComposerClientSuite`,
  `TestBinFileComposerClientSuite` PASS (`-tags browser`); Node draft-merge ok, textfiles 14/14,
  binfiles 36/36; `TestCSSClassesDoNotCollideAcrossModules`, `TestScriptLineStartMetadata`,
  `TestJSTestwaitRatchet` PASS.
- Review: `lite` plus medium performance, both clean.
