'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fetcher = require('../electron/runtime-fetch.cjs');
const { manualClock, autoClock, fakeChild } = require('./runtime-harness.cjs');

const H6 = 6 * 60 * 60 * 1000;

test('the first check runs 10 minutes after start, then every 6 h +-10%', async () => {
  const clock = manualClock();
  const randoms = [0, 1, 0.5, 0.25];
  let runs = 0;
  const scheduler = new fetcher.FetchScheduler({ timers: clock.timers, random: () => randoms.shift(), task: async () => { runs++; } });
  scheduler.start();
  scheduler.start(); // idempotent
  assert.equal(clock.queue.size, 1);
  assert.equal(clock.pending()[0].ms, 10 * 60 * 1000);
  const start = clock.now();
  await clock.fireNext();
  assert.equal(runs, 1);
  assert.equal(clock.now() - start, 600000);
  await clock.fireNext();
  await clock.fireNext();
  await clock.fireNext();
  assert.equal(runs, 4);
  assert.deepEqual(scheduler.delays, [600000, Math.round(H6 * 0.9), Math.round(H6 * 1.1), H6, Math.round(H6 * 0.95)]);
  assert.equal(clock.pending()[0].ms, Math.round(H6 * 0.95));
  scheduler.stop();
  assert.equal(clock.queue.size, 0);
});

test('nextDelay stays within 6 h +-10%', () => {
  for (let index = 0; index <= 100; index++) {
    const delay = fetcher.nextDelay(() => index / 100);
    assert.ok(delay >= H6 * 0.9 && delay <= H6 * 1.1, String(delay));
  }
  assert.equal(fetcher.nextDelay(() => -5), Math.round(H6 * 0.9));
  assert.equal(fetcher.nextDelay(() => 7), Math.round(H6 * 1.1));
});

test('a failing task keeps the schedule; stop() cancels it', async () => {
  const clock = manualClock();
  const logs = [];
  const scheduler = new fetcher.FetchScheduler({ timers: clock.timers, random: () => 0.5, log: m => logs.push(m), task: async () => { throw new Error('boom'); } });
  scheduler.start();
  await clock.fireNext();
  assert.match(logs[0], /boom/);
  assert.equal(clock.pending()[0].ms, H6);
  scheduler.stop();
  assert.equal(clock.queue.size, 0);
  scheduler.start();
  assert.equal(clock.pending()[0].ms, 600000, 'a restart begins with the initial delay again');
});

test('a task stopped mid-run schedules nothing more', async () => {
  const clock = manualClock();
  let release;
  const scheduler = new fetcher.FetchScheduler({ timers: clock.timers, task: () => new Promise(resolve => { release = resolve; }) });
  scheduler.start();
  const firing = clock.fireNext();
  scheduler.stop();
  release();
  await firing;
  assert.equal(clock.queue.size, 0);
});

test('fetchArgs builds the exact runtime fetch command line', () => {
  assert.deepEqual(fetcher.fetchArgs({ channel: 'canary', into: '/u/runtime-updates', shellApi: 1, currentVersion: '0.50.1-dev', mcpProtocol: '2025-03-26' }),
    ['runtime', 'fetch', '--json', '--channel', 'canary', '--into', '/u/runtime-updates', '--shell-api', '1',
      '--current-version', '0.50.1-dev', '--mcp-protocol', '2025-03-26']);
  assert.deepEqual(fetcher.fetchArgs({ channel: 'stable', into: 'x', shellApi: 2 }),
    ['runtime', 'fetch', '--json', '--channel', 'stable', '--into', 'x', '--shell-api', '2']);
});

test('channelFrom: setting, environment, default stable', () => {
  assert.equal(fetcher.channelFrom(undefined, {}), 'stable');
  assert.equal(fetcher.channelFrom('canary', {}), 'canary');
  assert.equal(fetcher.channelFrom(() => 'CANARY', {}), 'canary');
  assert.equal(fetcher.channelFrom(undefined, { WERKSCHAFT_RUNTIME_CHANNEL: 'canary' }), 'canary');
  assert.equal(fetcher.channelFrom('nightly', {}), 'stable');
});

test('parseResult takes the last status line', () => {
  const line = { status: 'installed', channel: 'stable', version: '0.51.0', dir: '/d', archive_sha256: 'a', min_shell_api: 1, mcp_protocol: 'p', error: null };
  assert.deepEqual(fetcher.parseResult(`log line\n{"x":1}\n${JSON.stringify(line)}\n`), line);
  assert.equal(fetcher.parseResult('{"status":"weird"}'), null);
  assert.equal(fetcher.parseResult(''), null);
  assert.equal(fetcher.parseResult('[1,2]'), null);
});

test('runFetch spawns with a scrubbed environment and parses stdout', async () => {
  const clock = autoClock();
  const seen = [];
  const spawn = (binary, args, options) => {
    seen.push({ binary, args, options });
    return fakeChild(binary, args, options, () => ({ code: 0, stdout: '{"status":"up-to-date","channel":"stable","version":"0.50.1"}\n', stderr: 'note\n' }), 77);
  };
  const env = { PATH: '/bin', WS_HOSTED_SESSION_KEY: 'secret', WS_MCP_PROJECT_ROOT: '/p' };
  const answer = await fetcher.runFetch({ spawn, binary: '/stage/ws-mcp', args: ['runtime'], cwd: '/stage', env, platform: 'darwin', timers: clock.timers });
  assert.equal(answer.result.status, 'up-to-date');
  assert.equal(answer.exitCode, 0);
  assert.equal(answer.stderr, 'note\n');
  assert.deepEqual(seen[0].options.env, { PATH: '/bin' });
  assert.equal(seen[0].options.windowsHide, true);
  assert.equal(seen[0].options.cwd, '/stage');
});

test('runFetch kills a hung fetch at its timeout and never rejects', async () => {
  const clock = autoClock();
  let child;
  const spawn = (binary, args, options) => (child = fakeChild(binary, args, options, () => ({ hang: true }), 78));
  const start = clock.now();
  const answer = await fetcher.runFetch({ spawn, binary: 'b', args: [], cwd: '.', env: {}, timers: clock.timers, timeoutMs: 1000 });
  assert.equal(child.killed, true);
  assert.equal(answer.result, null);
  assert.equal(answer.exitCode, null);
  assert.equal(clock.now() - start, 1000);
  const refused = await fetcher.runFetch({ spawn: () => { throw new Error('ENOENT'); }, binary: 'b', args: [], timers: clock.timers });
  assert.deepEqual(refused, { result: null, exitCode: null, stderr: 'ENOENT' });
});
