#!/usr/bin/env python3
"""Prune the Go build cache (GOCACHE) by age, then by size cap.

Safety: README, trim.txt and the cooldown stamp are never deleted, and no file
newer than --min-age-hours is ever deleted (protects concurrent go build/test).
Phase 1 deletes eligible files older than --max-age-hours. Phase 2, if the
cache still exceeds --max-gb, deletes eligible files oldest-first until under.
"""
import argparse
import os
import shutil
import subprocess
import sys
import time

STAMP = "ws-prune-stamp.txt"
PROTECTED = {"README", "trim.txt", STAMP}
GB = 1024 ** 3
README_MARK = "This directory holds cached build artifacts from the Go build system"


def resolve_cache_dir(arg):
    if arg:
        return arg
    if os.environ.get("GOCACHE"):
        return os.environ["GOCACHE"]
    try:
        out = subprocess.run(["go", "env", "GOCACHE"], capture_output=True, text=True,
                             check=True, timeout=30).stdout.strip()
        if out and out != "off":
            return out
    except (OSError, subprocess.SubprocessError):
        pass
    return os.path.expanduser("~/Library/Caches/go-build")


def check_cache_dir(raw):
    """Return (realpath, None) for a Go cache, (None, None) when missing/empty,
    or (None, reason) when the path must not be pruned."""
    if not os.path.isabs(raw):
        return None, "relative path"
    root = os.path.realpath(raw)
    if os.path.dirname(root) == root:
        return None, "filesystem root"
    if root == os.path.realpath(os.path.expanduser("~")):
        return None, "home directory"
    if not os.path.isdir(root):
        return None, None
    try:
        names = os.listdir(root)
    except OSError:
        return None, None
    if not names:
        return None, None
    if _readme_is_go_cache(root):
        return root, None
    if "trim.txt" in names and any(
            len(n) == 2 and all(c in "0123456789abcdef" for c in n)
            and os.path.isdir(os.path.join(root, n)) for n in names):
        return root, None
    return None, "does not look like a Go build cache"


def _readme_is_go_cache(root):
    """Go writes this README into every build cache it creates."""
    try:
        with open(os.path.join(root, "README"), "r", errors="replace") as fh:
            return fh.read(256).startswith(README_MARK)
    except OSError:
        return False


LABEL = "com.devenv.go-build-cache-prune"


def install_launchd(max_gb, protect_hours, log_file):
    """Write ~/Library/LaunchAgents plist (every 2h) and (re)load it."""
    import plistlib
    plist = os.path.expanduser(f"~/Library/LaunchAgents/{LABEL}.plist")
    log = log_file or os.path.expanduser("~/Library/Logs/go-build-cache-prune.log")
    data = {
        "Label": LABEL,
        "ProgramArguments": [sys.executable if sys.executable.startswith("/usr") else "/usr/bin/python3",
                             os.path.abspath(__file__), "--max-gb", f"{max_gb:g}",
                             "--protect-hours", f"{protect_hours:g}", "--log-file", log],
        "EnvironmentVariables": {"PATH": "/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin"},
        "StartInterval": 7200,
        "RunAtLoad": False,
    }
    # Copy to a stable path: the repo checkout / worktree may disappear.
    dest = os.path.expanduser("~/.local/bin/go-build-cache-prune.py")
    os.makedirs(os.path.dirname(dest), exist_ok=True)
    shutil.copyfile(os.path.abspath(__file__), dest)
    data["ProgramArguments"][1] = dest
    # --log-file is the only sink for run output: launchd stdout would double
    # every line and keep writing to the inode append_log rotates away. Only
    # stderr (tracebacks) gets its own file.
    data["StandardOutPath"] = "/dev/null"
    data["StandardErrorPath"] = log + ".err"
    os.makedirs(os.path.dirname(plist), exist_ok=True)
    with open(plist, "wb") as fh:
        plistlib.dump(data, fh)
    domain = f"gui/{os.getuid()}"
    subprocess.run(["launchctl", "bootout", f"{domain}/{LABEL}"], capture_output=True)
    rc = subprocess.run(["launchctl", "bootstrap", domain, plist]).returncode
    print(f"installed {plist} (rc={rc})")
    return rc


def append_log(path, line, cap=512 * 1024):
    try:
        os.makedirs(os.path.dirname(os.path.abspath(path)), exist_ok=True)
        try:
            if os.path.getsize(path) > cap:
                with open(path, "rb") as fh:
                    fh.seek(-cap // 2, os.SEEK_END)
                    fh.readline()  # drop partial line
                    tail = fh.read()
                tmp = path + ".tmp"
                with open(tmp, "wb") as fh:
                    fh.write(tail)
                os.replace(tmp, path)
        except OSError:
            pass
        with open(path, "a") as fh:
            fh.write(line + "\n")
    except OSError:
        pass


def scan(root):
    """Return [(mtime, size, path)] for all regular files, tolerating races."""
    files = []
    for dirpath, _dirs, names in os.walk(root):
        for name in names:
            path = os.path.join(dirpath, name)
            try:
                st = os.lstat(path)
            except OSError:
                continue
            files.append((st.st_mtime, st.st_size, path))
    return files


def is_protected(root, path):
    return os.path.dirname(path) == root and os.path.basename(path) in PROTECTED


def remove(path, dry_run):
    if dry_run:
        return True
    try:
        os.remove(path)
        return True
    except OSError:  # FileNotFound/Permission: concurrent build or locked file
        return False


def prune(root, max_gb=15.0, min_age_hours=3.0, max_age_hours=24.0, dry_run=False, now=None):
    """Returns (before_bytes, after_bytes, deleted_count, deleted_bytes)."""
    now = time.time() if now is None else now
    files = scan(root)
    before = total = sum(f[1] for f in files)
    min_cut = now - min_age_hours * 3600
    max_cut = now - max_age_hours * 3600
    eligible = sorted((f for f in files if f[0] <= min_cut and not is_protected(root, f[2])))
    deleted = freed = 0
    remaining = []
    for mtime, size, path in eligible:
        if mtime < max_cut and remove(path, dry_run):
            deleted += 1
            freed += size
            total -= size
        else:
            remaining.append((mtime, size, path))
    cap = max_gb * GB
    for mtime, size, path in remaining:  # oldest first
        if total <= cap:
            break
        if remove(path, dry_run):
            deleted += 1
            freed += size
            total -= size
    return before, total, deleted, freed


def within_cooldown(stamp, hours, now=None):
    if hours <= 0:
        return False
    now = time.time() if now is None else now
    try:
        return now - os.stat(stamp).st_mtime < hours * 3600
    except OSError:
        return False


def touch(stamp):
    try:
        with open(stamp, "w") as fh:
            fh.write(time.strftime("%Y-%m-%dT%H:%M:%S\n"))
    except OSError:
        pass


def main(argv=None):
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--cache-dir")
    ap.add_argument("--max-gb", type=float, default=15)
    ap.add_argument("--protect-hours", "--min-age-hours", dest="min_age_hours", type=float, default=3.0)
    ap.add_argument("--max-age-hours", type=float, default=24.0)
    ap.add_argument("--cooldown-hours", type=float, default=0)
    ap.add_argument("--dry-run", action="store_true")
    ap.add_argument("--quiet", action="store_true")
    ap.add_argument("--log-file")
    ap.add_argument("--install-launchd", action="store_true")
    args = ap.parse_args(argv)
    if args.install_launchd:
        return install_launchd(args.max_gb, args.min_age_hours, args.log_file)
    try:
        raw = resolve_cache_dir(args.cache_dir)
    except (OSError, subprocess.SubprocessError) as exc:
        print(f"go-build-cache-prune: cannot resolve GOCACHE: {exc}", file=sys.stderr)
        return 1
    root, problem = check_cache_dir(raw)
    if problem:
        print(f"go-build-cache-prune: refusing {raw!r}: {problem}", file=sys.stderr)
        return 2
    if root is None:  # missing or empty: nothing to prune
        return 0
    stamp = os.path.join(root, STAMP)
    if within_cooldown(stamp, args.cooldown_hours):
        return 0
    before, after, count, freed = prune(
        root, args.max_gb, args.min_age_hours, args.max_age_hours, args.dry_run)
    if not args.dry_run:
        touch(stamp)
    if not args.quiet or count:
        free = shutil.disk_usage(root).free / GB
        line = (f"{time.strftime('%Y-%m-%dT%H:%M:%S')} go-build-cache-prune{' (dry-run)' if args.dry_run else ''}: "
                f"{before / GB:.2f}GiB -> {after / GB:.2f}GiB, reclaimed {freed / GB:.2f}GiB "
                f"({count} files), {free:.1f}GiB free")
        if free < 100:
            line += " WARNING: free space < 100GiB"
        print(line)
        if args.log_file:
            append_log(args.log_file, line)
    return 0


if __name__ == "__main__":
    sys.exit(main())
