---
title: "하네스 CLI(Claude·Codex·Agy) 휴리스틱 바이너리 탐색 및 설정 선택 UI"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 3944006722f1f149
sage-review-completeness-reviewed: 3944006722f1f149
completed: 2026-12-06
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

The directory lists in steps 3-4 are best-effort probes, verified by fixture tests only (`(2665)`): the Codex and AgY installer locations were not confirmed against real installer artifacts, so dead entries are tolerated and may be pruned by a follow-up. A missing directory costs one stat on cold/`Rescan` paths only (warm reads are cached per D3), never changes PATH-first precedence, and cannot yield a false positive because a candidate must exist as an executable file.

- *Rejected:* Spawning `reg.exe` or PowerShell to query Windows Registry `PATH` (slow under Windows Defender/AV and violates `ai-docs/manuals/performance.md`); hardcoding `if harness == "claude"` branches in common code (violates `TestCommonCodeHasNoHarnessNameBranch`); requiring a daemon restart to pick up newly installed CLIs; confirming every install directory against real installer artifacts before implementation (`(2665)`: probes are harmless when absent).

### D2: Strict Override Semantics, Validation, and `exec.ErrDot` Preservation

- Fallback lookup in `Auto` mode triggers **only** on `exec.ErrNotFound`. `exec.ErrDot` and any other lookup error are preserved and returned without accepting the path.
- When a user sets an explicit binary override path and that path is later missing or non-executable, resolution fails explicitly with a missing-override state — **no silent fallback** to another discovered binary. The UI surfaces an amber missing-override warning with a one-click `Auto로 복원` (Restore to Auto) action.
- Saving a custom binary path requires an absolute path pointing to an existing executable file on disk (rejecting relative or non-existent paths rather than persisting broken paths). On Windows, a `.cmd`/`.bat` path must additionally pass the same shim-unwrap check `harnessCommand` applies at launch (`errShimRefused`, `agents-plugin-tool/internal/wsagent/backend.go:747-750`), so a selection that can never launch is refused at save time with the reason returned through the API. Only the structural refusal (`errShimRefused`) blocks the save. A shim whose `node` cannot be found yet (D6) is accepted, and availability/launch report the missing interpreter later, because installing Node afterwards must not require re-saving.
- A stored override that never passed the check (a hand-edited `~/.ws/config.json` holding a relative path, a non-executable file, or an un-unwrappable shim) resolves to the `missing_override` state: no lookup relative to the current directory and no fallback to Auto.
- The check is attached to the keys themselves via `wsconfig.RegisterSetCheck` (`agents-plugin-tool/internal/wsconfig/set_check.go:14`), registered at init by the package that owns the shim-unwrap check, so every writer — `/api/account/harness-binary/select`, the Settings catalog's `/api/config/set`, and MCP `config.tune` — enforces it; `""` (Auto) always passes.

- *Rejected:* Silent fallback to `Auto` when an explicit override is missing (hides broken user configuration and launches an unintended binary); persisting relative or missing custom paths with only a passive warning; validating only in the `/select` handler (the catalog input and `config.tune` would persist the paths D2 rejects).

### D3: Single Shared Resolver, Warm TTL Cache, and Explicit Rescan Invalidation

- All five lookup surfaces share the same discovery/override resolver:
  1. Harness process launch (`backend.go`, `claude.go`, `codex.go`, `agy.go`, `agy_choices.go`, `oneshot.go`)
  2. Availability & `/support/choices` (`support.go`, `agent_tools.go`)
  3. Binary identity/version gate (`harness_versions.go`)
  4. Account-slot login & single-account harness auth (`account_slot_signin.go`, `account_harness_auth.go`)
  5. AgY login fallback & usage probe (`plan_usage_agy.go`, `cmd/ws-mcp/dashboard.go`, `daemon_start.go`)
- Discovery results are held in a short-lived in-memory TTL cache so warm interactive requests (`/support/choices`, `/api/account/status`) perform zero repeated fallback directory probes/stats (`ai-docs/manuals/performance.md`). Explicit `Rescan` API calls and binary-override config mutations invalidate both the binary discovery cache and the `/support/choices` cache immediately. The invalidation hangs off the write of the override keys, not off individual endpoints, so every in-daemon writer (`/api/config/*`, `/api/account/harness-binary/select`, MCP `config.tune`) triggers it; a write from outside the daemon process is picked up at the latest when the TTL expires. File-identity fingerprinting in `harness_versions.go` remains live (not cached indefinitely) so binary replacements are still detected.
- **Candidate versions:** `harness_versions.go` records only versions that a launched process reports (`harness_versions.go:106-124`). A candidate's `version` is filled from that record when the candidate's file identity matches, otherwise from a `--version` probe that runs **only on an explicit `Rescan`**, once per candidate, and is cached by file identity (path + size + mtime). Warm and cold `/api/account/status` and `/support/choices` reads never spawn a probe; a candidate with no record and no probe result shows no version.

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
  - Keys are registered with `wsconfig.RegisterGlobalOnly` (`agents-plugin-tool/internal/wsconfig/scope.go:459`; surfaced by `configKeyEntry.GlobalOnly`, `agents-plugin-tool/internal/mcp/config_registry.go:111-119`) and resolved from the global layer only, so a committed repo or project/session config can never choose which executable a harness runs.
  - Phase 1 picks the final key names and records them in its Result (the mockup's illustrative `harness.<harness>.binary_path` is not binding). The harness-name literals must not appear in `config_registry.go`: it is scanned by `TestCommonCodeHasNoHarnessNameBranch` and the `(1881)` allowlist admits only old persisted bytes or external identifiers. The entries come from registration data or the adapter manifests instead.
  - Package boundary: `wsagent/registration.go` imports `wsdashboard`, so dashboard consumers (`account_slot_signin.go`, `account_harness_auth.go`, account routes) receive per-harness directories and key bindings through `wsdashboard.HarnessTraits` / `DaemonOptions`, not by importing `BackendRegistration`; the resolver itself lives in `wsexec`.
- **Contract over mockup names:** The mockup's field/source/endpoint names (`resolved_binary`, `binary_source`, `source_label`, `configured_missing`, sources `local_bin`/`npm_shim`/`official`, selection via `/api/config/set`; `mock-api.js:7-12,98`) are illustrative. This D5 contract governs: the card selects via `/api/account/harness-binary/select`, and Phase 2 maps the mockup's visual labels onto D5's source values (a display-only `source_label` is optional and Phase 1's call).
- **Additive HTTP API:**
  - Extend `/api/account/status` `harness_auth` entries with additive fields (mirroring `pi_runtime.binary_path` / `version`): configured override, resolved binary path, resolution source (`path`, `registry_path`, `heuristic`, `explicit`, `missing_override`, `not_found`), detected version (if available), and `discovered_binaries[]` (path, source, version, recommended).
  - Add `/api/account/harness-binary/rescan` (POST: invalidates discovery and `/support/choices` caches, re-probes all registered CLI harnesses including Windows live Registry `Path`, returns updated status) and `/api/account/harness-binary/select` (POST: validates `""` or absolute existing executable path, writes global config key, invalidates caches, returns updated status).
- **Compatibility Tier: `T0` (transparent, patch-allowed):**
  - *Old binary reading/writing new `~/.ws/config.json`:* `wsconfig` represents overrides as a generic map (`agents-plugin-tool/internal/wsconfig/config.go:44`), and single-key updates preserve unknown keys (`agents-plugin-tool/internal/wsconfig/resolver.go:339`). Because no new schema field is added to `config-manifest.json` or `dashboard-config-manifest.json`, older manifest decoders with `DisallowUnknownFields` (`ai-docs/manuals/config-settings-ui.md:63`, `ai-docs/manuals/release-compatibility.md:99`) are unaffected.
  - *Old frontend/client reading `/api/account/status`:* Added fields are strictly additive; existing keys and `/support/choices` response shape stay backward-compatible.
  - *New binary reading old config:* Absent keys default to `""` (`Auto`), preserving PATH-first resolution.

### D6: Child Process PATH for Off-PATH Binaries (Owner `(2666)=a`)

- Every launch builds the child environment from the daemon's own environment (`claude.go:703`, `codex.go:184`, `agy.go:294`, `oneshot.go:143-145`), and the Windows npm shim unwrap looks up `node` on the process PATH (`backend.go:816`). Without a change, an interpreter-dependent install found off-PATH (an npm `#!/usr/bin/env node` script in `/opt/homebrew/bin` under a GUI-launched macOS daemon; a `codex.cmd` found via the live Registry `Path` after Node was installed while the daemon ran) would show as available and then fail at launch.
- When the launched binary's resolution source is `registry_path`, `heuristic`, or `explicit`, the child's `PATH` is the daemon's `PATH` with the resolved binary's directory prepended, and on Windows also the live Registry `Path` entries (D1 step 2, from the same zero-subprocess reader). Prepended entries are deduplicated against the existing `PATH`.
- The Windows shim-unwrap interpreter (`node`) keeps its current first choice, `node.exe` beside the shim (`backend.go:814`). Its fallback goes through the shared resolver (process PATH, then live Registry `Path`) instead of raw process-PATH `lookPath` (`backend.go:816`). The shim-target parsing that keeps the install PATH chose (prior decision `8218d3d1e`) is unchanged.
- A binary resolved from the process `PATH` (`path` source) launches with the child environment exactly as today.
- The same environment rule applies to every launch surface in D3 (harness launch, one-shot, account-slot login, AgY login/usage probe), so availability and launch agree.

- *Rejected:* (b) leaving the child env unchanged and reporting a separate "interpreter not found" state, which keeps a daemon restart necessary for npm installs; (c) declaring interpreter-dependent installs out of scope, which shows them as available while they fail at launch. Accepted trade-off: off-PATH launches may see a different `node`/`git` than the daemon's own PATH would give.

### D7: `recommended` (`추천`) Is Exactly Auto's Pick (Owner `(2667)=a`)

- `discovered_binaries[].recommended` is `true` for exactly the candidate D1 `Auto` resolution would select, and for none when Auto finds nothing. There is one source of truth, and D1's PATH-first order is preserved.
- The `추천` tag in the Option A dropdown therefore marks what `Auto` launches. With an explicit override set, `recommended` still marks Auto's pick, so the user can see what `Auto로 복원` would select.
- The approved mockup's Auto rule (`discovered.find(c => c.recommended) || discovered[0]`, `ai-docs/assets/mockups/261206/harness-binary-picker/mock-api.js:64`) holds. Its sample data, which marks a per-harness-dir `codex.exe` over a Registry-PATH npm shim (`mock-api.js:29-30`), is illustrative only and does not define ranking.

- *Rejected:* (b) an advisory quality ranking (native over shim, newest version) separate from Auto, which would show `추천` on a binary Auto does not launch; (c) Auto following a quality-ranked `recommended`, which would reverse D1's PATH-first order.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for `agents-plugin-wsflow/`)
- Convention: ai-docs/manuals/ws-mcp.md (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for `agents-plugin-tool/internal/mcp/config_registry.go`, `agents-plugin-wsflow/config-manifest.json`, `agents-plugin-wsflow/agy-config-manifest.json`, `agents-plugin-wsflow/dashboard-config-manifest.json`, `agents-plugin-tool/internal/wsdashboard/config_routes.go`, `agents-plugin-tool/internal/wsdashboard/config_proposals.go`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*`)
- Convention: ai-docs/manuals/dashboard-style.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: ai-docs/manuals/frontend-typescript.md (Phase 2: extending existing classic-script `.js` assets such as `dashboard-settings-account-harness.js` stays in JS; a new independent frontend module or new pure picker logic is authored in TypeScript under `agents-plugin-tool/frontend/src/`)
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

## Prior Decisions

- 1bda69715 (2026-12-06, commit): "mock-api.js models additive /api/account/status fields, harness-binary/rescan, config/set; missing explicit path never silently falls back." — bearing: supports
- 8218d3d1e (2026-11-18, commit): "Parsing the shim's own target, not a PATH scan, keeps the install PATH chose." — bearing: constrains
- 099e468ad (2026-11-15, commit): "The requested absolute binary/version diagnostics and explicit resume --model are recorded without inventing a minimum version, enforcement mode, or empty-record default." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsexec/harnesspath.go, agents-plugin-tool/internal/wsagent/registration.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-account-harness.js, agents-plugin-wsflow/config-manifest.json |
| scope.surface | cross-module | Shared wsexec resolver consumed by wsagent and wsdashboard; additive HTTP endpoints and global configuration keys |
| scope.new_public_symbol | yes | Phase 1 extends exported BackendRegistration with directory and config-key metadata; resolver export names remain to be chosen |
| scope.new_type_contract | yes | BackendRegistration fields and additive harness_auth discovery payload and selection/rescan API contracts |
| scope.test_surface | new-files | Phase 1 calls for new resolver and Windows-tagged tests; existing agents-plugin-tool/internal/wsagent/cmdshim_test.go and internal/wsexec/gitpath_windows_test.go provide regression coverage |
| complexity.reuse_points | confirmed | Read harnessCommand/cmdShimArgv, Support.InvalidateChoices, BackendRegistration, wsexec.LookPath, global config map updates, and Pi binary status fields |
| complexity.side_effect_risk | high | Global binary selection changes launch, account login and usage-probe executable identity across harnesses |
| risk.correctness | high | PATH precedence, ErrDot preservation, explicit override failure and shim resolution must agree across five consumer groups |
| risk.fit | moderate | Backend-owned metadata must preserve the harness-name scanner boundary and existing global config/catalog conventions |
| risk.test | high | Windows Registry expansion, PATHEXT and shim execution need platform-specific coverage beyond Unix fixture tests |
| risk.security_or_contract | high | Executable selection and validation affect process execution; persisted config and additive HTTP payloads require compatibility checks |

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
   - Apply D6's child `PATH` rule on every launch surface whose binary came from `registry_path`/`heuristic`/`explicit`, and route the shim-unwrap `node` fallback through the shared resolver.
   - Mark `recommended` on exactly Auto's pick (D7).
   - Wire `backend.go` (preserving Windows `.cmd`/`.bat` npm shim unwrapping), `support.go` (availability + cache invalidation), `harness_versions.go` (preserving live file fingerprinting), `account_slot_signin.go`, `account_harness_auth.go`, and `plan_usage_agy.go` (+ `dashboard.go`/`daemon_start.go` wiring) through the unified resolver and global config override.
3. **Global config registration (T0):**
   - Register the three global scalar string command-override keys in `config_registry.go` (entries derived from registration data, no harness-name literals — D5), `agents-plugin-wsflow` config manifests (using existing schema fields only), and `dashboard-settings-catalog.json` (plus required manifest asset checks per `ai-docs/manuals/config-settings-ui.md`), each as `wsconfig.RegisterGlobalOnly` with the D2 path check attached via `wsconfig.RegisterSetCheck` (including the Windows shim-unwrap check).
   - Invalidate binary discovery and `/support/choices` caches on every write of these keys whatever the writer (`/api/config/*`, `/api/account/harness-binary/*`, MCP `config.tune`).
   - Candidate `version` per D3: matching `harness_versions.go` record, else a `--version` probe on explicit `Rescan` only, cached by file identity.
4. **Additive account APIs (`agents-plugin-tool/internal/wsdashboard/`):**
   - Enrich `/api/account/status` `harness_auth` entries with configured override, resolved binary path, source, version, and `discovered_binaries[]`.
   - Add `POST /api/account/harness-binary/rescan` (invalidates caches, re-discovers all CLI harnesses, returns fresh status) and `POST /api/account/harness-binary/select` (validates `""` or absolute executable path, persists global config key, invalidates caches, returns fresh status).

**Verification:**
- Unit and race tests (`go test -race ./internal/wsexec/... ./internal/wsagent/... ./internal/wsconfig/... ./internal/mcp/... ./internal/wsdashboard/...`):
  - `PATH` precedence over Registry and heuristic directories.
  - Off-PATH discovery (Windows `%USERPROFILE%\.local\bin\claude.exe`, Codex `Programs\OpenAI\Codex\bin`, AgY app/install dirs, Unix `~/.local/bin` & `/Applications/Antigravity.app/...`).
  - Live Windows Registry `Path` discovery after initial miss without process `PATH` change or daemon restart (via injected Registry reader on all OSes + Windows-tagged tests).
  - `exec.ErrDot` preservation and CWD hijack rejection.
  - Strict missing-override behavior (no silent fallback) and rejection of relative/non-existent custom paths and of un-unwrappable Windows `.cmd`/`.bat` shims, through each writer: `/select`, `/api/config/set`, and `config.tune`.
  - A hand-edited relative or otherwise invalid stored override resolves to `missing_override` (no CWD lookup, no fallback). A node shim saved while `node` is not yet installed is accepted, and only `errShimRefused` blocks a save.
  - Global-only resolution: a repo/project/session-scope value for an override key is neither written nor read.
  - Cache invalidation after a `config.tune` write of an override key (not only dashboard endpoints).
  - No `--version` subprocess on warm or cold `/api/account/status` / `/support/choices` reads; probes run only on `Rescan` and are reused for an unchanged file identity.
  - Windows `.cmd`/`.bat` npm shim unwrapping compatibility (`cmdshim_test.go`), plus `node` found via the live Registry `Path` when it is neither beside the shim nor on process PATH.
  - D6 child environment: off-PATH (`registry_path`/`heuristic`/`explicit`) launches get the binary's directory (and on Windows the Registry `Path` entries) prepended without duplicates, and `path`-source launches get an unchanged environment. Covered on each launch surface.
  - D7: at most one candidate is `recommended` (none when Auto finds nothing), and it equals Auto's pick, including when an explicit override is set and when the PATH winner is a shim while a per-harness-dir native binary also exists.
  - Warm cache zero-repeat-probe verification (`performance.md`) and immediate refresh on `Rescan` / config mutation.
  - `TestCommonCodeHasNoHarnessNameBranch` green.
  - `GOOS=windows go vet ./...` green.


### Result (0f1bbed63) - 2026-12-06

Implemented in `95a8b628e`, with integration/review corrections in `3f981c57f` and `0f1bbed63`.

- Added the shared bounded TTL resolver, native zero-subprocess Windows Registry reader, canonical candidate deduplication, strict missing-override behavior, PATHEXT validation, Auto-equivalent recommendation, and shared Node fallback.
- Unified built-in launch, one-shot, hosted choices, support availability, live identity/version tracking, account auth/slot sign-in, and AgY usage resolution through registration metadata and dashboard trait callbacks. Existing cmd/ws-mcp callback wiring already delegates through these updated paths.
- Final global-only keys are `dashboard.harness_binary_claude`, `dashboard.harness_binary_codex`, and `dashboard.harness_binary_agy`; empty means Auto. Existing dashboard manifest/catalog schemas are reused, and generic manifest registry loading derives the entries without new harness-name branches.
- Added key-owned validation and write invalidation, including no-op saves, Settings catalog and MCP writers. External override changes refresh at TTL expiry; support and in-flight picker caches reject stale generations.
- Added additive status/select/rescan APIs. Status never launches version probes; explicit Rescan caches probe results by live file identity. A valid shim without Node can be saved and reports its interpreter error until Node becomes available.
- Fixed a verification-discovered D6 bug: a filtered environment lacking PATH now inherits only daemon PATH before prepending the selected binary directory; explicit empty PATH stays explicit and unrelated daemon variables are excluded.

Compatibility: T0, as planned in D5. Overrides remain generic string-map entries (`internal/wsconfig/config.go:44`); single-key read/modify/write preserves other keys (`resolver.go:340-365`) and the locked writer retains raw config members (`config.go:849-865`). No manifest schema fields were added. Old binaries ignore the new keys and keep them on unrelated scalar writes; new binaries treat absent keys as Auto. Account JSON additions preserve existing fields and support response shape.

Verification:
- Full requested race command was run: `env -u WS_MCP_NAMESPACE go test -race ./internal/wsexec/... ./internal/wsagent/... ./internal/wsconfig/... ./internal/mcp/... ./internal/wsdashboard/... ./internal/wstestutil/...` — FAILED, not claimed green. It exposed the lead PATH fixture, new infinite CSS animations, and AgY child PATH bug, all corrected. It also encountered known unchanged composer VM bootstrap failures and the cumulative default 10-minute package timeout. Lead explicitly directed leaving the unrelated composer tests untouched and completing focused race checks. Full log index: `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@e5bc9667/report-paths/ff703ebc-01-harness-binary-full-race-log.md`.
- Final focused race command: `env -u WS_MCP_NAMESPACE go test -race -count=1 -timeout=5m -run 'TestHarnessBinary|TestAccountHarnessBinary|TestCmdShim|TestHarnessCommand|TestHarnessStartsGoThroughTheShimUnwrap|TestBuiltInStartSurfacesChildPathD6|TestOneShotLaunchSurfaceChildPathD6|TestAgyHostedChoicesLaunchSurfaceChildPathD6|TestSupport|TestCommonCodeHasNoHarnessNameBranch|TestLeadSpawnRunsUnderAHolder|TestEphemeralPoolCloseReturnsPromptlyOnHangingStart|TestCSSInfiniteAnimationBudget|TestReadWithWordNavServesHarnessBinaryPicker|TestSettingsScriptKeysAreInThePageTable|TestSettingsPageI18n' ./internal/wsagent/... ./internal/mcp/... ./internal/wsdashboard/...` — PASS (41.356s / 4.617s / 13.476s). Includes real writer validation/invalidation, actual child launch environments, Registry Node fixtures, and the original failing launch reproducers.
- `env -u WS_MCP_NAMESPACE go test -race -count=1 -timeout=5m ./internal/wsexec/... ./internal/wsconfig/...` — PASS (1.310s / 38.183s).
- `env -u WS_MCP_NAMESPACE GOOS=windows go vet ./...` — PASS on final code; Windows-tagged resolver tests also compile.
- Resolver measurement: cold Discover 10 stats / 1 lookup / 1 Registry read; five warm Discover plus five warm Resolve calls add zero stats/lookups/Registry reads. Eleven absent Windows directories cost eleven stats.
- Exact-base hygiene check — PASS: all 58 authored code files strictly <40,960 bytes, LF-only, zero added time.Sleep/time.After calls, `git diff --check` clean.
- Independent exact-base review: initial Important Windows extension-validation finding fixed in `3f981c57f`; subsequent review CLEAN. Final correction review CLEAN over `344f21198955f2069f5fc9166d93cabaf43a53ec..0f1bbed63f5d3328340285804af9c84977777cf3`: `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@e5bc9667/review-paths/93719f76-01-findings.md` (read in full). Earlier reports: `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@e5bc9667/review-paths/391ab7b0-01-findings.md` and `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@e5bc9667/review-paths/8a4aeb5e-01-findings.md`.

Unresolved feature findings: none. Omitted: repairing unrelated composer baseline tests and repeating the entire timed-out suite, per lead direction; native Windows execution was not available, so injected cross-platform fixtures, Windows-tagged compilation, and Windows vet provide the platform evidence.

### Phase 2: Settings → Account Option A Binary Picker UI, Onboarding Rescan, 11-Locale i18n, and Visual Verification

**Goal:** Implement the approved Option A Settings → Account binary picker UI, Settings catalog synchronization, Onboarding `다시 탐색` integration, full 11-locale i18n coverage, and Chromium E2E + visual parity verification against the approved mockup.

**Scope:**
1. **Settings → Account Option A binary picker (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-account-harness.js`, `dashboard-settings-account.js`, CSS per `ai-docs/manuals/dashboard-style.md`):**
   - Render the always-visible inline dropdown row (Option A) on Claude, Codex, and AgY cards aligned with the Pi runtime row:
     - Native `<select>` containing `Auto` and every entry in `discovered_binaries[]` labeled with `(source · 추천 · version)`. `추천` appears only on the entry with `recommended: true`, which is Auto's pick (D7). Source labels map D5's source values, not the mockup's sample source names.
     - Inline `다시 탐색` button calling `POST /api/account/harness-binary/rescan` (refreshes all 3 harnesses).
     - Inline `직접 입력` toggle with custom path input and `적용` calling `POST /api/account/harness-binary/select`, displaying inline validation errors on relative/missing paths without saving.
     - Amber missing-override warning card displaying the broken configured path and a one-click `Auto로 복원` button calling `select` with `""`.
   - Keep Settings → Account cards and Settings catalog inputs synchronized after changes from either view.
2. **Onboarding integration (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-onboarding-harness.js`):**
   - Add a `다시 탐색` (Rescan) control that calls `POST /api/account/harness-binary/rescan` and refreshes `/support/choices` and `/api/account/status` so users who just installed a CLI see it immediately without restarting the daemon.
   - Surface missing-override status distinctly (e.g. `경로 누락`) with a link to Settings → Account rather than conflating it with "not installed".
3. **11-Locale i18n (`agents-plugin-tool/internal/wsi18n/tables/*.json`):**
   - Add all new UI labels, source tags, validation errors, and catalog descriptions across all 11 locale tables (`en`, `ko`, `ja`, `zh-Hans`, `zh-Hant`, etc.; `agents-plugin-tool/internal/wsi18n/tables/`) so `wsi18n` parity tests pass with zero missing or unused keys.

**Verification:**
- `go test ./internal/wsi18n/...` green.
- Targeted `wsdashboard` Go and Chromium browser E2E tests covering:
  - Initial not-detected harness -> `다시 탐색` discovers new binary and updates both Settings → Account and Onboarding without daemon restart.
  - Candidate switching via Option A dropdown persists to global config and updates resolved path/badge/version.
  - Missing explicit override displays amber warning with no silent fallback, and `Auto로 복원` restores Auto resolution.
  - Relative/missing custom path is rejected with inline error; valid absolute executable path is accepted.
  - Side-by-side visual capture verification in both **dark** and **light** themes against `ai-docs/assets/mockups/261206/harness-binary-picker/index.html`.

### Result (0f1bbed63) - 2026-12-06

Implemented in `5ee90063d`, with CSS invariant correction in `0f1bbed63`.

- Added the approved always-visible Option A picker to Settings → Account, including unavailable CLI cards, Auto/candidate options with source/recommendation/version, validated custom paths, missing-override warning and Restore Auto, Rescan, and bidirectional Settings catalog synchronization.
- Added Onboarding Rescan, resolved binary metadata, and distinct missing-override warning with Account deep-link. Progress controls use static busy glyphs plus disabled/localized state to respect the existing infinite-animation budget.
- Authored pure picker logic and tests in TypeScript and compiled it into the production classic IIFE bundle. Existing classic renderers consume those helpers; generated-asset loading and ordering tests cover built and unbuilt checkouts.
- Added all labels and catalog descriptions to all 11 locales.

Verification:
- `npm --prefix agents-plugin-tool/frontend run verify` — PASS: TypeScript checks; 2,019 tests, 2,016 pass, zero fail, three existing skips.
- `node agents-plugin-tool/frontend/build.mjs --install` and final `node agents-plugin-tool/frontend/build.mjs --check` — PASS, 35 bundles.
- `node --test agents-plugin-tool/internal/wsdashboard/frontend-harness-binary-picker.test.js agents-plugin-tool/internal/wsdashboard/frontend-settings-search.test.js` — PASS, 14/14.
- `go -C agents-plugin-tool test ./internal/wsi18n/...` — PASS, all 11 locales; Settings page key parity and catalog/manifest tests also PASS.
- `WS_REQUIRE_FRONTEND_BUILD=1 WS_PLAYWRIGHT_MODULE=/Users/kang-sw/.npm/_npx/e41f203b7505f1fb/node_modules/playwright go test -v -run 'TestHarnessBinaryPickerBrowser|TestReadWithWordNavServesHarnessBinaryPicker|TestHarnessBinaryPickerShipsInSettingsBundle|TestGeneratedAssetEmbedSmoke' ./internal/wsdashboard` (cwd agents-plugin-tool) — PASS. Chromium exercises real daemon HTML/CSS/JS with deterministic account/support API fixtures: candidate selection, catalog sync, rescan/new availability, missing override/Restore Auto, invalid custom paths, and Onboarding deep-link. Real persistence and shared writer validation are covered separately by Go backend tests.
- CSS infinite-animation invariant and its rejection test — PASS after correction; Chromium recaptured after correction, zero unexpected console/page errors.
- Visual reference source: `ai-docs/assets/mockups/261206/harness-binary-picker/index.html`. Side-by-side comparisons of rendered reference captures:
  - compared `/Users/kang-sw/.cache/ws@kang-sw-devenv/dashboard/slots/agy/agy-2b0b7a68/.gemini/antigravity-cli/brain/4bca17bb-1eb1-4363-8512-c8b86c022beb/scratch/visual-verify/live-settings-dark.png` vs `/Users/kang-sw/.cache/ws@kang-sw-devenv/dashboard/slots/agy/agy-2b0b7a68/.gemini/antigravity-cli/brain/4bca17bb-1eb1-4363-8512-c8b86c022beb/scratch/visual-verify/mockup-settings-dark.png`: match.
  - compared `/Users/kang-sw/.cache/ws@kang-sw-devenv/dashboard/slots/agy/agy-2b0b7a68/.gemini/antigravity-cli/brain/4bca17bb-1eb1-4363-8512-c8b86c022beb/scratch/visual-verify/live-settings-light.png` vs `/Users/kang-sw/.cache/ws@kang-sw-devenv/dashboard/slots/agy/agy-2b0b7a68/.gemini/antigravity-cli/brain/4bca17bb-1eb1-4363-8512-c8b86c022beb/scratch/visual-verify/mockup-settings-light.png`: match.
  - compared `/Users/kang-sw/.cache/ws@kang-sw-devenv/dashboard/slots/agy/agy-2b0b7a68/.gemini/antigravity-cli/brain/4bca17bb-1eb1-4363-8512-c8b86c022beb/scratch/visual-verify/live-onboarding-dark.png` vs `/Users/kang-sw/.cache/ws@kang-sw-devenv/dashboard/slots/agy/agy-2b0b7a68/.gemini/antigravity-cli/brain/4bca17bb-1eb1-4363-8512-c8b86c022beb/scratch/visual-verify/mockup-onboarding-dark.png`: match.
  - compared `/Users/kang-sw/.cache/ws@kang-sw-devenv/dashboard/slots/agy/agy-2b0b7a68/.gemini/antigravity-cli/brain/4bca17bb-1eb1-4363-8512-c8b86c022beb/scratch/visual-verify/live-onboarding-light.png` vs `/Users/kang-sw/.cache/ws@kang-sw-devenv/dashboard/slots/agy/agy-2b0b7a68/.gemini/antigravity-cli/brain/4bca17bb-1eb1-4363-8512-c8b86c022beb/scratch/visual-verify/mockup-onboarding-light.png`: match.
- Final independent review CLEAN: `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@e5bc9667/review-paths/93719f76-01-findings.md`.

Unresolved feature findings: none. Omitted: unrelated pre-existing composer/voice/Pi mock failures were not changed; the full-suite limitation is recorded in Phase 1. Screenshot artifacts remain in the named scratch directory. No merge, push, or worktree release was performed.
