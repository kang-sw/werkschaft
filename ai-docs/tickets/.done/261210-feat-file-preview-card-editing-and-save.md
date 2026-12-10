---
title: 텍스트·마크다운 파일 프리뷰 카드 편집 및 안전 저장 메커니즘
related:
  261110-feat-ws-dashboard-file-preview: extends (reverses v1 read-only exclusion per owner (3229)=c)
  261110-bug-ws-dashboard-wiki-link-drops-unsaved-edit: prior art (unsaved-edit navigation guard)
  261204-feat-pinned-gallery-new-panel-and-3-section-rail: prior art (global gallery panel lifecycle and focused-editor SSE guard)
  261209-refactor-go-test-throughput-browser-and-git-split: coordination (opt-in build tag for *_browser_test.go)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 8d9aec47785c6866
sage-review-completeness-reviewed: 8d9aec47785c6866
completed: 2026-12-10
---

# File Preview Card Editing and Safe Save Mechanism (Text & Markdown)

## Background

Werkschaft's file preview card (`agents-plugin-tool/internal/wsdashboard/assets/preview.js`) currently renders workspace text/code files (`kind: "text"`, Korean label `"텍스트"`) and Markdown files (`kind: "markdown"`) as strictly read-only views (`<pre>` and server-rendered `<article class="md pv-md">`), while preview saves persist card metadata (zoom at `agents-plugin-tool/internal/wsdashboard/assets/preview.js#L299-L309`, and file identity at `agents-plugin-tool/internal/wsdashboard/assets/preview.js#L815-L824`), not workspace file content. Scratchpad (`cards-gallery-global.js:147`) and Memo (`memo.js:729`) already support editing and saving, but users viewing workspace text or Markdown files in preview cards cannot edit and save those files directly.

Source inspection revealed four architectural requirements that must be addressed together:
1. `GET /s/<rid>/fs/preview` returns rendered HTML for Markdown without raw Markdown source and returns no version/concurrency hash or editability metadata (`fs_routes.go:119,771`).
2. Existing `fsWriteSession` (`fs_write_route.go:52`) rejects `host0`, which Global Gallery file preview cards use with explicit `{root, path}` (`preview.js:51`, `global_panels.go:677`).
3. Preview cards hold no dirty buffer and register no removal veto. The card framework already has an async close veto (`card.k.closing(card, opener)`, awaited at `cards-unit.js:478` and honoured by gallery page close at `cards-gallery-nav.js:152`; `terminal.js` uses it), but the preview kind does not register one, and several paths destroy or redraw a preview card without passing through it (programmatic `card.close()`, `WsPreview.open` reload, slot replacement, session swap; see the Phase 1 guard list).
4. Workspace files are real project files (not scratchpads): accidental edits and keystroke-level auto-saves would break live builds/watchers/agents and amplify Windows AhnLab V3 file I/O (`ai-docs/manuals/performance.md`).

Approved interactive UI mockup (committed on this branch at `09e9786c21`):
- `ai-docs/assets/mockups/261210/text-card-editing/index.html` (with sibling `styles.css`, `mock-api.js`, `app.js`)

## Decisions

- `(3229)=c` **Editable preview surfaces:** Support in-card editing and saving for BOTH text/code file preview cards (`kind: "text"`) and Markdown file preview cards (`kind: "markdown"`) in `preview.js`. Keep Scratchpad/Memo and whiteboard pinned panels (`panelcard.js`) out of scope. Supersedes `261110-feat-ws-dashboard-file-preview` Decision 1 ("editing is out of scope entirely") per owner `(3229)=c`.
  - Rejected: text-only without Markdown (`a`); editing agent-authored whiteboard `wb:panel` cards (`b`); modifying Scratchpad/Memo UX instead (`d`).
- `(3230)=a` **Explicit Save + Top-Right Eye (View-Only Lock) Toggle + Unsaved Guards:**
  - Use explicit save (`Ctrl+S` + header `저장` button + dirty indicator + `되돌리기` revert), never debounced auto-save.
  - Add a top-right Eye icon View-Only lock toggle stored in browser session memory (`editing = false` / `viewOnly = true` by default; Eye icon starts ON in a blue pressed state).
  - Hover tooltips (i18n-backed): while locked `"보기 전용 모드 — 눌러서 해제하기"`; while unlocked `"편집 중 — 눌러서 보기 전용으로 잠그기"`.
  - Keyboard-attempt feedback while locked: make the preview body focusable (`tabindex="0"`); when `viewOnly === true` and the user presses a printable character, `Backspace`, `Delete`, or `Enter`, flash the Eye icon red (~900 ms CSS pulse, then settle back to blue pressed) and show a small anchored transient tooltip `"보기 전용 모드입니다 · 눌러서 해제하기"` (auto-fade + clickable to unlock).
  - Editing becomes active ONLY after the user explicitly clicks the Eye button to release View-Only mode.
  - Protect unsaved edits with an inline guard banner (`저장 후 계속` / `변경 버리고 계속` / `취소` — no native `window.confirm`) on Eye re-lock, Reload, Card Close, temporary preview slot replacement, and `beforeunload`, plus skip overwriting focused/dirty editors on incoming Global Gallery SSE updates.
  - Rejected: debounced auto-save (`b`, unsafe for workspace source/config files and violates Windows AhnLab V3 file-I/O discipline); asymmetric Markdown-auto / text-explicit saving (`c`).
- `(3231)=a` **Editable File Scope & Security Boundary:** Local browser only. Permit editing for:
  1. Session workspace files (session root and explicitly selected local root), and
  2. Global Gallery file preview cards (`host0` with explicit validated local `root` and clean relative `path`).
  Keep strictly read-only: `/fs/outside` external links, symlink escapes outside the validated root, `.git` paths/aliases, sensitive/credential paths, startup/persistence-guarded paths (`fs_write_guard.go`), chat attachments (`/s/<rid>/attachment/*.txt`), files exceeding 2 MiB or containing NUL bytes / invalid UTF-8, and LAN/token remote viewers.
  - Rejected: session-root-only excluding Global Gallery `host0` (`b`); extending write permission to `/fs/outside` external links (`c`).
- `(3232)=a` + `(3240)=a` **View/Edit Toggle Layout & Approved Interactive Mockup:** Use a default View/Edit toggle layout (`보기` <-> `편집` via Eye unlock, with a compact `편집 | 미리보기` segmented switch for Markdown cards reusing server-side `wswhiteboard.RenderText` for draft preview). Adopt the approved interactive mockup `ai-docs/assets/mockups/261210/text-card-editing/index.html` (`09e9786c21`), including:
  - Integrated editing sub-bar (`.bc-edbar`) and `@container` responsive compactness designed for zero header wrapping at the mockup’s 360 px narrow card width (the mockup hides `.bc-sub`/`.pv-kbd` below 460 px; gallery width comment states >= 350 px, `agents-plugin-tool/internal/wsdashboard/assets/cards.js#L88`; mockup width: `ai-docs/assets/mockups/261210/text-card-editing/styles.css#L251`). Browser layout fidelity is checked by this ticket's visual comparison.
  - Inline `409 Conflict` banner with three actions: `디스크 버전 다시 불러오기`, `내 변경으로 덮어쓰기`, and `계속 편집`.
  - Rejected: skipping mockup confirmation (`(3232)=b`); mandatory side-by-side split pane on narrow cards in v1 (`(3232)=c`); further mockup iterations (`(3240)=b`).
- `(3241)` **Dedicated source/save/draft-preview HTTP contract with SHA-256 optimistic concurrency:** Use `GET /s/<rid>/fs/source?path=...[&root=...]` (lazy-loaded when entering Edit mode, returning `{raw_text, sha256, mtime_ns, size, eol, has_bom, editable, readonly_reason}`), `POST /s/<rid>/fs/save` (accepting `{path, root?, content, expected_sha256, force?}` and returning `409 Conflict` with latest `{sha256, mtime_ns, size}` on mismatch), and `POST /s/<rid>/fs/preview-markdown` (server-rendering draft Markdown via `wswhiteboard.RenderText` without touching disk). Keeps read-only preview payloads lean, eliminates sub-second `mtime` false-positives/negatives, and preserves exact Markdown rendering parity.
  - Rejected: embedding raw Markdown source into every read-only `GET /fs/preview` response; relying on `mtime`-only conflict checks.
- `(3242)` **Dedicated local-only `fsWritePreview` guard for session + Global Gallery `host0`:** Introduce a scoped `fsWritePreview` write boundary allowing real sessions and `host0` (with explicit validated local `root` + clean relative `path`) under `TrustedWrite`, local browser check, same-Origin, non-cross-site fetch, confined symlink/root check (`openContained`), `.git` ban, sensitive-path ban, and startup-guard check. Keeps `host0` write authority tightly bounded to explicit text-file saves.
  - Rejected: relaxing `fsWriteSession` (`fs_write_route.go:52`) globally for copy/move/upload/mkdir.
- `(3243)` **UTF-8/size validation, EOL/BOM preservation, no-op write skip, and atomic replacement:** Validate UTF-8, reject NUL bytes and payloads > 2 MiB, detect & restore original UTF-8 BOM and dominant line ending (`CRLF` vs `LF`) from browser `<textarea>` `\n` text, skip every disk write (no temp file, no rename) when normalized bytes match current disk bytes (`performance.md`), and write via sibling temp file + `wsstate.AtomicReplaceFile` preserving existing file mode (surfacing read-only permission errors cleanly). Prevents partial writes, spurious VCS EOL diffs, and unnecessary AhnLab V3 file touches.
  - Rejected: direct `os.WriteFile` truncation.
- `(3244)` **Standalone Track A `feat` ticket placement and Compatibility Tier T0:** Citing `AGENTS.md` (`### Compatibility Tiers`) and `ai-docs/manuals/release-compatibility.md`: track as standalone `ai-docs/tickets/todo/261210-feat-file-preview-card-editing-and-save.md` on `impl/develop/mockup-text-card-editing` (carrying approved mockup `09e9786c21`) with Compatibility Tier **T0 (transparent)** because all new endpoints and optional preview response fields (`editable`, `readonly_reason`) are strictly additive and old binaries/clients ignore unknown fields with zero on-disk store schema changes.
- `(3247)` **`beforeunload` uses the browser-native unload prompt:** Browsers ignore custom UI in `beforeunload` and only show their own generic leave-page prompt (`event.preventDefault()` + `returnValue`), so a dirty editor registers that native prompt on page unload; the inline `저장 후 계속` / `변경 버리고 계속` / `취소` guard of `(3230)` covers every in-app trigger in the Phase 1 guard list. This is not a `window.confirm` call. Platform constraint.
- `(3248)` **Mixed line endings normalize to the dominant ending:** The `<textarea>` drops per-line endings, so a file whose `/fs/source` reports `eol: "mixed"` is saved with its dominant ending (`CRLF` vs `LF` count on the current on-disk bytes read for the SHA check; a tie writes `LF`). Consequence of `(3243)` ("restore ... dominant line ending"). Unchanged mixed files are never written because the client sends no save while the buffer is clean.
- `(3249)` **No-op save skips writes, not the SHA read:** The `(3241)` optimistic-concurrency check needs one read of the current bytes on every save; the `(3243)` no-op rule therefore means zero writes (no temp file, no rename, `mtime` unchanged), not zero I/O. Consequence of `(3241)`.
- `(3250)` **Conflict metadata field is `sha256`:** The `409 Conflict` body is `{ "error": "conflict", "sha256": ..., "mtime_ns": ..., "size": ... }`, the same `sha256`/`mtime_ns`/`size` trio as the `/fs/source` and save success bodies, as `(3241)` states. Rejected: `current_sha256`.
- `(3251)` **Explorer preview pane stays read-only:** Only preview *cards* get the Eye button and editor; `WsPreview.createPane` (explorer pane) keeps the read-only render, gated on card versus pane in the shared `load`/`draw`/`head` code. `(3229)` scopes editing to preview cards, and the pane's selection change, Escape, and Keep handoff paths would otherwise each need a dirty guard.
- `(3252)` **The server derives EOL and BOM from the current on-disk bytes on every save:** The save request carries no `eol`/`has_bom`, matching the `(3241)` request shape `{path, root?, content, expected_sha256, force?}`. The server reads the current bytes for the SHA check anyway (`(3249)`), so it applies their BOM and dominant ending (`(3248)`) to the LF text. With `force: true` after an external EOL/BOM change, the disk's current convention wins. Rejected: client-supplied `eol`/`has_bom` (two sources of truth that disagree under `force`).
- `(3253)` **Save of a file deleted since `/fs/source`:** Without `force`, return `409 Conflict` `{ "error": "conflict", "missing": true, "sha256": "", "mtime_ns": 0, "size": 0 }`, and the conflict banner states the file was deleted. With `force: true`, recreate it through the same guarded temp-file + rename path when the parent directory still exists inside the validated root (LF, no BOM, default file mode); otherwise return an error. Recreate-on-force over refusing - the user explicitly picked `내 변경으로 덮어쓰기` after seeing the conflict, and every write guard is re-run on the path.
- `(3254)` **The 2 MiB limit applies to the normalized output bytes:** Check `<= 2 MiB` (`fileViewMax`, `file_route.go:54`) against the final bytes written (after BOM and CRLF re-expansion), so a saved file always reloads as editable. Cap the request body reader separately at 16 MiB to cover JSON escaping; the same body cap applies to `/fs/preview-markdown`, whose `content` is checked at 2 MiB. Over a 2 MiB request-body cap - JSON escaping of control characters can expand legitimate text several times.
- `(3255)` **Cache refresh after save is local to the saving card:** After a successful save the card updates (or deletes) its `ws.preview.answers` cache entry so reopen/reload never shows pre-save content. Other open cards showing the same file stay stale until they reload, over cross-card invalidation - the SHA-256 `409` check already stops any of them from overwriting the newer content.
- `(3256)` **`source` views stay read-only:** A file that renders as `kind: "frame"` (HTML/SVG under the session root) is shown as `kind: "text"` with `source: true` when opened with `text=1` or from another root (`fs_routes.go:738,763-770`). Those `source: true` responses report `editable: false`, `readonly_reason: "unsupported_kind"`, so the same file is never editable in one view and not another. Over file-based editability - frame cards have no text editor in the approved mockup, so file-based editability would make HTML/SVG editable only through a line jump.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/dashboard-style.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)

- **Implementation manuals (from `AGENTS.md` `### Implementation Conventions`):**
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/live-ui-workflow.md`
  - `ai-docs/manuals/frontend-typescript.md` (if introducing new TS modules; `preview.js` / `cards-unit.js` are existing handwritten classic JS assets under `internal/wsdashboard/assets/`)
- **Performance & Windows AhnLab V3 file I/O (`ai-docs/manuals/performance.md`):**
  - Never write on keystroke/debounce; write ONLY on explicit user save.
  - Perform zero disk writes when normalized bytes are identical to current on-disk bytes (no-op save).
  - Do not bloat read-only `GET /fs/preview` payloads with raw Markdown source; fetch editable source lazily when unlocking Edit mode.
  - Keep read-only preview open/render free of redundant extra stat/read passes beyond the existing preview handler.
- **Compatibility Tier (T0 transparent):**
  - New routes (`GET /s/<rid>/fs/source`, `POST /s/<rid>/fs/save`, `POST /s/<rid>/fs/preview-markdown`) and optional JSON fields on `GET /s/<rid>/fs/preview` (`editable?: boolean`, `readonly_reason?: string`) are strictly additive.
  - Old dashboard JS against new daemon: ignores unknown `editable`/`readonly_reason` fields and continues rendering read-only previews (`preview.js:464,476`).
  - New dashboard JS against old daemon: `editable` absent/falsey or `404` on `/fs/source` degrades cleanly to read-only mode without crashing.
  - Shared stores (`global_panels` SQLite / JSON): zero schema changes; `card.save()` zoom persistence stays unchanged.
- **i18n parity:** Add all new UI strings (Eye tooltips, `"보기 전용 모드입니다 · 눌러서 해제하기"`, save/dirty/revert labels, unsaved guard actions, `409 Conflict` banner actions, read-only reason messages) across all supported locale tables under `agents-plugin-tool/internal/wsi18n/tables/` with parity tests passing.
- **Browser-test build tag:** `261209-refactor-go-test-throughput-browser-and-git-split` (ready) puts `*_browser_test.go` behind an opt-in build tag. Whichever ticket lands second tags this ticket's new Playwright tests accordingly and runs them on `w5090` with that tag.
- **Execution environment:** Run Go `vet`, `-race`, and Playwright browser tests on `w5090` via `ws/exec.locked(profile: "w5090", ...)` with PATH export, `node frontend/build.mjs --install` (for generated assets), and `WS_PLAYWRIGHT_MODULE` / `PLAYWRIGHT_BROWSERS_PATH` exported (no local `go test` due to AhnLab V3).

## Prior Decisions

- 09e9786c2 (2026-12-10, commit): "Placed edit sub-toolbar (.bc-edbar) directly inside the card header group and hid .bc-sub/.pv-kbd below 460px via container query so 360px narrow cards never wrap header actions." — bearing: supports
- 93a11e0c (2026-12-06, commit): "Preserve indicator state across class rewrites and avoid redundant DOM writes or new polling." — bearing: constrains
- 30193cd8 (2026-12-05, commit): "Build all destinations before sweeping source panes, retaining live frame identity. Main stays outside split panes and data-cv-off preserves its live DOM." — bearing: constrains
- 261110-feat-ws-dashboard-file-preview (2026-11-11, Result): "Unpinning a preview card makes it the slot and closes the other unpinned preview card." — bearing: constrains
- 13d6c3c7 (2026-11-10, commit): "A card stores the file's path, never its capability URL: every load asks the preview route again and gets a fresh capability." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/assets/preview.js, cards-unit.js, cards-gallery-global.js; backend fs routes; internal/wsi18n/tables/ |
| scope.surface | public-interface | Three new /s/<rid>/fs/ HTTP endpoints and additive preview JSON fields |
| scope.new_public_symbol | yes | GET fs/source, POST fs/save, POST fs/preview-markdown |
| scope.new_type_contract | yes | Source/save JSON contracts, SHA-256 conflict metadata, card removal veto lifecycle |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/fs_routes_test.go, fs_preview_content_test.go, cards_test.go, gallery_browser_test.go; agents-plugin-tool/internal/wsi18n/keys_test.go; new test filenames unspecified |
| complexity.reuse_points | confirmed | fsWriteSession in fs_write_route.go; openContainedChecked in file_route.go; wswhiteboard.RenderText in markdown_text.go; wsstate.AtomicReplaceFile in replace_file_unix.go and replace_file_windows.go; focused scratchpad update guard in cards-gallery-global.js |
| complexity.side_effect_risk | high | Saves replace real workspace files used by builds, watchers, and agents; close and replacement affect shared card lifecycle |
| risk.correctness | high | Concurrent external edits, target identity changes, EOL/BOM preservation, and dirty-buffer lifecycles can lose user data |
| risk.fit | moderate | Reuses rendering and guards but introduces a separate host0 write boundary and a framework removal veto |
| risk.test | high | Requires Go security/concurrency tests and browser coverage of dirty state, SSE, host0, and card replacement |
| risk.security_or_contract | high | New local filesystem write authority with root, credential, startup, origin, and remote-viewer boundaries |

## Phases

### Phase 1: Text & Markdown File Preview Card Editing, Eye View-Only Lock, and Safe Save API

#### Goals
Deliver end-to-end editing and safe saving for text/code and Markdown file preview cards in both Session Gallery and Global Gallery (`host0`), matching the approved interactive mockup `ai-docs/assets/mockups/261210/text-card-editing/index.html`.

#### Backend HTTP & Security Contract (Literal Sketch)
1. **Additive metadata on `GET /s/<rid>/fs/preview`:**
   ```json
   {
     "kind": "text | markdown | ...",
     "editable": true,
     "readonly_reason": ""
   }
   ```
   Compute `editable` and `readonly_reason` (`"remote_viewer" | "outside_file" | "attachment" | "git_path" | "sensitive_path" | "startup_guard" | "symlink_escape" | "too_large" | "binary" | "unsupported_kind" | "readonly_fs"`) using the same policy helper as `fsWritePreview` without adding extra disk reads for read-only previews.
2. **Lazy editable source fetch — `GET /s/<rid>/fs/source?path=<rel>[&root=<abs>]`:**
   - Gated by local viewer + root containment + editability policy (`host0` allowed ONLY with validated explicit `root` + clean relative `path`).
   - Response `200 OK`:
     ```json
     {
       "path": "relative/path.md",
       "root": "D:/Workspace/...",
       "kind": "text | markdown",
       "raw_text": "...",
       "sha256": "<hex>",
       "mtime_ns": 1733800000000000000,
       "size": 1234,
       "eol": "lf | crlf | mixed",
       "has_bom": false,
       "editable": true
     }
     ```
3. **Optimistic atomic save — `POST /s/<rid>/fs/save`:**
   - Gated by `fsWritePreview` (`TrustedWrite`, local browser, same-Origin, non-cross-site, `openContained`, `.git`/sensitive/startup guards, supports real session AND `host0` explicit root).
   - Request:
     ```json
     {
       "path": "relative/path.md",
       "root": "optional explicit local root (required for host0)",
       "content": "<textarea LF-normalized UTF-8 text>",
       "expected_sha256": "<hex from /fs/source or last save>",
       "force": false
     }
     ```
   - Validation & write behavior:
     - Reject invalid UTF-8 or NUL bytes (`400`); cap the request body at 16 MiB and reject normalized output bytes > 2 MiB (`413`) per `(3254)`.
     - Re-verify containment, symlink identity, `.git`, sensitive, and startup guards on the resolved target immediately before writing.
     - Apply the BOM and line ending of the current on-disk bytes (`(3252)`): `CRLF` when the file is `crlf`, `LF` when `lf`, the dominant ending (tie -> `LF`) when `mixed` (`(3248)`).
     - Target deleted since `/fs/source`: `409` with `missing: true`, or recreate under `force: true` per `(3253)`.
     - Compute current on-disk `sha256`:
       - If `!force` and `current_sha256 != expected_sha256`: return `409 Conflict` with `{ "error": "conflict", "sha256": "...", "mtime_ns": ..., "size": ... }` (`(3250)`).
       - If normalized output bytes equal current on-disk bytes: return `200 OK` `{ "saved": false, "noop": true, "sha256": "...", "mtime_ns": ..., "size": ... }` with **zero disk writes**.
       - Otherwise write sibling temp file + preserve existing file mode + `wsstate.AtomicReplaceFile`, returning `200 OK` `{ "saved": true, "noop": false, "sha256": "...", "mtime_ns": ..., "size": ... }`.
       - For Markdown saves, optionally include `"rendered_html"` (via `wswhiteboard.RenderText` with the preview's existing link rules) so switching back to View mode is immediate without an extra round-trip.
4. **Draft Markdown preview — `POST /s/<rid>/fs/preview-markdown`:**
   - Local viewer + same-Origin; accepts `{ "path": "...", "root": "...", "content": "..." }` (`content` <= 2 MiB, 16 MiB body cap per `(3254)`, no disk writes) and returns `{ "html": "..." }` rendered via `wswhiteboard.RenderText` using the same in-root/selected-root link rules as `GET /fs/preview`.

#### Frontend UX & Lifecycle Architecture (`preview.js`, `cards-unit.js`, `cards-gallery-global.js`, styles, i18n)
- Follow the approved mockup `ai-docs/assets/mockups/261210/text-card-editing/index.html` and `ai-docs/manuals/dashboard-style.md` (borderless Material tonal dark surfaces, `@container` compact header/sub-bar at 360 px).
- **Top-right Eye button:**
  - Stored in browser session memory per card (`viewOnly: true` default; resets to View-Only on fresh page reload).
  - Blue pressed active state when `viewOnly === true`; unpressed/subtle editing state when `viewOnly === false`; disabled with explicit read-only reason tooltip when `editable === false`.
  - Focusable preview body (`tabindex="0"`): `keydown` for printable characters / `Backspace` / `Delete` / `Enter` while `viewOnly === true` (ignoring modifier combos like `Ctrl+C`, `Ctrl+A`, `Cmd+C`) triggers red pulse animation (~900 ms) on the Eye icon + anchored transient tooltip `"보기 전용 모드입니다 · 눌러서 해제하기"` (clickable to unlock immediately).
- **Editing mode:**
  - Clicking Eye to unlock fetches `GET /s/<rid>/fs/source`, stores `{baseText, sha256}`, mounts monospace `<textarea>` (with `Ctrl+S` / `Cmd+S` save shortcut), and shows `.bc-edbar` (`미저장`/`저장됨`, `되돌리기`, `저장`, and for Markdown `편집 | 미리보기` toggle calling `POST /fs/preview-markdown`).
  - Inline `409 Conflict` banner inside the card with working `디스크 버전 다시 불러오기`, `내 변경으로 덮어쓰기` (`force: true`), and `계속 편집`; a `missing: true` conflict says the file was deleted (`(3253)`).
  - After a successful save, update or delete the card's `ws.preview.answers` entry (`(3255)`).
  - Editing is card-only: the explorer pane (`WsPreview.createPane`) renders no Eye button or editor (`(3251)`); `source: true` responses are read-only (`(3256)`).
- **Unsaved-changes guards:**
  - Register a `closing(card, opener)` adapter on the preview kind (the existing async veto awaited at `cards-unit.js:478` and `cards-gallery-nav.js:152`) that shows the inline unsaved-changes guard (`저장 후 계속` / `변경 버리고 계속` / `취소`) and resolves `false`/`"pending"` until the user picks; do not add a second veto mechanism.
  - Route every path that destroys or redraws a dirty preview card through that guard:
    - Eye re-lock and Reload (`↻`).
    - Temporary preview slot replacement (`preview.js:822`).
    - `WsPreview.open` on a card already showing the same file (`preview.js:815-821`, explorer re-click or search/chat line jump), which calls `load(card)` and redraws the body.
    - Programmatic `card.close()` callers: promote-to-global (`cards-gallery-global.js:553-569`) and bulk close of unpinned `unpinCloses` cards (`cards-mount.js:308`). Promote-to-global runs the guard before `postGlobalPanels`, so `취소` never leaves both a session card and a new global panel for the same file; `저장 후 계속` / `변경 버리고 계속` then starts the promotion.
    - Global Gallery close button via `removeGlobalPanel` (`cards-gallery-global.js:305`).
    - Global Gallery SSE: a refresh must not clobber a focused/dirty editor (matching `cards-gallery-global.js:174`), and a removal from another tab arriving through `reconcileGlobalPanels` -> `unmountGlobalEntry` (`cards-gallery-global.js:369-417`) keeps the dirty card mounted with its guard instead of dropping it.
    - In-page session swap, live/history mode reload, and shell asset reload: make `holdsDraft()` (`dashboard-session-swap.js:24`, exported as `wsHoldsDraft`) report any dirty preview editor (session and Global Gallery cards on the page), so `wsCanSwapSession` takes the leave-prompt path instead of `resetSession` -> `WsPreview.unmount()` discarding the buffer.
    - `window` `beforeunload` (browser-native leave-page prompt only, per `(3247)`).
  - Preserve scroll/zoom state when toggling View <-> Edit and after Save.

#### Verification Expectations
- **Go unit & `-race` tests (`w5090`):**
  - `fsWritePreview` security matrix: real session allowed, Global Gallery `host0` with explicit valid root allowed, `host0` without root rejected, `/fs/outside` rejected, symlink escape rejected, `.git` / `.git/` alias rejected, sensitive & startup-guarded paths rejected, LAN/remote viewer rejected, cross-origin/cross-site rejected, attachments rejected, binary/NUL/invalid-UTF-8/>2 MiB rejected.
  - Save integrity: `CRLF` preserved, `LF` preserved, UTF-8 BOM preserved, byte-identical no-op save performs zero file writes (`mtime` unchanged), `expected_sha256` mismatch returns `409 Conflict` with latest metadata, `force: true` overwrites cleanly and takes the current disk EOL/BOM, deleted target returns `409` with `missing: true` and `force: true` recreates it, mixed-EOL file saves with the dominant ending, a 2 MiB LF buffer that re-expands past 2 MiB with CRLF is rejected `413` while a JSON-escaped body over 2 MiB with <= 2 MiB output is accepted, `source: true` preview reports `editable: false`, read-only permission error surfaced cleanly without leaving orphan temp files.
  - Markdown draft preview renders via `wswhiteboard.RenderText` without touching disk and preserves raw-tag escaping.
  - i18n parity tests across all locale tables under `internal/wsi18n/tables/`.
  - `go vet ./...` (Linux and `GOOS=windows`) + `go test -race` on affected packages (`./internal/wsdashboard`, `./internal/wsi18n`).
- **Browser / Playwright verification (`w5090`):**
  - End-to-end Playwright tests covering: default View-Only Eye blue pressed state; typing while locked triggers red flash + `"보기 전용 모드입니다 · 눌러서 해제하기"` tooltip; clicking Eye unlocks Edit mode; editing + `Ctrl+S` saves to disk; Markdown `편집 | 미리보기` toggle; external disk edit -> `409 Conflict` banner (`reload` / `force` / `keep`); unsaved guard on Eye re-lock, Reload, Close, temporary slot replacement, same-file `WsPreview.open` re-click, promote-to-global, and Global Gallery close button; a dirty card followed by a rail session switch keeps the edit or shows the native leave prompt; deleted-file `409` with `missing: true` and `force` recreation; explorer pane shows no Eye button; Global Gallery (`host0`) edit & save; read-only `/fs/outside` card has disabled Eye with reason tooltip; a preview response without `editable` (old daemon) or a `404` from `/fs/source` keeps the card read-only without errors.
  - **Visual mockup comparison (required per checklist):** Capture screenshots of the implemented card states (View-Only locked with Eye blue pressed, red flash + tooltip on keypress, Edit mode text & Markdown preview toggle, 409 conflict banner, 360 px narrow width) and compare side-by-side against `ai-docs/assets/mockups/261210/text-card-editing/index.html` to verify visual/layout fidelity.

### Result (69c984888e) - 2026-12-10

Implemented T0-additive text and Markdown file preview card editing, View-Only Eye lock toggle, unsaved-change lifecycle guards, and atomic safe-save endpoints across `ed650f9176..69c984888e` on `impl/develop/koala-lure-grip`:

- **Backend (`fef4741562`, `65a715688f`):** Added `fs_preview_edit.go` and `fs_preview_edit_test.go` and wired `page_routes.go`, `fs_routes.go`, `fs_outside.go`, and `fs_write_guard.go`.
  - Additive `editable` and `readonly_reason` fields (11 enumerated codes) on `GET /s/<rid>/fs/preview` (with `/fs/outside`, attachments, `.git`, sensitive/startup guards, symlink escapes, binary/NUL/invalid UTF-8, `> 2 MiB`, `0o444` read-only permissions, `source: true` / HTML / SVG, and remote viewers marked non-editable). Reuses resolved preview path and deny identities with a bounded 16-entry env-keyed cache for static startup-guard inputs; local previews retain one root resolution and final `Lstat` because read opening permits symlink/outside reads that editing rejects.
  - `GET /s/<rid>/fs/source` (lazy raw text fetch with UTF-8 BOM stripped, CRLF normalized to LF, disk-byte `sha256`, `mtime_ns`, `size`, `eol`, `has_bom`).
  - `POST /s/<rid>/fs/save` gated by scoped `fsWritePreview` (real sessions + Global Gallery `host0` with validated explicit root; `fsWriteSession` unchanged), 16 MiB body cap, 2 MiB normalized output cap, UTF-8/NUL validation, BOM and dominant EOL derived from current on-disk bytes (tie -> LF), zero-write byte-identical no-op save, `409 Conflict` carrying `{error:"conflict", sha256, mtime_ns, size}` (plus `missing: true` when deleted, recreatable via `force: true` in an existing contained parent), single retry on concurrent replacement during `force: true`, and mode-preserving sibling temp-file replacement via `wsstate.AtomicReplaceFile`.
  - `POST /s/<rid>/fs/preview-markdown` returning `{html}` via `wswhiteboard.RenderText` without disk reads/writes, preserving session vs. alternate-root link targets.
- **Frontend, CSS, and i18n (`73c8674caa`, `41e81390c6`, `735a7ee14a`, `69c984888e`):**
  - Card-only editing chrome matching `ai-docs/assets/mockups/261210/text-card-editing/index.html` (`WsPreview.createPane` stays read-only): session-memory default-locked blue Eye button, disabled state with explicit reason tooltip when non-editable, focusable locked `.bc-body` with 900 ms `.is-denied-flash` and anchored clickable popover, `.bc-edbar` sub-toolbar (Markdown `편집 | 미리보기` draft preview with `.pv-draft-note`, text badge, revert, save `Ctrl+S`), `.pv-state-pill`, inline guard/conflict/error banners, monospace `.pv-editor`, `.pv-foot` strip (shown after `/fs/source` loads), `@container preview-card` narrow 360 px header/sub-bar compaction, local `ws.preview.answers` refresh after save, and T0 old-daemon read-only degradation.
  - Async `closing(card, opener)` veto wired across Eye re-lock, Reload, Close (with re-entrancy guard), temporary preview slot replacement, same-file `WsPreview.open`, promote-to-global (before `postGlobalPanels`), bulk `unpinCloses`, Global Gallery `removeGlobalPanel`, `demoteGlobalToSession` (awaiting matching session card's same-file guard), Global Gallery SSE refresh protection and remote-removal retention, `holdsDraft()`, `wsPrepareSessionLeave` / `wsFinishSessionLeave` (`allowUnload`), and native `beforeunload`.
  - Added 55 `js.preview.edit.*` literal keys across all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/` (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`).
  - Split classic preview JS and editing stylesheet in `69c984888e` to satisfy repository asset/collision guards: restored `dashboard-board.css` byte-for-byte to `ed650f9176` (50,066 B), scoped `.ghost` to `.pv-ghost`, moved editing styles to `dashboard-preview-edit.css` (14,827 B), and partitioned preview JS via existing separator-free assembly (`pages.go`, `pages_script_map.go`, `asset_source_test.go`, `testdata/asset-source.cjs`) into `preview.js` (31,563 B), `preview-edit-ui.js` (24,659 B), and `preview-edit.js` (33,998 B), all `< 40,960` B with LF-only endings. Updated whole-script loaders (`preview_outside_test.go`, `webcard_entry_test.go`, `testdata/link-folder-preview.test.cjs`) and supplied `resetEditState`/`isCardEditing` stubs in `testdata/gallery-view-state.test.cjs`.
- **Browser tests (`b57c39a6d7`, `735a7ee14a`):** Added `preview_edit_browser_test.go` (untagged to match `gallery_browser_test.go` since `261209-refactor-go-test-throughput-browser-and-git-split` is not on this base) with 22 subtests covering locked feedback, save/revert/cache, Markdown draft preview, 409 conflicts, deleted-file recreation, all guard lifecycle paths, async reload/refresh/close-save/demote race regressions, Global Gallery SSE, session leave, explorer pane exclusion, outside read-only, old-daemon fallback, and 360 px narrow layout; allowlisted `WS_PREVIEW_EDIT_SHOT_DIR` in `fixture_env_test.go`.
- **Lite review disposition (one pass; 0 Critical, 7 Important, 0 Minor — all resolved):**
  - Performance (`d3703c1c-01-findings.md`): P1 (redundant preview path/guard work) and P2 (disk-free Markdown preview root handling) fixed in `65a715688f`; P3 (single-pass UTF-16 footer metrics with large-draft coalescing) fixed in `735a7ee14a`.
  - Correctness (`94e05046-01-findings.md`): C1 (intervening input superseding reload), C2 (unlock invalidating stale cached-preview continuation), C3 (single-owner once-only guard resolver during save/conflict retry), and C4 (`demoteGlobalToSession` awaiting target session card same-file guard) fixed with 8 deterministic browser regression subtests in `735a7ee14a`.

#### Decisions
- `POST /s/<rid>/fs/preview-markdown` uses disk-free lexical root validation: a nonexistent clean absolute `root` on `host0` returns `200 OK` with empty non-session `TextTargets{}` and zero disk touches, while missing/empty/relative `root` returns `400` and `fs/source` + `fs/save` keep fresh `validateBrowseRoot` checks (`65a715688f`).
- `.pv-foot` remains hidden while view-only until `/fs/source` loads, avoiding fabricated EOL/BOM/byte values and keeping compact locked card height (`73c8674caa`).
- Session-root cards without an explicit `card.data.root` omit `root` on `/fs/save` and `/fs/preview-markdown` so symlinked session roots retain session-root Markdown link targeting; `host0` and explicit-root cards always send `root` (`73c8674caa`).
- On Linux filesystems where `os.Rename` replaces `0o444` files inside writable directories, `fsWritePreview` rejects `info.Mode().Perm()&0o222 == 0` with `403 readonly_fs` before creating any temp file (`fef4741562`).

#### Verification
- Backend targeted `-race` (`w5090`, `lite`, on `65a715688f`, unchanged by later frontend/packaging commits): `env -u WS_MCP_NAMESPACE go test -race -count=1 -v -run 'TestFSPreview|TestFSSource|TestFSSave|TestFSWritePreview|TestFSLocalBrowse|TestFSOutside|TestFSWrite' ./internal/wsdashboard` — PASS (24.271s; 0 warnings; pre-existing ext4 NFC/NFD skip `TestFSWriteRefusesDeniedAliases`).
- `go test -race -count=1 ./internal/wsi18n` (`w5090`, on `735a7ee14a`, locale tables unchanged in `69c984888e`) — PASS (100.935s; 0 warnings); `go test ./internal/wsi18n` on `69c984888e` — PASS (9.084s).
- `TestTestwaitRatchet` (`w5090`, on `735a7ee14a`, `preview_edit_browser_test.go` unchanged in `69c984888e`) — PASS (2.001s; 0 warnings).
- Final packaging commit `69c984888e`:
  - Local Node asset/harness suite: PASS (23 passed, 455.4374 ms; 0 skips, 0 warnings); assembled `vm.Script`, LF-only/size `< 40,960` B checks, `dashboard-board.css` base equality with `ed650f9176`, reverse JS partition check, and `git diff --check` — PASS.
  - `w5090` Linux `go vet`: PASS (24.296s); `GOOS=windows go vet`: PASS (22.116s).
  - `w5090` targeted asset/CSS/harness/contract tests (incl. CSS class collision & `TestDevLiveSourceCLIStatusAuthentication` with `scripts` synced): PASS (75 passed, 4.237s; 0 skips, 0 warnings).
  - `w5090` `TestPreviewEditBrowser`: PASS (23 pass events incl. all 22 subtests, 70.283s; 0 skips, 0 warnings).
  - `w5090` `go test -race -count=1 -short -skip 'Browser' ./internal/wsdashboard`: 4,521 passed, 1,472 skipped, 4 failed events (409.817s; 0 warnings) — unrelated `TestCommandModalFileOpBudget` (missing generated workflow package assets) and `TestWorktreeDeleteThroughRunnerHolderCensus/{dead,live_unauthenticated}` (remote 1,024 FD limit). Focused `-race` rerun of both failed families after `generate-package-assets.py` and `ulimit -n 65536`: PASS (8.174s; 0 skips, 0 warnings). Full race-short suite was not rerun end-to-end after environment setup.
- Side-by-side visual comparison against `ai-docs/assets/mockups/261210/text-card-editing/index.html` (captured post-`41e81390c6`; `69c984888e` preserved identical CSS rules and only renamed `.ghost` -> `.pv-ghost`):
  - `compared live-view-locked.png vs mockup-view-locked.png: match` (live card intentionally retains transient slot chrome and hides `.pv-foot` until unlocked).
  - `compared live-denied-flash.png vs mockup-denied-flash.png: match`
  - `compared live-edit-text.png vs mockup-edit-text.png: match`
  - `compared live-edit-md-preview.png vs mockup-edit-md-preview.png: match`
  - `compared live-conflict-409.png vs mockup-conflict-409.png: match`
  - `compared live-narrow-360.png vs mockup-narrow-360.png: match`
- Notes on omitted/pre-existing items:
  - Non-`-short` `./internal/wsdashboard` `-race` timed out at 1200.288s on `735a7ee14a` inside unrelated `TestInsightsPacingFlushAndCancellation/false` (`wsmeta.Open` SQLite migration).
  - Standalone `testdata/css-layers.test.cjs` passed file size ceilings (including restored `dashboard-board.css`), with two verified pre-existing unrelated failures (voice `will-change` expected 2 vs. actual 0; global `:has()` count 82 vs. 58).
  - Native Windows runtime acceptance was not executed (routine Go tests run on `w5090` per AhnLab V3 policy).
