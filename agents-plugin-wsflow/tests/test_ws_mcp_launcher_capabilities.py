import hashlib
import io
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest import mock

TESTS_DIR = Path(__file__).resolve().parent
if str(TESTS_DIR) not in sys.path:
    sys.path.insert(0, str(TESTS_DIR))

from launcher_test_support import CapabilityTestCase, load_launcher, patch_thread_clock


class RuntimeCapabilitiesCompatibilityTest(CapabilityTestCase):
    def test_main_local_source_drift_reuses_runtime_without_restamping_or_building(self):
        for state in ("stale", "unchanged", "missing", "incompatible", "bootstrap_binary", "bootstrap_url"):
            with self.subTest(state=state), tempfile.TemporaryDirectory() as temp_dir:
                launcher = load_launcher()
                root = Path(temp_dir).resolve()
                plugin = root / "devenv" / "plugin"
                plugin.mkdir(parents=True)
                self.write_local_contract(plugin, package_root=root)
                contract = self.capability_contract()
                contract_path = plugin / "runtime.json"
                contract_path.write_text(json.dumps(contract))
                runtime_dir = root / "runtime"
                runtime_dir.mkdir()
                binary = runtime_dir / launcher.runtime_binary_name(contract, contract_path, launcher.host_os())
                if state != "missing":
                    binary.write_bytes(b"selected runtime")
                    launcher.write_runtime_metadata(binary, dict(self.capability_payload(), version="0.19.0" if state == "incompatible" else "0.18.1"))
                fingerprint = launcher.local_devenv_source_fingerprint(plugin, launcher.host_os())
                self.assertIsNotNone(fingerprint, "fixture must activate local source mode")
                if state not in ("missing", "incompatible"):
                    launcher.write_compatibility_stamp(binary, contract, contract_path, runtime_dir, fingerprint if state == "unchanged" else "previous-source")
                stamp = launcher.compatibility_stamp_path(runtime_dir)
                before = stamp.read_bytes() if stamp.exists() else None
                env = {"WS_CACHE_HOME": str(root / "cache"), "WS_CONFIG_HOME": str(root / "config"), "WS_MCP_RUNTIME_DIR": str(runtime_dir)}
                if state == "bootstrap_binary":
                    env["WS_MCP_BOOTSTRAP_BINARY"] = str(root / "explicit-build")
                if state == "bootstrap_url":
                    env["WS_MCP_BOOTSTRAP_URL"] = "https://example.invalid/explicit-build"

                def install(*args, **kwargs):
                    binary.write_bytes(b"repaired runtime")
                    launcher.write_runtime_metadata(binary, self.capability_payload())

                def serve(link, *args):
                    # The proxy's authorized starter triggers deferred repair;
                    # mocking the entire proxy must not skip that boundary.
                    return 0 if link.repair_runtime() else 1

                stderr = io.StringIO()
                with mock.patch.dict(os.environ, env, clear=True), \
                     mock.patch.object(launcher, "__file__", str(plugin / "bin" / "ws-mcp-launcher.py")), \
                     mock.patch.object(launcher.sys, "argv", ["launcher", "serve", "--stdio"]), \
                     mock.patch.object(launcher.sys, "stderr", stderr), \
                     mock.patch.object(launcher, "detect_project_root"), \
                     mock.patch.object(launcher, "wait_for_rsrc_tree"), \
                     mock.patch.object(launcher.DaemonLink, "probe", return_value=(None, None)), \
                     mock.patch.object(launcher, "proxy_serve", side_effect=serve), \
                     mock.patch.object(launcher, "install_runtime", side_effect=install) as installer, \
                     mock.patch.multiple(launcher.subprocess, run=mock.DEFAULT, call=mock.DEFAULT, Popen=mock.DEFAULT) as processes:
                    self.assertEqual(launcher.main(), 0)
                for process in processes.values():
                    process.assert_not_called()
                if state in ("stale", "unchanged"):
                    installer.assert_not_called()
                    self.assertEqual(binary.read_bytes(), b"selected runtime")
                    self.assertEqual(stamp.read_bytes(), before, "reuse must not claim the current source was built")
                    self.assertEqual(stderr.getvalue().count("python3 scripts/dev.py rerun daemon"), int(state == "stale"))
                else:
                    installer.assert_called_once()
                    self.assertTrue(installer.call_args.kwargs["force_local"])
                    self.assertEqual(binary.read_bytes(), b"repaired runtime")

    def test_version_compatibility_requires_exact_plugin_patch(self):
        launcher = load_launcher()
        contract = self.capability_contract()

        self.assertTrue(launcher.version_compatible("0.18.1", contract))
        self.assertTrue(launcher.version_compatible("0.18.1-dev", contract))
        self.assertFalse(launcher.version_compatible("0.18.0", contract))
        self.assertFalse(launcher.version_compatible("0.18.2", contract))
        self.assertFalse(launcher.version_compatible("0.19.0", contract))

    def test_version_compatibility_allow_same_minor_accepts_patch_drift(self):
        launcher = load_launcher()
        contract = self.capability_contract()

        # allow_same_minor loosens the gate for the local-devenv loop, where the
        # live source version drifts ahead of the installed snapshot's contract.
        # Same (major, minor) with any patch is accepted, incl. a -dev suffix.
        self.assertTrue(launcher.version_compatible("0.18.1", contract, allow_same_minor=True))
        self.assertTrue(launcher.version_compatible("0.18.0", contract, allow_same_minor=True))
        self.assertTrue(launcher.version_compatible("0.18.9", contract, allow_same_minor=True))
        self.assertTrue(launcher.version_compatible("0.18.9-dev", contract, allow_same_minor=True))
        # A different minor or major is still rejected even with the flag: a
        # minor bump is a real contract change that needs a re-snapshot.
        self.assertFalse(launcher.version_compatible("0.19.0", contract, allow_same_minor=True))
        self.assertFalse(launcher.version_compatible("0.17.9", contract, allow_same_minor=True))
        self.assertFalse(launcher.version_compatible("1.18.1", contract, allow_same_minor=True))
        # Unparseable versions still fail closed.
        self.assertFalse(launcher.version_compatible("garbage", contract, allow_same_minor=True))

    def test_version_and_compatibility_checks_spawn_zero_ws_processes(self):
        launcher = load_launcher()
        with tempfile.TemporaryDirectory() as temp_dir:
            root = Path(temp_dir)
            binary = root / "ws-mcp"
            binary.write_bytes(b"not executable")
            contract = self.capability_contract()
            contract_path = root / "runtime.json"
            contract_path.write_text(json.dumps(contract), encoding="utf-8")
            with mock.patch.multiple(launcher.subprocess, run=mock.DEFAULT, Popen=mock.DEFAULT, call=mock.DEFAULT) as processes, \
                 mock.patch.multiple(launcher.os, execv=mock.DEFAULT, execve=mock.DEFAULT, execvpe=mock.DEFAULT) as execs:
                # Cold/no stamp must request repair, not a version/capabilities/
                # temporary serve probe (nor an inspection-only daemon start).
                self.assertFalse(launcher.runtime_fully_compatible(binary, contract, root))
                launcher.write_runtime_metadata(binary, self.capability_payload())
                self.assertTrue(launcher.runtime_fully_compatible(binary, contract, root))
                launcher.write_compatibility_stamp(binary, contract, contract_path, root)
                self.assertTrue(launcher.compatibility_stamp_current(binary, contract, contract_path, root))
                launcher.clear_compatibility_stamp(root)
                self.assertTrue(launcher.runtime_fully_compatible(binary, contract, root))
                for spy in [*processes.values(), *execs.values()]:
                    spy.assert_not_called()

    def test_invalid_metadata_capabilities_are_not_compatible(self):
        launcher = load_launcher()
        with tempfile.TemporaryDirectory() as temp_dir:
            binary = Path(temp_dir) / "ws-mcp"
            binary.write_bytes(b"runtime")
            cases = {
                "version": {"version": "0.17.9"},
                "patch_version": {"version": "0.18.0"},
                "protocol": {"mcp_protocol": "2024-11-05"},
                "tools": {"tools": []},
                "commands": {"commands": []},
            }
            for name, change in cases.items():
                with self.subTest(name=name):
                    launcher.write_runtime_metadata(binary, dict(self.capability_payload(), **change))
                    self.assertFalse(launcher.runtime_capabilities_compatible(binary, self.capability_contract()))

    def test_exact_optional_surface_inventory_rejects_extras(self):
        launcher = load_launcher()
        with tempfile.TemporaryDirectory() as temp_dir:
            binary = Path(temp_dir) / "ws-mcp"
            binary.write_bytes(b"runtime")
            contract = dict(self.capability_contract(), runtime_capabilities={"match": "exact"})
            payload = self.capability_payload()
            payload["tools"].append("unexpected.tool")
            launcher.write_runtime_metadata(binary, payload)
            self.assertFalse(launcher.runtime_fully_compatible(binary, contract, binary.parent))
            launcher.write_runtime_metadata(binary, self.capability_payload())
            identity = launcher.read_runtime_metadata(binary)
            self.assertEqual(identity["tools"], ["runtime.info"])
            self.assertEqual(identity["commands"], ["runtime.info"])
            self.assertTrue(launcher.runtime_fully_compatible(binary, contract, binary.parent))

    def test_legacy_release_identity_needs_no_new_capabilities_fields(self):
        launcher = load_launcher()
        with tempfile.TemporaryDirectory() as temp_dir:
            binary = Path(temp_dir) / "ws-mcp"
            binary.write_bytes(b"old release")
            contract = dict(self.capability_contract(), runtime_capabilities={"match": "exact"})
            # The release installer obtains this identity from a versioned
            # release and checksums, not the connecting plugin's desired version.
            launcher.write_runtime_metadata(binary, {"version": "0.18.1"})
            identity = launcher.read_runtime_metadata(binary)
            self.assertEqual(identity["version"], "0.18.1")
            self.assertIsNone(identity["tools"])
            self.assertIsNone(identity["commands"])
            self.assertTrue(launcher.runtime_fully_compatible(binary, contract, binary.parent))

    def test_stamp_binds_hash_and_actual_accepted_version(self):
        launcher = load_launcher()
        clock_ns = [0]
        with tempfile.TemporaryDirectory() as temp_dir, \
             patch_thread_clock(launcher.time, time_ns_fn=lambda: clock_ns[0]):
            root = Path(temp_dir)
            binary = root / "ws-mcp"
            binary.write_bytes(b"first")
            # Keep same-mtime rewrites inside the racy window even on slow CI.
            clock_ns[0] = binary.stat().st_mtime_ns
            contract = self.capability_contract()
            contract_path = root / "runtime.json"
            contract_path.write_text(json.dumps(contract), encoding="utf-8")
            launcher.write_runtime_metadata(binary, {"version": "0.18.9-dev"})
            launcher.write_compatibility_stamp(binary, contract, contract_path, root, "source")
            stamp = json.loads(launcher.compatibility_stamp_path(root).read_text())
            self.assertEqual(stamp["accepted_runtime_version"], "0.18.9-dev")
            self.assertEqual(stamp["binary_sha256"], launcher.sha256_file(binary))
            launcher.write_runtime_metadata(binary, {"version": "0.18.9-dev"})
            self.assertTrue(launcher.compatibility_stamp_current(binary, contract, contract_path, root, "source"))
            before = binary.stat()
            binary.write_bytes(b"other")  # Same size, same mtime, different content.
            os.utime(binary, ns=(before.st_atime_ns, before.st_mtime_ns))
            self.assertIsNone(launcher.read_runtime_metadata(binary))
            self.assertFalse(launcher.compatibility_stamp_current(binary, contract, contract_path, root, "source"))
            self.assertFalse(launcher.runtime_fully_compatible(binary, contract, root))
            # Even a producer cannot rebind an existing identity to other bytes.
            with self.assertRaises(ValueError):
                launcher.write_runtime_metadata(binary, dict(stamp, version="0.18.9-dev"))

    def test_runtime_is_hashed_once_per_process(self):
        launcher = load_launcher()
        with tempfile.TemporaryDirectory() as temp_dir:
            root = Path(temp_dir)
            binary = root / "ws-mcp"
            binary.write_bytes(b"runtime bytes")
            os.utime(binary, ns=(1_000_000_000, 1_000_000_000))  # settled: outside the racy window
            contract = self.capability_contract()
            contract_path = root / "runtime.json"
            contract_path.write_text(json.dumps(contract), encoding="utf-8")
            os.utime(contract_path, ns=(1_000_000_000, 1_000_000_000))
            launcher.write_runtime_metadata(binary, {"version": "0.18.9-dev"})
            launcher.sha256_file(contract_path)
            hashed = []
            real_sha256 = hashlib.sha256
            launcher.hashlib = mock.Mock(sha256=lambda *a: hashed.append(1) or real_sha256(*a))
            # The start path's gates: metadata, capabilities, stamp write and check.
            self.assertIsNotNone(launcher.read_runtime_metadata(binary))
            self.assertTrue(launcher.runtime_fully_compatible(binary, contract, root, allow_same_minor=True))
            launcher.write_compatibility_stamp(binary, contract, contract_path, root, "source")
            self.assertTrue(launcher.compatibility_stamp_current(binary, contract, contract_path, root, "source"))
            self.assertEqual(hashed, [], "a settled file already hashed is not hashed again")

            # A replaced file is a different file: it is hashed again, once.
            replacement = root / "ws-mcp.new"
            replacement.write_bytes(b"other bytes!!")
            os.utime(replacement, ns=(1_000_000_000, 1_000_000_000))
            os.replace(replacement, binary)
            self.assertIsNone(launcher.read_runtime_metadata(binary))
            self.assertIsNone(launcher.read_runtime_metadata(binary))
            self.assertEqual(len(hashed), 1)

    def test_metadata_alone_does_not_assert_desired_version(self):
        launcher = load_launcher()
        with tempfile.TemporaryDirectory() as temp_dir:
            binary = Path(temp_dir) / "ws-mcp"
            binary.write_bytes(b"old release")
            launcher.write_runtime_metadata(binary, {"version": "0.17.9"})
            self.assertFalse(launcher.runtime_fully_compatible(binary, self.capability_contract(), binary.parent))
            launcher.runtime_metadata_path(binary).write_text('{"schema_version":1,"version":"0.18.1"}')
            self.assertIsNone(launcher.read_runtime_metadata(binary))

    def test_bootstrap_copy_and_install_preserve_hash_bound_identity(self):
        launcher = load_launcher()
        with tempfile.TemporaryDirectory() as temp_dir:
            root = Path(temp_dir)
            source = root / "build"
            source.write_bytes(b"runtime")
            launcher.write_runtime_metadata(source, self.capability_payload())
            runtime_dir = root / "runtime"
            binary = runtime_dir / "ws-mcp"
            with mock.patch.dict(os.environ, {"WS_MCP_BOOTSTRAP_BINARY": str(source), "WS_MCP_BOOTSTRAP_URL": ""}), \
                 mock.patch.object(launcher.subprocess, "run") as run, mock.patch.object(launcher.subprocess, "Popen") as popen:
                launcher.install_runtime(root, runtime_dir, binary, "asset", self.capability_contract(), "linux", "linux-amd64")
                self.assertEqual(launcher.read_runtime_metadata(binary), launcher.read_runtime_metadata(source))
                self.assertTrue(launcher.runtime_fully_compatible(binary, self.capability_contract(), runtime_dir))
                self.assertEqual(sorted(p.name for p in runtime_dir.iterdir()), ["ws-mcp", "ws-mcp.metadata.json"])
                run.assert_not_called()
                popen.assert_not_called()

    def test_bootstrap_version_installs_and_reports_build_even_with_live_daemon(self):
        for live in (False, True):
            with self.subTest(live=live), tempfile.TemporaryDirectory() as temp_dir:
                launcher = load_launcher()
                root = Path(temp_dir)
                plugin = root / "plugin"
                plugin.mkdir()
                contract = self.capability_contract()
                contract_path = plugin / "runtime.json"
                contract_path.write_text(json.dumps(contract), encoding="utf-8")
                runtime = root / "runtime"
                runtime.mkdir()
                binary = runtime / launcher.runtime_binary_name(contract, contract_path, launcher.host_os())
                # A forced build must replace even an already compatible local copy.
                binary.write_bytes(b"previous build")
                launcher.write_runtime_metadata(binary, self.capability_payload())
                source = root / "build"
                source.write_bytes(b"new build")
                launcher.write_runtime_metadata(source, self.capability_payload())
                health = {"version": "0.18.9"} if live else None
                output = io.StringIO()
                env = {"WS_CACHE_HOME": str(root / "cache"), "WS_MCP_RUNTIME_DIR": str(runtime),
                       "WS_MCP_BOOTSTRAP_BINARY": str(source)}
                with mock.patch.dict(os.environ, env, clear=True), \
                     mock.patch.object(launcher, "__file__", str(plugin / "bin/ws-mcp-launcher.py")), \
                     mock.patch.object(launcher.sys, "argv", ["launcher", "version"]), \
                     mock.patch.object(launcher.sys, "stdout", output), \
                     mock.patch.object(launcher, "detect_project_root"), \
                     mock.patch.object(launcher.DaemonLink, "probe", return_value=(None, health)), \
                     mock.patch.object(launcher.DaemonLink, "start_daemon") as start, \
                     mock.patch.multiple(launcher.subprocess, run=mock.DEFAULT, call=mock.DEFAULT, Popen=mock.DEFAULT) as children:
                    self.assertEqual(launcher.main(), 0)
                    self.assertEqual(output.getvalue(), "0.18.1\n")
                    self.assertEqual(binary.read_bytes(), b"new build")
                    self.assertEqual(launcher.read_runtime_metadata(binary), launcher.read_runtime_metadata(source))
                    self.assertTrue(launcher.compatibility_stamp_current(binary, contract, contract_path, runtime))
                    start.assert_not_called()
                    for child in children.values():
                        child.assert_not_called()
                self.assertFalse((root / "cache/dashboard").exists())

    def test_bootstrap_without_identity_fails_without_running_binary(self):
        launcher = load_launcher()
        with tempfile.TemporaryDirectory() as temp_dir:
            root = Path(temp_dir)
            source = root / "build"
            source.write_bytes(b"runtime")
            with mock.patch.dict(os.environ, {"WS_MCP_BOOTSTRAP_BINARY": str(source), "WS_MCP_BOOTSTRAP_URL": ""}), \
                 mock.patch.object(launcher.subprocess, "run") as run:
                with self.assertRaises(SystemExit):
                    launcher.install_runtime(root, root / "runtime", root / "runtime" / "ws-mcp", "asset", self.capability_contract(), "linux", "linux-amd64")
                run.assert_not_called()
                self.assertEqual(list((root / "runtime").iterdir()), [])

    def test_local_build_identity_comes_from_source_not_desired_contract(self):
        launcher = load_launcher()
        with tempfile.TemporaryDirectory() as temp_dir:
            root = Path(temp_dir)
            tool = root / "tool"
            (tool / "cmd" / "ws-mcp").mkdir(parents=True)
            (tool / "internal" / "mcp").mkdir(parents=True)
            (tool / "cmd" / "ws-mcp" / "main.go").write_text('var version = "0.18.9-dev"\nvar sourceCommit = "source"\n')
            (tool / "internal" / "mcp" / "server.go").write_text('const ProtocolVersion = "2025-03-26"\n')
            local = {"tool_dir": tool, "go": root / "go"}
            binary = root / "ws-mcp"

            def fake_go(argv, **kwargs):
                if argv[:2] == [launcher.sys.executable, str(tool / "scripts/generate-package-assets.py")]:
                    return subprocess.CompletedProcess(argv, 0)
                self.assertEqual(argv[:3], [str(local["go"]), "build", "-o"])
                Path(argv[3]).write_bytes(b"source build")
                return subprocess.CompletedProcess(argv, 0)

            with mock.patch.object(launcher.subprocess, "run", side_effect=fake_go) as run:
                self.assertTrue(launcher.build_local_devenv_runtime(root, binary, self.capability_contract(), local, "linux"))
            self.assertEqual(run.call_count, 2)  # Asset generator, then go build; never the ws binary.
            self.assertEqual(launcher.read_runtime_metadata(binary)["version"], "0.18.9-dev")
            self.assertEqual(launcher.read_runtime_metadata(binary)["source_commit"], "source")
            self.assertEqual(sorted(p.name for p in root.iterdir()), ["tool", "ws-mcp", "ws-mcp.metadata.json"])
            # Another minor cannot be made compatible by stamping the desired contract.
            (tool / "cmd" / "ws-mcp" / "main.go").write_text('var version = "0.19.0-dev"\nvar sourceCommit = "source"\n')
            with mock.patch.object(launcher.subprocess, "run", side_effect=fake_go):
                self.assertFalse(launcher.build_local_devenv_runtime(root, binary, self.capability_contract(), local, "linux"))
            self.assertEqual(launcher.read_runtime_metadata(binary)["version"], "0.18.9-dev")

    def test_darwin_codesign_command_and_local_build_integration(self):
        launcher = load_launcher()
        sample = Path("/tmp/ws-mcp-sample")
        self.assertEqual(
            launcher.darwin_codesign_command(sample, "Local Dev Code Sign"),
            ["codesign", "--force", "-s", "Local Dev Code Sign", "-i", "dev.ws.mcp", str(sample)],
        )
        # Unset or non-darwin: completely inert, never invokes subprocess.run.
        with mock.patch.object(launcher.subprocess, "run", side_effect=AssertionError("unexpected codesign")):
            self.assertFalse(launcher.codesign_darwin_binary(sample, "darwin", {}))
            self.assertFalse(launcher.codesign_darwin_binary(sample, "darwin", {"WS_CODESIGN_IDENTITY": "   "}))
            self.assertFalse(launcher.codesign_darwin_binary(sample, "linux", {"WS_CODESIGN_IDENTITY": "DevCert"}))

        with tempfile.TemporaryDirectory() as temp_dir:
            root = Path(temp_dir)
            tool = root / "tool"
            (tool / "cmd" / "ws-mcp").mkdir(parents=True)
            (tool / "internal" / "mcp").mkdir(parents=True)
            (tool / "cmd" / "ws-mcp" / "main.go").write_text('var version = "0.18.9-dev"\nvar sourceCommit = "source"\n')
            (tool / "internal" / "mcp" / "server.go").write_text('const ProtocolVersion = "2025-03-26"\n')
            local = {"tool_dir": tool, "go": root / "go"}
            binary = root / "ws-mcp"

            # 1. WS_CODESIGN_IDENTITY unset on darwin: byte-for-byte unchanged (no codesign call).
            def fake_unsigned(argv, **kwargs):
                if argv[:2] == [launcher.sys.executable, str(tool / "scripts/generate-package-assets.py")]:
                    return subprocess.CompletedProcess(argv, 0)
                if argv[:3] == [str(local["go"]), "build", "-o"]:
                    Path(argv[3]).write_bytes(b"unsigned build")
                    return subprocess.CompletedProcess(argv, 0)
                raise AssertionError(f"unexpected subprocess call: {argv}")

            with mock.patch.dict(os.environ, {"WS_CODESIGN_IDENTITY": ""}, clear=False), \
                 mock.patch.object(launcher.subprocess, "run", side_effect=fake_unsigned) as run:
                self.assertTrue(launcher.build_local_devenv_runtime(root, binary, self.capability_contract(), local, "darwin"))
            self.assertEqual(run.call_count, 2)
            self.assertEqual(binary.read_bytes(), b"unsigned build")
            self.assertEqual(launcher.read_runtime_metadata(binary)["binary_sha256"], hashlib.sha256(b"unsigned build").hexdigest())

            # 2. WS_CODESIGN_IDENTITY set on darwin: codesign runs after go build and BEFORE metadata SHA-256.
            events = []
            def fake_signed(argv, **kwargs):
                if argv[:2] == [launcher.sys.executable, str(tool / "scripts/generate-package-assets.py")]:
                    events.append("generate")
                    return subprocess.CompletedProcess(argv, 0)
                if argv[:3] == [str(local["go"]), "build", "-o"]:
                    events.append("build")
                    Path(argv[3]).write_bytes(b"raw build")
                    return subprocess.CompletedProcess(argv, 0)
                if argv[0] == "codesign":
                    events.append(argv)
                    self.assertEqual(argv[:6], ["codesign", "--force", "-s", "DevCert-SHA1", "-i", "dev.ws.mcp"])
                    # Mutate the binary as real codesign does; metadata must hash the signed bytes.
                    Path(argv[6]).write_bytes(b"signed build bytes")
                    return subprocess.CompletedProcess(argv, 0, stdout="", stderr="")
                raise AssertionError(f"unexpected subprocess call: {argv}")

            with mock.patch.dict(os.environ, {"WS_CODESIGN_IDENTITY": "DevCert-SHA1"}, clear=False), \
                 mock.patch.object(launcher.subprocess, "run", side_effect=fake_signed):
                self.assertTrue(launcher.build_local_devenv_runtime(root, binary, self.capability_contract(), local, "darwin"))
            self.assertEqual(events[:2], ["generate", "build"])
            self.assertEqual(len(events), 3)
            self.assertEqual(binary.read_bytes(), b"signed build bytes")
            self.assertEqual(
                launcher.read_runtime_metadata(binary)["binary_sha256"],
                hashlib.sha256(b"signed build bytes").hexdigest(),
            )

            # 3. Signing failure fails the build step cleanly and never installs unsigned bytes.
            binary.unlink()
            launcher.runtime_metadata_path(binary).unlink()
            def fake_sign_fail(argv, **kwargs):
                if argv[:2] == [launcher.sys.executable, str(tool / "scripts/generate-package-assets.py")]:
                    return subprocess.CompletedProcess(argv, 0)
                if argv[:3] == [str(local["go"]), "build", "-o"]:
                    Path(argv[3]).write_bytes(b"must not install unsigned")
                    return subprocess.CompletedProcess(argv, 0)
                if argv[0] == "codesign":
                    return subprocess.CompletedProcess(argv, 1, stdout="", stderr="no identity found")
                raise AssertionError(f"unexpected subprocess call: {argv}")

            notes = []
            with mock.patch.dict(os.environ, {"WS_CODESIGN_IDENTITY": "MissingCert"}, clear=False), \
                 mock.patch.object(launcher, "note", side_effect=notes.append), \
                 mock.patch.object(launcher.subprocess, "run", side_effect=fake_sign_fail):
                self.assertFalse(launcher.build_local_devenv_runtime(root, binary, self.capability_contract(), local, "darwin"))
            self.assertFalse(binary.exists())
            self.assertFalse(launcher.runtime_metadata_path(binary).exists())
            self.assertTrue(any("codesign failed" in msg and "no identity found" in msg for msg in notes), notes)

    def test_bootstrap_url_carries_verified_metadata(self):
        launcher = load_launcher()
        with tempfile.TemporaryDirectory() as temp_dir:
            root = Path(temp_dir)
            binary = root / "ws-mcp"
            payload = b"bootstrap runtime"
            identity = dict(self.capability_payload(), schema_version=1, binary_sha256=hashlib.sha256(payload).hexdigest())

            def download(url, dest):
                if url.endswith(".metadata.json"):
                    dest.write_text(json.dumps(identity))
                else:
                    dest.write_bytes(payload)

            with mock.patch.dict(os.environ, {"WS_MCP_BOOTSTRAP_BINARY": "", "WS_MCP_BOOTSTRAP_URL": "https://example/ws-mcp"}), \
                 mock.patch.object(launcher, "download_file", side_effect=download), \
                 mock.patch.object(launcher.subprocess, "run") as run:
                launcher.install_runtime(root, root, binary, "asset", self.capability_contract(), "linux", "linux-amd64")
                self.assertEqual(launcher.read_runtime_metadata(binary), identity)
                identity["binary_sha256"] = "incorrect"
                with self.assertRaises(SystemExit):
                    launcher.install_runtime(root, root, binary, "asset", self.capability_contract(), "linux", "linux-amd64")
                run.assert_not_called()
            self.assertEqual(sorted(p.name for p in root.iterdir()), ["ws-mcp", "ws-mcp.metadata.json"])

    def test_download_repair_uses_process_unique_temp_paths(self):
        launcher = load_launcher()

        with tempfile.TemporaryDirectory() as temp_dir:
            temp = Path(temp_dir)
            binary = temp / "ws-mcp"
            asset = "ws-mcp-darwin-arm64"
            payload = b"runtime"
            expected = hashlib.sha256(payload).hexdigest()
            destinations = []

            def fake_download_file(url, destination):
                destinations.append(destination.name)
                if url.endswith(asset):
                    destination.write_bytes(payload)
                elif url.endswith("SHA256SUMS"):
                    destination.write_text(f"{expected}  {asset}\n", encoding="utf-8")
                else:
                    raise AssertionError(f"unexpected URL: {url}")

            launcher.download_file = fake_download_file
            launcher.install_downloaded_runtime(
                binary,
                temp,
                asset,
                {"release_repository": "example/repo", "release_tag": "v0.18.1"},
            )

            self.assertEqual(binary.read_bytes(), payload)
            self.assertEqual(launcher.read_runtime_metadata(binary)["version"], "0.18.1")
            # A release-tag override identifies the bytes, not the plugin's desired patch.
            with mock.patch.dict(os.environ, {"WS_MCP_RELEASE_TAG": "v0.18.0"}):
                launcher.install_downloaded_runtime(binary, temp, asset, {"plugin_version": "0.18.1", "release_repository": "example/repo"})
            self.assertEqual(launcher.read_runtime_metadata(binary)["version"], "0.18.0")
            self.assertFalse(launcher.runtime_fully_compatible(binary, self.capability_contract(), temp))
            self.assertEqual(len(destinations), 4)
            self.assertEqual(len(set(destinations)), 4)
            self.assertNotIn(f"{binary.name}.download", destinations)
            self.assertNotIn("SHA256SUMS.download", destinations)

    def test_checksum_verified_release_repairs_locked_legacy_binary_in_place(self):
        launcher = load_launcher()
        with tempfile.TemporaryDirectory() as temp_dir:
            root = Path(temp_dir)
            binary = root / "ws-mcp"
            binary.write_bytes(b"legacy release")
            digest = launcher.sha256_file(binary)
            real_replace = os.replace

            def replace(source, destination):
                self.assertNotEqual(destination, binary, "identical legacy bytes need no executable replacement")
                return real_replace(source, destination)

            def download(url, destination):
                if url.endswith("SHA256SUMS"):
                    destination.write_text(f"{digest}  asset\n")
                else:
                    destination.write_bytes(binary.read_bytes())

            contract = dict(self.capability_contract(), release_repository="example/repo", release_tag="v0.18.1")
            with mock.patch.object(launcher, "download_file", side_effect=download), \
                 mock.patch.object(launcher.os, "replace", side_effect=replace), \
                 mock.patch.object(launcher.subprocess, "run") as run:
                launcher.install_downloaded_runtime(binary, root, "asset", contract)
                self.assertTrue(launcher.runtime_fully_compatible(binary, contract, root))
                run.assert_not_called()
            self.assertEqual(launcher.read_runtime_metadata(binary)["version"], "0.18.1")
            self.assertEqual(sorted(p.name for p in root.iterdir()), ["ws-mcp", "ws-mcp.metadata.json"])

    def test_release_checksum_mismatch_never_stamps_or_installs(self):
        launcher = load_launcher()
        with tempfile.TemporaryDirectory() as temp_dir:
            root = Path(temp_dir)
            binary = root / "ws-mcp"

            def download(url, destination):
                destination.write_text("wrong-checksum  asset\n" if url.endswith("SHA256SUMS") else "wrong binary")

            with mock.patch.object(launcher, "download_file", side_effect=download), \
                 mock.patch.object(launcher.subprocess, "run") as run:
                with self.assertRaises(SystemExit):
                    launcher.install_downloaded_runtime(binary, root, "asset", {"release_repository": "example/repo", "release_tag": "v0.18.1"})
                run.assert_not_called()
            self.assertEqual(list(root.iterdir()), [])


if __name__ == "__main__":
    unittest.main()
