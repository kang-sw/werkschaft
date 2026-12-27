// Terrace Dock geometry, real locale tables, reference captures and compositing evidence.
// Runs inside TestGalleryLaunchBrowser after the real scenery lifecycle checks.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const {pathToFileURL} = require('node:url');
module.exports = async function ({browser,base,open,seed,routeTerminal,plusDot,done}) {
  const dir = process.env.WS_DOCK_CAPTURES;
  if (dir) fs.mkdirSync(dir,{recursive:true});
  const context = await browser.newContext({viewport:{width:2560,height:1000},locale:'en-US',reducedMotion:'reduce'});
  await seed(context); await routeTerminal(context,[]);
  await context.route('**/api/weather/state?*',r=>r.fulfill({json:{enabled:false}}));
  const errors=[];
  const {tab,page}=await open(context,errors);
  await plusDot(page).click();
  // Isolate the live framed document from the shell chrome so the top-level
  // rail/topbar never intercept probe pointer events or paint over captures.
  await tab.evaluate(()=>{
    for(const child of document.body.children) if(child.tagName!=='SCRIPT'&&!child.classList.contains('frames')) child.style.display='none';
    const frames=document.querySelector('.frames');
    if(frames) Object.assign(frames.style,{inset:'0',bottom:'0',zIndex:'1'});
  });
  await page.evaluate(()=>{
    // Tear down the hidden whiteboard rail controller so its ResizeObserver
    // on the hidden #bcol does not contaminate the isolated probe benchmark
    // or idle-frame count.
    window.wbRail?.off?.();
    for(const child of document.body.children) if(child.tagName!=='SCRIPT') child.style.display='none';
    const host=document.createElement('div'); host.id='dock-probe'; host.className='gal-plus';
    host.setAttribute('data-active','');
    Object.assign(host.style,{position:'fixed',zIndex:'2147483647',left:'0',top:'0',height:'600px',display:'flex'});
    document.body.style.minHeight='100vh';
    document.body.appendChild(host);
    window.__dockToast=[]; window.__dockLaunch=[];
  });
  const host=page.locator('#dock-probe'), dock=host.locator('.gl-dock'), chip=host.locator('.gl-scenery-bar');
  const table=lang=>JSON.parse(fs.readFileSync(path.resolve(__dirname,'../../wsi18n/tables/'+lang+'.json'),'utf8'));
  const settle=()=>page.evaluate(()=>new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r))));
  async function mount(lang,theme,width,bg,tools) {
    await page.evaluate(({strings,theme,width,bg,tools})=>{
      window.__dockUI?.dispose(); localStorage.removeItem('ws.gallery.scenery.v1');
      document.documentElement.setAttribute('data-theme',theme);
      const host=document.getElementById('dock-probe'); host.style.width=width+'px';
      window.__dockHour=bg==='night'?23:bg==='dusk'?19:12;
      window.__dockUI=WsGalLaunch.attach({host,t:k=>strings[k]||k,icon:n=>WsCards.icon(n),
        globalEnabled:true,onTerm:p=>{window.__dockLaunch.push(p);return {id:'term'};},
        onFiles:p=>{window.__dockLaunch.push(p);return {id:'files'};},onWeb:p=>{window.__dockLaunch.push(p);return {id:'web'};},
        onLaunch:p=>({id:'launched'}),onGlobalLaunch:p=>{window.__dockLaunch.push(p);return {ok:true};},
        toast:s=>window.__dockToast.push(s),
        ...(tools===undefined?{}:{tools:tools.map(id=>({id,label:id,global:true,run:ctx=>ctx.done()}))}),
        loadScenery:async url=>{
          const m=await import(url);
          return {mount:options=>{
            const origRaf=window.requestAnimationFrame.bind(window);
            window.__sceneryRafCount=0;
            window.__dockHandle=m.mount({...options,
              raf:fn=>origRaf(t=>{window.__sceneryRafCount++;fn(t);}),
              now:()=>new Date(2026,11,5,window.__dockHour,0)});
            return window.__dockHandle;
          }};
        }});
    },{strings:table(lang),theme,width,bg,tools});
    if(bg!=='off') {
      await host.locator('.gl-scenery-toggle').click();
      await page.waitForFunction(()=>+document.querySelector('#dock-probe canvas')?.__wsSceneryStats?.frames>0);
    }
    await settle();
  }
  async function geometry(width,count=4) {
    const v=await host.evaluate(el=>{
      const rect=n=>{const r=n.getBoundingClientRect();return {x:r.x,y:r.y,right:r.right,bottom:r.bottom,width:r.width,height:r.height};};
      const cards=[...el.querySelectorAll('.gl-card')].filter(c=>!c.hidden), d=rect(el.querySelector('.gl-dock')), c=rect(el.querySelector('.gl-scenery-bar'));
      const labels=cards.flatMap(n=>[...n.querySelectorAll('.gl-t,.gl-off,.gl-on')]);
      return {cards:cards.map(rect),d,c,
        labels:labels.filter(n=>n.scrollWidth>n.clientWidth+1 || n.getBoundingClientRect().height>parseFloat(getComputedStyle(n).lineHeight)+1).map(n=>n.textContent),
        border:getComputedStyle(el).borderTopWidth,
        overlap:Math.min(d.right,c.right)>Math.max(d.x,c.x)&&Math.min(d.bottom,c.bottom)>Math.max(d.y,c.y)};
    });
    assert.equal(v.cards.length,count);
    assert.equal(new Set(v.cards.map(r=>Math.round(r.x))).size,Math.min(count,width<520?2:4),'symmetric columns');
    assert.deepEqual(v.labels,[],'no labels wrap, truncate or overflow at '+width);
    assert.equal(v.overlap,false,'dock and scenery chip never overlap at '+width+': dock='+JSON.stringify(v.d)+' chip='+JSON.stringify(v.c));
    assert.equal(v.border,'0px','no resting dashed host border');
    assert(v.cards.every(r=>r.x>=0 && r.right<=width+1),'all cards inside the host');
    return v;
  }
  const metrics=[];
  for(const lang of ['ko','en','de']) {
    const strings=table(lang);
    await mount(lang,'dark',1240,'off');
    for(const bg of ['off','day','dusk','night']) {
      if(bg==='day') {
        await page.evaluate(()=>{window.__dockHour=12;});
        await host.locator('.gl-scenery-toggle').click();
        await page.waitForFunction(()=>+document.querySelector('#dock-probe canvas')?.__wsSceneryStats?.frames>0);
      } else if(bg==='dusk'||bg==='night') {
        await page.evaluate(hour=>{window.__dockHour=hour;window.__dockHandle.applyWeatherState(null);},bg==='night'?23:19);
      }
      for(const theme of ['dark','light']) for(const width of [1240,680,460]) {
        await page.evaluate(({theme,width})=>{
          document.documentElement.setAttribute('data-theme',theme);
          document.getElementById('dock-probe').style.width=width+'px';
          window.__dockUI.setTarget('session');
        },{theme,width});
        await tab.mouse.move(2000,900);
        await settle();
        const g=await geometry(width);
        assert.equal(await host.locator('.gl-presets,.gl-hint').count(),0);
        if(bg==='off') assert.equal(await dock.evaluate(el=>getComputedStyle(el).backdropFilter),'none','OFF has no blur');
        else assert(g.d.y>400,'scenery dock leaves the central panorama open');
        const before=await dock.boundingBox();
        await host.locator('[data-tool=files]').hover();
        assert.equal((await dock.boundingBox()).height,before.height,'hover never changes dock height');
        await page.evaluate(()=>window.__dockUI.setTarget('global'));
        await tab.mouse.move(2000,900);
        await settle();
        await geometry(width,5);
        const term=host.locator('[data-tool=term]');
        assert.equal(await term.getAttribute('aria-disabled'),'true');
        assert.equal(await term.getAttribute('disabled'),null);
        assert.equal(await term.getAttribute('data-launch'),null);
        const launched=await page.evaluate(()=>window.__dockLaunch.length);
        // aria-disabled is intentional: bypass Playwright's enabled check, retain a real pointer click.
        await term.click({force:true});
        assert.equal(await page.evaluate(()=>window.__dockLaunch.length),launched);
        assert.equal(await page.evaluate(()=>window.__dockToast.at(-1)),strings['js.pins.launch.session_only.toast']);
        await page.evaluate(()=>window.__dockUI.focus());
        assert.equal(await term.evaluate(el=>el===document.activeElement),false);
        if(dir && lang==='ko') {
          await tab.mouse.move(2000,900); await settle();
          await host.screenshot({path:path.join(dir,'live-global-'+theme+'-'+width+'-'+bg+'.png')});
        }
        await page.evaluate(()=>window.__dockUI.setTarget('session'));
        if(dir) {
          await tab.mouse.move(2000,900); await settle();
          await host.screenshot({path:path.join(dir,'live-'+lang+'-'+theme+'-'+width+'-'+bg+'.png')});
          if(lang==='ko'&&bg==='day') {
            await page.evaluate(()=>{document.documentElement.setAttribute('data-bdrag','');document.getElementById('dock-probe').classList.add('drop');});
            await settle();
            await host.screenshot({path:path.join(dir,'live-drag-'+theme+'-'+width+'.png')});
            await page.evaluate(()=>{document.documentElement.removeAttribute('data-bdrag');document.getElementById('dock-probe').classList.remove('drop');});
          }
        }
        metrics.push({lang,theme,width,bg,dock:g.d,chip:g.c});
      }
    }
  }
  for(const tools of [['one'],['one','two'],['one','two','three'],['one','two','three','four','five']]) for(const width of [680,460]) {
    await mount('en','dark',width,'off',tools); await geometry(width,tools.length);
  }
  // Real Chromium hit tests and submissions with the chip seated above the dock.
  for (const width of [680,1240]) {
    await mount('en','dark',width,'day');
    if (width===1240) await host.evaluate(el=>el.setAttribute('data-chip-above',''));
    for (const tool of ['web','files']) {
      await page.evaluate(()=>window.__dockUI.setTarget('global'));
      await host.locator('[data-tool='+tool+']').click();
      const form=host.locator(tool==='web'?'.gl-form:not(.gl-files-form)':'.gl-files-form');
      await form.locator('.gl-in').fill(tool==='web'?'https://example.com':'/tmp');
      const go=form.locator('.gl-go');
      assert.equal(await go.evaluate(el=>{
        const r=el.getBoundingClientRect();
        return document.elementFromPoint(r.x+r.width/2,r.y+r.height/2)===el;
      }),true,'Open is unobstructed by scenery chip: '+tool+' at '+width);
      const before=await page.evaluate(()=>window.__dockLaunch.length);
      await go.click();
      await page.waitForFunction(n=>window.__dockLaunch.length>n,before);
    }
  }
  // Readiness in Session determines whether the Global terminal placeholder exists.
  await mount('en','dark',680,'off');
  await page.evaluate(()=>{window.__oldTerm=window.WsTerm;window.WsTerm=null;});
  // Custom callers do not inherit the built-in onTerm shortcut.
  await page.evaluate(()=>{
    window.__dockUI.dispose();
    window.__dockUI=WsGalLaunch.attach({host:document.getElementById('dock-probe'),t:k=>k,icon:()=>'',tools:[WsGalLaunch.TOOLS[0]],globalEnabled:true});
    window.__dockUI.setTarget('global');
  });
  assert.equal(await host.locator('[data-tool=term]:visible').count(),0,'no unavailable Session terminal in Global');
  assert.equal(await host.locator('.gl-card:visible').count(),1,'only the registered Tasks global target remains');
  await page.evaluate(()=>window.WsTerm=window.__oldTerm);

  // Matched-build benchmark: active WebGL, with and without the local glass filters.
  await tab.emulateMedia({reducedMotion:'no-preference'});
  await mount('en','dark',680,'day');
  await page.waitForFunction(()=>+document.querySelector('#dock-probe canvas')?.__wsSceneryStats?.frames>=3);
  const bench=[];
  if (process.env.WS_BENCH_TIMING==='1') {
    const cdp=await context.newCDPSession(tab); await cdp.send('Performance.enable');
    const read=async()=>{
      const m=Object.fromEntries((await cdp.send('Performance.getMetrics')).metrics.map(x=>[x.name,x.value]));
      const frames=await host.locator('canvas').evaluate(el=>{ if(el.getAttribute('data-scenery-frames')!==null) throw new Error('frame attribute must be absent'); return el.__wsSceneryStats.frames; });
      return {task:m.TaskDuration,stamp:m.Timestamp,frames:+frames};
    };
    for(const blur of [true,false]) {
      await dock.evaluate((el,blur)=>{el.style.backdropFilter=blur?'':'none';el.style.webkitBackdropFilter=blur?'':'none';},blur);
      await chip.evaluate((el,blur)=>{el.style.backdropFilter=blur?'':'none';el.style.webkitBackdropFilter=blur?'':'none';},blur);
      const a=await read();
      // The active state above is established; this window measures CPU and frames.
      await page.evaluate(()=>new Promise(r=>setTimeout(r,1000)));
      const b=await read(); bench.push({blur,wallSeconds:b.stamp-a.stamp,taskSeconds:b.task-a.task,frames:b.frames-a.frames});
    }
    await cdp.detach();
  }
  await host.locator('.gl-scenery-toggle').click();
  await host.locator('.gl-scenery-bg[hidden]').waitFor({state:'attached'});
  assert.equal(await host.locator('canvas').count(),1,'OFF retains the local rendering context');
  assert.equal(await host.locator('.gl-scenery-bg').evaluate(el=>el.hidden),true);
  const offProbe=await page.evaluate(()=>new Promise(resolve=>{
    let calls=0;const stacks=[];const orig=window.requestAnimationFrame;
    const sceneryBefore=window.__sceneryRafCount||0;
    window.requestAnimationFrame=fn=>{
      if(stacks.length<5) stacks.push((new Error('raf')).stack);
      return orig.call(window,t=>{calls++;fn(t);});
    };
    setTimeout(()=>{
      window.requestAnimationFrame=orig;
      resolve({calls,sceneryCalls:(window.__sceneryRafCount||0)-sceneryBefore,stacks});
    },250);
  }));
  const offCallbacks=offProbe.calls;
  assert.equal(offProbe.sceneryCalls,0,'OFF scenery handle schedules zero rAF');
  assert.equal(offCallbacks,0,'settled OFF document is frame-free; stacks:\n'+offProbe.stacks.join('\n---\n'));
  assert.equal(await dock.evaluate(el=>getComputedStyle(el).backdropFilter),'none');
  if(dir) fs.writeFileSync(path.join(dir,'evidence.json'),JSON.stringify({metrics,bench,offCallbacks},null,2)+'\n');
  console.log('Terrace Dock benchmark '+JSON.stringify({bench,offCallbacks}));
  await page.evaluate(()=>window.__dockUI.dispose());
  assert.deepEqual(errors,[]);
  await context.close();

  if(dir) {
    // Capture the owner-approved reference independently for actual side-by-side inspection.
    const ref=await browser.newPage({viewport:{width:1400,height:900},reducedMotion:'reduce'});
    const mock=path.resolve(__dirname,'../../../..','ai-docs/assets/mockups/261205/gallery-launch-dock-v1/index.html');
    await ref.goto(pathToFileURL(mock).href);
    for(const theme of ['dark','light']) for(const [width,w] of [[1240,'wide'],[680,'mid'],[460,'narrow']]) for(const bg of ['day','dusk','night','off']) {
      await ref.locator('[data-ctl=theme] [data-v='+theme+']').click();
      await ref.locator('[data-ctl=w] [data-v='+w+']').click();
      await ref.locator('[data-ctl=bg] [data-v='+bg+']').click();
      await ref.evaluate(()=>new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r))));
      await ref.locator('.gal-plus').screenshot({path:path.join(dir,'reference-'+theme+'-'+width+'-'+bg+'.png')});
      if(bg==='day') {
        await ref.locator('#scope [data-v=global]').click();
        await ref.evaluate(()=>new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r))));
        await ref.locator('.gal-plus').screenshot({path:path.join(dir,'reference-global-'+theme+'-'+width+'-day.png')});
        await ref.locator('#scope [data-v=session]').click();
        await ref.locator('[data-ctl=st] [data-v=drag]').click();
        await ref.evaluate(()=>new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r))));
        await ref.locator('.gal-plus').screenshot({path:path.join(dir,'reference-drag-'+theme+'-'+width+'.png')});
        await ref.locator('[data-ctl=st] [data-v=base]').click();
      }
    }
    await ref.close();
  }
  done.push('Terrace Dock: 72 theme/width/locale/backdrop states, scopes, filtered tools, hover, idle and blur benchmark');
};
