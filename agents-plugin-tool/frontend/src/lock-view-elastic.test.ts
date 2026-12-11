import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';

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
  vm.runInContext(block('dashboard-locks-view.js', '// --- lk elastic helpers', '// --- end lk elastic helpers'), env);
  vm.runInContext(block('dashboard-locks-view.js', '  function lkAppendBadges(', '  // --- end lk badges'), env);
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
  const viewSrc = readFileSync(new URL('dashboard-locks-view.js', assets), 'utf8');
  assert.match(viewSrc, /if \(lkIsElasticSlot\(sl\)\) top\.appendChild\(lkEl\("span", "lk-badge is-elastic", lkT\("js\.lk\.badge\.elastic"\)\)\)/);
  assert.match(viewSrc, /y\.appendChild\(lkEl\("div", "lk-slot-capline"\)\)\.appendChild\(lkEl\("span", "lk-slot-cap",\s*lkSlotCapText\(sl,\s*null,\s*caps\[sl\.lane \|\| sl\.key\]\)\)/);
  assert.match(viewSrc, /if\s*\(it\.priority === "user" \|\| it\.exclusive \|\| it\.job_breakaway \|\| lkIsElasticTier\(it\)\s*\|\|\s*lkFallbackLane\(it\)\)/);
});
