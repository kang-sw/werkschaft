// Real Chromium scheduling/DOM with controlled yield gates. Only private entry
// points are exposed in the served fixture; production scheduling is unchanged.
const assert = require('node:assert/strict');
const {applyDefaultTimeouts} = require('../../wstestutil/js/testwait.cjs');
const {chromium} = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base] = process.argv.slice(2);

function probe() {
  if (window === top) return;
  const p = window.__p = {task:0, frame:0, frameTime:null, hold:'', held:[], spans:[]};
  const classify = stack => /yieldTask/.test(stack) ? 'boot' : /stubYield/.test(stack) ? 'board' : /enhance/.test(stack) ? 'history' : '';
  const run = (kind, fn, args, frameTime) => {
    const call = () => {
      if (frameTime === undefined || frameTime !== p.frameTime) {
        p.task++;
        if (frameTime !== undefined) {p.frameTime=frameTime; p.frame++;}
      }
      return fn(...args);
    };
    if (kind && p.hold === kind) p.held.push({kind, call}); else call();
  };
  const timeout = window.setTimeout.bind(window), raf = window.requestAnimationFrame.bind(window);
  window.setTimeout = (fn, ms, ...args) => {
    const kind = fn.name === 'openMissing' ? 'terminal' : classify(new Error().stack || '');
    return timeout(() => run(kind, fn, args), ms);
  };
  window.requestAnimationFrame = fn => {
    const kind = classify(new Error().stack || '');
    return raf(t => run(kind, fn, [t], t));
  };
  const NativeChannel = window.MessageChannel;
  window.MessageChannel = function () {
    const channel = new NativeChannel(), kind = classify(new Error().stack || '');
    const descriptor = Object.getOwnPropertyDescriptor(MessagePort.prototype, 'onmessage');
    Object.defineProperty(channel.port1, 'onmessage', {
      set(fn) { descriptor.set.call(this, e => run(kind, fn.bind(this), [e])); }
    });
    return channel;
  };
  p.release = () => {p.hold = ''; p.held.splice(0).forEach(h => h.call());};

}

(async () => {
  const browser = await chromium.launch({headless:true});
  try {
    const context = await browser.newContext({viewport:{width:1600,height:1000}});
    applyDefaultTimeouts(context);
    await context.addInitScript(probe);
    const tab = await context.newPage(), errors = [], consoleErrors = [];
    tab.on('console', m => { if (m.type() === 'error') consoleErrors.push(m.text()); });
    tab.on('pageerror', e => errors.push(e.stack || e.message));
    // The fixture exports closures without replacing any implementation.
    await tab.route(/\/s\/[^/]+\.js$/, async route => {
      const response = await route.fetch();
      let body = await response.text();
      body = body.replace('  function fetchHistoryPage(opts) {',
        `  window.__phase2 = {
          history:fetchHistoryPage,
          stubs:() => boardStubs().filter(s => !virtualEvictedMeta.has(topicKey(s))),
          evicted:() => Array.from(virtualEvictedMeta.keys()),
          canonical:() => boardRendered,
          settled:() => {
            const s=stubState;
            return s && !s.load && !s.want.size && !s.queue.length && !s.mount.length && !s.settle && !s.reconcile;
          }
        };
        function fetchHistoryPage(opts) {`);
      body = body.replace('  function reconcile(saved) {\n    var seq = ++listSeq',
        '  window.__terminalReconcile = reconcile;\n  function reconcile(saved) {\n    var seq = ++listSeq');
      await route.fulfill({response, body});
    });
    await tab.route('**/__loaf_host', route => route.fulfill({contentType:'text/html',body:'<!doctype html><body></body>'}));
    // Terminal-list reconciliation is driven by a deterministic daemon response;
    // the existing terminal-chat-tabs suite separately exercises real PTYs.
    let terminalLists=false;
    await tab.route(/\/s\/[^/]+\/terminals(?:\?.*)?$/, route => {
      const id = new URL(route.request().url()).pathname.split('/')[2];
      return route.fulfill({json:{terminals:Array.from({length:terminalLists ? 4 : 0}, (_, i) => ({id:id+'-term-'+i,cwd:'/',started_at:100+i})),orphans:[]}});
    });
    await tab.routeWebSocket(/\/terminals\/.*\/ws/, socket => {
      socket.onMessage(() => {});
    });
    await tab.goto(base+'/__loaf_host');
    await tab.evaluate(() => {
      window.loafs=[];
      window.longTasks=[];
      new PerformanceObserver(list => {
        for (const e of list.getEntries()) loafs.push({duration:e.duration,blocking:e.blockingDuration,
          scripts:e.scripts.map(s => ({duration:s.duration,forced:s.forcedStyleAndLayoutDuration,invoker:s.invoker}))});
      }).observe({type:'long-animation-frame'});
      try {
        new PerformanceObserver(list => {
          for (const e of list.getEntries()) longTasks.push(e.duration);
        }).observe({type:'longtask'});
      } catch (_) {}
      window.messages = [];
      addEventListener('message', e => {if (e.data?.wsShell === 'swapped') messages.push(e.data);});
      const f = document.createElement('iframe'); f.id='f';
      f.style.cssText='position:absolute;inset:0;width:100%;height:100%;border:0';
      f.src='/s/livesession?frame=1'; document.body.append(f);
    });
    const cdp=await context.newCDPSession(tab), traceEvents=[];
    cdp.on('Tracing.dataCollected', d => traceEvents.push(...d.value));
    await cdp.send('Tracing.start',{categories:'devtools.timeline,disabled-by-default-devtools.timeline',transferMode:'ReportEvents'});
    const f = await (await tab.locator('#f').elementHandle()).contentFrame();
    try {
      await f.waitForFunction(() => window.__phase2 && window.WsJank && window.WsBoardViewport?.ready());
    } catch (error) {
      const readiness = await f.evaluate(() => ({
        url: location.href, documentState: document.readyState,
        phase2: !!window.__phase2, jank: !!window.WsJank,
        viewport: !!window.WsBoardViewport, ready: window.WsBoardViewport?.ready(),
        scripts: Array.from(document.scripts, s => s.src)
      }));
      console.error('Initial iframe bootstrap diagnostic '+JSON.stringify({readiness, errors, consoleErrors}));
      throw error;
    }
    await tab.evaluate(() => document.getElementById('f').contentWindow.postMessage({wsShell:'shown',shown:true},location.origin));
    await f.evaluate(() => {
      const p=__p, end=WsJank.end;
      WsJank.end = function(tok, meta) {
        end.call(this,tok,meta);
        if (tok) p.spans.push({...WsJank.getCrumbs().at(-1),task:p.task,frame:p.frame,rid:document.documentElement.getAttribute('data-rid')});
      };
      window.__doc = document;
    });
    const frames = () => f.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    const send = id => tab.evaluate(id => document.getElementById('f').contentWindow.postMessage({wsShell:'swap',rid:id,path:'/s/'+id,hash:'',anchor:''},location.origin), id);
    const completed = async id => {
      await tab.waitForFunction(id => messages.some(m => m.ok && m.rid === id), id);
      await f.waitForFunction(id => document.documentElement.getAttribute('data-rid') === id && window.WsBoardViewport.ready(), id);
      await frames();
    };
    const clearMessages = () => tab.evaluate(() => {messages.length=0;});
    const hold = kind => f.evaluate(kind => {__p.hold=kind;},kind);
    const held = kind => f.waitForFunction(kind => __p.held.some(h => h.kind === kind),kind);
    const release = () => f.evaluate(() => __p.release());
    async function swap(id) {await clearMessages(); await send(id); await completed(id);}

    // B and C both reach an actual posted-task boot boundary before A wins.
    await hold('boot');
    await send('livepeer'); await held('boot');
    await send('liveother');
    await f.waitForFunction(() => __p.held.filter(h => h.kind === 'boot').length >= 2);
    await send('livesession');
    await f.waitForFunction(() => __p.held.filter(h => h.kind === 'boot').length >= 3);
    await release(); await completed('livesession');
    assert.ok(await f.evaluate(() => __p.spans.filter(s => s.op === 'boot-hooks' && s.cancelled).length >= 2));
    assert.equal(await f.evaluate(() => document === __doc), true, 'all swaps retain the document');

    // A real stub response supplies every far topic. Dock one before its fill.
    await swap('livepeer');
    // Evicted bodies are demand-only; first-fill completion excludes them.
    await f.waitForFunction(() => !__phase2.stubs().length);
    await hold('board');
    await swap('liveother');
    await held('board');
    await swap('livesession'); // invalidates queued board reconciliation
    await release();
    await f.waitForFunction(() => __p.spans.some(s => /^boardStub/.test(s.op) && s.cancelled));
    await f.waitForFunction(() => !__phase2.stubs().length);

    // Hold the response so a real docked stub is still available to move.
    let boardRoute, boardArrived;
    const boardRequested=new Promise(resolve => {boardArrived=resolve;});
    await tab.route(/\/s\/livepeer\/board\/topics\?/, route => {
      if (!boardRoute) { boardRoute=route; boardArrived(); }
      else route.continue();
    });
    await swap('livepeer');
    await f.waitForFunction(() => __phase2.stubs().length > 0);
    await f.evaluate(() => {
      const sec=__phase2.stubs()[0]; window.__docked=sec;
      WsCards.wrap(sec); WsCards.move(sec,{pin:true});
    });
    await boardRequested;
    assert.ok(boardRoute);
    await hold('board'); await boardRoute.continue(); await held('board');
    const anchor = () => f.evaluate(() => {
      const vp=WsBoardViewport, snap=vp.snapshot(), col=document.getElementById('bcol');
      const node=snap && WsBoardAnchor.cards(true).find(n => 't:'+n.getAttribute('data-topic') === snap.key);
      return {key:snap?.key,offset:node ? node.getBoundingClientRect().top-col.getBoundingClientRect().top-col.clientTop : null};
    });
    const beforeBoard=await anchor();
    await release();
    await f.waitForFunction(() => !__phase2.stubs().length && __p.spans.some(s => s.op === 'boardStubDocked' && !s.cancelled));
    await frames();
    const afterBoard=await anchor();
    assert.equal(afterBoard.key,beforeBoard.key,'board retains reading topic across fill/settle/dock');
    assert.ok(Math.abs(afterBoard.offset-beforeBoard.offset)<=1,JSON.stringify({beforeBoard,afterBoard}));
    // Inspect every canonical topic, including bodies outside the live window.
    // Virtualization may retire offscreen live DOM; canonical content must retain
    // every entry and frame source regardless of the viewport window.
    const hydration=await f.evaluate(() => {
      const canonical=Object.values(__phase2.canonical().topics);
      const entries=canonical.reduce((n,sec) => n+sec.querySelectorAll('.wb-entry.panel').length,0);
      const frameSources=canonical.reduce((n,sec) => n+sec.querySelectorAll('.doc-frame[data-srcdoc]').length,0);
      const sections=[...document.querySelectorAll('section.topic[data-topic]')];
      return {topics:sections.length,stubs:__phase2.stubs().length,canonical:canonical.length,entries,frameSources,
        docked:!!__docked?.isConnected && !__docked.hasAttribute('data-wb-stub'),
        frames:document.querySelectorAll('.doc-frame').length};
    });
    assert.equal(hydration.topics,36); assert.equal(hydration.stubs,0); assert.ok(hydration.docked);
    assert.equal(hydration.canonical,36); assert.equal(hydration.entries,36);
    assert.ok(hydration.frameSources>=36, 'every canonical panel retains its frame source');
    await f.evaluate(() => {__docked.querySelectorAll('details').forEach(d => {d.open=true;}); __docked.querySelectorAll('div.entry-panel').forEach(p => window.wbPanel.setOpen(p,true));});
    // The dock attaches before its first height commit. Initial Mermaid draws
    // can still resize the reader's row by 160px independently of pagination.
    await f.waitForFunction(() => {
      const dock=__docked.querySelector('iframe.doc-frame'), c=document.getElementById('convo');
      const last=Array.from(c.querySelectorAll('pre.mermaid')).at(-1);
      return dock?.wbMeasureGen && dock.wbMeasured===dock.wbMeasureGen &&
        last?.hasAttribute('data-processed') && !c.querySelector('pre.mermaid[data-loading], .ws-math:not([data-math-rendered])') &&
        c.dataset.scroll==='follow' && c.scrollHeight-c.clientHeight-c.scrollTop<=2;
    });
    assert.ok(await f.evaluate(() => !!document.querySelector('#r-board .doc-frame')), 'inline frame sources remain available');

    // History merges retain the reader while both enhancements wait in tasks.
    await f.evaluate(() => {const c=document.getElementById('convo'); c.scrollTop=Math.max(1,c.scrollHeight-c.clientHeight-120); c.dispatchEvent(new Event('scroll'));});
    await frames();
    await f.waitForFunction(() => {
      const c=document.getElementById('convo');
      return c.dataset.scroll==='reading' && !c.querySelector('pre.mermaid[data-loading]');
    });
    const convAnchor=() => f.evaluate(() => {
      const c=document.getElementById('convo'), top=c.getBoundingClientRect().top+c.clientTop;
      const e=[...c.querySelectorAll('[data-entry]')].find(e => e.getBoundingClientRect().bottom > top+1);
      return {key:e?.getAttribute('data-entry'),offset:e?.getBoundingClientRect().top-top};
    });
    const beforeHistory=await convAnchor();
    await hold('history');
    await f.evaluate(() => __phase2.history({force:true,skipNearTop:true})); await held('history');
    const mergedHistory=await convAnchor();
    await release();
    await f.waitForFunction(() => __p.spans.some(s => s.op === 'conv-history:math' && !s.cancelled));
    await frames();
    const afterHistory=await convAnchor();
    assert.equal(mergedHistory.key,beforeHistory.key); assert.equal(afterHistory.key,beforeHistory.key);
    assert.ok(Math.abs(afterHistory.offset-beforeHistory.offset)<=2,JSON.stringify({beforeHistory,mergedHistory,afterHistory}));
    // Another history page is superseded with Mermaid and math still queued.
    await hold('history');
    await f.evaluate(() => __phase2.history({force:true,skipNearTop:true})); await held('history');
    await swap('liveother'); await release();
    await f.waitForFunction(() => __p.spans.filter(s => /^conv-history:(mermaid|math)$/.test(s.op) && s.cancelled).length >= 2);

    // Terminal restoration yields per card; cancelling its queue cannot install
    // an old session's card in the final destination.
    terminalLists=true;
    await hold('terminal');
    await f.evaluate(() => {WsTerm.setup({rid:'liveother'}); __terminalReconcile();}); await held('terminal');
    await swap('livesession'); await release();
    await f.waitForFunction(() => __p.spans.some(s => s.op === 'terminal:open-missing' && s.cancelled));
    await f.evaluate(() => {WsTerm.setup({rid:'livesession'}); __terminalReconcile();});
    await f.waitForFunction(() => WsCards.list('terminal').length === 4);
    const terminalIds=await f.evaluate(() => WsCards.list('terminal').map(c => c.data.tid));
    assert.ok(terminalIds.every(id => id.startsWith('livesession-term-')));
    assert.equal(new Set(terminalIds).size,4);
    // Completion still requires every canonical body, while the retained DOM
    // stays bounded and an evicted topic can be fetched through a real jump.
    // The last stub loses its marker at install. The yielded mount and
    // reconciliation passes still own nearby bodies until they finish.
    await f.waitForFunction(() => !__phase2.stubs().length && __phase2.settled() &&
      WsBoardScroll.ready() && !WsBoardViewport.scrolling());
    const eviction=await f.evaluate(() => ({retained:WsBoardVirtual.collapsedCount(),keys:__phase2.evicted()}));
    assert.ok(eviction.retained<=20, JSON.stringify(eviction));
    assert.ok(eviction.keys.length>0, 'the fixture exceeds the retained-topic cap');
    const reentry=await f.evaluate(key => {
      const section=[...document.querySelectorAll('section.topic[data-topic]')].find(s => s.dataset.topic===key);
      const id=section.id;
      wbBoardJump(id);
      return {id,key};
    },eviction.keys[0]);
    await f.waitForFunction(({id,key}) => {
      const section=document.getElementById(id);
      return section && !section.hasAttribute('data-wb-stub') && !section.hasAttribute('data-wb-virtual') &&
        section.querySelector('.wb-entry.panel') && !__phase2.evicted().includes(key) &&
        WsBoardViewport.reading()?.key==='t:'+key && WsBoardScroll.ready() &&
        !WsBoardViewport.scrolling() && __phase2.settled();
    },reentry);
    assert.equal(await f.evaluate(id => document.getElementById(id).querySelectorAll('.wb-entry.panel').length,reentry.id),1);
    const retained=await f.evaluate(() => WsBoardVirtual.collapsedCount());
    assert.ok(retained<=20, JSON.stringify({reentry,retained}));
    await frames();
    const traceDone=new Promise(resolve => cdp.once('Tracing.tracingComplete',resolve));
    await cdp.send('Tracing.end'); await traceDone;
    const report=await f.evaluate(() => ({spans:__p.spans,rid:WsSessionState().rid,frames:__p.frame}));
    report.loafs=await tab.evaluate(() => loafs);
    report.longTasks=await tab.evaluate(() => longTasks);
    const scripts=traceEvents.filter(e => e.ph==='X' && ['FunctionCall','RunMicrotasks','EvaluateScript'].includes(e.name));
    const layouts=traceEvents.filter(e => e.ph==='X' && e.name==='Layout' && scripts.some(s => s.pid===e.pid && s.tid===e.tid && s.ts<=e.ts && s.ts+s.dur>=e.ts+e.dur));
    const required=['applySessionFragment','fragmentWrites','bootSession','boot-hooks','postSwap','wsLayoutFlush',
      'boardStubInstall','boardStubFill','boardStubSettle','boardStubDocked','conv-history:merge','conv-history:mermaid','conv-history:math',
      'terminal:reconcile','terminal:open-missing'];
    for (const op of required) assert.ok(report.spans.some(s => s.op===op),'named WsJank span '+op);
    const done=report.spans.filter(s => !s.cancelled);
    const lastWrite=done.findLast(s => s.op==='fragmentWrites');
    const boot=done.find(s => s.op==='boot-hooks' && s.task>lastWrite.task);
    assert.ok(boot,'boot runs after the JSON/fragment task');
    assert.ok(done.some(s => s.op==='wsLayoutFlush' && s.task>boot.task),'layout runs in a later task');
    for (const op of ['boardStubFill','terminal:open-missing']) {
      assert.ok(new Set(done.filter(s => s.op===op && s.count>0).map(s => s.task)).size>1,op+' spans multiple native tasks/frames');
    }
    const merge=done.find(s => s.op==='conv-history:merge');
    for (const op of ['conv-history:mermaid','conv-history:math']) assert.ok(done.some(s => s.op===op && s.task>merge.task),op+' is outside merge continuation');
    assert.equal(report.rid,'livesession'); assert.deepEqual(errors,[]);
    const max=xs=>Math.max(0,...xs);
    console.log('Phase 2 Chromium '+JSON.stringify({hydration,beforeBoard,afterBoard,beforeHistory,mergedHistory,afterHistory,
      retainedBeforeJump:eviction.retained,retainedAfterJump:retained,
      spans:report.spans.length,schedulerTurns:new Set(report.spans.map(s=>s.task)).size,frames:report.frames,
      cancellations:report.spans.filter(s=>s.cancelled).map(s=>s.op),
      maxSpanMs:max(report.spans.map(s=>s.durMs)),loafs:report.loafs.length,
      maxLoafMs:max(report.loafs.map(s=>s.duration)),maxScriptMs:max(report.loafs.flatMap(s=>s.scripts.map(t=>t.duration))),
      maxForcedMs:max(report.loafs.flatMap(s=>s.scripts.map(t=>t.forced))),
      longTaskCount:report.longTasks.length,
      longTaskMaxMs:max(report.longTasks),
      longTaskTotalMs:Math.round(report.longTasks.reduce((a,b)=>a+b,0)*100)/100,
      traceScriptMaxMs:max(scripts.map(e=>e.dur/1000)),traceForcedLayoutMaxMs:max(layouts.map(e=>e.dur/1000)),traceForcedLayouts:layouts.length}));
  } finally {await browser.close();}
})().catch(e => {console.error(e); process.exitCode=1;});
