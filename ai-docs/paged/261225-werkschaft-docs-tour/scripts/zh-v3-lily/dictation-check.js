'use strict';
const assert = require('node:assert/strict');

module.exports = async function checkDictation(p,row,f,dict) {
  const d=await p.evaluate(()=>{
    const q=s=>document.querySelector(s), opacity=s=>+getComputedStyle(q(s)).opacity;
    const rt=q('#rp6 .rt6'), range=document.createRange();
    range.selectNodeContents(rt);
    const lines=[...range.getClientRects()].filter(r=>r.width>1);
    return {
      ms:window.__mg.state().localMs, cmd:q('#cm66').textContent,
      spans:[...document.querySelectorAll('#tx6 .wd6')].filter(e=>e.style.visibility!=='hidden' && +e.style.opacity>0).map(e=>e.textContent),
      input:opacity('#tx6'), refining:opacity('#cap6 .b'), sent:opacity('#ub6'),
      reply:opacity('#rp6'), replyText:opacity('.rt6'), lines:new Set(lines.map(r=>Math.round(r.y))).size,
      chips:[...document.querySelectorAll('.rc6 span')].map(e=>+getComputedStyle(e).opacity),
      fits:rt.scrollWidth<=rt.clientWidth+1 && rt.getBoundingClientRect().bottom<=q('.rc6').getBoundingClientRect().top+1 &&
        q('.rc6').getBoundingClientRect().right<=q('#rp6').getBoundingClientRect().right+1
    };
  });
  const ms=f*1000/30, expected=row.voiceSync.words.filter(w=>ms>w.atMs).map(w=>w.text);
  assert(Math.abs(d.ms-ms)<.001);
  assert.deepEqual(d.spans,expected);
  assert.equal(d.cmd,ms<row.sendMs?row.voiceSync.prefix:'');
  assert.equal(d.input,ms<row.sendMs?1:0);
  if(ms<=row.refineMs)assert.equal(d.refining,0);
  if(ms>=row.refineMs+160 && ms<row.sendMs)assert.equal(d.refining,1);
  assert.equal(d.sent>0,ms>row.sendMs);
  assert.equal(d.reply>0,ms>row.replyMs);
  if(ms>=row.visualSettleMs){
    assert.equal(d.reply,1);
    assert.equal(d.replyText,1);
    assert.equal(d.lines,2);
    assert.deepEqual(d.chips,[1,1]);
    assert(d.fits,'Two-line reply or chips overflow the reply card');
  }
  if(f===0 || d.spans.length!==dict.at(-1).count || f===row.frameCount-1){
    const global=row.startFrame+f;
    if(f && f!==row.frameCount-1)assert.equal(global,row.wordAppearanceFrames[d.spans.length-1]);
    dict.push({frame:f,global,ms,count:d.spans.length,reply:d.reply,lines:d.lines,spans:d.spans});
  }
};
