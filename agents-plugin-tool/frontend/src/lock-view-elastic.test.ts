import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';
import { idleElasticKeys, groupLockView } from './lock-pool.ts';
import type { LockHost, LockItem } from './lock-pool.ts';

const assets = new URL('../../internal/wsdashboard/assets/', import.meta.url);
const tablesDir = new URL('../../internal/wsi18n/tables/', import.meta.url);

function block(name: string, from: string, to: string): string {
  const src = readFileSync(new URL(name, assets), 'utf8');
  const start = src.indexOf(from);
  assert.ok(start >= 0, `start marker not found: ${from}`);
  const end = src.indexOf(to, start);
  assert.ok(end > start, `end marker not found: ${to}`);
  return src.slice(start, end);
}

function loadTable(lang: string): Record<string, string> {
  return JSON.parse(readFileSync(new URL(`${lang}.json`, tablesDir), 'utf8')) as Record<string, string>;
}

function makeTranslator(table: Record<string, string>) {
  return (key: string, ...args: unknown[]): string => {
    const tmpl = table[key] ?? key;
    return tmpl.replace(/\{(\d+)\}/g, (_, idx: string) => String(args[Number(idx)] ?? ''));
  };
}

interface MockEl {
  tag: string;
  cls: string;
  text: string | null | undefined;
  attrs: Record<string, string>;
  children: MockEl[];
  setAttribute(k: string, v: string): void;
  appendChild(c: MockEl): MockEl;
}

function makeNode(tag: string, cls: string, text?: string | null): MockEl {
  return {
    tag,
    cls,
    text,
    attrs: {},
    children: [],
    setAttribute(k: string, v: string) {
      this.attrs[k] = v;
    },
    appendChild(c: MockEl) {
      this.children.push(c);
      return c;
    },
  };
}

function fixture(lang = 'en') {
  const tr = makeTranslator(loadTable(lang));
  const env = vm.createContext({
    lkT: tr,
    lkEl: makeNode,
  });
  vm.runInContext(block('dashboard-locks.js', '// --- lk pure helpers', '// --- end lk pure helpers'), env);
  vm.runInContext(block('dashboard-locks-timeline.js', '// --- lk elastic helpers', '// --- end lk elastic helpers'), env);
  vm.runInContext(block('dashboard-locks-timeline.js', '  function lkAppendBadges(', '  // --- end lk badges'), env);
  return { env, tr };
}

test('lkSlotCapText renders base · max for elastic lanes and plain capacity otherwise', () => {
  const { env, tr } = fixture('en');
  assert.equal(env.lkSlotCapText({ capacity: 6, base_capacity: 2 }, tr), 'base 2 · max 6');
  assert.equal(env.lkSlotCapText({ capacity: 6 }, tr), '6 slots');
  assert.equal(env.lkSlotCapText({ capacity: 6, base_capacity: 0 }, tr), '6 slots');
  assert.equal(env.lkSlotCapText({ capacity: 6, base_capacity: -1 }, tr), '6 slots');
  assert.equal(env.lkSlotCapText({ capacity: 6, base_capacity: 6 }, tr), '6 slots');
  assert.equal(env.lkSlotCapText({ capacity: 6, base_capacity: 8 }, tr), '6 slots');
  // A lane head counts only its non-retired rows; the elastic form keeps its base.
  assert.equal(env.lkSlotCapText({ capacity: 6, base_capacity: 2 }, tr, 4), 'base 2 · max 4');
  assert.equal(env.lkSlotCapText({ capacity: 6, base_capacity: 2 }, tr, 2), '2 slots');
  assert.equal(env.lkSlotCapText({ capacity: 4 }, tr, 2), '2 slots');
  assert.equal(env.lkSlotCapText({ capacity: 4 }, tr, null), '4 slots');
});

test('lkIsElasticTier matches only tier === "elastic"', () => {
  const { env } = fixture('en');
  assert.equal(env.lkIsElasticTier({ tier: 'elastic' }), true);
  assert.equal(env.lkIsElasticTier({ tier: 'base' }), false);
  assert.equal(env.lkIsElasticTier({}), false);
  assert.equal(env.lkIsElasticTier(null), false);
  assert.equal(env.lkIsElasticTier(undefined), false);
});

test('lkIsElasticSlot flags rows at or beyond base capacity only', () => {
  const { env } = fixture('en');
  assert.equal(env.lkIsElasticSlot({ base_capacity: 2, slot_index: 2 }), true);
  assert.equal(env.lkIsElasticSlot({ base_capacity: 2, slot_index: 5 }), true);
  assert.equal(env.lkIsElasticSlot({ base_capacity: 2, slot_index: 1 }), false);
  assert.equal(env.lkIsElasticSlot({ base_capacity: 2, slot_index: 0 }), false);
  assert.equal(env.lkIsElasticSlot({ base_capacity: 0, slot_index: 3 }), false);
  assert.equal(env.lkIsElasticSlot({ slot_index: 3 }), false);
  assert.equal(env.lkIsElasticSlot({ base_capacity: 2 }), false);
  assert.equal(env.lkIsElasticSlot(null), false);
});

test('lkAppendBadges never adds the elastic badge to compact bars; full views keep the tier', () => {
  for (const [lang, wantLabel] of [['en', 'elastic'], ['ko', '탄력']] as const) {
    const { env } = fixture(lang);
    for (const compact of [true, false]) {
      const elasticHost = makeNode('div', 'host');
      assert.equal(env.lkAppendBadges(elasticHost, { tier: 'elastic' }, compact), compact ? 0 : 1);
      assert.equal(elasticHost.children.length, compact ? 0 : 1);
      if (!compact) {
        const badge = elasticHost.children[0]!;
        assert.equal(badge.cls, 'lk-badge is-elastic');
        assert.equal(badge.attrs['data-lk-badge'], 'elastic');
        assert.equal(badge.text, wantLabel);
      }

      const baseHost = makeNode('div', 'host');
      assert.equal(env.lkAppendBadges(baseHost, { tier: 'base' }, compact), 0);
      assert.equal(baseHost.children.length, 0);

      const missingHost = makeNode('div', 'host');
      assert.equal(env.lkAppendBadges(missingHost, {}, compact), 0);
      assert.equal(missingHost.children.length, 0);
    }
  }
});

test('lkHostGroup and lkTipShow wire to elastic capacity and badge helpers', () => {
  const teleSrc = readFileSync(new URL('dashboard-locks-telemetry.js', assets), 'utf8');
  const timelineSrc = readFileSync(new URL('dashboard-locks-timeline.js', assets), 'utf8');
  assert.match(teleSrc, /if \(lkIsElasticSlot\(sl\)\) top\.appendChild\(lkEl\("span", "lk-badge is-elastic", lkT\("js\.lk\.badge\.elastic"\)\)\)/);
  assert.match(teleSrc, /y\.appendChild\(lkEl\("div", "lk-slot-capline"\)\)\.appendChild\(lkEl\("span", "lk-slot-cap",\s*lkSlotCapText\(sl,\s*null,\s*caps\[sl\.lane \|\| sl\.key\]\)\)/);
  assert.match(timelineSrc, /if\s*\(it\.priority === "user" \|\| it\.exclusive \|\| it\.job_breakaway \|\| lkIsElasticTier\(it\)\s*\|\|\s*lkFallbackLane\(it\)\)/);
});

const window = { viewStart: 100, viewEnd: 200 };
const host = (): LockHost => ({
  id: 'a', name: 'a', capacity_known: true,
  slots: Array.from({ length: 6 }, (_, i) => ({
    key: 'default#' + i, lane: 'default', slot_index: i,
    capacity: 6, base_capacity: 2, capacity_known: true,
  })),
});
const work = (extra: Record<string, unknown> = {}): LockItem => ({
  host_id: 'a', lane: 'default', slot: 'default#2', started_at: 120, finished_at: 180, ...extra,
});
const keys = (h = host(), active: LockItem[] = [], history: LockItem[] = [], bounds = window) =>
  [...idleElasticKeys(h, active, history, bounds)];

test('idle elastic fold preserves base, static, unknown and retired capacity without mutation', () => {
  const h = host(), before = JSON.stringify(h);
  assert.deepEqual(keys(h), ['default#2', 'default#3', 'default#4', 'default#5']);
  assert.equal(JSON.stringify(h), before);
  for (const change of [{ retired: true }, { capacity_known: false }]) {
    assert.deepEqual(keys({ ...h, ...change }), []);
  }
  for (const change of [{ base_capacity: 6 }, { base_capacity: undefined }, { capacity_known: false }, { retired: true }]) {
    assert.deepEqual(keys({ ...h, slots: h.slots!.map(s => ({ ...s, ...change })) }), []);
  }
  h.slots!.push({ key: 'default#6', lane: 'default', slot_index: 6, retired: true });
  assert.deepEqual(keys(h), ['default#2', 'default#3', 'default#4', 'default#5']);
});

test('selected-window history has open boundaries and responds to timeline window changes', () => {
  for (const [start, end, protectedRow] of [
    [50, 100, false], [200, 250, false], [99, 101, true], [199, 201, true],
    [150, 150, true], [100, 100, false], [200, 200, false],
  ] as const) {
    assert.equal(keys(host(), [], [work({ started_at: start, finished_at: end })]).includes('default#2'), !protectedRow, start + ':' + end);
  }
  const history = [work()];
  assert.equal(keys(host(), [], history).length, 3);
  assert.equal(keys(host(), [], history, { viewStart: 200, viewEnd: 300 }).length, 4);
  assert.equal(keys(host(), [], history).length, 3);
});

test('active rows, multi-slot spans and legacy exclusive protect all addressed rows', () => {
  assert.deepEqual(keys(host(), [work({ started_at: 1, finished_at: 2 })]), ['default#3', 'default#4', 'default#5']);
  for (const active of [true, false]) {
    for (const [extra, expected] of [
      [{ slots: [2, 4] }, ['default#3', 'default#5']],
      [{ slot: 'default', slot_index: 3 }, ['default#2', 'default#4', 'default#5']],
      [{ exclusive: true, slots: [2, 3, 4, 5] }, []],
      [{ exclusive: true, slot: 'default' }, []],
    ] as Array<[Record<string, unknown>, string[]]>) {
      const records = [work(extra)];
      assert.deepEqual(keys(host(), active ? records : [], active ? [] : records), expected);
    }
  }
});

test('shared aliases protect work; foreign hosts and queue-only history do not', () => {
  const grouped = groupLockView({ hosts: [{ ...host(), queue_id: 'q' }, { ...host(), id: 'b', queue_id: 'q' }], active: [], history: [], queued: [] }).hosts[0]!;
  assert.deepEqual(keys(grouped, [work({ host_id: 'b' })]), ['default#3', 'default#4', 'default#5']);
  assert.equal(keys(grouped, [work({ host_id: 'other' })]).length, 4);
  for (const outcome of ['cancelled', 'fail']) {
    assert.equal(keys(grouped, [], [work({ slot: 'default', started_at: 0, enqueued_at: 120, finished_at: 180, exclusive: true, outcome })]).length, 4);
  }
});
