---
title: HTTP Auth 목록 점선 카드 1초 홀드 기반 공용 OpenRouter 키 등록 UI 개편
related:
  261228-feat-ws-curl-openrouter-first-class-linked-slot: supersedes Settings new-slot modal OpenRouter link entry (10037)/(10058) while preserving backend contract, Edit flow, and security invariants
---

# HTTP Auth List Dashed-Card 1-Second Hold Registration for Shared OpenRouter Key

## Background

`261228-feat-ws-curl-openrouter-first-class-linked-slot` (v0.57.1) replaced the implicit default-shared `provider:openrouter` credential bridge with an opt-in explicit-grant linked HTTP Auth slot backed by the canonical Account OpenRouter key.

In live v0.57.1 dogfood verification on 2026-12-28 (`(10102)=ok`), the linking flow worked end-to-end, but placing the one-time **"Use Account OpenRouter key"** toggle inside the general **"Add slot"** modal clutters a modal users open repeatedly for ordinary credentials. In addition, the modal checkbox currently renders without `disabled=true` when the Account key is missing, relying on backend `linked_key_missing` rejection.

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
  - **1.0-second press-and-hold reuse:** Attach the existing global `window.WsHoldConfirm.attach(...)` controller (`assets/hold-confirm.js`) with `duration: 1000` (pointer press + Space/Enter keyboard hold, fill progress animation, early-release / Escape / blur / visibility cancel, trusted-event + in-flight double-submit guard). Keep slot delete hold at `duration: 1500`.
  - **Account settings chip redirect:** When the Account OpenRouter key is configured but not yet linked, clicking the Account settings status chip navigates to the HTTP Auth section and focuses/scrolls to the dashed placeholder card instead of opening the Add Slot modal. (Already-linked chip keeps navigating to HTTP Auth; unconfigured chip remains disabled.)
  - **Collision & error handling:** Completing the 1.0-second hold registers the standard slot (`slot: "openrouter"`, `alias: "openrouter"`, `visibility: "explicit-grant"`, `auth_method: "bearer"`, `target_url: "https://openrouter.ai/"`). If `POST /api/http-auth/save` fails (e.g., name/alias collision with an existing regular `openrouter` slot, `linked_key_missing` race, or nonce/network error), display a clear inline error on the dashed card and reset the hold control cleanly without silent failure.
- **(10109) [announced] Standalone ticket route:** Because this UI refinement spans TypeScript modal source, Settings JS/CSS, Account section wiring, 11-locale i18n tables, and browser/unit tests (>2 files), track and execute it as a standalone `ready/` ticket rather than a surgical delegate.

## Prior Decisions

- **`261228-feat-ws-curl-openrouter-first-class-linked-slot` (landed v0.57.1, Compat Ledger Row 139):**
  - *Superseded here:* `(10037)` and `(10058)` specifically regarding creating a linked OpenRouter slot via the Settings Add Slot modal toggle and opening that modal from the Account chip.
  - *Preserved verbatim:* `(10035)` canonical `wscred` storage and empty-material linked slot; `(10036)` security invariants (no `provider:openrouter` fallback, `explicit-grant` default, no raw secret exposure); `(10053)`–`(10057)` downgrade notes, runtime linked shape, Session Controls grants, `linked_provider: "openrouter"` API contract, pre-DNS refusal on unregistered host; `(10059)` `GET /api/http-auth/slots` top-level `linked_key_configured` without polling; `(10060)` Edit-mode path-prefix narrowing/widening on `https://openrouter.ai:443` without re-entering a secret.

## Constraints

- **Compatibility Tier: T0 (transparent).** No Go HTTP route, store schema, wire field, or on-disk credential format changes. Older/newer binaries remain fully compatible and Row 139 in `ai-docs/manuals/release-compatibility.md` requires no schema change.
- **No polling:** Refresh `linked_key_configured` and slots only on section open and after registration/delete/Account key mutations, preserving `(10059)`.
- **Styling:** Keep real HTTP Auth slot rows tonal/borderless per `ai-docs/manuals/dashboard-style.md`; apply dashed border strictly to the single empty-slot placeholder card (following the existing `.preferences-add` precedent in `dashboard-settings-preferences.css`).
- **i18n parity:** Update all 11 locale tables (`agents-plugin-tool/internal/wsi18n/tables/{de,en,es,fr,it,ja,ko,pt-BR,ru,zh-Hans,zh-Hant}.json`); Korean button text must be exact: `계정의 공용 OpenRouter 키 등록하기`. Remove modal-only keys only if no remaining caller references them.
- **Conventions:**
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/live-ui-workflow.md`
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/release-compatibility.md`
- **Out of scope:** Creating multiple linked OpenRouter slots from the UI, custom pre-registration path-prefix pickers on the dashed card (post-registration Edit handles path tuning), or any backend API/store modifications.

## Prior Art

- `agents-plugin-tool/internal/wsdashboard/assets/hold-confirm.js` + `dashboard-hold-confirm.css`: global `window.WsHoldConfirm.attach(...)` press-and-hold controller with pointer + Space/Enter keyboard hold and Escape/blur/visibility cancel (already loaded in Settings bundle before `dashboard-settings-http-auth.js` in `script_bundles.go`).
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-http-auth.js`: existing `post("registrations", ...)` nonce helper (used by delete), `ctx.selectSection("account", "openrouter")` navigation hook, and `linked_key_configured` consumption from `GET /api/http-auth/slots`.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-sections.js`: existing `state.account.focus(provider)` cross-section focus hook pattern to mirror for `state.httpAuth.focus(target)`.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-preferences.css`: `.preferences-add` dashed-border empty/add slot styling precedent.

## Phases

### Phase 1: Replace Add-Slot OpenRouter Toggle with HTTP Auth List Dashed Card and 1s Hold Registration

#### Goal

Move shared OpenRouter linked-slot creation out of the Settings Add Slot modal into a single dashed empty-slot placeholder card in the HTTP Auth slot list with 1.0-second press-and-hold registration (or a guided Account-settings link when the Account key is not yet saved), align the Account settings unlinked chip to focus that card, and update all 11 locale tables and frontend/browser tests.

#### Exact UI & Wire Contract

1. **Remove Add-Slot modal OpenRouter link entry (`agents-plugin-tool/frontend/src/http-auth-modal.ts` and `dashboard-http-auth-modal.css`):**
   - Remove the new-slot `"Use Account OpenRouter key"` toggle/checkbox, `canOfferLink`, `selectLink`, new-slot `/slots` `linked_key_configured` lookup, and new-slot `opts.linked_provider` entry handling.
   - Preserve **Edit mode** (`slot_id` present) for already-linked slots (`existing.linked_provider === "openrouter"`): secretless (`secretKinds`/`needsNewSecret` empty, `protectedChanged` false), locked origin `https://openrouter.ai` and `bearer` method, editable path prefix/alias/visibility, and save payload preserving `slot_id` without re-sending `linked_provider`.
   - Keep Lead-request approval and Forge modes unchanged.

2. **Dashed empty-slot placeholder card in HTTP Auth slot list (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-http-auth.js` and `.css`):**
   - Render whenever no existing slot in `slots` has `linked_provider === "openrouter"`, including when `slots` is empty (must not be suppressed by the empty-slots branch; hide only when an active user search query does not match `"openrouter"` / card text).
   - **Configured state (`linked_key_configured === true`):**
     - Render dashed placeholder card explaining that the shared Account OpenRouter key can be linked for `https://openrouter.ai/` (explicit-grant, no duplicate secret entry).
     - Render primary action button (`ko`: `계정의 공용 OpenRouter 키 등록하기`, localized in all 11 locales) wired to `window.WsHoldConfirm.attach(...)` with `duration: 1000`, hold-fill progress CSS, trusted pointer/keyboard gating, early-release/Escape/blur cancel, and in-flight guard.
     - On 1.0-second hold completion, execute the exact existing two-step wire flow:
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
       3. On success, reload `GET /api/http-auth/slots` (dashed card disappears and normal linked row renders) and refresh Account linked status if applicable.
       4. On failure (e.g., duplicate `openrouter` slot/alias collision, `linked_key_missing` race, or request failure), render a clear localized inline error message inside the dashed card and reset the hold control cleanly.
   - **Unconfigured state (`linked_key_configured === false`):**
     - Render the dashed placeholder card in a guided/disabled visual state with a short hint stating an OpenRouter key must first be saved in Account settings, no active 1.0-second registration hold button, and a clickable action button/link (trusted click) invoking `ctx.selectSection("account", "openrouter")`.
   - Expose a `focus(target)` hook (mirroring Account's `focus(provider)`) so navigating with target `"openrouter"` scrolls to and focuses/highlights the dashed card (or the linked OpenRouter row if already linked).

3. **Account settings chip & section coordinator alignment (`dashboard-settings-account-runtime.js`, `dashboard-settings-sections.js`, `dashboard-settings.js`):**
   - In `dashboard-settings-account-runtime.js`, change the configured-but-unlinked chip click handler from opening the Add Slot modal (`openHTTPAuthRegistration({ entry: "settings", linked_provider: "openrouter" })`) to calling `selectSection("http_auth", "openrouter")`.
   - Keep already-linked chip calling `selectSection("http_auth", "openrouter")` (or `selectSection("http_auth")`) and unconfigured+unlinked chip disabled.
   - In `dashboard-settings-sections.js`, forward optional focus target when switching to `http_auth` (`state.httpAuth.focus(target)`), mirroring `state.account.focus(provider)`.

4. **Translations & generated assets:**
   - Add/update all 11 locale tables (`agents-plugin-tool/internal/wsi18n/tables/*.json`) with consistent copy for the dashed card title/description, 1.0s hold button (`ko`: `계정의 공용 OpenRouter 키 등록하기`), hold-progress/unconfigured hint, Account jump button, and inline conflict/failure message.
   - Rebuild compiled classic TS bundles (`node agents-plugin-tool/frontend/build.mjs --install`) and regenerate embedded package assets (`python scripts/generate-package-assets.py`) if tracked assets/manifests change.

#### Verification

- **Frontend build & contracts:**
  - `node agents-plugin-tool/frontend/build.mjs --install`
  - `npm run --prefix agents-plugin-tool/frontend verify`
  - `go test ./internal/frontendcontract/...`
  - `go test ./internal/wsi18n/...`
- **Unit & asset tests (update existing suites):**
  - Update `http-auth-modal.test.cjs` (verify no OpenRouter link toggle in Add Slot mode; verify linked Edit mode remains secretless with editable path prefix/visibility).
  - Update `http-auth-settings.test.cjs` (verify dashed card renders in configured & unconfigured states including empty slot list, 1.0s hold duration + early-release cancel, exact nonce + `/save` payload, card disappearance after link, inline collision error, Account-jump action when unconfigured, and `focus("openrouter")` hook).
  - Update `http_auth_modal_asset_test.go` and `http_auth_settings_asset_test.go` as needed.
  - Run: `go test ./internal/wsdashboard -run "TestFrontendNodeSuites|TestHTTPAuthModalAsset|TestHTTPAuthSettingsAsset"`
- **Targeted Playwright browser acceptance (`TestHTTPAuthCaptureBrowser` / `testdata/http-auth-capture.browser.cjs`):**
  - Update the browser harness to cover:
    1. Add Slot modal has no OpenRouter linked toggle.
    2. Unconfigured Account key -> dashed placeholder card shows guided state + Account jump button (navigates to Account OpenRouter section); no active register button.
    3. Configured Account key (unlinked) -> Account chip navigates to HTTP Auth section and focuses the dashed card (no modal opened); short hold cancels without saving; full 1.0s hold posts exact `/registrations` + `/save` linked payload, removes dashed card, and displays the linked slot row.
    4. Existing linked slot row Edit still works secretlessly and updates path prefix/visibility.
    5. Collision with an existing manual `openrouter` slot shows an inline error on the dashed card.
  - Run targeted only (per frontend fast-verify policy): `go test -tags browser ./internal/wsdashboard -run TestHTTPAuthCaptureBrowser`