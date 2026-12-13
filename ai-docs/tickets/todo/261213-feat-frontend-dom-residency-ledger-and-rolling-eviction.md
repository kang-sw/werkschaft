---
title: "프론트엔드 문서별 DOM 상주 원장, 스칼라 재하이드레이션 및 양방향 회수"
parent: 261213-epic-frontend-structural-perf-and-authoring-contract
related:
  261213-feat-frontend-single-scheduler-and-static-contract-gate: prerequisite
---

# Frontend Per-Document DOM Residency Ledger, Scalar Rehydration, and Bidirectional Rolling Eviction

## Background

Comparing the fresh headless Playwright census of `/s/eaterybotanicalsnifffreeness` against the long-lived session trace `Trace-20261213T105627.json.gz` exposed a **~9–10x long-lived DOM accumulation gap**:
- Fresh session load holds **18,776 connected nodes** (16,491 after scroll) + **3,207–4,763 detached `virtualStore` nodes** across 5–6 frames (~22k nodes total).
- A long-lived interactive tab accumulated **188,687 total renderer DOM nodes** and **1,330.86 ms `Layerize`**, amplifying every layout and paint operation.

Repository archaeology identified five structural residency holes causing unbounded long-lived growth even though virtualization code is active:
1. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-virtual.js:115-194`: collapsing a topic retains its full detached DOM children in `virtualStore`; reclamation computes `eligible.length - 20` rather than bounding total retained nodes or records, and wide exemptions (docked, overview, maximized, terminal, edit, selection, open asks) protect entire massive topics.
2. `agents-plugin-tool/internal/wswhiteboard/assets/stream.js:1-3,269-307`: history admission throttles entry rate but explicitly never evicts admitted rows once mounted, and returns unused rows to DOM-bearing gap payloads.
3. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conversation.js:306-327,392-422`: the 150-entry conversation cap only evicts when `pin === true` (following the bottom); scrolling up disables eviction indefinitely.
4. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frame-cap.js:76-93,136-165`: soft frame cap of 12 exempts visible, docked, maximized, selected, active, and pinned frames without participating in an aggregate document budget.
5. Moving nodes into `<template>` or `DocumentFragment` caches hides them from layout without freeing Chromium renderer node counts.

## Decisions

- **Bidirectional off-screen DOM eviction (`(3743)=a`):** Apply bidirectional rolling DOM eviction to both whiteboard history streams and conversation timelines (including unpinned/scrolled-up reading states) farthest from the reading anchor, preserving reading anchors and gap/cursor recovery; rely on application search for full-history lookup rather than retaining all historical DOM for browser `Ctrl+F`. Rejected: retaining all historical DOM unconditionally.
- **Protected-residency exhaustion policy (`(3744)=a`):** Never silently evict active editing, IME composition, text selection, unsaved drafts, live ask controls, or open interactive surfaces; when protected residency fills the document ceiling, pause auto-expanding new optional content and present an explicit manual load affordance. Rejected: silently auto-collapsing user-docked panels to enforce caps.
- **Scalar collapsed-topic state (`(3740)=a`, `ai-docs/manuals/frontend-authoring.md`):** Replace detached DOM subtree hoarding in `virtualStore` with lightweight scalar rehydration metadata and bounded data caches; count any short-lived transition cache explicitly in the residency ledger.
- **Compatibility tier: T0 (transparent).** Browser-local DOM/virtualization management using existing topic/history/conversation endpoints and DOM contracts; no HTTP schema, wire format, or persisted store changes.

## Constraints

- Binding manuals: `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/live-ui-workflow.md`, `ai-docs/manuals/testing.md`, `ai-docs/manuals/release-compatibility.md`.
- Prerequisite `261213-feat-frontend-single-scheduler-and-static-contract-gate`: all DOM reconciliation, measurement, and eviction work must run through the enforced `wsReadPhase`/`wsWritePhase` scheduler and pass the static source contract gate.
- Preserve user drafts, active IME composition, text selection, open ask controls, focus, and scroll reading anchors across eviction and rehydration.
- Draft text or a single open ask inside a large topic must protect that active interaction island without forcing unrelated historical entries of the same topic to stay permanently mounted.
- Routine `go test` and Playwright runs execute on `w5090` via `ws/exec.locked(profile: "w5090", ...)`.

## Phases

### Phase 1: Per-Document Residency Ledger, Scalar Rehydration, and Bidirectional Rolling Eviction

1. **Per-document residency ledger and reasoned protection leases:**
   - Introduce a per-document residency ledger aggregating board topics, whiteboard history rows, conversation entries, measurement probes, and embedded `doc-frame` iframes (`dashboard-frame-cap.js`).
   - Track four explicit counters: connected DOM nodes, retained detached/template nodes, cached data bytes, and protected-lease residency (observable via diagnostic inspection for tests).
   - Replace ad-hoc exemption booleans with explicit reasoned protection leases (`focus-ime`, `selection`, `open-ask`, `terminal`, `docked`, `nav-transaction`) released deterministically on their corresponding lifecycle events.
   - When protected leases consume the residency ceiling, stop auto-expanding additional optional topics/history and expose a clear manual load/expand affordance without destroying active edits, IME, selection, asks, or user-docked panels (`(3744)=a`).

2. **Scalar topic rehydration (eliminate detached DOM hoarding in `dashboard-board-virtual.js`):**
   - Replace detached DOM tree retention in `virtualStore` with scalar state records (`key`, `revision`, `height`, `cursor`, `disclosureState`, `draftState`) plus a bounded data cache (or reload from existing topic/history routes) so settled collapsed topics retain **0** detached historical body DOM.
   - Reject stale async rehydration completions using session generation and revision guards.
   - Allow at most a small, node-counted transition cache during active animations/swaps that drains to 0 on settle (counting any `<template>` or `DocumentFragment` contents honestly).
   - Keep active interaction islands (drafts, open asks, focus/IME, selection) alive while dehydrating unrelated historical rows in the same topic.

3. **Bidirectional rolling eviction for whiteboard history (`wswhiteboard/assets/stream.js`) and conversation (`dashboard-conversation.js`):**
   - Add bidirectional rolling window eviction to `wswhiteboard/assets/stream.js`: evict admitted off-screen rows farthest from the reading anchor in either scroll direction into lightweight scalar gap/cursor placeholders (no DOM-bearing gap payloads), preserving estimated height and scroll anchor stability, and rehydrating smoothly by stable row key/cursor when scrolled back (`(3743)=a`).
   - Extend `dashboard-conversation.js` eviction beyond `pin === true`: maintain a bounded rolling window around the active reading anchor even when scrolled up/unpinned, evicting farthest entries on either edge with cursor/height preservation so scrolling back rehydrates cleanly without jumping the user's reading position (`(3743)=a`).
   - Progressively bound individual giant rows/bodies so a single huge entry cannot defeat row-count caps.
   - Integrate `dashboard-frame-cap.js` protected frames into the shared residency ledger so embedded `about:srcdoc` frames respect the aggregate document ceiling.

4. **Verification:**
   - Add deterministic JS/unit tests covering residency ledger accounting, protection lease acquisition/release, ceiling exhaustion manual-load behavior (`(3744)=a`), scalar collapsed-topic rehydration with stale-revision rejection, and bidirectional rolling eviction for both whiteboard history and unpinned conversation (`(3743)=a`).
   - Verify static contract gate + existing dashboard/whiteboard JS & Go test suites pass on `w5090`.
   - Verify reading anchor stability, IME/draft/selection/ask survival, and DOM node plateau across repeated back-and-forth history/chat scrolling.
