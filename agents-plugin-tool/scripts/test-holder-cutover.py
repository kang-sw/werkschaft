#!/usr/bin/env python3
"""Frozen v0.55.11 T3 0.56 floor boundary proof.

Extracts the exact released v0.55.11 source and the current source into
disposable directories, overlays isolated Go fixtures, and exercises:

  * direct frozen v0.55.11 wsdashboard.StartDaemon refusal;
  * the real frozen v0.55.11 Python launcher absence/reconnect paths;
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


def go_summary(output):
    passed = sum(1 for line in output.splitlines() if line.strip().startswith("--- PASS:"))
    skipped = sum(1 for line in output.splitlines() if line.strip().startswith("--- SKIP:"))
    failed = sum(1 for line in output.splitlines() if line.strip().startswith("--- FAIL:"))
    warnings = sum(
        1 for line in output.splitlines()
        if "warning:" in line.lower() or line.strip().startswith("WARNING")
    )
    return passed, skipped, failed, warnings


def main():
    fixture_files = [
        "old_start_test.go.txt",
        "current_core_helper.go.txt",
        "launcher_probe.py",
        "electron_probe.cjs",
    ]
    provenance = {
        "python": platform.python_version(),
        "node": run_command(["node", "--version"]).stdout.strip(),
        "os": platform.platform(),
        "machine": platform.machine(),
        "frozen_source_commit": FROZEN_COMMIT,
        "current_source_commit": run_command(["git", "rev-parse", "HEAD"], cwd=ROOT).stdout.strip(),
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
            provenance["current_source_commit"], ["agents-plugin-tool"],
            current_dir, tmp / "current.tar")
        provenance["current_archive_sha256"] = current_archive_sha
        current_pkg = current_dir / "agents-plugin-tool"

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
            [str(helper_bin), "--root", str(dashboard_dir), "--neutral", str(neutral)],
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

            launcher = frozen_dir / "agents-plugin-wsflow" / "bin" / "ws-mcp-launcher.py"
            launcher_probe = FIXTURE_DIR / "launcher_probe.py"

            def run_launcher(scenario, cache, expect_unchanged=True):
                work = tmp / ("launcher-" + scenario)
                work.mkdir(parents=True, exist_ok=True)
                before = snapshot(Path(cache) / "dashboard") if expect_unchanged else None
                result, _ = probe_command(
                    [sys.executable, launcher_probe, launcher, cache, work, scenario],
                    env=isolated_probe_env(work / "home", cache),
                )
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
                work = tmp / ("electron-work-" + scenario)
                work.mkdir(parents=True, exist_ok=True)
                before = snapshot(dashboard) if expect_unchanged else None
                result, _ = probe_command(
                    ["node", electron_probe, electron_dir, dashboard, work, scenario],
                    env=isolated_probe_env(work / "home", dashboard.parent),
                )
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

    summary = {
        "status": "pass",
        "provenance": provenance,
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
