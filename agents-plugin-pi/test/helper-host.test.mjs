import assert from 'node:assert/strict';
import { mkdtempSync, mkdirSync, realpathSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import test from 'node:test';
import { helperHost } from '../src/helper-host.mjs';

test('plain Node helpers resolve Pi peers from the real CLI, not the payload or cwd', t => {
  const root = realpathSync(mkdtempSync(join(tmpdir(), 'ws-helper-host-')));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const file = (name, body) => { const p = join(root, name); mkdirSync(dirname(p), { recursive: true }); writeFileSync(p, body); return p; };
  const cli = file('host/dist/bundle/cli.js', '');
  file('host/dist/bundle/index.js', 'export class ModelRegistry {}');
  file('host/dist/index.js', 'throw Error("wrong graph")');
  file('host/package.json', '{"name":"@earendil-works/pi-coding-agent"}');
  file('host/node_modules/@earendil-works/pi-tui/package.json', '{"name":"@earendil-works/pi-tui","main":"index.js"}');
  const tui = file('host/node_modules/@earendil-works/pi-tui/index.js', 'export class Text {}');
  file('host/node_modules/@earendil-works/pi-ai/package.json', '{"name":"@earendil-works/pi-ai","exports":{".":"./index.js","./compat":"./compat.js"}}');
  file('host/node_modules/@earendil-works/pi-ai/index.js', '');
  file('host/node_modules/@earendil-works/pi-ai/compat.js', '');
  const resolved = helperHost(cli);
  assert.equal(resolved.sdk, join(dirname(cli), 'index.js'));
  assert.equal(resolved.alias['@earendil-works/pi-tui'], tui);
  assert.equal(resolved.alias['@earendil-works/pi-coding-agent'], resolved.sdk);
  rmSync(resolved.sdk);
  assert.throws(() => helperHost(cli), /SDK unavailable/);
  assert.equal(helperHost(file('ordinary-test.mjs', '')), undefined);
});
