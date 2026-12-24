---
title: 메일 UI 오버홀 마무리 — 인물 클릭 검색·HTML 클립보드 복사·접힌 좌측 메일함 레일·다국어·컨트롤러 분할
related:
  261221-feat-ext-mail-frontend-ux-v3-unified-draft-tabs: extends Mail UX v3 reader, toolbar, and list views
  261221-feat-ext-mail-local-archive-sqlite-and-path-config: extends local archive thread query filters (to/cc/participant)
  261223-feat-ext-mail-remote-image-proxy-cid-and-external-link: reuses sanitized HTML payload without raw HTML exposure
  261224-feat-ext-chat-ui-polish-and-mail-docked-header: preceding Chat/Mail docked header polish
  261224-refactor-split-frontend-ext-chat-docking-wave2: deferred frontend/src/ext-chat/controller.ts split to this ticket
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

## Constraints

- **Compatibility (T0):** Zero SQLite schema changes; all new HTTP query params (`to`, `cc`, `participant`) and `SearchHit.Message` projections are strictly additive and ignored safely by older binaries.
- **No raw HTML exposure:** Clipboard HTML dump must read only `body_html_sanitized` (or plain-text fallback), never re-exposing unsanitized adapter raw HTML.
- **Conventions & Manuals:**
  - `ai-docs/manuals/dashboard-style.md` (tonal surfaces, no borders/elevation clutter, dark/light tokens, CSS fragment budget `< 35 KiB`, target `<= 30 KiB`).
  - `ai-docs/manuals/frontend-authoring.md` (strict TypeScript, zero `innerHTML` on user/mail strings, bounded DOM/residency, `TestFrontendSourceContract` and `TestJSTestwaitRatchet`).
  - `ai-docs/manuals/testing.md` (unified wait criteria: no fixed sleeps or per-test timeout literals).
  - `ai-docs/manuals/release-compatibility.md` (T0 compatibility verification).
  - `ai-docs/manuals/performance.md` (no redundant hot-path file I/O; keep archive SQLite queries indexed/bounded).
- **Package assets & i18n:** Run `python3 scripts/generate-package-assets.py` (and `--check`) after frontend/CSS/i18n edits so embedded assets stay in sync. All new UI strings must exist across all 11 locale files under `agents-plugin-tool/internal/wsi18n/tables/*.json`.
- **Browser selector compatibility:** Keep existing selectors used by `ext-mail-ux.browser.cjs` and `ext-chat-drawer.browser.cjs` intact (`.em-act-*`, `.em-act-more`, `.em-view-seg [data-layout]`, `.em-tb-refresh`, `.em-tb-collapse-all-pill`, `.em-search-input`, `.em-list-table-head`, `.em-sidebar-toggle`, `.em-adv-menu`, `.em-pop-form`, `.em-sort-btn`).
- **Verification scope:** Follow fast-verification-first frontend policy (build bundles, full frontend verify, asset generation check, frontendcontract + targeted Go packages `internal/wsmailarchive`, `internal/wschat`, `internal/wsdashboard`, targeted browser tests for affected mail/chat specs, and dark/light headless visual check across 520/640/900/1300px; omit unfiltered `go test -tags browser ./internal/wsdashboard` and record omitted broad suites).

## Contracts & UI Sketches

### HTTP `GET /api/ext/chat/mail/threads` Additive Query Parameters

```text
GET /api/ext/chat/mail/threads
  existing: plugin_id, workspace_id, folder_ext_id, query, sender, subject,
            server_state, sort_by, sort_dir, limit, cursor,
            unread_only, has_attachment, starred_only, ai_allowed_only
  added:
    to=<string>           # case-insensitive substring against mail_meta_json $.to[] (legacy fallback: recipients_text when $.to missing)
    cc=<string>           # case-insensitive substring against mail_meta_json $.cc[]
    participant=<string>  # case-insensitive substring against sender (name/email/ext_id) OR $.to[] OR $.cc[] (legacy fallback when $.to missing; excludes bcc)
```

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

## Phases

### Phase 1: Mail UI Overhaul, Person Click-to-Search, HTML Clipboard Dump, Collapsed Rail Shortcuts, i18n, and Controller Split

1. **Carry forward Round 1+2 Mail UI polish** (unread/read contrast, compact 78px date column, Search tab overhaul with `domain` param & `<mark>` excerpts, Contacts narrow-width hardening, 336px panel-measured Advanced Search / Move / More popovers, universal toolbar Sort control + inactive header `↕` cues) cleanly onto current `develop`.
2. **Backend additive filters & remote SearchHit projection:**
   - Add `To`, `Cc`, and `Participant` fields to `wsmailarchive.ThreadQuery`, `wschat.MailThreadQuery`, and `GET /api/ext/chat/mail/threads` query parsing with JSON1 `json_each` SQL predicates and legacy `recipients_text` fallback.
   - Project `hit.Message` for uncached remote-only `SearchHit`s in `internal/wsdashboard/ext_chat_directory.go`.
   - Add Go unit tests in `internal/wsmailarchive`, `internal/wschat`, and `internal/wsdashboard` covering `to`, `cc`, `participant` (including legacy fallback and `bcc` exclusion), and remote-only `SearchHit.Message`.
3. **Frontend Person Click-to-Search & Advanced Search `To`/`Cc`:**
   - Make `From` / `To` / `Cc` entries in `mail-reader.ts` clickable person chips opening a compact popover menu (`Search as sender`, `Search as recipient (To)`, `Search as CC`, `Search all related mail`, `Copy address`) with email extraction fallback to display name.
   - Add a quick mail-search action on `contacts-org-view.ts` person profile when Mail capability is active.
   - Add `to`, `cc`, `participant` fields to `MailFilters` / `mail-list-model.ts`, add `To` / `Cc` inputs to the Advanced Search popover, and render/clear active filter pills for `to`, `cc`, and `participant` in `mail-list-toolbar.ts`.
4. **Frontend Mail HTML Clipboard Dump:**
   - Add a clean helper module (e.g. `mail-export-html.ts`) building the sanitized HTML export string (metadata `<header>`, `body_html_sanitized` or `<pre>` fallback, `> 2 KiB` inline base64 image trimming, single-message and multi-message thread modes) and copying via `navigator.clipboard.writeText` with hidden-textarea `execCommand('copy')` fallback.
   - Wire `Copy HTML` on each message header and `Copy thread HTML` on multi-message (`>= 2`) thread bars in `mail-reader.ts` with transient copied feedback.
5. **Frontend Collapsed Left Rail Mail Shortcuts & `controller.ts` Split:**
   - Split `frontend/src/ext-chat/controller.ts` along cohesive seams so every TypeScript file in `frontend/src/ext-chat/` stays comfortably `<= 30 KiB`.
   - Add the Mail-only secondary scrollable icon slot to `nav.ec-rail` (`rail.ts` + controller rail wiring + `ext-chat-drawer.css`) visible only when Mail is active and the folder sidebar is hidden, synced with `MailListing` folders/unread counts and `starred_only`/`unread_only` filters.
   - Keep every `ext-chat-drawer*.css` fragment `< 35 KiB` (target `<= 30 KiB`).
6. **i18n Migration & Embedded Package Assets:**
   - Migrate all temporary bilingual strings (Round 1 search view, Round 2 sort labels, and all new person-search, To/Cc, HTML copy, and collapsed-rail strings) into all 11 `internal/wsi18n/tables/*.json` locales and remove the temporary `ko`/`en` helper from `api.ts`.
   - Rebuild frontend bundles and regenerate embedded package assets (`python3 scripts/generate-package-assets.py` + `--check`).
7. **Verification:**
   - Run full frontend verification (`npm run --prefix agents-plugin-tool/frontend verify`), Go unit tests (`./internal/wsmailarchive/...`, `./internal/wschat/...`, `./internal/wsdashboard/...`, `./internal/frontendcontract/...`), targeted browser tests (`ext-mail-ux.browser.cjs`, `ext-chat-drawer.browser.cjs`), and dark/light headless visual checks (520/640/900/1300px covering expanded/collapsed rail, open Advanced Search popover with To/Cc, person-click menu, HTML copy action, and all 3 layouts).
