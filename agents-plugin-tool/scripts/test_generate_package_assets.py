import hashlib
import importlib.util
import json
import os
import shutil
import stat
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest import mock

SCRIPT = Path(__file__).with_name('generate-package-assets.py')
REPO = SCRIPT.resolve().parents[2]


def load(path, name):
    spec = importlib.util.spec_from_file_location(name, path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


generator = load(SCRIPT, 'package_assets')


class GenerationTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.repo = Path(self.temp.name)
        self.output = self.repo / 'agents-plugin-tool/internal/wspackage/generated'
        for product, folder in generator.PACKAGES.items():
            root = self.repo / folder
            for name in generator.FILES:
                path = root / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_bytes((product + '/' + name).encode())
            for tree in generator.TREES:
                path = root / tree / 'asset.txt'
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_bytes((product + tree).encode())
        self.source = self.repo / 'agents-plugin-wsflow/rsrc/asset.txt'
        self.write_resource_manifest()

    def write_resource_manifest(self):
        root = self.repo / 'agents-plugin-wsflow/rsrc'
        payload = {'schema_version': 1, 'files': generator.resource_manifest_files(root)}
        (root / 'manifest.json').write_text(json.dumps(payload, indent=2) + '\n')

    def test_legacy_source_is_ignored_and_old_generated_assets_are_pruned(self):
        self.assertFalse((self.repo / 'agents-plugin').exists())
        expected = generator.package_files(self.repo)
        legacy = self.repo / 'agents-plugin/runtime.json'
        legacy.parent.mkdir()
        legacy.write_bytes(b'stale legacy source')
        self.assertEqual(generator.package_files(self.repo), expected)
        self.generate()
        stale = self.output / 'ws/runtime.json'
        stale.parent.mkdir()
        stale.write_bytes(b'stale embedded ws package')
        with self.assertRaisesRegex(ValueError, 'ws/runtime.json'):
            self.generate(check=True)
        self.generate()
        self.assertFalse(stale.parent.exists())
        self.assertEqual(legacy.read_bytes(), b'stale legacy source')
        self.generate(check=True)

    def test_metadata_writer_imports_retained_launcher_without_legacy_source(self):
        tool = self.repo / 'agents-plugin-tool'
        writer = tool / 'scripts/write-runtime-metadata.py'
        writer.parent.mkdir(parents=True)
        shutil.copyfile(SCRIPT.with_name(writer.name), writer)
        shutil.copyfile(REPO / 'agents-plugin-wsflow/bin/ws-mcp-launcher.py',
                        self.repo / 'agents-plugin-wsflow/bin/ws-mcp-launcher.py')
        for name, text in (
            ('cmd/ws-mcp/main.go', 'var version = "1.2.4-dev"\nvar sourceCommit = "dev"\n'),
            ('internal/mcp/server.go', 'const ProtocolVersion = "2025-03-26"\n'),
        ):
            target = tool / name
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_text(text)
        binary = self.repo / 'binary'
        binary.write_bytes(b'not executable')
        for overrides, version, commit in (([], '1.2.4-dev', 'dev'),
                (['--version', '1.2.3', '--source-commit', 'release'], '1.2.3', 'release')):
            subprocess.run([sys.executable, str(writer), str(binary), *overrides], check=True)
            metadata = json.loads(binary.with_name('binary.metadata.json').read_bytes())
            self.assertEqual(metadata['version'], version)
            self.assertEqual(metadata['source_commit'], commit)
            self.assertEqual(metadata['binary_sha256'], hashlib.sha256(binary.read_bytes()).hexdigest())
            self.assertEqual(metadata['mcp_protocol'], '2025-03-26')
        self.assertFalse((self.repo / 'agents-plugin').exists())
        self.assertFalse((self.repo / 'agents-plugin-wsflow/bin/__pycache__').exists())

    def test_manifest_assets_match_canonical_inputs(self):
        self.generate()
        for product, folder in generator.PACKAGES.items():
            for name in ('config-manifest.json', 'agy-config-manifest.json', 'dashboard-config-manifest.json'):
                self.assertEqual((self.output / product / name).read_bytes(), (self.repo / folder / name).read_bytes())

    def generate(self, check=False):
        generator.generate(self.repo, self.output, check)

    def test_missing_stale_add_delete_and_extra(self):
        with self.assertRaisesRegex(ValueError, 'missing/stale/extra'):
            self.generate(check=True)
        self.generate()
        self.generate(check=True)
        for action in ('stale', 'add', 'delete', 'extra', 'nested-placeholder', 'missing'):
            with self.subTest(action=action):
                if action == 'stale':
                    self.source.write_bytes(b'edited')
                elif action == 'add':
                    self.source.with_name('added.txt').write_bytes(b'new')
                elif action == 'delete':
                    self.source.with_name('added.txt').unlink()
                elif action == 'extra':
                    (self.output / 'extra').write_bytes(b'junk')
                elif action == 'nested-placeholder':
                    (self.output / 'wsflow/PLACEHOLDER').write_bytes(b'junk')
                else:
                    (self.output / 'wsflow/runtime.json').unlink()
                if action in ('stale', 'add', 'delete'):
                    self.write_resource_manifest()
                with self.assertRaises(ValueError):
                    self.generate(check=True)
                self.generate()
                self.generate(check=True)

    def test_package_mapping_is_generated_and_drift_checked(self):
        self.generate()
        index = self.output / generator.PLACEHOLDER
        self.assertEqual(json.loads(index.read_bytes()), generator.PACKAGES)
        inventory = json.loads((self.output / 'inventory.json').read_bytes())
        self.assertEqual(inventory['files'][generator.PLACEHOLDER], hashlib.sha256(index.read_bytes()).hexdigest())
        # Move canonical input without changing any package bytes: only the
        # generated directory mapping (and its inventory hash) should drift.
        (self.repo / 'agents-plugin-wsflow').rename(self.repo / 'relocated-workflow')
        with mock.patch.dict(generator.PACKAGES, {'wsflow': 'relocated-workflow'}):
            with self.assertRaisesRegex(ValueError, 'PLACEHOLDER'):
                self.generate(check=True)
            self.generate()
            self.generate(check=True)
            self.assertEqual(json.loads(index.read_bytes())['wsflow'], 'relocated-workflow')
            index.write_bytes(b'{}')
            with self.assertRaisesRegex(ValueError, 'PLACEHOLDER'):
                self.generate(check=True)

    def test_rsrc_manifest_drift_fails_generation_with_regeneration_hint(self):
        self.generate()
        self.source.write_bytes(b'first\r\nsecond\r\n')
        expected = hashlib.sha256(b'first\nsecond\n').hexdigest()
        with self.assertRaisesRegex(ValueError, expected):
            self.generate(check=True)
        with self.assertRaisesRegex(ValueError, 'WS_REGEN_MANIFEST=1 go test ./internal/wsrsrc'):
            self.generate()
        manifest_path = self.repo / 'agents-plugin-wsflow/rsrc/manifest.json'
        manifest = json.loads(manifest_path.read_text())
        manifest['files']['asset.txt'] = expected
        manifest_path.write_text(json.dumps(manifest, indent=2) + '\n')
        self.generate()
        self.generate(check=True)

    def test_cli_manifest_regeneration_and_strict_drift_modes(self):
        manifest = self.source.parent / 'manifest.json'
        stale = manifest.read_bytes()
        self.source.write_bytes(b'first\r\nsecond\r\n')
        self.source.with_name('z.txt').write_bytes(b'z')
        self.source.with_name('a.txt').write_bytes(b'a')
        args = [sys.executable, str(SCRIPT), '--checkout', str(self.repo),
                '--output', str(self.output)]
        for mode in ([], ['--check']):
            proc = subprocess.run(args + mode, capture_output=True)
            self.assertEqual(proc.returncode, 1, proc.stderr)
            self.assertIn(b'--regen-manifest', proc.stderr)
            self.assertEqual(manifest.read_bytes(), stale)
            self.assertFalse(self.output.exists())
        proc = subprocess.run(args + ['--regen-manifest', '--check'], capture_output=True)
        self.assertEqual(proc.returncode, 2)
        self.assertIn(b'not allowed with argument', proc.stderr)
        self.assertEqual(manifest.read_bytes(), stale)
        self.assertFalse(self.output.exists())
        subprocess.run(args + ['--regen-manifest'], check=True)
        expected = ('{\n  "schema_version": 1,\n  "files": {\n'
                    '    "a.txt": "' + hashlib.sha256(b'a').hexdigest() + '",\n'
                    '    "asset.txt": "' + hashlib.sha256(b'first\nsecond\n').hexdigest() + '",\n'
                    '    "z.txt": "' + hashlib.sha256(b'z').hexdigest() + '"\n  }\n}\n').encode()
        self.assertEqual(manifest.read_bytes(), expected)
        stamp = manifest.stat().st_mtime_ns
        subprocess.run(args + ['--regen-manifest'], check=True)
        self.assertEqual(manifest.read_bytes(), expected)
        self.assertEqual(manifest.stat().st_mtime_ns, stamp)
        subprocess.run(args + ['--check'], check=True)

    def test_manifest_regeneration_preserves_or_defaults_permissions(self):
        manifest = self.source.parent / 'manifest.json'
        for existing_mode in (0o644, 0o640, None):
            with self.subTest(existing_mode=existing_mode):
                if existing_mode is None:
                    manifest.unlink()
                    expected_mode = 0o644
                else:
                    manifest.write_bytes(b'stale')
                    manifest.chmod(existing_mode)
                    expected_mode = stat.S_IMODE(manifest.stat().st_mode)
                with mock.patch.object(generator.os, 'chmod', wraps=os.chmod) as chmod:
                    generator.regenerate_resource_manifest(self.repo)
                # On Windows chmod supports only read-only/writable bits.
                # Assert the requested policy as well as real POSIX results.
                chmod.assert_called_once()
                temporary, mode = chmod.call_args.args
                self.assertEqual(temporary.parent, manifest.parent)
                self.assertEqual(mode, expected_mode)
                self.assertFalse(temporary.exists())
                if os.name != 'nt':
                    self.assertEqual(stat.S_IMODE(manifest.stat().st_mode), expected_mode)
                generator.validate_resource_manifest(self.repo)

    def test_manifest_failed_write_preserves_original_and_cleans_temporary(self):
        manifest = self.source.parent / 'manifest.json'
        original = manifest.read_bytes()
        self.source.write_bytes(b'changed resource')
        before = set(manifest.parent.iterdir())
        create_temporary = tempfile.NamedTemporaryFile

        def failing_temporary(**kwargs):
            stream = create_temporary(**kwargs)
            write = stream.write

            def partial_write(data):
                write(data[:10])
                stream.flush()
                raise OSError('controlled mid-write failure')

            stream.write = partial_write
            return stream

        argv = [str(SCRIPT), '--checkout', str(self.repo),
                '--output', str(self.output), '--regen-manifest']
        with mock.patch.object(generator.tempfile, 'NamedTemporaryFile',
                               side_effect=failing_temporary), \
             mock.patch.object(sys, 'argv', argv), \
             mock.patch.object(sys, 'stderr') as stderr:
            self.assertEqual(generator.main(), 1)
        self.assertIn('controlled mid-write failure', str(stderr.write.call_args_list))
        self.assertEqual(manifest.read_bytes(), original)
        self.assertEqual(set(manifest.parent.iterdir()), before)
        self.assertFalse(self.output.exists())

    def test_regeneration_matches_shipped_canonical_bytes(self):
        root = self.repo / 'agents-plugin-wsflow/rsrc'
        shutil.rmtree(root)
        shutil.copytree(REPO / 'agents-plugin-wsflow/rsrc', root)
        manifest = root / 'manifest.json'
        expected = manifest.read_bytes().replace(b'\r\n', b'\n')
        manifest.write_bytes(b'stale')
        generator.regenerate_resource_manifest(self.repo)
        self.assertEqual(manifest.read_bytes(), expected)

    def test_rsrc_manifest_directory_scan_failure_is_not_ignored(self):
        self.generate()
        with mock.patch.object(os, 'scandir', side_effect=OSError('controlled denied')):
            with self.assertRaisesRegex(ValueError, 'resource directory enumeration failed: controlled denied'):
                self.generate(check=True)

    def test_deterministic_no_rewrites_selection_and_junk(self):
        junk = self.source.parent / '__pycache__'
        junk.mkdir()
        (junk / 'junk.pyc').write_bytes(b'junk')
        for name in ('.DS_Store', '.env', 'private.local.md', 'junk.pyc'):
            self.source.with_name(name).write_bytes(b'private')
        if os.name != 'nt':
            self.source.with_name('link').symlink_to(self.source)
        self.write_resource_manifest()
        self.generate()
        files = {p.relative_to(self.output).as_posix(): (p.read_bytes(), p.stat().st_mtime_ns)
                 for p in self.output.rglob('*') if p.is_file()}
        self.generate()
        self.assertEqual(files, {p.relative_to(self.output).as_posix(): (p.read_bytes(), p.stat().st_mtime_ns)
                                for p in self.output.rglob('*') if p.is_file()})
        self.assertIn('wsflow/.claude-plugin/plugin.json', files)
        self.assertFalse(any('junk' in name or 'private' in name or name.endswith('/link') or '.DS_Store' in name for name in files))
        self.assertEqual(generator.PACKAGES, {'wsflow': 'agents-plugin-wsflow'})
        self.assertFalse(any(name.startswith('ws/') for name in files))

    @unittest.skipIf(os.name == 'nt', 'symlink creation requires Windows privileges')
    def test_generated_symlink_is_not_followed(self):
        self.generate()
        victim = self.repo / 'victim'
        victim.write_bytes(b'untouched')
        asset = self.output / 'wsflow/rsrc/asset.txt'
        asset.unlink()
        asset.symlink_to(victim)
        with self.assertRaises(ValueError):
            self.generate(check=True)
        self.generate()
        self.assertFalse(asset.is_symlink())
        self.assertEqual(victim.read_bytes(), b'untouched')
        self.generate(check=True)
        extra = self.output / 'extra-link'
        extra.symlink_to(victim)
        with self.assertRaises(ValueError):
            self.generate(check=True)
        self.generate()
        self.assertFalse(extra.is_symlink())
        self.generate(check=True)

    def test_missing_canonical_file_fails(self):
        (self.repo / 'agents-plugin-wsflow/runtime.json').unlink()
        with self.assertRaisesRegex(ValueError, 'missing regular input file'):
            self.generate()

    def test_cli_check_and_inventory_do_not_write(self):
        args = [sys.executable, str(SCRIPT), '--checkout', str(self.repo), '--output', str(self.output)]
        proc = subprocess.run(args + ['--check'], capture_output=True)
        self.assertEqual(proc.returncode, 1)
        self.assertIn(b'embedded package assets missing/stale/extra', proc.stderr)
        self.assertIn(b'gitignored', proc.stderr)
        self.assertIn(b'python3 agents-plugin-tool/scripts/generate-package-assets.py', proc.stderr)
        data = subprocess.check_output(args + ['--inventory'])
        self.assertEqual(data, generator.inventory_bytes(generator.package_files(self.repo)))
        self.assertFalse(self.output.exists())
        subprocess.run(args, check=True)
        before = {p.relative_to(self.output).as_posix(): (p.read_bytes(), p.stat().st_mtime_ns)
                  for p in self.output.rglob('*') if p.is_file()}
        subprocess.run(args + ['--check'], check=True)
        self.assertEqual(subprocess.check_output(args + ['--inventory']), data)
        self.assertEqual(before, {p.relative_to(self.output).as_posix(): (p.read_bytes(), p.stat().st_mtime_ns)
                                 for p in self.output.rglob('*') if p.is_file()})

    def test_input_listing_is_stat_only_and_shared_with_package_files(self):
        with mock.patch.object(Path, 'open', side_effect=AssertionError('listing opened an input')):
            paths = generator.package_input_paths(self.repo)
        files = generator.package_files(self.repo)
        self.assertEqual(set(paths), set(files) - {generator.PLACEHOLDER})
        self.assertEqual({name: path.read_bytes() for name, path in paths.items()},
                         {name: data for name, data in files.items() if name != generator.PLACEHOLDER})
        with mock.patch.object(generator, 'package_input_paths', return_value={'wsflow/selected': self.source}) as listing:
            self.assertEqual(generator.package_files(self.repo)['wsflow/selected'], self.source.read_bytes())
        listing.assert_called_once_with(self.repo)

    def test_fingerprint_canonical_stats_only_and_ignores_generated_output(self):
        tool = self.repo / 'agents-plugin-tool'
        scripts = tool / 'scripts'
        scripts.mkdir(parents=True)
        (scripts / SCRIPT.name).write_bytes(SCRIPT.read_bytes())
        go = self.repo / 'go'
        go.write_bytes(b'fake toolchain')
        contract = {'tool_dir': tool, 'go': go}
        for folder in generator.PACKAGES.values():
            with self.subTest(launcher=folder):
                launcher = load(REPO / folder / 'bin/ws-mcp-launcher.py', 'launcher_assets')
                with mock.patch.object(launcher, 'read_local_devenv_contract', return_value=contract):
                    def fingerprint():
                        with mock.patch.object(Path, 'open', side_effect=AssertionError('fingerprint opened an input')):
                            value = launcher.local_devenv_source_fingerprint(self.repo, 'linux')
                        self.assertIsNotNone(value)
                        return value
                    before = fingerprint()
                    self.source.write_bytes(self.source.read_bytes() + b'changed before generation')
                    changed = fingerprint()
                    self.assertNotEqual(before, changed, 'size changes count before generation')
                    os.utime(self.source, ns=(1, 1))
                    self.write_resource_manifest()
                    ready = fingerprint()
                    self.assertNotEqual(changed, ready, 'mtime-only changes count')
                    self.generate()
                    self.assertEqual(ready, fingerprint(), 'generation must not change the stamp')
                    asset = self.output / 'wsflow/rsrc/asset.txt'
                    os.utime(asset, ns=(1, 1))
                    asset.write_bytes(b'stale generated bytes')
                    extra = self.output / 'extra'
                    extra.write_bytes(b'extra generated bytes')
                    asset.unlink()
                    self.assertEqual(ready, fingerprint(), 'generated edits/additions/deletions are ignored')
                    added = self.source.with_name('added.txt')
                    added.write_bytes(b'canonical addition')
                    self.assertNotEqual(ready, fingerprint(), 'canonical additions count')
                    added.unlink()
                    self.assertEqual(ready, fingerprint(), 'canonical deletions count')
                    # Metadata-only is deliberate: byte edits with identical size
                    # and restored mtime do not trigger asset content reads.
                    data = self.source.read_bytes()
                    self.source.write_bytes(b'x' * len(data))
                    os.utime(self.source, ns=(1, 1))
                    self.assertEqual(ready, fingerprint())

    def test_launcher_generates_before_build_without_running_go(self):
        launcher = load(REPO / 'agents-plugin-wsflow/bin/ws-mcp-launcher.py', 'launcher_build_assets')
        # Keep platform detection out of the mocked subprocess runner: Python
        # may invoke a Windows command when its platform cache is cold.
        host = mock.patch.object(launcher, 'host_os', return_value='linux')
        host.start()
        self.addCleanup(host.stop)
        runtime = self.repo / 'runtime'
        frontend = self.repo / 'agents-plugin-tool/frontend/build.mjs'
        frontend.parent.mkdir(parents=True)
        frontend.touch()
        events = []
        def run(argv, **kwargs):
            events.append(argv)
            return subprocess.CompletedProcess(argv, 1 if argv[1] == 'build' else 0)
        with mock.patch.object(launcher, 'source_runtime_metadata', return_value={}), \
             mock.patch.object(launcher.shutil, 'which', return_value='node'), \
             mock.patch.object(launcher.subprocess, 'run', side_effect=run):
            self.assertFalse(launcher.build_local_devenv_runtime(runtime, runtime / 'ws-mcp', {},
                {'tool_dir': self.repo / 'agents-plugin-tool', 'go': self.repo / 'go'}, 'linux'))
        self.assertEqual(len(events), 3)
        self.assertTrue(events[0][1].endswith('generate-package-assets.py'))
        self.assertEqual(events[1], ['node', str(frontend), '--install'])
        self.assertEqual(events[2][1], 'build')

        def frontend_unavailable(argv, **kwargs):
            if argv[0] == 'node':
                raise subprocess.CalledProcessError(1, argv)
            return run(argv, **kwargs)

        events.clear()
        with mock.patch.object(launcher, 'source_runtime_metadata', return_value={}), \
             mock.patch.object(launcher.shutil, 'which', return_value='node'), \
             mock.patch.object(launcher.subprocess, 'run', side_effect=frontend_unavailable):
            self.assertTrue(issubclass(launcher.FrontendBuildError, subprocess.SubprocessError))
            with self.assertRaises(launcher.FrontendBuildError):
                launcher.build_local_devenv_runtime(runtime, runtime / 'ws-mcp', {},
                    {'tool_dir': self.repo / 'agents-plugin-tool', 'go': self.repo / 'go'}, 'linux')
        # node raises before reaching the recorder: only the generator is left.
        self.assertEqual(len(events), 1)
        self.assertTrue(events[0][1].endswith('generate-package-assets.py'))
        with mock.patch.object(launcher.subprocess, 'run', side_effect=subprocess.CalledProcessError(1, 'generator')) as run:
            with self.assertRaises(subprocess.CalledProcessError):
                launcher.build_local_devenv_runtime(runtime, runtime / 'ws-mcp', {},
                    {'tool_dir': self.repo / 'agents-plugin-tool', 'go': self.repo / 'go'}, 'linux')
        self.assertEqual(run.call_count, 1, 'generation failure must prevent Go compilation')


if __name__ == '__main__':
    unittest.main()
