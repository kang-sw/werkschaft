import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

const realFrontendDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");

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
    process.platform === "win32" ? "junction" : "dir",
  );
  fs.writeFileSync(path.join(srcDir, "remote-chat.ts"), entrySource);

  return { frontendDir, nodeModulesDir, siteOutDir };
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

test("absent .ws-install-stamp does not fail", (t) => {
  const { frontendDir, siteOutDir } = createBuildFixture(t);
  fs.mkdirSync(siteOutDir, { recursive: true });
  fs.writeFileSync(path.join(siteOutDir, "app.mjs"), "// existing\n");

  const proc = runBuild(frontendDir, ["--target=site", "--check"]);
  assert.equal(proc.status, 0, proc.stderr);
  assert.match(proc.stdout, /frontend: checked 1 bundle\(s\)/);
  assert.doesNotMatch(proc.stderr, /out of sync|missing on disk|warning:/);
});

test("--check warns when expected output bundle is missing on disk while exiting 0 and writing nothing", (t) => {
  const { frontendDir, siteOutDir } = createBuildFixture(t);

  const proc = runBuild(frontendDir, ["--target=site", "--check"]);
  assert.equal(proc.status, 0, proc.stderr);
  assert.match(proc.stderr, /missing on disk/);
  assert.match(proc.stderr, /app\.mjs/);
  assert.match(proc.stderr, /node frontend\/build\.mjs --install/);
  assert.equal(fs.existsSync(siteOutDir), false);
});

test("esbuild failure prints actionable --install hint when --install is omitted", (t) => {
  const { frontendDir } = createBuildFixture(t, 'import "missing-package-for-drift-test";\n');

  const proc = runBuild(frontendDir, ["--target=site", "--check"]);
  assert.notEqual(proc.status, 0);
  assert.match(proc.stderr, /node frontend\/build\.mjs --install/);
});
