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
sage-review-design-reviewed: f45177d9f7a514cb
sage-review-completeness-reviewed: ede0aa4fbc30d40a
completed: 2026-12-22
---

# Mail Extension Frontend UX v3 — Unified Responsive Layout, Quiet Inline Expansion, Stationary Multi-Draft Tabs, and AI Co-Authoring

## Background

At base `10261f4853e044c7747bc3a7613a3d5be68206c5`, the dockable Mail controller still used `MailRoom extends RoomPane` with reversed rows, display-only stars and a single selected message (`agents-plugin-tool/frontend/src/ext-chat/mail-view.ts:9-40`). The Owner approved the interactive HTML prototype v3 in `(5471)=ok`.

Replace that wrapper with Mail UX v3 in the existing multi-instance `ext-mail` controller. All three prerequisites are in `.done/` at this base. The remaining backend scope is limited to the two additive changes in Decision 9.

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

7. **(5491) [technical] Browser-only remote-image opt-in under unchanged CSP, amended by Owner `(6570)=ok` (2026-12-22 18:45 KST).** Chromium 156 blocks parent-origin `blob:` URLs in the opaque origin of the sandboxed `srcdoc` iframe. Never enable `allow-same-origin`.
   - Only after human opt-in for that message, fetch validated HTTP(S) URLs in the browser with `credentials: 'omit'` and `mode: 'cors'`. Never proxy through the daemon.
   - Allow only declared `image/png`, `image/jpeg`, `image/gif`, `image/webp` and `image/avif`. Require matching raster format, valid dimensions and successful decode. Reject SVG (`image/svg+xml`) and all other types. Bound concurrent loads, per-image and aggregate bytes and pixels, and decoded-image residency.
   - Transfer accepted images into `srcdoc` only as raster `data:` URIs under Decision 5's exact sandbox and CSP. On CORS, network, MIME, format, decode or size failure, retain the inert placeholder and show a localized failure state. Abort pending fetches and clear image references on hide or disposal.
   - Rejected: parent-origin blob URLs in the frame, direct remote sources, weaker isolation and server-side fetching.
8. **(5492) [technical] Guard only unacknowledged Mail work.** Durable saved unsent drafts alone do not count as unsaved work. Register outstanding save acknowledgements, attachment uploads and in-flight send attempts with the inherited hub guard; clear a dirty state only after the corresponding durable acknowledgement and revision. Restore durable drafts on reopen. Rejected: blocking every leave for a saved draft, which provides no additional data-loss protection.

9. **Minimal additive Go backend scope (Owner `(6569)=a`, 2026-12-22 18:45 KST).**
   - **Draft attachment upload.** Register `POST /api/ext/chat/mail/drafts/{draft_id}/attachments?plugin_id=...&workspace_id=...&expected_revision=...&filename=...` through `extMailArchiveRoute` (loopback-only, same-origin `TrustedWrite`). Validate the filename as a safe display name. Check draft scope and `expected_revision` before consuming the raw body. Bypass `extChatDecode` and its JSON body cap. Stream through the archive's `PutBlob` storage path in 128 KiB chunks without an arbitrary regular payload cap (`(5479)=a`). Commit blob references and the revision-checked draft append in one transaction. Return `{draft}` on success and HTTP 409 on revision conflict, leaving no orphan blob references.
   - **Thread summaries.** Extend `MailThreadSummary` over the matching messages in each thread. Set `is_starred` when `MAX(is_starred) > 0`, `server_state` to `deleted_on_server` iff all matching messages have that state (otherwise `live`), and `latest_ext_msg_id` to the ranked representative's `rep.ext_msg_id`.
   - **Compatibility tier T0 (transparent).** Old clients ignore the extra response fields and never call the new endpoint. Uploads write existing draft and blob records with unchanged `schema_version = 1`. Both versions can read the records and reopening requires no recovery. Preserve the existing `ws-ext/v1` tiers. Update Row 65 of `ai-docs/manuals/release-compatibility.md` in place with the source evidence below. Do not allocate a new row.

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
  - `ai-docs/manuals/release-compatibility.md`
- **Frontend authoring & i18n parity**: strict TypeScript under `agents-plugin-tool/frontend/src/ext-chat/`, bounded residency & hidden-card producer suspension per `frontend-authoring.md`, complete i18n keys added across ALL `agents-plugin-tool/internal/wsi18n/tables/*.json` locales, and regenerated package assets via `scripts/generate-package-assets.py`.
- **Fast-verification-first discipline**: run fast quantitative gates first (`node frontend/build.mjs --install`, `npm run --prefix frontend verify`, `scripts/generate-package-assets.py`, `internal/frontendcontract`, targeted untagged `go test`), and use targeted `go test -tags browser -run ...` for Playwright verification rather than unfiltered broad browser packages.
- **Unified test wait criteria (`ai-docs/manuals/testing.md`, `frontend-authoring.md`)**: condition-based waits only — no fixed `page.waitForTimeout` sleeps or per-test timeout literals.
- **No machine-specific host/profile names** in tracked docs, code, or tests.

## Source Grounding

Paths beginning with `frontend/`, `internal/` and `scripts/` are relative to `agents-plugin-tool/`. Base evidence uses `10261f4853`. Implementation references use `8ee9d684e4`.

- `261216-feat-ext-chat-mail-hub-multi-instance-docking` (.done) supplies the host lifecycle. See `frontend/src/ext-chat/hub.ts:76,131` for `ExtDockHub`, `controller.ts:96-102,162,416` for dirty aggregation, suspension and Mail construction, and `chat-view.ts:118` for Chat's retained `ProposalTray`.
- `261221-feat-ext-mail-local-archive-sqlite-and-path-config` (.done) supplies archive stats, trim, blob streaming and backfill (`internal/wsdashboard/ext_mail_archive_routes.go:27-67`), plus the restart-applied path setting. `internal/wsmailarchive/identity.go:44` defines 128 KiB chunks.
- `261221-feat-ext-mail-protocol-triage-html-coauthor-and-demo` (.done) supplies folders, threads, triage, sanitized HTML, revision-checked drafts, metadata-only SSE and the `lv4-chat-mail` demo. See `internal/wsdashboard/ext_mail_routes.go:21-25,172-188`, `ext_mail_draft_routes.go:36-52` and `internal/wschat/mail_protocol.go:42` (`PendingAIDiff`).
- **T0 evidence** (paths relative to `internal/`). Compare base `wsdashboard/ext_mail_draft_routes.go:36-43` and `wschat/mail_threads.go:43-58` with the new POST registration at `wsdashboard/ext_mail_draft_routes.go:43-45` and JSON projection at `wsmailarchive/threads.go:370-411`, `wschat/mail_threads.go:56-58,195`. The new client consumes these in `frontend/src/ext-chat/mail-draft-store.ts:498` and `mail-list-model.ts:13-14,346`.
- **Upload and reopen** (relative to `internal/`). `wsdashboard/ext_mail_draft_upload.go:28-57` passes the body through `wschat/mail_draft_upload.go:27-49` to `wsmailarchive/draft_upload.go:63-176`. It shares `stageBlobTx` with `PutBlob` (`wsmailarchive/blob.go:55-148`) so the blob and draft CAS cannot commit separately. Both versions use `wsmailarchive/schema.go:3-8` and `wsmailarchive/draft.go:278-304` to identify the v1 format and read a draft.
- The approved mockup's `app.js:354-384` defines the width thresholds. Its simulated HTML bodies cannot establish iframe safety. Check `frontend/src/ext-chat/mail-html-frame.ts:6-17,166-179,194-198,289-328` and the real frame assertions in `internal/wsdashboard/testdata/ext-mail-ux.browser.cjs:477-482`.
- Owner decisions (107)-(110), (123)-(126), (5465)-(5482), (6569) and (6570) remain binding.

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
| scope.span | multi-file | Phase 1 spans frontend/src/ext-chat/mail-*.ts, dashboard assets, i18n, Go services, tests and compatibility Row 65 |
| scope.surface | cross-module | MailView and controller consume HTTP/SSE across internal/wsdashboard, internal/wschat and internal/wsmailarchive |
| scope.new_public_symbol | yes | MailDraftStore, MailDraftDock, Service.UploadMailDraftAttachment and Store.UploadDraftAttachment |
| scope.new_type_contract | yes | Raw draft upload with expected_revision and three additional MailThreadSummary JSON fields (Decision 9) |
| scope.test_surface | existing | Extend ext-chat unit and browser suites with mail-*.test.ts, ext_mail_ux_browser_test.go, archive/service draft_upload and thread tests, ext_mail_routes_test.go and existing Chat regressions |
| complexity.reuse_points | confirmed | ExtDockHub, controller lifecycle, extMailArchiveRoute, PutBlob chunk storage, revision-checked drafts, Chat ProposalTray and approved mockup |
| complexity.side_effect_risk | high | Refactoring shared Mail/Chat composition can lose drafts or settle hidden reads |
| risk.correctness | high | Multi-draft persistence, async diffs, focus and read visibility interact |
| risk.fit | high | The landed docking, archive and protocol contracts must agree on visibility, workspace scope and draft revisions across remounts |
| risk.test | high | Geometry, iframe safety, SSE focus and retention require live browser verification |
| risk.security_or_contract | high | Private draft access, human-only send, HTML isolation and remote-image loading cross trust boundaries |

## Phases

### Phase 1: Mail Extension Frontend UX v3, Stationary Multi-Draft Tabs, AI Co-Authoring, Sandboxed HTML Viewer & Local Archive UI

1. Retire Mail's `MailRoom extends RoomPane` wrapper and inherited proposal tray. Keep Chat's `ProposalTray` intact. Integrate the following modules under `frontend/src/ext-chat/` with `api.ts`, `hub.ts`, `controller.ts`, `snapshot.ts` and the dashboard assets `ext-chat-drawer.css` and `dashboard-stream.js`.
   - Shell, folders and list: `mail-view.ts`, `mail-folders.ts`, `mail-list.ts`, `mail-list-model.ts`, `mail-list-dom.ts`, `mail-list-toolbar.ts`.
   - Reading and archive controls: `mail-reader.ts`, `mail-html-frame.ts`, `mail-archive-trim.ts`.
   - Drafts and session integration: `mail-draft-store.ts`, `mail-draft-dock.ts`, `mail-draft-text.ts`, `mail-draft-handoff.ts`.
2. Implement the unified container-width responsive layout (`<1280px` List-Only + Vertical Split only, `>=1280px` adds Horizontal Split, zero 1-pane drilldown, 3 tabular row densities with zero text overlap) and quiet identical-column inline sticky-header expansion with inner action bar, multi-open, collapse-all pill, and floating end-of-body jump button, integrated with Child #3's explicit visibility read-settlement predicate.
3. Implement the stationary bottom Unified Multi-Draft Tab Strip and composer panel above it (active-tab toggle idempotency, `✦` AI indicator, `requested` focus vs `background` quiet notice dot, `×` close-to-drafts vs permanent delete, `🔒 비공개 작성` / `🔗 현재 세션과 공동 작성 중` toggle, inline `PendingAIDiff` preview with amber recipient warning + apply/discard/undo, strictly human-owned send, SSE live sync, and `ExtDockHub.hasUnsavedDrafts()` registration for unacknowledged work only). Use backend revisions for save/diff/undo; surface conflicts without losing local edits or overwriting newer server state.
4. Implement the sandboxed HTML body iframe and Decision 7's opt-in raster `data:` transfer, streaming attachment downloads, capability-gated triage/folder controls, infinite scroll + advanced search/filter bar, `"서버에서 삭제됨 · 로컬 사본"` archive badges, resumable backfill progress/pause strip and explicit Local Archive Trim dialog.
5. Implement Decision 9's raw upload and thread projections across `internal/wsmailarchive/`, `internal/wschat/` and `internal/wsdashboard/`. Wire uploads to the draft store and the three summary fields to the list. Record T0 evidence in existing Row 65 of `ai-docs/manuals/release-compatibility.md`.
6. Add complete i18n keys across all eleven `internal/wsi18n/tables/*.json` locales, regenerate package assets and cover the changes with TypeScript, Go and targeted Playwright tests.

**Verification**

Run from `agents-plugin-tool/` using the configured execution environment and Python 3 interpreter. Start with the fast gates.

```sh
node frontend/build.mjs --install
npm run --prefix frontend verify
python3 scripts/generate-package-assets.py
go test ./internal/frontendcontract/... ./internal/wsmailarchive ./internal/wschat ./internal/wsi18n
go test -run '^TestExt(Mail|Chat)' ./internal/wsdashboard
go test -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' ./internal/wstestutil
go vet -tags browser ./internal/wsdashboard
go test -tags browser -run '^TestExt(MailUX|ChatDrawer|ChatDocking|ChatProposalTray)Browser$' ./internal/wsdashboard
```

- Check eleven-locale key and placeholder parity (`frontend/src/ext-chat/core.test.ts:242-250`) and Mail unit tests.
- Verify loopback, same-origin and POST gates, filename rejection, multi-chunk raw uploads beyond the JSON cap, returned draft revision and attachment, and rollback on cancellation or stream error. A stale revision must return HTTP 409 without consuming the body or leaving orphan references. Check filtered thread summaries with mixed stars, mixed and all-deleted messages and the ranked representative ID. Confirm the v1 schema and Row 65 evidence remain consistent.
- Targeted Playwright browser tests (`go test -tags browser -run ...`) verifying against live `lv4-chat-mail`:
  - Container-width transitions at `640px`, `900px`, and `1280px+` (confirming zero 1-pane drilldown, Horizontal Split hidden `<1280px` with fallback/restore, and zero text overlap / subject clipping).
  - Quiet inline sticky-header expansion (identical column geometry, zero buttons in sticky header, inner action bar, sticky-header collapse, multi-open, jump button, effective read-visibility only when expanded/visible).
  - Stationary bottom multi-draft tab strip (exact Y-position invariance across expand/switch/active-tab collapse, `requested` vs `background` SSE arrival, `×` retains in `임시보관함` vs permanent delete, privacy toggle, inline diff + amber recipient warning + apply/undo, human-only send, `ExtDockHub.hasUnsavedDrafts()` unload guard).
  - Sandboxed HTML XSS/remote-image blocking with per-message opt-in load, `"서버에서 삭제됨 · 로컬 사본"` badge, backfill pause/resume, Local Archive Trim `dry_run` + execution, and Chat `ext-chat-proposal-tray.browser.cjs` non-regression.
- **Required visual comparison (`tickets_checklist`)**: capture rendered screenshots at `640px` docked card, `900px` drawer, and `1280px+` wide (covering inline expansion and open composer above the stationary bottom tab strip) and perform a side-by-side comparison against the approved interactive mockup `ai-docs/assets/mockups/261221/mail-extension/index.html`, recording parity notes and any deliberate deltas in `### Result`.

- Verify zero remote image requests before opt-in. After opt-in, check credential omission, CORS enforcement and successful raster `data:` URI rendering in the opaque `srcdoc` frame with Decision 5's exact sandbox and CSP. Check network/CORS failures, SVG, missing or mismatched MIME, invalid raster data, byte/pixel limits and concurrency bounds. Failed images must remain inert with localized feedback. Hide or dispose during loading and after success to verify abort, reference cleanup and no late repopulation.
- Verify durable drafts alone do not guard leave while pending saves, uploads and sends do.
- Retain the close/reopen regressions in `frontend/src/ext-chat/mail-draft-store.test.ts:154-171`. Record in the Phase 1 Result that while an AI suggestion is pending, tab state stays local to the page and a closed tab can reappear after reload. Persisting that tab change would advance the revision and make the suggestion stale (`internal/wsmailarchive/draft_mutations.go:290-303,342-365`, `frontend/src/ext-chat/mail-draft-store.ts:336-348`).

### Result (75106ec1cc) - 2026-12-22

Decisions 1–9 landed. Mail now uses the dockable controller with its own responsive thread list, reader, archive controls and revision-checked draft tabs. List-only expansion preserves the sticky row. Vertical split works at every width and horizontal split starts at 1280 px. The fixed tab strip supports private drafts, opt-in co-authoring, inline recipient warnings, apply and undo with revision checks, and human-only send. Mail also supports capability-gated triage, advanced search, backfill and explicit archive trim. Chat retains its proposal tray. The leave guard tracks unacknowledged Mail work. The docking browser test reloads the page, verifies the saved body and subject and leaves again without a prompt (`ext-chat-docking.browser.cjs:521-537`).

While an AI suggestion is pending, opening or closing its tab changes only the current page. A closed tab can reappear after reload. Persisting the tab change would advance the draft revision and invalidate the suggestion. On adapters without `mail_triage`, the bounded read overlay updates viewed rows locally. Server-side unread filters and counts outside those rows can lag.

- Decision 9 keeps the v1 store and adds the T0 upload and thread fields documented in compatibility row 65. The repaired upload (`2ebded9c90`) checks scope and revision, spools 128 KiB chunks to a private file beside the database without holding the archive lock, then rechecks and commits atomically. This uses temporary disk space to keep unrelated reads and edits responsive. Tests cover a held stream, cancellation, conflicts, cleanup and a 5 MiB HTTP round trip above the JSON cap.
- Decision 7 keeps the opaque sandbox and CSP. The browser fetches opt-in images with CORS and omitted credentials, then passes decoded, validated raster content via `data:` because Chromium 156 blocks parent blob URLs here. The repair (`05d688793c`) reserves incoming bytes and pixels before decoding and charges repeated placements. The shared limits are 16 MiB of image data, 32 million pixels, four concurrent loads and 256 placements. Overflow stays blocked and can be retried.

**Verification**

All commands below passed from `agents-plugin-tool/`. The integrated run at `05d688793c` used `WS_EXT_CHAT_CAPTURES` set to a temporary directory.

```sh
node frontend/build.mjs --install
npm run --prefix frontend verify
python3 scripts/generate-package-assets.py
python3 scripts/generate-package-assets.py --check
go test ./internal/frontendcontract/... ./internal/wsi18n/... ./internal/wschat/... ./internal/wsmailarchive/...
go test -count=1 -run '^TestExt(Mail|Chat)' ./internal/wsdashboard
go test -count=1 -run '^Test(TestwaitRatchet|WindowsTestStaticGuards)$' ./internal/wstestutil
go vet -tags browser ./internal/wsdashboard
WS_TEST_WAIT_TIMEOUT=10m go test -v -count=1 -timeout=20m -tags browser -run '^Test(ExtChat(Drawer|Docking|ProposalTray)|ExtMailUX)Browser$' ./internal/wsdashboard
```

The final archive repair left the frontend unchanged. On Linux the affected checks passed again, including upload race coverage and the two browser scenarios that exercise sending and pending uploads.

```sh
node frontend/build.mjs --install > /dev/null
python3 scripts/generate-package-assets.py
python3 scripts/generate-package-assets.py --check
go test -count=1 ./internal/wsmailarchive ./internal/wschat/...
go test -count=1 -race -run 'Upload|Spool' ./internal/wsmailarchive
go test -count=1 -run '^TestExt(Mail|Chat)' ./internal/wsdashboard
go test -count=1 -run '^Test(TestwaitRatchet|WindowsTestStaticGuards)$' ./internal/wstestutil
go vet -tags browser ./internal/wsdashboard
WS_TEST_WAIT_TIMEOUT=10m go test -v -count=1 -timeout=20m -tags browser -run '^TestExtMailUXBrowser$/^(guard|drafts)$' ./internal/wsdashboard
```

Native Windows verification passed with `go test -count=1 -v ./internal/wsmailarchive -run 'Upload|Spool|PrivateWindowsOwnerOnlyDACL'`.

- Frontend build with `--install`, npm verification (7,584 passed, three optional Chromium checks skipped), package asset generation and `--check` passed. Eleven locales passed key and placeholder checks.
- Go tests passed for frontendcontract, wsi18n, wschat, wsmailarchive, dashboard `^TestExt(Mail|Chat)`, TestTestwaitRatchet and TestWindowsTestStaticGuards. Archive upload tests passed with `-race`. Browser-tagged dashboard vet passed.
- Targeted browser runs passed for Mail UX (layout, list, drafts, suggestions, guard, HTML, archive and captures), Chat Drawer, Docking and Proposal Tray. Zero warnings. Unfiltered dashboard and whiteboard browser suites were omitted per the targeted frontend policy.
- Separate standalone Node diagnostics for `stream-gone.test.cjs` and `visibility-stream.test.cjs` had seven passes and six failures both with the candidate stream source and after reversing its only patch to the base version. Those diagnostics are outside npm verification.
- Full independent review covered `10261f4853..75106ec1cc` and rechecked the repairs through `05d688793c` for correctness, fit, tests and performance. Independent follow-up review cleared the Windows privacy repair and cancellation test. All four final receipts cover `10261f4853e044c7747bc3a7613a3d5be68206c5..a60694c6bbe41a0397cf729dcd119008a85cf162` with no outstanding findings.

The follow-up repair (`cb3703b84d`, fixture correction `a60694c6bb`) creates each Windows spool with the archive’s protected owner-only DACL. All 11 native upload, spool and privacy tests passed, including inspection of the open handle’s file under a directory with inheritable read access. A context-oblivious reader now verifies cancellation stops copying before the next chunk.

**Visual comparison**

Compared the following capture sheets side by side with `ai-docs/assets/mockups/261221/mail-extension/index.html` in both theme settings. The mockup remains dark under a light preference, so the light comparison covers layout. I checked the card, selection tint and amber warning in the light captures against the dashboard’s `--wb-card`, `--wb-primary` and `--wb-warn` tokens in `ext-chat-drawer.css`. The product retains the hub controls. Test messages, locale, available height and tab count differ from the reference.

| Capture | Result |
| --- | --- |
| `640-docked-expanded.png` | Match. Compact controls wrap above the aligned row and actions stay inside the expanded thread. |
| `640-docked-composer.png` | Match. The composer sits above the fixed tabs with a narrow overflow menu. |
| `900-drawer-expanded.png` | Match. The tinted row preserves the list columns above the inset reader. |
| `900-drawer-composer.png` | Match. The recipient warning and inline changes stay above the action row and tab strip. |
| `1280-wide-expanded.png` | Match. The visible folder sidebar and wide list leave room for the size column and inline body. |
| `1280-wide-composer.png` | Match. The composer spans the Mail surface over the dimmed list and folders while tabs retain their position. |
