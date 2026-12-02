#!/usr/bin/env python3
"""Native production-consumer before/after evidence; no AV or timing thresholds.

prepare archives revisions without switching branches; build-only supports a
Windows copy of that archive (no .git required). Build once outside observation.
run reuses the SAME native child image/argv and cwd for both revisions. Windows
requires a live Win32_ProcessStartTrace observer and an observed readiness probe.
Evidence is type-5 report files. AV CPU/IO samples are NOT scan counts. OS/AV
image cache is uncontrolled. No AV settings, caches or executable names change.
"""
import argparse
import hashlib
import json
import math
import os
from pathlib import Path
import platform
import shutil
import statistics
import subprocess
import sys
import tarfile
import threading
import time

DRIVER = "internal/wsdashboard/holder_pty_timing_test.go"
HERE = Path(__file__).resolve().parent
WINDOWS_OBSERVER = r"""
$ErrorActionPreference='Stop'
$source='holder-pty-'+[guid]::NewGuid().ToString('N')
try {
 Register-CimIndicationEvent -Namespace root/cimv2 -Query 'SELECT * FROM Win32_ProcessStartTrace' -SourceIdentifier $source | Out-Null
 [Console]::Out.WriteLine('{"type":"ready","coverage":"Win32_ProcessStartTrace; no scan counts"}')
 [Console]::Out.Flush()
 $nextAV=[datetime]::UtcNow
 while (!(Test-Path -LiteralPath $args[0])) {
  $ev=Get-Event -SourceIdentifier $source -ErrorAction SilentlyContinue
  foreach ($e in $ev) {
   $p=$e.SourceEventArgs.NewEvent
   [Console]::Out.WriteLine((@{type='start';pid=[int]$p.ProcessID;ppid=[int]$p.ParentProcessID;name=[string]$p.ProcessName;time_created=[string]$p.TIME_CREATED;observed=[datetime]::UtcNow.ToString('o')}|ConvertTo-Json -Compress))
   Remove-Event -EventIdentifier $e.EventIdentifier
  }
  if ([datetime]::UtcNow -ge $nextAV) {
   $status=Get-MpComputerStatus
   $av=Get-CimInstance Win32_PerfFormattedData_PerfProc_Process | Where-Object {$_.Name -match 'MsMpEng|MpDefenderCoreService|NisSrv'} | Select-Object Name,IDProcess,PercentProcessorTime,IOReadBytesPersec,IOWriteBytesPersec,WorkingSetPrivate
   [Console]::Out.WriteLine((@{type='defender';at=[datetime]::UtcNow.ToString('o');mode=$status.AMRunningMode;antivirus=$status.AntivirusEnabled;realtime=$status.RealTimeProtectionEnabled;process_rates=@($av);note='global process CPU/IO rates; not scan counts'}|ConvertTo-Json -Depth 5 -Compress))
   $nextAV=[datetime]::UtcNow.AddSeconds(1)
  }
  [Console]::Out.Flush()
  # Observer pacing, outside the workload process and all latency samples.
  Start-Sleep -Milliseconds 50
 }
} finally {
 Unregister-Event -SourceIdentifier $source -ErrorAction SilentlyContinue
 Get-Event -SourceIdentifier $source -ErrorAction SilentlyContinue | Remove-Event
}
"""

def sha(path):
    return hashlib.sha256(Path(path).read_bytes()).hexdigest()

def command(argv, cwd, log, env=None):
    with Path(log).open("w", encoding="utf-8") as out:
        out.write("COMMAND " + json.dumps(list(map(str, argv))) + "\n")
        out.flush()
        r = subprocess.run(list(map(str, argv)), cwd=cwd, env=env,
                           stdout=out, stderr=subprocess.STDOUT)
        out.write(f"\nEXIT {r.returncode}\n")
    if r.returncode:
        raise RuntimeError(f"command failed ({r.returncode}); read {log}")

def prepare(args):
    repo = args.repo.resolve()
    args.output.mkdir(parents=True, exist_ok=True)
    revisions = {}
    for label, ref in (("before", args.before), ("after", args.after)):
        revision = subprocess.check_output(["git", "rev-parse", ref], cwd=repo, text=True).strip()
        revisions[label] = revision
        archive = args.output / (label + ".tar")
        command(["git", "archive", "--format=tar", "-o", archive, revision],
                repo, args.output / (label + "-archive.log"))
        dest = args.output / label / "src"
        dest.mkdir(parents=True, exist_ok=True)
        with tarfile.open(archive) as tar:
            tar.extractall(dest)  # Trusted local git archive; supports macOS Python 3.9.
        tool = dest / "agents-plugin-tool"
        shutil.copyfile(HERE.parent / DRIVER, tool / DRIVER)
        # Generated embedded JS is not an experimental input. Copy identical
        # bytes when git archive omits it; retain hashes in the build manifest.
        generated = HERE.parent / "internal/wsdashboard/assets/generated"
        if generated.exists():
            shutil.copytree(generated, tool / "internal/wsdashboard/assets/generated", dirs_exist_ok=True)
    common = args.output / "common"
    common.mkdir(exist_ok=True)
    shutil.copyfile(HERE / "testdata/holder-pty-child.go", common / "holder-pty-child.go")
    (args.output / "revisions.json").write_text(json.dumps(revisions, indent=2))
    # Keep the exact runner next to archives for a no-git native Windows build.
    shutil.copyfile(__file__, args.output / "measure-holder-pty.py")

def build(args):
    suffix = ".exe" if os.name == "nt" else ""
    common = args.output / "common"
    (common / "cwd").mkdir(exist_ok=True)
    # The existing native fixture is the source of the platform size adapter;
    # generate only this tiny glue in scratch, not in the repository.
    platform_name = "windows" if os.name == "nt" else "unix"
    native = args.output / "after/src/agents-plugin-tool/internal/wsdashboard" / f"terminal_pty_{platform_name}_test.go"
    text = native.read_text().replace("//go:build linux || darwin\n", "")
    text = text.replace("package wsdashboard", "package main")
    text += "\nfunc init(){ holderPTYSize = terminalNativeSize }\n"
    (common / "size.go").write_text(text)
    env = dict(os.environ, CI="1")
    env.pop("WS_MCP_NAMESPACE", None)
    module = args.output / "after/src/agents-plugin-tool"
    command(["go", "build", "-o", common / ("child" + suffix),
             common / "holder-pty-child.go", common / "size.go"], module,
            args.output / "build-child.log", env)
    manifest = {"go": subprocess.check_output(["go", "version"], text=True).strip(),
                "platform": platform.platform(), "child_sha256": sha(common / ("child" + suffix)),
                "driver_sha256": sha(module / DRIVER),
                "size_adapter_sha256": sha(common / "size.go"), "artifacts": {}}
    for label in ("before", "after"):
        target = args.output / label
        tool = target / "src/agents-plugin-tool"
        service = target / ("ws-mcp" + suffix)
        controller = target / ("controller.test" + suffix)
        command(["go", "build", "-o", service, "./cmd/ws-mcp"], tool,
                target / "build-service.log", env)
        command(["go", "test", "-c", "-tags", "timing", "-o", controller,
                 "./internal/wsdashboard"], tool, target / "build-controller.log", env)
        manifest["artifacts"][label] = {"service": str(service), "service_sha256": sha(service),
                                        "controller": str(controller), "controller_sha256": sha(controller)}
    (args.output / "build-manifest.json").write_text(json.dumps(manifest, indent=2))

class WindowsObserver:
    def __init__(self, output):
        self.output, self.events, self.condition = output, [], threading.Condition()
        self.done = output / "observer.done"
        self.done.unlink(missing_ok=True)
        script = output / "observer.ps1"
        script.write_text(WINDOWS_OBSERVER)
        self.process = subprocess.Popen(["powershell", "-NoProfile", "-File", str(script), str(self.done)],
                                        stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
        self.thread = threading.Thread(target=self.read, daemon=True)
        self.thread.start()
        self.wait(lambda: any(e.get("type") == "ready" for e in self.events), "observer registration")

    def read(self):
        for line in self.process.stdout:
            try:
                value = json.loads(line)
            except ValueError:
                value = {"type": "diagnostic", "text": line.rstrip()}
            with self.condition:
                self.events.append(value)
                self.condition.notify_all()

    def wait(self, predicate, what):
        end = time.monotonic() + 20
        with self.condition:
            while not predicate():
                if self.process.poll() is not None or time.monotonic() >= end:
                    self.close()
                    raise RuntimeError(f"{what} unavailable; read observer.json")
                self.condition.wait(min(0.1, max(0, end - time.monotonic())))

    def close(self):
        self.done.touch()
        try:
            self.process.wait(timeout=15)
        except subprocess.TimeoutExpired:
            self.process.terminate()  # Exact own observer PID only.
            self.process.wait(timeout=10)
        self.thread.join(timeout=5)
        # Never persist unrelated system process events or command lines.
        owned = {os.getpid()}
        selected = []
        for e in self.events:
            if e.get("type") == "start":
                if e.get("ppid") in owned:
                    owned.add(e["pid"])
                    selected.append(e)
            else:
                selected.append(e)
        (self.output / "observer.json").write_text(json.dumps(
            {"observer_pid": self.process.pid, "exit": self.process.returncode,
             "own_wrapper_pid": os.getpid(), "events": selected,
             "coverage": "event PID/PPID ancestry from own wrapper; no command lines or scan counts",
             "omitted": "ETW loss counters and scanner events unavailable"}, indent=2))

def run(args):
    revisions = json.loads((args.output / "revisions.json").read_text())
    suffix = ".exe" if os.name == "nt" else ""
    child = args.output / "common" / ("child" + suffix)
    child_hash = sha(child)
    # Preserve previous generated reports before either revision starts. A failed
    # before run must leave after explicitly NOT RUN, never a stale green log.
    attempt = {"id": str(time.time_ns()), "before": "not_run", "after": "not_run"}
    previous = args.output / "attempts" / (attempt["id"] + "-previous")
    for label in ("before", "after"):
        for name in ("measurement.log", "samples.json"):
            source = args.output / label / name
            if source.exists():
                dest = previous / label / name
                dest.parent.mkdir(parents=True, exist_ok=True)
                shutil.move(source, dest)
    for name in ("summary.json", "observer.json", "attempt.json"):
        source = args.output / name
        if source.exists():
            previous.mkdir(parents=True, exist_ok=True)
            shutil.move(source, previous / name)
    def save_attempt():
        (args.output / "attempt.json").write_text(json.dumps(attempt, indent=2))
    save_attempt()
    observer = None
    try:
        if os.name == "nt":
            observer = WindowsObserver(args.output)
        if observer:
            probe = subprocess.Popen([str(child), "probe"], stdout=subprocess.DEVNULL)
            probe.wait(timeout=10)
            observer.wait(lambda: any(e.get("type") == "start" and e.get("pid") == probe.pid
                                      for e in observer.events), "actual readiness probe event")
        for label in ("before", "after"):
            target = args.output / label
            state = target / "state"
            state.mkdir(exist_ok=True)
            if any(state.iterdir()):
                raise RuntimeError(f"{state} must be empty: do not silently reuse a service root")
            env = dict(os.environ, CI="1", WS_PTY_PYTHON=sys.executable, WS_PTY_CHILD=str(child),
                       WS_PTY_SERVICE=str(target / ("ws-mcp" + suffix)),
                       WS_PTY_OUTPUT=str(target / "samples.json"), WS_PTY_STATE=str(state),
                       WS_PTY_CWD=str(args.output / "common/cwd"),
                       WS_PTY_REVISION=revisions[label], WS_PTY_COUNT=str(args.count))
            env.pop("WS_MCP_NAMESPACE", None)
            if args.vfs:
                env["WS_PTY_VFS_SCRIPT"] = str(target / "src/agents-plugin-tool/scripts/measure-holder-vfs.py")
            attempt[label] = "running"
            save_attempt()
            command([target / ("controller.test" + suffix), "-test.run=^TestHolderPTYProductionTiming$",
                     "-test.v", "-test.timeout=10m"], target / "src/agents-plugin-tool",
                    target / "measurement.log", env)
            attempt[label] = "passed"
            save_attempt()
            if sha(child) != child_hash:
                raise RuntimeError("shared child executable changed during observation")
    except BaseException:
        for label in ("before", "after"):
            if attempt[label] == "running":
                attempt[label] = "failed"
        raise
    finally:
        save_attempt()
        if observer:
            # Allow already-created process events to leave the WMI delivery queue.
            time.sleep(2)
            observer.close()
    summary = {}
    for label in ("before", "after"):
        rows = json.loads((args.output / label / "samples.json").read_text())
        actions = {}
        for row in rows:
            if "elapsed_ms" in row:
                actions.setdefault(row["action"], []).append(row["elapsed_ms"])
        summary[label] = {k: {"n": len(v), "median_ms": statistics.median(v),
                              "p95_ms": sorted(v)[math.ceil(len(v) * .95) - 1], "raw_ms": v}
                          for k, v in actions.items()}
    summary["limits"] = {"cache": "uncontrolled OS/AV image cache",
                         "AV": "active Defender process CPU/IO is not scanner counts; no V3",
                         "omitted": "native race without C compiler, scanner events, complete filesystem syscalls"}
    (args.output / "summary.json").write_text(json.dumps(summary, indent=2))

def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("mode", choices=["prepare", "build", "run"])
    p.add_argument("--repo", type=Path, default=HERE.parent.parent)
    p.add_argument("--output", type=Path, required=True)
    p.add_argument("--before", default="5d59d31b4293")
    p.add_argument("--after", default="HEAD")
    p.add_argument("--count", type=int, default=12)
    p.add_argument("--vfs", action="store_true", help="supporting Linux inotify only")
    args = p.parse_args()
    args.output = args.output.resolve()
    if args.count < 1:
        p.error("--count must be positive")
    {"prepare": prepare, "build": build, "run": run}[args.mode](args)

if __name__ == "__main__":
    main()
