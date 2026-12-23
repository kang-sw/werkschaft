"""Tests for scripts/dev.py's frontend build step."""
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parent))
import dev  # noqa: E402


class FrontendBuildTest(unittest.TestCase):
    def test_build_compiles_frontend_only_for_local_builds(self):
        for local, reason, target, expected in (
            (True, None, "build_local", ["frontend", "build_local"]),
            (False, None, "build_remote", ["build_remote"]),
        ):
            events = []
            with self.subTest(local=local), \
                 mock.patch.object(dev, "prune_go_cache"), \
                 mock.patch.object(dev, "build_frontend", side_effect=lambda: events.append("frontend")), \
                 mock.patch.object(dev, "remote_available", return_value=reason), \
                 mock.patch.object(dev, target, side_effect=lambda *a: events.append(target)):
                dev.build(mock.Mock(), Path("scratch"), local)
            self.assertEqual(events, expected)

    def test_build_fails_explicitly_when_remote_unavailable_without_local_fallback(self):
        events = []
        with mock.patch.object(dev, "prune_go_cache"), \
             mock.patch.object(dev, "build_frontend", side_effect=lambda: events.append("frontend")), \
             mock.patch.object(dev, "build_local", side_effect=lambda *a: events.append("build_local")), \
             mock.patch.object(dev, "build_remote", side_effect=lambda *a: events.append("build_remote")), \
             mock.patch.object(dev, "remote_available", return_value="remote unavailable"):
            with self.assertRaisesRegex(RuntimeError, "remote build unavailable: remote unavailable.*--local"):
                dev.build(mock.Mock(), Path("scratch"), False)
        self.assertEqual(events, [])

    @unittest.skipUnless(shutil.which("bash"), "bash is required for the remote shell guard")
    def test_remote_frontend_guard_rejects_missing_and_empty_bundles(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            launcher = mock.Mock()
            launcher.host_os.return_value = "windows"
            launcher.host_arch.return_value = "amd64"
            (root / "ws-mcp.exe").write_bytes(b"fixture")
            with mock.patch.object(dev.subprocess, "run", return_value=mock.Mock(returncode=0)) as run:
                dev.build_remote(launcher, root)
            command = run.call_args.args[0][-1]
            self.assertIn("PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH", command)
            self.assertLess(command.index("node frontend/build.mjs --install"), command.index("for module"))
            self.assertLess(command.index("done &&"), command.index("scripts/generate-package-assets.py"))
            self.assertLess(command.index("scripts/generate-package-assets.py"), command.index("go build"))
            guard = command[command.index("for module"):command.index("done &&") + len("done")]
            generated = root / "internal/wsdashboard/assets/generated"
            generated.mkdir(parents=True)
            names = ("companion-stage-window.mjs", "companion-clip-v2.mjs",
                     "companion-scene-engine.mjs", "companion-scene-colosseum.mjs",
                     "companion-scene-moraine.mjs", "companion-state-machine.mjs",
                     "companion-state-machine-bridge.mjs", "ws-view.mjs", "ws-view-classic.mjs")
            for name in names:
                (generated / name).write_bytes(b"export {};")
            for name in names:
                module = generated / name
                module.unlink()
                for contents, expected in ((None, 1), (b"", 1), (b"export {};", 0)):
                    with self.subTest(module=name, contents=contents):
                        if contents is not None:
                            module.write_bytes(contents)
                        result = subprocess.run(["bash"], input=guard.encode(), cwd=root, capture_output=True)
                        self.assertEqual(result.returncode, expected, result.stderr)
                        if expected:
                            self.assertIn(b"missing or empty frontend bundle", result.stderr)
                            self.assertIn(name.encode(), result.stderr)

    def test_build_frontend_runs_node_install_build_and_fails_loudly(self):
        with mock.patch.object(dev.shutil, "which", return_value="fake-node"), \
             mock.patch.object(dev.subprocess, "run", return_value=mock.Mock(returncode=0)) as run:
            dev.build_frontend()
        self.assertEqual(run.call_args.args[0], ["fake-node", str(dev.FRONTEND_DIR / "build.mjs"), "--install"])
        with mock.patch.object(dev.shutil, "which", return_value="fake-node"), \
             mock.patch.object(dev.subprocess, "run", return_value=mock.Mock(returncode=1)):
            with self.assertRaisesRegex(RuntimeError, "frontend build exited 1"):
                dev.build_frontend()

    def test_build_frontend_without_node_warns_accurately(self):
        with tempfile.TemporaryDirectory() as tmp:
            for names, expect in (([], "no generated module is present"),
                                  (["format-bytes.mjs"], "format-bytes.mjs")):
                for name in names:
                    (Path(tmp) / name).write_text("export {};\n")
                with self.subTest(names=names), \
                     mock.patch.object(dev, "GENERATED_DIR", Path(tmp)), \
                     mock.patch.object(dev.shutil, "which", return_value=None), \
                     mock.patch.object(dev.subprocess, "run") as run, mock.patch("builtins.print") as out:
                    dev.build_frontend()
                    run.assert_not_called()
                    self.assertIn("node is not on PATH", out.call_args.args[0])
                    self.assertIn(expect, out.call_args.args[0])


if __name__ == "__main__":
    unittest.main()
