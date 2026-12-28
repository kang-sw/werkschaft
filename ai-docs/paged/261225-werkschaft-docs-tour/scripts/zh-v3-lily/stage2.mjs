import { createRequire } from 'node:module';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { dirname, join } from 'node:path';
import { readFileSync, writeFileSync, mkdirSync } from 'node:fs';
import { createHash } from 'node:crypto';
import assert from 'node:assert/strict';

assert.equal(process.env.GO_STAGE2_CAPTURE,'1','Capture requires the lead’s GO_STAGE2_CAPTURE and Playwright grant');
assert(process.env.NODE_PATH,'Set NODE_PATH to the granted Playwright module directory');
const { chromium } = createRequire(process.env.NODE_PATH + '/')('playwright');
export const checkDictation=createRequire(import.meta.url)('./dictation-check.js');
export const root=dirname(fileURLToPath(import.meta.url)), work=join(root,'stage2'), qa=join(work,'qa');
const tour=join(root,'..','..');
export const deck=join(tour,'deck-zh-v3'), video=join(tour,'video-zh-v3-lily');
export const html=join(deck,'document.html'), schedule=join(video,'sync-manifest.json');
export const hash=b=>createHash('sha256').update(b).digest('hex');
export const sha=path=>hash(readFileSync(path));
export const syncSha='dfb6564e933255a05209382a0cbe248f649f5964366d545e1778850279e71fcb';
export const sync=JSON.parse(readFileSync(schedule,'utf8'));
export const chapters=sync.chapters.map(c=>sync.steps.slice(c.firstStep,c.lastStep+1));
export const workers=2,poster=9642;
export function pins(){
  assert.equal(sha(schedule),syncSha);
  assert.equal(sha(html),sync.documentSha256);
  assert.equal(sha(join(deck,'preview','index.html')),sync.documentSha256);
}
pins();
assert.deepEqual([sync.totalFrames,sync.durationSeconds,sync.fps,chapters.length,sync.steps.length],[9648,321.6,30,8,76]);
assert.deepEqual(chapters.flat(),sync.steps);
assert(sync.chapters.every(c=>c.tempo===1));
for(const [i,r] of sync.steps.entries()){
  assert.equal(r.step,i);
  assert.equal(r.startFrame,i?sync.steps[i-1].endFrame:0);
  assert.equal(r.startFrame+r.frameCount,r.endFrame);
  assert(r.motionRate>=1 && (r.frameCount-1)*1000/30*r.motionRate>r.visualSettleMs);
}
assert.equal(sync.steps.at(-1).endFrame,sync.totalFrames);
const d=sync.steps[72];
assert.deepEqual([d.startFrame,d.endFrame,d.motionRate,d.refineMs,d.sendMs,d.replyMs,d.visualSettleMs],[8997,9176,1,4024,4464,4724,5524]);
assert.equal(d.voiceSync.words.map(w=>w.text).join('|'),'文档的|审查|简化|一点，|再给我|看看|还有|什么|能调的。');
assert.deepEqual(d.wordAppearanceFrames,[9003,9015,9030,9041,9061,9071,9085,9091,9098]);
assert(d.frameCount*1000/30-d.visualSettleMs>=400);
mkdirSync(qa,{recursive:true});
const url=pathToFileURL(html);
url.search='capture=1';
export function launch(){
  return chromium.launch({headless:true,args:['--use-mock-keychain','--password-store=basic']});
}
export function record(file,data){writeFileSync(join(qa,file+'.json'),JSON.stringify(data,null,2)+'\n');}
export function proof(file){return JSON.parse(readFileSync(join(qa,file+'.json'),'utf8'));}
export async function openChapter(browser,first){
  const ctx = await browser.newContext({ viewport:{width:1280,height:720},deviceScaleFactor:1.5, offline:true });
  const p = await ctx.newPage(), errors=[];
  p.on('console',m=>{if(m.type()==='error')errors.push('console error '+m.text().slice(0,120));});
  p.on('pageerror', e => errors.push(e.message));
  p.on('request', q => { if (!/^(file|data|about|blob):/.test(q.url())) errors.push('External request'); });
  await p.goto(url.href);
  assert.deepEqual(await p.evaluate(()=>JSON.parse(document.getElementById('mg-narration-manifest').textContent).steps[72].voiceSync),sync.steps[72].voiceSync);
  await p.waitForFunction(() => window.__mg && window.__motionDeck && document.querySelector('.mg-scene.is-active'));
  assert(await p.evaluate(async () => {
    await document.fonts.ready;
    return window.__mg.isVirtual() && window.__motionDeck.getState().capture &&
      !document.querySelector('.mg-hud') && getComputedStyle(document.querySelector('.mg-captions')).display==='none';
  }), 'Virtual clock and clean capture required');
  const cdp = await ctx.newCDPSession(p);
  const ratio = await p.evaluate(() => window.devicePixelRatio);
  assert.equal(ratio, 1.5);
  // CDP may default to CSS pixels even when the page runs at device scale.
  const clip = { x:0, y:0, width:1280, height:720, scale:1 };
  const raster = async () => Buffer.from((await cdp.send('Page.captureScreenshot',
    {format:'png', optimizeForSpeed:true, fromSurface:true,clip,captureBeyondViewport:true})).data, 'base64');
  // Discard cold glyph and layer rasters, then replay on a single clock per chapter.
  await p.evaluate(i => {window.__mg.seek(i, 800);}, first);
  let warm = await raster();
  if (warm.readUInt32BE(16)===1280) {
    clip.scale = ratio;
    warm = await raster();
  }
  assert.equal(warm.readUInt32BE(16),1920);
  assert.equal(warm.readUInt32BE(20),1080);
  return {ctx,p,raster,errors,cdp};
}
export async function enter(p,row,first){
  const s=await p.evaluate(([i,first])=>{
    const m=window.__mg;
    if(i===first)m.seek(i,0);
    else {m.advance(1000/30);window.__motionDeck.next();}
    return m.state();
  },[row.step,first]);
  assert.equal(s.step,row.step);
  assert.equal(s.localMs,0);
  return s.T;
}
export async function advance(p,row,start,f){
  if(f)await p.evaluate(t=>window.__mg.advance(t-window.__mg.time()),start+f*1000/30*row.motionRate);
}
export function validateDictation(dict){
  assert.deepEqual(dict.map(d=>d.count),[0,1,2,3,4,5,6,7,8,9,9]);
  assert.deepEqual(dict.slice(1,-1).map(d=>d.global),sync.steps[72].wordAppearanceFrames);
  assert.equal(dict.at(-1).global,9175);
  assert.equal(dict.at(-1).reply,1);
}
