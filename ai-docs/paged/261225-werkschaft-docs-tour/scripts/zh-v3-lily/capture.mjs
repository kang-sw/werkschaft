#!/usr/bin/env node
import { join } from 'node:path';
import { existsSync, writeFileSync, renameSync } from 'node:fs';
import { spawn, execFileSync } from 'node:child_process';
import { once } from 'node:events';
import assert from 'node:assert/strict';
import { launch, pins, work, sync, syncSha, chapters, workers, openChapter, enter, advance,
         checkDictation, validateDictation, record, proof, hash, sha } from './stage2.mjs';

const pre=proof('preflight');
assert.equal(pre.syncSha,syncSha);
assert.equal(pre.chaptersChecked.length,8);
assert.equal(new Set(pre.samples.map(s=>s.step)).size,76);
assert.deepEqual(pre.issues,[]);
validateDictation(pre.dict);
const parts=chapters.map((_,k)=>'chapter-'+k+'.mp4');
const colour=['-colorspace','bt709','-color_primaries','bt709','-color_trc','bt709','-color_range','tv'];
const running=new Set();
const browser=await launch();
async function chapter(k){
  pins();
  const rows=chapters[k],first=rows[0].step,frames=sync.chapters[k].frameCount;
  const finished=join(work,parts[k]);
  function count(file){
    return +execFileSync('ffprobe',['-v','error','-select_streams','v:0','-show_entries','stream=nb_frames','-of','csv=p=0',file]);
  }
  if(existsSync(finished)){
    const prev=proof('capture-'+k);
    assert.equal(prev.sha,sync.documentSha256);
    assert.equal(prev.syncSha,syncSha);
    assert.equal(prev.videoSha,sha(finished));
    assert.deepEqual(prev.errors,[]);
    assert.equal(count(finished),frames);
    if(k===7)validateDictation(proof('dictation'));
    return;
  }
  const partial=join(work,'tmp-'+process.pid+'-'+parts[k]);
  const {ctx,p,raster,errors}=await openChapter(browser,first);
  const dict=[];
  const ff = spawn('ffmpeg',['-nostdin','-v','error','-n','-f','image2pipe','-framerate','30',
    '-threads','2','-c:v','png','-i','pipe:0','-an','-vf','scale=in_range=pc:out_range=tv:out_color_matrix=bt709,format=yuv420p',
    '-filter_threads','2','-c:v','libx264','-profile:v','high','-crf','18','-preset','medium','-pix_fmt','yuv420p','-threads','2',
    '-r','30','-video_track_timescale','30000',...colour,'-movflags','+faststart',partial],{stdio:['pipe','ignore','inherit']});
  running.add(ff);
  ff.stdin.on('error',e => errors.push(e.message));
  const exit = once(ff,'close');
  let total=0;
  for(const row of rows){
    const start=await enter(p,row,first);
    let previous,run=0,longest=0,changes=0;
    for(let f=0;f<row.frameCount;f++){
      await advance(p,row,start,f);
      if(row.step===72)await checkDictation(p,row,f,dict);
      const frame=await raster();
      assert.equal(frame.readUInt32BE(16),1920);
      assert.equal(frame.readUInt32BE(20),1080);
      const digest=hash(frame);
      if(digest===previous)run++;
      else {changes++;run=0;}
      previous=digest;
      longest=Math.max(longest,run);
      assert(!errors.length&&!ff.stdin.destroyed,errors.join(' '));
      if(!ff.stdin.write(frame))await once(ff.stdin,'drain');
      total++;
    }
    assert(changes>1,'No motion in step '+row.step);
    const info={step:row.step,frames:row.frameCount,motionRate:row.motionRate,changes,longestHoldFrames:longest};
    console.log(JSON.stringify(info));
    record('step-'+row.step,info);
  }
  ff.stdin.end();
  const [code,signal]=await exit;
  running.delete(ff);
  assert.equal(code,0,'Encoder failed '+signal);
  await ctx.close();
  assert.deepEqual(errors,[]);
  assert.equal(total,frames);
  assert.equal(count(partial),frames);
  if(k===7){
    validateDictation(dict);
    assert.deepEqual(dict,pre.dict);
    record('dictation',dict);
  }
  pins();
  record('capture-'+k,{sha:sync.documentSha256,syncSha,videoSha:sha(partial),frames,errors,workers,threads:2});
  renameSync(partial,finished);
}
try{
  const jobs=chapters.map((_,i)=>i).sort((a,b)=>(b===7)-(a===7)||sync.chapters[b].frameCount-sync.chapters[a].frameCount);
  await Promise.all(Array.from({length:workers},async()=>{while(jobs.length)await chapter(jobs.shift());}));
  pins();
  writeFileSync(join(work,'chapters.txt'),parts.map(n=>'file '+n+'\n').join(''));
}finally{
  for(const ff of running)ff.kill();
  await browser.close();
}
