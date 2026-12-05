---
title: "메인·컴팩트·컴패니언·트래커 입력창 하네스·모델·노력 팝오버 통합 (세션 히어로 UI 재활용)"
related:
  261128-feat-ws-cross-harness-session-switch: "done; source of POST /agents/<id>/harness, SupportHarness.harness_switch and the hero card's switch flow this ticket reuses unchanged"
  261120-feat-ws-dashboard-composer-controls-and-context-meter: "done; its decision (38) two-control Model/Effort strip is superseded by (2507)=a; its child lock, host-machine tooltip, hosted-only visibility and no-Permission-control rules stay in force"
  261115-feat-ws-whiteboard-agent-card: "ready; its embedded composer shell inherits the new single trigger and must keep the child read-only lock this ticket preserves; not a prerequisite"
  261115-feat-ws-permission-profile: "context; permission selection stays in the session menu, never in the composer popover"
  261122-feat-ws-dashboard-session-stats: "todo; anchors its .cfoot Stats control and overflow checks on .fpills, which this ticket replaces with the single trigger; whichever lands second re-anchors on the trigger; not a prerequisite"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: a5afa2cf94d4a473
sage-review-completeness-reviewed: a5afa2cf94d4a473
completed: 2026-12-06
---

# Unified Harness / Model / Effort Popover for Every Composer (Reusing the Session Hero Card)

## Background

Harness, model, and effort are chosen through four different UIs today:

- **Session-rail right-click menu**: the hero card `lmenuHero` in
  `dashboard-lead-hero.js` (segmented harness pills from the
  `/support/choices` `harness_switch` flag, fuzzy model picker, stepped effort
  track with a default reset, and a staged cross-harness switch confirmed by
  its own button that posts `POST /agents/<id>/harness`).
- **Main dashboard composer**: the decision (38) strip, `.fpills` in
  `dashboard.tmpl` (`composerpills`), with two separate Model and Effort list
  popovers drawn by `composerDrawPop` in `dashboard-leads.js` into
  `#fpop-portal`. It has no harness control.
- **Compact chat (`/s/<id>?frame=1&compact=1`) and the Companion Messenger**:
  the same session page in compact mode (the Messenger embeds that iframe,
  `dashboard-companion-messenger-control.js`, search
  `"?frame=1&compact=1"`). It shows the same two `.fpills`, plus an inert
  `<span>` harness emblem that `WsCompactComposer.adoptReal` mirrors from the
  page header into `.cfoot`.
- **Tracker support chat**: `WsCompactComposer.create` with its own in-card
  popover, which `supDrawPop` and its helpers in `dashboard-selection.js` draw
  as an HTML string (harness segment, model search list, effort knob,
  replacement warning), posting `POST /support/stores/<store>/select`.

The owner chose one shared selector for all of them, built from the existing
hero card, so every surface gets the same layout, behavior, and safety rules
and the duplicate pickers retire.

## Decisions

- **Scope and track ((2507)=a, owner-confirmed).** All four composer surfaces
  (Main, Compact `frame=1&compact=1`, Companion Messenger, Tracker chat) and
  the Session-rail right-click menu use one shared Harness / Model / Effort
  selector component. Lands in `v0.55.2` on `develop`. This explicitly
  supersedes the two-control Model + Effort strip of decision (38)
  (`261120-feat-ws-dashboard-composer-controls-and-context-meter`, Decision 1;
  the `composerpills` comment in `dashboard.tmpl`). The rest of that ticket's
  Decision 1 stays in force: the composer carries no Permission control; a
  child page shows the read-only lock with the "fixed at spawn" tooltip; a
  hosted non-child page viewed with `can_control == false` shows the
  host-machine tooltip; only hosted (and child) pages render the control.
  - *Rejected:* keeping decision (38)'s split pickers on the Main composer
    and unifying only the compact surfaces.
- **Visual design and live switch UX ((2508)=a, owner-confirmed).**
  - The canonical UI is the existing Session-rail hero card: header
    `모델 · 추론 강도 ?` with the active-harness chip, segmented harness pills,
    the fuzzy model picker, the stepped effort track with the `기본값` reset,
    and the footer hint or switch summary. Approved visual reference:
    `ai-docs/assets/mockups/261201/rail-context-menu-redesign/index.html`
    (hero card), as implemented by `a273407b6`.
  - Live hosted sessions (Main, Compact, Companion, Session-rail menu): on the
    session's own harness a model or effort pick posts
    `POST /agents/<id>/settings` at once and applies from the next turn. Picking
    another harness stages the target harness, model, and effort; only the
    explicit `[하네스 전환]` button posts `POST /agents/<id>/harness`. This
    prevents an accidental checkpoint rotation from a stray click and lets the
    user pick the target's model and effort first. It is the hero's current
    behavior (`pickModel`, `pickEffort`, `pickTarget`, and the `go` click
    handler in `dashboard-lead-hero.js`), reused. Its only deltas are the
    adapter seam (2509), the turn-busy gate (2512, 2518), and the effort
    contract (2513, 2519).
  - Tracker chat: a thin Tracker adapter keeps calling
    `POST /support/stores/<store>/select` with its existing
    conversation-replacement warning.
- **Compatibility tier: T0 transparent.** The change is frontend only (JS,
  CSS, template markup, i18n tables, and the `pages.go` asset lists). It
  reuses these existing wire contracts unchanged:
  - `POST /agents/<id>/settings`: `case action == "settings"` in
    `agents-plugin-tool/internal/wsagent/http.go:392`, with its `403` child
    refusal and the `model`/`effort` pattern checks.
  - `POST /agents/<id>/harness`: `case action == "harness"` in
    `wsagent/http.go:483-489`, decoding `HarnessSwitchSpec` into
    `r.switchHarness`.
  - The trusted gate and lead-control routing: `wsagent/http.go:204` and
    `leadControl` at `wsagent/http.go:508-509`; `CanControl = st.Lead && local`
    at `wsagent/http.go:198`.
  - `GET /support/choices`: `SupportHarness.HarnessSwitch`
    (`json:"harness_switch,omitempty"`) at
    `agents-plugin-tool/internal/wsagent/support.go:346-348`, computed at
    `support.go:372` as `h.Lead && !durableProcess` (so `werk` is never
    switchable), and `ModelChoice.Thinking` at `support.go:58-60`.
  - `POST /support/stores/<store>/select`: `selectRequest{Harness, Model,
    Effort *string}` at `support.go:932-936` and `Support.Select` at
    `support.go:943`. A harness change resets model and effort unless the
    request gives them, and replaces an open conversation.
  - Busy and ended refusals: `ErrConversationBusy` (`409 conversation_busy`)
    and `ErrHarnessUnsupported` / `ErrHarnessUnchanged` at
    `agents-plugin-tool/internal/wsagent/harness_switch.go:29-31`, enforced in
    `conv.switchHarness` (`harness_switch.go:63-106`) and `switchBusy`
    (`harness_switch.go:221`).

  No route, payload, response field, store shape, or persisted key is added or
  changed. The daemon assembles and serves its own assets
  (`agents-plugin-tool/internal/wsdashboard/pages.go`). A page left open
  across a daemon upgrade keeps working against the new daemon, because every
  route and payload it calls is unchanged.
- **(2509) Component home (technical, auto-confirmed).** The shared component
  stays in `dashboard-lead-hero.js` (`lmenuHero`, `lmenuPicker`,
  `lmenuEffort`, `lmenuFuzzy`/`lmenuFilter`/`lmenuMark`, `lmenuTip`,
  `lmenuFloat`, and the single-floating-layer helpers). `lmenuHero(o)`
  generalizes into a card driven by an **adapter**. The adapter supplies:
  - the current selection `{harness, model, effort, provider}`;
  - the target entries, each `{harness, available, tooltip}`, so the card
    disables pills one by one (today's `drawPills`,
    `dashboard-lead-hero.js:530-555`, applies one `off` to every pill);
  - the model entries and effort levels per harness;
  - the control gates: `canControl`, `isChild`, `inFlight` (a request is in
    flight; disables the whole card, as the hero's `isBusy` does today), and
    `turnBusy`, a separate gate read only by the confirm button and its hint
    (2512); it is never folded into `inFlight`;
  - `pickTarget(harness)`, which returns `"stage"` (the card stages, the
    default) or `"commit"` (the adapter applies the harness at once, which
    Tracker's no-conversation case (2514) uses);
  - `apply(body)` for a same-harness pick;
  - `commit(target, model, effort)` for a staged harness change;
  - `load(refresh)`, called when the card opens, which makes sure the
    adapter's choices are loaded. The hosted-lead adapter calls `leadChoices`
    (`dashboard-lead-permissions.js:122`) with the card's redraw as the
    refresh callback, because the compact frame has no rail path that loads
    `/support/choices` first;
  - the strings for the staged footer (title, flow summary, confirm label, and
    warning).

  The card owns the layout, the staging state, keyboard handling, and the
  minimal-mutation redraw it has today. The hosted-lead adapter and the
  popover host live in a new `dashboard-harness-popover.js`, listed after
  `dashboard-lead-hero.js` and before `dashboard-lead-menu.js` in
  `dashboardScriptFiles` (`pages.go`). The Tracker adapter lives in
  `dashboard-tracker-support.js`.
  - *Rejected:* renaming or moving `dashboard-lead-hero.js` (churn with no
    behavioral gain, and it loses history); a second, composer-only copy of the
    card.
- **(2510) Popover host: one body portal per document (technical,
  auto-confirmed).** Every composer opens the card inside one popover appended
  to its own `document.body`. In the Compact and Companion iframe that is the
  iframe's own body. The popover uses `position: fixed`, and one instance per
  document is reused across opens. Placement generalizes `lmenuFloat`:
  - It anchors to the trigger and opens above it when there is more room
    there.
  - Width is `min(card width, innerWidth - 16px)`.
  - Height is capped to the room on the chosen side, with the card body
    scrolling.
  - The model list's own popup stays viewport-clamped by `lmenuFloat` and
    scrolls.

  An outside pointerdown or Escape (after an open model list or tooltip closes
  first, as the rail menu's `back()` does) closes it and returns focus to the
  trigger. Tab out of the popover also closes it, but focus stays where the
  Tab put it. Nothing traps focus. A viewport resize
  re-places an open popover. Its own scroll does not close it.
  - *Rejected:* a popover inside the composer, which an iframe's
    `overflow: hidden` or the Tracker drawer clips; reusing
    `railPopOpen("sess")`, which needs the rail DOM, is absent in compact
    mode, and opens the whole session menu with its permission and MCP cards;
    portaling from the Companion iframe into the parent document, which needs
    cross-document positioning and `postMessage` plumbing for no visible gain.
- **(2511) One composer trigger replaces the decision (38) strip (technical,
  auto-confirmed).**
  - In `dashboard.tmpl` the `composerpills` template's two `.fpill` buttons
    become one trigger: the harness emblem (the `hud-emblem` styling already
    used by `.cc-emblem`) followed by `model · effort`. The template already has `SessionView.Harness` (`agents-plugin-tool/internal/wsdashboard/pageview.go#L44-L51`), so no new view field is needed. It keeps the same
    placement: inside `.cfoot`, outside `{{region . "sline"}}`, so focus and
    the open popover survive SSE swaps.
  - It keeps the same gating: rendered for `{{if or .Hosted .IsChild}}`;
    `disabled` with the lock icon and `js.lead.controls.child` on a child page;
    `disabled` with `js.lead.controls.host` when `CanEditSettings` is false on a non-child page; live sync uses `st.can_control` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl#L426`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-leads.js#L604-L618`).
  - The same trigger serves Main, Compact, and Companion: compact CSS only
    restyles it.
  - `adoptReal` stops mirroring the inert `cc-real-emblem` `<span>`, because
    the trigger now carries the emblem and is the interactive control. Its
    ring and tier handling stay.
  - Retired together:
    - `composerHarness`, `composerHarnessLabel` (which hardcodes harness
      names), `composerCurrent`, `composerEnsurePortal`, `composerPlacePop`,
      `composerClosePop`, `composerDrawPop`, and `composerPick`, plus their
      document listeners and `#fpop-portal` in `dashboard-leads.js`. Only the
      gating that `composerSync` performs moves into the trigger's sync.
    - The `.fpills`, `.fpill*`, and `.fpop*` rules in
      `dashboard-conv-trace.css`.
    - The compact `.fpills` / `.fpill` rules and the `.cc-real-emblem`
      selectors in `dashboard-compact-composer.css`.
    - The `.fpop` rules in `dashboard-layout.css` style file controls (`.froot-pop` and `.opt`) and also match the composer portal created with class `fpop`; they stay for the file controls (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-layout.css#L243-L265`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-leads.js#L518-L522`).
  - *Rejected:* keeping the two pills and adding a third harness pill, which
    leaves three triggers for one card.
- **(2512) Turn-busy gating (technical, auto-confirmed; signal settled by
  (2518)).** The hosted `State` already reports a running turn:
  `Status` is `idle`, `running` (a turn runs), `closed`, or `handed_off`, and
  `Compacting` is set while a compaction is queued or running
  (`agents-plugin-tool/internal/wsagent/runner_state.go#L11-L44`,
  `#L71-L78`). **(2518)** The hosted-lead adapter's `turnBusy` is
  `st.status === "running" || st.compacting`, ORed on the session page (Main,
  Compact, Companion) with `leadWorking()` (`dashboard-composer-status.js`,
  the `convlive` `data-phase`), which leads the next state read during a
  turn. `compactRelayAgentState` already combines the same two signals
  (`dashboard-leads.js:10`). The Session-rail menu uses the same adapter, so
  a row for a session other than the viewed one gates on that session's
  `st.status` too. While `turnBusy` is true:
  - the `[하네스 전환]` button is disabled with a localized idle-only hint
    beside it;
  - pills and the target's model and effort stay pickable, so the user can
    stage and confirm once the turn ends;
  - same-harness model and effort picks stay enabled, because they apply from
    the next turn, as the decision (38) strip allowed.

  A state that turns busy between the read and the click still gets the
  server's `409 conversation_busy`, shown inline as `js.hswitch.err.busy` by
  `harnessSwitchErr` on every surface.
  - *Rejected:* `leadWorking()` alone (no signal for a non-viewed rail row,
    and it misses a compaction); a new busy field on `State` (the existing
    `status` already carries it); disabling same-harness picks during a turn
    (a regression from today's strip).
- **(2513) Effort contract in the shared card (technical, auto-confirmed;
  contract settled by (2519)).** Today the hero labels an empty effort list
  `js.lmenu.effort.unsupported` but still passes the default stop to
  `eff.set([""].concat(efforts), …)`, so the track stays visible; and
  `lmenuEffort`'s `set` appends a value missing from the levels
  (`dashboard-lead-hero.js#L384-L406`, `#L602-L610`). Tracker hides effort
  when the model has `thinking === false` (`supDrawPop`,
  `dashboard-selection.js`). **(2519)** The card's effort levels for the
  selected or staged model are:
  - none when the model's `/support/choices` entry has `thinking === false`
    or the harness lists no effort levels. The card then shows
    `js.lmenu.effort.unsupported`, hides the track and the reset, and sends
    no `effort` field in any payload;
  - otherwise the default stop plus the listed levels.

  The live session's *current* effort, when absent from the levels, stays
  appended so the card shows the real setting (today's behavior). A *staged*
  effort, or one picked before a model change, that the new model does not
  list resets to the default (`""`) and is not sent. `leadEfforts`
  (`dashboard-lead-permissions.js`) stays unchanged for its other callers
  (new session, tier picker).
  - *Rejected:* keeping the lone default stop visible for an unsupported
    model (it offers a choice that does nothing); dropping the appended
    current value (it would hide the session's real setting).
- **(2514) Tracker adapter (technical, auto-confirmed).**
  - *Targets:* every `/support/choices` harness, in the choices' order.
    Unavailable harnesses show as disabled pills with the
    `js.sup.unavail` tooltip, not the `harness_switch` filter: support
    conversations are not leads, and `Support.Select` accepts any available
    support harness (`support.go:943-975`). Pi stays excluded as today
    (`support.go` drops `BackendPi` from `harnesses()`).
  - *Model list:* the harness's `models` from `/support/choices`, plus the
    current value when it is missing.
  - *Same-harness model or effort:* posts `select {model}` or
    `select {effort}` at once, applying from the next message (the existing
    `js.sup.next` hint).
  - *Other harness with an open conversation:* stages target, model, and
    effort. The footer shows the existing replacement warning
    (`js.sup.switch.warn`) with a confirm button (`js.sup.switch.ok`) that
    posts one `select {harness, model?, effort?}`; picking the current
    harness again cancels.
  - *Other harness with no open conversation:* posts `select {harness}` at
    once, as `supPopClick` does today, because nothing is replaced.
    **(2520)** (announced): this exception to staged switching follows from
    (2508)=a, which keeps Tracker's existing `select` semantics; staging
    exists to guard a replacement or a checkpoint rotation, and here neither
    happens.
  - *Gates:* the Tracker card has no `can_control` or child gating, as today.
    A request in flight disables the card.
- **(2515) Tracker retirement (technical, auto-confirmed).** Retired from
  `dashboard-selection.js`:
  - `supPop`, `supDrawPop`, `supDrawModels`, `supPopClick`, `supPickModel`,
    `supPopKey`, `supDrawModelsHi`, `supKnob`, `supModels`, `supFuzzy`, and
    `supPct`;
  - the document click listener that closes the popover.

  `supHarness`, which the hero, the harness switch, lead permissions, new
  session, and the tier picker call, moves to `dashboard-tracker-support.js`
  beside `supChoices`. `dashboard-selection.js` holds nothing else (the
  selector helpers, `supHarness`, and the outside-click listener), so the file
  is deleted and removed from `dashboardScriptFiles` (`pages.go#L110`).

  Also retired:
  - `WsCompactComposer`'s `toolbar.pop` option, `inst.pop`, and `.cc-pop`
    (Tracker is its only `create` caller);
  - `setPickerOpen`'s pop toggling (`aria-expanded` stays);
  - the `.tk .suppop`, `.sp*`, `.knob`, `.ktrack`, `.kdot`, `.kthumb`, and
    `.kends` rules in `dashboard-menus.css`.

  The Tracker toolbar's harness and model buttons both open the shared
  popover.
- **(2516) Session-rail menu keeps the card inline (technical,
  auto-confirmed).** `rpSessMake` (`dashboard-lead-menu.js`) keeps the card
  inline in its setup column, without the popover host, and builds it through
  the same hosted-lead adapter the composer uses. Its `getState`, `getId`,
  `isBusy`, `isLive`, `getGen`, `onUpdated`, and `onError` wiring becomes
  adapter options. `openHarnessSwitcher` (`dashboard-harness-switch.js`, the
  `#qcbox` escape) keeps opening the rail session menu with the switch armed.
- **(2517) One shared stylesheet (technical, auto-confirmed).** A new
  `dashboard-harness-selector.css` in `dashboardStyleFiles` holds the hero
  card rules and the popover host rules. The card rules move out of
  `dashboard-rail-menu.css` and are rescoped from `.lmenu-setup .lmenu-…` to
  the card's own root (`.lmenu-hero`). The tokens the card reads (`--lm-s2`, `--lm-s3`, `--lm-well`, `--lm-wash`, `--lm-tip-bg`, `--lm-tip-fg`, `--lm-seg`) currently come from `.rpop.lmenu-pop, .rpop.lmenu-solo`, with dark-theme overrides (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-menu.css#L9-L33`). In the shared stylesheet they are defined on the card or popover root, so they
  resolve outside `.lmenu-setup`. The rail menu's layout rules that are not
  card rules stay in `dashboard-rail-menu.css`.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Release track: `v0.55.2` on `develop`.
- **No harness names in the new common JS.** Targets come from
  `/support/choices` flags only. `composerHarnessLabel`'s hardcoded names
  retire, and labels come from `permHarness` as the hero does.
- **i18n parity:** each new UI string is added to all 11
  `agents-plugin-tool/internal/wsi18n/tables/*.json` tables. A key that the
  retirement leaves unused is removed from all 11. Current asset references leave `js.sup.nomatch`, `js.sup.search`, `js.sup.noeffort` (only caller `dashboard-selection.js:73`; `js.sup.noefforts` keeps its `dashboard-new-session.js:377` caller), and `js.sup.switch.cancel` unused after Tracker selector retirement. `js.sup.next`, `js.sup.switch.warn`, and `js.sup.switch.ok` occur only there today but are explicitly reused by (2514). `js.lead.controls.model` and `js.lead.controls.effort` occur only in the retiring composer sync/template. Other selector keys retain callers in hero/new-session/Tracker code (search: `rg -n js.sup agents-plugin-tool/internal/wsdashboard/assets`). Both
  `TestEveryUsedKeyIsInTheEnglishTable` and `TestEveryEnglishKeyIsUsed`
  (`internal/wsi18n/keys_test.go`) pass.
- **Preserved gates:**
  - hosted-lead `can_control` gating (non-local viewers see the disabled
    trigger with the host tooltip);
  - the child read-only lock (no popover opens);
  - external and handed-off sessions render no trigger;
  - `harness_switch` filtering for hosted targets (`werk` is never a target or
    a switchable source; `harnessSwitchCurrentSupported`);
  - `leadGone` hides or disables the trigger as `composerSync` does now;
  - the hero's `leadActions` and `switchingIds` double-submit guards and the
    `isLive(gen)` staleness guard.
- **Out of scope:** any Go handler, route, or payload change; a Permission or
  MCP control in the composer popover; unattended harness failover;
  cross-harness model auto-mapping; changing the `#qcbox` escape flow.

## Prior Art

- `lmenuHero` and its helpers (`dashboard-lead-hero.js`): the canonical card,
  staging, and confirm flow.
- `harnessSwitchChoices`, `harnessSwitchCurrentSupported`, and
  `harnessSwitchErr` (`dashboard-harness-switch.js`): target filtering and
  error mapping.
- `rpSessMake` (`dashboard-lead-menu.js`): the current hero host wiring.
- `lmenuFloat` (`dashboard-lead-hero.js`): viewport-clamped fixed placement.
- `WsCompactComposer.create` / `adoptReal` (`dashboard-compact-composer.js`):
  the Tracker card toolbar and the compact restyle of the session composer.

## Prior Decisions

- a273407b6 (2026-12-01, commit): "Behavior preserved: same endpoints and payloads (settings, settings/dashboard-control, conv_history_access, harness switch with provider lookup, stop/archive/close)" — bearing: constrains
- 636b3608 (2026-12-01, commit): "unified Harness Switch + Model/Effort into one top hero card with dynamic title/CTA" — bearing: supports
- 261108-feat-ws-tracker-support-agent-chat (2026-11-08, Decisions): "the harness, model, and effort selection is a chip under the composer that opens a popover" — bearing: supports
- 04024e9f (2026-12-05, commit): "Standalone composers use optional isBusy/onFollowUp/onSteer callbacks with setRunning fallback" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | assets/dashboard-lead-hero.js, dashboard-leads.js, dashboard-selection.js, dashboard.tmpl, pages.go, CSS and 11 locale tables |
| scope.surface | cross-module | shared frontend spans session, rail, compact and Tracker hosts |
| scope.new_public_symbol | no | no new wire endpoint or exported Go symbol planned |
| scope.new_type_contract | yes | adapter selection, gates, apply and commit contract in (2509) |
| scope.test_surface | existing | frontend-harness-switch.test.js, frontend-compact-composer.test.js, composer_controls_browser_test.go, pageview_band_test.go |
| complexity.reuse_points | confirmed | lmenuHero, lmenuFloat, supHarness, WsCompactComposer.create/adoptReal inspected |
| complexity.side_effect_risk | high | selection changes live settings and can replace conversations or rotate checkpoints |
| risk.correctness | high | staging, provider lookup, busy signals and stale responses cross four hosts |
| risk.fit | moderate | rail styling, compact placement and Tracker replacement semantics must survive |
| risk.test | high | two-pill browser fixtures need updates across iframe, focus, SSE and disabled gates |
| risk.security_or_contract | moderate | preserve child and host-control gates while reusing settings/switch routes |

## Phases

### Phase 1: Shared card, popover host, and the session-page composer (Main, Compact, Companion) plus the rail menu

Deliver decisions (2507), (2508), (2509), (2510), (2511), (2512) with
(2518), (2513) with (2519), (2516), and (2517) for hosted sessions:

1. Generalize `lmenuHero(o)` into the adapter-driven card (2509) and apply the
   `thinking: false` suppression (2513).
2. Add `dashboard-harness-popover.js` with the hosted-lead adapter and the
   body-portal popover host (2510), and register it and
   `dashboard-harness-selector.css` in `pages.go`. Update
   `TestDashboardAssetSourceAssembly`'s expectations.
3. Rewire `rpSessMake` to the hosted-lead adapter (2516); the rail menu shows
   and behaves as before.
4. Replace `composerpills` with the single trigger (2511), retire the
   decision (38) picker code and CSS, drop the `adoptReal` emblem mirror, and
   wire the trigger to the popover with turn-busy gating (2512).
5. Move the hero card CSS into the shared stylesheet (2517).
6. Make the i18n additions and removals in all 11 tables.

Deferred to Phase 2: the Tracker chat and the `dashboard-selection.js`
retirement.

**Verification:**
- `node --test` (new or extended suites next to
  `internal/wsdashboard/frontend-harness-switch.test.js` and
  `frontend-compact-composer.test.js`):
  - the adapter card on the hosted-lead adapter: a same-harness model pick and
    an effort pick each post one `/agents/<id>/settings` with only that field;
  - picking another pill stages the target without posting; `[하네스 전환]`
    posts one `/agents/<id>/harness` with `{harness, model?, effort?,
    provider?}`; the current pill cancels the staging;
  - `harness_switch: false` and `available: false` harnesses never appear as
    targets; a `werk` source shows no pills;
  - `thinking: false` or an empty effort list gives the unsupported effort
    state with the track hidden and no `effort` in the payload; a staged
    effort the newly picked model does not list resets to the default and is
    not sent; the live current effort missing from the levels stays shown
    (2519);
  - `st.status === "running"`, `st.compacting`, or a working `leadWorking()`
    each disable only the confirm button and show the hint, including on a
    rail row for a non-viewed session; `409` maps to `js.hswitch.err.busy`
    inline (2518);
  - the child trigger is disabled with the lock and opens nothing; the
    non-local trigger is disabled with the host tooltip; external and gone
    sessions have no trigger;
  - an unchanged redraw records zero mutations;
  - `adoptReal` no longer adds `.cc-real-emblem`, and destroy still undoes
    everything else.
- Go: update `fragment_route_test.go` and `pageview_band_test.go` for the new
  trigger markup. `go test -race -count=1 ./internal/wsdashboard/...
  ./internal/wsi18n/...` passes, and `GOOS=windows go vet ./...` passes.
- Real Chromium (Playwright via `WS_PLAYWRIGHT_MODULE`). Rewrite the
  existing two-pill coverage for the single trigger:
  `TestComposerControlsAndMeterBrowser` /
  `testdata/composer-controls-and-meter.browser.cjs` (two-pill assertion at
  line 81, settings/SSE flow at lines 215-233);
  `TestCompanionMessengerPolishBrowser` /
  `testdata/companion-messenger-polish.browser.cjs` (pill layout, lines 61-63
  and 122-123); and `testdata/conv-ux-restyle-live-polish.browser.cjs`
  (footer overflow, lines 53-76). `TestCompactComposerBrowser` /
  `testdata/compact-composer.browser.cjs` has no `.fpills` reference today;
  extend it for the compact trigger. Together they cover:
  - Main at 1280×800, Compact `frame=1&compact=1` at 360×640, and the
    Companion Messenger iframe at its 320px minimum width: the popover opens
    from the trigger, lies fully inside the (iframe) viewport, and scrolls the
    model list when height-constrained; the first open in the compact frame
    shows every target pill and the model list without a prior rail visit;
    Escape and an outside click return focus to the trigger, and Tab out
    closes it with focus left where the Tab moved it;
  - same-harness model and effort apply through `/settings`;
  - cross-harness staging plus `[하네스 전환]` goes through `/harness`
    (stubbed routes record the requests);
  - the confirm button is disabled during a running turn;
  - child and non-local pages show the disabled trigger;
  - the Session-rail right-click menu hero still works end to end.
- Visual: captures of the composer popover (Main, Compact, Companion) and of
  the rail-menu hero, compared side by side against
  `ai-docs/assets/mockups/261201/rail-context-menu-redesign/index.html`'s hero
  card (same header, pills, model field, effort track, footer), dark and
  light.

### Result (967e31b3) - 2026-12-06

- Landed the adapter-driven hero, shared stylesheet/body portal, single hosted
  composer trigger, rail adapter, busy confirmation gate and effort contract.
  Removed the split composer picker, duplicate compact emblem and unused icons.
- Verification: harness/compact/approval Node cases passed (68 cases in the
  combined run); compact-agent relay passed separately (9 cases). The portal
  Chromium fixture passed Main 1280x800, Compact 360x640 and Companion iframe
  320x640, including actual wire requests, focus, scrolling, role gates and
  zero real-DOM mutations on an unchanged redraw. The existing composer and
  Companion Chromium fixtures and affected Go source/fragment/band checks
  passed within the focused race run; its sole failure was live-polish's
  unrelated wbonly toggle, reproduced at exact fork base.
- Compared /private/tmp/harness-popover-shots/comparison-dark.png and
  comparison-light.png vs
  ai-docs/assets/mockups/261201/rail-context-menu-redesign/index.html:
  match in header, pills, stacked model/effort fields, reset and footer.
  The reference is dark-only; light uses the project's canonical light tokens.
  Choices, text language and the added default effort stop differ as designed.
- Full race command attempted: i18n passed; dashboard has exact-base failures
  in the missing folder-plus icon, companion gesture catalogs and obsolete
  send-wiring assertion, then a 10-minute timeout in whiteboard sanitization.
  The unrelated warm-session loading/compact assertion also reproduces at
  the exact base. These baseline findings remain for the parent.
- Decisions: retained template name composerpills to preserve render callers;
  fragment slot now targets composer-harness. Added missing fixture siblings
  rather than production defensive guards. T0 routes/payloads remain unchanged.
- Independent review and Windows vet cover both phases after Phase 2.
- omitted: none from Phase 1 implementation; full-suite green is blocked by
  the baseline findings above.

#### Edition (7ccdf0f0) - 2026-12-06

- Kept unavailable hosted sources' model/effort controls disabled; the shared
  portal uses an explicit fixed-width placement option while other floating
  layers retain their anchor sizing. Added actual Shift-Tab-out, resize and
  own-scroll coverage. Fixture extraction now names its source modules rather
  than depending on a removed comment.

### Phase 2: Tracker adapter and retirement of the Tracker selector

Depends on Phase 1's adapter card and popover host. Deliver decisions (2514)
and (2515):

1. Add the Tracker adapter in `dashboard-tracker-support.js` and open the
   shared popover from the Tracker toolbar's harness and model buttons.
2. Move `supHarness` beside `supChoices`.
3. Retire `dashboard-selection.js`'s selector code, then delete the file and
   its `pages.go` entry (nothing else lives in it), `WsCompactComposer`'s
   `toolbar.pop` / `.cc-pop`, and the `.tk .suppop` / `.sp*` / knob CSS in
   `dashboard-menus.css`.
4. Make the i18n removals for retired `js.sup.*` keys in all 11 tables.

**Verification:**
- `node --test`:
  - Tracker adapter: a same-harness model or effort posts one
    `/support/stores/<store>/select` with only that field;
  - with an open conversation, another harness stages and shows
    `js.sup.switch.warn`, and confirm posts one
    `select {harness, model?, effort?}`;
  - with no conversation, a harness pick posts `select {harness}` at once;
  - unavailable harnesses are disabled pills;
  - `thinking: false` suppresses effort;
  - update the `frontend-compact-composer.test.js` and `support_chat_test.go`
    expectations for the retired `toolbar.pop`, the
    `testdata/compact-composer.browser.cjs:50` fixture
    (`cc.pop.className += ' suppop'`), and `asset_source_test.go:44`, which
    lists `dashboard-selection.js`; refresh the stale `.knob`/`supKnob`
    comment at `dashboard-tier-picker.js:236` (the new-session knob keeps its
    own `.rpop.ns-modal .ns-knob` rules in `dashboard-new-session.css`).
- Real Chromium: the Tracker drawer chat opens the shared popover inside the
  viewport at a narrow drawer width; the replacement flow (stage, warn,
  confirm) replaces the conversation through stubbed `select` routes; Escape
  and outside click close it with focus back on the toolbar button.
- Visual: a Tracker popover capture side by side with the Phase 1 rail-menu
  hero capture.
- `go test -race -count=1 ./internal/wsdashboard/... ./internal/wsi18n/...`
  and `GOOS=windows go vet ./...` pass.


### Result (7ccdf0f0) - 2026-12-06

- Landed the Tracker adapter and shared popover on both toolbar buttons.
  Same-harness picks retain field-only select requests; another harness with
  a conversation stages a replacement warning and commits once, while an
  empty conversation applies the harness immediately. Unavailable entries
  remain disabled, effort support follows the selected model, and requests
  disable the card until completion.
- Moved supHarness beside supChoices; deleted dashboard-selection.js and its
  asset entry, the compact-composer pop option/node/styles and retired Tracker
  selector/knob CSS. Removed all retired keys in all 11 locales, including
  js.sup.chip.tip discovered by the unused-key audit. New-session effort and
  permission controls retain their independent implementations.
- Verification: 87 selected Node cases passed across the hosted and Tracker
  adapters, compact composer, approval/agent state, rail/permission controls
  and session-switch fixtures. The independently reproduced baseline
  resetSession loading assertion was excluded using --test-skip-pattern.
  After extracting the oversized permission fixture, its suite passed again.
  All touched authored JS/CJS/CSS/Go modules are below 40,960 bytes.
- Focused dashboard race tests passed for asset assembly, session fragments,
  frame/page bands, sline and support chat. Full wsi18n race tests passed:
  go test -race -count=1 ./internal/wsi18n/.... Windows cross-vet passed:
  GOOS=windows go vet ./.... Package-asset generation passed.
- Five affected Chromium wrappers passed together under the race run:
  TestHarnessPopoverBrowser, TestTrackerHarnessPopoverBrowser,
  TestComposerControlsAndMeterBrowser, TestCompanionMessengerPolishBrowser
  and TestCompactComposerBrowser. The shared portal covers Main 1280x800,
  Compact 360x640 and Companion iframe 320x640 with cold choices, requests,
  narrow placement/model scrolling, nested Escape, outside/Tab focus,
  resize and unchanged-redraw mutation checks. Tracker covers its narrow
  drawer, both anchors, unavailable pills and conversation replacement.
- Compared /private/tmp/harness-popover-shots/tracker-comparison-dark.png
  and tracker-comparison-light.png vs the rail-dark.png and rail-light.png
  captures in that directory: match in shared card structure and styling.
  Phase 1's reference comparison remains valid; the approved mockup itself
  has only a dark palette.
- Independent code-review-lite: clean, no actionable Critical or Important
  findings, exact range 25bec9327ea333358f767b38d9e2929519fd5698..
  7ccdf0f07a19801e0be1da3ba5b680e8e1335db6. Full report:
  /Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@e5bc9667/review-paths/5016d6c2-01-findings.md.
  The read-only reviewer inspected contracts and tests but could not execute
  Node through its allowlist; no second review was allocated.
- Final hygiene: changed files are LF-only; zero added time.Sleep calls;
  agents-plugin-tool/go.mod remains go 1.23.0; git diff --check passes.
  Removed temporary frontend/node_modules and all 30 untracked generated
  .mjs bundles, preserving tracked assets.
- Unresolved baseline findings: the full dashboard race suite is not green.
  TestLucideIconsAreVendoredWithTheirLicense (folder-plus),
  TestCompanionClickOnlyGesturesNeverDirected,
  TestCompanionPackForRendererAndPersona and
  TestConversationSendRearmsBottomFollow fail unchanged at the exact fork
  base; the full run also timed out in whiteboard sanitization.
  TestConvUXRestyleLivePolishBrowser's wbonly toggle and the warm-session
  loading/compact assertion reproduce at that base too. Full-base export:
  /private/tmp/composer-base-go; earlier warm-session reproduction:
  /var/folders/qz/mxbhy9fs5zq_ymx5vr1_ztv80000gn/T/composer-baseline-9p8mcyk5.
  The legacy dashboard.tmpl remains 169,907 bytes (170,633 at the fork),
  so the strict source-size check has this pre-existing template exception.
- Decisions: retained existing T0 wire contracts; split legacy test fixture
  support into sibling files to meet the source-module size limit. No
  unrelated baseline behavior was changed to obtain a passing run.
- omitted: full-suite green is unavailable due to the baseline findings;
  independent reviewer execution/screenshot comparison was unavailable;
  push, merge and worktree release were excluded by the task.
