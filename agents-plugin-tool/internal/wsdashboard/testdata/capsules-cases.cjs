const assert = require('node:assert/strict');

// These cases use the shared DOM fixture in capsules.test.cjs.
exports.tokens = function ({ C, plain }) {
assert.deepEqual(plain(C.token('Please /lrv', 11, '/')), { start: 7, end: 11, q: 'lrv' });
assert.equal(C.token('Please /lrv later', 11, '/'), null, 'non-whitespace suffix refuses a picker');
assert.deepEqual(plain(C.token('Please /lrv  \n', 11, '/')), { start: 7, end: 11, q: 'lrv' });
assert.equal(C.token('path/lrv', 8, '/'), null, 'a slash must start its token');
assert.deepEqual(plain(C.token('See #cux', 8, '#')), { start: 4, end: 8, q: 'cux' });
const names = ['lead-review', 'lrv', 'lrv-extra', 'xlrv', 'later-review'];
assert.deepEqual(plain(C.rank(names, 'lrv', r => r)), ['lrv', 'lrv-extra', 'xlrv', 'lead-review', 'later-review']);
assert.deepEqual(plain(C.rank(['Composer UX', 'Command menu experience', 'Unrelated'], 'cux', r => r)), ['Composer UX', 'Command menu experience']);
};

exports.navigation = function ({ make }) {
  {
    const navField = make('');
    const wbHex = 'topic-706c616e';
    navField.wsc.upsert('answer', '44', { anchor: '[answer:44=yes]', label: '44', wbTopic: wbHex, wbNav: 'item-44' });
    navField.wsc.upsert('topic-note', 'Plan', { anchor: '[topic-note:Plan]', label: 'Plan note', wbTopic: wbHex, wbNav: wbHex });
    navField.wsc.upsert('mention', 'sel-1', { anchor: '[mention:sel-1]', label: 'quote', wbTopic: wbHex, wbNav: 'e7', selectionKey: 'sel-1' });
    navField.wsc.upsert('panel', 'p2', { anchor: '[panel:p2]', label: 'diff', wbTopic: wbHex, wbNav: 'p2' });
    navField.wsc.upsert('pick', 'pk1', { anchor: '[pick:pk1]', label: 'card', wbTopic: wbHex, wbNav: 'item-51' });
    navField.wsc.upsert('console', 'c1', { anchor: '[console:c1]', label: 'err', wbTopic: wbHex, wbNav: wbHex });
    navField.wsc.upsert('ticket', 'tk-1', { anchor: '[ticket:tk-1]', label: 'tk-1', wbTopic: wbHex, wbNav: 'item-99' });
    navField.wsc.upsert('mailbox', 'm1', { anchor: '[mailbox:m1]', label: 'mail', wbTopic: wbHex, wbNav: wbHex });
    navField.wsc.upsert('pick', 'pk-web', { anchor: '[pick:pk-web]', label: 'web', url: 'https://example.com' });
    navField.wsc.upsert('pick', 'pk-badnav', { anchor: '[pick:pk-badnav]', label: 'badnav', topic: 'Plan', wbNav: 'not-valid' });
    navField.wsc.upsert('console', 'c-web', { anchor: '[console:c-web]', label: 'web err' });
    const caps = {};
    for (const el of navField.wsc.editor.children) {
      if (el.getAttribute && el.getAttribute('data-wsc-kind')) caps[el.getAttribute('data-wsc-kind') + ':' + el.getAttribute('data-wsc-key')] = el;
    }
    assert.equal(caps['answer:44'].getAttribute('data-wb-topic'), wbHex);
    assert.equal(caps['answer:44'].getAttribute('data-wb-nav'), 'item-44');
    assert.equal(caps['topic-note:Plan'].getAttribute('data-wb-topic'), wbHex);
    assert.equal(caps['topic-note:Plan'].getAttribute('data-wb-nav'), wbHex);
    assert.equal(caps['mention:sel-1'].getAttribute('data-wb-nav'), 'e7');
    assert.equal(caps['panel:p2'].getAttribute('data-wb-nav'), 'p2');
    assert.equal(caps['pick:pk1'].getAttribute('data-wb-nav'), 'item-51');
    assert.equal(caps['console:c1'].getAttribute('data-wb-nav'), wbHex);
    assert.equal(caps['ticket:tk-1'].getAttribute('data-wb-nav'), null, 'non-whiteboard ticket capsule never gets data-wb-nav');
    assert.equal(caps['mailbox:m1'].getAttribute('data-wb-nav'), null, 'non-whiteboard mailbox capsule never gets data-wb-nav');
    assert.equal(caps['pick:pk-web'].getAttribute('data-wb-nav'), null, 'web pick without whiteboard target never gets data-wb-nav');
    assert.equal(caps['pick:pk-badnav'].getAttribute('data-wb-nav'), 'topic-506c616e', 'invalid wbNav falls back to encoded wbTopic');
    assert.equal(caps['console:c-web'].getAttribute('data-wb-nav'), null, 'web console without target never gets data-wb-nav');
    navField.wsc.upsert('answer', '44', { anchor: '[answer:44=yes]', label: '44', wbTopic: wbHex, wbNav: 'check-44' });
    assert.equal(caps['answer:44'].getAttribute('data-wb-nav'), 'check-44', 'in-place upsert refreshes data-wb-nav');
    navField.wsc.upsert('answer', '44', { anchor: '[answer:44=yes]', label: '44' });
    assert.equal(caps['answer:44'].getAttribute('data-wb-nav'), null, 'in-place upsert clears stale data-wb-nav');
    assert.equal(caps['answer:44'].getAttribute('data-wb-topic'), null, 'in-place upsert clears stale data-wb-topic');
  }
};
