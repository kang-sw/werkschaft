const assert = require('node:assert/strict');
const path = require('node:path');
const {buildSync} = require('../../../frontend/node_modules/esbuild');
const {chromium} = require(process.env.WS_PLAYWRIGHT_MODULE);
(async () => {
  const bundle = buildSync({entryPoints:[path.resolve(__dirname,'../../../frontend/src/lib/companion-state-machine/live-producers.ts')],bundle:true,format:'iife',globalName:'Producer',write:false}).outputFiles[0].text;
  const browser = await chromium.launch({headless:true,args:['--no-sandbox']});
  try {
    const page = await browser.newPage();
    const errors = []; page.on('pageerror', e => errors.push(String(e)));
    await page.setContent('<div id="scroll" style="height:200px;overflow:auto"><div style="height:4000px"></div></div><iframe></iframe>');
    const frame = page.frames()[1];
    await frame.setContent('<div id="scroll" style="height:200px;overflow:auto"><div style="height:4000px"></div></div>');
    for (const context of [page, frame]) {
      await context.evaluate(() => { window.wsLayoutPhaseAssert = 'throw'; });
      await context.addScriptTag({path:path.resolve(__dirname,'../../wswhiteboard/assets/layout-phase.js')});
    }
    await page.addScriptTag({content:bundle + String.fromCharCode(10) + "//# sourceURL=companion-scroll-producer.js"});
    await page.evaluate(() => {
      window.samples = [];
      window.stopProducer = Producer.bindLiveProducers({stateMachine:{reportMetadata(p) {
        if (p.ui && !p.ui.silent && p.ui.scrollVelocity !== undefined) samples.push(p.ui.scrollVelocity);
      }}}, {frameElement:document.querySelector('iframe')});
    });
    const cdp = await page.context().newCDPSession(page), events = [];
    cdp.on('Tracing.dataCollected', e => events.push(...e.value));
    await cdp.send('Tracing.start',{categories:'devtools.timeline,disabled-by-default-devtools.timeline,disabled-by-default-devtools.timeline.stack',transferMode:'ReportEvents'});
    for (const context of [page, frame]) {
      await context.evaluate(async () => {
        const el = document.getElementById('scroll');
        for (let i=1;i<=20;i++) {
          el.scrollTop = i*10;
          el.dispatchEvent(new Event('scroll', {bubbles:true}));
          await new Promise(resolve => requestAnimationFrame(resolve));
        }
      });
      await page.waitForFunction(() => samples.some(v => v > 0));
      await context.evaluate(() => {
        document.getElementById('scroll').dispatchEvent(new Event('scrollend', {bubbles:true}));
        wsLayoutScheduler.flush();
      });
      assert.equal(await page.evaluate(() => samples.at(-1)), 0);
      await page.evaluate(() => { samples.length = 0; });
    }
    const done = new Promise(resolve => cdp.once('Tracing.tracingComplete',resolve));
    await cdp.send('Tracing.end'); await done;
    const forced = events.filter(e => e.name === 'Layout' && JSON.stringify(e.args?.beginData?.stackTrace || []).includes('companion-scroll-producer.js'));
    assert.equal(forced.length,0);
    for (const context of [page,frame]) assert.equal(await context.evaluate(() => wsLayoutScheduler.violations.length),0);
    await page.evaluate(() => stopProducer());
    assert.deepEqual(errors,[]);
    console.log(JSON.stringify({forcedLayouts:forced.length,violations:0,surfaces:2}));
  } finally { await browser.close(); }
})().catch(e => {console.error(e);process.exitCode=1;});
