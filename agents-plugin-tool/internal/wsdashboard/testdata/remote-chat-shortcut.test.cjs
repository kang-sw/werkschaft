// Offline VM coverage of the shell and iframe shortcut handlers.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { test } = require('node:test');

for (const [asset, prefix] of [['dashboard-remote-chat.js', 'rc'], ['dashboard-shell-bridge.js', 'sh']]) {
  const source = fs.readFileSync(path.join(__dirname, '../assets', asset), 'utf8');
  const helper = source.match(new RegExp('  function ' + prefix + 'EditableTarget\\(target\\) \\{[\\s\\S]*?\\n  \\}'))[0];
  const handler = source.match(/doc\.addEventListener\("keydown", function \(event\) \{[\s\S]*?\n[ ]{2,4}\}\);/)[0];
  function press(target, activeElement, overrides = {}) {
    let listener, actions = 0;
    const context = {
      doc: { activeElement, addEventListener(type, fn) { listener = fn; } },
      rcToggle() { actions++; }, shPost() { actions++; }
    };
    vm.runInNewContext(helper + '\n' + handler, context);
    const event = { target, key: 'r', code: 'KeyR', altKey: true,
      preventDefault() { this.defaultPrevented = true; }, ...overrides };
    listener(event);
    return { actions, prevented: !!event.defaultPrevented };
  }
  const plain = { tagName: 'DIV', closest() { return null; } };
  const editable = [
    ...['INPUT', 'TEXTAREA', 'SELECT'].map(tagName => [tagName, { tagName }]),
    ['isContentEditable', { tagName: 'DIV', isContentEditable: true }],
    ...['true', ''].map(value => ['contenteditable=' + value, {
      tagName: 'SPAN', closest(selector) {
        assert.equal(selector, '[contenteditable="true"], [contenteditable=""]');
        return { contentEditable: value };
      }
    }])
  ];
  for (const [name, element] of editable) {
    test(asset + ' bypasses editable target: ' + name, () => {
      assert.deepEqual(press(element, plain), { actions: 0, prevented: false });
    });
    test(asset + ' bypasses editable focus: ' + name, () => {
      assert.deepEqual(press(plain, element), { actions: 0, prevented: false });
    });
  }
  test(asset + ' toggles on noneditable surfaces', () => {
    assert.deepEqual(press(plain, plain), { actions: 1, prevented: true });
    assert.deepEqual(press(null, null), { actions: 1, prevented: true });
    assert.deepEqual(press(plain, plain, { code: '', key: 'R' }), { actions: 1, prevented: true });
  });
  for (const flag of ['ctrlKey', 'metaKey', 'shiftKey', 'isComposing', 'defaultPrevented']) {
    test(asset + ' respects ' + flag, () => {
      assert.equal(press(plain, plain, { [flag]: true }).actions, 0);
    });
  }
}
