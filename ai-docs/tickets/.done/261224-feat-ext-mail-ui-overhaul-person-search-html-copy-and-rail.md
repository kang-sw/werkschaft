---
title: 메일 UI 오버홀 마무리 — 인물 클릭 검색·HTML 클립보드 복사·접힌 좌측 메일함 레일·다국어·컨트롤러 분할
related:
  261221-feat-ext-mail-frontend-ux-v3-unified-draft-tabs: extends Mail UX v3 reader, toolbar, and list views
  261221-feat-ext-mail-local-archive-sqlite-and-path-config: extends local archive thread query filters (to/cc/participant)
  261223-feat-ext-mail-remote-image-proxy-cid-and-external-link: reuses sanitized HTML payload without raw HTML exposure
  261224-feat-ext-chat-ui-polish-and-mail-docked-header: preceding Chat/Mail docked header polish
  261224-refactor-split-frontend-ext-chat-docking-wave2: deferred frontend/src/ext-chat/controller.ts split to this ticket
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: d0e0c04ccfd1e4e0
sage-review-completeness-reviewed: d0e0c04ccfd1e4e0
completed: 2026-12-24
---

# Mail UI Overhaul Wrap-Up — Person Click-to-Search, HTML Clipboard Dump, Collapsed Left Mail Rail, i18n, and Controller Split

## Background

Live dogfooding of Werkschaft Mail UX v3 (`261221-feat-ext-mail-frontend-ux-v3-unified-draft-tabs`) on real corporate mail surfaced several concrete UX and engineering gaps:

1. **Unread/read scanability, Search tab clarity, and narrow docked cards:** Unread rows blended into read rows; the top-level Search tab lacked clear mail domain scoping, structured result cards, and match excerpts; long names and org metadata risked clipping in narrow docked widths.
2. **Advanced Search popover & layout-independent sorting:** The Mail toolbar's Advanced Search popover had no panel-scoped width and collapsed to the width of its trigger button (wrapping Korean checkbox labels mid-word and stacking footer actions). Local archive sorting (`date`/`size`, `asc`/`desc`) already existed on `GET /api/ext/chat/mail/threads`, but the table header was hidden in `split-right` and inactive sort headers lacked clickable affordances.
3. **Person click-to-search:** Users want to click a person's name/address in mail headers to immediately search by sender (`from`), recipient (`to`), carbon copy (`cc`), or all related mail (`participant`), and inspect/edit `to`/`cc` filters in the Advanced Search popover. The SQLite mail archive already stores structured `to`/`cc`/`bcc` arrays inside `mail_meta_json`, but `GET /api/ext/chat/mail/threads` currently exposes only `sender`.
4. **HTML clipboard dump for AI handoff:** Users want to copy a message's (or thread's) sanitized HTML content directly to the clipboard so they can paste it into an AI agent chat box without granting the agent direct mailbox read access.
5. **Collapsed left navigation rail shortcuts:** In compact/collapsed-sidebar layouts, the outer left navigation rail (`nav.ec-rail`) holds only the 3 top tab icons (`Contacts`, `Mail`, `Search`), leaving ~80% of its vertical height empty while forcing users to open the folder drawer for routine mailbox/filter switches.
6. **Wrap-up hygiene:** Temporary bilingual fallback strings added during live-source iteration need proper migration into all 11 `internal/wsi18n/tables/*.json` locales; uncached remote-only `SearchHit`s in `GET /api/ext/chat/search` should project `hit.Message`; and `frontend/src/ext-chat/controller.ts` (~42 KiB) must be split below the maintainability size threshold per the Wave 2 overlap agreement (`261224-refactor-split-frontend-ext-chat-docking-wave2`).

## Decisions

- **(7043)=a:** Consolidate the Mail UI overhaul (unread/read row contrast, Search tab UI overhaul, Contacts & Org narrow-width hardening) into a formal wrap-up ticket after `261224-feat-ext-chat-ui-polish-and-mail-docked-header` merges, folding the `frontend/src/ext-chat/controller.ts` split into this ticket.
- **(7047)=a:** Polish the Mail Advanced Search popover (panel-measured width ~336px, right-aligned leftward opening, full-width 32px controls, 2-column single-line checkbox grid, horizontal Clear/Apply footer; fixes Move/More popover clipping too) and add a universal local-archive Sort toolbar button (`date`/`size` × `desc`/`asc`) visible across all layouts including `split-right`, synchronized with `.em-list-table-head` headers whose inactive sort columns display a `↕` clickable cue.
- **(7048)=a:** Scope Mail list sorting in this ticket strictly to the existing host local-archive SQL sort (`GET /api/ext/chat/mail/threads` `sort_by`/`sort_dir`).
  - Rejected: Adding an optional remote-adapter sort capability flag in this ticket (deferred to a separate protocol/adapter follow-up ticket when remote search/sort RPCs are implemented).
- **(7049)=a:** Bundle Round 1+2 Mail UI polish, Person Click-to-Search (sender/to/cc/participant + Advanced Search To/Cc), and Mail HTML Clipboard Dump into this single wrap-up ticket rather than splitting into multiple tickets.
- **(7240)=ok:** Standalone `feat` ticket `261224-feat-ext-mail-ui-overhaul-person-search-html-copy-and-rail` starting in `todo/`, promoted to `ready/`, and landing on `develop` with **T0 transparent** compatibility tier. All backend changes are strictly additive optional HTTP query params (`to`, `cc`, `participant` on `GET /api/ext/chat/mail/threads`) and additive response projection (`hit.Message` on uncached remote-only `SearchHit`s in `GET /api/ext/chat/search`), with zero SQLite schema changes or RPC wire breaks (`ai-docs/manuals/release-compatibility.md`).
- **(7241)=ok:** Add a Mail-only secondary scrollable icon slot (`min-height: 0; overflow-y: auto`) below a divider inside the outer `nav.ec-rail` (`rail.ts` + controller rail wiring + `ext-chat-drawer.css`) visible ONLY when the Mail tab is active AND the folder pane is hidden (non-wide drawer closed or wide sidebar collapsed). Include `Starred (★)` (`starred_only`) and `Unread` (`unread_only`) quick filter toggles plus role-ordered folders (`inbox`, `sent`, `drafts`, `archive`, `junk`, `trash`, then custom folders) with tooltips, active indicators, and compact unread badges. Hide/clear the slot when the folder pane is open/expanded or on non-Mail tabs.
  - Rejected: Adding a second nested icon strip inside `.em-mail-sidebar` (would steal horizontal width from compact 520–640px docked mail lists while leaving the outer 52px rail empty).
- **(7242)=ok:** Place person click-to-search on Mail reader message header chips (`From` / `To` / `Cc` in `mail-reader.ts`, opening a compact popover menu: `Search as sender`, `Search as recipient (To)`, `Search as CC`, `Search all related mail`, `Copy address`; preferring parsed email address over display name) + a quick mail-search action on the Contacts profile (`contacts-org-view.ts`) + `To` and `Cc` inputs and active filter pills (`to`, `cc`, `participant`) in the Advanced Search popover (`mail-list-toolbar.ts`). On the SQLite backend (`wsmailarchive/threads.go`), `to` and `cc` match via SQLite JSON1 `json_each(m.mail_meta_json, '$.to'|'$.cc')` case-insensitive substring (falling back to `recipients_text` only when `mail_meta_json` lacks a structured `to` array on legacy rows when filtering `to` or `participant`), and `participant` unions sender (`sender_name`/`sender_email`/`sender_ext_id`) + `to` + `cc` (excluding `bcc`).
  - Rejected: Making sender text in mail list rows directly clickable (conflicts with whole-row click-to-select/expand and causes misclicks).
- **(7243)=ok:** Add a `Copy HTML` button on each message header (alongside Reply / Reply All / Forward) and `Copy thread HTML` on multi-message (`>= 2`) thread bars. Copy as `text/plain` (HTML source string via `navigator.clipboard.writeText` with hidden-textarea `document.execCommand("copy")` Electron fallback and transient copied feedback), wrapping `body_html_sanitized` (or `<pre>` of `plain_fallback`/`text_md` when HTML is absent) with a concise semantic `<header>` (Subject, From, To, Cc, Sent At, Attachments list), and replacing inline `data:image/...;base64,...` blobs exceeding 2 KiB with an explicit placeholder (`data-omitted-inline-image`).
  - Rejected: Copying only `text/html` MIME (pastes stripped plain text into AI chat textareas) or retaining un-trimmed large inline base64 image blobs (blows up AI agent context windows).
- **(7244)=ok:** Project `hit.Message` for uncached remote-only `SearchHit`s in `internal/wsdashboard/ext_chat_directory.go`, migrate all temporary bilingual strings (Round 1 search view, Round 2 sort labels, plus all new person-search, To/Cc, HTML copy, and collapsed-rail strings) into all 11 `internal/wsi18n/tables/*.json` locales, and delete the temporary `ko`/`en` helper in `frontend/src/ext-chat/api.ts`.
  - Rejected: Retaining inline bilingual fallback strings in TypeScript.
- **(7245)=ok:** Split `frontend/src/ext-chat/controller.ts` (~42 KiB) along its clean module seams (`<= 30 KiB` per file) and keep every CSS fragment (`ext-chat-drawer*.css`) under 35 KiB (target `<= 30 KiB`).
  - Rejected: Deferring `controller.ts` split beyond this wrap-up ticket (would break the Wave 2 overlap agreement with `261224-refactor-split-frontend-ext-chat-docking-wave2`).
- **(7246)=ok:** Checkpoint and rebase the already-verified uncommitted Round 1+2 edits from `impl/develop/fe-mail-ui-overhaul` onto latest `origin/develop` before implementing the remaining additions.
  - Rejected: Re-implementing Round 1+2 from scratch on a blank branch.
- **(7247) [technical]:** Gate the legacy `recipients_text` fallback in `wsmailarchive/threads.go` with `COALESCE(json_type(m.mail_meta_json, '$.to'), '') <> 'array' AND COALESCE(json_type(m.mail_meta_json, '$.cc'), '') <> 'array' AND COALESCE(json_type(m.mail_meta_json, '$.bcc'), '') <> 'array'` (matching `thread_membership.go#L140`), and test `{}`, missing `$.to`, JSON `null`, and structured `cc`/`bcc`-only rows.
  - Rejected: Bare `json_type(m.mail_meta_json, '$.to') <> 'array'` (evaluates to `NULL`/falsy when `$.to` is absent, and would fall back to `recipients_text` on structured `cc`/`bcc`-only rows where ingest concatenated `bcc`).
- **(7248) [technical]:** In `internal/wsdashboard/ext_chat_directory.go`, extend the existing uncached `wschat.Message` (preserving hit identity, `PlainFallback: hit.Snippet`, and `DeliveryState: "committed"`) with allowlisted `hit.Message` fields while explicitly clearing `MailMeta.BodyHTML = ""` after decoding, and test that `mail_meta.body_html` in a remote hit is never returned in dashboard JSON.
  - Rejected: Copying `internal/mcp/ext_chat_read.go` (`extChatRemoteMessage`) verbatim (it decodes `mail_meta` without clearing `MailMeta.BodyHTML` and omits `PlainFallback`/`DeliveryState`).
- **(7249) [technical]:** Update `.ec-rail-mail-shortcuts` in place via a `MailView`-to-controller state-change callback (firing on sidebar open/collapsed, folder list, active folder, `starred_only`/`unread_only`, and unread-count changes) rather than rebuilding `nav.ec-rail` inside `showTab`.
  - Rejected: Relying on `showTab` / `navSignature` rebuilds (does not react to Mail state changes and would reset focus and scroll position on refreshes).
- **(7250)=a:** Use a hybrid scope for person click-to-search and Contacts quick mail-search: keep `GET /api/ext/chat/mail/threads` single-folder-scoped (`folder_ext_id` required, preserving T0 minimal backend scope, per-folder actions, and per-folder `FolderAgentOptIn`); make `mail-reader.ts` popover labels explicit that `from`/`to`/`cc`/`participant` filter the current folder, and include a `Search all folders` item jumping to the `Search` tab (`domain=mail`, query prefilled with email/name); route the `contacts-org-view.ts` quick mail-search action to the cross-folder `Search` tab (`domain=mail`, query prefilled with email/name).
  - Rejected: (b) Current-folder Mail tab for both (leaves Contacts quick mail-search trapped in one folder); (c) Cross-folder archive thread queries on `GET /api/ext/chat/mail/threads` (widens backend + frontend scope across multi-folder thread rows, per-folder triage actions, and per-folder `FolderAgentOptIn`).
- **(7251)=a:** When triggering a person click-to-search action in `mail-reader.ts`, reset all text and person filters (`sender`, `to`, `cc`, `participant`, `query`, `subject`) before applying the selected person criterion, while preserving boolean/state toggles (`unread_only`, `starred_only`, `has_attachment`, `ai_allowed_only`, `server_state`).
  - Rejected: (b) Resetting only the four person filters (can leave stale `query`/`subject` silently hiding matches); (c) Resetting every filter including boolean/state toggles (drops intentional triage toggles such as `unread_only` or `starred_only`).
- **(7252) [technical]:** Pass an explicit per-request `domain: 'mail'` override when `mail-reader.ts` (`Search all folders`) or `contacts-org-view.ts` routes to `SearchView` (restoring the drawer's default domain afterwards and opening hits from a `domain=mail` search in the Mail tab even if `mail_meta` is absent), rather than relying on `SearchView`'s fixed drawer-kind domain — an `ext-chat` drawer with `caps.has('mail')` would otherwise search chat instead of mail.
  - Rejected: Relying on `SearchView`'s readonly drawer-kind domain (`ext-mail` vs `ext-chat`) from `a92a743a`.
- **(7253) [technical]:** Show transient copied feedback for `Copy HTML` / `Copy thread HTML` only when `navigator.clipboard.writeText` succeeds or `document.execCommand('copy')` returns `true`, and surface a visible error feedback state when both fail — prevents users from pasting stale clipboard content into an AI chat.
  - Rejected: Showing unconditional copied feedback without checking clipboard write/fallback success.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- **Compatibility (T0):** Zero SQLite schema changes (`wsmailarchive.SchemaVersion` stays `1`); all new HTTP query params (`to`, `cc`, `participant`) and `SearchHit.Message` projections are strictly additive and ignored safely by older binaries.
- **No raw HTML exposure:** Clipboard HTML dump must read only `body_html_sanitized` (or plain-text fallback), never re-exposing unsanitized adapter raw HTML.
- **Conventions & Budgets:**
  - Follow `ai-docs/manuals/dashboard-style.md` (tonal surfaces, no borders/elevation clutter, dark/light tokens) and keep each `ext-chat-drawer*.css` fragment `< 35 KiB` (target `<= 30 KiB` per `(7245)=ok`).
  - Follow `ai-docs/manuals/frontend-authoring.md` (strict TypeScript, zero `innerHTML` on user/mail strings outside the sandboxed `MailHTMLFrame` template, bounded DOM/residency, `TestFrontendSourceContract` DOM-scheduling gate, and `TestJSTestwaitRatchet`).
  - Follow `ai-docs/manuals/testing.md` (unified wait criteria: no fixed sleeps or per-test timeout literals).
  - Follow `ai-docs/manuals/release-compatibility.md` (T0 compatibility verification) and `ai-docs/manuals/performance.md` (no redundant hot-path file I/O; keep archive SQLite queries indexed/bounded).
- **Frontend bundles, package assets & i18n:** Rebuild frontend bundles with `node agents-plugin-tool/frontend/build.mjs` (writes `agents-plugin-tool/internal/wsdashboard/assets/generated/*.mjs` embedded via `wsdashboard/generated_assets.go`), run `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` to verify package asset hygiene, and keep all new UI strings present across all 11 locale files under `agents-plugin-tool/internal/wsi18n/tables/*.json` (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`, embedded via Go `//go:embed`).
- **Browser selector compatibility:** Keep existing selectors asserted by `agents-plugin-tool/internal/wsdashboard/testdata/ext-mail-ux.browser.cjs` and `ext-chat-drawer.browser.cjs` intact (`.em-act-*`, `.em-act-more`, `.em-view-seg [data-layout]`, `.em-tb-refresh`, `.em-tb-collapse-all-pill`, `.em-search-input`, `.em-list-table-head`, `.em-sidebar-toggle`), as well as existing toolbar/sort selectors in source/CSS (`.em-adv-menu`, `.em-pop-form`, `.em-sort-btn`).
- **Verification scope:** Follow fast-verification-first frontend policy (build bundles, full frontend verify, asset generation check, frontendcontract + targeted Go packages `internal/wsmailarchive`, `internal/wschat`, `internal/wsdashboard`, `internal/wsi18n`, targeted browser tests for affected mail/chat specs, and dark/light headless visual check across 520/640/900/1300px; omit unfiltered `go test -tags browser ./internal/wsdashboard` and record omitted broad suites).

## Contracts & UI Sketches

### HTTP `GET /api/ext/chat/mail/threads` Additive Query Parameters

```text
GET /api/ext/chat/mail/threads (and matching filter on GET /api/ext/chat/mail/threads/{id} via shared extMailThreadQuery; single-folder `folder_ext_id` remains required per (7250)=a)
  existing: plugin_id, workspace_id, folder_ext_id, query, sender, subject,
            server_state, sort_by, sort_dir, limit, cursor,
            unread_only, has_attachment, starred_only, ai_allowed_only
  added:
    to=<string>           # case-insensitive substring against mail_meta_json $.to[] (legacy fallback: recipients_text only when none of $.to/$.cc/$.bcc is an array, using COALESCE(json_type(...), '') <> 'array')
    cc=<string>           # case-insensitive substring against mail_meta_json $.cc[]
    participant=<string>  # case-insensitive substring against sender (name/email/ext_id) OR $.to[] OR $.cc[] (legacy fallback to recipients_text only when none of $.to/$.cc/$.bcc is an array; excludes bcc on structured rows)
```

Note: `wschat/mail_archive.go` joins `to`, `cc`, and `bcc` into `recipients_text` on ingest, so the `recipients_text` fallback is strictly gated on `COALESCE(json_type(m.mail_meta_json, '$.to'), '') <> 'array' AND COALESCE(json_type(m.mail_meta_json, '$.cc'), '') <> 'array' AND COALESCE(json_type(m.mail_meta_json, '$.bcc'), '') <> 'array'` (matching `thread_membership.go#L140`, avoiding SQLite `NULL` falsy evaluation and preventing structured `cc`/`bcc`-only rows from matching `bcc` via `recipients_text`).

### Person Click-to-Search & Contacts Quick Mail-Search Contract (`(7250)=a`, `(7251)=a`)

- **Mail reader person chip popover (`mail-reader.ts`):**
  - Current-folder actions (labels explicitly indicate current-folder scope): `Search as sender (this folder)`, `Search as recipient (To, this folder)`, `Search as CC (this folder)`, `Search all related (this folder)` — each clears `sender`, `to`, `cc`, `participant`, `query`, and `subject`, sets the selected filter to the extracted email address (falling back to display name), and preserves `unread_only`, `starred_only`, `has_attachment`, `ai_allowed_only`, and `server_state`.
  - Cross-folder action: `Search all folders` — switches to the `Search` tab with a per-request `domain=mail` override (restoring the drawer's default domain afterwards and routing `domain=mail` hits to the Mail tab even when `mail_meta` is absent per `(7252)`) and prefills/runs the query with the person's email/name (via controller callback into `SearchView`).
  - Utility action: `Copy address`.
- **Contacts profile quick mail-search (`contacts-org-view.ts`):**
  - Shown when `caps.has('mail')` is true; switches to the cross-folder `Search` tab with a per-request `domain=mail` override (per `(7252)`) and prefills/runs the query with the person's email (falling back to display name).

### HTML Clipboard Dump Payload Sketch (`text/plain`)

```html
<article data-mail-export="werkschaft">
  <header>
    <h1>Subject</h1>
    <dl>
      <dt>From</dt><dd>Name &lt;email&gt;</dd>
      <dt>To</dt><dd>...</dd>
      <dt>Cc</dt><dd>...</dd>
      <dt>Date</dt><dd>ISO-8601</dd>
      <dt>Attachments</dt><dd>file1.pdf (42 KB), ...</dd>
    </dl>
  </header>
  <section class="mail-body">
    <!-- body_html_sanitized with >2KiB data:image/...;base64,... replaced by compact placeholder -->
  </section>
</article>
```

Multi-message thread export wraps per-message `<article>` elements in a `<section data-mail-thread-export="werkschaft">` container in chronological display order.

### Collapsed Left Rail Mail Slot Layout Sketch

```text
nav.ec-rail (52px wide, flex-column)
├── [pinned top tabs: Contacts | Mail | Search]
├── div.ec-rail-divider          (shown ONLY when tab === 'mail' && sidebar hidden)
└── div.ec-rail-mail-shortcuts   (flex: 1 1 auto; min-height: 0; overflow-y: auto)
    ├── button [★ Starred filter toggle]
    ├── button [● Unread filter toggle]
    ├── div.ec-rail-subdivider
    └── button* [role-ordered folders: inbox, sent, drafts, archive, junk, trash, custom...]
                (48px icon button + title/aria-label tooltip + compact unread badge)
```

## Prior Decisions

- 261224-feat-ext-chat-ui-polish-and-mail-docked-header (2026-12-24, commit): "openRoom leaves the flush to start() when it switches workspace, and showOpened keeps opening while a load runs without views." — bearing: constrains
- 3d66da46 (2026-12-23, commit): "Kept CID (automatic while active) and remote (explicit opt-in) ownership, abort runs, visibility, and banner state separate while sharing document caps" — bearing: constrains
- c17ccbab (2026-12-22, commit): "Constraint: Mail must not depend on RoomPane... Layout follows a ResizeObserver on the view's own host, never the window." — bearing: constrains
- 4556027f (2026-12-22, commit): "Unchanged diff lines no longer carry the class ctx, which a page-wide style also uses." — bearing: constrains
- a0fdc610 (2026-12-21, commit): "archive-only scope (no Service/routes, no DDL/schema bump, no wschat import)... SQL GROUP BY aggregation... no body columns" — bearing: constrains
- 261221-feat-ext-mail-local-archive-sqlite-and-path-config (2026-12-21, Decisions): "Dedicated single-file Mail Archive SQLite DB separate from ext-cache.sqlite ((5473)=a, (5481)=ok): Store archived mail envelopes, bodies/HTML, dedicated FTS5 search index" — bearing: supports
- 261127-feat-ws-pluggable-chat-mail-client (2026-12-02, commit): "Reuse wschat.Service/Store and the held CacheStore rather than creating another SQLite handle or transport." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Go backend (`internal/wsmailarchive/threads.go`, `internal/wschat/mail_threads.go`, `internal/wsdashboard/ext_mail_routes.go`, `internal/wsdashboard/ext_chat_directory.go`), 11 `internal/wsi18n/tables/*.json` locales, `frontend/src/ext-chat/*.ts` (incl. `controller.ts` split and new export helper), `internal/wsdashboard/assets/ext-chat-drawer*.css`, and Go/TS/browser tests |
| scope.surface | cross-module | Crosses `wsmailarchive` -> `wschat` -> `wsdashboard` HTTP endpoints (`GET /api/ext/chat/mail/threads`, `GET /api/ext/chat/search`), `wsi18n` locale tables, and TypeScript `frontend/src/ext-chat/` UI and CSS bundles |
| scope.new_public_symbol | yes | Exported fields `To`, `Cc`, `Participant` on `wsmailarchive.ThreadQuery` (`threads.go#L93-L110`) and `wschat.MailThreadQuery` (`mail_threads.go#L23-L39`), plus exported HTML export helper and split controller module exports in `frontend/src/ext-chat/` |
| scope.new_type_contract | yes | Additive HTTP query params (`to`, `cc`, `participant`) on `GET /api/ext/chat/mail/threads`, additive `SearchHit.Message` projection on `GET /api/ext/chat/search`, `MailFilters` TS contract (`mail-list-model.ts#L21`), and HTML clipboard export payload format |
| scope.test_surface | new-files | Existing Go/TS/browser tests (`threads_test.go`, `mail_threads_test.go`, `ext_mail_routes_test.go`, `ext_chat_api_test.go`, `mail-view.test.ts`, `mail-list-model.test.ts`, `core.test.ts`, `hub.test.ts`, `ext-mail-ux.browser.cjs`, `ext-chat-drawer.browser.cjs`) plus new unit tests (`search-view.test.ts` carried from `a92a743a` and new HTML export / split-controller tests) |
| complexity.reuse_points | confirmed | Reuses `threadCandidateWhere` and JSON1 `json_each` (`wsmailarchive/threads.go#L208-L246`, `thread_membership.go#L139-L140`), `extMailThreadQuery` (`ext_mail_routes.go#L118-L170`), allowlisted `hit.Message` projection (`mcp/ext_chat_read.go#L360-L383` adapted to strip `MailMeta.BodyHTML` and retain `PlainFallback`/`DeliveryState`), `MailToolbar`/`Menu` (`mail-list-toolbar.ts#L27-L77`), and Round 1+2 checkpoint `a92a743a` |
| complexity.side_effect_risk | moderate | Rebasing `a92a743a` onto `origin/develop` past Wave 2 #33, splitting `controller.ts` (42,208 B) across live rail/visibility/draft seams, and clipboard/DOM popover wiring across docked and floating modes; no SQLite schema or RPC wire break |
| risk.correctness | moderate | SQLite JSON1 `json_each` filtering with legacy `recipients_text` fallback and `bcc` exclusion, allowlisted remote `SearchHit.Message` projection, `controller.ts` split preserving workspace/visibility/draft invariants, and `>2 KiB` base64 image trimming in HTML export |
| risk.fit | moderate | Extends `nav.ec-rail` (`rail.ts`) with conditional Mail-only shortcuts synchronized with `MailView` sidebar state, splits `controller.ts` without breaking `hub.ts` or `RoomPane` isolation, and keeps `ext-chat-drawer*.css` fragments under 35 KiB |
| risk.test | moderate | Requires Go unit tests (`wsmailarchive`, `wschat`, `wsdashboard`, `wsi18n`), full TS verify (`npm run verify`), targeted Playwright specs (`ext-mail-ux.browser.cjs`, `ext-chat-drawer.browser.cjs`), and 520/640/900/1300px dark/light visual checks under unified wait criteria |
| risk.security_or_contract | moderate | HTML clipboard export must read only `body_html_sanitized` (never raw adapter HTML) and escape metadata header fields; remote `SearchHit.Message` projection must allowlist fields without overriding hit identity or leaking raw HTML; T0 additive HTTP contract |

## Phases

### Phase 1: Mail UI Overhaul, Person Click-to-Search, HTML Clipboard Dump, Collapsed Rail Shortcuts, i18n, and Controller Split

1. **Carry forward Round 1+2 Mail UI polish** (already checkpointed as commit `a92a743a` on `impl/develop/fe-mail-ui-overhaul` per `(7246)=ok`: unread/read contrast, compact 78px date column, Search tab overhaul wiring the existing backend `domain` param on `GET /api/ext/chat/search` & `<mark>` excerpts, Contacts narrow-width hardening, 336px panel-measured Advanced Search / Move / More popovers, universal toolbar Sort control + inactive header `↕` cues) cleanly onto current `develop`.
2. **Backend additive filters & remote SearchHit projection:**
   - Add `To`, `Cc`, and `Participant` fields to `wsmailarchive.ThreadQuery`, `wschat.MailThreadQuery`, and `extMailThreadQuery` (`internal/wsdashboard/ext_mail_routes.go`, serving both `GET /api/ext/chat/mail/threads` and matching thread detail queries) with JSON1 `json_each` SQL predicates and legacy `recipients_text` fallback gated with `COALESCE(json_type(m.mail_meta_json, '$.to'), '') <> 'array' AND COALESCE(json_type(m.mail_meta_json, '$.cc'), '') <> 'array' AND COALESCE(json_type(m.mail_meta_json, '$.bcc'), '') <> 'array'` per `(7247)`.
   - Project allowlisted `hit.Message` fields onto the existing uncached `wschat.Message` (preserving hit identity, `PlainFallback: hit.Snippet`, and `DeliveryState: "committed"`) for uncached remote-only `SearchHit`s in `internal/wsdashboard/ext_chat_directory.go`, explicitly clearing `MailMeta.BodyHTML = ""` after decoding per `(7248)`.
   - Add Go unit tests in `internal/wsmailarchive`, `internal/wschat`, and `internal/wsdashboard` covering `to`, `cc`, `participant` (including `{}`, missing `$.to`, JSON `null`, structured `cc`/`bcc`-only rows, and `bcc` exclusion), and remote-only `SearchHit.Message` (asserting allowlisted metadata is projected while `mail_meta.body_html` is stripped and `PlainFallback`/`DeliveryState`/hit identity remain intact).
3. **Frontend Person Click-to-Search & Advanced Search `To`/`Cc`:**
   - Make `From` / `To` / `Cc` entries in `mail-reader.ts` clickable person chips opening a compact popover menu with explicit current-folder labels (`Search as sender (this folder)`, `Search as recipient (To, this folder)`, `Search as CC (this folder)`, `Search all related (this folder)`), a cross-folder `Search all folders` item (switching to the `Search` tab with a per-request `domain=mail` override and prefilled query via controller callback, restoring the drawer's default domain afterwards and routing `domain=mail` hits to the Mail tab even when `mail_meta` is absent per `(7252)`), and `Copy address`, preferring parsed email address over display name (`(7250)=a`). Applying any current-folder person filter clears `sender`, `to`, `cc`, `participant`, `query`, and `subject` while preserving `unread_only`, `starred_only`, `has_attachment`, `ai_allowed_only`, and `server_state` (`(7251)=a`).
   - Add a quick mail-search action on `contacts-org-view.ts` person profile when Mail capability (`caps.has('mail')`) is active, routing to the cross-folder `Search` tab with the same per-request `domain=mail` override and prefilled email/name query (`(7250)=a`, `(7252)`).
   - Add `to`, `cc`, `participant` fields to `MailFilters` / `mail-list-model.ts`, add `To` / `Cc` inputs to the Advanced Search popover, and render/clear active filter pills for `to`, `cc`, and `participant` in `mail-list-toolbar.ts`.
   - Add frontend unit tests covering person-chip popover actions (current-folder filters + `Search all folders` cross-folder `Search` tab routing + `Copy address`), email-vs-display-name extraction, filter-reset semantics (`(7251)=a`) and pill clearing for `to`/`cc`/`participant`, Contacts quick mail-search capability gating (`caps.has('mail')`) and `Search` tab `domain=mail` routing, and an `ext-chat` drawer with Mail capability confirming `domain=mail` override, default-domain restoration, and Mail-tab hit routing even without `mail_meta` (`(7252)`).
4. **Frontend Mail HTML Clipboard Dump:**
   - Add a clean helper module (e.g. `mail-export-html.ts`) building the sanitized HTML export string (metadata `<header>`, `body_html_sanitized` or `<pre>` fallback, `> 2 KiB` inline base64 image trimming, single-message and multi-message thread modes) and copying via `navigator.clipboard.writeText` with hidden-textarea `execCommand('copy')` fallback returning a boolean success result.
   - Wire `Copy HTML` on each message header and `Copy thread HTML` on multi-message (`>= 2`) thread bars in `mail-reader.ts`, showing transient copied feedback only on confirmed success and a visible error feedback state when both clipboard paths fail (`(7253)`).
   - Add frontend unit tests covering header HTML escaping, `body_html_sanitized` vs `<pre>` plain fallback, `> 2 KiB` vs `<= 2 KiB` inline `data:image/...;base64,...` handling, multi-message thread chronological export, `navigator.clipboard.writeText` + `execCommand('copy')` fallback success, and visible failure feedback when both fail (`(7253)`).
5. **Frontend Collapsed Left Rail Mail Shortcuts & `controller.ts` Split:**
   - Split `frontend/src/ext-chat/controller.ts` (42,208 B) along cohesive seams so each resulting controller module stays `<= 30 KiB` (pre-existing `mail-draft-dock.ts` 35,482 B, `mail-list-model.ts` 33,025 B, and `mail-draft-store.ts` 31,624 B already exceed 30 KiB and are outside this split's scope).
   - Add the Mail-only secondary scrollable icon slot to `nav.ec-rail` (`rail.ts` + controller rail wiring + `ext-chat-drawer.css`) visible only when Mail is active and the folder sidebar is hidden, synced in place via a `MailView`-to-controller state-change callback per `(7249)` with `MailListing` folders/unread counts and `starred_only`/`unread_only` filters without resetting focus or scroll position.
   - Keep every `ext-chat-drawer*.css` fragment `< 35 KiB` (target `<= 30 KiB`).
   - Add frontend unit tests covering collapsed-rail visibility gating (Mail tab + hidden sidebar only; cleared on non-Mail tabs or expanded sidebar), role-ordered folder + `starred_only`/`unread_only` click wiring, and in-place unread/filter sync preserving element identity/scroll.
6. **i18n Migration & Embedded Package Assets:**
   - Migrate all temporary bilingual strings (Round 1 search view, Round 2 sort labels, and all new person-search, To/Cc, HTML copy, and collapsed-rail strings) into all 11 `internal/wsi18n/tables/*.json` locales and remove the temporary `copy(ko, en)` helper introduced on `a92a743a` in `api.ts`.
   - Rebuild frontend bundles (`node agents-plugin-tool/frontend/build.mjs`) and verify embedded package assets (`python3 agents-plugin-tool/scripts/generate-package-assets.py --check`).
7. **Verification:**
   - Run full frontend verification (`npm run --prefix agents-plugin-tool/frontend verify`), Go unit tests (`./internal/wsmailarchive/...`, `./internal/wschat/...`, `./internal/wsdashboard/...`, `./internal/wsi18n/...`, `./internal/frontendcontract/...`), targeted browser tests (`ext-mail-ux.browser.cjs`, `ext-chat-drawer.browser.cjs`), and dark/light headless visual checks (520/640/900/1300px covering expanded/collapsed rail, open Advanced Search popover with To/Cc, person-click menu, HTML copy action, and all 3 layouts).

### Result (2cc0c9b9cf) - 2026-12-24

All Phase 1 items are in, built on the carried checkpoint `e87ddbb73a`.

**What landed**
- **Thread filters (`636b455e91`):** `to`, `cc` and `participant` on the mail thread query, with the `(7247)` legacy gate and `bcc` excluded. Remote-only search hits carry an allowlisted message with `BodyHTML` cleared. No SQLite schema change.
- **Person search (`ea4b2d39d4`):** person menus in the reader, `Search all folders`, `Copy address`, mail search from Contacts, and To/Cc fields and filter pills in Advanced Search.
- **HTML copy (`abade8250c`):** `Copy HTML` per message and `Copy thread HTML` for threads of two or more, with a fallback copy path and visible success or failure.
- **Rail shortcuts (`0340be2aff`, `7f9e2118b9`):** Mail folders and quick filters in the rail while the folder pane is hidden. Archive and junk have their own icons.
- **Controller split (`65960e7fbe`):** the largest controller module is 27,029 B and the largest drawer CSS fragment is 25,594 B.
- **Locales (`3c53d4fdfe`, `ea4b2d39d4`):** all strings are in the 11 tables and the temporary `copy(ko, en)` helper is gone.
- **Fixes found on the way:** the toolbar changed size when a mail opened, caused by the checkpoint's Sort button (`1417d50f62`). The search busy dot broke the infinite-animation budget and is now still (`07eb7e91a8`).

**Review**
- Round 1 (correctness, fit, test, performance) covered `7051473bea..07eb7e91a8`. Fit, test and performance were clean. Correctness found two Important issues: Copy HTML could list Bcc addresses under To, and the `Copy address` feedback was hidden inside a closed menu.
- `2cc0c9b9cf` fixes both, along with the smaller correctness findings. The To line now falls back to the joined recipient text only when a mail has no recipient arrays at all.
- Round 2 (correctness only) reviewed the repairs, was clean, and recorded its receipt over `7051473bea..2cc0c9b9cf`.

**Verification**
- Bundle build, generated-asset check, full frontend verify (3 tests skipped) and `go vet`: pass.
- Untagged Go tests for `frontendcontract`, `wsmailarchive`, `wschat`, `wsdashboard` and `wsi18n`: pass.
- Browser tests for the chat drawer and all 8 Mail UX scenarios: pass.
- Rail captures viewed in dark and light at 520, 640, 900 and 1300 px. The later icon captures came out in dark only.

**Minor review notes left as they are**
- `formatBytes` repeats an existing helper, and `CopyFeedback` lives in the export module instead of the clipboard module.
- `PersonMenu` picks its behaviour from a class name, and some `.ec-search` CSS rules overlap.
- Recipient chips are built up front instead of on demand.
- The remote search projection serialises `body_html` before clearing it.
- The export's tag and CSS scanning is quadratic on unclosed input, which the server sanitizer does not produce.
- `controller-messages.ts` and `controller-dialogs.ts` have no direct tests.

**Possible follow-ups outside this diff**
- When a new search fails, the previous rows and cursor stay on screen.
- A deletion notice that replaces `mail_meta` without recipient arrays could keep the old joined recipient text, so To could show it. Whether any adapter sends such a notice was not checked.

**Omitted:** the unfiltered dashboard and whiteboard browser suites, by the project's fast-verify policy.
