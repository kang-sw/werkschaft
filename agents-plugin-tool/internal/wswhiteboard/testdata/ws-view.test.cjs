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
  const context = {document:doc, console, Promise, Set, setTimeout, mermaid:{startOnLoad:true},
    MutationObserver:class {observe() {}}, matchMedia:() => ({matches:false,addEventListener(){}}),
    getComputedStyle:() => ({getPropertyValue:() => '',fontFamily:'system-ui'}),
    wbDocMermaid:fn => { context.deferred = fn; }};
  context.window=context;
  const ctx=vm.createContext(context);
  const source=viewSource.replace('  global.WsView = {', '  global.helpers={parseTagAttrs,declaredFlowIds,prepareMermaidSource,diagramType,safeURL,enqueueMermaid};\n  global.WsView = {');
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
  assert.doesNotMatch(viewSource,/addEventListener\(\s*["']wheel["']/);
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
