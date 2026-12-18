#!/usr/bin/env python3
"""Exercise the real frozen v0.55.11 launcher against an isolated cache root.

Usage: launcher_probe.py <frozen launcher.py> <cache root> <work dir> <scenario>
The launcher module is loaded from the extracted frozen source; no live cache
or daemon is used.
"""
import hashlib
import importlib.util
import io
import json
import os
from pathlib import Path
import sys


def load_launcher(path):
    spec = importlib.util.spec_from_file_location("frozen_ws_mcp_launcher", str(path))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def make_runtime(module, work_dir):
    binary = work_dir / "ws-mcp"
    marker = work_dir / "old-takeover-sentinel"
    payload = (
        "#!/bin/sh\n"
        "printf 'old takeover attempted\\n' > \"%s\"\n" % str(marker)
    ).encode("utf-8")
    binary.write_bytes(payload)
    try:
        binary.chmod(0o755)
    except OSError:
        pass
    digest = hashlib.sha256(payload).hexdigest()
    metadata = {
        "schema_version": 1,
        "version": "0.55.11",
        "source_commit": "d5135abab00c747c5afaf47ad0e8e805f72bb402",
        "binary_sha256": digest,
    }
    metadata_path = binary.with_name(binary.name + ".metadata.json")
    metadata_path.write_text(json.dumps(metadata), encoding="utf-8")
    return binary, marker


def main():
    if len(sys.argv) != 5:
        print("usage: launcher_probe.py <launcher.py> <cache root> <work dir> <scenario>", file=sys.stderr)
        return 2
    launcher_path = Path(sys.argv[1])
    cache_root = Path(sys.argv[2])
    work_dir = Path(sys.argv[3])
    scenario = sys.argv[4]
    work_dir.mkdir(parents=True, exist_ok=True)
    module = load_launcher(launcher_path)
    os_name = module.host_os()
    env = {
        "PATH": os.environ.get("PATH", ""),
        "HOME": str(work_dir),
        "USERPROFILE": str(work_dir),
        "WS_CACHE_HOME": str(cache_root),
    }
    binary, marker = make_runtime(module, work_dir)
    link = module.DaemonLink(
        binary, "0.55.11", os_name, env,
        answer_budget=0.2, start_budget=0.5,
        allow_start=True, repair_runtime=lambda: True,
    )
    daemon_dir = link.daemon_dir
    metadata_path = daemon_dir / "metadata.sqlite"
    metadata_before = metadata_path.read_bytes() if metadata_path.exists() else None
    endpoint_path = daemon_dir / "endpoint.json"
    endpoint_before = endpoint_path.read_bytes() if endpoint_path.exists() else None
    result = {"scenario": scenario, "daemon_dir": str(daemon_dir)}
    if scenario in ("absence", "stale-endpoint"):
        try:
            link.ensure_healthy(lifecycle_argv=["daemon-start"], allow_start=True)
            raise AssertionError("frozen launcher admitted old candidate below 0.56 floor")
        except module.DaemonNewerMinor as exc:
            message = str(exc)
            assert "requires minor 0.56 or newer" in message, message
            assert "newer minor than this plugin (0.55.11)" in message, message
            assert "update this plugin and restart this session" in message, message
            assert link.start_error_newer_minor, link.start_error
            result["refusal"] = message
    elif scenario in ("malformed", "unreadable"):
        try:
            link.ensure_healthy(lifecycle_argv=["daemon-start"], allow_start=True)
            raise AssertionError("frozen launcher admitted %s floor" % scenario)
        except module.DaemonUnavailable as exc:
            message = str(exc)
            assert "daemon-minor-floor" in message, message
            if scenario == "malformed":
                assert "malformed" in message, message
            else:
                assert "unreadable" in message, message
            result["refusal"] = message
    elif scenario == "reconnect":
        hello = module.proxy_hello("mcp", ["serve", "--stdio"], link.env, link.runtime_version)
        stdout = io.BytesIO()
        stderr = io.StringIO()
        proxy = module.McpProxy(link, hello, io.BytesIO(), stdout, stderr)
        stream = proxy.recover()
        assert stream is None, "frozen reconnect acquired a stream"
        assert proxy.newer_minor is not None and "requires minor 0.56 or newer" in proxy.newer_minor, proxy.newer_minor
        assert "update this plugin and restart this session" in stderr.getvalue(), stderr.getvalue()
        # proxy_serve is the real MCP entry path: it must fail closed with the
        # newer-minor refusal and never stage or spawn an old daemon.
        link2 = module.DaemonLink(
            binary, "0.55.11", os_name, env,
            answer_budget=0.2, start_budget=0.5,
            allow_start=True, repair_runtime=lambda: True,
        )
        out2 = io.BytesIO()
        err2 = io.StringIO()
        code = module.proxy_serve(link2, ["serve", "--stdio"], io.BytesIO(), out2, err2)
        assert code == 1, code
        assert "requires minor 0.56 or newer" in err2.getvalue(), err2.getvalue()
        result["refusal"] = proxy.newer_minor
        result["proxy_serve_stderr"] = err2.getvalue()
    elif scenario == "healthy-endpoint":
        assert endpoint_before is not None, "healthy endpoint fixture missing endpoint.json"
        hello = module.proxy_hello("mcp", ["serve", "--stdio"], link.env, link.runtime_version)
        try:
            link.connect(hello, allow_start=True)
            raise AssertionError("frozen launcher connected to a healthy 0.56 daemon")
        except module.DaemonNewerMinor as exc:
            message = str(exc)
            assert "the shared daemon is version 0.56.0" in message, message
            assert "newer minor than this plugin (0.55.11)" in message, message
            assert "update this plugin and restart this session" in message, message
            assert not link.started, "healthy-endpoint refusal marked launcher started"
            assert not link.start_error, link.start_error
            assert not link.start_error_newer_minor, "healthy endpoint refusal used starter error"
            result["refusal"] = message
    elif scenario == "positive-control":
        try:
            link.ensure_healthy(lifecycle_argv=["daemon-start"], allow_start=True)
            raise AssertionError("positive control unexpectedly found a healthy daemon")
        except module.DaemonNewerMinor as exc:
            raise AssertionError("positive control below 0.56 floor was refused: %s" % exc)
        except module.DaemonUnavailable:
            pass
        assert link.started, "positive control never reached the old starter"
        assert (daemon_dir / module.DAEMON_BIN_DIR_NAME).is_dir(), "positive control did not stage the old binary"
        result["attempted"] = True
    else:
        raise AssertionError("unknown scenario %r" % scenario)
    if scenario != "positive-control":
        assert not link.started, "frozen launcher started a daemon below the floor"
        assert not (daemon_dir / module.DAEMON_BIN_DIR_NAME).exists(), "frozen launcher staged the old binary"
        assert not marker.exists(), "frozen launcher executed the old runtime"
        metadata_after = metadata_path.read_bytes() if metadata_path.exists() else None
        assert metadata_after == metadata_before, "frozen launcher touched metadata"
        endpoint_after = endpoint_path.read_bytes() if endpoint_path.exists() else None
        assert endpoint_after == endpoint_before, "frozen launcher touched endpoint.json"
        assert not (daemon_dir / "endpoint.json").exists() or scenario in ("stale-endpoint", "healthy-endpoint")
    print(json.dumps(result, sort_keys=True))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
