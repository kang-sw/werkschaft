'use strict';

// Focused unit tests for Settings workflow.mode across all 4 scopes (global,
// repo proposal, project, session) + builtin read-only, Home plain-folder
// fallback context without worktree id, snapshot refresh on write/reset while
// preserving unrelated drafts and user focus.
const { test } = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const { readAssetSource } = require('./asset-source.cjs');

const catalog = JSON.parse(readAssetSource('wsdashboard', 'dashboard-settings-catalog.json'));
const wfUiSource = readAssetSource('wsdashboard', 'workflow-mode-ui-classic.mjs');
const shellSource = readAssetSource('wsdashboard', 'shell.js');
const rowsSource = ['dashboard-settings-rows-controls.js', 'dashboard-settings-rows.js'].map(f => readAssetSource('wsdashboard', f)).join('\n;\n');
const tierMatrixSource = readAssetSource('wsdashboard', 'dashboard-settings-tier-matrix.js');
const searchSource = readAssetSource('wsdashboard', 'dashboard-settings-search.js');
const navSource = readAssetSource('wsdashboard', 'dashboard-settings-nav.js');
const jsSource = readAssetSource('wsdashboard', 'dashboard-settings.js');

const MODES = [
  { id: 'vanilla', display_order: 1, title_key: 'js.workflow.mode.vanilla.title', summary_key: 'js.workflow.mode.vanilla.summary', badge_key: 'js.workflow.mode.vanilla.badge', hidden_tutorial_chapters: ['worktree', 'review-gates'], non_sw_onboarding_copy: true },
  { id: 'wsflow', display_order: 2, title_key: 'js.workflow.mode.wsflow.title', summary_key: 'js.workflow.mode.wsflow.summary', badge_key: 'js.workflow.mode.wsflow.badge', hidden_tutorial_chapters: [], non_sw_onboarding_copy: false }
];

const LABELS = {
  'js.workflow.mode.wsflow.title': 'wsflow',
  'js.workflow.mode.vanilla.title': 'vanilla',
  'js.workflow.mode.fallback': 'Plain folder · vanilla',
  'js.workflow.mode.fallback_hint': 'This workspace is not a Git repository, so vanilla workflow mode is active automatically. Git repositories still use wsflow.',
  'js.settings.workflow_mode.effective': 'Effective · {0}',
  'js.settings.workflow_mode.configured': 'Configured ({0}) · {1}',
  'js.settings.scope.builtin': 'Built-in',
  'js.settings.scope.global': 'Global',
  'js.settings.scope.repo': 'Repo',
  'js.settings.scope.project': 'Project',
  'js.settings.scope.session': 'Session'
};

function makeEl(tag, doc) {
  const el = {
    tagName: tag.toUpperCase(),
    ownerDocument: doc,
    className: '',
    dataset: {},
    attrs: {},
    children: [],
    listeners: {},
    style: {},
    disabled: false,
    hidden: false,
    value: '',
    // Connected once attached, so production code that appends a detached node
    // (the settings layer drawer) does so here too.
    get isConnected() { return el.parentNode !== null || el.tagName === 'BODY'; },
    set isConnected(_) {},
    parentNode: null,
    classList: {
      add(...cls) {
        const cur = new Set(el.className.split(/\s+/).filter(Boolean));
        cls.forEach(c => cur.add(c));
        el.className = [...cur].join(' ');
      },
      remove(...cls) {
        const cur = new Set(el.className.split(/\s+/).filter(Boolean));
        cls.forEach(c => cur.delete(c));
        el.className = [...cur].join(' ');
      },
      toggle(c, force) {
        const has = this.contains(c);
        const want = force === undefined ? !has : !!force;
        if (want) this.add(c); else this.remove(c);
        return want;
      },
      contains(c) { return el.className.split(/\s+/).filter(Boolean).includes(c); }
    },
    setAttribute(k, v) {
      el.attrs[k] = String(v);
      if (k.startsWith('data-')) {
        const camel = k.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase());
        el.dataset[camel] = String(v);
      }
    },
    getAttribute(k) {
      if (Object.prototype.hasOwnProperty.call(el.attrs, k)) return el.attrs[k];
      if (k.startsWith('data-')) {
        const camel = k.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase());
        if (Object.prototype.hasOwnProperty.call(el.dataset, camel)) return el.dataset[camel];
      }
      return null;
    },
    removeAttribute(k) { delete el.attrs[k]; },
    hasAttribute(k) { return el.getAttribute(k) !== null; },
    append(...nodes) {
      for (const child of nodes) {
        if (typeof child === 'string') {
          el.children.push({ tagName: '#TEXT', textContent: child, children: [], className: '', dataset: {}, attrs: {}, parentNode: el });
        } else if (child) {
          child.parentNode = el;
          el.children.push(child);
        }
      }
    },
    appendChild(child) { el.append(child); return child; },
    insertBefore(child, ref) {
      const idx = ref ? el.children.indexOf(ref) : -1;
      child.parentNode = el;
      if (idx >= 0) el.children.splice(idx, 0, child);
      else el.children.push(child);
      return child;
    },
    prepend(...nodes) {
      for (let i = nodes.length - 1; i >= 0; i--) {
        const child = nodes[i];
        if (child) { child.parentNode = el; el.children.unshift(child); }
      }
    },
    replaceChildren(...nodes) { el.children = []; el.append(...nodes); },
    replaceWith(next) {
      if (!el.parentNode) return;
      const idx = el.parentNode.children.indexOf(el);
      if (idx >= 0) {
        el.isConnected = false;
        next.parentNode = el.parentNode;
        next.isConnected = true;
        el.parentNode.children[idx] = next;
      }
    },
    remove() {
      if (!el.parentNode) return;
      const idx = el.parentNode.children.indexOf(el);
      if (idx >= 0) el.parentNode.children.splice(idx, 1);
      el.parentNode = null;
      el.isConnected = false;
    },
    focus() { doc.activeElement = el; },
    scrollIntoView() {},
    addEventListener(type, fn) { (el.listeners[type] ||= []).push(fn); },
    removeEventListener(type, fn) { el.listeners[type] = (el.listeners[type] || []).filter(f => f !== fn); },
    dispatchEvent(evt) {
      const event = Object.assign({ target: el, preventDefault() {}, stopPropagation() {} }, evt);
      let cur = el;
      while (cur) {
        for (const fn of cur.listeners[event.type] || []) fn(event);
        if (!event.bubbles) break;
        cur = cur.parentNode;
      }
      return true;
    },
    click() {
      if (el.disabled) return;
      el.dispatchEvent({ type: 'click', bubbles: true });
      if (el.tagName === 'BUTTON' && el.type === 'submit') {
        const form = el.closest('form');
        if (form) form.dispatchEvent({ type: 'submit', bubbles: true });
      }
    },
    contains(other) {
      return el === other || el.children.some(c => typeof c.contains === 'function' && c.contains(other));
    },
    matches(sel) {
      return sel.split(',').some(part => matchesSingle(el, part.trim()));
    },
    closest(sel) {
      let cur = el;
      while (cur) {
        if (cur.matches && cur.matches(sel)) return cur;
        cur = cur.parentNode;
      }
      return null;
    },
    querySelectorAll(sel) {
      const out = [];
      const parts = sel.split(',').map(s => s.trim()).filter(Boolean);
      const walk = node => {
        for (const child of node.children || []) {
          if (!child || !child.tagName || child.tagName === '#TEXT') continue;
          if (parts.some(p => matchesChain(child, p))) out.push(child);
          walk(child);
        }
      };
      walk(el);
      return out;
    },
    querySelector(sel) { return el.querySelectorAll(sel)[0] || null; }
  };
  Object.defineProperty(el, 'textContent', {
    get() { return el._text !== undefined ? el._text : el.children.map(c => c.textContent || '').join(''); },
    set(v) { el._text = String(v); el.children = []; }
  });
  return el;
}

function matchesSingle(node, sel) {
  if (!node || !node.tagName || node.tagName === '#TEXT') return false;
  const tagMatch = /^[a-z0-9_-]+/i.exec(sel);
  if (tagMatch && node.tagName.toLowerCase() !== tagMatch[0].toLowerCase()) return false;
  const rest = tagMatch ? sel.slice(tagMatch[0].length) : sel;
  const tokens = rest.match(/(\.[a-z0-9_-]+|\[[^[\]]+\])/gi) || [];
  return tokens.every(tok => {
    if (tok.startsWith('.')) return node.classList.contains(tok.slice(1));
    const m = /^\[([^=\]]+)(?:=['"]?([^'"\]]*)['"]?)?\]$/.exec(tok);
    if (!m) return false;
    const val = node.getAttribute(m[1]);
    return m[2] === undefined ? val !== null : val === m[2];
  });
}

function matchesChain(node, sel) {
  const parts = sel.split(/\s+/).filter(Boolean);
  if (!matchesSingle(node, parts[parts.length - 1])) return false;
  let cur = node.parentNode;
  for (let i = parts.length - 2; i >= 0; i--) {
    while (cur && !matchesSingle(cur, parts[i])) cur = cur.parentNode;
    if (!cur) return false;
    cur = cur.parentNode;
  }
  return true;
}

function makeEntry(key, value, opts = {}) {
  const sourceScope = opts.sourceScope || 'builtin';
  const selectedScope = opts.selectedScope || '';
  const selectedVal = opts.selectedVal !== undefined ? opts.selectedVal : value;
  const scopes = ['builtin', 'synced', 'global', 'repo', 'project', 'session'];
  return {
    key,
    type: 'string',
    enum: opts.enum || (key === 'workflow.mode' ? ['wsflow', 'vanilla'] : undefined),
    default: opts.defaultVal !== undefined ? opts.defaultVal : (key === 'workflow.mode' ? 'wsflow' : ''),
    value,
    source_scope: sourceScope,
    source_bucket: '',
    selectors: {},
    editable: opts.editable !== undefined ? opts.editable : true,
    disabled_reason: opts.disabledReason || '',
    layers: scopes.map(sc => ({
      scope: sc,
      status: 'ok',
      evaluated: true,
      present: sc === 'builtin' || sc === selectedScope,
      value: sc === 'builtin' ? (key === 'workflow.mode' ? 'wsflow' : '') : (sc === selectedScope ? selectedVal : undefined),
      selected: sc === selectedScope ? selectedVal : undefined
    }))
  };
}

function buildParentRail(workspaces) {
  const pdoc = {
    body: null,
    listeners: {},
    addEventListener(type, fn) { (pdoc.listeners[type] ||= []).push(fn); },
    removeEventListener(type, fn) { pdoc.listeners[type] = (pdoc.listeners[type] || []).filter(f => f !== fn); },
    createElement(tag) { return makeEl(tag, pdoc); },
    querySelector(sel) { return pdoc.body.querySelector(sel); },
    querySelectorAll(sel) { return pdoc.body.querySelectorAll(sel); }
  };
  pdoc.body = makeEl('body', pdoc);
  const rail = pdoc.body.appendChild(makeEl('div', pdoc));
  rail.className = 'rail';
  for (const w of workspaces) {
    const ws = rail.appendChild(makeEl('div', pdoc));
    ws.className = 'rws';
    const bar = ws.appendChild(makeEl('div', pdoc));
    bar.className = 'wsbar';
    const nm = bar.appendChild(makeEl('span', pdoc));
    nm.className = 'nm';
    nm.textContent = w.name;
    const gear = bar.appendChild(makeEl('button', pdoc));
    gear.className = 'r-config-gear';
    gear.setAttribute('data-scope-entry', 'project');
    gear.setAttribute('data-settings-target', w.target);
    if (w.worktree || w.session) {
      const rwt = ws.appendChild(makeEl('div', pdoc));
      rwt.className = 'rwt';
      if (w.worktree) {
        const rg = rwt.appendChild(makeEl('button', pdoc));
        rg.setAttribute('data-scope-entry', 'repo');
        rg.setAttribute('data-settings-target', w.worktree);
      }
      if (w.session) {
        const rs = rwt.appendChild(makeEl('div', pdoc));
        rs.className = w.active ? 'rs cur' : 'rs';
        const sg = rs.appendChild(makeEl('button', pdoc));
        sg.setAttribute('data-scope-entry', 'session');
        sg.setAttribute('data-settings-target', w.session);
        if (w.worktree) sg.setAttribute('data-settings-worktree', w.worktree);
      }
    }
  }
  return pdoc;
}

async function flushMicrotasks() {
  for (let i = 0; i < 32; i++) await Promise.resolve();
}

function mountSettings(opts) {
  const requests = [];
  const pdoc = buildParentRail(opts.workspaces || []);
  const doc = {
    title: 'Settings',
    activeElement: null,
    documentElement: null,
    body: null,
    listeners: {},
    createElement(tag) { return makeEl(tag, doc); },
    createElementNS(_, tag) { return makeEl(tag, doc); },
    addEventListener(type, fn) { (doc.listeners[type] ||= []).push(fn); },
    removeEventListener(type, fn) { doc.listeners[type] = (doc.listeners[type] || []).filter(f => f !== fn); },
    querySelector(sel) { return doc.body.querySelector(sel); },
    querySelectorAll(sel) { return doc.body.querySelectorAll(sel); }
  };
  doc.documentElement = makeEl('html', doc);
  doc.body = makeEl('body', doc);
  doc.activeElement = doc.body;

  const view = doc.body.appendChild(makeEl('div', doc));
  view.setAttribute('data-settings-view', '1');
  const shd = view.appendChild(makeEl('div', doc));
  shd.className = 'shd';
  const targetDisp = shd.appendChild(makeEl('div', doc));
  targetDisp.setAttribute('data-settings-target-display', '1');
  targetDisp.append(makeEl('span', doc), makeEl('code', doc));
  const prec = shd.appendChild(makeEl('div', doc));
  prec.setAttribute('data-settings-precedence', '1');
  const filterBar = shd.appendChild(makeEl('div', doc));
  filterBar.className = 'filter-bar';
  const search = filterBar.appendChild(makeEl('input', doc));
  search.setAttribute('data-settings-search', '1');
  const filters = filterBar.appendChild(makeEl('div', doc));
  filters.setAttribute('data-settings-filters', '1');
  const count = shd.appendChild(makeEl('span', doc));
  count.setAttribute('data-settings-count', '1');
  const nav = view.appendChild(makeEl('nav', doc));
  nav.setAttribute('data-settings-sections', '1');
  const content = view.appendChild(makeEl('div', doc));
  content.setAttribute('data-settings-content', '1');
  const proposal = view.appendChild(makeEl('div', doc));
  proposal.setAttribute('data-settings-proposal', '1');

  const loc = new URL(opts.url || 'http://127.0.0.1:7777/settings?section=workflow&frame=1&modal=1');
  const ctx = {
    document: doc,
    location: {
      href: loc.href,
      origin: loc.origin,
      pathname: loc.pathname,
      search: loc.search,
      hash: loc.hash,
      replace() {}
    },
    history: { state: null, replaceState() {} },
    URL,
    URLSearchParams,
    Event: class Event { constructor(type, init) { this.type = type; this.bubbles = !!(init && init.bubbles); } },
    Element: Object,
    WsSettingsCatalog: catalog,
    WsSettingsExtension: opts.extension || {},
    wsT(key, ...args) {
      let s = (opts.labels && opts.labels[key]) || LABELS[key] || key;
      args.forEach((a, i) => { s = s.replace(`{${i}}`, String(a)); });
      return s;
    },
    fetch: async (url, init) => {
      requests.push({ url, method: (init && init.method) || 'GET', body: init && init.body ? JSON.parse(init.body) : null });
      const res = await opts.onFetch(url, init);
      return {
        ok: (res.status || 200) < 400,
        status: res.status || 200,
        async json() { return res.body !== undefined ? res.body : res; }
      };
    },
    addEventListener() {},
    removeEventListener() {}
  };
  ctx.window = ctx;
  ctx.parent = {
    document: pdoc,
    location: { hash: '' },
    postMessage() {}
  };
  vm.createContext(ctx);
  vm.runInContext(wfUiSource, ctx);
  vm.runInContext(shellSource, ctx);
  vm.runInContext(tierMatrixSource, ctx);
  vm.runInContext(searchSource, ctx);
  vm.runInContext(navSource, ctx);
  vm.runInContext(rowsSource, ctx);
  for (const file of ['dashboard-settings-sections.js', 'dashboard-settings-render.js']) {
    vm.runInContext(readAssetSource('wsdashboard', file), ctx, {filename: file});
  }
  vm.runInContext(jsSource, ctx);
  return { ctx, doc, content, requests };
}

test('Settings opened from Home in global scope sees plain-folder fallback without worktree id and refreshes on mode write/reset while preserving unrelated drafts and focus', async () => {
  let globalMode = 'wsflow';
  let globalSource = 'builtin';

  const buildGlobalSnap = () => ({
    scope: 'global',
    target: '',
    context: { worktree: '', session: '' },
    global_workflow_mode: { configured_mode: globalMode, source_scope: globalSource },
    modes: MODES,
    entries: [
      makeEntry('workflow.mode', globalMode, { sourceScope: globalSource, selectedScope: globalSource === 'global' ? 'global' : '', selectedVal: globalMode }),
      makeEntry('workflow.lang', 'English', { sourceScope: 'global', selectedScope: 'global', selectedVal: 'English' })
    ]
  });
  const buildPlainProjSnap = () => ({
    scope: 'project',
    target: 'ws-plain',
    context: { worktree: '', session: '' },
    workspace_workflow_mode: {
      configured_mode: globalMode,
      effective_mode: 'vanilla',
      source_scope: globalSource,
      fallback: globalMode === 'wsflow',
      fallback_reason: globalMode === 'wsflow' ? 'non_git_workspace' : ''
    },
    modes: MODES,
    entries: []
  });

  let releaseWriteRefresh = null;
  let holdNextRefresh = false;

  const env = mountSettings({
    url: 'http://127.0.0.1:7777/settings?section=workflow&frame=1&modal=1',
    workspaces: [{ target: 'ws-plain', name: 'Plain' }],
    onFetch: (url, init) => {
      if (url.startsWith('/api/config/set')) {
        const body = JSON.parse(init.body);
        globalMode = body.value;
        globalSource = 'global';
        return { entry: makeEntry('workflow.mode', globalMode, { sourceScope: 'global', selectedScope: 'global', selectedVal: globalMode }) };
      }
      if (url.startsWith('/api/config/reset')) {
        globalMode = 'wsflow';
        globalSource = 'builtin';
        return { entry: makeEntry('workflow.mode', globalMode, { sourceScope: 'builtin', selectedScope: '' }) };
      }
      if (url.includes('scope=project')) {
        if (holdNextRefresh) {
          holdNextRefresh = false;
          return new Promise(resolve => { releaseWriteRefresh = () => resolve(buildPlainProjSnap()); });
        }
        return buildPlainProjSnap();
      }
      return buildGlobalSnap();
    }
  });

  await flushMicrotasks();

  // 1. Plain-folder fallback is visible even though global snapshot had no worktree id, and builtin source is shown.
  const modeRow = env.content.querySelector('[data-config-key="workflow.mode"]');
  assert.ok(modeRow, 'workflow.mode row rendered');
  assert.equal(modeRow.querySelector('[data-workflow-mode-effective="vanilla"]').textContent, 'Effective · vanilla');
  assert.equal(modeRow.querySelector('[data-workflow-mode-source="builtin"]').textContent, 'Configured (Built-in) · wsflow');
  assert.equal(modeRow.querySelector('[data-workflow-mode-fallback="non_git_workspace"]').textContent, 'Plain folder · vanilla');
  assert.match(modeRow.querySelector('[data-workflow-mode-fallback-note="1"]').textContent, /Git repositories still use wsflow/);

  // 2. Unrelated draft in workflow.lang + user focus moving away during workflow.mode save are both preserved!
  const langRow = env.content.querySelector('[data-config-key="workflow.lang"]');
  const langInput = langRow.querySelector('input');
  langInput.value = 'Draft Korean';
  langInput.dispatchEvent({ type: 'input', bubbles: true });
  const langSave = langRow.querySelector('.save-btn');
  assert.equal(langSave.disabled, false);

  // Click vanilla + Save on workflow.mode while holding refresh so user moves focus to workflow.lang mid-flight.
  holdNextRefresh = true;
  const vanillaBtn = modeRow.querySelector('[data-settings-option="vanilla"]');
  vanillaBtn.focus();
  vanillaBtn.click();
  const modeSave = modeRow.querySelector('.save-btn');
  modeSave.click();
  await flushMicrotasks();

  // User moves focus to unrelated workflow.lang input while save refresh is in flight.
  langInput.focus();
  assert.ok(releaseWriteRefresh);
  releaseWriteRefresh();
  await flushMicrotasks();

  // workflow.mode row updated to Global · vanilla with NO fallback badge, while workflow.lang draft & focus stayed intact!
  const updatedModeRow = env.content.querySelector('[data-config-key="workflow.mode"]');
  assert.equal(updatedModeRow.querySelector('[data-workflow-mode-source="global"]').textContent, 'Configured (Global) · vanilla');
  assert.equal(updatedModeRow.querySelector('[data-workflow-mode-fallback]'), null, 'fallback clears once explicit vanilla is saved');
  assert.equal(env.content.querySelector('[data-config-key="workflow.lang"] input'), langInput, 'unrelated row DOM preserved');
  assert.equal(langInput.value, 'Draft Korean', 'unrelated draft value preserved');
  assert.equal(env.doc.activeElement, langInput, 'user focus in unrelated row preserved');

  // 3. Resetting workflow.mode refreshes snapshot back to builtin wsflow + plain-folder fallback.
  const resetBtn = updatedModeRow.querySelector('.reset-btn');
  resetBtn.focus();
  resetBtn.click();
  await flushMicrotasks();

  const resetRow = env.content.querySelector('[data-config-key="workflow.mode"]');
  assert.equal(resetRow.querySelector('[data-workflow-mode-source="builtin"]').textContent, 'Configured (Built-in) · wsflow');
  assert.ok(resetRow.querySelector('[data-workflow-mode-fallback="non_git_workspace"]'));
  assert.equal(env.doc.activeElement, resetRow, 'focus returns to replaced row when user stayed inside it');
});

test('Settings workflow.mode supports repo proposal, project, and session scopes accurately', async () => {
  const queuedOps = [];
  const repoEnv = mountSettings({
    url: 'http://127.0.0.1:7777/settings?scope=repo&target=wt-1&worktree=wt-1&section=workflow&frame=1&modal=1',
    workspaces: [{ target: 'ws-1', name: 'Repo', worktree: 'wt-1', session: 'r1', active: true }],
    extension: {
      editable: () => true,
      submit: (op) => { queuedOps.push(op); return Promise.resolve({}); }
    },
    onFetch: () => ({
      scope: 'repo',
      target: 'wt-1',
      context: { worktree: 'wt-1', session: '' },
      workspace_workflow_mode: { configured_mode: 'wsflow', effective_mode: 'wsflow', source_scope: 'builtin', fallback: false, fallback_reason: '' },
      modes: MODES,
      entries: [makeEntry('workflow.mode', 'wsflow', { sourceScope: 'builtin', editable: true })]
    })
  });
  await flushMicrotasks();

  const repoRow = repoEnv.content.querySelector('[data-config-key="workflow.mode"]');
  repoRow.querySelector('[data-settings-option="vanilla"]').click();
  repoRow.querySelector('.save-btn').click();
  await flushMicrotasks();
  assert.deepEqual(JSON.parse(JSON.stringify(queuedOps)), [{ key: 'workflow.mode', selectors: {}, action: 'set', value: 'vanilla' }]);

  // Session scope shows session source override.
  const sessEnv = mountSettings({
    url: 'http://127.0.0.1:7777/settings?scope=session&target=r1&worktree=wt-1&session=r1&section=workflow&frame=1&modal=1',
    workspaces: [{ target: 'ws-1', name: 'Repo', worktree: 'wt-1', session: 'r1', active: true }],
    onFetch: () => ({
      scope: 'session',
      target: 'r1',
      context: { worktree: 'wt-1', session: 'r1' },
      workspace_workflow_mode: { configured_mode: 'vanilla', effective_mode: 'vanilla', source_scope: 'session', fallback: false, fallback_reason: '' },
      modes: MODES,
      entries: [makeEntry('workflow.mode', 'vanilla', { sourceScope: 'session', selectedScope: 'session', selectedVal: 'vanilla' })]
    })
  });
  await flushMicrotasks();
  const sessRow = sessEnv.content.querySelector('[data-config-key="workflow.mode"]');
  assert.equal(sessRow.querySelector('[data-workflow-mode-effective="vanilla"]').textContent, 'Effective · vanilla');
  assert.equal(sessRow.querySelector('[data-workflow-mode-source="session"]').textContent, 'Configured (Session) · vanilla');
});

test('Settings prepare.mode offers all four modes and selects a stored one', async () => {
  const wire = ['off', 'shadow', 'warn', 'enforce'];
  const mountMode = async (value, table) => {
    const env = mountSettings({
      labels: table,
      url: 'http://127.0.0.1:7777/settings?section=agents&frame=1&modal=1',
      onFetch: () => ({
        scope: 'global',
        target: '',
        context: { worktree: '', session: '' },
        modes: MODES,
        entries: [(() => {
          const entry = makeEntry('prepare.mode', value, { enum: wire, defaultVal: 'off', sourceScope: 'global', selectedScope: 'global' });
          entry.layers.find(l => l.scope === 'builtin').value = 'off';
          return entry;
        })()]
      })
    });
    await flushMicrotasks();
    const find = () => env.content.querySelector('[data-config-key="prepare.mode"]');
    assert.ok(find(), 'prepare.mode row rendered');
    find().querySelector('.origin-pill').click();
    await flushMicrotasks();
    return find();
  };

  for (const lang of ['en', 'ko']) {
    const table = JSON.parse(readFileSync(join(__dirname, '..', '..', 'wsi18n', 'tables', `${lang}.json`), 'utf8'));
    const stage = Object.fromEntries(wire.map(mode => [mode, table[`js.controls.prepare.${mode}`]]));
    for (const mode of wire) assert.ok(stage[mode] && stage[mode] !== mode, `${lang}: ${mode} has a label`);
    for (const mode of wire) {
      const row = await mountMode(mode, table);
      assert.equal(row.querySelector('.klabel').textContent, table['js.settings.key.prepare.mode.label']);
      assert.equal(row.querySelector('.kdesc').textContent, table['js.settings.key.prepare.mode.description']);
      const options = row.querySelector('select').children;
      assert.deepEqual(options.map(o => o.value), wire);
      assert.deepEqual(options.map(o => o.textContent), wire.map(m => stage[m]));
      assert.deepEqual(options.filter(o => o.disabled), []);
      assert.deepEqual(options.filter(o => o.selected).map(o => o.value), [mode]);
      const badges = row.querySelectorAll('.lval').map(b => b.textContent).filter(text => text !== '—' && text !== table['js.settings.not_applicable']);
      assert.deepEqual(badges, [stage[mode], stage.off], `${lang}: global then built-in layer badges`);
    }
  }
});
