---
title: 외부 폴더·빌드 정적 웹카드 출처 격리(<id>.localhost) · Electron 서브프레임·폴더 피커 · 즉시 종료
related:
  261229-feat-local-outside-preview-parity-and-open-card-confirm: sibling local/Electron outside-root ticket from whiteboard topic static-site-card-mount
  261228-feat-electron-browser-card-in-card-tab-bar: related Electron webcard surface (distinct non-loopback WebContentsView)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: b241de309c98da27
sage-review-completeness-reviewed: b241de309c98da27
promoted: 2026-12-29
completed: 2026-12-30
---

# Outside-Root & Build-Output Static-Site Webcard Isolation (<id>.localhost), Electron Subframe & Folder Picker, and Immediate Teardown

## Background

Local loopback and Electron sessions are already authenticated as the local owner with full OS-level file visibility, yet static-site web cards still block mounting folders outside the session root, block git-ignored build folders (`dist/`, `build/`), serve cards on the dashboard's own loopback host (where host-only dashboard cookies cross ports), have no native folder picker, and leave local static listeners running for a 30-minute idle timeout after a user closes the card. In addition, static analysis shows Electron's `will-frame-navigate` / `will-redirect` subframe guard currently blocks non-daemon loopback subframes.

Owner decisions on whiteboard topic `static-site-card-mount` (`(7760)=a`, `(7761)=a`, `(10464)=a`, `(10465)=a`, plus active `[rubber-stamp]` ON for low-risk placement and technical defaults) authorize unlocking arbitrary local/Electron static-site folder mounts behind a cookie-free isolated origin, adding frictionless mounting with close-confirmation immediate listener teardown, and splitting delivery into two cohesive T0/T1 tickets. This ticket delivers the static-site webcard origin isolation, Electron shell capabilities, sensitive-directory guardrails, and immediate close teardown.

## Decisions

- **Local/Electron outside-root & build-output static mounts (`(7760)=a`, `(10465)=a`):** Local/Electron owners (`localViewer && sameOrigin && d.fileViewer(r).owner`, not merely `TrustedWrite`) may mount outside-root directories and git-ignored build outputs (`dist/`, `build/`) as static-site web cards. Bypass only the git-ignore component of `webCardDenied`, retaining dot-path refusal for explicit static-site mounts at both registration and per-file serving while preserving symlink containment (resolved directory must still resolve to itself and every served file must remain inside the mounted root after symlink resolution). Remote LAN/PWA viewers remain strictly root-contained and refused for outside-root webcard registration and serving.
  - *Rejected:* Lifting `webCardDenied` only at registration time (per-file serving still re-checks `webCardDenied` and 404s); authorizing outside-root registration with `TrustedWrite` alone instead of `d.fileViewer(r).owner`.
- **Cookie-free origin isolation via `http://<id>.localhost:<port>` (`(7760)=a`, `(10465)=a`, low-risk subdomain scheme settled under active rubber-stamp):** Serve outside-root static web cards from `http://<id>.localhost:<port>`, a hostname distinct from the dashboard loopback hosts (`localhost`, `127.0.0.1`, `::1`); the current dashboard `hostGuard` excludes it in loopback-only mode, while LAN mode uses `accessGuard` without that wrapper, guaranteeing host-only dashboard cookies on `127.0.0.1`, `localhost`, or `::1` are never sent to the card. Keep existing in-root and dev-server web cards on the viewer's current loopback host so cross-site framing does not break dev-server `SameSite=Lax/Strict` login cookies or partitioned storage. Keep shared dashboard `hostGuard`, `loopbackHost` and `canonicalLoopback` unchanged; use an entry-specific card-listener Host guard. Update `webOwnOrigin`, `webForeign`, client proxy validation and the `webinject` wrapper handshake for the actual dashboard origin.
  - *Rejected:* Swapping `127.0.0.1 <-> localhost` (not cookie-free because users may hold cookies on either host); `CSP: sandbox allow-scripts` opaque origin for static-site web cards (breaks storage/SPA apps and conflicts with `webForeign`); `127.0.0.2` (requires root `ifconfig lo0 alias` on macOS).
- **External network / CSP posture (`(10464)=a`):** Outside-root static web cards retain the same CSP posture as existing in-root static web cards (`frame-ancestors` restricted to the dashboard origin, allowing external CDN scripts, fonts, images, and API fetches so standard static sites and SPAs work out of the box).
  - *Rejected:* Enforcing `connect-src 'self'` strict CSP by default (breaks CDN-dependent static sites and external API calls).
- **Unconditional sensitive-directory blocklist for static-site mounts (`p559`, `(10464)=a`, low-risk guardrail settled under active rubber-stamp):** Because arbitrary JavaScript inside a mounted static-site folder can read sibling files within that mounted root, outside-root static-site registration MUST unconditionally refuse volume/drive roots (`/`, `C:\`, etc.), `$HOME` root itself, and sensitive credential directories (`wssensitive/paths.go` entries including `~/.ssh`, `~/.aws`, `~/.config/gh`, `~/.netrc`, credential files, `~/.cache/<ws-cache>/dashboard`, `~/.cache/<ws-cache>/auth`, including `~/.gnupg` already in that list), checked both lexically and after symlink resolution — even for the local owner. Also refuse every ancestor of a credential subtree, lexically and after resolution, and apply the full deny set per served file even for the owner. Refuse outside regular-file paths rather than implicitly mounting their parent directory; the preview single-file Open in Web Card affordance must be hidden/refused for such paths. Ordinary subdirectories outside these sets (e.g., `~/Downloads/my-site`, `~/Desktop/demo`, project `dist/`/`build/`) are allowed.
  - *Rejected:* Allowing `$HOME`, volume roots, or daemon/SSH/cloud credential directories to be mounted as static-site web cards for the local owner.
- **Immediate open & close-confirmation immediate listener teardown (`(7761)=a`, low-risk route/refcount contract settled under active rubber-stamp):** Mounting a folder opens the static-site web card immediately with NO open/trust confirmation modal. Explicit user close displays a confirmation modal warning that the local static server will stop; upon confirmation, the client calls a new additive unregister route under `/s/<rid>/web...` with the card's instance ID. The server tracks per-card instance IDs (via register, beat, and unregister) and immediately deletes `byKey`/`byID` and calls `closeListener` when the target's active refcount drops to 0, eliminating the 30-minute idle linger. Teardown MUST fire ONLY on verified explicit close intent after `kind.closing` confirms and `kind.removed` runs, NEVER on reload, `pagehide`, SPA navigation, transfers or `unmount()`/`dispose()`. This applies to all static webcards, with dev-server proxies unchanged and global web panels URL-only (10478); `!unloading && card.disposed` is insufficient to prove explicit user intent.
  - *Rejected:* Showing an open/trust confirmation modal before mounting; keeping the listener alive for 30 minutes after explicit close; firing unregister on `dispose`/`pagehide`.
- **Electron subframe allowlist, native folder picker IPC, and folder drop (`(7761)=a`, `(10465)=a`):**
  - Widen Electron's `will-frame-navigate` and `will-redirect` subframe guard (`desktop/electron/navigation.cjs`, `main.cjs`) to permit registered webcard proxy origins (`http://<id>.localhost:<port>` and loopback webcard proxy ports) for **subframes only** — keep main-window navigation, `<webview>` blocking, popup rules, and non-loopback `WebContentsView` (`browser-guard.cjs`) locked.
  - Add an Electron native OS directory picker IPC channel (`showOpenDialog({ properties: ['openDirectory'] })`) across `ipc-channels.cjs`, `main-policy.cjs`, `preload.cjs`, and `dashboard-desktop-caps.js`, alongside a shell capability indicating subframe webcard origin support (following existing `folder-drop.v1` / `browser.v2` conventions and keeping `desktop/test/main.test.cjs`, `desktop/test/preload.test.cjs`, and applicable `desktop/test/local-pages.test.cjs` allowlists in sync).
  - Reuse existing `window.werkschaftFolderDrop.pathFor` (`preload.cjs`) so dragging a folder onto a webcard mounts it directly in Electron. Non-Electron local browsers and older Electron shells hide the native folder picker via capability detection and retain direct path input.
- **Compatibility Tier (`T0/T1`, zero T3 bump — `(10465)=a`):**
  - Electron shell capabilities (`folder-picker` + subframe webcard origin allowlist): **T1/T0 feature-detected** (new dashboard on older Electron shell hides the native picker and gracefully indicates a shell update is needed for `<id>.localhost` subframes; precedent: `release-compatibility.md` Row 143).
  - Webcard `/s/<rid>/web/<id>/unregister` route and optional `card_instance_id` fields on register/beat: **T0 additive** (in-memory registry only, no durable store, unknown JSON fields ignored on older binaries).
  - Record new cross-version rows in `ai-docs/manuals/release-compatibility.md` Scenario Sheet.

- (10481) [technical] Auto-confirmed from the design review's autonomous host-guard finding: keep the dashboard `hostGuard`, `loopbackHost`, `localViewer` host classification and dashboard `canonicalLoopback` unchanged; use a dedicated card-listener guard accepting only that entry's exact `<entry.id>.localhost:<listener-port>`. Rejected: widening shared dashboard loopback helpers, which would admit card hostnames to dashboard routes.
- (10482) [technical] Auto-confirmed from the design review's autonomous route/hook finding: extend existing register and beat routes with optional instance IDs, add the ID-scoped unregister action, await the modal in `kind.closing`, and unregister only from an explicit-close `kind.removed` path. Deduplicate repeated `closing` calls and distinguish promote/remount/dispose from explicit close. Rejected: replacing the existing T0 route shapes or awaiting a modal inside synchronous `Card.close()`.
- (10483) [technical] Auto-confirmed from the design review's autonomous runtime-wiring findings and completeness refcount finding: use a wrapper handshake for the actual dashboard origin, validate the exact registered proxy origin in the card, admit iframe-document navigation with the stated fetch metadata, carry the instance ID on wrapper beats, and expire instance leases using the existing `webLiveWindow`. Track legacy no-ID heartbeat timestamps separately from wrapper frame() stamps and per-instance leases; update legacy activity only on actual ID-less beats or legacy loads. A new ID-aware wrapper load must never create a legacy lease. A live legacy no-ID heartbeat retains the listener; unknown/id-less unregister must not release another lease. Diagnose missing inner-frame readiness separately from wrapper load. Rejected: one baked-in dashboard hostname, trusting arbitrary proxy origins, permanent crashed-tab references, and wrapper-load-only resolver diagnostics.

- (10476) [policy] Confirmed by lead under the active static-site-card-mount rubber-stamp: refuse credential-ancestor mounts lexically and after symlink resolution at registration AND apply the full credential deny set on every served file. Retain dot-path refusal and bypass only git check-ignore. Rejected: ancestor-only, per-file-only, or lifting dot-path refusal.
- (10477) [policy] Confirmed by Owner quote "10477,10479=a" and the lead's exact contract: use authenticated exact-origin registration before iframe navigation. Only the main dashboard WebContents with its sender frame on the pinned daemon origin may invoke admission/revocation IPC under webcard-subframe.v1; refuse subframes and other senders. Before resolving admission IPC, Electron main verifies (id, origin) is active directly with the pinned daemon's authenticated registration-lookup endpoint over its trusted loopback connection. Keep verified { id, origin, expiresAt } entries in RAM only, with bounded webLiveWindow-aligned TTL and re-verification on active leases; after explicit unregister/close, query the authenticated daemon lookup and revoke the shared (id, origin) only when no active target remains; immediately clear the map on window close or daemon reconnect/restart. Navigation hooks synchronously consult this map and fail closed on absent/expired/revoked/unverified entries. Rejected: syntactic loopback or 24-hex-host pattern admission.
- (10478) [policy] Confirmed by lead under the active rubber-stamp: close confirmation and immediate explicit-close unregister apply to ALL static webcards, in-root and outside-root. Dev-server proxy cards are unchanged; global web panels remain URL-only and have no global-static teardown path. Rejected: outside-static-only teardown, static-plus-dev teardown, and global static-path persistence.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/dashboard-style.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`)
- **Security invariants:**
  - Never send dashboard localhost/LAN cookies to outside-root static web cards (`http://<id>.localhost:<port>` only).
  - Never expose outside-root static webcard registration, serving, or absolute filesystem paths to remote LAN/PWA viewers (`localViewer && sameOrigin && d.fileViewer(r).owner`).
  - Never allow volume roots, `$HOME` root, or `wssensitive` credential directories (including daemon auth caches under `~/.cache/ws@*`) to be mounted as static-site web cards, lexically or via symlink.
  - Never widen Electron main-window, popup, `<webview>`, or non-loopback `WebContentsView` navigation rules.
  - Refuse credential ancestors and dot paths; enforce full per-file denial. Electron subframe admission requires the pinned-dashboard sender and daemon-verified exact-origin RAM map; never use a host/port pattern.
  - Close modal/unregister is static-only; global web persistence remains URL-only.
- **Platform & test hygiene:**
  - Follow `rule.no-windowed-electron-on-home-mac`: run real-Electron acceptance on the ThinkPad Windows host (never launch windowed Electron on Home Mac).
  - Browser resolver caveat: Chromium (Electron, Chrome, Edge) and Firefox resolve `*.localhost` natively (RFC 6761); Safari/WebKit depends on OS resolution — verify at runtime and display a clear actionable fallback/hint if `<id>.localhost` fails to resolve in Safari.
  - Follow `ai-docs/manuals/testing.md` and `ai-docs/manuals/frontend-authoring.md` unified wait criteria (no raw sleeps or new ratchet baselines).
  - Update `ai-docs/manuals/release-compatibility.md` Scenario Sheet for the new Electron capability and webcard unregister/instance-ID surfaces.

## Agreed Contracts & Interfaces

### 1. Origin & HTTP Route Contract (`/s/<rid>/web...`)

```text
Outside-root static webcard frame origin:
  http://<entry.id>.localhost:<listener-port>/...
In-root & dev-server webcard frame origin:
  unchanged (viewer loopback host + proxy port)

Existing T0 endpoints extended additively:
  POST /s/<rid>/web
    Request: existing fields + optional card_instance_id
    Response: existing fields + optional card_instance_id, origin_host, origin
              origin is the full bound scheme/host/port for EVERY proxy kind
  POST /s/<rid>/web/<id>/beat
    Request: optional card_instance_id carried by the wrapper
New endpoint:
  POST /s/<rid>/web/<id>/unregister
    Request: { card_instance_id: string }
    Gate: localViewer + sameOrigin, plus owner-only restrictions for outside targets
    Behavior: remove only that active instance lease; when no active instance or
              live legacy no-ID heartbeat remains, remove byKey/byID and closeListener
```

Dashboard host classification stays unchanged. Each isolated listener accepts only its own exact entry hostname and port. Close/unregister applies to all static targets only, in-root and outside-root (10478); dev proxies and global URL panels retain current behavior. Before setting wrapper src, admit the full origin through authenticated IPC; if the wrapper recreates a listener on a different port, re-admit that exact origin and await success before inner-frame navigation. The authenticated daemon lookup uses Electron main's trusted bearer connection; mark the route loopback-only in accessExempt and deny it in isDaemonCurlForbiddenPath. Instance leases expire under the existing `webLiveWindow`; stale or unknown unregister requests cannot release other cards.

### 2. Sensitive-Directory Refusal Boundary (Outside Static Mount)

```text
Unconditionally refused even for local owner (lexical + post-symlink resolution):
  - Any ancestor of a sensitive credential subtree (e.g. ~/.config, ~/.cache, /Users)
  - Volume / drive roots (/, C:\, etc.)
  - $HOME root itself
  - wssensitive credential dirs (~/.ssh, ~/.aws, ~/.config/gh, ~/.gnupg, ~/.netrc,
    credential files, ~/.cache/<ws-cache>/dashboard, ~/.cache/<ws-cache>/auth)
Permitted for local owner (outside refused set, symlink-contained per request):
  - Arbitrary outside subdirectories (e.g. ~/Downloads/my-site, ~/Desktop/demo)
  - Git-ignored build folders (dist/, build/) both inside workspace and outside root
Outside registration accepts directory paths only; refuse outside file paths without widening to their parent.
Serving: apply the full deny set and retain dot-path refusal for every file; bypass only git-ignore.
```

### 3. Electron Shell Capabilities & IPC (T0/T1 Feature-Detected)

```text
New shell capabilities (registered across ipc-channels.cjs, main-policy.cjs, preload.cjs, dashboard-desktop-caps.js):
  - folder-picker.v1: native directory dialog via showOpenDialog({ properties: ['openDirectory'] })
      -> returns { canceled: boolean, path?: string }
  - webcard-subframe.v1: allows registered webcard proxy origins (http://<id>.localhost:<port> and
      loopback webcard proxy ports) in will-frame-navigate & will-redirect for SUBFRAMES ONLY

Reused shell capability:
  - folder-drop.v1 (window.werkschaftFolderDrop.pathFor(file)) for dragging a folder onto a webcard
```

Admission IPC: main dashboard WebContents only; sender frame must match pinned daemon origin. Main verifies the active exact (id, origin) with the authenticated pinned-daemon lookup before resolving admission and before renderer navigation. Store only verified RAM entries with webLiveWindow-aligned TTL; refresh with verification, and after close/unregister consult the daemon lookup: retain the shared origin while another lease keeps the target active, otherwise revoke immediately. Window close and daemon reconnect/restart clear the map unconditionally. Hooks synchronously consult the map and fail closed. A failed admission must not navigate the iframe.

### 4. Client Lifecycle Hook Contract

```text
Explicit user close, for any in-root or outside-root static webcard:
  1. kind.closing awaits the close confirmation; deduplicate repeated calls.
  2. After confirmation, kind.removed sends the ID-scoped unregister.
  3. The synchronous Card.close() completes normal removal.

Non-terminal teardown (reload, pagehide, SPA navigation, unmount/dispose)
and programmatic transfers such as promote-to-global:
  - MUST NOT unregister or display the explicit-close modal.
  - card.disposed and !unloading alone are not proof of explicit user close.
```

The wrapper handshake binds the actual dashboard origin to a supported dashboard loopback host on the daemon port; the isolated page must not derive that origin from its own hostname. Validate frame messages against the exact registration `origin_host` and port. With the existing no-referrer policy, permit the inner iframe document navigation with `Sec-Fetch-Dest: iframe` and `Sec-Fetch-Mode: navigate`, retaining frame-ancestors enforcement and refusing foreign cross-site fetch/XHR. A missing inner `ready` signal must produce a resolver/older-shell diagnostic even when the wrapper itself loaded.

## Verified Source Facts

- Registration and heartbeat currently use `POST /s/<rid>/web` and `POST /s/<rid>/web/<id>/beat`; there is no unregister action or instance ID. The proposed additive routes below require explicit dispatch alongside these existing routes. Evidence: agents-plugin-tool/internal/wsdashboard/webcard_routes.go#L94-L118, agents-plugin-tool/internal/wsdashboard/webcard_routes.go#L144-L180, agents-plugin-tool/internal/wsdashboard/assets/webframe.js#L28-L31.
- `registerDir` confines paths to the session project; `webCardDenied` combines dot-path refusal with git-ignore checks and is also called by per-file serving. Evidence: agents-plugin-tool/internal/wsdashboard/webcard_proxy.go#L365-L424, agents-plugin-tool/internal/wsdashboard/webcard_proxy.go#L889-L889, agents-plugin-tool/internal/wsdashboard/webcard_proxy.go#L991-L1011.
- `hostGuard` is shared by the dashboard and card listeners. The dashboard applies it only outside LAN mode; card listeners bind loopback. Evidence: agents-plugin-tool/internal/wsdashboard/daemon_http.go#L183-L187, agents-plugin-tool/internal/wsdashboard/daemon_http.go#L247-L277, agents-plugin-tool/internal/wsdashboard/webcard_proxy.go#L490-L505.
- `wssensitive.HomeRelative` already includes `.gnupg`; dynamic cache locations, provider slots, lexical/symlink checks and identity checks are implemented in the dashboard deny set. The owner-specific deny set is empty. Evidence: agents-plugin-tool/internal/wssensitive/paths.go#L10-L19, agents-plugin-tool/internal/wsdashboard/fs_denied.go#L55-L110, agents-plugin-tool/internal/wsdashboard/fs_denied.go#L250-L365, agents-plugin-tool/internal/wsdashboard/fs_local.go#L29-L50.
- `Card.close()` invokes the kind's `removed` and `close` hooks; close buttons consult `closing` first. Global disposal also marks cards disposed during non-close teardown, and the current global web kind accepts URL targets only. Evidence: agents-plugin-tool/internal/wsdashboard/assets/cards-unit.js#L553-L561, agents-plugin-tool/internal/wsdashboard/assets/cards-unit.js#L657-L676, agents-plugin-tool/internal/wsdashboard/assets/cards-gallery-global-panels.js#L551-L563, agents-plugin-tool/internal/wsdashboard/assets/webcard.js#L531-L545, agents-plugin-tool/internal/wsdashboard/assets/webcard.js#L655-L665, agents-plugin-tool/internal/wsdashboard/global_panels.go#L632-L637.
- Electron's current `frameAllowed` admits the dashboard origin and blank/srcdoc frames. The dashboard channel/global mirrors are tested in `preload.test.cjs`; `local-pages.test.cjs` covers local-page channels. Evidence: agents-plugin-tool/desktop/electron/navigation.cjs#L86-L90, agents-plugin-tool/desktop/electron/main.cjs#L409-L418, agents-plugin-tool/desktop/test/preload.test.cjs#L115-L149, agents-plugin-tool/desktop/test/local-pages.test.cjs#L252-L252.
- Existing verification seams include `webcard_proxy_test.go`, `webcard_routes_test.go`, `desktop/test/navigation.test.cjs` and `desktop/test/preload.test.cjs`. Commands are declared in `agents-plugin-tool/desktop/package.json` and `agents-plugin-tool/frontend/package.json`; targeted Go tests run from `agents-plugin-tool/`. These are source facts, not completed verification.

## Prior Decisions

- 261225-feat-live-source-git-state-conflict-guard (2026-12-25, commit): "Hold errors are NOT recorded via recordLiveBuildError: a hold is not a compile failure" — bearing: constrains
- 261207-feat-runtime-live-dev-source-swap-and-ems-recovery (2026-12-07, commit): "Thread one captured snapshot through each asset build rather than reloading the process switch in nested helpers." — bearing: constrains
- 45737b49f03e (2026-11-28, commit): "Adds ws_dashboard_screenshot_render to webcard_proxy.go dashboardCookies alongside localhostCookieName and lanTokenCookie" — bearing: constrains
- 261116-feat-ws-dashboard-localhost-token (2026-11-17, commit): "Keep the overall T1 patch posture: old machine callers retain their existing handler checks" — bearing: constrains
- 261113-feat-ws-dashboard-browser-pane (2026-11-13, commit): "Registration starts the listener eagerly (the first web card is the lazy trigger), so a cap or bind refusal reaches the card as a JSON error" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/webcard_proxy.go; agents-plugin-tool/desktop/electron/navigation.cjs; agents-plugin-tool/internal/wsdashboard/assets/webcard.js |
| scope.surface | cross-module | Dashboard webcard HTTP routes, Electron IPC and shell capabilities, browser frame origin contract |
| scope.new_public_symbol | yes | Proposed web unregister route and folder-picker.v1 and webcard-subframe.v1 capabilities |
| scope.new_type_contract | yes | Proposed card_instance_id register/heartbeat/unregister fields and directory picker IPC result |
| scope.test_surface | existing | webcard_proxy_test.go; webcard_routes_test.go; desktop/test/navigation.test.cjs; desktop/test/main.test.cjs; desktop/test/preload.test.cjs |
| complexity.reuse_points | confirmed | webRegistry.closeListener and forget; wssensitive.HomeRelative; fileViewer; werkschaftFolderDrop.pathFor; Card closing/removed hooks |
| complexity.side_effect_risk | high | Phase 1 changes listener lifecycle, filesystem authorization, iframe origins and Electron subframe admission |
| risk.correctness | high | Per-file symlink containment and per-instance teardown must survive reload, crash and multiple tabs |
| risk.fit | moderate | Changes span existing dashboard webcards and Electron shell capability mirrors |
| risk.test | high | Requires browser frame/cookie checks and native Electron acceptance on ThinkPad Windows |
| risk.security_or_contract | high | Cookie isolation, sensitive filesystem subtree access, owner-only registration and T0/T1 shell/HTTP compatibility |

## Phases

### Phase 1: Cookie-Free `<id>.localhost` Static Webcard, Sensitive-Dir Guard, Electron Subframe/Folder Picker, and Immediate Close Teardown

1. **Go backend (`internal/wsdashboard/`):**
   - Extend static-site webcard registration (`webcard_proxy.go`, `webcard_routes.go`) to accept outside-root directories and git-ignored build folders (`dist/`, `build/`) for verified local owners (`localViewer && sameOrigin && d.fileViewer(r).owner`), using an absolute registry key variant for outside dirs and bypassing only the git-ignore component of `webCardDenied` at registration and per-file serving, retaining dot-path refusal while retaining per-request symlink containment.
   - Enforce the unconditional sensitive-directory and volume/`$HOME`-root blocklist (lexical and post-symlink) for outside static mounts; refuse credential ancestors in both lexical/resolved forms, apply full per-file deny checks, preserve dot-path refusal and bypass only git-ignore (10476).
   - Serve outside-root static web cards on `http://<id>.localhost:<port>` while keeping in-root and dev-server cards on the current loopback host; keep shared dashboard `hostGuard`, `loopbackHost` and `canonicalLoopback` unchanged; add the exact-entry listener guard, update `webOwnOrigin`/`webForeign`, and bind `webinject` to the wrapper-provided dashboard origin. Keep existing static-card CSP (`frame-ancestors`, CDN/external egress allowed per `(10464)=a`).
   - Add per-card `card_instance_id` refcounting across `register`, `beat`, and new `POST /s/<rid>/web/<id>/unregister`, separate real legacy no-ID timestamps from ID-aware frame loads, expire per-instance beats under `webLiveWindow`, retain live legacy no-ID heartbeats, and immediately delete `byKey`/`byID` and close the listener only when no active lease remains.
2. **Electron shell (`agents-plugin-tool/desktop/electron/` & `desktop/test/`):**
   - Widen `will-frame-navigate` and `will-redirect` in `navigation.cjs` / `main.cjs` for subframes only to permit registered webcard proxy origins (`http://<id>.localhost:<port>` and loopback proxy ports), preserving main-window/popup/`<webview>`/`WebContentsView` locks; implement the exact authenticated registration lookup/IPC/map contract in (10477), synchronized before setting iframe src.
   - Return full bound proxy origins for every target kind, implement authenticated bearer lookup with loopback accessExempt and daemon.curl refusal, and await admission before wrapper navigation. Re-admit changed ports before inner navigation; post-unregister lookup preserves admissions still active for another card.
   - Implement native directory picker IPC (`showOpenDialog({ properties: ['openDirectory'] })`) and advertise both new capabilities in `ipc-channels.cjs`, `main-policy.cjs`, `preload.cjs`, and `dashboard-desktop-caps.js`; update `desktop/test/navigation.test.cjs`, `main.test.cjs`, `preload.test.cjs`, and applicable `local-pages.test.cjs`.
3. **Dashboard frontend (`internal/wsdashboard/assets/` & `frontend/`):**
   - Add folder picker trigger (feature-detected in Electron) and drag-and-drop folder mounting (`werkschaftFolderDrop.pathFor`) onto webcard UI, opening immediately with NO open confirmation modal (`(7761)=a`); retain direct path input for non-Electron local browsers and older shells; surface a clear hint if an older shell lacks subframe support or if Safari fails to resolve `<id>.localhost`.
   - Refuse outside file-path registration and hide/refuse the outside single-file preview Open in Web Card affordance; do not convert it into a parent-directory mount.
   - Validate `frame.proxy` using the exact registered isolated origin; carry `card_instance_id` from registration through wrapper beats. Wire the deduplicated modal through `kind.closing` and ID-scoped unregister through explicit-close `kind.removed` for all in-root/outside-root static cards only (10478), leaving dev proxy/global URL behavior unchanged. Never unregister on reload/pagehide/unmount/dispose or programmatic transfers. Distinguish wrapper load from inner readiness for Safari and older-shell diagnostics.
4. **Compatibility & Verification:**
   - Add Scenario Sheet rows for additive lookup/IPC/capability and static-only lifecycle changes to `ai-docs/manuals/release-compatibility.md`.
   - Go unit/integration tests covering: cookie-free `<id>.localhost:<port>` host isolation and `webForeign` wrapper-navigation vs cross-site fetch refusal; `dist/`/`build/` and outside-root serving; symlink escape and volume/`$HOME`/`wssensitive` blocklist refusal (even for local owner); remote LAN/PWA refusal; per-card lease teardown vs reload/multi-tab/legacy-heartbeat retention, stale-instance expiry and unknown unregister; shared dashboard host rejection versus exact-entry card Host acceptance; lexical/resolved credential-ancestor refusal plus per-file denied descendants and dot files.
   - Electron unit tests (`navigation.test.cjs`, `main.test.cjs`, `preload.test.cjs`, applicable `local-pages.test.cjs`), frontend unit/browser tests, AND real-Electron acceptance on the ThinkPad Windows host verifying loopback + `<id>.localhost:<port>` webcard iframe rendering, native folder picker, and immediate listener teardown on confirmed static close. Verify in-root and outside static targets, dev/global URL non-interference, unauthorized IPC senders, mismatched/unregistered origins, verification failure, TTL expiry, explicit revoke and daemon reconnect/restart; navigation must remain blocked until authenticated admission succeeds. Cover every proxy kind, port rebind/readmission, same-origin surviving-card navigation after another card closes, new-frame vs genuine legacy heartbeat retention, outside file-path refusal and its preview-button behavior.

### Result (849289cbe7) - 2026-12-30

- Local owners can mount static directories and ignored build outputs. Outside files never widen to parent directories. Outside mounts use an exact per-target `<id>.localhost` listener, an owner check, and lexical and resolved path checks. In-root static pages and development servers keep their loopback host.
- Electron verifies the exact origin and registration through the pinned daemon before admitting subframes. Dashboard cards support the native folder picker and folder drops. A confirmed static close releases the card's own instance. The last active lease closes the listener, while cancellation, remount and shared use preserve it. Scenario Sheet row 151 covers the T0 additions and T1 fallback, leaving 152 for the sibling ticket.
- WSL targeted dashboard `-race` passed 230 cases including subtests and locale checks passed 62. The Mac dashboard browser-tag run passed 233 cases with one Windows-only skip. Windows static and Go wait guards passed, as did the frontend source and JS wait guards. Typecheck, 109 frontend bundles, package generation and its check passed. Frontend unit tests passed 5,827 cases, Node suites passed 6,000 with three Chromium-only skips, and the desktop suite passed 1,666 with 15 Windows-only skips.
- Mac chrome-headless-shell passed 12 checks, including positive cookie controls, outside document and asset isolation, shared listener survival, final connection refusal and restart. ThinkPad Windows ran the real Electron 45.3.2 native picker fixture in session 1 at `3816aece9a` with both executable hashes and the archive commit verified. The fixture tested trusted clicks, loopback and isolated frames, cookies, sender denial, exact registration, shared revocation, reset and listener refusal. Native and scheduled task exit codes were 0. All host staging, test processes and the task were removed. A temporary observer had identified an accidental second lease from the unauthorized dashboard window. The repaired fixture uses a separate same-origin document and waits for a completed revoke before attempting readmission.
- The native run preceded the preview-only repair at `849289cbe7`. The preview action now checks the selected file's complete path when Files is rooted above the project. Outside regular files stay blocked. The focused preview test covers POSIX and Windows paths, sibling directories, and retained buttons. The assembled script, dashboard browser-tag suite, wait guards, frontend contracts, package asset check and 12 headless checks passed again after the repair.
- Full independent correctness, fit, test and performance reviews at large covered `e63e6e360d..3816aece9a` and the repair `3816aece9a..849289cbe7`. Round 2 closed the preview finding. Minor observations covered an unused helper, duplicated origin formatting and repeated resolution of shared credential prefixes within a request.
- A drop entirely inside a third-party iframe cannot reach card controls. If the unregister request fails, the card stops sending heartbeats. The server removes the expired lease at the next one-minute sweep after three minutes of inactivity.
