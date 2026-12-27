---
title: "작은 화면 결함 4건: 숨긴 탭의 컴패니언, 읽은 메일 이름 대비, 티켓 맵의 옛 단축키 표시, 지연 데스크톱 브리지의 카메라 버튼"
related:
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: the lane that showed two of these; its allow-list needs this stem until the fix lands
  261206-feat-command-search-and-mini-assistant-chat: moved the slash key from the ticket map to the global command popup
  261128-feat-ws-companion-visual-polish-and-metafiction-overlay: original contract requiring hidden tab to abort companion roam to docked
  261227-chore-browser-test-stale-expectations-and-fixtures: adapts TestTicketMapDockBrowser independently (test checks slash routing, not the visual hints)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: be0ced3e133da557
sage-review-completeness-reviewed: be0ced3e133da557
promoted: 2026-12-27
completed: 2026-12-27
---

# Four small visual faults found by the browser lane

## Background

Verified against HEAD `5cc18185d409` (initial diagnosis in
`ai-docs/ref/261227-browser-red-diagnosis-shard0.md`). Paths are under
`agents-plugin-tool/internal/wsdashboard/`.

1. **Companion after a hidden tab.** When the user hides the tab while the companion roams
   outside its dock and then comes back, it is still outside until the timed roam ends.
   `assets/dashboard-companion-stage.js:16-27` (`visibilitychange` -> `resetScrollMotion()`,
   `syncVisibility(S)`, `stageLease.sync()`) and
   `assets/dashboard-companion-stage-layout.js:341-344` (`S.syncActivity()`, `invalidated()`
   when visible) no longer call `abortVrmBreakout("hidden")` (the helper lives in
   `assets/dashboard-companion-stage-layout-helpers.js:169-188`, exposed via
   `signals.abortVrmBreakout` at `assets/dashboard-companion-stage.js:35-44`, and does not
   clear dialogue). `b7c059d6f6` removed the call on hide with no reason; `66cc86c1d7`
   deliberately keeps speech while hidden (`testdata/companion-visibility-lifecycle.test.cjs`).
   The contract is in `261128-feat-ws-companion-visual-polish-and-metafiction-overlay`
   (`:181-187,189-200`). `TestCompanionVrmPhase3MotionBrowser`
   (`companion_vrm_phase3_browser_test.go:1-38`,
   `testdata/companion-vrm-phase3-motion.browser.cjs:377-390`) fails for this reason; its
   laptop-hit alignment and rect-restoration assertions are at `:356-375` and `:392-429`.
2. **Sender name and date of a read, selected mail row.** In the light theme the contrast
   drops to 4.41 (limit 4.5) on the 21% `.selected:hover` tint (`assets/ext-chat-drawer-mail.css:185`;
   unhovered `.selected` 17% tint at `:181-184` computes to 4.68, and clicking the row in
   `TestExtChatDockingBrowser` leaves the pointer hovered over it). `TestExtChatDockingBrowser`
   (`ext_chat_drawer_browser_test.go:337-350`, `testdata/ext-chat-docking.browser.cjs:756-784`)
   checks `.em-cell-sender-name` and immediately after it `.em-date-cell time` on
   `.em-mail-row-table.selected`. Both the sender container (`assets/ext-chat-drawer-mail.css:190-194`)
   and the read-row date (`:207`) use `var(--wb-muted-fg)` with no selected-row override.
   Existing readable token `--em-read-ink` on `.em-shell` (`:1-6`, 45% `--wb-fg` +
   `--wb-muted-fg`) computes to 7.25 (light) and 6.33 (dark) on the darkest selected tint.
3. **Slash hint in the ticket map.** The map still shows `/` in its search field (`.d-tm-hc`
   with literal `kbd("/")` at `assets/dashboard-ticketmap-ui.js:46-63`; `.d-tm-hc` itself
   must stay because it holds result count `#tmqc`) and in the scope key badges
   (`["1","2","/","Esc"]` at `:136-145`; styled in `assets/dashboard-ticketmap.css:41-45,94-100,107-124`,
   where `.d-tm-docked .d-tm-hc > .d-tm-kbd` at `:123` becomes dead once the hint is removed;
   no i18n key carries the literal `"/"`), even though `5fe702084a` moved bare `/` to the
   global command popup (`assets/dashboard-ticketmap-lifecycle.js:402-412`).
4. **Camera button missing when the desktop host installs `window.werkschaftDesktop` late.**
   `shCamBtn` initialization (`assets/dashboard-shell-controls.js:211-222`, `12,295 B`) runs
   `shCamSync()` (`:51-62`) once at script evaluation and then listens only to
   `doc.addEventListener("ws-shell-route", shCamSync)`. Source grounding against HEAD
   `fcbe5ecaed` verified both late-install hosts:
   - **Tauri 0.54 (`testdata/tauri-0.54/update-bridge.js:1-34`)**: does **not** expose
     `capture.window.v1` or `window.wsWindowCamera` — it installs only
     `window.werkschaftDesktop = Object.freeze({ update })` (`:32`) and dispatches
     `window.dispatchEvent(new Event('werkschaft-update-ready'))` (`:33`) on `DOMContentLoaded`.
     However, the older-Desktop contract in `assets/dashboard-shell-controls.js:5,19,53-62`
     intentionally shows `#camera` disabled (`data-camera="unavailable"`, `hidden = false`)
     whenever `window.WsDesktopCaps.present() || window.werkschaftDesktop` is truthy (and hides
     it only in a plain browser). `TestRailNavigationBrowser`
     (`rail_navigation_browser_test.go:92`, `testdata/rail-navigation.browser.cjs:38-44,71`)
     runs `testdata/tauri-0.54/update-bridge.js` on `DOMContentLoaded` for desktop light and dark
     and fails at `:71` because `#camera` stays `hidden = true` until a later route event.
   - **Electron preload fallback (`agents-plugin-tool/desktop/electron/preload.cjs:11-16,210-211,626-639,710-731`)**:
     when `decide()` runs on the `DOMContentLoaded` fallback (`:730`), it calls
     `installWindowCamera(init)` (`:714`) and `installAll(init)` (`:721` -> `installCaps`,
     `installDesktop` at `:210-211`, which dispatches `werkschaft-update-ready` on `window` when
     `init.update` is set). Note that if `window.wsWindowCamera` was also installed late on that
     fallback path, the one-time `window.wsWindowCamera.onEvent(...)` subscription at
     `dashboard-shell-controls.js:214-220` also missed it unless attached on late sync.

## Decisions

- (8632) Companion: end the roam again when the document becomes hidden, and keep its speech,
  because `66cc86c1d7` deliberately keeps speech while hidden.
  Rejected: a change of the test, because the written contract still asks for this.
- (8633) Mail: use existing `--em-read-ink` for both the sender name (`.em-cell-sender-name`)
  and the date cell (`.em-date-cell time`) in selected read rows, including `.selected:hover`,
  in both light and dark themes. No other colour changes.
  Rejected: overriding only the sender name (`testdata/ext-chat-docking.browser.cjs:767-784`
  checks `.em-date-cell time` right after the sender with the same `var(--wb-muted-fg)` at
  `assets/ext-chat-drawer-mail.css:207`); a weaker selection colour (would change every
  selected row).
- (8634) Ticket map: remove the two hints (keeping `.d-tm-hc` for `#tmqc`, and cleaning up
  the dead `.d-tm-docked .d-tm-hc > .d-tm-kbd` selector at `assets/dashboard-ticketmap.css:123`
  and any unnecessary reserved right padding).
  Rejected: giving the key back to the map, because the popup owns it by an earlier Owner
  decision.
- (8638) Companion laptop-hit closure rule: if `TestCompanionVrmPhase3MotionBrowser` still
  fails at the later laptop-hit rect-restoration check
  (`testdata/companion-vrm-phase3-motion.browser.cjs:356-375,392-429`) after the hidden-tab
  breakout fix, fix it here if it shares the same cause; if it has a different cause, record
  the evidence in the Result, leave the test red, file a follow-up bug ticket, move the
  allow-list entry to that follow-up ticket if `261226` has landed by then, and close Phase 1.
  Rejected: fixing any unrelated laptop-hit failure inside this ticket, because it would tie
  three small repairs to an unknown fault.
- (8664) Camera button on late desktop bridge install: re-run `shCamSync()` when `window`
  fires `werkschaft-update-ready` (matching `frontend/src/updates-popover.ts:309` and
  `desktop/ui/recovery.js:416`) AND on a one-time `DOMContentLoaded` sync (covering Electron
  hosts whose `init.update` is unset at `preload.cjs:211` and therefore do not emit
  `werkschaft-update-ready`), using a bind-once guard so late-installed
  `window.wsWindowCamera.onEvent` attaches at most once across initial evaluation,
  `DOMContentLoaded`, `werkschaft-update-ready`, and `ws-shell-route`. Verified in source that
  Tauri 0.54 (`testdata/tauri-0.54/update-bridge.js:32-33`) has no `capture.window.v1`
  capability, yet still counts for showing `#camera` in its disabled `unavailable` state
  (`dashboard-shell-controls.js:5,19`, `testdata/rail-navigation.browser.cjs:71`), and the
  Electron fallback path (`desktop/electron/preload.cjs:11-16,210-211,710-731`) counts for both
  availability and `wsWindowCamera` binding. Settled by the lead under standing low-risk
  autonomy.
- Compatibility tier: **T0** against `v0.56.2` (browser JS/CSS visual fixes only; cosmetic
  companion cap <= T1 respected; no MCP, HTTP, or store contract changes).

## Constraints

- No new colour value; use an existing token (`assets/ext-chat-drawer-mail.css:1-6`).
- `TestTicketMapDockBrowser` is adapted in
  `261227-chore-browser-test-stale-expectations-and-fixtures`, not here (it does not assert
  on the visual `/` hints, so the two tickets can proceed in parallel).
- Keep edited Wave 1/2 split JS/CSS fragments within the `<= 30,720 B` LF-only ceiling
  (`c6d48ecd00`, `1eca686f2c`, `4811751c7d`).
- New/modified test waits are condition-based (`ai-docs/manuals/testing.md`); use headless
  Playwright only on the Home Mac.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)

## Prior Decisions

- 261128-feat-ws-companion-visual-polish-and-metafiction-overlay (2026-11-28, Phases/Result): "document.hidden immediately aborts/recalls active bleed/roam to docked with zero lingering hit-box offset." — bearing: supports
- 66cc86c1d7 (2026-12-22, commit): "complete stage visibility leases and wake contracts (keeps speech while hidden; companion-visibility-lifecycle.test.cjs)." — bearing: constrains
- 4f427c8ab6 (2026-12-22, commit): "selected rooms/folders/mail rows use primary tint with readable normal ink." — bearing: supports
- 5fe702084a (2026-12-07, commit): "consolidate global command shortcut ownership; route bare / in ticket map to global command popup." — bearing: supports
- 5a399123e1 (2026-12-27, commit): "ready now carries a per-document docId; only a new or absent docId bumps. A repeat still calls shCamSync so the button recovers after a warm swap." — bearing: supports
- c6d48ecd00 (2026-12-24, commit): "Wave 2 mechanical T0 split keeps companion stage/layout fragments <= 30,720 B and LF-only (same ceiling on 1eca686f2c ticketmap and 4811751c7d mail CSS)." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | assets/dashboard-companion-stage-layout.js, assets/dashboard-companion-stage.js, assets/ext-chat-drawer-mail.css, assets/dashboard-ticketmap-ui.js, optional dead CSS cleanup in assets/dashboard-ticketmap.css, assets/dashboard-shell-controls.js |
| scope.surface | internal | browser dashboard JS/CSS visual and lifecycle fixes only; no MCP, HTTP, or store contract change |
| scope.new_public_symbol | no | reuses existing abortVrmBreakout, shCamSync, and existing CSS tokens |
| scope.new_type_contract | no | T0 browser UI/CSS fixes only |
| scope.test_surface | existing | companion_vrm_phase3_browser_test.go, testdata/companion-vrm-phase3-motion.browser.cjs, testdata/companion-visibility-lifecycle.test.cjs, ext_chat_drawer_browser_test.go, testdata/ext-chat-docking.browser.cjs, ticketmap_browser_test.go, rail_navigation_browser_test.go:92, testdata/rail-navigation.browser.cjs:38-44,71 |
| complexity.reuse_points | confirmed | abortVrmBreakout dashboard-companion-stage-layout-helpers.js:169-188 via signals.abortVrmBreakout dashboard-companion-stage.js:35-44; --em-read-ink ext-chat-drawer-mail.css:1-6; shCamSync dashboard-shell-controls.js:51-62,211-222; werkschaft-update-ready window listener pattern updates-popover.ts:309 |
| complexity.side_effect_risk | low | four independent localized UI fixes; abortVrmBreakout leaves dialogue intact; --em-read-ink override scopes to selected/hovered read mail row sender and date cell; removing two / hints leaves .d-tm-hc (#tmqc), .d-tm-scope, and shortcut handler intact; re-running shCamSync on werkschaft-update-ready is idempotent |
| risk.correctness | low | each fix restores a documented contract verified by existing browser/unit tests |
| risk.fit | low | zero coupling across the four fixes; dashboard-shell-controls.js is 12,295 B <= 30,720 B; TestRailNavigationBrowser assertion at :71 is unchanged (261227-chore-browser-test-stale-expectations-and-fixtures repairs only :70) |
| risk.test | low | covered by TestCompanionVrmPhase3MotionBrowser, companion-visibility-lifecycle.test.cjs, TestExtChatDockingBrowser, TestRailNavigationBrowser (desktop light and dark), and added DOM/unit checks for ticketmap slash hints and late desktop bridge sync |
| risk.security_or_contract | low | T0; visual/UI-only fixes respecting cosmetic companion <= T1 cap |

## Phases

### Phase 1: Repair the four faults

- Apply `(8632)` (companion hidden-tab roam abort keeping speech), `(8633)` (mail selected read
  row `--em-read-ink`), `(8634)` (remove ticketmap `/` hints), and `(8664)` (in
  `assets/dashboard-shell-controls.js:211-222`, listen on `window` for `werkschaft-update-ready`
  and add a one-time `DOMContentLoaded` sync when `doc.readyState === "loading"` to re-run
  `shCamSync()` and bind late-installed `window.wsWindowCamera.onEvent` at most once).

Verification (run Go commands from `agents-plugin-tool/`):

- Run targeted `go test -tags browser -run '^(TestCompanionVrmPhase3MotionBrowser|TestExtChatDockingBrowser|TestRailNavigationBrowser)$' ./internal/wsdashboard`
  with Playwright enabled (`WS_PLAYWRIGHT_MODULE` and `PLAYWRIGHT_BROWSERS_PATH` set,
  explicit `--- PASS`, no silent skips — note `TestRailNavigationBrowser` desktop light and dark
  must pass `:71`, and if `261227-chore-browser-test-stale-expectations-and-fixtures`'s `:70`
  `upbtn` order repair is not yet on base, verify `:71` or run on top of
  `261227-chore-browser-test-stale-expectations-and-fixtures`), plus
  `testdata/companion-visibility-lifecycle.test.cjs`
  (confirming speech is preserved while hidden). `TestExtChatDockingBrowser` verifies both
  `.em-cell-sender-name` and `.em-date-cell time` in light and dark themes on the hovered
  selected row (`.selected:hover`, the darker and stricter state; the CSS override covers
  both `.selected` and `.selected:hover`). If `TestCompanionVrmPhase3MotionBrowser` still
  fails later at the laptop-hit rect-restoration check
  (`testdata/companion-vrm-phase3-motion.browser.cjs:356-375,392-429`, observed as 0x0 in
  the lane log), apply Decision `(8638)`.
- Add a small automated DOM assertion in a pure-Node UI test (or `TestTicketMapBrowser`
  if green; do NOT place it in `TestTicketMapDockBrowser`, which is repaired in parallel
  by `261227-chore-browser-test-stale-expectations-and-fixtures`) confirming no `/` hint
  appears in `.d-tm-hc` (while `#tmqc` stays intact) or in `.d-tm-scope`, and confirm `/`
  still opens the global command popup in the ticket map. Also add a pure-Node unit test
  confirming: (a) `shCamSync` unhides `#camera` when `window.werkschaftDesktop` is installed
  after script evaluation and `window` dispatches `werkschaft-update-ready` (and on
  `DOMContentLoaded` when `init.update` is absent), and (b) late-installed
  `window.wsWindowCamera.onEvent` binds at most once even when `DOMContentLoaded`,
  `werkschaft-update-ready`, and `ws-shell-route` all fire.
- Allow-list cleanup (`261226-feat-browser-playwright-sweep-lane-and-skip-visibility`
  decision `(9369)`): if the browser sweep lane allow-list has landed before this ticket
  closes, remove entries for fixed tests (including `TestRailNavigationBrowser` if listed under
  this stem, and move `TestCompanionVrmPhase3MotionBrowser` to its follow-up ticket if left red
  for a different cause per `(8638)`; if the allow-list has not landed yet, note that in the
  Result).

### Result (3d0069179d) - 2026-12-27

All four faults repaired (T0, no new colour value).

- Companion (8632): `dashboard-companion-stage.js` recalls the roam on hide; speech stays.
- Mail (8633): selected read rows use `--em-read-ink` for sender and date. An open head row keeps its accent sender ink.
- Ticket map (8634): both `/` hints removed; input right padding 70->50 and docked 52->34.
- Camera (8664): `werkschaft-update-ready`, a `DOMContentLoaded` sync and `ws-shell-route` share one refresh that binds `onEvent` at most once.

Verification: `npm test` 5582 pass / 0 fail / 3 skipped; `npm run test:node` wsdashboard 2702 / 0 / 3 skipped, wswhiteboard 57 / 0; typecheck and build ok. Browser and Go guards: `TestExtChatDockingBrowser`, `TestRailNavigationBrowser`, `TestShellCameraShortcutContracts`, `TestScriptLineStartMetadata`, `TestCSSClassesDoNotCollideAcrossModules`, `TestJSTestwaitRatchet` PASS with no SKIP. Lite review plus medium performance review: clean, one Minor.

Left red, both also red with the assets of `84d443a31c`:

- `TestTicketMapBrowser` (`'/' focuses the search`): the stale assertion belongs to the sibling stale-expectations batch.
- `TestCompanionVrmPhase3MotionBrowser` (8638): the hidden-tab guard now passes. It still fails on a 503 from `GET /api/locks?history=0`. The laptop-hit rect check read 0x0 before on the old assets; with the fix it passed 5 of 6 runs. Both are filed in `261227-bug-companion-vrm-phase3-browser-locks-503`.

The sweep lane allow-list is not on this branch, so no entry was removed here.

Known gap: only that red browser test asserts the hidden-tab recall; no pure-Node test pins it.
