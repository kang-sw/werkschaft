'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { NativeLifecycle } = require('../electron/daemon-lifecycle.cjs');
const { connectWith, fallBack } = require('../electron/daemon-connect.cjs');
const { Floor } = require('../electron/lkg.cjs');
const { EXLOCK, hashFile } = require('../electron/daemon-publish.cjs');
const { World, manualClock, autoClock } = require('./runtime-harness.cjs');

function gate() {
  let resolve;
  const promise = new Promise(r => { resolve = r; });
  return { promise, resolve };
}

for (const mode of ['normal', 'LKG']) {
  test(`${mode}: a starter winning after absence discovery keeps its canonical bytes`, async t => {
    const world = new World(t), clock = manualClock();
    const root = path.join(world.base, 'package');
    fs.mkdirSync(root);
    const binary = path.join(root, 'ws-mcp.exe');
    fs.writeFileSync(binary, 'older candidate A');
    const candidate = { root, binary, binarySha256: hashFile(binary), version: [0, 55, 6],
      versionText: '0.55.6', configManifests: [] };
    const bin = path.join(world.dashboard, 'bin');
    fs.mkdirSync(bin);
    const canonical = path.join(bin, 'ws-mcp-dashboard.exe');
    const paused = gate(), resume = gate(), starterEntered = gate(), arbitrate = gate();
    t.after(() => { resume.resolve(); arbitrate.resolve(); });
    const lc = new NativeLifecycle({ cache: world.cache, platform: 'win32', env: {},
      spawn: world.spawn, fetch: world.fetch, timers: clock.timers, now: clock.now,
      python: async () => true, selectFn: () => candidate, stages: { collect() {} }, log() {} });
    const staged = { candidate, kept: false, keep() { this.kept = true; }, discard() { assert.fail('spawned stage discarded'); } };
    lc.stage = () => staged;
    lc.floor = () => Floor.ABSENT;
    lc.recorded = () => [{ stage: 'kept', version: '0.55.6', binary_sha256: candidate.binarySha256 }];
    lc.reopen = () => candidate;
    const method = mode === 'normal' ? 'launch' : 'launchKept';
    const launch = lc[method].bind(lc);
    lc[method] = async (...args) => {
      // connectWith has completed its last absence discovery; LKG has already
      // selected its kept candidate. Neither observation owns the starter lock.
      paused.resolve();
      await resume.promise;
      return launch(...args);
    };
    world.onStart = async ctx => {
      assert.equal(ctx.input, 'null');
      assert.equal(ctx.binary, binary, 'loser must enter Go arbitration from its immutable package');
      assert.equal(fs.readFileSync(canonical, 'utf8'), 'newer winner B', 'no publication before starter ownership');
      if (process.platform === 'win32') {
        const lock = path.join(bin, 'ws-mcp-dashboard.publish.lock');
        fs.closeSync(fs.openSync(lock, fs.constants.O_RDWR | EXLOCK));
      }
      starterEntered.resolve();
      await arbitrate.promise;
      // Model Go JoinStarterLock + Ensure returning the incumbent. The desktop
      // must leave publication to that code, even while the starter is pending.
      return { code: 0, stdout: JSON.stringify({ outcome: 'running' }) + '\n' };
    };
    const result = mode === 'normal' ? connectWith(lc, 'connect') : fallBack(lc, 'failed bundle', {}, null, 'launch-failed');
    await paused.promise;
    assert.equal(await lc.discover(), null);
    // Competing Python/Go starter B publishes and becomes healthy while A is
    // paused after its absence check, then A resumes with that stale evidence.
    fs.writeFileSync(canonical, 'newer winner B');
    world.run({ version: '0.56.0', binarySha256: hashFile(canonical) });
    resume.resolve();
    await starterEntered.promise;
    assert.equal(fs.readFileSync(canonical, 'utf8'), 'newer winner B');
    arbitrate.resolve();
    const attached = await result;
    assert.equal(attached.daemon.version, '0.56.0');
    assert.equal(fs.readFileSync(canonical, 'utf8'), 'newer winner B', 'losing build never publishes');
    assert.equal(world.starts.length, 1);
    assert.equal(lc.lastLaunched, candidate);
    assert.equal(clock.pending().length, 0);
    if (mode === 'normal') assert.equal(staged.kept, true);
  });
}

test('NativeLifecycle.launch forwards the boolean cutover flag only to a flagged start; launchKept never flags', async t => {
  const world = new World(t), clock = autoClock();
  const root = path.join(world.base, 'package');
  fs.mkdirSync(root);
  const binary = path.join(root, 'ws-mcp');
  fs.writeFileSync(binary, 'fake starter');
  world.onStart = () => ({ code: 0, stdout: JSON.stringify({ outcome: 'running' }) + '\n' });
  const lc = new NativeLifecycle({ cache: world.cache, platform: 'darwin', env: {}, resourcesDir: world.base,
    spawn: world.spawn, fetch: world.fetch, timers: clock.timers, now: clock.now,
    python: async () => true, selectFn: () => null, stages: { collect() {} }, log() {} });
  const candidate = { root, binary, configManifests: [], version: [0, 56, 0], versionText: '0.56.0' };
  const staged = () => ({ candidate, kept: false, keep() { this.kept = true; }, discard() { assert.fail('spawned stage discarded'); } });
  await lc.launch(staged(), null, false, true);
  await lc.launch(staged(), null, false, false);
  await lc.launch(staged(), null, false);
  await lc.launchKept(candidate);
  assert.deepEqual(world.starts.map(start => start.args.includes('--cutover-stop-holders')), [true, false, false, false]);
});

test('NativeLifecycle.launch preserves a typed cutover reason from the starter', async t => {
  const world = new World(t), clock = autoClock();
  const root = path.join(world.base, 'package');
  fs.mkdirSync(root);
  const binary = path.join(root, 'ws-mcp');
  fs.writeFileSync(binary, 'fake starter');
  world.onStart = () => ({ code: 0, stdout: JSON.stringify({ outcome: 'unavailable', reason: 'cutover_records_unresolved' }) + '\n' });
  const lc = new NativeLifecycle({ cache: world.cache, platform: 'darwin', env: {}, resourcesDir: world.base,
    spawn: world.spawn, fetch: world.fetch, timers: clock.timers, now: clock.now,
    python: async () => true, selectFn: () => null, stages: { collect() {} }, log() {} });
  const candidate = { root, binary, configManifests: [], version: [0, 56, 0], versionText: '0.56.0' };
  const launch = await lc.launch({ candidate, kept: false, keep() { this.kept = true; }, discard() {} }, null, false, true);
  assert.equal(launch.reason, 'cutover_records_unresolved');
  assert.equal(launch.started, false);
  assert.equal(world.starts[0].args.includes('--cutover-stop-holders'), true);
});

test('NativeLifecycle never spawns below the floor, including a floor committed after selection', async t => {
  const world = new World(t), clock = autoClock();
  const root = path.join(world.base, 'package');
  fs.mkdirSync(root);
  const binary = path.join(root, 'ws-mcp');
  fs.writeFileSync(binary, 'fake starter');
  world.onStart = () => ({ code: 0, stdout: JSON.stringify({ outcome: 'running' }) + '\n' });
  const logs = [];
  const lc = new NativeLifecycle({ cache: world.cache, platform: 'darwin', env: {}, resourcesDir: world.base,
    spawn: world.spawn, fetch: world.fetch, timers: clock.timers, now: clock.now,
    python: async () => true, selectFn: () => null, stages: { collect() {} }, log: m => logs.push(m) });
  const candidate055 = { root, binary, configManifests: [], version: [0, 55, 6], versionText: '0.55.6' };
  // The floor commits after the candidate was selected.
  fs.writeFileSync(path.join(world.dashboard, 'daemon-minor-floor'), '0.56\n');
  const kept = await lc.launchKept(candidate055);
  assert.equal(kept.spawned, false);
  assert.equal(kept.started, false);
  assert.match(kept.stderr.toString(), /below the daemon-minor floor \(0\.56\)/);
  assert.equal(world.starts.length, 0, 'no spawn below the floor');
  let discarded = false;
  const staged = { candidate: candidate055, kept: false, keep() { this.kept = true; }, discard() { discarded = true; } };
  const launched = await lc.launch(staged, null, false);
  assert.equal(launched.spawned, false);
  assert.equal(discarded, true, 'a never-spawned below-floor stage is discarded');
  assert.equal(world.starts.length, 0);
  // A same-minor candidate at/above the floor still launches.
  const candidate0561 = { ...candidate055, version: [0, 56, 1], versionText: '0.56.1' };
  const above = await lc.launchKept(candidate0561);
  assert.equal(above.spawned, true);
  assert.equal(world.starts.length, 1);
});

test('NativeLifecycle floor gates: trusted evidence admits, a held fence blocks, floor_unknown never launches', async t => {
  const world = new World(t), clock = autoClock();
  const root = path.join(world.base, 'package');
  fs.mkdirSync(root);
  const binary = path.join(root, 'ws-mcp');
  fs.writeFileSync(binary, 'fake starter');
  world.onStart = () => ({ code: 0, stdout: JSON.stringify({ outcome: 'running' }) + '\n' });
  const candidate055 = { root, binary, configManifests: [], version: [0, 55, 6], versionText: '0.55.6' };
  const makeLc = inspect => new NativeLifecycle({ cache: world.cache, platform: 'darwin', env: {}, resourcesDir: world.base,
    spawn: world.spawn, fetch: world.fetch, timers: clock.timers, now: clock.now,
    python: async () => true, selectFn: () => candidate055, stages: { collect() {} }, log() {},
    daemonRecover: { inspect } });
  // Unreadable local floor + trusted evidence 0.55: candidate admits, spawn runs.
  fs.writeFileSync(path.join(world.dashboard, 'daemon-minor-floor'), 'not-a-floor\n');
  const admitted = await makeLc(async () => ({ ok: true, crossing: false, floor: '0.55' })).launchKept(candidate055);
  assert.equal(admitted.spawned, true, 'evidence-established fence admits on its merits');
  assert.equal(world.starts.length, 1);
  // Held fence from evidence (0.56): candidate 0.55.6 stays blocked, no spawn.
  const held = await makeLc(async () => ({ ok: true, crossing: false, floor: '0.56' })).launchKept(candidate055);
  assert.equal(held.spawned, false);
  assert.match(held.stderr.toString(), /below the daemon-minor floor \(0\.56\)/);
  assert.equal(world.starts.length, 1, 'a held fence never spawns');
  // Genuinely unknowable (floor_unknown, ok:false): never launches, never downgrades.
  const unknown = await makeLc(async () => ({ ok: false, crossing: false, sub_reason: 'floor_unknown' })).launchKept(candidate055);
  assert.equal(unknown.spawned, false);
  assert.match(unknown.stderr.toString(), /below the daemon-minor floor \(unreadable\)/);
  assert.equal(world.starts.length, 1, 'floor_unknown never spawns');
  // A throwing inspect seam keeps the local unreadable verdict.
  const threw = await makeLc(async () => { throw new Error('helper down'); }).launchKept(candidate055);
  assert.equal(threw.spawned, false);
  assert.equal(world.starts.length, 1);
});

test('NativeLifecycle.launch forwards a cutover owner proof only on a flagged start; launchKept never carries one', async t => {
  const world = new World(t), clock = autoClock();
  const root = path.join(world.base, 'package');
  fs.mkdirSync(root);
  const binary = path.join(root, 'ws-mcp');
  fs.writeFileSync(binary, 'fake starter');
  world.onStart = () => ({ code: 0, stdout: JSON.stringify({ outcome: 'running' }) + '\n' });
  const hash = 'd'.repeat(64);
  const proof = { pid: 321, version: '0.55.12', content_hash: hash };
  const lc = new NativeLifecycle({ cache: world.cache, platform: 'darwin',
    env: { WS_DASHBOARD_CUTOVER_OWNER: 'inherited' }, resourcesDir: world.base,
    spawn: world.spawn, fetch: world.fetch, timers: clock.timers, now: clock.now,
    python: async () => true, selectFn: () => null, stages: { collect() {} }, log() {} });
  const candidate = { root, binary, configManifests: [], version: [0, 56, 0], versionText: '0.56.0' };
  const staged = () => ({ candidate, kept: false, keep() { this.kept = true; }, discard() {} });
  await lc.launch(staged(), null, false, true, proof);
  await lc.launch(staged(), null, false, false, proof);
  await lc.launch(staged(), null, false, true);
  await lc.launchKept(candidate);
  const starts = world.starts;
  assert.equal(starts.length, 4);
  assert.equal(starts[0].args.includes('--cutover-stop-holders'), true);
  assert.equal(starts[0].env.WS_DASHBOARD_CUTOVER_OWNER, JSON.stringify(proof));
  assert.equal(starts[1].args.includes('--cutover-stop-holders'), false);
  assert.equal('WS_DASHBOARD_CUTOVER_OWNER' in starts[1].env, false, 'unflagged launch drops the proof');
  assert.equal('WS_DASHBOARD_CUTOVER_OWNER' in starts[2].env, false, 'no proof, no env');
  assert.equal('WS_DASHBOARD_CUTOVER_OWNER' in starts[3].env, false, 'launchKept never carries the proof');
  for (const start of starts) assert.notEqual(start.env.WS_DASHBOARD_CUTOVER_OWNER, 'inherited');
});

test('NativeLifecycle.became binds the settled daemon to the stage digest, not just its core version', async t => {
  const world = new World(t), clock = autoClock();
  const lc = new NativeLifecycle({ cache: world.cache, platform: 'darwin', env: {}, resourcesDir: world.base,
    spawn: world.spawn, fetch: world.fetch, timers: clock.timers, now: clock.now,
    python: async () => true, selectFn: () => null, stages: { collect() {} }, log() {} });
  const ownerSha = 'a'.repeat(64);
  const otherSha = 'b'.repeat(64);
  const daemon = { version: '0.55.1' };
  const stage = sha => ({ version: [0, 55, 1], binarySha256: sha });
  // No running digest recorded: nothing is proven.
  assert.equal(lc.became(daemon, stage(ownerSha)), false);
  fs.writeFileSync(path.join(world.dashboard, 'last-running-executable.json'),
    JSON.stringify({ binary_sha256: ownerSha }));
  assert.equal(lc.became(daemon, stage(ownerSha)), true);
  // Same 0.55.1 core, different build digest: not this stage's process.
  assert.equal(lc.became(daemon, stage(otherSha)), false);
  assert.equal(lc.became({ version: '0.55.2' }, stage(ownerSha)), false);
});
