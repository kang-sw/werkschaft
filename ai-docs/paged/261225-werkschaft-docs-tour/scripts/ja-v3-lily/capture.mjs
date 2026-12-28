import {existsSync,renameSync,writeFileSync} from 'node:fs';
import {join} from 'node:path';
import {spawn,execFileSync} from 'node:child_process';
import {once} from 'node:events';
import assert from 'node:assert/strict';
import {sync,signature,sha,load,save,work,qa,launch,play} from './stage2.mjs';

const preflight=load(join(qa,'preflight.json'));
assert.equal(preflight.signature,signature);
assert.equal(preflight.chapters.length,8);
const browser=await launch(),running=new Set();
const parts=sync.chapters.map((_,k)=>'chapter-'+k+'.mp4');
const colour=['-colorspace','bt709','-color_primaries','bt709','-color_trc','bt709','-color_range','tv'];
const count=path=>Number(execFileSync('ffprobe',['-v','error','-select_streams','v:0','-show_entries','stream=nb_frames','-of','csv=p=0',path]));
const workers=2;

async function chapter(k){
  const chapter=sync.chapters[k];
  const file=join(work,parts[k]), tmp=join(work,'tmp-'+process.pid+'-'+parts[k]);
  const key='capture-'+k;
  if(existsSync(file)){
    const saved=load(join(qa,key+'.json'));
    assert.equal(saved.signature,signature);
    assert.equal(saved.frames,chapter.frameCount);
    assert.equal(saved.version,browser.version());
    assert.deepEqual(saved.errors,[]);
    assert.equal(count(file),chapter.frameCount);
    console.log('Reusing verified',parts[k]); return;
  }
  const encoder=spawn('ffmpeg',['-nostdin','-v','error','-n','-f','image2pipe','-framerate','30',
    '-threads','2','-c:v','png','-i','pipe:0','-an','-filter_threads','2',
    '-vf','scale=in_range=pc:out_range=tv:out_color_matrix=bt709,format=yuv420p',
    '-c:v','libx264','-profile:v','high','-crf','18','-preset','medium','-pix_fmt','yuv420p','-threads','2',
    '-r','30','-video_track_timescale','30000',...colour,tmp],{stdio:['pipe','ignore','inherit']});
  running.add(encoder);
  let failure;
  const exit=once(encoder,'close').catch(e=>{failure=e;return [null];});
  encoder.stdin.on('error',e=>{failure=e;});
  let previous,run,longest,changes,frames=0;
  const proof=await play(browser,k,{
    choose:()=>true,
    async visit({row,f,raster}){
      if(!f) {previous=null; run=0; longest=0; changes=0;}
      assert.equal(chapter.startFrame+frames,row.startFrame+f);
      if(failure) throw failure;
      const data=await raster(), hash=sha(data);
      if(previous===hash) run++;
      else { changes++; run=0; }
      previous=hash;
      longest=Math.max(longest,run);
      assert(!encoder.stdin.destroyed,'Encoder exited early');
      if(!encoder.stdin.write(data)) await once(encoder.stdin,'drain');
      frames++;
      if(f===row.frameCount-1){
        assert(changes>1,'No motion on step '+row.step);
        const info={step:row.step,frames:row.frameCount,motionRate:row.motionRate,changes,longestHoldFrames:longest};
        save('step-'+row.step,info);
        console.log(JSON.stringify(info));
      }
    }
  });
  encoder.stdin.end();
  const [code]=await exit;
  running.delete(encoder);
  if(failure) throw failure;
  assert.equal(code,0); assert.equal(frames,chapter.frameCount); assert.equal(count(tmp),frames);
  assert.deepEqual(proof.states,preflight.chapters[k].states);
  if(k===7) save('dictation',proof.states);
  save(key,{...proof,version:browser.version()});
  renameSync(tmp,file);
  console.log('CHAPTER_OK',chapter.id,frames);
}

try{
  assert.equal(browser.version(),preflight.version);
  const jobs=sync.chapters.map((c,k)=>({k,n:c.frameCount})).sort((a,b)=>(b.k===7)-(a.k===7)||b.n-a.n);
  await Promise.all(Array.from({length:workers},async()=>{
    while(jobs.length) await chapter(jobs.shift().k);
  }));
  writeFileSync(join(work,'chapters.txt'),parts.map(p=>'file '+p+'\n').join(''));
  console.log('CAPTURE_COMPLETE',sync.totalFrames);
}finally{
  for(const child of running) child.kill();
  await browser.close();
}
