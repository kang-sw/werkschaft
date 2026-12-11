---
title: "POST /shutdown 호출자 버전·intent 가드 도입 (구버전 바이너리 다운그레이드 방지)"
related:
  261211-feat-daemon-shutdown-headerless-rejection: follow-up (track/0.56 T3 headerless rejection, (3047))
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 9fadd8a600c49aaf
sage-review-completeness-reviewed: 9fadd8a600c49aaf
completed: 2026-12-11
---

# Add Caller-Version and Intent Guard on POST /shutdown

## Background

On 2026-12-11, a running `0.55.6-dev` daemon on `:29417` was unexpectedly replaced by an older `0.55.4-dev` daemon. Forensic inspection ruled out any `0.55.6` crash or `Ensure` downgrade regression (`agents-plugin-tool/internal/wsdashboard/ensure.go:323-350` and `agents-plugin-tool/desktop/electron/daemon-connect.cjs:44-59` already retain a newer daemon). Instead, an external legacy `0.51.0-dev` binary left in a plugin runtime cache possessed the shared endpoint bearer token and sent `POST /shutdown` directly, taking `:29417` before the installed Desktop binary legitimately upgraded `0.51.0-dev -> 0.55.4-dev`.

Today, the daemon HTTP shutdown handler (`agents-plugin-tool/internal/wsdashboard/daemon_http.go:278-300`) validates only HTTP method (`POST`), host/access middleware (`agents-plugin-tool/internal/wsdashboard/daemon_http.go:165-169,226-243`, `agents-plugin-tool/internal/wsdashboard/access.go:221-280,312-316`), and `Authorization: Bearer <endpoint-token>`. It ignores the request body and caller metadata headers (while reading Authorization at agents-plugin-tool/internal/wsdashboard/daemon_http.go:298-300) and performs no caller-version or shutdown-intent validation, even though the daemon knows its own SemVer (`agents-plugin-tool/cmd/ws-mcp/main.go:18-19; agents-plugin-tool/cmd/ws-mcp/dashboard.go:344`, `agents-plugin-tool/internal/wsdashboard/daemon.go:840-858`, `agents-plugin-tool/internal/wsdashboard/endpoint.go:52-63`).

Current production callers of `POST /shutdown` have version context in their enclosing flows, but the shared shutdown methods accept neither caller version nor intent and transmit neither over HTTP (agents-plugin-tool/internal/wsdashboard/client.go:53-68; agents-plugin-tool/desktop/electron/daemon-endpoint.cjs:260-265):
- Go shared client (`agents-plugin-tool/internal/wsdashboard/client.go:51-68`) invoked from `Ensure` (`agents-plugin-tool/internal/wsdashboard/ensure.go:134-149,218-248,312-350`, distinguishing `StartIntentUpgrade` vs `StartIntentReplace`).
- Electron updater (`agents-plugin-tool/desktop/electron/daemon-endpoint.cjs:259-266`) invoked from `agents-plugin-tool/desktop/electron/shell-updater.cjs:307-317` (`preDrainDaemon`).
- Electron Full Quit intentionally uses `/shutdown/all` (`agents-plugin-tool/desktop/electron/daemon-endpoint.cjs:268-278`, `agents-plugin-tool/desktop/electron/close.cjs:267-273`), and `agents-plugin-wsflow/bin/ws-mcp-launcher.py:1467-1475` only performs socket-level shutdowns.

The existing explicit CLI is `ws-mcp daemon-start --replace` (`agents-plugin-tool/cmd/ws-mcp/proxy.go:520,587`), but it only requests equal-version replacement: `keepRunning` retains a newer daemon before inspecting `opts.Replace` (`agents-plugin-tool/internal/wsdashboard/ensure.go:330-343`). `StartIntentReplace` also covers automatic equal-version build or LAN-mode replacement (`ensure.go:145-150,341-348`); it does not by itself prove explicit manual authorization. Electron pre-drain compares the offered update version, not necessarily the currently executing shell version (`agents-plugin-tool/desktop/electron/shell-updater.cjs:307-314,360`). No existing caller emits either proposed metadata header (`client.go:53-68`, `daemon-endpoint.cjs:260-265`).

In downstream user environments where stale plugin caches or older binaries can coexist with an upgraded daemon, `POST /shutdown` needs server-side caller-version and intent validation so stale binaries cannot silently evict a newer running daemon. Phase 1 only closes this gap for header-emitting callers: headerless legacy callers (such as the incident's `0.51.0-dev` binary) are still warned-and-allowed until the deferred T3 headerless rejection lands (`(3017)`).

## Decisions

- `(3016)` Post-`v0.55.6` follow-up scope: track a server-side caller-version / intent guard on `POST /shutdown` in `todo/` with an explicit `ai-docs/manuals/release-compatibility.md` T0–T3 compatibility tier evaluation before implementation.
- `(3017)` **Compatibility tier & two-phase rollout (`T0` in `0.55.x`, `T3` deferred to `track/0.56`):**
  - **Phase 1 (`0.55.x` patch — T0 transparent):** All Go (`client.go`, `ensure.go`) and Electron (`daemon-endpoint.cjs`, `shell-updater.cjs`) callers emit `X-WS-Caller-Version` and `X-WS-Shutdown-Intent` on `POST /shutdown`. `handleShutdown` (`agents-plugin-tool/internal/wsdashboard/daemon_http.go:278-300`) enforces caller-version validation whenever `X-WS-Caller-Version` is present, and logs a warning (without rejecting) for headerless legacy requests.
    - *Source-backed directional T0 verdict:* Newer client (`0.55.7+`) → older server (`0.55.6`, `agents-plugin-tool/internal/wsdashboard/daemon_http.go:278-300`) reads no body and ignores unknown HTTP headers (T0). Older client (`0.51.x`, `0.55.0`–`0.55.6`, `agents-plugin-tool/internal/wsdashboard/client.go:51-68`, `agents-plugin-tool/desktop/electron/daemon-endpoint.cjs:259-266`) → newer server (`0.55.7+`) sends no headers and is warned-and-allowed during Phase 1 (T0).
  - **Phase 2 (`track/0.56` minor bump — T3 old-version boundary, tracked separately on `track/0.56`):** Reject headerless `POST /shutdown` requests outright once `0.55.x` clients have rolled out header emission.
  - Rejected: Single-phase `track/0.56`-only rollout (delays caller header emission) and immediate headerless rejection in a `0.55.x` patch (breaks existing `0.55.0`–`0.55.6` callers without a minor bump).
- `(3018)` **Explicit `--replace` / manual downgrade escape hatch:** Allow a lower-version caller to shut down a newer daemon only when an explicit manual/force-replace intent (`X-WS-Shutdown-Intent: force-replace` or `manual`) is sent by an explicit user `--replace` / reinstall flow; automated intents (`upgrade`, `pre-update-drain`) or omitted intent (when `X-WS-Caller-Version` is present) strictly enforce `caller_version >= running_version`.
  - Rejected: Unconditional `caller_version >= running_version` enforcement with no explicit `--replace` escape hatch.
- `(3019)` **Wire protocol:** Transmit caller metadata via HTTP headers (`X-WS-Caller-Version`, `X-WS-Shutdown-Intent`) and return `409 Conflict` with a structured JSON error body on version-policy rejection.
  - Rejected: JSON request body / `401 Unauthorized` — `0.55.6` servers (`agents-plugin-tool/internal/wsdashboard/daemon_http.go:278-300`) never parse a body and ignore extra headers (preserving strict T0 compatibility), and `409 Conflict` separates version-policy rejection from bearer authentication failure (`401`).
- `(3020)` **Surface boundary:** Limit scope strictly to `POST /shutdown` and its Go (`agents-plugin-tool/internal/wsdashboard/client.go:51-68`, `agents-plugin-tool/internal/wsdashboard/ensure.go:241-247,312-319`) and Electron (`agents-plugin-tool/desktop/electron/daemon-endpoint.cjs:259-266`, `agents-plugin-tool/desktop/electron/shell-updater.cjs:307-317`) callers; exclude `/shutdown/all` (`agents-plugin-tool/desktop/electron/daemon-endpoint.cjs:268-278`, `agents-plugin-tool/desktop/electron/close.cjs:267-273`, Desktop Full Quit) and launcher socket shutdowns (`agents-plugin-wsflow/bin/ws-mcp-launcher.py:1467-1475`).
- `(3042)` **Go intent mapping (auto-confirmed, technical):** `Ensure` sends `upgrade` when `replaceIntent` returns `StartIntentUpgrade`; `force-replace` only when `StartIntentReplace` is driven by an explicit `opts.Replace` (`ws-mcp daemon-start --replace`); and a new automated intent `replace` for automatic equal-version build-time or LAN-mode replacement (`ensure.go:145-150,341-348`). `replace` is enforced strictly like `upgrade` / `pre-update-drain`. Both shutdown sites (direct `ensure.go:241` and prepared-successor `ensure.go:313`) use the same mapping.
  - Rejected: Mapping every `StartIntentReplace` to `force-replace` — it would hand automated build/LAN replacement the manual override.
- `(3043)` **Escape-hatch reachability in Phase 1 (auto-confirmed, technical):** The server honors `force-replace` / `manual` as specified in `(3018)`, but Phase 1 adds no downgrade-capable client route: `keepRunning` still retains a newer daemon before `opts.Replace` is consulted (`ensure.go:330-343`), so `--replace` emits `force-replace` only against equal-version daemons. A future downgrade-capable CLI/reinstall flow can use the override without a server change.
  - Rejected: Making `daemon-start --replace` downgrade-capable in this ticket — changes `keepRunning` semantics and widens scope beyond the `(3020)` surface boundary.
- `(3044)` **Electron caller version (auto-confirmed, technical):** `preDrainDaemon` sends the offered successor version (`offer.version`) as `X-WS-Caller-Version` with intent `pre-update-drain`; the shell already refuses to drain a newer daemon (`shell-updater.cjs:307-314`), and the drain happens on behalf of the successor that will own the daemon.
  - Rejected: Sending the executing shell's version — an older shell updating past a newer CLI-started daemon would receive `409` and silently lose its pre-drain.
- `(3045)` **Edge-value policy (auto-confirmed, technical):** An empty or whitespace-only `X-WS-Caller-Version` is treated as absent (headerless warn-and-allow). A malformed caller version follows `CompareVersions` semantics (`version.go:8-38`: unparseable is older than any parseable version; two unparseable versions are equal), so it is rejected with `409` when the running version parses. An unknown or empty `X-WS-Shutdown-Intent` is treated as non-override (strict enforcement) and logged, never rejected for the intent value alone (forward tolerance for intents added by newer callers).
  - Rejected: A separate malformed-version rejection code/path — diverges from `keepRunning` / `CompareVersions` ordering for no safety gain.
- `(3048)` **Caller metadata API (auto-confirmed, technical):** `RequestShutdown` gains a metadata argument (caller version and intent) and always sets both headers when caller version is non-empty; its only production callers are the two `Ensure` sites (`ensure.go:241,313`) inside the `internal/` package, so the signature change is not a public API break. Electron `DaemonEndpoint.shutdown()` likewise accepts `{ callerVersion, intent }`.
  - Rejected: A parallel `RequestShutdownWithMeta` keeping the headerless variant — leaves a metadata-free production path that Phase 2 would have to retire.
- `(3049)` **Go 409 classification (auto-confirmed, technical):** `RequestShutdown` returns a sentinel error (e.g. `ErrShutdownRefusedNewer`, matchable via `errors.Is`) carrying the decoded `409` body when the daemon rejects on version policy. Both `Ensure` sites treat it as "a newer daemon is running": the direct path (`ensure.go:241-244`) logs the refusal as a newer running daemon (not "older daemon refused") and returns `OutcomeRunning`; the prepared-successor path (`ensure.go:313-315`) reports a definite refusal (not "authenticated drain uncertain"), withholds successor admission (`admit(false)`), leaves the predecessor serving, and `Ensure` returns `OutcomeRunning` rather than `OutcomeUnavailable`. Electron needs no change: `preDrainDaemon` already catches and logs a refused drain.
  - Rejected: Keeping the generic `shutdown: status %d` error — the health-check/shutdown race would be logged as an uncertain drain or as an older daemon refusing.
- `(3047)` **Follow-up ownership (confirmed, policy):** The deferred `track/0.56` headerless rejection (`(3017)` Phase 2, T3) is owned by the `idea/` ticket `261211-feat-daemon-shutdown-headerless-rejection`, linked under `related:`.
  - Rejected: Leaving the follow-up unnamed until `0.56` planning — the T0 observation window would have no tracked exit.

## Constraints

- **Implementation Conventions (must read before editing):**
  - `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`; cross-version HTTP `/shutdown` surface: directional T0–T3 verdict citing exact reader/writer lines)
  - `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`, `agents-plugin-wsflow/`)
  - `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
  - `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
  - `ai-docs/manuals/wsflow-mirroring.md` (declared for `agents-plugin-wsflow/`; applies only if an `agents-plugin-wsflow/` file is touched, which `(3020)` does not expect)
- **Out of scope (deferred):** Strict rejection of headerless `POST /shutdown` requests is a **T3** minor-bump boundary (`(3017)`) and is isolated to `261211-feat-daemon-shutdown-headerless-rejection` on `track/0.56` (`(3047)`), not this `0.55.x` patch ticket.
- Keep existing auth invariants intact: browser cookies (`agents-plugin-tool/internal/wsdashboard/localhost_auth.go:93-110`) and LAN tokens (`agents-plugin-tool/internal/wsdashboard/daemon_http.go:298-300`, `agents-plugin-tool/internal/wsdashboard/access_test.go:399-415`) must remain insufficient for `/shutdown`.
- Keep `/shutdown/all` (Desktop Full Quit) and launcher socket shutdowns unaffected by automated upgrade/replace version gating.

## Prior Art

- Go SemVer comparison and `StartIntent` helpers: `agents-plugin-tool/internal/wsdashboard/version.go:8-38,113-153` (`CompareVersions`, `SameMinor`), `agents-plugin-tool/internal/wsdashboard/minor_floor.go:21-48`.
- Electron SemVer comparison: `agents-plugin-tool/desktop/electron/daemon-version.cjs:8-31,50-109`.
- Existing replacement tests: `agents-plugin-tool/internal/wsdashboard/daemon_test.go:107-148,398-475,511-520`, `agents-plugin-tool/internal/wsdashboard/minor_floor_test.go:260-273`, `daemon_replace_startup_test.go`, `ensure_electron_test.go`, `agents-plugin-tool/desktop/test/daemon-endpoint.test.cjs:186-204`, `agents-plugin-tool/desktop/test/daemon-cutover.test.cjs:28-44`.

## Prior Decisions

- 261122-feat-werkschaft-tray-notifications-full-quit (2026-11-22, Decisions): "(2142) auto-confirmed (technical): The full-stop route is a new path, POST /shutdown/all, bearer-authenticated with the endpoint token exactly like /shutdown" — bearing: constrains
- cf4a8b9231 (2026-11-21, commit): "Daemon boundaries: options/state, startup/listener, runtime/shutdown, and HTTP endpoints." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/{client.go,ensure.go,daemon_http.go}; agents-plugin-tool/desktop/electron/{daemon-endpoint.cjs,shell-updater.cjs} |
| scope.surface | cross-module | Go Ensure/RequestShutdown and Electron shutdown share POST /shutdown |
| scope.new_public_symbol | yes | `(3048)`: `RequestShutdown` metadata argument (internal package) and Electron `shutdown({ callerVersion, intent })`; new intent constants |
| scope.new_type_contract | yes | X-WS-Caller-Version and X-WS-Shutdown-Intent headers; structured 409 response |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/daemon_test.go; agents-plugin-tool/desktop/test/daemon-endpoint.test.cjs; agents-plugin-tool/desktop/test/daemon-cutover.test.cjs |
| complexity.reuse_points | confirmed | CompareVersions in agents-plugin-tool/internal/wsdashboard/version.go:22-38; existing endpointBearer in daemon_http.go:298-300 |
| complexity.side_effect_risk | high | Accepted shutdown closes the shared daemon; rejected requests must preserve service |
| risk.correctness | high | Version/intent mapping spans direct and prepared Ensure replacement and Electron update drain |
| risk.fit | moderate | `(3042)`/`(3043)` settle intent mapping: override is server-side only in Phase 1; automated StartIntentReplace maps to strict `replace` |
| risk.test | moderate | Existing isolated daemon and Electron request fixtures cover auth and replacement; metadata matrix must be added |
| risk.security_or_contract | high | Authenticated shutdown policy and override intent change a cross-version HTTP contract |

## Phases

### Phase 1: Emit caller-version/intent headers and enforce T0 guard on POST /shutdown (`0.55.x`)

- Transmit `X-WS-Caller-Version` and `X-WS-Shutdown-Intent` from Go (`client.go`, `ensure.go`) and Electron (`daemon-endpoint.cjs`, `shell-updater.cjs`) callers on `POST /shutdown`:
  - Go `Ensure` (both `RequestShutdown` sites) sends `X-WS-Caller-Version: <opts.Version>` and intent `upgrade` / `replace` / `force-replace` per `(3042)`; `RequestShutdown` takes the metadata per `(3048)`.
  - Electron `preDrainDaemon` sends `X-WS-Caller-Version: <offer.version>` with intent `pre-update-drain` per `(3044)`.
  - No Phase 1 client emits `manual`; it is accepted server-side only (`(3043)`).
- Validate `X-WS-Caller-Version` and `X-WS-Shutdown-Intent` in `daemon_http.go` (`handleShutdown`) against the running daemon's version using `CompareVersions`:
  - When `X-WS-Caller-Version` is present and intent is not an explicit override (`force-replace` / `manual`), reject `caller_version < running_version` with `409 Conflict` JSON error (`running_version`, `caller_version`, `intent`, error code/message) and keep the daemon healthy and serving.
  - When `X-WS-Caller-Version` is absent (headerless legacy caller), log a structured warning (identifying the legacy headerless `/shutdown` call) and permit shutdown during this `0.55.x` T0 observation phase.
  - When intent is `force-replace` or `manual`, permit shutdown regardless of version ordering and log the explicit override.
  - Empty caller-version, malformed caller-version, and unknown-intent handling follow `(3045)`.
- Classify a version-policy `409` on the Go client as the `(3049)` sentinel error and handle it at both `Ensure` shutdown sites as a newer running daemon. Read `opts.Replace` for the `(3042)` mapping before it is reset ahead of the successor spawn (search `opts.Replace = false` in `ensure.go`).
- Add Go and Electron unit/integration tests covering:
  - Newer/equal caller version accepted (`202`).
  - Older caller version rejected under automated/omitted intent (`409 Conflict` JSON) while daemon remains healthy and serving.
  - Headerless legacy caller logged as warning and allowed (`202`) per `0.55.x` T0 phase.
  - Explicit `force-replace` / `manual` override accepted (`202`) even when `caller_version < running_version`.
  - `(3045)` edge values: empty caller-version → warn-and-allow; malformed caller-version vs parseable running → `409`; unknown intent with older caller → `409`, with newer/equal caller → `202`.
  - Go `RequestShutdown` maps a `409` to the `(3049)` sentinel; both `Ensure` sites log it as a newer running daemon and leave it serving (both paths → `OutcomeRunning`; prepared-successor path also withholds successor admission).
  - Go `Ensure` sends the `(3042)` intent per path (upgrade, automatic equal-version replace, explicit `--replace`); Electron pre-drain sends `offer.version` + `pre-update-drain`.
  - Auth invariants preserved (`401` on invalid/missing bearer, LAN token rejected, `/shutdown/all` unaffected).

### Result (c364df551b) - 2026-12-11

Implemented Phase 1 in `c364df551b`; review-driven test repair is
`b610244610`.

- Go and Electron now send caller version and shutdown intent. Ensure preserves
  the strict upgrade/automatic replacement mapping and reads explicit replacement
  before its one-shot reset. Electron uses the offered successor version.
- The authenticated ordinary shutdown route rejects older automated callers
  with structured `409` JSON, warns and allows legacy blank/headerless callers,
  and logs explicit overrides. Malformed versions reuse `CompareVersions`;
  unknown intents remain strict and are logged.
- `ShutdownRefusal` retains the decoded response and unwraps to
  `ErrShutdownRefusedNewer`. Both Ensure paths return `OutcomeRunning` on
  definite refusal; the prepared path denies successor admission.
- Added policy, request serialization/classification, real-daemon health/race,
  intent mapping, authentication, Full Quit independence, and Electron refusal
  coverage. Updated every test cleanup caller for the required metadata argument.

Compatibility remains **T0, patch-safe** in both directions. New writers are
`agents-plugin-tool/internal/wsdashboard/client.go:59-63` and
`agents-plugin-tool/desktop/electron/daemon-endpoint.cjs:260-264`.
The old handler at `0dadc3da2b:agents-plugin-tool/internal/wsdashboard/daemon_http.go:282-296`
reads no metadata and ignores these extra headers. Old Go/Electron callers at
`0dadc3da2b:agents-plugin-tool/internal/wsdashboard/client.go:53-64` and
`0dadc3da2b:agents-plugin-tool/desktop/electron/daemon-endpoint.cjs:260-265`
emit no metadata; the new reader at
`agents-plugin-tool/internal/wsdashboard/shutdown_policy.go:63-68` permits
their requests with a warning. No persisted shape changes or recovery migration
are involved. The incident's headerless legacy caller remains allowed until
`261211-feat-daemon-shutdown-headerless-rejection` lands on `track/0.56`.

Verification (all commands exited 0; **0 warnings** throughout):

- From `agents-plugin-tool/`:
  `env -u WS_MCP_NAMESPACE go test -race -count=1 -timeout 5m ./internal/wsdashboard -run '^(TestShutdown|TestRequestShutdown|TestEnsure|TestFullStop|TestOrdinaryShutdown|TestLANTokenCannot)'`
  — passed, including both real-daemon Ensure refusal paths.
- `env -u WS_MCP_NAMESPACE go test -tags heavy,timing -run '^$' ./cmd/ws-mcp ./internal/wsagent`
  — both downstream test packages compiled; intentionally no tests selected.
- `go test -count=1 ./internal/wstestutil -run '^TestTestwaitRatchet$'`
  — passed.
- Focused Electron endpoint/cutover suites — 22 passed, 0 skipped, including
  the assertion-placement repair.
- From `agents-plugin-tool/desktop/`, `npm test` — 666 passed, 3 prerequisite
  skips (one Chromium test without `WS_PLAYWRIGHT_MODULE`, two Windows-native
  tests on macOS), 0 failures. An initial run failed because the worktree lacked
  the declared `resedit` dependency; `npm ci --ignore-scripts --offline --no-audit --no-fund`
  restored locked dependencies and the complete suite then passed.
- `git diff --check` — passed.

Independent lite correctness review: no Critical or Important findings; one
Minor found callback assertions could be swallowed by `preDrainDaemon`.
Fixed in `b610244610` by recording callback observations and asserting after
the caught operation, then reran both affected and full Desktop suites.
Independent performance review: clean; request-local comparison/decoding adds
no filesystem access, timers, polling, caches, or process launches.
Review artifacts: `1cbbcc80-01-findings.md` (correctness) and
`64005e48-01-findings.md` (performance), under the session review-paths store.
No unresolved findings or misleading documentation discovered.
