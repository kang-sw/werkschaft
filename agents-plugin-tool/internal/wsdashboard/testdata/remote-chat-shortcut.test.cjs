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

function functionSource(asset, name) {
  const source = fs.readFileSync(path.join(__dirname, '../assets', asset), 'utf8');
  return source.slice(source.indexOf('  function ' + name + '('), source.indexOf('\n  }', source.indexOf('  function ' + name + '(')) + 4);
}
const escapeSource = functionSource('dashboard-remote-chat.js', 'rcEscape');
const visibleOverlaySource = functionSource('dashboard-shell-bridge.js', 'shVisibleOverlay');
const shellEscapeSource = functionSource('dashboard-shell-bridge.js', 'shEscape');
test('Escape closes visible drawer regardless of focus, then rail; modal takes precedence', () => {
  const actions = [];
  let modal = null;
  const context = { window: {}, doc: { querySelector: () => modal }, rcDrawer: { hidden: false },
    rcSetOpen(open) { actions.push('drawer'); context.rcDrawer.hidden = !open; },
    railShown: () => true, railOpen: () => actions.push('rail'),
    KeyboardEvent: function(type, options) { return { type, ...options }; } };
  vm.createContext(context); vm.runInContext(functionSource('dashboard-remote-chat.js', 'rcVisibleModal') + visibleOverlaySource + escapeSource + shellEscapeSource, context);
  modal = { requestClose() { actions.push('modal'); modal = null; } };
  let overlayOpen = true;
  context.window.WsOverlayBroker = { closeTop() {
    if (!overlayOpen) return false;
    overlayOpen = false; actions.push('overlay'); return true;
  } };
  vm.runInContext('shEscape()', context);
  assert.deepEqual(actions, ['overlay']); assert.ok(modal); assert.equal(context.rcDrawer.hidden, false);
  actions.length = 0;
  vm.runInContext('shEscape()', context);
  assert.deepEqual(actions, ['modal']); assert.equal(context.rcDrawer.hidden, false);
  vm.runInContext('shEscape(); shEscape()', context);
  assert.deepEqual(actions, ['modal', 'drawer', 'rail']);
  modal = { dispatchEvent(event) { assert.equal(event.key, 'Escape'); actions.push('custom modal'); } };
  vm.runInContext('shEscape()', context);
  assert.equal(actions.at(-1), 'custom modal');
});
test('drawer keydown ignores composing and consumed Escape', () => {
  const source = fs.readFileSync(path.join(__dirname, '../assets/dashboard-remote-chat.js'), 'utf8');
  const handler = source.match(/doc\.addEventListener\("keydown", function \(event\) \{[\s\S]*?\n[ ]{2,4}\}\);/)[0];
  let listener, count = 0;
  vm.runInNewContext(handler, { doc: { addEventListener: (_, fn) => { listener = fn; } }, rcEscape() { count++; return true; } });
  for (const flags of [{ isComposing: true }, { keyCode: 229 }, { defaultPrevented: true }]) listener({ key: 'Escape', ...flags });
  assert.equal(count, 0);
  const event = { key: 'Escape', preventDefault() { this.defaultPrevented = true; } };
  listener(event); assert.equal(count, 1); assert.equal(event.defaultPrevented, true);
});
test('framed Escape relay ignores composing, IME key code and consumed events', () => {
  const source = fs.readFileSync(path.join(__dirname, '../assets/dashboard-shell-bridge.js'), 'utf8');
  const start = source.indexOf('      // Escape and the rail hotkey reach the shell');
  const handler = source.slice(start).match(/doc\.addEventListener\("keydown", function \(e\) \{[\s\S]*?\n[ ]{2,6}\}\);/)[0];
  let listener;
  const calls = [];
  vm.runInNewContext(visibleOverlaySource + functionSource('dashboard-shell-bridge.js', 'shFrameEscape') + handler, {
    doc: { addEventListener: (_, fn) => { listener = fn; }, querySelector: () => null },
    shPost: (type, message) => calls.push([type, message.key]),
  });
  for (const flags of [{ isComposing: true }, { keyCode: 229 }, { defaultPrevented: true }]) listener({ key: 'Escape', ...flags });
  assert.deepEqual(calls, []);
  listener({ key: 'Escape', isComposing: false, keyCode: 27 });
  assert.deepEqual(calls, [['key', 'esc']]);
});
