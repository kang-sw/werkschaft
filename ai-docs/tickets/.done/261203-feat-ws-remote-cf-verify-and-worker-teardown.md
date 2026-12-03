---
title: "Cloudflare 릴레이 검증 안정화·연결 해제·Worker 삭제 및 QR 미연결 가드"
related:
  261202-feat-ws-remote-bridge-engine: extends
  261202-feat-ws-remote-chat-pwa-and-drawer: extends
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: c3c278ff15b15f38
sage-review-completeness-reviewed: c3c278ff15b15f38
completed: 2026-12-03
---

# Cloudflare Relay Verification Hardening, Disconnect/Worker Teardown, and QR Unconfigured Guard

## Background

Live dogfooding of Cloudflare Remote Relay auto-deploy (`2026-12-03`) exposed four operational and UX gaps:

1. **First-time `*.workers.dev` provisioning exceeds 45s:** `wrangler deploy` and `wrangler secret put HOST_TOKEN` succeeded for a brand-new Worker (`ws-remote-relay-b8ed9085.ws-remote-relay.workers.dev`), but initial DNS + Let's Encrypt TLS certificate provisioning exceeded `CFDeployRunner.verifyPropagation`'s 45-second budget. All 12 fast-failing probes failed before the Worker began returning `HTTP/2 200 {"status":"ok","protocol":"ws-remote-relay/v1"}` ~2–3 minutes later.
2. **Opaque verify diagnostics and no verify-only retry:** `verifyPropagation` collapsed Go transport errors (DNS `no such host`, TLS handshake error, connection refused, timeout) into a single generic `health 0 network_or_protocol_error` string and the Serve UI did not render the deployed `worker_url`, although `CFDeployStatus.WorkerURL` already exposes it (agents-plugin-tool/internal/wsremote/cf_deploy.go#L65-L73; agents-plugin-tool/frontend/src/remote-chat/ui-serve.ts#L100-L110). Retrying forced a full redundant `wrangler deploy` + `HOST_TOKEN` secret rotation even though deployment and secret upload had already succeeded.
3. **No UI/API disconnect or Cloudflare Worker teardown:** Switching back to local-only was supported by `Bridge.UpdateServeConfig` but had no dedicated disconnect control in the Serve card (agents-plugin-tool/internal/wsremote/bridge.go#L1034-L1059), and there was no mechanism (`wrangler delete`) to undeploy/delete the Cloudflare Worker and clean up the local staged directory (`cf-remote-relay/<worker>/`).
4. **Confusing QR `HTTP 409` when relay is unconfigured:** When `ServeStatus` remained `local_only` (before connecting or after a `[verify]` failure), `QR 발급 / 재발급` stayed clickable. Clicking it returned `409 {"error":{"code":"relay_not_configured","message":"relay is not configured"}}`, but `RemoteRequestError` discarded `error.message` and surfaced only `Remote request failed (HTTP 409)`.

Owner confirmed scope (`(1580)=a`) to ticket all `[verify]` improvements, two-tier disconnect/Worker teardown (`wrangler delete`), and the QR unconfigured guard/error clarity together for `ready/` handoff.

## Decisions

### 1. Compatibility Tier — T0 Transparent
- **Choice:** Keep `PRAGMA user_version = 1` and leave the existing 6-column `bridge_serve` table untouched (`agents-plugin-tool/internal/wsremote/bridge_store.go`). Persist pending Cloudflare deploy metadata in a new additive table:
  ```sql
  CREATE TABLE IF NOT EXISTS bridge_cf_deploy (
    singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
    worker_name TEXT NOT NULL DEFAULT '',
    account_id TEXT NOT NULL DEFAULT '',
    pending_relay_url TEXT NOT NULL DEFAULT '',
    cf_owned_devices INTEGER NOT NULL DEFAULT 0,
    updated_at INTEGER NOT NULL DEFAULT 0
  );
  ```
- **Why (source-backed T0 proof):** `OpenBridgeStore` (`bridge_store.go:146-153`) rejects `PRAGMA user_version > 1`, and `writeBridgeConfig` (`bridge_store.go:342-348`) executes a positional `INSERT INTO bridge_serve VALUES(1,?,?,?,?,?)`. Adding a 7th column to `bridge_serve` or bumping `user_version` would break reads or writes in older binaries (T3). A separate `CREATE TABLE IF NOT EXISTS` table is completely ignored by older binaries while preserving full read/write compatibility on `bridge_serve`.
- **Additive HTTP/JSON surfaces (T0):** Existing `CFDeployStatus.worker_url` plus new optional fields `can_verify_only` and `last_probe_detail` (agents-plugin-tool/internal/wsremote/cf_deploy.go#L65-L73) and `ServeStatusView` (`worker_name`, `has_staged_cf_worker`, `can_verify_only`) plus new endpoints (`POST /api/remote/serve/cf-deploy/verify`, `POST /api/remote/serve/disconnect`, `POST /api/remote/serve/cf-deploy/teardown`) are ignored by older clients.
- **Rejected:** Adding `pending_relay_url` directly to `bridge_serve` or bumping `PRAGMA user_version` (causes T3 breakage on old binaries).

### 2. Propagation Verification Budget & Transport Diagnostics
- **Choice:**
  - Raise the default `verifyPropagation` total budget in `agents-plugin-tool/internal/wsremote/cf_deploy.go` from `45s` to `120s` (configurable via `CFDeployOptions.VerifyBudget` so unit tests stay instantaneous with injected clocks).
  - Keep retry backoff `min(attempts, 5)` seconds (`1s, 2s, 3s, 4s, 5s...`) and bound each individual HTTP probe to `min(15s, remaining)` so a single hanging TCP connection cannot consume the entire budget.
  - Extend `CheckRelayHealth` / `verifyPropagation` to classify Go transport errors via typed error inspection (`*net.DNSError`, TLS/x509 errors, `syscall.ECONNREFUSED`, `context.DeadlineExceeded` / `net.Error.Timeout()`, JSON decode) into fixed closed-vocabulary diagnostic codes (`dns_lookup_failed`, `tls_handshake_failed`, `connection_refused`, `timeout`, `decode_error`, fallback `network_or_protocol_error`) paired with static non-secret detail phrases for `CFDeployStatus.last_probe_detail` (never copying raw `err.Error()`, remote response bodies, `HOST_TOKEN`, `Authorization` headers, or secret query params, preserving `cf_deploy.go:377-378`), and surface the validated non-secret `CFDeployStatus.worker_url` (`https://<worker>.<subdomain>.workers.dev`) in the Serve progress/error UI and failure summary. (agents-plugin-tool/internal/wsremote/cf_deploy.go#L65-L73)
- **Rejected:** Indefinite polling without timeout (hangs deploy state); keeping generic `network_or_protocol_error` (makes DNS/TLS propagation indistinguishable from broken Worker config); reflecting raw `err.Error()` or remote relay error text (risks credential reflection per `cf_deploy.go:377-378`).

### 3. Verify-Only Retry Path (`POST /api/remote/serve/cf-deploy/verify`)
- **Choice:**
  - Immediately after `wrangler deploy` parses `workerURL` and `wrangler secret put HOST_TOKEN` succeeds, persist `{worker_name, account_id, pending_relay_url, updated_at}` into `bridge_cf_deploy` alongside `pending_host_token` in `bridge_serve`.
  - Expose `can_verify_only: bool` and `worker_url: string` in `CFDeployStatus` (true whenever `pending_host_token != ""` and `pending_relay_url != ""`, surviving daemon restarts). (agents-plugin-tool/internal/wsremote/cf_deploy.go#L65-L73)
  - Add async single-flight `CFDeployRunner.VerifyPending() (CFDeployStatus, error)` -> `Bridge.VerifyPendingCFDeploy() (CFDeployStatus, error)` -> `POST /api/remote/serve/cf-deploy/verify` matching `Start(accountID)`'s lifecycle contract:
    - Synchronously validates under the active-operation lock (`409 deploy_running` if busy; `409 no_pending_deploy` if pending URL or pending token is absent) before spawning the background verification goroutine, then returns `200 {"job_id": "...", "state": "running"}`.
    - Streams live `cf_deploy_progress` updates (including `worker_url`, `can_verify_only`, and `last_probe_detail`) over `/api/remote/local/ws` and supports `CancelCFDeploy` so drawer close/reload does not abort a 120s verification sweep.
    - Skips `preflight`/`oauth`/`deploy`/`secret`, enters step `verify`, runs `verifyPropagation(ctx, pendingRelayURL, hostID, pendingHostToken)`, promotes via `PromotePendingHostToken(TransportCFOAuth, pendingRelayURL)`, clears `pending_relay_url` in `bridge_cf_deploy` while preserving `worker_name`/`account_id` and setting `cf_owned_devices = 1`, advances to `connect`, and invokes `OnConnect`.
  - In `ui-serve.ts`, when `status.can_verify_only` is true (e.g. after `[verify]` timeout or after reopen with pending deploy), render a primary **"검증·연결만 다시 시도"** ("Retry verify & connect") button alongside the secondary **"전체 재배포"** ("Full redeploy") button, and display the target `worker_url` in the progress/error panel.
- **Rejected:** Forcing a full `wrangler deploy` + `HOST_TOKEN` rotation on every `[verify]` timeout (unnecessarily slow and churns Worker versions/secrets); binding `POST /api/remote/serve/cf-deploy/verify` synchronously to the HTTP request context (aborts on drawer close/reload and loses live progress/cancel parity with `Start`).

### 4. Two-Tier Disconnect & Cloudflare Worker Teardown
- **Choice:** Separate reversible local disconnect from destructive Cloudflare Worker removal while upholding `13460900` (remote destruction/revocation confirmed before local authorization removal; no cross-origin token leakage):
  1. **Disconnect (keep Worker): `POST /api/remote/serve/disconnect`**
     - Calls `Bridge.DisconnectRemote(ctx)` (serialized cleanly; refused with `409 deploy_running` if a CF deploy/verify/teardown is running).
     - Closes the remote WS transport and switches active `ServeConfig` to `TransportLocalOnly` with empty `RelayURL` and empty active `HostToken`, keeping `bridge_devices` and the remote Cloudflare Worker intact.
     - **Fast-reconnect credential recovery & CF device ownership (`(1587)=a`):** When disconnecting from `TransportCFOAuth` (with non-empty active `RelayURL` and `HostToken`), atomically stash `(RelayURL, HostToken)` into `(bridge_cf_deploy.pending_relay_url, bridge_serve.pending_host_token)` and set `cf_owned_devices = 1` in `bridge_cf_deploy` (preserving `worker_name`/`account_id` and covering pre-existing `cf_oauth` installs upgraded to this binary) before clearing active `RelayURL`/`HostToken`. This sets `can_verify_only = true` immediately so reconnecting later is a single-click `POST /api/remote/serve/cf-deploy/verify` (**"검증·연결만 다시 시도"**) with zero `wrangler deploy`, OAuth prompt, or `HOST_TOKEN` rotation, while staying T0-safe on older binaries (older binaries see `local_only` and clear `pending_host_token` on any full deploy). When disconnecting from `TransportDirectRelayWS`, do not stash custom-relay credentials into CF pending fields and do not set `cf_owned_devices` (preserving `13460900`'s origin-isolation rule); reconnecting uses the Advanced Direct Connect form. Whenever `UpdateServeConfig` configures `TransportDirectRelayWS`, clear `cf_owned_devices = 0` in `bridge_cf_deploy`.
     - While disconnected (`local_only`), single-device `RevokeDevice` continues to refuse per `13460900` (`TestBridgeRevokeWithoutRelay`) until reconnected or torn down.
     - Exposed in the Serve card when currently connected (`transport_kind != local_only`) as **"원격 연결 끊기 (Worker 유지)"** ("Disconnect (keep Worker)").
  2. **Delete Cloudflare Worker (full teardown): `POST /api/remote/serve/cf-deploy/teardown`**
     - Accepts an optional JSON body `{"account_id":"..."}` for multi-account Cloudflare parity with `Start(accountID)`.
     - Guarded in `ui-serve.ts` by an explicit in-UI confirmation dialog explaining that the Cloudflare Worker (`ws-remote-relay-...`) will be deleted, paired mobile devices will be revoked, and local Werkschaft agent session history will remain untouched.
     - Server flow (`CFDeployRunner.Teardown(ctx, accountID)` -> `Bridge.TeardownCFWorker(ctx, accountID)`, serialized under the CF runner lock; `409 deploy_running` if busy):
       a. Resolve worker name from `bridge_cf_deploy.worker_name` (falling back to `CFWorkerName(hostID)`), validate it matches `^[a-z0-9][a-z0-9-]{0,62}$` before any CLI or filesystem use, and resolve effective `account_id` from the request parameter or persisted `bridge_cf_deploy.account_id`.
       b. **Delete remote Worker first (zero-mutation rollback & `13460900` compliance):** Run `npx --yes wrangler delete --force --name <worker>` in the staged worker directory (creating a minimal staged dir or running from `WorkDir` if absent) with `CI=1`, `CLOUDFLARE_ACCOUNT_ID=<account_id>`, and a bounded timeout (`60s`, inheriting wrangler OAuth config). Classify CLI output with explicit precedence: check OAuth/authentication failure patterns (`auth_required`, e.g., not authenticated / `wrangler login` / auth error code `10000`/`9109`) and multi-account prompts (`multiple_accounts_select` returning parsed `accounts: [{id, name}]` for retry with explicit `account_id`) **first**, then treat Cloudflare Worker-absent outputs (`10007` / `script_not_found` / `"does not exist"` / `"not found"` / `404`) as idempotent success, and return `teardown_failed` for any other non-zero exit. If `wrangler delete` fails (`auth_required`, `multiple_accounts_select`, `teardown_failed`, or timeout/cancel), return immediately without mutating `bridge_serve`, `bridge_devices`, `wsremote.Store`, `bridge_cf_deploy`, or the staged directory.
       c. **Local cleanup only after Worker deletion or confirmed absence (`(1587)=a`):** Deleting the Worker destroys its Durable Object and all relay slots atomically at Cloudflare. Once step (b) succeeds or confirms the Worker is absent:
          - Purge local paired devices (`Mailbox.RevokeClient(deviceID)`, purge pending outbox rows via `Mailbox.AckOutbox`, delete from `bridge_devices`, clear in-memory `online`/`flights`, never touching local daemon session transcripts/history) and reset `bridge_serve` to `TransportLocalOnly` with empty `relay_url`, `host_token`, and `pending_host_token` **only** when `TransportKind == TransportCFOAuth` OR (`TransportKind == TransportLocalOnly` AND `bridge_cf_deploy.cf_owned_devices == 1`).
          - Otherwise (active `TransportDirectRelayWS`, `direct_relay_ws`-origin `TransportLocalOnly` with `cf_owned_devices == 0`, or an unowned `10007` miss with `cf_owned_devices == 0`): preserve `bridge_devices` (and active `TransportDirectRelayWS` `bridge_serve` config) untouched so non-CF devices are never stripped locally without remote relay revocation (`13460900`), clearing only `pending_host_token` (when not actively used), `bridge_cf_deploy`, and the staged directory.
          - Clear `bridge_cf_deploy` (including resetting `cf_owned_devices = 0`) and remove only the staged worker subdirectory `filepath.Join(WorkDir, worker)` via `os.RemoveAll` (guarded against path traversal / verifying clean child containment so `WorkDir` itself can never be removed).
- **Rejected:** Deleting the Cloudflare Worker automatically on daemon shutdown or disconnect (violates one-time deploy reuse and destroys paired devices unexpectedly); deleting local agent chat transcripts during teardown (unrelated to remote relay); clearing CF credentials permanently on disconnect without a fast-reconnect path (forces redundant `wrangler deploy` + token rotation); revoking/deleting local `bridge_devices` before `wrangler delete` succeeds (violates `13460900` and breaks OAuth-failure rollback); purging `bridge_devices` unconditionally in `local_only` state without confirmed CF ownership (violates `13460900` for `direct_relay_ws` devices); restricting CF device cleanup exclusively to active `cf_oauth` (leaves unrevocable orphaned CF devices after Disconnect -> Delete Worker); adding a separate reconnect endpoint/schema when `pending_relay_url` + `pending_host_token` + `VerifyPending` already solves it cleanly at T0.

### 5. QR Unconfigured Guard, `RemoteRequestError` Detail Surfacing & Localization
- **Choice:**
  - In `agents-plugin-tool/frontend/src/remote-chat/ui-serve.ts`, disable the `QR 발급 / 재발급` button (`issue.disabled = true`) whenever `ServeStatus` indicates the relay is not ready (`transport_kind === "local_only" || !relay_url || !has_host_token`), and show a concise muted hint beneath the button ("먼저 Cloudflare 자동 연결 또는 직접 연결을 완료하세요" / English equivalent in `ui-strings.ts`).
  - Preserve `adapters.ts:510`'s untrusted-relay credential-reflection boundary: `RemoteRequestError` must **never** copy arbitrary `error.message` from external relay calls (`redeemPairingURI`). Map known backend error codes (`relay_not_configured`, `deploy_running`, `no_pending_deploy`, `auth_required`, `teardown_failed`) to localized static copy in `ui-strings.ts` and surface them in `ui-shell.ts`'s `report()` toast and `ui-serve.ts` error panel (optionally retaining bounded `serverMessage` only on trusted localhost `LocalRemoteAPI` responses for unrecognized local codes, never from remote relays).
  - Register every new `t(...)` UI string in both `agents-plugin-tool/frontend/src/remote-chat/ui-strings.ts` and all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/*.json` under the `js.remote.text.` prefix (matching `dashboard-remote-chat.js:30-33`).
- **Rejected:** Leaving `QR 발급 / 재발급` clickable in `local_only` state and exposing raw HTTP status numbers without actionable cause; copying untrusted remote relay `error.message` strings into `RemoteRequestError` (violates `adapters.ts:510`).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)

- **Implementation Conventions manuals (read before editing):**
  - `ai-docs/manuals/release-compatibility.md` — maintain T0 compatibility (`bridge_serve` 6 columns, `PRAGMA user_version = 1`, additive `bridge_cf_deploy` table).
  - `ai-docs/manuals/performance.md` — keep status reads I/O-light; bound all subprocess and HTTP verification calls with explicit timeouts and cancellation.
  - `ai-docs/manuals/testing.md` — inject fake clocks, HTTP clients, and command runners in Go tests; never sleep in real time (`120s`) during unit tests.
  - `ai-docs/manuals/frontend-typescript.md` — edit TypeScript under `agents-plugin-tool/frontend/src/remote-chat/` and rebuild/check both dashboard assets and `site/remote/app.mjs` (`node build.mjs --install && node build.mjs --check && node build.mjs --target=site && node build.mjs --target=site --check`).
  - `ai-docs/manuals/dashboard-style.md` — keep new Serve panel buttons, inline hints, and teardown confirmation dialog consistent with Werkschaft's borderless tonal surface tokens.
  - `ai-docs/manuals/shipped-surface-boundary.md` — keep all user-facing messages and error hints downstream-neutral.
- **Security:** Never log, persist in plaintext outside `remote-bridge.sqlite` (`0600`), or include `HOST_TOKEN` / `pending_host_token` / OAuth tokens in `CFDeployStatus`, HTTP JSON error responses, or DOM strings (agents-plugin-tool/internal/wsremote/cf_deploy.go#L65-L73, #L377-L378). Never reflect untrusted remote relay `error.message` strings into `RemoteRequestError` (`adapters.ts:510`).
- **Localization (`wsi18n`):** Add all new `js.remote.text.*` keys across all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/*.json` and pass `go test ./internal/wsi18n/...`.
- **Out of scope:** Hosting the mobile PWA (`site/remote/`) inside the Cloudflare Worker (PWA stays static GitHub Pages); altering the `ws-pair://v1?...` URI format.

## Prior Decisions

- 003456c2 (2026-12-03, commit): "Cloudflare secret rollout is asynchronous: verify immediately, then progressive backoff under a 45-second context budget." — bearing: supports
- 13460900 (2026-12-03, commit): "Revoke relay slots before local authorization or pending rows; accept relay HTTP 404/410 as already revoked and reject an unconfigured relay for relay-backed devices." — bearing: constrains (honored by running `wrangler delete` first so remote Worker/DO destruction or 404/10007 absence is confirmed before removing local `bridge_devices` and purging outbox rows via `AckOutbox`, and by keeping `RevokeDevice` refused while disconnected)
- 4170fea5 (2026-12-03, commit): "Both public health and authenticated slots must succeed before promotion and OnConnect." — bearing: constrains
- 69d33c3c (2026-12-03, commit): "Implemented isolated Type 2 SQLite sidecar remote-bridge.sqlite (PRAGMA user_version = 1) with single held connection, EXCLUSIVE locking, WAL mode" — bearing: constrains
- 261202-feat-ws-remote-relay-v1 (2026-12-02, Result): "Storage was split into deploy/cf-remote-relay/src/store.js to separate persistence from transport." — bearing: supports
- 261201-epic-ws-companion-remote (2026-12-01, Cross-Child Decisions): "One-click Cloudflare OAuth auto-deploy + transport-agnostic RemoteTransport + collapsed advanced direct URL" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsremote/, agents-plugin-tool/internal/wsdashboard/remote_chat_routes.go, agents-plugin-tool/internal/wsi18n/tables/, agents-plugin-tool/frontend/src/remote-chat/ |
| scope.surface | cross-module | wsremote Bridge and CFDeployRunner, dashboard HTTP routes, wsi18n tables, frontend adapters and UI |
| scope.new_public_symbol | yes | CFDeployMetadata, VerifyPending, Teardown, VerifyPendingCFDeploy, DisconnectRemote, TeardownCFWorker are proposed exports |
| scope.new_type_contract | yes | CFDeployMetadata and CFDeployOptions.VerifyBudget; new HTTP endpoints and JSON fields |
| scope.test_surface | existing | agents-plugin-tool/internal/wsremote/cf_deploy_test.go, bridge_store_test.go, bridge_test.go; agents-plugin-tool/internal/wsdashboard/remote_chat_routes_test.go; agents-plugin-tool/internal/wsi18n/; agents-plugin-tool/frontend/src/remote-chat/ui-serve.test.ts, adapters.test.ts |
| complexity.reuse_points | confirmed | CFDeployRunner single-flight runner and Now/Sleep hooks; CheckRelayHealth; Bridge.UpdateServeConfig; BridgeStore pending-token promotion |
| complexity.side_effect_risk | high | Deletes a remote Worker, paired device authorization, credentials, and a local staged directory |
| risk.correctness | high | Atomic credential promotion and rollback across restart must coexist with disconnect and teardown |
| risk.fit | moderate | Extends existing Serve and deploy flows across backend, routes, and shared frontend |
| risk.test | high | External OAuth/delete outcomes, timing budgets, restart recovery, and old-writer compatibility require deterministic fixtures |
| risk.security_or_contract | high | Credential diagnostics, destructive path validation, device revocation, and mixed-version SQLite writers |

## Phases

### Phase 1: CF Verification Hardening, Disconnect/Teardown Lifecycle, and QR Unconfigured Guard

Implement the end-to-end backend, HTTP routes, and Remote Chat Serve UI updates:

1. **Store & Compatibility (`agents-plugin-tool/internal/wsremote/bridge_store.go`):**
   - Add `CREATE TABLE IF NOT EXISTS bridge_cf_deploy (...)` (with `worker_name`, `account_id`, `pending_relay_url`, `cf_owned_devices`, `updated_at`) keeping `bridge_serve` at 6 columns and `PRAGMA user_version = 1`.
   - Add typed helpers to get/set/clear `CFDeployMetadata{WorkerName, AccountID, PendingRelayURL, CFOwnedDevices, UpdatedAt}` (with atomic clearing of `pending_relay_url` and setting `cf_owned_devices = 1` on CF promote while retaining `worker_name`/`account_id`, clearing `cf_owned_devices = 0` when switching to `TransportDirectRelayWS`, and full clear on teardown).
2. **CF Deploy Runner & Transport Diagnostics (`agents-plugin-tool/internal/wsremote/cf_deploy.go`, `transport.go`, `bridge.go`):**
   - Raise default `verifyPropagation` budget to `120s` (via `CFDeployOptions.VerifyBudget`), cap per-probe timeout to `min(15s, remaining)`, classify DNS/TLS/connect/timeout/decode failures via typed Go error inspection into fixed closed-vocabulary codes and static detail phrases without leaking secrets, and surface `worker_url`, `can_verify_only`, and `last_probe_detail` on `CFDeployStatus`. (agents-plugin-tool/internal/wsremote/cf_deploy.go#L65-L73)
   - Persist `{worker_name, account_id, pending_relay_url}` after `wrangler secret put HOST_TOKEN` succeeds; set `cf_owned_devices = 1` on CF deploy/verify promotion; clear `cf_owned_devices = 0` when `UpdateServeConfig` configures `TransportDirectRelayWS`. Add async single-flight `VerifyPending() (CFDeployStatus, error)` and `Teardown(ctx, accountID)` on `CFDeployRunner` plus `VerifyPendingCFDeploy() (CFDeployStatus, error)`, `DisconnectRemote(ctx)`, and `TeardownCFWorker(ctx, accountID)` on `Bridge`.
   - `DisconnectRemote`: close remote WS, clear active `ServeConfig` to `TransportLocalOnly` (empty `RelayURL` and active `HostToken`) while preserving `bridge_devices`, and when disconnecting from `TransportCFOAuth` stash `(RelayURL, HostToken)` into `(bridge_cf_deploy.pending_relay_url, bridge_serve.pending_host_token)` and set `cf_owned_devices = 1` (covering upgraded pre-existing `cf_oauth` installs) so 1-click `VerifyPendingCFDeploy` reconnects without `wrangler deploy`.
   - `TeardownCFWorker` / `Teardown`: resolve `account_id` from request or `bridge_cf_deploy.account_id`, run `npx --yes wrangler delete --force --name <worker>` FIRST with `CLOUDFLARE_ACCOUNT_ID` (checking `auth_required` and `multiple_accounts_select` before `10007`/not-found idempotent success, returning `teardown_failed` on other errors with zero local mutation on failure); only after Worker deletion or confirmed absence, purge local `bridge_devices` (`Mailbox.RevokeClient` + `AckOutbox`) and reset `bridge_serve` to `local_only` strictly when `TransportKind == TransportCFOAuth` or (`TransportKind == TransportLocalOnly` with `cf_owned_devices == 1`), preserve `bridge_devices` for active `TransportDirectRelayWS` / `direct_relay_ws`-origin `local_only` / unowned `10007` misses, clear `bridge_cf_deploy` (resetting `cf_owned_devices = 0`), and safely remove only `filepath.Join(WorkDir, worker)`.
3. **Dashboard HTTP Routes (`agents-plugin-tool/internal/wsdashboard/remote_chat_routes.go`):**
   - Expose `POST /api/remote/serve/cf-deploy/verify` (async `200 {"job_id","state":"running"}` matching `/start`), `POST /api/remote/serve/disconnect`, and `POST /api/remote/serve/cf-deploy/teardown` (accepting optional `{"account_id":"..."}`, returning `409` for `deploy_running`, `no_pending_deploy`, `multiple_accounts_select` with `accounts`, and `401`/`502` for `auth_required`/`teardown_failed`).
   - Include `worker_name`, `has_staged_cf_worker`, and `can_verify_only` on `ServeStatusView` / CF deploy status responses.
4. **Frontend Serve UI, Error Mapping & Localization (`agents-plugin-tool/frontend/src/remote-chat/ui-serve.ts`, `ui-shell.ts`, `adapters.ts`, `ui-strings.ts`, `agents-plugin-tool/internal/wsi18n/tables/*.json`):**
   - Keep `RemoteRequestError` free of untrusted external relay `error.message` (`redeemPairingURI`), optionally retain bounded `serverMessage` on trusted localhost `LocalRemoteAPI` responses, and map `relay_not_configured`, `deploy_running`, `no_pending_deploy`, `auth_required`, and `teardown_failed` to translated copy in `ui-strings.ts` + `ui-shell.ts` `report()` + `ui-serve.ts`.
   - Register all new `js.remote.text.*` keys across all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/*.json`.
   - Disable `QR 발급 / 재발급` with an inline hint when relay is unconfigured (`local_only` / empty `relay_url` / `!has_host_token`).
   - Show deployed `worker_url`, render **"검증·연결만 다시 시도"** when `can_verify_only` is true alongside full redeploy, and add **"원격 연결 끊기 (Worker 유지)"** + confirmed **"Cloudflare Worker 삭제"** teardown controls.
   - Rebuild and verify both dashboard bundles and `site/remote/app.mjs`.

**Verification expectations:**
- Go `-race` tests in `internal/wsremote`:
  - `verifyPropagation` succeeds after >45s simulated elapsed time within 120s budget (injected fake clock/client).
  - Transport error classification covers DNS, TLS, connection refused, timeout, and decode failure using fixed vocabulary without leaking tokens or raw remote strings in `CFDeployStatus` or error messages. (agents-plugin-tool/internal/wsremote/cf_deploy.go#L65-L73)
  - `VerifyPendingCFDeploy` runs as an async single-flight job (supporting `CancelCFDeploy` and `cf_deploy_progress` streaming), promotes `pending_host_token` + `pending_relay_url` across `OpenBridgeStore` reopen without invoking `wrangler deploy`, and synchronously rejects with `no_pending_deploy` / `deploy_running` when appropriate.
  - T0 regression test verifies a legacy positional `INSERT INTO bridge_serve VALUES(1,?,?,?,?,?)` still succeeds on a DB initialized with `bridge_cf_deploy` and `PRAGMA user_version = 1`.
  - `DisconnectRemote` transitions `cf_oauth` to `local_only` with empty active `relay_url`/`host_token`, preserves `bridge_devices`, stashes pending CF credentials and sets `cf_owned_devices = 1` (including for upgraded pre-existing `cf_oauth` installs without prior `bridge_cf_deploy` rows) for 1-click `VerifyPendingCFDeploy` reconnect without `wrangler`, keeps `direct_relay_ws` credentials isolated (not stashed in CF pending, `cf_owned_devices = 0`), and keeps `RevokeDevice` refused while disconnected.
  - `TeardownCFWorker` covers success (Worker deleted first with persisted/explicit `account_id`, then `Mailbox.RevokeClient` + `AckOutbox` purge + `bridge_devices` delete + `bridge_serve`/`bridge_cf_deploy` reset for active `cf_oauth` and for `cf_oauth`-origin `local_only` with `cf_owned_devices == 1`), idempotent Worker-not-found (`10007`/404), OAuth failure (`auth_required`), multi-account prompt (`multiple_accounts_select`), and generic failure (`teardown_failed`) zero-mutation rollback (preserving `bridge_serve`, `bridge_devices`, `bridge_cf_deploy`, and staged dir), preservation of `bridge_devices` for active `direct_relay_ws`, `direct_relay_ws`-origin `local_only` (`cf_owned_devices == 0`), and unowned `10007` misses, and safe removal of `filepath.Join(WorkDir, worker)` only.
- Go `-race` HTTP route & i18n tests in `internal/wsdashboard` and `internal/wsi18n` for `/serve/cf-deploy/verify`, `/serve/disconnect`, `/serve/cf-deploy/teardown`, `409` guards, and 11-locale key parity.
- Frontend tests & checks: `node build.mjs --install && node build.mjs --check && npm run verify && node build.mjs --target=site && node build.mjs --target=site --check` + `node --check site/remote/app.mjs` + `python3 scripts/generate-package-assets.py --check` + `GOOS=windows go vet -mod=readonly ./...` (including unit tests proving `redeemPairingURI` still strips untrusted relay `error.message` while localhost errors render localized code messages).

### Result (499ace11) - 2026-12-03

- **Landed commits (`00ed198e..499ace11` on `impl/track/v0.55.1/quill-xbox-ahead`):**
  - `8af776342` / `a0b331c66` / `c3da4ec5b`: Added T0-compatible additive `bridge_cf_deploy` table (keeping `PRAGMA user_version = 1` and 6-column `bridge_serve`, auto-creating on existing v1 DBs) with RAM-cached `CFDeployMetadata` and atomic disconnect/promote/teardown transitions; raised `verifyPropagation` default budget to `120s` with `min(15s, remaining)` per-probe timeouts and typed closed-vocabulary transport diagnostics (`dns_lookup_failed`, `tls_handshake_failed`, `connection_refused`, `timeout`, `decode_error`, `network_or_protocol_error`) without secret reflection; added async single-flight `VerifyPending`/`VerifyPendingCFDeploy`, two-tier `DisconnectRemote` (stashing CF credentials and setting `cf_owned_devices = 1`, keeping `direct_relay_ws` isolated), and wrangler-delete-first `Teardown`/`TeardownCFWorker` with `13460900` ownership-gated purge and child-contained staged-dir removal; exposed zero-I/O `worker_name`, `has_staged_cf_worker`, `can_verify_only` on `ServeStatusView`.
  - `3080eb683`: Exposed `POST /api/remote/serve/cf-deploy/verify`, `POST /api/remote/serve/disconnect`, and `POST /api/remote/serve/cf-deploy/teardown` in `internal/wsdashboard/remote_chat_routes.go` with static non-secret error codes (`409 deploy_running`/`no_pending_deploy`/`invalid_pending_deploy`/`multiple_accounts_select` with `detail.accounts`, `401 auth_required`, `502 teardown_failed`, `503 bridge_unavailable`) and full route security/lifecycle `-race` tests.
  - `4697c3fc0`: Updated `frontend/src/remote-chat/{types,adapters,ui-serve,ui-shell,ui-strings,ui-styles}.ts`, tests, and all 11 locale tables under `internal/wsi18n/tables/*.json` (13 new `js.remote.text.*` keys) to preserve untrusted-relay error stripping on `redeemPairingURI`, map trusted localhost error codes to localized copy, disable QR issuance with an inline hint while unconfigured, render `worker_url`/`last_probe_detail`, offer primary verify-only retry alongside full redeploy, and add Disconnect + confirmed Cloudflare Worker Teardown modal with multi-account retry.
  - `499ace117`: Addressed both `code-review-lite` Important findings — restricted Worker-absence recognition (`isCFWorkerAbsentOutput`) to Cloudflare Workers API evidence while rejecting npm E404, missing executable/config, and bare HTTP 404 with zero local mutation; serialized `Bridge.UpdateServeConfig` behind `CFDeployRunner.TryBeginOperation()` (`PUT /api/remote/serve/config` -> `409 deploy_running` during active CF operations) with deterministic regression tests.
- **Verification:**
  - `env -u WS_MCP_NAMESPACE go test -race -count=1 ./internal/wsremote/...` — PASS (`30.583s`)
  - `env -u WS_MCP_NAMESPACE go test -race -count=1 -run 'TestRemote' ./internal/wsdashboard` — PASS (`6.397s`)
  - `env -u WS_MCP_NAMESPACE go test -short -race -count=1 ./internal/wstestutil` — PASS (`22.982s`)
  - `env -u WS_MCP_NAMESPACE GOOS=windows go vet -mod=readonly ./...` — PASS (exit 0)
  - `python3 agents-plugin-tool/scripts/generate-package-assets.py && python3 agents-plugin-tool/scripts/generate-package-assets.py --check` — PASS (exit 0)
  - `cd agents-plugin-tool/frontend && node build.mjs --install && node build.mjs --check && npm run verify && node build.mjs --target=site && node build.mjs --target=site --check` + `node --check site/remote/app.mjs` — PASS (`657/657` tests, 19 dashboard bundles + `site/remote/app.mjs` checked)
  - `env -u WS_MCP_NAMESPACE go test -race -count=1 -v ./internal/wsi18n/...` — all 11-locale parity, duplicate, placeholder, and `TestRemoteUITextKeysFollowLookupInputs` checks PASSED with zero missing or unused `js.remote.text.*` keys (two unrelated pre-existing failures remain on `track/v0.55.1`: `gear.theme.auto*` in `testdata/pre_effects/dashboard.tmpl` and unused `chip.bulk.*`/`chip.open`)
- **Decisions:**
  - Serialized `Bridge.UpdateServeConfig` behind `CFDeployRunner.TryBeginOperation()` (mapping contention to `409 deploy_running`) so concurrent `VerifyPendingCFDeploy` cannot promote CF credentials over a newly saved `direct_relay_ws` configuration.
  - Restricted `Teardown` Worker-absence detection to explicit Cloudflare API evidence (`10007`, `script_not_found`, `/workers/scripts/` 404, or explicit Worker/script absence phrases) so npm E404, missing CLI/config, or generic proxy 404 errors never trigger local device purge.
