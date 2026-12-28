import {mkdirSync,writeFileSync} from 'node:fs';
import {join} from 'node:path';
import assert from 'node:assert/strict';
import {launch,play,qa,signature,sync,save} from './stage2.mjs';

const folder=join(qa,'preflight');
const frames=new Map();
const shot=(step,f,name)=>frames.set(sync.steps[step].startFrame+f,name);
const end=(step,name,back=6)=>shot(step,sync.steps[step].frameCount-back,name);
for (const step of [8,15,21,33,35,36,37,46,58,60,61,65,67,69,71,74]) end(step,'step-'+step);
end(39,'cut-out',1);
shot(40,0,'cut-in'); end(40,'roles');
end(44,'request-22'); shot(48,0,'request-23'); end(48,'question');
end(51,'technical'); end(73,'routing'); end(75,'poster');
const r=sync.steps[72];
shot(72,0,'prefix');
r.firstVisibleFrame.forEach((at,i)=>shot(72,at-r.startFrame+4,'phrase-'+(i+1)));
shot(72,Math.ceil((r.refineMs+200)*.03),'refining');
shot(72,Math.ceil((r.sendMs+160)*.03),'sent');
end(72,'reply',1);

const title='ローカルのマルチエージェント・コックピット';
const request='トークン更新をリファクタして、競合状態も調べて。';
const checks={
  'cut-out':['#s03-dark .tg span',title],
  'cut-in':['#tg4 span',title],
  roles:['#ttl','覚える役割は、三つだけ。'],
  'request-22':['#s04-werkschaft-auto #ub',request,448],
  'request-23':['#cp0 .ub',request,448],
  question:['#qf .w5','質問'],
  technical:['#s05a-governance-whiteboard .qc[data-i="1"] .hh','金曜までに木を100本 → 斧よりチェーンソー',568],
  'phrase-7':['#tx6',r.voiceSync.prefix+r.spokenJa,822],
  routing:['#s06-just-ask-finale .ro6 b','ルーティング',114],
  poster:['#s06-ci-lockup','Werkschaft']
};
const measurements={}, shots=[],chapters=[];
const browser=await launch();
try {
  mkdirSync(folder,{recursive:true});
  for(let k=0;k<8;++k) {
    const proof=await play(browser,k,{
      choose:(row,f)=>frames.has(row.startFrame+f),
      async visit({row,f,page,raster,cdp}){
        const frame=row.startFrame+f, label=frames.get(frame);
        if(checks[label]){
          const metric=await page.evaluate(([name,[sel,text,limit]])=>{
            const nodes=[...document.querySelectorAll(sel)];
            const el=nodes.find(e=>(e.getAttribute('aria-label')||e.textContent.trim())===text);
            if (!el || !el.closest('.mg-scene.is-active')) throw Error('Missing active '+name);
            let opacity=1;
            for(let a=el;a;a=a.parentElement){
              const css=getComputedStyle(a);
              if(css.display==='none'||css.visibility==='hidden') opacity=0;
              opacity*=Number(css.opacity);
            }
            const rect=el.getBoundingClientRect(), style=getComputedStyle(el);
            const range=document.createRange();
            range.selectNodeContents(el);
            const box=name==='poster' ? rect : range.getBoundingClientRect();
            const scale=name==='routing'||name==='poster' ? 1 : rect.width/el.offsetWidth;
            let available=limit;
            if(name.startsWith('request-')) available=el.clientWidth-parseFloat(style.paddingLeft)-parseFloat(style.paddingRight);
            if(name==='technical') available=el.closest('.h5').clientWidth-2*parseFloat(style.left);
            if(name==='phrase-7') available=el.clientWidth;
            if(name==='routing') available=el.closest('.ro6').clientWidth-60;
            const width=+(box.width/scale).toFixed(2);
            return {text,width,available,opacity,x:box.x,y:box.y,right:box.right,bottom:box.bottom,
              lines:name==='phrase-7'?new Set([...el.querySelectorAll('.wd6')].map(e=>Math.round(e.getBoundingClientRect().y))).size:1,
              font:style.fontFamily};
          },[label,checks[label]]);
          if(label!=='poster') {
            const selector=({'phrase-7':'#tx6 .wd6',routing:'#s06-just-ask-finale .ro6 b',
               technical:'.qc[data-i="1"] .hh em',question:'#qf .w5 span',roles:'#ttl span'})[label]||checks[label][0];
            await cdp.send('DOM.enable');
            await cdp.send('CSS.enable');
            const {root}=await cdp.send('DOM.getDocument',{depth:0});
            const {nodeIds}=await cdp.send('DOM.querySelectorAll',{nodeId:root.nodeId,selector});
            const fonts=[];
            for(const nodeId of nodeIds) {
              const info=await cdp.send('CSS.getPlatformFontsForNode',{nodeId});
              fonts.push(...info.fonts);
            }
            metric.platformFonts=fonts;
            assert(fonts.some(f=>/Hiragino|ヒラギノ/.test(f.familyName+' '+f.postScriptName) && f.glyphCount>0),
                   'Expected Japanese Hiragino glyphs '+label+' '+JSON.stringify(fonts));
          }
          measurements[label]=metric;
          console.log(label,JSON.stringify(metric));
          assert(metric.opacity>0.9 && metric.width>0 && metric.x>=-1 && metric.y>=-1 &&
                 metric.right<=1281 && metric.bottom<=721,label+' visible within viewport');
          if (checks[label][2]) {
            assert(Math.abs(metric.available-checks[label][2])<=1,label+' available width changed');
            assert(metric.width<=metric.available+.5 && metric.lines===1,label+' overflow');
          }
        }
        const file=String(frame).padStart(5,'0')+'-'+label+'.png';
        writeFileSync(join(folder,file),await raster());
        shots.push({step:row.step,frame,file});
      }
    });
    chapters.push(proof);
  }
  assert.equal(shots.length,frames.size);
  assert.equal(Object.keys(measurements).length,Object.keys(checks).length);
  assert(chapters.every(c=>shots.some(s=>sync.steps[s.step].chapter===c.chapter)));
  const a=measurements['cut-out'], b=measurements['cut-in'];
  assert(Math.abs(a.x-b.x)<=2 && Math.abs(a.y-b.y)<=2 && Math.abs(a.width-b.width)<=2,'tagline position mismatch');
  save('preflight',{signature,version:browser.version(),chapters,measurements,shots});
  console.log('STAGE2A_PREFLIGHT',chapters.length,shots.length,chapters[7].states);
} finally {await browser.close();}
