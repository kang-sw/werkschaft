const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const window = {};
vm.runInNewContext(fs.readFileSync(require('node:path').join(__dirname, '../assets/rail.js'), 'utf8'), { window });
const rail = window.WsRail;
// Minimal tree DOM: selectors used by the helper, including direct-child scope.
class El {
  constructor(cls = '') { this.className = cls; this.children = []; this.attrs = {}; this.ownerDocument = doc; }
  get classList() { const e = this; return { contains: c => e.className.split(' ').includes(c), add: c => { if (!e.classList.contains(c)) e.className += ' ' + c; }, remove: c => { e.className = e.className.split(' ').filter(x => x !== c).join(' '); }, toggle: (c, on) => on ? e.classList.add(c) : e.classList.remove(c) }; }
  appendChild(c) { c.parentNode = this; this.children.push(c); return c; }
  set textContent(s) { this.children = []; this.text = String(s); }
  get textContent() { return (this.text || '') + this.children.map(c => c.textContent).join(''); }
  setAttribute(k, v) { this.attrs[k] = String(v); }
  getAttribute(k) { return this.attrs[k] ?? null; }
  hasAttribute(k) { return k in this.attrs; }
  removeAttribute(k) { delete this.attrs[k]; }
  matches(s) { return s === 'svg' ? this.tag === 'svg' : s.split('.').filter(Boolean).every(c => this.classList.contains(c)); }
  closest(s) { return this.matches(s) ? this : this.parentNode?.closest(s); }
  querySelectorAll(s) {
    if (s.startsWith(':scope > ')) { const parts = s.slice(9).split(' > '); let nodes = [this]; for (const p of parts) nodes = nodes.flatMap(n => n.children.filter(c => c.matches(p))); return nodes; }
    const parts = s.split(' '), last = parts.pop(), out = [];
    const walk = n => n.children.forEach(c => { if (c.matches(last) && (!parts.length || c.parentNode.closest(parts[0]))) out.push(c); walk(c); }); walk(this); return out;
  }
  querySelector(s) { return this.querySelectorAll(s)[0] || null; }
  cloneNode() { const n = new El(this.className); n.tag = this.tag; return n; }
}
const doc = { createElement: tag => { const n = new El(); n.tag = tag; return n; }, createTextNode: text => { const n = new El(); n.textContent = text; return n; } };
const add = (p, cls) => p.appendChild(new El(cls));
function fixture(toggle = true) {
  const root = new El(), wt = add(root, 'rwt'), hd = add(wt, 'wthd'); wt.setAttribute('data-g', '/wt');
  const tog = toggle ? add(hd, 'wthd-tog') : null;
  if (tog) { tog.setAttribute('data-label-exp', 'Collapse'); tog.setAttribute('data-label-col', 'Expand'); }
  const slot = add(hd, 'wt-rollup'), box = add(wt, 'rsessions');
  return { root, wt, tog, slot, box };
}
test('worktree set persists independently and marks reconcile stale toggles', () => {
  const data = {}, store = { load: k => data[k] ?? null, save: (k,v) => { data[k] = v; } }, s = rail.state(store);
  assert.equal(s.wtcol.toggle('/wt'), true); assert.equal(s.wtcol.has('/wt'), true);
  assert.equal(data['ws.dashboard.railwtcol'], '["/wt"]'); assert.deepEqual(Array.from(rail.wtCollapsed(store).list()), ['/wt']);
  const f = fixture(); rail.marks(f.root, s, '');
  assert.equal(f.wt.classList.contains('wtcol'), true); assert.equal(f.tog.getAttribute('aria-expanded'), 'false'); assert.equal(f.tog.getAttribute('title'), 'Expand'); assert.equal(f.tog.getAttribute('aria-label'), 'Expand');
  s.wtcol.toggle('/wt'); rail.marks(f.root, s, ''); assert.equal(f.wt.classList.contains('wtcol'), false); assert.equal(f.tog.getAttribute('aria-expanded'), 'true'); assert.equal(f.tog.getAttribute('title'), 'Collapse');
  const stale = fixture(false); stale.wt.className += ' wtcol wtcur'; s.wtcol.put('/wt', true); rail.marks(stale.root, s, ''); assert.equal(stale.wt.classList.contains('wtcol'), false); assert.equal(stale.wt.classList.contains('wtcur'), false);
});
test('rollup counts live parents and children, caches builds, and refreshes after refold', () => {
  const f = fixture(), a = add(f.box, 'rs cur'), kids = add(f.box, 'rkids'), b = add(kids, 'rs'), ended = add(f.box, 'rended'); add(ended, 'rs attn');
  add(a, 'hbr kidorb'); add(a, 'kap');
  rail.wtRollup(f.root); assert.equal(f.slot.children.length, 0);
  f.wt.classList.add('wtcol'); rail.wtRollup(f.root);
  assert.equal(f.slot.textContent, '2'); assert.equal(f.wt.classList.contains('wtcur'), true); assert.deepEqual(f.slot.children.map(n => n.className), ['wt-rollup-cnt','wt-rollup-run']);
  a.classList.remove('cur'); rail.wtRollup(f.root); assert.equal(f.wt.classList.contains('wtcur'), false);
  a.children[0].classList.remove('kidorb'); rail.wtRollup(f.root); assert.equal(f.slot.children[1].className, 'wt-rollup-run');
  const first = f.slot.children[0]; rail.wtRollup(f.root); assert.equal(f.slot.children[0], first);
  for (const kind of ['qbn','attn','approval']) {
    if (kind === 'qbn') add(b, 'qbn'); if (kind === 'attn') b.classList.add('attn'); if (kind === 'approval') b.setAttribute('data-ap','1');
    rail.wtRollup(f.root); assert.deepEqual(f.slot.children.map(n => n.className), ['wt-rollup-cnt','wt-rollup-dot']);
    b.children = []; b.classList.remove('attn'); b.removeAttribute('data-ap'); rail.wtRollup(f.root);
  }
  for (const [row,text] of [[a,'×3'],[b,'×12'],[add(f.box,'rs'),'unknown']]) { const sb = add(row,'sbn'); add(sb,'d-sbn-sub').textContent = text; const svg = add(sb,''); svg.tag = 'svg'; }
  rail.wtRollup(f.root); assert.deepEqual(f.slot.children.map(n => n.className), ['wt-rollup-cnt','wt-rollup-sbn']); assert.equal(f.slot.children[1].textContent,'15'); assert.equal(f.slot.children[1].children[0].tag,'svg');
  f.wt.classList.remove('wtcol'); add(kids, 'rs'); rail.wtRollup(f.root); assert.equal(f.slot.children[0].textContent,'3'); f.wt.classList.add('wtcol'); rail.wtRollup(f.root); assert.equal(f.slot.children[0].textContent,'4');
  f.wt.classList.add('wtcur'); f.wt.classList.remove('wtcol'); rail.wtRollup(f.root); assert.equal(f.wt.classList.contains('wtcur'), false);
  f.wt.classList.add('wtcol'); rail.wtRollup(f.root);
  window.wsT = key => key; window.wsTn = (key,n) => key + n; add(b,'qbn'); rail.wtRollup(f.root); assert.equal(f.slot.getAttribute('role'),'img'); assert.equal(f.slot.getAttribute('aria-label'),'js.rail.wt.hidden4'); assert.deepEqual(f.slot.children.map(n => n.className), ['wt-rollup-cnt','wt-rollup-dot','wt-rollup-sbn']);
  delete window.wsT; delete window.wsTn;
});
// The shell's pre-paint marks builds the roll-up before i18n loads; a later
// pass with unchanged rows must still fill in the localized labels.
test('rollup labels fill in once translators load after the pre-paint build', () => {
  delete window.wsT; delete window.wsTn;
  const f = fixture(), a = add(f.box, 'rs'); add(a, 'hbr');
  f.wt.classList.add('wtcol'); rail.wtRollup(f.root);
  assert.deepEqual(f.slot.children.map(n => n.className), ['wt-rollup-cnt','wt-rollup-run']);
  assert.equal(f.slot.getAttribute('aria-label'), null); assert.equal(f.slot.children[1].title, undefined);
  window.wsT = key => 'T:' + key; window.wsTn = (key,n) => 'N:' + key + n;
  rail.wtRollup(f.root);
  assert.equal(f.slot.getAttribute('role'), 'img'); assert.equal(f.slot.getAttribute('aria-label'), 'N:js.rail.wt.hidden1'); assert.equal(f.slot.getAttribute('title'), 'N:js.rail.wt.hidden1');
  assert.equal(f.slot.children[1].className, 'wt-rollup-run'); assert.equal(f.slot.children[1].title, 'T:js.rail.wt.working');
  const first = f.slot.children[0]; rail.wtRollup(f.root); assert.equal(f.slot.children[0], first);
  delete window.wsT; delete window.wsTn;
});

test('open ask rollup refreshes the count when holds change without new IDs', () => {
  const f = fixture(), row = add(f.box, 'rs'), q = add(row, 'qbn'), sub = add(q, 'd-qbn-sub');
  sub.textContent = '×12';
  const svg = add(q, ''); svg.tag = 'svg';
  f.wt.classList.add('wtcol'); rail.wtRollup(f.root);
  assert.equal(f.slot.querySelector('.wt-rollup-qbn').textContent, '×12');
  sub.textContent = '×1'; rail.wtRollup(f.root);
  assert.equal(f.slot.querySelector('.wt-rollup-qbn').textContent, '×1');
  row.children = []; rail.wtRollup(f.root);
  assert.equal(f.slot.querySelector('.wt-rollup-qbn'), null);
});

test('user exec rollup sums own .ubn counts across rows without double-counting', () => {
  const f = fixture(), parent = add(f.box, 'rs'), kids = add(f.box, 'rkids'), child = add(kids, 'rs');
  for (const [row, count] of [[parent, 2], [child, 3]]) {
    const ub = add(row, 'ubn');
    ub.setAttribute('data-userexec', String(count));
    add(ub, 'd-ubn-sub').textContent = '×' + count;
    const svg = add(ub, ''); svg.tag = 'svg';
  }
  window.wsT = (key, n) => key + ':' + n;
  f.wt.classList.add('wtcol'); rail.wtRollup(f.root);
  const badge = f.slot.querySelector('.wt-rollup-ubn');
  assert.ok(badge);
  assert.equal(badge.textContent, '×5');
  assert.equal(badge.children[0].tag, 'svg');
  assert.equal(badge.title, 'js.rail.userexec.count:5');
  assert.equal(badge.getAttribute('aria-label'), 'js.rail.userexec.count:5');
  parent.querySelector('.ubn').setAttribute('data-userexec', '1');
  rail.wtRollup(f.root);
  assert.equal(f.slot.querySelector('.wt-rollup-ubn').textContent, '×4');
  parent.children = []; child.children = [];
  rail.wtRollup(f.root);
  assert.equal(f.slot.querySelector('.wt-rollup-ubn'), null);
  delete window.wsT;
});

test('cron rollup sums own .cbn counts across rows (including count == 1 icon-only) and invalidates sig', () => {
  const f = fixture(), parent = add(f.box, 'rs'), kids = add(f.box, 'rkids'), child = add(kids, 'rs');
  const pCron = add(parent, 'cbn');
  pCron.setAttribute('data-cron', '1');
  const pSvg = add(pCron, ''); pSvg.tag = 'svg';
  const cCron = add(child, 'cbn');
  cCron.setAttribute('data-cron', '2');
  add(cCron, 'd-cbn-sub').textContent = '×2';
  const cSvg = add(cCron, ''); cSvg.tag = 'svg';
  window.wsT = (key, n) => key + ':' + n;
  f.wt.classList.add('wtcol'); rail.wtRollup(f.root);
  const badge = f.slot.querySelector('.wt-rollup-cbn');
  assert.ok(badge);
  assert.equal(badge.textContent, '×3');
  assert.equal(badge.children[0].tag, 'svg');
  assert.equal(badge.title, 'js.rail.cron.count:3');
  assert.equal(badge.getAttribute('aria-label'), 'js.rail.cron.count:3');
  const sigBefore = f.slot.getAttribute('data-sig');
  parent.querySelector('.cbn').setAttribute('data-cron', '4');
  rail.wtRollup(f.root);
  assert.notEqual(f.slot.getAttribute('data-sig'), sigBefore);
  assert.equal(f.slot.querySelector('.wt-rollup-cbn').textContent, '×6');
  parent.children = []; child.children = [];
  rail.wtRollup(f.root);
  assert.equal(f.slot.querySelector('.wt-rollup-cbn'), null);
  delete window.wsT;
});
