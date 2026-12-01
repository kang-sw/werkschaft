const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

function section(file, start, end) {
  const source = fs.readFileSync(path.join(__dirname, '../assets', file), 'utf8');
  return source.slice(source.indexOf(start), source.indexOf(end));
}

test('composer-less reset clears mention state without painting or scheduling layout', () => {
  const context = vm.createContext({
    ctext: null, mentions: [{ start: 0, end: 4, text: '@old' }], mentionWas: '@old',
    chl: {}, window: { wsMention: { paint() { assert.fail('no field to paint'); } } },
    bangSync() {}, scheduleComposerHighlights() {},
    requestAnimationFrame() { assert.fail('no field to measure'); },
  });
  vm.runInContext(
    section('dashboard-composer-pickers.js', '  function clearMentions()', '  // sendText is')
    + section('dashboard-composer-input.js', '  function grow()', '  // CSS-sized fields'),
    context);
  context.clearMentions();
  context.grow();
  assert.equal(context.mentions.length, 0);
  assert.equal(context.mentionWas, '');
});
