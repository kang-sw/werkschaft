'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

// Runs in the renderer with the detached input as its receiver. Keep the
// original disk-backed File in the session frame all the way through drop.
function dropFile() {
  const doc = this.ownerDocument, win = doc.defaultView;
  const file = this.files[0];
  const dataTransfer = new win.DataTransfer();
  dataTransfer.items.add(file);
  const editor = doc.querySelector('#ctext').wsc.editor;
  const drop = new win.DragEvent('drop', { bubbles: true, cancelable: true, dataTransfer });
  editor.dispatchEvent(drop);
  return { name: file.name, size: file.size, handled: drop.defaultPrevented };
}

module.exports = async function composerFileDrop({ wc, out, receiver, js, waitFor, paint, save, pass }) {
  const field = receiver + ".querySelector('#ctext')";
  const chips = receiver + ".querySelector('#cimgs').childElementCount";
  await waitFor('live composer draft restored', `!!${receiver}.querySelector('#grid:not([inert]) #composer .wsc-editor')`);
  assert.deepEqual(await js(wc, `(() => {
    const doc = ${receiver}, win = doc.defaultView;
    return { rid: doc.documentElement.dataset.rid, local: doc.documentElement.dataset.sysopen,
      sameOrigin: win.location.origin === location.origin, childBridge: 'werkschaftFolderDrop' in win,
      topBridge: typeof window.werkschaftFolderDrop?.pathFor, text: ${field}.value, chips: ${chips} };
  })()`), { rid: 'livesession', local: '1', sameOrigin: true, childBridge: false,
    topBridge: 'function', text: '', chips: 0 });

  const file = path.resolve(out, 'binary drop.bin');
  const fence = '`'.repeat(1 + Math.max(0, ...(file.match(/`+/g) || []).map(run => run.length)));
  const mention = '@' + fence + file + fence;
  const bytes = Buffer.from([0x41, 0x00, 0xff, 0x80]);
  const cdp = wc.debugger;
  const uploads = [];
  function observe(_event, method, params) {
    if (method !== 'Network.requestWillBeSent') return;
    const request = params.request;
    const route = new URL(request.url).pathname;
    // The composer uploads attachments in the session message POST.
    if (/^(POST|PUT|PATCH)$/.test(request.method) && /\/(message|attachments?|upload)(\/|$)/.test(route)) {
      uploads.push(route);
    }
  }

  cdp.attach();
  cdp.on('message', observe);
  try {
    await cdp.sendCommand('Network.enable');
    fs.writeFileSync(file, bytes, { flag: 'wx' });
    try {
      const input = await cdp.sendCommand('Runtime.evaluate', {
        expression: `Object.assign(${receiver}.createElement('input'), { type: 'file' })`
      });
      assert(!input.exceptionDetails, input.exceptionDetails?.exception?.description);
      const { objectId } = input.result;
      await cdp.sendCommand('DOM.setFileInputFiles', { objectId, files: [file] });
      const drop = await cdp.sendCommand('Runtime.callFunctionOn', {
        objectId, functionDeclaration: dropFile.toString(), returnByValue: true
      });
      assert(!drop.exceptionDetails, drop.exceptionDetails?.exception?.description);
      assert.deepEqual(drop.result.value, { name: path.basename(file), size: bytes.length, handled: true });

      await waitFor('binary drop classified', `${field}.value.length > 0 || ${chips} > 0`);
      await paint(wc);
      assert.equal(await js(wc, field + '.value'), mention + ' ');
      assert.equal(await js(wc, chips), 0);
      assert.equal(await js(wc, `'werkschaftFolderDrop' in ${receiver}.defaultView`), false);
      assert((await save(wc, 'composer-binary-drop')).length > 0, 'empty composer screenshot');
    } finally {
      fs.unlinkSync(file);
      assert(await js(wc, `(() => {
        const input = ${field}, win = input.ownerDocument.defaultView;
        input.value = '';
        input.dispatchEvent(new win.Event('input', { bubbles: true }));
        input.blur();
        return win.wsSaveSessionDraft();
      })()`), 'empty composer draft saved');
    }
    assert.equal(await js(wc, field + '.value'), '');
    assert.deepEqual(uploads, []);
  } finally {
    cdp.removeListener('message', observe);
    cdp.detach();
  }
  pass('composer.binary-drop-local-mention', { mention, chips: 0, uploads: 0, screenshot: 'composer-binary-drop.png' });
};
