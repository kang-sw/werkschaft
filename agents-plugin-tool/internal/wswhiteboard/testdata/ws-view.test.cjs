'use strict';
const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const viewSource = fs.readFileSync(path.join(__dirname, '../assets/ws-view.js'), 'utf8');
const staticSource = fs.readFileSync(path.join(__dirname, '../assets/mermaid-init.js'), 'utf8');

function harness() {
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
    MutationObserver:class {observe() {}}, matchMedia:() => ({matches:false,addEventListener(){}}),
    getComputedStyle:() => ({getPropertyValue:() => '',fontFamily:'system-ui'}),
    wbDocMermaid:fn => { context.deferred = fn; }};
  context.window=context;
  const ctx=vm.createContext(context);
  const source=viewSource.replace('  global.WsView = {', '  global.helpers={preprocessDsl,parseTagAttrs,declaredFlowIds,prepareMermaidSource,diagramType,safeURL,enqueueMermaid,normalizeTone,VIEW_I18N,viewT,SVG_SAFE_TAGS,SVG_SAFE_ATTRS,DANGEROUS_TAGS,assignSourceLocators,validAct,isChipEvent};\n  global.WsView = {');
  return {ctx,view:()=>vm.runInContext(source,ctx),static:()=>vm.runInContext(staticSource,ctx)};
}

test('pure state grammar including not-empty, conjunction and disjunction', () => {
  const h=harness();h.view();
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

test('flow IDs come from endpoints, ampersand lists, shapes, classes and subgraphs only', () => {
  const h=harness();h.view();const f=h.ctx.helpers;
  const source='flowchart LR\nA-->B\nC&D-->E\nF[label]\nG(round)\nH{choice}\nI:::blue\nsubgraph Group [Title]\nJ\nend\nclick Typo callback\nstyle Styled fill:red\nclassDef Classed fill:red\nclass Phantom blue\nlinkStyle 0 stroke:red';
  const ids=Array.from(f.declaredFlowIds(source)).sort();
  assert.deepEqual(ids,['A','B','C','D','E','F','G','Group','H','I','J'].sort());
  const prepared=f.prepareMermaidSource(source,[{id:'A',w:180,h:60},{id:'Typo',w:180,h:60}]);
  assert.match(prepared,/data-wsv-node='A'/);
  assert.doesNotMatch(prepared,/data-wsv-node='Typo'/);
  const native='classDiagram\nclass A';
  assert.equal(f.prepareMermaidSource(native,[{id:'A',w:180,h:60}]),native);
});

test('declaration endpoints exclude labels and retain numeric, Unicode and chained IDs',()=>{
  const h=harness();h.view();const f=h.ctx.helpers;
  for(const source of [
    'flowchart LR\nA -- sends --> B -- returns --> C',
    'flowchart LR\nA--sends-->B-->C',
    'flowchart LR; A -->|sends| B; B---C',
    'flowchart LR\nA["sends; not a node"] --> B:::blue\nB -. returns .-> C',
  ]) assert.deepEqual(Array.from(f.declaredFlowIds(source)).sort(),['A','B','C'],source);
  const source='flowchart LR\n1 -- sends --> 2\n노드[Label]-->3';
  assert.deepEqual(Array.from(f.declaredFlowIds(source)).sort(),['1','2','3','노드'].sort());
  const prepared=f.prepareMermaidSource(source,[{id:'1',w:180,h:60},{id:'sends',w:180,h:60}]);
  assert.match(prepared,/data-wsv-node='1'/);assert.doesNotMatch(prepared,/data-wsv-node='sends'/);
});

test('URL schemes cannot hide active content in controls or whitespace', () => {
  const h=harness();h.view();const safe=h.ctx.helpers.safeURL;
  for(const url of ['javascript:alert(1)','JaVa\nScRiPt:alert(1)','data:image/svg+xml,x','vbscript:x','file:///secret']) assert.equal(safe(url),false,url);
  for(const url of ['https://example.test/x','#item-123','/image.png','image.png','mailto:x@y.test']) assert.equal(safe(url),true,url);
});

test('both script orders share one evaluation-time lock; re-evaluation retains pending work and config',async () => {
  for(const order of ['view-first','static-first']) {
    const h=harness();
    if(order==='view-first'){h.view();h.static();}else{h.static();h.view();}
    const shared=h.ctx.__wbMermaid, config=shared.config;
    assert.equal(typeof config,'function');
    assert.equal(h.ctx.mermaid.startOnLoad,false,'library auto-loader must never bypass the hidden gate');
    const calls=[];
    let release;
    const gate=new Promise(r=>release=r);
    const first=h.ctx.helpers.enqueueMermaid(async()=>{calls.push('view-init');await gate;calls.push('view-render');});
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

test('runtime keeps wheel propagation and calm focus styling',()=>{
  const wheel = viewSource.match(/viewport\.addEventListener\("wheel", function \(ev\) \{([\s\S]*?)\n      \}, \{ passive: false \}\);/);
  assert(wheel, 'focused diagram wheel handler');
  for (const focusedMode of [false, true]) {
    const calls = [];
    const context = { focusedMode, Math,
      viewport: { clientHeight: 800, getBoundingClientRect: () => ({ left: 0, top: 0 }) },
      zoomCamera: () => calls.push('zoom'),
      ev: { deltaY: -100, deltaMode: 0, clientX: 400, clientY: 200, preventDefault: () => calls.push('prevent') } };
    vm.runInNewContext('(function(ev){' + wheel[1] + '})(ev)', context);
    assert.deepEqual(calls, focusedMode ? ['prevent', 'zoom'] : [], 'inline wheel stays native; fullscreen zooms');
  }
  const css=fs.readFileSync(path.join(__dirname,'../assets/ws-view.css'),'utf8');
  assert.doesNotMatch(css,/filter:\s*drop-shadow|text-shadow:\s*0 0/i);
  assert.match(css,/opacity:\s*0\.60/);
  for(const token of ['bg','fg','card','muted','muted-fg','primary','primary-fg','ok','warn','warn-ink','fail','hot','ph-think']) {
    assert.ok((css.match(new RegExp('--wb-'+token+':','g'))||[]).length>=2,token);
  }
});

test('raw DSL attributes decode entities once and preserve inert literal markup', () => {
  const h=harness(); h.view();
  const attrs=h.ctx.helpers.parseTagAttrs('title="&lt;ws:view&gt; &amp; &quot;x&quot; &#39;y&#39; &#60; &#x3E;" summary="&amp;lt;script&amp;gt;" subtitle="<b>literal</b>"');
  assert.equal(attrs.title, '<ws:view> & "x" \'y\' < >');
  assert.equal(attrs.summary, '&lt;script&gt;');
  assert.equal(attrs.subtitle, '<b>literal</b>');
});


test('article tone aliases normalize and translated chrome has an English fallback', () => {
  const h=harness();h.view();const f=h.ctx.helpers;
  for(const [alias,tone] of Object.entries({danger:'red',accent:'blue',ok:'green',warn:'amber'})) {
    assert.equal(f.normalizeTone(alias),tone);
    assert.equal(f.normalizeTone('  '+alias.toUpperCase()+'  '),tone);
  }
  for(const tone of ['blue','amber','green','purple','red','muted','default']) assert.equal(f.normalizeTone(tone),tone);
  assert.equal(f.normalizeTone('injected class'),'default');
  assert.equal(f.normalizeTone(null,'blue'),'blue');
  for(const [key,value] of Object.entries(f.VIEW_I18N)) assert.equal(f.viewT(key),value);
  assert.equal(f.viewT('unknown {0}/{1}',3,7),'unknown 3/7');
  h.ctx.wsT=key=>key;
  assert.equal(f.viewT('js.wb.view.term.close'),'Close','missing locale key falls back');
  h.ctx.wsT=()=>'';
  assert.equal(f.viewT('js.wb.view.term.close'),'Close','empty locale falls back');
  h.ctx.wsT=key=>key==='js.wb.view.term.close'?'닫기':key;
  assert.equal(f.viewT('js.wb.view.term.close'),'닫기');
});

function cssRules(source) {
  return [...source.replace(/\/\*[\s\S]*?\*\//g,'').matchAll(/([^{}]+)\{([^{}]*)\}/g)]
    .map(([,selector,body])=>({selector:selector.trim(),body}));
}

test('prose fills CJK measure', () => {
  const files=['../assets/ws-view.css','../assets/page-items.css','../../wsdashboard/assets/dashboard-conversation.css'];
  const rules=files.flatMap(file=>cssRules(fs.readFileSync(path.join(__dirname,file),'utf8')));
  for(const {selector,body} of rules) {
    // Tables have their own bounded layout; prose may not use a Latin measure.
    if(/\.md(?![\w-])|\.wsv-(?:art-root|beat-prose-box|deep-rail|callout)(?![\w-])/.test(selector) &&
       !/\b(?:td|th)\b/.test(selector)) assert.doesNotMatch(body,/max-width\s*:[^;{}]*[\d.]ch\b/i,selector);
  }
  assert(rules.some(r=>r.selector==='.msg .bub.md'&&/word-break:\s*keep-all/.test(r.body)));
});

test('inline SVG uses a narrow shape and attribute allowlist', () => {
  const h=harness();h.view();const f=h.ctx.helpers;
  for(const tag of ['svg','g','path','circle','ellipse','rect','line','polyline','polygon','text','tspan']) assert(f.SVG_SAFE_TAGS.has(tag),tag);
  for(const tag of ['foreignobject','script','image','use','a','animate','set']) assert(!f.SVG_SAFE_TAGS.has(tag),tag);
  assert(f.DANGEROUS_TAGS.has('foreignobject'),'discard foreignObject subtree');
  for(const attr of ['viewbox','d','cx','fill','stroke-width','stroke-dasharray','font-size','text-anchor','transform']) assert(f.SVG_SAFE_ATTRS.test(attr),attr);
  for(const attr of ['href','xlink:href','style','onclick','onload','onerror','srcdoc']) assert(!f.SVG_SAFE_ATTRS.test(attr),attr);
  assert.match(viewSource,/if \(DANGEROUS_TAGS\.has\(tag\)\) return null/);
  assert.match(viewSource,/if \(svgTag\) return;/,'SVG URL attributes are never copied');
});


test('term block bodies stay outside the HTML parser until compiled as definitions', () => {
  const h=harness();h.view();
  const body='<p>definition</p><svg viewBox="0 0 10 10"><circle r="2"/></svg>';
  const p=h.ctx.helpers.preprocessDsl('<p>before <v:term label="term">'+body+'</v:term> after</p><v:mermaid>flowchart LR; A-->B<v:node for="A"><v:term label="nested">detail</v:term></v:node></v:mermaid>');
  assert.deepEqual(Array.from(p.termBodies),[body]);
  assert.match(p.html,/<p>before <v:term label="term" data-wsv-term-idx="0"><\/v:term> after<\/p>/);
  assert.doesNotMatch(p.html,/<svg|definition/);
  assert.match(p.mmdBlocks[0].nodes[0].detailHtml,/<v:term label="nested">detail<\/v:term>/);

  // Self-closing terms and quoted '>' attributes must not swallow following terms or text.
  const sc=h.ctx.helpers.preprocessDsl('<p>Self <v:term label="a" title="x > 0" formula="x^2" data-wsv-term-idx="0"/> text <v:term label="b" title="p > q"><p>def</p></v:term> end</p>');
  assert.deepEqual(Array.from(sc.termBodies),['<p>def</p>']);
  assert.equal(sc.html,'<p>Self <v:term label="a" title="x > 0" formula="x^2"></v:term> text <v:term label="b" title="p > q" data-wsv-term-idx="0"></v:term> end</p>');
});

test('dark view emphasis follows semantic tokens without neon overrides', () => {
  const css = fs.readFileSync(path.join(__dirname, '../assets/ws-view.css'), 'utf8');
  assert.doesNotMatch(css, /#(?:ff9da2|9dc5ff|8ee09a|f3c87b|cfb7ff|111317|1a1c22|262930)\b/i);
  for (const theme of [':root[data-theme="dark"]', ':root:not([data-theme="light"])']) {
    assert.ok(css.includes(theme + ' :is(.wsv-card.wsv-interactive:hover, .wsv-tile:hover) {\n  transform: none;'));
    assert.ok(css.includes(theme + ' .wsv-em-red {\n  background: color-mix(in srgb, var(--wsv-red) 11%, transparent);'));
  }
});

test('nested code inside view emphasis resets the code chip styling', () => {
  const css = fs.readFileSync(path.join(__dirname, '../assets/ws-view.css'), 'utf8');
  assert.ok(css.includes('.wsv-em code {\n  padding: 0;\n  background: transparent;\n  border-radius: 0;\n  color: inherit;\n  font-weight: inherit;\n}'));
});

test('nested lists inside scannable lists and card bodies avoid duplicate custom markers', () => {
  const css=fs.readFileSync(path.join(__dirname,'../assets/ws-view.css'),'utf8');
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

test('camera and fullscreen VIEW_I18N keys resolve and focusDiagram handles rejection cleanly', async () => {
  const h = harness();
  h.view();
  const f = h.ctx.helpers;
  for (const key of [
    'js.wb.view.cam.reset',
    'js.wb.view.cam.reset_title',
    'js.wb.view.cam.zoomout',
    'js.wb.view.cam.fit',
    'js.wb.view.cam.fit_title',
    'js.wb.view.cam.zoomin',
    'js.wb.view.cam.expand',
    'js.wb.view.cam.fullscreen',
    'js.wb.view.cam.exit_fullscreen',
  ]) {
    assert.ok(Object.prototype.hasOwnProperty.call(f.VIEW_I18N, key), key);
    assert.equal(f.viewT(key), f.VIEW_I18N[key], key);
  }

  // Exercise focusDiagram rejection handling and doc-frame diagram-init catch path.
  const rootClasses = new Set();
  const makeClassList = (set) => ({
    add: (c) => set.add(c),
    remove: (c) => set.delete(c),
    contains: (c) => set.has(c),
  });
  const docEl = {
    getAttribute: () => 'dark',
    classList: makeClassList(rootClasses),
  };
  const makeNode = (tag) => {
    const classes = new Set();
    const children = [];
    const detach = (c) => {
      if (c.parentNode && c.parentNode.children) {
        const idx = c.parentNode.children.indexOf(c);
        if (idx !== -1) c.parentNode.children.splice(idx, 1);
      }
    };
    return {
      tagName: tag,
      style: {},
      classList: makeClassList(classes),
      children,
      parentNode: null,
      get nextSibling() {
        if (!this.parentNode || !this.parentNode.children) return null;
        const i = this.parentNode.children.indexOf(this);
        return i >= 0 && i + 1 < this.parentNode.children.length ? this.parentNode.children[i + 1] : null;
      },
      setAttribute() {},
      getAttribute() { return ''; },
      hasAttribute() { return false; },
      appendChild(c) { detach(c); c.parentNode = this; children.push(c); return c; },
      insertBefore(c, ref) {
        detach(c);
        c.parentNode = this;
        if (!ref) {
          children.push(c);
          return c;
        }
        const idx = children.indexOf(ref);
        if (idx === -1) throw new Error('NotFoundError');
        children.splice(idx, 0, c);
        return c;
      },
      querySelectorAll: () => [],
      querySelector: () => null,
      addEventListener() {},
      removeEventListener() {},
    };
  };
  const beforeShell = makeNode('p');
  const shellEl = makeNode('div');
  const afterShell = makeNode('p');
  const viewEl = makeNode('div');
  const beforeView = makeNode('p');
  const afterView = makeNode('p');
  const mountParent = makeNode('div');
  mountParent.appendChild(beforeView);
  mountParent.appendChild(viewEl);
  mountParent.appendChild(afterView);
  viewEl.appendChild(beforeShell);
  viewEl.appendChild(shellEl);
  viewEl.appendChild(afterShell);
  const bodyEl = makeNode('body');
  const ctx2 = vm.createContext({
    document: {
      documentElement: docEl,
      body: bodyEl,
      querySelectorAll: (sel) => sel === '.wsv-canvas-shell' ? [shellEl] : [],
      createElement: (tag) => makeNode(tag),
      getElementById: () => null,
      addEventListener() {},
      removeEventListener() {},
    },
    console,
    Promise,
    Set,
    setTimeout,
    mermaid: { startOnLoad: false },
    MutationObserver: class { observe() {} },
    matchMedia: () => ({ matches: false, addEventListener() {} }),
    getComputedStyle: () => ({ getPropertyValue: () => '', fontFamily: 'system-ui' }),
  });
  ctx2.window = ctx2;
  const instrumented = viewSource.replace(
    '  global.WsView = {',
    '  global.__testActiveViews = activeViews;\n  global.WsView = {'
  );
  vm.runInContext(instrumented, ctx2);
  ctx2.__testActiveViews.push({
    el: viewEl,
    state: {},
    diagrams: [{ el: shellEl, focus: () => Promise.reject(new Error('focus boom')) }],
    ready: Promise.resolve(),
    sync() {},
  });
  const ok = await ctx2.WsView.focusDiagram({ diagramIndex: 0 });
  assert.equal(ok, false);
  assert.equal(rootClasses.has('wsv-focused'), false);
  assert.equal(viewEl.classList.contains('wsv-focus-root'), false);
  assert.equal(shellEl.classList.contains('wsv-focused-diagram'), false);
  assert.deepEqual(viewEl.children, [beforeShell, shellEl, afterShell], 'shell restored to exact original sibling order');
  assert.deepEqual(mountParent.children, [beforeView, viewEl, afterView], 'viewEl restored to exact original sibling order');
  assert.equal(bodyEl.children.length, 0, 'viewEl removed from document.body');
  assert.equal(shellEl.parentNode, viewEl);
  assert.equal(viewEl.parentNode, mountParent);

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
  const css = fs.readFileSync(path.join(__dirname, '../assets/ws-view.css'), 'utf8');
  for (const selector of ['wsv-cam-viewport', 'wsv-zoom-overlay']) {
    const rule = css.match(new RegExp('\.' + selector + ' \{([^}]+)'))[1];
    assert.match(rule, /user-select: none/);
    assert.match(rule, /-webkit-user-select: none/);
  }
  for (const event of ['selectstart', 'dragstart']) {
    assert(viewSource.includes('viewport.addEventListener("' + event + '", function (ev) { ev.preventDefault(); })'));
  }
  assert.match(viewSource, /viewport.addEventListener\("mousedown",[\s\S]*?focusShell\(\);\s*ev.preventDefault\(\)/);
});

test('kv scalar rows stay horizontal and body values stack only when compiled children exist', () => {
  const branch = viewSource.slice(viewSource.indexOf('      if (tag === "v:kv")'), viewSource.indexOf('      if (tag === "v:trigger")'));
  const element = () => ({className:'',childNodes:[],appendChild(n){this.childNodes.push(n);},
    classList:{add(name){this.owner.className+=' '+name;}}});
  const doc = {createElement(){const el=element();el.classList.owner=el;return el;}};
  const compile = new Function('el','doc','compileChildren','toneClass','const tag="v:kv";'+branch);
  for(const [attrs,children,block,value] of [
    [{k:'LEO',v:'7.8 km/s',mono:''},['ignored'],false,'7.8 km/s'],
    [{k:'Details'},['long first line','second line'],true,undefined],
    [{label:'Alias',value:'scalar'},['ignored'],false,'scalar'],
    [{k:'Empty v',v:''},['body'],true,undefined],
    [{k:'Fallback',v:'',value:'scalar'},['ignored'],false,'scalar'],
    [{k:'Empty'},[],false,undefined],
  ]) {
    const src={getAttribute:k=>attrs[k]??null,hasAttribute:k=>Object.hasOwn(attrs,k)};
    const row=compile(src,doc,(_,dest)=>children.forEach(x=>dest.appendChild(x)),x=>'wsv-tone-'+x);
    assert.equal(row.className.includes('wsv-kv-block'),block,JSON.stringify(attrs));
    assert.equal(row.childNodes[1].textContent,value);
    if(block) assert.deepEqual(row.childNodes[1].childNodes,children);
  }
  const rules=cssRules(fs.readFileSync(path.join(__dirname,'../assets/ws-view.css'),'utf8'));
  const body=selector=>rules.find(r=>r.selector===selector).body;
  assert.match(body('.wsv-kv'),/justify-content: space-between/);
  assert.match(body('.wsv-kv'),/align-items: baseline/);
  assert.match(body('.wsv-kv-v'),/text-align: right/);
  assert.match(body('.wsv-kv.wsv-kv-block'),/flex-direction: column; align-items: stretch; gap: 4px/);
  assert.match(body('.wsv-kv.wsv-kv-block .wsv-kv-v'),/text-align: left/);
});

test('flowchart 3-tier node sizing defaults to 340px, honors explicit w and treats h as minimum floor', () => {
  const h = harness();
  h.view();
  const f = h.ctx.helpers;
  const src = `<v:mermaid>
flowchart LR
  A --> B --> C --> D --> E
  <v:node for="A" title="Rich" summary="Line two"><p>Body</p></v:node>
  <v:node for="B" title="Summary only" summary="Line two"/>
  <v:node for="C" title="Title only"/>
  <v:node for="D" title="Wide floor" w="420" h="260"><p>Short</p></v:node>
  <v:node for="E" title="Narrow clamped" w="90" h="40"><p>Body</p></v:node>
</v:mermaid>`;
  const prep = f.preprocessDsl(src);
  assert.equal(prep.mmdBlocks.length, 1);
  const byId = Object.fromEntries(prep.mmdBlocks[0].nodes.map(n => [n.id, n]));
  assert.deepEqual({ explicitW: byId.A.explicitW, explicitH: byId.A.explicitH, w: byId.A.w, h: byId.A.h }, { explicitW: 0, explicitH: 0, w: 340, h: 140 });
  assert.deepEqual({ explicitW: byId.B.explicitW, explicitH: byId.B.explicitH, w: byId.B.w, h: byId.B.h }, { explicitW: 0, explicitH: 0, w: 340, h: 74 });
  assert.deepEqual({ explicitW: byId.C.explicitW, explicitH: byId.C.explicitH, w: byId.C.w, h: byId.C.h }, { explicitW: 0, explicitH: 0, w: 340, h: 52 });
  assert.deepEqual({ explicitW: byId.D.explicitW, explicitH: byId.D.explicitH, w: byId.D.w, h: byId.D.h }, { explicitW: 420, explicitH: 260, w: 420, h: 260 });
  assert.deepEqual({ explicitW: byId.E.explicitW, explicitH: byId.E.explicitH, w: byId.E.w, h: byId.E.h }, { explicitW: 90, explicitH: 40, w: 160, h: 140 });

  const prepared = f.prepareMermaidSource(prep.mmdBlocks[0].source, prep.mmdBlocks[0].nodes);
  assert.match(prepared, /data-wsv-node='A' style='display:block;width:284px;height:112px;'/);
  assert.match(prepared, /data-wsv-node='D' style='display:block;width:364px;height:232px;'/);
  assert.match(prepared, /data-wsv-node='E' style='display:block;width:104px;height:112px;'/);
});

test('flowchart Option A 3-tier CSS removes clipping/cues and retires flowchart detail panels in runtime', () => {
  const css = fs.readFileSync(path.join(__dirname, '../assets/ws-view.css'), 'utf8');
  const rules = cssRules(css);
  const body = selector => {
    const found = rules.find(r => r.selector === selector);
    assert.ok(found, 'missing selector ' + selector);
    return found.body;
  };
  assert.doesNotMatch(css, /\.wsv-tile-cue\b/, 'chevron cue retired from CSS');
  assert.doesNotMatch(viewSource, /wsv-tile-cue/, 'chevron cue retired from JS');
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
  assert.match(viewSource, /var useDetailPanel = !flow && !hasBeats && hasDetailNodes;/);
  assert.match(viewSource, /var tile = doc\.createElement\("div"\);\s*tile\.className = "wsv-tile " \+ toneClass\(n\.tone\);\s*tile\.setAttribute\("role", "button"\);\s*tile\.setAttribute\("tabindex", "0"\);/);
  assert.match(viewSource, /t\.closest\("a\[href\], button, input, textarea, select, summary"\)/);
  assert.doesNotMatch(viewSource, /if \(renderPending && hasUsableLayout\(\) && degenerateRetries < 3\) \{\s*return renderDiagram\(\);/, 'nested renderDiagram must not run inside enqueueMermaid lock');
  assert.match(viewSource, /retryAfterQueue = true;[\s\S]*?\}\)\.then\(function \(\) \{[\s\S]*?if \(retryAfterQueue && renderPending && hasUsableLayout\(\) && degenerateRetries < 3\) \{\s*return renderDiagram\(\);/);
  assert.match(viewSource, /if \(needsHeightRelayout\) \{\s*if \(heightSettleRetries < 3\) \{\s*heightSettleRetries\+\+;\s*renderPending = true;\s*\}\s*\} else \{\s*heightSettleRetries = 0;\s*\}/);
});

test('Mermaid height initializes a usable pixel floor and preserves positive numeric overrides', () => {
  const start = viewSource.indexOf('      var canvasH =');
  const end = viewSource.indexOf('      var reducedMotion', start);
  const parse = new Function('spec', 'hasBeats', viewSource.slice(start, end) + ';return {canvasH, autoHeight};');
  for (const beats of [false, true]) {
    for (const height of [undefined, '', 'auto', ' AuTo ', 'nope', '0', '-40', '0px']) {
      assert.deepEqual(parse({attrs:{height}}, beats), {canvasH:beats ? 440 : 360, autoHeight:true}, String(height));
    }
    for (const height of ['480', '480px', ' 480px ', '1', '900']) {
      assert.deepEqual(parse({attrs:{height}}, beats), {canvasH:parseInt(height, 10), autoHeight:false}, height);
    }
  }
  const css = fs.readFileSync(path.join(__dirname, '../assets/ws-view.css'), 'utf8');
  for (const rule of cssRules(css).filter(r => r.selector.includes('.wsv-has-beats') && /height:/.test(r.body))) {
    assert.doesNotMatch(rule.body, /\dvh/, 'beat sizing stays independent of iframe viewport: ' + rule.selector);
  }
});

function makeDomNode(tag, attrs = {}, text = null) {
  if (text !== null) {
    return { nodeType: 3, textContent: text, data: text, parentNode: null };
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

test('ws-view locator mapping, server-only data-wsv-diff consumption, and reverse-order queueing', () => {
  // Verify assignSourceLocators matches Go's ws_view_diff.go traversal (counting dropped scripts & unknown wrappers).
  const h = harness();
  h.view();
  const rootTree = buildTree({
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
              { tag: 'v:card', attrs: { title: 'After script', 'data-wsv-diff': '{"items":[{"k":"mod","loc":""}]}' }, children: [{ tag: 'p', children: ['ok'] }] },
            ]
          },
          {
            tag: 'v:tabs', children: [
              { tag: 'v:tab', attrs: { value: 'a', label: 'A' }, children: [{ tag: 'p', children: ['Tab A'] }] },
            ]
          },
          {
            tag: 'v:drawer', attrs: { title: 'More', when: 'open' }, children: [{ tag: 'p', children: ['Inside drawer'] }]
          },
        ]
      }
    ]
  });
  const locMap = h.ctx.helpers.assignSourceLocators(rootTree);
  const article = rootTree.children[0];
  const beat = article.children[0];
  const lead = beat.children[0];
  const ul = beat.children[1];
  const unknown = article.children[1];
  const card = unknown.children[1];
  const tabs = article.children[2];
  const tabA = tabs.children[0];
  const drawer = article.children[3];
  assert.equal(locMap.get(rootTree), '');
  assert.equal(locMap.get(article), 'v:article[0]');
  assert.equal(locMap.get(beat), 'v:article[0]/v:beat[0]');
  assert.equal(locMap.get(lead), 'v:article[0]/v:beat[0]/v:lead[0]');
  assert.equal(locMap.get(ul.children[1]), 'v:article[0]/v:beat[0]/ul[0]/li[1]');
  assert.equal(locMap.get(unknown.children[0]), 'v:article[0]/x-unknown[0]/script[0]');
  assert.equal(locMap.get(card), 'v:article[0]/x-unknown[0]/v:card[0]');
  assert.equal(locMap.get(tabs), 'v:article[0]/v:tabs[0]');
  assert.equal(locMap.get(tabA), 'v:article[0]/v:tabs[0]/v:tab[0]');
  assert.equal(locMap.get(drawer), 'v:article[0]/v:drawer[0]');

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
      createElement: tag => makeDomNode(tag),
      createElementNS: (_, tag) => makeDomNode(tag),
      createTextNode: text => makeDomNode('', {}, text),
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
      MutationObserver: class { observe() {} },
      matchMedia: () => ({ matches: false, addEventListener() {} }),
      getComputedStyle: () => ({ getPropertyValue: () => '', fontFamily: 'system-ui' }),
      wbPanelDiff: withPanelDiff ? {
        registerView(src, mount, items) { registered.push({ src, mount, items }); },
        rebind(src, mount) { rebinds.push({ src, mount }); },
        relayout() {},
      } : undefined,
    });
    ctx.window = ctx;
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

function actionView({token = 'server-token', trust = 'server-token', tag = 'span', attrs = {}} = {}) {
  const h = harness();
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
  Object.assign(h.ctx.document, {
    body:makeDomNode('body'), createElement:tag => makeDomNode(tag),
    createElementNS:(_,tag) => makeDomNode(tag), createTextNode:text => makeDomNode('',{},text),
    createDocumentFragment:() => ({nodeType:11,childNodes:[],appendChild(c){this.childNodes.push(c);return c;}}),
    querySelectorAll:() => [script], addEventListener(){}, removeEventListener(){},
  });
  h.ctx.DOMParser = class { parseFromString() { return {body}; } };
  h.view();
  return {h, action, clone:script.nextElementSibling.children[0].children[0]};
}

test('trusted ws:act clones its attributes, tone, label and SVG cue without exposing provenance', () => {
  const {clone} = actionView();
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

test('forged ws:act loses action attributes, all action classes and SVG cues', () => {
  for (const options of [
    {trust:null}, {trust:'wrong'}, {token:null}, {token:''},
    {attrs:{role:'link'}}, {attrs:{tabindex:'-1'}}, {attrs:{'data-ws-act':'Bad.action'}},
    {tag:'button',trust:null,attrs:{type:'button'}}, {tag:'button',attrs:{type:'button'}},
    {attrs:{'data-ws-act-params':'null'}}, {attrs:{'data-ws-act-params':'[]'}},
    {attrs:{'data-ws-act-params':'{"a":1}'}}, {attrs:{'data-ws-act-params':'{'}},
    {attrs:{'data-ws-act-params':JSON.stringify({a:'😀'.repeat(256)})}},
  ]) {
    const {clone} = actionView(options);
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

test('validAct checks provenance and shape, and chip guards recognize action descendants', () => {
  const {h,action} = actionView();
  const {validAct,isChipEvent} = h.ctx.helpers;
  assert.equal(validAct(action,'server-token'),true);
  assert.equal(validAct(null,'server-token'),false);
  assert.equal(validAct(action,undefined),false);
  const anchor = makeDomNode('a',{'data-ws-act-trust':'server-token',class:'wsact'});
  assert.equal(validAct(anchor,'server-token'),false);
  // Absent params is an allowed empty payload.
  const noParams = makeDomNode('span',{role:'button',tabindex:'0',class:'wsact','data-ws-act':'document.focus','data-ws-act-trust':'server-token'});
  assert.equal(validAct(noParams,'server-token'),true);
  for (const target of [action,action.children[0],action.children[0].children[0].children[0],makeDomNode('a',{class:'wbref'})]) {
    assert.equal(isChipEvent({target}),true);
  }
  assert.equal(isChipEvent({target:makeDomNode('p')}),false);
  assert.equal(isChipEvent({target:null}),false);
});

test('inline action cues stay outside canvas pointer pan and tile activation', () => {
  for (const type of ['mousedown','pointerdown']) {
    const start = viewSource.indexOf('viewport.addEventListener("' + type + '", function (ev) {');
    const body = viewSource.slice(viewSource.indexOf('{',start)+1,viewSource.indexOf('\n      });',start));
    assert.notEqual(start,-1);
    for (const target of ['.wsact','.wbref','button']) {
      let focused = 0, prevented = 0;
      const ev = {button:0,target:{closest(selector){return selector.split(', ').includes(target) ? {} : null;}},
        preventDefault(){prevented++;}};
      new Function('ev','focusShell',body)(ev,()=>focused++);
      assert.equal(focused,0,type+' '+target);
      assert.equal(prevented,0,type+' '+target);
    }
  }
  const start = viewSource.indexOf('        function isInteractiveDescendant(ev) {');
  const body = viewSource.slice(viewSource.indexOf('{',start)+1,viewSource.indexOf('\n        }',start));
  const h = harness(); h.view();
  const isInteractive = new Function('ev','isChipEvent','tile',body);
  const action = makeDomNode('span',{role:'button',tabindex:'0',class:'wsact'});
  const label = makeDomNode('span',{class:'wsact-lbl'}); action.appendChild(label);
  assert.equal(isInteractive({target:label},h.ctx.helpers.isChipEvent,makeDomNode('div')),true);
});
