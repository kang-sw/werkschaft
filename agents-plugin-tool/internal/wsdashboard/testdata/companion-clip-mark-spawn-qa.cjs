// Visual-reference captures for the clip-mark spawn browser check. Shots live
// under WS_CLIP_V2_QA_SHOTS and are never committed.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const GROUP1 = ['mail_sent', 'mail_new', 'agent_spawn', 'agent_done'];
const GROUP2 = ['sparkle', 'hearts', 'sweat', 'zzz', 'steam', 'confetti', 'exclaim', 'question', 'music_notes', 'anger_vein'];
const SHOTS = [
  ...GROUP1.map(id => ({ id, at: undefined, anchor: 'laptop#top', tail: 'right' })),
  ...GROUP2.map(id => ({ id, at: undefined, anchor: 'head#side', tail: 'left' })),
  { id: 'sparkle', at: 'head#top', anchor: 'head#top', tail: 'center', label: 'sparkle_head_top' },
];

async function setTheme(page, theme) {
  await page.emulateMedia({ colorScheme: theme, reducedMotion: 'reduce' });
  await page.evaluate(t => document.documentElement.setAttribute('data-theme', t), theme);
  await page.waitForFunction(t => {
    const vrm = window.WsCompanion.debugStage().vrm;
    return vrm.studio?.mode === t && vrm.spawns?.reducedMotion === true;
  }, theme, { timeout: 20_000 });
}

// Reduced motion shows every spawn static at its anchor, which is the final look
// after the 200 ms pop-in, so the shot needs no timing.
async function shoot(page, dir, theme, shot) {
  const name = shot.label || shot.id;
  const key = await page.evaluate(({ id, at }) => window.qa.rig.pop({ id, at, ttlMs: 10000 }), shot);
  assert.equal(key, 'pop:' + shot.id);
  await page.waitForFunction(k => {
    const i = window.WsCompanion.debugStage().vrm.spawns.instances.find(x => x.key === k);
    return i?.resolved && i.visible && i.opacity === 1;
  }, key, { timeout: 15_000 });
  // One more rendered frame so the canvas holds the visible state.
  await page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
  const info = await page.evaluate(k => {
    const i = window.WsCompanion.debugStage().vrm.spawns.instances.find(x => x.key === k);
    const slot = document.querySelector('#rail-companion-slot').getBoundingClientRect();
    const canvas = document.querySelector('#rail-companion-slot canvas')?.getBoundingClientRect();
    return { anchor: i.anchor, tail: i.tail, position: i.position, slot: [slot.x, slot.y, slot.width, slot.height],
      canvas: canvas && [canvas.x, canvas.y, canvas.width, canvas.height] };
  }, key);
  assert.equal(info.anchor, shot.anchor, name + ' anchor');
  assert.equal(info.tail, shot.tail, name + ' tail');
  const file = path.join(dir, theme + '-' + name + '.png');
  await page.locator('#rail-companion-slot').screenshot({ path: file });
  await page.evaluate(() => window.qa.rig.clearSpawns('hide'));
  await page.waitForFunction(() => window.WsCompanion.debugStage().vrm.spawns.live === 0);
  return { name, file, ...info };
}

async function sheet(browser, dir, theme, shots) {
  const page = await browser.newPage({ viewport: { width: 1500, height: 900 } });
  const bg = theme === 'dark' ? '#14171c' : '#f1f3f6', fg = theme === 'dark' ? '#cfd6e0' : '#222a35';
  const cells = shots.map(s => '<figure><img src="data:image/png;base64,' + fs.readFileSync(s.file).toString('base64') +
    '"><figcaption>' + s.name + ' · ' + s.anchor + ' · tail ' + s.tail + '</figcaption></figure>').join('');
  await page.setContent('<style>body{margin:0;padding:12px;background:' + bg + ';color:' + fg + ';font:12px monospace}' +
    '.g{display:grid;grid-template-columns:repeat(5,1fr);gap:10px}figure{margin:0}img{width:100%;display:block;background:#0003}' +
    '</style><div class="g">' + cells + '</div>');
  await page.waitForFunction(() => [...document.images].every(i => i.complete));
  const file = path.join(dir, 'capture-sheet-' + theme + '.png');
  await page.screenshot({ path: file, fullPage: true });
  await page.close();
  return file;
}

async function captureAll({ browser, page, shots, mockup, errors }) {
  fs.mkdirSync(shots, { recursive: true });
  const dir = path.join(shots, 'presets');
  fs.mkdirSync(dir, { recursive: true });
  await page.evaluate(() => window.WsCompanion.setCoLeadBeat('working'));
  await page.waitForFunction(() => {
    const co = window.WsCompanion.debugStage().vrm.coLead;
    return co && co.laptopHidden === false && co.hasLaptopProp;
  }, null, { timeout: 25_000 });
  const report = {};
  for (const theme of ['dark', 'light']) {
    await setTheme(page, theme);
    const taken = [];
    for (const shot of SHOTS) taken.push(await shoot(page, dir, theme, shot));
    report[theme] = taken.map(({ name, anchor, tail, position, slot, canvas }) => ({ name, anchor, tail, position, slot, canvas }));
    await sheet(browser, shots, theme, taken);
  }
  fs.writeFileSync(path.join(shots, 'capture-report.json'), JSON.stringify(report, null, 1));
  if (mockup && fs.existsSync(mockup)) {
    const ref = await browser.newPage({ viewport: { width: 1500, height: 900 }, colorScheme: 'dark' });
    await ref.goto('file://' + mockup);
    await ref.waitForSelector('#g1 .card');
    await ref.screenshot({ path: path.join(shots, 'mockup.png'), fullPage: true });
    await ref.locator('#g1').screenshot({ path: path.join(shots, 'mockup-g1.png') });
    await ref.locator('#g2').screenshot({ path: path.join(shots, 'mockup-g2.png') });
    await ref.close();
    const both = await browser.newPage({ viewport: { width: 2400, height: 900 } });
    const b64 = f => fs.readFileSync(path.join(shots, f)).toString('base64');
    await both.setContent('<style>body{margin:0;background:#111;display:flex;gap:12px;align-items:flex-start}img{width:1180px}</style>' +
      '<img src="data:image/png;base64,' + b64('mockup.png') + '"><img src="data:image/png;base64,' + b64('capture-sheet-dark.png') + '">');
    await both.waitForFunction(() => [...document.images].every(i => i.complete));
    await both.screenshot({ path: path.join(shots, 'side-by-side.png'), fullPage: true });
    await both.close();
  }
  console.log('captured ' + SHOTS.length + ' presets x 2 themes into ' + shots + '; see capture-report.json');
  assert.deepEqual(errors, []);
}

module.exports = { captureAll };
