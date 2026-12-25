---
title: "캡처 오버레이 Electron 하네스 Windows 화면 좌표 이식"
related:
  261225-feat-capture-overlay-clipboard-copy-and-paste-restore: origin; lead decision (8054) gated macOS-hardcoded geometry on win32
---

# Port the capture overlay real-Electron harness geometry checks to Windows

## Background

The capture overlay real-Electron acceptance harness asserts window and crop geometry with values hardcoded for the macOS display (search `window-camera.electron.cjs`, around the step 4 secondary-display zoom/crop assertions). On the ThinkPad Windows 11 host at 125% display scale, step `4.secondary-zoom-crop` produced 577x578 where the macOS constants expect other sizes. The product behaviour was correct: the step-1, step-2, step-6 clipboard-copy and `4.stale-apply` checks passed on real Electron at `0e16fb9910`.

Lead decision (8054), 2026-12-25, accepted the ticket's surface evidence and had the origin ticket gate only the macOS-hardcoded geometry assertions on win32 as an explicit `not-run (mac-geometry)` result, never a silent pass. Product failures still block. This ticket removes that gate by making the geometry expectations platform-correct.

Host rule: windowed Electron runs happen on the ThinkPad interactive session, never on the Home Mac (machine rule `rule.no-windowed-electron-on-home-mac`). Code moves to the ThinkPad by git bundle or archive at a verified OID, never by pushing to origin.

## Decisions

- **(8138) Derive expected geometry at runtime from Electron display metrics (`(7602)=ok`):** Confirmed by Owner. Compute expected geometry at runtime from Electron display metrics (`scaleFactor`, work area, window content bounds) and assert relationships and tolerances. *Rejected:* per-OS constant tables (tables break on each new display scale or host, while derived expectations follow the display the test actually runs on).
- **(8139) Windows acceptance matrix covers 100%, 125%, and 150% display scaling (`(7603)=b`):** Confirmed by Owner. Verify on the ThinkPad interactive session at 100%, 125%, and 150% display scales, temporarily switching the ThinkPad display scale during the run and restoring the original ThinkPad display scale afterward (superseding `(8054)`'s no-settings-change default for this ticket's acceptance run only). *Rejected:* `(8139)` (a) testing only the ThinkPad's current 125% display scale.
- **(8140) Placement (`(7604)=ok`):** Confirmed by Owner. Standalone `todo/` backlog chore, stem `261226-chore-capture-overlay-windows-harness-geometry`, related to `261225-feat-capture-overlay-clipboard-copy-and-paste-restore` (`.done`; not a child because the origin landed with the explicit not-run gate under `(8042)`/`(8054)`).

## Constraints

- Test-harness change only; no product behaviour change. Keep every non-geometry assertion and the existing macOS expectations passing.
- Remove the win32 `not-run (mac-geometry)` gate only once the Windows expectations pass on real Electron across the settled 100%, 125%, and 150% matrix; no silent skips.
- Read `ai-docs/manuals/frontend-authoring.md`, `live-ui-workflow.md` and `testing.md` before editing; JS waits are condition-based only.
- After any ThinkPad run, restore host state (original display scale, clipboard, scheduled tasks, git `safe.directory` entries) and record evidence.

## Phases

### Phase 1: Platform-correct geometry expectations

Replace the hardcoded macOS geometry in the step 4 secondary-display zoom/crop checks (and any later mac-geometry-gated steps) with expectations derived from runtime display metrics, then remove the win32 gate. Verify on macOS by the existing harness path that does not open windows on the Home Mac (or on another macOS host if a windowed run is required), and on the ThinkPad interactive session at 100%, 125%, and 150% display scaling (restoring the original ThinkPad display scale afterward). Report each step pass/fail per scale with evidence paths.
