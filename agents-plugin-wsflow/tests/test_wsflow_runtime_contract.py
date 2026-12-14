import json
import os
import re
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path


TESTS_DIR = Path(__file__).resolve().parent
if str(TESTS_DIR) not in sys.path:
    sys.path.insert(0, str(TESTS_DIR))

from launcher_test_support import load_launcher


PLUGIN_DIR = Path(__file__).resolve().parents[1]
REPO_ROOT = PLUGIN_DIR.parent
TOOL_DIR = REPO_ROOT / "agents-plugin-tool"
SEMVER_RE = re.compile(r"^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$")
CONTRACT_RANGE_RE = re.compile(
    r"^>=(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)-dev <(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.0$"
)

HIDDEN_TOOLS = {
    "api.ask",
    "api.ask_async",
    "api.status",
    "api.result",
    "api.cancel",
    "exec.spawn",
    "exec.shell",
    "exec.locked",
    "exec.status",
    "exec.result",
    "exec.abort",
    "exec.raw.tail",
    "exec.raw.read",
    "exec.raw.grep",
}


class WsflowRuntimeContractTest(unittest.TestCase):
    def load_mcp_env(self):
        config = json.loads((PLUGIN_DIR / ".mcp.json").read_text(encoding="utf-8"))
        return config["mcpServers"]["wsflow"]["env"]

    def load_contract(self):
        return json.loads((PLUGIN_DIR / "runtime.json").read_text(encoding="utf-8"))

    def test_mcp_config_selects_agentless_wsflow_runtime(self):
        config = json.loads((PLUGIN_DIR / ".mcp.json").read_text(encoding="utf-8"))
        server = config["mcpServers"]["wsflow"]

        self.assertEqual(server["command"], "python3")
        self.assertEqual(server["cwd"], ".")
        self.assertEqual(server["args"], ["./bin/ws-mcp-launcher.py", "serve", "--stdio"])
        self.assertEqual(
            server["env"],
            {
                "WS_MCP_NO_AGENT": "1",
                "WS_MCP_NAMESPACE": "wsflow",
                "WS_MCP_SETUP_TOOL": "setup",
                "WS_MCP_CONFIG_MANIFESTS": "./config-manifest.json;./agy-config-manifest.json;./dashboard-config-manifest.json",
            },
        )

    def test_config_manifest_env_resolves_in_both_launch_configs(self):
        # .mcp.json resolves against cwd "." (the plugin root); the Claude
        # manifest names each path under ${CLAUDE_PLUGIN_ROOT}. Both list the
        # package, agy, and dashboard manifests joined by ";" (the one
        # separator valid on every platform). A path that does not resolve
        # fails nothing at runtime, so pin that every listed path is a file.
        codex = json.loads((PLUGIN_DIR / ".mcp.json").read_text(encoding="utf-8"))
        claude = json.loads((PLUGIN_DIR / ".claude-plugin" / "plugin.json").read_text(encoding="utf-8"))
        for value, prefix in (
            (codex["mcpServers"]["wsflow"]["env"]["WS_MCP_CONFIG_MANIFESTS"], "./"),
            (claude["mcpServers"]["wsflow"]["env"]["WS_MCP_CONFIG_MANIFESTS"], "${CLAUDE_PLUGIN_ROOT}/"),
        ):
            names = ["config-manifest.json", "agy-config-manifest.json", "dashboard-config-manifest.json"]
            self.assertEqual(value.split(";"), [prefix + name for name in names])
            for name in names:
                self.assertTrue((PLUGIN_DIR / name).is_file(), name)

    def test_runtime_contract_matches_agentless_capabilities(self):
        contract = self.load_contract()
        env = os.environ.copy()
        env.update(self.load_mcp_env())

        self.assertEqual(contract["runtime_capabilities"], {"match": "exact"})

        proc = subprocess.run(
            ["go", "run", "./cmd/ws-mcp", "runtime", "capabilities"],
            cwd=TOOL_DIR,
            env=env,
            text=True,
            capture_output=True,
            timeout=60,
            check=False,
        )
        self.assertEqual(proc.returncode, 0, proc.stderr)
        payload = json.loads(proc.stdout)

        self.assertEqual(set(contract["tools"]), set(payload["tools"]))
        self.assertEqual(set(contract["commands"]), set(payload["commands"]))
        self.assertFalse(HIDDEN_TOOLS & set(contract["tools"]))
        self.assertIn("config.tune", contract["commands"])
        self.assertIn("api.list", contract["tools"])
        self.assertIn("config.list", contract["tools"])
        self.assertIn("config.tune", contract["tools"])
        self.assertNotIn("prompt.render", contract["tools"])
        self.assertNotIn("prompt.render", payload["tools"])

    def test_runtime_contract_ranges_and_launcher_floor_cohere_with_plugin_version(self):
        contract = self.load_contract()
        plugin_version = contract["plugin_version"]
        match = SEMVER_RE.fullmatch(plugin_version)
        self.assertIsNotNone(match, f"invalid plugin_version {plugin_version!r}")
        major, minor, patch = (int(part) for part in match.groups())

        self.assertEqual(contract["release_tag"], f"v{plugin_version}")

        range_entries = [("required_mcp", contract["required_mcp"])]
        for section in ("tools", "commands"):
            entries = contract[section]
            self.assertIsInstance(entries, dict)
            self.assertTrue(entries, f"{section} must not be empty")
            range_entries.extend((f"{section}.{name}", value) for name, value in entries.items())

        for key, spec in range_entries:
            range_match = CONTRACT_RANGE_RE.fullmatch(spec)
            self.assertIsNotNone(range_match, f"{key} has invalid range {spec!r}")
            low_maj, low_min, _low_patch, up_maj, up_min = (
                int(part) for part in range_match.groups()
            )
            self.assertEqual(
                (low_maj, low_min),
                (major, minor),
                f"{key} lower minor {low_maj}.{low_min} != plugin minor {major}.{minor}",
            )
            self.assertEqual(
                (up_maj, up_min),
                (major, minor + 1),
                f"{key} upper bound {up_maj}.{up_min}.0 != next minor {major}.{minor + 1}.0",
            )

        launcher = load_launcher()
        self.assertEqual(launcher.version_tuple(plugin_version), (major, minor, patch))
        self.assertTrue(launcher.version_compatible(plugin_version, contract))
        self.assertTrue(launcher.version_compatible(f"{plugin_version}-dev", contract))
        self.assertTrue(
            launcher.version_compatible(
                f"{major}.{minor}.{patch + 1}-dev", contract, allow_same_minor=True
            )
        )
        self.assertFalse(
            launcher.version_compatible(
                f"{major}.{minor + 1}.0", contract, allow_same_minor=True
            )
        )
        if minor > 0:
            self.assertFalse(
                launcher.version_compatible(
                    f"{major}.{minor - 1}.0", contract, allow_same_minor=True
                )
            )

        with tempfile.TemporaryDirectory() as tmp_dir:
            daemon_dir = Path(tmp_dir)
            (daemon_dir / launcher.DAEMON_MINOR_FLOOR_FILE).write_text(
                f"{major}.{minor}\n", encoding="utf-8"
            )
            self.assertEqual(launcher.read_daemon_minor_floor(daemon_dir), (major, minor))
            launcher.check_daemon_minor_floor(daemon_dir, plugin_version)
            launcher.check_daemon_minor_floor(daemon_dir, f"{major}.{minor}.{patch + 1}-dev")
            if minor > 0:
                with self.assertRaises(launcher.DaemonNewerMinor):
                    launcher.check_daemon_minor_floor(daemon_dir, f"{major}.{minor - 1}.99")
            elif major > 0:
                with self.assertRaises(launcher.DaemonNewerMinor):
                    launcher.check_daemon_minor_floor(daemon_dir, f"{major - 1}.0.0")


if __name__ == "__main__":
    unittest.main()
