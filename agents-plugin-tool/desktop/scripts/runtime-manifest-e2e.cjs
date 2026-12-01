'use strict';
// End-to-end check of the runtime feed against the real Go fetcher:
// pack a fake daemon package, sign a feed with runtime-manifest.cjs, serve it
// over loopback HTTP, and run `ws-mcp runtime fetch`; the staged directory must
// then pass the shell's own staged-runtime gate (runtime-candidates.cjs).
//
//   node scripts/runtime-manifest-e2e.cjs [--ws-mcp <binary>]   (default: go build ./cmd/ws-mcp)
//   node scripts/runtime-manifest-e2e.cjs --write-go-fixture <dir>
//
// --write-go-fixture regenerates internal/wsruntimeupdate/testdata/nodefeed,
// which the Go test TestNodeGeneratedFeed reads and the desktop test
// runtime-manifest.test.cjs pins byte for byte.
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const http = require('node:http');
const crypto = require('node:crypto');
const { execFile, execFileSync } = require('node:child_process');
const { parseArgs } = require('node:util');
const { packArchive, binaryName } = require('./runtime-archive.cjs');
const { generate } = require('./runtime-manifest.cjs');
const key = require('../test/runtime-test-key.cjs');

const VERSION = '0.55.1';
const PROTOCOL = '2025-03-26';
const FIXTURE = { timestamp: 1795964594, publishedAt: '2026-11-29T00:00:00Z', urlBase: 'http://127.0.0.1/feed/' };
const ENV = { WERKSCHAFT_RUNTIME_SIGNING_KEY: key.SECRET, WERKSCHAFT_RUNTIME_SIGNING_KEY_PASSWORD: key.PASSWORD,
  WERKSCHAFT_RUNTIME_PUBLIC_KEY: key.PUBLIC };
const sha = bytes => crypto.createHash('sha256').update(bytes).digest('hex');

// A daemon package root both validators accept: the Go fetcher's
// validatePackage and the shell's validateDaemonRoot. Its binary never runs.
function fakePackage(root, { version = VERSION, platform, protocol = PROTOCOL }) {
  const save = (rel, value) => {
    const file = path.join(root, ...rel.split('/'));
    fs.mkdirSync(path.dirname(file), { recursive: true });
    fs.writeFileSync(file, typeof value === 'string' ? value : JSON.stringify(value));
  };
  const binary = `#!/bin/sh\necho fake ws-mcp ${version}\n`;
  const bin = binaryName(platform);
  save(bin, binary);
  save(`${bin}.metadata.json`, { schema_version: 1, version, binary_sha256: sha(binary), mcp_protocol: protocol,
    tools: ['runtime.read'], commands: ['runtime.info'] });
  save('runtime.json', { plugin: 'ws', plugin_version: version, mcp_protocol: protocol,
    tools: { 'runtime.read': `>=${version}` }, commands: { 'runtime.info': `>=${version}` } });
  save('bin/ws-mcp-launcher.py', 'text-only fixture');
  save('claude-agents/effort-low.md', 'text-only fixture');
  for (const rel of ['config-manifest.json', 'dashboard-config-manifest.json']) save(rel, { schema_version: 1 });
  save('.claude-plugin/plugin.json', { name: 'ws', agents: ['./claude-agents/effort-low.md'], mcpServers: { ws: {
    args: ['${CLAUDE_PLUGIN_ROOT}/bin/ws-mcp-launcher.py', 'serve', '--stdio'],
    env: { WS_MCP_CONFIG_MANIFESTS: '${CLAUDE_PLUGIN_ROOT}/config-manifest.json;${CLAUDE_PLUGIN_ROOT}/dashboard-config-manifest.json' },
  } } });
  for (const [tree, rel] of [['rsrc', 'hello/hello.md'], ['skills', 'hello/SKILL.md']]) {
    save(`${tree}/${rel}`, 'hello\nworld\n');
    save(`${tree}/manifest.json`, { schema_version: 1, files: { [rel]: sha('hello\nworld\n') } });
  }
  return root;
}

function hostPlatform() {
  const arch = { x64: 'amd64', arm64: 'arm64' }[process.arch] || process.arch;
  return `${process.platform === 'win32' ? 'windows' : process.platform}-${arch}`;
}

async function writeGoFixture(dir) {
  const work = fs.mkdtempSync(path.join(os.tmpdir(), 'runtime-fixture-'));
  try {
    fs.mkdirSync(dir, { recursive: true });
    const archives = [];
    for (const [platform, ext] of [['darwin-arm64', 'tar.gz'], ['windows-amd64', 'zip']]) {
      const file = path.join(dir, `ws-mcp-runtime-${platform}.${ext}`);
      packArchive(fakePackage(path.join(work, platform), { platform }), file, { platform, compress: false });
      archives.push({ platform, file, format: ext });
    }
    await generate({ version: VERSION, channel: 'stable', mcpProtocol: PROTOCOL, minShellAPI: 1, output: dir, archives,
      urlBase: FIXTURE.urlBase, publishedAt: FIXTURE.publishedAt, timestamp: FIXTURE.timestamp, env: ENV });
    fs.writeFileSync(path.join(dir, 'pubkey'), key.PUBLIC + '\n', { flag: 'wx' });
  } finally { fs.rmSync(work, { recursive: true, force: true }); }
}

function serve(root) {
  const server = http.createServer((req, res) => {
    const name = decodeURIComponent(new URL(req.url, 'http://x').pathname.replace(/^\/feed\//, ''));
    const file = path.join(root, name);
    if (!name || name.includes('/') || name.includes('\\') || !fs.existsSync(file)) { res.writeHead(404).end(); return; }
    res.writeHead(200, { 'content-length': fs.statSync(file).size }).end(fs.readFileSync(file));
  });
  return new Promise(resolve => server.listen(0, '127.0.0.1', () => resolve(server)));
}

// Asynchronous, so this process's loopback feed server keeps answering.
function fetchRuntime(bin, args) {
  return new Promise(resolve => {
    execFile(bin, ['runtime', 'fetch', '--json', ...args], { encoding: 'utf8', timeout: 120000 }, (error, stdout) => {
      let result = {};
      try { result = JSON.parse(stdout); } catch {}
      resolve({ code: error ? error.code : 0, result });
    });
  });
}

async function e2e({ wsMcp }) {
  const work = fs.mkdtempSync(path.join(os.tmpdir(), 'runtime-e2e-'));
  const server = await serve(path.join(work, 'feed'));
  const report = [];
  const check = (label, ok, detail) => {
    report.push(`${ok ? 'ok  ' : 'FAIL'} ${label}${detail ? ` ${JSON.stringify(detail)}` : ''}`);
    if (!ok) throw new Error(`${label} failed: ${JSON.stringify(detail)}`);
  };
  try {
    let bin = wsMcp;
    if (!bin) {
      bin = path.join(work, process.platform === 'win32' ? 'ws-mcp.exe' : 'ws-mcp');
      execFileSync('go', ['build', '-o', bin, './cmd/ws-mcp'], { cwd: path.join(__dirname, '..', '..'), stdio: 'inherit' });
    }
    const platform = hostPlatform(), feed = path.join(work, 'feed');
    fs.mkdirSync(feed);
    const ext = platform.startsWith('windows-') ? 'zip' : 'tar.gz';
    const archive = path.join(feed, `ws-mcp-runtime-${platform}.${ext}`);
    packArchive(fakePackage(path.join(work, 'pkg'), { platform }), archive, { platform });
    const base = `http://127.0.0.1:${server.address().port}/feed/`;
    await generate({ version: VERSION, channel: 'stable', mcpProtocol: PROTOCOL, minShellAPI: 1, urlBase: base,
      output: feed, archives: [{ platform, file: archive, format: ext }], env: ENV });
    const into = path.join(work, 'runtime-updates');
    const args = ['--manifest-url', `${base}ws-mcp-runtime.json`, '--pubkey', key.PUBLIC, '--into', into,
      '--shell-api', '1', '--mcp-protocol', PROTOCOL, '--current-version', '0.55.0'];
    const first = await fetchRuntime(bin, args);
    check('runtime fetch installs', first.code === 0 && first.result.status === 'installed', first.result);
    const marker = JSON.parse(fs.readFileSync(path.join(first.result.dir, 'runtime-update.json'), 'utf8'));
    check('marker binds version and digest', marker.version === VERSION && first.result.dir.endsWith(`${VERSION}-${marker.archive_sha256.slice(0, 16)}`));
    const { examineStaged } = require('../electron/runtime-candidates.cjs');
    const candidate = examineStaged(first.result.dir, { apiVersion: 1, mcpProtocol: PROTOCOL,
      platform: platform.startsWith('windows-') ? 'win32' : process.platform });
    check('shell accepts the staged runtime', candidate.source === 'staged', { dir: candidate.dirName });
    const again = await fetchRuntime(bin, args);
    check('second fetch is present', again.code === 0 && again.result.status === 'present', again.result);
    const current = await fetchRuntime(bin, [...args.slice(0, -1), VERSION]);
    check('same version is up-to-date', current.result.status === 'up-to-date', current.result);
    fs.appendFileSync(path.join(feed, 'ws-mcp-runtime.json'), ' ');
    const tampered = await fetchRuntime(bin, [...args.slice(0, -2), '--into', path.join(work, 'other')]);
    check('tampered manifest is refused', tampered.code === 1 && /verify/.test(tampered.result.error), tampered.result);
    return report;
  } finally {
    server.close();
    fs.rmSync(work, { recursive: true, force: true });
  }
}

async function main() {
  const { values } = parseArgs({ options: { 'ws-mcp': { type: 'string' }, 'write-go-fixture': { type: 'string' } } });
  if (values['write-go-fixture']) {
    await writeGoFixture(path.resolve(values['write-go-fixture']));
    console.log(`Wrote ${values['write-go-fixture']}`);
    return;
  }
  for (const line of await e2e({ wsMcp: values['ws-mcp'] && path.resolve(values['ws-mcp']) })) console.log(line);
}

if (require.main === module) {
  main().catch(error => { console.error(error.stack || error.message); process.exitCode = 1; });
}
module.exports = { VERSION, PROTOCOL, FIXTURE, ENV, fakePackage, writeGoFixture };
