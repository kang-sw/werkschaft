"""Source identity contracts for old and current Go source layouts."""

from pathlib import Path
import sys
import tempfile
import unittest

TESTS_DIR = Path(__file__).resolve().parent
if str(TESTS_DIR) not in sys.path:
    sys.path.insert(0, str(TESTS_DIR))

from launcher_test_support import load_launcher


class SourceRuntimeMetadataTest(unittest.TestCase):
    def test_source_layouts(self):
        for layout in ("literal", "alias", "fallback", "literal_precedence", "missing", "malformed"):
            with self.subTest(layout=layout), tempfile.TemporaryDirectory() as tmp:
                tool = Path(tmp)
                sources = {
                    "cmd/ws-mcp/main.go": 'var version = "1.2.3-dev"\nvar sourceCommit = "dev"\n',
                    "internal/mcp/server.go": 'const ProtocolVersion = mcpframe.ProtocolVersion\n',
                }
                if layout in ("literal", "literal_precedence"):
                    sources["internal/mcp/server.go"] = 'const ProtocolVersion = "legacy-protocol"\n'
                if layout in ("alias", "fallback", "literal_precedence", "malformed"):
                    sources["internal/mcpframe/protocol.go"] = 'const ProtocolVersion = "shared-protocol"\n'
                if layout == "fallback":
                    sources["internal/mcp/server.go"] = "package mcp\n"
                if layout == "malformed":
                    sources["internal/mcpframe/protocol.go"] = "package mcpframe\n"
                for name, text in sources.items():
                    path = tool / name
                    path.parent.mkdir(parents=True, exist_ok=True)
                    path.write_text(text, encoding="utf-8")
                launcher = load_launcher()
                if layout in ("missing", "malformed"):
                    with self.assertRaisesRegex(ValueError, "cannot read runtime identity"):
                        launcher.source_runtime_metadata(tool)
                else:
                    self.assertEqual(launcher.source_runtime_metadata(tool), {
                        "version": "1.2.3-dev", "source_commit": "dev",
                        "mcp_protocol": "legacy-protocol" if layout.startswith("literal") else "shared-protocol",
                    })

    def test_real_checkout(self):
        tool = TESTS_DIR.parents[1] / "agents-plugin-tool"
        identity = load_launcher().source_runtime_metadata(tool)
        self.assertEqual(set(identity), {"version", "source_commit", "mcp_protocol"})
        for value in identity.values():
            self.assertTrue(value)
        protocol = (tool / "internal/mcpframe/protocol.go").read_text(encoding="utf-8")
        self.assertIn('const ProtocolVersion = "' + identity["mcp_protocol"] + '"', protocol)


if __name__ == "__main__":
    unittest.main()
