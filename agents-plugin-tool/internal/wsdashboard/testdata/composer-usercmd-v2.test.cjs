const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');
const { EN, jsonRes, makeUcmdHarness } = require('./usercmd-harness.cjs');

test('trigger button mounts right after #sbadge, stays visible at 0 commands, hides on 403', async () => {
  const calls = [];
  const h = makeUcmdHarness((url, opts) => {
    calls.push({ url, method: opts.method || 'GET' });
    return jsonRes({ rev: 'e1.1.r1', token: 'tok1', commands: [] });
  });
  await h.flushMicrotasks();

  const badge = h.document.getElementById('ucmdbadge');
  assert(badge, '#ucmdbadge created');
  assert.equal(h.document.getElementById('bgbadge').nextSibling, badge, 'inserted right after #bgbadge');
  assert.equal(badge.hidden, false, 'always visible even at 0 commands');
  assert.equal(badge.classList.contains('is-empty'), true);
  assert.equal(h.observed.includes(badge), true, 'registered with xhRo');
  assert.ok(h.hudLayouts >= 1, 'triggers xhLayout');

  // Opening popover at 0 commands shows empty state.
  h.fire(badge, 'click');
  const pop = h.composer.querySelector('.ucmd-pop');
  assert.equal(pop.hidden, false);
  assert.equal(h.composer.querySelector('.ucmd-empty').hidden, false);
  assert.equal(h.composer.querySelector('.ucmd-list').hidden, true);

  // Denied fetch (403) hides trigger and closes popover.
  h.setFetch(() => Promise.resolve({ ok: false, status: 403, json: () => Promise.resolve({}), text: () => Promise.resolve('forbidden') }));
  h.ctx.ucmdFetch();
  await h.flushMicrotasks();
  assert.equal(badge.hidden, true);
  assert.equal(pop.hidden, true);
});

test('dual-scope same-ID coexistence: keyed rows, per-scope Permanent Edit draft with zero focus loss, and a save PUT carrying the scope', async () => {
  const reqs = [];
  const baseCommands = [
    { id: 'build', source: 'agent', label: 'Agent Build', line: 'go build ./...', prompt: 'Check build', cwd: 'backend', revision: 'r1' },
    { id: 'build', source: 'user', label: 'My Build', line: 'make all\nmake check', prompt: '', cwd: '', revision: 'r2' }
  ];
  const h = makeUcmdHarness((url, opts) => {
    const method = opts.method || 'GET';
    const body = opts.body ? JSON.parse(opts.body) : null;
    reqs.push({ url, method, body });
    if (method === 'GET') return jsonRes({ rev: 'e1.1.r1', token: 'tok1', commands: baseCommands });
    if (method === 'PUT') {
      const updated = baseCommands.map(c =>
        c.id === 'build' && c.source === body.source
          ? Object.assign({}, c, { line: body.line, prompt: body.prompt, revision: 'r3' })
          : c
      );
      return jsonRes({ rev: 'e1.2.r1', token: 'tok1', commands: updated });
    }
    return jsonRes({}, 404);
  });
  await h.flushMicrotasks();

  const badge = h.document.getElementById('ucmdbadge');
  assert.equal(badge.classList.contains('is-empty'), false);
  assert.equal(badge.querySelector('.ucmd-trigger-cnt').textContent, '2');
  h.fire(badge, 'click');

  const cards = h.composer.querySelectorAll('.ucmd-card');
  assert.equal(cards.length, 2, 'both agent:build and user:build coexist');
  assert.equal(cards[0].getAttribute('data-ucmd-key'), 'agent:build');
  assert.equal(cards[1].getAttribute('data-ucmd-key'), 'user:build');

  // The multi-line user command opens whole in its Instance Mode editor.
  h.fire(cards[1].querySelector('.uc-body'), 'click');
  const userIn = cards[1].querySelector('.uc-drawer textarea[data-f="line"]');
  assert.equal(userIn.tagName, 'TEXTAREA');
  assert.equal(userIn.value, 'make all\nmake check');

  // Permanent Edit on agent:build keeps focus and toggles dirty in place without a DOM rebuild.
  const agentCard = cards[0];
  h.fire(agentCard.querySelector('.ucmd-ibtn-more'), 'click');
  assert.equal(h.composer.querySelectorAll('.uc-drawer').length, 1, 'opening a row folds the other row\'s drawer');
  const cmdIn = agentCard.querySelector('textarea[data-f="line"]');
  const prIn = agentCard.querySelector('textarea[data-f="prompt"]');
  cmdIn.focus();
  cmdIn.value = 'go build -race ./...';
  h.fire(cmdIn, 'input');
  assert.equal(h.document.activeElement, cmdIn, 'focus preserved on input');
  assert.equal(agentCard.classList.contains('is-dirty'), true);
  assert.equal(agentCard.querySelector('.ucmd-ibtn-more').classList.contains('has-dirty'), true);
  assert.equal(agentCard.querySelector('[data-act="revert"]').disabled, false);

  // Incoming SSE refresh preserves the active input focus and the unsaved draft.
  h.ctx.ucmdApply({ rev: 'e1.1.r1', token: 'tok1', commands: baseCommands }, false);
  assert.equal(h.composer.querySelectorAll('.ucmd-card')[0], agentCard, 'same DOM card node reused');
  assert.equal(h.document.activeElement, cmdIn, 'focus preserved across SSE update');
  assert.equal(cmdIn.value, 'go build -race ./...', 'unsaved draft preserved across SSE update');
  assert.equal(h.composer.querySelectorAll('.ucmd-card')[1].classList.contains('is-dirty'), false, 'the draft belongs to the agent scope only');

  // Enter in the editor is a newline; it never runs or sends.
  const enterEv = h.fire(cmdIn, 'keydown', { key: 'Enter' });
  assert.equal(enterEv.defaultPrevented, false);
  assert.equal(reqs.filter(r => r.url.endsWith('/run')).length, 0);
  assert.equal(h.posts.length, 0);

  // Revert clears the draft; edit again and Save -> PUT with source, revision, line, prompt.
  h.fire(agentCard.querySelector('[data-act="revert"]'), 'click');
  assert.equal(cmdIn.value, 'go build ./...');
  assert.equal(agentCard.classList.contains('is-dirty'), false);
  cmdIn.value = 'go build -v ./...';
  h.fire(cmdIn, 'input');
  prIn.value = 'Check verbose build';
  h.fire(prIn, 'input');
  h.fire(agentCard.querySelector('[data-act="save"]'), 'click');
  await h.flushMicrotasks();

  const put = reqs.find(r => r.method === 'PUT');
  assert(put, 'PUT request sent');
  assert.equal(put.url, '/s/sess1/user-commands/build');
  assert.deepEqual(put.body, {
    source: 'agent',
    revision: 'r1',
    line: 'go build -v ./...',
    prompt: 'Check verbose build'
  });
  assert.equal(agentCard.classList.contains('is-dirty'), false, 'dirty cleared after save');
});

test('1s hold confirmation on Run, Ask Agent (preserving #composer draft), Delete, and Escape/early-release safety', async () => {
  const reqs = [];
  const cmds = [
    { id: 'test', source: 'agent', label: 'Run Tests', line: 'go test ./...', prompt: 'Check failures', cwd: 'pkg', revision: 'r1' }
  ];
  const h = makeUcmdHarness((url, opts) => {
    const method = opts.method || 'GET';
    const body = opts.body ? JSON.parse(opts.body) : null;
    reqs.push({ url, method, body });
    if (method === 'GET') return jsonRes({ rev: 'e1.1.r1', token: 'tok1', commands: cmds });
    if (url.endsWith('/run')) return jsonRes({ id: body.submission_id, command: body.line || 'go test ./...', exec_id: 'ex1', token: 'tok1' });
    if (url.endsWith('/remove')) return jsonRes({ rev: 'e1.2.r1', token: 'tok1', commands: [] });
    return jsonRes({}, 404);
  });
  await h.flushMicrotasks();

  const badge = h.document.getElementById('ucmdbadge');
  const pop = h.composer.querySelector('.ucmd-pop');
  h.fire(badge, 'click');
  const card = h.composer.querySelector('.ucmd-card');
  const runBtn = card.querySelector('.ucmd-ibtn-run');
  const askBtn = card.querySelector('.ucmd-ibtn-ask');
  const runs = () => reqs.filter(r => r.url.endsWith('/run')).length;

  // 1) Early release (<1000ms) on ▶ cancels and emits the hold reminder toast; nothing runs.
  h.holdConfirm(runBtn, 400);
  assert.equal(runs(), 0);
  assert.equal(h.warns.at(-1), EN['js.ucmd.hold.early.run']);

  // 2) Escape during an active hold cancels ONLY the hold, keeping the popover open.
  h.holdConfirm(runBtn, 600, { escape: true });
  assert.equal(pop.hidden, false, 'popover stays open when Escape cancels a hold');
  assert.equal(runs(), 0);

  // 3) Full 1000ms hold on ↗ sends the saved template as an immediate structured POST /message WITHOUT touching the #composer draft.
  h.holdConfirm(askBtn, 1000);
  await h.flushMicrotasks();
  assert.equal(h.posts.length, 1);
  assert.equal(h.posts[0].route, 'message');
  assert.equal(h.posts[0].body.text, [
    '<ws:ucmd label="Run Tests">',
    'User requested execution of the following command.',
    '<cmd cwd="pkg">go test ./...</cmd>',
    '<prompt>Check failures</prompt>',
    '</ws:ucmd>'
  ].join('\n'));
  assert.equal(h.ctext.value, 'unsent composer draft', '#composer draft untouched');
  assert.equal(pop.hidden, true, 'popover closes after ask send');

  // 4) Reopen, open Instance Mode, edit, and a 1000ms hold on ▶ sends the edited line override + source to /run and tracks the ucmd origin.
  h.advance(700);
  h.fire(badge, 'click');
  h.fire(card.querySelector('.uc-body'), 'click');
  const ta = card.querySelector('.uc-drawer textarea[data-f="line"]');
  ta.value = 'go test -race ./...';
  h.fire(ta, 'input');
  h.holdConfirm(runBtn, 1000);
  await h.flushMicrotasks();
  const runReq = reqs.find(r => r.url.endsWith('/run'));
  assert(runReq, 'run POST sent');
  assert.equal(runReq.body.source, 'agent');
  assert.equal(runReq.body.line, 'go test -race ./...');
  assert.equal(h.tracked.length, 1);
  assert.equal(h.tracked[0].origin, 'ucmd');
  assert.equal(pop.hidden, false, 'an instance run keeps the popover (and drawer) open');

  // 5) After the guard expires, open Permanent Edit and a full 1000ms hold on Delete removes the command.
  h.advance(700);
  h.fire(card.querySelector('.ucmd-ibtn-more'), 'click');
  h.holdConfirm(card.querySelector('[data-act="del"]'), 1000);
  await h.flushMicrotasks();
  const delReq = reqs.find(r => r.url.endsWith('/remove'));
  assert(delReq, 'remove POST sent');
  assert.deepEqual(delReq.body, { revision: 'r1', source: 'agent' });
  assert.equal(h.composer.querySelectorAll('.ucmd-card').length, 0);
  assert.equal(h.composer.querySelector('.ucmd-empty').hidden, false);
});

test('inline + New command form validates required fields, shows 400 error inline, and adds user command on 201', async () => {
  let postAttempt = 0;
  const h = makeUcmdHarness((url, opts) => {
    const method = opts.method || 'GET';
    const body = opts.body ? JSON.parse(opts.body) : null;
    if (method === 'GET') return jsonRes({ rev: 'e1.1.r1', token: 'tok1', commands: [] });
    if (method === 'POST' && url.endsWith('/user-commands')) {
      postAttempt++;
      if (postAttempt === 1) return jsonRes({ error: 'cwd escapes worktree root' }, 400);
      return jsonRes({
        rev: 'e1.2.r1',
        token: 'tok1',
        commands: [{ id: 'deploy', source: 'user', label: body.label, line: body.line, cwd: body.cwd, prompt: body.prompt, revision: 'r1' }]
      }, 201);
    }
    return jsonRes({}, 404);
  });
  await h.flushMicrotasks();

  const badge = h.document.getElementById('ucmdbadge');
  h.fire(badge, 'click');
  h.fire(h.composer.querySelector('.ucmd-add-btn'), 'click');
  h.fire(h.composer.querySelector('.ucmd-agent-foot .ucmd-link-btn'), 'click');

  const form = h.composer.querySelector('.ucmd-add-form');
  const errEl = form.querySelector('.ucmd-form-err');
  assert.equal(form.hidden, false);
  assert.equal(h.composer.querySelector('.ucmd-empty').hidden, true, 'empty card hidden while adding');

  // Empty submit shows client validation error.
  h.fire(form, 'submit');
  assert.equal(errEl.hidden, false);
  assert.equal(errEl.textContent, EN['js.ucmd.form.req']);

  // Fill fields with bad cwd -> server 400 renders inline, form stays open with values preserved.
  form.querySelector('[data-f="label"]').value = 'Deploy';
  form.querySelector('[data-f="cwd"]').value = '../outside';
  form.querySelector('[data-f="line"]').value = './deploy.sh';
  form.querySelector('[data-f="prompt"]').value = 'Verify rollout';
  h.fire(form, 'submit');
  await h.flushMicrotasks();
  assert.equal(form.hidden, false);
  assert.equal(errEl.hidden, false);
  assert.equal(errEl.textContent, 'cwd escapes worktree root');
  assert.equal(form.querySelector('[data-f="label"]').value, 'Deploy');

  // Fix cwd -> 201 closes form, clears fields, and renders the new user card.
  form.querySelector('[data-f="cwd"]').value = 'scripts';
  h.fire(form, 'submit');
  await h.flushMicrotasks();
  assert.equal(form.hidden, true);
  assert.equal(h.composer.querySelectorAll('.ucmd-card').length, 1);
  assert.equal(h.composer.querySelector('.ucmd-card').getAttribute('data-source'), 'user');
  assert.equal(h.composer.querySelector('.ucmd-cwd').textContent, 'scripts');
});

test('keyboard Space/Enter hold-to-confirm, empty-line guard, and 409 stale/withdrawn on delete preserve drafts and warn', async () => {
  const reqs = [];
  let delAttempt = 0;
  const cmds = [
    { id: 'build', source: 'agent', label: 'Build', line: 'go build ./...', prompt: 'Check errors', cwd: '', revision: 'r1' }
  ];
  const h = makeUcmdHarness((url, opts) => {
    const method = opts.method || 'GET';
    const body = opts.body ? JSON.parse(opts.body) : null;
    reqs.push({ url, method, body });
    if (method === 'GET') return jsonRes({ rev: 'e1.1.r1', token: 'tok1', commands: cmds });
    if (url.endsWith('/run')) return jsonRes({ id: body.submission_id, command: body.line || 'go build ./...', exec_id: 'ex1', token: 'tok1' });
    if (url.endsWith('/remove')) {
      delAttempt++;
      if (delAttempt === 1) {
        return jsonRes({
          error: 'stale',
          rev: 'e1.2.r1',
          token: 'tok1',
          commands: [{ id: 'build', source: 'agent', label: 'Build', line: 'go build ./...', prompt: 'Updated by agent', cwd: '', revision: 'r2' }]
        }, 409);
      }
      return jsonRes({ error: 'withdrawn', rev: 'e1.3.r1', token: 'tok1', commands: [] }, 409);
    }
    return jsonRes({}, 404);
  });
  await h.flushMicrotasks();

  const badge = h.document.getElementById('ucmdbadge');
  h.fire(badge, 'click');
  const card = h.composer.querySelector('.ucmd-card');
  const runBtn = card.querySelector('.ucmd-ibtn-run');
  const askBtn = card.querySelector('.ucmd-ibtn-ask');
  const runs = () => reqs.filter(r => r.url.endsWith('/run')).length;

  // 1) Keyboard Space early release (<1000ms) cancels and emits the hold reminder toast.
  runBtn.focus();
  h.fire(runBtn, 'keydown', { key: ' ', repeat: false });
  h.advance(300);
  h.fire(runBtn, 'keyup', { key: ' ' });
  assert.equal(runs(), 0);
  assert.equal(h.warns.at(-1), EN['js.ucmd.hold.early.run']);

  // 2) Keyboard Enter full 1000ms hold + release confirms the template run.
  h.fire(runBtn, 'keydown', { key: 'Enter', repeat: false });
  h.advance(1000);
  h.fire(runBtn, 'keyup', { key: 'Enter' });
  await h.flushMicrotasks();
  assert.equal(runs(), 1);

  // 3) An emptied Instance Mode command prevents ↗ from dispatching POST /message.
  h.advance(700);
  h.fire(badge, 'click');
  h.fire(card.querySelector('.uc-body'), 'click');
  const ta = card.querySelector('.uc-drawer textarea[data-f="line"]');
  ta.value = '   ';
  h.fire(ta, 'input');
  h.holdConfirm(askBtn, 1000);
  assert.equal(h.posts.length, 0, 'empty command line does not send ask message');
  assert.equal(h.warns.at(-1), EN['js.ucmd.save.empty']);

  // 4) 409 stale on delete keeps the unsaved Permanent Edit draft and shows the stale warning.
  h.fire(card.querySelector('.ucmd-ibtn-more'), 'click');
  const cmdIn = card.querySelector('.uc-drawer[data-kind="edit"] textarea[data-f="line"]');
  cmdIn.value = 'go build -race ./...';
  h.fire(cmdIn, 'input');
  h.holdConfirm(card.querySelector('[data-act="del"]'), 1000);
  await h.flushMicrotasks();
  assert.equal(h.warns.at(-1), EN['js.ucmd.stale']);
  assert.equal(h.oks.length, 0);
  const refreshedCard = h.composer.querySelector('.ucmd-card');
  assert.equal(refreshedCard.querySelector('.uc-drawer[data-kind="edit"] textarea[data-f="line"]').value, 'go build -race ./...', 'stale 409 preserves the unsaved draft');
  assert.equal(refreshedCard.classList.contains('is-dirty'), true);

  // 5) 409 withdrawn on delete warns withdrawn and clears the row.
  h.advance(700);
  h.holdConfirm(refreshedCard.querySelector('[data-act="del"]'), 1000);
  await h.flushMicrotasks();
  assert.equal(h.warns.at(-1), EN['js.ucmd.withdrawn']);
  assert.equal(h.composer.querySelectorAll('.ucmd-card').length, 0);
});

test('Ask Agent serializes <ws:ucmd> XML with proper escaping and omits optional edited/cwd when unset', async () => {
  const h = makeUcmdHarness((url, opts) => {
    const method = opts.method || 'GET';
    if (method === 'GET') {
      return jsonRes({
        rev: 'e1.1.r1',
        token: 'tok1',
        commands: [
          {
            id: 'esc',
            source: 'user',
            label: 'Build & "Test" <v1> \'ok\'',
            line: 'echo "a < b" && cat [Image #1] > out.txt',
            cwd: '',
            prompt: '',
            revision: 'r1'
          }
        ]
      });
    }
    return jsonRes({}, 404);
  });
  await h.flushMicrotasks();
  h.fire(h.document.getElementById('ucmdbadge'), 'click');
  const askBtn = h.composer.querySelector('.ucmd-card .ucmd-ibtn-ask');
  h.holdConfirm(askBtn, 1000);
  await h.flushMicrotasks();
  assert.equal(h.posts.length, 1);
  assert.equal(h.posts[0].body.text, [
    '<ws:ucmd label="Build &amp; &quot;Test&quot; &lt;v1&gt; &#39;ok&#39;">',
    'User requested execution of the following command.',
    '<cmd>echo "a &lt; b" &amp;&amp; cat &#91;Image #1] &gt; out.txt</cmd>',
    '<prompt>' + EN['js.ucmd.ask.default'] + '</prompt>',
    '</ws:ucmd>'
  ].join('\n'));
  assert.equal(h.posts[0].body.text.includes('edited='), false);
  assert.equal(h.posts[0].body.text.includes('cwd='), false);
  assert.equal(h.posts[0].body.text.includes('[Image #1]'), false);
});

test('optimistic held outboxBubble hydrates <ws:ucmd> cards adjacent to <wb:selection> blocks', () => {
  const deliverySrc = readAssetSource('wsdashboard', 'dashboard-composer-delivery.js') + readAssetSource('wsdashboard', 'dashboard-composer-outbox-bubble.js');
  const bundlesSrc = readAssetSource('wsdashboard', 'dashboard-bundles.js');

  function extractFunc(src, name) {
    const marker = '  function ' + name + '(';
    const start = src.indexOf(marker);
    assert(start >= 0, 'missing ' + marker);
    const end = src.indexOf('\n  }\n', start);
    assert(end >= 0, 'unterminated ' + name);
    return src.slice(start, end + 4);
  }

  function makeEl(tag) {
    return {
      tagName: tag.toUpperCase(),
      className: '',
      attrs: {},
      children: [],
      _text: '',
      get textContent() {
        return this.children.length ? this.children.map(c => c.textContent).join('') : this._text;
      },
      set textContent(v) { this._text = String(v); this.children = []; },
      get firstChild() { return this.children[0] || null; },
      setAttribute(k, v) { this.attrs[k] = String(v); },
      getAttribute(k) { return this.attrs[k]; },
      appendChild(c) { this.children.push(c); return c; },
      cloneNode() { return makeEl(tag); },
      addEventListener() {},
      querySelectorAll(sel) {
        const out = [];
        for (const c of this.children) {
          if (sel.startsWith('.') && c.className && c.className.split(/\s+/).includes(sel.slice(1))) out.push(c);
          if (c.querySelectorAll) out.push(...c.querySelectorAll(sel));
        }
        return out;
      },
      querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
    };
  }

  const doc = {
    createElement: makeEl,
    createElementNS: (_ns, tag) => makeEl(tag),
    createTextNode: t => ({ nodeType: 3, textContent: String(t) }),
    querySelector: () => null
  };
  const window = {};
  vm.runInNewContext(readAssetSource('wsdashboard', 'capsules.js'), { window, document: {} });
  const ctx = vm.createContext({
    window,
    doc,
    TextEncoder,
    Object,
    Array,
    String,
    RegExp,
    heldAct: () => null,
    wsT: k => EN[k] || k,
    marker: n => '[Image #' + n + ']'
  });
  vm.runInContext(
    bundlesSrc + '\n' +
    extractFunc(deliverySrc, 'ucmdUnescapeXml') + '\n' +
    extractFunc(deliverySrc, 'parseUcmdBlock') + '\n' +
    extractFunc(deliverySrc, 'splitUcmdParts') + '\n' +
    extractFunc(deliverySrc, 'outboxBubble'),
    ctx
  );

  const sel = [
    '<wb:selection>',
    '<wb:mention topic="Plan">check this line</wb:mention>',
    '<wb:comment>looks good</wb:comment>',
    '</wb:selection>'
  ].join('\n');
  const ucmd = [
    '<ws:ucmd label="Run Tests">',
    'User requested execution of the following command.',
    '<cmd cwd="pkg">go test ./...</cmd>',
    '</ws:ucmd>'
  ].join('\n');

  const cases = [
    { name: 'selection before ucmd', text: sel + '\n\n' + ucmd, wantSels: 1, wantCards: 1 },
    { name: 'ucmd before selection', text: ucmd + '\n\n' + sel, wantSels: 1, wantCards: 1 },
    { name: 'ucmd between selections', text: sel + '\n\n' + ucmd + '\n\n' + sel, wantSels: 2, wantCards: 1 },
    { name: 'selection, prose, and ucmd', text: sel + '\n\nPlease run:\n\n' + ucmd, wantSels: 1, wantCards: 1 }
  ];

  for (const tc of cases) {
    const bub = ctx.outboxBubble({ id: 'h-' + tc.name, back: { text: tc.text }, pics: [] });
    assert.equal(bub.querySelectorAll('.icapsule-selection').length, tc.wantSels, tc.name + ': selection count');
    assert.equal(bub.querySelectorAll('.ucmd-req').length, tc.wantCards, tc.name + ': ucmd card count');
    assert.equal(bub.querySelector('.ucmd-req-cmd').textContent, 'go test ./...', tc.name + ': cmd text');
    assert.equal(bub.textContent.includes('<ws:ucmd'), false, tc.name + ': raw <ws:ucmd leaked');
    assert.equal(bub.textContent.includes('<wb:selection'), false, tc.name + ': raw <wb:selection leaked');
  }
});

test('+ New command opens the agent request by default; the link switches to the manual form and back', async () => {
  const h = makeUcmdHarness(() => jsonRes({ rev: 'e1.1.r1', token: 'tok1', commands: [] }));
  await h.flushMicrotasks();
  h.fire(h.document.getElementById('ucmdbadge'), 'click');
  h.fire(h.composer.querySelector('.ucmd-add-btn'), 'click');
  const box = h.composer.querySelector('.ucmd-agent-box');
  const form = h.composer.querySelector('.ucmd-add-form');
  assert.equal(box.hidden, false, 'agent box is the default surface');
  assert.equal(form.hidden, true);
  assert.equal(box.querySelectorAll('.ucmd-qchip').length, 3);
  assert.equal(box.querySelector('.ucmd-mcp-pill').textContent, 'session.register_user_command');
  assert.equal(box.querySelector('.ucmd-link-btn').textContent, EN['js.ucmd.agent.manual']);
  h.fire(box.querySelector('.ucmd-link-btn'), 'click');
  assert.equal(box.hidden, true);
  assert.equal(form.hidden, false, 'manual four-field form after the switch');
  h.fire(form.querySelector('.ucmd-link-btn'), 'click');
  assert.equal(box.hidden, false, 'the manual form has a way back');
  assert.equal(form.hidden, true);
  // Reopening after a close starts at the agent request again.
  h.fire(box.querySelector('.ucmd-link-btn'), 'click');
  h.fire(h.composer.querySelector('.ucmd-add-btn'), 'click');
  h.fire(h.composer.querySelector('.ucmd-add-btn'), 'click');
  assert.equal(box.hidden, false);
  assert.equal(form.hidden, true);
});

test('agent request sends <ws:ucmd-add> with the mcp-guidance, guards empty input, and closes the popover', async () => {
  const h = makeUcmdHarness(() => jsonRes({ rev: 'e1.1.r1', token: 'tok1', commands: [] }));
  await h.flushMicrotasks();
  h.fire(h.document.getElementById('ucmdbadge'), 'click');
  h.fire(h.composer.querySelector('.ucmd-add-btn'), 'click');
  const ta = h.composer.querySelector('.ucmd-agent-ta');
  const err = h.composer.querySelector('.ucmd-agent-box .ucmd-form-err');
  h.fire(h.composer.querySelector('.ucmd-btn-primary[data-act="send"]'), 'click');
  assert.equal(h.posts.length, 0, 'empty request is not sent');
  assert.equal(err.hidden, false);
  assert.equal(err.textContent, EN['js.ucmd.agent.err']);

  h.fire(h.composer.querySelector('.ucmd-qchip'), 'click');
  assert.equal(ta.value, EN['js.ucmd.agent.chip.1.req'], 'chip fills the request');
  ta.value = 'run <go test> & report';
  const ev = h.fire(ta, 'keydown', { key: 'Enter', shiftKey: false });
  assert.equal(ev.defaultPrevented, true);
  assert.equal(h.posts.length, 1);
  assert.equal(h.posts[0].route, 'message');
  const text = h.posts[0].body.text;
  assert.ok(text.startsWith('<ws:ucmd-add scope="worktree" tool="session.register_user_command">\n  <request>run &lt;go test&gt; &amp; report</request>\n  <mcp-guidance>\n'), text);
  assert.ok(text.endsWith('\n  </mcp-guidance>\n</ws:ucmd-add>'), text);
  for (const needle of ['session.register_user_command', 'session_key', 'id:', 'label:', 'line:', 'description:', 'prompt:', 'cwd:', 'agy', 'call(tool: "session.register_user_command"', 'per worktree']) {
    assert.ok(text.includes(needle), 'guidance mentions ' + needle);
  }
  assert.deepEqual(h.oks, [EN['js.ucmd.agent.sent']]);
  assert.equal(h.composer.querySelector('.ucmd-pop').hidden, true, 'popover closes after sending');
});

test('Shift+Enter keeps a newline in the agent request and does not send', async () => {
  const h = makeUcmdHarness(() => jsonRes({ rev: 'e1.1.r1', token: 'tok1', commands: [] }));
  await h.flushMicrotasks();
  h.fire(h.document.getElementById('ucmdbadge'), 'click');
  h.fire(h.composer.querySelector('.ucmd-add-btn'), 'click');
  const ta = h.composer.querySelector('.ucmd-agent-ta');
  ta.value = 'x';
  const ev = h.fire(ta, 'keydown', { key: 'Enter', shiftKey: true });
  assert.equal(ev.defaultPrevented, false);
  assert.equal(h.posts.length, 0);
});

test('Ask with persist: a session swap while the message post is in flight neither touches the next session nor sends the write-back to it', async () => {
  const reqs = [];
  const A = { id: 'build', source: 'user', label: 'Build', line: 'make all', prompt: '', cwd: '', revision: 4 };
  const B = { id: 'other', source: 'user', label: 'Other', line: 'echo b', prompt: '', cwd: '', revision: 1 };
  const h = makeUcmdHarness((url, opts) => {
    const method = opts.method || 'GET';
    reqs.push({ url, method, body: opts.body ? JSON.parse(opts.body) : null });
    if (method === 'GET') return jsonRes({ rev: 'e1.1.r1', token: 'tok1', commands: url.includes('/s/sess2/') ? [B] : [A] });
    if (method === 'PUT') return jsonRes({ rev: 'e1.2.r1', token: 'tok1', commands: [Object.assign({}, A, { line: 'make all -j8', revision: 5 })] });
    return jsonRes({}, 404);
  });
  await h.flushMicrotasks();
  h.fire(h.document.getElementById('ucmdbadge'), 'click');

  // The message post stays open until the test settles it.
  let settle = null;
  h.ctx.post = (route, body, done) => { h.posts.push({ route, body }); settle = done; };
  h.ctx.ucmdAsk(A, { act: 'ask', mode: 'inst', line: 'make all -j8', prompt: '', text: 'ask text', persist: { line: 'make all -j8' }, sig: 's' });
  assert.equal(h.posts.length, 1, 'the ask went out in session A');

  // The swap, as resetSessionCommands + bindSession leave the page: next session's
  // generation and id, an open popover on its own list.
  const warnsBefore = h.warns.length, oksBefore = h.oks.length;
  vm.runInContext('ucmdGen++; ucmdClosePopover(false); ucmdBusy = Object.create(null); ucmdList = []; rid = "sess2";', h.ctx);
  h.ctx.ucmdFetch();
  await h.flushMicrotasks();
  h.fire(h.document.getElementById('ucmdbadge'), 'click');
  const pop = h.composer.querySelector('.ucmd-pop');
  assert.equal(pop.hidden, false, "session B's popover is open");
  assert.ok(h.composer.querySelector('.ucmd-card[data-ucmd-key="user:other"]'), "B's own list is shown");

  settle(true, { ok: true });
  await h.flushMicrotasks();
  await h.flushMicrotasks();

  const puts = reqs.filter(r => r.method === 'PUT');
  assert.equal(puts.length, 1, 'the write-back still goes out once');
  assert.ok(puts[0].url.startsWith('/s/sess1/'), 'the write-back targets session A: ' + puts[0].url);
  assert.equal(reqs.some(r => r.method === 'PUT' && r.url.includes('/s/sess2/')), false, 'nothing is written to session B');
  assert.equal(pop.hidden, false, "A's late answer does not close B's popover");
  assert.equal(h.oks.length, oksBefore, "no 'sent' toast lands in session B");
  assert.equal(h.warns.length, warnsBefore, 'no warning lands in session B');
  assert.ok(h.composer.querySelector('.ucmd-card[data-ucmd-key="user:other"]'), "B's list is not replaced by A's PUT answer");
  assert.equal(h.composer.querySelector('.ucmd-card[data-ucmd-key="user:build"]'), null, "A's command never appears in B's list");
});
