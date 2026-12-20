---
title: "Canary/업데이트 확인 실패 시 상세 사유 표시 세분화"
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 864afe00f9a6c0bc
completed: 2026-12-21
---

# Surface Detailed Failure Reasons on Canary and Update Check Failures

## Background

During live Werkschaft Desktop dogfooding on 2026-12-20, clicking the Canary update check button surfaced only the generic toast `Canary 확인 실패` (`js.update.canary.failed`, `agents-plugin-tool/internal/wsi18n/tables/ko.json:7115`) with no hint of why the check failed.

Source audit identified three compounding places where failure causes are collapsed or dropped:

1. **Feed fetch collapses distinct HTTP and timeout failures (`agents-plugin-tool/desktop/electron/update-feed.cjs`):**
   - Request-stage timeouts (`timeoutError` creates `ETIMEDOUT` at `:196-200`) and network/TLS/DNS/redirect failures all collapse to `Could not reach the update feed.` at `:233-250`.
   - Every non-2xx response except `404` (`:252-255`) — including GitHub unauthenticated API rate limits (`403` with `x-ratelimit-remaining: 0`, `429`), auth errors (`401`), and `5xx` outages — collapses to `The update server refused the request.` at `:256-259`, discarding both HTTP status code and rate-limit headers. Redirects are handled earlier by `request` (`agents-plugin-tool/desktop/electron/update-feed.cjs#L216-L230`).
2. **Manual feed check drops `error.message` (`agents-plugin-tool/desktop/electron/shell-updater.cjs:215-217,240-243`):**
   - `ShellUpdater.check()` captures `error.message` and writes it only to the Electron shell log (`Shell update check failed: ...`, `:240`), then publishes `{ state: 'error', action }` without `message` at `:241-243` (unlike the same-`shellRevision` runtime delegation error path at `:227-228`, which already attaches `message`).
3. **Dashboard toast swallows `s.message` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-lifecycle.js:246-250,271`):**
   - `dashboard-lifecycle.js:249` reads `s.message` into `m`, but `:271` renders `js.update.canary.failed` / `js.update.stable.failed` / `js.update.failed` without passing `m` (in contrast to sibling `download-error` and `apply-error` toasts at `:272-273`, which interpolate `{0}`).

## Decisions

- **Owner-directed hotfix (whiteboard topic `release-056-upgrade-holder-compat`, 2026-12-20) — Surface detailed update-check failure reasons end-to-end across feed, shell updater, dashboard toast, and all 11 locales:**
  - **`update-feed.cjs` failure differentiation (`agents-plugin-tool/desktop/electron/update-feed.cjs`):**
    - Preserve timeout distinction at `:233-250`: when `error?.code === 'ETIMEDOUT'` (produced by `timeoutError` at `:196-200`), throw `Timed out contacting the update feed.` instead of `Could not reach the update feed.`.
    - Differentiate HTTP rate limits and status codes at `:256-259` without leaking raw response bodies:
      - HTTP `429`, or HTTP `403` when `response.headers?.get?.('x-ratelimit-remaining') === '0'` → throw `GitHub API rate limit exceeded (HTTP <status>). Retry later.`.
      - Any other non-2xx/non-3xx response (excluding `404`, which keeps returning `null` at `:252-255`) → throw `The update server refused the request (HTTP <status>).`.
  - **`shell-updater.cjs` manual error message forwarding (`agents-plugin-tool/desktop/electron/shell-updater.cjs:240-243`):**
    - When `manual` is true, publish `message` on the `{ state: 'error', action, message }` status event using the captured failure message normalized under Decision (6303), applying the same boundary to the runtime delegation failure event at `:227-228`.
    - Keep background (non-manual) check failures silent (`state: 'phase'`, unchanged).
  - **Dashboard check-error toast detail (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-lifecycle.js:271`):**
    - When `s.state === 'error'` and `m` (`s.message`) is non-empty, display the corresponding detail key with `{0}` (`js.update.canary.failed_detail`, `js.update.stable.failed_detail`, `js.update.failed_detail`, matching `js.update.downloadfailed` / `js.update.applyfailed` at `:272-273`).
    - When `m` is empty, preserve the existing placeholder-less keys (`js.update.canary.failed`, `js.update.stable.failed`, `js.update.failed`) as fallback.
  - **11-locale i18n parity (`agents-plugin-tool/internal/wsi18n/tables/*.json`):**
    - Add `js.update.canary.failed_detail`, `js.update.stable.failed_detail`, and `js.update.failed_detail` with `{0}` across all 11 locale tables (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`), keeping existing `js.update.canary.failed`, `js.update.stable.failed`, and `js.update.failed` keys unchanged.
- **(6303) Owner-confirmed Option A (2026-12-21): normalize every manual check-error message at the Electron status boundary.** Preserve recognized fixed feed/runtime reasons and fall back to safe generic text for unclassified/raw errors. Apply the same handling to manual feed failures and existing runtime-delegation errors; add regression coverage for query URLs, credentials, and raw response text in both paths. Preserve Go `Result.Reason`, HTTP/CLI JSON, and T0 scope.
  - Rejected: Option B, limiting this hotfix's detail to classified feed failures while leaving runtime-delegation errors generic; the owner selected one consistent normalization boundary for all manual check errors.
- **Explicitly out of scope (preserve Go JSON contract):**
  - Do NOT modify `wsruntimeupdate.Result.Reason` (`json:"-"` at `agents-plugin-tool/internal/wsruntimeupdate/fetch.go:100-120`) or the `/api/runtime/fetch` and CLI JSON response schemas in this hotfix.
- **Compatibility tier: T0 transparent:**
  - Additive `message` property on Electron `ws:update-status` error events is safely ignored by older dashboard assets; additive `*_detail` i18n keys preserve all existing keys; zero changes to MCP tools, `/mcp` hello, persisted stores, or Go HTTP/CLI JSON contracts.
  - Modifying `agents-plugin-tool/desktop/electron/{update-feed,shell-updater}.cjs` also naturally updates `shellRevision` for `0.56.0`.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- **No raw response body or credential leakage:** Never include response bodies, URLs with query strings, credentials, or headers other than the fixed rate-limit/status classification in user-facing error messages. Decision (6303) applies this to both manual feed failures and runtime-delegation check errors at the Electron status boundary.
- **11-locale parity:** `frontend-companion-reflex-quip.test.js:242-268` asserts exact key-set parity across all 11 locale tables against `en.json`.
- **Unified test wait criteria:** No fixed timeout literals or sleep waits in new/modified tests (`testing.md`, `frontend-authoring.md`).

## Prior Decisions

- 261201-feat-ws-cross-platform-packaging-and-launch-surface (2026-12-02, commit): "Embed werkschaft.shellRevision in packaged package.json and add top-level shellRevision to platform/combined release metadata." — bearing: supports
- dceacb0edf (2026-11-29, commit): "Node 25.9 rejects `node --test test/`; npm test uses globs: 399 pass / 0 fail / 1 skip (Playwright half of daemon-notice)." — bearing: constrains
- 261120-feat-desktop-canary-release-channel (2026-11-21, commit): "Two-way gating: the dashboard renders the pill only when api.checkCanary exists and Back to stable only when api.backToStable and api.channel exist" — bearing: constrains
- d1865da553 (2026-11-15, commit): "The page opens via window.open, which the shell's existing setWindowOpenHandler classifies as external and hands to openExternal; no new preload bridge method or IPC channel." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names two Electron modules, dashboard-lifecycle.js, eleven locale tables, and tests. |
| scope.surface | cross-module | Electron ws:update-status events feed the dashboard toast; Go HTTP/CLI contracts are explicitly excluded. |
| scope.new_public_symbol | no | Existing check, event message property, and toast API are reused; new locale keys only. |
| scope.new_type_contract | no | message already exists on error events in shell-updater.cjs#L227-L228; Result.Reason remains excluded from JSON in fetch.go#L100-L111. |
| scope.test_surface | unknown | Existing desktop/test/update-feed.test.cjs and shell-updater.test.cjs; focused dashboard toast test file is not specified. |
| complexity.reuse_points | confirmed | timeoutError, ShellUpdater.check, wsT, and existing failed/downloadfailed toast branches. |
| complexity.side_effect_risk | moderate | Feed.read also serves downloads; changed classification must preserve cancellation and 404 handling. |
| risk.correctness | moderate | Header/status classification and manual versus background event behavior require regression coverage. |
| risk.fit | moderate | Toast detail also reaches existing runtime-delegation errors; owner-confirmed Decision (6303) requires the same Electron normalization boundary for both paths. |
| risk.test | moderate | Dashboard VM test placement is unspecified and npm verify omits the cited legacy locale parity suite. |
| risk.security_or_contract | moderate | Decision (6303) requires recognized fixed reasons or safe generic fallback for all manual check-error messages, without changing Go Result JSON. |

## Phases

### Phase 1: Differentiate feed/updater check failure reasons, wire dashboard error detail toast, and add regression tests

1. **Electron update feed (`agents-plugin-tool/desktop/electron/update-feed.cjs`):**
   - Distinguish `ETIMEDOUT` request timeouts from generic network/DNS/TLS/redirect errors at `:233-250`.
   - Distinguish HTTP `429` and HTTP `403` with `x-ratelimit-remaining === '0'` as rate-limit failures, and include `(HTTP <status>)` on other non-2xx refusals at `:256-259` while keeping `404 -> null` intact at `:252-255` (`agents-plugin-tool/desktop/electron/update-feed.cjs#L252-L259`).
2. **Electron shell updater (`agents-plugin-tool/desktop/electron/shell-updater.cjs`):**
   - Attach normalized `message` to manual `{ state: 'error', action, message }` status emissions at `:240-243`, keeping background non-manual failures on silent `state: 'phase'`.
   - Apply one normalization boundary to manual feed errors and existing runtime-delegation check-error events at `:227-228`: preserve recognized fixed feed/runtime reasons, use safe generic text for unclassified/raw errors, and exclude query URLs, credentials, and raw response text per Decision (6303). Do not change runtime fetching or Go JSON schemas.
3. **Dashboard toast & i18n (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-lifecycle.js`, `agents-plugin-tool/internal/wsi18n/tables/*.json`):**
   - Update `dashboard-lifecycle.js:271` so `s.state === 'error'` uses `js.update.canary.failed_detail` / `js.update.stable.failed_detail` / `js.update.failed_detail` with `m` when `m` is non-empty, and falls back to `js.update.canary.failed` / `js.update.stable.failed` / `js.update.failed` when `m` is empty.
   - Add the three `*_detail` keys with `{0}` across all 11 locale JSON tables under `agents-plugin-tool/internal/wsi18n/tables/`.
4. **Tests:**
   - Update and expand `agents-plugin-tool/desktop/test/update-feed.test.cjs` to cover HTTP `429`, HTTP `403` with `x-ratelimit-remaining: 0`, HTTP `403` without rate-limit header, HTTP `500` including status code, and `ETIMEDOUT` vs network failure.
   - Update `agents-plugin-tool/desktop/test/shell-updater.test.cjs` to assert that manual `canary` and `stable` feed errors emit normalized `message` on `{ state: 'error', action, message }` while background failures remain silent (`state: 'phase'`).
   - Cover recognized fixed feed/runtime reason preservation and safe generic fallback for unclassified errors in both manual feed and runtime-delegation paths. Inject query URLs, credentials, and raw response text and assert none reaches the published check-error `message`; retain background silence coverage.
   - Add a focused dashboard lifecycle toast test verifying both non-empty `s.message` (`*_detail` with `{0}`) and empty `s.message` fallback for `canary`, `stable`, and generic check errors.
5. **Verification:**
   - `node --test agents-plugin-tool/desktop/test/update-feed.test.cjs agents-plugin-tool/desktop/test/shell-updater.test.cjs`
   - `npm run --prefix agents-plugin-tool/frontend verify`; separately run `node --test agents-plugin-tool/internal/wsdashboard/frontend-companion-reflex-quip.test.js` for 11-locale parity (the explicit testdata suite list in `agents-plugin-tool/frontend/test-node-suites.mjs` does not include this root-level test; `frontend/package.json` defines the verify chain).
   - `python3 agents-plugin-tool/scripts/generate-package-assets.py` (and `--check`)
   - `go -C agents-plugin-tool test -count=1 ./internal/wsi18n/... ./internal/wsdashboard` (or targeted update/i18n tests) and `go -C agents-plugin-tool test -count=1 -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards' ./internal/wstestutil`
   - `git diff --check`

### Result (95a0bc7) - 2026-12-21

Phase 1 landed in `53c4ec4` with the Round 1 review repair in `95a0bc7`:

- `update-feed.cjs`: request-stage timeouts (`reason === 'timeout' || error?.code === 'ETIMEDOUT'`) throw `Timed out contacting the update feed.` distinct from generic network failures; HTTP 429 and HTTP 403 with `x-ratelimit-remaining: 0` throw the fixed rate-limit message; other non-2xx throws `The update server refused the request (HTTP <status>).`; 404 -> `null` unchanged. No response body/header beyond the rate-limit classification is surfaced.
- `shell-updater.cjs`: one Decision (6303) normalization boundary (`normalizeCheckErrorMessage`) for manual feed errors (new `message` on `{state:'error'}`) and runtime-delegation errors — recognized fixed feed/runtime strings plus anchored digit-only patterns (rate-limit, refused HTTP status, Go shell-API template, platform token) pass through, everything else falls back to generic text, so query URLs/credentials/raw response text never reach `ws:update-status` or `menuCheck()`. Background feed failures stay silent `state:'phase'` with no message; the existing runtime fallback text is preserved. Raw messages remain in the local shell log only.
- `dashboard-lifecycle.js:271`: error toast uses `js.update.*.failed_detail` with `{0}` when `s.message` is non-empty, existing placeholder-less `failed` keys otherwise. Three `*_detail` keys added to all 11 wsi18n tables as failed-string + locale separator + `{0}`.
- Go `wsruntimeupdate.Result.Reason` (`json:"-"`) and `/api/runtime/fetch` + CLI JSON unchanged (T0).
- Tests: feed HTTP 429/403±rate-limit/401/500/404 and ETIMEDOUT-vs-network classification; shell-updater manual canary+stable normalized messages, background silence, `menuCheck()` forwarding, runtime recognized/unclassified/throwing leakage assertions; new VM dashboard toast suite (`testdata/update-failed-detail.test.cjs`, registered in `test-node-suites.mjs` + browser-tagged Go wrapper) covering detail/fallback for canary/stable/generic plus an actual-tables invariant.

Verification evidence (all offline):

- `node --test update-feed.test.cjs shell-updater.test.cjs update-failed-detail.test.cjs`: 43/43 pass (pre-repair HEAD; post-repair dashboard suite + locale parity rerun 9/9).
- `npm --prefix agents-plugin-tool/frontend run verify`: exit 0 on both `53c4ec4` and final `95a0bc7` (typecheck, TS tests, all Node suites including the new suite, frontendcontract incl. JSTestwaitRatchet); no warnings observed in output.
- `node --test frontend-companion-reflex-quip.test.js`: 7/7 pass (11-locale key parity).
- `go test ./internal/wsi18n` parity/placeholder subset (`TestEveryUsedKeyIsInTheEnglishTable|TestOtherTables*|TestPlaceholdersMatchEnglish|TestPluralKeysComeInPairs`): pass. Full package fails only pre-existing `TestEveryEnglishKeyIsUsed` on `rail.virtual.on/off/hint` — disjointness: those keys exist at base `ec829d4`, this diff's `en.json` change is +3 lines (`*_detail` only), and the test does not flag the new keys (they are used). Left untouched per lead guidance.
- `go test -run TestTestwaitRatchet|TestWindowsTestStaticGuards ./internal/wstestutil`: pass. `go test -tags browser -run TestFrontendUpdateFailedDetailContracts ./internal/wsdashboard`: pass.
- `python3 scripts/generate-package-assets.py` and `--check`: clean (no generated changes). `git diff --check`: clean.

Review: full scope (lead-approved), four `:large` lenses over `ec829d4..53c4ec4` — all clean with one shared Minor (first commit concatenated the full downloadfailed phrase into all 33 `*_detail` values; test lens also flagged the mocked-`wsT` gap). Repaired in `95a0bc7` (separator-only strings + actual-tables invariant test). Round 2 fresh closure reviews over repair range `53c4ec4..95a0bc7`: all four lenses clean, read-only receipts recorded over exact final range `ec829d4..95a0bc7`. No reviewer `escalation:` signal in any artifact.

Decisions: shell-API incompatibility preserved via the digit-only anchored Go template (`runtime needs shell API <n>, this shell provides <n>`); the synthetic test was updated from the abbreviated form to that full template. Runtime-delegation empty-error fallback text retained verbatim (allowlisted). Guide note: none.
