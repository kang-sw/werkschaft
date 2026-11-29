"""Tests for scripts/dev.py's frontend build step."""
import sys
import tempfile
import unittest
from pathlib import Path
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parent))
import dev  # noqa: E402


class FrontendBuildTest(unittest.TestCase):
    def test_build_compiles_frontend_before_either_go_build(self):
        for local, target in ((True, "build_local"), (False, "build_remote")):
            events = []
            with self.subTest(local=local), \
                 mock.patch.object(dev, "prune_go_cache"), \
                 mock.patch.object(dev, "build_frontend", side_effect=lambda: events.append("frontend")), \
                 mock.patch.object(dev, "remote_available", return_value=None), \
                 mock.patch.object(dev, target, side_effect=lambda *a: events.append(target)):
                dev.build(mock.Mock(), Path("scratch"), local)
            self.assertEqual(events, ["frontend", target])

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
