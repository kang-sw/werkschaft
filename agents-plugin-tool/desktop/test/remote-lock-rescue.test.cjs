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

test('census: only a verified RUNNING PTY residual in legacy mode; lock ids only in exact dead shape', () => {
  const lockIds = new Set(['gc-pass1']);
  const listing = (holders, extra = {}) => ({ holders, failures: [], can_stop: true, ...extra });
  const legacy = { allowResiduals: true };
  const pty = { id: 'term1', pid: 4300, protocol: 1, started_at: 3000, restart_safe: true, attached: true, child: { state: 'running', mode: 'pty', pid: 4301 } };
  const pipe = { id: 'sess1', pid: 4400, protocol: 1, started_at: 3100, restart_safe: false, attached: false };
  const deadLock = { id: 'gc-pass1', protocol: 0, started_at: 0, restart_safe: false, attached: false };
  const census = rescue.summarizeHolderCensus(listing([pty, deadLock]), lockIds, legacy);
  assert.deepEqual(census.residuals.map(r => r.id), ['term1']);
  assert.equal(census.residuals[0].childMode, 'pty');
  assert.equal(census.residuals[0].childState, 'running');
  // Dead lock entries alone are fine in either mode.
  assert.deepEqual(rescue.summarizeHolderCensus(listing([deadLock]), lockIds).residuals, []);
  assert.deepEqual(rescue.summarizeHolderCensus(listing([deadLock]), lockIds, legacy).residuals, []);
  // Modern (no residual allowance) refuses any non-lock holder entry,
  // even a verified PTY: nothing is stopped via /holders on modern.
  assert.equal(rescue.summarizeHolderCensus(listing([pty]), lockIds), null);
  assert.equal(rescue.summarizeHolderCensus(listing([pty]), lockIds, { allowResiduals: false }), null);
  // Pipe, absent-child, and non-running PTY holders cannot positively
  // prove they are not a lock that arrived after the 409.
  for (const holder of [
    pipe,
    { id: 'sess1', pid: 4400, protocol: 1, started_at: 3100, restart_safe: false, attached: true, child: { state: 'running', mode: 'pipe', pid: 4401 } },
    { ...pty, child: { state: 'exited', mode: 'pty' } },
    { ...pty, child: { state: 'none', mode: 'pty' } },
    { ...pty, child: { state: 'running' } },
    { ...pty, child: { mode: 'pty' } },
    { ...pty, child: { state: 'running', mode: 'weird' } },
    { ...pty, child: 'running' },
    { ...pty, cause: 'no_answer' },
    { ...pty, attached: false },
    { id: 'term9', pid: 4300, protocol: 1, started_at: 3000, attached: true, child: { state: 'running', mode: 'pty' } },
    { ...pty, id: 'bin' },
    { ...pty, id: 'bad id' },
    { ...pty, id: 'durable.abc' },
    { ...pty, id: 'a'.repeat(65) },
    { ...pty, id: '-leading' },
  ]) {
    assert.equal(rescue.summarizeHolderCensus(listing([holder]), lockIds, legacy), null, JSON.stringify(holder));
  }
  // can_stop must be true for a residual to be stoppable evidence.
  assert.equal(rescue.summarizeHolderCensus(listing([pty], { can_stop: false }), lockIds, legacy), null);
  assert.equal(rescue.summarizeHolderCensus({ holders: [pty], failures: [] }, lockIds, legacy), null);
  // A live-looking, attached, or otherwise contradictory lock-id
  // holder contradicts the 409 census in either mode.
  for (const holder of [
    { ...deadLock, pid: 5 },
    { ...deadLock, protocol: 1 },
    { ...deadLock, started_at: 5 },
    { ...deadLock, attached: true },
    { ...deadLock, attached: 'no' },
    { ...deadLock, restart_safe: true },
    { ...deadLock, cause: 'token' },
    { ...deadLock, child: { state: 'running', mode: 'pty' } },
    { ...deadLock, pid: 'x' },
  ]) {
    assert.equal(rescue.summarizeHolderCensus(listing([holder]), lockIds, legacy), null, JSON.stringify(holder));
    assert.equal(rescue.summarizeHolderCensus(listing([holder]), lockIds), null);
  }
  // Unknown-shape non-lock holders refuse in legacy mode too.
  for (const holder of [
    { id: 'h1', attached: true },
    { id: 'h1', pid: 1, protocol: 1, started_at: 5, attached: 'yes', restart_safe: true, child: { state: 'running', mode: 'pty' } },
    { id: 'h1', pid: 1, protocol: 0, started_at: 5, attached: true, restart_safe: true, child: { state: 'running', mode: 'pty' } },
    { id: 'h1', pid: 1, protocol: 1, started_at: 0, attached: true, restart_safe: true, child: { state: 'running', mode: 'pty' } },
  ]) {
    assert.equal(rescue.summarizeHolderCensus(listing([holder]), lockIds, legacy), null);
  }
  // Incomplete listing, duplicate ids, malformed shapes refuse.
  assert.equal(rescue.summarizeHolderCensus({ holders: [], incomplete: true }, lockIds, legacy), null);
  assert.equal(rescue.summarizeHolderCensus(listing([pty, { ...pty }]), lockIds, legacy), null);
  assert.equal(rescue.summarizeHolderCensus({ holders: 'x' }, lockIds, legacy), null);
  assert.equal(rescue.summarizeHolderCensus(null, lockIds, legacy), null);
  // Session getters on holder entries are never read.
  let reads = 0;
  const trapped = { ...pty, id: 'term2' };
  Object.defineProperty(trapped, 'session', { enumerable: true, get() { reads++; throw new Error('SECRET'); } });
  const trappedCensus = rescue.summarizeHolderCensus(listing([trapped]), lockIds, legacy);
  assert.equal(trappedCensus.residuals.length, 1);
  assert.equal(reads, 0);
});

test('locks view: error field, malformed attempt ids, casing, and host_id fail closed without partial matches', () => {
  const one = [CASES[0]];
  const items = legacyItems(one);
  // /api/locks error (lock_view.go) is failed evidence, as is a
  // malformed non-string error value.
  for (const error of ['lock state unavailable', 42, { message: 'x' }]) {
    const view = freshLocks();
    view.error = error;
    assert.equal(legacyBuild(items, view), null, String(error));
    assert.equal(rescue.locksViewConflicts(view, [CASES[0].domain]), true);
  }
  // Malformed or missing attempt ids anywhere fail the whole view,
  // even on an unrelated history row (no partial matching).
  for (const mutate of [
    view => { view.history.push({ attempt_id: '', profile: 'builder-1' }); },
    view => { view.history.push({ profile: 'builder-1' }); },
    view => { view.history.push({ attempt_id: 42 }); },
    view => { view.history.push({ attempt_id: 'not-a-domain' }); },
    view => { view.active.push({ profile: 'builder-1' }); },
    view => { view.queued.push({ attempt_id: null }); },
  ]) {
    const view = freshLocks();
    mutate(view);
    assert.equal(legacyBuild(items, view), null);
  }
  // Inconsistent casing is rejected, never silently folded: an
  // uppercase 409 domain does not match a lowercase history attempt,
  // and a case-variant duplicate makes an exact match ambiguous.
  // (CASES domains are digit-only, so use a lettered domain here.)
  const lettered = 'abcdefab-cdef-4abc-8def-abcdefabcdef';
  const lowerItems = legacyItems([{ ...CASES[0], domain: lettered }]);
  const upperItems = legacyItems([{ ...CASES[0], domain: lettered.toUpperCase() }]);
  const letteredView = attempt => {
    const view = freshLocks();
    view.history[0].attempt_id = attempt;
    return view;
  };
  assert.equal(legacyBuild(upperItems, letteredView(lettered)), null, 'upper 409 vs lower history');
  const variantDup = letteredView(lettered);
  variantDup.history.push({ ...variantDup.history[0], attempt_id: lettered.toUpperCase() });
  assert.equal(legacyBuild(lowerItems, variantDup), null, 'case-variant duplicate');
  const variantActive = letteredView(lettered);
  variantActive.active.push({ attempt_id: lettered.toUpperCase() });
  assert.equal(legacyBuild(lowerItems, variantActive), null, 'case-variant active');
  assert.equal(rescue.locksViewConflicts(variantActive, [lettered]), true);
  // Exact casing on both sides is preserved and still correlates.
  const upperEvidence = legacyBuild(upperItems, letteredView(lettered.toUpperCase()));
  assert.equal(upperEvidence.count, 1);
  assert.equal(upperEvidence.domains[0], lettered.toUpperCase());
  // host_id, when present on the matching row, must equal the profile
  // exactly; absent host_id (older projections) is tolerated.
  const badHost = freshLocks();
  badHost.history[0].host_id = 'other-host';
  assert.equal(legacyBuild(items, badHost), null, 'host_id mismatch');
  const emptyHost = freshLocks();
  emptyHost.history[0].host_id = '';
  assert.equal(legacyBuild(items, emptyHost), null, 'empty host_id');
  const noHost = freshLocks();
  delete noHost.history[0].host_id;
  assert.ok(legacyBuild(items, noHost), 'absent host_id tolerated');
});

test('extraction: only allowlisted normalized scalars, never the raw error tail or nested values', () => {
  const item = legacyItem(CASES[0]);
  item.error = `${suffix('builder-1', REASON_NOT_RECORDED)}: SECRET_TAIL`;
  item.id = { secret: 'SECRET_ID' };
  item.cause = ['SECRET_CAUSE'];
  item.lock_profile = { secret: 'SECRET_PROFILE' };
  const source = sourceOf([item]);
  assert.equal(JSON.stringify(source).includes('SECRET'), false, 'no nested or tail secrecy carried');
  assert.equal(typeof source[0].error, 'object', 'unparseable error is a present invalid placeholder');
  assert.equal(legacyBuild([item]), null);
  // A valid exact sentence is carried only as that exact sentence.
  const good = sourceOf([legacyItem(CASES[0])]);
  assert.equal(good[0].error, suffix('builder-1', REASON_NOT_RECORDED));
  // Non-string scalars of the wrong type are present-invalid, not absent.
  const wrongTypes = legacyItem(CASES[0]);
  wrongTypes.pid = 'SECRET_PID';
  wrongTypes.attached = 'false';
  const wrongSource = sourceOf([wrongTypes]);
  assert.equal(JSON.stringify(wrongSource).includes('SECRET'), false);
  assert.equal(rescue.buildEvidence(wrongSource, {
    version: '0.55.12', legacyCutover: true, locksView: freshLocks(),
  }), null);
});

test('validatePlan: modern plans carry no residuals; legacy residuals are RUNNING PTY only', () => {
  const domain = CASES[0].domain;
  const ptyResidual = { id: 'term1', pid: 4300, protocol: 1, startedAt: 3000, restartSafe: true, attached: true, childMode: 'pty', childState: 'running' };
  const modernPlan = residuals => ({
    version: '0.56.0', legacy: false, count: 1, profiles: ['builder-1'], domains: [domain], holderIds: ['gc-pass1'],
    entries: [{ domain, profile: 'builder-1', reason: 'not_durably_recorded', holderId: 'gc-pass1', execId: null, outcome: null, finishedAt: null }],
    residuals, ownerProof: null,
  });
  assert.ok(rescue.validatePlan(modernPlan([])));
  assert.equal(rescue.validatePlan(modernPlan([ptyResidual])), null, 'modern residual refuses');
  const hash = 'a'.repeat(64);
  const legacyPlan = residuals => ({
    version: '0.55.12', legacy: true, count: 1, profiles: ['builder-1'], domains: [domain], holderIds: ['gc-pass1'],
    entries: [{ domain, profile: 'builder-1', reason: 'not_durably_recorded', holderId: 'gc-pass1', execId: 'exec_alpha-beta-gamma', outcome: 'pass', finishedAt: 1760000060000 }],
    residuals, ownerProof: { pid: 4242, version: '0.55.12', content_hash: hash },
  });
  assert.ok(rescue.validatePlan(legacyPlan([ptyResidual])));
  assert.equal(rescue.validatePlan(legacyPlan([{ ...ptyResidual, childMode: 'pipe' }])), null);
  assert.equal(rescue.validatePlan(legacyPlan([{ ...ptyResidual, childState: 'exited' }])), null);
  assert.equal(rescue.validatePlan(legacyPlan([{ ...ptyResidual, childMode: null, childState: null }])), null);
  assert.equal(rescue.validatePlan(legacyPlan([{ ...ptyResidual, id: 'bin' }])), null);
  const letteredUpper = 'ABCDEFAB-CDEF-4ABC-8DEF-ABCDEFABCDEF';
  assert.ok(rescue.validatePlan({ ...legacyPlan([]), domains: [letteredUpper], entries: [{ ...legacyPlan([]).entries[0], domain: letteredUpper }] }),
    'exact-cased plan domains validate');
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
