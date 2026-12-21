'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const rescue = require('../electron/remote-lock-rescue.cjs');

const LOCKS = fs.readFileSync(path.join(__dirname, 'fixtures', 'legacy-05512-locks.json'), 'utf8');
const freshLocks = () => JSON.parse(LOCKS);

const CONTAINMENT = "the locked job's containment domain is not proven empty";
const REASON_NOT_RECORDED = 'cleanup is not durably recorded';
const REASON_NOT_ACKED = 'cleanup has not been acknowledged';
const suffix = (profile, reason) => `${CONTAINMENT}: remote profile "${profile}" ${reason}`;

// One frozen 0.55.12 lock-failure item: Info carries attached=false,
// protocol/started_at=0, restart_safe=false, pid omitted, child absent,
// plus the session blob (which rescue code must never read).
function legacyItem({ domain, holder, profile, reason }) {
  return {
    id: holder, attached: false, protocol: 0, started_at: 0, restart_safe: false,
    session: { kind: 'exec', exec_id: 'SECRET_EXEC', cancel_token: 'SECRET_TOKEN' },
    lock_domain: domain, error: suffix(profile, reason),
  };
}

const CASES = [
  { domain: '11111111-1111-4111-8111-111111111111', holder: 'gc-pass1', profile: 'builder-1', reason: REASON_NOT_RECORDED, outcome: 'pass' },
  { domain: '22222222-2222-4222-8222-222222222222', holder: 'gc-fail1', profile: 'builder-1', reason: REASON_NOT_ACKED, outcome: 'fail' },
  { domain: '33333333-3333-4333-8333-333333333333', holder: 'gc-time1', profile: 'offload2', reason: REASON_NOT_RECORDED, outcome: 'timeout' },
  { domain: '44444444-4444-4444-8444-444444444444', holder: 'gc-fenc1', profile: 'offload2', reason: REASON_NOT_ACKED, outcome: 'fenced' },
  { domain: '55555555-5555-4555-8555-555555555555', holder: 'gc-stop1', profile: 'builder-1', reason: REASON_NOT_RECORDED, outcome: 'stopped' },
  { domain: '66666666-6666-4666-8666-666666666666', holder: 'gc-canc1', profile: 'offload2', reason: REASON_NOT_ACKED, outcome: 'cancelled' },
];
const legacyItems = cases => cases.map(legacyItem);
const modernItems = cases => cases.map(c => ({
  ...legacyItem(c), lock_profile: c.profile, remote_unverified_terminal: true,
}));
const sourceOf = items => rescue.extractRemainingSource(items);
const legacyBuild = (items, locks = freshLocks()) => rescue.buildEvidence(
  sourceOf(items), { version: '0.55.12', legacyCutover: true, locksView: locks });

test('legacy evidence: every accepted terminal outcome correlates exactly', () => {
  const evidence = legacyBuild(legacyItems(CASES));
  assert.equal(evidence.legacy, true);
  assert.equal(evidence.count, 6);
  assert.deepEqual(evidence.profiles, ['builder-1', 'offload2']);
  assert.deepEqual(evidence.domains, CASES.map(c => c.domain).sort());
  assert.deepEqual(evidence.holderIds, CASES.map(c => c.holder).sort());
  assert.deepEqual(evidence.entries.map(e => e.outcome).sort(),
    ['cancelled', 'fail', 'fenced', 'pass', 'stopped', 'timeout']);
  for (const entry of evidence.entries) {
    const c = CASES.find(x => x.domain === entry.domain);
    assert.equal(entry.profile, c.profile);
    assert.equal(entry.reason, c.reason === REASON_NOT_RECORDED ? 'not_durably_recorded' : 'not_acknowledged');
    assert.ok(entry.execId.startsWith('exec_'));
    assert.ok(entry.finishedAt > 0);
  }
  // No session material is ever carried into evidence.
  assert.equal(JSON.stringify(evidence).includes('SECRET'), false);
});

test('legacy evidence never reads the session field (getter trap)', () => {
  let reads = 0;
  const hostile = { ...CASES[0] };
  const item = legacyItem(hostile);
  delete item.session;
  Object.defineProperty(item, 'session', {
    enumerable: true,
    get() { reads++; throw new Error('SECRET_GETTER'); },
  });
  const source = sourceOf([item]);
  assert.equal(reads, 0);
  assert.equal('session' in source[0], false);
  const evidence = rescue.buildEvidence(source, {
    version: '0.55.12', legacyCutover: true,
    locksView: { active: [], queued: [], history: freshLocks().history.filter(h => h.attempt_id === CASES[0].domain) },
  });
  assert.equal(evidence.count, 1);
  assert.equal(reads, 0);
});

test('legacy negatives: released, active/queued, missing, duplicate, mismatched history', () => {
  const one = [CASES[0]];
  // released outcome (the frozen fixture's seventh row is released)
  const released = legacyItems([{ ...CASES[0], domain: '77777777-7777-4777-8777-777777777777' }]);
  assert.equal(legacyBuild(released), null, 'released history outcome');
  // duplicate history match
  const dup = freshLocks();
  dup.history.push({ ...dup.history[0] });
  assert.equal(legacyBuild(legacyItems(one), dup), null, 'duplicate history');
  // missing history
  const missing = freshLocks();
  missing.history = missing.history.filter(h => h.attempt_id !== CASES[0].domain);
  assert.equal(legacyBuild(legacyItems(one), missing), null, 'missing history');
  // state/outcome inconsistency
  const inconsistent = freshLocks();
  inconsistent.history[0].state = 'fail';
  assert.equal(legacyBuild(legacyItems(one), inconsistent), null, 'state != outcome');
  // bad outcome vocabulary
  const badOutcome = freshLocks();
  badOutcome.history[0].state = 'released'; badOutcome.history[0].outcome = 'released';
  assert.equal(legacyBuild(legacyItems(one), badOutcome), null, 'released outcome field');
  // empty exec_id / zero finished_at
  for (const mutate of [
    h => { h.exec_id = ''; },
    h => { h.exec_id = 42; },
    h => { h.finished_at = 0; },
    h => { h.finished_at = -5; },
    h => { h.finished_at = 1.5; },
    h => { delete h.finished_at; },
    h => { h.profile = 'other-host'; },
  ]) {
    const view = freshLocks();
    mutate(view.history[0]);
    assert.equal(legacyBuild(legacyItems(one), view), null);
  }
  // active/queued match for the domain
  const active = freshLocks();
  active.active = [{ attempt_id: CASES[0].domain, profile: 'builder-1', exec_id: 'exec_a-b-c', state: 'active', outcome: 'x', finished_at: 0 }];
  assert.equal(legacyBuild(legacyItems(one), active), null, 'active match');
  const queued = freshLocks();
  queued.queued = [{ attempt_id: CASES[0].domain }];
  assert.equal(legacyBuild(legacyItems(one), queued), null, 'queued match');
  // malformed locks view shapes
  for (const view of [null, {}, { active: [], queued: [] }, { active: {}, queued: [], history: [] }, 'x']) {
    assert.equal(legacyBuild(legacyItems(one), view), null);
  }
});

test('legacy negatives: frozen-shape and suffix violations refuse the whole census', () => {
  const mutateItem = mutate => {
    const items = legacyItems([CASES[0]]);
    mutate(items[0]);
    return items;
  };
  const bad = [
    item => { item.attached = true; },
    item => { delete item.attached; },
    item => { item.pid = 4300; },
    item => { item.protocol = 1; },
    item => { item.started_at = 1700000000000; },
    item => { item.restart_safe = true; },
    item => { item.child = { state: 'running', mode: 'pipe' }; },
    item => { item.cause = 'token'; },
    item => { delete item.id; },
    item => { item.lock_domain = 'not-a-uuid'; },
    item => { item.error = CONTAINMENT; },
    item => { item.error = suffix('builder-1', REASON_NOT_RECORDED) + ': SECRET_TAIL'; },
    item => { item.error = suffix('local', REASON_NOT_RECORDED); },
    item => { item.error = suffix('LOCAL', REASON_NOT_RECORDED); },
    item => { item.error = suffix('-leading-dash', REASON_NOT_RECORDED); },
    item => { item.error = suffix('a'.repeat(65), REASON_NOT_RECORDED); },
    item => { item.error = suffix('has space', REASON_NOT_RECORDED); },
    item => { item.error = suffix('a/b', REASON_NOT_RECORDED); },
    item => { item.error = `${CONTAINMENT}: remote profile builder-1 ${REASON_NOT_RECORDED}`; },
    item => { item.lock_profile = 'builder-1'; },
    item => { item.remote_unverified_terminal = true; },
    item => { item.remote_cleanup_state = 'acked'; },
  ];
  for (const mutate of bad) {
    assert.equal(legacyBuild(mutateItem(mutate)), null);
  }
  // One bad item among good ones refuses everything (raw count rule).
  const mixed = legacyItems(CASES);
  mixed[2].attached = true;
  assert.equal(legacyBuild(mixed), null);
  // Duplicate domains refuse.
  const dupeDomain = legacyItems(CASES);
  dupeDomain[1].lock_domain = dupeDomain[0].lock_domain;
  assert.equal(legacyBuild(dupeDomain), null);
  // Empty census refuses.
  assert.equal(rescue.buildEvidence([], { version: '0.55.12', legacyCutover: true, locksView: freshLocks() }), null);
  assert.equal(rescue.buildEvidence(sourceOf([]), { version: '0.55.12', legacyCutover: true, locksView: freshLocks() }), null);
});

test('version gating: legacy only in explicit cutover, modern core gates, garbage refuses', () => {
  const items = legacyItems([CASES[0]]);
  assert.ok(rescue.buildEvidence(sourceOf(items), { version: '0.55.12', legacyCutover: true, locksView: freshLocks() }));
  assert.equal(rescue.buildEvidence(sourceOf(items), { version: '0.55.12', legacyCutover: false, locksView: freshLocks() }), null);
  assert.equal(rescue.buildEvidence(sourceOf(items), { version: '0.55.12', locksView: freshLocks() }), null);
  // 0.55.13-dev classifies legacy by core and is accepted in cutover.
  assert.ok(rescue.buildEvidence(sourceOf(items), { version: '0.55.13-dev', legacyCutover: true, locksView: freshLocks() }));
  assert.equal(rescue.buildEvidence(sourceOf(items), { version: '0.55.13-dev', locksView: freshLocks() }), null);
  // Older/newer garbage versions refuse both shapes.
  for (const version of ['', 'dev', '0.54.9', '1.0.0', '0.55', 'v0.55.12.1', 42, null, undefined]) {
    assert.equal(rescue.buildEvidence(sourceOf(items), { version, legacyCutover: true, locksView: freshLocks() }), null, String(version));
  }
});

test('modern evidence: spine fields required and matching, no cleanup proof', () => {
  const two = [CASES[0], CASES[2]];
  const items = modernItems(two);
  const build = (list, overrides = {}) => rescue.buildEvidence(sourceOf(list), {
    version: '0.56.0-canary.4', locksView: freshLocks(), ...overrides,
  });
  const evidence = build(items);
  assert.equal(evidence.legacy, false);
  assert.equal(evidence.count, 2);
  assert.deepEqual(evidence.profiles, ['builder-1', 'offload2']);
  assert.equal(evidence.entries[0].execId, null);
  // Without a locks view it still classifies on the spine alone.
  assert.ok(rescue.buildEvidence(sourceOf(items), { version: '0.56.0' }));
  assert.ok(rescue.buildEvidence(sourceOf(items), { version: '0.57.0-dev' }));
  const mutations = [
    list => { delete list[0].remote_unverified_terminal; },
    list => { list[0].remote_unverified_terminal = false; },
    list => { list[0].remote_unverified_terminal = 'true'; },
    list => { list[0].lock_profile = 'other-host'; },
    list => { delete list[0].lock_profile; },
    list => { list[0].lock_profile = 'bad profile'; },
    list => { list[0].remote_cleanup_state = 'acked'; },
    list => { list[0].remote_cleanup_state = 'never_started'; },
    list => { list[0].remote_cleanup_state = 'unrecorded'; },
    list => { list[0].attached = true; },
    list => { list[0].pid = 12; },
  ];
  for (const mutate of mutations) {
    const list = modernItems(two);
    mutate(list);
    assert.equal(build(list), null);
  }
  // Empty-string cleanup state is the wire encoding of no proof.
  assert.ok(build(items.map((item, i) => i === 0 ? { ...item, remote_cleanup_state: '' } : item)));
  // Legacy items never satisfy the modern gate.
  assert.equal(build(legacyItems(two)), null);
  // An active match still refuses modern when a locks view is read.
  const view = freshLocks();
  view.active = [{ attempt_id: CASES[0].domain }];
  assert.equal(build(items, { locksView: view }), null);
});

test('census: verified live non-lock residuals, PTY and pipe; lock ids only in dead shape', () => {
  const lockIds = new Set(['gc-pass1']);
  const listing = holders => ({ holders, failures: [], can_stop: true });
  const pty = { id: 'term1', pid: 4300, protocol: 1, started_at: 3000, restart_safe: true, attached: true, child: { state: 'running', mode: 'pty', pid: 4301 } };
  const pipe = { id: 'sess1', pid: 4400, protocol: 1, started_at: 3100, restart_safe: false, attached: false };
  const deadLock = { id: 'gc-pass1', protocol: 0, started_at: 0, restart_safe: false, attached: false };
  const census = rescue.summarizeHolderCensus(listing([pty, pipe, deadLock]), lockIds);
  assert.deepEqual(census.residuals.map(r => r.id), ['sess1', 'term1']);
  assert.equal(census.residuals[1].childMode, 'pty');
  // A live-looking lock-id holder contradicts the 409 census.
  assert.equal(rescue.summarizeHolderCensus(listing([{ ...deadLock, pid: 5 }]), lockIds), null);
  assert.equal(rescue.summarizeHolderCensus(listing([{ ...deadLock, protocol: 1 }]), lockIds), null);
  // Unknown-shape non-lock holders refuse: guessed stops are forbidden.
  for (const holder of [
    { id: 'h1', attached: true },
    { id: 'h1', pid: 1, protocol: 1, started_at: 5, attached: 'yes' },
    { id: 'h1', pid: 1, protocol: 0, started_at: 5, attached: true },
    { id: 'h1', pid: 1, protocol: 1, started_at: 0, attached: true },
    { id: 'h1', pid: 1, protocol: 1, started_at: 5, attached: true, child: { mode: 'weird' } },
    { id: 'h1', pid: 1, protocol: 1, started_at: 5, attached: true, child: 'running' },
  ]) {
    assert.equal(rescue.summarizeHolderCensus(listing([holder]), lockIds), null, JSON.stringify(holder.id) + String(holder.pid));
  }
  // Incomplete listing, duplicate ids, malformed shapes refuse.
  assert.equal(rescue.summarizeHolderCensus({ holders: [], incomplete: true }, lockIds), null);
  assert.equal(rescue.summarizeHolderCensus(listing([pty, { ...pty }]), lockIds), null);
  assert.equal(rescue.summarizeHolderCensus({ holders: 'x' }, lockIds), null);
  assert.equal(rescue.summarizeHolderCensus(null, lockIds), null);
  // Session getters on holder entries are never read.
  let reads = 0;
  const trapped = { ...pipe, id: 'sess2' };
  Object.defineProperty(trapped, 'session', { enumerable: true, get() { reads++; throw new Error('SECRET'); } });
  const trappedCensus = rescue.summarizeHolderCensus(listing([trapped]), lockIds);
  assert.equal(trappedCensus.residuals.length, 1);
  assert.equal(reads, 0);
});

test('owner proof projects the normalized 0.55.x core and requires a real hash', () => {
  const hash = 'a'.repeat(64);
  assert.deepEqual(
    rescue.ownerProofFromHealth({ pid: 4242, version: '0.55.13-dev', contentHash: hash }),
    { pid: 4242, version: '0.55.13', content_hash: hash });
  assert.deepEqual(
    rescue.ownerProofFromHealth({ pid: 4242, version: '0.55.12', contentHash: hash }),
    { pid: 4242, version: '0.55.12', content_hash: hash });
  for (const bad of [
    { pid: 0, version: '0.55.12', contentHash: hash },
    { pid: 1.5, version: '0.55.12', contentHash: hash },
    { pid: 4242, version: '0.56.0', contentHash: hash },
    { pid: 4242, version: '0.55.12', contentHash: 'A'.repeat(64) },
    { pid: 4242, version: '0.55.12', contentHash: 'abc' },
    { pid: 4242, version: '0.55.12', contentHash: '' },
    { pid: 4242, version: '0.55.12' },
    { pid: 4242, contentHash: hash },
  ]) {
    assert.equal(rescue.ownerProofFromHealth(bad), null);
  }
  assert.equal(rescue.sameOwnerProof(
    { pid: 1, version: '0.55.12', content_hash: hash },
    { pid: 1, version: '0.55.12', content_hash: hash }), true);
});

test('version classification follows the numeric core through dev/canary', () => {
  assert.equal(rescue.classifyDaemonVersion('0.55.12').kind, 'legacy');
  assert.equal(rescue.classifyDaemonVersion('0.55.13-dev').kind, 'legacy');
  assert.equal(rescue.classifyDaemonVersion('0.56.0').kind, 'modern');
  assert.equal(rescue.classifyDaemonVersion('0.56.0-canary.4').kind, 'modern');
  assert.equal(rescue.classifyDaemonVersion('0.56.0-dev').kind, 'modern');
  assert.equal(rescue.classifyDaemonVersion('0.54.1'), null);
  assert.equal(rescue.classifyDaemonVersion('garbage'), null);
  assert.equal(rescue.classifyDaemonVersion(''), null);
});
