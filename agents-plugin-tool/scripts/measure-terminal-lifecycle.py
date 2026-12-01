#!/usr/bin/env python3
"""Supporting lifecycle measurements with actual scoped direct-os call counts.

Uses temporary Go build overlays, never a second checkout. Counts attempted
os.* calls in wsholder and terminal*.go (wsdashboard); includes failures.
Not an OS trace: excludes os internals, File methods, syscall/process/library
I/O, Python holder I/O, and unrelated daemon paths. Fixture assertions use
uninstrumented os calls. No product wrapper or persistence change.
"""
import argparse
import hashlib
import json
import os
import platform
from pathlib import Path
import re
import shutil
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parents[2]
MODULE = ROOT / "agents-plugin-tool"
SIGNATURES = {
    "Stat": ("p string", "(os.FileInfo, error)", "p"),
    "Lstat": ("p string", "(os.FileInfo, error)", "p"),
    "ReadFile": ("p string", "([]byte, error)", "p"),
    "ReadDir": ("p string", "([]os.DirEntry, error)", "p"),
    "MkdirAll": ("p string, mode os.FileMode", "error", "p, mode"),
    "Remove": ("p string", "error", "p"),
    "RemoveAll": ("p string", "error", "p"),
    "Rename": ("a, b string", "error", "a, b"),
    "CreateTemp": ("d, p string", "(*os.File, error)", "d, p"),
    "Open": ("p string", "(*os.File, error)", "p"),
    "OpenFile": ("p string, f int, m os.FileMode", "(*os.File, error)", "p, f, m"),
    "WriteFile": ("p string, b []byte, m os.FileMode", "error", "p, b, m"),
}
def git(*args):
    return subprocess.check_output(["git", *args], cwd=ROOT)

def prepare_overlay(base, destination):
    replacements = {}
    changed = git("diff", "--name-only", base, "HEAD").decode().splitlines()
    if destination.name == "before":
        for name in changed:
            if not name.startswith("agents-plugin-tool/") or not name.endswith(".go"):
                continue
            path = ROOT / name
            if path.name == "terminal_lifecycle_measure_test.go":
                continue  # Run the same harness against both implementations.
            old = subprocess.run(["git", "show", f"{base}:{name}"], cwd=ROOT, capture_output=True)
            if old.returncode == 0:
                replacements[path] = old.stdout.decode()
            else:
                replacements[path] = "package " + path.parent.name + "\n"
        # The acceptance addition intentionally uses the new drain spine.
        replacements[MODULE / "internal/wsdashboard/terminal_recovery_test.go"] = "package wsdashboard\n"
    sites = []
    paths = list((MODULE / "internal/wsholder").glob("*.go"))
    paths += list((MODULE / "internal/wsdashboard").glob("terminal*.go"))
    for path in sorted(paths):
        if path.name.endswith("_test.go"):
            continue
        source = replacements.get(path, path.read_text())
        used = sorted(set(re.findall(r"os\.(\w+)\(", source)) & SIGNATURES.keys())
        if not used:
            continue
        suffix = re.sub(r"\W", "_", path.stem)
        source = source.replace("package " + path.parent.name, "package " + path.parent.name + '\nimport measurestate "github.com/kang-sw/devenv/internal/wsstate"', 1)
        for name in used:
            original = replacements.get(path, path.read_text())
            for line, text in enumerate(original.splitlines(), 1):
                if f"os.{name}(" in text:
                    sites.append(f"{path.relative_to(ROOT)}:{line}:{name}")
            fn = f"terminalMeasureOS{name}_{suffix}"
            source = source.replace(f"os.{name}(", f"{fn}(")
            params, results, args = SIGNATURES[name]
            source += f'\nfunc {fn}({params}) {results} {{ measurestate.CountFileIO("terminal_scope_{name}"); return os.{name}({args}) }}\n'
        replacements[path] = source
    overlay = {}
    for n, (path, source) in enumerate(sorted(replacements.items())):
        target = destination / f"{n}-{path.name}"
        target.write_text(source)
        overlay[str(path)] = str(target)
    overlay_path = destination / "overlay.json"
    overlay_path.write_text(json.dumps({"Replace": overlay}, indent=2))
    (destination / "instrumented-sites.txt").write_text("\n".join(sites) + "\n")
    return overlay_path

def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--base", default="f7e020ff6")
    parser.add_argument("--output-dir", type=Path)
    parser.add_argument("--count", type=int, default=3)
    args = parser.parse_args()
    out = args.output_dir or Path(tempfile.mkdtemp(prefix="ws-terminal-measure-"))
    out.mkdir(parents=True, exist_ok=True)
    go = shutil.which("go")
    if not go:
        raise SystemExit("go is required on PATH")
    holder = "agents-plugin-tool/internal/wsholder/holder.py"
    metadata = {
        "base": git("rev-parse", args.base).decode().strip(),
        "head": git("rev-parse", "HEAD").decode().strip(),
        "platform": platform.system(),
        "scope": __doc__,
        "base_holder_sha256": hashlib.sha256(git("show", f"{args.base}:{holder}")).hexdigest(),
        "current_holder_sha256": hashlib.sha256((ROOT / holder).read_bytes()).hexdigest(),
    }
    (out / "metadata.json").write_text(json.dumps(metadata, indent=2) + "\n")
    print(json.dumps(metadata, indent=2), flush=True)
    for label in ("before", "after"):
        folder = out / label
        folder.mkdir(exist_ok=True)
        overlay = prepare_overlay(args.base, folder)
        command = [go, "test", "-overlay", str(overlay), "./internal/wsdashboard", "-run", "^TestTerminalLifecycle(Measurement|LaunchBehindRealReap|NaturalReapContention)$", "-count", str(args.count), "-v"]
        (folder / "command.json").write_text(json.dumps(command, indent=2))
        env = dict(os.environ, WS_TERMINAL_MEASURE=label)
        with (folder / "go-test.log").open("w") as log:
            result = subprocess.run(command, cwd=MODULE, env=env, stdout=log, stderr=subprocess.STDOUT)
        print(f"{label}: exit={result.returncode}, log={folder / 'go-test.log'}", flush=True)
        if result.returncode:
            raise SystemExit(result.returncode)
        text = (folder / "go-test.log").read_text()
        for action in ("exit", "detach", "close", "restart"):
            if f"MEASURE action={action} " not in text:
                raise SystemExit(f"{label}: missing {action} measurement; inspect overlay/test selection")
    print(f"Raw logs, overlays, and exact instrumented sites: {out}", flush=True)

if __name__ == "__main__":
    main()
