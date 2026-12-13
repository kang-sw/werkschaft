#!/usr/bin/env python3
"""Opt-in Linux inotify observer for the holder production timing fixture.

Reports observed VFS events, not syscall counts: stat/failed lookups are invisible,
identical unread events can coalesce, and new-directory watch installation has a
race. No directory scans run while tracing (they would contaminate OPEN counts).
SQLite, executable loading and application files are outside the holder scope.
"""
import collections
import ctypes
import json
import os
import selectors
import struct
import sys

CLASSES = {
    0x100: "IN_CREATE", 0x20: "IN_OPEN", 0x2: "IN_MODIFY",
    0x8: "IN_CLOSE_WRITE", 0x10: "IN_CLOSE_NOWRITE",
    0x40: "IN_MOVED_FROM", 0x80: "IN_MOVED_TO", 0x200: "IN_DELETE",
}
ALL_EVENTS, ISDIR, OVERFLOW, IGNORED = 0xFFF, 0x40000000, 0x4000, 0x8000
root = os.path.abspath(sys.argv[1])
libc = ctypes.CDLL("libc.so.6", use_errno=True)
libc.inotify_init1.argtypes = [ctypes.c_int]
libc.inotify_add_watch.argtypes = [ctypes.c_int, ctypes.c_char_p, ctypes.c_uint32]
fd = libc.inotify_init1(os.O_NONBLOCK | os.O_CLOEXEC)
if fd < 0:
    raise OSError(ctypes.get_errno(), "inotify_init1")
watches, paths = {}, {}
counts = collections.Counter()
peak_files = peak_dirs = 0


def scoped(path):
    parts = os.path.relpath(path, root).split(os.sep)
    if parts[0] == "live":
        # Current Core/PTY holders live under live/holders-go[/pty].
        return parts[1:2] == ["holders-go"]
    return parts[0] in ("holders", "holders-go", "exec-exits")


def namespace_parent(path):
    """Unscoped directories watched only to observe scoped children appearing."""
    return os.path.relpath(path, root) == "live"


def watch(path):
    wd = libc.inotify_add_watch(fd, os.fsencode(path), ALL_EVENTS)
    if wd < 0:
        if ctypes.get_errno() == 2:  # A short-lived child directory already left.
            return
        raise OSError(ctypes.get_errno(), "inotify_add_watch")
    watches[wd] = path


def footprint():
    return {"files": sum(not v for v in paths.values()),
            "dirs": sum(paths.values())}


watch(root)
# The initial census happens before readiness, hence before the measured action.
for base, dirs, files in os.walk(root):
    for name in dirs:
        path = os.path.join(base, name)
        if scoped(path):
            paths[path] = True
            watch(path)
        elif namespace_parent(path):
            watch(path)
    for name in files:
        path = os.path.join(base, name)
        if scoped(path):
            paths[path] = False
initial = footprint()
peak_files, peak_dirs = initial["files"], initial["dirs"]


def drain():
    global peak_files, peak_dirs
    while True:
        try:
            raw = os.read(fd, 1 << 20)
        except BlockingIOError:
            return
        offset = 0
        while offset < len(raw):
            wd, mask, cookie, size = struct.unpack_from("iIII", raw, offset)
            name = os.fsdecode(raw[offset + 16:offset + 16 + size].split(b"\0", 1)[0])
            offset += 16 + size
            if mask & OVERFLOW:
                raise RuntimeError("inotify queue overflow; measurement invalid")
            base = watches.get(wd)
            if base is None:
                continue
            path = os.path.join(base, name) if name else base
            if scoped(path) and not (mask & IGNORED):
                counts["total_vfs_events"] += 1
                for flag, label in CLASSES.items():
                    if mask & flag:
                        counts[label] += 1
                if mask & (0x100 | 0x80):
                    paths[path] = bool(mask & ISDIR)
                if mask & (0x200 | 0x40 | 0x400):
                    for old in list(paths):
                        if old == path or old.startswith(path + os.sep):
                            paths.pop(old, None)
                f = footprint()
                peak_files = max(peak_files, f["files"])
                peak_dirs = max(peak_dirs, f["dirs"])
            if name and mask & ISDIR and mask & (0x100 | 0x80) and (scoped(path) or namespace_parent(path)):
                watch(path)
            if mask & IGNORED:
                watches.pop(wd, None)


def report(label):
    drain()
    print(json.dumps({"label": label,
                      "events": {k: counts[k] for k in list(CLASSES.values()) + ["total_vfs_events"]},
                      "initial": initial, "peak": {"files": peak_files, "dirs": peak_dirs},
                      "final_observed": footprint()}), flush=True)


print('{"ready":true}', flush=True)
selector = selectors.DefaultSelector()
selector.register(fd, selectors.EVENT_READ)
selector.register(sys.stdin, selectors.EVENT_READ)
try:
    while True:
        for key, _ in selector.select():
            if key.fileobj == fd:
                drain()
            else:
                line = sys.stdin.readline()
                if not line:
                    sys.exit(0)
                label = json.loads(line)["label"]
                report(label)
                if label == "stop":
                    sys.exit(0)
finally:
    os.close(fd)
