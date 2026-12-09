// args: page.html [screenshot.png]. Every history clock (lead, owner, check ask)
// shows relative time, not the server HH:MM.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
(async () => {
  const b = await chromium.launch();
  try {
    const p = await b.newPage({ viewport: { width: 1440, height: 900 }, colorScheme: 'dark' });
    await p.goto('file://' + process.argv[2]);
    await p.waitForFunction(() => !!window.wbAgoText);
    if (process.argv[3]) await p.screenshot({ path: process.argv[3] });
    const clocks = await p.evaluate(() => [...document.querySelectorAll('.history-live time.entry-at')].map(t => ({
      text: t.textContent.trim(), at: t.getAttribute('data-at') || '', ask: t.classList.contains('wb-htime'),
      owner: !!t.closest('.owner-input'), title: t.title,
    })).filter(c => c.text));
    console.log(JSON.stringify(clocks));
    assert(clocks.some(c => c.ask), 'a check-ask clock is rendered');
    assert(clocks.some(c => c.owner), 'an owner-input clock is rendered');
    for (const c of clocks) {
      assert.match(c.title, /\d{4}-\d{2}-\d{2} \d{2}:\d{2}/, 'exact local hover stamp');
      assert(!/^\d\d:\d\d$/.test(c.text), 'clock shows relative time, not HH:MM: ' + JSON.stringify(c));
    }
    await p.evaluate(() => {
      const now = Date.now(), day = 86400000;
      for (const [age, expected] of [[-60000, '방금'], [59999, '방금'], [60000, '1분 전'],
        [59*60000, '59분 전'], [3600000, '1시간 전'], [23*3600000, '23시간 전'],
        [day, '1일 전'], [6*day, '6일 전'], [7*day, '1주 전'], [29*day, '4주 전'],
        [30*day, '1개월 전'], [364*day, '11개월 전'], [365*day, '1년 전'], [730*day, '2년 전']]) {
        if (window.wbAgoText(now-age, now) !== expected) throw new Error('ladder: '+age);
      }
      const old = document.createElement('time'); old.className = 'entry-at';
      old.dataset.at = now-2*day; old.title = '2026-12-01 15:07'; old.textContent = '15:07';
      const range = document.createElement('span'); range.className = 'wb-range-at';
      range.dataset.fromAt = now-2*day; range.dataset.toAt = now-2*day-60000;
      range.title = '2026-12-01 15:07 – 15:08';
      document.body.append(old, range); window.wbAgo(document);
      if (old.textContent !== '2일 전' || old.title !== '2026-12-01 15:07') throw new Error('old clock');
      if (range.textContent !== '2일 전' || range.title !== '2026-12-01 15:07 – 15:08') throw new Error('range collapse');
      range.dataset.toAt = now-3*day; window.wbAgo(document);
      if (range.textContent !== '2일 전–3일 전') throw new Error('distinct range');
    });
  } finally { await b.close(); }
})().catch(e => { console.error(e); process.exit(1); });
