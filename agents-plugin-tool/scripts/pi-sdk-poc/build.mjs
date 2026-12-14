// From agents-plugin-tool run node scripts/pi-sdk-poc/build.mjs, then verify.mjs.
// The audit manifest doubles as an npm v3 lock (all platforms, exact tarball SRIs).
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import fs from "node:fs";
import { createRequire, isBuiltin } from "node:module";
import { tmpdir } from "node:os";
import { basename, join, resolve } from "node:path";

const source = import.meta.dirname;
const dist = resolve(source, "../../dist/pi-sdk-poc");
const { audit, ...lock } = JSON.parse(fs.readFileSync(join(source, "manifest.json")));
const root = fs.mkdtempSync(join(tmpdir(), "pi-sdk-poc-"));
const modules = join(root, "node_modules");
const entry = "pi-mux-host.mjs";
const sdk = "@earendil-works/pi-coding-agent";
const sha256 = bytes => createHash("sha256").update(bytes).digest("hex");

try {
  const dependencies = lock.packages[""].dependencies;
  assert.equal(dependencies[sdk], "1.5.2");
  fs.writeFileSync(join(root, "package.json"), JSON.stringify({ name: lock.name, private: true, dependencies }));
  // The pinned Google SDK pulls this shim, which returns native DOMException on Node >=22.
  delete lock.packages["node_modules/node-domexception"].deprecated;
  fs.writeFileSync(join(root, "package-lock.json"), JSON.stringify(lock));
  execFileSync("npm", ["ci", "--ignore-scripts", "--no-fund", "--no-audit", "--prefer-offline"], {
    cwd: root, stdio: "inherit", shell: process.platform === "win32",
  });

  const addons = fs.readdirSync(modules, { recursive: true })
    .filter(name => name.endsWith(".node")).map(name => name.replaceAll("\\", "/")).sort();
  assert.deepEqual(addons, audit.nativeAddonsExcluded, "Unexpected native dependency");
  const pkg = JSON.parse(fs.readFileSync(join(modules, sdk, "package.json")));
  assert.equal(pkg.version, dependencies[sdk]);
  const esbuild = createRequire(join(root, "package.json"))("esbuild");
  fs.copyFileSync(join(source, entry), join(root, entry));
  const result = await esbuild.build({
    absWorkingDir: root, entryPoints: [entry], outfile: "bundle.mjs",
    bundle: true, format: "esm", platform: "node", target: "node22.19",
    write: false, metafile: true, minify: true, legalComments: "eof",
    // CommonJS dependencies use require for Node builtins and __dirname for Photon.
    banner: { js: 'import {createRequire as makeRequire} from "node:module";const require=makeRequire(import.meta.url),__dirname=import.meta.dirname,__filename=import.meta.filename;' },
    define: {
      "process.env.WS_NO_BUFFER_UTIL": '"1"',
      "process.env.WS_NO_UTF_8_VALIDATE": '"1"',
    },
  });
  assert.equal(result.outputFiles.length, 1);
  for (const item of Object.values(result.metafile.outputs)[0].imports) {
    // debug probes supports-color in a try/catch. No other package may be external.
    assert.ok(isBuiltin(item.path) || item.path === "supports-color", "External dependency " + item.path);
  }

  const js = result.outputFiles[0].contents;
  assert.equal(sha256(js), audit.bundleSha256, "Re-audit the JS digest after source or lock changes");
  const files = new Map([[entry, js]]);
  for (const [file, expected] of Object.entries(audit.wasmSha256)) {
    const bytes = fs.readFileSync(join(modules, file));
    assert.equal(sha256(bytes), expected);
    files.set(basename(file), bytes);
  }
  // Pi reads package metadata relative to the entry point at startup.
  const { name, version, piConfig, license } = pkg;
  files.set("package.json", Buffer.from(JSON.stringify({ name, version, piConfig, license })));
  let notices = audit.piLicense.join("\n") + "\n";
  for (const [dir, info] of Object.entries(lock.packages)) {
    if (!dir || info.optional || dir === "node_modules/esbuild") continue;
    notices += "\n" + dir + "@" + info.version + " " + info.license + "\n";
    const folder = join(root, dir);
    for (const file of fs.readdirSync(folder).filter(f => /^(licen[cs]e|notice)(\..*)?$/i.test(f)).sort()) {
      if (fs.statSync(join(folder, file)).isFile()) notices += fs.readFileSync(join(folder, file), "utf8") + "\n";
    }
  }
  files.set("NOTICES.txt", Buffer.from(notices));
  fs.mkdirSync(dist, { recursive: true });
  for (const [file, bytes] of files) {
    fs.writeFileSync(join(dist, file), bytes);
    console.log(file, bytes.length, sha256(bytes));
  }
  console.log("Excluded", addons.length, "native addons. Bundle has no native inputs.");
} finally {
  fs.rmSync(root, { recursive: true, force: true });
}
