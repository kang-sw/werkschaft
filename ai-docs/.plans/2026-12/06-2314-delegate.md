# Delegate Plan: Whiteboard Panel `@` Button -> Memo Popup & Panel Note (`wb-panel-note-popup`)

## Outcome (Approved `(2686)=a`, T0)
Convert the whiteboard panel card's `@` mention button into a **panel note memo popup** matching topic and question cards:
1. **Panel Card Button & Draft Pill (`agents-plugin-tool/internal/wswhiteboard/assets/page.tmpl`, `page-stream.css`, `stream-panels.js`):**
   - Replace the panel card `@` button (`button.pfmention` at `page.tmpl:75-77`) with the shared **pen icon (`{{icon "pen"}}`)** + `.bpc-pill-slot` draft pill affordance matching topic cards (`page.tmpl:40`) and question cards (`page.tmpl:91-132`).
   - Keep it cleanly positioned in the panel card header metadata row (next to the link button) so it works identically in both inline cards and fullscreen/overlay panel view (which reuses the same panel DOM). Check dark & light themes and header row alignment (`panel-header-rows.browser.cjs`).
2. **Shared Popup & Note Store (`form.js`, `board-popup-composer.js`, `answers.js`, `dashboard-composer-delivery.js`):**
   - Clicking the panel pen button opens `BoardPopupComposer.shared().open(...)` (NOT `WsComposer.addPanelMention`).
   - Show clear context in the popup header (panel title/recap + `#pN` / topic).
   - Store drafts in `WsBoardNotes` under a clean panel note key (e.g. `panel:<topic>:<panelId>`, distinct from `topic:<name>` and `item:<id>` at `board-popup-composer.js:88-101,234-267,299-326`) so:
     - Multiple panels on the same topic can each hold independent pending note drafts without clobbering the topic note or each other.
     - Saving a non-empty note shows the `.bpc-pill-slot` draft pill on that panel card AND surfaces a board note chip in the bottom dashboard composer (clickable to reopen/edit or discard, matching topic note chips).
     - A pending panel note enables the **Send** button even when the main composer text box is empty (note judgment, NOT bare mention).
     - Clearing/discarding or sending removes the draft, pill, and composer chip cleanly.
3. **Wire Format (T0 Compatible):**
   - On Send (`dashboard-composer-delivery.js` + `answers.js`), serialize each panel note inside `<wb:answers>` using the existing bracket-topic grammar: `[<topic>#<panelId>]^<escaped_note>` (e.g. `[sys-lock-exec-resource-governor#p255]^...`).
   - `internal/wsinbox/answers.go:192-200` already parses `[... ]^note` literally without rejecting `#` (T0). Verify `inbox_routes.go` / `answers.go` accept `<topic>#<panelId>` with zero validation rejection, and add unit tests in `internal/wsinbox/answers_test.go` and `internal/wsdashboard/inbox_routes_test.go`.
4. **i18n Consistency:**
   - Update `internal/wsi18n/tables/*.json` across all 11 locale files if adding/replacing keys (`wb.panel.mention` -> `wb.panel.note` or reusing `wb.note`) so `go test ./internal/wsi18n/...` (`TestEveryUsedKeyIsInTheEnglishTable` & `TestEveryEnglishKeyIsUsed`) passes cleanly.

## Mandatory Manuals
- `ai-docs/manuals/dashboard-style.md`
- `ai-docs/manuals/testing.md`
- `ai-docs/manuals/release-compatibility.md`
- `ai-docs/manuals/performance.md`

## Verification
- `node --check` on every modified `.js`/`.cjs` file
- `go test -count=1 ./internal/wsinbox/... ./internal/wsi18n/... ./internal/wswhiteboard/...`
- Playwright browser tests (`env -u WS_MCP_NAMESPACE WS_PLAYWRIGHT_MODULE=/private/tmp/alarm-popup-browser/node_modules/playwright`):
  - `wswhiteboard` panel note popup & header row alignment tests
  - `wsdashboard` `board_popup_composer_browser_test.go`, `composer-note-chips.test.cjs`, `topicnote_chip_test.go`, `inbox_routes_test.go` (including panel note send with empty bottom composer -> `<wb:answers>\n[<topic>#<pN>]^<note>\n</wb:answers>`)
- `go vet` + `GOOS=windows go vet` on `./internal/wswhiteboard/... ./internal/wsdashboard/... ./internal/wsinbox/... ./internal/wsi18n/...`
- `git diff --check`

## Boundary
- Commit on `impl/develop/wb-panel-note-popup` with `ws/git.commit` (include `## AI Context`, keep plan file committed or follow delegate-implementer rules).
- Do NOT merge to `develop` and do NOT push.
