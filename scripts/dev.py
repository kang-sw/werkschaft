#!/usr/bin/env python3
"""Repository-local developer commands. Not shipped with any plugin package.

    python scripts/dev.py rerun daemon [--local | --staged PATH] [--no-seed] [--health-window SECONDS]

`rerun daemon` first compiles the TypeScript frontend (agents-plugin-tool/frontend,
into the git-ignored assets/generated/ on the build host; local builds warn
and skip this step when node is absent), then builds agents-plugin-tool/cmd/ws-mcp
from the working tree
(cross-built on the sys_lock remote w5090 by default, `go build` here with
--local, or reusing an already-staged binary with --staged PATH), stages it
under the dashboard daemon's bin/ directory exactly as the launcher
does (skipped when --staged is given), and runs `daemon-start --replace --build-time <now>` under the
launcher's starter gate, holding it through bounded REST confirmation of the
expected build. Session launchers reconnect on their own.

The command monitors that build for five minutes by default and restores the
previous retained executable on failure. --health-window 0 skips monitoring
and rollback. Runtime seeding waits for success.

It then seeds the same build into each local-devenv package dir of this checkout
(a valid .local-devenv-runtime marker) with the launcher's own runtime name and
compatibility stamp, so the next session start does not rebuild the same source
locally. --no-seed skips that.

`pprof heap|allocs|goroutine|profile [--out PATH]` saves one read-only daemon
profile (profile takes --seconds 1..30) without showing the login credential.

The daemon is started with WS_RSRC_ROOT/WS_SKILLS_ROOT pointing at this
checkout's agents-plugin-wsflow package, as its launcher would set them.

On Windows, daemon reloads can delegate the starter outside the current Job
through WMI; WS_DEV_DAEMON_OUT_OF_JOB=0|1 overrides the automatic selection.
"""
from __future__ import annotations

import argparse
import base64
import ctypes
from contextlib import ExitStack
import importlib.util
import json
import math
import os
import platform
import re
import select
import shutil
import signal
import subprocess
import sys
import tempfile
import time
import uuid
import http.client
from pathlib import Path

_SCRIPTS_DIR = str(Path(__file__).resolve().parent)
if _SCRIPTS_DIR not in sys.path:
    sys.path.insert(0, _SCRIPTS_DIR)

from dev_lib import build as _dev_build, launch as _dev_launch, perf as _dev_perf, rollback as _dev_rollback
from dev_lib import pprof as _dev_pprof

REPO = Path(__file__).resolve().parent.parent
TOOL_DIR = REPO / "agents-plugin-tool"
FRONTEND_DIR = TOOL_DIR / "frontend"
GENERATED_DIR = TOOL_DIR / "internal" / "wsdashboard" / "assets" / "generated"
LAUNCHER = REPO / "agents-plugin-wsflow" / "bin" / "ws-mcp-launcher.py"
RUNTIME_CONTRACT = REPO / "agents-plugin-wsflow" / "runtime.json"

# The machine-wide lock front end, and the named remote worker builds go to.
SYS_LOCK = "D:/sys_lock.sh"
REMOTE = "w5090"
REMOTE_BUILD_MINUTES = 15
# Repo-relative directory the remote build writes into; remote only, never
# fetched wholesale.
REMOTE_DIST = "agents-plugin-tool/dist-x"

# Package dirs of this checkout whose launcher runtime gets seeded.
SEED_PACKAGES = ("agents-plugin-wsflow",)

# Package directory used for the daemon's launcher environment.
DAEMON_PACKAGE = REPO / "agents-plugin-wsflow"

# One lifecycle budget for starter-gate acquisition, daemon-start and REST
# confirmation: Go's 1305s default observer budget plus a 30s cushion.
# Builds and seeding stay outside this deadline and the gate.
START_TIMEOUT_SECONDS = 1335.0
# Minimum timeout for daemon-start --replace so lock-gate contention cannot
# starve its DefaultStartWait + 2 * (SuccessorLockWait + CutoverPhaseWait +
# effectiveStartWait) budget (1305s), plus a 15s diagnostics cushion.
MIN_DAEMON_START_TIMEOUT_SECONDS = 1320.0
# Brief settle window to re-check /health after a daemon-start timeout/failure
# before concluding the replacement failed and running rollback.
RECOVERY_SETTLE_SECONDS = 5.0
HEALTH_WINDOW_SECONDS = 300
HEALTH_INTERVAL_SECONDS = 20
ROLLBACK_STOP_SECONDS = 15
PRUNE_COOLDOWN_HOURS = 6
PERF_LOG = REPO / "ai-docs/perf/reload-perf.local.jsonl"


class _ModuleProxy:
    def __init__(self, ns: dict) -> None:
        object.__setattr__(self, "_ns", ns)

    def __getattr__(self, name: str):
        try:
            return object.__getattribute__(self, "_ns")[name]
        except KeyError:
            raise AttributeError(f"module 'dev' has no attribute {name!r}") from None

    def __setattr__(self, name: str, value) -> None:
        object.__getattribute__(self, "_ns")[name] = value


_DEV = _ModuleProxy(globals())


class ReplacementRefusedError(RuntimeError):
    """The starter retained a daemon with a different version."""


class HealthConfirmationError(RuntimeError):
    pass


class _WindowsLaunchJob(_dev_launch._WindowsLaunchJob):
    _dev = _DEV


class PerfWatch(_dev_perf.PerfWatch):
    _dev = _DEV


def configure_line_buffering(stream) -> None:
    return _dev_build.configure_line_buffering(stream)


def load_launcher():
    return _dev_build.load_launcher(_DEV)


def binary_name(launcher) -> str:
    return _dev_build.binary_name(launcher)


def build_local(launcher, scratch: Path) -> Path:
    return _dev_build.build_local(_DEV, launcher, scratch)


def remote_available() -> str | None:
    return _dev_build.remote_available(_DEV)


def build_remote(launcher, scratch: Path) -> Path:
    return _dev_build.build_remote(_DEV, launcher, scratch)


def build_frontend() -> None:
    return _dev_build.build_frontend(_DEV)


def default_go_cache(env: dict) -> Path | None:
    return _dev_build.default_go_cache(_DEV, env)


def prune_go_cache(launcher=None) -> None:
    return _dev_build.prune_go_cache(_DEV, launcher)


def build(launcher, scratch: Path, local: bool) -> Path:
    return _dev_build.build(_DEV, launcher, scratch, local)


def check_built(launcher, built: Path) -> None:
    return _dev_build.check_built(_DEV, launcher, built)


def describe(health: dict | None) -> str:
    return _dev_build.describe(health)


def current_health(launcher, daemon_dir: Path, timeout: float = 3.0) -> tuple[dict | None, dict | None]:
    return _dev_build.current_health(launcher, daemon_dir, timeout)


def _needs_windows_out_of_job_launch() -> bool:
    return _dev_launch._needs_windows_out_of_job_launch(_DEV)


def _daemon_start_process_kwargs() -> dict:
    return _dev_launch._daemon_start_process_kwargs(_DEV)


def _run_windows_out_of_job(argv: list[str], env: dict, timeout: float):
    return _dev_launch._run_windows_out_of_job(_DEV, argv, env, timeout)


def run_daemon_start(launcher, staged: Path, build_time: int, plugin_dir: Path = DAEMON_PACKAGE,
                     *, timeout: float = START_TIMEOUT_SECONDS, perf_watch: bool = True) -> dict:
    return _dev_launch.run_daemon_start(
        _DEV, launcher, staged, build_time, plugin_dir, timeout=timeout, perf_watch=perf_watch,
    )


def seed_package(launcher, plugin_dir: Path, built: Path) -> str:
    return _dev_launch.seed_package(_DEV, launcher, plugin_dir, built)


def seed_packages(launcher, built: Path) -> None:
    return _dev_launch.seed_packages(_DEV, launcher, built)


def check_replacement_version(launcher, staged: Path, report: dict) -> None:
    return _dev_rollback.check_replacement_version(_DEV, launcher, staged, report)


def matches_expected_daemon(health: dict | None, digest: str, build_time: int | None = None) -> bool:
    return _dev_rollback.matches_expected_daemon(health, digest, build_time)


def recheck_live_replacement(launcher, daemon_dir: Path, digest: str,
                             *, build_time: int | None = None,
                             settle_seconds: float = RECOVERY_SETTLE_SECONDS) -> tuple[dict | None, dict | None]:
    return _dev_rollback.recheck_live_replacement(
        _DEV, launcher, daemon_dir, digest, build_time=build_time, settle_seconds=settle_seconds,
    )


def confirm_daemon(launcher, daemon_dir: Path, digest: str, deadline: float, report: dict,
                   *, build_time: int | None = None, predecessor_pid: int | None = None) -> tuple[dict, dict]:
    return _dev_rollback.confirm_daemon(
        _DEV, launcher, daemon_dir, digest, deadline, report,
        build_time=build_time, predecessor_pid=predecessor_pid,
    )


def rollback_target(launcher, daemon_dir: Path, before: dict | None) -> dict:
    return _dev_rollback.rollback_target(launcher, daemon_dir, before)


def capture_daemon_process(resources: ExitStack, pid: int):
    return _dev_rollback.capture_daemon_process(_DEV, resources, pid)


def capture_reported_process(launcher, daemon_dir: Path, resources: ExitStack, report: dict,
                             before: dict | None, digest: str, build_time: int):
    return _dev_rollback.capture_reported_process(
        _DEV, launcher, daemon_dir, resources, report, before, digest, build_time,
    )


def watch_daemon(launcher, port: int, expected: dict, seconds: float, perf=None) -> dict:
    return _dev_rollback.watch_daemon(_DEV, launcher, port, expected, seconds, perf=perf)


def restore_daemon(launcher, daemon_dir: Path, previous: dict, stop,
                   *, replacement_digest: str | None = None,
                   replacement_build_time: int | None = None) -> dict:
    return _dev_rollback.restore_daemon(
        _DEV, launcher, daemon_dir, previous, stop,
        replacement_digest=replacement_digest, replacement_build_time=replacement_build_time,
    )


def fast_kill_predecessor(launcher, daemon_dir: Path, before: dict | None,
                          timeout: float = 5.0) -> None:
    return _dev_rollback.fast_kill_predecessor(_DEV, launcher, daemon_dir, before, timeout)


def restart_daemon(launcher, daemon_dir: Path, bin_dir: Path, built: Path, digest: str, health_window: float,
                   *, stage: bool = True, embedded: bool = False, perf_warmup: float = 30, no_perf_watch: bool = False,
                   fast_kill: bool = False) -> int:
    return _dev_rollback.restart_daemon(
        _DEV, launcher, daemon_dir, bin_dir, built, digest, health_window,
        stage=stage, embedded=embedded, perf_warmup=perf_warmup,
        no_perf_watch=no_perf_watch, fast_kill=fast_kill,
    )


def perf_history():
    return _dev_perf.perf_history(_DEV)


def perf_append(record):
    return _dev_perf.perf_append(_DEV, record)


def perf_request(endpoint, method, route, headers=None, body=None):
    return _dev_perf.perf_request(_DEV, endpoint, method, route, headers=headers, body=body)


def perf_compare(record, prior):
    return _dev_perf.perf_compare(record, prior)


def perf_references(rows, host, system):
    return _dev_perf.perf_references(rows, host, system)


def perf_urgency(record):
    return _dev_perf.perf_urgency(record)


def perf_log(last=10):
    return _dev_perf.perf_log(_DEV, last)


def perf_baseline(pin=None):
    return _dev_perf.perf_baseline(_DEV, pin)


def rerun_daemon(local: bool = False, seed: bool = True, health_window: float = HEALTH_WINDOW_SECONDS,
                 staged: Path | str | None = None, embedded: bool = False,
                 perf_warmup: float = 30, no_perf_watch: bool = False, fast_kill: bool = False) -> int:
    if local and staged is not None:
        raise RuntimeError("--local and --staged are mutually exclusive")
    launcher = load_launcher()
    env = dict(os.environ)
    daemon_dir = launcher.proxy_daemon_dir(env)
    bin_dir = daemon_dir / launcher.DAEMON_BIN_DIR_NAME

    if staged is not None:
        built = Path(os.path.abspath(staged))
        if not built.is_file():
            raise RuntimeError(f"staged binary does not exist: {built}")
        check_built(launcher, built)
        digest = launcher.sha256_file(built)
        result = restart_daemon(launcher, daemon_dir, bin_dir, built, digest, health_window, stage=False, embedded=embedded, perf_warmup=perf_warmup, no_perf_watch=no_perf_watch, fast_kill=fast_kill)
        if result == 0 and seed:
            seed_packages(launcher, built)
        return result

    with tempfile.TemporaryDirectory(prefix="ws-mcp-dev-") as scratch:
        built = build(launcher, Path(scratch), local)
        check_built(launcher, built)
        digest = launcher.sha256_file(built)
        result = restart_daemon(launcher, daemon_dir, bin_dir, built, digest, health_window, embedded=embedded, perf_warmup=perf_warmup, no_perf_watch=no_perf_watch, fast_kill=fast_kill)
        if result == 0 and seed:
            seed_packages(launcher, built)
        return result


def localhost_cookie(token: str, send) -> str:
    return _dev_pprof.localhost_cookie(_DEV, token, send)


# Refusal texts of the live-source routes. A failure shows one only when the
# whole response body equals it, so the output never contains server text.
LIVE_SOURCE_REFUSALS = (
    "release build: set dashboard.dev_source_swap_enabled to enable",
    "cross-origin request refused",
    "invalid source path body",
    "source path must be absolute",
    "source path must contain the asset directories",
    "source path has ambiguous matching asset directories",
    "source path outside registered workspaces and worktrees",
    "dashboard is stopping",
)


def _live_source_refusal(status: int, data: bytes, secrets: list) -> str:
    """Return the safe part of a refused swap or revert, or an empty string."""
    text = data.decode("utf-8", errors="replace").strip()
    if status != 409:
        return next((known for known in LIVE_SOURCE_REFUSALS if known == text), "")
    try:
        reason = json.loads(text)["hold_reason"]
    except (ValueError, KeyError, TypeError):
        return ""
    # The reason names files, so it cannot be matched against a fixed list.
    if not isinstance(reason, str) or not reason.isprintable() or len(reason) > 512:
        return ""
    if any(secret and secret in reason for secret in secrets):
        return ""
    return f"live source held: {reason}"


def live_source_request(action: str, path: Path | None = None) -> dict:
    """No exception raised by the exchange with the daemon carries a credential."""
    launcher = load_launcher()
    endpoint = launcher.read_daemon_endpoint(launcher.proxy_daemon_dir(dict(os.environ)))
    if endpoint is None:
        raise RuntimeError("no running daemon endpoint")
    body = None
    if action == "swap":
        path = path.resolve()
        tool = path / "agents-plugin-tool" if (path / "agents-plugin-tool").is_dir() else path
        generated = tool / "internal" / "wsdashboard" / "assets" / "generated"
        if not any(generated.glob("*.mjs")):
            print(f"warning: no .mjs bundles in {generated}; build frontend bundles before loading pages", file=sys.stderr)
        body = json.dumps({"path": str(path)}).encode("utf-8")

    # HTTP status of the latest answer, and the values that must not be shown.
    answered = None
    secrets = []
    refusal = ""

    def request(method, route, headers, body=None):
        nonlocal answered, refusal
        answered = None
        conn = http.client.HTTPConnection("127.0.0.1", port, timeout=15)
        try:
            conn.request(method, route, body=body, headers=headers)
            response = conn.getresponse()
            answered = response.status
            if response.status != (303 if route == "/dev/ems/revert" else 200):
                # Only these two routes have refusals worth reading.
                if route in ("/api/dev/live-source/swap", "/dev/ems/revert"):
                    refusal = _live_source_refusal(response.status, response.read(4096), secrets)
                raise RuntimeError("unexpected HTTP status")
            return response.read().decode("utf-8", errors="replace")
        finally:
            conn.close()

    try:
        port = int(endpoint["port"])
        token = endpoint["token"]
        secrets.append(token)
        cookie = localhost_cookie(token, request)
        secrets.append(cookie.partition("=")[2])
        if action == "status":
            return json.loads(request("GET", "/api/dev/live-source", {"Cookie": cookie}))
        headers = {"Origin": f"http://127.0.0.1:{port}", "Cookie": cookie,
                   "Content-Type": "application/json"}
        route = "/api/dev/live-source/swap" if action == "swap" else "/dev/ems/revert"
        data = request("POST", route, headers, body)
        return {} if action == "revert" else json.loads(data)
    except Exception as exc:
        # Library messages can quote header values and bodies can echo them,
        # so keep only the status, the type and an allowed refusal.
        failure = f"live-source {action} failed"
        if answered is not None:
            failure += f": HTTP {answered}"
        failure += f" ({type(exc).__name__})"
        if refusal:
            failure += f": {refusal}"
    # Raised outside the handler so the original is not chained to it.
    raise RuntimeError(failure)


def live_source(action: str, path: Path | None = None) -> int:
    status = live_source_request(action, path)
    if action == "status":
        for key, default in (
            ("active", None),
            ("path", None),
            ("generation", None),
            ("epoch", None),
            ("retiring", None),
            ("build", None),
            ("swap_allowed", None),
            ("held", False),
            ("hold_reason", ""),
            ("last_error", None),
        ):
            print(f"{key}: {status.get(key, default)}")
    elif action == "revert":
        print("Reverted to embedded assets")
    else:
        print(json.dumps(status, indent=2))
    return 0


def main(argv: list[str]) -> int:
    configure_line_buffering(sys.stdout)
    configure_line_buffering(sys.stderr)
    parser = argparse.ArgumentParser(prog="dev", description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    sub = parser.add_subparsers(dest="command", required=True)
    rerun = sub.add_parser("rerun", help="replace a running component with the working-tree build")
    rerun_sub = rerun.add_subparsers(dest="target", required=True)
    daemon = rerun_sub.add_parser("daemon", help="replace the dashboard daemon")
    source = daemon.add_mutually_exclusive_group()
    source.add_argument("--local", action="store_true", help=f"build with the local go instead of on the {REMOTE} sys_lock remote")
    source.add_argument("--staged", type=Path, metavar="PATH", help="reuse an already-built/staged binary at PATH without building or re-staging")
    daemon.add_argument("--embedded", action="store_true", help="start on embedded assets without restoring live-source")
    daemon.add_argument("--no-seed", action="store_true", help="do not seed the build into the local-devenv plugin runtime dirs")
    daemon.add_argument("--health-window", type=float, default=HEALTH_WINDOW_SECONDS, metavar="SECONDS",
                        help="monitor the replacement before accepting it (default: 300, 0 disables)")
    daemon.add_argument("--perf-warmup", type=float, default=30)
    daemon.add_argument("--no-perf-watch", action="store_true")
    daemon.add_argument("--fast-kill", "--kill", dest="fast_kill", action="store_true",
                        help="force-kill the running daemon PID after staging so reload skips graceful drain")
    log = sub.add_parser("perf-log", help="show local reload measurements")
    log.add_argument("--last", type=int, default=10)
    baseline = sub.add_parser("perf-baseline", help="show or pin local baseline")
    baseline.add_argument("--pin", nargs="?", const="", default=None, metavar="SHA")
    live = sub.add_parser("live-source", help="inspect, swap, or revert live assets")
    live_sub = live.add_subparsers(dest="action", required=True)
    live_sub.add_parser("status", help="show live asset status")
    swap = live_sub.add_parser("swap", help="serve assets from a worktree")
    swap.add_argument("path", type=Path)
    live_sub.add_parser("revert", help="restore embedded assets")
    _dev_pprof.add_parser(sub)
    args = parser.parse_args(argv)
    try:
        if args.command == "pprof":
            return _dev_pprof.run(_DEV, args)
        if args.command == "perf-log":
            if args.last <= 0:
                parser.error("--last must be positive")
            return perf_log(args.last)
        if args.command == "perf-baseline":
            return perf_baseline(args.pin)
        if args.command == "live-source":
            return live_source(args.action, getattr(args, "path", None))
        if args.command == "rerun" and args.target == "daemon":
            if not math.isfinite(args.health_window) or args.health_window < 0:
                daemon.error("--health-window must be finite and non-negative")
            if not math.isfinite(args.perf_warmup) or args.perf_warmup < 0:
                daemon.error("--perf-warmup must be finite and non-negative")
            return rerun_daemon(args.local, not args.no_seed, args.health_window, args.staged, args.embedded, args.perf_warmup, args.no_perf_watch, args.fast_kill)
    except (RuntimeError, OSError, ValueError, http.client.HTTPException, subprocess.SubprocessError) as exc:
        print(f"error: {exc}", file=sys.stderr)
        return 1
    return 2


if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))
