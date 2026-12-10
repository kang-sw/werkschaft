'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { execFileSync } = require('node:child_process');
const { resolveVersion } = require('../../scripts/resolve-release-version.cjs');

test('published assets resolve explicit, exact-tag and development versions in one place', t => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'release-version-'));
  t.after(() => fs.rmSync(root, { recursive: true, force: true }));
  const tool = path.join(root, 'agents-plugin-tool');
  fs.mkdirSync(tool);
  fs.mkdirSync(path.join(root, 'agents-plugin-wsflow'));
  fs.writeFileSync(path.join(root, 'agents-plugin-wsflow/runtime.json'), JSON.stringify({ plugin_version: '1.2.3' }));
  const git = (...args) => execFileSync('git', args, { cwd: root, stdio: 'pipe' });
  git('init');
  git('-c', 'user.name=Test', '-c', 'user.email=test@example.com', '-c', 'commit.gpgsign=false', 'commit', '--allow-empty', '-m', 'fixture');
  assert.equal(resolveVersion('', tool), '1.2.3-dev');
  assert.equal(resolveVersion('  ', tool), '1.2.3-dev');
  for (const tag of ['v1.2.3', 'v1.2.3-canary.2']) {
    git('tag', tag);
    assert.equal(resolveVersion('', tool), tag.slice(1), 'empty dispatch on a tagged checkout');
    assert.equal(resolveVersion('  ', tool), tag.slice(1), 'whitespace-only dispatch on a tagged checkout');
    assert.equal(resolveVersion(tag, tool), tag.slice(1), 'tag push');
    assert.equal(resolveVersion('v9.8.7', tool), '9.8.7', 'dispatch input overrides the tag');
    assert.equal(resolveVersion(' v9.8.7 ', tool), '9.8.7', 'dispatch input keeps whitespace tolerance');
    git('tag', '-d', tag);
  }
  assert.equal(resolveVersion('9.8.7-canary.1', tool), '9.8.7-canary.1');

  const shell = fs.readFileSync(path.join(__dirname, '../../scripts/build-release-assets.sh'), 'utf8');
  const workflow = fs.readFileSync(path.join(__dirname, '../../../.github/workflows/ws-mcp-release.yml'), 'utf8');
  assert.match(shell, /version=\$\(node "\$script_dir\/resolve-release-version\.cjs" "\$\{1:-\}"\)/);
  // Windows smoke runs the built release asset, so the release workflow passes the
  // requested version to the build script and never resolves one of its own.
  assert.match(workflow, /scripts\/build-release-assets\.sh "\$DISPATCH_VERSION"/);
  assert.doesNotMatch(workflow, /resolve-release-version\.cjs/);
});

test('native speech build enforces the lockfile in release and debug plans', () => {
  const { plan } = require('../native/speech/build.cjs');
  for (const debug of [false, true]) {
    const result = plan({ platform: 'darwin', arch: 'arm64', debug });
    assert.ok(result.args.includes('--locked'));
    assert.equal(result.args.includes('--release'), !debug);
  }
});
