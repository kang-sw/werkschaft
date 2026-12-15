'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const shellLog = require('../electron/shell-log.cjs');

const tempDir = () => path.join(fs.mkdtempSync(path.join(os.tmpdir(), 'ws-shell-log-')), 'logs');
const sink = () => {
  const lines = [];
  return { lines, write: (text) => { lines.push(text); return true; } };
};

test('timestamp is RFC 3339 UTC to the second', () => {
  assert.equal(shellLog.timestamp(Date.UTC(2026, 10, 29, 8, 9, 10, 987)), '2026-11-29T08:09:10Z');
  assert.equal(shellLog.timestamp(0), '1970-01-01T00:00:00Z');
});

test('one line per call to the file and to stderr', () => {
  const directory = tempDir();
  const stderr = sink();
  const log = shellLog.createShellLog({ directory, now: () => Date.UTC(2026, 0, 2, 3, 4, 5), stderr });
  log('Connecting', 'to', { port: 1 });
  log(new Error('boom'));
  log.close();
  assert.equal(log.path, path.join(directory, 'shell.log'));
  assert.equal(fs.readFileSync(log.path, 'utf8'),
    '[2026-01-02T03:04:05Z] Connecting to {"port":1}\n[2026-01-02T03:04:05Z] boom\n');
  assert.deepEqual(stderr.lines, ['Werkschaft: Connecting to {"port":1}\n', 'Werkschaft: boom\n']);
  log('after close');
  assert.equal(stderr.lines.length, 3, 'stderr still gets lines after close');
});

test('an existing log is appended to', () => {
  const directory = tempDir();
  fs.mkdirSync(directory, { recursive: true });
  fs.writeFileSync(path.join(directory, 'shell.log'), 'old\n');
  const log = shellLog.createShellLog({ directory, now: () => 0, stderr: sink() });
  log('new');
  log.close();
  assert.equal(fs.readFileSync(path.join(directory, 'shell.log'), 'utf8'), 'old\n[1970-01-01T00:00:00Z] new\n');
});

test('at 256 KiB the file rotates to shell.log.1, keeping at most two segments', () => {
  const directory = tempDir();
  const file = new shellLog.Log(directory);
  const line = 'x'.repeat(1023); // 1 KiB with the newline
  for (let i = 0; i < 256; i++) file.append(line);
  assert.equal(file.size, shellLog.SEGMENT);
  assert.ok(!fs.existsSync(path.join(directory, 'shell.log.1')));
  file.append('first of the second segment');
  assert.equal(fs.statSync(path.join(directory, 'shell.log.1')).size, shellLog.SEGMENT);
  assert.equal(fs.readFileSync(path.join(directory, 'shell.log'), 'utf8'), 'first of the second segment\n');
  for (let i = 0; i < 256; i++) file.append(line);
  file.closeHandle();
  assert.deepEqual(fs.readdirSync(directory).sort(), ['shell.log', 'shell.log.1']);
  assert.ok(fs.readFileSync(path.join(directory, 'shell.log.1'), 'utf8').startsWith('first of the second segment\n'));
});

test('a failed rename keeps appending to the current file', () => {
  const directory = tempDir();
  const failingFs = { ...fs, renameSync: () => { throw new Error('locked'); } };
  const file = new shellLog.Log(directory, failingFs);
  file.size = shellLog.SEGMENT; // pretend full
  file.append('kept');
  file.closeHandle();
  assert.equal(file.size, 'kept\n'.length, 'the count restarts, so the next rotation waits a whole segment');
  assert.equal(fs.readFileSync(path.join(directory, 'shell.log'), 'utf8'), 'kept\n');
});

test('an unopenable directory still logs to stderr', () => {
  const stderr = sink();
  const failingFs = { ...fs, mkdirSync: () => { throw new Error('read-only'); } };
  const log = shellLog.createShellLog({ directory: '/nonexistent/x', fs: failingFs, stderr });
  assert.equal(log.path, null);
  log('still here');
  assert.match(stderr.lines[0], /Could not open the shell log: read-only/);
  assert.equal(stderr.lines[1], 'Werkschaft: still here\n');
});

test('file and stderr scrub split headers, nested credentials, URL tokens and log injection', t => {
  const directory = tempDir(), stderr = sink();
  t.after(() => fs.rmSync(path.dirname(directory), { recursive: true, force: true }));
  const log = shellLog.createShellLog({ directory, stderr, now: () => 0 });
  t.after(() => log.close());
  log('Authorization:', 'Bearer', 'privateValue');
  log(new Error('load https://user:privateValue@host.invalid/s?token=privateValue'));
  log({ nested: { Cookie: 'sid=privateValue; secondary=privateValue' } });
  log('crashed\r\ninjected');
  const event = { event: 'render-process-gone', processType: 'renderer', reason: 'oom', exitCode: -9 };
  log(JSON.stringify(event));
  log.close();
  for (const sink of [fs.readFileSync(log.path, 'utf8'), stderr.lines.join('')]) {
    assert.doesNotMatch(sink, /privateValue|\r/);
    const lines = sink.trimEnd().split('\n');
    assert.equal(lines.length, 5);
    const last = lines.at(-1);
    assert.deepEqual(JSON.parse(last.slice(last.indexOf('{'))), event);
  }
});

test('file and stderr retain diagnostic JSON and prose alongside masked secrets', t => {
  const directory = tempDir(), stderr = sink();
  t.after(() => fs.rmSync(path.dirname(directory), { recursive: true, force: true }));
  const log = shellLog.createShellLog({ directory, stderr, now: () => 0 });
  t.after(() => log.close());
  const prose = 'exit code: 1; state: failed; basic check failed; digest mismatch? #123';
  log(prose);
  log('failed', ...['sk-', 'ghp_', 'AIza'].map(prefix => prefix + 'z'.repeat(36)));
  log({ event: 'failed', exitCode: 1, reason: 'digest mismatch', token: 'privateValue' });
  log.close();
  for (const output of [fs.readFileSync(log.path, 'utf8'), stderr.lines.join('')]) {
    assert.doesNotMatch(output, /privateValue/);
    const lines = output.trimEnd().split('\n');
    assert.ok(lines[0].endsWith(prose));
    assert.ok(lines[1].endsWith('failed [redacted] [redacted] [redacted]'));
    assert.doesNotMatch(output, /z{36}/);
    assert.deepEqual(JSON.parse(lines[2].slice(lines[2].indexOf('{'))), {
      event: 'failed', exitCode: 1, reason: 'digest mismatch', token: '[REDACTED]',
    });
  }
});
