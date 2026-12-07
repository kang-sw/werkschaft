const test = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const G = require('../assets/gallery.js');
const { readAssetSource } = require('./asset-source.cjs');
const plain = v => JSON.parse(JSON.stringify(v));
const src = readAssetSource('wsdashboard', 'cards.js');
const fn = name => {
  const start = src.indexOf('  function ' + name + '(');
  const end = src.indexOf(String.fromCharCode(10) + '  }' + String.fromCharCode(10), start);
  assert.ok(start >= 0 && end > start, name);
  return src.slice(start, end + 5);
};

test('cursor normalization and legacy migration are deterministic', () => {
  for (const value of [undefined, null, 1, [], {}, {scope:'bad'}, {scope:'global',id:' '}, {scope:'sys',id:'lost'}]) {
    assert.deepEqual(G.normCursor(value), {scope:'session'});
  }
  assert.deepEqual(G.normCursor({scope:'global', id:' g1 ', extra:1}), {scope:'global',id:'g1'});
  for (const id of G.SYS) assert.deepEqual(G.normCursor({scope:'sys',id}), {scope:'sys',id});
  for (const raw of [undefined, null, '', ' ', '{']) assert.equal(G.parseCursor(raw), null);
  assert.deepEqual(G.parseCursor('null'), {scope:'session'});
  assert.deepEqual(G.parseCursor('{"scope":"global","id":" g1 "}'), {scope:'global',id:'g1'});
  assert.deepEqual(G.parseCursor('{"scope":"sys","id":"git"}'), {scope:'sys',id:'git'});
  assert.deepEqual(G.cursorFromLegacy(' g1 ', 'git'), {scope:'global',id:'g1'});
  assert.deepEqual(G.cursorFromLegacy('', 'git'), {scope:'sys',id:'git'});
  assert.deepEqual(G.cursorFromLegacy(null, 'gone'), {scope:'session'});
});

test('each cursor scope resolves in wide and narrow without changing session memory', () => {
  let g = G.dock(G.dock(G.empty(), 'c:a'), 'c:b');
  for (const narrow of [false, true]) for (const active of [g.pages[0].id, g.pages[1].id, G.PLUS, null, 'gone']) {
    g = {...g, active};
    const before = JSON.stringify(g), n = g.pages.length, gc = 2;
    const fallback = active === G.PLUS ? n : G.pageIndex(g, active) >= 0 ? G.pageIndex(g, active) : narrow ? -1 : G.sysPos(g, G.DEFAULT_SYS, gc);
    assert.equal(G.cursorPos(g, narrow, {scope:'session'}, gc, -1), fallback);
    assert.equal(G.cursorPos(g, narrow, {scope:'global',id:'g1'}, gc, 1), n + 2);
    for (const idx of [-1, gc]) assert.equal(G.cursorPos(g, narrow, {scope:'global',id:'vanished'}, gc, idx), fallback);
    for (const id of G.SYS) assert.equal(G.cursorPos(g, narrow, {scope:'sys',id}, gc, -1), G.sysPos(g, id, gc));
    assert.equal(JSON.stringify(g), before);
  }
});

function runtime(cursor) {
  const g = G.dock(G.dock(G.empty(), 'c:a'), 'c:b');
  const saves = [], units = ['a','b','new'].map(id => ({id, el:{}, pinned:0}));
  const ctx = vm.createContext({G, gal:g, galCursor:cursor, BGAL_CURSOR_KEY:"ws.dashboard.bgal.cursor", cards:[], opt:{save:(...v) => saves.push(v)},
    lay:{narrow:false}, globalPanels:[{id:'g1'}], window:{},
    globalCount:() => 1, globalIndex:id => id === 'g1' ? 0 : -1,
    cvLeave:() => false, sync(){}, arrange(){}, persist(){}, notifyGalChange(){}, docked:() => false,
    isCard:() => true, refOf:u => 'c:' + u.id, unitForRef:ref => units.find(u => 'c:' + u.id === ref)
  });
  vm.runInContext(fn('setCursor') + fn('curPos') + fn('galSet') + fn('galDrop') + fn('galDropTree'), ctx);
  return {ctx, units, saves};
}

test('real drop callers navigate dock/place/append/swap and tree variants from global and sys', () => {
  for (const cursor of [{scope:'global',id:'g1'}, {scope:'sys',id:'git'}]) {
    for (const to of [{gal:'dock'}, {gal:'append',pos:0}, {gal:'place',target:'c:a',zone:'right'}, {gal:'place',target:'c:a',zone:'center'}]) {
      const {ctx,units} = runtime(cursor);
      // A center drop swaps two existing panes; other drops move a new card.
      const u = to.zone === 'center' ? units[1] : units[2];
      ctx.galDrop(u,to);
      assert.deepEqual(plain(ctx.galCursor), {scope:'session'});
      assert.equal(ctx.curPos(), G.pageOf(ctx.gal, 'c:' + u.id));
      if (to.zone !== 'center') {
        const r = runtime(cursor);
        r.ctx.galDropTree({card:'new'},to);
        assert.deepEqual(plain(r.ctx.galCursor), {scope:'session'});
        assert.equal(r.ctx.curPos(), G.pageOf(r.ctx.gal, 'c:new'));
      }
    }
  }
});

test('undock/pin-off keeps the cursor when the emptied active page falls back to its neighbor', () => {
  for (const cursor of [{scope:'global',id:'g1'}, {scope:'sys',id:'git'}]) {
    const {ctx,units,saves} = runtime(cursor), prior = ctx.gal.active;
    ctx.galDrop(units[1], {gal:'unpin'});
    assert.notEqual(ctx.gal.active, prior);
    assert.equal(ctx.gal.active, ctx.gal.pages[0].id);
    assert.deepEqual(plain(ctx.galCursor), cursor);
    assert.equal(ctx.curPos(), cursor.scope === 'global' ? G.globalPos(ctx.gal,0) : G.sysPos(ctx.gal,'git',1));
    assert.deepEqual(saves, []);
  }
});

test('cursor reads migrate once without writing and changed explicit navigation writes only the new key', () => {
  for (const raw of [null, '{', '{"scope":"session"}']) {
    const reads = [], writes = [], store = {'ws.dashboard.bgal.cursor':raw, 'ws.dashboard.bgal.global':' g1 ', 'ws.dashboard.bgal.sys':'git'};
    const ctx = vm.createContext({G, galCursor:{scope:'session'}, BGAL_CURSOR_KEY:'ws.dashboard.bgal.cursor', opt:{
      load:k => {reads.push(k); return store[k];}, save:(...args) => writes.push(args)
    }});
    vm.runInContext(fn('loadCursor') + fn('setCursor'),ctx);
    ctx.loadCursor();
    assert.deepEqual(plain(ctx.galCursor), raw && raw !== '{' ? {scope:'session'} : {scope:'global',id:'g1'});
    assert.deepEqual(writes, []);
    const count = reads.length;
    ctx.setCursor({scope:'sys',id:'git'}); ctx.setCursor({scope:'sys',id:'git'});
    assert.equal(reads.length,count);
    assert.deepEqual(writes, [['ws.dashboard.bgal.cursor','{"scope":"sys","id":"git"}']]);
  }
});
