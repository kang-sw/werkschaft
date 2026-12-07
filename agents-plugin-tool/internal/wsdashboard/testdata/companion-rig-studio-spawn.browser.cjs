"use strict";
const assert = require("node:assert/strict");
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, packID] = process.argv.slice(2);
const debug = page => page.evaluate(() => window.WsRigStudio.getStageDebug());
const waitInstance = (page, key, anchor) => page.waitForFunction(([key, anchor]) => {
  const s = window.WsRigStudio.getStageDebug().spawns;
  const i = s?.instances.find(i => i.key === key);
  return i?.visible && i.resolved && (!anchor || i.anchor === anchor);
}, [key, anchor], { timeout: 15_000 }).catch(async error => {
  console.error("SPAWN_DIAG", await page.evaluate(() => ({
    stage: window.WsRigStudio.getStageDebug(),
    simulator: {...document.getElementById("studioSim").dataset},
    log: document.querySelector(".rsa-sim-log")?.textContent,
  })));
  throw error;
});
(async () => {
 const browser = await chromium.launch({headless:true,args:["--use-gl=angle","--use-angle=swiftshader","--enable-unsafe-swiftshader","--ignore-gpu-blocklist"]});
 const errors = [];
 const page = await browser.newPage({viewport:{width:1440,height:900},colorScheme:"dark"});
 page.on("pageerror", error => errors.push(error.message));
 await page.addInitScript(() => {
  if (self !== top) return;
  const workers = navigator.serviceWorker;
  if (workers) Object.getPrototypeOf(workers).register = async () => { throw new Error("No service workers in fixture"); };
 });
 try {
  await page.goto(base+"/companion/studio?pack="+encodeURIComponent(packID));
  await page.waitForFunction(id => window.WsRigStudio?.getState()?.packId === id && window.WsRigStudio.getStageDebug()?.ready,packID,{timeout:45000});
  await page.waitForFunction(() => document.getElementById("studioSim")?.dataset.contract === "update");
  await page.evaluate(async () => {
   const S = window.WsCompanion._rigStudio;
   await S.selectClip("mark_qa");
   S.setPlaying(false);
   // Cross both authored marks through the real Studio scrub preview.
   for (const t of [0,.5,4.8]) { S.state.playTime=t; S.state.v2Total=t; S.evaluateCurrentPose(); }
  });
  assert.equal((await debug(page)).spawns.received,0,"scrubbing across marks emits no spawn");
  assert.equal((await debug(page)).spawns.live,0);

  await page.locator('[data-drawer-tab="sm"]').click();
  await page.locator('[data-sim-field="clip"]').selectOption("mark_qa");
  await page.waitForFunction(() => document.querySelector('[data-sim-field="mark"]')?.options.length === 2);
  assert.deepEqual(await page.locator('[data-sim-field="mark"] option').allTextContents(),["m1 · 0.400s","m_end · 4.600s"]);
  await page.locator('[data-sim-preset="clip_mark"]').click();
  await waitInstance(page,"scripted_dot","palm_r");
  let s = (await debug(page)).spawns;
  assert.equal(s.received,1,"manual mark reaches update exactly once");
  assert.equal(s.instances[0].source,"mixer");
  assert.equal(s.instances[0].texture,"ready");
  assert.equal(s.instances[0].layer,"scene");
  console.log("compiled picker -> one clip:mark -> visible pack sticker verified");

  await page.locator('[data-sim-action="stop"]').click();
  await page.waitForFunction(() => window.WsRigStudio.getStageDebug().spawns.live === 0);
  const before = (await debug(page)).spawns.received;
  // This preset starts mixer playback; only playing through m1 can spawn.
  await page.locator("#studioSim details").evaluateAll(els => els.forEach(el => {el.open=true;}));
  await page.locator('[data-sim-preset="lead_tool"]').first().click();
  await waitInstance(page,"scripted_dot","palm_r");
  s = (await debug(page)).spawns;
  assert.equal(s.received,before+1);
  assert.equal(s.instances.find(i => i.key === "scripted_dot").owner,"held");
  console.log("mixer playback mark -> scripted sticker verified; scrub stayed silent");
  await page.locator('[data-sim-action="stop"]').click();

  // The same pop API resolves the actual Studio prop selector mask.
  for (const [prop,anchor] of [["laptop","laptop#top"],["none","head#top"]]) {
   const key = await page.evaluate(prop => {
    const stage = window.WsCompanion._rigStudio.stage;
    stage.setProp(prop);
    return stage.pop({id:"mail_new",at:"laptop",ttlMs:3000});
   },prop);
   assert.equal(key,"pop:mail_new");
   await waitInstance(page,key,anchor);
   assert.equal((await debug(page)).propsVisible["ws-colead-laptop"],prop === "laptop");
  }
  console.log("shown laptop pop and hidden laptop head fallback verified");
  await page.evaluate(() => window.WsCompanion._rigStudio.stage.clearSpawns("reset"));
  for (const [id,icon] of [["unread_mail","mail_new"],["subagent_spawn","agent_spawn"],["subagent_return","agent_done"]]) {
   await page.locator('[data-sim-preset="'+id+'"]').first().click();
   await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
   assert.ok(!(await debug(page)).spawns.instances.some(i => i.key === "pop:"+icon), "update script owns its cues");
  }
  console.log("simulator update notifications produce no host cue pops");

  // Static reduced-motion pops must expire even with no mixer transport.
  await page.locator('[data-sim-action="stop"]').click();
  await page.emulateMedia({reducedMotion:"reduce"});
  await page.evaluate(() => {
   const S=window.WsCompanion._rigStudio;
   S.stage.pop({id:"sparkle",at:"head",ttlMs:300});
  });
  await waitInstance(page,"pop:sparkle","head#top");
  await page.waitForFunction(() => window.WsRigStudio.getStageDebug().spawns.live === 0);
  assert.equal((await debug(page)).spawns.animating,false);
  assert.deepEqual(errors,[]);
  console.log("PASS companion-rig-studio-spawn");
 } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exit(1); });
