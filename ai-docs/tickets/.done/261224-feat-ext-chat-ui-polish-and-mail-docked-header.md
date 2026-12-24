---
title: "외부 채팅 UI 전면 개선 및 도킹 메일 헤더 정리(다국어·CSS 4분할·테스트 정비)"
related:
  261127-feat-ws-pluggable-chat-mail-client: base chat/mail plugin client contract
  261216-feat-ext-chat-mail-hub-multi-instance-docking: global docking chrome and card lifecycle
  261221-feat-ext-mail-frontend-ux-v3-unified-draft-tabs: mail UX v3 list and notice layout
  261224-refactor-split-dashboard-css-wave1: 3-way ext-chat-drawer CSS split baseline
  261216-epic-global-panel-drawer-docking: owns the shared global docking contract this ticket extends with an optional menu hook
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: bf203e4b45034bb2
sage-review-design-reviewed: bf203e4b45034bb2
completed: 2026-12-24
---

# External Chat UI Polish and Docked Mail Header Reconciliation

## Background

Iterative UI polish on the external Chat drawer/card (Rounds 1–2) and docked external Mail header (Round 3, handed off under `(6765)=a`) improved visual density, message readability, attachment ergonomics, desktop notifications, and docked card header clarity across both floating drawer and docked global card hosts.

After confirming `(7030)=b` and auditing a live docked HB Mail screenshot on `2026-12-24`, this ticket moves the polish stream into formal wrap-up: rebasing the existing local working branch (`impl/develop/fe-ext-chat-ui-polish`, which carries Rounds 1–3 edits) onto current `develop` (`86b6c5b7a072`, which split `ext-chat-drawer.css` into 3 ordered fragments and landed the Mail host remote-image proxy / inline `cid:` support), unifying docked error indicators and the docked card menu (`⋮`), adding optional T0 `SenderAvatarExtRef` projection, migrating all temporary inline bilingual strings into all 11 `wsi18n` locale tables, splitting chat room CSS into a 4th ordered fragment to stay under the per-file byte budget, updating affected browser test selectors, and completing full verification and independent review before merge.

**Working-branch state (2026-12-24)**: `impl/develop/fe-ext-chat-ui-polish` has no commits of its own; its tip `60517203a0` is an ancestor of `develop`. All Rounds 1–3 edits are uncommitted, including the untracked files `attachments.ts`, `composer.ts`, `notifications.ts`, `profiles.ts`, `local-text.ts`, `chat-ux.test.ts`, `notifications.test.ts` (all in `frontend/src/ext-chat/`) and `assets/lucide/icons/mail.svg`. They exist only in the worktree that has this branch checked out (find it with `git worktree list`). A fresh worktree of the branch does not contain them.

## Decisions

- **(102)–(105) Chat drawer layout and message timeline polish**: Keep compact responsive drawer/docked card layouts, unified latest-first room list with filter chips, bubble timeline layout with own-message visual distinction and 5-minute sender grouping, auto-growing Enter-to-send composer, and pinned bottom autoscroll.
- **(6563), (6568), (6672) Stage 1 chat live acceptance and date divider**: Preserve the accepted Stage 1 chat drawer behavior and calendar-day horizontal date divider.
- **(6765) Mail docked header reconciliation folded into this polish stream**:
  - Replace the outer docked `ext-mail` card kind icon (`file-text`) with the vendored Lucide `mail` envelope icon (`assets/lucide/icons/mail.svg`), keeping an idempotent runtime SVG `#l-mail` symbol fallback for un-rebuilt daemon binaries and updating `cards_test.go` to account for `docking.ts` icon usage.
  - Relocate docked sheet controls into the global card title bar (`.bc-hd .bc-acts .ec-dock-chrome`), hiding the duplicate inner `.ec-header` and `.bc-kind` label when docked.
  - Split Mail `folderError` and `listError` in `MailListModel` and surface active mail sync errors via `onSyncErrorChange` into an amber `"Sync issue"` header pill (`.ec-sync-issue`, click to retry, outranked by stopped/reauth plugin states) while calming `.em-mail-notice` styling.
- **(7030) Skip live-source preview and proceed directly to formal wrap-up**: Skip additional live-source preview iteration and move directly into ticketing, i18n migration, CSS reconciliation, browser test updates, full verification, independent review, and merge.
- **(7031) Reconcile top handle chip dot, controller load/sync errors, and amber header pill**:
  - Reflect active mail listing/folder errors and controller load/flush/sync errors on both the card/drawer amber `"Sync issue"` header pill (`.ec-sync-issue`, click retries) AND the top titlebar handle chip (`#tkhandles .ec-handle` in `hub.ts`, turning its dot amber/warning instead of green while `online` without reauth; stopped/error/rate-limited/reauth states keep precedence).
  - Route mail and controller sync/load retry failures into that amber header status without displaying a duplicate red `.ec-error` line beneath the header.
  - Keep a calm inline `.ec-error` notice only for non-online states or one-shot action errors (`openDM`, `revealMail`/`jump` `message_not_loaded`) where full selectable error text is needed without hover.
  - *Rejected*: Folding all action errors blindly into the header pill (hides selectable text for one-shot actions and non-online errors); leaving the top handle chip green dot and raw red `.ec-error` line unlinked.
- **(7032) Unify docked extension menu into the global card menu (`⋮`)**:
  - Add an optional client-only T0 menu-item hook between the global docking card menu (`cards-gallery-global.js` / `cards-unit.js`, `.bc-menu`) and docked `DockAdapter` / `controller.ts` so docked extension actions (rename, refresh, capabilities, account/workspace switch when more than one is available, desktop notifications toggle and turn-off for Chat only, and hold-to-confirm drawer removal) render as a top section inside the single `⋮` menu button, separated from card gallery actions.
  - Omit the separate `⋯` (`.ec-overflow`) button when docked so the single card title bar holds `[status dot/pill] [↗ float] [⋮ unified menu] [× close]`. Keep `⋯`, the workspace `select` and the Chat notification bell in floating drawer `.ec-header`. Refresh menu items dynamically on open and detach cleanly on undock/unmount.
  - *Rejected*: Keeping `⋯` and `⋮` side-by-side on the docked card bar; keeping two separate menus with only an icon swap.
- **(7033) Keep per-chat mute browser-local for desktop notification suppression**:
  - Store per-chat mute overrides in browser-local `localStorage` (`ws.extchat.notifications`, capped at 500 rooms, synced across tabs via `storage`) and suppress desktop notifications only.
  - *Rejected / deferred*: Daemon persistence via `PATCH /prefs` and excluding muted rooms from aggregate unread count badges (deferred out of scope; see `## Constraints`).
- **(7034) Add optional additive `SenderAvatarExtRef` projection on `wschat.Message` (T0)**:
  - Add `SenderAvatarExtRef string \`json:"sender_avatar_ext_ref,omitempty"\`` to `wschat.Message` (`agents-plugin-tool/internal/wschat/records.go`) and select `COALESCE(u.avatar_ext_ref, '') AS sender_avatar_ext_ref` in the `Store.Messages` timeline query of `agents-plugin-tool/internal/wschat/queries.go`, which already left-joins `chat_users u` (covered by unit test), reducing per-room user/org-tree hydration RPCs while keeping deterministic initials and frontend lazy profile hydration fallback intact.
  - *Rejected*: Leaving `wschat.Message` without `sender_avatar_ext_ref` and relying solely on per-room frontend directory hydration.
- **(7035) Add 4th ordered ext-chat CSS fragment (`ext-chat-drawer-room.css`)**:
  - It is the fourth fragment by count and sits second in cascade order: `ext-chat-drawer.css`, `ext-chat-drawer-room.css`, `ext-chat-drawer-mail.css`, `ext-chat-drawer-threads.css`.
  - Split chat room, bubble timeline, composer, attachment cards, and member detail CSS rules into `agents-plugin-tool/internal/wsdashboard/assets/ext-chat-drawer-room.css`, registered in `extChatDrawerStyleFiles` (`pages.go`, `pages_script_map.go`, `asset_source_test.go`, `testdata/asset-source.cjs`, `frontend/src/ext-chat/core.test.ts`), keeping all 4 fragments under 30,720 B (hard cap 35,840 B) with transparent assembled CSS output.
  - *Rejected*: Keeping all `.ec-*` rules in `ext-chat-drawer.css` (projected 37,387 B, exceeding the 35,840 B hard cap).
- **(7036) Migrate all temporary inline bilingual strings to 11-locale `wsi18n` tables**:
  - Migrate all 22 temporary `say(ko, en)` calls (17 source lines: 21 new strings plus 1 fallback for the existing `js.extchat.you` key) (across the new/updated ext-chat frontend modules `attachments.ts`, `chat-view.ts`, `composer.ts`, `controller.ts`, and `notifications.ts`) to `tr("js.extchat.*")` across all 11 locale files under `agents-plugin-tool/internal/wsi18n/tables/*.json`, reuse the existing `js.extchat.you` key, and remove the temporary `local-text.ts` helper before landing (the `(7038)` checkpoint commit may still contain it).
- **(7037) Ticket placement, T0 compatibility tier, and browser test selector updates**:
  - Standalone `feat` ticket (`261224-feat-ext-chat-ui-polish-and-mail-docked-header`), compatibility tier **T0 transparent** (no MCP tool, `/mcp` hello, shared store DDL, tracker event, or config/rsrc manifest changes; `sender_avatar_ext_ref` is additive `omitempty` JSON and the docked menu hook is client-only).
  - Update affected browser test selectors in `agents-plugin-tool/internal/wsdashboard/testdata/ext-chat-docking.browser.cjs` and `ext-chat-drawer.browser.cjs` to match the relocated `.ec-dock-chrome` controls, hidden docked `.ec-title`, unified docked `⋮` menu, `.ec-image-card`/`.ec-image-thumb`, `.ec-bubble` quote nesting, and `role="switch"` / `aria-checked` room preference controls.
- **(7038) Finalize on existing local working branch (`impl/develop/fe-ext-chat-ui-polish`)**:
  - Rebase and complete the existing working branch holding Rounds 1–3 edits rather than discarding it to re-implement from scratch. Work in the worktree that holds the uncommitted edits, and commit them there as a checkpoint before the rebase or any handoff. Stage the modified and untracked source files by explicit path and leave visual captures out. Coordinate duplicate-dispatch prevention at promotion, and land via Verified RTM after full verification and independent review.

- **(7039) Keep docked extension menu items reachable when card gallery actions are unavailable** (grounding, technical):
  - Show the `⋮` button and its extension section whenever the docked adapter supplies items, even when `cardMenuItems()` has no gallery actions (`globalWritable` false or `managedRemovalBlocked`).
  - *Rejected*: Gating extension items behind the gallery write check, because omitting `⋯` per `(7032)` would leave refresh and workspace switching unreachable.
- **(7040) Preserve hold-to-confirm for "Remove drawer" in the unified menu** (grounding, technical):
  - The hook must support the existing `holdButton` behavior for the destructive drawer removal, and keep it distinct from the gallery's card "Remove" action.
  - *Rejected*: Mapping it to a plain click item, because the current `⋯` menu requires a hold and the card menu runs items on click.
- **(7041) Keep the last known sync issue until the next successful load** (design review, technical):
  - The handle's amber state survives `sleep()` and closing the drawer, and each error source (controller load/sync, mail folders, mail list) clears only when that same source next succeeds. The dot stays amber while any source is failing. Include it in the `renderHandles` row signature in `hub.ts` so the dot repaints when it changes.
  - *Rejected*: Clearing it with the controller's error text on `sleep()`, because the dot would turn green while the sync problem persists.
- **(7042) Mirror the dashboard's existing notification delivery rules** (design review, technical):
  - Follow `notifDeliver` in `internal/wsdashboard/assets/dashboard-notifications.js`: use the native shell first, use the browser `Notification` only when the shell is missing, refuses or fails, never use both, and show nothing in a secondary Werkschaft window (`window.werkschaftSecondary`, which the working branch's `notifications.ts` does not check yet). Only when the native shell is unavailable does denied browser permission leave notifications off and show a toast; it never blocks native delivery.
  - *Rejected*: Calling the browser `Notification` directly, because it bypasses the native shell and can show duplicates.

## Constraints

- **Implementation Conventions**:
  - Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
  - Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
  - Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
  - Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
  - Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
  - Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`)
  - Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`)
- **Out of scope (deferred per `(7033)`)**: Daemon-side persistence of per-chat mute via `PATCH /prefs` (`internal/wschat/prefs.go`) and excluding muted rooms from aggregate unread count badges or the Unread room filter.
- **Compatibility tier**: T0 transparent (old binaries ignore optional `sender_avatar_ext_ref` and serve their own embedded assets cleanly; no MCP, `/mcp` hello, SQLite schema DDL, tracker event, or config/rsrc manifest changes).
- **CSS asset byte budget**: Every fragment in `extChatDrawerStyleFiles` (`ext-chat-drawer.css`, `ext-chat-drawer-room.css`, `ext-chat-drawer-mail.css`, `ext-chat-drawer-threads.css`) must stay under 35,840 B (targeting <= 30,720 B). No test enforces this cap, so check it with `wc -c`. The assembled CSS must pass `TestDashboardAssetSourceAssembly`, `TestDashboardAssetSourceAssemblyIncludesExtChatAndFrameCSS`, and `TestCSSInfiniteAnimationBudget`.
- **i18n parity**: Zero `local-text.ts` or inline bilingual UI string helpers in production sources; all new `js.extchat.*` keys present across all 11 locale files under `agents-plugin-tool/internal/wsi18n/tables/*.json` (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`) with matching placeholders and passing `internal/wsi18n` parity tests.
- **Unified test wait criteria**: Every new or modified Go/JS/TS/Playwright test must obey `ai-docs/manuals/testing.md` and `ai-docs/manuals/frontend-authoring.md` (no fixed `waitForTimeout` sleeps, no per-test timeout literals, no raw `time.Sleep`, passing `TestTestwaitRatchet`, `TestJSTestwaitRatchet`, and `TestWindowsTestStaticGuards`).
- **Frontend verification policy**: Run fast quantitative gates (`node frontend/build.mjs --install`, `npm run --prefix frontend verify`, `python3 scripts/generate-package-assets.py --check`, `internal/frontendcontract`, targeted untagged Go tests) and targeted `-tags browser -run` coverage for `ext-chat` / `ext-mail` browser specs rather than unfiltered broad browser suites.
- **No temporary capture files**: Keep visual capture artifacts untracked/excluded from commits.

## Prior Decisions

- 4811751c7d40 (2026-12-24, commit): "Owner-authorized Wave 1 Batch 2B mechanical refactor ((6927)=a, (6928)=a) with T0 transparent served-byte parity" — bearing: supports
- 0602ff70bc62 (2026-12-22, commit): "one EventSource and one #ecdrawer per document; WsExtChat.close() stays synchronous for the rail and shell bridge" — bearing: constrains
- 0602ff70bc62 (2026-12-22, commit): "A card is identified by the drawer's domain and drawer_id, never by the current tab or capabilities" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | frontend/src/ext-chat, internal/wsdashboard, internal/wschat, internal/wsi18n/tables |
| scope.surface | cross-module | DockAdapter in frontend/src/lib/global-docking-contract.ts, cardMenuItems, wschat.Message |
| scope.new_public_symbol | yes | exported Go field Message.SenderAvatarExtRef; absent in internal/wschat/records.go#L67-L100 |
| scope.new_type_contract | yes | optional sender_avatar_ext_ref JSON field and optional DockAdapter menu-item member |
| scope.test_surface | new-files | chat-ux.test.ts and notifications.test.ts, plus existing hub, core, mail-view, display_fields and browser specs |
| complexity.reuse_points | confirmed | DockAdapter, makeCardMenuButton, openCardMenu, holdButton, extChatDrawerStyleFiles, chat_users join in Store.Messages |
| complexity.side_effect_risk | moderate | the menu hook changes the shared card menu used by all global and session cards |
| risk.correctness | moderate | sync-error precedence, menu cleanup on undock and autoscroll are stateful |
| risk.fit | moderate | working branch predates the 3-way CSS split and must be rebased onto develop |
| risk.test | moderate | browser selectors in ext-chat-docking and ext-chat-drawer specs target the old DOM |
| risk.security_or_contract | low | additive omitempty JSON and client-only hook; no MCP, hello, DDL, tracker event or manifest change |

## Phases

### Phase 1: Rebase, Docked Header/Menu/Error Unification, Avatar Projection, i18n, CSS 4-Way Split, and Test Wrap-up

Reconcile the Round 1–3 External Chat UI polish and Docked Mail header polish onto current `develop` (`86b6c5b7a072`+), complete all settled UX/backend/i18n/CSS refinements (`(7031)`–`(7042)`), and pass all verification and review gates.

**Scope**:
1. **Chat UI Polish (Rounds 1–2, introducing new TS modules `attachments.ts`, `composer.ts`, `notifications.ts`, `profiles.ts` and tests `chat-ux.test.ts`, `notifications.test.ts`)**:
   - Bubble timeline layout (`ec-bubble-line` / `ec-bubble-stack` / `ec-bubble` / `ec-message-time`), own-message visual distinction (`sender_is_self` grouping & `js.extchat.you` label), and preserved calendar-day date dividers.
   - Room header identity, `role="switch"` / `aria-checked` agent permission controls, browser-local per-chat mute button (desktop notification suppression only per `(7033)`), members panel with count badge, room icon marks (`pin`, `bell-off`), and responsive `@container ec-room` breakpoints (`560px`, `440px`).
   - Extracted auto-growing Enter-to-send `Composer` (`composer.ts`) with Shift+Enter / multiline paste expansion, revert button, IME guard, and clipboard/drag-and-drop attachment support (`attachments.ts`) with `.ec-image-card`/`.ec-image-thumb`/`.ec-file-card` and download/unavailable states.
   - Pinned bottom autoscroll (`nearBottom`, `ResizeObserver`, image `load` handling), lazy sender/peer profile hydration (`profiles.ts`), and desktop notifications with header bell toggle and cross-tab `localStorage` sync (`notifications.ts`, `hub.ts`), delivered per `(7042)`.
2. **Docked Mail & Chat Header, Error Status, and Unified Menu (`(6765)`, `(7031)`, `(7032)`)**:
   - Relocate docked header controls into `.bc-hd .bc-acts .ec-dock-chrome`, hiding duplicate docked `.ec-header` and `.bc-kind`. The chrome then sits outside `DockHandle.root`, so remove it explicitly on undock, rollback, sleep and unmount. Keep the focused `.ec-float` button in place during a move, because the docking core cancels a move whose focus changes.
   - Switch docked `ext-mail` card icon to vendored Lucide `assets/lucide/icons/mail.svg` with idempotent runtime `#l-mail` fallback in `docking.ts` and updated `cards_test.go` icon usage scan.
   - Unify docked extension menu actions into the global card `⋮` menu (`cards-gallery-global.js` `cardMenuItems` / `cards-unit.js` `openCardMenu` + the `DockAdapter` contract in `frontend/src/lib/global-docking-contract.ts` + `docking.ts` / `controller.ts`, per `(7032)`, `(7039)`, `(7040)`) via a client-only optional menu-item hook so docked cards show a single `⋮` menu button (omitting `⋯` when docked, preserving `⋯` in floating drawer mode, refreshing items on open and cleaning up on undock/unmount). The workspace switch is a header `select` today, so docked mode moves it into the menu. Recompute `⋮` visibility on attach, detach and item availability changes, because `buildGlobalCardShell` sets `menuBtn.hidden` before the adapter mounts.
   - Surface active mail listing/folder errors (`folderError`/`listError` split in `mail-list-model.ts`, `onSyncErrorChange` in `mail-view.ts`) and controller load/flush/sync errors on both the amber `.ec-sync-issue` header pill (click retries) and the top titlebar handle chip (`#tkhandles .ec-handle` in `hub.ts`, amber warning dot when online without reauth; stopped/error/rate-limited/reauth keep precedence; lifetime per `(7041)`) without showing a duplicate red `.ec-error` line beneath the header. Keep calm inline `.ec-error` only for non-online states or one-shot action errors (`openDM`, `revealMail`/`jump` `message_not_loaded`). Keep `.em-mail-notice` calm styling.
3. **Go `SenderAvatarExtRef` Projection (`(7034)`)**:
   - Add optional `SenderAvatarExtRef string \`json:"sender_avatar_ext_ref,omitempty"\`` to `wschat.Message` (`agents-plugin-tool/internal/wschat/records.go`) and project `COALESCE(u.avatar_ext_ref, '') AS sender_avatar_ext_ref` in the `Store.Messages` query of `agents-plugin-tool/internal/wschat/queries.go`, extending `TestDrawerDisplayFields` in `internal/wschat/display_fields_test.go`. Other `Message` readers (`findMessage`, search, `agent_queries.go`) do not project sender avatars today and stay unchanged.
4. **Checkpoint, Rebase, 4-Way CSS Split (`(7035)`), 11-Locale i18n Migration (`(7036)`), and Test Updates (`(7037)`)**:
   - Commit the uncommitted Rounds 1–3 edits as a checkpoint in their worktree per `(7038)`, then rebase onto current `develop` (`86b6c5b7a072`+), preserving `mail-images.ts` / `mail-html-frame.ts` host remote-image proxy & inline `cid:` support and `mail-view.test.ts` updates.
   - Introduce `agents-plugin-tool/internal/wsdashboard/assets/ext-chat-drawer-room.css` as the 4th fragment, second in order, in `extChatDrawerStyleFiles` (`pages.go` including its explicit `//go:embed` list, `pages_script_map.go`, `asset_source_test.go`, `testdata/asset-source.cjs`, `frontend/src/ext-chat/core.test.ts`), keeping all 4 fragments under 30,720 B (hard cap 35,840 B) and routing `.em-mail-notice` edits into `ext-chat-drawer-mail.css`.
   - Migrate all 22 temporary `say(ko, en)` calls (17 source lines) into `js.extchat.*` across all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/*.json`, reuse existing `js.extchat.you`, and delete temporary `local-text.ts`.
   - Update affected browser test selectors in `ext-chat-docking.browser.cjs` (lines covering hidden docked `.ec-title`, `.ec-float` inside `.bc-hd .bc-acts .ec-dock-chrome`, and unified docked `⋮` menu) and `ext-chat-drawer.browser.cjs` (`.ec-image-card`/`.ec-image-thumb`, `.ec-bubble` quote nesting, `role="switch"` / `aria-checked`), plus unit tests for the new top-handle amber dot, controller sync-error routing, and docked unified `⋮` menu.

**Verification** (run from `agents-plugin-tool/`):
- `node frontend/build.mjs --install` and `npm run --prefix frontend verify` (typecheck, lint, full frontend unit suite including `ext-chat`, `chat-ux`, `notifications`, `mail-view`, `hub`, and `core` tests).
- `python3 scripts/generate-package-assets.py --check`.
- `wc -c internal/wsdashboard/assets/ext-chat-drawer*.css`: every fragment < 35,840 B, target <= 30,720 B.
- Targeted Go unit & static-guard suites: `./internal/frontendcontract/...` (`TestJSTestwaitRatchet`), `./internal/wstestutil/...` (`TestTestwaitRatchet`, `TestWindowsTestStaticGuards`), `./internal/wsi18n/...`, `./internal/wschat/...`, and `./internal/wsdashboard` (including `TestCards*`, `TestDashboardAssetSourceAssembly*`, `TestCSSInfiniteAnimationBudget`).
- Unit coverage for the unified docked menu: extension items with `globalWritable` false (including on initial mount), hold-to-confirm drawer removal, and menu item and chrome cleanup after undock, rollback, sleep and unmount.
- Unit coverage for `(7031)` and `(7041)`: controller sync-error routing, amber handle dot and state precedence, the dot persisting after the drawer closes until a successful load, and one source's success not clearing another source's error.
- Unit coverage for `(7042)`: native delivery, browser fallback, secondary-window suppression, denied permission without a native shell, and native delivery while browser permission is denied.
- `local-text.ts` is absent, and `grep -rnE "local-text|(^|[^.[:alnum:]_])say\(['\"]" frontend/src/ext-chat --include='*.ts' --exclude='*.test.ts'` returns nothing.
- Targeted Chromium browser tests: `-tags browser -run 'TestExtChatDockingBrowser|TestExtChatDrawerBrowser|TestExtMailUXBrowser' ./internal/wsdashboard`.

### Result (8db44cc807) - 2026-12-24

Phase 1 is complete on `impl/develop/pouch-other-cake`, renamed from `impl/develop/fe-ext-chat-ui-polish` by the implementation router. The candidate is `a84f62193a..8db44cc807`.

**What landed**
- `(7038)`, `(7035)`: the earlier chat polish is rebased onto `develop`, and the room rules live in `ext-chat-drawer-room.css` (`b2b28d4d34`).
- `(7032)`, `(7039)`, `(7040)`: docked chat and mail put their actions in the card's `⋮` menu through an optional, client-only `DockAdapter.menu` hook. The docked bar holds only the status and Float. The floating drawer keeps its own `⋯`, workspace select and bell (`25e21e685a`, `babb0a0af3`, `02b52ff900`).
- `(7031)`, `(7041)`: runtime, folder and list errors are kept per source. They show as the amber pill and handle dot, survive closing the drawer, and clear only when the same source succeeds (`02b52ff900`).
- `(7033)`, `(7042)`: per-chat mute stays in the browser. Notices use the native shell first and the browser only as a fallback, and secondary desktop windows stay silent (`3bb2ca8384`).
- `(7034)`: timeline messages carry an optional `sender_avatar_ext_ref` (`823ef5ccec`).
- `(7036)`: 21 new `js.extchat.*` keys in all 11 tables replace the temporary helper, and `local-text.ts` is gone (`ae701c0335`).
- `(7037)`: the browser specs follow the new markup, and the docking spec covers the docked bar, menu order, hold-to-confirm, Float focus and cleanup after undocking (`74f4a68343`).
- Review repairs (`8db44cc807`): a notice from another workspace now opens the room it names, and a timeline render no longer formats a time for every loaded row.

**Verification**
- At `8db44cc807`: frontend build, package asset check and `npm run --prefix frontend verify` pass. So do the `frontendcontract` and `wstestutil` suites, the targeted `wsdashboard` asset and card tests, and Chromium `TestExtChatDockingBrowser`, `TestExtChatDrawerBrowser` and `TestExtMailUXBrowser`.
- At `74f4a68343`: `go vet` and the untagged `wsi18n`, `wschat` and full `wsdashboard` suites pass. The repair changed no Go code, translation table or gallery script.
- The new regression tests for both repairs fail when the fixes are undone.
- CSS fragments are between 17,752 and 23,060 B before a later one-line comment edit in the room fragment, all under the 30,720 B target. The `say()` check returns nothing.
- Warnings: two existing esbuild size warnings, for `gallery-scenery.mjs` and `remote-chat.mjs`.
- Not run: the unfiltered browser suites, by project policy.

**Review**
- `full`, two rounds. Round 1 covered `a84f62193a..74f4a68343`: fit and test were clean, and correctness and performance each found one Important issue. Round 2 confirmed both repairs and recorded clean correctness and performance receipts for `a84f62193a..8db44cc807`.

**Known Minor items, not fixed**
- Clicking the amber status outside the Mail tab cannot clear a folder or list issue until Mail is shown again. If the mail capability disappears meanwhile, that issue stays until the page reloads.
- If a notice is clicked while a drawer is recovering from a failed load, its room can open late, on the next event.
- A room missing from the cached room list is looked up again for every notice check, a photo that fails to load is requested again on each row rebuild, and the room list is redrawn after every message load.
- AVIF and BMP pictures count as previewable but download instead of opening. The card menu closes when the timeline scrolls.
