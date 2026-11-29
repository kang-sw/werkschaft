import importlib.util
import os
import tempfile
import time
import unittest
from pathlib import Path

spec = importlib.util.spec_from_file_location(
    "gcp", Path(__file__).with_name("go-build-cache-prune.py"))
gcp = importlib.util.module_from_spec(spec)
spec.loader.exec_module(gcp)

H = 3600
MB = 1024 ** 2


class PruneTest(unittest.TestCase):
    def setUp(self):
        self._tmp = tempfile.TemporaryDirectory()
        self.root = self._tmp.name
        self.now = time.time()
        self.addCleanup(self._tmp.cleanup)

    def mk(self, name, age_h, size=MB):
        path = os.path.join(self.root, name)
        os.makedirs(os.path.dirname(path), exist_ok=True)
        with open(path, "wb") as fh:
            fh.write(b"x" * size)
        t = self.now - age_h * H
        os.utime(path, (t, t))
        return path

    def run_prune(self, **kw):
        return gcp.prune(self.root, now=self.now, **kw)

    def test_protected_files_survive(self):
        keep = [self.mk(n, 100) for n in ("README", "trim.txt", gcp.STAMP)]
        self.run_prune(max_gb=0)
        for p in keep:
            self.assertTrue(os.path.exists(p))

    def test_recent_never_deleted_even_over_cap(self):
        fresh = self.mk("aa/fresh", 1, 5 * MB)
        self.run_prune(max_gb=0)
        self.assertTrue(os.path.exists(fresh))

    def test_old_deleted_first(self):
        old = self.mk("aa/old", 30)
        mid = self.mk("aa/mid", 10)
        _, _, count, _ = self.run_prune(max_gb=1)
        self.assertFalse(os.path.exists(old))
        self.assertTrue(os.path.exists(mid))
        self.assertEqual(count, 1)

    def test_cap_enforced_oldest_first(self):
        a = self.mk("a", 20, MB)
        b = self.mk("b", 10, MB)
        c = self.mk("c", 5, MB)
        cap = 2.5 * MB / gcp.GB
        before, after, count, _ = self.run_prune(max_gb=cap)
        self.assertFalse(os.path.exists(a))
        self.assertTrue(os.path.exists(b) and os.path.exists(c))
        self.assertLessEqual(after, 2.5 * MB)
        self.assertEqual(count, 1)

    def test_cooldown_skips_scan(self):
        stamp = os.path.join(self.root, gcp.STAMP)
        self.mk(gcp.STAMP, 0)
        old = self.mk("old", 30)
        self.assertTrue(gcp.within_cooldown(stamp, 6))
        self.assertEqual(gcp.main(["--cache-dir", self.root, "--cooldown-hours", "6", "--quiet"]), 0)
        self.assertTrue(os.path.exists(old))
        t = self.now - 7 * H
        os.utime(stamp, (t, t))
        gcp.main(["--cache-dir", self.root, "--cooldown-hours", "6", "--quiet"])
        self.assertFalse(os.path.exists(old))

    def test_dry_run_deletes_nothing(self):
        old = self.mk("old", 30)
        _, _, count, _ = self.run_prune(max_gb=0, dry_run=True)
        self.assertEqual(count, 1)
        self.assertTrue(os.path.exists(old))

    def test_log_file_appended_and_capped(self):
        self.mk("old", 30)
        log = os.path.join(self._tmp.name + "-logs", "p.log")
        self.addCleanup(lambda: __import__("shutil").rmtree(os.path.dirname(log), True))
        gcp.main(["--cache-dir", self.root, "--protect-hours", "3", "--log-file", log])
        self.assertIn("reclaimed", open(log).read())
        with open(log, "w") as fh:
            fh.write("y" * 600 * 1024)
        gcp.append_log(log, "last")
        self.assertLess(os.path.getsize(log), 512 * 1024)
        self.assertTrue(open(log).read().endswith("last\n"))

    def test_resolve_cache_dir_env(self):
        old = os.environ.get("GOCACHE")
        os.environ["GOCACHE"] = "/tmp/x-gocache"
        try:
            self.assertEqual(gcp.resolve_cache_dir(None), "/tmp/x-gocache")
        finally:
            if old is None:
                del os.environ["GOCACHE"]
            else:
                os.environ["GOCACHE"] = old


if __name__ == "__main__":
    unittest.main()
