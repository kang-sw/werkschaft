# Native Pi helper import-condition repair: proposed patch and allocated-run recipe

Ticket: `261114-bug-ws-installed-plugin-missing-native-pi-payload`.
Branch: `impl/develop/chain-jelly-henna`.

## Authority and current state

This is a **documentation-only checkpoint**, not a product repair or acceptance.
MAIN14:50:37 approved the following future next-H-slot scope: run the repository's
`bundle.mjs` and `prepare-native-payload.py`, synchronize both distributions,
commit the coherent repair, then run the remaining H checks. MAIN allocates that
slot after EXEC2's 649 rerun. The authority is settled; wait for the actual
handoff, not another policy/permission gate. Nothing below executes now.
Root owns the subsequent independent lite launch and UI-C1 scoped test. Neither
is automatically chained here. No installed plugin/cache or daemon is touched.
Remote b5 is FINAL FAIL, not pending acceptance: installer child 4024 exited 0,
but wrapper 3796 exited 1 because the captured ASCII `(dry run ? no files written)`
did not satisfy its expected em-dash literal. Root reports four fixture
settings/marker records and source unchanged, with both processes exited.
PowerShell expanded PATH/PSModulePath to owner module-search directories; this
proves neither owner-module loading nor sandbox/isolation acceptance. This is
Root's report, not an independent raw-receipt review here. Remote authority has
ended. This recipe contains no Windows retry, weakened predicate or repair.

The failed revision remains `fa798a9c7707def5359f8ea689e53a59d9f1cfe8`.
Its original eleven dirty-file pins, initial/SDK/transaction/packaging captures,
and `remaining-a1-a3` failure captures remain immutable historical evidence.
The failed worker/group was 10892, exit 1, no timeout, 3.007 seconds; its group
was absent both on supervisor return and final readback. Final readback matched
all eleven product and five host/tool pins. a1 failed before any helper spawn;
a2/a3/a4 never ran.

**HEAD transition:** this new plan's documentation commit necessarily advances
HEAD. Its actual full hash is recorded after commit in this separately named,
write-once receipt (JSON despite its generated .md suffix):
`/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@d18a628e/review-paths/ad9d4971-01-261114-native-pi-host-import-repair-pin-transition.md`.
The generation controller reads `docs_head` there. It does **not** demand the old
fa798a9c HEAD after this documentation commit. The later product commit receives
another separately named receipt, `host-import-repair-r1/repair-commit.json`,
and retry checks that new `repair_head`, never a stale fa798a9c/docs HEAD.

## Diagnosis and minimal proposed delta

`helper-host.mjs:20` uses CommonJS `require.resolve()`. The actual host's nested
pi-ai 1.5.2 exports `.` and `./compat` under `import`, not `require`/`default`.
The controller therefore raised `ERR_PACKAGE_PATH_NOT_EXPORTED` before spawn.
The existing fixture used unconditional string exports and missed this case.

Keep the actual CLI realpath/package-boundary walk and its **adjacent bundled
SDK index**, rather than resolving the ordinary package entry. Load only the
already-declared jiti 2.7.0 resolver from the helper's own dependency closure;
anchor that resolver at the real host CLI. Use its public `esmResolve` with
Node/import conditions, disable ambient aliases/tsconfig remapping/caches, and
realpath the results. This resolves paths only: it does not import a Pi peer,
instantiate a registry, launch the CLI, or select a provider. Missing exports or
files throw; there is no producer/cwd/global-peer fallback.

Regression additions exercise import-only and competing require/import exports,
all three nested host peer aliases, a symlinked CLI, an unrelated cwd, outer
peer/ambient-alias decoys, the adjacent-vs-ordinary SDK distinction and a missing
host compat export. The old unconditional-export/missing-SDK test stays intact.
No SDK private exports, new dependencies or weakened probe are introduced.

Read evidence: repo note `gotcha.pi-tui-dual-package`; installed Pi 1.5.2
`docs/sdk.md`, `docs/packages.md` (Declare dependencies), and
`docs/extensions.md:156–211`; installed canonical jiti 2.7.0 `README.md`
(Programmatic) and `lib/types.d.ts` (`esmResolve`, `JitiResolveOptions`, and
resolver options). Packaging manuals `shipped-surface-boundary.md` and
`wsflow-mirroring.md` were read. This plan neither changes SDK/session APIs nor
invokes any documented SDK factory.

### Candidate exact-text patch (not applied)

The controller applies these uniquely matched replacements only in its new
owned source copy. This format avoids an unverified hand-counted unified hunk.
The generated bundle/archive bytes are never edited by hand.

<!-- candidate-patch -->
```json
{
  "agents-plugin-pi/src/helper-host.mjs": [
    {
      "old": "import { pathToFileURL } from 'node:url';",
      "new": "import { fileURLToPath, pathToFileURL } from 'node:url';"
    },
    {
      "old": "      const require = createRequire(pathToFileURL(entry));\n      const alias = { '@earendil-works/pi-coding-agent': sdk };\n      for (const name of ['@earendil-works/pi-tui', '@earendil-works/pi-ai', '@earendil-works/pi-ai/compat']) alias[name] = require.resolve(name);",
      "new": "      // Peers can expose import-only entrypoints. Resolve through the host,\n      // not this helper's dependency tree or ambient Jiti aliases.\n      const { createJiti } = createRequire(import.meta.url)('jiti');\n      const resolver = createJiti(pathToFileURL(entry).href, { fsCache: false, moduleCache: false, alias: {}, tsconfigPaths: false });\n      const alias = { '@earendil-works/pi-coding-agent': sdk };\n      for (const name of ['@earendil-works/pi-tui', '@earendil-works/pi-ai', '@earendil-works/pi-ai/compat']) alias[name] = realpathSync(fileURLToPath(resolver.esmResolve(name, { conditions: ['node', 'import'] })));"
    }
  ],
  "agents-plugin-pi/test/helper-host.test.mjs": [
    {
      "old": "import { mkdtempSync, mkdirSync, realpathSync, rmSync, writeFileSync } from 'node:fs';",
      "new": "import { mkdtempSync, mkdirSync, realpathSync, rmSync, symlinkSync, writeFileSync } from 'node:fs';"
    },
    {
      "old": "});\n",
      "new": "});\n\nfor (const requireBranch of [false, true]) {\n  test(`host peers honor import conditions, not cwd/aliases or require (${requireBranch})`, t => {\n    const root = realpathSync(mkdtempSync(join(tmpdir(), 'ws-helper-esm-host-')));\n    const previousCwd = process.cwd();\n    const previousAlias = process.env.JITI_ALIAS;\n    t.after(() => {\n      process.chdir(previousCwd);\n      if (previousAlias === undefined) delete process.env.JITI_ALIAS;\n      else process.env.JITI_ALIAS = previousAlias;\n      rmSync(root, { recursive: true, force: true });\n    });\n    const file = (name, body) => { const p = join(root, name); mkdirSync(dirname(p), { recursive: true }); writeFileSync(p, body); return p; };\n    const conditional = target => requireBranch ? { require: './wrong.cjs', import: target } : { types: './unused.d.ts', import: target };\n    const cli = file('host/dist/bundle/cli.js', 'throw Error(\"CLI must not execute\")');\n    const sdk = file('host/dist/bundle/index.js', 'throw Error(\"SDK must not import\")');\n    file('host/dist/index.js', 'throw Error(\"ordinary SDK is the wrong graph\")');\n    file('host/package.json', JSON.stringify({ name: '@earendil-works/pi-coding-agent', type: 'module' }));\n    const expected = { '@earendil-works/pi-coding-agent': sdk };\n    for (const name of ['pi-tui', 'pi-ai']) {\n      const prefix = `host/node_modules/@earendil-works/${name}/`;\n      const exports = { '.': conditional('./index.js'), ...(name === 'pi-ai' ? { './compat': conditional('./compat.js') } : {}) };\n      file(prefix + 'package.json', JSON.stringify({ name: `@earendil-works/${name}`, type: 'module', exports }));\n      expected[`@earendil-works/${name}`] = file(prefix + 'index.js', 'throw Error(\"peer must not import\")');\n      if (name === 'pi-ai') expected['@earendil-works/pi-ai/compat'] = file(prefix + 'compat.js', 'throw Error(\"compat must not import\")');\n      file(prefix + 'wrong.cjs', 'throw Error(\"require condition is wrong\")');\n      file(`node_modules/@earendil-works/${name}/package.json`, JSON.stringify({ name: `@earendil-works/${name}`, exports: { '.': './index.js', './compat': './compat.js' } }));\n      file(`node_modules/@earendil-works/${name}/index.js`, 'throw Error(\"outer peer is wrong\")');\n      file(`node_modules/@earendil-works/${name}/compat.js`, 'throw Error(\"outer compat is wrong\")');\n    }\n    const linked = join(root, 'pi-link');\n    symlinkSync(cli, linked);\n    const producer = join(root, 'producer');\n    mkdirSync(producer);\n    process.chdir(producer);\n    process.env.JITI_ALIAS = JSON.stringify({ '@earendil-works/pi-ai': join(root, 'node_modules/@earendil-works/pi-ai/index.js') });\n    const resolved = helperHost(linked);\n    assert.equal(resolved.sdk, sdk);\n    assert.deepEqual(resolved.alias, expected);\n    file('host/node_modules/@earendil-works/pi-ai/package.json', JSON.stringify({ name: '@earendil-works/pi-ai', type: 'module', exports: { '.': conditional('./index.js') } }));\n    assert.throws(() => helperHost(linked), /export|resolve|module|package/i, 'missing host compat must not fall back to the outer copy');\n  });\n}\n"
    }
  ]
}
```

## Necessary generated scope and budgets

Source -> bundle -> both identical distribution archives is mandatory:

1. Proposed helper source and regression only.
2. `agents-plugin-pi/scripts/bundle.mjs` -> `agents-plugin-pi/dist/index.js`.
   Its hash includes every src .mjs; generated output explicitly forbids hand edits.
3. `agents-plugin-pi/scripts/prepare-native-payload.py --repo <owned> --offline`
   -> both `agents-plugin/native-pi/{manifest.json,payload.zip}` and
   `agents-plugin-wsflow/native-pi/{manifest.json,payload.zip}`.
   It copies source AND dist, hashes inputs/files, makes a clean canonical
   production closure and validates before replacing either owned package.
4. Promote exactly those seven source/test/generated paths to the approved
   branch only after generation succeeds and original pins still match.
5. Native workflow Git commit of those seven paths, then one H retry.

Generation/preparation/promotion: **300 seconds cumulative**, bundle step at most
90, producer at most 180, plus at most **four seconds total** of owned-group
termination. Retry: **420 seconds cumulative**, plus at most **four seconds total**
termination. No retry/repair after the first unexpected failure. Commit/receipt
steps are metadata operations between the two quiescent supervised commands.
No new allocation request is inserted between them after MAIN's actual H handoff.
These are bounded operational budgets, not measured performance promises.

Existing, read-only prerequisite sources:

- Production runtime closure:
  `/private/tmp/ws-native-initial.VzIVC8/cache/ws/5982d9e5335be65f40831fb0fc4aa61cdd785985a82f8bc3e49cd9698c2f995f/node_modules`.
- Existing esbuild 0.28.2 and `@esbuild/darwin-arm64` 0.28.2:
  `/private/tmp/ws-pi-build.Vbzk3k/node_modules` (only those two packages copied).
  Their package manifests were read, not executed. The published native binary
  hash recorded by esbuild is `10b6243df618d374bb2d5c9cfbe7052e1405f6aa4e53a6164f11a91b9f2e1384`.
- Canonical runtime npm cache:
  `/private/tmp/ws-pi-closure.HSc2Dc/npm-cache/_cacache` (copy to new owned cache).
- Offline Go caches: initial fixture's `gocache` and `modcache`, copied for retry.

The producer deliberately replaces `npm_config_cache` with its own empty temp
cache. Therefore a narrow owned `npm` launcher supplies the copied warm cache by
CLI option. It forwards only the producer's TWO exact offline, script-disabled
commands to the real pinned Node/npm. This changes no producer/product code,
fetches nothing and cannot run an extra npm command. No npm install is performed
outside those existing generator operations. Both generators are network-denied.
The clean producer recipe, not the build dependency copy, supplies ZIP deps.

## Exact deferred controller (text only; not parsed or run)

New owned root, not yet allocated:
`/private/tmp/ws-native-transactions-mr_53e2h/host-import-repair-r1`.
No original fixture/cache/seed or live repository node_modules is modified.
Source copies are plain directories, not new Git worktrees or branches.

<!-- controller -->
```python
import hashlib, json, os, signal, subprocess, sys, time, zipfile
from pathlib import Path
import shutil
PLAN = Path('/Users/kang-sw/.ws-worktrees/devenv/lucid-backup-silicon/ai-docs/.plans/2026-11/14-2357-261114-native-pi-host-import-repair.md')
DOC_RECEIPT = Path('/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@d18a628e/review-paths/ad9d4971-01-261114-native-pi-host-import-repair-pin-transition.md')
REPO = Path('/Users/kang-sw/.ws-worktrees/devenv/lucid-backup-silicon')
BASE = Path('/private/tmp/ws-native-transactions-mr_53e2h')
JOB = BASE / 'host-import-repair-r1'
INITIAL = Path('/private/tmp/ws-native-initial.VzIVC8')
NATIVE = INITIAL / 'cache/ws/5982d9e5335be65f40831fb0fc4aa61cdd785985a82f8bc3e49cd9698c2f995f'
NODE = '/opt/homebrew/Cellar/node/25.9.0_2/bin/node'
PYTHON = '/opt/homebrew/Cellar/python@3.14/3.14.5/Frameworks/Python.framework/Versions/3.14/bin/python3.14'
NPM = '/opt/homebrew/Cellar/node/25.9.0_2/bin/npm'
GO = '/opt/homebrew/Cellar/go/1.26.2/libexec'
BRANCH = 'impl/develop/chain-jelly-henna'
FILES = ['agents-plugin-pi/src/helper-host.mjs', 'agents-plugin-pi/test/helper-host.test.mjs',
         'agents-plugin-pi/dist/index.js', 'agents-plugin/native-pi/manifest.json',
         'agents-plugin/native-pi/payload.zip', 'agents-plugin-wsflow/native-pi/manifest.json',
         'agents-plugin-wsflow/native-pi/payload.zip']
TESTS = ['agents-plugin/tests/test_claude_hooks_manifest.py',
         'agents-plugin/tests/test_claude_mod_harness_pid_probe.py',
         'agents-plugin/tests/test_hooks_manifest.py',
         'agents-plugin/tests/test_shipped_surfaces_downstream_neutral.py',
         'agents-plugin/tests/test_ws_mcp_launcher_capabilities.py',
         'agents-plugin/tests/test_ws_mcp_launcher_coldload.py',
         'agents-plugin/tests/test_ws_mcp_launcher_proxy.py',
         'agents-plugin-wsflow/tests/test_claude_mod_harness_pid_probe.py',
         'agents-plugin-wsflow/tests/test_wsflow_claude_hooks_manifest.py',
         'agents-plugin-wsflow/tests/test_wsflow_runtime_contract.py']
SHA = lambda path: hashlib.sha256(path.read_bytes()).hexdigest()
NO_NETWORK = ['/usr/bin/sandbox-exec', '-p', '(version 1)(allow default)(deny network*)']

def git(*args):
    return subprocess.run(['/usr/bin/git', '--no-optional-locks', '-c', 'core.fsmonitor=false',
                           '-C', str(REPO), *args], check=True, capture_output=True).stdout.decode().strip()

def product_pins():
    old = json.loads((BASE / 'product-current-pins.json').read_text())
    for rel, record in old['files'].items():
        assert SHA(REPO / rel) == record['sha256'], 'Original dirty-file drift: ' + rel
    assert git('rev-parse', '--abbrev-ref', 'HEAD') == BRANCH
    git('diff', '--cached', '--exit-code')
    return old

def host_pins():
    identity = json.loads(Path('/private/tmp/ws-native-payload-identity-kxhVmZ/result.25iun977.json').read_text())['records']
    for name in ('node_binary', 'sdk_cli', 'sdk_index', 'sdk_package'):
        record = identity[name]
        assert SHA(Path(record['canonical'])) == record['sha256'], 'Host pin drift: ' + name
    assert SHA(Path(PYTHON)) == '2477b47fa3ae65b9574eb18a15edb364e96948eaa1875ad3f1c80d780efc9c12'
    return identity

def environment():
    env = {'PATH': str(JOB / 'bin') + ':' + str(Path(NODE).parent) + ':' + GO + '/bin:/usr/bin:/bin',
           'HOME': str(JOB / 'home'), 'USERPROFILE': str(JOB / 'home'),
           'TMPDIR': str(JOB / 'tmp'), 'TMP': str(JOB / 'tmp'), 'TEMP': str(JOB / 'tmp'),
           'XDG_CONFIG_HOME': str(JOB / 'config'), 'XDG_CACHE_HOME': str(JOB / 'cache'),
           'XDG_DATA_HOME': str(JOB / 'cache/data'), 'XDG_STATE_HOME': str(JOB / 'cache/state'),
           'WS_CACHE_HOME': str(JOB / 'cache'), 'WS_CONFIG_HOME': str(JOB / 'config'),
           'WS_MCP_RUNTIME_DIR': str(JOB / 'runtime'), 'PI_CODING_AGENT_DIR': str(JOB / 'pi-home'),
           'WS_MCP_HOLDER_PYTHON': PYTHON, 'PYTHONDONTWRITEBYTECODE': '1',
           'GOROOT': GO, 'GOCACHE': str(JOB / 'gocache'), 'GOMODCACHE': str(JOB / 'modcache'),
           'GOPATH': str(JOB / 'go'), 'GOTMPDIR': str(JOB / 'go-tmp'), 'GOTOOLCHAIN': 'local',
           'GOPROXY': 'off', 'GOSUMDB': 'off', 'GOFLAGS': '-mod=readonly', 'GOENV': 'off',
           'GOWORK': 'off', 'GOTELEMETRY': 'off', 'CGO_ENABLED': '0',
           'GIT_OPTIONAL_LOCKS': '0', 'GIT_CONFIG_NOSYSTEM': '1', 'GIT_CONFIG_GLOBAL': '/dev/null',
           'GIT_CONFIG_COUNT': '2', 'GIT_CONFIG_KEY_0': 'core.fsmonitor', 'GIT_CONFIG_VALUE_0': 'false',
           'GIT_CONFIG_KEY_1': 'core.hooksPath', 'GIT_CONFIG_VALUE_1': str(JOB / 'git-hooks'),
           'LANG': 'C', 'LC_ALL': 'C', 'TZ': 'UTC'}
    return env

def work(mode):
    state = {'status': 'running', 'mode': mode, 'steps': []}
    def save():
        (JOB / (mode + '-worker.json')).write_text(json.dumps(state, indent=2) + '\n')
    def step(name, args, cwd, timeout, expected=0, deny=True, env=None):
        argv = [*(NO_NETWORK if deny else []), *args]
        row = {'name': name, 'argv': argv, 'cwd': str(cwd), 'expected_exit': expected,
               'exit_code': None, 'timed_out': False, 'timeout_seconds': timeout, 'start_ns': time.time_ns()}
        state['steps'].append(row)
        save()
        with (JOB / (name + '.stdout.log')).open('xb') as out, (JOB / (name + '.stderr.log')).open('xb') as err:
            child = subprocess.Popen(argv, cwd=cwd, env=env or os.environ, stdout=out, stderr=err)
            row['pid'] = child.pid
            save()
            try:
                child.wait(timeout=timeout)
            except subprocess.TimeoutExpired:
                row['timed_out'] = True
                raise
            finally:
                row['exit_code'] = child.poll()
                row['end_ns'] = time.time_ns()
                save()
        assert row['exit_code'] == expected, 'First unexpected failure; no retry: ' + name
    def subject(name):
        root = JOB / 'subjects' / name
        env = dict(os.environ)
        for leaf in ('home', 'tmp', 'cache', 'config', 'runtime', 'pi-home'):
            (root / leaf).mkdir(parents=True, exist_ok=True)
        for key in ('HOME', 'USERPROFILE'):
            env[key] = str(root / 'home')
        for key in ('TMPDIR', 'TMP', 'TEMP'):
            env[key] = str(root / 'tmp')
        for key in ('WS_CACHE_HOME', 'XDG_CACHE_HOME'):
            env[key] = str(root / 'cache')
        for key in ('WS_CONFIG_HOME', 'XDG_CONFIG_HOME'):
            env[key] = str(root / 'config')
        env.update({'XDG_DATA_HOME': str(root / 'cache/data'), 'XDG_STATE_HOME': str(root / 'cache/state'),
                    'WS_MCP_RUNTIME_DIR': str(root / 'runtime'), 'PI_CODING_AGENT_DIR': str(root / 'pi-home')})
        return root, env
    save()
    try:
        original = product_pins()
        identity = host_pins()
        docs = json.loads(DOC_RECEIPT.read_text())
        assert docs['historical_product_head'] == original['head']
        assert git('show', docs['docs_head'] + ':' + PLAN.relative_to(REPO).as_posix()) == PLAN.read_text().strip(), 'Plan differs from documentation commit'
        source = JOB / 'source'
        if mode == 'generate':
            assert git('rev-parse', 'HEAD') == docs['docs_head'], 'Do not reuse fa798a9c after docs commit'
            text = PLAN.read_text()
            patch = json.loads(text.split('<!-- candidate-patch -->\n```json\n', 1)[1].split('\n```', 1)[0])
            assert not git('diff', '--name-only', docs['docs_head'], '--', *FILES), 'Repair targets already modified'
            state['pre_generation_pins'] = {rel: SHA(REPO / rel) for rel in FILES}
            save()
            for package in ('agents-plugin-pi', 'agents-plugin', 'agents-plugin-wsflow'):
                shutil.copytree(REPO / package, source / package,
                                ignore=shutil.ignore_patterns('node_modules', '.runtime', '.native-pi-*'))
            for rel, edits in patch.items():
                target = source / rel
                body = target.read_text()
                # Validate all matches against the unmodified original, then replace.
                for edit in edits:
                    assert body.count(edit['old']) == 1, 'Patch mismatch: ' + rel
                for edit in edits:
                    body = body.replace(edit['old'], edit['new'], 1)
                target.write_text(body)
            modules = source / 'agents-plugin-pi/node_modules'
            shutil.copytree(NATIVE / 'node_modules', modules, symlinks=False)
            builder = Path('/private/tmp/ws-pi-build.Vbzk3k/node_modules')
            for rel in ('esbuild', '@esbuild/darwin-arm64'):
                assert json.loads((builder / rel / 'package.json').read_text())['version'] == '0.28.2'
                shutil.copytree(builder / rel, modules / rel, symlinks=False)
            assert SHA(modules / '@esbuild/darwin-arm64/bin/esbuild') == '10b6243df618d374bb2d5c9cfbe7052e1405f6aa4e53a6164f11a91b9f2e1384'
            shutil.copytree(Path('/private/tmp/ws-pi-closure.HSc2Dc/npm-cache/_cacache'), JOB / 'npm-cache/_cacache')
            allowed = [['install', '--package-lock-only'], ['ci', '--omit=dev']]
            flags = ['--ignore-scripts', '--legacy-peer-deps', '--bin-links=false', '--no-audit', '--no-fund', '--offline']
            wrapper = ('#!' + PYTHON + ' -I\nimport json, os, sys\n'
                       + 'allowed=' + repr([prefix + flags for prefix in allowed]) + '\n'
                       + 'assert sys.argv[1:] in allowed, "Unexpected generator npm command"\n'
                       + 'with open(' + repr(str(JOB / 'npm-commands.jsonl')) + ', "a") as out: out.write(json.dumps(sys.argv[1:]) + "\\n")\n'
                       + 'os.execve(' + repr(NODE) + ', [' + repr(NODE) + ', ' + repr(NPM)
                       + ', "--cache", ' + repr(str(JOB / 'npm-cache')) + ', *sys.argv[1:]], dict(os.environ))\n')
            (JOB / 'bin/npm').write_text(wrapper)
            (JOB / 'bin/npm').chmod(0o700)
            step('bundle', [NODE, str(source / 'agents-plugin-pi/scripts/bundle.mjs')], source / 'agents-plugin-pi', 90)
            step('producer', [PYTHON, '-I', '-B', str(source / 'agents-plugin-pi/scripts/prepare-native-payload.py'),
                              '--repo', str(source), '--offline'], source, 180)
            assert len((JOB / 'npm-commands.jsonl').read_text().splitlines()) == 2
            for leaf in ('manifest.json', 'payload.zip'):
                assert (source / 'agents-plugin/native-pi' / leaf).read_bytes() == (source / 'agents-plugin-wsflow/native-pi' / leaf).read_bytes()
            manifest = json.loads((source / 'agents-plugin/native-pi/manifest.json').read_text())
            assert SHA(source / 'agents-plugin/native-pi/payload.zip') == manifest['archive_sha256']
            for rel in ('src/helper-host.mjs', 'dist/index.js'):
                assert manifest['files'][rel] == SHA(source / 'agents-plugin-pi' / rel)
                assert manifest['inputs']['agents-plugin-pi/' + rel] == SHA(source / 'agents-plugin-pi' / rel)
            product_pins()
            host_pins()
            assert git('rev-parse', 'HEAD') == docs['docs_head']
            for rel, before in state['pre_generation_pins'].items():
                assert SHA(REPO / rel) == before, 'Concurrent source modification: ' + rel
            # Promotion is authorized branch scope, not a live installation.
            for rel in FILES:
                shutil.copyfile(source / rel, REPO / rel)
            product_pins()
            receipt = {'docs_head': docs['docs_head'], 'branch': BRANCH,
                       'historical_product_pins': str(BASE / 'product-current-pins.json'),
                       'files': {rel: SHA(REPO / rel) for rel in FILES}}
            (JOB / 'generated-pins.json').write_text(json.dumps(receipt, indent=2) + '\n')
        elif mode == 'retry':
            generated = json.loads((JOB / 'generated-pins.json').read_text())
            repair = json.loads((JOB / 'repair-commit.json').read_text())
            assert repair['docs_head'] == docs['docs_head'] == generated['docs_head']
            assert git('rev-parse', 'HEAD') == repair['repair_head']
            for rel, expected in generated['files'].items():
                assert SHA(REPO / rel) == expected
            retry = JOB / 'retry'
            retry.mkdir()
            state['repair_head'] = repair['repair_head']
            # This file has new coupled regressions; no completed packaging/SDK suite repeats.
            cwd, env = subject('helper-regression')
            step('helper-regression', [NODE, '--test', str(source / 'agents-plugin-pi/test/helper-host.test.mjs')], cwd, 45, env=env)
            # Copy the NEW generated payload's bytes directly; do not invoke the materializer.
            native = retry / 'a1/native'
            native.mkdir(parents=True)
            manifest = json.loads((source / 'agents-plugin/native-pi/manifest.json').read_text())
            with zipfile.ZipFile(source / 'agents-plugin/native-pi/payload.zip') as archive:
                for rel, expected in manifest['files'].items():
                    path = Path(rel)
                    assert not path.is_absolute() and '..' not in path.parts
                    data = archive.read(rel)
                    assert hashlib.sha256(data).hexdigest() == expected
                    target = native / rel
                    target.parent.mkdir(parents=True, exist_ok=True)
                    target.write_bytes(data)
            failed = json.loads((BASE / 'remaining-a1-a3/worker-result.json').read_text())
            assert len(failed['steps']) == 1 and failed['steps'][0]['name'] == 'a1'
            actual_probe = failed['steps'][0]['argv']
            assert actual_probe[:-1] == [*NO_NETWORK, NODE, '--input-type=module', '-e']
            # Reuse the ACTUAL previously approved probe code verbatim, including CLI/frame guards.
            evidence = retry / 'a1/evidence'
            evidence.mkdir()
            cwd, env = subject('a1')
            env.update({'NATIVE_ROOT': str(native), 'HOST_CLI': identity['sdk_cli']['canonical'], 'A1_EVIDENCE': str(evidence)})
            step('a1', [NODE, '--input-type=module', '-e', actual_probe[-1]], cwd, 45, env=env)
            for rel in ('src/helper-host.mjs', 'src/web-search-helper.mjs', 'src/web-search.ts'):
                assert SHA(native / rel) == manifest['files'][rel]
            a2 = retry / 'a2/repo'
            shutil.copytree(source, a2, ignore=shutil.ignore_patterns('node_modules'))
            target = a2 / 'agents-plugin-pi/src/index.ts'
            before = SHA(target)
            assert before == manifest['inputs']['agents-plugin-pi/src/index.ts']
            target.write_bytes(target.read_bytes() + b'\n// owned repair-revision input mutation\n')
            (retry / 'a2/mutation.json').write_text(json.dumps({'path': str(target), 'before': before, 'after': SHA(target)}, indent=2) + '\n')
            cwd, env = subject('a2')
            step('a2', [PYTHON, '-I', '-B', str(a2 / 'agents-plugin/bin/ws-pi-payload.py'),
                        '--plugin', str(a2 / 'agents-plugin'), '--check-source', str(a2)], cwd, 30, expected=1, env=env)
            assert 'native Pi distribution is stale: agents-plugin-pi/src/index.ts' in (JOB / 'a2.stderr.log').read_text()
            assert SHA(a2 / 'agents-plugin/native-pi/payload.zip') == manifest['archive_sha256']
            shutil.copytree(INITIAL / 'gocache', JOB / 'gocache', symlinks=False)
            shutil.copytree(INITIAL / 'modcache', JOB / 'modcache', symlinks=False)
            before_tests = {rel: SHA(REPO / rel) for rel in TESTS}
            (JOB / 'a3-source-pins.json').write_text(json.dumps(before_tests, indent=2) + '\n')
            for index, rel in enumerate(TESTS, 1):
                name = 'a3-' + str(index).zfill(2)
                cwd, env = subject(name)
                proxy = rel.endswith('test_ws_mcp_launcher_proxy.py')
                timeout = 90 if proxy or rel.endswith('test_wsflow_runtime_contract.py') else 60
                step(name, [PYTHON, '-I', '-B', str(REPO / rel), '-v', '-f'], cwd, timeout, deny=not proxy, env=env)
            for rel, expected in before_tests.items():
                assert SHA(REPO / rel) == expected
            for rel, expected in generated['files'].items():
                assert SHA(REPO / rel) == expected
            assert git('rev-parse', 'HEAD') == repair['repair_head']
            product_pins()
            host_pins()
        else:
            raise ValueError('Unknown mode')
        state['status'] = 'passed'
        save()
    except BaseException as error:
        state.update({'status': 'failed', 'error': repr(error)})
        save()
        raise

if sys.argv[1] == 'worker':
    work(sys.argv[2])
else:
    mode = sys.argv[1]
    assert mode in ('generate', 'retry')
    assert sys.platform == 'darwin' and BASE == BASE.resolve() and BASE.stat().st_uid == os.getuid()
    if mode == 'generate':
        assert not JOB.exists(), 'No reuse or retry of an allocated revision'
        JOB.mkdir(mode=0o700)
        for leaf in ('bin', 'home', 'tmp', 'cache', 'config', 'runtime', 'pi-home', 'go', 'go-tmp', 'git-hooks'):
            (JOB / leaf).mkdir(mode=0o700)
        (JOB / 'bin/python3').write_text('#!/bin/sh\nexec "' + PYTHON + '" -I -B "$@"\n')
        (JOB / 'bin/python3').chmod(0o700)
    else:
        assert json.loads((JOB / 'generate-supervision.json').read_text())['status'] == 'passed'
        assert not (JOB / 'retry-supervision.json').exists()
    limit = 300 if mode == 'generate' else 420
    program = PLAN.read_text().split('<!-- controller -->\n```python\n', 1)[1].split('\n```', 1)[0]
    summary = {'mode': mode, 'status': 'starting', 'exit_code': None, 'timed_out': False,
               'deadline_seconds': limit, 'termination_unconfirmed': False}
    start = time.monotonic()
    end_termination = None
    def terminate(child):
        global end_termination
        if end_termination is None:
            end_termination = time.monotonic() + 4
        for sig, allowance in ((signal.SIGTERM, 2), (signal.SIGKILL, 4)):
            try:
                os.killpg(child.pid, sig)
            except ProcessLookupError:
                pass
            try:
                child.wait(timeout=min(allowance, max(0, end_termination - time.monotonic())))
            except subprocess.TimeoutExpired:
                summary['termination_unconfirmed'] = True
        summary['exit_code'] = child.poll()
        if summary['exit_code'] is not None:
            summary['termination_unconfirmed'] = False
    with (JOB / (mode + '.stdout.log')).open('xb') as out, (JOB / (mode + '.stderr.log')).open('xb') as err:
        child = subprocess.Popen([PYTHON, '-I', '-B', '-c', program, 'worker', mode],
                                 cwd=JOB, env=environment(), stdout=out, stderr=err, start_new_session=True)
        summary['worker_pid_and_pgid'] = child.pid
        (JOB / (mode + '-supervision.json')).write_text(json.dumps(summary, indent=2) + '\n')
        try:
            child.wait(timeout=max(0, limit - (time.monotonic() - start)))
        except subprocess.TimeoutExpired:
            summary['timed_out'] = True
            terminate(child)
        except BaseException as error:
            summary['supervisor_error'] = repr(error)
            terminate(child)
        summary['exit_code'] = child.poll()
        if summary['exit_code'] != 0:
            terminate(child)
        try:
            os.killpg(child.pid, 0)
        except ProcessLookupError:
            summary['group_absent'] = True
        else:
            summary['had_remaining_group'] = True
            terminate(child)
            try:
                os.killpg(child.pid, 0)
            except ProcessLookupError:
                summary['group_absent'] = True
            else:
                summary['group_absent'] = False
        summary['elapsed_seconds'] = time.monotonic() - start
        summary['status'] = ('passed' if summary['exit_code'] == 0 and not summary['timed_out']
                             and summary.get('group_absent') and not summary.get('had_remaining_group') else 'failed')
        (JOB / (mode + '-supervision.json')).write_text(json.dumps(summary, indent=2) + '\n')
    print(json.dumps(summary, indent=2))
    raise SystemExit(0 if summary['status'] == 'passed' else 1)
```

### Command 1, only on MAIN's actual next H handoff

The launcher extracts the controller text; it does not modify the plan or probe.

```bash
/usr/bin/env -i PATH=/usr/bin:/bin /opt/homebrew/Cellar/python@3.14/3.14.5/Frameworks/Python.framework/Versions/3.14/bin/python3.14 -I -B - generate <<'LAUNCH'
import os, sys
from pathlib import Path
p = Path('/Users/kang-sw/.ws-worktrees/devenv/lucid-backup-silicon/ai-docs/.plans/2026-11/14-2357-261114-native-pi-host-import-repair.md')
code = p.read_text().split('<!-- controller -->\n```python\n', 1)[1].split('\n```', 1)[0]
python = '/opt/homebrew/Cellar/python@3.14/3.14.5/Frameworks/Python.framework/Versions/3.14/bin/python3.14'
os.execve(python, [python, '-I', '-B', '-c', code, sys.argv[1]], {'PATH': '/usr/bin:/bin'})
LAUNCH
```

On any failure: read complete captures, report exact stage/pins/process state,
and stop. Do not try a second generation, new cache source, new npm command or
repair. There is no product commit if generation/synchronization did not pass.
If promotion began before an exceptional filesystem failure, report its exact
partial state; do not imply atomicity or reset/revert it without direction.

### Metadata checkpoint between commands

After command 1 passes, read the complete records and report group absence.
Use native `ws/git.commit` with **only** these seven paths, expected branch
`impl/develop/chain-jelly-henna`, title
`fix(pi): resolve helper peers with actual-host import conditions`, and AI Context
explaining import-only exports, actual-CLI anchoring, no producer peers, coherent
both-package regeneration, and the still-deferred H validation. Do not stage
any of the original eleven dirty files or close/write a phase Result.

Read back its actual full commit hash and write a new, one-time JSON file:
`/private/tmp/ws-native-transactions-mr_53e2h/host-import-repair-r1/repair-commit.json`
with exact keys `docs_head` (the documentation receipt's full hash) and
`repair_head` (the new product commit's full hash). This is a new revision
receipt, not a rewritten historical pin. The generated file hashes are already
in `generated-pins.json`. No additional allocation gate is required before
command 2 under the settled next-H-slot authority.

### Command 2, once after coherent product commit

```bash
/usr/bin/env -i PATH=/usr/bin:/bin /opt/homebrew/Cellar/python@3.14/3.14.5/Frameworks/Python.framework/Versions/3.14/bin/python3.14 -I -B - retry <<'LAUNCH'
import os, sys
from pathlib import Path
p = Path('/Users/kang-sw/.ws-worktrees/devenv/lucid-backup-silicon/ai-docs/.plans/2026-11/14-2357-261114-native-pi-host-import-repair.md')
code = p.read_text().split('<!-- controller -->\n```python\n', 1)[1].split('\n```', 1)[0]
python = '/opt/homebrew/Cellar/python@3.14/3.14.5/Frameworks/Python.framework/Versions/3.14/bin/python3.14'
os.execve(python, [python, '-I', '-B', '-c', code, sys.argv[1]], {'PATH': '/usr/bin:/bin'})
LAUNCH
```

Retry performs only the directly changed helper regression file, original a1
probe code against NEW generated payload bytes with the actual pinned CLI,
one a2 mutation/rejection, and exactly the original ten a3 files. It does not
rerun packaging, SDK identity, initial materializers, snapshot transactions,
32 completed workflow checks, or the six/three completed Go tests. The proxy
file alone needs its existing fake loopback daemon; it is not network-denied.
All other test processes are network-denied. Go remains offline with copied
caches. These trusted fixture controls do not claim universal OS isolation.

## Result/capture handoff

New captures: `{generate,retry}-supervision.json`, `{generate,retry}-worker.json`,
`{generate,retry}.{stdout,stderr}.log`, `bundle.*`, `producer.*`,
`npm-commands.jsonl`, `generated-pins.json`, `repair-commit.json`,
`helper-regression.*`, `a1.*`, `retry/a1/evidence/*`, `a2.*`,
`retry/a2/mutation.json`, `a3-source-pins.json` and ten a3 log pairs.
Report actual worker PID/start when available, foreground exit/timeout and
actual group absence promptly before lengthy readback. The supervisor targets
only its owned group; no extra cleanup deletions or runtime operations follow.

On retry pass, return root-ready for its single independent lite review using
the **new repair HEAD plus the unchanged eleven dirty files**, not the old
fa798a9c-only range. Root then owns its already-scoped UI-C1 action/resource
handoff. b5 remains FINAL FAIL with no further remote authority; no remote
execution is part of this local recipe. Do not spawn either root-owned action,
merge, push, close the ticket, install a payload, or rebuild/restart a daemon.

Current verification: source/document reading and patch/recipe text authoring
only. The patch, controller and command blocks have NOT been parsed, applied,
syntax-checked, imported or executed. No product repair commit or repaired
payload exists at this checkpoint. Any future failure retains evidence and
stops; the old pins are never edited to manufacture acceptance.
