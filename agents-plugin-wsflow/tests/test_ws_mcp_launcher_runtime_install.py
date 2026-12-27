"""Local devenv markers, source fingerprinting, runtime repair, and env seam tests."""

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

from launcher_test_support import (
    LAUNCHER_PATH,
    CapabilityTestCase,
    load_launcher,
    patch_thread_sleep,
)


class RuntimeInstallAndDevenvTest(CapabilityTestCase):
    def test_runtime_binary_name_is_contract_addressed(self):
        launcher = load_launcher()

        with tempfile.TemporaryDirectory() as temp_dir:
            contract_path = Path(temp_dir) / "runtime.json"
            contract_path.write_text('{"plugin_version":"0.18.1"}\n', encoding="utf-8")
            got = launcher.runtime_binary_name({"plugin_version": "0.18.1"}, contract_path, "windows")

            self.assertTrue(got.startswith("ws-mcp-0.18.1-"))
            self.assertTrue(got.endswith(".exe"))
            self.assertIn(hashlib.sha256(contract_path.read_bytes()).hexdigest()[:12], got)

    def test_runtime_contract_waits_for_package_materialization(self):
        launcher = load_launcher()

        with tempfile.TemporaryDirectory() as temp_dir:
            contract_path = Path(temp_dir) / "runtime.json"
            sleeps = []

            def materialize_contract(_interval):
                sleeps.append(_interval)
                contract_path.write_text('{"plugin_version":"0.18.1"}\n', encoding="utf-8")

            with patch_thread_sleep(launcher.time, materialize_contract):
                got = launcher.read_runtime_contract(contract_path)

            self.assertEqual(got["plugin_version"], "0.18.1")
            self.assertEqual(sleeps, [0.05])

    def test_runtime_contract_missing_after_wait_names_package_materialization(self):
        launcher = load_launcher()

        with tempfile.TemporaryDirectory() as temp_dir:
            contract_path = Path(temp_dir) / "runtime.json"

            with self.assertRaises(SystemExit), mock.patch("sys.stderr") as stderr:
                launcher.wait_for_runtime_contract(contract_path, timeout_seconds=0.0)

            self.assertIn("plugin package not fully materialized", "".join(call.args[0] for call in stderr.write.call_args_list))

    def test_install_replace_failure_reuses_existing_compatible_runtime(self):
        # Persistent OSError (all retry attempts fail) with a compatible existing
        # binary: install_tmp_runtime should return False (reuse) without raising.
        launcher = load_launcher()

        with tempfile.TemporaryDirectory() as temp_dir:
            temp = Path(temp_dir)
            tmp = temp / "candidate"
            binary = temp / "ws-mcp-0.18.1-test"
            tmp.write_text("candidate", encoding="utf-8")
            binary.write_text("existing", encoding="utf-8")
            calls = []

            def fake_replace(source, destination):
                calls.append((source, destination))
                raise PermissionError("target is busy")

            launcher.runtime_fully_compatible = lambda got_binary, contract, runtime_dir, **kwargs: got_binary == binary

            # os and time are the shared modules, so the patches must be
            # scoped or every later test's os.replace and sleep break; the
            # sleep is disabled so the retry loop runs fast.
            with mock.patch.object(launcher.os, "replace", fake_replace), \
                 patch_thread_sleep(launcher.time, lambda _: None):
                installed = launcher.install_tmp_runtime(tmp, binary, {"plugin_version": "0.18.1"}, temp, "installed")

            self.assertFalse(installed)
            # All 5 retry attempts must have been made (_replace_attempts = 5).
            self.assertEqual(len(calls), 5)
            self.assertTrue(all(c == (tmp, binary) for c in calls))

    def test_bootstrap_or_local_devenv_marker_forces_runtime_install(self):
        launcher = load_launcher()

        with tempfile.TemporaryDirectory() as temp_dir:
            home = Path(temp_dir)
            plugin_dir = home / ".codex" / "plugins" / "cache" / "kang-sw-devenv" / "ws" / "0.29.2"
            plugin_dir.mkdir(parents=True)
            self.write_local_contract(plugin_dir, package_root=home)

            with mock.patch.object(launcher.Path, "home", return_value=home):
                self.assertTrue(launcher.local_devenv_runtime_enabled(plugin_dir, "darwin"))
                self.assertTrue(launcher.runtime_install_forced(plugin_dir, "darwin"))
                # Windows now honors a valid local-devenv marker (gate lifted in
                # 260622-feat-windows-local-devenv-autobuild).
                self.assertTrue(launcher.local_devenv_runtime_enabled(plugin_dir, "windows"))

            with mock.patch.dict(launcher.os.environ, {"WS_MCP_BOOTSTRAP_BINARY": "/tmp/ws-mcp"}, clear=False):
                self.assertTrue(launcher.runtime_install_forced(Path("/not/local/plugin"), "darwin"))

    def test_claude_plugin_snapshot_layout_is_recognized_for_local_devenv(self):
        launcher = load_launcher()

        with tempfile.TemporaryDirectory() as temp_dir:
            home = Path(temp_dir)
            # scripts/install-claude-plugin.sh directory-marketplace snapshot layout (the path Claude
            # actually runs from), NOT the cache/kang-sw-devenv/<pkg>/<ver> layout.
            plugin_dir = home / ".claude" / "plugins" / "ws-plugin" / "ws"
            plugin_dir.mkdir(parents=True)
            self.write_local_contract(plugin_dir, package_root=home)

            with mock.patch.object(launcher.Path, "home", return_value=home):
                self.assertEqual(launcher.local_devenv_cache_package(plugin_dir), "ws")
                self.assertTrue(launcher.local_devenv_runtime_enabled(plugin_dir, "darwin"))
                self.assertTrue(launcher.runtime_install_forced(plugin_dir, "darwin"))
            # A non-plugin path must not activate local repair.
            self.assertIsNone(launcher.local_devenv_cache_package(home / "somewhere" / "ws"))

    def test_plugin_running_from_its_source_checkout_honours_the_marker(self):
        launcher = load_launcher()

        with tempfile.TemporaryDirectory() as temp_dir:
            root = Path(temp_dir)
            plugin_dir = root / "devenv" / "agents-plugin-wsflow"
            plugin_dir.mkdir(parents=True)
            self.write_local_contract(plugin_dir, package_root=root)

            # No plugins/cache segment: only the marker's own source_root
            # contains the plugin.
            self.assertIsNone(launcher.local_devenv_cache_package(plugin_dir))
            self.assertTrue(launcher.local_devenv_runtime_enabled(plugin_dir, "linux"))
            self.assertTrue(launcher.runtime_install_forced(plugin_dir, "linux"))
            self.assertIsNotNone(launcher.local_devenv_source_fingerprint(plugin_dir, "linux"))
            # Windows compares the containment case-insensitively.
            shouting = Path(str(plugin_dir).upper())
            with mock.patch.object(launcher.Path, "resolve", lambda self, strict=False: self):
                self.assertTrue(launcher.path_within(shouting, root / "devenv", case_insensitive=True))
                self.assertFalse(launcher.path_within(shouting, root / "devenv", case_insensitive=False))

            # A marker whose source_root does not contain the plugin is stale
            # unless the plugin sits in a per-user plugin tree.
            elsewhere = root / "elsewhere" / "agents-plugin-wsflow"
            elsewhere.mkdir(parents=True)
            (elsewhere / ".local-devenv-runtime").write_text(
                (plugin_dir / ".local-devenv-runtime").read_text(encoding="utf-8"), encoding="utf-8"
            )
            self.assertFalse(launcher.local_devenv_runtime_enabled(elsewhere, "linux"))
            # A sibling that only shares a name prefix is not inside it either.
            sibling = root / "devenv-other" / "agents-plugin-wsflow"
            sibling.mkdir(parents=True)
            (sibling / ".local-devenv-runtime").write_text(
                (plugin_dir / ".local-devenv-runtime").read_text(encoding="utf-8"), encoding="utf-8"
            )
            self.assertFalse(launcher.local_devenv_runtime_enabled(sibling, "linux"))

    def test_a_marker_with_a_utf8_bom_is_honoured(self):
        # Windows PowerShell 5.1 `Set-Content -Encoding utf8` writes a BOM.
        launcher = load_launcher()

        with tempfile.TemporaryDirectory() as temp_dir:
            root = Path(temp_dir)
            plugin_dir = root / "devenv" / "agents-plugin"
            plugin_dir.mkdir(parents=True)
            self.write_local_contract(plugin_dir, package_root=root)
            marker = plugin_dir / ".local-devenv-runtime"
            marker.write_bytes(b"\xef\xbb\xbf" + marker.read_bytes())
            self.assertIsNotNone(launcher.read_local_devenv_contract(plugin_dir, "linux"))
            self.assertTrue(launcher.local_devenv_runtime_enabled(plugin_dir, "linux"))

    def test_metadata_temp_name_does_not_nest_the_binary_name(self):
        # A staged candidate's name is already unique and long; nesting it
        # again in the metadata temp name overflowed Windows MAX_PATH.
        launcher = load_launcher()

        with tempfile.TemporaryDirectory() as temp_dir:
            candidate = launcher.unique_runtime_temp_path(Path(temp_dir), "ws-mcp-0.50.0-dev-6e7cb67537e5.exe.bootstrap")
            candidate.write_bytes(b"binary")
            seen = []
            real_replace = launcher.os.replace

            def replace(src, dst):
                seen.append(Path(src).name)
                return real_replace(src, dst)

            with mock.patch.object(launcher.os, "replace", replace):
                launcher.write_runtime_metadata(candidate, {"version": "0.50.0-dev"})
            [tmp_name] = seen
            self.assertNotIn(candidate.name, tmp_name)
            self.assertLessEqual(len(tmp_name), 64)
            self.assertIsNotNone(launcher.read_runtime_metadata(candidate))

    def test_source_fingerprint_covers_embedded_assets_but_not_test_only_files(self):
        launcher = load_launcher()

        with tempfile.TemporaryDirectory() as temp_dir:
            root = Path(temp_dir)
            plugin_dir = root / "devenv" / "agents-plugin-wsflow"
            plugin_dir.mkdir(parents=True)
            contract = self.write_local_contract(plugin_dir, package_root=root)
            tool_dir = contract["tool_dir"]
            asset = tool_dir / "internal" / "dash" / "assets" / "app.js"
            asset.parent.mkdir(parents=True)
            asset.write_text("one", encoding="utf-8")
            source = tool_dir / "internal" / "dash" / "dash.go"
            source.write_text("package dash\n", encoding="utf-8")

            def fingerprint():
                value = launcher.local_devenv_source_fingerprint(plugin_dir, "linux")
                self.assertIsNotNone(value)
                return value

            def touch(path, content):
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text(content, encoding="utf-8")
                os.utime(path, ns=(1_000_000_000, 1_000_000_000 + len(content)))

            baseline = fingerprint()
            self.assertEqual(fingerprint(), baseline)

            # Ignored: test files, testdata, dist output, dot-directories.
            touch(tool_dir / "internal" / "dash" / "dash_test.go", "package dash\n")
            touch(tool_dir / "internal" / "dash" / "testdata" / "case.json", "{}")
            touch(tool_dir / "dist" / "ws-mcp", "binary")
            touch(tool_dir / "dist-extra" / "ws-mcp", "binary")
            touch(tool_dir / ".cache" / "x.go", "package x\n")
            self.assertEqual(fingerprint(), baseline)
            touch(tool_dir / "internal" / "dash" / "dash_test.go", "package dash // edited\n")
            self.assertEqual(fingerprint(), baseline)

            # Ignored: the independent desktop package, including output churn.
            desktop_source = tool_dir / "desktop" / "src" / "main.rs"
            desktop_dependency = tool_dir / "desktop" / "node_modules" / "pkg" / "index.js"
            desktop_output = tool_dir / "desktop" / "target" / "debug" / "werkschaft"
            for path in (desktop_source, desktop_dependency, desktop_output):
                touch(path, "native-only")
            self.assertEqual(fingerprint(), baseline)
            for path in (desktop_dependency, desktop_output):
                touch(path, "native-only changed")
                self.assertEqual(fingerprint(), baseline)
                path.unlink()
                self.assertEqual(fingerprint(), baseline)

            # Counted: Go source/module inputs, including nested desktop names.
            changed = baseline
            for path in (source, tool_dir / "go.mod", tool_dir / "go.sum",
                         tool_dir / "internal" / "desktop" / "asset.txt"):
                touch(path, "MCP input changed")
                current = fingerprint()
                self.assertNotEqual(current, changed)
                changed = current

            # Counted: an asset-only change, and a new non-Go embed input.
            touch(asset, "two-changed")
            current = fingerprint()
            self.assertNotEqual(current, changed)
            changed = current
            touch(tool_dir / "internal" / "dash" / "assets" / "new.css", "body{}")
            self.assertNotEqual(fingerprint(), changed)

    def test_no_marker_keeps_the_release_path_for_cache_and_source_layouts(self):
        launcher = load_launcher()

        with tempfile.TemporaryDirectory() as temp_dir:
            root = Path(temp_dir)
            cache = root / ".claude" / "plugins" / "cache" / "kang-sw-devenv" / "wsflow" / "0.49.0"
            source = root / "devenv" / "agents-plugin-wsflow"
            for plugin_dir in (cache, source):
                plugin_dir.mkdir(parents=True)
                # A valid contract elsewhere must not leak in: only a marker in
                # the plugin directory opts a plugin in.
                self.assertIsNone(launcher.read_local_devenv_contract(plugin_dir, "linux"))
                self.assertFalse(launcher.local_devenv_runtime_enabled(plugin_dir, "linux"))
                self.assertFalse(launcher.runtime_install_forced(plugin_dir, "linux"))
                self.assertIsNone(launcher.local_devenv_source_fingerprint(plugin_dir, "linux"))

    def test_apply_rsrc_root_env_points_runtime_at_staged_rsrc_tree(self):
        launcher = load_launcher()

        with tempfile.TemporaryDirectory() as temp_dir:
            plugin_dir = Path(temp_dir)
            rsrc_root = plugin_dir / "rsrc"
            rsrc_root.mkdir()

            # When the rsrc tree is staged and the caller did not set the seam,
            # the launcher hands the runtime the real <plugin>/rsrc location
            # (the runtime's own <dir(exe)>/../rsrc derivation would miss it
            # because the binary lives under <plugin>/.runtime/<platform>/).
            env = {}
            launcher.apply_rsrc_root_env(plugin_dir, env)
            self.assertEqual(env["WS_RSRC_ROOT"], str(rsrc_root))

            # A caller-provided WS_RSRC_ROOT is preserved.
            env = {"WS_RSRC_ROOT": "/custom/rsrc"}
            launcher.apply_rsrc_root_env(plugin_dir, env)
            self.assertEqual(env["WS_RSRC_ROOT"], "/custom/rsrc")

            # No rsrc tree staged: leave resolution to the runtime default.
            env = {}
            launcher.apply_rsrc_root_env(plugin_dir / "nope", env)
            self.assertNotIn("WS_RSRC_ROOT", env)

    def test_apply_skills_root_env_points_runtime_at_staged_skills_tree(self):
        launcher = load_launcher()

        with tempfile.TemporaryDirectory() as temp_dir:
            plugin_dir = Path(temp_dir)
            skills_root = plugin_dir / "skills"
            skills_root.mkdir()

            # The runtime binary lives under <plugin>/.runtime/<platform>/, so
            # its executable-relative fallback would resolve to the nonexistent
            # <plugin>/.runtime/skills tree without this launcher seam.
            env = {}
            launcher.apply_skills_root_env(plugin_dir, env)
            self.assertEqual(env["WS_SKILLS_ROOT"], str(skills_root))

            # A caller-provided WS_SKILLS_ROOT is preserved.
            env = {"WS_SKILLS_ROOT": "/custom/skills"}
            launcher.apply_skills_root_env(plugin_dir, env)
            self.assertEqual(env["WS_SKILLS_ROOT"], "/custom/skills")

            # No skills tree staged: leave resolution to the runtime default.
            env = {}
            launcher.apply_skills_root_env(plugin_dir / "nope", env)
            self.assertNotIn("WS_SKILLS_ROOT", env)

    def test_main_exports_caller_context_and_returns_daemon_exit_codes_without_exec(self):
        plugin_dir = LAUNCHER_PATH.parent.parent
        for os_name, code in (("linux", 0), ("windows", 7)):
            with self.subTest(os_name=os_name):
                launcher = load_launcher()
                captured = {}
                def fake_proxy(link, argv, stdout, stderr, input_text=None):
                    captured.update(env=dict(link.env), argv=argv)
                    return code
                with tempfile.TemporaryDirectory() as runtime_dir, \
                     mock.patch.dict(os.environ, {"WS_MCP_RUNTIME_DIR": runtime_dir, "WS_MCP_HARNESS_PID": "1", "WS_MCP_LAUNCHER_DIRECT": "1"}, clear=True), \
                     mock.patch.object(launcher, "host_os", return_value=os_name), \
                     mock.patch.object(launcher, "host_arch", return_value="amd64"), \
                     mock.patch.object(launcher, "compatibility_stamp_current", return_value=True), \
                     mock.patch.object(launcher, "detect_project_root"), \
                     mock.patch.object(launcher, "proxy_cli", side_effect=fake_proxy), \
                     mock.patch.object(launcher.sys, "argv", ["launcher", "tools"]), \
                     mock.patch.object(launcher.sys, "stdout", mock.Mock(buffer=io.BytesIO())), \
                     mock.patch.object(launcher.sys, "stderr", mock.Mock(buffer=io.BytesIO())), \
                     mock.patch.multiple(launcher.subprocess, run=mock.DEFAULT, Popen=mock.DEFAULT, call=mock.DEFAULT) as children, \
                     mock.patch.object(launcher.os, "execvpe") as execute:
                    self.assertEqual(launcher.main(), code)
                    for child in children.values():
                        child.assert_not_called()
                    execute.assert_not_called()
                    self.assertFalse((Path(runtime_dir) / "last-abnormal-exit").exists())
                self.assertEqual(captured["argv"], ["tools"])
                self.assertEqual(captured["env"]["WS_MCP_HARNESS_PID"], str(os.getppid()))
                self.assertEqual(captured["env"]["WS_RSRC_ROOT"], str(plugin_dir / "rsrc"))
                self.assertEqual(captured["env"]["WS_SKILLS_ROOT"], str(plugin_dir / "skills"))
                self.assertIn("ws-mcp-launcher.py", captured["env"]["WS_MCP_CLI_NAME"])

    def test_local_devenv_build_env_recovers_home_when_absent(self):
        launcher = load_launcher()

        recovered = Path("/home/recovered")
        with mock.patch.object(launcher.Path, "home", return_value=recovered):
            with mock.patch.dict(launcher.os.environ, {}, clear=True):
                env = launcher.local_devenv_build_env("linux")
                self.assertEqual(env["HOME"], str(recovered))
                # Non-Windows must not inject Windows cache vars.
                self.assertNotIn("USERPROFILE", env)
                self.assertNotIn("LOCALAPPDATA", env)
            with mock.patch.dict(launcher.os.environ, {"HOME": "/home/real"}, clear=True):
                env = launcher.local_devenv_build_env("linux")
                self.assertEqual(env["HOME"], "/home/real")

    def test_local_devenv_build_env_recovers_windows_profile_when_absent(self):
        launcher = load_launcher()

        recovered = Path("/home/winuser")
        with mock.patch.object(launcher.Path, "home", return_value=recovered):
            with mock.patch.dict(launcher.os.environ, {}, clear=True):
                env = launcher.local_devenv_build_env("windows")
                self.assertEqual(env["USERPROFILE"], str(recovered))
                self.assertEqual(
                    env["LOCALAPPDATA"], str(recovered / "AppData" / "Local")
                )
            # Existing USERPROFILE/LOCALAPPDATA are preserved untouched.
            with mock.patch.dict(
                launcher.os.environ,
                {"USERPROFILE": "D:\\u", "LOCALAPPDATA": "D:\\u\\local"},
                clear=True,
            ):
                env = launcher.local_devenv_build_env("windows")
                self.assertEqual(env["USERPROFILE"], "D:\\u")
                self.assertEqual(env["LOCALAPPDATA"], "D:\\u\\local")

    def test_claude_cache_local_devenv_marker_forces_runtime_install(self):
        launcher = load_launcher()

        with tempfile.TemporaryDirectory() as temp_dir:
            home = Path(temp_dir)
            plugin_dir = home / ".claude" / "plugins" / "cache" / "kang-sw-devenv" / "ws" / "0.30.0"
            plugin_dir.mkdir(parents=True)
            self.write_local_contract(plugin_dir, package_root=home)

            with mock.patch.object(launcher.Path, "home", return_value=home):
                self.assertEqual(launcher.local_devenv_cache_package(plugin_dir), "ws")
                self.assertTrue(launcher.local_devenv_runtime_enabled(plugin_dir, "darwin"))
                self.assertTrue(launcher.runtime_install_forced(plugin_dir, "darwin"))
                # Windows now honors a valid local-devenv marker (gate lifted in
                # 260622-feat-windows-local-devenv-autobuild).
                self.assertTrue(launcher.local_devenv_runtime_enabled(plugin_dir, "windows"))

    def test_invalid_local_devenv_contract_falls_back_to_release_path(self):
        launcher = load_launcher()

        with tempfile.TemporaryDirectory() as temp_dir:
            home = Path(temp_dir)
            plugin_dir = home / ".codex" / "plugins" / "cache" / "kang-sw-devenv" / "ws" / "0.29.2"
            plugin_dir.mkdir(parents=True)
            (plugin_dir / ".local-devenv-runtime").write_text("", encoding="utf-8")

            with mock.patch.object(launcher.Path, "home", return_value=home):
                self.assertFalse(launcher.local_devenv_runtime_enabled(plugin_dir, "darwin"))
                self.assertFalse(launcher.runtime_install_forced(plugin_dir, "darwin"))

    def test_release_install_without_local_marker_uses_download_path(self):
        launcher = load_launcher()

        with tempfile.TemporaryDirectory() as temp_dir:
            home = Path(temp_dir)
            plugin_dir = home / ".codex" / "plugins" / "cache" / "kang-sw-devenv" / "ws" / "0.29.2"
            plugin_dir.mkdir(parents=True)
            runtime_dir = home / "runtime"
            binary = runtime_dir / "ws-mcp-0.18.1-test"
            calls = []

            def fake_download(got_binary, got_runtime_dir, got_asset, got_contract):
                calls.append((got_binary, got_runtime_dir, got_asset, got_contract))

            def forbidden_local_candidate(*args, **kwargs):
                raise AssertionError("release install without marker must not copy or build local runtime candidates")

            launcher.copy_runtime = forbidden_local_candidate
            launcher.build_local_devenv_runtime = forbidden_local_candidate
            launcher.install_downloaded_runtime = fake_download

            launcher.install_runtime(
                plugin_dir,
                runtime_dir,
                binary,
                "ws-mcp-darwin-arm64",
                {"plugin_version": "0.18.1"},
                "darwin",
                "darwin-arm64",
            )

            self.assertEqual(
                calls,
                [(binary, runtime_dir, "ws-mcp-darwin-arm64", {"plugin_version": "0.18.1"})],
            )

    def test_forced_local_runtime_does_not_fall_back_to_release_download(self):
        launcher = load_launcher()

        with tempfile.TemporaryDirectory() as temp_dir:
            temp = Path(temp_dir)
            binary = temp / "ws-mcp-0.18.1-test"

            launcher.install_local_devenv_runtime = lambda *args, **kwargs: False

            def forbidden_download(*args, **kwargs):
                raise AssertionError("forced local runtime must not fall back to release download")

            launcher.install_downloaded_runtime = forbidden_download

            with self.assertRaises(SystemExit):
                launcher.install_runtime(
                    temp,
                    temp,
                    binary,
                    "ws-mcp-darwin-arm64",
                    {"plugin_version": "0.18.1"},
                    "darwin",
                    "darwin-arm64",
                    force_local=True,
                )

    def test_forced_local_runtime_prefers_source_build_over_dist_candidate(self):
        launcher = load_launcher()

        with tempfile.TemporaryDirectory() as temp_dir:
            home = Path(temp_dir)
            plugin_dir = home / ".codex" / "plugins" / "cache" / "kang-sw-devenv" / "ws" / "0.29.2"
            plugin_dir.mkdir(parents=True)
            local_contract = self.write_local_contract(plugin_dir, package_root=home)
            runtime_dir = home / "runtime"
            binary = runtime_dir / "ws-mcp-0.18.1-test"
            asset = "ws-mcp-darwin-arm64"
            dist = local_contract["tool_dir"] / "dist"
            dist.mkdir(parents=True)
            (dist / asset).write_text("stale dist", encoding="utf-8")
            build_calls = []

            def fake_build(got_runtime_dir, got_binary, got_contract, got_local_contract, got_os_name):
                build_calls.append((got_runtime_dir, got_binary, got_contract, got_local_contract))
                return True

            def forbidden_copy(*args, **kwargs):
                raise AssertionError("forced local runtime should build source before reading dist candidates")

            launcher.build_local_devenv_runtime = fake_build
            launcher.copy_runtime = forbidden_copy

            with mock.patch.object(launcher.Path, "home", return_value=home):
                self.assertTrue(
                    launcher.install_local_devenv_runtime(
                        plugin_dir,
                        runtime_dir,
                        binary,
                        asset,
                        {"plugin_version": "0.18.1"},
                        "darwin",
                        "darwin-arm64",
                        prefer_build=True,
                    )
                )

            self.assertEqual(build_calls, [(runtime_dir, binary, {"plugin_version": "0.18.1"}, local_contract)])

    def test_local_runtime_prefers_canonical_cache_and_reads_legacy_cache_fallback(self):
        for scenario in ("both", "legacy_only", "canonical_incompatible"):
            with self.subTest(scenario=scenario), tempfile.TemporaryDirectory() as temp_dir:
                launcher = load_launcher()
                root = Path(temp_dir)
                plugin_dir = root / "devenv" / "agents-plugin-wsflow"
                plugin_dir.mkdir(parents=True)
                local_contract = self.write_local_contract(plugin_dir, package_root=root)
                runtime_dir = root / "runtime"
                binary = runtime_dir / "ws-mcp-0.18.1-test"
                platform_name = "darwin-arm64"
                canonical = plugin_dir / ".runtime" / platform_name / binary.name
                legacy = local_contract["source_root"] / "agents-plugin" / ".runtime" / platform_name / binary.name
                for candidate in (canonical, legacy):
                    candidate.parent.mkdir(parents=True)
                    candidate.write_bytes(candidate.parent.parent.parent.name.encode())
                if scenario == "legacy_only":
                    canonical.unlink()

                def compatible(candidate, *args, **kwargs):
                    return scenario != "canonical_incompatible" or candidate.read_bytes() == b"agents-plugin"

                def install(candidate, target, *args, **kwargs):
                    target.write_bytes(candidate.read_bytes())

                with mock.patch.object(launcher, "copy_runtime", wraps=launcher.copy_runtime) as copy, \
                     mock.patch.object(launcher, "runtime_fully_compatible", side_effect=compatible), \
                     mock.patch.object(launcher, "install_tmp_runtime", side_effect=install), \
                     mock.patch.object(launcher, "build_local_devenv_runtime", side_effect=AssertionError("unexpected build")):
                    self.assertTrue(launcher.install_local_devenv_runtime(
                        plugin_dir, runtime_dir, binary, "ws-mcp-darwin-arm64",
                        {"plugin_version": "0.18.1"}, "darwin", platform_name,
                    ))
                expected = [canonical] if scenario == "both" else (
                    [legacy] if scenario == "legacy_only" else [canonical, legacy]
                )
                self.assertEqual([call.args[0] for call in copy.call_args_list], expected)
                self.assertEqual(binary.read_bytes(), b"agents-plugin-wsflow" if scenario == "both" else b"agents-plugin")
                self.assertEqual(sorted(runtime_dir.iterdir()), [binary], "candidate temps must be cleaned")

    def test_local_runtime_ignores_legacy_fixed_name_source_candidate(self):
        launcher = load_launcher()

        with tempfile.TemporaryDirectory() as temp_dir:
            home = Path(temp_dir)
            plugin_dir = home / ".codex" / "plugins" / "cache" / "kang-sw-devenv" / "ws" / "0.29.2"
            plugin_dir.mkdir(parents=True)
            local_contract = self.write_local_contract(plugin_dir, package_root=home)
            runtime_dir = home / "runtime"
            binary = runtime_dir / "ws-mcp-0.18.1-test"
            asset = "ws-mcp-darwin-arm64"
            legacy = local_contract["source_root"] / "agents-plugin" / ".runtime" / "darwin-arm64" / "ws-mcp"
            legacy.parent.mkdir(parents=True)
            legacy.write_text("legacy fixed-name runtime", encoding="utf-8")
            build_calls = []

            def fake_copy(source, destination):
                if source == legacy:
                    raise AssertionError("legacy fixed-name source runtime must not be copied")
                destination.write_text("copied", encoding="utf-8")

            def fake_build(got_runtime_dir, got_binary, got_contract, got_local_contract, got_os_name):
                build_calls.append((got_runtime_dir, got_binary, got_contract, got_local_contract))
                return True

            launcher.copy_runtime = fake_copy
            launcher.build_local_devenv_runtime = fake_build
            launcher.runtime_fully_compatible = lambda *args, **kwargs: False

            with mock.patch.object(launcher.Path, "home", return_value=home):
                self.assertTrue(
                    launcher.install_local_devenv_runtime(
                        plugin_dir,
                        runtime_dir,
                        binary,
                        asset,
                        {"plugin_version": "0.18.1"},
                        "darwin",
                        "darwin-arm64",
                    )
                )

            self.assertEqual(build_calls, [(runtime_dir, binary, {"plugin_version": "0.18.1"}, local_contract)])


class LocalBuildFrontendStepTest(CapabilityTestCase):
    """build_local_devenv_runtime with the source checkout's frontend step."""

    CONTRACT = {"plugin_version": "0.18.1"}
    IDENTITY = {"version": "0.18.1", "source_commit": "fixture"}

    def setUp(self):
        self.launcher = load_launcher()
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        root = Path(tmp.name).resolve()
        self.tool_dir = root / "source-tool"
        self.tool_dir.mkdir()
        self.frontend = self.tool_dir / "frontend" / "build.mjs"
        self.runtime_dir = root / "runtime"
        self.runtime_dir.mkdir()
        self.binary = self.runtime_dir / "ws-mcp-0.18.1-test"
        self.node = str(root / "node")
        self.go = root / "go"
        self.commands = []

    def add_frontend(self):
        self.frontend.parent.mkdir()
        self.frontend.write_text("// fixture\n", encoding="utf-8")

    def seed_binary(self):
        self.binary.write_bytes(b"previous runtime")
        self.launcher.write_runtime_metadata(self.binary, dict(self.IDENTITY))

    def snapshot(self):
        return {path.name: path.read_bytes() for path in self.runtime_dir.iterdir()}

    def build(self, *, node, node_error=None):
        def run(command, **kwargs):
            self.commands.append((list(command), kwargs.get("cwd")))
            if str(self.frontend) in command:
                self.assertIs(kwargs.get("check"), True)
                self.assertEqual(kwargs.get("timeout"), self.launcher.RUNTIME_BUILD_TIMEOUT)
                self.assertEqual(kwargs.get("cwd"), self.tool_dir)
                self.assertEqual(kwargs["env"].get("PATH"), "fixture-path")
            if command[0] == node and node_error is not None:
                raise node_error
            if command[0] == str(self.go):
                Path(command[command.index("-o") + 1]).write_bytes(b"new runtime")
            return subprocess.CompletedProcess(command, 0)

        with mock.patch.dict(os.environ, {"PATH": "fixture-path"}), \
             mock.patch.object(self.launcher, "host_os", return_value="linux"), \
             mock.patch.object(self.launcher, "source_runtime_metadata", return_value=dict(self.IDENTITY)), \
             mock.patch.object(self.launcher.shutil, "which", return_value=node) as which, \
             mock.patch.object(self.launcher.subprocess, "run", side_effect=run):
            try:
                return self.launcher.build_local_devenv_runtime(
                    self.runtime_dir, self.binary, self.CONTRACT,
                    {"tool_dir": self.tool_dir, "go": self.go}, "linux",
                )
            finally:
                if self.frontend.is_file():
                    which.assert_called_once_with("node", path="fixture-path")

    def assert_build_stopped(self, *, node, node_error=None):
        self.add_frontend()
        self.seed_binary()
        before = self.snapshot()
        with self.assertRaises(self.launcher.FrontendBuildError) as raised:
            self.build(node=node, node_error=node_error)
        self.assertIsInstance(raised.exception, subprocess.SubprocessError)
        self.assertEqual(self.snapshot(), before, "existing runtime files changed or temps left behind")
        self.assertNotIn(str(self.go), [command[0] for command, _ in self.commands])
        self.assertTrue(self.commands[0][0][1].endswith("generate-package-assets.py"))
        self.assertEqual(len(self.commands), 1 if node is None else 2)
        message = str(raised.exception)
        # A temp directory may itself be non-ASCII; only the launcher's text counts.
        wording = message.replace(str(self.tool_dir), "<tool_dir>")
        wording.encode("ascii")
        for token in ("no new runtime", "unchanged"):
            self.assertIn(token, message)
        # The launcher ships downstream: no authoring-repo tooling in advice.
        self.assertNotIn("scripts/dev.py", wording)
        self.assertNotIn("rust", wording.lower())
        return message

    def assert_manual_recovery(self, message):
        for token in ("node frontend/build.mjs --install", str(self.tool_dir), "start again"):
            self.assertIn(token, message)

    def test_frontend_nonzero_exit_stops_the_build(self):
        error = subprocess.CalledProcessError(2, [self.node])
        message = self.assert_build_stopped(node=self.node, node_error=error)
        self.assertIn("exit 2", message)
        self.assertIn("above", message)
        self.assert_manual_recovery(message)

    def test_frontend_timeout_stops_the_build(self):
        error = subprocess.TimeoutExpired([self.node], 120)
        message = self.assert_build_stopped(node=self.node, node_error=error)
        self.assertIn("timed out", message)
        self.assertIn("120s", message)
        self.assertNotIn("above", message)
        self.assert_manual_recovery(message)

    def test_frontend_unstartable_node_stops_the_build(self):
        message = self.assert_build_stopped(node=self.node, node_error=OSError("permission denied"))
        self.assertIn("permission denied", message)
        self.assertIn("start again", message)
        self.assertNotIn("above", message)

    def test_frontend_missing_node_stops_the_build(self):
        message = self.assert_build_stopped(node=None)
        self.assertIn("not found on PATH", message)
        self.assertIn("start again", message)
        self.assertNotIn("above", message)

    def assert_new_runtime_installed(self):
        self.assertEqual(self.binary.read_bytes(), b"new runtime")
        metadata = self.launcher.read_runtime_metadata(self.binary)
        self.assertIsNotNone(metadata)
        self.assertEqual(metadata["version"], self.IDENTITY["version"])

    def test_frontend_success_runs_before_go_build(self):
        self.add_frontend()
        self.seed_binary()
        self.assertTrue(self.build(node=self.node))
        self.assertEqual(len(self.commands), 3)
        self.assertTrue(self.commands[0][0][1].endswith("generate-package-assets.py"))
        self.assertEqual(self.commands[1], ([self.node, str(self.frontend), "--install"], self.tool_dir))
        self.assertEqual(self.commands[2][0][:2], [str(self.go), "build"])
        self.assert_new_runtime_installed()

    def test_checkout_without_frontend_builds_without_node(self):
        self.seed_binary()
        self.assertTrue(self.build(node=None))
        self.assertEqual(len(self.commands), 2)
        self.assertEqual(self.commands[1][0][:2], [str(self.go), "build"])
        self.assert_new_runtime_installed()


if __name__ == "__main__":
    unittest.main()
