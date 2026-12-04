---
title: "컴패니언 Brain 팝업 3상 전송 상태 프리셋별 시각 인디케이터 연동"
blocked-by: 261203-feat-settings-appearance-fonts-and-messenger-themes
related:
  261203-feat-settings-appearance-fonts-and-messenger-themes: "prerequisite (defines the six messenger presets, data-cm-theme on the compact html root, dashboard-compact-themes.css; deferred preset-native delivery marks here under (2125))"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 21dcbb631530cc4c
sage-review-completeness-reviewed: 21dcbb631530cc4c
completed: 2026-12-04
---

# Companion Brain Popup: Preset-Native 3-Phase Delivery Indicators

## Compatibility

- **Expected tier: T0 (transparent)** per `ai-docs/manuals/release-compatibility.md` (tier table, "T0 transparent"). The change is client CSS, one classic compact-frame JS fragment, and new `wsi18n` table keys, all served by the same daemon binary that renders the compact frame. No MCP tool or argument, no `/mcp` hello field, no shared store shape, no tracker event type, no config or rsrc manifest field, no server route, SSE region, or Go template changes.
- Rendering changes only inside compact frames carrying `data-cm-theme` (the prerequisite renders it on every compact frame, unknown → `default`), and only for the queued and received user-bubble phases. Received bubbles under `default` / `butter` / `skyline` / `channel` keep the prerequisite's look; queued bubbles under those presets gain the held treatment of (2136) (see (2134)). Every non-compact page is unchanged.

## Background

The Brain compact iframe (`/s/<rid>?frame=1&compact=1`, `:root[data-compact="1"]`) already runs a three-phase delivery state machine for every message the user sends from its composer:

1. **Sending** — the composer outbox row `.d-outbox-row` (spinner + one-line text + cancel), shown above the composer `.crow` while the POST is unanswered (`recoveryState = "posting"`): `outboxRow` / `outboxPump` in `dashboard-composer-delivery.js`.
2. **Queued (held)** — after the POST is acknowledged (`outboxAcked`), a `.msg.user.held[data-entry]` bubble in `#r-convlive .clive`: first the client-built bubble (`outboxBubble` in `dashboard-composer-outbox-bubble.js`), then the server-rendered `held` template (`dashboard.tmpl`, `{{define "held"}}`), whose tooltip text already says "the session receives it when its turn ends" (`held.held.title`). Steered messages carry `.heldtag.steertag`; held slash commands add `.hcmd`.
3. **Received** — once the session takes the message, the held bubble leaves the live region and the committed transcript row `.msg.user` (`{{define "userentry"}}`, possibly inside `.user-batch`) appears.

In the compact frame these phases are barely distinguishable today: `dashboard-compact.css` hides every user header (`:root[data-compact="1"] .msg.user .mh { display: none }`, which also hides the held tag, clock, steer and cancel) and its user-bubble rule (`:root[data-compact="1"] .msg.user .bub`, background + box-shadow) out-specifies the generic held treatment (`.msg.held .bub` in `dashboard-conv-trace.css`), so held and received bubbles share the same fill and shadow and hide their header cues; this does not establish identical content, grouping, or hover controls (agents-plugin-tool/internal/wsdashboard/assets/dashboard-compact.css#L148-L165; agents-plugin-tool/internal/wsdashboard/assets/dashboard-conv-trace.css#L45-L46; agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl#L412-L412, #L451-L457).

`261203-feat-settings-appearance-fonts-and-messenger-themes` introduces six neutral messenger presets (`default`, `butter`, `skyline`, `channel`, `mint`, `forest`) applied to the compact frame through `:root[data-compact="1"][data-cm-theme="<id>"]`. Its approved v2 mockup shows per-preset delivery cues on outgoing messages — `mint`: an outside "읽음" (read) label; `forest`: an in-bubble double check — but (2125) there deferred them because the host popup renderer has no delivery state. The Brain compact iframe does have real delivery state (the three phases above), so this ticket binds the mockup's cues to it (pending 261203-feat-settings-appearance-fonts-and-messenger-themes).

## Visual Specification

Owner-approved v2 mockup (commit `1cbc77bba`): `ai-docs/assets/mockups/261204/settings-appearance-fonts-themes/` — `app.js` (outgoing message markup with `.ws-cm-out-meta` / `.ws-cm-read` and `.ws-cm-inbubble-meta` / `.ws-cm-dblcheck`; ai-docs/assets/mockups/261204/settings-appearance-fonts-themes/app.js#L698-L715), `index.html` (symbol `#i-dblcheck`; ai-docs/assets/mockups/261204/settings-appearance-fonts-themes/index.html#L107-L107), `styles.css` (`.ws-cm-read`, `.ws-cm-dblcheck`, `--cm-check-fg` per palette, the `mint` / `forest` preset rules). It is the visual contract for the received-phase cues of `mint` (outside label beside the bubble's bottom edge, `--cm-accent` color) and `forest` (in-bubble double check, `--cm-check-fg` color). The queued-phase cues and the `butter` / `skyline` / `channel` treatment are not drawn in the mockup; they follow (2136). Verification compares compact-frame captures against the mockup side by side.

## Decisions

- (2130) **Scope: Brain compact iframe only** (owner). Only the compact Brain frame (`/s/<rid>?frame=1&compact=1`) changes. The legacy host-DOM phone renderer is unreachable in the current build (version-skew 404 fallback only) and out of scope; its removal is a separate cleanup ticket. No server/backend change: T0 client/CSS/compact-DOM only, reusing the existing three-phase state machine (`posting` `.d-outbox-row` → `held` `.msg.user.held[data-entry]` → committed `.msg.user`).
- (2131) **Preset-native 3-phase delivery indicators** (owner), reviving the mockup `1cbc77bba` semantics deferred by (2125) in `261203-feat-settings-appearance-fonts-and-messenger-themes` — for the Brain compact frame only; that ticket's host-popup single "sent" check is unchanged. Owner's per-preset wording: "mint preset pending/unread marker -> settled/read cue; forest preset sending -> single check ✓ -> double check ✓✓; other presets clean consistent 3-phase styling". Semantics: queued = "unread" (the session has not taken the message), received = "read" (the committed transcript row exists, i.e. the session took it). The (2112) brand-name ban holds in every UI string, i18n key, code identifier, CSS class, comment, test, and doc.
- (2132) [technical] **CSS pseudo-elements over the existing compact DOM**, over a compact-only JS decorator that appends marker nodes to each bubble — the held and committed bubbles are produced by three paths (client `outboxBubble`, server `held` template, server `userentry` template) and swapped in by SSE region renders; markers drawn by `::before` / `::after` on `.msg.user` / `.msg.user .bub` follow every path with no observer, no per-render work, and no change to the shared conversation renderer (which also renders the full-page stream). No existing rule in `agents-plugin-tool/internal/wsdashboard/assets/*.css` uses a pseudo-element on `.msg`, `.msg.user`, or `.bub` (search: `rg -n 'msg.*::?(before|after)|bub.*::?(before|after)' agents-plugin-tool/internal/wsdashboard/assets -g '*.css'` returns no matches); the prerequisite Phase 2 plans bubble pseudo-elements, including a `channel` user avatar, so availability after it lands is unverified (pending 261203-feat-settings-appearance-fonts-and-messenger-themes).
- (2133) [technical] **Localized marker text through root custom properties.** A compact-frame classic fragment sets two string custom properties on `document.documentElement` once at boot — `--ws-cm-dl-unread` from `wsT("js.cm.delivery.unread")` and `--ws-cm-dl-read` from `wsT("js.cm.delivery.read")` — serialized as CSS strings (backslash and double quote escaped, control characters stripped). Preset rules use them as visible `content` (`mint`) and as the alternative text of glyph markers (`content: "" / var(--ws-cm-dl-read)`). Literal keys in JS keep `TestEveryEnglishKeyIsUsed` / `TestEveryUsedKeyIsInTheEnglishTable` satisfied. If a locale switch reaches the compact frame without reloading it, the fragment re-applies both properties on that same signal; the implementer confirms which case holds. Rejected: literal words in CSS `content` (untranslatable); Go template or server-rendered labels (violates (2130)'s no-server-change scope).
- (2134) [announced] **`default` gets the clean held treatment.** `default` is one of the "other presets" that (2131) gives "clean consistent 3-phase styling", so it shares the `butter` / `skyline` / `channel` row of (2136): held treatment while queued, no mark once received. This also fixes the Background problem (queued and received bubbles look alike) for the out-of-box preset most users run. Citation: owner decision (2131) "other presets clean consistent 3-phase styling". The prerequisite's "Defaults unchanged" constraint describes that ticket's own unset preferences and does not bind this later owner-requested change; received bubbles under `default` still render exactly as the prerequisite leaves them.
  - Rejected: leaving `default` without any queued cue (keeps the problem for most users and contradicts (2131)'s "other presets").
- (2135) [technical] **Dedicated stylesheet** `dashboard-compact-delivery.css`, loaded in the compact bundle after `dashboard-compact-themes.css`, over appending to `dashboard-compact-themes.css` or `dashboard-compact.css` — the base compact file is capped at 40,960 bytes by `frontend-compact-composer.test.js`, the themes file carries six paired palettes (pending 261203-feat-settings-appearance-fonts-and-messenger-themes), and a separate file keeps the delivery cues independently reviewable and is added to the same byte-cap list.
- (2136) [technical] **Per-preset phase map.** The sending phase keeps the existing `.d-outbox-row` DOM in every preset; presets may only recolor its spinner via their accent token. Queued and received phases:

  | preset | queued (`.msg.user.held`) | received (committed `.msg.user`) |
  |---|---|---|
  | `mint` | muted outside label `--ws-cm-dl-unread` beside the bubble on its left, aligned to its bottom edge | outside label `--ws-cm-dl-read` in `--cm-accent`, same position (mockup `.ws-cm-out-meta` / `.ws-cm-read`) |
  | `forest` | single check in-bubble, bottom-right, muted | double check in-bubble, bottom-right, `--cm-check-fg` (mockup `.ws-cm-dblcheck`) |
  | `default`, `butter`, `skyline`, `channel` | held bubble treatment: reduced-emphasis fill plus a small in-bubble clock mark, alt text `--ws-cm-dl-unread` | clean: no mark |

  The `mint` label sits left of the bubble, never below it: the compact `.msg.user > .d-acts` toolbar is absolutely positioned under the bubble's right edge and stays visible on `hover: none` devices (agents-plugin-tool/internal/wsdashboard/assets/dashboard-compact.css#L193-L196). The mockup's `forest` in-bubble meta pairs a time with the check; the compact frame hides the user time in `.mh`, so the check stands alone unless the prerequisite surfaces an in-bubble time — a missing time there is an inherited deviation recorded in the Result, not a failure of this ticket.

  Glyphs are inline `data:image/svg+xml` masks painted with `background-color` (zero external URLs, independent of the messenger font). Every `var(--ws-cm-dl-*)` use carries a string fallback (`var(--ws-cm-dl-read, "")`), so glyph marks render at first paint and without script; only the alt text or the `mint` words wait for the boot fragment. Over: text glyphs `✓` / `✓✓` (metrics vary with the user's `--ws-font-messenger`), and identical marks on every preset (loses the mockup's per-preset identity).
- (2139) [technical] **Rig Studio co-author frame is accepted, not excluded.** The Companion Rig Studio chat frame (`?frame=1&compact=1&studio=1`, agents-plugin-tool/internal/wsdashboard/companion_studio.go#L137-L137) renders the same compact conversation with the same real delivery phases, and no root attribute distinguishes it from the Brain frame today. Wherever the prerequisite emits `data-cm-theme` on it, the marks apply there too, over excluding it (would need a server-rendered marker, against (2130), or a client query-string sniff adding a second scoping axis for no user benefit). Verification covers it.
- (2137) [technical] **Static asset registration is not a server change.** Listing `dashboard-compact-delivery.css` in the `pages.go` stylesheet bundle (agents-plugin-tool/internal/wsdashboard/pages.go#L283-L285) is a static embed-order edit with no route, region, store, or behavior change, so it stays inside (2130)'s T0 client-only scope, over folding the rules into the prerequisite's already-registered `dashboard-compact-themes.css` (mixes two concerns into one file and erodes its byte-cap headroom; see (2135)).
- (2138) [technical] **Pseudo-element slot allocation.** This ticket's marks use `.msg.user .bub::after` (in-bubble check / clock) and `.msg.user::after` (outside `mint` label). Before writing rules, the implementer inventories the pseudo-elements the landed prerequisite defines on `.msg.user`, `.msg.user .bub`, and `.user-batch` per preset (for example its planned `channel` user avatar). Where a preset already occupies a slot this ticket needs, the mark composes into that preset's existing pseudo-element rule (one rule emitting both) or uses the element's other free pseudo-element, never a competing rule that silently overrides the prerequisite's; the final allocation per preset is recorded in the Result. The same inventory confirms that the landed prerequisite always emits `data-cm-theme` on compact frames — `default` for unset config at first paint, after a live switch back to `default`, and on the `studio=1` frame — since the `default` held treatment (2134) and (2139) depend on it; any case where the attribute can be absent is recorded in the Result with the scoping chosen for it; a scoping beyond `:root[data-compact="1"][data-cm-theme=` changes the Strict-scoping constraint and the static CSS assertion together, with the reason in the Result. Over: adding wrapper DOM (violates (2132)) or reserving slots by editing the prerequisite's rules ahead of its landing.

## Constraints

- **Strict scoping:** every new rule's selector starts with `:root[data-compact="1"][data-cm-theme="<id>"]` (the prerequisite's scoping rule) and targets only `.msg.user`, `.msg.user.held`, their `.bub`, or `.d-outbox-row`. Never bare `.msg.user`, never `:root[data-cm-theme]` without `[data-compact="1"]`, never the full-page conversation stream, board, or host popup selectors. Full-page `.msg.user` / `.msg.held` computed styles stay identical.
- **`<ws:view>` isolation:** `iframe.doc-frame` / `iframe.ws-cm-doc` documents are opaque-origin sandboxed frames; nothing in this ticket is propagated into them (no new message to them, no rule in `ws-view.css`).
- **No server change (2130), (2137):** no route, SSE region, store, config key, or Go template change; the `held` and `userentry` templates are read, not edited. The only Go edits are the static stylesheet registration in the `pages.go` bundle list and Go tests.
- **No fake state:** a marker reflects only the DOM phase it sits on: `.msg.user.held` = queued, committed `.msg.user` (not `.held`) = received. Recovery rows (`.d-outbox-recovery`, "unsent" / "delivery unknown") keep their current look and get no read/unread marker. Held exec notices (`.exec-notice.held-exec`) and committed slash commands (`.cmdrun`) are not user bubbles and get no marker; a held slash command (`.msg.user.held.hcmd`) gets the queued marker.
- **Interaction safety:** markers are `pointer-events: none`, do not change the bubble's hit area, and do not overlap `.d-acts` (the hover toolbar on committed user messages) or text selection in `.bub`.
- **Motion:** any phase transition animation is disabled under `prefers-reduced-motion: reduce`.
- **11 locales:** `js.cm.delivery.unread` and `js.cm.delivery.read` exist in all 11 `agents-plugin-tool/internal/wsi18n/tables/*.json` (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`); `ko` uses "안 읽음" / "읽음".
- **No brand names (2112):** verified by a review-time grep over the changed files, command and empty result recorded in the Result; no committed denylist.
- **Performance:** zero added file I/O, network requests, observers, timers, or per-render JS (`ai-docs/manuals/performance.md`); the boot fragment writes two custom properties once.
- **Verification hosts:** Go and Playwright run on remote `w5090` via `D:/sys_lock.sh remote w5090 parallel-run ...` (never local Windows `go test`, V3 AV policy); Playwright sets `WS_PLAYWRIGHT_MODULE` and `PLAYWRIGHT_BROWSERS_PATH`. Tiny focused `node --test` runs (1-3 s) may run locally.
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/frontend-typescript.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/generated/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)

## Prior Decisions

- 261203-feat-settings-appearance-fonts-and-messenger-themes (2026-12-03, Decisions): "(2125) **Sent mark only — intentional deviation from mockup `1cbc77bba`.**" — bearing: constrains
- 0e9af4b5 (2026-12-04, commit): "Translations preserve clip/v2 and VRM format identifiers and numbered placeholders, including pack conversion warnings and explorer counts." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | dashboard-compact-delivery.css, dashboard-shell-bridge.js, pages.go, asset_source_test.go, frontend-compact-composer.test.js, pages_routes_test.go, internal/wsi18n/tables/*.json |
| scope.surface | internal | compact dashboard CSS and boot localization; no exported API change planned |
| scope.new_public_symbol | no | none; new CSS properties and translation keys remain dashboard implementation details |
| scope.new_type_contract | no | no new message signature or stored shape; receiver supplied by prerequisite |
| scope.test_surface | existing | pages_routes_test.go#L253-L289, frontend-compact-composer.test.js#L840-L847; companion_puppeteer_browser_test.go / testdata/companion-puppeteer.browser.cjs cover the compact Brain frame; draft_recovery_test.go / testdata/draft-recovery.browser.cjs intercept message POSTs and exercise outbox recovery; composer_outbox_test.go covers acknowledgement and delivery cleanup |
| complexity.reuse_points | confirmed | outboxPump/outboxAcked in dashboard-composer-delivery.js#L571-L680, outboxBubble in dashboard-composer-outbox-bubble.js#L1-L17, held/userentry templates in dashboard.tmpl#L412-L457 |
| complexity.side_effect_risk | moderate | stylesheet is in the shared bundle; selector scoping must isolate full-page conversations |
| risk.correctness | moderate | held versus committed DOM must remain accurate across client acknowledgements and SSE replacement |
| risk.fit | high | six presets in two themes require marker placement and typography to match the mockup and coexist with prerequisite pseudo-elements |
| risk.test | high | browser coverage must coordinate posting, held, committed and live theme changes across iframe boundaries |
| risk.security_or_contract | moderate | CSS string serialization and opaque-origin frame isolation must preserve the stated boundary; no protocol change planned |

## Phases

### Phase 1: Compact Brain Preset Delivery Marks

**Depends on** `261203-feat-settings-appearance-fonts-and-messenger-themes` having landed (Phase 2 there provides `data-cm-theme` on the compact `<html>`, its live update, `dashboard-compact-themes.css`, and the per-preset `--cm-accent` / `--cm-check-fg`-style tokens) (pending 261203-feat-settings-appearance-fonts-and-messenger-themes).

**Goal:** the queued and received phases of an outgoing message are visually distinct in the Brain compact frame, styled natively per preset per (2136), with localized text, and nothing outside the compact frame changes.

**Planned changes:**
1. **Stylesheet:** add `dashboard-compact-delivery.css` (2135): register it in the shared dashboard stylesheet bundle in `pages.go` (agents-plugin-tool/internal/wsdashboard/pages.go#L283-L285; compact rules are selector-scoped) right after `dashboard-compact-themes.css`, in `asset_source_test.go`, and in the byte-cap list of `frontend-compact-composer.test.js`. Rules implement the (2136) table with paired `[data-theme="dark"]` / `[data-theme="light"]` colors taken from the prerequisite's preset tokens (no new hardcoded palette where a preset token exists). For the presets with a held treatment, the held rule must out-specify `:root[data-compact="1"] .msg.user .bub`.
2. **Localized text:** add `js.cm.delivery.unread` and `js.cm.delivery.read` to all 11 locale tables; in the compact-frame classic fragment that applies `data-cm-theme` (the prerequisite's receiver in `dashboard-shell-bridge.js`), set `--ws-cm-dl-unread` / `--ws-cm-dl-read` on the root once at boot per (2133), only when the document is the compact frame (pending 261203-feat-settings-appearance-fonts-and-messenger-themes).
3. **Glyphs:** inline `data:image/svg+xml` masks for check, double check, and clock, matching the mockup's `#i-dblcheck` stroke geometry.

**Verification:**
- Go (w5090): `wsi18n` key-usage tests (`TestEveryEnglishKeyIsUsed`, `TestEveryUsedKeyIsInTheEnglishTable`) and locale parity; the compact page stylesheet bundle test (`pages_routes_test.go`) and `asset_source_test.go` include the new file.
- Node (local or w5090): `frontend-compact-composer.test.js` byte-cap assertions green with the new file listed; a static CSS assertion that every selector in `dashboard-compact-delivery.css` starts with `:root[data-compact="1"][data-cm-theme=` and that it contains no `url(` other than `data:image/svg+xml`.
- Playwright (w5090), compact Brain frame, for every preset × Dark/Light:
  - drive one message through sending (hold the POST response) → queued (acknowledged, held) → received (session takes it), and assert the per-phase marker per (2136): computed `content` / `background-color` / visibility of the `::before` / `::after` markers on `.msg.user.held` and the committed `.msg.user`; received bubbles under `default` / `butter` / `skyline` / `channel` match the pre-change computed styles;
  - first paint: with the boot fragment's custom properties absent, `forest` checks and the held clock marks still render (fallback in (2136));
  - `mint` label and the `.d-acts` toolbar bounding boxes do not intersect, with `hover: none` emulated;
  - `mint` labels read the active locale's strings (run once with `ko`);
  - a preset switched live (prerequisite `postMessage` path) updates markers without reload.
- Unset config (Playwright): with `dashboard.companion_messenger_theme` unset, the compact frame carries `data-cm-theme="default"` at first paint and shows the `default` held treatment; the same after a live switch from another preset back to `default`.
- Rig Studio frame (Playwright): where the (2138) inventory confirms the prerequisite emits `data-cm-theme` on the `studio=1` compact frame, it shows the same per-phase marks as the Brain frame (2139); otherwise the Result records the frame as unmarked.
- Isolation lock (Playwright): the full-page session view's `.msg.user` / `.msg.held` computed styles and pseudo-element `content` are identical before and after, for every `data-cm-theme`; `<ws:view>` frame documents carry no `--ws-cm-dl-*` property.
- Brand-name grep over changed files, command and empty result recorded in the Result.
- Side-by-side captures of `mint` and `forest` received-phase messages (Dark and Light) against the mockup, plus queued-phase captures of every preset.

#### Execution Checkpoint (e967472fc) - 2026-12-04

- Implementation is preserved on impl/develop/pang-java-rerun; this phase is
  incomplete and has no Result. The prerequisite is satisfied by base
  a050cabdb4b96b24224d212858d9e7e0f1ffe3b7.
- Added scoped delivery CSS, compact boot localization, all 11 locale pairs,
  bundle registration, static tests, and a browser acceptance fixture.
  Both ::after slots are free in all presets; channel retains its
  ::before avatar and header. Forest check colors are declared on its user
  rows because the prerequisite compact palettes lack --cm-check-fg.
  setLang reloads shell/frames, so labels require no extra live listener.
- Verification passed: node --test internal/wsdashboard/frontend-compact-delivery.test.js
  internal/wsdashboard/frontend-compact-composer.test.js (46 tests);
  TestDashboardAssetSourceAssembly, TestSessionCompactFrameRoute, and
  TestCompactMessengerThemeFirstPaint; git diff --check.
- Non-convergence: TestCompactDeliveryBrowser exhausted its 240-second
  subprocess budget twice. The diagnostic run logs successful full/compact
  frame mounts, then "Delivery default dark posting", and never reaches
  "POST entered". This locates the stall before the send interceptor; a
  production root cause has not been established. Retry must inspect the
  composer setup and ensure every fixture wait has a bounded failure.
- The browser fixture uses a test-only adapter HTTP boundary to drain the real
  inbox and append its user transcript. The production delivery path is unchanged.
  Local cached Playwright replaces the historical remote-host requirement per
  the execution instruction.
- Remaining: diagnose browser fixture; complete 6x2 phase/geometry/isolation
  acceptance, captures and visual comparison; package/frontend verification,
  i18n suite, native/Windows vet; fresh lite review; Result; close and verify.
- Inherited size exception: locale JSON tables are already about 400 KiB and
  frontend-compact-composer.test.js about 42 KiB. Their required canonical
  locations were retained; every new file is below 40 KiB. The lead was notified.
- omitted: remaining verification, review, visual comparison, and closure
  because the worker protocol requires a retry handoff after repeated failure.

### Result (a8ff546d7) - 2026-12-04

- **Scope & Compatibility (T0 transparent):** Implemented preset-native 3-phase delivery indicators for the Brain compact iframe (`/s/<rid>?frame=1&compact=1`) via `agents-plugin-tool/internal/wsdashboard/assets/dashboard-compact-delivery.css`, compact boot localization in `dashboard-shell-bridge.js`, all 11 locale tables (`js.cm.delivery.unread` / `js.cm.delivery.read`), and static stylesheet registration in `pages.go` (after `dashboard-compact-themes.css`). No server route, SSE region, store, config key, or Go template changed.
- **Pseudo-element inventory & slot allocation (2138):**
  - Both `.msg.user::after` and `.msg.user .bub::after` are free across all six presets; `channel` retains `.msg.user::before` (`"U"` avatar) and `.msg.user .mh::before` (`"You"`).
  - Final allocation: `mint` uses `.msg.user::after` (outside left bottom-aligned label); `forest` uses `.msg.user .bub::after` (in-bubble bottom-right muted single check when queued, `--cm-check-fg` double check when received, with `:root[data-compact="1"][data-cm-theme="forest"] .msg.user:not(.held) > .d-acts { right: 28px; }` to keep hover/touch toolbars clear of the check); `default`, `butter`, `skyline`, and `channel` use `.msg.user.held .bub::after` (in-bubble clock) with reduced-emphasis held bubble fill (`channel` adds a 6% `--wb-fg` Material tonal wash over the flat canvas) and clean received bubbles. Non-default presets recolor `.d-outbox-row .spin` with their accent token.
  - Because prerequisite `dashboard-compact-themes.css` does not declare `--cm-check-fg`, `dashboard-compact-delivery.css` declares `--cm-check-fg` (`#53bdeb` dark / `#34b7f1` light) on `forest` `.msg.user`.
- **`data-cm-theme` & Rig Studio inventory (2138), (2139):** Confirmed `data-cm-theme` is always emitted on compact frames: `"default"` when `dashboard.companion_messenger_theme` is unset at first paint, `"default"` after a live `postMessage` switch from `mint` back to `default`, and `"default"` on `?frame=1&compact=1&studio=1` (so Rig Studio frames carry the same per-phase marks). Strict scoping (`:root[data-compact="1"][data-cm-theme="<id>"]`) holds with no exceptions.
- **Locale switching (2133):** Confirmed `setLang` (`dashboard.js:759-769`) reloads shell/frames, so writing `--ws-cm-dl-unread` and `--ws-cm-dl-read` once at compact boot suffices. Verified `ko` renders `"안 읽음"` / `"읽음"`.
- **Inherited mockup deviation (2136):** `forest` in-bubble check stands alone without an in-bubble user timestamp because compact `.msg.user .mh` is hidden by prerequisite `dashboard-compact.css`.
- **Browser test hang root cause & fix:** The prior 240s stall in `TestCompactDeliveryBrowser` was three test-fixture gaps rather than a production send bug: (1) git-ignored `assets/generated/textfile-classic.mjs` was unbuilt in the fresh worktree (`node frontend/build.mjs --install`), causing `/s/` 404 and an uncaught `TypeError` before `#csend` binding while `send()` had an unbounded `await entered`; (2) the Go test adapter called `Index().Nudge` without `invalidateInboxNames`, `Index().Refresh()`, and `broker.wake(inboxDep, ringDep)`; (3) `appearance()` omitted `fontMessenger: ''` required by `WsShell.message`. Added `generatedAsset("textfile-classic.mjs")` preflight, `pageerror` checks, `#grid:not([inert])` readiness wait, and a 10s bounded `send()` wait with DOM/request diagnostics.
- **Visual comparison:** Visually inspected all 20 Playwright captures in `/private/tmp/compact-delivery-captures` — `received-{mint,forest}-{dark,light}` side-by-side against v2 mockup `1cbc77bba` references (`reference-{mint,forest}-{dark,light}`) plus `queued-{default,butter,skyline,channel,mint,forest}-{dark,light}` — confirming mockup parity, `channel` held tonal separation, and non-overlapping `forest` hover `.d-acts` clearance.
- **Brand-name grep (2112):** `git diff a050cabdb4b96b24224d212858d9e7e0f1ffe3b7..HEAD -- agents-plugin-tool/ | rg -in '^\+.*\b(kakao|kakaotalk|telegram|slack|whatsapp|wechat|imessage|discord)\b'` returned empty (`\bline\b` matched only CSS `line-height: 1;`).
- **Verification (at `a8ff546d7d8cad7c148b1ea81d77cdb0f2a9eb93`):**
  - `node --test agents-plugin-tool/internal/wsdashboard/frontend-compact-delivery.test.js agents-plugin-tool/internal/wsdashboard/frontend-compact-composer.test.js agents-plugin-tool/internal/wsdashboard/frontend-companion-messenger*.test.js`: 97/97 PASS (46/46 compact-delivery + compact-composer; strict CSS selector scoping, `data:image/svg+xml`-only URL check, and 40 KiB byte-cap assertions green).
  - `npm run --prefix agents-plugin-tool/frontend verify`: 772/772 PASS.
  - `env -u WS_MCP_NAMESPACE go test -count=1 ./internal/wsi18n ./internal/wspackage ./internal/wstestutil`: PASS.
  - `WS_PLAYWRIGHT_MODULE=... env -u WS_MCP_NAMESPACE go test -count=1 -v -run '^(TestDashboardAssetSourceAssembly|TestSessionCompactFrameRoute|TestCompactMessengerThemeFirstPaint|TestCompactDeliveryBrowser|TestAppearanceMessengerThemesBrowser)$' ./internal/wsdashboard`: ALL PASS (`TestCompactDeliveryBrowser` 10.45s covering 6x2 sending/queued/received, server-held, `studio=1`, first-paint glyph fallback, unset/default/live-switch, desktop-hover + `hover: none` touch geometry for `mint` and `forest`, `ko` locale, received baselines, full-page `.msg.user`/`.msg.held` isolation, and `<ws:view>` isolation; `TestAppearanceMessengerThemesBrowser` 3.91s).
  - `env -u WS_MCP_NAMESPACE GOOS=windows go vet ./...`: PASS.
  - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`: PASS.
  - `git diff --check a050cabdb4b96b24224d212858d9e7e0f1ffe3b7..HEAD`: clean.
- **Independent review (`code-review-lite`):** Initial pass (`/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@f6f00df6/review-paths/7f2ada27-01-findings.md`) flagged 1 Important finding (`forest` received double-check overlapped `.msg.user > .d-acts` on hover/focus and `hover: none`), fixed in `a8ff546d7d8cad7c148b1ea81d77cdb0f2a9eb93` with `right: 28px` clearance and desktop-hover + touch bounding-box assertions. Re-review (`/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@f6f00df6/review-paths/a5458ee2-01-findings.md`) returned clean (0 Critical / 0 Important / 0 Minor).



## Resolution (2026-12-04)

Implemented preset-native 3-phase delivery indicators for the compact Brain iframe across all 6 presets and dark/light themes, verified with Go/Node/Playwright acceptance tests and visual side-by-side comparison against the v2 mockup, and cleared independent code-review-lite after resolving the forest .d-acts overlap finding.
