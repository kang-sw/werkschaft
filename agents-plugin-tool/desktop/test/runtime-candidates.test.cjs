'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { fixture } = require('../scripts/daemon-fixture.cjs');
const candidates = require('../electron/runtime-candidates.cjs');
const { PLATFORM, stageRuntime } = require('./runtime-harness.cjs');

function setup(t) {
  const fx = fixture(t, PLATFORM);
  const runtimeUpdates = path.join(fx.userData, 'runtime-updates');
  const select = (extra = {}) => candidates.selectCandidate({
    resourcesDir: fx.appRoot, development: null, runtimeUpdates, quarantine: [], apiVersion: 1, platform: PLATFORM, ...extra,
  });
  const stage = (version, options) => stageRuntime(runtimeUpdates, fx.bundled.root, version, options);
  return { fx, runtimeUpdates, select, stage };
}

test('only the bundled package: it is selected', (t) => {
  const { select, fx } = setup(t);
  const chosen = select();
  assert.equal(chosen.source, 'bundled');
  assert.equal(chosen.root, fx.bundled.root);
  assert.deepEqual(chosen.version, [0, 50, 1]);
});

test('a staged runtime with a higher core wins', (t) => {
  const { select, stage } = setup(t);
  stage('0.50.9');
  const high = stage('0.51.0');
  const chosen = select();
  assert.equal(chosen.source, 'staged');
  assert.equal(chosen.root, high.dir);
  assert.deepEqual(chosen.version, [0, 51, 0]);
  assert.equal(chosen.dirName, high.name);
  assert.equal(chosen.marker.archive_sha256, high.archive);
});

test('a tie on SemVer precedence goes to the bundled package', (t) => {
  const { select, stage } = setup(t);
  stage('0.50.1-dev');
  assert.equal(select().source, 'bundled');
});

test('on an equal core the release outranks the bundled prerelease', (t) => {
  const { select, stage } = setup(t);
  // The bundled fixture is 0.50.1-dev; 0.50.1 has higher precedence.
  const release = stage('0.50.1');
  assert.equal(select().root, release.dir);
});

test('selection prefers 0.55.1 over 0.55.1-canary.3 and canary.10 over canary.2', (t) => {
  const { select, stage } = setup(t);
  stage('0.55.1-canary.2');
  const ten = stage('0.55.1-canary.10');
  assert.equal(select().root, ten.dir);
  stage('0.55.1-canary.3');
  const release = stage('0.55.1');
  const chosen = select();
  assert.equal(chosen.root, release.dir);
  assert.equal(chosen.metadata.version, '0.55.1');
});

test('a lower staged runtime never beats the bundled package', (t) => {
  const { select, stage } = setup(t);
  stage('0.49.7');
  assert.equal(select().source, 'bundled');
});

test('quarantined directories are ignored', (t) => {
  const { select, stage } = setup(t);
  const bad = stage('0.52.0');
  const good = stage('0.51.0');
  const skipped = [];
  const chosen = select({ quarantine: [{ dir: bad.name, version: '0.52.0', reason: 'x', at: '' }], skipped });
  assert.equal(chosen.root, good.dir);
  assert.deepEqual(skipped, [{ dir: bad.name, reason: 'quarantined' }]);
});

test('*.partial directories and dot directories are ignored', (t) => {
  const { select, stage } = setup(t);
  const partial = stage('0.52.0');
  fs.renameSync(partial.dir, `${partial.dir}.partial`);
  const hidden = stage('0.53.0');
  fs.renameSync(hidden.dir, path.join(path.dirname(hidden.dir), `.${hidden.name}`));
  const skipped = [];
  assert.equal(select({ skipped }).source, 'bundled');
  assert.deepEqual(skipped, []);
});

test('min_shell_api above the shell API is ignored', (t) => {
  const { select, stage } = setup(t);
  stage('0.52.0', { minShellApi: 2 });
  const skipped = [];
  assert.equal(select({ skipped }).source, 'bundled');
  assert.equal(skipped[0].reason, 'min_shell_api');
  assert.equal(select({ apiVersion: 2 }).source, 'staged');
});

test('an mcp_protocol other than the bundled contract is ignored', (t) => {
  const { select, stage } = setup(t);
  stage('0.52.0', { protocol: '2026-01-01' });
  const skipped = [];
  assert.equal(select({ skipped }).source, 'bundled');
  assert.equal(skipped[0].reason, 'mcp_protocol');
});

test('a marker that disagrees with its package protocol is ignored', (t) => {
  const { select, stage } = setup(t);
  stage('0.52.0', { protocol: '2026-01-01', markerProtocol: '2025-03-26' });
  const skipped = [];
  assert.equal(select({ skipped }).source, 'bundled');
  assert.equal(skipped[0].reason, 'package mcp_protocol mismatch');
});

test('a missing, invalid or misnamed marker is ignored', (t) => {
  const { select, stage, runtimeUpdates } = setup(t);
  stage('0.52.0', { marker: false });
  const misnamed = stage('0.53.0');
  fs.renameSync(misnamed.dir, path.join(runtimeUpdates, '0.53.0-0000000000000000'));
  const broken = stage('0.54.0');
  fs.writeFileSync(path.join(broken.dir, 'runtime-update.json'), '{"schema_version":1}');
  const skipped = [];
  assert.equal(select({ skipped }).source, 'bundled');
  assert.equal(skipped.length, 3);
});

test('a staged package failing validateDaemonRoot is ignored', (t) => {
  const { select, stage } = setup(t);
  const tampered = stage('0.52.0');
  fs.writeFileSync(path.join(tampered.dir, 'rsrc', 'hello', 'hello.md'), 'tampered');
  const unlisted = stage('0.53.0');
  fs.writeFileSync(path.join(unlisted.dir, 'skills', 'hello', 'extra.md'), 'x');
  const skipped = [];
  assert.equal(select({ skipped }).source, 'bundled');
  assert.equal(skipped.length, 2);
});

test('a marker version that is not the package version is ignored', (t) => {
  const { select, stage } = setup(t);
  const liar = stage('0.52.0');
  const marker = JSON.parse(fs.readFileSync(path.join(liar.dir, 'runtime-update.json'), 'utf8'));
  const metadataFile = fs.readdirSync(liar.dir).find(name => name.endsWith('.metadata.json'));
  const metadata = JSON.parse(fs.readFileSync(path.join(liar.dir, metadataFile), 'utf8'));
  assert.equal(marker.version, metadata.version);
  marker.version = '0.52.0';
  metadata.version = '0.52.1';
  fs.writeFileSync(path.join(liar.dir, metadataFile), JSON.stringify(metadata));
  const contract = JSON.parse(fs.readFileSync(path.join(liar.dir, 'runtime.json'), 'utf8'));
  contract.plugin_version = '0.52.1';
  fs.writeFileSync(path.join(liar.dir, 'runtime.json'), JSON.stringify(contract));
  const skipped = [];
  assert.equal(select({ skipped }).source, 'bundled');
  assert.equal(skipped[0].reason, 'marker version mismatch');
});

test('bundledOnly and the development override ignore staged runtimes', (t) => {
  const { select, stage, fx } = setup(t);
  stage('0.59.0');
  assert.equal(select({ bundledOnly: true }).source, 'bundled');
  const dev = select({ development: fx.dev.root });
  assert.equal(dev.source, 'development');
  assert.deepEqual(dev.version, [0, 50, 3]);
});

test('a rejected bundled package still lets a valid staged runtime run', (t) => {
  const { select, stage, fx } = setup(t);
  stage('0.51.0');
  fs.writeFileSync(path.join(fx.bundled.root, 'rsrc', 'hello', 'hello.md'), 'tampered');
  // The bundled contract still names the protocol, so the staged one is admitted.
  assert.equal(select().source, 'staged');
  fs.rmSync(path.join(fx.userData, 'runtime-updates'), { recursive: true });
  assert.throws(() => select(), error => error.variant === 'HashMismatch');
});

test('pickHighest keeps the first of equal precedence', () => {
  const a = { version: [1, 2, 3], id: 'a' }, b = { version: [1, 2, 3], id: 'b' }, c = { version: [1, 2, 2], id: 'c' };
  assert.equal(candidates.pickHighest([a, b, c]).id, 'a');
  assert.equal(candidates.pickHighest([c, b, a]).id, 'b');
  assert.equal(candidates.pickHighest([]), null);
});

test('pickHighest ranks the declared metadata version by SemVer precedence', () => {
  const at = (version, id) => ({ version: [0, 55, 1], metadata: { version }, id });
  const canary3 = at('0.55.1-canary.3', 'c3'), release = at('0.55.1', 'r'), canary10 = at('0.55.1-canary.10', 'c10');
  assert.equal(candidates.pickHighest([canary3, release, canary10]).id, 'r');
  assert.equal(candidates.pickHighest([canary3, canary10]).id, 'c10');
  assert.equal(candidates.pickHighest([at('0.55.1-canary.3', 'first'), canary3]).id, 'first');
});

test('a marker naming another prerelease of the package core is ignored', (t) => {
  const { select, stage } = setup(t);
  const liar = stage('0.52.0-canary.2');
  const metadataFile = fs.readdirSync(liar.dir).find(name => name.endsWith('.metadata.json'));
  const metadata = JSON.parse(fs.readFileSync(path.join(liar.dir, metadataFile), 'utf8'));
  metadata.version = '0.52.0-canary.1';
  fs.writeFileSync(path.join(liar.dir, metadataFile), JSON.stringify(metadata));
  const skipped = [];
  assert.equal(select({ skipped }).source, 'bundled');
  assert.equal(skipped[0].reason, 'marker version mismatch');
});

test('stagedCandidate maps marker and gate failures to Unavailable', (t) => {
  const { stage } = setup(t);
  const runtime = stage('0.52.0', { minShellApi: 3 });
  assert.throws(() => candidates.stagedCandidate({ dir: runtime.dir, apiVersion: 1, mcpProtocol: '2025-03-26', platform: PLATFORM }),
    error => error.variant === 'Unavailable' && /min_shell_api/.test(error.message));
  const ok = candidates.stagedCandidate({ dir: runtime.dir, apiVersion: 3, mcpProtocol: '2025-03-26', platform: PLATFORM });
  assert.equal(ok.source, 'staged');
});

test('quarantine.json round-trips and ignores duplicates', (t) => {
  const { fx } = setup(t);
  const file = path.join(fx.userData, 'runtime-updates', 'quarantine.json');
  assert.deepEqual(candidates.readQuarantine(file), []);
  const entry = { dir: '0.52.0-0123456789abcdef', version: '0.52.0', reason: 'unhealthy', at: '2026-11-29T00:00:00Z' };
  const after = candidates.addQuarantine(file, [], entry);
  assert.deepEqual(after, [entry]);
  assert.deepEqual(JSON.parse(fs.readFileSync(file, 'utf8')), { schema_version: 1, entries: [entry] });
  assert.deepEqual(candidates.readQuarantine(file), [entry]);
  const before = fs.statSync(file).mtimeMs;
  fs.utimesSync(file, new Date(0), new Date(0));
  assert.equal(candidates.addQuarantine(file, after, { ...entry, reason: 'again' }), after);
  assert.equal(fs.statSync(file).mtimeMs, 0, 'a duplicate writes nothing');
  assert.ok(before > 0);
  fs.writeFileSync(file, '{"schema_version":2,"entries":[]}');
  assert.deepEqual(candidates.readQuarantine(file), []);
  fs.writeFileSync(file, 'not json');
  assert.deepEqual(candidates.readQuarantine(file), []);
});

test('bundledProtocol reads the contract without validation', (t) => {
  const { fx } = setup(t);
  assert.equal(candidates.bundledProtocol(fx.bundled.root), '2025-03-26');
  assert.equal(candidates.bundledProtocol(path.join(fx.base, 'missing')), null);
});
