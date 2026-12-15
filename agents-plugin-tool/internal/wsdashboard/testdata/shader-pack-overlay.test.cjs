'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const {create} = require('../assets/dashboard-shader-pack-overlay.js');

class Node extends EventTarget {
  constructor(tag) {
    super(); this.tagName = tag.toUpperCase(); this.attrs = new Map(); this.children = [];
    this.className = ''; this.hidden = false; this.parentNode = null; this._text = '';
  }
  setAttribute(k, v) { this.attrs.set(k, String(v)); }
  getAttribute(k) { return this.attrs.has(k) ? this.attrs.get(k) : null; }
  hasAttribute(k) { return this.attrs.has(k); }
  append(...nodes) { for (const n of nodes) { n.parentNode = this; this.children.push(n); } }
  replaceChildren(...nodes) { this.children = []; this.append(...nodes); }
  remove() { if (this.parentNode) this.parentNode.children.splice(this.parentNode.children.indexOf(this), 1); this.parentNode = null; }
  set textContent(v) { this.children = []; this._text = String(v); }
  get textContent() { return this._text + this.children.map(c => c.textContent).join(''); }
  click() { if (!this.disabled) this.dispatchEvent(new Event('click')); }
  find(cls) { return this.all(cls)[0] || null; }
  all(cls) {
    const out = [];
    const walk = n => { for (const c of n.children) { if (c.className.split(' ').includes(cls)) out.push(c); walk(c); } };
    walk(this); return out;
  }
}
const doc = {createElement: tag => new Node(tag)};
const t = (key, ...args) => args.length ? key + '(' + args.join(',') + ')' : key;
const source = (rev, text) => ({id: 'reef', layer: 'dev', rev, text: {'out.glsl': text}});
const GLSL = ['precision highp float;', 'out vec4 o;', 'void main(){', '  o = vec4(oops);', '}', '// tail'].join('\n');

function overlay(extra = {}) {
  const calls = {reload: 0};
  const o = create({window: {}, document: doc, t, reload: () => { calls.reload++; if (extra.reload) extra.reload(); }, ...extra.options});
  const root = o.element, card = root.find('ws-sp-error'), banner = root.find('ws-sp-banner');
  return {o, root, card, banner, calls, button: banner.find('ws-sp-banner-reload'), note: banner.find('ws-sp-banner-text')};
}
function silence(t) {
  const seen = [];
  for (const name of ['error', 'warn']) t.mock.method(console, name, (...a) => seen.push([name, ...a]));
  return seen;
}

test('accessible structure: a labelled region outside aria-hidden, alert summary, status banner, keyboard-scrollable list', () => {
  const h = overlay();
  assert.equal(h.root.getAttribute('aria-hidden'), null);
  assert.equal(h.root.getAttribute('role'), 'region');
  assert.equal(h.root.getAttribute('aria-label'), 'js.shader_pack.overlay.region');
  assert.equal(h.root.find('ws-sp-error-summary').getAttribute('role'), 'alert');
  assert.equal(h.note.getAttribute('role'), 'status');
  assert.equal(h.root.find('ws-sp-error-list').tabIndex, 0);
  assert.equal(h.button.type, 'button');
  assert.equal(h.root.hidden, true, 'nothing to show keeps the dock hidden');
});

test('dev engine errors list file:line with a two-line excerpt of the attempted source', t => {
  const seen = silence(t), h = overlay();
  h.o.track({id: 'reef', layer: 'dev', rev: 'r1'});
  h.o.source(source('r1', GLSL));
  h.o.event({type: 'error', id: 'reef', layer: 'dev', rev: 'r1', issues: [
    {file: 'out.glsl', line: 4, pass: 'main', code: 'compile', message: "'oops' : undeclared identifier"},
    {code: 'validation', message: 'manifest note'},
  ]});
  assert.equal(h.root.hidden, false); assert.equal(h.card.hidden, false);
  assert.equal(h.root.find('ws-sp-error-summary').textContent, 'js.shader_pack.overlay.error_summary(reef,2)');
  const items = h.root.all('ws-sp-issue');
  assert.equal(items.length, 2);
  assert.equal(items[0].find('ws-sp-issue-at').textContent, 'out.glsl:4');
  assert.equal(items[0].find('ws-sp-issue-msg').textContent, "'oops' : undeclared identifier");
  const lines = items[0].all('ws-sp-line');
  assert.deepEqual(lines.map(l => l.find('ws-sp-gutter').textContent), ['2', '3', '4', '5', '6']);
  assert.deepEqual(lines.map(l => l.hasAttribute('data-error-line')), [false, false, true, false, false]);
  assert.ok(lines[2].className.includes('is-error'));
  assert.equal(lines[2].find('ws-sp-code').textContent, '  o = vec4(oops);');
  assert.equal(lines[0].find('ws-sp-gutter').getAttribute('aria-hidden'), 'true');
  assert.equal(items[0].find('ws-sp-excerpt').getAttribute('aria-label'), 'js.shader_pack.overlay.excerpt(out.glsl,4)');
  assert.equal(items[1].find('ws-sp-issue-at'), null, 'issues without a file show only the message');
  assert.equal(items[1].find('ws-sp-excerpt'), null);
  assert.deepEqual(seen, []);
});

test('excerpts clamp at file edges and are omitted when the attempted source does not match', () => {
  const h = overlay();
  h.o.track({id: 'reef', layer: 'dev', rev: 'r1'});
  h.o.source(source('r1', GLSL));
  h.o.event({type: 'error', id: 'reef', layer: 'dev', rev: 'r1', issues: [{file: 'out.glsl', line: 1, code: 'compile', message: 'first'}]});
  assert.deepEqual(h.root.all('ws-sp-gutter').map(g => g.textContent), ['1', '2', '3']);
  h.o.source(source('r2', GLSL));
  h.o.event({type: 'error', id: 'reef', layer: 'dev', rev: 'r3', issues: [{file: 'out.glsl', line: 2, code: 'compile', message: 'stale'}]});
  assert.equal(h.root.all('ws-sp-issue').length, 1, 'a new revision replaces the previous revision issues');
  assert.equal(h.root.find('ws-sp-excerpt'), null, 'revision mismatch shows no excerpt');
  h.o.source(source('r4', GLSL));
  h.o.event({type: 'error', id: 'reef', layer: 'dev', rev: 'r4', issues: [{file: 'other.glsl', line: 2, code: 'compile', message: 'missing'}, {file: 'out.glsl', line: 99, code: 'compile', message: 'past end'}]});
  assert.equal(h.root.find('ws-sp-excerpt'), null, 'unknown file or out-of-range line shows no excerpt');
  h.o.source(source('r5', GLSL + '\n'));
  h.o.event({type: 'error', id: 'reef', layer: 'dev', rev: 'r5', issues: [{file: 'out.glsl', line: 6, code: 'compile', message: 'last'}]});
  assert.deepEqual(h.root.all('ws-sp-gutter').map(g => g.textContent), ['4', '5', '6'], 'a final newline adds no phantom line');
});

test('feed errors accumulate without duplicates; thrown load errors join them; committed clears', () => {
  const h = overlay();
  h.o.track({id: 'reef', layer: 'dev', rev: 'r1'});
  h.o.event({type: 'error', event: {id: 'reef', file: 'a.glsl', message: 'too large'}});
  h.o.event({type: 'error', event: {id: 'reef', file: 'a.glsl', message: 'too large'}});
  h.o.event({type: 'error', event: {id: 'reef', file: 'pack.json', message: 'bad json'}});
  h.o.event({type: 'error', event: {id: 'other', message: 'not ours'}});
  h.o.event(new Error('network down'));
  assert.deepEqual(h.root.all('ws-sp-issue-msg').map(m => m.textContent), ['too large', 'bad json', 'network down']);
  assert.equal(h.root.all('ws-sp-issue-at')[0].textContent, 'a.glsl');
  h.o.event({type: 'committed', id: 'reef', layer: 'dev', rev: 'r2'});
  assert.equal(h.card.hidden, true); assert.equal(h.root.hidden, true);
  assert.equal(h.root.all('ws-sp-issue').length, 0);
});

test('only dev packs show errors; a pack change, clear and unmount drop them', () => {
  const h = overlay();
  h.o.track({id: 'reef', layer: 'official', rev: 'r1'});
  h.o.event({type: 'error', id: 'reef', layer: 'official', rev: 'r1', issues: [{code: 'compile', message: 'x'}]});
  h.o.event({type: 'error', event: {id: 'reef', message: 'y'}});
  h.o.event(new Error('z'));
  assert.equal(h.root.hidden, true, 'official and user packs never show the GLSL overlay');
  h.o.track({id: 'reef', layer: 'dev', rev: 'r1'});
  h.o.event({type: 'error', id: 'reef', layer: 'dev', rev: 'r1', issues: [{code: 'compile', message: 'x'}]});
  assert.equal(h.card.hidden, false);
  h.o.track({id: 'reef', layer: 'dev', rev: 'r2'});
  assert.equal(h.card.hidden, false, 'a reload keeps the error until that revision commits');
  h.o.track({id: 'lagoon', layer: 'dev', rev: 'r1'});
  assert.equal(h.card.hidden, true, 'a different pack drops the previous errors');
  h.o.event({type: 'error', id: 'lagoon', layer: 'dev', rev: 'r1', issues: [{code: 'compile', message: 'x'}]});
  h.o.clear();
  assert.equal(h.root.hidden, true);
  h.o.track({id: 'lagoon', layer: 'dev', rev: 'r1'});
  h.o.event({type: 'error', id: 'lagoon', layer: 'dev', rev: 'r1', issues: [{code: 'compile', message: 'x'}]});
  const parent = new Node('div'); parent.append(h.root);
  h.o.dispose();
  assert.equal(parent.children.length, 0, 'dispose removes the dock');
  h.o.event({type: 'quarantine', id: 'lagoon', layer: 'dev', rev: 'r1', reason: 'slow-frames'});
  assert.equal(h.root.hidden, true, 'a disposed overlay ignores late events');
});

test('Hide dismisses the error card until the next new issue', () => {
  const h = overlay();
  h.o.track({id: 'reef', layer: 'dev', rev: 'r1'});
  h.o.event({type: 'error', id: 'reef', layer: 'dev', rev: 'r1', issues: [{code: 'compile', message: 'x'}]});
  h.root.find('ws-sp-error-hide').click();
  assert.equal(h.card.hidden, true); assert.equal(h.root.hidden, true);
  h.o.event({type: 'error', id: 'reef', layer: 'dev', rev: 'r1', issues: [{code: 'compile', message: 'x'}]});
  assert.equal(h.card.hidden, true, 'a repeated issue stays dismissed');
  h.o.event({type: 'error', id: 'reef', layer: 'dev', rev: 'r2', issues: [{code: 'compile', message: 'y'}]});
  assert.equal(h.card.hidden, false);
});

test('the quarantine banner appears on every layer; one click reloads; commit hides, error re-enables', t => {
  const seen = silence(t);
  for (const layer of ['official', 'user', 'dev']) {
    const h = overlay();
    h.o.track({id: 'reef', layer, rev: 'r1'});
    h.o.event({type: 'quarantine', id: 'reef', layer, rev: 'r1', reason: 'context-loss'});
    assert.equal(h.banner.hidden, false, layer); assert.equal(h.root.hidden, false);
    assert.equal(h.card.hidden, true, 'the banner alone does not open the error card');
    assert.equal(h.note.textContent, 'js.shader_pack.overlay.quarantine_context');
    h.button.click(); h.button.click();
    assert.equal(h.calls.reload, 1, 'busy ignores repeated clicks');
    assert.equal(h.button.disabled, true); assert.equal(h.button.getAttribute('aria-busy'), 'true');
    assert.equal(h.note.textContent, 'js.shader_pack.overlay.reloading');
    h.o.event({type: 'error', id: 'reef', layer, rev: 'r1', issues: [{code: 'compile', message: 'still broken'}]});
    assert.equal(h.banner.hidden, false); assert.equal(h.button.disabled, false);
    assert.equal(h.card.hidden, layer !== 'dev', 'a failed rebuild opens the error card only for dev packs');
    h.button.click(); assert.equal(h.calls.reload, 2);
    h.o.event({type: 'committed', id: 'reef', layer, rev: 'r1'});
    assert.equal(h.banner.hidden, true); assert.equal(h.root.hidden, true);
  }
  const slow = overlay();
  slow.o.track({id: 'reef', layer: 'official', rev: 'r1'});
  slow.o.event({type: 'quarantine', id: 'reef', layer: 'official', rev: 'r1', reason: 'slow-frames'});
  assert.equal(slow.note.textContent, 'js.shader_pack.overlay.quarantine_slow');
  assert.deepEqual(seen, []);
});

test('synchronous reloads settle inside the click; a throwing reload re-enables the button', () => {
  let h;
  h = overlay({reload: () => h.o.event({type: 'committed', id: 'reef', layer: 'user', rev: 'r1'})});
  h.o.track({id: 'reef', layer: 'user', rev: 'r1'});
  h.o.event({type: 'quarantine', id: 'reef', layer: 'user', rev: 'r1', reason: 'slow-frames'});
  h.button.click();
  assert.equal(h.banner.hidden, true);
  const broken = overlay({reload: () => { throw new Error('gone'); }});
  broken.o.track({id: 'reef', layer: 'user', rev: 'r1'});
  broken.o.event({type: 'quarantine', id: 'reef', layer: 'user', rev: 'r1', reason: 'slow-frames'});
  broken.button.click();
  assert.equal(broken.button.disabled, false); assert.equal(broken.banner.hidden, false);
});

test('the banner survives commits and pack changes while the host still reports quarantine', () => {
  let quarantined = true;
  const h = overlay({options: {quarantined: () => quarantined}});
  h.o.track({id: 'reef', layer: 'dev', rev: 'r1'});
  h.o.event({type: 'quarantine', id: 'reef', layer: 'dev', rev: 'r1', reason: 'slow-frames'});
  h.o.event({type: 'committed', id: 'reef', layer: 'dev', rev: 'r2'});
  assert.equal(h.banner.hidden, false, 'a revision committed under quarantine keeps the banner');
  h.o.track({id: 'lagoon', layer: 'official', rev: 'r1'});
  assert.equal(h.banner.hidden, false, 'a pack change under quarantine keeps the banner');
  quarantined = false;
  h.o.event({type: 'committed', id: 'lagoon', layer: 'official', rev: 'r1'});
  assert.equal(h.banner.hidden, true);
  h.o.event({type: 'quarantine', id: 'lagoon', layer: 'official', rev: 'r1', reason: 'slow-frames'});
  h.o.track(null);
  assert.equal(h.root.hidden, true, 'unmounting the pack hides the banner when the host is drawing');
});

test('events for another pack and quality events are ignored; re-tracking the same identity is a no-op', () => {
  const h = overlay();
  h.o.track({id: 'reef', layer: 'dev', rev: 'r1'});
  h.o.event({type: 'quarantine', id: 'lagoon', layer: 'dev', rev: 'r1', reason: 'slow-frames'});
  h.o.event({type: 'quality', level: 'low'});
  assert.equal(h.root.hidden, true);
  h.o.event({type: 'error', id: 'reef', layer: 'dev', rev: 'r1', issues: [{code: 'compile', message: 'x'}]});
  const list = h.root.find('ws-sp-error-list'), before = list.children[0];
  h.o.track({id: 'reef', layer: 'dev', rev: 'r1'});
  assert.equal(list.children[0], before, 'an unchanged identity does not re-render');
});

test('reload-no-source clears busy and hides the quarantine banner after pack removal even while quarantined() stays true', () => {
  let quarantined = true;
  const h = overlay({options: {quarantined: () => quarantined}});
  h.o.track({id: 'reef', layer: 'official', rev: 'r1'});
  h.o.event({type: 'quarantine', id: 'reef', layer: 'official', rev: 'r1', reason: 'slow-frames'});
  assert.equal(h.banner.hidden, false);
  assert.equal(h.root.hidden, false);

  h.o.track(null);
  assert.equal(h.banner.hidden, false, 'null stats keep the banner visible until Reload resolves');
  h.button.click();
  assert.equal(h.calls.reload, 1);
  assert.equal(h.button.disabled, true);
  assert.equal(h.button.getAttribute('aria-busy'), 'true');
  assert.equal(h.note.textContent, 'js.shader_pack.overlay.reloading');

  h.o.event({type: 'reload-no-source'});
  assert.equal(h.banner.hidden, true);
  assert.equal(h.root.hidden, true);
  assert.equal(h.button.disabled, false);
  assert.equal(h.button.getAttribute('aria-busy'), 'false');
  assert.deepEqual(h.o.state(), {tracked: null, issues: 0, errorVisible: false, banner: null, busy: false});

  h.o.event({type: 'reload-no-source'});
  h.o.track(null);
  assert.equal(h.banner.hidden, true);
  assert.equal(h.root.hidden, true);
  assert.equal(h.button.disabled, false);

  quarantined = false;
  h.o.track({id: 'reef', layer: 'official', rev: 'r1'});
  h.o.event({type: 'committed', id: 'reef', layer: 'official', rev: 'r1'});
  assert.equal(h.banner.hidden, true);
  assert.equal(h.root.hidden, true);
  h.o.event({type: 'quarantine', id: 'reef', layer: 'official', rev: 'r1', reason: 'context-loss'});
  h.button.click();
  assert.equal(h.calls.reload, 2);
});

test('reload-no-source settles synchronously inside click and does not synthesize a commit over dev errors', () => {
  let h;
  h = overlay({
    options: {quarantined: () => true},
    reload: () => h.o.event({type: 'reload-no-source'}),
  });
  h.o.track({id: 'reef', layer: 'dev', rev: 'r1'});
  h.o.event({type: 'error', id: 'reef', layer: 'dev', rev: 'r1', issues: [{code: 'compile', message: 'broken'}]});
  h.o.event({type: 'quarantine', id: 'reef', layer: 'dev', rev: 'r1', reason: 'slow-frames'});
  h.button.click();
  assert.equal(h.calls.reload, 1);
  assert.equal(h.banner.hidden, true);
  assert.equal(h.button.disabled, false);
  assert.equal(h.button.getAttribute('aria-busy'), 'false');
  assert.equal(h.card.hidden, false, 'reload-no-source must not clear dev issues like a commit');
  assert.equal(h.root.hidden, false);
  assert.deepEqual(h.o.state(), {tracked: {id: 'reef', layer: 'dev', rev: 'r1'}, issues: 1, errorVisible: true, banner: null, busy: false});
});
