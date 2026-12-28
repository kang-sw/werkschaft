---
title: "ws/curl OpenRouter 1급 자격증명(명시 승인) 전환 및 계정 단일 키 연동"
related:
  261224-feat-ws-curl-domain-auth-store-and-secret-modal: base HTTP auth store; its default-shared OpenRouter bridge is superseded here
  261227-feat-ws-curl-async-job-model: removed the curl_access toggle (Row 131), which made the built-in slot always usable by leads
  261227-feat-recursive-parent-approval-and-curl-delegation: approval pinning and delegable settings keyed by the synthesized slot ID (Row 136)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 03c1377a87ad5e32
sage-review-completeness-reviewed: 03c1377a87ad5e32
promoted: 2026-12-28
completed: 2026-12-28
---

# Convert ws/curl OpenRouter Slot to First-Class Explicit-Grant Credential with Single-Key Account Link

## Background

Path shorthand: `wshttpauth/`, `wsdashboard/`, `wsagent/`, `wscred/`, `wsmeta/`, `wsi18n/`, `mcp/` are under `agents-plugin-tool/internal/`; `frontend/` is under `agents-plugin-tool/`. Commands run from `agents-plugin-tool/`.

Grounded RCA from HEAD `460a7bc3ff`: `wshttpauth/profile.go:24-42` and `store.go:131` synthesize an unpersisted, immutable, non-grantable `default-shared` slot (`provider:openrouter`, alias `openrouter`, `https://openrouter.ai/`, Bearer) backed by the Account `wscred` OpenRouter key (`wsdashboard/http_auth.go:557-573`).

After `(9841)` (`261227-feat-ws-curl-async-job-model`, compat Row 131) removed the default-OFF `curl_access` session toggle, every top-level hosted lead on `develop` (unreleased; `v0.57.0` still has the default-OFF toggle) gained automatic unapproved spend access to any method/path on `https://openrouter.ai/` with no off switch.

Shadowing defect (`wsdashboard/http_auth.go:310-327`): if a user registers a stricter `explicit-grant` `openrouter.ai` slot without granting it to a lead session, the resolver filters out the user slot and silently falls back to the synthesized `default-shared` Account key.

LLM, Pi (`wsagent/pirpc.go:132-158`), Werk (`wsagent/werk.go`, `werk_loop.go`), model catalog/verify/usage (`wscred/openrouter_usage.go`, `openrouter_verify.go`), and voice (`openrouter_voice`, `wscred/provider.go:40-43`) read `wscred` directly and do NOT go through `ws/curl`.

Owner wants OpenRouter in `ws/curl` treated strictly as an ordinary first-class credential (no auto-synthesized default-shared privilege) while preserving single-key management across Pi, Werk, and opt-in `ws/curl` in `v0.57.1`.

## Decisions

- `(10015)`: Delete the synthesized `default-shared` `provider:openrouter` slot so `ws/curl` never auto-exposes OpenRouter to leads (eliminating the automatic lead spend surface and the ungranted-slot shadowing bug) and treats OpenRouter as an ordinary first-class `explicit-grant` credential, while adding single-key management so the user manages only one OpenRouter API key across Pi, Werk, and opt-in `ws/curl`.
  Supersedes: `(7265)=a` (OpenRouter as an automatically usable `default-shared` slot) and `(7585)` seam 1 (read-only linked `default-shared` slot) of `261224-feat-ws-curl-domain-auth-store-and-secret-modal`, and `(9843)` (the synthesized slot's `delegable` opt-in, now an ordinary per-slot setting) of `261227-feat-recursive-parent-approval-and-curl-delegation`.
- `(10016)`: Ship this security fix in `v0.57.1` as a patch-compatible change with an explicit `release-compatibility.md` scenario row and downgrade note.
- `(10035)`: Keep the Account `wscred` OpenRouter key (`credentials.json`) as the single canonical key for Pi/Werk/catalog/verify and persist an opt-in linked `ws/curl` slot in `auth/http-auth.json` as an ordinary `https://openrouter.ai/...` Bearer slot with empty sealed material and NO `provider_ref` or unknown JSON fields on disk (runtime-only `json:"-"` linked flag + separate API view field). Under this encoding, `v0.57.0` loads and preserves the entry cleanly (sending empty Bearer -> 401 with zero secret leak, self-healing if the user enters a secret in `v0.57.0`).
  Rejected: (a) persisting `provider_ref` or a new JSON field (which breaks the entire HTTP Auth store in `v0.57.0` due to `wshttpauth/store.go:546-548` and `DisallowUnknownFields` at `:585-597`), (b) making HTTP Auth canonical for Pi/Werk (breaks Pi/Werk/catalog/voice on `v0.57.0` downgrade and couples LLM-only users to HTTP Auth), or (c) mirroring/syncing duplicate sealed secrets between stores (two copies, rotation/deletion drift).
  Fact correction (grounding, 2026-12-28; the encoding choice is unchanged): `v0.57.0` does load and preserve the entry, but it still synthesizes its own `provider:openrouter` slot, so "empty Bearer" and "self-healing" hold only partly. See `(10053)`.
- `(10036)`: Enforce linked-slot security invariants: (1) owner-only link creation (never auto-created, never agent-proposable via `http_auth.request_secret`), (2) ordinary first-class lifecycle (`explicit-grant` default visibility, per-session grants, deletable leaving Pi/Werk untouched, opt-in `delegable`), (3) locked scheme (`https`), host (`openrouter.ai`), port (`443`), and auth method (`bearer`) on linked slots (path prefix may narrow; retargeting—including via `target_slot_id` proposals at `http_auth_routes.go:320-340`—is refused to prevent Account-key exfiltration), (4) `linkedKeyChanged` (`account_routes.go:258-262`, `credential_routes.go:213-238`) fans out to every linked slot ID (replacing hardcoded `provider:openrouter` checks in `http_auth.go`, `http_auth_delegation.go`, `curl_approval.go`) with approvals pinning both `wscred` key generation and slot generation, (5) removing the Account key keeps the linked slot matching and fails closed (`httpAuthLinkedUnavailable`, no unauthenticated fallthrough), (6) `openrouter_voice` remains separate and `managed_provider` stays `"openrouter"` for linked slots.
  Rejected: mutable host/method or unauthenticated fallthrough on missing key.
- `(10037)`: Expose single-key link UX by extending existing Settings surfaces without a separate mockup round: (1) HTTP Auth modal (`frontend/src/http-auth-modal.ts`) adds an owner-only "Use Account OpenRouter key" option for `https://openrouter.ai/...` Bearer slots (hiding secret input, locking host/method, prefilling alias `openrouter`, defaulting visibility to `explicit-grant`), (2) HTTP Auth list (`wsdashboard/assets/dashboard-settings-http-auth.js`, `frontend/src/http-auth-requests-model.ts`) keeps `"Linked · no copy"` / `"Account key missing"` badges while enabling ordinary Edit, Grant, and Delete actions (replacing raw secret rotate with an Account-settings jump), (3) Account OpenRouter panel (`wsdashboard/assets/dashboard-settings-account-runtime.js`, reusing the Voice chip pattern at `:466`) adds a `ws/curl` link status/shortcut chip to create an explicit-grant linked slot or jump to HTTP Auth management, (4) update `mcp/toolsot/22_curl.d.ts`, `tools_generated.go`, golden, and `wsi18n/tables/*.json` so `domain: "openrouter"` is no longer advertised as built-in and produces a clear actionable notice when unregistered.
  Rejected: keeping linked rows read-only/non-grantable or requiring duplicate manual key entry.
  Fact correction (grounding, 2026-12-28): the "Account key missing" badge does not exist yet and is new; HTTP Auth rows have no Grant action today (see `(10055)`); the current Account jump targets the Pi panel, not OpenRouter.
- `(10038)`: Track as standalone 2-phase feature ticket `261228-feat-ws-curl-openrouter-first-class-linked-slot` (data compatibility `T0/T1` patch-safe; behavioral removal of automatic built-in `provider:openrouter` / `domain:"openrouter"` explicitly approved for `v0.57.1` by `(10016)=a`, recorded as the next sequential row in `ai-docs/manuals/release-compatibility.md` superseding the linked-slot parts of Rows 99 & 131 with an explicit downgrade note), promoted locally to `ready/` on Office PC and dispatched to Home Main (`구현 A` free slot) for `v0.57.1` inclusion.
  Fact correction (grounding, 2026-12-28): Row 136 also has a linked-slot part to supersede; see Phase 2.
  Rejected: retaining the automatic built-in OpenRouter exposure, omitting the explicit T0/T1 compatibility and downgrade note, or deferring the `v0.57.1` inclusion.
- `(10053)` [technical, auto-confirmed from grounding]: The compatibility row states the real `v0.57.0` downgrade behavior instead of "always empty Bearer, self-healing": `v0.57.0` restores its built-in slot behind the default-OFF `curl_access` toggle. With the linked slot ungranted, or through the `openrouter` alias, a request uses that built-in slot and the real Account key, as `v0.57.0` always did. With the linked slot granted or set to `default-shared`, an unqualified request is refused as ambiguous, and an empty Bearer is sent only when the linked slot is selected explicitly. Entering a secret there first needs the `openrouter` alias cleared (`conflict()`, `wshttpauth/store.go#L251-L252`). The link modal prefills slot name `openrouter`, not `default`, because names are immutable and `default` on `openrouter.ai` conflicts with the built-in slot.
  Rejected: changing the owner-approved `openrouter` alias prefill to avoid the conflict - the alias is the established address and only affects editing after a downgrade.
- `(10054)` [technical, auto-confirmed from grounding]: The runtime linked flag is derived from the slot's shape at load and again on save, before the `slotEqual` comparison, so a new link works without a daemon restart and an unchanged edit writes nothing: `bearer` method, all material empty, target `https`, host `openrouter.ai`, port `443`. No ordinary slot can have this shape, since Save requires a Bearer value (`wshttpauth/policy.go#L688-L712`). A linked slot refuses raw secret entry, and an ordinary slot is never converted in place; changing between them is delete and recreate. An empty-material Bearer slot outside that shape is refused when its credential is read, with an error naming that slot; the store still loads, so other slots keep working. An owner edit of a linked slot keeps it linked, decided from the stored slot; a changed scheme, host, port or method is refused.
  Rejected: a separate link marker file or metadata row - a second store that can disagree with the slot file.
- `(10055)` [technical, auto-confirmed from grounding]: "Grant" for linked slots means the existing per-session grant list in Session Controls, where linked slots now appear like any `explicit-grant` slot. The HTTP Auth list gets no new Grant control.
  Rejected: a Grant button in the HTTP Auth list - no ordinary slot has one, and a grant needs a session to apply to.
- `(10056)` [technical, auto-confirmed from grounding]: The API view and the owner save request use one field, `linked_provider` (value `"openrouter"`), separate from the on-disk slot shape. The frontend keys on it instead of `provider_ref` or the ID `provider:openrouter`. `provider_ref` leaves API slot responses. Agent proposals carrying `linked_provider`, and any proposal whose `target_slot_id` names a linked slot, are refused. The `target_slot_id` refusal happens on the owner side (`wsdashboard/http_auth_routes.go#L325`, `#L530`), never at submission, so an agent cannot learn which slot IDs exist or are linked; the owner can still open and reject the request.
  Rejected: reusing `provider_ref` on the wire - `v0.57.0` rejects it on disk, so sharing the name invites serializing it.
- `(10057)` [technical, auto-confirmed from design review]: When no slot holds the alias `openrouter` and no slot targets a host of that name, the resolver refuses a request to host `openrouter` before any DNS lookup, for the `domain` and `url` forms and for leads and subagents alike. The error says OpenRouter is no longer built in and points to Settings HTTP Auth; `resolveUnmanaged` and `resolveApproval` (`wsdashboard/curl_approval.go`) pass it through, so subagents see it too. A request to `openrouter.ai` with no slot is an ordinary unauthenticated request.
  Rejected: changing only the tool text - the request would go out as plain HTTP(S) to any LAN host named `openrouter`, with the caller's headers and body.
- `(10058)` [technical, auto-confirmed from design and completeness review]: A link is created only from the Settings-opened new-slot form. A save carrying `linked_provider` together with a `request_id` is refused, and the modal hides the option in lead-request modes. The Account chip opens that same modal with the option preselected and never saves directly. Creating a link requires a stored Account key: without one the option is disabled with a pointer to Account, and the save is refused.
  Rejected: letting the owner link while answering an agent's request - the agent would then have started the link, against `(10036)` item 1.
- `(10059)` [technical, auto-confirmed from design review]: The `/api/http-auth` slots view (`httpAuthSlotsView`, `wsdashboard/http_auth_routes.go#L232-L245`) gains one boolean, `linked_key_configured`, from the existing `HTTPAuth.linkedKey()`. The list badge and the modal option use it. The Account chip reads the same view when its section opens and after a key or link change; there is no polling.
  Rejected: a new endpoint for the chip - the slots view already has the data.
- `(10060)` [technical, auto-confirmed from design and completeness review]: The owner may set a linked slot's path prefix to any path on `https://openrouter.ai:443`, including widening it again, without re-entering a secret; each edit bumps the slot generation. A same-host request that only linked slots could govern but that falls outside their path is still refused, as `wsdashboard/http_auth.go#L251` does today, and the refusal text also names the path.
  Rejected: one-way narrowing - it forces delete and recreate without protecting the key, whose host stays fixed.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)
- Never serialize `ProviderRef` or any unknown JSON field into `auth/http-auth.json` (verified `v0.57.0` at `a485216eb4` rejects non-empty `provider_ref` at `wshttpauth/store.go:546-548` and enforces `DisallowUnknownFields` in `decodeStrict` at `:585-597`).
- Keep Pi, Werk, model catalog, verify/usage, and `openrouter_voice` reading `wscred` directly with zero behavioral regression.
- Follow `rule.unified-test-wait-criteria` and `frontend-fast-verify-policy-20261213`.
- Confidentiality standing rule (`rule.abstract-benchmark-as-legacy-cpp-20261228`): zero proprietary references (devenv-only code).

## Prior Decisions

- 261224-feat-ws-curl-domain-auth-store-and-secret-modal (2026-12-26, Decisions (7265)): "`default-shared` (low-risk shared slots such as OpenRouter, automatically usable when `ws/curl` is enabled on a session)" — bearing: contradiction-candidate
- 261224-feat-ws-curl-domain-auth-store-and-secret-modal (2026-12-26, Decisions (7585)): "Surface the existing `wscred.ProviderOpenRouter` key from `credentials.json` as a read-only linked `default-shared` slot" — bearing: contradiction-candidate
- 261227-feat-recursive-parent-approval-and-curl-delegation (2026-12-28, Decisions (9843)): "Keep the synthesized read-only linked OpenRouter slot non-delegable by default (`false`), while allowing the Owner to explicitly toggle `delegable` ON" — bearing: contradiction-candidate
- 261227-feat-recursive-parent-approval-and-curl-delegation (2026-12-28, Decisions (9838)): "Default approvals are single-use and bound to an immutable request digest" — bearing: constrains
- 261227-feat-ws-curl-async-job-model (2026-12-27, Decisions (9841)): "gating permissions solely on HTTP auth secret usage" — bearing: supports
- c3fc37e539 (2026-12-26, commit): "A grant binds only the immutable ID, so a recreated name cannot inherit a grant." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wshttpauth, wsdashboard, mcp/toolsot, frontend, wsi18n, compatibility manual |
| scope.surface | cross-module | HTTP auth store, curl resolver, approvals, settings UI, Session Controls |
| scope.new_public_symbol | yes | linked_provider API field per (10056) |
| scope.new_type_contract | yes | runtime linked flag and separate API slot view per (10035), (10054) |
| scope.test_surface | existing | all named Phase 1 test files exist; new cases go into them |
| complexity.reuse_points | confirmed | linkedKey, delegation.changed, httpAuthLinkedUnavailable, SaveIfGeneration, requireV0570Reads |
| complexity.side_effect_risk | high | removes a built-in credential path and changes approval invalidation |
| risk.correctness | high | linked detection, generation pinning and fail-closed resolution must agree |
| risk.fit | moderate | reuses existing slot, approval and settings patterns but replaces ID-based checks |
| risk.test | high | many Go and frontend fixtures assume the synthesized slot |
| risk.security_or_contract | high | Account key exfiltration surface and v0.57.0 sealed-store compatibility |

## Phases

Keep Phase descriptions aligned with the settled contracts in `(10015)`–`(10016)`, `(10035)`–`(10038)` and `(10053)`–`(10060)`, including the confirmed link encoding, security invariants, UX entrypoints, and compatibility-row wording.

### Phase 1: Remove Synthesized Default-Shared Slot & Implement Opt-In First-Class Linked OpenRouter Slot Backend

- Delete synthesized `provider:openrouter` slot injection (`wshttpauth/profile.go#L30-L42`; `wshttpauth/store.go#L131`, `#L156-L158`, and the `conflict()` input at `#L251`) so `openrouter` alias and `openrouter.ai` slots behave as ordinary first-class credentials without shadowing.
- Implement opt-in zero-copy Account OpenRouter key linkage per settled `(10035)`, `(10036)`, `(10054)`, `(10056)`, `(10057)` and `(10060)`, plus the save refusals of `(10058)` and the slots-view field of `(10059)`, across `wshttpauth/{profile,store,policy}.go`, `wsdashboard/{http_auth,http_auth_routes,http_auth_delegation,curl_approval,curl_managed,account_routes,credential_routes,http_auth_oauth_flow}.go`, and `mcp/toolsot/22_curl.d.ts` (+ regenerated `mcp/tools_generated.go`, and `mcp/testdata/tools_golden.json` if its content changes).
- Besides the ID checks named in `(10036)`, replace the ones at `wsdashboard/http_auth_routes.go#L641` (delete refusal) and `wsdashboard/curl_approval.go#L51`, `#L80`, `#L96`, and the `ProviderRef` branches at `wsdashboard/curl_managed.go#L20-L25`, `wsdashboard/http_auth.go#L251` and `wsdashboard/http_auth_routes.go#L325`, `#L334`, `#L530`.
- `Store.save` needs a linked-slot path past `ErrSecretRequired` and `validateMaterial` (`wshttpauth/store.go#L190-L261`), limited to the shape in `(10054)`. In `wsdashboard/http_auth_oauth_flow.go`, the `ProviderRef` refusals at `#L377` and `#L881` follow the linked flag.
- Keep the `LinkedOpenRouterID` constant only for the on-disk ID rejection at `wshttpauth/store.go#L547`, so the `browser`-tagged test that uses it still builds between phases.
- A stored `delegable` row for the old `provider:openrouter` ID (`wsmeta/http_auth_delegation.go`, development builds only) is never inherited by a linked slot, whose ID is a normal `slt_` ID.
- Update and expand Go unit & E2E tests (`wshttpauth/{store_test,policy_test}`, `wsdashboard/{http_auth_test,http_auth_routes_test,http_auth_delegation_test,curl_approval_test,curl_managed_test,curl_transfer_test}`, `mcp/{curl_approval_e2e_test,curl_e2e_test,curl_test}`), including a strict `v0.57.0`-compatibility fixture test proving a sealed empty-material Bearer slot loads cleanly without `provider_ref` or unknown fields, shadowing-fix test, host/method lock test (including `target_slot_id` proposal refusal), rotation invalidation across multiple linked slots, and missing-Account-key fail-closed test.
- Add tests for `(10057)` (no DNS lookup or dial, and the Settings pointer in the message, for both request forms, lead and subagent), `(10058)` (refused with `request_id` or without an Account key), `(10060)` (widen, narrow, outside-path refusal) and the malformed empty Bearer slot in `(10054)`.
- Also update tests that assume the synthesized slot: `wsdashboard/{curl_host_test,curl_transport_test}.go` and `wsmeta/http_auth_delegation_test.go`. Reuse `requireV0570Reads` (`wsdashboard/http_auth_delegation_test.go#L511`) for the `v0.57.0` fixture.

### Result (65e4c73fb4) - 2026-12-28

Removed the synthesized slot and gave owner-created Account links ordinary slot IDs and explicit-grant visibility by default. The sealed store retains the v0.57.0 schema. It derives the link from empty Bearer material on the locked OpenRouter origin. Both slot and Account generations bind approvals, and removing the key leaves matching links unavailable. Unregistered `openrouter` requests fail before DNS. The MCP description and generated tools changed, with identical wire golden output.

On `wsl-build`, 182 store and credential tests, 231 focused dashboard, MCP and metadata tests, 32 toolgen tests and 19 Pi, Werk and related checks passed. Coverage included `requireV0570Reads`, shadowing, pre-DNS refusal, owner-side `target_slot_id` refusal and multi-slot rotation and removal. Eight approval, grant and key tests passed five times under the race detector. Linux and Windows `go vet ./...` passed.

### Phase 2: Settings Account & HTTP Auth Single-Key UX, i18n, and Release-Compatibility Record

- Implement Settings HTTP Auth modal/list and Settings Account chip UI per settled `(10037)`, `(10055)`, `(10056)`, `(10058)` and `(10059)` across `frontend/src/lib/session-controls-panel.ts`, `frontend/src/lib/session-controls.ts`, `frontend/src/http-auth-modal.ts`, `frontend/src/http-auth-requests-model.ts`, `wsdashboard/assets/dashboard-settings-http-auth.js`, `wsdashboard/assets/dashboard-settings-account-runtime.js`, `wsdashboard/assets/dashboard-settings-account.js`, and `wsi18n/tables/*.json` (rebuild the frontend bundle via `node frontend/build.mjs --install`).
- Session Controls: `frontend/src/lib/session-controls-panel.ts#L130-L133` excludes linked slots from the grant list and `#L806` labels them by `provider_ref`; both must follow `(10055)` and `(10056)`.
- The Account jump uses `selectSection("account","openrouter")`, replacing `"pi"` at `wsdashboard/assets/dashboard-settings-http-auth.js#L258`. The new chip jumps with `selectSection("http_auth")`, which the Account panel does not receive today (`wsdashboard/assets/dashboard-settings.js`), and opens the modal per `(10058)`.
- Update all 11 locale tables, including the `js.http_auth.store.linked_*` strings that say a linked slot cannot be edited or deleted (`wsi18n/tables/en.json#L9588-L9591`).
- Update frontend model/unit tests and targeted `wsdashboard` capture/browser test (`http_auth_capture_browser_test.go:393`).
- Update `wsdashboard/testdata/{http-auth-settings,http-auth-modal,http-auth-requests,lead-popover}.test.cjs`, `frontend/src/lib/session-controls-{panel,live,draft}.test.ts` and `wsdashboard/frontend-settings-account-rework.test.js` where they pin linked-slot behavior.
- Append one row in `ai-docs/manuals/release-compatibility.md`, using the next free number at merge time, and move its "Next new row number" pointer (`#L199`, 139 at this HEAD; rows 139–141 are reserved by parallel `v0.57.2` tickets, so use 142 if they are still unlanded but reserved). It supersedes the linked-slot parts of Rows 99, 131 and 136 and documents the `v0.57.1` security removal, `T0/T1` store compatibility, and the `v0.57.0` downgrade behavior stated in `(10053)`.

### Result (369cf70953) - 2026-12-28

Both Settings entry points open the same owner form. Linked slots have editable paths and ordinary Session Controls grants. Account status refreshes on open and on changes. All 11 locale tables were updated. The lead settled compatibility Row 139 and advanced the next row to 140 for v0.57.1. This supersedes the reservation note and the linked-slot portions of Rows 99, 131 and 136. The row documents T0/T1 data compatibility, the old built-in fallback on downgrade and the independent Voice credential.

On `wsl-build`, 107 bundles built and package asset parity passed. `npm run --prefix frontend verify` passed with 8,814 JS tests passing and eight optional skips. Both wait ratchets, Windows static guards, CSS collision checks, frontend contracts, i18n, settings and manifest tests passed. `TestHTTPAuthCaptureBrowser` passed with no skips, including creation from Account, editing, grants, removal and unchanged Account key generation. The focused run included the standalone Account suite and passed 233 tests. Integrated verification reported eight warnings across three jobs, comprising three SSH notices, two unchanged bundle size flags per build and an empty toolgen filter followed by all 32 toolgen tests passing.

Four independent large reviewers cleared correctness, fit, tests and performance for both phases at `802b494360..369cf70953` with zero Critical or Important findings. Minor notes covered Account chip CSS placement, repeated provider checks, standalone Account test selection and additional linked OAuth and key-status assertions.

## Verification

- Fast quantitative gates first: targeted `go test` across `./internal/wshttpauth/...`, `./internal/wsdashboard/...`, `./internal/mcp/...`, `./internal/wsmeta/...`, `./internal/wsi18n/...`, `./internal/frontendcontract/...`, `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, and targeted `-tags browser -run TestHTTPAuthCaptureBrowser ./internal/wsdashboard` check (no unfiltered browser suite).
- Verify `v0.57.0` downgrade fixture test, shadowing regression test, unregistered-alias refusal test, `target_slot_id` retarget refusal test, Account key rotation/delete fail-closed tests, and Pi/Werk non-regression through the existing `./internal/wscred/...` and OpenRouter-related `./internal/wsagent` tests.
