const assert = require('node:assert/strict');
const path = require('node:path');
const {chromium} = require(process.env.WS_PLAYWRIGHT_MODULE);
(async () => {
  const browser = await chromium.launch({headless:true, args:['--no-sandbox']});
  try {
    const page = await browser.newPage();
    const errors = []; page.on('pageerror', e => errors.push(String(e)));
    await page.setContent('<style>#scroll{height:500px;overflow:auto}#space{height:1800px;padding-top:100px}#anchor{width:400px;height:250px}#portal{position:fixed;pointer-events:none}</style><div id="scroll"><div id="space"><div id="anchor" class="gal-plus" data-active></div></div></div><div id="portal"></div>');
    await page.evaluate(() => {
      window.wsLayoutPhaseAssert = 'throw';
      window.snapshots = []; window.reads = 0; window.frameNo = 0;
      window.tick = () => new Promise(resolve => requestAnimationFrame(() => {window.frameNo++; resolve();}));
      const native = Element.prototype.getBoundingClientRect;
      Element.prototype.getBoundingClientRect = function () {
        if (this.id === 'anchor') {window.reads++; window.anchorReadFrame = window.frameNo;}
        return native.call(this);
      };
      window.WsSceneryManager = {create: () => ({setPresentation(p) {
        if (!p.visible) return;
        if (window.wsLayoutScheduler.phase() !== 'write') throw Error('presentation outside write');
        if (window.anchorReadFrame !== window.frameNo) throw Error('portal lagged anchor frame');
        const el = document.getElementById('portal');
        Object.assign(el.style, {left:p.rect.left+'px',top:p.rect.top+'px',width:p.rect.width+'px',height:p.rect.height+'px'});
        window.snapshots.push(p.rect);
      }, unregister() {}, dispose() {}})};
    });
    await page.addScriptTag({path:path.resolve(__dirname,'../../wswhiteboard/assets/layout-phase.js')});
    await page.addScriptTag({path:path.resolve(__dirname,'../../wswhiteboard/assets/activity-lease.js')});
    await page.addScriptTag({path:path.resolve(__dirname,'../assets/gal-launch-helpers.js')});
    await page.addScriptTag({path:path.resolve(__dirname,'../assets/gal-launch.js')});
    await page.evaluate(async () => {
      window.ui = WsGalLaunch.attach({host:document.getElementById('anchor'),t:x=>x,icon:()=>'',tools:[],loadScenery:()=>({})});
      document.querySelector('.gl-scenery-toggle').click();
      for (let i=0;i<6;i++) await tick();
    });
    const cdp = await page.context().newCDPSession(page), events = [];
    cdp.on('Tracing.dataCollected', e => events.push(...e.value));
    await cdp.send('Tracing.start',{categories:'devtools.timeline,disabled-by-default-devtools.timeline,disabled-by-default-devtools.timeline.stack',transferMode:'ReportEvents'});
    await page.evaluate(async () => {
      for (let i=1;i<=18;i++) {
        document.getElementById('scroll').scrollTop = i*3;
        await tick(); await tick();
        const anchor = document.getElementById('anchor').getBoundingClientRect();
        const portal = document.getElementById('portal').getBoundingClientRect();
        if (Math.abs(anchor.top-portal.top)>.1 || Math.abs(anchor.left-portal.left)>.1 || anchor.width!==portal.width || anchor.height!==portal.height) throw Error('portal rect differs');
      }
    });
    const done = new Promise(resolve => cdp.once('Tracing.tracingComplete',resolve));
    await cdp.send('Tracing.end'); await done;
    const forced = events.filter(e => e.name === 'Layout' && /gal-launch(?:-helpers)?\.js/.test(JSON.stringify(e.args?.beginData?.stackTrace || [])));
    assert.equal(forced.length,0,'no gal-launch forced layouts');
    const result = await page.evaluate(async () => {
      const violations = wsLayoutScheduler.violations;
      document.getElementById('anchor').removeAttribute('data-active');
      for (let i=0;i<3;i++) await tick();
      const before = reads;
      document.getElementById('scroll').dispatchEvent(new Event('scroll',{bubbles:true}));
      await tick(); await tick();
      const after = reads;
      ui.destroy();
      return {violations,before,after,snapshots:snapshots.length};
    });
    assert.equal(result.violations.length,0); assert.equal(result.before,result.after);
    assert.ok(result.snapshots >= 18); assert.deepEqual(errors,[]);
    console.log(JSON.stringify({forcedLayouts:forced.length,violations:result.violations.length,snapshots:result.snapshots}));
  } finally {await browser.close();}
})().catch(e => {console.error(e); process.exitCode=1;});
