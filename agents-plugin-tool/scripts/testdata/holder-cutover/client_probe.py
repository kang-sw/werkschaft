#!/usr/bin/env python3
"""Exercise the real current 0.56.0 launcher against an isolated endpoint.

Usage: client_probe.py <current launcher.py> <cache root> <work dir> <source commit>
The launcher module is loaded from the extracted current source; the test
endpoint is the isolated 0.56.0 wsdashboard.StartDaemon echo fixture. The old
frozen 0.55.11 runtime below the floor is never started or staged.
"""
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import sys

CURRENT_VERSION = "0.56.0"


def load_launcher(path):
    spec = importlib.util.spec_from_file_location("current_ws_mcp_launcher", str(path))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def make_runtime(work_dir, source_commit):
    binary = work_dir / "ws-mcp"
    marker = work_dir / "current-runtime-executed"
    payload = (
        "#!/bin/sh\n"
        "printf 'current runtime executed\\n' > \"%s\"\n" % str(marker)
    ).encode("utf-8")
    binary.write_bytes(payload)
    try:
        binary.chmod(0o755)
    except OSError:
        pass
    digest = hashlib.sha256(payload).hexdigest()
    metadata = {
        "schema_version": 1,
        "version": CURRENT_VERSION,
        "source_commit": source_commit,
        "binary_sha256": digest,
    }
    metadata_path = binary.with_name(binary.name + ".metadata.json")
    metadata_path.write_text(json.dumps(metadata), encoding="utf-8")
    return binary, marker


def main():
    if len(sys.argv) != 5:
        print("usage: client_probe.py <launcher.py> <cache root> <work dir> <source commit>", file=sys.stderr)
        return 2
    launcher_path = Path(sys.argv[1])
    cache_root = Path(sys.argv[2])
    work_dir = Path(sys.argv[3])
    source_commit = sys.argv[4]
    work_dir.mkdir(parents=True, exist_ok=True)
    module = load_launcher(launcher_path)
    os_name = module.host_os()
    env = {
        "PATH": os.environ.get("PATH", ""),
        "HOME": str(work_dir),
        "USERPROFILE": str(work_dir),
        "WS_CACHE_HOME": str(cache_root),
    }
    binary, marker = make_runtime(work_dir, source_commit)
    link = module.DaemonLink(
        binary, CURRENT_VERSION, os_name, env,
        answer_budget=2.0, start_budget=1.0,
        allow_start=True, repair_runtime=lambda: True,
    )
    hello = module.proxy_hello("mcp", ["serve", "--stdio"], link.env, link.runtime_version)
    stream = link.connect(hello, allow_start=True)
    echoed = []
    try:
        if stream.daemon_version != CURRENT_VERSION:
            raise AssertionError("daemon accept version %r, want %r" % (stream.daemon_version, CURRENT_VERSION))
        for line in (
            '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}',
            '{"jsonrpc":"2.0","id":2,"method":"tools/list"}',
        ):
            payload = (line + "\n").encode("utf-8")
            if not stream.write(payload):
                raise AssertionError("current launcher stream rejected write")
            reply = stream.read_line()
            if reply.decode("utf-8", errors="replace").strip() != line:
                raise AssertionError("echoed reply %r, want %r" % (reply, line))
            echoed.append(line)
    finally:
        stream.close()
    if link.started:
        raise AssertionError("current launcher started a daemon against a healthy endpoint")
    if marker.exists():
        raise AssertionError("current launcher executed the stub runtime")
    daemon_dir = link.daemon_dir
    if (daemon_dir / module.DAEMON_BIN_DIR_NAME).exists():
        raise AssertionError("current launcher staged its runtime against a healthy endpoint")
    result = {
        "scenario": "current-healthy-endpoint",
        "launcher_version": CURRENT_VERSION,
        "daemon_version": stream.daemon_version,
        "connected": True,
        "echoed": echoed,
        "started": link.started,
        "daemon_dir": str(daemon_dir),
    }
    print(json.dumps(result, sort_keys=True))
    return 0


if __name__ == "__main__":
    try:
        raise SystemExit(main())
    except Exception as exc:
        print("client_probe: FAIL: %s" % exc, file=sys.stderr)
        raise SystemExit(1)
