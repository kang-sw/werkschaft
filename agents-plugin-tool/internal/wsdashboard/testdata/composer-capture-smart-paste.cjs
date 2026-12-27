// Composer single-capture smart paste restore (overlay Cmd/Ctrl+C bundle):
// one PNG plus one slot-1 windowCaptureBlock becomes a native window capsule.
const assert = require('node:assert/strict');

module.exports = async function smartPaste(tab, page) {
  await page.evaluate(() => {
    const png = 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==';
    const file = name => new File([Uint8Array.from(atob(png), c => c.charCodeAt(0))], name, { type: 'image/png' });
    const contexts = {
      hits: { v: 1, source: 'main', hits: [2, 3], partial: false, truncated: false, nodes: [
        { id: 1, parent: null, segment: 'main', children: [2, 3] },
        { id: 2, parent: 1, segment: 'button#save', text: 'Save', children: [] },
        { id: 3, parent: 1, segment: 'a#help', text: 'Help', children: [] }] },
      empty: { v: 1, source: 'main', hits: [], nodes: [], partial: false, truncated: false },
      partial: { v: 1, source: 'main', hits: [], nodes: [], partial: true, truncated: false },
    };
    window.sp = {
      file, bindings: { classic: window.WsCaptureSerialization },
      // The real overlay serializer: slot 1, note "" (no pre-attach note).
      block: (context = 'hits', image = 1) => WsCaptureSerialization.windowCaptureBlock({ card: 'window',
        rect: { x: 3, y: 4, width: 50, height: 60 }, image, raster: 'ok', lineage: null, lineageState: 'none', note: '',
        context: contexts[context] }),
      reset: (text = 'keep tail', at = 5) => {
        captureTest.clear(); ctext.value = text; ctext.focus(); ctext.setSelectionRange(at, at);
      },
      paste: (text, files = [file('capture.png')], target = ctext) => {
        const dt = new DataTransfer();
        files.forEach(f => dt.items.add(f));
        if (text != null) dt.setData('text/plain', text);
        let forwarded = 0; const count = () => forwarded++;
        target.addEventListener('paste', count);
        target.wsc.editor.dispatchEvent(new ClipboardEvent('paste', { clipboardData: dt, bubbles: true, cancelable: true }));
        target.removeEventListener('paste', count);
        return forwarded;
      },
      state: () => {
        const rows = ctext.wsc.snapshot(), captures = rows.filter(r => r.kind === 'capture');
        return { text: ctext.value, rows: rows.length, captures: captures.map(r => r.payload.capture),
          images: captureTest.images().length, textRefs: captureTest.textNumbers().length, textFiles: captureTest.textFileCount() };
      },
    };
  });

  // Restored capsule shape: one window capsule owning one image, no textref.
  const restored = async (variant, binding) => {
    // Draft saves may lazily rebind the codec; pin the binding under test.
    const state = await page.evaluate(([variant, binding]) => {
      window.WsCaptureSerialization = sp.bindings[binding];
      sp.reset();
      const block = variant === 'crlf' ? sp.block().replace(/\n/g, '\r\n') : variant === 'padded' ? '\n  ' + sp.block() + '\n\n' : sp.block();
      return { forwarded: sp.paste(block), ...sp.state() };
    }, [variant, binding]);
    assert.equal(state.forwarded, 0, binding + ' ' + variant + ' restores before the synthetic re-dispatch');
    assert.equal(state.rows, 1); assert.equal(state.captures.length, 1);
    assert.equal(state.images, 1); assert.equal(state.textRefs, 0); assert.equal(state.textFiles, 0);
    assert.equal(state.text, 'keep [capture:window] tail');
    const c = state.captures[0];
    assert.equal(c.card, 'window'); assert.equal(c.raster, 'ok'); assert.equal(c.image, 1); assert.equal(c.note, '');
    assert.deepEqual(c.rect, { x: 3, y: 4, width: 50, height: 60 });
    assert.equal(c.lineageState, 'ok', binding + ' regenerates lineage state from the context');
    assert.deepEqual(c.projection.items, [{ selector: 'button#save', text: 'Save' }, { selector: 'a#help', text: 'Help' }]);
    return c;
  };
  const sent = async binding => {
    const request = tab.waitForRequest(r => r.url().endsWith('/s/livesession/message') && r.method() === 'POST');
    await page.locator('#csend').click();
    const body = (await request).postDataJSON();
    assert.equal(body.images.length, 1, binding + ' upload carries the pasted PNG');
    assert(body.text.includes('<ws:capture card="window" rect="3,4,50x60" raster="attached" image="1" lineage-state="ok">'), body.text);
    assert(body.text.includes('<ws:dom untrusted="page-data"'), binding + ' send carries the regenerated projection: ' + body.text);
    assert(body.text.includes('<ws:item selector="button#save">Save</ws:item>'), body.text);
  };
  await tab.route('**/s/livesession/message', route => route.fulfill({ json: { id: '20261225T000000.000000000Z-12345678' } }));

  // Classic composer binding.
  assert.equal(await page.evaluate(() => typeof sp.bindings.classic.classifyCaptureRecovery), 'undefined', 'starts on the classic binding');
  const lf = await restored('lf', 'classic');
  assert.deepEqual(await restored('crlf', 'classic'), lf, 'CRLF clipboard text restores identically');
  assert.deepEqual(await restored('padded', 'classic'), lf, 'surrounding whitespace is ignored');
  await restored('lf', 'classic');
  await sent('classic');

  // Derived lineage states for complete-empty and partial contexts.
  for (const [context, lineageState] of [['empty', 'empty'], ['partial', 'unavailable']]) {
    const state = await page.evaluate(context => { sp.reset(); return { forwarded: sp.paste(sp.block(context)), ...sp.state() }; }, context);
    assert.equal(state.forwarded, 0); assert.equal(state.captures.length, 1, context);
    assert.equal(state.captures[0].lineageState, lineageState, context);
    assert(!state.captures[0].projection, context + ' has no projected items');
  }

  // An expanded selection is replaced, with the caret at either end.
  for (const caret of ['end', 'start']) {
    const state = await page.evaluate(caret => {
      sp.reset('keep SELECTED tail'); ctext.setSelectionRange(5, 13);
      if (caret === 'start') {
        const sel = getSelection(), r = sel.getRangeAt(0);
        sel.setBaseAndExtent(r.endContainer, r.endOffset, r.startContainer, r.startOffset);
      }
      return { forwarded: sp.paste(sp.block()), ...sp.state() };
    }, caret);
    assert.equal(state.forwarded, 0);
    assert.equal(state.text, 'keep [capture:window] tail', 'caret at ' + caret);
    assert.equal(state.captures.length, 1); assert.equal(state.images, 1);
  }

  // Rebound lazy module (the object captureModule assigns) keeps the restore path.
  assert.equal(await page.evaluate(async () => {
    sp.bindings.rebound = await captureTest.loadCaptureModule();
    return sp.bindings.rebound !== sp.bindings.classic && typeof sp.bindings.rebound.classifyCaptureRecovery;
  }), 'function', 'captureModule yields the lazily imported module');
  assert.deepEqual(await restored('lf', 'rebound'), lf, 'rebound binding restores identically');
  await sent('rebound');

  // Fall-through: ordinary paste handling runs and no composer text is removed.
  const fallThrough = async (name, setup, expectImages) => {
    const state = await page.evaluate(([name, setup]) => {
      sp.reset('keep SELECTED tail', 5); ctext.setSelectionRange(18, 18);
      const block = sp.block();
      let forwarded;
      const run = (text, files) => { forwarded = sp.paste(text, files); };
      if (setup === 'raw') {
        ctext.wsc.editor.dispatchEvent(new KeyboardEvent('keydown', { key: 'V', code: 'KeyV', ctrlKey: true, shiftKey: true, bubbles: true, cancelable: true }));
        run(block);
      } else if (setup === 'extra') run('see this\n' + block);
      else if (setup === 'trailing') run(block + '\nthanks');
      else if (setup === 'two') run(block, [sp.file('a.png'), sp.file('b.png')]);
      else if (setup === 'jpeg') run(block, [new File([sp.file('a.png')], 'a.jpg', { type: 'image/jpeg' })]);
      else if (setup === 'truncated') run(block.split('\n').slice(0, 3).join('\n'));
      else if (setup === 'tampered') run(block.replace('"hits":[2,3]', '"hits": [2,3]'));
      else if (setup === 'slot') run(sp.block('hits', 2));
      else if (setup === 'image-only') run(null);
      else if (setup === 'protection') captureTest.withoutProtection(() => run(block));
      else if (setup === 'codec') {
        const codec = window.WsCaptureSerialization;
        window.WsCaptureSerialization = { ...codec, projectCaptureContext: undefined };
        try { run(block); } finally { window.WsCaptureSerialization = codec; }
      } else if (setup === 'other-field') {
        const note = document.createElement('textarea'); document.body.appendChild(note);
        WsCapsules.attach(note); note.focus();
        forwarded = sp.paste(block, undefined, note);
        note.wsc.editor.remove(); note.remove();
      }
      return { forwarded, ...sp.state() };
    }, [name, setup]);
    assert.equal(state.captures.length, 0, name + ' creates no window capsule');
    if (setup !== 'other-field') assert.equal(state.forwarded, 1, name + ' reaches the synthetic re-dispatch');
    assert(state.text.startsWith('keep SELECTED tail'), name + ' removes no composer text: ' + state.text);
    // pasteImages attaches on a later task; wait for the ordinary chip count.
    await page.waitForFunction(n => captureTest.images().length === n, expectImages);
    assert.equal(await page.evaluate(() => ctext.wsc.snapshot().filter(r => r.kind === 'capture').length), 0, name + ' stays capsule-free');
    return state;
  };
  await fallThrough('raw paste bypass', 'raw', 1);
  const extra = await fallThrough('leading text', 'extra', 1);
  assert(extra.text.includes('Window capture v1'), 'leading text keeps the ordinary text paste: ' + extra.text);
  await fallThrough('trailing text', 'trailing', 1);
  await fallThrough('two images', 'two', 2);
  await fallThrough('non-PNG image', 'jpeg', 1);
  await fallThrough('truncated block', 'truncated', 1);
  await fallThrough('tampered block', 'tampered', 1);
  await fallThrough('wrong image slot', 'slot', 1);
  await fallThrough('image-only copy', 'image-only', 1);
  await fallThrough('protection unavailable', 'protection', 1);
  await fallThrough('missing codec function', 'codec', 1);
  await fallThrough('non-composer field', 'other-field', 0);
  await page.evaluate(() => captureTest.clear());
};
