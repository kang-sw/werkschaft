---
title: "0.57 ws/curl 도메인·슬롯별 범용 인증 저장소 및 에이전트 시크릿 등록 모달"
blocked-by: [261224-feat-at-rest-secret-envelope-encryption, 261224-feat-session-curl-access-toggle-and-ws-curl]
related:
  261224-feat-openrouter-shared-key-fallback-pi-and-voice: sibling 0.56.x OpenRouter credential consumer
  261224-feat-forge-github-gitlab-builtin-extension: built-in GitHub/GitLab panel consuming this 0.57 shared auth store per (7302)=a
---

# General-Purpose Per-Domain/Slot Auth Store and Async Agent Secret Registration Modal for `ws/curl` (0.57)

## Background

`261224-feat-session-curl-access-toggle-and-ws-curl` adds the opt-in Session Controls `curl_access` toggle and unified `ws/curl` Tier-2 MCP tool with server-side managed credential injection for OpenRouter only (`openrouter.ai` / alias `openrouter`, backed by `wscred.ProviderOpenRouter`), behind an extensible managed-domain registry seam. Meanwhile, `261224-feat-at-rest-secret-envelope-encryption` (Track 2, `0.57.0` T3) introduces an OS-backed hybrid AES-256-GCM envelope encryption module (Windows DPAPI, macOS `IOPlatformUUID` + per-install salt, Linux/WSL `/etc/machine-id` + per-install salt) with zero new external dependencies and zero CGo.

To extend `ws/curl` safely beyond OpenRouter to arbitrary internal and external HTTP APIs (such as GitHub, Jira, internal REST services, and machine-to-machine OAuth2 endpoints), Werkschaft needs:

- **(domain + slot + optional alias) auth profiles** stored at rest using Track 2's encryption module, limiting multi-slot blast radius and keeping LLM provider credentials decoupled.
- **An agent-propose → user-complete async secret registration modal flow** so raw secrets remain 100% outside LLM context, prompts, tool outputs, logs, and transcripts while avoiding MCP timeouts during human key issuance.

Verified baseline facts informing this design:

- `credentials.json` preserves unknown fields on read/write (though Track 2 migrates it to `schema_version: 2` on `0.57.0` and `0.56.x` refuses writes on unknown versions).
- `/auth/provider/token` is a non-MCP daemon HTTP endpoint.
- The existing OAuth implementation in Werkschaft is OpenAI-SIWC-only and does not provide generic per-domain OAuth2 flows.

## Decisions

- **(7262)=a:** Dedicated encrypted store file reusing Track 2's OS-backed hybrid AES-256-GCM envelope encryption module — keep per-domain/slot HTTP auth profiles in a separate encrypted file rather than merging into the LLM provider credentials file (isolates blast radius from LLM provider/account slots, keeps Track 2 migration simple, enables T0 extension on `0.57.0`).
  - *Rejected:* `(7262)` b merging HTTP auth into a v2 section of `credentials.json`.
- **(7263)=a:** v1 core 5 auth methods & injection scope — (1) Bearer header, (2) custom Header (name + optional prefix), (3) Basic (username/password), (4) Query parameter (with mandatory automatic URL redaction/masking in logs, errors, and audit), and (5) OAuth2 `client_credentials` (machine-to-machine token acquisition, in-memory token caching, and automatic refresh). Request-body (Body) credential injection remains explicitly deferred to v2. *(Interactive browser OAuth — Authorization Code + PKCE and Device Flow with encrypted `refresh_token` rotation — was originally deferred to v2 here and subsequently pulled forward into v1 by `(7302)=a` below.)*
  - *Rejected:* `(7263)` c static 4 only without `client_credentials`.
- **(7302)=a:** Shared `0.57` auth store 4 alignment seams & v1 interactive OAuth promotion for built-in Forge (`261224-feat-forge-github-gitlab-builtin-extension`) — pull interactive browser OAuth (`oauth2_device` for GitHub Device Flow and `oauth2_pkce` for GitLab PKCE with encrypted `refresh_token` rotation) forward from v2 into v1 alongside PAT fallback, and include four foundational seams upfront so built-in extensions never create a second credential store or require schema re-migration:
  1. **Encrypted token union:** Support `oauth2_device` and `oauth2_pkce` (`access_token`, `refresh_token`, `expires_at`, `scopes`, `token_endpoint`) in the Track 2 AES-256-GCM envelope schema from day one.
  2. **`git_host` ↔ `api_host` mapping:** Support canonical host mapping and profile binding (`github.com` → `api.github.com`, GHE `<host>` → `<host>/api/v3`, GitLab `<host>` → `<host>/api/v4`).
  3. **Internal Go consumer API + direct user sign-in entry point:** Expose a daemon-internal Go consumer seam (`Resolve` / `RoundTripper`, decoupled from per-session `ws/curl` toggles while preserving zero raw-secret exposure to LLM context) and share the user-initiated sign-in / PAT registration modal entry point across Forge/settings and lead-proposed async cards.
  4. **Consistent token scrubbing & `fs_denied` boundary:** Extend `wsredact` consistently for `PRIVATE-TOKEN`, `ghp_`, `gho_`, and `github_pat_`; respect `fs_denied.go:144-154` (`~/.config/gh` block — never silently scrape CLI credentials from disk; allow only explicit user-initiated import if offered).
  - *Rejected:* `(7302)` b PAT-only Forge v1 deferring `Sign in with...` to v2; `(7302)` c `Sign in with...` only without PAT/self-hosted support.
- **(7264)=a:** Async secret registration request card + prefilled modal UX, restricted to top-level leads only — the lead proposes only a non-secret recipe (target host/path, slot name, optional alias, auth method, injection field, reason); the call returns pending immediately and displays a dashboard notification card (same async pattern as `session.call_user` / `session.request_hire`) to avoid MCP timeouts and typing interruption during 1–5 minute key issuance; clicking opens a prefilled modal displaying an unforgeable target host/path and injection location where the user enters the secret directly into the `0.57` encrypted store, waking the lead via mailbox with safe metadata only (saved/cancelled status, domain, slot, auth method). Confused-deputy invariant: agents can never read, delete, or silently change an existing slot's secret, target host/path, or injection location; any request modifying an existing slot's host/path or injection location must display a prominent red diff warning and force explicit user re-confirmation (or secret re-entry).
  - *Rejected:* `(7264)` b synchronous modal wait; `(7264)` c allowing delegated child workers to invoke secret registration.
- **(7265)=a:** Per-slot visibility tier & per-session `ws/curl` slot selection — classify each stored slot as either `default-shared` (low-risk shared slots such as OpenRouter, automatically usable when `ws/curl` is enabled on a session) or explicit per-session grant (sensitive slots such as GitHub, Jira, internal prod, requiring explicit selection in Session Controls for that session).
  - *Rejected:* `(7265)` b exposing all stored slots to every `ws/curl`-enabled session; `(7265)` c forcing manual per-session selection for every slot including OpenRouter.
- **(7266)=ok:** Ticket placement, prerequisite chain, and `0.57` T0 compatibility posture — keep this as a standalone `todo/` ticket (`261224-feat-ws-curl-domain-auth-store-and-secret-modal`) `blocked-by` `261224-feat-at-rest-secret-envelope-encryption` and `261224-feat-session-curl-access-toggle-and-ws-curl` (keeping `v0.56.2` locked to the 4 agreed fixes per `(7200)=a` / `(7260)=a`), with a T0 additive compatibility posture on top of `0.57.0` (dedicated encrypted store file + additive MCP tool and session UI; Track 2 owns the `0.57.0` T3 boundary).

## Constraints

- **Held in `todo/` until `v0.56.2` ships and the `0.57` track opens (`(7200)=a` / `(7260)=a`).** Do not promote to `ready/` or land on `0.56.x`.
- **Zero raw secret leakage:** Raw secrets, injected headers, query-parameter values, Basic auth payloads, and OAuth2 `client_credentials` client secrets / acquired access tokens must never appear in LLM context, tool outputs, audit logs, error messages, or transcripts. Enforce mandatory automatic URL redaction/masking for query-parameter credentials and reuse `wsdashboard.RedactCredentials` plus active secret masking.
- **Inherited `ws/curl` host-matching, redirect, and boundary guardrails (`261224-feat-session-curl-access-toggle-and-ws-curl`, `(7178)=a`, `(7226)`, `(7227)`):**
  - Inject managed credentials only for exact matched target hosts/paths.
  - Never forward managed credentials across redirects (inherit `http.ErrUseLastResponse` refusal or strip credentials across redirect hops if redirect-following is enabled).
  - Keep blocking the Werkschaft daemon's own loopback port (`127.0.0.0/8`, `::1`, `::ffff:127.0.0.1`, `0.0.0.0`, `::`, `localhost` matching `d.Endpoint().Port`) across dial and proxy paths while allowing other localhost dev servers and internal LAN targets.
  - Preserve caller auth-header collision rejection, unconfigured-slot fail-closed behavior, `PermissionReadOnly` refusal, and workspace / `fs_denied` file boundaries.
- **Deferred to v2 (explicitly out of scope):**
  - Request-body (Body) credential injection. *(Interactive browser OAuth — `oauth2_device` / `oauth2_pkce` with encrypted `refresh_token` rotation — was promoted into v1 per `(7302)=a`.)*
- **Zero external crypto dependencies / no CGo:** Reuse Track 2's OS-backed hybrid AES-256-GCM envelope encryption module (`crypto/*` stdlib + existing `golang.org/x/sys/windows`). Keep decrypted/master key material cached in bounded process memory after startup/load (no repeated disk reads, DPAPI calls, or KDF derivations on hot request paths), protect the store file with owner-only permissions (`CREATE_NEW` + owner-only `SecurityDescriptor` on Windows, `0600` on POSIX), and preserve Track 2's threat model (offline backup/cloud-sync/disk-theft protection, not defense against a malicious process running under the same OS user).
- **Schema & visual deferral:** Detailed MCP tool names/arguments/event wire schemas and dashboard modal / Session Controls visual design (`/lead-mockup`) will be finalized during `0.57` `ready/` promotion. Do NOT treat unconfirmed parameter names or storage layouts as settled contracts here.
- **Implementation Conventions manuals to follow at promotion/implementation time (per `AGENTS.md`):**
  - Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
  - Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)
  - Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
  - Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
  - Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
  - Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
  - Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
  - Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)

## Alignment Notes to Settle Before `ready/` Promotion

*(Not settled decisions — resolve during `0.57` `ready/` promotion alongside exact wire schemas, `/lead-mockup`, and `## Route Facts` population.)*

1. **Master-key sharing with Track 2:** Align with `261224-feat-at-rest-secret-envelope-encryption` design note #1 on whether this dedicated HTTP auth store shares Track 2's wrapped master-key envelope or maintains its own wrapped DEK through the same helper module.
2. **OpenRouter slot bridge:** Define how the existing `wscred.ProviderOpenRouter` key in `credentials.json` is surfaced as a `default-shared` slot for `ws/curl` without duplicating keys or disrupting `werk`, `pi-rpc`, or voice STT consumers (`261224-feat-openrouter-shared-key-fallback-pi-and-voice`).
3. **Internal `http://` vs `https://`-only managed auth:** `261224-feat-session-curl-access-toggle-and-ws-curl` `(7226)` strictly requires `https://` for managed-domain credential injection. Confirm whether internal localhost/LAN `http://` slots remain rejected or require an explicit per-slot opt-in and warning in the registration modal.
4. **Redirect policy nuance:** `261224-feat-session-curl-access-toggle-and-ws-curl` `(7226)` refuses automatic redirects on managed-auth requests (`http.ErrUseLastResponse`). Confirm whether multi-slot auth keeps returning 3xx responses directly or permits following redirects with explicit credential stripping.
5. **Multi-slot selection & OAuth2 cache bounds:** Finalize how `ws/curl` selects among multiple slots for the same domain (explicit slot/alias vs default), `client_credentials` token cache eviction/bounds and refresh skew, and the next free T0 Scenario Sheet row in `ai-docs/manuals/release-compatibility.md`.
6. **UI & i18n parity:** Finalize the async notification card, prefilled registration modal (including the red diff warning layout), and Session Controls explicit-grant slot selector via `/lead-mockup`, covering all 11 locale tables under `internal/wsi18n/tables/*.json`.

## Phases

### Phase 1: Dedicated Encrypted Per-Domain/Slot Auth Store, `ws/curl` Multi-Slot Integration, and Async Secret Registration Card/Modal

*(High-level backlog scope — exact wire schemas, file paths, UI mockups, and `## Route Facts` are finalized upon `0.57` track opening and `ready/` promotion.)*

#### Intended Behavior

1. **Dedicated Encrypted Per-Domain/Slot Auth Store (`(7262)=a`, `(7263)=a`, `(7265)=a`, `(7302)=a`):**
   - Persist per-`(domain, slot, optional alias)` HTTP auth profiles in a dedicated encrypted store file separate from `credentials.json`, reusing Track 2's OS-backed hybrid AES-256-GCM envelope encryption module with zero external dependencies and zero CGo.
   - Store non-secret profile metadata (target host/path scope, optional `git_host` ↔ `api_host` mapping, slot name, optional alias, auth method, injection field/name/prefix, visibility tier: `default-shared` vs explicit per-session grant) alongside envelope-encrypted secret material.
   - Support all v1 auth methods:
     1. Bearer header (`Authorization: Bearer <secret>`).
     2. Custom header (configured header name + optional prefix).
     3. Basic auth (username/password).
     4. Query parameter (injected at request time with mandatory automatic URL redaction/masking in logs, errors, and audit entries).
     5. OAuth2 `client_credentials` (machine-to-machine token acquisition against a configured token endpoint, bounded in-memory token caching, and automatic refresh prior to expiry/on expiry without exposing client secrets or tokens).
     6. Interactive OAuth2 `oauth2_device` (GitHub Device Flow) and `oauth2_pkce` (GitLab Authorization Code + PKCE) with envelope-encrypted `access_token`, `refresh_token` rotation, `expires_at`, `scopes`, and `token_endpoint` (`(7302)=a`).
   - Expose a daemon-internal Go consumer API (`Resolve` / `RoundTripper`, decoupled from per-session `ws/curl` toggles while keeping raw secrets out of LLM context) and a direct user-initiated sign-in / PAT modal entry point for built-in consumers such as Forge (`(7302)=a`).
   - Keep owner-only file permissions (`CREATE_NEW` + owner-only `SecurityDescriptor` on Windows, `0600` on POSIX), atomic write-and-replace semantics, bounded in-memory caching after load, fail-closed diagnostics on corrupt/wrong-machine envelopes (never silently clobbering encrypted data), consistent `wsredact` scrubbing (`PRIVATE-TOKEN`, `ghp_`, `gho_`, `github_pat_`), and strict `fs_denied.go` compliance (never silently scraping `~/.config/gh`).
2. **`ws/curl` Multi-Slot Resolution & Per-Session Visibility Isolation (`(7265)=a`):**
   - Generalize the extensible managed-domain registry seam from `261224-feat-session-curl-access-toggle-and-ws-curl` to resolve stored `(domain, slot, optional alias)` profiles for the active session.
   - When `curl_access` is enabled on a session:
     - `default-shared` slots (such as OpenRouter) are automatically usable for exact matched target hosts/paths.
     - Explicit per-session grant slots (such as GitHub, Jira, internal prod) are usable only when explicitly selected for that session in Session Controls.
   - Inherit all `ws/curl` safety guardrails: exact host/path matching, no credential forwarding across redirects (refuse redirect via `http.ErrUseLastResponse` or strip credentials on hop), daemon-self-port loopback/unspecified/proxy block, caller auth-header collision rejection, unconfigured-slot fail-closed errors, `PermissionReadOnly` refusal, workspace/`fs_denied` boundaries, and full secret masking (including query-parameter URL redaction and `client_credentials` token/secret suppression).
3. **Async Top-Level-Lead Secret Registration Card & Prefilled Modal (`(7264)=a`):**
   - Expose an additive top-level-lead-only MCP capability (refusing delegated child workers) allowing a lead to propose only a non-secret recipe: target host/path, slot name, optional alias, auth method, injection field, and reason.
   - Return `pending` immediately and emit a dashboard notification card following the same async pattern as `session.call_user` / `session.request_hire` so human key issuance (1–5 minutes) neither times out MCP calls nor interrupts typing.
   - Clicking the notification card opens a prefilled dashboard modal showing an **unforgeable** target host/path and injection location where the user enters the secret directly into the `0.57` encrypted store (never traversing LLM context, prompts, or tool results).
   - Enforce the confused-deputy invariant: agents can never read, delete, or silently alter an existing slot's secret, target host/path, or injection location. Any request attempting to change an existing slot's host/path or injection location must display a prominent **red diff warning** and require explicit user re-confirmation (or secret re-entry).
   - Upon user completion or cancellation, wake the originating top-level lead via mailbox with safe metadata only (saved/cancelled status, domain, slot, auth method — zero secret values).
4. **Deferred to v2 (Explicitly Excluded):**
   - Request-body (Body) credential injection. *(Interactive browser OAuth `oauth2_device` / `oauth2_pkce` was promoted into v1 per `(7302)=a`.)*
5. **Verification Expectations:**
   - **Encryption & store lifecycle:** AES-256-GCM envelope round-trip via Track 2 helper (zero CGo / zero new deps), separation from `credentials.json`, owner-only permissions, and fail-closed corrupt/wrong-key handling without overwriting existing data.
   - **All v1 auth methods & Forge seams (`(7263)=a`, `(7302)=a`):** Bearer header, custom Header (with and without prefix), Basic auth, Query parameter injection, OAuth2 `client_credentials` token acquisition/cache/refresh, `oauth2_device` / `oauth2_pkce` envelope storage + `refresh_token` rotation, `git_host` ↔ `api_host` mapping, and internal Go consumer `Resolve`/`RoundTripper` decoupled from per-session `ws/curl` toggles.
   - **Redaction & non-leakage:** Query-parameter URL redaction/masking in returned errors, logs, and audit entries; `wsredact` scrubbing for `PRIVATE-TOKEN`, `ghp_`, `gho_`, `github_pat_`, and OAuth2 secrets/tokens across tool outputs, audit envelopes, logs, and mailbox wakeups; zero silent reads of `~/.config/gh`.
   - **Host/redirect guardrails:** Exact host/path injection matching; zero credential forwarding across redirects (3xx refusal via `http.ErrUseLastResponse` or stripped hop); daemon-self-port block preserved while other localhost/LAN targets remain reachable; caller auth-header collision rejection.
   - **Confused-deputy & red-diff guard:** Agents cannot read, delete, or silently mutate existing slots; modifying an existing slot's target host/path or injection location triggers the prominent red diff warning and blocks save without explicit user re-confirmation (or secret re-entry).
   - **Top-level-lead-only gate:** Delegated child workers are refused on secret registration requests (and on Session Controls slot-grant mutation).
   - **Session slot isolation:** `default-shared` slots are usable automatically when `curl_access` is enabled; explicit-grant slots are refused unless explicitly granted to that session in Session Controls and cannot bleed across sessions.
   - **Async card/modal/mailbox flow:** Immediate `pending` return, notification card creation, prefilled modal rendering with unforgeable target host/path and injection location, direct save to the encrypted store, and mailbox wakeup carrying only safe metadata on both save and cancel.
   - **Compatibility & parity:** Source-backed T0 Scenario Sheet row in `ai-docs/manuals/release-compatibility.md` (on top of `0.57.0`), `internal/mcp` cross-surface parity tests, 11-locale `internal/wsi18n` parity tests, frontend verify/contract checks, and unified Go test wait criteria (`ai-docs/manuals/testing.md`).
