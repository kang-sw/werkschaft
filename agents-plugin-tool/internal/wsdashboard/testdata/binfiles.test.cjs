'use strict';

const assert = require('node:assert/strict');
const { test } = require('node:test');
const { waitUntil } = require('../../wstestutil/js/testwait.cjs');
const { buildFullFixture, readAssetFile } = require('./textfiles-harness.cjs');

const rid = 'abc123';
const ref = '0123456789abcdef-1.bin';
const tag = '<file id="#7" bytes="3" name="도면.zip" path="/cache/dashboard/sessions/abc123/inbox/attachments/0123456789abcdef-1.bin"/>';
const cp949 = Uint8Array.of(0xb0, 0xa1, 0xb3, 0xaa); // 가나
const probe = 65536;
const limit = 10 * 1024 * 1024;
const text = '가'.repeat(1400);
const binary = () => new File([cp949], 'old.txt', { type: 'text/plain' });
const largeText = () => new File([text], 'large.txt', { type: 'text/plain' });
const photo = (type = 'png') => new File([cp949], 'image.' + type, { type: 'image/' + type });
const fixture = (opts = {}) => buildFullFixture({ rid, ...opts });
const plain = value => JSON.parse(JSON.stringify(value));

function desktop(f, pathFor, self = false) {
  f.root.setAttribute('data-sysopen', '1');
  const win = f.ctx.window;
  f.ctx.framed = !self;
  const top = self ? win : { location: { origin: win.location.origin } };
  win.top = top;
  top.document = self ? f.doc : { documentElement: f.doc.createElement('html') };
  top.__wsDesktopCaps = { shell: 'electron', apiVersion: 1, features: ['folder-drop.v1'] };
  top.werkschaftFolderDrop = { pathFor };
  return top;
}

// The DOM handlers discard addFiles' promise. Observe it synchronously so
// both the bridge timing and completion of all selected files are testable.
function dispatch(f, route, files, items) {
  const add = f.ctx.addFiles;
  let pending;
  f.ctx.addFiles = (...args) => (pending = add(...args));
  try {
    if (route === 'drop') {
      const ev = new f.env.FakeEvent('drop', { cancelable: true });
      ev.dataTransfer = {
        types: ['Files'], files,
        items: items || files.map(file => ({ kind: 'file', getAsFile: () => file })),
      };
      f.composer.dispatchEvent(ev);
      assert.equal(ev.defaultPrevented, true);
    } else {
      f.cattach.click();
      f.cfile.files = files;
      f.cfile.value = 'selected';
      f.cfile.dispatchEvent(new f.env.FakeEvent('change', { bubbles: true }));
      assert.equal(f.cfile.value, '');
    }
  } finally {
    f.ctx.addFiles = add;
  }
  return pending;
}

function edit(f, value) {
  f.ctext.value = value;
  f.ctext.setSelectionRange(value.length, value.length);
  f.ctext.dispatchEvent(new f.env.FakeEvent('input', { bubbles: true }));
}

async function send(f) {
  f.ctx.sendMessage();
  await waitUntil('composer finished posting', () => !f.ctx.outboxPosting);
  assert.equal(f.posts.length, 1, f.warnings.join('\n'));
  assert.equal(f.posts[0].url, 'message');
  return plain(f.posts[0].body);
}

async function reload(previous) {
  // Fresh JS state, carrying only the two browser storage projections.
  const f = fixture();
  for (const [k, v] of previous.localMem) f.localMem.set(k, v);
  for (const [k, v] of previous.env.idbData) f.env.idbData.set(k, structuredClone(v));
  f.ctx.startDraftRecovery();
  await f.ctx.draftReady;
  await f.ctx.draftWrite;
  return f;
}

test('the hidden multi-file chooser keeps its images and text hint', () => {
  const tmpl = readAssetFile('wsdashboard', 'assets/dashboard.tmpl');
  const picker = tmpl.match(/<input\b[^>]*\bid="cfile"[^>]*>/)?.[0];
  assert.ok(picker);
  assert.match(picker, /\btype="file"/);
  assert.match(picker, /\bmultiple\b/);
  assert.match(picker, /\bhidden\b/);
  assert.equal(picker.match(/\baccept="([^"]+)"/)?.[1],
    'image/*,text/*,.txt,.md,.log,.json,.csv,.xml,.yaml,.yml,.toml,.ini,.cfg,.conf,.sh,.bash,.zsh,' +
    '.ps1,.py,.js,.ts,.tsx,.jsx,.go,.rs,.c,.h,.cpp,.hpp,.java,.rb,.php,.html,.css,.sql,.diff,.patch');
});

for (const route of ['drop', 'pick']) {
  test(route + ' hands the original Files to the same-origin top synchronously and inserts fenced paths at the caret', async () => {
    const f = fixture();
    const files = [binary(), new File(['\0'], 'data.bin')];
    const paths = ['C:\\My Folder\\한글.zip', '/tmp/a `b.bin'];
    const seen = [];
    desktop(f, file => { seen.push(file); return paths[seen.length - 1]; });
    f.ctext.value = 'beforeREPLACEafter';
    f.ctext.setSelectionRange(6, 13);
    const done = dispatch(f, route, files);
    assert.equal(seen.length, files.length);
    files.forEach((file, i) => assert.strictEqual(seen[i], file));
    await done;
    assert.equal(f.ctx.window.werkschaftFolderDrop, undefined);
    const expected = 'before ' + paths.map(p => f.ctx.window.wsMention.mentionParts(p).text).join(' ') + ' after';
    assert.equal(f.ctext.value, expected);
    assert.equal(f.ctx.sharedAttachmentCount(), 0);
    assert.equal(f.posts.length, 0);
    const body = await send(f);
    assert.equal(body.text, expected);
    assert.equal(body.files, undefined);
    assert.equal(body.fileRefs, undefined);
  });

  test(route + ' classifies NUL at 0, 65535, 65536 and EOF, CP949, and split UTF-8 identically', async () => {
    const f = fixture();
    const nulFiles = [0, probe - 1, probe, probe + 8].map(offset => {
      const data = new Uint8Array(probe + 9).fill(97);
      data[offset] = 0;
      return new File([data], 'nul-' + offset + '.txt', { type: 'text/plain' });
    });
    const invalid = [...nulFiles, binary()];
    const split = new File(['x'.repeat(probe - 2), '😀끝'], 'split.log');
    const short = new File(['valid 한국어'], 'looks-binary.bin', { type: 'application/octet-stream' });
    await dispatch(f, route, [...invalid, short, split]);
    assert.deepEqual(f.warnings, []);
    assert.equal(f.ctx.binFiles.length, invalid.length);
    invalid.forEach((file, i) => {
      assert.strictEqual(f.ctx.binFiles[i].blob, file);
      assert.equal(f.ctx.binFiles[i].n, i + 1);
      assert.ok(f.ctext.value.includes('[File #' + (i + 1) + ']'));
    });
    assert.equal(f.ctx.textRefs[0].body, 'valid 한국어');
    assert.equal(f.ctx.textFiles[0].n, 2);
    assert.strictEqual(f.ctx.textFiles[0].blob, split);
    assert.equal(f.fetchCalls.length + f.posts.length, 0);
  });

  test(route + ' above 10 MiB neither slices nor reads with or without a usable path', async () => {
    for (const local of [true, false]) {
      const f = fixture();
      const calls = [];
      const huge = {
        name: 'archive.zip', type: 'application/zip', size: limit + 1,
        slice() { calls.push('slice'); throw new Error('unexpected slice'); },
        arrayBuffer() { calls.push('read'); throw new Error('unexpected read'); },
      };
      const seen = [];
      desktop(f, file => { seen.push(file); return local ? '/tmp/archive.zip' : ''; }, true);
      await dispatch(f, route, [huge]);
      assert.strictEqual(seen[0], huge);
      assert.deepEqual(calls, []);
      assert.equal(f.ctx.sharedAttachmentCount(), 0);
      assert.equal(f.ctext.value.trim(), local ? '@/tmp/archive.zip' : '');
      assert.equal(f.warnings.length, local ? 0 : 1);
      if (!local) assert.match(f.warnings[0], /10 MiB/);
    }
  });
}

test('relay declines non-local, login, cross-origin, unavailable and capability-denied hosts before calling pathFor', async () => {
  for (const [reason, block] of Object.entries({
    remote: f => f.root.removeAttribute('data-sysopen'),
    disabled: f => f.root.setAttribute('data-sysopen', '0'),
    login: f => f.root.setAttribute('data-login-gate', ''),
    topLogin: (_, top) => top.document.documentElement.setAttribute('data-login-gate', ''),
    reloading: f => { f.ctx.loginReloading = true; },
    shell: f => { f.ctx.shell = true; },
    noSession: f => { f.ctx.rid = ''; },
    history: f => { f.ctx.mode = 'history'; },
    crossOrigin: (_, top) => { top.location.origin = 'https://other.invalid'; },
    inaccessible: (_, top) => Object.defineProperty(top, 'location', { get() { throw new Error('SecurityError'); } }),
    denied: (_, top) => { top.__wsDesktopCaps.features = []; },
    noCaps: f => { delete f.ctx.window.WsDesktopCaps; },
    noBridge: (_, top) => { delete top.werkschaftFolderDrop; },
    nonCallable: (_, top) => { top.werkschaftFolderDrop.pathFor = true; },
  })) {
    const f = fixture(), file = binary();
    let calls = 0;
    const top = desktop(f, () => { calls++; return '/tmp/file.zip'; });
    block(f, top);
    await dispatch(f, 'drop', [file]);
    assert.equal(calls, 0, reason);
    assert.strictEqual(f.ctx.binFiles[0]?.blob, file, reason);
    assert.equal(f.ctext.value.trim(), '[File #1]', reason);
  }
});

test('empty, relative and throwing pathFor fall back to the original binary Blob', async () => {
  for (const pathFor of [() => '', () => 'tmp/a', () => { throw new Error('bridge gone'); }]) {
    const f = fixture(), file = binary();
    desktop(f, pathFor);
    await dispatch(f, 'pick', [file]);
    assert.strictEqual(f.ctx.binFiles[0].blob, file);
    assert.deepEqual(f.warnings, []);
  }
});

for (const local of [false, true]) {
  test('directories and probe or tail read failures never attach ' + (local ? 'with' : 'without') + ' a path', async () => {
    const f = fixture(), seen = [];
    if (local) desktop(f, file => { seen.push(file); return '/tmp/' + file.name; });
    const dir = { name: 'directory', size: limit + 1 };
    let calls = 0;
    await dispatch(f, 'drop', [dir], [{
      kind: 'file', webkitGetAsEntry: () => ({ isDirectory: true, name: dir.name }),
      getAsFile() { calls++; return dir; },
    }]);
    assert.equal(calls, 0);
    assert.equal(seen.length, 0);
    const fail = async () => { throw new Error('gone'); };
    const head = binary();
    head.arrayBuffer = fail;
    const tail = new File(['a'.repeat(probe + 1)], 'tail.dat');
    const slice = tail.slice.bind(tail);
    tail.slice = (start, end) => {
      const part = slice(start, end);
      if (start === probe) part.arrayBuffer = fail;
      return part;
    };
    await dispatch(f, 'pick', [head, tail]);
    assert.deepEqual(f.warnings, [dir, head, tail].map(file => f.ctx.wsT('js.img.readfail', file.name)));
    assert.equal(seen.length, local ? 2 : 0);
    assert.equal(f.ctext.value, '');
    assert.equal(f.ctx.sharedAttachmentCount(), 0);
    assert.equal(f.posts.length, 0);
  });
}

test('stale picker and in-flight probe cannot attach to a switched session', async () => {
  const f = fixture();
  const seen = [];
  desktop(f, file => { seen.push(file); return '/tmp/file.dat'; });
  f.cattach.click();
  f.ctx.rid = 'next';
  f.cfile.files = [binary()];
  f.cfile.dispatchEvent(new f.env.FakeEvent('change'));
  assert.equal(seen.length, 0);
  const file = binary();
  const read = Promise.withResolvers();
  file.arrayBuffer = () => read.promise;
  const done = dispatch(f, 'drop', [file]);
  assert.equal(seen.length, 1);
  f.ctx.rid = 'third';
  read.resolve(cp949.buffer);
  await done;
  assert.equal(f.ctext.value, '');
  assert.equal(f.ctx.sharedAttachmentCount(), 0);
});

test('desktop keeps image MIME routing, UTF-8 text files, plain paste and native explorer drops', async () => {
  const f = fixture(), seen = [];
  desktop(f, file => { seen.push(file); return '/tmp/' + file.name; });
  const small = new File(['ok'], 'short.zip'), large = largeText();
  await dispatch(f, 'drop', [...['png', 'jpeg', 'gif', 'webp'].map(photo), small, large]);
  assert.deepEqual(seen, [small, large]);
  assert.equal(f.ctx.imgs.length, 4);
  assert.equal(f.ctx.textRefs[0].body, 'ok');
  assert.strictEqual(f.ctx.textFiles[0].blob, large);
  const pasted = 'p'.repeat(2048) + '\0';
  assert.equal(f.pastePlain(pasted).defaultPrevented, true);
  assert.equal(f.ctx.textRefs[1].body, pasted);
  assert.equal(f.pastePlain('hello').defaultPrevented, false);
  const ev = new f.env.FakeEvent('drop', { cancelable: true });
  const mime = 'application/x-ws-explorer-paths';
  ev.dataTransfer = { types: [mime], getData: () => JSON.stringify(['/tmp/other.zip']) };
  f.composer.dispatchEvent(ev);
  assert.ok(f.ctext.value.includes('@/tmp/other.zip'));
  assert.equal(f.ctx.binFiles.length, 0);
  assert.equal(seen.length, 2);
});

test('independent File, Image and Text markers survive deletion and undo without claiming opaque markers', async () => {
  const f = fixture(), file = binary();
  await dispatch(f, 'drop', [photo(), largeText(), file]);
  const original = f.ctext.value;
  for (const kind of ['File', 'Image', 'Text']) assert.ok(original.includes('[' + kind + ' #1]'));
  const chip = f.cimgs.querySelector('[data-binfile-n="1"]');
  assert.ok(chip.textContent.includes(file.name));
  assert.ok(chip.textContent.includes('4 B'));
  assert.equal(chip.querySelector('a,template'), null);
  assert.equal(chip.hasAttribute('data-binfile-src'), false);

  const marks = '[File #1] [Text #4] [Image #5]';
  const opaque = [
    tag.replace('도면.zip', marks),
    f.ctx.textRefBlock(2, marks),
    '<textfile id="#3" bytes="100" lines="1" preview="' + marks.length + '" path="/x">' + marks + '</textfile>',
  ].join(' ');
  edit(f, original.replace('[File #1]', '') + opaque);
  assert.equal(f.ctx.binFiles.length, 0);
  assert.deepEqual(plain(f.ctx.allBinNums()), {});
  assert.deepEqual(plain(f.ctx.allNums()), { 1: true });
  edit(f, original + '[File #1] ' + opaque);
  assert.strictEqual(f.ctx.binFiles[0].blob, file);
  f.cimgs.querySelector('[data-unbin="1"]').click();
  assert.equal(f.ctext.value, original.replace('[File #1] ', '') + opaque);
  assert.equal(f.ctx.binFiles.length, 0);
  assert.equal(f.ctx.sharedAttachmentCount(), 2);
  await dispatch(f, 'pick', [binary()]);
  assert.equal(f.ctx.binFiles[0].n, 2);
  edit(f, f.ctext.value + ' [File #1]');
  assert.deepEqual(Array.from(f.ctx.binFiles, b => b.n), [1, 2]);
  assert.strictEqual(f.ctx.binFiles[0].blob, file);
  assert.equal(f.fetchCalls.length, 0);
});

test('text marker scan ignores a marker inside binary tag metadata', async () => {
  const f = fixture();
  await dispatch(f, 'drop', [largeText()]);
  const literal = tag.replace('도면.zip', '[Text #1]');
  edit(f, literal);
  assert.equal(f.ctx.textFiles.length, 0, 'metadata cannot own a text attachment');
  assert.deepEqual(plain(f.ctx.allTextNums()), {});
});

test('text chip deletion preserves a marker inside binary tag metadata', async () => {
  const f = fixture();
  await dispatch(f, 'drop', [largeText()]);
  const literal = tag.replace('도면.zip', '[Text #1]');
  edit(f, f.ctext.value + literal);
  f.ctx.unattachTextFile(1);
  assert.equal(f.ctext.value, literal);
  assert.equal(f.ctx.textFiles.length, 0);
});

test('a literal #9999 wraps binary numbering while reserving live and deleted markers', async () => {
  const f = fixture();
  edit(f, '[File #1] [File #9999]');
  await dispatch(f, 'pick', [binary()]);
  assert.equal(f.ctx.binFiles[0].n, 2);
  f.ctx.unattachBinFile(2);
  await dispatch(f, 'drop', [binary()]);
  assert.equal(f.ctx.binFiles[0].n, 3);
});

test('eighth mixed slot accepts a binary, ninth refuses admission, undo and cancel merge atomically', async () => {
  const f = fixture();
  await dispatch(f, 'drop', [photo(), largeText(), ...Array.from({ length: 6 }, binary)]);
  assert.equal(f.ctx.sharedAttachmentCount(), 8);
  assert.equal(f.ctx.binFiles.length, 6);
  const full = f.ctext.value;
  await dispatch(f, 'pick', [binary()]);
  assert.equal(f.ctext.value, full);
  assert.equal(f.ctx.binFiles.length, 6);
  assert.match(f.warnings.at(-1), /8 attachments/);
  assert.equal(f.ctx.restoreHeld([{ text: 'return [File #7]\n\n' + tag }]), false);
  assert.equal(f.ctext.value, full);
  assert.equal(f.ctx.sharedAttachmentCount(), 8);

  edit(f, full.replace('[File #6]', ''));
  await dispatch(f, 'pick', [largeText()]);
  edit(f, f.ctext.value + ' [File #6]');
  assert.equal(f.ctx.binFiles.length, 5);
  assert.equal(f.ctx.sharedAttachmentCount(), 8);
  const body = await send(f);
  assert.equal(body.images.length, 1);
  assert.equal(body.files.length, 5);
  assert.equal(body.textFiles.length, 2);
});

test('binary uploads and returned refs reserve 4096 bytes each before text promotion', async () => {
  for (const extra of [0, 1]) {
    const f = fixture();
    f.ctx.restoreHeld([{ text: 'returned [File #7]\n\n' + tag }]);
    const file = binary(), log = largeText();
    await dispatch(f, 'drop', [file, log]);
    const prefix = '😀한 [File #1] [File #2] [Text #1] ';
    const prose = prefix + 'x'.repeat(65536 - 3 * 4096 - Buffer.byteLength(prefix) + extra);
    edit(f, prose);
    if (!extra) {
      const body = await send(f);
      assert.equal(body.text, prose);
      assert.deepEqual(body.fileRefs, [{ n: 1, name: '도면.zip', ref }]);
      assert.deepEqual(body.files, [{ n: 2, name: file.name, data: Buffer.from(cp949).toString('base64') }]);
      assert.deepEqual(body.textFiles, [{ n: 1, name: log.name, data: Buffer.from(text).toString('base64') }]);
      assert.equal(f.warnings.length, 0);
    } else {
      f.ctx.sendMessage();
      assert.equal(f.ctx.outbox.length, 0);
      assert.equal(f.posts.length, 0);
      assert.equal(f.ctext.value, prose);
      assert.equal(f.ctx.binFiles[0].ref, ref);
      assert.strictEqual(f.ctx.binFiles[1].blob, file);
      assert.strictEqual(f.ctx.textFiles[0].blob, log);
      assert.equal(f.warnings.length, 1);
    }
  }
});

test('a local path uses only prose bytes, while an inline promotion cannot take a ninth mixed slot', async () => {
  const f = fixture();
  await dispatch(f, 'drop', [photo(), largeText(), ...Array.from({ length: 6 }, binary)]);
  desktop(f, () => '/tmp/local.bin');
  await dispatch(f, 'pick', [binary()]);
  assert.ok(f.ctext.value.includes('@/tmp/local.bin'));
  const head = f.ctext.value;
  const prose = head + 'a'.repeat(65536 - 7 * 4096 - Buffer.byteLength(head));
  // A 4096-byte inline body plus its envelope would only fit if promoted.
  edit(f, prose.slice(0, -4096 - ' [Text #2]'.length));
  f.pastePlain('t'.repeat(4096));
  f.ctx.sendMessage();
  assert.equal(f.ctx.outbox.length, 0);
  assert.equal(f.ctx.textRefs.length, 1);
  assert.equal(f.ctx.sharedAttachmentCount(), 8);
  assert.equal(f.warnings.at(-1), f.ctx.wsT('js.textfile.max', 8));
  edit(f, prose);
  const body = await send(f);
  assert.equal(body.text, prose);
  assert.equal(body.files.length, 6);
});

test('binary chips block slash selections and shell submission through cexecAttached', async () => {
  const f = fixture(), file = binary();
  f.ctx.cexecEnabled = true;
  assert.equal(f.ctx.cexecAttached(), false);
  await dispatch(f, 'drop', [file]);
  assert.equal(f.ctx.cexecAttached(), true);
  const chip = f.ctx.binFiles[0];
  function refuse(text, warning) {
    edit(f, text);
    f.ctx.sendMessage();
    assert.deepEqual(f.warnings.splice(0), [f.ctx.wsT(warning)]);
    assert.equal(f.ctx.outbox.length, 0);
    assert.equal(f.posts.length, 0);
    assert.equal(f.fetchCalls.length, 0);
    assert.equal(f.ctext.value, text);
    assert.equal(f.ctx.binFiles.length, 1);
    assert.strictEqual(f.ctx.binFiles[0], chip);
    assert.strictEqual(chip.blob, file);
    assert.ok(f.cimgs.querySelector('[data-unbin="1"]'));
  }
  for (const command of ['/sleep', '/insights', '/alarm', '/computer-use']) {
    refuse(command + ' [File #1]', 'js.cmd.files');
  }
  f.ctx.cmdSel = { name: 'build' };
  refuse('args [File #1]', 'js.cmd.files');
  assert.deepEqual(f.ctx.cmdSel, { name: 'build' });
  f.ctx.cmdSel = null;
  const attached = f.ctx.cexecAttached;
  let checked = false;
  f.ctx.cexecAttached = () => { checked = true; return attached(); };
  refuse('!echo [File #1]', 'js.cexec.attachments');
  assert.ok(checked, 'the shell attachment gate handled the refusal');
});

test('local bubbles link only typed binary refs and never fetch a quoted tag', () => {
  const f = fixture();
  const bubble = (text, tfiles) => f.ctx.outboxBubble({ pics: [], tfiles, back: { text } });
  const good = bubble('open [File #7]', [{ binary: true, n: 7, ref, name: '도면.zip', bytes: 3 }]);
  const anchors = good.querySelectorAll('[data-binfile-src]');
  assert.equal(anchors.length, 2); // prose tag and thumbnail
  for (const link of anchors) {
    assert.equal(link.tagName, 'A');
    assert.equal(link.href, '/s/' + rid + '/attachment/' + ref);
    assert.equal(link.getAttribute('download'), '도면.zip');
    assert.equal(link.getAttribute('data-binfile-bytes'), '3');
  }
  assert.ok(!good.textContent.includes('/cache/'));
  const invalid = [tag.replace(rid, 'other'), tag.replace('/sessions/', '/sessions/../sessions/'),
    tag.replace('/inbox/', '/elsewhere/'), tag.replace(ref, '../' + ref), tag.slice(0, -1)];
  for (const raw of [tag, ...invalid]) {
    const bad = bubble('open [File #7]\n\n' + raw, []);
    assert.equal(bad.querySelector('[data-binfile-src]'), null);
    assert.ok(bad.textContent.includes(raw));
  }
  // Even a daemon return must pass the session and path checks.
  const quoted = invalid.join('\n\n');
  assert.equal(f.ctx.stripTextBlocks(quoted, rid).text, quoted);
  assert.equal(f.ctx.restoreHeld([{ text: quoted }]), true);
  assert.equal(f.ctext.value, quoted);
  assert.equal(f.ctx.binFiles.length, 0);
  assert.equal(f.fetchCalls.length, 0);
});

for (const mode of ['failed send', 'failed inline send', 'queued return']) {
  for (const typed of [false, true]) {
    test(mode + ' keeps a same-session tag literal ' + (typed ? 'beside an upload' : 'without files'), async () => {
      const f = fixture({ onPost(_url, _body, reply) { reply(false, 'refused'); } });
      const file = binary();
      if (typed) await dispatch(f, 'drop', [file]);
      const prefix = 'quote [File #7]\n\n' + tag;
      const text = prefix + (typed ? '\n[File #1]' : '');
      edit(f, text);
      let restored, rows;
      if (mode === 'failed inline send') {
        rows = [{ kind: 'mention', start: 0, end: 5, key: 'm', payload: { anchor: 'quote' } }];
        const editor = {
          ordered: () => rows, snapshot: () => rows,
          restore: ranges => { restored = plain(ranges); },
        };
        f.ctx.inlineEditor = () => editor;
        f.ctx.syncInlineTopics = () => {};
      }
      const queued = mode === 'queued return';
      f.ctx.outboxPosting = queued;
      f.ctx.sendMessage();
      const message = f.ctx.outbox[0];
      assert.equal(message.tfiles.length, Number(typed));
      assert.equal(f.ctext.value, '');
      rows = []; // The editor drops its live ranges when the send clears the field.
      if (queued) {
        assert.equal(message.recoveryState, 'queued');
        if (!typed) delete message.tfiles; // Older text-only records omit the list.
        assert.equal(await f.ctx.outboxReturn([message]), true);
        assert.equal(f.posts.length, 0);
      } else {
        await waitUntil('failed message returned to composer', () => f.posts.length === 1 && !f.ctx.outboxPosting);
        assert.deepEqual(f.warnings, [f.ctx.wsT('js.send.fail', 'refused')]);
        assert.equal(f.posts[0].body.text, text);
        assert.equal(f.posts[0].body.fileRefs, undefined);
        if (mode === 'failed inline send') {
          assert.equal(message.back.inline.text, text);
          assert.deepEqual(restored, plain(message.back.inline.capsules));
        } else assert.equal(message.back.inline, null);
      }
      assert.equal(f.ctx.outbox.length, 0);
      assert.equal(message.back.fromOutbox, undefined);
      assert.equal(f.ctx.binFiles.length, Number(typed));
      assert.equal(f.cimgs.querySelectorAll('[data-unbin]').length, Number(typed));
      assert.equal(f.ctext.value, prefix + (typed ? '\n' + f.ctx.binMarker(f.ctx.binFiles[0].n) : ''));
      if (typed) {
        assert.strictEqual(f.ctx.binFiles[0].blob, file);
        assert.equal(f.ctx.binFiles[0].ref, '');
      }
      assert.equal(f.fetchCalls.length, 0);
    });
  }
}

test('cancel to fileRefs re-send preserves a literal foreign tag and renumbers around an active upload', async () => {
  const forged = tag.replace('/abc123/', '/other/');
  const f = fixture({
    onPost(url, body, respond) {
      assert.equal(url, '/s/abc123/cancel');
      respond(true, { text: 'read [File #7] and ' + forged + '\n\n' + tag });
    },
  });
  const current = binary();
  await dispatch(f, 'drop', [current]);
  f.ctx.cancelEntry('20261201T000000.000000003Z-12345678', () => assert.fail('cancel failed'));
  assert.equal(f.ctx.binFiles.length, 2);
  assert.strictEqual(f.ctx.binFiles[0].blob, current);
  const returned = f.ctx.binFiles[1];
  assert.equal(returned.ref, ref);
  assert.equal(returned.n, 2);
  assert.equal(returned.blob, null);
  assert.equal(returned.bytes, 3);
  assert.equal(f.ctext.value, 'read [File #2] and ' + forged + '\n\n[File #1]');
  f.cimgs.querySelector('[data-unbin="1"]').click();
  assert.equal(await f.ctx.saveDraft(), true);
  const restored = await reload(f);
  const body = await send(restored);
  assert.equal(body.files, undefined);
  assert.equal(body.textFiles, undefined);
  assert.deepEqual(body.fileRefs, [{ ref, n: 2, name: '도면.zip' }]);
  assert.equal(body.text, 'read [File #2] and ' + forged);
  assert.equal(restored.warnings.length, 0);
});

test('valid file tags inside opaque text bodies cannot hydrate as cancelled files', () => {
  const f = fixture();
  const inline = f.ctx.textRefBlock(7, tag);
  const preview = '<textfile id="#8" bytes="500" lines="1" preview="' + Buffer.byteLength(tag) +
    '" path="/tmp/0123456789abcdef-2.txt">' + tag + '</textfile>';
  f.ctx.restoreHeld([{ text: '[Text #7] [Text #8]\n\n' + inline + '\n\n' + preview }]);
  assert.equal(f.ctx.textRefs[0].body, tag);
  assert.equal(f.ctx.textFiles.length, 1);
  assert.equal(f.ctx.binFiles.length, 0);
  assert.equal(f.cimgs.querySelector('[data-binfile-n]'), null);
});

test('IndexedDB alone holds bytes, the local mirror reports losses by kind, and reload restores the next number', async () => {
  const f = fixture();
  await dispatch(f, 'pick', [binary(), largeText()]);
  assert.equal(await f.ctx.saveDraft(), true);
  const raw = f.localMem.get('ws.dashboard.draft.' + rid);
  const legacy = JSON.parse(raw);
  assert.deepEqual(legacy.binFiles, [{ n: 1, name: 'old.txt', bytes: 4 }]);
  assert.deepEqual(legacy.lostBinFiles, [1]);
  assert.deepEqual(legacy.lostTextFiles, [1]);
  assert.ok(!raw.includes(Buffer.from(cp949).toString('base64')));
  assert.ok(!raw.includes(text));
  assert.equal(f.ctx.WsRail.emptyDraft({ binFiles: legacy.binFiles }), false);
  assert.equal(f.ctx.WsRail.emptyDraft({ lostBinFiles: [1] }), false);
  const parts = f.env.idbData.get(rid).active.textFiles;
  assert.equal(parts.length, 2);
  assert.deepEqual(new Uint8Array(await parts.find(p => p.binary).blob.arrayBuffer()), cp949);
  assert.equal(await parts.find(p => !p.binary).blob.text(), text);

  const restored = await reload(f);
  assert.deepEqual(new Uint8Array(await restored.ctx.binFiles[0].blob.arrayBuffer()), cp949);
  assert.equal(await restored.ctx.textFiles[0].blob.text(), text);
  await dispatch(restored, 'drop', [binary()]);
  assert.deepEqual(Array.from(restored.ctx.binFiles, b => b.n), [1, 2]);
  assert.deepEqual(restored.warnings, []);

  for (const lostBinary of [true, false]) {
    const missing = fixture();
    missing.ctx.restoreDraft(legacy, [], null, parts.filter(p => !!p.binary !== lostBinary));
    assert.equal(missing.ctext.value.trim(), lostBinary ? '[Text #1]' : '[File #1]');
    assert.equal(missing.ctx.binFiles.length, lostBinary ? 0 : 1);
    assert.equal(missing.ctx.textFiles.length, lostBinary ? 1 : 0);
    const warning = lostBinary ? 'js.draft.binfileslost' : 'js.draft.textfileslost';
    assert.deepEqual(missing.warnings, [missing.ctx.wsT(warning, 1)]);
  }
});

test('lost markers cut UTF-16 selections, mentions and capsules without touching opaque metadata', () => {
  const f = fixture();
  const opaque = tag.replace('도면.zip', '[File #1] [Image #2]');
  const before = '😀 [Image #2] [File #1] 한 ' + opaque + ' [File #1] @foo 끝';
  const after = '😀 한 ' + opaque + ' @foo 끝';
  const start = before.indexOf('@foo'), next = after.indexOf('@foo');
  const span = { start, end: start + 4 };
  let capsules;
  f.ctext.wsc = { restore(rows) { capsules = rows; } };
  f.ctx.liveMention = (m, value) => value.slice(m.start, m.end) === m.text;
  f.ctx.restoreDraft({
    text: before, lost: [2], lostBinFiles: [1], sel: [before.indexOf('[File') + 3, before.length],
    mentions: [{ ...span, text: '@foo' }],
    capsules: [{ ...span, kind: 'pick', id: 'picked', key: 'pick', label: 'foo', payload: { anchor: '@foo' } }],
  }, [], null, []);
  assert.equal(f.ctext.value, after);
  assert.equal(f.ctext.selectionStart, '😀 '.length);
  assert.equal(f.ctext.selectionEnd, after.length);
  assert.deepEqual(plain(f.ctx.mentions), [{ start: next, end: next + 4, text: '@foo' }]);
  assert.equal(capsules[0].start, next);
  assert.equal(capsules[0].end, next + 4);
  assert.equal(f.warnings.length, 2);
});

async function queueMixedFiles() {
  const f = fixture();
  await dispatch(f, 'drop', [binary(), largeText()]);
  assert.equal(await f.ctx.saveDraft(), true);
  // Model a busy pump. Keep the new message queued during the reload.
  f.ctx.outboxPosting = true;
  f.ctx.sendMessage();
  const queued = f.ctx.outbox[0];
  assert.equal(queued.recoveryState, 'queued');
  // Even if an encoded payload is already present, only blobs may persist.
  queued.body.files = [{ n: 1, data: 'binary-upload' }];
  queued.body.textFiles = [{ n: 1, data: 'text-upload' }];
  assert.equal(await f.ctx.saveDraft(), true);
  assert.equal(f.posts.length, 0);
  const record = f.env.idbData.get(rid);
  const deliveries = Object.values(record.deliveries);
  assert.equal(deliveries.length, 1);
  const saved = deliveries[0];
  assert.equal(saved.state, 'queued');
  assert.equal(saved.body.files, undefined);
  assert.equal(saved.body.textFiles, undefined);
  assert.equal(saved.tfiles.length, 2);
  assert.ok(saved.tfiles.every(p => p.n === 1 && p.blob instanceof Blob));
  assert.ok(record.removed.length >= 2, 'moving both saved blobs to the outbox must exercise tombstone recovery');
  const loaded = await reload(f);
  assert.equal(loaded.posts.length, 0);
  assert.equal(loaded.ctx.outbox.length, 1);
  assert.equal(loaded.ctx.outbox[0].paused, true);
  assert.equal(loaded.ctx.outbox[0].recoveryState, 'queued');
  return loaded;
}

test('queued File #1 and Text #1 survive reload, return to draft, save and another reload', async () => {
  const f = await queueMixedFiles();
  assert.equal(await f.ctx.outboxReturn([f.ctx.outbox[0]]), true);
  assert.equal(f.ctx.outbox.length, 0);
  const returned = f.ctext.value;
  assert.equal(f.ctx.textFiles.length, 1);
  assert.equal(f.ctx.binFiles.length, 1);
  assert.ok(returned.includes(f.ctx.binMarker(f.ctx.binFiles[0].n)));
  assert.ok(returned.includes(f.ctx.textMarker(f.ctx.textFiles[0].n)));
  edit(f, returned + ' edited');
  assert.equal(await f.ctx.saveDraft(), true);
  const restored = await reload(f);
  assert.equal(restored.ctx.outbox.length, 0);
  assert.equal(restored.ctext.value, returned + ' edited');
  assert.equal(restored.ctx.binFiles.length, 1);
  assert.equal(restored.ctx.textFiles.length, 1);
  assert.deepEqual(new Uint8Array(await restored.ctx.binFiles[0].blob.arrayBuffer()), cp949);
  assert.equal(await restored.ctx.textFiles[0].blob.text(), text);
  assert.deepEqual(restored.warnings, []);
});

test('explicit send after reload rebuilds queued files and textFiles from separate blobs', async () => {
  const f = await queueMixedFiles();
  const action = f.ctx.recoveredRows.querySelector('button');
  assert.equal(action.textContent, f.ctx.wsT('js.delivery.send'));
  action.click();
  await waitUntil('recovered delivery settled', () => !f.ctx.outboxPosting);
  assert.equal(f.posts.length, 1);
  const body = plain(f.posts[0].body);
  assert.deepEqual(body.files, [{ name: 'old.txt', n: 1, data: Buffer.from(cp949).toString('base64') }]);
  assert.deepEqual(body.textFiles, [{ name: 'large.txt', n: 1, data: Buffer.from(text).toString('base64') }]);
  assert.equal(body.fileRefs, undefined);
  assert.deepEqual(f.warnings, []);
});

test('asset skew keeps the draft and missing or mismatched files echo cancels and restores the original bytes', async () => {
  const blocked = fixture();
  await dispatch(blocked, 'drop', [binary()]);
  blocked.ctx.assetsSkewed = true;
  blocked.ctx.sendMessage();
  assert.equal(blocked.posts.length, 0);
  assert.equal(blocked.ctx.outbox.length, 0);
  assert.equal(blocked.ctx.binFiles.length, 1);
  assert.deepEqual(blocked.warnings, [blocked.ctx.wsT('js.binfile.skew.reload')]);

  for (const echo of [{}, { files: 0 }, { files: 2 }]) {
    const id = '20261201T000000.000000001Z-abcdef01';
    const f = fixture({
      onPost(url, body, reply) {
        if (url === 'message') reply(true, { ok: true, id, ...echo });
        else reply(true, { ok: true, text: body.text });
      },
    });
    const file = binary();
    await dispatch(f, 'drop', [file]);
    f.ctx.sendMessage();
    await waitUntil('file skew cancellation finished', () => !f.ctx.outboxPosting);
    assert.deepEqual(f.posts.map(p => p.url), ['message', '/s/abc123/cancel']);
    assert.equal(f.posts[1].body.id, id);
    assert.equal(f.ctx.outbox.length, 0);
    assert.strictEqual(f.ctx.binFiles[0].blob, file);
    assert.equal(f.ctext.value.trim(), f.ctx.binMarker(f.ctx.binFiles[0].n));
    assert.deepEqual(f.warnings, [f.ctx.wsT('js.binfile.skew.missing')]);
    assert.equal(await f.ctx.saveDraft(), true);
    const restored = await reload(f);
    assert.deepEqual(new Uint8Array(await restored.ctx.binFiles[0].blob.arrayBuffer()), cp949);
  }
});

test('capture conflict keeps both blobs and renumbers only non-opaque file markers and UTF-16 ranges', () => {
  const { mergeCaptureDraft } = require('../../../frontend/src/lib/capture-recovery.ts');
  const { ctx } = fixture();
  const anchor = '[capture:window [File #9]]';
  const opaque = tag.replace('도면.zip', '[File #9]');
  function draft(prefix) {
    const value = prefix + ' 😀 [File #9] ' + anchor + ' ' + opaque + ' @foo [Text #9] [File #9]';
    const at = value.indexOf(anchor), mention = value.indexOf('@foo');
    return {
      text: value, sel: [mention, value.length],
      mentions: [{ start: mention, end: mention + 4, text: '@foo' }],
      capsules: [{ kind: 'capture', key: 'capture', start: at, end: at + anchor.length,
        payload: { anchor, capture: { card: 'window' } } }],
      binFiles: [{ n: 9, name: 'test.bin', bytes: 4 }], lostBinFiles: [9],
    };
  }
  const saved = { binary: true, id: 'current', n: 9, blob: binary() };
  const added = { binary: true, id: 'incoming', n: 9, blob: new File(['\0new'], 'test.bin') };
  const current = { draft: draft('saved'), textFiles: [saved] };
  const incoming = draft('incoming'), base = draft('old');
  const pool = ctx.captureFilePool({}, current, incoming, base, [added], new Set(), true);
  const numbered = pool.number(incoming, [added]);
  const expected = 'incoming 😀 [File #10] ' + anchor + ' ' + opaque + ' @foo [Text #9] [File #10]';
  assert.equal(numbered.text, expected);
  assert.equal(numbered.binFiles[0].n, 10);
  assert.deepEqual(plain(numbered.lostBinFiles), [10]);
  assert.deepEqual(plain(numbered.sel), [expected.indexOf('@foo'), expected.length]);
  const range = numbered.capsules[0], mention = numbered.mentions[0];
  assert.equal(expected.slice(range.start, range.end), anchor);
  assert.equal(expected.slice(mention.start, mention.end), '@foo');
  const merged = mergeCaptureDraft(current.draft, numbered, pool.number(base, [added]));
  assert.equal(merged.draft.text, expected);
  assert.equal(merged.conflict.text, current.draft.text);
  assert.strictEqual(pool.remote[0].blob, saved.blob);
  assert.equal(pool.remote[0].n, 9);
  assert.strictEqual(pool.local[0].blob, added.blob);
  assert.equal(pool.local[0].n, 10);
});
