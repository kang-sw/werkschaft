---
guide_summary: Werkschaft product map covering Dashboard pages, Settings sections and config prefixes, Companion destination groups, Desktop app, remote/LAN access, Task Manager, extensions, and HTTP API families.
---

# Werkschaft Product and Surface Map

Reference for Werkschaft's Dashboard UI layout, Settings section-to-config
mapping, Desktop shell, remote and LAN access, Task Manager, extensions, and
HTTP API families. Treat `config.list` and `config.get` as authoritative for
exact key descriptions, accepted values, defaults, and scopes, and `doc` as
authoritative for live MCP tool schemas and role visibility.

For Companion activation levels, Puppeteer, VRM avatar replacement, packs, and
Rig Studio, read `infra.read(name: "wsflow-guide-companion-and-vrm")`.

## Dashboard Pages and Views

| Route / surface | Purpose | Notes |
|---|---|---|
| `/` | Home shell, session rail, onboarding/guide card, memos, usage, alerts | Hosts framed views, global rail, and modals |
| `/s/<reply-id>` | Session workspace | Panels (`daemon.ui` `select_panel`): `convo` (`conversation`), `board`, `files`, `term` (`terminal`), `git`, `overview`, `ticketmap` |
| `/w/<worktree>` | Worktree workspace view | Parallel mode and per-worktree session management |
| `/settings` | Settings page or modal | Scope precedence: `session` > `project` > `repo` > `global` > `builtin`; machine-global panels ignore scope/filter chrome |
| `/insights` | Session and usage insights | Overview, background analysis jobs, and downloadable reports |
| `/companion/studio` | Companion Rig Studio | Standalone VRM clip, pose, and state-machine authoring page |
| `/tracker/<store>` | Tracker boards, wikis, and store support | Top-level lead and support conversation surfaces |
| `/pwa/` | Mobile / LAN web app shell | Companion and Remote Chat entry point |
| Task Manager modal | Live host CPU/memory and local process list | Read-only local-only snapshot via `GET /api/tasks/snapshot` |

- **UI navigation (`daemon.ui`):** inspect live tabs and refs via
  `daemon.tabs` and `daemon.dom` first; check `doc` for `daemon.ui` actions
  and arguments.
- **`open_settings` sections:** accepts every Effective UI Destination ID in
  the Settings table below, plus legacy alias `profiles` (redirects to
  `execution`).

## Settings Sections and Config Prefix Map

Canonical catalog section IDs come from the Settings catalog; the Settings
sidebar groups and remaps several entries into effective UI destination
sections. Use `config.list` for individual knob descriptions and `config.tune`
for writes.

| Effective UI Destination | Nav Group | Canonical Catalog Section(s) | Config Prefixes / Keys | Notes |
|---|---|---|---|---|
| `account` | `account-auth` | `account` | `agent.werk_endpoints` | Provider credentials, account slots, Werk endpoints (machine-global) |
| `http_auth` | `account-auth` | — | — | Panel-only; HTTP credential profiles and OAuth grants (machine-global) |
| `voice` | `account-auth` | `dashboard` | `dashboard.voice_*` | Speech-to-text backends, models, push-to-talk ducking, chunking (machine-global) |
| `tiers` | `agents-models` | `tiers` | `agents.tier` | Per-harness model tier matrix |
| `tier_routing` | `agents-models` | `tier_routing` | `agent.tier_routing*`, `agent.reject_bare_spawn_tier` | Cross-harness tier routing graph, badges, and guidance |
| `agents` | `agents-models` | `agents` | `workflow.prefer_subagent`, `agent.child_waiting_days`, `agent.worker_supervisor*`, `agent.werk_web_*`, `agent.profile.*`, `prepare.*` | Delegation defaults, prepare mode, worker supervisor, Werk web search/research |
| `workflow` | `workflow` | `workflow` | `workflow.*`, `bootstrap_alarm` | Language, workflow mode (`wsflow`/`vanilla`), whiteboard/tracker toggles |
| `execution` | `workflow` | `execution` | `exec.lock_*`, `exec.race_group_*`, `computer_use.*`, `code_index.*`, `worktree.*`, `worktree_pool`, `git.*` | Exec lock profiles, code index, worktrees, merge guards (`profiles` redirects here) |
| `compaction` | `workflow` | `compaction` | `compaction.*` | Lead and worker compaction modes, thresholds, idle nudges |
| `review` | `workflow` | `review` | `review.*`, `sage_review*`, `ticket_review_auto_ack`, `review_phase` | Sage ticket review gates, review phase, watermark policy |
| `prompts` | `workflow` | `prompts` | `prompt.*`, `preference.*`, `agent.harness_instructions.*` | Prompt overrides, standing preferences, harness instructions |
| `appearance` | `appearance` | `appearance` | `dashboard.companion_messenger_theme` | Theme, badge style, and Messenger window color preset |
| `scenery` | `appearance` | `companion`, `appearance` | `dashboard.companion_stage_scene*`, `dashboard.companion_window_mode`, `dashboard.weather_*` | 3D stage scenery, window mode, weather backdrop, ShaderPack dev folders (machine-global; active at any companion level) |
| `companion` | `companion` | `companion` | `dashboard.companion_level`, `dashboard.companion_director`, `dashboard.companion_agent_*`, `dashboard.companion_body_tier`, `dashboard.companion_work_tier` | Companion General: activation level, Brain & Puppeteer tiers, agent director limits (machine-global) |
| `companion_avatars` | `companion` | `companion` | `dashboard.companion_pack`, `dashboard.companion_sources` | Avatars & Packs: active VRM pack, direct `.vrm` upload, sources, `.zip` import (machine-global) |
| `companion_soul` | `companion` | `companion` | `dashboard.companion_soul`, `dashboard.companion_soul_dir` | Soul & Memory: `persona.md`, `profile.md`, approvals, episodes, ZIP sync (machine-global) |
| `hosted` | `system-adapters` | `hosted` | `hosted.*`, `codex.app_server_multiplexer`, `agent.keep_awake_during_turns`, `agent.quota_continuation`, `agent.git_search_roots`, `exec.native_tool_removal`, `fs.native_tool_removal`, `mcp.code_mode` | Hosted session runtime, multiplexers, native tool cutovers, code mode |
| `adapters` | `system-adapters` | `claude`, `agy`, `dashboard`, `account` | `claude.*`, `agy.*`, `dashboard.*`, `agent.disabled_harnesses` | Harness adapter tabs (`claude`, `agy`, `dashboard`) and disabled-harness policy; excludes `dashboard.*` keys routed to `voice`, `extensions`, `appearance`, `scenery`, and `companion*` |
| `extensions` | `system-adapters` | `dashboard` | `dashboard.extension_sources` | Extension marketplace sources, installed plugins, local dev extensions (machine-global) |
| `about` | `system-adapters` | — | — | Panel-only; runtime version, third-party notices, signed Desktop app updates (machine-global) |

## Companion Key-Family Destination Map

Active `dashboard.companion_*` settings grouped by effective UI destination
(deprecated legacy 2D/toggle keys and private `dashboard.companion_work_binding`
excluded; `dashboard.companion_work_binding` is set from the Messenger model
picker):

| Effective UI Destination | Canonical Catalog Section | Companion Key Families | Scope and Purpose |
|---|---|---|---|
| `appearance` | `appearance` | `dashboard.companion_messenger_theme` | Global; Messenger window and compact conversation color theme |
| `companion` | `companion` | `dashboard.companion_level`, `dashboard.companion_director`, `dashboard.companion_agent_*`, `dashboard.companion_body_tier`, `dashboard.companion_work_tier` | Global; activation level (`off`/`messenger`/`avatar`), Brain & Puppeteer tiers, Puppeteer rate caps |
| `companion_avatars` | `companion` | `dashboard.companion_pack`, `dashboard.companion_sources` | Global; active 3D VRM pack selection, `.vrm`/`.zip` import, official and remote pack sources |
| `companion_soul` | `companion` | `dashboard.companion_soul`, `dashboard.companion_soul_dir` | Global; active Portable Soul ID, custom Soul directory, persona/profile/episodes/sync |
| `scenery` | `companion` | `dashboard.companion_stage_scene*`, `dashboard.companion_window_mode` | Global; 3D stage scene, camera view, time of day, quality, rail window mode (paired with `dashboard.weather_*` from catalog `appearance`) |

## Desktop App, Remote Access, Task Manager, and Extensions

- **Desktop App (Electron shell):**
  - Connects to the daemon on its verified `http://127.0.0.1:<port>/` loopback
    origin, starting or upgrading the bundled daemon automatically when a newer
    SemVer version is installed. Menu actions include **Connection -> Retry**,
    **Connection -> Replace background service (same version)**,
    **Copy Browser Login Link to Clipboard**, and release DevTools
    (`Cmd+Option+I` on macOS, `Ctrl+Shift+I` on Windows, or `F12`).
  - **Two lifetimes:** closing the window hides to the system tray;
    **Close Werkschaft** exits the desktop UI while keeping the daemon and live
    sessions running; **Quit Werkschaft and Stop the Background...** stops all
    sessions, exec jobs, and the daemon after confirmation.
  - Native OS notifications fire for blocking execution approval waits and
    explicit `call_user` alerts (including while hidden in the tray). Signed
    installations offer stable/canary app update controls in `Settings > About`.
- **Remote / LAN Access and Remote Chat:**
  - Controlled by `dashboard.port` and global-only `dashboard.lan_enabled`
    (inspect current values and defaults with `config.get` / `config.list`).
    When `dashboard.lan_enabled` is off, the dashboard is loopback-only;
    enabling it exposes the dashboard on LAN interfaces behind a persistent
    access token shown only to a viewer on the same machine, in the
    dashboard's Settings menu. Toggling takes effect at
    the next session start via graceful daemon replacement.
  - Remote Chat (`/api/remote/*`) pairs mobile/PWA viewers to eligible hosted
    sessions through the daemon's remote bridge. Host-sensitive surfaces
    (Task Manager, Extensions, HTTP Auth, clipboard, and dev routes) remain
    restricted to loopback viewers.
- **Task Manager and Exec Locks:**
  - Read-only local process and host telemetry modal backed by
    `GET /api/tasks/snapshot`, alongside live lock-pool state and daemon metrics
    (`/api/locks`, `/api/locks/metrics`, `/api/self/metrics`).
- **Extensions:**
  - Configured in `Settings > Extensions` (`extensions`, global-only) using
    `dashboard.extension_sources` (up to 16 `https`/`ssh` git repositories or
    `https` `.zip` archives holding `ws-extension-marketplace/v1`). Supports
    on-demand fetch/install, local dev registration, enable/restart/run-mode
    controls, per-extension config and credentials, sandboxed panel frames, and
    loopback-only ingress under `/api/ext/*`.

## HTTP API Families

All browser routes sit behind the daemon's access guard (loopback session
cookie or LAN token, DNS-rebinding host checks in loopback mode, and
same-origin checks on writes). Sensitive host-management routes are loopback-only.

| Route Family | Scope / Domain | Key Capabilities |
|---|---|---|
| `/health`, `/shutdown`, `/auth/*` | Daemon lifecycle and authentication | Health/startup checks, graceful stop, cookie/token exchange, login links |
| `/events`, `/rail/*`, `/s/*`, `/w/*`, `/holders/*`, `/api/conv/search` | Sessions, rail, and history | Live SSE/WS streams, rail layout/memos/usage, session messaging, worktree/holder control, conversation search |
| `/api/config/*`, `/api/account/*`, `/api/http-auth/*`, `/api/voice/*` | Settings, accounts, and voice | Config snapshots/mutations/transfer/tier-routing, provider accounts, HTTP auth/OAuth, speech-to-text |
| `/api/companion/packs/*`, `/api/companion/sources/*`, `/api/companion/authoring/*` | Companion VRM packs and authoring | Catalog, direct `.vrm` upload (`import-vrm`), `.zip` validate/import, remote sources, fork/clips/state-machine, authoring guide & schemas |
| `/api/companion/soul*`, `/api/companion/memory/*`, `/api/companion/agents`, `/api/companion/brain*`, `/api/companion/studio/*`, `/api/companion/focus`, `/api/companion/knock` | Companion Brain, Soul, and Studio | Persona/profile docs, memory approval queue, episodes, ZIP export/import, resolved agent tiers, Brain & Rig Studio routes |
| `/api/scenery/packs/*`, `/api/weather/*` | Scenery and weather | ShaderPack catalog/dev folders/events, weather state and city lookup |
| `/api/extensions/*`, `/api/ext/*` | Extensions | Extension marketplace sources, local dev registration, lifecycle/config/auth, chat plugins, loopback ingress |
| `/api/remote/*` | Remote Chat bridge | Remote pairing, bridge status, and remote session streaming |
| `/api/insights/*`, `/tracker/*`, `/api/alerts/*`, `/api/about*`, `/api/release-notes` | Insights, trackers, alerts, and info | Usage insight jobs/reports, tracker/wiki operations, alert history/dismissal, about/notices/release notes |
| `/api/tasks/snapshot`, `/api/locks*`, `/api/self/metrics`, `/api/computer-use*`, `/api/catalog*`, `/debug/pprof/*` | Telemetry, locks, and diagnostics | Task Manager snapshot, exec lock pool and metrics, self metrics, computer-use setup, catalog consent, local pprof |
