import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, readdirSync } from 'node:fs';
import { groupLockView, poolMetric } from './lock-pool.ts';
import type { LockHost, LockItem, LockView } from './lock-pool.ts';
const slots = (n: number, known = true) => Array.from({ length: n }, (_, i) => ({ key: `default#${i}`, lane: 'default', slot_index: i, capacity: n, capacity_known: known }));
const host = (id: string, queue_id?: string, n = 3): LockHost => ({ id, name: id, domain: 'remote', queue_id, capacity_known: true, slots: slots(n) });
const item = (host_id: string, attempt_id: string, extra = {}): LockItem => ({ host_id, attempt_id, slot: 'default#0', ...extra });
const view = (hosts: LockHost[], active: LockItem[] = [], queued: LockItem[] = [], history: LockItem[] = []): LockView => ({ hosts, active, queued, history, summary: { active: active.length, queued: queued.length, remote_active: active.length } });
test('only matching nonempty opaque queue IDs merge; endpoint and name never prove identity', () => {
  for (const ids of [[undefined, undefined], ['', ''], [' ', ' '], ['one', 'two'], ['one', ' one']]) {
    assert.equal(groupLockView(view([host('a', ids[0]), host('b', ids[1])])).hosts.length, 2);
  }
  const grouped = groupLockView(view([host('a', 'q'), host('b', 'q'), host('c', 'q')]));
  assert.equal(grouped.hosts.length, 1);
  assert.deepEqual(grouped.hosts[0]!.profile_names, ['a', 'b', 'c']);
  assert.deepEqual(grouped.hosts[0]!.aliases, ['a', 'b', 'c']);
  assert.equal(grouped.hosts[0]!.shared, true);
  assert.equal(grouped.hosts[0]!.slots!.length, 3);
});
test('pool verification requires every alias in either order, independent of connection and metrics', () => {
  const legacy = host('a', 'q');
  const live = { ...host('b', 'q'), queue_verified_live: true, status: 'disconnected' };
  const local = { ...host('local', 'q'), domain: 'local' };
  const sample = { status: 'ok', cpu_pct: 43 };
  for (const peer of [live, local]) {
    for (const alias of [legacy, { ...legacy, queue_verified_live: false }, { ...legacy, queue_verified_live: true }]) {
      for (const hosts of [[alias, peer], [peer, alias]]) {
        const grouped = groupLockView(view(hosts));
        assert.equal(grouped.hosts.length, 1);
        const pool = grouped.hosts[0]!;
        assert.equal(pool.queue_verified_live, alias.queue_verified_live === true);
        assert.equal(poolMetric(pool, { a: sample, [peer.id]: { status: 'connecting', cpu_pct: 43 } }), sample);
      }
    }
  }
  assert.equal(groupLockView(view([legacy])).hosts[0]!.queue_verified_live, false);
  assert.equal(groupLockView(view([local])).hosts[0]!.queue_verified_live, true);
  const firstBoot = groupLockView(view([host('a'), host('b')]));
  assert.equal(firstBoot.hosts.length, 2);
  assert.ok(firstBoot.hosts.every(h => !h.queue_verified_live));
});
test('dedup chooses original attributed item without mutating routing or source', () => {
  const original = item('b', 'run', { profile: 'b', owner: 'owner', call_reason: 'test', lane: 'parallel', domain: 'domain', external: false });
  const source = view([host('a', 'q'), host('b', 'q')], [item('a', 'run', { external: true }), original], [item('a', 'wait'), item('b', 'wait'), item('a', 'run')], [item('a', 'old'), item('b', 'old'), item('a', 'run')]);
  const before = JSON.stringify(source);
  const out = groupLockView(source);
  assert.equal(out.active[0], original);
  assert.deepEqual(out.queued.map(it => it.attempt_id), ['wait']);
  assert.deepEqual(out.history.map(it => it.attempt_id), ['old']);
  assert.equal(out.summary!.active, 1); assert.equal(out.summary!.queued, 1); assert.equal(out.summary!.remote_active, 1);
  assert.equal(JSON.stringify(source), before);
});
test('distinct or missing queue IDs retain independent attempts, even when IDs repeat', () => {
  for (const ids of [['q', 'r'], [undefined, undefined]]) {
    const out = groupLockView(view([host('a', ids[0]), host('b', ids[1])], [item('a', 'run'), item('b', 'run')]));
    assert.equal(out.active.length, 2); assert.equal(out.summary!.active, 2);
  }
});
test('fallback exec identity dedups aliases but unidentified records stay independent', () => {
  const out = groupLockView(view([host('a', 'q'), host('b', 'q')], [{ host_id: 'a', exec_id: 'e' }, { host_id: 'b', exec_id: 'e' }, { host_id: 'a' }, { host_id: 'b' }]));
  assert.equal(out.active.length, 3);
});
test('contradicting alias layouts choose a complete conservative verified declaration', () => {
  for (const hosts of [[host('a', 'q', 6), host('b', 'q', 3)], [host('a', 'q', 3), host('b', 'q', 6)]]) {
    const out = groupLockView(view(hosts));
    assert.equal(out.hosts[0]!.slots!.length, 3);
    assert.ok(out.hosts[0]!.slots!.every(s => s.capacity === 3));
  }
});
test('duplicate current rows count once before comparing alias capacities in either encounter order', () => {
  const two = host('a', 'q', 2), three = host('b', 'q', 3);
  two.slots = two.slots!.flatMap(s => [s, { ...s }]);
  for (const hosts of [[two, three], [three, two]]) {
    const input = view(hosts), before = JSON.stringify(input);
    const rows = groupLockView(input).hosts[0]!.slots!;
    assert.deepEqual(rows.map(s => s.key), ['default#0', 'default#1']);
    assert.ok(rows.every(s => s.capacity === 2 && s.capacity_known === true));
    assert.equal(JSON.stringify(input), before);
  }
});
test('retired history never masks a smaller current alias declaration in either encounter order', () => {
  const stale = host('a', 'q', 6);
  const resized = host('b', 'q', 3);
  resized.slots!.push(...slots(6).slice(3).map(s => ({ ...s, retired: true, capacity_known: false })));
  const history = item('b', 'old', { slot: 'default#5' });
  for (const hosts of [[stale, resized], [resized, stale]]) {
    const input = view(hosts, [], [], [history]);
    const before = JSON.stringify(input);
    const grouped = groupLockView(input), rows = grouped.hosts[0]!.slots!;
    const current = rows.filter(s => !s.retired), retired = rows.filter(s => s.retired);
    assert.deepEqual(current.map(s => s.key), ['default#0', 'default#1', 'default#2']);
    assert.ok(current.every(s => s.capacity_known === true && s.capacity === 3));
    assert.deepEqual(retired.map(s => s.key), ['default#3', 'default#4', 'default#5']);
    assert.equal(rows.length, 6);
    assert.equal(grouped.hosts[0]!.capacity_known, true);
    assert.equal(grouped.history[0], history);
    assert.equal(JSON.stringify(input), before);
  }
});
test('retired rows from either alias survive without inflating or replacing current slots', () => {
  const a = host('a', 'q', 2), b = host('b', 'q', 3);
  a.slots!.push({ key: 'old-a#0', retired: true, capacity_known: false });
  b.slots!.push({ key: 'old-b#0', retired: true, capacity_known: false }, { key: 'default#0', retired: true, capacity_known: false });
  for (const hosts of [[a, b], [b, a]]) {
    const rows = groupLockView(view(hosts)).hosts[0]!.slots!;
    assert.deepEqual(rows.filter(s => !s.retired).map(s => s.key), ['default#0', 'default#1']);
    assert.deepEqual(rows.filter(s => s.retired).map(s => s.key).sort(), ['old-a#0', 'old-b#0']);
    assert.equal(rows.filter(s => s.key === 'default#0').length, 1);
  }
});
test('capacity must explicitly be true; guessed alias slots never inflate verified layout', () => {
  const unknown = { ...host('a', 'q', 6), capacity_known: false, slots: slots(6, false) };
  const out = groupLockView(view([unknown, host('b', 'q', 2)]));
  assert.equal(out.hosts[0]!.slots!.length, 2); assert.equal(out.hosts[0]!.capacity_known, true);
  const legacy = host('legacy'); legacy.slots!.forEach(s => delete s.capacity_known);
  assert.equal(groupLockView(view([legacy])).hosts[0]!.capacity_known, false);
});
test('observed work outside resized layout remains visible without fake verified idle capacity', () => {
  const out = groupLockView(view([host('a', 'q', 6), host('b', 'q', 2)], [item('a', 'run', { slot: 'default#5' })]));
  const rows = out.hosts[0]!.slots!;
  assert.equal(rows.length, 3); assert.equal(rows[2]!.key, 'default#5'); assert.equal(rows[2]!.capacity_known, false);
});
test('telemetry chooses one live alias sample and never sums CPU/RAM/IO or capacity', () => {
  const h = groupLockView(view([host('a', 'q'), host('b', 'q')])).hosts[0]!;
  const a = { status: 'connecting', cpu_pct: 42, mem_used_bytes: 10, disk_read_bps: 12 };
  const b = { status: 'ok', cpu_pct: 21, mem_used_bytes: 5, disk_read_bps: 6 };
  assert.equal(poolMetric(h, { a, b }), b); assert.equal(poolMetric(h, { b }), b); assert.equal(poolMetric(h, {}), null);
  const newer = { ...b, sampled_at: '2026-12-12T13:00:01Z' }, older = { ...b, sampled_at: '2026-12-12T13:00:00Z' };
  assert.equal(poolMetric(h, { a: older, b: newer }), newer);
});
test('every locale has translated shared queue, capacity, profile and reason labels', () => {
  const dir = new URL('../../internal/wsi18n/tables/', import.meta.url);
  for (const locale of readdirSync(dir).filter(n => n.endsWith('.json'))) {
    const table = JSON.parse(readFileSync(new URL(locale, dir), 'utf8')) as Record<string, string>;
    for (const key of ['pool.shared', 'pool.verified.shared', 'pool.verified', 'pool.cached', 'pool.unverified', 'slot.unverified', 'slot.state.unverified', 'profile.requested', 'reason.execution', 'reason.context']) assert.ok(table['js.lk.' + key], `${locale}: ${key}`);
  }
});

test('prototype-named aliases select only owned telemetry observations', () => {
  for (const id of ['constructor', '__proto__', 'toString']) {
    const h = groupLockView(view([host(id, 'q')])).hosts[0]!;
    assert.equal(poolMetric(h, {}), null);
    const inherited = Object.create({ [id]: { cpu_pct: 99 } }) as Record<string, { status?: string; cpu_pct: number }>;
    assert.equal(poolMetric(h, inherited), null);
    const owned = { status: 'ok', cpu_pct: 42 };
    assert.equal(poolMetric(h, { [id]: owned }), owned);
  }
});
test('unassigned cancelled history stays in history without synthesizing a bare-lane slot', () => {
  const singleHost: LockHost = {
    id: 'single', name: 'single', domain: 'local', capacity_known: true,
    slots: [{ key: 'default', lane: 'default', capacity: 1, capacity_known: true }],
  };
  const emptySingleHost: LockHost = { id: 'empty', name: 'empty', domain: 'local', capacity_known: false, slots: [] };
  const cancelled = (host_id: string, attempt_id: string, extra: Record<string, unknown> = {}): LockItem => ({
    host_id, attempt_id, lane: 'default', slot: 'default', outcome: 'cancelled', state: 'cancelled',
    started_at: 0, enqueued_at: 100, finished_at: 200, ...extra,
  });
  for (const extra of [{}, { slots: [], slot_index: null }]) {
    // Single-slot (existing slot row kept intact; missing slot row not synthesized).
    const singleOut = groupLockView(view([singleHost, emptySingleHost], [], [], [
      cancelled('single', 's1', extra),
      cancelled('empty', 's2', extra),
    ]));
    assert.deepEqual(singleOut.history.map(it => it.attempt_id), ['s1', 's2']);
    assert.deepEqual(singleOut.hosts[0]!.slots!.map(s => [s.key, s.capacity_known]), [['default', true]]);
    assert.deepEqual(singleOut.hosts[1]!.slots, []);

    // Multi-slot and exclusive normalized cancellations never synthesize a bare-lane row.
    const multiInput = view([host('a', 'q', 3), host('b', 'q', 3)], [], [], [
      cancelled('a', 'm1', extra),
      cancelled('b', 'e1', { exclusive: true, ...extra }),
    ]);
    const before = JSON.stringify(multiInput);
    const multiOut = groupLockView(multiInput);
    assert.deepEqual(multiOut.history.map(it => it.attempt_id), ['m1', 'e1']);
    assert.deepEqual(multiOut.hosts[0]!.slots!.map(s => s.key), ['default#0', 'default#1', 'default#2']);
    assert.equal(JSON.stringify(multiInput), before);
  }
});
test('failed queued disconnect history is grouped without synthesizing slots, including exclusive attempts', () => {
  for (const extra of [{}, { slots: [], slot_index: null }]) {
    const history = [false, true].map((exclusive, i) => item(i ? 'b' : 'a', `disconnect-${i}`, {
      lane: 'default', slot: 'default', outcome: 'fail', enqueued_at: 100,
      started_at: 0, finished_at: 200, exclusive, ...extra,
    }));
    for (const capacity of [0, 1, 3]) {
      const input = view([host('a', 'q', capacity), host('b', 'q', capacity)], [], [], history);
      const before = JSON.stringify(input);
      const out = groupLockView(input);
      assert.equal(out.hosts.length, 1);
      assert.deepEqual(out.history, history);
      assert.deepEqual(out.hosts[0]!.slots, slots(capacity));
      assert.equal(JSON.stringify(input), before);
    }
  }
});
test('failed enqueue history preserves synthesis when acquisition or queue identity conditions differ', () => {
  const base = item('h', 'disconnect', {
    lane: 'default', slot: 'default', outcome: 'fail', enqueued_at: 100, started_at: 0,
  });
  const controls = [
    { started_at: 150 }, { slot_index: 0 }, { slots: [0, 1], exclusive: true },
    { slot: 'default#5' }, { lane: 'build' }, { lane: '' }, { lane: undefined },
    ...[undefined, 0, -1, '100', NaN].map(enqueued_at => ({ enqueued_at })),
  ];
  for (const extra of controls) {
    const record = { ...base, ...extra };
    const out = groupLockView(view([host('h', undefined, 2)], [], [], [record]));
    assert.equal(out.history[0], record);
    assert.equal(out.hosts[0]!.slots!.find(s => s.key === record.slot)?.capacity_known, false);
  }
  const out = groupLockView(view([host('h', undefined, 2)], [base]));
  assert.equal(out.active[0], base);
  assert.equal(out.hosts[0]!.slots!.find(s => s.key === base.slot)?.capacity_known, false);
});
test('missing slot synthesis still runs for active items, acquired or out-of-range history, and controls', () => {
  const baseHost = (id: string) => host(id, undefined, 2);
  // Active item with bare lane and zero start still synthesizes missing slot.
  const activeOut = groupLockView(view([baseHost('act')], [{
    host_id: 'act', attempt_id: 'a1', lane: 'default', slot: 'default', outcome: 'cancelled', started_at: 0,
  }]));
  assert.deepEqual(activeOut.hosts[0]!.slots!.map(s => [s.key, s.capacity_known]), [
    ['default#0', true], ['default#1', true], ['default', false],
  ]);

  // Controls: any missing condition preserves missing-slot synthesis for history.
  const controls: Array<[string, LockItem]> = [
    ['acquired positive start', { host_id: 'h', attempt_id: 'c1', lane: 'default', slot: 'default', outcome: 'cancelled', started_at: 150 }],
    ['explicit slot_index zero', { host_id: 'h', attempt_id: 'c2', lane: 'default', slot: 'default', outcome: 'cancelled', started_at: 0, slot_index: 0 }],
    ['explicit slots array', { host_id: 'h', attempt_id: 'c3', lane: 'default', slot: 'default', exclusive: true, outcome: 'cancelled', started_at: 0, slots: [0, 1] }],
    ['non-cancelled outcome', { host_id: 'h', attempt_id: 'c4', lane: 'default', slot: 'default', outcome: 'pass', started_at: 0 }],
    ['out-of-range cancelled history', { host_id: 'h', attempt_id: 'c5', lane: 'default', slot: 'default#5', outcome: 'cancelled', started_at: 100, slot_index: 5 }],
    ['non-matching lane', { host_id: 'h', attempt_id: 'c6', lane: 'build', slot: 'default', outcome: 'cancelled', started_at: 0 }],
    ['missing lane', { host_id: 'h', attempt_id: 'c7', slot: 'default', outcome: 'cancelled', started_at: 0 }],
  ];
  for (const [label, histItem] of controls) {
    const out = groupLockView(view([baseHost('h')], [], [], [histItem]));
    const keys = out.hosts[0]!.slots!.map(s => s.key);
    assert.ok(keys.includes(histItem.slot!), `${label}: expected ${histItem.slot} in ${JSON.stringify(keys)}`);
    const added = out.hosts[0]!.slots!.find(s => s.key === histItem.slot);
    assert.equal(added?.capacity_known, false, `${label}: capacity_known should be false`);
  }
});
