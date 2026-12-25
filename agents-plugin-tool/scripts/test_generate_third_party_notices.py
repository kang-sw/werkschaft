import gzip
import importlib.util
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
import zlib

SCRIPT = Path(__file__).with_name('generate-third-party-notices.py')


def load(path, name):
    spec = importlib.util.spec_from_file_location(name, path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


notices = load(SCRIPT, 'third_party_notices')

MIT = '''MIT License

Copyright (c) {year} {holder}

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software, to deal in the Software without restriction.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND.
'''

BSD3 = '''Copyright (c) 2009 The Go Authors. All rights reserved.

Redistribution and use in source and binary forms, with or without
modification, are permitted. Neither the name of Google Inc. nor the names
of its contributors may be used to endorse or promote products derived from
this software without specific prior written permission.
'''

GO_MOD = '''module example.com/ws

go 1.23.0

toolchain go1.23.12

require (
	github.com/Foo/bar v1.0.0
	example.com/local v0.0.0
)

require golang.org/x/text v0.22.0 // indirect

replace example.com/local => ./third_party/local
'''

CARGO_TOML = '''[package]
name = "werkschaft-speech"
version = "0.1.0"
rust-version = "1.95"

[dependencies]
napi = "1"

[build-dependencies]
napi-build = "1"
'''

REGISTRY_SOURCE = 'source = "registry+https://github.com/rust-lang/crates.io-index"'

VENDORED = 'agents-plugin-tool/internal/wsdashboard/assets/lucide/LICENSE'


def cargo_package(name, version, deps=(), source=True):
    lines = ['[[package]]', f'name = "{name}"', f'version = "{version}"']
    if source:
        lines.append(REGISTRY_SOURCE)
    if deps:
        lines.append('dependencies = [' + ', '.join(f'"{d}"' for d in deps) + ']')
    return '\n'.join(lines) + '\n'


class FixtureRepo(unittest.TestCase):
    """A self-contained checkout plus fake local caches for --import."""

    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        base = Path(self.temp.name)
        self.repo = base / 'repo'
        self.gomodcache = base / 'gomod'
        self.cargo_home = base / 'cargo'
        self.sysroot = base / 'sysroot'
        self.lock = {'name': 'frontend', 'lockfileVersion': 3, 'requires': True, 'packages': {
            '': {'name': 'frontend', 'devDependencies': {'esbuild': '0.1.0', 'typescript': '5.0.0'}},
            'node_modules/vega': {'version': '5.0.0', 'license': 'BSD-3-Clause',
                                  'dependencies': {'dep-a': '^2.0.0', '@types/geojson': '*'}},
            'node_modules/vega/node_modules/dep-a': {'version': '2.0.0', 'license': 'MIT'},
            'node_modules/dep-a': {'version': '1.0.0', 'license': 'MIT'},
            'node_modules/@noble/curves': {'version': '2.4.0', 'license': 'MIT',
                                           'dependencies': {'@noble/hashes': '2.4.0'}},
            'node_modules/@noble/hashes': {'version': '2.4.0', 'license': 'MIT'},
            'node_modules/@types/geojson': {'version': '7946.0.16', 'license': 'MIT', 'dev': True},
            'node_modules/esbuild': {'version': '0.1.0', 'license': 'MIT', 'dev': True},
            'node_modules/typescript': {'version': '5.0.0', 'license': 'Apache-2.0', 'dev': True},
            'node_modules/test-only': {'version': '1.0.0', 'license': 'MIT', 'dev': True},
        }}
        self.crates = [
            ('werkschaft-speech', '0.1.0', ['napi', 'napi-build'], False),
            ('napi', '1.0.0', ['napi-build', 'syn 2.0.0'], True),
            ('napi-build', '1.0.0', ['build-helper'], True),
            ('build-helper', '1.0.0', [], True),
            ('syn', '2.0.0', [], True),
            ('syn', '3.0.0', [], True),
        ]
        self.write('agents-plugin-tool/go.mod', GO_MOD)
        self.write('agents-plugin-tool/third_party/local/LICENSE', MIT.format(year=2024, holder='Local Authors'))
        self.write('agents-plugin-tool/third_party/local/PROVENANCE', 'copied from upstream\n')
        self.write('agents-plugin-tool/frontend/src/main.ts',
                   'import { parse } from "vega/build/vega.js";\n'
                   'import { ed25519 } from "@noble/curves/ed25519.js";\n'
                   'import type { Spec } from "@types/geojson";\n'
                   'import { readFile } from "node:fs";\n'
                   'import worker from "worker-source:./worker.ts";\n'
                   'import { local } from "./local.js";\n')
        self.write('agents-plugin-tool/frontend/src/main.test.ts', 'import "test-only";\n')
        self.write_lock()
        self.write('agents-plugin-tool/desktop/native/speech/Cargo.toml', CARGO_TOML)
        self.write_cargo_lock()
        self.write('agents-plugin-tool/internal/wscodeindex/THIRD_PARTY_NOTICES',
                   'THIRD_PARTY_NOTICES\n\n## authzed\n\nLicense: MIT (declared in manifest only)\n')
        self.write(VENDORED, MIT.format(year=2022, holder='Lucide Contributors'))
        pi_notices = ('Pi SDK notices\nCopyright (c) 2025 Pi Author\n\n'
                      'node_modules/@scope/one@1.2.3 MIT\nMIT text\n\n'
                      'node_modules/two@0.1.0 Apache-2.0\nApache text\n')
        self.write_gz('agents-plugin-tool/internal/wspiruntime/sdk/NOTICES.txt.gz', pi_notices)
        self.write_gz('agents-plugin-tool/internal/wspiruntime/sdk/package.json.gz',
                      json.dumps({'name': '@example/pi', 'version': '1.0.0', 'license': 'MIT'}))
        self.write('agents-plugin-tool/desktop/package.json',
                   json.dumps({'name': 'desktop', 'devDependencies': {'electron': '45.3.2'}}))
        self.write(notices.POLICY, json.dumps({
            'format': notices.POLICY_FORMAT,
            'no_license_file': {'npm:dep-a': {'texts': ['manual/MIT.txt'], 'note': 'reviewed'}},
            'vendored': [{'path': VENDORED, 'component': 'Lucide icons', 'spdx': 'ISC AND MIT',
                          'covers': 'agents-plugin-tool/internal/wsdashboard/assets/lucide/icons/'}],
        }, indent=2))
        self.write(f'{notices.NOTICES_DIR}/manual/MIT.txt', MIT.format(year='<year>', holder='<copyright holders>'))
        self.populate_caches()
        self.assertNoIssues(self.run_import())

    # ------------------------------------------------------------ helpers

    def write(self, rel, text, root=None):
        path = (root or self.repo) / rel
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(text.encode('utf-8'))
        return path

    def write_gz(self, rel, text):
        path = self.repo / rel
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(gzip.compress(text.encode('utf-8'), mtime=0))

    def write_lock(self):
        self.write(notices.FRONTEND_LOCK, json.dumps(self.lock, indent=2))

    def write_cargo_lock(self):
        body = 'version = 4\n\n' + '\n'.join(cargo_package(*crate) for crate in self.crates)
        self.write(notices.CARGO_LOCK, body)

    def go_module(self, path, version):
        escaped = notices.go_escape(path) + '@' + notices.go_escape(version)
        self.write(f'{escaped}/LICENSE', MIT.format(year=2020, holder=path), root=self.gomodcache)

    def npm_module(self, key, name, version, license_file=True):
        directory = 'agents-plugin-tool/frontend/' + key
        self.write(f'{directory}/package.json', json.dumps({'name': name, 'version': version}))
        if license_file:
            self.write(f'{directory}/LICENSE', MIT.format(year=2021, holder=name))

    def crate(self, name, version):
        directory = f'registry/src/index.crates.io-test/{name}-{version}'
        self.write(f'{directory}/Cargo.toml',
                   f'[package]\nname = "{name}"\nversion = "{version}"\nlicense = "MIT OR Apache-2.0"\n',
                   root=self.cargo_home)
        self.write(f'{directory}/LICENSE-MIT', MIT.format(year=2019, holder=name), root=self.cargo_home)

    def populate_caches(self):
        toolchain = 'golang.org/toolchain@v0.0.1-go1.23.12.linux-amd64'
        self.write(f'{toolchain}/LICENSE', BSD3, root=self.gomodcache)
        self.write(f'{toolchain}/PATENTS', 'Additional IP Rights Grant (Patents)\n', root=self.gomodcache)
        self.go_module('github.com/Foo/bar', 'v1.0.0')
        self.go_module('golang.org/x/text', 'v0.22.0')
        self.npm_module('node_modules/vega', 'vega', '5.0.0')
        self.npm_module('node_modules/vega/node_modules/dep-a', 'dep-a', '2.0.0', license_file=False)
        self.npm_module('node_modules/@noble/curves', '@noble/curves', '2.4.0')
        self.npm_module('node_modules/@noble/hashes', '@noble/hashes', '2.4.0')
        for name, version, _, source in self.crates:
            if source:
                self.crate(name, version)
        licenses = 'share/doc/rust/licenses'
        self.write(f'{licenses}/Apache-2.0.txt', 'Apache License\nVersion 2.0, January 2004\n', root=self.sysroot)
        self.write(f'{licenses}/MIT.txt', MIT.format(year='<year>', holder='<copyright holders>'), root=self.sysroot)

    def run_import(self):
        return notices.import_metadata(self.repo, gomodcache=str(self.gomodcache), goroot='',
                                       cargo_home=str(self.cargo_home), sysroot=str(self.sysroot))

    def check(self):
        return notices.generate(self.repo, check=True)

    def assertNoIssues(self, issues):
        self.assertEqual(issues.items, [])

    def assertIssue(self, issues, *fragments):
        joined = '\n'.join(issues.items)
        for fragment in fragments:
            self.assertIn(fragment, joined)

    def cli(self, *args):
        return subprocess.run([sys.executable, str(SCRIPT), '--checkout', str(self.repo), *args],
                              capture_output=True, text=True)

    def md(self):
        return (self.repo / notices.OUT_MD).read_bytes()

    def gz(self):
        return self.repo / notices.OUT_GZ


class GenerationTests(FixtureRepo):
    def test_import_bootstraps_registry_and_check_is_clean(self):
        self.assertNoIssues(self.check())
        registry = json.loads((self.repo / notices.REGISTRY).read_text(encoding='utf-8'))
        self.assertEqual([(e['name'], e['version']) for e in registry['go']],
                         [('github.com/Foo/bar', 'v1.0.0'), ('golang.org/x/text', 'v0.22.0'),
                          ('std', 'go1.23.12')])
        self.assertEqual([(e['name'], e['version']) for e in registry['npm']],
                         [('@noble/curves', '2.4.0'), ('@noble/hashes', '2.4.0'),
                          ('dep-a', '2.0.0'), ('vega', '5.0.0')])
        self.assertEqual([(e['name'], e['version']) for e in registry['cargo']],
                         [('napi', '1.0.0'), ('std', '1.95'), ('syn', '2.0.0')])
        std = registry['go'][2]
        self.assertEqual(std['spdx'], 'BSD-3-Clause')
        self.assertEqual([f['name'] for f in std['files']], ['LICENSE', 'PATENTS'])
        self.assertEqual(registry['npm'][2]['note'], 'reviewed')
        md = self.md().decode('utf-8')
        self.assertIn('DO NOT EDIT', md)
        self.assertIn(notices.REGEN_CMD, md)
        self.assertIn('### example.com/local v0.0.0', md)
        self.assertIn('agents-plugin-tool/third_party/local/PROVENANCE', md)
        self.assertIn('Electron 45.3.2', md)
        self.assertIn('| @scope/one | 1.2.3 | MIT |', md)
        self.assertIn('Copyright (c) 2025 Pi Author', md)
        self.assertIn('## authzed', md)
        for absent in ('esbuild', 'typescript', '@types/geojson', 'test-only', 'napi-build 1.0.0',
                       'build-helper', 'syn 3.0.0'):
            self.assertNotIn('### ' + absent, md)

    def test_regeneration_is_byte_deterministic_with_fixed_gzip_header(self):
        first_md, first_gz = self.md(), self.gz().read_bytes()
        (self.repo / notices.OUT_MD).unlink()
        self.gz().unlink()
        self.assertNoIssues(notices.generate(self.repo))
        self.assertEqual(self.md(), first_md)
        self.assertEqual(self.gz().read_bytes(), first_gz)
        self.assertEqual(first_gz[:10], bytes.fromhex('1f8b08000000000002ff'))
        self.assertEqual(gzip.decompress(first_gz), first_md)
        self.assertNotIn(b'\r', first_md)
        first_md.decode('utf-8')

    def test_fence_is_longer_than_any_backtick_run(self):
        self.assertEqual(notices.fence('plain'), '```')
        self.assertEqual(notices.fence('a ```` b ` c'), '`````')

    def test_go_mod_new_module_fails_naming_it(self):
        self.write('agents-plugin-tool/go.mod', GO_MOD + 'require github.com/new/mod v0.3.0\n')
        issues = self.check()
        self.assertIssue(issues, 'go: github.com/new/mod v0.3.0 has no notice metadata (new dependency?)')
        self.assertTrue(issues.needs_import)

    def test_go_mod_upgraded_module_fails_naming_it(self):
        self.write('agents-plugin-tool/go.mod', GO_MOD.replace('golang.org/x/text v0.22.0', 'golang.org/x/text v0.23.0'))
        self.assertIssue(self.check(), 'go: golang.org/x/text v0.23.0 has no notice metadata (registry has v0.22.0',
                         'go: stale registry entry golang.org/x/text v0.22.0')

    def test_go_toolchain_bump_fails_naming_std(self):
        self.write('agents-plugin-tool/go.mod', GO_MOD.replace('go1.23.12', 'go1.24.1'))
        self.assertIssue(self.check(), 'go: std go1.24.1 has no notice metadata')

    def test_new_bare_import_fails_naming_it(self):
        self.write('agents-plugin-tool/frontend/src/extra.ts', 'export { x } from "dep-a/sub.js";\n')
        self.assertIssue(self.check(), 'npm: dep-a 1.0.0 has no notice metadata (registry has 2.0.0')

    def test_unlocked_bare_import_fails_naming_it(self):
        self.write('agents-plugin-tool/frontend/src/extra.ts', 'import "left-pad";\n')
        self.assertIssue(self.check(), "npm: bare import 'left-pad' in agents-plugin-tool/frontend/src/extra.ts")

    def test_test_only_import_does_not_add_roots(self):
        self.write('agents-plugin-tool/frontend/src/testing/helper.ts', 'import "test-only";\n')
        self.write('agents-plugin-tool/frontend/src/x.d.ts', 'import "test-only";\n')
        self.assertNoIssues(self.check())

    def test_lock_closure_change_fails_naming_package(self):
        self.lock['packages']['node_modules/@noble/hashes']['dependencies'] = {'tiny': '1'}
        self.lock['packages']['node_modules/tiny'] = {'version': '1.0.1', 'license': 'MIT'}
        self.write_lock()
        self.assertIssue(self.check(), 'npm: tiny 1.0.1 has no notice metadata (new dependency?)')

    def test_lock_version_bump_fails_naming_package(self):
        self.lock['packages']['node_modules/vega']['version'] = '5.1.0'
        self.write_lock()
        self.assertIssue(self.check(), 'npm: vega 5.1.0 has no notice metadata (registry has 5.0.0')

    def test_optional_dependencies_are_part_of_the_npm_closure(self):
        self.lock['packages']['node_modules/@noble/hashes']['optionalDependencies'] = {'opt-native': '1', 'opt-gone': '1'}
        self.lock['packages']['node_modules/opt-native'] = {'version': '1.0.1', 'license': 'MIT', 'optional': True}
        self.write_lock()
        self.assertIssue(self.check(), 'npm: opt-native 1.0.1 has no notice metadata (new dependency?)')
        self.assertNotIn('opt-gone', '\n'.join(self.check().items))

    def test_build_only_npm_package_reached_through_optional_dependency_fails(self):
        self.lock['packages']['node_modules/vega']['optionalDependencies'] = {'esbuild': '0.1.0'}
        self.write_lock()
        self.assertIssue(self.check(), 'npm: build-only package esbuild is reachable from shipped frontend imports')

    def test_build_only_npm_package_reached_from_shipped_imports_fails(self):
        self.lock['packages']['node_modules/vega']['dependencies']['esbuild'] = '0.1.0'
        self.write_lock()
        self.assertIssue(self.check(), 'npm: build-only package esbuild is reachable from shipped frontend imports')

    def test_cargo_new_crate_fails_naming_it(self):
        self.crates[1] = ('napi', '1.0.0', ['napi-build', 'syn 2.0.0', 'once_cell'], True)
        self.crates.append(('once_cell', '1.21.3', [], True))
        self.write_cargo_lock()
        self.assertIssue(self.check(), 'cargo: once_cell 1.21.3 has no notice metadata (new dependency?)')

    def test_cargo_build_only_subtree_is_pruned_unless_reached_by_a_normal_edge(self):
        required, pruned = notices.cargo_items(self.repo, notices.Issues())
        self.assertEqual(required, [('napi', '1.0.0'), ('std', '1.95'), ('syn', '2.0.0')])
        self.assertEqual(pruned, ['napi-build'])
        self.crates[4] = ('syn', '2.0.0', ['build-helper'], True)
        self.write_cargo_lock()
        self.assertIssue(self.check(), 'cargo: build-helper 1.0.0 has no notice metadata')

    def test_missing_or_blank_rust_version_fails_closed(self):
        manifest = 'agents-plugin-tool/desktop/native/speech/Cargo.toml'
        for replacement in ('', 'rust-version = ""'):
            self.write(manifest, CARGO_TOML.replace('rust-version = "1.95"', replacement))
            issues = self.check()
            self.assertIssue(issues, 'no package.rust-version')
            self.assertEqual(len(issues.items), 1)

    def test_rust_version_bump_fails_naming_std(self):
        self.write('agents-plugin-tool/desktop/native/speech/Cargo.toml',
                   CARGO_TOML.replace('rust-version = "1.95"', 'rust-version = "1.96"'))
        self.assertIssue(self.check(), 'cargo: std 1.96 has no notice metadata (registry has 1.95')

    def test_rust_std_import_reads_the_sysroot_licenses_and_records_both_texts(self):
        registry = json.loads((self.repo / notices.REGISTRY).read_text(encoding='utf-8'))
        std = next(e for e in registry['cargo'] if e['name'] == 'std')
        self.assertEqual(std['spdx'], 'MIT OR Apache-2.0')
        self.assertEqual([f['name'] for f in std['files']], ['Apache-2.0.txt', 'MIT.txt'])
        self.assertEqual(std['copyright'], [])
        self.assertIn('## 3. Rust crates', self.md().decode('utf-8'))
        self.assertIn('### std 1.95', self.md().decode('utf-8'))

    def test_rust_std_import_fails_without_sysroot_licenses(self):
        (self.sysroot / 'share/doc/rust/licenses/MIT.txt').unlink()
        self.assertIssue(self.run_import(), 'cargo std 1.95:', 'MIT.txt')

    def test_cargo_ambiguous_dependency_fails_naming_owner(self):
        self.crates[1] = ('napi', '1.0.0', ['napi-build', 'syn'], True)
        self.write_cargo_lock()
        self.assertIssue(self.check(), "cargo: napi 1.0.0 dependency 'syn' does not resolve to one")

    def test_vendored_license_drift_fails_naming_file(self):
        self.write(VENDORED, MIT.format(year=2026, holder='Lucide Contributors'))
        self.assertIssue(self.check(), f"stale section '### {VENDORED}'")

    def test_new_unlisted_license_file_fails_naming_it(self):
        rel = 'agents-plugin-tool/internal/wsdashboard/assets/newlib/LICENSE.txt'
        self.write(rel, MIT.format(year=2026, holder='New'))
        self.assertIssue(self.check(), f'license file {rel} is not listed')

    def test_code_index_and_pi_and_electron_drift_fail_naming_section(self):
        self.write('agents-plugin-tool/internal/wscodeindex/THIRD_PARTY_NOTICES', 'changed\n')
        self.write_gz('agents-plugin-tool/internal/wspiruntime/sdk/NOTICES.txt.gz',
                      'node_modules/three@3.0.0 MIT\n')
        self.write('agents-plugin-tool/desktop/package.json',
                   json.dumps({'devDependencies': {'electron': '46.0.0'}}))
        self.assertIssue(self.check(), f"stale section '### {notices.CODEINDEX_NOTICES}'",
                         "stale section '## 6. Pi SDK'", "stale section '## 7. Electron")

    def test_markdown_drift_fails_naming_section(self):
        path = self.repo / notices.OUT_MD
        path.write_bytes(path.read_bytes().replace(b'Copyright (c) 2021 vega', b'Copyright (c) 2021 edited'))
        issues = self.check()
        self.assertIssue(issues, f'{notices.OUT_MD} is out of date', "stale section '### vega 5.0.0'")
        self.assertFalse(issues.needs_import)

    def test_gzip_drift_fails_but_other_deflate_encodings_pass(self):
        md = self.md()
        recompressed = zlib.compressobj(1, zlib.DEFLATED, -zlib.MAX_WBITS)
        body = recompressed.compress(md) + recompressed.flush()
        trailer = zlib.crc32(md).to_bytes(4, 'little') + len(md).to_bytes(4, 'little')
        self.gz().write_bytes(notices.GZIP_HEADER + body + trailer)
        self.assertNoIssues(self.check())
        self.gz().write_bytes(notices.gzip_bytes(md + b'tail'))
        self.assertIssue(self.check(), f'{notices.OUT_GZ}: decompresses to different content')
        self.gz().write_bytes(notices.GZIP_HEADER[:4] + b'\x01' + notices.gzip_bytes(md)[5:])
        self.assertIssue(self.check(), f'{notices.OUT_GZ}: header')
        self.assertNoIssues(notices.generate(self.repo))
        self.assertNoIssues(self.check())

    def test_cli_check_failure_prints_regeneration_and_import_commands(self):
        self.assertEqual(self.cli('--check').returncode, 0)
        path = self.repo / notices.OUT_MD
        path.write_bytes(path.read_bytes() + b'edit\n')
        result = self.cli('--check')
        self.assertEqual(result.returncode, 1)
        self.assertIn('regenerate with: ' + notices.REGEN_CMD, result.stderr)
        self.assertNotIn(notices.IMPORT_CMD, result.stderr)
        self.write('agents-plugin-tool/go.mod', GO_MOD + 'require github.com/new/mod v0.3.0\n')
        result = self.cli('--check')
        self.assertEqual(result.returncode, 1)
        self.assertIn('github.com/new/mod v0.3.0', result.stderr)
        self.assertIn(notices.IMPORT_CMD, result.stderr)
        self.assertIn('regenerate with: ' + notices.REGEN_CMD, result.stderr)

    def test_import_fails_naming_entries_missing_from_local_caches(self):
        self.write('agents-plugin-tool/go.mod', GO_MOD + 'require github.com/new/mod v0.3.0\n')
        self.crates[1] = ('napi', '1.0.0', ['napi-build', 'syn 2.0.0', 'once_cell'], True)
        self.crates.append(('once_cell', '1.21.3', [], True))
        self.write_cargo_lock()
        before = (self.repo / notices.REGISTRY).read_bytes()
        issues = self.run_import()
        self.assertIssue(issues, 'go github.com/new/mod v0.3.0: not in the module cache',
                         'go mod download github.com/new/mod@v0.3.0',
                         'cargo once_cell 1.21.3: not in the local cargo registry')
        self.assertEqual((self.repo / notices.REGISTRY).read_bytes(), before)

    def test_import_refuses_to_guess_a_missing_license_file(self):
        (self.repo / 'agents-plugin-tool/frontend/node_modules/vega/LICENSE').unlink()
        self.assertIssue(self.run_import(), 'npm vega 5.0.0: no license file', "'no_license_file' (never guess)")


if __name__ == '__main__':
    unittest.main()
