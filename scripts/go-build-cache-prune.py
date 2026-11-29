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


def resolve_cache_dir(arg):
    if arg:
        return arg
    out = subprocess.run(["go", "env", "GOCACHE"], capture_output=True, text=True, check=True)
    return out.stdout.strip()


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
    ap.add_argument("--min-age-hours", type=float, default=3.0)
    ap.add_argument("--max-age-hours", type=float, default=24.0)
    ap.add_argument("--cooldown-hours", type=float, default=0)
    ap.add_argument("--dry-run", action="store_true")
    ap.add_argument("--quiet", action="store_true")
    args = ap.parse_args(argv)
    try:
        root = os.path.abspath(resolve_cache_dir(args.cache_dir))
    except (OSError, subprocess.SubprocessError) as exc:
        print(f"go-build-cache-prune: cannot resolve GOCACHE: {exc}", file=sys.stderr)
        return 1
    if not os.path.isdir(root):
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
        print(f"{time.strftime('%Y-%m-%dT%H:%M:%S')} go-build-cache-prune{' (dry-run)' if args.dry_run else ''}: "
              f"{before / GB:.2f}GB -> {after / GB:.2f}GB, deleted {count} files "
              f"({freed / GB:.2f}GB), {free:.1f}GB free on cache volume")
    return 0


if __name__ == "__main__":
    sys.exit(main())
