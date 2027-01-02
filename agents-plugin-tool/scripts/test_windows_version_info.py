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

    @unittest.skipUnless(all(shutil.which(cmd) for cmd in ("sh", "python3")),
                         "release shell requires sh and python3")
    def test_finish_signing_hashes_returned_bytes_and_refuses_finished_dist(self):
        with tempfile.TemporaryDirectory(prefix="runtime signing ") as folder:
            tool, dist, signed, windows, env, version = self.release_fixture(folder)
            (dist / "LICENSE").write_text("license fixture\n", encoding="utf-8", newline="\n")
            (dist / "THIRD_PARTY_NOTICES.md").write_text("notices fixture\n", encoding="utf-8", newline="\n")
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
            raw_sums = (dist / "SHA256SUMS").read_bytes()
            self.assertNotIn(b"\r", raw_sums)
            lines = raw_sums.decode("utf-8").splitlines()
            for line in lines:
                self.assertRegex(line, r"^[0-9a-f]{64}  ws-mcp-\S+$")
            checksums = dict(line.split("  ", 1)[::-1] for line in lines)
            self.assertEqual(set(checksums), {file.name for file in assets})
            self.assertNotIn("LICENSE", checksums)
            self.assertNotIn("THIRD_PARTY_NOTICES.md", checksums)
            for file in assets:
                self.assertEqual(checksums[file.name], hashlib.sha256(file.read_bytes()).hexdigest())
            before = {file.name: file.read_bytes() for file in dist.iterdir()}
            repeated = subprocess.run(command, cwd=tool, env=env, capture_output=True)
            self.assertNotEqual(repeated.returncode, 0)
            self.assertEqual({file.name: file.read_bytes() for file in dist.iterdir()}, before)

    @unittest.skipUnless(os.name == "posix" and all(shutil.which(cmd) for cmd in ("sh", "python3")),
                         "POSIX PATH isolation test requires sh and python3")
    def test_finish_signing_succeeds_without_shasum(self):
        with tempfile.TemporaryDirectory(prefix="runtime no shasum ") as folder:
            tool, dist, signed, _windows, env, version = self.release_fixture(folder)
            shim_dir = Path(folder) / "bin"
            shim_dir.mkdir()
            for cmd in ("sh", "node", "python3", "cmp", "cp", "mv", "rm", "dirname", "git", "awk"):
                found = shutil.which(cmd)
                if found:
                    (shim_dir / cmd).symlink_to(found)
            env = dict(env, PATH=str(shim_dir))
            result = subprocess.run(
                ["sh", str(tool / "scripts/build-release-assets.sh"), version,
                 "--finish-signing", str(signed)],
                cwd=tool, env=env, capture_output=True, text=True,
            )
            self.assertEqual(result.returncode, 0, result.stderr)
            raw_sums = (dist / "SHA256SUMS").read_bytes()
            self.assertNotIn(b"\r", raw_sums)
            lines = raw_sums.decode("utf-8").splitlines()
            self.assertEqual(len(lines), 12)
            for line in lines:
                self.assertRegex(line, r"^[0-9a-f]{64}  ws-mcp-\S+$")

    @unittest.skipUnless(all(shutil.which(cmd) for cmd in ("sh", "python3")),
                         "release shell requires sh and python3")
    def test_finish_signing_cleans_up_temp_sums_on_failure(self):
        with tempfile.TemporaryDirectory(prefix="runtime checksum fail ") as folder:
            tool, dist, signed, windows, env, version = self.release_fixture(folder)
            prepared = {name: (dist / name).read_bytes() for name in windows}
            script = tool / "scripts/build-release-assets.sh"
            original = script.read_bytes()
            mutated = original.replace(
                b'write_sha256sums ws-mcp-* > "$tmp_sums" || exit $?',
                b'printf "partial\\n" > "$tmp_sums"; exit 1',
            )
            self.assertNotEqual(mutated, original)
            script.write_bytes(mutated)
            command = ["sh", str(script), version, "--finish-signing", str(signed)]
            failed = subprocess.run(command, cwd=tool, env=env, capture_output=True, text=True)
            self.assertNotEqual(failed.returncode, 0)
            # Confirm the run copied the signed binaries and reached checksum generation
            # rather than aborting early (e.g. on CRLF shell parsing).
            for name in windows:
                self.assertEqual((dist / name).read_bytes(), (signed / name).read_bytes())
            self.assertFalse((dist / "SHA256SUMS").exists())
            self.assertEqual(list(dist.glob(".SHA256SUMS.tmp.*")), [])
            # Restoring the unsigned prepared binaries allows a clean retry because
            # no stale SHA256SUMS marker was left behind to trigger "already finished".
            script.write_bytes(original)
            for name, raw in prepared.items():
                (dist / name).write_bytes(raw)
            retried = subprocess.run(command, cwd=tool, env=env, capture_output=True, text=True)
            self.assertEqual(retried.returncode, 0, retried.stderr)
            self.assertTrue((dist / "SHA256SUMS").exists())

    @unittest.skipUnless(os.name == "posix" and all(shutil.which(cmd) for cmd in ("sh", "python3")),
                         "POSIX fallback test requires sh and python3")
    def test_write_sha256sums_fallback_paths_match_primary(self):
        script = (TOOL / "scripts/build-release-assets.sh").read_text(encoding="utf-8")
        start = script.index("write_sha256sums() {")
        end = script.index("\n(", start)
        func_src = script[start:end]
        with tempfile.TemporaryDirectory(prefix="runtime sha fallback ") as folder:
            work = Path(folder)
            (work / "ws-mcp-a").write_bytes(b"alpha payload\n")
            (work / "ws-mcp-b").write_bytes(b"beta payload\n")

            def run_with_tools(tools):
                shim = work / f"bin-{'-'.join(tools)}"
                shim.mkdir()
                for cmd in (*tools, "awk"):
                    found = shutil.which(cmd)
                    if found:
                        (shim / cmd).symlink_to(found)
                env = {"PATH": str(shim)}
                return subprocess.run(
                    [shutil.which("sh"), "-eu", "-c", f"{func_src}\nwrite_sha256sums ws-mcp-a ws-mcp-b"],
                    cwd=work, env=env, capture_output=True, check=True,
                ).stdout

            primary = run_with_tools(["python3"])
            self.assertNotIn(b"\r", primary)
            digest_a = hashlib.sha256(b"alpha payload\n").hexdigest()
            digest_b = hashlib.sha256(b"beta payload\n").hexdigest()
            expected = f"{digest_a}  ws-mcp-a\n{digest_b}  ws-mcp-b\n".encode("utf-8")
            self.assertEqual(primary, expected)
            if shutil.which("sha256sum"):
                self.assertEqual(run_with_tools(["sha256sum"]), primary)
            if shutil.which("shasum"):
                self.assertEqual(run_with_tools(["shasum"]), primary)

            # Verify MSYS2/binary-mode "*filename" normalization and non-zero exit propagation.
            fake_bin = work / "bin-fake-sha256sum"
            fake_bin.mkdir()
            awk_path = shutil.which("awk")
            if awk_path:
                (fake_bin / "awk").symlink_to(awk_path)
            fake_sha = fake_bin / "sha256sum"
            fake_sha.write_text(
                f"#!/bin/sh\n"
                f"if [ \"${{FAIL_SHA256SUM:-0}}\" = 1 ]; then exit 42; fi\n"
                f"printf '%s *%s\\n' '{digest_a}' ws-mcp-a\n"
                f"printf '%s *%s\\n' '{digest_b}' ws-mcp-b\n",
                encoding="utf-8",
            )
            fake_sha.chmod(0o755)
            normalized = subprocess.run(
                [shutil.which("sh"), "-eu", "-c", f"{func_src}\nwrite_sha256sums ws-mcp-a ws-mcp-b"],
                cwd=work, env={"PATH": str(fake_bin)}, capture_output=True, check=True,
            ).stdout
            self.assertEqual(normalized, primary)
            failed_sha = subprocess.run(
                [shutil.which("sh"), "-eu", "-c", f"{func_src}\nwrite_sha256sums ws-mcp-a ws-mcp-b"],
                cwd=work, env={"PATH": str(fake_bin), "FAIL_SHA256SUM": "1"}, capture_output=True,
            )
            self.assertEqual(failed_sha.returncode, 42)

            # Verify missing-tool failure returns 127.
            empty_bin = work / "bin-empty"
            empty_bin.mkdir()
            missing = subprocess.run(
                [shutil.which("sh"), "-eu", "-c", f"{func_src}\nwrite_sha256sums ws-mcp-a ws-mcp-b"],
                cwd=work, env={"PATH": str(empty_bin)}, capture_output=True,
            )
            self.assertEqual(missing.returncode, 127)
            self.assertIn(b"no SHA-256 tool available", missing.stderr)

    @unittest.skipUnless(all(shutil.which(cmd) for cmd in ("sh", "python3")),
                         "release shell requires sh and python3")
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
