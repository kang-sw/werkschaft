---
title: "로컬 개발 디렉터리 기반 ws-ext/v1 확장 등록 및 신뢰 동의 흐름"
related:
  261127-feat-ws-plugin-marketplace-python-ipc: provides ws-extension-marketplace/v1 installer, trust_consent semantics, ws-ext/v1 supervisor, and Extensions settings UI
  261127-feat-ws-pluggable-chat-mail-client: chat/mail domain consumer whose adapter developers iterate locally over ws-ext/v1
  261201-feat-ws-ext-chat-mcp-integration: agent MCP consumer layered over ws-ext/v1 adapters
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 6cf6f72f5804abc0
sage-review-design-reviewed: 6cf6f72f5804abc0
completed: 2026-12-03
---

# Sanctioned Local-Directory Dev-Mode `ws-ext/v1` Extension Registration

## Background

Developers building private, in-house, or pre-release `ws-ext/v1` adapters currently have no sanctioned local iteration workflow:

1. Remote marketplace sources in `dashboard.extension_sources` (`agents-plugin-tool/internal/wsdashboard/extension_pack_sources.go:80-172`, `extension_pack_fetch.go:264-302`) intentionally accept only `https://` (git/zip) and `ssh://` (git) URLs and enforce `-c protocol.file.allow=never`.
2. Hand-placed directories under `<config-home>/extensions/<id>/` are scanned by `ExtensionStore.scanLocked` (`extension_pack_install.go:399-484`) without a `.ws-install.json` trust receipt, so `ToExtensionPluginSpec` (`extension_host_bridge.go:12-33`) sets `TrustConsentValid: false` and `buildAdapterCommand` (`internal/wsext/launch.go:212-213`) refuses launch with `ErrTrustConsentRequired`.

Weakening remote marketplace fetch rules (`file://` or weakening `protocol.file.allow=never`) would create an unacceptable security regression on remote sources. Instead, adapter developers need a separate, explicit, local-only dev-mode registration flow in Dashboard Settings → Extensions that enforces the same manifest validation and explicit owner trust-consent semantics without requiring remote Git hosting, Windows symlinks, or manual file copying on every edit.

## Decisions

- **Keep remote `dashboard.extension_sources` strict; add a dedicated local-directory dev registration flow — owner-confirmed `(85)=a`:**
  - **Chosen:** Leave `parseExtensionSource` (`extension_pack_sources.go:80-172`) and `cloneGitSource` (`extension_pack_fetch.go:264-302`) strictly restricted to `https://` and `ssh://` with `protocol.file.allow=never` and `protocol.http.allow=never`. Introduce a separate local-directory dev registration surface in Dashboard Settings → Extensions backed by loopback same-origin POST endpoints (`/api/extensions/local/inspect`, `/api/extensions/local/register`, `/api/extensions/local/unregister`).
  - **Rejected:** Allowing `file://` or bare local paths in `dashboard.extension_sources` (weakens remote SSRF/fetch hardening and leaks machine-local paths into portable config); bypassing `ErrTrustConsentRequired` for hand-placed directories under `<config-home>/extensions/<id>/` (allows silent code execution without explicit owner approval).

- **Live in-place directory reference via `<config-home>/extensions-local.json` — derived from `(85)=a`, Windows safety, `performance.md`, and T0 compatibility:**
  - **Chosen:** Persist local-dev registrations in a dedicated sibling metadata registry file `<config-home>/extensions-local.json` (`schema_version: 1`, raw-preserving unknown-member retention, atomic replace via `wsstate.AtomicReplaceFile`, write refusal when `schema_version > 1`, memory-cached reads matching `wsext.StateStore` in `internal/wsext/state.go:239-323`). Each entry records `{id, source_dir, registered_at, trust_consent}` and launches the adapter directly with `cmd.Dir = source_dir`. Never create OS symlinks or NTFS junctions, never copy the working tree into `<config-home>/extensions/`, and never write `.ws-install.json` inside the developer's `source_dir` (keeping their Git working tree clean).
  - **Rejected:**
    - *Copy-on-register with manual resync into `<config-home>/extensions/<id>/`*: breaks live edit-and-restart iteration, triggers repeated whole-tree writes and Windows AV scans (`performance.md`), and does not natively reflect on-disk `ws-extension.json` edits.
    - *OS symlinks / NTFS junctions under `<config-home>/extensions/<id>`*: requires Developer Mode or elevated privileges on Windows, and existing `scanLocked` (`extension_pack_install.go:433-436`) explicitly rejects symlinks/reparse points.
    - *Receipt-only stub directories under `<config-home>/extensions/<id>/.ws-install.json`*: an older binary's `scanLocked` (`extension_pack_install.go:459-475`) errors on missing `ws-extension.json`, records `scan_errors`, consumes the `extensionMaxInstalled` (32) cap, and its `Uninstall` deletes directories under `extensions/`.

- **Schema & safety validation parity without full-tree walk — technical:**
  - **Chosen:** Validate the registered `source_dir` with canonical absolute-path checks (UTF-8, `<= 4096` bytes, no NUL/control characters, `filepath.IsAbs`, refuse URL schemes and Windows UNC paths `\\server\share` / `//server/share`, resolve canonical real directory via `filepath.EvalSymlinks` so the consent prompt always displays the true target directory, refuse paths inside `<config-home>/extensions` or `<config-home>/.extension-staging`). Open `source_dir` through pinned directory handles (`openCompanionPackEntry`), read `ws-extension.json` bounded to `extensionManifestCap` (256 KiB, rejecting symlinks/irregular files), validate with `validateExtensionManifest(raw, expectedID, nil)` (`extension_pack_schema.go:267-369`), and verify regular-file existence via segment-by-segment pinned opens strictly inside `source_dir` for `entrypoint` (`runtime: "python"`), slash-containing `command[0]` (`runtime: "exec"`), and each `ui_panels[*].entry`.
  - **Rejected:** Running `extractExtensionDirTree` (`extension_marketplace_policy.go:237-393`) over the entire local repo (chokes on `.git/`, `.venv/` symlinks, `node_modules/`, 1024-entry and 32 MiB caps, and triggers hundreds of unnecessary AV file touches per `performance.md`).

- **Explicit two-step owner trust consent and live pre-launch re-validation — owner-confirmed `(85)=a`:**
  - **Chosen:**
    1. Registration is two-step: `POST /api/extensions/local/inspect` validates the directory/manifest with zero writes and returns the canonical `path`, parsed `manifest`, and `manifest_sha256`; the UI renders the exact same explicit trust-consent confirmation dialog (`ext-consent`, showing `id`, canonical local `path`, `runtime`, and `entrypoint` or `command`); confirming sends `POST /api/extensions/local/register` with `trust_consent: true` and required non-empty 64-hex `expected_manifest_sha256` (refusing `trust_consent != true` or missing/malformed `expected_manifest_sha256` with `400`, and refusing a TOCTOU manifest hash mismatch with `409`).
    2. `wsext.SupervisorOptions` gains an optional `BeforeStart func(spec PluginSpec) (PluginSpec, error)` hook (nil-safe; performs zero disk I/O for marketplace extensions) and a new sentinel error `wsext.ErrPluginSpecInvalid`. In `pluginRunner.startAndInitialize`, `BeforeStart` runs outside `r.mu`; its returned spec is written back to `r.spec` only under `r.mu` when `!r.uninstalled && r.stopEpoch == startEpoch` (preventing an in-flight start from overwriting a newer `OnUpgrade` spec, matching commit `9f38e0ac` and `internal/wsext/supervisor.go:319-343,921-926`). For local-dev extensions, before every launch (daemon startup, `Enable`, `Restart`, `TestConnection`, on-demand `Call`, crash restart), the host re-reads `ws-extension.json` via pinned open from `source_dir`, re-validates the manifest and referenced files, and checks `extensionConsentMatches(reg.TrustConsent, liveManifest)` (`extension_pack_install.go:141-145`):
       - If `source_dir` is missing or `ws-extension.json`/referenced files fail validation, `BeforeStart` returns a wrapped `wsext.ErrPluginSpecInvalid`; `recordStartFailure` (`internal/wsext/supervisor.go:1599-1620`) treats `ErrPluginSpecInvalid` alongside `ErrTrustConsentRequired` as non-crashing (records `status: "error"` with the concrete validation message and skips crash-backoff retry loops, avoiding misleading `manual_restart_required` states while editing).
       - If `runtime`, `entrypoint`, or `command` changed on disk, `TrustConsentValid` is set to `false`, `buildAdapterCommand` (`internal/wsext/launch.go:212-213`) returns `ErrTrustConsentRequired`, and `recordStartFailure` records `status: "error"` without crash-backoff retry loops.
    3. Non-execution manifest edits (`version`, `description`, `config_schema`, `run_mode`, `webhook_ingress`, `ui_panels`) take effect on the next `Restart` / `Enable` / overview refresh without requiring re-consent; `handleExtensionRestart` also revokes active UI panel capability tokens (`d.extPanels.revokePlugin(id)`) for local-dev extensions so edited panel HTML/JS reloads cleanly. In `handleExtensionEnable` (`extension_routes.go:453-490`), when `enabled == true` for a local-dev extension, pre-validate live manifest and consent **before** calling `SetEnabled(id, true)` so consent drift (`403`) or invalid local source (`400`) fails immediately without persisting `enabled=true`, while valid enables preserve `SetEnabled`'s existing async `200` behavior.
    4. When `!item.trust_valid` on a valid local-dev extension, the extension card surfaces a warning banner and a **"Review & re-approve"** button that calls `POST /api/extensions/local/inspect` on `item.local_dir` (fetching fresh live `manifest` and `manifest_sha256`), opens the same `ext-consent` dialog, and re-grants consent via `POST /api/extensions/local/register` with `expected_manifest_sha256` while preserving `instance_id`, non-secret `config`, and `wscred` secrets (`OnUpgrade`).
  - **Rejected:** Making `expected_manifest_sha256` optional on `POST /api/extensions/local/register` (allows bypassing the two-step inspect check and weakens TOCTOU protection); letting missing/invalid local manifests enter crash-backoff retry loops (produces misleading "stopped after N crashes" errors during normal local editing); caching `PluginSpec` forever until daemon restart (fails to detect on-disk `runtime`/`entrypoint`/`command` edits or pick up edited `config_schema`/`ui_panels`); background filesystem watchers (`fsnotify` adds idle resource usage and Windows directory handle locks).

- **Unregister safety invariant & fail-closed duplicate-ID precedence — owner-confirmed `(85)=a`:**
  - **Chosen:**
    - **Scan-time duplicate-ID precedence (fail-closed):** If the same case-folded ID exists both as a directory under `<config-home>/extensions/` and as an entry in `extensions-local.json` (for example, after a user hand-copies a folder into `extensions/`, or after downgrading to an older daemon that installs a marketplace extension with the same ID and then re-upgrading), the directory under `<config-home>/extensions/` is authoritative for `extensionScanResult.Installed`, supervisor registration (`openExtensions`), `findInstalledExtension`, `ReadPanelFile`, `extensions-state.json`, and `wscred`. `scanLocked` places colliding `extensions-local.json` entries in a separate `extensionScanResult.ShadowedLocal` slice (never registered with the supervisor), and `buildExtensionsOverview` appends them as degraded local-dev cards (`local_dev: true`, `local_dir`, `local_error` explaining the collision, `trust_valid: false`, `enabled: false`, Enable/Run Mode/Test/Restart disabled, Unregister enabled).
    - **Dedicated local unregister route & zero source deletion:** Add `POST /api/extensions/local/unregister` (`{ "id": "<id>" }`) backed by `ExtensionStore.UnregisterLocal(opts, id)` — called by all local-dev UI cards:
      - Removes **only** the entry from `extensions-local.json` and **never** calls `os.RemoveAll`, `removeTree`, or `renameFile` on `source_dir` or `<config-home>/extensions/`.
      - When the local-dev entry is **shadowed** by an authoritative directory under `<config-home>/extensions/`, `UnregisterLocal` removes **only** the `extensions-local.json` row and leaves the authoritative extension's directory, running subprocess, panels, `extensions-state.json`, and `wscred` secrets completely untouched.
      - When **not shadowed**, `handleExtensionLocalUnregister` stops any running subprocess, revokes panels, removes the `extensions-local.json` row, clears `extensions-state.json` and `wscred`, forgets the chat plugin, and runs `d.extSupervisor.OnUninstall` (clearing blobs, cache, ephemeral state).
      - Succeeds even if `source_dir` was already deleted/moved on disk or `ws-extension.json` is currently malformed; `GET /api/extensions` still renders such entries with `local_dev: true`, `trust_valid: false`, and `local_error` so orphaned registrations are never stuck.
    - **Existing `POST /api/extensions/{id}/uninstall` (`ExtensionStore.Uninstall`, `extension_pack_install.go:888-932`):** Targets `<config-home>/extensions/<id>` when that directory exists (preserving marketplace uninstall semantics even in a duplicate-ID collision), and delegates to safe unshadowed `UnregisterLocal` (never touching `source_dir`) when the ID exists only in `extensions-local.json`.
    - **Write-time collision & cap guards:** Enforce combined `extensionMaxInstalled` (32) limit and case-folded ID uniqueness across both `<config-home>/extensions/` and `extensions-local.json`: registering a local-dev ID that collides with an existing marketplace or hand-placed directory under `<config-home>/extensions/` returns `409 Conflict`, and marketplace `Install` (`preparePlanEntry`) refuses an ID currently registered as local-dev. Re-registering the same local-dev ID updates its registration/consent in place (preserving `instance_id`, `config`, and `wscred` secrets).
  - **Rejected:** Sharing `<config-home>/extensions/<id>` deletion paths for local-dev entries (creates catastrophic data-loss risk for the user's source repo); letting `Uninstall` check `extensions-local.json` before `<config-home>/extensions/` when both exist (could wipe shared `extensions-state.json` and `wscred` secrets belonging to the marketplace extension); hiding broken or shadowed local-dev entries from `GET /api/extensions` (traps orphaned entries in `extensions-local.json`).

- **Explicit path text input in Settings UI (no Electron native folder-picker bridge in this ticket) — technical:**
  - **Chosen:** Provide a clean text input (`type="text"`) in the Settings → Extensions Local Development card where the owner pastes or types an explicit local directory path, working identically across web browsers and the Electron desktop shell without changing `desktop/electron/preload.cjs` or desktop packaging.
  - **Rejected:** Coupling this ticket to a new Electron `dialog.showOpenDialog` native IPC bridge (widens scope into the desktop shell release surface; can be layered on later as a purely progressive enhancement filling the same input).

- **Compatibility tier — T0 (transparent, patch-safe):**
  - **New file `<config-home>/extensions-local.json`:** The `v0.54.1` tree has neither `ExtensionStore` nor `wsext.StateStore` (search: `git ls-tree -r --name-only v0.54.1 agents-plugin-tool/internal/wsdashboard agents-plugin-tool/internal/wsext` contains neither extension installer nor state store). In the current pre-local-dev tree, `ExtensionStore.scanLocked` reads only `<config-home>/extensions/` (`extension_pack_install.go:214-225,399-484`), and `wsext.StateStore` reads only `<config-home>/extensions-state.json` (`internal/wsext/state.go:20-35`). On downgrade, an older daemon ignores `extensions-local.json`, runs zero local-dev adapters, and leaves every byte untouched; on re-upgrade, non-colliding local-dev registrations are restored intact, and if an older daemon installed a marketplace extension with the same ID while downgraded, scan-time fail-closed precedence keeps the marketplace extension and its credentials authoritative while surfacing the older local-dev entry as a shadowed collision card ready for safe unregister.
  - **Existing `<config-home>/extensions/<id>/.ws-install.json` and `companion_pack_*`:** Unchanged on disk (`extension_pack_install.go:54-65,94-98`).
  - **Existing `<config-home>/extensions-state.json` (`schema_version: 1`):** Local-dev entries use the unchanged `PluginState` shape (`instance_id`, `enabled`, `run_mode`, `config`). Older `StateStore` preserves all entries in `plugins` across writes to other plugins (`internal/wsext/state.go:89-121,150-187,239-323`), and `openExtensions` passes all `stateStore.List()` IDs to `wschat.Register` (`extension_host.go:153-168`), preventing orphan deletion of local-dev chat cache rows on downgrade.
  - **Existing `wscred` (`credentials.json`, `schema_version: 1`):** Uses the unchanged `extensions.plugins.<id>` layout preserved by older writers (`internal/wscred/store.go:262-304`).
  - **Additive HTTP routes & JSON fields:** `/api/extensions/local/inspect`, `/api/extensions/local/register`, `/api/extensions/local/unregister`, and additive `omitempty` fields on `extensionItemView` (`local_dev`, `local_dir`, `local_error`) ship in lockstep with the daemon-embedded dashboard assets; older clients never call the new routes and ignore unknown fields.
  - **Untouched surfaces:** Zero changes to `/mcp` hello, MCP tool schemas, tracker events, `wsconfig` manifests, or `dashboard-settings-catalog.json`.

## API & Storage Contract

### Persistent Registry (`<config-home>/extensions-local.json`)

```json
{
  "schema_version": 1,
  "extensions": {
    "example-local-chat": {
      "id": "example-local-chat",
      "source_dir": "/abs/path/to/example-local-chat",
      "registered_at": "2026-12-03T16:12:00Z",
      "trust_consent": {
        "granted_at": "2026-12-03T16:12:00Z",
        "manifest_sha256": "0123456789abcdef...",
        "runtime": "python",
        "entrypoint": "adapter.py"
      }
    }
  }
}
```

- Unknown top-level and per-entry JSON members are preserved on write (`json.RawMessage` map pattern matching `internal/wsext/state.go:68-187`).
- `schema_version > 1` is refused for write (`ErrNewerSchema`-style error) without overwriting disk.
- Writes use temp-file + `wsstate.AtomicReplaceFile`.

### HTTP Routes (all gated by `companionTrustedPost` — loopback local viewer + same-origin `POST`)

```text
POST /api/extensions/local/inspect
  Req:  { "path": "<absolute local directory path>" }
  200:  {
          "path": "<canonical resolved path>",
          "manifest": { ...ExtensionManifest },
          "manifest_sha256": "<64-hex>",
          "already_registered": false,
          "existing_source_dir": ""
        }
  400:  { "error": "<validation reason>" }          // invalid path, UNC/scheme, missing/invalid ws-extension.json, missing entrypoint/command[0]/panel entry
  409:  { "error": "<collision/cap reason>" }       // collides with marketplace/hand-placed extension ID or 32-extension cap reached

POST /api/extensions/local/register
  Req:  {
          "path": "<absolute local directory path>",
          "trust_consent": true,
          "expected_manifest_sha256": "<required 64-hex from inspect>"
        }
  200:  { "registered": true, "extension": { ...extensionItemView } }
  400:  { "error": "<trust_consent required, missing/malformed expected_manifest_sha256, or validation reason>" }
  409:  { "error": "<collision, cap, or manifest changed since inspect>" }

POST /api/extensions/local/unregister
  Req:  { "id": "<extension id>" }
  200:  { "unregistered": true, "id": "<extension id>" }
  400:  { "error": "<invalid id or body>" }
  404:  { "error": "<local-dev extension not found>" }
  - Removes ONLY the entry in extensions-local.json (NEVER deletes source_dir or <config-home>/extensions/<id>).
  - If shadowed by an authoritative directory under <config-home>/extensions/<id>, leaves that directory, its running subprocess, panels, extensions-state.json, and wscred untouched.
  - If unshadowed, also stops any running subprocess, revokes panels, clears extensions-state.json and wscred, forgets the chat plugin, and runs supervisor OnUninstall.

POST /api/extensions/{id}/uninstall
  - Existing route; if <config-home>/extensions/<id> exists, uninstalls only that directory as before. If the ID exists only in extensions-local.json, delegates to safe unshadowed local unregister (NEVER deletes source_dir).
```

### Additive `extensionItemView` Fields (`GET /api/extensions`)

```go
type extensionItemView struct {
	// ...existing fields unchanged...
	LocalDev   bool   `json:"local_dev,omitempty"`
	LocalDir   string `json:"local_dir,omitempty"`
	LocalError string `json:"local_error,omitempty"`
}
```

- For valid local-dev extensions, `InstalledExtension.Receipt` is synthesized from the registry entry (`Kind: "extension"`, `Source: reg.SourceDir`, `SourceKind: "local_dir"`, `Version: manifest.Version`, `InstalledAt: reg.RegisteredAt`, `TrustConsent: reg.TrustConsent`) so `ToExtensionPluginSpec` (`extension_host_bridge.go:12-33`) applies the exact same `extensionConsentMatches(ext.Receipt.TrustConsent, ext.Manifest)` logic.
- `extensionSameSource` first requires equal `SourceKind`, then accepts `local` origins or equal source strings (`agents-plugin-tool/internal/wsdashboard/extension_pack_install.go#L817-L822`) (`SourceKind: "local_dir"` never matches a marketplace `git`/`zip` source).

### Supervisor Hook & Sentinel Error (`internal/wsext/supervisor.go`)

```go
// ErrPluginSpecInvalid is returned by BeforeStart when a local-dev plugin's
// source directory is missing or its ws-extension.json / referenced files fail
// validation at launch time. recordStartFailure skips crash-backoff loops for it.
var ErrPluginSpecInvalid = errors.New("plugin manifest or source directory is invalid")

type SupervisorOptions struct {
	// ...existing fields unchanged...
	// BeforeStart optionally refreshes and re-validates a plugin's PluginSpec
	// immediately before process launch (used by local-dev extensions to detect
	// on-disk ws-extension.json changes and enforce ErrTrustConsentRequired).
	// Invoked outside r.mu; write-back to r.spec holds r.mu and checks
	// !r.uninstalled && r.stopEpoch == startEpoch.
	// Nil or non-local plugins perform zero extra disk I/O.
	BeforeStart func(spec PluginSpec) (PluginSpec, error)
}
```

## Constraints

- **Shipped surface boundary (`ai-docs/manuals/shipped-surface-boundary.md`):** All UI strings, error messages, API responses, and code comments must remain downstream-generic with zero devenv-only or corporate-internal names/references.
- **Release compatibility (`ai-docs/manuals/release-compatibility.md`):** Maintain strict **T0 (transparent, patch-safe)** compatibility as graded in `## Decisions`. Never write receipt stubs into `<config-home>/extensions/<id>/` or inside the user's `source_dir`.
- **Performance & Windows AV (`ai-docs/manuals/performance.md`):**
  - Classify `extensions-local.json` as Storage Type 2/5 small config metadata held memory-first in `ExtensionStore` (loaded once, reloaded before writes, zero reads on unrelated interactive paths, zero file creation when unused).
  - Never run full directory tree walks over local-dev directories on startup, scan, inspect, or launch; touch only `ws-extension.json` plus referenced `entrypoint`/`command[0]`/`ui_panels` files during inspect/register/pre-launch validation.
  - Zero filesystem watchers or background polling loops.
- **Dashboard visual style (`ai-docs/manuals/dashboard-style.md`):** Style the Local Development registration card, `Local dev` badge, source-path display, re-consent banner/dialog, and Unregister controls strictly using Werkschaft's borderless Material tonal surfaces (`--wb-*` tokens, existing `.ext-card` / `.ext-input` / `.ext-btn` / `.ext-consent` / `.ext-badge` / `.ext-banner` classes, zero `1px` borders).
- **Settings catalog & i18n parity (`ai-docs/manuals/config-settings-ui.md`):** Do not add a new `wsconfig` key; keep all new UI strings in `js.settings.extensions.local.*` (or sibling `js.settings.extensions.*` keys) with full 11-locale parity across all files in `agents-plugin-tool/internal/wsi18n/tables/` (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`).
- **Testing hygiene (`ai-docs/manuals/testing.md`):** Follow event-driven synchronization and `wstestutil` bounded waits in all new Go tests; add zero raw `time.Sleep` or sub-second `time.After` calls so `TestTestwaitRatchet` stays clean.
- **Out of scope:** Weakening remote `dashboard.extension_sources` schemes or git clone flags; Electron native OS folder-picker IPC bridge (`desktop/electron/preload.cjs`); automatic file-watching hot-reload of running adapters; local `.zip` archive import for extensions.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)

## Prior Decisions

- 9f38e0ac (2026-12-01, commit): "Coordinated stop()/OnUpgrade()/OnUninstall() with in-flight startAndInitialize via stopEpoch, uninstalled flag, and startCancel" — bearing: constrains
- 261127-feat-ws-plugin-marketplace-python-ipc (2026-12-02, commit): "Merged all 11 internal/wsi18n/tables/*.json locale files via exact 3-way JSON merge" — bearing: constrains
- 261127-feat-ws-pluggable-chat-mail-client (2026-12-03, Resolution): "All 4 phases ... and Review Sweep 10 Important fixes ... landed and verified on develop" — bearing: supports
- 261201-feat-ws-ext-chat-mcp-integration (2026-12-03, commit): "Promotion order: 261201-feat-ws-ext-chat-mcp-integration (single member; prerequisite 261127-feat-ws-pluggable-chat-mail-client is already in .done/)." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/extension_local_registry.go (planned), extension_pack_install.go, extension_routes.go, extension_panel_routes.go, extension_host.go, assets/dashboard-settings-extensions.js and .css, internal/wsext/supervisor.go, internal/wsi18n/tables/*.json |
| scope.surface | cross-module | Dashboard integration changes wsext.SupervisorOptions and extension management HTTP/JSON contracts |
| scope.new_public_symbol | yes | SupervisorOptions.BeforeStart, wsext.ErrPluginSpecInvalid; ExtensionStore.InspectLocal, RegisterLocal, and UnregisterLocal are planned exported additions |
| scope.new_type_contract | yes | extensions-local.json schema_version 1 and local inspect/register/unregister request/response contracts |
| scope.test_surface | new-files | Planned extension_local_registry_test.go; existing extension_pack_install_test.go, extension_routes_test.go, extension_panel_routes_test.go, frontend-settings-extensions.test.js, extension_settings_browser_test.go and internal/wsext/supervisor_test.go |
| complexity.reuse_points | confirmed | Read validateExtensionManifest (extension_pack_schema.go#L267-L369), extensionConsentMatches (extension_pack_install.go#L141-L145), StateStore raw preservation (internal/wsext/state.go), pinned opens (companion_pack_file_unix.go and companion_pack_file_windows.go), companionTrustedPost, and renderTrustConsentDialog |
| complexity.side_effect_risk | high | Launches live user code and extends uninstall handling adjacent to directory deletion; source trees must survive unregister |
| risk.correctness | high | Live spec refresh must coordinate with start/stop epochs, consent changes, ID collisions, and orphan cleanup |
| risk.fit | moderate | New registry and pre-launch hook span store, supervisor lifecycle, panel serving, and dashboard UI |
| risk.test | high | Requires real subprocess/browser coverage and Windows path/reparse-point escape checks; planned tests have not run |
| risk.security_or_contract | high | Explicit code-execution grants, pinned file access, source-directory preservation, and downgrade retention are required |

## Phases

### Phase 1: Local-Dev Extension Registry, Validation, Launch-Time Consent Re-Validation, and HTTP API

1. **Local-dev registry store (`agents-plugin-tool/internal/wsdashboard/extension_local_registry.go`):**
   - Implement `<config-home>/extensions-local.json` persistence (`schema_version: 1`, raw-preserving decode/encode of unknown top-level and per-entry members, atomic replace via `wsstate.AtomicReplaceFile`, write refusal when `schema_version > 1`, memory-first caching with reload-before-write matching `internal/wsext/state.go`).
   - Implement `normalizeLocalExtensionDir(rawPath string, paths extensionInstallPaths) (string, error)`:
     - Reject empty/non-UTF-8/over-4096-byte/control-char/NUL inputs, relative paths, URL schemes (`file://`, `https://`, etc.), Windows UNC paths (`\\server\share`, `//server/share`), and directories inside `<config-home>/extensions` or `<config-home>/.extension-staging`.
     - Resolve canonical real directory via `filepath.EvalSymlinks` + `filepath.Clean` and verify it exists and is a directory.
   - Implement `inspectLocalExtensionDir(open companionPackOpen, dir, expectedID string)`:
     - Pin `dir` with `open(nil, dir, true)`, read `ws-extension.json` bounded to `extensionManifestCap` (rejecting symlinks/irregular files), compute `manifest_sha256`, run `validateExtensionManifest(raw, expectedID, nil)` (`extension_pack_schema.go:267`).
     - Validate referenced files exist as regular files strictly inside pinned `dir` (walking relative segments with `open(cur, seg, true)` so symlinks/reparse points cannot escape): `manifest.Entrypoint` (`python`), slash-containing `manifest.Command[0]` (`exec`), and every `manifest.UIPanels[i].Entry`.
     - Confirm repos containing `.git/`, `.venv/`, or `node_modules/` alongside valid `ws-extension.json` pass without walking unrelated directories.
   - Add `ExtensionStore.InspectLocal(opts, rawPath)`, `ExtensionStore.RegisterLocal(opts, rawPath, trustConsent, expectedManifestSHA256)`, and `ExtensionStore.UnregisterLocal(opts, id) (shadowed bool, err error)`:
     - Enforce combined `extensionMaxInstalled` (32) cap and case-folded ID uniqueness across `<config-home>/extensions/` and `extensions-local.json` (409 on collision with a marketplace or hand-placed extension; re-registering an existing local-dev ID updates it in place).
     - Refuse `trustConsent == false` with `errExtensionTrustConsentRequired` (`400`) and refuse empty/malformed `expectedManifestSHA256` (`400`) before any write.
     - Refuse `expectedManifestSHA256` mismatch against the live pinned `ws-extension.json` digest with `409 Conflict`.
     - `UnregisterLocal(opts, id)` deletes **only** the matching entry from `extensions-local.json` (never touching `source_dir`, `<config-home>/extensions/`, `extensions-state.json`, or `wscred`) and returns whether a case-folded directory exists under `<config-home>/extensions/` (`shadowed`). Must succeed even when `source_dir` is already missing or invalid.
2. **Unified `ExtensionStore` integration, fail-closed duplicate-ID precedence, panel reads, and safe `Uninstall`:**
   - Update `ExtensionStore.scanLocked` (`extension_pack_install.go:399-484`) to merge local-dev registrations from `extensions-local.json` with fail-closed precedence:
     - Directories under `<config-home>/extensions/` are scanned first and remain authoritative in `extensionScanResult.Installed` (preventing duplicate supervisor registrations or ambiguous `findInstalledExtension` lookups).
     - Any `extensions-local.json` entry whose case-folded ID already exists under `<config-home>/extensions/` is appended to a separate `extensionScanResult.ShadowedLocal` slice (never to `Installed`), carrying `LocalDev: true`, `Dir: reg.SourceDir`, `Receipt: nil`, `Manifest: ExtensionManifest{ID: reg.ID, Name: reg.ID}`, and a collision `LocalError`.
     - Non-colliding valid local-dev entries populate `InstalledExtension` in `Installed` (`Dir: reg.SourceDir`, `LocalDev: true`, synthesized `Receipt` with `SourceKind: "local_dir"` and `TrustConsent: reg.TrustConsent`).
     - Non-colliding local-dev entries with missing `source_dir` or invalid `ws-extension.json` still produce a `LocalDev: true` entry in `Installed` carrying `LocalError` (and fallback `Manifest{ID: reg.ID, Name: reg.ID}`, `Receipt: nil`) so launch is blocked (`TrustConsentValid: false`) and the owner can cleanly unregister it, while also recording a `scanErr` entry.
     - When `extensions-local.json` does not exist, perform zero file creation and zero extra directory walks.
   - Update marketplace `ExtensionStore.preparePlanEntry` (`extension_pack_install.go:733-757`) to refuse installing a marketplace extension whose ID (case-folded) is currently registered as local-dev.
   - Update `ExtensionStore.Uninstall` (`extension_pack_install.go:888-932`): if `<config-home>/extensions/<id>` exists on disk, keep existing marketplace directory removal (leaving any shadowed `extensions-local.json` entry untouched until explicitly unregistered); only when no directory exists under `<config-home>/extensions/<id>` and `id` exists in `extensions-local.json`, delegate to `UnregisterLocal` and then clear `extensions-state.json` + `wscred` (since `handleExtensionUninstall` already stopped the subprocess and revoked panels at `extension_routes.go:559-562`) — **never** calling `renameFile`/`removeTree`/`os.RemoveAll` on `source_dir`.
   - Update `ExtensionStore.ReadPanelFile` (`extension_panel_routes.go:500-549`) so non-shadowed local-dev extensions serve panel assets from their registered `source_dir` through the exact same pinned segment-by-segment opens (zero symlink escape).
3. **Pre-launch live consent re-validation & HTTP routes:**
   - Add `ErrPluginSpecInvalid` and optional `BeforeStart func(spec PluginSpec) (PluginSpec, error)` to `wsext.SupervisorOptions` (`internal/wsext/supervisor.go:64-84`):
     - Invoke `BeforeStart(spec)` in `pluginRunner.startAndInitialize` outside `r.mu`, right before `buildAdapterCommand`; write the returned `PluginSpec` back to `r.spec` under `r.mu` **only** when `!r.uninstalled && r.stopEpoch == startEpoch` (aborting cleanly without mutating `r.spec` if `OnUpgrade` or `stop()` bumped `stopEpoch` concurrently, per `9f38e0ac`).
     - Add `errors.Is(err, ErrPluginSpecInvalid)` to the non-crash-backoff branch of `recordStartFailure` (`internal/wsext/supervisor.go:1599-1620`) so missing `source_dir` or invalid `ws-extension.json` records `status: "error"` cleanly without entering crash-backoff / `manual_restart_required`.
     - When `BeforeStart` is nil or returns `spec` unchanged (marketplace extensions), incur zero extra disk I/O.
   - Wire `BeforeStart` in `Daemon.openExtensions` (`extension_host.go:170-182`): for a local-dev plugin, re-read and validate `ws-extension.json` + referenced files from `reg.SourceDir`; if missing/invalid return a wrapped `wsext.ErrPluginSpecInvalid`; if `extensionConsentMatches(reg.TrustConsent, liveManifest)` is false, set `spec.TrustConsentValid = false` so `buildAdapterCommand` returns `ErrTrustConsentRequired`; if valid and consent still matches, return the refreshed `PluginSpec` (`RunMode`, `WebhookIngress`, `SecretConfigKeys`).
   - Add `POST /api/extensions/local/inspect`, `POST /api/extensions/local/register`, and `POST /api/extensions/local/unregister` to `Daemon.registerExtensionRoutes` (`extension_routes.go:25-40`), all gated by `companionTrustedPost`.
   - In `handleExtensionLocalRegister`, register or `OnUpgrade` the extension in `d.extSupervisor` (preserving `instance_id`, `config`, and `wscred` secrets), revoke active panels on upgrade, and call `d.rememberExtChatPlugin`.
   - In `handleExtensionLocalUnregister`, call `shadowed, err := d.extensions.UnregisterLocal(d.companionOptions(), id)` first (so the lock-checked shadowing state is authoritative before any runtime teardown): when `shadowed == true`, return `200` immediately with zero disruption to the authoritative marketplace extension's process, panels, state, or credentials; when `shadowed == false`, stop any running subprocess (`SetEnabled(ctx, id, false)`) and revoke panels (`d.extPanels.revokePlugin(id)`) **first** (matching `handleExtensionUninstall`'s stop-first order at `extension_routes.go:556-562`), and **then** clear `extensions-state.json` and `wscred`, forget the chat plugin, and call `d.extSupervisor.OnUninstall(ctx, id)`.
   - In `handleExtensionEnable` (`extension_routes.go:453-490`), when `enabled == true` for a local-dev extension, pre-validate live `source_dir` + `ws-extension.json` + `extensionConsentMatches` **before** calling `SetEnabled(id, true)`: return `400` on invalid local source or `403 Forbidden` (`ErrTrustConsentRequired`) on consent drift **without** persisting `enabled=true`; when valid and consented, update spec if non-execution fields changed and call `SetEnabled(id, true)` (preserving async `200`).
   - In `handleExtensionRestart` (`extension_routes.go:528-546`), revoke active UI panels (`d.extPanels.revokePlugin(id)`) for local-dev extensions before calling `d.extSupervisor.Restart` (which synchronously runs `BeforeStart` and maps `ErrTrustConsentRequired` -> `403` and `ErrPluginSpecInvalid` -> `400` via `extensionSupervisorError`).
   - Populate additive `local_dev`, `local_dir`, and `local_error` on `extensionItemView` in `buildExtensionItemView` (`extension_routes.go:151-208`), and append `res.ShadowedLocal` entries as degraded local-dev cards in `buildExtensionsOverview` (`extension_routes.go:126-139`).
   - Keep `extension_pack_sources.go` and `extension_pack_fetch.go` completely strict (`https://`/`ssh://` only, `protocol.file.allow=never`) and verify with regression tests.

### Result (39e2dcc2) - 2026-12-03

- **Landed commits:** `9a92749c` (`wsext.ErrPluginSpecInvalid`, `wsext.SupervisorOptions.BeforeStart` epoch-guarded refresh + non-crash validation failure handling, `<config-home>/extensions-local.json` raw-preserving atomic registry, pinned directory validation, `InspectLocal`/`RegisterLocal`/`UnregisterLocal`/`RefreshLocalSpec`/`RefreshLocalSpecForStart`), `39e2dcc2` (unified directory-first `ExtensionStore.scanAll` with fail-closed `ShadowedLocal` isolation, bidirectional ID collision & shared 32-extension cap guards, source-preserving `Uninstall`, pinned local `ReadPanelFile`, `Daemon.openExtensions` `BeforeStart` hook, `/api/extensions/local/{inspect,register,unregister}` routes, live `Enable`/`Restart` consent pre-validation), and `1632ab11` (`code-review-lite` Important fix serializing cross-store install/register/unregister/uninstall transactions via `Daemon.extLifecycleMu` with deterministic interleaving regression tests).
- **Deviations & decisions:**
  - `RefreshLocalSpecForStart` lazily loads `extensions-local.json` once into memory when `localReg == nil` (preserving zero file creation when absent and memory-only subsequent checks for marketplace extensions), and Leaf 1's `TestExtensionLocalRegistryPinnedReadBudget` was updated to assert initialized cache + zero repeated reads.
  - `buildExtensionsOverview` isolates `ShadowedLocal` entries via `buildShadowedLocalItemView` so colliding marketplace state/credentials never leak onto shadowed local-dev cards.
  - `ExtensionStore.Uninstall` preserves the canonical requested ID for `extensions-state.json` and `wscred` cleanup when the managed directory spelling differs by case.
  - Remote `extension_pack_sources.go` and `extension_pack_fetch.go` were left untouched and verified strict by regression tests.
- **Verification (`w5090`):**
  - `go test -race -count=1 ./internal/wsext ./internal/wsdashboard -run 'Extension|LocalDev|Supervisor'` — PASS (`wsext` 12.006s, `wsdashboard` 21.459s), including real Python 3 end-to-end lifecycle, on-demand validation, duplicate-ID shadowed preservation, pinned panel confinement, source-file byte preservation, and `TestExtensionLocalDevUnregisterReplacementSerialization` (0.84s).
  - `go test -count=1 -short ./internal/wstestutil` — PASS (3.621s; `TestTestwaitRatchet` clean).
  - `GOOS=windows go vet ./...` — PASS (exit 0).

### Phase 2: Dashboard Settings Local-Dev UI, Re-Consent UX, 11-Locale i18n Parity, and JS/Playwright Verification

Depends on Phase 1's landed backend API (`/api/extensions/local/{inspect,register,unregister}`, additive `extensionItemView` fields, live consent re-validation, and safe unregister).

1. **Settings → Extensions UI (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-extensions.js` & `.css` — extended in place per `frontend-typescript.md`, with no new standalone `.js` files):**
   - Add a dedicated **"Local development extension"** card (`[data-ext-local-card]`, borderless Material tonal `.ext-card` per `dashboard-style.md`) below or beside the Marketplace Sources card:
     - Explicit local directory path input (`[data-ext-local-path-input]`, `type="text"`) + **"Inspect directory"** action button (`[data-ext-local-inspect]`).
     - On inspect success, open the shared inline explicit trust-consent confirmation dialog (`ext-consent`, `[data-ext-local-consent-dialog]`) displaying `manifest.id`, canonical local `path`, `manifest.runtime`, `manifest.entrypoint` or `manifest.command.join(" ")`, consent warning, and an explicit note that unregistering will never delete the local folder.
     - Confirming (`[data-ext-local-consent-confirm]`) posts `{path, trust_consent: true, expected_manifest_sha256}` to `/api/extensions/local/register`, clears the input on success, refreshes overview, and surfaces clear error banners on failure (`400`/`409`).
   - Enhance `renderExtensionCard` for local-dev entries (`item.local_dev === true`):
     - Render a distinct **`Local dev`** badge (`[data-ext-local-badge]`) in the card header and a compact monospace path row (`[data-ext-local-dir]`) displaying `item.local_dir`.
     - When `item.local_error` is non-empty, render an `.ext-banner.err` diagnostic banner and disable Enable, Run Mode, Test Connection, and Restart while keeping **Unregister** active.
     - When `!item.trust_valid && !item.local_error`, render an `.ext-banner.warn` banner explaining that execution fields in `ws-extension.json` changed on disk and a **"Review & re-approve"** button (`[data-ext-reconsent-btn]`) that calls `POST /api/extensions/local/inspect` with `item.local_dir`, opens the inline `ext-consent` dialog showing the live `runtime`, `entrypoint`/`command`, and canonical `path`, and calls `/api/extensions/local/register` (`trust_consent: true`, `expected_manifest_sha256`) to re-grant consent without losing saved config or secrets.
     - Label the removal controls **"Unregister"** / **"Confirm unregister"** (with inline safety hint that files on disk are preserved), calling `POST /api/extensions/local/unregister` with `{ id: item.id }` (ensuring shadowed collision cards unregister cleanly without touching any colliding marketplace extension).
   - Keep `dashboard-settings-extensions.css` strictly borderless Material tonal (`--wb-*` tokens, zero `1px` borders, light and dark theme safe).
2. **11-locale i18n parity (`agents-plugin-tool/internal/wsi18n/tables/*.json`):**
   - Add all new `js.settings.extensions.local.*` / re-consent / unregister translation keys across all 11 locale tables (`de.json`, `en.json`, `es.json`, `fr.json`, `it.json`, `ja.json`, `ko.json`, `pt-BR.json`, `ru.json`, `zh-Hans.json`, `zh-Hant.json`) with natural translations and verified key/placeholder parity.
3. **JS unit tests & Chromium Playwright E2E acceptance:**
   - Extend `agents-plugin-tool/internal/wsdashboard/frontend-settings-extensions.test.js` covering:
     - Local directory inspect → trust-consent dialog rendering (`id`, local path, `runtime`, `entrypoint`/`command`) → register payload (`trust_consent: true`, `expected_manifest_sha256`).
     - Local-dev card rendering (`Local dev` badge, `local_dir`, Unregister label posting `{ id }` to `/api/extensions/local/unregister`), `trust_valid: false` re-consent banner & re-approve flow (calling `/api/extensions/local/inspect` then `/api/extensions/local/register`), and `local_error` degraded/shadowed card keeping Unregister clickable.
   - Extend `agents-plugin-tool/internal/wsdashboard/extension_settings_browser_test.go` and `testdata/extension-settings.browser.cjs` (or add a dedicated `TestExtensionLocalDevSettingsBrowser` + `testdata/extension-local-dev.browser.cjs`) verifying end-to-end in real headless Chromium against a live `wsdashboard.Daemon` and live local Python 3 `ws-ext/v1` directory:
     - Register local directory through inspect + explicit trust-consent dialog → enable → live PID running → edit `entrypoint` in `ws-extension.json` on disk → Restart refused (`ErrTrustConsentRequired`) and re-consent banner appears → re-approve → live PID running again → Unregister removes card & stops process while leaving every file inside the local source directory intact on disk.

### Result (3f185cab) - 2026-12-03

- **Landed commits:** `8291e4fe` (in-place extension of `dashboard-settings-extensions.js` & borderless Material tonal `dashboard-settings-extensions.css`, 19 new `js.settings.extensions.local.*` keys across all 11 `internal/wsi18n/tables/*.json` locales, and 3 new unit tests in `frontend-settings-extensions.test.js`) and `3f185cab` (dedicated `TestExtensionLocalDevSettingsBrowser` + `testdata/extension-local-dev.browser.cjs` headless Chromium E2E test against live `wsdashboard.Daemon` and live Python 3 `ws-ext/v1` local directory).
- **Deviations & decisions:**
  - Separated `state.confirmUnregister` from `state.confirmUninstall`, omitted `renderIngressBlock` on degraded `local_error` cards, and skipped `local_dev && local_error` entries in `findOverviewItem` so shadowed collision cards never cross-arm marketplace Uninstall or hijack panel `postMessage` routing.
  - Added `await refresh()` in `enableSwitch` and `restartBtn` error handlers so a `403` consent-drift or `400` invalid-spec refusal immediately reveals the re-consent or error banner without a manual reload.
  - Added a dedicated `TestExtensionLocalDevSettingsBrowser` + `testdata/extension-local-dev.browser.cjs` pair (explicitly permitted by the Phase 2 plan), verifying live initial and post-reconsent Python PIDs (`3920748` -> `3920749`), zero horizontal overflow, zero page errors, and byte-for-byte preservation of all developer files (including `.git/HEAD` and `README.md`) after unregister.
- **Verification:**
  - `node --test internal/wsdashboard/frontend-settings-extensions.test.js` — PASS (7/7, 88.9ms).
  - `go test -v -count=1 ./internal/wsdashboard -run 'TestExtension.*Browser'` (`w5090`, Chromium Playwright) — PASS (`TestExtensionSettingsBrowser` 4.27s, `TestExtensionSandboxedPanelBrowser` 3.41s, `TestExtensionLocalDevSettingsBrowser` 3.57s).
  - `go test -v -count=1 ./internal/wsi18n -run 'Test(Languages|Plural|OtherTables|Placeholders|SettingsStrings|Duplicate)'` (`w5090`) — PASS (1.175s; all 11-locale parity & placeholder checks clean). Full `go test -count=1 ./internal/wsi18n` reported zero `js.settings.extensions.*` issues; pre-existing unrelated repo failures remained on `gear.theme.auto`/`gear.theme.auto.sub` (`testdata/pre_effects/dashboard.tmpl`) and unused `chip.bulk.ack`/`chip.bulk.policy`/`chip.open`.

## Verification

- **Phase 1 Go tests (`agents-plugin-tool/`):**
  - `go test -race -count=1 ./internal/wsext ./internal/wsdashboard -run 'Extension|LocalDev|Supervisor'` covering:
    - `extensions-local.json` schema/round-trip, unknown-member preservation, `schema_version > 1` write refusal, atomic replace, and T0 downgrade invisibility (older `scanLocked` ignores it).
    - Path rejection: relative paths, `file://`/`https://` URLs, Windows UNC paths (`\\server\share`, `//server/share`), paths inside `<config-home>/extensions` or `.extension-staging`, symlinked `ws-extension.json` / `entrypoint` / `command[0]` / `ui_panels` entry escapes.
    - Repo with `.git/` and `.venv/` directories passes inspect/register cleanly.
    - Explicit `trust_consent: false` and missing/malformed `expected_manifest_sha256` refused (`400`); TOCTOU `expected_manifest_sha256` mismatch refused (`409`); ID collision with marketplace/hand-placed extension refused (`409`) in both directions; combined 32-extension cap enforced.
    - Live disk edit to `runtime`, `entrypoint`, or `command` blocks `Restart`/`Enable`/on-demand launch with `ErrTrustConsentRequired` (`403`) without crash-backoff loop, and `POST /api/extensions/{id}/enable` (`enabled: true`) refuses without persisting `enabled=true`; re-registering with `trust_consent: true` restores launch while preserving `instance_id`, `config`, and `wscred` secrets.
    - Launch-time missing `source_dir` or invalid `ws-extension.json` returns `ErrPluginSpecInvalid` (`400`), records `status: "error"` with zero crash-backoff / `manual_restart_required` loop, and recovers cleanly on the next `Restart` once fixed.
    - Concurrent `BeforeStart` + `OnUpgrade` (`stopEpoch` bump) does not overwrite the newly upgraded `PluginSpec`.
    - Live edit to non-execution manifest fields (`config_schema`, `ui_panels`) updates on `Restart` without re-consent; `ReadPanelFile` serves local-dev panel assets with pinned handles and rejects escapes.
    - **Duplicate-ID fail-closed precedence:** seeding the same case-folded ID in BOTH `<config-home>/extensions/<id>/` and `extensions-local.json` keeps `<config-home>/extensions/<id>/` authoritative in `Installed`/supervisor, surfaces the local entry in `ShadowedLocal` with collision `local_error`, and confirms `POST /api/extensions/local/unregister` removes only the `extensions-local.json` row while preserving the authoritative extension's directory, running subprocess, `extensions-state.json`, and `wscred` secrets.
    - **Uninstall/unregister safety invariant:** unregistering an unshadowed local-dev extension via `POST /api/extensions/local/unregister` (and `POST /api/extensions/{id}/uninstall`) removes ONLY the `extensions-local.json` entry (+ runtime/state/cred/cache cleanup) and verifies every file in `source_dir` still exists byte-for-byte; unregistering after `source_dir` is deleted also succeeds cleanly.
    - Remote `parseExtensionSource` / `cloneGitSource` regression tests confirm `file://`, `http://`, and bare local paths remain refused.
  - `go test -count=1 -short ./internal/wstestutil` (confirms `TestTestwaitRatchet` clean) and `GOOS=windows go vet ./...`.
- **Phase 2 Frontend, i18n & Browser tests (`agents-plugin-tool/`):**
  - `node --test internal/wsdashboard/frontend-settings-extensions.test.js`
  - `go test -count=1 ./internal/wsi18n` (11-locale key parity + duplicate-key checks)
  - `go test -count=1 ./internal/wsdashboard -run 'TestExtension.*Browser'` (Chromium Playwright E2E with `WS_PLAYWRIGHT_MODULE` and `PLAYWRIGHT_BROWSERS_PATH` set).


## Resolution (2026-12-03)

Implemented Phases 1 and 2 on impl/develop/knelt-cried-buddy (9a92749c, 39e2dcc2, 8291e4fe, 3f185cab, and code-review-lite Important serialization fix 1632ab11). Verified with Go -race tests, real Python 3 subprocess lifecycle tests, Chromium Playwright E2E, JS unit tests, 11-locale i18n parity checks, wstestutil ratchet, and GOOS=windows go vet.
