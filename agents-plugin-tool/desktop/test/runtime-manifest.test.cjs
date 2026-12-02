'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const zlib = require('node:zlib');
const crypto = require('node:crypto');
const { execFileSync } = require('node:child_process');
const minisign = require('../scripts/minisign.cjs');
const { publicKey, verifySignature } = require('../scripts/release-signature.cjs');
const { inspectArchive, packArchive, tarHeader, entryPath } = require('../scripts/runtime-archive.cjs');
const { checkVersion, generate, verify, MANIFEST } = require('../scripts/runtime-manifest.cjs');
const { VERSION, PROTOCOL, FIXTURE, ENV, fakePackage } = require('../scripts/runtime-manifest-e2e.cjs');
const key = require('./runtime-test-key.cjs');

const SCRIPT = path.join(__dirname, '..', 'scripts', 'runtime-manifest.cjs');
const GO_FIXTURE = path.join(__dirname, '..', '..', 'internal', 'wsruntimeupdate', 'testdata', 'nodefeed');
const blake = bytes => crypto.createHash('blake2b512').update(bytes).digest();

function tmp(t) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'runtime-manifest-test-'));
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  return dir;
}

function packed(t, platform, ext, edit, packOptions = {}) {
  const dir = tmp(t), root = fakePackage(path.join(dir, 'pkg'), { platform });
  if (edit) edit(root);
  const file = path.join(dir, `ws-mcp-runtime-${platform}.${ext}`);
  packArchive(root, file, { platform, ...packOptions });
  return { dir, file, archive: { platform, file, format: ext } };
}

const options = (output, archives, extra = {}) => ({ version: VERSION, channel: 'stable', mcpProtocol: PROTOCOL, minShellAPI: 1,
  urlBase: 'https://example.invalid/download/v0.55.1', output, archives, env: ENV, ...extra });

test('the Tauri CLI test key signs runtime feeds both verifiers accept', () => {
  const secret = minisign.secretKey(key.SECRET, key.PASSWORD);
  assert.equal(minisign.encodePublicKey(secret), key.PUBLIC);
  // The Tauri CLI's own signature (hedged, so not byte-equal to ours) verifies under the decoded key.
  const lines = Buffer.from(key.TAURI_SIG, 'base64').toString('utf8').trimEnd().split('\n');
  const raw = Buffer.from(lines[1], 'base64').subarray(10), pub = publicKey(key.PUBLIC).key;
  assert.ok(crypto.verify(null, blake(Buffer.from('test')), pub, raw));
  assert.ok(crypto.verify(null, Buffer.concat([raw, Buffer.from(lines[2].slice('trusted comment: '.length))]), pub,
    Buffer.from(lines[3], 'base64')));
  assert.throws(() => minisign.secretKey(key.SECRET, 'wrong'), /decrypt/);
});

test('regenerates the Go fixture byte for byte', async t => {
  const output = tmp(t);
  const archives = [['darwin-arm64', 'tar.gz'], ['windows-amd64', 'zip']].map(([platform, format]) =>
    ({ platform, format, file: path.join(GO_FIXTURE, `ws-mcp-runtime-${platform}.${format}`) }));
  const result = await generate(options(output, archives, { urlBase: FIXTURE.urlBase, publishedAt: FIXTURE.publishedAt,
    timestamp: FIXTURE.timestamp }));
  assert.equal(result.publicKey, key.PUBLIC);
  assert.equal(fs.readFileSync(path.join(GO_FIXTURE, 'pubkey'), 'utf8').trim(), key.PUBLIC);
  for (const name of [MANIFEST, `${MANIFEST}.sig`]) {
    assert.ok(fs.readFileSync(path.join(output, name)).equals(fs.readFileSync(path.join(GO_FIXTURE, name))), name);
  }
  // STORE fixtures pin all archive bytes across native zlib implementations.
  // Other tests exercise the default compressed release packer.
  for (const { platform, format, file } of archives) {
    assert.ok(fs.readFileSync(packed(t, platform, format, null, { compress: false }).file).equals(fs.readFileSync(file)), `${platform} archive`);
  }
});

test('canonical fixture packs span stored blocks and preserve every payload byte', async t => {
  const payload = Buffer.alloc(140000, 0xa5);
  for (const [platform, format] of [['darwin-arm64', 'tar.gz'], ['windows-amd64', 'zip']]) {
    const make = () => packed(t, platform, format, root => fs.writeFileSync(path.join(root, 'large.bin'), payload), { compress: false });
    const first = make(), second = make();
    const bytes = fs.readFileSync(first.file);
    assert.ok(bytes.equals(fs.readFileSync(second.file)), `${platform} repeat pack`);
    const result = await inspectArchive(first.file, { platform, format, version: VERSION, mcpProtocol: PROTOCOL });
    assert.ok(result.files.includes('large.bin'));
    if (format === 'tar.gz') {
      assert.equal(bytes.subarray(0, 10).toString('hex'), '1f8b08000000000000ff');
      assert.ok(zlib.gunzipSync(bytes).includes(payload));
    } else {
      const at = bytes.indexOf(Buffer.from('large.bin'));
      assert.equal(bytes.readUInt16LE(at - 30 + 8), 0, 'ZIP STORE method');
      assert.ok(bytes.subarray(at + 'large.bin'.length).includes(payload));
    }
  }
});

test('generates a version-bound manifest that verify and the Go-shaped checks accept', async t => {
  const tar = packed(t, 'darwin-arm64', 'tar.gz'), zip = packed(t, 'windows-amd64', 'zip');
  const output = path.join(tmp(t), 'feed');
  const { manifest } = await generate(options(output, [zip.archive, tar.archive], { timestamp: 1, publishedAt: '' }));
  const bytes = fs.readFileSync(path.join(output, MANIFEST)), sig = fs.readFileSync(path.join(output, `${MANIFEST}.sig`), 'utf8');
  assert.deepEqual(Object.keys(JSON.parse(bytes)), ['schema_version', 'channel', 'version', 'mcp_protocol', 'min_shell_api', 'platforms']);
  assert.deepEqual(Object.keys(manifest.platforms), ['darwin-arm64', 'windows-amd64']);
  assert.deepEqual(manifest.platforms['windows-amd64'], { url: 'https://example.invalid/download/v0.55.1/ws-mcp-runtime-windows-amd64.zip',
    sha256: crypto.createHash('sha256').update(fs.readFileSync(zip.file)).digest('hex'), size: fs.statSync(zip.file).size, format: 'zip' });
  const comment = Buffer.from(sig, 'base64').toString('utf8').split('\n')[2];
  assert.equal(comment, `trusted comment: timestamp:1\tfile:${MANIFEST}\tversion:${VERSION}`);
  verifySignature(publicKey(key.PUBLIC), sig, blake(bytes), VERSION);
  assert.throws(() => verifySignature(publicKey(key.PUBLIC), sig, blake(bytes), '0.55.2'), /does not bind/);
  await verify({ dir: output, version: VERSION, channel: 'stable', pubkey: key.PUBLIC, archives: [tar.archive, zip.archive] });
  await assert.rejects(verify({ dir: output, version: VERSION, channel: 'canary', pubkey: key.PUBLIC }), /do not match/);
  await assert.rejects(verify({ dir: output, version: VERSION, channel: 'stable', pubkey: key.PUBLIC,
    archives: [{ ...tar.archive, platform: 'windows-amd64' }] }), /does not match the manifest entry/);
  await assert.rejects(generate(options(output, [tar.archive])), /EEXIST/);
  fs.appendFileSync(path.join(output, MANIFEST), ' ');
  await assert.rejects(verify({ dir: output, version: VERSION, channel: 'stable', pubkey: key.PUBLIC }), /verify/);
});

test('refuses archives the Go fetcher or the shell would refuse', async t => {
  const meta = root => path.join(root, 'ws-mcp.metadata.json');
  const edits = [
    [root => fs.writeFileSync(path.join(root, 'ws-mcp'), 'other bytes'), /binary_sha256/],
    [root => fs.writeFileSync(meta(root), JSON.stringify({ ...JSON.parse(fs.readFileSync(meta(root))), version: '0.55.2' })), /metadata version/],
    [root => fs.writeFileSync(meta(root), JSON.stringify({ ...JSON.parse(fs.readFileSync(meta(root))), mcp_protocol: 'x' })), /mcp_protocol/],
    [root => fs.rmSync(path.join(root, 'runtime.json')), /missing runtime\.json/],
    [root => fs.writeFileSync(path.join(root, 'runtime.json'), '{'), /not valid JSON/],
    [root => fs.writeFileSync(path.join(root, 'runtime.json'), JSON.stringify({ plugin: 'ws', plugin_version: '0.55.1', mcp_protocol: 'x' })), /runtime\.json mcp_protocol/],
    [root => fs.renameSync(path.join(root, 'ws-mcp'), path.join(root, 'bin', 'ws-mcp')), /missing ws-mcp at the archive root/],
  ];
  for (const [edit, pattern] of edits) {
    for (const ext of ['tar.gz', 'zip']) {
      const { archive } = packed(t, 'darwin-arm64', ext, edit);
      await assert.rejects(inspectArchive(archive.file, { ...archive, version: VERSION, mcpProtocol: PROTOCOL }), pattern);
    }
  }
  // A Windows package names ws-mcp.exe; the same files under a darwin key are refused.
  const win = packed(t, 'windows-amd64', 'zip');
  await assert.rejects(inspectArchive(win.file, { platform: 'darwin-arm64', format: 'zip', version: VERSION, mcpProtocol: PROTOCOL }), /missing ws-mcp/);
  await assert.rejects(generate(options(path.join(tmp(t), 'out'), [packed(t, 'darwin-arm64', 'tar.gz', edits[0][0]).archive])), /binary_sha256/);
});

test('refuses unsafe tar members and links, and pack refuses links', async t => {
  const dir = tmp(t);
  const tarOf = (name, type, body = Buffer.alloc(0)) => {
    const file = path.join(dir, `${crypto.randomUUID()}.tar.gz`);
    const pad = Buffer.alloc((512 - body.length % 512) % 512);
    fs.writeFileSync(file, zlib.gzipSync(Buffer.concat([tarHeader(name, body.length, 0o644, type), body, pad, Buffer.alloc(1024)])));
    return file;
  };
  const opts = { platform: 'darwin-arm64', format: 'tar.gz', version: VERSION, mcpProtocol: PROTOCOL };
  await assert.rejects(inspectArchive(tarOf('../evil', '0', Buffer.from('x')), opts), /Unsafe archive entry/);
  await assert.rejects(inspectArchive(tarOf('a\\b', '0', Buffer.from('x')), opts), /Unsafe archive entry/);
  await assert.rejects(inspectArchive(tarOf('link', '2'), opts), /not a regular file or directory/);
  for (const name of ['/abs', 'a/../b', 'c:d', 'a//b']) assert.throws(() => entryPath(name), /Unsafe/);
  assert.equal(entryPath('./'), '');
  assert.equal(entryPath('./rsrc/'), 'rsrc');
  for (const name of ['rsrc/Aux.json', 'CON', 'a/nul.txt', 'com1', 'LPT9.x', 'COM²', 'conin$', 'x/a.', 'b /c', 'Con .txt']) {
    assert.throws(() => entryPath(name), /not portable to Windows/, name);
  }
  for (const name of ['console.json', 'COM0', 'lpt10', 'auxiliary/a', 'a.b/c.d']) assert.equal(entryPath(name), name);
  if (process.platform !== 'win32') {
    const root = fakePackage(path.join(dir, 'pkg'), { platform: 'darwin-arm64' });
    fs.symlinkSync('ws-mcp', path.join(root, 'alias'));
    assert.throws(() => packArchive(root, path.join(dir, 'x.tar.gz')), /link or special file/);
  }
});

test('validates versions, channels, URLs and keys', async t => {
  for (const good of ['0.55.1', '1.2.3-canary.4']) checkVersion(good, 'canary');
  for (const bad of ['v0.55.1', '0.55', '0.055.1', '0.55.1+build', '9007199254740992.0.0', `0.0.1-${'a'.repeat(60)}`]) {
    assert.throws(() => checkVersion(bad, 'canary'), /Invalid runtime version/);
  }
  assert.throws(() => checkVersion('0.55.1-canary.1', 'stable'), /prerelease/);
  assert.throws(() => checkVersion('0.55.1', 'nightly'), /Unknown runtime channel/);
  const { archive } = packed(t, 'darwin-arm64', 'tar.gz');
  const out = () => path.join(tmp(t), 'out');
  await assert.rejects(generate(options(out(), [archive], { urlBase: 'http://example.com/' })), /https/);
  await generate(options(out(), [archive], { urlBase: 'http://127.0.0.1:8080/feed' }));
  await assert.rejects(generate(options(out(), [archive], { env: {} })), /Set WERKSCHAFT_RUNTIME_SIGNING_KEY/);
  await assert.rejects(generate(options(out(), [archive], { env: { ...ENV, WERKSCHAFT_RUNTIME_SIGNING_KEY_PASSWORD: 'no' } })), /WERKSCHAFT_RUNTIME_SIGNING_KEY: /);
  const other = minisign.encodePublicKey({ id: Buffer.alloc(8, 1), publicKey: crypto.randomBytes(32) });
  await assert.rejects(generate(options(out(), [archive], { env: { ...ENV, WERKSCHAFT_RUNTIME_PUBLIC_KEY: other } })), /does not match WERKSCHAFT_RUNTIME_PUBLIC_KEY/);
  // The updater key is the fallback, checked against the updater public key.
  const tauri = { TAURI_SIGNING_PRIVATE_KEY: key.SECRET, TAURI_SIGNING_PRIVATE_KEY_PASSWORD: key.PASSWORD };
  await generate(options(out(), [archive], { env: { ...tauri, WERKSCHAFT_UPDATER_PUBLIC_KEY: key.PUBLIC } }));
  await assert.rejects(generate(options(out(), [archive], { env: { ...tauri, WERKSCHAFT_UPDATER_PUBLIC_KEY: other } })), /does not match WERKSCHAFT_UPDATER_PUBLIC_KEY/);
  await assert.rejects(generate(options(out(), [archive], { minShellAPI: -1 })), /min-shell-api/);
  await assert.rejects(generate(options(out(), [], {})), /At least one --archive/);
});

test('the CLI packs, generates and verifies with environment keys', t => {
  const dir = tmp(t), root = fakePackage(path.join(dir, 'pkg'), { platform: 'windows-amd64' });
  const run = (args, env = {}) => execFileSync(process.execPath, [SCRIPT, ...args],
    { encoding: 'utf8', env: { PATH: process.env.PATH, ...env }, stdio: ['ignore', 'pipe', 'pipe'] });
  const archive = path.join(dir, 'ws-mcp-runtime-windows-amd64.zip');
  assert.match(run(['pack', '--package', root, '--platform', 'windows-amd64', '--output', archive]), /Wrote/);
  const feed = path.join(dir, 'feed');
  const out = run(['generate', '--version', VERSION, '--channel', 'stable', '--mcp-protocol', PROTOCOL, '--min-shell-api', '1',
    '--url-base', 'https://example.invalid/r/', '--output', feed, '--archive', `windows-amd64=${archive}`], ENV);
  assert.match(out, new RegExp(`Public key: ${key.PUBLIC.replace(/[+/]/g, '\\$&')}`));
  assert.deepEqual(fs.readdirSync(feed).sort(), [MANIFEST, `${MANIFEST}.sig`]);
  assert.match(run(['verify', '--dir', feed, '--version', VERSION, '--channel', 'stable', '--archive', `windows-amd64=${archive}`],
    { WERKSCHAFT_RUNTIME_PUBLIC_KEY: key.PUBLIC }), /Verified/);
  assert.throws(() => run(['generate', '--version', VERSION]), error => /--channel is required/.test(error.stderr) && error.status === 1);
  assert.throws(() => run(['generate', '--archive', 'darwin-arm64'], ENV), error => /--archive <goos>-<goarch>=<file>/.test(error.stderr));
  assert.throws(() => run(['bogus']), error => /Usage/.test(error.stderr));
});
