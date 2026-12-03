---
title: "Cloudflare 릴레이 검증 안정화·연결 해제·Worker 삭제 및 QR 미연결 가드"
related:
  261202-feat-ws-remote-bridge-engine: extends
  261202-feat-ws-remote-chat-pwa-and-drawer: extends
---

# Cloudflare Relay Verification Hardening, Disconnect/Worker Teardown, and QR Unconfigured Guard

## Background

Live dogfooding of Cloudflare Remote Relay auto-deploy (`2026-12-03`) exposed four operational and UX gaps:

1. **First-time `*.workers.dev` provisioning exceeds 45s:** `wrangler deploy` and `wrangler secret put HOST_TOKEN` succeeded for a brand-new Worker (`ws-remote-relay-b8ed9085.ws-remote-relay.workers.dev`), but initial DNS + Let's Encrypt TLS certificate provisioning exceeded `CFDeployRunner.verifyPropagation`'s 45-second budget. All 12 fast-failing probes failed before the Worker began returning `HTTP/2 200 {"status":"ok","protocol":"ws-remote-relay/v1"}` ~2–3 minutes later.
2. **Opaque verify diagnostics and no verify-only retry:** `verifyPropagation` collapsed Go transport errors (DNS `no such host`, TLS handshake error, connection refused, timeout) into a single generic `health 0 network_or_protocol_error` string and hid the deployed `worker_url`. Retrying forced a full redundant `wrangler deploy` + `HOST_TOKEN` secret rotation even though deployment and secret upload had already succeeded.
3. **No UI/API disconnect or Cloudflare Worker teardown:** Switching back to local-only had no dedicated disconnect control in the Serve card, and there was no mechanism (`wrangler delete`) to undeploy/delete the Cloudflare Worker and clean up the local staged directory (`cf-remote-relay/<worker>/`).
4. **Confusing QR `HTTP 409` when relay is unconfigured:** When `ServeStatus` remained `local_only` (before connecting or after a `[verify]` failure), `QR 발급 / 재발급` stayed clickable. Clicking it returned `409 {"error":{"code":"relay_not_configured","message":"relay is not configured"}}`, but `RemoteRequestError` discarded `error.message` and surfaced only `Remote request failed (HTTP 409)`.

Owner confirmed scope (`(1580)=a`) to ticket all `[verify]` improvements, two-tier disconnect/Worker teardown (`wrangler delete`), and the QR unconfigured guard/error clarity together for `ready/` handoff.

## Decisions

### 1. Compatibility Tier — T0 Transparent
- **Choice:** Keep `PRAGMA user_version = 1` and leave the existing 6-column `bridge_serve` table untouched (`agents-plugin-tool/internal/wsremote/bridge_store.go`). Persist pending Cloudflare deploy metadata in a new additive table:
  ```sql
  CREATE TABLE IF NOT EXISTS bridge_cf_deploy (
    singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
    worker_name TEXT NOT NULL DEFAULT '',
    pending_relay_url TEXT NOT NULL DEFAULT '',
    updated_at INTEGER NOT NULL DEFAULT 0
  );
  ```
- **Why (source-backed T0 proof):** `OpenBridgeStore` (`bridge_store.go:146-153`) rejects `PRAGMA user_version > 1`, and `writeBridgeConfig` (`bridge_store.go:342-348`) executes a positional `INSERT INTO bridge_serve VALUES(1,?,?,?,?,?)`. Adding a 7th column to `bridge_serve` or bumping `user_version` would break reads or writes in older binaries (T3). A separate `CREATE TABLE IF NOT EXISTS` table is completely ignored by older binaries while preserving full read/write compatibility on `bridge_serve`.
- **Additive HTTP/JSON surfaces (T0):** New optional fields on `DeployStatus` (`worker_url`, `can_verify_only`, `last_probe_detail`) and `ServeStatusView` (`worker_name`, `has_staged_cf_worker`, `can_verify_only`) plus new endpoints (`POST /api/remote/serve/cf-deploy/verify`, `POST /api/remote/serve/disconnect`, `POST /api/remote/serve/cf-deploy/teardown`) are ignored by older clients.
- **Rejected:** Adding `pending_relay_url` directly to `bridge_serve` or bumping `PRAGMA user_version` (causes T3 breakage on old binaries).

### 2. Propagation Verification Budget & Transport Diagnostics
- **Choice:**
  - Raise the default `verifyPropagation` total budget in `agents-plugin-tool/internal/wsremote/cf_deploy.go` from `45s` to `120s` (configurable via `CFDeployOptions.VerifyBudget` so unit tests stay instantaneous with injected clocks).
  - Keep retry backoff `min(attempts, 5)` seconds (`1s, 2s, 3s, 4s, 5s...`) and bound each individual HTTP probe to `min(15s, remaining)` so a single hanging TCP connection cannot consume the entire budget.
  - Extend `CheckRelayHealth` / `verifyPropagation` to classify transport errors into explicit diagnostic codes (`dns_lookup_failed`, `tls_handshake_failed`, `connection_refused`, `timeout`, `decode_error`, fallback `network_or_protocol_error`) with a short sanitized detail string (never including `HOST_TOKEN`, `Authorization` headers, or secret query params), and include the non-secret `worker_url` (`https://<worker>.<subdomain>.workers.dev`) in `DeployStatus` and failure messages.
- **Rejected:** Indefinite polling without timeout (hangs deploy state); keeping generic `network_or_protocol_error` (makes DNS/TLS propagation indistinguishable from broken Worker config).

### 3. Verify-Only Retry Path (`POST /api/remote/serve/cf-deploy/verify`)
- **Choice:**
  - Immediately after `wrangler deploy` parses `workerURL` and `wrangler secret put HOST_TOKEN` succeeds, persist `{worker_name, pending_relay_url, updated_at}` into `bridge_cf_deploy` alongside `pending_host_token` in `bridge_serve`.
  - Expose `can_verify_only: bool` and `worker_url: string` in `DeployStatus` (true whenever `pending_host_token != ""` and `pending_relay_url != ""`, surviving daemon restarts).
  - Add `CFDeployRunner.VerifyPending(ctx)` -> `Bridge.VerifyPendingCFDeploy(ctx)` -> `POST /api/remote/serve/cf-deploy/verify`:
    - Runs under the same active-operation lock as `Start` (`409 deploy_running` if busy; `409 no_pending_deploy` if pending URL or pending token is absent).
    - Skips `preflight`/`oauth`/`deploy`/`secret`, enters step `verify`, runs `verifyPropagation(ctx, pendingRelayURL, hostID, pendingHostToken)`, promotes via `PromotePendingHostToken(TransportCFOAuth, pendingRelayURL)`, clears `pending_relay_url` in `bridge_cf_deploy`, advances to `connect`, and invokes `OnConnect`.
  - In `ui-serve.ts`, when `status.can_verify_only` is true (e.g. after `[verify]` timeout or after reopen with pending deploy), render a primary **"검증·연결만 다시 시도"** ("Retry verify & connect") button alongside the secondary **"전체 재배포"** ("Full redeploy") button, and display the target `worker_url` in the progress/error panel.
- **Rejected:** Forcing a full `wrangler deploy` + `HOST_TOKEN` rotation on every `[verify]` timeout (unnecessarily slow and churns Worker versions/secrets).

### 4. Two-Tier Disconnect & Cloudflare Worker Teardown
- **Choice:** Separate reversible local disconnect from destructive Cloudflare Worker removal:
  1. **Disconnect (keep Worker): `POST /api/remote/serve/disconnect`**
     - Calls `Bridge.DisconnectRemote(ctx)` (serialized cleanly; refused with `409 deploy_running` if a CF deploy/verify/teardown is running).
     - Switches `ServeConfig` to `TransportLocalOnly` with empty `RelayURL` and empty active `HostToken`, closes the remote WS transport, and keeps `bridge_devices` and the remote Cloudflare Worker intact so reconnecting later is fast.
     - Exposed in the Serve card when currently connected (`transport_kind != local_only`) as **"원격 연결 끊기 (Worker 유지)"** ("Disconnect (keep Worker)").
  2. **Delete Cloudflare Worker (full teardown): `POST /api/remote/serve/cf-deploy/teardown`**
     - Guarded in `ui-serve.ts` by an explicit in-UI confirmation dialog explaining that the Cloudflare Worker (`ws-remote-relay-...`) will be deleted, paired mobile devices will be revoked, and local Werkschaft agent session history will remain untouched.
     - Server flow (`CFDeployRunner.Teardown(ctx)` -> `Bridge.TeardownCFWorker(ctx)`, serialized under the CF runner lock; `409 deploy_running` if busy):
       a. Resolve worker name from `bridge_cf_deploy.worker_name`, falling back to `CFWorkerName(hostID)`.
       b. Best-effort revoke each active device slot on the relay (`DELETE /v1/hosts/<host>/slots/<slot>`) if a relay client is configured, then remove all paired devices from `bridge_devices` (never touching local daemon session transcripts/history).
       c. Run `npx --yes wrangler delete --force --name <worker>` in the staged worker directory (creating a minimal staged dir or running from `WorkDir` if absent) with a bounded timeout (`60s`, inheriting wrangler OAuth config).
       d. Treat Cloudflare "not found" / `10007` / script-absent output as idempotent success. If `wrangler` fails due to missing/expired OAuth, return structured error `auth_required` without silently claiming the Worker was deleted.
       e. On delete success (or confirmed absent): disconnect bridge to `TransportLocalOnly`, clear `relay_url`, `host_token`, `pending_host_token`, clear `bridge_cf_deploy`, and remove only the staged worker subdirectory `filepath.Join(WorkDir, worker)` via `os.RemoveAll` (guarded against path traversal / never removing `WorkDir` itself).
- **Rejected:** Deleting the Cloudflare Worker automatically on daemon shutdown or disconnect (violates one-time deploy reuse and destroys paired devices unexpectedly); deleting local agent chat transcripts during teardown (unrelated to remote relay).

### 5. QR Unconfigured Guard & `RemoteRequestError` Detail Surfacing
- **Choice:**
  - In `agents-plugin-tool/frontend/src/remote-chat/ui-serve.ts`, disable the `QR 발급 / 재발급` button (`issue.disabled = true`) whenever `ServeStatus` indicates the relay is not ready (`transport_kind === "local_only" || !relay_url || !has_host_token`), and show a concise muted hint beneath the button ("먼저 Cloudflare 자동 연결 또는 직접 연결을 완료하세요" / English equivalent in `ui-strings.ts`).
  - In `agents-plugin-tool/frontend/src/remote-chat/adapters.ts`, preserve `serverMessage` alongside `code` on `RemoteRequestError`, and map known backend error codes (`relay_not_configured`, `deploy_running`, `no_pending_deploy`, `auth_required`, `teardown_failed`) to localized user-facing copy in `ui-strings.ts` instead of displaying bare `Remote request failed (HTTP 409)`.
- **Rejected:** Leaving `QR 발급 / 재발급` clickable in `local_only` state and exposing raw HTTP status numbers without actionable cause.

## Constraints

- **Implementation Conventions manuals (read before editing):**
  - `ai-docs/manuals/release-compatibility.md` — maintain T0 compatibility (`bridge_serve` 6 columns, `PRAGMA user_version = 1`, additive `bridge_cf_deploy` table).
  - `ai-docs/manuals/performance.md` — keep status reads I/O-light; bound all subprocess and HTTP verification calls with explicit timeouts and cancellation.
  - `ai-docs/manuals/testing.md` — inject fake clocks, HTTP clients, and command runners in Go tests; never sleep in real time (`120s`) during unit tests.
  - `ai-docs/manuals/frontend-typescript.md` — edit TypeScript under `agents-plugin-tool/frontend/src/remote-chat/` and rebuild/check both dashboard assets and `site/remote/app.mjs` (`node build.mjs --install && node build.mjs --check && node build.mjs --target=site && node build.mjs --target=site --check`).
  - `ai-docs/manuals/dashboard-style.md` — keep new Serve panel buttons, inline hints, and teardown confirmation dialog consistent with Werkschaft's borderless tonal surface tokens.
  - `ai-docs/manuals/shipped-surface-boundary.md` — keep all user-facing messages and error hints downstream-neutral.
- **Security:** Never log, persist in plaintext outside `remote-bridge.sqlite` (`0600`), or include `HOST_TOKEN` / `pending_host_token` / OAuth tokens in `DeployStatus`, HTTP JSON error responses, or DOM strings.
- **Out of scope:** Hosting the mobile PWA (`site/remote/`) inside the Cloudflare Worker (PWA stays static GitHub Pages); altering the `ws-pair://v1?...` URI format.

## Phases

### Phase 1: CF Verification Hardening, Disconnect/Teardown Lifecycle, and QR Unconfigured Guard

Implement the end-to-end backend, HTTP routes, and Remote Chat Serve UI updates:

1. **Store & Compatibility (`agents-plugin-tool/internal/wsremote/bridge_store.go`):**
   - Add `CREATE TABLE IF NOT EXISTS bridge_cf_deploy (...)` keeping `bridge_serve` at 6 columns and `PRAGMA user_version = 1`.
   - Add typed helpers to get/set/clear `CFDeployMetadata{WorkerName, PendingRelayURL, UpdatedAt}` (with atomic clearing on promote/teardown).
2. **CF Deploy Runner & Transport Diagnostics (`agents-plugin-tool/internal/wsremote/cf_deploy.go`, `transport.go`, `bridge.go`):**
   - Raise default `verifyPropagation` budget to `120s` (via `CFDeployOptions.VerifyBudget`), cap per-probe timeout to `min(15s, remaining)`, classify DNS/TLS/connect/timeout/decode failures cleanly without leaking secrets, and surface `worker_url`, `can_verify_only`, and `last_probe_detail` on `DeployStatus`.
   - Persist `{worker_name, pending_relay_url}` after `wrangler secret put HOST_TOKEN` succeeds; add `VerifyPending(ctx)` and `Teardown(ctx)` on `CFDeployRunner` plus `VerifyPendingCFDeploy`, `DisconnectRemote`, and `TeardownCFWorker` on `Bridge`.
   - Ensure `Teardown` revokes/clears `bridge_devices`, runs `npx --yes wrangler delete --force --name <worker>` (treating 404/not-found as idempotent success, surfacing `auth_required` on OAuth failure), resets `bridge_serve` to `local_only`, clears `bridge_cf_deploy`, and removes only `filepath.Join(WorkDir, worker)`.
3. **Dashboard HTTP Routes (`agents-plugin-tool/internal/wsdashboard/remote_chat_routes.go`):**
   - Expose `POST /api/remote/serve/cf-deploy/verify`, `POST /api/remote/serve/disconnect`, and `POST /api/remote/serve/cf-deploy/teardown` with clean `409` (`deploy_running`, `no_pending_deploy`) and `401`/`502` error codes.
   - Include `worker_name`, `has_staged_cf_worker`, and `can_verify_only` on `ServeStatusView` / CF deploy status responses.
4. **Frontend Serve UI & Error Mapping (`agents-plugin-tool/frontend/src/remote-chat/ui-serve.ts`, `adapters.ts`, `ui-strings.ts`):**
   - Preserve `code` and `serverMessage` on `RemoteRequestError` and map `relay_not_configured`, `deploy_running`, `no_pending_deploy`, `auth_required`, and `teardown_failed` to translated copy.
   - Disable `QR 발급 / 재발급` with an inline hint when relay is unconfigured (`local_only` / empty `relay_url` / `!has_host_token`).
   - Show deployed `worker_url`, render **"검증·연결만 다시 시도"** when `can_verify_only` is true alongside full redeploy, and add **"원격 연결 끊기 (Worker 유지)"** + confirmed **"Cloudflare Worker 삭제"** teardown controls.
   - Rebuild and verify both dashboard bundles and `site/remote/app.mjs`.

**Verification expectations:**
- Go `-race` tests in `internal/wsremote`:
  - `verifyPropagation` succeeds after >45s simulated elapsed time within 120s budget (injected fake clock/client).
  - Transport error classification covers DNS, TLS, connection refused, timeout, and decode failure without leaking tokens in `DeployStatus` or error messages.
  - `VerifyPendingCFDeploy` promotes `pending_host_token` + `pending_relay_url` across `OpenBridgeStore` reopen without invoking `wrangler deploy`, and rejects with `no_pending_deploy` when absent.
  - T0 regression test verifies a legacy positional `INSERT INTO bridge_serve VALUES(1,?,?,?,?,?)` still succeeds on a DB initialized with `bridge_cf_deploy` and `PRAGMA user_version = 1`.
  - `DisconnectRemote` transitions to `local_only` while preserving `bridge_devices`; `TeardownCFWorker` covers success, idempotent Worker-not-found (404), OAuth failure rollback, device removal, and safe removal of `filepath.Join(WorkDir, worker)` only.
- Go `-race` HTTP route tests in `internal/wsdashboard` for `/serve/cf-deploy/verify`, `/serve/disconnect`, `/serve/cf-deploy/teardown`, and `409` guards.
- Frontend tests & checks: `node build.mjs --install && node build.mjs --check && npm run verify && node build.mjs --target=site && node build.mjs --target=site --check` + `node --check site/remote/app.mjs` + `python3 scripts/generate-package-assets.py --check` + `GOOS=windows go vet -mod=readonly ./...`.
