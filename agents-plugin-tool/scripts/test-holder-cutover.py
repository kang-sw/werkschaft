#!/usr/bin/env python3
"""Frozen v0.55.11 T3 0.56 floor boundary proof.

Extracts the exact released v0.55.11 source and the current source into
disposable directories, overlays isolated Go fixtures, and exercises:

  * direct frozen v0.55.11 wsdashboard.StartDaemon refusal;
  * the real frozen v0.55.11 Python launcher absence/reconnect paths;
  * the real frozen v0.55.11 launcher refusing a healthy 0.56.0 endpoint and
    the updated 0.56.0 launcher succeeding against that same endpoint;
  * the real frozen v0.55.11 Electron daemon-connect LKG fallback;
  * malformed/unreadable floor refusal, unchanged prior data, no old takeover,
    and positive controls.

Everything runs in temporary roots with offline Go settings. The live cache,
installed holders, and any live daemon are never touched.
"""
import hashlib
import json
import os
from pathlib import Path
import platform
import shutil
import socket
import sqlite3
import subprocess
import sys
import tarfile
import tempfile

FROZEN_COMMIT = "d5135abab00c747c5afaf47ad0e8e805f72bb402"
FROZEN_FLOOR = "0.56\n"
CURRENT_CLIENT_VERSION = "0.56.0"
ROOT = Path(__file__).resolve().parents[2]
FIXTURE_DIR = Path(__file__).resolve().parent / "testdata" / "holder-cutover"
GO_TEST_PATTERN = "^(TestFrozenHolderCutoverOldStartRefusal|TestFrozenHolderCutoverOldStartPositiveControl)$"
LOCK_FILES = {"dashboard.lock", "launcher-start.lock"}


def sha256_file(path):
    digest = hashlib.sha256()
    with Path(path).open("rb") as stream:
        for chunk in iter(lambda: stream.read(1 << 20), b""):
            digest.update(chunk)
    return digest.hexdigest()


def run_command(argv, cwd=None, env=None, check=True):
    completed = subprocess.run(
        [str(arg) for arg in argv], cwd=str(cwd) if cwd else None,
        env=env, capture_output=True, text=True,
    )
    if check and completed.returncode != 0:
        raise RuntimeError(
            "command failed (%d): %s\nstdout:\n%s\nstderr:\n%s"
            % (completed.returncode, " ".join(str(a) for a in argv), completed.stdout, completed.stderr)
        )
    return completed


def safe_extract(archive_path, destination):
    destination = Path(destination)
    destination.mkdir(parents=True, exist_ok=True)
    with tarfile.open(archive_path) as archive:
        for member in archive.getmembers():
            name = member.name
            parts = Path(name).parts
            if member.name.startswith("/") or ".." in parts:
                raise RuntimeError("unsafe archive member %r" % name)
            target = destination / name
            if member.isdir():
                target.mkdir(parents=True, exist_ok=True)
            elif member.isreg():
                target.parent.mkdir(parents=True, exist_ok=True)
                source = archive.extractfile(member)
                with target.open("wb") as stream:
                    shutil.copyfileobj(source, stream)
                try:
                    target.chmod(member.mode & 0o777)
                except OSError:
                    pass
            else:
                raise RuntimeError("unsupported archive member type for %r" % name)


def git_archive(commit, paths, destination, archive_path):
    with Path(archive_path).open("wb") as stream:
        subprocess.run(
            ["git", "archive", commit] + list(paths), cwd=str(ROOT),
            stdout=stream, check=True,
        )
    safe_extract(archive_path, destination)
    return sha256_file(archive_path)


def snapshot(root, skip_locks=True):
    root = Path(root)
    result = {}
    for base, dirs, files in os.walk(str(root)):
        dirs.sort()
        files.sort()
        for name in files:
            path = Path(base) / name
            rel = path.relative_to(root).as_posix()
            if skip_locks and rel in LOCK_FILES:
                continue
            result[rel] = sha256_file(path)
    return result


def copy_tree(source, destination):
    source = Path(source)
    destination = Path(destination)
    for base, dirs, files in os.walk(str(source)):
        dirs.sort()
        files.sort()
        rel = Path(base).relative_to(source)
        (destination / rel).mkdir(parents=True, exist_ok=True)
        for name in files:
            shutil.copyfile(Path(base) / name, destination / rel / name)
    return destination


def isolated_probe_env(home_dir, cache_root):
    env = {
        "PATH": os.environ.get("PATH", ""),
        "HOME": str(home_dir),
        "USERPROFILE": str(home_dir),
        "WS_CACHE_HOME": str(cache_root),
        "PYTHONIOENCODING": "utf-8",
    }
    for key in ("SystemRoot", "ComSpec", "PATHEXT", "TEMP", "TMP", "TMPDIR"):
        if key in os.environ:
            env[key] = os.environ[key]
    return env


def write_floor_fixture(dashboard_dir, floor_text):
    dashboard_dir = Path(dashboard_dir)
    dashboard_dir.mkdir(parents=True, exist_ok=True)
    (dashboard_dir / "daemon-minor-floor").write_text(floor_text, encoding="utf-8")
    (dashboard_dir / "sessions" / "oldreply0001").mkdir(parents=True, exist_ok=True)
    (dashboard_dir / "sessions" / "oldreply0001" / "transcript.jsonl").write_text(
        "retained transcript\n", encoding="utf-8")
    (dashboard_dir / "durable-exits").mkdir(parents=True, exist_ok=True)
    (dashboard_dir / "durable-exits" / "oldreply0001.json").write_text(
        json.dumps({"id": "oldreply0001", "code": 0, "reason": "completed"}) + "\n", encoding="utf-8")
    connection = sqlite3.connect(str(dashboard_dir / "metadata.sqlite"))
    try:
        connection.execute("create table if not exists sentinel (name text primary key, value text)")
        connection.execute("insert or replace into sentinel values ('frozen-history', 'keep-me')")
        connection.commit()
    finally:
        connection.close()
    for lock in LOCK_FILES:
        (dashboard_dir / lock).write_bytes(b"\0")


def unused_port():
    sock = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
    try:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]
    finally:
        sock.close()


def probe_command(argv, env, cwd=None):
    completed = run_command(argv, cwd=cwd, env=env)
    lines = [line for line in completed.stdout.splitlines() if line.strip()]
    if not lines:
        raise RuntimeError("probe produced no output: %s" % " ".join(str(a) for a in argv))
    try:
        return json.loads(lines[-1]), completed
    except ValueError:
        raise RuntimeError("probe output was not JSON: %r\nstderr:\n%s" % (lines[-1], completed.stderr))


def warning_count(output):
    return sum(
        1 for line in output.splitlines()
        if "warning:" in line.lower() or line.strip().startswith("WARNING")
    )


def go_summary(output):
    passed = sum(1 for line in output.splitlines() if line.strip().startswith("--- PASS:"))
    skipped = sum(1 for line in output.splitlines() if line.strip().startswith("--- SKIP:"))
    failed = sum(1 for line in output.splitlines() if line.strip().startswith("--- FAIL:"))
    warnings = warning_count(output)
    return passed, skipped, failed, warnings


def main():
    fixture_files = [
        "old_start_test.go.txt",
        "current_core_helper.go.txt",
        "launcher_probe.py",
        "client_probe.py",
        "electron_probe.cjs",
    ]
    provenance = {
        "python": platform.python_version(),
        "node": run_command(["node", "--version"]).stdout.strip(),
        "os": platform.platform(),
        "machine": platform.machine(),
        "frozen_source_commit": FROZEN_COMMIT,
        "current_source_commit": run_command(["git", "rev-parse", "HEAD"], cwd=ROOT).stdout.strip(),
        "current_client_version": CURRENT_CLIENT_VERSION,
        "fixture_hashes": {name: sha256_file(FIXTURE_DIR / name) for name in fixture_files},
    }
    go_env = dict(os.environ)
    go_env["GOPROXY"] = "off"
    go_env.setdefault("GOTOOLCHAIN", "go1.23.12")
    # GOSUMDB=off prevents Go from verifying a cached toolchain module; keep
    # the default sumdb setting while GOPROXY=off already forbids downloads.
    if go_env["GOTOOLCHAIN"] == "local":
        go_env["GOSUMDB"] = "off"
    go_version = run_command(["go", "version"], env=go_env).stdout.strip()
    provenance["go_version"] = go_version
    if "go1.23.12" not in go_version:
        raise RuntimeError("expected Go 1.23.12 toolchain, got %r" % go_version)

    checks = []
    go_passed = go_skipped = go_failed = 0
    warnings = 0

    with tempfile.TemporaryDirectory(prefix="ws-holder-cutover-") as directory:
        tmp = Path(directory)
        frozen_dir = tmp / "frozen"
        frozen_archive_sha = git_archive(
            FROZEN_COMMIT, ["agents-plugin-tool", "agents-plugin-wsflow/bin/ws-mcp-launcher.py"],
            frozen_dir, tmp / "frozen.tar")
        provenance["frozen_archive_sha256"] = frozen_archive_sha
        frozen_pkg = frozen_dir / "agents-plugin-tool"
        if not (frozen_pkg / "go.mod").is_file():
            raise RuntimeError("frozen archive did not contain agents-plugin-tool")

        current_dir = tmp / "current"
        current_archive_sha = git_archive(
            provenance["current_source_commit"],
            ["agents-plugin-tool", "agents-plugin-wsflow/bin/ws-mcp-launcher.py"],
            current_dir, tmp / "current.tar")
        provenance["current_archive_sha256"] = current_archive_sha
        current_pkg = current_dir / "agents-plugin-tool"
        launcher = frozen_dir / "agents-plugin-wsflow" / "bin" / "ws-mcp-launcher.py"
        current_launcher = current_dir / "agents-plugin-wsflow" / "bin" / "ws-mcp-launcher.py"
        if not launcher.is_file() or not current_launcher.is_file():
            raise RuntimeError("archive did not contain ws-mcp-launcher.py")
        provenance["frozen_launcher_sha256"] = sha256_file(launcher)
        provenance["current_launcher_sha256"] = sha256_file(current_launcher)

        shutil.copyfile(
            FIXTURE_DIR / "old_start_test.go.txt",
            frozen_pkg / "internal" / "wsdashboard" / "holder_cutover_frozen_test.go",
        )
        helper_main = current_pkg / "cmd" / "holder-cutover-core" / "main.go"
        helper_main.parent.mkdir(parents=True, exist_ok=True)
        shutil.copyfile(FIXTURE_DIR / "current_core_helper.go.txt", helper_main)
        helper_bin = tmp / "holder-cutover-core"
        run_command(
            ["go", "build", "-o", str(helper_bin), "./cmd/holder-cutover-core"],
            cwd=current_pkg, env=go_env,
        )

        # Protected state root: durable 0.56 floor, endpoint absence, retained
        # history, and a live current-0.56 Core tenant child.
        cache_root = tmp / "protected-cache"
        dashboard_dir = cache_root / "dashboard"
        write_floor_fixture(dashboard_dir, FROZEN_FLOOR)
        helper_home = tmp / "helper-home"
        helper_home.mkdir()
        neutral = tmp / "helper-neutral"
        helper = subprocess.Popen(
            [str(helper_bin), "--mode", "core", "--root", str(dashboard_dir), "--neutral", str(neutral)],
            stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
            text=True, bufsize=1, env=isolated_probe_env(helper_home, cache_root),
        )
        try:
            ready_line = helper.stdout.readline()
            if not ready_line:
                raise RuntimeError("Core helper failed to start: %s" % helper.stderr.read())
            ready = json.loads(ready_line)
            if not ready.get("ready"):
                raise RuntimeError("Core helper not ready: %r" % ready)
            record_path = Path(ready["record"])
            if not record_path.is_file() or dashboard_dir not in record_path.parents:
                raise RuntimeError("Core helper record missing or outside root: %s" % record_path)
            checks.append("current-0.56 Core service + tenant child live")

            protected_before = snapshot(dashboard_dir)
            protected_meta_before = sha256_file(dashboard_dir / "metadata.sqlite")
            protected_transcript_before = sha256_file(
                dashboard_dir / "sessions" / "oldreply0001" / "transcript.jsonl")

            # 1. Direct frozen v0.55.11 Go StartDaemon.
            old_env = dict(go_env)
            old_env["HOLDER_CUTOVER_ROOT"] = str(dashboard_dir)
            old_test = run_command(
                ["go", "test", "./internal/wsdashboard", "-run", GO_TEST_PATTERN,
                 "-count=1", "-timeout=5m", "-v"],
                cwd=frozen_pkg, env=old_env,
            )
            print(old_test.stdout.rstrip())
            if old_test.stderr.strip():
                print(old_test.stderr.rstrip(), file=sys.stderr)
            go_passed, go_skipped, go_failed, old_warnings = go_summary(old_test.stdout + old_test.stderr)
            warnings += old_warnings
            if go_failed or go_passed < 2:
                raise RuntimeError("frozen old StartDaemon Go fixture did not pass")
            checks.append("frozen v0.55.11 direct StartDaemon refusal/malformed/unreadable/positive-control")

            launcher_probe = FIXTURE_DIR / "launcher_probe.py"

            def run_launcher(scenario, cache, expect_unchanged=True):
                nonlocal warnings
                work = tmp / ("launcher-" + scenario)
                work.mkdir(parents=True, exist_ok=True)
                before = snapshot(Path(cache) / "dashboard") if expect_unchanged else None
                result, completed = probe_command(
                    [sys.executable, launcher_probe, launcher, cache, work, scenario],
                    env=isolated_probe_env(work / "home", cache),
                )
                warnings += warning_count(completed.stderr)
                if expect_unchanged:
                    after = snapshot(Path(cache) / "dashboard")
                    if before != after:
                        raise RuntimeError("launcher %s changed protected data:\nbefore %r\nafter %r"
                                           % (scenario, before, after))
                checks.append("frozen launcher " + scenario)
                return result

            # 2. Frozen launcher absence and reconnect paths.
            run_launcher("absence", cache_root)
            stale_cache = tmp / "stale-cache"
            stale_dashboard = copy_tree(dashboard_dir, stale_cache / "dashboard")
            (stale_dashboard / "endpoint.json").write_text(
                json.dumps({"port": unused_port(), "token": "dead", "pid": 999999}) + "\n",
                encoding="utf-8")
            run_launcher("stale-endpoint", stale_cache)
            run_launcher("reconnect", cache_root)

            malformed_cache = tmp / "malformed-cache"
            malformed_dashboard = copy_tree(dashboard_dir, malformed_cache / "dashboard")
            (malformed_dashboard / "daemon-minor-floor").write_text("0.56.0\n", encoding="utf-8")
            run_launcher("malformed", malformed_cache)

            unreadable_cache = tmp / "unreadable-cache"
            unreadable_dashboard = copy_tree(dashboard_dir, unreadable_cache / "dashboard")
            (unreadable_dashboard / "daemon-minor-floor").unlink()
            (unreadable_dashboard / "daemon-minor-floor").mkdir()
            run_launcher("unreadable", unreadable_cache)

            positive_cache = tmp / "launcher-positive-cache"
            write_floor_fixture(positive_cache / "dashboard", "0.55\n")
            positive_launcher = run_launcher("positive-control", positive_cache, expect_unchanged=False)
            if not positive_launcher.get("attempted"):
                raise RuntimeError("launcher positive control did not attempt old start")

            # 3. Frozen Electron daemon-connect LKG fallback.
            electron_dir = frozen_pkg / "desktop" / "electron"
            electron_probe = FIXTURE_DIR / "electron_probe.cjs"

            def run_electron(scenario, dashboard, expect_unchanged=True):
                nonlocal warnings
                work = tmp / ("electron-work-" + scenario)
                work.mkdir(parents=True, exist_ok=True)
                before = snapshot(dashboard) if expect_unchanged else None
                result, completed = probe_command(
                    ["node", electron_probe, electron_dir, dashboard, work, scenario],
                    env=isolated_probe_env(work / "home", dashboard.parent),
                )
                warnings += warning_count(completed.stderr)
                if expect_unchanged:
                    after = snapshot(dashboard)
                    if before != after:
                        raise RuntimeError("electron %s changed protected data:\nbefore %r\nafter %r"
                                           % (scenario, before, after))
                checks.append("frozen Electron " + scenario)
                return result

            run_electron("floor-0.56", dashboard_dir)
            electron_malformed = tmp / "electron-malformed"
            copy_tree(dashboard_dir, electron_malformed)
            (electron_malformed / "daemon-minor-floor").write_text("0.56.0\n", encoding="utf-8")
            run_electron("malformed", electron_malformed)
            electron_unreadable = tmp / "electron-unreadable"
            copy_tree(dashboard_dir, electron_unreadable)
            (electron_unreadable / "daemon-minor-floor").unlink()
            (electron_unreadable / "daemon-minor-floor").mkdir()
            run_electron("unreadable", electron_unreadable)
            electron_positive = tmp / "electron-positive"
            write_floor_fixture(electron_positive, "0.55\n")
            electron_positive_result = run_electron("positive-control", electron_positive, expect_unchanged=False)
            if not electron_positive_result.get("attempted"):
                raise RuntimeError("Electron positive control did not launch old LKG stage")

            # 4. Surviving new Core work and prior data remain untouched.
            if snapshot(dashboard_dir) != protected_before:
                raise RuntimeError("protected state changed during frozen boundary probes")
            if sha256_file(dashboard_dir / "metadata.sqlite") != protected_meta_before:
                raise RuntimeError("prior metadata changed")
            if sha256_file(dashboard_dir / "sessions" / "oldreply0001" / "transcript.jsonl") != protected_transcript_before:
                raise RuntimeError("retained transcript changed")
            if (dashboard_dir / "daemon-minor-floor").read_text(encoding="utf-8") != FROZEN_FLOOR:
                raise RuntimeError("durable 0.56 floor changed")
            if (dashboard_dir / "endpoint.json").exists():
                raise RuntimeError("old candidate published an endpoint")
            helper.stdin.write("check\n")
            helper.stdin.flush()
            check_line = helper.stdout.readline()
            check = json.loads(check_line) if check_line else {}
            if not check.get("ok") or helper.poll() is not None:
                raise RuntimeError("surviving new Core work failed after probes: %r" % check)
            checks.append("surviving new Core tenant child and prior data unchanged")
            helper.stdin.write("stop\n")
            helper.stdin.flush()
            try:
                helper.wait(timeout=30)
            except subprocess.TimeoutExpired:
                helper.kill()
                helper.wait()
        finally:
            if helper.poll() is None:
                helper.kill()
                helper.wait()

        # 5. Frozen 0.55.11 launcher refusal on a healthy 0.56.0 endpoint, then
        # the updated 0.56.0 launcher succeeds against that same endpoint. The
        # endpoint is a real current wsdashboard.StartDaemon process in an
        # isolated disposable root with an in-memory echo ProxyHandler.
        echo_cache = tmp / "echo-endpoint-cache"
        echo_dashboard = echo_cache / "dashboard"
        echo_home = tmp / "echo-endpoint-home"
        echo_home.mkdir()
        echo_helper = subprocess.Popen(
            [str(helper_bin), "--mode", "echo", "--root", str(echo_dashboard), "--home", str(echo_home)],
            stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
            text=True, bufsize=1, env=isolated_probe_env(echo_home, echo_cache),
        )
        try:
            ready_line = echo_helper.stdout.readline()
            if not ready_line:
                raise RuntimeError("echo daemon failed to start: %s" % echo_helper.stderr.read())
            ready = json.loads(ready_line)
            if (not ready.get("ready") or ready.get("version") != CURRENT_CLIENT_VERSION or
                    ready.get("endpoint") != str(echo_dashboard / "endpoint.json")):
                raise RuntimeError("echo daemon ready payload invalid: %r" % ready)
            echo_endpoint = Path(ready["endpoint"])
            if echo_dashboard not in echo_endpoint.parents or not echo_endpoint.is_file():
                raise RuntimeError("echo endpoint missing or outside root: %s" % echo_endpoint)
            endpoint_record = json.loads(echo_endpoint.read_text(encoding="utf-8"))
            if (endpoint_record.get("pid") != ready.get("pid") or
                    endpoint_record.get("port") != ready.get("port") or
                    endpoint_record.get("version") != CURRENT_CLIENT_VERSION):
                raise RuntimeError("echo endpoint record mismatch: %r vs %r" % (endpoint_record, ready))
            checks.append("current-0.56.0 wsdashboard.StartDaemon echo endpoint live")

            echo_endpoint_before = sha256_file(echo_endpoint)
            echo_metadata_path = echo_dashboard / "metadata.sqlite"
            echo_metadata_before = sha256_file(echo_metadata_path) if echo_metadata_path.exists() else None
            echo_pid = ready.get("pid")

            def check_echo():
                echo_helper.stdin.write("check\n")
                echo_helper.stdin.flush()
                line = echo_helper.stdout.readline()
                check = json.loads(line) if line else {}
                if not check.get("ok") or echo_helper.poll() is not None:
                    raise RuntimeError("echo endpoint check failed: %r" % check)
                if check.get("pid") != echo_pid or check.get("version") != CURRENT_CLIENT_VERSION:
                    raise RuntimeError("echo endpoint identity changed: %r" % check)
                return check

            # Frozen v0.55.11 launcher against a healthy 0.56 daemon endpoint.
            old_healthy = run_launcher("healthy-endpoint", echo_cache, expect_unchanged=False)
            refusal = old_healthy.get("refusal", "")
            if ("the shared daemon is version 0.56.0" not in refusal or
                    "newer minor than this plugin (0.55.11)" not in refusal or
                    "update this plugin and restart this session" not in refusal):
                raise RuntimeError("frozen launcher healthy refusal lost guidance: %r" % refusal)
            if (echo_dashboard / "bin").exists():
                raise RuntimeError("frozen launcher staged an old runtime against the healthy endpoint")
            if sha256_file(echo_endpoint) != echo_endpoint_before:
                raise RuntimeError("frozen launcher rewrote the healthy endpoint")
            if echo_metadata_before is not None and sha256_file(echo_metadata_path) != echo_metadata_before:
                raise RuntimeError("frozen launcher changed healthy endpoint metadata")
            check = check_echo()
            if check.get("accepted") != 0:
                raise RuntimeError("frozen launcher opened a session against the newer-minor endpoint: %r" % check)
            checks.append("frozen launcher healthy-endpoint refusal kept endpoint and opened no session")

            # Updated 0.56.0 caller against the same isolated endpoint.
            client_probe = FIXTURE_DIR / "client_probe.py"
            client_work = tmp / "client-current"
            client_work.mkdir(parents=True, exist_ok=True)
            current_result, completed = probe_command(
                [sys.executable, client_probe, current_launcher, echo_cache, client_work,
                 provenance["current_source_commit"]],
                env=isolated_probe_env(client_work / "home", echo_cache),
            )
            warnings += warning_count(completed.stderr)
            if (not current_result.get("connected") or
                    current_result.get("daemon_version") != CURRENT_CLIENT_VERSION or
                    len(current_result.get("echoed") or []) != 2 or
                    current_result.get("started") is not False):
                raise RuntimeError("current launcher result invalid: %r" % current_result)
            if (echo_dashboard / "bin").exists():
                raise RuntimeError("current launcher staged its runtime against the healthy endpoint")
            if sha256_file(echo_endpoint) != echo_endpoint_before:
                raise RuntimeError("current launcher rewrote the healthy endpoint")
            if echo_metadata_before is not None and sha256_file(echo_metadata_path) != echo_metadata_before:
                raise RuntimeError("current launcher changed healthy endpoint metadata")
            check = check_echo()
            if check.get("accepted") != 1 or check.get("hello_versions") != [CURRENT_CLIENT_VERSION]:
                raise RuntimeError("current launcher session not admitted once by 0.56 endpoint: %r" % check)
            checks.append("current 0.56.0 launcher connected and echoed MCP traffic on same endpoint")
            check_echo()
            checks.append("same current-0.56.0 echo endpoint healthy after old refusal and current success")

            echo_helper.stdin.write("stop\n")
            echo_helper.stdin.flush()
            try:
                code = echo_helper.wait(timeout=30)
            except subprocess.TimeoutExpired:
                echo_helper.kill()
                echo_helper.wait()
                raise RuntimeError("echo daemon did not stop cleanly")
            if code != 0:
                raise RuntimeError("echo daemon exited %d: %s" % (code, echo_helper.stderr.read()))
        finally:
            if echo_helper.poll() is None:
                echo_helper.kill()
                echo_helper.wait()

    summary = {
        "status": "pass",
        "provenance": provenance,
        "fixture_assumptions": {
            "echo_endpoint": "current wsdashboard.StartDaemon Version 0.56.0 with an in-memory echo ProxyHandler, ScratchCapture=true, isolated HOME and WS_CACHE_HOME",
            "frozen_client_version": "0.55.11",
            "current_client_version": CURRENT_CLIENT_VERSION,
            "runtime_stub": "shell marker stub with version metadata; refusal and current success probes must not execute or stage it",
        },
        "go_tests": {"passed": go_passed, "skipped": go_skipped, "failed": go_failed},
        "checks": checks,
        "skip_count": go_skipped,
        "warning_count": warnings,
    }
    print(json.dumps(summary, indent=2, sort_keys=True))
    return 0


if __name__ == "__main__":
    try:
        raise SystemExit(main())
    except Exception as exc:
        print("test-holder-cutover: FAIL: %s" % exc, file=sys.stderr)
        raise SystemExit(1)
