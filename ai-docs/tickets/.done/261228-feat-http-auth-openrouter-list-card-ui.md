---
title: HTTP Auth 목록 점선 카드 1초 홀드 기반 공용 OpenRouter 키 등록 UI 개편
related:
  261228-feat-ws-curl-openrouter-first-class-linked-slot: supersedes Settings new-slot modal OpenRouter link entry (10037)/(10058) while preserving backend contract, Edit flow, and security invariants
  261213-chore-wire-pure-node-dashboard-tests-into-verify: soft landing order, no hard prerequisite; it also edits frontend-settings-account-rework.test.js, so whichever lands second rebases
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 8039289bb816f9fb
sage-review-design-reviewed: 8039289bb816f9fb
promoted: 2026-12-28
completed: 2026-12-28
---

# HTTP Auth List Dashed-Card 1-Second Hold Registration for Shared OpenRouter Key

## Background

`261228-feat-ws-curl-openrouter-first-class-linked-slot` (v0.57.1) replaced the implicit default-shared `provider:openrouter` credential bridge with an opt-in explicit-grant linked HTTP Auth slot backed by the canonical Account OpenRouter key.

In live v0.57.1 dogfood verification on 2026-12-28 (`(10102)=ok`), the linking flow worked end-to-end, but placing the one-time **"Use Account OpenRouter key"** toggle inside the general **"Add slot"** modal clutters a modal users open repeatedly for ordinary credentials. When the Account key is missing, the modal still shows that toggle, disabled, with a pointer to Account (`frontend/src/http-auth-modal.ts#L1275-L1287`, `#L1794`).

This ticket refines the Settings UI only (v0.57.2, strict T0): remove the one-time OpenRouter link toggle from the Add Slot modal and replace it with a single dashed empty-slot placeholder card inside the HTTP Auth slot list featuring a **1.0-second press-and-hold** registration button (`계정의 공용 OpenRouter 키 등록하기` in Korean), while preserving the existing backend API, Edit flow, and security invariants verbatim.

## Decisions

- **(10105) [policy] Unconfigured Account key dashed-card behavior:** When no linked OpenRouter slot exists and the Account OpenRouter key is not yet saved (`linked_key_configured === false`), still render the dashed placeholder card in a guided/disabled state with a short hint directing the user to save an OpenRouter key in Account settings first and a clickable button/link that navigates to the Account OpenRouter section (`ctx.selectSection("account", "openrouter")`); do not show an active 1.0-second hold registration button while unconfigured.
  - *Rejected:* Hiding the dashed card entirely until an Account key is configured (reduces discoverability of single-key sharing from the HTTP Auth page).
- **(10106) [policy] Release target:** Target `v0.57.2` on `develop`; do not hold or re-cut `release/0.57.1`.
  - *Rejected:* Cherry-picking into `release/0.57.1` and re-running release CI (v0.57.1 is already past 11-locale release notes and its current linked-slot UI works end-to-end).
- **(10107) [policy] Skip separate interactive mockup:** Proceed directly to implementation without an interactive HTML mockup because the change reuses existing Settings dashed-card and hold-confirm primitives with an owner-specified Korean button label.
  - *Rejected:* Running a separate mockup review round before ticket drafting.
- **(10108) [technical] Zero-backend T0 contract, 1.0s `WsHoldConfirm` reuse, Account chip redirect, Edit retention, and collision error:**
  - **Zero backend/API changes (T0):** Reuse `GET /api/http-auth/slots` (which already exposes top-level `linked_key_configured` even when `slots` is empty), `POST /api/http-auth/registrations` (mint single-use write nonce), and `POST /api/http-auth/save` (with exact linked payload below).
  - **Supersedes `(10037)` / `(10058)` Settings modal creation entry** from `261228-feat-ws-curl-openrouter-first-class-linked-slot`: remove the Add Slot modal's `"Use Account OpenRouter key"` toggle and new-slot `linked_provider` open path (`canOfferLink` / `selectLink` / modal linked checkbox). Keep **Edit mode** (`slot_id` present) for already-linked OpenRouter slots intact (secretless, locked origin `https://openrouter.ai` and `bearer` method, owner can still narrow/widen path prefix and edit alias/visibility per `(10060)`).
  - **1.0-second press-and-hold reuse:** Attach the existing global `window.WsHoldConfirm.attach(...)` controller (`assets/hold-confirm.js`) with `duration: 1000` (pointer press + Space/Enter keyboard hold, fill progress animation, early-release / Escape / blur / visibility cancel). The controller confirms on release after the full duration, not at the 1.0-second mark, and it does not check `isTrusted` or in-flight state; the card supplies both guards the way the delete strip does (`dashboard-settings-http-auth.js#L338-L355`, `#L378-L380`). Keep slot delete hold at `duration: 1500`.
  - **Account settings chip redirect:** When the Account OpenRouter key is configured but not yet linked, clicking the Account settings status chip navigates to the HTTP Auth section and focuses/scrolls to the dashed placeholder card instead of opening the Add Slot modal. (Already-linked chip keeps navigating to HTTP Auth; unconfigured chip remains disabled.)
  - **Collision & error handling:** Completing the 1.0-second hold registers the standard slot (`slot: "openrouter"`, `alias: "openrouter"`, `visibility: "explicit-grant"`, `auth_method: "bearer"`, `target_url: "https://openrouter.ai/"`). If `POST /api/http-auth/save` fails (e.g., name/alias collision with an existing regular `openrouter` slot, `linked_key_missing` race, or nonce/network error), display a clear inline error on the dashed card and reset the hold control cleanly without silent failure.
- **(10109) [announced] Standalone ticket route:** Because this UI refinement spans TypeScript modal source, Settings JS/CSS, Account section wiring, 11-locale i18n tables, and browser/unit tests (>2 files), track and execute it as a standalone `ready/` ticket rather than a surgical delegate.
- **(10110) [technical, auto-confirmed from grounding] Focus waits for the list:** `focus("openrouter")` is remembered until the next successful `/slots` load has rendered, then applied once; `teardown()` drops a target still pending, so a failed load cannot move focus on a later visit. If the active search hides the dashed card, or the active filter or search hides the linked row, reset both first.
  - *Rejected:* Focusing right after `selectSection`, as Account does; the HTTP Auth panel loads slots asynchronously and `renderList()` replaces every row, so the target would be missing or lost.
- **(10111) [technical, auto-confirmed from grounding] Neutral hold fill:** The registration hold uses a `--wb-primary` tinted fill, with the same reduced-motion handling as the delete hold.
  - *Rejected:* Reusing `.hs-hold` unchanged; its `--wb-fail` fill marks destructive actions.
- **(10112) [technical, auto-confirmed from grounding] One refresh signal:** On success the card dispatches `ws:http-auth-changed` with `{action: "saved", slot}`, as the modal and linked-slot delete already do. The list and a mounted Account panel each reload once from it.
  - *Rejected:* Calling `load()` and an Account refresh directly; it reloads the list twice or misses Account.
- **(10113) [technical, auto-confirmed from grounding] Read back after a failure:** A failed registration re-reads `/slots` once and keeps the inline error until the next hold starts or the section closes. If the Account key is gone the card turns to the guided state, and if the save landed but its response was lost the linked row appears.
  - *Rejected:* Showing the error alone; a lost response would leave a card offering to create a slot that already exists.

## Prior Decisions

- 261228-feat-ws-curl-openrouter-first-class-linked-slot (2026-12-28, Decisions (10037)): "HTTP Auth modal (`frontend/src/http-auth-modal.ts`) adds an owner-only "Use Account OpenRouter key" option" — bearing: contradiction-candidate
- 261228-feat-ws-curl-openrouter-first-class-linked-slot (2026-12-28, Decisions (10058)): "A link is created only from the Settings-opened new-slot form." — bearing: contradiction-candidate
- 261228-feat-ws-curl-openrouter-first-class-linked-slot (2026-12-28, Decisions (10036)): "owner-only link creation (never auto-created, never agent-proposable via `http_auth.request_secret`)" — bearing: constrains
- 261228-feat-ws-curl-openrouter-first-class-linked-slot (2026-12-28, Decisions (10059)): "The Account chip reads the same view when its section opens and after a key or link change; there is no polling." — bearing: constrains
- 19e0739ea5 (2026-12-28, commit): "Both entry points use the same trusted registration flow so a lead proposal cannot create a link or request an Account secret." — bearing: constrains
- 06de597149 (2026-12-17, commit): "Keep the 1500 ms default for destructive controls and snapshot duration once for both the timer and CSS." — bearing: supports

## Constraints

- **Compatibility Tier: T0 (transparent).** No Go HTTP route, store schema, wire field, or on-disk credential format changes. Older/newer binaries remain fully compatible and Row 139 in `ai-docs/manuals/release-compatibility.md` requires no schema change. Its sentence "The Settings link modal prefills `openrouter`" goes stale: add that from `v0.57.2` the HTTP Auth list card fixes that name instead.
- **No polling:** Refresh `linked_key_configured` and slots only on section open and after registration/delete/Account key mutations, preserving `(10059)`.
- **Styling:** Keep real HTTP Auth slot rows tonal/borderless per `ai-docs/manuals/dashboard-style.md`; apply dashed border strictly to the single empty-slot placeholder card (following the existing `.preferences-add` precedent in `dashboard-settings-preferences.css`).
- **i18n parity:** Update all 11 locale tables (`agents-plugin-tool/internal/wsi18n/tables/{de,en,es,fr,it,ja,ko,pt-BR,ru,zh-Hans,zh-Hant}.json`); Korean button text must be exact: `계정의 공용 OpenRouter 키 등록하기`. Remove modal-only keys only if no remaining caller references them.
- **Preserved from `261228-feat-ws-curl-openrouter-first-class-linked-slot`:** `(10035)` canonical `wscred` storage and empty-material linked slot; `(10036)` security invariants (no `provider:openrouter` fallback, `explicit-grant` default, no raw secret exposure); `(10053)`–`(10057)` downgrade notes, runtime linked shape, Session Controls grants, `linked_provider: "openrouter"` API contract, pre-DNS refusal on unregistered host; the `(10058)` refusals of a link save that carries a `request_id` or has no Account key; `(10059)` `GET /api/http-auth/slots` top-level `linked_key_configured` without polling; `(10060)` Edit-mode path-prefix narrowing/widening on `https://openrouter.ai:443` without re-entering a secret.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*`)
- Convention: ai-docs/manuals/dashboard-style.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`)
- **Out of scope:** Creating multiple linked OpenRouter slots from the UI, custom pre-registration path-prefix pickers on the dashed card (post-registration Edit handles path tuning), or any backend API/store modifications.

## Prior Art

- `agents-plugin-tool/internal/wsdashboard/assets/hold-confirm.js` + `dashboard-hold-confirm.css`: global `window.WsHoldConfirm.attach(...)` press-and-hold controller with pointer + Space/Enter keyboard hold and Escape/blur/visibility cancel (already loaded in Settings bundle before `dashboard-settings-http-auth.js` in `script_bundles.go`). The existing `.hs-hold` fill is `--wb-fail` tinted (`dashboard-settings-http-auth.css#L119-L128`).
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-http-auth.js`: existing `post("registrations", ...)` nonce helper (used by delete), `ctx.selectSection("account", "openrouter")` navigation hook, and `linked_key_configured` consumption from `GET /api/http-auth/slots`.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-sections.js`: existing `state.account.focus(provider)` cross-section focus hook pattern to mirror for `state.httpAuthPanel.focus(target)`.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-preferences.css`: `.preferences-add` dashed-border empty/add slot styling precedent.

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | frontend/src/http-auth-modal.ts, wsdashboard/assets/dashboard-settings-{http-auth,account-runtime,account,sections}.js, dashboard-settings-http-auth.css, 11 wsi18n tables, 4 test files |
| scope.surface | cross-module | modal, HTTP Auth panel, Account panel and section coordinator |
| scope.new_public_symbol | no | focus is a method on the internal panel object; HTTPAuthOpenOptions.linked_provider is removed |
| scope.new_type_contract | no | no wire, store or route change per (10108) |
| scope.test_surface | existing | http-auth-modal.test.cjs, http-auth-settings.test.cjs, frontend-settings-account-rework.test.js, http-auth-capture.browser.cjs |
| complexity.reuse_points | confirmed | WsHoldConfirm.attach, post() nonce helper, errorKey, ws:http-auth-changed, Account focus pattern |
| complexity.side_effect_risk | moderate | the hold creates a credential slot and changes the Account chip and modal entry |
| risk.correctness | moderate | async load and focus order, release-to-confirm timing, in-flight and failure readback |
| risk.fit | moderate | dashed placeholder is an exception to the borderless style; hold reused for a non-destructive action |
| risk.test | moderate | four existing suites pin the modal toggle and chip behavior being removed |
| risk.security_or_contract | moderate | owner-only link creation (10036) now rests on the card's trusted-gesture gate; backend checks unchanged |

## Phases

### Phase 1: Replace Add-Slot OpenRouter Toggle with HTTP Auth List Dashed Card and 1s Hold Registration

#### Goal

Move shared OpenRouter linked-slot creation out of the Settings Add Slot modal into a single dashed empty-slot placeholder card in the HTTP Auth slot list with 1.0-second press-and-hold registration (or a guided Account-settings link when the Account key is not yet saved), align the Account settings unlinked chip to focus that card, and update all 11 locale tables and frontend/browser tests.

#### Exact UI & Wire Contract

1. **Remove Add-Slot modal OpenRouter link entry (`agents-plugin-tool/frontend/src/http-auth-modal.ts` and `dashboard-http-auth-modal.css`):**
   - Remove the new-slot `"Use Account OpenRouter key"` toggle/checkbox, `canOfferLink`, `selectLink`, new-slot `/slots` `linked_key_configured` lookup, and new-slot `opts.linked_provider` entry handling, with the state only they use (`unlinkedDraft`, `linkedKeyConfigured`, `els.linkToggle`) and the new-slot `linked_provider` branch of `buildSaveBody`.
   - The toggle uses the shared `.d-ha-chk` style; `dashboard-http-auth-modal.css` has no toggle-only rule to remove.
   - Preserve **Edit mode** (`slot_id` present) for already-linked slots (`existing.linked_provider === "openrouter"`): secretless (`secretKinds`/`needsNewSecret` empty, `protectedChanged` false), locked origin `https://openrouter.ai` and `bearer` method, editable path prefix/alias/visibility, and save payload preserving `slot_id` without re-sending `linked_provider`.
   - Keep Lead-request approval and Forge modes unchanged.

2. **Dashed empty-slot placeholder card in HTTP Auth slot list (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-http-auth.js` and `.css`):**
   - After `GET /api/http-auth/slots` has loaded (`state.slots` set; it stays null while loading and on 401/403/404), render whenever no existing slot in `slots` has `linked_provider === "openrouter"`, including when `slots` is empty (must not be suppressed by the empty-slots branch; hide only when an active user search query does not match `"openrouter"` / card text; the segment filters never hide it).
   - **Configured state (`linked_key_configured === true`):**
     - Render dashed placeholder card explaining that the shared Account OpenRouter key can be linked for `https://openrouter.ai/` (explicit-grant, no duplicate secret entry).
     - Render primary action button (`ko`: `계정의 공용 OpenRouter 키 등록하기`, localized in all 11 locales) wired to `window.WsHoldConfirm.attach(...)` with `duration: 1000`, hold-fill progress CSS, trusted pointer/keyboard gating and `data-ws-dom-exclude="1"` as on the delete strip, early-release/Escape/blur cancel, and in-flight guard. Fill color per `(10111)`. If `WsHoldConfirm` is missing, disable the button and show the existing `js.http_auth.store.unavailable` text in the card.
     - On hold confirm (release after the full 1.0 second), execute the exact existing two-step wire flow:
       1. `POST /api/http-auth/registrations` with body `{}` to mint a single-use `nonce`.
       2. `POST /api/http-auth/save` with exact body:
          ```json
          {
            "nonce": "<single-use nonce>",
            "linked_provider": "openrouter",
            "profile": {
              "slot": "openrouter",
              "alias": "openrouter",
              "visibility": "explicit-grant",
              "auth_method": "bearer",
              "target_url": "https://openrouter.ai/"
            }
          }
          ```
       3. On success, announce the saved slot per `(10112)`; the list reloads `GET /api/http-auth/slots` (dashed card disappears and normal linked row renders) and a mounted Account panel refreshes its linked status.
       4. On failure (e.g., duplicate `openrouter` slot/alias collision, `linked_key_missing` race, or request failure), render a clear localized inline error message inside the dashed card and reset the hold control cleanly, per `(10113)`. Map codes with the existing `WsHTTPAuthModal.errorKey`; a duplicate name or alias returns 409 `conflict`. For `conflict` the card shows its own message naming the remedy, since the name is fixed here and slot names are read-only in Edit: delete the conflicting slot, or change its alias when only the alias collides.
   - **Unconfigured state (`linked_key_configured === false`):**
     - Render the dashed placeholder card in a guided/disabled visual state with a short hint stating an OpenRouter key must first be saved in Account settings, no active 1.0-second registration hold button, and a clickable action button/link (trusted click) invoking `ctx.selectSection("account", "openrouter")`.
   - Expose a `focus(target)` hook (mirroring Account's `focus(provider)`) so navigating with target `"openrouter"` scrolls to and focuses/highlights the dashed card (or the linked OpenRouter row if already linked), timed per `(10110)`.

3. **Account settings chip & section coordinator alignment (`dashboard-settings-account-runtime.js`, `dashboard-settings-account.js`, `dashboard-settings-sections.js`):**
   - In `dashboard-settings-account-runtime.js`, change the configured-but-unlinked chip click handler from opening the Add Slot modal (`openHTTPAuthRegistration({ entry: "settings", linked_provider: "openrouter" })`) to calling `selectSection("http_auth", "openrouter")`.
   - In `dashboard-settings-account.js`, drop the obsolete `window.openHTTPAuthRegistration` check from the `watchLinks()` guard (`#L78`); the chip no longer opens the modal.
   - The already-linked chip also calls `selectSection("http_auth", "openrouter")`, which focuses the linked row. Keep the unconfigured+unlinked chip disabled.
   - In `dashboard-settings-sections.js`, forward optional focus target when switching to `http_auth` (`state.httpAuthPanel.focus(target)`), mirroring `state.account.focus(provider)`. `dashboard-settings.js` needs no edit: it already creates the panel and passes `selectSection`.

4. **Translations & generated assets:**
   - Add/update all 11 locale tables (`agents-plugin-tool/internal/wsi18n/tables/*.json`) with consistent copy for the dashed card title/description, 1.0s hold button (`ko`: `계정의 공용 OpenRouter 키 등록하기`), hold-progress/unconfigured hint, Account jump button, and inline conflict/failure message. New keys go under `js.http_auth.`, which `wsi18n/http_auth_test.go` checks in every locale. `js.http_auth.modal.link_openrouter` loses its only caller and is removed; `js.http_auth.modal.err.linked_key_missing` and `.linked_requires_settings` stay.
   - Rebuild compiled classic TS bundles (`node agents-plugin-tool/frontend/build.mjs --install`) and regenerate embedded package assets (`python agents-plugin-tool/scripts/generate-package-assets.py`) if tracked assets/manifests change.

#### Verification

Run the `go test` commands from `agents-plugin-tool/`.

- **Frontend build & contracts:**
  - `node agents-plugin-tool/frontend/build.mjs --install`
  - `npm run --prefix agents-plugin-tool/frontend verify`
  - `go test ./internal/frontendcontract/...`
  - `go test ./internal/wsi18n/...`
- **Unit & asset tests (update existing suites):**
  - Update `http-auth-modal.test.cjs` (verify no OpenRouter link toggle in Add Slot mode; verify linked Edit mode remains secretless with editable path prefix/visibility).
  - Update `http-auth-settings.test.cjs` (verify dashed card renders in configured & unconfigured states including empty slot list, 1.0s hold duration + early-release cancel, exact nonce + `/save` payload, card disappearance after link, inline collision error, Account-jump action when unconfigured, `focus("openrouter")` applied after the load with filter/search reset per `(10110)`, one `ws:http-auth-changed` dispatch per `(10112)`, `/slots` re-read with the error kept until the next hold per `(10113)`, and the disabled button when `WsHoldConfirm` is missing).
  - Update `frontend-settings-account-rework.test.js` (the unlinked chip calls `selectSection("http_auth", "openrouter")` on a trusted click and never calls `openHTTPAuthRegistration`). It is not in `frontend/test-node-suites.mjs`, so run it directly: `node --test agents-plugin-tool/internal/wsdashboard/frontend-settings-account-rework.test.js`
  - Update `http_auth_modal_asset_test.go` and `http_auth_settings_asset_test.go` as needed.
  - Run: `go test ./internal/wsdashboard -run "TestHTTPAuthModalContracts|TestHTTPAuthSettingsStoreContracts|TestHTTPAuthRequestCardContracts|TestHTTPAuthModalShipsInDashboardAndSettings|TestHTTPAuthStoreAndRequestCardsShip"`
- **Targeted Playwright browser acceptance (`TestHTTPAuthCaptureBrowser` / `testdata/http-auth-capture.browser.cjs`):**
  - Update the browser harness to cover:
    1. Add Slot modal has no OpenRouter linked toggle.
    2. Unconfigured Account key -> dashed placeholder card shows guided state + Account jump button (navigates to Account OpenRouter section); no active register button.
    3. Configured Account key (unlinked) -> Account chip navigates to HTTP Auth section and focuses the dashed card (no modal opened); short hold cancels without saving; release after a full 1.0s hold posts exact `/registrations` + `/save` linked payload, removes dashed card, and displays the linked slot row.
    4. Existing linked slot row Edit still works secretlessly and updates path prefix/visibility.
    5. Collision with an existing manual `openrouter` slot shows an inline error on the dashed card.
  - Run targeted only (per frontend fast-verify policy): `go test -tags browser ./internal/wsdashboard -run TestHTTPAuthCaptureBrowser`

### Result (01cae2c21e) - 2026-12-28

- Moved shared OpenRouter registration to a dashed HTTP Auth list card. The Account chip focuses the card after loading. With no Account key the card links back to Account. A trusted release after a one-second hold requests a nonce and saves the fixed `openrouter` slot. Success emits one change event. Failure keeps the inline error across the slots readback.
- Removed the Add Slot toggle and its locale key. Linked Edit remains secretless. Updated 11 locales using the existing `{0}` placeholder convention and changed only the wording of Compatibility Ledger Row 139 (T0, v0.57.2). No Go, API or schema changes.
- Built 107 bundles and verified generated package assets. Frontend verify including typecheck passed (8,847 Node passes, 3 skips). Direct Settings suites passed 86 with no skips. The lead-approved focused Go checks passed 76 top-level tests with no skips, including locale, manifest, HTTP Auth and all five static guards. Tagged `TestHTTPAuthCaptureBrowser` passed separately in headless Chromium (79 posts, 230 API responses checked, no skips). Darwin, Linux and Windows vet passed on the affected packages. Two existing size warnings came from gallery-scenery and remote-chat. No test warnings.
- Used the lead-approved local CPU fallback after the remote worker disconnected. The separate section-order assertion in `frontend-settings.test.js:1807` also fails on 310a963d8b and remains with `261213-chore-wire-pure-node-dashboard-tests-into-verify`.
- Full review of `310a963d8b..01cae2c21e` returned four clean read-only receipts. Minor follow-ups cover keyboard focus after a redraw or hold, a nonempty search during registration, and Account chip coverage without the modal opener.
