---
title: 메일 확장 프런트엔드 UX v3 — 단일 반응형 레이아웃, 차분한 인라인 펼침, 하단 고정 통합 초안 탭 및 AI 공동 저작
blocked-by:
  - 261221-feat-ext-mail-local-archive-sqlite-and-path-config
  - 261221-feat-ext-mail-protocol-triage-html-coauthor-and-demo
  - 261216-feat-ext-chat-mail-hub-multi-instance-docking
related:
  261221-feat-ext-mail-local-archive-sqlite-and-path-config: archive retention indicators, resumable backfill progress/pause, and explicit local trim UI
  261216-epic-global-panel-drawer-docking: parent global docking epic synchronized with unified mail responsive layout
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: ede0aa4fbc30d40a
sage-review-completeness-reviewed: ede0aa4fbc30d40a
---

# Mail Extension Frontend UX v3 — Unified Responsive Layout, Quiet Inline Expansion, Stationary Multi-Draft Tabs, and AI Co-Authoring

## Background

The current `agents-plugin-tool/frontend/src/ext-chat/mail-view.ts` is an 88-line wrapper whose private `MailRoom` extends chat's `RoomPane` (agents-plugin-tool/frontend/src/ext-chat/mail-view.ts#L9-L40, #L41-L88) with reversed rows, display-only stars, no folder total counts, no search/filter/bulk actions, no HTML body viewer, no draft tabs, and no AI co-authoring UX. Following multi-round visual iteration, the Owner approved the interactive HTML prototype v3 at `ai-docs/assets/mockups/261221/mail-extension/index.html` (with sibling `styles.css`, `app.js`, `mock-api.js`) in `(5471)=ok`.

This ticket delivers the full production Mail Extension frontend UX v3 inside the multi-instance `ext-mail` controller to be extracted by `261216-feat-ext-chat-mail-hub-multi-instance-docking` (Child #3) (pending 261216-feat-ext-chat-mail-hub-multi-instance-docking), wired end-to-end to the dedicated single-file Mail Archive (`261221-feat-ext-mail-local-archive-sqlite-and-path-config`) and Mail Protocol / Co-Authoring / `lv4-chat-mail` demo backend (`261221-feat-ext-mail-protocol-triage-html-coauthor-and-demo`) (pending 261221-feat-ext-mail-protocol-triage-html-coauthor-and-demo). Archive storage and controls are also required (pending 261221-feat-ext-mail-local-archive-sqlite-and-path-config).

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

7. **(5491) [technical] Browser-only remote-image opt-in under unchanged CSP.** After a per-message human opt-in, fetch validated http(s) image URLs in the browser with credentials omitted and CORS enforced, create blob URLs for successful responses, and pass only those blob URLs to the sandboxed viewer. Keep img-src blob: data: and all other sandbox/CSP restrictions unchanged; CORS/network failures retain the inert placeholder and a localized failure state. Bound concurrent loads and decoded-image residency; abort pending fetches and revoke blobs when the message/controller is disposed or hidden. Never proxy through the daemon. Rejected: direct remote iframe image sources/CSP relaxation or a server fetch proxy.
8. **(5492) [technical] Guard only unacknowledged Mail work.** Durable saved unsent drafts alone do not count as unsaved work. Register outstanding save acknowledgements, attachment uploads and in-flight send attempts with the inherited hub guard; clear a dirty state only after the corresponding durable acknowledgement and revision. Restore durable drafts on reopen. Rejected: blocking every leave for a saved draft, which provides no additional data-loss protection.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- **Implementation Conventions** (read before editing matching paths):
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/live-ui-workflow.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/performance.md`
- **Frontend authoring & i18n parity**: strict TypeScript under `agents-plugin-tool/frontend/src/ext-chat/`, bounded residency & hidden-card producer suspension per `frontend-authoring.md`, complete i18n keys added across ALL `agents-plugin-tool/internal/wsi18n/tables/*.json` locales, and regenerated package assets via `scripts/generate-package-assets.py`.
- **Fast-verification-first discipline**: run fast quantitative gates first (`node frontend/build.mjs --install`, `npm run --prefix frontend verify`, `scripts/generate-package-assets.py`, `internal/frontendcontract`, targeted untagged `go test`), and use targeted `go test -tags browser -run ...` for Playwright verification rather than unfiltered broad browser packages.
- **Unified test wait criteria (`ai-docs/manuals/testing.md`, `frontend-authoring.md`)**: condition-based waits only — no fixed `page.waitForTimeout` sleeps or per-test timeout literals.
- **No machine-specific host/profile names** in tracked docs, code, or tests.

## Source Grounding

- Current baseline: agents-plugin-tool/frontend/src/ext-chat/mail-view.ts#L9-L40 reverses rows and uses display-only stars; #L35-L38 still gates read settlement with closest('[open]'). The controller visibility and ExtDockHub.hasUnsavedDrafts() contract are pending 261216-feat-ext-chat-mail-hub-multi-instance-docking (ready); its Decisions and Phase 1 define the integration, not a landed symbol in this tree. Bounded search of agents-plugin-tool/frontend/src/ext-chat for class ExtDockHub or hasUnsavedDrafts returned no matches.
- Mail folders, sanitized HTML, PendingAIDiff, draft HTTP/SSE lifecycle and expanded demo behavior are pending 261221-feat-ext-mail-protocol-triage-html-coauthor-and-demo (todo; Literal Wire, HTTP & MCP Contract Sketches). Archive stats/trim/backfill/blob streaming and restart-applied path setting are pending 261221-feat-ext-mail-local-archive-sqlite-and-path-config (todo; Federated Search, Trim, Blob Stream & Backfill API Contracts). Bounded search of agents-plugin-tool/internal/wsdashboard/ext_chat*.go for /mail/folders, body_html_sanitized or PendingAIDiff returned no matches.
- The four mockup files exist. app.js#L354-L384 implements the 720/960px row-density and 1280px horizontal-split thresholds. Its HTML bodies are simulated divs (app.js#L720, #L1292), not evidence of production iframe/CSP safety. mail-draft-dock.ts, mail-html-frame.ts and mail-archive-trim.ts are proposed new modules; the current frontend/src/ext-chat directory has none of them.
- Existing reuse and verification: agents-plugin-tool/frontend/src/ext-chat/chat-view.ts#L78 constructs ProposalTray; frontend/src/ext-chat/core.test.ts#L174-L182 checks eleven locales; frontend/package.json#L6-L13 defines verify; internal/wsdashboard/ext_chat_proposal_tray_browser_test.go#L117 defines TestExtChatProposalTrayBrowser and #L219 invokes testdata/ext-chat-proposal-tray.browser.cjs. Short frontend/, internal/ and scripts/ evidence paths in this paragraph are relative to agents-plugin-tool/.
- Confirmed owner decisions (107)-(110), (123)-(126), and (5465)-(5482) remain binding. The archive dependency owns 128 KiB chunked SHA-256 deduplicated BLOBs with no arbitrary cap on regular payload attachments. Preserve T0/T1 compatibility and Chat's proposal tray; this fact pass does not revise those decisions.

## Prior Decisions

- eef6239e (2026-12-21, commit): "Anchored the unified multi-draft tab strip permanently at the bottom" — bearing: supports
- 393317b0 (2026-12-21, commit): "Owner refined (5465) so list-only view expands emails in-tree with a sticky header that collapses on re-click" — bearing: supports
- 261221-feat-ext-mail-local-archive-sqlite-and-path-config (2026-12-21, Decisions): "128 KiB chunked SHA-256 deduplicated attachment BLOBs inside SQLite, no arbitrary cap on regular payload attachments" — bearing: constrains
- 261221-feat-ext-mail-protocol-triage-html-coauthor-and-demo (2026-12-21, Decisions): "Accept optional body_html inside mail_meta (keeping ext_records schema unchanged -> T0/T1)" — bearing: constrains
- 261216-feat-ext-chat-mail-hub-multi-instance-docking (2026-12-16, Decisions): "Bidirectional Dock/Float with single-owner focus-existing" — bearing: constrains
- a3706ff6 (2026-12-03, commit): "Decode only escaped message text/plain_fallback/snippets." — bearing: constrains
- 04ccbd1a (2026-12-02, commit): "Committed actions reveal on hover or keyboard focus; delivery errors and Retry remain visible." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names mail-view.ts, three new mail modules, CSS and i18n tables |
| scope.surface | cross-module | MailView, controller visibility, ExtDockHub dirty guard and backend HTTP/SSE integration |
| scope.new_public_symbol | unknown | New modules are planned but exports and controller-facing signatures are unspecified |
| scope.new_type_contract | unknown | PendingAIDiff is a pending backend contract; frontend module interfaces are unspecified |
| scope.test_surface | existing | frontend/src/ext-chat/core.test.ts and internal/wsdashboard/ext_chat_proposal_tray_browser_test.go; new Mail test filenames unspecified |
| complexity.reuse_points | confirmed | Existing MailView, RoomPane, ProposalTray, verify script and prototype layout |
| complexity.side_effect_risk | high | Refactoring shared Mail/Chat composition can lose drafts or settle hidden reads |
| risk.correctness | high | Multi-draft persistence, async diffs, focus and read visibility interact |
| risk.fit | high | Three unlanded dependencies supply controller, archive and protocol contracts |
| risk.test | high | Geometry, iframe safety, SSE focus and retention require live browser verification |
| risk.security_or_contract | high | Private draft access, human-only send, HTML isolation and remote-image loading cross trust boundaries |

## Phases

### Phase 1: Mail Extension Frontend UX v3, Stationary Multi-Draft Tabs, AI Co-Authoring, Sandboxed HTML Viewer & Local Archive UI

1. Replace the thin `mail-view.ts` wrapper inside Child #3's extracted `ext-mail` controller with the full Mail UX v3 module set (`mail-view.ts`, `mail-draft-dock.ts`, `mail-html-frame.ts`, `mail-archive-trim.ts`, `ext-chat-drawer.css` / mail styles) decoupled from `RoomPane`'s `ProposalTray` instantiation (keeping `ProposalTray` untouched for `ChatView`).
2. Implement the unified container-width responsive layout (`<1280px` List-Only + Vertical Split only, `>=1280px` adds Horizontal Split, zero 1-pane drilldown, 3 tabular row densities with zero text overlap) and quiet identical-column inline sticky-header expansion with inner action bar, multi-open, collapse-all pill, and floating end-of-body jump button, integrated with Child #3's explicit visibility read-settlement predicate.
3. Implement the stationary bottom Unified Multi-Draft Tab Strip and composer panel above it (active-tab toggle idempotency, `✦` AI indicator, `requested` focus vs `background` quiet notice dot, `×` close-to-drafts vs permanent delete, `🔒 비공개 작성` / `🔗 현재 세션과 공동 작성 중` toggle, inline `PendingAIDiff` preview with amber recipient warning + apply/discard/undo, strictly human-owned send, SSE live sync, and `ExtDockHub.hasUnsavedDrafts()` registration for unacknowledged work only). Use backend revisions for save/diff/undo; surface conflicts without losing local edits or overwriting newer server state.
4. Implement the sandboxed HTML body iframe with per-message remote-image opt-in, streaming attachment downloads, capability-gated triage/folder controls, infinite scroll + advanced search/filter bar, `"서버에서 삭제됨 · 로컬 사본"` archive badges, resumable backfill progress/pause strip, and explicit Local Archive Trim dialog.
5. Add complete i18n keys across all `agents-plugin-tool/internal/wsi18n/tables/*.json` locales, run `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, and `scripts/generate-package-assets.py`, and add targeted unit + Playwright browser tests against `lv4-chat-mail`.

**Verification**:

All verification commands below run from `agents-plugin-tool/`; use the host-configured Python 3 interpreter for `scripts/generate-package-assets.py` (for example, `python3 scripts/generate-package-assets.py`). Select the configured execution/lock profile through `ws/config.get` and `ws/exec.locked`; omit profile when none is configured. No machine/profile name is prescribed. The existing Chat browser command is `go test -tags browser -run '^TestExtChatProposalTrayBrowser$' ./internal/wsdashboard`; new Mail test names must be recorded when implemented.

- Fast quantitative gates: `node frontend/build.mjs --install`, `npm run --prefix frontend verify` (including `ext-chat/core.test.ts` i18n parity & unit tests), `scripts/generate-package-assets.py`, `go test ./internal/frontendcontract/...`, and targeted untagged Go tests.
- Targeted Playwright browser tests (`go test -tags browser -run ...`) verifying against live `lv4-chat-mail`:
  - Container-width transitions at `640px`, `900px`, and `1280px+` (confirming zero 1-pane drilldown, Horizontal Split hidden `<1280px` with fallback/restore, and zero text overlap / subject clipping).
  - Quiet inline sticky-header expansion (identical column geometry, zero buttons in sticky header, inner action bar, sticky-header collapse, multi-open, jump button, effective read-visibility only when expanded/visible).
  - Stationary bottom multi-draft tab strip (exact Y-position invariance across expand/switch/active-tab collapse, `requested` vs `background` SSE arrival, `×` retains in `임시보관함` vs permanent delete, privacy toggle, inline diff + amber recipient warning + apply/undo, human-only send, `ExtDockHub.hasUnsavedDrafts()` unload guard).
  - Sandboxed HTML XSS/remote-image blocking with per-message opt-in load, `"서버에서 삭제됨 · 로컬 사본"` badge, backfill pause/resume, Local Archive Trim `dry_run` + execution, and Chat `ext-chat-proposal-tray.browser.cjs` non-regression.
- **Required visual comparison (`tickets_checklist`)**: capture rendered screenshots at `640px` docked card, `900px` drawer, and `1280px+` wide (covering inline expansion and open composer above the stationary bottom tab strip) and perform a side-by-side comparison against the approved interactive mockup `ai-docs/assets/mockups/261221/mail-extension/index.html`, recording parity notes and any deliberate deltas in `### Result`.

- Contract regression verification: verify remote images make zero requests before opt-in, CORS failure stays inert, successful blobs load without CSP relaxation, resources are released on hide/dispose, and durable drafts do not guard leave while pending saves/uploads/sends do.
