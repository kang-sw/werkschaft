// Extracted window.WsUcmdCard renderer, .cq CSS scope contract, and popover
// Run/Ask/Edit/Instance Mode (+ ucmdInstFollow) regression fixtures.
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');
const { EN, jsonRes, makeUcmdHarness } = require('./usercmd-harness.cjs');

// Minimal standalone fake DOM with ZERO #composer, rid, wsT, or ucmd globals.
function makeStandaloneCardEnv() {
  const window = new EventTarget();
  const document = new EventTarget();

  function makeClassList(initial = '') {
    const set = new Set(String(initial).split(/\s+/).filter(Boolean));
    return {
      add(...xs) { xs.forEach(x => x && set.add(x)); },
      remove(...xs) { xs.forEach(x => set.delete(x)); },
      toggle(x, on) {
        const next = on === undefined ? !set.has(x) : !!on;
        if (next) set.add(x); else set.delete(x);
        return next;
      },
      contains(x) { return set.has(x); },
      toString() { return [...set].join(' '); }
    };
  }

  function makeTextNode(text) {
    return { nodeType: 3, parentNode: null, textContent: String(text ?? '') };
  }

  function matchSimple(el, sel) {
    if (!el || el.nodeType !== 1) return false;
    sel = sel.trim();
    if (!sel) return false;
    const attrMatches = [...sel.matchAll(/\[([^\]=]+)(?:="([^"]*)")?\]/g)];
    for (const m of attrMatches) {
      const k = m[1], v = m[2];
      if (!el.hasAttribute(k)) return false;
      if (v !== undefined && el.getAttribute(k) !== v) return false;
    }
    const stripped = sel.replace(/\[[^\]]+\]/g, '');
    const parts = stripped.split(/(?=[.#])/).filter(Boolean);
    for (const p of parts) {
      if (p.startsWith('.')) { if (!el.classList.contains(p.slice(1))) return false; }
      else if (p.startsWith('#')) { if (el.id !== p.slice(1)) return false; }
      else if (el.tagName.toLowerCase() !== p.toLowerCase()) return false;
    }
    return true;
  }

  function makeEl(tag) {
    const attrs = {};
    let text = '';
    const childNodes = [];
    const el = Object.assign(new EventTarget(), {
      nodeType: 1,
      tagName: tag.toUpperCase(),
      id: '',
      type: '',
      title: '',
      disabled: false,
      hidden: false,
      tabIndex: 0,
      parentNode: null,
      childNodes,
      classList: makeClassList(''),
      setAttribute(k, v) { attrs[k] = String(v); if (k === 'id') this.id = String(v); },
      getAttribute(k) { return k in attrs ? attrs[k] : null; },
      removeAttribute(k) { delete attrs[k]; },
      hasAttribute(k) { return k in attrs; },
      appendChild(child) {
        if (child.parentNode) child.parentNode.removeChild(child);
        child.parentNode = this;
        childNodes.push(child);
        return child;
      },
      insertBefore(child, ref) {
        if (!ref) return this.appendChild(child);
        if (child.parentNode) child.parentNode.removeChild(child);
        const idx = childNodes.indexOf(ref);
        if (idx < 0) return this.appendChild(child);
        child.parentNode = this;
        childNodes.splice(idx, 0, child);
        return child;
      },
      removeChild(child) {
        const idx = childNodes.indexOf(child);
        if (idx >= 0) { childNodes.splice(idx, 1); child.parentNode = null; }
        return child;
      },
      replaceChildren(...nodes) {
        while (childNodes.length) { const c = childNodes.pop(); c.parentNode = null; }
        text = '';
        for (const n of nodes) this.appendChild(n);
      },
      querySelectorAll(sel) {
        const out = [];
        const walk = node => {
          for (const c of node.childNodes || []) {
            if (c.nodeType === 1) {
              if (matchSimple(c, sel)) out.push(c);
              walk(c);
            }
          }
        };
        walk(this);
        return out;
      },
      querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
    });
    Object.defineProperties(el, {
      children: {
        get() { return childNodes.filter(c => c.nodeType === 1); }
      },
      className: {
        get() { return this.classList.toString(); },
        set(v) { this.classList = makeClassList(v || ''); }
      },
      nextSibling: {
        get() {
          if (!this.parentNode) return null;
          const siblings = this.parentNode.childNodes;
          const i = siblings.indexOf(this);
          return i >= 0 ? (siblings[i + 1] || null) : null;
        }
      },
      textContent: {
        get() { return childNodes.length ? childNodes.map(c => c.textContent).join('') : text; },
        set(v) {
          while (childNodes.length) { const c = childNodes.pop(); c.parentNode = null; }
          text = String(v ?? '');
        }
      }
    });
    return el;
  }

  document.createElement = tag => makeEl(tag);
  document.createElementNS = (_ns, tag) => makeEl(tag);
  document.createTextNode = t => makeTextNode(t);

  const ctx = vm.createContext({
    window,
    document,
    Object,
    Array,
    String,
    Number,
    Boolean,
    RegExp,
    Error
  });
  vm.runInContext(readAssetSource('wsdashboard', 'dashboard-composer-ucmd-card.js'), ctx);

  function fire(target, type, props = {}) {
    const ev = Object.assign(new Event(type, { bubbles: true, cancelable: true }), props);
    Object.defineProperty(ev, 'target', { value: target, configurable: true });
    let cur = target;
    let stopped = false;
    const origStop = ev.stopPropagation.bind(ev);
    ev.stopPropagation = () => { stopped = true; origStop(); };
    while (cur && !stopped) {
      cur.dispatchEvent(ev);
      cur = cur.parentNode;
    }
    return ev;
  }

  return { window, document, WsUcmdCard: window.WsUcmdCard, fire };
}

test('WsUcmdCard runs completely standalone with zero #composer, rid, wsT, or registry globals', () => {
  const { WsUcmdCard, fire } = makeStandaloneCardEnv();
  assert.ok(WsUcmdCard, 'window.WsUcmdCard is exported');
  assert.equal(typeof WsUcmdCard.renderCard, 'function');
  assert.equal(typeof WsUcmdCard.updateCard, 'function');
  assert.equal(typeof WsUcmdCard.renderList, 'function');

  const activations = [];
  const actionCalls = [];
  const card = WsUcmdCard.renderCard({
    key: 'topic:ctrl-k',
    id: 'ctrl-k',
    source: 'user',
    badge: 'Topic',
    title: 'Ctrl+K Central Modal',
    sub: 'Option A+ unified popup',
    status: 'active',
    tone: 'ok',
    keys: 'Ctrl K',
    bodyTabIndex: -1,
    actions: [
      { id: 'go', className: 'go', icon: 'go', tabIndex: -1, title: 'Open (Enter)', ariaLabel: 'Open (Enter)' }
    ]
  }, {
    onActivate: (item) => activations.push(item.key),
    onAction: (actId, item) => actionCalls.push([actId, item.key])
  });

  assert.equal(card.el.className, 'uc-item ucmd-card');
  assert.equal(card.el.getAttribute('role'), 'listitem');
  assert.equal(card.el.getAttribute('data-ucmd-key'), 'topic:ctrl-k');
  assert.equal(card.el.getAttribute('data-ucmd'), 'ctrl-k');
  assert.equal(card.el.getAttribute('data-source'), 'user');
  assert.deepEqual(card.el.children.map(c => c.className), ['uc-row']);
  assert.deepEqual(card.row.children.map(c => c.className), ['uc-body', 'ucmd-acts']);
  assert.equal(card.body.getAttribute('role'), 'button');
  assert.equal(card.body.getAttribute('tabindex'), '-1');
  assert.equal(card.srcEl.className, 'ucmd-src user');
  assert.equal(card.srcEl.textContent, 'Topic');
  assert.equal(card.titleEl.textContent, 'Ctrl+K Central Modal');
  assert.equal(card.subEl.className, 'uc-sub');
  assert.equal(card.subEl.textContent, 'Option A+ unified popup');
  assert.equal(card.cwdEl.className, 'ucmd-cwd ok');
  assert.equal(card.cwdEl.textContent, 'active');
  assert.equal(card.keysEl.tagName, 'KBD');
  assert.equal(card.keysEl.textContent, 'Ctrl K');
  assert.ok(card.chev.querySelector('svg'), 'default chevron SVG built standalone');
  assert.ok(card.buttons.go.querySelector('svg'), 'default go SVG built standalone');
  assert.equal(card.buttons.go.className, 'ucmd-ibtn go');

  // Body click, Enter, and Space activate; IME composing or other keys do not.
  fire(card.body, 'click');
  const enterEv = fire(card.body, 'keydown', { key: 'Enter' });
  assert.equal(enterEv.defaultPrevented, true);
  const spaceEv = fire(card.body, 'keydown', { key: ' ' });
  assert.equal(spaceEv.defaultPrevented, true);
  const imeEv = fire(card.body, 'keydown', { key: 'Enter', isComposing: true });
  assert.equal(imeEv.defaultPrevented, false);
  fire(card.body, 'keydown', { key: 'ArrowDown' });
  assert.deepEqual(activations, ['topic:ctrl-k', 'topic:ctrl-k', 'topic:ctrl-k']);

  // Action button invokes onAction and stops propagation to ancestors.
  let bubbled = 0;
  card.el.addEventListener('click', () => bubbled++);
  fire(card.buttons.go, 'click');
  assert.deepEqual(actionCalls, [['go', 'topic:ctrl-k']]);
  assert.equal(bubbled, 0, 'action button click stops propagation by default');

  // Disabled action button ignores clicks.
  card.update({
    key: 'topic:ctrl-k',
    id: 'ctrl-k',
    source: 'user',
    badge: 'Topic',
    title: 'Updated Title',
    actions: [{ id: 'go', className: 'go', icon: 'go', disabled: true }]
  });
  fire(card.buttons.go, 'click');
  assert.equal(actionCalls.length, 1, 'disabled button does not fire');
  fire(card.body, 'click');
  assert.equal(activations.length, 4);
});

test('WsUcmdCard highlights matches with safe <mark> DOM nodes (no HTML injection) and clears cleanly', () => {
  const { WsUcmdCard } = makeStandaloneCardEnv();
  const raw = '<img src=x onerror=alert(1)> Ctrl+K modal search';
  const card = WsUcmdCard.renderCard({
    badge: 'File',
    title: raw,
    sub: 'match modal and <b>safe</b> text'
  }, { query: 'modal img' });

  assert.equal(card.titleEl.textContent, raw, 'textContent preserves exact characters');
  assert.equal(card.titleEl.querySelectorAll('img').length, 0, 'no HTML tags parsed from input');
  assert.deepEqual(card.titleEl.querySelectorAll('mark').map(m => m.textContent), ['img', 'modal']);
  assert.equal(card.subEl.querySelectorAll('b').length, 0, 'subtitle HTML is never parsed');
  assert.deepEqual(card.subEl.querySelectorAll('mark').map(m => m.textContent), ['modal']);

  // Clearing query removes <mark> nodes and restores plain text.
  WsUcmdCard.updateCard(card, { badge: 'File', title: raw, sub: 'plain subtitle' }, { query: '' });
  assert.equal(card.titleEl.querySelectorAll('mark').length, 0);
  assert.equal(card.titleEl.textContent, raw);
  assert.equal(card.subEl.querySelectorAll('mark').length, 0);
  assert.equal(card.subEl.textContent, 'plain subtitle');
});

test('WsUcmdCard.renderList renders .ucmd-list, supports selection, hover, and keyed in-place patching', () => {
  const { WsUcmdCard, document, fire } = makeStandaloneCardEnv();
  const hovered = [];
  const activated = [];
  const items = [
    { key: 'a', badge: 'Topic', badgeTone: 'user', title: 'Alpha', status: 'open', tone: 'warn' },
    { key: 'b', badge: 'Conv', badgeTone: 'agent', title: 'Beta', sub: 'snippet' },
    { key: 'c', badge: 'File', badgeTone: 'user', title: 'Gamma' }
  ];

  // 1) Array-first signature creates a new .ucmd-list[role="list"].
  const list = WsUcmdCard.renderList(items, {
    ariaLabel: 'Search results',
    selectedIndex: 0,
    actions: [{ id: 'go', className: 'go', icon: 'go' }],
    onHover: (item) => hovered.push(item.key),
    onActivate: (item) => activated.push(item.key)
  });

  assert.equal(list.el.className, 'ucmd-list');
  assert.equal(list.el.getAttribute('role'), 'list');
  assert.equal(list.el.getAttribute('aria-label'), 'Search results');
  assert.equal(list.cards.length, 3);
  assert.equal(list.cards[0].el.getAttribute('data-i'), '0');
  assert.equal(list.cards[0].el.classList.contains('is-sel'), true);
  assert.equal(list.cards[1].el.classList.contains('is-sel'), false);

  const picked = list.setSelected(2);
  assert.equal(picked, list.cards[2]);
  assert.equal(list.cards[0].el.classList.contains('is-sel'), false);
  assert.equal(list.cards[2].el.classList.contains('is-sel'), true);
  assert.equal(list.setSelected('b'), list.cards[1]);
  assert.equal(list.cards[1].el.classList.contains('is-sel'), true);

  fire(list.cards[1].el, 'mousemove');
  fire(list.cards[1].body, 'click');
  assert.deepEqual(hovered, ['b']);
  assert.deepEqual(activated, ['b']);

  // 2) Container-first signature with patchByKey reuses card and button nodes across reorder/update/remove.
  const host = document.createElement('div');
  const first = WsUcmdCard.renderList(host, items, {
    patchByKey: true,
    actions: [{ id: 'go', className: 'go', icon: 'go' }]
  });
  const betaEl = first.byKey.b.el;
  const betaBtn = first.byKey.b.buttons.go;

  const second = WsUcmdCard.renderList(host, [
    { key: 'b', badge: 'Conv', badgeTone: 'agent', title: 'Beta Renamed', sub: 'updated' },
    { key: 'd', badge: 'Audit', badgeTone: 'agent', title: 'Delta' }
  ], {
    patchByKey: true,
    actions: [{ id: 'go', className: 'go', icon: 'go' }]
  });

  assert.equal(host.children.length, 2);
  assert.equal(host.children[0], betaEl, 'existing keyed card DOM node is reused in place');
  assert.equal(second.byKey.b.buttons.go, betaBtn, 'existing action button DOM node is preserved');
  assert.equal(second.byKey.b.titleEl.textContent, 'Beta Renamed');
  assert.equal(second.byKey.a, undefined, 'removed key is dropped');
  assert.equal(second.byKey.d.titleEl.textContent, 'Delta');

  // Empty list with hideWhenEmpty hides the container.
  WsUcmdCard.renderList(host, [], { patchByKey: true, hideWhenEmpty: true });
  assert.equal(host.hidden, true);
  assert.equal(host.children.length, 0);
});

test('Popover ucmdBuildCard/ucmdUpdateCard delegate through WsUcmdCard and preserve Run, Ask, Edit, and Instance Mode ucmdInstFollow', async () => {
  const reqs = [];
  const base = [
    { id: 'test', source: 'user', label: 'Pkg Tests', description: 'Run unit tests', line: 'go test ./...', prompt: 'Summarize failures', cwd: 'pkg', revision: 1 }
  ];
  const h = makeUcmdHarness((url, opts) => {
    const method = opts.method || 'GET';
    const body = opts.body ? JSON.parse(opts.body) : null;
    reqs.push({ url, method, body });
    if (method === 'GET') return jsonRes({ rev: 'e1.1.r1', token: 'tok1', commands: base });
    if (url.endsWith('/run')) return jsonRes({ id: body.submission_id, command: body.line || 'go test ./...', exec_id: 'ex1', token: 'tok1', persisted: !!body.persist });
    if (method === 'PUT') return jsonRes({ rev: 'e1.2.r1', token: 'tok1', commands: [Object.assign({}, base[0], body, { revision: 2 })] });
    return jsonRes({}, 404);
  });

  // Spy on window.WsUcmdCard to prove popover uses the exact extracted renderer.
  let renderCalls = 0, updateCalls = 0;
  const origRender = h.window.WsUcmdCard.renderCard;
  const origUpdate = h.window.WsUcmdCard.updateCard;
  h.window.WsUcmdCard.renderCard = function (...args) { renderCalls++; return origRender.apply(this, args); };
  h.window.WsUcmdCard.updateCard = function (...args) { updateCalls++; return origUpdate.apply(this, args); };

  await h.flushMicrotasks();
  h.fire(h.document.getElementById('ucmdbadge'), 'click');

  assert.equal(renderCalls, 1, 'ucmdBuildCard delegated row creation to WsUcmdCard.renderCard');
  assert.ok(updateCalls >= 1, 'ucmdUpdateCard delegated row patching to WsUcmdCard.updateCard');

  const card = h.composer.querySelector('.ucmd-card[data-ucmd-key="user:test"]');
  const runBtn = card.querySelector('.ucmd-ibtn-run');
  const askBtn = card.querySelector('.ucmd-ibtn-ask');
  const moreBtn = card.querySelector('.ucmd-ibtn-more');
  const body = card.querySelector('.uc-body');

  // 1) Instance Mode + ucmdInstFollow: edit ONLY line; untouched prompt still follows template update, edited line stays pinned.
  h.fire(body, 'click');
  const lineTa = card.querySelector('.uc-drawer[data-kind="inst"] textarea[data-f="line"]');
  const promptTa = card.querySelector('.uc-drawer[data-kind="inst"] textarea[data-f="prompt"]');
  lineTa.value = 'go test -race ./...';
  h.fire(lineTa, 'input');

  const updatedFromServer = Object.assign({}, base[0], {
    line: 'go test -count=1 ./...',
    prompt: 'Highlight root causes',
    revision: 2
  });
  h.ctx.ucmdApply({ rev: 'e1.2.r1', token: 'tok1', commands: [updatedFromServer] }, false);
  assert.equal(h.composer.querySelector('.ucmd-card[data-ucmd-key="user:test"]'), card, 'card DOM node patched in place');
  assert.equal(lineTa.value, 'go test -race ./...', 'ucmdInstFollow preserves user-edited line');
  assert.equal(promptTa.value, 'Highlight root causes', 'ucmdInstFollow updates untouched prompt to new template');

  // 2) Run in Instance Mode sends edited line override.
  h.holdConfirm(runBtn, 1000);
  await h.flushMicrotasks();
  const runReq = reqs.find(r => r.url.endsWith('/run'));
  assert.ok(runReq, 'Instance Mode Run dispatched');
  assert.equal(runReq.body.line, 'go test -race ./...');
  assert.equal(runReq.body.revision, 2);

  // 3) Ask in Instance Mode sends edited line + followed template prompt without touching #composer draft.
  h.advance(700);
  h.holdConfirm(askBtn, 1000);
  await h.flushMicrotasks();
  assert.equal(h.posts.length, 1);
  assert.ok(h.posts[0].body.text.includes('edited="true"'));
  assert.ok(h.posts[0].body.text.includes('<cmd cwd="pkg">go test -race ./...</cmd>'));
  assert.ok(h.posts[0].body.text.includes('<prompt>Highlight root causes</prompt>'));
  assert.equal(h.ctext.value, 'unsent composer draft');

  // 4) Permanent Edit drawer saves via PUT and updates row title in place.
  h.advance(700);
  h.fire(h.document.getElementById('ucmdbadge'), 'click');
  h.fire(moreBtn, 'click');
  const labelIn = card.querySelector('.uc-drawer[data-kind="edit"] input[data-f="label"]');
  labelIn.value = 'Race Tests';
  h.fire(labelIn, 'input');
  assert.equal(moreBtn.classList.contains('has-dirty'), true);
  h.fire(card.querySelector('[data-act="save"]'), 'click');
  await h.flushMicrotasks();
  const putReq = reqs.find(r => r.method === 'PUT');
  assert.ok(putReq, 'Permanent Edit Save dispatched PUT');
  assert.equal(putReq.body.label, 'Race Tests');
  assert.equal(card.querySelector('.uc-title').textContent, 'Race Tests');
  assert.equal(moreBtn.classList.contains('has-dirty'), false);
  assert.equal(renderCalls, 1, 'no card DOM recreation across Instance Mode, Run, Ask, and Edit');
});

test('dashboard-composer-ucmd.css scopes theme variables and hover-revealed actions cleanly for .cq without regressing popover', () => {
  const cssPath = path.resolve(__dirname, '../assets/dashboard-composer-ucmd.css');
  const css = fs.readFileSync(cssPath, 'utf8');

  // All 3 theme token blocks include .cq alongside .composer and .convo-shell > .cbadges.
  assert.match(css, /(?:^|\n)\.composer,\s*\.convo-shell > \.cbadges,\s*\.cq\s*\{/);
  assert.match(css, /:root:not\(\[data-theme="light"\]\)\s*:is\(\.composer,\s*\.convo-shell > \.cbadges,\s*\.cq\)\s*\{/);
  assert.match(css, /:root\[data-theme="dark"\]\s*:is\(\.composer,\s*\.convo-shell > \.cbadges,\s*\.cq\)\s*\{/);

  // Search-row styles exist and remain borderless with zero :has().
  assert.equal(/:has\(/.test(css), false, 'no :has() selector');
  assert.match(css, /\.uc-item\.is-sel\s*\{[^}]*color-mix\(in srgb,\s*var\(--wb-primary\) 12%,\s*var\(--wb-card\)\)/);
  assert.match(css, /\.uc-item mark\s*\{[^}]*var\(--wb-warn\)/);
  assert.match(css, /\.uc-sub\s*\{[^}]*text-overflow:\s*ellipsis/);
  assert.match(css, /\.ucmd-cwd\.ok\s*\{[^}]*var\(--wb-ok\)/);
  assert.match(css, /\.ucmd-cwd\.warn\s*\{[^}]*var\(--wb-warn\)/);
  assert.match(css, /\.ucmd-cwd\.primary\s*\{[^}]*var\(--ucmd-primary-ink\)/);
  assert.match(css, /\.ucmd-ibtn\.go\s*\{[^}]*--a:\s*var\(--wb-primary\)/);

  // Action opacity hiding is strictly scoped to .cq, never global .uc-item.
  assert.match(css, /\.cq\s+\.uc-item\s+\.ucmd-ibtn\s*\{\s*opacity:\s*0;\s*\}/);
  assert.equal(/(?:^|\n)\.uc-item\s+\.ucmd-ibtn\s*\{\s*opacity:\s*0/.test(css), false, 'popover buttons stay visible at rest');
  assert.match(css, /\.cq\s+\.uc-item\.is-sel\s+\.ucmd-ibtn,\s*\.cq\s+\.uc-item:hover\s+\.ucmd-ibtn,\s*\.cq\s+\.uc-item:focus-within\s+\.ucmd-ibtn\s*\{\s*opacity:\s*1;\s*\}/);
});
