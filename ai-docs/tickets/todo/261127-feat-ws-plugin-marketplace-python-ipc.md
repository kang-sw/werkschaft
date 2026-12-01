---
title: "플러그인 마켓플레이스(Git 설치) 및 Python stdio JSON-RPC 확장 호스트"
related:
  261127-feat-ws-pluggable-chat-mail-client: first major consumer built atop the marketplace installer, ws-ext/v1 host, and Go SQLite WAL+FTS5 cache
  261201-feat-ws-ext-chat-mcp-integration: agent and Companion MCP tools (ws/ext.chat.*) layered over the Go SQLite cache and ws-ext/v1 host
  261112-research-ws-daemon-extension-protocol-chat-adapter: Phase 2 external WebSocket/HTTP server transport reusing ws-ext/v1 and reserved daemon_events (host/event)
---

# Plugin Marketplace (Git Install) and Python stdio JSON-RPC Extension Host

## Background

Werkschaft currently ships companion pack fetching, zip validation, SSRF-guarded
HTTP download, atomic staging, and `.ws-install.json` metadata tracking inside
`agents-plugin-tool/internal/wsdashboard/companion_pack_{fetch,zip,install,sources,store}.go`
backed by `internal/wsnetguard/guard.go`, and stores sensitive tokens owner-only
under `internal/wscred/`. However, there is no generalized extension marketplace
installer, no out-of-process extension host for third-party / user-installed
adapters, and no safe local cache/webhook ingress for external integrations.

In addition, two Windows Python prerequisites need remediation before relying on
Python-hosted extensions on Windows workstations:

- `agents-plugin-tool/desktop/src/python.rs` currently hardcodes
  `#[cfg(target_os = "windows")] pub fn available() -> bool { true }` instead
  of performing real interpreter discovery/liveness checks (unlike macOS).
- `agents-plugin-tool/internal/wsholder/manager_launch.go` checks only
  `lookPath("python3")`, lacking a `py -3` launcher fallback on Windows.

## Decisions

*(Prior policies settled as `(1741)`–`(1745)` & `(1767)=a`; protocol and runtime contract refined by `2026-12-01 chat-adapter` `(01)`–`(19)`)*

- **Python runtime & dependency model — settled `(1741)=a`, refined `2026-12-01 chat-adapter (06)=a, (18)=ok`:**
  - **Chosen:** Support `runtime: "python"` as a first-class stdlib-first
    runtime plus optional pure-Python vendored wheels (`zipimport` or
    plugin-local directory; no native `.pyd` extensions by default), with the
    host injecting `PYTHONUTF8=1` and `PYTHONUNBUFFERED=1`. Also support
    language-neutral `runtime: "exec"` with an explicit `command` argv array
    guarded by `trustConsent` so Go, Node, or compiled adapters can use the
    exact same protocol. Fix Windows `desktop/src/python.rs` real availability
    detection and add `py -3` fallback in `wsholder/manager_launch.go` as Phase
    1 prerequisites.
  - **Rejected:** Shipping a bundled embedded CPython distribution inside every
    binary/installer; permitting arbitrary `pip install` of native wheels on
    locked-down workstations; Python-stdio-only with no language-neutral path.
- **Single versioned protocol (`ws-ext/v1`) & framing — settled `2026-12-01 chat-adapter (06)=a, (08)=ok`:**
  - **Chosen:** Define one versioned JSON-RPC 2.0 specification (`ws-ext/v1`).
    Phase 1 transport is daemon-spawned stdio using UTF-8 NDJSON (`\n`,
    tolerant of `\r\n`) on `stdin`/`stdout`, 4 MiB max frame, no base64 binary
    payloads in JSON-RPC, and adapter logs exclusively via `stderr` or
    `ext/log`. Phase 2 external WebSocket/HTTP adapter servers (`261112-research-ws-daemon-extension-protocol-chat-adapter`)
    will reuse the exact same JSON-RPC 2.0 envelope.
  - **Rejected:** External WebSocket server as the Phase 1 primary transport;
    inline base64 binary attachments inside JSON-RPC frames.
- **Subprocess, residency & credential isolation — settled `(1742)=a`, refined `2026-12-01 chat-adapter (12)=a`:**
  - **Chosen:** Spawn **one isolated stdio JSON-RPC subprocess per active
    plugin**, with per-plugin `run_mode: "background" | "on-demand"`
    (`background` default for enabled messenger plugins to maintain outbound
    sync, unread badges, and alerts; `on-demand` lazy start with idle shutdown
    for occasional plugins; disabled plugins always run 0 processes). Isolates
    secrets, blocking network I/O, crashes, and update/uninstall lifecycles
    from the Go daemon.
  - **Rejected:** Running third-party extension code in-process; sharing a
    single multi-tenant process across plugins; `on-demand`-only residency;
    always-resident with no mode selector.
- **Settings UI & 2-tier `wscred` auth boundary — settled `(1743)=a`, refined `2026-12-01 chat-adapter (10)=a, (18)=ok, (19)=a`:**
  - **Chosen:** Host-rendered declarative configuration by default
    (`config_schema` supporting `multiline_secret` and `external_url` +
    `ext/test_connection` status badge) inside a dedicated `Extensions` settings
    section/modal, backed by a **2-tier `wscred` model**:
    1. Static `config_secrets` (user-edited via `config_schema` only; the
       adapter cannot overwrite them).
    2. Adapter-updatable `runtime_session` slot (`auth/session_save` and
       `auth/session_clear`, hydrated separately on `ext/initialize`).
    3. Multi-step interactive re-auth loop (`auth/reauth_required` ->
       `auth/submit(challenge_id, values)` returning `authenticated | challenge | failed`
       with optional `fields_schema`, `qr_text`, `challenge_asset_blob_id`,
       `message`, cancel, and timeout).
    4. Lightweight Go-hosted loopback OAuth callback route
       `/api/ext/<id>/oauth/callback` -> `ext/oauth_callback` on the daemon's
       existing loopback listener (avoiding random adapter localhost ports and
       Windows Firewall prompts).
    Add optional sandboxed iframe views (`allow-scripts`, `connect-src 'none'`,
    non-secret UI only) in Phase 4.
  - **Rejected:** Static-secrets-only without runtime session refresh; full
    embedded browser login host; deferring loopback OAuth callback to Phase 2;
    giving plugin HTML/JS direct access to daemon secrets or unsandboxed DOM.
- **Outbound sync as first-class Phase 1 contract — settled `2026-12-01 chat-adapter (03)=ok, (18)=ok`:**
  - **Chosen:** Treat outbound sync (long-lived polling/streaming loop,
    cursor/watermark persistence via `sync/cursor_save` and `sync/cursor_load`,
    history backfill via `history/fetch`, `sync/start` / `sync/stop` /
    `sync/now`, and status/progress reporting via `ext/status` / `ext/progress`)
    as a first-class Phase 1 contract alongside inbound webhooks.
  - **Rejected:** Webhook-only ingress that cannot serve polling or client
    sync adapters.
- **Local SQLite cache, ephemeral realtime channel & Type 5 blob staging — settled `(1744)=a`, refined `2026-12-01 chat-adapter (02)=ok, (08)=ok, (18)=ok`:**
  - **Chosen:** The **Go daemon solely owns** the local SQLite WAL+FTS5 cache
    (one held connection per `ai-docs/manuals/performance.md` Rule 4, avoiding
    Windows multi-process `-wal`/`-shm` scanning/contention) and HTTP ingress.
    Plugins push normalized state via `cache/upsert` supporting
    `mode: "delta" | "replace_snapshot"`, explicit conversation/member
    tombstones, and full-replacement semantics for message `reactions[]`
    summaries. High-frequency ephemeral events (`event/ephemeral`: `typing`,
    `presence`, `read_cursor_live`) stay strictly in memory with a host-side
    TTL and never hit SQLite WAL. Large attachments use out-of-band Type 5
    staging (`blob/prepare` -> adapter writes once -> `blob/commit` atomic
    rename keyed strictly by opaque `blob_id`; `blob/abort` + staging TTL
    cleanup; on-demand `blob/fetch` with host in-flight dedup; original
    `filename` stored only in SQLite metadata to avoid Windows `MAX_PATH` and
    illegal-character issues).
  - **Rejected:** Letting adapter subprocesses open the SQLite database
    directly; writing typing/presence churn to SQLite; keying disk filenames by
    untrusted attachment names.
- **Network, TLS, identity, lifecycle & error taxonomy — settled `2026-12-01 chat-adapter (18)=ok`:**
  - **Chosen:** Host passes a host-persisted UUID `instance_id`, normalized
    `network` config (proxy + optional per-plugin CA bundle path), and standard
    proxy/CA env vars (`HTTP_PROXY`, `HTTPS_PROXY`, `NO_PROXY`, `SSL_CERT_FILE`,
    `REQUESTS_CA_BUNDLE`, `NODE_EXTRA_CA_CERTS`) on launch/`ext/initialize` with
    strict TLS verification enabled by default. Lifecycle uses `ext/ping`
    liveness checks and `ext/shutdown` with a bounded drain window. Adapters
    return `limits` from `ext/initialize` and map failures to the standardized
    `ws-ext/v1` error taxonomy.
- **Reserved Phase 2 hooks — settled `2026-12-01 chat-adapter (06)=a, (07)=a`:**
  - **Chosen:** Reserve method names `ext/action` (`interactive_actions`) and
    `host/event` (`daemon_events`) in the `ws-ext/v1` namespace without
    implementing them in Phase 1.
- **Marketplace installer protocol — settled `(1745)=a`:**
  - **Chosen:** Generalize the existing `companion_pack_fetch/zip/install` core
    (`wsnetguard` SSRF guard, zip-bomb limits, Windows path/long-path safety,
    atomic staging, `.ws-install.json`) into **`ws-extension-marketplace/v1`**
    with explicit `allowFlatAssetsOnly` vs. `allowCodeTree + trustConsent`
    policy flags, plus local `git` / PAT fallback for private and user-managed
    Git repositories.
  - **Rejected:** Building a second unguarded installer pipeline separate from
    `wsnetguard` and the proven atomic pack installer.
- **Backlog scheduling — settled `(1767)=a`:**
  - **Chosen:** Capture in `todo/` now for sequential implementation after the
    current `v0.53.2` release cycle.
- **Compatibility tier — T0/T1 additive (preliminary; verify exact tier before `ready/` promotion):**
  - Introduces new extension host (`ws-ext/v1`), `wscred` entries, additive
    SQLite cache tables, and an `Extensions` dashboard surface without altering
    existing MCP tools, `/mcp` hello, or daemon routes. Exact downgrade/reopen
    behavior of new `wscred` / marketplace state will be verified against
    `ai-docs/manuals/release-compatibility.md` prior to `ready/` promotion.

## Protocol Specification (`ws-ext/v1`)

### Wire Framing & Manifest Runtime

- **Framing:** UTF-8 NDJSON (`\n`-delimited, tolerant of `\r\n`) JSON-RPC 2.0
  over `stdin`/`stdout`; max frame size `4 MiB` (`4194304` bytes). No base64
  binary payloads in JSON-RPC. Adapter logs go exclusively to `stderr` or
  `ext/log`.
- **Manifest runtime:**

```json
{
  "protocol": "ws-ext/v1",
  "runtime": "python | exec",
  "entrypoint": "adapter.py",
  "command": ["bin/adapter", "--stdio"],
  "trustConsent": true,
  "run_mode": "background | on-demand",
  "config_schema": {
    "fields": [
      { "key": "api_token", "type": "secret | multiline_secret | external_url | string | bool" }
    ]
  }
}
```

  - `runtime: "python"` uses discovered Python (`PYTHONUTF8=1`,
    `PYTHONUNBUFFERED=1` injected by host).
  - `runtime: "exec"` executes `command` argv array directly and requires
    explicit `trustConsent`.
  - `run_mode` defaults to `"background"` for enabled messenger plugins,
    supports `"on-demand"` lazy start + idle shutdown, and disabled plugins run
    0 processes.

### JSON-RPC 2.0 Method Surface

| Direction | Method | Purpose |
|---|---|---|
| Host -> Ext | `ext/initialize` | Passes `instance_id`, `config`, `config_secrets`, `runtime_session`, `network`, `limits_hint`; returns `protocol`, `capabilities`, `limits`, `auth_state` |
| Host -> Ext | `ext/ping` | Liveness check |
| Host -> Ext | `ext/shutdown` | Graceful stop request with bounded drain window before process termination |
| Host -> Ext | `ext/test_connection` | Live connectivity/auth validation for `Extensions` UI status badge |
| Host -> Ext | `ext/http_request` | Delivers validated `/api/ext/<id>/webhook/*` inbound request |
| Host -> Ext | `ext/oauth_callback` | Delivers loopback `/api/ext/<id>/oauth/callback` query/state payload |
| Host -> Ext | `auth/submit` | Submits multi-step interactive re-auth values `(challenge_id, values)` or cancellation |
| Host -> Ext | `sync/start` | Starts long-lived outbound polling/streaming loop |
| Host -> Ext | `sync/stop` | Stops outbound sync loop cleanly |
| Host -> Ext | `sync/now` | Triggers immediate sync (optionally scoped to `conversation_ext_id`) |
| Host -> Ext | `history/fetch` | Backfills history (`conversation_ext_id`, `cursor?`, `limit`, `direction: "older" \| "newer"`) |
| Host -> Ext | `blob/fetch` | On-demand attachment/thumbnail/avatar fetch (`ext_ref`, `purpose?: "thumbnail" \| "full" \| "avatar"`) into staged Type 5 blob |
| Host -> Ext | `ext/action` *(reserved)* | Phase 2 `interactive_actions` callback (not implemented in Phase 1) |
| Ext -> Host | `cache/upsert` | Writes normalized records (`mode: "delta" \| "replace_snapshot"`, tombstones, full-replacement `reactions[]`) |
| Ext -> Host | `event/ephemeral` | Emits in-memory TTL events (`typing`, `presence`, `read_cursor_live`); bypasses SQLite WAL |
| Ext -> Host | `ext/status` | Reports adapter state (`connected \| syncing \| rate_limited` + `retry_after_ms` `\| reauth_required \| error`) |
| Ext -> Host | `ext/progress` | Reports backfill/sync progress counters |
| Ext -> Host | `ext/log` | Structured log entry routed to host log sink |
| Ext -> Host | `sync/cursor_save` | Persists adapter-opaque sync cursor/watermark in Go store |
| Ext -> Host | `sync/cursor_load` | Loads persisted sync cursor/watermark from Go store |
| Ext -> Host | `auth/reauth_required` | Initiates or updates interactive re-auth challenge |
| Ext -> Host | `auth/session_save` | Persists adapter-managed `runtime_session` slot in `wscred` |
| Ext -> Host | `auth/session_clear` | Clears adapter-managed `runtime_session` slot in `wscred` |
| Ext -> Host | `blob/prepare` | Reserves Type 5 staging slot (`mime`, `size_hint`, `ext_ref`), enforcing `max_size_bytes` upfront |
| Ext -> Host | `blob/commit` | Verifies `sha256` and atomically promotes staged file (`blob_token`) to opaque `blob_id` |
| Ext -> Host | `blob/abort` | Discards staged blob (`blob_token`) early (host also runs staging TTL cleanup) |
| Ext -> Host | `host/event` *(reserved)* | Phase 2 `daemon_events` outward subscription/delivery (not implemented in Phase 1) |

### Core Payload Shapes & Standardized Error Taxonomy

```json
// Host -> Ext: ext/initialize params
{
  "protocol": "ws-ext/v1",
  "plugin_id": "example-chat",
  "instance_id": "550e8400-e29b-41d4-a716-446655440000",
  "config": {},
  "config_secrets": {},
  "runtime_session": {},
  "network": {
    "http_proxy": "",
    "https_proxy": "",
    "no_proxy": "",
    "ca_bundle_path": "",
    "tls_verify": true
  }
}

// Ext -> Host: ext/initialize result
{
  "protocol": "ws-ext/v1",
  "capabilities": ["chat", "channels", "dm", "threads", "sync_push", "sync_backfill"],
  "limits": {
    "max_text_bytes": 32768,
    "max_attachments_per_msg": 10,
    "max_attachment_bytes": 26214400,
    "supported_reactions": ["+1", "heart", "eyes"]
  }
}

// Host -> Ext: auth/submit params
{
  "challenge_id": "chg-01",
  "action": "submit | cancel",
  "values": { "otp": "123456" }
}

// Ext -> Host: auth/submit result (also shape of auth/reauth_required params)
{
  "status": "authenticated | challenge | failed",
  "challenge_id": "chg-02",
  "fields_schema": [
    { "key": "cookie", "type": "multiline_secret | external_url | string | secret" }
  ],
  "challenge_asset_blob_id": "blob_01abc...",
  "qr_text": "https://example.invalid/auth/qr",
  "message": "Human-readable prompt or error detail"
}
```

| Error Code | Required Metadata | Meaning |
|---|---|---|
| `AUTH_EXPIRED` | `reauth_required?` | Credentials or `runtime_session` rejected; trigger re-auth flow |
| `RATE_LIMITED` | `retry_after_ms` | Upstream rate limit hit; host/UI surfaces backoff |
| `PERMISSION_DENIED` | — | Caller or token lacks permission for target conversation/action |
| `MESSAGE_TOO_LONG` | `max_text_bytes?` | Text exceeds adapter `limits.max_text_bytes` |
| `ATTACHMENT_TOO_LARGE` | `max_attachment_bytes?` | Attachment exceeds adapter or staging `max_size_bytes` |
| `CONVERSATION_NOT_FOUND` | — | Target conversation/thread does not exist or was removed |
| `NETWORK_TRANSIENT` | `retry_after_ms?` | Temporary transport/DNS/TLS/upstream error eligible for retry |

## Constraints

- **Performance & Windows AV (`ai-docs/manuals/performance.md`):**
  - Follow Rule 4 (Go daemon holds the single SQLite connection; plugins never
    open `-wal`/`-shm` files directly), Rule 1 & 2 (memory/WAL delta updates,
    no per-message whole-file rewrites), Rule 6 (`background` for active
    messenger sync, `on-demand` idle shutdown, zero processes when disabled),
    in-memory TTL routing for `event/ephemeral` (no WAL churn), and Type 5
    opaque `blob_id` storage for large attachment blobs outside SQLite.
- **Release compatibility (`ai-docs/manuals/release-compatibility.md`):**
  - Grade additive `wscred`, `.ws-install.json`, and SQLite schema changes
    before `ready/` promotion; keep existing `companion_pack_*` behavior intact.
- **Shipped surface boundary (`ai-docs/manuals/shipped-surface-boundary.md`):**
  - All marketplace manifests, `ws-extension-marketplace/v1` docs, `ws-ext/v1`
    protocol docs, and `Extensions` UI strings must be downstream-generic with
    zero devenv-only or corporate-internal references.
- **Visual design & settings catalog (`ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/config-settings-ui.md`):**
  - Render declarative `Extensions` settings/modals and connection badges using
    Werkschaft's borderless Material tonal surface ladder, `--wb-*` tokens, and
    full `wsi18n` locale parity; update the settings catalog / drift tests if
    any `wsconfig` keys are introduced.

## Phases

### Phase 1: Windows Python Detection & Generalized `ws-extension-marketplace/v1` Installer

1. **Windows Python prerequisites:**
   - Replace the hardcoded `true` stub in `agents-plugin-tool/desktop/src/python.rs`
     with real bounded interpreter detection (supporting `WS_MCP_HOLDER_PYTHON`,
     `python3`, `python`, and `py -3`).
   - Add `py -3` launcher fallback in `agents-plugin-tool/internal/wsholder/manager_launch.go`
     when `python3` is absent on Windows `PATH`.
2. **Generalized marketplace installer (`ws-extension-marketplace/v1`):**
   - Extract and generalize the shared fetch/zip/SSRF/atomic-staging core from
     `wsdashboard/companion_pack_{fetch,zip,install,sources,store}.go` +
     `wsnetguard` so both companion packs (`allowFlatAssetsOnly`) and code
     extensions (`allowCodeTree + trustConsent`) share one hardened pipeline
     writing `.ws-install.json` receipts.
   - Support manifest runtime declarations (`runtime: "python" | "exec"`,
     explicit `command` argv array for `exec`, `run_mode`, and `config_schema`
     validation) alongside local `git` / PAT clone-or-archive fallback for
     private and user-managed Git repositories.
3. **Verification:**
   - Unit tests for Windows Python discovery / `py -3` fallback, SSRF/zip-bomb/
     long-path/trust-consent enforcement, `allowFlatAssetsOnly` parity with
     companion packs, manifest runtime validation, and Git/PAT fallback
     handling.

### Phase 2: Lazy Per-Plugin `ws-ext/v1` stdio JSON-RPC Host & 2-Tier `wscred` Auth

*Depends on Phase 1 installer & Python discovery.*

1. **Extension host supervisor & `ws-ext/v1` transport:**
   - Implement per-plugin stdio JSON-RPC 2.0 supervisor supporting both
     `runtime: "python"` (with `PYTHONUTF8=1`, `PYTHONUNBUFFERED=1`) and
     `runtime: "exec"` (`trustConsent` required), UTF-8 NDJSON (`\n`, `\r\n`-tolerant)
     framing with a 4 MiB max frame guard, and `stderr` / `ext/log` routing.
   - Implement `run_mode: "background" | "on-demand"` (`background` default for
     enabled messenger plugins; `on-demand` lazy start + idle stop; zero
     processes when disabled) plus clean restart/stop on crash, upgrade, or
     uninstall.
   - Implement `ext/initialize` (passing persisted `instance_id`, normalized
     `network` config, proxy/CA env vars with strict TLS verification on by
     default, and returning `capabilities` + `limits`), `ext/ping` liveness,
     `ext/shutdown` with bounded drain window, `ext/status`, `ext/progress`, and
     the standardized error taxonomy (`AUTH_EXPIRED`, `RATE_LIMITED` +
     `retry_after_ms`, `PERMISSION_DENIED`, `MESSAGE_TOO_LONG`,
     `ATTACHMENT_TOO_LARGE`, `CONVERSATION_NOT_FOUND`, `NETWORK_TRANSIENT`).
   - Reserve `ext/action` and `host/event` method identifiers without
     implementing Phase 2 handlers.
2. **2-tier `wscred` & multi-step re-auth boundary (`internal/wscred`):**
   - Separate user-edited `config_secrets` (immutable by adapters) from
     adapter-updatable `runtime_session` (`auth/session_save`,
     `auth/session_clear`), hydrating both on `ext/initialize` without exposing
     secrets to dashboard JS or plain config files.
   - Implement multi-step `auth/reauth_required` -> `auth/submit(challenge_id, values)`
     loop (`authenticated | challenge | failed`, optional `fields_schema`
     supporting `multiline_secret` and `external_url`, `qr_text`,
     `challenge_asset_blob_id`, cancel, and timeout) and `ext/test_connection`.
3. **Verification:**
   - Subprocess lifecycle (`background` vs. `on-demand` vs. disabled zero-spawn),
     `python` + `exec` launch/env injection, 4 MiB NDJSON framing, crash
     recovery, `ext/shutdown` drain, 2-tier `wscred` redaction/isolation, and
     multi-step `auth/submit` state machine tests.

### Phase 3: Go-Owned SQLite WAL+FTS5 Cache, Ephemeral Channel, Type 5 Blobs, Ingress & `Extensions` UI

*Depends on Phase 2 extension host.*

1. **Go-owned SQLite WAL+FTS5 cache & outbound sync primitives:**
   - Create Go-owned SQLite WAL+FTS5 tables with a single held connection
     serving `cache/upsert` (`mode: "delta" | "replace_snapshot"`, explicit
     conversation/member tombstones, full-replacement `reactions[]` summary)
     and FTS5 query primitives, plus `sync/start`, `sync/stop`, `sync/now`,
     `sync/cursor_save`, `sync/cursor_load`, and `history/fetch`.
2. **In-memory ephemeral channel & Type 5 blob staging:**
   - Route `event/ephemeral` (`typing`, `presence`, `read_cursor_live`) into a
     host-side TTL in-memory bus that never writes to SQLite WAL.
   - Implement Type 5 staging RPCs: `blob/prepare` (`max_size_bytes` guard),
     `blob/commit` (`sha256` verification + atomic rename to opaque `blob_id`,
     storing original `filename` only in SQLite), `blob/abort` + staging TTL
     cleanup, and on-demand `blob/fetch` with host in-flight dedup.
3. **Inbound webhook & loopback OAuth ingress:**
   - Expose `/api/ext/<id>/webhook/*` forwarding validated payloads via
     `ext/http_request`.
   - Expose lightweight `/api/ext/<id>/oauth/callback` on the daemon's
     existing loopback listener forwarding query/state to `ext/oauth_callback`.
4. **Declarative `Extensions` settings UI:**
   - Render `config_schema` forms (including `multiline_secret` and
     `external_url`), `wscred` masked secret inputs, marketplace
     install/trust-consent flows, `run_mode` toggle, `ext/test_connection` /
     `ext/status` badges (including `rate_limited` / `reauth_required`), and
     the multi-step interactive re-auth prompt (`qr_text`,
     `challenge_asset_blob_id`, cancel/timeout) with full `wsi18n` coverage.
5. **Verification:**
   - SQLite WAL+FTS5 single-connection concurrency/reconcile/tombstone tests,
     ephemeral TTL non-WAL tests, Type 5 blob staging/dedup/TTL cleanup tests,
     webhook & loopback OAuth callback routing tests, and dashboard UI/i18n
     tests.

### Phase 4: Optional Non-Secret Sandboxed Iframe Views

*Depends on Phase 3 `Extensions` UI & extension host.*

1. **Sandboxed custom UI slots:**
   - Allow extensions to declare optional non-secret UI panels rendered inside
     strictly sandboxed iframes (`sandbox="allow-scripts"`, CSP
     `connect-src 'none'`), communicating only via host-mediated postMessage
     capabilities with zero access to `wscred` secrets or parent DOM.
2. **Verification:**
   - Security boundary tests verifying CSP/sandbox restrictions and zero
     secret leakage into iframe frames.
