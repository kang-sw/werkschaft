const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { makeUcmdHarness, jsonRes } = require('./usercmd-harness.cjs');
const { readAssetSource } = require('./asset-source.cjs');
const source = readAssetSource('wsdashboard', 'dashboard-composer-images.js');
const filename = '0123456789abcdef-1.png';
const origin = 'http://localhost:8080';
const url = '/s/sess1/attachment/' + filename;
function fixture({ compact = true, embedded = true, shared = 0 } = {}) {
  const h = makeUcmdHarness(() => jsonRes({ commands: [] }));
  h.setFetch(() => { throw Error('unexpected network'); });
  const row = h.document.createElement('div'); row.id = 'cimgs'; h.composer.appendChild(row);
  let drafts = 0, sends = 0;
  h.window.parent = embedded ? {} : h.window;
  Object.assign(h.ctx, { compact, location: { origin }, URL, Event,
    mimgs: null, mnote: null, mpend: null, bselections: [], boardPopup: null,
    chipList: () => [], inlineRows: () => [], sharedAttachmentCount: () => h.ctx.imgs.length + shared,
    queueDraft: () => drafts++, sendMessage: () => sends++,
  });
  h.ctext.selectionStart = h.ctext.selectionEnd = 6;
  h.ctext.setSelectionRange = function (a, b) { this.selectionStart = a; this.selectionEnd = b; };
  h.ctext.setRangeText = function (s, a, b) {
    this.value = this.value.slice(0, a) + s + this.value.slice(b);
    this.selectionStart = this.selectionEnd = a + s.length;
  };
  vm.runInContext(source, h.ctx);
  return { ...h, row, get drafts() { return drafts; }, get sends() { return sends; },
    message(data = {}, event = {}) {
      h.fire(h.window, 'message', { origin, source: h.window.parent,
        data: { wsCompanionCompact: 'attach-ref', filename, ...data }, ...event });
    }
  };
}
test('stages preuploaded ref through marker editing and preserves existing text without sending', () => {
  const h = fixture(); h.message();
  assert.equal(h.ctext.value, 'unsent [Image #1] composer draft');
  assert.equal(h.ctx.imgs.length, 1);
  assert.equal(h.ctx.imgs[0].ref, filename);
  assert.equal(h.ctx.imgs[0].url, url);
  assert.equal(h.ctx.imgs[0].data, null);
  assert.equal(h.row.children.length, 1);
  h.message({ url: origin + url });
  assert.equal(h.ctx.imgs[1].n, 2);
  assert.match(h.ctext.value, /\[Image #1\] \[Image #2\]/);
  assert.equal(h.drafts, 2); assert.equal(h.sends, 0); assert.equal(h.posts.length, 0);
});
test('only compact embeds accept messages from their same-origin parent', () => {
  for (const options of [{ compact: false }, { embedded: false }]) {
    const h = fixture(options); h.message(); assert.equal(h.ctx.imgs.length, 0);
  }
  for (const event of [{ origin: 'https://evil.example' }, { source: {} }, { data: null }]) {
    const h = fixture(); h.message({}, event); assert.equal(h.ctx.imgs.length, 0);
  }
  const h = fixture(); h.message({ wsCompanionCompact: 'prefill' });
  assert.equal(h.ctx.imgs.length, 0); assert.equal(h.ctext.value, 'unsent composer draft');
});
test('invalid filenames and attachment URLs leave draft untouched', () => {
  const invalid = [null, '', '../' + filename, 'shot.png', '0123456789abcdef-0.png',
    '0123456789abcdef-100.png', '0123456789abcdef-1.svg', filename + '\n'];
  const urls = [null, '', 1, 'https://evil.example' + url, 'javascript:alert(1)',
    '/s/other/attachment/' + filename, '/s/sess1/attachment/other.png', url + '?x', url + '#x',
    'http://user:pass@localhost:8080' + url, 'http://['];
  for (const data of [...invalid.map(filename => ({ filename })), ...urls.map(url => ({ url }))]) {
    const h = fixture(); h.message(data);
    assert.equal(h.ctx.imgs.length, 0, JSON.stringify(data));
    assert.equal(h.ctext.value, 'unsent composer draft'); assert.equal(h.drafts, 0);
    assert.equal(h.sends, 0); assert.equal(h.posts.length, 0);
  }
});
test('same-origin relative attachment URL accepted and shared attachment maximum enforced', () => {
  const h = fixture({ shared: 7 }); h.message({ url }); h.message();
  assert.equal(h.ctx.imgs.length, 1); assert.equal(h.drafts, 1); assert.equal(h.warns.length, 1);
  const full = fixture({ shared: 8 }); full.message();
  assert.equal(full.ctx.imgs.length, 0); assert.equal(full.drafts, 0);
});

test('studio timeline text uses trusted messages, smart spacing, and never focuses the composer', () => {
  const h = fixture();
  let focusCalls = 0, inputEvents = 0;
  const originalFocus = h.ctext.focus;
  h.ctext.focus = function () { focusCalls++; originalFocus.call(this); };
  h.ctext.addEventListener('input', () => inputEvents++);
  const insert = (text, event = {}) => h.fire(h.window, 'message', { origin, source: h.window.parent,
    data: { wsCompanionCompact: 'studio-insert-text', text, focus: false }, ...event });
  insert('[t 0.44s]'); insert('[t 0.68s]');
  assert.equal(h.ctext.value, 'unsent composer draft [t 0.44s] [t 0.68s] ');
  assert.equal(focusCalls, 0);
  assert.equal(inputEvents, 2);
});

test('studio timeline text rejects foreign origins, sources, empty text, and unrelated messages', () => {
  for (const event of [{ origin: 'https://evil.example' }, { source: {} },
    { data: { wsCompanionCompact: 'studio-insert-text', text: '' } },
    { data: { wsCompanionCompact: 'prefill', text: '[t 0.44s]' } }]) {
    const h = fixture();
    h.fire(h.window, 'message', { origin, source: h.window.parent,
      data: { wsCompanionCompact: 'studio-insert-text', text: '[t 0.44s]', focus: false }, ...event });
    assert.equal(h.ctext.value, 'unsent composer draft', JSON.stringify(event));
  }
});

test('Studio 4-View captions render a four-tile card in compositor order; malformed views stay a plain chip', () => {
  const views = ['Current Perspective', 'Front', 'Side', 'Top'];
  const h = fixture(); h.message({ views });
  const chip = h.row.children[0];
  assert.equal(chip.className, 'ichip iquad');
  const tiles = chip.children.filter(child => child.className === 'iq');
  assert.deepEqual(tiles.map(tile => tile.children[1].textContent), views);
  assert.deepEqual(tiles.map(tile => tile.title), views);
  tiles.forEach((tile, i) => {
    assert.equal(tile.children[0].className, 'iq-im iq-' + i);
    assert.equal(tile.children[0].style.getPropertyValue('background-image'), 'url("' + url + '")');
  });
  assert.equal(chip.children.filter(child => child.tagName === 'IMG').length, 1, 'the original thumbnail stays for preview and alt text');
  for (const bad of [['a', 'b', 'c'], ['a', 'b', 'c', 1], ['a', '', 'c', 'd'], ['a', 'b', 'c', 'x'.repeat(65)], 'abcd']) {
    const plain = fixture(); plain.message({ views: bad });
    assert.equal(plain.ctx.imgs.length, 1, JSON.stringify(bad));
    assert.equal(plain.row.children[0].className, 'ichip', JSON.stringify(bad));
  }
});
test('edited source remains LF and below 40 KiB', () => {
  assert.ok(Buffer.byteLength(source) < 40960); assert.ok(!source.includes('\r'));
});

test('range attachment port reports acceptance after staging or capacity rejection', () => {
  for (const shared of [0, 7, 8]) {
    const h = fixture({ shared }), replies = [];
    h.message({ url }, { ports: [{ postMessage: accepted => {
      replies.push(accepted);
      assert.equal(h.ctx.imgs.length, accepted ? 1 : 0);
      assert.equal(h.drafts, accepted ? 1 : 0);
    } }] });
    assert.deepEqual(replies, [shared < 8]);
    assert.equal(h.sends, 0);
  }
});
