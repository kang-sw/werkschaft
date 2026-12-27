const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const { readAssetSource } = require('./testdata/asset-source.cjs');

const { makeEnv } = require('./new-session-fixture.cjs');
const settle = () => new Promise(r => setImmediate(r));

test('without the model picker New Session launches a custom ID with native mode and effort', () => {
  let posted;
  const env = makeEnv({
    withoutModelPicker: true,
    supChoices: { harnesses: [{
      harness: 'claude', lead: true, available: true, models: [{ id: 'opus' }],
      efforts: ['low', 'high'], permission_modes: ['auto', 'plan']
    }] },
    railPost(path, body) { posted = { path, body }; }
  });
  const { p, btn, modelInput, start } = env;
  assert.equal(env.win.WsModelPicker, undefined);
  p.open('root', 'name', btn);
  assert.equal(modelInput.disabled, false);
  assert.equal(env.modelToggle, undefined);
  env.typeModel('custom/preview');
  env.doc.fire('change', modelInput);
  env.doc.fire('blur', modelInput);
  env.pickMode('plan');
  env.pickEffort('high');
  assert.equal(p.back(), false);
  assert.equal(start.disabled, false);
  start.events.click({ target: start });
  assert.equal(posted.path, '/agents/leads');
  assert.equal(posted.body.model, 'custom/preview');
  assert.equal(posted.body.mode, 'plan');
  assert.equal(posted.body.effort, 'high');
  p.close();
});

test('new session saves only successful starts and restores available per-harness choices', () => {
  let raw = '{bad', pending, reply, writes = 0;
  const hs = [
    { harness: 'claude', lead: true, available: true, models: [{ id: 'opus' }], efforts: ['high'], permission_modes: ['auto', 'plan'] },
    { harness: 'codex', lead: true, available: true, models: [{ id: 'gpt' }], efforts: ['low'], permission_modes: [] }
  ];
  const env = makeEnv({
    wsT: s => s,
    localStorage: { getItem: () => raw, setItem(k, v) { assert.equal(k, 'ws.dashboard.newSession'); raw = v; writes++; } },
    tkFetch(path, opt, cb) { pending = cb; },
    railPost(path, body, cb) { reply = cb; }
  });
  const { c, p, btn, start, closeBtn, modelInput, effortKnob, seg } = env;
  const click = el => el.events.click({ target: el });
  p.open('root', 'name', btn);
  assert.equal(writes, 0);
  pending(200, { harnesses: hs });
  env.typeModel('opus'); env.pickMode('plan'); env.pickEffort('high');
  click(start); reply(500, {}, 'error'); assert.equal(writes, 0);
  click(start); reply(201, { id: '1' }); assert.equal(writes, 1);
  // An unsupported sidecar launch writes no sidecar choice.
  assert.deepEqual(JSON.parse(raw), { harness: 'claude', harnesses: { claude: { model: 'opus', provider: '', mode: 'plan', effort: 'high', iso: 'default' } }, whiteboardOnly: true, userMessagePreRouter: false });
  p.open('root', 'name', btn);
  assert.equal(modelInput.value, 'opus');
  assert.equal(env.checkedMode(), 'plan');
  const codex = env.find(seg, e => e.attrs['data-harness'] === 'codex');
  assert.equal(codex.disabled, false);
  env.pickHarness('codex');
  assert.equal(codex.attrs['aria-checked'], 'true');
  env.typeModel('gpt'); env.pickEffort('low'); click(start); reply(201, { id: '2' });
  const saved = JSON.parse(raw);
  assert.equal(saved.harness, 'codex');
  assert.equal(saved.harnesses.codex.model, 'gpt');
  assert.equal(saved.harnesses.claude.model, 'opus');
  c.supChoices = null;
  p.open('root', 'name', btn); assert.equal(start.disabled, true);
  hs[1].models = []; hs[1].efforts = ['high']; pending(200, { harnesses: hs });
  assert.equal(codex.attrs['aria-checked'], 'true');
  assert.equal(modelInput.value, ''); assert.equal(p.effort, 'low');
  const before = raw;
  click(closeBtn); assert.equal(raw, before);
  p.open('root', 'name', btn); assert.equal(raw, before);
  raw = JSON.stringify({ harness: 'claude', harnesses: { claude: { model: 'gone', mode: 'gone', effort: 'gone', iso: 'gone' } } });
  p.open('root', 'name', btn);
  assert.equal(modelInput.value, ''); assert.equal(env.checkedMode(), 'auto'); assert.equal(p.effort, 'gone');
  assert.equal(effortKnob.attrs['aria-valuetext'], 'gone');
  c.localStorage.getItem = () => { throw Error('blocked'); };
  c.localStorage.setItem = () => { throw Error('blocked'); };
  p.open('root', 'name', btn); click(start); reply(201, { id: '3' });
});

// labelEnv is a modal whose label route answers through labelReply and whose
// navigation, label writes and storage writes are recorded in order.
function labelEnv() {
  const log = [], labelCalls = [], storage = [];
  let reply, pending, posted;
  const hs = [{ harness: 'claude', lead: true, available: true, approval_capabilities: {}, models: [{ id: 'opus' }], efforts: ['high'], permission_modes: ['auto'] }];
  const env = makeEnv({
    wsT: s => s,
    localStorage: { getItem: () => null, setItem(k, v) { storage.push(v); } },
    tkFetch(path, opt, cb) { pending = cb; },
    railPost(path, body, cb) { log.push(['post', path]); posted = body; reply = cb; }
  });
  const { c, p, btn } = env;
  c.go = href => log.push(['go', href]);
  c.setTimeout = setTimeout; c.clearTimeout = clearTimeout;
  c.fetch = (url, opt) => {
    if (String(url) === '/api/http-auth/slots') return Promise.resolve({ ok: true, json: async () => ({ slots: [] }) });
    if (String(url) === '/api/ext/chat/plugins') return Promise.resolve({ ok: true, json: async () => ({ plugins: [] }) });
    return new Promise(resolve => {
      labelCalls.push({ url, opt, resolve });
      log.push(['label', url, JSON.parse(opt.body).label]);
    });
  };
  const answerOpen = () => { const cb = pending; pending = null; cb(200, { harnesses: hs }); };
  const answerPreflight = () => { const cb = pending; pending = null; if (cb) cb(200, { harnesses: hs }); };
  p.open('root', 'name', btn);
  answerOpen();
  const input = env.find(p.el, e => e.attrs['data-session-label']);
  return { ...env, log, labelCalls, storage, input, posted: () => posted, reply: (...a) => reply(...a), answerPreflight,
    open: () => { p.open('root', 'name', btn); answerOpen(); } };
}

test('the session label field sits in the footer bar directly left of Start and is not a combobox or knob', () => {
  const env = labelEnv();
  const launch = env.start.parentNode, nameBox = env.input.parentNode;
  assert.equal(launch.cls, 'ns-launch');
  assert.equal(launch.parentNode.cls, 'ns-ft');
  assert.equal(launch.parentNode.parentNode, env.p.el, 'the footer bar is a direct child of the modal');
  assert.equal(launch.parentNode, env.p.el.children[env.p.el.children.length - 1], 'the footer bar follows both wells');
  assert.equal(nameBox.cls, 'ns-name');
  assert.deepEqual([launch.children[0], launch.children[1]], [nameBox, env.start]);
  assert.equal(nameBox.children[0], env.input);
  assert.equal(nameBox.children[1].cls, 'ns-name-cnt');
  assert.equal(nameBox.children[1].textContent, '0/64');
  assert.equal(env.input.tag, 'input');
  assert.equal(env.input.cls, 'ns-label-in');
  assert.equal(env.input.type, 'text');
  assert.equal(env.input.maxLength, 64);
  assert.equal(env.input.placeholder, 'js.lead.label.placeholder');
  assert.equal(env.input.attrs['aria-label'], 'js.lead.label.aria');
  assert.equal(env.find(env.p.el, e => e.cls === 'ns-cta-sum'), undefined, 'the duplicate model/effort summary is gone');
});

test('the footer session name counts characters and flags a double quote inline and on submit', () => {
  const env = labelEnv();
  const nameBox = env.input.parentNode, cnt = nameBox.children[1];
  const err = env.find(env.p.el, e => e.cls === 'spnote err');
  env.input.value = '라벨 ok';
  env.input.events.input();
  assert.equal(cnt.textContent, '5/64');
  assert.equal(env.input.attrs['aria-invalid'], undefined);
  env.input.value = 'say "hi"';
  env.input.events.input();
  assert.equal(cnt.textContent, '8/64');
  assert.equal(env.input.attrs['aria-invalid'], 'true');
  assert.equal(nameBox.classList.contains('invalid'), true);
  assert.equal(err.hidden, false);
  assert.equal(err.textContent, 'js.session.label.no_double_quotes');
  env.start.events.click();
  assert.deepEqual(env.log, [], 'a quoted name never launches');
  env.input.value = 'say hi';
  env.input.events.input();
  assert.equal(env.input.attrs['aria-invalid'], undefined);
  assert.equal(nameBox.classList.contains('invalid'), false);
  assert.equal(err.hidden, true, 'removing the quote clears its message');
  env.start.events.click();
  env.answerPreflight();
  assert.equal(env.posted().label, 'say hi');
  env.open();
  assert.equal(cnt.textContent, '0/64', 'every open starts with an empty counter');
});

test('the modal body holds two wells and accessible accordion triggers that reset on every open', () => {
  const env = labelEnv();
  const all = [];
  (function walk(n) { all.push(n); (n.children || []).forEach(walk); })(env.p.el);
  const body = all.find(n => n.cls === 'ns-body');
  assert.deepEqual(body.children.map(n => n.cls), ['ns-col ns-col-l', 'ns-col ns-col-r']);
  assert.equal(body.parentNode, env.p.el);
  const tgs = all.filter(n => n.cls === 'ns-acc-tg');
  assert.equal(tgs.length, 2, 'workflow and session controls are the narrow accordion sections');
  for (const tg of tgs) {
    const part = tg.parentNode.children[1];
    assert.equal(tg.tag, 'button');
    assert.equal(part.cls, 'ns-acc-body');
    assert.ok(part.id);
    assert.equal(tg.attrs['aria-controls'], part.id);
    assert.equal(tg.attrs['aria-expanded'], 'false');
    tg.events.click();
    assert.equal(tg.attrs['aria-expanded'], 'true');
  }
  assert.ok(all.find(n => n.cls === 'ns-controls').parentNode === tgs[1].parentNode.children[1], 'the session controls live in the second section');
  env.open();
  assert.deepEqual(tgs.map(tg => tg.attrs['aria-expanded']), ['false', 'false'], 'every open starts collapsed');
});

test('a typed label is included atomically in creation and never remembered', () => {
 const env = labelEnv();
 env.input.value = '  my 라벨  ';
 env.start.events.click();
 env.answerPreflight();
 assert.equal(env.posted().label, 'my 라벨');
 env.reply(201, {id: 'abc/1'});
 assert.deepEqual(env.log, [['post', '/agents/leads'], ['go', '/s/abc%2F1']]);
 assert.equal(env.labelCalls.length, 0);
 assert.ok(env.storage.every(v => !v.includes('라벨')));
 env.open();
 assert.equal(env.input.value, '');
});

test('an empty or whitespace label sends no label request', () => {
  for (const text of ['', '   ', '\t']) {
    const env = labelEnv();
    env.input.value = text;
    env.start.events.click();
    env.answerPreflight();
    env.reply(201, { id: 'x1' });
    assert.deepEqual(env.log, [['post', '/agents/leads'], ['go', '/s/x1']]);
    assert.equal(env.labelCalls.length, 0);
  }
});

test('Enter in the label field starts like the button, and is ignored while busy or composing', () => {
  const env = labelEnv();
  let prevented = 0;
  const key = (e = {}) => env.input.events.keydown({ key: 'Enter', preventDefault() { prevented++; }, ...e });
  key({ isComposing: true });
  key({ keyCode: 229 });
  key({ key: 'a' });
  assert.deepEqual(env.log, []);
  key();
  env.answerPreflight();
  assert.deepEqual(env.log, [['post', '/agents/leads']]);
  assert.equal(prevented, 1);
  key();
  assert.equal(env.log.length, 1, 'a second Enter while busy sends nothing');
});

test('new session popover rereads the harness choices on every open and keeps the form', () => {
  const pending = [];
  const harness = models => ({ harness: 'codex', lead: true, available: true, models: models.map(id => ({ id })), efforts: ['low'], permission_modes: ['read-only'] });
  const env = makeEnv({
    wsT: s => s,
    supChoices: { harnesses: [harness(['gpt-old'])] },
    localStorage: { getItem: () => JSON.stringify({ harness: 'codex' }), setItem() {} },
    tkFetch(path, opt, cb) { assert.equal(path, '/support/choices'); pending.push(cb); }
  });
  const { p, btn, modelInput } = env;
  p.open('root', 'name', btn);
  // The held list answers at once; the read is still sent.
  assert.equal(pending.length, 1);
  assert.deepEqual(env.modelOptions(), ['', 'gpt-old']);
  env.pickModel('gpt-old');
  pending.shift()(200, { harnesses: [harness(['gpt-old', 'gpt-new'])] });
  assert.deepEqual(env.modelOptions(), ['', 'gpt-old', 'gpt-new']);
  assert.equal(modelInput.value, 'gpt-old', 'a pick survives the refresh');
  // A failed read keeps the held list.
  p.open('root', 'name', btn);
  assert.equal(pending.length, 1);
  pending.shift()(500, {});
  assert.deepEqual(env.modelOptions(), ['', 'gpt-old', 'gpt-new']);
});

test('custom model input, effort knob reset, and danger native CTA state work cleanly', () => {
  const pending = [], posts = [];
  const hs = [
    { harness: 'claude', lead: true, available: true, models: [{ id: 'opus' }], efforts: ['low', 'high'], permission_modes: ['auto', 'bypassPermissions'] }
  ];
  const env = makeEnv({
    wsT: s => s,
    tkFetch(path, opt, cb) { pending.push(cb); },
    railPost(path, body, cb) { posts.push({ path, body, cb }); }
  });
  const { p, btn, modelTag, effortReset, start } = env;
  p.open('root', 'name', btn);
  pending.shift()(200, { harnesses: hs });
  assert.equal(modelTag.hidden, true);
  env.typeModel('claude-custom-preview');
  assert.equal(modelTag.hidden, false, 'unlisted custom model shows custom badge');
  env.pickEffort('high');
  assert.equal(p.effort, 'high');
  assert.equal(effortReset.hidden, false, 'reset button shows when effort is set');
  effortReset.events.click();
  assert.equal(p.effort, '', 'reset button clears effort to default');
  assert.equal(effortReset.hidden, true);
  assert.equal(start.classList.contains('danger'), false);
  env.pickMode('bypassPermissions');
  assert.equal(start.classList.contains('danger'), true, 'bypassPermissions turns hero CTA danger-red');
  start.events.click({ target: start });
  assert.equal(posts.length, 1);
  assert.equal(posts[0].body.model, 'claude-custom-preview');
  assert.equal(posts[0].body.effort, '');
  assert.equal(posts[0].body.mode, 'bypassPermissions');
});

test('a named tier fills harness, model and effort; a hand edit returns to manual; permission and payload stay concrete', () => {
  const pending = [], posts = [];
  const hs = [
    { harness: 'claude', lead: true, available: true, models: [{ id: 'opus' }], efforts: ['high'], permission_modes: ['auto', 'plan'], permission_levels: ['read-only', 'workdir-write'] },
    { harness: 'codex', lead: true, available: true, models: [{ id: 'gpt-5' }, { id: 'gpt-5-mini' }], efforts: ['low', 'high'], permission_modes: ['read-only'], permission_levels: ['read-only'] }
  ];
  const tiers = [
    { name: 'broken', error: 'tier "broken": harness gone' },
    { name: 'deep', trace: 'deep', harness: 'codex', model: 'gpt-5', effort: 'high' },
    { name: 'far', trace: 'far', harness: 'agy', model: 'm' }
  ];
  const env = makeEnv({
    tkFetch(path, opt, cb) { pending.push(cb); },
    railPost(path, body, cb) { posts.push({ path, body, cb }); }
  });
  const { p, btn, tierInput, tierBox, tierList, modelInput, start } = env;
  p.open('root', 'name', btn);
  pending.shift()(200, { harnesses: hs });
  assert.ok(tierInput, 'the tier picker exists');
  assert.equal(tierBox.hidden, true, 'no named tiers: the picker pill is hidden');

  // Bundles arrive with the choices; an unresolvable tier and one whose
  // harness this modal cannot start are listed but cannot be picked.
  p.open('root', 'name', btn);
  pending.shift()(200, { harnesses: hs, tiers });
  assert.equal(tierBox.hidden, false);
  assert.deepEqual(
    tierList.children.filter(o => o.attrs.role === 'option').map(o => [o.attrs['data-val'], o.attrs['aria-disabled'] === 'true']),
    [['', false], ['broken', true], ['deep', false], ['far', true]]
  );
  assert.equal(p.harness, 'claude');
  p.level = 'workdir-write';
  env.pickTier('deep');
  assert.equal(p.harness, 'codex');
  assert.equal(p.level, 'workdir-write', 'the tier does not rewrite the permission pick');
  p.level = 'read-only';

  // Picking fills the editable fields; the permission level is untouched.
  env.pickTier('deep');
  assert.equal(p.harness, 'codex');
  assert.equal(modelInput.value, 'gpt-5');
  assert.equal(p.effort, 'high');
  assert.equal(p.level, 'read-only', 'the permission level is independent of the tier');
  assert.equal(tierInput.value, 'deep');

  // A hand edit of the model returns the picker to manual and keeps the edit.
  env.typeModel('gpt-5-mini');
  assert.equal(tierInput.value, '', 'a manual model edit returns to manual');
  assert.equal(modelInput.value, 'gpt-5-mini');
  env.pickTier('deep');
  env.pickEffort('low');
  assert.equal(tierInput.value, '', 'a manual effort edit returns to manual');
  env.pickTier('deep');
  env.pickHarness('claude');
  assert.equal(tierInput.value, '', 'a harness change returns to manual');
  env.pickHarness('codex');

  // The launch sends the concrete fields and the user's own level; no tier.
  env.pickTier('deep');
  p.level = 'read-only';
  start.events.click({ target: start });
  pending.shift()(200, { harnesses: hs, tiers });
  assert.equal(posts.length, 1);
  assert.equal(posts[0].path, '/agents/leads/permission');
  const body = posts[0].body;
  assert.equal(body.harness, 'codex');
  assert.equal(body.model, 'gpt-5');
  assert.equal(body.effort, 'high');
  assert.equal(body.level, 'read-only');
  assert.equal('tier' in body, false, 'the launch carries no tier name');
});

function groupedTierEnv() {
  const pending = [], posts = [];
  const hs = [
    { harness: 'claude', lead: true, available: true, models: [{ id: 'opus' }], efforts: ['high'], permission_modes: ['auto'] },
    { harness: 'codex', lead: true, available: true, models: [{ id: 'gpt-5' }], efforts: ['low', 'medium', 'high'], permission_modes: ['read-only'] }
  ];
  const env = makeEnv({
    tkFetch(path, opt, cb) { pending.push(cb); },
    railPost(path, body, cb) { posts.push({ path, body, cb }); }
  });
  return { env, pending, posts, hs };
}

function tierRows(list) {
  return list.children.map(o => o.attrs.role === 'option'
    ? 'opt:' + o.attrs['data-val'] + (o.attrs['data-tier-group'] ? '@' + o.attrs['data-tier-group'] : '')
    : (o.cls.split(/\s+/).includes('ns-cb-grp') ? 'hdr:' + o.attrs['data-tier-group'] : 'other:' + o.cls));
}

test('the tier dropdown lists custom bundles first and native tiers second under labeled group headers', () => {
  const { env, pending, hs } = groupedTierEnv();
  const { p, btn, tierInput, tierBox, tierList } = env;
  // Daemon order interleaves groups; an entry without group is a bundle (older daemons).
  const tiers = [
    { name: 'claude.small', group: 'native', harness: 'claude', model: 'opus' },
    { name: 'deep', group: 'bundle', bundle: 'deep', harness: 'codex', model: 'gpt-5', effort: 'high' },
    { name: 'codex.medium', group: 'native', harness: 'codex', model: 'gpt-5', effort: 'medium' },
    { name: 'legacy', harness: 'codex', model: 'gpt-5' }
  ];
  p.open('root', 'name', btn);
  pending.shift()(200, { harnesses: hs, tiers });
  assert.equal(tierBox.hidden, false);
  tierInput.events.focus({ target: tierInput });
  assert.deepEqual(tierRows(tierList), [
    'opt:', 'hdr:bundle', 'opt:deep@bundle', 'opt:legacy@bundle', 'hdr:native', 'opt:claude.small@native', 'opt:codex.medium@native'
  ]);
  const heads = tierList.children.filter(o => o.cls.split(/\s+/).includes('ns-cb-grp'));
  assert.deepEqual(heads.map(h => h.attrs.role), ['presentation', 'presentation'], 'headers are not selectable options');
  assert.match(env.texts(heads[0]), /js\.lead\.tier\.group\.bundle\s+2/);
  assert.match(env.texts(heads[1]), /js\.lead\.tier\.group\.native\s+2/);
  const nativeOpt = tierList.children.find(o => o.attrs['data-val'] === 'codex.medium');
  assert.equal(nativeOpt.attrs['aria-describedby'], heads[1].id, 'an option names its group header');

  // Search spans token/name/model/harness; a group with no match loses its header.
  tierInput.value = 'claude';
  tierInput.events.input({ target: tierInput });
  assert.deepEqual(tierRows(tierList), ['hdr:native', 'opt:claude.small@native']);
  tierInput.value = 'deep';
  tierInput.events.input({ target: tierInput });
  assert.deepEqual(tierRows(tierList), ['hdr:bundle', 'opt:deep@bundle']);
  tierInput.value = 'gpt-5';
  tierInput.events.input({ target: tierInput });
  assert.deepEqual(tierRows(tierList), ['hdr:bundle', 'opt:deep@bundle', 'opt:legacy@bundle', 'hdr:native', 'opt:codex.medium@native']);
});

test('a native-only tier list keeps the picker visible, an empty list hides it, and a native pick sends no bundle provenance', () => {
  const { env, pending, posts, hs } = groupedTierEnv();
  const { p, btn, tierInput, tierBox, tierList, modelInput, start } = env;
  const natives = [
    { name: 'claude.small', group: 'native', harness: 'claude', model: 'opus' },
    { name: 'codex.large', group: 'native', harness: 'codex', model: 'gpt-5', effort: 'high' },
    { name: 'codex.xlarge', group: 'native', error: 'tier "codex.xlarge": no model' }
  ];
  p.open('root', 'name', btn);
  pending.shift()(200, { harnesses: hs, tiers: [] });
  assert.equal(tierBox.hidden, true, 'an empty tier list hides the picker');

  p.open('root', 'name', btn);
  pending.shift()(200, { harnesses: hs, tiers: natives });
  assert.equal(tierBox.hidden, false, 'native tiers alone keep the picker visible');
  assert.equal(tierInput.disabled, false);
  tierInput.events.focus({ target: tierInput });
  assert.deepEqual(tierRows(tierList), ['opt:', 'hdr:native', 'opt:claude.small@native', 'opt:codex.large@native', 'opt:codex.xlarge@native']);
  const broken = tierList.children.find(o => o.attrs['data-val'] === 'codex.xlarge');
  assert.equal(broken.attrs['aria-disabled'], 'true', 'an erroring native tier stays flagged and unpickable');
  env.pickTier('codex.xlarge');
  assert.equal(tierInput.value, '');

  env.pickTier('codex.large');
  assert.equal(p.harness, 'codex');
  assert.equal(modelInput.value, 'gpt-5');
  assert.equal(p.effort, 'high');
  start.events.click({ target: start });
  if (pending.length) pending.shift()(200, { harnesses: hs, tiers: natives });
  assert.equal(posts.length, 1);
  const body = posts[0].body;
  assert.equal(body.harness, 'codex');
  assert.equal(body.model, 'gpt-5');
  assert.equal(body.effort, 'high');
  assert.equal('tier_bundle' in body, false, 'a native pick carries no tier_bundle');
  assert.equal('tier_bundle_tier' in body, false);
  assert.equal('tier' in body, false);
});

test('the effort jog derives its stops from the selected model, steps by keyboard, and exposes slider semantics', () => {
  const pending = [];
  const hs = [
    { harness: 'codex', lead: true, available: true, efforts: ['low', 'medium', 'high'], permission_modes: ['read-only'],
      models: [{ id: 'gpt-5' }, { id: 'gpt-5-mini', efforts: ['low', 'high'] }] },
    { harness: 'werk', lead: true, available: true, models: [{ id: 'm', provider: 'openrouter' }], efforts: [], permission_modes: ['read-only'] }
  ];
  const env = makeEnv({ tkFetch(path, opt, cb) { pending.push(cb); } });
  const { p, btn, effortKnob: jog } = env;
  p.open('root', 'name', btn);
  pending.shift()(200, { harnesses: hs });
  env.pickHarness('codex');
  env.pickModel('gpt-5');
  assert.deepEqual(env.effortDots(), ['', 'low', 'medium', 'high'], 'default stop plus the model efforts');
  assert.equal(jog.attrs.role, 'slider');
  assert.equal(jog.attrs['aria-orientation'], 'horizontal');
  assert.equal(jog.attrs['aria-valuemin'], '0');
  assert.equal(jog.attrs['aria-valuemax'], '3');
  assert.equal(jog.attrs['aria-valuenow'], '0');
  assert.equal(jog.attrs['aria-valuetext'], 'js.sup.default');
  assert.equal(jog.attrs['aria-disabled'], 'false');
  const lbls = jog.children[1].children;
  assert.deepEqual(lbls.map(l => l.attrs['data-jog-stop']), ['', 'low', 'medium', 'high'], 'every stop has a clickable label');

  const key = (k) => { let prevented = false; jog.events.keydown({ key: k, preventDefault() { prevented = true; } }); return prevented; };
  assert.ok(key('ArrowRight'));
  assert.equal(p.effort, 'low');
  key('ArrowUp');
  assert.equal(p.effort, 'medium');
  assert.equal(jog.attrs['aria-valuenow'], '2');
  assert.equal(jog.attrs['aria-valuetext'], 'medium');
  key('End');
  assert.equal(p.effort, 'high');
  key('ArrowRight');
  assert.equal(p.effort, 'high', 'the last stop clamps');
  key('ArrowLeft');
  assert.equal(p.effort, 'medium');
  key('ArrowDown');
  assert.equal(p.effort, 'low');
  key('Home');
  assert.equal(p.effort, '');
  key('End');
  assert.ok(key('Backspace'), 'Backspace is consumed');
  assert.equal(p.effort, '', 'Backspace returns to the default stop');
  assert.equal(key('a'), false, 'other keys pass through');

  // A model with its own effort list has fewer stops.
  env.pickModel('gpt-5-mini');
  assert.deepEqual(env.effortDots(), ['', 'low', 'high']);
  assert.equal(jog.attrs['aria-valuemax'], '2');
  key('End');
  assert.equal(p.effort, 'high');

  // A harness without efforts: only the disabled default stop and the note.
  env.pickHarness('werk');
  assert.equal(p.effort, '');
  assert.equal(jog.attrs['aria-disabled'], 'true');
  assert.equal(jog.tabIndex, -1);
  const note = env.find(p.el, e => (e.cls || '').split(/\s+/).includes('ns-note') && e.text === 'js.sup.noefforts');
  assert.ok(note && !note.hidden, 'the no-effort note is shown');
  key('End');
  assert.equal(p.effort, '', 'a disabled jog ignores keys');
});

test('the tier picker offers only the defined slots of a multi-tier bundle', () => {
  const harnesses = [
    { harness: 'codex', lead: true, available: true, models: [{ id: 'gpt-5' }], efforts: ['low', 'medium', 'high'], permission_modes: ['read-only'] }
  ];
  // /support/choices expands defined slots into named tiers. Route's large slot is unset.
  const tiers = [
    { name: 'legacy', harness: 'codex', model: 'gpt-5' },
    { name: 'route:small', harness: 'codex', model: 'gpt-5', effort: 'low' },
    { name: 'route:medium', harness: 'codex', model: 'gpt-5', effort: 'medium' },
    { name: 'route:xlarge', harness: 'codex', model: 'gpt-5', effort: 'high' }
  ];
  const { p, btn, tierList } = makeEnv({
    tkFetch(path, opt, cb) {
      assert.equal(path, '/support/choices');
      cb(200, { harnesses, tiers });
    }
  });
  p.open('root', 'name', btn);
  assert.deepEqual(
    tierList.children.filter(o => o.attrs.role === 'option').map(option => [option.attrs['data-val'], option.attrs['aria-disabled'] === 'true']),
    [['', false], ['legacy', false], ['route:small', false], ['route:medium', false], ['route:xlarge', false]]
  );
});

test('a picked named tier keeps its off-catalog model and effort across a choices refresh, and goes manual when it vanishes', () => {
  const pending = [], posts = [];
  const hs = [
    { harness: 'claude', lead: true, available: true, models: [{ id: 'opus' }], efforts: ['high'], permission_modes: ['auto', 'plan'], permission_levels: ['read-only'] },
    { harness: 'codex', lead: true, available: true, models: [{ id: 'gpt-5' }], efforts: ['low', 'high'], permission_modes: ['read-only'], permission_levels: ['read-only'] }
  ];
  const offCatalog = { name: 'preview', bundle: 'preview-bundle', trace: 'preview', harness: 'codex', model: 'gpt-x-preview', effort: 'xhigh' };
  const tiers = [offCatalog];
  const env = makeEnv({
    tkFetch(path, opt, cb) { pending.push(cb); },
    railPost(path, body, cb) { posts.push({ path, body, cb }); }
  });
  const { p, btn, tierInput, modelInput, start } = env;
  const launch = () => {
    start.events.click({ target: start });
    if (pending.length) pending.shift()(200, { harnesses: hs, tiers });
    const sent = posts.shift();
    return sent && sent.body;
  };
  p.open('root', 'name', btn);
  pending.shift()(200, { harnesses: hs, tiers });

  // Reopened over a held list: the tier is picked before the fresh list arrives.
  p.open('root', 'name', btn);
  env.pickTier('preview');
  assert.equal(modelInput.value, 'gpt-x-preview');
  assert.equal(p.effort, 'xhigh');
  pending.shift()(200, { harnesses: hs, tiers });
  assert.equal(tierInput.value, 'preview', 'the tier stays picked');
  assert.equal(modelInput.value, 'gpt-x-preview', 'the refresh re-applies the bundle model');
  assert.equal(p.effort, 'xhigh', 'the refresh re-applies the bundle effort');
  p.level = 'read-only';
  let body = launch();
  assert.equal(body.harness, 'codex');
  assert.equal(body.model, 'gpt-x-preview', 'the launch carries the bundle model, not a blank');
  assert.equal(body.effort, 'xhigh');
  assert.equal(body.tier_bundle, 'preview-bundle', 'the launch carries the selected bundle provenance');

  // Backstop: fields that disagree with the shown tier are never sent; the tier is put back first.
  p.open('root', 'name', btn);
  pending.shift()(200, { harnesses: hs, tiers });
  env.pickTier('preview');
  p.model = ''; p.effort = '';
  p.level = 'read-only';
  body = launch();
  assert.equal(body.model, 'gpt-x-preview');
  assert.equal(body.effort, 'xhigh');
  assert.equal(body.tier_bundle, 'preview-bundle', 'reapplying the matching tier preserves provenance');

  // Manual model, harness, and effort changes all drop the named-tier provenance.
  p.open('root', 'name', btn);
  pending.shift()(200, { harnesses: hs, tiers });
  env.pickTier('preview');
  env.typeModel('gpt-y');
  p.level = 'read-only';
  body = launch();
  assert.equal(body.tier_bundle, undefined, 'manual model changes drop provenance');

  p.open('root', 'name', btn);
  pending.shift()(200, { harnesses: hs, tiers });
  env.pickTier('preview');
  env.pickHarness('claude');
  p.level = 'read-only';
  body = launch();
  assert.equal(body.tier_bundle, undefined, 'manual harness changes drop provenance');

  p.open('root', 'name', btn);
  pending.shift()(200, { harnesses: hs, tiers });
  env.pickTier('preview');
  env.pickEffort('low');
  p.level = 'read-only';
  body = launch();
  assert.equal(body.tier_bundle, undefined, 'manual effort changes drop provenance');

  // The bundle vanished from the refreshed list: back to manual, fields stay.
  p.open('root', 'name', btn);
  env.pickTier('preview');
  pending.shift()(200, { harnesses: hs, tiers: [] });
  assert.equal(tierInput.value, '', 'a vanished tier returns the form to manual');
  assert.equal(modelInput.value, 'gpt-x-preview');
  assert.equal(p.effort, 'xhigh');
  p.level = 'read-only';
  body = launch();
  assert.equal(body.model, modelInput.value);
  assert.equal(body.effort, p.effort);
});

test('the full-permission grant launches the request the warning named, even after a refresh re-applies the tier elsewhere', () => {
  const pending = [], posts = [];
  const levels = ['read-only', 'workdir-write', 'full'];
  const hs = [
    { harness: 'claude', lead: true, available: true, models: [{ id: 'opus' }, { id: 'sonnet' }], efforts: ['high', 'max'], permission_modes: ['auto', 'plan'], permission_levels: levels },
    { harness: 'codex', lead: true, available: true, models: [{ id: 'gpt-5' }], efforts: ['low', 'high'], permission_modes: ['read-only'], permission_levels: levels }
  ];
  const onCodex = [{ name: 'name', trace: 'name', harness: 'codex', model: 'gpt-5', effort: 'low' }];
  const onClaude = [{ name: 'name', trace: 'name', harness: 'claude', model: 'sonnet', effort: 'max' }];
  const env = makeEnv({
    tkFetch(path, opt, cb) { pending.push(cb); },
    railPost(path, body, cb) { posts.push({ path, body, cb }); }
  });
  const { p, btn, dialogs, texts, modelInput, start } = env;
  p.open('root', 'name', btn);
  pending.shift()(200, { harnesses: hs, tiers: onCodex });

  p.open('root', 'name', btn);
  env.pickTier('name');
  assert.equal(p.harness, 'codex');
  p.level = 'full';
  start.events.click({ target: start });
  const dlg = dialogs[0];
  assert.ok(dlg && dlg.open, 'the full warning is open');
  assert.match(texts(dlg), /name · codex/i, 'the warning names codex');
  assert.equal(posts.length, 0);

  pending.shift()(200, { harnesses: hs, tiers: onClaude });
  assert.equal(p.harness, 'claude', 'the refresh re-applied the tier on claude');
  assert.equal(modelInput.value, 'sonnet');

  const box = dlg.children[3].children[0], grant = dlg.children[4].children[1];
  box.checked = true; box.events.change();
  grant.events.click();
  assert.equal(pending.length, 1, 'the grant runs the permission pre-flight');
  pending.shift()(200, { harnesses: hs, tiers: onClaude });
  assert.equal(posts.length, 1);
  assert.equal(posts[0].path, '/agents/leads/permission');
  const body = posts[0].body;
  assert.equal(body.harness, 'codex', 'the grant launches the harness the warning named');
  assert.equal(body.model, 'gpt-5');
  assert.equal(body.effort, 'low');
  assert.equal(body.level, 'full');
  assert.equal(body.ack, true);
  assert.equal(p.effort, 'max', 'the form itself still shows the refreshed tier');
});

test('a refused full grant for a harness the form no longer shows leaves the form permission untouched', () => {
  const pending = [], posts = [];
  const levels = ['read-only', 'workdir-write', 'full'];
  const claude = { harness: 'claude', lead: true, available: true, models: [{ id: 'opus' }, { id: 'sonnet' }], efforts: ['high', 'max'], permission_modes: ['auto', 'plan'], permission_levels: levels };
  const codex = { harness: 'codex', lead: true, available: true, models: [{ id: 'gpt-5' }], efforts: ['low', 'high'], permission_modes: ['read-only'], permission_levels: levels };
  const hs = [claude, codex];
  const codexGone = [claude, { ...codex, available: false, error: 'not installed' }];
  const onCodex = [{ name: 'name', trace: 'name', harness: 'codex', model: 'gpt-5', effort: 'low' }];
  const onClaude = [{ name: 'name', trace: 'name', harness: 'claude', model: 'sonnet', effort: 'max' }];
  const env = makeEnv({
    tkFetch(path, opt, cb) { pending.push(cb); },
    railPost(path, body, cb) { posts.push({ path, body, cb }); }
  });
  const { p, btn, dialogs, texts, start } = env;
  p.open('root', 'name', btn);
  pending.shift()(200, { harnesses: hs, tiers: onCodex });

  p.open('root', 'name', btn);
  env.pickTier('name');
  p.level = 'full';
  start.events.click({ target: start });
  const dlg = dialogs[0];
  assert.ok(dlg && dlg.open, 'the full warning is open');
  assert.match(texts(dlg), /name · codex/i);

  pending.shift()(200, { harnesses: codexGone, tiers: onClaude });
  assert.equal(p.harness, 'claude');

  const grant = () => {
    const box = dlg.children[3].children[0];
    box.checked = true; box.events.change();
    dlg.children[4].children[1].events.click();
  };
  grant();
  assert.equal(pending.length, 1, 'the grant runs the permission pre-flight');
  pending.shift()(200, { harnesses: codexGone, tiers: onClaude });
  assert.equal(posts.length, 0, 'a refused snapshot sends nothing');
  assert.ok(!dlg.open, 'the warning closed');
  assert.match(texts(p.el), /js\.perm\.unsent/, 'the refusal shows');
  assert.equal(p.dropped, '', 'the refusal does not drop the level of the form now on claude');
  assert.equal(p.level, 'full');

  start.events.click({ target: start });
  assert.equal(posts.length, 0, 'Start asks again before a full start');
  assert.ok(dlg.open, 'the full warning opened again');
  assert.match(texts(dlg), /name · claude/i);
  grant();
  pending.shift()(200, { harnesses: codexGone, tiers: onClaude });
  assert.equal(posts.length, 1);
  assert.equal(posts[0].path, '/agents/leads/permission');
  assert.equal(posts[0].body.harness, 'claude');
  assert.equal(posts[0].body.level, 'full');
  assert.equal(posts[0].body.ack, true);
});

test('a choices read after a stream reconnect re-applies the picked tier, so its note and the fields agree', () => {
  const pending = [];
  const hs = [
    { harness: 'claude', lead: true, available: true, models: [{ id: 'opus' }], efforts: ['high'], permission_modes: ['auto'], permission_levels: ['read-only'] },
    { harness: 'codex', lead: true, available: true, models: [{ id: 'gpt-5' }, { id: 'gpt-5-mini' }], efforts: ['low', 'high'], permission_modes: ['read-only'], permission_levels: ['read-only'] }
  ];
  const before = [{ name: 'deep', trace: 'deep', harness: 'codex', model: 'gpt-5', effort: 'high' }];
  const after = [{ name: 'deep', trace: 'deep', harness: 'codex', model: 'gpt-5-mini', effort: 'low' }];
  const env = makeEnv({
    tkFetch(path, opt, cb) { pending.push(cb); }
  });
  const { p, btn, tierInput, tierBox, modelInput } = env;
  p.open('root', 'name', btn);
  pending.shift()(200, { harnesses: hs, tiers: before });
  env.pickTier('deep');
  assert.equal(modelInput.value, 'gpt-5');

  p.permSync(true);
  assert.equal(pending.length, 1, 'the reconnect re-reads the choices');
  pending.shift()(200, { harnesses: hs, tiers: after });
  assert.equal(tierInput.value, 'deep', 'the tier stays picked');
  assert.match(tierBox.title, /gpt-5-mini/, 'the tooltip note shows the refreshed bundle');
  assert.equal(modelInput.value, 'gpt-5-mini', 'the model field follows the note');
  assert.equal(p.effort, 'low', 'the effort field follows the note');

  p.permSync(true);
  pending.shift()(200, { harnesses: hs, tiers: [] });
  assert.equal(tierInput.value, '');
  assert.match(tierBox.title, /^js\.lead\.tier\.hint/);
});

test('a choices re-read never changes the fields on its own: manual off-catalog values and the harness stay', () => {
  const pending = [], posts = [];
  const claude = { harness: 'claude', lead: true, available: true, models: [{ id: 'opus' }], efforts: ['high'], permission_modes: ['auto'], permission_levels: ['read-only'] };
  const codex = { harness: 'codex', lead: true, available: true, models: [{ id: 'gpt-5' }, { id: 'gpt-5-mini' }], efforts: ['low', 'high'], permission_modes: ['read-only'], permission_levels: ['read-only'] };
  const hs = [claude, codex];
  const tiers = [{ name: 'preview', trace: 'preview', harness: 'codex', model: 'gpt-5', effort: 'xhigh' }];
  const env = makeEnv({
    tkFetch(path, opt, cb) { pending.push(cb); },
    railPost(path, body, cb) { posts.push({ path, body, cb }); }
  });
  const { p, btn, tierInput, modelInput, start } = env;
  const launch = (list) => {
    start.events.click({ target: start });
    if (pending.length) pending.shift()(200, list);
    const sent = posts.shift();
    return sent && sent.body;
  };
  p.open('root', 'name', btn);
  pending.shift()(200, { harnesses: hs, tiers });

  env.pickTier('preview');
  assert.equal(p.effort, 'xhigh');
  env.typeModel('gpt-5-mini');
  assert.equal(tierInput.value, '', 'the hand edit returns to manual');
  p.permSync(true);
  pending.shift()(200, { harnesses: hs, tiers });
  assert.equal(modelInput.value, 'gpt-5-mini');
  assert.equal(p.effort, 'xhigh', 'the re-read keeps the off-catalog effort');
  p.level = 'read-only';
  let body = launch({ harnesses: hs, tiers });
  assert.equal(body.harness, 'codex');
  assert.equal(body.model, 'gpt-5-mini');
  assert.equal(body.effort, 'xhigh', 'the launch still carries the effort the form shows');

  // A manual model the refreshed catalog dropped stays picked and is sent.
  p.open('root', 'name', btn);
  pending.shift()(200, { harnesses: hs, tiers });
  env.pickHarness('codex');
  env.typeModel('gpt-5-mini');
  env.pickEffort('low');
  const dropped = [claude, { ...codex, models: [{ id: 'gpt-5' }] }];
  p.permSync(true);
  pending.shift()(200, { harnesses: dropped, tiers });
  assert.equal(p.harness, 'codex');
  assert.equal(modelInput.value, 'gpt-5-mini', 'a model the catalog dropped stays');
  p.level = 'read-only';
  body = launch({ harnesses: dropped, tiers });
  assert.equal(body.model, 'gpt-5-mini');
  assert.equal(body.effort, 'low');

  // A harness that turned unavailable is not swapped for another: Start refuses it.
  p.open('root', 'name', btn);
  pending.shift()(200, { harnesses: hs, tiers });
  env.pickHarness('codex');
  assert.equal(p.harness, 'codex');
  p.permSync(true);
  pending.shift()(200, { harnesses: [claude, { ...codex, available: false }], tiers });
  assert.equal(p.harness, 'codex', 'the re-read keeps the shown harness');
  assert.equal(start.disabled, true, 'Start refuses the unavailable harness');
  start.events.click({ target: start });
  assert.equal(posts.length, 0, 'nothing is launched on another harness');
});

for (const field of ['model', 'effort']) {
  test(`an empty ${field} list on an available harness keeps the shown ${field} enabled and sends it`, () => {
    const pending = [], posts = [];
    const claude = { harness: 'claude', lead: true, available: true, models: [{ id: 'opus' }], efforts: ['high'], permission_modes: ['auto'], permission_levels: ['read-only'] };
    const codex = { harness: 'codex', lead: true, available: true, models: [{ id: 'gpt-5' }, { id: 'gpt-5-mini' }], efforts: ['low', 'high'], permission_modes: ['read-only'], permission_levels: ['read-only'] };
    const hs = [claude, codex];
    const empty = [claude, { ...codex, [field === 'model' ? 'models' : 'efforts']: [] }];
    const tiers = [];
    const env = makeEnv({
      tkFetch(path, opt, cb) { pending.push(cb); },
      railPost(path, body, cb) { posts.push({ path, body, cb }); }
    });
    const { p, btn, modelInput, effortKnob, start } = env;
    const launch = (list) => {
      start.events.click({ target: start });
      if (pending.length) pending.shift()(200, list);
      const sent = posts.shift();
      return sent && sent.body;
    };

    p.open('root', 'name', btn);
    pending.shift()(200, { harnesses: hs, tiers });
    env.pickHarness('codex');
    env.typeModel('gpt-5-mini');
    env.pickEffort('low');
    p.permSync(true);
    pending.shift()(200, { harnesses: empty, tiers });
    assert.equal(p.harness, 'codex');
    if (field === 'model') {
      assert.equal(modelInput.value, 'gpt-5-mini', 'the model stays shown');
      assert.equal(modelInput.disabled, false, 'the model combobox stays enabled');
    } else {
      assert.equal(p.effort, 'low', 'the effort stays shown');
      assert.ok(env.effortDots().includes('low'), 'it is kept as a dot');
      assert.equal(effortKnob.attrs['aria-disabled'], 'false', 'the effort knob stays enabled');
    }
    assert.equal(start.disabled, false);
    p.level = 'read-only';
    let body = launch({ harnesses: empty, tiers });
    assert.ok(body, 'Start launched');
    assert.equal(body.model, 'gpt-5-mini', 'the launch carries the shown model');
    assert.equal(body.effort, 'low', 'the launch carries the shown effort');

    // With no value held, an empty list keeps the default: disabled and empty.
    p.open('root', 'name', btn);
    pending.shift()(200, { harnesses: hs, tiers });
    env.pickHarness('codex');
    assert.equal(field === 'model' ? modelInput.value : p.effort, '');
    p.permSync(true);
    pending.shift()(200, { harnesses: empty, tiers });
    if (field === 'model') assert.equal(modelInput.disabled, true, 'an empty model list with no pick stays disabled');
    else assert.equal(effortKnob.attrs['aria-disabled'], 'true', 'an empty effort list with no pick stays disabled');
    p.level = 'read-only';
    body = launch({ harnesses: empty, tiers });
    assert.ok(body, 'Start launched');
    assert.equal(body[field], '');
  });
}

test('whiteboard-only toggle remembers last choice and seeds whiteboardFirst.<id> before navigation', () => {
  const store = new Map(), log = [];
  let pending, reply;
  const hs = [{ harness: 'claude', lead: true, available: true, approval_capabilities: {}, whiteboard_sidecar: true, models: [{ id: 'opus' }], efforts: ['high'], permission_modes: ['auto'] }];
  const env = makeEnv({
    wsT: s => s,
    localStorage: {
      getItem: k => store.has(k) ? store.get(k) : null,
      setItem: (k, v) => { store.set(k, v); log.push(['ls', k, v]); }
    },
    tkFetch(path, opt, cb) { pending = cb; },
    railPost(path, body, cb) { log.push(['post', path, body]); reply = cb; }
  });
  env.c.go = href => log.push(['go', href]);
  const row = key => env.panelRow(key);
  const answer = () => { const cb = pending; pending = null; cb(200, { harnesses: hs }); };

  env.p.open('root', 'name', env.btn);
  answer();
  assert.ok(row('whiteboardOnly') && row('convHistory'), 'both panel opt-in switches exist');
  assert.equal(row('whiteboardOnly').attrs['aria-checked'], 'true');
  assert.equal(row('convHistory').attrs['aria-checked'], 'false');

  assert.equal(row('whiteboardOnly').attrs['aria-checked'], 'true', 'fresh localStorage starts whiteboardOnly ON');
  row('whiteboardOnly').events.click({ target: row('whiteboardOnly') });
  row('convHistory').events.click({ target: row('convHistory') });
  assert.equal(row('whiteboardOnly').attrs['aria-checked'], 'false');
  assert.equal(row('convHistory').attrs['aria-checked'], 'true');

  // Failed start writes neither storage key.
  env.start.events.click({ target: env.start });
  answer();
  assert.equal(log[0][2].convHistoryAccess, true);
  assert.equal(log[0][2].whiteboardFirst, false);
  reply(500, {}, 'fail');
  assert.equal(store.size, 0);

  // Successful 201 with wbOnly=false saves explicit whiteboardOnly=false and does not seed whiteboardFirst.<id>.
  log.length = 0;
  env.start.events.click({ target: env.start });
  answer();
  assert.equal(log[0][2].whiteboardFirst, false);
  reply(201, { id: 'sess9' });
  assert.equal(store.has('ws.dashboard.whiteboardFirst.sess9'), false);
  assert.equal(JSON.parse(store.get('ws.dashboard.newSession')).whiteboardOnly, false);

  // Reopening restores whiteboardOnly=false while convHistory resets to false (never remembered).
  env.p.open('root', 'name', env.btn);
  answer();
  assert.equal(row('whiteboardOnly').attrs['aria-checked'], 'false', 'whiteboardOnly=false restores from ws.dashboard.newSession');
  assert.equal(row('convHistory').attrs['aria-checked'], 'false', 'convHistory resets to false on reopen');

  // Turning whiteboardOnly back ON seeds whiteboardFirst.<id>="1" before go() and saves whiteboardOnly=true.
  row('whiteboardOnly').events.click({ target: row('whiteboardOnly') });
  assert.equal(row('whiteboardOnly').attrs['aria-checked'], 'true');
  assert.equal(row('whiteboardSidecar').attrs['aria-checked'], 'true', 'Whiteboard ON re-applies the default sidecar');
  log.length = 0;
  env.start.events.click({ target: env.start });
  assert.equal(log.length, 0, 'a default sidecar waits for fresh support');
  answer();
  assert.equal(log[0][2].whiteboardFirst, true);
  assert.equal(log[0][2].whiteboardSidecar, true);
  reply(201, { id: 'sess10' });
  const wbIdx = log.findIndex(e => e[0] === 'ls' && e[1] === 'ws.dashboard.whiteboardFirst.sess10');
  const goIdx = log.findIndex(e => e[0] === 'go' && e[1] === '/s/sess10');
  assert.ok(wbIdx >= 0 && goIdx > wbIdx, 'whiteboardFirst.<id> is seeded before go()');
  assert.equal(store.get('ws.dashboard.whiteboardFirst.sess10'), '1');
  assert.equal(JSON.parse(store.get('ws.dashboard.newSession')).whiteboardOnly, true);
  assert.equal(JSON.parse(store.get('ws.dashboard.newSession')).whiteboardSidecar, true);
  assert.equal('whiteboardSidecarExplicit' in JSON.parse(store.get('ws.dashboard.newSession')), false, 'a default check sets no marker');
});

test('pre-router defaults OFF, toggles independently of whiteboard-only, and remembers after a successful 201', () => {
  const store = new Map(), log = [];
  let pending, reply;
  const base = {
    harness: 'claude', lead: true, available: true, approval_capabilities: {}, whiteboard_sidecar: true,
    user_message_pre_router: true, models: [{ id: 'opus' }], efforts: ['high'], permission_modes: ['auto']
  };
  const env = makeEnv({
    wsT: s => s,
    localStorage: {
      getItem: k => store.has(k) ? store.get(k) : null,
      setItem: (k, v) => { store.set(k, String(v)); log.push(['ls', k, String(v)]); }
    },
    tkFetch(path, opt, cb) { pending = cb; },
    railPost(path, body, cb) { log.push(['post', path, body]); reply = cb; }
  });
  env.c.go = href => log.push(['go', href]);
  const row = key => env.panelRow(key);
  const answer = hs => { const cb = pending; pending = null; assert.equal(typeof cb, 'function'); cb(200, { harnesses: hs }); };
  const posts = () => log.filter(e => e[0] === 'post');

  env.p.open('root', 'name', env.btn);
  answer([base]);
  assert.equal(row('userMessagePreRouter').attrs['aria-checked'], 'false', 'first use defaults pre-router OFF');
  assert.equal(row('whiteboardOnly').attrs['aria-checked'], 'true', 'whiteboard-only keeps its own default ON');
  row('whiteboardOnly').events.click({ target: row('whiteboardOnly') });
  row('userMessagePreRouter').events.click({ target: row('userMessagePreRouter') });
  assert.equal(row('whiteboardOnly').attrs['aria-checked'], 'false');
  assert.equal(row('userMessagePreRouter').attrs['aria-checked'], 'true', 'pre-router toggles while whiteboard-only is OFF');

  // A pre-router selection requires a fresh capability preflight.
  env.start.events.click({ target: env.start });
  assert.equal(posts().length, 0, 'pre-router waits for fresh support');
  answer([{ ...base, user_message_pre_router: false }]);
  assert.equal(posts().length, 0, 'lost pre-router support refuses creation');
  assert.match(env.find(env.p.el, e => e.cls === 'spnote err').textContent, /js\.controls\.changed/);
  assert.equal(row('userMessagePreRouter').attrs['aria-checked'], 'false', 'confirmed capability loss clears the selection');

  // Fresh draft, whiteboard-only OFF, pre-router ON: failures never persist, 201 remembers it.
  env.p.open('root', 'name', env.btn);
  answer([base]);
  row('whiteboardOnly').events.click({ target: row('whiteboardOnly') });
  row('userMessagePreRouter').events.click({ target: row('userMessagePreRouter') });
  assert.equal(row('whiteboardOnly').attrs['aria-checked'], 'false');
  assert.equal(row('userMessagePreRouter').attrs['aria-checked'], 'true');
  log.length = 0;
  env.start.events.click({ target: env.start });
  answer([base]);
  assert.equal(posts().length, 1);
  assert.equal(posts()[0][2].userMessagePreRouter, true, 'creation sends the independent pre-router mode');
  assert.equal(posts()[0][2].whiteboardFirst, false);
  reply(500, {}, 'fail');
  assert.equal(store.size, 0, 'failed creation never remembers the pre-router choice');

  log.length = 0;
  env.start.events.click({ target: env.start });
  answer([base]);
  assert.equal(posts().length, 1);
  assert.equal(posts()[0][2].userMessagePreRouter, true);
  reply(201, { id: 'sess-pr' });
  assert.equal(JSON.parse(store.get('ws.dashboard.newSession')).userMessagePreRouter, true);
  assert.equal(JSON.parse(store.get('ws.dashboard.newSession')).whiteboardOnly, false);

  // Reopening restores the remembered mode; grants still reset.
  env.p.open('root', 'name', env.btn);
  answer([base]);
  assert.equal(row('userMessagePreRouter').attrs['aria-checked'], 'true', 'last pre-router choice restores');
  assert.equal(row('whiteboardOnly').attrs['aria-checked'], 'false');

  // An unsupported daemon hides the card and omits the create field.
  env.p.open('root', 'name', env.btn);
  answer([{ ...base, user_message_pre_router: false }]);
  assert.equal(row('userMessagePreRouter').parentNode.hidden, true, 'unsupported daemon hides the pre-router card');
  log.length = 0;
  env.start.events.click({ target: env.start });
  assert.equal(posts().length, 1);
  assert.equal('userMessagePreRouter' in posts()[0][2], false, 'unsupported daemon never receives the field');
});

test('Claude import is blocked while pre-router is selected and keeps the selection', () => {
  const pending = [];
  const hs = [{
    harness: 'claude', lead: true, available: true, approval_capabilities: {}, whiteboard_sidecar: true,
    user_message_pre_router: true, models: [{ id: 'opus' }], efforts: ['high'], permission_modes: ['auto']
  }];
  const env = makeEnv({
    wsT: s => s,
    tkFetch(path, opt, cb) { pending.push(cb); }
  });
  const { p, btn, docEvents, find } = env;
  const importBtn = find(p.el, e => e.attrs['data-claude-import-trigger'] === '1');
  p.open('root', 'name', btn);
  pending.shift()(200, { harnesses: hs });
  const wb = env.panelRow('whiteboardOnly');
  wb.events.click({ target: wb });
  const pre = env.panelRow('userMessagePreRouter');
  pre.events.click({ target: pre });
  assert.equal(pre.attrs['aria-checked'], 'true');
  assert.equal(wb.attrs['aria-checked'], 'false');

  importBtn.events.click();
  assert.equal(docEvents.length, 0, 'blocked import dispatches no launch event');
  assert.equal(env.panelRow('userMessagePreRouter').attrs['aria-checked'], 'true', 'blocked import retains the selection');
  assert.equal(find(p.el, e => (e.cls || '').split(/\s+/).includes('d-sc-notice')).textContent, 'js.controls.import_unsupported');

  const pre2 = env.panelRow('userMessagePreRouter');
  pre2.events.click({ target: pre2 });
  assert.equal(pre2.attrs['aria-checked'], 'false');
  importBtn.events.click();
  assert.equal(docEvents.length, 1, 'turning pre-router off restores the existing import path');
  assert.equal(docEvents[0].type, 'ws:claude-import-open');
});

test('Agy lead keeps the pre-router mode available and sends it on create', () => {
  const pending = [], posts = [];
  const hs = [{
    harness: 'agy', lead: true, available: true, approval_capabilities: {}, whiteboard_sidecar: true,
    user_message_pre_router: true, models: [{ id: 'gemini-3-pro' }], efforts: ['high'], permission_modes: ['auto']
  }];
  const env = makeEnv({
    wsT: s => s,
    supChoices: { harnesses: hs },
    tkFetch(path, opt, cb) { pending.push(cb); },
    railPost(path, body, cb) { posts.push({ path, body, cb }); }
  });
  env.p.open('root', 'name', env.btn);
  pending.shift()(200, { harnesses: hs });
  env.pickHarness('agy');
  env.typeModel('gemini-3-pro');
  const pre = env.panelRow('userMessagePreRouter');
  assert.equal(pre.parentNode.hidden, false, 'Agy mode shows the pre-router card');
  assert.equal(pre.disabled, false);
  pre.events.click({ target: pre });
  assert.equal(pre.attrs['aria-checked'], 'true');
  env.start.events.click({ target: env.start });
  pending.shift()(200, { harnesses: hs });
  assert.equal(posts.length, 1);
  assert.equal(posts[0].body.harness, 'agy');
  assert.equal(posts[0].body.userMessagePreRouter, true);
  posts[0].cb(201, { id: 'agy-pr' });
});

test('creating a session never triggers post-navigation auto-rename (with label or blank), while manual rename remains intact', async () => {
  // 1. Blank/default label creation writes no rename intent to sessionStorage.
  const blankEnv = labelEnv();
  blankEnv.input.value = '   ';
  blankEnv.start.events.click({ target: blankEnv.start });
  blankEnv.answerPreflight();
  blankEnv.reply(201, { id: 'blank-sess' });
  assert.deepEqual(blankEnv.log, [['post', '/agents/leads'], ['go', '/s/blank-sess']]);
  assert.deepEqual(blankEnv.sessionWrites, []);

  // 2. Provided label creation posts the label and navigates without writing rename intent.
  const labeledEnv = labelEnv();
  labeledEnv.input.value = '초기 라벨';
  labeledEnv.start.events.click({ target: labeledEnv.start });
  labeledEnv.answerPreflight();
  labeledEnv.reply(201, { id: 'labeled-sess' });
  await new Promise(r => setImmediate(r));
  assert.deepEqual(labeledEnv.log, [['post', '/agents/leads'], ['go', '/s/labeled-sess']]);
  assert.deepEqual(labeledEnv.sessionWrites, []);

  // 3. Rail and shell lifecycle scripts carry no post-create auto-rename hook while keeping manual rename.
  const railSrc = readAssetSource('wsdashboard', 'dashboard-rail.js');
  const lifeSrc = readAssetSource('wsdashboard', 'dashboard.js');
  const actionsSrc = fs.readFileSync(__dirname + '/assets/dashboard-actions.js', 'utf8');
  assert.equal(/RENAME_NEW|railRenameNew|ws\.dashboard\.renameNew/.test(railSrc), false);
  assert.equal(/railRenameNew/.test(lifeSrc), false);
  assert.match(railSrc, /function railRename\(row\)/);
  assert.match(actionsSrc, /function labelStart\(ed\)/);
  assert.match(actionsSrc, /function labelHead\(sn\)/);
});

test('new lead defaults follow advertised metadata and retain saved native modes', () => {
  for (const [harness, modes, want] of [
    ['claude', ['default', 'auto'], 'auto'],
    ['codex', ['read-only', 'danger-full-access'], 'danger-full-access'],
    ['agy', ['default', 'bypass'], 'bypass'],
    ['werk', ['workspace-write', 'full-access'], 'full-access'],
    ['pi-rpc', [], ''],
    ['custom', ['review', 'run'], 'run'],
    ['codex', ['read-only'], 'read-only']
  ]) {
    for (const saved of [false, true]) {
      const h = { harness, lead: true, available: true, permission_modes: modes, models: [], efforts: [] };
      if (harness === 'custom') h.default_permission_mode = 'run';
      const raw = JSON.stringify({ harness, harnesses: { [harness]: { mode: saved ? modes[0] : 'unavailable' } } });
      const env = makeEnv({ supChoices: { harnesses: [h] }, localStorage: { getItem: () => raw, setItem() {} } });
      env.p.open('root', 'name', env.btn);
      assert.equal(env.checkedMode(), saved ? modes[0] || '' : want, harness);
    }
  }
});

test('claude import bottom-right trigger dispatches exact launch spec for normal and full-permission flows', () => {
  const pending = [], posts = [];
  const levels = ['read-only', 'workdir-write', 'full'];
  const hs = [
    { harness: 'claude', lead: true, available: true, models: [{ id: 'opus' }], efforts: ['high'], permission_modes: ['auto', 'plan'], permission_levels: levels, approval_capabilities: { native_classification: true } },
    { harness: 'codex', lead: true, available: true, models: [{ id: 'gpt-5' }], efforts: ['low', 'high'], permission_modes: ['read-only'], permission_levels: levels }
  ];
  const tiers = [
    { name: 'deep', bundle: 'deep-bundle', trace: 'deep', harness: 'codex', model: 'gpt-5', effort: 'high' }
  ];
  const env = makeEnv({
    wsT: s => s,
    tkFetch(path, opt, cb) { pending.push(cb); },
    railPost(path, body, cb) { posts.push({ path, body, cb }); }
  });
  const { p, btn, dialogs, docEvents, find } = env;
  const importBtn = find(p.el, e => e.attrs['data-claude-import-trigger'] === '1');
  const footAux = importBtn && importBtn.parentNode;
  assert.ok(importBtn, 'claude import trigger exists');
  assert.equal(importBtn.attrs['data-testid'], 'ns-claude-import-btn');
  assert.equal(footAux.cls, 'ns-ft-aux', 'trigger sits in the footer bar beside the warning badge');
  assert.equal(footAux.parentNode.cls, 'ns-ft');
  assert.equal(footAux.children[0], importBtn);
  assert.equal(footAux.children[1].cls, 'ns-cta-warn');

  p.open('/work/demo', 'demo', btn);
  assert.equal(importBtn.disabled, true, 'disabled while choices are loading');
  pending.shift()(200, { harnesses: hs, tiers });
  assert.equal(importBtn.disabled, false);

  // Configure tier, label, isolation, and opt-in flags for a normal (workdir-write) import on codex.
  const labelIn = find(p.el, e => e.attrs['data-session-label']);
  const isoSw = find(p.el, e => e.attrs['data-iso-switch']);
  const convSw = env.panelRow('convHistory');
  env.pickTier('deep');
  p.level = 'workdir-write';
  isoSw.events.click();
  convSw.events.click({ target: convSw });
  labelIn.value = '  Carried context  ';

  importBtn.events.click();
  assert.equal(posts.length, 0, 'import trigger does not POST /agents/leads directly');
  assert.equal(docEvents.length, 1);
  assert.equal(docEvents[0].type, 'ws:claude-import-open');
  assert.equal(docEvents[0].detail.root, '/work/demo');
  assert.deepEqual({ ...docEvents[0].detail.launch }, {
    root: '/work/demo',
    harness: 'codex',
    provider: '',
    model: 'gpt-5',
    effort: 'high',
    label: 'Carried context',
    permission_level: 'workdir-write',
    permission_full_ack: false,
    approval_strategy: '',
    permission_mode: '',
    isolation: true,
    whiteboard_first: true,
    conversation_history: true,
    dashboard_control: false,
    tier_bundle: 'deep-bundle'
  });

  // Auto approval strategy on claude maps to workdir-write + native_auto.
  docEvents.length = 0;
  env.pickHarness('claude');
  p.level = 'auto';
  importBtn.events.click();
  assert.equal(docEvents.length, 1);
  assert.equal(docEvents[0].detail.launch.harness, 'claude');
  assert.equal(docEvents[0].detail.launch.permission_level, 'workdir-write');
  assert.equal(docEvents[0].detail.launch.approval_strategy, 'native_auto');
  assert.equal(docEvents[0].detail.launch.permission_mode, '');

  // Full permission: opens confirmation dialog first; Cancel dispatches nothing.
  docEvents.length = 0;
  p.level = 'full';
  importBtn.events.click();
  assert.equal(docEvents.length, 0, 'full permission must not dispatch before confirmation');
  const dlg = dialogs[0];
  assert.ok(dlg && dlg.open, 'full permission confirmation dialog opened');
  const cancelDlg = dlg.children[4].children[0];
  cancelDlg.events.click();
  assert.equal(dlg.open, false);
  assert.equal(docEvents.length, 0, 'cancelling full-permission dialog dispatches nothing');

  // Full permission: confirming dispatches with permission_full_ack: true.
  importBtn.events.click();
  assert.ok(dlg.open);
  const box = dlg.children[3].children[0];
  const grant = dlg.children[4].children[1];
  box.checked = true;
  box.events.change();
  grant.events.click();
  assert.equal(docEvents.length, 1);
  assert.equal(docEvents[0].type, 'ws:claude-import-open');
  assert.equal(docEvents[0].detail.launch.permission_level, 'full');
  assert.equal(docEvents[0].detail.launch.permission_full_ack, true);
  assert.equal(docEvents[0].detail.launch.approval_strategy, '');
  assert.equal(docEvents[0].detail.launch.permission_mode, '');
});

test('new session resets high-impact grants, persists modes, discovers plugins, and sends supported grants after preflight', async () => {
  const pending = [], posts = [], store = new Map();
  const hs = [{
    harness: 'claude', lead: true, available: true, models: [{ id: 'opus' }], efforts: ['high'], permission_modes: ['auto'],
    approval_capabilities: {}, whiteboard_sidecar: true, dashboard_control: true, computer_use_access: true, curl_slots: true
  }];
  const plugins = [{ plugin_id: 'plug-a', display_name: 'Plug A', status: 'ready' }];
  const env = makeEnv({
    supChoices: { harnesses: hs, tiers: [] },
    plugins,
    localStorage: { getItem: k => store.has(k) ? store.get(k) : null, setItem: (k, v) => store.set(k, String(v)) },
    tkFetch(path, opt, cb) { assert.equal(path, '/support/choices'); pending.push(cb); },
    railPost(path, body, cb) { posts.push({ path, body, cb }); }
  });
  const row = k => env.panelRow(k);
  const click = k => { const r = row(k); assert.ok(r, 'panel row ' + k); r.events.click({ target: r, isTrusted: true }); };
  store.set('ws.dashboard.newSession', JSON.stringify({
    harness: 'claude', harnesses: {}, whiteboardOnly: true, whiteboardSidecar: true,
    dashboardControl: true, convHistory: true, computerUse: true, curlAccess: true, curlSlotGrants: ['gh:ci'], extChat: ['plug-a']
  }));
  env.p.open('root', 'name', env.btn);
  assert.equal(pending.length, 1);
  pending.shift()(200, { harnesses: hs, tiers: [] });
  await settle();
  assert.equal(env.fetchCalls.filter(c => c.url === '/api/ext/chat/plugins').length, 1, 'discovers plugins on open');
  assert.equal(row('whiteboardOnly').getAttribute('aria-checked'), 'true');
  assert.equal(row('whiteboardSidecar').getAttribute('aria-checked'), 'true', 'mode preferences restore');
  for (const key of ['dashboardControl', 'convHistory', 'computerUse']) {
    assert.equal(row(key).getAttribute('aria-checked'), 'false', key + ' resets OFF on open');
  }
  click('dashboardControl'); click('convHistory'); click('computerUse');
  assert.equal(row('dashboardControl').getAttribute('aria-checked'), 'true');
  assert.equal(row('convHistory').getAttribute('aria-checked'), 'true');
  assert.equal(row('computerUse').getAttribute('aria-checked'), 'true');
  assert.equal(env.controlsHost.querySelector('.d-sc-curl').hidden, false);
  click('extChat');
  const plugin = env.controlsHost.querySelector('[data-plugin-id="plug-a"]');
  assert.ok(plugin, 'plugin row appears');
  plugin.dispatchEvent({ type: 'click', bubbles: true });
  assert.equal(plugin.getAttribute('aria-checked'), 'true');
  env.start.events.click({ target: env.start });
  await settle();
  assert.equal(posts.length, 0, 'native grants wait for fresh support');
  assert.equal(pending.length, 1);
  pending.shift()(200, { harnesses: hs, tiers: [] });
  assert.equal(posts.length, 1);
  assert.equal(posts[0].path, '/agents/leads');
  const body = posts[0].body;
  assert.equal(body.dashboardControl, true);
  assert.equal(body.computerUseAccess, true);
  assert.equal('curlAccess' in body, false);
  assert.deepEqual(Array.from(body.curlSlotGrants), []);
  assert.equal(body.whiteboardSidecar, true);
  assert.equal(body.convHistoryAccess, true);
  assert.deepEqual(JSON.parse(JSON.stringify(body.extChatAccess)), ['plug-a']);
  assert.equal(body.whiteboardFirst, true);
  posts[0].cb(201, { id: 'sess-grants' }, '');
  const saved = JSON.parse(store.get('ws.dashboard.newSession'));
  assert.equal(saved.whiteboardOnly, true);
  assert.equal(saved.whiteboardSidecar, true);
  for (const key of ['dashboardControl', 'convHistory', 'computerUse', 'curlAccess', 'curlSlotGrants', 'extChat']) {
    assert.equal(key in saved, false, key + ' is never persisted');
  }
  env.p.open('root', 'name', env.btn);
  pending.shift()(200, { harnesses: hs, tiers: [] });
  await settle();
  assert.equal(row('whiteboardOnly').getAttribute('aria-checked'), 'true');
  assert.equal(row('whiteboardSidecar').getAttribute('aria-checked'), 'true');
  assert.equal(row('dashboardControl').getAttribute('aria-checked'), 'false');
  assert.equal(row('convHistory').getAttribute('aria-checked'), 'false');
  assert.equal(row('computerUse').getAttribute('aria-checked'), 'false');
  click('extChat');
  assert.equal(env.controlsHost.querySelector('[data-plugin-id="plug-a"]').getAttribute('aria-checked'), 'false', 'chat grants reset on reopen');
  assert.equal(env.fetchCalls.filter(c => c.url === '/api/ext/chat/plugins').length, 3, 'discovery repeats per open and before an extChat preflight');
});

test('new session refuses unsupported grants and keeps the plain request fast', async () => {
  const pending = [], posts = [];
  const hs = [{
    harness: 'claude', lead: true, available: true, models: [{ id: 'opus' }], efforts: ['high'], permission_modes: ['auto'],
    approval_capabilities: {}, whiteboard_sidecar: false, dashboard_control: false, computer_use_access: false, curl_slots: false
  }];
  const env = makeEnv({
    supChoices: { harnesses: hs, tiers: [] },
    tkFetch(path, opt, cb) { assert.equal(path, '/support/choices'); pending.push(cb); },
    railPost(path, body, cb) { posts.push({ path, body, cb }); }
  });
  const row = k => env.panelRow(k);
  env.p.open('root', 'name', env.btn);
  pending.shift()(200, { harnesses: hs, tiers: [] });
  await settle();
  assert.equal(row('dashboardControl').disabled, true);
  assert.equal(row('computerUse').disabled, true);
  assert.equal(env.controlsHost.querySelector('.d-sc-curl').hidden, true);
  assert.equal(row('whiteboardSidecar').disabled, true);
  for (const key of ['dashboardControl', 'computerUse', 'whiteboardSidecar']) {
    const r = row(key);
    r.events.click({ target: r, isTrusted: true });
    assert.equal(r.getAttribute('aria-checked'), 'false', key + ' refuses unsupported enable');
  }
  env.start.events.click({ target: env.start });
  assert.equal(pending.length, 0, 'plain creation skips the support preflight');
  assert.equal(posts.length, 1);
  const body = posts[0].body;
  assert.equal(body.convHistoryAccess, false);
  assert.equal(body.whiteboardFirst, true);
  assert.equal(body.dashboardControl, false);
  assert.equal(body.computerUseAccess, false);
  assert.equal('curlAccess' in body, false);
  assert.equal(body.whiteboardSidecar, false);
  assert.deepEqual(JSON.parse(JSON.stringify(body.extChatAccess)), []);
});

test('new session capability loss during confirmation clears grants and refuses without posting', async () => {
  const pending = [], posts = [];
  const supported = {
    harness: 'claude', lead: true, available: true, models: [{ id: 'opus' }], efforts: ['high'], permission_modes: ['auto'],
    approval_capabilities: {}, whiteboard_sidecar: true, dashboard_control: true, computer_use_access: true, curl_slots: true
  };
  const lost = { ...supported, whiteboard_sidecar: false, dashboard_control: false, computer_use_access: false, curl_slots: false };
  const env = makeEnv({
    supChoices: { harnesses: [supported], tiers: [] },
    tkFetch(path, opt, cb) { assert.equal(path, '/support/choices'); pending.push(cb); },
    railPost(path, body, cb) { posts.push({ path, body, cb }); }
  });
  const row = k => env.panelRow(k);
  const click = k => { const r = row(k); r.events.click({ target: r, isTrusted: true }); };
  env.p.open('root', 'name', env.btn);
  pending.shift()(200, { harnesses: [supported], tiers: [] });
  await settle();
  assert.equal(row('whiteboardSidecar').getAttribute('aria-checked'), 'true', 'the sidecar defaults ON');
  // Uncheck and re-check the default so the sidecar is an explicit choice.
  click('dashboardControl'); click('whiteboardSidecar'); click('whiteboardSidecar'); click('computerUse');
  assert.equal(row('dashboardControl').getAttribute('aria-checked'), 'true');
  assert.equal(row('whiteboardSidecar').getAttribute('aria-checked'), 'true');
  assert.equal(env.controlsHost.querySelector('.d-sc-curl').hidden, false);
  env.start.events.click({ target: env.start });
  assert.equal(posts.length, 0);
  assert.equal(pending.length, 1);
  pending.shift()(200, { harnesses: [lost], tiers: [] });
  assert.equal(posts.length, 0, 'lost support never posts a downgraded launch');
  assert.equal(env.p.busy, false);
  assert.match(env.find(env.p.el, e => e.cls === 'spnote err').textContent, /js\.controls\.changed/);
  assert.equal(row('dashboardControl').getAttribute('aria-checked'), 'false');
  assert.equal(row('whiteboardSidecar').getAttribute('aria-checked'), 'false');
  assert.equal(row('computerUse').getAttribute('aria-checked'), 'false');
  assert.equal(row('dashboardControl').disabled, true);
  assert.equal(env.controlsHost.querySelector('.d-sc-curl').hidden, true);
});

test('new session binds remote desktop control to an offered SSH profile and launches the pair after preflight', async () => {
  const pending = [], posts = [];
  const profiles = [{ name: 'wsl-build', host: 'pc.lan', os: 'windows' }, { name: 'mac-mini', host: 'mini.lan' }];
  const hs = [{
    harness: 'claude', lead: true, available: true, models: [{ id: 'opus' }], efforts: ['high'], permission_modes: ['auto'],
    approval_capabilities: {}, computer_use_access: true, curl_slots: true,
    computer_use_remote_access: true, computer_use_remote_profiles: profiles
  }];
  const env = makeEnv({
    supChoices: { harnesses: hs, tiers: [] },
    tkFetch(path, opt, cb) { assert.equal(path, '/support/choices'); pending.push(cb); },
    railPost(path, body, cb) { posts.push({ path, body, cb }); }
  });
  const row = k => env.panelRow(k);
  const picker = () => env.controlsHost.querySelector('[data-remote-profiles]');
  const option = name => env.controlsHost.querySelector('[data-remote-profile="' + name + '"]');
  const pick = name => { picker().value = name; picker().dispatchEvent({ type: 'change', bubbles: true }); };
  env.p.open('root', 'name', env.btn);
  pending.shift()(200, { harnesses: hs, tiers: [] });
  await settle();
  assert.equal(row('hiring'), null, 'the New Session draft never shows Hiring');
  assert.equal(row('computerUseRemote').parentNode.hidden, false);
  assert.equal(row('computerUseRemote').getAttribute('aria-checked'), 'false', 'remote control resets OFF on open');
  assert.equal(row('computerUseRemote').disabled, true, 'two profiles and no pick');
  assert.equal(picker().tag, 'select', 'the draft picks the profile with a select');
  assert.ok(option('wsl-build') && option('mac-mini'), 'both offered profiles render');
  assert.equal(picker().value, '', 'no pick shows the placeholder');
  pick('mac-mini');
  assert.equal(picker().value, 'mac-mini');
  assert.equal(row('computerUseRemote').getAttribute('aria-checked'), 'false', 'a pick never grants');
  row('computerUseRemote').events.click({ target: row('computerUseRemote') });
  assert.equal(row('computerUseRemote').getAttribute('aria-checked'), 'true');
  assert.equal(row('computerUse').getAttribute('aria-checked'), 'false', 'the local bit stays separate');
  env.start.events.click({ target: env.start });
  await settle();
  assert.equal(posts.length, 0, 'the remote grant waits for fresh support');
  pending.shift()(200, { harnesses: hs, tiers: [] });
  assert.equal(posts.length, 1);
  const body = posts[0].body;
  assert.equal(body.computerUseRemoteAccess, true);
  assert.equal(body.computerUseRemoteProfile, 'mac-mini');
  assert.equal(body.computerUseAccess, false);
  posts[0].cb(201, { id: 'sess-remote' }, '');

  // The bound profile leaves the config before confirmation: refused, nothing switched.
  env.p.open('root', 'name', env.btn);
  pending.shift()(200, { harnesses: hs, tiers: [] });
  await settle();
  pick('mac-mini');
  row('computerUseRemote').events.click({ target: row('computerUseRemote') });
  env.start.events.click({ target: env.start });
  await settle();
  const lost = [{ ...hs[0], computer_use_remote_profiles: [profiles[0]] }];
  pending.shift()(200, { harnesses: lost, tiers: [] });
  assert.equal(posts.length, 1, 'a vanished profile never posts');
  assert.match(env.find(env.p.el, e => e.cls === 'spnote err').textContent, /js\.controls\.changed/);
  assert.equal(row('computerUseRemote').getAttribute('aria-checked'), 'false');
  assert.equal(option('mac-mini'), null);
  assert.ok(option('wsl-build'));
  assert.equal(picker().value, '', 'never moved to the remaining profile');
});

test('new session on an old daemon hides remote control and omits its launch fields', async () => {
  const pending = [], posts = [];
  const hs = [{
    harness: 'claude', lead: true, available: true, models: [{ id: 'opus' }], efforts: ['high'], permission_modes: ['auto'],
    approval_capabilities: {}, computer_use_access: true
  }];
  const env = makeEnv({
    supChoices: { harnesses: hs, tiers: [] },
    tkFetch(path, opt, cb) { pending.push(cb); },
    railPost(path, body, cb) { posts.push({ path, body, cb }); }
  });
  const row = k => env.panelRow(k);
  env.p.open('root', 'name', env.btn);
  pending.shift()(200, { harnesses: hs, tiers: [] });
  await settle();
  assert.equal(row('computerUseRemote').parentNode.hidden, true);
  row('computerUseRemote').events.click({ target: row('computerUseRemote') });
  row('computerUse').events.click({ target: row('computerUse') });
  env.start.events.click({ target: env.start });
  await settle();
  pending.shift()(200, { harnesses: hs, tiers: [] });
  assert.equal(posts.length, 1);
  const body = posts[0].body;
  assert.equal(body.computerUseAccess, true);
  assert.equal('computerUseRemoteAccess' in body, false);
  assert.equal('computerUseRemoteProfile' in body, false);
});

test('Claude import keeps selected HTTP auth slots and waits for their removal', async () => {
  const pending = [];
  const hs = [{
    harness: 'claude', lead: true, available: true, approval_capabilities: {}, curl_slots: true,
    models: [{ id: 'opus' }], efforts: ['high'], permission_modes: ['auto']
  }];
  const env = makeEnv({
    fetch: async url => ({ ok: true, json: async () => String(url) === '/api/http-auth/slots'
      ? { slots: [{ id: 'gh:ci', slot: 'ci', target_url: 'https://api.github.com/', visibility: 'explicit-grant', auth_method: 'bearer' }] }
      : { plugins: [] } }),
    wsT: s => s,
    tkFetch(path, opt, cb) { pending.push(cb); }
  });
  const { p, btn, docEvents, find } = env;
  const importBtn = find(p.el, e => e.attrs['data-claude-import-trigger'] === '1');
  p.open('root', 'name', btn);
  pending.shift()(200, { harnesses: hs });
  await settle();
  assert.equal(env.controlsHost.querySelector('[data-control="curlAccess"]'), null);
  const slot = () => env.controlsHost.querySelector('[data-curl-slot="gh:ci"]');
  slot().dispatchEvent({ type: 'click', bubbles: true, isTrusted: true });
  assert.equal(slot().attrs['aria-checked'], 'true');

  importBtn.events.click();
  assert.equal(docEvents.length, 0, 'blocked import dispatches no launch event');
  assert.equal(slot().attrs['aria-checked'], 'true', 'blocked import retains the selected grant');
  assert.equal(find(p.el, e => (e.cls || '').split(/\s+/).includes('d-sc-notice')).textContent, 'js.controls.import_unsupported');

  slot().dispatchEvent({ type: 'click', bubbles: true, isTrusted: true });
  assert.equal(slot().attrs['aria-checked'], 'false');
  importBtn.events.click();
  assert.equal(docEvents.length, 1, 'removing the last slot restores Claude import');
  assert.equal(docEvents[0].type, 'ws:claude-import-open');
});

test('new session chat selection rediscovers plugins before the support preflight', async () => {
  const pending = [], posts = [];
  const hs = [{ harness: 'claude', lead: true, available: true, models: [{ id: 'opus' }], efforts: ['high'], permission_modes: ['auto'], approval_capabilities: {} }];
  const response = data => ({ ok: true, status: 200, async json() { return data; }, async text() { return JSON.stringify(data); } });
  let pluginFetches = 0, releaseSecond;
  const fetchImpl = url => {
    if (String(url) === '/api/ext/chat/plugins') {
      pluginFetches++;
      if (pluginFetches === 1) return Promise.resolve(response({ plugins: [{ plugin_id: 'plug-a' }] }));
      return new Promise(resolve => { releaseSecond = () => resolve(response({ plugins: [{ plugin_id: 'plug-a' }] })); });
    }
    return Promise.resolve(response({}));
  };
  const env = makeEnv({
    supChoices: { harnesses: hs, tiers: [] },
    fetch: fetchImpl,
    tkFetch(path, opt, cb) { assert.equal(path, '/support/choices'); pending.push(cb); },
    railPost(path, body, cb) { posts.push({ path, body, cb }); }
  });
  const row = k => env.panelRow(k);
  env.p.open('root', 'name', env.btn);
  pending.shift()(200, { harnesses: hs, tiers: [] });
  await settle();
  assert.equal(pluginFetches, 1);
  const ext = row('extChat'); ext.events.click({ target: ext });
  const plugin = env.controlsHost.querySelector('[data-plugin-id="plug-a"]');
  plugin.dispatchEvent({ type: 'click', bubbles: true });
  env.start.events.click({ target: env.start });
  assert.equal(pluginFetches, 2, 'launch rediscovers plugins for the selected chat grant');
  assert.equal(pending.length, 0, 'preflight waits for fresh plugin discovery');
  assert.equal(posts.length, 0);
  releaseSecond();
  await settle();
  assert.equal(pending.length, 1, 'preflight runs after discovery');
  pending.shift()(200, { harnesses: hs, tiers: [] });
  assert.equal(posts.length, 1);
  assert.deepEqual(JSON.parse(JSON.stringify(posts[0].body.extChatAccess)), ['plug-a']);
});

test('new session labels and bundle provenance require fresh modern metadata and refuse stale responses', async () => {
  const pending = [], posts = [];
  const legacy = { harness: 'claude', lead: true, available: true, models: [{ id: 'opus' }], efforts: ['high'], permission_modes: ['auto'] };
  const modern = { ...legacy, approval_capabilities: {} };
  const tiers = [{ name: 'tier-a', bundle: 'bundle-a', tier_bundle_tier: 'small', harness: 'claude', model: 'opus', effort: 'high' }];
  const env = makeEnv({
    supChoices: { harnesses: [legacy], tiers: [] },
    tkFetch(path, opt, cb) { assert.equal(path, '/support/choices'); pending.push(cb); },
    railPost(path, body, cb) { posts.push({ path, body, cb }); }
  });
  const labelIn = env.find(env.p.el, e => e.attrs['data-session-label']);
  env.p.open('root', 'name', env.btn);
  pending.shift()(200, { harnesses: [legacy], tiers: [] });
  await settle();
  labelIn.value = 'Carry';
  env.start.events.click({ target: env.start });
  assert.equal(posts.length, 0);
  assert.equal(pending.length, 1);
  pending.shift()(200, { harnesses: [legacy], tiers: [] });
  assert.equal(posts.length, 0, 'v0.55.0-style metadata refuses label without bundle evidence');
  assert.match(env.find(env.p.el, e => e.cls === 'spnote err').textContent, /js\.controls\.label_unsupported/);

  env.p.open('root', 'name', env.btn);
  pending.shift()(200, { harnesses: [modern], tiers: [] });
  await settle();
  labelIn.value = 'Carry';
  env.start.events.click({ target: env.start });
  pending.shift()(200, { harnesses: [modern], tiers: [] });
  assert.equal(posts.length, 1);
  assert.equal(posts[0].body.label, 'Carry');
  posts[0].cb(201, { id: 'sess-label' }, '');

  env.p.open('root', 'name', env.btn);
  pending.shift()(200, { harnesses: [legacy], tiers });
  await settle();
  env.pickTier('tier-a');
  labelIn.value = 'Carry';
  env.start.events.click({ target: env.start });
  pending.shift()(200, { harnesses: [legacy], tiers });
  assert.equal(posts.length, 2, 'offered bundle metadata authorizes label');
  assert.equal(posts[1].body.label, 'Carry');
  assert.equal(posts[1].body.tier_bundle, 'bundle-a');
  assert.equal(posts[1].body.tier_bundle_tier, 'small');
  posts[1].cb(201, { id: 'sess-tier' }, '');

  env.p.open('root', 'name', env.btn);
  pending.shift()(200, { harnesses: [modern], tiers });
  await settle();
  env.pickTier('tier-a');
  env.start.events.click({ target: env.start });
  pending.shift()(200, { harnesses: [modern], tiers: [{ name: 'tier-a', bundle: 'bundle-a' }] });
  assert.equal(posts.length, 2, 'pre-v0.55.9 response rejects tier_bundle_tier');
  assert.match(env.find(env.p.el, e => e.cls === 'spnote err').textContent, /js\.controls\.changed/);
  env.p.open('root', 'name', env.btn);
  pending.shift()(200, { harnesses: [modern], tiers });
  await settle();
  env.pickTier('tier-a');
  env.start.events.click({ target: env.start });
  pending.shift()(200, { harnesses: [modern], tiers });
  assert.equal(posts.length, 3);
  assert.equal(posts[2].body.tier_bundle, 'bundle-a');
  assert.equal(posts[2].body.tier_bundle_tier, 'small');
});

test('workflow mode selector gates on capability, reads workspace default, resets on reopen, and disables wsflow on plain folders', async () => {
  const store = new Map(), posts = [], fetchedUrls = [];
  let pending, reply, snapHandler = () => Promise.resolve({ ok: false, status: 404, async json() { return null; } });
  const baseH = {
    harness: 'claude', lead: true, available: true, approval_capabilities: {},
    workflow_mode: true, models: [{ id: 'opus' }], efforts: ['high'], permission_modes: ['auto'],
    permission_levels: ['read-only', 'workdir-write']
  };
  const legacyH = { ...baseH };
  delete legacyH.workflow_mode;
  const env = makeEnv({
    wsT: (k, ...a) => a.length ? `${k}(${a.join(',')})` : k,
    localStorage: {
      getItem: k => store.has(k) ? store.get(k) : null,
      setItem: (k, v) => store.set(k, String(v))
    },
    fetch(url, init) {
      fetchedUrls.push({ url: String(url), init });
      if (String(url) === '/api/ext/chat/plugins') return Promise.resolve({ ok: true, status: 200, async json() { return { plugins: [] }; } });
      return snapHandler(String(url), init);
    },
    tkFetch(path, opt, cb) { pending = cb; },
    railPost(path, body, cb) { posts.push({ path, body }); reply = cb; }
  });
  // Load real leadBody semantics so we verify exact wire field emission.
  env.c.WsRail.leadBody = (root, f) => {
    const body = { root, harness: String(f.harness || ''), plugin_isolation: f.isolation === 'isolated' ? 'isolated' : 'default' };
    if (f.level) body.permission_level = String(f.level);
    else if (f.mode) body.permission_mode = String(f.mode);
    if (f && typeof f.workflowMode === 'string' && f.workflowMode) body.workflow_mode = f.workflowMode;
    return body;
  };
  env.win.WsWorkflowModeUI = {
    projectSnapshotUrl(info) {
      if (!info || !info.target) return '';
      return '/api/config/snapshot?scope=project&target=' + encodeURIComponent(info.target) + (info.worktree ? '&worktree=' + encodeURIComponent(info.worktree) : '');
    },
    effectiveMode(snap) { return snap && snap.workspace_workflow_mode && snap.workspace_workflow_mode.effective_mode || 'wsflow'; },
    isPlainFolderFallback(snap) {
      const ws = snap && snap.workspace_workflow_mode;
      return Boolean(ws && ws.fallback === true && ws.fallback_reason === 'non_git_workspace');
    }
  };
  const wmSec = env.find(env.p.el, e => e.cls.split(/\s+/).includes('ns-wm'));
  const wmSeg = wmSec && wmSec.querySelector('[role="radiogroup"]');
  const wmBtn = val => wmSeg.children.find(b => b.attrs['data-wm'] === val);
  const wmHint = env.find(wmSec, e => e.cls.split(/\s+/).includes('ns-wm-hint'));
  const click = el => el.events.click({ target: el });
  const answerChoices = hs => { const cb = pending; pending = null; cb(200, { harnesses: hs }); };
  const makeBtn = (plain) => {
    const rws = env.doc.createElement('div'); rws.className = 'rws';
    const bar = env.doc.createElement('div'); bar.className = 'wsbar';
    const proj = env.doc.createElement('button'); proj.setAttribute('data-scope-entry', 'project'); proj.setAttribute('data-settings-target', '/proj');
    bar.appendChild(proj); rws.appendChild(bar);
    const rwt = env.doc.createElement('div'); rwt.className = 'rwt';
    const repo = env.doc.createElement('button'); repo.setAttribute('data-scope-entry', 'repo'); repo.setAttribute('data-settings-target', '/proj/wt');
    rwt.appendChild(repo);
    const b = env.doc.createElement('button');
    b.setAttribute('data-name', 'demo');
    b.setAttribute('data-branch', plain ? '' : 'main');
    if (plain) b.setAttribute('data-plain-folder', '1');
    (plain ? rws : rwt).appendChild(b);
    if (!plain) rws.appendChild(rwt);
    return b;
  };

  // 1. Daemon without workflow_mode capability hides selector and omits wire field.
  const gitBtn = makeBtn(false);
  env.p.open('/proj/wt', 'demo', gitBtn);
  assert.equal(wmSec.hidden, true, 'hidden while choices are loading');
  answerChoices([legacyH]);
  assert.equal(wmSec.hidden, true, 'hidden when daemon omits workflow_mode');
  assert.equal(env.p.el.classList.contains('ns-has-wm'), false);
  env.p.level = '';
  click(env.start);
  assert.equal(posts.length, 1);
  assert.equal('workflow_mode' in posts[0].body, false);
  reply(201, { id: 's-legacy' });

  // 2. Capable daemon fetches snapshot (without session param), displays dynamic default,
  //    omits workflow_mode on default, and sends explicit value on both endpoints.
  snapHandler = () => Promise.resolve({
    ok: true, status: 200,
    async json() { return { workspace_workflow_mode: { effective_mode: 'wsflow', fallback: false, fallback_reason: '' } }; }
  });
  env.p.open('/proj/wt', 'demo', gitBtn);
  answerChoices([baseH]);
  await settle();
  const snapUrl = fetchedUrls.filter(u => u.url.startsWith('/api/config/snapshot')).pop().url;
  assert.equal(snapUrl.includes('session='), false, 'snapshot request must omit session param');
  assert.equal(wmSec.hidden, false);
  assert.equal(env.p.el.classList.contains('ns-has-wm'), true);
  assert.equal(wmBtn('').textContent, 'js.lead.workflow_mode.default(js.workflow.mode.wsflow.title)');
  assert.equal(wmBtn('').attrs['aria-checked'], 'true');
  assert.equal(wmBtn('wsflow').disabled, false);
  assert.equal(wmHint.hidden, true);

  // Default selected omits workflow_mode on POST /agents/leads.
  posts.length = 0;
  env.p.level = '';
  click(env.start);
  assert.equal(posts[0].path, '/agents/leads');
  assert.equal('workflow_mode' in posts[0].body, false);
  reply(201, { id: 's-def' });

  // Explicit "vanilla" sent on POST /agents/leads and never saved to localStorage.
  env.p.open('/proj/wt', 'demo', gitBtn);
  answerChoices([baseH]);
  await settle();
  wmSeg.dispatchEvent({ type: 'click', bubbles: true, target: wmBtn('vanilla') });
  assert.equal(wmBtn('vanilla').attrs['aria-checked'], 'true');
  posts.length = 0;
  env.p.level = '';
  click(env.start);
  assert.equal(posts.length, 0, 'explicit workflow_mode waits for fresh capability preflight');
  answerChoices([baseH]);
  assert.equal(posts[0].path, '/agents/leads');
  assert.equal(posts[0].body.workflow_mode, 'vanilla');
  reply(201, { id: 's-van' });
  const saved = JSON.parse(store.get('ws.dashboard.newSession'));
  assert.equal('workflowMode' in saved, false, 'workflowMode is never persisted to localStorage');
  assert.equal('workflow_mode' in saved, false);

  // Capability loss in leadPreflight refuses explicit vanilla (without and with permission level).
  const errEl = env.find(env.p.el, e => e.cls === 'spnote err');
  for (const level of ['', 'read-only']) {
    env.p.open('/proj/wt', 'demo', gitBtn);
    answerChoices([baseH]);
    await settle();
    wmSeg.dispatchEvent({ type: 'click', bubbles: true, target: wmBtn('vanilla') });
    assert.equal(wmBtn('vanilla').attrs['aria-checked'], 'true');
    posts.length = 0;
    env.p.level = level;
    click(env.start);
    assert.equal(posts.length, 0, 'preflight gates explicit vanilla before POST');
    answerChoices([legacyH]);
    assert.equal(posts.length, 0, `capability loss refuses explicit vanilla (level=${level || 'none'})`);
    assert.match(errEl.textContent, /js\.controls\.changed/);
    assert.equal(wmSec.hidden, true, 'lost capability hides workflow mode selector');
    assert.equal(env.p.workflowMode, '', 'lost capability clears explicit workflowMode');
    // Workspace default omits workflow_mode and still posts cleanly.
    env.p.level = '';
    click(env.start);
    assert.equal(posts.length, 1, 'workspace default still posts after capability loss');
    assert.equal('workflow_mode' in posts[0].body, false);
    reply(201, { id: `s-loss-def-${level || 'none'}` });
  }

  // Claude Import is blocked while explicit workflow_mode is selected; switching back clears notice.
  const importBtn = env.find(env.p.el, e => e.attrs['data-claude-import-trigger'] === '1');
  env.p.open('/proj/wt', 'demo', gitBtn);
  answerChoices([baseH]);
  await settle();
  env.docEvents.length = 0;
  wmSeg.dispatchEvent({ type: 'click', bubbles: true, target: wmBtn('vanilla') });
  importBtn.events.click();
  assert.equal(env.docEvents.length, 0, 'blocked import dispatches no ws:claude-import-open event');
  assert.equal(env.find(env.p.el, e => (e.cls || '').split(/\s+/).includes('d-sc-notice')).textContent, 'js.controls.import_unsupported');
  assert.equal(wmBtn('vanilla').attrs['aria-checked'], 'true', 'blocked import retains workflow mode selection');
  wmSeg.dispatchEvent({ type: 'click', bubbles: true, target: wmBtn('') });
  assert.equal(env.find(env.p.el, e => (e.cls || '').split(/\s+/).includes('d-sc-notice')).textContent, '', 'switching back to default clears import notice');
  importBtn.events.click();
  assert.equal(env.docEvents.length, 1, 'workspace default restores Claude import');
  assert.equal(env.docEvents[0].type, 'ws:claude-import-open');

  // Reopening always resets to workspace default even after an explicit vanilla start.
  env.p.open('/proj/wt', 'demo', gitBtn);
  answerChoices([baseH]);
  await settle();
  assert.equal(wmBtn('').attrs['aria-checked'], 'true', 'modal resets to default on reopen');

  // Explicit "wsflow" sent on POST /agents/leads/permission too.
  wmSeg.dispatchEvent({ type: 'click', bubbles: true, target: wmBtn('wsflow') });
  posts.length = 0;
  env.p.level = 'read-only';
  click(env.start);
  answerChoices([baseH]);
  assert.equal(posts[0].path, '/agents/leads/permission');
  assert.equal(posts[0].body.workflow_mode, 'wsflow');
  reply(201, { id: 's-wsf-perm' });

  // 3. Verified plain folder fallback disables wsflow, shows hint, and clears prior wsflow pick.
  let resolveSnap;
  snapHandler = () => new Promise(res => { resolveSnap = res; });
  env.p.open('/proj/wt', 'demo', gitBtn);
  answerChoices([baseH]);
  wmSeg.dispatchEvent({ type: 'click', bubbles: true, target: wmBtn('wsflow') });
  assert.equal(wmBtn('wsflow').attrs['aria-checked'], 'true');
  resolveSnap({
    ok: true, status: 200,
    async json() { return { workspace_workflow_mode: { effective_mode: 'vanilla', fallback: true, fallback_reason: 'non_git_workspace' } }; }
  });
  await settle();
  assert.equal(wmBtn('wsflow').disabled, true);
  assert.equal(wmBtn('wsflow').attrs['aria-disabled'], 'true');
  assert.equal(wmBtn('wsflow').title, 'js.lead.workflow_mode.plain_hint');
  assert.equal(wmBtn('').attrs['aria-checked'], 'true', 'plain folder fallback clears prior wsflow selection');
  assert.equal(wmBtn('').textContent, 'js.lead.workflow_mode.default(js.workflow.mode.vanilla.title)');
  assert.equal(wmHint.hidden, false);

  // 4. Plain folder button with explicit vanilla config (fallback: false) still disables wsflow.
  const plainBtn = makeBtn(true);
  snapHandler = () => Promise.resolve({
    ok: true, status: 200,
    async json() { return { workspace_workflow_mode: { effective_mode: 'vanilla', fallback: false, fallback_reason: '' } }; }
  });
  env.p.open('/proj', 'demo', plainBtn);
  answerChoices([baseH]);
  await settle();
  assert.equal(wmBtn('wsflow').disabled, true);
  assert.equal(wmBtn('wsflow').attrs['aria-disabled'], 'true');
  assert.equal(wmHint.hidden, false);
  assert.equal(wmBtn('').textContent, 'js.lead.workflow_mode.default(js.workflow.mode.vanilla.title)');
});

const NS_KEY = 'ws.dashboard.newSession';
const dgCapH = {
  harness: 'claude', lead: true, available: true, approval_capabilities: {},
  workflow_prefer_subagent: true, models: [{ id: 'opus' }], efforts: ['high'], permission_modes: ['auto'],
  permission_levels: ['read-only', 'workdir-write']
};
const dgLegacyH = { ...dgCapH };
delete dgLegacyH.workflow_prefer_subagent;

// delegationEnv opens New Session on a git worktree button whose workspace
// snapshot carries the delegation default chosen by the test.
function delegationEnv(extra = {}) {
  const store = new Map(), posts = [], pending = [];
  const state = { snap: () => Promise.resolve({ ok: true, status: 200, async json() { return {}; } }) };
  const env = makeEnv({
    withoutDraft: extra.withoutDraft,
    localStorage: { getItem: k => store.has(k) ? store.get(k) : null, setItem: (k, v) => store.set(k, String(v)) },
    fetch(url, init) {
      if (String(url) === '/api/ext/chat/plugins') return Promise.resolve({ ok: true, status: 200, async json() { return { plugins: [] }; } });
      return state.snap(String(url), init);
    },
    tkFetch(path, opt, cb) { assert.equal(path, '/support/choices'); pending.push(cb); },
    railPost(path, body, cb) { posts.push({ path, body, cb }); }
  });
  // Model the rail's generation guard so a stale open's answers are dropped.
  env.c.rpLive = (P, gen) => P.gen === gen;
  env.win.WsWorkflowModeUI = {
    projectSnapshotUrl(info) { return info && info.target ? '/api/config/snapshot?scope=project&target=' + encodeURIComponent(info.target) : ''; },
    effectiveMode() { return 'wsflow'; },
    isPlainFolderFallback() { return false; }
  };
  const rws = env.doc.createElement('div'); rws.className = 'rws';
  const bar = env.doc.createElement('div'); bar.className = 'wsbar';
  const proj = env.doc.createElement('button'); proj.setAttribute('data-scope-entry', 'project'); proj.setAttribute('data-settings-target', '/proj');
  bar.appendChild(proj); rws.appendChild(bar);
  const rwt = env.doc.createElement('div'); rwt.className = 'rwt';
  const btn = env.doc.createElement('button');
  btn.setAttribute('data-name', 'demo');
  btn.setAttribute('data-branch', 'main');
  rwt.appendChild(btn); rws.appendChild(rwt);
  const has = (e, c) => (e.cls || '').split(/\s+/).includes(c);
  const reply = v => ({ ok: true, status: 200, async json() { return v === undefined ? {} : { workspace_workflow_prefer_subagent: v }; } });
  return {
    env, store, posts, pending, state, reply,
    dgSec: env.find(env.p.el, e => has(e, 'ns-dg')),
    dgSw: env.find(env.p.el, e => e.attrs['data-prefer-subagent-switch'] === '1'),
    importBtn: env.find(env.p.el, e => e.attrs['data-claude-import-trigger'] === '1'),
    open() { env.p.level = ''; env.p.open('/proj/wt', 'demo', btn); },
    answer(hs) { assert.ok(pending.length, 'a choices read is pending'); pending.shift()(200, { harnesses: hs, tiers: [] }); },
    snapWith(v) { state.snap = () => Promise.resolve(reply(v)); },
    errText: () => env.find(env.p.el, e => e.cls === 'spnote err').textContent,
    notice: () => env.find(env.p.el, e => has(e, 'd-sc-notice')).textContent,
    imports: () => env.docEvents.filter(e => e.type === 'ws:claude-import-open').length,
    row: k => env.panelRow(k),
    click: el => el.events.click({ target: el }),
    saved: () => JSON.parse(store.get(NS_KEY)),
  };
}

test('delegation switch gates on capability, follows the workspace default, and sends only a touched posture', async () => {
  const t = delegationEnv();
  t.open();
  assert.equal(t.dgSec.hidden, true, 'hidden while choices load');
  t.answer([dgLegacyH]);
  await settle();
  assert.equal(t.dgSec.hidden, true, 'hidden when the daemon does not advertise support');
  t.click(t.env.start);
  assert.equal(t.posts.length, 1, 'a plain launch posts without a preflight');
  assert.equal('workflowPreferSubagent' in t.posts[0].body, false);
  t.posts[0].cb(201, { id: 's-legacy' });

  // The workspace default seeds an untouched switch, and an untouched launch omits the field.
  t.snapWith('off');
  t.open();
  t.answer([dgCapH]);
  await settle();
  assert.equal(t.dgSec.hidden, false);
  assert.equal(t.env.p.el.classList.contains('ns-has-wm'), true);
  assert.equal(t.dgSw.attrs['aria-checked'], 'false', 'a workspace off seeds the switch');
  assert.equal(t.dgSw.disabled, false);
  t.posts.length = 0;
  t.click(t.env.start);
  assert.equal(t.pending.length, 0, 'an untouched posture skips the preflight');
  assert.equal(t.posts.length, 1);
  assert.equal('workflowPreferSubagent' in t.posts[0].body, false, 'an untouched posture inherits the cascade');
  t.posts[0].cb(201, { id: 's-untouched' });

  // An absent snapshot field means builtin on; a touched posture waits for fresh support.
  t.snapWith(undefined);
  t.open();
  t.answer([dgCapH]);
  await settle();
  assert.equal(t.dgSw.attrs['aria-checked'], 'true', 'an absent field means on');
  t.click(t.dgSw);
  assert.equal(t.dgSw.attrs['aria-checked'], 'false');
  t.posts.length = 0;
  t.click(t.env.start);
  assert.equal(t.posts.length, 0, 'a touched posture waits for fresh support');
  t.answer([dgCapH]);
  assert.equal(t.posts[0].path, '/agents/leads');
  assert.equal(t.posts[0].body.workflowPreferSubagent, 'off');
  t.posts[0].cb(201, { id: 's-off' });
  const saved = t.saved();
  assert.equal('workflowPreferSubagent' in saved, false, 'the posture is never persisted');
  assert.equal('workflow_prefer_subagent' in saved, false);

  // Reopening resets to the workspace default; toggling back still pins the value.
  t.snapWith('off');
  t.open();
  t.answer([dgCapH]);
  await settle();
  assert.equal(t.dgSw.attrs['aria-checked'], 'false', 'reopen resets to the workspace default');
  t.click(t.dgSw);
  t.click(t.dgSw);
  assert.equal(t.dgSw.attrs['aria-checked'], 'false');
  t.posts.length = 0;
  t.env.p.level = 'read-only';
  t.click(t.env.start);
  assert.equal(t.posts.length, 0);
  t.answer([dgCapH]);
  assert.equal(t.posts[0].path, '/agents/leads/permission');
  assert.equal(t.posts[0].body.workflowPreferSubagent, 'off', 'toggling back to the default still pins it');
  t.posts[0].cb(201, { id: 's-perm' });
});

test('delegation keeps a touched posture across late snapshots and unknown support, blocks Claude import, and refuses on loss', async () => {
  const t = delegationEnv();
  const resolvers = [];
  t.state.snap = () => new Promise(res => resolvers.push(res));
  t.open();
  t.answer([dgCapH]);
  t.open();
  t.answer([dgCapH]);
  resolvers[0](t.reply('off'));
  await settle();
  assert.equal(t.dgSw.attrs['aria-checked'], 'true', 'a stale open snapshot is ignored');
  t.click(t.dgSw);
  resolvers[1](t.reply('on'));
  await settle();
  assert.equal(t.dgSw.attrs['aria-checked'], 'false', 'a late snapshot never resets a touched posture');

  // Unknown support keeps the touched posture visible but disabled.
  t.env.c.supChoices.wsStale = true;
  t.env.p.permSync(true);
  assert.equal(t.dgSec.hidden, false, 'a touched posture stays visible while support is unknown');
  assert.equal(t.dgSw.disabled, true);
  t.click(t.dgSw);
  assert.equal(t.dgSw.attrs['aria-checked'], 'false', 'a disabled switch ignores clicks');
  t.answer([dgCapH]);
  assert.equal(t.dgSw.disabled, false);
  assert.equal(t.dgSw.attrs['aria-checked'], 'false', 'the touched posture survives the reconnect');

  // Claude Import cannot carry the override and keeps the selection.
  t.env.docEvents.length = 0;
  t.importBtn.events.click();
  assert.equal(t.imports(), 0, 'a touched posture blocks Claude import');
  assert.equal(t.notice(), 'js.controls.import_delegation');
  assert.equal(t.dgSw.attrs['aria-checked'], 'false', 'a blocked import keeps the posture');

  // Capability loss in the preflight refuses the launch and resets the posture.
  t.posts.length = 0;
  t.click(t.env.start);
  assert.equal(t.posts.length, 0);
  t.answer([dgLegacyH]);
  assert.equal(t.posts.length, 0, 'lost support never posts the posture');
  assert.match(t.errText(), /js\.controls\.changed/);
  assert.equal(t.dgSec.hidden, true, 'lost support hides the switch');
  t.click(t.env.start);
  assert.equal(t.posts.length, 1, 'the reset posture launches plainly');
  assert.equal('workflowPreferSubagent' in t.posts[0].body, false);
  t.posts[0].cb(201, { id: 's-after-loss' });

  // An untouched switch leaves Claude Import available.
  t.snapWith('on');
  t.open();
  t.answer([dgCapH]);
  await settle();
  t.env.docEvents.length = 0;
  t.importBtn.events.click();
  assert.equal(t.imports(), 1, 'an untouched posture allows Claude import');
});

test('without the generated draft the delegation switch stays touch-only and the saved sidecar choice is carried', async () => {
  const t = delegationEnv({ withoutDraft: true });
  const sideH = { ...dgCapH, whiteboard_sidecar: true };
  t.store.set(NS_KEY, JSON.stringify({ harness: 'claude', harnesses: {}, whiteboardOnly: true, whiteboardSidecar: true, whiteboardSidecarExplicit: true }));
  t.snapWith('off');
  t.open();
  t.answer([sideH]);
  await settle();
  assert.equal(t.dgSec.hidden, false);
  assert.equal(t.dgSw.attrs['aria-checked'], 'false', 'the workspace default seeds the switch');
  t.click(t.env.start);
  assert.equal(t.posts.length, 1, 'an untouched posture posts without a preflight');
  assert.equal('workflowPreferSubagent' in t.posts[0].body, false);
  assert.equal(t.posts[0].body.whiteboardSidecar, false, 'no sidecar is requested without the draft');
  t.posts[0].cb(201, { id: 's-plain' });
  let saved = t.saved();
  assert.equal(saved.whiteboardSidecar, true, 'the saved sidecar choice is carried');
  assert.equal(saved.whiteboardSidecarExplicit, true, 'the saved marker is carried');

  t.open();
  t.answer([sideH]);
  await settle();
  t.click(t.dgSw);
  assert.equal(t.dgSw.attrs['aria-checked'], 'true');
  t.posts.length = 0;
  t.click(t.env.start);
  assert.equal(t.posts.length, 0, 'a touched posture waits for fresh support');
  t.answer([sideH]);
  assert.equal(t.posts[0].body.workflowPreferSubagent, 'on');
  t.posts[0].cb(201, { id: 's-on' });
  saved = t.saved();
  assert.equal('workflowPreferSubagent' in saved, false);
  assert.equal(saved.whiteboardSidecar, true);

  t.open();
  t.answer([sideH]);
  await settle();
  assert.equal(t.dgSw.attrs['aria-checked'], 'false', 'reopen resets the posture');
  t.click(t.dgSw);
  t.env.docEvents.length = 0;
  t.importBtn.events.click();
  assert.equal(t.imports(), 0, 'a touched posture blocks Claude import');
  assert.match(t.errText(), /js\.controls\.import_delegation/);
  t.posts.length = 0;
  t.click(t.env.start);
  t.answer([{ ...sideH, workflow_prefer_subagent: false }]);
  assert.equal(t.posts.length, 0, 'lost support refuses the posture');
  assert.match(t.errText(), /js\.controls\.changed/);
  assert.equal(t.dgSec.hidden, true);
});

test('the sidecar defaults ON with known support, never blocks import by default, and saves a marker only for explicit choices', async () => {
  const t = delegationEnv();
  const sideH = { ...dgCapH, whiteboard_sidecar: true };
  t.open();
  t.answer([sideH]);
  await settle();
  assert.equal(t.row('whiteboardSidecar').getAttribute('aria-checked'), 'true', 'Whiteboard ON with support checks the sidecar');
  t.env.docEvents.length = 0;
  t.importBtn.events.click();
  assert.equal(t.imports(), 1, 'a default sidecar never blocks Claude import');
  assert.equal(t.row('whiteboardSidecar').getAttribute('aria-checked'), 'true');
  assert.equal(t.store.has(NS_KEY), false, 'import writes no sidecar choice');

  t.click(t.env.start);
  assert.equal(t.posts.length, 0, 'a default sidecar waits for fresh support');
  t.answer([sideH]);
  assert.equal(t.posts[0].body.whiteboardSidecar, true);
  t.posts[0].cb(201, { id: 's-default' });
  let saved = t.saved();
  assert.equal(saved.whiteboardSidecar, true);
  assert.equal('whiteboardSidecarExplicit' in saved, false, 'a default check sets no marker');

  // An explicit uncheck saves the marker and survives reopen.
  t.open();
  t.answer([sideH]);
  await settle();
  t.click(t.row('whiteboardSidecar'));
  assert.equal(t.row('whiteboardSidecar').getAttribute('aria-checked'), 'false');
  t.posts.length = 0;
  t.click(t.env.start);
  assert.equal(t.posts.length, 1);
  assert.equal(t.posts[0].body.whiteboardSidecar, false);
  t.posts[0].cb(201, { id: 's-unchecked' });
  saved = t.saved();
  assert.equal(saved.whiteboardSidecar, false);
  assert.equal(saved.whiteboardSidecarExplicit, true);
  t.open();
  t.answer([sideH]);
  await settle();
  assert.equal(t.row('whiteboardSidecar').getAttribute('aria-checked'), 'false', 'an explicit uncheck survives reopen');

  // An explicit check keeps the Claude Import refusal.
  t.click(t.row('whiteboardSidecar'));
  t.env.docEvents.length = 0;
  t.importBtn.events.click();
  assert.equal(t.imports(), 0, 'an explicit sidecar check blocks Claude import');
  assert.equal(t.notice(), 'js.controls.import_unsupported');
});

test('sidecar launches carry the saved choice when Whiteboard is OFF or support drops, and save after the modal closes', async () => {
  const t = delegationEnv();
  const sideH = { ...dgCapH, whiteboard_sidecar: true }, noSideH = { ...dgCapH, whiteboard_sidecar: false };
  // A legacy false without a marker is unset, so the default applies.
  t.store.set(NS_KEY, JSON.stringify({ harness: 'claude', harnesses: {}, whiteboardOnly: true, whiteboardSidecar: false }));
  t.open();
  t.answer([sideH]);
  await settle();
  assert.equal(t.row('whiteboardSidecar').getAttribute('aria-checked'), 'true', 'a legacy false without a marker gets the default');
  t.click(t.env.start);
  assert.equal(t.posts.length, 0);
  t.answer([noSideH]);
  assert.equal(t.posts.length, 1, 'a lost default sidecar is not a refusal');
  assert.equal(t.posts[0].body.whiteboardSidecar, false, 'the lost default is dropped from the launch');
  assert.doesNotMatch(t.errText(), /js\.controls\.changed/);
  t.posts[0].cb(201, { id: 's-lost-default' });
  let saved = t.saved();
  assert.equal(saved.whiteboardSidecar, false, 'the saved value is carried');
  assert.equal('whiteboardSidecarExplicit' in saved, false);

  // Whiteboard OFF carries the saved explicit choice and marker.
  t.store.set(NS_KEY, JSON.stringify({ harness: 'claude', harnesses: {}, whiteboardOnly: true, whiteboardSidecar: false, whiteboardSidecarExplicit: true }));
  t.open();
  t.answer([sideH]);
  await settle();
  assert.equal(t.row('whiteboardSidecar').getAttribute('aria-checked'), 'false', 'an explicit uncheck is kept');
  t.click(t.row('whiteboardOnly'));
  assert.equal(t.row('whiteboardSidecar').getAttribute('aria-checked'), 'false');
  t.posts.length = 0;
  t.click(t.env.start);
  assert.equal(t.posts.length, 1);
  assert.equal(t.posts[0].body.whiteboardFirst, false);
  assert.equal(t.posts[0].body.whiteboardSidecar, false);
  t.posts[0].cb(201, { id: 's-wb-off' });
  saved = t.saved();
  assert.equal(saved.whiteboardOnly, false);
  assert.equal(saved.whiteboardSidecar, false);
  assert.equal(saved.whiteboardSidecarExplicit, true, 'a forced-off launch carries the marker');

  // A launch that completes after the modal closed still saves the explicit choice.
  t.store.set(NS_KEY, JSON.stringify({ harness: 'claude', harnesses: {}, whiteboardOnly: true }));
  t.open();
  t.answer([sideH]);
  await settle();
  t.click(t.row('whiteboardSidecar'));
  t.click(t.row('whiteboardSidecar'));
  assert.equal(t.row('whiteboardSidecar').getAttribute('aria-checked'), 'true');
  t.posts.length = 0;
  t.click(t.env.start);
  t.answer([sideH]);
  assert.equal(t.posts.length, 1);
  t.env.p.close();
  t.posts[0].cb(201, { id: 's-closed' });
  saved = t.saved();
  assert.equal(saved.whiteboardSidecar, true, 'the pure helper saves after the draft is gone');
  assert.equal(saved.whiteboardSidecarExplicit, true);
});

test('a saved explicit sidecar check reports its loss on the first unsupported answer while a default check clears silently', async () => {
  const t = delegationEnv();
  const noSideH = { ...dgCapH, whiteboard_sidecar: false };
  t.store.set(NS_KEY, JSON.stringify({ harness: 'claude', harnesses: {}, whiteboardOnly: true, whiteboardSidecar: true, whiteboardSidecarExplicit: true }));
  t.open();
  t.answer([noSideH]);
  await settle();
  assert.match(t.errText(), /js\.controls\.changed/, 'the lost explicit check is reported');
  assert.equal(t.row('whiteboardSidecar').getAttribute('aria-checked'), 'false');
  t.click(t.env.start);
  assert.equal(t.posts.length, 1, 'the reported loss does not block the next launch');
  assert.equal(t.posts[0].body.whiteboardSidecar, false);
  t.posts[0].cb(201, { id: 's-explicit-lost' });
  const saved = t.saved();
  assert.equal(saved.whiteboardSidecar, true, 'an unsupported launch carries the saved choice');
  assert.equal(saved.whiteboardSidecarExplicit, true);

  t.store.set(NS_KEY, JSON.stringify({ harness: 'claude', harnesses: {}, whiteboardOnly: true, whiteboardSidecar: true }));
  t.open();
  t.answer([noSideH]);
  await settle();
  assert.doesNotMatch(t.errText(), /js\.controls\.changed/, 'an unmarked saved check clears silently');
  assert.equal(t.row('whiteboardSidecar').getAttribute('aria-checked'), 'false');
});
