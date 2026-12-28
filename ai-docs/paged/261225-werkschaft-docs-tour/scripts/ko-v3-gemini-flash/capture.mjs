#!/usr/bin/env node
import { createRequire } from 'node:module';
import { pathToFileURL } from 'node:url';
import { join } from 'node:path';
import { existsSync, readFileSync, writeFileSync, renameSync } from 'node:fs';
import { createHash } from 'node:crypto';
import { spawn, execFileSync } from 'node:child_process';
import { once } from 'node:events';
import assert from 'node:assert/strict';

process.umask(0o077);
const { chromium } = createRequire(process.env.NODE_PATH + '/')('playwright');
const work=process.cwd();
const pre=process.argv[2]==='--preflight';
assert(pre||process.argv[2]==='--encode');
const json=(...path)=>JSON.parse(readFileSync(join(...path)));
const sha=b=>createHash('sha256').update(b).digest('hex');
const cfg=json(work,'config.json');
const html=join(cfg.deck,'document.html');
const syncbuf=readFileSync(join(cfg.outputs,'sync-manifest.json'));
assert.equal(sha(syncbuf),cfg.sync);
const sync=JSON.parse(syncbuf);
assert.equal(sha(readFileSync(html)),cfg.sha);
const chapters=sync.chapters.map(c=>sync.steps.slice(c.firstStep,c.lastStep+1));
const url=pathToFileURL(html);
url.search='capture=1';
assert.equal(sync.steps.length,76);
assert.equal(sync.steps[72].motionRate,1);
assert(sync.chapters.every(c=>c.tempo===1));
if (!pre) {
  const proof=readFileSync(join(work,'qa','preflight.json'));
  assert.equal(readFileSync(join(work,'qa','approved-preflight'),'utf8').trim(),sha(proof));
  assert.equal(JSON.parse(proof).sha,cfg.sha);
}
const dict=[],images=[];
const browser=await chromium.launch({headless:true,args:['--use-mock-keychain','--password-store=basic']});
const clock=async(p,row,first)=>{
  const s=await p.evaluate(([i,first])=>{
    const m=window.__mg;
    if(i===first) m.seek(i,0);
    else {m.advance(1000/30);window.__motionDeck.next();}
    return m.state();
  },[row.step,first]);
  assert.equal(s.step,row.step);
  assert.equal(s.localMs,0);
  return s.T;
};
async function advance(p,t,row,start,stop) {
  await p.evaluate(([t,rate,start,stop])=>{
    const m=window.__mg;
    for(let i=start;i<=stop;i++) m.advance(t+i*1000/30*rate-m.time());
  },[t,row.motionRate,start,stop]);
}
async function dictation(p,row,f) {
  const diag=await p.evaluate(()=>{
    const opacity=s=>+document.querySelector(s).style.opacity;
    const vis=[...document.querySelectorAll('.wd6')].filter(e=>e.style.visibility!=='hidden');
    const rect=e=>[...e.getClientRects()].map(r=>[r.x,r.y,r.width,r.height]);
    return {ms:window.__mg.state().localMs,cmd:document.querySelector('#cm66').textContent,
      words:vis.map(e=>e.textContent.trim()),alpha:vis.map(e=>+e.style.opacity),
      rect:vis.length?rect(vis.at(-1)):[],caret:rect(document.querySelector('#car6')),
      refining:opacity('#cap6 .b'),sent:opacity('#ub6'),reply:opacity('#rp6'),
      chips:[...document.querySelectorAll('.rc6 span')].map(e=>+e.style.opacity)};
  });
  const ms=f*1000/30;
  assert(Math.abs(diag.ms-ms)<.001);
  assert.deepEqual(diag.words,row.voiceSync.words.filter(w=>ms>w.atMs).map(w=>w.text));
  assert(diag.alpha.every(a=>a>0&&a<=1));
  assert.equal(diag.cmd,ms<row.sendMs?row.voiceSync.prefix:'');
  assert.equal(diag.refining>0,ms>row.refineMs);
  assert.equal(diag.sent>0,ms>row.sendMs);
  assert.equal(diag.reply>0,ms>row.replyMs);
  if(ms>=row.visualSettleMs)assert(diag.reply===1&&diag.chips.length===2&&diag.chips.every(v=>v===1));
  dict.push({frame:f,global:row.startFrame+f,count:diag.words.length,...diag});
}
async function fonts(cdp, step) {
  const selectors={48:['#qf .w5 span'],62:['.s5b .best[data-b="1"]'],64:['.s5b .ln em','.s5b .ln b span'],69:['.cb6 b'],72:['#cm66','.wd6']};
  if(!selectors[step])return {};
  const {root}=await cdp.send('DOM.getDocument');
  const result={};
  for (const selector of selectors[step]) {
    const {nodeId}=await cdp.send('DOM.querySelector',{nodeId:root.nodeId,selector});
    if(nodeId)result[selector]=(await cdp.send('CSS.getPlatformFontsForNode',{nodeId})).fonts;
  }
  return result;
}
async function geometry(p) {
  return p.evaluate(()=>{
    const out=[];
    for(const e of document.querySelectorAll('.mg-scene.is-active :is(#qf .w5 span,.s5b .best[data-b="1"],.s5b .ln em,.cb6 b,#cm66,.wd6,#rp6 .rc6 span)')) {
      let opacity=1;
      for(let a=e;a;a=a.parentElement) {
        const cs=getComputedStyle(a);
        if(cs.display==='none'||cs.visibility==='hidden'){opacity=0;break;}
        opacity*=Number(cs.opacity);
      }
      if(opacity<.05)continue;
      const box=r=>[r.left,r.top,r.right,r.bottom].map(x=>Math.round(x*10)/10);
      const parent=e.closest('#qf,.cb6,#cz6,#rp6') || e.parentElement;
      const range=document.createRange();
      range.selectNodeContents(e);
      const seg=e.matches('.ln em')?e.nextElementSibling:null;
      out.push({text:e.textContent.trim(),size:getComputedStyle(e).fontSize,box:box(e.getBoundingClientRect()),
                rects:[...range.getClientRects()].map(box),parent:box(parent.getBoundingClientRect()),
                bar:seg?box(seg.getBoundingClientRect()):undefined});
    }
    return out;
  });
}
const parts = chapters.map((_,i) => 'chapter-'+i+'.mp4');
const colour = ['-colorspace','bt709','-color_primaries','bt709','-color_trc','bt709','-color_range','tv'];
const running = new Set();
async function chapter(k) {
  const rows = chapters[k], first = rows[0].step;
  const finished = join(work,parts[k]);
  if (!pre && existsSync(finished)) {
    const proof=JSON.parse(readFileSync(join(work,'qa','capture-'+k+'.json')));
    assert.equal(proof.sha,cfg.sha);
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
  if(pre) {
    await cdp.send('DOM.enable');
    await cdp.send('CSS.enable');
    for(const row of rows) {
      const t=await clock(p,row,first);
      const targets=new Set((cfg.preflight[row.step]||[]).map(x=>x<0?row.frameCount+x:x));
      let next=1;
      for(let f=0;f<row.frameCount;f++){
        if(!targets.has(f)&&row.step!==72&&f!==row.frameCount-1)continue;
        if(f>=next)await advance(p,t,row,next,f);
        next=f+1;
        if(row.step===72)await dictation(p,row,f);
        if(!targets.has(f))continue;
        const png=await raster();
        assert(png.readUInt32BE(16)===1920&&png.readUInt32BE(20)===1080);
        const filename='s'+String(row.step).padStart(2,'0')+'-'+String(f).padStart(3,'0')+'.png';
        writeFileSync(join(work,'pre',filename),png);
        images.push({filename,sha:sha(png),step:row.step,frame:row.startFrame+f,
                     geometry:await geometry(p),fonts:await fonts(cdp,row.step)});
        console.log(filename,row.startFrame+f);
      }
    }
    if(k===7)assert.equal(dict.length,203);
    assert.deepEqual(errors,[]);
    await ctx.close();
    return;
  }
  const ff = spawn('ffmpeg',['-nostdin','-v','error','-n','-f','image2pipe','-framerate','30',
    '-threads','2','-c:v','png','-i','pipe:0','-an','-vf','scale=in_range=pc:out_range=tv:out_color_matrix=bt709,format=yuv420p',
    '-filter_threads','2','-c:v','libx264','-profile:v','high','-crf','18','-preset','medium','-pix_fmt','yuv420p','-threads','2',
    '-r','30','-video_track_timescale','30000',...colour,partial],{stdio:['pipe','ignore','inherit']});
  running.add(ff);
  ff.stdin.on('error',e => errors.push(e.message));
  const exit = once(ff,'close');
  for (const row of rows) {
    const t=await clock(p,row,first);
    let previous, run=0, longest=0, changes=0;
    for (let f=0; f<row.frameCount; f++) {
      // Time is computed from the frame index, so no wall-clock jitter or cumulative error.
      if(f)await advance(p,t,row,f,f);
      if(row.step===72)await dictation(p,row,f);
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
    assert.equal(dict.length,203);
    writeFileSync(join(work,'qa','dictation.json'),JSON.stringify(dict));
  }
  assert.equal(createHash('sha256').update(readFileSync(html)).digest('hex'),cfg.sha);
  writeFileSync(join(work,'qa','capture-'+k+'.json'),JSON.stringify({sha:cfg.sha,errors,frames:rows.at(-1).endFrame-rows[0].startFrame}));
  renameSync(partial,finished);
}
try {
  // Keep a whole chapter on one page to preserve ambient motion between beats.
  if(pre) {
    for(let k=0;k<8;k++)await chapter(k);
    assert.equal(images.length,Object.values(cfg.preflight).flat().length);
    writeFileSync(join(work,'qa','preflight.json'),JSON.stringify({sha:cfg.sha,version:browser.version(),images,dict}));
    console.log('Preflight checked',images.length,'frames and',dict.length,'dictation states');
  } else {
  const jobs = chapters.map((rows,i)=>({i,n:rows.at(-1).endFrame-rows[0].startFrame})).sort((a,b)=>(b.i===7)-(a.i===7)||b.n-a.n);
  await Promise.all(Array.from({length:2},async()=>{while(jobs.length) await chapter(jobs.shift().i);}));
  const list=join(work,'chapters.txt');
  writeFileSync(list,parts.map(name=>'file '+name+'\n').join(''));

  }
}finally{
 for (const ff of running)ff.kill();
 await browser.close();
}
