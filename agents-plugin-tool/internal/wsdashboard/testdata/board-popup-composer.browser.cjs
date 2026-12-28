// Opt-in real Chromium coverage; all sessions and board storage are disposable.
const assert = require('node:assert/strict');
const fs = require('node:fs/promises');
const path = require('node:path');
const {chromium} = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, standalone] = process.argv.slice(2);

async function verifyVoiceGeometry(page) {
  const states = await page.evaluate(() => {
    const specs = [
      { selector: '.bpc-mic', container: '.bpc-pop', label: 'board popup mic', tolerance: 1 },
      { selector: '#cvox.cvox', container: '.composer > .cfoot', label: 'compact composer cvox', tolerance: 0.01 },
    ];
    return specs.flatMap(spec => {
      const button = document.querySelector(spec.selector), container = document.querySelector(spec.container);
      if (!button || !container) throw new Error(spec.label + ' geometry fixture');
      const root = document.documentElement;
      const originalCompact = root.getAttribute('data-compact');
      root.setAttribute('data-compact', '1');
      const slot = button.id === 'cvox' ? document.querySelector('#cvox-slot') : null;
      const original = { hidden: button.hidden, slotHidden: slot && slot.hidden, state: button.getAttribute('data-state') };
      if (button.id === 'cvox') {
        button.hidden = false;
        if (slot) slot.hidden = false;
      }
      const results = ['recording', 'transcribing'].map(state => {
        button.dataset.state = state;
        const br = button.getBoundingClientRect(), cr = container.getBoundingClientRect();
        const s = getComputedStyle(button, '::after');
        const left = br.left + parseFloat(s.left) + parseFloat(s.marginLeft);
        const top = br.top + parseFloat(s.top) + parseFloat(s.marginTop);
        const right = left + parseFloat(s.width), bottom = top + parseFloat(s.height);
        return {
          label: spec.label, state, tolerance: spec.tolerance,
          button: { left: br.left, top: br.top, right: br.right, bottom: br.bottom, width: br.width, height: br.height },
          container: { left: cr.left, top: cr.top, right: cr.right, bottom: cr.bottom },
          pseudo: { left, top, right, bottom, inset: s.inset },
          centerDelta: { x: Math.abs((left + right) / 2 - (br.left + br.right) / 2), y: Math.abs((top + bottom) / 2 - (br.top + br.bottom) / 2) },
          overflow: getComputedStyle(container).overflow,
        };
      });
      if (original.state === null) button.removeAttribute('data-state');
      else button.setAttribute('data-state', original.state);
      button.hidden = original.hidden;
      if (slot) slot.hidden = original.slotHidden;
      if (originalCompact === null) root.removeAttribute('data-compact');
      else root.setAttribute('data-compact', originalCompact);
      return results;
    });
  });
  for (const r of states) {
    const expected = r.label === 'board popup mic' ? 22 : 24;
    assert.equal(r.button.width, expected, r.label + ' ' + r.state + ' width');
    assert.equal(r.button.height, expected, r.label + ' ' + r.state + ' height');
    assert.equal(r.pseudo.inset, '0px', r.label + ' ' + r.state + ' pseudo inset');
    assert.ok(r.centerDelta.x <= r.tolerance && r.centerDelta.y <= r.tolerance, r.label + ' ' + r.state + ' centered');
    for (const edge of ['left', 'top']) assert.ok(r.pseudo[edge] > r.button[edge] && r.pseudo[edge] > r.container[edge], r.label + ' ' + r.state + ' starts inside ' + edge);
    for (const edge of ['right', 'bottom']) assert.ok(r.pseudo[edge] < r.button[edge] && r.pseudo[edge] < r.container[edge], r.label + ' ' + r.state + ' ends inside ' + edge);
    if (r.label === 'compact composer cvox') {
      assert.equal(r.container.bottom - r.container.top, 24, r.label + ' cfoot height');
      assert.equal(r.overflow, 'hidden', r.label + ' cfoot clipping');
    }
  }
}

(async () => {
  const browser = await chromium.launch({headless:true});
  try {
    for (const live of [true, false]) {
      const tab = await browser.newPage({viewport:{width:1440,height:1000}, reducedMotion:'reduce'});
      const errors = [], sends = [];
      tab.on('pageerror', e => errors.push(e.message));
      tab.on('request', r => {
        if (r.method() === 'POST' && r.url().endsWith('/s/livesession/message')) sends.push(r.postDataJSON());
      });
      // The fixture has no machine credentials or speech service. Supply an
      // eligible, unconfigured voice capability response for stable mic UI.
      if (live) await tab.route('**/api/voice/capabilities', route => route.fulfill({
        status:200, contentType:'application/json', body:JSON.stringify({backends:[],selected:null})
      }));
      await tab.goto(live ? base+'/s/livesession' : standalone);
      let page = tab;
      if (live) {
        const iframe = tab.locator('iframe.sframe.on');
        await iframe.waitFor();
        page = await (await iframe.elementHandle()).contentFrame();
        await page.locator('#ctext + .wsc-editor').waitFor();
        if (!await page.locator('.tnote-toggle').first().isVisible()) {
          // Pens render collapsed inside their topic head until hover, so
          // switch to the board tab and condition-wait for a topic head;
          // open() below hovers the head to reveal the pen it clicks.
          await page.evaluate(() => { if (typeof setTab === 'function') setTab('board'); else document.querySelector('#conv-right-group [data-cv-right="board"]').click(); });
          await page.locator('.tophead').first().waitFor({ state: 'visible' });
        }
        // Mock the transcript boundary, retaining real editor, field lifecycle and
        // onVoiceCommitted -> noteVoiceInputCommitted -> renderChips behavior.
        await page.evaluate(() => {
          const attach = WsVoiceInput.attachField;
          WsVoiceInput.attachField = function (el, opts) {
            const handle = attach(el, opts), cancel = handle.cancel;
            window.bpcVoice = {
              commit: text => opts.onVoiceCommitted(text),
              record: () => opts.onStateChange('recording'),
              cancelled: 0
            };
            handle.cancel = function (options) {
              window.bpcVoice.cancelled++;
              cancel(options);
              opts.onStateChange('idle');
            };
            return handle;
          };
        });
      }
      const pop = page.locator('.bpc-pop');
      const editor = page.locator('.bpc-flow .wsc-editor, .bpc-flow textarea:visible').first();
      const topic = '.tnote-toggle';
      const policy = '.card.policy[data-id] .note-toggle';
      const ack = '.arow[data-id] .note-toggle';
      const check = '.ckrow[data-id="03"] .note-toggle';
      const assumed = '.ckrow[data-assumed] .note-toggle, .srow[data-id] .note-toggle';
      const row = page.locator('.ckrow[data-id="03"]'), no = row.locator('.no-toggle');
      const pill = page.locator('.bpc-pending-pill');
      async function open(selector) {
        if (selector === topic) {
          const head = page.locator('.tophead').first();
          await head.hover();
          await page.waitForFunction(() => {
            const note = document.querySelector('.tnote-toggle');
            return note && note.getBoundingClientRect().width >= 24 && getComputedStyle(note).pointerEvents === 'auto';
          });
        }
        await page.locator(selector).first().click();
        await pop.waitFor({state:'visible'});
        assert.equal(await pop.count(), 1, 'one shared popup');
      }
      async function close() {
        await page.locator('.bpc-close').click();
        await pop.waitFor({state:'hidden'});
      }
      async function trash() {
        await page.locator('.bpc-trash').click();
        await pop.waitFor({state:'hidden'});
      }
      async function text() {
        return editor.inputValue().catch(() => editor.textContent());
      }
      async function outside() {
        await page.locator('body').click({position:{x:2,y:2},force:true});
        assert.equal(await pop.isVisible(), true);
        assert.equal(await page.locator('.bpc-close.is-nudge').count(), 1);
      }
      async function shot(name, target = pop) {
        if (!live || !process.env.WS_BPC_SCREENSHOT_DIR) return;
        await fs.mkdir(process.env.WS_BPC_SCREENSHOT_DIR,{recursive:true});
        const box = await target.boundingBox();
        assert.ok(box, name+' visible');
        const viewport = tab.viewportSize();
        const x = Math.max(0,box.x-24), y = Math.max(0,box.y-24);
        await tab.screenshot({path:path.join(process.env.WS_BPC_SCREENSHOT_DIR,name+'.png'),
          clip:{x,y,width:Math.min(viewport.width-x,box.width+48),height:Math.min(viewport.height-y,box.height+48)}});
      }
      async function voiceBadge(on) {
        await page.waitForFunction(value => window.WsComposer.getVoiceInput() === value, on);
        assert.equal(await page.locator('.vox-input-chip').count(), on ? 1 : 0);
        const plain = await page.locator('#ctext + .wsc-editor').evaluate(el => {
          const copy=el.cloneNode(true);
          copy.querySelectorAll('.wsc-capsule, .wsc-voice-pin').forEach(e=>e.remove());
          return copy.textContent.replace(/\u200b/g,'').trim();
        });
        assert.equal(plain, '', 'main composer contains no typed text');
      }
      async function dictate(value) {
        await editor.fill(value);
        await page.evaluate(value => window.bpcVoice.commit(value), value);
        await voiceBadge(true);
      }

      // Five triggers, Option C controls, direct switching and pending previews.
      await open(topic);
      if (live) {
        // Async /api/voice/capabilities must settle before the mic box is measured.
        await page.locator('.bpc-pop[data-no-voice="0"] .bpc-mic').waitFor({ state: 'visible' });
        await verifyVoiceGeometry(page);
      }
      assert.equal(await pop.getAttribute('data-has-text'),'0');
      assert.equal(await page.locator('.bpc-close').isVisible(),true);
      assert.equal(await page.locator('.bpc-trash').evaluate(e=>getComputedStyle(e).pointerEvents),'none');
      await shot('live-empty');
      await editor.fill('preserved topic draft');
      // Input presentation is batched onto the next animation frame.
      await page.waitForFunction(() => document.querySelector('.bpc-pop').getAttribute('data-has-text') === '1');
      assert.equal(await pop.getAttribute('data-has-text'),'1');
      assert.equal(await page.locator('.bpc-trash').evaluate(e=>getComputedStyle(e).pointerEvents),'auto');
      await shot('live-nonempty');
      await open(policy);
      assert.equal(await text(),'');
      assert.match(await pill.first().textContent(),/preserved topic draft/);
      await close(); await pill.first().click();
      assert.equal(await text(),'preserved topic draft');
      await close();
      await shot('live-pending-pill', page.locator('.bpc-pill-slot[data-bpc-key="topic:review"]'));
      for (const selector of [ack, check, assumed]) { await open(selector); await close(); }
      await open(topic); await trash();
      assert.equal(await pill.count(),0,'trash removes topic draft');
      await open(topic); assert.equal(await text(),''); await close();

      // Alert/hash topic navigation is reveal-only: it reveals and focuses
      // the topic section without opening (or re-focusing) the note editor,
      // while an explicit pen click still opens the popup anchored to the pen.
      if (live) {
        const topicName = await page.evaluate(() => document.querySelector('section.topic[data-topic]')?.getAttribute('data-topic'));
        assert.ok(topicName, 'fixture exposes a topic section');
        await page.evaluate(name => window.wsTopicJumpFromHash('#ws-topic=' + encodeURIComponent(name)), topicName);
        await page.waitForFunction(name => {
          const s = document.querySelector(`section.topic[data-topic="${name}"]`);
          return !!s && document.activeElement === s;
        }, topicName);
        assert.equal(await pop.isVisible(), false, 'hash reveal opens no note editor');
        await open(topic);
        const penBox = await page.locator('.tnote-toggle').first().boundingBox();
        const popBox = await pop.boundingBox();
        assert.ok(penBox && popBox, 'pen and popup geometry available');
        assert.ok(Math.min(Math.abs(popBox.y - (penBox.y + penBox.height + 8)), Math.abs(penBox.y - (popBox.y + popBox.height + 8))) < 24,
          `explicit pen popup anchored to the pen: ${JSON.stringify({ penBox, popBox })}`);
        // Reveal-only again while the editor is open: the section takes
        // focus and the editor is not re-focused.
        await page.evaluate(name => window.wsTopicJumpFromHash('#ws-topic=' + encodeURIComponent(name)), topicName);
        await page.waitForFunction(name => document.activeElement === document.querySelector(`section.topic[data-topic="${name}"]`), topicName);
        // Shell `shown` repositions an open popup: strand it at the fallback
        // corner, replay the shown message, and condition-wait for recovery.
        await tab.evaluate(() => {
          const f = document.querySelector('iframe.sframe.on');
          const p = f.contentDocument.querySelector('.bpc-pop');
          p.style.left = '8px'; p.style.top = '8px';
          f.contentWindow.postMessage({ wsShell: 'shown', shown: true }, location.origin);
        });
        await page.waitForFunction(() => {
          const p = document.querySelector('.bpc-pop'), pen = document.querySelector('.tnote-toggle');
          if (!p || !pen) return false;
          const pr = p.getBoundingClientRect(), ar = pen.getBoundingClientRect();
          return Math.min(Math.abs(pr.top - (ar.bottom + 8)), Math.abs(ar.top - (pr.bottom + 8))) < 24;
        });
        await close();
      }

      // Reject/note share one slot; trash keeps no staged, unpress keeps text.
      await no.click(); await pop.waitFor({state:'visible'});
      assert.equal(await pop.getAttribute('data-kind'),'reject');
      assert.equal(await row.evaluate(e=>e.hasAttribute('data-no')),true);
      await editor.fill('reason');
      if (live) {
        await dictate('reason');
        await page.locator('.bpc-input').evaluate(async el => {
          const canvas=document.createElement('canvas');canvas.width=canvas.height=2;
          const blob=await new Promise(resolve=>canvas.toBlob(resolve,'image/png'));
          const data=new DataTransfer();data.items.add(new File([blob],'reason.png',{type:'image/png'}));
          el.dispatchEvent(new ClipboardEvent('paste',{clipboardData:data,bubbles:true,cancelable:true}));
        });
        await pop.locator('.ichip').waitFor({state:'visible'});
      }
      await close();
      assert.equal(await row.locator('.bpc-pending-pill').count(),1);
      await row.locator('.bpc-pending-pill').click(); await trash();
      assert.equal(await no.getAttribute('aria-pressed'),'true');
      assert.equal(await row.locator('.bpc-pending-pill').count(),0);
      if (live) {
        assert.equal(await page.evaluate(()=>WsBoardNotes.getVoiceInput('item:03')),false);
        await voiceBadge(false);
      }
      await open(check); assert.equal(await text(),'');
      assert.equal(await pop.locator('.ichip').count(),0,'trash cleared attachments');
      await editor.fill('plain check note'); await no.click();
      assert.equal(await no.getAttribute('aria-pressed'),'false');
      await close(); await open(check);
      assert.equal(await pop.getAttribute('data-kind'),'check');
      assert.equal(await text(),'plain check note'); await close();

      await open(topic); await outside();
      if (live) {
        // Reopening attaches a fresh voice handle. The no-voice layout has
        // zero indent until this handle reports its capability.
        await page.locator('.bpc-pop[data-no-voice="0"] .bpc-mic').waitFor({state:'visible'});
        // Native text range gives the first glyph's actual optical position.
        await editor.fill('First line');
        const optical = await editor.evaluate(el => {
          const walker = document.createTreeWalker(el,NodeFilter.SHOW_TEXT);
          const node = walker.nextNode(), range = document.createRange();
          range.setStart(node,0); range.setEnd(node,1);
          const mic = document.querySelector('.bpc-mic');
          return {indent:parseFloat(getComputedStyle(el).textIndent),
            left:range.getBoundingClientRect().left, right:mic.getBoundingClientRect().right,
            circle:getComputedStyle(mic).borderRadius};
        });
        assert.ok(optical.indent>20); assert.ok(optical.left>=optical.right-2);
        assert.equal(optical.circle,'50%');
        assert.equal(await page.locator('.bpc-scroll > .bpc-flow .bpc-mic').isVisible(),true);
        await editor.evaluate(el => {
          el.focus(); const r=document.createRange();r.selectNodeContents(el);r.collapse(true);
          getSelection().removeAllRanges();getSelection().addRange(r);
        });
        for (let i=0;i<4;i++) await editor.press('Backspace');
        assert.equal(await page.locator('.bpc-mic').evaluate(e=>e.isConnected),true);
        assert.equal(await text(),'First line');
        await editor.fill(Array.from({length:24},(_,i)=>`Line ${i}: long wrapped board note with more text`).join('\n'));
        const scroll = page.locator('.bpc-scroll');
        assert.equal(await scroll.evaluate(e=>e.scrollHeight>e.clientHeight),true);
        await scroll.evaluate(e=>{e.scrollTop=0;});
        const before = await page.locator('.bpc-mic').evaluate(e=>e.getBoundingClientRect().top);
        await scroll.evaluate(e=>{e.scrollTop=e.scrollHeight;});
        assert.ok(await scroll.evaluate(e=>e.scrollTop)>0);
        assert.ok(await page.locator('.bpc-mic').evaluate(e=>e.getBoundingClientRect().top)<before-10);
        await shot('live-scroll'); await trash();

        // Picker popovers and floating voice capsules are children of the
        // interaction even when portalled outside the popup DOM subtree.
        await open(topic);
        await page.locator('.bpc-close.is-nudge').waitFor({state:'detached'});
        await editor.fill('#');
        const picker = page.locator('.wsm-pop:not([hidden])');
        await picker.waitFor({state:'visible'});
        await picker.click({position:{x:4,y:4}});
        assert.equal(await pop.isVisible(),true);
        assert.equal(await page.locator('.bpc-close.is-nudge').count(),0);
        await editor.fill('child exemptions');
        await page.evaluate(() => {
          const cap=document.createElement('div');cap.className='cvox-cap';cap.dataset.floating='1';
          cap.id='bpc-floating-fixture';cap.textContent='Voice capsule';
          Object.assign(cap.style,{position:'fixed',top:'80px',left:'10px',zIndex:99999,padding:'10px'});
          document.body.append(cap);
        });
        await page.locator('#bpc-floating-fixture').click();
        assert.equal(await pop.isVisible(),true);
        assert.equal(await page.locator('.bpc-close.is-nudge').count(),0);
        await page.locator('#bpc-floating-fixture').evaluate(e=>e.remove());
        await trash();

        // Control+Enter stages only. Escape first cancels simulated recording,
        // then closes and preserves the same draft.
        await open(ack); await editor.fill('staged without send');
        await editor.press('Control+Enter'); await pop.waitFor({state:'hidden'});
        assert.equal(sends.length,0);
        await open(ack); assert.equal(await text(),'staged without send');
        await editor.focus();
        await page.evaluate(()=>window.bpcVoice.record());
        assert.equal(await pop.getAttribute('data-voice'),'recording');
        await tab.keyboard.press('Escape');
        assert.equal(await pop.isVisible(),true);
        assert.equal(await page.evaluate(()=>window.bpcVoice.cancelled),1);
        await tab.keyboard.press('Escape'); await pop.waitFor({state:'hidden'});
        await open(ack); assert.equal(await text(),'staged without send'); await trash();

        // Two-step selection keeps native copying intact. The first selection
        // is an actual pointer drag; subsequent selections use native Ranges.
        const quote=row.locator('.title');
        const bundles=page.locator('#ctext + .wsc-editor .wsc-mention');
        async function select(drag=false) {
          await page.locator('body').click({position:{x:2,y:2},force:true});
          await quote.scrollIntoViewIfNeeded();
          if (drag) {
            const b=await quote.boundingBox();
            await tab.mouse.move(b.x+2,b.y+b.height/2);await tab.mouse.down();
            await tab.mouse.move(b.x+b.width-2,b.y+b.height/2,{steps:12});await tab.mouse.up();
          } else {
            await quote.evaluate(el=>{const r=document.createRange();r.selectNodeContents(el);getSelection().removeAllRanges();getSelection().addRange(r);});
          }
          await page.locator('.wbsel-chip').waitFor({state:'visible'});
        }
        await select(true);
        assert.equal(await pop.isVisible(),false);
        const selected=await page.evaluate(()=>getSelection().toString());assert.ok(selected.length>3);
        await tab.keyboard.press('Control+c');
        assert.equal(await page.evaluate(()=>getSelection().toString()),selected);
        assert.equal(await bundles.count(),0);
        await page.locator('body').click({position:{x:2,y:2},force:true});
        await page.locator('.wbsel-chip').waitFor({state:'hidden'});
        await select();await page.locator('[data-wbsel-quote]').click();
        assert.equal(await bundles.count(),1);
        // Exercise mention editing in the real shell iframe, including a narrow
        // open rail. Verify shell hit testing as well as frame-local hit testing.
        for (const width of [1700, 700, 375, 320]) {
          await tab.setViewportSize({width, height:1000});
          // Board selection left the board tab active. Reveal the conversation
          // before editing its badge in the phone's single-pane layout.
          await page.locator('#conv-sys-group [data-tab-id="main"]').click();
          await bundles.first().click();
          await pop.waitFor({state:'visible'});
          await tab.evaluate(() => document.documentElement.classList.add('rail-open'));
          await tab.waitForFunction(() => document.documentElement.hasAttribute('data-fpopover'));
          await page.evaluate(() => window.dispatchEvent(new Event('resize')));
          await tab.waitForFunction(() => {
            const rail = document.querySelector('.dbody > .rail');
            return rail && getComputedStyle(rail).visibility === 'visible' && getComputedStyle(rail).transform === 'none';
          });
          const railBox = await tab.locator('.dbody > .rail').boundingBox();
          // Reposition after the mobile rail's opening transition completes.
          await page.evaluate(() => window.dispatchEvent(new Event('resize')));
          await page.waitForFunction(() => {
            const p = document.querySelector('.bpc-pop');
            const r = window.frameElement.ownerDocument.querySelector('.dbody > .rail').getBoundingClientRect();
            return p.getBoundingClientRect().left >= (innerWidth - r.right - 16 >= 280 ? r.right : 8);
          });
          const b = await pop.boundingBox();
          if (width - railBox.x - railBox.width - 16 >= 280)
            assert.ok(b.x >= railBox.x + railBox.width, 'popup clears rail at '+width);
          else assert.ok(b.x >= 8, 'phone fallback stays within viewport');
          assert.ok(b.x + b.width <= width, 'popup clears viewport right at '+width);
          const points = [[b.x+16,b.y+16],[b.x+b.width-16,b.y+16],
            [b.x+16,b.y+b.height-16],[b.x+b.width-16,b.y+b.height-16],
            [b.x+b.width/2,b.y+b.height/2]];
          for (const [x,y] of points) {
            assert.ok(await tab.evaluate(({x,y}) => document.elementFromPoint(x,y)?.matches('iframe.sframe.on'), {x,y}), 'shell exposes popup frame');
          }
          assert.ok(await pop.evaluate(el => {
            const r=el.getBoundingClientRect();
            return [[r.left+16,r.top+16],[r.right-16,r.top+16],[r.left+16,r.bottom-16],
              [r.right-16,r.bottom-16],[r.left+r.width/2,r.top+r.height/2]]
              .every(([x,y]) => el.contains(document.elementFromPoint(x,y)));
          }), 'popup receives hits across its surface');
          assert.ok(await pop.evaluate(el => {
            const r=el.getBoundingClientRect();
            const controls=[...el.querySelectorAll('button, textarea, [contenteditable="true"]')]
              .filter(n=>n.getClientRects().length);
            return controls.every(n=>{
              const b=n.getBoundingClientRect();
              return b.left>=r.left && b.right<=r.right && b.right<=innerWidth;
            });
          }), 'editor and controls fit popup at '+width);
          assert.ok((await editor.boundingBox()).width >= 200, 'usable editor width');
          await editor.fill(await text());
          await page.locator('.bpc-apply').click();
          await pop.waitFor({state:'hidden'});
          await tab.evaluate(() => document.documentElement.classList.remove('rail-open'));
        }
        await tab.setViewportSize({width:1440,height:1000});
        await select();await page.locator('[data-wbsel-memo]').click();
        await pop.waitFor({state:'visible'});await outside();await close();
        assert.equal(await bundles.count(),1,'untouched close attaches nothing');
        await select();await page.locator('[data-wbsel-memo]').click();
        await page.locator('.bpc-apply').click();await pop.waitFor({state:'hidden'});
        assert.equal(await bundles.count(),2,'empty Apply attaches quote-only');
        const payload=JSON.parse(await bundles.last().getAttribute('data-wsc-payload'));
        assert.equal(payload.selection.comment,'');
        await select();await page.locator('[data-wbsel-memo]').click();
        await dictate('dictated selection comment');await trash();await voiceBadge(false);

        // Clearing a dictated selection comment via normal editing drops provenance
        // immediately so a manual replacement keeps voiceInput off.
        await select();await page.locator('[data-wbsel-memo]').click();
        await dictate('spoken selection to clear');
        await editor.fill('');await voiceBadge(false);
        await editor.fill('manual selection replacement');await voiceBadge(false);
        await page.locator('.bpc-apply').click();await pop.waitFor({state:'hidden'});
        await voiceBadge(false);

        // Chained board-note dictate -> select-all clear -> manual type -> send
        // must clear voice provenance and send without voiceInput or .vox-badge.
        await open(topic);await dictate('dictated note to clear');
        await editor.fill('');await voiceBadge(false);
        await editor.fill('manual replacement note');await voiceBadge(false);
        const manualPromise=tab.waitForResponse(r=>r.url().endsWith('/s/livesession/message') && r.request().method()==='POST');
        await editor.press('Control+Shift+Enter');const manualResp=await manualPromise;
        assert.equal(manualResp.ok(),true,`${manualResp.status()}: ${await manualResp.text()}`);
        assert.equal(sends.length,1);assert.equal(sends[0].voiceInput,undefined);assert.equal(sends[0].steer,true);
        assert.ok(sends[0].topics.some(t=>t.topic==='review' && t.note==='manual replacement note'));
        await page.locator('.msg.user.held').first().waitFor();
        assert.equal(await page.locator('.msg.user.held .vox-badge').count(),0);

        // Explicit dismissal suppresses the derived union until a fresh take.
        await open(topic);await dictate('dictated board note');await close();
        await page.locator('[data-unvoice-input]').click();await voiceBadge(false);
        await open(topic);await close();await voiceBadge(false);
        await open(topic);await dictate('dictated board note again');
        const responsePromise=tab.waitForResponse(r=>r.url().endsWith('/s/livesession/message') && r.request().method()==='POST');
        await editor.press('Control+Shift+Enter');const response=await responsePromise;
        assert.equal(response.ok(),true,`${response.status()}: ${await response.text()}`);
        assert.equal(sends.length,2);assert.equal(sends[1].voiceInput,true);assert.equal(sends[1].steer,true);
        assert.ok(sends[1].topics.some(t=>t.topic==='review' && t.note==='dictated board note again'));
        await page.locator('.msg.user.held .vox-badge').first().waitFor();
        assert.equal(await page.locator('.msg.user.held .vox-badge').count(),1);
        await tab.reload();const iframe=tab.locator('iframe.sframe.on');await iframe.waitFor();
        page=await(await iframe.elementHandle()).contentFrame();await page.locator('.msg.user.held .vox-badge').first().waitFor();
      } else {
        // The standalone fixture includes only wswhiteboard shared assets.
        assert.equal(await page.evaluate(()=>typeof window.WsComposer),'undefined');
        assert.equal(await pop.getAttribute('data-no-voice'),'1');
        assert.equal(await page.locator('.bpc-mic').isVisible(),false);
        assert.equal(await page.locator('.bpc-ptt-hint').isVisible(),false);
        await editor.fill('topic note');await close();
        assert.equal(await page.locator('#reply-text').inputValue(),'<wb:answers>\n03=^plain check note\n[review]^topic note\n</wb:answers>');
        await no.click();await editor.fill('rejection reason');await close();
        assert.equal(await page.locator('#reply-text').inputValue(),'<wb:answers>\n03=no^rejection reason\n[review]^topic note\n</wb:answers>');
      }
      assert.deepEqual(errors,[],`${live?'live':'standalone'} page errors`);
      console.log(`PASS ${live?'live':'standalone'} board popup acceptance`);
      await tab.close();
    }
  } finally {await browser.close();}
})().catch(e=>{console.error(e);process.exitCode=1;});
