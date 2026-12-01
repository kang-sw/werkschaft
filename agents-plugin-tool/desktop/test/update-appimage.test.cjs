'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { spawn } = require('node:child_process');
const { EventEmitter } = require('node:events');
const { tmp } = require('./runtime-harness.cjs');
const { appImageBytes } = require('./e1-fakes.cjs');
const image = require('../electron/update-appimage.cjs');
const { detectBundleType } = require('../electron/update-install.cjs');

function fakeSpawn(calls, failure) {
  return (file, args, options) => {
    calls.push({ file, args, options });
    const child = new EventEmitter(); child.unref = () => {};
    setImmediate(() => child.emit(failure ? 'error' : 'spawn', failure));
    return child;
  };
}

test('AppImage detection requires mounted marker and actual APPIMAGE path, never process.execPath', () => {
  const target = '/apps/Werkschaft.AppImage', resourcesDir = '/tmp/.mount_Werk/resources';
  let marker = 'appimage\n';
  const io = { readFileSync(file) { assert.equal(file, resourcesDir + '/bundle-type'); return marker; },
    lstatSync: file => ({ isFile: () => file === target }) };
  const options = { platform: 'linux', execPath: '/tmp/.mount_Werk/usr/bin/werkschaft-desktop', resourcesDir, env: { APPIMAGE: target }, fs: io };
  assert.equal(detectBundleType(options), 'appimage');
  for (const APPIMAGE of [undefined, 'relative.AppImage', '/missing.AppImage', resourcesDir]) {
    assert.equal(detectBundleType({ ...options, env: { APPIMAGE } }), null);
  }
  marker = 'app';
  assert.equal(detectBundleType(options), null);
});

test('AppImage architecture, ELF class and type-2 marker are validated before any writes', async t => {
  image.validateAppImage(appImageBytes());
  for (const mutate of [b => { b[4] = 1; }, b => b.writeUInt16LE(183, 18), b => { b[10] = 1; }, b => { b[0] = 0; }]) {
    const bytes = appImageBytes(); mutate(bytes);
    await assert.rejects(image.installAppImage({ bytes, env: {}, spawn() { assert.fail('no spawn'); } }), /x64 type-2 AppImage/);
  }
  await assert.rejects(image.installAppImage({ bytes: appImageBytes(), env: {} }), /installed AppImage path/);
});

test('detached AppImage handoff stages beside installed image, retains state, inherits cache choice', { skip: process.platform === 'win32' }, async t => {
  const root = tmp(t, 'desktop-update-'), target = path.join(root, 'Werkschaft.AppImage');
  fs.writeFileSync(target, 'old image');
  const cache = path.join(root, 'shared-cache'), data = path.join(root, 'userData');
  fs.mkdirSync(cache); fs.mkdirSync(data); fs.writeFileSync(path.join(data, 'profile'), 'keep');
  const env = { APPIMAGE: target, APPDIR: '/tmp/old-mount', WS_CACHE_HOME: 'shared-cache' };
  const calls = [];
  const result = await image.installAppImage({ bytes: appImageBytes(), env, cwd: root, spawn: fakeSpawn(calls), args: ['a b', "quote'arg"] });
  assert.equal(result.plan.target, target);
  assert.equal(path.dirname(result.plan.work), root);
  assert.deepEqual(fs.readFileSync(result.plan.staged), appImageBytes());
  assert.ok(fs.statSync(result.plan.staged).mode & 0o111);
  assert.equal(calls[0].file, '/bin/sh');
  assert.deepEqual(calls[0].args, [result.helper]);
  assert.equal(calls[0].options.detached, true);
  assert.equal(calls[0].options.env.WS_CACHE_HOME, cache);
  assert.equal(env.WS_CACHE_HOME, 'shared-cache');
  assert.equal(fs.readFileSync(target, 'utf8'), 'old image', 'no swap in running process');
  assert.deepEqual(fs.readdirSync(cache), []);
  assert.equal(fs.readFileSync(path.join(data, 'profile'), 'utf8'), 'keep');
  const script = fs.readFileSync(result.helper, 'utf8');
  assert.match(script, /while kill -0/); assert.match(script, /remaining=120/);
  assert.match(script, /unset APPDIR ARGV0/);
  assert.match(script, /set -- 'a b' 'quote'\\''arg'/);
});

test('failed AppImage helper spawn cleans only new staging, leaving old image and data', { skip: process.platform === 'win32' }, async t => {
  const root = tmp(t, 'desktop-update-'), target = path.join(root, 'Werkschaft.AppImage'); fs.writeFileSync(target, 'old');
  await assert.rejects(image.installAppImage({ bytes: appImageBytes(), env: { APPIMAGE: target },
    spawn: fakeSpawn([], new Error('spawn refused')) }), /spawn refused/);
  assert.deepEqual(fs.readdirSync(root), ['Werkschaft.AppImage']);
  assert.equal(fs.readFileSync(target, 'utf8'), 'old');
});

async function runScript(file, env = process.env) {
  const child = spawn('/bin/sh', [file], { env, stdio: ['ignore', 'pipe', 'pipe'] });
  let output = '';
  child.stdout.on('data', b => { output += b; }); child.stderr.on('data', b => { output += b; });
  return new Promise((resolve, reject) => { child.once('error', reject); child.once('exit', code => resolve({ code, output })); });
}

function swapFixture(t, next) {
  const root = tmp(t, 'desktop-update-'), work = path.join(root, 'update'), target = path.join(root, "Werkschaft's app.AppImage"), marker = path.join(root, 'launched');
  fs.mkdirSync(work);
  const old = `#!/bin/sh\nprintf old > "${marker}"\n`;
  fs.writeFileSync(target, old, { mode: 0o755 });
  const plan = { target, staged: path.join(work, 'next'), backup: path.join(work, 'previous'), work, pid: 2147483647, waitSeconds: 1, args: ['arg with spaces'] };
  if (next !== null) fs.writeFileSync(plan.staged, next || `#!/bin/sh\nprintf '%s' "$1" > "${marker}"\n`, { mode: 0o755 });
  const helper = path.join(work, 'swap.sh'); fs.writeFileSync(helper, image.appImageScript(plan));
  return { root, work, target, marker, old, plan, helper };
}

test('actual POSIX helper swaps and relaunches; failed swap/launch restore old image', { skip: process.platform === 'win32' }, async t => {
  for (const next of ['', null, '#!/bin/sh\nexit 23\n']) {
    const f = swapFixture(t, next);
    const result = await runScript(f.helper);
    assert.equal(result.code, next === '' ? 0 : 1, result.output);
    assert.equal(fs.readFileSync(f.marker, 'utf8'), next === '' ? 'arg with spaces' : 'old');
    if (next === '') assert.equal(fs.existsSync(f.work), false, 'successful helper removes backup and staging');
    else {
      assert.equal(fs.readFileSync(f.target, 'utf8'), f.old);
      assert.equal(fs.existsSync(path.join(f.work, 'failure.txt')), true);
    }
  }
});

test('actual helper timeout never moves a live image; rollback failure retains backup', { skip: process.platform === 'win32' }, async t => {
  const f = swapFixture(t, '');
  fs.writeFileSync(f.helper, image.appImageScript({ ...f.plan, pid: process.pid, waitSeconds: 0 }));
  assert.equal((await runScript(f.helper)).code, 1);
  assert.equal(fs.readFileSync(f.target, 'utf8'), f.old);
  assert.equal(fs.existsSync(f.plan.staged), true);
  const broken = swapFixture(t, null), bin = path.join(broken.root, 'bin'); fs.mkdirSync(bin);
  // Fail replacement and restoration, but let the initial backup move succeed.
  fs.writeFileSync(path.join(bin, 'mv'), `#!/bin/sh\nif [ "$1" != "${broken.target}" ]; then exit 1; fi\nexec /bin/mv "$@"\n`, { mode: 0o755 });
  assert.equal((await runScript(broken.helper, { ...process.env, PATH: bin + ':' + process.env.PATH })).code, 1);
  assert.equal(fs.readFileSync(broken.plan.backup, 'utf8'), broken.old);
  assert.equal(fs.existsSync(broken.work), true);
});
