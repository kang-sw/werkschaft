import {createRequire} from 'node:module';
import {fileURLToPath,pathToFileURL} from 'node:url';
import {dirname,join} from 'node:path';
import {mkdirSync,readFileSync,writeFileSync,renameSync} from 'node:fs';
import {createHash} from 'node:crypto';
import assert from 'node:assert/strict';
import dict from './dictation-check.js';

assert.equal(process.argv[2],'GO_STAGE2_CH0708','Stage 2 authorization required');
process.umask(0o077);
export const home=dirname(fileURLToPath(import.meta.url));
export const work=join(home,'stage2');
export const qa=join(work,'qa');
const root=join(home,'..','..');
const deck=join(root,'deck-ja-v3');
const html=join(deck,'document.html');
const manifest=join(root,'video-ja-v3-lily','sync-manifest.json');
const url=pathToFileURL(html);
url.search='capture=1';
export const load=file=>JSON.parse(readFileSync(file,'utf8'));
export const sha=data=>createHash('sha256').update(data).digest('hex');
export const save=(name,obj)=>{
  const file=join(qa,name+'.json'),tmp=file+'.tmp';
  writeFileSync(tmp,JSON.stringify(obj,null,2)+'\n'); renameSync(tmp,file);
};
const report=load(join(home,'stage1-report.json'));
export const sync=load(manifest);
export const signature=sha(readFileSync(manifest));
export function locked(){
  assert.equal(sha(readFileSync(html)),sync.documentSha256);
  assert.equal(sha(readFileSync(join(deck,'preview','index.html'))),sync.documentSha256);
  assert.equal(sha(readFileSync(manifest)),signature);
  assert.equal(signature,report.files['sync-manifest.json']);
  assert.equal(sync.documentSha256,'6702612d7f76f195a7c3a1764be1987984f99f44ff272218067e6a687b915875');
  assert.equal(signature,'0c9067b1ab53f35ae056ad0094fb07eed72249fa530cd8f779928f148e408926');
}
locked();
assert.deepEqual([sync.totalFrames,sync.fps,sync.durationSeconds,sync.chapters.length,sync.steps.length],[11238,30,374.6,8,76]);
assert(sync.chapters.every(c=>c.tempo===1));
assert.deepEqual(sync.steps.filter(r=>r.motionRate!==1).map(r=>r.step),[6,35,36,37]);
const r=sync.steps[72];
assert.deepEqual([r.startFrame,r.endFrame,r.motionRate,r.frameCount],[10469,10662,1,193]);
export const chapters=sync.chapters.map(c=>sync.steps.slice(c.firstStep,c.lastStep+1));
for (const [i,row] of sync.steps.entries()) {
  assert.equal(row.startFrame,i?sync.steps[i-1].endFrame:0);
  assert.equal(row.endFrame-row.startFrame,row.frameCount);
  assert((row.frameCount-1)*1000/30*row.motionRate>=row.visualSettleMs);
}
export async function launch(){
  assert(process.env.NODE_PATH,'missing Playwright grant path');
  const {chromium}=createRequire(process.env.NODE_PATH + '/')('playwright');
  mkdirSync(qa,{recursive:true});
  const executablePath=join(process.env.PLAYWRIGHT_BROWSERS_PATH,'chromium_headless_shell-1255','chrome-headless-shell-mac-arm64','chrome-headless-shell');
  return chromium.launch({headless:true,executablePath,args:['--use-mock-keychain','--password-store=basic']});
}

// One virtual clock per chapter. Preflight and capture follow the same entry and advance path.
export async function play(browser,k,{choose,visit}) {
  const ctx=await browser.newContext({viewport:{width:1280,height:720},deviceScaleFactor:1.5,offline:true,locale:'ja-JP'});
  const rows=chapters[k], first=rows[0].step, errors=[],states=[];
  try {
    const page=await ctx.newPage();
    page.on('pageerror',e=>errors.push(e.message));
    page.on('console',m=>{if(m.type()==='error') errors.push(m.text().slice(0,180));});
    page.on('request',q=>{if(!/^(file|about|data|blob):/.test(q.url())) errors.push('External request');});
    await page.goto(url.href);
    await page.waitForFunction(()=>window.__mg && window.__motionDeck && document.querySelector('.mg-scene.is-active'));
    const metadata=await page.evaluate(async()=>{
      await document.fonts.ready;
      const m=JSON.parse(document.getElementById('mg-narration-manifest').textContent);
      return {clean:window.__mg.isVirtual() && window.__motionDeck.getState().capture &&
          !document.querySelector('.mg-hud') && getComputedStyle(document.querySelector('.mg-captions')).display==='none',
        ratio:window.devicePixelRatio, sync:m.steps[72].voiceSync, rates:m.steps.map(s=>s.motionRate)};
    });
    assert(metadata.clean); assert.equal(metadata.ratio,1.5);
    assert.deepEqual(metadata.sync,r.voiceSync);
    assert.deepEqual(metadata.rates,sync.steps.map(s=>s.motionRate));
    const cdp=await ctx.newCDPSession(page),clip={x:0,y:0,width:1280,height:720,scale:1};
    const png=async()=>Buffer.from((await cdp.send('Page.captureScreenshot',{
      format:'png',optimizeForSpeed:true,fromSurface:true,clip,captureBeyondViewport:true})).data,'base64');
    const raster=async()=>{
      const data=await png();
      assert.equal(data.readUInt32BE(16),1920); assert.equal(data.readUInt32BE(20),1080);
      return data;
    };
    await page.evaluate(i=>{window.__mg.seek(i,800);},first);
    if ((await png()).readUInt32BE(16)===1280) clip.scale=1.5;
    await raster();
    for (const row of rows) {
      const s=await page.evaluate(([i,initial,prevRate])=>{
        const m=window.__mg;
        if (initial) m.seek(i,0);
        else { m.advance(1000/30*prevRate); window.__motionDeck.next(); }
        return m.state();
      },[row.step,row.step===first,sync.steps[row.step-1]?.motionRate??1]);
      assert.equal(s.step,row.step); assert.equal(s.localMs,0);
      for(let f=0; f<row.frameCount; ++f) {
        const selected=choose(row,f);
        if (!selected && row.step!==72 && f!==row.frameCount-1) continue;
        if(f) await page.evaluate(t=>{window.__mg.advance(t-window.__mg.time());},s.T+f*1000/30*row.motionRate);
        if(row.step===72) await dict.check(page,row,f,states);
        assert.deepEqual(errors,[]);
        if(selected) await visit({row,f,page,raster,cdp});
      }
    }
    if(k===7) dict.verify(r,states);
    assert.deepEqual(errors,[]);
    locked();
    return {chapter:sync.chapters[k].chapter,sha:sync.documentSha256,signature,errors,states,frames:sync.chapters[k].frameCount};
  } finally { await ctx.close(); }
}
