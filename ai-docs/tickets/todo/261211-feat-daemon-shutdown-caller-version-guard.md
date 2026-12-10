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

## Constraints

- **Implementation Conventions (must read before editing):**
  - `ai-docs/manuals/release-compatibility.md` (cross-version HTTP `/shutdown` surface: directional T0–T3 verdict citing exact reader/writer lines)
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
- **Cross-version surface evidence:**
  - Newer client → `0.55.6` server: `daemon_http.go:278-300` reads no body and ignores unknown headers, so additive headers are T0 in this direction.
  - Older client (`0.51.x`, `0.55.0`–`0.55.6`) → newer server: rejecting headerless `POST /shutdown` blocks older binaries from invoking that surface (`client.go:51-68`, `daemon-endpoint.cjs:259-266`), which is a **T3 old-version boundary** requiring a minor bump (`track/0.56`) and owner approval unless split into a two-phase T0→T3 rollout (see `(3017)`).
- Keep existing auth invariants intact: browser cookies (`localhost_auth.go:93-110`) and LAN tokens (`access.go:312-316`, `access_test.go:399-415`) must remain insufficient for `/shutdown`.
- Keep `/shutdown/all` (Desktop Full Quit) unaffected by automated upgrade/replace version gating.

## Open Decision Queue

Last ID: (3020)

- (3017) [open] [policy] Compatibility tier & rollout strategy for `POST /shutdown` caller-version guard
  - Context: Blocking the real incident vector (ancient `0.51.0-dev` sending headerless `POST /shutdown`) requires rejecting requests without a caller version, which also rejects headerless `0.55.0`–`0.55.6` callers (a T3 surface boundary under `release-compatibility.md`).
  - Options:
    - a) Two-phase rollout: Phase 1 in `0.55.x` patch (**T0**) adds `X-WS-Caller-Version` + `X-WS-Shutdown-Intent` to all Go/Electron callers, enforces version checks only when `X-WS-Caller-Version` is present, and logs a warning on headerless legacy requests; Phase 2 on `track/0.56` minor bump (**T3**) rejects headerless `POST /shutdown` requests outright.
    - b) Single-phase minor boundary: isolate both header emission and strict rejection (missing or older caller version) on `track/0.56` (**T3**).
    - c) Immediate headerless rejection in a `0.55.x` patch (explicit owner exception overriding standard T3 minor-bump isolation; blocks older `0.55.0`–`0.55.6` `--replace` / direct `/shutdown` callers).
  - Recommendation: a — preserves patch compatibility for `0.55.x` while preparing every `0.55.7+` caller ahead of the `0.56` T3 enforcement boundary.

- (3018) [open] [policy] Explicit `--replace` / manual downgrade escape hatch on `POST /shutdown`
  - Context: `ensure.go:145-149` already distinguishes `StartIntentUpgrade` from `StartIntentReplace`, and Desktop Full Quit uses `/shutdown/all` (`close.cjs:267-273`).
  - Options:
    - a) Allow explicit downgrade override only when an explicit manual/force-replace intent (e.g., `X-WS-Shutdown-Intent: force-replace` or `manual`) is sent by an explicit user `--replace` / reinstall flow, while automated `upgrade`, `pre-update-drain`, or omitted intent strictly enforces `caller_version >= running_version`.
    - b) Enforce `caller_version >= running_version` unconditionally on `/shutdown` (downgrades must use `/shutdown/all` or manual stop).
  - Recommendation: a — blocks accidental automated downgrades completely while preserving explicit developer/operator `--replace` workflows.

- (3019) [open] [technical] Use HTTP headers (`X-WS-Caller-Version`, `X-WS-Shutdown-Intent`) + `409 Conflict` JSON error over JSON body / `401 Unauthorized`
  - HTTP headers (`X-WS-Caller-Version`, `X-WS-Shutdown-Intent`) + `409 Conflict` JSON response over JSON body / `401` — `0.55.6` servers (`daemon_http.go:278-300`) never parse a body and ignore extra headers (strict T0 forward compatibility), and `409 Conflict` cleanly distinguishes version-policy rejection from bearer authentication failure (`401`).

- (3020) [open] [announced] Limit scope to `POST /shutdown` and its Go/Electron callers; exclude `/shutdown/all` and launcher socket shutdowns
  - Citation: `daemon_http.go:278-300`, `client.go:51-68`, `ensure.go:241-247,312-319`, `daemon-endpoint.cjs:259-278`, `shell-updater.cjs:307-317`, `close.cjs:267-273`, `ws-mcp-launcher.py:1467-1475`.

## Prior Art

- Go SemVer comparison and `StartIntent` helpers: `agents-plugin-tool/internal/wsdashboard/version.go:8-38,113-153` (`CompareVersions`, `SameMinor`), `minor_floor.go:21-48`.
- Electron SemVer comparison: `agents-plugin-tool/desktop/electron/daemon-version.cjs:8-31,50-109`.
- Existing replacement tests: `daemon_test.go:107-148,398-475,511-520`, `minor_floor_test.go:260-273`, `daemon_replace_startup_test.go`, `ensure_electron_test.go`, `desktop/test/daemon-endpoint.test.cjs:186-204`, `desktop/test/daemon-cutover.test.cjs:28-44`.

## Phases

### Phase 1: Enforce caller-version and intent contract on POST /shutdown

Scope is finalized after `(3017)`–`(3020)` settle:
- Transmit caller version and shutdown intent from Go (`client.go`, `ensure.go`) and Electron (`daemon-endpoint.cjs`, `shell-updater.cjs`) callers on `POST /shutdown`.
- Validate caller version and intent in `daemon_http.go` (`handleShutdown`) against the running daemon's version using `CompareVersions`, per the settled rollout tier (`(3017)`) and escape-hatch policy (`(3018)`).
- Return a structured error response and audit/log diagnostic when a shutdown request is rejected (or warned during a Phase-1 T0 observation window).
- Record the settled compatibility tier verdict in `## Decisions` with exact source-line citations before `ready/` promotion.
- Add Go and Electron unit/integration tests covering:
  - Newer/equal caller version accepted (`202`).
  - Older caller version rejected under automated intent (`409` or settled status) while daemon remains healthy and serving.
  - Headerless legacy caller behavior matching `(3017)`.
  - Explicit `--replace` / override behavior matching `(3018)`.
  - Auth invariants preserved (`401` on invalid/missing bearer, LAN token rejected, `/shutdown/all` unaffected).
