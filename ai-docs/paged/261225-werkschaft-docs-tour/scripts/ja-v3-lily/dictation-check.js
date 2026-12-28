'use strict';
const assert = require('node:assert/strict');
const spans = ['文書の','レビューは','軽めにして、','ほかに','調整できる','機能も','教えて。'];

async function check(page,row,f,states) {
  const d = await page.evaluate(() => {
    const q = sel => document.querySelector('#s06-just-ask-finale '+sel);
    const all = sel => [...document.querySelectorAll('#s06-just-ask-finale '+sel)];
    return {
      ms:window.__mg.state().localMs,
      cmd:q('#cm66').textContent,
      // The sent composer hides its parent. Preserve the seven typed spans as the send animation begins.
      words:all('.wd6').filter(el=>el.style.visibility!=='hidden').map(el=>el.textContent),
      visible:all('.wd6').filter(el=>getComputedStyle(el).visibility!=='hidden').map(el=>el.textContent),
      composer:+getComputedStyle(q('#tx6')).opacity,
      refining:+getComputedStyle(q('#cap6 .b')).opacity,
      sent:+getComputedStyle(q('#ub6')).opacity,
      reply:+getComputedStyle(q('#rp6')).opacity,
      chips:all('.rc6 span').map(el => +getComputedStyle(el).opacity)
    };
  });
  const ms = f*1000/30;
  assert(Math.abs(ms-d.ms)<.001, 'Step 72 clock drift');
  assert.deepEqual(d.words,row.voiceSync.words.filter(w => ms>w.atMs).map(w => w.text));
  assert.equal(d.cmd,ms<row.sendMs ? row.voiceSync.prefix : '');
  assert.equal(d.composer,ms<row.sendMs ? 1 : 0);
  assert.deepEqual(d.visible,ms<row.sendMs ? d.words : []);
  if (ms < row.refineMs) assert.equal(d.refining,0);
  if (ms >= row.refineMs+160 && ms < row.sendMs) assert.equal(d.refining,1);
  if (ms < row.sendMs) assert.equal(d.sent,0);
  if (ms >= row.sendMs+130) assert.equal(d.sent,1);
  if (ms < row.replyMs) assert.equal(d.reply,0);
  if (ms >= row.visualSettleMs) {
    assert.equal(d.reply,1);
    assert.deepEqual(d.chips,[1,1]);
  }
  if (!f || d.words.length!==states.at(-1).count || f===row.frameCount-1) {
    states.push({frame:f,global:row.startFrame+f,ms,count:d.words.length,reply:d.reply});
  }
}
function verify(row,states) {
  assert.equal(row.motionRate,1);
  assert.equal(row.voiceSync.prefix,'/lead-tune ');
  assert.deepEqual(row.voiceSync.words.map(w=>w.text),spans);
  assert.deepEqual(states.map(s=>s.count),[0,1,2,3,4,5,6,7,7]);
  assert.equal(states.at(-1).reply,1);
  assert.equal(states.at(-1).frame,192);
  assert.deepEqual(states.slice(1,-1).map(d=>d.global),row.firstVisibleFrame);
  row.voiceSync.words.forEach((w,i)=>{
    const delay = states[i+1].ms-w.atMs;
    assert(delay>0 && delay<=1000/30+.001);
  });
  assert.equal(row.refineMs,row.voiceSync.words.at(-1).atMs+680);
  assert.equal(row.sendMs,row.refineMs+440);
  assert.equal(row.replyMs,row.sendMs+260);
  assert(row.videoHoldMs-row.visualSettleMs>=400);
}
module.exports = {check,verify};
