// Run by TestBoardSwapStageProfileBrowser. Timings are diagnostic; assertions
// pin completed swaps and stage attribution without machine-specific budgets.
const assert = require('node:assert/strict');
const {chromium} = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base] = process.argv.slice(2);
const phases = ['capture','morph','history','disclosure','frames','answers','decoration','post','settle'];
const median = xs => {
  const sorted = xs.toSorted((a,b) => a-b), mid = sorted.length >> 1;
  return sorted.length ? (sorted.length % 2 ? sorted[mid] : (sorted[mid-1]+sorted[mid])/2) : 0;
};
const max = xs => Math.max(0, ...xs);
const ms = n => n.toFixed(1);

(async () => {
  const browser = await chromium.launch({headless:true});
  try {
    const context = await browser.newContext({viewport:{width:1600,height:1000}});
    const page = await context.newPage(), errors = [];
    page.on('pageerror', e => errors.push(e.message));
    const streamReady = new Promise(resolve => page.on('websocket', socket => socket.once('framereceived', resolve)));
    await page.goto(base + '/s/boardsession?frame=1');
    await page.waitForFunction(() => window.WsJank && document.querySelector('#r-board section.topic'));
    // A real response proves the websocket is connected before the first nudge.
    await streamReady;
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    const samples = [], loafs = [];
    await page.evaluate(() => {
      window.profileLoafs = [];
      window.profileObserver = new PerformanceObserver(list => {
        for (const entry of list.getEntries()) window.profileLoafs.push({
          startTime:entry.startTime, duration:entry.duration, blockingDuration:entry.blockingDuration,
          scripts:entry.scripts.map(s => ({
            invoker:s.invoker, sourceFunctionName:s.sourceFunctionName,
            forcedStyleAndLayoutDuration:s.forcedStyleAndLayoutDuration
          }))
        });
      });
      window.profileObserver.observe({type:'long-animation-frame'});
    });
    for (let round = 0; round < 8; round++) {
      const before = await page.evaluate(() => {
        WsJank.clear();
        window.profileLoafs.length = 0;
        return document.getElementById('r-board').getAttribute('data-h');
      });
      const response = await fetch(process.env.WS_BOARD_PROFILE_CONTROL, {method:'POST'});
      assert.equal(response.status, 204);
      await page.waitForFunction(old => document.getElementById('r-board').getAttribute('data-h') !== old, before);
      // A frame boundary publishes the swap's LoAF to observers before collecting.
      await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(() => setTimeout(resolve, 0)))));
      const sample = await page.evaluate(() => ({
        crumbs:WsJank.getCrumbs(), loafs:window.profileLoafs.slice(),
        topics:document.querySelectorAll('#r-board section.topic').length
      }));
      const stages = sample.crumbs.filter(c => c.kind === 'board' && c.op === 'apply' && c.region === 'board');
      for (const phase of phases) assert.equal(stages.filter(c => c.phase === phase).length, 1, 'round '+round+' phase '+phase);
      const swaps = sample.crumbs.filter(c => c.kind === 'board' && c.op === 'swap' && c.region === 'board');
      assert.equal(swaps.length, 1, 'one applied board swap');
      assert.equal(sample.topics, 80, 'all topics retained');
      samples.push({stages,swap:swaps[0]});
      loafs.push(...sample.loafs);
    }
    console.log('Board swap stage profile: 80 topics, 4 changed/round, '+samples.length+' swaps');
    console.log('phase          median ms    max ms');
    for (const phase of phases) {
      const values = samples.map(s => s.stages.find(c => c.phase === phase).durMs);
      console.log(phase.padEnd(15)+ms(median(values)).padStart(9)+ms(max(values)).padStart(10));
    }
    const swaps = samples.map(s => s.swap.durMs);
    console.log('swap           '+ms(median(swaps)).padStart(9)+ms(max(swaps)).padStart(10));
    for (const [label,values] of [
      ['LoAF',loafs.map(l => l.duration)],
      ['LoAF blocking',loafs.map(l => l.blockingDuration)],
      ['LoAF forced',loafs.map(l => l.scripts.reduce((n,s) => n+(s.forcedStyleAndLayoutDuration||0),0))]
    ]) console.log(label.padEnd(15)+ms(median(values)).padStart(9)+ms(max(values)).padStart(10));
    console.log('LoAF entries: '+JSON.stringify(loafs));
    assert.deepEqual(errors, []);
    console.log('PASS stage attribution, 8 swaps applied, no page errors');
  } finally {
    await browser.close();
  }
})().catch(e => {console.error(e); process.exitCode = 1;});
