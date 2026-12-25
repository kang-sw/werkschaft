// Run locally: node agents-plugin-tool/internal/wsdashboard/testdata/auto-permission-controls.test.cjs
// Native Auto in the common permission selector and the folded child
// escalation card, against the production sources on the small DOM of
// permission-controls-fixture.cjs. Checks: Auto is offered only by a daemon
// that advertises approval_capabilities, enabled only where the harness
// classifies natively (a disabled Auto carries the localized reason), a new
// Claude lead starts on Auto and sends workdir-write plus native_auto, a
// legacy auto-mode lead shows Auto and a plain level opts out, a companion
// lead never offers it, and a folded card counts down from deadline_at,
// forwards the nonce, and settles with no live button on 403, 409 or expiry.
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');
const { region, sessMaker, gone, connected, supHarness, tierPicker, rail, Node, shown, byCls, plain, LEVELS, choices, installBridge } = require('./permission-controls-fixture.cjs');
const { installModelPicker } = require('./model-picker-fixture.cjs');
class FakeInputElement { static [Symbol.hasInstance](obj) { return !!obj && obj.tagName === 'INPUT'; } }

function world() {
  const fetches = [], posts = [], events = [];
  const body = new Node('body');
  const doc = { body, activeElement: null, hidden: false, documentElement: new Node('html') };
  body.ownerDocument = doc;
  doc.documentElement.ownerDocument = doc;
  doc.createElement = tag => { const n = new Node(tag); n.ownerDocument = doc; return n; };
  const read = fn => { fn(); return { queued: false, cancel() {} }; };
  const scheduler = { version: 1, readPhase: read, writePhase: read, cancelOwner() {}, phase: () => '', pending: () => ({ reads: 0, writes: 0, postReads: 0, trailingWrites: 0 }), flush() {} };
  const makeResponse = (status, data) => {
    const text = JSON.stringify(data === undefined ? {} : data);
    return { ok: status >= 200 && status < 300, status, async text() { return text; }, async json() { return text ? JSON.parse(text) : null; } };
  };
  const fetchImpl = url => Promise.resolve(String(url) === '/api/ext/chat/plugins' ? makeResponse(200, { plugins: [] }) : makeResponse(404, {}));
  const win = { document: doc, parent: null, innerWidth: 1024, innerHeight: 768, addEventListener() {}, removeEventListener() {}, fetch: fetchImpl, wsLayoutScheduler: scheduler, wsReadPhase: read, wsWritePhase: read };
  win.window = win; win.parent = win; doc.defaultView = win;
  const ctx = {
    doc, document: doc,
    mk: (tag, cls, text) => { const n = new Node(tag, cls, text); n.ownerDocument = doc; return n; },
    wsT: (k, ...a) => a.length ? k + '(' + a.join(',') + ')' : k,
    wsTn: (k, n) => k + '#' + n,
    rpPop: () => { const n = new Node('div', 'rpop'); n.ownerDocument = doc; n.hidden = true; return n; },
    rpBtn: (cls, text) => { const n = new Node('button', cls, text); n.ownerDocument = doc; return n; },
    rpId: (() => { let i = 0; return () => 'id' + ++i; })(),
    gIcon: () => { const n = new Node('svg', 'i'); n.ownerDocument = doc; return n; },
    luIcon: () => { const n = new Node('svg', 'i'); n.ownerDocument = doc; return n; },
    supChoices: null,
    tkFetch: (route, opt, done) => fetches.push({ route, done }),
    railPost: (route, b, done, timeout) => posts.push({ route, body: plain(b), done, timeout }),
    localStorage: { getItem: () => null, setItem() {} },
    window: win, Date: { now: () => 1 }, Node, Element: Node, AbortController: globalThis.AbortController, AbortSignal: globalThis.AbortSignal,
    structuredClone: globalThis.structuredClone, fetch: fetchImpl, wsReadPhase: read, wsWritePhase: read, wsLayoutScheduler: scheduler,
    railOpen() {}, railPopPlace() {}, notifAsk() {}, saveDraft() {}, go: href => events.push(['go', href]),
    toast: t => events.push(['toast', t]), railPopClose() { events.push('close'); },
    pageHidden: () => doc.hidden,
    archErr: (a, st, s) => s, leadDraw() {}, leadFetch() {}, hostedPage: false, handedPage: false,
    rid: 'viewed', lead: { st: null }, rp: { P: null }, q: () => [], sseOn: false,
    railArchiveTarget: (id, st) => { const child = !!(st && st.is_child); return { dm: { rid: id, section: st && st.hidden ? 'arch' : 'active', hosted: !!(st && st.lead), child }, name: (st && (st.label || st.id)) || id, child, reason: child ? 'js.rail.archive.child' : '', busy: false }; },
    stopNeedsHold: new Set(), railMarks() {}
  };
  ctx.rpLive = (p, gen) => p.live !== false && p.gen === gen;
  vm.createContext(ctx);
  installModelPicker(ctx, { classes: { Node: Node, Element: Node, HTMLInputElement: FakeInputElement } });
  vm.runInContext(rail, ctx);
  ctx.WsRail = ctx.window.WsRail;
  installBridge(ctx);
  vm.runInContext(supHarness + tierPicker + region[0] + sessMaker[0] + gone[0] + connected[0], ctx);
  return { ctx, fetches, posts, events,
    choices(c) { const f = fetches.shift(); assert.equal(f.route, '/support/choices'); f.done(200, plain(c)); } };
}
// autoChoices is a daemon that advertises approval capabilities: Claude
// classifies natively, Codex and Pi do not.
function autoChoices() {
  const c = choices(LEVELS, LEVELS, { approval_capabilities: { native_classification: true, pending_approval: true } });
  c.harnesses[1].approval_capabilities = {};
  c.harnesses[2].approval_capabilities = { pending_approval: true };
  return c;
}
const levelsOf = seg => seg.children.map(n => n.getAttribute('data-level'));
const checkedOf = seg => seg.children.filter(n => n.attrs['aria-checked'] === 'true').map(n => n.getAttribute('data-level'));
const btnOf = (seg, l) => seg.children.find(n => n.getAttribute('data-level') === l);

function creation(w, c) {
  const p = w.ctx.rpLeadMake();
  p.open('/repo', 'repo', new Node('button'));
  p.el.hidden = false;
  w.choices(c);
  const seg = byCls(p.el, 'pmseg');
  return { p, seg, fine: byCls(p.el, 'pmfine'), map: byCls(p.el, 'pmmap'), start: byCls(p.el, 'ns-cta'),
    level(l) { seg.fire('click', { target: btnOf(seg, l) }); },
    harness(k) { const g = p.el.find(n => n.attrs['aria-label'] === 'js.sup.harness'); g.fire('click', { target: g.find(n => n.attrs['data-harness'] === k) }); } };
}

// 1. A new Claude lead starts on Auto, says the allow rules still apply,
// and Start sends workdir-write with the native_auto strategy after a fresh
// support read, never a native permission_mode.
{
  const w = world(), f = creation(w, autoChoices());
  assert.deepEqual(levelsOf(f.seg), ['', 'read-only', 'workdir-write', 'auto', 'full']);
  assert.deepEqual(checkedOf(f.seg), ['auto'], 'new Claude lead pre-selects Auto');
  assert.equal(btnOf(f.seg, 'auto').disabled, false);
  assert.equal(btnOf(f.seg, 'auto').title, 'js.perm.what.auto');
  assert.equal(f.fine.textContent, 'js.perm.what.auto', 'help text names the allow rules');
  assert.deepEqual(f.map.children.map(n => n.tag + ':' + n.textContent), ['span:→', 'code:auto']);
  f.start.click();
  assert.equal(w.posts.length, 0, 'nothing is sent before the fresh support read');
  w.choices(autoChoices());
  assert.equal(w.posts.length, 1);
  assert.equal(w.posts[0].route, '/agents/leads/permission');
  assert.deepEqual(w.posts[0].body, { root: '/repo', harness: 'claude', plugin_isolation: 'default', permission_level: 'workdir-write', conv_history_access: false, whiteboard_first: true, approval_strategy: 'native_auto' });
}
// 2. Picking plain workdir-write instead sends no strategy (manual).
{
  const w = world(), f = creation(w, autoChoices());
  f.level('workdir-write');
  assert.deepEqual(checkedOf(f.seg), ['workdir-write']);
  assert.equal(f.fine.textContent, 'js.perm.fine.intent');
  f.start.click();
  w.choices(autoChoices());
  assert.deepEqual(w.posts[0].body, { root: '/repo', harness: 'claude', plugin_isolation: 'default', permission_level: 'workdir-write', conv_history_access: false, whiteboard_first: true });
}
// 3. Codex advertises no native classifier: Auto shows disabled with the
// localized reason and nothing is pre-selected.
{
  const w = world(), f = creation(w, autoChoices());
  f.harness('codex');
  assert.deepEqual(levelsOf(f.seg), ['', 'read-only', 'workdir-write', 'auto', 'full']);
  assert.equal(btnOf(f.seg, 'auto').disabled, true);
  assert.equal(btnOf(f.seg, 'auto').title, 'js.perm.auto.unsupported');
  assert.deepEqual(checkedOf(f.seg), [''], 'no Auto pre-selection without native classification');
  f.level('auto');
  assert.deepEqual(checkedOf(f.seg), [''], 'a disabled Auto cannot be picked');
}
// 4. An older daemon without approval_capabilities offers no Auto at all.
{
  const w = world(), f = creation(w, choices());
  assert.deepEqual(levelsOf(f.seg), ['', 'read-only', 'workdir-write', 'full']);
  assert.deepEqual(checkedOf(f.seg), ['']);
}

function menu(w, st, c) {
  const p = w.ctx.rpSessMake(true);
  w.ctx.rp.P = { sess: p };
  p.open('s1');
  const ch = w.fetches.find(x => x.route === '/support/choices');
  w.fetches.splice(w.fetches.indexOf(ch), 1);
  ch.done(200, plain(c));
  const sf = w.fetches.find(x => x.route === '/agents/s1');
  w.fetches.splice(w.fetches.indexOf(sf), 1);
  sf.done(200, st);
  const seg = byCls(p.el, 'pmseg');
  return { p, seg, state: byCls(p.el, 'pmstate'), level(l) { seg.fire('click', { target: btnOf(seg, l) }); } };
}
const base = { id: 's1', lead: true, backend: 'claude', can_control: true, status: 'idle', model: 'opus', effort: 'high' };
// 5. A legacy auto-mode Claude lead shows Auto, not a derived level, and a
// plain workdir-write opts out: the request carries no strategy.
{
  const w = world(), st = { ...base, permission_mode: 'auto', active_mode: 'auto', process: true, permission_level: 'workdir-write', permission_source: 'legacy-derived', permission_enforcement: 'advisory', approval_strategy_effective: 'native_auto' };
  const m = menu(w, st, autoChoices());
  assert.deepEqual(levelsOf(m.seg), ['read-only', 'workdir-write', 'auto', 'full']);
  assert.deepEqual(checkedOf(m.seg), ['auto']);
  assert.equal(m.seg.all(n => n.cls.includes('derived')).length, 0, 'Auto is not tagged derived');
  assert.equal(m.state.children[1].children[0].textContent, 'js.perm.level.auto');
  m.level('auto');
  assert.equal(w.fetches.filter(x => x.route === '/support/choices').length, 0, 'the current choice sends nothing');
  m.level('workdir-write');
  w.choices(autoChoices());
  assert.equal(w.posts[0].route, '/agents/s1/settings/permission');
  assert.deepEqual(w.posts[0].body, { permission_level: 'workdir-write' }, 'plain workdir-write opts out of Auto');
}
// 6. An explicit manual lead switches to Auto with the strategy.
{
  const w = world(), m = menu(w, { ...base, permission_mode: 'acceptEdits', permission_level: 'workdir-write', permission_source: 'explicit', approval_strategy_effective: 'manual' }, autoChoices());
  assert.deepEqual(checkedOf(m.seg), ['workdir-write']);
  m.level('auto');
  w.choices(autoChoices());
  assert.deepEqual(w.posts[0].body, { permission_level: 'workdir-write', approval_strategy: 'native_auto' });
}
// 7. Codex leads see Auto disabled; companion leads never see it.
{
  const m = menu(world(), { ...base, backend: 'codex', permission_level: 'workdir-write', permission_source: 'explicit' }, autoChoices());
  assert.equal(btnOf(m.seg, 'auto').disabled, true);
  assert.equal(btnOf(m.seg, 'auto').title, 'js.perm.auto.unsupported');
  const c = menu(world(), { ...base, companion_role: 'director', permission_level: 'workdir-write', permission_source: 'explicit' }, autoChoices());
  assert.deepEqual(levelsOf(c.seg), ['read-only', 'workdir-write', 'full']);
}

// The folded escalation card: dashboard-approval-fold.js plus apCard.
const leads = readAssetSource('wsdashboard', 'dashboard-leads.js');
const apCardSrc = leads.slice(leads.indexOf('  function apCard('), leads.indexOf('  // leadDraw shows'));
assert(apCardSrc.length > 100, 'production apCard exists');
const foldSrc = readAssetSource('wsdashboard', 'dashboard-approval-fold.js');
function card(a, now) {
  const posts = [], timers = [], calls = { fetch: 0, answered: 0 };
  const clock = { now };
  const ctx = {
    mk: (tag, cls, text) => new Node(tag, cls, text),
    wsT: (k, ...x) => x.length ? k + '(' + x.join(',') + ')' : k,
    rpBtn: cls => new Node('button', cls), gIcon: () => new Node('svg', 'i'),
    WsRail: { approvalText: v => v ? JSON.stringify(v) : '' }, apMetadata() {}, toolLabel: n => n,
    railPost: (route, b, done) => posts.push({ route, body: plain(b), done }),
    leadErr: (st, s) => s || 'HTTP ' + st, leadFetch() { calls.fetch++; }, leadEpoch: 0, notifAsk() {}, pinned: () => false,
    apAnswered() { calls.answered++; }, leadDraw() {}, lead: { st: null }, rid: 'root',
    setInterval: f => { timers.push({ f, live: true }); return timers.length; },
    clearInterval: id => { if (timers[id - 1]) timers[id - 1].live = false; },
    Date: { now: () => clock.now }, Number, String, Math
  };
  vm.createContext(ctx);
  vm.runInContext(foldSrc + apCardSrc + '\nthis.apCard = apCard;', ctx);
  const C = ctx.apCard(a, true);
  const btn = cls => C.el.find(n => n.tag === 'button' && n.cls === cls);
  return { C, posts, timers, calls, clock, allow: btn('btn allow'), deny: btn('btn deny'),
    clockEl: byCls(C.el, 'd-apclock'), stateEl: byCls(C.el, 'd-apstate') };
}
const folded = { id: 'req1', tool: 'mcp__ws__exec_shell', input: { cmd: 'npm publish' }, started_at: 1000, deadline_at: 91000, escalation_kind: 'pending_operation', source_conv_id: 'child-1', source_label: 'worker-a', decision_reason_type: 'classifier', decision_reason: 'Publishing is outside the task', nonce: '0123456789abcdef0123456789abcdef' };
// 8. Provenance, reason, the single-operation note and a tabular countdown;
// Allow forwards the nonce; 409 settles the card with no live button.
{
  const k = card(folded, 1000);
  assert.equal(k.C.el.getAttribute('data-fold'), '1');
  assert.equal(byCls(k.C.el, 'd-apfrom').textContent, 'js.ap.fold.from(worker-a)');
  assert.equal(byCls(k.C.el, 'd-apfrom').title, 'child-1');
  assert.equal(byCls(k.C.el, 'd-apwhy').textContent, 'classifierjs.ap.fold.reason(Publishing is outside the task)');
  assert.equal(byCls(k.C.el, 'd-apone').textContent, 'js.ap.fold.once');
  assert.equal(k.clockEl.textContent, '1:30');
  assert.equal(k.clockEl.getAttribute('role'), 'timer');
  assert.equal(k.timers.length, 1);
  k.clock.now = 31500;
  k.timers[0].f();
  assert.equal(k.clockEl.textContent, '1:00');
  k.allow.click();
  assert.deepEqual(k.posts[0], { route: '/agents/root/approvals/req1', body: { behavior: 'allow', nonce: folded.nonce }, done: k.posts[0].done });
  k.posts[0].done(409, {}, 'expired');
  assert.equal(k.C.el.getAttribute('data-settled'), '1');
  assert.equal(k.stateEl.textContent, 'js.ap.fold.late');
  assert.equal(shown(k.stateEl), true);
  assert.equal(k.allow.disabled, true);
  assert.equal(k.deny.disabled, true);
  assert.equal(k.calls.fetch, 1);
  assert.equal(k.calls.answered, 0, 'a refused answer is never recorded as answered');
  assert.equal(k.timers[0].live, false, 'the countdown stops when the card settles');
  k.allow.click();
  assert.equal(k.posts.length, 1, 'a settled card sends nothing');
}
// 9. 403 (wrong nonce or root) settles with its own message.
{
  const k = card(folded, 1000);
  k.deny.click();
  k.C.el.find(n => n.tag === 'button' && n.cls === 'btn go deny').click();
  assert.equal(k.posts[0].body.nonce, folded.nonce);
  assert.equal(k.posts[0].body.behavior, 'deny');
  k.posts[0].done(403, {}, 'forbidden');
  assert.equal(k.stateEl.textContent, 'js.ap.fold.refused');
  assert.equal(k.allow.disabled, true);
}
// 10. The deadline passing disables the answer; stop clears the timer.
{
  const k = card(folded, 1000);
  k.clock.now = 91000;
  k.timers[0].f();
  assert.equal(k.clockEl.textContent, '0:00');
  assert.equal(k.stateEl.textContent, 'js.ap.fold.expired');
  assert.equal(k.allow.disabled, true);
  k.allow.click();
  assert.equal(k.posts.length, 0);
  const late = card(folded, 95000);
  assert.equal(late.allow.disabled, true, 'a card drawn after its deadline starts disabled');
  assert.equal(late.timers.length, 0);
  const live = card(folded, 1000);
  live.C.fold.stop();
  assert.equal(live.timers[0].live, false);
}
// 11. An ordinary request is not folded and sends no nonce.
{
  const k = card({ id: 'req2', tool: 'Bash', input: { command: 'ls' } }, 1000);
  assert.equal(k.C.fold, null);
  assert.equal(byCls(k.C.el, 'd-apclock'), undefined);
  k.allow.click();
  assert.deepEqual(k.posts[0].body, { behavior: 'allow' });
  k.posts[0].done(409, {}, '');
  assert.equal(k.allow.disabled, false, 'ordinary cards keep their existing 409 path');
}
// 12. The daemon's directory grant card: localized copy, the target child and
// every directory in full, as text; any other card keeps the daemon's text.
{
  const rlo = String.fromCodePoint(0x202e), nul = String.fromCodePoint(0), nl = String.fromCodePoint(10), ls = String.fromCodePoint(0x2028), lrm = String.fromCodePoint(0x200e), isolate = String.fromCodePoint(0x2069);
  const grant = (over = {}, input = {}) => ({ id: 'grant-0a1f', tool: 'ws/agent.grant', description: 'daemon prose', input: { child: 'worker-1', directories: ['/ext/a', '/ext/b'], ...input }, ...over });
  const bodyOf = k => byCls(k.C.el, 'apb');
  const long = '/very/long/' + 'segment/'.repeat(60) + 'leaf';

  // Valid card: scoped copy, child, untruncated list; the daemon's own
  // description and the capped JSON preview are replaced.
  {
    const k = card(grant({}, { directories: ['/ext/a', long] }), 1000);
    const text = bodyOf(k).textContent;
    assert(text.includes('js.ap.grant.ask(worker-1)'), 'names the target child');
    assert(text.includes('js.ap.grant.reach') && text.includes('js.ap.grant.lasts'));
    assert.equal(text.includes('daemon prose'), false, 'localized copy replaces the daemon text');
    assert.equal(bodyOf(k).querySelectorAll('pre').length, 0, 'no capped JSON preview');
    assert.deepEqual(byCls(bodyOf(k), 'grant-paths').children.map(li => li.textContent), ['/ext/a', long], 'every directory, untruncated, one per line');
    k.allow.click();
    assert.deepEqual(k.posts[0].body, { behavior: 'allow' }, 'the grant card answers like any approval');
    assert.equal(k.posts[0].route, '/agents/root/approvals/grant-0a1f');
  }
  // Unusual characters: control and bidi characters are escaped, markup is text.
  {
    const dirs = ['/a' + nl + '/b', '/c' + rlo + 'gpj', '/d' + nul, '/e' + ls + lrm + isolate, '<b onclick=x>'];
    const k = card(grant({}, { child: 'kid' + rlo + nl + 'x', directories: dirs }), 1000);
    const text = bodyOf(k).textContent;
    for (const ch of [rlo, nl, nul, ls, lrm, isolate]) assert.equal(text.includes(ch), false, 'raw U+' + ch.codePointAt(0).toString(16) + ' is escaped');
    assert(text.includes('js.ap.grant.ask(kid\\u202e\\u000ax)'), 'the child is escaped too');
    assert.deepEqual(byCls(bodyOf(k), 'grant-paths').children.map(li => li.textContent), ['/a\\u000a/b', '/c\\u202egpj', '/d\\u0000', '/e\\u2028\\u200e\\u2069', '<b onclick=x>']);
    assert.equal(bodyOf(k).all(n => n.tag === 'b').length, 0, 'markup stays text');
  }
  // Malformed or look-alike cards fall back to the daemon's own rendering, so
  // a harness tool call can never pose as a grant.
  const imposters = [
    ['wrong tool', grant({ tool: 'Bash' })],
    ['wrong id prefix', grant({ id: 'req-0a1f' })],
    ['non-hex id', grant({ id: 'grant-xyz' })],
    ['bare id', grant({ id: 'grant-' })],
    ['id suffix junk', grant({ id: 'grant-0a1f\n' })],
    ['child fold agent_id', grant({ agent_id: 'c1' })],
    ['child fold nonce', grant({ nonce: 'n' })],
    ['no input', grant({ input: undefined })],
    ['array input', grant({ input: ['x'] })],
    ['missing child', grant({}, { child: undefined })],
    ['empty child', grant({}, { child: '' })],
    ['numeric child', grant({}, { child: 7 })],
    ['no directories', grant({}, { directories: undefined })],
    ['empty directories', grant({}, { directories: [] })],
    ['string directories', grant({}, { directories: '/ext' })],
    ['non-string directory', grant({}, { directories: ['/ext', 5] })],
    ['empty directory', grant({}, { directories: ['/ext', ''] })]
  ];
  for (const [name, a] of imposters) {
    const k = card(a, 1000);
    const text = bodyOf(k).textContent;
    assert.equal(text.includes('js.ap.grant.'), false, name + ': never rendered as a grant');
    assert.equal(byCls(bodyOf(k), 'grant-paths'), undefined, name + ': no path list');
    if (a.input !== undefined) assert(text.includes('daemon prose'), name + ': keeps the daemon description');
  }
  // An ordinary tool card never shows grant copy.
  assert.equal(card({ id: 'x', tool: 'Bash', input: { command: 'ls' } }, 1000).C.el.textContent.includes('js.ap.grant.'), false);
}
console.log('auto permission controls ok');
