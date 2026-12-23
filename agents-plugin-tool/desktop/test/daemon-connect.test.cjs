'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const c = require('../electron/daemon-connect.cjs');
const { NativeLifecycle, SETTLE_MS } = require('../electron/daemon-lifecycle.cjs');
const { Floor } = require('../electron/lkg.cjs');
const { autoClock } = require('./runtime-harness.cjs');

let nextId = 0;
function daemon(version, extra = {}) {
  const id = ++nextId;
  return { id, version, endpoint: { pid: 4100 + id, port: 4200 + id },
    equals(other) { return !!other && other.id === id; },
    predecessor() { if (extra.noToken) throw new Error('changed'); return { pid: id }; }, ...extra };
}

const SHA = 'a'.repeat(64);

// daemon.rs's fixture Lifecycle: every step is scripted and recorded.
class FakeLc {
  constructor(options = {}) {
    this.running = options.running || null;
    this.discoveries = options.discoveries || null; // explicit sequence for discover() after the first
    this.python = options.python ?? true;
    this.selected = options.select || { version: [0, 50, 1], versionText: '0.50.1-dev', source: 'bundled' };
    this.stageError = options.stageError || null;
    this.launchResult = options.launch || { spawned: true, started: true, exitCode: 0, stderr: Buffer.alloc(0) };
    this.settles = options.settles || [];
    this.becomes = options.became ?? true;
    this.entries = options.recorded || [];
    this.floorValue = options.floor || Floor.ABSENT;
    this.floorEvidenceValue = options.floorEvidence || null;
    this.reopenFails = new Set(options.reopenFails || []);
    this.events = [];
    this.launchFlags = [];
    this.launchProofs = [];
    this.logs = [];
    this.discoverCalls = 0;
  }
  log(message) { this.logs.push(message); }
  async discover() {
    this.discoverCalls++;
    if (this.discoveries && this.discoverCalls > 1) return this.discoveries.length ? this.discoveries.shift() : this.running;
    return this.running;
  }
  pythonAvailable() { this.events.push('python'); return this.python; }
  select() { this.events.push('select'); if (this.selected instanceof Error) throw this.selected; return this.selected; }
  bundledVersion() { return '0.50.1-dev'; }
  stage(candidate) {
    this.events.push('stage');
    if (this.stageError) throw this.stageError;
    return { candidate, name: 'daemon-New001' };
  }
  discard() { this.events.push('discard'); }
  stillHealthy() { return true; }
  stageRef(staged) { return { name: staged.name, version: staged.candidate.version, binarySha256: SHA }; }
  launch(staged, identity, replace, cutoverStopHolders = false, cutoverOwnerProof = null) { this.events.push(['launch', identity, replace]); this.launchFlags.push(!!cutoverStopHolders); this.launchProofs.push(cutoverOwnerProof); return this.launchResult; }
  settle() {
    this.events.push('settle');
    const next = this.settles.length ? this.settles.shift() : null;
    return typeof next === 'function' ? next(this) : next;
  }
  became() { return this.becomes; }
  record(stage, d) { this.events.push(['record', stage.name, d.version]); }
  floor() { return this.floorValue; }
  async floorWithEvidence() { return this.floorEvidenceValue || this.floorValue; }
  recorded() { return this.entries; }
  reopen(entry) {
    this.events.push(['reopen', entry.stage]);
    if (this.reopenFails.has(entry.stage)) throw new Error('HashMismatch');
    return { stageName: entry.stage, version: entry.version };
  }
  launchKept(pkg) {
    this.events.push(['launchKept', pkg.stageName]);
    // A realistic starter: its 'started' JSON names the process it created,
    // which is the next scripted settlement (the daemon this launch made).
    const next = this.settles[0];
    const settled = next && typeof next === 'object' ? next : null;
    const evidence = settled && settled.endpoint
      ? { outcome: 'started', pid: settled.endpoint.pid, port: settled.endpoint.port, version: settled.version }
      : { outcome: 'started', pid: 4100, port: 4200, version: '0.55.1' };
    return { spawned: true, started: true, exitCode: 0, stderr: Buffer.alloc(0), starterEvidence: evidence };
  }
  collect(launched, running) { this.events.push(['collect', launched, running ? running.version : null]); }
  diagnostics(reason) { return require('../electron/diagnostics.cjs').createDiagnostics(reason, { home: '/Users/alice', platform: 'darwin' }); }
}

const has = (lc, name) => lc.events.some(e => (Array.isArray(e) ? e[0] : e) === name);
const opts = { diagnostics: { home: '/Users/alice', platform: 'darwin' } };

test('replacement(): the intent matrix', () => {
  assert.deepEqual(c.replacement([0, 51, 0], '0.50.9', 'connect'), { replace: true });
  assert.deepEqual(c.replacement([0, 51, 0], '0.50.9', 'replace'), { replace: true });
  assert.deepEqual(c.replacement([0, 51, 0], '0.51.0-dev', 'connect'), { replace: true });
  assert.deepEqual(c.replacement([0, 51, 0], 'v0.51.0-rc.1', 'replace'), { replace: true });
  assert.deepEqual(c.replacement([0, 51, 0], '0.51.0+build', 'connect'), { replace: false }, 'build metadata does not affect precedence');
  assert.deepEqual(c.replacement([0, 51, 0], '0.52.0', 'connect'), { replace: false });
  assert.deepEqual(c.replacement([0, 51, 0], '0.52.0', 'recover'), { replace: false });
  assert.deepEqual(c.replacement([0, 51, 0], '0.52.0', 'replace'), { refuse: c.NEWER_RUNNING });
  assert.deepEqual(c.replacement([0, 51, 0], 'garbage', 'connect'), { refuse: c.VERSION_UNKNOWN });
});

test('no daemon: stage, plain start, record the verified stage', async () => {
  const started = daemon('0.50.1-dev');
  const lc = new FakeLc({ settles: [started] });
  const result = await c.connectWith(lc, 'connect', opts);
  assert.equal(result.daemon, started);
  assert.equal(result.refusal, null);
  assert.equal(result.launched, 'daemon-New001');
  assert.equal(result.became, true);
  assert.deepEqual(lc.events, ['python', 'select', 'stage', ['launch', null, false], 'settle',
    ['record', 'daemon-New001', '0.50.1-dev'], ['collect', 'daemon-New001', '0.50.1-dev']]);
});

test('a started launch preserves its sanitized quarantine_path on the connect result', async () => {
  const started = daemon('0.50.1-dev');
  const launch = { spawned: true, started: true, exitCode: 0, stderr: Buffer.alloc(0),
    quarantine_path: '/state/quarantine/y', evil: 'SECRET' };
  const result = await c.connectWith(new FakeLc({ settles: [started], launch }), 'connect', opts);
  assert.equal(result.quarantine_path, '/state/quarantine/y');
  assert.equal(result.evil, undefined, 'hostile launch fields never ride the result');
  const hostile = { ...launch, quarantine_path: ' /state/quarantine/z\nSECRET' };
  const dropped = await c.connectWith(
    new FakeLc({ settles: [daemon('0.50.1-dev')], launch: hostile }), 'connect', opts);
  assert.equal(dropped.quarantine_path, undefined, 'an invalid quarantine source drops');
});

test('an older daemon is replaced on connect with its identity', async () => {
  const old = daemon('0.49.0');
  const fresh = daemon('0.50.1');
  const lc = new FakeLc({ running: old, settles: [fresh] });
  const result = await c.connectWith(lc, 'connect', opts);
  assert.equal(result.daemon, fresh);
  assert.deepEqual(lc.events.find(e => e[0] === 'launch'), ['launch', { pid: old.id }, false]);
});

test('an equal daemon is attached on connect, replaced on replace', async () => {
  const same = daemon('0.50.1-dev');
  const attach = new FakeLc({ running: same });
  const attached = await c.connectWith(attach, 'connect', opts);
  assert.equal(attached.daemon, same);
  assert.equal(has(attach, 'stage'), false);
  const fresh = daemon('0.50.1-dev');
  const replace = new FakeLc({ running: same, settles: [fresh] });
  const replaced = await c.connectWith(replace, 'replace', opts);
  assert.equal(replaced.daemon, fresh);
  assert.deepEqual(replace.events.find(e => e[0] === 'launch'), ['launch', { pid: same.id }, true]);
});

test('a newer daemon is attached on connect and refused on replace', async () => {
  const newer = daemon('0.52.0');
  const attach = new FakeLc({ running: newer });
  assert.equal((await c.connectWith(attach, 'connect', opts)).refusal, null);
  const replace = new FakeLc({ running: newer });
  const refused = await c.connectWith(replace, 'replace', opts);
  assert.equal(refused.daemon, newer);
  assert.equal(refused.refusal, c.NEWER_RUNNING);
  assert.equal(refused.refusalCode, 'newer-running');
  assert.equal(refused.attempted, false);
  assert.equal(has(replace, 'stage'), false);
});

test('recover attaches to whatever runs without selecting', async () => {
  const any = daemon('0.10.0');
  const lc = new FakeLc({ running: any });
  assert.equal((await c.connectWith(lc, 'recover', opts)).daemon, any);
  assert.deepEqual(lc.events, []);
});

test('python is required to start, and to replace', async () => {
  await assert.rejects(c.connectWith(new FakeLc({ python: false }), 'connect', opts),
    error => error.code === 'python-missing' && error.pythonRequired === true);
  const refused = await c.connectWith(new FakeLc({ running: daemon('0.40.0'), python: false }), 'replace', opts);
  assert.equal(refused.refusal, c.PYTHON_FOR_REPLACE);
  assert.equal(refused.refusalCode, 'python-missing');
});

test('an unknown running version or token is refused', async () => {
  const unknown = await c.connectWith(new FakeLc({ running: daemon('n/a') }), 'connect', opts);
  assert.equal(unknown.refusal, c.VERSION_UNKNOWN);
  const noToken = await c.connectWith(new FakeLc({ running: daemon('0.40.0', { noToken: true }) }), 'connect', opts);
  assert.equal(noToken.refusal, c.CANNOT_AUTHENTICATE);
});

test('a rejected package: attach, refuse, or fall back to the LKG stage', async () => {
  const rejection = Object.assign(new Error('rsrc/x does not match'), { variant: 'HashMismatch', path: 'rsrc/x' });
  const running = daemon('0.50.0');
  assert.equal((await c.connectWith(new FakeLc({ running, select: rejection }), 'connect', opts)).refusal, null);
  assert.equal((await c.connectWith(new FakeLc({ running, select: rejection }), 'replace', opts)).refusal, c.CANNOT_SELECT);
  const lkgDaemon = daemon('0.49.0');
  const lc = new FakeLc({ select: rejection, settles: [lkgDaemon],
    recorded: [{ stage: 'daemon-Lkg001', version: '0.49.0', binary_sha256: SHA, verified_at: 1 }] });
  const result = await c.connectWith(lc, 'connect', opts);
  assert.equal(result.daemon, lkgDaemon);
  assert.equal(result.fallback.lkg, 'running');
  assert.equal(result.fallback.variant, 'HashMismatch');
  assert.equal(result.fallback.path, 'rsrc/x');
  assert.equal(result.fallback.bundledVersion, '0.50.1-dev');
  assert.equal(result.lkgEntry.stage, 'daemon-Lkg001');
  assert.deepEqual(lc.events.slice(-3), [['launchKept', 'daemon-Lkg001'], 'settle', ['collect', null, '0.49.0']]);
});

test('settle timeout after a fresh start falls back to LKG, then fails with diagnostics', async () => {
  const lkgDaemon = daemon('0.49.0');
  const lc = new FakeLc({ settles: [null, lkgDaemon], recorded: [{ stage: 'daemon-Lkg001', version: '0.49.0', binary_sha256: SHA, verified_at: 1 }] });
  const result = await c.connectWith(lc, 'connect', opts);
  assert.equal(result.daemon, lkgDaemon);
  assert.equal(result.fallback.reason, c.NOT_HEALTHY);
  assert.equal(result.launched, 'daemon-New001');

  const none = new FakeLc({ settles: [null], launch: { spawned: true, started: false, exitCode: 7,
    stderr: Buffer.from('boom in /Users/alice/x token=deadbeef\n') } });
  await assert.rejects(c.connectWith(none, 'connect', opts), (error) => {
    assert.equal(error.code, 'launch-failed');
    assert.equal(error.reason, c.START_FAILED);
    assert.equal(error.diagnostics.lkg, 'none');
    assert.equal(error.diagnostics.exitCode, 7);
    assert.equal(error.diagnostics.stderrTail, 'boom in ~/x token=[REDACTED]\n');
    assert.equal(error.attempted, true);
    return true;
  });
});

test('LKG fallback: floor blocks, revalidation skips, a failed stage tries the next eligible', async () => {
  const entries = [
    { stage: 'daemon-B', version: '0.49.0', binary_sha256: SHA, verified_at: 2 },
    { stage: 'daemon-A', version: '0.48.0', binary_sha256: SHA, verified_at: 1 },
  ];
  const blocked = new FakeLc({ settles: [null], recorded: entries, floor: Floor.at(0, 50) });
  await assert.rejects(c.connectWith(blocked, 'connect', opts), (error) => {
    assert.equal(error.diagnostics.lkg, 'blocked');
    assert.equal(error.diagnostics.floorBlocked, true);
    assert.equal(error.diagnostics.minorFloor, '0.50');
    assert.equal(error.diagnostics.lkgVersion, '0.49.0');
    assert.equal(error.code, 'unhealthy');
    return true;
  });
  const lkgA = daemon('0.48.0');
  const skip = new FakeLc({ settles: [null, lkgA], recorded: entries, reopenFails: ['daemon-B'] });
  assert.equal((await c.connectWith(skip, 'connect', opts)).lkgEntry.stage, 'daemon-A');
  const failed = new FakeLc({ settles: [null, null, null], recorded: entries });
  await assert.rejects(c.connectWith(failed, 'connect', opts), error => error.diagnostics.lkg === 'failed' && error.diagnostics.lkgVersion === '0.48.0');
  assert.equal(failed.events.filter(e => e[0] === 'launchKept').length, 2, 'every eligible entry is tried before giving up');
  const recovered = new FakeLc({ settles: [null, null, lkgA], recorded: entries });
  assert.equal((await c.connectWith(recovered, 'connect', opts)).lkgEntry.stage, 'daemon-A', 'a healthy launch failure on the newest stage falls through to the next eligible LKG');
  const invalid = new FakeLc({ settles: [null], recorded: entries, reopenFails: ['daemon-A', 'daemon-B'] });
  await assert.rejects(c.connectWith(invalid, 'connect', opts), error => error.diagnostics.lkg === 'invalid');
});

test('below-floor selection is never launched: bundled candidate blocked, eligible LKG used instead', async () => {
  const entries = [
    { stage: 'daemon-Old', version: '0.55.9', binary_sha256: SHA, verified_at: 2 },
  ];
  const blocked = new FakeLc({ recorded: entries, floor: Floor.at(0, 56) });
  await assert.rejects(c.connectWith(blocked, 'connect', opts), error => {
    assert.equal(error.diagnostics.lkg, 'blocked');
    assert.equal(error.code, 'below-floor');
    assert.match(error.reason, /below the daemon-minor floor/);
    return true;
  });
  assert.equal(has(blocked, 'stage'), false, 'below-floor candidate is not even staged');
  assert.equal(has(blocked, 'launch'), false);
  assert.equal(has(blocked, 'launchKept'), false);

  const lkg = daemon('0.56.0');
  const eligible = new FakeLc({
    select: { version: [0, 55, 9], versionText: '0.55.9', source: 'bundled' },
    recorded: [{ stage: 'daemon-560', version: '0.56.0', binary_sha256: 'b'.repeat(64), verified_at: 1 }],
    floor: Floor.at(0, 56), settles: [lkg],
  });
  const result = await c.connectWith(eligible, 'connect', opts);
  assert.equal(result.daemon, lkg);
  assert.equal(result.lkgEntry.stage, 'daemon-560');
  assert.equal(has(eligible, 'launch'), false, 'the below-floor bundled candidate never launches');
});

test('below-floor selection with a running daemon keeps the connection and launches nothing', async () => {
  const running = daemon('0.50.0');
  const lc = new FakeLc({
    running,
    select: { version: [0, 55, 0], versionText: '0.55.0', source: 'bundled' },
    floor: Floor.at(0, 56),
  });
  // 0.55.0 > running 0.50.0 would normally replace; the floor forbids it.
  const result = await c.connectWith(lc, 'connect', opts);
  assert.equal(result.daemon, running);
  assert.equal(result.refusal, c.BELOW_FLOOR);
  assert.equal(result.refusalCode, 'below-floor');
  assert.equal(has(lc, 'launch'), false);
});

test('broken (unreadable) floor admits no launch and no LKG fallback', async () => {
  const lc = new FakeLc({
    recorded: [{ stage: 'daemon-A', version: '0.56.0', binary_sha256: SHA, verified_at: 1 }],
    floor: Floor.UNREADABLE,
  });
  await assert.rejects(c.connectWith(lc, 'connect', opts), error => {
    assert.equal(error.diagnostics.floorBlocked, true);
    assert.equal(error.diagnostics.minorFloor, 'unreadable');
    assert.equal(error.diagnostics.floorUnknown, true, 'unknowable provenance is classified, not a silent below-floor');
    assert.equal(error.reason, c.FLOOR_UNKNOWN);
    assert.equal(error.code, 'floor-unknown');
    assert.match(error.reason, /Install a current Werkschaft release, then retry\./);
    return true;
  });
  assert.equal(has(lc, 'launch'), false);
  assert.equal(has(lc, 'launchKept'), false);
});

test('unknowable floor with a running daemon refuses forward guidance and launches nothing', async () => {
  const running = daemon('0.50.0');
  const lc = new FakeLc({ running, floor: Floor.UNREADABLE,
    recorded: [{ stage: 'daemon-A', version: '0.56.0', binary_sha256: SHA, verified_at: 1 }] });
  const result = await c.connectWith(lc, 'connect', opts);
  assert.equal(result.daemon, running);
  assert.equal(result.refusal, c.FLOOR_UNKNOWN);
  assert.equal(result.refusalCode, 'floor-unknown');
  assert.equal(has(lc, 'launch'), false);
  assert.equal(has(lc, 'launchKept'), false);
});

test('trusted floor evidence upgrades an unreadable local floor on its merits (held fence still blocks)', async () => {
  // Evidence establishes 0.50: the 0.50.1 candidate admits and launches.
  const started = daemon('0.50.1-dev');
  const upgraded = new FakeLc({ settles: [started], floor: Floor.UNREADABLE, floorEvidence: Floor.at(0, 50) });
  const result = await c.connectWith(upgraded, 'connect', opts);
  assert.equal(result.daemon, started);
  assert.equal(has(upgraded, 'launch'), true);
  // Evidence establishes a held 0.56 fence: the 0.50.1 candidate stays blocked.
  const held = new FakeLc({ settles: [started], floor: Floor.UNREADABLE, floorEvidence: Floor.at(0, 56) });
  await assert.rejects(c.connectWith(held, 'connect', opts), error => {
    assert.equal(error.diagnostics.minorFloor, '0.56');
    assert.equal(error.diagnostics.floorUnknown, undefined, 'a known held fence is below-floor, not floor-unknown');
    return true;
  });
  assert.equal(has(held, 'launch'), false);
});

test('post-floor generic failure: same-minor LKG rolls back, below-floor-only forwards', async () => {
  const sha560 = 'b'.repeat(64);
  const daemon560 = daemon('0.56.0');
  const rollback = new FakeLc({
    select: { version: [0, 56, 1], versionText: '0.56.1', source: 'staged', binarySha256: 'c'.repeat(64) },
    recorded: [
      { stage: 'daemon-560', version: '0.56.0', binary_sha256: sha560, verified_at: 2 },
      { stage: 'daemon-559', version: '0.55.9', binary_sha256: SHA, verified_at: 1 },
    ],
    floor: Floor.at(0, 56),
    settles: [null, daemon560],
  });
  const rolled = await c.connectWith(rollback, 'connect', opts);
  assert.equal(rolled.daemon, daemon560);
  assert.equal(rolled.lkgEntry.stage, 'daemon-560', '0.56.1 -> 0.56.0 ordinary rollback is preserved');

  const forward = new FakeLc({
    select: { version: [0, 56, 0], versionText: '0.56.0', source: 'staged', binarySha256: 'c'.repeat(64) },
    recorded: [{ stage: 'daemon-559', version: '0.55.9', binary_sha256: SHA, verified_at: 1 }],
    floor: Floor.at(0, 56),
    settles: [null],
  });
  await assert.rejects(c.connectWith(forward, 'connect', opts), error => {
    assert.equal(error.diagnostics.floorBlocked, true);
    assert.match(error.reason, /floor has already advanced/);
    assert.match(error.reason, /Retry to finish/);
    return true;
  });
  assert.equal(has(forward, 'launchKept'), false, 'below-floor LKG is never launched');
});

test('fallback excludes the just-launched stage itself, by stage name', async () => {
  const selfSha = 'd'.repeat(64);
  const lc = new FakeLc({
    select: { version: [0, 56, 0], versionText: '0.56.0', source: 'staged', binarySha256: selfSha },
    // FakeLc stages the selected candidate as 'daemon-New001'; a recorded
    // entry for that very stage is the failed self, never its own fallback.
    recorded: [{ stage: 'daemon-New001', version: '0.56.0', binary_sha256: selfSha, verified_at: 1 }],
    floor: Floor.at(0, 56),
    settles: [null],
  });
  await assert.rejects(c.connectWith(lc, 'connect', opts), error => {
    assert.match(error.reason, /Retry to finish/);
    return true;
  });
  assert.equal(has(lc, 'launchKept'), false, 'the failed binary is never its own fallback');
});

test('fallback re-reads the floor after reopen: a racing commitment stops the launch', async () => {
  const lc = new FakeLc({
    recorded: [{ stage: 'daemon-A', version: '0.55.9', binary_sha256: SHA, verified_at: 1 }],
    settles: [null, daemon('0.55.9')],
  });
  let floorCalls = 0;
  lc.floor = () => (++floorCalls <= 2 ? Floor.ABSENT : Floor.at(0, 56));
  await assert.rejects(c.fallBack(lc, c.START_FAILED, lc.diagnostics(c.START_FAILED), null, 'launch-failed'), error => {
    assert.equal(error.diagnostics.floorBlocked, true);
    assert.equal(error.diagnostics.minorFloor, '0.56');
    return true;
  });
  assert.equal(has(lc, 'launchKept'), false);
});

test('fallback skips a reopened stage whose version no longer matches its entry', async () => {
  const good = daemon('0.56.0');
  const lc = new FakeLc({
    recorded: [
      { stage: 'daemon-Bad', version: '0.56.1', binary_sha256: 'b'.repeat(64), verified_at: 2 },
      { stage: 'daemon-Good', version: '0.56.0', binary_sha256: 'c'.repeat(64), verified_at: 1 },
    ],
    floor: Floor.at(0, 56),
    settles: [good],
  });
  const originalReopen = lc.reopen.bind(lc);
  lc.reopen = entry => {
    if (entry.stage === 'daemon-Bad') return { stageName: entry.stage, versionText: '0.55.9' };
    return originalReopen(entry);
  };
  const result = await c.fallBack(lc, c.START_FAILED, lc.diagnostics(c.START_FAILED), null, 'launch-failed');
  assert.equal(result.lkgEntry.stage, 'daemon-Good');
  assert.deepEqual(lc.events.filter(e => Array.isArray(e) && e[0] === 'launchKept'), [['launchKept', 'daemon-Good']]);
});

test('a staging failure: refusal with a daemon, fallback without', async () => {
  const running = daemon('0.40.0');
  const refused = await c.connectWith(new FakeLc({ running, stageError: new Error('disk full') }), 'connect', opts);
  assert.equal(refused.refusal, c.STAGING_FAILED);
  assert.equal(refused.attempted, true);
  await assert.rejects(c.connectWith(new FakeLc({ stageError: new Error('disk full') }), 'connect', opts),
    error => error.code === 'launch-failed' && error.reason === 'disk full' && error.diagnostics.bundledVersion === '0.50.1');
});

test('a concurrent winner during staging is attached and the stage discarded', async () => {
  const winner = daemon('0.50.1');
  const lc = new FakeLc({ discoveries: [winner] });
  const result = await c.connectWith(lc, 'connect', opts);
  assert.equal(result.daemon, winner);
  assert.equal(has(lc, 'discard'), true);
  assert.equal(has(lc, 'launch'), false);
  const vanished = new FakeLc({ running: daemon('0.40.0'), discoveries: [null] });
  assert.equal((await c.connectWith(vanished, 'connect', opts)).refusal, c.HEALTH_UNCERTAIN);
});

test('a replacement that never takes over keeps the incumbent', async () => {
  const old = daemon('0.40.0');
  const lc = new FakeLc({ running: old, settles: [old] });
  const result = await c.connectWith(lc, 'connect', opts);
  assert.equal(result.daemon, old);
  assert.equal(result.refusal, c.REPLACEMENT_FAILED);
  assert.equal(result.refusalCode, 'replacement-failed');
  assert.equal(result.attempted, true);
  assert.equal(has(lc, 'record'), false);
  const gone = new FakeLc({ running: old, settles: [null] });
  await assert.rejects(c.connectWith(gone, 'connect', opts), error => error.reason === c.NONE_AFTER_REPLACEMENT && error.attempted === true);
});

test('handoff winners: newer attaches, older-than-before is refused, older still attaches with notice', async () => {
  const old = daemon('0.45.0');
  const lost = new FakeLc({ running: old, settles: [daemon('0.44.0')] });
  await assert.rejects(c.connectWith(lost, 'connect', { ...opts, replacementRetried: true }), error => error.code === 'handoff-lost');
  const between = new FakeLc({ running: old, settles: [daemon('0.46.0')], became: false });
  const result = await c.connectWith(between, 'connect', { ...opts, replacementRetried: true });
  assert.equal(result.refusal, c.OLDER_ATTACHED);
  assert.equal(has(between, 'record'), false, 'only the stage that became the daemon is recorded');
});

test('NativeLifecycle.settle polls until a daemon appears or 15 s pass', async () => {
  const clock = autoClock();
  const lc = new NativeLifecycle({ cache: '/nonexistent/cache', timers: clock.timers, now: clock.now, fetch: async () => { throw new Error('x'); } });
  const start = clock.now();
  assert.equal(await lc.settle(), null);
  assert.ok(clock.now() - start >= SETTLE_MS);
  assert.ok(clock.now() - start < SETTLE_MS + 1000);
  let polls = 0;
  const found = daemon('0.50.1');
  lc.discover = async () => (++polls === 4 ? found : null);
  const begin = clock.now();
  assert.equal(await lc.settle(), found);
  assert.equal(clock.now() - begin, 3 * 200);
});

test('replacement honors full SemVer, positive milliseconds and equal-content suppression', () => {
  const candidate = { versionText: '0.55.1', version: [0, 55, 1], buildTime: 3000, binarySha256: SHA };
  assert.deepEqual(c.replacement(candidate, { version: '0.55.1', buildTime: 2000, contentHash: 'b'.repeat(64) }, 'connect'), { replace: true });
  for (const buildTime of [0, 3000, 4000]) {
    assert.deepEqual(c.replacement(candidate, { version: '0.55.1', buildTime }, 'connect'), { replace: false });
  }
  assert.deepEqual(c.replacement(candidate, { version: '0.55.1', buildTime: 2000, contentHash: SHA.toUpperCase() }, 'connect'), { replace: false });
  assert.deepEqual(c.replacement(candidate, { version: '0.55.1', buildTime: 2000, contentHash: SHA }, 'replace'), { replace: true });
  assert.deepEqual(c.replacement({ ...candidate, versionText: '0.55.1-canary.10' }, { version: '0.55.1-canary.2' }, 'connect'), { replace: true });
  assert.deepEqual(c.replacement({ ...candidate, versionText: '0.55.1-dev' }, { version: '0.55.1' }, 'replace'), { refuse: c.NEWER_RUNNING });
});

test('late older daemon during staging gets one bounded replacement retry', async () => {
  const older = daemon('0.40.0'), winner = daemon('0.50.1-dev');
  const lc = new FakeLc({ discoveries: [older, older], settles: [winner] });
  const result = await c.connectWith(lc, 'connect', opts);
  assert.equal(result.daemon, winner);
  assert.equal(lc.events.filter(e => e === 'stage').length, 2);
  assert.ok(lc.events.some(e => e[0] === 'launch' && e[1].pid === older.id));
});

test('late older daemon winning launch is retried only once', async () => {
  const older = daemon('0.40.0'), winner = daemon('0.50.1-dev');
  const lc = new FakeLc({ discoveries: [null, older], settles: [older, winner] });
  const result = await c.connectWith(lc, 'connect', opts);
  assert.equal(result.daemon, winner);
  assert.equal(lc.events.filter(e => e[0] === 'launch').length, 2);
});

test('late-winner retry clears replace intent and retains prior work on early exits', async () => {
  for (const afterLaunch of [false, true]) {
    const initial = daemon('0.39.0'), late = daemon('0.40.0');
    const lc = new FakeLc({ running: initial, discoveries: afterLaunch ? [initial] : [late] });
    let selections = 0;
    lc.select = () => {
      if (++selections > 1) return { version: [0, 40, 0], versionText: '0.40.0' };
      return lc.selected;
    };
    lc.settles = [late];
    const result = await c.connectWith(lc, 'replace', opts);
    assert.equal(result.daemon, late);
    assert.equal(result.refusal, null);
    assert.equal(result.attempted, true);
    assert.equal(result.launched, afterLaunch ? 'daemon-New001' : null);
    assert.equal(lc.events.filter(e => e[0] === 'launch').length, afterLaunch ? 1 : 0,
      'equal late winner is attached instead of explicitly replaced');
  }
});

test('late-winner retry preserves launch provenance on refusal and error', async () => {
  for (const failure of ['auth', 'select', 'python', 'stage', 'error']) {
    const late = daemon('0.40.0', { noToken: failure === 'auth' });
    const lc = new FakeLc({ settles: [late] });
    lc.settles = [() => {
      if (failure === 'select') lc.selected = new Error('rejected');
      if (failure === 'python') lc.python = false;
      if (failure === 'stage') lc.stageError = new Error('disk full');
      return late;
    }];
    if (failure === 'error') {
      // Initial no-daemon Python check must succeed; the retry's check fails.
      let checks = 0;
      lc.pythonAvailable = () => { if (++checks > 1) throw new Error('probe failed'); return true; };
      await assert.rejects(c.connectWith(lc, 'replace', opts), error =>
        error.message === 'probe failed' && error.attempted === true && error.launched === 'daemon-New001');
    } else {
      const result = await c.connectWith(lc, 'replace', opts);
      assert.equal(result.daemon, late);
      assert.equal(result.attempted, true, failure);
      assert.equal(result.launched, 'daemon-New001', failure);
    }
  }
});

test('handoff validates equal-version identity, predecessor build time and full prerelease order', () => {
  const candidate = { versionText: '0.55.1', buildTime: 3000, binarySha256: 'a'.repeat(64) };
  const winner = { version: '0.55.1', buildTime: 2000, contentHash: 'b'.repeat(64) };
  assert.throws(() => c.attachWinner(winner, null, candidate), { reason: c.OLDER_WON });
  assert.equal(c.attachWinner(winner, { ...winner, buildTime: 1000 }, candidate).refusal, c.OLDER_ATTACHED);
  assert.throws(() => c.attachWinner(winner, { ...winner, buildTime: 2500 }, candidate), { reason: c.OLDER_WON });
  for (const buildTime of [0, 1000, 2000]) {
    assert.equal(c.attachWinner(winner, null, { ...candidate, buildTime }).refusal, null);
  }
  assert.equal(c.attachWinner({ ...winner, contentHash: candidate.binarySha256.toUpperCase() }, null, candidate).refusal, null);
  for (const buildTime of [0, 2000]) {
    assert.equal(c.attachWinner(winner, { ...winner, buildTime }, candidate).refusal, c.OLDER_ATTACHED);
  }
  assert.throws(() => c.attachWinner({ version: '0.55.0' }, null, candidate), { reason: c.OLDER_WON });
  assert.throws(() => c.attachWinner(winner, { version: 'unknown' }, candidate), { reason: c.OLDER_WON });
  assert.throws(() => c.attachWinner({ version: 'unknown' }, null, candidate), { reason: c.OLDER_WON });
  assert.throws(() => c.attachWinner({ version: '0.55.0-dev' }, { version: '0.55.0' }, candidate), { reason: c.OLDER_WON });
  assert.equal(c.attachWinner({ version: '0.55.0-canary.10' }, { version: '0.55.0-canary.2' }, candidate).refusal, c.OLDER_ATTACHED);
  assert.equal(c.attachWinner({ version: '0.55.1' }, null, { ...candidate, versionText: '0.55.1-dev' }).refusal, null);
});

// ---- first-crossing cutover -------------------------------------------------

const CUT56 = { version: [0, 56, 0], versionText: '0.56.0', source: 'bundled' };
const refusedLaunch = reason => ({ spawned: true, started: false, exitCode: 0, stderr: Buffer.alloc(0), reason });

test('cutover classification: owner versions, reason mapping, unknown reasons stay generic', () => {
  for (const [version, owner] of [['0.55.0', true], ['0.55.9', true], ['0.55.1-rc.2', true], ['0.56.0', false], ['0.54.9', false], ['1.55.0', false], ['garbage', false], [null, false]])
    assert.equal(c.isCutoverOwner(version), owner, String(version));
  assert.equal(c.cutoverReason('cutover_holders_active').code, 'cutover-holders-active');
  assert.equal(c.cutoverReason('cutover_records_unresolved').code, 'cutover-records-unresolved');
  assert.equal(c.cutoverReason('future_reason'), null);
  assert.equal(c.cutoverReason(undefined), null);
});

test('cutover absence: typed reasons throw typed ConnectionErrors, unknown falls back generically', async () => {
  for (const [reason, code, refusal] of [
    ['cutover_holders_active', 'cutover-holders-active', c.CUTOVER_HOLDERS_ACTIVE],
    ['cutover_records_unresolved', 'cutover-records-unresolved', c.CUTOVER_RECORDS_UNRESOLVED],
  ]) {
    const lc = new FakeLc({ select: CUT56, launch: refusedLaunch(reason) });
    await assert.rejects(c.connectWith(lc, 'connect', opts), error => {
      assert.equal(error.code, code);
      assert.equal(error.reason, refusal);
      assert.equal(error.attempted, true);
      assert.equal(error.launched, 'daemon-New001');
      assert.equal(error.launch.reason, reason);
      return true;
    });
    assert.deepEqual(lc.launchFlags, [false]);
  }
  const unknown = new FakeLc({ select: CUT56, launch: refusedLaunch('future_reason') });
  await assert.rejects(c.connectWith(unknown, 'connect', opts),
    error => error.code === 'launch-failed' && error.reason === c.START_FAILED);
});

test('cutover alive: typed reasons refuse on the running daemon; unknown stays replacement-failed', async () => {
  for (const [reason, code, refusal] of [
    ['cutover_holders_active', 'cutover-holders-active', c.CUTOVER_HOLDERS_ACTIVE],
    ['cutover_records_unresolved', 'cutover-records-unresolved', c.CUTOVER_RECORDS_UNRESOLVED],
    ['future_reason', 'replacement-failed', c.REPLACEMENT_FAILED],
  ]) {
    const running = daemon('0.55.1');
    const lc = new FakeLc({ running, select: CUT56, launch: refusedLaunch(reason), settles: [running] });
    const result = await c.connectWith(lc, 'connect', opts);
    assert.equal(result.daemon, running);
    assert.equal(result.refusalCode, code, reason);
    assert.equal(result.refusal, refusal);
    assert.equal(result.attempted, true);
    assert.ok(has(lc, 'collect'));
  }
});

test('cutover alive but settled on a different daemon: typed error, never the generic fallback', async () => {
  const running = daemon('0.55.1');
  const settled = daemon('0.55.9');
  const lc = new FakeLc({ running, select: CUT56, launch: refusedLaunch('cutover_holders_active'), settles: [settled] });
  await assert.rejects(c.connectWith(lc, 'connect', opts), error => error.code === 'cutover-holders-active');
});

test('a flagged launch is never handed to a running predecessor, and only absence carries the flag', async () => {
  const running = daemon('0.55.1');
  const alive = new FakeLc({ running, select: CUT56 });
  const refused = await c.connectWith(alive, 'connect', { ...opts, cutoverStopHolders: true });
  assert.equal(refused.refusalCode, 'cutover-holders-active');
  assert.equal(refused.daemon, running);
  assert.deepEqual(alive.launchFlags, []);
  assert.equal(has(alive, 'stage'), false);

  const fresh = daemon('0.56.0');
  const absent = new FakeLc({ select: CUT56, settles: [fresh] });
  assert.equal((await c.connectWith(absent, 'connect', { ...opts, cutoverStopHolders: true })).daemon, fresh);
  assert.deepEqual(absent.launchFlags, [true]);
  assert.deepEqual(absent.launchProofs, [null]);

  const proof = { pid: 42, version: '0.55.12', content_hash: 'e'.repeat(64) };
  const rescued = new FakeLc({ select: CUT56, settles: [daemon('0.56.0')] });
  assert.equal((await c.connectWith(rescued, 'connect', { ...opts, cutoverStopHolders: true, cutoverOwnerProof: proof })).daemon.version, '0.56.0');
  assert.deepEqual(rescued.launchFlags, [true]);
  assert.deepEqual(rescued.launchProofs, [proof]);
  const unflagged = new FakeLc({ running: daemon('0.49.0'), settles: [daemon('0.50.1')] });
  await c.connectWith(unflagged, 'replace', { ...opts, cutoverOwnerProof: proof });
  assert.deepEqual(unflagged.launchFlags, [false]);
  assert.deepEqual(unflagged.launchProofs, [null], 'unflagged launches ignore a supplied proof');

  // A supplied but unnormalizable proof on the flagged path fails closed
  // before any launch (discard + typed error), never reaching the starter.
  for (const bad of [
    { pid: 42, version: '0.55.12-dev', content_hash: 'e'.repeat(64) },
    { pid: 42, version: '0.56.0', content_hash: 'e'.repeat(64) },
    { pid: 42, version: '0.55.12', content_hash: 'not-a-hash' },
    { pid: 0, version: '0.55.12', content_hash: 'e'.repeat(64) },
    { pid: 42, version: '0.55.12', content_hash: 'e'.repeat(64), extra: 1 },
  ]) {
    const badLc = new FakeLc({ select: CUT56, settles: [daemon('0.56.0')] });
    await assert.rejects(c.connectWith(badLc, 'connect', { ...opts, cutoverStopHolders: true, cutoverOwnerProof: bad }),
      error => error.code === 'cutover-proof-invalid');
    assert.deepEqual(badLc.launchFlags, [], 'no launch for an invalid proof');
    assert.equal(badLc.events.includes('discard'), true, 'staged candidate discarded');
  }

  // A daemon appearing between staging and launch also refuses flagged work.
  const appeared = daemon('0.55.1');
  const raced = new FakeLc({ select: CUT56, discoveries: [appeared] });
  const racedResult = await c.connectWith(raced, 'connect', { ...opts, cutoverStopHolders: true });
  assert.equal(racedResult.refusalCode, 'cutover-holders-active');
  assert.equal(racedResult.daemon, appeared);
  assert.deepEqual(raced.launchFlags, []);
});

test('cutover retries never launch implicitly: replacementRetried/cutoverRetry cap at the chosen launches', async () => {
  for (const flags of [{ replacementRetried: true }, { cutoverRetry: true }, { replacementRetried: true, cutoverRetry: true }]) {
    const older = daemon('0.49.0');
    const lc = new FakeLc({ select: CUT56, settles: [older] });
    await assert.rejects(c.connectWith(lc, 'connect', { ...opts, ...flags }),
      error => error.code === 'handoff-lost');
    assert.equal(lc.events.filter(e => e[0] === 'launch').length, 1, JSON.stringify(flags));
  }
});

const ownerEntries = () => [
  { stage: 'daemon-Old', version: '0.50.0', binary_sha256: SHA },
  { stage: 'daemon-New', version: '0.56.0', binary_sha256: SHA },
  { stage: 'daemon-Owner', version: '0.55.1', binary_sha256: SHA },
];

test('reopenCutoverOwner: only the verified eligible 0.55.x package is returned as owner', async () => {
  const owner = daemon('0.55.1');
  const lc = new FakeLc({ recorded: ownerEntries(), settles: [owner] });
  const opened = await c.reopenCutoverOwner(lc);
  assert.equal(opened.eligible, true);
  assert.equal(opened.daemon, owner);
  assert.equal(opened.lkgEntry.stage, 'daemon-Owner');
  assert.deepEqual(lc.events.filter(e => Array.isArray(e) && e[0] === 'launchKept'), [['launchKept', 'daemon-Owner']]);
});

test('reopenCutoverOwner: floor-blocked and unreadable floors admit nothing', async () => {
  for (const floor of [Floor.at(0, 56), Floor.UNREADABLE]) {
    const lc = new FakeLc({ recorded: ownerEntries(), floor });
    assert.deepEqual(await c.reopenCutoverOwner(lc),
      { eligible: false, daemon: null, lkgEntry: null, lkgPackage: null, launch: null });
    assert.equal(has(lc, 'launchKept'), false);
  }
});

test('reopenCutoverOwner: a stale recorded version or a changed floor is never launched as the owner', async () => {
  { // Reopened bytes declare a different version than the recorded entry.
    const lc = new FakeLc({ recorded: ownerEntries() });
    lc.reopen = entry => ({ stageName: entry.stage, versionText: '0.54.0' });
    const opened = await c.reopenCutoverOwner(lc);
    assert.equal(opened.daemon, null);
    assert.equal(has(lc, 'launchKept'), false);
  }
  { // The floor commits between entry selection and launch.
    const lc = new FakeLc({ recorded: ownerEntries() });
    const floors = [Floor.ABSENT, Floor.at(0, 56)];
    lc.floor = () => floors.shift() || Floor.at(0, 56);
    const opened = await c.reopenCutoverOwner(lc);
    assert.equal(opened.eligible, true);
    assert.equal(opened.daemon, null);
    assert.equal(has(lc, 'launchKept'), false);
  }
});

test('reopenCutoverOwner: an unverified settled daemon is uncertain, and a failed reopen tries the next entry', async () => {
  for (const [label, settles, launch] of [
    ['settled version differs', [daemon('0.55.9')], { spawned: true, started: true, exitCode: 0, stderr: Buffer.alloc(0) }],
    ['launch did not start but a daemon appeared', [daemon('0.55.1')], { spawned: true, started: false, exitCode: 1, stderr: Buffer.alloc(0) }],
    ['nothing settled', [], { spawned: true, started: true, exitCode: 0, stderr: Buffer.alloc(0) }],
  ]) {
    const lc = new FakeLc({ recorded: ownerEntries(), settles, launch });
    lc.launchKept = pkg => { lc.events.push(['launchKept', pkg.stageName]); return launch; };
    const opened = await c.reopenCutoverOwner(lc);
    assert.equal(opened.eligible, true, label);
    assert.equal(opened.daemon, null, label);
    assert.equal(lc.events.filter(e => Array.isArray(e) && e[0] === 'launchKept').length, 1, label);
  }
  const entries = [
    { stage: 'daemon-Bad', version: '0.55.2', binary_sha256: SHA },
    { stage: 'daemon-Good', version: '0.55.1', binary_sha256: SHA },
  ];
  const good = daemon('0.55.1');
  const lc = new FakeLc({ recorded: entries, reopenFails: ['daemon-Bad'], settles: [good] });
  const opened = await c.reopenCutoverOwner(lc);
  assert.equal(opened.daemon, good);
  assert.equal(opened.lkgEntry.stage, 'daemon-Good');
});

test('reopenCutoverOwner: starter evidence and package digest must prove the settled daemon', async () => {
  const evidenceFor = (owner, patch = {}) => ({
    spawned: true, started: true, exitCode: 0, stderr: Buffer.alloc(0),
    starterEvidence: { outcome: 'started', pid: owner.endpoint.pid, port: owner.endpoint.port, version: owner.version, ...patch },
  });
  const scenarios = [
    ['missing starter evidence', (owner) => { const l = evidenceFor(owner); delete l.starterEvidence; return l; }, {}],
    ['late winner reported running', (owner) => evidenceFor(owner, { outcome: 'running' }), {}],
    ['changed pid', (owner) => evidenceFor(owner, { pid: owner.endpoint.pid + 1 }), {}],
    ['changed port', (owner) => evidenceFor(owner, { port: owner.endpoint.port + 1 }), {}],
    ['changed version', (owner) => evidenceFor(owner, { version: '0.55.9' }), {}],
    ['non-positive pid', (owner) => evidenceFor(owner, { pid: 0 }), {}],
    ['different digest at the same core', (owner) => evidenceFor(owner), { became: false }],
  ];
  for (const [label, makeLaunch, options] of scenarios) {
    const owner = daemon('0.55.1');
    const lc = new FakeLc({ recorded: ownerEntries(), settles: [owner], ...options });
    const launch = makeLaunch(owner);
    lc.launchKept = pkg => { lc.events.push(['launchKept', pkg.stageName]); return launch; };
    const opened = await c.reopenCutoverOwner(lc);
    assert.equal(opened.eligible, true, label);
    assert.equal(opened.daemon, null, `${label}: never handed back as an owner to stop`);
    assert.equal(lc.events.filter(e => Array.isArray(e) && e[0] === 'launchKept').length, 1, label);
  }
  { // A became() that cannot prove the digest fails closed too.
    const owner = daemon('0.55.1');
    const lc = new FakeLc({ recorded: ownerEntries(), settles: [owner] });
    lc.became = () => { throw new Error('unreadable running digest'); };
    lc.launchKept = () => evidenceFor(owner);
    assert.equal((await c.reopenCutoverOwner(lc)).daemon, null);
  }
});
