'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { EventEmitter } = require('node:events');
const identity = require('../electron/identity.cjs');
const { scrubText, latestDump, crashPayload, installDiagnostics } = require('../electron/crash-diagnostics.cjs');

function temporaryPaths(t) {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'ws-crash-'));
  t.after(() => fs.rmSync(root, { recursive: true, force: true }));
  return identity.paths(root);
}

test('Crashpad follows the local and portable Windows identity, separate from Chromium session data', () => {
  for (const portableData of [null, 'Z:\\app\\portable-data']) {
    const root = identity.userDataDir({ platform: 'win32', env: { LOCALAPPDATA: 'Z:\\local' }, portableData });
    const paths = identity.paths(root);
    const expected = portableData ? 'Z:\\app\\portable-data\\userData' : 'Z:\\local\\dev.werkschaft.desktop';
    assert.equal(paths.crashDumps, expected + '\\Crashpad');
    assert.notEqual(paths.crashDumps, paths.sessionData);
  }
});

test('an unexpected Crashpad path fails closed, keeps startup diagnostics and never starts the reporter', t => {
  const paths = temporaryPaths(t);
  const app = Object.assign(new EventEmitter(), {
    getVersion: () => '1.0.0', setPath() {}, getPath: () => paths.logs,
  });
  const proc = Object.assign(new EventEmitter(), { versions: { electron: '41', chrome: '146' } });
  const log = [], starts = [];
  const dispose = installDiagnostics({
    app, process: proc, paths, crashReporter: { start: options => starts.push(options) },
    log: line => log.push(JSON.parse(line)), fatal: () => assert.fail('unexpected fatal exit'),
  });
  t.after(dispose);
  assert.deepEqual(starts, []);
  assert.deepEqual(log.map(row => row.event), ['starting', 'Crashpad initialization failed']);
  app.emit('child-process-gone', {}, { type: 'Utility', name: 'token=privateValue', serviceName: 'Cookie: sid=privateValue' });
  assert.equal(log.at(-1).processType, 'Utility');
  assert.doesNotMatch(JSON.stringify(log), /privateValue/);
});

test('the latest dump is a sanitized filename selected by mtime across Crashpad layouts', async t => {
  const { crashDumps } = temporaryPaths(t);
  assert.equal(await latestDump(crashDumps), null);
  function write(file, mtime) {
    const target = path.join(crashDumps, file);
    fs.mkdirSync(path.dirname(target), { recursive: true });
    fs.writeFileSync(target, 'opaque dump bytes');
    fs.utimesSync(target, mtime, mtime);
  }
  write('reports/metadata.json', 400);
  write('unrelated/skipped.dmp', 500);
  assert.equal(await latestDump(crashDumps), null);
  write('old.dmp', 100);
  assert.equal(await latestDump(crashDumps), 'old.dmp');
  write('reports/new.DMP', 300);
  write('pending/older.dmp', 200);
  assert.equal(await latestDump(crashDumps), 'new.DMP');
  const file = path.join(crashDumps, 'reports', 'new.DMP');
  assert.equal(crashPayload({}, crashDumps, file).latestDump, 'new.DMP');
  write('completed/token=privateValue.dmp', 600);
  const name = await latestDump(crashDumps);
  assert.ok(name);
  assert.doesNotMatch(name, /privateValue|completed/);
  const details = { reason: 'Bearer privateValue', exitCode: 'invalid' };
  assert.equal(crashPayload(details, crashDumps).latestDump, null);
  const record = crashPayload(details, crashDumps, name);
  assert.equal(record.exitCode, null);
  assert.ok(record.latestDump);
  assert.doesNotMatch(JSON.stringify(record), /privateValue|opaque dump bytes/);
});

test('Crashpad limits concurrent stats and still inspects the entire directory', async t => {
  const { crashDumps } = temporaryPaths(t);
  fs.mkdirSync(crashDumps);
  for (let i = 1; i <= 16; i++) {
    const file = path.join(crashDumps, i + '.dmp');
    fs.writeFileSync(file, '');
    fs.utimesSync(file, i, i);
  }
  let active = 0, peak = 0;
  const stat = fs.promises.stat;
  const calls = t.mock.method(fs.promises, 'stat', async file => {
    peak = Math.max(peak, ++active);
    try { return await stat(file); }
    finally { active--; }
  });
  assert.equal(await latestDump(crashDumps), '16.dmp');
  assert.equal(calls.mock.callCount(), 16);
  assert.ok(peak <= 4, 'peak concurrent stats: ' + peak);
});

test('standalone credentials are masked without discarding surrounding diagnostics', () => {
  for (const prefix of ['sk-', 'ghp_', 'AIza']) {
    const value = prefix + 'z'.repeat(36);
    assert.equal(scrubText('failed ' + value + ' again'), 'failed [redacted] again');
  }
});

test('redaction keeps safe reasons and removes embedded credentials, query strings, headers and line breaks', () => {
  assert.equal(scrubText('oom'), 'oom');
  for (const value of [
    'load https://user:privateValue@example.test/session?token=privateValue#privateValue',
    'at /s/path?login=privateValue', 'user:privateValue@example.test', 'Bearer privateValue',
    'Cookie: first=privateValue; second=privateValue', 'Set-Cookie: key=privateValue',
    'Authorization: Basic privateValue', '{"nested":{"session_key":"privateValue"}}',
    'line\r\nbreak\u2028token=privateValue',
  ]) assert.doesNotMatch(scrubText(value), /privateValue|[\r\n\u2028]/);
});

test('crash log redaction covers embedded HTML, screenshot cookies and short Basic credentials', () => {
  const samples = [
    '<input type="password" value="privateValue">',
    '<script>privateValue</script>', '<style>privateValue</style>',
    'ws_dashboard_screenshot_render=privateValue',
    'Basic abcdef; trailing',
    'Basic ajph; trailing', // base64 for j:a
  ];
  assert.deepEqual(samples.filter(text => /privateValue|abcdef|ajph/.test(scrubText(text))), []);
});

test('ordinary diagnostic prose and punctuation survive scrubbing', () => {
  for (const message of [
    'exit code: 1', 'state: failed', 'basic check failed', 'digest mismatch',
    'Retry? crash #123', 'code: unavailable', 'login: failed',
    '{"event":"failed","exitCode":1,"reason":"digest mismatch"}',
  ]) assert.equal(scrubText(message), message);
});

test('simple secret fields are masked locally while ambiguous credentials fail closed', () => {
  const event = {
    event: 'failed', exitCode: 1, reason: 'basic check failed',
    token: 'privateValue', state: 'privateValue', nested: { session_key: 'privateValue' },
  };
  assert.deepEqual(JSON.parse(scrubText(JSON.stringify(event))), {
    ...event, token: '[REDACTED]', state: '[redacted]', nested: { session_key: '[redacted]' },
  });
  assert.equal(scrubText('token=privateValue; exit code: 1; state: failed'),
    'token=[REDACTED]; exit code: 1; state: failed');
  for (const message of [
    'code=privateValue', '{"state":"privateValue"}', 'Basic privateValue',
    'Digest username=privateValue, response=privateValue',
    'Basic privateValue; exit code: 1', 'Digest privateValue',
    'token=privateValue extraPrivateValue', 'token={"nested":"privateValue"}',
    'token="privateValue', 'Authorization: Basic privateValue',
    'Cookie: first=privateValue; second=privateValue',
    'at /path?code=privateValue', 'at /path#state=privateValue',
    '{"token":"escaped \\"privateValue\\""}',
    'eyJprivateValue.abcdef.signature', 'user:privateValue@example.test',
  ]) assert.doesNotMatch(scrubText(message), /privateValue|extraPrivateValue/);
  assert.equal(scrubText('x'.repeat(100_000)).length, 16_384);
});
