'use strict';
const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const {readAssetSource} = require('../../wsdashboard/testdata/asset-source.cjs');
const viewBundle = path.join(__dirname, '../../wsdashboard/assets/generated/ws-view-classic.mjs');

function loadViewBundle(t) {
  try {
    return fs.readFileSync(viewBundle, 'utf8');
  } catch (err) {
    if (err.code !== 'ENOENT') throw err;
    if (process.env.WS_REQUIRE_FRONTEND_BUILD === '1') {
      assert.fail('ws-view-classic.mjs not built; frontend build has not run');
    }
    t.skip('ws-view-classic.mjs not built; frontend build has not run');
    return null;
  }
}
const staticSource = fs.readFileSync(path.join(__dirname, '../assets/mermaid-init.js'), 'utf8');

function harness(viewSource) {
  const root = {getAttribute: () => 'dark'};
  const body = {appendChild: e => e, removeChild() {}};
  const doc = {documentElement: root, body, querySelectorAll: () => [],
    createElement: tag => tag === 'textarea' ? {
      set innerHTML(value) {
        this.value = value.replace(/&(?:lt|gt|amp|quot|apos|#39|#\d+|#x[\da-f]+);/gi, entity => {
          const key=entity.slice(1,-1);
          return key[0] === '#' ? String.fromCodePoint(key[1].toLowerCase() === 'x' ? parseInt(key.slice(2),16) : parseInt(key.slice(1),10)) :
            ({lt:'<',gt:'>',amp:'&',quot:'"',apos:"'"})[key];
        });
      }
    } : ({style:{}}), getElementById: () => null};
  const context = {document:doc, console, Promise, Set, setTimeout, TextEncoder, mermaid:{startOnLoad:true},
    addEventListener() {}, removeEventListener() {},
    MutationObserver:class {observe() {} disconnect() {}}, matchMedia:() => ({matches:false,addEventListener(){}}),
    getComputedStyle:() => ({getPropertyValue:() => '',fontFamily:'system-ui'}),
    wbDocMermaid:fn => { context.deferred = fn; }};
  context.window=context;
  const ctx=vm.createContext(context);
  doc.defaultView=ctx;
  return {ctx,view:()=>vm.runInContext(viewSource,ctx),static:()=>vm.runInContext(staticSource,ctx)};
}

test('public runtime exposes exactly four methods and evaluates state expressions', (t) => {
  const viewSource = loadViewBundle(t);
  if (viewSource === null) return;
  const h=harness(viewSource);h.view();
  assert.deepEqual(Object.keys(h.ctx.WsView).sort(), ['evalExpr', 'focusDiagram', 'mount', 'refreshTheme']);
  for (const method of Object.values(h.ctx.WsView)) assert.equal(typeof method, 'function');
  const evaluate=h.ctx.WsView.evalExpr;
  const state={x:'yes',empty:'',choice:'b'};
  for (const expression of ['x','!empty','empty empty','empty empty && x','not-empty x','x not-empty','!empty x','x !empty','x == yes','x != no','choice in a,b,c','missing || x']) {
    assert.equal(evaluate(expression,state),true,expression);
  }
  for (const expression of ['missing','!x','empty x','not-empty empty','x == no','choice in a,c','x && missing']) {
    assert.equal(evaluate(expression,state),false,expression);
  }
  assert.equal(evaluate('globalThis.bad = true',state),false);
  assert.equal(h.ctx.bad,undefined);
});

test('both script orders share one evaluation-time lock; re-evaluation retains pending work and config',async (t) => {
  const viewSource = loadViewBundle(t);
  if (viewSource === null) return;
  for(const order of ['view-first','static-first']) {
    const h=harness(viewSource);
    if(order==='view-first'){h.view();h.static();}else{h.static();h.view();}
    const shared=h.ctx.__wbMermaid, config=shared.config;
    assert.equal(typeof config,'function');
    assert.equal(h.ctx.mermaid.startOnLoad,false,'library auto-loader must never bypass the hidden gate');
    const calls=[];
    let release;
    const gate=new Promise(r=>release=r);
    const first=shared.enqueue(async()=>{calls.push('view-init');await gate;calls.push('view-render');});
    await Promise.resolve();
    const lock=shared.lock;
    h.static();h.view();
    assert.equal(shared.lock,lock);
    assert.equal(shared.config,config);
    const second=shared.enqueue(()=>{calls.push('static-init-render');});
    await Promise.resolve();
    assert.deepEqual(calls,['view-init']);
    release();await first;await second;
    assert.deepEqual(calls,['view-init','view-render','static-init-render']);
    assert.equal(h.ctx.__wbMermaid,shared);
    await assert.rejects(shared.enqueue(()=>{throw Error('failed render');}));
    await shared.enqueue(()=>calls.push('recovered'));
    assert.equal(calls.at(-1),'recovered');
    assert.equal(config('card').startOnLoad,false);
  }
});

test('view styling keeps calm focus and complete theme tokens',()=>{
  const css=readAssetSource('wswhiteboard','ws-view.css');
  assert.doesNotMatch(css,/filter:\s*drop-shadow|text-shadow:\s*0 0/i);
  assert.match(css,/opacity:\s*0\.60/);
  for(const token of ['bg','fg','card','muted','muted-fg','primary','primary-fg','ok','warn','warn-ink','fail','hot','ph-think']) {
    assert.ok((css.match(new RegExp('--wb-'+token+':','g'))||[]).length>=2,token);
  }
});

function cssRules(source) {
  return [...source.replace(/\/\*[\s\S]*?\*\//g,'').matchAll(/([^{}]+)\{([^{}]*)\}/g)]
    .map(([,selector,body])=>({selector:selector.trim(),body}));
}

test('prose fills CJK measure', () => {
  const sources=[readAssetSource('wswhiteboard','ws-view.css'),readAssetSource('wswhiteboard','page-items.css'),readAssetSource('wsdashboard','dashboard-conversation.css')];
  const rules=sources.flatMap(source=>cssRules(source));
  for(const {selector,body} of rules) {
    // Tables have their own bounded layout; prose may not use a Latin measure.
    if(/\.md(?![\w-])|\.wsv-(?:art-root|beat-prose-box|deep-rail|callout)(?![\w-])/.test(selector) &&
       !/\b(?:td|th)\b/.test(selector)) assert.doesNotMatch(body,/max-width\s*:[^;{}]*[\d.]ch\b/i,selector);
  }
  assert(rules.some(r=>r.selector==='.msg .bub.md'&&/word-break:\s*keep-all/.test(r.body)));
});

test('dark view emphasis follows semantic tokens without neon overrides', () => {
  const css = readAssetSource('wswhiteboard', 'ws-view.css');
  assert.doesNotMatch(css, /#(?:ff9da2|9dc5ff|8ee09a|f3c87b|cfb7ff|111317|1a1c22|262930)\b/i);
  for (const theme of [':root[data-theme="dark"]', ':root:not([data-theme="light"])']) {
    assert.ok(css.includes(theme + ' :is(.wsv-card.wsv-interactive:hover, .wsv-tile:hover) {\n  transform: none;'));
    assert.ok(css.includes(theme + ' .wsv-em-red {\n  background: color-mix(in srgb, var(--wsv-red) 11%, transparent);'));
  }
});

test('nested code inside view emphasis resets the code chip styling', () => {
  const css = readAssetSource('wswhiteboard', 'ws-view.css');
  assert.ok(css.includes('.wsv-em code {\n  padding: 0;\n  background: transparent;\n  border-radius: 0;\n  color: inherit;\n  font-weight: inherit;\n}'));
});

test('nested lists inside scannable lists and card bodies avoid duplicate custom markers', () => {
  const css=readAssetSource('wswhiteboard','ws-view.css');
  const rules=cssRules(css);
  // Top-level custom bullets must only target direct children so 2nd/3rd-level <ul> and nested <ol> keep native markers alone.
  assert.equal(rules.some(r=>/\.wsv-scannable-list\s+li\b/.test(r.selector)),false,'no descendant .wsv-scannable-list li rules');
  assert.equal(rules.some(r=>/\.wsv-scannable-list\s*>\s*li::before\b/.test(r.selector)),true,'direct-child .wsv-scannable-list > li::before');
  const scannableNested=rules.find(r=>r.selector.includes('.wsv-scannable-list ul')&&r.selector.includes('.wsv-scannable-list ol'));
  assert.ok(scannableNested,'nested ul/ol spacing rule inside .wsv-scannable-list');
  assert.doesNotMatch(scannableNested.body,/list-style\s*:\s*none/i);
  assert.match(scannableNested.body,/padding-left\s*:/);

  assert.equal(rules.some(r=>/\.wsv-card-body\s+ul\s+li\b/.test(r.selector)),false,'no descendant .wsv-card-body ul li rules');
  assert.equal(rules.some(r=>/\.wsv-card-body\s*>\s*ul\s*>\s*li::before\b/.test(r.selector)),true,'direct-child .wsv-card-body > ul > li::before');
  const cardNested=rules.find(r=>r.selector.includes('.wsv-card-body :is(ul, ol) :is(ul, ol)'));
  assert.ok(cardNested,'nested ul/ol spacing rule inside .wsv-card-body');
  assert.equal(cardNested.body !== undefined, true);
  assert.doesNotMatch(cardNested.body,/list-style\s*:\s*none/i);
  assert.match(cardNested.body,/padding-left\s*:/);
});

test('doc-frame acknowledges focused diagrams and closes on rejected or failed focus', async () => {
  const docFrameSource = fs.readFileSync(path.join(__dirname, '../assets/doc-frame.js'), 'utf8');
  const posted = [];
  const winListeners = {};
  const parentWin = { postMessage: (msg) => posted.push(msg) };
  const dfCtx = vm.createContext({
    window: null,
    parent: parentWin,
    document: {
      documentElement: { getAttribute: () => 'dark', setAttribute() {}, hasAttribute: () => false, toggleAttribute() {} },
      querySelector: (sel) => sel === '.doc-body' ? { getBoundingClientRect: () => ({ height: 100 }) } : sel === 'meta[name="wb-doc-key"]' ? { getAttribute: () => 'k1' } : null,
      querySelectorAll: () => [],
      addEventListener() {},
    },
    CustomEvent: class {},
    navigator: { userAgent: '' },
    Promise,
    Set,
    setTimeout,
    clearTimeout,
    wbWatchChanges() {},
  });
  dfCtx.window = dfCtx;
  dfCtx.window.parent = parentWin;
  dfCtx.window.addEventListener = (k, fn) => { (winListeners[k] = winListeners[k] || []).push(fn); };
  dfCtx.window.WsView = { focusDiagram: () => Promise.reject(new Error('init boom')) };
  vm.runInContext(docFrameSource, dfCtx);
  for (const [label, fn] of [
    ['rejected focusDiagram', () => Promise.reject(new Error('init boom'))],
    ['synchronous throw in focusDiagram', () => { throw new Error('sync boom'); }],
    ['false result from focusDiagram', () => Promise.resolve(false)],
  ]) {
    posted.length = 0;
    dfCtx.window.WsView = { focusDiagram: fn };
    winListeners.message.forEach(h => h({ source: parentWin, data: { docKey: 'k1', wbDoc: 'diagram-init', theme: 'dark', snapshot: { diagramIndex: 0 } } }));
    await new Promise(r => setImmediate(r));
    assert.deepEqual(JSON.parse(JSON.stringify(posted)), [{ wbDoc: 'diagram-close', docKey: 'k1' }], label);
  }
  posted.length = 0;
  dfCtx.window.WsView = { focusDiagram: () => Promise.resolve(true) };
  winListeners.message.forEach(h => h({ source: parentWin, data: { docKey: 'k1', wbDoc: 'diagram-init', theme: 'dark', snapshot: { diagramIndex: 0 } } }));
  await new Promise(r => setImmediate(r));
  assert.deepEqual(JSON.parse(JSON.stringify(posted)), [{ wbDoc: 'diagram-focused', docKey: 'k1' }]);
});

test('canvas selection guards preserve focus and interactive click targets', () => {
  const css = readAssetSource('wswhiteboard', 'ws-view.css');
  for (const selector of ['wsv-cam-viewport', 'wsv-zoom-overlay']) {
    const rule = css.match(new RegExp('\.' + selector + ' \{([^}]+)'))[1];
    assert.match(rule, /user-select: none/);
    assert.match(rule, /-webkit-user-select: none/);
  }
});

test('kv scalar rows stay horizontal and body value styles stack', () => {
  const rules=cssRules(readAssetSource('wswhiteboard','ws-view.css'));
  const body=selector=>rules.find(r=>r.selector===selector).body;
  assert.match(body('.wsv-kv'),/justify-content: space-between/);
  assert.match(body('.wsv-kv'),/align-items: baseline/);
  assert.match(body('.wsv-kv-v'),/text-align: right/);
  assert.match(body('.wsv-kv.wsv-kv-block'),/flex-direction: column; align-items: stretch; gap: 4px/);
  assert.match(body('.wsv-kv.wsv-kv-block .wsv-kv-v'),/text-align: left/);
});

test('flowchart 3-tier CSS removes clipping and cues', () => {
  const css = readAssetSource('wswhiteboard', 'ws-view.css');
  const rules = cssRules(css);
  const body = selector => {
    const found = rules.find(r => r.selector === selector);
    assert.ok(found, 'missing selector ' + selector);
    return found.body;
  };
  assert.doesNotMatch(css, /\.wsv-tile-cue\b/, 'chevron cue retired from CSS');
  for (const sel of ['.wsv-tile-title', '.wsv-tile-summary']) {
    const b = body(sel);
    assert.doesNotMatch(b, /white-space\s*:\s*nowrap/i, sel + ' must wrap');
    assert.doesNotMatch(b, /text-overflow\s*:\s*ellipsis/i, sel + ' must not truncate');
    assert.doesNotMatch(b, /overflow\s*:\s*hidden/i, sel + ' must not clip');
  }
  assert.match(body('.wsv-measure-host'), /visibility\s*:\s*hidden/);
  assert.match(body('.wsv-measure-host'), /pointer-events\s*:\s*none/);
  assert.match(body('.wsv-slot-item.wsv-slot-dim'), /opacity\s*:\s*0\.48/);
  assert.match(body('.wsv-tile-detail'), /background\s*:\s*var\(--wsv-surface-well\)/);
  for (const theme of [':root[data-theme="dark"]', ':root:not([data-theme="light"])']) {
    assert.ok(css.includes(theme) && css.includes('--wsv-surface-well: #15171b;'), theme + ' defines Option A dark well');
  }
});

test('Mermaid beat sizing stays independent of the iframe viewport', () => {
  const css = readAssetSource('wswhiteboard', 'ws-view.css');
  for (const rule of cssRules(css).filter(r => r.selector.includes('.wsv-has-beats') && /height:/.test(r.body))) {
    assert.doesNotMatch(rule.body, /\dvh/, 'beat sizing stays independent of iframe viewport: ' + rule.selector);
  }
});

function makeDomNode(tag, attrs = {}, text = null, ownerDocument = null) {
  if (text !== null) {
    return { nodeType: 3, ownerDocument, textContent: text, data: text, parentNode: null };
  }
  const attrMap = new Map(Object.entries(attrs).map(([k, v]) => [k.toLowerCase(), String(v)]));
  const childNodes = [];
  const classes = new Set((attrMap.get('class') || '').split(/\s+/).filter(Boolean));
  const detach = c => {
    if (c && c.parentNode && c.parentNode.childNodes) {
      const i = c.parentNode.childNodes.indexOf(c);
      if (i !== -1) c.parentNode.childNodes.splice(i, 1);
    }
  };
  const node = {
    nodeType: 1,
    ownerDocument,
    tagName: tag.toUpperCase(),
    style: { setProperty() {} },
    childNodes,
    parentNode: null,
    get children() { return childNodes.filter(c => c.nodeType === 1); },
    get firstChild() { return childNodes[0] || null; },
    get firstElementChild() { return this.children[0] || null; },
    get nextSibling() {
      if (!this.parentNode) return null;
      const siblings = this.parentNode.childNodes;
      const i = siblings.indexOf(this);
      return i >= 0 && i + 1 < siblings.length ? siblings[i + 1] : null;
    },
    get nextElementSibling() {
      if (!this.parentNode) return null;
      const siblings = this.parentNode.children;
      const i = siblings.indexOf(this);
      return i >= 0 && i + 1 < siblings.length ? siblings[i + 1] : null;
    },
    get attributes() { return Array.from(attrMap.entries()).map(([name, value]) => ({ name, value })); },
    get className() { return Array.from(classes).join(' '); },
    set className(v) { classes.clear(); String(v || '').split(/\s+/).filter(Boolean).forEach(c => classes.add(c)); },
    classList: {
      add(...xs) { xs.forEach(c => String(c || '').split(/\s+/).filter(Boolean).forEach(k => classes.add(k))); },
      remove(...xs) { xs.forEach(c => classes.delete(c)); },
      contains(c) { return classes.has(c); },
      toggle(c, on) { if (on === undefined) on = !classes.has(c); if (on) classes.add(c); else classes.delete(c); return on; },
    },
    get textContent() { return childNodes.map(c => c.textContent || '').join(''); },
    set textContent(v) { childNodes.length = 0; if (v !== '' && v != null) this.appendChild(makeDomNode('', {}, String(v))); },
    get innerHTML() { return this._innerHTML !== undefined ? this._innerHTML : (childNodes.length ? 'content' : ''); },
    set innerHTML(v) { this._innerHTML = v; if (!v) childNodes.length = 0; },
    getAttribute(k) { const key = k.toLowerCase(); return attrMap.has(key) ? attrMap.get(key) : null; },
    setAttribute(k, v) { attrMap.set(k.toLowerCase(), String(v)); if (k.toLowerCase() === 'class') this.className = v; },
    hasAttribute(k) { return attrMap.has(k.toLowerCase()); },
    appendChild(c) {
      if (c && c.nodeType === 11) {
        c.childNodes.slice().forEach(item => this.appendChild(item));
        return c;
      }
      detach(c); c.parentNode = this; childNodes.push(c); return c;
    },
    insertBefore(c, ref) {
      if (c && c.nodeType === 11) {
        c.childNodes.slice().forEach(item => this.insertBefore(item, ref));
        return c;
      }
      detach(c); c.parentNode = this;
      if (!ref) { childNodes.push(c); return c; }
      const idx = childNodes.indexOf(ref);
      if (idx === -1) childNodes.push(c);
      else childNodes.splice(idx, 0, c);
      return c;
    },
    matches(sel) {
      return sel.split(',').some(part => {
        part = part.trim().replace('\\\\:', ':');
        return part[0] === '.' ? this.classList.contains(part.slice(1)) : this.tagName.toLowerCase() === part.toLowerCase();
      });
    },
    closest(sel) {
      for (let el = this; el; el = el.parentNode) if (el.matches && el.matches(sel)) return el;
      return null;
    },
    querySelector(sel) {
      if (sel === 'ws\\:view') {
        const stack = [...this.children];
        while (stack.length) {
          const cur = stack.shift();
          if (cur.tagName === 'WS:VIEW') return cur;
          stack.push(...cur.children);
        }
      }
      for (const child of this.children) {
        if (child.matches(sel)) return child;
        const nested = child.querySelector(sel);
        if (nested) return nested;
      }
      return null;
    },
    querySelectorAll() { return []; },
    addEventListener() {},
    removeEventListener() {},
  };
  return node;
}

function buildTree(spec) {
  if (typeof spec === 'string') return makeDomNode('', {}, spec);
  const el = makeDomNode(spec.tag, spec.attrs || {});
  (spec.children || []).forEach(c => el.appendChild(buildTree(c)));
  return el;
}

test('compiled bundle consumes server-only data-wsv-diff in both panel-diff script orders', (t) => {
  const viewSource = loadViewBundle(t);
  if (viewSource === null) return;
  // Exercise auto-mount loop for BOTH script orders (panel-diff present vs reverse-order queueing)
  // AND ensure author-supplied inner data-wsv-diff is never read or emitted.
  for (const withPanelDiff of [true, false]) {
    const scriptParent = makeDomNode('div');
    const serverPayload = {
      items: [
        { k: 'mod', loc: 'v:article[0]/@head' },
        { k: 'mod', loc: 'v:article[0]/v:beat[0]/ul[0]/li[1]', wd: true, words: [{ k: 'del', t: 'Old' }, { k: 'new', t: 'Item 1' }] },
        { k: 'new', loc: 'v:article[0]/x-unknown[0]/v:card[0]' },
        { k: 'mod', loc: 'v:article[0]/v:tabs[0]/@head' },
        { k: 'mod', loc: 'v:article[0]/v:drawer[0]/@head' },
      ],
    };
    const scriptWithDiff = makeDomNode('script', {
      type: 'text/ws-view',
      'data-wsv-escape': 'WSVEND',
      'data-wsv-diff': JSON.stringify(serverPayload),
    });
    scriptWithDiff.textContent = '<ws:view data-wsv-diff=\'{"items":[{"k":"new","loc":""}]}\'></ws:view>';
    const scriptSpoofOnly = makeDomNode('script', {
      type: 'text/ws-view',
      'data-wsv-escape': 'WSVEND',
    });
    scriptSpoofOnly.textContent = '<ws:view data-wsv-diff=\'{"items":[{"k":"new","loc":""}]}\'></ws:view>';
    scriptParent.appendChild(scriptWithDiff);
    scriptParent.appendChild(scriptSpoofOnly);

    const registered = [];
    const rebinds = [];
    let parseCount = 0;
    const doc = {
      documentElement: { getAttribute: () => 'dark', classList: { add() {}, remove() {}, contains: () => false } },
      body: makeDomNode('body'),
      createElement: tag => makeDomNode(tag, {}, null, doc),
      createElementNS: (_, tag) => makeDomNode(tag, {}, null, doc),
      createTextNode: text => makeDomNode('', {}, text, doc),
      createDocumentFragment: () => ({ nodeType: 11, childNodes: [], appendChild(c) { this.childNodes.push(c); return c; } }),
      querySelectorAll: sel => sel === 'script[type="text/ws-view"][data-wsv-escape]' ? [scriptWithDiff, scriptSpoofOnly] : [],
      getElementById: () => null,
      addEventListener() {},
      removeEventListener() {},
    };
    const ctx = vm.createContext({
      document: doc,
      console,
      Promise,
      Set,
      Map,
      setTimeout,
      clearTimeout,
      DOMParser: class {
        parseFromString() {
          const body = makeDomNode('body');
          parseCount++;
          body.appendChild(buildTree(parseCount === 1 ? {
            tag: 'ws:view',
            attrs: { 'data-wsv-diff': '{"items":[{"k":"new","loc":""}]}' },
            children: [
              {
                tag: 'v:article', attrs: { title: 'Doc' }, children: [
                  {
                    tag: 'v:beat', attrs: { title: 'Beat' }, children: [
                      { tag: 'v:lead', children: ['Lead text'] },
                      { tag: 'ul', children: [{ tag: 'li', children: ['Item 0'] }, { tag: 'li', children: ['Item 1'] }] },
                    ]
                  },
                  {
                    tag: 'x-unknown', children: [
                      { tag: 'script', children: ['bad()'] },
                      { tag: 'v:card', attrs: { title: 'Card', 'data-wsv-diff': '{"items":[{"k":"mod","loc":""}]}' }, children: [{ tag: 'p', attrs: { 'data-wsv-diff': 'spoof' }, children: ['ok'] }] },
                    ]
                  },
                  {
                    tag: 'v:tabs', children: [
                      { tag: 'v:tab', attrs: { value: 'a', label: 'A' }, children: [{ tag: 'p', children: ['Tab A'] }] },
                    ]
                  },
                  {
                    tag: 'v:drawer', attrs: { title: 'More', when: 'open' }, children: [{ tag: 'p', children: ['Inside'] }]
                  },
                ]
              }
            ]
          } : {
            tag: 'ws:view',
            attrs: { 'data-wsv-diff': '{"items":[{"k":"new","loc":""}]}' },
            children: [{ tag: 'p', attrs: { 'data-wsv-diff': 'spoof' }, children: ['Plain'] }]
          }));
          return { body };
        }
      },
      addEventListener() {},
      removeEventListener() {},
      MutationObserver: class { observe() {} disconnect() {} },
      matchMedia: () => ({ matches: false, addEventListener() {} }),
      getComputedStyle: () => ({ getPropertyValue: () => '', fontFamily: 'system-ui' }),
      wbPanelDiff: withPanelDiff ? {
        registerView(src, mount, items) { registered.push({ src, mount, items }); },
        rebind(src, mount) { rebinds.push({ src, mount }); },
        relayout() {},
      } : undefined,
    });
    ctx.window = ctx;
    doc.defaultView = ctx;
    vm.runInContext(viewSource, ctx);

    const mountWithDiff = scriptWithDiff.nextElementSibling;
    const mountSpoofOnly = scriptSpoofOnly.nextElementSibling;
    assert.equal(mountWithDiff.className, 'wsv-mount');
    assert.equal(mountSpoofOnly.className, 'wsv-mount');

    // Spoof-only script (no server data-wsv-diff) must NEVER register or queue diff items.
    assert.equal(mountSpoofOnly.__wsvPanelDiff, undefined);
    // Compiled <p> must never retain author-supplied data-wsv-diff.
    const compiledP = mountSpoofOnly.children[0].children[0];
    assert.equal(compiledP.getAttribute('data-wsv-diff'), null);

    const entries = withPanelDiff
      ? (assert.equal(registered.length, 1), assert.equal(registered[0].src, scriptWithDiff), registered[0].items)
      : (assert.ok(mountWithDiff.__wsvPanelDiff), assert.equal(mountWithDiff.__wsvPanelDiff.source, scriptWithDiff), mountWithDiff.__wsvPanelDiff.items);

    assert.equal(entries.length, 5);
    assert.equal(entries[0].block.className, 'wsv-art-header');
    assert.equal(entries[1].block.tagName, 'LI');
    assert.equal(entries[1].block.textContent, 'Item 1');
    assert.equal(entries[1].change.wd, true);
    assert.ok(entries[2].block.className.includes('wsv-card'));
    assert.equal(entries[3].block.className, 'wsv-tabs');
    assert.equal(entries[4].block.className, 'wsv-drawer-title');
  }
});

function actionView(viewSource, {token = 'server-token', trust = 'server-token', tag = 'span', attrs = {}} = {}) {
  const h = harness(viewSource);
  const script = makeDomNode('script', {type:'text/ws-view', 'data-wsv-escape':'WSVEND'});
  if (token !== null) script.setAttribute('data-wsv-act-token', token);
  script.textContent = '<ws:view></ws:view>';
  const parent = makeDomNode('div'); parent.appendChild(script);
  const action = buildTree({
    tag, attrs:{
      role:'button', tabindex:'0', class:'wsact wsact-green wsact-forged',
      'data-ws-act':'document.focus', 'data-ws-act-params':'{"target":"chapter"}',
      ...(trust === null ? {} : {'data-ws-act-trust':trust}), ...attrs,
    },
    children:[
      {tag:'span',attrs:{class:'wsact-ico', 'aria-hidden':'true'},children:[
        {tag:'svg',attrs:{viewBox:'0 0 16 16',width:'12',height:'12',focusable:'false'},children:[
          {tag:'path',attrs:{d:'M3 8h10M9 4l4 4-4 4'}},
        ]},
      ]},
      {tag:'span',attrs:{class:'wsact-lbl'},children:['\u2060Focus chapter']},
    ],
  });
  const srcRoot = makeDomNode('ws:view'); srcRoot.appendChild(action);
  const body = makeDomNode('body'); body.appendChild(srcRoot);
  const doc = h.ctx.document;
  Object.assign(doc, {
    body:makeDomNode('body', {}, null, doc), createElement:tag => makeDomNode(tag, {}, null, doc),
    createElementNS:(_,tag) => makeDomNode(tag, {}, null, doc), createTextNode:text => makeDomNode('',{},text,doc),
    createDocumentFragment:() => ({nodeType:11,childNodes:[],appendChild(c){this.childNodes.push(c);return c;}}),
    querySelectorAll:() => [script], addEventListener(){}, removeEventListener(){},
  });
  h.ctx.DOMParser = class { parseFromString() { return {body}; } };
  h.view();
  return {h, action, clone:script.nextElementSibling.children[0].children[0]};
}

test('trusted ws:act clones its attributes, tone, label and SVG cue without exposing provenance', (t) => {
  const viewSource = loadViewBundle(t);
  if (viewSource === null) return;
  const {clone} = actionView(viewSource);
  assert.equal(clone.tagName, 'SPAN');
  assert.equal(clone.getAttribute('role'), 'button');
  assert.equal(clone.getAttribute('tabindex'), '0');
  assert.equal(clone.getAttribute('data-ws-act'), 'document.focus');
  assert.equal(clone.getAttribute('data-ws-act-params'), '{"target":"chapter"}');
  assert.equal(clone.getAttribute('data-ws-act-trust'), null);
  assert.equal(clone.className, 'wsact wsact-green');
  const [icon,label] = clone.children;
  assert.equal(icon.className, 'wsact-ico'); assert.equal(icon.getAttribute('aria-hidden'), 'true');
  assert.equal(label.className, 'wsact-lbl'); assert.equal(label.textContent, '\u2060Focus chapter');
  const svg = icon.children[0];
  assert.equal(svg.tagName,'SVG'); assert.equal(svg.getAttribute('viewBox'),'0 0 16 16');
  assert.equal(svg.getAttribute('width'),'12'); assert.equal(svg.getAttribute('height'),'12');
  assert.equal(svg.getAttribute('focusable'),'false');
  assert.equal(svg.children[0].getAttribute('d'),'M3 8h10M9 4l4 4-4 4');
});

test('forged ws:act loses action attributes, all action classes and SVG cues', (t) => {
  const viewSource = loadViewBundle(t);
  if (viewSource === null) return;
  for (const options of [
    {trust:null}, {trust:'wrong'}, {token:null}, {token:''},
    {attrs:{role:'link'}}, {attrs:{tabindex:'-1'}}, {attrs:{'data-ws-act':'Bad.action'}},
    {tag:'button',trust:null,attrs:{type:'button'}}, {tag:'button',attrs:{type:'button'}},
    {attrs:{'data-ws-act-params':'null'}}, {attrs:{'data-ws-act-params':'[]'}},
    {attrs:{'data-ws-act-params':'{"a":1}'}}, {attrs:{'data-ws-act-params':'{'}},
    {attrs:{'data-ws-act-params':JSON.stringify({a:'😀'.repeat(256)})}},
  ]) {
    const {clone} = actionView(viewSource, options);
    const walk = node => {
      assert.equal(node.getAttribute('role'),null);
      assert.equal(node.getAttribute('tabindex'),null);
      assert.equal(node.getAttribute('data-ws-act'),null);
      assert.equal(node.getAttribute('data-ws-act-params'),null);
      assert.equal(node.getAttribute('data-ws-act-trust'),null);
      assert.doesNotMatch(node.className, /wsact/);
      assert.notEqual(node.tagName, 'SVG');
      node.children.forEach(walk);
    };
    walk(clone);
  }
});

test('ws-view.css defines Option A attached folder tabs, compact overflow rules and surface tokens', () => {
  const css = readAssetSource('wswhiteboard', 'ws-view.css');
  const rules = cssRules(css);

  assert.match(css, /--wsv-tab-surface:\s*var\(--wb-card/);
  assert.match(css, /--wsv-tab-card:/);
  assert.doesNotMatch(css, /#(?:ff9da2|9dc5ff|8ee09a|f3c87b|cfb7ff|111317|1a1c22|262930)\b/i);

  const attachedWrap = rules.find(r => r.selector === '.wsv-tabs-wrap.wsv-tabs-attached');
  assert.ok(attachedWrap, 'attached wrap rule exists');
  assert.match(attachedWrap.body, /gap:\s*0/);
  assert.match(attachedWrap.body, /box-shadow:\s*var\(--wb-shadow\)/);

  const rail = rules.find(r => r.selector === '.wsv-tabs');
  assert.ok(rail, 'tab rail rule exists');
  assert.match(rail.body, /flex-wrap:\s*nowrap/);
  assert.match(rail.body, /overflow-x:\s*auto/);
  assert.match(rail.body, /scrollbar-width:\s*none/);

  const attachedRail = rules.find(r => r.selector === '.wsv-tabs-wrap.wsv-tabs-attached > .wsv-tabs');
  assert.ok(attachedRail, 'attached tab rail rule exists');
  assert.doesNotMatch(attachedRail.body, /box-shadow\s*:/);

  const attachedActiveIdx = rules.findIndex(r => r.selector === '.wsv-tabs-wrap.wsv-tabs-attached > .wsv-tabs > .wsv-tab[data-ws-active="true"]');
  assert.notEqual(attachedActiveIdx, -1, 'attached active tab rule exists');
  assert.match(rules[attachedActiveIdx].body, /box-shadow:\s*none/);

  const standaloneFocus = rules.find(r => r.selector === '.wsv-tab:focus-visible');
  assert.ok(standaloneFocus, 'standalone tab focus-visible rule exists');
  assert.match(standaloneFocus.body, /outline:\s*2px solid var\(--wb-primary\)/);

  const attachedFocusIdx = rules.findIndex(r => r.selector === '.wsv-tabs-wrap.wsv-tabs-attached > .wsv-tabs > .wsv-tab:focus-visible');
  assert.notEqual(attachedFocusIdx, -1, 'attached tab focus-visible rule exists');
  assert.ok(attachedFocusIdx > attachedActiveIdx, 'attached tab :focus-visible follows active tab box-shadow: none in cascade order');
  assert.match(rules[attachedFocusIdx].body, /outline:\s*none/);
  assert.match(rules[attachedFocusIdx].body, /box-shadow:\s*inset 0 2px 0 0 var\(--wb-primary\),\s*inset 2px 0 0 0 var\(--wb-primary\),\s*inset -2px 0 0 0 var\(--wb-primary\)/);

  const attachedActiveBefore = rules.find(r => r.selector === '.wsv-tabs-wrap.wsv-tabs-attached > .wsv-tabs > .wsv-tab[data-ws-active="true"]::before');
  assert.ok(attachedActiveBefore, 'active tab accent bar pseudo-element exists');
  assert.match(attachedActiveBefore.body, /background:\s*var\(--wb-primary\)/);

  const panel = rules.find(r => r.selector === '.wsv-tab-panel');
  assert.ok(panel, 'attached tab panel rule exists');
  assert.match(panel.body, /padding:\s*18px 18px 20px/);
  assert.match(panel.body, /background:\s*var\(--wsv-tab-surface\)/);
  assert.match(panel.body, /border-radius:\s*0 0 12px 12px/);

  const inPanelStep = rules.find(r => r.selector === '.wsv-tab-panel .wsv-step:not(.pdg-b)');
  assert.ok(inPanelStep, 'in-panel step card geometry rule exists');
  assert.match(inPanelStep.body, /padding:\s*12px 14px/);
  assert.match(inPanelStep.body, /border-radius:\s*10px/);

  const baseBeatSection = rules.find(r => r.selector === '.wsv-beat-section');
  assert.ok(baseBeatSection, 'base beat section rule exists');
  assert.doesNotMatch(baseBeatSection.body, /padding\s*:|border-radius\s*:|background\s*:/);

  // Compact <=440px overrides must appear after all base attached-tab rules so equal-specificity padding/gap win cascade order.
  const compactHeaderRe = /@container wsv \(max-width:\s*440px\)\s*\{/g;
  const compactBlocks = [];
  for (let m; (m = compactHeaderRe.exec(css)); ) {
    let depth = 1, i = m.index + m[0].length;
    while (i < css.length && depth > 0) {
      if (css[i] === '{') depth++;
      else if (css[i] === '}') depth--;
      i++;
    }
    compactBlocks.push({ index: m.index, end: i, body: css.slice(m.index + m[0].length, i - 1) });
  }
  const tabCompact = compactBlocks.find(b => b.body.includes('.wsv-tabs-wrap.wsv-tabs-attached > .wsv-tabs'));
  assert.ok(tabCompact, 'compact <=440px container block for attached tabs exists');
  const beforeCompact = css.slice(0, tabCompact.index);
  const afterCompact = css.slice(tabCompact.end);
  for (const sel of [
    '.wsv-tabs-wrap.wsv-tabs-attached > .wsv-tabs {',
    '.wsv-tabs-wrap.wsv-tabs-attached > .wsv-tabs > .wsv-tab {',
    '.wsv-tab-panel {',
  ]) {
    assert.ok(beforeCompact.includes(sel), 'base rule precedes compact override: ' + sel);
    assert.equal(afterCompact.includes(sel), false, 'no later rule overwrites compact override: ' + sel);
  }
  assert.match(tabCompact.body, /\.wsv-tabs-wrap\.wsv-tabs-attached\s*>\s*\.wsv-tabs\s*\{[^}]*padding:\s*5px 6px 0;\s*gap:\s*2px;/);
  assert.match(tabCompact.body, /\.wsv-tabs-wrap\.wsv-tabs-attached\s*>\s*\.wsv-tabs\s*>\s*\.wsv-tab\s*\{[^}]*padding:\s*7px 11px 8px;\s*font-size:\s*12px;/);
  assert.match(tabCompact.body, /\.wsv-tabs-wrap\.wsv-tabs-attached\s*>\s*\.wsv-tab-panel\s*\{[^}]*padding:\s*12px 12px 14px;/);
  assert.ok(rules.some(r => r.selector.includes('.wsv-tab-panel :is(.wsv-card') && r.body.includes('--wsv-tab-card')));
});
