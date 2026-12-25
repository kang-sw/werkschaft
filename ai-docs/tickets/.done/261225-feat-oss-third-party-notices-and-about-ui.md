---
title: 오픈소스 크레딧(THIRD_PARTY_NOTICES) 통합 생성·배포 및 About UI 도입
related:
  261225-chore-readme-refresh-and-standalone-plugin-soft-deprecation: README open-source notices link alignment (both edit README.md; no landing order)
  261225-feat-code-index-core-and-symbol-grep: Slice 1 adds odvcencio/gotreesitter to go.mod (the Core100 grammar pack is runtime-downloaded from a separate release tag, not embedded); the go.mod-driven check covers the module cleanly on merge
  261216-bug-electron-reload-will-prevent-unload-and-draft-guard: both edit desktop/electron/main.cjs MENU dispatch and tray-menu.cjs; no landing order
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 95dcfa5343e7803d
sage-review-completeness-reviewed: 95dcfa5343e7803d
completed: 2026-12-25
---

# Unified Third-Party Open-Source Notices, Release/Desktop Bundling, and About UI

## Background

Werkschaft distributes compiled Go binaries (`ws-mcp`), bundled frontend assets (embedded in `wsdashboard` and `wswhiteboard`), and packaged Electron desktop apps (`Werkschaft.app`, Windows NSIS/MSI installers, Linux AppDir/AppImage). An audit of the current repository confirmed four attribution and compliance gaps:

1. **No consolidated `THIRD_PARTY_NOTICES` or generator:** Only the root Apache-2.0 `LICENSE` exists (`LICENSE:1-4`); `git ls-files` returns no `THIRD_PARTY*` file. Scattered vendored license files and the Pi SDK's embedded `NOTICES.txt.gz` exist, but neither `agents-plugin-tool/go.mod` modules (13 direct + 14 indirect, `go.mod:6-20,22-37`) nor esbuild-bundled frontend libraries (`vega`, `vega-lite`, `vega-interpreter`, `@noble/ciphers`, `@noble/curves`, `qr`, all declared under `devDependencies` in `agents-plugin-tool/frontend/package.json:18-28`, plus transitive packages such as `vega-util` imported directly by `frontend/src`) carry shipped attribution notices, and CI has no drift guard.
2. **Release & Desktop packaging gaps:** `agents-plugin-tool/scripts/build-release-assets.sh` emits bare `ws-mcp-*` binaries (+ `.metadata.json` sidecars) without `LICENSE` or `THIRD_PARTY_NOTICES`. `agents-plugin-tool/desktop/scripts/package-app.cjs` (`stageApp`, `:93-101`) stages only `electron`, `ui`, and `icons` into `<resources>/app`. On macOS, `agents-plugin-tool/desktop/scripts/package-mac.cjs:132` (`assembleMacApp`, `:122-153`) runs `ditto` on `dist/Electron.app` only, leaving Electron's sibling `LICENSE` and `LICENSES.chromium.html` out of the packaged `Werkschaft.app` (Windows `package-win.cjs:50` and Linux `package-linux.cjs:104` retain them via whole-`dist/` `cpSync`). Copyright metadata is absent from `desktop/Info.plist` (no `NSHumanReadableCopyright`) and `desktop/scripts/windows-version-info.cjs` (`strings()` `:13-21` has no `LegalCopyright` key), and empty in `desktop/installer/bridge.nsi:247` (`VIAddVersionKey "LegalCopyright" ""`).
3. **No Dashboard About or Open Source Licenses UI:** `internal/wsdashboard` has no About/Credits screen (app version appears only in onboarding release notes and the update banner), and `internal/wsi18n/tables/*.json` has no About/License UI keys.
4. **Incomplete Desktop About menus:** `desktop/electron/tray-menu.cjs:142-160` relies on stock `{role: 'appMenu'}` on macOS (no `setAboutPanelOptions` anywhere under `agents-plugin-tool/desktop`) and exposes no About item and no Help menu on any platform.

MIT, BSD, and Apache-2.0 licenses require reproducing copyright and license notices in binary distributions. Closing these gaps via a single-source, offline-verifiable notice pipeline and clean About UI ensures license compliance ahead of the `0.57.0` public release and gives users transparent open-source attribution across every surface.

## Decisions

- **(7530) [confirmed, Owner WB quote `7530,7531=a`]:** Implement the unified attribution & About scope across all surfaces: checked-in single-source `THIRD_PARTY_NOTICES.md` with deterministic offline drift guard, bundled into `ws-mcp` release assets and Desktop packages (including fixing missing macOS Electron/Chromium notices), a lazy-loaded Dashboard Settings About & Open Source Licenses view, Desktop Electron About menus (macOS/Windows/Linux), and a concise `README.md` pointer.
  - *Rejected:* Minimal compliance-only notices + README without UI (`b`); notices + Dashboard UI only while deferring Desktop menus/packaging (`c`).
- **(7531) [confirmed, Owner WB quote `7530,7531=a`]:** Sequence into two independently shippable phases queued right after the in-flight P0 / Slice 1 wave drains: Phase 1 delivers `THIRD_PARTY_NOTICES.md`, offline CI drift guard, Release/Desktop/macOS packaging fixes, and `README.md` link (must land before the `0.57.0` public release); Phase 2 builds the lazy-loaded Dashboard Settings About/Licenses UI and Desktop About menus on top.
  - *Rejected:* Interrupt active P0/Slice 1 wave immediately (`b`); defer entirely to post-0.57.0 backlog (`c`).
- **(7840) [technical, auto-confirmed]:** Follow the `agents-plugin-tool/scripts/generate-package-assets.py --check` offline deterministic guard pattern (`--check` at `:181-196`; wired in `.github/workflows/ws-mcp-ci.yml:231-232` with its unittest at `:233`, and in `agents-plugin-tool/scripts/build-release-assets.sh:38-39`). Build a deterministic notice generator/verifier (zero network access in CI) that maintains root `THIRD_PARTY_NOTICES.md` and an embedded gzipped copy (`agents-plugin-tool/internal/wsdashboard/assets/third-party-notices.md.gz`, mirroring `internal/wspiruntime/sdk/NOTICES.txt.gz` embedded at `wspiruntime/sdk.go:23` and gzipped deterministically at `scripts/pi-sdk-poc/build.mjs:274-275`) from:
  1. Go modules per (7848): every `agents-plugin-tool/go.mod` require entry plus the Go standard library/runtime statically linked into `ws-mcp` (curated offline license-text registry validated against `go.mod` module paths/versions so adding/upgrading a module without notice metadata fails `--check`);
  2. Bundled frontend packages per (7847): the `agents-plugin-tool/frontend/package-lock.json` dependency closure of the runtime import roots (`vega`, `vega-lite`, `vega-interpreter`, `@noble/ciphers`, `@noble/curves`, `qr`, and any other bare specifier imported by `frontend/src`, e.g. `vega-util`), explicitly excluding build-only `esbuild`, `typescript`, `@types/node`;
  3. All tracked vendored license files (`agents-plugin-tool/internal/wsdashboard/assets/lucide/LICENSE` (covers `lucide/icons/`), `assets/nerdfont/LICENSE`, `assets/xterm/LICENSE`, `assets/xterm/LICENSE.addon-fit`, `assets/vrm-runtime/LICENSE.three`, `assets/vrm-runtime/LICENSE.three-vrm`, `assets/vrm-runtime/LICENSE.three-vrm-animation`, `assets/harness-font/OFL.txt`, `internal/wswhiteboard/assets/katex/LICENSE`, `internal/wswhiteboard/assets/mermaid/LICENSE`, plus a pointer/summary for `internal/wspiruntime/sdk/NOTICES.txt.gz`); no other tracked shipped LICENSE/COPYING/OFL/NOTICE file exists;
  4. An Electron & Chromium notice section referencing the bundled `LICENSE` and `LICENSES.chromium.html` in Desktop distributions;
  5. The Desktop native speech addon's `desktop/native/speech/Cargo.lock` non-build crate closure per (7855).
  - *Rejected:* Invoking network-dependent external license scrapers (`go-licenses`, `license-checker`) during CI or release builds.
- **(7841) [announced, auto-confirmed]:** Compatibility tier is **T0 (transparent additive)**; **no Scenario Sheet row is required**. `ai-docs/manuals/release-compatibility.md:2` scopes the manual to cross-version surfaces (MCP tool or argument, `/mcp` hello, shared store shape, tracker event type, config/rsrc manifest field), and this ticket touches none of them: it only adds repo/release/desktop files, Desktop menu entries, a Dashboard Settings panel, and additive `accessGuard`-protected `GET/HEAD` dashboard HTTP endpoints (`/api/about`, `/api/about/notices`). Old binaries and clients ignore the new files/routes with zero data loss or lockout. Cross-version Desktop path: a new Desktop opening `/settings?section=about` against an older daemon falls back to the `account` section (`dashboard-settings.js:78` accepts only names in `sections`), changing no data. Row 92 is therefore not allocated.
- **(7842) [technical, auto-confirmed]:** Packaging and copyright metadata hooks:
  - `agents-plugin-tool/scripts/build-release-assets.sh`: emit `LICENSE` and `THIRD_PARTY_NOTICES.md` into `agents-plugin-tool/dist/` for GitHub Release upload (`ws-mcp-release.yml:485` uploads `dist/*`), with the release-asset knock-ons in (7852). `write-runtime-metadata.py` takes one binary path and never scans `dist/` (`:1-31`); the shipped `SHA256SUMS` parser matches by asset name and tolerates extra lines (`cmd/ws-mcp/lock_remote_bootstrap.go:178-203`), so `ws-mcp-*` checksum resolution stays backward-compatible.
  - Desktop runtime archives `ws-mcp-runtime-<goos>-<goarch>.tar.gz|.zip`: add `LICENSE` and `THIRD_PARTY_NOTICES.md` to the package directory assembled by `agents-plugin-tool/desktop/scripts/assemble-daemon-input.cjs` (copies binary + metadata at `:70-72`; invoked at `werkschaft-tauri-build.yml:273`). `runtime-archive.cjs` `packArchive` (`:297-302`) archives the whole directory and `inspectArchive` only counts extra files (`:50`, required set `:160-165`), so `runtime-archive.cjs` itself needs no change (it is listed in `shell-revision.cjs:12` `RUNTIME_SCRIPTS`).
  - Desktop app resources: copy root `LICENSE` and `THIRD_PARTY_NOTICES.md` into `<resources>/` across macOS, Windows, and Linux through one shared helper in `package-app.cjs` per (7849).
  - `agents-plugin-tool/desktop/scripts/package-mac.cjs` (`assembleMacApp`): copy Electron's `LICENSE` and `LICENSES.chromium.html` from `desktop/node_modules/electron/dist/` into `Werkschaft.app/Contents/Resources/` (closing the macOS-only omission while Windows/Linux keep them at app root).
  - Populate consistent Apache-2.0 copyright metadata: add `NSHumanReadableCopyright` to `agents-plugin-tool/desktop/Info.plist`, add a `LegalCopyright` key to `agents-plugin-tool/desktop/scripts/windows-version-info.cjs` `strings()` (`verify()` at `:36-51` checks every key), and fill `agents-plugin-tool/desktop/installer/bridge.nsi:247`. Reuse the copyright holder line already in root `LICENSE` (appendix filled by `261116-feat-ws-pi-bundle-hardening-and-notices`).
  - *Rejected:* Duplicating copy logic per OS; leaving macOS `.app` missing Electron/Chromium notices.
- **(7843) [technical, auto-confirmed]:** Lazy-loaded, auth-gated Dashboard About API (zero hot-path I/O per `ai-docs/manuals/performance.md`):
  - Register two read-only `GET/HEAD` endpoints on the dashboard `mux` (`agents-plugin-tool/internal/wsdashboard/daemon_http.go`, adjacent to `/api/release-notes` at `:90`). The mux is wrapped by `accessGuard` at `daemon_http.go:176`, which gates every route except `accessExempt` (`localhost_auth.go:95-129`); `/api/about*` is not exempt, so no new exemption is needed:
    ```http
    GET /api/about
    Cache-Control: no-store
    Content-Type: application/json; charset=utf-8

    {
      "name": "Werkschaft",
      "version": "<d.endpoint.Version>",
      "license": "Apache-2.0",
      "repository_url": "https://github.com/kang-sw/werkschaft",
      "notices_url": "/api/about/notices",
      "notices_bytes": 12345
    }
    ```
    ```http
    GET /api/about/notices
    Cache-Control: no-store
    Content-Type: text/plain; charset=utf-8
    ```
  - The repository URL matches `README.md:15` and `desktop/electron/update-feed.cjs:10` (`kang-sw/werkschaft`); the Go module path `github.com/kang-sw/devenv` is not the public URL.
  - Embed `third-party-notices.md.gz` through a dedicated `//go:embed` variable (like `lucide.go:24`, `harness_font.go:21`), not `dashboardFS` (`pages.go:29-31` lists explicit globs that do not match it; no static `/assets/` route exists). Decompress only inside the `/api/about/notices` handler (never during daemon startup or initial page render). `notices_bytes` comes from the embedded gzip's ISIZE trailer per (7853), so `/api/about` never decompresses. Answer non-`GET`/`HEAD` with `Allow: GET, HEAD` + `405`, mirroring `release_notes.go:123-127`.
  - *Rejected:* Inlining `THIRD_PARTY_NOTICES.md` into `dashboard.tmpl` or `dashboardSettingsScriptFiles` (`script_bundles.go:26`), which would inflate every dashboard page load.
- **(7844) [technical, auto-confirmed]:** Dashboard Settings About section & 11-locale i18n parity:
  - Add `about` to the `system-adapters` nav group (`dashboard-settings-nav.js:15`). No data-driven custom-section registry exists; mirror the hard-coded `extensions` special-casing at each touch point: `dashboard-settings.js` (`sections` `:42`, custom predicate `:51`, names/notes `:58,65`, panel getter/creation `:130,186-192`), `dashboard-settings-render.js` (dispatch `:62-71`, teardown `:18-19,387-389`), `dashboard-settings-sections.js:162` (visibility), and `dashboard-settings-search.js` (`:30`, `:229-230`).
  - Ship the panel as a small `window.*` script appended to `dashboardSettingsScriptFiles` (`script_bundles.go:26`); fetch `/api/about` on section open and lazy-fetch `/api/about/notices` on open or explicit expand, with client-side keyword filtering/copy-friendly display inside a bounded container (`ai-docs/manuals/frontend-authoring.md`) styled with borderless Material tonal surface tokens (`ai-docs/manuals/dashboard-style.md`).
  - Add every new UI string across all 11 locale tables (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant` `.json`) under `agents-plugin-tool/internal/wsi18n/tables/` so `internal/wsi18n/keys_test.go` passes with zero missing keys, zero unused keys, and zero English fallback.
  - *Rejected:* Building an isolated modal outside Settings; translating only `en`/`ko` (fails `TestOtherTablesHoldEveryEnglishKey` and `TestSettingsStringsAreCompleteWithoutFallback`).
- **(7845) [technical, auto-confirmed]:** Desktop Electron About menus:
  - Add `MENU.ABOUT` in `desktop/electron/tray-menu.cjs` (`MENU` at `:26-40`) and handle it in `desktop/electron/main.cjs` `menuAction` (dispatch around `:871-898`), localized in both `desktop/electron/i18n-en.cjs` and `i18n-ko.cjs` (the only registered desktop locales, `i18n.cjs:7-10`; `translate` throws on unknown keys, `:20`). Menu placement follows (7851).
  - macOS: call `app.setAboutPanelOptions(...)` with app name, version, copyright, and credits referencing Open Source Licenses (shown by the stock `appMenu` About item); `MENU.ABOUT` focuses the dashboard window and navigates to Settings → About per (7850), falling back to `shell.openPath` on the packaged `THIRD_PARTY_NOTICES.md` when no dashboard window is available.
  - Windows & Linux: `Help -> About Werkschaft` (`MENU.ABOUT`) invokes the same focus/navigation + packaged-notice fallback flow.
  - *Rejected:* Leaving Windows/Linux without an About entry or relying solely on macOS's default Electron About dialog with no license access.
- **(7846) [announced, auto-confirmed]:** Scope boundaries:
  - `site/` (verified zero third-party libraries: no `package.json`, fonts, vendor or `.min.*` files) and `agents-plugin-tool/internal/wsdashboard/assets/companion/` packs (verified first-party `author: "Werkschaft"` at `official/marketplace.json:13,23`, zero VRM/audio/image binaries) require no third-party notice entries in this ticket.
  - `261225-feat-code-index-core-and-symbol-grep` (`odvcencio/gotreesitter`) lands independently with no required order; Phase 1's `go.mod` check catches any newly merged Go dependency (including `gotreesitter`), and whichever of the two branches lands second regenerates the notice metadata in that same change (the fail-closed `--check` would otherwise fail its CI). Its Core100 grammar pack is downloaded at runtime from a separate release tag and is not part of these shipped artifacts.
  - Leave unrelated `dashboard-settings-companion.js:31` inline `["풍경","Scenery"]` untouched.
- **(7847) [technical, auto-confirmed]:** Frontend notice set = the `frontend/package-lock.json` dependency closure of the runtime import roots (the six direct libraries plus any bare specifier imported from `frontend/src`, e.g. `vega-util`), with checked-in license texts, over a hand-maintained six-name list. `package.json:18-28` holds only `devDependencies` and the lock marks all 140 packages `dev: true`, so runtime-vs-build is not encoded; `frontend/src` imports `vega-util` directly and Vega pulls `d3-*`/`vega-*` code into the bundle, which a six-name list would omit. The checked-in lock keeps `--check` offline.
  - *Rejected:* Six-name list (omits bundled transitive code); running esbuild with a metafile inside `--check` (precedent `261116-feat-ws-pi-bundle-hardening-and-notices` used actual inlined inputs, but that requires `node_modules` and a build in the drift guard).
- **(7848) [technical, auto-confirmed]:** Go notice set = every `go.mod` require entry (13 direct + 14 indirect) plus the Go standard library/runtime (BSD-3-Clause). The `--check` guard only parses `go.mod` against checked-in license metadata and runs no `go list`. Some entries may not link into `ws-mcp` (e.g. `github.com/evanw/esbuild` is imported only by `internal/frontendcontract`); over-attribution is harmless.
  - *Rejected:* Attributing only the `go list -deps` linked set (needs a populated module cache inside the offline guard).
- **(7849) [technical, auto-confirmed]:** Desktop `<resources>/` notice copy via one new shared helper in `package-app.cjs` beside `stageSpeechAddon`/`writeBundleType` (`:103-117`), called by the macOS/Windows/Linux packagers, over changing `stageApp`. `stageApp` writes `<resources>/app` (not `<resources>/`), rejects an existing destination (`:94`), and its file list is pinned by `desktop/test/package-app.test.cjs:61-75`.
  - *Rejected:* Adding the files to the `stageApp` app tree.
- **(7850) [technical, auto-confirmed]:** Desktop → Settings → About deep link reuses the existing `/settings?section=<name>` query (`dashboard-settings.js:25-30,78`; route `daemon_http.go:80`; existing callers `wsOpenSettings("/settings?section=account&provider=claude")` in `auth_refresh_ui_test.go:887`), loaded through `main.cjs` `loadLocal(page)` (`:545-549`) after focusing the window (`revealForDialog`, `:950-958`), over a new IPC channel or hash route. `about` must be in the `sections` array or the page silently falls back to `account`.
  - *Rejected:* New Electron IPC "open settings section" channel.
- **(7851) [technical, auto-confirmed]:** Add a new top-level `Help` submenu holding `MENU.ABOUT` to both the darwin and non-darwin templates, keeping macOS `{ role: 'appMenu' }` first, over replacing the macOS app menu with a custom one. `tray-menu.test.cjs:80` requires every `MENU` id in both platform templates, and `:86` pins `mac[0]` to `{ role: 'appMenu' }`; no Help menu exists today on any platform.
  - *Rejected:* Custom macOS app menu replacing `appMenu`; macOS-only About item.
- **(7852) [technical, auto-confirmed]:** Release-asset knock-ons of adding `LICENSE` and `THIRD_PARTY_NOTICES.md` to `agents-plugin-tool/dist/`: both are uploaded by `dist/*` globs (`ws-mcp-release.yml:344,485`, `ws-canary.yml:283`), so raise the exact-count guard at `ws-canary.yml:497-498` from 33 to 35 in the same change. Keep the `SHA256SUMS` glob `ws-mcp-*` (`build-release-assets.sh:78`) unchanged so existing checksum lines stay byte-identical; `shasum -a 256 -c` ignores unlisted files. Do not add loose files to the Desktop release directory, whose `checkNames` (`desktop/scripts/release.cjs:77-92`) refuses unexpected names.
  - *Rejected:* Extending `SHA256SUMS` to the notice files.
- **(7853) [technical, auto-confirmed]:** `/api/about` `notices_bytes` = the embedded gzip's 4-byte ISIZE trailer (RFC 1952, little-endian, uncompressed size mod 2^32, exact at this size), read without decompression, over a generator-emitted size constant (extra artifact to keep in sync) or lazy decompress-and-cache in `/api/about`.
  - *Rejected:* Generator-emitted size constant; decompressing in `/api/about`.
- **(7854) [technical, auto-confirmed]:** `--check` failures name each missing or drifted module/package/file and print the exact regeneration command.
- **(7855) [technical, confirmed by lead `7855=a`]:** Attribute the shipped Desktop native speech addon's Rust crate closure in the root `THIRD_PARTY_NOTICES.md`. `werkschaft-speech.node` ships in `<resources>/native/` (`desktop/scripts/package-app.cjs:20,111-117` `stageSpeechAddon`), built from `agents-plugin-tool/desktop/native/speech/` (`Cargo.lock` lists 66 packages; normal deps `napi`, `napi-derive`, `serde`, `serde_json`, macOS `block2`/`dispatch2`/`objc2*`, Windows `windows`; build-only `napi-build`; links only OS speech APIs, no bundled models/runtimes). `desktop/package.json` has no runtime `dependencies`, so this is the only Desktop-only third-party code besides Electron/Chromium. Include the `Cargo.lock` closure of non-build dependencies (both target-specific sets; proc-macro crates included conservatively as in (7848)) with checked-in license texts; `--check` parses `Cargo.lock` offline and fails on any crate lacking notice metadata. `Cargo.lock` carries no dev/build flag, so the generator derives the closure by walking dependency edges from the addon root package and pruning the `napi-build` subtree except crates also reachable through a non-build edge (Cargo.toml `[build-dependencies]` is the source of the pruned roots).
  - *Rejected:* Separate Desktop-only notice file beside the addon (second source to keep in sync) (`b`); deferring to a follow-up, which would ship unattributed Rust code in Desktop 0.57.0 (`c`).

- **(7994) [technical, lead]:** Adding `about` to the `daemon.ui` `open_settings` section enum is compatibility tier **T0 (transparent additive)**. It supersedes the (7841) "touches no MCP surface" premise for this one enum value only. `ai-docs/manuals/config-settings-ui.md` and the pinning tests `TestDaemonUIOpenSettingsEnumMatchesAllowlist` (`internal/mcp/daemon_ui_sections_test.go:12`) and `TestOpenSettingsAllowsEverySidebarSection` (`internal/wsdashboard/settings_bundle_client_test.go:7`) require every sidebar section to be openable.
  - **Writers and readers:** the new daemon advertises `about` in `internal/mcp/toolsot/17_daemon.d.ts:148` and the generated `internal/mcp/tools_generated.go:640` schema. It accepts `about` through `allowedUISettingsSection` (`internal/wsdashboard/daemon_dom_ui.go:134-137`) and forwards it as `ui.open_settings`.
  - **Old daemon:** it advertises only its own enum, and its `open_settings` branch (`daemon_dom_ui.go:578-592`) rejects an unknown section with `invalid_request` before any bridge request, navigation, or state change.
  - **Legacy calls:** every existing section value behaves unchanged.
  - Per "Tools and Protocol Mapping" in `ai-docs/manuals/release-compatibility.md`, a new optional value whose legacy calls still work is T0. No Scenario Sheet row is required, because the refusal sub-rule's row requirement applies to tightened inputs, not additions. Row 93, which was reserved for this ticket, stays unallocated.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/)
- **Hot-path performance (`performance.md`):** Zero startup or initial page-load I/O or decompression for `THIRD_PARTY_NOTICES.md`; keep inlined Settings JS tiny and lazy-load notice text only when the About section is opened.
- **Offline CI determinism:** Notice generation and `--check` drift verification must execute 100% offline with zero network calls and produce byte-identical output across macOS, Linux, and Windows (LF line endings, deterministic gzip header mtime=0 / OS byte normalized as in `scripts/pi-sdk-poc/build.mjs:274-275`).
- **Test wait criteria & OS/CI parity (`testing.md`):** All new or modified Go/JS tests must obey unified wait criteria (no raw `time.Sleep`, `time.After`, or per-test timeout literals) and cross-OS parity guards.
- **Desktop test harness:** `main.cjs` runs inside vm contexts in `desktop/test/main-harness.cjs` (see Prior Decisions); new `main.cjs` About code must not assume globals absent there.
- **No `main` branch edits or release pushes;** land normally on `develop` via worker `impl/*` branch.

## Prior Art

- `agents-plugin-tool/scripts/generate-package-assets.py` (`--check` offline byte-for-byte drift guard wired into `.github/workflows/ws-mcp-ci.yml:231-232` and `agents-plugin-tool/scripts/build-release-assets.sh:38-39`; unittest `agents-plugin-tool/scripts/test_generate_package_assets.py`, run at `ws-mcp-ci.yml:233`).
- `agents-plugin-tool/internal/wspiruntime/sdk/NOTICES.txt.gz` and `agents-plugin-tool/internal/wspiruntime/sdk.go:23` (embedded gzipped notices) + `scripts/pi-sdk-poc/build.mjs:254-266` (notice text from lock packages) and `:274-275` (`gzipSync` level 9, OS byte forced to 255, mtime 0).
- `261116-feat-ws-pi-bundle-hardening-and-notices` (`.done`): deterministic lockfile-derived `THIRD_PARTY_NOTICES` from esbuild inlined inputs.
- `agents-plugin-tool/internal/wsdashboard/release_notes.go:121-138` (`GET/HEAD`, `no-store`, `Allow` + 405, `d.endpoint.Version`).
- Dedicated license embeds: `wsdashboard/lucide.go:24`, `terminal_routes.go:113,147`, `harness_font.go:21`, `companion_vrm_asset.go:33`.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-render.js:62-71` (`extensions` custom Settings panel pattern) and `dashboard-settings.js:25-30,78` (`/settings?section=` deep link).
- `agents-plugin-tool/desktop/electron/tray-menu.cjs:142-160`, `main.cjs:871-898`, `desktop/test/tray-menu.test.cjs:80,86` (Desktop menu dispatch & tests).

## Prior Decisions

- 261116-feat-ws-pi-bundle-hardening-and-notices (2026-11-16, Decisions): "Item 3, T0 additive packaging: generate deterministic lockfile-derived `dist/THIRD_PARTY_NOTICES` from bundled dependencies' installed license texts and ship it with native first-party mirrors." — bearing: supports
- 51c75ee61b (2026-11-16, commit): "Use esbuild's actual inlined inputs plus canonical lock versions and complete license texts for deterministic dist/THIRD_PARTY_NOTICES." — bearing: supports
- 9f6032cbf0 (2026-11-13, commit): "package.json files declare no license field and were left as is; third-party Apache/MIT/ISC entries in lockfiles and vendored assets are unrelated." — bearing: supports
- 261225-feat-code-index-core-and-symbol-grep (2026-12-25, Decisions): "external grammar blobs on a self-hosted immutable `kang-sw/werkschaft` release tag (... never per-release `ws-mcp` assets, preserving the 33-asset guard at `.github/workflows/ws-canary.yml:497-498`)" — bearing: constrains
- e453711a97 (2026-12-24, commit): "Removed CmdOrCtrl+R accelerator from MENU.RELOAD while preserving clickable MENU.RELOAD and CmdOrCtrl+Shift+R MENU.FORCE_RELOAD" — bearing: constrains
- e19110876a (2026-12-24, commit): "renderer-recovery.cjs constructs its AbortController internally because main.cjs runs in vm contexts (test/main-harness.cjs) without that global" — bearing: constrains
- e1b0216453 (2026-11-30, commit): "Lead cross-checked packaging constants against v0.54.0 release ground truth" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | new generator under agents-plugin-tool/scripts reading go.mod frontend/package-lock.json desktop/native/speech/Cargo.lock, root THIRD_PARTY_NOTICES.md, build-release-assets.sh, ws-mcp-ci.yml, ws-canary.yml, desktop/scripts package-app.cjs package-mac.cjs assemble-daemon-input.cjs windows-version-info.cjs, Info.plist, bridge.nsi, README.md, wsdashboard daemon_http.go + dashboard-settings*.js, 11 wsi18n tables, desktop/electron tray-menu.cjs main.cjs i18n-en.cjs i18n-ko.cjs |
| scope.surface | cross-module | release asset set, Desktop packaging on 3 OSes, dashboard HTTP routes, Settings UI, Desktop menus |
| scope.new_public_symbol | yes | GET/HEAD /api/about, GET/HEAD /api/about/notices, MENU.ABOUT, release assets LICENSE and THIRD_PARTY_NOTICES.md |
| scope.new_type_contract | yes | /api/about JSON payload name version license repository_url notices_url notices_bytes |
| scope.test_surface | new-files | new generator unittest beside test_generate_package_assets.py and new wsdashboard about route tests; existing desktop/test/tray-menu.test.cjs package-app.test.cjs package-mac.test.cjs windows-version-info.test.cjs, scripts/test_windows_version_info.py, wsi18n/keys_test.go |
| complexity.reuse_points | confirmed | generate-package-assets.py --check, pi-sdk-poc/build.mjs:274-275 deterministic gzip, release_notes.go:121-138, dashboard-settings.js:25-30 section deep link, extensions panel pattern render.js:62-71 |
| complexity.side_effect_risk | moderate | release asset set changes (dist/* upload, ws-canary.yml:497 exact 33-asset guard), Desktop package layouts on macOS Windows Linux, runtime archive contents via assemble-daemon-input.cjs |
| risk.correctness | moderate | notice completeness depends on lock closure of bundled frontend packages, go.mod entries and the speech addon Cargo.lock closure; provenance of sprite.svg, pwa icons, scenery-packs/official, site PNGs not yet verified |
| risk.fit | moderate | settings sections special-case extensions across 5 files with no registry; no Help menu exists; tray-menu.test.cjs:80,86 pin template ids and appMenu |
| risk.test | moderate | macOS .app assembly only verifiable on macOS; no existing page-size or SettingsScript content test; packaging tests per OS |
| risk.security_or_contract | moderate | release asset contract and canary count guard change; new routes rely on accessGuard (not in accessExempt localhost_auth.go:95-129); T0 per release-compatibility.md:2 scope |

## Phases

### Phase 1: Single-source THIRD_PARTY_NOTICES generator, offline CI guard, and Release/Desktop/README packaging

**Goal:** Ship a complete, deterministic, offline-verifiable `THIRD_PARTY_NOTICES.md` (and synchronized embedded gzip artifact for Phase 2) covering every shipped runtime dependency and vendored asset, bundle notices across every release and Desktop distribution (fixing the macOS Electron/Chromium omission), populate Desktop copyright metadata, and add a `README.md` pointer. This phase is independently complete and satisfies `0.57.0` pre-release license compliance.

**Deliverables:**
1. **Deterministic notice generator & offline metadata:**
   - Add a generator script (e.g., `agents-plugin-tool/scripts/generate-third-party-notices.py` following `agents-plugin-tool/scripts/generate-package-assets.py --check`, or a Go generator with `--check`) plus checked-in offline license metadata/texts for `go.mod` modules + Go standard library per (7848), the bundled frontend lock closure per (7847), and the speech addon `Cargo.lock` non-build crate closure per (7855), explicitly excluding build-only `esbuild`, `typescript`, `@types/node`.
   - Aggregate all tracked vendored license files (`lucide`, `nerdfont`, `xterm` + `addon-fit`, `three` + `three-vrm` + `three-vrm-animation`, `katex`, `mermaid`, `harness-font/OFL.txt`, plus `wspiruntime/sdk/NOTICES.txt.gz` attribution summary) and an Electron/Chromium notice section.
   - Confirm the provenance of shipped binaries without a sibling license (`internal/wswhiteboard/assets/sprite.svg`, `internal/wsdashboard/assets/pwa/icon-*.png`, `internal/wsdashboard/assets/scenery-packs/official/`); add notice entries for any that are third-party, none for first-party.
   - Emit root `THIRD_PARTY_NOTICES.md` and deterministic gzipped `agents-plugin-tool/internal/wsdashboard/assets/third-party-notices.md.gz` (mtime=0, fixed gzip header) with LF line endings.
   - `--check` fails if any `go.mod` module, lock-closure frontend package, or speech-addon `Cargo.lock` crate lacks notice metadata, if any vendored license file diverges, or if `THIRD_PARTY_NOTICES.md` / `third-party-notices.md.gz` is out of sync; each failure names the offending entry and the regeneration command per (7854).
   - Wire `--check` into `.github/workflows/ws-mcp-ci.yml` (beside `:231-233`) and `agents-plugin-tool/scripts/build-release-assets.sh` (beside `:38-39`), with a unittest like `test_generate_package_assets.py`.
2. **Release & Desktop packaging:**
   - `agents-plugin-tool/scripts/build-release-assets.sh`: stage `LICENSE` and `THIRD_PARTY_NOTICES.md` into `agents-plugin-tool/dist/` for release upload, keeping the `SHA256SUMS` glob `ws-mcp-*` (`:78`) unchanged and raising `ws-canary.yml:497-498` from 33 to 35 per (7852).
   - `agents-plugin-tool/desktop/scripts/assemble-daemon-input.cjs`: place `LICENSE` and `THIRD_PARTY_NOTICES.md` in the package directory so `ws-mcp-runtime-<goos>-<goarch>.tar.gz|.zip` (packed by `runtime-archive.cjs`) carries them.
   - `agents-plugin-tool/desktop/scripts/package-app.cjs`: new shared helper per (7849) copying `LICENSE` and `THIRD_PARTY_NOTICES.md` into `<resources>/`, called by the macOS, Windows, and Linux packagers.
   - `agents-plugin-tool/desktop/scripts/package-mac.cjs`: copy Electron's `LICENSE` and `LICENSES.chromium.html` from `desktop/node_modules/electron/dist/` into `Werkschaft.app/Contents/Resources/`. Windows/Linux already retain them via whole-`dist/` copy; the names pass `SAFE_NAME` (`package-win.cjs:24`), NSIS installs the tree with `File /r` (`bridge.nsi:1685`), and the MSI uses the generated `AppFiles` group (`werkschaft.wxs:116`).
   - Set consistent Apache-2.0 copyright metadata in `desktop/Info.plist` (add `NSHumanReadableCopyright`), `desktop/scripts/windows-version-info.cjs` (add `LegalCopyright` to `strings()`; update `desktop/test/windows-version-info.test.cjs` / `scripts/test_windows_version_info.py` if they pin the key set), and `desktop/installer/bridge.nsi:247`.
3. **README pointer:**
   - Add a concise "Open Source Notices" line/link pointing to `THIRD_PARTY_NOTICES.md` in `README.md` next to the Apache-2.0 license section (`README.md:244-246`).

**Verification:**
- Run the generator twice consecutively and confirm byte-identical `THIRD_PARTY_NOTICES.md` and `third-party-notices.md.gz`; verify `--check` exits 0 on clean tree and non-zero on a simulated `go.mod` / `frontend/package-lock.json` / `desktop/native/speech/Cargo.lock` / output drift test.
- Run packaging script tests verifying `LICENSE` and `THIRD_PARTY_NOTICES.md` land inside runtime archives and staged app resources, and on macOS Electron's `LICENSE` and `LICENSES.chromium.html` land inside `Werkschaft.app/Contents/Resources/`.
- Verify `agents-plugin-tool/scripts/build-release-assets.sh` (or dry-run/test harness) keeps `SHA256SUMS` byte-identical for `ws-mcp-*` lines and that `dist/` holds exactly the two new files, matching the updated canary count.
- Run affected Go/Node/Python tests cleanly (`go test`, `node --test` over `desktop/test/`, `scripts/test_*.py`).

### Result (db255f2925) - 2026-12-25

Landed on `impl/develop/wagon-clone-jeep`, range `fd3f6f1d2e..db255f2925` (`65afd9e88a` generator, `a1425d4b79` packaging, `63f4ae7a55` Electron notice text, `d0fe2ce628` `aacc5dca6c` `4308210954` `db255f2925` review repairs).

- **Generator:** `agents-plugin-tool/scripts/generate-third-party-notices.py` (stdlib only, Python >= 3.11). Run with no flag, it regenerates from the checked-in `agents-plugin-tool/third_party/notices/` files (`registry.json`, hand-maintained `policy.json`, and license texts deduplicated by content in `texts/`). `--check` verifies offline and fails closed, naming each entry and printing the regeneration and import commands. `--import` is for maintainers only: it refreshes from local caches (GOMODCACHE/GOROOT, `frontend/node_modules`, the cargo registry, and the rustc sysroot) and never touches the network.
- **Coverage:**
  - Go: 30 entries (every go.mod module, `std` go1.23.12, and the local `gotreesitter-runtime` replacement).
  - npm: 88 packages, the package-lock closure of the shipped `frontend/src` bare imports. It walks dependencies, optionalDependencies and non-optional peers. Type-only `@types/*` edges are skipped. esbuild, typescript and @types/node fail if reached.
  - Rust: 65 entries, the speech-addon Cargo.lock closure with the `napi-build` subtree pruned, plus Rust `std` keyed to `rust-version` 1.95.
  - 10 vendored license files, with a scan for new unlisted LICENSE/NOTICE files under `internal/`.
  - Code-index Core98 `THIRD_PARTY_NOTICES`, reproduced verbatim (sha256 identical). This keeps the authzed/brightscript audit notes, which record a manifest-only MIT declaration and no asserted holder, per (7532).
  - Pi SDK: a 122-package summary plus a pointer to the full text embedded in the binary and materialized under `<cache root>/runtimes/pi-sdk/<bundle id>/NOTICES.txt`.
  - An Electron 45.3.2 and Chromium section.
- **Outputs:**
  - Root `THIRD_PARTY_NOTICES.md`, about 540 KB.
  - `agents-plugin-tool/internal/wsdashboard/assets/third-party-notices.md.gz`, about 72 KB, with header `1f8b08000000000002ff`. It is checked semantically (header, inflate, CRC/ISIZE, payload) so a different zlib build cannot cause a false failure.
- **Provenance:** `wswhiteboard/assets/sprite.svg` (hand-drawn 16x16 symbols), `wsdashboard/assets/pwa/icon-*.png` (original glyph, ef612684fe) and `scenery-packs/official/midwater` (in-repo GLSL/JSON) are first-party, so they have no entries.
- **CI and release:**
  - `ws-mcp-ci.yml` runs `--check` and the unittest, and its PR paths now include root `THIRD_PARTY_NOTICES.md` and `LICENSE`.
  - `build-release-assets.sh` runs `--check` and stages `LICENSE` and `THIRD_PARTY_NOTICES.md` into `dist/`. The `SHA256SUMS` glob `ws-mcp-*` is unchanged.
  - `ws-canary.yml` now expects 35 assets instead of 33.
  - `ai-docs/manuals/ws-mcp.md` documents the pre-release `--check` and the maintainer `--import` refresh.
- **Desktop:**
  - `assemble-daemon-input.cjs` puts both files in the runtime package directory.
  - `package-app.cjs` `stageNotices(resources, {repoRoot})` stages `<resources>/LICENSE` and `<resources>/THIRD_PARTY_NOTICES.md` on macOS, Windows and Linux.
  - macOS `assembleMacApp` copies Electron `LICENSE` as `Contents/Resources/LICENSE.electron`, so it does not collide with Werkschaft's `LICENSE`, and copies `LICENSES.chromium.html`. A missing source fails the build.
  - `LEGAL_COPYRIGHT` ("Copyright (c) 2026 Seungwoo Kang (GitHub: kang-sw). Licensed under the Apache License, Version 2.0.", with no email) feeds `windows-version-info.cjs` `LegalCopyright` and the NSIS `/DLEGAL_COPYRIGHT` define. `Info.plist` `NSHumanReadableCopyright` keeps a literal, which a test pins to the constant.
- **README:** an Open Source Notices pointer next to the license section.
- **Verification:**
  - Running the generator twice gives byte-identical output.
  - `--check` exits 0.
  - `test_generate_third_party_notices.py`: 28/28 OK.
  - Desktop `npm test`: 1212 tests, 0 failed, 6 skipped.
  - `go test ./internal/wsrsrc`: ok.
  - `test_windows_version_info.py`: OK.
- **Review:** full review with four `:large` lenses over `fd3f6f1d2e..63f4ae7a55`. All four were clean, with no Critical or Important findings and no escalation. The repairs fixed the real-world Minor findings: Rust std attribution, optional npm dependencies, single-source NSIS copyright, guard failure-path tests, CI paths, and the manual. Deferred Minor findings: regex root-scan edge forms, untested test-file name heuristics, an `@types/node` special-case test, tests for tampered texts and unused policy overrides, deriving the Pi cache path from `wsstate`, and a named helper for the macOS Electron copy.
- **Not run:** real macOS/Windows/Linux packaging (only fixture tests ran) and a generator run on a Windows runner.

### Phase 2: Lazy-loaded Dashboard Settings About/Licenses UI and Desktop About menus

**Dependency:** Builds directly on Phase 1's `agents-plugin-tool/internal/wsdashboard/assets/third-party-notices.md.gz` and packaged Desktop `<resources>/THIRD_PARTY_NOTICES.md` (+ macOS `LICENSES.chromium.html`).

**Goal:** Expose an ergonomic, low-overhead About & Open Source Licenses experience in the Dashboard Settings drawer (all 11 locales) and wire native Desktop About menus across macOS, Windows, and Linux.

**Deliverables:**
1. **Dashboard HTTP API (`agents-plugin-tool/internal/wsdashboard/`):**
   - Embed `assets/third-party-notices.md.gz` via a dedicated `//go:embed` variable.
   - Register `GET/HEAD /api/about` and `GET/HEAD /api/about/notices` on the `accessGuard`-wrapped dashboard `mux` (`daemon_http.go`, adjacent to `/api/release-notes`) per Decision (7843), with zero startup/page-load decompression.
2. **Dashboard Settings About section & 11-locale i18n:**
   - Register `about` in the `system-adapters` group across `dashboard-settings.js`, `dashboard-settings-nav.js`, `dashboard-settings-render.js`, `dashboard-settings-sections.js`, and `dashboard-settings-search.js` per (7844), with the panel script added to `dashboardSettingsScriptFiles`.
   - Render a clean borderless Material tonal view (`ai-docs/manuals/dashboard-style.md`): Werkschaft name, version pill, Apache-2.0 license badge/text, repository link, and a lazy-loaded Open Source Licenses viewer (fetches `/api/about` on section open; fetches `/api/about/notices` on open/expand with simple client-side search/filter inside a bounded container; zero hot-path overhead).
   - `/settings?section=about` deep link per (7850) so Desktop `MENU.ABOUT` can focus the dashboard and jump directly to Settings → About.
   - Add all new i18n keys across all 11 tables under `agents-plugin-tool/internal/wsi18n/tables/` (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`).
3. **Desktop Electron About menus (`agents-plugin-tool/desktop/`):**
   - Add `MENU.ABOUT` in `desktop/electron/tray-menu.cjs` under a new top-level `Help` submenu in both templates per (7851), localized in `i18n-en.cjs` and `i18n-ko.cjs`, and dispatched in `main.cjs`.
   - Configure macOS `app.setAboutPanelOptions(...)` with name, version, copyright, and OSS credits reference; wire `MENU.ABOUT` on all platforms to open/focus Dashboard Settings → About, falling back to `shell.openPath` on the packaged `THIRD_PARTY_NOTICES.md` if no dashboard window is open.
   - Update `desktop/test/tray-menu.test.cjs` and `desktop/test/main-harness.cjs` to cover all three platforms and fallback paths.

**Verification:**
- Go tests for `/api/about` and `/api/about/notices`: `accessGuard` enforcement, `GET`/`HEAD` 200, non-GET/HEAD 405 with `Allow`, JSON fields (`version`, `license`, `notices_url`, `notices_bytes`), exact match between `/api/about/notices` body and root `THIRD_PARTY_NOTICES.md`, and zero startup/page-load decompression.
- Full `go test ./internal/wsi18n/...` verifying all 11 locale parity tests (`TestEveryUsedKeyIsInTheEnglishTable`, `TestEveryEnglishKeyIsUsed`, `TestOtherTablesHoldOnlyEnglishKeysAndNames`, `TestOtherTablesHoldEveryEnglishKey`, `TestPlaceholdersMatchEnglish`, `TestSettingsStringsAreCompleteWithoutFallback`).
- Frontend/dashboard verification: `internal/frontendcontract`, `internal/wsdashboard` tests (Settings navigation, `/settings?section=about`, search matching `about`, lazy-fetch behavior), and a new test asserting notice text is not inlined into the rendered dashboard page or the Settings script bundle (no such size/content test exists today).
- Desktop tests (`node --test` over `desktop/test/tray-menu.test.cjs` and main-harness tests) covering macOS/Windows/Linux About menu items, `setAboutPanelOptions`, dashboard deep-link dispatch, and packaged-file fallback.

### Result (8bcbcc7736) - 2026-12-25

Landed on `impl/develop/wagon-clone-jeep`, range `63f4ae7a55..8bcbcc7736`:
- `7f19378f21`: the About API.
- `3e74cbbaca`: adds the `open_settings` `about` enum value.
- `25eaa748ab`: the Settings About UI and its 11 locale tables.
- `1de642965f`: the Desktop Help > About menu.
- `91b99dd7d8`: records Decision (7994).
- `8bcbcc7736`: review repairs.

- **API (`internal/wsdashboard/about.go`):**
  - `GET/HEAD /api/about` and `GET/HEAD /api/about/notices` are registered next to `/api/release-notes` on the mux that `accessGuard` wraps (`daemon_http.go`). Neither route is in `accessExempt`.
  - The notices text is stored as a dedicated `//go:embed` of `third-party-notices.md.gz`.
  - `/api/about` returns `version`, `license`, `repository_url` (built from `releaseRepository`), `notices_url` and `notices_bytes`. `notices_bytes` is read from the gzip ISIZE trailer, so this route never decompresses.
  - Only a GET of `/api/about/notices` decompresses the text, via `readAboutNotices`, its single call site. HEAD sets Content-Length from ISIZE.
  - Both routes send `Cache-Control: no-store` and `X-Content-Type-Options: nosniff`. Any other method gets 405 with `Allow: GET, HEAD`.
- **MCP:** the `daemon.ui` `open_settings` section enum and `allowedUISettingsSection` now accept `about`. Per Decision (7994) this is T0 additive. The golden and generated tool files were updated together.
- **Settings About:**
  - `about` is a machine section in the `system-adapters` group. It is wired the same way as `extensions` across the settings nav, render, sections, search and main scripts.
  - The panel ships as the classic script `dashboard-settings-about.js` plus `.css`. They are appended to `dashboardSettingsScriptFiles` and `SettingsCSS`.
  - The panel shows the name, a version pill, an Apache-2.0 badge and text, and a repository link.
  - `/api/about` is fetched on the first open and cached for the life of the page.
  - The notices text is fetched only when the user expands it or clicks Retry. It is shown in a bounded `<pre>` (`max-height: min(60vh,560px)`, `contain: content`).
  - The notices filter has a 200 ms debounce. It splits the text into blocks at package headings and ignores heading-like lines inside fenced license text, so each package keeps its license text. It shows "N of M sections".
  - Leaving the section, starting a search, or `pagehide` aborts both requests and drops the text.
  - The `/settings?section=about` deep link works.
  - All 11 locale tables have 18 new keys each.
- **Desktop:**
  - The Help submenu contains `MENU.ABOUT`. On macOS it follows the app menu; on Windows and Linux it is the last menu. Its labels are in `i18n-en` and `i18n-ko`.
  - `showAbout` calls `revealForDialog` and then loads `new URL('/settings?section=about', state.pin)`.
  - If the dashboard has never connected or is unhealthy, `showAbout` instead calls `shell.openPath(<resources>/THIRD_PARTY_NOTICES.md)`. When the app is unpackaged, it falls back to the repository root copy, and logs when no file is found. Every path is fixed.
  - On macOS only, `setAboutPanelOptions` is set, using `LEGAL_COPYRIGHT` from `electron/about.cjs`. A test pins that value to the one in `package-app.cjs`.
- **Verification** (integrated, at `8bcbcc7736` unless stated):
  - `generate-third-party-notices.py --check` exits 0, and its unittest passes 29/29.
  - `go build ./...` passes.
  - `go vet` on wsdashboard and mcp reports 0 warnings.
  - `go test ./internal/wsi18n/...` passes.
  - Anchored wsdashboard tests pass: `TestAbout*`, `TestSettingsAbout*`, `TestOpenSettingsAllowsEverySidebarSection` and `TestDashboardAssetSource*`.
  - With `-tags browser`, `TestSettingsAboutBrowser` and `TestSettingsIAReorgBrowser` pass.
  - The mcp golden, enum and byte-cap tests pass.
  - The wstestutil ratchet and static-guard tests pass.
  - frontendcontract passes.
  - `node --test frontend-settings-*.test.js` exits 0.
  - Desktop `npm test`: 1220 tests, 1214 passed, 0 failed, 6 skipped.
  - Four settings browser tests fail identically on base `develop` `57229b62a7` and on this branch, so they are pre-existing failures: `TestSettingsProductionBrowser`, `TestSettingsAndEmptyRootBrowser`, `TestSettingsGearScopeBrowser` and `TestSettingsSectionTabBrowser`.
  - Dark-theme screenshots of the About section, collapsed and with notices expanded, were captured.
- **Review:** full review with four `:large` lenses over `63f4ae7a55..1de642965f`. That range also covers the Phase 1 repairs.
  - Round 1: all four lenses clean. No Critical or Important findings and no escalation.
  - The repair in `8bcbcc7736` fixed the real-world Minor findings: the repository URL now comes from a single source, HEAD no longer decompresses, the filter split is fence-aware, and tests were added for abort-then-reopen, real handler registration, missing `rust-version`, and the never-connected and openPath-failure fallbacks. A comment in `package-app.cjs` now names the second copy of the copyright string.
  - Round 2: four fresh `:large` lenses over `1de642965f..8bcbcc7736` were all clean, with no escalation.
  - Deferred Minor findings:
    - GET could pass the embedded gzip through instead of decompressing.
    - Collapsing the notices keeps the text until the section is left.
    - The macOS About credits are English only.
    - A Help > About navigation vetoed by `beforeunload` fails silently.
    - The `loadURL` rejection log has no test.
    - `handleAbout` writes JSON with its own code instead of `writeJSON`.
    - The filter's fence toggle does not match fence length (latent: no current entry uses a 4+ backtick fence).
- **Not run:** real OS packaging (only fixture tests ran) and a generator run on a Windows runner.
