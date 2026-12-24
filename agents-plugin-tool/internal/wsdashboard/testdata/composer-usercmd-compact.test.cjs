// Compact 40px user command rows and the shared accordion drawer (approved
// popover UX mockup, 261130 user-commands-popover-ux): the row anatomy, the
// Instance Mode drawer (row-body click) and its ▶/↗ dispatch, the Permanent Edit
// / Delete drawer ([⋯]) and its draft, the bash overlay editor, and the
// theme-token CSS contract. Chromium acceptance (optional) checks real layout.
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { EN, jsonRes, makeUcmdHarness } = require('./usercmd-harness.cjs');
const { readAssetSource } = require('./asset-source.cjs');

const ASSETS = path.resolve(__dirname, '../assets');
const css = name => fs.readFileSync(path.join(ASSETS, name), 'utf8');

const MULTI = [
  'set -e',
  'ROOT="$(pwd -W 2>/dev/null || pwd)"',
  'if [ ! -f "$ROOT/cfg.json" ]; then echo "missing" >&2; exit 1; fi',
  '"$ROOT/build/demo.exe" --config "$ROOT/cfg.json" --wait-debugger'
].join('\n');

const CMDS = [
  { id: 'demo', source: 'agent', label: 'strata demo', description: 'Build and launch', line: MULTI, prompt: '', cwd: '', revision: 1 },
  { id: 'test', source: 'user', label: 'w5090 tests', line: 'go test ./...', prompt: 'Summarize failures', cwd: 'pkg', revision: 2 }
];

async function open(commands, onWrite) {
  const reqs = [];
  const h = makeUcmdHarness((url, opts) => {
    const method = opts.method || 'GET';
    const body = opts.body ? JSON.parse(opts.body) : null;
    reqs.push({ url, method, body });
    if (method === 'GET') return jsonRes({ rev: 'e1.1.r1', token: 'tok1', commands });
    if (onWrite) return onWrite(url, method, body);
    return jsonRes({}, 404);
  });
  await h.flushMicrotasks();
  h.fire(h.document.getElementById('ucmdbadge'), 'click');
  const card = key => h.composer.querySelector('.ucmd-card[data-ucmd-key="' + key + '"]');
  const runs = () => reqs.filter(r => r.url.endsWith('/run'));
  return { h, reqs, card, runs };
}

test('composer badges stay in subagent, background, user-command order', async () => {
  const { h } = await open([]);
  assert.deepEqual(Array.from(h.composer.querySelector('.sbwrap').children).map(el => el.id), ['sbadge', 'bgbadge', 'ucmdbadge']);
});

// Row-level handles; the drawer is looked up lazily because it only exists
// while open.
function row(card) {
  return {
    body: card.querySelector('.uc-body'),
    src: card.querySelector('.ucmd-src'),
    title: card.querySelector('.uc-title'),
    cwd: card.querySelector('.ucmd-cwd'),
    pmark: card.querySelector('.uc-pmark'),
    run: card.querySelector('.ucmd-ibtn-run'),
    ask: card.querySelector('.ucmd-ibtn-ask'),
    more: card.querySelector('.ucmd-ibtn-more')
  };
}
function inst(card) {
  const d = card.querySelector('.uc-drawer[data-kind="inst"]');
  return d && {
    d,
    pill: d.querySelector('.uc-pill'),
    ta: d.querySelector('textarea[data-f="line"]'),
    prompt: d.querySelector('textarea[data-f="prompt"]'),
    code: d.querySelector('.ucmd-code-hl code'),
    meta: d.querySelector('.uc-meta'),
    persist: d.querySelector('input[data-f="persist"]'),
    reset: d.querySelector('[data-act="inst-reset"]'),
    lines: d.querySelector('.uc-lines')
  };
}
function edit(card) {
  const d = card.querySelector('.uc-drawer[data-kind="edit"]');
  return d && {
    d,
    label: d.querySelector('input[data-f="label"]'),
    cwd: d.querySelector('input[data-f="cwd"]'),
    desc: d.querySelector('input[data-f="description"]'),
    ta: d.querySelector('textarea[data-f="line"]'),
    prompt: d.querySelector('textarea[data-f="prompt"]'),
    del: d.querySelector('[data-act="del"]'),
    save: d.querySelector('[data-act="save"]'),
    revert: d.querySelector('[data-act="revert"]'),
    close: d.querySelector('[data-act="close-drawer"]'),
    tag: d.querySelector('.uc-dirtytag'),
    err: d.querySelector('.uc-err')
  };
}
function type(h, el, value) {
  el.value = value;
  h.fire(el, 'input');
}
function tokenClasses(el) {
  const out = [];
  for (const c of el.children) {
    const cls = String(c.className || '').split(/\s+/).find(x => x.startsWith('ucmd-hl-'));
    out.push([cls ? cls.slice(8) : '', c.textContent]);
  }
  return out;
}
function rule(src, selector) {
  // The rule whose selector list is exactly `selector` (not a member of a
  // comma-separated list ending in it).
  let at = -1;
  for (let i = src.indexOf('\n' + selector + ' {'); i >= 0; i = src.indexOf('\n' + selector + ' {', i + 1)) {
    if (src.charAt(i - 1) !== ',') { at = i; break; }
  }
  assert.ok(at >= 0, 'rule ' + selector + ' exists');
  return src.slice(at, src.indexOf('}', at));
}

test('bash tokenizer round-trips and classifies keywords, strings, variables, operators, flags, numbers, comments', async () => {
  const { h } = await open([]);
  const tok = h.ctx.ucmdBashTokens;
  const samples = [
    MULTI,
    "MSYS_NO_PATHCONV=1 MSYS2_ARG_CONV_EXCL='*' powershell.exe -NoProfile -File \"$ROOT/x.ps1\" -Config Release",
    'for f in a b; do echo ${f} `date` $1 $?; done # loop',
    'go test ./... 2>&1 | tee out.txt && echo ok >> log || exit 3',
    "echo $'a\\tb' \"unterminated $(echo (nested)) tail",
    'x=1\\\n  y',
    ''
  ];
  for (const s of samples) {
    assert.equal(tok(s).map(t => t[1]).join(''), s, 'segments rejoin to the input: ' + JSON.stringify(s));
  }
  const has = (s, cls, text) => assert.ok(tok(s).some(t => t[0] === cls && t[1] === text), cls + ' ' + text + ' in ' + s);
  has('set -e', 'k', 'set');
  has('set -e', 'f', '-e');
  has('ROOT="$(pwd -W 2>/dev/null || pwd)"', 'v', 'ROOT');
  has('ROOT="$(pwd -W 2>/dev/null || pwd)"', 'v', '$(pwd -W 2>/dev/null || pwd)');
  has('if [ ! -f "$X" ]; then echo "a" >&2; exit 1; fi', 'k', 'if');
  has('if [ ! -f "$X" ]; then echo "a" >&2; exit 1; fi', 'k', 'then');
  has('if [ ! -f "$X" ]; then echo "a" >&2; exit 1; fi', 'k', 'fi');
  has('if [ ! -f "$X" ]; then echo "a" >&2; exit 1; fi', 'x', 'echo');
  has('if [ ! -f "$X" ]; then echo "a" >&2; exit 1; fi', 's', '"a"');
  has('if [ ! -f "$X" ]; then echo "a" >&2; exit 1; fi', 'n', '1');
  has('for f in a b; do echo $f; done', 'k', 'in');
  has('for f in a b; do echo $f; done', 'k', 'done');
  has('for f in a b; do echo $f; done', 'v', '$f');
  has('go test 2>&1 | tee x && echo ok', 'o', '2>&1');
  has('go test 2>&1 | tee x && echo ok', 'o', '&&');
  has('go test 2>&1 | tee x && echo ok', 'x', 'tee');
  has('echo a >> log', 'o', '>>');
  has("echo 'single $NOT' # trailing", 's', "'single $NOT'");
  has("echo 'single $NOT' # trailing", 'c', '# trailing');
  has('cmd --flag=val --other', 'f', '--flag');
  has('cmd --flag=val --other', 'f', '--other');
  has('export STRATA=1 local x', 'k', 'export');
  assert.ok(!tok('echo a#b').some(t => t[0] === 'c'), '# inside a word is not a comment');
  assert.ok(!tok('echo done').some(t => t[0] === 'k'), 'keywords only colour in command position');
});

test('rows are one compact line: badge, title, prompt glyph, cwd chip and [▶] [↗] [⋯]; no drawer at rest', async () => {
  const { card } = await open(CMDS);
  const d = card('agent:demo'), s = card('user:test');
  assert.deepEqual(d.children.map(c => c.className), ['uc-row'], 'a closed row holds only its row, no drawer');
  const dr = row(d), sr = row(s);

  assert.equal(dr.src.textContent, EN['js.ucmd.source.agent']);
  assert.equal(dr.src.classList.contains('agent'), true);
  assert.equal(sr.src.textContent, EN['js.ucmd.source.user']);
  assert.equal(sr.src.classList.contains('user'), true);
  assert.equal(dr.title.textContent, 'strata demo');
  assert.equal(dr.title.title, 'Build and launch', 'description is the title tooltip');
  assert.equal(sr.title.title, 'w5090 tests', 'without a description the tooltip is the name');
  assert.equal(dr.cwd.hidden, true, 'no cwd chip without a cwd');
  assert.equal(sr.cwd.hidden, false);
  assert.equal(sr.cwd.textContent, 'pkg');
  assert.equal(dr.pmark.hidden, true, 'no prompt glyph without a saved prompt');
  assert.equal(sr.pmark.hidden, false);
  assert.equal(sr.pmark.title, EN['js.ucmd.prompt.saved'].replace('{0}', 'Summarize failures'), 'the glyph tooltip shows the saved prompt');

  const bodyCls = dr.body.parentNode.children.map(c => c.className);
  assert.deepEqual(bodyCls, ['uc-body', 'ucmd-acts']);
  assert.deepEqual(dr.body.parentNode.querySelector('.ucmd-acts').children.map(c => c.getAttribute('data-act')), ['run', 'ask', 'more']);
  assert.equal(dr.body.getAttribute('role'), 'button');
  assert.equal(dr.body.getAttribute('tabindex'), '0');
  assert.equal(dr.body.getAttribute('aria-expanded'), 'false');
  assert.equal(dr.run.classList.contains('is-hold'), true);
  assert.equal(dr.ask.classList.contains('is-hold'), true);
  assert.equal(dr.more.classList.contains('is-hold'), false, '[⋯] is a plain toggle, not a hold');
  assert.equal(dr.run.title, EN['js.ucmd.run.title'].replace('{0}', 'strata demo'));
  assert.equal(dr.more.title, EN['js.ucmd.more.title']);
  assert.equal(dr.run.classList.contains('is-inst'), false);
});

test('row body click, Enter and Space toggle one shared Instance Mode accordion', async () => {
  const { h, card } = await open(CMDS);
  const d = card('agent:demo'), s = card('user:test');
  const dr = row(d), sr = row(s);

  h.fire(dr.body, 'click');
  let di = inst(d);
  assert.ok(di, 'a row-body click opens the Instance Mode drawer');
  assert.equal(dr.body.getAttribute('aria-expanded'), 'true');
  assert.equal(d.classList.contains('is-open'), true);
  assert.equal(h.document.activeElement, di.ta, 'the bash editor takes focus');
  assert.equal(di.ta.value, MULTI, 'the whole saved command is editable');
  assert.equal(di.pill.textContent, EN['js.ucmd.inst.badge']);
  assert.equal(di.d.parentNode, d, 'the drawer sits inside its own row');

  // Opening another row folds the first: one drawer at a time.
  const ev = h.fire(sr.body, 'keydown', { key: 'Enter' });
  assert.equal(ev.defaultPrevented, true);
  assert.equal(inst(d), null);
  assert.equal(dr.body.getAttribute('aria-expanded'), 'false');
  assert.ok(inst(s));
  h.fire(sr.body, 'keydown', { key: ' ' });
  assert.equal(inst(s), null, 'Space toggles it closed again');

  // [⋯] shares the same accordion slot.
  h.fire(sr.body, 'click');
  h.fire(sr.more, 'click');
  assert.equal(inst(s), null);
  assert.ok(edit(s), '[⋯] swaps the row to its Permanent Edit drawer');
  assert.equal(sr.more.getAttribute('aria-expanded'), 'true');
  assert.equal(sr.body.getAttribute('aria-expanded'), 'false');
  h.fire(sr.more, 'click');
  assert.equal(edit(s), null, '[⋯] toggles it closed');

  // Esc folds the open drawer first, then the popover.
  h.fire(dr.body, 'click');
  h.fire(h.document, 'keydown', { key: 'Escape' });
  assert.equal(inst(d), null);
  assert.equal(h.composer.querySelector('.ucmd-pop').hidden, false, 'popover stays open after the drawer folds');
  h.fire(h.document, 'keydown', { key: 'Escape' });
  assert.equal(h.composer.querySelector('.ucmd-pop').hidden, true);
});

test('Instance Mode: header badge, editable command + prompt, no duplicate Execute/Send buttons, persist checkbox and reset only once modified', async () => {
  const { h, card } = await open(CMDS);
  const s = card('user:test');
  h.fire(row(s).body, 'click');
  const i = inst(s);

  assert.equal(i.prompt.value, 'Summarize failures');
  assert.equal(i.meta.hidden, true, 'persist + reset stay hidden until the instance is modified');
  const buttons = i.d.querySelectorAll('button');
  assert.deepEqual(buttons.map(b => b.getAttribute('data-act')), ['inst-reset'], 'no Execute / Send button inside the drawer');
  assert.equal(i.d.querySelectorAll('.is-hold').length, 0);
  assert.equal(i.d.querySelector('.ucmd-code-gl').textContent, '$');
  assert.equal(i.lines.textContent, '1 line');

  type(h, i.ta, 'go test -race ./...\ngo vet ./...');
  assert.equal(i.meta.hidden, false);
  assert.equal(i.persist.checked, false, 'save-to-template is unchecked by default');
  assert.equal(i.lines.textContent, '2 lines');
  assert.equal(i.d.querySelector('.ucmd-code').classList.contains('is-changed'), true);
  assert.equal(i.pill.textContent, EN['js.ucmd.inst.badge']);
  assert.equal(i.code.textContent, 'go test -race ./...\ngo vet ./...', 'the backdrop paints the exact text');
  assert.ok(tokenClasses(i.code).some(([c, t]) => c === 'x' && t === 'go'), 'bash tokens are highlighted');

  i.persist.checked = true;
  h.fire(i.persist, 'change');
  assert.equal(i.pill.textContent, EN['js.ucmd.inst.badge.persist']);
  assert.equal(i.pill.classList.contains('is-persist'), true);

  // Typing the original text back drops the modified state and the persist flag.
  type(h, i.ta, 'go test ./...');
  assert.equal(i.meta.hidden, true);
  assert.equal(i.persist.checked, false);

  type(h, i.ta, 'x');
  type(h, i.prompt, 'Only the failures');
  h.fire(i.reset, 'click');
  assert.equal(i.ta.value, 'go test ./...');
  assert.equal(i.prompt.value, 'Summarize failures');
  assert.equal(i.meta.hidden, true);

  // The instance is dropped when the drawer closes: reopening starts from the template.
  type(h, i.ta, 'echo gone');
  h.fire(row(s).body, 'click');
  h.fire(row(s).body, 'click');
  assert.equal(inst(s).ta.value, 'go test ./...');
});

test('[▶]/[↗] show the active ring and instance tooltips only while their row\'s Instance Mode drawer is open', async () => {
  const { h, card } = await open(CMDS);
  const d = card('agent:demo'), s = card('user:test');
  h.fire(row(d).body, 'click');
  assert.equal(row(d).run.classList.contains('is-inst'), true);
  assert.equal(row(d).ask.classList.contains('is-inst'), true);
  assert.equal(row(d).run.title, EN['js.ucmd.run.inst.title'].replace('{0}', 'strata demo'));
  assert.equal(row(d).ask.title, EN['js.ucmd.ask.inst.title'].replace('{0}', 'strata demo'));
  assert.equal(row(s).run.classList.contains('is-inst'), false, 'other rows keep the template buttons');
  h.fire(row(d).more, 'click');
  assert.equal(row(d).run.classList.contains('is-inst'), false, 'the Permanent Edit drawer does not retarget ▶/↗');
  assert.equal(row(d).run.title, EN['js.ucmd.run.title'].replace('{0}', 'strata demo'));
  h.fire(row(d).more, 'click');
  assert.equal(row(d).ask.title, EN['js.ucmd.ask.title'].replace('{0}', 'strata demo'));
});

test('1s hold dispatches: collapsed [▶] runs the template as-is (an empty instance body, as older pages sent), [↗] asks with the saved prompt', async () => {
  const { h, card, runs } = await open(CMDS, (url, method, body) => {
    if (url.endsWith('/run')) return jsonRes({ id: body.submission_id, command: 'go test ./...', exec_id: 'ex1', token: 'tok1' });
    return jsonRes({}, 404);
  });
  const s = card('user:test');
  h.holdConfirm(row(s).run, 600);
  assert.equal(runs().length, 0, 'early release runs nothing');
  assert.equal(h.warns.at(-1), EN['js.ucmd.hold.early.run']);
  h.holdConfirm(row(s).run, 1000);
  await h.flushMicrotasks();
  assert.equal(runs().length, 1);
  assert.deepEqual(Object.keys(runs()[0].body).sort(), ['retry', 'revision', 'source', 'submission_id', 'token'], 'no line, persist or prompt member');
  assert.equal(runs()[0].body.source, 'user');
  assert.equal(h.composer.querySelector('.ucmd-pop').hidden, true, 'a template run hands over to the exec HUD');

  h.advance(700);
  h.fire(h.document.getElementById('ucmdbadge'), 'click');
  h.holdConfirm(row(card('user:test')).ask, 1000);
  await h.flushMicrotasks();
  assert.equal(h.posts.length, 1);
  assert.equal(h.posts[0].body.text, [
    '<ws:ucmd label="w5090 tests">',
    'User requested execution of the following command.',
    '<cmd cwd="pkg">go test ./...</cmd>',
    '<prompt>Summarize failures</prompt>',
    '</ws:ucmd>'
  ].join('\n'), 'the template line with the saved prompt, not marked edited');
});

test('a Permanent Edit drawer (even with a dirty draft) never changes what the collapsed [▶]/[↗] dispatch: the saved template', async () => {
  const { h, card, runs } = await open(CMDS, (url, method, body) => {
    if (url.endsWith('/run')) return jsonRes({ id: body.submission_id, command: 'go test ./...', exec_id: 'ex1', token: 'tok1' });
    return jsonRes({}, 404);
  });
  const s = card('user:test');
  h.fire(row(s).more, 'click');
  const e = edit(s);
  type(h, e.ta, 'rm -rf /tmp/draft-only');
  type(h, e.prompt, 'draft prompt');
  h.holdConfirm(row(s).run, 1000);
  await h.flushMicrotasks();
  assert.equal(runs().length, 1);
  assert.equal('line' in runs()[0].body, false, 'the draft line is not sent');
  h.advance(700);
  h.holdConfirm(row(s).ask, 1000);
  await h.flushMicrotasks();
  assert.equal(h.posts.length, 1);
  assert.ok(h.posts[0].body.text.includes('<cmd cwd="pkg">go test ./...</cmd>'));
  assert.ok(h.posts[0].body.text.includes('<prompt>Summarize failures</prompt>'));
  assert.equal(h.posts[0].body.text.includes('edited='), false);
});

test('Instance Mode [▶] sends the edited line and keeps the drawer open; the template is untouched unless persist is checked', async () => {
  const { h, card, runs, reqs } = await open(CMDS, (url, method, body) => {
    if (url.endsWith('/run')) return jsonRes({ id: body.submission_id, command: body.line || 'go test ./...', exec_id: 'ex1', token: 'tok1', persisted: !!body.persist });
    return jsonRes({}, 404);
  });
  const s = card('user:test');
  h.fire(row(s).body, 'click');
  const i = inst(s);
  type(h, i.ta, 'go test -race ./...');
  h.holdConfirm(row(s).run, 1000);
  await h.flushMicrotasks();
  assert.equal(runs().length, 1);
  assert.deepEqual(runs()[0].body.line, 'go test -race ./...');
  assert.equal('persist' in runs()[0].body, false);
  assert.equal('prompt' in runs()[0].body, false);
  assert.equal(h.tracked.at(-1).origin, 'ucmd');
  assert.equal(h.tracked.at(-1).line, 'go test -race ./...');
  assert.equal(h.composer.querySelector('.ucmd-pop').hidden, false, 'popover stays open for a quick tweak');
  assert.ok(inst(s), 'the drawer stays open');
  assert.equal(inst(s).ta.value, 'go test -race ./...', 'the edited instance is kept for a re-run');

  // Persist: line + prompt are carried, the template is refreshed after the card says persisted.
  h.advance(700);
  type(h, i.prompt, 'Only the failures');
  i.persist.checked = true;
  h.fire(i.persist, 'change');
  const gets = () => reqs.filter(r => r.method === 'GET').length;
  const before = gets();
  h.holdConfirm(row(s).run, 1000);
  await h.flushMicrotasks();
  await h.flushMicrotasks();
  assert.equal(runs().length, 2);
  assert.equal(runs()[1].body.line, 'go test -race ./...');
  assert.equal(runs()[1].body.persist, true);
  assert.equal(runs()[1].body.prompt, 'Only the failures');
  assert.ok(gets() > before, 'the list is re-read after a persisted run');
  assert.equal(inst(s).persist.checked, false, 'persist is one-shot');
});

test('Instance Mode [▶] with persist warns when the daemon did not save the template; a prompt-only edit sends no line', async () => {
  const { h, card, runs } = await open(CMDS, (url, method, body) => {
    if (url.endsWith('/run')) return jsonRes({ id: body.submission_id, command: 'go test ./...', exec_id: 'ex1', token: 'tok1' });
    return jsonRes({}, 404);
  });
  const s = card('user:test');
  h.fire(row(s).body, 'click');
  const i = inst(s);
  type(h, i.prompt, 'New default');
  i.persist.checked = true;
  h.fire(i.persist, 'change');
  h.holdConfirm(row(s).run, 1000);
  await h.flushMicrotasks();
  assert.equal('line' in runs()[0].body, false, 'an unchanged line is not sent as an override');
  assert.equal(runs()[0].body.persist, true);
  assert.equal(runs()[0].body.prompt, 'New default');
  assert.equal(h.warns.at(-1), EN['js.ucmd.persist.fail']);
});

test('Instance Mode [↗] sends the edited line + prompt, closes the drawer, and persists through PUT after the send', async () => {
  const { h, card, reqs } = await open(CMDS, (url, method, body) => {
    if (method === 'PUT') {
      return jsonRes({ rev: 'e1.2.r1', token: 'tok1', commands: [CMDS[0], Object.assign({}, CMDS[1], body, { revision: 3 })] });
    }
    return jsonRes({}, 404);
  });
  const s = card('user:test');
  h.fire(row(s).body, 'click');
  const i = inst(s);
  type(h, i.ta, 'go test -race ./...');
  type(h, i.prompt, 'Only the failures');
  h.holdConfirm(row(s).ask, 1000);
  await h.flushMicrotasks();
  assert.equal(h.posts.length, 1);
  assert.equal(h.posts[0].body.text, [
    '<ws:ucmd label="w5090 tests" edited="true">',
    'User requested execution of the following command.',
    '<cmd cwd="pkg">go test -race ./...</cmd>',
    '<prompt>Only the failures</prompt>',
    '</ws:ucmd>'
  ].join('\n'));
  assert.equal(reqs.filter(r => r.method === 'PUT').length, 0, 'unchecked persist never writes the template');
  assert.equal(h.composer.querySelector('.ucmd-pop').hidden, true, 'a successful send closes the drawer and the popover');
  assert.equal(h.ctext.value, 'unsent composer draft', '#composer draft untouched');

  h.advance(700);
  h.fire(h.document.getElementById('ucmdbadge'), 'click');
  const s2 = card('user:test');
  assert.equal(inst(s2), null, 'the drawer is closed after the popover reopens');
  h.fire(row(s2).body, 'click');
  const i2 = inst(s2);
  type(h, i2.ta, 'go vet ./...');
  i2.persist.checked = true;
  h.fire(i2.persist, 'change');
  h.holdConfirm(row(s2).ask, 1000);
  await h.flushMicrotasks();
  await h.flushMicrotasks();
  const put = reqs.find(r => r.method === 'PUT');
  assert.ok(put, 'persist writes the template after the send');
  assert.deepEqual(put.body, { source: 'user', revision: 2, line: 'go vet ./...' }, 'only the changed fields are written');
  assert.equal(card('user:test').querySelector('.uc-pmark').hidden, false);
});

test('an untouched instance follows a template that changes under the open drawer; an edited field keeps its edit', async () => {
  const { h, card } = await open(CMDS);
  const s = card('user:test');
  h.fire(row(s).body, 'click');
  const i = inst(s);
  const changed = Object.assign({}, CMDS[1], { line: 'go test -count=1 ./...', prompt: 'New default', revision: 3 });
  h.ctx.ucmdApply({ rev: 'e1.2.r1', token: 'tok1', commands: [CMDS[0], changed] }, false);
  assert.equal(i.ta.value, 'go test -count=1 ./...', 'an untouched line adopts the new template');
  assert.equal(i.prompt.value, 'New default');
  assert.equal(i.meta.hidden, true, 'no phantom edit after the template moved');

  type(h, i.ta, 'go test -race ./...');
  const again = Object.assign({}, changed, { line: 'go vet ./...', revision: 4 });
  h.ctx.ucmdApply({ rev: 'e1.3.r1', token: 'tok1', commands: [CMDS[0], again] }, false);
  assert.equal(i.ta.value, 'go test -race ./...', 'an edited line is never overwritten');
  assert.equal(i.meta.hidden, false);
  h.fire(i.reset, 'click');
  assert.equal(i.ta.value, 'go vet ./...', 'reset returns to the current template');
});

test('editing the instance during a hold cancels it, so what is dispatched is what was shown', async () => {
  const { h, card, runs } = await open(CMDS, (url, method, body) => jsonRes({ id: (body || {}).submission_id, command: 'x', exec_id: 'ex1', token: 'tok1' }));
  const s = card('user:test');
  h.fire(row(s).body, 'click');
  const i = inst(s);
  type(h, i.ta, 'go test -race ./...');
  h.fire(row(s).run, 'pointerdown', { button: 0, isPrimary: true, pointerId: 1 });
  h.advance(500);
  type(h, i.ta, 'go test -race -count=1 ./...');
  h.advance(600);
  h.fire(h.window, 'pointerup', { pointerId: 1, clientX: 20, clientY: 20 });
  await h.flushMicrotasks();
  assert.equal(runs().length, 0, 'an edit mid-hold cancels the dispatch');
  assert.equal(row(s).run.classList.contains('d-hold-active'), false);
});

test('Permanent Edit drawer: every field, draft survives closing with a warning dot + tag, Save PUT, Revert', async () => {
  const { h, card, reqs } = await open(CMDS, (url, method, body) => {
    if (method === 'PUT') {
      return jsonRes({ rev: 'e1.2.r1', token: 'tok1', commands: [CMDS[0], Object.assign({}, CMDS[1], body, { revision: 3 })] });
    }
    return jsonRes({}, 404);
  });
  const s = card('user:test');
  const sr = row(s);
  h.fire(sr.more, 'click');
  const e = edit(s);
  assert.equal(e.d.querySelector('.uc-pill').textContent, EN['js.ucmd.edit.badge']);
  assert.equal(h.document.activeElement, e.label);
  assert.equal(e.label.value, 'w5090 tests');
  assert.equal(e.cwd.value, 'pkg');
  assert.equal(e.desc.value, '');
  assert.equal(e.ta.value, 'go test ./...');
  assert.equal(e.prompt.value, 'Summarize failures');
  assert.equal(e.save.disabled, true);
  assert.equal(e.revert.disabled, true);
  assert.equal(e.tag.hidden, true);
  assert.equal(sr.more.classList.contains('has-dirty'), false);
  assert.ok(e.del.classList.contains('is-hold'), 'Delete is a 1s radial hold');
  assert.equal(e.d.querySelectorAll('.ucmd-ibtn-run, .ucmd-ibtn-ask').length, 0, 'no run / ask inside the edit drawer');

  type(h, e.label, 'Renamed tests');
  type(h, e.desc, 'Runs the package tests');
  type(h, e.cwd, 'pkg/sub');
  type(h, e.ta, 'go test -race ./...');
  type(h, e.prompt, 'New prompt');
  assert.equal(e.save.disabled, false);
  assert.equal(e.revert.disabled, false);
  assert.equal(e.tag.hidden, false);
  assert.equal(sr.more.classList.contains('has-dirty'), true);
  assert.equal(sr.more.title, EN['js.ucmd.more.dirty']);
  assert.equal(e.label.classList.contains('is-changed'), true);
  assert.equal(sr.title.textContent, 'w5090 tests', 'the row keeps showing the saved title until Save');

  // An SSE refresh keeps the draft and the focus; closing keeps the draft too.
  e.ta.focus();
  h.ctx.ucmdApply({ rev: 'e1.1.r1', token: 'tok1', commands: CMDS }, false);
  assert.equal(h.document.activeElement, e.ta, 'focus preserved across a list refresh');
  assert.equal(e.ta.value, 'go test -race ./...');
  h.fire(e.close, 'click');
  assert.equal(edit(s), null);
  assert.equal(sr.more.classList.contains('has-dirty'), true, 'the warning dot survives closing');
  h.fire(sr.more, 'click');
  const e2 = edit(s);
  assert.equal(e2.label.value, 'Renamed tests', 'reopening restores the unsaved draft');
  assert.equal(e2.tag.hidden, false);

  h.fire(e2.revert, 'click');
  assert.equal(e2.label.value, 'w5090 tests');
  assert.equal(e2.ta.value, 'go test ./...');
  assert.equal(e2.save.disabled, true);
  assert.equal(sr.more.classList.contains('has-dirty'), false);

  type(h, e2.label, 'Renamed tests');
  type(h, e2.desc, 'Runs the package tests');
  type(h, e2.cwd, 'pkg/sub');
  type(h, e2.ta, 'go test -race ./...');
  type(h, e2.prompt, 'New prompt');
  h.fire(e2.save, 'click');
  await h.flushMicrotasks();
  const put = reqs.find(r => r.method === 'PUT');
  assert.equal(put.url, '/s/sess1/user-commands/test');
  assert.deepEqual(put.body, {
    source: 'user',
    revision: 2,
    label: 'Renamed tests',
    description: 'Runs the package tests',
    cwd: 'pkg/sub',
    line: 'go test -race ./...',
    prompt: 'New prompt'
  });
  assert.equal(edit(card('user:test')), null, 'a successful Save closes the drawer');
  assert.equal(row(card('user:test')).title.textContent, 'Renamed tests');
  assert.equal(row(card('user:test')).more.classList.contains('has-dirty'), false);
});

test('Permanent Edit: empty name or command is refused inline; a server refusal shows inline; Delete is a 1s hold on /remove with the displayed revision', async () => {
  let removes = 0;
  const { h, card, reqs } = await open(CMDS, (url, method, body) => {
    if (method === 'PUT') return jsonRes({ error: 'cwd escapes worktree root' }, 400);
    if (url.endsWith('/remove')) {
      removes++;
      return jsonRes({ rev: 'e1.2.r1', token: 'tok1', commands: [CMDS[0]] });
    }
    return jsonRes({}, 404);
  });
  const s = card('user:test');
  h.fire(row(s).more, 'click');
  const e = edit(s);
  type(h, e.ta, '   ');
  h.fire(e.save, 'click');
  assert.equal(e.err.hidden, false);
  assert.equal(e.err.textContent, EN['js.ucmd.save.empty']);
  assert.equal(reqs.filter(r => r.method === 'PUT').length, 0);
  type(h, e.ta, 'go test ./...');
  type(h, e.label, '');
  h.fire(e.save, 'click');
  assert.equal(e.err.textContent, EN['js.ucmd.label.empty']);
  type(h, e.label, 'tests');
  type(h, e.cwd, '../out');
  h.fire(e.save, 'click');
  await h.flushMicrotasks();
  assert.equal(e.err.hidden, false);
  assert.equal(e.err.textContent, 'cwd escapes worktree root');
  assert.ok(edit(s), 'the drawer stays open on a refusal, with the draft');

  h.holdConfirm(e.del, 500);
  assert.equal(removes, 0);
  assert.equal(h.warns.at(-1), EN['js.ucmd.hold.early.del']);
  h.holdConfirm(e.del, 1000);
  await h.flushMicrotasks();
  assert.equal(removes, 1);
  const del = reqs.find(r => r.url.endsWith('/remove'));
  assert.deepEqual(del.body, { revision: 2, source: 'user' });
  assert.equal(h.composer.querySelectorAll('.ucmd-card').length, 1);
  assert.equal(edit(h.composer.querySelector('.ucmd-card')), null, 'the removed row and its drawer are gone');
});

test('editor sizing, trailing newline, and scroll sync keep the overlay aligned', async () => {
  const { h, card } = await open(CMDS);
  const d = card('agent:demo');
  h.fire(row(d).body, 'click');
  const i = inst(d);

  const long = Array.from({ length: 20 }, (_, k) => 'echo line ' + k).join('\n');
  type(h, i.ta, long);
  assert.equal(i.ta.style.getPropertyValue('--ucmd-rows'), '20', 'rows track the line count; CSS caps at 140px then scrolls');
  assert.equal(i.lines.textContent, '20 lines');
  assert.equal(i.code.textContent, long);

  type(h, i.ta, 'echo a\n');
  assert.equal(i.code.textContent, 'echo a\n ', 'a trailing newline keeps its empty last row in the backdrop');
  assert.equal(i.ta.style.getPropertyValue('--ucmd-rows'), '2');

  i.ta.scrollTop = 48;
  i.ta.scrollLeft = 12;
  h.fire(i.ta, 'scroll');
  assert.equal(i.code.style.transform, 'translate(-12px,-48px)', 'backdrop mirrors both scroll axes');
  i.ta.scrollTop = 0;
  i.ta.scrollLeft = 0;
  h.fire(i.ta, 'scroll');
  assert.equal(i.code.style.transform, '');

  // Repainting is keyed on text: an unchanged value does not rebuild spans.
  const first = i.code.children[0];
  h.ctx.ucmdCodePaint(h.ctx.ucmdNodes['agent:demo'].dw.code);
  assert.equal(i.code.children[0], first);
});

test('create form uses the highlighted editor, Enter submits, and the new row flashes', async () => {
  const { h, card } = await open([], (url, method, body) => {
    if (method === 'POST' && url.endsWith('/user-commands')) {
      return jsonRes({ rev: 'e1.2.r1', token: 'tok1', commands: [{ id: 'deploy', source: 'user', label: body.label, line: body.line, cwd: body.cwd, prompt: body.prompt, revision: 1 }] }, 201);
    }
    return jsonRes({}, 404);
  });
  h.fire(h.composer.querySelector('.ucmd-add-btn'), 'click');
  h.fire(h.composer.querySelector('.ucmd-agent-foot .ucmd-link-btn'), 'click');
  const form = h.composer.querySelector('.ucmd-add-form');
  const ta = form.querySelector('[data-f="line"]');
  assert.ok(form.querySelector('.ucmd-code .ucmd-code-hl'), 'the shell field is the highlighted overlay editor');
  assert.equal(form.querySelector('.ucmd-code-gl').textContent, '$');
  form.querySelector('[data-f="label"]').value = 'Deploy';
  ta.value = './deploy.sh --env=staging';
  h.fire(ta, 'input');
  assert.ok(tokenClasses(form.querySelector('.ucmd-code-hl code')).some(([c]) => c === 'f'), 'tokens painted while typing');
  const ev = h.fire(ta, 'keydown', { key: 'Enter', shiftKey: false });
  assert.equal(ev.defaultPrevented, true);
  await h.flushMicrotasks();
  assert.equal(form.hidden, true);
  const fresh = card('user:deploy');
  assert.ok(fresh, 'the created command is listed');
  assert.equal(fresh.classList.contains('is-new'), true, 'it flashes once');
  assert.equal(inst(fresh), null, 'a new row does not open a drawer on its own');
  h.advance(2000);
  assert.equal(fresh.classList.contains('is-new'), false);
});

test('CSS contract: compact 40px rows, borderless tonal tokens per theme, scale radial hold, reduced-motion fallback, identical overlay metrics', () => {
  const main = css('dashboard-composer-ucmd.css');
  const ed = css('dashboard-composer-ucmd-editor.css');
  for (const v of ['--ucmd-band:', '--ucmd-band-hover:', '--ucmd-body:', '--ucmd-ed-bg:', '--run-a:', '--ucmd-hold-ink:']) {
    assert.equal(main.split(v).length - 1, 3, v + ' defined for light, prefers-dark and data-theme=dark');
  }
  assert.equal(/:has\(/.test(main + ed), false, 'no :has() selector');
  assert.ok(rule(main, '.composer, .convo-shell > .cbadges, .cq').includes('--run-a: #268bd2'));
  assert.ok(rule(main, '.uc-row').includes('height: 40px'), 'one 40px row per command');
  assert.ok(rule(main, '.ucmd-ibtn').includes('width: 26px') && rule(main, '.ucmd-ibtn').includes('height: 26px'));
  assert.ok(rule(main, '.ucmd-src').includes('width: 62px'), 'source badges share one fixed width so titles align');
  assert.ok(rule(main, '.uc-item.is-open').includes('background: var(--ucmd-band)'));
  assert.ok(rule(main, '.uc-drawer').includes('background: var(--ucmd-body)'));
  assert.ok(rule(main, '.ucmd-pop-body').includes('gap: 6px'));
  assert.equal(rule(main, '.ucmd-pop-body').includes('background'), false, 'rows sit directly on the popover card');
  assert.equal(/border:\s*1px/.test(rule(main, '.uc-row') + rule(main, '.uc-item')), false, 'no row borders');
  assert.ok(main.includes('font-variant-numeric: tabular-nums'), 'counters use tabular-nums');
  assert.ok(rule(main, '.ucmd-ibtn.is-inst').includes('box-shadow: 0 0 0 1.5px color-mix'), 'accent ring while the instance drawer is open');

  // Radial hold: a scale transform that grows over --d-hold-dur, solid when ready.
  const before = rule(main, '.ucmd-ibtn.is-hold::before');
  assert.ok(before.includes('transform-origin: center;') && before.includes('transform: scale(0);') && before.includes('inset: 0;') && before.includes('border-radius: inherit;'));
  assert.equal(before.includes('clip-path: circle('), false);
  assert.ok(rule(main, '.ucmd-ibtn.is-hold.d-hold-active::before').includes('transform: scale(1);'));
  assert.ok(rule(main, '.ucmd-ibtn.is-hold.d-hold-active::before').includes('var(--d-hold-dur, 1000ms) linear'));
  assert.ok(rule(main, '.ucmd-ibtn.is-hold.d-hold-ready::before').includes('transform: scale(1);') && rule(main, '.ucmd-ibtn.is-hold.d-hold-ready::before').includes('opacity: 1'));
  assert.ok(rule(main, '.uc-tbtn.is-hold.d-hold-active::before').includes('transform: scale(1);'));
  assert.equal(rule(main, '.uc-tbtn.is-hold::before').includes('clip-path: circle('), false);
  const reduced = main.slice(main.indexOf('@media (prefers-reduced-motion: reduce)'));
  assert.ok(reduced.includes('transition: none !important') && reduced.includes('.d-hold-active::before'));
  assert.ok(/d-hold-active::before[^}]*opacity: \.38/.test(reduced), 'static translucent fill while holding');

  // Scoped under .composer so `.composer textarea` (0,1,1) cannot restyle them.
  assert.ok(rule(main, '.composer .ucmd-input,\n.composer .ucmd-ta').includes('background: var(--ucmd-input)'));
  const shared = rule(ed, '.composer .ucmd-code-hl,\n.composer .ucmd-code-ta');
  for (const p of ['box-sizing: border-box', 'font-family: var(--wb-mono)', 'font-size: 11.5px', 'line-height: 16px', 'letter-spacing: 0', 'tab-size: 4', 'padding: 1px 2px 1px 0', 'border: 0', 'white-space: pre', 'overflow-wrap: normal', 'word-break: normal', 'font-variant-ligatures: none']) {
    assert.ok(shared.includes(p), 'shared overlay metric: ' + p);
  }
  const ta = rule(ed, '.composer .ucmd-code-ta');
  assert.ok(ta.includes('min-height: 26px') && ta.includes('border-radius: 0'), 'outranks .composer textarea sizing');
  assert.ok(rule(ed, '.composer .ucmd-code-ta:focus').includes('outline: none'));
  assert.ok(ta.includes('max-height: 140px'));
  assert.ok(ta.includes('height: calc(var(--ucmd-rows, 2) * 16px'));
  assert.ok(ta.includes('color: transparent') && ta.includes('-webkit-text-fill-color: transparent'));
  assert.ok(ta.includes('caret-color: var(--wb-fg)'));
  assert.ok(rule(ed, '.ucmd-code-ta::selection').includes('color: transparent'));
  const pre = rule(ed, '.ucmd-code-hl');
  assert.ok(pre.includes('position: absolute') && pre.includes('overflow: hidden') && pre.includes('pointer-events: none'));
  assert.ok(pre.includes('inset: 6px 9px 6px 24px'), 'the backdrop covers exactly the textarea content box');
  assert.ok(rule(ed, '.ucmd-code').includes('padding: 6px 9px 6px 24px'));
  for (const t of ['k', 'x', 's', 'v', 'c', 'o', 'f', 'n']) {
    assert.ok(/var\(--hl-[a-z]+\)/.test(rule(ed, '.ucmd-hl-' + t)), 'token ' + t + ' uses a theme --hl-* colour');
    assert.ok(!/font-(weight|style)/.test(rule(ed, '.ucmd-hl-' + t)), 'token ' + t + ' keeps glyph advances');
  }
  assert.ok(!/#[0-9a-f]{3,8}\b/i.test(ed), 'editor sheet has no hardcoded colours');
  const git = css('dashboard-git.css');
  assert.equal(git.split('--hl-k:').length - 1, 3, '--hl-* exist for light and both dark selectors');
});

// --- Chromium: real layout, overlay alignment and the LOOK screenshots ------
// Runs the production ucmd fragments and CSS in a static composer fixture
// with a stubbed fetch (no daemon). Needs WS_PLAYWRIGHT_MODULE (and
// WS_PLAYWRIGHT_EXECUTABLE when the module's Chromium build is not installed).
// WS_UCMD_LOOK_DIR, when set, receives popover screenshots per theme.
const PW = process.env.WS_PLAYWRIGHT_MODULE;
const pwSkip = PW ? false : 'set WS_PLAYWRIGHT_MODULE to run Chromium acceptance';
const LOOK_CMDS = [
  { id: 'strata-vs', source: 'user', label: 'strata demo (Release + VS 디버거)', description: 'Release 빌드 후 Visual Studio 디버거에 바로 붙입니다.', revision: 1, prompt: '', cwd: 'D:/Workspace/Repos/strata', line: [
    'set -e',
    'cmake --build build --config Release --target strata_demo',
    'devenv.exe build/Release/strata_demo.exe /debugexe'
  ].join('\n') },
  { id: 'strata-lock', source: 'agent', label: 'strata demo: Release 빌드(sys_lock) + 실행 (디버그 모드)', description: 'sys_lock 타깃만 빌드하고 디버그 플래그로 데모를 실행합니다.', revision: 1, prompt: '빌드가 실패하면 첫 번째 오류 로그만 요약해서 알려줘.', cwd: '', line: [
    'set -e',
    'cd strata',
    'cmake --build build --config Release --target sys_lock',
    './build/Release/strata_demo --debug --log-level=trace'
  ].join('\n') },
  { id: 'release-run', source: 'agent', label: 'Release 빌드 후 Strata Demo 실행', description: '', revision: 1, prompt: '', cwd: 'strata', line: [
    'set -e',
    'cmake --build build --config Release',
    './build/Release/strata_demo'
  ].join('\n') },
  { id: 'release-live', source: 'agent', label: 'Release 빌드 후 Strata Demo-Live 실행', description: '', revision: 1, prompt: '', cwd: 'strata', line: [
    'set -e',
    'cmake --build build --config Release',
    './build/Release/strata_demo_live --port 7788'
  ].join('\n') },
  { id: 'git-status', source: 'user', label: 'git 상태 + 최근 커밋 요약', description: '작업 시작 전 현황 점검용', revision: 1, prompt: '변경된 파일 중 위험해 보이는 것만 골라서 알려줘.', cwd: 'agents-plugin-tool', line: 'git status -sb\ngit log --oneline -n 8' },
  { id: 'wsdashboard-race', source: 'user', label: 'wsdashboard Go 테스트 (race)', description: '', revision: 1, prompt: '', cwd: 'agents-plugin-tool/internal/wsdashboard', line: 'go test -race ./... 2>&1 | tail -40' }
];

async function openChromium(t, { colorScheme = 'dark', lang = 'en', reducedMotion = 'reduce' } = {}) {
  const { chromium } = require(PW);
  const exe = process.env.WS_PLAYWRIGHT_EXECUTABLE;
  const browser = await chromium.launch({ headless: true, ...(exe ? { executablePath: exe } : {}) });
  t.after(() => browser.close());
  const ctx = await browser.newContext({ viewport: { width: 900, height: 1000 }, reducedMotion, colorScheme, deviceScaleFactor: 2 });
  const page = await ctx.newPage();
  const errs = [];
  page.on('pageerror', e => errs.push(e.message));
  page.on('console', m => { if (m.type() === 'error') errs.push(m.text()); });
  const table = JSON.parse(fs.readFileSync(path.resolve(__dirname, '../../wsi18n/tables/' + lang + '.json'), 'utf8'));
  const WB = fs.readFileSync(path.resolve(__dirname, '../../wswhiteboard/assets/page.css'), 'utf8');
  const sheet = [WB, css('dashboard.css'), css('dashboard-status.css'), css('dashboard-user-alert.css'), readAssetSource('wsdashboard', 'dashboard-conversation.css'), readAssetSource('wsdashboard', 'dashboard-composer.css'), css('dashboard-composer-input.css'), readAssetSource('wsdashboard', 'dashboard-conv-trace.css'), css('dashboard-conv-turns.css'), css('dashboard-drawer.css'), css('dashboard-git.css'), css('dashboard-composer-ucmd.css'), css('dashboard-composer-ucmd-editor.css')].join('\n');
  const html = '<!doctype html><html><head><meta charset="utf-8"><link rel="icon" href="data:,"><style>' + sheet + '</style></head>' +
    '<body style="margin:0;padding:560px 24px 24px;width:780px;background:var(--wb-bg)">' +
    '<div id="composer" class="composer" data-cexec="1"><div class="cbadges"><span class="sbwrap"><button type="button" class="sbadge" id="sbadge" hidden></button></span></div>' +
    '<textarea id="ctext" rows="1"></textarea></div><button id="after" type="button">after</button></body></html>';
  await page.route('http://fx.test/', r => r.fulfill({ contentType: 'text/html', body: html }));
  await page.goto('http://fx.test/');
  const shim = 'var doc = document, $ = function (id) { return document.getElementById(id); }, rid = "fx";\n' +
    'var T = ' + JSON.stringify(table) + ';\n' +
    'function wsT(k) { var s = T[k] || k; for (var i = 1; i < arguments.length; i++) s = s.replace("{" + (i - 1) + "}", arguments[i]); return s; }\n' +
    'function wsTn(k, n) { return wsT(k + (n === 1 ? ".one" : ".other"), n); }\n' +
    'function noteWarn(m) { window.__warn = m; } function noteOk(m) { window.__ok = m; } function post(r, b, d) { window.__posts = (window.__posts || []).concat([b]); d(true, {}); }\n' +
    'var composer = $("composer"), ctext = $("ctext"), cexecEnabled = true, cexecToken = "tok";\n' +
    'function cexecNewID() { return "sub-" + Math.random().toString(36).slice(2, 10); } function cexecTrackSubmission() {} function cexecUnreachable(w) { return w; } function cexecList(cb) { cb([], ""); }\n' +
    'window.fetch = function (u, o) { window.__fetches = (window.__fetches || []).concat([{ url: String(u), body: o && o.body }]); return Promise.resolve({ ok: true, status: 200, json: function () { return Promise.resolve(window.__slots); }, text: function () { return Promise.resolve(JSON.stringify(window.__slots)); } }); };\n' +
    'window.__slots = ' + JSON.stringify({ rev: '1.1.x', token: 'tok', commands: LOOK_CMDS }) + ';\n';
  await page.addScriptTag({ content: fs.readFileSync(path.join(ASSETS, 'hold-confirm.js'), 'utf8') });
  const files = ['dashboard-composer-ucmd-editor.js', 'dashboard-composer-ucmd-card.js', 'dashboard-composer-ucmd.js'].map(f => fs.readFileSync(path.join(ASSETS, f), 'utf8')).join('\n');
  await page.addScriptTag({ content: '(function(){function sessionAuxiliaryReady(){ return true; }' + shim + files + '\n})();' });
  await page.click('#ucmdbadge');
  await page.waitForSelector('.ucmd-pop:not([hidden]) .ucmd-card');
  const look = async name => {
    const dir = process.env.WS_UCMD_LOOK_DIR;
    if (dir) await page.locator('.ucmd-pop').screenshot({ path: path.join(dir, 'live-' + lang + '-' + colorScheme + '-' + name + '.png') });
  };
  return { page, errs, look };
}

// align measures, for the first, middle and last glyph of every visible line,
// how far the painted backdrop glyph sits from where the textarea's own text
// grid puts it (same font advance and line height, same origin and scroll).
// dy is the glyph box offset inside a 16px line (half-leading), calibrated
// once at scroll 0 so a scroll desync cannot hide inside it.
function alignProbe({ s, dy }) {
  const ta = document.querySelector(s), code = ta.parentNode.querySelector('code');
  const cs = getComputedStyle(ta), cv = document.createElement('canvas').getContext('2d');
  cv.font = cs.fontWeight + ' ' + cs.fontSize + ' ' + cs.fontFamily;
  const adv = cv.measureText('0').width, lh = parseFloat(cs.lineHeight);
  const r = ta.getBoundingClientRect(), lines = ta.value.split('\n');
  const want = new Map();
  let at = 0;
  lines.forEach((l, li) => {
    [0, Math.floor(l.length / 2), l.length - 1].forEach(ci => { if (ci >= 0 && ci < l.length) want.set(at + ci, [li, ci]); });
    at += l.length + 1;
  });
  const walker = document.createTreeWalker(code, NodeFilter.SHOW_TEXT);
  let off = 0, n, worst = 0, checked = 0, firstDy = null;
  while ((n = walker.nextNode())) {
    for (let i = 0; i < n.data.length; i++) {
      const pos = want.get(off + i);
      if (!pos) continue;
      const rg = document.createRange();
      rg.setStart(n, i);
      rg.setEnd(n, i + 1);
      const g = rg.getBoundingClientRect();
      if (g.bottom < r.top || g.top > r.bottom || g.right < r.left || g.left > r.right) continue;
      const x = r.left + parseFloat(cs.paddingLeft) + pos[1] * adv - ta.scrollLeft;
      const y = r.top + parseFloat(cs.paddingTop) + pos[0] * lh - ta.scrollTop;
      if (firstDy === null) firstDy = g.top - y;
      worst = Math.max(worst, Math.abs(g.left - x), Math.abs(g.top - y - (dy || 0)));
      checked++;
    }
    off += n.data.length;
  }
  return { worst, checked, firstDy, st: ta.scrollTop, sl: ta.scrollLeft, sh: ta.scrollHeight, ch: ta.clientHeight };
}

for (const colorScheme of ['dark', 'light']) {
  test('Chromium ' + colorScheme + ': 40px rows, aligned badges, drawers, hold-ring and glyph-exact overlay', { skip: pwSkip }, async t => {
    const { page, errs, look } = await openChromium(t, { colorScheme, lang: 'ko' });
    const geo = await page.evaluate(() => {
      const r = el => el.getBoundingClientRect();
      const rows = [...document.querySelectorAll('.uc-row')];
      const cards = [...document.querySelectorAll('.ucmd-card')];
      const bg = el => getComputedStyle(el).backgroundColor;
      return {
        heights: rows.map(x => r(x).height),
        badgeLefts: [...document.querySelectorAll('.ucmd-src')].map(x => Math.round(r(x).left)),
        badgeWidths: [...document.querySelectorAll('.ucmd-src')].map(x => Math.round(r(x).width)),
        titleLefts: [...document.querySelectorAll('.uc-title')].map(x => Math.round(r(x).left)),
        btn: [...document.querySelectorAll('.ucmd-ibtn')].map(x => [Math.round(r(x).width), Math.round(r(x).height)]),
        actRights: rows.map(x => Math.round(r(x.querySelector('.ucmd-ibtn-more')).right)),
        gap: r(cards[1]).top - r(cards[0]).bottom,
        pop: bg(document.querySelector('.ucmd-pop')),
        body: bg(document.querySelector('.ucmd-pop-body')),
        border: getComputedStyle(rows[0]).borderTopWidth,
        hd: ['.ucmd-pop-hd', '.ucmd-add-btn', '.ucmd-pop-title', '.ucmd-count', '.ucmd-pop-sub', '.ucmd-close-btn'].map(q => { const e = document.querySelector(q), b = e.getBoundingClientRect(); return [q, Math.round(b.height * 10) / 10, getComputedStyle(e).lineHeight]; })
      };
    });
    assert.ok(Math.abs(geo.hd[0][1] - 40) < 0.6, 'popover header is 40px like the mockup: ' + JSON.stringify(geo.hd));
    assert.ok(geo.heights.every(h => Math.abs(h - 40) < 0.6), 'every row is ~40px: ' + geo.heights);
    assert.equal(new Set(geo.badgeLefts).size, 1, 'source badges share one left edge: ' + geo.badgeLefts);
    assert.equal(new Set(geo.badgeWidths).size, 1, 'source badges share one width: ' + geo.badgeWidths);
    assert.equal(new Set(geo.titleLefts).size, 1, 'titles align after the badge: ' + geo.titleLefts);
    assert.ok(geo.btn.every(([w, h]) => w === 26 && h === 26), 'icon buttons are 26px: ' + JSON.stringify(geo.btn));
    assert.equal(new Set(geo.actRights).size, 1, 'right-side buttons align across rows');
    assert.ok(Math.abs(geo.gap - 2) < 0.6, 'rows are 2px apart: ' + geo.gap);
    assert.equal(geo.border, '0px', 'rows are borderless');
    await look('collapsed');

    // Instance Mode: row-body click; drawer geometry, ring on [▶]/[↗].
    const tile = '.ucmd-card[data-ucmd-key="agent:strata-lock"]';
    await page.click(tile + ' .uc-body');
    const sel = tile + ' .uc-drawer[data-kind="inst"] .ucmd-code-ta';
    assert.equal(await page.evaluate(s => document.activeElement === document.querySelector(s), sel), true);
    const ring = await page.evaluate(s => {
      const run = document.querySelector(s + ' .ucmd-ibtn-run'), ask = document.querySelector(s + ' .ucmd-ibtn-ask');
      return [getComputedStyle(run).boxShadow, getComputedStyle(ask).boxShadow, getComputedStyle(document.querySelector(s)).backgroundColor];
    }, tile);
    assert.notEqual(ring[0], 'none', '[▶] carries the accent ring');
    assert.notEqual(ring[1], 'none', '[↗] carries the accent ring');
    const metrics = await page.evaluate(s => {
      const ta = document.querySelector(s), pre = ta.parentNode.querySelector('.ucmd-code-hl');
      const props = ['fontFamily', 'fontSize', 'fontWeight', 'fontStyle', 'lineHeight', 'letterSpacing', 'wordSpacing', 'tabSize', 'paddingTop', 'paddingRight', 'paddingBottom', 'paddingLeft', 'borderTopWidth', 'borderLeftWidth', 'whiteSpace', 'wordBreak', 'overflowWrap', 'boxSizing', 'fontVariantLigatures', 'fontKerning', 'textIndent'];
      const a = getComputedStyle(ta), b = getComputedStyle(pre);
      const ra = ta.getBoundingClientRect(), rb = pre.getBoundingClientRect();
      return { diff: props.filter(p => a[p] !== b[p]).map(p => p + ':' + a[p] + '|' + b[p]), rect: [ra.left - rb.left, ra.top - rb.top, ra.width - rb.width, ra.height - rb.height], ink: a.webkitTextFillColor, caret: a.caretColor };
    }, sel);
    assert.deepEqual(metrics.diff, [], 'pre and textarea share every text metric');
    assert.ok(metrics.rect.every(v => Math.abs(v) < 0.01), 'pre exactly covers the textarea: ' + metrics.rect);
    assert.equal(metrics.ink, 'rgba(0, 0, 0, 0)', 'native text ink is transparent');
    await look('instance');

    let a = await page.evaluate(alignProbe, { s: sel, dy: 0 });
    const dy = a.firstDy;
    assert.ok(dy >= 0 && dy < 3, 'glyph box sits inside its 16px line: ' + dy);
    a = await page.evaluate(alignProbe, { s: sel, dy });
    assert.ok(a.checked > 5 && a.worst < 0.75, 'aligned at rest: ' + JSON.stringify(a));
    await page.keyboard.press('Control+End');
    await page.keyboard.press('Shift+Enter');
    await page.keyboard.type('echo "done" && exit 0');
    await page.waitForTimeout(50);
    a = await page.evaluate(alignProbe, { s: sel, dy });
    assert.ok(a.checked > 3 && a.worst < 0.75, 'aligned after typing: ' + JSON.stringify(a));
    await look('instance-modified');

    // Permanent Edit: [⋯] swaps the drawer; a draft survives closing with the dot.
    await page.click(tile + ' .ucmd-ibtn-more');
    await look('edit');
    await page.fill(tile + ' input[data-f="label"]', 'draft title');
    await look('edit-dirty');
    await page.click(tile + ' .ucmd-ibtn-more');
    assert.equal(await page.evaluate(s => document.querySelector(s + ' .ucmd-ibtn-more').classList.contains('has-dirty'), tile), true);
    await look('edit-dot');
    assert.deepEqual(errs, []);
  });
}

test('Chromium: the 1s radial hold grows with transform scale (static fill under reduced motion), early release dispatches nothing, a full hold dispatches the saved template', { skip: pwSkip }, async t => {
  const tileSel = '.ucmd-card[data-ucmd-key="user:strata-vs"]';
  const beforeStyle = s => {
    const cs = getComputedStyle(document.querySelector(s), '::before');
    const match = /^matrix\(([^)]+)\)$/.exec(cs.transform);
    const scale = cs.transform === 'none' ? 1 : match ? Number(match[1].split(',')[0]) : NaN;
    return { scale, transform: cs.transform, op: parseFloat(cs.opacity) };
  };
  const press = async (page, sel) => {
    const b = await page.locator(sel).boundingBox();
    await page.mouse.move(b.x + b.width / 2, b.y + b.height / 2);
    await page.mouse.down();
  };
  const runs = page => page.evaluate(() => (window.__fetches || []).filter(x => /\/run$/.test(x.url)));

  // Animated: the scale is part-grown mid-hold, full and solid once ready.
  {
    const { page, errs } = await openChromium(t, { colorScheme: 'dark', lang: 'ko', reducedMotion: 'no-preference' });
    const ask = tileSel + ' .ucmd-ibtn-ask', run = tileSel + ' .ucmd-ibtn-run';
    await press(page, run);
    await page.waitForSelector(run + '.d-hold-active');
    await page.waitForTimeout(350);
    const mid = await page.evaluate(beforeStyle, run);
    assert.ok(mid.scale > 0 && mid.scale < 1, 'mid-hold scale is part-grown: ' + JSON.stringify(mid));
    await page.waitForTimeout(250);
    const late = await page.evaluate(beforeStyle, run);
    assert.ok(late.scale > 0 && late.scale < 1, 'late-hold scale is not full before ready: ' + JSON.stringify(late));
    await page.mouse.up();
    assert.equal((await runs(page)).length, 0, 'releasing before 1s dispatches nothing');
    await page.waitForFunction(s => !document.querySelector(s).classList.contains('d-hold-active'), run);

    await press(page, run);
    await page.waitForSelector(run + '.d-hold-ready', { timeout: 3000 });
    const ready = await page.evaluate(beforeStyle, run);
    assert.equal(ready.scale, 1, 'ready scale is full: ' + JSON.stringify(ready));
    assert.equal(ready.op, 1);
    await page.mouse.up();
    await page.waitForFunction(() => (window.__fetches || []).some(x => /\/run$/.test(x.url)));
    const sent = JSON.parse((await runs(page))[0].body);
    assert.equal(sent.source, 'user');
    assert.equal('line' in sent, false, 'the saved template is dispatched, not an instance override');
    assert.deepEqual(errs, []);
    void ask;
  }

  // Reduced motion: no transition, a static translucent fill while held.
  {
    const { page, errs } = await openChromium(t, { colorScheme: 'light', lang: 'ko', reducedMotion: 'reduce' });
    const ask = tileSel + ' .ucmd-ibtn-ask';
    await press(page, ask);
    await page.waitForSelector(ask + '.d-hold-active');
    const st = await page.evaluate(s => {
      const cs = getComputedStyle(document.querySelector(s), '::before');
      const match = /^matrix\(([^)]+)\)$/.exec(cs.transform);
      return { scale: match ? Number(match[1].split(',')[0]) : NaN, transform: cs.transform, op: parseFloat(cs.opacity), dur: cs.transitionDuration };
    }, ask);
    assert.equal(st.scale, 1, 'the static fill is already full: ' + JSON.stringify(st));
    assert.ok(Math.abs(st.op - 0.38) < 0.02, 'static translucent fill under reduced motion: ' + st.op);
    assert.equal(st.dur, '0s');
    await page.mouse.up();
    assert.deepEqual(errs, []);
  }
});
