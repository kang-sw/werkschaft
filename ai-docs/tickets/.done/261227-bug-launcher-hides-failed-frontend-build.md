---
title: "실행기가 실패하거나 node가 없는 프론트엔드 빌드를 숨기지 않고 멈추기"
related:
  261227-chore-frontend-builder-rust-toolchain: follow-up Rust toolchain preparation for CI and builders; blocked by this ticket
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 70be76828a1dbb8a
sage-review-completeness-reviewed: 70be76828a1dbb8a
promoted: 2026-12-27
completed: 2026-12-27
---
# Launcher stops when the local frontend build fails or node is missing

## Background

`build_local_devenv_runtime` (`agents-plugin-wsflow/bin/ws-mcp-launcher.py:709-747`) builds the daemon binary from a local source checkout when a valid `.local-devenv-runtime` marker is active:

- When `tool_dir / "frontend/build.mjs"` exists (`:718`) and `node` is found on `build_env["PATH"]` (`:719`), it runs `[node, str(frontend), "--install"]` (`:721-722`). If that command exits non-zero, times out, or cannot be started (`OSError` or `subprocess.SubprocessError`), the launcher catches the error, calls `note(f"Stage fallback: {exc}")` (`:724-725`, visible only when `WS_MCP_LAUNCHER_DEBUG=1`, `:62-64`), and runs `go build` anyway (`:727-733`). The newly built daemon silently embeds stale generated bundles or none (`agents-plugin-tool/internal/wsdashboard/generated_assets.go:15-23`).
- When `node` is not found on `build_env["PATH"]`, `shutil.which("node", ...)` returns `None` (`:719`) and the frontend build is skipped silently with no message, producing the same stale or bundle-less daemon.
- `agents-plugin-tool/scripts/test_generate_package_assets.py:415-426` currently asserts that `go build` still runs after a frontend `CalledProcessError`.

This ticket splits the launcher fix out of `261227-chore-frontend-builder-rust-toolchain` so it lands on `develop` ahead of the scenery world engine (which makes Rust mandatory in `frontend/build.mjs`). Stopping cleanly on a failed or missing-`node` frontend build does not depend on the engine and already prevents silent stale local builds today.

Code reachability verified against HEAD `76a6aa6dca` (identical launcher/build/asset state to `76aefd3609`):

- **Only local source checkouts reach `build_local_devenv_runtime`.** The sole production call chain is `main()` (`:2625-2650`, `repair_runtime`) -> `install_runtime(..., force_local=local_enabled)` (`:782-829`) -> `install_local_devenv_runtime(..., prefer_build=force_local)` (`:750-779`) -> `build_local_devenv_runtime(...)` (`:709-747`), gated by `read_local_devenv_contract` (`:513-559`). That requires the gitignored `plugin_dir/.local-devenv-runtime` marker pointing to an existing local checkout (`source_root`, `tool_dir/cmd/ws-mcp`, executable `go`). Release, marketplace, Desktop, and hosted installations never carry that marker (`local_enabled` is forced `False` when hosted at `:2574`; without the marker, `install_local_devenv_runtime` returns `False` and `install_runtime` downloads the release binary).
- **No prebuilt or committed-asset path depends on the no-`node` skip.** `agents-plugin-tool/internal/wsdashboard/assets/generated/` is gitignored except `PLACEHOLDER` (the two tracked scenery bundles are being untracked separately), so a clean checkout carries no compiled frontend bundle set. Machines with a compatible prebuilt or remotely seeded binary (`scripts/dev.py:315-343`) satisfy `runtime_fully_compatible` (`main():2614`) and do not invoke `build_local_devenv_runtime`; non-`prefer_build` callers also check `dist/` and `.runtime/` candidates first (`:761-777`). Checkouts without `frontend/build.mjs` continue to build without requiring `node`.

For comparison, `scripts/dev_lib/build.py:129-150` already stops when `frontend/build.mjs` exits non-zero (`:147-150`), while warning and skipping when `node` is absent (`:137-146`).

## Decisions

- **(8541):** The launcher fix lands on `develop` now, ahead of the scenery world engine, as its own ticket.
  Rejected: landing everything together with the engine.
- **(8545):** A missing `node` stops the launcher's local build just like a failed frontend build does. A checkout without `frontend/build.mjs` still builds.
  Rejected: keeping the silent skip.
- A failed frontend build stops the launcher's local build before `go build`, names the cause and remedy (via the frontend build output plus a clear downstream-neutral launcher message), and leaves the last working daemon in place.
  Rejected: today's `Stage fallback`, which builds a daemon with old or missing bundles.
- **(8546):** Explicitly `supersedes 74a7fca58e` (`Stage fallback`). That fallback was right while only the companion stage used a generated bundle and had a Canvas2D fallback; generated bundles now carry the core dashboard, whiteboard, and ws-view modules, and Owner `(93)=a` makes Rust mandatory at every frontend builder with no committed `.wasm`, so a silent fallback yields a stale or broken daemon.
  Rejected: keeping `74a7fca58e`'s fallback behavior and narrowing or dropping the fail-closed stop.
- **(8547):** Accept the two fail-closed false-positive edge cases without adding `node` `PATH` probing or raising `RUNTIME_BUILD_TIMEOUT` (120 s) in this ticket: (1) a harness launched from a desktop app with a short `PATH` lacking an installed `node` stops (phrased as "`node` was not found on `PATH`", mirroring `(8542)`), and (2) a cold `npm ci` plus bundle build exceeding 120 s stops (with a manual recovery command in both timeout and failed-build messages so the user is not trapped in a repeating timeout; cold-build timeout sizing with Rust moves to `261227-chore-frontend-builder-rust-toolchain`).
  Rejected: adding `node` `PATH` probing outside `PATH` or increasing `RUNTIME_BUILD_TIMEOUT` in this ticket.
- **(8548):** Use always-true stderr wording (e.g., no new runtime was installed and any existing runtime files were left unchanged) instead of claiming "the installed runtime stays in use", because `main()` (`ws-mcp-launcher.py:2607-2628`) only invokes `build_local_devenv_runtime` when the installed binary is missing or incompatible and `start_daemon` (`:1932-1934`) fails to start/connect when repair fails.
  Rejected: printing "the installed runtime stays in use" unconditionally, which is false on cold installs and failed launches.
- **(8549):** Point to the build output above only when the frontend subprocess ran (non-zero exit); for `OSError` (unstartable `node`) and `subprocess.TimeoutExpired`, have the launcher itself name the start error or timeout in stderr.
  Rejected: always printing "the cause stands above" even when no subprocess ran or produced output.
- **(8550):** Propagate frontend-build failure through an exception/error path caught by `repair_runtime` (`ws-mcp-launcher.py:2640`: `OSError`, `ValueError`, or `subprocess.SubprocessError`) so the real cause reaches both stderr and `last-launch-error` without escaping (`RuntimeError`), being masked as `"runtime repair failed: 1"` (`fail()` / `SystemExit(1)`), or degrading to the generic forced-local error (returning `False`).
  Rejected: raising `RuntimeError`, calling `fail()`, or returning `False` with a generic fallback error.
- **(8551):** Update `ai-docs/manuals/frontend-authoring.md:85-88` in Phase 1 so the manual no longer states that the launcher builds the frontend only when Node is available and falls back to Canvas2D tints.
  Rejected: leaving the manual stale after changing launcher behavior.

## Constraints

- **Shipped text.** The launcher ships to downstream projects. Its stderr message must make sense there: no name of this repository, its directories, its tickets, or Rust. When `frontend/build.mjs` runs and exits non-zero, the frontend build writes the cause and install command itself to stderr; the launcher states in ASCII-safe, downstream-neutral wording that the frontend build failed, that the cause stands above, that no new runtime was installed while any existing runtime files were left unchanged, and gives the manual recovery command (`node frontend/build.mjs --install` run from `{tool_dir}`, formatted dynamically from `local_contract["tool_dir"]` to match `[node, str(frontend), "--install"]` with `cwd=tool_dir` at `ws-mcp-launcher.py:718-722` without hardcoding repo directory names) and says to start again afterwards. For `subprocess.TimeoutExpired`, the launcher names the timeout directly, gives the same manual recovery command and restart instruction (so a cold `npm ci` exceeding 120 s has a way out), and states that no new runtime was installed while any existing runtime files were left unchanged. For `OSError` or missing `node`, the launcher names the start error or that `node` was not found on `PATH` and states that no new runtime was installed while any existing runtime files were left unchanged. A test must not pin words that only make sense in this repository.
- **Accepted fail-closed edge cases (`(8547)`).** Two false-positive edge cases are explicitly accepted in this ticket: (1) a harness launched from a desktop app with a short `PATH` lacking an installed `node` stops rather than probing outside `PATH`, so the message must say `node` was not found on `PATH` (not "not installed"); (2) a cold `npm ci` plus bundle build that exceeds `RUNTIME_BUILD_TIMEOUT` (120 s) stops instead of falling through, mitigated by printing the manual build command (`node frontend/build.mjs --install` in `{tool_dir}`) and restart instruction.
- **Unconditional stderr visibility and error propagation.** `note()` (`ws-mcp-launcher.py:62-64`) prints only when `WS_MCP_LAUNCHER_DEBUG=1`. The launcher's failure message must reach `sys.stderr` without requiring debug logging and propagate through `repair_runtime` (`:2625-2643`, catching `SystemExit`, `OSError`, `ValueError`, `subprocess.SubprocessError`) without masking the cause as `"runtime repair failed: 1"` or the generic forced-local failure string, preserving the cause in `last-launch-error` in both lifecycle and MCP modes (calling `write_launch_breadcrumb` in `repair_runtime`'s failure handler for MCP mode and clearing it when a later repair succeeds).
- **Last working daemon.** `build_local_devenv_runtime` builds into a temporary file (`unique_runtime_temp_path`, `:712`) and replaces the installed binary and its `.metadata.json` only after `go build`, optional Darwin codesign, and compatibility verification succeed (`:739-742`). Stopping before `go build` keeps any existing installed binary, its metadata, and any already-running daemon process untouched; the failing launch itself does not start or connect to a new daemon. On a machine without any working binary, startup ends with an error, as it does today when `go build` fails.
- **Compatibility tier: T0.** Only builds from a local source checkout opted in via `.local-devenv-runtime` behave differently; released, marketplace, and hosted installations are unaffected.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/wsflow-mirroring.md` (declared for `agents-plugin-wsflow/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)

## Prior Decisions

- `261227-chore-frontend-builder-rust-toolchain` (2026-12-27, Decisions): "A failed frontend build stops the launcher's local build. The message names the cause and what to install. The last working daemon stays in place." — bearing: supports
- `74a7fca58e` (2026-11-30, commit): "Continue launcher repair when frontend tooling fails." — bearing: contradicts (acknowledged reversal; superseded by `(8546)`)
- `451f13f9f6` (2026-11-19, commit): "remove the added build helper exception handler entirely. Generation and build exceptions propagate through try/finally to main's existing runtime-repair error handler, restoring prior diagnostics..." — bearing: constrains
- `3c928091da` (2026-11-29, commit): "go build/go test never invoke Node. Build entry points... run `node frontend/build.mjs --install` themselves; Node is build-time only." — bearing: supports
- `1185d774fb` (2026-12-13, commit): "The full Python suite exposed a cold Windows platform-cache dependency in an existing mocked-subprocess launcher test. Explicitly patch its host_os to Linux, matching the test's requested target..." — bearing: constrains
- `821f1d1d29` (2026-12-26, commit): "notice text is ASCII to avoid Windows console encoding failures" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-wsflow/bin/ws-mcp-launcher.py`, `agents-plugin-tool/scripts/test_generate_package_assets.py`, `agents-plugin-wsflow/tests/`, `ai-docs/manuals/frontend-authoring.md` |
| scope.surface | internal | `build_local_devenv_runtime` local-devenv source-build helper gated by `.local-devenv-runtime`; no CLI/MCP/API surface change |
| scope.new_public_symbol | no | no new CLI command, option, or MCP tool |
| scope.new_type_contract | no | no stored metadata or runtime contract schema change |
| scope.test_surface | existing | `agents-plugin-tool/scripts/test_generate_package_assets.py:390-431` and `agents-plugin-wsflow/tests/test_ws_mcp_launcher_*.py` |
| complexity.reuse_points | confirmed | `build_local_devenv_runtime` (`ws-mcp-launcher.py:709-747`), `repair_runtime` (`:2625-2643`), `scripts/dev_lib/build.py:129-150` |
| complexity.side_effect_risk | moderate | local-devenv checkouts with a broken frontend build or missing `node` fail runtime repair instead of replacing existing runtime files (any already-running daemon keeps running untouched, while the failing launch cannot connect until repaired) |
| risk.correctness | low | single branch in `build_local_devenv_runtime` plus error propagation into `repair_runtime` (`:2640`) |
| risk.fit | low | aligns frontend-build failure handling with `generate_package_assets` and `go build` failure handling in the same helper |
| risk.test | low | deterministic mocked-subprocess unit tests through both `build_local_devenv_runtime` and `repair_runtime`, plus one live local-daemon check |
| risk.security_or_contract | moderate | shipped launcher text must remain downstream-neutral (`shipped-surface-boundary.md`) and preserve T0 and last-working-daemon invariants |

## Phases

### Phase 1: The launcher stops when the frontend build fails or node is missing

Independent of the scenery world engine.

Goals:

- When `tool_dir / "frontend/build.mjs"` exists and `node` is not found on `build_env["PATH"]`, stop `build_local_devenv_runtime` before `go build` and emit a downstream-neutral stderr message stating that `node` was not found on `PATH` to run the frontend build and that no new runtime was installed (any existing runtime files were left unchanged).
- When `node frontend/build.mjs --install` exits non-zero, times out (`subprocess.TimeoutExpired`), or cannot be started (`OSError`), remove the `Stage fallback` continuation and stop `build_local_devenv_runtime` before `go build`:
  - For non-zero exit (subprocess ran), state in downstream-neutral wording that the frontend build failed, that the cause stands above, that no new runtime was installed while any existing runtime files were left unchanged, and name the manual command (`node frontend/build.mjs --install` from `{tool_dir}`, formatted dynamically from `local_contract["tool_dir"]` to match `[node, str(frontend), "--install"]` with `cwd=tool_dir`) with an instruction to start again afterwards.
  - For `subprocess.TimeoutExpired`, have the launcher itself name the timeout directly in stderr, give the same manual recovery command (`node frontend/build.mjs --install` from `{tool_dir}`) and instruction to start again afterwards (so a cold `npm ci` exceeding 120 s is not trapped in a repeating timeout), and state that no new runtime was installed while any existing runtime files were left unchanged.
  - For `OSError` (unstartable executable), have the launcher itself name the start error directly in stderr (do not rely on "cause stands above") and state that no new runtime was installed while any existing runtime files were left unchanged.
- Route the failure through an exception caught by `repair_runtime` (`ws-mcp-launcher.py:2640`) so the real cause survives in both stderr and `last-launch-error` across lifecycle and MCP modes (avoiding uncaught `RuntimeError`, `fail()`/`SystemExit(1)` masking as `"runtime repair failed: 1"`, and returning `False` into the generic forced-local failure string; have `repair_runtime` write `last-launch-error` on failure in MCP mode too and clear it when a later repair succeeds).
- Preserve any existing installed binary, its `.metadata.json`, and any already-running daemon untouched on failure (and on a machine without any working binary, fail startup cleanly as a `go build` failure does).
- Keep a successful frontend build proceeding to `go build`, and keep a checkout without `frontend/build.mjs` building normally without requiring `node`.
- Update `ai-docs/manuals/frontend-authoring.md:85-88` to reflect that a missing `node` or failed frontend build stops local source-build repair.

Verification:

- Automated tests covering: non-zero exit code, `subprocess.TimeoutExpired`, unstartable executable (`OSError`), and missing `node` (`shutil.which` returning `None` when `frontend/build.mjs` exists), tested both at `build_local_devenv_runtime` and through `repair_runtime` (covering both lifecycle and MCP modes, including `last-launch-error` write on failure and clear on later success). In each case `go build` is not called, any pre-existing binary and `.metadata.json` are unchanged, and the ASCII-safe, downstream-neutral cause appears on stderr without `WS_MCP_LAUNCHER_DEBUG=1` and is preserved in `last-launch-error` — including verifying that both failed-build and timeout messages print `node frontend/build.mjs --install` (with `{tool_dir}`) plus the restart instruction, and that the missing-`node` message says `node` was not found on `PATH`.
- Automated tests covering: a successful frontend build still runs `go build`, and a checkout without `frontend/build.mjs` still runs `go build` when `node` is missing.
- Update `agents-plugin-tool/scripts/test_generate_package_assets.py:415-426` to expect the stop before `go build`, preserving the `host_os` patch for Windows portability.
- Existing suites pass: `python3 -m unittest discover agents-plugin-wsflow/tests` and `python3 -m unittest agents-plugin-tool/scripts/test_generate_package_assets.py`.
- Live check on a machine with an already-running daemon and an incompatible or missing installed runtime binary (so `repair_runtime` actually runs the source build): triggering a failing frontend build stops before `go build`, prints the cause without `WS_MCP_LAUNCHER_DEBUG=1`, and leaves the running daemon usable and existing runtime files unchanged.

### Result (b896ecd2a6) - 2026-12-27

Landed in `02ffcffd3b`, `e192a3032b`, and `b896ecd2a6` on `impl/develop/plow-cameo-dandy` (base `8d5da42d6b6b3c3821fb0c7b5bc93a28a20b9c41`):

- **Launcher fail-closed frontend build (`agents-plugin-wsflow/bin/ws-mcp-launcher.py`):** Replaced `Stage fallback` and the silent missing-`node` skip with `FrontendBuildError(subprocess.SubprocessError)` and `run_local_frontend_build(tool_dir, build_env)`. When `tool_dir / "frontend/build.mjs"` exists, non-zero exit (`CalledProcessError`), timeout (`TimeoutExpired`), unstartable `node` (`OSError`), and missing `node` on `PATH` all stop before `go build` with ASCII-only, downstream-neutral messages naming the cause, recovery step (`node frontend/build.mjs --install` in `{tool_dir}` and restart for failed/timed-out builds; making `node` available/runnable on `PATH` and restarting for missing/unstartable `node`), and confirming no new runtime was installed while existing runtime files stayed unchanged. Checkouts without `frontend/build.mjs` continue building without requiring `node`.
- **Error propagation, breadcrumbs, and MCP retry backoff (`agents-plugin-wsflow/bin/ws-mcp-launcher.py`):** `repair_runtime` catches `FrontendBuildError`, prints the real cause unconditionally to stderr (without `WS_MCP_LAUNCHER_DEBUG=1`), records `last-launch-error` in both lifecycle and MCP modes (without clobbering `fail()` breadcrumbs on `SystemExit`), and clears `last-launch-error` on both successful repair paths. Round 1 performance review identified rapid MCP reconnect retries (`~3s`) competing with manual `npm ci` recovery; `repair_runtime` now backs off repeating frontend rebuilds exponentially (`30s -> 60s -> 120s -> 240s -> 300s`) while still immediately accepting a compatible binary installed externally during cooldown even when `force` was captured at launch.
- **Docs (`ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/windows-dogfood.md`):** Updated `frontend-authoring.md` to document the fail-closed launcher behavior and added `node` on `PATH` to `windows-dogfood.md` prerequisites.
- **Automated tests (`agents-plugin-tool/scripts/test_generate_package_assets.py`, `agents-plugin-wsflow/tests/test_ws_mcp_launcher_runtime_install.py`, `agents-plugin-wsflow/tests/test_ws_mcp_launcher_proxy_main.py`):** Updated the generator build-order test to assert stop before `go build` (preserving `host_os` patch) and added unit + end-to-end `main()`/`repair_runtime` tests covering all four failure modes, positive/no-frontend cases, lifecycle and MCP stderr + `last-launch-error` write/clear, exponential backoff and externally installed compatible binary acceptance, concurrent two-session failure without hangs, `check=True`/`timeout`/`PATH` call contracts, and Python 3.9 compatibility.

Verification:

- `python3 -m unittest agents-plugin-tool/scripts/test_generate_package_assets.py`: 18 OK (0 warnings).
- `python3 agents-plugin-tool/scripts/generate-package-assets.py && python3 agents-plugin-tool/scripts/generate-package-assets.py --check`: exit 0.
- `python3 -m unittest agents-plugin-wsflow/tests/test_ws_mcp_launcher_runtime_install.py agents-plugin-wsflow/tests/test_ws_mcp_launcher_proxy_main.py agents-plugin-wsflow/tests/test_ws_mcp_launcher_py39.py`: 63 OK; `/usr/bin/python3` (3.9.6): 61 OK.
- `python3 -m unittest discover agents-plugin-wsflow/tests`: 285 run, 279 pass, 5 skipped, 1 known pre-existing FAIL (`test_go_string_literals_downstream_neutral` on untouched `agents-plugin-tool/scripts/grammarpack/runtime.go:417,475,476`, last touched in `779827b483`).
- Isolated live daemon rehearsal on final HEAD `b896ecd2a6` (canonicalized temp root, isolated `HOME`/`XDG_*`/`WS_CACHE_HOME`/`WS_CONFIG_HOME`, ephemeral port `51484` — live daemon `29417` untouched, `WS_MCP_LAUNCHER_DEBUG` unset): failing `frontend/build.mjs` (exit 42) and missing `node` on `PATH` both exited 1 before `go build`, wrote the downstream-neutral cause to stderr and `last-launch-error`, kept seeded incompatible runtime binary and `.metadata.json` sha256 identical, and left the already-running isolated daemon (pid `99164`) healthy and serving `version` (`0.57.0-dev`) and `tools` (rc=0); stopped pid `99164` cleanly (rc=0) and deleted all temp directories.
- Full review completed across Round 1 (`correctness`, `fit`, `test` clean; `performance` 1 Important) and Round 2 on `e192a3032b..b896ecd2a6` (`performance`, `correctness`, `test` all clean at `:large`, receipts recorded on `b896ecd2a6`, no escalation signals).
