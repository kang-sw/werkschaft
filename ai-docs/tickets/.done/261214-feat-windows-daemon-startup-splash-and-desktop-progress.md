---
title: "Windows 데몬 부팅 네이티브 스플래시(1단계) 및 Electron 데스크톱 부팅 진행 표시"
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: a949e23bbfdc8df4
completed: 2026-12-14
---

# Windows Native Daemon Startup Splash (Phase 1) and Electron Desktop Startup Progress

## Background

On Windows corporate machines running heavy endpoint security software (such as AhnLab V3), Werkschaft daemon cold startup can take tens of seconds across two distinct startup intervals (`261203-feat-daemon-startup-observability-and-quick-wins` recorded +47s pre-endpoint and ~77s post-listen before optimizations):
1. **Pre-HTTP startup (`StartDaemon` in `agents-plugin-tool/internal/wsdashboard/daemon_start.go`):** `dashboard.lock` acquisition, SQLite `wsmeta.Open`/`Cutover`/`Load`, subsystem initialization (`openAudit`, `openConvIndex`, `openExtensions`), and `startAgents` -> `Runner.StartForPublication` (`Holders.Scan` + `<-r.rejoined`), concluding with `writeEndpoint` + `d.server.Serve`.
2. **Post-HTTP background readiness (`cmd/ws-mcp/dashboard.go:537-688` and `internal/wsdashboard/daemon_runtime.go:290-332`):** `wsmailbox.OpenPersistent`, `openHostedExecWithHolders` (`execReady`), `openUserCommands` (`userCmdsReady`), `alarmsHost.open`, `openCron` (`cron.markReady()`), trackers (`dashboardCommand_total`), racing in parallel with `d.poll`'s `initial_index_refresh` (`Daemon.InitialRefreshDone()`).

Currently, CLI-started daemons on Windows display zero visual feedback during cold startup, and Electron Desktop's `CONNECT_VIEW` (`agents-plugin-tool/desktop/ui/index.html:14-21`) shows only a static `"Connect to your dashboard"` idle card while waiting for `/health`, making slow cold starts appear hung.

## Decisions

- **`(3858)=b` (confirmed 2026-12-14) — Phase 1 scope (Windows standalone pure-Go Win32 splash + Electron Desktop startup progress; macOS/Linux standalone OS splash deferred to Phase 2):**
  - **Standalone pure-Go Win32 native splash helper (`//go:build windows`, zero CGO):**
    - Implemented as an internal subcommand of `ws-mcp` (invoked by the daemon against its own `os.Executable()` so the helper binary version always matches the daemon).
    - Uses pure-Go `golang.org/x/sys/windows` and lazy Win32 DLL procs (`user32.dll`, `gdi32.dll`, `kernel32.dll`) on an OS-locked thread (`runtime.LockOSThread()`), with zero CGO.
    - **Non-focus-stealing, DPI-aware dark-theme card:** Borderless window created with `WS_EX_NOACTIVATE | WS_EX_TOOLWINDOW | WS_EX_TOPMOST` and displayed via `ShowWindow(SW_SHOWNOACTIVATE)` so it never steals keyboard focus or clutters the taskbar, styled in Werkschaft's dark tonal palette (`dashboard-style.md`), showing app title, live human-readable stage text, and step/indeterminate progress.
    - **Event-driven pipe push + 200–300 ms grace delay:** The daemon pushes structured startup stage events over a short-lived pipe (Win32 named pipe or stdin pipe; zero disk polling) as real phases advance (`lock`, `metadata`, `subsystems`, `agents`, `server`, `index`, `ready`). The splash waits ~250 ms (`200–300 ms` grace) before showing its window so fast warm starts never flash a splash window.
    - **Fully-loaded auto-close & crash-safe exit (CLI standalone):** For standalone CLI startup, the daemon emits the final close/ready signal only after **both** `<-daemon.InitialRefreshDone()` AND post-`StartDaemon` setup (`dashboardCommand_total`: `execReady`, `userCmdsReady`, `alarmsHost`, `cron.markReady()`, trackers) complete. If the daemon exits/crashes or closes the pipe early (EOF/broken pipe), the helper immediately destroys its window and exits—never stranding an orphan splash window. Splash launch/write errors are strictly non-blocking and non-fatal so splash problems can never delay or abort daemon boot.
    - **Suppression guards (no unwanted popups):** Suppress the standalone Win32 splash whenever ANY of the following holds:
      1. Non-interactive Windows session (Session 0 via `ProcessIdToSessionId`, or inactive/non-interactive desktop);
      2. `CI` is set, or SSH env vars (`SSH_CONNECTION`, `SSH_CLIENT`, `SSH_TTY`) are set;
      3. `WS_MCP_DAEMON_NO_SPLASH=1` is set (also set by `scripts/dev.py` on dev reload);
      4. Launched by Electron Desktop (`--desktop-start` flag OR explicit Electron env var — suppressing on `--desktop-start` ensures even older Electron builds never trigger a duplicate Win32 splash);
      5. Direct Go unit tests calling `wsdashboard.StartDaemon(...)` (splash spawning stays gated in CLI `dashboardServeCommand` / opt-in progress hook, never spawning GUI processes from bare `StartDaemon`).
  - **Deferred to Phase 2:** Native standalone macOS (AppKit/osascript/helper) and Linux (GTK/Wayland/X11) splash helpers are explicitly deferred to a separate follow-up ticket.
- **`(3894)=a` (confirmed 2026-12-14) — Electron Desktop `CONNECT_VIEW` progress & transition timing:**
  - While Electron Desktop starts or connects to the daemon (`daemon-launch.cjs`, `daemon-starter.cjs`, `runtime-manager.cjs`, `main.cjs`), display live startup stage progress in `CONNECT_VIEW` (`desktop/ui/index.html`, `desktop/ui/recovery.js`, via an additive local IPC channel e.g. `ws:local:startup-progress` in `local-preload.cjs` / `local-pages.cjs`) across the pre-HTTP startup stages (`lock`, SQLite `metadata`, `subsystems`, `agents`/holder reattach).
  - As soon as the daemon HTTP server opens (`/health` returns HTTP 200 and `/auth/cookie` completes), Electron transitions **immediately** to the dashboard view (preserving fast perceived entry via metadata snapshot hydration), while background initialization (`initial_index_refresh`, mailbox/exec/cron) continues asynchronously.
  - CLI standalone Win32 splash continues waiting until full load (`InitialRefreshDone()` + `dashboardCommand_total`) completes.
- **`(3920)` (auto-confirmed 2026-12-14, technical) — Splash helper placement, subcommand, pipe, and event schema:**
  - New package `agents-plugin-tool/internal/wssplash/` owns the stage event type + newline-delimited JSON codec, the suppression-guard evaluation (pure functions over injected env/session probes, testable on every OS), the launcher (spawns `os.Executable() startup-splash` with `exec.Cmd` stdin pipe), and the Win32 window (`splash_windows.go`, `//go:build windows`) with a `!windows` no-op stub. `cmd/ws-mcp/main.go` only adds the `startup-splash` case dispatching to `wssplash.Main(os.Stdin)`, matching the existing dash-named internal subcommands (`lock-supervisor`, `holder`).
  - Transport: the helper's anonymous stdin pipe (one JSON object per line, e.g. `{"stage":"metadata","seq":2,"total":7}` with `stage` ∈ `lock|metadata|subsystems|agents|server|index|ready`). The OS closes the pipe when the daemon exits or crashes, so EOF is the orphan-exit signal without extra liveness polling.
  - `internal/wsdashboard` exposes only a dependency-free progress hook (a `func(stage string)`-style callback on its start options) and does not import `wssplash`; `cmd/ws-mcp` wires the hook to the splash launcher and/or the Electron progress writer.
  - Over `cmd/ws-mcp/splash_windows.go` - keeps the guard matrix and codec unit-testable outside `package main` and cross-OS, while the Phase 2 macOS/Linux helpers get one home. Over a Win32 named pipe - a named pipe needs a unique name, an ACL, and connect/handshake code, and adds an attack surface, while an inherited anonymous pipe gives the same zero-disk push with automatic EOF on daemon death.
- **`(3921)` (auto-confirmed 2026-12-14, technical) — Electron pre-HTTP progress transport (T0):**
  - New Electron `daemon-launch.cjs` sets the opt-in env `WS_MCP_DAEMON_START_PROGRESS=1` alongside the existing `WS_MCP_DAEMON_START_SERVE=1`. `daemonStartWithEnsure` consumes and unsets it (same pattern as `consumeDaemonServeEnvironment`, so successors and children never inherit it).
  - Only in the in-process `daemonStartServe` path (where `serving.output` duplicates the caller's stdout pipe), the daemon's progress hook writes newline-delimited `{"startup_progress":{"stage":"<stage>","seq":n,"total":7}}` lines to `serving.output`. A mutex serializes them with the single terminal outcome line, nothing is written after the outcome or after `serving.output.Close()`, and a write error disables further progress (fail-open). These lines never carry an `outcome` key. `daemon-starter.cjs` already `continue`s past JSON lines whose `outcome` is not a terminal value, so older starters ignore them. The new starter forwards them through an `onProgress` callback to `ws:local:startup-progress`.
  - `--desktop-start` also sets `WS_MCP_DAEMON_NO_SPLASH=1` in the daemon-start process env before `Ensure`, so both the in-process daemon and any detached `SpawnDetached` successor (which inherits `os.Environ()`, `spawn_launch_windows.go:67`) suppress the Win32 splash.
  - Detached fallback (`serving == nil`: image or job-lifetime gates refuse in-process serve) and older daemons emit no progress lines, and `CONNECT_VIEW` shows its existing indeterminate connecting state. Uncertainty: how often Electron hits the detached fallback on Windows is not measured; streaming from a detached child would need an extra inherited handle across the breakaway spawn and is out of Phase 1 scope.
  - Over stderr progress lines - the starter keeps stderr only as a bounded diagnostic tail (`tailCollector`) and in-process serve redirects stderr to `dashboard.stderr.log`. Over a new CLI flag - `flag.ExitOnError` breaks older binaries. ws-mcp-launcher.py never sets the env, so its stdout contract is untouched.
- **Compatibility tier: T0 (transparent).**
  - Cross-version controls between Electron/launchers and `ws-mcp` use **environment variables** (e.g. `WS_MCP_DAEMON_NO_SPLASH=1`, opt-in progress signaling env) and existing `--desktop-start`, never new required CLI flags passed to arbitrary `daemon-start` binaries (`flag.ExitOnError` in `cmd/ws-mcp/proxy.go:518` and `dashboard.go:54` exits 2 on unknown flags).
  - The internal Win32 splash subcommand is invoked exclusively on the daemon's own `os.Executable()` (same binary version).
  - `ws-mcp-launcher.py` stdout parsing (`WS_EXECUTABLE_IDENTITY` + single outcome JSON) remains untouched. New Electron talking to an older daemon receives no progress events and falls back cleanly to the existing connecting UI; old Electron talking to a new daemon already passes `--desktop-start`, automatically suppressing the standalone Win32 splash.
  - Zero changes to `/mcp` hello, MCP tool schemas/arguments, or SQLite/ring on-disk schemas.
- **Rejected:**
  - `(3858)` option `a` (shipping all three OS native splash helpers in one phase) — macOS/Linux split to Phase 2 to keep Windows Phase 1 focused and independently verifiable.
  - `(3858)` option `c` (Electron progress only without CLI standalone Win32 splash) and `d` (idea-only deferral).
  - `(3894)` option `b` (holding Electron `CONNECT_VIEW` until full background `InitialRefreshDone` + exec/cron completion) — unnecessarily slows perceived desktop entry once `/health` is ready to render from the metadata snapshot.
  - Adding new CLI flags passed from Electron/launcher to arbitrary `daemon-start` binaries — breaks older binaries under `flag.ExitOnError`.
  - Disk-file polling for splash progress — violates `performance.md` (Windows V3 per-file syscall overhead).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)
- **Zero CGO & cross-compile safety:** Pure-Go Win32 calls strictly isolated behind `//go:build windows` with no-op stubs on non-Windows platforms so Linux/macOS builds and `GOOS=windows GOARCH=amd64 go build ./...` stay green with `CGO_ENABLED=0`.
- **Zero disk polling (`ai-docs/manuals/performance.md`):** Stream stage events solely through in-memory channels / pipes (no temp status files or polling loops touching disk).
- **Non-blocking & fail-open:** Startup stage reporting must use non-blocking sends or bounded timeouts so a slow/failed splash helper or disconnected progress pipe can never block, slow down, or abort daemon boot, and the helper must always terminate cleanly on pipe EOF / daemon exit.
- **Deterministic tests (`ai-docs/manuals/testing.md`):** Inject fake clock/grace timers, in-memory pipes, and suppression environment hooks so Go and Electron unit tests verify every stage transition, grace-period suppression, orphan-exit on EOF, and suppression guard with zero raw `time.Sleep` and zero real GUI windows spawned during `go test`.
- **Remote test execution:** Run Go builds, Windows cross-compile (`GOOS=windows GOARCH=amd64 go build ./...`), `go vet`, and `-race` tests on `w5090` via `ws/exec.locked(profile: "w5090", sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow"], sync_mode: "incremental")` with `export PATH="$HOME/sdk/go/bin:$PATH"; GOMAXPROCS=8` and `go test -p 2 -parallel 4`, alongside Electron unit tests.

## Prior Art

- `agents-plugin-tool/cmd/ws-mcp/main.go:22-87`, `dashboard.go:45-688`, `proxy.go:491-634`, `daemon_start_serve.go`, `daemon_start_serve_windows.go`.
- `agents-plugin-tool/internal/wsdashboard/daemon_start.go:31-641,708-736`, `daemon_runtime.go:290-332,590-595` (`InitialRefreshDone()`), `internal/wsstate/startup_phase.go`.
- `agents-plugin-tool/internal/wsdashboard/fs_clipboard_windows.go`, `priority_windows.go`, `spawn_windows.go` (existing pure-Go `//go:build windows` `user32.dll`/`kernel32.dll` lazy-proc patterns).
- `agents-plugin-tool/desktop/electron/{main,runtime-manager,daemon-connect,daemon-launch,daemon-starter,local-pages,local-preload}.cjs`, `desktop/ui/{index.html,recovery.js}`.
- `scripts/dev.py:530` (dev reload daemon invocation).

## Prior Decisions

- 263111ba (2026-12-13, commit): "The line protocol closes caller pipes and unrefs a serving child after its outcome; detached:true creates a POSIX session and avoids libuv kill-on-close job assignment on Windows." — bearing: constrains
- 1904f32a (2026-12-09, commit): "Keep production pricing startup unchanged through a private startup callback; standard indexed/page fixtures omit pricing and specialized tests can inject a local service" — bearing: constrains
- 261203-feat-daemon-startup-observability-and-quick-wins (2026-12-03, commit): "Capture executable hashing before singleton acquisition but emit its retained measurement only after successful StartDaemon, preserving lock-loser diagnostics." — bearing: constrains
- e5dfa9a2 (2026-11-25, commit): "Native contract: __werkschaftRecovery(payload|null), __werkschaftRecoveryNotice(text); actions posted as werkschaft:recovery:<retry|open-logs|copy-diagnostics>" — bearing: constrains
- b2e6cebe (2026-11-24, commit): "The real daemon-start regression failed before the fix at the default startup deadline. After the fix it started a healthy daemon under the parent's lock." — bearing: constrains
- 261214-feat-rationale-query-bound-and-sqlite-cache (2026-12-14, Decisions): "In hosted daemon mode, after daemon startup and session restoration settle, trigger a delayed idle (30–60s post-boot) low-priority single-flight background warm-up" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/cmd/ws-mcp/{main,dashboard,proxy,daemon_start_serve,daemon_start_serve_windows}.go, agents-plugin-tool/internal/wsdashboard/{daemon_start,daemon_runtime}.go, agents-plugin-tool/internal/wssplash/ (new, `(3920)`), agents-plugin-tool/desktop/electron/{daemon-launch,daemon-starter,daemon-connect,daemon-lifecycle,runtime-manager,main,local-pages,local-preload}.cjs, agents-plugin-tool/desktop/ui/{index.html,recovery.js}, scripts/dev.py |
| scope.surface | cross-module | cmd/ws-mcp startup/subcommand, wsdashboard lifecycle, internal Win32 splash helper, Electron preload/local-pages IPC ws:local:startup-progress, and scripts/dev.py |
| scope.new_public_symbol | yes | Startup progress hook on wsdashboard start options, new internal/wssplash package exports, `startup-splash` subcommand, env `WS_MCP_DAEMON_START_PROGRESS`; additive preload/IPC channel ws:local:startup-progress |
| scope.new_type_contract | yes | Structured startup progress event type/JSON line schema for Win32 splash pipe and Electron ws:local:startup-progress IPC |
| scope.test_surface | existing | agents-plugin-tool/cmd/ws-mcp/{dashboard_startup_test,dashboard_test,daemon_start_test}.go, agents-plugin-tool/internal/wsdashboard/{daemon_test,spawn_detach_windows_test,spawn_electron_windows_test}.go, agents-plugin-tool/desktop/test/{daemon-launch.test,daemon-publish.test,local-pages.test,recovery.test,runtime-manager.test}.cjs plus new agents-plugin-tool/internal/wssplash tests |
| complexity.reuse_points | confirmed | Verified wsstate.BeginStartupPhase, wsdashboard.Daemon.InitialRefreshDone, ws-mcp daemon-start/dashboardServeCommand, spawn_windows.go lazy-DLL patterns, and desktop/electron/local-pages.cjs + recovery.js |
| complexity.side_effect_risk | moderate | Startup progress pipe/stdout handling and child splash process launch sit on daemon boot and Electron launcher outcome parsing critical paths |
| risk.correctness | moderate | Dual-completion barrier (InitialRefreshDone plus dashboardCommand_total), 200-300 ms grace timer cancellation, and orphan-exit on pipe EOF have timing edge cases |
| risk.fit | moderate | Progress delivery must work across both in-process daemonStartServe and detached ws-mcp dashboard spawns without breaking WS_EXECUTABLE_IDENTITY or outcome JSON |
| risk.test | moderate | Deterministic fake-clock, pipe, and suppression-env tests cover logic, while real Win32 window non-activation and visual rendering need interactive Windows verification |
| risk.security_or_contract | moderate | T0 env signaling, Win32 WS_EX_NOACTIVATE non-focus-stealing, Session-0/CI/SSH suppression, and local-preload sender gating preserve existing contracts |

## Phases

### Phase 1: Daemon Startup Progress Sink, Pure-Go Win32 Standalone Splash Helper, and Electron `CONNECT_VIEW` Progress

**Goal:** Give Windows standalone CLI users an unobtrusive, non-focus-stealing native startup splash (that stays silent on fast boots and closes automatically once fully loaded) and give Electron Desktop users live pre-HTTP startup stage progress on `CONNECT_VIEW` that transitions immediately to the dashboard as soon as the web server opens.

**Scope:**
1. **Daemon startup stage progress emitter (`internal/wsdashboard/daemon_start.go`, `daemon_runtime.go`, `cmd/ws-mcp/dashboard.go`, `proxy.go`, `daemon_start_serve*.go`):**
   - Introduce a lightweight, non-blocking startup progress reporter/sink wired at real startup boundaries: pre-HTTP (`lock`, `metadata`, `subsystems`, `agents`, `server`) and post-HTTP readiness (`index` emitted once `d.server.Serve` is up and post-HTTP background initialization / `initial_index_refresh` begins, so a slow post-HTTP wait does not sit on `server`; `ready` emitted only after both `<-daemon.InitialRefreshDone()` and `dashboardCommand_total` complete).
   - Keep `wsdashboard.StartDaemon(...)` unit tests free of splash side effects when no progress sink / splash launcher is attached.
   - Ensure `scripts/dev.py` sets `WS_MCP_DAEMON_NO_SPLASH=1` on dev daemon reload so development reloads do not pop standalone splash windows.
2. **Pure-Go Windows standalone splash helper (`cmd/ws-mcp/main.go`, `internal/wssplash/` with `splash_windows.go` + `!windows` stub, per `(3920)`):**
   - Add the internal `startup-splash` subcommand in `cmd/ws-mcp/main.go`, spawned by the serving daemon (`dashboardServeCommand`) with an inherited stdin pipe and launched only against `os.Executable()` during standalone Windows daemon startup when all suppression guards allow it (interactive non-Session-0 desktop, no `CI`, no `SSH_*`, no `WS_MCP_DAEMON_NO_SPLASH=1`, not `--desktop-start` / Electron).
   - Implement the pure-Go Win32 window (`//go:build windows`, `runtime.LockOSThread()`, `WS_EX_NOACTIVATE | WS_EX_TOOLWINDOW | WS_EX_TOPMOST`, `SW_SHOWNOACTIVATE`, DPI-aware dark tonal card matching `dashboard-style.md`) reading newline-delimited JSON stage updates from its stdin pipe, delaying window display for a `200–300 ms` grace period, updating stage text/progress live, and closing cleanly on `ready` or pipe EOF / daemon exit.
3. **Electron Desktop `CONNECT_VIEW` startup progress (`desktop/electron/{daemon-launch,daemon-starter,daemon-connect,runtime-manager,main,local-pages,local-preload}.cjs`, `desktop/ui/{index.html,recovery.js}`):**
   - Pass opt-in T0 env `WS_MCP_DAEMON_START_PROGRESS=1` from `daemon-launch.cjs`. In the in-process `daemonStartServe` path, emit `startup_progress` JSON lines on the duplicated outcome pipe before the single outcome line, and forward them from `daemon-starter.cjs` via `onProgress`, per `(3921)`. `--desktop-start` sets `WS_MCP_DAEMON_NO_SPLASH=1` for itself and any detached successor. `WS_EXECUTABLE_IDENTITY` / outcome parsing, older daemons, and the detached fallback (no progress, existing connecting UI) stay intact.
   - Forward live pre-HTTP startup stage updates (`lock`, `metadata`, `subsystems`, `agents`, `server`) over additive `ws:local:startup-progress` to `CONNECT_VIEW` (`desktop/ui/index.html` + `recovery.js`), rendering a clean tonal progress indicator styled per `dashboard-style.md` (with graceful fallback when connected to an older daemon emitting no progress events).
   - Preserve immediate `CONNECT_VIEW -> dashboard` transition as soon as `/health` responds HTTP 200 and `/auth/cookie` succeeds (`(3894)=a`).
4. **Verification:**
   - Go unit tests (on `w5090` with `-race -p 2 -parallel 4`, explicit `sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow"]`): progress stage emission & dual-completion barrier (`InitialRefreshDone()` + `dashboardCommand_total`), suppression guard matrix (`CI`, `SSH_*`, `WS_MCP_DAEMON_NO_SPLASH`, `--desktop-start`, non-interactive session), grace-period skip on fast boot, immediate exit on pipe EOF, non-blocking behavior when pipe blocks/fails, `wssplash` codec/guard tests, `WS_MCP_DAEMON_START_PROGRESS` consume-and-unset plus `startup_progress` lines written only before the outcome line on `serving.output` (none after close, none in the detached fallback), `--desktop-start` setting `WS_MCP_DAEMON_NO_SPLASH=1`, plus `GOOS=windows GOARCH=amd64 go build ./...` and `go vet ./...`.
   - Electron desktop unit tests (`desktop/test/`): opt-in progress event parsing in `daemon-starter.cjs` (preserving outcome JSON & `WS_EXECUTABLE_IDENTITY` + older-daemon fallback), `local-preload` / `local-pages` channel pins for `ws:local:startup-progress`, `CONNECT_VIEW` progress rendering, and immediate transition on `/health` ready.
   - Note interactive Windows desktop visual acceptance (non-focus-stealing splash on cold CLI launch, no flash on warm launch, clean transition in Electron Dev) for post-merge Windows dogfood check.
   - Record `### Result` and report `next: merge`.

### Result (09320e0f) - 2026-12-14

- **What landed (`5d479160..09320e0f`, 4 commits):**
  - `a6fa4992` (`agents-plugin-tool/internal/wssplash/`): Pure-Go (`CGO_ENABLED=0`) Windows native startup splash package with canonical 7-stage event schema/NDJSON codec (`lock`, `metadata`, `subsystems`, `agents`, `server`, `index`, `ready`), pure-function suppression guard matrix (Session 0 via `ProcessIdToSessionId`, non-interactive desktop via `GetProcessWindowStation`/`WSF_VISIBLE`, `CI`, `SSH_CONNECTION`/`SSH_CLIENT`/`SSH_TTY`, `WS_MCP_DAEMON_NO_SPLASH=1`, `--desktop-start`/Electron env), OS-independent 250 ms grace-period + EOF orphan-exit controller, bounded fail-open `PipeSink` + `Launcher` (spawning `os.Executable() startup-splash` with `WS_DASHBOARD_EXPECTED_HASH` scrubbed), Win32 `splash_windows.go` (`runtime.LockOSThread`, `WS_EX_NOACTIVATE | WS_EX_TOOLWINDOW | WS_EX_TOPMOST`, `SW_SHOWNOACTIVATE`, `WM_MOUSEACTIVATE -> MA_NOACTIVATE`, DPI-aware double-buffered GDI dark tonal card per `dashboard-style.md`), `!windows` stub, and deterministic unit tests using fake clocks, pipes, and probes.
  - `d0af3030` (`internal/wsdashboard/`, `cmd/ws-mcp/`, `scripts/dev.py`, `scripts/test_dev.py`): Dependency-free `DaemonOptions.OnStartupProgress func(stage string)` invoked at `lock`, `metadata`, `subsystems`, `agents`, and `server`; `startup-splash` internal subcommand in `cmd/ws-mcp/main.go`; standalone splash lifecycle in `dashboard.go` / `dashboard_startup.go` emitting `index` after `StartDaemon` and `ready` only after the dual-completion barrier (`<-daemon.InitialRefreshDone()` AND `dashboardCommand_total`); opt-in `WS_MCP_DAEMON_START_PROGRESS=1` consume-and-unset in `proxy.go` + mutex-serialized `{"startup_progress":{...}}` lines on `serving.output` strictly before the terminal outcome line (fail-open, disabled in detached fallback); `--desktop-start` setting `WS_MCP_DAEMON_NO_SPLASH=1` before `Ensure`; `scripts/dev.py` setting `WS_MCP_DAEMON_NO_SPLASH=1` on dev reload.
  - `70462b56` (`agents-plugin-tool/desktop/`): `daemon-launch.cjs` sets `WS_MCP_DAEMON_START_PROGRESS=1` and forwards `onProgress`; `daemon-starter.cjs` parses non-outcome `startup_progress` lines while preserving `WS_EXECUTABLE_IDENTITY`, outcome JSON, and older-daemon fallback; `daemon-lifecycle.cjs` and `runtime-manager.cjs` emit `startup-progress` and clear on connect (immediate `/health` + `/auth/cookie` transition) or failure; `local-pages.cjs` / `local-preload.cjs` add `ws:local:startup-progress` + `werkschaftLocal.onStartupProgress`; `desktop/ui/{index.html,recovery.css,recovery.js}` render the dark tonal stage progress indicator with indeterminate fallback; unit tests in `desktop/test/`.
  - `09320e0f` (`cmd/ws-mcp/daemon_start_serve_test.go`): Track started daemon generations and join detached fallback daemon exit before `t.TempDir()` cleanup under 2-vCPU race stress.
- **Verification (local Mac via host-neutral `ws/exec.locked`, `exec.lock_profiles` empty per `(3909)=a`):**
  - `GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build ./...` — pass (0 warnings)
  - `GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet ./...` — pass (0 warnings)
  - `GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go test -c -o /dev/null ./cmd/ws-mcp ./internal/wssplash ./internal/wsdashboard` — pass
  - `go vet ./...` — pass (0 warnings)
  - `env -u WS_MCP_NAMESPACE GOMAXPROCS=2 go test -race -count=5 ./internal/wssplash/...` — pass (1.57s)
  - `env -u WS_MCP_NAMESPACE go test -count=1 ./internal/wstestutil/...` (`TestTestwaitRatchet` + `TestWindowsTestStaticGuards`) — pass (6.18s)
  - `env -u WS_MCP_NAMESPACE GOMAXPROCS=2 go test -race -count=5 -run 'TestDaemonServeProgressSubprocess' ./cmd/ws-mcp/...` — pass (70.96s)
  - `env -u WS_MCP_NAMESPACE GOMAXPROCS=2 go test -race -count=5 -run 'TestDaemonServeProgressEnvironment|TestDaemonServeProgressPipe|TestDaemonStartDesktopStartSetsNoSplash|TestDaemonStartConsumesStartProgressEnvBeforeEnsure|TestStartupReadyBarrier' ./cmd/ws-mcp/...` — pass (3.80s)
  - `env -u WS_MCP_NAMESPACE go test -v -race -count=1 -run 'TestDaemonStart|TestDashboard' ./cmd/ws-mcp/...` and `-run 'TestDaemonServe|TestStartupReadyBarrier|TestDesktopPredecessor' ./cmd/ws-mcp/...` — pass (30.02s / 49.17s)
  - `env -u WS_MCP_NAMESPACE GOMAXPROCS=2 go test -race -count=5 -run 'TestStartDaemonProgress' ./internal/wsdashboard/...` and `-race -count=1 -run 'TestEnsure|TestSpawn|TestStartDaemon' ./internal/wsdashboard/...` — pass (5.58s / 37.30s)
  - `python3 -m unittest scripts/test_dev.py` — pass (83 tests, 2 skipped)
  - `node --test test/daemon-*.test.cjs test/main.test.cjs test/preload.test.cjs test/local-pages.test.cjs test/recovery.test.cjs test/runtime-manager.test.cjs test/shell-runtime.test.cjs` — pass (212 tests, 208 pass, 4 skipped)
  - Review (`lite`): `code-review-lite` and `code-review-performance:medium` both clean (0 Critical, 0 Important, 0 Minor).
- **Deferred / follow-up:** Interactive Windows desktop visual acceptance (non-focus-stealing Win32 splash on cold CLI launch, zero flash on warm launch, live stage progression and immediate transition in Electron Dev) remains for post-merge Windows dogfood check as scoped.
