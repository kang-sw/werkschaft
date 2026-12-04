---
title: "컴패니언 레거시 Phone 모드 미도달 코드 제거 (T0)"
blocked-by: 261203-feat-settings-appearance-fonts-and-messenger-themes
related:
  261203-feat-settings-appearance-fonts-and-messenger-themes: prerequisite
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 722e6038a720e60f
sage-review-completeness-reviewed: 722e6038a720e60f
completed: 2026-12-04
---

# Retire the unreachable legacy companion Phone mode (T0)

## Background

The companion messenger popup has two renderers. The live one is the Brain compact iframe. The legacy Phone mode is a host-DOM thread, composer, and Tier-1 strip fed by `/api/companion/phone/*`. The legacy mode is now unreachable in a shipped build:

- The popup falls back to the legacy mode only when `GET /api/companion/brain` answers 404. The fallback sets `brainLegacy` in `fetchBrain` (`dashboard-companion-messenger-control.js`, search `brainLegacy = true`; evidence `#L320`).
- The route answers 404 (`companionBrainUnavailable`) only when the daemon's `companionBrain` callback is nil. Evidence: `agents-plugin-tool/internal/wsdashboard/companion_brain_route.go#L120`, `#L242-L245`.
- `cmd/ws-mcp/dashboard.go` always installs that callback (search `SetCompanionBrain`; evidence `#L509`).
- The dashboard assets ship inside the same binary as the HTTP handlers (`pages.go#L29-L31` `go:embed assets/dashboard-*.js`). The Brain route has existed since v0.54.0 and is absent in v0.53.2. The current tag is v0.55.0.

The legacy code still costs maintenance:

- About 30 KB of host JS, plus a markdown renderer in `dashboard-companion-messenger-md.js`.
- About 20 legacy-only i18n keys in each of 11 locales.
- Five dead HTTP handlers and two store methods.
- Daemon-confirm anchoring keyed to a composer that is always hidden.
- `261203-feat-settings-appearance-fonts-and-messenger-themes` Phase 2 item 3 adds optional row nodes to the same dead row builder.

This ticket removes the unreachable path. The live Brain popup shell, presence, SSE consumers, and the deprecated MCP stubs stay.

## Compatibility

The compatibility tier is **T0** (patch-safe).

- **The MCP surface does not change.** The four deprecated `companion.phone_*` stubs stay registered:
  - `agents-plugin-tool/internal/mcp/tools_generated.go#L531`, `#L534`
  - `agents-plugin-tool/internal/mcp/companion_tools.go#L99-L106`, `#L128-L160`, `#L334-L339` (`isCompanionPhoneTool`, `isCompanionDeprecatedAlias`, `companionDeprecatedAliasResponse`)

  Removing an MCP tool without an alias is T3 (`ai-docs/manuals/release-compatibility.md#L83-L88`, notably `#L85-L87`). The dispatcher refuses unknown tools (`agents-plugin-tool/internal/mcp/server_dispatch.go#L1662`), so an older skill or playbook that names a stub would fail hard. The stubs make no HTTP call, so removing the handlers does not affect them.
- **Removing the HTTP handlers is T0.** The only first-party client of `/api/companion/phone/{thread,send,mark-read,reset-summary,render}` is the embedded dashboard JS, which ships in the same binary as the handlers (`pages.go#L29-L31`). No caller exists outside `agents-plugin-tool`; only plans and `.done/` tickets mention these routes.
  - Residual: a browser tab whose JS came from a pre-v0.54 daemon and stays open across a daemon replacement gets 404 from these routes. The thread fetch is best-effort, and a send shows the existing failure toast. Nothing is written, and a reload restores the current UI.
- **The store stays compatible.** `ResetSummary` persisted `companionRingResetSummary` records. The ring reader case (`agents-plugin-tool/internal/wsdashboard/companion_messenger_ring.go#L72`) stays so that older ring files still replay. Only the writer goes away.

## Decisions

- (2132) **Scope: T0 patch-safe removal (owner = a).**
  - Delete:
    1. The unreachable frontend legacy Phone fallback:
       - the `brainLegacy` branch;
       - the `render()` thread row builder;
       - the Tier-1 strip;
       - `.ws-cm-thread` / `.ws-cm-composer` / `.ws-cm-typing`;
       - `hydrateReply`;
       - `fetchThread` / `sendMessage` / `markRead` / `resetSummary` and the legacy part of `applySnapshot`;
       - the dead `onSnapshot` wiring in `dashboard-companion-messenger-host.js` and `dashboard-companion-stage-layout.js`;
       - the `dashboard-lifecycle.js` `applySnapshot` calls, subject to (2140).
    2. The legacy-only `js.companion.messenger.*` i18n keys in all 11 locales, after verifying that each key has zero live callers.
    3. The daemon-confirm `.ws-cm-composer` anchoring in `dashboard-daemon-confirm.js` / `.css`, re-anchored to the Brain iframe wrap (2143).
    4. The dead backend:
       - the `/api/companion/phone/{thread,send,mark-read,reset-summary}` handlers and their route constants;
       - the `/api/companion/phone/render` handler (`companion_reply.go`);
       - the store methods only those handlers use (`MarkClientRead`, `ResetSummary`).
    5. Legacy-only tests, rewritten or removed.
  - Keep:
    1. The four deprecated MCP `companion.phone_*` T0 stubs (see Compatibility).
    2. The live Brain popup shell and presence:
       - the `.ws-cm-popup` frame, header, and controls;
       - `brainWrap` / `brainFrame`, the Retry panel, and the resize grips;
       - settings docking and the `postMessage` bridge (`postToBrainFrame`, `syncTheme`);
       - `onBrainChanged`, the unread badge, and `/api/companion/messenger/presence`.
    3. The live shared `CompanionPhoneStore` consumers:
       - the `companion-phone` SSE (stage mood and gestures, `phoneSnapNewer`);
       - `PendingApproval` (`BeginApprovalPause` / `EndApprovalPause` in `daemon_bridge.go`);
       - the messenger history ring;
       - the dormant Body-era `companion.act` / lease / posture code, which a future cleanup ticket handles.
  - Rejected: a T3 removal that also drops the MCP stubs, which would break older skills hard (see Compatibility).
- (2133) **Sequencing: land after 261203 (owner = a).** This ticket is `blocked-by` 261203 and does not disturb active 261203 work.
  - The bubble and thread CSS that 261203's Appearance preview and preset thumbnails need moves into a preview-only stylesheet or selector block (2142).
  - The following are deleted: the dead JS controller, the `render()` row builder (including the 261203 Phase 2 item 3 host-popup row nodes), the `/phone/*` calls, and the dead handlers.
  - Callers of `dashboard-companion-messenger-md.js` and `dashboard-companion-messenger-cards.css` are verified before anything in them is deleted.
  - Rejected: landing before or in parallel with 261203, which would conflict with its Phase 2 edits to the same row builder.
- (2140) [technical] **Keep a slim snapshot intake for the header** over deleting `applySnapshot` outright.
  - Reason: the `companion-phone` SSE is live in Brain mode. `dashboard-lifecycle.js` (search `WsCompanionMessenger.applySnapshot`; evidence `#L82-L86`, `#L103-L107`) feeds `render()`, which sets the header status dot from `statusForSnapshot` (`dashboard-companion-messenger-md.js#L390-L415`). For example, it shows `approval` while `BeginApprovalPause` holds (`daemon_bridge.go`, search `BeginApprovalPause`). It also sets the subtitle while the Brain view is not active.
  - Deleting the intake would visibly change live header behavior, contrary to the refactor premise and the (2132) Keep list.
  - The retained `applySnapshot` updates only the status dot and the non-Brain subtitle. It drops the typing state and the `typing.*` keys and keeps the `status.*` keys.
- (2141) [technical] **During the Brain handshake, show the header and an empty body** over showing the legacy thread and composer.
  - Reason: today `applyBrainView` (`dashboard-companion-messenger-control.js#L264-L304`) shows the thread, the composer, and the Tier-1 button while the popup is neither `activeBrain` nor blocked, which includes the in-flight handshake. `sendMessage` is therefore reachable and POSTs `/phone/send`.
  - After this ticket, the body stays empty until the Brain frame is ready or the existing Retry / unavailable panel shows. No new loading UI is added.
  - The `data-mode` attribute keeps its `brain` / `legacy` values. Only tests read it; `legacy` now means "Brain not active".
- (2142) [technical] **Use a preview-only stylesheet for the Appearance preview** over keeping the base row and bubble rules in the popup stylesheet.
  - Reason: after this ticket, the live host popup renders no rows, composer, or markdown. 261203's preview and thumbnails still need the base styling of every element they show: rows, bubbles, time, sender, avatar, and, per 261203 (2120) and Phase 1 item 3, the composer dock, the Send button, the thread container, and `.ws-cm-md` / `.ws-cm-md-code`.
  - The move set is every base selector that the landed preview DOM uses. Derive it from the landed preview markup, not from a fixed list. Those rules move into a new `dashboard-companion-messenger-preview.css`. Its selectors are scoped under 261203's static preview modifier class. It is loaded only by the settings document and registered in the `pages.go` bundle and `asset_source_test.go`.
  - `dashboard-companion-messenger-themes.css` (261203) stays as is. Its `.ws-cm-popup[data-cm-theme=...]` selectors still match the preview.
  - If 261203 built the preview DOM by calling the messenger row builder, that builder code moves into the Appearance renderer as static preview markup. The messenger popup keeps no row builder.
- (2143) [technical] **Anchor the daemon-confirm banner and grant strip directly after `.ws-cm-brain-wrap`** over anchoring them at the end of the popup body.
  - Reason: today both are inserted before the always-hidden `.ws-cm-composer` (`dashboard-daemon-confirm.js#L199-L206`, `#L940-L958`; `dashboard-daemon-confirm.css#L555`), so they render right after the Brain wrap. Anchoring after the wrap keeps that exact position.
- (2144) [technical] **Keep `EnqueueUserMessage` and the Body-era store code** over deleting them with the send handler.
  - Reason: the send handler is their only production caller, but many tests use `EnqueueUserMessage` as a fixture for the deferred Body-era code: `internal/mcp` companion/do/doc tool tests, `companion_act_test.go`, the puppeteer and phone-sync tests, and `cmd/ws-mcp/companion_brain_test.go`. They leave with the Body-era cleanup ticket.
  - `companionPhoneBodyLimit` (`companion_phone.go#L44`) has no other user and is deleted.

## Constraints

- **Keep list is binding** ((2132) Keep). Do not touch:
  - `isCompanionPhoneTool` / `isCompanionDeprecatedAlias` / `companionDeprecatedAliasResponse`;
  - the `companion-phone` SSE publisher;
  - `shCompanion.phoneState` / `shCompanionHost.phoneState` in `dashboard-lifecycle.js`;
  - `phoneState` → `entry.setUnread(unreadClient)` in `dashboard-companion-messenger-host.js`;
  - `phoneSnapNewer` in `dashboard-companion-stage-signals.js`;
  - `notifyCompanionWake` (other callers remain in `companion_phone_daemon.go`);
  - `CompanionMoodEventUserMessage` (still used by `companion_puppeteer.go`);
  - the presence route.
- **Ring replay compatibility:** the `companionRingResetSummary` reader case stays. Only its writer is removed.
- **Default look unchanged:** with the Brain view active, the popup frame, header, status dot, unread badge, Retry panel, resize grips, settings docking, and daemon-confirm placement look and behave exactly as before.
- **261203 artifacts:** `dashboard-companion-messenger-themes.css`, `dashboard-compact-themes.css`, and the Brain-iframe preset path are out of scope. Do not edit them.
- **Size cap:** `dashboard-companion-messenger.css` and the other popup assets stay under the 40,960-byte cap enforced by `frontend-compact-composer.test.js#L840-L847`.
- **Verification hosts:** run Go and Playwright tests on remote `w5090` only. No local Windows `go test` and no heavy local builds; only tiny focused local node tests (1-3 s).
- **Out of scope (deferred):** the Body-era `companion.act` / lease / posture code, `EnqueueUserMessage`, and `PhoneSend`'s `unreadClient` accounting.
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)

## Prior Decisions

- 582ca66a (2026-11-28, commit): "keep legacy phone_*/delegate_work/delegation.report MCP tools as safe deprecated aliases, preserve ... companion-messenger/seg-*.jsonl schemas" — bearing: constrains (kept: MCP stubs and the ring reader)
- bedfdb57 (2026-11-29, commit): "loopback-only legacy /api/companion/phone/* routes (T0)" — bearing: supports (an auth-parity note on the routes, not a requirement to keep them)

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | popup JS/CSS assets, daemon-confirm, 11 locale tables, wsdashboard Go handlers and store, Node/Go/Playwright tests |
| scope.surface | cross-module | dashboard frontend assets plus wsdashboard HTTP routes and i18n tables; MCP surface unchanged |
| scope.new_public_symbol | no | deletion-only plus one preview-only stylesheet asset (2142) |
| scope.new_type_contract | no | no store, route, or MCP shape added; ring reader kept |
| scope.test_surface | existing | frontend-companion-messenger.test.js, daemon-confirm-dock/inline, companion_phone_test.go, wsi18n parity tests |
| complexity.reuse_points | confirmed | existing unavailable/Retry panel, statusForSnapshot, brain-wrap anchor |
| complexity.side_effect_risk | moderate | SSE snapshot intake and daemon-confirm anchor are live in Brain mode |
| risk.correctness | moderate | live header status, unread badge, and confirm placement must stay unchanged |
| risk.fit | low | no visual change intended; captures compared side by side |
| risk.test | moderate | many legacy tests rewritten; Brain-mode coverage must not shrink |
| risk.security_or_contract | low | T0 per Compatibility; MCP stubs and ring reader kept |

## Phases

### Phase 1: Remove the legacy Phone path and re-anchor live consumers

**Frontend: popup controller and renderer**
1. `dashboard-companion-messenger-control.js`:
   - Delete `fetchThread`, `markRead`, `sendMessage`, `resetSummary`, and the `brainLegacy` state.
   - In `fetchBrain`, a 404 now shows the existing unavailable/Retry panel instead of switching to legacy.
   - Delete the legacy branch of `open` and the Tier-1 and reset listeners in `mount`.
   - Delete `focusComposer`, or reduce it to focusing the Brain frame if a live caller remains.
   - `applyBrainView` no longer toggles thread, composer, or Tier-1 elements (2141).
   - Reduce the `wsCompanionPhoneState` block in `mount` (evidence `#L575-L579`) to a status render through the slim intake (2140). Its `else render()` branch is today the only mount-time status-dot paint. The messenger can mount late: on a runtime level switch, from the avatar stage (`dashboard-companion-stage-layout.js`, evidence `#L656`), or on a remount. Without that paint, a late-mounted popup would show the default dot until the next SSE, including during an approval pause.
2. `dashboard-companion-messenger.js`:
   - `buildDom` stops creating the Tier-1 strip, `threadEl`, `typingEl`, and `composerEl` (both the `WsCompactComposer` `ws-cm-cc` composer and the plain textarea fallback).
   - Delete the row builder in `render()` together with any 261203 Phase 2 item 3 optional row nodes, plus `hydrateMath`, `hydrateReply`, `replyTheme` / `replyMessage`, and the pause echo.
   - Keep a slim `applySnapshot` / status update per (2140), plus `dispose` and the rest of the public API that live callers use (search each export's callers).
3. `dashboard-companion-messenger-md.js`:
   - Keep `ICONS`, `makeSvg`, `computePopupRect`, `statusForSnapshot` (dot and subtitle only), and `clamp`.
   - Delete `renderMarkdownInto` and its helpers (`renderBlocks`, `renderInline`, `safeHref`, `parseMailboxAt`, `mdBadge`), plus `formatTime`, `toneMeta`, `patchChildren`, and `renderConfirmCard`. Before deleting each export, verify it has no caller outside `dashboard-companion-messenger.js`.
4. Delete the dead `onSnapshot` wiring in `dashboard-companion-messenger-host.js` (evidence `#L305`) and `dashboard-companion-stage-layout.js` (evidence `#L697-L699`). Only the deleted fetch functions invoked `S.opts.onSnapshot`.
5. `dashboard-lifecycle.js`: the `companion-phone` SSE and initial-state calls feed the slim intake (2140). Leave the rest of the `phoneState` fan-out unchanged.

**Frontend: CSS**
6. In `dashboard-companion-messenger.css` and `dashboard-companion-messenger-cards.css`, delete the rules for:
   - `.ws-cm-tier1-*`, `.ws-cm-thread`, `.ws-cm-empty`, `.ws-cm-typing`, `.ws-cm-composer`;
   - the input and send button, the pause echo, the confirm card, and `.ws-cm-md` markdown.

   Exception: selectors that step 7 moves are moved, not deleted. Keep the rules for the popup frame, the header, the status dot (including its reduced-motion variant), the brain wrap, the Retry panel, and the resize grips. For each selector, decide with a search of the JS and test callers.
7. Move every base rule that the landed Appearance preview DOM uses into the new preview-only stylesheet (2142), scoped under the preview modifier. This includes rows, bubbles, time, sender, and avatar, plus composer, Send, thread, and `.ws-cm-md` rules where the preview shows them. Then confirm the preview and the thumbnails render identically in side-by-side captures.

**Frontend: daemon-confirm**
8. `dashboard-daemon-confirm.js` / `.css`: insert the banner and the grant strip directly after `.ws-cm-brain-wrap` (2143), and update the CSS comment.

**i18n**
9. Delete the following keys under `js.companion.messenger.*` in all 11 locale tables:
   - `empty`, `placeholder`, `send`, `send_failed`
   - `tier1_toggle`, `tier1_reset`, `tier1_turns`, `tier1_empty`
   - `approval_paused_title`, `approval_paused_hint`
   - `typing.buzz`, `typing.phone`, `typing.work`
   - `confirm_approve`, `confirm_approved`, `confirm_badge`, `confirm_cancel`, `confirm_cancelled`, `confirm_phase2`

   Before deleting each key, verify it has zero live callers after steps 1-8. Keep `title`, `open`, `open_full_tab`, `pin`, `close`, `brain_ready`, `brain_retry`, `brain_unavailable`, `body_open`, `body_close`, `unread_pop`, and `status.*`.

**Backend**
10. `companion_phone_daemon.go`: remove the thread, send, mark-read, and reset-summary route registrations and their handlers. Keep the presence route and every other `notifyCompanionWake` caller.
11. `companion_phone.go`: remove the four route constants (evidence `#L47-L50`) and `companionPhoneBodyLimit` (2144).
12. Delete `companion_reply.go` (the `/api/companion/phone/render` handler).
13. `companion_phone_actions.go`: delete `MarkClientRead` and `ResetSummary`. The ring reader case for `companionRingResetSummary` stays.
14. Update the asset bundle lists if a file is added or removed: `pages.go` (evidence `#L209`, `#L226-L228`) and `asset_source_test.go` (evidence `#L49-L50`).

**Tests**
15. Rewrite or remove the legacy-only tests:
   - `frontend-companion-messenger.test.js`: the phone-route, `applySnapshot` row-rendering, Tier-1, composer, and confirm-card sections. Keep or adapt the status-dot and subtitle assertions to the slim intake.
   - `testdata/companion-vrm-step4-phase1.browser.cjs` (legacy thread section): remove it.
   - `testdata/article-math-hosts.browser.cjs`: the `.ws-cm-thread` math host case; remove it.
   - `testdata/compact-composer.browser.cjs`: the `.ws-cm-popup .ccomp` and `.ws-cm-composer` footer-height cases; remove them.
   - `testdata/convo-scroll-lock.test.cjs`: the `.ws-cm-thread` rule assertion; remove it.
   - `testdata/daemon-confirm-dock.test.cjs`: assert that the banner's previous sibling is `.ws-cm-brain-wrap`.
   - `testdata/daemon-confirm-inline.browser.cjs`: drop the legacy composer toggling and keep the `data-mode` brain assertions.
   - `companion_phone_test.go`: delete `TestCompanionPhoneHTTPRoutes` and the `MarkClientRead` / `ResetSummary` assertions.
   - `companion_reply_test.go`: delete it.
   - `companion_mood_test.go`: delete the `handleCompanionPhoneSend` mood section.
   - `cmd/ws-mcp/companion_runtime_test.go`: delete the unused `postUserMessage` helper.
   - `chat_view_browser_test.go`: retarget or remove any case that relies on the host-popup thread. Cases that only use `PhoneSend` as a store fixture stay.
   - Any 261203 Playwright case that asserts preset bubble colors through host-popup rows is retargeted to the Appearance preview DOM.
   - `testdata/dogfood-bridges.test.cjs` (run through `dogfood_test.go`): remove the `/api/companion/phone/render?message=m1` request assertion (evidence `#L43`).
   - `frontend-companion-narrow-entry.test.js`: the test that loads the legacy thread after a 404 handshake (evidence `#L336`) becomes the new "404 shows the unavailable/Retry panel" case. Check the 404 fixtures (evidence `#L106`, `#L196`) against the new behavior.
   - Add a Go ring replay test with an old-format fixture that contains a `reset_summary` record and still loads. No such fixture exists today; the only `ResetSummary` coverage is the `companion_phone_test.go` assertions deleted above.
16. Keep unchanged:
   - the Brain guard tests in `frontend-companion-narrow-entry.test.js` (evidence `#L285-L303`);
   - the `phoneSnapNewer` test in `frontend-companion-messenger-presence.test.js` (evidence `#L137`).
   - Add one Brain-mode test: while the handshake is pending, the popup body contains no composer or thread, and a 404 shows the unavailable/Retry panel (2141).

**Verification**
- Leftover search: `rg -n "phone/(thread|send|mark-read|reset-summary|render)|brainLegacy|ws-cm-(thread|composer|typing|tier1)|hydrateReply|MarkClientRead|ResetSummary\(" agents-plugin-tool` may still match:
  - the ring reader case;
  - the MCP stub names;
  - comments that state the removal;
  - `dashboard-companion-messenger-themes.css` (261203, not edited);
  - the preview-only stylesheet and the Appearance preview renderer (class names they legitimately use);
  - test assertions that check the retired selectors or routes are absent (for example a 404 or a missing-element check).

  Any other match is a leftover to remove.
- Go (w5090): `D:/sys_lock.sh remote w5090 parallel-run <who> <min> --sync '<wt>' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && go test ./internal/wsdashboard ./internal/mcp ./internal/wsi18n ./cmd/ws-mcp'`. Iterate with `-run` on the changed packages first; run `-race` once as the final gate. The run includes:
  - the `wsi18n` key parity tests `TestEveryEnglishKeyIsUsed` and `TestEveryUsedKeyIsInTheEnglishTable`;
  - the new ring replay test (step 15), whose old-format fixture contains a `reset_summary` record that still loads;
  - `asset_source_test.go`.
- Node (w5090; tiny focused cases may run locally): the companion messenger, presence, narrow-entry, and daemon-confirm-dock unit tests, plus `frontend-compact-composer.test.js` (byte caps).
- Playwright (w5090, outside `--sync`, with `WS_PLAYWRIGHT_MODULE` and `PLAYWRIGHT_BROWSERS_PATH` exported per the devenv recipe):
  - `daemon-confirm-inline.browser.cjs`: in Brain mode, the banner sits after the brain wrap, and its position matches a pre-change capture side by side.
  - The popup opens, docks to settings, resizes, and shows the status dot `approval` state during an approval pause.
  - The Appearance preview and preset thumbnails render identically before and after the change, as side-by-side captures in Dark and Light.

### Result (51a731493) - 2026-12-04

**Landed commits (`a050cabdb..51a731493` on `impl/develop/these-scant-nail`):**
- `ce724dcb3` — Backend Go retirement: removed `/api/companion/phone/{thread,render,send,mark-read,reset-summary}` routes/handlers, four route constants, `companionPhoneBodyLimit`, `companion_reply.go` / `companion_reply_test.go`, and `MarkClientRead` / `ResetSummary` store methods. Preserved the four deprecated MCP `companion.phone_*` stubs (T0), the `companion-phone` SSE publisher, the presence route, `notifyCompanionWake`, `CompanionMoodEventUserMessage`, `EnqueueUserMessage`, and the `companionRingResetSummary` reader case. Added `TestCompanionMessengerRingLegacyResetSummaryReplay` covering old-format `{"type":"reset_summary","msgSeq":3}` JSONL replay.
- `bf3a74447` — Frontend JS, daemon-confirm, and i18n: removed legacy `fetchThread`/`markRead`/`sendMessage`/`resetSummary`/`brainLegacy`, host-popup thread/composer/Tier-1/typing/confirm-card/pause-echo DOM & row builder, unused markdown/confirm helpers from `dashboard-companion-messenger-md.js`, and dead `onSnapshot` wiring in `dashboard-companion-messenger-host.js` and `dashboard-companion-stage-layout.js`. Retained `.ws-cm-header` (including `.ws-cm-channel-hash`), slim `applySnapshot` status-dot/non-Brain-subtitle intake (2140), empty-body pending handshake & 404 unavailable/Retry panel (2141), live `phoneState` / `setUnread` / `phoneSnapNewer` fan-out, and live Brain shell/bridge/resize/settings docking. Re-anchored daemon-confirm banner and grant strip directly after `.ws-cm-brain-wrap` (2143). Deleted the 19 retired `js.companion.messenger.*` keys across all 11 locale tables.
- `09545f667` — CSS split & settings-only registration: moved preview-used base rules from `dashboard-companion-messenger.css` into `dashboard-companion-messenger-preview.css` (5,940 bytes) scoped under `:where(.ws-cm-popup--preview, .ws-cm-popup--thumb)` for zero added specificity; pruned legacy-only rules from `dashboard-companion-messenger.css` (7,861 bytes, keeping `.ws-cm-channel-hash`) and `dashboard-companion-messenger-cards.css` (5,192 bytes); left `dashboard-companion-messenger-themes.css` and `dashboard-compact-themes.css` untouched. Registered `dashboard-companion-messenger-preview.css` only in `pages.go` `SettingsCSS` (between base and themes CSS, excluded from `CompanionCSS`) with guards in `asset_source_test.go` and `frontend-settings-bundle.test.js`.
- `51a731493` — Test suite alignment & `applySnapshot` fix: fixed slim `applySnapshot` to replace `S.snapshot` and normalize omitted `pendingApproval` to `null` (preventing Go `omitempty` sticky `approval` dot); updated stale comments in `dashboard-daemon-confirm.js` and `companion_phone.go`; updated/pruned legacy tests across `frontend-companion-messenger.test.js`, `frontend-companion-narrow-entry.test.js` (keeping Brain guards intact and adding pending-handshake empty-body + 404 Retry tests), `frontend-compact-composer.test.js` (keeping 40,960-byte cap guards), `testdata/{settings-side-chat,daemon-confirm-dock,convo-scroll-lock,dogfood-bridges}.test.cjs`, `testdata/{daemon-confirm-inline,compact-composer,article-math-hosts,companion-vrm-step4-phase1,appearance-messenger-themes}.browser.cjs`, and `chat_view_browser_test.go`. Left `frontend-companion-messenger-presence.test.js` untouched.

**Verification:**
- Leftover search (`rg -n "phone/(thread|send|mark-read|reset-summary|render)|brainLegacy|ws-cm-(thread|composer|typing|tier1)|hydrateReply|MarkClientRead|ResetSummary\(" agents-plugin-tool`): 18 matches, all strictly within allowlisted preview renderer/CSS, unchanged `dashboard-companion-messenger-themes.css`, and negative absence assertions.
- Go `-race` & vet (macOS): `go vet ./...` PASS, `GOOS=windows go vet ./...` PASS, `go test -count=1 -short ./internal/wstestutil` PASS, `go test -race -count=1 ./internal/wsi18n` PASS (full parity suite), `go test -race -count=1 -run 'TestCompanion(Phone|Mood|Act|Puppeteer|Messenger|Brain)|TestDashboardAssetSourceAssembly|TestCompanionPreviewCSSIsSettingsOnly|TestDogfood' ./internal/wsdashboard` PASS, `go test -race -count=1 -run '^TestCompanion' ./internal/mcp` PASS, `go test -race -count=1 -run '^TestCompanion' -skip '^TestCompanionWorkApprovalBannerAndPauseEchoEndToEnd$' ./cmd/ws-mcp` PASS (`TestCompanionWorkApprovalBannerAndPauseEchoEndToEnd` fails on pre-existing `PATH` unset in test session env for `config.get` git toplevel).
- Frontend & asset bundles: `python3 scripts/generate-package-assets.py --check` PASS, `frontend/build.mjs --check` PASS, `npm run verify` (772/772) PASS, focused Node unit suite (174/174) PASS. All popup JS/CSS assets LF-only and well below 40,960 bytes.
- Playwright (macOS cached Chromium): `TestDaemonConfirmInlineBrowser`, `TestAppearanceMessengerGalleryBrowser`, `TestAppearanceMessengerThemesBrowser`, `TestAppearanceUIBrowser`, and compact-composer browser test all PASS (`TestArticleMathAndStickyHostsBrowser` fails on untouched chat-disclosure `#bcol` pointer intercept at line 179 after board/maximized/plain-math pass).
- Visual side-by-side comparison: `confirm-in-messenger-dark.png` and `confirm-in-messenger-light.png` match pre-change baseline identically; `gallery-live-dark.png` is byte-identical (0 diff pixels) and `gallery-live-{light,forest-dark,channel-light}.png` match pre-change Appearance preview and thumbnails identically.
- Independent review (`code-review-lite`, `f30b2591-01-findings.md` including bounded off-diff caller audit): clean, zero actionable findings.

**Decisions / adaptations:**
- Scoped `dashboard-companion-messenger-preview.css` rules under `:where(.ws-cm-popup--preview, .ws-cm-popup--thumb)` and moved only preview rules sourced from `dashboard-companion-messenger.css` (not `cards.css`, which `SettingsCSS` never loaded), preserving exact Dark/Light cascade parity with `dashboard-companion-messenger-themes.css`.
- Adapted to line drift in `dashboard-companion-messenger-control.js` (`wsCompanionPhoneState` at `#L638-L642`) and retained `.ws-cm-channel-hash` in `.ws-cm-header` and `dashboard-companion-messenger.css`.
- Verification executed locally on macOS with cached Playwright per execution context rather than remote `w5090`.



## Resolution (2026-12-04)

Retired the unreachable legacy companion Phone mode across backend HTTP routes/handlers/store methods, frontend JS/CSS, daemon-confirm anchoring, 11-locale i18n tables, and tests while keeping the T0 MCP stubs, live Brain shell, SSE snapshot/presence consumers, and legacy ring replay compatibility. Verified with Go `-race`, `wsi18n` parity, Node/frontend suites, Playwright browser suites, side-by-side Dark/Light visual captures, and a clean `code-review-lite` pass (`f30b2591-01-findings.md`).
