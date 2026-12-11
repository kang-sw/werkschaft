---
title: Desktop 상태 표시줄 카메라와 선택 영역의 HTML 구조 전달
related:
  261210-feat-preview-card-region-capture-and-dom-lineage: region selection, note and delivery contracts
  261210-feat-preview-card-longpress-file-tracking: refresh and tracking interactions
  261128-feat-ws-dashboard-control-mcp-api: native capture and bounded semantic DOM
---

# Capture Desktop windows from the status bar and include intersecting DOM structure

## Background

A hover disappears as the pointer leaves its trigger. A useful bug report must preserve the transient screen and describe overlapping elements even when the selection center hits only one of them. File preview cards already support crop, note and draft attachment. Desktop currently captures only the main sender, and the attachment format assumes an image or frame with an absolute file path. A route re-render cannot recover transient UI.

## Decisions

- (02) Add one camera immediately right of UI Settings (`#gear` in `#slot-bot-left`). With no active session disable it. Rejected: choosing a destination when none is active. Target the Desktop main dashboard or an auxiliary window opened by this app on the same daemon. Browser-mode coverage is optional. Exclude arbitrary OS windows, other daemons and external web content.
- (03,16) Cover both the new camera and existing HTML/SVG file preview cards. Include bounded parent/child information for rendered elements whose boxes intersect the selection, including overlapping siblings. Exclude form values and content outside the selection. This extends the single center lineage in 261210-feat-preview-card-region-capture-and-dom-lineage. Image-only cards retain intrinsic pixel cropping and no DOM.
- (07) Select a target first, leave it usable while armed, then freeze on demand before drawing the region. Rejected: capture immediately on target selection, which prevents staging a hover.
- (16) Use the familiar camera flow: select and adjust the region, show the captured image and a plain-text note, apply to the receiving composer, send via the ordinary user action. Prepare a single implementation ticket through ready for Main Lead handoff.

- (17) While the target window is armed, freeze with Ctrl+Shift+A or, on macOS, also Command+Shift+A. Rejected: Ctrl+Shift+C (element inspection), Ctrl+Shift+F (reserved as a global search candidate), and a global accelerator. Outside the armed target keep existing shortcut behavior.
- (18) Pin the receiving session at entry and show it in the note. Cancel safely on receiver loss. Rejected: following focus changes, which could redirect attachments when the target window changes.
- (19) Use one bounded transient generation of viewport pixels, geometry and element metadata per Desktop freeze. Derive all crops and region context from that generation. Reject invalidated or mismatched results. Rejected: recapturing the live UI on selection or Apply, which loses hover state. Existing card capture timing remains unchanged.
- (20) Target T0 with additive, capture-specific capabilities. Preserve old capture requests and drafts. Preserve new information across an older writer round trip. Rejected: changing existing requests in place or relying on unknown draft fields. In agents-plugin-tool, desktop/electron/capture.cjs:18-24 rejects unknown keys and internal/wsdashboard/assets/dashboard-composer-delivery.js:18 drops unknown fields or rejects unsupported source kinds.

## Constraints

- Keep preview-card camera entry, refresh and tracking behavior. Preserve the shared `BoardPopupComposer`, latest-result semantics, deliberate note clears, capsule/image ownership, removal and deterministic delivery. Retain honest unavailable indications in older hosts. Preserve opaque-origin preview isolation, correlated messages, parent-side validation and bounds. Do not use approximate HTML rasterization.
- Preserve existing dashboard-control MCP opt-in, targeting, confirmation, redaction and fallback contracts. The interactive camera is a user action. A fresh route render must never be presented as the frozen live screen.
- Apply matching manuals under `ai-docs/manuals/`: `shipped-surface-boundary.md`, `performance.md`, `testing.md`, `release-compatibility.md`, `dashboard-style.md`, `frontend-typescript.md`, `live-ui-workflow.md`. Use the existing frontend workflow and freeze the Desktop interface before backend integration.

## Phases

### Phase 1: Deliver Desktop region capture and shared multi-element context

Build the complete user flow above. Reuse the current card geometry, note and draft machinery where applicable. Keep the status control accessible at compact widths. Extend the existing native capture path for app-owned windows without broadening unrelated IPC permissions. Preserve existing camera and settings controls. Retire center-only extraction as the sole supported path for participating HTML/SVG documents.

### Verification

- Exercise camera entry beside UI Settings at wide and narrow widths, with and without an active receiving session. Verify the real Desktop main window and an app-owned secondary, including a hover that disappears on pointer exit. Check Esc, cancellation, navigation and stale replies. No standalone OS capture.
- Verify clipped, scaled and zoomed selections, overlapping siblings, depth/size limits, omitted regions, hidden and sensitive content, nonparticipating frames and truncation indications. Preserve image-only captures and HTML/SVG fallback. Distinguish actual native pixels from DOM-only output.
- Drive selection, move, resize, note entry and clearing, Apply, draft restore, image removal, and send through an isolated inbox fixture. Assert only the selected pixels and bounded context arrive with the note and correct image association. Verify preview refresh, tracking reload, timeout, supersession and maximized surfaces.
- Exercise Desktop capture tests, frontend geometry tests, preview region and tracking browser tests, composer capture serialization, DOM privacy and daemon screenshot regressions. Document platform coverage and any unsupported surfaces.
- Verify both keyboard variants with target frame focus and a working hover. Ensure a single freeze per press, no interference in unarmed windows or developer tools, and no capture chrome in the PNG. Keep the frozen result intact while the underlying view changes. Test a disappearing source, lost receiver, stale cross-window replies and unsupported targets.
- Confirm that a supported older peer can still capture and deliver by the old path, a new renderer negotiates support with an older host, and a new draft survives an unrelated old-writer save and reopen. Record the tested versions, reader and writer evidence for T0 and any limitations.
