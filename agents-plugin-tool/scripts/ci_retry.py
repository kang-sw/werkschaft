#!/usr/bin/env python3
"""Deadline-aware CI command retries. Logs are opaque CI artifacts, one per attempt."""
import argparse
import codecs
import datetime
import json
import math
import os
from pathlib import Path
import re
import shutil
import signal
import subprocess
import sys
import tempfile
import time


def epoch(value, name):
    number = float(value)
    if not math.isfinite(number) or number <= 0:
        raise ValueError(name + " must be a positive finite Unix timestamp")
    return number


def deadline(job_minutes):
    started = datetime.datetime.fromisoformat(os.environ["WS_RUN_STARTED_AT"].replace("Z", "+00:00"))
    if started.tzinfo is None:
        raise ValueError("WS_RUN_STARTED_AT must include a timezone")
    cutoff = started.timestamp() + 1800
    supplied = os.environ.get("WS_RETRY_INPUT", "")
    if supplied:
        cutoff = min(cutoff, epoch(supplied, "WS_RETRY_INPUT"))
    effective = min(cutoff, epoch(os.environ["WS_JOB_STARTED_AT"], "WS_JOB_STARTED_AT") + job_minutes * 60)
    for key, line in (("GITHUB_ENV", f"WS_TEST_RETRY_DEADLINE={int(effective)}"),
                      ("GITHUB_OUTPUT", f"retry_deadline={int(cutoff)}")):
        if os.environ.get(key):
            with open(os.environ[key], "a", encoding="utf-8") as target:
                target.write(line + "\n")
        print(line)
    return 0


class GoEvidence:
    def __init__(self):
        self.started = set()
        self.passed = set()
        self.failed = set()
        self.skipped = set()
        self.packages_failed = set()
        self.fatal = False

    def line(self, line):
        if "DATA RACE" in line or "[build failed]" in line or '"Action":"build-fail"' in line:
            self.fatal = True
        try:
            event = json.loads(line)
        except (ValueError, TypeError):
            return
        if not isinstance(event, dict):
            return
        action, package, test = event.get("Action"), event.get("Package"), event.get("Test")
        if action == "build-fail" or event.get("FailedBuild"):
            self.fatal = True
        if not test:
            if action == "fail":
                self.packages_failed.add(package)
            return
        key = (package, test.split("/")[0])
        # Only top-level completions attest recovery of a whole test.
        if action == "run":
            self.started.add(key)
        if "/" not in test:
            if action == "pass":
                self.passed.add(key)
            elif action == "fail":
                self.failed.add(key)
            elif action == "skip":
                self.skipped.add(key)

    def failures(self):
        return self.failed | (self.started - self.passed - self.skipped)

    def retryable(self):
        attributed = {package for package, _ in self.failures()}
        return bool(attributed) and not self.fatal and self.packages_failed <= attributed


def emit(stream, text):
    try:
        stream.write(text)
    except UnicodeEncodeError:
        # Windows consoles may be cp1252/ascii; replay UTF-8 bytes intact.
        buffer = getattr(stream, "buffer", None)
        if buffer is not None:
            buffer.write(text.encode("utf-8"))
        else:
            encoding = getattr(stream, "encoding", None) or "ascii"
            stream.write(text.encode(encoding, "replace").decode(encoding))
    stream.flush()


def stop_tree(process):
    if os.name == "nt":
        subprocess.run(["taskkill", "/PID", str(process.pid), "/T", "/F"],
                       stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=False)
    else:
        try:
            os.killpg(process.pid, signal.SIGKILL)
        except ProcessLookupError:
            pass
    process.wait()


def attempt(argv, path, until, go):
    evidence = GoEvidence()
    env = dict(os.environ, WS_TEST_RETRY_ACTIVE="1")
    command = list(argv)
    if os.name == "nt":
        command[0] = shutil.which(command[0]) or command[0]
        if command[0].lower().endswith((".cmd", ".bat")):
            # /s strips the outer quotes; preserve the inner executable quotes.
            prefix = subprocess.list2cmdline([os.environ.get("COMSPEC", "cmd.exe"), "/d", "/s", "/c"])
            command = prefix + ' "' + subprocess.list2cmdline(command) + '"'
    # A file rather than a pipe prevents orphaned descendants from blocking EOF.
    with path.open("wb") as log, path.open("rb") as output:
        process = subprocess.Popen(command, stdout=log, stderr=subprocess.STDOUT,
                                   env=env, start_new_session=os.name != "nt")
        pending = ""
        def drain():
            nonlocal pending
            # Replay only after reaping the child: a blocked CI console must
            # never prevent supervision from enforcing a retry's cutoff.
            # Logs are opaque file artifacts (storage type 5). Snapshot bytes,
            # not EOF, since an escaped descendant may still be appending.
            remaining = os.fstat(output.fileno()).st_size
            decoder = codecs.getincrementaldecoder("utf-8")(errors="replace")
            while remaining:
                raw = output.read(min(65536, remaining))
                if not raw:
                    break
                remaining -= len(raw)
                chunk = decoder.decode(raw, final=remaining == 0)
                if go:
                    pending += chunk
                    lines = pending.split("\n")
                    pending = lines.pop()
                    for line in lines:
                        evidence.line(line)
                emit(sys.stdout, chunk)
            if go and pending:
                evidence.line(pending)
                pending = ""
            # Growth during replay means the snapshot cannot attest all Go
            # diagnostics. Keep the log intact and refuse a green verdict.
            if go and (remaining or os.fstat(output.fileno()).st_size > output.tell()):
                evidence.fatal = True
        previous = {}
        def interrupted(signum, _frame):
            stop_tree(process)
            raise KeyboardInterrupt
        for sig in (signal.SIGINT, signal.SIGTERM):
            previous[sig] = signal.signal(sig, interrupted)
        timed_out = False
        try:
            while True:
                remaining = None if until is None else until - time.time()
                if remaining is not None and remaining <= 0:
                    timed_out = True
                    stop_tree(process)
                    break
                try:
                    process.wait(timeout=1 if remaining is None else min(1, remaining))
                    break
                except subprocess.TimeoutExpired:
                    pass
        finally:
            if os.name != "nt":
                try:
                    os.killpg(process.pid, signal.SIGKILL)
                except ProcessLookupError:
                    pass
            drain()
            for sig, handler in previous.items():
                signal.signal(sig, handler)
    return (124 if timed_out else process.returncode), evidence


def run(label, argv):
    retries = int(os.environ.get("WS_TEST_MAX_RETRIES", "5"))
    if retries < 0:
        raise ValueError("WS_TEST_MAX_RETRIES must be nonnegative")
    if os.environ.get("WS_TEST_RETRY_ACTIVE") == "1":
        retries = 0
    value = os.environ.get("WS_TEST_RETRY_DEADLINE", "")
    until = epoch(value, "WS_TEST_RETRY_DEADLINE") if value else time.time() + 1800
    log_dir = Path(os.environ.get("RUNNER_TEMP", tempfile.gettempdir())) / "ci-retry-logs"
    log_dir.mkdir(parents=True, exist_ok=True)
    stem = re.sub(r"[^a-zA-Z0-9_.-]", "-", label) + "-" + str(time.time_ns())
    go = Path(argv[0]).stem.lower() == "go" and "test" in argv
    if go and "-json" not in argv:
        raise ValueError("Go retries require go test -json for explicit PASS evidence")
    required = set()
    started = time.monotonic()
    code = 1
    for index in range(retries + 1):
        if index and time.time() >= until:
            break
        print(f"[ci-retry] {label}: attempt {index + 1}/{retries + 1}", flush=True)
        code, evidence = attempt(argv, log_dir / f"{stem}-attempt-{index + 1}.log",
                                 until if index else None, go)
        if go:
            if evidence.fatal or (code and not evidence.retryable()):
                break
            required |= evidence.failures()
        if code == 0 and (not go or required <= evidence.passed):
            summary = f"[ci-retry] {label}: {'recovered flake' if index else 'PASS'}; attempts={index + 1}; elapsed={time.monotonic() - started:.2f}s"
            if required:
                summary += "; tests=" + ",".join(f"{p}/{t}" for p, t in sorted(required))
            print(summary, flush=True)
            (log_dir / f"{stem}-summary.log").write_text(summary + "\n", encoding="utf-8")
            return 0
        code = code or 1
        if time.time() >= until:
            break
    print(f"[ci-retry] {label}: FAILED (exit={code}); elapsed={time.monotonic() - started:.2f}s", flush=True)
    return code if code > 0 else 1


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    cutoff = commands.add_parser("deadline")
    cutoff.add_argument("--job-minutes", type=int, required=True)
    wrapper = commands.add_parser("run")
    wrapper.add_argument("label")
    wrapper.add_argument("argv", nargs=argparse.REMAINDER)
    args = parser.parse_args()
    try:
        if args.command == "deadline":
            if args.job_minutes <= 0:
                raise ValueError("--job-minutes must be positive")
            return deadline(args.job_minutes)
        argv = args.argv[1:] if args.argv[:1] == ["--"] else args.argv
        if not argv:
            parser.error("run requires a command after --")
        return run(args.label, argv)
    except (ValueError, KeyError, OSError) as error:
        emit(sys.stderr, f"ci-retry: {error}\n")
        return 2
    except KeyboardInterrupt:
        return 130


if __name__ == "__main__":
    sys.exit(main())
