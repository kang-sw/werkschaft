---
title: "POST /shutdown 호출자 버전·intent 가드 도입 (구버전 바이너리 다운그레이드 방지)"
---

# Add Caller-Version and Intent Guard on POST /shutdown

## Background

On 2026-12-11, a running `0.55.6-dev` daemon on `:29417` was unexpectedly replaced by an older `0.55.4-dev` daemon. Forensic inspection ruled out any `0.55.6` crash or `Ensure` downgrade regression (`ensure.go:323-350` and `daemon-connect.cjs:44-59` already retain a newer daemon). Instead, an external legacy `0.51.0-dev` binary left in a plugin runtime cache possessed the shared endpoint bearer token and sent `POST /shutdown` directly, taking `:29417` before the installed Desktop binary legitimately upgraded `0.51.0-dev -> 0.55.4-dev`.

Today, the daemon HTTP shutdown handler (`agents-plugin-tool/internal/wsdashboard/daemon_http.go:278-300`) validates only HTTP method (`POST`), host/access middleware (`daemon_http.go:165-169,226-243`, `access.go:221-280,312-316`), and `Authorization: Bearer <endpoint-token>`. It ignores the request body and headers and performs no caller-version or shutdown-intent validation, even though the daemon knows its own SemVer (`agents-plugin-tool/cmd/ws-mcp/main.go:18-19,105-110`, `daemon.go:840-858`, `endpoint.go:52-63`).

All current production callers of `POST /shutdown` already compute version/intent before calling, but never transmit it over HTTP:
- Go shared client (`agents-plugin-tool/internal/wsdashboard/client.go:51-68`) invoked from `Ensure` (`agents-plugin-tool/internal/wsdashboard/ensure.go:134-149,218-248,312-350`, distinguishing `StartIntentUpgrade` vs `StartIntentReplace`).
- Electron updater (`agents-plugin-tool/desktop/electron/daemon-endpoint.cjs:259-266`) invoked from `shell-updater.cjs:307-317` (`preDrainDaemon`).
- Electron Full Quit intentionally uses `/shutdown/all` (`daemon-endpoint.cjs:268-278`, `close.cjs:267-273`), and `ws-mcp-launcher.py:1467-1475` only performs socket-level shutdowns.

In downstream user environments where stale plugin caches or older binaries can coexist with an upgraded daemon, `POST /shutdown` needs server-side caller-version and intent validation so stale binaries cannot silently evict a newer running daemon.

## Decisions

- `(3016)` Post-`v0.55.6` follow-up scope: track a server-side caller-version / intent guard on `POST /shutdown` in `todo/` with an explicit `ai-docs/manuals/release-compatibility.md` T0–T3 compatibility tier evaluation before implementation.
- `(3017)` **Compatibility tier & two-phase rollout (`T0` in `0.55.x`, `T3` deferred to `track/0.56`):**
  - **Phase 1 (`0.55.x` patch — T0 transparent):** All Go (`client.go`, `ensure.go`) and Electron (`daemon-endpoint.cjs`, `shell-updater.cjs`) callers emit `X-WS-Caller-Version` and `X-WS-Shutdown-Intent` on `POST /shutdown`. `handleShutdown` (`daemon_http.go:278-300`) enforces caller-version validation whenever `X-WS-Caller-Version` is present, and logs a warning (without rejecting) for headerless legacy requests.
    - *Source-backed directional T0 verdict:* Newer client (`0.55.7+`) → older server (`0.55.6`, `daemon_http.go:278-300`) reads no body and ignores unknown HTTP headers (T0). Older client (`0.51.x`, `0.55.0`–`0.55.6`, `client.go:51-68`, `daemon-endpoint.cjs:259-266`) → newer server (`0.55.7+`) sends no headers and is warned-and-allowed during Phase 1 (T0).
  - **Phase 2 (`track/0.56` minor bump — T3 old-version boundary, tracked separately on `track/0.56`):** Reject headerless `POST /shutdown` requests outright once `0.55.x` clients have rolled out header emission.
  - Rejected: Single-phase `track/0.56`-only rollout (delays caller header emission) and immediate headerless rejection in a `0.55.x` patch (breaks existing `0.55.0`–`0.55.6` callers without a minor bump).
- `(3018)` **Explicit `--replace` / manual downgrade escape hatch:** Allow a lower-version caller to shut down a newer daemon only when an explicit manual/force-replace intent (`X-WS-Shutdown-Intent: force-replace` or `manual`) is sent by an explicit user `--replace` / reinstall flow; automated intents (`upgrade`, `pre-update-drain`) or omitted intent (when `X-WS-Caller-Version` is present) strictly enforce `caller_version >= running_version`.
  - Rejected: Unconditional `caller_version >= running_version` enforcement with no explicit `--replace` escape hatch.
- `(3019)` **Wire protocol:** Transmit caller metadata via HTTP headers (`X-WS-Caller-Version`, `X-WS-Shutdown-Intent`) and return `409 Conflict` with a structured JSON error body on version-policy rejection.
  - Rejected: JSON request body / `401 Unauthorized` — `0.55.6` servers (`daemon_http.go:278-300`) never parse a body and ignore extra headers (preserving strict T0 compatibility), and `409 Conflict` separates version-policy rejection from bearer authentication failure (`401`).
- `(3020)` **Surface boundary:** Limit scope strictly to `POST /shutdown` and its Go (`client.go:51-68`, `ensure.go:241-247,312-319`) and Electron (`daemon-endpoint.cjs:259-266`, `shell-updater.cjs:307-317`) callers; exclude `/shutdown/all` (`daemon-endpoint.cjs:268-278`, `close.cjs:267-273`, Desktop Full Quit) and launcher socket shutdowns (`ws-mcp-launcher.py:1467-1475`).

## Constraints

- **Implementation Conventions (must read before editing):**
  - `ai-docs/manuals/release-compatibility.md` (cross-version HTTP `/shutdown` surface: directional T0–T3 verdict citing exact reader/writer lines)
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
- **Out of scope (deferred):** Strict rejection of headerless `POST /shutdown` requests is a **T3** minor-bump boundary (`(3017)`) and is isolated to a separate `track/0.56` ticket/branch, not this `0.55.x` patch ticket.
- Keep existing auth invariants intact: browser cookies (`localhost_auth.go:93-110`) and LAN tokens (`access.go:312-316`, `access_test.go:399-415`) must remain insufficient for `/shutdown`.
- Keep `/shutdown/all` (Desktop Full Quit) and launcher socket shutdowns unaffected by automated upgrade/replace version gating.

## Prior Art

- Go SemVer comparison and `StartIntent` helpers: `agents-plugin-tool/internal/wsdashboard/version.go:8-38,113-153` (`CompareVersions`, `SameMinor`), `minor_floor.go:21-48`.
- Electron SemVer comparison: `agents-plugin-tool/desktop/electron/daemon-version.cjs:8-31,50-109`.
- Existing replacement tests: `daemon_test.go:107-148,398-475,511-520`, `minor_floor_test.go:260-273`, `daemon_replace_startup_test.go`, `ensure_electron_test.go`, `desktop/test/daemon-endpoint.test.cjs:186-204`, `desktop/test/daemon-cutover.test.cjs:28-44`.

## Phases

### Phase 1: Emit caller-version/intent headers and enforce T0 guard on POST /shutdown (`0.55.x`)

- Transmit `X-WS-Caller-Version` and `X-WS-Shutdown-Intent` from Go (`client.go`, `ensure.go`) and Electron (`daemon-endpoint.cjs`, `shell-updater.cjs`) callers on `POST /shutdown`:
  - Automated upgrade / pre-update drain paths send `upgrade` / `pre-update-drain`.
  - Explicit `--replace` / manual reinstall paths send `force-replace` or `manual`.
- Validate `X-WS-Caller-Version` and `X-WS-Shutdown-Intent` in `daemon_http.go` (`handleShutdown`) against the running daemon's version using `CompareVersions`:
  - When `X-WS-Caller-Version` is present and intent is not an explicit override (`force-replace` / `manual`), reject `caller_version < running_version` with `409 Conflict` JSON error (`running_version`, `caller_version`, `intent`, error code/message) and keep the daemon healthy and serving.
  - When `X-WS-Caller-Version` is absent (headerless legacy caller), log a structured warning (identifying the legacy headerless `/shutdown` call) and permit shutdown during this `0.55.x` T0 observation phase.
  - When intent is `force-replace` or `manual`, permit shutdown regardless of version ordering and log the explicit override.
- Add Go and Electron unit/integration tests covering:
  - Newer/equal caller version accepted (`202`).
  - Older caller version rejected under automated/omitted intent (`409 Conflict` JSON) while daemon remains healthy and serving.
  - Headerless legacy caller logged as warning and allowed (`202`) per `0.55.x` T0 phase.
  - Explicit `force-replace` / `manual` override accepted (`202`) even when `caller_version < running_version`.
  - Auth invariants preserved (`401` on invalid/missing bearer, LAN token rejected, `/shutdown/all` unaffected).
