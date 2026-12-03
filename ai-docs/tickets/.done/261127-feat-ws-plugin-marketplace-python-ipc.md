---
title: "플러그인 마켓플레이스(Git 설치) 및 Python stdio JSON-RPC 확장 호스트"
related:
  261127-feat-ws-pluggable-chat-mail-client: first major consumer built atop the marketplace installer, ws-ext/v1 host, and Go SQLite WAL+FTS5 cache
  261201-feat-ws-ext-chat-mcp-integration: agent and Companion MCP tools (ws/ext.chat.*) layered over the Go SQLite cache and ws-ext/v1 host
  261112-research-ws-daemon-extension-protocol-chat-adapter: Phase 2 external WebSocket/HTTP server transport reusing ws-ext/v1 and reserved daemon_events (host/event)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 5e448b14ca78bd32
sage-review-completeness-reviewed: 5e448b14ca78bd32
completed: 2026-12-01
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

- `agents-plugin-tool/desktop/electron/identity.cjs` currently hardcodes
  `pythonAvailable` returning `Promise.resolve(true)` on Windows instead
  of performing real interpreter discovery/liveness checks (unlike macOS).
- `agents-plugin-tool/internal/wsholder/manager_launch.go` checks only
  `lookPath("python3")`, lacking a `py -3` launcher fallback on Windows.

## Decisions

*(Prior policies settled as `(1741)`–`(1745)` & `(1767)=a`; protocol and runtime contract refined by `2026-12-01 chat-adapter` `(01)`–`(19)`)*

*Naming `(30)`: "Phase N" always means this ticket's `## Phases` entry;
"protocol stage 1" is the stdio `ws-ext/v1` surface this ticket delivers and
"protocol stage 2" is the external WebSocket/HTTP transport plus the reserved
hooks owned by `261112-research-ws-daemon-extension-protocol-chat-adapter`.*

- **Python runtime & dependency model — settled `(1741)=a`, refined `2026-12-01 chat-adapter (06)=a, (18)=ok`:**
  - **Chosen:** Support `runtime: "python"` as a first-class stdlib-first
    runtime plus optional pure-Python vendored wheels (`zipimport` or
    plugin-local directory; no native `.pyd` extensions by default), with the
    host injecting `PYTHONUTF8=1` and `PYTHONUNBUFFERED=1`. Also support
    language-neutral `runtime: "exec"` with an explicit `command` argv array
    guarded by `trustConsent` so Go, Node, or compiled adapters can use the
    exact same protocol. Fix Windows `desktop/electron/identity.cjs` real availability
    detection and add `py -3` fallback in `wsholder/manager_launch.go` as Phase
    1 prerequisites.
  - **Rejected:** Shipping a bundled embedded CPython distribution inside every
    binary/installer; permitting arbitrary `pip install` of native wheels on
    locked-down workstations; Python-stdio-only with no language-neutral path.
- **Single versioned protocol (`ws-ext/v1`) & framing — settled `2026-12-01 chat-adapter (06)=a, (08)=ok`:**
  - **Chosen:** Define one versioned JSON-RPC 2.0 specification (`ws-ext/v1`).
    Protocol stage 1 transport is daemon-spawned stdio using UTF-8 NDJSON (`\n`,
    tolerant of `\r\n`) on `stdin`/`stdout`, 4 MiB max frame, no base64 binary
    payloads in JSON-RPC, and adapter logs exclusively via `stderr` or
    `ext/log`. Protocol stage 2 external WebSocket/HTTP adapter servers (`261112-research-ws-daemon-extension-protocol-chat-adapter`)
    will reuse the exact same JSON-RPC 2.0 envelope.
  - **Rejected:** External WebSocket server as the protocol stage 1 primary transport;
    inline base64 binary attachments inside JSON-RPC frames.
- **Subprocess, residency & credential isolation — settled `(1742)=a`, refined `2026-12-01 chat-adapter (12)=a`:**
  - **Chosen:** Spawn **one isolated stdio JSON-RPC subprocess per active
    plugin**, with per-plugin `run_mode: "background" | "on-demand"`
    (`background` default for enabled messenger plugins to maintain outbound
    sync, unread badges, and alerts; `on-demand` lazy start with idle shutdown
    for occasional plugins; disabled plugins always run 0 processes). Isolates
    secrets, blocking network I/O, crashes, and update/uninstall lifecycles
    from the Go daemon.
  - **Process lifetime `(27)`:** an adapter must exit when its `stdin` reaches
    EOF (part of the `ws-ext/v1` contract), and the host binds every adapter
    process kill-on-close (a Windows job object with
    `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`; a dedicated process group killed on
    host exit on POSIX), so no adapter outlives its daemon, including across
    daemon replacement or a downgrade to a binary without a supervisor.
    Rejected: relying on `ext/shutdown` alone (a crashed or replaced daemon
    never sends it, and a Windows child outlives its parent by default).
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
    embedded browser login host; deferring loopback OAuth callback to protocol stage 2;
    giving plugin HTML/JS direct access to daemon secrets or unsandboxed DOM.
- **Outbound sync as first-class protocol stage 1 contract — settled `2026-12-01 chat-adapter (03)=ok, (18)=ok`:**
  - **Chosen:** Treat outbound sync (long-lived polling/streaming loop,
    cursor/watermark persistence via `sync/cursor_save` and `sync/cursor_load`,
    history backfill via `history/fetch`, `sync/start` / `sync/stop` /
    `sync/now`, and status/progress reporting via `ext/status` / `ext/progress`)
    as a first-class protocol stage 1 contract alongside inbound webhooks
    (implemented in ticket Phase 3).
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
- **Reserved protocol stage 2 hooks — settled `2026-12-01 chat-adapter (06)=a, (07)=a`:**
  - **Chosen:** Reserve method names `ext/action` (`interactive_actions`) and
    `host/event` (`daemon_events`) in the `ws-ext/v1` namespace without
    implementing them in protocol stage 1. `(30)`: the host never sends
    either, and answers an adapter's call of either (or of any unknown
    method) with JSON-RPC `-32601 Method not found`.
- **Marketplace installer protocol — settled `(1745)=a`:**
  - **Chosen:** Generalize the existing `companion_pack_fetch/zip/install` core
    (`wsnetguard` SSRF guard, zip-bomb limits, Windows path/long-path safety,
    atomic staging, `.ws-install.json`) into **`ws-extension-marketplace/v1`**
    with explicit `allowFlatAssetsOnly` vs. `allowCodeTree + trustConsent`
    policy flags, plus local `git` / PAT fallback for private and user-managed
    Git repositories.
  - **`trustConsent` meaning `(29)`:** a user grant, never a manifest
    declaration. The manifest carries no consent field; any code-tree
    install (`runtime: "python"` or `"exec"`) requires the install request
    to carry `trust_consent: true`, which only an explicit user action sets
    (the Phase 3 trust-consent dialog; before it exists, the Phase 1 install
    entry point refuses a code tree without the flag). The host records the
    grant in the extension's `.ws-install.json` receipt (`trust_consent`:
    granted time, manifest `sha256`, `runtime`, `entrypoint` or `command`),
    and an update whose `runtime`, `entrypoint`, or `command` differs from
    the recorded grant needs a fresh grant. Flat-asset installs
    (`allowFlatAssetsOnly`, companion packs) never ask. Rejected: a manifest
    `trustConsent: true` (the author would grant their own consent).
  - **Git / PAT fallback `(33)`:** a Git source first uses the existing
    smart-HTTP ref resolution and archive download through `wsnetguard`; a
    stored PAT for that source rides as HTTP Basic auth on those requests.
    When both archive URL patterns fail and `git` is on `PATH`, the host runs
    a local `git clone --depth 1 --branch <ref> --no-recurse-submodules`
    restricted to `https://` and `ssh://` URLs with
    `GIT_TERMINAL_PROMPT=0`, hooks disabled (`-c core.hooksPath=<empty dir>`),
    and the PAT passed through `http.extraHeader` from the environment,
    never in the URL or argv; the cloned tree (minus `.git`) then passes the
    same path, long-path, size, and file-count validation as an archive.
    `git` missing → a clear "install Git or use an archive URL" error. PATs
    live in the credential file's `extensions.source_tokens` keyed by source
    URL (rule 3 below), never in config or the receipt. Rejected: always
    shelling out to `git` (bypasses `wsnetguard` for public hosts);
    embedding the PAT in the clone URL (leaks through process listings and
    `.git/config`).
  - **Rejected:** Building a second unguarded installer pipeline separate from
    `wsnetguard` and the proven atomic pack installer.
- **Marketplace discovery & extension manifest — settled `(36)=ok`, `(37)=a`:**
  - **Chosen:** Generalize the shipped `ws-companion-marketplace/v1` catalog
    (`wsdashboard/companion_pack_zip.go` `companionMarketplace`,
    `companion_pack_sources.go`) as `ws-extension-marketplace/v1`:
    - Sources are a user-listed URL set in the new string-valued global key
      `dashboard.extension_sources` (whitespace-separated, at most 16, git or
      zip, parsed by the same source rules as `dashboard.companion_sources`).
    - Each source archive root holds `marketplace.json` with
      `schema: "ws-extension-marketplace/v1"`, `name`, optional `owner`, and
      `extensions: [...]` entries carrying the companion entry fields (`id`,
      `name`, `version`, `author`, `license?`, `description`, and exactly one
      of `path` or `url` + `sha256`).
    - Each extension directory holds `ws-extension.json` with required `id`
      (the companion pack id pattern), `name`, `version` (SemVer),
      `protocol: "ws-ext/v1"`, `runtime`, and `entrypoint` (python) or
      `command` (exec); optional `description`, `author`, `license`,
      `run_mode`, `config_schema`, `min_host_version`, and boolean
      `webhook_ingress` (default `false`; a manifest field so the host can
      check it for a stopped `on-demand` plugin without starting it, `(38)`).
    - `allowFlatAssetsOnly` / `allowCodeTree` are installer policy chosen by
      the install kind (companion pack vs. extension), never manifest or
      request fields. The extension receipt extends the companion receipt
      with `kind: "extension"` fields and the `(29)` consent record.
    - `(37)=a`: no embedded official extension catalog; the `Extensions`
      page starts with an "add source" prompt.
  - **Rejected:** A new catalog format unrelated to the companion one;
    `allowCodeTree` as a manifest or request flag (an author or caller could
    upgrade its own policy); an embedded official catalog now (no vetted
    extensions or review/signing process yet; it can be added later as an
    additive default).
- **Cache record model ownership — settled `(34)=ok`:**
  - **Chosen:** This ticket owns the generic `ext-cache.sqlite` store, the
    `cache/upsert` envelope, and a record-type registry (a consumer
    registers a type with its key fields, columns, FTS5-indexed fields, and
    `replace_snapshot` scope); the domain record types, their keys,
    tombstone and snapshot semantics, and FTS5 fields belong to
    `261127-feat-ws-pluggable-chat-mail-client` Phase 1 item 2, which
    already owns them (`2026-12-01 chat-adapter (09)=ok, (18)=ok`).
  - **Rejected:** Specifying chat/mail records here (duplicates and could
    diverge from the chat ticket's schema).
- **Generic wire shapes fixed now — settled `(35)=ok`:**
  - **Chosen:** The generic RPC shapes in `## Protocol Specification`
    (Generic RPC Shapes) are part of this ticket's contract, because the chat
    ticket and external adapter authors build on them.
  - **Rejected:** Leaving them to the implementer; per-domain chat payloads
    here (owned by the chat ticket per `(34)`); request/response for
    status/progress/log/ephemeral telemetry (notifications need no reply).
- **Webhook ingress authentication & reachability — settled `(38)=b`:**
  - **Chosen:** `/api/ext/<id>/webhook/<secret>/*` is loopback-only (a
    non-loopback request answers 404, like the `localViewer` gate on other
    write routes; a same-machine tunnel or reverse proxy still works). The
    `<secret>` is a host-minted 256-bit per-plugin value stored in the
    credential file's `extensions.plugins.<id>` member, rotatable from the
    UI, shown for copying, and compared in constant time. Only `POST` and
    `PUT`; body cap 1 MiB; headers and the exact body are forwarded through
    `ext/http_request` so the adapter verifies the provider's own signature
    (a valid-UTF-8 body as a JSON string, any other body staged as a Type 5
    blob and passed by `blob_id`, keeping the no-base64 rule). Refused when
    the plugin is disabled or its `ws-extension.json` does not declare
    `webhook_ingress: true` (`(36)` optional field). The OAuth
    callback stays loopback-only as already settled.
  - **Rejected:** Serving webhooks on every daemon interface including LAN
    (`(38)` option a; additive later if needed); requiring the daemon's own
    cookie/bearer (unusable by real webhook senders).
- **Backlog scheduling — settled `(1767)=a`:**
  - **Chosen:** Capture in `todo/` now for sequential implementation after the
    current `v0.53.2` release cycle.
- **Compatibility tier — T0 additive, patch-safe — settled `(22)`–`(28)` from the source-backed facts below:**
  - **Chosen:** Introduces a new extension host (`ws-ext/v1`), additive
    `wscred` members, a new sibling SQLite cache file, additive
    `/api/ext/<id>/*` routes, and an `Extensions` dashboard surface without
    altering existing MCP tools, `/mcp` hello, existing daemon routes, or the
    companion-pack on-disk format. The T0 grade holds only under these
    placement rules (each from the facts below):
    1. `(22)` Code extensions install under their own
       `<config-home>/extensions/<id>/` tree with their own
       `<config-home>/.extension-staging/` staging root, never under
       `companions/` or `.companion-staging/`. Companion packs keep writing
       the exact current `.ws-install.json` shape (`kind: git|zip|local`)
       under `companions/<id>/`; any new receipt field or `kind` value is
       written only to extension receipts. An older binary never reads the
       extension tree, so it cannot count, uninstall, replace, or sweep it.
    2. `(23)` The credential file stays at `schema_version` `1`; extension
       secrets are additive members only.
    3. `(24)` Extension `config_secrets` and `runtime_session` live under a
       new top-level `extensions` member of the credential document
       (`extensions.plugins.<plugin id>.{config_secrets, runtime_session}`,
       plus `extensions.source_tokens.<source URL>` for Git PATs `(33)`),
       not as new `providers` entries.
    4. `(25)` The cache is a new daemon-held sibling database file
       (`ext-cache.sqlite` in the daemon state directory, WAL + FTS5, one
       held connection), not new tables inside `metadata.sqlite` or
       `conv-index.sqlite`. `(28)`: it versions itself the way its nearest
       sibling `conv-index.sqlite` does — a `meta` table `schema_version`
       row, with a newer value refused by an `ErrNewerSchema`-style open
       error that leaves only the extension cache disabled — and a test
       covers that refusal. Rejected: `PRAGMA user_version` (also safe, but
       a second mechanism beside the cited FTS5 sibling).
    5. `(26)` Every other per-plugin persistent item has a fixed home, none
       of them in wsconfig `overrides` (an older ws decodes `overrides` as
       `map[string]string` and fails the whole resolution on an object
       value, `wsconfig/config.go:41-46`):
       - `instance_id`, the enabled flag, the `run_mode` override, and
         non-secret `config_schema` values → a new
         `<config-home>/extensions-state.json` (`schema_version` `1`,
         per-plugin objects keyed by plugin id, raw-preserving decode of
         unknown members, atomic replace, a newer schema refused for write),
         created in Phase 2 so `ext/initialize` has `instance_id` before the
         Phase 3 cache exists, and kept across reinstall/update of the
         extension tree (removed only on uninstall).
       - The `trustConsent` grant → the extension's own receipt `(29)`.
       - Marketplace source URLs → the new string-valued global key
         `dashboard.extension_sources` (whitespace-separated, like
         `dashboard.companion_sources`; an additive string override is T0
         per `release-compatibility.md` row 26).
       - Sync cursors → `ext-cache.sqlite` (Phase 3; losing them only forces
         a re-sync).
       - Type 5 blobs and their staging → `<daemon state dir>/ext-blobs/`
         (`<plugin id>/<blob_id>` and `.staging/`), never under the cache
         GC's `proj/`, rollback, or staged-executable areas
         (`wsdashboard/cache_gc.go:456-462`).
    On a downgrade the older daemon simply has no `Extensions` surface and
    runs no extension processes (rule `(27)` kills orphans); it reads,
    rewrites, and deletes none of the new state, and re-upgrade finds every
    byte intact.
  - **Rejected:** Placing code extensions or their staging under
    `companions/` / `.companion-staging/` (older-binary uninstall/replace/
    staging sweep deletes them with no retained copy — not T2, so it would
    need a T3 boundary or an owner exception, against Release Rule 1);
    bumping the credential `schema_version` (T3 write boundary blocking every
    older credential write, needs a minor bump and owner approval under
    Release Rule 2); new `providers` entries for extension secrets (shares
    the provider-id namespace, so a plugin id can collide with a current or
    future provider id); tables inside an existing store (a schema bump there
    makes an older binary refuse the whole store, e.g. disabling the
    conversation index or metadata).
  - **Source-backed downgrade/reopen facts.** Paths are relative to
    `agents-plugin-tool/internal/`.
    - `wscred` entries: an older binary preserves what it does not know.
      `decodeDocument` keeps unknown top-level members in `extra` and every
      `providers` entry raw (`wscred/store.go:262-290`), `encode` writes both
      back (`:292-304`), `Apply` changes only its own provider key
      (`:483-500`) and `mergeEntry` keeps unknown entry fields (`:546-569`).
      `apiKeys` counts an entry of another `kind` as absent (`:309-319`) and
      `Status` lists registered providers only (`:421-433`), so extension
      entries stay invisible to it. This holds only while `schema_version`
      stays `1`: an older writer refuses every change to a file whose version
      is newer (`:517-519`, a T3 write boundary that also blocks an older CLI's
      OpenRouter key change), and still reads it (`:37-41`). Either a new
      `providers` kind or a new top-level member is preserved; `(24)` picks
      the top-level member.
    - `.ws-install.json`: only `<config-home>/companions/<id>/` is ever read
      (`wsdashboard/companion_pack_store.go:151,208-226`,
      `companion_pack_install.go:27,171-178`). The reader reads known keys only
      and ignores unknown ones (`companion_pack_schema.go:163-181`); a `kind`
      other than `git|zip|local`, an invalid field, or a file over 16 KiB makes
      the sidecar nil while the pack still loads
      (`companion_pack_install.go:25,51-90`). A receipt in a directory other
      than `companions/` is never seen by an older binary. A code extension
      placed in `companions/<id>/` is different: with no `pack.json` the older
      scan records a catalog error and still counts it toward the 32-pack cap
      (`companion_pack_store.go:22,186-199,300-303`), and because
      `hasSidecar` only checks for a regular `.ws-install.json`
      (`companion_pack_install.go:392-396`), an older binary may uninstall it
      (`:745-784`) or replace it by a same-ID pack install (`:598-603`),
      deleting the staged tree with no retained copy (`:774-776`; not T2).
      A shared `<config-home>/.companion-staging` is also unsafe: an older
      `prepareStaging` removes every entry in it (`:339-347`) and
      `recoverStaging` moves a `.`-prefixed `companionPackID` backup into
      `companions/` (`:259-321`).
    - SQLite cache file: an older binary never opens a file name it does not
      know. Daemon-held WAL stores already coexist as sibling files in the
      daemon state directory: `metadata.sqlite` (`wsmeta/store.go:39`),
      `conv-index.sqlite` with WAL and FTS5 (`wsconvidx/store.go:31,116-122,211`),
      `companion-episodes.sqlite` (`wsdashboard/companion_episodes.go:22`). The
      cache GC passes touch only rollback, staged-executable and `proj/`
      areas (`wsdashboard/cache_gc.go:456-462`). A new sibling file is
      therefore invisible to an older binary. If instead the tables join an
      existing store and its `schema_version` rises, an older binary refuses
      the open (`wsconvidx/store.go:154-166`, `wsmeta/store.go:216-228`); the
      conversation index then stays disabled while the daemon runs
      (`wsdashboard/conv_host.go:207-220`). No old data exists for the new
      binary to misread on reopen (no T4 exposure).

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
  "run_mode": "background | on-demand",
  "webhook_ingress": false,
  "config_schema": {
    "fields": [
      { "key": "api_token", "type": "secret | multiline_secret | external_url | string | bool" }
    ]
  }
}
```

  - `runtime: "python"` uses discovered Python (`PYTHONUTF8=1`,
    `PYTHONUNBUFFERED=1` injected by host).
  - `runtime: "exec"` executes `command` argv array directly. Both runtimes
    install only with a user `trustConsent` grant recorded in the receipt
    (`(29)`); the manifest itself carries no consent field.
  - `run_mode` defaults to `"background"` for enabled messenger plugins,
    supports `"on-demand"` lazy start + idle shutdown, and disabled plugins run
    0 processes.
  - An adapter exits on `stdin` EOF `(27)`.

### Lifecycle Timing Defaults `(32)`

Named host constants (tests assert them; a later ticket may expose them as
settings):

| Parameter | Default |
|---|---|
| `ext/initialize` response timeout | 30 s |
| `ext/ping` interval / per-ping timeout / misses before restart | 30 s / 10 s / 3 |
| `ext/shutdown` drain window, then kill | 5 s |
| `on-demand` idle stop | 10 min without a host request or adapter message |
| Crash restart backoff | 1 s doubling to 60 s; 5 crashes within 10 min → stop, `ext/status` `error`, manual restart from the UI |
| `event/ephemeral` TTL | event `ttl_ms` when given, clamped to 1 s–5 min; default 30 s |
| Type 5 staging TTL (unprepared/uncommitted slot) | 15 min |
| Interactive re-auth challenge timeout | 10 min, then the challenge is cancelled host-side |

### JSON-RPC 2.0 Method Surface

| Direction | Method | Purpose |
|---|---|---|
| Host -> Ext | `ext/initialize` | Passes `instance_id`, `config`, `config_secrets`, `runtime_session`, `network`, `limits_hint`; returns `protocol`, `capabilities`, `limits`, `auth_state` |
| Host -> Ext | `ext/ping` | Liveness check |
| Host -> Ext | `ext/shutdown` | Graceful stop request with bounded drain window before process termination |
| Host -> Ext | `ext/test_connection` | Live connectivity/auth validation for `Extensions` UI status badge |
| Host -> Ext | `ext/http_request` | Delivers a loopback `/api/ext/<id>/webhook/<secret>/*` request that passed the `(38)` checks |
| Host -> Ext | `ext/oauth_callback` | Delivers loopback `/api/ext/<id>/oauth/callback` query/state payload |
| Host -> Ext | `auth/submit` | Submits multi-step interactive re-auth values `(challenge_id, values)` or cancellation |
| Host -> Ext | `sync/start` | Starts long-lived outbound polling/streaming loop |
| Host -> Ext | `sync/stop` | Stops outbound sync loop cleanly |
| Host -> Ext | `sync/now` | Triggers immediate sync (optionally scoped to `conversation_ext_id`) |
| Host -> Ext | `history/fetch` | Backfills history (`conversation_ext_id`, `cursor?`, `limit`, `direction: "older" \| "newer"`) |
| Host -> Ext | `blob/fetch` | On-demand attachment/thumbnail/avatar fetch (`ext_ref`, `purpose?: "thumbnail" \| "full" \| "avatar"`) into staged Type 5 blob |
| Host -> Ext | `ext/action` *(reserved)* | Protocol stage 2 `interactive_actions` callback (not implemented in protocol stage 1; never sent by the host) |
| Ext -> Host | `cache/upsert` | Writes records of registered types (`mode: "delta" \| "replace_snapshot"`, tombstones, whole-field replacement such as chat `reactions[]`); record types owned by consumers (`(34)`) |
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
| Ext -> Host | `host/event` *(reserved)* | Protocol stage 2 `daemon_events` outward subscription/delivery (not implemented in protocol stage 1; answered `-32601`) |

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
  },
  "limits_hint": {
    "max_frame_bytes": 4194304
  }
}

// Ext -> Host: ext/initialize result
// auth_state "reauth_required": the adapter follows with auth/reauth_required
{
  "protocol": "ws-ext/v1",
  "capabilities": ["chat", "channels", "dm", "threads", "sync_push", "sync_backfill"],
  "limits": {
    "max_text_bytes": 32768,
    "max_attachments_per_msg": 10,
    "max_attachment_bytes": 26214400,
    "supported_reactions": ["+1", "heart", "eyes"]
  },
  "auth_state": "authenticated | reauth_required"
}

// Host -> Ext: ext/ping {} -> {}
// Host -> Ext: ext/test_connection {} -> result
{ "ok": true, "state": "connected | rate_limited | reauth_required | error",
  "message": "string?" }

// Host -> Ext: ext/oauth_callback params (raw query string of the loopback
// callback, `state` included); result has the auth/submit result shape below
{ "query": "string" }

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

### Generic RPC Shapes `(35)`

`ext/status`, `ext/progress`, `ext/log`, and `event/ephemeral` are JSON-RPC
notifications (no `id`, no reply); every other method is a request. Domain
record types carried by `cache/upsert` are registered by consumers
(`(34)`); this ticket fixes only the envelope.

```json
// Ext -> Host: cache/upsert params
{
  "mode": "delta | replace_snapshot",
  "scope": { "type": "<record type>", "...": "key-prefix fields" },
  "records": [
    { "type": "<record type>", "key": { "...": "key fields" }, "data": { "...": "fields" } },
    { "type": "<record type>", "key": { "...": "key fields" }, "tombstone": true }
  ]
}
// `scope` only with replace_snapshot: rows of that type under the key prefix
// that the call does not list are tombstoned. An unregistered `type` or an
// invalid record rejects that record only.
// result
{ "applied": 0, "rejected": [ { "index": 0, "code": -32602, "message": "string" } ] }

// Ext -> Host: event/ephemeral (notification)
{ "kind": "typing | presence | read_cursor_live", "workspace_id": "string?",
  "conv_id": "string?", "ext_user_id": "string?", "data": {}, "ttl_ms": 0 }

// Ext -> Host: sync/cursor_save -> {} ; sync/cursor_load -> { "cursor": "string | null" }
{ "scope": "adapter-chosen key, at most 256 bytes", "cursor": "opaque string, at most 64 KiB" }

// Host -> Ext: sync/start {} -> {} ; sync/stop {} -> {} ;
// sync/now { "conversation_ext_id": "string?" } -> {}
// Host -> Ext: history/fetch params as in the method table; result
// (records themselves arrive through cache/upsert before the reply)
{ "next_cursor": "string | null", "fetched": 0 }

// Ext -> Host: blob/prepare
{ "ext_ref": "string", "mime": "string", "size_hint": 0, "filename": "string?",
  "purpose": "thumbnail | full | avatar | challenge?" }
// result: `path` is the absolute staging file the adapter writes once
{ "blob_token": "string", "path": "string", "max_size_bytes": 0, "expires_at_ms": 0 }
// Ext -> Host: blob/commit { "blob_token", "sha256", "size_bytes" } -> { "blob_id" }
// Ext -> Host: blob/abort { "blob_token" } -> {}
// Host -> Ext: blob/fetch { "ext_ref", "purpose?" } -> { "blob_id" }
// (the adapter runs prepare/commit inside the call; the host dedups
// in-flight calls on (plugin, ext_ref, purpose))

// Ext -> Host: ext/status (notification)
{ "state": "connected | syncing | rate_limited | reauth_required | error",
  "retry_after_ms": 0, "message": "string?" }
// Ext -> Host: ext/progress (notification)
{ "task": "sync | backfill", "scope": "string?", "done": 0, "total": 0 }
// Ext -> Host: ext/log (notification)
{ "level": "debug | info | warn | error", "message": "string", "fields": {} }

// Host -> Ext: ext/http_request params (webhook, `(38)`)
{ "method": "POST | PUT", "path": "string after /webhook/<secret>/",
  "query": "string", "headers": { "name": ["value"] },
  "body_text": "string?", "body_blob_id": "string?" }
// exactly one of body_text (valid UTF-8 body) or body_blob_id (any other
// body, staged as Type 5); result { "status": 200, "headers": {}, "body_text": "string?" }
```

FTS5 search is a Go-internal API (`Search(record type, query, filters,
limit, cursor)` over the fields a record type registers as indexed), not a
wire method.

## Constraints

- **Performance & Windows AV (`ai-docs/manuals/performance.md`):**
  - Follow Rule 4 (Go daemon holds the single SQLite connection; plugins never
    open `-wal`/`-shm` files directly), Rule 1 & 2 (memory/WAL delta updates,
    no per-message whole-file rewrites), Rule 6 (`background` for active
    messenger sync, `on-demand` idle shutdown, zero processes when disabled),
    in-memory TTL routing for `event/ephemeral` (no WAL churn), and Type 5
    opaque `blob_id` storage for large attachment blobs outside SQLite.
- **Release compatibility (`ai-docs/manuals/release-compatibility.md`):**
  - Graded T0 in `## Decisions` (Compatibility tier); implementation must
    keep its placement rules `(22)`–`(28)`, keep existing `companion_pack_*` behavior
    and receipt format intact, and record the release-time confirmation
    against the implemented code.
- **Shipped surface boundary (`ai-docs/manuals/shipped-surface-boundary.md`):**
  - All marketplace manifests, `ws-extension-marketplace/v1` docs, `ws-ext/v1`
    protocol docs, and `Extensions` UI strings must be downstream-generic with
    zero devenv-only or corporate-internal references.
- **Visual design & settings catalog (`ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/config-settings-ui.md`):**
  - Render declarative `Extensions` settings/modals and connection badges using
    Werkschaft's borderless Material tonal surface ladder, `--wb-*` tokens, and
    full `wsi18n` locale parity; the new `dashboard.extension_sources` key
    needs the settings catalog / drift-test updates.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)

## Prior Decisions

- 261128-feat-conv-history-mcp-api-and-session-permission-toggle (2026-11-28, Result 959ab51): "Stored the FTS5 index in a sibling held-handle SQLite DB (conv-index.sqlite) under the daemon state directory instead of metadata.sqlite ... can be cleanly rebuilt/migrated independently (T0)." — bearing: supports
- 261122-feat-ws-cron-scheduled-prompts (2026-11-22, Decisions): "A dedicated small SQLite database in the dashboard state directory, opened and held by the daemon ... (PRAGMA user_version, a newer version refused, WAL, one connection), over adding tables to the wsmeta store." — bearing: supports
- 261128-feat-ws-companion-soul-memory-and-pacing (2026-11-28, Result 724fe286): "CompanionEpisodesStore opening a single daemon-held SQLite connection at <state-dir>/companion-episodes.sqlite (WAL, locking_mode=EXCLUSIVE ...)" — bearing: supports
- 261126-feat-ws-companion-vrm-pack-store (2026-11-26, Decisions): "Compatibility Tier Verdict - T1 (Display-Degraded, Patch-Safe): Old daemon reading a VRM pack written by the new daemon: scanLocal / loadCompanionLocal / readCompanionLocalFile ..." — bearing: constrains
- 261122-feat-ws-companion-pack-sources (2026-11-22, Result ba9c4981c): "companion_pack_install.go stages each run under <config-home>/.companion-staging/run-*, which is outside companions/. It writes the pack and the .ws-install.json sidecar, then swaps the directory" — bearing: constrains
- 03d8efa1 (2026-11-23, commit): "Tests: stale backup never resurrects across update/uninstall/install; stale removal failure refuses install and uninstall; ambiguous backups refused untouched; partial recovery publishes restored pack" — bearing: constrains
- a3b05466 (2026-11-22, commit): "Pin the local pack root and its child directories during the scan so renames or symlinks cannot redirect downloads across pack boundaries." — bearing: constrains
- 261122-feat-ws-companion-pack-store (2026-11-22, commit b59f0c51): "Single self-contained pack.json per pack retained in v1 ... to minimize Windows AV file touches per performance.md." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/desktop/electron/identity.cjs, internal/wsholder/manager_launch.go, internal/wsdashboard/companion_pack_{fetch,zip,install,sources,store}.go, internal/wsnetguard/guard.go, internal/wscred/, new extension host, SQLite cache, ingress routes and Extensions UI |
| scope.surface | cross-module | new ws-ext/v1 and ws-extension-marketplace/v1 contracts, /api/ext/<id>/* routes, wscred entries and dashboard UI cross wsdashboard, wscred, wsholder, wsnetguard, desktop and frontend assets |
| scope.new_public_symbol | yes | ws-ext/v1 method surface, ws-extension-marketplace/v1 policy flags, /api/ext/<id>/webhook/* and /api/ext/<id>/oauth/callback routes |
| scope.new_type_contract | yes | extension manifest runtime block, JSON-RPC payload shapes and error taxonomy, generalized .ws-install.json receipt |
| scope.test_surface | new-files | existing companion_pack_install_test.go, companion_pack_fetch_test.go, wscred/store_test.go to extend; new host, SQLite cache, blob staging and ingress tests needed |
| complexity.reuse_points | confirmed | companion_pack_{fetch,zip,install,sources,store}.go, wsnetguard/guard.go and wscred/store.go read in the tree; wsconvidx/store.go is the existing WAL+FTS5 held-connection precedent |
| complexity.side_effect_risk | high | spawns third-party subprocesses, downloads and extracts code trees, writes secrets and holds a new SQLite file |
| risk.correctness | high | subprocess lifecycle, NDJSON framing, multi-step auth state machine and upsert tombstone semantics across four phases |
| risk.fit | moderate | generalizing the companion installer must keep companion pack behavior intact; per-plugin processes sit against performance.md Rule 6 |
| risk.test | high | Windows process, long-path and AV behavior and multi-process lifecycle are hard to cover without a Windows host |
| risk.security_or_contract | high | executes third-party code, handles OAuth callbacks and secrets, and fixes new public protocol contracts whose T0 grade depends on placement rules |

## Phases

### Phase 1: Windows Python Detection & Generalized `ws-extension-marketplace/v1` Installer

1. **Windows Python prerequisites:**
   - Replace the hardcoded `true` stub in `agents-plugin-tool/desktop/electron/identity.cjs`
     with real bounded interpreter detection (supporting `WS_MCP_HOLDER_PYTHON`,
     `python3`, `python`, and `py -3`).
   - Add `py -3` launcher fallback in `agents-plugin-tool/internal/wsholder/manager_launch.go`
     when `python3` is absent on Windows `PATH`.
2. **Generalized marketplace installer (`ws-extension-marketplace/v1`):**
   - Extract and generalize the shared fetch/zip/SSRF/atomic-staging core from
     `wsdashboard/companion_pack_{fetch,zip,install,sources,store}.go` +
     `wsnetguard` so both companion packs (`allowFlatAssetsOnly`) and code
     extensions (`allowCodeTree + trustConsent`) share one hardened pipeline
     writing `.ws-install.json` receipts. Code extensions install under
     `<config-home>/extensions/<id>/` staged through
     `<config-home>/.extension-staging/`; companion packs keep
     `companions/<id>/`, `.companion-staging/`, and the current receipt
     shape unchanged (Compatibility tier rule 1).
   - Read `dashboard.extension_sources` and each source's
     `ws-extension-marketplace/v1` `marketplace.json`, and validate each
     extension's `ws-extension.json` (required `id`, `name`, `version`,
     `protocol`, `runtime`, `entrypoint`/`command`; optional fields as in
     `## Decisions`, `(36)`), choosing `allowFlatAssetsOnly` vs.
     `allowCodeTree` from the install kind only. Add the new key to both
     plugin config manifests and the settings catalog.
   - Support manifest runtime declarations (`runtime: "python" | "exec"`,
     explicit `command` argv array for `exec`, `run_mode`, and `config_schema`
     validation) alongside the archive-first, local-`git`-second PAT fallback
     for private and user-managed Git repositories (`(33)`).
   - Enforce `trustConsent` as a user grant: the install entry point refuses
     a code tree whose request lacks `trust_consent: true`, records the grant
     in the receipt, and demands a fresh grant when an update changes
     `runtime`, `entrypoint`, or `command` (`(29)`).
3. **Verification:**
   - Unit tests for Windows Python discovery / `py -3` fallback, SSRF/zip-bomb/
     long-path enforcement, `allowFlatAssetsOnly` parity with companion
     packs, and manifest runtime validation.
   - Marketplace: `dashboard.extension_sources` parsing matches the
     companion source rules (duplicates, the 16-source cap, invalid entries
     reported and skipped); a `ws-extension-marketplace/v1` `marketplace.json`
     with `path` and `url` + `sha256` entries lists and installs, a `sha256`
     mismatch is refused before the archive opens, a `ws-extension.json`
     missing a required field is refused before any write, and a manifest
     cannot select `allowCodeTree` for a companion install or
     `allowFlatAssetsOnly` for an extension.
   - Trust consent: a code tree without `trust_consent: true` is refused
     before any write; a granted install records the grant in its receipt;
     an update changing `command` is refused without a fresh grant; a
     manifest-supplied consent field has no effect.
   - Git/PAT: archive path used when it answers; local `git` fallback used
     only after both archive patterns fail, with `http://`/`file://`/other
     schemes refused, the PAT absent from argv and the cloned URL, and hooks
     disabled; missing `git` returns the documented error; the cloned tree
     goes through the same path/size/file-count validation as an archive.
   - Companion-pack receipts written after the generalization are
     byte-compatible with the current reader (existing
     `companion_pack_install_test.go` coverage stays green), and no code
     extension or its staging ever lands under `companions/` or
     `.companion-staging/`.

### Result (2559e5fd) - 2026-12-01

- **Landed commits (`5313c439..2559e5fd` on `impl/develop/sleet-hula-mold`):**
  - `2f30e80d` (`feat(python): detect Windows Python 3 and add wsholder py -3 fallback`): Replaced the hardcoded Windows `true` stub in `agents-plugin-tool/desktop/src/python.rs` with bounded 2 s Python 3 probing (`WS_MCP_HOLDER_PYTHON`, `python3`, `python`, `py -3`, `CREATE_NO_WINDOW`) and unit tests; added Windows `py -3` fallback in `agents-plugin-tool/internal/wsholder/manager_launch.go` (preserving `pythonArgs` across breakaway retries) with injectable `goos` unit tests.
  - `297d04b7` (`feat(extensions): add dashboard.extension_sources config key and wscred source tokens`): Added global-only `dashboard.extension_sources` across `agents-plugin/dashboard-config-manifest.json`, `agents-plugin-wsflow/dashboard-config-manifest.json`, `dashboard-settings-catalog.json`, all 11 `wsi18n` locale tables, `settings-description-digests.json`, and `dashboard_settings_config_test.go`; added T0 additive `extensions.source_tokens.<sourceURL>` PAT storage in `agents-plugin-tool/internal/wscred/extensions.go` keeping `schema_version: 1` and preserving `providers`, `extensions.plugins`, and unknown members.
  - `2559e5fd` (`feat(extensions): add ws-extension-marketplace/v1 installer and git PAT fallback`): Generalized `companionFetcher` (per-origin Basic auth + cross-origin `Authorization` stripping in `companionCheckRedirect`) and the hardened archive/long-path/atomic-staging core into `ws-extension-marketplace/v1` (`extension_marketplace_policy.go`, `extension_pack_sources.go`, `extension_pack_schema.go`, `extension_pack_fetch.go`, `extension_pack_install.go`). Enforced caller-owned install policy (`allowFlatAssetsOnly` vs. `allowCodeTree + requireTrustConsent`), `<config-home>/extensions/<id>/` + `.extension-staging/` T0 placement (leaving `companions/` and `.companion-staging/` untouched and companion `.ws-install.json` receipts byte-compatible), `ws-extension.json` runtime/manifest validation, user-granted `trust_consent` receipts with re-consent on `runtime`/`entrypoint`/`command` change, and archive-first / local-`git`-second PAT fallback (`GIT_TERMINAL_PROMPT=0`, empty `core.hooksPath`, `https://`/`ssh://` scheme guard, PAT via `GIT_CONFIG_COUNT`/`http.<origin>/.extraHeader` env only, full tree validation parity).
- **Verification:**
  - `cargo +nightly test --bin werkschaft-desktop python::tests -- --nocapture` (local under `sys_lock`, using nightly since local stable rustc 1.94.1 < crate MSRV 1.95): 7/7 passed.
  - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`: exit 0.
  - `node --test agents-plugin-tool/internal/wsdashboard/frontend-settings.test.js`: 37/37 passed.
  - Remote `w5090`: `go test -v ./internal/wsdashboard -run "TestExtension|TestParseExtension|TestFetchExternalExtension|TestCompanionManifestCannotOptInto"` (13/13 tests + all subtests passed), `go test ./internal/wsdashboard -run "TestCompanionPack"` (pass), `go test ./internal/wsholder ./internal/wscred ./internal/wsi18n ./internal/wspackage` (all pass), and `go test ./internal/mcp -run "TestDashboardSettings|TestSettingsDescriptions|TestConfigManifest|TestWsflow"` (pass). Unrelated pre-existing `internal/mcp` failure on `develop` base (`TestSpawnIdiomSitesListIsComplete`) was observed during a full `internal/mcp` run and is untouched by Phase 1.
- **Review (`code-review-lite`, artifact `fdd80724-01-findings.md`):**
  - 0 Critical, 0 Important, 3 Minor: (1) cross-source replacement with identical `runtime`/`entrypoint`/`command` reuses prior trust consent (satisfies `(29)`; hardening on source change is optional follow-up); (2) external callers passing `CloneDir` with nil `Inflate` allocate per-entry 64 MiB budgets; (3) direct unit test coverage for the 40-hex commit SHA `cloneGitSource` branch and a redundant `wsnetguard.RefusedError` check in `fetchSource`.

### Phase 2: Lazy Per-Plugin `ws-ext/v1` stdio JSON-RPC Host & 2-Tier `wscred` Auth

*Depends on Phase 1 installer & Python discovery.*

1. **Extension host supervisor & `ws-ext/v1` transport:**
   - Implement per-plugin stdio JSON-RPC 2.0 supervisor supporting both
     `runtime: "python"` (with `PYTHONUTF8=1`, `PYTHONUNBUFFERED=1`) and
     `runtime: "exec"` (`trustConsent` required), UTF-8 NDJSON (`\n`, `\r\n`-tolerant)
     framing with a 4 MiB max frame guard, and `stderr` / `ext/log` routing.
   - Bind every adapter process kill-on-close (Windows job object; POSIX
     process group killed on host exit) and close its `stdin` on stop so a
     conforming adapter exits on EOF (`(27)`).
   - Implement `run_mode: "background" | "on-demand"` (`background` default for
     enabled messenger plugins; `on-demand` lazy start + idle stop; zero
     processes when disabled) plus clean restart/stop on crash, upgrade, or
     uninstall, using the Lifecycle Timing Defaults (`(32)`).
   - Create `<config-home>/extensions-state.json` (Compatibility tier rule 5)
     holding each plugin's `instance_id` (minted once), enabled flag,
     `run_mode` override, and non-secret `config_schema` values.
   - Implement `ext/initialize` (passing persisted `instance_id`, normalized
     `network` config, proxy/CA env vars with strict TLS verification on by
     default, and returning `capabilities` + `limits`), `ext/ping` liveness,
     `ext/shutdown` with bounded drain window, `ext/status`, `ext/progress`, and
     the standardized error taxonomy (`AUTH_EXPIRED`, `RATE_LIMITED` +
     `retry_after_ms`, `PERMISSION_DENIED`, `MESSAGE_TOO_LONG`,
     `ATTACHMENT_TOO_LARGE`, `CONVERSATION_NOT_FOUND`, `NETWORK_TRANSIENT`).
   - Reserve `ext/action` and `host/event` method identifiers without
     implementing their protocol stage 2 handlers; the host answers an
     adapter's call of either, or of any unknown method, with `-32601`
     (`(30)`).
2. **2-tier `wscred` & multi-step re-auth boundary (`internal/wscred`):**
   - Separate user-edited `config_secrets` (immutable by adapters) from
     adapter-updatable `runtime_session` (`auth/session_save`,
     `auth/session_clear`), hydrating both on `ext/initialize` without exposing
     secrets to dashboard JS or plain config files. Store both under
     `extensions.plugins.<plugin id>` in the credential document, keeping
     `schema_version` `1` (Compatibility tier rules 2-3).
   - Implement multi-step `auth/reauth_required` -> `auth/submit(challenge_id, values)`
     loop (`authenticated | challenge | failed`, optional `fields_schema`
     supporting `multiline_secret` and `external_url`, `qr_text`,
     `challenge_asset_blob_id`, cancel, and timeout) and `ext/test_connection`.
     `(31)`: in this phase `challenge_asset_blob_id` is carried as an opaque
     string through the state machine; resolving and rendering it needs the
     Phase 3 blob store and is verified there.
3. **Verification:**
   - Subprocess lifecycle (`background` vs. `on-demand` vs. disabled zero-spawn),
     `python` + `exec` launch/env injection, 4 MiB NDJSON framing, crash
     recovery with the `(32)` backoff and give-up, `ext/shutdown` drain,
     `ext/ping` miss restart, on-demand idle stop, 2-tier `wscred`
     redaction/isolation, and multi-step `auth/submit` state machine tests
     (including the challenge timeout and opaque `challenge_asset_blob_id`
     pass-through).
   - Killing the host process (not a clean stop) leaves no adapter process
     alive on Windows and POSIX; closing `stdin` stops a conforming test
     adapter; a reserved or unknown adapter-called method gets `-32601`.
   - `extensions-state.json` keeps `instance_id` stable across daemon
     restart and extension update, drops the plugin's entry on uninstall,
     preserves unknown members on rewrite, and refuses to write a newer
     schema.
   - A credential document carrying the `extensions` member round-trips
     through the existing schema-1 `decodeDocument`/`encode`/`Apply` path
     with the member and existing providers intact, and the file stays at
     `schema_version` `1`.

### Result (9f38e0ac) - 2026-12-01

- **Landed commits (`4e102313..9f38e0ac` on `impl/track/ws-ext/sleet-hula-mold`):**
  - `56623f3d` (`feat(wscred): add 2-tier extension plugin config_secrets and runtime_session storage`): Added T0 additive `extensions.plugins.<plugin_id>.{config_secrets,runtime_session}` storage in `agents-plugin-tool/internal/wscred/extensions_plugins.go` keeping `schema_version: 1`, preserving `providers`, `extensions.source_tokens`, unknown top-level/plugin fields, and providing redacted `ExtensionPluginAuthStatus` summaries and `RemoveExtensionPlugin` uninstall cleanup.
  - `018b66fd` (`feat(wsext): add extensions-state store, ws-ext/v1 protocol, NDJSON transport, and kill-on-close launcher`): Added `agents-plugin-tool/internal/wsext/` with `<config-home>/extensions-state.json` (`StateStore`, schema 1, raw-preserving, atomic replace, write refusal on schema > 1), `ws-ext/v1` protocol structs, lifecycle timing constants `(32)`, 7-code standardized error taxonomy, 4 MiB UTF-8 NDJSON bidirectional JSON-RPC 2.0 `Transport` (rejecting reserved `ext/action` and `host/event` with `-32601`), Python (`PYTHONUTF8=1`, `PYTHONUNBUFFERED=1`) and `exec` launcher with `trustConsent` guard and proxy/CA env injection, and OS kill-on-close process bindings (`proc_windows.go` Win32 Job Object `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE` + `CREATE_NO_WINDOW`; `proc_linux.go` `Setpgid` + `Pdeathsig` on a `Wait`-pinned OS thread; `proc_unix_other.go` `Setpgid` + `-pgid` kill).
  - `ae6600f1` (`feat(wsext): add per-plugin ws-ext/v1 supervisor, re-auth state machine, and installer bridge`): Added per-plugin `Supervisor` (`background`, `on-demand` lazy start + idle stop unaffected by `ext/ping`, disabled zero-process enforcement, `ext/initialize` hydration, `ext/ping` 3-miss restart, `ext/shutdown` + `stdin` EOF + drain-window kill, crash backoff `1s..60s` and 5-crash/10m give-up + manual restart, `OnUpgrade`/`OnUninstall`, `stderr` & `ext/log` routing, `ext/status`/`ext/progress`/`ext/test_connection`), multi-step interactive re-auth state machine (`auth/reauth_required` -> `auth/submit` with opaque `challenge_asset_blob_id` pass-through, cancel, and 10m challenge timeout), strict 2-tier `wscred` isolation (`auth/session_save` rejects non-`runtime_session` fields; `SetConfig` strips declared secret keys), and `wsdashboard.ToExtensionPluginSpec` + `ExtensionStore.Uninstall` cleanup.
  - `9f38e0ac` (`fix(wsext,wscred,wsdashboard): address Phase 2 code-review-lite findings`): Fixed Windows `isPIDAlive` probe (`pid_alive_windows_test.go` via `OpenProcess` + `GetExitCodeProcess == STILL_ACTIVE`), coordinated `stop()`/`OnUpgrade()`/`OnUninstall()` against in-flight `startAndInitialize` (`stopEpoch`/`uninstalled`/`startCancel`), preserved lossless 64-bit integer JSON precision in `runtime_session` (`UseNumber` + raw `json.RawMessage`), added reload-before-write in `StateStore` and credential cleanup/error surfacing in `ExtensionStore.Uninstall`, drained explicit `os.Pipe` stdout/stderr pairs before `Wait`, defaulted `NetworkOptions.TLSVerify` to `true` even on partial network config, pinned immutable `r.pluginID`, and mapped store I/O errors in `auth/session_save` to `-32603`.
- **Phase 2 T0 `<config-home>` sweep caveat audit:**
  - Verified across every `wsconfig.GlobalPath` / `WS_CONFIG_HOME` / `ConfigHome` caller in `agents-plugin-tool/{internal,cmd,desktop}/` (`wsconfig/global.go:18-30`, `wsnote/store.go:71`, `wsdashboard/companion_pack_store.go:142`, `companion_pack_install.go:172`, `extension_pack_install.go:209`, `wsmailbox/store.go:121`, `wstrackerhost/registry.go:36`, `wsledger/store.go:201`) that older binaries access only their own named files/subdirectories and never enumerate, rewrite, or sweep `<config-home>` itself. `wsdashboard/cache_gc.go:440-490` (`runCacheGC`) sweeps strictly under `<cache-root>` (`rollback`, staged executables, `proj/`). Confirmed `<config-home>/extensions-state.json` is T0 additive.
- **Verification:**
  - Remote `w5090`: `go vet ./internal/wscred ./internal/wsext ./internal/wsdashboard` (exit 0, 0 warnings); `go test -v -race -count=1 -timeout 90s ./internal/wscred ./internal/wsext` (all tests pass, including real Python 3 adapter, 64-bit `runtime_session` round-trip, in-flight init uninstall cancellation, and both `conforming_stdin_eof` and `nonconforming_kill_on_close` host-kill orphan tests); `go test -v -count=1 -timeout 90s ./internal/wsdashboard -run "TestExtension|TestParseExtension|TestFetchExternalExtension|TestCompanionManifestCannotOptInto"` (all 14 tests + subtests pass); `GOOS=windows GOARCH=amd64 go test -c -o /dev/null ./internal/wsext && GOOS=windows GOARCH=amd64 go test -c -o /dev/null ./internal/wscred && GOOS=windows GOARCH=amd64 go build ./internal/wsdashboard` (`WINDOWS_CROSS_BUILD_ALL_OK`).
- **Review (`code-review-lite`, artifact `0ba0b6d1-01-findings.md`):**
  - 0 Critical; 5 Important (4 resolved in `9f38e0ac`; 1 residual OS-kernel boundary kept as documented follow-up: macOS lacks kernel `Pdeathsig`/Job Objects for non-conforming adapters ignoring `stdin` EOF and Linux `Pdeathsig` signals the direct adapter rather than grandchildren on abrupt host `SIGKILL`, while conforming `stdin`-EOF adapters exit on host death across all OSes and clean stops kill `-pgid`, avoiding per-plugin watchdog processes per `performance.md` Rule 6); 5 Minor (4 resolved in `9f38e0ac`; narrow post-`Start` Windows job-object assignment window noted).

### Phase 3: Go-Owned SQLite WAL+FTS5 Cache, Ephemeral Channel, Type 5 Blobs, Ingress & `Extensions` UI

*Depends on Phase 2 extension host.*

1. **Go-owned SQLite WAL+FTS5 cache & outbound sync primitives:**
   - Create Go-owned SQLite WAL+FTS5 tables in the new sibling
     `ext-cache.sqlite` file (daemon state directory, `meta`-table
     `schema_version` with a newer value refused; Compatibility tier rule 4)
     with a single held connection
     and a record-type registry (`(34)`: a consumer registers a type's key
     fields, columns, FTS5-indexed fields, and `replace_snapshot` scope)
     serving the `cache/upsert` envelope (`mode: "delta" | "replace_snapshot"`,
     tombstones, whole-field replacement, per-record rejection; Generic RPC
     Shapes) and the Go-internal FTS5 `Search` API, exercised with a
     test-only record type (chat/mail types come from
     `261127-feat-ws-pluggable-chat-mail-client`), plus `sync/start`, `sync/stop`, `sync/now`,
     `sync/cursor_save`, `sync/cursor_load`, and `history/fetch`.
2. **In-memory ephemeral channel & Type 5 blob staging:**
   - Route `event/ephemeral` (`typing`, `presence`, `read_cursor_live`) into a
     host-side TTL in-memory bus that never writes to SQLite WAL.
   - Implement Type 5 staging RPCs: `blob/prepare` (`max_size_bytes` guard),
     `blob/commit` (`sha256` verification + atomic rename to opaque `blob_id`,
     storing original `filename` only in SQLite), `blob/abort` + staging TTL
     cleanup, and on-demand `blob/fetch` with host in-flight dedup, under
     `<daemon state dir>/ext-blobs/` (Compatibility tier rule 5).
3. **Inbound webhook & loopback OAuth ingress:**
   - Expose loopback-only `/api/ext/<id>/webhook/<secret>/*` forwarding to
     `ext/http_request` under the `(38)` rules: non-loopback → 404,
     constant-time secret check, `POST`/`PUT` only, 1 MiB body cap, exact
     body as `body_text` or a staged `body_blob_id`, refused for a disabled
     plugin or one whose manifest lacks `webhook_ingress: true`; mint, store, show, and rotate
     the per-plugin secret in `extensions.plugins.<id>`.
   - Expose lightweight `/api/ext/<id>/oauth/callback` on the daemon's
     existing loopback listener forwarding query/state to `ext/oauth_callback`.
4. **Declarative `Extensions` settings UI:**
   - Render `config_schema` forms (including `multiline_secret` and
     `external_url`), `wscred` masked secret inputs, marketplace source
     management (`dashboard.extension_sources`; no embedded official catalog,
     `(37)=a`, so an empty list shows an "add source" prompt),
     install/trust-consent flows, `run_mode` toggle, `ext/test_connection` /
     `ext/status` badges (including `rate_limited` / `reauth_required`), and
     the multi-step interactive re-auth prompt (`qr_text`,
     `challenge_asset_blob_id`, cancel/timeout) with full `wsi18n` coverage.
5. **Verification:**
   - SQLite WAL+FTS5 single-connection concurrency/reconcile/tombstone tests,
     ephemeral TTL non-WAL tests, Type 5 blob staging/dedup/TTL cleanup tests,
     webhook & loopback OAuth callback routing tests, and dashboard UI/i18n
     tests.
   - Per-item acceptance (each sub-item is done only when its line holds):
     - Item 1: `ext-cache.sqlite` opens WAL with one held connection,
       refuses a newer `schema_version` leaving only the extension cache
       disabled, and `sync/cursor_save` → daemon restart →
       `sync/cursor_load` returns the saved cursor.
     - Item 1 (registry): a `replace_snapshot` with a `scope` tombstones
       only unlisted rows under that prefix, an unregistered type rejects
       only its record, and `Search` finds a test record by a registered
       indexed field.
     - Item 2: an `event/ephemeral` burst produces no `-wal` growth and
       expires at its clamped TTL; a committed blob is renamed to an opaque
       `blob_id` path under `ext-blobs/`, a wrong `sha256` or oversize write
       is refused, an abandoned slot is swept after the staging TTL, and two
       concurrent `blob/fetch` calls for one `ext_ref` reach the adapter
       once; a re-auth challenge carrying `challenge_asset_blob_id` renders
       the committed blob (`(31)`).
     - Item 3: webhook and OAuth callback requests reach `ext/http_request`
       / `ext/oauth_callback` of the right plugin only; a non-loopback
       request, a wrong or rotated-out secret, `GET`/`DELETE`, a body over
       1 MiB, a disabled plugin, and a plugin without `webhook_ingress` are
       each refused; a binary body arrives as `body_blob_id` and a UTF-8
       body byte-identical as `body_text`.
     - Item 4: install with trust consent, enable/disable (process count
       follows), `run_mode` toggle, config save (secrets masked and never
       returned to the page), status badges, and the re-auth prompt work in
       a browser test, with every new string present in every `wsi18n`
       locale.

### Result (34d55de5) - 2026-12-01

- **Landed commits (`a233b8caa..34d55de5` on `impl/track/ws-ext/sleet-hula-mold`):**
  - `d23d1dee` (`feat(wsext,wscred): add SQLite WAL+FTS5 ext-cache, ephemeral bus, Type 5 blobs, and webhook secrets`): Added T0 additive per-plugin 256-bit `webhook_secret` storage/rotation/constant-time verification in `agents-plugin-tool/internal/wscred/extensions_plugins.go` (keeping `schema_version: 1`); added Go-owned `ext-cache.sqlite` WAL+FTS5 `CacheStore` (`internal/wsext/cache.go`, single held `EXCLUSIVE` connection, `meta.schema_version=1` with newer-schema refusal, domain-neutral `RecordTypeSpec` registry, `cache/upsert` `delta`/`replace_snapshot` + tombstones + per-record `-32602` rejection, FTS5 `Search` with filters & keyset cursor, memory-first `sync/cursor_save`/`sync/cursor_load`, `ext_blobs` metadata table keeping original filenames strictly in SQLite); added strictly in-memory TTL `EphemeralBus` (`internal/wsext/ephemeral.go`, clamped `[1s, 5m]`, zero SQLite I/O); added Type 5 `BlobStore` (`internal/wsext/blobs.go`, `<state-dir>/ext-blobs/` `.staging/` + opaque `<plugin_id>/<blob_id>`, `blob/prepare`/`commit`/`abort`/`StageDirect` + TTL sweeper); wired `Supervisor` inbound/outbound Phase 3 RPCs including `blob/fetch` in-flight dedup and `OnUninstall` cleanup.
  - `ef23a00d` (`feat(wsdashboard): wire extension host, loopback webhook/OAuth ingress, and management API`): Wired daemon-owned `extCache`, `extBlobs`, `extEphemeral`, `extState`, and `extSupervisor` under `dashboard.lock` (shutdown strictly before unlock; newer `ext-cache.sqlite` schema disables only `extCache` while leaving the daemon healthy); added loopback-only `/api/ext/<id>/webhook/<secret>/*` and `/api/ext/<id>/oauth/callback` ingress routes enforcing `(38)` (non-loopback returns `404` in both loopback and LAN modes, constant-time secret verification, `POST`/`PUT` only, 1 MiB body cap, UTF-8 byte-identical `body_text` vs Type 5 staged `body_blob_id`, disabled/undeclared plugin refusal, `Cookie`/`Set-Cookie` stripping); added authenticated local-viewer `/api/extensions/*` management routes with strict `wscred` secret redaction, explicit `trust_consent` enforcement, webhook secret ensure/rotate, and sandboxed safe-MIME blob serving for `challenge_asset_blob_id`.
  - `7163797c` (`feat(wsdashboard,wsi18n): add declarative Extensions settings UI, 11-locale i18n, and browser test`): Added borderless Material tonal `Settings -> Extensions` UI (`dashboard-settings-extensions.{css,js}`, wired into `dashboard-settings-nav.js`, `dashboard-settings.js`, `pages.go`) covering `(37)=a` empty-source prompt (no embedded official catalog), PAT token set/clear, browse + explicit trust-consent dialog, enable/disable + `run_mode` toggle, declarative `config_schema` forms (`string`, `external_url`, `bool`, `secret`, `multiline_secret`) with never-prefilled masked secrets, status badges (`connected`/`syncing`/`rate_limited`+`retry_after_ms`/`reauth_required`/`error`), loopback OAuth/webhook URL management, and multi-step re-auth rendering committed `challenge_asset_blob_id` images `(31)`; added all 98 UI keys across all 11 `wsi18n` locale tables plus Node VM unit tests and real headless Chromium Playwright test (`TestExtensionSettingsBrowser`).
  - `34d55de5` (`fix(wsext,wsdashboard): address Phase 3 code-review-lite findings`): Added `CacheStore.DeleteBlobMeta` + `BlobStore.DeleteBlob` and deferred cleanup of transient binary webhook blobs after `ext/http_request` returns or fails; enabled `PRAGMA wal_autocheckpoint=1000` plus a 5m max-delay cap on idle WAL checkpoints; upgraded `TestSupervisorPhase3EndToEndSyncCacheEphemeralAndBlobFetchDedup` to send a 50-notification `event/ephemeral` burst through the real `Supervisor` + `CacheStore` and assert zero `-wal` growth; added sandbox CSP on webhook responses, safe stop-before-remove uninstall ordering, manifest secret-key validation on `POST /config`, and expanded ingress boundary tests (exact 1 MiB, cross-plugin secret isolation, all LAN non-loopback host/peer combinations).
- **Verification (remote `w5090`):**
  - `go vet ./internal/wscred ./internal/wsext ./internal/wsi18n ./internal/wsdashboard` (exit 0).
  - `go test -v -race -count=1 -timeout 120s ./internal/wscred ./internal/wsext` (all tests pass, including 50-event Supervisor-wired ephemeral burst zero-WAL-growth test, SQLite WAL+FTS5 concurrency/reconcile/tombstone/newer-schema tests, and Type 5 blob staging/dedup/TTL tests).
  - `go test -v -race -count=1 -timeout 120s ./internal/wsdashboard -run "TestDaemonExtCache|TestExtensionWebhook|TestExtensionManagement|TestParseExtension|TestFetchExternalExtension|TestCompanionManifestCannotOptInto|TestExtensionManifest|TestExtensionTree|TestExtensionInstall"` (all tests pass).
  - `go test -count=1 ./internal/wsi18n` (all 11 locale tables pass key/unused/placeholder/settings parity checks) and `go test -count=1 ./internal/mcp -run "TestDashboardSettings"` (pass after `scripts/generate-package-assets.py`).
  - `node --test internal/wsdashboard/frontend-settings-nav.test.js internal/wsdashboard/frontend-settings-extensions.test.js` (10/10 pass).
  - `PLAYWRIGHT_BROWSERS_PATH=$HOME/.cache/ms-playwright WS_PLAYWRIGHT_MODULE=/tmp/shellredesign-pw/node_modules/playwright go test -v -count=1 -timeout 180s ./internal/wsdashboard -run TestExtensionSettingsBrowser` (`EXTENSION_SETTINGS_BROWSER_OK`, pass in 4.18s).
  - `GOOS=windows GOARCH=amd64 go test -c -o /dev/null ./internal/wscred && GOOS=windows GOARCH=amd64 go test -c -o /dev/null ./internal/wsext && GOOS=windows GOARCH=amd64 go build ./internal/wsi18n ./internal/wsdashboard` (all clean).
- **Review (`code-review-lite`, artifact `51c3dc6e-01-findings.md`):**
  - 0 Critical; 3 Important (all 3 resolved in `34d55de5`); 8 Minor (4 resolved in `34d55de5`: webhook response sandbox CSP, uninstall stop-before-remove ordering, declared-secret key validation, and ingress boundary test matrix; remaining 4 minor notes—`BlobCommitParams.SizeBytes` optional pointer, last-4 secret mask parity with existing `wscred` style, consent error string match, and disabled-cache orphan blob retention—recorded as non-blocking).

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

### Result (bc34f1df) - 2026-12-01

- **Landed commits (`762a1744e..bc34f1df` on `impl/track/ws-ext/sleet-hula-mold`):**
  - `2ddf680b` (`test(mcp): update dashboard manifest key count for dashboard.extension_sources`): Fixed the Phase 1 dogfood assertion in `agents-plugin-tool/internal/mcp/dashboard_config_test.go` (`34` -> `35` dashboard keys) and added explicit `dashboard.extension_sources` validation coverage in `TestShippedDashboardManifestsLoadBesideEachPackageManifest`.
  - `9078b106` (`feat(wsdashboard): add sandboxed extension UI panel manifest and capability routes`): Added optional T0-additive `ui_panels` declarations to `ws-extension.json` (`extension_pack_schema.go`: max 8 panels, clean relative `.html`/`.htm` `entry` verified in archive tree, `slot: "settings"`, clamped `height`), in-memory bounded `extensionPanelStore` (`extension_panel_routes.go`: 128-bit hex capability + channel tokens, 15m TTL, 64-cap LRU eviction, zero disk I/O), `POST /api/extensions/{id}/panels/{panel_id}/{session,revoke}` (constructing strictly non-secret `extensionPanelContext` scrubbed of all `wscred` secrets, `runtime_session`, `webhook_secret`, auth masks, and receipts), and loopback-only `GET/HEAD /api/ext-panel/{cap}/{path...}` serving panel HTML and allowlisted static web assets through pinned directory handles (`openCompanionPackEntry`, refusing symlinks, dotfiles, `ws-extension.json`, and non-web extensions) with strict HTTP CSP (`sandbox allow-scripts; default-src 'none'; ...; connect-src 'none'; object-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'self'`), `X-Content-Type-Options: nosniff`, `X-Frame-Options: SAMEORIGIN`, and `Referrer-Policy: no-referrer`.
  - `e09ac5e3` (`feat(wsdashboard,wsi18n): add sandboxed extension UI panel host, postMessage bridge, and browser tests`): Rendered optional `ui_panels` inside borderless Material tonal cards in `dashboard-settings-extensions.{js,css}` (`sandbox="allow-scripts"`, `referrerpolicy="no-referrer"`, `contain: layout style`), implemented the host-mediated `ws-ext-ui/v1` `postMessage` bridge (`ev.origin === "null"`, `ev.source === iframe.contentWindow`, per-mount channel token; supporting `ready`/`init`, `get_context`, clamped `set_height`, in-place plain-text `notify`, and declared non-secret `save_config` while denying secret/undeclared keys and unknown capabilities), wired clean teardown across close/disable/uninstall/section switch (`dashboard-settings.js` also moved `extensionsPanel.refresh()` inside `!isConnected` so unrelated snapshot reloads never tear down open panels) and unconditional `pagehide`, added all 8 `js.settings.extensions.panels.*` keys across all 11 `wsi18n` locale tables, and added Node VM unit tests plus real headless Chromium Playwright security boundary test (`TestExtensionSandboxedPanelBrowser`).
  - `bc34f1df` (`fix(wsdashboard): address Phase 4 code-review-lite findings`): Resolved all review findings—kept CSP `script-src`/`style-src`/`img-src`/`font-src` prefix strictly bounded to host + hex capability token (never interpolating manifest `entryDir`), rejected CSP/URL delimiter characters (`;,?*#'"` and whitespace) in panel entry/asset paths with per-segment `url.PathEscape` on `frame_url`, verified active plugin status from in-memory `extSupervisor.Snapshot` on panel asset GETs (eliminating `O(N)` disk scans per `performance.md` Rules 1 & 4), enabled `keepalive: true` on revoke `fetch()` for reliable `pagehide` delivery, tightened `set_height` number validation, revoked caps on disable/uninstall regardless of control POST outcome, and expanded Go + JS unit tests.
- **Verification (remote `w5090`):**
  - `go vet ./internal/mcp ./internal/wsi18n ./internal/wsdashboard` (exit 0).
  - `go test -v -count=1 ./internal/mcp -run TestShippedDashboardManifestsLoadBesideEachPackageManifest` (pass for both `ws` and `wsflow`).
  - `go test -count=1 ./internal/wsi18n` (all 11 locale tables pass key/unused/placeholder/settings parity checks).
  - `go test -v -race -count=1 -timeout 120s ./internal/wsdashboard -run "TestExtensionManifest|TestExtensionPanel|TestExtensionWebhook|TestExtensionManagement|TestExtensionTree|TestExtensionInstall|TestParseExtension|TestFetchExternalExtension|TestCompanionManifestCannotOptInto|TestDaemonExtCache"` (pass in 4.61s, including manifest CSP-delimiter rejection, pinned symlink escape refusal, non-loopback/LAN 404, zero secret leakage in `/session`, and revoke on explicit close/disable/uninstall).
  - `node --test internal/wsdashboard/frontend-settings-nav.test.js internal/wsdashboard/frontend-settings-extensions.test.js` (11/11 pass, including `keepalive: true` revoke on `teardownPanels()` and `destroy()` and zero leaked `window` listeners/timers).
  - `PLAYWRIGHT_BROWSERS_PATH=$HOME/.cache/ms-playwright WS_PLAYWRIGHT_MODULE=/tmp/shellredesign-pw/node_modules/playwright go test -v -count=1 -timeout 180s ./internal/wsdashboard -run "TestExtensionSettingsBrowser|TestExtensionSandboxedPanelBrowser"` (`EXTENSION_SETTINGS_BROWSER_OK` 6.11s, `EXTENSION_SANDBOXED_PANEL_BROWSER_OK` 5.06s; confirmed in real Chromium: `window.origin === "null"`, `document.cookie` throws `SecurityError`, `window.parent.document` throws `SecurityError`, `fetch()` blocked by CSP `connect-src 'none'`, zero secret leakage across `init`/`get_context`/`save_config`, secret key write denied, and section switch tears down iframe and revokes capability to 404).
  - `GOOS=windows GOARCH=amd64 go test -c -o /dev/null ./internal/wsdashboard && GOOS=windows GOARCH=amd64 go build ./internal/wsdashboard ./internal/wsi18n ./internal/mcp` (all clean).
- **Review (`code-review-lite`, artifact `cc8572b8-01-findings.md`):**
  - 1 Critical (CSP directive injection via `grant.entryDir`), 2 Important (`O(N)` disk scan on panel asset GETs; missing `keepalive: true` on `pagehide` revoke), and 4 Minor—all resolved in `bc34f1df` and re-verified on `w5090`.


## Resolution (2026-12-01)

Completed Phases 1–4 of the generalized ws-extension-marketplace/v1 installer, per-plugin ws-ext/v1 stdio JSON-RPC host and 2-tier wscred boundary, Go-owned SQLite WAL+FTS5 cache / ephemeral bus / Type 5 blobs / loopback ingress / declarative Extensions settings UI, and optional non-secret sandboxed iframe UI panels (`sandbox="allow-scripts"`, CSP `connect-src 'none'`, host-mediated `ws-ext-ui/v1` `postMessage` bridge, and leak-free teardown). All unit, race, i18n, Windows cross-compile, and real headless Chromium Playwright security boundary tests passed on `w5090` and `code-review-lite` findings were resolved.
