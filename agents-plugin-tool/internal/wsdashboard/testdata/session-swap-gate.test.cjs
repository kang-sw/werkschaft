const assert = require('node:assert/strict');
const test = require('node:test');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');
const tick = () => new Promise(setImmediate);
function fixture() {
  const timers = new Map(); let seq = 0;
  const c = vm.createContext({
    Promise, console, framed: true, compact: false, worktree: '', mode: 'live',
    rid: 'a', root: { getAttribute: () => 'session' },
    ctext: { value: 'saved composer' }, cmdSel: null, imgs: [], closeRequests: [], stagedActions: [],
    boardAnswers: () => false, topicNotes: () => [], outboxUnsent: () => false,
    draftUnsaved: false, history: { replaceState() {} }, fetch() { c.fetches++; },
    setTimeout(fn, ms) { timers.set(++seq, {fn, ms}); return seq; },
    clearTimeout(id) { timers.delete(id); }, fetches: 0, resets: 0, leaves: 0, replaced: '',
    resetSession() { c.resets++; }, sessionCurrent: () => () => true,
    shPost() {}, agClearLoading() {}, swapStep: (_, fn) => fn(),
    location: { replace(src) { c.replaced = src; } }
  });
  c.window = c;
  c.WsShell = { src: m => m.path };
  c.wsPrepareSessionLeave = async () => ({saved: true, needsDecision: false, answers: {}});
  c.saveDraft = async () => true;
  const src = readAssetSource('wsdashboard', 'dashboard-session-swap.js');
  vm.runInContext(src.slice(src.indexOf('  function holdsDraft()'), src.indexOf('  // applySwap writes')), c);
  c.prepareCancelLeave = async () => { c.leaves++; };
  c.expire = ms => { for (const [id, t] of timers) if (t.ms === ms) { timers.delete(id); t.fn(); } };
  return c;
}
test('persisted composer is swappable while reload still holds its draft', async () => {
  const c = fixture();
  assert.equal(c.wsHoldsDraft(), true);
  assert.equal(await c.wsPrepareSessionSwap(), true);
});
for (const blocker of ['note', 'popup', 'preview', 'outbox', 'failed', 'throw', 'timeout']) {
  test('safe gate rejects ' + blocker, async () => {
    const c = fixture();
    if (blocker === 'note') c.WsBoardNotes = {entries: () => [{key:'panel:deferred:x', text:'keep me'}]};
    if (blocker === 'popup') c.BoardPopupComposer = {shared: () => ({isOpen: () => true})};
    if (blocker === 'preview') c.WsPreview = {hasDirty: () => true};
    if (blocker === 'outbox') c.outboxUnsent = () => true;
    if (blocker === 'failed') c.wsPrepareSessionLeave = async () => ({saved:false});
    if (blocker === 'throw') c.wsPrepareSessionLeave = () => { throw Error('store'); };
    if (blocker === 'timeout') c.wsPrepareSessionLeave = () => new Promise(() => {});
    const gate = c.wsPrepareSessionSwap();
    await tick();
    if (blocker === 'timeout') c.expire(2500);
    assert.equal(await gate, false);
    assert.equal(c.resets, 0);
  });
}
for (const kind of ['false', 'reject', 'throw', 'slow']) {
  test('in-frame save ' + kind + ' leaves before reset', async () => {
    const c = fixture();
    c.saveDraft = () => {
      if (kind === 'throw') throw Error('store');
      if (kind === 'reject') return Promise.reject(Error('store'));
      return kind === 'slow' ? new Promise(() => {}) : Promise.resolve(false);
    };
    c.swapSession({rid:'b', path:'/s/b'});
    if (kind === 'slow') c.expire(1500);
    await tick();
    assert.equal(c.leaves, 1);
    assert.equal(c.replaced, '/s/b');
    assert.equal(c.resets, 0);
    assert.equal(c.fetches, 0);
  });
}
test('draft flush commits edits arriving during a pending write', async () => {
  let finish; const persisted = [];
  const c = vm.createContext({
    draftReady: Promise.resolve(), draftUnsaved: false, text:'before',
    readDraft() { return {text:c.text, answers:{}}; },
    saveDraft() { const text = c.text; return new Promise(resolve => { finish = () => { persisted.push(text); resolve(true); }; }); },
    outboxUnsent: () => false
  });
  c.window = c;
  const src = readAssetSource('wsdashboard', 'dashboard-drafts.js');
  vm.runInContext(src.slice(src.indexOf('    window.wsPrepareSessionLeave ='), src.indexOf('    window.wsFinishSessionLeave =')), c);
  const flush = c.wsPrepareSessionLeave({status:true}); await tick();
  c.text = 'typed during save'; finish(); await tick(); finish();
  assert.equal((await flush).saved, true);
  assert.deepEqual(persisted, ['before', 'typed during save']);
});
