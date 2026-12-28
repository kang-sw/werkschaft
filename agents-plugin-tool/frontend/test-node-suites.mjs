// Run from frontend with npm run test:node. Append -- --list to audit the selection.
//
// Every *.test.js and *.test.cjs file directly in a package or its testdata/ runs.
// A new suite needs no registration here.
import { readdirSync, realpathSync } from "node:fs";
import { join, relative } from "node:path";
import { pipeline } from "node:stream/promises";
import { run } from "node:test";
import { spec } from "node:test/reporters";
import { fileURLToPath } from "node:url";

const PACKAGES = ["internal/wsdashboard", "internal/wswhiteboard"];

// Path -> why npm run test:node cannot run it. Not a place to park failing suites.
const EXCLUDED = {
  "internal/wsdashboard/testdata/composer-bang.test.cjs":
    "browser-only: every test needs Playwright and Chromium",
  "internal/wsdashboard/testdata/files-workspace-picker.test.cjs":
    "source fragment without entry points: TestFilesExplorerInstances embeds and runs it",
  "internal/wswhiteboard/testdata/dogfood-browser.test.cjs":
    "browser-only: every test needs Playwright and Chromium",
};

// Standalone scripts that check at top level and register no node:test tests.
// Add one only after checking that running the file executes its assertions.
const TOP_LEVEL_SCRIPTS = [
  "internal/wsdashboard/testdata/agents-island.test.cjs",
  "internal/wsdashboard/testdata/auto-permission-controls.test.cjs",
  "internal/wsdashboard/testdata/badge-navigation.test.cjs",
  "internal/wsdashboard/testdata/capsules.test.cjs",
  "internal/wsdashboard/testdata/chat-wb-card-staged-empty.test.cjs",
  "internal/wsdashboard/testdata/close-request.test.cjs",
  "internal/wsdashboard/testdata/composer-autosize.test.cjs",
  "internal/wsdashboard/testdata/composer-inline.test.cjs",
  "internal/wsdashboard/testdata/composer-note-chips.test.cjs",
  "internal/wsdashboard/testdata/composer-pending-nav.test.cjs",
  "internal/wsdashboard/testdata/draft-merge.test.cjs",
  "internal/wsdashboard/testdata/drawer-height.test.cjs",
  "internal/wsdashboard/testdata/login-gate.test.cjs",
  "internal/wsdashboard/testdata/notifications.test.cjs",
  "internal/wsdashboard/testdata/permission-controls.test.cjs",
  "internal/wsdashboard/testdata/rail-attention.test.cjs",
  "internal/wsdashboard/testdata/shell-post-layout.test.cjs",
  "internal/wsdashboard/testdata/worktree-detached.test.cjs",
  "internal/wswhiteboard/testdata/pill-layout.test.cjs",
];

const isSuite = name => /\.test\.c?js$/.test(name);
const slashes = path => path.replaceAll("\\", "/");

function discover(root, pkg) {
  return [pkg, `${pkg}/testdata`].flatMap(dir =>
    readdirSync(join(root, dir), { withFileTypes: true })
      .filter(entry => entry.isFile() && isSuite(entry.name))
      .map(entry => `${dir}/${entry.name}`));
}

// Deliberately shares no directory list with discover, so that a suite placed
// where discover does not look is an error instead of a silent omission.
function walk(root, pkg) {
  return readdirSync(join(root, pkg), { recursive: true, withFileTypes: true })
    .filter(entry => !entry.isDirectory() && isSuite(entry.name))
    .map(entry => slashes(relative(root, join(entry.parentPath, entry.name))));
}

function fail(problems) {
  if (problems.length) throw new Error(`Node suite audit failed:\n  ${problems.join("\n  ")}`);
}

// Returns package -> sorted runnable paths.
function select({ root, packages, excluded, topLevel }) {
  const problems = [];
  const present = new Set();
  const runnable = new Set();
  const selection = new Map();
  for (const pkg of packages) {
    const discovered = new Set(discover(root, pkg));
    for (const path of walk(root, pkg)) {
      present.add(path);
      if (!discovered.has(path)) {
        problems.push(`${path}: orphan; move it to ${pkg}/ or ${pkg}/testdata/ as a regular file`);
      }
    }
    const files = [...discovered].filter(path => !Object.hasOwn(excluded, path)).sort();
    if (!files.length) problems.push(`${pkg}: no runnable suites`);
    for (const path of files) runnable.add(path);
    selection.set(pkg, files);
  }
  for (const [path, reason] of Object.entries(excluded)) {
    if (!present.has(path)) problems.push(`${path}: stale EXCLUDED entry; no such suite`);
    if (typeof reason !== "string" || !reason.trim()) problems.push(`${path}: EXCLUDED entry has no reason`);
  }
  for (const path of topLevel) {
    if (!runnable.has(path)) problems.push(`${path}: stale TOP_LEVEL_SCRIPTS entry; no such runnable suite`);
  }
  fail(problems);
  return selection;
}

// Runs one process per file, from the package directory. Returns whether all passed.
async function runPackage(root, pkg, paths, topLevel) {
  const cwd = join(root, pkg);
  const files = paths.map(path => path.slice(pkg.length + 1));
  const local = file => slashes(relative(cwd, file));
  const counts = new Map();
  const bare = new Set();
  let total;

  console.log(`Running ${files.length} ${pkg} Node suites`);
  process.chdir(cwd);
  const stream = run({ files, concurrency: true, isolation: "process" });
  // A file that registers tests reports its own summary. One that registers none
  // is reported as a single test named after the file. These are runtime facts, so
  // aliased imports, generated tests and tests from a required helper all count,
  // while a test() call inside a function nobody calls does not.
  stream.on("test:summary", data => {
    if (data.file) counts.set(local(data.file), data.counts);
    else total = data;
  });
  stream.on("test:pass", ({ name, file, nesting }) => {
    if (nesting === 0 && file && local(file) === name) bare.add(name);
  });
  await pipeline(stream.compose(spec), process.stdout, { end: false });
  if (!total) throw new Error(`${pkg}: the Node test runner reported no result`);

  const problems = [];
  for (const file of files) {
    const path = `${pkg}/${file}`;
    const count = counts.get(file);
    const listed = topLevel.includes(path);
    if (count?.tests && listed) {
      problems.push(`${path}: registers tests; remove it from TOP_LEVEL_SCRIPTS`);
    } else if (count && !(count.passed + count.failed + count.cancelled)) {
      problems.push(`${path}: vacuous; ran no tests (${count.skipped} skipped, ${count.todo} todo)`);
    } else if (!count && bare.has(file) && !listed) {
      problems.push(`${path}: vacuous; registered no node:test tests and is not in TOP_LEVEL_SCRIPTS`);
    } else if (!count && !bare.has(file) && total.success) {
      problems.push(`${path}: selected but not reported by the Node test runner`);
    }
  }
  fail(problems);
  return total.success;
}

export async function main(args, {
  root = fileURLToPath(new URL("..", import.meta.url)),
  packages = PACKAGES,
  excluded = EXCLUDED,
  topLevel = TOP_LEVEL_SCRIPTS,
} = {}) {
  const list = args[0] === "--list";
  if (args.length !== (list ? 1 : 0)) {
    throw new Error("usage: node test-node-suites.mjs [--list]");
  }
  const selection = select({ root, packages, excluded, topLevel });
  if (list) {
    console.log([...selection.values()].flat().sort().join("\n"));
    return;
  }

  // Suites inherit this environment. Without a Playwright module, mixed suites run
  // only their VM cases. Requiring the frontend build makes suites fail instead of
  // skip when generated bundles are missing. Windows ignores case in these names.
  for (const key of Object.keys(process.env)) {
    if (["WS_PLAYWRIGHT_MODULE", "WS_REQUIRE_FRONTEND_BUILD"].includes(key.toUpperCase())) {
      delete process.env[key];
    }
  }
  process.env.WS_REQUIRE_FRONTEND_BUILD = "1";

  for (const [pkg, paths] of selection) {
    if (!await runPackage(root, pkg, paths, topLevel)) {
      process.exitCode = 1;
      return;
    }
  }
}

if (process.argv[1] && realpathSync(process.argv[1]) === realpathSync(fileURLToPath(import.meta.url))) {
  await main(process.argv.slice(2));
}
