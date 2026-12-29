'use strict';
// Portable updates on native Windows: the production installPortable starts the
// real bootstrap and helper, and a real app process (fixtures/portable-app.cjs)
// commits, quits or is refused. update-portable.test.cjs covers the plain
// update with recover.cmd and the rollback of a version that fails at once.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { createHash } = require('node:crypto');
const { spawn, spawnSync } = require('node:child_process');
const { zipArchive } = require('./e1-fakes.cjs');
const { holdReady } = require('./fixtures/portable-app.cjs');
const { startHandoff } = require('../electron/portable-handoff.cjs');
const { probeProcess, runPowerShell } = require('../electron/portable-process.cjs');
const { OWNED, BOOT_NONCE, WORK_PREFIX, attemptPaths } = require('../electron/portable-contract.cjs');
const { suiteBudgetMs, waitBudgetMs, waitUntil } = require('../../internal/wstestutil/js/testwait.cjs');

const WINDOWS = { skip: process.platform === 'win32' ? false : 'needs native Windows', timeout: suiteBudgetMs() };
const SWAP = require.resolve('../electron/portable-swap.ps1');
const APP = require.resolve('./fixtures/portable-app.cjs');
const EXE = 'werkschaft-desktop.exe', MARKER = 'resources/bundle-type', VERSION = 'resources/app/version.txt';
const CORE = [EXE, MARKER, OWNED, VERSION];
const LAST = 'resources/app/lib/main.cjs';
const FILES = { '1.0.0': [...CORE, 'locales/en-US.pak'], '1.1.0': [...CORE, LAST], '1.2.0': [...CORE, 'locales/ko.pak'] };
// Not listed by any version, some of it inside directories that are.
const USER = { 'notes.txt': 'my notes', 'resources/mine.txt': 'my resource', 'resources/app/mine/plugin.cjs': 'my plugin',
  'daemon/ws-mcp.exe': 'not the updater\'s daemon', 'portable-data/profile': 'my profile' };
// Records live here in portable mode, so it changes during every update.
const USER_DATA = 'portable-data/userData';

const at = (root, rel) => path.join(root, ...rel.split('/'));
const json = file => JSON.parse(fs.readFileSync(file, 'utf8'));
const digest = data => createHash('sha256').update(data).digest('hex');
const fileId = file => fs.statSync(file, { bigint: true }).ino;
const powershell = () => path.join(process.env.SystemRoot, 'System32', 'WindowsPowerShell', 'v1.0', 'powershell.exe');

function memo(make) {
  const made = new Map();
  return key => { if (!made.has(key)) made.set(key, make(key)); return made.get(key); };
}
const nodeExe = memo(() => fs.readFileSync(process.execPath));
const body = (version, rel) => (rel === EXE ? nodeExe() : rel === MARKER ? 'portable' : rel === VERSION ? version :
  rel === OWNED ? JSON.stringify({ version: 1, files: FILES[version] }) : `${rel} of ${version}`);
const archive = memo(version => zipArchive(FILES[version].map(rel => ({ name: `Werkschaft/${rel}`, body: body(version, rel) }))));

function put(root, rel, data) {
  fs.mkdirSync(path.dirname(at(root, rel)), { recursive: true });
  fs.writeFileSync(at(root, rel), data);
}

// Every file with its content and every directory, so nothing extra, missing
// or emptied goes unnoticed.
function tree(root, prefix = '', found = {}) {
  for (const entry of fs.readdirSync(at(root, prefix), { withFileTypes: true })) {
    const rel = prefix + entry.name;
    if (rel === USER_DATA) continue;
    if (entry.isDirectory()) { found[`${rel}/`] = 'directory'; tree(root, `${rel}/`, found); }
    else found[rel] = digest(fs.readFileSync(at(root, rel)));
  }
  return found;
}

function treeOf(bodies) {
  const found = {};
  for (const [rel, data] of Object.entries(bodies)) {
    found[rel] = digest(data);
    for (let end = rel.lastIndexOf('/'); end > 0; end = rel.lastIndexOf('/', end - 1)) found[rel.slice(0, end + 1)] = 'directory';
  }
  return found;
}
const application = version => Object.fromEntries(FILES[version].map(rel => [rel, body(version, rel)]));
const install = (version, extra) => treeOf({ ...application(version), ...USER, ...extra });

// --- processes ---

const PS_SETUP = String.raw`$ErrorActionPreference = 'Stop'
$PSModuleAutoLoadingPreference = 'None'`;

// Opens a file so that Windows refuses to move it, as other programs do. Ends
// when released, or when the test process is gone.
const HOLD = String.raw`${PS_SETUP}
Import-Module "$PSHOME\Modules\Microsoft.PowerShell.Utility\Microsoft.PowerShell.Utility.psd1" -ErrorAction Stop
$test = [Diagnostics.Process]::GetProcessById([int]$env:WS_TEST_PID); $null = $test.Handle
$stream = [IO.File]::Open($env:WS_TEST_HOLD, 'Open', 'Read', 'Read')
[Console]::Out.WriteLine('held')
while (-not $test.HasExited -and -not [IO.File]::Exists($env:WS_TEST_RELEASE)) { Start-Sleep -Milliseconds 50 }
$stream.Dispose()`;

// Ends this test's helpers by exact identity, then the programs started from
// its own temporary directory. Helpers go first: they start programs. Only
// those are opened, and one that does not end fails the run. The exit status
// is explicit: -Command would otherwise take it from the last statement, even a
// handled error. A program of another user has no ExecutablePath here.
const STOP = String.raw`${PS_SETUP}
Import-Module "$PSHOME\Modules\CimCmdlets\CimCmdlets.psd1" -ErrorAction Stop
$failed = @()
function Find-Process($id) { try { [Diagnostics.Process]::GetProcessById([int]$id) } catch [ArgumentException] { } }
function Stop-Found($process) {
  $process.Kill()
  if (-not $process.WaitForExit(10000)) { throw 'still running' }
}
foreach ($helper in ($env:WS_TEST_HELPERS -split ' ' -ne '')) {
  $id, $created = $helper -split ':'
  $process = Find-Process $id
  if ($null -eq $process) { continue }
  try { if ([string]$process.StartTime.ToFileTimeUtc() -eq $created) { Stop-Found $process } }
  catch { if (-not $process.WaitForExit(10000)) { $failed += 'helper ' + $helper + ': ' + $_ } }
}
$root = $env:WS_TEST_ROOT + '\'
foreach ($entry in @(Get-CimInstance Win32_Process -Filter "Name = 'werkschaft-desktop.exe'")) {
  if (-not ([string]$entry.ExecutablePath).StartsWith($root, [StringComparison]::OrdinalIgnoreCase)) { continue }
  $process = Find-Process $entry.ProcessId
  if ($null -eq $process) { continue }
  try { Stop-Found $process }
  catch { if (-not $process.WaitForExit(10000)) { $failed += 'program ' + $process.Id + ': ' + $_ } }
}
if ($failed.Count) { [Console]::Error.WriteLine($failed -join '; '); exit 1 }
exit 0`;

async function closed(child, what) {
  await waitUntil(`${what} to end`, () => child.done);
  if (child.failure) throw child.failure;
  return child.exitCode;
}

async function reply(app, event) {
  await waitUntil(`the app to report ${event}`, () => app.messages.length > 0 || app.done);
  const message = app.messages.shift();
  assert.equal(message?.event, event, JSON.stringify(message ?? { exitCode: app.exitCode }));
  return message;
}

// An installed 1.0.0 with user files, below names that PowerShell or a quoted
// command line could misread.
function world(t, { portableData = false } = {}) {
  const base = fs.realpathSync.native(fs.mkdtempSync(path.join(os.tmpdir(), 'ws-portable-')));
  const root = path.join(base, "it's [1] $x"), target = path.join(root, "App [2]'s $y");
  const userData = portableData ? at(target, USER_DATA) : path.join(base, "user [3]'s data");
  const config = path.join(base, 'relaunch.json'), reports = path.join(base, 'reports');
  const children = [];
  // PowerShell writes this cache below LOCALAPPDATA, or the working directory
  // without one. Both may be inside the install, whose contents are asserted.
  // Every process of this install inherits it, helpers and relaunches too.
  const extra = path.join(base, 'extra modules');
  fs.mkdirSync(extra);
  // Windows environment names are case insensitive, including when inherited
  // with different casing. Supply one value per key only in the child fixture.
  const inherited = Object.fromEntries(Object.entries(process.env).filter(([name]) =>
    ![BOOT_NONCE, 'WS_CACHE_HOME', 'PSMODULEANALYSISCACHEPATH', 'PSMODULEPATH'].includes(name.toUpperCase())));
  const env = { ...inherited, PSModuleAnalysisCachePath: path.join(base, 'ModuleAnalysisCache'),
    PSModulePath: [extra, process.env.PSModulePath].filter(Boolean).join(';') };
  const preload = path.join(base, 'observe.cjs'), observed = path.join(base, 'modules.txt');
  fs.writeFileSync(preload, `require('node:fs').writeFileSync(${JSON.stringify(observed)}, process.env.PSModulePath || '');`);
  fs.mkdirSync(root);
  const w = { root, target, userData, env, version: '1.0.0' };
  w.works = () => fs.readdirSync(root).filter(name => name.startsWith(WORK_PREFIX));

  t.after(async () => {
    fs.writeFileSync(path.join(root, 'helper-release'), '');
    for (const child of children) if (!child.done) spawnSync('taskkill.exe', ['/pid', String(child.pid), '/t', '/f'], { stdio: 'ignore' });
    const helpers = w.works().flatMap(name => {
      try { const { pid, created } = json(path.join(root, name, 'helper.json')); return [`${pid}:${created}`]; } catch { return []; }
    });
    const stop = await runPowerShell(STOP, { limitMs: waitBudgetMs(), env: { ...env, WS_TEST_ROOT: base, WS_TEST_HELPERS: helpers.join(' ') } });
    for (const child of children) await waitUntil('a test process to end', () => child.done);
    fs.rmSync(base, { recursive: true, force: true, maxRetries: 10 });
    assert.equal(stop.code, 0, stop.stderr);
  });

  for (const [rel, data] of Object.entries({ ...application('1.0.0'), ...USER })) put(target, rel, data);
  fs.mkdirSync(userData, { recursive: true });
  fs.mkdirSync(reports);
  w.configure = healthy => fs.writeFileSync(config, JSON.stringify({ userData, reports, healthy }));
  w.configure(false);

  function start(file, args, { cwd, env: overrides, stdio }) {
    const child = spawn(file, args, { cwd, env: { ...env, ...overrides }, stdio, windowsHide: true });
    Object.assign(child, { done: false, output: '', messages: [] });
    child.on('message', message => child.messages.push(message));
    child.stdout?.on('data', chunk => { child.output += chunk; });
    child.on('error', error => { child.failure ??= error; if (child.pid === undefined) child.done = true; });
    child.on('close', () => { child.done = true; });
    children.push(child);
    return child;
  }

  // A process of the installed program: the app itself, or, when it was not
  // started by the app, a child that the daemon runs on the same executable.
  w.run = () => start(at(target, EXE), [APP, 'run'], { cwd: target, stdio: ['ignore', 'ignore', 'inherit', 'ipc'] });
  w.hold = async (file, cwd) => {
    const release = path.join(base, `release-${children.length}`);
    const child = start(powershell(), ['-NoLogo', '-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass', '-Command', HOLD],
      { cwd, stdio: ['ignore', 'pipe', 'inherit'], env: { WS_TEST_HOLD: file, WS_TEST_RELEASE: release, WS_TEST_PID: String(process.pid) } });
    await waitUntil(`${path.basename(file)} to be held`, () => child.output.includes('held') || child.done);
    assert.ok(!child.done, 'the holder ended early');
    child.release = async () => { fs.writeFileSync(release, ''); assert.equal(await closed(child, 'the holder'), 0); };
    return child;
  };
  w.recover = async ({ paths }) => {
    const child = start('cmd.exe', ['/d', '/c', 'recover.cmd'], { cwd: paths.work, stdio: ['ignore', 'pipe', 'inherit'] });
    await closed(child, 'recover.cmd');
    return child.output;
  };

  w.install = (app, incoming, { waitSeconds, late } = {}) => {
    const zip = path.join(base, `${incoming}.zip`);
    if (!fs.existsSync(zip)) fs.writeFileSync(zip, archive(incoming));
    app.send({ action: 'install', zip, late, options: { userData, outgoing: w.version, incoming, args: ['--require', preload, APP, 'relaunch', config], waitSeconds } });
  };
  w.prepare = async (app, incoming, options) => {
    w.install(app, incoming, options);
    const { plan, binding } = await reply(app, 'ready');
    return { binding, incoming, nonce: plan.nonce, paths: attemptPaths(target, userData, plan.nonce) };
  };
  w.commit = async app => {
    app.send({ action: 'commit' });
    assert.equal(await closed(app, 'the committed app'), 0, JSON.stringify(app.messages));
  };
  w.quit = async app => {
    app.send({ action: 'quit' });
    assert.equal(await closed(app, 'the app'), 0);
  };
  // What the version reported after its maintenance, which outlasts the helper.
  w.report = async (version, attempt) => {
    const file = path.join(reports, `${version}.json`);
    await waitUntil(`${version} to report its start`, () => ({ ok: fs.existsSync(file),
      detail: attempt && fs.existsSync(attempt.paths.log) ? fs.readFileSync(attempt.paths.log, 'utf8') : 'no helper.log' }));
    const report = json(file);
    fs.unlinkSync(file);
    assert.equal(report.error, undefined);
    assert.equal(report.cwd, target);
    if (attempt) {
      // PowerShell may add standard roots at startup. Every caller root must
      // still reach both the updated app and the old app after rollback.
      const roots = value => value.split(';').filter(Boolean).map(dir => path.normalize(dir).toLowerCase().replace(/\\$/, ''));
      const actual = roots(fs.readFileSync(observed, 'utf8'));
      fs.unlinkSync(observed);
      const expected = roots(env.PSModulePath);
      expected.forEach((dir, i) => assert.ok(actual.includes(dir), 'missing caller module root ' + i));
      t.diagnostic(version + ' relaunch preserved ' + expected.length + ' caller roots, received ' + actual.length);
    }
    return report;
  };
  w.relaunch = async version => { // by the user, not by a helper
    const child = start(at(target, EXE), [APP, 'relaunch', config], { cwd: target, stdio: ['ignore', 'ignore', 'inherit'] });
    assert.equal(await closed(child, 'the relaunched app'), 0);
    return w.report(version);
  };
  w.helperGone = identity => waitUntil('the helper to end', async () => {
    const state = await probeProcess(identity, { env });
    return { ok: state === 'gone', detail: state };
  });
  w.assertInstalled = (version, extra) => assert.deepEqual(tree(target), install(version, extra));
  w.assertNeverApplied = ({ paths }) => {
    w.assertInstalled('1.0.0');
    for (const file of [path.join(paths.work, 'journal.jsonl'), paths.backup, path.join(paths.records, 'attempt.json'), paths.log]) {
      assert.ok(!fs.existsSync(file), file);
    }
  };
  w.assertNoTrace = () => {
    assert.deepEqual(w.works(), []);
    assert.deepEqual(fs.readdirSync(path.join(userData, 'portable-updates')), []);
  };
  return w;
}

const incident = (reason, { binding: { nonce, outgoing, incoming }, paths }) =>
  ({ reason, nonce, outgoing, incoming, work: paths.work, backup: paths.backup, log: paths.log });
const journal = ({ paths }) => {
  const file = path.join(paths.work, 'journal.jsonl');
  const lines = fs.existsSync(file) ? fs.readFileSync(file, 'utf8').split('\n').slice(0, -1) : [];
  return lines.map(line => { const entry = JSON.parse(line); return `${entry.op} ${entry.path}`; });
};

test('the late-ready barrier fits the helper that ships', () => {
  const source = fs.readFileSync(SWAP, 'utf8');
  const held = holdReady(source);
  const barrier = held.indexOf("'helper-release'");
  assert.ok(barrier > held.lastIndexOf('Get-Holders $oldPaths') && barrier < held.indexOf('Publish-Json $readyFile'));
  assert.throws(() => holdReady(held.replaceAll('$readyFile', '$other')), /no longer reports ready/);
});

test('native Windows: only the authenticated direct crashpad holder is expected before commit', WINDOWS, async () => {
  const exe = "C:\\App [2]'s $y\\werkschaft-desktop.exe", parent = 1234;
  const command = `"${exe}" --type=crashpad-handler --database=private`;
  const known = { ParentProcessId: parent, ExecutablePath: exe, CommandLine: command };
  const cases = [
    { ...known, expected: true },
    { ...known, CommandLine: `${exe} --type=crashpad-handler`, expected: true },
    { ...known, CommandLine: `"${exe}" "--type=crashpad-handler" --database=private`, expected: true },
    { ...known, ExecutablePath: exe.toUpperCase(), CommandLine: command.replace(exe, exe.toUpperCase()), expected: true },
    { ...known, ParentProcessId: parent + 1, expected: false },
    { ...known, ExecutablePath: `${exe}.other`, expected: false },
    { ...known, CommandLine: `"${exe}.other" --type=crashpad-handler`, expected: false },
    { ...known, CommandLine: `"${exe}" --type=renderer --type=crashpad-handler`, expected: false },
    { ...known, CommandLine: `"${exe}" --type=crashpad-handler-other`, expected: false },
    { ...known, CommandLine: `"${exe}" "--type=crashpad-handler extra"`, expected: false },
    { ...known, CommandLine: `"${exe}" --TYPE=crashpad-handler`, expected: false },
    { ...known, CommandLine: null, expected: false },
    { ...known, ExecutablePath: null, expected: false },
    { absent: true, expected: false },
    { fail: true, expected: false },
  ];
  // Parse the shipped helper, then exercise its predicate with controlled CIM
  // metadata and a real retained process handle. No helper or GUI is launched.
  const script = String.raw`${PS_SETUP}
Import-Module "$PSHOME\Modules\Microsoft.PowerShell.Utility\Microsoft.PowerShell.Utility.psd1" -ErrorAction Stop
$source = [IO.File]::ReadAllText($env:WS_TEST_SWAP)
$tokens = $null; $errors = $null
$ast = [Management.Automation.Language.Parser]::ParseInput($source, [ref]$tokens, [ref]$errors)
if ($errors.Count) { throw ($errors -join '; ') }
$definition = $ast.Find({ param($node) $node -is [Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -eq 'Test-ExpectedCrashpad' }, $true)
if ($null -eq $definition) { throw 'Missing crashpad identification' }
. ([ScriptBlock]::Create($definition.Extent.Text))
$plan = @{ parent = 1234 }
function Get-CimInstance($ClassName, $Filter, $Property) {
  $script:loads++
  if ($ClassName -ne 'Win32_Process' -or $Filter -ne "ProcessId = $PID") { throw 'Wrong process query' }
  if ($script:sample.fail) { throw 'Identification unavailable' }
  if (-not $script:sample.absent) { $script:sample }
}
$results = @(foreach ($sample in (ConvertFrom-Json $env:WS_TEST_CASES)) {
  $script:loads = 0
  $inspected = @{}
  try {
    $first = Test-ExpectedCrashpad $PID $env:WS_TEST_EXE $inspected
    $second = Test-ExpectedCrashpad $PID $env:WS_TEST_EXE $inspected
    @{ first = $first; second = $second; loads = $script:loads }
  } finally {
    foreach ($entry in $inspected.Values) { if ($entry.process) { $entry.process.Dispose() } }
  }
})
ConvertTo-Json -InputObject $results -Compress`;
  const result = await runPowerShell(script, { limitMs: waitBudgetMs(), env: { ...process.env,
    WS_TEST_SWAP: SWAP, WS_TEST_EXE: exe, WS_TEST_CASES: JSON.stringify(cases) } });
  assert.equal(result.code, 0, result.stderr);
  assert.deepEqual(JSON.parse(result.stdout), cases.map(({ expected }) => ({ first: expected, second: expected, loads: 1 })));
});

// Substitute only the copy read by the handoff, leaving the production
// launcher, refusal, cancellation and recovery commands in place.
function faultyHandoff(w, source, spawn) {
  const nonce = 'a'.repeat(32);
  const paths = attemptPaths(w.target, w.userData, nonce);
  fs.mkdirSync(paths.work);
  const result = startHandoff({ nonce, target: w.target, userData: w.userData, env: w.env, cwd: w.root,
    outgoing: w.version, incoming: '1.1.0', oldFiles: FILES[w.version], newFiles: FILES['1.1.0'],
    args: '', pid: process.pid, waitSeconds: 60, updaterPids: () => [], spawn,
    fs: { ...fs, promises: { ...fs.promises, readFile: (file, ...args) =>
      file === SWAP ? Promise.resolve(Buffer.from(source)) : fs.promises.readFile(file, ...args) } } });
  return { result, paths };
}

test('native Windows: entry import failure surfaces in Bootstrap and recover.cmd before any moves', WINDOWS, async t => {
  const w = world(t);
  const source = fs.readFileSync(SWAP, 'utf8').replace('Microsoft.PowerShell.Utility.psd1', 'MissingUtility.psd1');
  let exitCode;
  const { result, paths } = faultyHandoff(w, source, (...args) => spawn(...args).once('exit', code => { exitCode = code; }));
  await assert.rejects(result, error => {
    assert.equal(error.reason, 'handshake');
    assert.equal(error.details.kept, paths.work);
    assert.match(error.details.problem, /helper launch: [\s\S]*Import-Module/i);
    return true;
  });
  assert.ok(Number.isInteger(exitCode) && exitCode !== 0);
  w.assertNeverApplied({ paths });
  assert.ok(!fs.existsSync(path.join(paths.work, 'helper.json')));
  // pause can mask PowerShell's status. Check the error on stderr directly.
  const recovery = spawnSync('cmd.exe', ['/d', '/c', 'recover.cmd'], { cwd: paths.work, env: w.env, windowsHide: true,
    encoding: 'utf8', input: '\r\n', timeout: waitBudgetMs() });
  assert.ifError(recovery.error);
  assert.match(recovery.stderr, /Import-Module/i);
  w.assertNeverApplied({ paths });
  t.diagnostic('Bootstrap exit ' + exitCode + ', import error on Bootstrap and Recover stderr, no moves or helper.log');
});

for (const failure of ['import', 'query']) {
  test('native Windows: CIM ' + failure + ' failure keeps an unknown holder blocked', WINDOWS, async t => {
    const w = world(t), holder = w.run();
    // Prove the fault was reached. An ordinary non-Crashpad child would
    // otherwise give the same refusal even if the injection stopped working.
    const marker = path.join(w.root, 'caught');
    const source = fs.readFileSync(SWAP, 'utf8')
      .replace('} catch { } # Unknown identity', "} catch { [IO.File]::WriteAllText($env:WS_TEST_CAUGHT, $_.FullyQualifiedErrorId) } # Unknown identity");
    const broken = failure === 'import' ? source.replace('CimCmdlets.psd1', 'MissingCim.psd1') :
      source.replace('$info = Get-CimInstance', "function Get-CimInstance { throw 'TestQueryFailure' }\n      $info = Get-CimInstance");
    w.env.WS_TEST_CAUGHT = marker;
    const { result } = faultyHandoff(w, broken);
    await assert.rejects(result, { reason: 'blocked', details: { name: path.parse(EXE).name, pid: holder.pid } });
    assert.match(fs.readFileSync(marker, 'utf8'), failure === 'import' ? /ImportModuleCommand/ : /TestQueryFailure/);
    w.assertInstalled('1.0.0');
    w.assertNoTrace();
    await w.quit(holder);
  });
}

test('native Windows: two updates in a row replace only owned files, and only the confirmed one gives up its backup', WINDOWS, async t => {
  const w = world(t);
  const original = fileId(at(w.target, EXE));
  async function update(incoming) {
    const app = w.run();
    const attempt = await w.prepare(app, incoming);
    await w.commit(app);
    const report = await w.report(incoming, attempt);
    assert.equal(report.nonce, attempt.nonce);
    assert.deepEqual(report.incidents, []);
    w.assertInstalled(incoming);
    w.version = incoming;
    return attempt;
  }

  const first = await update('1.1.0');
  assert.equal(fileId(at(first.paths.backup, EXE)), original, 'the running program itself was moved aside');
  assert.notEqual(fileId(at(w.target, EXE)), original);
  const kept = tree(first.paths.work);
  assert.deepEqual(tree(first.paths.backup), treeOf(application('1.0.0')));

  w.configure(true);
  const second = await update('1.2.0');
  assert.ok(!fs.existsSync(second.paths.work));
  assert.ok(!fs.existsSync(second.paths.records));
  assert.deepEqual(w.works(), [path.basename(first.paths.work)]);
  assert.deepEqual(tree(first.paths.work), kept, 'another update\'s confirmation says nothing about this backup');
  assert.ok(fs.existsSync(path.join(first.paths.records, 'launched.json')));
});

test('native Windows: an app that quits without committing is not updated', WINDOWS, async t => {
  const w = world(t), app = w.run();
  const attempt = await w.prepare(app, '1.1.0');
  await w.quit(app);
  await w.helperGone(attempt.binding);
  w.assertNeverApplied(attempt);
  assert.ok(!fs.existsSync(path.join(attempt.paths.work, 'cancel.json')), 'the helper decided this alone');
  assert.deepEqual((await w.relaunch('1.0.0')).incidents, []);
  w.assertNoTrace();
});

test('native Windows: a helper that is never told to commit gives up while the app stays open', WINDOWS, async t => {
  const w = world(t), app = w.run();
  const attempt = await w.prepare(app, '1.1.0', { waitSeconds: 1 });
  await w.helperGone(attempt.binding);
  w.assertNeverApplied(attempt);
  app.send({ action: 'commit' });
  assert.equal((await reply(app, 'refused')).reason, 'handshake');
  app.send({ action: 'cancel' });
  assert.equal((await reply(app, 'cancelled')).removed, true);
  w.assertInstalled('1.0.0');
  w.assertNoTrace();
  await w.quit(app);
});

test('native Windows: a helper that is ready only after the timeout and the quit changes nothing', WINDOWS, async t => {
  const w = world(t), app = w.run();
  w.install(app, '1.1.0', { late: true });
  // commit.json.tmp is the last file the app writes before it waits for ready.
  await waitUntil('the helper to be held just before ready', () => app.done || (fs.existsSync(path.join(w.root, 'helper-held')) &&
    w.works().some(name => fs.existsSync(path.join(w.root, name, 'commit.json.tmp')))));
  assert.ok(!app.done);
  app.send({ action: 'expire' });
  const { reason, details } = await reply(app, 'refused');
  assert.equal(reason, 'handshake', JSON.stringify(details));
  assert.match(details.problem, /did not get ready/);
  assert.deepEqual(w.works(), [path.basename(details.kept)], 'the files of a helper that may still run are kept');
  const paths = attemptPaths(w.target, w.userData, path.basename(details.kept).slice(WORK_PREFIX.length));
  const ready = path.join(paths.work, 'ready.json'), helper = json(path.join(paths.work, 'helper.json'));
  assert.ok(fs.existsSync(path.join(paths.work, 'cancel.json')));
  assert.ok(!fs.existsSync(ready));
  assert.equal(await probeProcess(helper), 'alive');

  await w.quit(app);
  fs.writeFileSync(path.join(w.root, 'helper-release'), '');
  await w.helperGone(helper);
  assert.equal(json(ready).pid, helper.pid, 'it did become ready');
  assert.equal(json(ready).problem, null);
  w.assertNeverApplied({ paths });
  assert.deepEqual((await w.relaunch('1.0.0')).incidents, []);
  w.assertNoTrace();
});

test('native Windows: a child on the installed program blocks by name and id, a program using portable-data does not', WINDOWS, async t => {
  const w = world(t, { portableData: true });
  const holder = await w.hold(at(w.target, 'portable-data/profile'), at(w.target, 'portable-data'));
  const pi = w.run(), app = w.run();
  w.install(app, '1.1.0');
  const { reason, details } = await reply(app, 'refused');
  assert.equal(reason, 'blocked', JSON.stringify(details));
  assert.deepEqual(details, { name: path.parse(EXE).name, pid: pi.pid });
  w.assertInstalled('1.0.0');
  w.assertNoTrace();

  // Neither was stopped, and the open app can try again.
  assert.ok(!pi.done && !holder.done);
  await w.quit(pi);
  const attempt = await w.prepare(app, '1.1.0');
  await w.commit(app);
  const report = await w.report('1.1.0', attempt);
  assert.equal(report.nonce, attempt.nonce);
  assert.deepEqual(report.incidents, []);
  w.assertInstalled('1.1.0');
  assert.ok(!holder.done);
  await holder.release();
});

test('native Windows: a failure at the last of many moves undoes them all and the old version reports it', WINDOWS, async t => {
  const w = world(t), app = w.run();
  const attempt = await w.prepare(app, '1.1.0');
  // A user file that appears after every check, where the last file belongs.
  put(w.target, LAST, 'mine');
  await w.commit(app);
  const report = await w.report('1.0.0', attempt);
  assert.equal(report.nonce, null, 'the old version is not the start of an update');
  assert.deepEqual(report.incidents, [incident('failed', attempt)]);
  w.assertInstalled('1.0.0', { [LAST]: 'mine' });
  assert.deepEqual(journal(attempt), [...FILES['1.0.0'].map(rel => `out ${rel}`), ...FILES['1.1.0'].map(rel => `in ${rel}`)]);
  assert.deepEqual(tree(attempt.paths.staged), treeOf(application('1.1.0')));
  assert.deepEqual(json(path.join(attempt.paths.records, 'failure.json')), { ...attempt.binding, reason: 'failed' });
  assert.ok(!fs.existsSync(path.join(attempt.paths.records, 'launched.json')));
  assert.match(fs.readFileSync(attempt.paths.log, 'utf8'), /Update failed: /);
});

test('native Windows: a staged file that is gone at the last move is not journaled, and the old version returns', WINDOWS, async t => {
  const w = world(t), app = w.run();
  const original = fileId(at(w.target, EXE));
  const attempt = await w.prepare(app, '1.1.0');
  // Gone after every check, as when security software removes it.
  fs.unlinkSync(at(attempt.paths.staged, LAST));
  await w.commit(app);
  const report = await w.report('1.0.0', attempt);
  assert.equal(report.nonce, null);
  assert.deepEqual(report.incidents, [incident('failed', attempt)]);
  w.assertInstalled('1.0.0');
  assert.equal(fileId(at(w.target, EXE)), original);
  assert.deepEqual(journal(attempt), [...FILES['1.0.0'].map(rel => `out ${rel}`),
    ...FILES['1.1.0'].slice(0, -1).map(rel => `in ${rel}`), 'mkdir resources/app/lib']);
  const { [LAST]: gone, ...left } = application('1.1.0');
  assert.deepEqual(tree(attempt.paths.staged), { ...treeOf(left), 'resources/app/lib/': 'directory' });
  assert.deepEqual(json(path.join(attempt.paths.records, 'failure.json')), { ...attempt.binding, reason: 'failed' });
  assert.ok(!fs.existsSync(path.join(attempt.paths.records, 'launched.json')));
  const log = fs.readFileSync(attempt.paths.log, 'utf8');
  assert.match(log, /Update failed: The file to move is missing: .*main\.cjs/);
  assert.doesNotMatch(log, /Not restored: /);
});

for (const [state, stoppedAt] of [['that still starts', LAST], ['without a program', EXE]]) {
  test(`native Windows: recovery repairs an install ${state} after its helper was killed`, WINDOWS, async t => {
    const w = world(t), app = w.run();
    const attempt = await w.prepare(app, '1.1.0');
    const { paths, binding } = attempt;
    const record = name => path.join(paths.records, name);
    // The helper announces this move and then retries it for ten seconds.
    const holder = await w.hold(at(paths.staged, stoppedAt), w.root);
    await w.commit(app);
    await waitUntil(`the helper to wait for ${stoppedAt}`, () => ({ ok: journal(attempt).at(-1) === `in ${stoppedAt}`, detail: journal(attempt).join(', ') }));
    process.kill(binding.pid);
    await w.helperGone(binding);
    await holder.release();
    for (const name of ['launched.json', 'failure.json']) assert.ok(!fs.existsSync(record(name)), name);
    assert.deepEqual(tree(paths.backup), treeOf(application('1.0.0')));
    assert.equal(fs.existsSync(at(w.target, EXE)), stoppedAt !== EXE);
    const steps = fs.readFileSync(paths.log, 'utf8');
    assert.ok(steps.includes(path.join(paths.work, 'recover.cmd')), 'the way back is written down outside the install');
    if (stoppedAt !== EXE) assert.deepEqual((await w.relaunch('1.1.0')).incidents, [incident('interrupted', attempt)]);

    // A file the update does not know stops recovery before it changes anything.
    put(w.target, 'locales/en-US.pak', 'mine');
    const partial = tree(w.target), work = tree(paths.work);
    assert.match(await w.recover(attempt), /Nothing was changed\. locales\/en-US\.pak: another file is in its place/);
    assert.deepEqual(tree(w.target), partial);
    assert.deepEqual(tree(paths.work), work);
    assert.ok(!fs.existsSync(record('failure.json')));

    fs.renameSync(at(w.target, 'locales/en-US.pak'), at(w.target, 'mine.pak'));
    put(paths.backup, 'mine.txt', 'mine');
    for (let run = 0; run < 2; run++) {
      assert.match(await w.recover(attempt), /The previous version is back/);
      w.assertInstalled('1.0.0', { 'mine.pak': 'mine' });
      assert.equal(fs.readFileSync(at(paths.backup, 'mine.txt'), 'utf8'), 'mine');
      assert.deepEqual(json(record('failure.json')), { ...binding, reason: 'failed' });
    }

    // Without a confirmed start the next one reports it and keeps everything.
    const kept = tree(paths.work), log = fs.readFileSync(paths.log, 'utf8');
    assert.ok(log.startsWith(steps));
    assert.equal(log.split('Recovery put the previous version back.').length, 3);
    assert.deepEqual((await w.relaunch('1.0.0')).incidents, [incident('failed', attempt)]);
    assert.deepEqual(tree(paths.work), kept);
    assert.equal(fs.readFileSync(paths.log, 'utf8'), log);
  });
}
