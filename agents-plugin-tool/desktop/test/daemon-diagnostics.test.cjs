'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const d = require('../electron/diagnostics.cjs');

test('createDiagnostics has diagnostics.rs field order and nulls', () => {
  const value = d.createDiagnostics('Could not start', { logPath: '/Users/alice/Library/Logs/w.log', home: '/Users/alice', platform: 'darwin' });
  assert.deepEqual(Object.keys(value), ['reason', 'variant', 'tree', 'path', 'detail', 'bundledVersion', 'lkg', 'lkgVersion',
    'minorFloor', 'floorBlocked', 'exitCode', 'stderrTail', 'logPath']);
  assert.equal(value.lkg, 'not-tried');
  assert.equal(value.floorBlocked, false);
  assert.equal(value.logPath, '~/Library/Logs/w.log');
  assert.equal(d.report(value), JSON.stringify(value, null, 2));
});

test('redaction removes the home directory, case-insensitively on Windows', () => {
  assert.equal(d.redactWith('at /Users/alice/x and /Users/alice', '/Users/alice', 'darwin'), 'at ~/x and ~');
  assert.equal(d.redactWith('C:\\USERS\\Alice\\a and C:/Users/Alice/b', 'C:\\Users\\Alice', 'win32'), '~\\a and ~/b');
  assert.equal(d.redactWith('/home/x', null, 'linux'), '/home/x');
});

test('redaction removes credentials and long hex runs', () => {
  const token = 'ab'.repeat(32);
  assert.equal(d.redactWith(`token=${token} next`, null, 'darwin'), 'token=[REDACTED] next');
  assert.equal(d.redactWith('Authorization: Bearer abc.def ok', null, 'darwin'), 'Authorization: [REDACTED] ok');
  assert.equal(d.redactWith('{"password":"hunter 2","x":1}', null, 'darwin'), '{"password":"[REDACTED]","x":1}');
  assert.equal(d.redactWith('cookie: ws_session=abc; other', null, 'darwin'), 'cookie: [REDACTED]; other');
  assert.equal(d.redactWith(`sha ${token}`, null, 'darwin'), 'sha [REDACTED]');
  assert.equal(d.redactWith(`x${token}`, null, 'darwin'), `x${token}`, 'hex glued to a word stays');
  assert.equal(d.redactWith('tokens are fine', null, 'darwin'), 'tokens are fine');
});

test('starter adds the exit code and a redacted, bounded stderr tail', () => {
  const value = d.createDiagnostics('x', { home: '/Users/alice', platform: 'darwin' });
  const big = Buffer.concat([Buffer.alloc(d.STDERR_TAIL, 'a'), Buffer.from(' /Users/alice/log secret=xyz\n')]);
  d.starter(value, 3, big, { home: '/Users/alice', platform: 'darwin' });
  assert.equal(value.exitCode, 3);
  assert.ok(Buffer.byteLength(value.stderrTail) <= d.STDERR_TAIL);
  assert.match(value.stderrTail, / ~\/log secret=\[REDACTED\]\n$/);
  d.starter(value, null, Buffer.from('  \n'), { home: '/Users/alice', platform: 'darwin' });
  assert.equal(value.stderrTail, null);
  assert.equal(value.exitCode, null);
});

test('tail starts on a UTF-8 character boundary', () => {
  const bytes = Buffer.from('xé€');
  assert.equal(d.tail(bytes, 4), '€');
  assert.equal(d.tail(bytes, 5), 'é€');
});

test('redact uses HOME, then USERPROFILE, ignoring tiny homes', () => {
  assert.equal(d.redact('/Users/bob/a', { env: { HOME: '/Users/bob' }, platform: 'darwin' }), '~/a');
  assert.equal(d.redact('C:\\Users\\bob\\a', { env: { USERPROFILE: 'C:\\Users\\bob' }, platform: 'win32' }), '~\\a');
  assert.equal(d.redact('/a/b', { env: { HOME: '/a' }, platform: 'darwin' }), '/a/b');
});
