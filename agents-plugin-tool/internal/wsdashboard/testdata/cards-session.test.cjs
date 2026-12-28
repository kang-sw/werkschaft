// Run the same full framework fixture as TestCardSessionRebind without Go.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const { createRequire } = require('node:module');
const path = require('node:path');
const test = require('node:test');
const root = path.join(__dirname, '..');
const read = name => fs.readFileSync(path.join(root, name), 'utf8');

test('warm card mounts preserve the gallery slot, dispose resources and isolate storage', () => {
  const dom = read('cards_contracts_1_test.go').match(/const cardsDOMBase = `([\s\S]*?)\n`/);
  const files = read('pages.go').match(/var cardsScriptFiles = \[\]string\{([\s\S]*?)\n\}/);
  assert.ok(dom); assert.ok(files);
  const cards = [...files[1].matchAll(/"([^"]+)"/g)].map(m => read('assets/' + m[1])).join('');
  new Function('require', 'process', 'CARDS', 'GALLERY', dom[1] + read('testdata/cards-session.fixture.cjs'))(
    createRequire(path.join(root, 'cards.cjs')), process, cards, read('assets/gallery.js'));
});
