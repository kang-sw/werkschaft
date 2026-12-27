---
title: "Electron 창 닫기·이동이 beforeunload 거부로 조용히 취소되는 문제"
related:
  261225-feat-capture-overlay-clipboard-copy-and-paste-restore: discovered-by (real-Electron acceptance, lead decision (8141))
dropped: 2026-12-26
---

# Electron window close or navigation is silently cancelled by a page beforeunload veto

## Background

During real-Electron acceptance of
`261225-feat-capture-overlay-clipboard-copy-and-paste-restore` on the ThinkPad
(Windows 11, Electron 45, 125% scale), steps `4.source-close-frozen` and
`4.renderer-navigation-frozen` stalled: the product correctly cancelled the
frozen capture, but the secondary window never closed (and a navigation never
completed). Electron emitted `will-prevent-unload` for the window.

Attribution (worker report 2026-12-25 16:39Z, evidence on the ThinkPad under
`C:\Users\ki608\smock-evidence\run-*`):

- The only vetoing listener (1 of 11 across top and session realms, CDP probe
  run-0XdQZf) was the rail.js `leaveGuard` closure registered at
  `dashboard-drafts-recovery.js:415`. The ExtDock listener
  (`dashboard-lifecycle.js:177`) reported `extDockUnsaved=false`; preview was
  not dirty.
- The hold is transient: `dashboard-drafts-commit.js:232` sets
  `draftUnsaved=true` at the start of every draft save. A post-veto probe
  (run-LdkfqZ) found every listener quiet with the draft `{saved: true,
  needsDecision: false}`.
- The replacement secondary window's composer visibly held a
  `[capture:window] ` capsule (17 chars), inherited through the shared
  live-session draft from an earlier capture Apply step.
- No product Electron code handles `will-prevent-unload`, so Electron cancels
  the close or navigation without any user-visible prompt.
- Veto runs: run-tpQDnG and run-A8vQQh (window close), run-LdkfqZ
  (navigation), run-0XdQZf (attribution). macOS classification:
  `mac-not-reached` (no retained Mac run reached step 4; no windowed Electron
  was launched on the Home Mac).

User-visible risk: a user who closes a dashboard window (or a navigation
happens) while a draft save is in flight, or while a draft holds content, sees
nothing happen. The capture-overlay branch does not touch any of these files;
its harness confirms Leave for that one close only ((8141) option A).

## Open Decision Queue

Last ID: (8144)

(8142) [open] [policy] Desired product behaviour for a page beforeunload veto in the Electron shell.
Options: (a) add a `will-prevent-unload` handler in the Electron main process
that shows a native Leave/Stay confirmation, keeping the page guard as is;
(b) narrow the page guard so it never vetoes during an in-flight save and only
for content that is not yet persisted, keeping Electron's silent cancel for
the remaining cases; (c) both (a) and (b). Recommendation: (c) - (b) removes
the spurious transient veto, and (a) guarantees that a genuine veto is never
silent.

(8143) [open] [technical] Cover both win32 and darwin in the fix and its acceptance over a Windows-only fix - `will-prevent-unload` and beforeunload semantics are cross-platform Electron behaviour; the Windows-only evidence reflects where the run happened (Home Mac windowed Electron is barred), not an OS-specific cause.

(8144) [open] [technical] Treat the capture capsule inherited into a replacement secondary window through the shared live-session draft as expected behaviour (out of scope) over treating it as a second bug - drafts are shared per session across windows; the capsule only made the guard observable. Uncertain: confirm if session drafts are not meant to follow a capture into another window.

## Constraints

- Real-Electron (windowed) verification runs on the ThinkPad interactive
  session only; never launch windowed Electron or headful browsers on the
  Home Mac.
- Do not loosen the capture-overlay harness `knownVeto()` check; once this
  lands, the harness Leave confirmation for `4.source-close-frozen` should be
  removable or turned into an assertion of the new behaviour.

## Phases

### Phase 1: Make beforeunload vetoes in the Electron shell correct and never silent

Implement the behaviour settled in (8142)-(8144). Expected touch points: the
drafts leave guard (`dashboard-drafts-recovery.js`,
`dashboard-drafts-commit.js` save-state flag) and, if (a) or (c), the Electron
main-process window wiring for `will-prevent-unload`. Verification: unit tests
for the guard state machine (no veto during an in-flight save; veto only for
unpersisted content), plus a real-Electron acceptance step on the ThinkPad
that closes and navigates a window with an in-flight save and with a held
draft, asserting the settled behaviour.


## Resolution (2026-12-26)

Consolidated into 261216-bug-electron-reload-will-prevent-unload-and-draft-guard per Owner (7614)=a.
