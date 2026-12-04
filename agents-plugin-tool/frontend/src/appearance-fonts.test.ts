import { test } from 'node:test';
import assert from 'node:assert/strict';
import * as f from './appearance-fonts.ts';

test('font values and JSON keep only safe trimmed members', () => {
  for (const raw of ['{', 'null', '[]', '42', '"str"']) assert.deepEqual(f.parseFonts(raw), {});
  for (const value of [null, 42, '', '  ', ';', '{', '}', '<', 'url(x)', 'URL(x)', 'x'.repeat(257)]) assert.equal(f.sanitizeFontFamily(value), '');
  assert.equal(f.sanitizeFontFamily(' x '), 'x');
  assert.equal(f.sanitizeFontFamily('x'.repeat(256)).length, 256);
  assert.deepEqual(f.parseFonts('{"ui":" A ","chat":3,"code":";","term":"","other":"X"}'), { ui: 'A' });
  assert.equal(f.serializeFonts({ ui: ' A ', chat: ';', code: '' }), '{"ui":"A"}');
});
test('storage failures and root defaults', () => {
  const storage = { getItem() { throw Error(); }, setItem() { throw Error(); } };
  assert.deepEqual(f.readFonts(storage), {});
  assert.equal(f.writeFonts({ ui: 'A' }, storage), false);
  const values = new Map<string, string>();
  for (const area of f.FONT_AREAS) values.set('--ws-font-' + area, 'old');
  f.applyFonts({ ui: ' A ', chat: ';' }, { style: { setProperty(k: string, v: string) { values.set(k, v); }, removeProperty(k: string) { values.delete(k); } } });
  assert.deepEqual([...values], [['--ws-font-ui', 'A']]);
  let saved = '';
  assert.equal(f.writeFonts({ chat: ' B ' }, { setItem(_k, v) { saved = v; } }), true);
  assert.deepEqual(f.readFonts({ getItem() { return saved; } }), { chat: 'B' });
});
test('families and fuzzy ranking', () => {
  assert.deepEqual(f.uniqueFamilies([{ family: 'Z' }, { family: 'A' }, { family: 'Z' }]), ['A', 'Z'].sort((a,b) => a.localeCompare(b)));
  assert.deepEqual(f.fuzzyFilter('ab', ['a---b', 'xxab', 'Abacus', 'a-b', 'xa-b', 'ABBA', 'no']), ['Abacus', 'ABBA', 'xxab', 'a-b', 'xa-b', 'a---b']);
  assert.deepEqual(f.fuzzyFilter('', ['B', 'A'], 1), ['B']);
  assert.deepEqual(f.fuzzyFilter('ab', ['ab1', 'ab2'], 1), ['ab1']);
  assert.equal(f.normalizeMessengerPreset('unknown'), 'default');
  for (const preset of f.MESSENGER_PRESETS) assert.equal(f.normalizeMessengerPreset(preset), preset);
});
test('local families cache successes and failures', async () => {
  for (const win of [{}, { queryLocalFonts: async () => { throw Error(); } }, { queryLocalFonts: () => { throw new DOMException('denied', 'SecurityError'); } }]) {
    f.resetLocalFamiliesCacheForTest();
    assert.equal(await f.loadLocalFamilies(win), null);
  }
  f.resetLocalFamiliesCacheForTest();
  let calls = 0;
  const win = { queryLocalFonts: async () => { calls++; return [{ family: 'Z' }, { family: 'A' }, { family: 'Z' }]; } };
  assert.deepEqual(await f.loadLocalFamilies(win), ['A', 'Z']);
  await f.loadLocalFamilies(win);
  assert.equal(calls, 1);
  f.resetLocalFamiliesCacheForTest();
  calls = 0;
  const denied = { queryLocalFonts: async () => { calls++; throw Error(); } };
  await f.loadLocalFamilies(denied); await f.loadLocalFamilies(denied);
  assert.equal(calls, 1);
});
