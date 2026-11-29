#!/usr/bin/env node
// Compiles frontend/src/*.ts (each top-level non-test file is one entry) into
// ../internal/wsdashboard/assets/generated/<name>.mjs, a git-ignored directory
// the daemon embeds (go:embed) and the dev-assets root reads from disk.
//
//   node build.mjs            build once
//   node build.mjs --check    compile in memory only; write nothing
//   node build.mjs --watch    rebuild on every source change
//   node build.mjs --install  first run `npm ci` when node_modules is missing
//                             or older than package-lock.json
//
// Type checking is `tsc --noEmit` (npm run typecheck); esbuild only strips
// types, so a build never reports type errors by itself.

import { spawnSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const frontendDir = path.dirname(fileURLToPath(import.meta.url));
const srcDir = path.join(frontendDir, "src");
const outDir = path.resolve(frontendDir, "..", "internal", "wsdashboard", "assets", "generated");

const args = new Set(process.argv.slice(2));
const unknown = [...args].filter((a) => !["--check", "--watch", "--install"].includes(a));
if (unknown.length > 0 || (args.has("--check") && args.has("--watch"))) {
  console.error("usage: node build.mjs [--check | --watch] [--install]");
  process.exit(2);
}

function installIfStale() {
  const stamp = path.join(frontendDir, "node_modules", ".package-lock.json");
  const lock = path.join(frontendDir, "package-lock.json");
  if (fs.existsSync(stamp) && fs.statSync(stamp).mtimeMs >= fs.statSync(lock).mtimeMs) {
    return;
  }
  console.log("frontend: npm ci");
  const proc = spawnSync("npm", ["ci", "--no-audit", "--no-fund"], {
    cwd: frontendDir,
    stdio: "inherit",
    shell: process.platform === "win32", // npm is npm.cmd there
  });
  if (proc.status !== 0) {
    console.error("frontend: npm ci failed");
    process.exit(proc.status ?? 1);
  }
}

function entryPoints() {
  return fs
    .readdirSync(srcDir, { withFileTypes: true })
    .filter((e) => e.isFile() && e.name.endsWith(".ts") && !e.name.endsWith(".test.ts") && !e.name.endsWith(".d.ts"))
    .map((e) => path.join(srcDir, e.name))
    .sort();
}

// Drops generated modules whose source is gone; PLACEHOLDER stays tracked.
function pruneStale(entries) {
  const keep = new Set(entries.map((e) => path.basename(e, ".ts") + ".mjs"));
  for (const name of fs.readdirSync(outDir)) {
    if (name.endsWith(".mjs") && !keep.has(name)) {
      fs.rmSync(path.join(outDir, name));
    }
  }
}

if (args.has("--install")) {
  installIfStale();
}
const esbuild = await import("esbuild");

const entries = entryPoints();
const options = {
  entryPoints: entries,
  outdir: outDir,
  outExtension: { ".js": ".mjs" },
  bundle: true,
  format: "esm",
  platform: "browser",
  target: "es2022",
  legalComments: "none",
  banner: { js: "// Generated from TypeScript sources. DO NOT EDIT." },
  logLevel: "info",
  write: !args.has("--check"),
};

const started = performance.now();
if (args.has("--watch")) {
  fs.mkdirSync(outDir, { recursive: true });
  pruneStale(entries);
  const ctx = await esbuild.context(options);
  await ctx.watch();
  console.log(`frontend: watching ${path.relative(process.cwd(), srcDir) || "src"} (${entries.length} entries)`);
} else {
  if (options.write) {
    fs.mkdirSync(outDir, { recursive: true });
    pruneStale(entries);
  }
  await esbuild.build(options);
  const ms = Math.round(performance.now() - started);
  console.log(`frontend: ${options.write ? "built" : "checked"} ${entries.length} module(s) in ${ms}ms`);
}
