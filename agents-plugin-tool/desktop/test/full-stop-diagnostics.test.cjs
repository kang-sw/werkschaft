'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const {
  FAILURE_CATEGORIES, isFailureCategory,
  projectRemainingItems, remainingDetails, logFullStopOutcome,
} = require('../electron/full-stop-diagnostics.cjs');
const { classifyFullStop } = require('../electron/daemon-endpoint.cjs');
const { fullStopMessage } = require('../electron/runtime-manager.cjs');
const { fullStopReport } = require('../electron/close.cjs');

const UUID = '3f8a1c2e-1234-4a5b-8c9d-0123456789ab';
const UUID_UPPER = '3F8A1C2E-1234-4A5B-8C9D-0123456789AB';

// ---- projectRemainingItems: safe values survive ------------------------------

test('projection keeps a fully safe wire record and normalizes lock_domain', () => {
  const projected = projectRemainingItems([{
    id: 'hjob', pid: 4200, attached: true, cause: 'token', lock_domain: UUID,
    error: 'the holder still runs after the stop',
  }]);
  assert.deepEqual(projected, [{
    id: 'hjob', pid: 4200, attached: true, cause: 'token', lockDomain: UUID,
    error: 'the holder still runs after the stop',
  }]);
});

test('projection is idempotent for already-projected lockDomain records', () => {
  const wire = [{ id: 'hjob', pid: 7, lock_domain: UUID, error: 'unknown holder' }];
  const once = projectRemainingItems(wire);
  assert.deepEqual(projectRemainingItems(once), once);
  // When both spellings are present the wire name wins.
  assert.deepEqual(
    projectRemainingItems([{ lock_domain: UUID, lockDomain: UUID_UPPER }]),
    [{ lockDomain: UUID }]);
});

test('projection accepts the safe id families and rejects lookalikes', () => {
  const kept = ['hjob', 'gc-' + 'a'.repeat(65), 'gp-abc_123-xyz', 'gs-A1',
    'exec_alpha-beta-gamma', 'exec-1760000000000-0123456789abcdef', 'durable.idle9'];
  for (const id of kept) {
    assert.deepEqual(projectRemainingItems([{ id }]), [{ id }], id);
  }
  const dropped = ['bin', 'gc-has.dot', 'durable.Idle_9', 'a'.repeat(65),
    'https://u:SECRET_PW@h.internal/x', 'Bearer SECRET_ID', 'has space', 'hjob\nSECRET_LINE'];
  for (const id of dropped) {
    assert.deepEqual(projectRemainingItems([{ id }]), [], id);
  }
});

test('projection keeps only the closed cause enum and UUID lock domains', () => {
  for (const cause of ['no_answer', 'protocol', 'token']) {
    assert.deepEqual(projectRemainingItems([{ cause }]), [{ cause }]);
  }
  assert.deepEqual(projectRemainingItems([{ cause: 'closed' }]), []);
  assert.deepEqual(projectRemainingItems([{ cause: 'Bearer SECRET_CAUSE' }]), []);
  assert.deepEqual(projectRemainingItems([{ lockDomain: UUID_UPPER }]), [{ lockDomain: UUID_UPPER }]);
  assert.deepEqual(projectRemainingItems([{ lock_domain: 'Bearer SECRET_DOMAIN' }]), []);
  assert.deepEqual(projectRemainingItems([{ lock_domain: 'https://SECRET_DOMAIN/x' }]), []);
  assert.deepEqual(projectRemainingItems([{ lock_domain: UUID.replace('8', 'g') }]), []);
});

// ---- projectRemainingItems: types, own fields, malformed input ---------------

test('projection drops malformed records and mistyped fields without coercion', () => {
  const projected = projectRemainingItems([
    null, undefined, 'hjob', 42, [], {}, true,
    { pid: '4200' }, { pid: 0 }, { pid: -3 }, { pid: 1.5 }, { pid: 9007199254740992 },
    { attached: 'yes' }, { attached: 1 }, { id: 123 }, { cause: ['token'] },
    { error: { message: 'SECRET' } }, { error: '' }, { session: { cancel_token: 'SECRET' } },
    { pid: 9007199254740991 },
    { attached: false },
  ]);
  assert.deepEqual(projected, [{ pid: 9007199254740991 }, { attached: false }]);
  assert.deepEqual(projectRemainingItems('not-an-array'), []);
  assert.deepEqual(projectRemainingItems(null), []);
  assert.deepEqual(projectRemainingItems(undefined), []);
});

test('projection reads own fields only and survives hostile getters', () => {
  const inherited = Object.create({ id: 'hjob', pid: 7, error: 'unknown holder' });
  inherited.cause = 'token';
  assert.deepEqual(projectRemainingItems([inherited]), [{ cause: 'token' }]);

  const hostile = { pid: 7 };
  Object.defineProperty(hostile, 'id', {
    enumerable: true,
    get() { throw new Error('SECRET_GETTER'); },
  });
  let projected;
  assert.doesNotThrow(() => { projected = projectRemainingItems([hostile]); });
  assert.deepEqual(projected, [{ pid: 7 }]);
  assert.equal(JSON.stringify(projected).includes('SECRET'), false);
});

test('projection never reads session or cancel fields', () => {
  const projected = projectRemainingItems([{
    id: 'exec_alpha-beta-gamma', pid: 9,
    session: { cancel_token: 'SECRET_TOKEN', cancel_address: 'https://SECRET_ADDR/inject' },
    cancel_token: 'SECRET_TOKEN2', cancel_address: 'SECRET_ADDR2',
  }]);
  assert.deepEqual(projected, [{ id: 'exec_alpha-beta-gamma', pid: 9 }]);
  const text = JSON.stringify(projected);
  assert.equal(text.includes('SECRET'), false);
  assert.equal('session' in projected[0], false);
});

test('projection caps usable records at 1000', () => {
  const items = Array.from({ length: 1001 }, (_, i) => ({ id: `h${i}` }));
  const projected = projectRemainingItems(items);
  assert.equal(projected.length, 1000);
  assert.equal(projected[0].id, 'h0');
  assert.equal(projected[999].id, 'h999');
});

// ---- projectRemainingItems: error classification -------------------------------

test('projection preserves known safe errors and redacts everything else', () => {
  const cases = [
    ['the process under the holder\'s PID does not match its recorded start time; not killed',
      'the process under the holder\'s PID does not match its recorded start time; not killed'],
    ['unknown holder, and the holder census is incomplete: it may still run',
      'unknown holder, and the holder census is incomplete: it may still run'],
    ['every session holder is being stopped; no new one starts',
      'every session holder is being stopped; no new one starts'],
    ['the child exited and its exit acknowledgement is pending; wait for the automatic retry',
      'the child exited and its exit acknowledgement is pending; wait for the automatic retry'],
    ['the child exited and its exit acknowledgement is pending; wait for the automatic retry SECRET_TAIL', 'error_redacted'],
    ['context deadline exceeded', 'context deadline exceeded'],
    ['the start time of process 4200 could not be read, so it was not killed: open /SECRET_PATH/exit.json: permission denied',
      'the start time of process 4200 could not be read, so it was not killed'],
    ['holder process 4200 did not end', 'holder process 4200 did not end'],
    ['invalid holder pid -3; not killed', 'invalid holder pid -3; not killed'],
    ['the locked job\'s containment domain is not proven empty: dial https://user:SECRET_PW@remote.internal',
      'the locked job\'s containment domain is not proven empty'],
    ['holder: not attached\nSECRET_JOINED_TAIL', 'holder: not attached'],
    ['Go child remains live: gc-abc SECRET_TAIL', 'Go child remains live'],
    ['the durable session could not be marked closed: acknowledge input: SECRET_TAIL',
      'the durable session could not be marked closed'],
    ['holder: bad_request: spawn cwd SECRET_PATH', 'holder: bad_request'],
    ['detached: SECRET_TAIL', 'detached'],
    ['not_found: SECRET_TAIL', 'not_found'],
    ['holder: made_up_code: SECRET_TAIL', 'error_redacted'],
    ['dial tcp https://user:SECRET_PW@holder.internal:9999', 'error_redacted'],
    ['holder process SECRET_PID did not end', 'error_redacted'],
    ['ok so far\nSECRET_LINE_INJECTION', 'error_redacted'],
    ['Bearer SECRET_TOKEN', 'error_redacted'],
  ];
  for (const [input, want] of cases) {
    assert.deepEqual(projectRemainingItems([{ error: input }]), [{ error: want }], input);
  }
});

test('projection is a fixed point for bare Core and legacy code classifications', () => {
  const coreCodes = [
    'adapter', 'authentication', 'capacity', 'cleanup_failed', 'cleanup_pending',
    'closed', 'detached', 'disconnected', 'drain_only', 'draining', 'executable',
    'frame_too_large', 'id_conflict', 'identity', 'identity_uncertain',
    'incarnation_changed', 'input_closed', 'internal', 'invalid_limits',
    'invalid_record', 'inventory_incomplete', 'malformed', 'not_exited',
    'not_found', 'not_running', 'not_started', 'outcome_unknown', 'pending',
    'process', 'quarantined', 'request_id', 'result_expired',
    'shard_close_expired', 'shard_exited', 'slow_consumer', 'startup_ownership',
    'tenant_quarantined', 'unsupported_feature', 'unsupported_operation',
    'unsupported_record', 'unsupported_signal', 'validation',
  ];
  const legacyCodes = [
    'already_spawned', 'bad_request', 'input_closed', 'input_overflow',
    'no_child', 'not_pty', 'protocol', 'resize_failed', 'signal_failed',
    'spawn_failed', 'stopping', 'token', 'unknown_op',
  ];
  for (const code of coreCodes) {
    const bare = [{ error: code }];
    assert.deepEqual(projectRemainingItems(bare), bare, code);
    const projected = projectRemainingItems([{ error: `${code}: SECRET_TAIL` }]);
    assert.deepEqual(projected, bare, code);
    assert.deepEqual(projectRemainingItems(projected), projected, code);
  }
  for (const code of legacyCodes) {
    const bare = [{ error: `holder: ${code}` }];
    assert.deepEqual(projectRemainingItems(bare), bare, code);
    const projected = projectRemainingItems([{ error: `holder: ${code}: SECRET_TAIL` }]);
    assert.deepEqual(projected, bare, code);
    assert.deepEqual(projectRemainingItems(projected), projected, code);
  }
  // Exactness: suffixed or unprefixed lookalikes are not fixed points.
  const rejected = [
    'cleanup_failed SECRET_TAIL', 'cleanup_failed\nSECRET_TAIL', 'cleanup_failed ',
    'cleanup_failed:', 'made_up_code', 'token', 'protocol',
    'holder: bad_request SECRET_TAIL', 'holder: bad_request\nSECRET_TAIL',
    'holder: bad_request ', 'holder: made_up_code',
  ];
  for (const error of rejected) {
    assert.deepEqual(projectRemainingItems([{ error }]), [{ error: 'error_redacted' }], error);
  }
});

test('projection bounds a long safe-template error to 512 characters after matching', () => {
  const long = 'holder process ' + '9'.repeat(600) + ' did not end';
  const projected = projectRemainingItems([{ error: long }]);
  assert.deepEqual(projected, [{ error: 'holder process ' + '9'.repeat(497) }]);
  assert.equal(projected[0].error.length, 512);
});

test('projection redacts secret-bearing values in every allowed string field', () => {
  const projected = projectRemainingItems([{
    id: 'https://user:SECRET_PW@holder.internal:9999/x',
    cause: 'Bearer SECRET_CAUSE',
    lock_domain: 'Bearer SECRET_DOMAIN',
    error: 'dial https://user:SECRET_PW@holder.internal',
    pid: 9,
  }]);
  assert.deepEqual(projected, [{ pid: 9, error: 'error_redacted' }]);
});

// ---- remainingDetails -----------------------------------------------------------

test('remainingDetails formats id, pid, cause and error lines', () => {
  const details = remainingDetails({
    kind: 'incomplete', remaining: 2,
    remainingItems: [
      { id: 'hjob', pid: 4200, attached: true, cause: 'token', lock_domain: UUID, error: 'the holder still runs after the stop' },
      { id: 'gc-abc', error: 'detached: SECRET_TAIL' },
    ],
  });
  assert.equal(details,
    'id=hjob pid=4200 cause=token error=the holder still runs after the stop\nid=gc-abc error=detached');
});

test('remainingDetails shows at most five lines plus the more marker from the original count', () => {
  const items = Array.from({ length: 7 }, (_, i) => ({ id: `h${i}`, pid: 100 + i }));
  const details = remainingDetails({ kind: 'incomplete', remaining: 11, remainingItems: items });
  const lines = details.split('\n');
  assert.equal(lines.length, 6);
  assert.equal(lines[5], '+6 more — see shell.log');
  // Without an explicit remaining, the raw item count is the total.
  const fromItems = remainingDetails({ remainingItems: items });
  assert.equal(fromItems.split('\n').at(-1), '+2 more — see shell.log');
});

test('remainingDetails truncates long lines to 160 characters with a marker', () => {
  const details = remainingDetails({
    remaining: 1,
    remainingItems: [{ error: 'holder process ' + '9'.repeat(600) + ' did not end' }],
  });
  const lines = details.split('\n');
  assert.equal(lines.length, 1);
  assert.equal(Array.from(lines[0]).length, 160);
  assert.ok(lines[0].endsWith('…'));
});

test('remainingDetails reprojects raw items so secrets never reach the dialog', () => {
  const details = remainingDetails({
    remaining: 1,
    remainingItems: [{
      id: 'https://SECRET_ID/x', pid: 9, cause: 'Bearer SECRET_CAUSE',
      session: { cancel_token: 'SECRET_TOKEN' }, error: 'Bearer SECRET_TOKEN',
    }],
  });
  assert.equal(details.includes('SECRET'), false);
  assert.equal(details, 'pid=9 error=error_redacted');
});

test('remainingDetails is empty for count-only or absent details', () => {
  assert.equal(remainingDetails(null), '');
  assert.equal(remainingDetails(undefined), '');
  assert.equal(remainingDetails({}), '');
  assert.equal(remainingDetails({ kind: 'unknown', failureCategory: 'request-failed' }), '');
  assert.equal(remainingDetails({ kind: 'incomplete', remaining: 3, remainingItems: [] }), '');
  assert.equal(remainingDetails({ kind: 'incomplete', remaining: 3, remainingItems: ['x', null, {}] }), '');
  // A record with only lockDomain/attached carries no dialog line.
  assert.equal(remainingDetails({ remaining: 1, remainingItems: [{ lockDomain: UUID, attached: true }] }), '');
});

// ---- logFullStopOutcome -----------------------------------------------------------

test('logFullStopOutcome emits projected records then the summary last', () => {
  const lines = [];
  logFullStopOutcome(line => lines.push(line), {
    kind: 'incomplete', remaining: 2,
    remainingItems: [
      { id: 'hjob', pid: 4200, cause: 'token', lock_domain: UUID, error: 'unknown holder', session: { cancel_token: 'SECRET' } },
      { error: 'Bearer SECRET_TOKEN' },
    ],
  });
  assert.equal(lines.length, 3);
  assert.deepEqual(JSON.parse(lines[0].slice('full-stop remaining '.length)),
    { id: 'hjob', pid: 4200, cause: 'token', lockDomain: UUID, error: 'unknown holder' });
  assert.deepEqual(JSON.parse(lines[1].slice('full-stop remaining '.length)), { error: 'error_redacted' });
  assert.equal(lines[2], 'full-stop incomplete: 2 remain (total=2 logged=2 omitted=0)');
  assert.equal(lines.join('\n').includes('SECRET'), false);
});

test('logFullStopOutcome caps item records at 1000 and reports omitted in the summary', () => {
  const lines = [];
  const items = Array.from({ length: 1001 }, (_, i) => ({ id: `h${i}` }));
  logFullStopOutcome(line => lines.push(line), { kind: 'incomplete', remaining: 1001, remainingItems: items });
  assert.equal(lines.length, 1001);
  assert.equal(lines[1000], 'full-stop incomplete: 1001 remain (total=1001 logged=1000 omitted=1)');
  assert.equal(lines.join('\n').includes('"h1000"'), false);
});

test('logFullStopOutcome falls back to a count-only summary without usable items', () => {
  const lines = [];
  logFullStopOutcome(line => lines.push(line), { kind: 'incomplete', remaining: 3, remainingItems: ['x', null] });
  assert.deepEqual(lines, ['full-stop incomplete: 3 remain (total=3 logged=0 omitted=3)']);
});

test('logFullStopOutcome logs only the safe category for unknown outcomes', () => {
  const lines = [];
  logFullStopOutcome(line => lines.push(line), { kind: 'unknown', failureCategory: 'response-too-large' });
  assert.deepEqual(lines, ['full-stop unknown (failureCategory=response-too-large)']);
  const none = [];
  logFullStopOutcome(line => none.push(line), { kind: 'unknown', failureCategory: 'https://SECRET/x' });
  logFullStopOutcome(line => none.push(line), { kind: 'stopped' });
  logFullStopOutcome(line => none.push(line), null);
  assert.deepEqual(none, []);
});

test('logFullStopOutcome never throws through a broken sink and still attempts the summary', () => {
  let calls = 0;
  const broken = () => { calls++; throw new Error('sink SECRET broken'); };
  assert.doesNotThrow(() => logFullStopOutcome(broken, {
    kind: 'incomplete', remaining: 1, remainingItems: [{ id: 'hjob' }],
  }));
  assert.equal(calls, 2, 'one item attempt plus the summary attempt');
  assert.doesNotThrow(() => logFullStopOutcome(null, { kind: 'incomplete', remaining: 1 }));
});

// ---- failure categories -------------------------------------------------------------

test('failure category vocabulary is the closed safe set', () => {
  assert.deepEqual(Object.values(FAILURE_CATEGORIES).sort(),
    ['request-failed', 'request-not-sent', 'response-read-failed', 'response-too-large']);
  for (const value of Object.values(FAILURE_CATEGORIES)) assert.equal(isFailureCategory(value), true);
  assert.equal(isFailureCategory('request-not-sent '), false);
  assert.equal(isFailureCategory('SECRET'), false);
  assert.equal(isFailureCategory(undefined), false);
  assert.equal(isFailureCategory(null), false);
});

// ---- chained 409 classification to both dialogs and the log -------------------

test('409 wire codes survive classifyFullStop into both dialogs and the log', () => {
  const wire = Buffer.from(JSON.stringify({
    remaining: [
      { id: 'hjob', pid: 4200, error: 'cleanup_failed: holder retirement failed SECRET_CORE_TAIL' },
      { id: 'gc-abc', error: 'holder: bad_request: SECRET_LEGACY_TAIL' },
      { id: 'gs-def', error: 'detached: SECRET_PEER_TAIL' },
    ],
  }));
  const outcome = classifyFullStop(409, wire);
  assert.equal(outcome.kind, 'incomplete');
  assert.equal(outcome.remaining, 3);
  assert.deepEqual(outcome.remainingItems.map(item => item.error),
    ['cleanup_failed', 'holder: bad_request', 'detached']);

  const dialog = fullStopMessage(outcome);
  assert.ok(dialog.includes('error=cleanup_failed'));
  assert.ok(dialog.includes('error=holder: bad_request'));
  assert.ok(dialog.includes('error=detached'));

  const report = fullStopReport(outcome);
  assert.equal(report.type, 'warning');
  assert.equal(report.exits, false);
  assert.ok(report.message.includes('error=cleanup_failed'));
  assert.ok(report.message.includes('error=holder: bad_request'));
  assert.ok(report.message.includes('error=detached'));

  const lines = [];
  logFullStopOutcome(line => lines.push(line), outcome);
  assert.equal(lines.length, 4);
  assert.ok(lines[0].includes('"error":"cleanup_failed"'));
  assert.ok(lines[1].includes('"error":"holder: bad_request"'));
  assert.ok(lines[2].includes('"error":"detached"'));
  assert.equal(lines[3], 'full-stop incomplete: 3 remain (total=3 logged=3 omitted=0)');

  for (const text of [dialog, report.message, lines.join('\n')]) {
    assert.equal(text.includes('SECRET'), false);
    assert.equal(text.includes('holder retirement failed'), false);
    assert.equal(text.includes('error_redacted'), false);
  }
});

// ---- remote profile/reason preservation ----------------------------------------

const CONTAINMENT = "the locked job's containment domain is not proven empty";
const remoteError = (profile, reason) => `${CONTAINMENT}: remote profile "${profile}" ${reason}`;

test('projection preserves the exact remote containment sentence and reprojects as a fixed point', () => {
  for (const reason of ['cleanup is not durably recorded', 'cleanup has not been acknowledged']) {
    const error = remoteError('builder-1', reason);
    const projected = projectRemainingItems([{ id: 'gc-abc', lock_domain: UUID, error }]);
    assert.deepEqual(projected, [{ id: 'gc-abc', lockDomain: UUID, error }]);
    assert.deepEqual(projectRemainingItems(projected), projected);
  }
});

test('projection drops any tail past the remote sentence and invalid quoted profiles', () => {
  const dropped = [
    remoteError('builder-1', 'cleanup is not durably recorded') + ': SECRET_TAIL',
    remoteError('builder-1', 'cleanup is not durably recorded') + '\nSECRET_LINE',
    remoteError('local', 'cleanup is not durably recorded'),
    remoteError('LOCAL', 'cleanup has not been acknowledged'),
    remoteError('has space', 'cleanup is not durably recorded'),
    remoteError('-leading', 'cleanup is not durably recorded'),
    remoteError('a'.repeat(65), 'cleanup is not durably recorded'),
    `${CONTAINMENT}: remote profile builder-1 cleanup is not durably recorded`,
    `${CONTAINMENT}: remote profile "builder-1" cleanup is not durably recorded `,
  ];
  for (const error of dropped) {
    assert.deepEqual(projectRemainingItems([{ error }]), [{ error: CONTAINMENT }], error);
  }
});

test('projection keeps validated lockProfile and cleanup state with the daemon rules', () => {
  const base = { id: 'gc-abc', lock_domain: UUID };
  // Modern spine fields survive, in wire and projected spellings.
  const wire = { ...base, lock_profile: 'builder-1', remote_unverified_terminal: true, error: 'unknown holder' };
  const projected = projectRemainingItems([wire]);
  assert.deepEqual(projected, [{
    id: 'gc-abc', lockDomain: UUID, lockProfile: 'builder-1',
    remoteCleanupState: 'unrecorded', remoteUnverifiedTerminal: true, error: 'unknown holder',
  }]);
  assert.deepEqual(projectRemainingItems(projected), projected, 'reprojection fixed point');
  assert.deepEqual(projectRemainingItems([{
    ...base, lockProfile: 'offload2', remoteCleanupState: 'acked', remoteUnverifiedTerminal: true,
  }]), [{ id: 'gc-abc', lockDomain: UUID, lockProfile: 'offload2', remoteCleanupState: 'acked' }]);
  assert.deepEqual(projectRemainingItems([{
    ...base, lock_profile: 'offload2', remote_cleanup_state: 'never_started',
  }]), [{ id: 'gc-abc', lockDomain: UUID, lockProfile: 'offload2', remoteCleanupState: 'never_started' }]);
  // An invalid profile is omitted; a raw remote-shaped entry still reads unrecorded.
  assert.deepEqual(projectRemainingItems([{
    ...base, lock_profile: 'bad SECRET_PROFILE', remote_unverified_terminal: true,
  }]), [{ id: 'gc-abc', lockDomain: UUID, remoteCleanupState: 'unrecorded' }]);
  // The reserved local name never survives as a profile.
  assert.deepEqual(projectRemainingItems([{ ...base, lock_profile: 'Local' }]),
    [{ id: 'gc-abc', lockDomain: UUID, remoteCleanupState: 'unrecorded' }]);
  // Non-remote failures omit both new fields, and an unknown state alone stays omitted.
  assert.deepEqual(projectRemainingItems([{ id: 'hjob', remote_cleanup_state: 'SECRET_STATE' }]), [{ id: 'hjob' }]);
  // The unverified flag needs profile, domain, and the unrecorded state.
  assert.deepEqual(projectRemainingItems([{ lock_profile: 'builder-1', remote_unverified_terminal: true }]),
    [{ lockProfile: 'builder-1', remoteCleanupState: 'unrecorded' }]);
});

test('remote profile and reason survive into both the dialog and the log, bounded', () => {
  const error = remoteError('builder-1', 'cleanup has not been acknowledged');
  const outcome = {
    kind: 'incomplete', remaining: 1,
    remainingItems: [{
      id: 'gc-abc', lock_domain: UUID, lock_profile: 'builder-1',
      remote_unverified_terminal: true, error: `${error}: SECRET_TAIL`,
    }],
  };
  // The tailed wire error projects to the prefix in the raw record...
  const projected = projectRemainingItems(outcome.remainingItems);
  assert.equal(projected[0].error, CONTAINMENT);
  // ...while the exact sentence is preserved through both sinks.
  const exact = {
    kind: 'incomplete', remaining: 1,
    remainingItems: [{
      id: 'gc-abc', lock_domain: UUID, lock_profile: 'builder-1',
      remote_unverified_terminal: true, error,
    }],
  };
  const dialog = remainingDetails(exact);
  assert.ok(dialog.includes('builder-1'));
  assert.ok(dialog.includes('cleanup has not been acknowledged'));
  assert.ok(dialog.includes('error=' + error));
  const lines = [];
  logFullStopOutcome(line => lines.push(line), exact);
  const record = JSON.parse(lines[0].slice('full-stop remaining '.length));
  assert.deepEqual(record, {
    id: 'gc-abc', lockDomain: UUID, lockProfile: 'builder-1',
    remoteCleanupState: 'unrecorded', remoteUnverifiedTerminal: true, error,
  });
  assert.equal(lines.join('\n').includes('SECRET'), false);
  assert.equal(dialog.includes('SECRET'), false);
});

test('projection never reads a session getter on remote-shaped items', () => {
  let reads = 0;
  const item = {
    id: 'gc-abc', lock_domain: UUID, lock_profile: 'builder-1',
    error: remoteError('builder-1', 'cleanup is not durably recorded'),
  };
  Object.defineProperty(item, 'session', {
    enumerable: true,
    get() { reads++; throw new Error('SECRET_GETTER'); },
  });
  const projected = projectRemainingItems([item]);
  assert.equal(reads, 0);
  assert.equal(projected[0].lockProfile, 'builder-1');
  assert.equal(JSON.stringify(projected).includes('SECRET'), false);
});
