'use strict';
// Signed runtime archives use the same package version and updater key as the shell.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const crypto = require('node:crypto');
const { packArchive } = require('./runtime-archive.cjs');
const { MANIFEST, generate, verify } = require('./runtime-manifest.cjs');
const minisign = require('./minisign.cjs');

for (const channel of ['stable', 'canary']) test(`signed ${channel} runtime feed preserves legacy archives and adds Linux`, async t => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'ws-runtime-release-'));
  t.after(() => fs.rmSync(root, { recursive: true, force: true }));
  const contract = JSON.parse(fs.readFileSync(path.resolve(__dirname, '../../../agents-plugin-wsflow/runtime.json')));
  const version = contract.plugin_version + (channel === 'canary' ? '-canary.1' : '');
  const archives = [];
  for (const [platform, format, binary] of [
    ['darwin-arm64', 'tar.gz', 'ws-mcp'],
    ['windows-amd64', 'zip', 'ws-mcp.exe'],
    ['linux-amd64', 'tar.gz', 'ws-mcp'],
  ]) {
    const input = path.join(root, platform);
    fs.mkdirSync(input);
    const bytes = Buffer.from(`offline ${platform} daemon fixture`);
    fs.writeFileSync(path.join(input, binary), bytes);
    fs.writeFileSync(path.join(input, binary + '.metadata.json'), JSON.stringify({
      schema_version: 1, version, mcp_protocol: contract.mcp_protocol,
      binary_sha256: crypto.createHash('sha256').update(bytes).digest('hex'),
    }));
    fs.writeFileSync(path.join(input, 'runtime.json'), JSON.stringify(contract));
    const file = path.join(root, `ws-mcp-runtime-${platform}.${format}`);
    packArchive(input, file, { platform });
    archives.push({ platform, file, format });
  }
  const pair = minisign.encodeSecretKey({ seed: crypto.randomBytes(32), id: crypto.randomBytes(8), encrypt: false });
  const output = path.join(root, 'feed');
  const options = {
    version, channel, mcpProtocol: contract.mcp_protocol, minShellAPI: 1,
    urlBase: `https://github.com/example/project/releases/download/v${version}/`,
    output, archives, timestamp: 1700000000, publishedAt: '2026-12-01T00:00:00Z',
    env: { TAURI_SIGNING_PRIVATE_KEY: pair.secret, WERKSCHAFT_UPDATER_PUBLIC_KEY: pair.publicKey },
  };
  const result = await generate(options);
  assert.deepEqual(fs.readdirSync(output).sort(), [MANIFEST, MANIFEST + '.sig']);
  const verified = await verify({ dir: output, version, channel, pubkey: pair.publicKey, archives });
  assert.deepEqual(verified, result.manifest);
  assert.deepEqual(Object.keys(verified.platforms), ['darwin-arm64', 'linux-amd64', 'windows-amd64']);
  for (const { platform, file, format } of archives) {
    const entry = verified.platforms[platform];
    assert.equal(entry.url, options.urlBase + path.basename(file));
    assert.equal(entry.format, format);
    assert.equal(entry.size, fs.statSync(file).size);
  }
  const wrong = version.replace(/^(\d+)\./, (_, major) => `${Number(major) + 1}.`);
  await assert.rejects(verify({ dir: output, version: wrong, channel, pubkey: pair.publicKey, archives }), /version/);
  fs.appendFileSync(archives[0].file, 'changed bytes');
  await assert.rejects(verify({ dir: output, version, channel, pubkey: pair.publicKey, archives }), /does not match/);
});
