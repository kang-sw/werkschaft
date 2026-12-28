#!/usr/bin/env node
import { createRequire } from 'node:module';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { dirname, join, resolve } from 'node:path';
import { existsSync, readFileSync, writeFileSync, mkdirSync, mkdtempSync, rmSync, renameSync } from 'node:fs';
import { createHash } from 'node:crypto';
import { spawn, execFileSync } from 'node:child_process';
import { once } from 'node:events';
import { tmpdir } from 'node:os';
import assert from 'node:assert/strict';

const { chromium } = createRequire(import.meta.url)('playwright');

const dir=join(process.cwd(),'draft'), work=process.cwd();
const html=join(process.env.OUT,'document.html');
const sync=JSON.parse(readFileSync(join(dir,'sync-manifest.json')));
assert.equal(createHash('sha256').update(readFileSync(html)).digest('hex'),sync.documentSha256);
const chapters=sync.chapters.map(c=>sync.steps.slice(c.firstStep,c.lastStep+1));
const url = pathToFileURL(html);
url.search='capture=1';
assert.equal(sync.steps.length,76);
assert.equal(sync.steps[72].motionRate,1);
assert(sync.chapters.every(c=>c.tempo===1));
const dict=[];
const browser=await chromium.launch();
const parts = chapters.map((_,i) => 'chapter-'+i+'.mp4');
const colour = ['-colorspace','bt709','-color_primaries','bt709','-color_trc','bt709','-color_range','tv'];
const running = new Set();
async function chapter(k) {
  const rows = chapters[k], first = rows[0].step;
  const finished = join(work,parts[k]);
  if (existsSync(finished)) {
    const proof=JSON.parse(readFileSync(join(work,'qa','capture-'+k+'.json')));
    assert.equal(proof.sha,sync.documentSha256);
    assert.deepEqual(proof.errors,[]);
    const count = +execFileSync('ffprobe',['-v','error','-select_streams','v:0','-show_entries','stream=nb_frames','-of','csv=p=0',finished]);
    assert.equal(count,rows.at(-1).endFrame-rows[0].startFrame);
    return;
  }
  const partial = join(work,'tmp-'+process.pid+'-'+parts[k]);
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
  const ff = spawn('ffmpeg',['-nostdin','-v','error','-n','-f','image2pipe','-framerate','30',
    '-threads','2','-c:v','png','-i','pipe:0','-an','-vf','scale=in_range=pc:out_range=tv:out_color_matrix=bt709,format=yuv420p',
    '-filter_threads','2','-c:v','libx264','-profile:v','high','-crf','18','-preset','medium','-pix_fmt','yuv420p','-threads','3',
    '-r','30','-video_track_timescale','30000',...colour,partial],{stdio:['pipe','ignore','inherit']});
  running.add(ff);
  ff.stdin.on('error',e => errors.push(e.message));
  const exit = once(ff,'close');
  for (const row of rows) {
    const s = await p.evaluate(([i,first]) => {
      const m=window.__mg;
      if (i===first) m.seek(i,0);
      else { m.advance(1000/30); window.__motionDeck.next(); }
      return m.state();
    },[row.step,first]);
    assert.equal(s.step,row.step);
    assert.equal(s.localMs,0);
    let previous, run=0, longest=0, changes=0;
    for (let f=0; f<row.frameCount; f++) {
      // Time is computed from the frame index, so no wall-clock jitter or cumulative error.
      if (f) await p.evaluate(t => window.__mg.advance(t-window.__mg.time()),s.T+f*1000/30*row.motionRate);
      if(row.step===72) {
        const diag=await p.evaluate(()=>({
          ms:window.__mg.state().localMs,
          cmd:document.querySelector('#cm66').textContent,
          words:[...document.querySelectorAll('.wd6')].filter(e=>e.style.visibility!=='hidden').map(e=>e.textContent.trim()),
          reply:+document.querySelector('#rp6').style.opacity,
          chips:[...document.querySelectorAll('.rc6 span')].map(e=>+e.style.opacity)
        }));
        const ms=f*1000/30;
        assert(Math.abs(diag.ms-ms)<.001);
        assert.deepEqual(diag.words,row.voiceSync.words.filter(w=>ms>w.atMs).map(w=>w.text));
        assert.equal(diag.cmd,ms<row.sendMs?row.voiceSync.prefix:'');
        if(ms<row.replyMs)assert.equal(diag.reply,0);
        if(ms>=row.visualSettleMs)assert(diag.reply===1&&diag.chips.length===2&&diag.chips.every(v=>v===1));
        if(f===0||diag.words.length!==dict.at(-1).count||f===row.frameCount-1)
          dict.push({frame:f,global:row.startFrame+f,ms,count:diag.words.length,reply:diag.reply});
      }
      const frame=await raster();
      assert(frame.readUInt32BE(16)===1920 && frame.readUInt32BE(20)===1080);
      const hash=createHash('sha256').update(frame).digest('hex');
      if(hash===previous) run++;
      else { changes++; run=0; }
      previous=hash;
      longest=Math.max(longest,run);
      assert(!errors.length && !ff.stdin.destroyed,errors.join(' '));
      if(!ff.stdin.write(frame)) await once(ff.stdin,'drain');
    }
    assert(changes>1, 'No motion in step '+row.step);
    const info={step:row.step,frames:row.frameCount,changes,longestHoldFrames:longest};
    console.log(JSON.stringify(info));
    writeFileSync(join(work,'qa','step-'+row.step+'.json'),JSON.stringify(info));
  }
  ff.stdin.end();
  assert.equal((await exit)[0],0);
  running.delete(ff);
  assert.deepEqual(errors,[]);
  await ctx.close();
  if (k===7) {
    assert.equal(dict.length,15);
    writeFileSync(join(work,'qa','dictation.json'),JSON.stringify(dict));
  }
  assert.equal(createHash('sha256').update(readFileSync(html)).digest('hex'),sync.documentSha256);
  writeFileSync(join(work,'qa','capture-'+k+'.json'),JSON.stringify({sha:sync.documentSha256,errors,frames:rows.at(-1).endFrame-rows[0].startFrame}));
  renameSync(partial,finished);
}
try {
  // Keep a whole chapter on one page to preserve ambient motion between beats.
  const jobs = chapters.map((rows,i)=>({i,n:rows.at(-1).endFrame-rows[0].startFrame})).sort((a,b)=>(b.i===7)-(a.i===7)||b.n-a.n);
  await Promise.all(Array.from({length:3},async()=>{while(jobs.length) await chapter(jobs.shift().i);}));
  const list=join(work,'chapters.txt');
  writeFileSync(list,parts.map(name=>'file '+name+'\n').join(''));

}finally{
 for (const ff of running)ff.kill();
 await browser.close();
}
