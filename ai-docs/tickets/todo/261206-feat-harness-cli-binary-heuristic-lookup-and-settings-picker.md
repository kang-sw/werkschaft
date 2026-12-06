---
title: "하네스 CLI(Claude·Codex·Agy) 휴리스틱 바이너리 탐색 및 설정 선택 UI"
---

# Harness CLI (Claude, Codex, AgY) Heuristic Binary Discovery and Settings Picker UI

## Background

On Windows (and macOS/Linux when GUI launchers do not inherit interactive shell profiles), installed harness CLIs are missed whenever they live outside the daemon's startup `PATH`:

- Claude Code's native Windows installer places `claude.exe` in `%USERPROFILE%\.local\bin`, which is not searched by `harnessCommand` (`agents-plugin-tool/internal/wsagent/backend.go:724-730`).
- Even when a user installs `codex`, `claude`, or `agy` via an installer that updates Windows user/system `PATH` in the Registry, an already-running Werkschaft daemon retains its launch-time `PATH` snapshot and continues reporting the CLI as missing until restarted.
- Binary lookup is fragmented across five independent surfaces: launcher (`backend.go:724`), availability (`/support/choices`, `support.go:409`), binary identity/version gating (`harness_versions.go:161-168`), account-slot login (`account_slot_signin.go:247`), and AgY login/usage fallback (`plan_usage_agy.go:56-68`). Fixing only the launcher leaves Onboarding and account sign-in broken.
- No user-facing persisted setting or Settings UI currently exists to view discovered harness binaries or select a specific binary (or enter an explicit path) for Claude, Codex, or AgY.

## Decisions

### D1: PATH-First Discovery Order and Live Windows Registry PATH (No Daemon Restart)

In `Auto` mode (configured override `""`), candidate discovery and executable resolution follow a strict, bounded, deterministic order:

1. **Process `PATH`** via `exec.LookPath` (or caller environment lookup).
2. **Windows live Registry `Path`** (`HKCU\Environment\Path`, then `HKLM\SYSTEM\CurrentControlSet\Control\Session Manager\Environment\Path`) read directly via Win32 Registry API (`golang.org/x/sys/windows/registry` with `REG_EXPAND_SZ` expansion and **zero subprocesses**) whenever process `PATH` returns `exec.ErrNotFound` or during full candidate enumeration / `Rescan`. This discovers newly installed CLIs (such as `codex`) immediately without restarting the daemon.
3. **Bounded generic installation directories** (platform-specific):
   - Windows: `%USERPROFILE%\.local\bin`, `%APPDATA%\npm`, `%LOCALAPPDATA%\Microsoft\WinGet\Links`, `%LOCALAPPDATA%\Microsoft\WindowsApps`, `%USERPROFILE%\scoop\shims`, `%USERPROFILE%\.bun\bin`, `%USERPROFILE%\.cargo\bin`, `%LOCALAPPDATA%\Volta\bin`
   - macOS / Linux: `~/.local/bin`, `/opt/homebrew/bin`, `/usr/local/bin`, `~/.npm-global/bin`, `~/.volta/bin`, `~/.bun/bin`, `~/.cargo/bin`
4. **Per-harness installation directories declared on `BackendRegistration`** (keeping common code harness-name-free):
   - Claude (`agents-plugin-tool/internal/wsagent/claude.go`): `%USERPROFILE%\.claude\local` (Windows), `~/.claude/local` (Unix)
   - Codex (`agents-plugin-tool/internal/wsagent/codex.go`): `%LOCALAPPDATA%\Programs\OpenAI\Codex\bin` (Windows)
   - AgY (`agents-plugin-tool/internal/wsagent/agy.go`): `%LOCALAPPDATA%\Programs\Antigravity\bin`, `%LOCALAPPDATA%\Antigravity\bin`, `%LOCALAPPDATA%\Antigravity`, `%LOCALAPPDATA%\agy\bin` (Windows); `/Applications/Antigravity.app/Contents/Resources/app/bin`, `~/Applications/Antigravity.app/Contents/Resources/app/bin`, `~/.antigravity/antigravity/bin` (macOS/Unix)

Candidates are deduplicated by canonical/normalized path while preserving priority order and existing Windows `.cmd`/`.bat` npm shim unwrapping (`agents-plugin-tool/internal/wsagent/backend.go:738`, `:794`).

- *Rejected:* Spawning `reg.exe` or PowerShell to query Windows Registry `PATH` (slow under Windows Defender/AV and violates `ai-docs/manuals/performance.md`); hardcoding `if harness == "claude"` branches in common code (violates `TestCommonCodeHasNoHarnessNameBranch`); requiring a daemon restart to pick up newly installed CLIs.

### D2: Strict Override Semantics, Validation, and `exec.ErrDot` Preservation

- Fallback lookup in `Auto` mode triggers **only** on `exec.ErrNotFound`. `exec.ErrDot` and any other lookup error are preserved and returned without accepting the path.
- When a user sets an explicit binary override path and that path is later missing or non-executable, resolution fails explicitly with a missing-override state — **no silent fallback** to another discovered binary. The UI surfaces an amber missing-override warning with a one-click `Auto로 복원` (Restore to Auto) action.
- Saving a custom binary path requires an absolute path pointing to an existing executable file on disk (rejecting relative or non-existent paths rather than persisting broken paths).

- *Rejected:* Silent fallback to `Auto` when an explicit override is missing (hides broken user configuration and launches an unintended binary); persisting relative or missing custom paths with only a passive warning.

### D3: Single Shared Resolver, Warm TTL Cache, and Explicit Rescan Invalidation

- All five lookup surfaces share the same discovery/override resolver:
  1. Harness process launch (`backend.go`, `claude.go`, `codex.go`, `agy.go`, `agy_choices.go`, `oneshot.go`)
  2. Availability & `/support/choices` (`support.go`, `agent_tools.go`)
  3. Binary identity/version gate (`harness_versions.go`)
  4. Account-slot login & single-account harness auth (`account_slot_signin.go`, `account_harness_auth.go`)
  5. AgY login fallback & usage probe (`plan_usage_agy.go`, `cmd/ws-mcp/dashboard.go`, `daemon_start.go`)
- Discovery results are held in a short-lived in-memory TTL cache so warm interactive requests (`/support/choices`, `/api/account/status`) perform zero repeated fallback directory probes/stats (`ai-docs/manuals/performance.md`). Explicit `Rescan` API calls and binary-override config mutations invalidate both the binary discovery cache and the `/support/choices` cache immediately. File-identity fingerprinting in `harness_versions.go` remains live (not cached indefinitely) so binary replacements are still detected.

- *Rejected:* Sweeping fallback directories on every `/support/choices` or `/api/account/status` call; patching only `backend.go` while leaving availability and account login on raw `exec.LookPath`.

### D4: Settings Placement, Option A UI Layout, and Onboarding Rescan (Owner `(2661)=a`, `(2662)=b`, `(2663)=a`, `(2664)=ok`)

- **Placement (`(2661)=a`):** Surface binary selection inside **Settings → Account** on each CLI harness card (Claude, Codex, AgY), backed by global config keys also visible and synchronized in the **Settings catalog**; add a `다시 탐색` (Rescan) trigger and missing-override badge/link on the **Onboarding** harness check screen (`dashboard-onboarding-harness.js`).
- **UI Layout (`(2663)=a`, `(2664)=ok`):** Use **Option A — always-visible inline dropdown row** on each Settings → Account harness card (aligned with the existing Pi runtime row):
  - Native `<select>` offering `Auto` plus every discovered candidate formatted with `(source · 추천 · version)` metadata.
  - Inline `다시 탐색` button (rescans all three CLI harnesses in one endpoint call and updates both Settings and Onboarding state) and `직접 입력` toggle (validated custom absolute path input).
  - Amber missing-override warning banner with `Auto로 복원` button when an explicit override is missing.
- **Approved Visual Reference:** `ai-docs/assets/mockups/261206/harness-binary-picker/index.html` (committed `1bda69715`, merged `bb0e48f9e` on `develop`, Option A layout).

- *Rejected:* Option B collapsed summary chip + expandable radio editor (owner chose `(2663)=a`); Settings catalog text-input-only without Settings → Account card picker (`(2661)` option b).

### D5: Global Config Keys, Additive APIs, and Compatibility Tier (`T0`)

- **Persisted config keys:** Add machine-wide `global` scope (`$WS_CONFIG_HOME/config.json` / `~/.ws/config.json`) scalar string keys for Claude, Codex, and AgY command overrides (empty string `""` = `Auto`), registered via existing `config_registry.go`, `agents-plugin-wsflow` config manifests, and `dashboard-settings-catalog.json` fields with **no new manifest schema fields**. Each backend declares its config key binding via `BackendRegistration` so common code contains no harness-name switches.
- **Additive HTTP API:**
  - Extend `/api/account/status` `harness_auth` entries with additive fields (mirroring `pi_runtime.binary_path` / `version`): configured override, resolved binary path, resolution source (`path`, `registry_path`, `heuristic`, `explicit`, `missing_override`, `not_found`), detected version (if available), and `discovered_binaries[]` (path, source, version, recommended).
  - Add `/api/account/harness-binary/rescan` (POST: invalidates discovery and `/support/choices` caches, re-probes all registered CLI harnesses including Windows live Registry `Path`, returns updated status) and `/api/account/harness-binary/select` (POST: validates `""` or absolute existing executable path, writes global config key, invalidates caches, returns updated status).
- **Compatibility Tier: `T0` (transparent, patch-allowed):**
  - *Old binary reading/writing new `~/.ws/config.json`:* `wsconfig` represents overrides as a generic map (`agents-plugin-tool/internal/wsconfig/config.go:44`), and single-key updates preserve unknown keys (`agents-plugin-tool/internal/wsconfig/resolver.go:339`). Because no new schema field is added to `config-manifest.json` or `dashboard-config-manifest.json`, older manifest decoders with `DisallowUnknownFields` (`ai-docs/manuals/config-settings-ui.md:63`, `ai-docs/manuals/release-compatibility.md:99`) are unaffected.
  - *Old frontend/client reading `/api/account/status`:* Added fields are strictly additive; existing keys and `/support/choices` response shape stay backward-compatible.
  - *New binary reading old config:* Absent keys default to `""` (`Auto`), preserving PATH-first resolution.

## Constraints

- **Implementation Conventions manuals (read before editing matching paths):**
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/wsflow-mirroring.md`
  - `ai-docs/manuals/ws-mcp.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/config-settings-ui.md`
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/frontend-typescript.md` (if touching TypeScript sources or generated bundles)
- **No harness-name branches in common code:** `TestCommonCodeHasNoHarnessNameBranch` (`agents-plugin-tool/internal/wsagent/harness_name_scan_test.go:18`) must pass. All harness-specific fallback paths and config key bindings live behind `BackendRegistration` in `claude.go`, `codex.go`, and `agy.go`.
- **Performance (`ai-docs/manuals/performance.md`):** Zero subprocesses for Windows Registry `Path` reading; warm availability reads must not repeat fallback directory probes; test and measure filesystem operations on warm vs cold/rescan paths.
- **i18n parity:** Every new user-facing UI string must be added to all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/*.json` with `wsi18n` tests passing.
- **Visual verification:** Phase 2 must compare rendered Settings → Account (Option A) and Onboarding captures in both dark and light themes side-by-side against `ai-docs/assets/mockups/261206/harness-binary-picker/index.html`.
- **Out of scope:** Pi continues using its managed runtime (`agents-plugin-tool/internal/wspiruntime/manager.go:188`); Werk is HTTP-only; Gemini is not a built-in harness in this codebase.

## Prior Art

- `BackendRegistration` seam: `agents-plugin-tool/internal/wsagent/registration.go:30`
- Windows `.cmd`/`.bat` npm shim unwrapping & tests: `agents-plugin-tool/internal/wsagent/backend.go:738`, `:794`, `agents-plugin-tool/internal/wsagent/cmdshim_test.go`
- Environment-aware `wsexec.LookPath` & Windows PATHEXT/`ErrDot` tests: `agents-plugin-tool/internal/wsexec/lookpath.go:26`, `agents-plugin-tool/internal/wsexec/gitpath_test.go:172`, `agents-plugin-tool/internal/wsexec/gitpath_windows_test.go:44`
- Global config scope & Settings catalog registration: `agents-plugin-tool/internal/wsconfig/global.go:16`, `agents-plugin-tool/internal/mcp/config_registry.go`, `ai-docs/manuals/config-settings-ui.md:34`
- Pi runtime binary status pattern & Settings Account UI: `agents-plugin-tool/internal/wsdashboard/account_pi_routes.go:28`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-account-harness.js`
- Approved interactive mockup: `ai-docs/assets/mockups/261206/harness-binary-picker/index.html`

## Phases

### Phase 1: Backend Heuristic Binary Resolver, Windows Live Registry PATH, Global Config Keys, and Unified API Wiring

**Goal:** Deliver the unified cross-platform binary discovery and override resolver, live Windows Registry `Path` lookup, T0 global config keys, and additive `/api/account/*` endpoints with full backend/cross-platform test coverage.

**Scope:**
1. **Shared resolver (`agents-plugin-tool/internal/wsexec/harnesspath.go`, platform helpers `_windows.go` / `_unix.go`):**
   - Implement PATH-first resolution (`ErrNotFound`-only fallback; preserve `exec.ErrDot` and all other errors) → Windows live Registry `Path` (`HKCU\Environment` + `HKLM\SYSTEM\CurrentControlSet\Control\Session Manager\Environment` via Win32 Registry API with `REG_EXPAND_SZ` expansion, zero subprocesses, injectable reader seam for unit tests) → bounded generic install dirs → caller-supplied per-harness dirs.
   - Support both single-winner resolution and full candidate enumeration (`discovered_binaries[]`) with source labels (`path`, `registry_path`, `heuristic`), deduplication by normalized/canonical path, and `PATHEXT` handling on Windows.
   - Implement explicit override validation (must be absolute and exist as an executable; missing explicit override returns a distinct missing-override error with zero silent fallback).
   - Add bounded in-memory TTL caching with explicit invalidation hooks so warm lookups perform zero repeated fallback stat/readdir calls.
2. **Backend registration & consumer unification (`agents-plugin-tool/internal/wsagent/`, `agents-plugin-tool/internal/wsdashboard/`, `agents-plugin-tool/cmd/ws-mcp/`):**
   - Extend `BackendRegistration` (`registration.go`) with per-harness fallback directories and command-override config key metadata declared in `claude.go`, `codex.go`, and `agy.go`.
   - Wire `backend.go` (preserving Windows `.cmd`/`.bat` npm shim unwrapping), `support.go` (availability + cache invalidation), `harness_versions.go` (preserving live file fingerprinting), `account_slot_signin.go`, `account_harness_auth.go`, and `plan_usage_agy.go` (+ `dashboard.go`/`daemon_start.go` wiring) through the unified resolver and global config override.
3. **Global config registration (T0):**
   - Register the three global scalar string command-override keys in `config_registry.go`, `agents-plugin-wsflow` config manifests (using existing schema fields only), and `dashboard-settings-catalog.json` (plus required manifest asset checks per `ai-docs/manuals/config-settings-ui.md`).
   - Invalidate binary discovery and `/support/choices` caches whenever any of these keys is modified via `/api/config/*` or `/api/account/harness-binary/*`.
4. **Additive account APIs (`agents-plugin-tool/internal/wsdashboard/`):**
   - Enrich `/api/account/status` `harness_auth` entries with configured override, resolved binary path, source, version, and `discovered_binaries[]`.
   - Add `POST /api/account/harness-binary/rescan` (invalidates caches, re-discovers all CLI harnesses, returns fresh status) and `POST /api/account/harness-binary/select` (validates `""` or absolute executable path, persists global config key, invalidates caches, returns fresh status).

**Verification:**
- Unit and race tests (`go test -race ./internal/wsexec/... ./internal/wsagent/... ./internal/wsconfig/... ./internal/mcp/... ./internal/wsdashboard/...`):
  - `PATH` precedence over Registry and heuristic directories.
  - Off-PATH discovery (Windows `%USERPROFILE%\.local\bin\claude.exe`, Codex `Programs\OpenAI\Codex\bin`, AgY app/install dirs, Unix `~/.local/bin` & `/Applications/Antigravity.app/...`).
  - Live Windows Registry `Path` discovery after initial miss without process `PATH` change or daemon restart (via injected Registry reader on all OSes + Windows-tagged tests).
  - `exec.ErrDot` preservation and CWD hijack rejection.
  - Strict missing-override behavior (no silent fallback) and rejection of relative/non-existent custom paths.
  - Windows `.cmd`/`.bat` npm shim unwrapping compatibility (`cmdshim_test.go`).
  - Warm cache zero-repeat-probe verification (`performance.md`) and immediate refresh on `Rescan` / config mutation.
  - `TestCommonCodeHasNoHarnessNameBranch` green.
  - `GOOS=windows go vet ./...` green.

### Phase 2: Settings → Account Option A Binary Picker UI, Onboarding Rescan, 11-Locale i18n, and Visual Verification

**Goal:** Implement the approved Option A Settings → Account binary picker UI, Settings catalog synchronization, Onboarding `다시 탐색` integration, full 11-locale i18n coverage, and Chromium E2E + visual parity verification against the approved mockup.

**Scope:**
1. **Settings → Account Option A binary picker (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-account-harness.js`, `dashboard-settings-account.js`, CSS per `ai-docs/manuals/dashboard-style.md`):**
   - Render the always-visible inline dropdown row (Option A) on Claude, Codex, and AgY cards aligned with the Pi runtime row:
     - Native `<select>` containing `Auto` and every entry in `discovered_binaries[]` labeled with `(source · 추천 · version)`.
     - Inline `다시 탐색` button calling `POST /api/account/harness-binary/rescan` (refreshes all 3 harnesses).
     - Inline `직접 입력` toggle with custom path input and `적용` calling `POST /api/account/harness-binary/select`, displaying inline validation errors on relative/missing paths without saving.
     - Amber missing-override warning card displaying the broken configured path and a one-click `Auto로 복원` button calling `select` with `""`.
   - Keep Settings → Account cards and Settings catalog inputs synchronized after changes from either view.
2. **Onboarding integration (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-onboarding-harness.js`):**
   - Add a `다시 탐색` (Rescan) control that calls `POST /api/account/harness-binary/rescan` and refreshes `/support/choices` and `/api/account/status` so users who just installed a CLI see it immediately without restarting the daemon.
   - Surface missing-override status distinctly (e.g. `경로 누락`) with a link to Settings → Account rather than conflating it with "not installed".
3. **11-Locale i18n (`agents-plugin-tool/internal/wsi18n/tables/*.json`):**
   - Add all new UI labels, source tags, validation errors, and catalog descriptions across all 11 locale tables (`en`, `ko`, `ja`, `zh`, etc.) so `wsi18n` parity tests pass with zero missing or unused keys.

**Verification:**
- `go test ./internal/wsi18n/...` green.
- Targeted `wsdashboard` Go and Chromium browser E2E tests covering:
  - Initial not-detected harness -> `다시 탐색` discovers new binary and updates both Settings → Account and Onboarding without daemon restart.
  - Candidate switching via Option A dropdown persists to global config and updates resolved path/badge/version.
  - Missing explicit override displays amber warning with no silent fallback, and `Auto로 복원` restores Auto resolution.
  - Relative/missing custom path is rejected with inline error; valid absolute executable path is accepted.
  - Side-by-side visual capture verification in both **dark** and **light** themes against `ai-docs/assets/mockups/261206/harness-binary-picker/index.html`.
