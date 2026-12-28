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