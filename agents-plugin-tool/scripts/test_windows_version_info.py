"""Build-only PE stamping occurs before metadata hashes executable bytes."""
import hashlib
import json
import os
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
    def release_fixture(self, folder):
        root = Path(folder)
        tool = root / "agents-plugin-tool"
        # Copy the actual finish path and its imports, never rewrite the builder.
        files = ["scripts/build-release-assets.sh", "scripts/resolve-release-version.cjs",
                 "scripts/signpath-artifacts.cjs", "scripts/write-runtime-metadata.py",
                 "desktop/scripts/release.cjs", "desktop/scripts/release-signature.cjs",
                 "desktop/scripts/shell-revision.cjs", "desktop/scripts/package-app.cjs",
                 "desktop/scripts/windows-version-info.cjs", "desktop/scripts/verify-windows-version.cjs",
                 "cmd/ws-mcp/main.go", "internal/mcp/server.go", "internal/mcpframe/protocol.go"]
        for name in files:
            target = tool / name
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(TOOL / name, target)
        launcher = root / "agents-plugin-wsflow/bin/ws-mcp-launcher.py"
        launcher.parent.mkdir(parents=True)
        shutil.copyfile(TOOL.parent / "agents-plugin-wsflow/bin/ws-mcp-launcher.py", launcher)
        env = {key: value for key, value in os.environ.items()
               if key in ("PATH", "SystemRoot", "SYSTEMROOT", "COMSPEC", "PATHEXT")}
        for name in ("HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME", "TMPDIR", "TEMP", "TMP"):
            env[name] = str(root)
        env["NODE_PATH"] = str(DESKTOP / "node_modules")
        version = "9.8.7"
        dist = tool / "dist"
        signed = root / "signed"
        dist.mkdir()
        signed.mkdir()
        windows = ["ws-mcp-windows-amd64.exe", "ws-mcp-windows-arm64.exe"]
        for name in ["ws-mcp-darwin-arm64", "ws-mcp-darwin-amd64",
                     "ws-mcp-linux-amd64", "ws-mcp-linux-arm64", *windows]:
            binary = dist / name
            if name in windows:
                subprocess.run(["node", "-e", "const fs=require('fs');"
                                "const {NtExecutable}=require('resedit');"
                                "const bytes=Buffer.from(NtExecutable.createEmpty(false).generate());"
                                "bytes.writeUInt16LE(Number(process.argv[2]),bytes.readUInt32LE(0x3c)+4);"
                                "fs.writeFileSync(process.argv[1],bytes);",
                                str(binary), str(0xAA64 if "arm64" in name else 0x8664)], cwd=DESKTOP, env=env, check=True)
                subprocess.run(["node", str(DESKTOP / "scripts/windows-version-info.cjs"),
                                str(binary), version, "daemon"], env=env, check=True, capture_output=True)
                # An external signer mutates bytes after stamping, before hashing.
                (signed / name).write_bytes(binary.read_bytes() + b"fixture Authenticode bytes")
            else:
                binary.write_bytes(b"prepared non-Windows fixture")
        return tool, dist, signed, windows, env, version

    @unittest.skipUnless(all(shutil.which(cmd) for cmd in ("sh", "shasum", "python3")),
                         "release shell requires sh, shasum and python3")
    def test_finish_signing_hashes_returned_bytes_and_refuses_finished_dist(self):
        with tempfile.TemporaryDirectory(prefix="runtime signing ") as folder:
            tool, dist, signed, windows, env, version = self.release_fixture(folder)
            prepared = {name: (dist / name).read_bytes() for name in windows}
            command = ["sh", str(tool / "scripts/build-release-assets.sh"), version,
                       "--finish-signing", str(signed)]
            result = subprocess.run(command, cwd=tool, env=env, capture_output=True, text=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            for name in windows:
                final = (dist / name).read_bytes()
                self.assertNotEqual(final, prepared[name])
                self.assertEqual(final, (signed / name).read_bytes())
            assets = sorted(file for file in dist.iterdir() if file.name.startswith("ws-mcp-"))
            self.assertEqual(len(assets), 12)
            for binary in assets:
                if binary.name.endswith(".metadata.json"):
                    continue
                metadata = json.loads(Path(str(binary) + ".metadata.json").read_text())
                self.assertEqual(metadata["binary_sha256"], hashlib.sha256(binary.read_bytes()).hexdigest())
                self.assertEqual(metadata["version"], version)
            checksums = dict(line.split()[::-1] for line in (dist / "SHA256SUMS").read_text().splitlines())
            self.assertEqual(set(checksums), {file.name for file in assets})
            for file in assets:
                self.assertEqual(checksums[file.name], hashlib.sha256(file.read_bytes()).hexdigest())
            before = {file.name: file.read_bytes() for file in dist.iterdir()}
            repeated = subprocess.run(command, cwd=tool, env=env, capture_output=True)
            self.assertNotEqual(repeated.returncode, 0)
            self.assertEqual({file.name: file.read_bytes() for file in dist.iterdir()}, before)

    @unittest.skipUnless(all(shutil.which(cmd) for cmd in ("sh", "shasum", "python3")),
                         "release shell requires sh, shasum and python3")
    def test_finish_signing_rejects_incomplete_or_unchanged_returns_before_copy(self):
        for defect in ("missing-prepared", "missing-return", "extra-return", "empty-return", "unchanged-return"):
            with self.subTest(defect=defect), tempfile.TemporaryDirectory(prefix="runtime return ") as folder:
                tool, dist, signed, windows, env, version = self.release_fixture(folder)
                if defect == "missing-prepared":
                    (dist / "ws-mcp-linux-arm64").unlink()
                elif defect == "missing-return":
                    (signed / windows[1]).unlink()
                elif defect == "extra-return":
                    (signed / "unexpected.exe").write_bytes(b"extra")
                elif defect == "empty-return":
                    (signed / windows[1]).write_bytes(b"")
                else:
                    # The second return is unchanged: reject before copying the first.
                    shutil.copyfile(dist / windows[1], signed / windows[1])
                before = {file.name: file.read_bytes() for file in dist.iterdir()}
                result = subprocess.run(["sh", str(tool / "scripts/build-release-assets.sh"), version,
                                         "--finish-signing", str(signed)], cwd=tool, env=env, capture_output=True)
                self.assertNotEqual(result.returncode, 0, result.stdout)
                self.assertEqual({file.name: file.read_bytes() for file in dist.iterdir()}, before)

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
