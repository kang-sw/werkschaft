---
title: 데몬 재시작 없는 런타임 라이브 소스 교체 및 0-의존 긴급 복구(EMS) API
related:
  261108-feat-ws-dashboard-disk-assets-dev-mode: prior art (done); the startup-only dev-assets mode this ticket makes switchable at runtime
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: fd55a8896be30bb0
sage-review-completeness-reviewed: fd55a8896be30bb0
completed: 2026-12-07
---

# Runtime live dashboard/whiteboard dev-source switching and zero-dependency EMS recovery API

## Background

The daemon can serve the dashboard and whiteboard page assets from a source
tree instead of its embedded copies, but only when started with
`WS_MCP_DASHBOARD_DEV_SOURCE` (`internal/wsdashboard/devassets.go:10-15`, read
once at `cmd/ws-mcp/dashboard.go:101`). Pointing the daemon at another
worktree, or back to the embedded assets, needs a daemon restart, which stops
hosted sessions' streams and costs dogfooding time.

Today's switch is two independent pointers: `wsdashboard.devAssets`
(`internal/wsdashboard/pages.go:619`) and `wswhiteboard.devAssets`
(`internal/wswhiteboard/render_assets.go:155`). `wsdashboard.SetDevAssets`
stores them one after the other (`pages.go:627-630`). Each asset consumer
loads its own pointer, often several times within one page build: the
dashboard build calls `wswhiteboard.PageAssets()` (`pages.go:686`), the
whiteboard build reads the overlay broker separately
(`internal/wswhiteboard/overlay_assets.go:21`), and 28 other production
`devAssets.Load()` sites follow the same pattern (31 production sites and six
test sites total: `rg -n 'devAssets\.Load\(\)' agents-plugin-tool/internal --type go`). A runtime swap would
therefore let one response mix two generations. It would also let a render
that started on one source store its output into the embedded-only memo after
the source changed (`internal/mcp/dashboard_topic_scoped.go:189,266,338`,
`internal/mcp/dashboard_page.go:204`).

A broken live template, or a missing generated module, currently answers
`assets unavailable` or a bare 500. The only way out is to fix the file or
restart the daemon, and there is no recovery surface that works when the
dashboard's own templates are broken.

This ticket adds:

- runtime swap and revert of the live source, published as one atomic
  generation-tagged snapshot;
- a zero-dependency EMS recovery page at `GET /dev/ems`, whose form POST
  reverts to the embedded assets;
- a zero-dependency error page for broken live assets;
- a status endpoint and an active-source indicator;
- build-mode and security gates for the swap.

## Decisions

Owner decisions (settled 2026-12-07):

- **(2832)=a EMS recovery contract.** `GET /dev/ems` serves a pure Go literal
  HTML page with zero external templates, CSS, or JS. It holds a prominent red
  `<form method="POST">` revert button. The revert POST is protected by
  `TrustedWrite` (`localViewer` + `sameOrigin`). It immediately reverts the
  live assets to the embedded `embed.FS` (a snapshot with no root), then
  redirects to a clean confirmation. No state-mutating `GET` exists: a
  browser prefetch, CSRF, or `daemon.curl` GET, which executes immediately
  (`internal/mcp/tools_generated.go:600`), must never change the served
  source.
  Rejected: a GET revert link (prefetch, CSRF, and agent auto-GET mutation).
- **(2833)=a Broken template or missing asset in live mode.** Do **not**
  auto-revert to `embed.FS`. Render a zero-dependency Go literal error page
  showing the exact error and a direct `/dev/ems` link, so the developer can
  fix the file and reload without re-enabling live mode.
  Rejected: an automatic fallback to the embedded copy, which hides the
  failure and drops the developer out of live mode on every typo.
- **(2834)=a Swap API gate.** The runtime swap POST is allowed by default in
  `-dev` builds. In release builds it is disabled unless an explicit global
  opt-in setting is on. In every build the swap is:
  - POST only, behind `TrustedWrite` (`localViewer` + `sameOrigin`);
  - refused for a LAN-token viewer or a screenshot-render cookie;
  - limited to a target inside a registered workspace or worktree root that
    holds `agents-plugin-tool/`, with a repo or worktree root normalized to
    its `agents-plugin-tool/`;
  - hardened against symlink escape and TOCTOU races (`EvalSymlinks` and
    confined-root checks).
- **(2836)=a Scope.** This ticket is strictly the core live dev-source swap
  API plus the `GET /dev/ems` recovery surface (with the error page, status
  endpoint, and indicator chip below).
  Rejected: a candidate-switcher UI and a mockup manual in this ticket.

Derived decisions:

- **(2857) [technical] One shared snapshot in `wsdevassets`.**
  - Snapshot over two pointers kept in step by ordering or a lock.
    `wsdevassets` is the one package both `wsdashboard` and `wswhiteboard`
    already import, so one `atomic.Pointer[Snapshot]{Root *Root, Gen uint64}`
    there is the only switch.
  - A request or render loads the snapshot once and threads it through every
    asset read of that response, so no response mixes generations.
  - `Gen` increases on every published change: every swap, and a revert
    from an active root to embedded. A revert while already inactive is a
    no-op (2854).
  - Inactive means `Root == nil`: the embedded path with no file I/O.
  - Supersedes 261108 Decision 8 for render-call threading only ("render
    call sites stay untouched"): a runtime swap can mix generations within
    one response, which a startup-only switch never could. Its binding part,
    a process-level switch that never reaches the MCP server process, stays
    (Constraints).
- **(2841) [announced] The swap route is forbidden to `daemon.curl` for every
  method.** `daemon.curl` synthesizes a request that passes `TrustedWrite`:
  loopback `RemoteAddr`, `Origin: http://<host>`, `Sec-Fetch-Site:
  same-origin`, and the localhost cookie
  (`internal/wsdashboard/daemon_curl.go:364-379`). TrustedWrite therefore
  cannot keep agents off the swap. The swap repoints the daemon's served code
  at an agent-writable tree, which is execution authority over the dashboard
  origin. That is the class `TrustedWrite` documents (`access.go:309-315`),
  and the project already forbids `/settings` to `daemon.curl` for all
  methods (`daemon_curl.go:115`). The same path check also refuses the
  screenshot-render cookie (`daemon_screenshot.go:155-157`).
  - The revert POST stays reachable through `daemon.curl`'s 1-click
    confirmation (`daemon_curl.go:313-339`). It only removes exposure.
  - The status GET stays reachable by `daemon.curl` GET. It is a read.
- **(2842) [technical] Content-hash asset names over generation query tags.**
  Every asset served `immutable` already carries a content hash in its name:
  - `dashboard-<hex(sha256[:12])>.{js,css}` (24 hex characters) (`internal/wsdashboard/frame_assets.go:115-123`,
    served at `page_routes.go:165-180`);
  - `wb-frame-`/`wb-ws-view-<sha256[:12]>` (`internal/wswhiteboard/render.go:350-353`,
    served at `page_history_routes.go:229-234`);
  - `<stem>-<hex(sha256[:12])>.mjs` (24 hex characters) (`internal/wsdashboard/companion_vrm_asset.go:77-83`).

  Changed bytes after a swap produce new URLs. Unchanged bytes keep valid
  cached copies. The HTML stays `no-store` (`page_history_routes.go:298`).
  Adding `?g=<gen>` would only defeat valid caching.
- **(2843) [technical] A "dev build" is a version whose SemVer prerelease is
  exactly `dev`.** That is the unstamped default `0.55.4-dev`
  (`cmd/ws-mcp/main.go:17`), which the daemon sees as `endpoint.Version`
  (`cmd/ws-mcp/dashboard.go:342`).
  - Every release and canary build stamps `-X main.version`
    (`.github/workflows/ws-mcp-release.yml:246`,
    `.github/workflows/ws-canary.yml:307`,
    `agents-plugin-tool/scripts/build-release-assets.sh:9`).
  - `scripts/dev.py` builds without ldflags (`scripts/dev.py:170`).
  - A locally stamped non-`-dev` build counts as a release and needs the
    opt-in. This is a build-identity test with no new build flag.
- **(2844) [technical] The EMS page sends `Referrer-Policy: same-origin`, not
  the shared `writeHTML` `no-referrer`** (`page_history_routes.go:300`). This
  keeps the revert form working without JS.
  - Under the Fetch spec, a non-`cors`-mode, non-GET request whose referrer
    policy is `no-referrer` serializes `Origin: null`. An HTML form
    navigation is such a request.
  - `sameOrigin` refuses `null` (`inbox_routes.go:201-211`), so a
    `writeHTML`-served form POST would always fail `TrustedWrite`.
  - No daemon page posts a native form today. Existing writes use `fetch()`
    in `cors` mode, so this is the first such case.
- **(2845) [technical] Live-asset error detail is shown only to `localViewer`.**
  The error page shows the error text, which may hold absolute paths, plus
  the `/dev/ems` link, only to a local viewer. A LAN viewer gets a generic
  500 with neither, since `/dev/ems` 404s for it. This follows
  `TrustedWrite`'s rule that the LAN token never reaches local-only
  surfaces (`access.go:309-315`).
- **(2846) [technical] Open tabs are notified by re-sending the existing SSE
  `assets` event, not by a new event type.** Every stream sends `assets`
  `{id, bootId, version}` only once, at connect (`sse.go:631-638`, payload
  `sse.go:274-279,1259-1260`). The page already reloads when `id` differs
  from its `data-assets` (`assets/dashboard-stream.js:728-745`).
  - The stream loop gains one more wake channel, signalled on every
    generation change, and re-sends `assets` with the new snapshot's
    `assetID` (`pages.go:886-898`).
  - For the generation-change wake only, the id (or the sentinel below) is
    computed once per generation and recorded next to the last live build
    error (Phase 1 step 5); woken streams read that record instead of each
    rebuilding the live assets.
  - The connect-time send never reads that record. It keeps building the id
    from the stream's own captured snapshot, as `loadDashboardAssets()`
    does per connect today (`sse.go:633-638`). An in-place edit changes
    the live id with no new generation (2856), so a stale record would
    make every freshly loaded tab reload forever.
  - When the new live build fails, it sends the sentinel id
    `dev-error-<gen>`, so the tab reloads into the (2833) error page.
  - An old page meeting a new daemon handles the event unchanged.
- **(2847) [technical] Memo safety by a start/end generation guard, not by
  keying memos on generation.**
  - The board and topic-history renders in `internal/mcp` capture the
    snapshot at render start.
  - They use and store the memo only when that snapshot has `Root == nil`
    and `wsdevassets.Current()` is still the same snapshot when the store
    runs.
  - This replaces the per-call `DevAssetsOn()` checks
    (`dashboard_page.go:204`, `dashboard_topic_scoped.go:189,266,338`),
    which can disagree within one render.
  - The topic-history single-flight (`dashboard_topic_scoped.go:190-204`)
    shares a leader's view with waiters through `flightAnswer`; its
    `flightKey` gains the captured snapshot's `Gen`, so a waiter never
    adopts a view rendered under another generation.
  - Embedded renders stored before a swap stay valid after a revert, because
    the embedded bytes never change in-process. Keying on `Gen` would discard
    them for nothing.
- **(2848) [technical] The release opt-in is a global-only boolean
  `dashboard.dev_source_swap_enabled` (default `false`), read on each swap
  POST.**
  - It is read through `wsconfig.GlobalOverride`
    (`internal/wsconfig/global.go:35-42`), as the mailbox sweep reads its
    threshold (`cmd/ws-mcp/mailbox_sweep.go:154-163`).
  - Rejected: a startup flag or cached value. A toggle would then need the
    restart this feature removes, or a watcher.
  - The value is read only on the swap path, so there is no steady-state
    I/O (`ai-docs/manuals/performance.md` rules 1 and 5).
  - It is global-only through `manifestGlobalOnlyKeys`
    (`internal/mcp/dashboard_config.go:84-99`), like `dashboard.lan_enabled`,
    because one daemon serves the whole machine.
- **(2849) [technical] TOCTOU defense: resolve, open, then re-verify the
  opened file.** `go.mod` pins `go 1.23.0`, so `os.Root` (Go 1.24) is not
  available. `wsdevassets.Root.ReadFile` (`internal/wsdevassets/devassets.go:57-77`)
  will:
  - resolve with `EvalSymlinks` plus `within` (as today);
  - open the resolved path;
  - re-run `EvalSymlinks` plus `within` on the same relative path;
  - require `os.SameFile` between the opened handle's `Stat` and the
    re-resolved path's `Stat`, refusing on mismatch.

  `Open` keeps its root-level `EvalSymlinks`/`Abs` and asset-directory checks
  (`devassets.go:31-49`). Swap validation applies the same confinement to
  the root against the allow-list (see (2851)).
- **(2850) [technical] The active-source indicator is a Go literal chip
  appended to top-level full HTML pages while `Root != nil`. It is not a
  template field.**
  - The page under live mode renders from the swapped tree's own
    `dashboard.tmpl`. A template field would show only on trees that
    already carry it.
  - A literal chip works for every tree and costs one nil check when
    inactive.
  - It carries no script, links to `/dev/ems`, and is appended only to
    local-viewer, non-`?frame=1` responses.
- **(2851) [technical] Swap target normalization and allow-list.**
  - Input is one absolute path: a repo root, a worktree root, or an
    `agents-plugin-tool/` directory.
  - Normalize it to `<p>/agents-plugin-tool` when that directory holds
    `wsdevassets.AssetDirs` (`devassets.go:17-20`). Otherwise use `<p>` when
    it holds them. Otherwise refuse.
  - The allow-list is the daemon's rail inventory: workspace and worktree
    paths from `settingsTargets`/`railBaseView`
    (`internal/wsdashboard/config_routes.go:179-203`). It is never a browser
    hint or a filesystem walk.
  - Both the normalized target and each allow-list root are
    `EvalSymlinks`-resolved before the `within` comparison. Windows
    comparison is case-insensitive through `admissionPathKey`
    (`agents-plugin-tool/internal/wsdashboard/workspace_admission.go#L112-L119`;
    `workspaces.go:144-149` is a caller).
- **(2852) [announced] The startup env var path stays as it is, in every
  build. Revert is never gated by build mode.**
  - (2834) gates the runtime swap POST. `WS_MCP_DASHBOARD_DEV_SOURCE` is the
    operator's explicit process-start intent
    (`cmd/ws-mcp/dashboard.go:99-104`) and becomes generation 1 when set.
  - (2832) requires the EMS revert to always work, so revert needs only
    `TrustedWrite`.
- **(2853) [technical] Which missing generated module is an error.** In live
  mode, a generated `*.mjs` that the binary requests and the embedded copy
  carries (`generatedFS`, `internal/wsdashboard/generated_assets.go:20-21,54-62`),
  but the live tree lacks, fails the live page build with an error naming the
  module. That error leads to the (2833) error page. A module absent from
  both stays optional, as `hashFrontendModule` treats it today
  (`companion_vrm_asset.go:77-83`). A checkout without a frontend build
  thus keeps its current embedded behavior.
- **(2854) [technical] Revert while inactive is an idempotent no-op that
  publishes no generation.** No-op over a new `Gen` - nothing changed, so
  bumping `Gen` would only wake every SSE stream into a needless reload
  (2846). `Revert()` returns the current snapshot unchanged when
  `Root == nil`; the EMS POST still answers 303 to the confirmation.
- **(2855) [technical] The Insights report runtime and
  `wswhiteboard.ImageViewerAssets` are pinned to the embedded snapshot.**
  Pinning over following the live root - both are non-goals (Constraints),
  yet today they reach the live root indirectly: `insightsReportRuntime` is a
  `sync.OnceValue` over `generatedAsset`
  (`internal/wsdashboard/insights_report_render.go:29-30`), so it would
  freeze whichever generation was live at first call for the process
  lifetime, and `ImageViewerAssets` calls `overlayScript()`
  (`internal/wswhiteboard/render_assets.go:368`). Both call the `...For`
  form with the embedded snapshot `{nil, 0}`, so they stay embedded as the
  non-goal states.
- **(2856) [technical] No file watcher: an edit inside the active tree takes
  effect on the next request.** Manual reload over a watcher - live mode
  already re-reads per request, and a watcher adds steady-state I/O
  (`ai-docs/manuals/performance.md`) for a convenience. SSE wakes (2846)
  fire only on a generation change (swap or revert).

Compatibility verdict (`ai-docs/manuals/release-compatibility.md`): **T0
(patch-safe)**. Evidence:

- **New routes.** `GET /dev/ems`, `POST /dev/ems/revert`,
  `GET /api/dev/live-source`, and `POST /api/dev/live-source/swap` are
  additive local-only routes. The page and the routes ship in one daemon
  binary, so no old page meets a new route (precedent rows 27 and 31). An
  older daemon answers 404.
- **SSE `assets` event.** The shape is unchanged
  (`internal/wsdashboard/sse.go:274-279`). It is only sent again after
  connect, and the old client handler already accepts repeated events
  (`assets/dashboard-stream.js:728-745`).
- **New global key.** `dashboard.dev_source_swap_enabled` is one more
  `overrides` map entry (`internal/wsconfig/config.go:47`). Older readers
  never look it up, and `setOverrideInFileRMW` rewrites only its own key in
  the loaded map (`internal/wsconfig/resolver.go:340-362`). Precedent: row 26
  (`dashboard.voice_openrouter_model`).
- **Manifest shape.** The key entry uses only existing manifest fields, so
  the `DisallowUnknownFields` decode (`internal/mcp/config_manifest.go:186`)
  is not tripped, which keeps it clear of row 11's T3.
- **Env var.** `WS_MCP_DASHBOARD_DEV_SOURCE` is unchanged; Electron scrubs it
  from the daemon environment (`agents-plugin-tool/desktop/electron/daemon-launch.cjs#L15-L19`).
- **Stores.** No store, ring, or registration format changes.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for `agents-plugin-wsflow/`)
- Convention: ai-docs/manuals/ws-mcp.md (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for `agents-plugin-tool/internal/mcp/config_registry.go`, `agents-plugin-tool/internal/mcp/config_registry_lookup.go`, `agents-plugin-tool/internal/mcp/config_tuning_catalog.go`, `agents-plugin-tool/internal/mcp/computer_use_config.go`, `agents-plugin-wsflow/config-manifest.json`, `agents-plugin-wsflow/agy-config-manifest.json`, `agents-plugin-wsflow/dashboard-config-manifest.json`, `agents-plugin-tool/internal/wsdashboard/config_routes.go`, `agents-plugin-tool/internal/wsdashboard/config_proposals.go`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*`)
- Convention: ai-docs/manuals/dashboard-style.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/generated/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)

- **Retire the old switch (structural fix).** Remove both
  `atomic.Pointer[wsdevassets.Root]` variables (`pages.go:619`,
  `render_assets.go:155`), `wswhiteboard.SetDevAssets` and `DevAssetsOn`
  (`render_assets.go:157-164`), and the two-store `wsdashboard.SetDevAssets`
  (`pages.go:624-630`). Every `devAssets.Load()` site moves to the (2857)
  snapshot, as do the test call sites that use `SetDevAssets`. After Phase 1,
  `rg -n 'devAssets\.|SetDevAssets|DevAssetsOn' agents-plugin-tool --type go`
  returns no hit outside the new API. `EnableDevAssets`/`LogDevAssets`
  (`internal/wsdashboard/devassets.go:17-38`) may stay as the startup
  wrapper over the new API.
- **Zero steady-state cost when inactive** (`ai-docs/manuals/performance.md`
  rules 1, 4, 5).
  - With `Root == nil`, a request does one atomic load and no file I/O,
    stat, or config read.
  - The embedded `sync.Once`/`sync.OnceValues` caches (`render_assets.go:126,146`,
    `pages.go:594-610`, the `*_asset.go` helpers, `insights_page.go:29-59`)
    stay the inactive path.
  - Live mode keeps its existing per-request re-read, the documented
    dev-only exception from `261108-feat-ws-dashboard-disk-assets-dev-mode`.
- **Read the shipped-surface manual first.** The setting's manifest
  `description` ships to downstream agents through `config.list`, so follow
  `ai-docs/manuals/shipped-surface-boundary.md` before writing it.
- **Settings catalog checklist** (`ai-docs/manuals/config-settings-ui.md`
  steps 1-4):
  - Add the manifest entry in `agents-plugin-wsflow/dashboard-config-manifest.json`
    (`type: boolean`, `default: false`, `default_scope: global`, no new
    field), then run `python3 agents-plugin-tool/scripts/generate-package-assets.py`.
  - Register the key global-only in `manifestGlobalOnlyKeys`.
  - Add a catalog row in `dashboard-settings-catalog.json`
    (`section: dashboard`, `control: toggle`, `subgroup: dash-net`, the
    existing access subgroup at `:85-87`).
  - Add label and description strings to all 11 locale tables under
    `internal/wsi18n/tables/`.
  - Refresh `internal/mcp/testdata/settings-description-digests.json`.
- **Zero-dependency literal pages.** The EMS page and the live-asset error
  page are Go string literals with inline style only. They:
  - never call `loadDashboardAssets`, `wswhiteboard` loaders, templates,
    i18n tables, or generated modules;
  - render the same when the live tree is broken;
  - HTML-escape any interpolated path or error text (`html.EscapeString`);
  - stay English-only (no i18n dependency);
  - are written by a dedicated writer with `no-store`, `nosniff`,
    `frame-ancestors 'none'`, and `X-Frame-Options: DENY`.

  The EMS page differs only in its Referrer-Policy (2844).
- **Route gating.** Dispatch the routes behind the existing `accessGuard` and
  `hostGuard` chain (`agents-plugin-tool/internal/wsdashboard/daemon_http.go#L150-L155`;
  `hostGuard` applies only when LAN mode is off), so the localhost cookie is
  still required for local browser requests.
  - Each handler first answers 404 unless `localViewer`, so a LAN viewer
    learns nothing.
  - Then each mutation requires POST (405) and `sameOrigin` (403).
  - The swap path joins `isDaemonCurlForbiddenPath`
    (`daemon_curl.go:81-117`) per (2841). Screenshot-render auth already
    admits GET and HEAD only (`daemon_screenshot.go:145-164`).
- **The MCP server process is out of scope.** It never reads
  `DevSourceEnv`, so its own whiteboard pages stay embedded. The API swaps
  the daemon process only.
- **Non-goals** (stay embedded or untouched, documented in the manual):
  - the Mermaid and KaTeX bundles (`pages.go:624-626` note,
    `wswhiteboard/markdown.go:59-62`);
  - the Insights standalone report runtime
    (`agents-plugin-tool/internal/wsdashboard/insights_report_render.go#L29-L32`,
    `#L79-L80`: templates/CSS embedded; its once-cached runtime's
    `generatedAsset` call is pinned to the embedded snapshot per (2855));
  - Go-literal HTML surfaces (`overlay_sandbox.go`, `session_finding.go`);
  - `wswhiteboard.ImageViewerAssets` (`agents-plugin-tool/internal/wswhiteboard/render_assets.go#L352-L373`: viewer
    assets embedded; its `overlayScript()` dependency is pinned to the
    embedded snapshot per (2855));
  - whiteboards served by a separate MCP process;
  - any Go code change, which still needs a rebuild.
- **Tests follow `ai-docs/manuals/testing.md`.** Concurrency assertions use
  event-driven synchronization or bounded condition polling, never fixed
  sleeps. Real-elapsed-time checks, if any, go under the `timing` build
  constraint.
- **Docs.** Update the Dev assets section of `ai-docs/manuals/ws-mcp.md`
  (around `:1850-1900`, env table `:2506`) with the runtime API, the EMS
  page, the gate, and the non-goals.

## Prior Decisions

- 261108-feat-ws-dashboard-disk-assets-dev-mode (2026-11-08, commit): "MCP server renders and mermaid stay embedded (ticket decisions 5, 6, 8)." — bearing: constrains
- 570956bae (2026-12-06, commit): "Byte-identical official and Dev revisions need layer in the feed cache identity." — bearing: constrains
- 3a95df9cc (2026-11-28, commit): "Enforce MIN_DAEMON_START_TIMEOUT_SECONDS = 90.0 in scripts/dev.py" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdevassets, internal/wsdashboard, internal/wswhiteboard, internal/mcp; agents-plugin-wsflow/dashboard-config-manifest.json |
| scope.surface | cross-module | Snapshot API crosses wsdevassets, wsdashboard, wswhiteboard and mcp; new local HTTP routes and config key |
| scope.new_public_symbol | yes | wsdevassets.Snapshot, Current, Swap, Revert in Phase 1 |
| scope.new_type_contract | yes | Snapshot struct with Root and Gen; live-source JSON response and SSE wake contract |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/devassets_test.go; agents-plugin-tool/internal/mcp/dashboard_page_test.go#L1031; existing browser harness; new test filenames unspecified |
| complexity.reuse_points | confirmed | ReadFile/Open in agents-plugin-tool/internal/wsdevassets/devassets.go; loadDashboardAssets, generatedAsset, TrustedWrite, settingsTargets and assets SSE handler inspected |
| complexity.side_effect_risk | high | Process-wide swaps affect concurrent responses, memos, cached modules and connected streams |
| risk.correctness | high | Snapshot propagation and start/end memo guards must prevent mixed generations across packages |
| risk.fit | high | Cached report/viewer dependencies reach the live root indirectly (pinned by (2855)); revert generation rule settled by (2854) |
| risk.test | high | Requires deterministic concurrent swap and symlink tests plus native form Origin and SSE browser acceptance |
| risk.security_or_contract | high | Agent-writable source executes on dashboard origin; local authentication, agent exclusion and filesystem confinement must hold |

## Phases

### Phase 1: Atomic generation snapshot, EMS recovery, error page, status endpoint

Goal: the switch is one atomic snapshot, recovery always works, and nothing
yet changes the source at runtime except revert.

1. **Snapshot API (2857) in `internal/wsdevassets`.**
   - Define `type Snapshot struct{ Root *Root; Gen uint64 }`.
   - Add `Current() *Snapshot`. It never returns nil: the initial value is
     `{nil, 0}`.
   - Add `Swap(root *Root) *Snapshot` and `Revert() *Snapshot`. `Swap`
     publishes `{root, prev.Gen+1}` with a CAS loop and returns the new
     snapshot. `Revert` publishes `{nil, prev.Gen+1}` only when
     `prev.Root != nil`; otherwise it returns `prev` unchanged (2854).
   - Add a change-notification primitive that the stream loop can select on,
     for example a closed-and-replaced channel returned with the snapshot.
   - Harden `ReadFile` per (2849).
2. **Migrate every consumer** listed by
   `rg -n 'devAssets\.Load\(\)' agents-plugin-tool/internal --type go`
   (today 37 sites, including six test sites, in `wsdashboard` and
   `wswhiteboard`; same search) to a snapshot
   argument:
   - `loadDashboardAssets` and `wswhiteboard.loadAssets`/`PageAssets`/
     `PageScriptFragments`/`overlayScript`/`FrameAsset` gain a `...For(snap)`
     form.
   - `buildDashboardAssets` passes its captured snapshot to the whiteboard
     loaders and to every `*Asset()` helper it calls (`pages.go:686-699`).
   - `generatedAsset` takes the snapshot.
   - The zero-argument wrappers load `Current()` once and delegate, for
     single-file routes.
   - `insightsReportRuntime` and `ImageViewerAssets` pass the embedded
     snapshot (2855).
   - `wswhiteboard` render entry points capture one snapshot per call.
3. **Memo guard (2847)** in `internal/mcp/dashboard_page.go:200-207` and
   `dashboard_topic_scoped.go:185-340`, including the single-flight
   `flightKey` generation.
4. **Generation wake (2846)** in the SSE run loop (`sse.go:605-660` onward):
   - On a generation change, re-send `assets` with the new `assetID`, or with
     `dev-error-<gen>` when the build fails.
   - The connect-time send keeps its first-event position.
   - The wake's new id is computed once per generation (see (2846)), not
     per stream. The connect-time id is still built per connect from the
     captured snapshot.
5. **Live-asset error page (2833, 2845, 2853).**
   - While `snap.Root != nil`, every full-page route whose asset load or
     template execution fails answers 500 with the literal error page. The
     asset-load sites are the `loadDashboardAssets()` callers (today 15 in
     10 files: `rg -n 'loadDashboardAssets\(\)' agents-plugin-tool/internal/wsdashboard --type go`,
     excluding tests); the template-execution failures are those routes'
     `Execute`/`ExecuteTemplate` error branches.
   - JSON and fragment routes answer the plain error text with 500 instead.
   - With `Root == nil`, behavior is unchanged.
   - The last live build error, with its generation, is kept in memory for
     the status endpoint.
6. **EMS (2832, 2844).**
   - `GET /dev/ems` shows active or inactive state, the normalized path,
     `Gen`, the build kind, the last live build error, and the red revert
     form posting to `/dev/ems/revert`.
   - `POST /dev/ems/revert` calls `Revert()` (idempotent per (2854)), logs
     one line to the daemon log, and answers 303 to `/dev/ems?reverted=1`.
   - Both are `localViewer`-only (404 otherwise). The POST also requires
     `sameOrigin`.
   - The EMS page is reachable from the error page and the indicator.
7. **Status (`GET /api/dev/live-source`).**
   - `localViewer`-only. Answers JSON: `{active, path, generation, build:
     "dev"|"release", swap_allowed, swap_refusal, last_error, ems_url:
     "/dev/ems"}`.
   - `swap_allowed` and `swap_refusal` come from the (2834)/(2843)/(2848)
     gate function that Phase 2 implements.
   - Phase 1 returns `swap_allowed: false`, `swap_refusal: "not
     implemented"` until Phase 2 lands. The opt-in read happens only in
     this handler and in the swap handler.
8. **Startup wiring (2852).** `EnableDevAssets` calls `wsdevassets.Swap`, so
   an env-var start is generation 1. The `LogDevAssets` line is unchanged.

Verification (Phase 1):

- **Go unit tests in `wsdevassets`.**
  - `Swap`/`Revert`/`Current` generations increase monotonically; revert
    gives `Root == nil`; a second `Revert` while inactive returns the same
    snapshot and `Gen` (2854).
  - `ReadFile` refuses:
    - a symlink inside the root pointing out;
    - a file replaced by an out-of-root symlink between resolve and open,
      driven deterministically through a test hook between the two
      resolutions, not a timed race;
    - a file whose `SameFile` check fails.
- **Go tests in `wsdashboard` and `wswhiteboard`.**
  - With a live root active, `insightsReportRuntime` and
    `ImageViewerAssets` still return the embedded bytes (2855).
  - Mixed generation: a test hook blocks a dashboard page build after its
    snapshot capture. A `Swap` then runs from another goroutine, and the
    hook is released. The response's dashboard and whiteboard asset bytes
    both come from the captured generation (assert on marker text placed in
    each tree's `dashboard.tmpl` and `page.tmpl`).
  - Every inactive `loadDashboardAssets` call returns the same `*dashboardAssets`
    (the `sync.Once` path) and touches no file. Stub the root and assert no
    read hook fires.
  - EMS:
    - GET without `localViewer` → 404;
    - POST without Origin, or with `Origin: null` → 403;
    - GET to the revert path → 405;
    - a valid POST → 303, then `Current().Root == nil`;
    - the page renders while the live `dashboard.tmpl` is syntactically
      broken.
  - Error page:
    - a broken live `page.tmpl` → 500 literal page containing the parse
      error text and `/dev/ems`;
    - the snapshot stays active (no auto-revert);
    - fixing the file → the next request renders normally;
    - a LAN-path request (non-loopback host with the LAN token) gets the
      generic body without path or link;
    - a missing embedded-carried module in the live tree → the error names
      it.
  - SSE: a connected stream receives a second `assets` event with the new
    id after `Swap`, and `dev-error-<gen>` after a swap to a broken tree.
    With several streams connected, one swap builds the live assets once
    (count through a read hook). After an in-place edit of a live file with
    no swap, a newly connected stream's connect-time `assets` id equals the
    freshly rendered page's `data-assets` (no reload loop).
- **Go tests in `internal/mcp`.** A board render that captured an embedded
  snapshot, then saw a `Swap` before its store, does not populate the memo.
  An embedded render with an unchanged generation still memoizes
  (`TestDashboardBoardMemoOffWithDevAssets` migrated). Two topic-history
  requests that captured different generations do not share one
  single-flight view.
- **Browser test** (Playwright through the existing wsdashboard browser-test
  harness). Open `/dev/ems`, click the native revert button, and assert the
  POST carried a non-null same `Origin` and landed on the confirmation. This
  pins (2844).
- **Gates.** Targeted `go test` for `./internal/wsdevassets
  ./internal/wsdashboard ./internal/wswhiteboard ./internal/mcp` (`-run`
  scoped) on the remote builder, then one broader `-race` run of those
  packages as the final gate.

### Result (c19c810e2) - 2026-12-07

What landed, on `impl/develop/shrug-scope-petal`:

- `f75dac6f7`: `wsdevassets` snapshot API.
  - `Snapshot{Root, Gen}` with `Current`/`Embedded`/`Swap`/`Revert`, a
    CAS publish, and a per-snapshot `Changed()` channel closed on
    replacement.
  - Revert from an inactive state returns the same snapshot (2854).
  - `ObserveReads` read hook for tests.
  - Hardened `ReadFile` (2849), with a deterministic resolve/open test hook.
- `31bd69269`: memo guard (2847).
  - `internal/mcp` board render memo and topic-scoped single-flight key,
    both keyed by the captured generation.
  - Tests in `dashboard_snapshot_memo_test.go`.
- `6acb1737d`: every former `devAssets.Load()` consumer takes a captured
  snapshot.
  - Includes the `...For(snap)` loaders in `wsdashboard` and `wswhiteboard`,
    `generatedAsset`, and the `*Asset()` helpers.
  - `insightsReportRuntime` and `ImageViewerAssets` are pinned to
    `Embedded()` (2855).
  - Tests switch from `SetDevAssets` to `wsdevassets.Swap`/`Revert`.
- `92118c5bf`: `dev_recovery.go` and its wiring.
  - `writeLiveAssetError` and `recordLiveBuildError`.
  - Literal error page and EMS page (2832/2833/2844/2845/2853): no-store,
    nosniff, and frame-deny headers with a `default-src 'none'` CSP.
  - `GET /dev/ems`, `POST /dev/ems/revert` (303 to `/dev/ems?reverted=1`),
    and `GET /api/dev/live-source`.
  - The generation wake in the SSE loop (2846), with one per-generation
    `generationAssets` record and a `dev-error-<gen>` id.
  - Startup `EnableDevAssets` goes through `Swap`, so an env-var start is
    generation 1 (2852).
  - Tests: `dev_generation_test.go`, `dev_recovery_test.go`, and the
    Playwright `dev-recovery.browser.cjs` native-form test.
- `c19c810e2` (review fix): the Insights frame (`/insights?frame=1`) now
  routes live build failures through `writeLiveAssetError` with its
  captured snapshot. `TestDevLiveInsightsErrors` covers a broken live
  `insights.tmpl` and a missing `insights-page.mjs`.
- `c6510c89a`: gofmt import order in 10 `wsdashboard` files touched by
  `6acb1737d`.

Verification, on remote w5090 with full logs read:

- Final gate at `c6510c89a`, all passing:
  - `node frontend/build.mjs --install` and
    `python3 scripts/generate-package-assets.py`.
  - `go vet ./internal/wsdashboard ./internal/mcp ./internal/wsconfigservice`.
  - `go test -count=1 -v -run 'TestDev|TestLiveSourceChip|TestInsights' -skip TestInsightsPageBrowser ./internal/wsdashboard`
    (non-short): 82 PASS, plus 1 SKIP, `TestInsightsReportOfflineSample`,
    an export helper that needs `WS_INSIGHTS_SAMPLE_DIR`. This run
    includes `TestDevRecoveryNativeFormBrowser` and
    `TestDevLiveInsightsErrors`.
  - `go test -race -count=1 -run 'TestDev|Snapshot|DevAssets|Memo|LiveSource'`
    over `./internal/wsdevassets ./internal/wswhiteboard ./internal/mcp`
    and `./internal/wsdashboard` (non-short, so the `devSource` live-tree
    tests run): ok.
  - `-race -short ./internal/mcp ./internal/wsconfigservice`: ok.
  - `TestTestwaitRatchet`: ok.
- Broad `-race -short` at `750bd7c72`: `wsdevassets`, `wsdashboard`, and
  `wswhiteboard` ok. `mcp` failed only `TestTransferPortabilityInventoryAudit`,
  fixed in `f99043daf` and rerun ok above.
- `TestDevRecoveryNativeFormBrowser` is a plain CommonJS Playwright script.
  It prints no TAP `# skipped` line; its `--- PASS` shows that it ran.

Decisions:

- The mixed-generation test asserts markers in each tree's
  `dashboard.tmpl` and the whiteboard `page.css`, both carried by the
  captured snapshot.
- `last_error` stays recorded until a newer live failure replaces it.
  `ws-mcp.md` documents it as the last failed live build.

Residual: the full `-run Browser` suite on this branch had 86 failures and
hit the 60m timeout. No full-suite baseline exists. A sample of 18 failing
browser tests was rerun on the start commit `4ef3228c4`:

- 17 fail there with the same assertions.
- `TestBoardStateFilterBrowser` fails identically on both once the
  baseline export has its reference mockup.
- `TestPermissionUIBrowser` fails only late in long runs; alone it passes
  2 of 2 on both.

These look like pre-existing suite drift, not this ticket.

### Phase 2: Runtime swap API, build/opt-in gate, setting, indicator

Depends on Phase 1 (snapshot API, wake, EMS, status).

1. **Gate function.**
   - `swapAllowed(version, cfg) (bool, reason)` returns true when the
     version's prerelease is exactly `dev` (2843).
   - Otherwise it returns true only when the global
     `dashboard.dev_source_swap_enabled` override is `"true"` (2848); a
     missing or unreadable config means false.
   - `d.config` may be nil; that means disabled outside dev builds.
2. **`POST /api/dev/live-source/swap`.**
   - Checks: `localViewer` (404), POST (405), `sameOrigin` (403), the gate
     (403 with the reason), and a JSON body `{"path": "<abs>"}` capped at
     4 KiB (400 on malformed).
   - Then normalize and allow-list per (2851) (403 outside the inventory,
     400 without asset dirs), `wsdevassets.Open`, and `Swap`.
   - Answers 200 with the same JSON shape as the status endpoint.
   - Logs one line naming the path and generation.
   - Swapping to the already-active real path still publishes a new
     generation, which acts as a forced refresh.
3. **`daemon.curl` exclusion (2841).** Add `/api/dev/live-source/swap` to
   `isDaemonCurlForbiddenPath`, with a test next to the existing
   forbidden-path tests.
4. **Setting.** Follow the full `config-settings-ui.md` checklist from
   Constraints, then run the generator `--check`.
5. **Indicator (2850).** Append the literal chip to top-level full HTML
   responses for local viewers while active. Inactive responses stay
   byte-identical (test).
6. **Docs.** Update the `ws-mcp.md` Dev assets section and the env table row.

Verification (Phase 2):

- **Gate.** The version `0.55.4-dev` is allowed. `0.55.4` and
  `0.55.4-canary.1` are refused unless the override is `"true"`. The
  override is read per call: toggling it between two POSTs flips the result
  without a restart.
- **Swap route.**
  - LAN viewer → 404; screenshot cookie → refused; missing or `null` Origin
    → 403; GET → 405.
  - A `daemon.curl` swap → `forbidden_path`; a `daemon.curl` revert POST
    still reaches the confirmation gate.
  - A path outside the rail inventory → 403.
  - A repo root, a worktree root, or an `agents-plugin-tool` path all
    normalize to the same real root.
  - A symlinked directory inside an allowed root that points outside →
    403.
  - A Windows differently-cased spelling of an allowed root is accepted.
  - A successful swap bumps the generation, wakes SSE (new `assets` id), and
    the next page carries the swapped tree's marker.
  - Revert restores the embedded `assetID`.
- **Settings drift.**
  `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`
  and `go -C agents-plugin-tool test ./internal/mcp ./internal/wsi18n
  ./internal/wspackage -run 'Settings|Manifest'` pass.
- **Indicator.** The chip appears on `/` and `/s/<id>` for a local viewer
  while active. It is absent with `?frame=1`, for LAN viewers, and when
  inactive.
- **Manual dogfood** (Werkschaft-Dev only, never the installed app):
  1. Start a `-dev` daemon with no env var.
  2. POST a swap to a second worktree whose `dashboard.tmpl` has a visible
     marker. Open tabs reload and show the marker and the indicator.
  3. Break `page.tmpl` and reload the tab manually (no file watcher,
     (2856)). It shows the error page with the parse error and the EMS link.
  4. Fix the file and reload; the page renders normally.
  5. Open `/dev/ems` and click revert. Tabs return to the embedded assets
     with no daemon restart.

### Result (f99043daf) - 2026-12-07

What landed, on `impl/develop/shrug-scope-petal`:

- `2fb3f9a1b`: `dev_swap.go`.
  - `swapAllowed(version, cfg)`: a dev build means a prerelease of exactly
    `dev` (2843). Otherwise the global `dashboard.dev_source_swap_enabled`
    override must be `"true"`. It is read on every call through
    `wsconfig.GlobalOverride`, and a nil config means disabled (2848).
  - `POST /api/dev/live-source/swap` checks, in order: `localViewer` (404),
    POST (405), `sameOrigin` (403), the gate (403 with the reason), and a
    4 KiB strict JSON body (400).
  - Path normalization accepts a repo root, worktree root, or
    `agents-plugin-tool`. It checks rail-inventory admission with a
    casefold-safe `Rel` (2851) both before and after `wsdevassets.Open`.
    Then it calls `Swap` and logs one line.
  - The status JSON is shared with `GET /api/dev/live-source`.
  - `daemon.curl` forbids the swap path (2841).
  - Tests in `dev_swap_test.go` and `daemon_curl_test.go`.
- `df6283eab`: the setting and the indicator.
  - `dashboard.dev_source_swap_enabled` is declared in
    `agents-plugin-wsflow/dashboard-config-manifest.json` (boolean, default
    false, global) and registered global-only.
  - Settings catalog row, 11 locale tables, and description digests,
    following `config-settings-ui.md`.
  - The literal `Live source · <basename>` chip linking to `/dev/ems`
    (2850): only for local viewers on unframed shell pages while active.
    Inactive output is byte-identical. Tests in `dev_indicator_test.go`.
- `c13af1495`: the `ConfigKeyDevSourceSwapEnabled` constant, shared by the
  gate and `manifestGlobalOnlyKeys`.
- `750bd7c72`: the `ai-docs/manuals/ws-mcp.md` Dev assets section.
  - Route table, gate and admission, and a curl example.
  - The `WS_MCP_DASHBOARD_DEV_SOURCE` env table row.
- `f99043daf`: config transfer hard-excludes the new key.
  - Change in `wsconfigservice/transfer_portability.go`, with a test row
    and an `internal/mcp` audit row.
  - Like `dashboard.lan_enabled`, a machine-local opt-in must not travel
    with an exported config.

Verification, on remote w5090 with full logs read:

- The Phase 1 final gate at `c6510c89a` covered the `TestDev*` swap, gate,
  and admission tests and `TestLiveSourceChip*`. It ran them non-short and
  under `-race`, together with `-race -short` for `internal/mcp` and
  `internal/wsconfigservice`.
- At `750bd7c72`, all passing:
  - `python3 scripts/generate-package-assets.py --check`.
  - `go test ./internal/mcp ./internal/wsi18n ./internal/wspackage -run 'Settings|Manifest'`.
  - `go vet` on the touched packages.
- The Linux symlink-escape and Windows-casefold admission cases ran and
  passed in `dev_swap_test.go`.

Decisions:

- The chip is applied in `serveShellStatus`, the only top-level full-HTML
  shell writer for `/` and `/s/<id>`.
- The route also answers 400 when `wsdevassets.Open` fails and 403 when the
  re-admission check fails. `ws-mcp.md` follows the code.
- The transfer exclusion was added because the inventory audit requires
  every new config key to be classified.

Not run: the manual Werkschaft-Dev dogfood steps 1-5. They need an
interactive dev daemon and stay for the lead or user. The automated route,
SSE, error-page, and EMS tests cover the same transitions.
