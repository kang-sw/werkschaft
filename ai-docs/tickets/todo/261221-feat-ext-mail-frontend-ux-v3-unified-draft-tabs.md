---
title: 메일 확장 프런트엔드 UX v3 — 단일 반응형 레이아웃, 차분한 인라인 펼침, 하단 고정 통합 초안 탭 및 AI 공동 저작
blocked-by:
  - 261221-feat-ext-mail-protocol-triage-html-coauthor-and-demo
  - 261216-feat-ext-chat-mail-hub-multi-instance-docking
related:
  261221-feat-ext-mail-local-archive-sqlite-and-path-config: archive retention indicators, resumable backfill progress/pause, and explicit local trim UI
  261216-epic-global-panel-drawer-docking: parent global docking epic synchronized with unified mail responsive layout
---

# Mail Extension Frontend UX v3 — Unified Responsive Layout, Quiet Inline Expansion, Stationary Multi-Draft Tabs, and AI Co-Authoring

## Background

The current `agents-plugin-tool/frontend/src/ext-chat/mail-view.ts` is an ~88-line wrapper extending chat's `RoomPane` with reversed rows, display-only stars, no folder total counts, no search/filter/bulk actions, no HTML body viewer, no draft tabs, and no AI co-authoring UX. Following multi-round visual iteration, the Owner approved the interactive HTML prototype v3 at `ai-docs/assets/mockups/261221/mail-extension/index.html` (with sibling `styles.css`, `app.js`, `mock-api.js`) in `(5471)=ok`.

This ticket delivers the full production Mail Extension frontend UX v3 inside the multi-instance `ext-mail` controller extracted by `261216-feat-ext-chat-mail-hub-multi-instance-docking` (Child #3), wired end-to-end to the dedicated single-file Mail Archive (`261221-feat-ext-mail-local-archive-sqlite-and-path-config`) and Mail Protocol / Co-Authoring / `lv4-chat-mail` demo backend (`261221-feat-ext-mail-protocol-triage-html-coauthor-and-demo`).

## Approved Visual Reference

- **Tracked interactive mockup v3** (Owner-approved in `(5471)=ok`):
  - `ai-docs/assets/mockups/261221/mail-extension/index.html`
  - `ai-docs/assets/mockups/261221/mail-extension/styles.css`
  - `ai-docs/assets/mockups/261221/mail-extension/app.js`
  - `ai-docs/assets/mockups/261221/mail-extension/mock-api.js`

All layout breakpoints, tonal surface hierarchy (`ai-docs/manuals/dashboard-style.md`), quiet inline sticky header geometry, stationary bottom draft tab strip interaction, and AI diff/privacy states must faithfully match this reference.

## Decisions

1. **Unified container-width responsive layout — zero 1-pane drilldown (`(5470)=b`, `(5471)=ok`, `(5472)=a`; explicitly supersedes `(122)=a`)**:
   - Measure rendered mail container width via `ResizeObserver` / CSS container queries (never `window.innerWidth`), integrating cleanly with Child #3's docked card (~640px), floating drawer (~900px), and wide expanded (~1280px+) hosts.
   - **Zero 1-pane drilldown mode**: remove any separate narrow-width full-screen drilldown or back-bar codepath for Mail.
   - **Container width `< 1280px`** (including ~640px docked card and ~900px drawer): expose ONLY **two** layout modes in the toolbar switcher:
     1. **List-Only (Inline Expansion)** — in-tree sticky-header expansion inside the infinite-scroll list.
     2. **Vertical Split (Top/Bottom)** — mail list on top, reading pane on bottom.
     Hide/disable **Horizontal Split (Left/Right)** below `1280px`; narrowing from `>= 1280px` while in Horizontal Split falls back cleanly to Vertical Split (or List-Only) and restores gracefully on widening back to `>= 1280px`.
   - **Container width `>= 1280px`**: enable all **three** modes (**List-Only**, **Horizontal Split**, **Vertical Split**) plus collapsible inline folder sidebar (slide-over drawer below wide breakpoint).
   - **Zero-overlap responsive tabular row densities** (shared CSS grid tracks across collapsed rows and expanded sticky headers):
     - `wide` (`>= 960px`): 8 columns (checkbox, star, status, attachment, sender, subject, date, size).
     - `medium` (`720–959px`): 7 columns (hides size).
     - `compact` (`< 720px`, e.g., 640px docked card): 5 columns (hides status/attachment/size columns, tucking unread dot and paperclip quietly into sender/date cells with compact `HH:MM` / `MM-DD` timestamps).
     - Subject ALWAYS receives primary flexible width (`flex: 1 1 0; min-width: 0; ellipsis`) with capped label chip width so zero text overlap or 1-character subject clipping can occur at any width.
   - *Rejected*: Separate 640px 1-pane drilldown view (`(122)=a`, superseded by `(5470)=b`); viewport-width (`@media`) layout switching.

2. **Quiet, identical-column inline expansion (`(5465)=a`, `(5471)=ok`)**:
   - Clicking a row in List-Only mode expands the thread inline underneath it inside the infinite-scroll list.
   - The expanded row's sticky header (`position: sticky; top: 0` with opaque tonal surface highlight, zero top border-radius inside `overflow: clip`) MUST preserve the **exact same column geometry, alignment, and calm density** as a collapsed row, distinguished solely by background tonal highlight — **ZERO action buttons in the sticky row header**.
   - Clicking the sticky row header collapses the expanded body cleanly back to the compact row; scrolling past the bottom continues seamlessly into subsequent list rows.
   - Place one cohesive, quiet inner action bar (`답장`, `전체답장`, `전달`, `세션 넘기기`, `✦ AI 답장 초안`, `접기`) inside the indented expanded container (zero duplicated header/footer bars, zero verbose tutorial filler text).
   - Support multi-open threads, a subtle collapse-all pill when 2+ threads are expanded, and a floating `↓ 본문 끝 · 다음 메일로` jump button when scrolled inside a long expanded body.
   - *Rejected*: Morphing the expanded row header into a loud toolbar with filled buttons; single-open modal/drawer replacement in List-Only mode.

3. **Stationary bottom Unified Multi-Draft Tab Strip (`(5466)=a`, `(5471)=ok`)**:
   - Pin the unified multi-draft tab strip permanently at a fixed height at the very bottom of the mail surface (`bottom: 0`) so its Y-position NEVER jumps when opening, switching, or closing drafts.
   - Expanding a draft opens the composer panel **directly above** the stationary bottom tab strip; clicking an inactive tab switches drafts in place; clicking the **currently active** tab (or the minimize chevron) collapses the composer back down for full spatial idempotency.
   - Unify ALL human drafts and AI-proposed drafts in one tab strip — distinguish AI-originated drafts solely by a subtle `✦` sparkle icon (retire the separate AI Proposal Tray for Mail).
   - Requested AI draft arrival (`focus_mode: "requested"`) opens and focuses its tab; background AI draft arrival (`focus_mode: "background"`) quietly adds a `✦` tab with an unread notice dot without stealing focus.
   - Clicking `×` on a tab closes the tab while keeping the draft saved in `임시보관함`; permanent deletion requires explicit `초안 삭제`. Support horizontal scrolling + overflow dropdown on narrow widths (~640px).
   - Hook active/dirty mail drafts into Child #3's `ExtDockHub.hasUnsavedDrafts()` unload/reload guard (never using `localStorage`/`sessionStorage`/`cookie` per `(5312)=a`).
   - *Rejected*: Tab strip jumping to the top of the expanded composer; separate AI Proposal Tray drawer/banner for Mail.

4. **In-place AI Co-Authoring privacy, diff preview, and human-only send (`(110)=a`, `(124)=a`, `(5467)=a`, `(5468)=a`)**:
   - Human-started drafts open with `🔒 비공개 작성` by default and expose a 1-click header toggle to `🔗 현재 세션과 공동 작성 중` (detachable anytime); AI-initiated / handoff drafts start linked and remain detachable.
   - Incoming `PendingAIDiff` on a human-edited draft renders an inline diff preview with an **amber recipient-change warning** whenever To/Cc/Bcc changed plus `모두 반영` / `되돌리기`; empty AI fills apply immediately with 1-click Undo.
   - Final `발송` action is strictly human-triggered from the composer footer.

5. **Sandboxed HTML viewer, blocked remote images, archive status, backfill progress, and Local Trim UI (`(123)=a`, `(5474)=ok`, `(5478)=a`, `(5479)=a`, `(5480)=a`)**:
   - Render server-sanitized `body_html_sanitized` inside a sandboxed iframe (`sandbox="allow-popups allow-popups-to-escape-sandbox"`, CSP `default-src 'none'; style-src 'unsafe-inline'; img-src blob: data:`) that auto-sizes cleanly; display a calm banner with per-message 1-click `"외부 이미지 보기"` opt-in when `blocked_images[]` is non-empty, plus streaming attachment download chips (and clickable external large-file links rendered as normal external links).
   - Display a subtle `"서버에서 삭제됨 · 로컬 사본"` badge on archived rows whose `server_state === 'deleted_on_server'`.
   - Surface a compact, non-intrusive resumable backfill progress strip (with pause/resume) when initial/historical folder backfill is active, and an explicit **Local Archive Trim** dialog (showing archive path, DB size, dry-run preview counts, date/folder/deleted-on-server/attachments-over-size-only selectors, and clear guidance that changing `dashboard.ext_mail_archive_db_path` applies on next daemon restart without auto-copying).
   - Capability-gate triage toolbar buttons (`읽음/안읽음`, `별표`, `이동`, `삭제`, `스팸`, `폴더 만들기`, `비우기`) cleanly from `/api/ext/chat/mail/folders` capability flags.

6. **Retire `proposal-tray.ts` for Mail ONLY — preserve for Chat (`(5477)=ok`)**:
   - Decouple `MailView` from `RoomPane`'s `ProposalTray` instantiation so Mail uses the Unified Multi-Draft Tab Strip exclusively, while keeping `proposal-tray.ts` 100% live and unmodified for `ChatView` (`ext-chat-proposal-tray.browser.cjs` must remain green).

## Constraints

- **Implementation Conventions** (read before editing matching paths):
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/live-ui-workflow.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/performance.md`
- **Frontend authoring & i18n parity**: strict TypeScript under `agents-plugin-tool/frontend/src/ext-chat/`, bounded residency & hidden-card producer suspension per `frontend-authoring.md`, complete i18n keys added across ALL `internal/wsi18n/tables/*.json` locales, and regenerated package assets via `scripts/generate-package-assets.py`.
- **Fast-verification-first discipline**: run fast quantitative gates first (`node frontend/build.mjs --install`, `npm run --prefix frontend verify`, `scripts/generate-package-assets.py`, `internal/frontendcontract`, targeted untagged `go test`), and use targeted `go test -tags browser -run ...` for Playwright verification rather than unfiltered broad browser packages.
- **Unified test wait criteria (`ai-docs/manuals/testing.md`, `frontend-authoring.md`)**: condition-based waits only — no fixed `page.waitForTimeout` sleeps or per-test timeout literals.
- **No machine-specific host/profile names** in tracked docs, code, or tests.

## Phases

### Phase 1: Mail Extension Frontend UX v3, Stationary Multi-Draft Tabs, AI Co-Authoring, Sandboxed HTML Viewer & Local Archive UI

1. Replace the thin `mail-view.ts` wrapper inside Child #3's extracted `ext-mail` controller with the full Mail UX v3 module set (`mail-view.ts`, `mail-draft-dock.ts`, `mail-html-frame.ts`, `mail-archive-trim.ts`, `ext-chat-drawer.css` / mail styles) decoupled from `RoomPane`'s `ProposalTray` instantiation (keeping `ProposalTray` untouched for `ChatView`).
2. Implement the unified container-width responsive layout (`<1280px` List-Only + Vertical Split only, `>=1280px` adds Horizontal Split, zero 1-pane drilldown, 3 tabular row densities with zero text overlap) and quiet identical-column inline sticky-header expansion with inner action bar, multi-open, collapse-all pill, and floating end-of-body jump button, integrated with Child #3's explicit visibility read-settlement predicate.
3. Implement the stationary bottom Unified Multi-Draft Tab Strip and composer panel above it (active-tab toggle idempotency, `✦` AI indicator, `requested` focus vs `background` quiet notice dot, `×` close-to-drafts vs permanent delete, `🔒 비공개 작성` / `🔗 현재 세션과 공동 작성 중` toggle, inline `PendingAIDiff` preview with amber recipient warning + apply/discard/undo, strictly human-owned send, SSE live sync, and `ExtDockHub.hasUnsavedDrafts()` registration).
4. Implement the sandboxed HTML body iframe with per-message remote-image opt-in, streaming attachment downloads, capability-gated triage/folder controls, infinite scroll + advanced search/filter bar, `"서버에서 삭제됨 · 로컬 사본"` archive badges, resumable backfill progress/pause strip, and explicit Local Archive Trim dialog.
5. Add complete i18n keys across all `internal/wsi18n/tables/*.json` locales, run `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, and `scripts/generate-package-assets.py`, and add targeted unit + Playwright browser tests against `lv4-chat-mail`.

**Verification**:
- Fast quantitative gates: `node frontend/build.mjs --install`, `npm run --prefix frontend verify` (including `ext-chat/core.test.ts` i18n parity & unit tests), `scripts/generate-package-assets.py`, `go test ./internal/frontendcontract/...`, and targeted untagged Go tests.
- Targeted Playwright browser tests (`go test -tags browser -run ...`) verifying against live `lv4-chat-mail`:
  - Container-width transitions at `640px`, `900px`, and `1280px+` (confirming zero 1-pane drilldown, Horizontal Split hidden `<1280px` with fallback/restore, and zero text overlap / subject clipping).
  - Quiet inline sticky-header expansion (identical column geometry, zero buttons in sticky header, inner action bar, sticky-header collapse, multi-open, jump button, effective read-visibility only when expanded/visible).
  - Stationary bottom multi-draft tab strip (exact Y-position invariance across expand/switch/active-tab collapse, `requested` vs `background` SSE arrival, `×` retains in `임시보관함` vs permanent delete, privacy toggle, inline diff + amber recipient warning + apply/undo, human-only send, `ExtDockHub.hasUnsavedDrafts()` unload guard).
  - Sandboxed HTML XSS/remote-image blocking with per-message opt-in load, `"서버에서 삭제됨 · 로컬 사본"` badge, backfill pause/resume, Local Archive Trim `dry_run` + execution, and Chat `ext-chat-proposal-tray.browser.cjs` non-regression.
- **Required visual comparison (`tickets_checklist`)**: capture rendered screenshots at `640px` docked card, `900px` drawer, and `1280px+` wide (covering inline expansion and open composer above the stationary bottom tab strip) and perform a side-by-side comparison against the approved interactive mockup `ai-docs/assets/mockups/261221/mail-extension/index.html`, recording parity notes and any deliberate deltas in `### Result`.
