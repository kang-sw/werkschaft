#!/usr/bin/env node
import { join } from 'node:path';
import { mkdirSync, writeFileSync } from 'node:fs';
import assert from 'node:assert/strict';
import { launch, pins, qa, sync, syncSha, chapters, poster, openChapter, enter, advance,
         checkDictation, validateDictation, record } from './stage2.mjs';

const shots=join(qa,'preflight');
mkdirSync(shots,{recursive:true});
const dict=[],samples=[],chaptersChecked=[],issues=[];
const d=sync.steps[72];
const extras={
  39:[0],40:[0,1,5],44:[52],45:[12],46:[91],48:[0],
  56:[80],57:[65,126],58:[66],59:[29],60:[65],63:[55],64:[72],65:[96],
  67:[35],68:[41,75],69:[0],71:[60],
  72:[0,...d.wordAppearanceFrames.map(g=>g-d.startFrame),106,125,134,147,166],
  73:[60,102],74:[40],75:[poster-sync.steps[75].startFrame]
};
// The active scene matters. Inactive copies of the router and stats cards share selectors.
function inspect({step,final,global,poster}){
  const scene=document.querySelector('.mg-scene.is-active');
  const all=s=>[...scene.querySelectorAll(s)], one=s=>scene.querySelector(s);
  const issues=[],geometry={};
  const expect=(test,why)=>{if(!test)issues.push(why);};
  const box=e=>e.getBoundingClientRect();
  const inside=(a,b)=>a.left>=b.left-1 && a.right<=b.right+1 && a.top>=b.top-1 && a.bottom<=b.bottom+1;
  const visible=e=>{
    if(!e || !box(e).width || getComputedStyle(e).visibility!=='visible')return false;
    for(let a=e;a;a=a.parentElement)if(+getComputedStyle(a).opacity===0)return false;
    return true;
  };
  const rect=e=>{
    const b=box(e);
    return {text:e.textContent.trim().slice(0,80),shown:visible(e),
      xywh:[b.x,b.y,b.width,b.height].map(v=>Math.round(v*10)/10),overflow:e.clientWidth?e.scrollWidth-e.clientWidth:0};
  };
  const require=(s,n)=>{
    const a=all(s);
    expect(n===undefined?a.length>0:a.length===n,'Missing or unexpected count for '+s);
    geometry[s]=a.map(rect);
    return a;
  };
  function gap(group,left,right){
    for(const e of all(group)){
      const a=e.querySelector(left), b=e.querySelector(right);
      expect(a && b && box(a).right<=box(b).left+1,group+' collision '+left+' / '+right);
    }
  }
  function onScreen(s){
    const viewport={left:0,right:1280,top:0,bottom:720};
    for(const el of require(s))expect(visible(el)&&inside(box(el),viewport),'Hidden or cropped '+s);
  }
  expect(document.querySelectorAll('.mg-scene.is-active').length===1,'Scene count');
  expect(window.__mg.state().step===step,'Active step');
  expect(!document.querySelector('.mg-hud')&&getComputedStyle(document.querySelector('.mg-captions')).display==='none','HUD/captions');
  if(global===4130 || global===4131){
    const s=step===39?'#s03-dark .tg':'#tg4';
    onScreen(s);
    expect(one(s)?.textContent.trim()==='本地多智能体控制台','Tagline text mismatch');
    const node=[...one(s).childNodes].find(n=>n.nodeType===3&&n.textContent.trim());
    if(node){
      const range=document.createRange();range.selectNodeContents(node);
      const r=range.getBoundingClientRect();geometry.taglineCenter=[r.x+r.width/2,r.y+r.height/2];
    }else issues.push('Missing tagline text node');
  }
  if(step>=40 && step<=47){
    require('.lbl',3);require('#lrow .nm',1);require('#ub',1);
    expect(one('.lbl[data-i="1"]').textContent==='主智能体'&&one('#lrow .nm').textContent==='主智能体','Lead label');
    if(step===42 && final)onScreen('.lbl[data-i="1"]');
    if(final && step>=44){
      const e=one('#ub');
      onScreen('#ub');
      expect(e.offsetWidth===410 && e.scrollWidth<=410 && e.scrollHeight<=e.clientHeight+1,'410 px request');
      const r=document.createRange();r.selectNodeContents(e);
      const b=box(e),t=r.getBoundingClientRect();
      expect(inside(t,b)&&t.width<=b.width*(410-48+1)/410,'Request text exceeds padding');
    }
    if(final && step>=45)onScreen('#lrow .nm');
    if(step===46 || step===47){
      require('.agr',4);require('.agr .tk',4);require('.agr .cx em',4);
      if(final){
        gap('.agr','b','.md');gap('.agr','.tk','.cx');
        for(const e of all('.agr .cx em'))expect(/^上下文 \d+%$/.test(e.textContent),'Context readout');
        if(step===46)onScreen('.agr .cx');
      }
    }
  }
  if(step===48 && global===4812)expect(one('#cp0 .ub')?.offsetWidth===410,'Continuity bubble');
  if(step===56 || step===57){
    require('#flood .ph b');require('#flood .vp .qa5');require('#flood .an5');require('#flood .cb');
    expect(one('#flood .ph b').textContent==='认证主智能体','Chat lead');
  }
  if(step===58 || step===59){
    require('#wb .ts5');require('#wb .wa5');require('#led5 .ph5 b');require('#allok');require('#side5 .tr5');
    if(final)onScreen('#led5 .ph5 b');
  }
  if(step>=60 && step<=65){
    require('.rl .asks',4);require('.tn',4);expect(require('.pv > .nm',3).map(e=>e.textContent).join('|')==='Claude|Codex|Gemini','Provider card labels');
    require('.ur .k',9);require('.ur .v',9);require('.dk .kl',3);
    if(step===64&&final)onScreen('.ur .k');
    if(step===65&&final)onScreen('.dk .kl');
  }
  if(step===67){
    const times=require('.gr6 em',10);
    if(final){
      gap('.gr6','b','em');
      for(const e of times)expect(/^\d+ (分钟|小时)$/.test(e.textContent)&&inside(box(e),box(e.parentElement)),'Commit time '+e.textContent);
    }
  }
  if(step===68){
    const marker=require('.nl6 span',1)[0];
    const label=document.createRange();
    label.selectNodeContents(marker);
    expect(marker.textContent==='现在' && label.getClientRects().length===1 && inside(label.getBoundingClientRect(),box(marker)) && marker.scrollHeight<=marker.clientHeight,'Current time badge wrap');
    require('.ln6>b',4);require('.rb6 em',3);require('.qb6 em',1);
    if(final)for(const e of all('.rb6 b,.rb6 em,.qb6 b,.qb6 em'))expect(inside(box(e),box(e.parentElement)),'Lock timeline '+e.textContent);
  }
  if(step===69){require('.wk6 .wp6');require('.tm6 .tl6');}
  if(step===70 || step===71){require('#pop6 .po');require('#cm66');require('#cap6');}
  if(step===72){
    require('.wd6',9);require('.rt6',1);require('.rc6 span',2);
    if(final){onScreen('.rt6');onScreen('.rc6 span');}
  }
  if(step===73 || step===74){
    require('.ro6 b',4);require('.ro6 .rs6',4);
    if(final){
      onScreen('.ro6 b');
      const chips=all('.ro6 b');
      for(let i=1;i<chips.length;i++)expect(box(chips[i-1]).right<box(chips[i]).left,'Closing chips overlap');
    }
  }
  if(global===poster || (step===75 && final)){
    onScreen('#s06-ci-lockup');onScreen('#mono6 span');onScreen('#cue6');
    expect(one('#mono6 span').textContent==='本地优先','Poster tagline');
  }
  return {step,global,scene:scene.id,ms:window.__mg.state().localMs,geometry,issues};
}
const fonts=[];
const probes={4130:'#s03-dark .tg',4131:'#tg4',4258:'#s04-werkschaft-auto .lbl[data-i="1"]',4443:'#ub',4712:'.agr .cx em',7005:'#led5 .ph5 b',8599:'.gr6 em',9175:'.rt6',9642:'#mono6 span'};
async function checkFont(cdp,global,selector){
  await cdp.send('DOM.enable');
  await cdp.send('CSS.enable');
  const {root}=await cdp.send('DOM.getDocument');
  const {nodeId}=await cdp.send('DOM.querySelector',{nodeId:root.nodeId,selector});
  assert(nodeId,selector);
  const result=await cdp.send('CSS.getPlatformFontsForNode',{nodeId});
  const entry={global,selector,fonts:result.fonts};
  fonts.push(entry);
  console.log(JSON.stringify(entry));
  if(!entry.fonts.some(f=>f.glyphCount>0&&/PingFang[ -]?SC|Hiragino Sans GB|Noto Sans (CJK )?SC/i.test(f.familyName+' '+f.postScriptName)))issues.push({global,selector,issue:'Check Chinese font'});
}
const browser=await launch();
try{
  for(const [k,rows] of chapters.entries()){
    const first=rows[0].step;
    const {ctx,p,raster,errors,cdp}=await openChapter(browser,first);
    try{
      for(const row of rows){
        const start=await enter(p,row,first), step=row.step, last=row.frameCount-1;
        const keep=new Set([last,...(extras[step]||[])]);
        const frames=step===72 ? Array.from({length:row.frameCount},(_,f)=>f):[...keep].sort((a,b)=>a-b);
        for(const f of frames){
          assert(f>=0&&f<=last);
          await advance(p,row,start,f);
          if(step===72)await checkDictation(p,row,f,dict);
          if(!keep.has(f))continue;
          const global=row.startFrame+f;
          const data=await p.evaluate(inspect,{step,global,poster,final:f===last});
          assert(Math.abs(data.ms-f*1000/30*row.motionRate)<.001);
          for(const issue of data.issues)issues.push({step,global,issue});
          const png=await raster();
          if(probes[global])await checkFont(cdp,global,probes[global]);
          assert.deepEqual([png.readUInt32BE(16),png.readUInt32BE(20)],[1920,1080]);
          data.image='step-'+String(step).padStart(2,'0')+'-f'+global+'.png';
          writeFileSync(join(shots,data.image),png);
          samples.push(data);
        }
      }
    }finally{await ctx.close();}
    assert.deepEqual(errors,[]);
    chaptersChecked.push(sync.chapters[k].id);
    console.log('Checked',chaptersChecked.at(-1),rows.length,'steps');
  }
}finally{await browser.close();}
pins();
validateDictation(dict);
assert.equal(new Set(samples.map(x=>x.step)).size,76);
const tagline=samples.filter(x=>x.global===4130||x.global===4131).map(x=>x.geometry.taglineCenter);
assert.equal(tagline.length,2);
assert.equal(fonts.length,Object.keys(probes).length);
record('preflight',{fonts,syncSha,chaptersChecked,poster,tagline,dict,samples,issues});
console.log({chaptersChecked,poster,tagline,frames:samples.length,issues});
assert.deepEqual(issues,[]);
