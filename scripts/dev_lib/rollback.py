from __future__ import annotations


def check_replacement_version(dev, launcher, staged, report: dict) -> None:
    if report.get("outcome") != "running" or not report.get("version"):
        return
    identity = launcher.read_runtime_metadata(staged)
    target = (identity or {}).get("version")
    running = report["version"]
    if target and running != target:
        raise dev.ReplacementRefusedError(
            f"running daemon version {running} refused replacement by target version {target} "
            f"(PID {report.get('pid')}); check the staged build version and select the intended build. "
            "The daemon downgrade guard remains enforced."
        )


def matches_expected_daemon(health: dict | None, digest: str, build_time: int | None = None) -> bool:
    return (health is not None and health.get("content_hash") == digest
            and (build_time is None or health.get("build_time") == build_time))


def recheck_live_replacement(dev, launcher, daemon_dir, digest: str,
                             *, build_time: int | None = None,
                             settle_seconds: float | None = None) -> tuple[dict | None, dict | None]:
    """Poll /health briefly after a daemon-start failure/timeout to detect a live replacement."""
    if settle_seconds is None:
        settle_seconds = dev.RECOVERY_SETTLE_SECONDS
    deadline = dev.time.monotonic() + settle_seconds
    while True:
        remaining = deadline - dev.time.monotonic()
        probe_timeout = max(0.1, min(3.0, remaining)) if remaining > 0 else 0.5
        try:
            endpoint, health = dev.current_health(launcher, daemon_dir, timeout=probe_timeout)
        except RuntimeError:
            return None, None
        if endpoint is not None and dev.matches_expected_daemon(health, digest, build_time):
            return endpoint, health
        remaining = deadline - dev.time.monotonic()
        if remaining <= 0:
            return None, None
        dev.time.sleep(min(0.2, remaining))


def confirm_daemon(dev, launcher, daemon_dir, digest: str, deadline: float, report: dict,
                   *, build_time: int | None = None, predecessor_pid: int | None = None) -> tuple[dict, dict]:
    # daemon-start already finished: reconcile a late endpoint briefly, rather
    # than spending the remaining full lifecycle budget on a failed starter.
    unavailable = report["outcome"] == "unavailable"
    if unavailable:
        deadline = min(deadline, dev.time.monotonic() + dev.RECOVERY_SETTLE_SECONDS)
    after = None
    while (remaining := deadline - dev.time.monotonic()) > 0:
        endpoint, after = dev.current_health(launcher, daemon_dir, timeout=min(3.0, remaining))
        if dev.time.monotonic() >= deadline:
            break
        if dev.matches_expected_daemon(after, digest, build_time):
            if report["outcome"] == "unavailable":
                print("daemon-start recovered: expected build confirmed over REST")
            return endpoint, after
        dev.time.sleep(min(0.2, max(0, deadline - dev.time.monotonic())))
    diagnostic = ""
    if unavailable:
        # These probes are diagnostic only. A PID (possibly recycled) never
        # authorizes signalling or proves singleton absence.
        alive = launcher.endpoint_process_alive({"pid": predecessor_pid})
        state = "still alive" if alive is True else "exited" if alive is False else "unknown"
        absent = launcher.daemon_absence_proven(daemon_dir)
        lock = "free" if absent else "held or unqueryable"
        diagnostic = f"; predecessor PID {predecessor_pid}: {state}; dashboard lock: {lock}"
    raise dev.HealthConfirmationError(
        f"expected build was not confirmed over /health within the lifecycle deadline "
        f"(outcome {report['outcome']}; observed {dev.describe(after)}){diagnostic}"
    )


def rollback_target(launcher, daemon_dir, before: dict | None) -> dict:
    try:
        record = launcher.read_running_executable(daemon_dir)
    except (OSError, ValueError) as exc:
        raise RuntimeError(f"rollback target missing or invalid: {exc}") from exc
    if before is not None and record["binary_sha256"] != before.get("content_hash"):
        raise RuntimeError("rollback target does not match the running daemon")
    return record


def capture_daemon_process(dev, resources, pid: int):
    """Keep an OS reference so rollback cannot signal a recycled PID."""
    if dev.os.name == "nt":
        import _winapi

        handle = _winapi.OpenProcess(0x00100001, False, pid)  # SYNCHRONIZE | PROCESS_TERMINATE
        resources.callback(_winapi.CloseHandle, handle)

        def stop(timeout):
            if _winapi.WaitForSingleObject(handle, 0) == _winapi.WAIT_OBJECT_0:
                return True
            _winapi.TerminateProcess(handle, 1)
            return _winapi.WaitForSingleObject(handle, int(timeout * 1000)) == _winapi.WAIT_OBJECT_0

        return stop
    if hasattr(dev.os, "pidfd_open") and hasattr(dev.signal, "pidfd_send_signal"):
        fd = dev.os.pidfd_open(pid)
        resources.callback(dev.os.close, fd)

        def stop(timeout):
            try:
                dev.signal.pidfd_send_signal(fd, dev.signal.SIGKILL)
            except ProcessLookupError:
                return True
            return bool(dev.select.select([fd], [], [], timeout)[0])

        return stop
    return None


def capture_reported_process(dev, launcher, daemon_dir, resources, report: dict,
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
            return dev.capture_daemon_process(resources, pid)
    except (OSError, ValueError):
        pass  # A dead process may already have released the lock.
    return None


def watch_daemon(dev, launcher, port: int, expected: dict, seconds: float, perf=None) -> dict:
    if seconds > 0:
        print(f"watching daemon health for {seconds:g}s (pass --health-window 0 to skip)...", flush=True)
    deadline = dev.time.monotonic() + seconds
    while True:
        if perf:
            perf.tick()
        wake = min(deadline, perf.ready) if perf and perf.start is None and not perf.failed else deadline
        dev.time.sleep(min(dev.HEALTH_INTERVAL_SECONDS, max(0, wake - dev.time.monotonic())))
        try:
            health = launcher.daemon_health(port, 3.0)
        except launcher.DaemonHung as exc:
            if perf:
                perf.tick(end=True, early=True)
            raise RuntimeError("replacement stopped answering /health") from exc
        if health is None or any(health.get(key) != expected.get(key) for key in ("pid", "content_hash", "build_time")):
            if perf:
                perf.tick(end=True, early=True)
            raise RuntimeError(f"replacement failed its /health check (observed {dev.describe(health)})")
        if dev.time.monotonic() >= deadline:
            if perf:
                perf.tick(end=True)
            return health


def restore_daemon(dev, launcher, daemon_dir, previous: dict, stop,
                   *, replacement_digest: str | None = None,
                   replacement_build_time: int | None = None) -> dict:
    if replacement_digest is not None:
        try:
            _, live = dev.current_health(launcher, daemon_dir, timeout=1.0)
        except RuntimeError:
            live = None
        if dev.matches_expected_daemon(live, replacement_digest, replacement_build_time):
            raise RuntimeError("refusing rollback: replacement build is already live and healthy on /health")
    deadline = dev.time.monotonic() + dev.ROLLBACK_STOP_SECONDS
    if stop is not None and not stop(dev.ROLLBACK_STOP_SECONDS):
        raise RuntimeError("replacement process did not exit")
    while not launcher.daemon_absence_proven(daemon_dir):
        if stop is None:
            raise RuntimeError("dashboard lock is held and the replacement process could not be identified safely")
        remaining = deadline - dev.time.monotonic()
        if remaining <= 0:
            raise RuntimeError("dashboard lock did not release after terminating the replacement")
        dev.time.sleep(min(0.2, remaining))
    deadline = dev.time.monotonic() + dev.START_TIMEOUT_SECONDS
    report = dev.run_daemon_start(launcher, dev.Path(previous["executable"]), previous["build_time"])
    _, health = dev.confirm_daemon(launcher, daemon_dir, previous["binary_sha256"],
                                   deadline, report)
    return health


def fast_kill_predecessor(dev, launcher, daemon_dir, before: dict | None,
                          timeout: float = 5.0) -> None:
    pid = (before or {}).get("pid")
    if (type(pid) is not int or pid <= 0 or not before.get("content_hash")
            or type(before.get("build_time")) is not int):
        raise RuntimeError("refusing fast-kill: predecessor identity is not confirmed by /health")
    with dev.ExitStack() as resources:
        stop = dev.capture_daemon_process(resources, pid)
        if stop is None:
            raise RuntimeError("refusing fast-kill: no safe OS process reference is available")
        # Capture first, then recheck the live daemon. A recycled PID cannot
        # confirm the original identity; later exits leave stop bound to the
        # retained OS object, never a replacement process using the same PID.
        endpoint, health = dev.current_health(launcher, daemon_dir)
        if (endpoint is None or endpoint.get("pid") != pid or health is None
                or any(health.get(key) != before.get(key)
                       for key in ("pid", "content_hash", "build_time"))):
            raise RuntimeError("refusing fast-kill: predecessor identity changed after process capture")
        print(f"fast-kill: terminating verified predecessor PID {pid}")
        if not stop(timeout):
            raise RuntimeError("fast-kill: predecessor process did not exit")
    deadline = dev.time.monotonic() + timeout
    while not launcher.daemon_absence_proven(daemon_dir):
        remaining = deadline - dev.time.monotonic()
        if remaining <= 0:
            raise RuntimeError("fast-kill: dashboard lock did not release")
        dev.time.sleep(min(0.1, remaining))


def restart_daemon(dev, launcher, daemon_dir, bin_dir, built, digest: str, health_window: float,
                   *, stage: bool = True, embedded: bool = False, perf_warmup: float = 30, no_perf_watch: bool = False,
                   fast_kill: bool = False) -> int:
    deadline = dev.time.monotonic() + dev.START_TIMEOUT_SECONDS
    starter = launcher.LauncherStartLock(daemon_dir)
    try:
        while True:
            remaining = deadline - dev.time.monotonic()
            if remaining <= 0:
                raise RuntimeError("lifecycle deadline expired waiting for the launcher starter lock")
            if starter.acquire():
                break
            dev.time.sleep(min(0.2, remaining))

        remaining = deadline - dev.time.monotonic()
        if remaining <= 0:
            raise RuntimeError("lifecycle deadline expired before daemon-start")
        predecessor = launcher.read_daemon_endpoint(daemon_dir)
        _, before = dev.current_health(launcher, daemon_dir, timeout=min(3.0, remaining))
        predecessor_pid = (before or predecessor or {}).get("pid")
        print(f"daemon before: {dev.describe(before)}")
        if dev.time.monotonic() >= deadline:
            raise RuntimeError("lifecycle deadline expired before daemon-start")
        prior_path = None
        if not embedded:
            probe_started = dev.time.monotonic()
            try:
                status = dev.live_source_request("status")
                if isinstance(status, dict) and status.get("active") and isinstance(status.get("path"), str) and status["path"]:
                    prior_path = status["path"]
            except (RuntimeError, OSError, ValueError, KeyError, TypeError, dev.http.client.HTTPException):
                pass  # An unavailable status endpoint must never prevent reload.
            finally:
                deadline += dev.time.monotonic() - probe_started
        previous = None
        if health_window:
            previous = dev.rollback_target(launcher, daemon_dir, before)
            if stage:
                target = bin_dir / launcher.staged_daemon_name(built, digest)
                if target.resolve() == dev.Path(previous["executable"]).resolve() and digest != previous["binary_sha256"]:
                    raise RuntimeError("staging would overwrite the rollback target")
        if stage:
            # Staging leaves other content-addressed entries alone. The daemon
            # replaces the last-running record, so retain the old value in memory.
            staged = launcher.stage_daemon_binary(built, bin_dir)
            print(f"staged: {staged}")
        else:
            staged = built
            print(f"staged (reused): {staged}")
        remaining = deadline - dev.time.monotonic()
        if remaining <= 0:
            raise RuntimeError("lifecycle deadline expired before daemon-start")
        start_timeout = max(remaining, dev.MIN_DAEMON_START_TIMEOUT_SECONDS)
        confirm_deadline = max(deadline, dev.time.monotonic() + start_timeout)
        build_time = int(dev.time.time() * 1000)
        with dev.ExitStack() as process:
            stop = None
            report = None
            endpoint = None
            after = None
            target_build_time = build_time if health_window else None

            def rollback_and_report(exc: Exception) -> int:
                failed = f"{staged.name} ({digest[:12]})"
                wedged = isinstance(getattr(exc, "__cause__", None), launcher.DaemonHung)
                try:
                    restored = dev.restore_daemon(
                        launcher, daemon_dir, previous, stop,
                        replacement_digest=None if wedged else digest,
                        replacement_build_time=None if wedged else target_build_time,
                    )
                except (OSError, RuntimeError, dev.subprocess.SubprocessError) as rollback_error:
                    print(f"error: build {failed} failed ({exc}); rollback to {previous['version']} "
                          f"failed ({rollback_error}); manual action is needed", file=dev.sys.stderr)
                else:
                    print(f"error: build {failed} failed ({exc}); restored {dev.describe(restored)}", file=dev.sys.stderr)
                return 1

            if fast_kill:
                dev.fast_kill_predecessor(launcher, daemon_dir, before, timeout=5.0)
            try:
                report = dev.run_daemon_start(launcher, staged, build_time, timeout=start_timeout, perf_watch=not no_perf_watch)
                dev.check_replacement_version(launcher, staged, report)
                endpoint, after = dev.confirm_daemon(launcher, daemon_dir, digest, confirm_deadline, report,
                                                     build_time=target_build_time, predecessor_pid=predecessor_pid)
            except (OSError, RuntimeError, dev.subprocess.SubprocessError) as exc:
                if isinstance(exc, dev.ReplacementRefusedError):
                    print(f"error: {exc}", file=dev.sys.stderr)
                    return 1
                if report is None and (previous is not None or isinstance(exc, dev.subprocess.TimeoutExpired)):
                    endpoint, after = dev.recheck_live_replacement(
                        launcher, daemon_dir, digest, build_time=target_build_time,
                    )
                if after is not None:
                    print(f"daemon-start recovered ({exc}): expected build confirmed over /health")
                else:
                    if previous is None:
                        if isinstance(exc, dev.HealthConfirmationError):
                            print(f"error: {exc}", file=dev.sys.stderr)
                            return 1
                        raise
                    if report is not None:
                        stop = dev.capture_reported_process(launcher, daemon_dir, process, report, before, digest, build_time)
                    return rollback_and_report(exc)

            if health_window:
                try:
                    pid = after.get("pid")
                    if (type(pid) is int and pid > 0 and pid == endpoint.get("pid")
                            and pid != (before or {}).get("pid") and after.get("build_time") == build_time):
                        try:
                            stop = dev.capture_daemon_process(process, pid)
                        except OSError:
                            pass  # A dead process may already have released the lock.
                    perf = None
                    if not no_perf_watch:
                        try:
                            perf = dev.PerfWatch(launcher, after, health_window, perf_warmup)
                        except Exception as exc:
                            print(f"warning: perf watch unavailable ({exc})", file=dev.sys.stderr)
                    after = dev.watch_daemon(launcher, int(endpoint["port"]), after, health_window, perf=perf)
                except (OSError, RuntimeError, dev.subprocess.SubprocessError) as exc:
                    return rollback_and_report(exc)
            print(f"daemon after:  {dev.describe(after)}")
            if prior_path:
                try:
                    if not dev.Path(prior_path).is_dir():
                        print(f"warning: live-source restore skipped (path missing): {prior_path}; running on embedded assets", file=dev.sys.stderr)
                    else:
                        restored = dev.live_source_request("swap", dev.Path(prior_path))
                        print(f"live-source restored: {prior_path} (generation={restored.get('generation')})")
                except (RuntimeError, OSError, ValueError, KeyError, TypeError, dev.http.client.HTTPException) as exc:
                    print(f"warning: live-source restore failed ({exc}); running on embedded assets", file=dev.sys.stderr)
            return 0
    finally:
        starter.close()
