---
title: "ws/curl OpenRouter 1급 자격증명(명시 승인) 전환 및 계정 단일 키 연동"
related:
  - 261224-feat-ws-curl-domain-auth-store-and-secret-modal
  - 261227-feat-ws-curl-async-job-model
---

# Convert ws/curl OpenRouter Slot to First-Class Explicit-Grant Credential with Single-Key Account Link

## Background

Grounded RCA from HEAD `460a7bc3ff`: `wshttpauth/profile.go:24-42` and `store.go:131` synthesize an unpersisted, immutable, non-grantable `default-shared` slot (`provider:openrouter`, alias `openrouter`, `https://openrouter.ai/`, Bearer) backed by the Account `wscred` OpenRouter key (`wsdashboard/http_auth.go:557-573`).

After `(9841)` (`261227-feat-ws-curl-async-job-model`, compat Row 131) removed the default-OFF `curl_access` session toggle, every top-level hosted lead gained automatic unapproved spend access to any method/path on `https://openrouter.ai/` with no off switch.

Shadowing defect (`wsdashboard/http_auth.go:310-327`): if a user registers a stricter `explicit-grant` `openrouter.ai` slot without granting it to a lead session, the resolver filters out the user slot and silently falls back to the synthesized `default-shared` Account key.

LLM, Pi (`wsagent/pirpc.go:132-158`), Werk (`wsagent/werk.go`, `werk_loop.go`), model catalog/verify/usage (`wscred/openrouter_usage.go`, `openrouter_verify.go`), and voice (`openrouter_voice`, `wscred/provider.go:40-43`) read `wscred` directly and do NOT go through `ws/curl`.

Owner wants OpenRouter in `ws/curl` treated strictly as an ordinary first-class credential (no auto-synthesized default-shared privilege) while preserving single-key management across Pi, Werk, and opt-in `ws/curl` in `v0.57.1`.

## Decisions

- `(10015)`: Delete the synthesized `default-shared` `provider:openrouter` slot so `ws/curl` never auto-exposes OpenRouter to leads (eliminating the automatic lead spend surface and the ungranted-slot shadowing bug) and treats OpenRouter as an ordinary first-class `explicit-grant` credential, while adding single-key management so the user manages only one OpenRouter API key across Pi, Werk, and opt-in `ws/curl`.
- `(10016)`: Ship this security fix in `v0.57.1` as a patch-compatible change with an explicit `release-compatibility.md` scenario row and downgrade note.

- `(10035)`: Keep the Account `wscred` OpenRouter key (`credentials.json`) as the single canonical key for Pi/Werk/catalog/verify and persist an opt-in linked `ws/curl` slot in `auth/http-auth.json` as an ordinary `https://openrouter.ai/...` Bearer slot with empty sealed material and NO `provider_ref` or unknown JSON fields on disk (runtime-only `json:"-"` linked flag + separate API view field). Under this encoding, `v0.57.0` loads and preserves the entry cleanly (sending empty Bearer -> 401 with zero secret leak, self-healing if the user enters a secret in `v0.57.0`).
  Rejected: (a) persisting `provider_ref` or a new JSON field (which breaks the entire HTTP Auth store in `v0.57.0` due to `wshttpauth/store.go:546-548` and `DisallowUnknownFields` at `:596-606`), (b) making HTTP Auth canonical for Pi/Werk (breaks Pi/Werk/catalog/voice on `v0.57.0` downgrade and couples LLM-only users to HTTP Auth), or (c) mirroring/syncing duplicate sealed secrets between stores (two copies, rotation/deletion drift).
- `(10036)`: Enforce linked-slot security invariants: (1) owner-only link creation (never auto-created, never agent-proposable via `http_auth.request_secret`), (2) ordinary first-class lifecycle (`explicit-grant` default visibility, per-session grants, deletable leaving Pi/Werk untouched, opt-in `delegable`), (3) locked scheme (`https`), host (`openrouter.ai`), port (`443`), and auth method (`bearer`) on linked slots (path prefix may narrow; retargeting—including via `target_slot_id` proposals at `http_auth_routes.go:320-340`—is refused to prevent Account-key exfiltration), (4) `linkedKeyChanged` (`account_routes.go:258-262`, `credential_routes.go:213-238`) fans out to every linked slot ID (replacing hardcoded `provider:openrouter` checks in `http_auth.go`, `http_auth_delegation.go`, `curl_approval.go`) with approvals pinning both `wscred` key generation and slot generation, (5) removing the Account key keeps the linked slot matching and fails closed (`httpAuthLinkedUnavailable`, no unauthenticated fallthrough), (6) `openrouter_voice` remains separate and `managed_provider` stays `"openrouter"` for linked slots.
  Rejected: mutable host/method or unauthenticated fallthrough on missing key.
- `(10037)`: Expose single-key link UX by extending existing Settings surfaces without a separate mockup round: (1) HTTP Auth modal (`frontend/src/http-auth-modal.ts`) adds an owner-only "Use Account OpenRouter key" option for `https://openrouter.ai/...` Bearer slots (hiding secret input, locking host/method, prefilling alias `openrouter`, defaulting visibility to `explicit-grant`), (2) HTTP Auth list (`wsdashboard/assets/dashboard-settings-http-auth.js`, `frontend/src/http-auth-requests-model.ts`) keeps `"Linked · no copy"` / `"Account key missing"` badges while enabling ordinary Edit, Grant, and Delete actions (replacing raw secret rotate with an Account-settings jump), (3) Account OpenRouter panel (`wsdashboard/assets/dashboard-settings-account-runtime.js`, reusing the Voice chip pattern at `:466`) adds a `ws/curl` link status/shortcut chip to create an explicit-grant linked slot or jump to HTTP Auth management, (4) update `mcp/toolsot/22_curl.d.ts`, `tools_generated.go`, golden, and `wsi18n/tables/*.json` so `domain: "openrouter"` is no longer advertised as built-in and produces a clear actionable notice when unregistered.
  Rejected: keeping linked rows read-only/non-grantable or requiring duplicate manual key entry.
- `(10038)`: Track as standalone 2-phase feature ticket `261228-feat-ws-curl-openrouter-first-class-linked-slot` (data compatibility `T0/T1` patch-safe; behavioral removal of automatic built-in `provider:openrouter` / `domain:"openrouter"` explicitly approved for `v0.57.1` by `(10016)=a`, recorded as the next sequential row in `ai-docs/manuals/release-compatibility.md` superseding the linked-slot parts of Rows 99 & 131 with an explicit downgrade note), promoted locally to `ready/` on Office PC and dispatched to Home Main (`구현 A` free slot) for `v0.57.1` inclusion.
  Rejected: retaining the automatic built-in OpenRouter exposure, omitting the explicit T0/T1 compatibility and downgrade note, or deferring the `v0.57.1` inclusion.

## Constraints

- Binding manuals (from `AGENTS.md` Implementation Conventions): `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/testing.md`, `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/config-settings-ui.md`, `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/live-ui-workflow.md`.
- Never serialize `ProviderRef` or any unknown JSON field into `auth/http-auth.json` (verified `v0.57.0` at `a485216eb4` rejects non-empty `provider_ref` at `wshttpauth/store.go:546-548` and enforces `DisallowUnknownFields` at `:596-606`).
- Keep Pi, Werk, model catalog, verify/usage, and `openrouter_voice` reading `wscred` directly with zero behavioral regression.
- Follow `rule.unified-test-wait-criteria` and `frontend-fast-verify-policy-20261213`.
- Confidentiality standing rule (`rule.abstract-benchmark-as-legacy-cpp-20261228`): zero proprietary references (devenv-only code).

## Phases

Keep Phase descriptions aligned with the settled contracts in `(10015)`–`(10016)` and `(10035)`–`(10038)`, including the confirmed link encoding, security invariants, UX entrypoints, and compatibility-row wording.

### Phase 1: Remove Synthesized Default-Shared Slot & Implement Opt-In First-Class Linked OpenRouter Slot Backend

- Delete synthesized `provider:openrouter` slot injection (`wshttpauth/profile.go`, `store.go:131`, `policy.go:743-754`) so `openrouter` alias and `openrouter.ai` slots behave as ordinary first-class credentials without shadowing.
- Implement opt-in zero-copy Account OpenRouter key linkage per settled `(10035)` and `(10036)` across `wshttpauth/{profile,store,policy}.go`, `wsdashboard/{http_auth,http_auth_routes,http_auth_delegation,curl_approval,curl_managed,account_routes,credential_routes,http_auth_oauth_flow}.go`, and `mcp/toolsot/22_curl.d.ts` (+ `tools_generated.go` / golden).
- Update and expand Go unit & E2E tests (`wshttpauth/{store_test,policy_test}`, `wsdashboard/{http_auth_test,http_auth_routes_test,http_auth_delegation_test,curl_approval_test,curl_managed_test,curl_transfer_test}`, `mcp/{curl_approval_e2e_test,curl_e2e_test,curl_test}`), including a strict `v0.57.0`-compatibility fixture test proving a sealed empty-material Bearer slot loads cleanly without `provider_ref` or unknown fields, shadowing-fix test, host/method lock test (including `target_slot_id` proposal refusal), rotation invalidation across multiple linked slots, and missing-Account-key fail-closed test.

### Phase 2: Settings Account & HTTP Auth Single-Key UX, i18n, and Release-Compatibility Record

- Implement Settings HTTP Auth modal/list and Settings Account chip UI per settled `(10037)` across `frontend/src/http-auth-modal.ts`, `frontend/src/http-auth-requests-model.ts`, `wsdashboard/assets/dashboard-settings-http-auth.js`, `wsdashboard/assets/dashboard-settings-account-runtime.js`, `wsdashboard/assets/dashboard-settings-account.js`, and `wsi18n/tables/*.json` (rebuild frontend bundle via `node frontend/build.mjs --install` and regenerate package assets via `generate-package-assets.py` if touched).
- Update frontend model/unit tests and targeted `wsdashboard` capture/browser test (`http_auth_capture_browser_test.go:393`).
- Append the next sequential row in `ai-docs/manuals/release-compatibility.md` (superseding the linked-slot parts of Rows 99 and 131) documenting the `v0.57.1` security removal, `T0/T1` store compatibility, and `v0.57.0` downgrade behavior.

## Verification

- Fast quantitative gates first: targeted `go test` across `./internal/wshttpauth/...`, `./internal/wsdashboard/...`, `./internal/mcp/...`, `./internal/frontendcontract/...`, `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, and targeted `-tags browser -run` check for `http_auth_capture_browser_test` (no unfiltered browser suite).
- Verify `v0.57.0` downgrade fixture test, shadowing regression test, `target_slot_id` retarget refusal test, Account key rotation/delete fail-closed tests, and Pi/Werk `wscred` non-regression tests.
