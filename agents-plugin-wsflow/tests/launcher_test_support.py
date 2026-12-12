"""Shared helpers for ws-mcp-launcher unit tests."""

from __future__ import annotations

from contextlib import ExitStack, contextmanager
import importlib.util
import json
from pathlib import Path
import threading
import time
import unittest
from unittest import mock


LAUNCHER_PATH = Path(__file__).resolve().parents[1] / "bin" / "ws-mcp-launcher.py"

# Capture the unpatched stdlib clock functions at import time so non-test
# background threads never enter a test's fake clock or fake sleep.
_REAL_SLEEP = time.sleep
_REAL_MONOTONIC = time.monotonic
_REAL_TIME_NS = time.time_ns


def load_launcher(name: str = "ws_mcp_launcher"):
    spec = importlib.util.spec_from_file_location(name, LAUNCHER_PATH)
    module = importlib.util.module_from_spec(spec)
    assert spec.loader is not None
    spec.loader.exec_module(module)
    return module


@contextmanager
def patch_thread_clock(time_mod, *, monotonic_fn=None, sleep_fn=None, time_ns_fn=None):
    """Patch clock helpers only on the calling test thread.

    Other threads (such as background daemon or server threads) delegate to the
    unpatched stdlib functions so they never read or advance the test clock.
    """
    test_tid = threading.get_ident()
    with ExitStack() as stack:
        if monotonic_fn is not None:
            def guarded_monotonic():
                if threading.get_ident() == test_tid:
                    return monotonic_fn()
                return _REAL_MONOTONIC()

            stack.enter_context(mock.patch.object(time_mod, "monotonic", side_effect=guarded_monotonic))
        if sleep_fn is not None:
            def guarded_sleep(seconds):
                if threading.get_ident() == test_tid:
                    return sleep_fn(seconds)
                return _REAL_SLEEP(seconds)

            stack.enter_context(mock.patch.object(time_mod, "sleep", side_effect=guarded_sleep))
        if time_ns_fn is not None:
            def guarded_time_ns():
                if threading.get_ident() == test_tid:
                    return time_ns_fn()
                return _REAL_TIME_NS()

            stack.enter_context(mock.patch.object(time_mod, "time_ns", side_effect=guarded_time_ns))
        yield


@contextmanager
def patch_thread_sleep(time_mod, sleep_fn):
    """Patch time.sleep only on the calling test thread."""
    with patch_thread_clock(time_mod, sleep_fn=sleep_fn):
        yield


class CapabilityTestCase(unittest.TestCase):
    """Shared fixture builders for runtime capability and install tests."""

    def write_local_contract(self, plugin_dir: Path, *, package_root: Path | None = None) -> dict:
        package_root = package_root or plugin_dir.parent.parent.parent.parent.parent.parent
        source_root = package_root / "devenv"
        tool_dir = source_root / "agents-plugin-tool"
        go_binary = source_root / "bin" / "go"
        (tool_dir / "cmd" / "ws-mcp").mkdir(parents=True)
        go_binary.parent.mkdir(parents=True)
        go_binary.write_text("#!/bin/sh\n", encoding="utf-8")
        go_binary.chmod(0o755)
        marker = plugin_dir / ".local-devenv-runtime"
        marker.write_text(
            json.dumps(
                {
                    "schema_version": 1,
                    "source_root": str(source_root),
                    "tool_dir": str(tool_dir),
                    "go": str(go_binary),
                }
            )
            + "\n",
            encoding="utf-8",
        )
        return {"source_root": source_root, "tool_dir": tool_dir, "go": go_binary}

    def capability_contract(self):
        return {
            "plugin_version": "0.18.1",
            "mcp_protocol": "2025-03-26",
            "tools": {"runtime.info": ">=0.18.1-dev <0.19.0"},
            "commands": {"runtime.info": ">=0.18.1-dev <0.19.0"},
        }

    def capability_payload(self):
        return {
            "version": "0.18.1",
            "source_commit": "dev",
            "mcp_protocol": "2025-03-26",
            "tools": ["runtime.info"],
            "commands": ["runtime.info"],
        }
