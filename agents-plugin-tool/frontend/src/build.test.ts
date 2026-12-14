import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { createHash } from "node:crypto";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

const realFrontendDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const symlinkType = process.platform === "win32" ? "junction" : "dir";

function computeExpectedStamp(frontendDir: string): string {
  const hash = createHash("sha256");
  for (const name of ["package.json", "package-lock.json"]) {
    hash.update(fs.readFileSync(path.join(frontendDir, name)));
    hash.update("\0");
  }
  hash.update(`${process.platform}/${process.arch}`);
  return hash.digest("hex");
}

function createBuildFixture(t: test.TestContext, entrySource = "export const ok = true;\n") {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "ws-build-mjs-"));
  t.after(() => {
    fs.rmSync(root, { recursive: true, force: true });
  });

  const frontendDir = path.join(root, "agents-plugin-tool", "frontend");
  const srcDir = path.join(frontendDir, "src");
  const nodeModulesDir = path.join(frontendDir, "node_modules");
  const siteOutDir = path.join(root, "site", "remote");

  fs.mkdirSync(srcDir, { recursive: true });
  fs.mkdirSync(nodeModulesDir, { recursive: true });

  for (const name of ["build.mjs", "package.json", "package-lock.json"]) {
    fs.copyFileSync(path.join(realFrontendDir, name), path.join(frontendDir, name));
  }
  fs.symlinkSync(
    path.join(realFrontendDir, "node_modules", "esbuild"),
    path.join(nodeModulesDir, "esbuild"),
    symlinkType,
  );
  fs.writeFileSync(path.join(srcDir, "remote-chat.ts"), entrySource);

  return { root, frontendDir, nodeModulesDir, siteOutDir };
}

function runBuild(frontendDir: string, args: string[]) {
  return spawnSync(process.execPath, [path.join(frontendDir, "build.mjs"), ...args], {
    cwd: frontendDir,
    encoding: "utf8",
  });
}

test("stale .ws-install-stamp fails fast with actionable message when --install is omitted", (t) => {
  const { frontendDir, nodeModulesDir, siteOutDir } = createBuildFixture(t);
  fs.writeFileSync(path.join(nodeModulesDir, ".ws-install-stamp"), "stale-stamp\n");

  const proc = runBuild(frontendDir, ["--target=site", "--check"]);
  assert.notEqual(proc.status, 0);
  assert.match(proc.stderr, /node_modules is out of sync with package\.json\/package-lock\.json/);
  assert.match(proc.stderr, /node frontend\/build\.mjs --install/);
  assert.equal(fs.existsSync(siteOutDir), false);
});

test("matching .ws-install-stamp with trailing newline passes without error", (t) => {
  const { frontendDir, nodeModulesDir, siteOutDir } = createBuildFixture(t);
  fs.writeFileSync(
    path.join(nodeModulesDir, ".ws-install-stamp"),
    computeExpectedStamp(frontendDir) + "\n",
  );
  fs.mkdirSync(siteOutDir, { recursive: true });
  fs.writeFileSync(path.join(siteOutDir, "app.mjs"), "// existing\n");

  const proc = runBuild(frontendDir, ["--target=site", "--check"]);
  assert.equal(proc.status, 0, proc.stderr);
  assert.match(proc.stdout, /frontend: checked 1 bundle\(s\)/);
  assert.doesNotMatch(proc.stderr, /out of sync|missing on disk|warning:/);
});

test("--install bypasses checkInstallStamp and builds cleanly when stamp matches", (t) => {
  const { frontendDir, nodeModulesDir, siteOutDir } = createBuildFixture(t);
  fs.writeFileSync(
    path.join(nodeModulesDir, ".ws-install-stamp"),
    computeExpectedStamp(frontendDir) + "\n",
  );

  const proc = runBuild(frontendDir, ["--target=site", "--install"]);
  assert.equal(proc.status, 0, proc.stderr);
  assert.doesNotMatch(proc.stdout, /frontend: npm ci/);
  assert.match(proc.stdout, /frontend: built 1 bundle\(s\)/);
  assert.equal(fs.existsSync(path.join(siteOutDir, "app.mjs")), true);
});

test("absent .ws-install-stamp does not fail", (t) => {
  const { frontendDir, siteOutDir } = createBuildFixture(t);
  fs.mkdirSync(siteOutDir, { recursive: true });
  fs.writeFileSync(path.join(siteOutDir, "app.mjs"), "// existing\n");

  const proc = runBuild(frontendDir, ["--target=site", "--check"]);
  assert.equal(proc.status, 0, proc.stderr);
  assert.match(proc.stdout, /frontend: checked 1 bundle\(s\)/);
  assert.doesNotMatch(proc.stderr, /out of sync|missing on disk|warning:/);
});

test("--check --target=site warns when app.mjs is missing on disk without Go-tests claim or writes", (t) => {
  const { frontendDir, siteOutDir } = createBuildFixture(t);

  const proc = runBuild(frontendDir, ["--target=site", "--check"]);
  assert.equal(proc.status, 0, proc.stderr);
  assert.match(proc.stderr, /missing on disk/);
  assert.match(proc.stderr, /app\.mjs/);
  assert.match(proc.stderr, /node frontend\/build\.mjs --target=site/);
  assert.doesNotMatch(proc.stderr, /before running Go tests/);
  assert.equal(fs.existsSync(siteOutDir), false);
});

test("--check default target warns with (+N more) truncation when multiple bundles are missing on disk", (t) => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "ws-build-default-"));
  t.after(() => {
    fs.rmSync(root, { recursive: true, force: true });
  });

  const frontendDir = path.join(root, "agents-plugin-tool", "frontend");
  const internalDir = path.join(root, "agents-plugin-tool", "internal");
  const generatedDir = path.join(internalDir, "wsdashboard", "assets", "generated");
  fs.mkdirSync(frontendDir, { recursive: true });
  fs.mkdirSync(internalDir, { recursive: true });

  for (const name of ["build.mjs", "package.json", "package-lock.json"]) {
    fs.copyFileSync(path.join(realFrontendDir, name), path.join(frontendDir, name));
  }
  fs.symlinkSync(path.join(realFrontendDir, "src"), path.join(frontendDir, "src"), symlinkType);
  fs.symlinkSync(path.join(realFrontendDir, "node_modules"), path.join(frontendDir, "node_modules"), symlinkType);
  fs.symlinkSync(
    path.resolve(realFrontendDir, "..", "internal", "wswhiteboard"),
    path.join(internalDir, "wswhiteboard"),
    symlinkType,
  );

  const proc = runBuild(frontendDir, ["--check"]);
  assert.equal(proc.status, 0, proc.stderr);
  assert.match(proc.stderr, /expected bundle\(s\) missing on disk/);
  assert.match(proc.stderr, /\(\+\d+ more\)/);
  assert.match(proc.stderr, /node frontend\/build\.mjs --install/);
  assert.match(proc.stderr, /before running Go tests/);
  assert.equal(fs.existsSync(generatedDir), false);
});

test("esbuild failure preserves original error and prints --install hint when --install is omitted", (t) => {
  const { frontendDir } = createBuildFixture(t, 'import "missing-package-for-drift-test";\n');

  const proc = runBuild(frontendDir, ["--target=site", "--check"]);
  assert.notEqual(proc.status, 0);
  assert.match(proc.stderr, /missing-package-for-drift-test/);
  assert.match(proc.stderr, /node frontend\/build\.mjs --install/);
});

test("esbuild failure suppresses --install hint when --install is passed", (t) => {
  const { frontendDir, nodeModulesDir } = createBuildFixture(t, 'import "missing-package-for-drift-test";\n');
  fs.writeFileSync(
    path.join(nodeModulesDir, ".ws-install-stamp"),
    computeExpectedStamp(frontendDir) + "\n",
  );

  const proc = runBuild(frontendDir, ["--target=site", "--install"]);
  assert.notEqual(proc.status, 0);
  assert.match(proc.stderr, /missing-package-for-drift-test/);
  assert.doesNotMatch(proc.stderr, /if dependencies changed, run "node frontend\/build\.mjs --install"/);
});
