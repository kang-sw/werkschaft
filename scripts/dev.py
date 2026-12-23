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


def configure_line_buffering(stream) -> None:
    """Flush each completed output line when the stream supports reconfigure."""
    reconfigure = getattr(stream, "reconfigure", None)
    if reconfigure is None:
        return
    try:
        reconfigure(line_buffering=True)
    except (AttributeError, OSError, TypeError, ValueError):
        # Test doubles and redirected streams supplied by callers may not
        # support changing buffering after construction.
        return


def load_launcher():
    """Import the launcher module for its staging and cache-root helpers.

    Its main() is guarded by __name__, so importing runs no launch. Bytecode
    is not written: that would drop a __pycache__ into the shipped bin/.
    """
    sys.dont_write_bytecode = True
    spec = importlib.util.spec_from_file_location("ws_mcp_launcher", LAUNCHER)
    if spec is None or spec.loader is None:
        raise RuntimeError(f"cannot load {LAUNCHER}")
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def binary_name(launcher) -> str:
    return "ws-mcp.exe" if launcher.host_os() == "windows" else "ws-mcp"


def build_local(launcher, scratch: Path) -> Path:
    go = shutil.which("go")
    if not go:
        raise RuntimeError("go is not on PATH")
    out = scratch / binary_name(launcher)
    print(f"building locally: {TOOL_DIR / 'cmd' / 'ws-mcp'}")
    launcher.generate_package_assets(TOOL_DIR)
    identity = launcher.source_runtime_metadata(TOOL_DIR)
    os_name = launcher.host_os()
    build_env = launcher.local_devenv_build_env(os_name)
    proc = subprocess.run(
        [go, "build", "-trimpath", "-o", str(out), "./cmd/ws-mcp"],
        cwd=str(TOOL_DIR),
        env=build_env,
        check=False,
    )
    if proc.returncode != 0:
        raise RuntimeError(f"go build exited {proc.returncode}")
    launcher.codesign_darwin_binary(out, os_name, build_env)
    launcher.write_runtime_metadata(out, identity)
    return out


def remote_available() -> str | None:
    """None when the sys_lock remote can build; otherwise why it cannot."""
    if os.name != "nt":
        return "sys_lock remotes are driven from the Windows host only"
    bash = shutil.which("bash")
    if not bash or not Path(SYS_LOCK).is_file():
        return f"{SYS_LOCK} or bash is not present"
    try:
        proc = subprocess.run(
            [bash, SYS_LOCK, "remote", "list"],
            capture_output=True,
            text=True,
            encoding="utf-8",
            errors="replace",
            timeout=60,
            check=False,
        )
    except (OSError, subprocess.SubprocessError) as exc:
        return f"sys_lock remote list failed: {exc}"
    if proc.returncode != 0 or REMOTE not in proc.stdout.split():
        return f"remote {REMOTE} is not listed by sys_lock"
    return None


def build_remote(launcher, scratch: Path) -> Path:
    """Cross-build for this host on the sys_lock remote and fetch the binary back.

    The remote is Linux, so GOOS/GOARCH are this host's. The flags match the
    launcher's own source build (no ldflags): the daemon then reports the
    same source version as a launcher-built daemon. This command builds only
    the daemon; Electron app packages use desktop's build:package script.
    """
    name = binary_name(launcher)
    goos, goarch = launcher.host_os(), launcher.host_arch()
    remote_cmd = (
        "export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; "
        "cd agents-plugin-tool && node frontend/build.mjs --install && "
        "for module in companion-stage-window companion-clip-v2 "
        "companion-scene-engine companion-scene-colosseum companion-scene-moraine "
        "companion-state-machine companion-state-machine-bridge ws-view ws-view-classic; do "
        'bundle="internal/wsdashboard/assets/generated/$module.mjs"; '
        '[ -s "$bundle" ] || { echo "error: missing or empty frontend bundle: $bundle" >&2; exit 1; }; '
        "done && python3 scripts/generate-package-assets.py && mkdir -p dist-x && "
        f"CGO_ENABLED=0 GOOS={goos} GOARCH={goarch} go build -o dist-x/{name} ./cmd/ws-mcp && "
        f"python3 scripts/write-runtime-metadata.py dist-x/{name}"
    )
    argv = [
        shutil.which("bash") or "bash", SYS_LOCK, "remote", REMOTE, "run", "dev-rerun-daemon", str(REMOTE_BUILD_MINUTES),
        # --sync wants the repo root as a Windows-style path; a subdirectory
        # fails with "sync source missing".
        "--sync", REPO.as_posix(),
        "--fetch", f"{REMOTE_DIST}/{name}={scratch.as_posix()}",
        "--fetch", f"{REMOTE_DIST}/{name}.metadata.json={scratch.as_posix()}",
        "--", remote_cmd,
    ]
    print(f"building on {REMOTE} for {goos}/{goarch}")
    proc = subprocess.run(argv, check=False)
    if proc.returncode != 0:
        raise RuntimeError(f"remote build on {REMOTE} exited {proc.returncode}")
    out = scratch / name
    if not out.is_file() or launcher.read_runtime_metadata(out) is None:
        raise RuntimeError(f"remote build succeeded but {out} and its valid metadata were not fetched")
    return out


def build_frontend() -> None:
    """Compile the TypeScript frontend into the git-ignored assets/generated/.

    Runs before a local go build so the binary embeds current modules. Remote
    builds compile the frontend on the remote because sys_lock --sync excludes
    git-ignored generated output. Type checking stays out of this loop:
    `npm run verify` in agents-plugin-tool/frontend runs it, and CI always does.
    """
    node = shutil.which("node")
    if not node:
        present = sorted(p.name for p in GENERATED_DIR.glob("*.mjs"))
        if present:
            print(f"warning: node is not on PATH; skipping the frontend build, so the "
                  f"daemon embeds the last output ({', '.join(present)}) and may be stale")
        else:
            print("warning: node is not on PATH; skipping the frontend build, and no "
                  "generated module is present: the daemon embeds none")
        return
    proc = subprocess.run([node, str(FRONTEND_DIR / "build.mjs"), "--install"],
                          cwd=str(FRONTEND_DIR), check=False)
    if proc.returncode != 0:
        raise RuntimeError(f"frontend build exited {proc.returncode}")


PRUNE_COOLDOWN_HOURS = 6


def default_go_cache(env: dict) -> Path | None:
    """GOCACHE without spawning `go env`: env override, else the platform default."""
    if env.get("GOCACHE"):
        return Path(env["GOCACHE"])
    if os.name == "nt":
        base = env.get("LOCALAPPDATA")
        return Path(base) / "go-build" if base else None
    if sys.platform == "darwin":
        home = env.get("HOME")
        return Path(home) / "Library" / "Caches" / "go-build" if home else None
    base = env.get("XDG_CACHE_HOME") or (str(Path(env["HOME"]) / ".cache") if env.get("HOME") else None)
    return Path(base) / "go-build" if base else None


def prune_go_cache(launcher=None) -> None:
    """Best-effort, non-fatal Go build cache prune (6h cooldown, 15 GB cap).

    Uses the build's own environment so both target the same GOCACHE. Inside
    the cooldown this is a single stat and spawns nothing.
    """
    script = Path(__file__).with_name("go-build-cache-prune.py")
    try:
        env = launcher.local_devenv_build_env(launcher.host_os()) if launcher else dict(os.environ)
        cache = default_go_cache(env)
        if cache is not None:
            try:
                if time.time() - (cache / "ws-prune-stamp.txt").stat().st_mtime < PRUNE_COOLDOWN_HOURS * 3600:
                    return
            except OSError:
                pass
        subprocess.run(
            [sys.executable, str(script), "--cooldown-hours", str(PRUNE_COOLDOWN_HOURS), "--max-gb", "15",
             "--protect-hours", "3", "--quiet"],
            env=env, check=False, timeout=300,
        )
    except (OSError, subprocess.SubprocessError) as exc:
        print(f"notice: go cache prune skipped: {exc}")


def build(launcher, scratch: Path, local: bool) -> Path:
    prune_go_cache(launcher)
    if not local:
        reason = remote_available()
        if reason is None:
            return build_remote(launcher, scratch)
        raise RuntimeError(
            f"remote build unavailable: {reason}; "
            "refusing silent local fallback (pass --local to build locally explicitly)"
        )
    build_frontend()
    return build_local(launcher, scratch)


def check_built(launcher, built: Path) -> None:
    """Print the build's version and whether the launcher's gate would accept it.

    A failed gate is a warning, not an error: the daemon does not apply it,
    but a launcher would refuse the same binary as a runtime.
    """
    identity = launcher.read_runtime_metadata(built)
    if identity is None:
        raise RuntimeError(f"built binary has no valid hash-bound metadata: {built}")
    print(f"built version: {identity['version']}")
    try:
        contract = launcher.read_runtime_contract(RUNTIME_CONTRACT)
        accepted = launcher.runtime_capabilities_compatible(built, contract, allow_same_minor=True)
    except (Exception, SystemExit) as exc:
        print(f"warning: launcher compatibility gate could not be evaluated: {exc}", file=sys.stderr)
        return
    print("launcher compatibility gate: " + ("accepted" if accepted else "REFUSED (launchers would reject this build as a runtime)"))


def describe(health: dict | None) -> str:
    if health is None:
        return "none running"
    return (
        f"version={health.get('version')} pid={health.get('pid')} "
        f"build_time={health.get('build_time')} content_hash={str(health.get('content_hash', ''))[:12]}"
    )


def current_health(launcher, daemon_dir: Path, timeout: float = 3.0) -> tuple[dict | None, dict | None]:
    endpoint = launcher.read_daemon_endpoint(daemon_dir)
    if endpoint is None:
        return None, None
    try:
        return endpoint, launcher.daemon_health(int(endpoint["port"]), timeout)
    except launcher.DaemonHung as exc:
        raise RuntimeError(f"the running daemon is wedged: {exc}") from exc


def _needs_windows_out_of_job_launch() -> bool:
    """Detect a killing Job whose children cannot break away; API failures opt out."""
    if sys.platform != "win32":
        return False
    override = os.environ.get("WS_DEV_DAEMON_OUT_OF_JOB")
    if override in ("0", "1"):
        return override == "1"
    try:
        from ctypes import wintypes

        class BasicLimits(ctypes.Structure):
            _fields_ = [("process_time", ctypes.c_int64), ("job_time", ctypes.c_int64),
                        ("flags", wintypes.DWORD), ("min_ws", ctypes.c_size_t),
                        ("max_ws", ctypes.c_size_t), ("active", wintypes.DWORD),
                        ("affinity", ctypes.c_size_t), ("priority", wintypes.DWORD),
                        ("scheduling", wintypes.DWORD)]

        class ExtendedLimits(ctypes.Structure):
            _fields_ = [("basic", BasicLimits), ("io", ctypes.c_uint64 * 6),
                        ("memory", ctypes.c_size_t * 4)]

        kernel = ctypes.WinDLL("kernel32", use_last_error=True)
        kernel.GetCurrentProcess.restype = wintypes.HANDLE
        kernel.IsProcessInJob.argtypes = [wintypes.HANDLE, wintypes.HANDLE, ctypes.POINTER(wintypes.BOOL)]
        kernel.QueryInformationJobObject.argtypes = [wintypes.HANDLE, ctypes.c_int,
                                                     ctypes.c_void_p, wintypes.DWORD, ctypes.c_void_p]
        inside = wintypes.BOOL()
        if not kernel.IsProcessInJob(kernel.GetCurrentProcess(), None, ctypes.byref(inside)) or not inside.value:
            return False
        limits = ExtendedLimits()
        if not kernel.QueryInformationJobObject(None, 9, ctypes.byref(limits), ctypes.sizeof(limits), None):
            return False
        flags = limits.basic.flags
        return bool(flags & 0x2000 and not flags & (0x0800 | 0x1000))
    except (OSError, AttributeError, ValueError):
        return False


def _daemon_start_process_kwargs() -> dict:
    """Detach the direct daemon-start child from this worker's POSIX session."""
    if os.name == "posix":
        return {"start_new_session": True}
    return {}


class _WindowsLaunchJob:
    """Own the delegated starter until it exits, while allowing daemon breakaway."""

    def __init__(self, root):
        self.permit = Path(root) / "permit"
        self.permit.touch()
        from ctypes import wintypes
        self.kernel = ctypes.WinDLL("kernel32", use_last_error=True)
        self.kernel.CreateJobObjectW.argtypes = [ctypes.c_void_p, wintypes.LPCWSTR]
        self.kernel.CreateJobObjectW.restype = wintypes.HANDLE
        self.kernel.SetInformationJobObject.argtypes = [wintypes.HANDLE, ctypes.c_int, ctypes.c_void_p, wintypes.DWORD]
        self.kernel.TerminateJobObject.argtypes = [wintypes.HANDLE, wintypes.UINT]
        self.kernel.QueryInformationJobObject.argtypes = [wintypes.HANDLE, ctypes.c_int, ctypes.c_void_p, wintypes.DWORD, ctypes.c_void_p]
        self.kernel.CloseHandle.argtypes = [wintypes.HANDLE]
        self.name = r"Local\ws-dev-reload-" + uuid.uuid4().hex
        self.handle = self.kernel.CreateJobObjectW(None, self.name)
        if not self.handle:
            raise ctypes.WinError(ctypes.get_last_error())
        # JOBOBJECT_EXTENDED_LIMIT_INFORMATION: LimitFlags follows two LARGE_INTEGERs.
        # The remaining fields are zero; its size is 144 on Win64 and 112 on Win32.
        limits = ctypes.create_string_buffer(144 if ctypes.sizeof(ctypes.c_void_p) == 8 else 112)
        ctypes.c_uint32.from_buffer(limits, 16).value = 0x2000 | 0x0800
        if not self.kernel.SetInformationJobObject(self.handle, 9, limits, len(limits)):
            error = ctypes.WinError(ctypes.get_last_error())
            self.kernel.CloseHandle(self.handle)
            raise error

    def __enter__(self):
        return self

    def __exit__(self, *exc):
        try:
            self.permit.unlink(missing_ok=True)
            # Also close the admission gate: a delayed WMI runner cannot open a
            # deleted named Job and therefore cannot start a late replacement.
            if not self.kernel.TerminateJobObject(self.handle, 1):
                raise ctypes.WinError(ctypes.get_last_error())
            accounting = ctypes.create_string_buffer(48)
            while True:
                if not self.kernel.QueryInformationJobObject(self.handle, 1, accounting, len(accounting), None):
                    raise ctypes.WinError(ctypes.get_last_error())
                if ctypes.c_uint32.from_buffer(accounting, 40).value == 0:
                    break
                time.sleep(0.01)
        finally:
            self.kernel.CloseHandle(self.handle)


def _run_windows_out_of_job(argv: list[str], env: dict, timeout: float):
    """WMI owns the runner, so a harness Job closing cannot kill its children."""
    deadline = time.monotonic() + timeout
    temp_parent = "D:/Temp" if Path("D:/Temp").is_dir() else None
    with tempfile.TemporaryDirectory(prefix="ws-dev-reload-", dir=temp_parent) as directory, _WindowsLaunchJob(directory) as job:
        root = Path(directory)
        # WMI does not inherit the caller's environment. Carry it all through
        # so shell PATH and harness-specific variables reach the daemon just as
        # they do on the direct path. JSON serialization preserves values
        # containing quotes, newlines, and empty strings without shell parsing.
        overlay = dict(env)
        payload = {"argv": argv, "env": overlay, "cwd": os.getcwd(), "timeout": timeout, "job": job.name,
                   "deadline": time.time() + max(0, deadline - time.monotonic())}
        (root / "input.json").write_text(json.dumps(payload), encoding="utf-8")
        runner = root / "runner.py"
        runner.write_text("""import json, os, subprocess, pathlib, ctypes, time
from ctypes import wintypes
root = pathlib.Path(__file__).parent
p = json.loads((root / 'input.json').read_text(encoding='utf-8'))
# Assignment is mandatory before executing the starter. If the caller has
# already closed the named Job, this runner exits without launching anything.
k = ctypes.WinDLL('kernel32', use_last_error=True)
k.OpenJobObjectW.argtypes = [wintypes.DWORD, wintypes.BOOL, wintypes.LPCWSTR]
k.OpenJobObjectW.restype = wintypes.HANDLE
k.GetCurrentProcess.restype = wintypes.HANDLE
k.AssignProcessToJobObject.argtypes = [wintypes.HANDLE, wintypes.HANDLE]
k.CloseHandle.argtypes = [wintypes.HANDLE]
h = k.OpenJobObjectW(0x0001, False, p['job'])
if not h:
    raise SystemExit(1)
if not k.AssignProcessToJobObject(h, k.GetCurrentProcess()):
    k.CloseHandle(h)
    raise SystemExit(1)
k.CloseHandle(h)
remaining = p['deadline'] - time.time()
if remaining <= 0 or not (root / 'permit').is_file():
    raise SystemExit(1)
env = dict(os.environ)
env.update(p['env'])
try:
    result = subprocess.run(p['argv'], env=env, cwd=p['cwd'], stdin=subprocess.DEVNULL,
                            capture_output=True, timeout=remaining)
    stdout, stderr, code = result.stdout, result.stderr, result.returncode
except subprocess.TimeoutExpired as exc:
    (root / 'timeout').touch()
    stdout, stderr, code = exc.stdout or b'', exc.stderr or b'', 1
except Exception as exc:
    stdout, stderr, code = b'', str(exc).encode('utf-8'), 1
try:
    (root / 'stdout').write_bytes(stdout)
    (root / 'stderr').write_bytes(stderr)
    (root / 'exit.tmp').write_text(str(code), encoding='ascii')
    (root / 'exit.tmp').replace(root / 'exit')
except OSError:
    pass  # The waiting caller may have timed out and removed the directory.
""", encoding="utf-8")
        command = subprocess.list2cmdline([sys.executable, str(runner)])
        quote = lambda value: "'" + value.replace("'", "''") + "'"
        script = ("$ErrorActionPreference='Stop'; $r=Invoke-CimMethod -ClassName Win32_Process "
                  "-MethodName Create -Arguments @{CommandLine=" + quote(command) + "}; "
                  "if ($r.ReturnValue -ne 0) { throw ('Win32_Process.Create: ' + $r.ReturnValue) }")
        encoded = base64.b64encode(script.encode("utf-16-le")).decode("ascii")
        created = subprocess.run(["powershell.exe", "-NoProfile", "-NonInteractive", "-EncodedCommand", encoded],
                                 capture_output=True, text=True, encoding="utf-8", errors="replace",
                                 timeout=max(0.001, deadline - time.monotonic()), check=False)
        if created.returncode:
            raise RuntimeError(f"WMI daemon-start delegation failed: {created.stderr}")
        while not (root / "exit").is_file():
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                raise subprocess.TimeoutExpired(argv, timeout)
            time.sleep(min(0.05, remaining))
        if (root / "timeout").exists():
            raise subprocess.TimeoutExpired(argv, timeout)
        return subprocess.CompletedProcess(argv, int((root / "exit").read_text(encoding="ascii")),
                                           (root / "stdout").read_bytes().decode("utf-8", errors="replace"),
                                           (root / "stderr").read_bytes().decode("utf-8", errors="replace"))


def run_daemon_start(launcher, staged: Path, build_time: int, plugin_dir: Path = DAEMON_PACKAGE,
                     *, timeout: float = START_TIMEOUT_SECONDS, perf_watch: bool = True) -> dict:
    env = dict(os.environ)
    # A daemon restart may be initiated from a worker shell. Never let that
    # worker's session identity, authority, or dashboard choice reach the
    # detached daemon or its launchd plist.
    for name in (
        "WS_MCP_DASHBOARD_DEV_SOURCE",
        "WS_HOSTED_SESSION",
        "WS_HOSTED_SESSION_KEY",
        "WS_HOSTED_SESSION_ROW",
        "WS_MCP_HARNESS_PID",
        "WS_MCP_SESSION_URL",
        "WS_MCP_SESSION_TOKEN",
        "WS_MCP_PERMISSION_LEVEL",
        "WS_MCP_ALLOWED_TOOLS",
        "WS_MCP_NO_DASHBOARD",
        "WS_MCP_PI_TOKEN",
        "WS_MCP_PI_ENDPOINT",
        "WS_MCP_AGENT_SESSION_KEY",
    ):
        env.pop(name, None)
    # restart_daemon retains the starter lock through start and rollback.
    env["WS_MCP_LAUNCHER_START_LOCK_HELD"] = "1"
    # Dev daemon reloads suppress the standalone Win32 startup splash.
    env["WS_MCP_DAEMON_NO_SPLASH"] = "1"
    if perf_watch:
        env["WS_MCP_DASHBOARD_PPROF"] = "1"
    # Set, not defaulted: a shell inside a harness session can inherit a
    # versioned plugin-cache path, and this command means this checkout.
    env["WS_RSRC_ROOT"] = str(plugin_dir / "rsrc")
    env["WS_SKILLS_ROOT"] = str(plugin_dir / "skills")
    # The daemon starts session holders with the interpreter that started it.
    if not env.get("WS_MCP_HOLDER_PYTHON") and sys.executable:
        env["WS_MCP_HOLDER_PYTHON"] = sys.executable
    argv = [str(staged), "daemon-start", "--replace", "--build-time", str(build_time)]
    print("running: " + " ".join(argv))
    if _needs_windows_out_of_job_launch():
        proc = _run_windows_out_of_job(argv, env, timeout)
    else:
        proc = subprocess.run(
            argv,
            env=env,
            stdin=subprocess.DEVNULL,
            capture_output=True,
            text=True,
            encoding="utf-8",
            errors="replace",
            timeout=timeout,
            check=False,
            **_daemon_start_process_kwargs(),
        )
    for line in proc.stderr.splitlines():
        print(f"daemon-start: {line}")
    diagnostic = f"daemon-start exited {proc.returncode}: {proc.stdout.strip()}"
    try:
        report = json.loads(proc.stdout.strip().splitlines()[-1])
        if not isinstance(report, dict) or not isinstance(report.get("outcome"), str) or not report["outcome"]:
            raise ValueError("missing outcome")
    except (ValueError, IndexError) as exc:
        if proc.returncode != 0:
            raise RuntimeError(diagnostic) from exc
        raise RuntimeError(f"daemon-start printed no valid report line: {proc.stdout!r}") from exc
    if proc.returncode != 0:
        if proc.returncode != 1 or report["outcome"] != "unavailable":
            raise RuntimeError(diagnostic)
        # Ensure can time out before its detached child publishes the endpoint.
        # Only this result permits REST reconciliation, never another starter.
        print(f"daemon-start: {diagnostic}")
    else:
        print(f"daemon-start: {proc.stdout.strip()}")
    return report


def seed_package(launcher, plugin_dir: Path, built: Path) -> str:
    """Seed the built exe as plugin_dir's launcher runtime; return the report line."""
    os_name = launcher.host_os()
    if launcher.read_local_devenv_contract(plugin_dir, os_name) is None:
        return "not local-devenv"
    contract_path = plugin_dir / "runtime.json"
    contract = launcher.read_runtime_contract(contract_path)
    platform_name = f"{os_name}-{launcher.host_arch()}"
    runtime_dir = Path(os.environ.get("WS_MCP_RUNTIME_DIR", str(plugin_dir / ".runtime" / platform_name)))
    binary = runtime_dir / launcher.runtime_binary_name(contract, contract_path, os_name)
    identity = launcher.read_runtime_metadata(built)
    if identity is None:
        return "skipped (build metadata missing or hash mismatch)"
    if not launcher.runtime_capabilities_compatible(built, contract, allow_same_minor=True):
        return "skipped (build identity incompatible with package)"
    fingerprint = launcher.local_devenv_source_fingerprint(plugin_dir, os_name)
    runtime_dir.mkdir(parents=True, exist_ok=True)
    if not (binary.is_file() and launcher.sha256_file(binary) == launcher.sha256_file(built)):
        tmp = launcher.unique_runtime_temp_path(runtime_dir, f"{binary.name}.seed")
        try:
            shutil.copyfile(built, tmp)
            # A running launcher's exe is locked on Windows and the launcher has
            # no way around that either (it retries, then keeps the old one), so
            # a locked target is skipped rather than worked around.
            os.replace(tmp, binary)
        except OSError as exc:
            tmp.unlink(missing_ok=True)
            return f"skipped ({binary.name} not replaceable, likely in use: {exc})"
    launcher.write_runtime_metadata(binary, identity)
    launcher.write_compatibility_stamp(binary, contract, contract_path, runtime_dir, fingerprint)
    if not launcher.compatibility_stamp_current(binary, contract, contract_path, runtime_dir, fingerprint):
        return "skipped (compatibility stamp not written)"
    return f"seeded {binary}"


def seed_packages(launcher, built: Path) -> None:
    for name in SEED_PACKAGES:
        try:
            result = seed_package(launcher, REPO / name, built)
        except (OSError, RuntimeError, SystemExit) as exc:
            result = f"skipped ({exc})"
        print(f"seed {name}: {result}")


class ReplacementRefusedError(RuntimeError):
    """The starter retained a daemon with a different version."""


def check_replacement_version(launcher, staged: Path, report: dict) -> None:
    if report.get("outcome") != "running" or not report.get("version"):
        return
    identity = launcher.read_runtime_metadata(staged)
    target = (identity or {}).get("version")
    running = report["version"]
    if target and running != target:
        raise ReplacementRefusedError(
            f"running daemon version {running} refused replacement by target version {target} "
            f"(PID {report.get('pid')}); check the staged build version and select the intended build. "
            "The daemon downgrade guard remains enforced."
        )


class HealthConfirmationError(RuntimeError):
    pass


def matches_expected_daemon(health: dict | None, digest: str, build_time: int | None = None) -> bool:
    return (health is not None and health.get("content_hash") == digest
            and (build_time is None or health.get("build_time") == build_time))


def recheck_live_replacement(launcher, daemon_dir: Path, digest: str,
                             *, build_time: int | None = None,
                             settle_seconds: float = RECOVERY_SETTLE_SECONDS) -> tuple[dict | None, dict | None]:
    """Poll /health briefly after a daemon-start failure/timeout to detect a live replacement."""
    deadline = time.monotonic() + settle_seconds
    while True:
        remaining = deadline - time.monotonic()
        probe_timeout = max(0.1, min(3.0, remaining)) if remaining > 0 else 0.5
        try:
            endpoint, health = current_health(launcher, daemon_dir, timeout=probe_timeout)
        except RuntimeError:
            return None, None
        if endpoint is not None and matches_expected_daemon(health, digest, build_time):
            return endpoint, health
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            return None, None
        time.sleep(min(0.2, remaining))


def confirm_daemon(launcher, daemon_dir: Path, digest: str, deadline: float, report: dict,
                   *, build_time: int | None = None, predecessor_pid: int | None = None) -> tuple[dict, dict]:
    # daemon-start already finished: reconcile a late endpoint briefly, rather
    # than spending the remaining full lifecycle budget on a failed starter.
    unavailable = report["outcome"] == "unavailable"
    if unavailable:
        deadline = min(deadline, time.monotonic() + RECOVERY_SETTLE_SECONDS)
    after = None
    while (remaining := deadline - time.monotonic()) > 0:
        endpoint, after = current_health(launcher, daemon_dir, timeout=min(3.0, remaining))
        if time.monotonic() >= deadline:
            break
        if matches_expected_daemon(after, digest, build_time):
            if report["outcome"] == "unavailable":
                print("daemon-start recovered: expected build confirmed over REST")
            return endpoint, after
        time.sleep(min(0.2, max(0, deadline - time.monotonic())))
    diagnostic = ""
    if unavailable:
        # These probes are diagnostic only. A PID (possibly recycled) never
        # authorizes signalling or proves singleton absence.
        alive = launcher.endpoint_process_alive({"pid": predecessor_pid})
        state = "still alive" if alive is True else "exited" if alive is False else "unknown"
        absent = launcher.daemon_absence_proven(daemon_dir)
        lock = "free" if absent else "held or unqueryable"
        diagnostic = f"; predecessor PID {predecessor_pid}: {state}; dashboard lock: {lock}"
    raise HealthConfirmationError(
        f"expected build was not confirmed over /health within the lifecycle deadline "
        f"(outcome {report['outcome']}; observed {describe(after)}){diagnostic}"
    )


def rollback_target(launcher, daemon_dir: Path, before: dict | None) -> dict:
    try:
        record = launcher.read_running_executable(daemon_dir)
    except (OSError, ValueError) as exc:
        raise RuntimeError(f"rollback target missing or invalid: {exc}") from exc
    if before is not None and record["binary_sha256"] != before.get("content_hash"):
        raise RuntimeError("rollback target does not match the running daemon")
    return record


def capture_daemon_process(resources: ExitStack, pid: int):
    """Keep an OS reference so rollback cannot signal a recycled PID."""
    if os.name == "nt":
        import _winapi

        handle = _winapi.OpenProcess(0x00100001, False, pid)  # SYNCHRONIZE | PROCESS_TERMINATE
        resources.callback(_winapi.CloseHandle, handle)

        def stop(timeout):
            if _winapi.WaitForSingleObject(handle, 0) == _winapi.WAIT_OBJECT_0:
                return True
            _winapi.TerminateProcess(handle, 1)
            return _winapi.WaitForSingleObject(handle, int(timeout * 1000)) == _winapi.WAIT_OBJECT_0

        return stop
    if hasattr(os, "pidfd_open") and hasattr(signal, "pidfd_send_signal"):
        fd = os.pidfd_open(pid)
        resources.callback(os.close, fd)

        def stop(timeout):
            try:
                signal.pidfd_send_signal(fd, signal.SIGKILL)
            except ProcessLookupError:
                return True
            return bool(select.select([fd], [], [], timeout)[0])

        return stop
    return None


def capture_reported_process(launcher, daemon_dir: Path, resources: ExitStack, report: dict,
                             before: dict | None, digest: str, build_time: int):
    # Even if /health never answered, the starter and the singleton's own
    # record can identify a published successor from this invocation.
    pid = report.get("pid")
    if type(pid) is not int or pid <= 0 or pid == (before or {}).get("pid"):
        return None
    endpoint = launcher.read_daemon_endpoint(daemon_dir)
    if endpoint is None or endpoint.get("pid") != pid:
        return None
    try:
        record = launcher.read_running_executable(daemon_dir)
        if record["binary_sha256"] == digest and record["build_time"] == build_time:
            return capture_daemon_process(resources, pid)
    except (OSError, ValueError):
        pass  # A dead process may already have released the lock.
    return None


PERF_LOG = REPO / "ai-docs/perf/reload-perf.local.jsonl"


def perf_history():
    try:
        lines = PERF_LOG.read_text(encoding="utf-8").splitlines()
    except FileNotFoundError:
        return []
    rows = []
    for line in lines:
        try:
            row = json.loads(line)
            if isinstance(row, dict):
                rows.append(row)
        except ValueError:
            pass  # Ignore torn lines without losing prior history.
    return rows


def perf_append(record):
    # Owner-requested repo-local history: one append, no intermediate files.
    PERF_LOG.parent.mkdir(parents=True, exist_ok=True)
    with PERF_LOG.open("a", encoding="utf-8") as stream:
        stream.write(json.dumps(record, ensure_ascii=True) + chr(10))


def perf_request(endpoint, method, route, headers=None, body=None):
    conn = http.client.HTTPConnection("127.0.0.1", int(endpoint["port"]), timeout=2)
    try:
        start = time.monotonic()
        conn.request(method, route, body=body, headers=headers or {})
        response = conn.getresponse()
        first = response.read(1)
        ttfb = (time.monotonic() - start) * 1000
        data = first + response.read()
        if response.status != 200:
            raise RuntimeError(f"{route}: HTTP {response.status}")
        return data.decode("utf-8", errors="replace"), ttfb
    finally:
        conn.close()


def perf_compare(record, prior):
    if prior is None:
        return None
    change = record["total_ops_s"] - prior["total_ops_s"]
    sites, old = record["sites_ops_s"], prior["sites_ops_s"]
    movers = sorted(({"site": k, "delta_ops_s": sites.get(k, 0) - old.get(k, 0)}
                     for k in sites.keys() | old.keys()),
                    key=lambda r: (-abs(r["delta_ops_s"]), r["site"]))[:5]
    return {"delta_ops_s": change,
            "percent": change / prior["total_ops_s"] * 100 if prior["total_ops_s"] else None,
            "heap_alloc_mb": record["heap_alloc_mb"] - prior["heap_alloc_mb"],
            "ttfb_ms": {k: record["ttfb_ms"][k] - prior["ttfb_ms"][k] for k in record["ttfb_ms"]},
            "max_site_increase_ops_s": max((sites.get(k, 0) - old.get(k, 0) for k in sites.keys() | old.keys()), default=0),
            "top_movers": movers}


def perf_references(rows, host, system):
    records = [r for r in rows if r.get("kind") == "reload" and
               (r.get("host"), r.get("os")) == (host, system)]
    completed = [r for r in records if not r["partial"]]
    pins = [r["record_id"] for r in rows if r.get("kind") == "baseline" and
            (r.get("host"), r.get("os")) == (host, system)]
    baseline = next((r for r in reversed(records) if pins and r["id"] == pins[-1]), None)
    return (completed or records or [None])[-1], baseline


def perf_urgency(record):
    d = record.get("previous_delta")
    if d and ((record["total_ops_s"] >= 2 * record["previous_ops_s"] and d["delta_ops_s"] >= 50)
              or d["max_site_increase_ops_s"] >= 50):
        return "alarm"
    return "normal"


def perf_log(last=10):
    print("SHA          partial  I/O ops/s  Heap MB  TTFB ms  delta ops/s")
    for r in [r for r in perf_history() if r.get("kind") == "reload"][-last:]:
        d = r.get("previous_delta")
        print(f"{r['sha'][:12]:12} {str(r['partial']):7} {r['total_ops_s']:9.2f} "
              f"{r['heap_alloc_mb']:8.2f} {r['ttfb_ms']['dashboard']:8.2f} "
              + (f"{d['delta_ops_s']:+.2f}" if d else "n/a"))
    return 0


def perf_baseline(pin=None):
    rows = perf_history()
    host, system = platform.node(), platform.system()
    if pin is not None:
        matches = [r for r in rows if r.get("kind") == "reload" and
                   (r.get("host"), r.get("os")) == (host, system) and r["sha"].startswith(pin)]
        if not matches:
            raise ValueError("no matching reload record on this host/OS")
        marker = {"kind": "baseline", "host": host, "os": system, "record_id": matches[-1]["id"]}
        perf_append(marker)
        rows.append(marker)
    _, baseline = perf_references(rows, host, system)
    print(json.dumps(baseline, ensure_ascii=True) if baseline else "No pinned baseline")
    return 0


class PerfWatch:
    def __init__(self, launcher, expected, seconds, warmup):
        self.endpoint = launcher.read_daemon_endpoint(launcher.proxy_daemon_dir(dict(os.environ)))
        self.expected, self.start, self.failed = expected, None, False
        self.ready = time.monotonic() + min(warmup, seconds / 2)
        self.rows = perf_history()
        cookie, _ = perf_request(self.endpoint, "POST", "/auth/cookie",
                                 {"Authorization": f"Bearer {self.endpoint['token']}"})
        cookie = json.loads(cookie)
        if cookie.get("name") != "ws_dashboard_localhost" or not cookie.get("value"):
            raise ValueError("cookie exchange failed")
        self.headers = {"Cookie": f"ws_dashboard_localhost={cookie['value']}"}

    def snapshot(self):
        streams, _ = perf_request(self.endpoint, "GET", "/debug/pprof/streams", self.headers)
        counters = {k: float(v) for k, v in json.loads(streams).items() if k.startswith("file_io_")}
        if "file_io_total" not in counters:
            raise ValueError("streams missing file_io_total")
        heap, _ = perf_request(self.endpoint, "GET", "/debug/pprof/heap?debug=1", self.headers)
        memory = {}
        for name in ("HeapAlloc", "HeapInuse"):
            match = re.search(r"^#?\s*" + name + r"\s*=\s*(\d+)", heap, re.MULTILINE)
            if not match:
                raise ValueError(f"heap missing {name}")
            memory[name] = int(match[1]) / (1024 * 1024)
        ttfb = {name: perf_request(self.endpoint, "GET", route, headers)[1]
                for name, route, headers in (("health", "/health", {}), ("dashboard", "/", self.headers))}
        return {"time": time.monotonic(), "counters": counters, "memory": memory, "ttfb_ms": ttfb}

    def tick(self, end=False, early=False):
        if self.failed:
            return
        try:
            if self.start is None:
                if time.monotonic() >= self.ready:
                    self.start = self.snapshot()
                return
            if not end:
                return
            finish = self.snapshot()
            elapsed = finish["time"] - self.start["time"]
            if elapsed <= 0:
                raise ValueError("empty measurement window")
            rates = {k: (v - self.start["counters"].get(k, 0)) / elapsed
                     for k, v in finish["counters"].items()}
            if any(v < 0 for v in rates.values()):
                raise ValueError("counter reset during watch")
            sites = {}
            for key, value in rates.items():
                if key.startswith("file_io_site:"):
                    key = re.sub(r":\d+(?=:[^:]+$)", "", key.removeprefix("file_io_site:"))
                    sites[key] = sites.get(key, 0) + value
            record = {"kind": "reload", "id": uuid.uuid4().hex, "timestamp": time.time(),
                      "host": platform.node(), "os": platform.system(),
                      "sha": self.expected.get("source_commit", self.expected.get("content_hash", "unknown")),
                      "duration_s": elapsed, "partial": early or elapsed < 120,
                      "total_ops_s": rates["file_io_total"], "sites_ops_s": sites,
                      "counters_ops_s": {k: v for k, v in rates.items() if not k.startswith("file_io_site:")},
                      "top_raw_sites": dict(sorted(((k, v) for k, v in rates.items() if k.startswith("file_io_site:")),
                                                   key=lambda pair: -pair[1])[:20]),
                      "heap_alloc_mb": finish["memory"]["HeapAlloc"],
                      "heap_inuse_mb": finish["memory"]["HeapInuse"], "ttfb_ms": finish["ttfb_ms"]}
            previous, baseline = perf_references(self.rows, record["host"], record["os"])
            record["previous_ops_s"] = previous["total_ops_s"] if previous else None
            record["previous_delta"] = perf_compare(record, previous)
            record["baseline_delta"] = perf_compare(record, baseline)
            summary = {k: record[k] for k in ("sha", "duration_s", "partial", "total_ops_s",
                       "heap_alloc_mb", "heap_inuse_mb", "ttfb_ms", "previous_delta", "baseline_delta")}
            print("PERF_DELTA " + json.dumps(summary, ensure_ascii=True, sort_keys=True))
            perf_append(record)
            message = (f"리로드 성능: I/O {record['total_ops_s']:.2f} ops/s, "
                       f"HeapAlloc {record['heap_alloc_mb']:.2f} MB, "
                       f"TTFB {record['ttfb_ms']['dashboard']:.2f} ms; "
                       + json.dumps(record['previous_delta'], ensure_ascii=False))
            perf_request(self.endpoint, "POST", "/internal/user-alert",
                         {"Authorization": f"Bearer {self.endpoint['token']}", "Content-Type": "application/json"},
                         json.dumps({"title": "리로드 성능 비교", "message": message,
                                     "urgency": perf_urgency(record)}).encode("utf-8"))
        except Exception as exc:
            self.failed = True
            print(f"warning: perf watch unavailable ({exc})", file=sys.stderr)


def watch_daemon(launcher, port: int, expected: dict, seconds: float, perf=None) -> dict:
    if seconds > 0:
        print(f"watching daemon health for {seconds:g}s (pass --health-window 0 to skip)...", flush=True)
    deadline = time.monotonic() + seconds
    while True:
        if perf:
            perf.tick()
        wake = min(deadline, perf.ready) if perf and perf.start is None and not perf.failed else deadline
        time.sleep(min(HEALTH_INTERVAL_SECONDS, max(0, wake - time.monotonic())))
        try:
            health = launcher.daemon_health(port, 3.0)
        except launcher.DaemonHung as exc:
            if perf:
                perf.tick(end=True, early=True)
            raise RuntimeError("replacement stopped answering /health") from exc
        if health is None or any(health.get(key) != expected.get(key) for key in ("pid", "content_hash", "build_time")):
            if perf:
                perf.tick(end=True, early=True)
            raise RuntimeError(f"replacement failed its /health check (observed {describe(health)})")
        if time.monotonic() >= deadline:
            if perf:
                perf.tick(end=True)
            return health


def restore_daemon(launcher, daemon_dir: Path, previous: dict, stop,
                   *, replacement_digest: str | None = None,
                   replacement_build_time: int | None = None) -> dict:
    if replacement_digest is not None:
        try:
            _, live = current_health(launcher, daemon_dir, timeout=1.0)
        except RuntimeError:
            live = None
        if matches_expected_daemon(live, replacement_digest, replacement_build_time):
            raise RuntimeError("refusing rollback: replacement build is already live and healthy on /health")
    deadline = time.monotonic() + ROLLBACK_STOP_SECONDS
    if stop is not None and not stop(ROLLBACK_STOP_SECONDS):
        raise RuntimeError("replacement process did not exit")
    while not launcher.daemon_absence_proven(daemon_dir):
        if stop is None:
            raise RuntimeError("dashboard lock is held and the replacement process could not be identified safely")
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            raise RuntimeError("dashboard lock did not release after terminating the replacement")
        time.sleep(min(0.2, remaining))
    deadline = time.monotonic() + START_TIMEOUT_SECONDS
    report = run_daemon_start(launcher, Path(previous["executable"]), previous["build_time"])
    _, health = confirm_daemon(launcher, daemon_dir, previous["binary_sha256"],
                               deadline, report)
    return health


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


def fast_kill_predecessor(launcher, daemon_dir: Path, before: dict | None,
                          timeout: float = 5.0) -> None:
    pid = (before or {}).get("pid")
    if (type(pid) is not int or pid <= 0 or not before.get("content_hash")
            or type(before.get("build_time")) is not int):
        raise RuntimeError("refusing fast-kill: predecessor identity is not confirmed by /health")
    with ExitStack() as resources:
        stop = capture_daemon_process(resources, pid)
        if stop is None:
            raise RuntimeError("refusing fast-kill: no safe OS process reference is available")
        # Capture first, then recheck the live daemon. A recycled PID cannot
        # confirm the original identity; later exits leave stop bound to the
        # retained OS object, never a replacement process using the same PID.
        endpoint, health = current_health(launcher, daemon_dir)
        if (endpoint is None or endpoint.get("pid") != pid or health is None
                or any(health.get(key) != before.get(key)
                       for key in ("pid", "content_hash", "build_time"))):
            raise RuntimeError("refusing fast-kill: predecessor identity changed after process capture")
        print(f"fast-kill: terminating verified predecessor PID {pid}")
        if not stop(timeout):
            raise RuntimeError("fast-kill: predecessor process did not exit")
    deadline = time.monotonic() + timeout
    while not launcher.daemon_absence_proven(daemon_dir):
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            raise RuntimeError("fast-kill: dashboard lock did not release")
        time.sleep(min(0.1, remaining))


def restart_daemon(launcher, daemon_dir: Path, bin_dir: Path, built: Path, digest: str, health_window: float,
                   *, stage: bool = True, embedded: bool = False, perf_warmup: float = 30, no_perf_watch: bool = False,
                   fast_kill: bool = False) -> int:
    deadline = time.monotonic() + START_TIMEOUT_SECONDS
    starter = launcher.LauncherStartLock(daemon_dir)
    try:
        while True:
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                raise RuntimeError("lifecycle deadline expired waiting for the launcher starter lock")
            if starter.acquire():
                break
            time.sleep(min(0.2, remaining))

        remaining = deadline - time.monotonic()
        if remaining <= 0:
            raise RuntimeError("lifecycle deadline expired before daemon-start")
        predecessor = launcher.read_daemon_endpoint(daemon_dir)
        _, before = current_health(launcher, daemon_dir, timeout=min(3.0, remaining))
        predecessor_pid = (before or predecessor or {}).get("pid")
        print(f"daemon before: {describe(before)}")
        if time.monotonic() >= deadline:
            raise RuntimeError("lifecycle deadline expired before daemon-start")
        prior_path = None
        if not embedded:
            probe_started = time.monotonic()
            try:
                status = live_source_request("status")
                if isinstance(status, dict) and status.get("active") and isinstance(status.get("path"), str) and status["path"]:
                    prior_path = status["path"]
            except (RuntimeError, OSError, ValueError, KeyError, TypeError, http.client.HTTPException):
                pass  # An unavailable status endpoint must never prevent reload.
            finally:
                deadline += time.monotonic() - probe_started
        previous = None
        if health_window:
            previous = rollback_target(launcher, daemon_dir, before)
            if stage:
                target = bin_dir / launcher.staged_daemon_name(built, digest)
                if target.resolve() == Path(previous["executable"]).resolve() and digest != previous["binary_sha256"]:
                    raise RuntimeError("staging would overwrite the rollback target")
        if stage:
            # Staging leaves other content-addressed entries alone. The daemon
            # replaces the last-running record, so retain the old value in memory.
            staged = launcher.stage_daemon_binary(built, bin_dir)
            print(f"staged: {staged}")
        else:
            staged = built
            print(f"staged (reused): {staged}")
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            raise RuntimeError("lifecycle deadline expired before daemon-start")
        start_timeout = max(remaining, MIN_DAEMON_START_TIMEOUT_SECONDS)
        confirm_deadline = max(deadline, time.monotonic() + start_timeout)
        build_time = int(time.time() * 1000)
        with ExitStack() as process:
            stop = None
            report = None
            endpoint = None
            after = None
            target_build_time = build_time if health_window else None

            def rollback_and_report(exc: Exception) -> int:
                failed = f"{staged.name} ({digest[:12]})"
                wedged = isinstance(getattr(exc, "__cause__", None), launcher.DaemonHung)
                try:
                    restored = restore_daemon(
                        launcher, daemon_dir, previous, stop,
                        replacement_digest=None if wedged else digest,
                        replacement_build_time=None if wedged else target_build_time,
                    )
                except (OSError, RuntimeError, subprocess.SubprocessError) as rollback_error:
                    print(f"error: build {failed} failed ({exc}); rollback to {previous['version']} "
                          f"failed ({rollback_error}); manual action is needed", file=sys.stderr)
                else:
                    print(f"error: build {failed} failed ({exc}); restored {describe(restored)}", file=sys.stderr)
                return 1

            if fast_kill:
                fast_kill_predecessor(launcher, daemon_dir, before, timeout=5.0)
            try:
                report = run_daemon_start(launcher, staged, build_time, timeout=start_timeout, perf_watch=not no_perf_watch)
                check_replacement_version(launcher, staged, report)
                endpoint, after = confirm_daemon(launcher, daemon_dir, digest, confirm_deadline, report,
                                                 build_time=target_build_time, predecessor_pid=predecessor_pid)
            except (OSError, RuntimeError, subprocess.SubprocessError) as exc:
                if isinstance(exc, ReplacementRefusedError):
                    print(f"error: {exc}", file=sys.stderr)
                    return 1
                if report is None and (previous is not None or isinstance(exc, subprocess.TimeoutExpired)):
                    endpoint, after = recheck_live_replacement(
                        launcher, daemon_dir, digest, build_time=target_build_time,
                    )
                if after is not None:
                    print(f"daemon-start recovered ({exc}): expected build confirmed over /health")
                else:
                    if previous is None:
                        if isinstance(exc, HealthConfirmationError):
                            print(f"error: {exc}", file=sys.stderr)
                            return 1
                        raise
                    if report is not None:
                        stop = capture_reported_process(launcher, daemon_dir, process, report, before, digest, build_time)
                    return rollback_and_report(exc)

            if health_window:
                try:
                    pid = after.get("pid")
                    if (type(pid) is int and pid > 0 and pid == endpoint.get("pid")
                            and pid != (before or {}).get("pid") and after.get("build_time") == build_time):
                        try:
                            stop = capture_daemon_process(process, pid)
                        except OSError:
                            pass  # A dead process may already have released the lock.
                    perf = None
                    if not no_perf_watch:
                        try:
                            perf = PerfWatch(launcher, after, health_window, perf_warmup)
                        except Exception as exc:
                            print(f"warning: perf watch unavailable ({exc})", file=sys.stderr)
                    after = watch_daemon(launcher, int(endpoint["port"]), after, health_window, perf=perf)
                except (OSError, RuntimeError, subprocess.SubprocessError) as exc:
                    return rollback_and_report(exc)
            print(f"daemon after:  {describe(after)}")
            if prior_path:
                try:
                    if not Path(prior_path).is_dir():
                        print(f"warning: live-source restore skipped (path missing): {prior_path}; running on embedded assets", file=sys.stderr)
                    else:
                        restored = live_source_request("swap", Path(prior_path))
                        print(f"live-source restored: {prior_path} (generation={restored.get('generation')})")
                except (RuntimeError, OSError, ValueError, KeyError, TypeError, http.client.HTTPException) as exc:
                    print(f"warning: live-source restore failed ({exc}); running on embedded assets", file=sys.stderr)
            return 0
    finally:
        starter.close()


def live_source_request(action: str, path: Path | None = None) -> dict:
    launcher = load_launcher()
    endpoint = launcher.read_daemon_endpoint(launcher.proxy_daemon_dir(dict(os.environ)))
    if endpoint is None:
        raise RuntimeError("no running daemon endpoint")
    port = int(endpoint["port"])
    origin = f"http://127.0.0.1:{port}"

    def request(method, route, headers, body=None):
        conn = http.client.HTTPConnection("127.0.0.1", port, timeout=15)
        try:
            conn.request(method, route, body=body, headers=headers)
            response = conn.getresponse()
            data = response.read().decode("utf-8", errors="replace")
            cookies = response.getheaders()
            if response.status != (303 if route == "/dev/ems/revert" else 200):
                raise RuntimeError(f"HTTP {response.status}: {data.strip()}")
            return response.status, data, cookies
        finally:
            conn.close()

    _, data, _ = request("POST", "/auth/cookie", {"Authorization": f"Bearer {endpoint['token']}"})
    cookie = json.loads(data)
    if cookie.get("name") != "ws_dashboard_localhost" or not cookie.get("value"):
        raise RuntimeError("daemon did not issue ws_dashboard_localhost cookie")
    if action == "status":
        _, data, _ = request("GET", "/api/dev/live-source", {"Cookie": f"ws_dashboard_localhost={cookie['value']}"})
        return json.loads(data)
    body = None
    if action == "swap":
        path = path.resolve()
        tool = path / "agents-plugin-tool" if (path / "agents-plugin-tool").is_dir() else path
        generated = tool / "internal" / "wsdashboard" / "assets" / "generated"
        if not any(generated.glob("*.mjs")):
            print(f"warning: no .mjs bundles in {generated}; build frontend bundles before loading pages", file=sys.stderr)
        body = json.dumps({"path": str(path)}).encode("utf-8")
    headers = {"Origin": origin, "Cookie": f"ws_dashboard_localhost={cookie['value']}",
               "Content-Type": "application/json"}
    route = "/api/dev/live-source/swap" if action == "swap" else "/dev/ems/revert"
    status, data, _ = request("POST", route, headers, body)
    if action == "revert":
        if status != 303:
            raise RuntimeError(f"unexpected revert response: HTTP {status}")
        return {}
    return json.loads(data)


def live_source(action: str, path: Path | None = None) -> int:
    status = live_source_request(action, path)
    if action == "status":
        for key in ("active", "path", "generation", "build", "swap_allowed", "last_error"):
            print(f"{key}: {status.get(key)}")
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
    args = parser.parse_args(argv)
    try:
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
