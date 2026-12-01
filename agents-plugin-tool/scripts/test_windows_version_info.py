"""Build-only PE stamping occurs before metadata hashes executable bytes."""
import hashlib
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

TOOL = Path(__file__).resolve().parents[1]
DESKTOP = TOOL / "desktop"


@unittest.skipUnless(shutil.which("node"), "Node is required for PE resource editing")
class WindowsVersionInfoTest(unittest.TestCase):
    def test_stamp_then_hash_and_inspect(self):
        with tempfile.TemporaryDirectory() as folder:
            binary = Path(folder) / "ws-mcp.exe"
            subprocess.run(["node", "-e", "const fs=require('fs');"
                            "const {NtExecutable}=require('resedit');"
                            "fs.writeFileSync(process.argv[1],Buffer.from(NtExecutable.createEmpty(false).generate()));",
                            str(binary)], cwd=DESKTOP, check=True)
            version = "9.8.7-canary.2"
            subprocess.run(["node", str(DESKTOP / "scripts/windows-version-info.cjs"),
                            str(binary), version, "daemon"], check=True)
            stamped = binary.read_bytes()
            subprocess.run([sys.executable, str(TOOL / "scripts/write-runtime-metadata.py"),
                            str(binary), "--version", version, "--source-commit", "fixture-commit"], check=True)
            metadata = json.loads(Path(str(binary) + ".metadata.json").read_text())
            self.assertEqual(metadata["binary_sha256"], hashlib.sha256(stamped).hexdigest())
            self.assertEqual(metadata["version"], version)
            self.assertEqual(metadata["source_commit"], "fixture-commit")
            self.assertEqual(binary.read_bytes(), stamped)
            subprocess.run(["node", str(DESKTOP / "scripts/verify-windows-version.cjs"),
                            str(binary), version, "daemon"], check=True)

    def test_generic_metadata_writer_preserves_arbitrary_exe_bytes(self):
        with tempfile.TemporaryDirectory() as folder:
            binary = Path(folder) / "fixture.exe"
            binary.write_bytes(b"metadata fixture, never executed")
            subprocess.run([sys.executable, str(TOOL / "scripts/write-runtime-metadata.py"),
                            str(binary), "--version", "9.8.7", "--source-commit", "fixture"], check=True)
            self.assertEqual(binary.read_bytes(), b"metadata fixture, never executed")


if __name__ == "__main__":
    unittest.main()
