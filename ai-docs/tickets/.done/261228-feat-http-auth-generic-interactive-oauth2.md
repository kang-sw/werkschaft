---
title: "Settings HTTP Auth 범용 Interactive OAuth2(PKCE + 선택적 client_secret) 지원"
related:
  261228-chore-ws-curl-http-auth-guide-and-compat-baseline: soft companion docs cleanup; no landing prerequisite (parallel branch)
  261228-feat-ws-curl-raw-and-byte-range-upload: companion (large-file raw/byte-range upload over ws/curl)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 55e4a378f3cdd93c
sage-review-completeness-reviewed: 55e4a378f3cdd93c
promoted: 2026-12-28
completed: 2026-12-28
---

# Generic Interactive OAuth2 (PKCE + Optional `client_secret`) in Dashboard Settings HTTP Auth

## Background

Werkschaft's sealed HTTP Auth store (`auth/http-auth.json`, `internal/wshttpauth/store.go:35-36,497-521,607-617`) and refresh engine (`internal/wsdashboard/http_auth_oauth.go:181-286`) are already largely provider-neutral:
- `Slot` (`internal/wshttpauth/profile.go:38-58`) already stores `token_endpoint`, `client_id`, `scopes`, `expires_at`, and `target_url` independently of `git_host` / `api_host`, and `checkForgeBinding` (`policy.go:449-466`) already permits `oauth2_pkce` slots with both `git_host == ""` and `api_host == ""`.
- `diskSecrets` (`store.go:497-521`) already supports optional `client_secret`, and `Rotate` (`store.go:356-388`) + `tokenExchange` (`http_auth_oauth.go:181-286`) already perform provider-neutral refresh token rotation (sending `client_secret_basic` when `Material.ClientSecret` is present).

However, Dashboard Settings interactive sign-in (`internal/wsdashboard/http_auth_routes.go:125-175`, `http_auth_oauth_flow.go:327-464,706-1043`, `frontend/src/http-auth-modal.ts:340-372,613-719`, `assets/dashboard-settings-http-auth.js`) currently hardcodes GitHub (device flow) and GitLab (PKCE flow) only:
- `http_auth_oauth_flow.go:339-423` restricts `oauth/pkce/start` to GitLab origins and a closed Forge scope allowlist.
- `exchangeCode` (`http_auth_oauth_flow.go:832-863`) never sends `client_secret` during initial authorization-code exchange (needed by confidential/desktop OAuth2 clients such as Google/YouTube APIs).
- A generic PKCE slot is mislabeled in the Settings list because `methodLabelKey` maps `oauth2_pkce` to `js.http_auth.modal.method.pkce` (`frontend/src/http-auth-modal.ts:260-268`), whose English value is "GitLab browser sign-in" (`internal/wsi18n/tables/en.json:9543`); the list uses it at `assets/dashboard-settings-http-auth.js:70-72,382`. `forgeOfSlot` returns null when `git_host` is empty (`http-auth-modal.ts:361-367`); `methodKeyOf` still maps interactive methods to "forge" (`:370-372`), leaving a generic slot edit on the default GitHub selection (`:449,490-499`).

Because `auth/http-auth.json` decodes both its outer envelope and sealed plaintext with `DisallowUnknownFields` (`store.go:534,557,607-617`), adding even one new field to `Slot` or `diskSecrets` would trigger a **T3** minor compatibility boundary. Keeping zero new fields in `auth/http-auth.json` avoids T3 completely.

## Decisions

- **(10198)=a (drafting direction settled under active rubber-stamp ON on `ws-curl-oauth2-raw-upload-261228`; `ready/` promotion gated on Owner Approval Protocol confirmation) — Draft schema-compatible generic Interactive OAuth2 design keeping `auth/http-auth.json` untouched:**
  - Reuse the existing `oauth2_pkce` `Slot` and `diskSecrets` JSON schema verbatim (zero new fields in `auth/http-auth.json`, avoiding a T3 minor bump; single API `target_url` per slot).
  - Support generic interactive PKCE sign-in in Dashboard Settings with custom `authorize_endpoint`, `token_endpoint`, `client_id`, optional `client_secret` (held in `wscred.Secret`, passed during initial `exchangeCode`, stored in existing `diskSecrets.client_secret`, wiped in `dropSecretsLocked`), custom scopes (within existing `policy.go:648-689` limits: at most 32 entries, each 1-128 printable bytes without spaces, quotes, or backslashes), and optional extra non-reserved authorize query parameters (e.g., `access_type=offline`, `prompt=consent`).
  - Update `frontend/src/http-auth-modal.ts`, `assets/dashboard-settings-http-auth.js`, and all 11 `internal/wsi18n/tables/*.json` locales so generic `oauth2_pkce` slots (`git_host == "" && api_host == ""`) are labeled and edited as generic OAuth2 rather than GitLab.
  - *Rejected:* Option `b` (expanding `auth/http-auth.json` for multi-API hosts or embedded `authorize_endpoint` fields — forces T3 minor bump); Option `c` (dropping generic OAuth2 altogether).
- **(10260)=a (Owner WB `(10211)=a`) — Zero persistence schema change for interactive re-login (`authorize_endpoint` and extra params stay in RAM only):**
  - Keep `authorize_endpoint` and optional extra authorize query parameters strictly in RAM for the 10-minute PKCE flow (`httpAuthOAuthFlow`); automatic token refresh continues using `token_endpoint` and `refresh_token` already stored in `Slot` / `diskSecrets`. On manual interactive re-login, the Owner re-enters `authorize_endpoint` (and any extra authorize params) in the modal. No new SQLite table or persistence schema migration.
  - *Rejected:* Option `b` (adding a new `metadata.sqlite` side-table keyed by slot ID).
- **(10261)=a (Owner WB `(10212)=a`) — Consistent `client_secret_basic` transport for token exchange and refresh:**
  - Use HTTP Basic auth (`client_secret_basic`) consistently for both initial `exchangeCode` and `tokenExchange` refresh, matching existing refresh code (`http_auth_oauth.go:283-286`) with zero extra stored state.
  - *Rejected:* Option `b` (per-slot `client_secret_post` support requiring persisted auth-method state).
- **(10262)=ok (Owner WB `(10213)=ok`) — Ticket placement, T1 display-degraded compatibility tier, and security invariants:**
  - Stem `261228-feat-http-auth-generic-interactive-oauth2`, standalone actionable `feat` ticket.
  - **Compatibility tier: T1 (display-degraded) vs `v0.57.1`:** `auth/http-auth.json` adds zero new fields, so older `v0.57.1` binaries decode the sealed store cleanly and execute/refresh generic `oauth2_pkce` slots without data loss (T0 on data/runtime), while the older Settings list displays it under the "GitLab browser sign-in" label via `methodLabelKey` / `js.http_auth.modal.method.pkce`, and the edit modal defaults to GitHub (`http-auth-modal.ts:260-268,361-372,449,490-499`; `assets/dashboard-settings-http-auth.js:70-72,382`). The selected T1 tier and no-data-loss contract remain unchanged; these are the corrected source paths for the display degradation. Record a T1 Compat Ledger row in `ai-docs/manuals/release-compatibility.md` at the next free row, checking concurrent reservations before allocation.
  - **Security invariants:**
    - `authorize_endpoint`, `token_endpoint`, and `target_url` must be HTTPS-only for this first generic interactive flow per (10290), which supersedes the former localhost-HTTP exception here. No plaintext consent input or UI is added. Reject authorize-endpoint userinfo and fragments; preserve non-reserved pre-existing query parameters and fail closed on reserved keys in either source or collisions with explicit extra parameters per (10291), before the daemon issues its 303 `no-referrer` redirect (`http_auth_oauth_flow.go:1015-1043`).
    - Both authorize-endpoint query parameters and explicit extra parameters must reject any attempt to override reserved OAuth2 keys (`client_id`, `redirect_uri`, `response_type`, `scope`, `state`, `code_challenge`, `code_challenge_method`).
    - Retain mandatory PKCE `S256`, 32-byte constant-time one-use `state`, 10-minute PKCE pending TTL, a further 10-minute authorized hold, 2-minute finished-status retention, and max 8 concurrent flows, guarded `token_endpoint` resolution (blocking daemon self-port, no redirects, 64 KiB body cap), `wscred.Secret` memory handling wiped in `dropSecretsLocked` (`:193-199`), and zero secret or raw provider-body logging (`http_auth_routes.go:165-170`).
    - `ws/http_auth.request_secret` remains available for general policy-valid non-interactive proposals; `ValidateProposal` refuses both Device and PKCE (`policy.go:535-575`). The existing Forge-only restriction applies to Settings interactive GitHub Device / GitLab PKCE flows.
- **(10263)=a (Owner WB `(10214)=a`) — Approval Protocol boundary confirmed; promote to `ready/` immediately for execution via Home Main:**
  - Owner explicitly approved the generic interactive OAuth2 security/UI/API contract and immediate `ready/` promotion for execution via Home Main.
  - *Rejected:* Option `b` (parking in `todo/` backlog).

- **(10290)=a (Owner WB `(10221)=a`) — HTTPS-only first generic interactive flow:**
  - Require HTTPS for `authorize_endpoint`, `token_endpoint`, and `target_url`; supersedes (10262)'s former localhost-HTTP plaintext exception. Add no plaintext consent field or UI. Existing non-interactive store/refresh policy is unchanged.
  - *Rejected:* Option B (authorize-only localhost HTTP with RAM consent, mismatching local providers that use HTTP for both authorize and token); Option C (store-wide interactive plaintext opt-in, expanding plaintext exposure for authorization codes and optional client secrets).
- **(10291)=b (lead-confirmed under active rubber-stamp ON on `ws-curl-oauth2-raw-upload-261228`, audit reply `e11131`) — Authorize-endpoint query composition:**
  - Preserve non-reserved pre-existing `authorize_endpoint` query parameters. Fail closed on reserved OAuth2 keys in either the endpoint query or explicit extra parameters, and on key collisions between the two sources. Retain the reserved-key list in (10262).
  - *Rejected:* Option A (rejecting every pre-existing authorize-endpoint query).

- **(10292) [technical, auto-confirmed from design-review autonomous finding] — Reuse validation before PKCE start:**
  - Reuse `wshttpauth` policy through a small exported preflight validation entry rather than copying private slot/OAuth/material rules into `wsdashboard`. Validate and canonicalize supplied target, token endpoint, scopes, and optional client secret before `startPKCE`; preflight must accommodate tokens not yet issued. This adds an exported Go symbol, not a persisted schema field.
  - *Rejected:* Duplicate policy rules in `wsdashboard`; relying on the first store save to reject fixed input after the authorization code has been spent.
- **(10294) [technical, auto-confirmed from design-review autonomous finding] — Parse authorize query names before comparison:**
  - Compare percent-decoded keys for both reserved-key and cross-source collision checks; fail closed on malformed query syntax and retain repeated non-reserved keys originating in one source. The modal explains that the loopback callback accepts a GET with query parameters; provider modes such as `form_post` or fragment delivery are unsupported by that callback. This explanatory hint does not expand the confirmed reserved-key list.
  - *Rejected:* Raw encoded-name comparison that misses `st%61te`; silently discarding malformed parameters.

- **(10293)=a (lead-confirmed under active rubber-stamp ON on `ws-curl-oauth2-raw-upload-261228`, audit reply `e11146`) — Fixed bindings on manual generic PKCE re-login:**
  - Keep `target_url`, `token_endpoint`, and `client_id` read-only from the existing slot; keep scopes selectable through the same custom-scope input used on first sign-in, including adding custom entries within the existing scope validation. Re-enter RAM-only `authorize_endpoint` and optional extra authorize parameters per (10260). Delete and recreate a slot to change any fixed binding. This follows the existing Forge interactive-edit pattern and prevents accidental stored-secret transmission to a changed endpoint.
  - *Rejected:* Option B (editable target URL, token endpoint, or client ID in place during re-login).

- **(10295) [technical, auto-confirmed from design-review autonomous finding] — Restrict generic re-login to matching stored slot kind:**
  - Offer generic browser sign-in on an edit only for an existing generic PKCE slot. Refuse a generic start with `slot_id` unless the stored slot has `auth_method=oauth2_pkce` and empty `git_host` / `api_host`; retain nonce generation and fixed-binding checks. Use delete/recreate for conversion from another auth method or Forge binding. This follows the existing Forge non-interactive-edit guard and preserves the confirmed Forge regression constraint.
  - *Rejected:* Allowing a generic flow to overwrite an unrelated stored credential or clear a Forge binding.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)
- **Zero sealed-store schema mutation:** Do NOT add any new JSON field to `Slot`, `diskEntry`, `diskSecrets`, or `outerDoc` in `internal/wshttpauth/store.go` (`DisallowUnknownFields` boundary).
- **i18n completeness:** Update all 11 `internal/wsi18n/tables/*.json` files (`js.http_auth.*`) and pass `TestHTTPAuthKeysInEveryLocale` and `TestHTTPAuthHintsAndWarningsInEveryLocale` (`internal/wsi18n/http_auth_test.go:45,76`).
- **Forge regression safety:** Existing GitHub Device Flow and GitLab PKCE sign-in, scope allowlists, and slot display must remain unchanged.

## Prior Art

- Sealed store & validation: `agents-plugin-tool/internal/wshttpauth/store.go:35-36,356-396,497-557,607-617`, `profile.go:14-20,38-65`, `policy.go:305-339,449-466,648-735`.
- Dashboard HTTP Auth routes & OAuth2 PKCE engine: `agents-plugin-tool/internal/wsdashboard/http_auth_routes.go:107-175,386-402,464-476,519-557`, `http_auth_oauth_flow.go:44-48,84-121,193-199,327-464,706-1043`, `http_auth_oauth.go:181-286`.
- Frontend Settings HTTP Auth UI: `agents-plugin-tool/frontend/src/http-auth-modal.ts:260-268,361-372,449,490-499,585-592`, `agents-plugin-tool/frontend/src/http-auth-requests-model.ts`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-http-auth.js:70-72,382`, `agents-plugin-tool/internal/wsi18n/tables/en.json:9543`.
- Tests: `internal/wsdashboard/http_auth_oauth_flow_test.go`, `http_auth_oauth_test.go`, `http_auth_routes_test.go`, `http_auth_modal_asset_test.go`, `testdata/http-auth-{modal,settings,requests}.test.cjs`, `internal/wshttpauth/{policy,store}_test.go`, `internal/wsi18n/http_auth_test.go`.

### Grounding Notes

- The existing initial-exchange helper accepts HTTPS endpoints without query parameters only (`agents-plugin-tool/internal/wsdashboard/http_auth_oauth_flow.go#L431-L436`); `candidate` refuses `AllowHTTPPlaintext` and constructs material from access/refresh tokens only (`http_auth_oauth_flow.go#L868-L888`). In contrast, the general store policy supports explicit plaintext opt-in for localhost, loopback, RFC1918, and ULA IP literals (`agents-plugin-tool/internal/wshttpauth/policy.go#L303-L339`), and refresh transport honors the stored flag (`agents-plugin-tool/internal/wsdashboard/http_auth_oauth.go#L245-L258`). (10290) confirms HTTPS-only authorize/token/target destinations for the first generic flow, superseding the former (10262) exception without adding a consent input. General non-interactive store/refresh plaintext policy is unchanged.
- The current PKCE authorize URL is constructed from a fixed Forge origin plus generated OAuth parameters (`agents-plugin-tool/internal/wsdashboard/http_auth_oauth_flow.go#L706-L728`). (10291) settles the new pre-existing query case: preserve non-reserved parameters and fail closed on reserved keys in either source or collisions with extra parameters.
- Existing refresh omits form `client_id` when a client secret is present and form-encodes both Basic credential parts (`agents-plugin-tool/internal/wsdashboard/http_auth_oauth.go#L204-L208`, `#L283-L286`). The current initial exchange always includes form `client_id`, and `httpAuthOAuthPost` has no client-secret parameter (`http_auth_oauth_flow.go#L431-L450`, `#L832-L846`); these are the extension points for the already-confirmed (10261) transport contract.
- Relations: `261228-chore-ws-curl-http-auth-guide-and-compat-baseline` is ready on parallel branch `impl/develop/ticket-curl-guide-and-baseline` at `bef10fa320292876c748bbb8e13b1d21c5a7ad0b`; `261228-feat-ws-curl-raw-and-byte-range-upload` is todo, undergoing parallel promotion on `impl/develop/ticket-ws-curl-raw-upload` at `d51854bf446d1cc80df694324127082950cdcbfa` (lead confirmation, 2026-12-28). Neither file resolves in this worktree; both remain soft relations without landing prerequisites.
- Compatibility Ledger currently ends at Row 144 in this tree (`ai-docs/manuals/release-compatibility.md`); lead-confirmed reservations occupy Rows 145-147 on or queued for develop. Allocate the next free row only after checking the landing tree.
- Compatibility conclusions above are grounded by source inspection against `v0.57.1`, not an executed downgrade round-trip; Phase 1 verification must prove the stated store/runtime invariants.

## Prior Decisions

- 3711300410 (2026-12-28, commit): "Ticket 261228-feat-http-auth-openrouter-list-card-ui, Phase 1 parts 1 and 3 only; strict T0, no Go/API/schema change." — bearing: constrains
- 277a8fde19 (2026-12-28, commit): "Constraint: the link comes only from the owner's Settings form or the stored slot. A request, a pasted secret, an OAuth flow or a member inside profile can never start or retarget one." — bearing: constrains
- 8a72dbbf32 (2026-12-28, commit): "The link is derived from slot shape, never serialized: v0.57.0 rejects provider_ref and unknown members for the whole store, and a separate marker could disagree with the slot file." — bearing: supports
- b6efdfe18a (2026-12-26, commit): "Security model: every Save/Reject/sign-in/consent handler requires event.isTrusted (synthetic input values are dropped, checkboxes reverted)" — bearing: constrains
- d25a9d59ee (2026-12-26, commit): "Rejected: persisting flows (restart ends sign-in; no secret at rest outside the slot store)" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 edits internal/wsdashboard OAuth flow, frontend/src/http-auth-modal.ts, Settings list asset, 11 internal/wsi18n/tables files, tests, and release-compatibility.md under agents-plugin-tool/ unless stated otherwise. |
| scope.surface | cross-module | Existing Settings HTTP routes, wshttpauth Slot/Material, frontend modal, list asset, and wsi18n interact; http_auth_routes.go#L125-L175 and http_auth_oauth_flow.go#L868-L888 under agents-plugin-tool/internal/wsdashboard/. |
| scope.new_public_symbol | yes | (10292) adds a small exported wshttpauth preflight validation entry to reuse private policy rules before startPKCE; no new MCP tool. |
| scope.new_type_contract | yes | Phase 1 extends the trusted Settings PKCE start request with endpoints, target, custom scopes, client secret, and extra parameters; existing request shape is agents-plugin-tool/internal/wsdashboard/http_auth_oauth_flow.go#L327-L333. |
| scope.test_surface | existing | Phase 1 names existing OAuth flow, store/policy, locale, modal asset, and testdata/http-auth-{modal,settings}.test.cjs files. |
| complexity.reuse_points | confirmed | agents-plugin-tool/internal/wshttpauth/profile.go#L38-L58, policy.go#L449-L466, store.go#L355-L388, and internal/wsdashboard/http_auth_oauth.go#L181-L286 supply generic slot/material and refresh reuse. |
| complexity.side_effect_risk | high | Generic flow adds caller-supplied provider destinations and secrets to a bounded concurrent flow manager and persists credentials through existing save/rotation paths. |
| risk.correctness | high | One-use state, callback-to-save flow transitions, optional client secret transfer/wiping, refresh generation checks, and strict persisted decoder compatibility are explicit Phase 1 requirements. |
| risk.fit | moderate | Changes span the shared interactive modal, existing Forge behavior, generic classification, Settings list, and 11 locales; Phase 1 requires Forge regression safety. |
| risk.test | high | Phase 1 requires initial exchange and refresh, secret cleanup, URL/query refusal, strict store round-trip compatibility, and GitHub/GitLab non-regression across Go and Node suites. |
| risk.security_or_contract | high | Authorize/token destinations, client-secret handling, reserved OAuth keys, and trusted-owner consent affect security contracts; (10290) requires HTTPS-only authorize/token/target without new plaintext consent UI, (10291) rejects reserved query keys and cross-source collisions, (10293) locks existing-slot bindings during re-login, and zero persistence schema change is confirmed. |

## Phases

### Phase 1: Generic Interactive OAuth2 PKCE Flow, Optional `client_secret` Exchange, and Settings UI Support

**Goals:**
1. **Backend generic PKCE start & token exchange (`internal/wsdashboard/`):**
   - Extend `oauth/pkce/start` (and `httpAuthOAuthFlow`) to support a generic provider mode alongside GitLab: accept `authorize_endpoint`, `token_endpoint`, `client_id`, `target_url`, custom `scopes`, optional `client_secret` (held as `wscred.Secret`, wiped in `dropSecretsLocked`), and optional extra authorize query parameters.
   - Enforce (10262) as refined by (10290)-(10291): HTTPS-only `authorize_endpoint`, `token_endpoint`, and `target_url`; reject authorize-endpoint userinfo/fragments; preserve non-reserved pre-existing authorize query parameters; fail closed on reserved OAuth2 keys in endpoint query or explicit extras and on collisions between those sources. Retain PKCE `S256`, one-use constant-time `state`, guarded `token_endpoint` POST (64 KiB cap, no redirects, daemon-port blocked), and custom-scope validation via `wshttpauth/policy.go`.
   - Validate and canonicalize generic target/token endpoints, scopes, and optional client secret before `startPKCE`, reusing existing `wshttpauth` policy through the exported preflight entry in (10292); reject bad fixed inputs visibly before spending an authorization code.
   - Parse authorize queries and compare percent-decoded names, reject malformed query syntax and cross-source collisions, and retain repeated non-reserved values within one source per (10294).
   - Pass optional `client_secret` via `client_secret_basic` in `exchangeCode` per `(10261)=a` (including omitting form `client_id` when Basic credentials are present, matching refresh) and copy it into candidate `Material` so existing `diskSecrets.client_secret` and provider-neutral `Rotate` / `tokenExchange` refresh work seamlessly.
   - Keep `authorize_endpoint` and optional extra authorize query parameters strictly in RAM (`httpAuthOAuthFlow`) per `(10260)=a` (zero persistence schema change; manual re-login re-enters them in the modal).
   - Save candidate slots with empty `git_host` / `api_host` and zero new fields in `auth/http-auth.json`.
   - Reject generic start with a stored `slot_id` unless that slot is already generic PKCE with empty `git_host`/`api_host` per (10295), before exchange; keep generation and fixed-binding checks.
   - On manual generic re-login, bind the flow and candidate to the existing slot's target URL, token endpoint, and client ID; reject in-place changes to those fixed bindings per (10293). Scopes remain selectable, and RAM-only authorize endpoint/extra parameters are supplied again.
2. **Frontend Settings HTTP Auth modal & list UI (`frontend/src/http-auth-modal.ts`, `assets/dashboard-settings-http-auth.js`, 11-locale `wsi18n`):**
   - Update `methodLabelKey` / list labeling (`http-auth-modal.ts:260-268`, `assets/dashboard-settings-http-auth.js:70-72,382`) and interactive edit classification/defaults (`http-auth-modal.ts:361-372,449,490-499`) so `oauth2_pkce` slots with empty `git_host`/`api_host` render and edit as **Generic OAuth2**. `forgeOfSlot` already returns null for empty `git_host`; the current list says GitLab and the edit modal defaults to GitHub.
   - Add a Settings interactive sign-in option for Generic OAuth2 (PKCE) collecting `target_url`, `authorize_endpoint`, `token_endpoint`, `client_id`, optional `client_secret` (masked input), custom `scopes`, and optional extra authorize parameters, launching the existing loopback callback flow and saving on completion. Validate HTTPS-only authorize/token/target and query-key restrictions before starting; surface rejected inputs to the Owner. Add no plaintext consent input/UI. Explain that callback delivery must be GET query parameters; form-post and fragment delivery are unsupported, without adding extra reserved keys.
   - Disable generic browser sign-in while editing a non-generic slot per (10295); conversion requires delete/recreate.
   - Render existing generic re-login target URL, token endpoint, and client ID as read-only; allow the same custom-scope entry control as first sign-in, including adding entries under existing validation, and re-entry of authorize endpoint/extra parameters. Explain that changing fixed bindings requires deleting and recreating the slot per (10293).
   - Add all `js.http_auth.*` UI strings across all 11 `internal/wsi18n/tables/*.json` locales.
3. **Compatibility ledger & tests:**
   - Append a T1 Compat Ledger row in `ai-docs/manuals/release-compatibility.md` (next free row; verify concurrent reservations before allocation).
   - Add Go unit/HTTP tests covering generic PKCE start, callback, `exchangeCode` with and without `client_secret`, refresh rotation, `authorize_endpoint` validation failures, HTTP refusal for each of authorize/token/target, preservation of non-reserved endpoint query parameters, fail-closed reserved-key rejection in either query source and cross-source key-collision rejection, secret redaction/wiping, strict `DisallowUnknownFields` round-trip compatibility on `auth/http-auth.json`, and GitHub/GitLab non-regression.
   - Add frontend Node tests (`testdata/http-auth-{modal,settings}.test.cjs`, `http_auth_modal_asset_test.go`) verifying generic OAuth2 slot detection (not mislabeled GitLab), form validation, and save flow.

**Verification:**
- `node agents-plugin-tool/frontend/build.mjs --install`, `npm run --prefix agents-plugin-tool/frontend verify`, and `python3 agents-plugin-tool/scripts/generate-package-assets.py` pass.
- Verify positive non-reserved query preservation and negative HTTP/reserved/collision cases from both backend and modal validation; retain GitHub/GitLab regression coverage and zero new plaintext consent controls per (10290)-(10291).
- Verify invalid fixed inputs are refused before PKCE start, encoded reserved names such as `st%61te` are rejected, malformed queries fail closed, and repeated non-reserved values within one source survive composition per (10292)/(10294).
- Verify generic sign-in is disabled on non-generic-slot edits and crafted generic starts reject non-PKCE and Forge-bound slot IDs without altering the stored slot per (10295).
- Verify generic re-login renders and preserves read-only target URL, token endpoint, and client ID, rejects tampered fixed-binding submissions before exchange, keeps the first-sign-in custom-scope control available including adding valid entries, and collects RAM-only authorize endpoint/extra parameters again per (10293).
- Add a confidential-client re-login verification case with a blank optional `client_secret`: surface provider refusal visibly instead of silently saving a broken slot; a failed exchange must leave the existing slot unchanged, and no stored secret may be sent to a changed or unguarded `token_endpoint`. This case does not select an implicit stored-secret reuse policy.
- From `agents-plugin-tool/`, targeted Go tests pass: `go test -count=1 ./internal/wshttpauth ./internal/wsi18n` and `go test -count=1 ./internal/wsdashboard -run '^Test(HTTPAuth|OAuth|GitLab|Generic|ReadWithWordNavServesHTTPAuthModal)'`. The last alternative includes the existing reader asset test in `http_auth_modal_asset_test.go:18`; the original selector only matched the existing HTTPAuth-prefixed tests.
- The frontend build/verify and generated-package parity commands above are run from the repository root; `npm run verify` includes `test:node`, whose existing suites cover `http-auth-{modal,requests,settings}.test.cjs` (`frontend/package.json:13`, `frontend/test-node-suites.mjs:32-33`).

### Result (6ce1b63061) - 2026-12-28

Settings now offers Generic OAuth2 for a new slot or a generic PKCE re-login. Sign-in validates all three HTTPS destinations and decoded query names before issuing the redirect. The authorization URL and the optional extra query string each have a 4 KiB limit. Repeated values within one source survive. A reserved key or a collision across sources rejects the request. The authorization URL and extra parameters stay in memory. Re-login locks the target, token endpoint and client ID at Start and again before exchange. Scopes remain editable. A blank secret selects a public client. Confidential clients use `client_secret_basic` for exchange and refresh. A failed exchange preserves the existing credential.

Compatibility Row 149 records T1 display degradation against `v0.57.1`, with zero new sealed fields and T0 storage and refresh behavior. Rows 146–148 remain reserved. The baseline came from `develop` at `4c712e34bd`.

- Both TypeScript projects and the 107-bundle build passed. Package generation and `--check` passed. Frontend verification passed 8,617 tests and the source contract, with six unrelated Chromium tests skipped by their opt-in gates.
- Go passed 44 policy and store tests, 42 locale tests, 72 dashboard tests, 32 Settings and manifest checks, and both static guards. The focused OAuth race run passed 85 executions across five repetitions.
- An isolated Go overlay with the `v0.57.1` HTTP Auth implementation read, refreshed, used, rotated and reopened newly saved public and confidential slots. A headless Chromium fixture checked Start and secret clearing at 1280, 390 and 360 pixels in English, Korean and German respectively. No live provider or daemon credentials were used.
- Four independent read-only reviewers cleared `4c712e34bd..6ce1b63061` for correctness, fit, tests and performance in one full round.
