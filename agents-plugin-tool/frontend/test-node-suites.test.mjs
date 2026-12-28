import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdirSync, mkdtempSync, realpathSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";

const runner = new URL("./test-node-suites.mjs", import.meta.url);
const passing = "require('node:test')('ok', () => {});\n";

function node(args, env = {}) {
  const childEnv = { ...process.env, ...env };
  // Set by the parent test runner; it would turn the nested run into a no-op.
  delete childEnv.NODE_TEST_CONTEXT;
  const result = spawnSync(process.execPath, args, { env: childEnv, encoding: "utf8" });
  assert.ifError(result.error);
  return { status: result.status, stdout: result.stdout, output: result.stdout + result.stderr };
}

// Runs the runner's main over a temporary tree holding one package, pkg.
function runTree(t, files, { args = [], excluded = {}, topLevel = [], env } = {}) {
  const root = realpathSync(mkdtempSync(join(tmpdir(), "node-suites-")));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  mkdirSync(join(root, "pkg/testdata"), { recursive: true });
  for (const [path, source] of Object.entries(files)) {
    mkdirSync(dirname(join(root, path)), { recursive: true });
    writeFileSync(join(root, path), source);
  }
  const options = JSON.stringify({ root, packages: ["pkg"], excluded, topLevel });
  // A file, not --eval: suite processes inherit the parent's Node flags.
  const driver = join(root, "driver.mjs");
  writeFileSync(driver, `import { main } from ${JSON.stringify(runner.href)};
    await main(${JSON.stringify(args)}, ${options});\n`);
  return node([driver], env);
}

test("the CLI lists the real selection sorted and without duplicates", () => {
  const { status, stdout, output } = node([fileURLToPath(runner), "--list"]);
  assert.equal(status, 0, output);
  const paths = stdout.trimEnd().split("\n");
  assert.deepEqual(paths, [...new Set(paths)].sort());
  for (const pkg of ["wsdashboard", "wswhiteboard"]) {
    assert(paths.some(path => path.startsWith(`internal/${pkg}/`)), pkg);
  }
});

test("the CLI rejects unknown arguments", () => {
  assert.notEqual(node([fileURLToPath(runner), "--lsit"]).status, 0);
});

test("new suites are selected without registration", t => {
  const { status, stdout, output } = runTree(t, {
    "pkg/b.test.js": passing,
    "pkg/testdata/a.test.cjs": passing,
    "pkg/testdata/skip.test.cjs": passing,
    "pkg/testdata/page.browser.cjs": "",
    "pkg/nested/page.browser.cjs": "",
  }, { args: ["--list"], excluded: { "pkg/testdata/skip.test.cjs": "needs a browser" } });
  assert.equal(status, 0, output);
  assert.equal(stdout, "pkg/b.test.js\npkg/testdata/a.test.cjs\n");
});

test("the audit reports orphans and stale or unexplained entries together", t => {
  const { status, output } = runTree(t, {
    "pkg/a.test.js": passing,
    "pkg/quiet.test.js": passing,
    "pkg/nested/deep/lost.test.cjs": passing,
  }, {
    args: ["--list"],
    excluded: { "pkg/gone.test.js": "needs a browser", "pkg/quiet.test.js": " " },
    topLevel: ["pkg/missing.test.js"],
  });
  assert.notEqual(status, 0);
  assert.match(output, /pkg\/nested\/deep\/lost\.test\.cjs: orphan/);
  assert.match(output, /pkg\/gone\.test\.js: stale EXCLUDED/);
  assert.match(output, /pkg\/quiet\.test\.js: EXCLUDED entry has no reason/);
  assert.match(output, /pkg\/missing\.test\.js: stale TOP_LEVEL_SCRIPTS/);
});

test("every form of registration counts, in the package directory and suite environment", t => {
  const { status, output } = runTree(t, {
    "pkg/alias.test.js": "const { test: check } = require('node:test');\ncheck('alias', () => {});\n",
    "pkg/loop.test.js": "const t = require('node:test');\nfor (const n of [1, 2]) t('loop ' + n, () => {});\n",
    "pkg/testdata/helper.cjs": passing,
    "pkg/testdata/shared.test.cjs": "require('./helper.cjs');\n",
    "pkg/testdata/mixed.test.cjs": passing + "require('node:test')('browser case', { skip: true }, () => {});\n",
    "pkg/testdata/script.test.cjs": `const assert = require('node:assert/strict');
      const names = Object.keys(process.env).map(key => key.toUpperCase());
      assert(!names.includes('WS_PLAYWRIGHT_MODULE'));
      assert.equal(process.env.WS_REQUIRE_FRONTEND_BUILD, '1');
      assert.equal(process.cwd(), require('node:path').dirname(__dirname));\n`,
  }, {
    topLevel: ["pkg/testdata/script.test.cjs"],
    env: { ws_playwright_module: "/nowhere", WS_REQUIRE_FRONTEND_BUILD: "0" },
  });
  assert.equal(status, 0, output);
});

test("suites that run nothing fail even though Node reports them as passing", t => {
  const { status, output } = runTree(t, {
    "pkg/good.test.js": passing,
    "pkg/fragment.test.js": `const test = require('node:test');
      function checks() { test('never', () => require('node:assert')(false)); }\n`,
    "pkg/skipped.test.js": "require('node:test')('browser', { skip: true }, () => {});\n",
    "pkg/listed.test.js": passing,
  }, { topLevel: ["pkg/listed.test.js"] });
  assert.notEqual(status, 0);
  assert.match(output, /pkg\/fragment\.test\.js: vacuous; registered no/);
  assert.match(output, /pkg\/skipped\.test\.js: vacuous; ran no tests \(1 skipped/);
  assert.match(output, /pkg\/listed\.test\.js: registers tests/);
  assert.doesNotMatch(output, /pkg\/good\.test\.js:/);
});

test("failing tests and failing top-level scripts fail the run", t => {
  for (const [source, topLevel] of [
    ["require('node:test')('bad', () => { throw new Error('boom'); });\n", []],
    ["throw new Error('boom');\n", ["pkg/bad.test.js"]],
  ]) {
    const { status, output } = runTree(t, { "pkg/bad.test.js": source }, { topLevel });
    assert.equal(status, 1, output);
    assert.match(output, /boom/);
  }
});
