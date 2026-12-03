'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

test('generated textfile classic helpers run synchronously without changing the legacy script mode', t => {
  const file = path.join(__dirname, 'assets/generated/textfile-classic.mjs');
  if (!fs.existsSync(file)) return t.skip('frontend build has not run');
  const ctx = vm.createContext({TextEncoder, TextDecoder});
  vm.runInContext('var window = globalThis;', ctx);
  vm.runInContext(fs.readFileSync(file, 'utf8'), ctx);
  assert.equal(typeof ctx.WsTextFile.skipTextFile, 'function');
  assert.equal(ctx.WsTextFile.cleanTextFileName('dir/file.txt'), 'file.txt');
  const preview = '<mailbox id="id:inside"/>';
  const tag = '<textfile id="#1" bytes="70" lines="1" preview="' + Buffer.byteLength(preview) + '" path="/a/0123456789abcdef-1.txt">' + preview + '</textfile>';
  assert.equal(ctx.WsTextFile.skipTextFile(tag, 0), tag.length);
  vm.runInContext('(function () { legacyMode = this === globalThis; })();', ctx);
  assert.equal(ctx.legacyMode, true);
});

test('textfile helpers and legacy dashboard bundles retain classic delivery', () => {
  const template = fs.readFileSync(path.join(__dirname, 'assets/dashboard.tmpl'), 'utf8');
  const helper = '<script>{{.Assets.TextFileScript}}</script>';
  const frame = '<script src="/s/{{.Assets.ScriptFile}}"></script>';
  const inline = '<script>{{.Assets.InlineScript}}{{.Assets.InlineSourceURL}}</script>';
  assert.equal(template.split(helper).length - 1, 3);
  assert(template.indexOf(helper) < template.indexOf('<script src="/s/{{.Assets.FrameScriptFile}}">'));
  assert(template.indexOf(helper) < template.indexOf(frame));
  assert.equal(template.split(inline).length - 1, 3);
  const externalHelper = '<script src="/s/{{.Assets.TextFileFile}}"></script>';
  assert.equal(template.split(externalHelper).length - 1, 1);
  assert(template.indexOf(externalHelper) < template.indexOf('<script src="/s/{{.Assets.FrameScriptFile}}">'));
  assert(template.indexOf(externalHelper) < template.indexOf(frame));
  // Optional UI modules do not change the classic helpers or legacy bundle.
  for (const tag of template.matchAll(/<script\b[^>]*>[\s\S]*?<\/script>/g)) {
    if (/TextFile(?:Script|File)|InlineScript|Assets\.ScriptFile/.test(tag[0])) {
      assert.doesNotMatch(tag[0], /type="module"/);
    }
  }
});
