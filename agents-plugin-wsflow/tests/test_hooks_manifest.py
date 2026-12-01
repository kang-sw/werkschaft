"""wsflow keeps its curated Codex package free of mailbox-wake hooks."""

import json
import unittest
from pathlib import Path


PLUGIN_ROOT = Path(__file__).resolve().parents[1]


class HooksManifestTest(unittest.TestCase):
    def test_codex_manifest_does_not_register_hooks(self):
        manifest = json.loads((PLUGIN_ROOT / ".codex-plugin" / "plugin.json").read_text(encoding="utf-8"))
        self.assertEqual(manifest["name"], "wsflow")
        self.assertNotIn("hooks", manifest)

    def test_retired_codex_stop_hook_is_not_shipped(self):
        self.assertFalse((PLUGIN_ROOT / ".codex-plugin" / "hooks.json").exists())
        self.assertFalse((PLUGIN_ROOT / "hooks.json").exists())
        claude_hooks = json.loads((PLUGIN_ROOT / "hooks" / "hooks.json").read_text(encoding="utf-8"))
        self.assertNotIn("Stop", claude_hooks["hooks"])


if __name__ == "__main__":
    unittest.main()
