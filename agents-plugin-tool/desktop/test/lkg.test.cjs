'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const lkg = require('../electron/lkg.cjs');
const { fallBack, START_FAILED } = require('../electron/daemon-connect.cjs');
const { createDiagnostics, LkgState } = require('../electron/diagnostics.cjs');
const { tmp } = require('./runtime-harness.cjs');

const shaOf = c => c.repeat(64);
const entry = (stage, version, verified_at, c = 'a') => ({ stage, version, binary_sha256: shaOf(c), verified_at });

test('the index serializes exactly as serde_json::to_vec_pretty', () => {
  const text = lkg.serialize([entry('daemon-AbC123', '0.50.1-dev', 1700000000)]);
  assert.equal(text, [
    '{',
    '  "schema_version": 1,',
    '  "entries": [',
    '    {',
    '      "stage": "daemon-AbC123",',
    '      "version": "0.50.1-dev",',
    `      "binary_sha256": "${shaOf('a')}",`,
    '      "verified_at": 1700000000',
    '    }',
    '  ]',
    '}',
  ].join('\n'));
  assert.equal(lkg.serialize([]), '{\n  "schema_version": 1,\n  "entries": []\n}');
});

test('the index round-trips through record and load', (t) => {
  const stages = tmp(t, 'werkschaft-lkg-');
  assert.equal(lkg.record(stages, entry('daemon-one', '0.50.1', 10)), true);
  assert.deepEqual(lkg.load(stages), [entry('daemon-one', '0.50.1', 10)]);
  assert.equal(fs.existsSync(path.join(stages, 'lkg-index.json.tmp')), false);
  // A Rust-written index (same schema) is read as is.
  fs.writeFileSync(path.join(stages, lkg.INDEX), JSON.stringify({ schema_version: 1, entries: [entry('daemon-rust', '0.49.0', 5, 'B')] }));
  assert.deepEqual(lkg.load(stages), [entry('daemon-rust', '0.49.0', 5, 'B')]);
});

test('RETAIN=2: only the two newest versions are kept, newest first', (t) => {
  const stages = tmp(t, 'werkschaft-lkg-');
  lkg.record(stages, entry('daemon-a', '0.50.0', 1));
  lkg.record(stages, entry('daemon-b', '0.52.0', 2));
  lkg.record(stages, entry('daemon-c', '0.51.0', 3));
  assert.equal(lkg.RETAIN, 2);
  assert.deepEqual(lkg.load(stages).map(e => e.stage), ['daemon-b', 'daemon-c']);
  // One entry per version: a newer stage of a recorded version replaces it.
  lkg.record(stages, entry('daemon-d', '0.52.0', 4, 'd'));
  assert.deepEqual(lkg.load(stages).map(e => e.stage), ['daemon-d', 'daemon-c']);
});

test('a relaunch of a recorded stage writes nothing', (t) => {
  const stages = tmp(t, 'werkschaft-lkg-');
  lkg.record(stages, entry('daemon-a', '0.50.0', 1));
  fs.utimesSync(path.join(stages, lkg.INDEX), new Date(0), new Date(0));
  assert.equal(lkg.record(stages, entry('daemon-a', '0.50.0', 99)), false);
  assert.equal(fs.statSync(path.join(stages, lkg.INDEX)).mtimeMs, 0);
});

test('eligible excludes the failed candidate digest and duplicate stages, newest first', () => {
  const floor = lkg.Floor.at(0, 56);
  const entries = [
    entry('daemon-self', '0.56.1', 3, 'c'),
    entry('daemon-560', '0.56.0', 2, 'b'),
    entry('daemon-560', '0.56.0', 1, 'a'),
    entry('daemon-559', '0.55.9', 4, 'd'),
  ];
  assert.deepEqual(
    lkg.eligible(entries, floor, new Set([shaOf('c').toUpperCase()])).map(e => e.stage),
    ['daemon-560'],
    'the failed 0.56.1 self, the duplicate stage record, and the below-floor 0.55.9 all drop out');
  assert.deepEqual(
    lkg.eligible(entries, lkg.Floor.UNREADABLE).map(e => e.stage), [],
    'a broken floor admits nothing');
});

test('load keeps one record per stage from a duplicated index', (t) => {
  const stages = tmp(t, 'werkschaft-lkg-dup-');
  fs.writeFileSync(path.join(stages, lkg.INDEX), JSON.stringify({
    schema_version: 1,
    entries: [entry('daemon-a', '0.50.0', 1), entry('daemon-a', '0.49.0', 99), entry('daemon-b', '0.48.0', 5)],
  }));
  assert.deepEqual(lkg.load(stages).map(e => [e.stage, e.version]), [['daemon-a', '0.50.0'], ['daemon-b', '0.48.0']]);
});

test('an unreadable index or entry is empty; invalid entries are dropped', (t) => {
  const stages = tmp(t, 'werkschaft-lkg-');
  const write = value => fs.writeFileSync(path.join(stages, lkg.INDEX), typeof value === 'string' ? value : JSON.stringify(value));
  write('nope');
  assert.deepEqual(lkg.load(stages), []);
  write({ schema_version: 2, entries: [entry('daemon-a', '0.50.0', 1)] });
  assert.deepEqual(lkg.load(stages), []);
  write({ schema_version: 1, entries: [{ stage: 'daemon-a', version: '0.50.0', binary_sha256: shaOf('a') }] });
  assert.deepEqual(lkg.load(stages), [], 'a missing verified_at makes the index unreadable');
  write({ schema_version: 1, entries: [entry('../escape', '0.50.0', 1), entry('daemon-b', 'nope', 1), entry('daemon-c', '0.50.0', 1, 'z'), entry('daemon-d', '0.50.0', 1)] });
  assert.deepEqual(lkg.load(stages).map(e => e.stage), ['daemon-d']);
});

test('LkgStore reads the index once and writes only on change', (t) => {
  const stages = path.join(tmp(t, 'werkschaft-lkg-'), 'daemon-stages');
  const store = new lkg.LkgStore(stages, { now: () => 1_700_000_000_123 });
  assert.deepEqual(store.entries(), []);
  assert.equal(store.record({ stage: 'daemon-a', version: '0.50.0', binary_sha256: shaOf('a') }), true);
  assert.equal(store.entries()[0].verified_at, 1_700_000_000);
  fs.writeFileSync(path.join(stages, lkg.INDEX), 'changed behind our back');
  assert.equal(store.entries().length, 1, 'memory-first');
  assert.equal(store.record({ stage: 'daemon-a', version: '0.50.0', binary_sha256: shaOf('a') }), false);
  assert.equal(fs.readFileSync(path.join(stages, lkg.INDEX), 'utf8'), 'changed behind our back');
  assert.equal(new lkg.LkgStore(null).record({ stage: 'daemon-a', version: '1.0.0', binary_sha256: shaOf('a') }), false);
});

test('daemon-minor-floor reads absent, at and unreadable', (t) => {
  const dashboard = tmp(t, 'werkschaft-floor-');
  assert.deepEqual(lkg.Floor.read(dashboard), lkg.Floor.ABSENT);
  fs.writeFileSync(path.join(dashboard, 'daemon-minor-floor'), ' 0.51\n');
  assert.deepEqual(lkg.Floor.read(dashboard), lkg.Floor.at(0, 51));
  fs.writeFileSync(path.join(dashboard, 'daemon-minor-floor'), '0.51.2');
  assert.deepEqual(lkg.Floor.read(dashboard), lkg.Floor.UNREADABLE);
  fs.writeFileSync(path.join(dashboard, 'daemon-minor-floor'), Buffer.from([0xff, 0xfe]));
  assert.deepEqual(lkg.Floor.read(dashboard), lkg.Floor.UNREADABLE);
  const floor = lkg.Floor.at(0, 51);
  assert.equal(lkg.Floor.admits(floor, '0.51.0'), true);
  assert.equal(lkg.Floor.admits(floor, '0.50.9'), false);
  assert.equal(lkg.Floor.admits(floor, '1.0.0'), true);
  assert.equal(lkg.Floor.admits(lkg.Floor.UNREADABLE, '9.9.9'), false);
  assert.equal(lkg.Floor.label(floor), '0.51');
  assert.equal(lkg.Floor.label(lkg.Floor.ABSENT), null);
  const entries = [entry('daemon-a', '0.50.0', 1), entry('daemon-b', '0.52.0', 2)];
  assert.deepEqual(lkg.eligible(entries, floor).map(e => e.stage), ['daemon-b']);
});

test('runningSha reads last-running-executable.json, lowercased', (t) => {
  const dashboard = tmp(t, 'werkschaft-floor-');
  assert.equal(lkg.runningSha(dashboard), null);
  fs.writeFileSync(path.join(dashboard, 'last-running-executable.json'), JSON.stringify({ binary_sha256: shaOf('A') }));
  assert.equal(lkg.runningSha(dashboard), shaOf('a'));
  fs.writeFileSync(path.join(dashboard, 'last-running-executable.json'), JSON.stringify({ binary_sha256: 'short' }));
  assert.equal(lkg.runningSha(dashboard), null);
});

function makeStage(stages, name, version, sha) {
  fs.mkdirSync(path.join(stages, name), { recursive: true });
  fs.writeFileSync(path.join(stages, name, `${process.platform === 'win32' ? 'ws-mcp.exe' : 'ws-mcp'}.metadata.json`),
    JSON.stringify({ version, binary_sha256: sha }));
}

test('collect keeps recorded, launched, running-binary and running-version stages', (t) => {
  const stages = tmp(t, 'werkschaft-gc-');
  makeStage(stages, 'daemon-new', '0.52.0', shaOf('1'));
  makeStage(stages, 'daemon-mid', '0.51.0', shaOf('2'));
  makeStage(stages, 'daemon-old', '0.50.0', shaOf('3'));
  makeStage(stages, 'daemon-launch', '0.49.0', shaOf('4'));
  makeStage(stages, 'daemon-runbin', '0.48.0', shaOf('5'));
  makeStage(stages, 'daemon-runver', '0.47.0', shaOf('6'));
  makeStage(stages, 'daemon-stale', '0.46.0', shaOf('7'));
  fs.mkdirSync(path.join(stages, 'daemon-trash.gc'));
  fs.mkdirSync(path.join(stages, 'unrelated'));
  const index = [entry('daemon-new', '0.52.0', 3, '1'), entry('daemon-mid', '0.51.0', 2, '2'), entry('daemon-old', '0.50.0', 1, '3')];
  const removed = lkg.collect(stages, { launched: 'daemon-launch', runningSha: shaOf('5').toUpperCase(), runningVersion: '0.47.0-dev' },
    { index, platform: process.platform });
  assert.deepEqual(removed.sort(), ['daemon-old', 'daemon-stale']);
  assert.deepEqual(fs.readdirSync(stages).sort(), ['daemon-launch', 'daemon-mid', 'daemon-new', 'daemon-runbin', 'daemon-runver', 'unrelated']);
});

test('doomed is the pure collection decision', () => {
  const stages = [{ name: 'daemon-a', version: '0.50.0', binarySha256: shaOf('a') }, { name: 'daemon-b', version: null, binarySha256: null }];
  assert.deepEqual(lkg.doomed(stages, [], {}), ['daemon-a', 'daemon-b']);
  assert.deepEqual(lkg.doomed(stages, [entry('daemon-b', '1.0.0', 1)], { runningVersion: '0.50.0-dev' }), []);
  assert.deepEqual(lkg.doomed(stages, [entry('daemon-b', '1.0.0', 1)], { runningVersion: '0.50.3' }), ['daemon-a'], 'the whole core must match');
});

// One dev-bump minor boundary: the floor admits the new minor's dev and
// release versions, refuses every prior-minor candidate in eligible() and the
// LKG fallback, and falls back to a recorded new-minor stage.
async function assertMinorFloorBoundary(t, b) {
  const root = tmp(t, `werkschaft-floor-${b.tag}-`);
  const dashboard = path.join(root, 'dashboard');
  const stages = path.join(root, 'daemon-stages');
  fs.mkdirSync(dashboard, { recursive: true });
  fs.writeFileSync(path.join(dashboard, 'daemon-minor-floor'), `${b.floor}\n`);

  const floor = lkg.Floor.read(dashboard);
  assert.deepEqual(floor, lkg.Floor.at(...b.floorParts));
  assert.equal(lkg.Floor.label(floor), b.floor);
  for (const v of b.admitted) assert.equal(lkg.Floor.admits(floor, v), true, `${b.floor} admits ${v}`);
  for (const v of b.refused) assert.equal(lkg.Floor.admits(floor, v), false, `${b.floor} refuses ${v}`);

  let nowMs = 1_700_000_000_000;
  const store = new lkg.LkgStore(stages, { now: () => nowMs });
  b.priorStages.forEach(([stage, version], i) => {
    if (i > 0) nowMs += 1000;
    store.record({ stage, version, binary_sha256: shaOf(String(i + 1)) });
  });
  assert.deepEqual(lkg.eligible(store.entries(), floor), []);
  const newestPrior = b.priorStages[b.priorStages.length - 1][1];

  const logs = [];
  await assert.rejects(
    fallBack({
      log: (msg) => logs.push(msg),
      floor: () => lkg.Floor.read(dashboard),
      recorded: () => store.entries(),
      reopen: () => { throw new Error(`unexpected reopen of ${b.priorWildcard} stage`); },
      launchKept: () => { throw new Error(`unexpected launch of ${b.priorWildcard} stage`); },
      settle: () => null,
      collect: async () => [],
    }, START_FAILED, createDiagnostics(START_FAILED), null, 'launch-failed'),
    (error) => {
      assert.equal(error.diagnostics.lkg, LkgState.BLOCKED);
      assert.equal(error.diagnostics.floorBlocked, true);
      assert.equal(error.diagnostics.minorFloor, b.floor);
      assert.equal(error.diagnostics.lkgVersion, newestPrior);
      return true;
    },
  );
  assert.ok(logs.some((msg) => msg.includes(`v${newestPrior} is blocked by daemon-minor-floor (${b.floor})`)));

  nowMs += 1000;
  store.record({ stage: b.devStage, version: b.devVersion, binary_sha256: shaOf(String(b.priorStages.length + 1)) });
  assert.deepEqual(lkg.eligible(store.entries(), floor).map((e) => e.stage), [b.devStage]);

  const reopened = [];
  const launched = [];
  const res = await fallBack({
    log: () => {},
    floor: () => lkg.Floor.read(dashboard),
    recorded: () => store.entries(),
    reopen: async (item) => {
      reopened.push(item.stage);
      return { stage: item.stage };
    },
    launchKept: async (pkg) => {
      launched.push(pkg.stage);
      return { exitCode: 0 };
    },
    settle: async () => ({ version: b.devVersion }),
    collect: async () => [],
  }, START_FAILED, createDiagnostics(START_FAILED), 'daemon-new', 'launch-failed');

  assert.deepEqual(reopened, [b.devStage]);
  assert.deepEqual(launched, [b.devStage]);
  assert.equal(res.lkgEntry.stage, b.devStage);
  assert.equal(res.daemon.version, b.devVersion);
  assert.equal(res.fallback.lkg, LkgState.RUNNING);
  assert.equal(res.fallback.minorFloor, b.floor);
}

test('0.56 daemon-minor-floor admits 0.56.0-dev and locks out 0.55.x in eligible and LKG fallback', async (t) => {
  await assertMinorFloorBoundary(t, {
    tag: '056',
    floor: '0.56',
    floorParts: [0, 56],
    admitted: ['0.56.0-dev', '0.56.0'],
    refused: ['0.55.8-dev', '0.55.7', '0.55.0'],
    priorWildcard: '0.55.x',
    priorStages: [['daemon-557', '0.55.7'], ['daemon-558', '0.55.8-dev']],
    devStage: 'daemon-560',
    devVersion: '0.56.0-dev',
  });
});

test('0.57 daemon-minor-floor admits 0.57.0-dev and locks out 0.56.x in eligible and LKG fallback', async (t) => {
  await assertMinorFloorBoundary(t, {
    tag: '057',
    floor: '0.57',
    floorParts: [0, 57],
    admitted: ['0.57.0-dev', '0.57.0'],
    refused: ['0.56.3-dev', '0.56.2', '0.56.0'],
    priorWildcard: '0.56.x',
    priorStages: [['daemon-562', '0.56.2'], ['daemon-563', '0.56.3-dev']],
    devStage: 'daemon-570',
    devVersion: '0.57.0-dev',
  });
});
