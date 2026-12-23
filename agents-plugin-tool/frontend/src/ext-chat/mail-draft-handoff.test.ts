import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';
import { handoffEvent } from './mail-draft-handoff.ts';
import { lineDiff, parseRecipients, recipientChanges, sameField } from './mail-draft-text.ts';

const source = [
  'dashboard-stream.js',
  'dashboard-stream-patches.js',
  'dashboard-stream-reload.js',
  'dashboard-stream-connect.js',
].map(name => readFileSync(new URL('../../../internal/wsdashboard/assets/' + name, import.meta.url), 'utf8')).join('');
const slice = /\n {2}function prefillPrompt\([\s\S]*?\n {2}if \(window\.WsRouterStack/.exec(source)![0].replace(/\n {2}if \(window\.WsRouterStack$/, '');

test('the session page takes a prompt only for its own live composer and never sends', () => {
  const handlers = new Map<string, (event: unknown) => void>(), edits: unknown[][] = [];
  const page = { rid: 'lead-1', draftLoaded: true, draftDetached: false, cmdSel: null as unknown, liveMode: true, ctext: { value: 'typed' }, editText: (...args: unknown[]) => { edits.push(args); }, doc: { addEventListener: (type: string, f: (event: unknown) => void) => { handlers.set(type, f); } } };
  vm.runInNewContext(slice, page);
  const ask = (detail: unknown): boolean => { let taken = false; handlers.get(handoffEvent)!({ detail, defaultPrevented: false, preventDefault: () => { taken = true; } }); return taken; };
  assert.equal(ask({ rid: 'lead-1', text: 'look' }), true); assert.deepEqual(edits, [[0, 0, 'look\n']]);
  for (const detail of [null, { rid: 'lead-2', text: 'look' }, { rid: 'lead-1', text: '' }, { rid: 'lead-1', text: 1 }]) assert.equal(ask(detail), false);
  for (const blocked of [{ draftLoaded: false }, { draftDetached: true }, { cmdSel: {} }, { liveMode: false }, { rid: '' }]) { const before = { ...page }; Object.assign(page, blocked); assert.equal(ask({ rid: page.rid, text: 'look' }), false); Object.assign(page, before); }
  assert.equal(edits.length, 1);
});

test('address lines split outside names, quotes and angle brackets', () => {
  assert.deepEqual(parseRecipients(' "Kim, A" <a@x>, b@x; c@x\n,, '), ['"Kim, A" <a@x>', 'b@x', 'c@x']);
  assert.deepEqual(parseRecipients('"open, a@x\nb@x'), ['"open, a@x', 'b@x']); assert.deepEqual(parseRecipients(''), []);
  assert.equal(sameField('to', 'a@x', 'a@x, '), true); assert.equal(sameField('body', 'a', 'a '), false);
  assert.deepEqual(recipientChanges(['a', 'b'], ['b', 'c']), { added: ['c'], removed: ['a'] });
});

test('a line diff keeps shared lines and stays bounded on huge texts', () => {
  assert.deepEqual(lineDiff('a\nb\nc\nd', 'a\nc\nx\nd').map(l => l.kind[0] + l.text), ['ca', 'db', 'cc', 'ax', 'cd']); assert.deepEqual(lineDiff('a', 'a'), [{ kind: 'ctx', text: 'a' }]);
  const big = (p: string): string => Array.from({ length: 3000 }, (_, i) => p + i).join('\n'), lines = lineDiff(big('a'), big('b')); assert.equal(lines.length, 6000); assert.equal(lines[0]!.kind, 'del');
});
