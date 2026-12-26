from __future__ import annotations

import posixpath
import re

# The per-daemon root of an exec job's Go temp directories.
_JOB_GOTMP_ROOT = re.compile(r"ws-gotmp-[0-9a-f]{12}")


def _is_job_gotmp(dev, value: str) -> bool:
    """Match a per-job root or its direct child, as the Go childenv rule does.

    Layouts: <temp>/ws-gotmp-<12 hex>[/<job>] and <dir>/exec-exits/gotmp[/<job>].
    Case folds only where normcase does (Windows); backslashes are read as
    separators on every host so Windows-form paths always match.
    """
    clean = posixpath.normpath(dev.os.path.normcase(value).replace("\\", "/"))

    def is_root(path: str) -> bool:
        parent, name = posixpath.split(path)
        return bool(_JOB_GOTMP_ROOT.fullmatch(name)) or (name == "gotmp" and posixpath.basename(parent) == "exec-exits")

    return is_root(clean) or is_root(posixpath.dirname(clean))


def _needs_windows_out_of_job_launch(dev) -> bool:
    """Detect a killing Job whose children cannot break away; API failures opt out."""
    if dev.sys.platform != "win32":
        return False
    override = dev.os.environ.get("WS_DEV_DAEMON_OUT_OF_JOB")
    if override in ("0", "1"):
        return override == "1"
    try:
        ctypes = dev.ctypes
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


def _daemon_start_process_kwargs(dev) -> dict:
    """Detach the direct daemon-start child from this worker's POSIX session."""
    if dev.os.name == "posix":
        return {"start_new_session": True}
    return {}


class _WindowsLaunchJob:
    """Own the delegated starter until it exits, while allowing daemon breakaway."""

    def __init__(self, root):
        dev = self._dev
        ctypes = dev.ctypes
        self.permit = dev.Path(root) / "permit"
        self.permit.touch()
        from ctypes import wintypes
        self.kernel = ctypes.WinDLL("kernel32", use_last_error=True)
        self.kernel.CreateJobObjectW.argtypes = [ctypes.c_void_p, wintypes.LPCWSTR]
        self.kernel.CreateJobObjectW.restype = wintypes.HANDLE
        self.kernel.SetInformationJobObject.argtypes = [wintypes.HANDLE, ctypes.c_int, ctypes.c_void_p, wintypes.DWORD]
        self.kernel.TerminateJobObject.argtypes = [wintypes.HANDLE, wintypes.UINT]
        self.kernel.QueryInformationJobObject.argtypes = [wintypes.HANDLE, ctypes.c_int, ctypes.c_void_p, wintypes.DWORD, ctypes.c_void_p]
        self.kernel.CloseHandle.argtypes = [wintypes.HANDLE]
        self.name = r"Local\ws-dev-reload-" + dev.uuid.uuid4().hex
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
        dev = self._dev
        ctypes = dev.ctypes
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
                dev.time.sleep(0.01)
        finally:
            self.kernel.CloseHandle(self.handle)


def _run_windows_out_of_job(dev, argv: list[str], env: dict, timeout: float):
    """WMI owns the runner, so a harness Job closing cannot kill its children."""
    deadline = dev.time.monotonic() + timeout
    temp_parent = "D:/Temp" if dev.Path("D:/Temp").is_dir() else None
    with dev.tempfile.TemporaryDirectory(prefix="ws-dev-reload-", dir=temp_parent) as directory, dev._WindowsLaunchJob(directory) as job:
        root = dev.Path(directory)
        # WMI does not inherit the caller's environment. Carry it all through
        # so shell PATH and harness-specific variables reach the daemon just as
        # they do on the direct path. JSON serialization preserves values
        # containing quotes, newlines, and empty strings without shell parsing.
        overlay = dict(env)
        payload = {"argv": argv, "env": overlay, "cwd": dev.os.getcwd(), "timeout": timeout, "job": job.name,
                   "deadline": dev.time.time() + max(0, deadline - dev.time.monotonic())}
        (root / "input.json").write_text(dev.json.dumps(payload), encoding="utf-8")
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
        command = dev.subprocess.list2cmdline([dev.sys.executable, str(runner)])
        quote = lambda value: "'" + value.replace("'", "''") + "'"
        script = ("$ErrorActionPreference='Stop'; $r=Invoke-CimMethod -ClassName Win32_Process "
                  "-MethodName Create -Arguments @{CommandLine=" + quote(command) + "}; "
                  "if ($r.ReturnValue -ne 0) { throw ('Win32_Process.Create: ' + $r.ReturnValue) }")
        encoded = dev.base64.b64encode(script.encode("utf-16-le")).decode("ascii")
        created = dev.subprocess.run(["powershell.exe", "-NoProfile", "-NonInteractive", "-EncodedCommand", encoded],
                                     capture_output=True, text=True, encoding="utf-8", errors="replace",
                                     timeout=max(0.001, deadline - dev.time.monotonic()), check=False)
        if created.returncode:
            raise RuntimeError(f"WMI daemon-start delegation failed: {created.stderr}")
        while not (root / "exit").is_file():
            remaining = deadline - dev.time.monotonic()
            if remaining <= 0:
                raise dev.subprocess.TimeoutExpired(argv, timeout)
            dev.time.sleep(min(0.05, remaining))
        if (root / "timeout").exists():
            raise dev.subprocess.TimeoutExpired(argv, timeout)
        return dev.subprocess.CompletedProcess(argv, int((root / "exit").read_text(encoding="ascii")),
                                               (root / "stdout").read_bytes().decode("utf-8", errors="replace"),
                                               (root / "stderr").read_bytes().decode("utf-8", errors="replace"))


def run_daemon_start(dev, launcher, staged, build_time: int, plugin_dir,
                     *, timeout: float, perf_watch: bool = True) -> dict:
    env = dict(dev.os.environ)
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
        "WS_MCP_WORKER",
    ):
        env.pop(name, None)
    # A restart from inside a job can inherit that job's per-job GOTMPDIR,
    # which terminal cleanup deletes. A user-configured value is kept.
    if _is_job_gotmp(dev, env.get("GOTMPDIR", "")):
        env.pop("GOTMPDIR", None)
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
    if not env.get("WS_MCP_HOLDER_PYTHON") and dev.sys.executable:
        env["WS_MCP_HOLDER_PYTHON"] = dev.sys.executable
    argv = [str(staged), "daemon-start", "--replace", "--build-time", str(build_time)]
    print("running: " + " ".join(argv))
    if dev._needs_windows_out_of_job_launch():
        proc = dev._run_windows_out_of_job(argv, env, timeout)
    else:
        proc = dev.subprocess.run(
            argv,
            env=env,
            stdin=dev.subprocess.DEVNULL,
            capture_output=True,
            text=True,
            encoding="utf-8",
            errors="replace",
            timeout=timeout,
            check=False,
            **dev._daemon_start_process_kwargs(),
        )
    for line in proc.stderr.splitlines():
        print(f"daemon-start: {line}")
    diagnostic = f"daemon-start exited {proc.returncode}: {proc.stdout.strip()}"
    try:
        report = dev.json.loads(proc.stdout.strip().splitlines()[-1])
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


def seed_package(dev, launcher, plugin_dir, built) -> str:
    """Seed the built exe as plugin_dir's launcher runtime; return the report line."""
    os_name = launcher.host_os()
    if launcher.read_local_devenv_contract(plugin_dir, os_name) is None:
        return "not local-devenv"
    contract_path = plugin_dir / "runtime.json"
    contract = launcher.read_runtime_contract(contract_path)
    platform_name = f"{os_name}-{launcher.host_arch()}"
    runtime_dir = dev.Path(dev.os.environ.get("WS_MCP_RUNTIME_DIR", str(plugin_dir / ".runtime" / platform_name)))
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
            dev.shutil.copyfile(built, tmp)
            # A running launcher's exe is locked on Windows and the launcher has
            # no way around that either (it retries, then keeps the old one), so
            # a locked target is skipped rather than worked around.
            dev.os.replace(tmp, binary)
        except OSError as exc:
            tmp.unlink(missing_ok=True)
            return f"skipped ({binary.name} not replaceable, likely in use: {exc})"
    launcher.write_runtime_metadata(binary, identity)
    launcher.write_compatibility_stamp(binary, contract, contract_path, runtime_dir, fingerprint)
    if not launcher.compatibility_stamp_current(binary, contract, contract_path, runtime_dir, fingerprint):
        return "skipped (compatibility stamp not written)"
    return f"seeded {binary}"


def seed_packages(dev, launcher, built) -> None:
    for name in dev.SEED_PACKAGES:
        try:
            result = dev.seed_package(launcher, dev.REPO / name, built)
        except (OSError, RuntimeError, SystemExit) as exc:
            result = f"skipped ({exc})"
        print(f"seed {name}: {result}")
